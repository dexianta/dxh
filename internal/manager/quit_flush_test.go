package manager

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestQuitMidTurnKeepsStreamedReplyText(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var mu sync.Mutex
	var fa *fakeAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		f := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "Here is the partial "}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "answer so far"}
			// no tool boundary, no TurnDone: the reply is still streaming when we quit
		}, nil)
		mu.Lock()
		fa = f
		mu.Unlock()
		return f, nil
	})
	task, _ := mgr.CreateTaskWithOptions("q", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	_ = mgr.SendPrompt(task.ID, "explain")
	waitUntil(t, 2*time.Second, func() bool {
		s, _ := mgr.Snapshot(task.ID)
		for _, it := range s.Timeline {
			if it.Kind == "assistant" && strings.Contains(it.Text, "answer so far") {
				return true
			}
		}
		return false
	})
	_ = fa
	mgr.Close() // quit / reload mid-turn

	mgr2, err := New(st, "")
	if err != nil {
		t.Fatalf("New 2: %v", err)
	}
	defer mgr2.Close()
	s, _ := mgr2.Snapshot(task.ID)
	var got string
	for _, it := range s.Timeline {
		if it.Kind == "assistant" {
			got += it.Text
		}
	}
	if !strings.Contains(got, "Here is the partial answer so far") {
		t.Fatalf("streamed reply text lost on quit; restored assistant text = %q", got)
	}
}
