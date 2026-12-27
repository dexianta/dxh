package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dexianta/dxh/internal/core"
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

	cache     *readCache          // nil: every read goes to the server (the loopback)
	onRefresh func(taskID string) // wakes the UI after a background SWR refresh completes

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

type noCommandEpochKey struct{}

func withNoCommandEpoch(ctx context.Context) context.Context {
	return context.WithValue(ctx, noCommandEpochKey{}, true)
}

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
		err = c.send(ctx, call, size, results)
		if c.cache != nil && commandMethods[method] && err == nil && ctx.Value(noCommandEpochKey{}) == nil {
			// Skip epoch bump when TrimTimelineWindow was a no-op (returned false).
			if method == "TrimTimelineWindow" && len(results) == 1 {
				if trimmed, ok := results[0].(*bool); ok && !*trimmed {
					return err
				}
			}
			c.cache.noteCommand(method, args)
		}
		return err
	}
	return c.callRead(ctx, method, args, call, size, true, results...)
}

func (c *Client) callRead(ctx context.Context, method string, args []any, call Call, size int, allowSWR bool, results ...any) error {
	key, taskID := cacheKey(method, paramNames[method], args, call.Args)
	if e, ok := c.cache.get(key); ok {
		if answer := c.verifyHit(ctx, call, e); decodeResults(answer, results) == nil {
			c.count(method, 0, true)
			return nil
		}
	}
	if allowSWR && !c.isVerifying() {
		if stale, ok, needBG, connGen := c.cache.staleForSWR(key, taskID); ok {
			if decodeResults(stale, results) == nil {
				if needBG && !c.isClosed() {
					go c.refreshReadBG(key, method, taskID, call, size, len(results), connGen)
				} else if needBG {
					c.cache.endRefresh("read:"+key, connGen, ErrDisconnected)
				}
				c.count(method, 0, true)
				return nil
			}
			if needBG {
				c.cache.endRefresh("read:"+key, connGen, nil)
			}
		}
	}
	sentGen, sentEpoch, sentConnGen := c.cache.readMark(key, taskID)
	res, err := c.roundTrip(ctx, call, size)
	if err != nil {
		if last, ok := c.cache.lastAnswer(key); ok && IsConnectionError(err) {
			return decodeResults(last, results) // what the window last saw
		}
		return err
	}
	if res.Err == nil && len(res.Results) == len(results) {
		c.cache.putAt(key, taskID, res.Results, sentGen, sentEpoch, sentConnGen)
	}
	return decodeResult(method, res, results)
}

func (c *Client) refreshReadBG(key, method, taskID string, call Call, size, wantResults int, connGen uint64) {
	var installed bool
	var updatedLast bool
	for attempt := 0; attempt < 2; attempt++ {
		sentGen, sentEpoch, sentConnGen := c.cache.readMark(key, taskID)
		if sentConnGen != connGen {
			c.cache.endRefresh("read:"+key, connGen, nil)
			return
		}
		res, err := c.roundTrip(context.Background(), call, size)
		if err != nil {
			c.cache.endRefresh("read:"+key, connGen, err)
			return
		}
		if res.Err != nil {
			c.cache.endRefresh("read:"+key, connGen, fromWireError(res.Err))
			return
		}
		if len(res.Results) != wantResults {
			c.cache.endRefresh("read:"+key, connGen, fmt.Errorf("unexpected %s result count %d (want %d)", method, len(res.Results), wantResults))
			return
		}
		var superseded bool
		installed, superseded = c.cache.putAt(key, taskID, res.Results, sentGen, sentEpoch, sentConnGen)
		if installed {
			break
		}
		if !superseded || c.isClosed() {
			break
		}
		updatedLast = true
	}
	c.cache.endRefresh("read:"+key, connGen, nil)
	if installed || updatedLast {
		c.notifyCacheRefresh(cacheRefreshTarget(method, taskID))
	}
}

