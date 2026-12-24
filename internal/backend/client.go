package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dexianta/dxh/internal/manager"
)

//go:generate go run ./gen

// Transport carries Calls to a Dispatcher and brings back their Results. The loopback below is
// in-process; the dxh server's socket transport is another.
type Transport interface {
	RoundTrip(ctx context.Context, call Call) (Result, error)
}

// LocalOwner is implemented by a Backend that wraps an in-process manager, so the features that
// still have to run next to it (docs/server.md §11.1) can reach it. A client of a remote server
// doesn't implement it.
type LocalOwner interface {
	LocalManager() *manager.Manager
}

// Client implements Backend by sending every call through a Transport. Its methods live in
// client_gen.go, generated from the Backend interface.
type Client struct {
	t       Transport
	nextID  atomic.Uint64
	updates <-chan manager.Update
	local   *manager.Manager
	conn    connection // nil for the loopback

	cache *readCache // nil: every read goes to the server (the loopback)

	mu       sync.Mutex
	onError  func(method string, err error)
	verify   func(method, detail string)
	stats    map[string]CallStats
	openTask *string // the window's last SetOpenTask, replayed on a new connection
	focused  bool    // the window's last SetFocused, replayed when true
}

// connection is a transport with a lifetime: the server's socket.
type connection interface {
	Done() <-chan struct{}
	Err() error
	Close() error
}

// CallStats counts one method's calls and the bytes they carried (arguments and results as
// JSON), to measure what reads over the socket cost (docs/server.md §7.3).
type CallStats struct {
	Calls int // including the ones answered from the cache
	Hits  int // answered from the cache
	Bytes int // sent and received
}

// Stats returns the calls made so far, by method.
func (c *Client) Stats() map[string]CallStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]CallStats, len(c.stats))
	for k, v := range c.stats {
		out[k] = v
	}
	return out
}

func (c *Client) count(method string, bytes int, hit bool) {
	c.mu.Lock()
	if c.stats == nil {
		c.stats = map[string]CallStats{}
	}
	s := c.stats[method]
	s.Calls++
	if hit {
		s.Hits++
	}
	s.Bytes += bytes
	c.stats[method] = s
	c.mu.Unlock()
}

// Done is closed when the connection to the server ends; never, for the loopback.
func (c *Client) Done() <-chan struct{} {
	if c.conn == nil {
		return nil
	}
	return c.conn.Done()
}

// Err says why the connection ended, once Done is closed.
func (c *Client) Err() error {
	if c.conn == nil {
		return nil
	}
	return c.conn.Err()
}

