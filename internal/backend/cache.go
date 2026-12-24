package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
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
// Two reads are kept differently, because with a few hundred sessions and one of them
// streaming, reading them whole after every update cost more than everything else a window
// does:
//   - The session list is kept as rows by session. An update about a session only marks its
//     row, which the next read of the list refreshes alone (SnapshotRows) before sorting the
//     rows the way the server does.
//   - A session read whole (Snapshot, and SnapshotIfTimelineChanged) is kept as a view, which
//     the next read after an update patches with what changed (TimelineSince, timeline.go):
//     usually the text a delta added. While a session has a view, its SnapshotMeta and its
//     row come from the view too.
//
// The server sends every update a call caused before the call's result, and the client
// invalidates as each update arrives, before the window hears of it. A read whose result could
// predate an update that arrived while it was in flight isn't stored. A read missed by every
// update (a change that never notifies) would stay stale, so entries also expire after
// cacheMaxAge (the list after listMaxAge), and the socket test mode checks every hit against
// the server (VerifyCache).

// cacheMaxAge bounds how stale a read can be if a change somewhere doesn't notify.
const cacheMaxAge = 2 * time.Second

// maxLastAnswers bounds the answers kept for when the window is cut off: their keys include
// arguments, so a window that reads many sessions would otherwise keep them all.
const maxLastAnswers = 2000

// listMaxAge is cacheMaxAge for the session list, which is read whole when it expires: with a
// few hundred sessions that is a couple of hundred KB.
const listMaxAge = 10 * time.Second

// readMethods are the methods the cache answers: the Reads group.
var readMethods = func() map[string]bool {
	t := reflect.TypeOf((*Reads)(nil)).Elem()
	m := make(map[string]bool, t.NumMethod())
	for i := 0; i < t.NumMethod(); i++ {
		m[t.Method(i).Name] = true
	}
	return m
}()

type cacheDomain uint8

const (
	domGeneral      cacheDomain = iota // fail-safe default: Counts, OpenSessions, FindTaskByNameOrID, unknown keys
	domTask                            // per-task reads (SnapshotMeta without view, BackgroundWork, ReadArtifact)
	domParked                          // ListParked, GetParked
	domUsage                           // ProviderUsageSnapshot
	domPerms                           // ProviderPermissions
	domSettings                        // Theme, Setting, SettingKeysWithPrefix, BackgroundFirst, SubagentGCHours, RemoteConfig
	domFolders                         // PinnedFolders, ArchivedFolders
	domSessionMeta                     // AllSessionMeta, SessionMeta
	domKilledNative                    // KilledNative, IsKilledNative
	domLinkedNative                    // AllLinkedNativeKeys, AllInterruptedWork
	domDraining                        // Draining
	domStatic                          // InstalledHarnesses (TTL-bound)
	numCacheDomains
)

func domainForKey(key, taskID string) cacheDomain {
	if taskID != "" {
		return domTask
	}
	method := key
	if i := strings.IndexByte(key, 0); i >= 0 {
		method = key[:i]
	}
	switch method {
	case "ListParked", "GetParked":
		return domParked
	case "ProviderUsageSnapshot":
		return domUsage
	case "ProviderPermissions":
		return domPerms
	case "Theme", "Setting", "SettingKeysWithPrefix", "BackgroundFirst", "SubagentGCHours", "RemoteConfig":
		return domSettings
	case "PinnedFolders", "ArchivedFolders":
		return domFolders
	case "AllSessionMeta", "SessionMeta":
		return domSessionMeta
	case "KilledNative", "IsKilledNative":
		return domKilledNative
	case "AllLinkedNativeKeys", "AllInterruptedWork":
		return domLinkedNative
	case "Draining":
		return domDraining
	case "InstalledHarnesses":
		return domStatic
	default:
		return domGeneral
	}
}

func isTaskUpdateKind(kind string) bool {
	switch kind {
	case "", "event", "state", "tasks", "task":
		return true
	default:
		return false
	}
}

