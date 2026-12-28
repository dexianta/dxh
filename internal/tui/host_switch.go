package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
)

// PeerDialer opens a full backend.Backend connection to a paired remote host (over the local
// dxh server's /peer-window WebSocket bridge in production, or directly in tests).
type PeerDialer func(ctx context.Context, target backend.PeerRef) (backend.Backend, backend.Welcome, func(), error)

// peerBackendDialer is optionally implemented by in-process local backends (host.Conn) so tests
// can attach to in-process peer servers without extra plumbing.
type peerBackendDialer interface {
	DialPeerBackend(ctx context.Context, target backend.PeerRef, hello backend.Hello) (*backend.Client, backend.Welcome, error)
}

// doneBackend is implemented by *backend.Client so the remote update waiter terminates
// deterministically when a connection closes or is refused.
type doneBackend interface {
	Done() <-chan struct{}
}

type remoteHostConnectedMsg struct {
	dialSeq        int
	target         backend.PeerRef
	taskID         string
	catalogKey     string
	returnAllHosts bool
	fromLocalChat  bool
	backend        backend.Backend
	welcome        backend.Welcome
	closeFn        func()
	cancelWatch    func() bool // disarms dialCtx cancellation hook only once accepted on UI loop
	warmed         bool        // true if pre-warm finished before the 3s cap
	err            error
}

type remoteHostUpdateMsg struct {
	seq    int
	update manager.Update
	closed bool
}

type remoteSessionMetaLoadedMsg struct {
	hostSeq int
	epoch   uint64
	entries map[string]core.SessionMeta
	keyGens map[string]uint64
}

type remoteMetaOverlayEntry struct {
	meta  core.SessionMeta
	opSeq uint64
}

type remoteInterruptedLoadedMsg struct {
	hostSeq int
	gen     uint64
	stopped map[string]bool
}

type remoteUploadSendKind int

const (
	remoteSendPrompt remoteUploadSendKind = iota
	remoteSendPromptNow
	remoteSendSideSubagent
)

type remoteUploadSendDoneMsg struct {
	seq    int
	host   backend.PeerRef
	taskID string
	kind   remoteUploadSendKind
	text   string
	atts   []core.Attachment
	child  core.Task
	err    error
}

// SetPeerDialer configures how this window attaches to paired remote hosts.
func (m *Model) SetPeerDialer(d PeerDialer) {
	m.peerDialer = d
}

// local returns this computer's own backend (window preferences, peer list, phone link).
func (m *Model) local() backend.Backend {
	if m.localMgr != nil {
		return m.localMgr
	}
	return m.mgr
}

// onRemoteHost reports whether m.mgr is currently attached to a remote peer host.
func (m *Model) onRemoteHost() bool {
	return m.activeHost.Name != "" || m.activeHost.ID != ""
}

// activeHostName is the display name of the currently attached or connecting remote host.
func (m *Model) activeHostName() string {
	if m.activeHost.Name != "" {
		return m.activeHost.Name
	}
	return m.hostConnecting
}

func samePeerRef(a, b backend.PeerRef) bool {
	if a.ID != "" && b.ID != "" {
		return a.ID == b.ID
	}
	if a.URL != "" && b.URL != "" {
		return a.URL == b.URL
	}
	return a.Name != "" && a.Name == b.Name
}

// remoteDraftKey keys remote per-session drafts by stable peer identity and task ID so
// switching between sessions on a remote host never cross-contaminates drafts.
func remoteDraftKey(host backend.PeerRef, taskID string) string {
	if taskID == "" {
		return ""
	}
	hk := host.ID
	if hk == "" {
		hk = host.URL
	}
	if hk == "" {
		hk = host.Name
	}
	if hk == "" {
		return ""
	}
	return "peer:" + hk + ":" + taskID
}

func (m *Model) dialRemoteHost(ctx context.Context, target backend.PeerRef) (backend.Backend, backend.Welcome, func(), error) {
	if m.peerDialer != nil {
		return m.peerDialer(ctx, target)
	}
	if d, ok := m.local().(peerBackendDialer); ok {
		c, w, err := d.DialPeerBackend(ctx, target, backend.Hello{DxhVersion: core.Version})
		if err != nil {
			return nil, backend.Welcome{}, nil, err
		}
		return c, w, func() { _ = c.Close() }, nil
	}
	return nil, backend.Welcome{}, nil, fmt.Errorf("remote host attach is unavailable in this window")
}

// cancelPendingHostSwitch aborts any in-flight remote host dial without disturbing the
// currently active host (local or remote).
func (m *Model) cancelPendingHostSwitch(toast bool) bool {
	if m.hostConnecting == "" && m.hostDialCancel == nil {
		return false
	}
	host := m.hostConnecting
	m.hostDialSeq++
	if m.hostDialCancel != nil {
		m.hostDialCancel()
		m.hostDialCancel = nil
	}
	m.hostConnecting = ""
	m.hostPendingTaskID = ""
	if toast && host != "" {
		m.setToast("Cancelled connecting to @" + host)
	}
	return true
}

// attachRemoteHost transactionally connects to target's full backend.Backend.
// The currently active backend (local OR another remote host A) stays completely alive and
// untouched until target connects cleanly; on failure or cancellation, A keeps working.
func (m *Model) attachRemoteHost(target backend.PeerRef, taskID, catalogKey string, returnAllHosts, fromLocalChat bool) tea.Cmd {
	// Already attached to this host: switch task or stay in catalog with zero re-dial.
	if m.onRemoteHost() && samePeerRef(m.activeHost, target) {
		m.cancelPendingHostSwitch(false)
		if taskID != "" {
			if _, ok := m.mgr.SnapshotMeta(taskID); ok {
				m.setActiveTask(taskID)
				m.mode = modeChat
				return m.ensureGitStatusCmd(m.activeTaskCwd())
			}
		}
		if !fromLocalChat {
			m.mode = modeCatalog
		}
		return nil
	}

	// Cancel any earlier pending dial, keeping the currently active backend alive.
	if m.hostDialCancel != nil {
		m.hostDialCancel()
		m.hostDialCancel = nil
	}
	m.hostDialSeq++
	dialSeq := m.hostDialSeq

	dialCtx, dialCancel := context.WithTimeout(context.Background(), 20*time.Second)
	m.hostDialCancel = dialCancel
	m.hostConnecting = target.Name
	m.hostPendingTaskID = taskID
	m.setToast(fmt.Sprintf("⑂ Connecting to @%s…", target.Name))

	warmTop := fromLocalChat || (!m.onRemoteHost() && m.mode == modeChat && catalogKey == "" && !returnAllHosts)

	return func() tea.Msg {
		b, w, rawClose, err := m.dialRemoteHost(dialCtx, target)
		var closeOnce sync.Once
		var closeFn func()
		if rawClose != nil {
			closeFn = func() { closeOnce.Do(rawClose) }
		}
		var cancelWatch func() bool
		if err == nil && closeFn != nil {
			// Keep the cancellation hook armed across warm-up AND message delivery until
			// handleRemoteHostConnected explicitly accepts ownership, so closing the Model
			// while remoteHostConnectedMsg is still queued can never strand the connection.
			cancelWatch = context.AfterFunc(dialCtx, func() {
				closeFn()
			})
		}
		warmed := false
		if err == nil && b != nil && dialCtx.Err() == nil {
			warmed = warmRemoteBackendCache(dialCtx, b, taskID, warmTop)
		}
		// If the dial was cancelled (e.g. Esc or Model.Close()) after the socket opened,
		// close the newly opened connection immediately so it never leaks.
		if dialCtx.Err() != nil {
			if cancelWatch != nil {
				cancelWatch()
			}
			if closeFn != nil {
				closeFn()
			}
			dialCancel()
			return remoteHostConnectedMsg{
				dialSeq: dialSeq,
				target:  target,
				err:     dialCtx.Err(),
			}
		}
		if err != nil {
			dialCancel()
		}
		return remoteHostConnectedMsg{
			dialSeq:        dialSeq,
			target:         target,
			taskID:         taskID,
			catalogKey:     catalogKey,
			returnAllHosts: returnAllHosts,
			fromLocalChat:  fromLocalChat,
			backend:        b,
			welcome:        w,
			closeFn:        closeFn,
			cancelWatch:    cancelWatch,
			warmed:         warmed,
			err:            err,
		}
	}
}

