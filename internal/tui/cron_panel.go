package tui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/cron"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

const (
	cronOthersKey      = "cron-others"
	cronDetailRunCount = 5
)

func cronKey(jobID string) string { return "cron:" + jobID }

// cronRow is a line of the Cron tab: a job, or the header of the other projects' jobs.
type cronRow struct {
	key     string
	job     core.CronJob
	foreign bool // the job belongs to another project
	others  int  // on the header: how many jobs are under it
	folders int  // …from how many projects
}

func (r cronRow) isJob() bool { return r.key != cronOthersKey }

func snapshotProject(snap manager.TaskSnapshot) string {
	if snap.ProjectRoot != "" {
		return snap.ProjectRoot
	}
	if snap.Task.Cwd == "" {
		return ""
	}
	return hq.ProjectRoot(snap.Task.Cwd)
}

// activeProject is the project of the open thread, the one Topics are listed for too.
func (m *Model) activeProject() string {
	snap, _ := m.mgr.SnapshotMeta(m.activeThreadRootID())
	return snapshotProject(snap)
}

func (m *Model) projectCronJobs(project string) []core.CronJob {
	if project == "" {
		return nil
	}
	return m.mgr.CronList(project)
}

func (m *Model) cronRows(here []core.CronJob) []cronRow {
	mine := make(map[string]bool, len(here))
	var rows []cronRow
	for _, job := range here {
		mine[job.ID] = true
		rows = append(rows, cronRow{key: cronKey(job.ID), job: job})
	}
	var others []cronRow
	folders := make(map[string]bool)
	for _, job := range m.mgr.CronList("") {
		if !mine[job.ID] {
			folders[job.ProjectRoot] = true
			others = append(others, cronRow{key: cronKey(job.ID), job: job, foreign: true})
		}
	}
	if len(others) == 0 {
		return rows
	}
	rows = append(rows, cronRow{key: cronOthersKey, others: len(others), folders: len(folders)})
	if m.cronOthersOpen {
		rows = append(rows, others...) // the backend lists them by project
	}
	return rows
}

func (m *Model) activeCronRows() []cronRow {
	return m.cronRows(m.projectCronJobs(m.activeProject()))
}

func (m *Model) selectCronRow(rows []cronRow, index int) {
	if len(rows) == 0 {
		m.cronCursor, m.cronSelectionKey = 0, ""
		return
	}
	m.cronCursor = min(max(0, index), len(rows)-1)
	m.cronSelectionKey = rows[m.cronCursor].key
}

// syncCronCursor keeps the selection on its job as rows come and go. When the job itself is
// gone, the row that took its place is selected.
func (m *Model) syncCronCursor(rows []cronRow) {
	if i := slices.IndexFunc(rows, func(r cronRow) bool { return r.key == m.cronSelectionKey }); i >= 0 {
		m.cronCursor = i
		return
	}
	m.selectCronRow(rows, m.cronCursor)
}

func cronRunning(job core.CronJob) bool { return job.LastRunStatus == core.CronRunRunning }

func cronSpent(job core.CronJob) bool { return job.OneShot && !job.Enabled && job.RunCount > 0 }

func cronGlyph(job core.CronJob, spin string) string {
	switch {
	case cronRunning(job):
		return renderSpinner(spin, job.ID)
	case !job.Enabled:
		return stateIcon(spinPaused, nil)
	case job.LastRunStatus == core.CronRunError:
		return stateIcon(spinError, nil)
	}
	return stateIcon(spinUnread, nil) // green: it will run
}

// cronNextLabel says when a job runs next in a few columns: a countdown within the hour, then
// a time of day, then a date.
func cronNextLabel(job core.CronJob, now time.Time, wide bool) string {
	switch {
	case cronRunning(job):
		return "running"
	case cronSpent(job):
		return "done"
	case !job.Enabled:
		return "paused"
	case job.NextRunAt.IsZero():
		return "—"
	}
	d, at := job.NextRunAt.Sub(now), job.NextRunAt.Local()
	switch {
	case d <= 0:
		return "due"
	case d <= 59*time.Minute:
		return fmt.Sprintf("in %dm", int((d+time.Minute-1)/time.Minute))
	case d < 24*time.Hour:
		return at.Format("15:04")
	case d < 6*24*time.Hour && wide:
		return at.Format("Mon 15:04")
	case d < 6*24*time.Hour:
		return at.Format("Mon")
	}
	return at.Format("Jan 2")
}

func cronAgo(at, now time.Time) string {
	switch age := hqCompactAge(at, now); age {
	case "":
		return ""
	case "now":
		return "just now"
	default:
		return age + " ago"
	}
}