func domainAffected(dom cacheDomain, taskID string, u manager.Update) bool {
	if u.Kind == "" {
		return true
	}
	switch dom {
	case domGeneral:
		return true
	case domTask:
		if u.TaskID == "" && (isTaskUpdateKind(u.Kind) || u.Kind == manager.UpdateSettings) {
			return true
		}
		return isTaskUpdateKind(u.Kind) && u.TaskID == taskID
	case domParked:
		return u.Kind == "parked" || u.Kind == "tasks"
	case domUsage:
		return u.Kind == "usage"
	case domPerms:
		return u.Kind == "permissions"
	case domSettings:
		return u.Kind == manager.UpdateSettings || u.Kind == "subagent_gc" || u.Kind == manager.UpdateRemote
	case domFolders:
		return u.Kind == "folders" || u.Kind == "tasks" || u.Kind == manager.UpdateSettings
	case domSessionMeta:
		return u.Kind == "session_meta" || u.Kind == "tasks"
	case domKilledNative:
		return u.Kind == "tasks"
	case domLinkedNative:
		return u.Kind == "tasks" || u.Kind == "state"
	case domDraining:
		return u.Kind == manager.UpdateDraining
	case domStatic:
		return false
	default:
		return true
	}
}

type readCache struct {
	mu         sync.Mutex
	maxAge     time.Duration
	listMaxAge time.Duration
	gen        [numCacheDomains]uint64 // per-domain invalidation counters
	entries    map[string]*cacheEntry

	offline bool                         // cut off from the server: reads answer from what was last seen
	last    map[string][]json.RawMessage // every read's last answer, for when offline

	seq     uint64            // counts the updates seen
	resetAt uint64            // seq of the last update about no session in particular
	touched map[string]uint64 // seq of the last update about each session
	list    sessionList
	views   sessionViews
}

type cacheEntry struct {
	results []json.RawMessage
	taskID  string // the session this read is about; "" for any other read
	domain  cacheDomain
	at      time.Time
	dropped bool // an update invalidated it (guarded by readCache.mu)
}

// sessionList is the cached SortedSnapshots, kept as rows (guarded by readCache.mu).
type sessionList struct {
	fetch  sync.Mutex // one read of the list at a time, so an older answer never lands last
	rows   map[string]manager.TaskSnapshot
	loaded bool              // rows hold the whole list
	at     time.Time         // when the whole list was last read
	stale  map[string]uint64 // sessions whose row changed since, by the seq of the update
}

// sessionViews are the sessions read whole (Snapshot), with their timelines, which the next
// read patches (TimelineSince). Guarded by readCache.mu.
type sessionViews struct {
	fetch sync.Mutex // one TimelineSince at a time, so each names the base the last one left
	m     map[string]*sessionView
}

type sessionView struct {
	snap    manager.TaskSnapshot // with the whole timeline; never written into once stored
	token   uint64               // names snap.Timeline to the server
	current bool                 // no update about the session since snap was read
	at      time.Time            // when snap was read: after cacheMaxAge it's patched anyway
	used    uint64               // readCache.seq when last read, to forget the least recently used
}

// maxSessionViews bounds the sessions whose timelines the client keeps.
const maxSessionViews = 8

func newReadCache() *readCache {
	return newReadCacheWithTTL(cacheMaxAge, listMaxAge)
}

func newReadCacheWithTTL(entryTTL, listTTL time.Duration) *readCache {
	if entryTTL <= 0 {
		entryTTL = cacheMaxAge
	}
	if listTTL <= 0 {
		listTTL = listMaxAge
	}
	return &readCache{
		maxAge:     entryTTL,
		listMaxAge: listTTL,
		entries:    map[string]*cacheEntry{},
		last:       map[string][]json.RawMessage{},
		touched:    map[string]uint64{},
		list:       sessionList{stale: map[string]uint64{}},
		views:      sessionViews{m: map[string]*sessionView{}},
	}
}

