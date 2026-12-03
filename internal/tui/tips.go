package tui

import (
	"math/rand/v2"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// floatingTip is a concise, actionable tip shown in the subtle card beneath
// the top-right floating window in Chat view.
type floatingTip struct {
	Trigger string // highlighted shortcut or /command prefix
	Body    string // concise plain-language explanation
	IsCmd   bool   // render Trigger with slash-command accent instead of key hint
}

const tipRotateTicks = 400 // ~48s at 120ms/tick

var dxhTips = []floatingTip{
	{Trigger: "/btw", Body: "ask a quick side question without adding to chat history", IsCmd: true},
	{Trigger: "/draft", Body: "save a session draft to review later without queuing (or Ctrl+S)", IsCmd: true},
	{Trigger: "/usage", Body: "check 5h & weekly remaining limits across harnesses", IsCmd: true},
	{Trigger: "/park", Body: "summarize & shelf a thread, or pick up a parked brief", IsCmd: true},
	{Trigger: "/note", Body: "save a folder-linked idea without interrupting the agent", IsCmd: true},
	{Trigger: "/model", Body: "switch model & thinking tier mid-session", IsCmd: true},
	{Trigger: "/permission", Body: "tune per-provider permissions, sandbox & safety guard", IsCmd: true},
	{Trigger: "/switch", Body: "hand off this session to agy, codex, or claude", IsCmd: true},
	{Trigger: "/copy", Body: "copy the last reply (or /copy code) to clipboard", IsCmd: true},
	{Trigger: "/find", Body: "search messages inside the current conversation", IsCmd: true},
	{Trigger: "/diff", Body: "inspect uncommitted git changes & file hunks inline", IsCmd: true},
	{Trigger: "/skills", Body: "browse & insert skills across project and harnesses", IsCmd: true},
	{Trigger: "/theme", Body: "switch color theme with live preview (Midnight, Tokyo, Synthwave, Catppuccin, Ember, Emerald)", IsCmd: true},
	{Trigger: "/update", Body: "download the latest dxh release & reload in-place", IsCmd: true},
	{Trigger: "/compact", Body: "start a fresh thread with a compact summary when context fills", IsCmd: true},
	{Trigger: "/parallel", Body: "spawn a child session (optional isolated git worktree)", IsCmd: true},
	{Trigger: "@file", Body: "fuzzy-pick repo files or @session to relay mid-prompt"},
	{Trigger: "→", Body: "on empty input focuses Sessions & Notes (Tab switches)"},
	{Trigger: "←", Body: "on empty input jumps back to the Session Catalog"},
	{Trigger: "Ctrl+O", Body: "pop out to native CLI & auto-sync history on return"},
	{Trigger: "Ctrl+A", Body: "jump straight to the next session needing your input"},
	{Trigger: "Alt+↑↓", Body: "switch sessions fast from chat (or Alt+1..9)"},
	{Trigger: "Ctrl+Y", Body: "toggle auto-approve vs. ask permission mode"},
	{Trigger: "Ctrl+V", Body: "paste a screenshot or drop an image into the prompt"},
	{Trigger: "@name", Body: "relay a message directly to another running session"},
	{Trigger: "Ctrl+\\", Body: "toggle the top-right floating sessions panel"},
}

// pickRandomTipIdx picks a random index in dxhTips, avoiding exclude when possible.
func pickRandomTipIdx(exclude int) int {
	n := len(dxhTips)
	if n <= 1 {
		return 0
	}
	if exclude < 0 || exclude >= n {
		return rand.IntN(n)
	}
	idx := rand.IntN(n - 1)
	if idx >= exclude {
		idx++
	}
	return idx
}

func (m *Model) currentTip() floatingTip {
	if len(dxhTips) == 0 {
		return floatingTip{}
	}
	idx := m.tipIdx
	if idx < 0 || idx >= len(dxhTips) {
		idx = 0
	}
	return dxhTips[idx]
}

func (m *Model) nextRandomTip() {
	m.tipIdx = pickRandomTipIdx(m.tipIdx)
	m.tipTicks = 0
}

// wrapTipBody wraps body words cleanly into at most maxLines lines, where the first
// line has width firstW (remaining space after the Trigger token) and subsequent
// lines have width nextW.
func wrapTipBody(body string, firstW, nextW, maxLines int) []string {
	if maxLines <= 0 || nextW <= 0 {
		return nil
	}
	words := strings.Fields(body)
	if len(words) == 0 {
		return []string{""}
	}

	var lines []string
	cur := ""
	limit := firstW
	if limit < 4 {
		// Trigger fills line 1; start body cleanly on line 2.
		lines = append(lines, "")
		limit = nextW
	}

	for i, w := range words {
		if cur == "" {
			if lipgloss.Width(w) <= limit {
				cur = w
				continue
			}
			// Word doesn't fit on current line; move to next line if line 1 was narrower.
			if len(lines) == 0 && limit < nextW && maxLines > 1 {
				lines = append(lines, "")
				limit = nextW
				if lipgloss.Width(w) <= limit {
					cur = w
					continue
				}
			}
			cur = truncateDisplay(w, limit)
			continue
		}

		cand := cur + " " + w
		if lipgloss.Width(cand) <= limit {
			cur = cand
			continue
		}

		if len(lines)+1 >= maxLines {
			// Last allowed line: append remaining text and truncate cleanly.
			rest := cur + " " + strings.Join(words[i:], " ")
			lines = append(lines, truncateDisplay(rest, limit))
			return lines
		}
		lines = append(lines, cur)
		limit = nextW
		if lipgloss.Width(w) <= limit {
			cur = w
		} else {
			cur = truncateDisplay(w, limit)
		}
	}
	if cur != "" || len(lines) == 0 {
		lines = append(lines, cur)
	}
	return lines
}

// renderFloatingTipBox renders a quiet, rounded floating card of exact visual width boxW
// intended to sit beneath the top-right Sessions floating window.
func renderFloatingTipBox(tip floatingTip, boxW int) []string {
	if boxW < 22 || (tip.Trigger == "" && tip.Body == "") {
		return nil
	}
	innerW := boxW - 2
	contentW := innerW - 2 // 1-space padding on left and right
	if contentW < 12 {
		return nil
	}

	bStyle := styleDivider

	// Top border: ╭─ ✦ Tip ──────────────────────╮
	topLabel := " " + styleSlashCmd.Render("✦") + " " + styleMuted.Render("Tip") + " "
	topFill := max(0, innerW-1-lipgloss.Width(topLabel))
	topBorder := bStyle.Render("╭─") + topLabel + bStyle.Render(strings.Repeat("─", topFill)+"╮")

	// Render Trigger + wrapped body (up to 3 body lines so the card stays compact).
	trigStyle := styleKeyHint
	if tip.IsCmd {
		trigStyle = styleSlashCmd
	}
	trigText := truncateDisplay(tip.Trigger, max(4, contentW-4))
	trigW := lipgloss.Width(trigText)
	firstBodyW := contentW - trigW - 1 // 1 space between Trigger and body

	wrapped := wrapTipBody(tip.Body, firstBodyW, contentW, 3)
	if len(wrapped) == 0 {
		wrapped = []string{""}
	}

	vBar := bStyle.Render("│")
	bodyRows := make([]string, 0, len(wrapped))
	for i, text := range wrapped {
		var row string
		if i == 0 {
			if text != "" {
				row = " " + trigStyle.Render(trigText) + " " + styleMuted.Render(text) + " "
			} else {
				row = " " + trigStyle.Render(trigText) + " "
			}
		} else {
			row = " " + styleMuted.Render(text) + " "
		}
		bodyRows = append(bodyRows, vBar+padStyledWidth(row, innerW)+vBar)
	}

	// Bottom border: ╰────────────────── click next ─╯
	hintStyled := " " + styleDim.Render("click next") + " "
	hintW := lipgloss.Width(hintStyled)
	var botBorder string
	if hintW+2 <= innerW {
		leftFill := innerW - 1 - hintW
		botBorder = bStyle.Render("╰"+strings.Repeat("─", leftFill)) + hintStyled + bStyle.Render("─╯")
	} else {
		botBorder = bStyle.Render("╰" + strings.Repeat("─", innerW) + "╯")
	}

	out := make([]string, 0, len(bodyRows)+2)
	out = append(out, topBorder)
	out = append(out, bodyRows...)
	out = append(out, botBorder)
	return out
}
