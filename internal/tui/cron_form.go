package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/cron"
)

type cronField int

const (
	cronFieldName cronField = iota
	cronFieldSchedule
	cronFieldTimezone
	cronFieldPrompt
	cronFieldHarness
	cronFieldSession
	cronFieldOverlap
	cronFieldTopic
	cronFieldSave
	cronFieldCancel
	cronFieldCount
)

const cronFormLabelW = 11

// cronForm is the Add / Edit Cron Job panel.
type cronForm struct {
	base    core.CronJob // what the form opened with; no ID when adding
	field   cronField
	name    lineField
	when    lineField
	zone    lineField // IANA name; empty is the host's local time
	prompt  lineField
	topic   lineField
	harness core.Harness
	session core.CronSessionMode
	overlap core.CronOverlapPolicy
	err     string // why the last save didn't work

	topY int // where the last frame drew the panel, for the mouse
	hits []cronFormHit
}

type cronFormHit struct {
	row, x0, x1 int
	field       cronField
	pick        func(*cronForm) // the choice under the pointer
}

// lineField is an editable text with a cursor.
type lineField struct {
	text []rune
	pos  int
}

func newLineField(text string) lineField {
	r := []rune(text)
	return lineField{text: r, pos: len(r)}
}

func (f *lineField) value() string { return strings.TrimSpace(string(f.text)) }

func (f *lineField) insert(text string, multiline bool) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if !multiline {
		text = strings.ReplaceAll(text, "\n", " ")
	}
	r := []rune(strings.ReplaceAll(text, "\t", "  "))
	f.text = slices.Insert(f.text, f.pos, r...)
	f.pos += len(r)
}

func (f *lineField) edit(msg tea.KeyMsg, multiline bool) {
	if msg.Paste {
		f.insert(string(msg.Runes), multiline)
		return
	}
	switch msg.String() {
	case "left":
		f.pos = max(0, f.pos-1)
	case "right":
		f.pos = min(len(f.text), f.pos+1)
	case "home", "ctrl+a":
		f.pos = 0
	case "end", "ctrl+e":
		f.pos = len(f.text)
	case "backspace":
		if f.pos > 0 {
			f.text = slices.Delete(f.text, f.pos-1, f.pos)
			f.pos--
		}
	case "delete":
		if f.pos < len(f.text) {
			f.text = slices.Delete(f.text, f.pos, f.pos+1)
		}
	case "ctrl+u":
		f.text, f.pos = slices.Delete(f.text, 0, f.pos), 0
	case "alt+enter", "ctrl+j":
		if multiline {
			f.insert("\n", true)
		}
	default:
		if (msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace) && !msg.Alt {
			f.insert(string(msg.Runes), multiline)
		}
	}
}

// openCronForm opens the form for job, or for a new one set up like the open session.
func (m *Model) openCronForm(job *core.CronJob) {
	form := cronForm{harness: core.HarnessClaude, session: core.CronSessionReuse, overlap: core.CronOverlapSkip}
	if job != nil {
		form.base = *job
	} else if snap, ok := m.mgr.SnapshotMeta(m.activeTaskID); ok {
		t := snap.Task
		form.base = core.CronJob{
			ProjectRoot: m.activeProject(), Cwd: t.Cwd, Harness: t.ActiveHarness, Model: t.Model, Effort: t.Effort,
			SessionMode: form.session, OverlapPolicy: form.overlap,
		}
		if t.PermissionMode == core.PermAsk {
			form.base.Permission = core.PermAsk // what a careful session schedules is careful too
		}
	}
	b := form.base
	form.name, form.when, form.zone = newLineField(b.Name), newLineField(b.Schedule), newLineField(b.Timezone)
	form.prompt, form.topic = newLineField(b.Prompt), newLineField(b.TopicSlug)
	if b.Harness != "" {
		form.harness = b.Harness
	}
	if b.SessionMode != "" {
		form.session = b.SessionMode
	}
	if b.OverlapPolicy != "" {
		form.overlap = b.OverlapPolicy
	}
	m.cronDeleteID = ""
	m.clearHover()
	m.cronForm = form
	m.prevMode, m.mode = modeChat, modeCronForm
}

