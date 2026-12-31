package manager

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

type launchRig struct {
	mgr     *Manager
	taskID  string
	release chan struct{}
	mu      sync.Mutex
	made    []*fakeAdapter
}

// newLaunchRig makes the first adapter launch block until release is closed.
func newLaunchRig(t *testing.T) *launchRig {
	t.Helper()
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
	r := &launchRig{mgr: mgr, release: make(chan struct{})}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		r.mu.Lock()
		first := len(r.made) == 0
		r.mu.Unlock()
		if first {
			<-r.release // the subprocess is "still starting"
		}
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		r.mu.Lock()
		r.made = append(r.made, f)
		r.mu.Unlock()
		return f, nil
	})
	task, _ := mgr.CreateTaskWithOptions("l", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	r.taskID = task.ID
	return r
}

func (r *launchRig) adapters() []*fakeAdapter {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*fakeAdapter(nil), r.made...)
}

func promptsOf(f *fakeAdapter) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.prompts)
}

func closedOf(f *fakeAdapter) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func TestCancelDuringStartupCallsTheLaunchOff(t *testing.T) {
	r := newLaunchRig(t)
	_ = r.mgr.SendPrompt(r.taskID, "do it")
	if err := r.mgr.CancelTurn(r.taskID); err != nil {
		t.Fatalf("CancelTurn: %v", err)
	}
	if s, _ := r.mgr.Snapshot(r.taskID); s.Task.State != core.StateIdle {
		t.Fatalf("cancel during startup should go Idle, got %s", s.Task.State)
	}
	close(r.release)
	waitUntil(t, 2*time.Second, func() bool { a := r.adapters(); return len(a) == 1 && closedOf(a[0]) })
	if n := promptsOf(r.adapters()[0]); n != 0 {
		t.Fatalf("cancelled launch must not send the prompt, sent %d", n)
	}
	if s, _ := r.mgr.Snapshot(r.taskID); s.Live {
		t.Fatalf("cancelled launch must not attach")
	}
}

func TestDetachDuringStartupCallsTheLaunchOff(t *testing.T) {
	r := newLaunchRig(t)
	_ = r.mgr.SendPrompt(r.taskID, "do it")
	if _, _, _, err := r.mgr.DetachForNative(r.taskID); err != nil {
		t.Fatalf("DetachForNative: %v", err)
	}
	close(r.release)
	waitUntil(t, 2*time.Second, func() bool { a := r.adapters(); return len(a) == 1 && closedOf(a[0]) })
	if n := promptsOf(r.adapters()[0]); n != 0 {
		t.Fatalf("a launch finishing after Ctrl+O must not drive the session alongside the native CLI (sent %d)", n)
	}
}

func TestModelChangeDuringStartupRelaunchesBeforeNextPrompt(t *testing.T) {
	r := newLaunchRig(t)
	_ = r.mgr.SendPrompt(r.taskID, "first")
	if err := r.mgr.SetTaskModelEffort(r.taskID, "claude-sonnet-5-5", "medium"); err != nil {
		t.Fatalf("SetTaskModelEffort: %v", err)
	}
	close(r.release)
	waitUntil(t, 2*time.Second, func() bool {
		a := r.adapters()
		s, _ := r.mgr.Snapshot(r.taskID)
		return len(a) == 1 && promptsOf(a[0]) == 1 && s.Task.State == core.StateIdle
	})
	_ = r.mgr.SendPrompt(r.taskID, "second")
	waitUntil(t, 2*time.Second, func() bool {
		a := r.adapters()
		return len(a) == 2 && promptsOf(a[1]) == 1 && closedOf(a[0])
	})
}

type blockingResumeAdapter struct {
	*fakeAdapter
	started chan struct{}
	ctxDone chan error
}

func (b *blockingResumeAdapter) Resume(ctx context.Context, sid string, opts adapter.StartOptions) error {
	b.mu.Lock()
	b.resumedID = sid
	b.mu.Unlock()
	close(b.started)
	<-ctx.Done()
	b.ctxDone <- ctx.Err()
	return ctx.Err()
}

