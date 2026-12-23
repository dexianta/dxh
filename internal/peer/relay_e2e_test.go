package peer_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

func runGitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

// TestRelayPeerEndToEndForkPullAndStream exercises the entire cross-machine workflow
// (auto-discovery, ping/info, resolve-repo, dirty git bundle fork, tasks list, pull delta,
// live /api/peer/ws stream, and local max_permission ceiling) using ONLY an authenticated
// remote.Server WSS rendezvous bridge — zero TCP peer listeners and zero manual pairing.
func TestRelayPeerEndToEndForkPullAndStream(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	// 1. Central authenticated relay server with Peer Hub explicitly opted in.
	relaySrv := remote.NewServer(remote.ServerConfig{HostToken: "hub-e2e-secret", EnablePeerHub: true})
	defer relaySrv.Close()
	relayTS := httptest.NewServer(relaySrv.Handler())
	defer relayTS.Close()

	// 2. Two independent dxh nodes (laptop + mini) with NO TCP peer listeners.
	laptopStore, err := store.Open(filepath.Join(t.TempDir(), "laptop.db"))
	if err != nil {
		t.Fatalf("open laptop store: %v", err)
	}
	defer laptopStore.Close()
	laptopMgr, err := manager.New(laptopStore, "")
	if err != nil {
		t.Fatalf("laptop manager.New: %v", err)
	}

	miniStore, err := store.Open(filepath.Join(t.TempDir(), "mini.db"))
	if err != nil {
		t.Fatalf("open mini store: %v", err)
	}
	defer miniStore.Close()
	miniMgr, err := manager.New(miniStore, "")
	if err != nil {
		t.Fatalf("mini manager.New: %v", err)
	}

	miniRepos := filepath.Join(t.TempDir(), "mini-repos")
	miniWorktrees := filepath.Join(t.TempDir(), "mini-worktrees")
	miniPeerSrv, err := peer.NewRelayServer(peer.ServerConfig{
		Store:            miniStore,
		Manager:          miniMgr,
		ReposBaseDir:     miniRepos,
		WorktreesBaseDir: miniWorktrees,
		PeerName:         "mini",
	})
	if err != nil {
		t.Fatalf("NewRelayServer: %v", err)
	}
	defer miniPeerSrv.Close()
	if miniPeerSrv.Port() != 0 || miniPeerSrv.Addr() != "" {
		t.Fatalf("relay-only peer server must not bind TCP port: port=%d addr=%q", miniPeerSrv.Port(), miniPeerSrv.Addr())
	}

	laptopAgent, err := remote.StartAgent(laptopMgr, remote.AgentConfig{
		ServerURL: relayTS.URL,
		HostToken: "hub-e2e-secret",
		PeerName:  "laptop",
		PeerID:    "p_laptop_relay",
	})
	if err != nil {
		t.Fatalf("start laptop agent: %v", err)
	}
	defer laptopAgent.Stop()

	miniAgent, err := remote.StartAgent(miniMgr, remote.AgentConfig{
		ServerURL: relayTS.URL,
		HostToken: "hub-e2e-secret",
		PeerName:  "mini",
		PeerID:    "p_mini_relay",
		OnPeerBridge: func(ctx context.Context, conn net.Conn, fromID, fromName string) {
			miniPeerSrv.ServeRelayConn(ctx, conn, fromID, fromName)
		},
	})
	if err != nil {
		t.Fatalf("start mini agent: %v", err)
	}
	defer miniAgent.Stop()

	// 3. Laptop automatically discovers mini over the relay.
	waitUntil(t, 5*time.Second, "laptop discovers mini via relay", func() bool {
		ps := laptopAgent.RelayPeers()
		return len(ps) == 1 && ps[0].Name == "mini"
	})
	rp := laptopAgent.RelayPeers()[0]
	miniPeer := store.PeerRecord{
		ID:   rp.PeerID,
		Name: rp.Name,
		URL:  peer.FormatRelayPeerURL(rp.TunnelID),
	}

	// Register process-wide dialer (so ForkToPeer and PingPeerList use it transparently).
	peer.SetRelayDialer(laptopAgent.DialPeerConn)
	t.Cleanup(func() { peer.SetRelayDialer(nil) })

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 4. Ping / Info over relay.
	cl := peer.NewClient()
	info, err := cl.Info(ctx, miniPeer)
	if err != nil {
		t.Fatalf("Info over relay: %v", err)
	}
	if info.PeerName != "mini" {
		t.Fatalf("expected peer name mini, got %q", info.PeerName)
	}

	pingRes := peer.PingPeerList(laptopStore, []store.PeerRecord{miniPeer}, cl)
	if len(pingRes) != 1 || pingRes[0].Err != nil || pingRes[0].Version == "" {
		t.Fatalf("PingPeerList over relay failed: %+v", pingRes)
	}

	// 5. Create a local git repo on laptop with an uncommitted dirty file, then ForkToPeer over relay!
	repoDir := filepath.Join(t.TempDir(), "demo-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	runGitTest(t, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("hello relay\n"), 0o644); err != nil {
		t.Fatalf("write readme: %v", err)
	}
	runGitTest(t, repoDir, "add", "README.md")
	runGitTest(t, repoDir, "commit", "-m", "initial commit")
	// Add uncommitted dirty change to test WIP bundle transfer through WSS bridge.
	if err := os.WriteFile(filepath.Join(repoDir, "dirty.txt"), []byte("wip-over-relay\n"), 0o644); err != nil {
		t.Fatalf("write dirty: %v", err)
	}

	forkResp, err := peer.ForkToPeer(ctx, laptopMgr, miniPeer, manager.ForkRequest{
		Cwd:            repoDir,
		Name:           "relay-feature",
		Harness:        core.HarnessClaude,
		PermissionMode: core.PermAsk,
	}, "isolated", "")
	if err != nil {
		t.Fatalf("ForkToPeer over relay: %v", err)
	}
	if forkResp.TaskID == "" || forkResp.Cwd == "" {
		t.Fatalf("unexpected fork response: %+v", forkResp)
	}

	// Verify dirty file landed in mini's materialized worktree and task records laptop's relay identity.
	gotDirty, err := os.ReadFile(filepath.Join(forkResp.Cwd, "dirty.txt"))
	if err != nil || string(gotDirty) != "wip-over-relay\n" {
		t.Fatalf("dirty file not materialized on mini: content=%q err=%v", string(gotDirty), err)
	}
	miniSnap, ok := miniMgr.Snapshot(forkResp.TaskID)
	if !ok {
		t.Fatalf("forked task %s missing on mini", forkResp.TaskID)
	}
	wantSourceID := "relay:" + laptopAgent.Status().TunnelID
	if miniSnap.Task.ForkedFrom == nil || miniSnap.Task.ForkedFrom.SourcePeer != "laptop" || miniSnap.Task.ForkedFrom.SourcePeerID != wantSourceID {
		t.Fatalf("unexpected ForkedFrom attribution: %+v (want source_peer_id=%q)", miniSnap.Task.ForkedFrom, wantSourceID)
	}

	// 6. ListTasks over relay should return our forked task.
	tasksResp, err := cl.ListTasks(ctx, miniPeer)
	if err != nil {
		t.Fatalf("ListTasks over relay: %v", err)
	}
	if len(tasksResp.Tasks) != 1 || tasksResp.Tasks[0].TaskID != forkResp.TaskID {
		t.Fatalf("unexpected remote tasks: %+v", tasksResp.Tasks)
	}

	// 7. Make a commit on mini's fork worktree and pull delta back to laptop over relay!
	if err := os.WriteFile(filepath.Join(forkResp.Cwd, "mini_work.txt"), []byte("done on mini\n"), 0o644); err != nil {
		t.Fatalf("write mini_work: %v", err)
	}
	runGitTest(t, forkResp.Cwd, "add", "mini_work.txt")
	runGitTest(t, forkResp.Cwd, "commit", "-m", "work on mini")

	bundlePath, _, hasChanges, err := cl.ExportDelta(ctx, miniPeer, forkResp.TaskID, "")
	if err != nil {
		t.Fatalf("ExportDelta over relay: %v", err)
	}
	if !hasChanges || bundlePath == "" {
		t.Fatalf("expected delta changes from mini")
	}
	defer os.Remove(bundlePath)

	localBranch, err := peer.FetchDeltaBundle(ctx, repoDir, bundlePath, "mini", forkResp.TaskID)
	if err != nil {
		t.Fatalf("FetchDeltaBundle: %v", err)
	}
	gotMiniFile := runGitTest(t, repoDir, "show", localBranch+":mini_work.txt")
	if gotMiniFile != "done on mini" {
		t.Fatalf("unexpected pulled file content: %q", gotMiniFile)
	}

	// 8. Live /api/peer/ws (/peer view) over relay WSS bridge!
	sc, err := cl.DialStream(ctx, miniPeer, forkResp.TaskID)
	if err != nil {
		t.Fatalf("DialStream over relay: %v", err)
	}
	defer sc.Close()

	select {
	case frame, ok := <-sc.Frames():
		if !ok {
			t.Fatalf("peer stream closed before initial state: err=%v", sc.Err())
		}
		if frame.Type != "state" || frame.PeerName != "mini" || frame.SelectedTaskID != forkResp.TaskID {
			t.Fatalf("unexpected initial peer stream state: %+v", frame)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for initial peer stream frame over relay")
	}

	// 9. A prompt with a screenshot-sized image crosses the relay (64 KiB tunnel frames) whole.
	agent := &relayImageCatcher{events: make(chan core.Event, 16)}
	miniMgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return agent, nil })
	shot := make([]byte, 6<<20)
	if _, err := rand.Read(shot); err != nil {
		t.Fatal(err)
	}
	copy(shot, "\x89PNG\r\n\x1a\n")
	if err := sc.Send(peer.StreamAction{Type: "send_prompt_images", TaskID: forkResp.TaskID, Text: "over the relay", Images: []peer.StreamImage{{Name: "shot.png", Data: shot}}}); err != nil {
		t.Fatalf("send image prompt over relay: %v", err)
	}
	waitUntil(t, 20*time.Second, "mini's session gets the image prompt", func() bool { return agent.got() != nil })
	atts := agent.got()
	if len(atts) != 1 {
		t.Fatalf("mini's session got %d images", len(atts))
	}
	if b, err := os.ReadFile(atts[0].Path); err != nil || !bytes.Equal(b, shot) {
		t.Fatalf("the image saved on mini differs from the one sent (err %v)", err)
	}
}

