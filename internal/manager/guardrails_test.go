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
	orig := discover.HarnessInstalledFn
	discover.HarnessInstalledFn = func(h core.Harness) bool {
		for _, x := range hs {
			if x == h {
				return true
			}
		}
		return false
	}
	t.Cleanup(func() { discover.HarnessInstalledFn = orig })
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
	for _, want := range []string{"agy isn't installed on this machine", "wasn't sent", "/switch codex", "/switch claude"} {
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

// When the harness refuses the session's model for this account, dxh drops the model (the
// harness then uses its own), explains it, and sends the message again — once.
func TestRefusedModelFallsBackOnceAndResends(t *testing.T) {
	mgr := newTestMgr(t)
	var mu sync.Mutex
	var prompts []string
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			prompts = append(prompts, text)
			r := len(prompts) == 1 // the account refuses the pinned model; its own default works
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			if r {
				f.events <- core.Event{Type: core.EventError, Error: "The 'gpt-5.3-codex' model is not supported when using Codex with a ChatGPT account."}
				f.events <- core.Event{Type: core.EventTurnDone, Error: "Codex turn failed."}
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateError}
				return
			}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "hi there"}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})
	task, _ := mgr.CreateTaskWithOptions("c", core.HarnessCodex, t.TempDir(), "gpt-5.3-codex", "medium")
	if err := mgr.SendPrompt(task.ID, "hey"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		return s.LastAssistant == "hi there"
	})
	snap, _ := mgr.Snapshot(task.ID)
	note := lastTimelineText(mgr, task.ID, "system")
	if snap.Task.Model != "" || !strings.Contains(note, "gpt-5.3-codex") || !strings.Contains(note, "sent again") || !strings.Contains(note, "/model") {
		t.Fatalf("expected the model dropped and a clear note: model=%q note=%q", snap.Task.Model, note)
	}
	mu.Lock()
	n := len(prompts)
	mu.Unlock()
	if n != 2 {
		t.Fatalf("the message should be sent exactly twice (original + one retry), got %d", n)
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

func TestIsModelUnavailableError(t *testing.T) {
	for _, s := range []string{
		"The 'gpt-5.3-codex' model is not supported when using Codex with a ChatGPT account.",
		"There's an issue with the selected model (claude-opus-5-5). It may not exist or you may not have access to it.",
		"model_not_found: The model `o3` does not exist or you do not have access to it.",
	} {
		if !isModelUnavailableError(s) {
			t.Errorf("should match: %q", s)
		}
	}
	for _, s := range []string{"Overloaded: the model is busy, try again", "context window exceeded", "rate limit reached"} {
		if isModelUnavailableError(s) {
			t.Errorf("should not match: %q", s)
		}
	}
}
