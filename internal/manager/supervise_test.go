package manager

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

// supWorld is a claude session supervised by codex. Each harness records its prompts and does
// what the test tells it to.
type supWorld struct {
	t      *testing.T
	st     *store.Store
	mgr    *Manager
	worker core.Task

	mu       sync.Mutex
	works    []string
	checks   []string
	live     map[core.Harness]*fakeAdapter
	answered []core.InputDecision
}

func newSupWorld(t *testing.T) *supWorld {
	t.Helper()
	grace, wait, rounds, installed := superviseGrace, superviseBgWait, superviseRounds, discover.HarnessInstalledFn
	superviseGrace = 0
	discover.HarnessInstalledFn = func(core.Harness) bool { return true }
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = st.Close()
		superviseGrace, superviseBgWait, superviseRounds, discover.HarnessInstalledFn = grace, wait, rounds, installed
	})
	w := &supWorld{t: t, st: st}
	w.open()
	w.worker, err = w.mgr.CreateTask("worker", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *supWorld) open() {
	w.t.Helper()
	mgr, err := New(w.st, "")
	if err != nil {
		w.t.Fatal(err)
	}
	w.live = make(map[core.Harness]*fakeAdapter)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if h == core.HarnessClaude {
				w.works = append(w.works, text)
			} else {
				w.checks = append(w.checks, text)
			}
			w.live[h] = f
		}, func(_ *fakeAdapter, dec core.InputDecision) {
			w.mu.Lock()
			w.answered = append(w.answered, dec)
			w.mu.Unlock()
		})
		f.onCancel = func(f *fakeAdapter) { f.emit(core.Event{Type: core.EventTurnDone}) }
		return f, nil
	})
	mgr.RecoverInFlightWork()
	w.mgr = mgr
	w.t.Cleanup(mgr.Close)
}

func (w *supWorld) say(text string) {
	w.t.Helper()
	if err := w.mgr.SendPrompt(w.worker.ID, text); err != nil {
		w.t.Fatal(err)
	}
}

func (w *supWorld) supervise(req core.SuperviseRequest) {
	w.t.Helper()
	if err := w.mgr.Supervise(w.worker.ID, req); err != nil {
		w.t.Fatal(err)
	}
}

// prompted waits for a harness's nth prompt; the watchdog is ticked by hand to be quick.
func (w *supWorld) prompted(h core.Harness, n int) string {
	w.t.Helper()
	got := func() []string {
		w.mu.Lock()
		defer w.mu.Unlock()
		if h == core.HarnessClaude {
			return w.works
		}
		return w.checks
	}
	waitCond(w.t, 5*time.Second, func() bool { w.tick(); return len(got()) >= n }, string(h)+" to be prompted")
	return got()[n-1]
}

func (w *supWorld) tick() { w.mgr.reconcileQueuesOnce() }

// answers ends a harness's running turn with text.
func (w *supWorld) answers(h core.Harness, text string) {
	w.t.Helper()
	w.mu.Lock()
	f := w.live[h]
	w.mu.Unlock()
	f.emit(core.Event{Type: core.EventTextDelta, Text: text}, core.Event{Type: core.EventTurnDone})
}

func (w *supWorld) view() *core.Supervision {
	s, _ := w.mgr.Snapshot(w.worker.ID)
	return s.Supervision
}

func (w *supWorld) until(desc string, cond func(*core.Supervision) bool) {
	w.t.Helper()
	waitCond(w.t, 5*time.Second, func() bool { w.tick(); return cond(w.view()) }, desc)
}

func (w *supWorld) needsYou(note string) {
	w.t.Helper()
	w.until("needs you: "+note, func(s *core.Supervision) bool { return s.NeedsYou() && strings.Contains(s.Note, note) })
}

