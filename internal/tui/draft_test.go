package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestDraftModePerSessionSaveReviewAndIsolation(t *testing.T) {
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

	dir := t.TempDir()
	taskA, err := mgr.CreateTask("session-a", core.HarnessAgy, dir)
	if err != nil {
		t.Fatalf("CreateTask A: %v", err)
	}
	taskB, err := mgr.CreateTask("session-b", core.HarnessCodex, dir)
	if err != nil {
		t.Fatalf("CreateTask B: %v", err)
	}

	// Start a live turn on session A so we prove Draft Mode NEVER queues or sends!
	if err := mgr.SendPrompt(taskA.ID, "initial work"); err != nil {
		t.Fatalf("SendPrompt A: %v", err)
	}

	m := NewModel(mgr)
	m.mode = modeChat
	m.setActiveTask(taskA.ID)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})

	// 1. Ctrl+S on empty composer toggles Draft Mode ON; composer renders amber `✎ DRAFT ›`.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if !m.draftMode {
		t.Fatalf("expected Ctrl+S on empty composer to enable draftMode")
	}
	draftOnView := m.View()
	assertLayoutFits(t, "chat-draft-mode-100x28", draftOnView, 100, 28)
	if !strings.Contains(stripANSI(draftOnView), "✎ DRAFT ›") {
		t.Fatalf("expected ✎ DRAFT › caret in Draft Mode:\n%s", stripANSI(draftOnView))
	}

	// 2. Typing + Enter in Draft Mode saves draft to SQLite WITHOUT queuing or sending!
	for _, r := range []rune("review error handling before merge") {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.draftMode {
		t.Fatalf("expected Draft Mode to turn off after saving draft")
	}
	snapA, _ := mgr.Snapshot(taskA.ID)
	if snapA.Draft != "review error handling before merge" {
		t.Fatalf("expected saved draft on session A, got %q", snapA.Draft)
	}
	if len(snapA.QueuedPrompts) != 0 {
		t.Fatalf("Draft Mode Enter must NOT queue prompt, got queued=%+v", snapA.QueuedPrompts)
	}

	// 3. Saved draft strip appears above composer in Chat AND inside the top-right floating window!
	chatView := m.View()
	assertLayoutFits(t, "chat-saved-draft-100x28", chatView, 100, 28)
	plainChat := stripANSI(chatView)
	if !strings.Contains(plainChat, "✎ Draft: review error handling") {
		t.Fatalf("expected saved draft bar in Chat:\n%s", plainChat)
	}
	if !strings.Contains(plainChat, "├─ ✎ Draft") {
		t.Fatalf("expected ✎ Draft section inside top-right floating window:\n%s", plainChat)
	}
	if m.draftLineY < 0 || m.draftFloatEndY < m.draftFloatTopY {
		t.Fatalf("expected draftLineY (%d) and draftFloatTopY..EndY (%d..%d) recorded", m.draftLineY, m.draftFloatTopY, m.draftFloatEndY)
	}

	// Verify Catalog displays the saved draft preview too.
	m.mode = modeCatalog
	catView := m.View()
	assertLayoutFits(t, "catalog-saved-draft-100x28", catView, 100, 28)
	if !strings.Contains(stripANSI(catView), "✎ Draft: review error handling") {
		t.Fatalf("expected saved draft indicator in Catalog:\n%s", stripANSI(catView))
	}
	m.mode = modeChat
	_ = m.View()

	// 4. Clicking inside the top-right floating window's `✎ Draft` section pulls the draft into the composer!
	m.Update(tea.MouseMsg{X: m.sidebarX + 2, Y: m.draftFloatTopY + 1, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if string(m.inputRunes) != "review error handling before merge" || m.draftMode {
		t.Fatalf("expected floating draft click to load draft for review, got runes=%q draftMode=%v", string(m.inputRunes), m.draftMode)
	}
	// Save it back and also verify clicking the bottom `✎ Draft:` strip works identically.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	_ = m.View()
	m.Update(tea.MouseMsg{X: 12, Y: m.draftLineY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if string(m.inputRunes) != "review error handling before merge" || m.draftMode {
		t.Fatalf("expected draft bar click to load draft for review, got runes=%q draftMode=%v", string(m.inputRunes), m.draftMode)
	}

	// 5. Switching to Session B isolates Session A's composer text (zero cross-session bleed!).
	m.setActiveTask(taskB.ID)
	if len(m.inputRunes) != 0 {
		t.Fatalf("expected clean empty composer on Session B, got %q", string(m.inputRunes))
	}
	// Save a draft directly via `/draft` on Session B.
	m.inputRunes = []rune("/draft check codex benchmarks")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if got := mgr.Draft(taskB.ID); got != "check codex benchmarks" {
		t.Fatalf("expected /draft command to save draft on Session B, got %q", got)
	}

	// Switching back to Session A restores Session A's in-progress composer text!
	m.setActiveTask(taskA.ID)
	if string(m.inputRunes) != "review error handling before merge" {
		t.Fatalf("expected Session A composer restored on switch back, got %q", string(m.inputRunes))
	}

	// Ctrl+S while composer has text saves it back as draft cleanly.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if len(m.inputRunes) != 0 || mgr.Draft(taskA.ID) != "review error handling before merge" {
		t.Fatalf("expected Ctrl+S to stash composer into draft, runes=%q draft=%q", string(m.inputRunes), mgr.Draft(taskA.ID))
	}

	// Ctrl+X clears saved draft when no attachments or queued prompts exist.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	if mgr.Draft(taskA.ID) != "" {
		t.Fatalf("expected Ctrl+X to clear saved draft, got %q", mgr.Draft(taskA.ID))
	}

	// Narrow width sanity check while Draft Mode is active.
	m.draftMode = true
	m.Update(tea.WindowSizeMsg{Width: 56, Height: 20})
	assertLayoutFits(t, "chat-draft-mode-narrow-56x20", m.View(), 56, 20)
}

func TestFloatingSidebarDraftKeyboardNavigation(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	cwd := t.TempDir()
	if err := st.SaveParkedItem(core.ParkedItem{ID: "note-1", Kind: "note", Title: "Follow up", Cwd: cwd}); err != nil {
		t.Fatal(err)
	}
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	task, err := mgr.CreateTask("session", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatal(err)
	}

	m := NewModel(mgr)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 30})
	const draft = "Review the release notes"
	m.inputRunes = []rune("/draft " + draft)
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	press := func(key tea.KeyType, want sidebarSection) {
		t.Helper()
		m.View()
		m.Update(tea.KeyMsg{Type: key})
		if !m.sidebarFocused || m.sidebarSection != want {
			t.Fatalf("%v: focused=%v, section=%d, want section=%d", key, m.sidebarFocused, m.sidebarSection, want)
		}
	}
	press(tea.KeyRight, sidebarSessions)
	press(tea.KeyTab, sidebarDraft)
	view := m.View()
	assertLayoutFits(t, "chat-focused-floating-draft", view, 130, 30)
	if !strings.Contains(stripANSI(view), "✎ Draft · ↵ edit") {
		t.Fatal("focused Draft section should show the Enter shortcut")
	}
	press(tea.KeyTab, sidebarNotes)
	press(tea.KeyTab, sidebarSessions)
	press(tea.KeyShiftTab, sidebarNotes)
	press(tea.KeyShiftTab, sidebarDraft)
	press(tea.KeyShiftTab, sidebarSessions)
	press(tea.KeyDown, sidebarDraft)
	press(tea.KeyDown, sidebarNotes)
	press(tea.KeyUp, sidebarDraft)

	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.sidebarFocused || string(m.inputRunes) != draft || m.draftMode {
		t.Fatalf("Enter should return focus to the composer and open the draft for review, got %q", m.inputRunes)
	}
	if snap, _ := mgr.Snapshot(task.ID); snap.LastUser != "" || len(snap.QueuedPrompts) > 0 {
		t.Fatal("opening a draft should leave the session and queue untouched")
	}

	m.inputRunes, m.inputPos = nil, 0
	press(tea.KeyRight, sidebarSessions)
	press(tea.KeyTab, sidebarNotes)
}
