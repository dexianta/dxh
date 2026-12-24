package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

const codexNPMUpdate = "npm install -g @openai/codex@latest"

type fakeHarnessChecker struct {
	check     func() []discover.HarnessVersion
	dismissed []string
}

func (f *fakeHarnessChecker) Check(context.Context) []discover.HarnessVersion { return f.check() }
func (f *fakeHarnessChecker) Dismiss(h core.Harness, installed, latest string) {
	f.dismissed = append(f.dismissed, string(h)+" "+installed+" "+latest)
}

func checkerFunc(fn func() []discover.HarnessVersion) *fakeHarnessChecker {
	return &fakeHarnessChecker{check: fn}
}

func outdatedCodex() discover.HarnessVersion {
	return discover.HarnessVersion{Harness: core.HarnessCodex, Path: "/opt/homebrew/bin/codex",
		Installed: "0.172.0", Latest: "0.175.0", UpdateCmd: codexNPMUpdate, Available: true}
}

func TestUpdateNoticeSitsOnTheRuleAboveTheComposer(t *testing.T) {
	m, _, _ := newUpdateTestModel(t, false)
	if got := stripANSI(m.renderBottomDivider(100)); strings.Trim(got, "─") != "" {
		t.Fatalf("nothing to update: a plain rule, got %q", got)
	}

	m.harnessVersions = []discover.HarnessVersion{outdatedCodex(),
		{Harness: core.HarnessClaude, Installed: "2.1.337", Latest: "2.1.337", UpdateCmd: "claude update"}}
	got := stripANSI(m.renderBottomDivider(100))
	if !strings.HasSuffix(got, " ↑ codex 0.172.0 → 0.175.0 · /update codex ──") || !strings.HasPrefix(got, "──") {
		t.Fatalf("want the codex notice right-aligned on the rule, got %q", got)
	}
	if strings.Contains(got, "claude") {
		t.Fatalf("a current harness stays out of the notice, got %q", got)
	}
	if w := len([]rune(got)); w != 100 {
		t.Fatalf("the rule must keep its width, got %d", w)
	}

	m.updateAvailableVer = "0.2.43"
	got = stripANSI(m.renderBottomDivider(100))
	if !strings.Contains(got, "↑ dxh v0.2.43 · /update  ·  codex 0.172.0 → 0.175.0 · /update codex") {
		t.Fatalf("want dxh and codex in the notice, got %q", got)
	}
	if got := stripANSI(m.renderBottomDivider(56)); !strings.Contains(got, "↑ /update  ·  /update codex") {
		t.Fatalf("narrow: just the commands, got %q", got)
	}
	if got := stripANSI(m.renderBottomDivider(20)); strings.Trim(got, "─") != "" {
		t.Fatalf("too narrow: a plain rule, got %q", got)
	}

	// Scrolled up, the rule's own "lines above" label wins.
	m.scrollFromBottom = 12
	if got := stripANSI(m.renderBottomDivider(100)); strings.Contains(got, "/update") || !strings.Contains(got, "12 lines above") {
		t.Fatalf("scroll label should replace the notice, got %q", got)
	}
}

