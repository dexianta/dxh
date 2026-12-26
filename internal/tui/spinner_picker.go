package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// spinnerSettingKey is the app setting that remembers the style chosen with /spinner.
const spinnerSettingKey = "spinner_style"

// loadSpinners rereads the packs and draws with the saved style. A saved pack that's gone falls
// back to the default, but stays saved, so it returns with its file.
func (m *Model) loadSpinners() {
	customSpinners, m.spinnerProblems = readSpinnerPacks(spinnerDir())
	spinnerRev++
	activeSpinner = builtinSpinners[0]
	if m.local() == nil {
		return
	}
	if s, ok := spinnerByID(m.local().Setting(spinnerSettingKey)); ok {
		activeSpinner = s
	}
}

// chooseSpinner draws with s from now on and remembers it.
func (m *Model) chooseSpinner(s spinnerStyle) {
	activeSpinner = s
	if m.local() != nil {
		if err := m.local().SaveSetting(spinnerSettingKey, s.ID); err != nil {
			m.setErrorToast("Save spinner failed: " + err.Error())
			return
		}
	}
	m.setToast("✦ Spinner saved: " + s.ID)
}

// setSpinnerCommand handles /spinner [reload|<name>]; with no argument it opens the picker.
func (m *Model) setSpinnerCommand(args string) {
	arg := strings.ToLower(strings.TrimSpace(args))
	m.loadSpinners()
	switch arg {
	case "":
		m.openSpinnerPanel()
	case "reload":
		msg := fmt.Sprintf("%d custom %s loaded from %s", len(customSpinners), pluralizeWord(len(customSpinners), "spinner", "spinners"), spinnerPathHint)
		if len(m.spinnerProblems) > 0 {
			m.setErrorToast(msg + " · skipped " + strings.Join(m.spinnerProblems, " · "))
			return
		}
		m.setToast("✦ " + msg)
	default:
		s, ok := findSpinner(arg)
		if !ok {
			names := make([]string, 0, len(builtinSpinners)+len(customSpinners))
			for _, g := range spinnerGallery() {
				names = append(names, g.ID)
			}
			m.setToast("Unknown spinner " + arg + " — try: " + strings.Join(names, ", "))
			return
		}
		m.chooseSpinner(s)
	}
}

// spinnerArgOptions are the choices after "/spinner ", with the packs loaded right now.
func spinnerArgOptions() []slashArgOption {
	opts := []slashArgOption{{Value: "", Desc: "Browse every style, animated, with live preview"}}
	for _, s := range spinnerGallery() {
		opts = append(opts, slashArgOption{Value: s.ID, Desc: s.Desc})
	}
	return append(opts, slashArgOption{Value: "reload", Desc: "Look for new packs in " + spinnerPathHint})
}

func spinnerSlashCommand(name string) slashCommand {
	return slashCommand{
		Name: name, HiddenWhenEmpty: name == "icon", Args: "[<style>|reload]",
		Desc:    "Choose the working spinner, with live preview",
		Details: "No arg opens the gallery (saved across restarts). Add your own as " + spinnerPathHint + ".",
	}
}

func (m *Model) openSpinnerPanel() {
	if m.mode == modeChat || m.mode == modeCatalog {
		m.prevMode = m.mode
	}
	m.blurHQSide()
	m.spinnerPrev = activeSpinner
	m.spinnerCursor = 0
	for i, s := range spinnerGallery() {
		if s.ID == activeSpinner.ID {
			m.spinnerCursor = i
		}
	}
	m.mode = modeSpinner
}

// endSpinnerPreview puts back the style from before the picker if something other than its own
// keys has closed it.
func (m *Model) endSpinnerPreview() {
	if m.mode != modeSpinner && m.spinnerPrev.ID != "" {
		activeSpinner = m.spinnerPrev
		m.spinnerPrev = spinnerStyle{}
	}
}

