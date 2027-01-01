package host

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/workspace"
)

const (
	// maxWindowsPerPeer bounds concurrent /api/peer/window sessions from a single peer so one
	// peer cannot exhaust the host's call budget.
	maxWindowsPerPeer = 8
	// maxPeerUploadsPerConn and maxPeerUploadBytesPerConn bound uploads over one peer window.
	maxPeerUploadsPerConn     = 64
	maxPeerUploadBytesPerConn = 128 << 20
)

// Proxy remote keepalive timings (vars for tests).
var (
	proxyRemotePingEvery   = 15 * time.Second
	proxyRemotePingTimeout = 10 * time.Second
)

type cachedRepoRoot struct {
	top string
	at  time.Time
}

type cachedDiscovery struct {
	sessions []discover.Session
	at       time.Time
}

// peerScopedBackend exposes backend.Backend to an authenticated remote peer over
// /api/peer/window. It intentionally does NOT embed *Conn: every method of backend.Backend
// is declared explicitly here so any future Backend method fails to compile until its peer
// authorization policy is decided.
type peerScopedBackend struct {
	l        *Local
	conn     *Conn
	initPeer store.PeerRecord // authenticated record at connect time (used when peer has no store row, e.g. relay)

	mu             sync.Mutex
	allowedUploads map[string]struct{}
	uploadCount    int
	uploadBytes    int64
	repoRootCache  map[string]cachedRepoRoot
	discoverCache  map[core.Harness]cachedDiscovery
	seenTasks      map[string]struct{}
	seenParked     map[string]struct{}
	peerCache      store.PeerRecord
	peerCacheAt    time.Time
	peerCacheOK    bool

	filterOnce      sync.Once
	closeFilterOnce sync.Once
	filterDone      chan struct{}
	filteredUpdates *backend.UpdateQueue
}

var (
	_ backend.Backend      = (*peerScopedBackend)(nil)
	_ backend.UpdateSource = (*peerScopedBackend)(nil)
	_ backend.UpdateFilter = (*peerScopedBackend)(nil)
)

func newPeerScopedBackend(l *Local, c *Conn, p store.PeerRecord) *peerScopedBackend {
	return &peerScopedBackend{
		l:               l,
		conn:            c,
		initPeer:        p,
		allowedUploads:  make(map[string]struct{}),
		repoRootCache:   make(map[string]cachedRepoRoot),
		discoverCache:   make(map[core.Harness]cachedDiscovery),
		seenTasks:       make(map[string]struct{}),
		seenParked:      make(map[string]struct{}),
		filterDone:      make(chan struct{}),
		filteredUpdates: backend.NewUpdateQueue(),
	}
}

func (b *peerScopedBackend) markSeenTask(taskID string) {
	if taskID == "" {
		return
	}
	b.mu.Lock()
	b.seenTasks[taskID] = struct{}{}
	b.mu.Unlock()
}

func (b *peerScopedBackend) consumeSeenTask(taskID string) bool {
	if taskID == "" {
		return false
	}
	b.mu.Lock()
	_, ok := b.seenTasks[taskID]
	delete(b.seenTasks, taskID)
	b.mu.Unlock()
	return ok
}

func (b *peerScopedBackend) markSeenParked(id string) {
	if id == "" {
		return
	}
	b.mu.Lock()
	b.seenParked[id] = struct{}{}
	b.mu.Unlock()
}

func (b *peerScopedBackend) consumeSeenParked(id string) bool {
	if id == "" {
		return false
	}
	b.mu.Lock()
	_, ok := b.seenParked[id]
	delete(b.seenParked, id)
	b.mu.Unlock()
	return ok
}

func (b *peerScopedBackend) AllowUpdate(u manager.Update) bool {
	if u.Kind == manager.UpdatePeers {
		b.mu.Lock()
		b.peerCacheOK = false
		b.mu.Unlock()
		return false
	}
	switch u.Kind {
	case manager.UpdateRemote:
		return false
	case manager.UpdateHQTopics, manager.UpdateCron:
		return true
	case "usage", "permissions", manager.UpdateSettings, manager.UpdateDraining, "subagent_gc":
		return true
	case "parked":
		if u.TaskID == "" {
			return true
		}
		p, err := b.currentPeerCached()
		if err != nil {
			return false
		}
		if it, ok := b.conn.GetParked(u.TaskID); ok {
			// Use non-blocking cached roots on the writer goroutine so parked updates
			// can never stall the window writer behind a git subprocess.
			if it.SourceTaskID != "" {
				if b.canSeeParkedWithRoots(p, it, nil) {
					b.markSeenParked(u.TaskID)
					return true
				}
			} else if b.canSeeParkedWithRoots(p, it, b.cachedAccessibleDirsOnly(p)) {
				b.markSeenParked(u.TaskID)
				return true
			}
			return b.consumeSeenParked(u.TaskID)
		}
		return b.consumeSeenParked(u.TaskID)
	}
	if u.TaskID == "" {
		return true
	}
	p, err := b.currentPeerCached()
	if err != nil {
		return false
	}
	if sn, found := b.conn.SnapshotMeta(u.TaskID); found {
		if !sn.Task.Archived && peer.CanAccessTask(p, sn.Task) {
			b.markSeenTask(u.TaskID)
			return true
		}
		return b.consumeSeenTask(u.TaskID)
	}
	return b.consumeSeenTask(u.TaskID)
}

func (b *peerScopedBackend) close() {
	b.closeFilterOnce.Do(func() {
		close(b.filterDone)
		b.filteredUpdates.Close()
	})
	b.conn.Close()
}

func (b *peerScopedBackend) startUpdateFilter() {
	b.filterOnce.Do(func() {
		src := b.conn.Updates()
		go func() {
			for {
				select {
				case <-b.filterDone:
					return
				case u, ok := <-src:
					if !ok {
						return
					}
					if !b.AllowUpdate(u) {
						continue
					}
					b.filteredUpdates.Add(u)
				}
			}
		}()
	})
}

// currentPeer re-reads the peer's live store record so revocations and permission ceiling
// downgrades take effect immediately on already-open windows.
func (b *peerScopedBackend) currentPeer() (store.PeerRecord, error) {
	if b.initPeer.ID != "" && b.l.network != nil && b.l.network.st != nil {
		// Relay-synthesized peers use "relay:<id>" and don't live in the peers table.
		if !strings.HasPrefix(b.initPeer.ID, "relay:") {
			rec, err := b.l.network.st.GetPeerByID(b.initPeer.ID)
			if err != nil || rec == nil {
				b.mu.Lock()
				b.peerCacheOK = false
				b.mu.Unlock()
				return store.PeerRecord{}, errors.New("peer access revoked")
			}
			b.mu.Lock()
			b.peerCache = *rec
			b.peerCacheAt = time.Now()
			b.peerCacheOK = true
			b.mu.Unlock()
			return *rec, nil
		}
	}
	return b.initPeer, nil
}

// currentPeerCached avoids hitting SQLite on every high-frequency streaming update on the
// writer goroutine; PeerDelete still terminates the connection immediately via revokePeerWindows.
func (b *peerScopedBackend) currentPeerCached() (store.PeerRecord, error) {
	b.mu.Lock()
	if b.peerCacheOK && time.Since(b.peerCacheAt) < 500*time.Millisecond {
		p := b.peerCache
		b.mu.Unlock()
		return p, nil
	}
	b.mu.Unlock()
	return b.currentPeer()
}

func (b *peerScopedBackend) checkViewTask(taskID string) (manager.TaskSnapshot, store.PeerRecord, error) {
	p, err := b.currentPeer()
	if err != nil {
		return manager.TaskSnapshot{}, store.PeerRecord{}, err
	}
	sn, ok := b.conn.SnapshotMeta(taskID)
	if !ok || sn.Task.Archived || !peer.CanAccessTask(p, sn.Task) {
		return manager.TaskSnapshot{}, store.PeerRecord{}, fmt.Errorf("task %q not accessible", taskID)
	}
	b.markSeenTask(taskID)
	return sn, p, nil
}

func (b *peerScopedBackend) checkMutateTask(taskID string) (manager.TaskSnapshot, store.PeerRecord, error) {
	sn, p, err := b.checkViewTask(taskID)
	if err != nil {
		return manager.TaskSnapshot{}, store.PeerRecord{}, err
	}
	if p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto {
		return manager.TaskSnapshot{}, store.PeerRecord{}, errors.New("peer permission ceiling is ask; cannot modify an auto-mode task")
	}
	return sn, p, nil
}

func (b *peerScopedBackend) effectiveCeiling(p store.PeerRecord, harness core.Harness, requested core.PermissionMode) (core.PermissionMode, error) {
	hostDefault := b.l.Manager.ProviderPermissions(harness).DefaultMode
	eff := peer.ApplyReceiverPermissionCeiling(requested, p.MaxPermission, hostDefault)
	if requested == core.PermAuto && eff != core.PermAuto {
		return eff, errors.New("peer permission ceiling is ask")
	}
	return eff, nil
}

// capNewTaskPerm enforces a peer's MaxPermission ceiling on newly created tasks, failing closed
// (killing the newly created task and returning an error) if capping fails.
func (b *peerScopedBackend) capNewTaskPerm(p store.PeerRecord, t core.Task) (core.Task, error) {
	if p.MaxPermission == core.PermAsk && t.PermissionMode != core.PermAsk {
		if err := b.conn.SetPermissionMode(t.ID, core.PermAsk); err != nil {
			_ = b.conn.KillTask(t.ID)
			return core.Task{}, fmt.Errorf("failed to apply peer ask permission ceiling: %w", err)
		}
		t.PermissionMode = core.PermAsk
	}
	return t, nil
}

const (
	peerRepoRootTTL     = 5 * time.Minute
	peerRepoRootFailTTL = 5 * time.Second
	peerDiscoverTTL     = 10 * time.Second
	peerGitProbeWait    = 500 * time.Millisecond
)

func (b *peerScopedBackend) cachedRepoTopLevel(ctx context.Context, dir string) string {
	clean := filepath.Clean(dir)
	now := time.Now()
	b.mu.Lock()
	if ent, ok := b.repoRootCache[clean]; ok {
		ttl := peerRepoRootTTL
		if ent.top == "" {
			ttl = peerRepoRootFailTTL
		}
		if now.Sub(ent.at) < ttl {
			b.mu.Unlock()
			return ent.top
		}
	}
	b.mu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	tctx, cancel := context.WithTimeout(ctx, peerGitProbeWait)
	top, err := workspace.RepoTopLevel(tctx, clean)
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return "" // caller cancelled: do not poison cache
		}
		top = ""
	}
	b.mu.Lock()
	b.repoRootCache[clean] = cachedRepoRoot{top: top, at: now}
	b.mu.Unlock()
	return top
}

// resolvedAccessibleDirs returns deduplicated, symlink-resolved canonical directories
// belonging to tasks this peer can access (computed once per request).
func (b *peerScopedBackend) resolvedAccessibleDirs(ctx context.Context, p store.PeerRecord) []string {
	snaps := b.conn.SortedSnapshots()
	seen := make(map[string]struct{}, len(snaps)*2)
	var dirs []string
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		eval, err := filepath.EvalSymlinks(filepath.Clean(d))
		if err != nil {
			return
		}
		c := filepath.Clean(eval)
		if _, dup := seen[c]; !dup {
			seen[c] = struct{}{}
			dirs = append(dirs, c)
		}
	}
	for _, sn := range snaps {
		if sn.Task.Archived || !peer.CanAccessTask(p, sn.Task) {
			continue
		}
		add(sn.Task.Cwd)
		if root := manager.ResolveProjectRootForCwd(sn.Task.Cwd); root != "" {
			add(root)
		}
		if top := b.cachedRepoTopLevel(ctx, sn.Task.Cwd); top != "" {
			add(top)
		}
	}
	return dirs
}

