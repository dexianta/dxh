package manager

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

type startupIdleAdapter struct {
	*fakeAdapter
	sending chan struct{}
	release chan struct{}
}

func (a *startupIdleAdapter) Start(ctx context.Context, opts adapter.StartOptions) (string, error) {
	a.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	return a.fakeAdapter.Start(ctx, opts)
}

func (a *startupIdleAdapter) Prompt(ctx context.Context, text string) error {
	if text == core.TopicsInstructions+"first" {
		close(a.sending)
		select {
		case <-a.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return a.fakeAdapter.Prompt(ctx, text)
}

func TestStartupIdleKeepsFollowUpBehindFirstPrompt(t *testing.T) {
	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessClaude} {
		t.Run(string(h), func(t *testing.T) {
			st, err := store.Open(":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			m, err := New(st, "")
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			a := &startupIdleAdapter{
				fakeAdapter: newFakeAdapter(h, func(f *fakeAdapter, _ string) {
					f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
					f.events <- core.Event{Type: core.EventTurnDone}
					f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
				}, nil),
				sending: make(chan struct{}),
				release: make(chan struct{}),
			}
			releaseFirst := sync.OnceFunc(func() { close(a.release) })
			defer releaseFirst()
			m.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return a, nil })
			task, err := m.CreateTask("startup", h, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := m.SendPrompt(task.ID, "first"); err != nil {
				t.Fatal(err)
			}
			select {
			case <-a.sending:
			case <-time.After(time.Second):
				t.Fatal("first prompt did not reach adapter")
			}
			waitUntil(t, time.Second, func() bool {
				m.mu.RLock()
				defer m.mu.RUnlock()
				return !m.tasks[task.ID].lastAdapterEventAt.IsZero()
			})
			if err := m.SendPrompt(task.ID, "follow-up"); err != nil {
				t.Fatal(err)
			}
			if err := m.SendQueuedNow(task.ID); err != nil {
				t.Fatal(err)
			}
			s, _ := m.Snapshot(task.ID)
			if s.Task.State != core.StateRunning || !slices.Equal(s.QueuedPrompts, []string{"follow-up"}) {
				t.Fatalf("expected follow-up to wait for first dispatch, got %s with queue %v", s.Task.State, s.QueuedPrompts)
			}
			releaseFirst()
			waitUntil(t, time.Second, func() bool {
				s, _ := m.Snapshot(task.ID)
				a.mu.Lock()
				defer a.mu.Unlock()
				return s.Task.State == core.StateIdle && slices.Equal(a.prompts, []string{core.TopicsInstructions + "first", "follow-up"})
			})
		})
	}
}

func TestSendQueuedCodexFollowUpPreservesBackgroundWork(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	cancels := make(chan struct{}, 1)
	ad := newFakeAdapter(core.HarnessCodex, func(f *fakeAdapter, text string) {
		f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		if core.StripTopicsPromptPrefix(text) == "start" {
			f.events <- core.Event{Type: core.EventBackground, BgTasks: []core.BgTaskInfo{{ID: "watch"}}}
		} else {
			f.events <- core.Event{Type: core.EventTextDelta, Text: "received " + text}
		}
	}, nil)
	ad.onCancel = func(*fakeAdapter) { cancels <- struct{}{} }
	mgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return ad, nil })

	task, err := mgr.CreateTask("queued follow-up", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SendPrompt(task.ID, "start"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, time.Second, func() bool {
		snap, _ := mgr.Snapshot(task.ID)
		return snap.Task.State == core.StateRunning && len(snap.BgTasks) == 1
	})
	mgr.mu.Lock()
	mgr.tasks[task.ID].queuedPrompts = []queuedPrompt{{text: "follow-up"}}
	mgr.mu.Unlock()
	if err := mgr.SendQueuedNow(task.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancels:
		t.Fatal("sending the queued follow-up cancelled the live Codex turn")
	default:
	}
	waitUntil(t, time.Second, func() bool {
		snap, _ := mgr.Snapshot(task.ID)
		return snap.LastAssistant == "received follow-up" && len(snap.QueuedPrompts) == 0 &&
			len(snap.BgTasks) == 1 && snap.BgTasks[0].ID == "watch"
	})
}

type conditionalSteerFakeAdapter struct {
	*fakeAdapter
	canSteer bool
	onSteer  func(f *fakeAdapter, text string)
}

func (a *conditionalSteerFakeAdapter) CanSteer() bool { return a.canSteer }

func (a *conditionalSteerFakeAdapter) SteerPrompt(ctx context.Context, text string, attachments []core.Attachment) error {
	if a.onSteer != nil {
		a.onSteer(a.fakeAdapter, text)
	}
	return nil
}

