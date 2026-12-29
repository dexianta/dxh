package tui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestParseReviewArgsHarnessAvailability(t *testing.T) {
	orig := discover.HarnessInstalledFn()
	t.Cleanup(func() { discover.SetHarnessInstalledFn(orig) })

	// All 3 installed -> uses all 3 in canonical order.
	discover.SetHarnessInstalledFn(func(core.Harness) bool { return true })
	got := parseReviewArgs("")
	wantAll := []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude}
	if got.Err != "" || !reflect.DeepEqual(got.Harnesses, wantAll) || got.Focus != "" {
		t.Fatalf("all-3 parse mismatch: %+v", got)
	}

	// Only focus text -> all installed harnesses + focus preserved.
	got = parseReviewArgs("check concurrency and error handling")
	if got.Err != "" || !reflect.DeepEqual(got.Harnesses, wantAll) || got.Focus != "check concurrency and error handling" {
		t.Fatalf("focus-only parse mismatch: %+v", got)
	}

	// Explicit subset + focus (both space- and comma-separated, deduplicated).
	got = parseReviewArgs("codex,claude codex focus on SQL")
	wantSub := []core.Harness{core.HarnessCodex, core.HarnessClaude}
	if got.Err != "" || !reflect.DeepEqual(got.Harnesses, wantSub) || got.Focus != "focus on SQL" {
		t.Fatalf("subset parse mismatch: %+v", got)
	}

	// Only 2 installed -> uses only the 2 installed harnesses.
	discover.SetHarnessInstalledFn(func(h core.Harness) bool {
		return h == core.HarnessCodex || h == core.HarnessClaude
	})
	got = parseReviewArgs("")
	if got.Err != "" || !reflect.DeepEqual(got.Harnesses, wantSub) {
		t.Fatalf("2-installed parse mismatch: %+v", got)
	}

	// Explicitly requesting an uninstalled harness returns an error.
	got = parseReviewArgs("agy check auth")
	if !strings.Contains(got.Err, "not installed") {
		t.Fatalf("expected not-installed error for agy, got %+v", got)
	}

	// Only 1 installed -> uses just that 1.
	discover.SetHarnessInstalledFn(func(h core.Harness) bool { return h == core.HarnessClaude })
	got = parseReviewArgs("")
	if got.Err != "" || !reflect.DeepEqual(got.Harnesses, []core.Harness{core.HarnessClaude}) {
		t.Fatalf("1-installed parse mismatch: %+v", got)
	}

	// None installed -> clear error.
	discover.SetHarnessInstalledFn(func(core.Harness) bool { return false })
	got = parseReviewArgs("")
	if !strings.Contains(got.Err, "no harnesses installed") {
		t.Fatalf("expected no-harnesses error, got %+v", got)
	}
}

func TestReviewChildNameAndPrompt(t *testing.T) {
	existing := map[string]bool{}
	n1 := reviewChildName("Auth Refactor!", core.HarnessCodex, existing)
	if n1 != "review-auth-refactor-codex" {
		t.Fatalf("unexpected first name: %q", n1)
	}
	existing[n1] = true
	n2 := reviewChildName("Auth Refactor!", core.HarnessCodex, existing)
	if n2 != "review-auth-refactor-codex-2" {
		t.Fatalf("expected round-2 suffix, got %q", n2)
	}

	snap := manager.TaskSnapshot{
		Task: core.Task{
			ID:            "t_main",
			Name:          "Auth Refactor",
			ActiveHarness: core.HarnessClaude,
			Cwd:           "/tmp/repo",
		},
		Timeline: []manager.TimelineItem{
			{Kind: "user", Text: "INITIAL_IDEA: replace session cookies with signed tokens"},
			{Kind: "assistant", Text: "Implemented HMAC token verifier in auth.go."},
		},
	}
	prompt := buildReviewPrompt(snap, reviewGitContext{
		Branch:   "feat/auth",
		Status:   "M auth.go",
		DiffStat: "auth.go | 42 ++++",
	}, "check token expiry")

	for _, want := range []string{
		"STRICTLY READ-ONLY",
		"INITIAL_IDEA: replace session cookies with signed tokens",
		"Implemented HMAC token verifier in auth.go.",
		"feat/auth",
		"M auth.go",
		"check token expiry",
		"**Verdict**",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("expected review prompt to contain %q, got:\n%s", want, prompt)
		}
	}
}

