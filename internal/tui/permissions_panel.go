package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

type permRowKind int

const (
	permRowSession permRowKind = iota
	permRowDefaultMode
	permRowGuard
	permRowNativeMode
	permRowSandbox
)

func (m *Model) openPermissionsPanel(harness core.Harness) {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.sidebarFocused = false
	if harness == "" {
		if m.prevMode == modeChat {
			if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok {
				harness = snap.Task.ActiveHarness
			}
		}
		if harness == "" {
			harness = core.HarnessAgy
		}
	}
	m.permHarnessIdx = harnessIndex(harness)
	m.permRowIdx = 0
	m.mode = modePermissions
}

func (m *Model) permActiveHarness() core.Harness {
	idx := m.permHarnessIdx
	if idx < 0 || idx >= len(allHarnesses) {
		idx = 0
	}
	return allHarnesses[idx]
}

func (m *Model) permRowsFor(h core.Harness) []permRowKind {
	var rows []permRowKind
	if m.prevMode == modeChat && m.activeTaskID != "" {
		if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok && snap.Task.ActiveHarness == h {
			rows = append(rows, permRowSession)
		}
	}
	rows = append(rows, permRowDefaultMode, permRowGuard)
	prof := discover.ProfileFor(h)
	if len(prof.NativeModeOptions()) > 0 {
		rows = append(rows, permRowNativeMode)
	}
	if len(prof.SandboxOptions()) > 0 {
		rows = append(rows, permRowSandbox)
	}
	return rows
}

func (m *Model) clampPermRow() []permRowKind {
	rows := m.permRowsFor(m.permActiveHarness())
	if len(rows) == 0 {
		m.permRowIdx = 0
		return rows
	}
	if m.permRowIdx < 0 {
		m.permRowIdx = 0
	}
	if m.permRowIdx >= len(rows) {
		m.permRowIdx = len(rows) - 1
	}
	return rows
}

func (m *Model) updatePermissions(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rows := m.clampPermRow()
	h := m.permActiveHarness()
	prof := discover.ProfileFor(h)

	switch msg.String() {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc", "q":
		if m.prevMode == modeChat && m.activeTaskID != "" {
			m.mode = modeChat
		} else {
			m.mode = modeCatalog
		}
		return m, nil
	case "tab":
		m.permHarnessIdx = (m.permHarnessIdx + 1) % len(allHarnesses)
		m.clampPermRow()
		return m, nil
	case "shift+tab":
		m.permHarnessIdx = (m.permHarnessIdx - 1 + len(allHarnesses)) % len(allHarnesses)
		m.clampPermRow()
		return m, nil
	case "1":
		m.permHarnessIdx = 0
		m.clampPermRow()
		return m, nil
	case "2":
		if len(allHarnesses) > 1 {
			m.permHarnessIdx = 1
			m.clampPermRow()
		}
		return m, nil
	case "3":
		if len(allHarnesses) > 2 {
			m.permHarnessIdx = 2
			m.clampPermRow()
		}
		return m, nil
	case "up", "k":
		if len(rows) > 0 {
			m.permRowIdx = (m.permRowIdx - 1 + len(rows)) % len(rows)
		}
		return m, nil
	case "down", "j":
		if len(rows) > 0 {
			m.permRowIdx = (m.permRowIdx + 1) % len(rows)
		}
		return m, nil
	case "r":
		def := prof.DefaultPermissions()
		restarted, err := m.mgr.SetProviderPermissions(def)
		if err != nil {
			m.setErrorToast("Reset permissions failed: " + err.Error())
		} else if restarted > 0 {
			m.setToast(fmt.Sprintf("%s permissions reset to defaults (applies on next turn)", h))
		} else {
			m.setToast(fmt.Sprintf("%s permissions reset to defaults", h))
		}
		return m, nil
	case "left", "h":
		if len(rows) > 0 {
			m.adjustPermRow(h, rows[m.permRowIdx], -1)
		}
		return m, nil
	case "right", "l", " ", "enter":
		if len(rows) > 0 {
			m.adjustPermRow(h, rows[m.permRowIdx], +1)
		}
		return m, nil
	}
	return m, nil
}