// posted waits for a message from the supervisor in the worker's chat.
func (w *supWorld) posted(status, body string) {
	w.t.Helper()
	waitCond(w.t, 5*time.Second, func() bool {
		s, _ := w.mgr.Snapshot(w.worker.ID)
		for _, it := range s.Timeline {
			from, text, ok := core.ParseAgentMessage(it.Text)
			if h, st, sup := core.ParseSupervisorLabel(from); ok && sup && h == core.HarnessCodex && st == status && strings.Contains(text, body) {
				return true
			}
		}
		return false
	}, "the supervisor's message: "+status)
}

// still checks that nobody is prompted any more.
func (w *supWorld) still() {
	w.t.Helper()
	count := func() int { w.mu.Lock(); defer w.mu.Unlock(); return len(w.works) + len(w.checks) }
	n := count()
	for range 8 {
		w.tick()
		time.Sleep(20 * time.Millisecond)
	}
	if got := count(); got != n {
		w.t.Fatalf("%d more prompts, want none", got-n)
	}
}

const codexH, claudeH = core.HarnessCodex, core.HarnessClaude

func TestSuperviseLoop(t *testing.T) {
	w := newSupWorld(t)
	w.supervise(core.SuperviseRequest{Model: "gpt-5.3-codex"})
	if s := w.view(); !s.On() || s.Harness != codexH || s.MaxRounds != 10 {
		t.Fatalf("supervision = %+v", s)
	}
	w.still() // nothing was asked for yet

	w.say("make the reader open large files")
	w.prompted(claudeH, 1)
	w.still() // never mid-turn
	w.answers(claudeH, "Large files open in parts.")

	p := w.prompted(codexH, 1)
	for _, want := range []string{"make the reader open large files", "Large files open in parts.", "check 1 of at most 10", w.worker.Cwd} {
		if !strings.Contains(p, want) {
			t.Fatalf("the check prompt lacks %q:\n%s", want, p)
		}
	}
	snap, _ := w.mgr.Snapshot(w.worker.ID)
	sup, _ := w.mgr.Snapshot(snap.Supervision.SupervisorID)
	if snap.Supervision.Phase != core.SuperviseChecking || snap.Supervision.Round != 1 || snap.NeedsReply {
		t.Fatalf("while checking: %+v", snap.Supervision)
	}
	if sup.Supervises != w.worker.ID || sup.Task.ParentTaskID != w.worker.ID || sup.Task.Model != "gpt-5.3-codex" {
		t.Fatalf("supervisor = %+v", sup.Task)
	}

	w.answers(codexH, "- no test for an empty file\nVERDICT: CONTINUE")
	back := w.prompted(claudeH, 2)
	from, body, ok := core.ParseAgentMessage(back)
	if !ok || from != "codex supervisor · round 1 of 10" || body != "- no test for an empty file" {
		t.Fatalf("sent back %q from %q", body, from)
	}
	if !strings.Contains(back, "can't approve anything for the user") {
		t.Fatalf("no word on what it may not approve: %q", back)
	}
	w.posted("round 1 of 10", "no test for an empty file")

	w.answers(claudeH, "Added it.")
	if p := w.prompted(codexH, 2); strings.Contains(p, "no test for an empty file") {
		t.Fatalf("the supervisor's own message was taken for the user's request:\n%s", p)
	}
	w.answers(codexH, "I ran the tests; all pass.\n\n**VERDICT: DONE**")
	w.posted("done after 2 rounds", "all pass")
	w.until("off", func(s *core.Supervision) bool { return !s.On() })
	w.still()

	snaps := w.mgr.SortedSnapshots()
	if len(snaps) != 2 {
		t.Fatalf("%d sessions, want the worker and one supervisor", len(snaps))
	}
}

