package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

func typeText(m *Model, text string) {
	for _, r := range text {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
		if r == ' ' {
			msg.Type = tea.KeySpace
		}
		m.Update(msg)
	}
}

func TestCronFormAddsAJobSetUpLikeTheSession(t *testing.T) {
	f, _ := newCronFixture(t)
	m := f.m
	snap, _ := m.mgr.SnapshotMeta(f.regularID)
	m.cronCommand("")
	_ = m.View()
	pressKey(m, "a")
	if m.mode != modeCronForm || m.cronForm.harness != snap.Task.ActiveHarness || m.cronForm.base.Cwd != f.cwd {
		t.Fatalf("mode %v, form %+v", m.mode, m.cronForm)
	}
	typeText(m, "nightly q check") // letters that are shortcuts elsewhere are just text
	pressKey(m, "tab")
	wantText(t, plainView(m), "Add Cron Job", "minute hour day month weekday")

	typeText(m, "every ba")
	wantText(t, plainView(m), "✗ ")
	pressSpecial(m, tea.KeyEnter)
	if m.mode != modeCronForm || m.cronForm.field != cronFieldSchedule || m.cronForm.err == "" {
		t.Fatal("a bad schedule must not be saved")
	}
	pressSpecial(m, tea.KeyCtrlU)
	typeText(m, "0 9 * * 1-5")
	wantText(t, plainView(m), "✓ ", "· next ")

	pressSpecial(m, tea.KeyEnter)
	if m.mode != modeCronForm || m.cronForm.field != cronFieldPrompt {
		t.Fatal("a job without a prompt must not be saved")
	}
	wantText(t, plainView(m), "Say what the job should do")
	typeText(m, "First line")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter, Alt: true})
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("pasted\nlines"), Paste: true})

	pressKey(m, "tab") // Harness
	pressKey(m, "2")
	if m.cronForm.harness != allHarnesses[1] {
		t.Fatalf("2 picked %s", m.cronForm.harness)
	}
	pressSpecial(m, tea.KeyRight)
	pressSpecial(m, tea.KeyLeft)
	pressKey(m, "tab") // Session
	pressSpecial(m, tea.KeyRight)
	pressKey(m, "tab") // Overlap
	pressKey(m, " ")
	pressKey(m, "tab") // Topic
	typeText(m, "CI health")
	pressKey(m, "tab") // Save
	pressSpecial(m, tea.KeyEnter)
	if m.mode != modeChat || m.hqSideTab != hqTabCron || !m.hqSideFocused {
		t.Fatalf("saving should go to the Cron tab: mode %v, form error %q", m.mode, m.cronForm.err)
	}
	jobs := m.mgr.CronList(f.cwd)
	if len(jobs) != 1 {
		t.Fatalf("%d jobs", len(jobs))
	}
	job := jobs[0]
	if job.Name != "nightly q check" || job.Schedule != "0 9 * * 1-5" || job.Prompt != "First line\npasted\nlines" ||
		job.Harness != allHarnesses[1] || job.SessionMode != core.CronSessionFresh || job.OverlapPolicy != core.CronOverlapQueue ||
		job.TopicSlug != "ci-health" || job.Cwd != f.cwd || !job.Enabled {
		t.Fatalf("saved %+v", job)
	}
	wantText(t, plainView(m), "nightly q check")
	if m.cronSelectionKey != cronKey(job.ID) {
		t.Fatal("the new job should be selected")
	}
}

