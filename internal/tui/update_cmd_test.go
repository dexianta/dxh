package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func newUpdateTestModel(t *testing.T, withStubAdapter bool) (*Model, *manager.Manager, core.Task) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })

	if withStubAdapter {
		mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
			return &stubAdapter{h: h, events: make(chan core.Event, 8)}, nil
		})
	}

	task, err := mgr.CreateTask("release-work", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 28})
	return m, mgr, task
}

func submitSlash(m *Model, text string) tea.Cmd {
	m.inputRunes = []rune(text)
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	return cmd
}

func TestAutoUpdateDisabledByEnv(t *testing.T) {
	t.Setenv("DXH_NO_AUTO_UPDATE", "1")
	m, _, _ := newUpdateTestModel(t, false)
	called := false
	m.SetUpdateRunner(func(_ context.Context, _ UpdateOptions) (UpdateResult, error) {
		called = true
		return UpdateResult{}, nil
	})
	m.nextAutoUpdate = time.Now().Add(-time.Minute)
	if cmd := m.maybeAutoUpdate(time.Now()); cmd != nil || called {
		t.Fatalf("expected DXH_NO_AUTO_UPDATE=1 to disable auto-update, got cmd=%v called=%v", cmd != nil, called)
	}
}

func TestUpdateSlashCommandCheckUpToDateAndReloadWhenIdle(t *testing.T) {
	m, _, task := newUpdateTestModel(t, false)

	var seenOpts []UpdateOptions
	var nextRes UpdateResult
	var nextErr error
	m.SetUpdateRunner(func(_ context.Context, opts UpdateOptions) (UpdateResult, error) {
		seenOpts = append(seenOpts, opts)
		return nextRes, nextErr
	})

	// 1. /update check reports available update without quitting or setting ReloadRequest.
	nextRes = UpdateResult{CurrentVersion: "0.1.0", LatestVersion: "0.2.0", UpToDate: false}
	cmd := submitSlash(m, "/update check")
	if cmd == nil {
		t.Fatalf("expected async cmd for /update check")
	}
	if !m.updating {
		t.Fatalf("expected m.updating == true while running")
	}
	msg := cmd()
	_, followCmd := m.Update(msg)
	if followCmd != nil {
		t.Fatalf("expected nil cmd after /update check, got non-nil")
	}
	if m.ReloadRequest() != nil {
		t.Fatalf("expected nil ReloadRequest after /update check")
	}
	if !strings.Contains(m.toast, "v0.1.0 → v0.2.0") {
		t.Fatalf("expected available update toast, got %q", m.toast)
	}
	if len(seenOpts) != 1 || !seenOpts[0].CheckOnly {
		t.Fatalf("expected CheckOnly option, got %+v", seenOpts)
	}

	// 2. /update when already up to date shows toast without reloading.
	nextRes = UpdateResult{CurrentVersion: "0.2.0", LatestVersion: "0.2.0", UpToDate: true, Updated: false}
	cmd = submitSlash(m, "/update")
	_, followCmd = m.Update(cmd())
	if followCmd != nil || m.ReloadRequest() != nil {
		t.Fatalf("expected no reload when already up to date")
	}
	if !strings.Contains(m.toast, "already up to date") {
		t.Fatalf("expected already up to date toast, got %q", m.toast)
	}

	// 3. /update error surfaces cleanly and resets m.updating.
	nextErr = errors.New("network timeout")
	cmd = submitSlash(m, "/update v0.3.0")
	_, _ = m.Update(cmd())
	if m.updating {
		t.Fatalf("expected m.updating reset after error")
	}
	if !strings.Contains(m.toast, "network timeout") {
		t.Fatalf("expected error toast, got %q", m.toast)
	}
	if seenOpts[len(seenOpts)-1].TargetVersion != "v0.3.0" {
		t.Fatalf("expected TargetVersion v0.3.0, got %+v", seenOpts[len(seenOpts)-1])
	}

	// 4. /update installing a new version while idle sets ReloadRequest and returns tea.Quit.
	nextErr = nil
	nextRes = UpdateResult{
		CurrentVersion: "0.1.0",
		LatestVersion:  "0.2.0",
		Updated:        true,
		ExecutablePath: "/usr/local/bin/dxh",
	}
	cmd = submitSlash(m, "/update")
	_, quitCmd := m.Update(cmd())
	if quitCmd == nil {
		t.Fatalf("expected tea.Quit cmd after successful idle update")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg after successful idle update")
	}
	req := m.ReloadRequest()
	if req == nil {
		t.Fatalf("expected non-nil ReloadRequest")
	}
	if req.ExecutablePath != "/usr/local/bin/dxh" || req.TaskID != task.ID {
		t.Fatalf("unexpected ReloadRequest: %+v", req)
	}
	if !strings.Contains(req.Note, "v0.1.0 → v0.2.0") {
		t.Fatalf("unexpected ReloadRequest note: %q", req.Note)
	}
}

