package tui

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

// renderTimeline renders a task's timeline as faithful, native-harness-grade prose
// with collapsed Explored/Edited file groups, live step checklist, and optional raw expansion.
// agentMsgFoldLines is how much of a long cross-session message shows until Ctrl+E.
const agentMsgFoldLines = 12

func renderTimeline(snap manager.TaskSnapshot, width int, showFullThinking, expandTools bool, spinnerChar string) []string {
	return renderTimelineAt(snap, width, showFullThinking, expandTools, spinnerChar, time.Now())
}

func renderTimelineAt(snap manager.TaskSnapshot, width int, showFullThinking, expandTools bool, spinnerChar string, now time.Time) []string {
	return renderTimelineAtWithMD(snap, width, showFullThinking, expandTools, spinnerChar, now, func(body string, w int, _ bool) ([]string, []mdLine) {
		return renderMarkdownProseSel(body, w)
	})
}

func prefixTurnRailStr(line, railBlank, railPad string) string {
	if line == "" {
		return railBlank
	}
	if strings.HasPrefix(line, "  ") {
		return railPad + line[2:]
	}
	return railPad + line
}

// timelineLeftGutter returns the wide-screen asymmetric left margin (Google-style)
// where calm per-turn marginalia are anchored next to the turn bracket rail.
// Below 150 columns it returns 0 so prose keeps full width and never collides with
// the top-right floating Sessions/Notes window.
func timelineLeftGutter(width int) int {
	switch {
	case width >= 184:
		return 16
	case width >= 164:
		return 14
	case width >= 150:
		return 12
	default:
		return 0
	}
}

type gutterTag struct {
	text  string
	style lipgloss.Style
}

type turnMarginalia struct {
	num      int
	openTag  string
	closeTag string
	railTags []gutterTag
	harness  core.Harness
}

func formatGutterSlot(text string, st lipgloss.Style, gutterW int) string {
	if gutterW <= 0 {
		return ""
	}
	if text == "" {
		return strings.Repeat(" ", gutterW)
	}
	avail := gutterW - 1
	trimmed := truncateDisplay(text, avail)
	w := lipgloss.Width(trimmed)
	pad := avail - w
	if pad < 0 {
		pad = 0
	}
	return strings.Repeat(" ", pad) + st.Render(trimmed) + " "
}

func formatGutterTurnOpen(_ int, ts, now time.Time, _ int) string {
	if ts.IsZero() {
		return ""
	}
	localTS := ts.Local()
	localNow := now.Local()
	if localTS.Year() == localNow.Year() && localTS.YearDay() == localNow.YearDay() {
		return localTS.Format("15:04")
	}
	return localTS.Format("Jan 2")
}

func formatGutterTurnAge(ts, now time.Time) string {
	// Match the timeline cache's minute buckets so the label updates on each minute boundary.
	switch age := relativeAgeAt(ts.Truncate(time.Minute), now.Truncate(time.Minute)); age {
	case "":
		return ""
	case "now":
		return "just now"
	default:
		return "~" + age + " ago"
	}
}

func formatTurnDuration(start, end time.Time) string {
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return ""
	}
	d := end.Sub(start)
	if d < time.Second || d >= 24*time.Hour {
		return ""
	}
	return formatElapsed(start, end)
}

func isCommandToolName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	switch low {
	case "run_command", "bash", "shell", "exec", "command", "command_execution", "terminal":
		return true
	}
	return strings.Contains(low, "command") || strings.Contains(low, "bash") || strings.Contains(low, "shell")
}

func isSubagentToolName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	return low == "invoke_subagent" || low == "agent" || low == "task" || strings.Contains(low, "subagent")
}

func classifyCommandKind(info string) (isTest, isBuild, isCommit, isPush bool) {
	low := strings.ToLower(info)
	if strings.Contains(low, "go test") || strings.Contains(low, "pytest") ||
		strings.Contains(low, "npm test") || strings.Contains(low, "pnpm test") ||
		strings.Contains(low, "yarn test") || strings.Contains(low, "bun test") ||
		strings.Contains(low, "cargo test") || strings.Contains(low, "vitest") ||
		strings.Contains(low, "jest") || strings.Contains(low, "rspec") ||
		strings.Contains(low, "ctest") || strings.Contains(low, "mvn test") {
		isTest = true
	}
	if strings.Contains(low, "go build") || strings.Contains(low, "cargo build") ||
		strings.Contains(low, "npm run build") || strings.Contains(low, "pnpm build") ||
		strings.Contains(low, "tsc ") || strings.HasSuffix(strings.TrimSpace(low), "tsc") {
		isBuild = true
	}
	if strings.Contains(low, "git commit") {
		isCommit = true
	}
	if strings.Contains(low, "git push") {
		isPush = true
	}
	return
}

func formatEditedGutterTag(files []string, fallbackCount, maxW int) string {
	if len(files) == 0 {
		if fallbackCount <= 1 {
			return "✎ 1 edit"
		}
		return fmt.Sprintf("✎ %d edits", fallbackCount)
	}
	first := files[0]
	if len(files) == 1 {
		prefix := "✎ "
		return prefix + truncateDisplay(first, max(4, maxW-lipgloss.Width(prefix)))
	}
	suffix := fmt.Sprintf(" +%d", len(files)-1)
	prefix := "✎ "
	availName := maxW - lipgloss.Width(prefix) - lipgloss.Width(suffix)
	if availName < 4 {
		return fmt.Sprintf("✎ %d files", len(files))
	}
	return prefix + truncateDisplay(first, availName) + suffix
}

func formatAttachmentGutterTag(userText string) string {
	imgCount := strings.Count(userText, "[Image #")
	if imgCount == 1 {
		return "📎 1 img"
	}
	if imgCount > 1 {
		return fmt.Sprintf("📎 %d imgs", imgCount)
	}
	if strings.Contains(userText, "▸ 📎") {
		return "📎 file"
	}
	return ""
}

func computeTurnMarginalia(snap manager.TaskSnapshot, now time.Time, gutterW int) map[int]turnMarginalia {
	items := snap.Timeline
	if gutterW <= 0 || len(items) == 0 {
		return nil
	}
	var starts []int
	for i := range items {
		if items[i].Kind == "user" && (discover.CleanUserPrompt(items[i].Text) != "" || len(items[i].Attachments) > 0) {
			starts = append(starts, i)
		}
	}
	if len(starts) == 0 {
		return nil
	}
	out := make(map[int]turnMarginalia, len(starts))
	maxLabelW := gutterW - 1
	var prevHarness core.Harness

	ctxPct := 0
	if snap.ContextTokens > 0 && snap.ContextWindow > 0 {
		ctxPct = (snap.ContextTokens * 100) / snap.ContextWindow
		if ctxPct > 100 {
			ctxPct = 100
		}
	}

	for ti, sIdx := range starts {
		eIdx := len(items)
		if ti+1 < len(starts) {
			eIdx = starts[ti+1]
		}
		isFinalTurn := ti == len(starts)-1
		startTS := items[sIdx].Timestamp
		endTS := startTS
		var (
			turnHarness core.Harness
			editFiles   []string
			seenEdit    = make(map[string]bool)
			editCount   int
			readCount   int
			cmdCount    int
			subCount    int
			otherTools  int
			errCount    int
			hasTest     bool
			testFailed  bool
			testDone    bool
			hasBuild    bool
			buildFailed bool
			buildDone   bool
			hasCommit   bool
			hasPush     bool
		)
		for k := sIdx + 1; k < eIdx; k++ {
			it := &items[k]
			if !it.Timestamp.IsZero() && (endTS.IsZero() || it.Timestamp.After(endTS)) {
				endTS = it.Timestamp
			}
			if it.Kind == "error" {
				errCount++
			}
			if it.Kind == "assistant" && it.Harness != "" && turnHarness == "" {
				turnHarness = it.Harness
			}
			if it.Kind == "tool" && it.Tool != nil {
				if it.Tool.Status == core.ToolFailed {
					errCount++
				}
				switch classifyToolBucket(it.Tool.Name) {
				case bucketEdit:
					editCount++
					if base := extractFileLabel(it.Tool.Info); base != "" && !seenEdit[base] {
						seenEdit[base] = true
						editFiles = append(editFiles, base)
					}
				case bucketExplore:
					readCount++
				default:
					if isSubagentToolName(it.Tool.Name) {
						subCount++
					} else if isCommandToolName(it.Tool.Name) {
						cmdCount++
						isT, isB, isC, isP := classifyCommandKind(it.Tool.Info)
						if isT {
							hasTest = true
							if it.Tool.Status == core.ToolFailed {
								testFailed = true
							} else if it.Tool.Status == core.ToolCompleted {
								testDone = true
							}
						}
						if isB {
							hasBuild = true
							if it.Tool.Status == core.ToolFailed {
								buildFailed = true
							} else if it.Tool.Status == core.ToolCompleted {
								buildDone = true
							}
						}
						if isC && it.Tool.Status != core.ToolFailed {
							hasCommit = true
						}
						if isP && it.Tool.Status != core.ToolFailed {
							hasPush = true
						}
					} else {
						otherTools++
					}
				}
			}
		}

		var tags []gutterTag
		if turnHarness != "" && prevHarness != "" && turnHarness != prevHarness {
			tags = append(tags, gutterTag{text: "↳ " + string(turnHarness), style: harnessStyle(turnHarness)})
		}
		if att := formatAttachmentGutterTag(items[sIdx].Text); att != "" {
			tags = append(tags, gutterTag{text: att, style: styleMuted})
		}
		// High-signal outcomes first: errors / test / build / git.
		shownFailBadge := false
		if hasTest && (testFailed || testDone) {
			if testFailed {
				tags = append(tags, gutterTag{text: "✗ tests", style: styleToolErr})
				shownFailBadge = true
			} else {
				tags = append(tags, gutterTag{text: "✓ tests", style: styleToolOK})
			}
		} else if hasBuild && (buildFailed || buildDone) {
			if buildFailed {
				tags = append(tags, gutterTag{text: "✗ build", style: styleToolErr})
				shownFailBadge = true
			} else {
				tags = append(tags, gutterTag{text: "✓ build", style: styleToolOK})
			}
		}
		if errCount > 0 && (!shownFailBadge || errCount > 1) {
			noun := "err"
			if errCount > 1 {
				noun = "errs"
			}
			tags = append(tags, gutterTag{text: fmt.Sprintf("✗ %d %s", errCount, noun), style: styleToolErr})
		}
		if hasPush {
			tags = append(tags, gutterTag{text: "↑ pushed", style: styleUserLabel})
		} else if hasCommit {
			tags = append(tags, gutterTag{text: "⎇ commit", style: styleMuted})
		}
		if subCount > 0 {
			noun := "agent"
			if subCount > 1 {
				noun = "agents"
			}
			tags = append(tags, gutterTag{text: fmt.Sprintf("◈ %d %s", subCount, noun), style: styleRunBadge})
		}
		if editCount > 0 {
			tags = append(tags, gutterTag{text: formatEditedGutterTag(editFiles, editCount, maxLabelW), style: styleToolOK})
		}
		if readCount > 0 && len(tags) < 4 {
			tags = append(tags, gutterTag{text: fmt.Sprintf("%d read", readCount), style: styleDim})
		}
		if cmdCount > 0 && !hasTest && !hasBuild && !hasCommit && !hasPush && len(tags) < 4 {
			noun := "cmds"
			if cmdCount == 1 {
				noun = "cmd"
			}
			tags = append(tags, gutterTag{text: fmt.Sprintf("%d %s", cmdCount, noun), style: styleDim})
		}
		if len(tags) == 0 && otherTools > 0 {
			noun := "tools"
			if otherTools == 1 {
				noun = "tool"
			}
			tags = append(tags, gutterTag{text: fmt.Sprintf("%d %s", otherTools, noun), style: styleDim})
		}
		if isFinalTurn && ctxPct > 0 && len(tags) < 4 {
			ctxSt := styleDim
			if ctxPct >= 90 {
				ctxSt = styleToolErr
			} else if ctxPct >= 70 {
				ctxSt = styleWarnBadge
			}
			tags = append(tags, gutterTag{text: fmt.Sprintf("%d%% ctx", ctxPct), style: ctxSt})
		}
		if len(tags) > 4 {
			tags = tags[:4]
		}

		out[sIdx] = turnMarginalia{
			num:      ti + 1,
			openTag:  formatGutterTurnOpen(ti+1, startTS, now, maxLabelW),
			closeTag: formatTurnDuration(startTS, endTS),
			railTags: tags,
			harness:  turnHarness,
		}
		if turnHarness != "" {
			prevHarness = turnHarness
		}
	}
	return out
}