func TestCronFormCarriesModelEffortAndAskPermission(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	if err := m.mgr.SetPermissionMode(f.regularID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	if !w.await(f.regularID) {
		t.Fatal("no update after changing permissions")
	}
	m.openCronForm(nil)
	form := &m.cronForm
	form.base.Model, form.base.Effort = "some-model", "high"
	in := form.input()
	if *in.Model != "some-model" || *in.Effort != "high" || *in.Permission != core.PermAsk || *in.Cwd != f.cwd {
		t.Fatalf("model %q effort %q permission %q", *in.Model, *in.Effort, *in.Permission)
	}
	// Another harness doesn't have that model.
	form.field = cronFieldHarness
	form.cycle(1)
	if in = form.input(); *in.Model != "" || *in.Effort != "" {
		t.Fatalf("model %q effort %q after changing the harness", *in.Model, *in.Effort)
	}
	form.cycle(-1)
	if in = form.input(); *in.Model != "some-model" {
		t.Fatal("changing back should bring the model back")
	}
}

func TestCronFormEditsOnlyWhatChanged(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	job := addCronJob(t, f, w, "digest", "Summarise", func(in *core.CronJobInput) { in.Timezone, in.TopicSlug = ptr("Asia/Taipei"), ptr("ci") })
	m.cronCommand("")
	_ = m.View()
	pressKey(m, "e")
	if m.mode != modeCronForm || !m.cronForm.editing() {
		t.Fatal("e should open the form on the job")
	}
	wantText(t, plainView(m), "Edit Cron Job", "digest", "0 9 * * 1-5", "Summarise")
	typeText(m, " v2")
	in := m.cronForm.input()
	if in.Name == nil || *in.Name != "digest v2" {
		t.Fatalf("name %v", in.Name)
	}
	in.Name = nil
	if in != (core.CronJobInput{}) {
		t.Fatalf("unchanged fields sent: %+v", in)
	}
	pressSpecial(m, tea.KeyCtrlS)
	got, _ := m.mgr.CronGet(job.ID)
	if m.mode != modeChat || got.Name != "digest v2" || got.Prompt != job.Prompt || got.Timezone != job.Timezone || got.TopicSlug != "ci" {
		t.Fatalf("mode %v saved %+v", m.mode, got)
	}
}

func TestCronFormCancelsAndKeepsTheDraft(t *testing.T) {
	f, _ := newCronFixture(t)
	m := f.m
	m.inputRunes, m.inputPos = []rune("half a message"), 14
	m.openCronForm(nil)
	typeText(m, "nope")
	pressKey(m, "esc")
	if m.mode != modeChat || len(m.mgr.CronList("")) != 0 || string(m.inputRunes) != "half a message" {
		t.Fatalf("mode %v, input %q", m.mode, string(m.inputRunes))
	}
	m.openCronForm(nil)
	if len(m.cronForm.name.text) != 0 {
		t.Fatal("the form should open empty again")
	}
	pressSpecial(m, tea.KeyShiftTab) // wraps to Cancel
	pressSpecial(m, tea.KeyEnter)
	if m.mode != modeChat || len(m.mgr.CronList("")) != 0 {
		t.Fatal("Cancel should close the form")
	}
}

func TestCronFormReportsWhatTheServerSays(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	job := addCronJob(t, f, w, "digest", "Summarise")
	m.openCronForm(&job)
	if err := m.mgr.CronDelete(job.ID); err != nil {
		t.Fatal(err)
	}
	typeText(m, "!")
	pressSpecial(m, tea.KeyEnter)
	if m.mode != modeCronForm || !strings.Contains(m.cronForm.err, "not found") || m.cronForm.name.value() != "digest!" {
		t.Fatalf("mode %v err %q", m.mode, m.cronForm.err)
	}
}

func TestCronFormSchedulePreview(t *testing.T) {
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.Local)
	for _, tc := range []struct{ expr, want, bad string }{
		{"0 9 * * 1-5", "next Fri Dec 25 09:00", ""},
		{"every 30m", "Every 30m · next Fri Dec 25 08:30", ""},
		{"2027-01-31 09:00", "next Sun Jan 31 09:00", ""},
		{"2020-01-31 09:00", "", "already passed"},
		{"0 0 31 2 *", "", "never"},
		{"61 * * * *", "", " "},
	} {
		form := cronForm{when: newLineField(tc.expr)}
		got, err := form.checkSchedule(now)
		switch {
		case tc.bad == "" && (err != nil || !strings.Contains(got, tc.want)):
			t.Errorf("%s: %q, %v", tc.expr, got, err)
		case tc.bad != "" && (err == nil || !strings.Contains(err.Error(), tc.bad)):
			t.Errorf("%s: want an error with %q, got %q, %v", tc.expr, tc.bad, got, err)
		}
	}
	// A one-shot job that has run can still be edited.
	done := cronForm{base: core.CronJob{ID: "cr_1", Schedule: "2020-01-31 09:00"}, when: newLineField("2020-01-31 09:00")}
	if _, err := done.checkSchedule(now); err != nil {
		t.Error(err)
	}
}