func TestReloadNeverRefusesAndPicksPausedWorkBackUp(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	events := make(chan core.Event, 8)
	stub := func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: events}, nil
	}
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	mgr.SetAdapterFactory(stub)
	task, err := mgr.CreateTask("release-work", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "keep working"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	events <- core.Event{
		Type:      core.EventBackground,
		Subagents: []core.SubagentInfo{{ID: "sub-rel", Role: "Release helper", Status: "running"}},
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, subs := mgr.BackgroundWork(task.ID); subs == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected running subagent to register")
		}
	}
	if mgr.ReloadBlockingSessions() == 0 {
		t.Fatalf("expected the session to be mid-turn with bg work")
	}
	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 28})
	m.SetUpdateRunner(func(_ context.Context, opts UpdateOptions) (UpdateResult, error) {
		return UpdateResult{CurrentVersion: "0.1.0", LatestVersion: "0.2.0", Updated: true, ExecutablePath: "/opt/bin/dxh"}, nil
	})

	// 1. /reload force is gone: reload takes no arguments.
	if cmd := submitSlash(m, "/reload force"); cmd != nil || m.ReloadRequest() != nil {
		t.Fatalf("expected /reload force to be rejected")
	}
	if !strings.Contains(m.toast, "Usage: /reload") {
		t.Fatalf("expected usage toast, got %q", m.toast)
	}

	// 2. /update installs and asks whether to restart now while a session is busy;
	// pressing 'y' confirms an immediate server+window restart.
	cmd := submitSlash(m, "/update")
	_, followCmd := m.Update(cmd())
	if followCmd != nil || !m.reloadConfirmPending {
		t.Fatalf("expected /update while busy to ask confirmation (cmd=%v confirm=%v)", followCmd != nil, m.reloadConfirmPending)
	}
	_, quitCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if quitCmd == nil {
		t.Fatalf("expected 'y' confirmation to trigger reload")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg")
	}
	req := m.ReloadRequest()
	if req == nil || req.ExecutablePath != "/opt/bin/dxh" || req.TaskID != task.ID || !strings.Contains(req.Note, "v0.2.0") || !req.RestartServerNow {
		t.Fatalf("unexpected ReloadRequest: %+v", req)
	}

	// 3. The shutdown pauses the turn for automatic pickup instead of leaving it stopped.
	mgr.Close()
	mgr2, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New 2: %v", err)
	}
	t.Cleanup(func() { mgr2.Close() })
	mgr2.SetAdapterFactory(stub)
	if got := mgr2.PendingAutoResume(); got != 1 {
		t.Fatalf("expected 1 session queued for automatic pickup, got %d", got)
	}
	if got := mgr2.InterruptedSessions(); got != 0 {
		t.Fatalf("paused work must not be counted as stopped, got %d", got)
	}
	snap, _ := mgr2.Snapshot(task.ID)
	noted := false
	for _, it := range snap.Timeline {
		if strings.Contains(it.Text, "dxh reload paused the running turn") && strings.Contains(it.Text, "picking it back up") {
			noted = true
		}
	}
	if !noted {
		t.Fatalf("expected a 'paused · picking it back up' note in the timeline")
	}

	// 4. After the restart dxh resumes it on its own.
	mgr2.RecoverInFlightWork() // what main does for the TUI that owns the database
	m2 := newTestModel(mgr2)
	m2.mode = modeChat
	m2.activeTaskID = task.ID
	if !strings.Contains(m2.toast, "picking work back up in 1 session") {
		t.Fatalf("expected a startup toast about picking work back up, got %q", m2.toast)
	}
	resume := m2.maybeAutoUpdate(time.Now())
	if resume == nil {
		t.Fatalf("expected the first tick to resume paused work")
	}
	m2.Update(resume())
	if !strings.Contains(m2.toast, "Picked back up work in 1 session") {
		t.Fatalf("expected a resumed toast, got %q", m2.toast)
	}
	if mgr2.PendingAutoResume() != 0 {
		t.Fatalf("expected the paused record to be consumed")
	}
	if again := m2.maybeAutoUpdate(time.Now()); again != nil {
		if _, isResume := again().(reloadResumeDoneMsg); isResume {
			t.Fatalf("paused work must only be resumed once")
		}
	}
}