func TestSendClaudeInterruptMessageSteersWithoutCancelAndPreservesBackgroundWork(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	cancels := make(chan struct{}, 4)
	var mu sync.Mutex
	var steered []string
	base := newFakeAdapter(core.HarnessClaude, func(f *fakeAdapter, text string) {
		f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		f.events <- core.Event{
			Type:      core.EventBackground,
			BgTasks:   []core.BgTaskInfo{{ID: "bash1", Command: "sleep 30"}},
			Subagents: []core.SubagentInfo{{ID: "agent1", Role: "Reviewer", Status: "running"}},
		}
	}, nil)
	base.onCancel = func(*fakeAdapter) { cancels <- struct{}{} }
	ad := &conditionalSteerFakeAdapter{
		fakeAdapter: base,
		canSteer:    true,
		onSteer: func(f *fakeAdapter, text string) {
			mu.Lock()
			steered = append(steered, text)
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "steered:" + text}
			if text == "urgent now" {
				f.events <- core.Event{Type: core.EventTurnDone}
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
			}
		},
	}
	mgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return ad, nil })

	task, err := mgr.CreateTask("claude-steer", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SendPrompt(task.ID, "start"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, time.Second, func() bool {
		snap, _ := mgr.Snapshot(task.ID)
		return snap.Task.State == core.StateRunning && len(snap.BgTasks) == 1 && len(snap.Subagents) == 1
	})

	// Ordinary SendPrompt during an active Claude foreground turn must still queue, not auto-steer.
	if err := mgr.SendPrompt(task.ID, "queued follow-up"); err != nil {
		t.Fatal(err)
	}
	snap, _ := mgr.Snapshot(task.ID)
	if len(snap.QueuedPrompts) != 1 {
		t.Fatalf("expected ordinary Claude follow-up to queue while foreground turn runs, got %v", snap.QueuedPrompts)
	}

	// SendQueuedNow steers without calling Cancel() and keeps background work intact.
	if err := mgr.SendQueuedNow(task.ID); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, time.Second, func() bool {
		snap, _ := mgr.Snapshot(task.ID)
		return snap.LastAssistant == "steered:queued follow-up" && len(snap.QueuedPrompts) == 0 &&
			len(snap.BgTasks) == 1 && len(snap.Subagents) == 1
	})

	// SendPromptNowWithAttachments (Alt+S) also steers without calling Cancel().
	if err := mgr.SendPromptNowWithAttachments(task.ID, "urgent now", nil); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, time.Second, func() bool {
		snap, _ := mgr.Snapshot(task.ID)
		return snap.Task.State == core.StateIdle && snap.LastAssistant == "steered:urgent now" &&
			len(snap.BgTasks) == 1 && len(snap.Subagents) == 1
	})

	select {
	case <-cancels:
		t.Fatal("steering Claude must not call destructive Cancel()")
	default:
	}
	mu.Lock()
	gotSteered := append([]string(nil), steered...)
	mu.Unlock()
	if !slices.Equal(gotSteered, []string{"queued follow-up", "urgent now"}) {
		t.Fatalf("unexpected steered prompts: %+v", gotSteered)
	}
}

func TestSendQueuedClaudeFallsBackToCancelWhenCanSteerFalse(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	cancelled := make(chan struct{}, 1)
	base := newFakeAdapter(core.HarnessClaude, func(f *fakeAdapter, text string) {
		f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		if text == "queued" {
			f.events <- core.Event{Type: core.EventTextDelta, Text: "after-cancel"}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}
	}, nil)
	base.onCancel = func(f *fakeAdapter) {
		select {
		case cancelled <- struct{}{}:
		default:
		}
		f.events <- core.Event{Type: core.EventTurnDone, Error: "interrupted"}
		f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	}
	ad := &conditionalSteerFakeAdapter{
		fakeAdapter: base,
		canSteer:    false,
		onSteer: func(*fakeAdapter, string) {
			t.Error("SteerPrompt must not be called when CanSteer() is false")
		},
	}
	mgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return ad, nil })

	task, err := mgr.CreateTask("claude-old", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SendPrompt(task.ID, "start"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, time.Second, func() bool {
		mgr.mu.RLock()
		defer mgr.mu.RUnlock()
		mt := mgr.tasks[task.ID]
		return mt.liveAdapter != nil && mt.task.State == core.StateRunning && !mt.dispatchingQueued
	})
	if err := mgr.SendPrompt(task.ID, "queued"); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SendQueuedNow(task.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("expected fallback Cancel() when CanSteer() is false")
	}
	waitUntil(t, time.Second, func() bool {
		snap, _ := mgr.Snapshot(task.ID)
		return snap.Task.State == core.StateIdle && snap.LastAssistant == "after-cancel"
	})
}
