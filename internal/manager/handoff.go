package manager

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dexianta/dxh/internal/core"
)

const (
	handoffMaxTurns          = 8     // recent user/assistant turns included verbatim (budget-capped)
	handoffHotTurns          = 2     // most recent turns get fuller multi-line char budgets
	handoffHotUserChars      = 1500
	handoffHotAssistantChars = 2500
	handoffWarmUserChars     = 600
	handoffWarmAssistantChars = 900
	handoffInitialGoalChars  = 400
	handoffErrorChars        = 400
	handoffSideChars         = 400
	handoffTotalMaxChars     = 14000 // ~3.5k tokens ceiling so handoffs stay crisp and fast
)

type handoffTurn struct {
	user      string
	assistant []string
	harness   core.Harness
	tools     []*ToolEntry
	errors    []string
	sides     []*core.SideSubagentUpdate
}

type handoffMeta struct {
	steps          []core.StepItem
	transcriptPath string
}

func buildHandoffText(taskName string, from core.Harness, cwd string, timeline []TimelineItem) string {
	return buildHandoffTextWithMeta(taskName, from, cwd, timeline, handoffMeta{})
}

func buildHandoffTextWithMeta(taskName string, from core.Harness, cwd string, timeline []TimelineItem, meta handoffMeta) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Handoff context from previous %s session for task %q (cwd: %s):\n", from, taskName, cwd)

	// 1. Active step checklist (if any), so the next harness knows what is done vs pending.
	if len(meta.steps) > 0 {
		b.WriteString("\n## Current steps\n")
		for _, st := range meta.steps {
			title := core.OneLine(st.Title, 140)
			if title == "" {
				continue
			}
			fmt.Fprintf(&b, "- [%s] %s\n", st.Status, title)
		}
	}

	turns := groupHandoffTurns(timeline)
	omittedTurns := 0
	if len(turns) > handoffMaxTurns {
		omittedTurns = len(turns) - handoffMaxTurns
		// Preserve the very first user prompt as the overarching goal when earlier turns are trimmed.
		if firstGoal := strings.TrimSpace(turns[0].user); firstGoal != "" {
			b.WriteString("\n## Initial goal\n")
			b.WriteString(truncateHandoffText(firstGoal, handoffInitialGoalChars))
			b.WriteString("\n")
		}
		turns = turns[omittedTurns:]
	}

	truncatedAny := omittedTurns > 0
	if len(turns) > 0 {
		if omittedTurns > 0 {
			fmt.Fprintf(&b, "\n## Recent conversation (%d earlier turns omitted)\n", omittedTurns)
		} else {
			b.WriteString("\n## Recent conversation\n")
		}
		// Render turns, enforcing an overall char budget while guaranteeing the newest turns fit.
		rendered := make([]string, len(turns))
		for i, tr := range turns {
			hot := i >= len(turns)-handoffHotTurns
			userCap, asstCap := handoffWarmUserChars, handoffWarmAssistantChars
			if hot {
				userCap, asstCap = handoffHotUserChars, handoffHotAssistantChars
			}
			chunk, didTrunc := renderHandoffTurn(tr, from, cwd, userCap, asstCap)
			if didTrunc {
				truncatedAny = true
			}
			rendered[i] = chunk
		}

		// Keep as many recent turns as fit within handoffTotalMaxChars (always keeping the latest turn).
		budget := handoffTotalMaxChars - b.Len()
		if budget < 2000 {
			budget = 2000
		}
		keepFrom := len(rendered) - 1
		used := len(rendered[keepFrom])
		for i := len(rendered) - 2; i >= 0; i-- {
			if used+len(rendered[i]) > budget {
				truncatedAny = true
				break
			}
			used += len(rendered[i])
			keepFrom = i
		}
		if keepFrom > 0 {
			fmt.Fprintf(&b, "(... %d additional turns trimmed to stay concise ...)\n\n", keepFrom)
		}
		for i := keepFrom; i < len(rendered); i++ {
			b.WriteString(rendered[i])
		}
	} else {
		b.WriteString("\n## Recent conversation\n")
	}

	// 3. Point to the prior transcript on disk whenever history was omitted/truncated (or long)
	// so the receiving harness can grep/read deeper details on demand.
	if tp := strings.TrimSpace(meta.transcriptPath); tp != "" && (truncatedAny || len(timeline) > 0) {
		b.WriteString("\n## Earlier transcript\n")
		fmt.Fprintf(&b, "Full prior %s transcript (read/search on demand if deeper details are needed): %s\n", from, tp)
	}

	return b.String()
}

func groupHandoffTurns(timeline []TimelineItem) []handoffTurn {
	var turns []handoffTurn
	var cur *handoffTurn
	ensureTurn := func(h core.Harness) *handoffTurn {
		if cur == nil {
			turns = append(turns, handoffTurn{harness: h})
			cur = &turns[len(turns)-1]
		}
		return cur
	}
	for _, it := range timeline {
		switch it.Kind {
		case "user":
			txt := strings.TrimSpace(it.Text)
			if txt == "" {
				continue
			}
			turns = append(turns, handoffTurn{user: txt, harness: it.Harness})
			cur = &turns[len(turns)-1]
		case "assistant":
			txt := strings.TrimSpace(it.Text)
			if txt == "" {
				continue
			}
			t := ensureTurn(it.Harness)
			if it.Harness != "" {
				t.harness = it.Harness
			}
			t.assistant = append(t.assistant, txt)
		case "tool":
			if it.Tool == nil {
				continue
			}
			t := ensureTurn(it.Harness)
			t.tools = append(t.tools, it.Tool)
		case "error":
			txt := strings.TrimSpace(it.Text)
			if txt == "" {
				continue
			}
			t := ensureTurn(it.Harness)
			t.errors = append(t.errors, txt)
		case "side":
			if it.Side == nil {
				continue
			}
			t := ensureTurn(it.Harness)
			t.sides = append(t.sides, it.Side)
		}
	}
	return turns
}

