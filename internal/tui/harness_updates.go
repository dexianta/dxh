package tui

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

const (
	// updateNoticeDelay: dxh's first release check after start, for the notice only (installs
	// stay on the hourly schedule).
	updateNoticeDelay = 90 * time.Second
	// harnessCheckDelay / harnessCheckEvery pace the harness CLI version checks. Installed
	// versions are probed each time; newest releases come from a cache refreshed every few hours.
	harnessCheckDelay = 2 * time.Minute
	harnessCheckEvery = time.Hour
	// harnessUpdateTimeout: npm and brew downloads outlast the usual limit for a `!` command.
	harnessUpdateTimeout = 10 * time.Minute
)

// HarnessUpdateChecker reports installed harness CLIs against their newest releases
// (*discover.UpdateChecker).
type HarnessUpdateChecker interface {
	Check(ctx context.Context) []discover.HarnessVersion
	// Dismiss quiets a notice an update couldn't clear, until either version moves.
	Dismiss(h core.Harness, installed, latest string)
}

// SetHarnessUpdateChecker turns on the background harness version checks.
func (m *Model) SetHarnessUpdateChecker(c HarnessUpdateChecker) {
	m.harnessChecker = c
	m.nextHarnessCheck = m.currentNow().Add(harnessCheckDelay)
}

type harnessVersionsMsg struct {
	versions []discover.HarnessVersion
	// after: the harness whose `/update` command just ran, with its version before and whether
	// the command succeeded.
	after  core.Harness
	before string
	ranOK  bool
	// stuck: the update ran fine but that harness is still behind (its notice is now dismissed).
	stuck bool
}

func (m *Model) maybeCheckHarnesses(now time.Time) tea.Cmd {
	if m.harnessChecker == nil || m.harnessChecking > 0 || now.Before(m.nextHarnessCheck) {
		return nil
	}
	m.nextHarnessCheck = now.Add(harnessCheckEvery)
	return m.checkHarnessesCmd(harnessVersionsMsg{})
}

func (m *Model) checkHarnessesCmd(msg harnessVersionsMsg) tea.Cmd {
	m.harnessChecking++
	c := m.harnessChecker
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		msg.versions = c.Check(ctx)
		if msg.after == "" || !msg.ranOK {
			return msg
		}
		for i, v := range msg.versions {
			if v.Harness != msg.after {
				continue
			}
			// Still behind after an update that ran fine (when the version before is unknown,
			// still being behind is what counts).
			behind, _ := core.CompareVersions(v.Installed, v.Latest)
			if behind < 0 && (msg.before == "" || msg.before == v.Installed) {
				msg.stuck = true
				msg.versions[i].Available = false
				c.Dismiss(v.Harness, v.Installed, v.Latest)
			}
		}
		return msg
	}
}

func (m *Model) handleHarnessVersions(msg harnessVersionsMsg) {
	m.harnessChecking = max(0, m.harnessChecking-1)
	m.harnessVersions = msg.versions
	if msg.after == "" || !msg.ranOK {
		return // a failed update shows its own output in the shell box
	}
	v, ok := m.harnessVersion(msg.after)
	switch {
	case !ok:
		m.setToastFor(fmt.Sprintf("Updated %s, but dxh couldn't read its version", msg.after), 6*time.Second)
	case msg.stuck && strings.HasPrefix(v.UpdateCmd, string(v.Harness)+" "): // `claude update`
		m.setToastFor(fmt.Sprintf("%s left %s at %s · dxh won't mention %s again", v.UpdateCmd, v.Harness, v.Installed, v.Latest), 10*time.Second)
	case msg.stuck:
		m.setToastFor(fmt.Sprintf("%s is still %s · the update may have gone to another install than the one dxh runs (%s) · dxh won't mention %s again",
			v.Harness, v.Installed, shortenPath(v.Path), v.Latest), 12*time.Second)
	default:
		m.setToastFor(fmt.Sprintf("✓ %s is now %s", msg.after, v.Installed), 5*time.Second)
	}
}

func (m *Model) harnessVersion(h core.Harness) (discover.HarnessVersion, bool) {
	for _, v := range m.harnessVersions {
		if v.Harness == h {
			return v, true
		}
	}
	return discover.HarnessVersion{}, false
}

// harnessForUpdateRun reports which harness a `!` command updates, if it's one dxh offered.
func (m *Model) harnessForUpdateRun(command string) (core.Harness, bool) {
	command = strings.TrimSpace(command)
	if h, ok := m.harnessUpdateRuns[command]; ok {
		return h, true
	}
	for _, v := range m.harnessVersions {
		if v.UpdateCmd != "" && v.UpdateCmd == command {
			return v.Harness, true
		}
	}
	return "", false
}