// mdRenderer renders a Markdown body at width, with how each line copies.
type mdRenderer func(body string, width int, cacheable bool) ([]string, []mdLine)

func renderTimelineAtWithMD(snap manager.TaskSnapshot, width int, showFullThinking, expandTools bool, spinnerChar string, now time.Time, renderMD mdRenderer) []string {
	return renderTimelineAtWithPrefixCache(snap, width, showFullThinking, expandTools, spinnerChar, now, renderMD, nil)
}

func renderTimelineAtWithPrefixCache(snap manager.TaskSnapshot, width int, showFullThinking, expandTools bool, spinnerChar string, now time.Time, renderMD mdRenderer, cache *timelineRenderCache) []string {
	lines, _, _, _ := renderTimelineWithSpans(snap, width, showFullThinking, expandTools, spinnerChar, now, renderMD, cache)
	return lines
}

// replyCopyIcon sits on a finished reply's header line; clicking it copies the reply as it was
// written: no line breaks where the screen wrapped it, no indentation, gutter or rail.
const replyCopyIcon = "⧉"

// replyCopyTarget is a reply's header line in the rendered timeline, and the reply's text.
type replyCopyTarget struct {
	line int
	text string
}

// sideOpenTarget marks a rendered line of an inline side sub-agent block that opens childTaskID when clicked.
type sideOpenTarget struct {
	line   int
	taskID string
}

const maxSideInlineResultLines = 10

// renderTimelineWithSpans also returns how each line copies (sels[i] for lines[i]).
func renderTimelineWithSpans(snap manager.TaskSnapshot, width int, showFullThinking, expandTools bool, spinnerChar string, now time.Time, renderMD mdRenderer, cache *timelineRenderCache) (lines []string, spans []timelineTurnSpan, copies []replyCopyTarget, sels []selLine) {
	return renderTimelineWithSpansAndOlder(snap, width, showFullThinking, expandTools, spinnerChar, now, renderMD, cache, false)
}

func renderTimelineWithSpansAndOlder(snap manager.TaskSnapshot, width int, showFullThinking, expandTools bool, spinnerChar string, now time.Time, renderMD mdRenderer, cache *timelineRenderCache, olderLoading bool) (lines []string, spans []timelineTurnSpan, copies []replyCopyTarget, sels []selLine) {
	lines, spans, copies, _, sels = renderTimelineFullWithOlder(snap, width, showFullThinking, expandTools, spinnerChar, now, renderMD, cache, olderLoading)
	return lines, spans, copies, sels
}

func renderTimelineFull(snap manager.TaskSnapshot, width int, showFullThinking, expandTools bool, spinnerChar string, now time.Time, renderMD mdRenderer, cache *timelineRenderCache) (lines []string, spans []timelineTurnSpan, copies []replyCopyTarget, sideOpens []sideOpenTarget, sels []selLine) {
	return renderTimelineFullWithOlder(snap, width, showFullThinking, expandTools, spinnerChar, now, renderMD, cache, false)
}