func (m *Model) handleRemoteHostConnected(msg remoteHostConnectedMsg) (tea.Model, tea.Cmd) {
	if msg.dialSeq != m.hostDialSeq {
		if msg.cancelWatch != nil {
			msg.cancelWatch()
		}
		if msg.closeFn != nil {
			msg.closeFn()
		}
		return m, nil
	}
	// Disarm the dialCtx cancellation hook BEFORE cancelling m.hostDialCancel; if Stop returns
	// false, dialCtx already timed out/cancelled and closed closeFn concurrently.
	if msg.cancelWatch != nil && !msg.cancelWatch() {
		if m.hostDialCancel != nil {
			m.hostDialCancel()
			m.hostDialCancel = nil
		}
		m.hostConnecting = ""
		m.hostPendingTaskID = ""
		if msg.closeFn != nil {
			msg.closeFn()
		}
		m.setErrorToast(fmt.Sprintf("@%s: connection timed out", msg.target.Name))
		return m, nil
	}
	if m.hostDialCancel != nil {
		m.hostDialCancel()
		m.hostDialCancel = nil
	}
	m.hostConnecting = ""
	m.hostPendingTaskID = ""
	if msg.err != nil {
		// Active host (local or previous remote A) is still intact and untouched.
		m.setErrorToast(fmt.Sprintf("@%s: %v", msg.target.Name, msg.err))
		return m, nil
	}

	// Commit transaction: save outgoing host state, close old remote if switching A -> B,
	// and atomically swap m.mgr to the newly connected remote backend.
	if !m.onRemoteHost() {
		if msg.fromLocalChat || m.mode == modeChat {
			m.hostReturnMode = modeChat
		} else {
			m.hostReturnMode = modeCatalog
		}
		m.hostReturnTaskID = m.activeTaskID
		m.hostSavedInput = append([]rune(nil), m.inputRunes...)
		m.hostSavedPos = m.inputPos
		m.hostSavedAtts = append([]core.Attachment(nil), m.attachments...)
		m.hostSavedComposers = m.sessionComposers
	} else {
		m.saveRemoteDraft()
		m.closeRemoteHost()
	}

	m.hostSwitchSeq++
	seq := m.hostSwitchSeq

	m.mgr = msg.backend
	m.activeHost = msg.target
	m.activeHostVersion = msg.welcome.DxhVersion
	m.remoteHostClose = msg.closeFn
	m.hostReturnCatalogKey = msg.catalogKey
	m.hostReturnAllHosts = msg.returnAllHosts
	m.sessionComposers = m.hydrateRemoteDrafts(msg.target)
	m.remoteNotifyTasks = make(map[string]taskNotifyTrack)
	m.inputRunes = nil
	m.inputPos = 0
	m.attachments = nil
	m.resetHostCaches()
	if msg.warmed {
		m.draining = m.mgr.Draining()
		m.providerUsage = m.mgr.ProviderUsageSnapshot()
	} else if msg.welcome.Draining {
		m.draining = m.mgr.Draining()
	}

	uCtx, uCancel := context.WithCancel(context.Background())
	m.hostUpdateCtx = uCtx
	m.hostUpdateCancel = uCancel
	m.hostBg = newRemoteAsyncWorker(uCtx, m.mgr)

	var cmds []tea.Cmd
	m.usageLoading = true
	cmds = append(cmds, waitForRemoteHostUpdate(uCtx, seq, m.mgr), m.fetchModelsCmd(), m.fetchUsageCmd())
	if !m.hasBulkReads() {
		cmds = append(cmds, m.fetchRemoteSessionMetaCmd(), m.fetchRemoteInterruptedCmd())
	}

	// Select target task or stay in the remote host's live Catalog.
	switch {
	case msg.taskID != "":
		if sn, ok := m.mgr.SnapshotMeta(msg.taskID); ok {
			m.activeTaskID = sn.Task.ID
			m.restoreRemoteDraft(msg.target, sn.Task.ID)
			m.mode = modeChat
			cmds = append(cmds, m.ensureGitStatusCmd(sn.Task.Cwd))
		} else {
			detachCmd := m.detachRemoteHost("", true)
			m.setErrorToast("That session is no longer available on @" + msg.target.Name)
			return m, detachCmd
		}
	case msg.fromLocalChat || (m.hostReturnMode == modeChat && msg.catalogKey == "" && !msg.returnAllHosts):
		// Opened via `/peer view <host>`: jump directly into the host's most relevant session.
		snaps := m.mgr.SortedSnapshots()
		chosen := ""
		for _, sn := range snaps {
			if sn.Task.Archived {
				continue
			}
			if sn.Task.State == core.StateNeedsInput || sn.PendingInput != nil {
				chosen = sn.Task.ID
				break
			}
			if chosen == "" {
				chosen = sn.Task.ID
			}
		}
		if chosen != "" {
			m.activeTaskID = chosen
			m.restoreRemoteDraft(msg.target, chosen)
			m.mode = modeChat
			cmds = append(cmds, m.ensureGitStatusCmd(m.activeTaskCwd()))
		} else {
			m.mode = modeCatalog
			m.catalogFolder, m.catalogCursor = "", 0
			cmds = append(cmds, m.startCatalogScanCmd())
		}
	default:
		// Selected host from Catalog Hosts page: show the remote host's live Catalog.
		m.mode = modeCatalog
		m.catalogHostPicker = false
		m.catalogHostChosen = true
		m.catalogFolder, m.catalogCursor = "", 0
		cmds = append(cmds, m.startCatalogScanCmd(), m.ensureSelectedPeekCmd())
	}
	m.setToast(fmt.Sprintf("⑂ Connected to @%s", msg.target.Name))
	return m, tea.Batch(cmds...)
}