func TestReloadAllowsExternallyRunningSession(t *testing.T) {
	m, mgr, _ := newUpdateTestModel(t, false)
	dir := t.TempDir()
	path := filepath.Join(dir, "transcript.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"USER_INPUT","content":"keep working"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	task, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness: core.HarnessAgy, SessionID: "external-run", Cwd: dir, Transcript: path,
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if snap, ok := mgr.Snapshot(task.ID); !ok || snap.Task.State != core.StateRunning || snap.Live {
		t.Fatal("expected an active session observed through its transcript")
	}
	m.setActiveTask(task.ID)

	quit := submitSlash(m, "/reload")
	if quit == nil || m.ReloadRequest() == nil || m.ReloadRequest().TaskID != task.ID {
		t.Fatalf("external work blocked /reload: %q", m.toast)
	}
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatal("expected /reload to quit the TUI for restart")
	}

	m.reloadReq = nil
	_, quit = m.handleSelfUpdateDone(selfUpdateDoneMsg{res: UpdateResult{
		CurrentVersion: "0.1.0", LatestVersion: "0.2.0", Updated: true, ExecutablePath: "/opt/bin/dxh",
	}})
	if quit == nil || m.ReloadRequest() == nil || m.ReloadRequest().ExecutablePath != "/opt/bin/dxh" {
		t.Fatalf("external work blocked reload after /update: %q", m.toast)
	}
}

func TestAutoUpdateChecksHourlyAndInstallsWhenSessionFinishes(t *testing.T) {
	m, mgr, task := newUpdateTestModel(t, false)
	m.pixelArtOff = true // the tick's commands below are the update check's, not the scene's frames
	started := make(chan struct{})
	events := make(chan core.Event, 8)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: events, onSend: func(_ *stubAdapter, _ string) {
			close(started)
		}}, nil
	})
	if err := mgr.SendPrompt(task.ID, "keep working"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("expected the managed turn to start")
	}

	var seen []UpdateOptions
	m.SetUpdateRunner(func(_ context.Context, opts UpdateOptions) (UpdateResult, error) {
		seen = append(seen, opts)
		return UpdateResult{CurrentVersion: "0.1.0", LatestVersion: "0.2.0", Updated: !opts.CheckOnly, ExecutablePath: "/opt/bin/dxh"}, nil
	})
	due := m.nextAutoUpdate
	// Soon after start one check refreshes the update notice; it never leads to an install.
	notice := m.maybeAutoUpdate(m.updateNoticeAt)
	if notice == nil {
		t.Fatal("expected a notice-only check soon after start")
	}
	m.Update(notice())
	if len(seen) != 1 || !seen[0].NoticeOnly || !seen[0].CheckOnly || !seen[0].Automatic {
		t.Fatalf("the early check should be notice-only, got %+v", seen)
	}
	if m.updateAvailableVer != "0.2.0" || m.autoUpdateReady {
		t.Fatalf("the early check shows the release (%q) but must not arm an install (%v)", m.updateAvailableVer, m.autoUpdateReady)
	}
	seen = nil
	if cmd := m.maybeAutoUpdate(due.Add(-time.Nanosecond)); cmd != nil {
		t.Fatal("automatic check should wait an hour")
	}
	_, batch := m.Update(tickMsg(due))
	cmds, ok := batch().(tea.BatchMsg)
	if !ok || len(cmds) != 2 {
		t.Fatal("expected the hourly tick to schedule an update check")
	}
	if _, cmd := m.Update(cmds[1]()); cmd != nil || len(seen) != 1 || !seen[0].Automatic || !seen[0].CheckOnly {
		t.Fatalf("managed work should allow a check only, got %+v", seen)
	}
	if m.maybeAutoUpdate(due.Add(time.Second)) != nil || m.ReloadRequest() != nil {
		t.Fatal("automatic installation must wait while a turn is active")
	}

	events <- core.Event{Type: core.EventTurnDone}
	events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	for deadline := time.Now().Add(2 * time.Second); mgr.ReloadBlockingSessions() != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("managed turn never became idle")
		}
	}
	install := m.maybeAutoUpdate(due.Add(2 * time.Second))
	if install == nil {
		t.Fatal("expected automatic installation once the session finished")
	}
	_, quit := m.Update(install())
	if len(seen) != 2 || !seen[1].Automatic || seen[1].CheckOnly {
		t.Fatalf("expected the updater to install without forcing, got %+v", seen)
	}
	if quit == nil || m.ReloadRequest() == nil || m.ReloadRequest().TaskID != task.ID {
		t.Fatal("expected automatic reload to reopen the active chat")
	}
}