func TestCronFormFitsAndTakesClicks(t *testing.T) {
	f, _ := newCronFixture(t)
	m := f.m
	for _, sz := range cronSizes {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		m.openCronForm(nil)
		m.cronForm.when = newLineField("0 9 * * 1-5")
		m.cronForm.prompt = newLineField(strings.Repeat("A long prompt that wraps over several lines. ", 12))
		for field := range cronFieldCount {
			m.cronForm.field = field
			assertLayoutFits(t, fmt.Sprintf("cron-form-%dx%d-%d", sz[0], sz[1], field), m.View(), sz[0], sz[1])
			seen := false
			for _, hit := range m.cronForm.hits {
				seen = seen || hit.field == field
			}
			if !seen {
				t.Fatalf("%v: the focused field %d is out of view", sz, field)
			}
		}
		// A click lands on what is drawn there.
		clickText := func(text string) {
			t.Helper()
			for y, line := range strings.Split(plainView(m), "\n") {
				if before, _, ok := strings.Cut(line, text); ok && y >= m.cronForm.topY {
					click(m, len([]rune(before))+1, y)
					return
				}
			}
			t.Fatalf("%v: no %q to click", sz, text)
		}
		clickText("fresh each run")
		if m.cronForm.session != core.CronSessionFresh || m.cronForm.field != cronFieldSession {
			t.Fatalf("%v: clicking a choice: %v field %v", sz, m.cronForm.session, m.cronForm.field)
		}
		clickText("Timezone:")
		if m.cronForm.field != cronFieldTimezone {
			t.Fatalf("%v: clicking Timezone focused %v", sz, m.cronForm.field)
		}
		clickText("Cancel")
		if m.mode != modeChat {
			t.Fatalf("%v: clicking Cancel left the form open", sz)
		}
	}
}

func TestCronFormNeedsAnInstalledHarness(t *testing.T) {
	f, _ := newCronFixture(t)
	m := f.m
	installed := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(h core.Harness) bool { return h != core.HarnessCodex })
	t.Cleanup(func() { discover.SetHarnessInstalledFn(installed) })
	m.openCronForm(nil)
	form := &m.cronForm
	form.when, form.prompt, form.harness = newLineField("@daily"), newLineField("Look"), core.HarnessCodex
	pressSpecial(m, tea.KeyEnter)
	if m.mode != modeCronForm || form.field != cronFieldHarness || !strings.Contains(form.err, "codex isn't installed") {
		t.Fatalf("mode %v field %v err %q", m.mode, form.field, form.err)
	}
}

// Keys that do something elsewhere in the chat are just text here.
func TestCronFormTakesPunctuation(t *testing.T) {
	f, _ := newCronFixture(t)
	m := f.m
	m.openCronForm(nil)
	m.cronForm.field = cronFieldPrompt
	const prompt = "/find @main.go: what's #1? <- ! 2+2 [q] ü 日本"
	typeText(m, prompt)
	if got := m.cronForm.prompt.value(); got != prompt || m.mode != modeCronForm {
		t.Fatalf("typed %q, got %q in mode %v", prompt, got, m.mode)
	}
}

// enterLine types line in the composer and presses Enter.
func enterLine(m *Model, line string) {
	m.mode, m.toast = modeChat, ""
	m.blurHQSide()
	m.inputRunes, m.inputPos = nil, 0
	typeText(m, line)
	runCmd(m, pressSpecial(m, tea.KeyEnter))
}

func TestCronSentenceAsksAgentToPropose(t *testing.T) {
	f, _ := newCronFixture(t)
	m := f.m
	line := "/cron check each day at 6pm Barcelona time, of that days agent activity on Microset, and check if there's something to improve"
	enterLine(m, line)
	if m.mode != modeChat {
		t.Fatalf("plain /cron sentence should stay in chat for agent review, got mode %v", m.mode)
	}
	wantText(t, m.toast, "Asking ", "propose your cron job")
	snap, ok := m.mgr.Snapshot(f.regularID)
	if !ok || snap.LastUser != line {
		t.Fatalf("expected clean user turn %q, got %q", line, snap.LastUser)
	}
}