// openCronDraft opens the form for a new job on what a sentence says. The draft goes in the
// fields, not in base, so that saving checks it like anything typed.
func (m *Model) openCronDraft(sentence string) {
	draft := cron.ParseNatural(sentence)
	m.openCronForm(nil)
	f := &m.cronForm
	f.name, f.when = newLineField(draft.Name), newLineField(draft.Schedule)
	f.zone, f.prompt = newLineField(draft.Timezone), newLineField(draft.Prompt)
	f.field = cronFieldSchedule
	if !draft.Matched {
		m.setToast("No schedule found in that · type one, then Enter saves")
		return
	}
	if _, err := f.checkSchedule(m.currentNow()); err == nil { // else the form says what's wrong with it
		f.field = cronFieldSave
		m.setToast("◷ " + cronWhen(draft.Schedule, draft.Timezone) + " · Enter saves")
	}
}

func (f *cronForm) editing() bool { return f.base.ID != "" }

func (f *cronForm) textField() *lineField {
	switch f.field {
	case cronFieldName:
		return &f.name
	case cronFieldSchedule:
		return &f.when
	case cronFieldTimezone:
		return &f.zone
	case cronFieldPrompt:
		return &f.prompt
	case cronFieldTopic:
		return &f.topic
	}
	return nil
}

func cycleChoice[T comparable](all []T, cur T, delta int) T {
	return all[(slices.Index(all, cur)+delta+len(all))%len(all)]
}

var (
	cronSessionModes = []core.CronSessionMode{core.CronSessionReuse, core.CronSessionFresh}
	cronOverlaps     = []core.CronOverlapPolicy{core.CronOverlapSkip, core.CronOverlapQueue}
)

func (f *cronForm) cycle(delta int) {
	switch f.field {
	case cronFieldHarness:
		f.harness = cycleChoice(allHarnesses, f.harness, delta)
	case cronFieldSession:
		f.session = cycleChoice(cronSessionModes, f.session, delta)
	case cronFieldOverlap:
		f.overlap = cycleChoice(cronOverlaps, f.overlap, delta)
	case cronFieldSave:
		f.field = cronFieldCancel
	case cronFieldCancel:
		f.field = cronFieldSave
	}
}

// modelEffort is what the job will run with. Another harness has other models, so changing the
// harness leaves them to its defaults.
func (f *cronForm) modelEffort() (model, effort string) {
	if f.harness != f.base.Harness {
		return "", ""
	}
	return f.base.Model, f.base.Effort
}

// timezone is the zone as typed, "" for the host's local time.
func (f *cronForm) timezone() string {
	if tz := f.zone.value(); !strings.EqualFold(tz, "local") {
		return tz
	}
	return ""
}

func (f *cronForm) location() (*time.Location, error) {
	tz := f.timezone()
	if tz == "" { // which LoadLocation takes for UTC
		return time.Local, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown timezone %q, use a name like Europe/Madrid", tz)
	}
	return loc, nil
}

// checkTimezone says what's wrong with the timezone. One the job already has is fine: the
// server knows it, even if this computer doesn't.
func (f *cronForm) checkTimezone() error {
	if f.editing() && f.timezone() == f.base.Timezone {
		return nil
	}
	_, err := f.location()
	return err
}

// checkSchedule describes the schedule as typed, or says what's wrong with it.
func (f *cronForm) checkSchedule(now time.Time) (string, error) {
	expr := f.when.value()
	s, err := cron.Parse(expr)
	if err != nil {
		return "", err
	}
	text := cron.Describe(expr)
	loc, err := f.location()
	if err != nil {
		return text, nil // checkTimezone's to report
	}
	anchor := now
	if f.editing() && s.Interval() == 0 && !f.base.CreatedAt.IsZero() {
		anchor = f.base.CreatedAt
	}
	next, ok := s.NextFrom(now, anchor, loc)
	switch {
	case ok:
		return text + " · next " + next.In(loc).Format("Mon Jan 2 15:04"), nil
	case expr == f.base.Schedule: // a job that has had its run can still be edited
		return text, nil
	case s.AllOneShot():
		return "", fmt.Errorf("%q has already passed", expr)
	}
	return "", fmt.Errorf("%q never comes round", expr)
}

