package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dexianta/dxh/internal/core"
)

type hqDetailField struct {
	text     string
	style    lipgloss.Style
	lead     string // drawn before the first line; the others are indented to match
	maxLines int    // 0: as many as it takes
	body     bool   // free text: kept whole, and the first to be cut when the card is short
}

type hqDetail struct {
	title, hint string
	badge       string // already styled, shown after the title
	fields      []hqDetailField
	tall        bool // may use the whole height beside the box
}

func (d *hqDetail) add(text string, style lipgloss.Style) {
	if strings.TrimSpace(text) != "" {
		d.fields = append(d.fields, hqDetailField{text: text, style: style})
	}
}

func hqNodeDetail(node hqSideNode, spin string) hqDetail {
	var d hqDetail
	switch node.kind {
	case hqNodeMain, hqNodeAgent:
		it := node.session
		role := "SUB-AGENT"
		d.hint = "Click to open · Esc returns to Main"
		if it.isMain {
			role, d.hint = "MAIN", "Click to return to Main"

		}
		status := "idle"
		switch {
		case it.snap.Task.State == core.StateError:
			status = "error"
		case it.snap.Task.State == core.StateNeedsInput:
			status = "needs input"
		case it.needsReply:
			status = "needs reply"
		case it.working:
			status, d.badge = "working", renderSpinner(spin, it.snap.Task.ID)
		case it.unread:
			status, d.badge = "unread", stateIcon(spinUnread, nil)
		}
		d.title = "◈ " + role + " · " + status
		d.add(it.title, styleBold)
		if it.snap.PendingInput != nil {
			input := it.snap.PendingInput
			d.add(input.Title, styleWarnBadge)
			if input.Details != input.Title {
				d.add(input.Details, styleText)
			}
			for _, question := range input.Questions {
				d.add(question.Question, styleWarnBadge)
			}
		} else {
			summary := it.summary
			if it.snap.LastAssistant != "" && !it.working && !it.blocked() {
				summary = it.snap.LastAssistant
			}
			d.add(summary, styleText)
		}
		if len(node.topics) > 1 {
			titles := make([]string, 0, len(node.topics))
			for _, tp := range node.topics {
				titles = append(titles, tp.Title)
			}
			d.add(fmt.Sprintf("Topics (%d): %s", len(titles), strings.Join(titles, " · ")), styleMuted)
		} else if node.topic != nil {
			d.add("Topic: "+node.topic.Title, styleMuted)
		} else if !it.isMain {
			d.add("Topic: none (unlinked)", styleDim)
		}
		if it.snap.LastUser != "" {
			d.add("Ask: "+it.snap.LastUser, styleMuted)
		}
		task := it.snap.Task
		model, effort := displayModelEffort(task.ActiveHarness, task.Model, task.Effort)
		permission := "auto"
		if task.PermissionMode == core.PermAsk {
			permission = "ask"
		}
		var meta []string
		for _, field := range []string{string(task.ActiveHarness), model, effort, permission, it.elapsed} {
			if field != "" {
				meta = append(meta, field)
			}
		}
		d.add(strings.Join(meta, " · "), styleMuted)
		d.add(shortenPath(task.Cwd), styleDim)
	case hqNodeTopic:
		it := node.topic
		if it.state == hqTopicWorking {
			d.title, d.badge = "◈ working", renderSpinner(spin, it.Slug)
		} else {
			label := string(it.state)
			if it.state == hqTopicState(core.HQTopicParked) {
				label = "paused"
			}
			d.title, d.badge = "◈ "+label, stateIcon(hqTopicSpinState(it.state), nil)
		}
		d.hint = pluralize(it.EntryCount, "entry", "entries") + " · / history"
		d.add(it.Title, styleBold)
		d.add(it.Summary, styleText)
		if it.NextStep != "" {
			d.add("Next: "+it.NextStep, styleMuted)
		}
		for _, question := range it.OpenQuestions {
			d.add("Open: "+question, styleWarnBadge)
		}
		for _, decision := range it.Decisions[max(0, len(it.Decisions)-2):] {
			d.add("Decision: "+decision, styleMuted)
		}
		for _, ref := range it.Refs {
			d.add("Ref: "+ref, styleDim)
		}
		if len(it.agents) > 0 {
			names := make([]string, 0, len(it.agents))
			for _, ag := range it.agents {
				st := ""
				switch {
				case ag.blocked():
					st = " (needs you)"
				case ag.working:
					st = " (working)"
				case ag.unread:
					st = " (unread)"
				}
				names = append(names, ag.title+st)
			}
			d.add(fmt.Sprintf("Sub-agents (%d): %s", len(names), strings.Join(names, " · ")), styleMuted)
		}
		d.add(it.Slug, styleDim)
	case hqNodeSharedAgents:
		d.title = "◈ SHARED SUB-AGENTS"
		d.hint = "Click or press ↵ to open · 1–9 jumps directly"
		if node.topic != nil {
			d.add(node.topic.Title, styleBold)
		}
		for _, ref := range node.shared {
			ag := ref.session
			status := "idle"
			switch {
			case ag.blocked():
				status = "needs you"
			case ag.working:
				status = "working"
			case ag.unread:
				status = "unread"
			}
			prefix := ""
			if ref.number >= 1 && ref.number <= 9 {
				prefix = fmt.Sprintf("[%d] ", ref.number)
			}
			meta := strings.TrimSpace(strings.Join([]string{status, string(ag.provider), ag.elapsed}, " · "))
			d.add(prefix+ag.title+" — "+meta, styleText)
		}
	case hqNodeNative:
		sub := *node.native
		status := sub.Status
		if status == "running" {
			status, d.badge = "working", renderSpinner(spin, node.key)
		}
		d.title, d.hint = "◈ NATIVE SUB-AGENT · "+status, "Click or press ↵ to inspect"
		d.add(nativeAgentTitle(sub), styleBold)
		d.add(sub.Activity, styleText)
		d.add(sub.Type, styleMuted)
	case hqNodeOtherTopics:
		d.title, d.hint = "◈ OTHER TOPICS", "Click or press ↵ to toggle"
		d.add("Open topics from this project.", styleMuted)
	case hqNodeHistory:
		d.title, d.hint = "◈ HISTORY", "Click or press / to search"
		if node.doneTopics > 0 {
			d.add(pluralize(node.doneTopics, "done topic", "done topics"), styleText)
		}
		d.add("Search topics, decisions, and past work.", styleMuted)
	}
	return d
}

