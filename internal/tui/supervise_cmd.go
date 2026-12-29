package tui

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
)

// superviseForm is /supervise's picker, drawn above the message box: who supervises.
type superviseForm struct {
	taskID      string
	instruction string
	harnesses   []core.Harness
	harness     int
	model       int
	onModel     bool // ←→ change the model, not the agent
	on          bool
}

// handleSuperviseCommand runs "/supervise [instruction]", "/supervise off" and "/supervise on".
func (m *Model) handleSuperviseCommand(snap manager.TaskSnapshot, args string) (tea.Model, tea.Cmd) {
	args = strings.TrimSpace(args)
	switch strings.ToLower(args) {
	case "off", "stop":
		if !snap.Supervision.On() {
			m.setToast("This session isn't supervised")
			return m, nil
		}
		mgr, id := m.mgr, snap.Task.ID
		return m, func() tea.Msg { return superviseDoneMsg{"turn supervision off", mgr.StopSupervise(id)} }
	case "on":
		return m, m.startSupervise(snap.Task.ID, core.SuperviseRequest{Again: true})
	}
	if snap.Supervises != "" {
		m.setErrorToast("This session is a supervisor itself")
		return m, nil
	}
	f := &superviseForm{taskID: snap.Task.ID, instruction: args, on: snap.Supervision.On()}
	for _, h := range []core.Harness{core.HarnessCodex, core.HarnessAgy, core.HarnessClaude} {
		if m.harnessInstalled(h) {
			f.harnesses = append(f.harnesses, h)
		}
	}
	if len(f.harnesses) == 0 {
		m.setErrorToast("No agent is installed to supervise with")
		return m, nil
	}
	pick := core.DefaultSupervisor(snap.Task.ActiveHarness, f.harnesses)
	if s := snap.Supervision; s.On() {
		pick = s.Harness
		if args == "" {
			f.instruction = s.Instruction
		}
	}
	f.harness = max(0, slices.Index(f.harnesses, pick))
	m.supervise = f
	m.resetSuperviseModel()
	if s := snap.Supervision; s.On() && s.Harness == pick {
		f.model, _ = discover.ProfileFor(pick).MatchOption(m.modelOptionsForHarness(pick), s.Model, s.Effort)
	}
	m.prevMode, m.mode = modeChat, modeSupervise
	return m, m.refreshModelsCmd(pick)
}

func (m *Model) resetSuperviseModel() {
	f := m.supervise
	f.model = 0
	for i, o := range m.modelOptionsForHarness(f.harnesses[f.harness]) {
		if o.IsDefault {
			f.model = i
			return
		}
	}
}

// superviseDoneMsg is how a supervision command went; the change itself comes as an update.
type superviseDoneMsg struct {
	what string
	err  error
}

func (m *Model) startSupervise(taskID string, req core.SuperviseRequest) tea.Cmd {
	mgr := m.mgr
	return func() tea.Msg { return superviseDoneMsg{"start supervision", mgr.Supervise(taskID, req)} }
}

func (m *Model) updateSupervise(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.supervise
	key := msg.String()
	if f == nil || f.taskID != m.activeTaskID {
		m.mode, m.supervise = modeChat, nil
		return m, nil
	}
	h := f.harnesses[f.harness]
	models := m.modelOptionsForHarness(h)
	f.model = min(f.model, max(0, len(models)-1))
	turn := func(at *int, n, by int) { *at = (*at + by + n) % n }
	by := 0
	switch key {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc":
		m.mode, m.supervise = modeChat, nil
		return m, nil
	case "enter":
		req := core.SuperviseRequest{Harness: h, Instruction: f.instruction}
		if len(models) > 0 && models[f.model].ID != "" {
			opt := models[f.model]
			req.Model, req.Effort = discover.ProfileFor(h).ResolveOption(opt, opt.DefaultEffort)
		}
		m.mode, m.supervise = modeChat, nil
		return m, m.startSupervise(f.taskID, req)
	case "up", "down", "tab", "shift+tab", "ctrl+p", "ctrl+n":
		f.onModel = !f.onModel
		return m, nil
	case "left":
		by = -1
	case "right":
		by = 1
	}
	switch {
	case by == 0:
	case !f.onModel:
		turn(&f.harness, len(f.harnesses), by)
		m.resetSuperviseModel()
		return m, m.refreshModelsCmd(f.harnesses[f.harness])
	case len(models) > 0:
		turn(&f.model, len(models), by)
	}
	return m, nil
}

