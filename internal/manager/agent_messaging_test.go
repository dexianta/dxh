package manager

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

type scriptedAdapter struct {
	h      core.Harness
	events chan core.Event

	mu      sync.Mutex
	prompts []string
	onPrompt func(a *scriptedAdapter, text string)
}

func newScriptedAdapter(h core.Harness, onPrompt func(*scriptedAdapter, string)) *scriptedAdapter {
	return &scriptedAdapter{
		h:        h,
		events:   make(chan core.Event, 64),
		onPrompt: onPrompt,
	}
}

func (a *scriptedAdapter) Harness() core.Harness                                      { return a.h }
func (a *scriptedAdapter) Events() <-chan core.Event                                  { return a.events }
func (a *scriptedAdapter) Start(_ context.Context, _ adapter.StartOptions) (string, error) {
	return "sid-" + string(a.h), nil
}
func (a *scriptedAdapter) Resume(_ context.Context, _ string, _ adapter.StartOptions) error {
	return nil
}
func (a *scriptedAdapter) Cancel(context.Context) error                    { return nil }
func (a *scriptedAdapter) Respond(context.Context, core.InputDecision) error { return nil }
func (a *scriptedAdapter) Close() error                                    { return nil }
func (a *scriptedAdapter) Prompt(_ context.Context, text string) error {
	a.mu.Lock()
	a.prompts = append(a.prompts, text)
	fn := a.onPrompt
	a.mu.Unlock()
	if fn != nil {
		go fn(a, text)
	}
	return nil
}

func (a *scriptedAdapter) promptCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.prompts)
}

func (a *scriptedAdapter) promptAt(i int) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if i < 0 || i >= len(a.prompts) {
		return ""
	}
	return a.prompts[i]
}

func newTestManagerForMessaging(t *testing.T) *Manager {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })
	return mgr
}

func waitCond(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestAgentMessagingAsyncAutoReplyFallbackAndNoLoop(t *testing.T) {
	mgr := newTestManagerForMessaging(t)

	var (
		mu       sync.Mutex
		adapters = map[core.Harness]*scriptedAdapter{}
	)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		a := newScriptedAdapter(h, func(sa *scriptedAdapter, text string) {
			if h == core.HarnessCodex {
				// Agent B forgets to call dxh send and simply replies into its own chat.
				sa.events <- core.Event{Type: core.EventTextDelta, Text: "Found race in cache.go"}
				sa.events <- core.Event{Type: core.EventTurnDone}
				return
			}
			// Agent A receives the auto-reply and responds to the user.
			sa.events <- core.Event{Type: core.EventTextDelta, Text: "Thanks, summarizing for user."}
			sa.events <- core.Event{Type: core.EventTurnDone}
		})
		mu.Lock()
		adapters[h] = a
		mu.Unlock()
		return a, nil
	})

	taskA, _ := mgr.CreateTask("agent-a", core.HarnessClaude, t.TempDir())
	taskB, _ := mgr.CreateTask("agent-b", core.HarnessCodex, t.TempDir())

	_, _, err := mgr.SendAgentMessageWithSender(context.Background(), taskA.ID, taskA.Name, taskB.ID, "check cache.go", false)
	if err != nil {
		t.Fatalf("SendAgentMessageWithSender: %v", err)
	}

	// Wait for Agent A to receive the automatic one-shot reply from Agent B.
	waitCond(t, 3*time.Second, func() bool {
		mu.Lock()
		adA := adapters[core.HarnessClaude]
		mu.Unlock()
		return adA != nil && adA.promptCount() >= 1
	}, "agent-a to receive auto-reply from agent-b")

	mu.Lock()
	adA := adapters[core.HarnessClaude]
	adB := adapters[core.HarnessCodex]
	mu.Unlock()

	gotB := adB.promptAt(0)
	if !strings.Contains(gotB, `mode="async"`) || !strings.Contains(gotB, taskA.ID) {
		t.Fatalf("expected async routing metadata with sender ID in B's prompt, got: %q", gotB)
	}
	if from, body, isReply, ok := core.ParseAgentMessageDetailed(gotB); !ok || isReply || from != "agent-a" || body != "check cache.go" {
		t.Fatalf("ParseAgentMessageDetailed(B prompt) = (%q, %q, %v, %v)", from, body, isReply, ok)
	}

	gotA := adA.promptAt(0)
	if !strings.Contains(gotA, `mode="reply"`) || !strings.Contains(gotA, taskB.ID) {
		t.Fatalf("expected reply metadata in A's prompt, got: %q", gotA)
	}
	if from, body, isReply, ok := core.ParseAgentMessageDetailed(gotA); !ok || !isReply || from != "agent-b" || body != "Found race in cache.go" {
		t.Fatalf("ParseAgentMessageDetailed(A prompt) = (%q, %q, %v, %v)", from, body, isReply, ok)
	}

	// Wait for Agent A's turn to settle and ensure zero ping-pong back to Agent B.
	waitCond(t, 2*time.Second, func() bool {
		snap, ok := mgr.Snapshot(taskA.ID)
		return ok && snap.Task.State == core.StateIdle && len(snap.Timeline) >= 2
	}, "agent-a turn to finish")
	time.Sleep(80 * time.Millisecond)
	if got := adB.promptCount(); got != 1 {
		t.Fatalf("expected no ping-pong back to agent-b (want 1 prompt, got %d)", got)
	}
}