func cronStatusStyle(status core.CronRunStatus) (glyph, word string, style lipgloss.Style) {
	switch status {
	case core.CronRunRunning:
		return "▸", "running", styleRunBadge
	case core.CronRunOK:
		return "✓", "ok", styleToolOK
	case core.CronRunError:
		return "✗", "failed", styleError
	case core.CronRunSkipped:
		return "↷", "skipped", styleDim
	}
	return "○", string(status), styleDim
}

// cronLastRun is a job's last run in a few words, "ok 3h ago".
func cronLastRun(job core.CronJob, now time.Time) (string, lipgloss.Style) {
	if job.LastRunStatus == "" {
		return "never run", styleDim
	}
	_, word, style := cronStatusStyle(job.LastRunStatus)
	age := cronAgo(job.LastRunAt, now)
	if cronRunning(job) {
		age = hqCompactAge(job.LastRunAt, now)
		if age == "now" {
			age = ""
		}
	}
	return strings.TrimSpace(word + " " + age), style
}

// renderCronRow draws a row: always two lines for a job and one for the header, whatever is
// selected or under the pointer, so the list never moves.
func (m *Model) renderCronRow(row cronRow, width int, spin string, now time.Time) []string {
	bar, st := " ", styleText
	if m.hqSideFocused && row.key == m.cronSelectionKey {
		bar, st = styleSelectBar.Render("▌"), styleSelectName
	} else if m.hqHoverKey == row.key {
		bar, st = stylePromptCaret.Render("▎"), styleBold
	}
	if !row.isJob() {
		glyph := "▸"
		if m.cronOthersOpen {
			glyph = "▾"
		}
		return []string{bar + " " + st.Render(truncateDisplay(fmt.Sprintf("%s Other projects (%d)", glyph, row.others), width-2))}
	}

	job := row.job
	lead := bar + " " + cronGlyph(job, spin) + " "
	nextStyle := styleMuted
	if cronRunning(job) {
		nextStyle = styleRunBadge
	} else if !job.Enabled {
		nextStyle = styleDim
	}
	tag := string(job.Harness)
	if width < 38 {
		tag = shortHarnessTag(job.Harness)
	}
	right := nextStyle.Render(cronNextLabel(job, now, width >= 38)) + " " + harnessStyle(job.Harness).Render(tag)
	name := truncateDisplay(hqOneLine(job.Name), max(2, width-lipgloss.Width(lead)-lipgloss.Width(right)-1))
	first := padStyledWidth(lead+st.Render(name), width-lipgloss.Width(right)) + right

	indent := bar + strings.Repeat(" ", lipgloss.Width(lead)-1)
	room := width - lipgloss.Width(indent)
	var second string
	if m.cronDeleteID == job.ID {
		second = styleErrBadge.Render(truncateDisplay("Delete? d again · Esc keeps", room))
	} else {
		last, lastStyle := cronLastRun(job, now)
		schedule := cron.Describe(job.Schedule)
		if row.foreign {
			schedule = filepath.Base(job.ProjectRoot) + " · " + schedule
		}
		schedule = truncateDisplay(hqOneLine(schedule), max(2, room-lipgloss.Width(last)-3))
		second = styleDim.Render(schedule+" · ") + lastStyle.Render(last)
	}
	return []string{clipANSIWidth(first, width), clipANSIWidth(indent+second, width)}
}

func (m *Model) renderCronBody(rows []cronRow, width, budget, top int, spin string) ([]string, []hqHitRow) {
	if budget < 1 {
		return nil, nil
	}
	var lines []string
	if len(rows) == 0 || !rows[0].isJob() {
		lines = append(lines, " "+styleDim.Render(truncateDisplay("No scheduled jobs here · a adds one", width-1)))
		budget--
	}
	m.syncCronCursor(rows)
	height := func(i int) int {
		if rows[i].isJob() {
			return 2
		}
		return 1
	}
	// Scroll by whole rows, just enough for the selected one to be fully in view.
	start := min(m.cronScroll, max(0, len(rows)-1))
	if len(rows) > 0 {
		start = min(start, m.cronCursor)
		used := 0
		for i := m.cronCursor; i >= start; i-- {
			if used += height(i); used > budget && i < m.cronCursor {
				start = i + 1
				break
			}
		}
		// Leave no gap at the bottom that rows above could fill.
		used = 0
		for i := start; i < len(rows); i++ {
			used += height(i)
		}
		for start > 0 && used+height(start-1) <= budget {
			start--
			used += height(start)
		}
	}
	m.cronScroll = start

	var hits []hqHitRow
	now := m.currentNow()
	for _, row := range rows[start:] {
		drawn := m.renderCronRow(row, width, spin, now)
		if len(drawn) > budget {
			drawn = drawn[:budget]
		}
		if len(drawn) == 0 {
			break
		}
		budget -= len(drawn)
		y := top + len(lines)
		lines = append(lines, drawn...)
		hits = append(hits, hqHitRow{yStart: y, yEnd: y + len(drawn) - 1, key: row.key})
	}
	return lines, hits
}

