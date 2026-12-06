package tui

import (
	"fmt"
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
		{Harness: core.HarnessClaude, SessionID: "migration", Title: "Migration finished", Cwd: "/work/dxh", Status: "idle", UpdatedAt: now.Add(-20 * time.Minute)},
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

func TestInboxGlyphPriority(t *testing.T) {
	base := catalogEntry{Status: core.StateIdle}
	cases := []struct {
		name string
		e    catalogEntry
		want attention
	}{
		{"error beats everything", catalogEntry{Failed: true, Status: core.StateError, Unread: true, Pinned: true}, attnError},
		{"approval beats question/unread/pin", catalogEntry{Status: core.StateNeedsInput, NeedsReply: true, Unread: true, Pinned: true}, attnApproval},
		{"question beats unread/pin", catalogEntry{NeedsReply: true, Unread: true, Pinned: true}, attnQuestion},
		{"unread beats pin", catalogEntry{Unread: true, Pinned: true}, attnUnread},
		{"pin alone", catalogEntry{Pinned: true}, attnPinned},
		{"idle", base, attnNone},
	}
	for _, c := range cases {
		if got := entryAttention(c.e); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
	// Only approval / question / error block (YOUR TURN); pins and unread do not.
	for a, want := range map[attention]bool{attnError: true, attnApproval: true, attnQuestion: true, attnUnread: false, attnPinned: false, attnNone: false} {
		if a.blocked() != want {
			t.Errorf("attention %v blocked()=%v want %v", a, a.blocked(), want)
		}
	}
	// Each attention state has its own glyph and a distinct style (not amber-only).
	seenGlyph := map[string]bool{}
	seenStyle := map[string]attention{}
	for _, a := range []attention{attnError, attnApproval, attnQuestion, attnUnread, attnPinned} {
		g, st := attentionGlyph(a)
		if seenGlyph[g] {
			t.Errorf("glyph %q reused", g)
		}
		seenGlyph[g] = true
		key := fmt.Sprint(st.GetForeground(), st.GetBold())
		if prev, dup := seenStyle[key]; dup {
			t.Errorf("attention %v renders identically to %v", a, prev)
		}
		seenStyle[key] = a
	}
}

func TestInboxSplitsBlockedFromUnreadAndPinned(t *testing.T) {
	m := uxCatalogModel(t, 120, 30)
	_, groups, _ := m.buildCatalog()
	kinds := map[string][]string{}
	for _, g := range groups {
		for _, e := range g.Entries {
			kinds[g.Kind] = append(kinds[g.Kind], e.Title)
		}
	}
	if got := kinds["your_turn"]; len(got) != 1 || got[0] != "Asked a question" {
		t.Fatalf("YOUR TURN should only hold the blocked question, got %v", got)
	}
	if got := kinds["unread"]; len(got) != 2 || !strings.HasPrefix(got[0], "Refactor") {
		t.Fatalf("UNREAD should hold the finished-unseen session, got %v", got)
	}
	if got := kinds["recent"]; len(got) == 0 || got[0] != "Pinned design review" {
		t.Fatalf("pinned session should rank first in RECENT, got %v", got)
	}
	view := stripANSI(m.View())
	if !strings.Contains(view, "▲ 1 your turn") || !strings.Contains(view, "● 2 unread") {
		t.Fatalf("header should count blocked and unread separately:\n%s", strings.SplitN(view, "\n", 2)[0])
	}
}

func TestInboxUnseenErrorIsYourTurnUntilSeen(t *testing.T) {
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
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			s.events <- core.Event{Type: core.EventError, Text: "boom"}
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateError}
		}}, nil
	})
	task, _ := mgr.CreateTask("broken", core.HarnessClaude, t.TempDir())
	if err := mgr.SendPrompt(task.ID, "go"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, _ := mgr.Snapshot(task.ID); s.Task.State == core.StateError {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task never errored")
		}
	}
	m := NewModel(mgr)
	m.Update(discoverDoneMsg{})
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	findGroup := func() (string, catalogEntry) {
		_, groups, _ := m.buildCatalog()
		for _, g := range groups {
			for _, e := range g.Entries {
				if e.TaskID == task.ID {
					return g.Kind, e
				}
			}
		}
		return "", catalogEntry{}
	}
	if kind, e := findGroup(); kind != "your_turn" || !e.Failed || entryAttention(e) != attnError {
		t.Fatalf("unseen error should be YOUR TURN with ✗, got kind=%q failed=%v", kind, e.Failed)
	}
	if !strings.Contains(stripANSI(m.View()), "✗ broken") {
		t.Fatalf("error row should show ✗ (not ●):\n%s", stripANSI(m.View()))
	}
	m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	if kind, e := findGroup(); kind == "your_turn" || e.Failed {
		t.Fatalf("seen error should leave YOUR TURN, got kind=%q failed=%v", kind, e.Failed)
	}
	if !strings.Contains(stripANSI(m.View()), "✗ broken") {
		t.Fatalf("seen error keeps its ✗ marker:\n%s", stripANSI(m.View()))
	}
}