func TestUpdateHarnessFillsTheCommandWithoutRunningIt(t *testing.T) {
	m, _, _ := newUpdateTestModel(t, false)
	m.harnessVersions = []discover.HarnessVersion{outdatedCodex()}
	m.harnessUpdateCommand = func(h core.Harness) (string, bool) {
		switch h {
		case core.HarnessCodex:
			return codexNPMUpdate, true
		case core.HarnessAgy:
			return "", true
		}
		return "", false
	}
	ran := false
	m.shellRunner = func(context.Context, string, string) shellRunResult { ran = true; return shellRunResult{} }

	submitSlash(m, "/update codex")
	if got := string(m.inputRunes); got != "!"+codexNPMUpdate || m.inputPos != len(m.inputRunes) {
		t.Fatalf("want the composer filled with the update command, got %q", got)
	}
	if ran || len(m.shellByTask) != 0 {
		t.Fatal("dxh must not run the update on its own")
	}
	if !strings.Contains(m.toast, "codex 0.172.0 → 0.175.0 · Enter runs it here") {
		t.Fatalf("toast should say what Enter does, got %q", m.toast)
	}

	m.inputRunes, m.inputPos = nil, 0
	submitSlash(m, "/update agy")
	if len(m.inputRunes) != 0 || !strings.Contains(m.toast, "doesn't know how agy") {
		t.Fatalf("agy: no command to offer, got input %q toast %q", string(m.inputRunes), m.toast)
	}
	submitSlash(m, "/update claude")
	if len(m.inputRunes) != 0 || !strings.Contains(m.toast, "claude isn't installed") {
		t.Fatalf("claude missing: say so, got input %q toast %q", string(m.inputRunes), m.toast)
	}

	m.attachments = []core.Attachment{{Path: "/tmp/shot.png"}}
	m.executeUpdateCommand("codex")
	if len(m.inputRunes) != 0 || !strings.Contains(m.toast, "Remove the attached image") {
		t.Fatalf("an attachment would send the command to the agent instead, got %q / %q", string(m.inputRunes), m.toast)
	}
}

func TestUpdateHarnessRunRechecksTheVersion(t *testing.T) {
	m, _, _ := newUpdateTestModel(t, false)
	m.harnessVersions = []discover.HarnessVersion{outdatedCodex()}
	m.harnessUpdateCommand = func(core.Harness) (string, bool) { return codexNPMUpdate, true }
	var deadline time.Duration
	m.shellRunner = func(ctx context.Context, _, cmd string) shellRunResult {
		if d, ok := ctx.Deadline(); ok {
			deadline = time.Until(d)
		}
		return shellRunResult{Output: "changed 1 package", ExitCode: 0}
	}
	installed := "0.175.0"
	checker := checkerFunc(func() []discover.HarnessVersion {
		v := outdatedCodex()
		v.Installed = installed
		v.Available = installed != v.Latest
		return []discover.HarnessVersion{v}
	})
	m.SetHarnessUpdateChecker(checker)

	run := func() {
		t.Helper()
		submitSlash(m, "/update codex")
		cmd := submitSlash(m, string(m.inputRunes)) // Enter on the filled-in command
		if cmd == nil {
			t.Fatal("Enter should run the filled-in command")
		}
		_, recheck := m.Update(cmd())
		if recheck == nil {
			t.Fatal("finishing the update should re-check codex's version")
		}
		m.Update(recheck())
	}
	run()
	if deadline != 0 && deadline < 5*time.Minute {
		t.Fatalf("an npm download must not be cut off (no deadline, or a long one), got %v", deadline)
	}
	if !strings.Contains(m.toast, "✓ codex is now 0.175.0") || m.updateNoticeLabel(100) != "" {
		t.Fatalf("want a success toast and no notice, got %q / %q", m.toast, m.updateNoticeLabel(100))
	}

	if len(checker.dismissed) != 0 {
		t.Fatalf("a real update dismisses nothing, got %v", checker.dismissed)
	}

	// npm put it somewhere else (another Node prefix): the version dxh runs didn't move. Say
	// so once, then stop nagging about this release.
	installed = "0.172.0"
	m.harnessVersions = []discover.HarnessVersion{outdatedCodex()}
	run()
	if !strings.Contains(m.toast, "codex is still 0.172.0") || !strings.Contains(m.toast, "another install") {
		t.Fatalf("want the 'still old' warning, got %q", m.toast)
	}
	if m.updateNoticeLabel(100) != "" || len(checker.dismissed) != 1 || checker.dismissed[0] != "codex 0.172.0 0.175.0" {
		t.Fatalf("the notice should be dismissed for this pair, got label %q dismissed %v", m.updateNoticeLabel(100), checker.dismissed)
	}

	// Before any check ran (no 'before' version), still being behind is what counts.
	m.harnessVersions = nil
	run()
	if !strings.Contains(m.toast, "codex is still 0.172.0") {
		t.Fatalf("an unknown 'before' must not read as success, got %q", m.toast)
	}

	// A failed run shows its own output; no toast, no dismissal.
	m.shellRunner = func(context.Context, string, string) shellRunResult {
		return shellRunResult{ExitCode: 1, Output: "EACCES"}
	}
	m.toast, checker.dismissed = "", nil
	run()
	if len(checker.dismissed) != 0 || strings.Contains(m.toast, "still") {
		t.Fatalf("a failed update dismisses nothing, got %v / %q", checker.dismissed, m.toast)
	}
}

