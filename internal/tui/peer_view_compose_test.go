package tui

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/store"
)

// peerViewOnMini opens the live view of a Claude session on a paired host "mini" (run in
// process, with its own model list), from a window whose own active session is a local one.
func peerViewOnMini(t *testing.T) (m *Model, remoteMgr *manager.Manager, remoteTask, localTask core.Task) {
	f := startPeerViewOnMini(t, miniOpts{})
	return f.m, f.remoteMgr, f.remoteTask, f.localTask
}

type miniOpts struct {
	listFiles   func(cwd string) []string // the host's file lister (list_files)
	beforeEnter func(m *Model)            // runs in the local chat, before the view opens
}

type miniFixture struct {
	m                     *Model
	remoteMgr, localMgr   *manager.Manager
	remoteTask, localTask core.Task
	// What each side's agent received.
	remoteAgent, localAgent *promptCatcher
}

type caughtPrompt struct {
	text string
	atts []core.Attachment
}

// promptCatcher is an agent that records each prompt (with its images) and finishes the turn.
type promptCatcher struct {
	h         core.Harness
	events    chan core.Event
	mu        sync.Mutex
	got       []caughtPrompt
	decisions []core.InputDecision
	hold      bool // the first turn runs until it is cancelled
}

func newPromptCatcher(h core.Harness) *promptCatcher {
	return &promptCatcher{h: h, events: make(chan core.Event, 64)}
}

func (p *promptCatcher) Harness() core.Harness     { return p.h }
func (p *promptCatcher) Events() <-chan core.Event { return p.events }
func (p *promptCatcher) Start(context.Context, adapter.StartOptions) (string, error) {
	return "native-" + string(p.h), nil
}
func (p *promptCatcher) Resume(context.Context, string, adapter.StartOptions) error { return nil }
func (p *promptCatcher) Cancel(context.Context) error {
	p.mu.Lock()
	held := p.hold
	p.hold = false
	p.mu.Unlock()
	if held {
		go func() { p.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()} }()
	}
	return nil
}
func (p *promptCatcher) Respond(_ context.Context, dec core.InputDecision) error {
	p.mu.Lock()
	p.decisions = append(p.decisions, dec)
	p.mu.Unlock()
	return nil
}

func (p *promptCatcher) waitDecisions(t *testing.T, n int) []core.InputDecision {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		p.mu.Lock()
		got := append([]core.InputDecision(nil), p.decisions...)
		p.mu.Unlock()
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("agent got %d input decisions, want %d: %+v", len(got), n, got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func (p *promptCatcher) Close() error { return nil }
func (p *promptCatcher) Prompt(ctx context.Context, text string) error {
	return p.PromptMultimodal(ctx, text, nil)
}
func (p *promptCatcher) PromptMultimodal(_ context.Context, text string, atts []core.Attachment) error {
	p.mu.Lock()
	p.got = append(p.got, caughtPrompt{text: text, atts: append([]core.Attachment(nil), atts...)})
	held := p.hold
	p.mu.Unlock()
	if held {
		go func() { p.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning} }()
		return nil
	}
	go func() { p.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()} }()
	return nil
}

func (p *promptCatcher) prompts() []caughtPrompt {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]caughtPrompt(nil), p.got...)
}

// waitPrompts waits until the agent has received n prompts.
func (p *promptCatcher) waitPrompts(t *testing.T, n int) []caughtPrompt {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for len(p.prompts()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("agent got %d prompts, want %d: %+v", len(p.prompts()), n, p.prompts())
		}
		time.Sleep(10 * time.Millisecond)
	}
	return p.prompts()
}