// Each detail line wraps between complete words. A token wider than the
// entire card (such as a long path) is trimmed cleanly while keeping its tail.
func wrapHQDetail(text string, width int) []string {
	var lines []string
	for _, paragraph := range strings.Split(ansi.Strip(text), "\n") {
		words := strings.Fields(paragraph)
		for i, word := range words {
			word = stripTerminalControl(word)
			if lipgloss.Width(word) > width {
				if strings.Contains(word, "/") {
					word = truncateLeft(word, width)
				} else {
					word = truncateDisplay(word, width)
				}
			}
			words[i] = word
		}
		lines = append(lines, wrapPlain(strings.Join(words, " "), width)...)
	}
	return lines
}

func (f hqDetailField) render(width int) []string {
	width -= lipgloss.Width(f.lead)
	var lines []string
	if f.body {
		for _, paragraph := range strings.Split(strings.TrimSpace(ansi.Strip(f.text)), "\n") {
			lines = append(lines, wrapPlain(stripTerminalControl(strings.ReplaceAll(paragraph, "\t", " ")), width)...)
		}
	} else {
		lines = wrapHQDetail(f.text, width)
	}
	if f.maxLines > 0 && len(lines) > f.maxLines {
		last := truncateDisplay(lines[f.maxLines-1], width-1)
		lines = append(lines[:f.maxLines-1:f.maxLines-1], strings.TrimSuffix(last, "…")+"…")
	}
	for i, line := range lines {
		lead := f.lead
		if i > 0 {
			lead = strings.Repeat(" ", lipgloss.Width(f.lead))
		}
		lines[i] = lead + f.style.Render(line)
	}
	return lines
}

func (d hqDetail) renderBody(width, maxRows int) []string {
	if maxRows < 1 {
		return nil
	}
	rows, over := make([][]string, len(d.fields)), -maxRows
	for i, field := range d.fields {
		rows[i] = field.render(width)
		over += len(rows[i])
	}
	// Free text gives up lines before what follows it is lost, then the fields with a limit
	// go down to a line each.
	shorten := func(i, lines int) {
		if over > 0 && len(rows[i]) > lines {
			field := d.fields[i]
			field.maxLines = max(lines, len(rows[i])-over)
			over -= len(rows[i]) - field.maxLines
			rows[i] = field.render(width)
		}
	}
	for _, lines := range []int{3, 1} {
		for i, field := range d.fields {
			if field.body {
				shorten(i, lines)
			}
		}
		for i := len(d.fields) - 1; i >= 0; i-- {
			if d.fields[i].maxLines > 0 {
				shorten(i, 1)
			}
		}
	}
	body := slices.Concat(rows...)
	if len(body) > maxRows {
		body[maxRows-1] = styleDim.Render("…")
		body = body[:maxRows]
	}
	return body
}