// relayImageCatcher is an agent that keeps the first prompt's images.
type relayImageCatcher struct {
	events chan core.Event
	mu     sync.Mutex
	atts   []core.Attachment
}

func (c *relayImageCatcher) Harness() core.Harness     { return core.HarnessClaude }
func (c *relayImageCatcher) Events() <-chan core.Event { return c.events }
func (c *relayImageCatcher) Start(context.Context, adapter.StartOptions) (string, error) {
	return "native-1", nil
}
func (c *relayImageCatcher) Resume(context.Context, string, adapter.StartOptions) error { return nil }
func (c *relayImageCatcher) Cancel(context.Context) error                               { return nil }
func (c *relayImageCatcher) Respond(context.Context, core.InputDecision) error          { return nil }
func (c *relayImageCatcher) Close() error                                               { return nil }
func (c *relayImageCatcher) Prompt(ctx context.Context, text string) error {
	return c.PromptMultimodal(ctx, text, nil)
}
func (c *relayImageCatcher) PromptMultimodal(_ context.Context, _ string, atts []core.Attachment) error {
	c.mu.Lock()
	if c.atts == nil {
		c.atts = append([]core.Attachment{}, atts...)
	}
	c.mu.Unlock()
	return nil
}

func (c *relayImageCatcher) got() []core.Attachment {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.atts
}

