package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
)

// cronSizes are the windows the Cron tab is designed for.
var cronSizes = [][2]int{{76, 24}, {100, 32}, {140, 36}, {180, 42}}

// newCronFixture opens the quick chat, whose box has nothing but what a test puts in it.
func newCronFixture(t *testing.T) (*hqFixture, *updateWaiter) {
	t.Helper()
	f := newHQTestFixture(t)
	f.m.setActiveTask(f.regularID)
	f.m.Update(tea.WindowSizeMsg{Width: 140, Height: 36})
	return f, watchUpdates(f.m)
}

func ptr[T any](v T) *T { return &v }

func addCronJob(t *testing.T, f *hqFixture, w *updateWaiter, name, prompt string, more ...func(*core.CronJobInput)) core.CronJob {
	t.Helper()
	in := core.CronJobInput{Name: &name, Prompt: &prompt, Schedule: ptr("0 9 * * 1-5"), Harness: ptr(core.HarnessClaude), Cwd: &f.cwd}
	for _, set := range more {
		set(&in)
	}
	job, err := f.m.mgr.CronCreate(in)
	if err != nil {
		t.Fatalf("CronCreate %s: %v", name, err)
	}
	awaitCronList(t, f, w, "listed", func(jobs []core.CronJob) bool {
		return slices.ContainsFunc(jobs, func(j core.CronJob) bool { return j.ID == job.ID })
	})
	return job
}

// awaitCronList handles updates until the list the window reads is as wanted.
func awaitCronList(t *testing.T, f *hqFixture, w *updateWaiter, what string, ok func([]core.CronJob) bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !ok(f.m.mgr.CronList("")) {
		select {
		case u := <-w.ch:
			f.m.Update(u)
		case <-deadline:
			t.Fatalf("timed out waiting for the job to be %s", what)
		}
	}
}

// wantNoBox: neither the floating box nor its badge is drawn.
func wantNoBox(t *testing.T, m *Model) {
	t.Helper()
	if view := plainView(m); m.hqSideEndX >= m.hqSideX || m.hqBadgeY >= 0 {
		t.Fatalf("the box should be hidden:\n%s", view)
	}
}

// awaitCron handles updates until the job is as wanted.
func awaitCron(t *testing.T, f *hqFixture, w *updateWaiter, id, what string, ok func(core.CronJob) bool) core.CronJob {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if job, found := f.m.mgr.CronGet(id); found && ok(job) {
			return job
		}
		select {
		case u := <-w.ch:
			f.m.Update(u)
		case <-deadline:
			t.Fatalf("timed out waiting for the job to be %s", what)
		}
	}
}

func runCmd(m *Model, cmd tea.Cmd) {
	if cmd != nil {
		m.Update(cmd())
	}
}

func pressSpecial(m *Model, key tea.KeyType) tea.Cmd {
	_, cmd := m.Update(tea.KeyMsg{Type: key})
	return cmd
}

func plainView(m *Model) string { return stripANSI(m.View()) }

func wantText(t *testing.T, view string, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(view, s) {
			t.Fatalf("missing %q in:\n%s", s, view)
		}
	}
}

func wantNoText(t *testing.T, view string, not ...string) {
	t.Helper()
	for _, s := range not {
		if strings.Contains(view, s) {
			t.Fatalf("unexpected %q in:\n%s", s, view)
		}
	}
}

func TestCronBoxHidesWhenThereIsNothingToShow(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	for _, sz := range cronSizes {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		wantNoBox(t, m)
	}
	// Asked for, it opens although it is empty, and closes again.
	m.cronCommand("")
	wantText(t, plainView(m), "Cron", "No scheduled jobs here · a adds one")
	pressKey(m, "q")
	wantNoBox(t, m)

	// Another project's job is no reason to show the box here.
	other := t.TempDir()
	addCronJob(t, f, w, "elsewhere", "Look", func(in *core.CronJobInput) { in.Cwd = &other })
	wantNoBox(t, m)
}