// warmRemoteBackendCache populates the remote client's read cache in parallel over the
// multiplexed WebSocket (one single RTT instead of sequential stalls when entering chat or
// pressing Esc to Catalog), propagating a 3s deadline context through every RPC so nothing
// lingers behind fetch mutexes on timeout or cancellation.
func warmRemoteBackendCache(ctx context.Context, b backend.Backend, taskID string, warmTopTask bool) bool {
	if b == nil || ctx.Err() != nil {
		return false
	}
	warmCtx, warmCancel := context.WithTimeout(ctx, 3*time.Second)
	defer warmCancel()
	if rc, ok := b.(*backend.Client); ok {
		rc.WarmRemoteCatalog(warmCtx, taskID, warmTopTask)
		return warmCtx.Err() == nil
	}
	calls := []func(){
		func() { _ = b.SortedSnapshots() },
		func() { _ = b.AllLinkedNativeKeys() },
		func() { _ = b.ListParked() },
		func() { _ = b.PinnedFolders() },
		func() { _ = b.ArchivedFolders() },
		func() { _ = b.ProviderUsageSnapshot() },
		func() { _ = b.InstalledHarnesses() },
		func() { _ = b.Draining() },
		func() { _ = b.AllSessionMeta() },
		func() { _ = b.KilledNative() },
		func() { _ = b.AllInterruptedWork() },
	}
	for _, h := range allHarnesses {
		harness := h
		calls = append(calls, func() { _ = b.ProviderPermissions(harness) })
	}
	if taskID != "" {
		calls = append(calls, func() { _, _ = b.Snapshot(taskID) })
	}
	var wg sync.WaitGroup
	done := make(chan struct{})
	for _, fn := range calls {
		wg.Add(1)
		go func(f func()) {
			defer wg.Done()
			f()
		}(fn)
	}
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-warmCtx.Done():
		return false
	}
}

func waitForRemoteHostUpdate(ctx context.Context, seq int, b backend.Backend) tea.Cmd {
	if b == nil {
		return nil
	}
	ch := b.Updates()
	var doneCh <-chan struct{}
	if db, ok := b.(doneBackend); ok {
		doneCh = db.Done()
	}
	if ch == nil && doneCh == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case <-doneCh:
			return remoteHostUpdateMsg{seq: seq, closed: true}
		case u, ok := <-ch:
			if !ok {
				return remoteHostUpdateMsg{seq: seq, closed: true}
			}
			// Coalesce bursty streaming "event" updates already buffered in the channel so Bubble Tea
			// redraws once per token burst instead of stalling behind back-to-back renders. Never
			// coalesce lifecycle updates ("state", "task", "tasks", etc.) so state transitions are
			// never dropped.
			if u.Kind == "event" {
				for i := 0; i < 64; i++ {
					select {
					case <-ctx.Done():
						return nil
					case <-doneCh:
						return remoteHostUpdateMsg{seq: seq, closed: true}
					case next, ok := <-ch:
						if !ok {
							return remoteHostUpdateMsg{seq: seq, closed: true}
						}
						u = next
						if next.Kind != "event" {
							return remoteHostUpdateMsg{seq: seq, update: u}
						}
					default:
						return remoteHostUpdateMsg{seq: seq, update: u}
					}
				}
			}
			return remoteHostUpdateMsg{seq: seq, update: u}
		}
	}
}

func (m *Model) handleRemoteHostUpdate(msg remoteHostUpdateMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.hostSwitchSeq || !m.onRemoteHost() {
		return m, nil
	}
	if msg.closed {
		host := m.activeHost.Name
		cmd := m.detachRemoteHost(fmt.Sprintf("⑂ Disconnected from @%s — returned to local view", host), false)
		return m, cmd
	}
	var extras []tea.Cmd
	switch msg.update.Kind {
	case "usage":
		m.providerUsage = m.mgr.ProviderUsageSnapshot()
		m.lastUsageRefresh = time.Now()
		m.usageLoading = false
	case backend.UpdateConnection:
		if _, cut := m.cutOff(); !cut {
			// Reconnect just cleared the remote read cache. Run cache warm-up, usage,
			// draining, alert checks, and legacy hydration asynchronously off the UI thread
			// (completed in remoteReconnectStateMsg) so nothing blocks on cleared cache reads.
			if cmd := m.afterReconnect(); cmd != nil {
				extras = append(extras, cmd)
			}
			if !m.hasBulkReads() {
				m.invalidateRemoteMeta()
				m.remoteInterruptedNeedListRescan = true
			}
			if m.hostUpdateCancel == nil {
				return m, nil
			}
			wait := waitForRemoteHostUpdate(m.hostUpdateCtx, msg.seq, m.mgr)
			if len(extras) > 0 {
				return m, tea.Batch(append([]tea.Cmd{wait}, extras...)...)
			}
			return m, wait
		} else {
			m.remoteReconnectWarming = false
		}
	case manager.UpdateDraining:
		m.draining = m.mgr.Draining()
	case backend.UpdateCacheRefresh:
		// Background stale-while-revalidate refresh landed; sync model-owned fields and re-render.
		switch msg.update.TaskID {
		case "usage":
			m.providerUsage = m.mgr.ProviderUsageSnapshot()
			m.lastUsageRefresh = time.Now()
			m.usageLoading = false
		case "draining":
			m.draining = m.mgr.Draining()
		case "meta":
			if !m.hasBulkReads() {
				m.invalidateRemoteMeta()
				if cmd := m.fetchRemoteSessionMetaCmd(); cmd != nil {
					extras = append(extras, cmd)
				}
			} else {
				m.pruneRemoteMetaOverlay()
			}
		case "list":
			if !m.hasBulkReads() {
				// Re-check for newly arrived task rows that were absent in the stale SWR list.
				if cmd := m.fetchRemoteSessionMetaCmd(); cmd != nil {
					extras = append(extras, cmd)
				}
				if m.remoteInterruptedNeedListRescan {
					m.remoteInterruptedNeedListRescan = false
					if cmd := m.fetchRemoteInterruptedCmd(); cmd != nil {
						extras = append(extras, cmd)
					}
				}
			}
		}
	case "session_meta":
		if m.hasBulkReads() {
			if m.hostBg != nil {
				m.hostBg.scheduleRewarm(rewarmSessionMeta)
			}
		} else {
			m.invalidateRemoteMeta()
			if cmd := m.fetchRemoteSessionMetaCmd(); cmd != nil {
				extras = append(extras, cmd)
			}
		}
	case "folders":
		if m.hostBg != nil {
			m.hostBg.scheduleRewarm(rewarmFolders)
		}
	case "parked":
		if m.hostBg != nil {
			m.hostBg.scheduleRewarm(rewarmParked)
		}
	case manager.UpdateCron:
		if m.hostBg != nil {
			m.hostBg.scheduleRewarmProject(rewarmCron, m.activeProject())
		}
	case manager.UpdateHQTopics:
		if m.hostBg != nil {
			m.hostBg.scheduleRewarmProject(rewarmTopics, m.activeProject())
		}
	case "tasks", "task":
		if m.hostBg != nil {
			m.hostBg.scheduleRewarm(rewarmAll)
		}
		if !m.hasBulkReads() {
			m.invalidateRemoteMeta()
			if cmd := m.fetchRemoteSessionMetaCmd(); cmd != nil {
				extras = append(extras, cmd)
			}
			m.remoteInterruptedNeedListRescan = true
			if cmd := m.fetchRemoteInterruptedCmd(); cmd != nil {
				extras = append(extras, cmd)
			}
		}
	case "state":
		if !m.hasBulkReads() {
			m.remoteInterruptedNeedListRescan = true
			if cmd := m.fetchRemoteInterruptedCmd(); cmd != nil {
				extras = append(extras, cmd)
			}
		}
	}
	m.checkRemoteTaskAlerts()
	if m.hostUpdateCancel == nil {
		return m, nil
	}
	wait := waitForRemoteHostUpdate(m.hostUpdateCtx, msg.seq, m.mgr)
	if len(extras) > 0 {
		return m, tea.Batch(append([]tea.Cmd{wait}, extras...)...)
	}
	return m, wait
}