func (m *Model) adjustPermRow(h core.Harness, row permRowKind, delta int) {
	prof := discover.ProfileFor(h)
	cur := m.mgr.ProviderPermissions(h)

	switch row {
	case permRowSession:
		if next, err := m.mgr.TogglePermissionMode(m.activeTaskID); err == nil {
			if next == core.PermAuto {
				if cur.SideEffectGuard {
					m.setToast("Session permissions: auto (safety guard on)")
				} else {
					m.setToast("Session permissions: auto (safety guard off)")
				}
			} else {
				m.setToast("Session permissions: ask before every tool")
			}
		}
		return

	case permRowDefaultMode:
		if cur.DefaultMode == core.PermAsk {
			cur.DefaultMode = core.PermAuto
		} else {
			cur.DefaultMode = core.PermAsk
		}
		if _, err := m.mgr.SetProviderPermissions(cur); err != nil {
			m.setErrorToast("Save permissions failed: " + err.Error())
		} else {
			m.setToast(fmt.Sprintf("%s new chats default: %s", h, cur.DefaultMode))
		}
		return

	case permRowGuard:
		cur.SideEffectGuard = !cur.SideEffectGuard
		if _, err := m.mgr.SetProviderPermissions(cur); err != nil {
			m.setErrorToast("Save permissions failed: " + err.Error())
		} else if cur.SideEffectGuard {
			m.setToast(fmt.Sprintf("%s safety guard: on (pauses on destructive/external actions)", h))
		} else {
			m.setToast(fmt.Sprintf("%s safety guard: off (auto approves all tools)", h))
		}
		return

	case permRowNativeMode:
		opts := prof.NativeModeOptions()
		if len(opts) == 0 {
			return
		}
		idx := 0
		for i, o := range opts {
			if o.Value == cur.NativeMode {
				idx = i
				break
			}
		}
		idx = (idx + delta + len(opts)) % len(opts)
		cur.NativeMode = opts[idx].Value
		restarted, err := m.mgr.SetProviderPermissions(cur)
		if err != nil {
			m.setErrorToast("Save permissions failed: " + err.Error())
		} else if restarted > 0 {
			m.setToast(fmt.Sprintf("%s %s → %s (applies on next turn)", h, strings.ToLower(prof.NativeModeLabel()), opts[idx].Label))
		} else {
			m.setToast(fmt.Sprintf("%s %s → %s", h, strings.ToLower(prof.NativeModeLabel()), opts[idx].Label))
		}
		return

	case permRowSandbox:
		opts := prof.SandboxOptions()
		if len(opts) == 0 {
			return
		}
		idx := 0
		for i, o := range opts {
			if o.Value == cur.Sandbox {
				idx = i
				break
			}
		}
		idx = (idx + delta + len(opts)) % len(opts)
		cur.Sandbox = opts[idx].Value
		restarted, err := m.mgr.SetProviderPermissions(cur)
		if err != nil {
			m.setErrorToast("Save permissions failed: " + err.Error())
		} else if restarted > 0 {
			m.setToast(fmt.Sprintf("%s sandbox → %s (applies on next turn)", h, opts[idx].Label))
		} else {
			m.setToast(fmt.Sprintf("%s sandbox → %s", h, opts[idx].Label))
		}
		return
	}
}