// SessionMetaFresh fetches key's session metadata directly from the server (bypassing SWR
// stale fallback) and honors ctx cancellation, so async legacy-peer hydration never caches an
// obsolete SWR answer.
func (c *Client) SessionMetaFresh(ctx context.Context, key string) (core.SessionMeta, error) {
	var out core.SessionMeta
	if c.cache == nil {
		err := c.call(ctx, "SessionMeta", []any{key}, &out)
		return out, err
	}
	call, size, err := encodeCall("SessionMeta", []any{key})
	if err != nil {
		return out, err
	}
	err = c.callRead(ctx, "SessionMeta", []any{key}, call, size, false, &out)
	return out, err
}

// RunAsyncMetaOp invokes an asynchronous session-metadata mutation (MarkSessionSeen,
// MarkSessionUnread, DismissSessionQuestion) with ctx cancellation without bumping the
// synchronous read-your-own-writes epoch, so rendering stays non-blocking while background
// reconciliation refreshes AllSessionMeta.
func (c *Client) RunAsyncMetaOp(ctx context.Context, method string, args ...any) error {
	return c.call(withNoCommandEpoch(ctx), method, args)
}

// RefreshCachedRead refreshes a zero-argument cached read (e.g. AllSessionMeta, PinnedFolders,
// ArchivedFolders, ListParked) directly under ctx with single-flight deduplication through
// readCache.refreshing (never spawning detached context.Background SWR goroutines). If an
// earlier refresh for the same key is already in flight, it waits under ctx and re-checks
// freshness so post-mutation callers see the post-mutation state without duplicate RPCs.
func (c *Client) RefreshCachedRead(ctx context.Context, method string, args ...any) error {
	if c == nil || c.cache == nil || ctx.Err() != nil {
		return ctx.Err()
	}
	var out json.RawMessage
	return c.warmReadWait(ctx, method, args, true, &out)
}

func (c *Client) warmRead(ctx context.Context, method string, args []any, results ...any) error {
	return c.warmReadWait(ctx, method, args, false, results...)
}