func (m *Model) updateCronForm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := &m.cronForm
	text := f.textField()
	if msg.Paste {
		if text != nil {
			f.err = ""
			text.edit(msg, f.field == cronFieldPrompt)
		}
		return m, nil
	}
	switch key := msg.String(); key {
	case "ctrl+c":
		return m.requestQuit("Ctrl+C")
	case "esc":
		m.mode = modeChat
	case "tab", "down":
		f.field = (f.field + 1) % cronFieldCount
	case "shift+tab", "up":
		f.field = (f.field + cronFieldCount - 1) % cronFieldCount
	case "ctrl+s":
		m.saveCronForm()
	case "enter":
		if f.field == cronFieldCancel {
			m.mode = modeChat
			return m, nil
		}
		m.saveCronForm()
	default:
		if text != nil {
			f.err = ""
			text.edit(msg, f.field == cronFieldPrompt)
			return m, nil
		}
		switch key {
		case "left", "h":
			f.cycle(-1)
		case "right", "l", " ":
			f.cycle(1)
		case "1", "2", "3":
			if f.field == cronFieldHarness {
				f.harness = allHarnesses[key[0]-'1']
			}
		}
	}
	return m, nil
}

// input is what saving the form sends: for a job being edited, only what changed.
func (f *cronForm) input() core.CronJobInput {
	name, when, prompt, topic := f.name.value(), f.when.value(), f.prompt.value(), f.topic.value()
	tz := f.timezone()
	model, effort := f.modelEffort()
	in := core.CronJobInput{
		Name: &name, Schedule: &when, Timezone: &tz, Prompt: &prompt, TopicSlug: &topic,
		Harness: &f.harness, Model: &model, Effort: &effort,
		SessionMode: &f.session, OverlapPolicy: &f.overlap,
	}
	b := &f.base
	if !f.editing() {
		in.Cwd, in.ProjectRoot, in.Permission = &b.Cwd, &b.ProjectRoot, &b.Permission
		return in
	}
	dropUnchanged(&in.Name, b.Name)
	dropUnchanged(&in.Schedule, b.Schedule)
	dropUnchanged(&in.Timezone, b.Timezone)
	dropUnchanged(&in.Prompt, b.Prompt)
	dropUnchanged(&in.TopicSlug, b.TopicSlug)
	dropUnchanged(&in.Harness, b.Harness)
	dropUnchanged(&in.Model, b.Model)
	dropUnchanged(&in.Effort, b.Effort)
	dropUnchanged(&in.SessionMode, b.SessionMode)
	dropUnchanged(&in.OverlapPolicy, b.OverlapPolicy)
	return in
}

func dropUnchanged[T comparable](field **T, was T) {
	if **field == was {
		*field = nil
	}
}

func (m *Model) saveCronForm() {
	f := &m.cronForm
	fail := func(field cronField, why string) { f.field, f.err = field, why }
	if _, err := f.checkSchedule(m.currentNow()); err != nil {
		fail(cronFieldSchedule, err.Error())
		return
	}
	if err := f.checkTimezone(); err != nil {
		fail(cronFieldTimezone, err.Error())
		return
	}
	if f.prompt.value() == "" {
		fail(cronFieldPrompt, "Say what the job should do")
		return
	}
	if f.topic.value() != "" && core.NormalizeHQTopicSlug(f.topic.value()) == "" {
		fail(cronFieldTopic, "A topic slug needs letters or digits")
		return
	}
	if (!f.editing() || f.harness != f.base.Harness) && !m.harnessInstalled(f.harness) {
		fail(cronFieldHarness, string(f.harness)+" isn't installed here")
		return
	}
	var job core.CronJob
	var err error
	verb := "Scheduled "
	if f.editing() {
		verb = "Updated "
		job, err = m.mgr.CronUpdate(f.base.ID, f.input())
	} else {
		job, err = m.mgr.CronCreate(f.input())
	}
	if err != nil {
		f.err = err.Error() // keep what was typed
		return
	}
	m.mode = modeChat
	m.selectHQTab(hqTabCron)
	m.cronSelectionKey = cronKey(job.ID)
	m.setToast("◷ " + verb + cronName(job) + " · " + cronWhen(job.Schedule, job.Timezone))
}

// --- Rendering ---

// render returns the text on one line, scrolled to keep the cursor in view while focused.
func (f *lineField) render(width int, focused, cursorOn bool) string {
	if !focused {
		return styleText.Render(truncateDisplay(string(f.text), width))
	}
	cols := func(from, to int) int { return lipgloss.Width(string(f.text[from:to])) }
	start, end := f.pos, min(f.pos+1, len(f.text))
	for start > 0 && cols(start-1, end) < width {
		start--
	}
	for end < len(f.text) && cols(start, end+1) < width {
		end++
	}
	return renderWithCursor(f.text[start:end], f.pos-start, cursorOn)
}