func TestReviewSlashCommandSpawnsOneSubagentPerInstalledHarness(t *testing.T) {
	orig := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(h core.Harness) bool {
		return h == core.HarnessAgy || h == core.HarnessCodex
	})
	t.Cleanup(func() { discover.SetHarnessInstalledFn(orig) })

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8), onSend: func(s *stubAdapter, text string) {
			s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}}, nil
	})

	cwd := t.TempDir()
	parent, err := mgr.CreateTask("payment flow", core.HarnessClaude, cwd)
	if err != nil {
		t.Fatal(err)
	}

	m := newTestModel(mgr)
	defer m.Close()
	m.activeTaskID = parent.ID
	m.mode = modeChat

	snap := manager.TaskSnapshot{
		Task: parent,
		Timeline: []manager.TimelineItem{
			{Kind: "user", Text: "Add idempotency keys to checkout"},
			{Kind: "assistant", Text: "Added idempotency middleware and unit tests."},
		},
	}

	_, cmd := m.executeSlashCommand(snap, "review", "verify retry edge cases")
	if cmd == nil {
		t.Fatalf("expected /review to return async spawn command")
	}
	msg := cmd()
	m.Update(msg)

	// Stay focused on the parent session (don't yank the user away).
	if m.activeTaskID != parent.ID || m.mode != modeChat {
		t.Fatalf("expected user to stay in parent chat, got mode=%v active=%q", m.mode, m.activeTaskID)
	}

	children := m.childTasksOf(parent.ID)
	if len(children) != 2 {
		t.Fatalf("expected 2 reviewer sub-agents (agy, codex), got %d", len(children))
	}
	gotHarnesses := map[core.Harness]bool{}
	for _, ch := range children {
		if ch.Task.ParentTaskID != parent.ID {
			t.Fatalf("child %s missing ParentTaskID=%s", ch.Task.ID, parent.ID)
		}
		if !strings.HasPrefix(ch.Task.Name, "review-payment-flow-") {
			t.Fatalf("unexpected child name %q", ch.Task.Name)
		}
		gotHarnesses[ch.Task.ActiveHarness] = true
		fullChild, ok := mgr.Snapshot(ch.Task.ID)
		if !ok {
			t.Fatalf("missing snapshot for child %s", ch.Task.ID)
		}
		foundPrompt := false
		for _, item := range fullChild.Timeline {
			if item.Kind == "user" && strings.Contains(item.Text, "Add idempotency keys to checkout") && strings.Contains(item.Text, "verify retry edge cases") {
				foundPrompt = true
				break
			}
		}
		if !foundPrompt {
			t.Fatalf("child %s (%s) did not receive the review prompt", ch.Task.Name, ch.Task.ActiveHarness)
		}
	}
	if !gotHarnesses[core.HarnessAgy] || !gotHarnesses[core.HarnessCodex] {
		t.Fatalf("expected one reviewer per installed harness (agy, codex), got %+v", gotHarnesses)
	}

	// Parent session should have a system note listing the spawned reviewers.
	parentSnap, ok := mgr.Snapshot(parent.ID)
	if !ok {
		t.Fatalf("parent snapshot missing")
	}
	foundNote := false
	for _, it := range parentSnap.Timeline {
		if it.Kind == "system" && strings.Contains(it.Text, "Started 2-harness review") {
			foundNote = true
			break
		}
	}
	if !foundNote {
		t.Fatalf("expected parent system note recording spawned reviewers")
	}
}
