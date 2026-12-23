package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestCtrlXCancelsQueuedOneAtATimeAndStacksAboveInputBox(t *testing.T) {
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

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8)}, nil
	})

	task, err := mgr.CreateTask("queue-ui", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	// Start an active turn so subsequent prompts queue cleanly.
	if err := mgr.SendPrompt(task.ID, "initial running turn"); err != nil {
		t.Fatalf("SendPrompt initial: %v", err)
	}
	for _, msg := range []string{"first follow-up", "second follow-up", "third follow-up"} {
		if err := mgr.SendPrompt(task.ID, msg); err != nil {
			t.Fatalf("SendPrompt(%q): %v", msg, err)
		}
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 30})

	// 1. All 3 queued prompts stack flush up-left directly on top of the composer input box.
	view3 := m.View()
	assertLayoutFits(t, "chat-queued-3-112x30", view3, 112, 30)
	plain3 := stripANSI(view3)
	lines3 := strings.Split(plain3, "\n")
	for _, want := range []string{" ▸ ⏳ #1 first follow-up", " ▸ ⏳ #2 second follow-up", " ▸ ⏳ #3 third follow-up"} {
		if !strings.Contains(plain3, want) {
			t.Fatalf("expected %q in chat view:\n%s", want, plain3)
		}
	}
	// Verify the stacked rows sit directly above composerTopRule (m.chatComposerTopY).
	if m.chatComposerTopY < 3 {
		t.Fatalf("unexpected chatComposerTopY=%d", m.chatComposerTopY)
	}
	if !strings.HasPrefix(lines3[m.chatComposerTopY-3], " ▸ ⏳ #1 first follow-up") ||
		!strings.HasPrefix(lines3[m.chatComposerTopY-2], " ▸ ⏳ #2 second follow-up") ||
		!strings.HasPrefix(lines3[m.chatComposerTopY-1], " ▸ ⏳ #3 third follow-up") {
		t.Fatalf("expected queued stack flush directly above composerTopRule (row %d), got:\n%s\n%s\n%s",
			m.chatComposerTopY, lines3[m.chatComposerTopY-3], lines3[m.chatComposerTopY-2], lines3[m.chatComposerTopY-1])
	}

	// Narrow terminal sanity check.
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 22})
	assertLayoutFits(t, "chat-queued-3-60x22", m.View(), 60, 22)
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 30})

	// 2. First Ctrl+X cancels only #3 (third follow-up), leaving #1 and #2 stacked on top of the input box.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	snap, _ := mgr.Snapshot(task.ID)
	if len(snap.QueuedPrompts) != 2 || snap.QueuedPrompts[0] != "first follow-up" || snap.QueuedPrompts[1] != "second follow-up" {
		t.Fatalf("expected 2 remaining queued prompts after first Ctrl+X, got %+v", snap.QueuedPrompts)
	}
	if !strings.Contains(m.toast, "third follow-up") || !strings.Contains(m.toast, "2 left") {
		t.Fatalf("unexpected toast after first Ctrl+X: %q", m.toast)
	}
	plain2 := stripANSI(m.View())
	if !strings.Contains(plain2, " ▸ ⏳ #1 first follow-up") || !strings.Contains(plain2, " ▸ ⏳ #2 second follow-up") || strings.Contains(plain2, "#3 third follow-up") {
		t.Fatalf("expected #1 and #2 stacked after cancelling #3:\n%s", plain2)
	}

	// 3. Second Ctrl+X cancels #2 (second follow-up), leaving single-item strip.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	snap, _ = mgr.Snapshot(task.ID)
	if len(snap.QueuedPrompts) != 1 || snap.QueuedPrompts[0] != "first follow-up" {
		t.Fatalf("expected 1 remaining queued prompt after second Ctrl+X, got %+v", snap.QueuedPrompts)
	}
	if !strings.Contains(m.toast, "second follow-up") || !strings.Contains(m.toast, "1 left") {
		t.Fatalf("unexpected toast after second Ctrl+X: %q", m.toast)
	}
	plain1 := stripANSI(m.View())
	if !strings.Contains(plain1, " ▸ ⏳ first follow-up") {
		t.Fatalf("expected compact single-item queued strip:\n%s", plain1)
	}

	// 4. Third Ctrl+X cancels #1 (first follow-up).
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	snap, _ = mgr.Snapshot(task.ID)
	if len(snap.QueuedPrompts) != 0 {
		t.Fatalf("expected 0 remaining queued prompts after third Ctrl+X, got %+v", snap.QueuedPrompts)
	}
	if !strings.Contains(m.toast, "first follow-up") {
		t.Fatalf("unexpected toast after third Ctrl+X: %q", m.toast)
	}

}

func TestRenderQueuedLinesOverflowKeepsFirstAndLast(t *testing.T) {
	var prompts []string
	for i := 1; i <= 7; i++ {
		prompts = append(prompts, fmt.Sprintf("queued task number %d", i))
	}
	snap := manager.TaskSnapshot{QueuedPrompts: prompts}
	lines := renderQueuedLines(snap, 100, 5, true) // #1, ellipsis, #5, #6, #7
	if len(lines) != 5 {
		t.Fatalf("expected 5 lines, got %d: %v", len(lines), lines)
	}
	joined := stripANSI(strings.Join(lines, "\n"))
	for _, want := range []string{
		" ▸ ⏳ #1 queued task number 1",
		"… +3 more queued",
		" ▸ ⏳ #5 queued task number 5",
		" ▸ ⏳ #6 queued task number 6",
		" ▸ ⏳ #7 queued task number 7",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in overflow queued lines:\n%s", want, joined)
		}
	}
}

type uncertainQueue struct {
	backend.Backend
	removal error
}

func (q uncertainQueue) QueuedDraft(ref backend.QueueSelection) (backend.QueuedDraft, error) {
	return backend.QueuedDraft{Text: "draft", Attachments: []core.Attachment{{Name: "image.png"}}}, nil
}

func (q uncertainQueue) RemoveQueuedPrompt(ref backend.QueueSelection) error { return q.removal }

func TestEditQueueKeepsDraftOnlyOnAmbiguousRemoval(t *testing.T) {
	snap := manager.TaskSnapshot{QueuedPrompts: []string{"draft"}, QueuedPromptIDs: []string{"q"}}
	for _, tc := range []struct {
		err  error
		keep bool
	}{{backend.ErrUnknownOutcome, true}, {manager.ErrQueueChanged, false}, {backend.ErrOverloaded, false}} {
		m := &Model{mgr: uncertainQueue{removal: tc.err}, activeTaskID: "t"}
		if _, _, ok := m.takeLastQueued(snap, true); ok || !m.toastErr {
			t.Fatalf("missing error for %v", tc.err)
		}
		if (string(m.inputRunes) == "draft") != tc.keep || (len(m.attachments) == 1) != tc.keep {
			t.Fatalf("unexpected draft for %v", tc.err)
		}
	}
}
