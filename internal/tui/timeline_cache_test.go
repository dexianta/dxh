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

func buildLargeMarkdownTimeline(nPairs int) []manager.TimelineItem {
	now := time.Now().Add(-time.Duration(nPairs) * time.Minute)
	items := make([]manager.TimelineItem, 0, nPairs*2)
	for i := 0; i < nPairs; i++ {
		ts := now.Add(time.Duration(i) * time.Minute)
		items = append(items,
			manager.TimelineItem{
				Kind:      "user",
				Harness:   core.HarnessAgy,
				Text:      fmt.Sprintf("Turn %d: explain how the caching layer avoids re-parsing markdown on scroll?", i),
				Timestamp: ts,
			},
			manager.TimelineItem{
				Kind:    "assistant",
				Harness: core.HarnessAgy,
				Text: fmt.Sprintf("### Turn %d Summary\n\n- **Fast path**: reuse cached `[]string` lines across [timeline_cache.go](file:///repo/internal/tui/timeline_cache.go) when scroll changes.\n- **Streaming**: cache prior Markdown blocks so only the active tail re-parses.\n\n```go\nfunc step%d(x int) int { return x * 2 }\n```\n", i, i),
				Timestamp: ts.Add(15 * time.Second),
			},
		)
	}
	return items
}

func TestTimelineCacheHitsOnScrollAndInvalidatesOnChange(t *testing.T) {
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
	now := time.Date(2026, 12, 3, 22, 0, 0, 0, time.UTC)
	snap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t-cache",
			Name:          "long-chat",
			ActiveHarness: core.HarnessAgy,
			State:         core.StateIdle,
		},
		Timeline: buildLargeMarkdownTimeline(30),
	}

	first := m.renderTimelineCached(snap, 120, "·", now)
	if len(first) == 0 {
		t.Fatalf("expected non-empty rendered timeline")
	}
	// 1. Different spinner frame while Idle + same minute -> exact same cached slice!
	second := m.renderTimelineCached(snap, 120, "✦", now.Add(5*time.Second))
	if &first[0] != &second[0] {
		t.Fatalf("expected cache hit on scroll/idle tick (same backing slice)")
	}

	// 2. Appending a streaming delta invalidates whole-timeline cache cleanly!
	snap.Task.State = core.StateRunning
	snap.Timeline[len(snap.Timeline)-1].Text += "\nMore streamed text."
	third := m.renderTimelineCached(snap, 120, "✦", now.Add(6*time.Second))
	if &first[0] == &third[0] {
		t.Fatalf("expected cache invalidation when last item text changed")
	}
	if !strings.Contains(stripANSI(strings.Join(third, "\n")), "More streamed text.") {
		t.Fatalf("expected updated streamed text in rendered output")
	}

	// 3. Width change invalidates cleanly.
	fourth := m.renderTimelineCached(snap, 84, "✦", now.Add(6*time.Second))
	if &third[0] == &fourth[0] {
		t.Fatalf("expected cache invalidation on width change")
	}

	// 4. Idle session with background tasks (no checklist/running tool) keeps full timeline cache hit across spinner frames.
	bgSnap := snap
	bgSnap.Task.State = core.StateIdle
	bgSnap.BgTasks = []core.BgTaskInfo{{ID: "bg1", Command: "dev server"}}
	bg1 := m.renderTimelineCached(bgSnap, 120, "·", now)
	bg2 := m.renderTimelineCached(bgSnap, 120, "✦", now.Add(2*time.Second))
	if &bg1[0] != &bg2[0] {
		t.Fatalf("expected idle session with bg task to hit full timeline cache across spinner frames")
	}

	// 5. Running session prefix cache produces byte-for-byte identical output to uncached renderTimelineAt (both narrow and wide gutter).
	runSnap := snap
	runSnap.Task.State = core.StateRunning
	runSnap.RunningSince = now.Add(-12 * time.Second)
	for _, w := range []int{120, 180} {
		cachedRun1 := m.renderTimelineCached(runSnap, w, "·", now)
		cachedRun2 := m.renderTimelineCached(runSnap, w, "✦", now)
		uncachedRun2 := renderTimelineAt(runSnap, w, false, false, "✦", now)
		if len(cachedRun1) == 0 || strings.Join(cachedRun2, "\n") != strings.Join(uncachedRun2, "\n") {
			t.Fatalf("expected prefix-cached running timeline at width %d to match uncached output identically", w)
		}
	}
}

