package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// uxCatalogModel builds a Catalog over an in-memory store with discovered sessions in
// every attention state: approval-free question, unread, error, working, pinned and idle.
func uxCatalogModel(t *testing.T, width, height int) *Model {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	t.Cleanup(mgr.Close)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8)}, nil
	})
	m := NewModel(mgr)
	now := time.Now()
	m.Update(discoverDoneMsg{res: discover.Result{Sessions: []discover.Session{
		{Harness: core.HarnessClaude, SessionID: "unread", Title: "Refactor the authentication middleware and token refresh flow", Cwd: "/work/project-with-a-long-name-alpha", Status: "idle", UpdatedAt: now.Add(-5 * time.Minute)},
		{Harness: core.HarnessCodex, SessionID: "pinned", Title: "Pinned design review", Cwd: "/work/project-with-a-long-name-beta", Status: "idle", UpdatedAt: now.Add(-50 * time.Hour)},
		{Harness: core.HarnessClaude, SessionID: "question", Title: "Asked a question", Cwd: "/work/project-with-a-long-name-alpha", Status: "idle", NeedsReply: true, UpdatedAt: now.Add(-10 * time.Minute)},
		{Harness: core.HarnessAgy, SessionID: "working", Title: "Running build", Cwd: "/work/dxh", Status: "running", UpdatedAt: now.Add(-1 * time.Minute)},
		{Harness: core.HarnessClaude, SessionID: "failed", Title: "Failed migration", Cwd: "/work/dxh", Status: "error", UpdatedAt: now.Add(-20 * time.Minute)},
		{Harness: core.HarnessCodex, SessionID: "idle", Title: "Old idle", Cwd: "/work/dxh", Status: "idle", UpdatedAt: now.Add(-30 * time.Hour)},
	}}})
	mgr.ToggleSessionPin("codex:pinned")
	m.catalogFolder = ""
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m.catalogFolder = ""
	return m
}

func TestSpinnerFramesAvoidSeparatorDot(t *testing.T) {
	for _, f := range spinnerFrames {
		if f == "·" || strings.Contains(f, "·") {
			t.Fatalf("spinner frame %q collides with the · separator", f)
		}
	}
}

func TestTruncateMiddleKeepsHeadAndTail(t *testing.T) {
	a := truncateMiddle("project-with-a-long-name-alpha", 18)
	b := truncateMiddle("project-with-a-long-name-beta", 18)
	if lipgloss.Width(a) != 18 || lipgloss.Width(b) > 18 {
		t.Fatalf("widths: %q=%d %q=%d", a, lipgloss.Width(a), b, lipgloss.Width(b))
	}
	if a == b || !strings.HasSuffix(a, "alpha") || !strings.HasSuffix(b, "beta") || !strings.HasPrefix(a, "project") {
		t.Fatalf("middle truncation lost distinguishing tail: %q vs %q", a, b)
	}
	if got := truncateMiddle("short", 18); got != "short" {
		t.Fatalf("short label changed: %q", got)
	}
	if got := truncateMiddle("日本語のプロジェクト名前", 9); lipgloss.Width(got) > 9 {
		t.Fatalf("wide runes overflow: %q (%d)", got, lipgloss.Width(got))
	}
}

func TestCatalogFolderTabsTruncateInTheMiddle(t *testing.T) {
	m := uxCatalogModel(t, 160, 30)
	view := stripANSI(m.View())
	if !strings.Contains(view, "alpha") || !strings.Contains(view, "beta") {
		t.Fatalf("similar folder tabs should stay distinguishable:\n%s", strings.SplitN(view, "\n", 3)[1])
	}
}

func TestCatalogTitlesGetFlexibleWidthOnWideTerminals(t *testing.T) {
	m := uxCatalogModel(t, 200, 40)
	view := stripANSI(m.View())
	if !strings.Contains(view, "Refactor the authentication middleware and") {
		t.Fatalf("expected a long title to use the wide row instead of ~30 cells:\n%s", view)
	}
	assertLayoutFits(t, "catalog 200x40", m.View(), 200, 40)
}