func (m *Model) completedRemoteMetaSeq() uint64 {
	if m.hostBg == nil {
		return 0
	}
	return m.hostBg.completedMetaSeq.Load()
}

func (m *Model) pruneRemoteMetaOverlay() {
	if len(m.remoteMetaOverlay) == 0 {
		return
	}
	done := m.completedRemoteMetaSeq()
	for k, ov := range m.remoteMetaOverlay {
		if ov.opSeq <= done {
			delete(m.remoteMetaOverlay, k)
		}
	}
}

// sessionMetaLookup returns a fast O(1) lookup for session metadata without N+1 RPCs on the UI
// goroutine. Modern servers/peers (v0.5.3+) answer in one cached AllSessionMeta() RPC merged
// with any in-flight optimistic async mutations; legacy remote peers read from the
// asynchronously hydrated remoteMetaCache.
func (m *Model) sessionMetaLookup() func(string) core.SessionMeta {
	if m.mgr == nil {
		return func(string) core.SessionMeta { return core.SessionMeta{} }
	}
	if m.hasBulkReads() {
		all := m.mgr.AllSessionMeta()
		if m.onRemoteHost() && len(m.remoteMetaOverlay) > 0 {
			overlay := m.remoteMetaOverlay
			done := m.completedRemoteMetaSeq()
			return func(key string) core.SessionMeta {
				if ov, ok := overlay[key]; ok && ov.opSeq > done {
					return ov.meta
				}
				return all[key]
			}
		}
		return func(key string) core.SessionMeta { return all[key] }
	}
	if m.onRemoteHost() {
		cache := m.remoteMetaCache
		return func(key string) core.SessionMeta { return cache[key] }
	}
	return m.mgr.SessionMeta
}

// isKilledNativeLookup returns a fast lookup for killed native sessions without N+1 RPCs.
func (m *Model) isKilledNativeLookup() func(core.Harness, string, time.Time) bool {
	if m.mgr == nil {
		return func(core.Harness, string, time.Time) bool { return false }
	}
	if m.hasBulkReads() {
		killed := m.mgr.KilledNative()
		if len(killed) == 0 {
			return func(core.Harness, string, time.Time) bool { return false }
		}
		return func(h core.Harness, sessionID string, updatedAt time.Time) bool {
			return manager.IsNativeKilledAt(killed, h, sessionID, updatedAt)
		}
	}
	if m.onRemoteHost() {
		// Legacy peers' DiscoverProvider already filters killed sessions server-side; track
		// kills initiated from this window locally until the follow-up scan completes.
		killed := m.remoteKilledNative
		if len(killed) == 0 {
			return func(core.Harness, string, time.Time) bool { return false }
		}
		return func(h core.Harness, sessionID string, updatedAt time.Time) bool {
			return manager.IsNativeKilledAt(killed, h, sessionID, updatedAt)
		}
	}
	return m.mgr.IsKilledNative
}

func (m *Model) recordRemoteKilledNative(h core.Harness, nativeID string) {
	if !m.onRemoteHost() || m.hasBulkReads() || nativeID == "" {
		return
	}
	if m.remoteKilledNative == nil {
		m.remoteKilledNative = make(map[string]time.Time)
	}
	m.remoteKilledNative[string(h)+":"+nativeID] = time.Now()
}

func (m *Model) invalidateRemoteMeta() {
	m.remoteMetaEpoch++
	if m.remoteMetaEpoch == 0 {
		m.remoteMetaEpoch = 1
	}
	m.remoteMetaDirty = true
}

func (m *Model) updateRemoteMetaCache(key string, fn func(*core.SessionMeta)) {
	if !m.onRemoteHost() || key == "" {
		return
	}
	if m.hasBulkReads() {
		if m.remoteMetaOverlay == nil {
			return
		}
		if ov, ok := m.remoteMetaOverlay[key]; ok {
			fn(&ov.meta)
			m.remoteMetaOverlay[key] = ov
		}
		return
	}
	if m.remoteMetaCache == nil {
		m.remoteMetaCache = make(map[string]core.SessionMeta)
	}
	if m.remoteMetaGen == nil {
		m.remoteMetaGen = make(map[string]uint64)
	}
	if m.remoteMetaLoaded == nil {
		m.remoteMetaLoaded = make(map[string]uint64)
	}
	cur := m.remoteMetaCache[key]
	fn(&cur)
	m.remoteMetaCache[key] = cur
	m.remoteMetaGen[key]++
	if m.remoteMetaEpoch == 0 {
		m.remoteMetaEpoch = 1
	}
	m.remoteMetaLoaded[key] = m.remoteMetaEpoch
}

// enqueueRemoteMetaMutation applies an optimistic metadata update immediately on the UI thread
// (keeping rendering 0ms non-blocking on WAN links) and runs the RPC + deduplicated cache
// reconciliation on the serialized remoteAsyncWorker without bumping synchronous read epochs.
func (m *Model) enqueueRemoteMetaMutation(key string, mutate func(*core.SessionMeta), method string, fallback func(), args ...any) {
	if key != "" && mutate != nil {
		if m.hasBulkReads() {
			base := m.sessionMetaLookup()(key)
			mutate(&base)
			m.remoteMetaOpSeq++
			opSeq := m.remoteMetaOpSeq
			if m.remoteMetaOverlay == nil {
				m.remoteMetaOverlay = make(map[string]remoteMetaOverlayEntry)
			}
			m.remoteMetaOverlay[key] = remoteMetaOverlayEntry{meta: base, opSeq: opSeq}
			mgr := m.mgr
			ctx := m.hostUpdateCtx
			if ctx == nil {
				ctx = context.Background()
			}
			bg := m.hostBg
			m.enqueueRemoteAsync(func() {
				if rc, ok := mgr.(*backend.Client); ok {
					_ = rc.RunAsyncMetaOp(ctx, method, args...)
					_ = rc.RefreshCachedRead(ctx, "AllSessionMeta")
				} else if fallback != nil {
					fallback()
				}
				if bg != nil {
					bg.completedMetaSeq.Store(opSeq)
				}
			})
			return
		}
		m.updateRemoteMetaCache(key, mutate)
	}
	mgr := m.mgr
	ctx := m.hostUpdateCtx
	if ctx == nil {
		ctx = context.Background()
	}
	m.enqueueRemoteAsync(func() {
		if rc, ok := mgr.(*backend.Client); ok {
			_ = rc.RunAsyncMetaOp(ctx, method, args...)
		} else if fallback != nil {
			fallback()
		}
	})
}

