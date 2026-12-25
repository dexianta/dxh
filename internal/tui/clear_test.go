package tui

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestClearFreshPreservesSessionSettings(t *testing.T) {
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
	mgr.SetParkedDir(filepath.Join(t.TempDir(), "parked"))

	prompts := make(chan string, 2)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{
			h:      h,
			events: make(chan core.Event, 8),
			onSend: func(ad *stubAdapter, text string) {
				prompts <- text
				ad.events <- core.Event{Type: core.EventTextDelta, Text: "Completed"}
				ad.events <- core.Event{Type: core.EventTurnDone}
			},
		}, nil
	})
	expectPrompt := func(want string) {
		t.Helper()
		select {
		case got := <-prompts:
			if core.StripTopicsPromptPrefix(got) != want {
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
	if err := mgr.RenameTask(old.ID, old.Name); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetPermissionMode(old.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SaveNote(old.ID, "saved on the previous session"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SendPrompt(old.ID, "previous prompt"); err != nil {
		t.Fatal(err)
	}
	expectPrompt("previous prompt")
	waitForTaskSnapshot(t, mgr, old.ID, "previous turn complete", func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateIdle && s.LastAssistant == "Completed"
	})

	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(old.ID)
	m.inputRunes = []rune("/clear --fresh")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	fresh, ok := mgr.Snapshot(m.activeTaskID)
	if !ok || m.mode != modeChat || fresh.Task.ID == old.ID {
		t.Fatal("/clear --fresh should switch chat to a new session")
	}
	if fresh.Task.Name != old.Name || fresh.Task.Cwd != old.Cwd || fresh.Task.ActiveHarness != old.ActiveHarness ||
		fresh.Task.Model != old.Model || fresh.Task.Effort != old.Effort || fresh.Task.PermissionMode != core.PermAsk {
		t.Fatalf("fresh conversation lost source settings: %+v", fresh.Task)
	}
	if fresh.Task.ActiveRunID == old.ActiveRunID || len(fresh.Timeline) > 0 ||
		fresh.NativeID != "" || fresh.PendingHandoff {
		t.Fatal("fresh conversation inherited state from the previous one")
	}
	previous, ok := mgr.ArchivedTaskSnapshot(old.ID)
	if !ok || !previous.Task.Archived || !slices.ContainsFunc(previous.Timeline, func(item manager.TimelineItem) bool {
		return item.Kind == "user" && core.StripTopicsPromptPrefix(item.Text) == "previous prompt"
	}) {
		t.Fatalf("previous conversation should be archived with its work: %+v", previous.Timeline)
	}

	m.inputRunes = []rune("first fresh prompt")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	expectPrompt("first fresh prompt")
	if notes := mgr.ListParked(); len(notes) != 1 || notes[0].SourceTaskID != old.ID {
		t.Fatal("the previous session's note should remain available")
	}
}