func renderTimelineFullWithOlder(snap manager.TaskSnapshot, width int, showFullThinking, expandTools bool, spinnerChar string, now time.Time, renderMD mdRenderer, cache *timelineRenderCache, olderLoading bool) (lines []string, spans []timelineTurnSpan, copies []replyCopyTarget, sideOpens []sideOpenTarget, sels []selLine) {
	if width < 20 {
		width = 20
	}
	gutterW := timelineLeftGutter(width)
	gutterBlank := ""
	if gutterW > 0 {
		gutterBlank = strings.Repeat(" ", gutterW)
	}
	// Reserve gutter + 4 columns for the left turn-scope bracket (" │  ") + 2 columns right breathing room.
	proseWidth := width - gutterW - 6
	if proseWidth > 94 {
		proseWidth = 94
	}
	if proseWidth < 12 {
		proseWidth = 12
	}

	items := snap.Timeline
	turnStreaming := snap.Task.State == core.StateRunning
	// setSel records how line i copies; lines nobody records copy by fallbackTextStart.
	setSel := func(i int, sl selLine) {
		for len(sels) <= i {
			sels = append(sels, unknownSelLine)
		}
		sels[i] = sl
	}
	padSels := func() {
		for len(sels) < len(lines) {
			sels = append(sels, unknownSelLine)
		}
	}

	if !turnStreaming && len(items) == 0 && len(snap.Steps) == 0 {
		lines = append(lines, "")
		lines = append(lines, gutterBlank+"  "+styleBold.Render(truncateDisplay(snap.Task.Name, max(12, proseWidth-12)))+" "+harnessStyle(snap.Task.ActiveHarness).Render("· "+string(snap.Task.ActiveHarness)))
		lines = append(lines, gutterBlank+"  "+styleDim.Render(truncateLeft(shortenPath(snap.Task.Cwd), proseWidth)))
		lines = append(lines, "")
		for _, ln := range wrapPlain("Ready for your prompt. Type / for commands or @session to relay.", proseWidth) {
			lines = append(lines, gutterBlank+"  "+styleMuted.Render(ln))
		}
		return lines, nil, nil, nil, nil
	}

	isWorking := turnStreaming || len(snap.BgTasks) > 0 || countRunningSubagents(snap.Subagents) > 0
	isChecklistActive := isWorking || snap.Task.State == core.StateNeedsInput
	lastIdx := len(items) - 1

	// Locate the latest non-empty user message so an active in-flight turn can use the
	// accent rail while all completed earlier turns stay calm in styleDivider.
	lastUserIdx := -1
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == "user" && (discover.CleanUserPrompt(items[i].Text) != "" || len(items[i].Attachments) > 0) {
			lastUserIdx = i
			break
		}
	}

	turnMeta := computeTurnMarginalia(snap, now, gutterW)

	divRailBlank := " " + styleDivider.Render("│")
	divRailPad := divRailBlank + "  "
	divCornerTop := " " + styleDivider.Render("╭─")
	divCornerBot := " " + styleDivider.Render("╰─")

	accRailBlank := " " + styleUserBar.Render("│")
	accRailPad := accRailBlank + "  "
	accCornerTop := " " + styleUserBar.Render("╭─")
	accCornerBot := " " + styleUserBar.Render("╰─")

	inTurn := false
	turnClosed := false
	turnRailStyle := styleDivider
	railBlank := divRailBlank
	railPad := divRailPad
	cornerTop := divCornerTop
	cornerBot := divCornerBot
	curTurnCloseMeta := ""
	var pendingRailMeta []gutterTag

	setTurnRail := func(accent bool) {
		if accent {
			turnRailStyle = styleUserBar
			railBlank = accRailBlank
			railPad = accRailPad
			cornerTop = accCornerTop
			cornerBot = accCornerBot
		} else {
			turnRailStyle = styleDivider
			railBlank = divRailBlank
			railPad = divRailPad
			cornerTop = divCornerTop
			cornerBot = divCornerBot
		}
	}

	// appendScopedSel appends lines that copy from text at their mdLine's indent, past the
	// gutter and the turn's rail (which takes the place of a line's first two spaces).
	var appendScoped func(rawLines ...string)
	appendScopedSel := func(rawLines []string, metas []mdLine) {
		for k, ln := range rawLines {
			i := len(lines)
			appendScoped(ln)
			if k >= len(metas) {
				continue
			}
			md := metas[k]
			start := gutterW + md.indent
			if inTurn {
				// The rail (4 cells, or 2 on a blank line) takes the line's first two spaces.
				start = gutterW + 4 + md.indent
				if strings.HasPrefix(ln, "  ") {
					start -= 2
				}
			}
			setSel(i, selLine{start: start, join: md.join, skip: md.skip})
		}
	}
	appendScoped = func(rawLines ...string) {
		for _, ln := range rawLines {
			if inTurn {
				prefix := gutterBlank
				if gutterW > 0 && ln != "" && len(pendingRailMeta) > 0 {
					tag := pendingRailMeta[0]
					pendingRailMeta = pendingRailMeta[1:]
					prefix = formatGutterSlot(tag.text, tag.style, gutterW)
				}
				lines = append(lines, prefix+prefixTurnRailStr(ln, railBlank, railPad))
			} else {
				if ln == "" {
					lines = append(lines, "")
				} else {
					lines = append(lines, gutterBlank+ln)
				}
			}
		}
	}

	// Fast path: reuse cached completed turns items[:lastUserIdx] when rendering an active
	// or spinning turn so streaming deltas & 120ms spinner ticks never re-render old turns.
	startIdx := 0
	canCachePrefix := cache != nil && lastUserIdx > 0 && !timelineRangeHasRunningTool(items[:lastUserIdx])
	var prefixKey timelinePrefixKey
	if canCachePrefix {
		var prefixHash uint64
		if snap.TimelineRev != 0 && cache.prefixValid && cache.prefixRev == snap.TimelineRev &&
			cache.prefixKey.taskID == snap.Task.ID && cache.prefixKey.prefixLen == lastUserIdx {
			prefixHash = cache.prefixKey.prefixHash
		} else {
			prefixHash = hashTimelineItems(items[:lastUserIdx])
		}
		prefixKey = timelinePrefixKey{
			taskID:          snap.Task.ID,
			paneWidth:       width,
			showThinking:    showFullThinking,
			expandTools:     expandTools,
			themeID:         ActiveThemeID(),
			prefixLen:       lastUserIdx,
			prefixHash:      prefixHash,
			minuteBucket:    now.Unix() / 60,
			hasOlderHistory: snap.HasOlderHistory,
			olderLoading:    olderLoading,
		}
		if cache.prefixValid && cache.prefixKey == prefixKey {
			lines = make([]string, len(cache.prefixLines), len(cache.prefixLines)+32)
			copy(lines, cache.prefixLines)
			if len(cache.prefixSpans) > 0 {
				spans = make([]timelineTurnSpan, len(cache.prefixSpans), len(cache.prefixSpans)+2)
				copy(spans, cache.prefixSpans)
			}
			copies = append([]replyCopyTarget(nil), cache.prefixCopies...)
			sideOpens = append([]sideOpenTarget(nil), cache.prefixSideOpens...)
			sels = append([]selLine(nil), cache.prefixSels...)
			inTurn = cache.prefixInTurn
			turnClosed = cache.prefixTurnClosed
			curTurnCloseMeta = cache.prefixCloseMeta
			setTurnRail(false)
			startIdx = lastUserIdx
		}
	}

	if startIdx == 0 && (snap.HasOlderHistory || olderLoading) {
		bannerText := "↑ Older history available · scroll up or click to load more"
		if olderLoading {
			bannerText = "· Loading older history…"
		}
		bannerText = truncateDisplay(bannerText, max(12, proseWidth))
		lines = append(lines, "")
		setSel(len(lines)-1, selLine{skip: true})
		lines = append(lines, gutterBlank+"  "+styleMuted.Render(bannerText))
		setSel(len(lines)-1, selLine{skip: true})
		lines = append(lines, "")
		setSel(len(lines)-1, selLine{skip: true})
	}

	for idx := startIdx; idx < len(items); idx++ {
		if canCachePrefix && startIdx == 0 && idx == lastUserIdx {
			// Snapshot the completed prefix right before entering the final turn.
			snapPrefix := make([]string, len(lines))
			copy(snapPrefix, lines)
			var snapSpans []timelineTurnSpan
			if len(spans) > 0 {
				snapSpans = make([]timelineTurnSpan, len(spans))
				copy(snapSpans, spans)
			}
			cache.prefixValid = true
			cache.prefixRev = snap.TimelineRev
			cache.prefixKey = prefixKey
			cache.prefixLines = snapPrefix
			cache.prefixSpans = snapSpans
			cache.prefixCopies = append([]replyCopyTarget(nil), copies...)
			cache.prefixSideOpens = append([]sideOpenTarget(nil), sideOpens...)
			padSels()
			cache.prefixSels = append([]selLine(nil), sels...)
			cache.prefixInTurn = inTurn
			cache.prefixTurnClosed = turnClosed
			cache.prefixCloseMeta = curTurnCloseMeta
		}
		item := items[idx]
		isLast := idx == lastIdx

		switch item.Kind {
		case "user":
			userText := discover.CleanUserPrompt(item.Text)
			if userText == "" && len(item.Attachments) == 0 {
				continue
			}
			// A message another session sent here ("[Message from X]: …") is drawn as its own
			// card — sender header, markdown body, folded when long — not as a wall of "You" text.
			agentFrom, agentBody, isAgentReply, isAgentMsg := core.ParseAgentMessageDetailed(userText)
			agentBody = strings.TrimSpace(agentBody)
			if inTurn && !turnClosed {
				lines = append(lines, formatGutterSlot(curTurnCloseMeta, styleTurnDuration, gutterW)+cornerBot)
			}
			if len(spans) > 0 {
				spans[len(spans)-1].endLine = len(lines)
			}
			lines = append(lines, "")
			inTurn = true
			turnClosed = false
			setTurnRail(isChecklistActive && idx == lastUserIdx)
			meta := turnMeta[idx]
			turnNum := meta.num
			if turnNum == 0 {
				turnNum = len(spans) + 1
			}
			curTurnCloseMeta = meta.closeTag
			pendingRailMeta = nil
			if gutterW > 0 && len(meta.railTags) > 0 {
				pendingRailMeta = append(pendingRailMeta, meta.railTags...)
			}
			headerLineIdx := len(lines)
			whoLabel := styleUserLabel.Render("You")
			agentBar := styleAgentMsgBar
			if isAgentMsg {
				kindSuffix := " · message"
				if isAgentReply {
					kindSuffix = " · reply"
				}
				whoLabel = styleAgentMsgLabel.Render("→ "+truncateDisplay(agentFrom, max(8, proseWidth-16))) + styleDim.Render(kindSuffix)
				if h, status, ok := core.ParseSupervisorLabel(agentFrom); ok {
					whoLabel = supervisorHeader(h, truncateDisplay(status, max(8, proseWidth-24)))
					agentBar = harnessStyle(h).Bold(false)
				}
			}
			var userHeader string
			if gutterW > 0 {
				userHeader = formatGutterSlot(meta.openTag, styleDim, gutterW) + cornerTop + " " + whoLabel
			} else {
				userHeader = appendHeaderTimestamp(cornerTop+" "+whoLabel, item.Timestamp, now, proseWidth+4)
			}
			lines = append(lines, userHeader)
			spanPrompt := userText
			if spanPrompt == "" && len(item.Attachments) > 0 {
				spanPrompt = fmt.Sprintf("▸ 📎 %d image(s)", len(item.Attachments))
			}
			var wrapped []string
			var wrapJoins []selJoin
			if isAgentMsg {
				spanPrompt = "→ " + agentFrom + ": " + agentBody
				body, metas := renderMD(agentBody, max(10, proseWidth-2), true)
				folded := false
				if !expandTools && len(body) > agentMsgFoldLines+2 {
					hidden := len(body) - agentMsgFoldLines
					body = append(body[:agentMsgFoldLines:agentMsgFoldLines],
						"  "+styleDim.Render(fmt.Sprintf("… %d more lines · Ctrl+E to expand", hidden)))
					folded = true
				}
				for k, ln := range body {
					trimmed := strings.TrimPrefix(ln, "  ")
					if k < len(metas) && !(folded && k == len(body)-1) {
						// The gutter, rail (2 cells), a space, the bar and a space come first,
						// then the line less its first two spaces.
						md := metas[k]
						setSel(len(lines), selLine{start: gutterW + 5 + md.indent - (len(ln) - len(trimmed)), join: md.join, skip: md.skip})
					}
					lines = append(lines, gutterBlank+railBlank+" "+agentBar.Render("▎")+" "+trimmed)
				}
			} else if len(item.Attachments) > 0 {
				for _, row := range renderSentAttachmentRows(item.Attachments, proseWidth) {
					setSel(len(lines), selLine{skip: true})
					lines = append(lines, gutterBlank+railBlank+" "+row)
				}
				bodyText := discover.StripUserImageBadge(userText)
				if bodyText != "" {
					wrapped, wrapJoins = wrapPlainJoins(bodyText, proseWidth)
				}
			} else {
				wrapped, wrapJoins = wrapPlainJoins(userText, proseWidth)
			}
			for k, ln := range wrapped {
				// The gutter, rail (2 cells), a space and the prompt cell's own space come first.
				setSel(len(lines), selLine{start: gutterW + 4, join: wrapJoins[k]})
				pad := proseWidth - lipgloss.Width(ln)
				if pad < 0 {
					pad = 0
				}
				cell := " " + ln + strings.Repeat(" ", pad) + " "
				if strings.HasPrefix(ln, "▸ 📎") || strings.HasPrefix(ln, "[Image #") {
					lines = append(lines, gutterBlank+railBlank+" "+styleUserPromptMutedBg.Render(cell))
				} else {
					lines = append(lines, gutterBlank+railBlank+" "+styleUserPromptBg.Render(cell))
				}
			}
			span := timelineTurnSpan{
				turnNum:    turnNum,
				headerLine: headerLineIdx,
				promptEnd:  len(lines),
				prompt:     spanPrompt,
				openTag:    meta.openTag,
				closeTag:   meta.closeTag,
			}
			if meta.openTag != "" {
				span.ageTag = formatGutterTurnAge(item.Timestamp, now)
			}
			spans = append(spans, span)

		case "assistant":
			body := trimAssistantText(item.Text)
			if body == "" {
				continue
			}
			isStreamingLast := isLast && turnStreaming
			rendered, metas := renderMD(body, proseWidth, !isStreamingLast)
			if len(rendered) == 0 {
				continue
			}
			appendScoped("")
			label := string(item.Harness)
			if label == "" {
				label = "assistant"
			}
			headerWidth := proseWidth + 2
			if !isStreamingLast {
				headerWidth -= 3 // room for the copy icon
			}
			assistantHeader := appendHeaderTimestamp("  "+harnessStyle(item.Harness).Render(label), item.Timestamp, now, headerWidth)
			if !isStreamingLast {
				assistantHeader += "  " + styleDim.Render(replyCopyIcon)
				copies = append(copies, replyCopyTarget{line: len(lines), text: body})
			}
			appendScoped(assistantHeader)
			if isStreamingLast {
				// The streaming cursor isn't text, but it sits after the last line's text.
				last := append(append([]string(nil), rendered[:len(rendered)-1]...), rendered[len(rendered)-1]+styleStreamCur.Render("▍"))
				appendScopedSel(last, metas)
			} else {
				appendScopedSel(rendered, metas)
			}

		case "thinking":
			if showFullThinking {
				appendScoped("")
				appendScoped("  " + styleThinking.Render("Thought"))
				thought, joins := wrapPlainJoins(item.Text, max(10, proseWidth-2))
				var thoughtLines []string
				var thoughtMetas []mdLine
				for k, ln := range thought {
					thoughtLines = append(thoughtLines, "  "+styleQuoteBar.Render("│")+" "+styleThinking.Render(ln))
					thoughtMetas = append(thoughtMetas, mdLine{indent: 4, join: joins[k]})
				}
				appendScopedSel(thoughtLines, thoughtMetas)
			} else {
				// Skip consecutive intermediate thinking snippets; only show when followed by assistant text or at start of a tool burst.
				if idx+1 < len(items) && items[idx+1].Kind == "thinking" {
					continue
				}
				snippet := strings.Join(strings.Fields(item.Text), " ")
				if snippet == "" {
					continue
				}
				maxSnip := proseWidth - 12
				if maxSnip >= 4 {
					snippet = truncateDisplay(snippet, maxSnip)
					appendScoped("  " + styleDim.Render("○ Thought (") + styleThinking.Render(snippet) + styleDim.Render(")"))
				} else {
					appendScoped("  " + styleDim.Render("○ Thought"))
				}
			}

		case "tool":
			if expandTools {
				appendScoped(renderSingleToolRow(item.Tool, proseWidth, spinnerChar))
				continue
			}
			// Coalesce consecutive tools (and any interleaved thinking rows within a tool burst)
			// into crisp native-style groups: "● Explored N files (...)" / "● Edited N files (...)".
			end := idx
			for end+1 < len(items) && (items[end+1].Kind == "tool" || (!showFullThinking && items[end+1].Kind == "thinking")) {
				end++
			}
			var burst []*manager.ToolEntry
			for k := idx; k <= end; k++ {
				if items[k].Kind == "tool" && items[k].Tool != nil {
					burst = append(burst, items[k].Tool)
				}
			}
			appendScoped(renderGroupedTools(burst, proseWidth, spinnerChar)...)
			idx = end

		case "system":
			appendScoped("")
			// A supervisor's last word is only for the user, so it isn't a message to the session.
			if from, body, ok := core.ParseAgentMessage(item.Text); ok {
				if h, status, ok := core.ParseSupervisorLabel(from); ok {
					bar := "  " + harnessStyle(h).Bold(false).Render("▎") + " "
					appendScoped(appendHeaderTimestamp(bar+supervisorHeader(h, status), item.Timestamp, now, proseWidth+2))
					md, metas := renderMD(body, max(10, proseWidth-2), true)
					rows := make([]string, len(md))
					for k, ln := range md {
						rows[k] = bar + strings.TrimPrefix(ln, "  ")
						if k < len(metas) {
							metas[k].indent += 2
						}
					}
					appendScopedSel(rows, metas)
					continue
				}
			}
			appendScopedSel(plainBlock("· "+item.Text, proseWidth, styleSystem))

		case "side":
			s := item.Side
			if s == nil {
				continue
			}
			appendScoped("")
			sidePrefix := "  " + styleAgentMsgBar.Render("┆") + " "
			sideWidth := max(12, proseWidth-4)
			sideLabel := styleAgentMsgLabel.Render("⑂ Side")
			if s.Harness != "" {
				sideLabel += styleDim.Render(" · ") + harnessStyle(s.Harness).Render(string(s.Harness))
			}
			var statusBadge string
			switch s.Status {
			case "running":
				sp := styleRunBadge.Render("●")
				if spinnerChar != "" {
					sp = renderSpinner(spinnerChar, s.ChildTaskID)
				}
				statusBadge = sp + styleRunBadge.Render(" running…")
			case "done":
				statusBadge = styleToolOK.Render("✓ done")
			case "error":
				statusBadge = styleError.Render("✗ error")
			case "cancelled":
				statusBadge = styleDim.Render("○ cancelled")
			default:
				statusBadge = styleDim.Render(s.Status)
			}
			headerLeft := sidePrefix + sideLabel + "  " + statusBadge
			openHint := styleDim.Render("open ↗")
			headerWidth := proseWidth + 2
			if s.ChildTaskID != "" && lipgloss.Width(headerLeft)+lipgloss.Width(openHint)+3 <= headerWidth {
				headerLeft += "  " + openHint
			}
			sideHeader := appendHeaderTimestamp(headerLeft, item.Timestamp, now, headerWidth)
			if s.ChildTaskID != "" {
				sideOpens = append(sideOpens, sideOpenTarget{line: len(lines), taskID: s.ChildTaskID})
			}
			appendScoped(sideHeader)

			if promptTxt := strings.TrimSpace(s.Prompt); promptTxt != "" {
				wrapped, joins := wrapPlainJoins(promptTxt, sideWidth)
				var pLines []string
				var pMetas []mdLine
				for k, ln := range wrapped {
					pLines = append(pLines, sidePrefix+styleBold.Render(ln))
					pMetas = append(pMetas, mdLine{indent: 4, join: joins[k]})
				}
				appendScopedSel(pLines, pMetas)
			}

			if s.Status != "running" {
				if resTxt := trimAssistantText(s.Result); resTxt != "" {
					divLen := min(sideWidth, 28)
					appendScoped(sidePrefix + styleDivider.Render(strings.Repeat("┄", divLen)))
					var rLines []string
					var rMetas []mdLine
					if s.Status == "error" {
						wrapped, joins := wrapPlainJoins(resTxt, sideWidth)
						for k, ln := range wrapped {
							rLines = append(rLines, sidePrefix+styleError.Render(ln))
							rMetas = append(rMetas, mdLine{indent: 4, join: joins[k]})
						}
					} else {
						rendered, metas := renderMD(resTxt, sideWidth, true)
						for k, ln := range rendered {
							trimmed := strings.TrimPrefix(ln, "  ")
							rLines = append(rLines, sidePrefix+trimmed)
							if k < len(metas) {
								md := metas[k]
								ind := md.indent
								if strings.HasPrefix(ln, "  ") && ind >= 2 {
									ind -= 2
								}
								rMetas = append(rMetas, mdLine{indent: 4 + ind, join: md.join, skip: md.skip})
							} else {
								rMetas = append(rMetas, mdLine{indent: 4})
							}
						}
					}
					overflow := 0
					if len(rLines) > maxSideInlineResultLines {
						overflow = len(rLines) - maxSideInlineResultLines
						rLines = rLines[:maxSideInlineResultLines]
						rMetas = rMetas[:maxSideInlineResultLines]
					}
					appendScopedSel(rLines, rMetas)
					if overflow > 0 {
						if s.ChildTaskID != "" {
							sideOpens = append(sideOpens, sideOpenTarget{line: len(lines), taskID: s.ChildTaskID})
						}
						more := fmt.Sprintf("… (+%d more lines · open ↗)", overflow)
						appendScoped(sidePrefix + styleDim.Render(more))
					}
				}
			}

		case "error":
			appendScoped("")
			appendScopedSel(plainBlock("✗ "+item.Text, proseWidth, styleError))
		}
	}

	// Render faithful step checklist block while turn/background work/approval is active.
	elapsed := ""
	if isWorking {
		if !snap.RunningSince.IsZero() {
			elapsed = formatElapsed(snap.RunningSince, now)
		} else if lastUserIdx >= 0 && !items[lastUserIdx].Timestamp.IsZero() {
			elapsed = formatElapsed(items[lastUserIdx].Timestamp, now)
		}
	}
	if len(snap.Steps) > 0 && shouldShowChecklist(snap.Steps, isChecklistActive) {
		appendScoped(renderStepChecklist(snap.Task.ID, snap.Steps, snap.LatestThought, isWorking, elapsed, proseWidth, spinnerChar)...)
	} else if turnStreaming {
		appendScoped("")
		label := fmt.Sprintf("%s is working…", snap.Task.ActiveHarness)
		spinner := renderSpinner(spinnerChar, snap.Task.ID)
		if lipgloss.Width(spinner)+1+lipgloss.Width(label) > proseWidth {
			label = "Working…"
		}
		workBody := spinner + " " + styleThinking.Render(label)
		if gutterW == 0 && elapsed != "" && lipgloss.Width(workBody)+1+lipgloss.Width(elapsed) <= proseWidth {
			workBody += " " + styleRunBadge.Render(elapsed)
		}
		if room := proseWidth - lipgloss.Width(workBody) - 3; room >= 8 && snap.LatestThought != "" {
			workBody += styleThinking.Render(" · " + truncateDisplay(strings.Join(strings.Fields(snap.LatestThought), " "), room))
		}
		if inTurn {
			liveGutter := gutterBlank
			if gutterW > 0 && elapsed != "" {
				liveGutter = formatGutterSlot(elapsed, styleRunBadge, gutterW)
			}
			lines = append(lines, liveGutter+" "+turnRailStyle.Render("╰·")+" "+workBody)
			turnClosed = true
		} else {
			lines = append(lines, gutterBlank+"  "+workBody)
		}
	}

	if inTurn && !turnClosed {
		if isChecklistActive {
			if gutterW > 0 {
				liveGutter := gutterBlank
				if elapsed != "" {
					liveGutter = formatGutterSlot(elapsed, styleRunBadge, gutterW)
				} else if curTurnCloseMeta != "" {
					liveGutter = formatGutterSlot(curTurnCloseMeta, styleTurnDuration, gutterW)
				}
				if liveGutter != gutterBlank {
					lines = append(lines, liveGutter+" "+turnRailStyle.Render("╰·"))
					turnClosed = true
				}
			}
		} else {
			lines = append(lines, formatGutterSlot(curTurnCloseMeta, styleTurnDuration, gutterW)+" "+turnRailStyle.Render("╰─"))
		}
	}
	if len(spans) > 0 {
		last := &spans[len(spans)-1]
		last.endLine = len(lines)
		if isWorking && elapsed != "" {
			last.closeTag = elapsed
			last.closeLive = true
		}
	}

	if !isWorking {
		lines = append(lines, "")
	}
	padSels()
	return lines, spans, copies, sideOpens, sels
}

