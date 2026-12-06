package bridge

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func newTestManager(t *testing.T) *manager.Manager {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	t.Cleanup(mgr.Close)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &echoAdapter{h: h, events: make(chan core.Event, 16)}, nil
	})
	return mgr
}

func TestBridgeRejectsAmbiguousSessionName(t *testing.T) {
	mgr := newTestManager(t)
	dir := t.TempDir()
	a, _ := mgr.CreateTask("dxh-claude", core.HarnessClaude, dir)
	b, _ := mgr.CreateTask("dxh-claude", core.HarnessClaude, dir)
	cli := NewClientWithHTTP(&http.Client{Transport: handlerRoundTripper{h: NewHandler(mgr)}})
	ctx := context.Background()

	noWait := false
	_, err := cli.SendMessage(ctx, SendRequest{Session: "dxh-claude", Message: "hi", Wait: &noWait})
	if err == nil {
		t.Fatalf("expected ambiguity error sending to a duplicated name")
	}
	for _, id := range []string{a.ID, b.ID} {
		if !strings.Contains(err.Error(), id) {
			t.Fatalf("expected candidate %s in error, got %v", id, err)
		}
	}
	if _, err := cli.ReadSession(ctx, "dxh-claude", 5); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguity error from read, got %v", err)
	}
	// IDs and unique prefixes still resolve.
	if _, err := cli.SendMessage(ctx, SendRequest{Session: a.ID, Message: "hi", Wait: &noWait}); err != nil {
		t.Fatalf("send by ID: %v", err)
	}
	other, _ := mgr.CreateTask("reviewer-long", core.HarnessCodex, dir)
	if got, err := mgr.ResolveTask("review"); err != nil || got.ID != other.ID {
		t.Fatalf("unique prefix lookup: got %+v err %v", got, err)
	}
	if _, ok := mgr.FindTaskByNameOrID("dxh-claude"); ok {
		t.Fatalf("FindTaskByNameOrID must not guess among duplicate names")
	}
}

func TestBridgeSpawnRejectsUnknownParent(t *testing.T) {
	mgr := newTestManager(t)
	cli := NewClientWithHTTP(&http.Client{Transport: handlerRoundTripper{h: NewHandler(mgr)}})
	_, err := cli.SpawnSession(context.Background(), SpawnRequest{Harness: "codex", ParentSession: "no-such-parent", Cwd: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "parent session") {
		t.Fatalf("expected unknown parent to be rejected, got %v", err)
	}
	if n := len(mgr.SortedSnapshots()); n != 0 {
		t.Fatalf("expected no session to be created, got %d", n)
	}
}