func TestParseRelayTargetIDStrict(t *testing.T) {
	if id, ok := peer.ParseRelayTargetID("dxh-relay://tunAbc_123-4"); !ok || id != "tunAbc_123-4" {
		t.Fatalf("expected valid canonical relay URL, got id=%q ok=%v", id, ok)
	}
	for _, bad := range []string{
		"dxh-relay://tunAbc123#frag",
		"dxh-relay://tunAbc123?",
		"dxh-relay://tunAbc123?a=1",
		"dxh-relay://tunAbc123/",
		"dxh-relay://tunAbc123/path",
		"dxh-relay://user@tunAbc123",
		"dxh-relay://tunAbc123:8080",
		"dxh-relay://short",
	} {
		if id, ok := peer.ParseRelayTargetID(bad); ok {
			t.Fatalf("expected %q to be rejected, got id=%q", bad, id)
		}
	}
}

func TestServeRelayConnCloseUnblocksIdlePipe(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	srv, err := peer.NewRelayServer(peer.ServerConfig{Store: st, Manager: mgr, PeerName: "mini"})
	if err != nil {
		t.Fatalf("NewRelayServer: %v", err)
	}

	c1, c2 := net.Pipe()
	defer c2.Close()

	done := make(chan struct{})
	go func() {
		srv.ServeRelayConn(context.Background(), c1, "relay:tunA1234", "laptop")
		close(done)
	}()

	time.Sleep(40 * time.Millisecond)
	closeDone := make(chan struct{})
	go func() {
		_ = srv.Close()
		close(closeDone)
	}()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("ServeRelayConn did not exit after Server.Close()")
	}
	select {
	case <-closeDone:
	case <-time.After(3 * time.Second):
		t.Fatal("Server.Close() hung waiting for idle relay conn")
	}
}