func TestAutoUpdateWaitsToReloadIfComposerChangesDuringDownload(t *testing.T) {
	m, _, task := newUpdateTestModel(t, false)
	m.SetUpdateRunner(func(_ context.Context, opts UpdateOptions) (UpdateResult, error) {
		if !opts.Automatic || opts.CheckOnly || opts.Force {
			t.Fatalf("unexpected update options %+v", opts)
		}
		return UpdateResult{CurrentVersion: "0.1.0", LatestVersion: "0.2.0", Updated: true, ExecutablePath: "/opt/bin/dxh"}, nil
	})
	now := m.nextAutoUpdate
	update := m.maybeAutoUpdate(now)
	if update == nil {
		t.Fatal("expected an idle automatic update")
	}

	m.inputRunes = []rune("unsent text")
	if _, cmd := m.Update(update()); cmd != nil || m.ReloadRequest() != nil {
		t.Fatal("automatic reload would lose the composer text")
	}
	if !strings.Contains(m.brandTitle(), "reloads when idle") {
		t.Fatal("expected the header to show the pending automatic reload")
	}
	if m.maybeAutoUpdate(now.Add(time.Second)) != nil {
		t.Fatal("automatic reload must keep waiting for the composer")
	}
	m.inputRunes = nil
	if quit := m.maybeAutoUpdate(now.Add(2 * time.Second)); quit == nil {
		t.Fatal("expected deferred reload to proceed when idle")
	}
	if req := m.ReloadRequest(); req == nil || req.TaskID != task.ID || req.ExecutablePath != "/opt/bin/dxh" {
		t.Fatalf("unexpected reload request %+v", req)
	}
}

