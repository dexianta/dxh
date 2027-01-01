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

// The live and offline maps share payloads. Bound retained key and payload
// bytes too, since even a handful of artifact reads can be large.
const maxAnswerBytes = 32 << 20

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

// commandMethods are mutating methods whose completion requires subsequent invalidated reads
// on this window to fetch synchronously once (read-your-own-writes consistency) rather than
// serving pre-command stale data via stale-while-revalidate. Read-only helpers in Commands
// (QueuedDraft) and temp uploads (UploadAttachments) are excluded so they never disable SWR.
var commandMethods = func() map[string]bool {
	t := reflect.TypeOf((*Commands)(nil)).Elem()
	m := make(map[string]bool, t.NumMethod()+3)
	for i := 0; i < t.NumMethod(); i++ {
		m[t.Method(i).Name] = true
	}
	delete(m, "QueuedDraft")
	delete(m, "UploadAttachments")
	delete(m, "GCWorktrees")
	m["LoadOlderHistory"] = true
	m["TrimTimelineWindow"] = true
	m["ResumeAfterReload"] = true
	return m
}()

// refreshRetryBackoff bounds background SWR retries after a transport/server error so a
// stalled remote link never spawns goroutines on every UI tick.
const refreshRetryBackoff = 2 * time.Second

type lastCacheAnswer struct {
	bytes    int
	results  []json.RawMessage
	gen      uint64 // per-domain gen (or rc.seq for domTask) when the read was sent
	cmdEpoch uint64 // scoped command epoch when the read was sent
	connGen  uint64 // rc.connGen when the read was sent
}

type refreshFlight struct {
	connGen uint64
	done    chan struct{}
}

func methodFromKey(key string) string {
	if i := strings.IndexByte(key, 0); i >= 0 {
		return key[:i]
	}
	return key
}

type cacheDomain uint8

const (
	domGeneral cacheDomain = iota // fail-safe default: Counts, OpenSessions, FindTaskByNameOrID, unknown keys
	domTask                       // per-task reads (SnapshotMeta without view, BackgroundWork, ReadArtifact)
	domHQTopics
	domCron         // CronList, CronGet, CronRuns
	domParked       // ListParked, GetParked
	domUsage        // ProviderUsageSnapshot
	domPerms        // ProviderPermissions
	domSettings     // Theme, Setting, SettingKeysWithPrefix, BackgroundFirst, SubagentGCHours, RemoteConfig
	domFolders      // PinnedFolders, ArchivedFolders
	domSessionMeta  // AllSessionMeta, SessionMeta
	domKilledNative // KilledNative, IsKilledNative
	domLinkedNative // AllLinkedNativeKeys, AllInterruptedWork
	domDraining     // Draining
	domStatic       // InstalledHarnesses (TTL-bound)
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
	case "ListHQTopics", "GetHQTopic", "ListHQEntries", "SearchHQ", "BuildHQIndex":
		return domHQTopics
	case "CronList", "CronGet", "CronRuns":
		return domCron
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
	case domHQTopics:
		return u.Kind == manager.UpdateHQTopics || u.Kind == "tasks"
	case domCron:
		return u.Kind == manager.UpdateCron
	case domParked:
		return u.Kind == "parked" || u.Kind == "tasks"
	case domUsage:
		return u.Kind == "usage"
	case domPerms:
		return u.Kind == "permissions" || u.Kind == manager.UpdateSettings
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
	swr        bool                    // remote client: serve stale cache on background/TTL invalidations & refresh async
	connGen    uint64                  // bumped on reconnect (clear) so pre-reconnect completions never pollute new link
	gen        [numCacheDomains]uint64 // per-domain invalidation counters
	entries    map[string]*cacheEntry

	// Scoped read-your-own-writes epochs: an unrelated command (e.g. RefreshUsage) or a
	// per-task command on task A only bumps its own read family and never disables SWR on
	// unrelated tasks or catalog metadata.
	epochTasks    uint64 // list-wide structural changes (Create/Kill/Spawn/Fork/Import/Perms)
	epochList     uint64 // list-row changes (any task mutation that affects SortedSnapshots rows)
	taskEpochs    map[string]uint64
	epochMeta     uint64
	epochFolders  uint64
	epochHQTopics uint64
	epochCron     uint64
	epochParked   uint64
	epochPerms    uint64
	epochSettings uint64
	epochUsage    uint64

	offline           bool // cut off from the server: reads answer from what was last seen
	answerBytes       int
	last              map[string]lastCacheAnswer // every read's last answer, for offline + SWR
	refreshing        map[string]*refreshFlight  // in-flight background SWR/warm refresh -> flight
	refreshRetryAfter map[string]time.Time       // backoff after a failed background SWR refresh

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
	fetch    chan struct{} // 1-buffered semaphore: one read of the list at a time, context-cancellable
	rows     map[string]manager.TaskSnapshot
	rowSeq   map[string]uint64 // rc.seq of the fetch that last wrote or deleted each row (prevents older list fetch clobbering/resurrecting newer view)
	loaded   bool              // rows hold the whole list
	at       time.Time         // when the whole list was last read
	cmdEpoch uint64            // rc.epochTasks+rc.epochList when rows were last refreshed
	connGen  uint64            // rc.connGen when rows were last refreshed
	stale    map[string]uint64 // sessions whose row changed since, by the seq of the update
}

