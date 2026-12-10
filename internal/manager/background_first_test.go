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

// optsRecorder is a fake adapter that remembers the options each start or resume got.
type optsRecorder struct {
	*fakeAdapter
	mu   *sync.Mutex
	seen *[]adapter.StartOptions
}

func (r optsRecorder) Start(ctx context.Context, opts adapter.StartOptions) (string, error) {
	r.mu.Lock()
	*r.seen = append(*r.seen, opts)
	r.mu.Unlock()
	return r.fakeAdapter.Start(ctx, opts)
}

func (r optsRecorder) Resume(ctx context.Context, sid string, opts adapter.StartOptions) error {
	r.mu.Lock()
	*r.seen = append(*r.seen, opts)
	r.mu.Unlock()
	return r.fakeAdapter.Resume(ctx, sid, opts)
}

// claude sessions start (and resume) asked to run long work in the background, unless another
// agent spawned them or /background is off; other harnesses never get it.
func TestClaudeSessionsStartBackgroundFirst(t *testing.T) {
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
	var mu sync.Mutex
	var seen []adapter.StartOptions
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return optsRecorder{newFakeAdapter(h, nil, nil), &mu, &seen}, nil
	})
	launch := func(parent string, h core.Harness) adapter.StartOptions {
		t.Helper()
		task, err := mgr.createTaskInternal(parent, "t", h, t.TempDir(), "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		before := len(seen)
		mu.Unlock()
		if err := mgr.SendPrompt(task.ID, "hi"); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			n := len(seen)
			mu.Unlock()
			if n > before {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(seen) <= before {
			t.Fatalf("%s session never launched", h)
		}
		return seen[len(seen)-1]
	}

	if !mgr.BackgroundFirst() {
		t.Fatal("background-first should be on by default")
	}
	if got := launch("", core.HarnessClaude).AppendSystemPrompt; got != backgroundFirstPrompt {
		t.Fatalf("a claude session should start background-first, got %q", got)
	}
	parent, _ := mgr.CreateTask("parent", core.HarnessClaude, t.TempDir())
	if got := launch(parent.ID, core.HarnessClaude).AppendSystemPrompt; got != "" {
		t.Fatal("a session another agent spawned answers that agent, so it shouldn't background its work")
	}
	if got := launch("", core.HarnessCodex).AppendSystemPrompt; got != "" {
		t.Fatal("codex takes new messages mid-turn and shouldn't get it")
	}
	if err := mgr.SetBackgroundFirst(false); err != nil {
		t.Fatal(err)
	}
	if got := launch("", core.HarnessClaude).AppendSystemPrompt; got != "" || mgr.BackgroundFirst() {
		t.Fatal("/background off should stop it for new sessions")
	}
}