func TestClaudeUpdateThatChangesNothingIsSaidPlainly(t *testing.T) {
	m, _, _ := newUpdateTestModel(t, false)
	behind := discover.HarnessVersion{Harness: core.HarnessClaude, Path: "/Users/x/.local/bin/claude",
		Installed: "2.1.333", Latest: "2.1.337", UpdateCmd: "claude update", Available: true}
	m.harnessVersions = []discover.HarnessVersion{behind}
	m.harnessUpdateCommand = func(core.Harness) (string, bool) { return "claude update", true }
	m.shellRunner = func(context.Context, string, string) shellRunResult { return shellRunResult{ExitCode: 0} }
	checker := checkerFunc(func() []discover.HarnessVersion { return []discover.HarnessVersion{behind} })
	m.SetHarnessUpdateChecker(checker)

	submitSlash(m, "/update claude")
	cmd := submitSlash(m, string(m.inputRunes))
	_, recheck := m.Update(cmd())
	m.Update(recheck())
	if !strings.Contains(m.toast, "claude update left claude at 2.1.333") || strings.Contains(m.toast, "another install") {
		t.Fatalf("want a plain 'left it at' toast, got %q", m.toast)
	}
	if m.updateNoticeLabel(100) != "" || len(checker.dismissed) != 1 {
		t.Fatalf("the notice should clear, got %q (dismissed %v)", m.updateNoticeLabel(100), checker.dismissed)
	}
}

func TestHarnessChecksArePaced(t *testing.T) {
	m, _, _ := newUpdateTestModel(t, false)
	calls := 0
	m.SetHarnessUpdateChecker(checkerFunc(func() []discover.HarnessVersion {
		calls++
		return []discover.HarnessVersion{outdatedCodex()}
	}))
	start := m.nextHarnessCheck.Add(-harnessCheckDelay)
	if m.maybeCheckHarnesses(start.Add(harnessCheckDelay-time.Second)) != nil {
		t.Fatal("the first check waits a couple of minutes after start")
	}
	cmd := m.maybeCheckHarnesses(start.Add(harnessCheckDelay))
	if cmd == nil {
		t.Fatal("expected the first harness check")
	}
	if m.maybeCheckHarnesses(start.Add(2*harnessCheckEvery)) != nil {
		t.Fatal("one check at a time")
	}
	m.Update(cmd())
	if calls != 1 || m.updateNoticeLabel(100) == "" {
		t.Fatalf("the result should feed the notice (calls %d)", calls)
	}
	if m.maybeCheckHarnesses(start.Add(harnessCheckDelay+harnessCheckEvery-time.Second)) != nil {
		t.Fatal("then hourly")
	}
	if m.maybeCheckHarnesses(start.Add(harnessCheckDelay+harnessCheckEvery)) == nil {
		t.Fatal("expected the hourly re-check")
	}

	// Through the tick, batched with the next tick.
	m2, _, _ := newUpdateTestModel(t, false)
	m2.SetHarnessUpdateChecker(checkerFunc(func() []discover.HarnessVersion { return nil }))
	_, batch := m2.Update(tickMsg(m2.nextHarnessCheck))
	if cmds, ok := batch().(tea.BatchMsg); !ok || len(cmds) != 2 {
		t.Fatal("expected the tick to schedule the harness check alongside the next tick")
	}
}