func TestCronBoxAppearsWhenAJobIsAddedAndGoesWithIt(t *testing.T) {
	f, w := newCronFixture(t)
	wantNoBox(t, f.m)
	job := addCronJob(t, f, w, "nightly", "Check the build")
	wantText(t, plainView(f.m), "◷ Cron (1)", "⣿⣿ nightly")

	// A change made by someone else shows after its update.
	if _, err := f.mgr.CronSetEnabled(job.ID, false); err != nil {
		t.Fatal(err)
	}
	awaitCronList(t, f, w, "paused", func(jobs []core.CronJob) bool { return len(jobs) == 1 && !jobs[0].Enabled })
	wantText(t, plainView(f.m), "⡇⢸ nightly", "paused")

	if err := f.mgr.CronDelete(job.ID); err != nil {
		t.Fatal(err)
	}
	awaitCronList(t, f, w, "gone", func(jobs []core.CronJob) bool { return len(jobs) == 0 })
	wantNoBox(t, f.m)
}

func TestCronTabRowsAtEverySize(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	addCronJob(t, f, w, "morning-digest", "Summarise what changed")
	paused := addCronJob(t, f, w, "weekly", "Weekly report", func(in *core.CronJobInput) { in.Harness = ptr(core.HarnessCodex) })
	runs := addCronJob(t, f, w, "poller", "RUN_ME", func(in *core.CronJobInput) { in.Schedule = ptr("every 30m") })
	gone := filepath.Join(f.cwd, "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	fails := addCronJob(t, f, w, "migrate", "Migrate", func(in *core.CronJobInput) {
		in.Harness, in.Cwd, in.ProjectRoot = ptr(core.HarnessAgy), &gone, &f.cwd
	})
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	ok := addCronJob(t, f, w, "tidy", "Tidy up")
	if _, err := m.mgr.CronSetEnabled(paused.ID, false); err != nil {
		t.Fatal(err)
	}
	for _, job := range []core.CronJob{runs, ok} {
		if _, err := m.mgr.CronRunNow(job.ID); err != nil {
			t.Fatal(err)
		}
	}
	runCmd(m, m.cronCommand("run migrate"))
	wantText(t, m.toast, "Could not run migrate", "doesn't exist")
	awaitCron(t, f, w, runs.ID, "running", cronRunning)
	awaitCron(t, f, w, fails.ID, "failed", func(j core.CronJob) bool { return j.LastRunStatus == core.CronRunError })
	awaitCron(t, f, w, ok.ID, "done", func(j core.CronJob) bool { return j.LastRunStatus == core.CronRunOK })

	m.cronCommand("")
	for _, sz := range cronSizes {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m.blurHQSide()
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("cron-%dx%d", sz[0], sz[1]), view, sz[0], sz[1])
		wantText(t, stripANSI(view), "Cron (5)")
		if sz[0] >= 140 { // on a narrower screen the box is a badge until it has the focus
			wantText(t, stripANSI(view), "⣿⣿ morning-digest", "⡇⢸ weekly", "paused", "running", "⡱⢎ migrate", "never run",
				"⣿⣿ tidy", "ok just now", "failed just now", "Every 30m")
		}
		m.focusHQSide()
		pressKey(m, "g")
		view = m.View()
		assertLayoutFits(t, fmt.Sprintf("cron-focus-%dx%d", sz[0], sz[1]), view, sz[0], sz[1])
		wantText(t, stripANSI(view), "Notes", "Cron", "▌ ")
		if len(m.hqSideRows) < 3 {
			t.Fatalf("%v: only %d jobs in view", sz, len(m.hqSideRows))
		}
	}
}

func TestCronNextLabel(t *testing.T) {
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.Local)
	job := func(in time.Duration) core.CronJob { return core.CronJob{Enabled: true, NextRunAt: now.Add(in)} }
	for _, tc := range []struct {
		job  core.CronJob
		wide bool
		want string
	}{
		{job(24 * time.Minute), true, "in 24m"},
		{job(10 * time.Second), true, "in 1m"},
		{job(-time.Second), true, "due"},
		{job(time.Hour), true, "09:00"},
		{job(49 * time.Hour), true, "Sun 09:00"},
		{job(49 * time.Hour), false, "Sun"},
		{job(30 * 24 * time.Hour), true, "Jan 24"},
		{core.CronJob{Enabled: true}, true, "—"},
		{core.CronJob{}, true, "paused"},
		{core.CronJob{OneShot: true, RunCount: 1}, true, "done"},
		{core.CronJob{LastRunStatus: core.CronRunRunning}, true, "running"},
	} {
		if got := cronNextLabel(tc.job, now, tc.wide); got != tc.want {
			t.Errorf("%+v (wide %v): %q, want %q", tc.job, tc.wide, got, tc.want)
		}
	}
}