func (m *Model) cronHint(rows []cronRow, width int) string {
	if m.cronDeleteID != "" {
		return fitHint(width, "Delete job?  d/y yes · Esc no", "Delete?  d / Esc")
	}
	if m.cronCursor >= len(rows) {
		return "a add job · Tab · ← chat"
	}
	row := rows[m.cronCursor]
	if !row.isJob() {
		return "↵ toggle · a add job · Tab"
	}
	toggle := "␣ pause"
	if !row.job.Enabled {
		toggle = "␣ enable"
	}
	return fitHint(width,
		"r run · "+toggle+" · a add · e edit · d del",
		"r run · "+toggle+" · a add · d del",
		"r run · "+toggle+" · a/e/d")
}

// fitHint returns the first hint that fits width, or the last.
func fitHint(width int, hints ...string) string {
	for _, hint := range hints {
		if lipgloss.Width(hint) <= width {
			return hint
		}
	}
	return hints[len(hints)-1]
}

func (m *Model) cronRowDetail(row cronRow, spin string) hqDetail {
	if !row.isJob() {
		d := hqDetail{title: "◷ OTHER PROJECTS", hint: "Click or press ↵ to toggle"}
		d.add(pluralize(row.others, "job", "jobs")+" in "+pluralize(row.folders, "other project", "other projects")+".", styleMuted)
		return d
	}
	return cronJobDetail(row.job, m.mgr.CronRuns(row.job.ID, cronDetailRunCount), m.currentNow(), spin)
}

func cronZone(job core.CronJob) string {
	if job.Timezone == "" {
		return "local time"
	}
	return job.Timezone
}

// cronWhen is a schedule in words, with its timezone if it has one.
func cronWhen(schedule, tz string) string {
	when := cron.Describe(schedule)
	if tz != "" {
		when += " · " + tz
	}
	return when
}

func cronPermission(mode core.PermissionMode) string {
	if mode == "" {
		return "default permissions"
	}
	return string(mode)
}

func cronJobDetail(job core.CronJob, runs []core.CronRun, now time.Time, spin string) hqDetail {
	d := hqDetail{title: "◷ CRON · enabled", hint: "↵ open · r run · ␣ pause · e edit · d del", tall: true}
	switch {
	case cronRunning(job):
		d.title, d.badge = "◷ CRON · running", renderSpinner(spin, job.ID)
	case cronSpent(job):
		d.title = "◷ CRON · done"
	case !job.Enabled:
		d.title = "◷ CRON · paused"
	}
	if !job.Enabled {
		d.hint = "↵ open · r run · ␣ enable · e edit · d del"
	}
	d.add(job.Name, styleBold)
	schedule := cron.Describe(job.Schedule)
	if schedule != job.Schedule {
		schedule += " · " + job.Schedule
	}
	if job.OneShot && !strings.HasPrefix(schedule, "Once") {
		schedule += " · once"
	}
	d.add(schedule+" · "+cronZone(job), styleText)
	switch {
	case !job.NextRunAt.IsZero():
		next := "Next: " + job.NextRunAt.Local().Format("Mon Jan 2 15:04")
		if left := job.NextRunAt.Sub(now); left > 0 && left <= 59*time.Minute {
			next += fmt.Sprintf(" (in %dm)", int((left+time.Minute-1)/time.Minute))
		}
		d.add(next, styleText)
	default:
		d.add("Next: not scheduled", styleMuted)
	}

	model, effort := displayModelEffort(job.Harness, job.Model, job.Effort)
	if model == "" {
		model = "default model"
	}
	runsOn := []string{string(job.Harness), model}
	if effort != "" {
		runsOn = append(runsOn, effort)
	}
	d.add(strings.Join(append(runsOn, cronPermission(job.Permission)), " · "), styleMuted)
	session := "fresh session each run"
	if job.SessionMode == core.CronSessionReuse {
		session = "reuses one session"
	}
	d.add(fmt.Sprintf("%s · overlap: %s", session, job.OverlapPolicy), styleMuted)
	if job.TopicSlug != "" {
		d.add("Topic: "+job.TopicSlug, styleMuted)
	}
	d.add(shortenPath(job.Cwd), styleDim)

	d.add("PROMPT", styleSectionHead)
	d.fields = append(d.fields, hqDetailField{text: job.Prompt, style: styleText, body: true})

	if len(runs) == 0 {
		d.add("No runs yet", styleDim)
		return d
	}
	d.add("RECENT RUNS", styleSectionHead)
	for _, run := range runs {
		glyph, word, style := cronStatusStyle(run.Status)
		text := word + " " + cronAgo(run.StartedAt, now)
		if run.Trigger == core.CronTriggerManual {
			text += " · by hand"
		}
		note := run.Summary
		if run.Error != "" {
			note = run.Error
		}
		if note = hqOneLine(note); note != "" {
			text += " · " + note
		}
		textStyle := styleMuted
		if run.Status == core.CronRunError {
			textStyle = styleError
		}
		d.fields = append(d.fields, hqDetailField{text: text, style: textStyle, lead: style.Render(glyph) + " ", maxLines: 2})
	}
	return d
}