// resolveWithinDirs verifies cwd resolves via EvalSymlinks (failing closed on symlink/missing
// errors) to a path inside one of resolvedAllowedRoots, returning the validated real path.
func resolveWithinDirs(cwd string, resolvedAllowedRoots []string) (string, bool) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" || len(resolvedAllowedRoots) == 0 {
		return "", false
	}
	clean := filepath.Clean(core.ExpandHome(cwd))
	eval, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", false
	}
	resolved := filepath.Clean(eval)
	for _, root := range resolvedAllowedRoots {
		if sameOrSubdir(resolved, root) {
			return resolved, true
		}
	}
	return "", false
}

// resolveAllowedCwd resolves cwd strictly within this peer's accessible workspace roots.
func (b *peerScopedBackend) resolveAllowedCwd(ctx context.Context, p store.PeerRecord, cwd string) (string, bool) {
	return resolveWithinDirs(cwd, b.resolvedAccessibleDirs(ctx, p))
}

// cachedAccessibleDirsOnly returns symlink-resolved accessible task dirs using only
// in-memory/cached repo roots (never spawning git subprocesses), safe for the writer goroutine.
func (b *peerScopedBackend) cachedAccessibleDirsOnly(p store.PeerRecord) []string {
	snaps := b.conn.SortedSnapshots()
	seen := make(map[string]struct{}, len(snaps)*2)
	var dirs []string
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		eval, err := filepath.EvalSymlinks(filepath.Clean(d))
		if err != nil {
			return
		}
		c := filepath.Clean(eval)
		if _, dup := seen[c]; !dup {
			seen[c] = struct{}{}
			dirs = append(dirs, c)
		}
	}
	now := time.Now()
	b.mu.Lock()
	cached := make(map[string]string, len(b.repoRootCache))
	for k, ent := range b.repoRootCache {
		if now.Sub(ent.at) < peerRepoRootTTL && ent.top != "" {
			cached[k] = ent.top
		}
	}
	b.mu.Unlock()
	for _, sn := range snaps {
		if sn.Task.Archived || !peer.CanAccessTask(p, sn.Task) {
			continue
		}
		add(sn.Task.Cwd)
		if root := manager.ResolveProjectRootForCwd(sn.Task.Cwd); root != "" {
			add(root)
		}
		if top := cached[filepath.Clean(sn.Task.Cwd)]; top != "" {
			add(top)
		}
	}
	return dirs
}

// validateCreateCwd ensures task creation/spawning cannot expand workspace access into
// unauthorized directories (for ask-capped peers: strictly inside existing accessible roots;
// for uncapped peers: inside accessible roots or a clean non-sensitive folder under $HOME).
// Empty directories are always refused so manager never falls back to the server's cwd (~/.dxh).
func (b *peerScopedBackend) validateCreateCwd(ctx context.Context, p store.PeerRecord, cwd string) (string, error) {
	roots := b.resolvedAccessibleDirs(ctx, p)
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return "", errors.New("working directory is required")
	}
	if resolved, ok := resolveWithinDirs(cwd, roots); ok {
		return resolved, nil
	}
	if p.MaxPermission == core.PermAsk {
		return "", errors.New("directory is outside accessible task folders")
	}
	expanded := filepath.Clean(core.ExpandHome(cwd))
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("directory is outside accessible task folders")
	}
	resolvedHome, err := filepath.EvalSymlinks(filepath.Clean(home))
	if err != nil {
		return "", errors.New("directory is outside accessible task folders")
	}
	resolvedHome = filepath.Clean(resolvedHome)
	resolvedTarget, err := resolveExistingOrParent(expanded)
	if err != nil || !sameOrSubdir(resolvedTarget, resolvedHome) || hasSensitiveDotSegment(resolvedTarget, resolvedHome) {
		return "", errors.New("directory is outside allowed host folders")
	}
	return resolvedTarget, nil
}

func resolveExistingOrParent(clean string) (string, error) {
	if eval, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(eval), nil
	}
	var tail []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", errors.New("cannot resolve directory")
		}
		tail = append(tail, filepath.Base(cur))
		if eval, err := filepath.EvalSymlinks(parent); err == nil {
			parts := []string{filepath.Clean(eval)}
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...)), nil
		}
		cur = parent
	}
}

func hasSensitiveDotSegment(resolvedTarget, resolvedHome string) bool {
	rel, err := filepath.Rel(resolvedHome, resolvedTarget)
	if err != nil || strings.HasPrefix(rel, "..") {
		return true
	}
	if rel == "." {
		return false
	}
	for _, s := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.HasPrefix(s, ".") {
			return true
		}
	}
	return false
}

func sameOrSubdir(path, root string) bool {
	if path == root {
		return true
	}
	return strings.HasPrefix(path, root+string(filepath.Separator))
}

func (b *peerScopedBackend) canSeeParkedWithRoots(p store.PeerRecord, it core.ParkedItem, roots []string) bool {
	if it.SourceTaskID != "" {
		sn, ok := b.conn.SnapshotMeta(it.SourceTaskID)
		// Fail closed: if the source task is missing or inaccessible, do not expose the item.
		if !ok || sn.Task.Archived || !peer.CanAccessTask(p, sn.Task) {
			return false
		}
		return true
	}
	if it.Cwd != "" {
		_, ok := resolveWithinDirs(it.Cwd, roots)
		return ok
	}
	return false
}

func (b *peerScopedBackend) canSeeParked(p store.PeerRecord, it core.ParkedItem) bool {
	if it.SourceTaskID != "" {
		return b.canSeeParkedWithRoots(p, it, nil)
	}
	return b.canSeeParkedWithRoots(p, it, b.resolvedAccessibleDirs(context.Background(), p))
}

func scrubParkedForPeer(it core.ParkedItem) core.ParkedItem {
	it.FilePath = ""
	it.SourceNativeID = ""
	return it
}

// isForeignNativeWithMap checks whether (harness, nativeID) is linked to ANY run (current,
// historical, or archived peer-owned) of a task this peer cannot access, using a pre-fetched
// map so callers scanning many sessions stay O(tasks + sessions).
func isForeignNativeWithMap(p store.PeerRecord, linked map[string]core.Task, harness core.Harness, nativeID string) bool {
	if nativeID == "" {
		return false
	}
	key := string(harness) + ":" + nativeID
	if task, ok := linked[key]; ok {
		return !peer.CanAccessTask(p, task)
	}
	return false
}

// isForeignNative reports whether (harness, nativeID) is linked to ANY run (current or
// historical, including after /switch or /compact) of a task this peer cannot access.
func (b *peerScopedBackend) isForeignNative(p store.PeerRecord, harness core.Harness, nativeID string) bool {
	if nativeID == "" {
		return false
	}
	return isForeignNativeWithMap(p, b.l.Manager.AllLinkedNativeTasks(), harness, nativeID)
}

func (b *peerScopedBackend) sessionKeyAccessible(p store.PeerRecord, sessionKey string) bool {
	if strings.HasPrefix(sessionKey, "task:") {
		id := strings.TrimPrefix(sessionKey, "task:")
		sn, ok := b.conn.SnapshotMeta(id)
		return ok && !sn.Task.Archived && peer.CanAccessTask(p, sn.Task)
	}
	if hStr, nativeID, ok := strings.Cut(sessionKey, ":"); ok && nativeID != "" {
		if h, valid := core.ParseHarness(hStr); valid {
			return !b.isForeignNative(p, h, nativeID)
		}
	}
	return false
}

func (b *peerScopedBackend) validateAttachments(atts []core.Attachment) error {
	if len(atts) == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, a := range atts {
		clean := filepath.Clean(a.Path)
		if _, ok := b.allowedUploads[clean]; !ok {
			return errors.New("attachment must be uploaded via UploadAttachments on this connection")
		}
	}
	return nil
}

// lookupHostNativeSession resolves a client-referenced native session against the host's own
// discovery scan (cached briefly per connection) so a remote peer can never forge Transcript
// or Cwd paths and rapid Live Peeks do not re-scan 1,000 sessions per keypress.
func (b *peerScopedBackend) lookupHostNativeSession(ctx context.Context, p store.PeerRecord, h core.Harness, sessionID string) (discover.Session, bool) {
	if sessionID == "" || b.isForeignNative(p, h, sessionID) {
		return discover.Session{}, false
	}
	now := time.Now()
	b.mu.Lock()
	ent, ok := b.discoverCache[h]
	b.mu.Unlock()
	var sessions []discover.Session
	if ok && now.Sub(ent.at) < peerDiscoverTTL {
		sessions = ent.sessions
	} else {
		list, err := b.conn.DiscoverProvider(ctx, h, discover.Options{LimitPerProv: 1000, DetailLimit: 40})
		if err != nil {
			return discover.Session{}, false
		}
		sessions = list
		b.mu.Lock()
		b.discoverCache[h] = cachedDiscovery{sessions: list, at: now}
		b.mu.Unlock()
	}
	for _, s := range sessions {
		if s.SessionID == sessionID {
			return s, true
		}
	}
	return discover.Session{}, false
}

// ---- backend.Reads ----

func (b *peerScopedBackend) SortedSnapshots() []manager.TaskSnapshot {
	p, err := b.currentPeer()
	if err != nil {
		return nil
	}
	all := b.conn.SortedSnapshots()
	out := make([]manager.TaskSnapshot, 0, len(all))
	for _, sn := range all {
		if sn.Task.Archived || !peer.CanAccessTask(p, sn.Task) {
			continue
		}
		b.markSeenTask(sn.Task.ID)
		out = append(out, sn)
	}
	return out
}

func (b *peerScopedBackend) Snapshot(taskID string) (manager.TaskSnapshot, bool) {
	if _, _, err := b.checkViewTask(taskID); err != nil {
		return manager.TaskSnapshot{}, false
	}
	return b.conn.Snapshot(taskID)
}

func (b *peerScopedBackend) SnapshotMeta(taskID string) (manager.TaskSnapshot, bool) {
	sn, _, err := b.checkViewTask(taskID)
	if err != nil {
		return manager.TaskSnapshot{}, false
	}
	return sn, true
}

func (b *peerScopedBackend) SnapshotRows(taskIDs []string) []manager.TaskSnapshot {
	p, err := b.currentPeer()
	if err != nil {
		return nil
	}
	rows := b.conn.SnapshotRows(taskIDs)
	out := make([]manager.TaskSnapshot, 0, len(rows))
	for _, sn := range rows {
		if sn.Task.Archived || !peer.CanAccessTask(p, sn.Task) {
			continue
		}
		b.markSeenTask(sn.Task.ID)
		out = append(out, sn)
	}
	return out
}

func (b *peerScopedBackend) SnapshotIfTimelineChanged(taskID string, knownRev uint64) (manager.TaskSnapshot, bool) {
	if _, _, err := b.checkViewTask(taskID); err != nil {
		return manager.TaskSnapshot{}, false
	}
	return b.conn.SnapshotIfTimelineChanged(taskID, knownRev)
}

func (b *peerScopedBackend) FindTaskByNameOrID(query string) (core.Task, bool) {
	p, err := b.currentPeer()
	if err != nil {
		return core.Task{}, false
	}
	t, ok := b.conn.FindTaskByNameOrID(query)
	if !ok || t.Archived || !peer.CanAccessTask(p, t) {
		return core.Task{}, false
	}
	return t, true
}

func (b *peerScopedBackend) Counts() (needsInput, running, total int) {
	for _, sn := range b.SortedSnapshots() {
		total++
		switch sn.Task.State {
		case core.StateNeedsInput:
			needsInput++
		case core.StateRunning:
			running++
		default:
			if n, _ := discover.FormatSubagentsOneLine(sn.Subagents); n > 0 || len(sn.BgTasks) > 0 {
				running++
			}
		}
	}
	return needsInput, running, total
}

func (b *peerScopedBackend) OpenSessions(h core.Harness) int {
	n := 0
	for _, sn := range b.SortedSnapshots() {
		if sn.Live && (h == "" || sn.Task.ActiveHarness == h) {
			n++
		}
	}
	return n
}

