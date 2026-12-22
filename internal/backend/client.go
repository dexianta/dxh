package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"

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

	mu      sync.Mutex
	onError func(method string, err error)
	verify  func(method, detail string)
	stats   map[string]CallStats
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
	call := Call{ID: c.nextID.Add(1), Method: method}
	names := paramNames[method]
	size := 0
	if len(names) != len(args) {
		return fmt.Errorf("backend: %s: %d arguments, want %d", method, len(args), len(names))
	}
	for i, a := range args {
		raw, err := json.Marshal(a)
		if err != nil {
			return fmt.Errorf("backend: %s: argument %s: %w", method, names[i], err)
		}
		if call.Args == nil {
			call.Args = make(map[string]json.RawMessage, len(args))
		}
		call.Args[names[i]] = raw
		size += len(raw)
	}
	var key, taskID string
	var gen uint64
	cacheable := c.cache != nil && readMethods[method]
	if cacheable {
		key, taskID = cacheKey(method, names, args, call.Args)
		if cached, ok := c.cache.get(key); ok {
			if answer := c.verifyHit(ctx, call, cached); decodeResults(answer, results) == nil {
				c.count(method, 0, true)
				return nil
			}
		}
		gen = c.cache.generation()
	}
	res, err := c.t.RoundTrip(ctx, call)
	for _, r := range res.Results {
		size += len(r)
	}
	c.count(method, size, false)
	if err != nil {
		return err
	}
	if cacheable && res.Err == nil && len(res.Results) == len(results) {
		c.cache.put(key, taskID, res.Results, gen)
	}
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
