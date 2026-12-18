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
	if text == "first" {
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
				return s.Task.State == core.StateIdle && slices.Equal(a.prompts, []string{"first", "follow-up"})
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
		if text == "start" {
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