func TestTimelineWideGutterMarginalia(t *testing.T) {
	now := time.Date(2026, 12, 6, 11, 5, 0, 0, time.Local)
	snap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t-wide",
			Name:          "gutter-demo",
			Cwd:           "/Users/dexian/code/dxh",
			ActiveHarness: core.HarnessAgy,
			State:         core.StateRunning,
		},
		RunningSince:  now.Add(-12 * time.Second),
		ContextTokens: 96000,
		ContextWindow: 200000,
		Timeline: []manager.TimelineItem{
			{Kind: "user", Text: "Add Google-style left gutter marginalia [Image #1]", Timestamp: now.Add(-3 * time.Minute)},
			{Kind: "tool", Tool: &manager.ToolEntry{ID: "r1", Name: "read_file", Info: "internal/tui/prose.go", Status: core.ToolCompleted}, Timestamp: now.Add(-175 * time.Second)},
			{Kind: "tool", Tool: &manager.ToolEntry{ID: "e1", Name: "edit_file", Info: "internal/tui/prose.go", Status: core.ToolCompleted}, Timestamp: now.Add(-170 * time.Second)},
			{Kind: "tool", Tool: &manager.ToolEntry{ID: "e2", Name: "edit_file", Info: "internal/tui/timeline_cache.go", Status: core.ToolCompleted}, Timestamp: now.Add(-168 * time.Second)},
			{Kind: "tool", Tool: &manager.ToolEntry{ID: "c1", Name: "run_command", Info: "go test ./internal/tui", Status: core.ToolCompleted}, Timestamp: now.Add(-165 * time.Second)},
			{Kind: "assistant", Harness: core.HarnessAgy, Text: "Done — added per-turn marginalia in the left gutter.", Timestamp: now.Add(-162 * time.Second)},
			{Kind: "user", Text: "Review with claude and push", Timestamp: now.Add(-90 * time.Second)},
			{Kind: "tool", Tool: &manager.ToolEntry{ID: "c2", Name: "run_command", Info: "git commit -m 'gutter' && git push origin main", Status: core.ToolCompleted}, Timestamp: now.Add(-85 * time.Second)},
			{Kind: "assistant", Harness: core.HarnessClaude, Text: "Looks clean and pushed.", Timestamp: now.Add(-82 * time.Second)},
			{Kind: "user", Text: "Check failing test", Timestamp: now.Add(-12 * time.Second)},
			{Kind: "tool", Tool: &manager.ToolEntry{ID: "c3", Name: "run_command", Info: "go test ./internal/remote", Status: core.ToolFailed}, Timestamp: now.Add(-6 * time.Second)},
			{Kind: "assistant", Harness: core.HarnessAgy, Text: "Investigating the failure…", Timestamp: now.Add(-2 * time.Second)},
		},
	}

	// Narrow/medium width (<150): gutter stays 0.
	if got := timelineLeftGutter(120); got != 0 {
		t.Fatalf("expected 0 gutter at width 120, got %d", got)
	}
	narrow := stripANSI(strings.Join(renderTimelineAt(snap, 120, false, false, "✦", now), "\n"))
	if strings.Contains(narrow, "18s  ╰─") {
		t.Fatalf("did not expect left gutter marginalia at width 120:\n%s", narrow)
	}

	// Wide screen (180): 14-col gutter with HH:MM, edited filenames, tests/push/error badges, harness switch, ctx %, duration & live elapsed (no #N turn numbers).
	m := &Model{}
	prose := m.renderTimelineCached(snap, 180, "✦", now)
	wideLines := applyTurnGutter(prose, m.tlCache.spans, 0, 180, false)
	widePlain := stripANSI(strings.Join(wideLines, "\n"))
	for _, unwanted := range []string{"#1 ·", "#2 ·", "#3 ·"} {
		if strings.Contains(widePlain, unwanted) {
			t.Fatalf("did not expect turn number %q in wide timeline:\n%s", unwanted, widePlain)
		}
	}
	for _, want := range []string{
		"11:02  ╭─ You\n      ~3m ago  │",
		"📎 1 img",
		"✓ tests",
		"✎ prose.go +1",
		"18s  ╰─",
		"11:03  ╭─ You",
		"↳ claude",
		"↑ pushed",
		"8s  ╰─",
		"11:04  ╭─ You",
		"✗ tests",
		"48% ctx",
		"12s  ╰· ✦ agy is working…",
	} {
		if !strings.Contains(widePlain, want) {
			t.Fatalf("expected %q in wide timeline:\n%s", want, widePlain)
		}
	}
	// Ensure no line overflows the prose+gutter budget or touches the right floating panel (floatX = 180-36-1 = 143).
	for i, ln := range wideLines {
		if w := len([]rune(stripANSI(ln))); w > 140 {
			t.Fatalf("wide line %d width %d collides with right floating panel (143): %q", i, w, stripANSI(ln))
		}
	}
	t.Logf("\n=== WIDE GUTTER PREVIEW (180 cols) ===\n%s\n", widePlain)
}

