package host

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/uploads"
	"github.com/dexianta/dxh/internal/workspace"
)

// Local is the session owner running in this process: the manager, plus the phone link and
// peers next to it. Windows don't use it directly; each gets its own Conn (Connect).
type Local struct {
	*manager.Manager
	*network

	connMu         sync.Mutex
	nextConn       int
	conns          map[*Conn]bool            // the open windows
	focused        *Conn                     // the window most recently focused, if it's still open
	holds          map[string]map[*Conn]bool // session -> windows holding its older turns
	peerWinMu      sync.Mutex
	peerWinClosed  bool
	peerWindowSrv  *backend.Server
	peerWinCancels map[string]map[uint64]context.CancelFunc
	peerWinNextID  uint64

	stopOnce     sync.Once
	stopping     chan struct{} // closed by StopNetwork
	resumeActive atomic.Bool   // a pickup of paused work is running
	resumeAgain  atomic.Bool   // more was marked for pickup while it ran
}

// The shared groups of backend.Backend; Conn adds the per-window one.
var (
	_ backend.Reads    = (*Local)(nil)
	_ backend.Commands = (*Local)(nil)
	_ backend.Services = (*Local)(nil)
	_ backend.Network  = (*Local)(nil)
)

// WrapOptions configures Wrap.
type WrapOptions struct {
	// OwnsLock: this process is the database's confirmed sole owner, so it may run the phone link
	// and the peer listener (a second owner would steal the relay tunnel and the listener port).
	OwnsLock bool
	// Update installs a new dxh when a peer or paired phone asks; nil refuses.
	Update UpdateFunc
	// RestartServer restarts the owning dxh server; nil refuses.
	RestartServer RestartServerFunc
	// WorkReason reports in-flight work outside the manager, if any.
	WorkReason func() string
}

// Wrap puts the phone link and peers next to mgr. The caller still owns mgr; StopNetwork stops
// only what Wrap added.
func Wrap(mgr *manager.Manager, opts WrapOptions) *Local {
	l := &Local{
		Manager:  mgr,
		stopping: make(chan struct{}),
	}
	l.network = newNetwork(mgr, opts.OwnsLock, opts.Update, opts.RestartServer, opts.WorkReason, l.ServePeerWindow)
	return l
}

// Autostart brings back the peer listener and the phone link as they were when this database's
// owner last stopped. It reports whether the phone link came back.
func (l *Local) Autostart() bool { return l.network.autostart() }

// networkOn says whether the phone link or the peer listener is on: either keeps a server up
// when idle, since a phone or a peer can only reach a running one.
func (l *Local) networkOn() string {
	l.network.mu.Lock()
	phone := l.network.agent != nil
	l.network.mu.Unlock()
	if phone {
		return "the phone link is on"
	}
	l.network.peerMu.Lock()
	listening := l.network.peerServer != nil
	l.network.peerMu.Unlock()
	if listening {
		return "the peer listener is on"
	}
	return ""
}

// StopNetwork stops the phone link (keeping the link, so phones reattach on the next start), the
// peer listener, any peer views and any pickup of paused work. The manager keeps running.
func (l *Local) StopNetwork() {
	l.stopOnce.Do(func() { close(l.stopping) })
	l.network.close()
	l.peerWinMu.Lock()
	l.peerWinClosed = true
	srv := l.peerWindowSrv
	l.peerWindowSrv = nil
	cancels := l.peerWinCancels
	l.peerWinCancels = nil
	l.peerWinMu.Unlock()
	for _, m := range cancels {
		for _, cancel := range m {
			cancel()
		}
	}
	if srv != nil {
		_ = srv.Close()
	}
}

// PeerDelete removes a saved direct peer and immediately terminates any open /api/peer/window
// connections belonging to that peer.
func (l *Local) PeerDelete(storageName string) (bool, error) {
	var peerID string
	if l.network != nil && l.network.st != nil {
		if rec, err := l.network.st.GetPeerByName(storageName); err == nil && rec != nil {
			peerID = rec.ID
		}
	}
	ok, err := l.network.PeerDelete(storageName)
	if ok && peerID != "" {
		l.revokePeerWindows(peerID)
	}
	return ok, err
}

// ResumePausedWork picks back up, in the background, the work marked for pickup: what the last
// restart of this owner paused, or what a window asked for with /reload. A session whose
// transcript still looks written by another process is retried every couple of seconds for
// about two minutes. report, if set, hears each round that resumed something or failed.
func (l *Local) ResumePausedWork(report func(resumed, waiting int, err error)) {
	if !l.Manager.OwnsJournal() || l.Manager.PendingAutoResume() == 0 || l.Manager.Draining() != "" {
		return // draining: the work stays marked, for the next start
	}
	l.resumeAgain.Store(true)
	if !l.resumeActive.CompareAndSwap(false, true) {
		return // the running pickup takes the new work on its next round
	}
	go func() {
		for {
			stopped := l.resumeRounds(report)
			l.resumeActive.Store(false)
			// A caller that marked more work as the rounds ended saw the pickup still active and
			// left it to this one: take it, unless another pickup already has.
			if stopped || !l.resumeAgain.Load() || !l.resumeActive.CompareAndSwap(false, true) {
				return
			}
		}
	}()
}