// changedSince reports whether an update about taskID, or about no session, came after seq.
// rc.mu must be held.
func (rc *readCache) changedSince(taskID string, seq uint64) bool {
	return rc.resetAt > seq || rc.touched[taskID] > seq
}

func (rc *readCache) get(key string) (*cacheEntry, bool) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	e, ok := rc.entries[key]
	if rc.offline {
		if ok {
			return e, true
		}
		if r, ok := rc.last[key]; ok {
			return &cacheEntry{results: r}, true
		}
		return nil, false
	}
	if !ok {
		return nil, false
	}
	if time.Since(e.at) > rc.maxAge {
		delete(rc.entries, key)
		return nil, false
	}
	return e, true
}

func (rc *readCache) generation() uint64 {
	return rc.generationFor("", "")
}

func (rc *readCache) generationFor(key, taskID string) uint64 {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	dom := domainForKey(key, taskID)
	if dom == domTask {
		return rc.seq
	}
	return rc.gen[dom]
}

// wasDropped reports whether an update invalidated e.
func (rc *readCache) wasDropped(e *cacheEntry) bool {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return e.dropped
}

// put stores a read's results, unless something affecting its domain/session was invalidated
// since it was sent (gen).
func (rc *readCache) put(key, taskID string, results []json.RawMessage, gen uint64) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if len(rc.last) >= maxLastAnswers {
		n := 0
		for k := range rc.last { // forget a tenth, at random
			delete(rc.last, k)
			if n++; n >= maxLastAnswers/10 {
				break
			}
		}
	}
	rc.last[key] = results
	dom := domainForKey(key, taskID)
	if dom == domTask {
		if rc.changedSince(taskID, gen) {
			return
		}
	} else if rc.gen[dom] != gen {
		return
	}
	rc.entries[key] = &cacheEntry{results: results, taskID: taskID, domain: dom, at: time.Now()}
}

// goOffline makes reads answer from what the window last saw, until clear: the connection
// dropped, and a window that goes blank while its server restarts is worse than one a moment
// behind.
func (rc *readCache) goOffline() {
	rc.mu.Lock()
	rc.offline = true
	rc.mu.Unlock()
}

// lastAnswer is the read's last answer, for a read the connection failed under.
func (rc *readCache) lastAnswer(key string) ([]json.RawMessage, bool) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	r, ok := rc.last[key]
	return r, ok
}

func (rc *readCache) invalidate(u manager.Update) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	for d := cacheDomain(0); d < numCacheDomains; d++ {
		if d == domTask {
			continue
		}
		if domainAffected(d, "", u) {
			rc.gen[d]++
		}
	}
	for k, e := range rc.entries {
		if domainAffected(e.domain, e.taskID, u) {
			e.dropped = true
			delete(rc.entries, k)
		}
	}
	if !isTaskUpdateKind(u.Kind) {
		return
	}
	rc.seq++
	if u.TaskID == "" {
		rc.resetAt = rc.seq
		rc.list.loaded = false
		for _, v := range rc.views.m {
			v.current = false
		}
		return
	}
	rc.touched[u.TaskID] = rc.seq
	rc.list.stale[u.TaskID] = rc.seq
	if v := rc.views.m[u.TaskID]; v != nil {
		v.current = false
	}
}

func (rc *readCache) clear() {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	for d := cacheDomain(0); d < numCacheDomains; d++ {
		rc.gen[d]++
	}
	for _, e := range rc.entries {
		e.dropped = true
	}
	rc.entries = map[string]*cacheEntry{}
	rc.offline = false
	rc.seq++
	rc.resetAt = rc.seq
	rc.list.loaded = false
	rc.views.m = map[string]*sessionView{} // the server that knew their tokens is gone
}