// plainBlock wraps text at width as two-space-indented lines in style, with their joins.
func plainBlock(text string, width int, style lipgloss.Style) ([]string, []mdLine) {
	wrapped, joins := wrapPlainJoins(text, width)
	lines := make([]string, len(wrapped))
	metas := make([]mdLine, len(wrapped))
	for k, ln := range wrapped {
		lines[k] = "  " + style.Render(ln)
		metas[k] = mdLine{indent: 2, join: joins[k]}
	}
	return lines, metas
}

// findStickyTurnSpan returns the turn whose user prompt has scrolled past topIdx
// while at least 4 rows of its answer remain visible below topIdx.
func findStickyTurnSpan(spans []timelineTurnSpan, topIdx int) (timelineTurnSpan, bool) {
	if topIdx <= 0 || len(spans) == 0 {
		return timelineTurnSpan{}, false
	}
	for i := len(spans) - 1; i >= 0; i-- {
		sp := spans[i]
		if sp.promptEnd <= topIdx && sp.endLine > topIdx+3 {
			return sp, true
		}
		if sp.headerLine < topIdx && sp.promptEnd > topIdx {
			return timelineTurnSpan{}, false
		}
	}
	return timelineTurnSpan{}, false
}

// renderStickyPromptLine renders the pinned single-line question header with a solid
// tinted background across the full prose width plus a bottom separator line, returning
// clickable X spans for jump & dismiss.
func renderStickyPromptLine(sp timelineTurnSpan, paneWidth, maxRightCol int) (line, sepLine string, startX, endX, hideStartX, hideEndX int) {
	gutterW := timelineLeftGutter(paneWidth)
	proseWidth := paneWidth - gutterW - 6
	if proseWidth > 94 {
		proseWidth = 94
	}
	if maxRightCol > 0 {
		if lim := maxRightCol - gutterW - 6; lim < proseWidth {
			proseWidth = lim
		}
	}
	if proseWidth < 16 {
		return "", "", 0, -1, 0, -1
	}

	var gutterStr, gutterBlank string
	if gutterW > 0 {
		gutterBlank = strings.Repeat(" ", gutterW)
		if sp.openTag != "" {
			gutterStr = formatGutterSlot(sp.openTag, styleDim, gutterW)
		} else {
			gutterStr = gutterBlank
		}
	}
	rail := " " + styleUserBar.Render("┃") + " "
	sepRail := " " + styleDivider.Render("│") + " "

	bgBadge := lipgloss.NewStyle().Bold(true).Foreground(colorAccent).Background(colorUserBg)
	bgText := lipgloss.NewStyle().Foreground(colorBright).Background(colorUserBg)
	bgClose := lipgloss.NewStyle().Foreground(colorMuted).Background(colorUserBg)

	oneLine := strings.Join(strings.Fields(sp.prompt), " ")

	// Cell total width: proseWidth + 2 = " You " (5) + " " (1) + snip + fill + " " (1) + "[✕] " (4)
	innerW := proseWidth + 2
	availPrompt := innerW - (5 + 1 + 1 + 4)
	if availPrompt < 6 {
		return "", "", 0, -1, 0, -1
	}
	snip := truncateDisplay(oneLine, availPrompt)
	fill := availPrompt - lipgloss.Width(snip)
	if fill < 0 {
		fill = 0
	}

	bar := bgBadge.Render(" You ") + bgText.Render(" "+snip+strings.Repeat(" ", fill)+" ") + bgClose.Render("[✕] ")
	line = gutterStr + rail + bar
	sepLine = gutterBlank + sepRail + styleDivider.Render(strings.Repeat("─", innerW))

	startX = gutterW + 3
	hideEndX = startX + innerW - 1
	hideStartX = hideEndX - 3
	endX = hideStartX - 1
	return line, sepLine, startX, endX, hideStartX, hideEndX
}

