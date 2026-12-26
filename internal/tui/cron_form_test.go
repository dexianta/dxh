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
		job.Harness != allHarnesses[1] || job.SessionMode != core.CronSessionReuse || job.OverlapPolicy != core.CronOverlapQueue ||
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
		clickText("reuse one")
		if m.cronForm.session != core.CronSessionReuse || m.cronForm.field != cronFieldSession {
			t.Fatalf("%v: clicking a choice: %v field %v", sz, m.cronForm.session, m.cronForm.field)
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
	installed := discover.HarnessInstalledFn
	discover.HarnessInstalledFn = func(h core.Harness) bool { return h != core.HarnessCodex }
	t.Cleanup(func() { discover.HarnessInstalledFn = installed })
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