func TestAgentMessagingAsyncExplicitReplyNoDuplicate(t *testing.T) {
	mgr := newTestManagerForMessaging(t)

	taskA, _ := mgr.CreateTask("agent-a", core.HarnessClaude, t.TempDir())
	taskB, _ := mgr.CreateTask("agent-b", core.HarnessCodex, t.TempDir())

	var (
		mu  sync.Mutex
		adA *scriptedAdapter
	)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		if h == core.HarnessCodex {
			return newScriptedAdapter(h, func(sa *scriptedAdapter, _ string) {
				// Agent B explicitly replies back to A via SendAgentMessageWithSender.
				_, _, _ = mgr.SendAgentMessageWithSender(context.Background(), taskB.ID, taskB.Name, taskA.ID, "explicit answer from B", false)
				sa.events <- core.Event{Type: core.EventTextDelta, Text: "Sent answer to agent-a."}
				sa.events <- core.Event{Type: core.EventTurnDone}
			}), nil
		}
		a := newScriptedAdapter(h, func(sa *scriptedAdapter, _ string) {
			sa.events <- core.Event{Type: core.EventTextDelta, Text: "Got it."}
			sa.events <- core.Event{Type: core.EventTurnDone}
		})
		mu.Lock()
		adA = a
		mu.Unlock()
		return a, nil
	})

	if _, _, err := mgr.SendAgentMessageWithSender(context.Background(), taskA.ID, taskA.Name, taskB.ID, "please review", false); err != nil {
		t.Fatalf("SendAgentMessageWithSender: %v", err)
	}

	waitCond(t, 3*time.Second, func() bool {
		snap, ok := mgr.Snapshot(taskB.ID)
		return ok && snap.Task.State == core.StateIdle && len(snap.Timeline) >= 2
	}, "agent-b to finish")
	waitCond(t, 3*time.Second, func() bool {
		mu.Lock()
		a := adA
		mu.Unlock()
		return a != nil && a.promptCount() >= 1
	}, "agent-a to receive explicit reply")

	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	count := adA.promptCount()
	first := adA.promptAt(0)
	mu.Unlock()
	if count != 1 {
		t.Fatalf("expected exactly 1 prompt on agent-a (no duplicate auto-reply), got %d", count)
	}
	if _, body, isReply, ok := core.ParseAgentMessageDetailed(first); !ok || !isReply || body != "explicit answer from B" {
		t.Fatalf("unexpected prompt delivered to agent-a: %q", first)
	}
}