// fetchRemoteSessionMetaCmd hydrates session metadata asynchronously in bounded single-flight
// batches ONLY when attached to a legacy remote peer (<v0.5.3) without BulkReads. Prioritizes
// active-folder sessions first, bounds concurrency to one batch at a time, and uses epoch
// checks + fresh reads (bypassing SWR) so invalidations never drop updates.
func (m *Model) fetchRemoteSessionMetaCmd() tea.Cmd {
	if !m.onRemoteHost() || m.mgr == nil || m.hasBulkReads() {
		return nil
	}
	if m.remoteMetaBusy {
		m.remoteMetaDirty = true
		return nil
	}
	if m.remoteMetaEpoch == 0 {
		m.remoteMetaEpoch = 1
	}
	epoch := m.remoteMetaEpoch
	if m.remoteMetaLoaded == nil {
		m.remoteMetaLoaded = make(map[string]uint64)
	}
	const batchSize = 40
	var keys []string
	keyGens := make(map[string]uint64, batchSize)
	seenInBatch := make(map[string]bool, batchSize)
	addKey := func(k string) {
		if k == "" || len(keys) >= batchSize || seenInBatch[k] {
			return
		}
		if m.remoteMetaLoaded[k] == epoch {
			return
		}
		seenInBatch[k] = true
		keyGens[k] = m.remoteMetaGen[k]
		keys = append(keys, k)
	}
	snaps := m.mgr.SortedSnapshots()
	discovered := m.catalogNativeSessions()
	// Prioritize active folder rows first so the visible view hydrates immediately.
	if m.catalogFolder != "" {
		for _, s := range snaps {
			if projectRootForTab(s.Task.Cwd) == m.catalogFolder {
				addKey(sessionKeyFor(s.Task.ActiveHarness, s.NativeID, s.Task.ID))
			}
		}
		for _, ds := range discovered {
			if projectRootForTab(ds.Cwd) == m.catalogFolder {
				addKey(string(ds.Harness) + ":" + ds.SessionID)
			}
		}
	}
	for _, s := range snaps {
		addKey(sessionKeyFor(s.Task.ActiveHarness, s.NativeID, s.Task.ID))
	}
	for _, ds := range discovered {
		addKey(string(ds.Harness) + ":" + ds.SessionID)
	}
	if len(keys) == 0 {
		m.remoteMetaDirty = false
		return nil
	}
	m.remoteMetaBusy = true
	m.remoteMetaDirty = false
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	ctx := m.hostUpdateCtx
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		const workers = 6
		type pair struct {
			key  string
			meta core.SessionMeta
			ok   bool
		}
		jobs := make(chan string, len(keys))
		for _, k := range keys {
			jobs <- k
		}
		close(jobs)
		outCh := make(chan pair, len(keys))
		freshClient, hasFresh := mgr.(interface {
			SessionMetaFresh(context.Context, string) (core.SessionMeta, error)
		})
		var wg sync.WaitGroup
		for i := 0; i < min(workers, len(keys)); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for k := range jobs {
					if ctx.Err() != nil {
						return
					}
					if hasFresh {
						meta, err := freshClient.SessionMetaFresh(ctx, k)
						if err != nil {
							outCh <- pair{key: k, ok: false}
							continue
						}
						outCh <- pair{key: k, meta: meta, ok: true}
					} else {
						outCh <- pair{key: k, meta: mgr.SessionMeta(k), ok: true}
					}
				}
			}()
		}
		wg.Wait()
		close(outCh)
		entries := make(map[string]core.SessionMeta, len(keys))
		for p := range outCh {
			if p.ok {
				entries[p.key] = p.meta
			}
		}
		return remoteSessionMetaLoadedMsg{hostSeq: hostSeq, epoch: epoch, entries: entries, keyGens: keyGens}
	}
}

func (m *Model) handleRemoteSessionMetaLoaded(msg remoteSessionMetaLoadedMsg) tea.Cmd {
	if msg.hostSeq != m.hostSwitchSeq || !m.onRemoteHost() {
		return nil
	}
	m.remoteMetaBusy = false
	if msg.epoch != m.remoteMetaEpoch {
		// Superseded by an invalidation or reconnect while this batch was in flight: do not
		// mark obsolete keys loaded at the new epoch; schedule fresh hydration immediately.
		return m.fetchRemoteSessionMetaCmd()
	}
	if m.remoteMetaCache == nil {
		m.remoteMetaCache = make(map[string]core.SessionMeta, len(msg.entries))
	}
	if m.remoteMetaLoaded == nil {
		m.remoteMetaLoaded = make(map[string]uint64, len(msg.entries))
	}
	for k, v := range msg.entries {
		m.remoteMetaLoaded[k] = msg.epoch
		// Reject stale responses if an optimistic user mutation bumped this key's generation.
		if m.remoteMetaGen[k] == msg.keyGens[k] {
			m.remoteMetaCache[k] = v
		}
	}
	if len(msg.entries) == 0 && !m.remoteMetaDirty {
		return nil
	}
	return m.fetchRemoteSessionMetaCmd()
}

// fetchRemoteInterruptedCmd hydrates stopped-work indicators asynchronously for legacy remote
// peers (<v0.5.3) without AllInterruptedWork. Coalesces overlapping scans and versions results
// so older scans never overwrite newer state.
func (m *Model) fetchRemoteInterruptedCmd() tea.Cmd {
	if !m.onRemoteHost() || m.mgr == nil || m.hasBulkReads() {
		return nil
	}
	m.remoteInterruptedGen++
	gen := m.remoteInterruptedGen
	if m.remoteInterruptedBusy {
		m.remoteInterruptedDirty = true
		return nil
	}
	m.remoteInterruptedBusy = true
	m.remoteInterruptedDirty = false
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	ctx := m.hostUpdateCtx
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		if mgr.InterruptedSessions() == 0 {
			return remoteInterruptedLoadedMsg{hostSeq: hostSeq, gen: gen}
		}
		snaps := mgr.SortedSnapshots()
		ids := make([]string, 0, len(snaps))
		for _, s := range snaps {
			// Check every managed task (do not filter by potentially stale SWR state).
			ids = append(ids, s.Task.ID)
		}
		if len(ids) == 0 {
			return remoteInterruptedLoadedMsg{hostSeq: hostSeq, gen: gen}
		}
		const workers = 6
		jobs := make(chan string, len(ids))
		for _, id := range ids {
			jobs <- id
		}
		close(jobs)
		var mu sync.Mutex
		stopped := make(map[string]bool)
		var wg sync.WaitGroup
		for i := 0; i < min(workers, len(ids)); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for id := range jobs {
					if ctx.Err() != nil {
						return
					}
					if _, ok := mgr.InterruptedWork(id); ok {
						mu.Lock()
						stopped[id] = true
						mu.Unlock()
					}
				}
			}()
		}
		wg.Wait()
		return remoteInterruptedLoadedMsg{hostSeq: hostSeq, gen: gen, stopped: stopped}
	}
}

func (m *Model) handleRemoteInterruptedLoaded(msg remoteInterruptedLoadedMsg) tea.Cmd {
	if msg.hostSeq != m.hostSwitchSeq || !m.onRemoteHost() {
		return nil
	}
	m.remoteInterruptedBusy = false
	if msg.gen == m.remoteInterruptedGen {
		m.remoteInterrupted = msg.stopped
	}
	if m.remoteInterruptedDirty {
		m.remoteInterruptedDirty = false
		return m.fetchRemoteInterruptedCmd()
	}
	return nil
}

const (
	rewarmSessionMeta uint8 = 1 << iota
	rewarmFolders
	rewarmParked
	rewarmCron
	rewarmTopics
	rewarmAll
)

