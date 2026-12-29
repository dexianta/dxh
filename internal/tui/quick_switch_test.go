package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestQuickSwitchFilterFolderFirstRecentAndFallback(t *testing.T) {
	now := time.Now()
	var entries []catalogEntry
	for i := 0; i < 14; i++ {
		entries = append(entries, catalogEntry{
			SessionKey: fmt.Sprintf("agy:t_%02d", i),
			TaskID:     fmt.Sprintf("t_%02d", i),
			Harness:    core.HarnessAgy,
			Title:      fmt.Sprintf("session %02d", i),
			Cwd:        fmt.Sprintf("/Users/dexian/code/proj%02d", i),
			UpdatedAt:  now.Add(-time.Duration(i+10) * time.Minute),
		})
	}
	entries = append(entries,
		catalogEntry{
			SessionKey: "agy:t_micro_agent",
			TaskID:     "t_micro_agent",
			Harness:    core.HarnessAgy,
			Title:      "agent",
			Cwd:        "/Users/dexian/code/microset",
			UpdatedAt:  now.Add(-1 * time.Minute),
		},
		catalogEntry{
			SessionKey: "claude:t_dxh_ui",
			TaskID:     "t_dxh_ui",
			Harness:    core.HarnessClaude,
			Title:      "UI",
			Cwd:        "/Users/dexian/code/dxh",
			UpdatedAt:  now.Add(-2 * time.Minute),
		},
		catalogEntry{
			SessionKey: "agy:t_dxh_agent",
			TaskID:     "t_dxh_agent",
			Harness:    core.HarnessAgy,
			Title:      "agent helper",
			Cwd:        "/Users/dexian/code/dxh",
			UpdatedAt:  now.Add(-3 * time.Minute),
		},
		catalogEntry{
			SessionKey: "agy:t_mf_ref",
			TaskID:     "t_mf_ref",
			Harness:    core.HarnessAgy,
			Title:      "refactor sheets",
			Cwd:        "/Users/dexian/code/markfile",
			UpdatedAt:  now.Add(-4 * time.Minute),
		},
		catalogEntry{
			SessionKey: "agy:t_ruth",
			TaskID:     "t_ruth",
			Harness:    core.HarnessAgy,
			Title:      "Check Ruth Holiday Access",
			Cwd:        "/Users/dexian/vaca2",
			UpdatedAt:  now.Add(-5 * time.Minute),
		},
	)

	// 1. Empty query returns strictly the 10 most recent sessions, newest first.
	recent, fb := filterQuickSwitchEntries(entries, "", nil, "")
	if fb {
		t.Fatal("empty query should not set fallback")
	}
	if len(recent) != 10 {
		t.Fatalf("expected 10 recent entries on empty query, got %d", len(recent))
	}
	if recent[0].TaskID != "t_micro_agent" || recent[1].TaskID != "t_dxh_ui" {
		t.Fatalf("expected newest sessions first, got %q, %q", recent[0].TaskID, recent[1].TaskID)
	}

	// 2. Single word matches either folder or session name.
	oneWord, _ := filterQuickSwitchEntries(entries, "micro", nil, "")
	if len(oneWord) != 1 || oneWord[0].TaskID != "t_micro_agent" {
		t.Fatalf("expected 'micro' to match microset session, got %+v", oneWord)
	}
	byTitle, _ := filterQuickSwitchEntries(entries, "refactor", nil, "")
	if len(byTitle) != 1 || byTitle[0].TaskID != "t_mf_ref" {
		t.Fatalf("expected 'refactor' to match markfile session title, got %+v", byTitle)
	}

	// 3. Space-separated query: word 1 filters folder, remaining words filter session name.
	folderSession, fb := filterQuickSwitchEntries(entries, "micro agent", nil, "")
	if fb {
		t.Fatal("expected primary folder->session match, not fallback")
	}
	if len(folderSession) != 1 || folderSession[0].TaskID != "t_micro_agent" {
		t.Fatalf("expected 'micro agent' to return only microset/agent (not dxh/agent), got %+v", folderSession)
	}

	dxhUI, fb := filterQuickSwitchEntries(entries, "dxh ui", nil, "")
	if fb || len(dxhUI) != 1 || dxhUI[0].TaskID != "t_dxh_ui" {
		t.Fatalf("expected 'dxh ui' -> t_dxh_ui, got fb=%v %+v", fb, dxhUI)
	}

	// Fuzzy folder + substring session title ("mf ref" -> markfile / refactor sheets).
	mfRef, fb := filterQuickSwitchEntries(entries, "mf ref", nil, "")
	if fb || len(mfRef) != 1 || mfRef[0].TaskID != "t_mf_ref" {
		t.Fatalf("expected fuzzy 'mf ref' -> t_mf_ref, got fb=%v %+v", fb, mfRef)
	}

	// 4. Smart fallback: when word 1 matches no folder, match all words across title + folder.
	fallbackRes, fb := filterQuickSwitchEntries(entries, "ruth holiday", nil, "")
	if !fb || len(fallbackRes) != 1 || fallbackRes[0].TaskID != "t_ruth" {
		t.Fatalf("expected fallback 'ruth holiday' -> t_ruth, got fb=%v %+v", fb, fallbackRes)
	}
}

func TestQuickSwitchCtrlSlashFromChatAndLegacyCtrlUnderscore(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	m := newTestModel(mgr)
	m.width = 120
	m.height = 36

	t1, err := mgr.CreateTask("work", core.HarnessAgy, "/Users/dexian/code/dxh")
	if err != nil {
		t.Fatal(err)
	}
	t2, err := mgr.CreateTask("agent", core.HarnessAgy, "/Users/dexian/code/microset")
	if err != nil {
		t.Fatal(err)
	}

	// Start in Chat mode on t1 (dxh/work).
	m.setActiveTask(t1.ID)
	m.mode = modeChat

	// Legacy terminal Ctrl+/ encoding ("ctrl+_") opens the centered quick-switch popup even from chat!
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlUnderscore})
	if !m.quickSwitch.open {
		t.Fatal("expected ctrl+_ (legacy Ctrl+/) to open quick-switch from chat")
	}
	view := stripANSI(m.View())
	if !strings.Contains(view, "Jump to session") || !strings.Contains(view, "recent 2") {
		t.Fatalf("expected centered popup with 'Jump to session' and 'recent 2', got:\n%s", view)
	}

	// Type "micro agent" and press Enter -> switches straight to t2!
	for _, r := range "micro agent" {
		if r == ' ' {
			m.Update(tea.KeyMsg{Type: tea.KeySpace})
		} else {
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		}
	}
	if len(m.quickSwitch.results) != 1 || m.quickSwitch.results[0].TaskID != t2.ID {
		t.Fatalf("expected 'micro agent' to narrow to %s, got %+v", t2.ID, m.quickSwitch.results)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.quickSwitch.open {
		t.Fatal("expected Enter to close quick-switch")
	}
	if m.activeTaskID != t2.ID || m.mode != modeChat {
		t.Fatalf("expected activeTaskID=%s mode=chat, got %s mode=%v", t2.ID, m.activeTaskID, m.mode)
	}

	// Pressing Ctrl+/ ("ctrl+_") opens again and Esc closes without changing active session.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlUnderscore})
	if !m.quickSwitch.open {
		t.Fatal("expected popup to reopen")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.quickSwitch.open || m.activeTaskID != t2.ID {
		t.Fatalf("expected Esc to close popup cleanly, open=%v active=%s", m.quickSwitch.open, m.activeTaskID)
	}
}