// sortedSnapshots answers SortedSnapshots from the list's rows, refreshing the rows of the
// sessions updates named since, or the whole list when an update named none or it expired.
func (c *Client) sortedSnapshots(ctx context.Context) ([]manager.TaskSnapshot, error) {
	rc := c.cache
	l := &rc.list
	l.fetch.Lock()
	defer l.fetch.Unlock()

	rc.mu.Lock()
	if rc.offline && l.rows != nil {
		rc.mu.Unlock()
		return c.composeList(), nil
	}
	whole := !l.loaded || time.Since(l.at) > rc.listMaxAge
	var ids []string
	if !whole {
		for id := range l.stale {
			ids = append(ids, id)
		}
	}
	sent := rc.seq
	rc.mu.Unlock()

	switch {
	case whole:
		var rows []manager.TaskSnapshot
		if err := c.fetch(ctx, "SortedSnapshots", nil, &rows); err != nil {
			return c.listAfter(err)
		}
		rc.mu.Lock()
		if rc.resetAt <= sent {
			l.rows = make(map[string]manager.TaskSnapshot, len(rows))
			for _, r := range rows {
				l.rows[r.Task.ID] = r
			}
			l.loaded, l.at = true, time.Now()
			for id, at := range l.stale {
				if at <= sent {
					delete(l.stale, id)
				}
			}
		}
		rc.mu.Unlock()
		return rows, nil // already in order, and the window may keep it
	case len(ids) > 0:
		// A session read whole is read through its view, whose patch is smaller than the row.
		var rows []manager.TaskSnapshot
		var rest []string
		for _, id := range ids {
			if !c.hasView(id) {
				rest = append(rest, id)
				continue
			}
			snap, ok, err := c.sessionSnapshot(ctx, id)
			if err != nil {
				return c.listAfter(err)
			}
			if ok {
				rows = append(rows, metaOf(snap))
			}
		}
		if len(rest) > 0 {
			var more []manager.TaskSnapshot
			if err := c.fetch(ctx, "SnapshotRows", []any{rest}, &more); err != nil {
				return c.listAfter(err)
			}
			rows = append(rows, more...)
		}
		rc.mu.Lock()
		if rc.resetAt <= sent && l.loaded {
			for _, id := range ids {
				delete(l.rows, id) // gone unless it came back
				if l.stale[id] <= sent {
					delete(l.stale, id)
				}
			}
			for _, r := range rows {
				l.rows[r.Task.ID] = r
			}
		}
		rc.mu.Unlock()
		c.count("SortedSnapshots", 0, true)
	default:
		c.count("SortedSnapshots", 0, true)
	}

	return c.verifyList(ctx, c.composeList(), sent), nil
}

// listAfter answers a list read that failed with err: with the rows the window last saw when the
// connection failed under it.
func (c *Client) listAfter(err error) ([]manager.TaskSnapshot, error) {
	c.cache.mu.Lock()
	have := c.cache.list.rows != nil
	c.cache.mu.Unlock()
	if IsConnectionError(err) && have {
		return c.composeList(), nil
	}
	return nil, err
}

// composeList sorts the list's rows into a new slice.
func (c *Client) composeList() []manager.TaskSnapshot {
	rc := c.cache
	rc.mu.Lock()
	out := make([]manager.TaskSnapshot, 0, len(rc.list.rows))
	for _, r := range rc.list.rows {
		out = append(out, r)
	}
	rc.mu.Unlock()
	manager.SortSnapshots(out)
	return out
}