// applyTurnGutter places each turn's age below its timestamp and keeps the timing
// labels in view when part of the turn is scrolled out of the viewport.
func applyTurnGutter(visibleProse []string, spans []timelineTurnSpan, topIdx, paneWidth int, hasStickyHeader bool) []string {
	gutterW := timelineLeftGutter(paneWidth)
	if gutterW <= 0 || len(spans) == 0 || len(visibleProse) < 2 {
		return visibleProse
	}
	botIdx := topIdx + len(visibleProse) - 1
	gutterBlank := strings.Repeat(" ", gutterW)

	var out []string
	ensureCopy := func() {
		if out == nil {
			out = make([]string, len(visibleProse))
			copy(out, visibleProse)
		}
	}
	placeInBlank := func(visIdx int, tag string, st lipgloss.Style) bool {
		if tag == "" || visIdx < 0 || visIdx >= len(visibleProse) {
			return false
		}
		cur := visibleProse[visIdx]
		if out != nil {
			cur = out[visIdx]
		}
		if !strings.HasPrefix(cur, gutterBlank) {
			return false
		}
		ensureCopy()
		out[visIdx] = formatGutterSlot(tag, st, gutterW) + cur[gutterW:]
		return true
	}

	for _, sp := range spans {
		if sp.headerLine > botIdx {
			break
		}
		if sp.endLine <= topIdx {
			continue
		}
		closeLine := sp.endLine - 1

		openRow := sp.headerLine - topIdx
		if openRow < 0 {
			if hasStickyHeader {
				openRow = 0 // The pinned question already carries the timestamp.
			} else {
				for v := 0; v <= min(2, len(visibleProse)-2, closeLine-topIdx-1); v++ {
					if placeInBlank(v, sp.openTag, styleDim) {
						openRow = v
						break
					}
				}
			}
		}
		if openRow >= 0 && openRow+1 < closeLine-topIdx {
			placeInBlank(openRow+1, sp.ageTag, styleDim)
		}

		// Bottom-clipped turn: slide elapsed / duration into bottom-most visible gutter row.
		if closeLine > botIdx && sp.closeTag != "" {
			visStart := max(0, sp.headerLine-topIdx)
			visEnd := len(visibleProse) - 1
			if visEnd > visStart {
				st := styleTurnDuration
				if sp.closeLive {
					st = styleRunBadge
				}
				minV := max(visStart+1, visEnd-2)
				for v := visEnd; v >= minV; v-- {
					if placeInBlank(v, sp.closeTag, st) {
						break
					}
				}
			}
		}
	}

	if out != nil {
		return out
	}
	return visibleProse
}

// trimAssistantText drops leading and trailing blank lines (e.g. "\n\n" emitted by
// `agy acp` after tool bursts) while preserving indentation on non-empty lines.
func trimAssistantText(s string) string {
	norm := strings.ReplaceAll(s, "\r\n", "\n")
	raw := strings.Split(norm, "\n")
	start := 0
	for start < len(raw) && strings.TrimSpace(raw[start]) == "" {
		start++
	}
	end := len(raw)
	for end > start && strings.TrimSpace(raw[end-1]) == "" {
		end--
	}
	if start >= end {
		return ""
	}
	return strings.Join(raw[start:end], "\n")
}

// formatElapsed formats a live running duration cleanly (e.g. "8s", "1m05s", "1h02m").
func formatElapsed(start, now time.Time) string {
	if start.IsZero() {
		return ""
	}
	d := now.Sub(start)
	if d < 0 {
		d = 0
	}
	totalSec := int(d.Seconds())
	if totalSec < 60 {
		return fmt.Sprintf("%ds", totalSec)
	}
	mins := totalSec / 60
	secs := totalSec % 60
	if mins < 60 {
		return fmt.Sprintf("%dm%02ds", mins, secs)
	}
	hrs := mins / 60
	remMins := mins % 60
	return fmt.Sprintf("%dh%02dm", hrs, remMins)
}

// formatRelativeTime formats a message timestamp as a live, human-readable relative age
// (e.g., "just now", "24s ago", "1 minute ago", "10 minutes ago", "2 hours ago", "yesterday").
func formatRelativeTime(ts, now time.Time) string {
	if ts.IsZero() {
		return ""
	}
	d := now.Sub(ts)
	if d < 0 {
		d = 0
	}
	switch {
	case d < 15*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < 90*time.Second:
		return "1 minute ago"
	case d < 59*time.Minute+30*time.Second:
		mins := int((d + 30*time.Second) / time.Minute)
		if mins <= 1 {
			return "1 minute ago"
		}
		return fmt.Sprintf("%d minutes ago", mins)
	case d < 24*time.Hour:
		hrs := int(d.Hours())
		if hrs <= 1 {
			return "1 hour ago"
		}
		return fmt.Sprintf("%d hours ago", hrs)
	case d < 48*time.Hour:
		return "yesterday"
	case d < 30*24*time.Hour:
		days := int(d.Hours() / 24)
		return fmt.Sprintf("%d days ago", days)
	case d < 365*24*time.Hour:
		months := int(d.Hours() / (24 * 30))
		if months <= 1 {
			return "1 month ago"
		}
		return fmt.Sprintf("%d months ago", months)
	default:
		years := int(d.Hours() / (24 * 365))
		if years <= 1 {
			return "1 year ago"
		}
		return fmt.Sprintf("%d years ago", years)
	}
}

