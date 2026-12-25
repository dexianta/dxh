package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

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
	case hqNodeHQ, hqNodeAgent:
		it := node.session
		role := "AGENT"
		d.hint = "Click to open · Esc returns to HQ"
		if it.isHQ {
			role, d.hint = "HQ", "Click to open HQ"
		} else if it.linked {
			role = "LINKED SESSION"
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
		if it.linkLabel != "" {
			d.add(it.linkLabel, styleDim)
		}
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
	case hqNodeHistory:
		d.title, d.hint = "◈ HQ HISTORY", "Click or press / to search"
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
	for _, paragraph := range strings.Split(text, "\n") {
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

func renderHQSideInspect(node hqSideNode, width, maxRows int, spin string) []string {
	return renderHQInlineDetail(hqNodeDetail(node, spin), width, maxRows)
}

func renderHQInlineDetail(detail hqDetail, width, maxRows int) []string {
	if width < 16 || maxRows < 4 {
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

func (m *Model) overlayHQDetailCard(chat []string, nodes []hqSideNode, notes []core.ParkedItem, width int, spin string) {
	const top = 2
	end := min(m.chatComposerTopY-1, len(chat)-3)
	height := end - top + 1
	if width < 34 || height < 3 {
		return
	}
	var detail hqDetail
	anchor := top
	if m.hqSideTab == hqTabHQ && len(nodes) > 0 {
		key := m.hqHoverKey
		if key == "" && m.hqSideFocused {
			key = m.hqSelectionKey
		}
		for _, node := range nodes {
			if node.key == key {
				detail = hqNodeDetail(node, spin)
				break
			}
		}
		for _, row := range m.hqSideRows {
			if row.key == key {
				anchor = row.yStart
				break
			}
		}
	} else if m.hqSideTab == hqTabNotes && len(notes) > 0 {
		id := strings.TrimPrefix(m.hqHoverKey, "note:")
		if id == "" && m.hqSideFocused {
			id = notes[m.hqNotesCursor].ID
		}
		for _, item := range notes {
			if item.ID == id {
				detail = hqNoteDetail(item)
				break
			}
		}
		for _, row := range m.notesFloatRows {
			if row.parkedID == id {
				anchor = row.yStart
				break
			}
		}
	}
	if detail.title == "" {
		return
	}
	boxW := min(58, width)
	lines := renderHQDetailCard(detail, boxW, height)
	y := max(top, min(anchor, end-len(lines)+1))
	for i, line := range lines {
		if y+i > end || y+i >= len(chat) {
			break
		}
		chat[y+i] = overlayCenteredBox(chat[y+i], width-boxW, line, width)
	}
}

func renderHQDetailCard(detail hqDetail, width, height int) []string {
	inner := width - 2
	border := stylePromptCaret
	rule := func(left, label, right string, style lipgloss.Style) string {
		label = truncateDisplay(hqOneLine(label), max(1, inner-3))
		styled := " " + style.Render(label) + " "
		return border.Render(left+"─") + styled + border.Render(strings.Repeat("─", max(0, inner-1-lipgloss.Width(styled)))+right)
	}
	out := []string{rule("╭", detail.title, "╮", styleUserLabel)}
	bar := border.Render("│")
	for _, row := range detail.renderBody(inner-2, height-2) {
		out = append(out, bar+" "+padStyledWidth(row, inner-2)+" "+bar)
	}
	return append(out, rule("╰", detail.hint, "╯", styleDim))
}