// resumeRounds resumes what is marked for pickup until nothing waits, retrying waiting sessions
// for about two minutes. It reports whether it stopped because the owner is stopping.
func (l *Local) resumeRounds(report func(resumed, waiting int, err error)) (stopped bool) {
	for range 60 {
		l.resumeAgain.Store(false)
		resumed, waiting, err := l.Manager.ResumeAfterReload()
		if report != nil && (resumed > 0 || err != nil) {
			report(resumed, waiting, err)
		}
		if l.Manager.Draining() != "" {
			return false // what's left stays marked, for the next start
		}
		if waiting == 0 && !l.resumeAgain.Load() {
			return false
		}
		select {
		case <-l.stopping:
			return true
		case <-time.After(2 * time.Second):
		}
	}
	return false
}

// SetRelayPeersForTest stands in for the relay reporting the other hosts online, for tests of a
// window's peer list without a relay. It has no effect while the phone link runs.
func (l *Local) SetRelayPeersForTest(peers []remote.RelayPeerInfo) {
	l.network.mu.Lock()
	l.network.relayPeers = peers
	l.network.mu.Unlock()
	l.network.notify(manager.UpdatePeers)
}

func (l *Local) QueuedDraft(selection backend.QueueSelection) (backend.QueuedDraft, error) {
	text, atts, err := l.Manager.QueuedDraft(selection.TaskID, selection.PromptID)
	return backend.QueuedDraft{Text: text, Attachments: atts}, err
}

func (l *Local) MoveQueuedPromptToSubagent(selection backend.QueueSelection) (backend.SideSession, error) {
	child, err := l.Manager.MoveQueuedPromptToSubagent(selection.TaskID, selection.PromptID)
	return backend.SideSession{ID: child.ID, Name: child.Name, Harness: child.ActiveHarness}, err
}

func (l *Local) RemoveQueuedPrompt(selection backend.QueueSelection) error {
	_, _, err := l.Manager.TakeQueuedPrompt(selection.TaskID, selection.PromptID)
	return err
}

func (l *Local) InstalledHarnesses() []core.Harness {
	return discover.InstalledHarnesses([]core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude})
}

func (l *Local) FetchModels(ctx context.Context, h core.Harness) discover.ProviderModels {
	return discover.FetchModels(ctx, h)
}

func (l *Local) ListFiles(_ context.Context, cwd string) []string {
	return workspace.ListFiles(core.ExpandHome(cwd))
}

func (l *Local) GitStatus(ctx context.Context, cwd string) workspace.GitStatusInfo {
	return workspace.ProbeGitStatus(ctx, core.ExpandHome(cwd))
}

func (l *Local) GitDiffSummary(ctx context.Context, cwd string) workspace.DiffSummary {
	return workspace.InspectGitDiffSummary(ctx, core.ExpandHome(cwd))
}

func (l *Local) GitFileDiff(ctx context.Context, repoRoot, relPath string, untracked bool) ([]string, string) {
	return workspace.InspectGitFileDiff(ctx, core.ExpandHome(repoRoot), relPath, untracked)
}

func (l *Local) ListSkills(_ context.Context, cwd string) []discover.Skill {
	return discover.DiscoverSkills(core.ExpandHome(cwd))
}

func (l *Local) PeekSession(ctx context.Context, session discover.Session) discover.PeekData {
	return discover.PeekSession(ctx, session)
}

func (l *Local) PreflightFork(ctx context.Context, cwd string) (manager.ForkPreflight, error) {
	return manager.PreflightFork(ctx, core.ExpandHome(cwd))
}

func (l *Local) UploadAttachments(_ context.Context, images []backend.UploadImage) ([]core.Attachment, error) {
	imgs := make([]uploads.Image, len(images))
	for i, im := range images {
		imgs[i] = uploads.Image{Name: im.Name, Data: im.Data}
	}
	return uploads.Save(imgs, peer.MaxStreamImages, peer.MaxStreamImageBytes)
}

// Deprecated: removed in Stage 2/3.
func (l *Local) PromoteToHQ(taskID string) error {
	if err := hq.Promote(l.Manager, taskID); err != nil {
		return err
	}
	l.Manager.Notify("", manager.UpdateHQTopics)
	return nil
}

// Deprecated: removed in Stage 2/3.
func (l *Local) CreateHQ(cwd, name string) (string, error) {
	return hq.Create(l.Manager, core.ExpandHome(strings.TrimSpace(cwd)), name, l.InstalledHarnesses)
}

// ClearHQFresh replaces a top-level thread while keeping its unfinished workers.
func (l *Local) ClearHQFresh(rootID string, previous map[string]time.Time) (string, error) {
	return hq.ClearFresh(l.Manager, rootID, nil, previous)
}