func TestCronTabSwitchingByKeyAndMouse(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	addCronJob(t, f, w, "one", "First")
	addCronJob(t, f, w, "two", "Second")
	m.cronCommand("")
	_ = m.View()
	pressKey(m, "down")
	second := m.cronSelectionKey

	for _, step := range []struct {
		key  tea.KeyType
		want hqSideTab
	}{
		{tea.KeyTab, hqTabTopics}, {tea.KeyTab, hqTabNotes}, {tea.KeyTab, hqTabCron},
		{tea.KeyShiftTab, hqTabNotes}, {tea.KeyShiftTab, hqTabTopics}, {tea.KeyShiftTab, hqTabCron},
	} {
		pressSpecial(m, step.key)
		_ = m.View()
		if m.hqSideTab != step.want || !m.hqSideFocused {
			t.Fatalf("tab %v focused %v, want tab %v", m.hqSideTab, m.hqSideFocused, step.want)
		}
	}
	if m.cronSelectionKey != second {
		t.Fatal("switching tabs lost the Cron selection")
	}

	for _, sz := range cronSizes {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		for _, tab := range []hqSideTab{hqTabTopics, hqTabNotes, hqTabCron} {
			line := strings.Split(plainView(m), "\n")[m.hqTabY]
			for i, label := range []string{"Agents", "Notes", "Cron"} {
				from, to := m.hqTabStart[i], m.hqTabEnd[i]
				if cell := string([]rune(line)[from : to+1]); !strings.Contains(cell, label) {
					t.Fatalf("%v: label %d covers %q, want %s in %q", sz, i, cell, label, line)
				}
			}
			click(m, m.hqTabStart[tab]+1, m.hqTabY)
			if m.hqSideTab != tab {
				t.Fatalf("%v: clicking label %d opened tab %d", sz, tab, m.hqSideTab)
			}
		}
	}
}

func TestCronOtherProjectsCollapse(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	other := t.TempDir()
	addCronJob(t, f, w, "foreign", "Look", func(in *core.CronJobInput) { in.Cwd = &other })
	addCronJob(t, f, w, "local", "Look")
	m.cronCommand("")
	view := plainView(m)
	wantText(t, view, "local", "▸ Other projects (1)")
	wantNoText(t, view, "foreign")

	pressKey(m, "G")
	pressSpecial(m, tea.KeyEnter)
	view = plainView(m)
	wantText(t, view, "▾ Other projects (1)", "foreign")
	if strings.Index(view, "local") > strings.Index(view, "foreign") {
		t.Fatal("this project's jobs come first")
	}
	hit := m.hqSideRows[slices.IndexFunc(m.hqSideRows, func(r hqHitRow) bool { return r.key == cronOthersKey })]
	click(m, m.hqSideX+3, hit.yStart)
	wantNoText(t, plainView(m), "foreign")
}

const cronLongPrompt = "Read the overnight build logs and list every flaky test together with the commit that introduced it, then finish with the word pomegranate."

