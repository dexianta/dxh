package manager

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

// A model picked with /model holds until a turn actually runs: the transcript only records the
// model of past replies, and Claude appends bookkeeping rows (cost-state, last-prompt) when a
// process exits or resumes. Those must not drag the session back to the old model.
func TestChosenModelSurvivesTranscriptBookkeeping(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer mgr.Close()

	tr := filepath.Join(t.TempDir(), "sess-m.jsonl")
	mod := time.Now().Add(-time.Hour)
	body := `{"type":"user","uuid":"u1","timestamp":"2026-12-01T10:00:00Z","message":{"role":"user","content":"hello"}}` + "\n" +
		`{"type":"assistant","uuid":"a1","timestamp":"2026-12-01T10:00:05Z","message":{"role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"hi there"}]}}` + "\n"
	write := func() {
		t.Helper()
		mod = mod.Add(time.Minute)
		if err := os.WriteFile(tr, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(tr, mod, mod)
	}
	write()
	task, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness: core.HarnessClaude, SessionID: "sess-m", Cwd: t.TempDir(), Transcript: tr,
	}, "")
	if err != nil {
		t.Fatalf("ImportSession: %v", err)
	}
	mgr.pollExternalOnce()
	model := func() (string, string) {
		snap, _ := mgr.Snapshot(task.ID)
		return snap.Task.Model, snap.Task.Effort
	}
	if m, _ := model(); m != "claude-opus-5-5" {
		t.Fatalf("imported model = %q", m)
	}

	if err := mgr.SetTaskModelEffort(task.ID, "claude-fable-5-2", "xhigh"); err != nil {
		t.Fatalf("SetTaskModelEffort: %v", err)
	}
	wantM, wantE := model()
	t.Logf("chosen: %q %q", wantM, wantE)

	body += `{"type":"last-prompt","lastPrompt":"hello","sessionId":"sess-m"}` + "\n" +
		`{"type":"cost-state","sessionId":"sess-m"}` + "\n"
	write()
	mgr.pollExternalOnce()
	if m, e := model(); m != wantM || e != wantE {
		t.Fatalf("bookkeeping rows reverted the session to %q %q (chose %q %q)", m, e, wantM, wantE)
	}

	// Another dxh window on the same session runs a turn on its old model before this one sends:
	// the model picked here still holds, since it hasn't been launched yet.
	body += `{"type":"user","uuid":"u2","timestamp":"2026-12-01T10:02:00Z","message":{"role":"user","content":"from the other window"}}` + "\n" +
		`{"type":"assistant","uuid":"a2","timestamp":"2026-12-01T10:02:05Z","message":{"role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"answered on opus"}]}}` + "\n"
	write()
	mgr.pollExternalOnce()
	if m, e := model(); m != wantM || e != wantE {
		t.Fatalf("the other window's reply overrode a model not yet launched: %q %q", m, e)
	}
	// An API error row names no real model.
	body += `{"type":"assistant","uuid":"a2x","timestamp":"2026-12-01T10:02:06Z","message":{"role":"assistant","model":"<synthetic>","content":[{"type":"text","text":"API Error"}]}}` + "\n"
	write()
	if r := discover.ProbeLastReply(core.HarnessClaude, tr); r.Model != "claude-opus-5-5" || r.ID != "a2" {
		t.Fatalf("ProbeLastReply = %+v, want the opus reply a2 (synthetic rows skipped)", r)
	}

	// Restarted (or /reload) before sending: still pending, still the model picked.
	flushPersist(mgr)
	mgr.Close()
	mgr2, err := New(st, "")
	if err != nil {
		t.Fatalf("New again: %v", err)
	}
	defer mgr2.Close()
	mgr2.mu.Lock()
	mgr2.tasks[task.ID].transcriptPath = tr // where a real restart finds it, under ~/.claude
	mgr2.mu.Unlock()
	model2 := func() core.Task {
		snap, _ := mgr2.Snapshot(task.ID)
		return snap.Task
	}
	mgr2.pollExternalOnce()
	if got := model2(); got.Model != wantM || got.Effort != wantE || !got.ModelPending {
		t.Fatalf("after a restart: %q %q pending=%v", got.Model, got.Effort, got.ModelPending)
	}

	// Sending launches Claude with it (it reports the model, not the effort): no longer pending,
	// and the effort stays.
	mgr2.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventSessionReady, SessionID: "sess-m", Model: "claude-fable-5-2"}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})
	if err := mgr2.SendPrompt(task.ID, "go on"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := mgr2.Snapshot(task.ID)
		return s.Live && s.Task.State == core.StateIdle && !s.Task.ModelPending
	})
	if got := model2(); got.Model != wantM || got.Effort != wantE {
		t.Fatalf("launching wiped the choice: %q %q", got.Model, got.Effort)
	}
	body += `{"type":"user","uuid":"u3","timestamp":"2026-12-01T10:03:00Z","message":{"role":"user","content":"go on"}}` + "\n" +
		`{"type":"assistant","uuid":"a3","timestamp":"2026-12-01T10:03:05Z","message":{"role":"assistant","model":"claude-fable-5-2","content":[{"type":"text","text":"on fable"}]}}` + "\n"
	write()

	mgr2.pollExternalOnce() // its own reply, just written: nothing moves and Claude stays attached
	if got := model2(); got.Model != wantM || got.Effort != wantE {
		t.Fatalf("its own reply moved the model: %q %q", got.Model, got.Effort)
	}
	if s, _ := mgr2.Snapshot(task.ID); !s.Live {
		t.Fatalf("its own reply detached its Claude")
	}

	// A while later the other window runs a turn on opus. This window follows it, as it always
	// has for turns run elsewhere, and detaches its idle Claude to relaunch on that model.
	mgr2.mu.Lock()
	mt := mgr2.tasks[task.ID]
	mt.lastLocalTurnAt = mod.Add(-time.Hour)
	mt.lastAdapterEventAt = mod.Add(-time.Hour)
	mgr2.mu.Unlock()
	body += `{"type":"user","uuid":"u4","timestamp":"2026-12-01T10:04:00Z","message":{"role":"user","content":"other window again"}}` + "\n" +
		`{"type":"assistant","uuid":"a4","timestamp":"2026-12-01T10:04:05Z","message":{"role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"opus again"}]}}` + "\n"
	write()
	mgr2.pollExternalOnce()
	if got := model2(); got.Model != "claude-opus-5-5" {
		t.Fatalf("a turn run elsewhere on opus wasn't followed: %q %q", got.Model, got.Effort)
	}
	if s, _ := mgr2.Snapshot(task.ID); s.Live {
		t.Fatalf("the idle Claude wasn't detached to relaunch on the other window's model")
	}
}