func TestSuperviseChecksWhatIsAlreadyDone(t *testing.T) {
	w := newSupWorld(t)
	w.say("fix the bug")
	w.prompted(claudeH, 1)
	w.answers(claudeH, "Fixed.")
	waitCond(t, 5*time.Second, func() bool {
		s, _ := w.mgr.Snapshot(w.worker.ID)
		return s.LastAssistant == "Fixed." && s.Task.State == core.StateIdle
	}, "the answer")
	superviseRounds = 1
	w.supervise(core.SuperviseRequest{Instruction: "no crash on empty input"})
	p := w.prompted(codexH, 1)
	if !strings.Contains(p, "no crash on empty input") || !strings.Contains(p, "fix the bug") {
		t.Fatalf("check prompt:\n%s", p)
	}
	w.answers(codexH, "still crashes\nVERDICT: CONTINUE")
	w.posted("stopped at the round limit (1)", "still crashes") // nobody would check another turn
	w.still()
}

func TestSuperviseNeedsYou(t *testing.T) {
	w := newSupWorld(t)
	w.supervise(core.SuperviseRequest{})
	w.say("ship it")
	w.prompted(claudeH, 1)
	w.answers(claudeH, "Ready. Publish?")
	w.prompted(codexH, 1)
	w.answers(codexH, "All good.\nVERDICT: NEEDS_YOU — publish v1.2?")
	w.needsYou("publish v1.2?")
	w.posted("round 1 of 10", "All good.")
	if s, _ := w.mgr.Snapshot(w.worker.ID); !s.NeedsReply {
		t.Fatal("the session doesn't show that it waits for the user")
	}
	w.still()

	w.say("yes, and also update the docs") // carries on, with the rounds starting over
	w.prompted(claudeH, 2)
	w.answers(claudeH, "Done both.")
	if p := w.prompted(codexH, 2); !strings.Contains(p, "ship it") || !strings.Contains(p, "also update the docs") || !strings.Contains(p, "check 1 of") {
		t.Fatalf("check prompt:\n%s", p)
	}
}

func TestSuperviseUserSpeaksDuringACheck(t *testing.T) {
	w := newSupWorld(t)
	w.supervise(core.SuperviseRequest{})
	w.say("one")
	w.prompted(claudeH, 1)
	w.answers(claudeH, "did one")
	w.prompted(codexH, 1)
	w.say("no, two") // the fake supervisor ends its turn when cancelled
	w.prompted(claudeH, 2)
	if s := w.view(); s.Phase != core.SuperviseWaiting || s.Round != 0 {
		t.Fatalf("supervision = %+v", s)
	}
	w.still()
	w.answers(claudeH, "did two")
	if p := w.prompted(codexH, 2); !strings.Contains(p, "did two") {
		t.Fatalf("check prompt:\n%s", p)
	}
}

func TestSuperviseOffAndAgain(t *testing.T) {
	w := newSupWorld(t)
	w.supervise(core.SuperviseRequest{Instruction: "tidy"})
	w.say("go")
	w.prompted(claudeH, 1)
	w.answers(claudeH, "did it")
	w.prompted(codexH, 1)
	if err := w.mgr.StopSupervise(w.worker.ID); err != nil {
		t.Fatal(err)
	}
	if w.view().On() {
		t.Fatal("still on")
	}
	waitCond(t, 2*time.Second, func() bool {
		s, _ := w.mgr.Snapshot(w.worker.ID)
		return len(s.Timeline) > 0 && s.Timeline[len(s.Timeline)-1].Text == "supervision by codex turned off after 1 round"
	}, "the note")
	w.still()
	w.supervise(core.SuperviseRequest{Again: true})
	if s := w.view(); s.Instruction != "tidy" || s.MaxRounds != 10 || s.Harness != codexH {
		t.Fatalf("again = %+v", s)
	}
	w.prompted(codexH, 2)
	if n := len(w.mgr.SortedSnapshots()); n != 2 {
		t.Fatalf("%d sessions: the supervisor's session must be reused", n)
	}
}

