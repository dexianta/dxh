package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

const (
	firstReply  = "The relay needs two changes. First, the export queue should retry with backoff instead of failing the whole batch when one upload times out.\n\nSecond, keep the **dead letters** for a week:\n\n- write them to `exports_failed`\n- alert after three in an hour"
	secondReply = "Done. Both changes are in, the tests pass, and nothing was pushed. The retry waits 1s, 2s, 4s and then gives up, leaving the job in the dead-letter table for a week."
)

// replyChatModel is a chat with two finished replies, long enough to wrap at this width.
func replyChatModel(t *testing.T, width, height int) *Model {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	task, err := mgr.CreateTask("relay", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mgr.Close()
	now := time.Now().Add(-10 * time.Minute)
	for i, ev := range []core.Event{
		{Type: core.EventUserMessage, Text: "How should the relay handle failed exports?"},
		{Type: core.EventTextDelta, Text: firstReply},
		{Type: core.EventTurnDone},
		{Type: core.EventUserMessage, Text: "Go ahead and implement it."},
		{Type: core.EventTextDelta, Text: secondReply},
		{Type: core.EventTurnDone},
	} {
		ev.TaskID, ev.Timestamp = task.ID, now.Add(time.Duration(i)*time.Minute)
		if _, err := st.AppendEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	mgr, err = manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	m := newTestModel(mgr)
	m.mode, m.activeTaskID, m.width, m.height = modeChat, task.ID, width, height
	return m
}

// copyIcons finds each ⧉ on screen (row, column).
func copyIcons(view string) [][2]int {
	var at [][2]int
	for y, line := range strings.Split(stripANSI(view), "\n") {
		x := 0
		for _, r := range line {
			if string(r) == replyCopyIcon {
				at = append(at, [2]int{y, x})
			}
			x += runewidth.RuneWidth(r)
		}
	}
	return at
}

// click presses and lets go at (x, y): over the timeline a click acts when you let go, so a
// press alone could still turn into a drag.
func click(m *Model, x, y int) {
	m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: x, Y: y})
	m.Update(tea.MouseMsg{Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft, X: x, Y: y})
}

// Each finished reply has a ⧉ on its header; clicking it copies the reply exactly as written:
// no breaks where the screen wrapped it, no indentation or gutter, Markdown intact.
func TestClickingAReplysIconCopiesItAsWritten(t *testing.T) {
	var copied []string
	orig := clipboardWriter
	clipboardWriter = func(s string) error { copied = append(copied, s); return nil }
	t.Cleanup(func() { clipboardWriter = orig })

	m := replyChatModel(t, 80, 40)
	view := m.View()
	assertLayoutFits(t, "reply copy icons", view, 80, 40)
	icons := copyIcons(view)
	if len(icons) != 2 {
		t.Fatalf("expected a copy icon on each of the two replies, found %d:\n%s", len(icons), stripANSI(view))
	}
	click(m, 2, icons[0][0]) // the same row, away from the icon
	if len(copied) != 0 {
		t.Fatal("only the icon should copy")
	}
	click(m, icons[0][1], icons[0][0])
	click(m, icons[1][1]+1, icons[1][0]) // a cell beside the icon counts too
	if len(copied) != 2 || copied[0] != firstReply || copied[1] != secondReply {
		t.Fatalf("each icon should copy its own reply exactly as written, got %q", copied)
	}
	if !strings.Contains(stripANSI(m.View()), "Copied reply") {
		t.Fatal("copying should say so")
	}

	// Scrolled up, with the second reply off screen, the first reply's icon still copies it.
	short := replyChatModel(t, 80, 18)
	short.View()
	short.scrollFromBottom = 1000
	icons = copyIcons(short.View())
	if len(icons) == 0 {
		t.Fatalf("expected the first reply's icon when scrolled up:\n%s", stripANSI(short.View()))
	}
	copied = nil
	click(short, icons[0][1], icons[0][0])
	if len(copied) != 1 || copied[0] != firstReply {
		t.Fatalf("scrolled up, the icon should copy the first reply, got %q", copied)
	}
}

// A reply still streaming has no copy icon yet.
func TestAStreamingReplyHasNoCopyIcon(t *testing.T) {
	now := time.Now()
	snap := manager.TaskSnapshot{
		Task: core.Task{ID: "t", Name: "relay", ActiveHarness: core.HarnessClaude, State: core.StateRunning},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Text: "Explain it", Timestamp: now},
			{Kind: "assistant", Harness: core.HarnessClaude, Text: "Working through it", Timestamp: now},
		},
	}
	lines, _, copies, _ := renderTimelineWithSpans(snap, 100, false, false, "⠋", now, renderMarkdownCachedForTest, &timelineRenderCache{})
	if len(copies) != 0 || strings.Contains(stripANSI(strings.Join(lines, "\n")), replyCopyIcon) {
		t.Fatal("a streaming reply shouldn't offer a copy yet")
	}
	snap.Task.State = core.StateIdle
	lines, _, copies, _ = renderTimelineWithSpans(snap, 100, false, false, "", now, renderMarkdownCachedForTest, &timelineRenderCache{})
	if len(copies) != 1 || copies[0].text != "Working through it" || !strings.Contains(stripANSI(lines[copies[0].line]), "claude") || !strings.Contains(lines[copies[0].line], replyCopyIcon) {
		t.Fatalf("a finished reply should get its icon on its header line: %+v", copies)
	}
}

func renderMarkdownCachedForTest(body string, width int, _ bool) ([]string, []mdLine) {
	return renderMarkdownProseSel(body, width)
}

// While the newest reply streams, the timeline above it comes from a cache; the earlier
// replies keep their copy icons.
func TestEarlierRepliesKeepTheirIconWhileANewOneStreams(t *testing.T) {
	now := time.Now()
	snap := manager.TaskSnapshot{
		Task: core.Task{ID: "t", Name: "relay", ActiveHarness: core.HarnessClaude, State: core.StateRunning},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Text: "First question", Timestamp: now},
			{Kind: "assistant", Harness: core.HarnessClaude, Text: "First answer.", Timestamp: now},
			{Kind: "user", Text: "Second question", Timestamp: now},
			{Kind: "assistant", Harness: core.HarnessClaude, Text: "Second answer so f", Timestamp: now},
		},
	}
	cache := &timelineRenderCache{}
	for pass := range 2 { // the second pass reuses the cached prefix
		snap.Timeline[3].Text += "ar"
		lines, _, copies, _ := renderTimelineWithSpans(snap, 100, false, false, "⠋", now, renderMarkdownCachedForTest, cache)
		if len(copies) != 1 || copies[0].text != "First answer." || !strings.Contains(lines[copies[0].line], replyCopyIcon) {
			t.Fatalf("pass %d: the finished reply above a streaming one should keep its icon: %+v", pass, copies)
		}
	}
	if !cache.prefixValid {
		t.Fatal("the test should exercise the cached prefix")
	}
}
