package tui

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/store"
)

// --- Shared remote-host fixture running the REAL /api/peer/window backend.Backend ---

type recordedPrompt struct {
	text string
	atts []core.Attachment
}

type fakeHostAgent struct {
	mu      sync.Mutex
	seen    []recordedPrompt
	decs    []core.InputDecision
	hold    bool
	reply   string
	events  chan core.Event
	turnEnd chan struct{}
}

func newFakeHostAgent() *fakeHostAgent {
	return &fakeHostAgent{events: make(chan core.Event, 64)}
}

func (a *fakeHostAgent) Harness() core.Harness { return core.HarnessClaude }
func (a *fakeHostAgent) Start(context.Context, adapter.StartOptions) (string, error) {
	return "native-fake-id", nil
}
func (a *fakeHostAgent) Resume(context.Context, string, adapter.StartOptions) error { return nil }
func (a *fakeHostAgent) Prompt(ctx context.Context, text string) error {
	return a.PromptMultimodal(ctx, text, nil)
}
func (a *fakeHostAgent) PromptMultimodal(_ context.Context, text string, atts []core.Attachment) error {
	a.mu.Lock()
	hold := a.hold
	reply := a.reply
	var ch chan struct{}
	if hold {
		ch = make(chan struct{})
		a.turnEnd = ch
	}
	a.mu.Unlock()
	if !hold {
		if reply != "" {
			a.events <- core.Event{Type: core.EventTextDelta, Text: reply, Timestamp: time.Now()}
		}
		a.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()}
		a.mu.Lock()
		a.seen = append(a.seen, recordedPrompt{text: text, atts: append([]core.Attachment(nil), atts...)})
		a.mu.Unlock()
		return nil
	}
	a.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning, Timestamp: time.Now()}
	go func() {
		<-ch
		a.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()}
	}()
	a.mu.Lock()
	a.seen = append(a.seen, recordedPrompt{text: text, atts: append([]core.Attachment(nil), atts...)})
	a.mu.Unlock()
	return nil
}
func (a *fakeHostAgent) Cancel(context.Context) error {
	a.finishTurn()
	return nil
}
func (a *fakeHostAgent) Respond(_ context.Context, dec core.InputDecision) error {
	a.mu.Lock()
	a.decs = append(a.decs, dec)
	a.mu.Unlock()
	return nil
}
func (a *fakeHostAgent) Events() <-chan core.Event { return a.events }
func (a *fakeHostAgent) Close() error {
	a.finishTurn()
	return nil
}

func (a *fakeHostAgent) finishTurn() {
	a.mu.Lock()
	ch := a.turnEnd
	a.turnEnd = nil
	a.mu.Unlock()
	if ch != nil {
		close(ch)
	}
}

func (a *fakeHostAgent) prompts() []recordedPrompt {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]recordedPrompt(nil), a.seen...)
}

func (a *fakeHostAgent) decisions() []core.InputDecision {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]core.InputDecision(nil), a.decs...)
}

func (a *fakeHostAgent) waitPrompts(t *testing.T, n int) []recordedPrompt {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if got := a.prompts(); len(got) >= n {
			return got
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d prompt(s), got %d", n, len(a.prompts()))
	return nil
}

type unifiedHostFixture struct {
	m           *Model
	localMgr    *manager.Manager
	localTask   core.Task
	localAgent  *fakeHostAgent
	remoteMgr   *manager.Manager
	remoteHost  *host.Local
	remoteDir   string
	remoteTask  core.Task
	remoteAgent *fakeHostAgent
	remoteSrv   *peer.Server
}

type unifiedHostOpts struct {
	remoteDir   string
	withoutWin  bool // simulate an older peer host without /api/peer/window
	beforeEnter func(*Model)
}

func startUnifiedOnMini(t *testing.T, opts unifiedHostOpts) *unifiedHostFixture {
	t.Helper()
	remoteDir := opts.remoteDir
	if remoteDir == "" {
		remoteDir = t.TempDir()
	}
	remoteSt, err := store.Open(filepath.Join(t.TempDir(), "mini.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = remoteSt.Close() })
	remoteAgent := newFakeHostAgent()
	remoteMgr, err := manager.New(remoteSt, "")
	if err != nil {
		t.Fatal(err)
	}
	remoteMgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return remoteAgent, nil })
	t.Cleanup(func() { remoteMgr.Close() })
	remoteTask, err := remoteMgr.CreateTask("mini-task", core.HarnessClaude, remoteDir)
	if err != nil {
		t.Fatal(err)
	}

	remoteHost := host.Wrap(remoteMgr, host.WrapOptions{})
	t.Cleanup(remoteHost.Close)
	srvCfg := peer.ServerConfig{
		Store:        remoteSt,
		Manager:      remoteMgr,
		ListenAddr:   "127.0.0.1:0",
		ReposBaseDir: filepath.Join(t.TempDir(), "repos"),
		PeerName:     "mini",
	}
	if !opts.withoutWin {
		srvCfg.OnWindow = remoteHost.ServePeerWindow
	}
	remoteSrv, err := peer.StartServer(srvCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = remoteSrv.Close() })

	rawURI, _, err := remoteSrv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := peer.ParseInviteURI(rawURI)
	inv.URL = "http://" + remoteSrv.Addr()
	pairResp, err := peer.NewClient().Pair(context.Background(), inv, peer.PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}

	localSt, err := store.Open(filepath.Join(t.TempDir(), "laptop.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = localSt.Close() })
	if err := localSt.CreatePeer(store.PeerRecord{
		ID:            "p_mini",
		Name:          "mini",
		URL:           inv.URL,
		OutboundToken: pairResp.IssuedToken,
	}); err != nil {
		t.Fatal(err)
	}
	localAgent := newFakeHostAgent()
	localMgr, err := manager.New(localSt, "")
	if err != nil {
		t.Fatal(err)
	}
	localMgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return localAgent, nil })
	t.Cleanup(func() { localMgr.Close() })
	localTask, err := localMgr.CreateTask("laptop-task", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	m := newTestModel(localMgr)
	t.Cleanup(m.Close)
	m.width = 140
	m.height = 40
	m.mode = modeChat
	m.activeTaskID = localTask.ID
	if opts.beforeEnter != nil {
		opts.beforeEnter(m)
	}

	_, connCmd := m.handlePeerCommand("view mini")
	if connCmd == nil {
		t.Fatal("expected connect command from /peer view mini")
	}
	runHostConnectCmd(t, m, connCmd)

	return &unifiedHostFixture{
		m:           m,
		localMgr:    localMgr,
		localTask:   localTask,
		localAgent:  localAgent,
		remoteMgr:   remoteMgr,
		remoteHost:  remoteHost,
		remoteDir:   remoteDir,
		remoteTask:  remoteTask,
		remoteAgent: remoteAgent,
		remoteSrv:   remoteSrv,
	}
}

// runHostConnectCmd executes a tea.Cmd (including tea.BatchMsg) and feeds any remoteHostConnectedMsg
// straight back into m.Update without blocking on long-lived update listeners.
func runHostConnectCmd(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	switch v := msg.(type) {
	case tea.BatchMsg:
		for _, sub := range v {
			if sub == nil {
				continue
			}
			m2 := sub()
			if conn, ok := m2.(remoteHostConnectedMsg); ok {
				m.Update(conn)
			}
		}
	case remoteHostConnectedMsg:
		m.Update(v)
	}
}

func typeUnifiedKeys(m *Model, s string) tea.Cmd {
	var last tea.Cmd
	for _, r := range s {
		_, last = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return last
}

func pressUnifiedKey(m *Model, k tea.KeyType) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: k})
	return cmd
}

