package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

// msgWorld is a lead (claude) that hands work to a worker (agy, or codex) whose harness does
// nothing until the test says so.
type msgWorld struct {
	t            *testing.T
	st           *store.Store
	mgr          *Manager
	lead, worker core.Task

	mu     sync.Mutex
	leads  []string // prompts the lead's harness got
	works  []string // prompts the worker's harness got
	live   *fakeAdapter
	launch chan struct{} // closed = the worker's harness may start
}

type slowStart struct {
	*fakeAdapter
	gate chan struct{}
}

func (s slowStart) Start(ctx context.Context, o adapter.StartOptions) (string, error) {
	select {
	case <-s.gate:
		return s.fakeAdapter.Start(ctx, o)
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func newMsgWorld(t *testing.T) *msgWorld {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	w := &msgWorld{t: t, st: st, launch: make(chan struct{})}
	close(w.launch)
	w.start()
	dir := t.TempDir()
	w.lead, _ = w.mgr.CreateTask("lead", core.HarnessClaude, dir)
	w.worker, _ = w.mgr.CreateTask("worker", core.HarnessAgy, dir)
	return w
}

// start opens a manager on the world's database, as the process that owns it.
func (w *msgWorld) start() {
	w.t.Helper()
	mgr, err := New(w.st, "")
	if err != nil {
		w.t.Fatal(err)
	}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		if h == core.HarnessClaude {
			return newFakeAdapter(h, func(f *fakeAdapter, text string) {
				w.mu.Lock()
				w.leads = append(w.leads, text)
				w.mu.Unlock()
				f.emit(core.Event{Type: core.EventTextDelta, Text: "noted"}, core.Event{Type: core.EventTurnDone})
			}, nil), nil
		}
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			w.mu.Lock()
			w.works = append(w.works, text)
			w.live = f
			w.mu.Unlock()
		}, nil)
		w.mu.Lock()
		gate := w.launch
		w.mu.Unlock()
		return slowStart{f, gate}, nil
	})
	mgr.RecoverInFlightWork()
	w.mgr = mgr
	w.t.Cleanup(mgr.Close)
}

func (w *msgWorld) send(text string) {
	w.t.Helper()
	if _, _, err := w.mgr.SendAgentMessageWithSender(context.Background(), w.lead.ID, "", w.worker.ID, text, false); err != nil {
		w.t.Fatal(err)
	}
}

func (w *msgWorld) worked(n int) *fakeAdapter {
	w.t.Helper()
	waitCond(w.t, 5*time.Second, func() bool { w.mu.Lock(); defer w.mu.Unlock(); return len(w.works) >= n }, "the worker to be prompted")
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.live
}

func (w *msgWorld) wrote(text string) {
	w.t.Helper()
	w.worked(1).emit(core.Event{Type: core.EventTextDelta, Text: text})
	waitCond(w.t, 2*time.Second, func() bool {
		s, _ := w.mgr.Snapshot(w.worker.ID)
		return len(s.Timeline) > 0 && strings.Contains(s.Timeline[len(s.Timeline)-1].Text, text)
	}, "the worker's text")
}

// heard waits for the lead's nth message and returns its body.
func (w *msgWorld) heard(n int) string {
	w.t.Helper()
	waitCond(w.t, 8*time.Second, func() bool { w.mu.Lock(); defer w.mu.Unlock(); return len(w.leads) >= n }, "the lead to hear back")
	w.mu.Lock()
	defer w.mu.Unlock()
	from, body, isReply, ok := core.ParseAgentMessageDetailed(w.leads[n-1])
	if !ok || !isReply || from != "worker" {
		w.t.Fatalf("not a reply from the worker: %q", w.leads[n-1])
	}
	return body
}