func TestCronDetailCardOnHoverAndFocus(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	job := addCronJob(t, f, w, "morning-digest", cronLongPrompt, func(in *core.CronJobInput) {
		in.TopicSlug, in.Timezone = ptr("ci-health"), ptr("Asia/Taipei")
		in.Effort, in.Permission = ptr("high"), ptr(core.PermAsk)
		in.SessionMode, in.OverlapPolicy = ptr(core.CronSessionReuse), ptr(core.CronOverlapQueue)
	})
	addCronJob(t, f, w, "second", "Look")
	for range 7 {
		run, err := m.mgr.CronRunNow(job.ID)
		if err != nil {
			t.Fatal(err)
		}
		awaitCron(t, f, w, job.ID, "done", func(j core.CronJob) bool { return j.LastRunID == run.ID && j.LastRunStatus == core.CronRunOK })
	}
	m.cronCommand("")
	m.blurHQSide()

	for _, sz := range [][2]int{{140, 36}, {180, 42}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		_ = m.View()
		boxX := m.hqSideX
		rows := slices.Clone(m.hqSideRows)
		m.Update(tea.MouseMsg{Action: tea.MouseActionMotion, X: m.hqSideX + 5, Y: rows[0].yStart})
		view := m.View()
		assertLayoutFits(t, "cron-hover", view, sz[0], sz[1])
		if m.hqHoverKey != cronKey(job.ID) || m.hqSideFocused {
			t.Fatalf("hover is on %q, focused %v", m.hqHoverKey, m.hqSideFocused)
		}
		if !slices.Equal(m.hqSideRows, rows) || m.hqSideX != boxX {
			t.Fatal("hovering moved the rows")
		}
		detail := hqTestDetailText(view, m.hqDetailRect)
		wantText(t, stripANSI(view), "◷ CRON · enabled")
		wantText(t, detail, "morning-digest", "0 9 * * 1-5", "Asia/Taipei", "Next: ", "claude", "high", "ask",
			"reuses one session", "overlap: queue", "Topic: ci-health", cronLongPrompt, "RECENT RUNS", "ok just now · by hand · Completed worker pass.")
		if n := strings.Count(detail, "Completed worker pass."); n != cronDetailRunCount {
			t.Fatalf("%d runs in the card, want %d:\n%s", n, cronDetailRunCount, detail)
		}
		if width := m.hqDetailRect.x1 - m.hqDetailRect.x0 + 1; width > 60 || m.hqDetailRect.x1 >= m.hqSideX {
			t.Fatalf("card %+v (%d wide) should sit left of the box at %d", m.hqDetailRect, width, m.hqSideX)
		}
		m.Update(tea.MouseMsg{Action: tea.MouseActionMotion, X: 2, Y: 2})
		wantNoText(t, plainView(m), "RECENT RUNS")

		m.focusHQSide()
		view = m.View()
		wantText(t, hqTestDetailText(view, m.hqDetailRect), "pomegranate", "RECENT RUNS")
		if !slices.Equal(m.hqSideRows, rows) {
			t.Fatal("focusing moved the rows")
		}
		m.blurHQSide()
	}
}

func TestCronRunNowAndJumpToItsSession(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	job := addCronJob(t, f, w, "digest", "Summarise")
	m.cronCommand("")
	_ = m.View()

	pressSpecial(m, tea.KeyEnter)
	if m.activeTaskID != f.regularID || !strings.Contains(m.toast, "hasn't run yet") {
		t.Fatalf("Enter on a job that never ran: toast %q", m.toast)
	}
	cmd := pressKey(m, "r")
	if cmd == nil || !strings.Contains(m.toast, "Starting digest") {
		t.Fatalf("r should start the job off the UI loop, toast %q", m.toast)
	}
	runCmd(m, cmd)
	if !strings.Contains(m.toast, "digest is running") {
		t.Fatalf("toast %q", m.toast)
	}
	done := awaitCron(t, f, w, job.ID, "done", func(j core.CronJob) bool { return j.LastRunStatus == core.CronRunOK })
	wantText(t, plainView(m), "ok just now")
	pressSpecial(m, tea.KeyEnter)
	if m.activeTaskID != done.LastTaskID || m.hqSideFocused {
		t.Fatalf("Enter opened %q, want the run's session %q", m.activeTaskID, done.LastTaskID)
	}
}

func TestCronRunNowWhileRunningIsSkipped(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	job := addCronJob(t, f, w, "poller", "RUN_ME")
	runCmd(m, m.cronCommand("run poller"))
	awaitCron(t, f, w, job.ID, "running", cronRunning)
	runCmd(m, m.cronCommand("run poller"))
	if !strings.Contains(m.toast, "skipped") {
		t.Fatalf("toast %q", m.toast)
	}
	// A result that arrives after moving to another computer says nothing here.
	m.toast = ""
	m.Update(cronActionMsg{hostSeq: m.hostSwitchSeq + 1, name: "poller"})
	if m.toast != "" {
		t.Fatalf("toast %q", m.toast)
	}
}