// sessionViews are the sessions read whole (Snapshot), with their timelines, which the next
// read patches (TimelineSince). Guarded by readCache.mu.
type sessionViews struct {
	fetch chan struct{} // 1-buffered semaphore: one TimelineSince at a time, context-cancellable
	m     map[string]*sessionView
}

func acquireFetch(ctx context.Context, sem chan struct{}) error {
	if ctx.Done() == nil {
		sem <- struct{}{}
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type sessionView struct {
	snap     manager.TaskSnapshot // with the whole timeline; never written into once stored
	token    uint64               // names snap.Timeline to the server
	current  bool                 // no update about the session since snap was read
	at       time.Time            // when snap was read: after cacheMaxAge it's patched anyway
	seq      uint64               // readCache.seq when snap was fetched (protects against older cold list fetches)
	used     uint64               // readCache.seq when last read, to forget the least recently used
	cmdEpoch uint64               // scoped epoch when snap was last fetched
	connGen  uint64               // rc.connGen when snap was last fetched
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
		maxAge:            entryTTL,
		listMaxAge:        listTTL,
		entries:           map[string]*cacheEntry{},
		taskEpochs:        map[string]uint64{},
		last:              map[string]lastCacheAnswer{},
		refreshing:        map[string]*refreshFlight{},
		refreshRetryAfter: map[string]time.Time{},
		touched:           map[string]uint64{},
		list:              sessionList{fetch: make(chan struct{}, 1), rowSeq: map[string]uint64{}, stale: map[string]uint64{}},
		views:             sessionViews{fetch: make(chan struct{}, 1), m: map[string]*sessionView{}},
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
			return &cacheEntry{results: r.results}, true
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

func (rc *readCache) cmdEpochForLocked(method, taskID string) uint64 {
	if taskID != "" {
		return rc.epochTasks + rc.taskEpochs[taskID]
	}
	switch method {
	case "SortedSnapshots", "SnapshotRows", "Counts", "OpenSessions",
		"AllLinkedNativeKeys", "FindTaskByNameOrID", "AllInterruptedWork":
		return rc.epochTasks + rc.epochList
	case "SessionMeta", "AllSessionMeta":
		return rc.epochMeta
	case "IsKilledNative", "KilledNative":
		return rc.epochTasks + rc.epochMeta
	case "PinnedFolders", "ArchivedFolders":
		return rc.epochFolders + rc.epochSettings
	case "ListHQTopics", "GetHQTopic", "ListHQEntries", "SearchHQ", "BuildHQIndex":
		return rc.epochHQTopics + rc.epochTasks
	case "CronList", "CronGet", "CronRuns":
		return rc.epochCron
	case "ListParked", "GetParked":
		return rc.epochParked + rc.epochTasks
	case "ProviderUsageSnapshot":
		return rc.epochUsage
	case "ProviderPermissions":
		return rc.epochPerms + rc.epochSettings
	case "Setting", "SettingKeysWithPrefix", "Theme", "BackgroundFirst", "SubagentGCHours", "RemoteConfig":
		return rc.epochSettings + rc.epochPerms + rc.epochFolders
	case "Draining", "InstalledHarnesses":
		return 0
	default:
		return rc.epochTasks + rc.epochList + rc.epochMeta + rc.epochFolders + rc.epochParked + rc.epochPerms + rc.epochSettings + rc.epochUsage
	}
}

func (rc *readCache) readMark(key, taskID string) (gen, cmdEpoch, connGen uint64) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	dom := domainForKey(key, taskID)
	if dom == domTask {
		gen = rc.seq
	} else {
		gen = rc.gen[dom]
	}
	return gen, rc.cmdEpochForLocked(methodFromKey(key), taskID), rc.connGen
}

// noteCommand advances only the read-your-own-writes epoch(s) affected by method.
func (rc *readCache) noteCommand(method string, args []any) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	taskID := ""
	if names := paramNames[method]; len(names) > 0 && len(args) > 0 {
		switch names[0] {
		case "taskID", "parentTaskID":
			taskID, _ = args[0].(string)
		case "selection":
			if sel, ok := args[0].(QueueSelection); ok {
				taskID = sel.TaskID
			}
		}
	}
	switch method {
	case "UpsertHQTopic", "DeleteHQTopic", "LinkTaskToHQTopic", "AddHQEntry",
		"RefreshHQTopics", "ReparentTask", "SpawnSession":
		rc.epochHQTopics++
		rc.gen[domHQTopics]++
		for key, entry := range rc.entries {
			if entry.domain == domHQTopics {
				entry.dropped = true
				delete(rc.entries, key)
			}
		}
	}
	switch method {
	case "UpsertHQTopic", "DeleteHQTopic", "LinkTaskToHQTopic", "AddHQEntry", "RefreshHQTopics":
	case "CronCreate", "CronUpdate", "CronSetEnabled", "CronDelete", "CronRunNow":
		// The window reads the jobs again as soon as the command returns. A session a run
		// started arrives through its own updates.
		rc.epochCron++
		rc.invalidateLocked(manager.Update{Kind: manager.UpdateCron})
	case "ClearHQFresh":
		// The window reindexes the thread as soon as the command returns.
		rc.epochTasks++
		rc.epochSettings++
		rc.epochHQTopics++
		rc.invalidateLocked(manager.Update{Kind: manager.UpdateSettings})
		rc.invalidateLocked(manager.Update{Kind: "tasks"})
	case "RefreshUsage":
		rc.epochUsage++
	case "MarkSessionSeen", "MarkSessionUnread", "DismissSessionQuestion", "ToggleSessionPin":
		rc.epochMeta++
	case "ToggleFolderPin", "ToggleFolderArchive":
		rc.epochFolders++
		rc.epochSettings++
	case "SaveNote", "UpdateNote", "QuickPark", "DeleteParked":
		rc.epochParked++
	case "AddSystemNote", "ParkTask", "LoadParkedIntoTask":
		rc.epochParked++
		if taskID != "" {
			rc.taskEpochs[taskID]++
		}
		rc.epochList++
	case "SaveSetting", "SetTheme", "SetBackgroundFirst", "SetSubagentGCHours", "SetRemoteConfig":
		rc.epochSettings++
	case "SetProviderPermissions":
		rc.epochPerms++
		rc.epochTasks++
	case "KillTask":
		rc.epochTasks++
		rc.epochMeta++
		if taskID != "" {
			rc.taskEpochs[taskID]++
		}
	case "TrimTimelineWindow", "LoadOlderHistory":
		if taskID != "" {
			rc.taskEpochs[taskID]++
		}
	case "SendPrompt", "SendPromptWithAttachments", "SendPromptNowWithAttachments", "SendPromptForceWithAttachments",
		"SendQueuedNow", "RemoveQueuedPrompt", "PopQueuedPrompt", "CancelTurn", "RespondInput",
		"CompactTask", "SyncHistory", "SetTaskModelEffort", "SetPermissionMode", "TogglePermissionMode",
		"RenameTask":
		if taskID != "" {
			rc.taskEpochs[taskID]++
			rc.epochList++
		} else {
			rc.epochTasks++
		}
	default:
		rc.epochTasks++
		if taskID != "" {
			rc.taskEpochs[taskID]++
		}
	}
}

// staleForSWR returns a prior cached answer eligible for stale-while-revalidate when rc.swr is
// enabled, the answer belongs to the current connection generation, and no local command affecting
// this read family has completed since that answer was fetched.
func (rc *readCache) staleForSWR(key, taskID string) ([]json.RawMessage, bool, bool, uint64) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if !rc.swr || rc.offline {
		return nil, false, false, 0
	}
	r, ok := rc.last[key]
	if !ok || r.connGen != rc.connGen || r.cmdEpoch != rc.cmdEpochForLocked(methodFromKey(key), taskID) {
		return nil, false, false, 0
	}
	needBG := rc.tryBeginRefreshLocked("read:" + key)
	return r.results, true, needBG, rc.connGen
}

