package manager

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

var errAgyMissing = fmt.Errorf("start agy acp: %w", fmt.Errorf("%w: agy: exec: \"agy\": executable file not found in $PATH", adapter.ErrHarnessNotInstalled))

type missingCLIAdapter struct {
	*fakeAdapter
	starts, resumes *atomic.Int32
}

func (a *missingCLIAdapter) Start(ctx context.Context, opts adapter.StartOptions) (string, error) {
	a.starts.Add(1)
	return "", errAgyMissing
}

func (a *missingCLIAdapter) Resume(ctx context.Context, sid string, opts adapter.StartOptions) error {
	a.resumes.Add(1)
	return errAgyMissing
}

func onlyInstalledHarnesses(t *testing.T, hs ...core.Harness) {
	t.Helper()
	orig := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(h core.Harness) bool {
		for _, x := range hs {
			if x == h {
				return true
			}
		}
		return false
	})
	t.Cleanup(func() { discover.SetHarnessInstalledFn(orig) })
}

func lastTimelineText(mgr *Manager, id, kind string) string {
	s, _ := mgr.Snapshot(id)
	for i := len(s.Timeline) - 1; i >= 0; i-- {
		if s.Timeline[i].Kind == kind {
			return s.Timeline[i].Text
		}
	}
	return ""
}

// A missing CLI is reported once, plainly, with what to do; it isn't retried and isn't
// mistaken for a missing session (the session keeps its native ID, no "fresh thread").
func TestMissingHarnessCLIGivesActionableErrorWithoutRetries(t *testing.T) {
	onlyInstalledHarnesses(t, core.HarnessCodex, core.HarnessClaude)
	mgr := newTestMgr(t)
	var starts, resumes atomic.Int32
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &missingCLIAdapter{fakeAdapter: newFakeAdapter(h, nil, nil), starts: &starts, resumes: &resumes}, nil
	})

	task, _ := mgr.CreateTask("a", core.HarnessAgy, t.TempDir())
	if err := mgr.SendPrompt(task.ID, "hey"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, func() bool { return lastTimelineText(mgr, task.ID, "error") != "" })
	msg := lastTimelineText(mgr, task.ID, "error")
	for _, want := range []string{"agy isn't installed on this machine", "wasn't sent", "/fork codex --shared", "/fork claude --shared"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error should contain %q, got %q", want, msg)
		}
	}
	if strings.Contains(msg, "executable file not found") {
		t.Fatalf("raw exec error leaked: %q", msg)
	}
	if n := starts.Load(); n != 1 {
		t.Fatalf("a missing CLI must not be retried, got %d starts", n)
	}

	// Resuming an existing agy session: same message, native ID kept, no fresh thread.
	task2, _ := mgr.CreateTask("b", core.HarnessAgy, t.TempDir())
	mgr.mu.Lock()
	mgr.tasks[task2.ID].nativeID = "agy-session-1"
	mgr.mu.Unlock()
	starts.Store(0)
	if err := mgr.SendPrompt(task2.ID, "hey"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, func() bool { return lastTimelineText(mgr, task2.ID, "error") != "" })
	snap, _ := mgr.Snapshot(task2.ID)
	if snap.NativeID != "agy-session-1" || starts.Load() != 0 || resumes.Load() != 1 {
		t.Fatalf("missing CLI looked like a missing session: native=%q starts=%d resumes=%d", snap.NativeID, starts.Load(), resumes.Load())
	}
	if note := lastTimelineText(mgr, task2.ID, "system"); strings.Contains(note, "was not found") {
		t.Fatalf("must not start a fresh thread for a missing CLI: %q", note)
	}
	if !strings.Contains(lastTimelineText(mgr, task2.ID, "error"), "agy isn't installed") {
		t.Fatalf("resume error should be the friendly one: %q", lastTimelineText(mgr, task2.ID, "error"))
	}
}