// --- Actions ---

// cronActionMsg is the outcome of a run started by hand. Starting one launches the harness, so
// it happens off the UI loop.
type cronActionMsg struct {
	hostSeq int
	name    string
	run     core.CronRun
	err     error
}

func cronName(job core.CronJob) string { return truncateDisplay(hqOneLine(job.Name), 36) }

func (m *Model) runCronJob(job core.CronJob) tea.Cmd {
	m.setToast("Starting " + cronName(job) + "…")
	mgr, seq := m.mgr, m.hostSwitchSeq
	return func() tea.Msg {
		run, err := mgr.CronRunNow(job.ID)
		return cronActionMsg{hostSeq: seq, name: cronName(job), run: run, err: err}
	}
}

func (m *Model) cronRunStarted(msg cronActionMsg) {
	switch {
	case msg.hostSeq != m.hostSwitchSeq:
	case msg.err != nil:
		m.setErrorToast("Could not run " + msg.name + ": " + msg.err.Error())
	case msg.run.Status == core.CronRunSkipped:
		m.setToast(msg.name + " skipped · the previous run is still going")
	default:
		m.setToast("◷ " + msg.name + " is running · /cron, then ↵ opens it")
	}
}

func (m *Model) setCronEnabled(job core.CronJob, on bool) {
	updated, err := m.mgr.CronSetEnabled(job.ID, on)
	switch {
	case err != nil:
		m.setErrorToast(err.Error())
	case on:
		m.setToast("Enabled " + cronName(job) + " · next " + cronNextLabel(updated, m.currentNow(), true))
	default:
		m.setToast("Paused " + cronName(job))
	}
}

func (m *Model) deleteCronJob(job core.CronJob) {
	m.cronDeleteID = ""
	if err := m.mgr.CronDelete(job.ID); err != nil {
		m.setErrorToast(err.Error())
		return
	}
	m.setToast("Deleted scheduled job " + cronName(job))
}

// openCronSession goes to the session of a job's latest run, or the one it reuses.
func (m *Model) openCronSession(job core.CronJob) tea.Cmd {
	for _, id := range []string{job.LastTaskID, job.ReuseTaskID} {
		if id == "" {
			continue
		}
		if snap, ok := m.mgr.SnapshotMeta(id); ok && !snap.Task.Archived {
			return m.jumpToThreadTask(id)
		}
	}
	if job.RunCount == 0 {
		m.setToast(cronName(job) + " hasn't run yet · r runs it now")
	} else {
		m.setToast("The session of the last run is gone")
	}
	return nil
}

func (m *Model) openCronRow(row cronRow) tea.Cmd {
	if !row.isJob() {
		m.cronOthersOpen = !m.cronOthersOpen
		return nil
	}
	return m.openCronSession(row.job)
}

// cronConfirmKey answers "delete this job?". It reports false for a key that should also do
// what it usually does.
func (m *Model) cronConfirmKey(key string) (handled bool) {
	id := m.cronDeleteID
	m.cronDeleteID = ""
	switch key {
	case "d", "y", "Y":
		if job, ok := m.mgr.CronGet(id); ok {
			m.deleteCronJob(job)
		}
	case "up", "down", "k", "j", "ctrl+c":
		return false
	}
	return true
}