func TestSuperviseNoSilentStall(t *testing.T) {
	start := func(t *testing.T) *supWorld {
		w := newSupWorld(t)
		w.supervise(core.SuperviseRequest{})
		w.say("go")
		w.prompted(claudeH, 1)
		w.answers(claudeH, "did it")
		w.prompted(codexH, 1)
		return w
	}
	t.Run("no verdict", func(t *testing.T) {
		w := start(t)
		w.answers(codexH, "looks fine to me")
		if p := w.prompted(codexH, 2); !strings.Contains(p, "no verdict line") {
			t.Fatalf("asked %q", p)
		}
		w.answers(codexH, "really, fine")
		w.needsYou("no clear verdict")
	})
	t.Run("the supervisor fails", func(t *testing.T) {
		w := start(t)
		w.live[codexH].emit(core.Event{Type: core.EventTurnDone, Error: "out of credit"})
		w.needsYou("codex couldn't check: out of credit")
	})
	t.Run("the user stops the check", func(t *testing.T) {
		w := start(t)
		_ = w.mgr.CancelTurn(w.view().SupervisorID)
		w.needsYou("the check was stopped")
	})
	t.Run("the supervisor is closed", func(t *testing.T) {
		w := start(t)
		_ = w.mgr.KillTask(w.view().SupervisorID)
		w.until("off", func(s *core.Supervision) bool { return !s.On() })
		w.still()
		w.supervise(core.SuperviseRequest{}) // starts a new one
		w.prompted(codexH, 2)
	})
	t.Run("the session's turn fails", func(t *testing.T) {
		w := newSupWorld(t)
		w.supervise(core.SuperviseRequest{})
		w.say("go")
		w.prompted(claudeH, 1)
		w.live[claudeH].emit(core.Event{Type: core.EventTurnDone, Error: "boom"})
		w.needsYou("the last turn failed")
	})
	t.Run("the user cancels the session's turn", func(t *testing.T) {
		w := newSupWorld(t)
		w.supervise(core.SuperviseRequest{})
		w.say("go")
		w.prompted(claudeH, 1)
		_ = w.mgr.CancelTurn(w.worker.ID)
		waitCond(t, 2*time.Second, func() bool { s, _ := w.mgr.Snapshot(w.worker.ID); return s.Task.State == core.StateIdle }, "the cancel")
		w.still()
		if s := w.view(); s.Phase != core.SuperviseWaiting {
			t.Fatalf("supervision = %+v", s)
		}
	})
	t.Run("a background command that never ends", func(t *testing.T) {
		w := newSupWorld(t)
		w.supervise(core.SuperviseRequest{})
		w.say("go")
		w.prompted(claudeH, 1)
		w.mgr.mu.Lock()
		w.mgr.tasks[w.worker.ID].bgTasks = []core.BgTaskInfo{{ID: "b", Command: "npm run dev"}}
		w.mgr.mu.Unlock()
		w.answers(claudeH, "server is up")
		w.until("waiting", func(s *core.Supervision) bool { return s.Note == "waiting for its background work" })
		superviseBgWait = 0
		if p := w.prompted(codexH, 1); !strings.Contains(p, "1 background command") {
			t.Fatalf("check prompt:\n%s", p)
		}
	})
}

// A supervisor is a session like any other: it may edit, and what dxh always asks the user
// about, it asks too, where the user is looking.
func TestSupervisorHasTheUsualPermissions(t *testing.T) {
	w := newSupWorld(t)
	w.supervise(core.SuperviseRequest{})
	w.say("go")
	w.prompted(claudeH, 1)
	w.answers(claudeH, "did it")
	w.prompted(codexH, 1)
	for i, c := range []struct {
		req  core.InputRequest
		want string
	}{
		{core.InputRequest{Title: "Approve file changes"}, "allow_once"},
		{core.InputRequest{Title: "Approve command", Details: "go test ./..."}, "allow_once"},
	} {
		c.req.ID, c.req.Kind = string(rune('a'+i)), core.InputKindPermission
		w.live[codexH].emit(core.Event{Type: core.EventInputRequest, InputReq: &c.req})
		waitCond(t, 2*time.Second, func() bool { w.mu.Lock(); defer w.mu.Unlock(); return len(w.answered) > i }, "an answer to "+c.req.Details)
		w.mu.Lock()
		got := w.answered[i]
		w.mu.Unlock()
		if got.Action != c.want || got.RequestID != c.req.ID {
			t.Errorf("%s %s: %+v, want %s", c.req.Title, c.req.Details, got, c.want)
		}
	}
	w.live[codexH].emit(core.Event{Type: core.EventInputRequest, InputReq: &core.InputRequest{ID: "q", Kind: core.InputKindPermission, Title: "Approve command", Details: "git push --force origin main"}})
	w.needsYou("codex asks:")
}