func TestCronAddSentenceFillsTheForm(t *testing.T) {
	f, _ := newCronFixture(t)
	m := f.m
	enterLine(m, "/cron add check each day at 6pm Barcelona time, of that days agent activity on Microset, and check if there's something to improve")
	form := &m.cronForm
	if m.mode != modeCronForm || form.editing() || form.when.value() != "0 18 * * *" || form.zone.value() != "Europe/Madrid" ||
		!strings.Contains(form.prompt.value(), "Microset") || form.name.value() == "" || form.field != cronFieldSave {
		t.Fatalf("mode %v, form %+v", m.mode, form)
	}
	snap, _ := m.mgr.SnapshotMeta(f.regularID)
	if form.base.Cwd != f.cwd || form.harness != snap.Task.ActiveHarness || form.base.Model != snap.Task.Model {
		t.Fatalf("the job should be set up like the session: %+v", form.base)
	}
	wantText(t, plainView(m), "Timezone:", "Europe/Madrid", "✓ ", " · Enter saves")

	pressSpecial(m, tea.KeyEnter)
	jobs := m.mgr.CronList(f.cwd)
	if m.mode != modeChat || len(jobs) != 1 {
		t.Fatalf("mode %v, %d jobs, error %q", m.mode, len(jobs), form.err)
	}
	if job := jobs[0]; job.Schedule != "0 18 * * *" || job.Timezone != "Europe/Madrid" || !strings.Contains(job.Prompt, "Microset") {
		t.Fatalf("saved %+v", job)
	}
	wantText(t, m.toast, "Scheduled ", "Europe/Madrid")

	for _, line := range []string{"/cron add every 30 minutes check deploy queue", "/schedule add every 30 minutes check deploy queue"} {
		enterLine(m, line)
		form := &m.cronForm
		if m.mode != modeCronForm || form.when.value() != "every 30m" || form.zone.value() != "" ||
			form.prompt.value() != "check deploy queue" || form.field != cronFieldSave {
			t.Fatalf("%s: mode %v, form %+v", line, m.mode, form)
		}
	}
}

func TestCronAddWithoutAScheduleKeepsTheText(t *testing.T) {
	f, _ := newCronFixture(t)
	m := f.m
	enterLine(m, "/cron add audit database queries")
	form := &m.cronForm
	for range 2 { // Enter doesn't save it, and loses nothing
		if m.mode != modeCronForm || form.field != cronFieldSchedule || form.when.value() != "" || form.prompt.value() != "audit database queries" {
			t.Fatalf("mode %v, form %+v", m.mode, form)
		}
		wantText(t, plainView(m), "audit database queries", "No schedule found")
		pressSpecial(m, tea.KeyEnter)
	}
	typeText(m, "@daily")
	pressSpecial(m, tea.KeyEnter)
	if jobs := m.mgr.CronList(f.cwd); len(jobs) != 1 || jobs[0].Prompt != "audit database queries" || jobs[0].Schedule != "@daily" {
		t.Fatalf("saved %+v, error %q", jobs, form.err)
	}
}

func TestCronSentenceStartingWithSubcommandAsksAgentWhenNoJobMatches(t *testing.T) {
	f, _ := newCronFixture(t)
	m := f.m
	line := "/cron run the tests every day at 9am"
	enterLine(m, line)
	if m.mode != modeChat {
		t.Fatalf("expected agent-assisted chat turn for subcommand-prefixed sentence, got mode=%v", m.mode)
	}
	wantText(t, m.toast, "Asking ", "propose your cron job")
	snap, ok := m.mgr.Snapshot(f.regularID)
	if !ok || snap.LastUser != line {
		t.Fatalf("expected clean user turn %q, got %q", line, snap.LastUser)
	}
	enterLine(m, "/cron run missing-job")
	if m.mode != modeChat || !strings.Contains(m.toast, `no scheduled job "missing-job"`) {
		t.Fatalf("expected not-found error for non-schedule ref, got mode=%v toast=%q", m.mode, m.toast)
	}
}

// A time that has passed is a schedule, but not one to save.
func TestCronAddInThePastIsNotReadyToSave(t *testing.T) {
	f, _ := newCronFixture(t)
	m := f.m
	enterLine(m, "/cron add 2020-01-31 09:00 draft the notes")
	if m.cronForm.field != cronFieldSchedule {
		t.Fatalf("focus on %v", m.cronForm.field)
	}
	wantText(t, plainView(m), "already passed", "draft the notes")
	pressSpecial(m, tea.KeyEnter)
	if m.mode != modeCronForm || len(m.mgr.CronList("")) != 0 {
		t.Fatal("a time in the past must not be saved")
	}
}