func TestChatStickyQuestionHeader(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 6, 13, 10, 0, 0, time.Local)
	var longAnswer strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&longAnswer, "Paragraph line %d explaining the architecture in detail.\n\n", i)
	}
	task := core.Task{
		ID:            "t-sticky",
		Name:          "sticky-q",
		Cwd:           t.TempDir(),
		ActiveHarness: core.HarnessAgy,
		State:         core.StateIdle,
		CreatedAt:     now.Add(-5 * time.Minute),
		UpdatedAt:     now,
	}
	if err := st.CreateTask(task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := st.AppendEvent(core.Event{TaskID: task.ID, Harness: core.HarnessAgy, Type: core.EventUserMessage, Text: "Explain how the sticky question header works", Timestamp: now.Add(-2 * time.Minute)}); err != nil {
		t.Fatalf("AppendEvent user: %v", err)
	}
	if _, err := st.AppendEvent(core.Event{TaskID: task.ID, Harness: core.HarnessAgy, Type: core.EventTextDelta, Text: longAnswer.String(), Timestamp: now.Add(-1 * time.Minute)}); err != nil {
		t.Fatalf("AppendEvent assistant: %v", err)
	}

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.width = 160
	m.height = 24

	// 1. At bottom of a very long answer (prompt scrolled off top), sticky header pins at y=2.
	view := stripANSI(m.View())
	viewLines := strings.Split(view, "\n")
	if m.stickyPromptY != 2 {
		t.Fatalf("expected stickyPromptY=2 when scrolled past prompt, got %d", m.stickyPromptY)
	}
	if !strings.Contains(viewLines[2], "Explain how the sticky question header works") || !strings.Contains(viewLines[2], "[✕]") {
		t.Fatalf("expected sticky prompt + [✕] on row 2, got: %q", viewLines[2])
	}
	if !strings.Contains(viewLines[3], "────────") {
		t.Fatalf("expected bottom separator padding on row 3 below sticky prompt, got: %q", viewLines[3])
	}

	// 2. Clicking the prompt text jumps back up to the full prompt so sticky header hides.
	m.Update(tea.MouseMsg{X: m.stickyPromptStartX + 4, Y: m.stickyPromptY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	_ = m.View()
	if m.stickyPromptY != -1 {
		t.Fatalf("expected sticky header to hide after jumping back to prompt, got stickyPromptY=%d", m.stickyPromptY)
	}

	// 3. Scroll back to bottom, then click [✕] to omit sticky header.
	m.scrollFromBottom = 0
	_ = m.View()
	if m.stickyPromptY != 2 {
		t.Fatalf("expected sticky header visible again at bottom, got %d", m.stickyPromptY)
	}
	m.Update(tea.MouseMsg{X: m.stickyPromptHideX + 1, Y: m.stickyPromptY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if !m.hideStickyPrompt {
		t.Fatalf("expected hideStickyPrompt=true after clicking [✕]")
	}
	_ = m.View()
	if m.stickyPromptY != -1 {
		t.Fatalf("expected sticky header omitted after [✕], got stickyPromptY=%d", m.stickyPromptY)
	}

	// 4. /sticky re-enables it cleanly.
	snap, _ := mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "sticky", "")
	if m.hideStickyPrompt {
		t.Fatalf("expected /sticky to re-enable sticky prompt")
	}
	_ = m.View()
	if m.stickyPromptY != 2 {
		t.Fatalf("expected sticky header back at y=2 after /sticky, got %d", m.stickyPromptY)
	}
}

func TestSGRMouseFragmentFilter(t *testing.T) {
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

	task, err := mgr.CreateTask("scroll-chat", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.scrollFromBottom = 10

	// 1. Concatenated leaked SGR wheel-down sequences in one KeyRunes burst are swallowed & scroll down!
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("[<65;29;39M[<65;29;39M")})
	if got := string(m.inputRunes); got != "" {
		t.Fatalf("expected leaked SGR burst swallowed from composer, got %q", got)
	}
	if m.scrollFromBottom != 4 {
		t.Fatalf("expected two wheel-down SGR fragments to scroll down by 6 (10 -> 4), got %d", m.scrollFromBottom)
	}

	// 2. Character-by-character leaked SGR wheel-up sequence after real user text is stripped cleanly!
	for _, r := range "hello [<64;29;39M" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if got := string(m.inputRunes); got != "hello " {
		t.Fatalf("expected char-by-char SGR fragment stripped while preserving user text, got %q", got)
	}
	if m.scrollFromBottom != 7 {
		t.Fatalf("expected wheel-up SGR fragment to scroll up by 3 (4 -> 7), got %d", m.scrollFromBottom)
	}

	// 3. Normal bracketed code/text is never mistakenly stripped.
	m.inputRunes = nil
	m.inputPos = 0
	for _, r := range "arr[0] < 10; M" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if got := string(m.inputRunes); got != "arr[0] < 10; M" {
		t.Fatalf("expected normal text preserved verbatim, got %q", got)
	}
}

func BenchmarkTimelineRenderUncachedVsCached(b *testing.B) {
	st, err := store.Open(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		b.Fatal(err)
	}
	defer mgr.Close()

	m := newTestModel(mgr)
	now := time.Now()
	snap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "bench",
			Name:          "bench-chat",
			ActiveHarness: core.HarnessAgy,
			State:         core.StateIdle,
		},
		Timeline: buildLargeMarkdownTimeline(60), // 120 messages
	}

	b.Run("uncached_120msgs", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = renderTimelineAt(snap, 130, false, false, "·", now)
		}
	})
	b.Run("cached_scroll_120msgs", func(b *testing.B) {
		_ = m.renderTimelineCached(snap, 130, "·", now) // warm
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			_ = m.renderTimelineCached(snap, 130, "·", now)
		}
	})
	b.Run("running_spinner_tick_120msgs", func(b *testing.B) {
		runSnap := snap
		runSnap.Task.State = core.StateRunning
		runSnap.RunningSince = now.Add(-15 * time.Second)
		_ = m.renderTimelineCached(runSnap, 130, "·", now) // warm prefix + md cache
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			sp := spinnerFrames[i%len(spinnerFrames)]
			_ = m.renderTimelineCached(runSnap, 130, sp, now)
		}
	})
	b.Run("idle_with_bg_task_scroll_120msgs", func(b *testing.B) {
		bgSnap := snap
		bgSnap.Task.State = core.StateIdle
		bgSnap.BgTasks = []core.BgTaskInfo{{ID: "bg1", Command: "preview"}}
		_ = m.renderTimelineCached(bgSnap, 130, "·", now) // warm
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			sp := spinnerFrames[i%len(spinnerFrames)]
			_ = m.renderTimelineCached(bgSnap, 130, sp, now)
		}
	})
}