func TestAgentMessagingSyncBusyTargetTracksQueuedTurn(t *testing.T) {
	mgr := newTestManagerForMessaging(t)

	releaseTurn1 := make(chan struct{})
	turn1Started := make(chan struct{})

	var adB *scriptedAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		adB = newScriptedAdapter(h, func(sa *scriptedAdapter, text string) {
			if strings.Contains(text, "first busy turn") {
				close(turn1Started)
				<-releaseTurn1
				sa.events <- core.Event{Type: core.EventTextDelta, Text: "Turn 1 unrelated output"}
				sa.events <- core.Event{Type: core.EventTurnDone}
				return
			}
			sa.events <- core.Event{Type: core.EventTextDelta, Text: "Exact answer to A"}
			sa.events <- core.Event{Type: core.EventTurnDone}
		})
		return adB, nil
	})

	taskA, _ := mgr.CreateTask("planner", core.HarnessAgy, t.TempDir())
	taskB, _ := mgr.CreateTask("worker", core.HarnessClaude, t.TempDir())

	// Start a slow turn on Claude (which queues subsequent prompts).
	if err := mgr.SendPrompt(taskB.ID, "first busy turn"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	<-turn1Started

	type res struct {
		reply string
		err   error
	}
	resCh := make(chan res, 1)
	go func() {
		_, reply, err := mgr.SendAgentMessageWithSender(context.Background(), taskA.ID, taskA.Name, taskB.ID, "check auth", true)
		resCh <- res{reply: reply, err: err}
	}()

	// Wait until A's message is queued behind Turn 1.
	waitCond(t, 2*time.Second, func() bool {
		snap, ok := mgr.Snapshot(taskB.ID)
		return ok && len(snap.QueuedPrompts) == 1
	}, "A's prompt to queue on busy worker")

	// Let Turn 1 finish; A must NOT receive Turn 1's output — it must wait for Turn 2.
	close(releaseTurn1)

	select {
	case got := <-resCh:
		if got.err != nil {
			t.Fatalf("SendAgentMessageWithSender error: %v", got.err)
		}
		if got.reply != "Exact answer to A" {
			t.Fatalf("expected Turn 2 reply only, got: %q", got.reply)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for queued sync reply")
	}

	if !strings.Contains(adB.promptAt(1), `mode="sync"`) {
		t.Fatalf("expected sync metadata in queued prompt, got: %q", adB.promptAt(1))
	}
}

func TestAgentMessagingSyncWaitsThroughBackgroundWork(t *testing.T) {
	origGrace := bgReplyGrace
	bgReplyGrace = 40 * time.Millisecond
	t.Cleanup(func() { bgReplyGrace = origGrace })

	mgr := newTestManagerForMessaging(t)

	bgStarted := make(chan struct{})
	finishBg := make(chan struct{})

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newScriptedAdapter(h, func(sa *scriptedAdapter, _ string) {
			// Simulate Claude launching a background task and ending its first turn early.
			sa.events <- core.Event{
				Type:    core.EventBackground,
				BgTasks: []core.BgTaskInfo{{ID: "bg-1", Command: "go test ./..."}},
			}
			sa.events <- core.Event{Type: core.EventTextDelta, Text: "Started tests in background."}
			sa.events <- core.Event{Type: core.EventTurnDone}
			close(bgStarted)

			<-finishBg
			// Background finishes and Claude emits the final turn.
			sa.events <- core.Event{Type: core.EventBackground}
			sa.events <- core.Event{Type: core.EventTextDelta, Text: "All 42 tests passed."}
			sa.events <- core.Event{Type: core.EventTurnDone}
		}), nil
	})

	taskA, _ := mgr.CreateTask("planner", core.HarnessAgy, t.TempDir())
	taskB, _ := mgr.CreateTask("claude-worker", core.HarnessClaude, t.TempDir())

	type res struct {
		reply string
		err   error
	}
	resCh := make(chan res, 1)
	go func() {
		_, reply, err := mgr.SendAgentMessageWithSender(context.Background(), taskA.ID, taskA.Name, taskB.ID, "run tests", true)
		resCh <- res{reply: reply, err: err}
	}()

	<-bgStarted
	// Must still be waiting while background work is active.
	select {
	case early := <-resCh:
		t.Fatalf("returned prematurely while background task was still running: %+v", early)
	case <-time.After(80 * time.Millisecond):
	}

	close(finishBg)
	select {
	case got := <-resCh:
		if got.err != nil {
			t.Fatalf("unexpected error: %v", got.err)
		}
		if !strings.Contains(got.reply, "All 42 tests passed.") {
			t.Fatalf("expected final background result in reply, got: %q", got.reply)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for background completion reply")
	}
}

func TestAgentMessagingSyncTimeoutPromotesToAutoReply(t *testing.T) {
	mgr := newTestManagerForMessaging(t)

	releaseB := make(chan struct{})
	bStarted := make(chan struct{})

	var (
		mu  sync.Mutex
		adA *scriptedAdapter
	)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		if h == core.HarnessCodex {
			return newScriptedAdapter(h, func(sa *scriptedAdapter, _ string) {
				close(bStarted)
				<-releaseB
				sa.events <- core.Event{Type: core.EventTextDelta, Text: "Late audit complete."}
				sa.events <- core.Event{Type: core.EventTurnDone}
			}), nil
		}
		a := newScriptedAdapter(h, func(sa *scriptedAdapter, _ string) {
			sa.events <- core.Event{Type: core.EventTextDelta, Text: "Received late audit."}
			sa.events <- core.Event{Type: core.EventTurnDone}
		})
		mu.Lock()
		adA = a
		mu.Unlock()
		return a, nil
	})

	taskA, _ := mgr.CreateTask("agent-a", core.HarnessClaude, t.TempDir())
	taskB, _ := mgr.CreateTask("agent-b", core.HarnessCodex, t.TempDir())

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()

	_, _, err := mgr.SendAgentMessageWithSender(ctx, taskA.ID, taskA.Name, taskB.ID, "slow audit", true)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got: %v", err)
	}
	<-bStarted

	// Now let B finish — its late reply must be auto-delivered back to A!
	close(releaseB)
	waitCond(t, 3*time.Second, func() bool {
		mu.Lock()
		a := adA
		mu.Unlock()
		return a != nil && a.promptCount() >= 1
	}, "agent-a to receive promoted late reply from agent-b")

	mu.Lock()
	gotA := adA.promptAt(0)
	mu.Unlock()
	if from, body, isReply, ok := core.ParseAgentMessageDetailed(gotA); !ok || !isReply || from != "agent-b" || body != "Late audit complete." {
		t.Fatalf("unexpected promoted reply delivered to agent-a: (%q, %q, %v, %v) raw=%q", from, body, isReply, ok, gotA)
	}
}