func TestCronPauseAndEnable(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	job := addCronJob(t, f, w, "digest", "Summarise")
	m.cronCommand("")
	_ = m.View()
	pressKey(m, " ")
	if got, _ := m.mgr.CronGet(job.ID); got.Enabled || !strings.Contains(m.toast, "Paused digest") {
		t.Fatalf("enabled %v, toast %q", got.Enabled, m.toast)
	}
	wantText(t, plainView(m), "⡇⢸ digest", "paused", "␣ enable", "◷ CRON · paused")
	pressKey(m, " ")
	if got, _ := m.mgr.CronGet(job.ID); !got.Enabled || !strings.Contains(m.toast, "Enabled digest · next ") {
		t.Fatalf("enabled %v, toast %q", got.Enabled, m.toast)
	}
	wantText(t, plainView(m), "⣿⣿ digest", "␣ pause")
}

func TestCronDeleteAsksFirst(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	addCronJob(t, f, w, "digest", "Summarise")
	keep := addCronJob(t, f, w, "keeper", "Look")
	m.cronCommand("")
	_ = m.View()
	exists := func(name string) bool {
		return slices.ContainsFunc(m.mgr.CronList(""), func(j core.CronJob) bool { return j.Name == name })
	}
	selected := func() string { return m.activeCronRows()[m.cronCursor].job.Name }

	victim := selected()
	pressKey(m, "d")
	wantText(t, plainView(m), "Delete? d again · Esc keeps")
	pressKey(m, "esc")
	if !exists(victim) || !m.hqSideFocused || m.mode != modeChat || m.cronDeleteID != "" {
		t.Fatal("Esc should only cancel the delete")
	}
	// Any other key, moving away or another tab cancels too.
	for _, k := range []string{"r", "down", "tab"} {
		pressKey(m, "d")
		if cmd := pressKey(m, k); cmd != nil || m.cronDeleteID != "" || len(m.mgr.CronList("")) != 2 {
			t.Fatalf("%s should cancel the delete and start nothing", k)
		}
	}
	m.cronCommand("")
	pressKey(m, "g")
	for _, answer := range []string{"d", "y"} {
		victim = selected()
		pressKey(m, "d")
		pressKey(m, answer)
		if exists(victim) || !strings.Contains(m.toast, "Deleted scheduled job "+victim) {
			t.Fatalf("d %s: toast %q", answer, m.toast)
		}
		_ = m.View()
	}
	if _, ok := m.mgr.CronGet(keep.ID); ok {
		t.Fatal("both jobs should be gone")
	}
}

func TestCronMouseSelectsThenOpens(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	addCronJob(t, f, w, "one", "First")
	addCronJob(t, f, w, "two", "Second")
	m.cronCommand("")
	m.blurHQSide()
	_ = m.View()
	hit := m.hqSideRows[1]
	click(m, m.hqSideX+5, hit.yEnd)
	if !m.hqSideFocused || m.cronSelectionKey != hit.key || m.toast != "" {
		t.Fatalf("the first click only selects: %q toast %q", m.cronSelectionKey, m.toast)
	}
	_ = m.View()
	click(m, m.hqSideX+5, hit.yStart)
	if !strings.Contains(m.toast, "hasn't run yet") {
		t.Fatalf("the second click opens: toast %q", m.toast)
	}
	m.Update(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonWheelUp, X: m.hqSideX + 5, Y: hit.yStart})
	if m.cronCursor != 0 {
		t.Fatalf("the wheel should move the selection, cursor %d", m.cronCursor)
	}
}