func TestTimelineWideGutterElapsedForOngoingBgWork(t *testing.T) {
	now := time.Date(2026, 12, 7, 21, 14, 0, 0, time.Local)
	snap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t-bg-elapsed",
			Name:          "work",
			Cwd:           "/Users/dexian/code/microset",
			ActiveHarness: core.HarnessClaude,
			State:         core.StateIdle, // main turn finished, bg/subagents still running
		},
		RunningSince: now.Add(-(13*time.Minute + 8*time.Second)),
		BgTasks:      []core.BgTaskInfo{{ID: "bg1", Command: "Install frontend deps"}},
		Subagents:    []core.SubagentInfo{{ID: "s1", Role: "Fix triage", Status: "running"}},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Text: "Run all the fix agents", Timestamp: now.Add(-13 * time.Minute)},
			{Kind: "assistant", Harness: core.HarnessClaude, Text: "Still waiting on two fix agents.", Timestamp: now.Add(-43 * time.Second)},
		},
	}

	var m Model
	lines1 := m.renderTimelineCached(snap, 180, "✦", now)
	if len(lines1) == 0 {
		t.Fatalf("expected non-empty rendered lines")
	}
	last1 := stripANSI(lines1[len(lines1)-1])
	if !strings.Contains(last1, "13m08s") || !strings.Contains(last1, "╰·") {
		t.Fatalf("expected live elapsed time at bottom-left gutter for ongoing bg work, got last line %q", last1)
	}

	// Advances smoothly to 13m09s one second later.
	lines2 := m.renderTimelineCached(snap, 180, "✦", now.Add(time.Second))
	last2 := stripANSI(lines2[len(lines2)-1])
	if !strings.Contains(last2, "13m09s") {
		t.Fatalf("expected elapsed time to tick to 13m09s, got %q", last2)
	}

	// Wide footer (>=150) omits duplicate elapsed time; narrow footer (<150) keeps it.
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
	fm := newTestModel(mgr)
	snapLive := snap
	snapLive.RunningSince = time.Now().Add(-75 * time.Second)
	wideFoot := stripANSI(fm.renderChatFooter(snapLive, 180, "✦"))
	if strings.Contains(wideFoot, "1m1") {
		t.Fatalf("expected wide footer to omit duplicate elapsed time, got %q", wideFoot)
	}
	narrowFoot := stripANSI(fm.renderChatFooter(snapLive, 120, "✦"))
	if !strings.Contains(narrowFoot, "1m1") {
		t.Fatalf("expected narrow footer to keep elapsed time when no left gutter, got %q", narrowFoot)
	}
}