func TestNewModelRestoresReloadEnvAndUnsets(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	task, err := mgr.CreateTask("reopen-me", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	t.Setenv(EnvReloadTaskID, task.ID)
	t.Setenv(EnvReloadNote, "✓ Updated dxh v0.1.0 → v0.2.0")

	m := newTestModel(mgr)
	if m.mode != modeChat || m.activeTaskID != task.ID {
		t.Fatalf("expected modeChat with activeTaskID=%q, got mode=%v activeTaskID=%q", task.ID, m.mode, m.activeTaskID)
	}
	if m.toast != "✓ Updated dxh v0.1.0 → v0.2.0" {
		t.Fatalf("expected restored reload toast, got %q", m.toast)
	}
	if got := os.Getenv(EnvReloadTaskID); got != "" {
		t.Fatalf("expected %s to be unset after startup restore, got %q", EnvReloadTaskID, got)
	}
	if got := os.Getenv(EnvReloadNote); got != "" {
		t.Fatalf("expected %s to be unset after startup restore, got %q", EnvReloadNote, got)
	}
}

func TestReloadAsksConfirmationWhenSessionsOngoing(t *testing.T) {
	m, mgr, task := newUpdateTestModel(t, false)
	events := make(chan core.Event, 8)
	started := make(chan struct{})
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: events, onSend: func(_ *stubAdapter, _ string) {
			close(started)
		}}, nil
	})
	if err := mgr.SendPrompt(task.ID, "keep working"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("expected managed turn to start")
	}

	// 1. First /reload while ongoing does NOT quit — opens confirmation card naming the session.
	if cmd := submitSlash(m, "/reload"); cmd != nil || m.ReloadRequest() != nil {
		t.Fatalf("expected /reload to ask for confirmation while session is running")
	}
	if !m.reloadConfirmPending {
		t.Fatalf("expected reloadConfirmPending=true")
	}
	view := stripANSI(m.View())
	assertLayoutFits(t, "reload-confirm-112x28", m.View(), 112, 28)
	if !strings.Contains(view, "1 session ongoing") || !strings.Contains(view, task.Name) || !strings.Contains(view, "[w]") {
		t.Fatalf("expected confirmation card with session name and [y/w/n] choices:\n%s", view)
	}

	// 2. Pressing 'n' cancels cleanly.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if m.reloadConfirmPending || m.ReloadRequest() != nil {
		t.Fatalf("expected 'n' to cancel reload confirmation")
	}

	// 3. Running /reload again and pressing 'w' arms wait-until-idle reload.
	_ = submitSlash(m, "/reload")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	if m.reloadConfirmPending || !m.reloadWhenIdle || m.ReloadRequest() != nil {
		t.Fatalf("expected 'w' to arm reloadWhenIdle (confirm=%v wait=%v req=%v)", m.reloadConfirmPending, m.reloadWhenIdle, m.ReloadRequest())
	}
	// While still running, tick does not reload.
	if cmd := m.maybeAutoUpdate(time.Now()); cmd != nil || m.ReloadRequest() != nil {
		t.Fatalf("must wait until ongoing session finishes before reloading")
	}

	// 4. Running /reload again and pressing 'y' confirms immediate reload.
	m.reloadWhenIdle = false
	_ = submitSlash(m, "/reload")
	_, quitCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if quitCmd == nil || m.ReloadRequest() == nil || !m.ReloadRequest().RestartServerNow {
		t.Fatalf("expected 'y' to trigger immediate server+window reload, got %+v", m.ReloadRequest())
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg after confirming reload")
	}

	// 5. Reset and verify wait-until-idle fires automatically as soon as the turn finishes.
	m.reloadReq = nil
	m.reloadWhenIdle = true
	events <- core.Event{Type: core.EventTurnDone}
	for deadline := time.Now().Add(2 * time.Second); mgr.ReloadBlockingSessions() != 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("turn never finished")
		}
	}
	if cmd := m.maybeAutoUpdate(time.Now()); cmd == nil || m.ReloadRequest() == nil {
		t.Fatalf("expected reloadWhenIdle to trigger automatically once session finished")
	}
}

func TestReloadRunsCleanupHookBeforeQuit(t *testing.T) {
	m, _, _ := newUpdateTestModel(t, false)

	var order []string
	m.SetReloadHooks(
		func() { order = append(order, "cleanup") },
		func() { order = append(order, "beforeQuit") },
	)

	cmd := submitSlash(m, "/reload")
	if cmd == nil {
		t.Fatalf("expected async cleanup cmd from /reload")
	}
	if !m.reloading || m.ReloadRequest() == nil {
		t.Fatalf("expected reloading=true and reloadReq set while cleanup runs")
	}
	if !strings.Contains(m.toast, "Reloading") {
		t.Fatalf("expected reloading toast, got %q", m.toast)
	}
	if len(order) != 0 {
		t.Fatalf("hooks must not run synchronously before cmd executes, got %v", order)
	}

	// Stray keypresses during reload cleanup are ignored.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if len(m.inputRunes) != 0 {
		t.Fatalf("expected input to be ignored while reloading, got %q", string(m.inputRunes))
	}

	// Run the cleanup cmd and deliver reloadCleanupDoneMsg.
	msg := cmd()
	if _, ok := msg.(reloadCleanupDoneMsg); !ok {
		t.Fatalf("expected reloadCleanupDoneMsg, got %T", msg)
	}
	_, quitCmd := m.Update(msg)
	if quitCmd == nil {
		t.Fatalf("expected tea.Quit cmd after reloadCleanupDoneMsg")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg after cleanup, got %T", quitCmd())
	}
	if len(order) != 2 || order[0] != "cleanup" || order[1] != "beforeQuit" {
		t.Fatalf("expected hook order [cleanup beforeQuit], got %v", order)
	}
}