func (m *Model) renderSuperviseForm(width int) []string {
	f := m.supervise
	if f == nil {
		return nil
	}
	h := f.harnesses[f.harness]
	title := "Supervise this session"
	if f.on {
		title = "Change who supervises this session"
	}
	what := "sees that your last request gets done · /supervise <instruction> to say more"
	if f.instruction != "" {
		what = "“" + core.OneLine(f.instruction, 400) + "”"
	}
	out := []string{styleDivider.Render(strings.Repeat("─", width)), " " + styleText.Bold(true).Render(title),
		" " + styleDim.Render(truncateDisplay(what, width-2)), ""}
	row := func(active bool, label, value string) {
		mark, name := "  ", styleMuted.Render(padRightDisplay(label, 9))
		if active {
			mark, name = stylePromptCaret.Render("❯ "), styleText.Bold(true).Render(padRightDisplay(label, 9))
		}
		out = append(out, clipANSIWidth(" "+mark+name+value, width))
	}
	var agents []string
	for i, x := range f.harnesses {
		if i == f.harness {
			agents = append(agents, lipgloss.NewStyle().Bold(true).Reverse(true).Foreground(harnessColor(x)).Render(" "+string(x)+" "))
		} else {
			agents = append(agents, " "+harnessStyle(x).Bold(false).Render(string(x))+" ")
		}
	}
	row(!f.onModel, "Agent", strings.Join(agents, " "))

	model := "chosen by " + string(h)
	if models := m.modelOptionsForHarness(h); len(models) > 0 {
		opt := models[min(f.model, len(models)-1)]
		if model = opt.Label; model == "" {
			model = opt.ID
		}
		if opt.DefaultEffort != "" {
			model += " (" + opt.DefaultEffort + ")"
		}
	}
	if f.onModel {
		row(true, "Model", styleDim.Render("‹ ")+styleText.Render(model)+styleDim.Render(" ›"))
	} else {
		row(false, "Model", styleText.Render(model))
	}

	return append(out, "", " "+styleDim.Render(truncateDisplay("↑↓ move · ←→ change · Enter start · Esc cancel", width-2)))
}

// renderSuperviseLine is the line above the message box that says a session is supervised, or
// is a supervisor.
func (m *Model) renderSuperviseLine(snap manager.TaskSnapshot, width int, spin string) []string {
	if snap.Supervises != "" {
		name := snap.Supervises
		if w, ok := m.mgr.SnapshotMeta(snap.Supervises); ok {
			name = w.Task.Name
		}
		return []string{" " + styleDim.Render(truncateDisplay("supervises “"+name+"” · it checks each turn, and can edit files", width-2))}
	}
	s := snap.Supervision
	if !s.On() {
		return nil
	}
	dot, status := harnessStyle(s.Harness).Render("●"), styleMuted
	switch {
	case s.NeedsYou():
		dot, status = styleWarnBadge.Render("●"), styleWarnBadge
	case s.Phase == core.SuperviseChecking && spin != "":
		dot = renderSpinner(spin, snap.Task.ID+"/supervisor")
	}
	left := " " + dot + " " + styleText.Render("supervised by ") + harnessStyle(s.Harness).Render(string(s.Harness))
	const off = " · /supervise off"
	room := width - lipgloss.Width(left) - 1
	text := s.Status()
	model, _ := discover.ProfileFor(s.Harness).DisplayModelEffort(s.Model, s.Effort)
	if model != "" && !s.NeedsYou() && room >= len(" · ")+lipgloss.Width(model+" · "+text)+len(off) {
		left += styleDim.Render(" · " + model)
		room = width - lipgloss.Width(left) - 1
	}
	if room >= 20+len(off) {
		return []string{left + status.Render(truncateDisplay(" · "+text, room-len(off)+1)) + styleDim.Render(off)}
	}
	return []string{left + status.Render(truncateDisplay(" · "+text, max(1, room)))}
}

// supervisorHeader is who a supervisor's message is from: "codex · supervisor · round 1 of 5".
func supervisorHeader(h core.Harness, status string) string {
	return harnessStyle(h).Render(string(h)) + styleDim.Render(" · supervisor · "+status)
}