func (rc *readCache) tryBeginRefreshLocked(rk string) bool {
	if f, active := rc.refreshing[rk]; active && f.connGen == rc.connGen {
		return false
	}
	if until, ok := rc.refreshRetryAfter[rk]; ok && time.Now().Before(until) {
		return false
	}
	rc.refreshing[rk] = &refreshFlight{connGen: rc.connGen, done: make(chan struct{})}
	return true
}

func (rc *readCache) endRefresh(rk string, connGen uint64, err error) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if f, active := rc.refreshing[rk]; active && f.connGen == connGen {
		delete(rc.refreshing, rk)
		close(f.done)
	}
	if rc.connGen != connGen {
		return
	}
	now := time.Now()
	if err != nil {
		rc.refreshRetryAfter[rk] = now.Add(refreshRetryBackoff)
		if len(rc.refreshRetryAfter) > 64 {
			for k, until := range rc.refreshRetryAfter {
				if !now.Before(until) {
					delete(rc.refreshRetryAfter, k)
				}
			}
		}
	} else {
		delete(rc.refreshRetryAfter, rk)
	}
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
	epoch, connGen := rc.cmdEpochForLocked(methodFromKey(key), taskID), rc.connGen
	rc.mu.Unlock()
	rc.putAt(key, taskID, results, gen, epoch, connGen)
}

