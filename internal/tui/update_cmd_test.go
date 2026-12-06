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

	m := NewModel(mgr)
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

func TestUpdateDefersReloadWhileSessionRunningUntilForced(t *testing.T) {
	m, mgr, task := newUpdateTestModel(t, true)
	if err := mgr.SendPrompt(task.ID, "keep working"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}

	m.SetUpdateRunner(func(_ context.Context, opts UpdateOptions) (UpdateResult, error) {
		return UpdateResult{
			CurrentVersion: "0.1.0",
			LatestVersion:  "0.2.0",
			Updated:        true,
			ExecutablePath: "/opt/bin/dxh",
		}, nil
	})

	// 1. /update downloads and installs on disk, but does NOT kill running session.
	cmd := submitSlash(m, "/update")
	_, followCmd := m.Update(cmd())
	if followCmd != nil || m.ReloadRequest() != nil {
		t.Fatalf("expected reload to be deferred while session is running")
	}
	if !strings.Contains(m.toast, "Installed v0.2.0") || !strings.Contains(m.toast, "would interrupt") {
		t.Fatalf("expected deferred reload toast, got %q", m.toast)
	}
	if m.pendingReloadPath != "/opt/bin/dxh" || m.pendingReloadVer != "0.2.0" {
		t.Fatalf("expected pending reload metadata saved, got path=%q ver=%q", m.pendingReloadPath, m.pendingReloadVer)
	}

	// 2. Plain /reload still warns while session is running.
	if quitCmd := submitSlash(m, "/reload"); quitCmd != nil || m.ReloadRequest() != nil {
		t.Fatalf("expected plain /reload to warn while session is running")
	}
	if !strings.Contains(m.toast, "/reload force") {
		t.Fatalf("expected /reload force hint, got %q", m.toast)
	}

	// 3. /update reload force proceeds with pending binary path & updated version note.
	quitCmd := submitSlash(m, "/update reload force")
	if quitCmd == nil {
		t.Fatalf("expected tea.Quit cmd on /update reload force")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg on /update reload force")
	}
	req := m.ReloadRequest()
	if req == nil || req.ExecutablePath != "/opt/bin/dxh" || req.TaskID != task.ID {
		t.Fatalf("unexpected ReloadRequest after forced reload: %+v", req)
	}
	if !strings.Contains(req.Note, "v0.2.0") {
		t.Fatalf("expected updated version in reload note, got %q", req.Note)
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

	m := NewModel(mgr)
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
