package tui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestAttachedWindowAsksBeforeRestartingBusyServer(t *testing.T) {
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

	events := make(chan core.Event, 8)
	started := make(chan struct{})
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: events, onSend: func(_ *stubAdapter, _ string) {
			close(started)
		}}, nil
	})
	task, err := mgr.CreateTask("refactor", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "working"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("turn never started")
	}

	// Simulate a real attached TUI window (ConnectRemote -> ReloadBlockingSessions() == 0)
	// with a ServerController reporting live server work.
	l := host.Wrap(mgr, host.WrapOptions{OwnsLock: true})
	t.Cleanup(l.StopNetwork)
	conn := l.ConnectRemote(nil)
	t.Cleanup(conn.Close)

	m := NewModel(conn)
	testHosts.Store(m, l)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 28})

	var (
		mu           sync.Mutex
		serverWork   = "1 running turn"
		restartCalls []bool
	)
	m.SetServerController(&ServerController{
		Status: func(_ context.Context) (ServerStatusSnapshot, error) {
			mu.Lock()
			defer mu.Unlock()
			return ServerStatusSnapshot{Version: "0.4.10", Work: serverWork}, nil
		},
		Restart: func(_ context.Context, now bool) error {
			mu.Lock()
			restartCalls = append(restartCalls, now)
			mu.Unlock()
			return nil
		},
	})
	m.SetUpdateRunner(func(_ context.Context, _ UpdateOptions) (UpdateResult, error) {
		return UpdateResult{
			CurrentVersion: "0.4.10",
			LatestVersion:  "0.4.13",
			Updated:        true,
			ExecutablePath: "/opt/bin/dxh",
		}, nil
	})

	// 1. /reload while attached server is busy asks confirmation naming the running session.
	if cmd := submitSlash(m, "/reload"); cmd != nil || m.ReloadRequest() != nil {
		t.Fatalf("expected /reload to prompt when server is busy")
	}
	if !m.reloadConfirmPending {
		t.Fatalf("expected reloadConfirmPending=true")
	}
	view := stripANSI(m.View())
	if !strings.Contains(view, "refactor") || !strings.Contains(view, "Restart server now") {
		t.Fatalf("expected busy server prompt with session name:\n%s", view)
	}

	// 2. Pressing 'w' queues server restart-when-idle and arms window reloadWhenIdle.
	_, wCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	if wCmd == nil {
		t.Fatalf("expected 'w' to dispatch server when-idle restart cmd")
	}
	wCmd()
	mu.Lock()
	gotCalls := append([]bool(nil), restartCalls...)
	mu.Unlock()
	if len(gotCalls) != 1 || gotCalls[0] != false {
		t.Fatalf("expected Restart(now=false) on 'w', got %v", gotCalls)
	}
	if !m.reloadWhenIdle || m.ReloadRequest() != nil {
		t.Fatalf("expected reloadWhenIdle=true and no immediate reload")
	}

	// 3. /update while attached server is busy installs, then prompts instead of reloading silently.
	m.reloadWhenIdle = false
	updCmd := submitSlash(m, "/update")
	if updCmd == nil {
		t.Fatal("expected /update command")
	}
	_, followCmd := m.Update(updCmd())
	if followCmd != nil || !m.reloadConfirmPending {
		t.Fatalf("expected busy /update to open confirmation prompt (cmd=%v confirm=%v)", followCmd != nil, m.reloadConfirmPending)
	}
	view = stripANSI(m.View())
	if !strings.Contains(view, "Installed v0.4.13") || !strings.Contains(view, "Restart server now") {
		t.Fatalf("expected installed version in busy server prompt:\n%s", view)
	}

	// 4. Confirming 'y' sets RestartServerNow=true on ReloadRequest.
	_, quitCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if quitCmd == nil {
		t.Fatal("expected 'y' to quit for reload")
	}
	if _, ok := quitCmd().(tea.QuitMsg); !ok {
		t.Fatal("expected tea.QuitMsg")
	}
	req := m.ReloadRequest()
	if req == nil || !req.RestartServerNow || req.ExecutablePath != "/opt/bin/dxh" {
		t.Fatalf("expected RestartServerNow=true after confirming busy /update, got %+v", req)
	}

	// 5. When server is idle, /update reloads immediately without prompting.
	m.reloadReq = nil
	m.pendingReloadVer = ""
	m.pendingReloadPath = ""
	mu.Lock()
	serverWork = ""
	mu.Unlock()
	events <- core.Event{Type: core.EventTurnDone}
	events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if s, _ := mgr.Snapshot(task.ID); s.Task.State == core.StateIdle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("turn never went idle")
		}
	}

	updCmd = submitSlash(m, "/update")
	_, quitCmd = m.Update(updCmd())
	if quitCmd == nil || m.reloadConfirmPending || m.ReloadRequest() == nil || m.ReloadRequest().RestartServerNow {
		t.Fatalf("idle /update should reload directly without forcing RestartServerNow (confirm=%v req=%+v)", m.reloadConfirmPending, m.ReloadRequest())
	}
}