// remoteAsyncWorker serializes remote fire-and-forget mutations (SetOpenTask, MarkSessionSeen,
// TrimTimelineWindow) without ever stalling the UI thread or dropping the latest SetOpenTask,
// while running cache re-warms independently so a slow re-warm never delays mutations.
type remoteAsyncWorker struct {
	mu               sync.Mutex
	hasOpenTask      bool
	openTaskID       string
	ops              []func()
	opWake           chan struct{}
	rewarmBits       uint8
	rewarmProject    string
	rewarmWake       chan struct{}
	completedMetaSeq atomic.Uint64
}

func newRemoteAsyncWorker(ctx context.Context, mgr backend.Backend) *remoteAsyncWorker {
	w := &remoteAsyncWorker{
		opWake:     make(chan struct{}, 1),
		rewarmWake: make(chan struct{}, 1),
	}
	// Goroutine 1: strictly FIFO mutations + latest-wins SetOpenTask (never blocked by re-warm).
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.opWake:
			}
			for {
				if ctx.Err() != nil {
					return
				}
				w.mu.Lock()
				var fn func()
				var sendOpen bool
				var openID string
				if len(w.ops) > 0 {
					fn = w.ops[0]
					w.ops = w.ops[1:]
				} else if w.hasOpenTask {
					sendOpen = true
					openID = w.openTaskID
					w.hasOpenTask = false
				}
				w.mu.Unlock()
				if fn != nil {
					fn()
					continue
				}
				if sendOpen {
					mgr.SetOpenTask(openID)
					continue
				}
				break
			}
		}
	}()
	// Goroutine 2: coalescing background cache re-warm (isolated from mutations).
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.rewarmWake:
			}
			for {
				if ctx.Err() != nil {
					return
				}
				w.mu.Lock()
				bits := w.rewarmBits
				project := w.rewarmProject
				w.rewarmBits = 0
				w.mu.Unlock()
				if bits == 0 {
					break
				}
				switch {
				case bits&rewarmAll != 0:
					warmRemoteBackendCache(ctx, mgr, "", false)
				default:
					if rc, ok := mgr.(*backend.Client); ok {
						rctx, rcancel := context.WithTimeout(ctx, 3*time.Second)
						if bits&rewarmSessionMeta != 0 {
							_ = rc.RefreshCachedRead(rctx, "AllSessionMeta")
						}
						if bits&rewarmFolders != 0 {
							_ = rc.RefreshCachedRead(rctx, "PinnedFolders")
							_ = rc.RefreshCachedRead(rctx, "ArchivedFolders")
						}
						if bits&rewarmParked != 0 {
							_ = rc.RefreshCachedRead(rctx, "ListParked")
						}
						if bits&rewarmCron != 0 {
							_ = rc.RefreshCachedRead(rctx, "CronList", "")
							if project != "" {
								_ = rc.RefreshCachedRead(rctx, "CronList", project)
							}
						}
						if bits&rewarmTopics != 0 && project != "" {
							_ = rc.RefreshCachedRead(rctx, "ListHQTopics", project)
						}
						rcancel()
					} else {
						if bits&rewarmSessionMeta != 0 {
							_ = mgr.AllSessionMeta()
						}
						if bits&rewarmFolders != 0 {
							_ = mgr.PinnedFolders()
							_ = mgr.ArchivedFolders()
						}
						if bits&rewarmParked != 0 {
							_ = mgr.ListParked()
						}
						if bits&rewarmCron != 0 {
							_ = mgr.CronList("")
							if project != "" {
								_ = mgr.CronList(project)
							}
						}
						if bits&rewarmTopics != 0 && project != "" {
							_ = mgr.ListHQTopics(project)
						}
					}
				}
			}
		}
	}()
	return w
}

func (w *remoteAsyncWorker) setOpenTask(id string) {
	w.mu.Lock()
	w.openTaskID = id
	w.hasOpenTask = true
	w.mu.Unlock()
	select {
	case w.opWake <- struct{}{}:
	default:
	}
}

func (w *remoteAsyncWorker) enqueue(fn func()) {
	if fn == nil {
		return
	}
	w.mu.Lock()
	w.ops = append(w.ops, fn)
	w.mu.Unlock()
	select {
	case w.opWake <- struct{}{}:
	default:
	}
}

func (w *remoteAsyncWorker) scheduleRewarm(bits uint8) {
	w.scheduleRewarmProject(bits, "")
}

func (w *remoteAsyncWorker) scheduleRewarmProject(bits uint8, project string) {
	w.mu.Lock()
	w.rewarmBits |= bits
	if project != "" {
		w.rewarmProject = project
	}
	w.mu.Unlock()
	select {
	case w.rewarmWake <- struct{}{}:
	default:
	}
}

func (m *Model) enqueueRemoteAsync(fn func()) {
	if m.hostBg == nil || fn == nil {
		return
	}
	m.hostBg.enqueue(fn)
}

func (m *Model) setRemoteOpenTask(id string) {
	if m.hostBg == nil {
		return
	}
	m.hostBg.setOpenTask(id)
}

func (m *Model) saveRemoteDraft() {
	if !m.onRemoteHost() {
		return
	}
	// Clear prior saved drafts for this host first so drafts that were sent before switching
	// tasks or detaching never resurrect on re-attach.
	if prefix := remoteDraftPrefix(m.activeHost); prefix != "" {
		for k := range m.hostDrafts {
			if strings.HasPrefix(k, prefix) {
				delete(m.hostDrafts, k)
			}
		}
		for k := range m.hostDraftAtts {
			if strings.HasPrefix(k, prefix) {
				delete(m.hostDraftAtts, k)
			}
		}
	}
	// Save the active session's composer draft and any per-session drafts accumulated on this host.
	if key := remoteDraftKey(m.activeHost, m.activeTaskID); key != "" {
		m.storeHostDraft(key, m.inputRunes, m.attachments)
	}
	for tid, buf := range m.sessionComposers {
		if tid == m.activeTaskID {
			continue
		}
		if key := remoteDraftKey(m.activeHost, tid); key != "" {
			m.storeHostDraft(key, buf.runes, buf.attachments)
		}
	}
}

func remoteDraftPrefix(host backend.PeerRef) string {
	p := remoteDraftKey(host, "x")
	if p == "" {
		return ""
	}
	return strings.TrimSuffix(p, "x")
}

func samePeerHost(a, b backend.PeerRef) bool {
	pa, pb := remoteDraftPrefix(a), remoteDraftPrefix(b)
	return pa != "" && pa == pb
}

// mergeComposerDraft preserves a failed submission alongside any draft the user already
// started typing so neither text nor attachments are ever silently dropped.
func mergeComposerDraft(failedText string, failedAtts []core.Attachment, existingRunes []rune, existingAtts []core.Attachment) ([]rune, []core.Attachment, bool) {
	hadExisting := len(existingRunes) > 0 || len(existingAtts) > 0
	var runes []rune
	switch {
	case failedText != "" && len(existingRunes) > 0:
		runes = append([]rune(failedText+"\n"), existingRunes...)
	case failedText != "":
		runes = []rune(failedText)
	default:
		runes = append([]rune(nil), existingRunes...)
	}
	atts := make([]core.Attachment, 0, len(failedAtts)+len(existingAtts))
	atts = append(atts, failedAtts...)
	atts = append(atts, existingAtts...)
	return runes, atts, hadExisting
}