func (c *Client) warmReadWait(ctx context.Context, method string, args []any, waitInflight bool, results ...any) error {
	if c == nil || c.cache == nil || ctx.Err() != nil {
		return ctx.Err()
	}
	call, size, err := encodeCall(method, args)
	if err != nil {
		return err
	}
	key, taskID := cacheKey(method, paramNames[method], args, call.Args)
	rk := "read:" + key
	for attempt := 0; attempt < 3; attempt++ {
		if _, ok := c.cache.get(key); ok {
			return nil
		}
		c.cache.mu.Lock()
		connGen := c.cache.connGen
		if f, active := c.cache.refreshing[rk]; active && f.connGen == connGen {
			done := f.done
			c.cache.mu.Unlock()
			if !waitInflight {
				return nil
			}
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if !c.cache.tryBeginRefreshLocked(rk) {
			c.cache.mu.Unlock()
			return nil
		}
		c.cache.mu.Unlock()

		sentGen, sentEpoch, sentConnGen := c.cache.readMark(key, taskID)
		if sentConnGen != connGen {
			c.cache.endRefresh(rk, connGen, nil)
			continue
		}
		res, err := c.roundTrip(ctx, call, size)
		if err != nil {
			c.cache.endRefresh(rk, connGen, err)
			return err
		}
		if res.Err != nil {
			werr := fromWireError(res.Err)
			c.cache.endRefresh(rk, connGen, werr)
			return werr
		}
		if len(res.Results) != len(results) {
			cerr := fmt.Errorf("unexpected %s result count %d (want %d)", method, len(res.Results), len(results))
			c.cache.endRefresh(rk, connGen, cerr)
			return cerr
		}
		installed, superseded := c.cache.putAt(key, taskID, res.Results, sentGen, sentEpoch, sentConnGen)
		c.cache.endRefresh(rk, connGen, nil)
		if installed {
			c.notifyCacheRefresh(cacheRefreshTarget(method, taskID))
			return decodeResults(res.Results, results)
		}
		if !superseded || !waitInflight {
			return decodeResults(res.Results, results)
		}
	}
	return nil
}

// WarmRemoteCatalog pre-populates or re-warms the remote client's read cache in parallel using
// ctx so every RPC honors the caller's deadline/cancellation and deduplicates with in-flight
// SWR refreshes (leaving zero lingering goroutines or detached context.Background RPCs).
func (c *Client) WarmRemoteCatalog(ctx context.Context, taskID string, warmTopTask bool) {
	if c == nil || c.cache == nil || ctx.Err() != nil {
		return
	}
	var wg sync.WaitGroup
	run := func(fn func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			fn()
		}()
	}
	run(func() {
		rows, _ := c.warmList(ctx)
		targetID := taskID
		if warmTopTask && targetID == "" && ctx.Err() == nil {
			for _, sn := range rows {
				if sn.Task.Archived {
					continue
				}
				if sn.Task.State == core.StateNeedsInput || sn.PendingInput != nil {
					targetID = sn.Task.ID
					break
				}
				if targetID == "" {
					targetID = sn.Task.ID
				}
			}
			if targetID != "" {
				_ = c.warmView(ctx, targetID)
			}
		}
		if targetID != "" && ctx.Err() == nil {
			for _, sn := range rows {
				if sn.Task.ID == targetID && sn.ProjectRoot != "" {
					project := sn.ProjectRoot
					var pw sync.WaitGroup
					pw.Add(2)
					go func() {
						defer pw.Done()
						var topics []core.HQTopic
						_ = c.warmRead(ctx, "ListHQTopics", []any{project}, &topics)
					}()
					go func() {
						defer pw.Done()
						var jobs []core.CronJob
						_ = c.warmRead(ctx, "CronList", []any{project}, &jobs)
					}()
					pw.Wait()
					break
				}
			}
		}
	})
	run(func() {
		var jobs []core.CronJob
		_ = c.warmRead(ctx, "CronList", []any{""}, &jobs)
	})
	run(func() {
		var m map[string]bool
		_ = c.warmRead(ctx, "AllLinkedNativeKeys", nil, &m)
	})
	run(func() {
		var items []core.ParkedItem
		_ = c.warmRead(ctx, "ListParked", nil, &items)
	})
	run(func() {
		var m map[string]time.Time
		_ = c.warmRead(ctx, "PinnedFolders", nil, &m)
	})
	run(func() {
		var m map[string]time.Time
		_ = c.warmRead(ctx, "ArchivedFolders", nil, &m)
	})
	run(func() {
		var hs []core.Harness
		_ = c.warmRead(ctx, "InstalledHarnesses", nil, &hs)
	})
	run(func() {
		var u map[core.Harness]core.ProviderUsage
		_ = c.warmRead(ctx, "ProviderUsageSnapshot", nil, &u)
	})
	run(func() {
		var d string
		_ = c.warmRead(ctx, "Draining", nil, &d)
	})
	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude} {
		harness := h
		run(func() {
			var p core.ProviderPermissions
			_ = c.warmRead(ctx, "ProviderPermissions", []any{harness}, &p)
		})
	}
	if c.HasBulkReads() {
		run(func() {
			var m map[string]core.SessionMeta
			_ = c.warmRead(ctx, "AllSessionMeta", nil, &m)
		})
		run(func() {
			var m map[string]time.Time
			_ = c.warmRead(ctx, "KilledNative", nil, &m)
		})
		run(func() {
			var m map[string]manager.InterruptedWork
			_ = c.warmRead(ctx, "AllInterruptedWork", nil, &m)
		})
	}
	if taskID != "" {
		run(func() {
			_ = c.warmView(ctx, taskID)
		})
	}
	wg.Wait()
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

// IsRemote reports whether this client is connected to a remote peer host (DialCustom)
// rather than the local machine's manager or local dxh server socket.
func (c *Client) IsRemote() bool {
	if t, ok := c.conn.(*socketTransport); ok {
		return t.remote
	}
	return false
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