// codexLikeFake keeps the model it was started with (like a Codex thread) and refuses
// "gpt-5.3-codex" for this account; SetModelEffort switches it live.
type codexLikeFake struct {
	*fakeAdapter
	mu      sync.Mutex
	model   string
	set     []string
	prompts *atomic.Int32
}

func (c *codexLikeFake) Start(ctx context.Context, opts adapter.StartOptions) (string, error) {
	c.mu.Lock()
	c.model = opts.Model
	c.mu.Unlock()
	return "thr-1", nil
}

func (c *codexLikeFake) SetModelEffort(ctx context.Context, model, effort string) error {
	c.mu.Lock()
	c.model = model
	c.set = append(c.set, model)
	c.mu.Unlock()
	return nil
}

func (c *codexLikeFake) Prompt(ctx context.Context, text string) error {
	c.prompts.Add(1)
	c.mu.Lock()
	refused := c.model == "gpt-5.3-codex"
	c.mu.Unlock()
	go func() {
		c.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		if refused {
			c.events <- core.Event{Type: core.EventError, Error: "The 'gpt-5.3-codex' model is not supported when using Codex with a ChatGPT account."}
			c.events <- core.Event{Type: core.EventTurnDone, Error: "Codex turn failed."}
			c.events <- core.Event{Type: core.EventStateChanged, State: core.StateError}
			return
		}
		c.events <- core.Event{Type: core.EventTextDelta, Text: "hi there"}
		c.events <- core.Event{Type: core.EventTurnDone}
		c.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	}()
	return nil
}

func stubFallbackModel(t *testing.T, model, effort string, ok bool) {
	t.Helper()
	orig := fallbackModelFor
	fallbackModelFor = func(context.Context, core.Harness, string) (string, string, bool) { return model, effort, ok }
	t.Cleanup(func() { fallbackModelFor = orig })
}

// The live Codex path: the account refuses the session's model; dxh switches the running
// session to the model codex offers this account (explicitly, so the thread changes model),
// says so, and sends the message again once.
func TestRefusedModelSwitchesToAccountModelAndResends(t *testing.T) {
	stubFallbackModel(t, "gpt-5.2-codex", "medium", true)
	mgr := newTestMgr(t)
	var prompts atomic.Int32
	var fake *codexLikeFake
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		fake = &codexLikeFake{fakeAdapter: newFakeAdapter(h, nil, nil), prompts: &prompts}
		return fake, nil
	})
	task, _ := mgr.CreateTaskWithOptions("c", core.HarnessCodex, t.TempDir(), "gpt-5.3-codex", "medium")
	if err := mgr.SendPrompt(task.ID, "hey"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		return s.LastAssistant == "hi there"
	})
	snap, _ := mgr.Snapshot(task.ID)
	note := lastTimelineText(mgr, task.ID, "system")
	if snap.Task.Model != "gpt-5.2-codex" {
		t.Fatalf("session should now run the account's model, got %q", snap.Task.Model)
	}
	for _, want := range []string{"can't use the model gpt-5.3-codex", "Switched this session to gpt-5.2-codex", "sent your message again", "/model"} {
		if !strings.Contains(note, want) {
			t.Fatalf("note should contain %q: %q", want, note)
		}
	}
	if n := prompts.Load(); n != 2 {
		t.Fatalf("the message should be sent exactly twice (original + one retry), got %d", n)
	}
	fake.mu.Lock()
	set := append([]string(nil), fake.set...)
	fake.mu.Unlock()
	if len(set) == 0 || set[len(set)-1] != "gpt-5.2-codex" {
		t.Fatalf("the live session must be switched to the account's model, SetModelEffort calls: %v", set)
	}
}