func appendHeaderTimestamp(header string, ts, now time.Time, maxWidth int) string {
	rel := formatRelativeTime(ts, now)
	if rel == "" {
		return header
	}
	clock := ts.Local().Format("15:04")
	if now.Sub(ts) >= 24*time.Hour {
		clock = ts.Local().Format("Jan 2 15:04")
	}
	fullSuffix := styleDim.Render(" · ") + styleMuted.Render(rel+" ("+clock+")")
	if lipgloss.Width(header)+lipgloss.Width(fullSuffix) <= maxWidth {
		return header + fullSuffix
	}
	shortSuffix := styleDim.Render(" · ") + styleMuted.Render(rel)
	if lipgloss.Width(header)+lipgloss.Width(shortSuffix) <= maxWidth {
		return header + shortSuffix
	}
	return header
}

func countRunningSubagents(subs []core.SubagentInfo) int {
	n := 0
	for _, s := range subs {
		if s.Status == "running" {
			n++
		}
	}
	return n
}

func shouldShowSubagents(subs []core.SubagentInfo) bool {
	return countRunningSubagents(subs) > 0
}

// isChildTaskActive reports whether a cross-harness child task should keep the
// below-composer sub-agent dock visible.
func isChildTaskActive(s manager.TaskSnapshot) bool {
	return s.Task.State == core.StateRunning || s.Task.State == core.StateNeedsInput
}

// countActiveChildTasks summarizes child task states for the sub-agent dock.
func countActiveChildTasks(children []manager.TaskSnapshot) (running, needsInput, done int) {
	for _, ch := range children {
		switch ch.Task.State {
		case core.StateRunning:
			running++
		case core.StateNeedsInput:
			needsInput++
		default:
			done++
		}
	}
	return running, needsInput, done
}

func shouldShowSubagentsDock(subs []core.SubagentInfo, children []manager.TaskSnapshot) bool {
	if countRunningSubagents(subs) > 0 {
		return true
	}
	running, needsInput, _ := countActiveChildTasks(children)
	return running+needsInput > 0
}

// childTasksForParent collects all non-archived descendant tasks of parentID via
// ParentTaskID links, skipping cycles, ordered by attention priority then recency.
func childTasksForParent(snaps []manager.TaskSnapshot, parentID string) []manager.TaskSnapshot {
	if parentID == "" || len(snaps) == 0 {
		return nil
	}
	byParent := make(map[string][]manager.TaskSnapshot)
	for _, s := range snaps {
		if s.Task.Archived || s.Task.ID == "" || s.Task.ParentTaskID == "" {
			continue
		}
		byParent[s.Task.ParentTaskID] = append(byParent[s.Task.ParentTaskID], s)
	}
	if len(byParent[parentID]) == 0 {
		return nil
	}

	visited := map[string]bool{parentID: true}
	queue := []string{parentID}
	var out []manager.TaskSnapshot
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range byParent[cur] {
			if visited[ch.Task.ID] {
				continue
			}
			visited[ch.Task.ID] = true
			out = append(out, ch)
			queue = append(queue, ch.Task.ID)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		pi, pj := out[i].Task.State.Priority(), out[j].Task.State.Priority()
		if pi != pj {
			return pi < pj
		}
		ti := out[i].LastMessageAt
		if ti.IsZero() {
			ti = out[i].Task.UpdatedAt
		}
		tj := out[j].LastMessageAt
		if tj.IsZero() {
			tj = out[j].Task.UpdatedAt
		}
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return out[i].Task.ID < out[j].Task.ID
	})
	return out
}

func childTaskActivity(ch manager.TaskSnapshot) string {
	singleLine := func(s string) string {
		return strings.Join(strings.Fields(s), " ")
	}
	switch ch.Task.State {
	case core.StateNeedsInput:
		if ch.PendingInput != nil {
			if title := singleLine(ch.PendingInput.Title); title != "" {
				return "waiting: " + title
			}
			if len(ch.PendingInput.Questions) > 0 {
				if q := singleLine(ch.PendingInput.Questions[0].Question); q != "" {
					return "waiting: " + q
				}
			}
			if det := singleLine(ch.PendingInput.Details); det != "" {
				return "waiting: " + det
			}
		}
		if note := singleLine(ch.Task.AttentionNote); note != "" {
			return "waiting: " + note
		}
		return "waiting for input"
	case core.StateError:
		if note := singleLine(ch.Task.AttentionNote); note != "" {
			return "error: " + note
		}
		if act := formatCompactActivity(ch.LastActivity); act != "" {
			return act
		}
		return "error"
	case core.StateRunning:
		if act := formatCompactActivity(ch.LastActivity); act != "" {
			return act
		}
		if th := singleLine(ch.LatestThought); th != "" {
			return "✦ " + th
		}
		return "✦ working…"
	default:
		if sum := singleLine(ch.Summary); sum != "" {
			return sum
		}
		if act := formatCompactActivity(ch.LastActivity); act != "" {
			return act
		}
		return "done"
	}
}

func childTaskElapsed(ch manager.TaskSnapshot, now time.Time) string {
	if ch.Task.State == core.StateRunning || (ch.Task.State == core.StateNeedsInput && !ch.RunningSince.IsZero()) {
		start := ch.RunningSince
		if start.IsZero() {
			start = ch.Task.UpdatedAt
		}
		if start.IsZero() {
			start = ch.Task.CreatedAt
		}
		return formatElapsed(start, now)
	}
	if !ch.LastMessageAt.IsZero() {
		return formatRelativeTime(ch.LastMessageAt, now)
	}
	if !ch.Task.UpdatedAt.IsZero() {
		return formatRelativeTime(ch.Task.UpdatedAt, now)
	}
	return ""
}

type subagentDockRow struct {
	isChild bool
	sub     core.SubagentInfo
	child   manager.TaskSnapshot
}

func renderSubagentsTree(subs []core.SubagentInfo, width int, spinnerChar string, maxRows int) []string {
	lines, _ := renderSubagentsDock(subs, nil, width, spinnerChar, maxRows, time.Now(), 0)
	return lines
}

func renderSubagentsDock(subs []core.SubagentInfo, children []manager.TaskSnapshot, width int, spinnerChar string, maxRows int, now time.Time, baseItemIdx int) ([]string, []dockRowHit) {
	var runningSubs []core.SubagentInfo
	doneCount := 0
	for _, s := range subs {
		switch s.Status {
		case "running":
			runningSubs = append(runningSubs, s)
		case "done":
			doneCount++
		}
	}
	var needsInputChildren, runningChildren []manager.TaskSnapshot
	for _, ch := range children {
		switch ch.Task.State {
		case core.StateNeedsInput:
			needsInputChildren = append(needsInputChildren, ch)
		case core.StateRunning:
			runningChildren = append(runningChildren, ch)
		default:
			doneCount++
		}
	}
	activeTotal := len(needsInputChildren) + len(runningSubs) + len(runningChildren)
	if activeTotal == 0 {
		count := len(subs) + len(children)
		if maxRows != 0 || count == 0 {
			return nil, nil
		}
		head := pluralize(count, "subagent", "subagents") + " · ↓ inspect"
		return []string{"  " + styleDim.Render(truncateDisplay(head, width-2))},
			[]dockRowHit{{y: 0, kind: dockItemSubagent, itemIndex: baseItemIdx}}
	}

	// Build unified active list in the exact order used by dockInspectItems:
	// 1. child tasks needing input, 2. running native subagents, 3. running child tasks.
	active := make([]subagentDockRow, 0, activeTotal)
	for _, ch := range needsInputChildren {
		active = append(active, subagentDockRow{isChild: true, child: ch})
	}
	for _, s := range runningSubs {
		active = append(active, subagentDockRow{sub: s})
	}
	for _, ch := range runningChildren {
		active = append(active, subagentDockRow{isChild: true, child: ch})
	}

	// Only render actively running / needs-input subagents (completed ones fold into header count).
	if maxRows < 0 {
		maxRows = 8
	}
	var visible []subagentDockRow
	if maxRows > 0 {
		visible = active
		if len(visible) > maxRows {
			visible = visible[:maxRows]
		}
	}

	runningTotal := len(runningSubs) + len(runningChildren)
	needsInputTotal := len(needsInputChildren)
	noun := "subagents"
	if activeTotal == 1 {
		noun = "subagent"
	}

	var lead, title string
	var titleStyle lipgloss.Style
	if runningTotal > 0 {
		lead = renderSpinner(spinnerChar, "subagents")
		titleStyle = styleRunBadge
		switch {
		case needsInputTotal > 0 && doneCount > 0:
			title = fmt.Sprintf("%d %s active (%d needs input, %d done)", activeTotal, noun, needsInputTotal, doneCount)
		case needsInputTotal > 0:
			title = fmt.Sprintf("%d %s active (%d needs input)", activeTotal, noun, needsInputTotal)
		case doneCount > 0:
			title = fmt.Sprintf("%d %s active (%d done)", activeTotal, noun, doneCount)
		default:
			title = fmt.Sprintf("%d %s active", activeTotal, noun)
		}
	} else {
		lead = stateIcon(spinBlocked, nil)
		titleStyle = styleWarnBadge
		verb := "need input"
		if needsInputTotal == 1 {
			verb = "needs input"
		}
		if doneCount > 0 {
			title = fmt.Sprintf("%d %s %s (%d done)", needsInputTotal, noun, verb, doneCount)
		} else {
			title = fmt.Sprintf("%d %s %s", needsInputTotal, noun, verb)
		}
	}
	title = titleStyle.Render(truncateDisplay(title, max(8, width-4-lipgloss.Width(lead))))
	headLine := fmt.Sprintf("  %s %s", lead, title)
	if hint := styleDim.Render("  ↓ inspect"); lipgloss.Width(headLine)+lipgloss.Width(hint) <= width {
		headLine += hint
	}
	out := []string{headLine}
	hits := []dockRowHit{{y: 0, kind: dockItemSubagent, itemIndex: baseItemIdx}}

	roleMax := max(12, width/3)
	if limit := max(4, width-7); roleMax > limit {
		roleMax = limit
	}
	for i, r := range visible {
		branch := "    "
		if i == 0 {
			branch = "  " + styleDim.Render("└ ")
		}
		if !r.isChild {
			s := r.sub
			roleText := truncateDisplay(strings.Join(strings.Fields(s.Role), " "), roleMax)
			glyph := renderSpinner(spinnerChar, nativeDockKey(s))
			roleStyled := styleText.Render(roleText)

			row := fmt.Sprintf("%s%s %s", branch, glyph, roleStyled)
			act := formatCompactActivity(s.Activity)
			if act == "" {
				act = "✦ working…"
			}
			avail := width - lipgloss.Width(row) - 4
			if avail >= 8 {
				row += styleDim.Render(" · ") + styleMuted.Render(truncateDisplay(act, avail))
			}
			out = append(out, row)
			hits = append(hits, dockRowHit{
				y:         len(out) - 1,
				kind:      dockItemSubagent,
				itemIndex: baseItemIdx + i,
			})
			continue
		}

		ch := r.child
		name := strings.Join(strings.Fields(ch.Task.Name), " ")
		if name == "" {
			name = ch.Task.ID
		}
		glyph := stateGlyph(ch.Task.State, spinnerChar, ch.Task.ID)
		prefix := branch + glyph + " "

		badgeStr := ""
		if h := string(ch.Task.ActiveHarness); h != "" {
			badgeStr = " " + harnessStyle(ch.Task.ActiveHarness).Render(h)
		}
		elapsedStr := ""
		if el := childTaskElapsed(ch, now); el != "" {
			elapsedStr = "  " + styleDim.Render(el)
		}
		availName := width - lipgloss.Width(prefix) - lipgloss.Width(badgeStr) - lipgloss.Width(elapsedStr)
		if availName < 6 && elapsedStr != "" {
			elapsedStr = ""
			availName = width - lipgloss.Width(prefix) - lipgloss.Width(badgeStr)
		}
		if availName < 6 && badgeStr != "" {
			badgeStr = ""
			availName = width - lipgloss.Width(prefix)
		}
		nameMax := max(12, width/3)
		if nameMax > availName {
			nameMax = max(1, availName)
		}
		row := prefix + styleText.Render(truncateDisplay(name, nameMax)) + badgeStr

		act := childTaskActivity(ch)
		availAct := width - lipgloss.Width(row) - lipgloss.Width(elapsedStr) - 3
		if act != "" && availAct >= 6 {
			actStyle := styleMuted
			switch ch.Task.State {
			case core.StateNeedsInput:
				actStyle = styleWarnBadge
			case core.StateError:
				actStyle = styleErrBadge
			}
			row += styleDim.Render(" · ") + actStyle.Render(truncateDisplay(act, availAct))
		}
		if elapsedStr != "" && lipgloss.Width(row)+lipgloss.Width(elapsedStr) <= width {
			row += elapsedStr
		}
		out = append(out, row)
		hits = append(hits, dockRowHit{
			y:           len(out) - 1,
			kind:        dockItemChildTask,
			childTaskID: ch.Task.ID,
			itemIndex:   baseItemIdx + i,
		})
	}
	return out, hits
}

