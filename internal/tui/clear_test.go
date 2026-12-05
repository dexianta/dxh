package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestClearOpensFreshConversation(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	prompts := make(chan string, 2)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{
			h:      h,
			events: make(chan core.Event, 8),
			onSend: func(_ *stubAdapter, text string) { prompts <- text },
		}, nil
	})
	expectPrompt := func(want string) {
		t.Helper()
		select {
		case got := <-prompts:
			if got != want {
				t.Fatalf("harness received %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("harness did not receive %q", want)
		}
	}

	old, err := mgr.CreateTaskWithOptions("ongoing work", core.HarnessClaude, t.TempDir(), "sonnet", "high")
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetPermissionMode(old.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	mgr.SaveDraft(old.ID, "saved on the previous session")
	if err := mgr.SendPrompt(old.ID, "previous prompt"); err != nil {
		t.Fatal(err)
	}
	expectPrompt("previous prompt")

	m := NewModel(mgr)
	m.mode = modeChat
	m.setActiveTask(old.ID)
	m.inputRunes = []rune("/clear")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	fresh, ok := mgr.Snapshot(m.activeTaskID)
	if !ok || m.mode != modeChat || fresh.Task.ID == old.ID {
		t.Fatal("/clear should switch chat to a new session")
	}
	if fresh.Task.Cwd != old.Cwd || fresh.Task.ActiveHarness != old.ActiveHarness ||
		fresh.Task.Model != old.Model || fresh.Task.Effort != old.Effort || fresh.Task.PermissionMode != core.PermAsk {
		t.Fatalf("fresh conversation lost source settings: %+v", fresh.Task)
	}
	if fresh.Task.ActiveRunID == old.ActiveRunID || len(fresh.Timeline) > 0 ||
		fresh.NativeID != "" || fresh.PendingHandoff || fresh.Draft != "" {
		t.Fatal("fresh conversation inherited state from the previous one")
	}
	if previous, ok := mgr.Snapshot(old.ID); !ok || !previous.Live ||
		previous.LastUser != "previous prompt" || previous.Draft != "saved on the previous session" {
		t.Fatal("previous conversation should remain available with its work and draft")
	}

	m.inputRunes = []rune("first fresh prompt")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	expectPrompt("first fresh prompt")
}