func (rc *readCache) putAt(key, taskID string, results []json.RawMessage, sentGen, sentEpoch, sentConnGen uint64) (installed, superseded bool) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.connGen != sentConnGen {
		return false, false // obsolete completion from a previous connection
	}
	if prev, ok := rc.last[key]; ok && prev.connGen == sentConnGen && prev.gen > sentGen {
		return false, true
	}
	size := len(key)
	for _, raw := range results {
		size += cap(raw)
	}
	rc.forgetAnswerLocked(key)
	if size > maxAnswerBytes {
		return false, false
	}
	if len(rc.last) >= maxLastAnswers || rc.answerBytes+size > maxAnswerBytes {
		// Evict in batches to amortize map scans under sustained churn.
		for k := range rc.last {
			rc.forgetAnswerLocked(k)
			if len(rc.last) <= maxLastAnswers*9/10 && rc.answerBytes+size <= maxAnswerBytes {
				break
			}
		}
	}
	rc.last[key] = lastCacheAnswer{bytes: size, results: results, gen: sentGen, cmdEpoch: sentEpoch, connGen: sentConnGen}
	rc.answerBytes += size
	dom := domainForKey(key, taskID)
	if dom == domTask {
		if rc.changedSince(taskID, sentGen) {
			return false, true
		}
	} else if rc.gen[dom] != sentGen {
		return false, true
	}
	rc.entries[key] = &cacheEntry{results: results, taskID: taskID, domain: dom, at: time.Now()}
	return true, false
}

func (rc *readCache) forgetAnswerLocked(key string) {
	rc.answerBytes -= rc.last[key].bytes
	delete(rc.last, key)
	delete(rc.entries, key)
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
	return r.results, ok
}

func (rc *readCache) invalidate(u manager.Update) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	rc.invalidateLocked(u)
}

func (rc *readCache) invalidateLocked(u manager.Update) {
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
	rc.connGen++
	for d := cacheDomain(0); d < numCacheDomains; d++ {
		rc.gen[d]++
	}
	for _, e := range rc.entries {
		e.dropped = true
	}
	rc.entries = map[string]*cacheEntry{}
	for _, f := range rc.refreshing {
		close(f.done)
	}
	rc.refreshing = map[string]*refreshFlight{}
	rc.refreshRetryAfter = map[string]time.Time{}
	rc.offline = false
	rc.seq++
	rc.resetAt = rc.seq
	rc.list.loaded = false
	rc.list.rowSeq = map[string]uint64{}
	rc.views.m = map[string]*sessionView{} // the server that knew their tokens is gone
}