func (b *peerScopedBackend) BackgroundWork(taskID string) (bgTasks, subagents int) {
	if _, _, err := b.checkViewTask(taskID); err != nil {
		return 0, 0
	}
	return b.conn.BackgroundWork(taskID)
}

func (b *peerScopedBackend) SessionMeta(sessionKey string) core.SessionMeta {
	p, err := b.currentPeer()
	if err != nil || !b.sessionKeyAccessible(p, sessionKey) {
		return core.SessionMeta{}
	}
	return b.conn.SessionMeta(sessionKey)
}

func (b *peerScopedBackend) AllSessionMeta() map[string]core.SessionMeta {
	p, err := b.currentPeer()
	if err != nil {
		return map[string]core.SessionMeta{}
	}
	all := b.conn.AllSessionMeta()
	if len(all) == 0 {
		return map[string]core.SessionMeta{}
	}
	linked := b.l.Manager.AllLinkedNativeTasks()
	tasks := b.l.Manager.AllTaskMeta()
	out := make(map[string]core.SessionMeta, len(all))
	for key, meta := range all {
		if strings.HasPrefix(key, "task:") {
			id := strings.TrimPrefix(key, "task:")
			if t, ok := tasks[id]; ok && !t.Archived && peer.CanAccessTask(p, t) {
				out[key] = meta
			}
			continue
		}
		if hStr, nativeID, ok := strings.Cut(key, ":"); ok && nativeID != "" {
			if h, valid := core.ParseHarness(hStr); valid && !isForeignNativeWithMap(p, linked, h, nativeID) {
				out[key] = meta
			}
		}
	}
	return out
}

func (b *peerScopedBackend) AllLinkedNativeKeys() map[string]bool {
	p, err := b.currentPeer()
	if err != nil {
		return map[string]bool{}
	}
	out := map[string]bool{}
	for key, task := range b.l.Manager.AllLinkedNativeTasks() {
		if task.Archived || !peer.CanAccessTask(p, task) {
			continue
		}
		out[key] = true
	}
	return out
}

func (b *peerScopedBackend) KilledNative() map[string]time.Time {
	p, err := b.currentPeer()
	if err != nil {
		return map[string]time.Time{}
	}
	all := b.conn.KilledNative()
	if len(all) == 0 {
		return map[string]time.Time{}
	}
	linked := b.l.Manager.AllLinkedNativeTasks()
	out := make(map[string]time.Time, len(all))
	for key, ts := range all {
		if hStr, nativeID, ok := strings.Cut(key, ":"); ok && nativeID != "" {
			if h, valid := core.ParseHarness(hStr); valid && !isForeignNativeWithMap(p, linked, h, nativeID) {
				out[key] = ts
			}
		}
	}
	return out
}

func (b *peerScopedBackend) IsKilledNative(harness core.Harness, nativeID string, updatedAt time.Time) bool {
	p, err := b.currentPeer()
	if err != nil || b.isForeignNative(p, harness, nativeID) {
		return true
	}
	return b.conn.IsKilledNative(harness, nativeID, updatedAt)
}

func (b *peerScopedBackend) AllInterruptedWork() map[string]manager.InterruptedWork {
	p, err := b.currentPeer()
	if err != nil {
		return map[string]manager.InterruptedWork{}
	}
	all := b.conn.AllInterruptedWork()
	if len(all) == 0 {
		return map[string]manager.InterruptedWork{}
	}
	tasks := b.l.Manager.AllTaskMeta()
	out := make(map[string]manager.InterruptedWork, len(all))
	for taskID, w := range all {
		if t, ok := tasks[taskID]; ok && !t.Archived && peer.CanAccessTask(p, t) {
			out[taskID] = w
		}
	}
	return out
}

func (b *peerScopedBackend) PinnedFolders() map[string]time.Time {
	p, err := b.currentPeer()
	if err != nil {
		return map[string]time.Time{}
	}
	pinned := b.conn.PinnedFolders()
	if len(pinned) == 0 {
		return map[string]time.Time{}
	}
	roots := b.resolvedAccessibleDirs(context.Background(), p)
	out := map[string]time.Time{}
	for dir, ts := range pinned {
		if _, ok := resolveWithinDirs(dir, roots); ok {
			out[dir] = ts
		}
	}
	return out
}

func (b *peerScopedBackend) ArchivedFolders() map[string]time.Time {
	p, err := b.currentPeer()
	if err != nil {
		return map[string]time.Time{}
	}
	archived := b.conn.ArchivedFolders()
	if len(archived) == 0 {
		return map[string]time.Time{}
	}
	roots := b.resolvedAccessibleDirs(context.Background(), p)
	out := map[string]time.Time{}
	for dir, ts := range archived {
		if _, ok := resolveWithinDirs(dir, roots); ok {
			out[dir] = ts
		}
	}
	return out
}

func (b *peerScopedBackend) ListParked() []core.ParkedItem {
	p, err := b.currentPeer()
	if err != nil {
		return nil
	}
	all := b.conn.ListParked()
	if len(all) == 0 {
		return nil
	}
	// Only resolve accessible directory roots when at least one parked item has no SourceTaskID
	// (most notes/parked discussions are task-linked and verify in O(1) without touching disk).
	var roots []string
	for _, it := range all {
		if it.SourceTaskID == "" {
			roots = b.resolvedAccessibleDirs(context.Background(), p)
			break
		}
	}
	out := make([]core.ParkedItem, 0, len(all))
	for _, it := range all {
		if !b.canSeeParkedWithRoots(p, it, roots) {
			continue
		}
		b.markSeenParked(it.ID)
		out = append(out, scrubParkedForPeer(it))
	}
	return out
}

func (b *peerScopedBackend) GetParked(id string) (core.ParkedItem, bool) {
	p, err := b.currentPeer()
	if err != nil {
		return core.ParkedItem{}, false
	}
	it, ok := b.conn.GetParked(id)
	if !ok || !b.canSeeParked(p, it) {
		return core.ParkedItem{}, false
	}
	b.markSeenParked(it.ID)
	return scrubParkedForPeer(it), true
}

func (b *peerScopedBackend) ReadArtifact(taskID, ref string) (core.Artifact, error) {
	if _, _, err := b.checkViewTask(taskID); err != nil {
		return core.Artifact{}, err
	}
	return b.conn.ReadArtifact(taskID, ref)
}

func (b *peerScopedBackend) ProviderUsageSnapshot() map[core.Harness]core.ProviderUsage {
	if _, err := b.currentPeer(); err != nil {
		return nil
	}
	return b.conn.ProviderUsageSnapshot()
}

func (b *peerScopedBackend) ProviderPermissions(h core.Harness) core.ProviderPermissions {
	if _, err := b.currentPeer(); err != nil {
		return core.ProviderPermissions{}
	}
	return b.conn.ProviderPermissions(h)
}

func (b *peerScopedBackend) InstalledHarnesses() []core.Harness {
	if _, err := b.currentPeer(); err != nil {
		return nil
	}
	return b.conn.InstalledHarnesses()
}

func (b *peerScopedBackend) QueuedDraft(selection backend.QueueSelection) (backend.QueuedDraft, error) {
	if _, _, err := b.checkViewTask(selection.TaskID); err != nil {
		return backend.QueuedDraft{}, err
	}
	d, err := b.conn.QueuedDraft(selection)
	if err != nil {
		return backend.QueuedDraft{}, err
	}
	// Scrub host-local disk paths from queued attachment previews while preserving count/names.
	if len(d.Attachments) > 0 {
		scrubbed := make([]core.Attachment, len(d.Attachments))
		for i, a := range d.Attachments {
			a.Path = ""
			scrubbed[i] = a
		}
		d.Attachments = scrubbed
	}
	return d, nil
}

func (b *peerScopedBackend) RemoteConfig() (string, string) { return "", "" }
func (b *peerScopedBackend) Theme() string                  { return "" }
func (b *peerScopedBackend) Setting(key string) string {
	p, err := b.currentPeer()
	if err != nil {
		return ""
	}
	if taskID, ok := peerHistoryTaskIDFromKey(key); ok && b.canReadHistoryTask(p, taskID) {
		return b.conn.Setting(key)
	}
	return ""
}
func (b *peerScopedBackend) SettingKeysWithPrefix(prefix string) []string {
	p, err := b.currentPeer()
	if err != nil {
		return nil
	}
	if taskID, ok := peerHistoryTaskIDFromPrefix(prefix); ok && b.canReadHistoryTask(p, taskID) {
		return b.conn.SettingKeysWithPrefix(prefix)
	}
	return nil
}
func (b *peerScopedBackend) BackgroundFirst() bool { return b.conn.BackgroundFirst() }
func (b *peerScopedBackend) SubagentGCHours() int  { return b.conn.SubagentGCHours() }
func (b *peerScopedBackend) Draining() string      { return b.conn.Draining() }

// ---- backend.Commands ----

func (b *peerScopedBackend) CreateTask(name string, harness core.Harness, cwd string) (core.Task, error) {
	p, err := b.currentPeer()
	if err != nil {
		return core.Task{}, err
	}
	validCwd, err := b.validateCreateCwd(context.Background(), p, cwd)
	if err != nil {
		return core.Task{}, err
	}
	t, err := b.conn.CreateTask(name, harness, validCwd)
	if err != nil {
		return core.Task{}, err
	}
	return b.capNewTaskPerm(p, t)
}

func (b *peerScopedBackend) CreateTaskWithOptions(name string, harness core.Harness, cwd, model, effort string) (core.Task, error) {
	p, err := b.currentPeer()
	if err != nil {
		return core.Task{}, err
	}
	validCwd, err := b.validateCreateCwd(context.Background(), p, cwd)
	if err != nil {
		return core.Task{}, err
	}
	t, err := b.conn.CreateTaskWithOptions(name, harness, validCwd, model, effort)
	if err != nil {
		return core.Task{}, err
	}
	return b.capNewTaskPerm(p, t)
}

func (b *peerScopedBackend) CreateFreshTask(taskID string) (core.Task, error) {
	_, p, err := b.checkMutateTask(taskID)
	if err != nil {
		return core.Task{}, err
	}
	t, err := b.conn.CreateFreshTask(taskID)
	if err != nil {
		return core.Task{}, err
	}
	return b.capNewTaskPerm(p, t)
}

func (b *peerScopedBackend) CreateTaskFromParked(parkedID, name string, harness core.Harness, cwd, model, effort string) (core.Task, error) {
	p, err := b.currentPeer()
	if err != nil {
		return core.Task{}, err
	}
	it, ok := b.GetParked(parkedID)
	if !ok {
		return core.Task{}, errors.New("parked item not found")
	}
	targetCwd := cwd
	if strings.TrimSpace(targetCwd) == "" {
		targetCwd = it.Cwd
	}
	validCwd, err := b.validateCreateCwd(context.Background(), p, targetCwd)
	if err != nil {
		return core.Task{}, err
	}
	t, err := b.conn.CreateTaskFromParked(parkedID, name, harness, validCwd, model, effort)
	if err != nil {
		return core.Task{}, err
	}
	return b.capNewTaskPerm(p, t)
}

