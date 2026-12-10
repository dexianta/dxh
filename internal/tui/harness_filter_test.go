package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

// TestHarnessFilterIsAlwaysVisible: 1/2/3 hide whole harnesses' sessions, so the filter shows
// in the header even mid-scan and on a narrow window, the All tab says whose sessions it
// counts, the key says what it did, and Esc clears it.
func TestHarnessFilterIsAlwaysVisible(t *testing.T) {
	m := newSearchTestModel(t)
	now := time.Now()
	m.discoverRes.Sessions = []discover.Session{
		{Harness: core.HarnessAgy, SessionID: "a", Title: "agy work", Cwd: "/work/microset", Status: "idle", UpdatedAt: now},
		{Harness: core.HarnessCodex, SessionID: "c", Title: "codex work", Cwd: "/work/microset", Status: "idle", UpdatedAt: now},
		{Harness: core.HarnessClaude, SessionID: "l", Title: "claude work", Cwd: "/work/microset", Status: "idle", UpdatedAt: now},
		{Harness: core.HarnessAgy, SessionID: "d", Title: "dxh work", Cwd: "/work/dxh", Status: "idle", UpdatedAt: now.Add(-time.Minute)},
	}
	m.catalogLoading = true // codex still scanning, as in the report
	key := func(k string) { m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}) }

	footer := func() string {
		for _, ln := range strings.Split(stripANSI(m.View()), "\n") {
			if strings.Contains(ln, "Enter open") {
				return ln
			}
		}
		return ""
	}
	m.width, m.height = 140, 30
	if f := footer(); !strings.Contains(f, "1-3 one tool") || strings.Contains(f, "all tools") {
		t.Fatalf("the footer should say how to show one tool's sessions: %q", f)
	}
	key("1")
	if f := footer(); !strings.Contains(f, "0 all tools") || strings.Contains(f, "one tool") {
		t.Fatalf("while filtered, the footer should say how to show every tool: %q", f)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	for _, width := range []int{140, 70, 32} {
		m.width, m.height = width, 30
		key("1")
		if !strings.Contains(m.toast, "only antigravity") {
			t.Fatalf("1 should say what it filtered to, got toast %q", m.toast)
		}
		view := stripANSI(m.View())
		header := strings.Split(view, "\n")[0]
		if !strings.Contains(header, "▼ antigravity") || !strings.Contains(header, "scanning") && width >= 140 {
			t.Fatalf("%d cols: the filter should show in the header while scanning:\n%s", width, header)
		}
		if !strings.Contains(view, "All (2 agy)") {
			t.Fatalf("%d cols: the All tab should say it counts agy only:\n%s", width, view)
		}
		if strings.Contains(view, "codex work") || strings.Contains(view, "claude work") {
			t.Fatalf("%d cols: the filter should hide the other harnesses:\n%s", width, view)
		}
		m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		if m.catalogFilterH != "" || m.mode != modeCatalog {
			t.Fatalf("Esc should clear the filter and stay in Catalog, got %q mode %v", m.catalogFilterH, m.mode)
		}
		if view := stripANSI(m.View()); strings.Contains(view, "▼") || !strings.Contains(view, "All (4)") || !strings.Contains(view, "claude work") {
			t.Fatalf("%d cols: after Esc every harness should show again:\n%s", width, view)
		}
	}
}