func (m *Model) updateSpinner(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	gallery := spinnerGallery()
	n := len(gallery)
	m.spinnerCursor = min(m.spinnerCursor, n-1)
	key := msg.String()
	switch key {
	case "esc", "ctrl+c":
		m.mode = m.prevMode
		m.endSpinnerPreview()
		return m, nil
	case "up", "k", "shift+tab":
		m.spinnerCursor = (m.spinnerCursor - 1 + n) % n
	case "down", "j", "tab":
		m.spinnerCursor = (m.spinnerCursor + 1) % n
	case "enter", "1", "2", "3", "4", "5", "6", "7", "8", "9":
		if key != "enter" {
			i := int(key[0] - '1')
			if i >= n {
				return m, nil
			}
			m.spinnerCursor = i
		}
		m.spinnerPrev = spinnerStyle{}
		m.mode = m.prevMode
		m.chooseSpinner(gallery[m.spinnerCursor])
		return m, nil
	default:
		return m, nil
	}
	activeSpinner = gallery[m.spinnerCursor]
	return m, nil
}

func (m *Model) renderInlineSpinnerPanel(width int) []string {
	gallery := spinnerGallery()
	n := len(gallery)
	cur := min(m.spinnerCursor, n-1)

	foot := []string{styleDim.Render(truncateDisplay("  Add your own: "+spinnerPathHint+" · /spinner reload", width))}
	if len(m.spinnerProblems) > 0 {
		foot = append(foot, "  "+styleWarnBadge.Render(truncateDisplay("Skipped "+strings.Join(m.spinnerProblems, " · "), width-2)))
	}
	legend := "  "
	for _, st := range []struct{ icon, name string }{
		{renderSpinner(m.spinTick(), ""), "working"}, {stateIcon(spinUnread, nil), "unread"}, {stateIcon(spinIdle, nil), "idle"},
		{stateIcon(spinBlocked, nil), "needs you"}, {stateIcon(spinError, nil), "failed"}, {stateIcon(spinDone, nil), "done"}, {stateIcon(spinPaused, nil), "paused"},
	} {
		if item := "  " + st.icon + " " + styleDim.Render(st.name); lipgloss.Width(legend+item) <= width {
			legend += item
		}
	}
	if m.helpPanelHeight() >= 8 {
		foot = append([]string{legend}, foot...)
	}
	rows := min(n, max(1, m.helpPanelHeight()-1-len(foot)))
	top := min(max(0, cur-rows/2), n-rows)

	head := "  " + styleDrawerTitle.Render("Spinner")
	if rows < n {
		head += styleDim.Render(fmt.Sprintf("  %d/%d", cur+1, n))
	}
	for _, sub := range []string{"  (live preview · ↑↓ move · Enter apply · Esc cancel)", "  (↑↓ · Enter · Esc)"} {
		if lipgloss.Width(head)+lipgloss.Width(sub) <= width {
			head += styleDim.Render(sub)
			break
		}
	}

	nameW := 9
	for _, s := range gallery {
		nameW = max(nameW, lipgloss.Width(s.ID))
	}
	lines := []string{head}
	for i := top; i < top+rows; i++ {
		s := gallery[i]
		ptr, nameStyle := "  ", styleText
		if i == cur {
			ptr, nameStyle = styleSelectBar.Render("▸ "), styleSelectName
		}
		badge := styleDim.Render("built-in")
		if s.Custom {
			badge = styleBrand.Render("custom  ")
		}
		mark := ""
		if s.ID == m.spinnerPrev.ID {
			mark = " " + styleToolOK.Render("✓")
		}
		tick := m.spinnerIdx + spinnerLap*len(spinnerFrames)
		row := "  " + ptr + styleDim.Render(fmt.Sprintf("%2d.", i+1)) + " " + s.render(tick, "", nil) + "  " +
			nameStyle.Render(padRightDisplay(s.ID, nameW)) + "  " + badge
		if avail := width - lipgloss.Width(row) - lipgloss.Width(mark) - 3; avail >= 14 {
			row += "  " + styleMuted.Render(truncateDisplay(s.Desc, avail))
		}
		lines = append(lines, truncateANSIWidth(row+mark, width))
	}
	return append(lines, foot...)
}