func renderHandoffTurn(tr handoffTurn, fallbackHarness core.Harness, cwd string, userCap, asstCap int) (string, bool) {
	var b strings.Builder
	truncated := false
	if tr.user != "" {
		u := truncateHandoffText(tr.user, userCap)
		if len(u) < len(tr.user) {
			truncated = true
		}
		b.WriteString("### User\n")
		b.WriteString(u)
		b.WriteString("\n")
	}
	if summary := summarizeHandoffTools(tr.tools, cwd); summary != "" {
		b.WriteString(summary)
		b.WriteString("\n")
	}
	if len(tr.assistant) > 0 {
		h := tr.harness
		if h == "" {
			h = fallbackHarness
		}
		joined := strings.Join(tr.assistant, "\n\n")
		a := truncateHandoffText(joined, asstCap)
		if len(a) < len(joined) {
			truncated = true
		}
		fmt.Fprintf(&b, "### %s\n%s\n", h, a)
	}
	for _, sd := range tr.sides {
		res := strings.TrimSpace(sd.Result)
		if res != "" {
			fmt.Fprintf(&b, "- Side sub-agent (%s · %s): %s → %s\n",
				sd.Harness, sd.Status, core.OneLine(sd.Prompt, 120), core.OneLine(res, handoffSideChars))
		} else {
			fmt.Fprintf(&b, "- Side sub-agent (%s · %s): %s\n",
				sd.Harness, sd.Status, core.OneLine(sd.Prompt, 160))
		}
	}
	for _, errTxt := range tr.errors {
		fmt.Fprintf(&b, "- Error: %s\n", core.OneLine(errTxt, handoffErrorChars))
	}
	b.WriteString("\n")
	return b.String(), truncated
}

// summarizeHandoffTools collapses a turn's raw tool calls into a compact, high-signal
// summary of edited files, read files, commands run, and any failures.
func summarizeHandoffTools(tools []*ToolEntry, cwd string) string {
	if len(tools) == 0 {
		return ""
	}
	var edited, readFiles, cmds, failed []string
	seenEdit := make(map[string]bool)
	seenRead := make(map[string]bool)
	seenCmd := make(map[string]bool)

	shortPath := func(raw string) string {
		s := strings.TrimSpace(raw)
		if s == "" {
			return ""
		}
		if cwd != "" && strings.HasPrefix(s, cwd) {
			if rel, err := filepath.Rel(cwd, s); err == nil && !strings.HasPrefix(rel, "..") {
				s = rel
			}
		}
		return core.OneLine(s, 64)
	}

	for _, t := range tools {
		name := strings.ToLower(strings.TrimSpace(t.Name))
		info := strings.TrimSpace(t.Info)
		if t.Status == core.ToolFailed {
			label := strings.TrimSpace(t.Name + " " + core.OneLine(info, 80))
			if label != "" && len(failed) < 4 {
				failed = append(failed, label)
			}
			continue
		}
		switch {
		case strings.Contains(name, "edit") || strings.Contains(name, "write") || strings.Contains(name, "patch") || name == "replace_file_content" || name == "multi_replace_file_content":
			if p := shortPath(info); p != "" && !seenEdit[p] {
				seenEdit[p] = true
				edited = append(edited, p)
			}
		case strings.Contains(name, "read") || strings.Contains(name, "view") || strings.Contains(name, "open"):
			if p := shortPath(info); p != "" && !seenRead[p] {
				seenRead[p] = true
				readFiles = append(readFiles, p)
			}
		case strings.Contains(name, "bash") || strings.Contains(name, "shell") || strings.Contains(name, "command") || name == "exec" || name == "execute":
			if c := core.OneLine(info, 72); c != "" && !seenCmd[c] {
				seenCmd[c] = true
				cmds = append(cmds, c)
			}
		}
	}

	var parts []string
	if len(edited) > 0 {
		parts = append(parts, "edited "+joinCapped(edited, 8))
	}
	if len(cmds) > 0 {
		parts = append(parts, "ran "+joinCapped(cmds, 4))
	}
	if len(failed) > 0 {
		parts = append(parts, "failed "+joinCapped(failed, 4))
	}
	if len(edited) == 0 && len(cmds) == 0 && len(readFiles) > 0 {
		parts = append(parts, "read "+joinCapped(readFiles, 6))
	} else if len(readFiles) > 0 {
		parts = append(parts, fmt.Sprintf("read %d file(s)", len(readFiles)))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("- Tools (%d calls)", len(tools))
	}
	return fmt.Sprintf("- Tools (%d): %s", len(tools), strings.Join(parts, " · "))
}

func joinCapped(items []string, limit int) string {
	if len(items) <= limit {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s (+%d more)", strings.Join(items[:limit], ", "), len(items)-limit)
}

// truncateHandoffText preserves multi-line readability and, when over limit, keeps both
// the opening (60%) and closing (35%) so plans and final conclusions aren't lost.
func truncateHandoffText(s string, maxChars int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxChars || maxChars < 40 {
		return s
	}
	headLen := (maxChars * 60) / 100
	tailLen := (maxChars * 35) / 100
	head := strings.TrimRight(string(runes[:headLen]), " \t\n")
	tail := strings.TrimLeft(string(runes[len(runes)-tailLen:]), " \t\n")
	return head + "\n... [truncated] ...\n" + tail
}