func waitUntil(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func writeTestPNG(t *testing.T, path string, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	copy(b, "\x89PNG\r\n\x1a\n")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return b
}

// TestUnifiedRemoteHost_SwitchDiffNewModelPark verifies the marquee features that were
// previously impossible or split on remote hosts: /fork, /diff, /new, /model, /park,
// /note, /rename, /compact, /kill, and window-local /theme + /pixel.
func TestUnifiedRemoteHost_SwitchDiffNewModelPark(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	// Create a real git repo on the "remote" host with a modified tracked file so /diff works live!
	repo := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t.dev",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t.dev",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-q")
	if err := os.WriteFile(filepath.Join(repo, "hello.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "hello.go")
	runGit("commit", "-q", "-m", "init")
	if err := os.WriteFile(filepath.Join(repo, "hello.go"), []byte("package main\nfunc main() { println(\"remote diff\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Put fake claude + codex binaries in PATH so InstalledHarnesses reports both on the remote host.
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	f := startUnifiedOnMini(t, unifiedHostOpts{remoteDir: repo})
	m := f.m
	if !m.onRemoteHost() || m.mode != modeChat || m.activeTaskID != f.remoteTask.ID {
		t.Fatalf("expected attached to mini chat: onRemote=%v mode=%v active=%q", m.onRemoteHost(), m.mode, m.activeTaskID)
	}

	// 1. /fork codex --shared opens a new codex session on the remote host and leaves this one alone.
	typeUnifiedKeys(m, "/fork codex --shared")
	m.slashHidden = true
	contCmd := pressUnifiedKey(m, tea.KeyEnter)
	if contCmd == nil {
		t.Fatalf("/fork codex started nothing, toast %q", m.toast)
	}
	m.Update(contCmd())
	if cont, ok := f.remoteMgr.SnapshotMeta(m.activeTaskID); !ok || m.activeTaskID == f.remoteTask.ID || cont.Task.ActiveHarness != core.HarnessCodex {
		t.Fatalf("expected a new codex session on the remote host, got %+v (toast %q)", cont.Task, m.toast)
	}
	if sn, _ := f.remoteMgr.SnapshotMeta(f.remoteTask.ID); sn.Task.ActiveHarness != core.HarnessClaude {
		t.Fatalf("the original remote session is on %s", sn.Task.ActiveHarness)
	}
	m.setActiveTask(f.remoteTask.ID)

	// 2. /diff runs on the remote host's repo and shows hello.go + diff lines!
	typeUnifiedKeys(m, "/diff")
	m.slashHidden = true
	diffCmd := pressUnifiedKey(m, tea.KeyEnter)
	if m.mode != modeDiff || diffCmd == nil {
		t.Fatalf("expected modeDiff with load cmd, mode=%v cmd=%v", m.mode, diffCmd != nil)
	}
	m.Update(diffCmd())
	if len(m.diffFiles) == 0 || m.diffFiles[0].Path != "hello.go" {
		t.Fatalf("expected remote diff to list hello.go, got %+v err=%q", m.diffFiles, m.diffErr)
	}
	_, previewCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if previewCmd != nil {
		m.Update(previewCmd())
	}
	if !strings.Contains(strings.Join(m.diffPreviewLines, "\n"), "remote diff") {
		t.Fatalf("expected remote diff preview content, got %v", m.diffPreviewLines)
	}
	pressUnifiedKey(m, tea.KeyEsc)
	pressUnifiedKey(m, tea.KeyEsc)
	if m.mode != modeChat {
		t.Fatalf("Esc from /diff should return to modeChat, got %v", m.mode)
	}

	// 3. /model opens the unified model picker and updates the remote task (never the local task).
	typeUnifiedKeys(m, "/model")
	m.slashHidden = true
	pressUnifiedKey(m, tea.KeyEnter)
	if m.mode != modeSelectModel {
		t.Fatalf("expected modeSelectModel, got %v", m.mode)
	}
	if !strings.Contains(stripANSI(m.View()), "on @mini") {
		t.Fatalf("expected model picker to indicate on @mini:\n%s", stripANSI(m.View()))
	}
	pressUnifiedKey(m, tea.KeyRight)
	pressUnifiedKey(m, tea.KeyEnter)
	if m.mode != modeChat {
		t.Fatalf("Enter in model picker should return to modeChat, got %v", m.mode)
	}

	// 4. /rename + /note + Ctrl+S + full /park drawer (Alt+P) operate on the remote host!
	typeUnifiedKeys(m, "/rename unified-remote")
	m.slashHidden = true
	pressUnifiedKey(m, tea.KeyEnter)
	waitUntil(t, "remote rename", func() bool {
		sn, ok := f.remoteMgr.SnapshotMeta(f.remoteTask.ID)
		return ok && sn.Task.Name == "unified-remote"
	})

	typeUnifiedKeys(m, "Remote folder note")
	pressUnifiedKey(m, tea.KeyCtrlS)
	waitUntil(t, "remote note saved", func() bool {
		return len(f.remoteMgr.ListParked()) == 1 && len(f.localMgr.ListParked()) == 0
	})
	pressUnifiedKey(m, tea.KeyRight)
	if view := stripANSI(m.View()); !strings.Contains(view, "Remote folder note") {
		t.Fatalf("expected remote note in floating Notes box:\n%s", view)
	}
	// Delete via x -> y on the floating box!
	typeUnifiedKeys(m, "x")
	typeUnifiedKeys(m, "y")
	waitUntil(t, "remote note deleted", func() bool {
		return len(f.remoteMgr.ListParked()) == 0
	})

	// 5. /new creates a new session ON THE REMOTE HOST (not on local)!
	beforeLocal := len(f.localMgr.SortedSnapshots())
	typeUnifiedKeys(m, "/new claude remote-second")
	m.slashHidden = true
	pressUnifiedKey(m, tea.KeyEnter)
	if len(f.remoteMgr.SortedSnapshots()) != 3 || len(f.localMgr.SortedSnapshots()) != beforeLocal {
		t.Fatalf("expected /new to create session on remote host only: remote=%d local=%d toast=%q mode=%v sidebar=%v input=%q", len(f.remoteMgr.SortedSnapshots()), len(f.localMgr.SortedSnapshots()), m.toast, m.mode, m.hqSideFocused, string(m.inputRunes))
	}

	// 6. Window-local settings (/theme and /pixel) persist on localMgr, NEVER remoteMgr!
	m.pixelArtOff = true
	typeUnifiedKeys(m, "/pixel pond")
	m.slashHidden = true
	pressUnifiedKey(m, tea.KeyEnter)
	if m.pixelArtOff || m.pixelScene != "pond" || f.localMgr.Setting(pixelSceneSettingKey) != "pond" || f.remoteMgr.Setting(pixelSceneSettingKey) != "" {
		t.Fatalf("/pixel must save locally only: local=%q remote=%q", f.localMgr.Setting(pixelSceneSettingKey), f.remoteMgr.Setting(pixelSceneSettingKey))
	}
	typeUnifiedKeys(m, "/theme")
	m.slashHidden = true
	pressUnifiedKey(m, tea.KeyEnter)
	pressUnifiedKey(m, tea.KeyDown)
	pressUnifiedKey(m, tea.KeyEnter)
	if f.localMgr.Theme() == "" || f.remoteMgr.Theme() != "" {
		t.Fatalf("/theme must save locally only: local=%q remote=%q", f.localMgr.Theme(), f.remoteMgr.Theme())
	}

	// 7. Local-only escape hatches (!<cmd>, Ctrl+O, /native, /reload) give a clear toast and never leak prompts!
	for _, check := range []struct {
		name string
		run  func()
		want string
	}{
		{"!ls", func() { typeUnifiedKeys(m, "!ls"); pressUnifiedKey(m, tea.KeyEnter) }, "runs on this computer"},
		{"Ctrl+O", func() { pressUnifiedKey(m, tea.KeyCtrlO) }, "works on this computer"},
		{"/native", func() { typeUnifiedKeys(m, "/native"); m.slashHidden = true; pressUnifiedKey(m, tea.KeyEnter) }, "works on this computer"},
		{"/reload", func() { typeUnifiedKeys(m, "/reload"); m.slashHidden = true; pressUnifiedKey(m, tea.KeyEnter) }, "/local"},
	} {
		m.toast = ""
		m.inputRunes, m.inputPos = nil, 0
		check.run()
		if !strings.Contains(m.toast, check.want) {
			t.Errorf("%s on remote host: toast = %q, want substring %q", check.name, m.toast, check.want)
		}
	}
	if n := len(f.remoteAgent.prompts()); n != 0 {
		t.Fatalf("commands leaked %d prompt(s) to remote agent", n)
	}
}

// TestUnifiedHost_QuestionsPermissionsQueueImages exercises questions (multi-step + multi-select),
// permissions (y, double-a, n), queue keys (Enter, Ctrl+X, Backspace, Alt+S, Ctrl+G), and image
// upload via UploadAttachments in BOTH local and remote chat through the exact same code path.
func TestUnifiedHost_QuestionsPermissionsQueueImages(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	for _, tc := range []struct {
		name   string
		remote bool
	}{
		{"local", false},
		{"remote", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startUnifiedOnMini(t, unifiedHostOpts{})
			m := f.m
			targetMgr := f.remoteMgr
			targetTaskID := f.remoteTask.ID
			targetAgent := f.remoteAgent
			if !tc.remote {
				m.detachRemoteHost("", false)
				targetMgr = f.localMgr
				targetTaskID = f.localTask.ID
				targetAgent = f.localAgent
			}

			// Hold turns so we can test pending inputs + queue keys while a turn is running.
			targetAgent.mu.Lock()
			targetAgent.hold = true
			targetAgent.mu.Unlock()
			if err := targetMgr.SendPrompt(targetTaskID, "kick off turn"); err != nil {
				t.Fatal(err)
			}
			targetAgent.waitPrompts(t, 1)

			// --- A. Multi-step + multi-select Question parity ---
			qReq := &core.InputRequest{
				ID:    "q-1",
				Kind:  core.InputKindQuestion,
				Title: "Setup",
				Questions: []core.InputQuestion{
					{
						ID:       "env",
						Question: "Environment?",
						Options:  []core.InputOption{{ID: "dev", Label: "Dev"}, {ID: "prod", Label: "Prod"}},
					},
					{
						ID:          "feats",
						Question:    "Features?",
						MultiSelect: true,
						Options:     []core.InputOption{{ID: "a", Label: "Alpha"}, {ID: "b", Label: "Beta"}},
					},
				},
			}
			targetAgent.events <- core.Event{Type: core.EventInputRequest, InputReq: qReq, Timestamp: time.Now()}
			waitUntil(t, "pending question visible", func() bool {
				sn, ok := m.mgr.SnapshotMeta(m.activeTaskID)
				return ok && sn.PendingInput != nil && sn.PendingInput.ID == "q-1"
			})
			// Pressing '2' moves cursor without submitting!
			typeUnifiedKeys(m, "2")
			if len(targetAgent.decisions()) != 0 || m.qOptionIdx != 1 {
				t.Fatalf("digit 2 should select without submitting: decs=%d idx=%d", len(targetAgent.decisions()), m.qOptionIdx)
			}
			pressUnifiedKey(m, tea.KeyEnter) // advance to step 2
			if m.qStepIdx != 1 || len(targetAgent.decisions()) != 0 {
				t.Fatalf("expected step 2 after first Enter: step=%d decs=%d", m.qStepIdx, len(targetAgent.decisions()))
			}
			typeUnifiedKeys(m, "1")
			typeUnifiedKeys(m, "2")
			pressUnifiedKey(m, tea.KeyEnter)
			waitUntil(t, "question decision delivered", func() bool { return len(targetAgent.decisions()) == 1 })
			dec := targetAgent.decisions()[0]
			if dec.Answers["env"] != "Prod" || dec.Answers["feats"] != "Alpha, Beta" {
				t.Fatalf("unexpected multi-step answers: %+v", dec.Answers)
			}

			// --- B. Permission parity (Ctrl+Y -> ask mode, then double-'a' confirmation) ---
			pressUnifiedKey(m, tea.KeyCtrlY)
			waitUntil(t, "permission mode switched to ask", func() bool {
				sn, ok := targetMgr.SnapshotMeta(targetTaskID)
				return ok && sn.Task.PermissionMode == core.PermAsk
			})
			pReq := &core.InputRequest{ID: "p-1", Kind: core.InputKindPermission, Title: "Run bash"}
			targetAgent.events <- core.Event{Type: core.EventInputRequest, InputReq: pReq, Timestamp: time.Now()}
			waitUntil(t, "pending perm visible", func() bool {
				sn, ok := m.mgr.SnapshotMeta(m.activeTaskID)
				return ok && sn.PendingInput != nil && sn.PendingInput.ID == "p-1"
			})
			typeUnifiedKeys(m, "a") // first 'a' arms, does not submit
			if len(targetAgent.decisions()) != 1 {
				t.Fatalf("first 'a' must not grant allow_always immediately")
			}
			typeUnifiedKeys(m, "a") // second 'a' submits
			waitUntil(t, "allow_always decision delivered", func() bool { return len(targetAgent.decisions()) == 2 })
			if got := targetAgent.decisions()[1].Action; got != "allow_always" {
				t.Fatalf("expected allow_always, got %q", got)
			}

			// --- C. Queue keys parity (Backspace edit, Ctrl+X cancel, Enter send now) ---
			for _, q := range []string{"first queued", "second queued", "third queued"} {
				if err := targetMgr.SendPrompt(targetTaskID, q); err != nil {
					t.Fatal(err)
				}
			}
			waitUntil(t, "3 queued prompts visible", func() bool {
				sn, ok := m.mgr.SnapshotMeta(m.activeTaskID)
				return ok && len(sn.QueuedPrompts) == 3
			})
			// Ctrl+X cancels last ("third queued")
			pressUnifiedKey(m, tea.KeyCtrlX)
			waitUntil(t, "2 queued after Ctrl+X", func() bool {
				sn, ok := m.mgr.SnapshotMeta(m.activeTaskID)
				return ok && slices.Equal(sn.QueuedPrompts, []string{"first queued", "second queued"})
			})
			// Backspace pulls "second queued" into composer to edit
			pressUnifiedKey(m, tea.KeyBackspace)
			if got := string(m.inputRunes); got != "second queued" {
				t.Fatalf("Backspace should pull queued prompt into composer, got %q", got)
			}
			m.inputRunes, m.inputPos = nil, 0
			// Enter on empty composer pushes "first queued" immediately!
			pressUnifiedKey(m, tea.KeyEnter)
			targetAgent.waitPrompts(t, 2)
			if got := targetAgent.prompts()[1].text; got != "first queued" {
				t.Fatalf("Enter should send next queued prompt, got %q", got)
			}

			// Release held turn for clean image upload test.
			targetAgent.mu.Lock()
			targetAgent.hold = false
			targetAgent.mu.Unlock()
			targetAgent.finishTurn()
			waitUntil(t, "task idle", func() bool {
				sn, ok := m.mgr.SnapshotMeta(m.activeTaskID)
				return ok && sn.Task.State == core.StateIdle
			})

			// --- D. Image attachment upload parity ---
			shot := filepath.Join(t.TempDir(), "diagram.png")
			wantBytes := writeTestPNG(t, shot, 4096)
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(shot), Paste: true})
			if len(m.attachments) != 1 {
				t.Fatalf("expected 1 pasted image attachment, got %d", len(m.attachments))
			}
			typeUnifiedKeys(m, "inspect this")
			sendCmd := pressUnifiedKey(m, tea.KeyEnter)
			if sendCmd != nil {
				m.Update(sendCmd())
			}
			got := targetAgent.waitPrompts(t, 3)[2]
			if got.text != "inspect this" || len(got.atts) != 1 {
				t.Fatalf("expected image prompt delivered, got %+v", got)
			}
			if b, err := os.ReadFile(got.atts[0].Path); err != nil || !bytes.Equal(b, wantBytes) {
				t.Fatalf("uploaded image bytes mismatch: err=%v", err)
			}
		})
	}
}

// TestUnifiedHost_OlderPeerGracefulMessage ensures attaching to an older host without
// /api/peer/window returns a helpful update toast and restores the local composer draft.
func TestUnifiedHost_OlderPeerGracefulMessage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startUnifiedOnMini(t, unifiedHostOpts{
		withoutWin: true,
		beforeEnter: func(m *Model) {
			m.inputRunes = []rune("keep my draft")
			m.inputPos = len(m.inputRunes)
		},
	})
	m := f.m
	if m.onRemoteHost() {
		t.Fatal("should remain local when remote host lacks /api/peer/window")
	}
	if string(m.inputRunes) != "keep my draft" {
		t.Fatalf("local draft lost on failed attach: %q", string(m.inputRunes))
	}
	if !strings.Contains(m.toast, "does not support remote host attach") && !strings.Contains(m.toast, "update") {
		t.Fatalf("expected friendly update toast, got %q", m.toast)
	}
}

// TestPeerViewHeaderKeepsViewerVersion verifies the unified remote header always displays
// the viewer's version + @host (+ distinct host version when room permits).
func TestPeerViewHeaderKeepsViewerVersion(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startUnifiedOnMini(t, unifiedHostOpts{})
	m := f.m
	m.activeHostVersion = "0.3.4"
	m.pendingReloadVer = "99.0.0"
	for _, width := range []int{44, 90, 140} {
		m.width = width
		header, _, _ := strings.Cut(stripANSI(m.View()), "\n")
		if !strings.Contains(header, stripANSI(renderBrandTitle())) || !strings.Contains(header, "@mini") ||
			strings.Contains(header, "LIVE") || strings.Contains(header, "sessions)") {
			t.Fatalf("width %d lost the standard version or host: %q", width, header)
		}
		if width > 80 && !strings.Contains(header, "@mini v0.3.4") {
			t.Fatalf("missing distinct host version: %q", header)
		}
	}
}

// TestPeerViewFolderTabLabels verifies single-host vs All-hosts folder tab labeling.
func TestPeerViewFolderTabLabels(t *testing.T) {
	m := newSearchTestModel(t)
	ref := backend.PeerRef{ID: "host-id", Name: "dexians-mac-mini"}
	m.catalogHostFilter = ref.ID
	m.width, m.height = 74, 26
	m.catalogFolderFocus = true
	entries := []catalogEntry{
		{Host: ref, RemoteTaskID: "1", Title: "Session", Cwd: "/code/dxh", UpdatedAt: time.Now()},
		{Host: ref, RemoteTaskID: "2", Title: "Work", Cwd: "/code/microset", UpdatedAt: time.Now()},
		{Host: ref, RemoteTaskID: "3", Title: "Queue", Cwd: "/code/worker", UpdatedAt: time.Now()},
		{TaskID: "local", Title: "Laptop", Cwd: "/code/dxh", UpdatedAt: time.Now()},
	}
	m.catalogFolder = peerCatalogFolder(entries[0])
	tabs, _, rows := m.buildCatalogFrom(entries)
	if len(rows) != 1 || rows[0].RemoteTaskID != "1" {
		t.Fatalf("folder selection lost its host scope: %+v", rows)
	}
	bar := stripANSI(m.renderFolderBar(tabs, m.width, ""))
	if strings.Contains(bar, "mini") || strings.Contains(bar, " · ") || !strings.Contains(bar, "dxh") || !strings.Contains(bar, "microset") || !strings.Contains(bar, "worker") {
		t.Fatalf("unexpected single-host folder bar: %q", bar)
	}
	m.catalogHostFilter = ""
	tabs, _, _ = m.buildCatalogFrom(entries)
	labels := map[string]string{}
	for _, tab := range tabs {
		labels[tab.Cwd] = tab.Label
	}
	if labels[m.catalogFolder] != "dxh · "+ref.Name || labels["/code/dxh"] != "dxh" || labels[peerCatalogFolder(entries[1])] != "microset" {
		t.Fatalf("All hosts should qualify only ambiguous folders: %+v", labels)
	}
}

// TestPeerForkWorktreeJoinsItsProjectFolder verifies a fork worktree on another host
// rolls up under its project folder tab and heading (both via remote summaries and live snapshots).
func TestPeerForkWorktreeJoinsItsProjectFolder(t *testing.T) {
	m := newSearchTestModel(t)
	ref := backend.PeerRef{ID: "host-id", Name: "mac-mini-1"}
	wt := "/Users/mini/.dxh/worktrees/microset-70f19e96/ui"
	m.catalogHosts = map[string]catalogHost{ref.ID: {ref: ref, online: true, tasks: []backend.PeerCatalogSession{
		{TaskID: "1", Name: "fork: UI", Harness: core.HarnessClaude, Cwd: wt, Project: "/Users/mini/code/microset", UpdatedAt: time.Now()},
		{TaskID: "2", Name: "Deploy check", Harness: core.HarnessClaude, Cwd: "/Users/mini/code/microset", UpdatedAt: time.Now()},
		{TaskID: "3", Name: "Server review", Harness: core.HarnessClaude, Cwd: "/Users/mini/code/dxh", UpdatedAt: time.Now()},
	}}}
	entries := m.remoteCatalogEntries()
	m.catalogHostFilter = ref.ID
	m.catalogHostChosen = true
	m.catalogGroupIdx = slices.Index(catalogGroupOrder, "folder")
	tabs, groups, _ := m.buildCatalogFrom(entries)
	var labels []string
	for _, tab := range tabs {
		labels = append(labels, tab.Label)
	}
	slices.Sort(labels)
	if !slices.Equal(labels, []string{"All", "dxh", "microset"}) {
		t.Fatalf("the fork's worktree should share the microset tab, got %q", labels)
	}
	found := false
	for _, g := range groups {
		if g.Label == wt {
			t.Fatalf("the worktree got a heading of its own: %+v", g)
		}
		found = found || (g.Label == "/Users/mini/code/microset" && len(g.Entries) == 2)
	}
	if !found {
		t.Fatalf("expected both microset sessions under one heading: %+v", groups)
	}
	fork := entries[slices.IndexFunc(entries, func(e catalogEntry) bool { return e.RemoteTaskID == "1" })]
	if fork.Cwd != wt {
		t.Fatalf("the session should keep its real folder, got %q", fork.Cwd)
	}
	if row := stripANSI(strings.Join(m.renderCatalogRowLines(fork, false, "", "folder", 110), "\n")); !strings.Contains(row, "⑂ ui") {
		t.Fatalf("the fork's row should name its worktree: %q", row)
	}
	m.catalogFolder = peerCatalogFolder(fork)
	if _, _, rows := m.buildCatalogFrom(entries); len(rows) != 2 {
		t.Fatalf("the microset tab should list the fork and the ordinary session, got %+v", rows)
	}
}

// TestUnifiedHost_TransactionalSwitchCancelAndStaleAsync verifies:
// - Failed switch A -> B keeps A alive and preserves its draft.
// - Enter is blocked while connecting; Esc cancels the dial and closes any late connection.
// - Stale async messages from an earlier hostSeq are dropped.
// - Failed image upload restores into the originating task after switching sessions.
// - Remote /fork @peer and /fork pull are rejected cleanly.
// - Update waiter terminates deterministically on detach (no goroutine leak) and on revoke.
// - Local unfocused alerts still fire while viewing a remote host.
func TestUnifiedHost_TransactionalSwitchCancelAndStaleAsync(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startUnifiedOnMini(t, unifiedHostOpts{})
	m := f.m

	// 1. Transactional A -> B failure leaves A alive with its composer intact.
	m.inputRunes = []rune("draft on mini")
	m.inputPos = len(m.inputRunes)
	badRef := backend.PeerRef{ID: "p_offline", Name: "offline-box", URL: "http://127.0.0.1:1"}
	dialBad := m.attachRemoteHost(badRef, "", "", false, false)
	if m.hostConnecting != "offline-box" {
		t.Fatalf("expected hostConnecting=offline-box, got %q", m.hostConnecting)
	}

	// While connecting, Enter must NOT send to @mini's agent!
	pressUnifiedKey(m, tea.KeyEnter)
	if !strings.Contains(m.toast, "Still connecting") || len(f.remoteAgent.prompts()) != 0 {
		t.Fatalf("Enter while connecting must be blocked: toast=%q prompts=%d", m.toast, len(f.remoteAgent.prompts()))
	}

	// Complete the failing dial: @mini must remain attached and working!
	runHostConnectCmd(t, m, dialBad)
	if !m.onRemoteHost() || m.activeHost.Name != "mini" || m.hostConnecting != "" {
		t.Fatalf("failed switch to B must keep A alive: remote=%v host=%q connecting=%q", m.onRemoteHost(), m.activeHost.Name, m.hostConnecting)
	}
	if string(m.inputRunes) != "draft on mini" {
		t.Fatalf("failed switch must preserve A's draft, got %q", string(m.inputRunes))
	}
	if _, ok := m.mgr.SnapshotMeta(f.remoteTask.ID); !ok {
		t.Fatalf("host A backend must still be live after failed switch to B")
	}

	// 2. Esc cancels an in-flight dial, and any late connection for the cancelled dial is closed!
	m.inputRunes, m.inputPos = nil, 0
	_ = m.attachRemoteHost(badRef, "", "", false, false)
	cancelledSeq := m.hostDialSeq
	pressUnifiedKey(m, tea.KeyEsc)
	if m.hostConnecting != "" {
		t.Fatalf("Esc must cancel pending dial, hostConnecting=%q", m.hostConnecting)
	}
	lateClosed := false
	m.Update(remoteHostConnectedMsg{
		dialSeq: cancelledSeq,
		target:  badRef,
		closeFn: func() { lateClosed = true },
	})
	if !lateClosed || m.activeHost.Name != "mini" {
		t.Fatalf("late connection for cancelled dial must be closed immediately (closed=%v host=%q)", lateClosed, m.activeHost.Name)
	}

	// 3. Stale async messages from an older hostSeq are dropped without mutating state.
	staleSeq := m.hostSwitchSeq - 1
	m.Update(gitStatusMsg{hostSeq: staleSeq, Cwd: "/stale", Branch: "stale-branch"})
	if _, leaked := m.gitCache["/stale"]; leaked {
		t.Fatal("stale gitStatusMsg leaked into gitCache")
	}
	m.Update(repoFilesMsg{hostSeq: staleSeq, Cwd: "/stale", Files: []string{"leak.go"}})
	if _, leaked := m.fileCache["/stale"]; leaked {
		t.Fatal("stale repoFilesMsg leaked into fileCache")
	}
	m.Update(importDoneMsg{hostSeq: staleSeq, task: core.Task{ID: "stale-task", Name: "stale"}})
	if m.activeTaskID == "stale-task" {
		t.Fatal("stale importDoneMsg hijacked activeTaskID")
	}
	m.Update(forkDoneMsg{hostSeq: staleSeq, res: manager.ForkResult{Task: core.Task{ID: "stale-fork"}}})
	if m.activeTaskID == "stale-fork" {
		t.Fatal("stale forkDoneMsg hijacked activeTaskID")
	}

	// 4. Failed remote upload restores into the originating task after switching tasks,
	// and when staying on the same task with a newer draft, merges both without losing either.
	secondTask, err := f.remoteMgr.CreateTask("mini-second", core.HarnessClaude, f.remoteDir)
	if err != nil {
		t.Fatal(err)
	}
	origTaskID := m.activeTaskID
	m.setActiveTask(secondTask.ID)
	m.inputRunes = []rune("typing in second")
	m.inputPos = len(m.inputRunes)
	m.Update(remoteUploadSendDoneMsg{
		seq:    m.hostSwitchSeq,
		host:   m.activeHost,
		taskID: origTaskID,
		text:   "failed image prompt",
		atts:   []core.Attachment{{Path: "/tmp/a.png", Name: "a.png"}},
		err:    os.ErrPermission,
	})
	if string(m.inputRunes) != "typing in second" {
		t.Fatalf("failed upload for task A overwrote task B composer: %q", string(m.inputRunes))
	}
	if buf := m.sessionComposers[origTaskID]; string(buf.runes) != "failed image prompt" || len(buf.attachments) != 1 {
		t.Fatalf("failed upload draft was not restored into task A composer buffer: %+v", buf)
	}
	// Same-task conflict: failed upload for secondTask merges with "typing in second" instead of losing either.
	m.Update(remoteUploadSendDoneMsg{
		seq:    m.hostSwitchSeq,
		host:   m.activeHost,
		taskID: secondTask.ID,
		text:   "failed active upload",
		atts:   []core.Attachment{{Path: "/tmp/b.png", Name: "b.png"}},
		err:    os.ErrPermission,
	})
	if got := string(m.inputRunes); !strings.Contains(got, "failed active upload") || !strings.Contains(got, "typing in second") || len(m.attachments) != 1 {
		t.Fatalf("same-task failed upload should merge both drafts, got text=%q atts=%d", got, len(m.attachments))
	}
	// While attached to a remote host, autoUpdateIdle must return false so drafts/connection are never dropped.
	m.inputRunes = nil
	m.inputPos = 0
	m.attachments = nil
	delete(m.sessionComposers, origTaskID)
	if m.autoUpdateIdle() {
		t.Fatal("autoUpdateIdle() must return false while attached to a remote host")
	}
	// Sending a previously saved draft and detaching must clear hostDrafts so it never resurrects.
	staleDraftKey := remoteDraftKey(m.activeHost, origTaskID)
	m.storeHostDraft(staleDraftKey, []rune("already sent draft"), nil)
	m.saveRemoteDraft()
	if len(m.hostDrafts[staleDraftKey]) != 0 {
		t.Fatalf("saveRemoteDraft must clear already-sent drafts for this host, still had %q", string(m.hostDrafts[staleDraftKey]))
	}

	// 5. Remote /fork @peer and /fork pull are cleanly rejected instead of hitting local backend.
	for _, cmdStr := range []string{"/fork @other do work", "/fork pull @other t_123"} {
		m.toast = ""
		m.inputRunes = []rune(cmdStr)
		m.inputPos = len(m.inputRunes)
		m.slashHidden = true
		pressUnifiedKey(m, tea.KeyEnter)
		if !strings.Contains(m.toast, "/local") && !strings.Contains(m.toast, "/pull") {
			t.Fatalf("%q on remote host gave unexpected toast %q", cmdStr, m.toast)
		}
	}

	// 6. Local unfocused alerts still fire while attached to @mini.
	m.focused = false
	m.notifyEnabled = true
	var alerted []string
	m.notifyHook = func(title, body string) { alerted = append(alerted, title) }
	// Prime tracker with current local state, then push local task into NeedsInput.
	m.checkTaskAlerts()
	f.localAgent.mu.Lock()
	f.localAgent.hold = true
	f.localAgent.mu.Unlock()
	if err := f.localMgr.SetPermissionMode(f.localTask.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	if err := f.localMgr.SendPrompt(f.localTask.ID, "local bg work"); err != nil {
		t.Fatal(err)
	}
	f.localAgent.waitPrompts(t, 1)
	f.localAgent.events <- core.Event{
		Type:      core.EventInputRequest,
		InputReq:  &core.InputRequest{ID: "loc-p1", Kind: core.InputKindPermission, Title: "Allow"},
		Timestamp: time.Now(),
	}
	waitUntil(t, "local task needs input", func() bool {
		sn, ok := f.localMgr.SnapshotMeta(f.localTask.ID)
		return ok && sn.Task.State == core.StateNeedsInput
	})
	m.Update(managerUpdateMsg(manager.Update{TaskID: f.localTask.ID, Kind: "state"}))
	if len(alerted) == 0 || !strings.Contains(alerted[0], "laptop-task") {
		t.Fatalf("expected local alert while attached to @mini, got %v", alerted)
	}

	// 7. Remote update waiter exits immediately on detach (no goroutine leak) and detach returns rescan cmd.
	// Drain any already-buffered updates (e.g. from CreateTask above) before verifying blocking waiter cancellation.
	for drained := false; !drained; {
		select {
		case <-m.mgr.Updates():
		default:
			drained = true
		}
	}
	waiterCmd := waitForRemoteHostUpdate(m.hostUpdateCtx, m.hostSwitchSeq, m.mgr)
	done := make(chan tea.Msg, 1)
	go func() { done <- waiterCmd() }()
	detachCmd := m.detachRemoteHost("returned", true)
	if detachCmd == nil {
		t.Fatal("detachRemoteHost should return rescan cmd for local discovery/models")
	}
	if m.activeTaskID != f.localTask.ID {
		t.Fatalf("detachRemoteHost should always restore hostReturnTaskID %q, got %q", f.localTask.ID, m.activeTaskID)
	}
	select {
	case msg := <-done:
		if upd, ok := msg.(remoteHostUpdateMsg); ok && !upd.closed && upd.seq == m.hostSwitchSeq {
			t.Fatalf("unexpected live update for new hostSeq after detach: %#v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("remote update waiter goroutine leaked after detach!")
	}

	// 8. A failed remote upload arriving AFTER switching back to local preserves the draft
	// under that remote host+task key without clobbering the local composer.
	m.inputRunes = []rune("local draft")
	m.inputPos = len(m.inputRunes)
	hostRef := backend.PeerRef{Name: "mini"}
	m.Update(remoteUploadSendDoneMsg{
		seq:    staleSeq,
		host:   hostRef,
		taskID: secondTask.ID,
		text:   "late failed upload",
		atts:   []core.Attachment{{Path: "/tmp/late.png", Name: "late.png"}},
		err:    os.ErrPermission,
	})
	if string(m.inputRunes) != "local draft" {
		t.Fatalf("late failed remote upload clobbered local composer: %q", string(m.inputRunes))
	}
	lateKey := remoteDraftKey(hostRef, secondTask.ID)
	if string(m.hostDrafts[lateKey]) != "late failed upload" || len(m.hostDraftAtts[lateKey]) != 1 {
		t.Fatalf("late failed remote upload was not preserved under %q: text=%q atts=%d", lateKey, string(m.hostDrafts[lateKey]), len(m.hostDraftAtts[lateKey]))
	}
}

// TestUnifiedRemoteHost_ZeroNPlusOneRPCsOnStreamAndEsc verifies that over a remote /api/peer/window
// connection with dozens of tasks and 100+ discovered native sessions:
//   - Streaming updates in Chat do NOT trigger N+1 SessionMeta/ListParked/Counts/InterruptedWork RPCs.
//   - Pressing Esc from Chat to Catalog (openCatalog + View) does NOT trigger per-session N+1 RPCs.
//   - Navigating and ticking in Catalog hits cache with zero wire RPCs.
func TestUnifiedRemoteHost_ZeroNPlusOneRPCsOnStreamAndEsc(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startUnifiedOnMini(t, unifiedHostOpts{})
	m := f.m
	client, ok := m.mgr.(*backend.Client)
	if !ok {
		t.Fatalf("expected remote backend.Client, got %T", m.mgr)
	}

	// Seed 30 additional managed tasks across 10 different folders + 5 parked notes + 100 discovered sessions.
	for i := 0; i < 30; i++ {
		dir := filepath.Join(t.TempDir(), fmt.Sprintf("proj-%d", i%10))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := f.remoteMgr.CreateTask(fmt.Sprintf("extra-task-%d", i), core.HarnessClaude, dir); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 5; i++ {
		if _, err := f.remoteMgr.SaveNote(f.remoteTask.ID, fmt.Sprintf("note %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	discovered := make([]discover.Session, 0, 100)
	now := time.Now()
	for i := 0; i < 100; i++ {
		discovered = append(discovered, discover.Session{
			Harness:   core.HarnessClaude,
			SessionID: fmt.Sprintf("disc-%03d", i),
			Title:     fmt.Sprintf("Discovered Session %d", i),
			Cwd:       f.remoteDir,
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
		})
	}
	m.provSessions[core.HarnessClaude] = discovered
	m.rebuildDiscoveredMerged()

	// Ensure initial chat view + catalog caches are warmed after seeding the extra tasks.
	_ = m.View()

	wireMisses := func(before, after map[string]backend.CallStats) map[string]int {
		diff := map[string]int{}
		for method, s := range after {
			b := before[method]
			d := (s.Calls - s.Hits) - (b.Calls - b.Hits)
			if d > 0 {
				diff[method] = d
			}
		}
		return diff
	}

	// A. Streaming 8 text deltas in Chat + rendering View() on every single delta.
	f.remoteAgent.mu.Lock()
	f.remoteAgent.hold = true
	f.remoteAgent.mu.Unlock()
	if err := f.remoteMgr.SendPrompt(f.remoteTask.ID, "stream test"); err != nil {
		t.Fatal(err)
	}
	f.remoteAgent.waitPrompts(t, 1)
	// Drain initial state transition and render once so steady-state streaming is measured.
	_ = m.View()
	beforeStream := client.Stats()
	for i := 0; i < 8; i++ {
		f.remoteAgent.events <- core.Event{
			Type:      core.EventTextDelta,
			Text:      fmt.Sprintf("chunk %d ", i),
			Timestamp: time.Now(),
		}
		time.Sleep(15 * time.Millisecond)
		m.Update(remoteHostUpdateMsg{seq: m.hostSwitchSeq, update: manager.Update{TaskID: f.remoteTask.ID, Kind: "event"}})
		_ = m.View()
	}
	streamMisses := wireMisses(beforeStream, client.Stats())
	for _, forbidden := range []string{
		"SessionMeta", "AllSessionMeta", "IsKilledNative", "KilledNative",
		"InterruptedWork", "AllInterruptedWork", "ListParked",
		"ProviderPermissions", "Counts", "PinnedFolders", "ArchivedFolders", "AllLinkedNativeKeys",
	} {
		if n := streamMisses[forbidden]; n > 0 {
			t.Fatalf("streaming in Chat caused %d wire misses on %s (all misses: %+v)", n, forbidden, streamMisses)
		}
	}

	// B. MarkSessionSeen followed by Esc from Chat -> Catalog (without manually pre-warming
	// bulk reads right before Esc) must NOT invalidate SortedSnapshots/KilledNative/Folders/Parked!
	m.hostReturnAllHosts = false
	m.hostReturnMode = modeCatalog
	m.hostReturnCatalogKey = "remote:mini"
	// Let any prior task-creation updates settle via one Catalog pass, then simulate returning
	// to Chat, marking seen, streaming, and pressing Esc back to Catalog.
	pressUnifiedKey(m, tea.KeyEsc)
	_ = m.View()
	m.mode = modeChat
	m.activeTaskID = f.remoteTask.ID
	m.mgr.MarkSessionSeen("task:"+f.remoteTask.ID, time.Now())
	beforeEsc := client.Stats()
	pressUnifiedKey(m, tea.KeyEsc)
	_ = m.View()
	escMisses := wireMisses(beforeEsc, client.Stats())
	if m.mode != modeCatalog {
		t.Fatalf("expected Esc to enter remote Catalog, got mode=%v", m.mode)
	}
	totalEscMisses := 0
	for _, n := range escMisses {
		totalEscMisses += n
	}
	if totalEscMisses > 2 {
		t.Fatalf("Esc to Catalog after MarkSessionSeen with 31 tasks + 100 discovered sessions triggered %d wire misses (want <=2): %+v", totalEscMisses, escMisses)
	}
	for _, forbidden := range []string{"SessionMeta", "IsKilledNative", "InterruptedWork", "SortedSnapshots", "KilledNative", "AllInterruptedWork", "PinnedFolders", "ArchivedFolders", "ListParked"} {
		if n := escMisses[forbidden]; n > 0 {
			t.Fatalf("Esc to Catalog ran unexpected RPC %s (%d misses): %+v", forbidden, n, escMisses)
		}
	}

	// C. Navigating Catalog (5 Down presses + 5 View() renders + 3 tickMsgs) must have ZERO wire misses.
	beforeNav := client.Stats()
	for i := 0; i < 5; i++ {
		pressUnifiedKey(m, tea.KeyDown)
		_ = m.View()
	}
	for i := 0; i < 3; i++ {
		m.Update(tickMsg(time.Now()))
		_ = m.View()
	}
	navMisses := wireMisses(beforeNav, client.Stats())
	if len(navMisses) > 0 {
		t.Fatalf("Catalog navigation + ticks triggered unexpected wire misses: %+v", navMisses)
	}
}

type legacyPeerWrapper struct {
	backend.Backend
	mu             sync.Mutex
	metaCalls      int
	killedCalls    int
	intCalls       int
	nilLinkedKeys  bool
	interruptedIDs map[string]manager.InterruptedWork
}

func (l *legacyPeerWrapper) HasBulkReads() bool { return false }

func (l *legacyPeerWrapper) AllLinkedNativeKeys() map[string]bool {
	if l.nilLinkedKeys {
		return nil
	}
	return l.Backend.AllLinkedNativeKeys()
}

func (l *legacyPeerWrapper) SessionMeta(key string) core.SessionMeta {
	l.mu.Lock()
	l.metaCalls++
	l.mu.Unlock()
	return l.Backend.SessionMeta(key)
}

func (l *legacyPeerWrapper) IsKilledNative(h core.Harness, id string, at time.Time) bool {
	l.mu.Lock()
	l.killedCalls++
	l.mu.Unlock()
	return l.Backend.IsKilledNative(h, id, at)
}

func (l *legacyPeerWrapper) InterruptedSessions() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.interruptedIDs)
}

func (l *legacyPeerWrapper) InterruptedWork(taskID string) (manager.InterruptedWork, bool) {
	l.mu.Lock()
	l.intCalls++
	w, ok := l.interruptedIDs[taskID]
	l.mu.Unlock()
	return w, ok
}

// TestRemoteCatalogRealWireEventsAndLegacyFallback verifies:
//  1. Real wire updates over /api/peer/window never thrash bulk catalog caches.
//  2. A nil AllLinkedNativeKeys() response (e.g., transient RPC error) never panics catalogEntries().
//  3. Legacy (<v0.5.3) remote peers with HasBulkReads()==false render Catalog with ZERO per-row
//     RPCs in View() and hydrate pins + stopped indicators asynchronously off the UI goroutine.
func TestRemoteCatalogRealWireEventsAndLegacyFallback(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startUnifiedOnMini(t, unifiedHostOpts{})
	m := f.m
	rc, ok := m.mgr.(*backend.Client)
	if !ok {
		t.Fatalf("expected remote *backend.Client, got %T", m.mgr)
	}

	// 1. Switch to remote Catalog and pump REAL wire "event" updates through /api/peer/window.
	m.mode = modeCatalog
	m.catalogHostPicker = false
	_ = m.View()
	before := rc.Stats()
	for i := 0; i < 6; i++ {
		f.remoteMgr.Notify(f.remoteTask.ID, "event")
		deadline := time.After(2 * time.Second)
		for {
			select {
			case u := <-rc.Updates():
				m.Update(remoteHostUpdateMsg{seq: m.hostSwitchSeq, update: u})
				if u.TaskID == f.remoteTask.ID && u.Kind == "event" {
					goto gotEvent
				}
			case <-deadline:
				t.Fatalf("timed out waiting for real remote event update %d", i)
			}
		}
	gotEvent:
		_ = m.View()
	}
	after := rc.Stats()
	for _, method := range []string{"AllSessionMeta", "KilledNative", "AllInterruptedWork", "ListParked", "PinnedFolders", "ArchivedFolders"} {
		misses := (after[method].Calls - after[method].Hits) - (before[method].Calls - before[method].Hits)
		if misses > 0 {
			t.Fatalf("real streaming event thrashed %s (%d misses)", method, misses)
		}
	}

	// 2. Nil AllLinkedNativeKeys() + legacy HasBulkReads()==false must never panic (even for a
	// managed task with a non-empty NativeID) or issue per-row RPCs in View().
	if _, err := f.remoteMgr.ImportSession(context.Background(), discover.Session{
		Harness:   core.HarnessCodex,
		SessionID: "linked-native-for-nil-guard",
		Title:     "Linked Native",
		Cwd:       f.remoteDir,
		UpdatedAt: time.Now(),
	}, ""); err != nil {
		t.Fatal(err)
	}
	pinnedKey := "task:" + f.remoteTask.ID
	f.remoteMgr.ToggleSessionPin(pinnedKey)
	wrapped := &legacyPeerWrapper{
		Backend:       rc,
		nilLinkedKeys: true,
		interruptedIDs: map[string]manager.InterruptedWork{
			f.remoteTask.ID: {Turn: true},
		},
	}
	m.mgr = wrapped
	m.resetHostCaches()
	m.mode = modeCatalog
	m.provSessions[core.HarnessCodex] = []discover.Session{
		{Harness: core.HarnessCodex, SessionID: "leg-1", Title: "Legacy Discovered", Cwd: f.remoteDir, UpdatedAt: time.Now()},
	}
	m.rebuildDiscoveredMerged()

	// Rendering View() must not panic on nil AllLinkedNativeKeys and must make 0 per-row RPCs.
	_ = m.View()
	wrapped.mu.Lock()
	viewMeta, viewKilled, viewInt := wrapped.metaCalls, wrapped.killedCalls, wrapped.intCalls
	wrapped.mu.Unlock()
	if viewMeta != 0 || viewKilled != 0 || viewInt != 0 {
		t.Fatalf("legacy peer View() issued per-row RPCs: SessionMeta=%d IsKilledNative=%d InterruptedWork=%d", viewMeta, viewKilled, viewInt)
	}

	// Async hydration populates pinned metadata and stopped work off the UI thread.
	// Drain any follow-up batch commands so remoteMetaBusy is deterministically cleared.
	drainCmd := func(cmd tea.Cmd) {
		for steps := 0; cmd != nil && steps < 10; steps++ {
			msg := cmd()
			if msg == nil {
				break
			}
			_, cmd = m.Update(msg)
		}
	}
	drainCmd(m.fetchRemoteSessionMetaCmd())
	drainCmd(m.fetchRemoteInterruptedCmd())
	entries := m.catalogEntries()
	foundTask := false
	for _, e := range entries {
		if e.TaskID == f.remoteTask.ID {
			foundTask = true
			if !e.Pinned {
				t.Fatalf("expected legacy async hydration to populate Pinned=true for %s", e.SessionKey)
			}
			if !e.Stopped {
				t.Fatalf("expected legacy async hydration to populate Stopped=true for %s", e.TaskID)
			}
		}
	}
	if !foundTask {
		t.Fatalf("remote task %s missing from legacy catalogEntries()", f.remoteTask.ID)
	}

	// 2b. Fresh list notification (UpdateCacheRefresh("list")) must hydrate newly arrived tasks.
	newTask, err := f.remoteMgr.CreateTask("newly-arrived-legacy", core.HarnessCodex, f.remoteDir)
	if err != nil {
		t.Fatal(err)
	}
	newKey := "task:" + newTask.ID
	f.remoteMgr.ToggleSessionPin(newKey)
	waitForTrue := func(cond func() bool) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waitForTrue(func() bool {
		for _, sn := range rc.SortedSnapshots() {
			if sn.Task.ID == newTask.ID {
				return true
			}
		}
		return false
	})
	_, listCmd := m.handleRemoteHostUpdate(remoteHostUpdateMsg{
		seq:    m.hostSwitchSeq,
		update: manager.Update{TaskID: "list", Kind: backend.UpdateCacheRefresh},
	})
	if listCmd == nil {
		t.Fatal("expected handleRemoteHostUpdate(UpdateCacheRefresh(list)) to return cmd")
	}
	// Trigger direct hydration verification through fetchRemoteSessionMetaCmd (since listCmd is a
	// tea.Batch including the long-lived waitForRemoteHostUpdate).
	if m.remoteMetaBusy {
		// Already scheduled by handleRemoteHostUpdate; reset busy for deterministic inline drain.
		m.remoteMetaBusy = false
	}
	drainCmd(m.fetchRemoteSessionMetaCmd())
	if !m.remoteMetaCache[newKey].Pinned {
		t.Fatalf("expected fresh list refresh to hydrate newly arrived legacy task %s", newKey)
	}

	// 3. M2 + M5: Single-flight legacy hydration + epoch invalidation rejects obsolete batch.
	m.invalidateRemoteMeta()
	cmd1 := m.fetchRemoteSessionMetaCmd()
	if cmd1 == nil {
		t.Fatal("expected legacy metadata hydration cmd after invalidation")
	}
	// Calling again while batch 1 is busy must NOT spawn a concurrent second batch (M5).
	if cmd2 := m.fetchRemoteSessionMetaCmd(); cmd2 != nil {
		t.Fatal("expected single-flight legacy hydration to suppress overlapping batch")
	}
	// Invalidate while batch 1 is in flight (M2), then complete batch 1: obsolete keys must NOT
	// be marked loaded at the new epoch, and a fresh batch cmd must be scheduled immediately.
	batch1Msg := cmd1()
	m.invalidateRemoteMeta()
	newEpoch := m.remoteMetaEpoch
	requeueCmd := m.handleRemoteSessionMetaLoaded(batch1Msg.(remoteSessionMetaLoadedMsg))
	if requeueCmd == nil {
		t.Fatal("expected superseded legacy batch to schedule fresh hydration for new epoch")
	}
	if m.remoteMetaLoaded[pinnedKey] == newEpoch {
		t.Fatalf("obsolete legacy batch wrongly marked %s loaded at new epoch %d", pinnedKey, newEpoch)
	}
	drainCmd(requeueCmd)
	if m.remoteMetaLoaded[pinnedKey] != newEpoch {
		t.Fatalf("fresh legacy batch did not mark %s loaded at epoch %d", pinnedKey, newEpoch)
	}

	// 4. H1: Host switching cancels/clears Catalog Ask context and rejects stale-host results.
	canceled := false
	oldSeq := m.hostSwitchSeq
	m.catalogAsk.exchanges = []catalogAskExchange{{question: "mini question", answer: "mini answer"}}
	m.catalogAsk.askIndex = catalogAskIndex{scannedAt: time.Now()}
	m.catalogAsk.cancel = func() { canceled = true }
	m.catalogAsk.loading = true
	m.detachRemoteHost("", true)
	if !canceled {
		t.Fatal("switching hosts did not cancel in-flight Catalog Ask request")
	}
	if len(m.catalogAsk.exchanges) != 0 || !m.catalogAsk.askIndex.scannedAt.IsZero() {
		t.Fatalf("switching hosts leaked previous host Catalog Ask state: exchanges=%d scannedAt=%v", len(m.catalogAsk.exchanges), m.catalogAsk.askIndex.scannedAt)
	}
	// Delivering a late catalogAssistantMsg from the old hostSeq must be ignored.
	m.receiveCatalogAssistant(catalogAssistantMsg{
		hostSeq: oldSeq,
		ask:     true,
		seq:     m.catalogAsk.seq,
		items:   []catalogInsightItem{{Text: "leaked from mini"}},
	})
	if len(m.catalogAsk.result.items) != 0 {
		t.Fatalf("stale hostSeq catalogAssistantMsg leaked into current host: %+v", m.catalogAsk.result.items)
	}
}

// TestRemoteReconnectRunsUsageAndDrainingOffUIThread verifies M6: full handleRemoteHostUpdate
// for UpdateConnection followed immediately by Bubble Tea's first View() runs zero synchronous
// remote RPCs on the UI thread, reusing the previous frame until async warm-up completes.
func TestRemoteReconnectRunsUsageAndDrainingOffUIThread(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startUnifiedOnMini(t, unifiedHostOpts{})
	m := f.m
	rc, ok := m.mgr.(*backend.Client)
	if !ok {
		t.Fatalf("expected remote *backend.Client, got %T", m.mgr)
	}
	// Render Catalog once so lastFrameRaw is populated, mirroring a live window before reconnect.
	m.mode = modeCatalog
	m.catalogHostPicker = false
	prevFrame := m.View()
	if prevFrame == "" {
		t.Fatal("expected non-empty initial Catalog frame")
	}
	// Run full Update(UpdateConnection) followed immediately by View() (matching Bubble Tea's
	// Update -> View ordering before returned commands execute) and assert 0 RPC calls.
	before := rc.Stats()
	_, ucmd := m.Update(remoteHostUpdateMsg{
		seq:    m.hostSwitchSeq,
		update: manager.Update{Kind: backend.UpdateConnection},
	})
	if ucmd == nil {
		t.Fatal("expected async cmd batch from Update(UpdateConnection)")
	}
	if !m.remoteReconnectWarming {
		t.Fatal("expected remoteReconnectWarming=true until async warm-up completes")
	}
	if gotFrame := m.View(); gotFrame != prevFrame {
		t.Fatal("expected first View() after reconnect to reuse previous frame while warming")
	}
	afterView := rc.Stats()
	for _, method := range []string{
		"SortedSnapshots", "AllSessionMeta", "KilledNative", "AllInterruptedWork",
		"AllLinkedNativeKeys", "ListParked", "PinnedFolders", "ArchivedFolders",
		"ProviderUsageSnapshot", "Draining",
	} {
		if afterView[method].Calls != before[method].Calls {
			t.Fatalf("Update(UpdateConnection)+View() synchronously called %s on UI thread (%d -> %d)",
				method, before[method].Calls, afterView[method].Calls)
		}
	}
	// Failure clears remoteReconnectWarming without leaving the UI stuck.
	m.Update(remoteReconnectStateMsg{hostSeq: m.hostSwitchSeq, failed: true})
	if m.remoteReconnectWarming {
		t.Fatal("expected failed remoteReconnectStateMsg to clear remoteReconnectWarming")
	}
	// Executing afterReconnect() runs warm-up off the UI thread and clears warming + usageLoading.
	cmd := m.afterReconnect()
	if cmd == nil {
		t.Fatal("expected async tea.Cmd from remote afterReconnect()")
	}
	msg := cmd()
	m.Update(msg)
	if m.usageLoading || m.remoteReconnectWarming {
		t.Fatalf("expected remoteReconnectStateMsg to clear usageLoading=%v remoteReconnectWarming=%v",
			m.usageLoading, m.remoteReconnectWarming)
	}
}

func TestUnifiedHost_RemoteTopicsAndCron(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := startUnifiedOnMini(t, unifiedHostOpts{})
	m := f.m
	m.width, m.height = 140, 40
	m.showSidebar = true

	// Seed a topic and a cron job on mini, then verify the attached remote TUI sees and manages both.
	title := "Remote Parity"
	if _, err := f.remoteMgr.UpsertHQTopic(core.HQTopicPatch{
		ProjectRoot: f.remoteDir, Slug: "remote-parity", Title: &title, LinkTaskIDs: []string{f.remoteTask.ID},
	}); err != nil {
		t.Fatal(err)
	}
	sched, harness, prompt := "@daily", core.HarnessClaude, "check nightly build"
	jobName := "Nightly"
	job, err := f.remoteMgr.CronCreate(core.CronJobInput{
		Name: &jobName, Schedule: &sched, Harness: &harness, Prompt: &prompt, Cwd: &f.remoteDir,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Deliver host updates to invalidate the remote client's cache cleanly.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		topics := m.mgr.ListHQTopics(f.remoteDir)
		jobs := m.mgr.CronList(f.remoteDir)
		if len(topics) == 1 && len(jobs) == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	snap, ok := m.mgr.SnapshotMeta(f.remoteTask.ID)
	if !ok {
		t.Fatal("missing active remote task snapshot")
	}
	side := m.chatSidePanel(snap)
	if len(side.topics) != 1 || side.topics[0].Slug != "remote-parity" {
		t.Fatalf("remote chatSidePanel topics = %+v, want [remote-parity]", side.topics)
	}
	if len(side.cron) != 1 || side.cron[0].ID != job.ID {
		t.Fatalf("remote chatSidePanel cron = %+v, want [%s]", side.cron, job.ID)
	}

	// Render chat view with Topics and Cron tabs without error and mutate both from the remote TUI.
	m.hqSideTab = hqTabTopics
	viewTopics := m.View()
	if !strings.Contains(viewTopics, "Remote Parity") {
		t.Fatalf("expected remote chat view to render topic title")
	}
	m.hqSideTab = hqTabCron
	m.hqShowTabs = true
	viewCron := m.View()
	if !strings.Contains(viewCron, "Nightly") {
		t.Fatalf("expected remote chat view to render cron job name")
	}

	// Mutate cron job & topic through the attached remote backend.
	if _, err := m.mgr.CronSetEnabled(job.ID, false); err != nil {
		t.Fatalf("remote CronSetEnabled failed: %v", err)
	}
	if got, ok := f.remoteMgr.CronGet(job.ID); !ok || got.Enabled {
		t.Fatalf("expected remote CronSetEnabled to pause host job, got ok=%v enabled=%v", ok, got.Enabled)
	}
	doneStatus := core.HQTopicDone
	if _, err := m.mgr.UpsertHQTopic(core.HQTopicPatch{
		ProjectRoot: f.remoteDir, Slug: "remote-parity", Status: &doneStatus,
	}); err != nil {
		t.Fatalf("remote UpsertHQTopic failed: %v", err)
	}
	if got, _, ok := f.remoteMgr.GetHQTopic(f.remoteDir, "remote-parity"); !ok || got.Status != core.HQTopicDone {
		t.Fatalf("expected remote UpsertHQTopic to mark topic done, got ok=%v status=%q", ok, got.Status)
	}
}
