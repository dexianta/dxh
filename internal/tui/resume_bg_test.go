package tui

import (
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestStoppedBackgroundWorkSurfacesAfterRestart(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	factory := func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			s.events <- core.Event{Type: core.EventBackground,
				Subagents: []core.SubagentInfo{{ID: "a1b2c3d4e5f6", Role: "Frontend: Power BI semantics map", Status: "running"}}}
			s.events <- core.Event{Type: core.EventTurnDone}
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}}, nil
	}

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	mgr.SetAdapterFactory(factory)
	task, err := mgr.CreateTaskWithOptions("pbi", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "launch helpers"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		s, _ := mgr.Snapshot(task.ID)
		if _, subs := mgr.BackgroundWork(task.ID); subs == 1 && s.Task.State == core.StateIdle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("background agent never registered")
		}
	}
	mgr.Close() // quit / crash (a /reload would pause it for automatic pickup instead)

	mgr2, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New 2: %v", err)
	}
	defer mgr2.Close()
	mgr2.SetAdapterFactory(factory)

	m := newTestModel(mgr2)
	m.mode = modeCatalog
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if !strings.Contains(m.toast, "Restart stopped work in 1 session") {
		t.Fatalf("expected startup toast about stopped work, got %q", m.toast)
	}
	_, _, flat := m.buildCatalog()
	var row *catalogEntry
	for i := range flat {
		if flat[i].TaskID == task.ID {
			row = &flat[i]
		}
	}
	if row == nil || !row.YourTurn || !strings.Contains(row.Summary, "/reload") {
		t.Fatalf("expected the session under YOUR TURN with a /reload hint, got %+v", row)
	}

	// /reload restarts dxh and flags the stopped work for pickup…
	m.mode = modeChat
	m.setActiveTask(task.ID)
	snap, _ := mgr2.Snapshot(task.ID)
	_, cmd := m.executeSlashCommand(snap, "reload", "")
	if cmd == nil || m.ReloadRequest() == nil {
		t.Fatalf("expected /reload to restart dxh")
	}
	if mgr2.PendingAutoResume() != 1 {
		t.Fatalf("expected /reload to flag the stopped work for pickup, got %d", mgr2.PendingAutoResume())
	}
	mgr2.Close()

	// …and once dxh is back, it resumes it by itself, naming the stopped agent's ID.
	var prompts []string
	var mu sync.Mutex
	mgr3, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New 3: %v", err)
	}
	defer mgr3.Close()
	mgr3.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			mu.Lock()
			prompts = append(prompts, text)
			mu.Unlock()
		}}, nil
	})
	mgr3.RecoverInFlightWork() // what main does for the TUI that owns the database
	m3 := newTestModel(mgr3)
	if !strings.Contains(m3.toast, "picking work back up in 1 session") {
		t.Fatalf("expected a startup toast about picking work back up, got %q", m3.toast)
	}
	resume := m3.maybeAutoUpdate(time.Now())
	if resume == nil {
		t.Fatalf("expected the first tick to resume the stopped work")
	}
	m3.Update(resume())
	if !strings.Contains(m3.toast, "Picked back up work in 1 session") {
		t.Fatalf("unexpected toast after pickup: %q", m3.toast)
	}
	if _, ok := mgr3.InterruptedWork(task.ID); ok {
		t.Fatalf("record should be consumed once resumed")
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		got := strings.Join(prompts, "\n")
		mu.Unlock()
		if strings.Contains(got, "a1b2c3d4e5f6") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected the resume prompt to name the stopped agent's ID, got %q", got)
		}
	}
}

// The reported case: a session mid-turn (no background agents) when /reload hits is picked
// back up by itself once dxh is back.
func TestReloadPicksUpPlainRunningTurn(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning} // never finishes
		}}, nil
	})
	task, err := mgr.CreateTaskWithOptions("pixel-art", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "build the astro scenes"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, _ := mgr.Snapshot(task.ID); s.Task.State == core.StateRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("turn never started")
		}
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.startReload(&ReloadRequest{TaskID: task.ID}) // what /reload → y does
	if m.ReloadRequest() == nil {
		t.Fatalf("expected a reload request")
	}
	mgr.Close()

	var prompts []string
	var mu sync.Mutex
	mgr2, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New 2: %v", err)
	}
	defer mgr2.Close()
	mgr2.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			mu.Lock()
			prompts = append(prompts, text)
			mu.Unlock()
		}}, nil
	})
	mgr2.RecoverInFlightWork() // what main does for the TUI that owns the database
	m2 := newTestModel(mgr2)
	if !strings.Contains(m2.toast, "picking work back up in 1 session") {
		t.Fatalf("expected a startup toast about picking work back up, got %q", m2.toast)
	}
	resume := m2.maybeAutoUpdate(time.Now())
	if resume == nil {
		t.Fatalf("expected the first tick to resume the paused turn")
	}
	m2.Update(resume())
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		got := strings.Join(prompts, "\n")
		mu.Unlock()
		if strings.Contains(got, "previous turn was interrupted") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected a resume prompt for the interrupted turn, got %q", got)
		}
	}
}

// A pickup that has to wait (the stopped harness's transcript still settling) is retried on a
// timer, and after ~2 minutes gives up with a /reload hint instead of retrying forever.
func TestReloadPickupRetriesWhileTranscriptSettles(t *testing.T) {
	m := &Model{}
	_, cmd := m.handleReloadResumeDone(reloadResumeDoneMsg{waiting: 1})
	if cmd == nil || m.reloadResumeRetries != 1 {
		t.Fatalf("expected a retry to be scheduled, got cmd=%v retries=%d", cmd != nil, m.reloadResumeRetries)
	}
	m.reloadResumeRetries = reloadResumeMaxRetries
	_, cmd = m.handleReloadResumeDone(reloadResumeDoneMsg{waiting: 1})
	if cmd != nil {
		t.Fatalf("expected no more retries after the limit")
	}
	if !strings.Contains(m.toast, "still look active in another process") || !strings.Contains(m.toast, "/reload to retry") {
		t.Fatalf("expected a give-up toast with a /reload hint, got %q", m.toast)
	}
}