func TestRelayPeerMaxPermissionPreservedAcrossDottedAndDisambiguatedAliases(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}

	// Configure a PermAsk ceiling for "office.lab" in SQLite.
	if err := st.CreatePeer(store.PeerRecord{
		ID:            "p_office",
		Name:          "office.lab",
		MaxPermission: core.PermAsk,
		CreatedAt:     time.Now(),
	}); err != nil {
		t.Fatalf("CreatePeer: %v", err)
	}

	srv, err := peer.NewRelayServer(peer.ServerConfig{
		Store:    st,
		Manager:  mgr,
		PeerName: "mini",
		OnUpdate: func(context.Context, peer.UpdatePeerRequest) (peer.UpdatePeerResponse, error) {
			return peer.UpdatePeerResponse{UpToDate: true}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewRelayServer: %v", err)
	}
	defer srv.Close()

	// Both exact dotted name "office.lab" and collision-disambiguated "office.lab-2" must stay capped at PermAsk
	// (so POST /api/peer/update is refused with 403).
	for _, alias := range []string{"office.lab", "office.lab-2"} {
		cl := peer.NewClientWithRelayDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			a, b := net.Pipe()
			go srv.ServeRelayConn(ctx, b, "relay:tunOffice1", alias)
			return a, nil
		})
		_, err := cl.Update(context.Background(), store.PeerRecord{
			ID:   "relay:tunOffice1",
			Name: alias,
			URL:  peer.FormatRelayPeerURL("tunOffice1"),
		}, peer.UpdatePeerRequest{CheckOnly: true})
		if err == nil || !strings.Contains(err.Error(), "403") {
			t.Fatalf("alias %q bypassed max_permission=ask ceiling on /api/peer/update: err=%v", alias, err)
		}
	}
}