// Close disconnects from the server. The server releases what this window held.
func (c *Client) Close() error {
	if c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

// OnError sets where failures go for methods that have no error result of their own (most reads).
// Without it they are dropped and the method returns zero values.
func (c *Client) OnError(fn func(method string, err error)) {
	c.mu.Lock()
	c.onError = fn
	c.mu.Unlock()
}

func (c *Client) report(method string, err error) {
	c.mu.Lock()
	fn := c.onError
	c.mu.Unlock()
	if fn != nil {
		fn(method, err)
	}
}

// Updates delivers change notifications.
func (c *Client) Updates() <-chan manager.Update { return c.updates }

// LocalManager returns the in-process manager a loopback client wraps, or nil.
func (c *Client) LocalManager() *manager.Manager { return c.local }

func (c *Client) call(ctx context.Context, method string, args []any, results ...any) error {
	if c.cache != nil && method == "SortedSnapshots" && len(results) == 1 {
		if out, ok := results[0].(*[]manager.TaskSnapshot); ok {
			rows, err := c.sortedSnapshots(ctx)
			*out = rows
			return err
		}
	}
	if c.cache != nil && (method == "Snapshot" || method == "SnapshotIfTimelineChanged") && len(results) == 2 {
		out, ok1 := results[0].(*manager.TaskSnapshot)
		found, ok2 := results[1].(*bool)
		if ok1 && ok2 {
			var err error
			if method == "Snapshot" {
				*out, *found, err = c.sessionSnapshot(ctx, args[0].(string))
			} else {
				*out, *found, err = c.snapshotIfTimelineChanged(ctx, args[0].(string), args[1].(uint64))
			}
			return err
		}
	}
	if c.cache != nil && method == "SnapshotMeta" && len(results) == 2 {
		out, ok1 := results[0].(*manager.TaskSnapshot)
		found, ok2 := results[1].(*bool)
		if ok1 && ok2 {
			snap, f, ok, err := c.snapshotMeta(ctx, args[0].(string))
			if ok {
				*out, *found = snap, f
				return err
			}
		}
	}
	if method == "SetOpenTask" && len(args) == 1 {
		if id, ok := args[0].(string); ok {
			c.mu.Lock()
			c.openTask = &id
			c.mu.Unlock()
		}
	}
	if method == "SetFocused" && len(args) == 1 {
		if f, ok := args[0].(bool); ok {
			c.mu.Lock()
			c.focused = f
			c.mu.Unlock()
		}
	}
	call, size, err := encodeCall(method, args)
	if err != nil {
		return err
	}
	if c.cache == nil || !readMethods[method] {
		return c.send(ctx, call, size, results)
	}
	key, taskID := cacheKey(method, paramNames[method], args, call.Args)
	if e, ok := c.cache.get(key); ok {
		if answer := c.verifyHit(ctx, call, e); decodeResults(answer, results) == nil {
			c.count(method, 0, true)
			return nil
		}
	}
	gen := c.cache.generationFor(key, taskID)
	res, err := c.roundTrip(ctx, call, size)
	if err != nil {
		if last, ok := c.cache.lastAnswer(key); ok && IsConnectionError(err) {
			return decodeResults(last, results) // what the window last saw
		}
		return err
	}
	if res.Err == nil && len(res.Results) == len(results) {
		c.cache.put(key, taskID, res.Results, gen)
	}
	return decodeResult(method, res, results)
}

// replayWindowState tells a new connection what the window had told the old one: the session
// it has open. Everything else per window starts over with the connection.
func (c *Client) replayWindowState() {
	c.mu.Lock()
	focused := c.focused
	c.mu.Unlock()
	if focused {
		// After SetOpenTask below, so the phone's default is this window's session.
		defer func() { _ = c.fetch(context.Background(), "SetFocused", []any{true}) }()
	}
	var sent *string
	for {
		c.mu.Lock()
		open := c.openTask
		c.mu.Unlock()
		if open == nil || open == sent {
			return
		}
		_ = c.fetch(context.Background(), "SetOpenTask", []any{*open})
		sent = open
	}
}

// Welcome is what the server the window is connected to (or last was) said in its welcome; ok
// is false for the loopback.
func (c *Client) Welcome() (w Welcome, ok bool) {
	if t, ok := c.conn.(interface{ Welcome() Welcome }); ok {
		return t.Welcome(), true
	}
	return Welcome{}, false
}

// HasBulkReads reports whether the connected server supports bulk catalog reads
// (AllSessionMeta, KilledNative, AllInterruptedWork). Loopback/in-process backends always do.
func (c *Client) HasBulkReads() bool {
	if w, ok := c.Welcome(); ok {
		return w.Features.BulkReads
	}
	return true
}

// UpgradeWaiting implements Upgrading: never for the loopback.
func (c *Client) UpgradeWaiting() (string, bool) {
	if u, ok := c.conn.(Upgrading); ok {
		return u.UpgradeWaiting()
	}
	return "", false
}

// Reconnecting reports whether the window is cut off from the server, and since when; never
// for the loopback.
func (c *Client) Reconnecting() (time.Time, bool) {
	if cs, ok := c.conn.(Connectivity); ok {
		return cs.Reconnecting()
	}
	return time.Time{}, false
}

// fetch makes a call the cache doesn't answer.
func (c *Client) fetch(ctx context.Context, method string, args []any, results ...any) error {
	call, size, err := encodeCall(method, args)
	if err != nil {
		return err
	}
	return c.send(ctx, call, size, results)
}

func (c *Client) send(ctx context.Context, call Call, size int, results []any) error {
	res, err := c.roundTrip(ctx, call, size)
	if err != nil {
		return err
	}
	return decodeResult(call.Method, res, results)
}

// encodeCall names a call's arguments and encodes them, and says how many bytes they took.
func encodeCall(method string, args []any) (Call, int, error) {
	call := Call{Method: method}
	names := paramNames[method]
	if len(names) != len(args) {
		return call, 0, fmt.Errorf("backend: %s: %d arguments, want %d", method, len(args), len(names))
	}
	size := 0
	for i, a := range args {
		raw, err := json.Marshal(a)
		if err != nil {
			return call, 0, fmt.Errorf("backend: %s: argument %s: %w", method, names[i], err)
		}
		if call.Args == nil {
			call.Args = make(map[string]json.RawMessage, len(args))
		}
		call.Args[names[i]] = raw
		size += len(raw)
	}
	return call, size, nil
}

func (c *Client) roundTrip(ctx context.Context, call Call, size int) (Result, error) {
	call.ID = c.nextID.Add(1)
	res, err := c.t.RoundTrip(ctx, call)
	for _, r := range res.Results {
		size += len(r)
	}
	c.count(call.Method, size, false)
	return res, err
}

func decodeResult(method string, res Result, results []any) error {
	if len(res.Results) == len(results) {
		for i, r := range results {
			if err := json.Unmarshal(res.Results[i], r); err != nil {
				return fmt.Errorf("backend: %s: result %d: %w", method, i, err)
			}
		}
	} else if res.Err == nil {
		return fmt.Errorf("backend: %s: %d results, want %d", method, len(res.Results), len(results))
	}
	return fromWireError(res.Err)
}

// NewLoopback returns a Backend that runs every call against b, but only after encoding the
// call and its results as JSON, exactly as they would cross the server's socket. Running the TUI
// on it shows that nothing the window relies on is lost on the wire, before any socket exists.
//
// Updates are passed through from b unchanged; the update stream gets its own wire form with
// the window's mirror.
func NewLoopback(b Backend) *Client {
	c := &Client{t: loopback{d: NewDispatcher(b)}, updates: b.Updates()}
	if lo, ok := b.(LocalOwner); ok {
		c.local = lo.LocalManager()
	}
	return c
}

type loopback struct{ d *Dispatcher }

func (l loopback) RoundTrip(ctx context.Context, call Call) (Result, error) {
	var in Call
	if err := roundTripJSON(call, &in); err != nil {
		return Result{}, fmt.Errorf("backend: encoding call %s: %w", call.Method, err)
	}
	res := l.d.Handle(ctx, in)
	var out Result
	if err := roundTripJSON(res, &out); err != nil {
		return Result{}, fmt.Errorf("backend: encoding result of %s: %w", call.Method, err)
	}
	return out, nil
}

func decodeResults(raw []json.RawMessage, results []any) error {
	if len(raw) != len(results) {
		return fmt.Errorf("%d results, want %d", len(raw), len(results))
	}
	for i, r := range results {
		if err := json.Unmarshal(raw[i], r); err != nil {
			return err
		}
	}
	return nil
}

func roundTripJSON(v, into any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}