func TestStickyGutterWhenAskedAndElapsedSlideWithViewport(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	now := time.Date(2026, 12, 8, 9, 58, 0, 0, time.Local)
	var longAnswer strings.Builder
	for i := 1; i <= 45; i++ {
		fmt.Fprintf(&longAnswer, "Detailed explanation paragraph %d.\n\n", i)
	}
	task := core.Task{
		ID:            "t-slide",
		Name:          "long-turn",
		Cwd:           t.TempDir(),
		ActiveHarness: core.HarnessClaude,
		State:         core.StateIdle,
		CreatedAt:     now.Add(-5 * time.Minute),
		UpdatedAt:     now,
	}
	if err := st.CreateTask(task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	askedAt := now.Add(-(2*time.Minute + 30*time.Second)) // 09:55
	if _, err := st.AppendEvent(core.Event{
		TaskID:    task.ID,
		Harness:   core.HarnessClaude,
		Type:      core.EventUserMessage,
		Text:      "Walk me through the whole architecture step by step",
		Timestamp: askedAt,
	}); err != nil {
		t.Fatalf("AppendEvent user: %v", err)
	}
	if _, err := st.AppendEvent(core.Event{
		TaskID:    task.ID,
		Harness:   core.HarnessClaude,
		Type:      core.EventTextDelta,
		Text:      longAnswer.String(),
		Timestamp: now, // 2m30s elapsed
	}); err != nil {
		t.Fatalf("AppendEvent assistant: %v", err)
	}

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.width = 160
	m.height = 24
	m.now = now

	// 1. At bottom of the long turn: "09:55" slides into the top sticky header gutter, "2m30s" is at the bottom.
	bottomLines := strings.Split(stripANSI(m.View()), "\n")
	if !strings.Contains(bottomLines[2], "09:55") {
		t.Fatalf("expected 'when asked' 09:55 in top-left gutter at bottom scroll, got row 2: %q", bottomLines[2])
	}
	if !strings.Contains(bottomLines[3], "~3m ago") {
		t.Fatalf("expected the relative age below the sticky timestamp, got row 3: %q", bottomLines[3])
	}

	// 2. Scrolled into the middle (both top & bottom of the turn clipped!):
	//    "09:55" slides at top-left AND "2m30s" slides at bottom-left!
	m.scrollFromBottom = 25
	midLines := strings.Split(stripANSI(m.View()), "\n")
	if !strings.Contains(midLines[2], "09:55") {
		t.Fatalf("expected 'when asked' 09:55 pinned at top-left in middle scroll, got row 2: %q", midLines[2])
	}
	if !strings.Contains(midLines[m.chatProseEndY], "2m30s") {
		t.Fatalf("expected elapsed 2m30s pinned at bottom-left in middle scroll, got row %d: %q", m.chatProseEndY, midLines[m.chatProseEndY])
	}

	// 3. Even with sticky question header hidden (/sticky off), "09:55" still slides at top-left AND "2m30s" at bottom-left!
	m.hideStickyPrompt = true
	midNoSticky := strings.Split(stripANSI(m.View()), "\n")
	if !strings.Contains(midNoSticky[2], "09:55") {
		t.Fatalf("expected 09:55 to still slide at top-left when sticky prompt is hidden, got row 2: %q", midNoSticky[2])
	}
	if !strings.Contains(midNoSticky[3], "~3m ago") {
		t.Fatalf("expected the relative age when sticky prompt is hidden, got row 3: %q", midNoSticky[3])
	}
	if !strings.Contains(midNoSticky[m.chatProseEndY], "2m30s") {
		t.Fatalf("expected 2m30s to still slide at bottom-left when sticky prompt is hidden, got row %d: %q", m.chatProseEndY, midNoSticky[m.chatProseEndY])
	}
	m.now = now.Add(time.Minute)
	if updated := strings.Split(stripANSI(m.View()), "\n")[3]; !strings.Contains(updated, "~4m ago") {
		t.Fatalf("expected the relative age to update on the next minute, got row 3: %q", updated)
	}
}

func TestRenderTimelineCachedZeroCopyOnTypingAndScroll(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	task, err := mgr.CreateTask("fast-typing", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	for i := 0; i < 6; i++ {
		if _, err := st.AppendEvent(core.Event{
			TaskID: task.ID, RunID: task.ActiveRunID, Harness: core.HarnessClaude,
			Type: core.EventUserMessage, Text: fmt.Sprintf("prompt %d", i+1), Timestamp: base.Add(time.Duration(i*2) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AppendEvent(core.Event{
			TaskID: task.ID, RunID: task.ActiveRunID, Harness: core.HarnessClaude,
			Type: core.EventTextDelta, Text: fmt.Sprintf("reply %d with some markdown **bold**", i+1), Timestamp: base.Add(time.Duration(i*2+1) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Reload manager from SQLite so events populate mt.timeline cleanly with a non-zero TimelineRev.
	mgr2, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New reload: %v", err)
	}
	defer mgr2.Close()

	m := newTestModel(mgr2)
	m.width = 120
	m.height = 36
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.now = base.Add(20 * time.Second)

	// First render populates tlCache with non-zero TimelineRev.
	_ = m.viewChat()
	if !m.tlCache.valid || m.tlCache.key.timelineRev == 0 || len(m.tlCache.lines) == 0 {
		t.Fatalf("expected valid tlCache with non-zero timelineRev after initial render")
	}
	firstLinePtr := &m.tlCache.lines[0]

	// Simulated typing & scrolling uses SnapshotIfTimelineChanged (TimelineOmitted=true) and hits cache in O(1).
	omittedSnap, ok := mgr2.SnapshotIfTimelineChanged(task.ID, m.tlCache.key.timelineRev)
	if !ok || !omittedSnap.TimelineOmitted || len(omittedSnap.Timeline) != 0 {
		t.Fatalf("expected omitted timeline snapshot on unchanged rev")
	}
	cachedLines := m.renderTimelineCached(omittedSnap, m.width, "✦", m.now)
	if &cachedLines[0] != firstLinePtr {
		t.Fatalf("expected exact cached slice reuse on TimelineOmitted snapshot")
	}

	// Render parameter change (width change) with omitted snapshot seamlessly hydrates Timeline on demand.
	resizedLines := m.renderTimelineCached(omittedSnap, 88, "✦", m.now)
	if len(resizedLines) == 0 || &resizedLines[0] == firstLinePtr {
		t.Fatalf("expected cache miss + on-demand hydrate on width change")
	}
	if !strings.Contains(stripANSI(strings.Join(resizedLines, "\n")), "reply 6") {
		t.Fatalf("expected hydrated resized output to include latest reply")
	}
}