// Without a live model list Codex can't be moved off the refused model reliably (its thread
// keeps it), so dxh says so and doesn't re-send into a guaranteed failure.
func TestRefusedModelWithoutLiveListAsksUserForCodex(t *testing.T) {
	stubFallbackModel(t, "", "", false)
	mgr := newTestMgr(t)
	var prompts atomic.Int32
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &codexLikeFake{fakeAdapter: newFakeAdapter(h, nil, nil), prompts: &prompts}, nil
	})
	task, _ := mgr.CreateTaskWithOptions("c", core.HarnessCodex, t.TempDir(), "gpt-5.3-codex", "medium")
	if err := mgr.SendPrompt(task.ID, "hey"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, func() bool { return strings.Contains(lastTimelineText(mgr, task.ID, "system"), "pick one with /model") })
	time.Sleep(150 * time.Millisecond)
	if n := prompts.Load(); n != 1 {
		t.Fatalf("must not re-send without a usable model, got %d sends", n)
	}
}

// Claude: clearing the model works (it relaunches without --model), so dxh clears it and
// re-sends.
func TestRefusedClaudeModelClearsAndResends(t *testing.T) {
	stubFallbackModel(t, "", "", false)
	mgr := newTestMgr(t)
	var mu sync.Mutex
	var prompts []string
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			prompts = append(prompts, text)
			first := len(prompts) == 1
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			if first {
				f.events <- core.Event{Type: core.EventTurnDone, Error: "There's an issue with the selected model (claude-opus-5-5). It may not exist or you may not have access to it."}
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateError}
				return
			}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "ok"}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})
	task, _ := mgr.CreateTaskWithOptions("c", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err := mgr.SendPrompt(task.ID, "hey"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 5*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		return s.LastAssistant == "ok"
	})
	snap, _ := mgr.Snapshot(task.ID)
	if snap.Task.Model != "" || !strings.Contains(lastTimelineText(mgr, task.ID, "system"), "Cleared it") {
		t.Fatalf("expected the model cleared with a note: model=%q note=%q", snap.Task.Model, lastTimelineText(mgr, task.ID, "system"))
	}
}

// No model set (the harness already uses its own): a model error is shown, nothing loops.
func TestModelErrorWithoutExplicitModelDoesNotRetry(t *testing.T) {
	mgr := newTestMgr(t)
	var sends atomic.Int32
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			sends.Add(1)
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTurnDone, Error: "The 'x' model is not supported"}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateError}
		}, nil), nil
	})
	task, _ := mgr.CreateTask("c", core.HarnessCodex, t.TempDir())
	if err := mgr.SendPrompt(task.ID, "hey"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, func() bool { return lastTimelineText(mgr, task.ID, "error") != "" })
	time.Sleep(200 * time.Millisecond)
	if n := sends.Load(); n != 1 {
		t.Fatalf("no explicit model: must not retry, got %d sends", n)
	}
}

func TestIsModelRefusal(t *testing.T) {
	for _, tc := range []struct{ msg, model string }{
		{"The 'gpt-5.3-codex' model is not supported when using Codex with a ChatGPT account.", "gpt-5.3-codex"},
		{"There's an issue with the selected model (claude-opus-5-5). It may not exist or you may not have access to it.", "claude-opus-5-5"},
		{"model_not_found: The model `o3` does not exist or you do not have access to it.", "o3"},
	} {
		if !isModelRefusal(tc.msg, tc.model) {
			t.Errorf("should match: %q", tc.msg)
		}
	}
	for _, tc := range []struct{ msg, model string }{
		{"The model is temporarily unavailable, try again", "gpt-5.3-codex"}, // no model ID
		{"Upstream error: model gpt-5.3-codex overloaded", "gpt-5.3-codex"},  // no refusal wording
		{"tool output file not found", "gpt-5.3-codex"},                      // unrelated
		{"The 'gpt-5.3-codex' model is not supported", ""},                   // no explicit model
		// Refusal wording, but about another model / no model named: not this session's.
		{"The 'o3' model is not supported when using Codex with a ChatGPT account.", "gpt-5.3-codex"},
		{"embedding model not found in cache, rebuilding", "gpt-5.3-codex"},
	} {
		if isModelRefusal(tc.msg, tc.model) {
			t.Errorf("should not match: %q (model %q)", tc.msg, tc.model)
		}
	}
}
