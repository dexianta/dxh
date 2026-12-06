package tui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
)

// attention is the single source of truth for how loudly a Catalog / sessions-box row asks
// for the user. Higher values win when several apply (an unread ✗ error shows ✗, not ●).
//
//	error > approval > stopped > question > unread > pinned
type attention int

const (
	attnNone     attention = iota
	attnPinned             // ★ marker only — a pin never makes a session "your turn"
	attnUnread             // ● finished since you last looked
	attnQuestion           // ? the agent's last reply asks you something
	attnStopped            // ⏸ a reload/crash stopped its work; /resume-bg picks it back up
	attnApproval           // ▲ blocked on a permission / input request
	attnError              // ✗ the turn failed and you haven't looked yet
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

// attentionGlyph returns the glyph and its (distinct, not amber-only) style.
func attentionGlyph(a attention) (string, lipgloss.Style) {
	switch a {
	case attnError:
		return "✗", styleErrBadge
	case attnApproval:
		return "▲", styleWarnBadge
	case attnStopped:
		return "⏸", styleWarnBadge
	case attnQuestion:
		return "?", styleAskBadge
	case attnUnread:
		return "●", styleUnreadBadge
	case attnPinned:
		return "★", stylePinBadge
	}
	return "○", styleIdleBadge
}

// yourTurnRank orders the YOUR TURN group: approvals first (the agent is literally
// paused), then failures, then questions.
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