func startPeerViewOnMini(t *testing.T, opts miniOpts) *miniFixture {
	t.Helper()
	f := &miniFixture{remoteAgent: newPromptCatcher(core.HarnessClaude), localAgent: newPromptCatcher(core.HarnessClaude)}
	remoteDir := t.TempDir()
	remoteSt, err := store.Open(filepath.Join(remoteDir, "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = remoteSt.Close() })
	f.remoteMgr, err = manager.New(remoteSt, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.remoteMgr.Close)
	f.remoteMgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return f.remoteAgent, nil })
	f.remoteTask, err = f.remoteMgr.CreateTaskWithOptions("mini-work", core.HarnessClaude, remoteDir, "claude-opus-5-6", "high")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := peer.StartServer(peer.ServerConfig{
		Store:        remoteSt,
		Manager:      f.remoteMgr,
		ListenAddr:   "127.0.0.1:0",
		ReposBaseDir: filepath.Join(remoteDir, "repos"),
		PeerName:     "mini",
		OnUpdate: func(_ context.Context, req peer.UpdatePeerRequest) (peer.UpdatePeerResponse, error) {
			return peer.UpdatePeerResponse{PeerName: "mini", PreviousVersion: core.Version, LatestVersion: core.Version, UpToDate: true}, nil
		},
		FetchModels: func(_ context.Context, h core.Harness) discover.ProviderModels {
			effs := []string{"low", "medium", "high", "xhigh", "max"}
			return discover.ProviderModels{Harness: h, Live: true, Models: []discover.ModelOption{
				{ID: "claude-opus-5-6", Label: "Opus 5.6", DefaultEffort: "high", Efforts: effs, IsDefault: true},
				{ID: "claude-fable-5-2", Label: "Fable 5.2", DefaultEffort: "high", Efforts: effs},
				{ID: "claude-sonnet-5-6", Label: "Sonnet 5.6", DefaultEffort: "medium", Efforts: effs},
			}}
		},
		ListFiles: opts.listFiles,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	rawURI, _, err := srv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := peer.ParseInviteURI(rawURI)
	inv.URL = "http://" + srv.Addr()
	pairResp, err := peer.NewClient().Pair(context.Background(), inv, peer.PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}

	localSt, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = localSt.Close() })
	if err := localSt.CreatePeer(store.PeerRecord{ID: "p_mini", Name: "mini", URL: inv.URL, OutboundToken: pairResp.IssuedToken}); err != nil {
		t.Fatal(err)
	}
	f.localMgr, err = manager.New(localSt, "")
	if err != nil {
		t.Fatal(err)
	}
	f.localMgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return f.localAgent, nil })
	f.localTask, err = f.localMgr.CreateTaskWithOptions("laptop-work", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(f.localMgr)
	t.Cleanup(m.Close)
	m.width, m.height = 120, 32
	m.mode = modeChat
	m.activeTaskID = f.localTask.ID
	if opts.beforeEnter != nil {
		opts.beforeEnter(m)
	}

	_, connCmd := m.handlePeerCommand("view mini")
	if connCmd == nil || m.mode != modePeerView {
		t.Fatalf("expected the live view to open, got mode=%v", m.mode)
	}
	m.Update(connCmd())
	pumpPeerUntil(t, m, "the session's first state", func() bool { return m.peerViewTask != nil })
	f.m = m
	return f
}

// nextPeerFrame applies the host's next frame, failing instead of hanging if none comes.
func nextPeerFrame(t *testing.T, m *Model) {
	t.Helper()
	wait := m.waitPeerStreamFrameCmd(m.peerStreamSeq, m.peerViewID)
	ch := make(chan tea.Msg, 1)
	go func() { ch <- wait() }()
	select {
	case msg := <-ch:
		m.Update(msg)
	case <-time.After(5 * time.Second):
		t.Fatal("no frame from the host")
	}
}

func pumpPeerUntil(t *testing.T, m *Model, what string, done func() bool) {
	t.Helper()
	for i := 0; i < 30 && !done(); i++ {
		nextPeerFrame(t, m)
	}
	if !done() {
		t.Fatalf("never got %s", what)
	}
}

// runPeerCmd runs the commands a key returned (sending actions to the host), skipping none.
func runPeerCmd(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	if batch, ok := cmd().(tea.BatchMsg); ok {
		for _, c := range batch {
			runPeerCmd(c)
		}
	}
}

func typePeer(m *Model, s string) tea.Cmd {
	var cmds []tea.Cmd
	for _, r := range s {
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

func pressPeer(m *Model, k tea.KeyType) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: k})
	return cmd
}