func (m *Model) renderInlinePermissionsPanel(width int) []string {
	rows := m.clampPermRow()
	h := m.permActiveHarness()
	prof := discover.ProfileFor(h)
	perms := m.mgr.ProviderPermissions(h)

	// Header with provider tabs: Permissions   [agy]  codex  claude
	var tabs []string
	for i, cand := range allHarnesses {
		label := string(cand)
		if badge := discover.ProfileFor(cand).PermissionBadge(m.mgr.ProviderPermissions(cand)); badge != "" && width >= 96 {
			label += "·" + badge
		}
		if i == m.permHarnessIdx {
			tabs = append(tabs, stylePillActive.Foreground(harnessColor(cand)).Render(label))
		} else {
			tabs = append(tabs, stylePillIdle.Render(label))
		}
	}
	head := "  " + styleDrawerTitle.Render("Permissions") + "  " + strings.Join(tabs, " ")
	if lipgloss.Width(head) > width {
		// Compact tab labels without badges on narrower terminals.
		tabs = tabs[:0]
		for i, cand := range allHarnesses {
			if i == m.permHarnessIdx {
				tabs = append(tabs, stylePillActive.Foreground(harnessColor(cand)).Render(string(cand)))
			} else {
				tabs = append(tabs, stylePillIdle.Render(string(cand)))
			}
		}
		head = "  " + styleDrawerTitle.Render("Permissions") + "  " + strings.Join(tabs, " ")
	}
	head = truncateANSIWidth(head, width)

	const labelColW = 14
	curPrefix := func(i int) string {
		if i == m.permRowIdx {
			return "  " + stylePromptCaret.Render("▸") + " "
		}
		return "    "
	}

	renderBinaryPills := func(activeRow bool, isFirst bool, firstLabel, secondLabel string, firstStyle, secondStyle lipgloss.Style) string {
		var p1, p2 string
		if isFirst {
			if activeRow {
				p1 = stylePillActive.Foreground(firstStyle.GetForeground()).Render(firstLabel)
			} else {
				p1 = firstStyle.Bold(true).Render(firstLabel)
			}
			p2 = styleDim.Render(secondLabel)
		} else {
			p1 = styleDim.Render(firstLabel)
			if activeRow {
				p2 = stylePillActive.Foreground(secondStyle.GetForeground()).Render(secondLabel)
			} else {
				p2 = secondStyle.Bold(true).Render(secondLabel)
			}
		}
		return p1 + "  " + p2
	}

	renderChoicePills := func(activeRow bool, opts []discover.PermissionChoice, current string, availW int) (string, string) {
		var pills []string
		selDesc := ""
		selLabel := ""
		for _, o := range opts {
			isSel := o.Value == current
			if isSel {
				selDesc = o.Desc
				selLabel = o.Label
				fg := colorAccent
				if o.Badge == "yolo" || o.Badge == "bypass" || o.Badge == "full-access" || o.Badge == "no-ask" {
					fg = colorRed
				} else if o.Badge == "plan" || o.Badge == "read-only" || o.Badge == "sandbox" || o.Badge == "dontAsk" {
					fg = colorGreen
				} else if o.Badge != "" {
					fg = colorAmber
				}
				if activeRow {
					pills = append(pills, stylePillActive.Foreground(fg).Render(o.Label))
				} else {
					pills = append(pills, lipgloss.NewStyle().Bold(true).Foreground(fg).Render(o.Label))
				}
			} else {
				pills = append(pills, styleDim.Render(o.Label))
			}
		}
		joined := strings.Join(pills, " ")
		if lipgloss.Width(joined) > availW {
			if activeRow {
				joined = stylePillActive.Foreground(colorAccent).Render("‹ " + truncateDisplay(selLabel, max(8, availW-6)) + " ›")
			} else {
				joined = styleBold.Render("‹ " + truncateDisplay(selLabel, max(8, availW-6)) + " ›")
			}
		}
		return joined, selDesc
	}

	lines := []string{head}
	availValW := max(16, width-4-labelColW-2)
	selectedNote := ""

	for i, rk := range rows {
		active := i == m.permRowIdx
		var label, val, desc string
		switch rk {
		case permRowSession:
			label = "This chat:"
			isAuto := true
			if snap, ok := m.mgr.Snapshot(m.activeTaskID); ok && snap.Task.PermissionMode == core.PermAsk {
				isAuto = false
			}
			val = renderBinaryPills(active, isAuto, "auto", "ask", styleWarnBadge, styleErrBadge)
			if isAuto {
				desc = "auto-approve normal tools in this session (Ctrl+Y toggles)"
			} else {
				desc = "prompt before every tool in this session (Ctrl+Y toggles)"
			}
		case permRowDefaultMode:
			label = "New chats:"
			isAuto := perms.DefaultMode != core.PermAsk
			val = renderBinaryPills(active, isAuto, "auto", "ask", styleWarnBadge, styleErrBadge)
			if isAuto {
				desc = fmt.Sprintf("new %s sessions start in auto mode", h)
			} else {
				desc = fmt.Sprintf("new %s sessions start in ask mode", h)
			}
		case permRowGuard:
			label = "Safety guard:"
			val = renderBinaryPills(active, perms.SideEffectGuard, "on", "off", styleToolOK, styleErrBadge)
			if perms.SideEffectGuard {
				desc = "in auto mode, still pause on rm -rf, force-push, email/pay tools"
			} else {
				desc = "in auto mode, auto-approve even destructive/external prompts"
			}
		case permRowNativeMode:
			label = prof.NativeModeLabel() + ":"
			val, desc = renderChoicePills(active, prof.NativeModeOptions(), perms.NativeMode, availValW)
		case permRowSandbox:
			label = prof.SandboxLabel() + ":"
			val, desc = renderChoicePills(active, prof.SandboxOptions(), perms.Sandbox, availValW)
		}

		lblStyle := styleMuted
		if active {
			lblStyle = styleText
		}
		rowLine := curPrefix(i) + lblStyle.Render(padRightDisplay(label, labelColW)) + val
		if desc != "" && !active {
			// Keep inactive rows clean; show inline desc on wide screens only when plenty of room.
		}
		if active {
			selectedNote = desc
		}
		lines = append(lines, truncateANSIWidth(rowLine, width))
	}

	if selectedNote != "" {
		lines = append(lines, "    "+styleDim.Render(truncateDisplay(selectedNote, max(12, width-6))))
	}
	hint := "  ↑/↓ row · ←/→ change · Tab provider · r reset · Esc close"
	lines = append(lines, styleDim.Render(truncateDisplay(hint, max(12, width-2))))
	return lines
}

// truncateANSIWidth clips an ANSI-styled line to at most width visual columns.
func truncateANSIWidth(s string, width int) string {
	if width <= 0 || lipgloss.Width(s) <= width {
		return s
	}
	return clipANSIWidth(s, width)
}