func (b *peerScopedBackend) SpawnSession(req manager.SpawnRequest) (core.Task, error) {
	req.PermissionMode = ""
	req.ForkedFrom = nil
	p, err := b.currentPeer()
	if err != nil {
		return core.Task{}, err
	}
	if req.CallerTaskID != "" {
		if _, _, err := b.checkMutateTask(req.CallerTaskID); err != nil {
			return core.Task{}, err
		}
	}
	var parentFork *core.ForkedFrom
	if req.ParentTaskID != "" {
		parentSnap, _, err := b.checkMutateTask(req.ParentTaskID)
		if err != nil {
			return core.Task{}, err
		}
		if strings.TrimSpace(req.Cwd) == "" {
			req.Cwd = parentSnap.Task.Cwd
		}
		if parentSnap.Task.ForkedFrom != nil && parentSnap.Task.ForkedFrom.SourcePeerID != "" {
			parentFork = &core.ForkedFrom{
				SourcePeerID: parentSnap.Task.ForkedFrom.SourcePeerID,
				SourcePeer:   parentSnap.Task.ForkedFrom.SourcePeer,
			}
		}
	}
	ctx := context.Background()
	validCwd, err := b.validateCreateCwd(ctx, p, req.Cwd)
	if err != nil {
		return core.Task{}, err
	}
	accessible, foreign, snaps := b.resolvedPeerProjectDirs(ctx, p)
	if _, inAcc := resolveWithinDirs(validCwd, accessible); !inAcc {
		if _, isFor := resolveWithinDirs(validCwd, foreign); isFor {
			return core.Task{}, errors.New("directory is outside allowed host folders")
		}
	}
	req.Cwd = canonicalHostPath(req.Cwd, validCwd, p, snaps, false)
	req.ForkedFrom = parentFork
	t, err := b.conn.SpawnSession(req)
	if err != nil {
		return core.Task{}, err
	}
	return b.capNewTaskPerm(p, t)
}

func (b *peerScopedBackend) SpawnParallelInDir(parentTaskID, name string, harness core.Harness, customCwd, model, effort string) (core.Task, error) {
	parentSnap, p, err := b.checkMutateTask(parentTaskID)
	if err != nil {
		return core.Task{}, err
	}
	targetCwd := strings.TrimSpace(customCwd)
	if targetCwd == "" {
		targetCwd = parentSnap.Task.Cwd
	}
	validCwd, err := b.validateCreateCwd(context.Background(), p, targetCwd)
	if err != nil {
		return core.Task{}, err
	}
	if strings.TrimSpace(customCwd) != "" {
		customCwd = validCwd
	}
	t, err := b.conn.SpawnParallelInDir(parentTaskID, name, harness, customCwd, model, effort)
	if err != nil {
		return core.Task{}, err
	}
	return b.capNewTaskPerm(p, t)
}

func (b *peerScopedBackend) SpawnSideSubagent(parentTaskID string, harness core.Harness, prompt string, attachments []core.Attachment) (core.Task, error) {
	_, p, err := b.checkMutateTask(parentTaskID)
	if err != nil {
		return core.Task{}, err
	}
	if err := b.validateAttachments(attachments); err != nil {
		return core.Task{}, err
	}
	t, err := b.conn.SpawnSideSubagent(parentTaskID, harness, prompt, attachments)
	if err != nil {
		return core.Task{}, err
	}
	return b.capNewTaskPerm(p, t)
}

func (b *peerScopedBackend) ForkTask(ctx context.Context, req manager.ForkRequest) (manager.ForkResult, error) {
	p, err := b.currentPeer()
	if err != nil {
		return manager.ForkResult{}, err
	}
	var srcPerm core.PermissionMode
	targetHarness := req.Harness
	if req.SourceTaskID != "" {
		srcSnap, _, err := b.checkMutateTask(req.SourceTaskID)
		if err != nil {
			return manager.ForkResult{}, err
		}
		if strings.TrimSpace(srcSnap.Task.Cwd) == "" {
			return manager.ForkResult{}, errors.New("source task has no working directory")
		}
		srcPerm = srcSnap.Task.PermissionMode
		req.Cwd = ""
		if targetHarness == "" {
			targetHarness = srcSnap.Task.ActiveHarness
		}
	} else if req.SourceSession != nil {
		// Never trust client-supplied Transcript/Cwd paths: resolve against host discovery
		// and refuse sessions linked to foreign tasks. Always validate the effective cwd so
		// cwd-less sessions never fall back to os.Getwd() (~/.dxh).
		authSess, ok := b.lookupHostNativeSession(ctx, p, req.SourceSession.Harness, req.SourceSession.SessionID)
		if !ok {
			return manager.ForkResult{}, errors.New("source session not accessible on host")
		}
		effectiveCwd := strings.TrimSpace(authSess.Cwd)
		if effectiveCwd == "" {
			effectiveCwd = strings.TrimSpace(req.Cwd)
		}
		validCwd, err := b.validateCreateCwd(ctx, p, effectiveCwd)
		if err != nil {
			return manager.ForkResult{}, err
		}
		authSess.Cwd = validCwd
		req.SourceSession = &authSess
		req.Cwd = validCwd
		if targetHarness == "" {
			targetHarness = authSess.Harness
		}
	} else {
		// Unsourced forks must supply an explicitly authorized directory (refuse empty ForkRequest{}).
		validCwd, err := b.validateCreateCwd(ctx, p, req.Cwd)
		if err != nil {
			return manager.ForkResult{}, err
		}
		req.Cwd = validCwd
	}
	if targetHarness == "" {
		targetHarness = core.HarnessAgy
	}
	// Preserve source task's permission mode when req.PermissionMode is empty (never widen
	// an ask source into auto), then apply the peer + provider permission ceiling.
	desiredPerm := req.PermissionMode
	if desiredPerm == "" {
		desiredPerm = srcPerm
	}
	eff, err := b.effectiveCeiling(p, targetHarness, desiredPerm)
	if err != nil {
		return manager.ForkResult{}, err
	}
	req.PermissionMode = eff
	res, err := b.conn.ForkTask(ctx, req)
	if err != nil {
		return manager.ForkResult{}, err
	}
	res.Task, err = b.capNewTaskPerm(p, res.Task)
	if err != nil {
		return manager.ForkResult{}, err
	}
	return res, nil
}

func (b *peerScopedBackend) GCWorktrees(context.Context, string, bool) (manager.GCResult, error) {
	return manager.GCResult{}, errors.New("worktree garbage collection can only be run on the host itself")
}

func (b *peerScopedBackend) ImportSession(ctx context.Context, session discover.Session, customName string) (core.Task, error) {
	p, err := b.currentPeer()
	if err != nil {
		return core.Task{}, err
	}
	// If this native session is linked to ANY run of a live managed task (current or historical),
	// verify access & mutation rights and NEVER mutate its permission mode. Archived tasks fall
	// through to lookupHostNativeSession so the owning peer can re-import its own killed fork
	// if resumed later, while other peers' killed forks stay blocked by isForeignNative.
	if session.SessionID != "" {
		key := string(session.Harness) + ":" + session.SessionID
		if existing, linked := b.l.Manager.AllLinkedNativeTasks()[key]; linked && !existing.Archived {
			if _, _, err := b.checkMutateTask(existing.ID); err != nil {
				return core.Task{}, err
			}
			return existing, nil
		}
	}
	// Resolve against host discovery so clients cannot forge Transcript or Cwd paths,
	// and validate its directory so cwd-less sessions never fall back to os.Getwd() (~/.dxh).
	authSess, ok := b.lookupHostNativeSession(ctx, p, session.Harness, session.SessionID)
	if !ok {
		return core.Task{}, errors.New("native session not found on host")
	}
	validCwd, err := b.validateCreateCwd(ctx, p, authSess.Cwd)
	if err != nil {
		return core.Task{}, err
	}
	authSess.Cwd = validCwd
	t, err := b.conn.ImportSession(ctx, authSess, customName)
	if err != nil {
		return core.Task{}, err
	}
	return b.capNewTaskPerm(p, t)
}

func (b *peerScopedBackend) SendPrompt(taskID, text string) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	return b.conn.SendPrompt(taskID, text)
}

func (b *peerScopedBackend) Supervise(taskID string, req core.SuperviseRequest) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	return b.conn.Supervise(taskID, req)
}

func (b *peerScopedBackend) StopSupervise(taskID string) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	return b.conn.StopSupervise(taskID)
}

func (b *peerScopedBackend) SendPromptWithAttachments(taskID, text string, attachments []core.Attachment) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	if err := b.validateAttachments(attachments); err != nil {
		return err
	}
	return b.conn.SendPromptWithAttachments(taskID, text, attachments)
}

func (b *peerScopedBackend) SendPromptForceWithAttachments(taskID, text string, attachments []core.Attachment) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	if err := b.validateAttachments(attachments); err != nil {
		return err
	}
	return b.conn.SendPromptForceWithAttachments(taskID, text, attachments)
}

func (b *peerScopedBackend) SendPromptNowWithAttachments(taskID, text string, attachments []core.Attachment) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	if err := b.validateAttachments(attachments); err != nil {
		return err
	}
	return b.conn.SendPromptNowWithAttachments(taskID, text, attachments)
}

func (b *peerScopedBackend) UploadAttachments(ctx context.Context, images []backend.UploadImage) ([]core.Attachment, error) {
	if _, err := b.currentPeer(); err != nil {
		return nil, err
	}
	var batchBytes int64
	for _, im := range images {
		batchBytes += int64(len(im.Data))
	}
	// Atomically reserve quota before uploading so concurrent calls cannot race past the limit.
	b.mu.Lock()
	if b.uploadCount+len(images) > maxPeerUploadsPerConn || b.uploadBytes+batchBytes > maxPeerUploadBytesPerConn {
		b.mu.Unlock()
		return nil, errors.New("upload quota exceeded for this peer connection")
	}
	b.uploadCount += len(images)
	b.uploadBytes += batchBytes
	b.mu.Unlock()

	atts, err := b.conn.UploadAttachments(ctx, images)
	if err != nil {
		b.mu.Lock()
		b.uploadCount -= len(images)
		b.uploadBytes -= batchBytes
		b.mu.Unlock()
		return nil, err
	}
	b.mu.Lock()
	if diff := len(images) - len(atts); diff != 0 {
		b.uploadCount -= diff
	}
	for _, a := range atts {
		if a.Path != "" {
			b.allowedUploads[filepath.Clean(a.Path)] = struct{}{}
		}
	}
	b.mu.Unlock()
	return atts, nil
}

func (b *peerScopedBackend) PopQueuedPrompt(taskID string) (string, []core.Attachment, bool) {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return "", nil, false
	}
	txt, atts, ok := b.conn.PopQueuedPrompt(taskID)
	if ok && len(atts) > 0 {
		for i := range atts {
			atts[i].Path = ""
		}
	}
	return txt, atts, ok
}

func (b *peerScopedBackend) SendQueuedNow(taskID string) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	return b.conn.SendQueuedNow(taskID)
}

func (b *peerScopedBackend) RemoveQueuedPrompt(selection backend.QueueSelection) error {
	if _, _, err := b.checkMutateTask(selection.TaskID); err != nil {
		return err
	}
	return b.conn.RemoveQueuedPrompt(selection)
}

func (b *peerScopedBackend) MoveQueuedPromptToSubagent(selection backend.QueueSelection) (backend.SideSession, error) {
	_, p, err := b.checkMutateTask(selection.TaskID)
	if err != nil {
		return backend.SideSession{}, err
	}
	child, err := b.conn.MoveQueuedPromptToSubagent(selection)
	if err != nil {
		return backend.SideSession{}, err
	}
	if p.MaxPermission == core.PermAsk && child.ID != "" {
		if serr := b.conn.SetPermissionMode(child.ID, core.PermAsk); serr != nil {
			_ = b.conn.KillTask(child.ID)
			return backend.SideSession{}, fmt.Errorf("failed to apply peer ask permission ceiling: %w", serr)
		}
	}
	return child, nil
}

func (b *peerScopedBackend) CancelTurn(taskID string) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	return b.conn.CancelTurn(taskID)
}

func (b *peerScopedBackend) RespondInput(taskID string, decision core.InputDecision) error {
	_, p, err := b.checkMutateTask(taskID)
	if err != nil {
		return err
	}
	// Enforce the peer permission ceiling atomically under Manager's lock against the exact
	// active request taken (blocking hidden queued-request targeting and OptionID escalation).
	return b.l.Manager.RespondInputWithCeiling(taskID, decision, p.MaxPermission)
}