// A model picked mid-turn waits for the turn to end; the process already running keeps
// reporting the old model meanwhile, and that mustn't undo the pick. The next prompt runs on a
// fresh process launched with it.
func TestModelPickedMidTurnSurvivesTheOldProcess(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(mgr.Close)
	var (
		fmu      sync.Mutex
		launched []*fakeAdapter
	)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			fmu.Lock()
			n := len(launched)
			fmu.Unlock()
			model := "claude-opus-5-5"
			if n > 1 {
				model = "claude-fable-5-2"
			}
			f.events <- core.Event{Type: core.EventSessionReady, SessionID: "native-claude", Model: model}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			if core.StripTopicsPromptPrefix(text) != "long" {
				f.events <- core.Event{Type: core.EventTurnDone}
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
			}
		}, nil)
		fmu.Lock()
		launched = append(launched, f)
		fmu.Unlock()
		return f, nil
	})
	task, err := mgr.CreateTaskWithOptions("m", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "long"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		return s.Live && s.Task.State == core.StateRunning
	})
	if err := mgr.SetTaskModelEffort(task.ID, "claude-fable-5-2", "xhigh"); err != nil {
		t.Fatalf("SetTaskModelEffort: %v", err)
	}
	fmu.Lock()
	old := launched[0]
	fmu.Unlock()
	old.events <- core.Event{Type: core.EventSessionReady, SessionID: "native-claude", Model: "claude-opus-5-5"}
	old.events <- core.Event{Type: core.EventTurnDone}
	old.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		return s.Task.State == core.StateIdle
	})
	if s, _ := mgr.Snapshot(task.ID); s.Task.Model != "claude-fable-5-2" || s.Task.Effort != "xhigh" || !s.Task.ModelPending {
		t.Fatalf("the old process undid the pick: %q %q pending=%v", s.Task.Model, s.Task.Effort, s.Task.ModelPending)
	}

	if err := mgr.SendPrompt(task.ID, "next"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		fmu.Lock()
		defer fmu.Unlock()
		return len(launched) == 2 && s.Task.State == core.StateIdle && !s.Task.ModelPending
	})
	if s, _ := mgr.Snapshot(task.ID); s.Task.Model != "claude-fable-5-2" || s.Task.Effort != "xhigh" {
		t.Fatalf("after relaunching with the pick: %q %q", s.Task.Model, s.Task.Effort)
	}
}
