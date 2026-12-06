package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestSavedNotesCanBePreviewedEditedAndInserted(t *testing.T) {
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
	task, err := mgr.CreateTask("session", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	m := NewModel(mgr)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 32})
	m.inputRunes = []rune("First thought")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	submitSlash(m, "/note Second thought")
	notes := mgr.ListParked()
	if len(notes) != 2 || notes[0].Note != "Second thought" || notes[1].Note != "First thought" {
		t.Fatalf("expected two distinct notes, got %+v", notes)
	}
	id := notes[0].ID

	m.View()
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	m.View() // focusing expands the (collapsed below 140 cols) box on the next frame
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if !m.sidebarFocused || m.sidebarSection != sidebarNotes {
		t.Fatal("expected Tab to focus Notes from the floating Sessions section")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	if m.mode != modeParked || m.parkSubMode != parkSubPreview {
		t.Fatal("expected v to open the note preview")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlJ})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("More detail")})
	assertLayoutFits(t, "edit-note", m.View(), 130, 32)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	edited, ok := mgr.GetParked(id)
	if !ok || edited.Note != "Second thought\nMore detail" || len(mgr.ListParked()) != 2 {
		t.Fatalf("expected editing to save the same note, got %+v", edited)
	}
	file, err := os.ReadFile(edited.FilePath)
	if err != nil || !strings.Contains(string(file), edited.Note) {
		t.Fatalf("expected the Markdown note to contain the edit, got %v", err)
	}
	m.inputRunes = []rune("Existing composer text")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat || string(m.inputRunes) != edited.Note+"\nExisting composer text" {
		t.Fatalf("expected the edited note in the composer, got %q", m.inputRunes)
	}
	if snap, _ := mgr.Snapshot(task.ID); snap.Live || len(snap.Timeline) > 0 ||
		snap.PendingHandoff || len(snap.QueuedPrompts) > 0 || len(mgr.ListParked()) != 2 {
		t.Fatal("inserting a note should only change the composer")
	}
}