func (b *peerScopedBackend) TogglePermissionMode(taskID string) (core.PermissionMode, error) {
	sn, p, err := b.checkMutateTask(taskID)
	if err != nil {
		return "", err
	}
	next := core.PermAuto
	if sn.Task.PermissionMode == core.PermAuto {
		next = core.PermAsk
	}
	eff, err := b.effectiveCeiling(p, sn.Task.ActiveHarness, next)
	if err != nil {
		return sn.Task.PermissionMode, err
	}
	if err := b.conn.SetPermissionMode(taskID, eff); err != nil {
		return "", err
	}
	return eff, nil
}

func (b *peerScopedBackend) SetPermissionMode(taskID string, mode core.PermissionMode) error {
	sn, p, err := b.checkMutateTask(taskID)
	if err != nil {
		return err
	}
	eff, err := b.effectiveCeiling(p, sn.Task.ActiveHarness, mode)
	if err != nil {
		return err
	}
	return b.conn.SetPermissionMode(taskID, eff)
}

func (b *peerScopedBackend) RenameTask(taskID, newName string) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	return b.conn.RenameTask(taskID, newName)
}

func (b *peerScopedBackend) SetTaskModelEffort(taskID, model, effort string) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	return b.conn.SetTaskModelEffort(taskID, model, effort)
}

func (b *peerScopedBackend) CompactTask(taskID, focus string) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	return b.conn.CompactTask(taskID, focus)
}

func (b *peerScopedBackend) KillTask(taskID string) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	return b.conn.KillTask(taskID)
}

func (b *peerScopedBackend) SyncHistory(ctx context.Context, taskID string, force bool) (int, error) {
	if _, _, err := b.checkViewTask(taskID); err != nil {
		return 0, err
	}
	return b.conn.SyncHistory(ctx, taskID, force)
}

func (b *peerScopedBackend) DetachForNative(string) (core.Harness, string, string, error) {
	return "", "", "", errors.New("native CLI detach is only available on the host itself")
}

func (b *peerScopedBackend) AddSystemNote(taskID, text string) {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return
	}
	b.conn.AddSystemNote(taskID, text)
}

func (b *peerScopedBackend) SendAgentMessage(ctx context.Context, fromName, targetID, message string, wait bool) (core.Task, string, error) {
	if _, _, err := b.checkMutateTask(targetID); err != nil {
		return core.Task{}, "", err
	}
	return b.conn.SendAgentMessage(ctx, fromName, targetID, message, wait)
}

func (b *peerScopedBackend) ParkTask(taskID, note string) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	return b.conn.ParkTask(taskID, note)
}

func (b *peerScopedBackend) QuickPark(taskID, note string) (core.ParkedItem, error) {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return core.ParkedItem{}, err
	}
	it, err := b.conn.QuickPark(taskID, note)
	if err != nil {
		return core.ParkedItem{}, err
	}
	b.markSeenParked(it.ID)
	return scrubParkedForPeer(it), nil
}

func (b *peerScopedBackend) SaveNote(taskID, note string) (core.ParkedItem, error) {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return core.ParkedItem{}, err
	}
	it, err := b.conn.SaveNote(taskID, note)
	if err != nil {
		return core.ParkedItem{}, err
	}
	b.markSeenParked(it.ID)
	return scrubParkedForPeer(it), nil
}

func (b *peerScopedBackend) LoadParkedIntoTask(taskID, parkedID string) (core.ParkedItem, error) {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return core.ParkedItem{}, err
	}
	if _, ok := b.GetParked(parkedID); !ok {
		return core.ParkedItem{}, errors.New("parked item not found")
	}
	it, err := b.conn.LoadParkedIntoTask(taskID, parkedID)
	if err != nil {
		return core.ParkedItem{}, err
	}
	return scrubParkedForPeer(it), nil
}

func (b *peerScopedBackend) UpdateNote(id, text string) (core.ParkedItem, error) {
	p, err := b.currentPeer()
	if err != nil {
		return core.ParkedItem{}, err
	}
	orig, ok := b.conn.GetParked(id)
	if !ok || !b.canSeeParked(p, orig) {
		return core.ParkedItem{}, errors.New("note not found")
	}
	if orig.SourceTaskID != "" {
		if _, _, err := b.checkMutateTask(orig.SourceTaskID); err != nil {
			return core.ParkedItem{}, err
		}
	}
	it, err := b.conn.UpdateNote(id, text)
	if err != nil {
		return core.ParkedItem{}, err
	}
	return scrubParkedForPeer(it), nil
}

func (b *peerScopedBackend) DeleteParked(id string) error {
	p, err := b.currentPeer()
	if err != nil {
		return err
	}
	orig, ok := b.conn.GetParked(id)
	if !ok || !b.canSeeParked(p, orig) {
		return errors.New("parked item not found")
	}
	if orig.SourceTaskID != "" {
		if _, _, err := b.checkMutateTask(orig.SourceTaskID); err != nil {
			return err
		}
	}
	b.markSeenParked(id)
	return b.conn.DeleteParked(id)
}

func (b *peerScopedBackend) MarkSessionSeen(sessionKey string, at time.Time) {
	p, err := b.currentPeer()
	if err != nil || !b.sessionKeyAccessible(p, sessionKey) {
		return
	}
	b.conn.MarkSessionSeen(sessionKey, at)
}

func (b *peerScopedBackend) MarkSessionUnread(sessionKey string) {
	p, err := b.currentPeer()
	if err != nil || !b.sessionKeyAccessible(p, sessionKey) {
		return
	}
	b.conn.MarkSessionUnread(sessionKey)
}

func (b *peerScopedBackend) DismissSessionQuestion(sessionKey string, at time.Time) {
	p, err := b.currentPeer()
	if err != nil || !b.sessionKeyAccessible(p, sessionKey) {
		return
	}
	b.conn.DismissSessionQuestion(sessionKey, at)
}

func (b *peerScopedBackend) ToggleSessionPin(sessionKey string) bool {
	p, err := b.currentPeer()
	if err != nil || !b.sessionKeyAccessible(p, sessionKey) {
		return false
	}
	return b.conn.ToggleSessionPin(sessionKey)
}

// Host-wide catalog folder pin/archive mutations are blocked for remote peers.
func (b *peerScopedBackend) ToggleFolderPin(string) bool     { return false }
func (b *peerScopedBackend) ToggleFolderArchive(string) bool { return false }

func (b *peerScopedBackend) RefreshUsage(ctx context.Context) map[core.Harness]core.ProviderUsage {
	if _, err := b.currentPeer(); err != nil {
		return nil
	}
	return b.conn.RefreshUsage(ctx)
}

// resolvedPeerProjectDirs returns symlink-resolved directories for accessible tasks and for
// tasks owned by other peers (foreign), computed in a single snapshot pass.
func (b *peerScopedBackend) resolvedPeerProjectDirs(ctx context.Context, p store.PeerRecord) (accessible, foreign []string, snaps []manager.TaskSnapshot) {
	snaps = b.conn.SortedSnapshots()
	seenAcc := make(map[string]struct{}, len(snaps)*2)
	seenFor := make(map[string]struct{}, 4)
	addTo := func(dst *[]string, seen map[string]struct{}, d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		eval, err := filepath.EvalSymlinks(filepath.Clean(d))
		if err != nil {
			return
		}
		c := filepath.Clean(eval)
		if _, dup := seen[c]; !dup {
			seen[c] = struct{}{}
			*dst = append(*dst, c)
		}
	}
	for _, sn := range snaps {
		if !peer.CanAccessTask(p, sn.Task) {
			addTo(&foreign, seenFor, sn.Task.Cwd)
			if root := manager.ResolveProjectRootForCwd(sn.Task.Cwd); root != "" {
				addTo(&foreign, seenFor, root)
			}
			if top := b.cachedRepoTopLevel(ctx, sn.Task.Cwd); top != "" {
				addTo(&foreign, seenFor, top)
			}
			continue
		}
		if sn.Task.Archived {
			continue
		}
		addTo(&accessible, seenAcc, sn.Task.Cwd)
		if root := manager.ResolveProjectRootForCwd(sn.Task.Cwd); root != "" {
			addTo(&accessible, seenAcc, root)
		}
		if top := b.cachedRepoTopLevel(ctx, sn.Task.Cwd); top != "" {
			addTo(&accessible, seenAcc, top)
		}
	}
	return accessible, foreign, snaps
}

func (b *peerScopedBackend) canAccessProjectRootWithRoots(p store.PeerRecord, raw string, accessible, foreign []string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if resolved, ok := resolveWithinDirs(raw, accessible); ok {
		return resolved, true
	}
	if p.MaxPermission == core.PermAsk {
		return "", false
	}
	clean := filepath.Clean(core.ExpandHome(raw))
	eval, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", false
	}
	resolved := filepath.Clean(eval)
	if _, isForeign := resolveWithinDirs(resolved, foreign); isForeign {
		return "", false
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", false
	}
	resolvedHome, err := filepath.EvalSymlinks(filepath.Clean(home))
	if err != nil {
		return "", false
	}
	resolvedHome = filepath.Clean(resolvedHome)
	if !sameOrSubdir(resolved, resolvedHome) || hasSensitiveDotSegment(resolved, resolvedHome) {
		return "", false
	}
	return resolved, true
}

func canonicalHostPath(raw, resolved string, p store.PeerRecord, snaps []manager.TaskSnapshot, forProject bool) string {
	for _, sn := range snaps {
		if sn.Task.Archived || !peer.CanAccessTask(p, sn.Task) {
			continue
		}
		cand := sn.Task.Cwd
		if forProject {
			cand = manager.HQProjectRoot(sn.Task.Cwd)
		}
		if cand == "" {
			continue
		}
		if eval, err := filepath.EvalSymlinks(filepath.Clean(cand)); err == nil && filepath.Clean(eval) == resolved {
			return cand
		}
	}
	clean := filepath.Clean(core.ExpandHome(strings.TrimSpace(raw)))
	if forProject {
		clean = manager.HQProjectRoot(clean)
	}
	if clean == resolved || "/private"+clean == resolved {
		return clean
	}
	return resolved
}

func (b *peerScopedBackend) peerProjectRoot(ctx context.Context, p store.PeerRecord, raw string) (string, bool) {
	accessible, foreign, snaps := b.resolvedPeerProjectDirs(ctx, p)
	resolved, ok := b.canAccessProjectRootWithRoots(p, raw, accessible, foreign)
	if !ok {
		return "", false
	}
	return canonicalHostPath(raw, resolved, p, snaps, true), true
}

func (b *peerScopedBackend) isForeignTaskID(p store.PeerRecord, taskID string) bool {
	if taskID == "" {
		return false
	}
	if sn, ok := b.conn.SnapshotMeta(taskID); ok {
		return !peer.CanAccessTask(p, sn.Task)
	}
	if sn, ok := b.l.Manager.ArchivedTaskSnapshot(taskID); ok {
		return !peer.CanAccessTask(p, sn.Task)
	}
	return false
}

func (b *peerScopedBackend) filterTopicForPeer(p store.PeerRecord, t core.HQTopic) core.HQTopic {
	if len(t.TaskIDs) == 0 {
		return t
	}
	filtered := make([]string, 0, len(t.TaskIDs))
	for _, id := range t.TaskIDs {
		if !b.isForeignTaskID(p, id) {
			filtered = append(filtered, id)
		}
	}
	t.TaskIDs = filtered
	return t
}