func (m *Model) storeHostDraft(key string, runes []rune, atts []core.Attachment) {
	if len(runes) == 0 {
		delete(m.hostDrafts, key)
	} else {
		if m.hostDrafts == nil {
			m.hostDrafts = make(map[string][]rune)
		}
		m.hostDrafts[key] = append([]rune(nil), runes...)
	}
	if len(atts) == 0 {
		delete(m.hostDraftAtts, key)
	} else {
		if m.hostDraftAtts == nil {
			m.hostDraftAtts = make(map[string][]core.Attachment)
		}
		m.hostDraftAtts[key] = append([]core.Attachment(nil), atts...)
	}
}

func (m *Model) hydrateRemoteDrafts(host backend.PeerRef) map[string]composerBuf {
	out := make(map[string]composerBuf)
	prefix := remoteDraftKey(host, "x")
	if prefix == "" {
		return out
	}
	prefix = strings.TrimSuffix(prefix, "x")
	for k, runes := range m.hostDrafts {
		if tid, ok := strings.CutPrefix(k, prefix); ok && tid != "" {
			buf := out[tid]
			buf.runes = append([]rune(nil), runes...)
			buf.pos = len(buf.runes)
			out[tid] = buf
		}
	}
	for k, atts := range m.hostDraftAtts {
		if tid, ok := strings.CutPrefix(k, prefix); ok && tid != "" {
			buf := out[tid]
			buf.attachments = append([]core.Attachment(nil), atts...)
			out[tid] = buf
		}
	}
	return out
}

func (m *Model) restoreRemoteDraft(host backend.PeerRef, taskID string) {
	if buf, ok := m.sessionComposers[taskID]; ok {
		m.inputRunes = append([]rune(nil), buf.runes...)
		m.inputPos = min(buf.pos, len(m.inputRunes))
		m.attachments = append([]core.Attachment(nil), buf.attachments...)
		delete(m.sessionComposers, taskID)
		return
	}
	key := remoteDraftKey(host, taskID)
	if key == "" {
		return
	}
	m.inputRunes = append([]rune(nil), m.hostDrafts[key]...)
	m.inputPos = len(m.inputRunes)
	m.attachments = append([]core.Attachment(nil), m.hostDraftAtts[key]...)
}

func (m *Model) closeRemoteHost() {
	if m.hostUpdateCancel != nil {
		m.hostUpdateCancel()
		m.hostUpdateCancel = nil
	}
	m.hostUpdateCtx = nil
	m.hostBg = nil
	if m.remoteHostClose != nil {
		m.remoteHostClose()
		m.remoteHostClose = nil
	}
}

func (m *Model) resetHostCaches() {
	m.activeTaskID = ""
	m.reportedOpenTask = ""
	m.artifacts = nil
	m.fileCache = nil
	m.gitCache = nil
	m.providerModels = map[core.Harness]discover.ProviderModels{}
	m.modelsFetchedAt = map[core.Harness]time.Time{}
	m.modelsFetching = map[core.Harness]bool{}
	m.discoverRes = discover.Result{}
	m.provSessions = map[core.Harness][]discover.Session{}
	m.loadingProvs = map[core.Harness]bool{}
	m.catalogLoading = false
	m.catalogImporting = false
	m.catalogJump = catalogSourceJump{}
	m.catalogDraft = ""
	m.historyLoading = false
	m.catalogDeepLoaded = false
	m.catalogUsedMaxAge = false
	m.catalogOlderLoaded = false
	m.catalogShowOlder = false
	m.catalogFolderHistory = catalogFolderHistory{}
	m.peekCache = make(map[string]discover.PeekData)
	m.peekPending = make(map[string]bool)
	m.tlCache.valid = false
	m.olderHistoryLoading = false
	m.olderHistoryTaskID = ""
	m.scrollFromBottom = 0
	m.blurHQSide()
	m.hqNotesCursor = 0
	m.cancelNoteFloatDelete()
	m.clearChatSelection()
	m.resetPromptHistory()
	m.slashCursor = 0
	m.slashHidden = false
	m.mentionCursor = 0
	m.mentionHidden = false
	m.catalogAsk.reset()
	m.catalogAssistant.reset()
	m.catalogTopics.reset()
	m.catalogAsking = false
	m.topicsSeen = topicsSeenState{}
	m.remoteMetaCache = nil
	m.remoteMetaOverlay = nil
	m.remoteMetaOpSeq = 0
	m.remoteMetaLoaded = nil
	m.remoteMetaEpoch = 1
	m.remoteMetaBusy = false
	m.remoteMetaDirty = false
	m.remoteMetaGen = nil
	m.remoteKilledNative = nil
	m.remoteInterrupted = nil
	m.remoteInterruptedGen = 0
	m.remoteInterruptedBusy = false
	m.remoteInterruptedDirty = false
	m.remoteInterruptedNeedListRescan = false
	m.remoteReconnectWarming = false
	m.draining = ""
	if m.mgr != nil && !m.onRemoteHost() {
		m.draining = m.mgr.Draining()
		m.providerUsage = m.mgr.ProviderUsageSnapshot()
		if m.local() != nil {
			m.loadTopics()
		}
	} else {
		m.providerUsage = nil
	}
}

// detachRemoteHost closes the active remote host Backend, switches m.mgr back to this
// computer's local backend, restores local drafts, and returns a tea.Cmd to refresh local
// discovery/models/usage.
func (m *Model) detachRemoteHost(toast string, toCatalog bool) tea.Cmd {
	m.closeVoice()
	m.cancelPendingHostSwitch(false)
	if !m.onRemoteHost() {
		if toast != "" {
			m.setToast(toast)
		}
		return nil
	}
	key := m.hostReturnCatalogKey
	m.saveRemoteDraft()
	m.closeRemoteHost()
	m.hostSwitchSeq++
	m.activeHost = backend.PeerRef{}
	m.activeHostVersion = ""
	m.hostReturnCatalogKey = ""
	m.hostReturnAllHosts = false
	m.remoteNotifyTasks = nil
	if m.localMgr != nil {
		m.mgr = m.localMgr
	}
	m.resetHostCaches()

	// Always restore the local task ID alongside its saved composer draft so a subsequent
	// setActiveTask never misassigns or overwrites local drafts.
	m.activeTaskID = m.hostReturnTaskID
	m.inputRunes = append([]rune(nil), m.hostSavedInput...)
	m.inputPos = min(m.hostSavedPos, len(m.inputRunes))
	m.attachments = m.hostSavedAtts
	if m.hostSavedComposers != nil {
		m.sessionComposers = m.hostSavedComposers
	} else {
		m.sessionComposers = make(map[string]composerBuf)
	}
	m.hostSavedInput = nil
	m.hostSavedPos = 0
	m.hostSavedAtts = nil
	m.hostSavedComposers = nil

	if toCatalog {
		m.mode = modeCatalog
		m.restoreCatalogKey(key)
	} else if m.hostReturnMode == modeChat && m.hostReturnTaskID != "" {
		m.mode = modeChat
	} else {
		m.mode = modeCatalog
		m.restoreCatalogKey(key)
	}
	if toast != "" {
		m.setToast(toast)
	}
	return tea.Batch(m.startCatalogScanCmd(), m.fetchModelsCmd(), m.fetchUsageCmd())
}

