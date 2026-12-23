package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/peer"
)

// peerViewSlashCommands are the dxh commands that work on a session on another host: each
// is carried out by that host. Other dxh commands act on this computer's sessions, so the
// remote view says so instead of sending them to the remote agent as a message.
var peerViewSlashCommands = []slashCommand{
	{
		Name:    "model",
		Args:    "[model-id] [effort]",
		Desc:    "View or change this session's model on its host",
		Details: "No arg opens the picker with the host's own models; or give a model ID and/or an effort (e.g. /model xhigh).",
	},
	{Name: "cancel", Desc: "Cancel the running turn on its host"},
	{Name: "auto", Desc: "Auto-approve tool calls on its host (side-effect guard on)"},
	{Name: "ask", Desc: "Ask before every tool call on its host"},
	{Name: "pull", Desc: "Copy this session to this computer"},
	{
		Name:    "update",
		Args:    "[check|force|vX.Y.Z]",
		Desc:    "Update dxh on this session's host",
		Details: "Installs the latest dxh release on the host (as /peer update does from your local view); it reloads, so this view closes until you open it again.",
		Options: []slashArgOption{
			{Value: "check", Desc: "Only check whether the host is up to date"},
			{Value: "force", Desc: "Reinstall the latest release even if up to date"},
		},
	},
	{Name: "local", Desc: "Leave this session for your local view"},
	{Name: "back", Desc: "Leave this session (alias for /local)", HiddenWhenEmpty: true},
}

func isPeerViewSlashCommand(name string) bool {
	for _, c := range peerViewSlashCommands {
		if c.Name == name {
			return true
		}
	}
	return false
}

// peerViewSlashMenu is the remote view's slash menu: its commands run through handlePeerViewSubmit.
func (m *Model) peerViewSlashMenu() slashMenu {
	return slashMenu{
		cmds: peerViewSlashCommands,
		args: m.peerSlashArgDropdown,
		run: func(name, args string) (tea.Model, tea.Cmd) {
			txt := "/" + name
			if args != "" {
				txt += " " + args
			}
			m.inputRunes = nil
			m.inputPos = 0
			m.slashCursor = 0
			m.slashHidden = false
			return m.handlePeerViewSubmit(txt)
		},
	}
}