func renderHQInlineDetail(detail hqDetail, width, maxRows int) []string {
	if width < 16 || maxRows < 3 {
		return nil
	}
	inner := width - 2
	// The title shares the body budget so it can also wrap in the drawer.
	title := hqDetailField{text: detail.title, style: styleSectionHead}
	if detail.badge != "" {
		title.lead = detail.badge + " "
	}
	detail.fields = append([]hqDetailField{title}, detail.fields...)
	out := []string{" " + styleDivider.Render(strings.Repeat("─", inner))}
	for _, row := range detail.renderBody(inner, maxRows-1) {
		out = append(out, " "+row)
	}
	return out
}

func (m *Model) hqSideDetail(nodes []hqSideNode, cronRows []cronRow, notes []core.ParkedItem, spin string, needHit bool) (hqDetail, int) {
	key := m.hqHoverKey
	if key == "" && m.hqSideFocused {
		if m.hqSideTab == hqTabTopics {
			key = m.hqSelectionKey
		} else if m.hqSideTab == hqTabCron {
			key = m.cronSelectionKey
		} else if len(notes) > 0 {
			key = "note:" + notes[min(m.hqNotesCursor, len(notes)-1)].ID
		}
	}
	if key == "" {
		return hqDetail{}, 0
	}
	if id, ok := strings.CutPrefix(key, "note:"); ok {
		for _, row := range m.notesFloatRows {
			if row.parkedID == id && row.idx < len(notes) && notes[row.idx].ID == id {
				return hqNoteDetail(notes[row.idx]), row.yStart
			}
		}
		if !needHit {
			for _, note := range notes {
				if note.ID == id {
					return hqNoteDetail(note), 0
				}
			}
		}
		return hqDetail{}, 0
	}
	for _, row := range cronRows {
		if row.key != key {
			continue
		}
		for _, hit := range m.hqSideRows {
			if hit.key == key {
				return m.cronRowDetail(row, spin), hit.yStart
			}
		}
		if !needHit {
			return m.cronRowDetail(row, spin), 0
		}
		return hqDetail{}, 0
	}
	for _, node := range nodes {
		if node.key != key || (node.kind == hqNodeMain && node.session.snap.Task.ID == m.activeTaskID) {
			continue
		}
		for _, row := range m.hqSideRows {
			if row.key == key {
				return hqNodeDetail(node, spin), row.yStart
			}
		}
		if !needHit {
			return hqNodeDetail(node, spin), 0
		}
		break
	}
	return hqDetail{}, 0
}

func (m *Model) overlayHQDetailCard(chat, origMainLines []string, rightBoxByY map[int]string, nodes []hqSideNode, cronRows []cronRow, notes []core.ParkedItem, floatX, topY, endY int, spin string) {
	if floatX < 34 || endY-topY+1 < 3 || m.noteDelConfirmID != "" {
		return
	}
	detail, anchor := m.hqSideDetail(nodes, cronRows, notes, spin, true)
	if detail.title == "" {
		return
	}
	cardW := min(58, max(32, floatX-2))
	cardX := floatX - cardW - 1
	cardH := endY - topY + 1
	if !detail.tall {
		cardH = min(18, cardH)
	}
	lines := renderHQDetailCard(detail, cardW, cardH)
	cardY := max(topY, min(anchor-1, endY-len(lines)+1))
	for i, line := range lines {
		y := cardY + i
		if right, ok := rightBoxByY[y]; ok {
			line += " " + right
		}
		chat[y] = overlayRightBox(origMainLines[y], cardX, line, m.width)
	}
	m.hqDetailRect = warpRect{cardX, cardX + cardW - 1, cardY, cardY + len(lines) - 1}
}

func renderHQDetailCard(detail hqDetail, width, height int) []string {
	inner := width - 2
	border := stylePromptCaret
	rule := func(left, label, badge, right string, style lipgloss.Style) string {
		if badge != "" {
			badge += " "
		}
		label = truncateDisplay(hqOneLine(label), max(1, inner-3-lipgloss.Width(badge)))
		return renderHQBoxBorder(left, " "+style.Render(label)+" "+badge, right, width, border)
	}
	out := []string{rule("╭", detail.title, detail.badge, "╮", styleUserLabel)}
	bar := border.Render("│")
	for _, row := range detail.renderBody(inner-2, height-2) {
		out = append(out, bar+" "+padStyledWidth(row, inner-2)+" "+bar)
	}
	return append(out, rule("╰", detail.hint, "", "╯", styleDim))
}