func TestSuperviseSurvivesARestart(t *testing.T) {
	for _, reload := range []bool{true, false} {
		w := newSupWorld(t)
		w.supervise(core.SuperviseRequest{})
		w.say("go")
		w.prompted(claudeH, 1)
		w.answers(claudeH, "did it")
		w.prompted(codexH, 1)
		w.mgr.SetResumeAfterRestart(reload)
		w.mgr.Close()
		w.mu.Lock()
		w.checks = nil
		w.mu.Unlock()
		w.open()
		if !reload {
			w.needsYou("dxh was stopped before the check")
			w.still()
			continue
		}
		if p := w.prompted(codexH, 1); !strings.Contains(p, "check 1 of at most 10") || !strings.Contains(p, "did it") {
			t.Fatalf("after a reload: %q", p)
		}
		w.answers(codexH, "ok\nVERDICT: DONE")
		w.posted("done after 1 round", "ok")
		w.still()
	}
}

func TestSuperviseRefusals(t *testing.T) {
	w := newSupWorld(t)
	if err := w.mgr.Supervise("nope", core.SuperviseRequest{}); err == nil {
		t.Error("supervised a session that doesn't exist")
	}
	if err := w.mgr.Supervise(w.worker.ID, core.SuperviseRequest{Harness: "vim"}); err == nil {
		t.Error("vim supervises")
	}
	w.supervise(core.SuperviseRequest{Harness: claudeH})
	if s := w.view(); s.Harness != claudeH {
		t.Errorf("the same agent can supervise too: %+v", s)
	}
	discover.HarnessInstalledFn = func(h core.Harness) bool { return h != codexH }
	if err := w.mgr.Supervise(w.worker.ID, core.SuperviseRequest{Harness: codexH}); err == nil || !strings.Contains(err.Error(), "isn't installed") {
		t.Errorf("err = %v", err)
	}
}

func TestParseVerdict(t *testing.T) {
	for _, c := range []struct {
		texts                 []string
		verdict, reason, body string
	}{
		{[]string{"fix a\nVERDICT: CONTINUE"}, "continue", "", "fix a"},
		{[]string{"ok\n\n`VERDICT: DONE`\n"}, "done", "", "ok"},
		{[]string{"ok\n**Verdict: needs you** — publish?"}, "needs_you", "publish?", "ok"},
		{[]string{"ok\nVERDICT: NEEDS_YOU: which one?"}, "needs_you", "which one?", "ok"},
		{[]string{"Reading the diff", "VERDICT: DONE"}, "done", "", "Reading the diff"},
		{[]string{"VERDICT: CONTINUE"}, "continue", "", "Not done yet: carry on."},
		{[]string{"it said\nVERDICT: DONE\na\nb\nc\nd"}, "", "", "it said\nVERDICT: DONE\na\nb\nc\nd"}, // a quote
		{[]string{"the verdict is done"}, "", "", "the verdict is done"},
		{nil, "", "", ""},
	} {
		v, r, b := parseVerdict(c.texts)
		if v != c.verdict || r != c.reason || b != c.body {
			t.Errorf("%q: %q %q %q", c.texts, v, r, b)
		}
	}
}