func TestCronLongListKeepsTheSelectionInView(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	for i := range 14 {
		addCronJob(t, f, w, fmt.Sprintf("job-%02d", i), "Look")
	}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.cronCommand("")
	rows := m.activeCronRows()
	for i := range rows {
		view := m.View()
		assertLayoutFits(t, "cron-scroll", view, 100, 24)
		at := slices.IndexFunc(m.hqSideRows, func(r hqHitRow) bool { return r.key == rows[i].key })
		if at < 0 || m.hqSideRows[at].yEnd != m.hqSideRows[at].yStart+1 {
			t.Fatalf("row %d is selected but not fully in view", i)
		}
		pressKey(m, "down")
	}
	pressKey(m, "g")
	_ = m.View()
	if m.cronScroll != 0 {
		t.Fatalf("scroll %d after going home", m.cronScroll)
	}
}

func TestCronSlashCommands(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	job := addCronJob(t, f, w, "night watch", "Look")
	enter := func(line string) {
		t.Helper()
		m.toast = ""
		m.mode = modeChat
		m.blurHQSide()
		m.inputRunes = []rune(line)
		m.inputPos = len(m.inputRunes)
		runCmd(m, pressSpecial(m, tea.KeyEnter))
	}
	for _, name := range []string{"/cron", "/schedule"} {
		m.hqSideTab = hqTabTopics
		enter(name)
		if m.hqSideTab != hqTabCron || !m.hqSideFocused {
			t.Fatalf("%s should open and focus the Cron tab", name)
		}
	}
	enter("/cron add")
	if m.mode != modeCronForm || m.cronForm.editing() {
		t.Fatal("/cron add should open the form")
	}
	enter("/cron pause night watch")
	if got, _ := m.mgr.CronGet(job.ID); got.Enabled {
		t.Fatal("/cron pause <name>")
	}
	enter("/cron enable " + job.ID)
	if got, _ := m.mgr.CronGet(job.ID); !got.Enabled {
		t.Fatal("/cron enable <id>")
	}
	enter("/cron run NIGHT WATCH")
	awaitCron(t, f, w, job.ID, "done", func(j core.CronJob) bool { return j.LastRunStatus == core.CronRunOK })
	enter("/cron run nope")
	wantText(t, m.toast, `no scheduled job "nope"`)
	enter("/cron rm")
	wantText(t, m.toast, "Usage")
	for _, action := range []string{"run", "pause", "enable"} {
		enter("/cron " + action)
		wantText(t, m.toast, "Usage · /cron "+action)
	}
	enter("/cron add")
	if f := &m.cronForm; m.mode != modeCronForm || f.prompt.value() != "" || f.field != cronFieldName {
		t.Fatal("/cron add should open an empty form")
	}

	twin := addCronJob(t, f, w, "Night Watch", "Look too")
	enter("/cron rm night watch")
	wantText(t, m.toast, "use an ID", job.ID, twin.ID)
	enter("/cron rm " + twin.ID)
	if jobs := m.mgr.CronList(""); len(jobs) != 1 || jobs[0].ID != job.ID {
		t.Fatalf("/cron rm <id> left %v", jobs)
	}
}

func TestCronIsInAutocompleteAndHelp(t *testing.T) {
	for _, name := range []string{"cron", "schedule"} {
		if !slices.ContainsFunc(slashCommands, func(c slashCommand) bool { return c.Name == name }) {
			t.Errorf("/%s isn't registered", name)
		}
		active, _, _, opts := slashArgDropdownState("/" + name + " ")
		if !active || len(opts) != 6 {
			t.Errorf("/%s offers %d options", name, len(opts))
		}
	}
	if !slices.ContainsFunc(chatKeymap(), func(s keySection) bool { return s.Title == "CRON" && len(s.Binds) == 7 }) {
		t.Error("the help has no CRON section")
	}
}

// A running job's row starts with the chosen spinner.
func TestCronRunningRowUsesTheSpinner(t *testing.T) {
	useTrueColor(t)
	now := time.Now()
	job := core.CronJob{ID: "cr_1", Name: "poller", Harness: core.HarnessClaude, Schedule: "every 30m", Enabled: true, LastRunStatus: core.CronRunRunning, LastRunAt: now}
	m := &Model{}
	seen := make(map[string]bool)
	for _, spin := range spinnerFrames {
		lines := m.renderCronRow(cronRow{key: cronKey(job.ID), job: job}, 40, spin, now)
		want := stripANSI(renderSpinner(spin, job.ID)) + " poller"
		if len(lines) != 2 || lipgloss.Width(lines[0]) != 40 || !strings.Contains(stripANSI(lines[0]), want) {
			t.Fatalf("row %q (want %q)", lines, want)
		}
		seen[lines[0]] = true
	}
	if len(seen) != len(spinnerFrames) {
		t.Fatalf("%d distinct frames", len(seen))
	}
}