// assertPeerFrameFits: the remote view fills the window exactly, menus and pickers included.
func assertPeerFrameFits(t *testing.T, m *Model) {
	t.Helper()
	lines := strings.Split(m.View(), "\n")
	if len(lines) != m.height {
		t.Fatalf("frame has %d lines for a %d-line window", len(lines), m.height)
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w > m.width {
			t.Fatalf("line %d is %d wide in a %d-wide window: %q", i, w, m.width, stripANSI(l))
		}
	}
}

// TestPeerViewComposerLikeLocalChat: a session on another host gets the local chat's composer
// (cursor, slash menu, editing keys), and /model changes that host's session through its own
// model list, never the window's local session.
func TestPeerViewComposerLikeLocalChat(t *testing.T) {
	m, remoteMgr, remoteTask, localTask := peerViewOnMini(t)

	// The cursor shows in the composer exactly as in the local chat (blink in its "on" phase).
	m.focused, m.cursorBlinkTick = true, 0
	remote := strings.Join(m.renderComposer(*m.peerViewTask, 100), "\n")
	m.mode = modeChat
	local := strings.Join(m.renderComposer(*m.peerViewTask, 100), "\n")
	m.mode = modePeerView
	if !strings.Contains(stripANSI(remote), "_") || remote != local {
		t.Fatalf("remote composer should draw the local chat's cursor:\nremote %q\nlocal  %q", remote, local)
	}

	// Typing "/mo" opens the slash menu with the commands that work on the host.
	runPeerCmd(typePeer(m, "/mo"))
	view := stripANSI(m.View())
	if !strings.Contains(view, "/model") || !strings.Contains(view, "this session's model on its host") {
		t.Fatalf("expected the /model entry in the remote slash menu:\n%s", view)
	}
	if strings.Contains(view, "/theme") {
		t.Fatalf("local-only commands shouldn't be offered on a remote session:\n%s", view)
	}
	assertPeerFrameFits(t, m)

	// Word editing works like the local chat: Alt+← jumps a word, Alt+Backspace deletes one.
	m.Update(tea.KeyMsg{Type: tea.KeyLeft, Alt: true})
	if m.inputPos >= len(m.inputRunes) {
		t.Fatalf("alt+left didn't move the cursor (at %d of %q)", m.inputPos, string(m.inputRunes))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace, Alt: true})
	if len(m.inputRunes) != 0 {
		t.Fatalf("alt+backspace left %q", string(m.inputRunes))
	}

	// Enter on /model asks the host for its models and opens the picker with them.
	runPeerCmd(typePeer(m, "/model"))
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	pumpPeerUntil(t, m, "the host's model list", func() bool { return m.peerModelOpen })
	if m.mode != modePeerView {
		t.Fatalf("the picker must keep the live view (mode %v)", m.mode)
	}
	view = stripANSI(m.View())
	if !strings.Contains(view, "Model & Effort") || !strings.Contains(view, "on @mini") || !strings.Contains(view, "Opus 5.6") {
		t.Fatalf("expected the host's models in the picker:\n%s", view)
	}
	assertPeerFrameFits(t, m)
	if strings.Contains(stripANSI(strings.Join(m.renderComposer(*m.peerViewTask, 100), "")), "_") {
		t.Fatal("the composer cursor should give way to the open picker")
	}

	// Right → Fable 5.2, Enter applies it on the host.
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	if m.peerModelOpen {
		t.Fatal("Enter should close the picker")
	}
	pumpPeerUntil(t, m, "the host's new model", func() bool {
		return m.peerViewTask != nil && m.peerViewTask.Task.Model == "claude-fable-5-2"
	})
	if sn, _ := remoteMgr.Snapshot(remoteTask.ID); sn.Task.Model != "claude-fable-5-2" || sn.Task.Effort != "high" {
		t.Fatalf("host's session = %q · %q, want claude-fable-5-2 · high", sn.Task.Model, sn.Task.Effort)
	}
	if sn, _ := m.mgr.Snapshot(localTask.ID); sn.Task.Model != "claude-opus-5-5" {
		t.Fatalf("/model on the remote session changed the local one to %q", sn.Task.Model)
	}

	// "/model xhigh" keeps the model and changes the effort, through the effort suggestion.
	runPeerCmd(typePeer(m, "/model xh"))
	if view := stripANSI(m.View()); !strings.Contains(view, "effort, keeping Fable 5.2") {
		t.Fatalf("expected effort suggestions for the current model:\n%s", view)
	}
	assertPeerFrameFits(t, m)
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	pumpPeerUntil(t, m, "the new effort", func() bool { return m.peerViewTask.Task.Effort == "xhigh" })
	if sn, _ := remoteMgr.Snapshot(remoteTask.ID); sn.Task.Model != "claude-fable-5-2" || sn.Task.Effort != "xhigh" {
		t.Fatalf("host's session = %q · %q, want claude-fable-5-2 · xhigh", sn.Task.Model, sn.Task.Effort)
	}

	// A dxh command that only acts locally isn't sent to the remote agent as a message.
	runPeerCmd(typePeer(m, "/diff"))
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	if !strings.Contains(m.toast, "works on this computer's sessions") {
		t.Fatalf("expected a note for /diff, got toast %q", m.toast)
	}
	if sn, _ := remoteMgr.Snapshot(remoteTask.ID); len(sn.QueuedPrompts) > 0 || sn.Task.State == core.StateRunning {
		t.Fatal("/diff reached the remote agent")
	}

	// Window-level commands like /theme work identically in remote sessions and return to modePeerView.
	runPeerCmd(typePeer(m, "/theme"))
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	if m.mode != modeTheme {
		t.Fatalf("expected /theme to open theme picker from remote chat, mode=%v", m.mode)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modePeerView {
		t.Fatalf("expected Esc from /theme to return to remote chat, mode=%v", m.mode)
	}

	// /update updates dxh on the host (as /peer update does), not this computer.
	runPeerCmd(typePeer(m, "/update check"))
	_, upd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if upd == nil || !strings.Contains(m.toast, "Checking dxh on @mini") {
		t.Fatalf("expected /update to ask the host, got toast %q", m.toast)
	}
	m.Update(upd())
	if !strings.Contains(m.toast, "@mini is already up to date") {
		t.Fatalf("expected the host's answer, got toast %q", m.toast)
	}

	// Esc hides an open menu first; it doesn't leave the session.
	runPeerCmd(typePeer(m, "/"))
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modePeerView || !m.slashHidden {
		t.Fatalf("Esc should hide the menu and stay (mode %v hidden %v)", m.mode, m.slashHidden)
	}
}