func renderBgTasksTree(tasks []core.BgTaskInfo, width int, spinnerChar string, maxRows int) []string {
	if len(tasks) == 0 {
		return nil
	}
	if maxRows < 0 {
		maxRows = 4
	}
	noun := "tasks"
	if len(tasks) == 1 {
		noun = "task"
	}
	title := fmt.Sprintf("%d background %s running", len(tasks), noun)
	spinner := renderSpinner(spinnerChar, "background")
	headLine := "  " + spinner + " " + styleRunBadge.Render(truncateDisplay(title, max(8, width-4-lipgloss.Width(spinner))))
	if hint := styleDim.Render("  ↓ inspect"); lipgloss.Width(headLine)+lipgloss.Width(hint) <= width {
		headLine += hint
	}
	out := []string{headLine}
	if maxRows == 0 {
		return out
	}
	showN := min(len(tasks), maxRows)
	for i := 0; i < showN; i++ {
		t := tasks[i]
		branch := "    "
		if i == 0 {
			branch = "  " + styleDim.Render("└ ")
		}
		cmd := strings.Join(strings.Fields(t.Command), " ")
		if cmd == "" {
			cmd = t.ID
		}
		avail := max(10, width-lipgloss.Width(branch)-4)
		out = append(out, branch+styleRunBadge.Render("◷")+" "+styleText.Render(truncateDisplay(cmd, avail)))
	}
	return out
}

func shouldShowChecklist(steps []core.StepItem, isActive bool) bool {
	return isActive && len(steps) > 0
}

func renderStepChecklist(taskID string, steps []core.StepItem, latestThought string, isRunning bool, elapsed string, width int, spinnerChar string) []string {
	doneCount := 0
	for _, s := range steps {
		if s.Status == "done" {
			doneCount++
		}
	}
	lead := styleDim.Render("○")
	if isRunning {
		lead = renderSpinner(spinnerChar, taskID)
	}
	header := fmt.Sprintf("  %s %s", lead, styleMuted.Render(fmt.Sprintf("%d/%d steps", doneCount, len(steps))))
	if isRunning && elapsed != "" {
		header += styleDim.Render(" · ") + styleRunBadge.Render(elapsed)
	}
	if isRunning && strings.TrimSpace(latestThought) != "" {
		avail := max(12, width-lipgloss.Width(header)-4)
		snip := truncateDisplay(strings.Join(strings.Fields(latestThought), " "), avail)
		header += styleDim.Render(" · ") + styleText.Render(snip)
	}

	out := []string{"", header}
	for i, s := range steps {
		branch := "    "
		if i == 0 {
			branch = "  " + styleDim.Render("└ ")
		}
		var glyph, label string
		switch s.Status {
		case "done":
			glyph = styleToolOK.Render("✓")
			label = styleMuted.Render(truncateDisplay(s.Title, max(12, width-8)))
		case "in_progress":
			glyph = styleWarnBadge.Render("●")
			label = styleWarnBadge.Render(truncateDisplay(s.Title, max(12, width-8)))
		case "failed":
			glyph = styleToolErr.Render("✗")
			label = styleError.Render(truncateDisplay(s.Title, max(12, width-8)))
		default:
			glyph = styleDim.Render("○")
			label = styleDim.Render(truncateDisplay(s.Title, max(12, width-8)))
		}
		out = append(out, fmt.Sprintf("%s%s %s", branch, glyph, label))
	}
	return out
}

type toolBucketKind int

const (
	bucketSingle toolBucketKind = iota
	bucketExplore
	bucketEdit
)

func classifyToolBucket(name string) toolBucketKind {
	low := strings.ToLower(strings.TrimSpace(name))
	switch {
	case low == "read_file" || low == "view_file" || low == "read" || low == "grep" || low == "grep_search" ||
		low == "glob" || low == "find_by_name" || low == "list_dir" || low == "ls":
		return bucketExplore
	case low == "edit_file" || low == "write_file" || low == "edit" || low == "write" ||
		low == "multiedit" || low == "file_change" || low == "patch":
		return bucketEdit
	default:
		return bucketSingle
	}
}

func renderGroupedTools(tools []*manager.ToolEntry, proseWidth int, spinnerChar string) []string {
	var out []string
	for i := 0; i < len(tools); i++ {
		t := tools[i]
		kind := classifyToolBucket(t.Name)
		if kind == bucketSingle {
			out = append(out, renderSingleToolRow(t, proseWidth, spinnerChar))
			continue
		}

		// Collect contiguous run of same bucket kind (Explore or Edit).
		j := i
		seen := make(map[string]bool)
		var names []string
		anyRunning := false
		anyFailed := false
		for j < len(tools) && classifyToolBucket(tools[j].Name) == kind {
			cur := tools[j]
			if cur.Status == core.ToolRunning || cur.Status == core.ToolPending {
				anyRunning = true
			}
			if cur.Status == core.ToolFailed {
				anyFailed = true
			}
			if base := extractFileLabel(cur.Info); base != "" && !seen[base] {
				seen[base] = true
				names = append(names, base)
			}
			j++
		}
		count := len(names)
		if count == 0 {
			count = j - i
		}

		dot := styleToolOK.Render("●")
		verb := "Explored"
		if kind == bucketEdit {
			verb = "Edited"
		}
		if anyRunning {
			dot = toolSpinner(t, spinnerChar)
			if kind == bucketExplore {
				verb = "Exploring"
			} else {
				verb = "Editing"
			}
		} else if anyFailed {
			dot = styleToolErr.Render("●")
		}

		noun := "files"
		if count == 1 {
			noun = "file"
		}
		summary := ""
		if len(names) > 0 {
			show := names
			extra := 0
			if len(names) > 3 {
				show = names[:3]
				extra = len(names) - 3
			}
			listStr := strings.Join(show, ", ")
			if extra > 0 {
				listStr += fmt.Sprintf(", +%d", extra)
			}
			summary = " (" + listStr + ")"
		}
		countStr := fmt.Sprintf("%d %s", count, noun)
		maxSum := proseWidth - 2 - len(verb) - 1 - len(countStr)
		sumRendered := ""
		if summary != "" && maxSum >= 4 {
			sumRendered = styleDim.Render(truncateDisplay(summary, maxSum))
		}
		line := fmt.Sprintf("%s%s %s%s",
			toolLead(dot),
			styleBold.Render(verb),
			styleMuted.Render(countStr),
			sumRendered,
		)
		out = append(out, line)
		i = j - 1
	}
	return out
}

// toolLead indents a tool row. The spinner is a column wider than the dot it ends as, and takes it
// from the indent, so the row doesn't move.
func toolLead(glyph string) string {
	return strings.Repeat(" ", max(0, 3-lipgloss.Width(glyph))) + glyph + " "
}

// toolSpinner marks a tool call that's still running.
func toolSpinner(t *manager.ToolEntry, spinnerChar string) string {
	if spinnerChar == "" {
		return styleToolRun.Render("✦")
	}
	return renderSpinner(spinnerChar, t.ID)
}

