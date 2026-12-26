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
	m := newTestModel(mgr)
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

func TestCatalogMultilineActivityKeepsFolderBarVisible(t *testing.T) {
	m := uxCatalogModel(t, 150, 25)
	m.catalogFolder = "/work/microset"
	now := time.Now()
	m.discoverRes.Sessions = []discover.Session{
		{Harness: core.HarnessClaude, SessionID: "working", Title: "Build", Cwd: m.catalogFolder,
			Status: "running", Summary: "Bg · cat <<'EOF'\nimport sys\nEOF", UpdatedAt: now},
		{Harness: core.HarnessCodex, SessionID: "approval", Title: "Approval", Cwd: m.catalogFolder,
			Status: "needs_input", Summary: "Allow command\nAfter review", UpdatedAt: now},
	}
	view := m.View()
	assertLayoutFits(t, "Catalog with multiline activity", view, m.width, m.height)
	lines := strings.Split(stripANSI(view), "\n")
	if !strings.Contains(lines[1], "microset") || !strings.Contains(stripANSI(view), "cat <<'EOF' import sys EOF") {
		t.Fatal("expected the folder bar and a single-line command preview")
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
	// Whatever asks for the user looks alike; every other state has a shape and colour of its own.
	useTrueColor(t)
	if attentionIcon(attnApproval, nil) != attentionIcon(attnQuestion, nil) {
		t.Error("an approval and a question should share the needs-you icon")
	}
	shapes, icons := map[string]bool{}, map[string]bool{}
	states := []attention{attnError, attnApproval, attnStopped, attnUnread, attnPinned, attnNone}
	for _, a := range states {
		icon := attentionIcon(a, nil)
		shapes[stripANSI(icon)], icons[icon] = true, true
	}
	if len(shapes) != len(states) || len(icons) != len(states) {
		t.Errorf("%d states have %d shapes and %d icons", len(states), len(shapes), len(icons))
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
	if got := kinds["unread"]; len(got) != 2 || !strings.HasPrefix(got[0], "Refactor") || got[1] != "Migration finished" {
		t.Fatalf("UNREAD should hold both finished sessions newest first, got %v", got)
	}
	if got := kinds["recent"]; len(got) == 0 || got[0] != "Pinned design review" {
		t.Fatalf("pinned session should rank first in RECENT, got %v", got)
	}
	view := stripANSI(m.View())
	if !strings.Contains(view, "⣠⣄ 1 needs you") || !strings.Contains(view, "⣿⣿ 2 unread") {
		t.Fatalf("header should count blocked and unread separately:\n%s", strings.SplitN(view, "\n", 2)[0])
	}
}

func TestCatalogSessionOrderIgnoresActivity(t *testing.T) {
	m := newSearchTestModel(t)
	now := time.Now()
	// WORKING stays in stable name order while streaming; RECENT/UNREAD/NEEDS YOU order by time.
	var workingEntries []catalogEntry
	for _, row := range []struct{ key, name string }{
		{"z", "Zulu"}, {"b", "alpha"}, {"p", "Pinned"}, {"a", "ALPHA"},
	} {
		workingEntries = append(workingEntries, catalogEntry{
			Working:    true,
			SessionKey: row.key,
			Title:      row.name,
			Pinned:     row.key == "p",
			Harness:    core.HarnessCodex,
			Cwd:        "/work/app",
		})
	}
	for idx, mode := range catalogGroupOrder {
		m.catalogGroupIdx = idx
		for tick := range workingEntries {
			workingEntries[tick].UpdatedAt = now.Add(time.Duration(tick) * time.Second)
			_, groups, _ := m.buildCatalogFrom(workingEntries)
			var keys []string
			for _, e := range groups[0].Entries {
				keys = append(keys, e.SessionKey)
			}
			if got := strings.Join(keys, ","); got != "p,a,b,z" {
				t.Fatalf("%s/%s tick %d: want pin first then name and identity, got %s", mode, groups[0].Kind, tick, got)
			}
		}
	}

	// RECENT orders pinned first, then newest updated_at first (not alphabetical).
	m.catalogGroupIdx = 0
	recentEntries := []catalogEntry{
		{SessionKey: "a", Title: "Alpha old", Harness: core.HarnessCodex, Cwd: "/work/app", UpdatedAt: now.Add(-10 * time.Minute)},
		{SessionKey: "z", Title: "Zulu newest", Harness: core.HarnessCodex, Cwd: "/work/app", UpdatedAt: now.Add(-1 * time.Minute)},
		{SessionKey: "p", Title: "Pinned oldest", Pinned: true, Harness: core.HarnessCodex, Cwd: "/work/app", UpdatedAt: now.Add(-30 * time.Minute)},
		{SessionKey: "m", Title: "Mid", Harness: core.HarnessCodex, Cwd: "/work/app", UpdatedAt: now.Add(-5 * time.Minute)},
	}
	_, groups, _ := m.buildCatalogFrom(recentEntries)
	var keys []string
	for _, e := range groups[0].Entries {
		keys = append(keys, e.SessionKey)
	}
	if got := strings.Join(keys, ","); got != "p,z,m,a" {
		t.Fatalf("RECENT: want pinned then newest first, got %s", got)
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
	m := newTestModel(mgr)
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
	if !strings.Contains(stripANSI(m.View()), "⡱⢎ broken") {
		t.Fatalf("error row should show the error icon:\n%s", stripANSI(m.View()))
	}
	if _, e := findGroup(); !m.mgr.ToggleSessionPin(e.SessionKey) {
		t.Fatalf("could not pin the failed task")
	}
	m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	if kind, e := findGroup(); kind == "your_turn" || e.Failed {
		t.Fatalf("seen error should leave YOUR TURN, got kind=%q failed=%v", kind, e.Failed)
	}
	if !strings.Contains(stripANSI(m.View()), "⡱⢎ 📌 broken") {
		t.Fatalf("a seen, pinned error keeps its error icon plus the 📌 marker:\n%s", stripANSI(m.View()))
	}
}

func TestErrorToastStyleDurationAndHistory(t *testing.T) {
	m := uxCatalogModel(t, 100, 24)
	m.setToast("📌 Pinned: x")
	if m.toastErr || time.Until(m.toastUntil) > toastInfoDuration {
		t.Fatalf("info toast should be short and non-error")
	}
	before := time.Now()
	m.setErrorToast("Open error: boom")
	if !m.toastErr || m.toastUntil.Sub(before) < 8*time.Second {
		t.Fatalf("error toast must be flagged and last >= 8s (got %v)", m.toastUntil.Sub(before))
	}
	line := m.renderToastLine(100)
	if !strings.Contains(stripANSI(line), "✗ Open error: boom") {
		t.Fatalf("error toast should carry a ✗ marker: %q", stripANSI(line))
	}
	if styleErrBadge.GetForeground() == styleWarnBadge.GetForeground() {
		t.Fatalf("error and info toasts must not share a colour")
	}
	// A later info toast resets the error flag.
	m.setToast("Marked seen")
	if m.toastErr {
		t.Fatalf("info toast after an error must clear the error flag")
	}
	if n := len(m.toastLog); n != 3 || !m.toastLog[1].Err || m.toastLog[2].Text != "Marked seen" {
		t.Fatalf("toast history should keep all three in order, got %+v", m.toastLog)
	}
	for i := 0; i < toastHistoryMax+10; i++ {
		m.setToast(fmt.Sprintf("t%d", i))
	}
	if len(m.toastLog) != toastHistoryMax {
		t.Fatalf("toast history should be capped at %d, got %d", toastHistoryMax, len(m.toastLog))
	}
}

func TestCatalogHeaderKeepsYourTurnCountWhenNarrow(t *testing.T) {
	for _, w := range []int{100, 60, 44, 34} {
		m := uxCatalogModel(t, w, 20)
		m.catalogFilterH = ""
		view := m.View()
		head := stripANSI(strings.SplitN(view, "\n", 2)[0])
		if !strings.Contains(head, "⣠⣄") || !strings.Contains(head, "1") {
			t.Fatalf("width %d: header dropped the your-turn count: %q", w, head)
		}
		if lipgloss.Width(strings.SplitN(view, "\n", 2)[0]) > w {
			t.Fatalf("width %d: header overflows: %q", w, head)
		}
		assertLayoutFits(t, fmt.Sprintf("catalog %dx20", w), view, w, 20)
	}
	m := uxCatalogModel(t, 100, 20)
	if head := stripANSI(strings.SplitN(m.View(), "\n", 2)[0]); !strings.Contains(head, "⣠⣄ 1 needs you") || !strings.Contains(head, "by:inbox") {
		t.Fatalf("wide header should keep full labels: %q", head)
	}
}

func TestCatalogFirstRunWelcome(t *testing.T) {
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
	m := newTestModel(mgr)
	m.Update(discoverDoneMsg{})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	view := stripANSI(m.View())
	if !strings.Contains(view, "Welcome to dxh") || !strings.Contains(view, "start a new session") {
		t.Fatalf("empty Catalog should show a first-run welcome:\n%s", view)
	}
	assertLayoutFits(t, "welcome 80x24", m.View(), 80, 24)
	// The real startup scan is limited to 3 days and always offers a generic "Load older" row;
	// that must not hide the welcome.
	m.catalogUsedMaxAge = true
	if _, _, flat := m.buildCatalog(); len(flat) != 1 || flat[0].LoadMoreOlder == 0 {
		t.Fatalf("expected the generic load-older row, got %+v", flat)
	}
	view = stripANSI(m.View())
	if !strings.Contains(view, "Welcome to dxh") || !strings.Contains(view, "older than 3 days") {
		t.Fatalf("welcome must survive the 3-day scan's load-older row:\n%s", view)
	}
	// A search with no hits is not first run.
	m.catalogQuery = []rune("zzz")
	if v := stripANSI(m.View()); strings.Contains(v, "Welcome to dxh") {
		t.Fatalf("search with no hits should not show the welcome:\n%s", v)
	}
}

func TestTipCardHiddenDuringPromptsAndWhenOff(t *testing.T) {
	m, _ := permHarness(t, &core.InputRequest{ID: "r1", Kind: core.InputKindPermission, Title: "Allow Bash", Details: "git push"})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	snap, _ := m.mgr.Snapshot(m.activeTaskID)
	if m.tipCardAllowed(snap) {
		t.Fatalf("tip card must hide while a permission prompt is pending")
	}
	view := stripANSI(m.View())
	if strings.Contains(view, "✦ Tip") {
		t.Fatalf("tip card drawn during a permission prompt:\n%s", view)
	}
	snap.PendingInput = nil
	if !m.tipCardAllowed(snap) {
		t.Fatalf("tip card should be allowed with nothing pending")
	}
	m.executeSlashCommand(snap, "tips", "off")
	if m.tipCardAllowed(snap) || m.mgr.Setting(tipsSettingKey) != "off" {
		t.Fatalf("/tips off must hide tips and persist (setting=%q)", m.mgr.Setting(tipsSettingKey))
	}
	if again := NewModel(m.mgr); !again.tipsOff {
		t.Fatalf("/tips off must survive a restart")
	}
	m.executeSlashCommand(snap, "tips", "on")
	if !m.tipCardAllowed(snap) || m.mgr.Setting(tipsSettingKey) != "" {
		t.Fatalf("/tips on must bring tips back")
	}
}

func TestNotesBoxCollapsesToBadgeBelow110Cols(t *testing.T) {
	m, _ := permHarness(t, &core.InputRequest{ID: "r1", Kind: core.InputKindPermission, Title: "Allow Bash", Details: "git push"})
	if _, err := m.mgr.SaveNote(m.activeTaskID, "note one"); err != nil {
		t.Fatalf("SaveNote: %v", err)
	}
	if _, err := m.mgr.SaveNote(m.activeTaskID, "note two"); err != nil {
		t.Fatalf("SaveNote: %v", err)
	}
	for _, w := range []int{80, 100, 109} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("chat %dx30", w), view, w, 30)
		lines := strings.Split(stripANSI(view), "\n")
		if !strings.Contains(lines[1], "✎ Notes (2)") {
			t.Fatalf("width %d: expected a one-line notes badge in the top divider, got %q", w, lines[1])
		}
		for _, ln := range lines {
			if strings.Contains(ln, "╭─ ") && strings.Contains(ln, "(2)") {
				t.Fatalf("width %d: the floating box must not be drawn over the timeline:\n%s", w, strings.Join(lines, "\n"))
			}
		}
		// → expands it while focused; ← collapses it again.
		m.Update(tea.KeyMsg{Type: tea.KeyRight})
		if !m.hqSideFocused || !strings.Contains(stripANSI(m.View()), "╭─") {
			t.Fatalf("width %d: → should expand the focused notes box", w)
		}
		m.Update(tea.KeyMsg{Type: tea.KeyLeft})
		m.View()
		if m.hqSideFocused || m.hqBadgeY != 1 {
			t.Fatalf("width %d: ← should collapse the box back", w)
		}
	}
	// Clicking the badge expands the box too.
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.View()
	m.Update(tea.MouseMsg{X: m.hqBadgeX + 1, Y: 1, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if !m.hqSideFocused {
		t.Fatalf("clicking the badge should focus (expand) the notes box")
	}
	m.hqSideFocused = false

	// Wide terminals keep the expanded notes box, but never over the permission prompt.
	for i := 0; i < 6; i++ {
		if _, err := m.mgr.SaveNote(m.activeTaskID, fmt.Sprintf("extra note %d", i)); err != nil {
			t.Fatalf("SaveNote: %v", err)
		}
	}
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 17})
	view := m.View()
	assertLayoutFits(t, "chat 160x17", view, 160, 17)
	lines := strings.Split(stripANSI(view), "\n")
	if strings.Contains(lines[1], "Notes (") || !strings.Contains(stripANSI(view), "╭─ ") {
		t.Fatalf("at 160 cols the notes box should be expanded:\n%s", stripANSI(view))
	}
	promptTop := -1
	for i, ln := range lines {
		if strings.HasPrefix(ln, "╭") {
			promptTop = i
			break
		}
	}
	if promptTop < 0 || m.hqSideEndY >= promptTop {
		t.Fatalf("the notes box (rows %d-%d) must stay above the permission prompt (row %d):\n%s", m.hqSideTopY, m.hqSideEndY, promptTop, stripANSI(view))
	}
}

func TestFolderBarKeepsVisibleTabsContiguous(t *testing.T) {
	m := uxCatalogModel(t, 60, 20)
	bar := stripANSI(strings.Split(m.View(), "\n")[1])
	tabs, _, _ := m.buildCatalog()
	shown := 0
	for _, hit := range m.folderTabHits {
		if hit.cwd != catalogTabNewFolder {
			shown++
		}
	}
	if hidden := len(tabs) - shown; hidden > 0 && !strings.Contains(bar, fmt.Sprintf("+%d ›", hidden)) {
		t.Fatalf("%d hidden folder tabs must be announced with +N ›: %q", hidden, bar)
	}
}

func TestRecentRowsKeepPreviewWithFlexibleTitles(t *testing.T) {
	m := uxCatalogModel(t, 100, 30)
	m.showPeek = false
	for i := range m.discoverRes.Sessions {
		if m.discoverRes.Sessions[i].SessionID == "pinned" {
			m.discoverRes.Sessions[i].PromptPreview = "please review the onboarding flow"
		}
	}
	for _, w := range []int{100, 130, 200} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
		m.showPeek = false
		view := stripANSI(m.View())
		if !strings.Contains(view, "please review") {
			t.Fatalf("width %d: RECENT rows lost their last-prompt preview:\n%s", w, view)
		}
		assertLayoutFits(t, fmt.Sprintf("catalog no-peek %d", w), m.View(), w, 30)
	}
}

func TestHelpPagesByVisibleRowsAndFocusNeedsRoom(t *testing.T) {
	m, _ := permHarness(t, &core.InputRequest{ID: "r1", Kind: core.InputKindPermission, Title: "Allow", Details: "x"})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(keyMsgFor("?"))
	m.View()
	visible := m.helpBodyRows
	m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if visible < 2 || m.helpScroll != visible-1 {
		t.Fatalf("PgDn should advance by the visible rows minus one (visible=%d scroll=%d)", visible, m.helpScroll)
	}
	m.Update(keyMsgFor("esc"))

	if _, err := m.mgr.SaveNote(m.activeTaskID, "Retain the notes badge at short heights"); err != nil {
		t.Fatal(err)
	}
	// A short terminal with a prompt leaves no room to expand the box: focus falls back to
	// the composer and the badge stays.
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 14})
	m.View()
	m.Update(tea.KeyMsg{Type: tea.KeyRight})
	view := stripANSI(m.View())
	if m.hqSideFocused {
		t.Fatalf("focus must not stay on an invisible sessions box:\n%s", view)
	}
	if !strings.Contains(strings.Split(view, "\n")[1], "✎ Notes") {
		t.Fatalf("the badge should stay visible:\n%s", view)
	}
}