// verifyList checks a list composed from cached rows against the whole list, when verifying
// (VerifyCache). A row that differs is explained only by an update about its session (or one
// about none) since the rows were composed, as sent.
func (c *Client) verifyList(ctx context.Context, composed []manager.TaskSnapshot, sent uint64) []manager.TaskSnapshot {
	c.mu.Lock()
	report := c.verify
	c.mu.Unlock()
	if report == nil {
		return composed
	}
	var fresh []manager.TaskSnapshot
	if err := c.fetch(ctx, "SortedSnapshots", nil, &fresh); err != nil {
		return composed
	}
	had := make(map[string][]byte, len(composed))
	for _, r := range composed {
		had[r.Task.ID], _ = json.Marshal(r)
	}
	var differ []string
	for _, r := range fresh {
		now, _ := json.Marshal(r)
		if !bytes.Equal(had[r.Task.ID], now) {
			differ = append(differ, r.Task.ID)
		}
		delete(had, r.Task.ID)
	}
	for id := range had {
		differ = append(differ, id)
	}
	if len(differ) == 0 {
		return composed
	}
	explained := func() bool {
		c.cache.mu.Lock()
		defer c.cache.mu.Unlock()
		for _, id := range differ {
			if !c.cache.changedSince(id, sent) {
				return false
			}
		}
		return true
	}
	deadline := time.Now().Add(200 * time.Millisecond)
	for !explained() {
		if time.Now().After(deadline) {
			sort.Strings(differ)
			report("SortedSnapshots", "rows changed with no update about their session: "+strings.Join(differ, ", "))
			return composed
		}
		time.Sleep(5 * time.Millisecond)
	}
	return fresh
}

// sessionSnapshot answers Snapshot: from the session's view while no update named it since, else
// by patching the view's timeline with what changed (TimelineSince).
func (c *Client) sessionSnapshot(ctx context.Context, taskID string) (manager.TaskSnapshot, bool, error) {
	rc := c.cache
	vs := &rc.views
	vs.fetch.Lock()
	defer vs.fetch.Unlock()

	rc.mu.Lock()
	v := vs.m[taskID]
	sent := rc.seq
	if v != nil && (rc.offline || v.current && time.Since(v.at) <= rc.maxAge) {
		snap := v.snap
		v.used = sent
		rc.mu.Unlock()
		c.count("Snapshot", 0, true)
		return c.verifySession(ctx, taskID, snap, sent), true, nil
	}
	var base uint64
	var baseSnap manager.TaskSnapshot
	if v != nil {
		base, baseSnap = v.token, v.snap
	}
	rc.mu.Unlock()

	var snap manager.TaskSnapshot
	var patch TimelinePatch
	var ok bool
	if err := c.fetch(ctx, "TimelineSince", []any{taskID, base}, &snap, &patch, &ok); err != nil {
		if IsConnectionError(err) && v != nil {
			return baseSnap, true, nil // what the window last saw
		}
		return manager.TaskSnapshot{}, false, err
	}
	if !ok {
		rc.mu.Lock()
		delete(vs.m, taskID)
		rc.mu.Unlock()
		return manager.TaskSnapshot{}, false, nil
	}
	items, applied := ApplyTimeline(base, baseSnap.Timeline, patch)
	if applied && patch.Base != 0 {
		applied = growTexts(baseSnap, &snap, patch.Grown)
	}
	if !applied { // patched against a base other than the one named: read it whole
		if err := c.fetch(ctx, "TimelineSince", []any{taskID, uint64(0)}, &snap, &patch, &ok); err != nil || !ok {
			return manager.TaskSnapshot{}, false, err
		}
		items = patch.Items
	}
	snap.Timeline = items
	rc.mu.Lock()
	vs.m[taskID] = &sessionView{snap: snap, token: patch.Token, current: !rc.changedSince(taskID, sent), at: time.Now(), used: sent}
	if len(vs.m) > maxSessionViews {
		oldest, at := "", sent+1
		for id, v := range vs.m {
			if id != taskID && v.used < at {
				oldest, at = id, v.used
			}
		}
		delete(vs.m, oldest)
	}
	rc.mu.Unlock()
	if patch.Base == 0 {
		return snap, true, nil
	}
	return c.verifySession(ctx, taskID, snap, sent), true, nil
}

