package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dexianta/dxh/internal/core"
)

type hqDetailField struct {
	text  string
	style lipgloss.Style
}

type hqDetail struct {
	title, hint string
	fields      []hqDetailField
}

func (d *hqDetail) add(text string, style lipgloss.Style) {
	if strings.TrimSpace(text) != "" {
		d.fields = append(d.fields, hqDetailField{text, style})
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
			status = spin + " working"
		case it.unread:
			status = "● unread"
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
		if node.topic != nil {
			d.add("Topic: "+node.topic.Title, styleMuted)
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
		glyph, _ := hqTopicGlyph(it.state, spin)
		d.title = glyph + " " + string(it.state)
		d.hint = pluralize(it.EntryCount, "entry", "entries") + " · s status · / history"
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
		d.add(it.Slug, styleDim)
	case hqNodeNative:
		sub := *node.native
		status := sub.Status
		if status == "running" {
			status = spin + " working"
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

func (d hqDetail) renderBody(width, maxRows int) []string {
	if maxRows < 1 {
		return nil
	}
	var body []string
	for _, field := range d.fields {
		for _, line := range wrapHQDetail(field.text, width) {
			body = append(body, field.style.Render(line))
			if len(body) > maxRows {
				body[maxRows-1] = styleDim.Render("…")
				return body[:maxRows]
			}
		}
	}
	return body
}

func renderHQInlineDetail(detail hqDetail, width, maxRows int) []string {
	if width < 16 || maxRows < 3 {
		return nil
	}
	inner := width - 2
	// The title shares the body budget so it can also wrap in the drawer.
	title := hqDetailField{detail.title, styleSectionHead}
	detail.fields = append([]hqDetailField{title}, detail.fields...)
	out := []string{" " + styleDivider.Render(strings.Repeat("─", inner))}
	for _, row := range detail.renderBody(inner, maxRows-1) {
		out = append(out, " "+row)
	}
	return out
}

func (m *Model) hqSideDetail(nodes []hqSideNode, notes []core.ParkedItem, spin string, needHit bool) (hqDetail, int) {
	key := m.hqHoverKey
	if key == "" && m.hqSideFocused {
		if m.hqSideTab == hqTabTopics {
			key = m.hqSelectionKey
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

func (m *Model) overlayHQDetailCard(chat, origMainLines []string, rightBoxByY map[int]string, nodes []hqSideNode, notes []core.ParkedItem, floatX, topY, endY int, spin string) {
	if floatX < 34 || endY-topY+1 < 3 || m.noteDelConfirmID != "" {
		return
	}
	detail, anchor := m.hqSideDetail(nodes, notes, spin, true)
	if detail.title == "" {
		return
	}
	cardW := min(56, max(32, floatX-2))
	cardX := floatX - cardW - 1
	lines := renderHQDetailCard(detail, cardW, min(18, endY-topY+1))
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
	rule := func(left, label, right string, style lipgloss.Style) string {
		label = truncateDisplay(hqOneLine(label), max(1, inner-3))
		return renderHQBoxBorder(left, " "+style.Render(label)+" ", right, width, border)
	}
	out := []string{rule("╭", detail.title, "╮", styleUserLabel)}
	bar := border.Render("│")
	for _, row := range detail.renderBody(inner-2, height-2) {
		out = append(out, bar+" "+padStyledWidth(row, inner-2)+" "+bar)
	}
	return append(out, rule("╰", detail.hint, "╯", styleDim))
}