// afterShellRun re-checks a harness's version once the update command dxh filled in finishes.
func (m *Model) afterShellRun(msg shellResultMsg) tea.Cmd {
	st := m.shellByTask[msg.taskID]
	if st == nil || st.Seq != msg.seq || m.harnessChecker == nil {
		return nil
	}
	h, ok := m.harnessForUpdateRun(st.Command)
	if !ok {
		return nil
	}
	before := ""
	if v, ok := m.harnessVersion(h); ok {
		before = v.Installed
	}
	return m.checkHarnessesCmd(harnessVersionsMsg{after: h, before: before, ranOK: msg.res.Err == nil && msg.res.ExitCode == 0})
}

// prepareHarnessUpdate handles `/update codex|claude|agy`: it fills the composer with the
// command that updates that harness as installed here, for you to run with Enter. dxh never
// runs it on its own.
func (m *Model) prepareHarnessUpdate(h core.Harness) (tea.Model, tea.Cmd) {
	if m.mode != modeChat || m.activeTaskID == "" {
		m.setToast("Open a session first: the update runs as a ! command in its folder")
		return m, nil
	}
	if len(m.attachments) > 0 {
		m.setToast("Remove the attached image first (Ctrl+X): a ! command can't carry one")
		return m, nil
	}
	lookup := m.harnessUpdateCommand
	if lookup == nil {
		lookup = discover.HarnessUpdateCommand
	}
	cmd, installed := lookup(h)
	switch {
	case !installed:
		m.setToastFor(fmt.Sprintf("%s isn't installed here (no %s command found)", h, h), 5*time.Second)
		return m, nil
	case cmd == "":
		m.setToastFor(fmt.Sprintf("dxh doesn't know how %s was installed here · update it the way you installed it", h), 6*time.Second)
		return m, nil
	}
	if m.harnessUpdateRuns == nil {
		m.harnessUpdateRuns = map[string]core.Harness{}
	}
	m.harnessUpdateRuns[cmd] = h
	m.inputRunes = []rune("!" + cmd)
	m.inputPos = len(m.inputRunes)
	m.scrollFromBottom = 0

	note := "Enter runs it here"
	if v, ok := m.harnessVersion(h); ok && v.Latest != "" {
		if c, ok := core.CompareVersions(v.Installed, v.Latest); ok && c < 0 {
			note = fmt.Sprintf("%s %s → %s · Enter runs it here", h, v.Installed, v.Latest)
		} else if ok {
			note = fmt.Sprintf("%s %s looks up to date · Enter runs the update anyway", h, v.Installed)
		}
	}
	if m.mgr != nil {
		if n := m.mgr.OpenSessions(h); n > 0 {
			note += fmt.Sprintf(" · %s open keep the old version until restarted", pluralize(n, string(h)+" session", string(h)+" sessions"))
		}
	}
	m.setToastFor(note, 10*time.Second)
	return m, nil
}

// updateNoticeLabel is the dim note on the rule above the composer listing what can be
// updated ("" when everything is current or it doesn't fit in width).
func (m *Model) updateNoticeLabel(width int) string {
	type item struct{ name, full, short, cmd string }
	var items []item
	if m.updateAvailableVer != "" && m.pendingReloadVer == "" {
		v := "v" + strings.TrimPrefix(m.updateAvailableVer, "v")
		items = append(items, item{"dxh", "dxh " + v, "dxh " + v, "/update"})
	}
	for _, v := range m.harnessVersions {
		if v.Available {
			h := string(v.Harness)
			items = append(items, item{h, h + " " + v.Installed + " → " + v.Latest, h + " " + v.Latest, "/update " + h})
		}
	}
	if len(items) == 0 {
		return ""
	}
	join := func(f func(item) string) string {
		parts := make([]string, len(items))
		for i, it := range items {
			parts[i] = f(it)
		}
		return " ↑ " + strings.Join(parts, "  ·  ") + " "
	}
	candidates := []string{
		join(func(it item) string { return it.full + " · " + it.cmd }),
		join(func(it item) string { return it.short + " · " + it.cmd }),
		join(func(it item) string { return it.cmd }),
	}
	for _, label := range candidates {
		if utf8.RuneCountInString(label)+8 <= width {
			return label
		}
	}
	return ""
}