// Every frame of the box, the sub-agents, the tool rows and the working bar fits in colour too.
func TestSpinnersFitInColour(t *testing.T) {
	useTrueColor(t)
	f := newHQTestFixture(t)
	m := f.m
	w := watchUpdates(m)
	job := addCronJob(t, f, w, "poller", "RUN_ME")
	if _, err := m.mgr.CronRunNow(job.ID); err != nil {
		t.Fatal(err)
	}
	awaitCronList(t, f, w, "running", func(jobs []core.CronJob) bool { return cronRunning(jobs[0]) })
	for _, chat := range []string{f.rootID, f.runningID} { // with sub-agents, and at work itself
		m.setActiveTask(chat)
		for _, sz := range cronSizes {
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			for tab := range hqTabCount {
				m.selectHQTab(tab)
				for m.spinnerIdx = range spinnerFrames {
					view := m.View()
					assertLayoutFits(t, fmt.Sprintf("colour-%dx%d-%d", sz[0], sz[1], tab), view, sz[0], sz[1])
					plain := stripANSI(view)
					if tab != hqTabNotes || chat == f.runningID {
						hasWave := false
						for _, cell := range brailleWaveCells {
							if strings.Contains(plain, cell) {
								hasWave = true
								break
							}
						}
						if !hasWave {
							t.Fatalf("expected dense 2-cell braille wave in %dx%d tab %d:\n%s", sz[0], sz[1], tab, plain)
						}
					}
				}
				m.spinnerIdx = 0
			}
		}
	}
}

// A title starts in the same column whether or not its row is spinning.
func TestSpinnerKeepsTitlesInPlace(t *testing.T) {
	useTrueColor(t)
	now := time.Now()
	column := func(lines []string) int {
		before, _, ok := strings.Cut(stripANSI(lines[0]), "title")
		if !ok {
			t.Fatalf("no title in %q", lines)
		}
		return lipgloss.Width(before)
	}
	agent := func(working bool, node hqSideNode) hqSideNode {
		node.kind = hqNodeAgent
		node.session = &hqSessionItem{title: "title", working: working, provider: core.HarnessClaude}
		return node
	}
	native := func(status string) hqSideNode {
		return hqSideNode{kind: hqNodeNative, native: &core.SubagentInfo{Role: "title", Status: status}}
	}
	topic := func(state hqTopicState) hqSideNode {
		return hqSideNode{kind: hqNodeTopic, topic: &hqTopicItem{HQTopic: core.HQTopic{Slug: "s", Title: "title"}, state: state}}
	}
	parent := &hqTopicItem{HQTopic: core.HQTopic{Slug: "s"}}
	for name, pair := range map[string][2]hqSideNode{
		"agent":       {agent(false, hqSideNode{}), agent(true, hqSideNode{})},
		"numbered":    {agent(false, hqSideNode{number: 3}), agent(true, hqSideNode{number: 3})},
		"topic child": {agent(false, hqSideNode{topic: parent}), agent(true, hqSideNode{topic: parent})},
		"native":      {native("idle"), native("running")},
		"topic":       {topic(hqTopicUnread), topic(hqTopicWorking)},
	} {
		for _, selected := range []bool{false, true} {
			still := renderHQSideRow(pair[0], 44, spinnerFrames[0], "", now, false, selected, false, 0)
			spinning := renderHQSideRow(pair[1], 44, spinnerFrames[0], "", now, false, selected, false, 0)
			if a, b := column(still), column(spinning); a != b || !strings.Contains(stripANSI(spinning[0]), " title") {
				t.Errorf("%s: title moves from column %d to %d: %q", name, a, b, stripANSI(spinning[0]))
			}
		}
	}
}