func renderWithCursor(text []rune, pos int, on bool) string {
	if pos >= len(text) {
		if on {
			return styleText.Render(string(text)) + styleText.Render("_")
		}
		return styleText.Render(string(text)) + " "
	}
	if !on {
		return styleText.Render(string(text))
	}
	return styleText.Render(string(text[:pos])) + styleCursorBlock.Render(string(text[pos])) + styleText.Render(string(text[pos+1:]))
}

// renderLines wraps the text and returns up to maxRows lines around the cursor.
func (f *lineField) renderLines(width, maxRows int, focused, cursorOn bool) []string {
	spans := wrapComposerLines(f.text, max(1, width-1))
	lines := make([]string, len(spans))
	at := 0
	for i, span := range spans {
		text := f.text[span.start:span.end]
		here := f.pos >= span.start && (f.pos < span.end || (f.pos == span.end && (span.newline || i == len(spans)-1)))
		if focused && here {
			at = i
			lines[i] = renderWithCursor(text, f.pos-span.start, cursorOn)
		} else {
			lines[i] = styleText.Render(string(text))
		}
	}
	start := max(0, min(at-maxRows+1, len(lines)-maxRows))
	return lines[start:min(len(lines), start+maxRows)]
}

func (m *Model) renderInlineCronForm(width int) []string {
	f := &m.cronForm
	f.hits = nil
	valueW := max(8, width-3-cronFormLabelW-1)
	cursorOn := m.cursorVisible()

	var rows []string
	focusRow := 0
	add := func(field cronField, label, value string) {
		bar := "   "
		if f.field == field {
			bar = " " + styleSelectBar.Render("▌") + " "
			focusRow = len(rows)
		}
		f.hits = append(f.hits, cronFormHit{row: len(rows), x0: 0, x1: width - 1, field: field})
		rows = append(rows, bar+styleMuted.Render(padRightDisplay(label, cronFormLabelW))+value)
	}
	under := func(value string) { rows = append(rows, strings.Repeat(" ", 3+cronFormLabelW)+value) }
	text := func(field cronField, label, placeholder string, line *lineField) {
		focused := f.field == field
		if len(line.text) > 0 {
			add(field, label, line.render(valueW, focused, cursorOn))
			return
		}
		value := ""
		if focused {
			value = renderWithCursor(nil, 0, cursorOn)
		}
		add(field, label, value+styleDim.Render(truncateDisplay(placeholder, valueW-lipgloss.Width(value))))
	}
	type option struct {
		label  string
		style  lipgloss.Style
		chosen bool
		pick   func(*cronForm)
	}
	choice := func(field cronField, label string, options ...option) {
		value, x := "", 3+cronFormLabelW
		var hits []cronFormHit
		for _, o := range options {
			style := stylePillIdle
			if o.chosen {
				style = stylePillActive.Foreground(o.style.GetForeground())
			}
			pill := style.Render(o.label)
			hits = append(hits, cronFormHit{row: len(rows), x0: x, x1: x + lipgloss.Width(pill) - 1, field: field, pick: o.pick})
			value += pill
			x += lipgloss.Width(pill)
		}
		f.hits = append(f.hits, hits...) // before the row's own, which covers them
		add(field, label, value)
	}

	title := "Add Cron Job"
	if f.editing() {
		title = "Edit Cron Job"
	}
	rows = append(rows, "  "+styleDrawerTitle.Render("◷ "+title)+styleDim.Render("  ("+hqOneLine(shortenPath(f.base.Cwd))+")"))

	text(cronFieldName, "Name:", "(optional, taken from the prompt)", &f.name)
	text(cronFieldSchedule, "Schedule:", "0 9 * * 1-5 (multiple: ; ) · every 30m · @daily", &f.when)
	switch preview, err := f.checkSchedule(m.currentNow()); {
	case f.when.value() == "":
		under(styleDim.Render(truncateDisplay("minute hour day month weekday", valueW)))
	case err != nil:
		under(styleError.Render(truncateDisplay("✗ "+err.Error(), valueW)))
	default:
		under(styleToolOK.Render("✓ ") + styleMuted.Render(truncateDisplay(preview, valueW-2)))
	}
	text(cronFieldTimezone, "Timezone:", "host local · e.g. Europe/Madrid", &f.zone)
	if err := f.checkTimezone(); err != nil {
		row := &rows[len(rows)-1]
		*row += styleError.Render(truncateDisplay("  ✗ unknown timezone", max(0, width-lipgloss.Width(*row))))
	}
	if len(f.prompt.text) == 0 {
		text(cronFieldPrompt, "Prompt:", "What should the agent do? Alt+Enter for a new line", &f.prompt)
	} else {
		lines := f.prompt.renderLines(valueW, 3, f.field == cronFieldPrompt, cursorOn)
		add(cronFieldPrompt, "Prompt:", lines[0])
		for _, line := range lines[1:] {
			f.hits = append(f.hits, cronFormHit{row: len(rows), x1: width - 1, field: cronFieldPrompt})
			under(line)
		}
	}
	var harnesses []option
	for i, h := range allHarnesses {
		harnesses = append(harnesses, option{fmt.Sprintf("%d:%s", i+1, h), harnessStyle(h), h == f.harness, func(f *cronForm) { f.harness = h }})
	}
	choice(cronFieldHarness, "Harness:", harnesses...)
	model, effort := f.modelEffort()
	model, effort = displayModelEffort(f.harness, model, effort)
	if model == "" {
		model = "default model"
	}
	if effort != "" {
		model += " (" + effort + ")"
	}
	under(styleDim.Render(truncateDisplay(" "+model+" · "+cronPermission(f.base.Permission), valueW)))
	choice(cronFieldSession, "Session:",
		option{"reuse one", styleUserLabel, f.session == core.CronSessionReuse, func(f *cronForm) { f.session = core.CronSessionReuse }},
		option{"fresh each run", styleUserLabel, f.session == core.CronSessionFresh, func(f *cronForm) { f.session = core.CronSessionFresh }})
	choice(cronFieldOverlap, "If running:",
		option{"skip", styleUserLabel, f.overlap == core.CronOverlapSkip, func(f *cronForm) { f.overlap = core.CronOverlapSkip }},
		option{"queue", styleUserLabel, f.overlap == core.CronOverlapQueue, func(f *cronForm) { f.overlap = core.CronOverlapQueue }})
	text(cronFieldTopic, "Topic:", "(optional slug)", &f.topic)

	button := func(label string, field cronField) string {
		if f.field == field {
			return stylePillActive.Foreground(colorAccent).Render(label)
		}
		return stylePillIdle.Render(label)
	}
	save, cancel := button("Save", cronFieldSave), button("Cancel", cronFieldCancel)
	if f.field == cronFieldSave || f.field == cronFieldCancel {
		focusRow = len(rows)
	}
	saveEnd := 3 + lipgloss.Width(save)
	f.hits = append(f.hits,
		cronFormHit{row: len(rows), x0: 3, x1: saveEnd - 1, field: cronFieldSave},
		cronFormHit{row: len(rows), x0: saveEnd + 1, x1: saveEnd + lipgloss.Width(cancel), field: cronFieldCancel})
	note := styleDim.Render(fitHint(max(0, width-saveEnd-lipgloss.Width(cancel)-4), "Tab move · ←/→ choose · Enter save · Esc cancel", "Enter save · Esc", ""))
	if f.err != "" {
		note = styleError.Render(truncateDisplay("✗ "+hqOneLine(f.err), max(2, width-saveEnd-lipgloss.Width(cancel)-4)))
	}
	rows = append(rows, "   "+save+" "+cancel+"  "+note)

	// On a short screen, show the rows round the focused one.
	if room := m.inlinePanelMaxRows; room > 0 && len(rows) > room {
		start := max(0, min(focusRow-room/2, len(rows)-room))
		rows = rows[start : start+room]
		for i := range f.hits {
			f.hits[i].row -= start
		}
		f.hits = slices.DeleteFunc(f.hits, func(hit cronFormHit) bool { return hit.row < 0 || hit.row >= room })
	}
	for i := range rows {
		rows[i] = clipANSIWidth(rows[i], width)
	}
	return rows
}

func (m *Model) clickCronForm(x, y int) {
	f := &m.cronForm
	for _, hit := range f.hits {
		if y != f.topY+hit.row || x < hit.x0 || x > hit.x1 {
			continue
		}
		f.field = hit.field
		switch {
		case hit.pick != nil:
			hit.pick(f)
		case hit.field == cronFieldSave:
			m.saveCronForm()
		case hit.field == cronFieldCancel:
			m.mode = modeChat
		}
		return
	}
}