// quiet checks that the lead heard exactly n messages and nothing is left open.
func (w *msgWorld) quiet(n int) {
	w.t.Helper()
	time.Sleep(150 * time.Millisecond)
	w.mgr.tendDeliveries(time.Now())
	time.Sleep(50 * time.Millisecond)
	w.mu.Lock()
	got := append([]string(nil), w.leads...)
	w.mu.Unlock()
	if len(got) != n {
		w.t.Fatalf("lead heard %d messages, want %d: %q", len(got), n, got)
	}
	w.mgr.mu.RLock()
	defer w.mgr.mu.RUnlock()
	if len(w.mgr.deliveries) != 0 {
		w.t.Fatalf("%d deliveries left open", len(w.mgr.deliveries))
	}
}

func TestThreadArchiveReroutesUndeliveredReply(t *testing.T) {
	for _, restart := range []bool{false, true} {
		name := "live outbox"
		if restart {
			name = "restart with earlier journal"
		}
		t.Run(name, func(t *testing.T) {
			w := newMsgWorld(t)
			fresh, err := w.mgr.CreateTask("fresh thread", core.HarnessClaude, w.lead.Cwd)
			if err != nil {
				t.Fatal(err)
			}
			old, _ := w.mgr.Snapshot(w.lead.ID)
			release := w.mgr.HoldHQReplies(w.lead.ID)
			releaseFresh := w.mgr.HoldHQReplies(fresh.ID)
			w.mgr.mu.Lock()
			w.mgr.postReplyLocked(w.worker, w.lead.ID, "finished during rollover")
			journal := w.mgr.savedMessagesLocked(true)
			w.mgr.mu.Unlock()
			w.mgr.flushOutbox()

			archived, err := w.mgr.ArchiveHQRoot(w.lead.ID, fresh.ID, old.TimelineRev+1)
			if err != nil || archived {
				t.Fatalf("archived changed HQ: %v, %v", archived, err)
			}
			w.mgr.mu.RLock()
			after := w.mgr.savedMessagesLocked(true)
			w.mgr.mu.RUnlock()
			if after != journal || w.mgr.Setting(hqReplySuccessorPrefix+w.lead.ID) != "" {
				t.Fatalf("failed rollover changed reply routing: %s", after)
			}

			archived, err = w.mgr.ArchiveHQRoot(w.lead.ID, fresh.ID, old.TimelineRev)
			if err != nil || !archived {
				t.Fatalf("archive HQ: %v, %v", archived, err)
			}
			if restart {
				w.mgr.Close()
				if err := w.st.SetSetting(agentMessagesSettingKey, journal); err != nil {
					t.Fatal(err)
				}
				w.start()
			}
			release()
			releaseFresh()
			w.mgr.flushOutbox()
			if got := w.heard(1); got != "finished during rollover" {
				t.Fatal(got)
			}
			s, ok := w.mgr.Snapshot(fresh.ID)
			if !ok || s.LastUser != "[Reply from worker]: finished during rollover" {
				t.Fatalf("fresh HQ did not receive reply: %q", s.LastUser)
			}
			w.mu.Lock()
			first := w.leads[0]
			w.mu.Unlock()
			if !strings.HasPrefix(first, core.TopicsInstructions) {
				t.Fatal(first)
			}
			waitCond(t, 2*time.Second, func() bool {
				s, _ := w.mgr.Snapshot(fresh.ID)
				return s.Task.State == core.StateIdle
			}, "the fresh HQ to finish handling the reply")
			if err := w.mgr.SendPrompt(fresh.ID, "review the results"); err != nil {
				t.Fatal(err)
			}
			waitCond(t, 2*time.Second, func() bool {
				w.mu.Lock()
				defer w.mu.Unlock()
				return len(w.leads) >= 2
			}, "the first user turn to reach the fresh HQ")
			w.quiet(2)
			w.mu.Lock()
			prompt := w.leads[1]
			w.mu.Unlock()
			if prompt != "review the results" {
				t.Fatal(prompt)
			}
		})
	}
}