// hasView reports whether the client keeps taskID's timeline.
func (c *Client) hasView(taskID string) bool {
	c.cache.mu.Lock()
	defer c.cache.mu.Unlock()
	return c.cache.views.m[taskID] != nil
}

// snapshotMeta answers SnapshotMeta from the session's view when there is one; else ok is false.
func (c *Client) snapshotMeta(ctx context.Context, taskID string) (snap manager.TaskSnapshot, found, ok bool, err error) {
	if !c.hasView(taskID) {
		return snap, false, false, nil
	}
	snap, found, err = c.sessionSnapshot(ctx, taskID)
	return metaOf(snap), found, true, err
}

// snapshotIfTimelineChanged answers SnapshotIfTimelineChanged the way the manager does, from the
// session's whole snapshot.
func (c *Client) snapshotIfTimelineChanged(ctx context.Context, taskID string, knownRev uint64) (manager.TaskSnapshot, bool, error) {
	snap, ok, err := c.sessionSnapshot(ctx, taskID)
	if !ok || err != nil {
		return snap, ok, err
	}
	if knownRev != 0 && snap.TimelineRev != 0 && snap.TimelineRev == knownRev {
		snap.TimelineOmitted = len(snap.Timeline) > 0
		snap.Timeline = nil
	}
	return snap, true, nil
}

// verifySession checks a session's snapshot, from its view or a patch, against the server, when
// verifying (VerifyCache). Only an update about the session since sent explains a difference.
func (c *Client) verifySession(ctx context.Context, taskID string, snap manager.TaskSnapshot, sent uint64) manager.TaskSnapshot {
	c.mu.Lock()
	report := c.verify
	c.mu.Unlock()
	if report == nil {
		return snap
	}
	var fresh manager.TaskSnapshot
	var ok bool
	if err := c.fetch(ctx, "Snapshot", []any{taskID}, &fresh, &ok); err != nil || !ok {
		return snap
	}
	was, _ := json.Marshal(snap)
	now, _ := json.Marshal(fresh)
	if bytes.Equal(was, now) {
		return snap
	}
	deadline := time.Now().Add(200 * time.Millisecond)
	for {
		c.cache.mu.Lock()
		explained := c.cache.changedSince(taskID, sent)
		c.cache.mu.Unlock()
		if explained {
			return fresh
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	report("Snapshot", fmt.Sprintf("%s: had …%s…, server now …%s…", taskID, around(was, now), around(now, was)))
	return snap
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
// Only an update that drops the very read explains a difference: for a session's read, one
// about that session (or about none). It also makes the test's window as current as the
// server: the server sends pending updates before each answer, so when such an update arrives
// during the check the window gets the fresh answer, as a real window would a moment later.
func (c *Client) VerifyCache(fn func(method, detail string)) {
	c.mu.Lock()
	c.verify = fn
	c.mu.Unlock()
}

// verifyHit checks a cache hit against the server. It returns the answer the window should get:
// the fresh one if an update explains the difference, else the cached one.
func (c *Client) verifyHit(ctx context.Context, call Call, e *cacheEntry) []json.RawMessage {
	c.mu.Lock()
	report := c.verify
	c.mu.Unlock()
	if report == nil {
		return e.results
	}
	call.ID = c.nextID.Add(1)
	fresh, err := c.t.RoundTrip(ctx, call)
	if err != nil || fresh.Err != nil || equalResults(e.results, fresh.Results) {
		return e.results
	}
	// Updates a change caused arrive before the answer that shows it; give one that a change
	// raised a moment after (from another goroutine) a little time.
	deadline := time.Now().Add(200 * time.Millisecond)
	for {
		if c.cache.wasDropped(e) {
			return fresh.Results
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	args, _ := json.Marshal(call.Args)
	was, now := joinRaw(e.results), joinRaw(fresh.Results)
	report(call.Method, fmt.Sprintf("args %s: cached …%s…, server now …%s…", clip(args), around(was, now), around(now, was)))
	return e.results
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