// addRemoteAttachments validates image count/size caps before attaching on a remote host.
func (m *Model) addRemoteAttachments(atts []core.Attachment) {
	var total int64
	for _, a := range m.attachments {
		total += a.Size
	}
	for _, a := range atts {
		if len(m.attachments) >= peer.MaxStreamImages {
			m.setErrorToast(fmt.Sprintf("A prompt to @%s can carry up to %d images", m.activeHost.Name, peer.MaxStreamImages))
			return
		}
		if total+a.Size > peer.MaxStreamImageBytes {
			m.setErrorToast(fmt.Sprintf("Images to @%s can be up to %s a prompt; this one is %s", m.activeHost.Name, formatByteSize(peer.MaxStreamImageBytes), formatByteSize(a.Size)))
			return
		}
		total += a.Size
		m.attachments = append(m.attachments, a)
	}
}

// sendRemoteAttachmentsCmd uploads local attachment bytes to the active remote host via
// UploadAttachments and then submits the prompt / steer / side sub-agent on that host.
func (m *Model) sendRemoteAttachmentsCmd(kind remoteUploadSendKind, taskID, txt string, atts []core.Attachment, harness core.Harness) tea.Cmd {
	seq := m.hostSwitchSeq
	host := m.activeHost
	mgr := m.mgr
	m.inputRunes = nil
	m.inputPos = 0
	m.attachments = nil
	m.slashCursor = 0
	m.slashHidden = false
	m.scrollFromBottom = 0
	m.triggerPixelSendEvent()

	return func() tea.Msg {
		fail := func(err error) tea.Msg {
			return remoteUploadSendDoneMsg{seq: seq, host: host, taskID: taskID, kind: kind, text: txt, atts: atts, err: err}
		}
		imgs := make([]backend.UploadImage, 0, len(atts))
		total := 0
		for _, a := range atts {
			data, err := os.ReadFile(a.Path)
			if err != nil {
				return fail(err)
			}
			if total += len(data); total > peer.MaxStreamImageBytes {
				return fail(fmt.Errorf("the images are over the %s a prompt can carry", formatByteSize(peer.MaxStreamImageBytes)))
			}
			name := a.Name
			if name == "" {
				name = filepath.Base(a.Path)
			}
			imgs = append(imgs, backend.UploadImage{Name: name, Data: data})
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		uploaded, err := mgr.UploadAttachments(ctx, imgs)
		if err != nil {
			return fail(err)
		}
		switch kind {
		case remoteSendPrompt:
			err = mgr.SendPromptWithAttachments(taskID, txt, uploaded)
		case remoteSendPromptNow:
			err = mgr.SendPromptNowWithAttachments(taskID, txt, uploaded)
		case remoteSendSideSubagent:
			child, serr := mgr.SpawnSideSubagent(taskID, harness, txt, uploaded)
			return remoteUploadSendDoneMsg{seq: seq, host: host, taskID: taskID, kind: kind, text: txt, atts: atts, child: child, err: serr}
		}
		return remoteUploadSendDoneMsg{seq: seq, host: host, taskID: taskID, kind: kind, text: txt, atts: atts, err: err}
	}
}

func (m *Model) handleRemoteUploadSendDone(msg remoteUploadSendDoneMsg) {
	sameHostAttached := m.onRemoteHost() && (msg.seq == m.hostSwitchSeq || samePeerHost(m.activeHost, msg.host))
	if msg.err != nil {
		if sameHostAttached {
			// Restore directly into the live composer if still on the same task (never into
			// sessionComposers[activeTaskID], which switching tasks would overwrite), or into
			// that task's per-session buffer otherwise, merging so no newer draft is lost.
			var merged bool
			if msg.taskID == m.activeTaskID {
				m.inputRunes, m.attachments, merged = mergeComposerDraft(msg.text, msg.atts, m.inputRunes, m.attachments)
				m.inputPos = len(m.inputRunes)
			} else if msg.taskID != "" {
				if m.sessionComposers == nil {
					m.sessionComposers = make(map[string]composerBuf)
				}
				existing := m.sessionComposers[msg.taskID]
				runes, atts, had := mergeComposerDraft(msg.text, msg.atts, existing.runes, existing.attachments)
				merged = had
				m.sessionComposers[msg.taskID] = composerBuf{
					runes:       runes,
					pos:         len(runes),
					attachments: atts,
				}
			}
			if merged {
				m.setErrorToast(fmt.Sprintf("@%s upload failed (kept with your draft): %v", m.activeHost.Name, msg.err))
			} else {
				m.setErrorToast(fmt.Sprintf("@%s: %v", m.activeHost.Name, msg.err))
			}
			return
		}
		// User detached or switched to another host mid-upload: merge into persisted remote draft.
		if key := remoteDraftKey(msg.host, msg.taskID); key != "" {
			runes, atts, _ := mergeComposerDraft(msg.text, msg.atts, m.hostDrafts[key], m.hostDraftAtts[key])
			m.storeHostDraft(key, runes, atts)
		}
		if msg.host.Name != "" {
			m.setErrorToast(fmt.Sprintf("@%s upload failed (draft saved): %v", msg.host.Name, msg.err))
		}
		return
	}
	if msg.seq != m.hostSwitchSeq {
		return
	}
	if msg.kind == remoteSendSideSubagent && msg.child.ID != "" {
		m.setToastFor(fmt.Sprintf("⑂ Running in side sub-agent %q (%s) — watch in sub-agent dock", truncateDisplay(msg.child.Name, 32), msg.child.ActiveHarness), 5*time.Second)
	}
}

// sendAgentMessageCmd dispatches a cross-session relay message asynchronously so failures
// surface to the user and preserve the message text instead of reporting false success.
func (m *Model) sendAgentMessageCmd(fromName string, target core.Task, msgBody, restoreText string) tea.Cmd {
	mgr := m.mgr
	hostSeq := m.hostSwitchSeq
	host := m.activeHost
	taskID := m.activeTaskID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _, err := mgr.SendAgentMessage(ctx, fromName, target.ID, msgBody, false)
		return agentMessageSentMsg{
			hostSeq:       hostSeq,
			host:          host,
			taskID:        taskID,
			targetName:    target.Name,
			targetHarness: target.ActiveHarness,
			restoreText:   restoreText,
			err:           err,
		}
	}
}

// remoteHostUpdateCommand runs /update [check|force|vX.Y.Z] against the active remote host.
func (m *Model) remoteHostUpdateCommand(args string) (tea.Model, tea.Cmd) {
	var req peer.UpdatePeerRequest
	for _, tok := range strings.Fields(args) {
		switch strings.ToLower(tok) {
		case "check", "--check":
			req.CheckOnly = true
		case "force", "--force":
			req.Force = true
		default:
			req.TargetVersion = tok
		}
	}
	what := "Updating dxh on @" + m.activeHost.Name + "…"
	if req.CheckOnly {
		what = "Checking dxh on @" + m.activeHost.Name + "…"
	}
	m.setToast("⑂ " + what)
	return m, m.updatePeerCmd(-1, m.activeHost.Name, req)
}
