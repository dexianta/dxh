package tui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestThemeCommandLivePreviewCancelAndPersistence(t *testing.T) {
	defer ApplyTheme("midnight")

	dbPath := filepath.Join(t.TempDir(), "theme.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	mgr, err := manager.New(st, "")
	if err != nil {
		st.Close()
		t.Fatalf("manager.New: %v", err)
	}

	task, err := mgr.CreateTask("theme-demo", core.HarnessAgy, t.TempDir())
	if err != nil {
		mgr.Close()
		st.Close()
		t.Fatalf("CreateTask: %v", err)
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 28})

	if ActiveThemeID() != "midnight" {
		t.Fatalf("expected default theme 'midnight', got %q", ActiveThemeID())
	}

	// 1. Bare /theme opens the inline Theme drawer with live preview and fits both wide and narrow layouts.
	m.inputRunes = []rune("/theme")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeTheme {
		t.Fatalf("expected /theme to enter modeTheme, got %v", m.mode)
	}

	wideView := m.View()
	assertLayoutFits(t, "chat-theme-112x28", wideView, 112, 28)
	plain := stripANSI(wideView)
	for _, want := range []string{"Theme", "Midnight", "Tokyo Night", "Synthwave", "Catppuccin", "Ember", "Emerald"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in /theme drawer:\n%s", want, plain)
		}
	}

	// Narrow layout sanity check.
	m.Update(tea.WindowSizeMsg{Width: 64, Height: 24})
	assertLayoutFits(t, "chat-theme-64x24", m.View(), 64, 24)
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 28})

	// 2. Pressing Down live-previews Tokyo Night immediately, and Esc reverts cleanly back to Midnight.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if ActiveThemeID() != "tokyo" {
		t.Fatalf("expected Down to live-preview 'tokyo', got %q", ActiveThemeID())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat || ActiveThemeID() != "midnight" {
		t.Fatalf("expected Esc to return to modeChat and revert theme to 'midnight', got mode=%v theme=%q", m.mode, ActiveThemeID())
	}

	// 3. Re-opening and selecting Synthwave + Enter saves it to SQLite.
	m.openThemePanel("")
	m.Update(tea.KeyMsg{Type: tea.KeyDown}) // tokyo
	m.Update(tea.KeyMsg{Type: tea.KeyDown}) // synthwave
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat || ActiveThemeID() != "synthwave" {
		t.Fatalf("expected Enter to confirm 'synthwave', got mode=%v theme=%q", m.mode, ActiveThemeID())
	}
	if mgr.Theme() != "synthwave" {
		t.Fatalf("expected manager.Theme() == 'synthwave', got %q", mgr.Theme())
	}

	// 4. Direct `/theme ember` applies immediately without opening the drawer.
	m.inputRunes = []rune("/theme ember")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat || ActiveThemeID() != "ember" || mgr.Theme() != "ember" {
		t.Fatalf("expected '/theme ember' to apply immediately, got mode=%v active=%q saved=%q", m.mode, ActiveThemeID(), mgr.Theme())
	}

	// 5. Catalog Shift+T opens the inline theme picker too.
	m.mode = modeCatalog
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'T'}})
	if m.mode != modeTheme {
		t.Fatalf("expected 'T' in Catalog to open modeTheme, got %v", m.mode)
	}
	assertLayoutFits(t, "catalog-theme-112x28", m.View(), 112, 28)
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// 6. Persisted theme reloads automatically across manager/TUI restarts.
	mgr.Close()
	st.Close()

	// Reset active theme in-memory to verify reload reads from SQLite.
	ApplyTheme("midnight")

	st2, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer st2.Close()
	mgr2, err := manager.New(st2, "")
	if err != nil {
		t.Fatalf("manager.New 2: %v", err)
	}
	defer mgr2.Close()

	_ = newTestModel(mgr2)
	if ActiveThemeID() != "ember" {
		t.Fatalf("expected persisted theme 'ember' restored on restart, got %q", ActiveThemeID())
	}
}