func (b *peerScopedBackend) filterEntriesForPeer(p store.PeerRecord, entries []core.HQTopicEntry) []core.HQTopicEntry {
	if len(entries) == 0 {
		return entries
	}
	out := make([]core.HQTopicEntry, 0, len(entries))
	for _, e := range entries {
		if e.TaskID != "" && b.isForeignTaskID(p, e.TaskID) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func peerHistoryTaskIDFromKey(key string) (string, bool) {
	if id, ok := strings.CutPrefix(key, "hq.history.previous."); ok {
		if id != "" && !strings.Contains(id, ".") {
			return id, true
		}
		return "", false
	}
	for _, prefix := range []string{"hq.history.", "desk.history."} {
		if rest, ok := strings.CutPrefix(key, prefix); ok {
			id, tail, found := strings.Cut(rest, ".")
			if found && id != "" && id != "previous" && tail != "" {
				return id, true
			}
		}
	}
	return "", false
}

func peerHistoryTaskIDFromPrefix(prefix string) (string, bool) {
	for _, base := range []string{"hq.history.", "desk.history."} {
		if rest, ok := strings.CutPrefix(prefix, base); ok {
			if id, found := strings.CutSuffix(rest, "."); found && id != "" && id != "previous" && !strings.Contains(id, ".") {
				return id, true
			}
		}
	}
	return "", false
}

func (b *peerScopedBackend) canReadHistoryTask(p store.PeerRecord, taskID string) bool {
	if taskID == "" {
		return false
	}
	if sn, ok := b.conn.SnapshotMeta(taskID); ok {
		return peer.CanAccessTask(p, sn.Task)
	}
	if sn, ok := b.l.Manager.ArchivedTaskSnapshot(taskID); ok {
		return peer.CanAccessTask(p, sn.Task)
	}
	return false
}

func (b *peerScopedBackend) ListHQTopics(projectRoot string) []core.HQTopic {
	p, err := b.currentPeer()
	if err != nil {
		return nil
	}
	root, ok := b.peerProjectRoot(context.Background(), p, projectRoot)
	if !ok {
		return nil
	}
	topics := b.conn.ListHQTopics(root)
	out := make([]core.HQTopic, len(topics))
	for i, t := range topics {
		out[i] = b.filterTopicForPeer(p, t)
	}
	return out
}

func (b *peerScopedBackend) GetHQTopic(projectRoot, slug string) (core.HQTopic, []core.HQTopicEntry, bool) {
	p, err := b.currentPeer()
	if err != nil {
		return core.HQTopic{}, nil, false
	}
	root, ok := b.peerProjectRoot(context.Background(), p, projectRoot)
	if !ok {
		return core.HQTopic{}, nil, false
	}
	topic, entries, found := b.conn.GetHQTopic(root, slug)
	if !found {
		return core.HQTopic{}, nil, false
	}
	return b.filterTopicForPeer(p, topic), b.filterEntriesForPeer(p, entries), true
}

func (b *peerScopedBackend) ListHQEntries(projectRoot, topicSlug string, limit int) []core.HQTopicEntry {
	p, err := b.currentPeer()
	if err != nil {
		return nil
	}
	root, ok := b.peerProjectRoot(context.Background(), p, projectRoot)
	if !ok {
		return nil
	}
	return b.filterEntriesForPeer(p, b.conn.ListHQEntries(root, topicSlug, limit))
}

func (b *peerScopedBackend) SearchHQ(projectRoot, query string, limit int) []core.HQSearchHit {
	p, err := b.currentPeer()
	if err != nil {
		return nil
	}
	root, ok := b.peerProjectRoot(context.Background(), p, projectRoot)
	if !ok {
		return nil
	}
	hits := b.conn.SearchHQ(root, query, limit)
	out := make([]core.HQSearchHit, 0, len(hits))
	for _, h := range hits {
		hadEntries := len(h.Entries) > 0
		h.Entries = b.filterEntriesForPeer(p, h.Entries)
		if h.Topic.Slug == "" && hadEntries && len(h.Entries) == 0 {
			continue
		}
		h.Topic = b.filterTopicForPeer(p, h.Topic)
		out = append(out, h)
	}
	return out
}

func (b *peerScopedBackend) BuildHQIndex(projectRoot string) string {
	p, err := b.currentPeer()
	if err != nil {
		return ""
	}
	root, ok := b.peerProjectRoot(context.Background(), p, projectRoot)
	if !ok {
		return ""
	}
	return b.conn.BuildHQIndex(root)
}

func (b *peerScopedBackend) UpsertHQTopic(patch core.HQTopicPatch) (core.HQTopic, error) {
	p, err := b.currentPeer()
	if err != nil {
		return core.HQTopic{}, err
	}
	root, ok := b.peerProjectRoot(context.Background(), p, patch.ProjectRoot)
	if !ok {
		return core.HQTopic{}, errors.New("project folder is outside accessible folders")
	}
	for _, id := range patch.LinkTaskIDs {
		if _, _, err := b.checkMutateTask(id); err != nil {
			return core.HQTopic{}, err
		}
	}
	patch.ProjectRoot = root
	topic, err := b.conn.UpsertHQTopic(patch)
	if err != nil {
		return core.HQTopic{}, err
	}
	return b.filterTopicForPeer(p, topic), nil
}

func (b *peerScopedBackend) DeleteHQTopic(projectRoot, slug string) error {
	p, err := b.currentPeer()
	if err != nil {
		return err
	}
	root, ok := b.peerProjectRoot(context.Background(), p, projectRoot)
	if !ok {
		return errors.New("project folder is outside accessible folders")
	}
	return b.conn.DeleteHQTopic(root, slug)
}

func (b *peerScopedBackend) LinkTaskToHQTopic(projectRoot, slug, taskID string) error {
	p, err := b.currentPeer()
	if err != nil {
		return err
	}
	root, ok := b.peerProjectRoot(context.Background(), p, projectRoot)
	if !ok {
		return errors.New("project folder is outside accessible folders")
	}
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	return b.conn.LinkTaskToHQTopic(root, slug, taskID)
}

func (b *peerScopedBackend) AddHQEntry(entry core.HQTopicEntry) (core.HQTopicEntry, error) {
	p, err := b.currentPeer()
	if err != nil {
		return core.HQTopicEntry{}, err
	}
	root, ok := b.peerProjectRoot(context.Background(), p, entry.ProjectRoot)
	if !ok {
		return core.HQTopicEntry{}, errors.New("project folder is outside accessible folders")
	}
	if entry.TaskID != "" {
		if _, _, err := b.checkMutateTask(entry.TaskID); err != nil {
			return core.HQTopicEntry{}, err
		}
	}
	entry.ProjectRoot = root
	return b.conn.AddHQEntry(entry)
}

func (b *peerScopedBackend) RefreshHQTopics(projectRoot string) (int, error) {
	p, err := b.currentPeer()
	if err != nil {
		return 0, err
	}
	root, ok := b.peerProjectRoot(context.Background(), p, projectRoot)
	if !ok {
		return 0, errors.New("project folder is outside accessible folders")
	}
	return b.conn.RefreshHQTopics(root)
}

func (b *peerScopedBackend) ReparentTask(taskID, newParentTaskID string) error {
	if _, _, err := b.checkMutateTask(taskID); err != nil {
		return err
	}
	if newParentTaskID != "" {
		if _, _, err := b.checkMutateTask(newParentTaskID); err != nil {
			return err
		}
	}
	return b.conn.ReparentTask(taskID, newParentTaskID)
}

func (b *peerScopedBackend) ClearHQFresh(rootID string, previous map[string]time.Time) (string, error) {
	_, p, err := b.checkMutateTask(rootID)
	if err != nil {
		return "", err
	}
	for _, worker := range hq.ChildWorkers(rootID, b.conn.SortedSnapshots(), nil) {
		if _, _, err := b.checkMutateTask(worker.Task.ID); err != nil {
			return "", err
		}
	}
	id, err := b.conn.ClearHQFresh(rootID, previous)
	if err != nil {
		return "", err
	}
	if sn, ok := b.conn.SnapshotMeta(id); ok {
		if _, err := b.capNewTaskPerm(p, sn.Task); err != nil {
			return "", err
		}
	}
	return id, nil
}

func (b *peerScopedBackend) effectiveCronPerm(job core.CronJob) core.PermissionMode {
	if job.Permission != "" {
		return job.Permission
	}
	if d := b.l.Manager.ProviderPermissions(job.Harness).DefaultMode; d != "" {
		return d
	}
	return core.PermAuto
}

func (b *peerScopedBackend) canSeeCronJob(p store.PeerRecord, job core.CronJob, accessible, foreign []string) bool {
	if _, ok := b.canAccessProjectRootWithRoots(p, job.ProjectRoot, accessible, foreign); !ok {
		return false
	}
	if _, ok := b.canAccessProjectRootWithRoots(p, job.Cwd, accessible, foreign); !ok {
		return false
	}
	if job.ReuseTaskID != "" && b.isForeignTaskID(p, job.ReuseTaskID) {
		return false
	}
	return true
}

func (b *peerScopedBackend) checkMutateCronJob(p store.PeerRecord, id string) (core.CronJob, error) {
	job, ok := b.conn.CronGet(id)
	if !ok {
		return core.CronJob{}, fmt.Errorf("scheduled job %q not found", id)
	}
	accessible, foreign, _ := b.resolvedPeerProjectDirs(context.Background(), p)
	if !b.canSeeCronJob(p, job, accessible, foreign) {
		return core.CronJob{}, fmt.Errorf("scheduled job %q not found", id)
	}
	if p.MaxPermission == core.PermAsk {
		if b.effectiveCronPerm(job) != core.PermAsk {
			return core.CronJob{}, errors.New("peer permission ceiling is ask; cannot modify an auto-mode scheduled job")
		}
		if job.ReuseTaskID != "" {
			if sn, ok := b.conn.SnapshotMeta(job.ReuseTaskID); ok && sn.Task.PermissionMode == core.PermAuto {
				return core.CronJob{}, errors.New("peer permission ceiling is ask; cannot modify an auto-mode scheduled job")
			}
		}
	}
	return job, nil
}

func (b *peerScopedBackend) CronList(projectRoot string) []core.CronJob {
	p, err := b.currentPeer()
	if err != nil {
		return nil
	}
	accessible, foreign, snaps := b.resolvedPeerProjectDirs(context.Background(), p)
	queryRoot := ""
	if strings.TrimSpace(projectRoot) != "" {
		resolved, ok := b.canAccessProjectRootWithRoots(p, projectRoot, accessible, foreign)
		if !ok {
			return nil
		}
		queryRoot = canonicalHostPath(projectRoot, resolved, p, snaps, true)
	}
	jobs := b.conn.CronList(queryRoot)
	out := make([]core.CronJob, 0, len(jobs))
	for _, job := range jobs {
		if b.canSeeCronJob(p, job, accessible, foreign) {
			out = append(out, job)
		}
	}
	return out
}

func (b *peerScopedBackend) CronGet(id string) (core.CronJob, bool) {
	p, err := b.currentPeer()
	if err != nil {
		return core.CronJob{}, false
	}
	job, ok := b.conn.CronGet(id)
	if !ok {
		return core.CronJob{}, false
	}
	accessible, foreign, _ := b.resolvedPeerProjectDirs(context.Background(), p)
	if !b.canSeeCronJob(p, job, accessible, foreign) {
		return core.CronJob{}, false
	}
	return job, true
}

func (b *peerScopedBackend) CronRuns(jobID string, limit int) []core.CronRun {
	if _, ok := b.CronGet(jobID); !ok {
		return nil
	}
	return b.conn.CronRuns(jobID, limit)
}

func (b *peerScopedBackend) CronCreate(in core.CronJobInput) (core.CronJob, error) {
	p, err := b.currentPeer()
	if err != nil {
		return core.CronJob{}, err
	}
	ctx := context.Background()
	accessible, foreign, snaps := b.resolvedPeerProjectDirs(ctx, p)
	rawCwd := ""
	if in.Cwd != nil {
		rawCwd = strings.TrimSpace(*in.Cwd)
	}
	rawProject := ""
	if in.ProjectRoot != nil {
		rawProject = strings.TrimSpace(*in.ProjectRoot)
	}
	if rawCwd == "" && rawProject == "" {
		return core.CronJob{}, errors.New("a scheduled job needs a project or working directory")
	}
	if rawCwd == "" {
		rawCwd = rawProject
	}
	validCwd, err := b.validateCreateCwd(ctx, p, rawCwd)
	if err != nil {
		return core.CronJob{}, err
	}
	if _, inAcc := resolveWithinDirs(validCwd, accessible); !inAcc {
		if _, isFor := resolveWithinDirs(validCwd, foreign); isFor {
			return core.CronJob{}, errors.New("directory is outside allowed host folders")
		}
	}
	canonCwd := canonicalHostPath(rawCwd, validCwd, p, snaps, false)
	in.Cwd = &canonCwd
	if rawProject != "" {
		validProj, err := b.validateCreateCwd(ctx, p, rawProject)
		if err != nil {
			return core.CronJob{}, err
		}
		if _, inAcc := resolveWithinDirs(validProj, accessible); !inAcc {
			if _, isFor := resolveWithinDirs(validProj, foreign); isFor {
				return core.CronJob{}, errors.New("directory is outside allowed host folders")
			}
		}
		canonProj := canonicalHostPath(rawProject, validProj, p, snaps, true)
		in.ProjectRoot = &canonProj
	}
	harness := core.HarnessClaude
	if in.Harness != nil && strings.TrimSpace(string(*in.Harness)) != "" {
		harness = *in.Harness
	}
	var reqPerm core.PermissionMode
	if in.Permission != nil {
		reqPerm = *in.Permission
	}
	if _, err := b.effectiveCeiling(p, harness, reqPerm); err != nil {
		return core.CronJob{}, err
	}
	if p.MaxPermission == core.PermAsk {
		ask := core.PermAsk
		in.Permission = &ask
	}
	if in.ReuseTaskID != nil && strings.TrimSpace(*in.ReuseTaskID) != "" {
		if _, _, err := b.checkMutateTask(strings.TrimSpace(*in.ReuseTaskID)); err != nil {
			return core.CronJob{}, err
		}
	}
	return b.conn.CronCreate(in)
}

func (b *peerScopedBackend) CronUpdate(id string, in core.CronJobInput) (core.CronJob, error) {
	p, err := b.currentPeer()
	if err != nil {
		return core.CronJob{}, err
	}
	job, err := b.checkMutateCronJob(p, id)
	if err != nil {
		return core.CronJob{}, err
	}
	ctx := context.Background()
	accessible, foreign, snaps := b.resolvedPeerProjectDirs(ctx, p)
	if in.Cwd != nil && strings.TrimSpace(*in.Cwd) != "" {
		validCwd, err := b.validateCreateCwd(ctx, p, *in.Cwd)
		if err != nil {
			return core.CronJob{}, err
		}
		if _, inAcc := resolveWithinDirs(validCwd, accessible); !inAcc {
			if _, isFor := resolveWithinDirs(validCwd, foreign); isFor {
				return core.CronJob{}, errors.New("directory is outside allowed host folders")
			}
		}
		canonCwd := canonicalHostPath(*in.Cwd, validCwd, p, snaps, false)
		in.Cwd = &canonCwd
	}
	if in.ProjectRoot != nil && strings.TrimSpace(*in.ProjectRoot) != "" {
		validProj, err := b.validateCreateCwd(ctx, p, *in.ProjectRoot)
		if err != nil {
			return core.CronJob{}, err
		}
		if _, inAcc := resolveWithinDirs(validProj, accessible); !inAcc {
			if _, isFor := resolveWithinDirs(validProj, foreign); isFor {
				return core.CronJob{}, errors.New("directory is outside allowed host folders")
			}
		}
		canonProj := canonicalHostPath(*in.ProjectRoot, validProj, p, snaps, true)
		in.ProjectRoot = &canonProj
	}
	harness := job.Harness
	if in.Harness != nil && strings.TrimSpace(string(*in.Harness)) != "" {
		harness = *in.Harness
	}
	if in.Permission != nil {
		if _, err := b.effectiveCeiling(p, harness, *in.Permission); err != nil {
			return core.CronJob{}, err
		}
	}
	if p.MaxPermission == core.PermAsk {
		ask := core.PermAsk
		in.Permission = &ask
	}
	if in.ReuseTaskID != nil && strings.TrimSpace(*in.ReuseTaskID) != "" {
		if _, _, err := b.checkMutateTask(strings.TrimSpace(*in.ReuseTaskID)); err != nil {
			return core.CronJob{}, err
		}
	}
	return b.conn.CronUpdate(id, in)
}

func (b *peerScopedBackend) CronSetEnabled(id string, enabled bool) (core.CronJob, error) {
	p, err := b.currentPeer()
	if err != nil {
		return core.CronJob{}, err
	}
	if _, err := b.checkMutateCronJob(p, id); err != nil {
		return core.CronJob{}, err
	}
	return b.conn.CronSetEnabled(id, enabled)
}

func (b *peerScopedBackend) CronDelete(id string) error {
	p, err := b.currentPeer()
	if err != nil {
		return err
	}
	if _, err := b.checkMutateCronJob(p, id); err != nil {
		return err
	}
	return b.conn.CronDelete(id)
}

func (b *peerScopedBackend) CronRunNow(id string) (core.CronRun, error) {
	p, err := b.currentPeer()
	if err != nil {
		return core.CronRun{}, err
	}
	if _, err := b.checkMutateCronJob(p, id); err != nil {
		return core.CronRun{}, err
	}
	return b.conn.CronRunNow(id)
}

func (b *peerScopedBackend) SetProviderPermissions(core.ProviderPermissions) (int, error) {
	return 0, errors.New("provider permissions can only be changed on the host itself")
}

func (b *peerScopedBackend) SetRemoteConfig(string, string) error {
	return errors.New("remote phone link config can only be changed on the host itself")
}

func (b *peerScopedBackend) SetTheme(string) error {
	return errors.New("theme is a local window setting")
}

func (b *peerScopedBackend) SaveSetting(key, value string) error {
	if rest, ok := strings.CutPrefix(key, "hq.history."); ok {
		id, tail, found := strings.Cut(rest, ".")
		if found && id != "" && id != "previous" && tail != "" {
			if _, _, err := b.checkMutateTask(id); err != nil {
				return err
			}
			return b.conn.SaveSetting(key, value)
		}
	}
	return errors.New("host settings cannot be modified by a remote peer")
}

func (b *peerScopedBackend) SetBackgroundFirst(bool) error {
	return errors.New("background-first setting can only be changed on the host itself")
}

func (b *peerScopedBackend) SetSubagentGCHours(int) error {
	return errors.New("sub-agent GC setting can only be changed on the host itself")
}

// ---- backend.PerWindow & backend.UpdateSource ----

func (b *peerScopedBackend) Updates() <-chan manager.Update {
	b.startUpdateFilter()
	return b.filteredUpdates.C()
}

func (b *peerScopedBackend) PendingUpdates() *backend.UpdateQueue {
	return b.conn.PendingUpdates()
}

func (b *peerScopedBackend) SetOpenTask(taskID string) {
	if taskID == "" {
		b.conn.SetOpenTask("")
		return
	}
	if _, _, err := b.checkViewTask(taskID); err != nil {
		return
	}
	b.conn.SetOpenTask(taskID)
}

func (b *peerScopedBackend) SetFocused(bool)  {}
func (b *peerScopedBackend) AlertsHere() bool { return false }

func (b *peerScopedBackend) LoadOlderHistory(ctx context.Context, taskID string) (int, bool, error) {
	if _, _, err := b.checkViewTask(taskID); err != nil {
		return 0, false, err
	}
	return b.conn.LoadOlderHistory(ctx, taskID)
}

func (b *peerScopedBackend) TrimTimelineWindow(taskID string) bool {
	if _, _, err := b.checkViewTask(taskID); err != nil {
		return false
	}
	return b.conn.TrimTimelineWindow(taskID)
}

func (b *peerScopedBackend) HasOlderHistory(taskID string) bool {
	if _, _, err := b.checkViewTask(taskID); err != nil {
		return false
	}
	return b.conn.HasOlderHistory(taskID)
}

func (b *peerScopedBackend) TakeSubagentGCNotice() (int, int) { return 0, 0 }
func (b *peerScopedBackend) TakeReloadRequest() (backend.ReloadRequest, bool) {
	return backend.ReloadRequest{}, false
}

func (b *peerScopedBackend) TimelineSince(taskID string, base uint64) (manager.TaskSnapshot, backend.TimelinePatch, bool) {
	if _, _, err := b.checkViewTask(taskID); err != nil {
		return manager.TaskSnapshot{}, backend.TimelinePatch{}, false
	}
	return b.conn.TimelineSince(taskID, base)
}

// ---- backend.Services ----

func (b *peerScopedBackend) DiscoverProvider(ctx context.Context, h core.Harness, opts discover.Options) ([]discover.Session, error) {
	p, err := b.currentPeer()
	if err != nil {
		return nil, err
	}
	list, err := b.conn.DiscoverProvider(ctx, h, opts)
	if err != nil {
		return nil, err
	}
	linked := b.l.Manager.AllLinkedNativeTasks()
	out := make([]discover.Session, 0, len(list))
	for _, s := range list {
		if isForeignNativeWithMap(p, linked, s.Harness, s.SessionID) {
			continue
		}
		out = append(out, s)
	}
	return out, nil
}

func (b *peerScopedBackend) PeekSession(ctx context.Context, session discover.Session) discover.PeekData {
	p, err := b.currentPeer()
	if err != nil {
		return discover.PeekData{}
	}
	// Resolve against host discovery so clients can never forge Transcript paths.
	authSess, ok := b.lookupHostNativeSession(ctx, p, session.Harness, session.SessionID)
	if !ok {
		return discover.PeekData{}
	}
	return b.conn.PeekSession(ctx, authSess)
}

func (b *peerScopedBackend) FetchModels(ctx context.Context, h core.Harness) discover.ProviderModels {
	if _, err := b.currentPeer(); err != nil {
		return discover.ProviderModels{Harness: h}
	}
	return b.conn.FetchModels(ctx, h)
}

func (b *peerScopedBackend) ListFiles(ctx context.Context, cwd string) []string {
	p, err := b.currentPeer()
	if err != nil {
		return nil
	}
	resolved, ok := b.resolveAllowedCwd(ctx, p, cwd)
	if !ok {
		return nil
	}
	return b.conn.ListFiles(ctx, resolved)
}

func (b *peerScopedBackend) GitStatus(ctx context.Context, cwd string) workspace.GitStatusInfo {
	p, err := b.currentPeer()
	if err != nil {
		return workspace.GitStatusInfo{}
	}
	resolved, ok := b.resolveAllowedCwd(ctx, p, cwd)
	if !ok {
		return workspace.GitStatusInfo{}
	}
	return b.conn.GitStatus(ctx, resolved)
}

func (b *peerScopedBackend) GitDiffSummary(ctx context.Context, cwd string) workspace.DiffSummary {
	p, err := b.currentPeer()
	if err != nil {
		return workspace.DiffSummary{Err: err.Error()}
	}
	resolved, ok := b.resolveAllowedCwd(ctx, p, cwd)
	if !ok {
		return workspace.DiffSummary{Err: "directory is outside accessible task folders"}
	}
	return b.conn.GitDiffSummary(ctx, resolved)
}

func (b *peerScopedBackend) GitFileDiff(ctx context.Context, repoRoot, relPath string, untracked bool) ([]string, string) {
	p, err := b.currentPeer()
	if err != nil {
		return nil, err.Error()
	}
	roots := b.resolvedAccessibleDirs(ctx, p)
	resolved, ok := resolveWithinDirs(repoRoot, roots)
	if !ok {
		return nil, "directory is outside accessible task folders"
	}
	top := b.cachedRepoTopLevel(ctx, resolved)
	if top == "" {
		return nil, "not a git repository"
	}
	if _, topOK := resolveWithinDirs(top, roots); !topOK {
		return nil, "repository root is outside accessible task folders"
	}
	return b.conn.GitFileDiff(ctx, top, relPath, untracked)
}

func (b *peerScopedBackend) ListSkills(ctx context.Context, cwd string) []discover.Skill {
	p, err := b.currentPeer()
	if err != nil {
		return nil
	}
	resolved, ok := b.resolveAllowedCwd(ctx, p, cwd)
	if !ok {
		return nil
	}
	return b.conn.ListSkills(ctx, resolved)
}

func (b *peerScopedBackend) PreflightFork(ctx context.Context, cwd string) (manager.ForkPreflight, error) {
	p, err := b.currentPeer()
	if err != nil {
		return manager.ForkPreflight{}, err
	}
	resolved, ok := b.resolveAllowedCwd(ctx, p, cwd)
	if !ok {
		return manager.ForkPreflight{}, errors.New("directory is outside accessible task folders")
	}
	return b.conn.PreflightFork(ctx, resolved)
}

func (b *peerScopedBackend) OwnsJournal() bool           { return false }
func (b *peerScopedBackend) SetResumeAfterRestart(bool)  {}
func (b *peerScopedBackend) PendingAutoResume() int      { return 0 }
func (b *peerScopedBackend) ReloadBlockingSessions() int { return 0 }
func (b *peerScopedBackend) ReloadBlockingSessionNames() []string {
	return nil
}

func (b *peerScopedBackend) ResumeAfterReload() (int, int, error) {
	return 0, 0, errors.New("reload recovery is only available on the host itself")
}

func (b *peerScopedBackend) InterruptedWork(taskID string) (manager.InterruptedWork, bool) {
	if _, _, err := b.checkViewTask(taskID); err != nil {
		return manager.InterruptedWork{}, false
	}
	return b.conn.InterruptedWork(taskID)
}

func (b *peerScopedBackend) InterruptedSessions() int {
	n := 0
	for _, sn := range b.SortedSnapshots() {
		if _, ok := b.conn.InterruptedWork(sn.Task.ID); ok {
			n++
		}
	}
	return n
}

// ---- backend.Network (blocked for remote peers) ----

func (b *peerScopedBackend) RemoteState() backend.RemoteState { return backend.RemoteState{} }
func (b *peerScopedBackend) RemoteStart(string, string, string) error {
	return errors.New("remote phone link can only be managed on the host itself")
}
func (b *peerScopedBackend) RemoteStop(bool) error {
	return errors.New("remote phone link can only be managed on the host itself")
}
func (b *peerScopedBackend) RemoteRotate() (string, error) {
	return "", errors.New("remote phone link can only be managed on the host itself")
}
func (b *peerScopedBackend) RemoteMoveRelay(string, string) (int, error) {
	return 0, errors.New("remote phone link can only be managed on the host itself")
}
func (b *peerScopedBackend) PeerEntries() []backend.PeerEntry { return nil }
func (b *peerScopedBackend) PeerDelete(string) (bool, error) {
	return false, errors.New("peers can only be managed on the host itself")
}
func (b *peerScopedBackend) PeerListener() backend.PeerListenerState {
	return backend.PeerListenerState{}
}
func (b *peerScopedBackend) PeerListen(string) (backend.PeerListenerState, error) {
	return backend.PeerListenerState{}, errors.New("peer listener can only be managed on the host itself")
}
func (b *peerScopedBackend) PeerStopListen() error {
	return errors.New("peer listener can only be managed on the host itself")
}
func (b *peerScopedBackend) PeerInvite() (string, time.Time, error) {
	return "", time.Time{}, errors.New("peer invites can only be created on the host itself")
}
func (b *peerScopedBackend) PeerPair(peer.InviteURI) (backend.PeerPairResult, error) {
	return backend.PeerPairResult{}, errors.New("peers can only be paired on the host itself")
}
func (b *peerScopedBackend) PeerPing(string) ([]backend.PeerPingResult, error) {
	return nil, errors.New("peer ping is only available on the host itself")
}
func (b *peerScopedBackend) PeerTasks(string) ([]peer.PeerTaskSummary, error) {
	return nil, errors.New("peer tasks can only be queried from the host itself")
}
func (b *peerScopedBackend) PeerCatalog(context.Context, backend.PeerRef) ([]peer.PeerTaskSummary, error) {
	return nil, errors.New("peer catalog can only be queried from the host itself")
}
func (b *peerScopedBackend) PeerResolveRepo(backend.PeerRef, string) (backend.PeerRepoResult, error) {
	return backend.PeerRepoResult{}, errors.New("peer fork is only available from the host itself")
}
func (b *peerScopedBackend) PeerFork(backend.PeerRef, manager.ForkRequest, string, string) (peer.ForkResponse, error) {
	return peer.ForkResponse{}, errors.New("peer fork is only available from the host itself")
}
func (b *peerScopedBackend) PeerPull(string, string, string) (string, bool, error) {
	return "", false, errors.New("peer pull is only available from the host itself")
}
func (b *peerScopedBackend) PeerUpdate(string, peer.UpdatePeerRequest) (peer.UpdatePeerResponse, error) {
	return peer.UpdatePeerResponse{}, errors.New("peer update is only available from the host itself")
}

// ---- Server & Proxy wiring ----

func (l *Local) peerWindowServer() *backend.Server {
	l.peerWinMu.Lock()
	defer l.peerWinMu.Unlock()
	if l.peerWinClosed {
		return nil
	}
	if l.peerWindowSrv == nil {
		l.peerWindowSrv = backend.NewServer(backend.ServerOptions{
			DxhVersion: core.Version,
			Draining:   func() bool { return l.Manager.Draining() != "" },
			MaxFrame:   backend.PeerMaxFrame,
		})
	}
	return l.peerWindowSrv
}

func (l *Local) registerPeerWindow(peerKey string, cancel context.CancelFunc) (uint64, bool) {
	l.peerWinMu.Lock()
	defer l.peerWinMu.Unlock()
	if l.peerWinClosed {
		return 0, false
	}
	if l.peerWinCancels == nil {
		l.peerWinCancels = map[string]map[uint64]context.CancelFunc{}
	}
	if len(l.peerWinCancels[peerKey]) >= maxWindowsPerPeer {
		return 0, false
	}
	l.peerWinNextID++
	id := l.peerWinNextID
	if l.peerWinCancels[peerKey] == nil {
		l.peerWinCancels[peerKey] = map[uint64]context.CancelFunc{}
	}
	l.peerWinCancels[peerKey][id] = cancel
	return id, true
}

func (l *Local) unregisterPeerWindow(peerKey string, id uint64) {
	l.peerWinMu.Lock()
	defer l.peerWinMu.Unlock()
	if m := l.peerWinCancels[peerKey]; m != nil {
		delete(m, id)
		if len(m) == 0 {
			delete(l.peerWinCancels, peerKey)
		}
	}
}

func (l *Local) revokePeerWindows(peerID string) {
	l.peerWinMu.Lock()
	m := l.peerWinCancels[peerID]
	delete(l.peerWinCancels, peerID)
	l.peerWinMu.Unlock()
	for _, cancel := range m {
		cancel()
	}
}

// ServePeerWindow handles an already-authenticated /api/peer/window HTTP upgrade request
// from peer p, speaking the full backend.Backend WebSocket protocol scoped to p's permissions.
func (l *Local) ServePeerWindow(w http.ResponseWriter, r *http.Request, p store.PeerRecord) {
	srv := l.peerWindowServer()
	if srv == nil {
		http.Error(w, "server is shutting down", http.StatusServiceUnavailable)
		return
	}
	peerKey := p.ID
	if peerKey == "" {
		peerKey = "name:" + p.Name
	}
	ctx, cancel := context.WithCancel(r.Context())
	winID, allowed := l.registerPeerWindow(peerKey, cancel)
	if !allowed {
		cancel()
		http.Error(w, "too many open window connections for this peer", http.StatusTooManyRequests)
		return
	}
	defer func() {
		cancel()
		l.unregisterPeerWindow(peerKey, winID)
	}()

	id := backend.Identity{User: "peer:" + p.Name}
	srv.ServeAuthenticatedWindow(w, r.WithContext(ctx), id, func(_ backend.Hello) (backend.Backend, func(), error) {
		// Peer connections always run with the host's own environment and are excluded
		// from local alerting and the phone link's default session.
		conn := l.ConnectPeer()
		scoped := newPeerScopedBackend(l, conn, p)
		return scoped, scoped.close, nil
	})
}

// DialPeerBackend opens a full remote *backend.Client directly to target's /api/peer/window
// endpoint (used by in-process tests and local callers that hold a *Local directly).
func (l *Local) DialPeerBackend(ctx context.Context, target backend.PeerRef, hello backend.Hello) (*backend.Client, backend.Welcome, error) {
	dialFn := func(dctx context.Context) (*websocket.Conn, error) {
		curPeer, err := l.network.resolveRef(target)
		if errors.Is(err, errPeerNotFound) {
			return nil, &backend.RefusedError{Reason: err.Error()}
		}
		if err != nil {
			return nil, err
		}
		ws, derr := l.network.peerClient().DialWindow(dctx, curPeer)
		if errors.Is(derr, peer.ErrWindowUnsupported) {
			return nil, &backend.RefusedError{Reason: fmt.Sprintf("peer %q does not support remote host attach yet — update it with /peer update %s", curPeer.Name, curPeer.Name)}
		}
		if errors.Is(derr, peer.ErrWindowUnauthorized) {
			return nil, &backend.RefusedError{Reason: derr.Error()}
		}
		return ws, derr
	}
	return backend.DialCustom(ctx, dialFn, hello)
}

// ProxyPeerWindow bridges a local Unix-socket /peer-window WebSocket connection from a window
// to a paired remote peer's /api/peer/window endpoint, keeping peer credentials and relay
// tunnels strictly inside the local dxh server process.
func (l *Local) ProxyPeerWindow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(backend.PeerProxyHeader, "1")
	q := r.URL.Query()
	target := backend.PeerRef{
		Name: strings.TrimSpace(q.Get("peer_name")),
		ID:   strings.TrimSpace(q.Get("peer_id")),
		URL:  strings.TrimSpace(q.Get("peer_url")),
	}
	if target.Name == "" && target.ID == "" && target.URL == "" {
		http.Error(w, "missing peer target", http.StatusBadRequest)
		return
	}
	p, err := l.network.resolveRef(target)
	if err != nil {
		if errors.Is(err, errRelayRosterPending) {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		if errors.Is(err, errPeerNotFound) {
			http.Error(w, err.Error(), http.StatusGone)
			return
		}
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	remoteWS, err := l.network.peerClient().DialWindow(r.Context(), p)
	if err != nil {
		switch {
		case errors.Is(err, peer.ErrWindowUnsupported):
			http.Error(w, err.Error(), http.StatusNotFound)
		case errors.Is(err, peer.ErrWindowUnauthorized):
			http.Error(w, err.Error(), http.StatusUnauthorized)
		default:
			http.Error(w, err.Error(), http.StatusBadGateway)
		}
		return
	}
	defer remoteWS.CloseNow()

	localWS, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionDisabled, // local Unix socket: WAN leg compresses instead
	})
	if err != nil {
		return
	}
	defer localWS.CloseNow()
	localWS.SetReadLimit(backend.PeerMaxFrame)
	remoteWS.SetReadLimit(256 << 20)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Independent keepalive for remoteWS so a stalled remote link is detected even though
	// localWS answers pings locally over the Unix socket.
	go func() {
		tick := time.NewTicker(proxyRemotePingEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			pctx, pcancel := context.WithTimeout(ctx, proxyRemotePingTimeout)
			perr := remoteWS.Ping(pctx)
			pcancel()
			if perr != nil {
				cancel()
				_ = localWS.CloseNow()
				_ = remoteWS.CloseNow()
				return
			}
		}
	}()

	pump := func(dst, src *websocket.Conn) {
		defer cancel()
		for {
			typ, data, rerr := src.Read(ctx)
			if rerr != nil {
				return
			}
			wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
			werr := dst.Write(wctx, typ, data)
			wcancel()
			if werr != nil {
				return
			}
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); pump(remoteWS, localWS) }()
	go func() { defer wg.Done(); pump(localWS, remoteWS) }()
	<-ctx.Done()
	_ = localWS.CloseNow()
	_ = remoteWS.CloseNow()
	wg.Wait()
}