func TestCronFormChecksTheTimezone(t *testing.T) {
	f, w := newCronFixture(t)
	m := f.m
	m.openCronForm(nil)
	form := &m.cronForm
	form.when, form.prompt = newLineField("0 9 * * *"), newLineField("Look")
	wantText(t, plainView(m), "host local · e.g. Europe/Madrid")
	form.field = cronFieldTimezone
	typeText(m, "Mars/Olympus")
	wantText(t, plainView(m), "Mars/Olympus", "✗ unknown timezone")
	form.field = cronFieldName
	pressSpecial(m, tea.KeyEnter)
	if m.mode != modeCronForm || form.field != cronFieldTimezone || !strings.Contains(form.err, "unknown timezone") || len(m.mgr.CronList("")) != 0 {
		t.Fatalf("mode %v field %v err %q", m.mode, form.field, form.err)
	}
	wantText(t, plainView(m), `✗ unknown timezone "Mars/Olympus"`)
	pressSpecial(m, tea.KeyCtrlU)
	typeText(m, "local")
	if in := form.input(); *in.Timezone != "" || form.checkTimezone() != nil {
		t.Fatalf("local is the host's own time, not %q", *in.Timezone)
	}

	// An edit sends the timezone when it changes, also to none, and leaves one it can't check.
	job := addCronJob(t, f, w, "digest", "Summarise", func(in *core.CronJobInput) { in.Timezone = ptr("Asia/Taipei") })
	m.openCronForm(&job)
	form.zone = newLineField("Europe/Madrid")
	if in := form.input(); in.Timezone == nil || *in.Timezone != "Europe/Madrid" || in.Schedule != nil {
		t.Fatalf("sent %+v", in)
	}
	form.zone = newLineField("")
	pressSpecial(m, tea.KeyEnter)
	if got, _ := m.mgr.CronGet(job.ID); m.mode != modeChat || got.Timezone != "" {
		t.Fatalf("mode %v, timezone %q", m.mode, got.Timezone)
	}
	job.Timezone = "Mars/Olympus"
	m.openCronForm(&job)
	if err := form.checkTimezone(); err != nil {
		t.Fatalf("the job's own timezone: %v", err)
	}
}

func TestCronFormPreviewsInTheTypedTimezone(t *testing.T) {
	now := time.Date(2026, 12, 25, 1, 0, 0, 0, time.UTC) // 10:00 in Tokyo, 02:00 in Madrid
	for tz, want := range map[string]string{
		"Asia/Tokyo":    "next Sat Dec 26 09:00",
		"Europe/Madrid": "next Fri Dec 25 09:00",
	} {
		form := cronForm{when: newLineField("0 9 * * *"), zone: newLineField(tz)}
		if got, err := form.checkSchedule(now); err != nil || !strings.HasSuffix(got, want) {
			t.Errorf("%s: %q, %v", tz, got, err)
		}
	}
}

func TestCronFormEditPreviewAnchorsCompositeIntervals(t *testing.T) {
	created := time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC)
	now := created.Add(5 * time.Minute)
	form := cronForm{
		base: core.CronJob{ID: "job-1", Schedule: "every 5m; every 7m", Timezone: "UTC", CreatedAt: created},
		when: newLineField("every 5m; every 7m"),
		zone: newLineField("UTC"),
	}
	got, err := form.checkSchedule(now)
	if err != nil || !strings.HasSuffix(got, "next Tue Mar 10 09:07") {
		t.Fatalf("composite edit preview = %q, err=%v (want next Tue Mar 10 09:07)", got, err)
	}
}

func TestCronDraftShowsWhatItUnderstoodAtEverySize(t *testing.T) {
	f, _ := newCronFixture(t)
	m := f.m
	for _, sz := range cronSizes {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		enterLine(m, "/cron add every weekday at 9am Barcelona time "+strings.Repeat("look at the queue and report. ", 12))
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("cron-draft-%dx%d", sz[0], sz[1]), view, sz[0], sz[1])
		wantText(t, stripANSI(view), "Schedule:", "0 9 * * 1-5", "· next ", "Timezone:", "Europe/Madrid", "Prompt:", "look at the queue", "Save", "Cancel")
	}
}
