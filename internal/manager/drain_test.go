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
)

// TestDrainGate: a manager with work going on won't drain; a draining one refuses new prompts
// and sessions from outside but still finishes its queues; an idle one drains in one step.
func TestDrainGate(t *testing.T) {
	mgr := newTestMgr(t)
	releaseFirst := make(chan struct{})
	var mu sync.Mutex
	var prompts []string
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			prompts = append(prompts, text)
			n := len(prompts)
			mu.Unlock()
			if n == 1 {
				<-releaseFirst
			}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "reply:" + text}
			f.events <- core.Event{Type: core.EventTurnDone}
		}, nil), nil
	})
	sent := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(prompts)
	}

	task, _ := mgr.CreateTask("drain-test", core.HarnessAgy, t.TempDir())
	if why := mgr.BusyReason(); why != "" {
		t.Fatalf("a new session isn't busy, got %q", why)
	}
	if err := mgr.SendPrompt(task.ID, "first"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool { return sent() == 1 })
	if err := mgr.SendPrompt(task.ID, "queued"); err != nil {
		t.Fatal(err)
	}
	if why := mgr.DrainIfIdle(); !strings.Contains(why, "drain-test") {
		t.Fatalf("DrainIfIdle with a turn running = %q", why)
	}
	if mgr.Draining() != "" {
		t.Fatal("a busy manager drained")
	}

	// Draining with work going on, as a stop does: nothing new from outside...
	mgr.Drain(DrainStopping)
	if err := mgr.SendPrompt(task.ID, "new"); !errors.Is(err, ErrDraining) {
		t.Fatalf("SendPrompt while draining: %v", err)
	}
	if err := mgr.SendPromptNowWithAttachments(task.ID, "now", nil); !errors.Is(err, ErrDraining) {
		t.Fatalf("SendPromptNow while draining: %v", err)
	}
	if _, _, err := mgr.SendAgentMessage(context.Background(), "someone", task.ID, "hi", false); !errors.Is(err, ErrDraining) {
		t.Fatalf("SendAgentMessage while draining: %v", err)
	}
	if _, err := mgr.SpawnSession(SpawnRequest{Harness: core.HarnessAgy, Cwd: t.TempDir(), Name: "x"}); !errors.Is(err, ErrDraining) {
		t.Fatalf("SpawnSession while draining: %v", err)
	}
	// ...but the queue still runs out.
	close(releaseFirst)
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateIdle && len(s.QueuedPrompts) == 0 && sent() == 2
	})
	if why := mgr.BusyReason(); why != "" {
		t.Fatalf("idle after the queue ran out, got %q", why)
	}

	mgr.Undrain()
	if why := mgr.DrainIfIdle(); why != "" || mgr.Draining() != DrainLeaving {
		t.Fatalf("an idle manager didn't drain: %q", why)
	}
	mgr.Undrain()
	if err := mgr.SendPrompt(task.ID, "after"); err != nil {
		t.Fatalf("SendPrompt after Undrain: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool { return sent() == 3 })
}

// TestDrainRunsOutAQueueSentByHand: a queue sent on with SendQueuedNow while draining goes
// through the prompt path the gate guards, and still goes.
func TestDrainRunsOutAQueueSentByHand(t *testing.T) {
	mgr := newTestMgr(t)
	var mu sync.Mutex
	var prompts []string
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			prompts = append(prompts, text)
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "ok:" + text}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})
	task, err := mgr.CreateTask("drain-queue", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// A queue stranded with no live harness, as TestSendQueuedNowDispatchesWhenNoLiveAdapter.
	mgr.mu.Lock()
	mt := mgr.tasks[task.ID]
	mt.task.State = core.StateRunning
	mt.externalActive = true
	mt.queuedPrompts = []queuedPrompt{{text: "first queued"}, {text: "second queued"}}
	mgr.mu.Unlock()

	mgr.Drain(DrainStopping)
	if err := mgr.SendQueuedNow(task.ID); err != nil {
		t.Fatalf("SendQueuedNow while draining: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		n := len(prompts)
		mu.Unlock()
		s, ok := mgr.Snapshot(task.ID)
		return ok && n == 2 && len(s.QueuedPrompts) == 0 && s.Task.State == core.StateIdle
	})
}

// TestAQueuedPromptOnItsWayIsWork: the watchdog takes a stranded queued prompt off the queue and
// sends it from a goroutine. Until that send starts, the task still looks idle with an empty
// queue; a server leaving in that gap would lose the prompt, so it counts as work.
func TestAQueuedPromptOnItsWayIsWork(t *testing.T) {
	mgr := newTestMgr(t)
	task, _ := mgr.CreateTask("queued-on-its-way", core.HarnessAgy, t.TempDir())
	mgr.mu.Lock()
	mt := mgr.tasks[task.ID]
	mt.dispatchingQueued = true // as the watchdog leaves it right after popQueued
	mgr.mu.Unlock()
	if why := mgr.BusyReason(); !strings.Contains(why, "queued-on-its-way") {
		t.Fatalf("BusyReason with a queued prompt on its way = %q", why)
	}
	if why := mgr.DrainIfIdle(); why == "" || mgr.Draining() != "" {
		t.Fatalf("drained with a queued prompt on its way (%q)", why)
	}
}
