package tui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
)

// attention is the single source of truth for how loudly a Catalog / sessions-box row asks
// for the user. Higher values win when several apply (an unread error shows as an error).
//
//	error > approval > stopped > question > unread > pinned
type attention int

const (
	attnNone     attention = iota
	attnPinned             // 📌 marker only — a pin never makes a session "your turn"
	attnUnread             // finished since you last looked
	attnQuestion           // the agent's last reply asks you something
	attnStopped            // a quit/crash stopped its work; /reload picks it back up
	attnApproval           // blocked on a permission / input request
	attnError              // the turn failed and you haven't looked yet
)

// blocked reports whether the agent is stuck until the user acts (the YOUR TURN group).
func (a attention) blocked() bool { return a >= attnQuestion }

// entryAttention classifies a classified catalogEntry. Working sessions are never blocked
// by a stale question/unread flag (classifyInbox already clears those).
func entryAttention(e catalogEntry) attention {
	switch {
	case e.Failed:
		return attnError
	case e.Status == core.StateNeedsInput:
		return attnApproval
	case e.Stopped:
		return attnStopped
	case e.NeedsReply:
		return attnQuestion
	case e.Unread:
		return attnUnread
	case e.Pinned:
		return attnPinned
	}
	return attnNone
}

// attentionIcon draws a row's attention with the chosen spinner's icons, on a background (nil:
// none).
func attentionIcon(a attention, bg lipgloss.TerminalColor) string {
	switch a {
	case attnError:
		return stateIcon(spinError, bg)
	case attnApproval, attnQuestion:
		return stateIcon(spinBlocked, bg)
	case attnStopped:
		return stateIconIn(spinPaused, styleWarnBadge, bg)
	case attnUnread:
		return stateIcon(spinUnread, bg)
	case attnPinned:
		st := stylePinBadge
		if bg != nil {
			st = st.Background(bg)
		}
		return st.Render("📌")
	}
	return stateIcon(spinIdle, bg)
}

// yourTurnRank prioritizes approvals, failures and questions for the brief.
func yourTurnRank(e catalogEntry) int {
	switch entryAttention(e) {
	case attnApproval:
		return 0
	case attnError:
		return 1
	default:
		return 2
	}
}
