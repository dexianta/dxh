package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dexianta/dxh/internal/manager"
)

// reportOpenSession tells the manager which session the TUI has open, so the sub-agent
// clean-up never archives it under the user. Called after every update; cheap when unchanged.
func (m *Model) reportOpenSession() {
	if m.mgr == nil || m.activeTaskID == m.reportedOpenTask {
		return
	}
	m.reportedOpenTask = m.activeTaskID
	if m.onRemoteHost() {
		m.setRemoteOpenTask(m.activeTaskID)
		return
	}
	m.mgr.SetOpenTask(m.activeTaskID)
}

// showSubagentGCNotice shows a quiet toast when the clean-up archived idle sub-agents.
func (m *Model) showSubagentGCNotice() {
	if m.mgr == nil {
		return
	}
	n, hours := m.mgr.TakeSubagentGCNotice()
	if n <= 0 {
		return
	}
	noun := "sub-agents"
	if n == 1 {
		noun = "sub-agent"
	}
	m.setToast(fmt.Sprintf("Archived %d idle %s (%dh)", n, noun, hours))
}

// subagentGCLabel is the clean-up setting as the user reads it.
func subagentGCLabel(hours int) string {
	if hours <= 0 {
		return "off"
	}
	return fmt.Sprintf("after %dh idle", hours)
}

// subagentsHelpDetails is /subagents' help with the current setting filled in.
func (m *Model) subagentsHelpDetails(details string) string {
	if m.mgr == nil {
		return details
	}
	return "Now: " + subagentGCLabel(m.mgr.SubagentGCHours()) + ". " + details
}

// setSubagentsCommand handles /subagents gc <hours>|off (no value shows the setting).
func (m *Model) setSubagentsCommand(args string) {
	fields := strings.Fields(strings.ToLower(args))
	if len(fields) < 2 || fields[0] != "gc" {
		m.setToast("Sub-agent clean-up: " + subagentGCLabel(m.mgr.SubagentGCHours()) + " · /subagents gc <hours>|off")
		return
	}
	hours := 0
	switch v := strings.TrimSuffix(fields[1], "h"); v {
	case "off", "0":
	default:
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > manager.MaxSubagentGCHours {
			m.setErrorToast(fmt.Sprintf("Usage: /subagents gc <hours>|off, up to %d hours (e.g. /subagents gc 24)", manager.MaxSubagentGCHours))
			return
		}
		hours = n
	}
	if err := m.mgr.SetSubagentGCHours(hours); err != nil {
		m.setErrorToast("Save failed: " + err.Error())
		return
	}
	if hours == 0 {
		m.setToast("Sub-agent clean-up OFF · idle sub-agents stay in the Catalog")
		return
	}
	m.setToast(fmt.Sprintf("Sub-agents idle over %dh are archived (transcripts and worktrees stay on disk)", hours))
}