// TestPeerViewModelOnAnOlderHost: a host whose dxh predates set_model gets a clear note, both
// up front (its version is known) and from its "unknown action" reply.
func TestPeerViewModelOnAnOlderHost(t *testing.T) {
	m, _, _, _ := peerViewOnMini(t)
	if !m.peerHasModels {
		t.Fatal("this build's host should say its stream answers /model")
	}
	// An older host's state frames carry its version but no features.
	m.Update(peerStreamFrameMsg{seq: m.peerStreamSeq, frame: peer.StreamEnvelope{
		Type: "state", DXHVersion: "0.4.5", SelectedTaskID: m.peerViewTaskID, Sessions: m.peerViewSessions, Task: m.peerViewTask,
	}})
	runPeerCmd(typePeer(m, "/model"))
	runPeerCmd(pressPeer(m, tea.KeyEnter))
	if m.peerModelOpen || !strings.Contains(m.toast, "runs dxh 0.4.5") || !strings.Contains(m.toast, "/peer update mini") {
		t.Fatalf("expected an update note for an older host, got open=%v toast %q", m.peerModelOpen, m.toast)
	}

	m.peerViewVersion = ""
	m.peerHasModels = true
	m.peerModelWanted = true
	m.Update(peerStreamFrameMsg{seq: m.peerStreamSeq, frame: peer.StreamEnvelope{Type: "action_result", Error: `unknown action "list_models"`}})
	if m.peerModelWanted || m.peerHasModels || !strings.Contains(m.toast, "runs an older dxh") {
		t.Fatalf("expected the unknown-action reply explained, got wanted=%v toast %q", m.peerModelWanted, m.toast)
	}
}
