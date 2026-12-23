package peer

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

// pairedStream pairs a viewer with srv and opens a live stream on taskID, returning the
// stream after its first state frame. maxPerm caps the viewer on srv ("" = no cap).
func pairedStream(t *testing.T, srv *Server, st *store.Store, viewer string, maxPerm core.PermissionMode, taskID string) *StreamClient {
	t.Helper()
	ctx := context.Background()
	cl := NewClient()
	rawURI, _, err := srv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := ParseInviteURI(rawURI)
	inv.URL = "http://" + srv.Addr()
	pr, err := cl.Pair(ctx, inv, PairRequest{CallerName: viewer})
	if err != nil {
		t.Fatal(err)
	}
	if maxPerm != "" {
		rec, _ := st.GetPeerByName(viewer)
		rec.MaxPermission = maxPerm
		if err := st.UpdatePeer(*rec); err != nil {
			t.Fatal(err)
		}
	}
	stream, err := cl.DialStream(ctx, store.PeerRecord{Name: "mini", URL: inv.URL, OutboundToken: pr.IssuedToken}, taskID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	if env := nextFrame(t, stream, "state"); env.SelectedTaskID != taskID {
		t.Fatalf("first frame selected %q, want %q", env.SelectedTaskID, taskID)
	}
	return stream
}

// nextFrame returns the next frame of the given type, skipping state pushes in between.
func nextFrame(t *testing.T, stream *StreamClient, typ string) StreamEnvelope {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case env, ok := <-stream.Frames():
			if !ok {
				t.Fatalf("stream closed waiting for %q: %v", typ, stream.Err())
			}
			if env.Type == typ {
				return env
			}
		case <-deadline:
			t.Fatalf("timed out waiting for a %q frame", typ)
		}
	}
}

// TestPeerStreamModelActions: a viewer's /model reads this host's own model list and changes
// the session's model here, within the same access rules as the other actions.
func TestPeerStreamModelActions(t *testing.T) {
	srv, st, mgr, _ := startTestPeerNode(t, "mini")
	var mu sync.Mutex
	var asked []core.Harness
	srv.fetchModels = func(_ context.Context, h core.Harness) discover.ProviderModels {
		mu.Lock()
		asked = append(asked, h)
		mu.Unlock()
		return discover.ProviderModels{Live: true, Models: []discover.ModelOption{
			{ID: "claude-opus-5-6", Label: "Opus 5.6", Efforts: []string{"low", "high"}, DefaultEffort: "high", IsDefault: true},
			{ID: "claude-fable-5-2", Label: "Fable 5.2", Efforts: []string{"low", "high"}, DefaultEffort: "high"},
		}}
	}
	task, err := mgr.CreateTaskWithOptions("mini-work", core.HarnessClaude, t.TempDir(), "claude-opus-5-6", "high")
	if err != nil {
		t.Fatal(err)
	}
	stream := pairedStream(t, srv, st, "laptop", "", task.ID)

	// list_models with no harness answers for the task's harness, with this host's list.
	if err := stream.Send(StreamAction{Type: "list_models", TaskID: task.ID}); err != nil {
		t.Fatal(err)
	}
	env := nextFrame(t, stream, "models")
	if env.Models == nil || env.Models.Harness != core.HarnessClaude || len(env.Models.Models) != 2 || env.Models.Models[1].ID != "claude-fable-5-2" {
		t.Fatalf("models frame = %+v", env.Models)
	}
	mu.Lock()
	got := append([]core.Harness(nil), asked...)
	mu.Unlock()
	if len(got) != 1 || got[0] != core.HarnessClaude {
		t.Fatalf("fetched models for %v, want [claude]", got)
	}

	// set_model changes the session here and says what it runs now.
	if err := stream.Send(StreamAction{Type: "set_model", TaskID: task.ID, Model: "claude-fable-5-2", Effort: "low"}); err != nil {
		t.Fatal(err)
	}
	res := nextFrame(t, stream, "action_result")
	if !res.OK || res.Message != "Session model: claude-fable-5-2 · low" {
		t.Fatalf("set_model result = %+v", res)
	}
	if sn, _ := mgr.Snapshot(task.ID); sn.Task.Model != "claude-fable-5-2" || sn.Task.Effort != "low" {
		t.Fatalf("task model = %q · %q, want claude-fable-5-2 · low", sn.Task.Model, sn.Task.Effort)
	}

	if err := stream.Send(StreamAction{Type: "list_models", Harness: "vim"}); err != nil {
		t.Fatal(err)
	}
	if res := nextFrame(t, stream, "action_result"); res.OK || res.Error != "unknown harness" {
		t.Fatalf("list_models for an unknown harness = %+v", res)
	}
}

// TestPeerStreamSetModelRespectsMaxPermission: a viewer capped at ask can't change the model
// of a session that runs in auto, as it can't change its permissions or cancel it.
func TestPeerStreamSetModelRespectsMaxPermission(t *testing.T) {
	srv, st, mgr, _ := startTestPeerNode(t, "mini")
	task, err := mgr.CreateTaskWithOptions("auto-work", core.HarnessClaude, t.TempDir(), "claude-opus-5-6", "high")
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetPermissionMode(task.ID, core.PermAuto); err != nil {
		t.Fatal(err)
	}
	stream := pairedStream(t, srv, st, "capped", core.PermAsk, task.ID)
	if err := stream.Send(StreamAction{Type: "set_model", TaskID: task.ID, Model: "claude-fable-5-2"}); err != nil {
		t.Fatal(err)
	}
	res := nextFrame(t, stream, "action_result")
	if res.OK || !strings.Contains(res.Error, "max_permission=ask") {
		t.Fatalf("expected the ask cap to refuse set_model, got %+v", res)
	}
	if sn, _ := mgr.Snapshot(task.ID); sn.Task.Model != "claude-opus-5-6" {
		t.Fatalf("model changed to %q despite the cap", sn.Task.Model)
	}
}