func renderSingleToolRow(t *manager.ToolEntry, proseWidth int, spinnerChar string) string {
	if t == nil {
		return ""
	}
	var glyph string
	switch t.Status {
	case core.ToolCompleted:
		glyph = styleToolOK.Render("●")
	case core.ToolFailed:
		glyph = styleToolErr.Render("✗")
	default:
		glyph = toolSpinner(t, spinnerChar)
	}
	icon := toolDomainIcon(t.Name, t.Info)
	info := strings.Join(strings.Fields(t.Info), " ")
	if classifyToolBucket(t.Name) != bucketSingle {
		if base := extractFileLabel(info); base != "" {
			info = base
		}
	}
	maxInfo := max(8, proseWidth-lipgloss.Width(t.Name)-11)
	row := styleMuted.Render(icon + " " + t.Name)
	if info != "" {
		row += " " + styleDim.Render(truncateDisplay(info, maxInfo))
	}
	return toolLead(glyph) + row
}

func extractFileLabel(info string) string {
	info = strings.TrimSpace(info)
	if info == "" {
		return ""
	}
	// Strip surrounding quotes or trailing line suffixes if present.
	info = strings.Trim(info, `"'`)
	if idx := strings.IndexAny(info, " \t"); idx > 0 {
		info = info[:idx]
	}
	base := filepath.Base(info)
	if base == "." || base == "/" || base == "" {
		return ""
	}
	return base
}

func splitOrderedList(s string) (prefix, body string, ok bool) {
	i := 0
	for i < len(s) && i < 4 && unicode.IsDigit(rune(s[i])) {
		i++
	}
	if i == 0 || i+1 >= len(s) || (s[i] != '.' && s[i] != ')') || s[i+1] != ' ' {
		return "", "", false
	}
	return s[:i+2], s[i+2:], true
}

func wrapPlain(text string, width int) []string {
	lines, _ := wrapPlainJoins(text, width)
	return lines
}

// wrapPlainJoins is wrapPlain with how each line joins the one before: a line break where the
// text had one, a space where it wrapped between words, nothing where it broke a long word.
func wrapPlainJoins(text string, width int) ([]string, []selJoin) {
	if width <= 4 {
		return []string{text}, []selJoin{joinBreak}
	}
	var result []string
	var joins []selJoin
	for _, paragraph := range strings.Split(text, "\n") {
		if strings.TrimSpace(paragraph) == "" {
			result = append(result, "")
			joins = append(joins, joinBreak)
			continue
		}
		words := strings.Fields(paragraph)
		cur := ""
		join := joinBreak // the paragraph's first line
		flush := func(line string, next selJoin) {
			result = append(result, line)
			joins = append(joins, join)
			join = next
		}
		for _, w := range words {
			if cur == "" {
				cur = w
			} else if ansi.StringWidth(cur)+1+ansi.StringWidth(w) <= width {
				cur += " " + w
			} else {
				flush(cur, joinSpace)
				cur = w
			}
			// A word wider than the line breaks at the last whole character that fits; widths
			// are display cells, so CJK and emoji (two cells each) don't overflow.
			for ansi.StringWidth(cur) > width {
				head, cols := 0, 0
				for i, r := range cur {
					if rw := ansi.StringWidth(string(r)); cols+rw > width {
						head = i
						break
					} else {
						cols += rw
					}
				}
				if head == 0 {
					_, head = utf8.DecodeRuneInString(cur) // never stall on one over-wide character
				}
				flush(cur[:head], joinTight)
				cur = cur[head:]
			}
		}
		if cur != "" {
			flush(cur, joinBreak)
		}
	}
	if len(result) == 0 {
		return []string{""}, []selJoin{joinBreak}
	}
	return result, joins
}

// truncateDisplay trims s to at most maxCols visual terminal cells (handles CJK/wide runes).
func truncateDisplay(s string, maxCols int) string {
	if maxCols <= 1 {
		return ""
	}
	if lipgloss.Width(s) <= maxCols {
		return s
	}
	if strings.Contains(s, "\x1b") {
		// Styled text: cut by visible cells and keep its escape sequences whole.
		return clipANSIWidth(s, maxCols-1) + "…"
	}
	var b strings.Builder
	cols := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if cols+rw > maxCols-1 {
			break
		}
		b.WriteRune(r)
		cols += rw
	}
	b.WriteRune('…')
	return b.String()
}

// formatCompactActivity turns verbose status strings like "Running · execute: go test ./..."
// or "External · thinking…" into crisp, icon-led single-line labels ("⌘ go test ./...", "✦ thinking…").
func formatCompactActivity(raw string) string {
	s := strings.Join(strings.Fields(raw), " ")
	if s == "" {
		return ""
	}
	// Already starts with one of our semantic single-cell icons.
	for _, pfx := range []string{"⌘ ", "✎ ", "◎ ", "✦ ", "◈ ", "◷ ", "▲ ", "✗ ", "❖ ", "🌐 "} {
		if strings.HasPrefix(s, pfx) {
			return s
		}
	}

	if strings.HasPrefix(s, "Bg · ") {
		return "◷ " + strings.TrimSpace(strings.TrimPrefix(s, "Bg · "))
	}
	if strings.HasPrefix(s, "Error · ") {
		return "✗ " + strings.TrimSpace(strings.TrimPrefix(s, "Error · "))
	}
	if strings.HasPrefix(s, "Needs input · ") {
		return "▲ " + strings.TrimSpace(strings.TrimPrefix(s, "Needs input · "))
	}

	// Strip noisy prefixes before classifying the underlying tool/state.
	for _, pfx := range []string{"Running · ", "External · ", "Auto-approved · "} {
		if strings.HasPrefix(s, pfx) {
			s = strings.TrimSpace(strings.TrimPrefix(s, pfx))
			break
		}
	}

	low := strings.ToLower(s)
	switch {
	case low == "thinking..." || low == "thinking…" || low == "thinking":
		return "✦ thinking…"
	case low == "streaming response..." || low == "streaming response…":
		return "✦ writing…"
	case low == "running..." || low == "running…" || low == "working..." || low == "working…" || low == "active":
		return "✦ working…"
	case strings.HasPrefix(low, "step "):
		return "✦ " + s
	case strings.Contains(low, "subagent"):
		return "◈ " + s
	case strings.Contains(low, "queued"):
		return "✦ " + s
	}

	// Parse "<tool>: <arg>" or "<tool> <arg>" patterns (e.g. "execute: DXH_...", "read_file app.go").
	tool, arg := s, ""
	if colon := strings.Index(s, ":"); colon > 0 && colon <= 24 && !strings.ContainsAny(s[:colon], " /\\") {
		tool = strings.TrimSpace(s[:colon])
		arg = strings.TrimSpace(s[colon+1:])
	} else if sp := strings.IndexByte(s, ' '); sp > 0 && sp <= 24 {
		cand := s[:sp]
		if strings.ContainsRune(cand, '_') || isKnownToolVerb(strings.ToLower(cand)) {
			tool = cand
			arg = strings.TrimSpace(s[sp+1:])
		}
	}

	lowTool := strings.ToLower(tool)
	if isShellTool(lowTool) {
		if arg != "" {
			return "⌘ " + arg
		}
		return "⌘ " + tool
	}
	if classifyToolBucket(lowTool) == bucketEdit {
		if arg != "" {
			return "✎ " + compactToolPath(arg)
		}
		return "✎ " + tool
	}
	if classifyToolBucket(lowTool) == bucketExplore {
		if arg != "" {
			return "◎ " + compactToolPath(arg)
		}
		return "◎ " + tool
	}
	if strings.Contains(lowTool, "subagent") || lowTool == "agent" || lowTool == "task" {
		if arg != "" {
			return "◈ " + arg
		}
		return "◈ " + tool
	}
	if strings.Contains(lowTool, "web") || strings.Contains(lowTool, "browser") || strings.Contains(lowTool, "search") {
		if arg != "" {
			return "◎ " + arg
		}
		return "◎ " + tool
	}
	return s
}

func isShellTool(lowTool string) bool {
	switch lowTool {
	case "execute", "exec", "shell", "bash", "sh", "zsh", "run_command", "terminal", "command", "cmd":
		return true
	}
	return strings.Contains(lowTool, "command") || strings.Contains(lowTool, "shell")
}

func isKnownToolVerb(lowTool string) bool {
	if isShellTool(lowTool) {
		return true
	}
	return classifyToolBucket(lowTool) != bucketSingle
}

func compactToolPath(arg string) string {
	arg = strings.TrimSpace(arg)
	if strings.Contains(arg, "/") && !strings.Contains(arg, " ") {
		if b := filepath.Base(arg); b != "" && b != "." && b != "/" {
			return b
		}
	}
	return arg
}

// toolDomainIcon classifies coding, subagent, and computer-control tools cleanly.
func toolDomainIcon(name, info string) string {
	hay := strings.ToLower(name + " " + info)
	switch {
	case strings.Contains(hay, "mail") || strings.Contains(hay, "gmail") || strings.Contains(hay, "inbox"):
		return "✉"
	case strings.Contains(hay, "browser") || strings.Contains(hay, "playwright") || strings.Contains(hay, "web_search") || strings.Contains(hay, "screenshot") || strings.Contains(hay, "navigate"):
		return "🌐"
	case strings.Contains(hay, "dxh_") || strings.Contains(hay, "subagent") || strings.Contains(hay, "invoke_subagent") || strings.EqualFold(name, "agent") || strings.EqualFold(name, "task"):
		return "◈"
	case strings.Contains(hay, "edit") || strings.Contains(hay, "write") || strings.Contains(hay, "file_change") || strings.Contains(hay, "patch"):
		return "✎"
	case strings.Contains(hay, "read") || strings.Contains(hay, "view") || strings.Contains(hay, "grep") || strings.Contains(hay, "find") || strings.Contains(hay, "glob"):
		return "◎"
	case strings.Contains(hay, "shell") || strings.Contains(hay, "bash") || strings.Contains(hay, "run_command") || strings.Contains(hay, "osascript") || strings.Contains(hay, "terminal"):
		return "⌘"
	default:
		return "·"
	}
}

// padRightDisplay truncates or right-pads s to exactly width visual terminal cells.
func padRightDisplay(s string, width int) string {
	s = truncateDisplay(s, width)
	w := lipgloss.Width(s)
	if w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}