func (c *Client) isVerifying() bool {
	c.mu.Lock()
	v := c.verify != nil
	c.mu.Unlock()
	return v
}

func (c *Client) isClosed() bool {
	done := c.Done()
	if done == nil {
		return false
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func (c *Client) notifyCacheRefresh(target string) {
	if c.onRefresh != nil && !c.isClosed() {
		c.onRefresh(target)
	}
}

func cacheRefreshTarget(method, taskID string) string {
	switch method {
	case "ProviderUsageSnapshot":
		return "usage"
	case "Draining":
		return "draining"
	case "SessionMeta", "AllSessionMeta":
		return "meta"
	default:
		return taskID
	}
}

// sortedSnapshots answers SortedSnapshots from the list's rows, refreshing the rows of the
// sessions updates named since, or the whole list when an update named none or it expired.
// On remote clients (rc.swr), stale rows triggered by background updates or TTL expiry are
// returned immediately in 0ms while one deduplicated background goroutine refreshes them.
func (c *Client) sortedSnapshots(ctx context.Context) ([]manager.TaskSnapshot, error) {
	rc := c.cache
	l := &rc.list
	verifying := c.isVerifying()

	// Fast path under rc.mu only (never blocks on l.fetch.Lock during an in-flight RPC).
	rc.mu.Lock()
	if l.rows != nil {
		if rc.offline {
			rc.mu.Unlock()
			return c.composeList(), nil
		}
		fresh := l.loaded && l.connGen == rc.connGen && time.Since(l.at) <= rc.listMaxAge && len(l.stale) == 0
		if fresh && !verifying {
			rc.mu.Unlock()
			c.count("SortedSnapshots", 0, true)
			return c.composeList(), nil
		}
		if rc.swr && !verifying && l.connGen == rc.connGen && l.cmdEpoch == rc.epochTasks+rc.epochList {
			connGen := rc.connGen
			needBG := !c.isClosed() && rc.tryBeginRefreshLocked("list")
			rc.mu.Unlock()
			if needBG {
				go c.refreshSortedSnapshotsBG(connGen)
			}
			c.count("SortedSnapshots", 0, true)
			return c.composeList(), nil
		}
	}
	rc.mu.Unlock()

	rows, _, err := c.sortedSnapshotsSync(ctx, true)
	return rows, err
}

func (c *Client) refreshSortedSnapshotsBG(connGen uint64) {
	var installed bool
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		_, installed, err = c.sortedSnapshotsSync(context.Background(), false)
		if err != nil || installed || c.isClosed() {
			break
		}
		c.cache.mu.Lock()
		sameConn := c.cache.connGen == connGen
		stillStale := sameConn && (!c.cache.list.loaded || len(c.cache.list.stale) > 0)
		c.cache.mu.Unlock()
		if !stillStale {
			break
		}
	}
	c.cache.endRefresh("list", connGen, err)
	if err == nil && installed {
		c.notifyCacheRefresh("list")
	}
}

// warmList refreshes SortedSnapshots using ctx without spawning detached background SWR
// goroutines. If a refresh is already active on this connection generation, it returns the
// currently cached list immediately.
func (c *Client) warmList(ctx context.Context) ([]manager.TaskSnapshot, error) {
	rc := c.cache
	l := &rc.list
	rc.mu.Lock()
	if l.rows != nil && l.loaded && l.connGen == rc.connGen && time.Since(l.at) <= rc.listMaxAge && len(l.stale) == 0 {
		rc.mu.Unlock()
		return c.composeList(), nil
	}
	connGen := rc.connGen
	if !rc.tryBeginRefreshLocked("list") {
		rc.mu.Unlock()
		return c.composeList(), nil
	}
	rc.mu.Unlock()

	rows, installed, err := c.sortedSnapshotsSync(ctx, false)
	rc.endRefresh("list", connGen, err)
	if err == nil && installed {
		c.notifyCacheRefresh("list")
	}
	return rows, err
}

// warmView refreshes Snapshot(taskID) using ctx without spawning detached background SWR
// goroutines.
func (c *Client) warmView(ctx context.Context, taskID string) error {
	rc := c.cache
	rc.mu.Lock()
	if v := rc.views.m[taskID]; v != nil && v.current && v.connGen == rc.connGen && time.Since(v.at) <= rc.maxAge {
		rc.mu.Unlock()
		return nil
	}
	connGen := rc.connGen
	rk := "view:" + taskID
	if !rc.tryBeginRefreshLocked(rk) {
		rc.mu.Unlock()
		return nil
	}
	rc.mu.Unlock()

	_, _, installed, err := c.sessionSnapshotSync(ctx, taskID, false)
	rc.endRefresh(rk, connGen, err)
	if err == nil && installed {
		c.notifyCacheRefresh(taskID)
	}
	return err
}

func (c *Client) sortedSnapshotsSync(ctx context.Context, allowOfflineFallback bool) ([]manager.TaskSnapshot, bool, error) {
	rc := c.cache
	l := &rc.list
	if err := acquireFetch(ctx, l.fetch); err != nil {
		return nil, false, err
	}
	defer func() { <-l.fetch }()

	rc.mu.Lock()
	if rc.offline && l.rows != nil {
		rc.mu.Unlock()
		if allowOfflineFallback {
			return c.composeList(), false, nil
		}
		return nil, false, ErrReconnecting
	}
	whole := !l.loaded || l.connGen != rc.connGen || time.Since(l.at) > rc.listMaxAge
	var ids []string
	if !whole {
		for id := range l.stale {
			ids = append(ids, id)
		}
	}
	sent, sentEpoch, sentConnGen := rc.seq, rc.epochTasks+rc.epochList, rc.connGen
	rc.mu.Unlock()

	switch {
	case whole:
		var rows []manager.TaskSnapshot
		if err := c.fetch(ctx, "SortedSnapshots", nil, &rows); err != nil {
			if allowOfflineFallback {
				fallback, ferr := c.listAfter(err)
				return fallback, false, ferr
			}
			return nil, false, err
		}
		installed := false
		rc.mu.Lock()
		if rc.connGen == sentConnGen && rc.resetAt <= sent {
			if l.rows == nil || l.connGen != sentConnGen {
				l.rows = make(map[string]manager.TaskSnapshot, len(rows))
			}
			// Preserve existing rowSeq tombstones/sequences for the current connGen (clear()
			// resets rowSeq on reconnect) so a cold list fetch cannot resurrect a task deleted
			// or overwrite a view updated while the cold list fetch was in flight.
			if l.rowSeq == nil {
				l.rowSeq = make(map[string]uint64, len(rows))
			}
			seen := make(map[string]struct{}, len(rows))
			for _, r := range rows {
				seen[r.Task.ID] = struct{}{}
				if sent >= l.rowSeq[r.Task.ID] {
					if v := rc.views.m[r.Task.ID]; v != nil && v.connGen == sentConnGen && v.seq > sent {
						l.rows[r.Task.ID] = metaOf(v.snap)
						l.rowSeq[r.Task.ID] = v.seq
					} else {
						l.rows[r.Task.ID] = r
						l.rowSeq[r.Task.ID] = sent
					}
				}
			}
			for id := range l.rows {
				if _, ok := seen[id]; !ok && sent >= l.rowSeq[id] {
					delete(l.rows, id)
					l.rowSeq[id] = sent // keep tombstone so older fetches cannot resurrect deleted row
				}
			}
			l.loaded, l.at, l.cmdEpoch, l.connGen = true, time.Now(), sentEpoch, sentConnGen
			for id, at := range l.stale {
				if at <= sent {
					delete(l.stale, id)
				}
			}
			installed = true
		}
		rc.mu.Unlock()
		if installed {
			return c.composeList(), true, nil
		}
		return rows, false, nil
	case len(ids) > 0:
		// A session read whole is read through its view, whose patch is smaller than the row.
		var rows []manager.TaskSnapshot
		var rest []string
		for _, id := range ids {
			if !c.hasView(id) {
				rest = append(rest, id)
				continue
			}
			snap, ok, _, err := c.sessionSnapshotSync(ctx, id, allowOfflineFallback)
			if err != nil {
				if allowOfflineFallback {
					fallback, ferr := c.listAfter(err)
					return fallback, false, ferr
				}
				return nil, false, err
			}
			if ok {
				rows = append(rows, metaOf(snap))
			}
		}
		if len(rest) > 0 {
			var more []manager.TaskSnapshot
			if err := c.fetch(ctx, "SnapshotRows", []any{rest}, &more); err != nil {
				if allowOfflineFallback {
					fallback, ferr := c.listAfter(err)
					return fallback, false, ferr
				}
				return nil, false, err
			}
			rows = append(rows, more...)
		}
		byID := make(map[string]manager.TaskSnapshot, len(rows))
		for _, r := range rows {
			byID[r.Task.ID] = r
		}
		installed := false
		rc.mu.Lock()
		if rc.connGen == sentConnGen && rc.resetAt <= sent && l.loaded && l.connGen == sentConnGen {
			if l.rowSeq == nil {
				l.rowSeq = make(map[string]uint64, len(l.rows))
			}
			for _, id := range ids {
				if sent >= l.rowSeq[id] {
					if r, ok := byID[id]; ok {
						l.rows[id] = r
						l.rowSeq[id] = sent
					} else {
						delete(l.rows, id)
						l.rowSeq[id] = sent // keep tombstone so older fetches cannot resurrect deleted row
					}
				}
				if l.stale[id] <= sent {
					delete(l.stale, id)
				}
			}
			l.cmdEpoch = sentEpoch
			installed = true
		}
		rc.mu.Unlock()
		c.count("SortedSnapshots", 0, true)
		return c.verifyList(ctx, c.composeList(), sent), installed, nil
	default:
		rc.mu.Lock()
		if rc.connGen == sentConnGen && l.connGen == sentConnGen {
			l.cmdEpoch = sentEpoch
		}
		rc.mu.Unlock()
		c.count("SortedSnapshots", 0, true)
		return c.verifyList(ctx, c.composeList(), sent), false, nil
	}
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
// by patching the view's timeline with what changed (TimelineSince). On remote clients (rc.swr),
// stale views from streaming updates or TTL expiry return immediately in 0ms while one
// deduplicated background goroutine fetches the delta patch.
func (c *Client) sessionSnapshot(ctx context.Context, taskID string) (manager.TaskSnapshot, bool, error) {
	rc := c.cache
	verifying := c.isVerifying()

	// Fast path under rc.mu only (never blocks on vs.fetch.Lock during an in-flight RPC).
	rc.mu.Lock()
	if v := rc.views.m[taskID]; v != nil {
		sent := rc.seq
		if rc.offline {
			snap := v.snap
			v.used = sent
			rc.mu.Unlock()
			c.count("Snapshot", 0, true)
			return snap, true, nil
		}
		fresh := v.current && v.connGen == rc.connGen && time.Since(v.at) <= rc.maxAge
		if fresh && !verifying {
			snap := v.snap
			v.used = sent
			rc.mu.Unlock()
			c.count("Snapshot", 0, true)
			return snap, true, nil
		}
		if rc.swr && !verifying && v.connGen == rc.connGen && v.cmdEpoch == rc.cmdEpochForLocked("Snapshot", taskID) {
			snap := v.snap
			v.used = sent
			connGen := rc.connGen
			needBG := !c.isClosed() && rc.tryBeginRefreshLocked("view:"+taskID)
			rc.mu.Unlock()
			if needBG {
				go c.refreshSessionViewBG(taskID, connGen)
			}
			c.count("Snapshot", 0, true)
			return snap, true, nil
		}
	}
	rc.mu.Unlock()

	snap, ok, _, err := c.sessionSnapshotSync(ctx, taskID, true)
	return snap, ok, err
}

func (c *Client) refreshSessionViewBG(taskID string, connGen uint64) {
	_, _, installed, err := c.sessionSnapshotSync(context.Background(), taskID, false)
	c.cache.endRefresh("view:"+taskID, connGen, err)
	if err == nil && installed {
		c.notifyCacheRefresh(taskID)
	}
}

func (c *Client) sessionSnapshotSync(ctx context.Context, taskID string, allowOfflineFallback bool) (manager.TaskSnapshot, bool, bool, error) {
	rc := c.cache
	vs := &rc.views
	if err := acquireFetch(ctx, vs.fetch); err != nil {
		return manager.TaskSnapshot{}, false, false, err
	}
	defer func() { <-vs.fetch }()

	rc.mu.Lock()
	v := vs.m[taskID]
	sent, sentEpoch, sentConnGen := rc.seq, rc.cmdEpochForLocked("Snapshot", taskID), rc.connGen
	if v != nil && (rc.offline || (v.current && v.connGen == sentConnGen && time.Since(v.at) <= rc.maxAge)) {
		snap := v.snap
		v.used = sent
		v.cmdEpoch = sentEpoch
		rc.mu.Unlock()
		c.count("Snapshot", 0, true)
		return c.verifySession(ctx, taskID, snap, sent), true, false, nil
	}
	var base uint64
	var baseSnap manager.TaskSnapshot
	if v != nil && v.connGen == sentConnGen {
		base, baseSnap = v.token, v.snap
	}
	rc.mu.Unlock()

	var snap manager.TaskSnapshot
	var patch TimelinePatch
	var ok bool
	if err := c.fetch(ctx, "TimelineSince", []any{taskID, base}, &snap, &patch, &ok); err != nil {
		if allowOfflineFallback && IsConnectionError(err) && v != nil {
			return baseSnap, true, false, nil // what the window last saw
		}
		return manager.TaskSnapshot{}, false, false, err
	}
	if !ok {
		installed := false
		rc.mu.Lock()
		if rc.connGen == sentConnGen {
			delete(vs.m, taskID)
			// Always retain the deletion tombstone for the current connGen, even before
			// rc.list.loaded becomes true, so an in-flight cold whole-list fetch cannot
			// resurrect this deleted task.
			if rc.list.rowSeq == nil {
				rc.list.rowSeq = make(map[string]uint64)
			}
			if sent >= rc.list.rowSeq[taskID] {
				if rc.list.rows != nil && rc.list.connGen == sentConnGen {
					delete(rc.list.rows, taskID)
				}
				rc.list.rowSeq[taskID] = sent
			}
			if rc.list.stale[taskID] <= sent {
				delete(rc.list.stale, taskID)
			}
			installed = true
		}
		rc.mu.Unlock()
		return manager.TaskSnapshot{}, false, installed, nil
	}
	items, applied := ApplyTimeline(base, baseSnap.Timeline, patch)
	if applied && patch.Base != 0 {
		applied = growTexts(baseSnap, &snap, patch.Grown)
	}
	if !applied { // patched against a base other than the one named: read it whole
		if err := c.fetch(ctx, "TimelineSince", []any{taskID, uint64(0)}, &snap, &patch, &ok); err != nil || !ok {
			return manager.TaskSnapshot{}, false, false, err
		}
		items = patch.Items
	}
	snap.Timeline = items
	installed := false
	rc.mu.Lock()
	if rc.connGen == sentConnGen {
		vs.m[taskID] = &sessionView{
			snap:     snap,
			token:    patch.Token,
			current:  !rc.changedSince(taskID, sent),
			at:       time.Now(),
			seq:      sent,
			used:     sent,
			cmdEpoch: sentEpoch,
			connGen:  sentConnGen,
		}
		// Keep the list row in sync with the refreshed view (guarded by rowSeq so an older
		// fetch can never overwrite a newer row).
		if rc.list.loaded && rc.list.rows != nil && rc.list.connGen == sentConnGen && rc.resetAt <= sent {
			if rc.list.rowSeq == nil {
				rc.list.rowSeq = make(map[string]uint64, len(rc.list.rows))
			}
			if sent >= rc.list.rowSeq[taskID] {
				rc.list.rows[taskID] = metaOf(snap)
				rc.list.rowSeq[taskID] = sent
			}
			if rc.list.stale[taskID] <= sent {
				delete(rc.list.stale, taskID)
			}
		}
		if len(vs.m) > maxSessionViews {
			oldest, at := "", sent+1
			for id, v := range vs.m {
				if id != taskID && v.used < at {
					oldest, at = id, v.used
				}
			}
			delete(vs.m, oldest)
		}
		installed = true
	}
	rc.mu.Unlock()
	if patch.Base == 0 {
		return snap, true, installed, nil
	}
	return c.verifySession(ctx, taskID, snap, sent), true, installed, nil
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