func TestTopicsNudgeOnNewTopLevelSessions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	w := newMsgWorld(t)
	ctx := context.Background()
	capture := func(id, text string) string {
		t.Helper()
		w.mu.Lock()
		count := len(w.leads)
		w.mu.Unlock()
		if err := w.mgr.SendPrompt(id, text); err != nil {
			t.Fatal(err)
		}
		waitCond(t, 3*time.Second, func() bool {
			snap, _ := w.mgr.Snapshot(id)
			return snap.Task.State == core.StateIdle && snap.LastUser == core.StripTopicsPromptPrefix(text)
		}, "the turn to finish")
		w.mu.Lock()
		defer w.mu.Unlock()
		if len(w.leads) != count+1 {
			t.Fatal(w.leads)
		}
		return w.leads[count]
	}
	if got := capture(w.lead.ID, "quick question"); got != core.TopicsInstructions+"quick question" {
		t.Fatal(got)
	}
	dir := w.lead.Cwd
	title := "Check & <verify>"
	for i, status := range []core.HQTopicStatus{
		core.HQTopicBlocked, core.HQTopicActive, core.HQTopicActive, core.HQTopicActive,
		core.HQTopicActive, core.HQTopicActive, core.HQTopicActive, core.HQTopicActive,
		core.HQTopicActive, core.HQTopicParked, core.HQTopicDone,
	} {
		if _, err := w.mgr.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: dir, Slug: fmt.Sprintf("topic-%02d", i), Title: &title, Status: &status}); err != nil {
			t.Fatal(err)
		}
	}
	root, err := w.mgr.SpawnSession(SpawnRequest{Harness: core.HarnessClaude, Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	got := capture(root.ID, core.TopicsPromptPrefix("stale index")+"continue the project")
	if strings.Count(got, "\n- [") != 8 || !strings.Contains(got, "<PROJECT_TOPICS>\nProject Topics\n- [blocked] topic-00") ||
		!strings.Contains(got, "Check &amp; &lt;verify&gt;") || !strings.Contains(got, "[active] topic-08") ||
		strings.Contains(got, "[active] topic-01") || strings.Contains(got, "[parked]") || strings.Contains(got, "stale index") ||
		!strings.Contains(got, "Done: 1\nRun dxh topics search &lt;query&gt; to find older work.") {
		t.Fatal(got)
	}
	if got := capture(root.ID, "follow up"); got != "follow up" {
		t.Fatal(got)
	}
	child, err := w.mgr.SpawnSession(SpawnRequest{Harness: core.HarnessClaude, ParentTaskID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got := capture(child.ID, "worker instructions"); got != "worker instructions" {
		t.Fatal(got)
	}
	imported, err := w.mgr.ImportSession(ctx, discover.Session{Harness: core.HarnessClaude, SessionID: "native-existing", Cwd: dir}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := capture(imported.ID, "resume native conversation"); got != "resume native conversation" {
		t.Fatal(got)
	}
}

func shortGrace(t *testing.T) {
	bg, user := bgReplyGrace, needsUserGrace
	bgReplyGrace, needsUserGrace = 20*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { bgReplyGrace, needsUserGrace = bg, user })
}

// However a worker's turn ends, the session that asked hears it, once, with what the worker
// had written; and what the worker does next is not sent to it.
func TestAsyncSenderHearsEveryEnding(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(w *msgWorld, f *fakeAdapter)
		want string
	}{
		{"finished without text", func(w *msgWorld, f *fakeAdapter) {
			f.emit(core.Event{Type: core.EventTurnDone})
		}, "Finished without writing a reply"},
		{"failed", func(w *msgWorld, f *fakeAdapter) {
			f.emit(core.Event{Type: core.EventTurnDone, Error: "rate limited"})
		}, "Error: rate limited"},
		{"cancelled", func(w *msgWorld, f *fakeAdapter) {
			_ = w.mgr.CancelTurn(w.worker.ID)
			f.emit(core.Event{Type: core.EventTurnDone})
		}, "the user cancelled this turn"},
		{"cancelled by force", func(w *msgWorld, f *fakeAdapter) {
			w.mgr.mu.Lock()
			w.mgr.tasks[w.worker.ID].cancelRequestedAt = time.Now().Add(-time.Minute)
			w.mgr.mu.Unlock()
			_ = w.mgr.CancelTurn(w.worker.ID)
		}, "the user cancelled this turn"},
		{"cancelled by the watchdog", func(w *msgWorld, f *fakeAdapter) {
			w.mgr.mu.Lock()
			w.mgr.tasks[w.worker.ID].cancelRequestedAt = time.Now().Add(-time.Hour)
			w.mgr.mu.Unlock()
			w.mgr.reconcileQueuesOnce()
		}, "the user cancelled this turn"},
		{"closed", func(w *msgWorld, f *fakeAdapter) {
			_ = w.mgr.KillTask(w.worker.ID)
		}, "this session was closed"},
		{"exited", func(w *msgWorld, f *fakeAdapter) {
			_ = f.Close()
		}, "its agent process exited"},
		{"compacted", func(w *msgWorld, f *fakeAdapter) {
			_ = w.mgr.CompactTask(w.worker.ID, "")
		}, "compacted this session"},
		{"opened natively", func(w *msgWorld, f *fakeAdapter) {
			_, _, _, _ = w.mgr.DetachForNative(w.worker.ID)
		}, "in its own CLI"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newMsgWorld(t)
			w.send("audit it")
			f := w.worked(1)
			partial := tc.name != "finished without text"
			if partial {
				w.wrote("half an audit")
			}
			tc.end(w, f)
			got := w.heard(1)
			if !strings.Contains(got, tc.want) || strings.Contains(got, "half an audit") != partial {
				t.Fatalf("heard %q, want %q with the partial text: %v", got, tc.want, partial)
			}
			if tc.name != "closed" {
				// An unrelated turn afterwards is nobody else's business.
				_ = w.mgr.SendPrompt(w.worker.ID, "something private")
				w.worked(2).emit(core.Event{Type: core.EventTextDelta, Text: "secret"}, core.Event{Type: core.EventTurnDone})
			}
			w.quiet(1)
		})
	}
}

func TestSenderHearsOfCancelledLaunchAndQueue(t *testing.T) {
	w := newMsgWorld(t)
	gate := make(chan struct{})
	w.mu.Lock()
	w.launch = gate
	w.mu.Unlock()
	w.send("first")
	w.send("second") // queues behind the launch
	waitCond(t, 2*time.Second, func() bool { s, _ := w.mgr.Snapshot(w.worker.ID); return len(s.QueuedPrompts) == 1 }, "the queue")
	if err := w.mgr.CancelTurn(w.worker.ID); err != nil {
		t.Fatal(err)
	}
	if got := w.heard(1); !strings.Contains(got, "cancelled this turn") {
		t.Fatalf("launch cancelled: heard %q", got)
	}
	w.mgr.ClearQueuedPrompts(w.worker.ID)
	if got := w.heard(2); !strings.Contains(got, "removed your message") {
		t.Fatalf("queue cleared: heard %q", got)
	}
	close(gate)
	w.quiet(2)
}

// A sync sender is released with the reason instead of hanging, also on a forced cancel.
func TestSyncSenderReleasedOnForcedCancel(t *testing.T) {
	w := newMsgWorld(t)
	errc := make(chan error, 1)
	go func() {
		_, _, err := w.mgr.SendAgentMessageWithSender(context.Background(), w.lead.ID, "", w.worker.ID, "audit", true)
		errc <- err
	}()
	w.wrote("half an audit")
	w.mgr.mu.Lock()
	w.mgr.tasks[w.worker.ID].cancelRequestedAt = time.Now().Add(-time.Minute)
	w.mgr.mu.Unlock()
	_ = w.mgr.CancelTurn(w.worker.ID)
	select {
	case err := <-errc:
		if err == nil || !strings.Contains(err.Error(), "cancelled this turn") || !strings.Contains(err.Error(), "half an audit") {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the sync sender still hangs")
	}
	w.quiet(0)
}

// A worker that sent word itself and then finished isn't reported twice; one that then
// failed is.
func TestInterimReplyDoesNotHideAFailure(t *testing.T) {
	w := newMsgWorld(t)
	say := func() {
		if _, _, err := w.mgr.SendAgentMessageWithSender(context.Background(), w.worker.ID, "", w.lead.ID, "on it", false); err != nil {
			t.Fatal(err)
		}
	}
	w.send("audit")
	f := w.worked(1)
	say()
	w.heard(1)
	f.emit(core.Event{Type: core.EventTextDelta, Text: "told lead"}, core.Event{Type: core.EventTurnDone})
	w.quiet(1)

	w.send("audit again")
	w.worked(2)
	say()
	w.heard(2)
	f.emit(core.Event{Type: core.EventTurnDone, Error: "boom"})
	if got := w.heard(3); !strings.Contains(got, "boom") {
		t.Fatalf("heard %q", got)
	}
	w.quiet(3)
}

// A worker stuck on the user says so once, to async and sync senders alike, and the result
// still follows.
func TestSenderToldWhenWorkerNeedsTheUser(t *testing.T) {
	for _, wait := range []bool{false, true} {
		w := newMsgWorld(t)
		shortGrace(t)
		type res struct {
			reply string
			err   error
		}
		got := make(chan res, 1)
		go func() {
			_, reply, err := w.mgr.SendAgentMessageWithSender(context.Background(), w.lead.ID, "", w.worker.ID, "deploy", wait)
			got <- res{reply, err}
		}()
		f := w.worked(1)
		f.emit(core.Event{Type: core.EventInputRequest, InputReq: &core.InputRequest{ID: "q", Kind: core.InputKindQuestion, Title: "Which region?"}})
		heard := 0
		if wait {
			r := <-got
			if r.err != nil || !strings.Contains(r.reply, "Which region?") {
				t.Fatalf("sync sender got %+v", r)
			}
		} else {
			heard = 1
			if b := w.heard(1); !strings.Contains(b, "Which region?") || !strings.Contains(b, "Not finished yet") {
				t.Fatalf("heard %q", b)
			}
		}
		time.Sleep(60 * time.Millisecond)
		w.mgr.tendDeliveries(time.Now()) // no nagging
		f.emit(core.Event{Type: core.EventInputCancelled, InputReq: &core.InputRequest{ID: "q"}},
			core.Event{Type: core.EventTextDelta, Text: "deployed"}, core.Event{Type: core.EventTurnDone})
		if b := w.heard(heard + 1); b != "deployed" {
			t.Fatalf("result = %q", b)
		}
		w.quiet(heard + 1)
	}
}

// A caller that hung up just as the answer came in gets it as a message.
func TestReplyAfterCallerHungUp(t *testing.T) {
	w := newMsgWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, _, err := w.mgr.SendAgentMessageWithSender(ctx, w.lead.ID, "", w.worker.ID, "audit", true)
		errc <- err
	}()
	w.worked(1)
	w.mgr.mu.Lock() // the hang-up is seen first, and the answer is in by then
	w.mgr.tasks[w.worker.ID].appendTimelineLocked(TimelineItem{Kind: "assistant", Text: "all good", Timestamp: time.Now()})
	cancel()
	w.mgr.settleTurnLocked(w.mgr.tasks[w.worker.ID], finished)
	w.mgr.mu.Unlock()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if got := w.heard(1); got != "all good" {
		t.Fatalf("heard %q", got)
	}
	w.quiet(1)
}

// When a refused model is replaced and the message goes out again, the sender gets the answer
// to that, not the refusal.
func TestModelFallbackKeepsTheRequestOpen(t *testing.T) {
	orig := fallbackModelFor
	fallbackModelFor = func(context.Context, core.Harness, string) (string, string, bool) { return "good", "", true }
	t.Cleanup(func() { fallbackModelFor = orig })
	w := newMsgWorld(t)
	w.mgr.mu.Lock()
	w.mgr.tasks[w.worker.ID].task.Model = "bad-model"
	w.mgr.mu.Unlock()
	w.send("audit")
	w.worked(1).emit(core.Event{Type: core.EventTurnDone, Error: "The model bad-model is not supported"})
	w.worked(2).emit(core.Event{Type: core.EventTextDelta, Text: "audited"}, core.Event{Type: core.EventTurnDone})
	if got := w.heard(1); got != "audited" {
		t.Fatalf("heard %q", got)
	}
	w.quiet(1)
}

func (w *msgWorld) resume() {
	w.t.Helper()
	if _, _, err := w.mgr.ResumeAfterReload(); err != nil {
		w.t.Fatal(err)
	}
}

// Across a reload, the worker's turn is picked back up and its result still reaches the
// sender; a message queued behind it is delivered and answered too.
func TestOpenRequestsSurviveAReload(t *testing.T) {
	w := newMsgWorld(t)
	w.send("audit")
	w.wrote("started;")
	w.send("then lint")
	w.mgr.SetResumeAfterRestart(true)
	w.mgr.Close()

	w.start()
	w.mgr.tendDeliveries(time.Now()) // the queued one must not overtake the pickup
	time.Sleep(50 * time.Millisecond)
	w.resume()
	f := w.worked(2)
	w.mu.Lock()
	if !strings.HasPrefix(w.works[1], resumePromptHeader) {
		t.Fatalf("the worker was not told to carry on first: %q", w.works[1])
	}
	w.mu.Unlock()
	w.mgr.tendDeliveries(time.Now())
	waitCond(t, 5*time.Second, func() bool { s, _ := w.mgr.Snapshot(w.worker.ID); return len(s.QueuedPrompts) == 1 }, "the second request to queue")
	f.emit(core.Event{Type: core.EventTextDelta, Text: "audited"}, core.Event{Type: core.EventTurnDone})
	if got := w.heard(1); !strings.Contains(got, "audited") {
		t.Fatalf("heard %q", got)
	}
	w.worked(3).emit(core.Event{Type: core.EventTextDelta, Text: "linted"}, core.Event{Type: core.EventTurnDone})
	if got := w.heard(2); got != "linted" {
		t.Fatalf("heard %q", got)
	}
	w.quiet(2)
	waitCond(t, 2*time.Second, func() bool { v, _ := w.st.GetSetting(agentMessagesSettingKey); return v == "" }, "the saved messages to clear")
}

// A message whose worker was still starting is sent again as it was, without a bogus
// "your turn was interrupted".
func TestRequestToAStartingWorkerSurvivesACrash(t *testing.T) {
	w := newMsgWorld(t)
	gate := make(chan struct{})
	w.mu.Lock()
	w.launch = gate
	w.mu.Unlock()
	w.send("audit")
	waitCond(t, 2*time.Second, func() bool { v, _ := w.st.GetSetting(agentMessagesSettingKey); return strings.Contains(v, "audit") }, "the message to be saved")
	saved, _ := w.st.GetSetting(agentMessagesSettingKey)
	journal, _ := w.st.GetSetting(inflightWorkSettingKey)
	// The start must not finish before dxh is gone: its session would be saved, which the
	// crash replayed below never got to.
	w.mgr.Close()
	close(gate)
	w.mu.Lock()
	w.works = nil
	w.mu.Unlock()
	_ = w.st.SetSetting(agentMessagesSettingKey, saved) // as a crash leaves it
	_ = w.st.SetSetting(inflightWorkSettingKey, journal)
	_ = w.st.SetSetting(interruptedWorkSettingKey, "")

	w.start()
	w.resume()
	w.mgr.tendDeliveries(time.Now())
	f := w.worked(1)
	w.mu.Lock()
	first := w.works[0]
	w.mu.Unlock()
	if !strings.Contains(first, "[Message from lead]: audit") {
		t.Fatalf("the worker was sent %q", first)
	}
	f.emit(core.Event{Type: core.EventTextDelta, Text: "audited"}, core.Event{Type: core.EventTurnDone})
	if got := w.heard(1); got != "audited" {
		t.Fatalf("heard %q", got)
	}
	w.quiet(1)
}

// After a deliberate stop nothing wakes up by itself: what the sender has to hear waits in
// its queue for the user.
func TestDeliberateStopHoldsMessagesForTheUser(t *testing.T) {
	w := newMsgWorld(t)
	w.send("audit")
	w.wrote("half an audit")
	w.mgr.Close()

	w.start()
	w.mgr.reconcileQueuesOnce()
	time.Sleep(100 * time.Millisecond)
	s, _ := w.mgr.Snapshot(w.lead.ID)
	if len(s.QueuedPrompts) != 1 || !s.QueuePaused || len(w.leads) != 0 {
		t.Fatalf("want one message held for the user, got %d (paused %v), lead prompts %q", len(s.QueuedPrompts), s.QueuePaused, w.leads)
	}
	if err := w.mgr.SendQueuedNow(w.lead.ID); err != nil {
		t.Fatal(err)
	}
	if got := w.heard(1); !strings.Contains(got, "dxh stopped before this turn finished") || !strings.Contains(got, "half an audit") {
		t.Fatalf("heard %q", got)
	}
	w.quiet(1)
}

// Only the process that owns the journal saves messages: a CLI command on the same database
// must not wipe them.
func TestCLIManagerLeavesSavedMessagesAlone(t *testing.T) {
	w := newMsgWorld(t)
	w.send("audit")
	w.worked(1)
	waitCond(t, 2*time.Second, func() bool {
		v, _ := w.st.GetSetting(agentMessagesSettingKey)
		return strings.Contains(v, `"handed":true`)
	}, "the message to be saved")
	before, _ := w.st.GetSetting(agentMessagesSettingKey)
	cli, _ := New(w.st, "")
	cli.queueInflightSync()
	cli.Close()
	if after, _ := w.st.GetSetting(agentMessagesSettingKey); after != before {
		t.Fatalf("a CLI manager changed the saved messages: %q -> %q", before, after)
	}
}

// A harness that refuses a message for now (mid-turn) gets it again later; the sender is
// answered by that turn, not by the one that was in the way.
func TestBusyHarnessAnswersWithTheRightTurn(t *testing.T) {
	w := newMsgWorld(t)
	w.send("warm up")
	f := w.worked(1)
	f.emit(core.Event{Type: core.EventTextDelta, Text: "warm"}, core.Event{Type: core.EventTurnDone})
	w.heard(1)
	f.mu.Lock()
	f.promptErr = adapter.ErrTurnBusy
	f.mu.Unlock()
	w.send("audit")
	waitCond(t, 2*time.Second, func() bool { s, _ := w.mgr.Snapshot(w.worker.ID); return len(s.QueuedPrompts) == 1 }, "the refused message to queue")
	f.mu.Lock()
	f.promptErr = nil
	f.mu.Unlock()
	f.emit(core.Event{Type: core.EventTextDelta, Text: "the other turn"}, core.Event{Type: core.EventTurnDone})
	w.worked(2).emit(core.Event{Type: core.EventTextDelta, Text: "audited"}, core.Event{Type: core.EventTurnDone})
	if got := w.heard(2); got != "audited" {
		t.Fatalf("heard %q", got)
	}
	w.quiet(2)
}

// A sender open in its own CLI isn't disturbed there; the answer waits until it is free.
func TestReplyWaitsForASenderOpenInItsOwnCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	id := "11111111-2222-3333-4444-555555555555"
	path := filepath.Join(home, ".claude", "projects", "p", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := newMsgWorld(t)
	w.mgr.mu.Lock()
	w.mgr.tasks[w.lead.ID].nativeID = id
	w.mgr.mu.Unlock()
	w.send("audit")
	w.worked(1).emit(core.Event{Type: core.EventTextDelta, Text: "audited"}, core.Event{Type: core.EventTurnDone})
	waitCond(t, 5*time.Second, func() bool {
		w.mgr.mu.RLock()
		defer w.mgr.mu.RUnlock()
		out := w.mgr.outboxLocked()
		return len(out) == 1 && out[0].blocked
	}, "the reply to be held")
	w.mu.Lock()
	n := len(w.leads)
	w.mu.Unlock()
	if why := w.mgr.BusyReason(); n != 0 || strings.Contains(why, "reply") {
		t.Fatalf("lead got %d prompts; busy: %q", n, why)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if got := w.heard(1); got != "audited" { // the watchdog retries by itself
		t.Fatalf("heard %q", got)
	}
	w.quiet(1)
}