func (m *Model) updateCronFocus(key string) tea.Cmd {
	rows := m.activeCronRows()
	m.syncCronCursor(rows)
	if key == "a" || key == "+" {
		m.openCronForm(nil)
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	row := rows[m.cronCursor]
	switch key {
	case "up", "k":
		m.selectCronRow(rows, m.cronCursor-1)
	case "down", "j":
		m.selectCronRow(rows, m.cronCursor+1)
	case "home", "g":
		m.selectCronRow(rows, 0)
	case "end", "G":
		m.selectCronRow(rows, len(rows)-1)
	case "enter", "o":
		return m.openCronRow(row)
	case " ":
		if !row.isJob() {
			return m.openCronRow(row)
		}
		m.setCronEnabled(row.job, !row.job.Enabled)
	case "r":
		if row.isJob() {
			return m.runCronJob(row.job)
		}
	case "e":
		if row.isJob() {
			m.openCronForm(&row.job)
		}
	case "d", "x", "delete":
		if row.isJob() {
			m.cronDeleteID = row.job.ID
		}
	}
	return nil
}

// clickCronRow selects the row at y. A click on the selected one, or the header, opens it.
func (m *Model) clickCronRow(y int) tea.Cmd {
	for _, hit := range m.hqSideRows {
		if y < hit.yStart || y > hit.yEnd {
			continue
		}
		rows := m.activeCronRows()
		for i, row := range rows {
			if row.key != hit.key {
				continue
			}
			open := !row.isJob() || (m.hqSideFocused && m.cronSelectionKey == row.key)
			m.focusHQSide()
			m.selectCronRow(rows, i)
			if open {
				return m.openCronRow(row)
			}
			return nil
		}
	}
	m.focusHQSide()
	return nil
}

// --- /cron ---

// findCronJob finds a job by ID, or by name: in this project first, then anywhere.
func (m *Model) findCronJob(ref string) (core.CronJob, error) {
	if job, ok := m.mgr.CronGet(ref); ok {
		return job, nil
	}
	named := func(jobs []core.CronJob) []core.CronJob {
		return slices.DeleteFunc(slices.Clone(jobs), func(job core.CronJob) bool { return !strings.EqualFold(job.Name, ref) })
	}
	found := named(m.projectCronJobs(m.activeProject()))
	if len(found) == 0 {
		found = named(m.mgr.CronList(""))
	}
	switch len(found) {
	case 0:
		return core.CronJob{}, fmt.Errorf("no scheduled job %q", ref)
	case 1:
		return found[0], nil
	}
	ids := make([]string, len(found))
	for i, job := range found {
		ids[i] = job.ID
	}
	return core.CronJob{}, fmt.Errorf("%q is the name of several jobs; use an ID: %s", ref, strings.Join(ids, ", "))
}

// cronCommand runs /cron using the currently active task snapshot.
func (m *Model) cronCommand(args string) tea.Cmd {
	snap, _ := m.mgr.Snapshot(m.activeTaskID)
	_, c := m.execCronCommand(snap, "cron", args)
	return c
}

// execCronCommand runs /cron: subcommands act locally (with `/cron add [sentence]` opening the
// manual form directly), while `/cron <sentence>` asks the active agent to inspect the project
// first and propose a concrete standalone cron job for user confirmation.
func (m *Model) execCronCommand(snap manager.TaskSnapshot, cmd, args string) (tea.Model, tea.Cmd) {
	args = strings.TrimSpace(args)
	action, ref := args, ""
	if i := strings.IndexFunc(args, unicode.IsSpace); i >= 0 {
		action, ref = args[:i], strings.TrimSpace(args[i:])
	}
	action = strings.ToLower(action)
	switch action {
	case "":
		m.selectHQTab(hqTabCron)
		return m, nil
	case "add":
		if ref == "" {
			m.openCronForm(nil)
		} else {
			m.openCronDraft(ref)
		}
		return m, nil
	case "run", "pause", "enable", "rm":
	default:
		return m.sendCronAssist(snap, cmd, args)
	}
	if ref == "" {
		m.setToast("Usage · /cron " + action + " <name or id>")
		return m, nil
	}
	job, err := m.findCronJob(ref)
	if err != nil {
		if strings.HasPrefix(err.Error(), "no scheduled job ") && cron.ParseNatural(args).Matched {
			return m.sendCronAssist(snap, cmd, args)
		}
		m.setErrorToast(err.Error())
		return m, nil
	}
	switch action {
	case "run":
		return m, m.runCronJob(job)
	case "rm":
		m.deleteCronJob(job)
	default:
		m.setCronEnabled(job, action == "enable")
	}
	return m, nil
}

func (m *Model) sendCronAssist(snap manager.TaskSnapshot, cmd, args string) (tea.Model, tea.Cmd) {
	raw := "/" + cmd + " " + args
	model, c := m.sendPromptText(snap, raw, nil)
	if len(m.inputRunes) == 0 {
		m.setToast(fmt.Sprintf("◷ Asking %s to inspect & propose your cron job…", snap.Task.ActiveHarness))
	}
	return model, c
}