func TestCancelDuringResumeCancelsAdapterContextImmediately(t *testing.T) {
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
		mu       sync.Mutex
		attempts int
		firstAd  *blockingResumeAdapter
		secondAd *fakeAdapter
	)
	started := make(chan struct{})
	ctxDone := make(chan error, 1)

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		mu.Lock()
		attempts++
		n := attempts
		mu.Unlock()
		if n == 1 {
			ad := &blockingResumeAdapter{
				fakeAdapter: newFakeAdapter(h, nil, nil),
				started:     started,
				ctxDone:     ctxDone,
			}
			mu.Lock()
			firstAd = ad
			mu.Unlock()
			return ad, nil
		}
		ad := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "ok:" + text}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		mu.Lock()
		secondAd = ad
		mu.Unlock()
		return ad, nil
	})

	task, err := mgr.CreateTaskWithOptions("codex-big", core.HarnessCodex, t.TempDir(), "", "")
	if err != nil {
		t.Fatalf("CreateTaskWithOptions: %v", err)
	}
	// Seed an existing native session ID so SendPrompt takes the Resume path.
	mgr.mu.Lock()
	mt := mgr.tasks[task.ID]
	mt.nativeID = "01a2b9dc-huge-session"
	mt.runs[0].NativeSessionID = "01a2b9dc-huge-session"
	mgr.mu.Unlock()

	if err := mgr.SendPrompt(task.ID, "first"); err != nil {
		t.Fatalf("SendPrompt first: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Resume to begin")
	}

	cancelAt := time.Now()
	if err := mgr.CancelTurn(task.ID); err != nil {
		t.Fatalf("CancelTurn: %v", err)
	}
	select {
	case err := <-ctxDone:
		if err != context.Canceled {
			t.Fatalf("Resume ctx err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("CancelTurn did not cancel in-flight Resume context promptly")
	}
	if d := time.Since(cancelAt); d > time.Second {
		t.Fatalf("Resume cancellation took too long: %v", d)
	}
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		ad := firstAd
		mu.Unlock()
		return ad != nil && closedOf(ad.fakeAdapter)
	})

	// Task must remain cleanly Idle with no bogus error item from the cancelled Resume.
	snap, ok := mgr.Snapshot(task.ID)
	if !ok {
		t.Fatal("Snapshot: task missing")
	}
	if snap.Task.State != core.StateIdle {
		t.Fatalf("state after cancel = %q, want idle", snap.Task.State)
	}
	for _, it := range snap.Timeline {
		if it.Kind == "error" {
			t.Fatalf("cancelled Resume must not record an error timeline item, got %q", it.Text)
		}
	}

	// Sending a new prompt right away must cleanly launch and complete on a fresh adapter.
	if err := mgr.SendPrompt(task.ID, "second"); err != nil {
		t.Fatalf("SendPrompt second: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		ad := secondAd
		mu.Unlock()
		if ad == nil || promptsOf(ad) != 1 {
			return false
		}
		s, _ := mgr.Snapshot(task.ID)
		return s.Task.State == core.StateIdle
	})
}

func TestDetachDuringResumeCancelsAdapterContextImmediately(t *testing.T) {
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

	started := make(chan struct{})
	ctxDone := make(chan error, 1)
	var (
		mu      sync.Mutex
		firstAd *blockingResumeAdapter
	)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		ad := &blockingResumeAdapter{
			fakeAdapter: newFakeAdapter(h, nil, nil),
			started:     started,
			ctxDone:     ctxDone,
		}
		mu.Lock()
		firstAd = ad
		mu.Unlock()
		return ad, nil
	})

	task, err := mgr.CreateTaskWithOptions("codex-detach", core.HarnessCodex, t.TempDir(), "", "")
	if err != nil {
		t.Fatalf("CreateTaskWithOptions: %v", err)
	}
	mgr.mu.Lock()
	mt := mgr.tasks[task.ID]
	mt.nativeID = "01a2b9dc-detach-session"
	mt.runs[0].NativeSessionID = "01a2b9dc-detach-session"
	mgr.mu.Unlock()

	if err := mgr.SendPrompt(task.ID, "hello"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Resume to begin")
	}

	if _, _, _, err := mgr.DetachForNative(task.ID); err != nil {
		t.Fatalf("DetachForNative: %v", err)
	}
	select {
	case err := <-ctxDone:
		if err != context.Canceled {
			t.Fatalf("Resume ctx err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("DetachForNative did not cancel in-flight Resume context promptly")
	}
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		ad := firstAd
		mu.Unlock()
		return ad != nil && closedOf(ad.fakeAdapter)
	})
}