// peerSlashArgDropdown offers, after "/model ", the host's models and the efforts of the
// session's current model, once the host has sent its list.
func (m *Model) peerSlashArgDropdown(input string) (bool, slashCommand, string, []slashArgOption) {
	active, cmd, query, opts := slashArgDropdownStateIn(input, peerViewSlashCommands)
	if !active || cmd.Name != "model" || m.peerViewTask == nil || strings.Contains(query, " ") {
		return active, cmd, query, opts
	}
	h := m.peerViewTask.Task.ActiveHarness
	models := m.peerModelOptions(h)
	if len(models) == 0 {
		return active, cmd, query, nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	for _, o := range models {
		if o.ID == "" {
			continue
		}
		if q == "" || strings.Contains(strings.ToLower(o.ID), q) || strings.Contains(strings.ToLower(o.Label), q) {
			opts = append(opts, slashArgOption{Value: o.ID, Desc: o.Label})
		}
	}
	task := m.peerViewTask.Task
	mi, _ := discover.ProfileFor(h).MatchOption(models, task.Model, task.Effort)
	if cur := models[mi]; cur.ID != "" {
		for _, e := range cur.Efforts {
			if q == "" || strings.HasPrefix(e, q) {
				opts = append(opts, slashArgOption{Value: e, Desc: "effort, keeping " + cur.Label})
			}
		}
	}
	return true, cmd, query, opts
}

// renderPeerSlashMenu draws the remote view's slash menus below its composer.
func (m *Model) renderPeerSlashMenu(width int) []string {
	if m.peerModelOpen || m.slashHidden || m.peerViewTask == nil {
		return nil
	}
	input := string(m.inputRunes)
	if active, prefix, matches := slashDropdownStateIn(input, peerViewSlashCommands); active {
		if len(matches) == 0 && isBuiltinSlashCommand(prefix) {
			msg := fmt.Sprintf("  /%s works on this computer's sessions, not on @%s", prefix, m.peerViewPeer)
			return []string{styleDim.Render(truncateDisplay(msg, max(12, width-2)))}
		}
		cur := min(m.slashCursor, max(0, len(matches)-1))
		return renderSlashDropdown(prefix, matches, cur, string(m.peerViewTask.Task.ActiveHarness), width)
	}
	if active, cmd, query, opts := m.peerSlashArgDropdown(input); active {
		cur := min(m.slashCursor, max(0, len(opts)-1))
		return renderSlashArgDropdown(cmd, query, opts, cur, width)
	}
	return nil
}

// peerModelOptions is the host's own model list for h ("" options first when the host
// couldn't confirm it, as modelOptionsForHarness does locally). nil until it arrives.
func (m *Model) peerModelOptions(h core.Harness) []discover.ModelOption {
	pm, ok := m.peerModels[h]
	if !ok || len(pm.Models) == 0 {
		return nil
	}
	if !pm.Live && h != core.HarnessClaude {
		return append([]discover.ModelOption{accountChoiceOption(h)}, pm.Models...)
	}
	return pm.Models
}

// modelPanelOptions is what the model picker offers: the host's list for a session on
// another host, this computer's otherwise.
func (m *Model) modelPanelOptions() []discover.ModelOption {
	if m.peerModelOpen {
		if opts := m.peerModelOptions(m.modelHarness); len(opts) > 0 {
			return opts
		}
		return []discover.ModelOption{accountChoiceOption(m.modelHarness)}
	}
	return m.modelOptionsForHarness(m.modelHarness)
}

// modelPanelTask is the session the model picker describes.
func (m *Model) modelPanelTask() (core.Task, bool) {
	if m.peerModelOpen {
		if m.peerViewTask == nil || m.peerViewTask.Task.ID != m.modelTaskID {
			return core.Task{}, false
		}
		return m.peerViewTask.Task, true
	}
	snap, ok := m.mgr.Snapshot(m.modelTaskID)
	return snap.Task, ok
}

// peerSupportsModels reports whether the host's stream answers set_model / list_models: it
// says so in its state frames (peer.PeerFeatureModels).
func (m *Model) peerSupportsModels() bool {
	return m.peerHasModels
}

// peerModelsUnsupportedNote tells the user to update a host whose dxh can't change models.
func (m *Model) peerModelsUnsupportedNote() string {
	runs := "an older dxh"
	if m.peerViewVersion != "" {
		runs = "dxh " + m.peerViewVersion
	}
	return fmt.Sprintf("@%s runs %s, which can't change models from here: update it with /peer update %s (from your local view)", m.peerViewPeer, runs, m.peerViewPeer)
}

// askPeerModels asks the host for its model list for h, once per view.
func (m *Model) askPeerModels(h core.Harness) tea.Cmd {
	if m.peerModelsAsked[h] {
		return nil
	}
	if m.peerModelsAsked == nil {
		m.peerModelsAsked = map[core.Harness]bool{}
	}
	m.peerModelsAsked[h] = true
	return m.sendPeerActionCmd(peer.StreamAction{Type: "list_models", TaskID: m.peerViewTaskID, Harness: h})
}

// maybeAskPeerModels starts fetching the host's models as soon as "/model" is typed, so the
// choices are there by the time they're needed.
func (m *Model) maybeAskPeerModels() tea.Cmd {
	if m.peerViewTask == nil || !strings.HasPrefix(strings.ToLower(string(m.inputRunes)), "/model") || !m.peerSupportsModels() {
		return nil
	}
	return m.askPeerModels(m.peerViewTask.Task.ActiveHarness)
}

// openPeerModelPicker opens the model picker on the host's session, preselecting its model.
func (m *Model) openPeerModelPicker() {
	if m.peerViewTask == nil {
		return
	}
	t := m.peerViewTask.Task
	m.modelTaskID = t.ID
	m.modelHarness = t.ActiveHarness
	m.modelField = 0
	m.peerModelOpen = true
	m.modelOptIdx, m.modelEffortIdx = discover.ProfileFor(t.ActiveHarness).MatchOption(m.modelPanelOptions(), t.Model, t.Effort)
}

// peerModelCommand runs /model [model] [effort] on the host's session.
func (m *Model) peerModelCommand(args string) (tea.Model, tea.Cmd) {
	if m.peerViewTask == nil || m.peerViewTaskID == "" {
		m.setErrorToast("No active session selected on @" + m.peerViewPeer)
		return m, nil
	}
	if !m.peerSupportsModels() {
		m.setErrorToast(m.peerModelsUnsupportedNote())
		return m, nil
	}
	t := m.peerViewTask.Task
	h := t.ActiveHarness
	if args == "" {
		if len(m.peerModelOptions(h)) > 0 {
			m.openPeerModelPicker()
			return m, nil
		}
		m.peerModelWanted = true
		m.setToast(fmt.Sprintf("Asking @%s for its %s models…", m.peerViewPeer, h))
		if cmd := m.askPeerModels(h); cmd != nil {
			return m, cmd
		}
		return m, nil
	}
	parts := strings.Fields(args)
	modelArg, effortArg := parts[0], ""
	if len(parts) > 1 {
		effortArg = parts[1]
	} else {
		switch strings.ToLower(modelArg) {
		case "low", "medium", "high", "xhigh", "max":
			effortArg = strings.ToLower(modelArg)
			modelArg = t.Model
		}
	}
	prof := discover.ProfileFor(h)
	model, effort := prof.NormalizeModelEffort(modelArg, effortArg)
	if model == "" {
		// "/model default", or an effort on a session with no model yet: pin the host's
		// preselected model, as /model does locally.
		if opts := m.peerModelOptions(h); len(opts) > 0 {
			eff := effort
			if eff == "" {
				eff = opts[0].DefaultEffort
			}
			model, effort = prof.ResolveOption(opts[0], eff)
		}
	}
	return m, m.sendPeerActionCmd(peer.StreamAction{Type: "set_model", TaskID: m.peerViewTaskID, Model: model, Effort: effort})
}

// peerUpdateCommand runs /update [check|force|vX.Y.Z] for the session's host: the same request
// as /peer update <host>. Its result arrives as a toast (peerUpdateDoneMsg).
func (m *Model) peerUpdateCommand(args string) (tea.Model, tea.Cmd) {
	var req peer.UpdatePeerRequest
	for _, tok := range strings.Fields(args) {
		switch strings.ToLower(tok) {
		case "check", "--check":
			req.CheckOnly = true
		case "force", "--force":
			req.Force = true
		default:
			req.TargetVersion = tok
		}
	}
	what := "Updating dxh on @" + m.peerViewPeer + "…"
	if req.CheckOnly {
		what = "Checking dxh on @" + m.peerViewPeer + "…"
	}
	m.setToast("⑂ " + what)
	// seq -1 never matches the peer card, so the result is a toast here.
	return m, m.updatePeerCmd(-1, m.peerViewPeer, req)
}

// handlePeerModelsFrame stores the host's model list and opens a picker that was waiting for it.
func (m *Model) handlePeerModelsFrame(pm *discover.ProviderModels) {
	if pm == nil || len(pm.Models) == 0 {
		if m.peerModelWanted {
			m.peerModelWanted = false
			m.setErrorToast("@" + m.peerViewPeer + " didn't report any models")
		}
		return
	}
	if m.peerModels == nil {
		m.peerModels = map[core.Harness]discover.ProviderModels{}
	}
	m.peerModels[pm.Harness] = *pm
	if m.peerModelWanted && m.peerViewTask != nil && m.peerViewTask.Task.ActiveHarness == pm.Harness {
		m.peerModelWanted = false
		m.openPeerModelPicker()
	}
}

// peerActionErrorNote explains an old host's "unknown action" reply to /model.
func (m *Model) peerActionErrorNote(errText string) string {
	if strings.Contains(errText, `unknown action "set_model"`) || strings.Contains(errText, `unknown action "list_models"`) {
		m.peerModelWanted = false
		m.peerHasModels = false
		return m.peerModelsUnsupportedNote()
	}
	return ""
}

// resetPeerComposerState clears the remote view's menus and /model state (entering or leaving a view).
func (m *Model) resetPeerComposerState() {
	m.slashCursor = 0
	m.slashHidden = false
	m.peerViewVersion = ""
	m.peerHasModels = false
	m.peerModels = nil
	m.peerModelsAsked = nil
	m.peerModelWanted = false
	m.peerModelOpen = false
}
