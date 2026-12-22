package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/manager"
)

// A window reads state on every frame (docs/server.md §7.3): over the socket that was about 50
// full snapshots a second for an idle window. The socket client therefore answers the Reads
// group from a cache, which every update invalidates:
//   - an update about a session drops that session's reads (the methods whose first
//     parameter is taskID) and every read that isn't about one session;
//   - an update about no session in particular drops everything.
//
// The server sends every update a call caused before the call's result, and the client
// invalidates as each update arrives, before the window hears of it. A read whose result could
// predate an update that arrived while it was in flight isn't stored. A read missed by every
// update (a change that never notifies) would stay stale, so entries also expire after
// cacheMaxAge, and the socket test mode checks every hit against the server (VerifyCache).

// cacheMaxAge bounds how stale a read can be if a change somewhere doesn't notify.
const cacheMaxAge = 2 * time.Second

// readMethods are the methods the cache answers: the Reads group.
var readMethods = func() map[string]bool {
	t := reflect.TypeOf((*Reads)(nil)).Elem()
	m := make(map[string]bool, t.NumMethod())
	for i := 0; i < t.NumMethod(); i++ {
		m[t.Method(i).Name] = true
	}
	return m
}()

type readCache struct {
	mu      sync.Mutex
	gen     uint64 // bumped by every invalidation
	entries map[string]cacheEntry
}

type cacheEntry struct {
	results []json.RawMessage
	taskID  string // the session this read is about; "" for any other read
	at      time.Time
}

func newReadCache() *readCache { return &readCache{entries: map[string]cacheEntry{}} }

func (rc *readCache) get(key string) ([]json.RawMessage, bool) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	e, ok := rc.entries[key]
	if !ok {
		return nil, false
	}
	if time.Since(e.at) > cacheMaxAge {
		delete(rc.entries, key)
		return nil, false
	}
	return e.results, true
}

func (rc *readCache) generation() uint64 {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return rc.gen
}

// put stores a read's results, unless something was invalidated since it was sent (gen).
func (rc *readCache) put(key, taskID string, results []json.RawMessage, gen uint64) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.gen != gen {
		return
	}
	rc.entries[key] = cacheEntry{results: results, taskID: taskID, at: time.Now()}
}

func (rc *readCache) invalidate(u manager.Update) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.gen++
	for k, e := range rc.entries {
		if u.TaskID == "" || e.taskID == "" || e.taskID == u.TaskID {
			delete(rc.entries, k)
		}
	}
}

func (rc *readCache) clear() {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.gen++
	rc.entries = map[string]cacheEntry{}
}

// cacheKey names a read by its method and encoded arguments, and says which session it is about.
func cacheKey(method string, names []string, args []any, raw map[string]json.RawMessage) (key, taskID string) {
	var b bytes.Buffer
	b.WriteString(method)
	for _, n := range names {
		b.WriteByte(0)
		b.Write(raw[n])
	}
	if len(names) > 0 && names[0] == "taskID" {
		taskID, _ = args[0].(string)
	}
	return b.String(), taskID
}

// VerifyCache makes every cache hit also ask the server, and report through fn when the answer
// differs with no update to explain it: a change that doesn't notify, so other windows would
// show it late (the window then keeps the stale answer, as it would without verifying). For
// tests (DXH_TEST_BACKEND=socket); it doubles the cost of every hit.
//
// It also makes the test's window as current as the server: the server sends pending updates
// before each answer, so when an update arrives during the check the window gets the fresh
// answer, as a real window would a moment later when that update reached it.
func (c *Client) VerifyCache(fn func(method, detail string)) {
	c.mu.Lock()
	c.verify = fn
	c.mu.Unlock()
}

// verifyHit checks a cache hit against the server. It returns the answer the window should get:
// the fresh one if an update explains the difference, else the cached one.
func (c *Client) verifyHit(ctx context.Context, call Call, cached []json.RawMessage) []json.RawMessage {
	c.mu.Lock()
	report := c.verify
	c.mu.Unlock()
	if report == nil {
		return cached
	}
	gen := c.cache.generation()
	call.ID = c.nextID.Add(1)
	fresh, err := c.t.RoundTrip(ctx, call)
	if err != nil || fresh.Err != nil || equalResults(cached, fresh.Results) {
		return cached
	}
	// Updates a change caused arrive before the answer that shows it; give one that a change
	// raised a moment after (from another goroutine) a little time.
	deadline := time.Now().Add(200 * time.Millisecond)
	for {
		if c.cache.generation() != gen {
			return fresh.Results
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	args, _ := json.Marshal(call.Args)
	was, now := joinRaw(cached), joinRaw(fresh.Results)
	report(call.Method, fmt.Sprintf("args %s: cached …%s…, server now …%s…", clip(args), around(was, now), around(now, was)))
	return cached
}

// around shows a where it first differs from b.
func around(a, b []byte) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	lo, hi := max(0, i-80), min(len(a), i+80)
	return string(a[lo:hi])
}

func equalResults(a, b []json.RawMessage) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !bytes.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

func joinRaw(rs []json.RawMessage) []byte {
	parts := make([][]byte, len(rs))
	for i, r := range rs {
		parts[i] = r
	}
	return bytes.Join(parts, []byte(", "))
}

func clip(b []byte) string {
	const max = 300
	if len(b) <= max {
		return string(b)
	}
	return string(b[:max]) + "…"
}
