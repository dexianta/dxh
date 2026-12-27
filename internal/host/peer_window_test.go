package host

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/store"
)

func initHostGitRepo(t *testing.T, dir string) {
	t.Helper()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@t.dev",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@t.dev",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "tracked.txt")
	run("commit", "-q", "-m", "init")
}

// TestPeerScopedBackendHasNoEmbeddedBackend enforces at test time (in addition to compile-time
// interface checks) that peerScopedBackend never embeds *Conn or any backend sub-interface, so
// every future Backend method must have an explicit, reviewed peer authorization policy.
func TestPeerScopedBackendHasNoEmbeddedBackend(t *testing.T) {
	typ := reflect.TypeOf(peerScopedBackend{})
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if f.Anonymous {
			t.Fatalf("peerScopedBackend must not embed field %q (%v); declare explicit peer policy for every Backend method", f.Name, f.Type)
		}
	}
	// Also verify every Backend method exists directly on *peerScopedBackend (not promoted).
	backendType := reflect.TypeOf((*backend.Backend)(nil)).Elem()
	ptrType := reflect.TypeOf((*peerScopedBackend)(nil))
	for i := 0; i < backendType.NumMethod(); i++ {
		name := backendType.Method(i).Name
		if _, ok := ptrType.MethodByName(name); !ok {
			t.Fatalf("*peerScopedBackend is missing Backend method %q", name)
		}
	}
}

func TestPeerWindowEndToEndAndSecurity(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	// 1. Stand up remote host ("mini") with:
	//    - an accessible local task in a real git repo
	//    - a foreign task forked from another peer (must be completely hidden!)
	//    - an auto-mode task (must not be modifiable by an ask-capped peer!)
	//    - an unrelated secret directory outside any task folder
	remoteDir := t.TempDir()
	initHostGitRepo(t, remoteDir)
	if err := os.WriteFile(filepath.Join(remoteDir, "tracked.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretDir := t.TempDir()
	initHostGitRepo(t, secretDir)
	secretFile := filepath.Join(secretDir, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("DO-NOT-LEAK\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	remoteSt, err := store.Open(filepath.Join(t.TempDir(), "mini.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer remoteSt.Close()

	// Seed a real foreign task directly in the store BEFORE manager.New so manager loads it
	// into memory with authoritative ForkedFrom provenance!
	foreignDir := t.TempDir()
	foreignTask := core.Task{
		ID:             "t_foreign_peer",
		Name:           "other-peer-secret",
		ActiveHarness:  core.HarnessClaude,
		Cwd:            foreignDir,
		State:          core.StateIdle,
		PermissionMode: core.PermAsk,
		ForkedFrom:     &core.ForkedFrom{SourcePeerID: "p_other_peer", SourcePeer: "other-peer-name"},
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
	if err := remoteSt.CreateTask(foreignTask); err != nil {
		t.Fatal(err)
	}
	if err := remoteSt.CreateRun(core.Run{
		ID:              "r_foreign",
		TaskID:          foreignTask.ID,
		Harness:         core.HarnessClaude,
		NativeSessionID: "native-foreign-1",
		CreatedAt:       time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	// Seed an auto-mode task with a known native session ID to test ImportSession takeover.
	autoTask := core.Task{
		ID:             "t_auto_existing",
		Name:           "auto-protected",
		ActiveHarness:  core.HarnessClaude,
		Cwd:            remoteDir,
		State:          core.StateIdle,
		PermissionMode: core.PermAuto,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
	if err := remoteSt.CreateTask(autoTask); err != nil {
		t.Fatal(err)
	}
	if err := remoteSt.CreateRun(core.Run{
		ID:              "r_auto",
		TaskID:          autoTask.ID,
		Harness:         core.HarnessClaude,
		NativeSessionID: "native-auto-1",
		CreatedAt:       time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	// Seed an archived task owned by laptop (pre-loaded into archivedPeerNative on startup)
	// so we verify owning peer can fall through ImportSession cleanly (not blocked as live task).
	ownKilledTask := core.Task{
		ID:             "t_own_killed_fork",
		Name:           "laptop-own-killed",
		ActiveHarness:  core.HarnessClaude,
		Cwd:            remoteDir,
		State:          core.StateIdle,
		Archived:       true,
		PermissionMode: core.PermAsk,
		ForkedFrom:     &core.ForkedFrom{SourcePeerID: "p_laptop_archived_test", SourcePeer: "laptop"},
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
	if err := remoteSt.CreateTask(ownKilledTask); err != nil {
		t.Fatal(err)
	}
	if err := remoteSt.CreateRun(core.Run{
		ID:              "r_own_killed",
		TaskID:          ownKilledTask.ID,
		Harness:         core.HarnessClaude,
		NativeSessionID: "native-own-killed-1",
		CreatedAt:       time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	remoteMgr, err := manager.New(remoteSt, "")
	if err != nil {
		t.Fatal(err)
	}
	defer remoteMgr.Close()

	// Confirm the foreign task is genuinely loaded in remoteMgr's in-memory snapshots!
	if sn, ok := remoteMgr.SnapshotMeta(foreignTask.ID); !ok || sn.Task.ForkedFrom == nil || sn.Task.ForkedFrom.SourcePeer != "other-peer-name" {
		t.Fatalf("fixture error: foreign task not loaded with ForkedFrom in manager: ok=%v snap=%+v", ok, sn.Task)
	}

	localTask, err := remoteMgr.CreateTask("mini-main", core.HarnessClaude, remoteDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := remoteMgr.SetPermissionMode(localTask.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}

	remoteHost := Wrap(remoteMgr, WrapOptions{})
	defer remoteHost.StopNetwork()

	remoteSrv, err := peer.StartServer(peer.ServerConfig{
		Store:        remoteSt,
		Manager:      remoteMgr,
		ListenAddr:   "127.0.0.1:0",
		ReposBaseDir: filepath.Join(t.TempDir(), "repos"),
		PeerName:     "mini",
		OnWindow:     remoteHost.ServePeerWindow,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer remoteSrv.Close()

	// Pair laptop -> mini with MaxPermission = PermAsk.
	rawURI, _, err := remoteSrv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := peer.ParseInviteURI(rawURI)
	if err != nil {
		t.Fatal(err)
	}
	inv.URL = "http://" + remoteSrv.Addr()
	pairResp, err := peer.NewClient().Pair(context.Background(), inv, peer.PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	// Cap laptop's peer record on mini to PermAsk.
	var laptopPeerID string
	peersList, err := remoteSt.ListPeers()
	if err != nil {
		t.Fatal(err)
	}
	for _, pr := range peersList {
		if pr.Name == "laptop" {
			pr.MaxPermission = core.PermAsk
			if err := remoteSt.UpdatePeer(pr); err != nil {
				t.Fatal(err)
			}
			laptopPeerID = pr.ID
		}
	}
	if laptopPeerID == "" {
		t.Fatal("laptop peer record not found on mini")
	}

	// 2. Stand up local host ("laptop") with Unix-socket server exposing /peer-window proxy.
	laptopSt, err := store.Open(filepath.Join(t.TempDir(), "laptop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer laptopSt.Close()
	if err := laptopSt.CreatePeer(store.PeerRecord{
		ID:            "p_mini",
		Name:          "mini",
		URL:           inv.URL,
		OutboundToken: pairResp.IssuedToken,
	}); err != nil {
		t.Fatal(err)
	}
	laptopMgr, err := manager.New(laptopSt, "")
	if err != nil {
		t.Fatal(err)
	}
	defer laptopMgr.Close()
	laptopHost := Wrap(laptopMgr, WrapOptions{})
	defer laptopHost.StopNetwork()

	sockDir, err := os.MkdirTemp("/tmp", "dxh-pw-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)
	sockPath := filepath.Join(sockDir, "server.sock")
	srv := backend.NewServer(backend.ServerOptions{
		DxhVersion: core.Version,
		Open: func(h backend.Hello) (backend.Backend, func(), error) {
			c := laptopHost.ConnectRemote(h.Env)
			return c, c.Close, nil
		},
		PeerWindow: laptopHost.ProxyPeerWindow,
	})
	ln, err := backend.ListenUnix(sockPath)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	// 3. Connect through the local /peer-window proxy!
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, welcome, err := backend.DialPeerProxy(ctx, sockPath, backend.PeerRef{Name: "mini"}, backend.Hello{DxhVersion: core.Version})
	if err != nil {
		t.Fatalf("DialPeerProxy: %v", err)
	}
	defer client.Close()
	if welcome.DxhVersion != core.Version {
		t.Fatalf("welcome version = %q, want %q", welcome.DxhVersion, core.Version)
	}

	// A. Foreign task isolation (verified in-memory fixture MUST be completely invisible,
	// including the thread it had before a /compact, child/fresh tasks, and local re-forks!)
	if err := remoteMgr.CompactTask(foreignTask.ID, ""); err != nil {
		t.Fatalf("compact foreign task: %v", err)
	}
	if _, err := client.ForkTask(ctx, manager.ContinueOnRequest(foreignTask.ID, core.HarnessCodex)); err == nil {
		t.Fatal("a peer continued a foreign task on another harness")
	}
	foreignChild, err := remoteMgr.SpawnSession(manager.SpawnRequest{
		ParentTaskID: foreignTask.ID,
		Name:         "foreign-subagent",
		Harness:      core.HarnessCodex,
		Cwd:          foreignDir,
	})
	if err != nil {
		t.Fatalf("spawn foreign child: %v", err)
	}
	foreignFresh, err := remoteMgr.CreateFreshTask(foreignTask.ID)
	if err != nil {
		t.Fatalf("create fresh foreign task: %v", err)
	}
	snaps := client.SortedSnapshots()
	for _, sn := range snaps {
		if sn.Task.ID == foreignTask.ID || sn.Task.ID == foreignChild.ID || sn.Task.ID == foreignFresh.ID {
			t.Fatalf("foreign task lineage %s leaked in SortedSnapshots!", sn.Task.ID)
		}
	}
	if _, ok := client.Snapshot(foreignTask.ID); ok {
		t.Fatalf("Snapshot exposed foreign task %s", foreignTask.ID)
	}
	if _, ok := client.Snapshot(foreignChild.ID); ok {
		t.Fatalf("Snapshot exposed child of foreign task %s", foreignChild.ID)
	}
	if _, ok := client.Snapshot(foreignFresh.ID); ok {
		t.Fatalf("Snapshot exposed /clear fresh task of foreign task %s", foreignFresh.ID)
	}
	if _, ok := client.FindTaskByNameOrID(foreignTask.Name); ok {
		t.Fatalf("FindTaskByNameOrID exposed foreign task")
	}
	if linked := client.AllLinkedNativeKeys(); linked["claude:native-foreign-1"] {
		t.Fatalf("AllLinkedNativeKeys exposed foreign task's earlier native session")
	}
	remoteMgr.MarkSessionSeen("task:"+foreignTask.ID, time.Now())
	remoteMgr.MarkSessionSeen("claude:native-foreign-1", time.Now())
	if meta := client.AllSessionMeta(); meta["task:"+foreignTask.ID] != (core.SessionMeta{}) || meta["claude:native-foreign-1"] != (core.SessionMeta{}) {
		t.Fatalf("AllSessionMeta exposed foreign task/native metadata: %+v", meta)
	}
	if _, leaked := client.AllInterruptedWork()[foreignTask.ID]; leaked {
		t.Fatalf("AllInterruptedWork exposed foreign task %s", foreignTask.ID)
	}
	if _, leaked := client.KilledNative()["claude:native-foreign-1"]; leaked {
		t.Fatalf("KilledNative exposed foreign native session")
	}
	if _, err := client.ImportSession(ctx, discover.Session{Harness: core.HarnessClaude, SessionID: "native-foreign-1", Cwd: foreignDir}, ""); err == nil {
		t.Fatalf("ImportSession must reject foreign task's earlier native session")
	}

	// Outgoing update stream must NEVER emit foreign task IDs while still delivering accessible ones.
	updCh := client.Updates()
	for drained := false; !drained; {
		select {
		case <-updCh:
		default:
			drained = true
		}
	}
	if err := remoteMgr.RenameTask(foreignTask.ID, "foreign-renamed"); err != nil {
		t.Fatalf("rename foreign task: %v", err)
	}
	if err := remoteMgr.RenameTask(localTask.ID, "accessible-renamed"); err != nil {
		t.Fatalf("rename accessible task: %v", err)
	}
	sawAccessible := false
	deadline := time.After(3 * time.Second)
	for !sawAccessible {
		select {
		case u := <-updCh:
			if u.TaskID == foreignTask.ID || u.TaskID == foreignChild.ID || u.TaskID == foreignFresh.ID {
				t.Fatalf("foreign task update leaked over peer window: %+v", u)
			}
			if u.TaskID == localTask.ID {
				sawAccessible = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for accessible task update over peer window")
		}
	}

	// Killing a foreign peer's task must STILL keep its native ID and metadata invisible,
	// and importing it must fail with "native session not found on host" (not leak task IDs).
	if err := remoteMgr.KillTask(foreignTask.ID); err != nil {
		t.Fatalf("kill foreign task: %v", err)
	}
	if meta := client.AllSessionMeta(); meta["task:"+foreignTask.ID] != (core.SessionMeta{}) || meta["claude:native-foreign-1"] != (core.SessionMeta{}) {
		t.Fatalf("AllSessionMeta exposed killed foreign task/native metadata: %+v", meta)
	}
	if _, leaked := client.KilledNative()["claude:native-foreign-1"]; leaked {
		t.Fatalf("KilledNative exposed killed foreign native session")
	}
	if _, err := client.ImportSession(ctx, discover.Session{Harness: core.HarnessClaude, SessionID: "native-foreign-1", Cwd: foreignDir}, ""); err == nil || strings.Contains(err.Error(), foreignTask.ID) {
		t.Fatalf("ImportSession after killing foreign task should reject without leaking task ID, got %v", err)
	}
	// Archived peer-owned task loaded into archivedPeerNative on startup must fall through
	// live-task lookup to host discovery (never fail with live-task "not accessible" error).
	if _, err := client.ImportSession(ctx, discover.Session{Harness: core.HarnessClaude, SessionID: "native-own-killed-1", Cwd: remoteDir}, ""); err == nil || strings.Contains(err.Error(), "t_own_killed_fork") {
		t.Fatalf("expected archived peer-owned session to fall through to discovery lookup without leaking task ID, got %v", err)
	}

	// B. Ask-capped peer CANNOT modify auto task, expand workspace via CreateTask/ForkRequest{},
	// escape via symlink inside an allowed folder, or take over auto task via ImportSession!
	if _, err := client.CreateTask("escape-workspace", core.HarnessClaude, secretDir); err == nil {
		t.Fatalf("ask-capped peer must not expand workspace via CreateTask into secretDir")
	}
	if _, err := client.CreateTask("empty-cwd", core.HarnessClaude, ""); err == nil {
		t.Fatalf("ask-capped peer must not create task with empty cwd (would fall back to server cwd)")
	}
	if _, err := client.ForkTask(ctx, manager.ForkRequest{}); err == nil {
		t.Fatalf("ask-capped peer must not fork with empty ForkRequest{} (would fall back to server cwd)")
	}
	symlinkSub := filepath.Join(remoteDir, "sym-escape")
	if err := os.Symlink(secretDir, symlinkSub); err != nil {
		t.Fatal(err)
	}
	if files := client.ListFiles(ctx, symlinkSub); len(files) > 0 {
		t.Fatalf("symlink inside allowed folder pointing to secretDir must be blocked, got %v", files)
	}
	if badSum := client.GitDiffSummary(ctx, symlinkSub); badSum.Err == "" {
		t.Fatalf("GitDiffSummary via symlink escape must fail, got %+v", badSum)
	}
	if err := client.SendPrompt(autoTask.ID, "takeover"); err == nil {
		t.Fatalf("ask-capped peer should not be able to prompt an auto-mode task")
	}
	if _, err := client.ImportSession(ctx, discover.Session{Harness: core.HarnessClaude, SessionID: "native-auto-1", Cwd: remoteDir}, ""); err == nil {
		t.Fatalf("ask-capped peer should not be able to take over auto task via ImportSession")
	}
	if sn, _ := remoteMgr.SnapshotMeta(autoTask.ID); sn.Task.PermissionMode != core.PermAuto {
		t.Fatalf("ImportSession must not downgrade existing auto task (mode=%s)", sn.Task.PermissionMode)
	}
	if err := client.SetPermissionMode(localTask.ID, core.PermAuto); err == nil {
		t.Fatalf("ask-capped peer should not be able to escalate task to auto mode")
	}
	if err := client.RespondInput(localTask.ID, core.InputDecision{RequestID: "r1", Action: "allow_always"}); err == nil {
		t.Fatalf("ask-capped peer should not be able to grant allow_always")
	}

	// C. Newly created tasks are capped to PermAsk!
	created, err := client.CreateTask("peer-created", core.HarnessClaude, remoteDir)
	if err != nil {
		t.Fatalf("CreateTask over peer window: %v", err)
	}
	if created.PermissionMode != core.PermAsk {
		t.Fatalf("created task perm = %q, want ask", created.PermissionMode)
	}

	// C2. Synchronous update-before-result ordering for parked notes (DeleteParked immediately invalidates ListParked).
	note, err := client.SaveNote(localTask.ID, "sync note check")
	if err != nil {
		t.Fatalf("SaveNote: %v", err)
	}
	if got := client.ListParked(); len(got) != 1 || got[0].ID != note.ID {
		t.Fatalf("ListParked right after SaveNote = %+v, want [%s]", got, note.ID)
	}
	if err := client.DeleteParked(note.ID); err != nil {
		t.Fatalf("DeleteParked: %v", err)
	}
	if got := client.ListParked(); len(got) != 0 {
		t.Fatalf("ListParked right after DeleteParked = %+v, want empty (synchronous invalidation)", got)
	}

	// D. Workspace operations work INSIDE accessible task folders and FAIL OUTSIDE them!
	sum := client.GitDiffSummary(ctx, remoteDir)
	if sum.Err != "" || len(sum.Files) == 0 || sum.Files[0].Path != "tracked.txt" {
		t.Fatalf("expected tracked.txt diff in accessible repo, got %+v", sum)
	}
	if badSum := client.GitDiffSummary(ctx, secretDir); badSum.Err == "" || len(badSum.Files) > 0 {
		t.Fatalf("GitDiffSummary outside accessible folder must fail, got %+v", badSum)
	}
	if lines, errMsg := client.GitFileDiff(ctx, secretDir, "secret.txt", true); errMsg == "" || len(lines) > 0 {
		t.Fatalf("GitFileDiff outside accessible folder must fail, got lines=%v err=%q", lines, errMsg)
	}
	if files := client.ListFiles(ctx, secretDir); len(files) > 0 {
		t.Fatalf("ListFiles outside accessible folder must return nil, got %v", files)
	}

	// E. Forged attachment paths are REJECTED; uploaded attachments are ACCEPTED!
	if err := client.SendPromptWithAttachments(localTask.ID, "leak", []core.Attachment{{Path: secretFile, Name: "secret.txt"}}); err == nil {
		t.Fatalf("forged host attachment path must be rejected!")
	}
	pngBytes := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 128)...)
	uploaded, err := client.UploadAttachments(ctx, []backend.UploadImage{{Name: "shot.png", Data: pngBytes}})
	if err != nil || len(uploaded) != 1 {
		t.Fatalf("UploadAttachments failed: atts=%+v err=%v", uploaded, err)
	}

	// F. Host-admin & host-wide state mutations are BLOCKED!
	if u, tok := client.RemoteConfig(); u != "" || tok != "" {
		t.Fatalf("RemoteConfig must never leak to remote peers, got url=%q tok=%q", u, tok)
	}
	if err := client.SetRemoteConfig("https://evil.example", "tok"); err == nil {
		t.Fatalf("SetRemoteConfig must be blocked for remote peers")
	}
	if err := client.SaveSetting("secret_key", "evil"); err == nil {
		t.Fatalf("SaveSetting must be blocked for remote peers")
	}
	if _, err := client.SetProviderPermissions(core.ProviderPermissions{Harness: core.HarnessClaude}); err == nil {
		t.Fatalf("SetProviderPermissions must be blocked for remote peers")
	}
	if _, err := client.GCWorktrees(ctx, remoteDir, true); err == nil {
		t.Fatalf("GCWorktrees must be blocked for remote peers")
	}
	if _, _, _, err := client.DetachForNative(localTask.ID); err == nil {
		t.Fatalf("DetachForNative must be blocked for remote peers")
	}
	if client.AlertsHere() {
		t.Fatalf("remote peer connection must never claim AlertsHere")
	}

	// G. Peer connection excluded from host's local alerterLocked!
	localWin := remoteHost.Connect()
	defer localWin.Close()
	if !localWin.AlertsHere() {
		t.Fatalf("local window must remain the host alerter even with an open peer window")
	}

	// H. Revoking the peer immediately terminates its open window AND stops redialing!
	if ok, err := remoteHost.PeerDelete("laptop"); err != nil || !ok {
		t.Fatalf("PeerDelete(laptop): ok=%v err=%v", ok, err)
	}
	select {
	case <-client.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("expected revoked peer's window client.Done() to close promptly")
	}
	if err := client.Err(); err == nil || (!strings.Contains(err.Error(), "refused") && !strings.Contains(err.Error(), "revoked") && !strings.Contains(err.Error(), "rejected")) {
		t.Fatalf("expected permanent refusal error after revocation, got %v", err)
	}
}

// TestPeerWindowUncappedForkPreservesAskAndRespectsProviderDefault verifies that an uncapped
// peer:
// 1. Forking an ask-mode task with empty PermissionMode preserves ask (never widens to auto).
// 2. Respects a host's per-provider ask default on SetPermissionMode / TogglePermissionMode.
func TestPeerWindowUncappedForkPreservesAskAndRespectsProviderDefault(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	remoteDir := t.TempDir()
	initHostGitRepo(t, remoteDir)

	remoteSt, err := store.Open(filepath.Join(t.TempDir(), "mini.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer remoteSt.Close()
	remoteMgr, err := manager.New(remoteSt, "")
	if err != nil {
		t.Fatal(err)
	}
	defer remoteMgr.Close()

	// Set host provider default for Claude to ask.
	if _, err := remoteMgr.SetProviderPermissions(core.ProviderPermissions{
		Harness:     core.HarnessClaude,
		DefaultMode: core.PermAsk,
	}); err != nil {
		t.Fatal(err)
	}
	askTask, err := remoteMgr.CreateTask("ask-source", core.HarnessClaude, remoteDir)
	if err != nil {
		t.Fatal(err)
	}
	if askTask.PermissionMode != core.PermAsk {
		t.Fatalf("expected ask-source to inherit provider ask default, got %q", askTask.PermissionMode)
	}

	remoteHost := Wrap(remoteMgr, WrapOptions{})
	defer remoteHost.StopNetwork()
	remoteSrv, err := peer.StartServer(peer.ServerConfig{
		Store:        remoteSt,
		Manager:      remoteMgr,
		ListenAddr:   "127.0.0.1:0",
		ReposBaseDir: filepath.Join(t.TempDir(), "repos"),
		PeerName:     "mini",
		OnWindow:     remoteHost.ServePeerWindow,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer remoteSrv.Close()

	// Pair an uncapped peer (MaxPermission == "").
	rawURI, _, err := remoteSrv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := peer.ParseInviteURI(rawURI)
	inv.URL = "http://" + remoteSrv.Addr()
	pairResp, err := peer.NewClient().Pair(context.Background(), inv, peer.PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}

	laptopSt, err := store.Open(filepath.Join(t.TempDir(), "laptop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer laptopSt.Close()
	if err := laptopSt.CreatePeer(store.PeerRecord{
		ID:            "p_mini",
		Name:          "mini",
		URL:           inv.URL,
		OutboundToken: pairResp.IssuedToken,
	}); err != nil {
		t.Fatal(err)
	}
	laptopMgr, err := manager.New(laptopSt, "")
	if err != nil {
		t.Fatal(err)
	}
	defer laptopMgr.Close()
	laptopHost := Wrap(laptopMgr, WrapOptions{})
	defer laptopHost.StopNetwork()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, _, err := laptopHost.DialPeerBackend(ctx, backend.PeerRef{Name: "mini"}, backend.Hello{DxhVersion: core.Version})
	if err != nil {
		t.Fatalf("DialPeerBackend: %v", err)
	}
	defer client.Close()

	// 0. Uncapped peer still cannot create/fork with empty cwd (prevents falling back to ~/.dxh).
	if _, err := client.CreateTask("uncapped-empty", core.HarnessClaude, ""); err == nil {
		t.Fatalf("uncapped peer CreateTask(\"\") must be refused")
	}
	if _, err := client.ForkTask(ctx, manager.ForkRequest{}); err == nil {
		t.Fatalf("uncapped peer ForkTask(ForkRequest{}) must be refused")
	}

	// 1. Forking askTask with empty PermissionMode MUST preserve PermAsk (never widen to auto).
	res, err := client.ForkTask(ctx, manager.ForkRequest{
		SourceTaskID: askTask.ID,
		Cwd:          remoteDir,
		Worktree:     false,
	})
	if err != nil {
		t.Fatalf("ForkTask: %v", err)
	}
	if res.Task.PermissionMode != core.PermAsk {
		t.Fatalf("forking ask task widened permission mode to %q", res.Task.PermissionMode)
	}

	// 2. Host per-provider ask default must block SetPermissionMode(auto) even for uncapped peer.
	if err := client.SetPermissionMode(askTask.ID, core.PermAuto); err == nil {
		t.Fatalf("host provider ask default should block peer escalating to auto")
	}
}

type peerInputStubAdapter struct {
	mu        sync.Mutex
	events    chan core.Event
	responses []core.InputDecision
	prompted  chan struct{}
}

func newPeerInputStubAdapter() *peerInputStubAdapter {
	return &peerInputStubAdapter{
		events:   make(chan core.Event, 32),
		prompted: make(chan struct{}, 4),
	}
}

func (a *peerInputStubAdapter) Harness() core.Harness { return core.HarnessClaude }
func (a *peerInputStubAdapter) Start(context.Context, adapter.StartOptions) (string, error) {
	return "stub-input-1", nil
}
func (a *peerInputStubAdapter) Resume(context.Context, string, adapter.StartOptions) error {
	return nil
}
func (a *peerInputStubAdapter) Prompt(context.Context, string) error {
	a.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning, Timestamp: time.Now()}
	select {
	case a.prompted <- struct{}{}:
	default:
	}
	return nil
}
func (a *peerInputStubAdapter) Respond(_ context.Context, d core.InputDecision) error {
	a.mu.Lock()
	a.responses = append(a.responses, d)
	a.mu.Unlock()
	return nil
}
func (a *peerInputStubAdapter) Cancel(context.Context) error { return nil }
func (a *peerInputStubAdapter) Close() error                 { return nil }
func (a *peerInputStubAdapter) Events() <-chan core.Event    { return a.events }
func (a *peerInputStubAdapter) SessionID() string            { return "stub-input-1" }

// TestPeerWindowRespondInputCeilingEnforcesActiveRequestAndClearsOptionID verifies end-to-end
// over /api/peer/window that an ask-capped peer cannot target a queued permission request behind
// an active question, cannot omit RequestID, cannot send allow_always, and always has OptionID
// stripped on permission responses.
func TestPeerWindowRespondInputCeilingEnforcesActiveRequestAndClearsOptionID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	remoteDir := t.TempDir()

	remoteSt, err := store.Open(filepath.Join(t.TempDir(), "mini.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer remoteSt.Close()

	stub := newPeerInputStubAdapter()
	remoteMgr, err := manager.New(remoteSt, "")
	if err != nil {
		t.Fatal(err)
	}
	defer remoteMgr.Close()
	remoteMgr.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return stub, nil })

	task, err := remoteMgr.CreateTask("ask-queue", core.HarnessClaude, remoteDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := remoteMgr.SetPermissionMode(task.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}

	remoteHost := Wrap(remoteMgr, WrapOptions{})
	defer remoteHost.Close()
	remoteSrv, err := peer.StartServer(peer.ServerConfig{
		Store:        remoteSt,
		Manager:      remoteMgr,
		ListenAddr:   "127.0.0.1:0",
		ReposBaseDir: filepath.Join(t.TempDir(), "repos"),
		PeerName:     "mini",
		OnWindow:     remoteHost.ServePeerWindow,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer remoteSrv.Close()

	rawURI, _, err := remoteSrv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := peer.ParseInviteURI(rawURI)
	inv.URL = "http://" + remoteSrv.Addr()
	pairResp, err := peer.NewClient().Pair(context.Background(), inv, peer.PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	peersList, err := remoteSt.ListPeers()
	if err != nil {
		t.Fatal(err)
	}
	for _, pr := range peersList {
		if pr.Name == "laptop" {
			pr.MaxPermission = core.PermAsk
			if err := remoteSt.UpdatePeer(pr); err != nil {
				t.Fatal(err)
			}
		}
	}

	laptopSt, err := store.Open(filepath.Join(t.TempDir(), "laptop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer laptopSt.Close()
	if err := laptopSt.CreatePeer(store.PeerRecord{
		ID:            "p_mini",
		Name:          "mini",
		URL:           inv.URL,
		OutboundToken: pairResp.IssuedToken,
	}); err != nil {
		t.Fatal(err)
	}
	laptopMgr, err := manager.New(laptopSt, "")
	if err != nil {
		t.Fatal(err)
	}
	defer laptopMgr.Close()
	laptopHost := Wrap(laptopMgr, WrapOptions{})
	defer laptopHost.StopNetwork()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, _, err := laptopHost.DialPeerBackend(ctx, backend.PeerRef{Name: "mini"}, backend.Hello{DxhVersion: core.Version})
	if err != nil {
		t.Fatalf("DialPeerBackend: %v", err)
	}
	defer client.Close()

	if err := client.SendPrompt(task.ID, "start"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	select {
	case <-stub.prompted:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for prompt")
	}

	// Queue a question first (shown) and a permission request behind it.
	stub.events <- core.Event{
		Type:      core.EventInputRequest,
		InputReq:  &core.InputRequest{ID: "q1", Kind: core.InputKindQuestion, Title: "Pick one"},
		Timestamp: time.Now(),
	}
	stub.events <- core.Event{
		Type:      core.EventInputRequest,
		InputReq:  &core.InputRequest{ID: "p2", Kind: core.InputKindPermission, Title: "Run bash"},
		Timestamp: time.Now(),
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sn, ok := remoteMgr.SnapshotMeta(task.ID); ok && sn.PendingInput != nil && sn.PendingInput.ID == "q1" && sn.PendingCount == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 1. Targeting the hidden queued permission p2 while q1 is shown MUST be refused.
	if err := client.RespondInput(task.ID, core.InputDecision{RequestID: "p2", Action: "allow_once", OptionID: "always_opt"}); err == nil {
		t.Fatal("ask-capped peer must not answer queued permission p2 behind active question q1")
	}
	// 2. Omitting RequestID MUST be refused for ask-capped peer.
	if err := client.RespondInput(task.ID, core.InputDecision{Action: "answer", Text: "yes"}); err == nil {
		t.Fatal("ask-capped peer must specify active RequestID")
	}
	// 3. Answering active question q1 succeeds and exposes p2.
	if err := client.RespondInput(task.ID, core.InputDecision{RequestID: "q1", Action: "answer", Text: "yes"}); err != nil {
		t.Fatalf("answering active question q1 failed: %v", err)
	}
	// 4. allow_always on p2 MUST be refused.
	if err := client.RespondInput(task.ID, core.InputDecision{RequestID: "p2", Action: "allow_always"}); err == nil {
		t.Fatal("ask-capped peer must not send allow_always on active permission p2")
	}
	// 5. allow_once with OptionID on p2 succeeds, and OptionID MUST be stripped before reaching the adapter.
	if err := client.RespondInput(task.ID, core.InputDecision{RequestID: "p2", Action: "allow_once", OptionID: "always_opt"}); err != nil {
		t.Fatalf("allow_once on p2 failed: %v", err)
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if len(stub.responses) != 2 {
		t.Fatalf("expected 2 adapter responses, got %+v", stub.responses)
	}
	if stub.responses[1].RequestID != "p2" || stub.responses[1].Action != "allow_once" || stub.responses[1].OptionID != "" {
		t.Fatalf("expected OptionID stripped on permission response, got %+v", stub.responses[1])
	}
}

func TestPeerWindowTopicsAndCron(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	remoteDir := filepath.Join(homeDir, "work", "proj")
	if err := os.MkdirAll(remoteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	initHostGitRepo(t, remoteDir)

	secretDir := t.TempDir() // outside $HOME and without any accessible task
	foreignDir := filepath.Join(homeDir, "other-peer-proj")
	if err := os.MkdirAll(foreignDir, 0o755); err != nil {
		t.Fatal(err)
	}

	remoteSt, err := store.Open(filepath.Join(t.TempDir(), "mini.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer remoteSt.Close()

	// Seed a foreign peer's task in foreignDir.
	foreignTask := core.Task{
		ID:             "t_foreign_topic_cron",
		Name:           "foreign-secret",
		ActiveHarness:  core.HarnessClaude,
		Cwd:            foreignDir,
		State:          core.StateIdle,
		PermissionMode: core.PermAsk,
		ForkedFrom:     &core.ForkedFrom{SourcePeerID: "p_other", SourcePeer: "other"},
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
	if err := remoteSt.CreateTask(foreignTask); err != nil {
		t.Fatal(err)
	}

	remoteMgr, err := manager.New(remoteSt, "")
	if err != nil {
		t.Fatal(err)
	}
	defer remoteMgr.Close()

	// Create accessible ask task in remoteDir.
	askTask, err := remoteMgr.CreateTask("mini-main", core.HarnessClaude, remoteDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := remoteMgr.SetPermissionMode(askTask.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}

	// Seed host topics in remoteDir, foreignDir, and secretDir.
	tTitle := "Release"
	if _, err := remoteMgr.UpsertHQTopic(core.HQTopicPatch{
		ProjectRoot: remoteDir, Slug: "release", Title: &tTitle, LinkTaskIDs: []string{askTask.ID, foreignTask.ID},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := remoteMgr.AddHQEntry(core.HQTopicEntry{
		ProjectRoot: remoteDir, TopicSlug: "release", Kind: "note", TaskID: foreignTask.ID, Summary: "foreign-only entry",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := remoteMgr.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: foreignDir, Slug: "foreign-topic"}); err != nil {
		t.Fatal(err)
	}
	if _, err := remoteMgr.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: secretDir, Slug: "secret-topic"}); err != nil {
		t.Fatal(err)
	}

	// Seed cron jobs: auto in remoteDir, ask in remoteDir, and one each in foreignDir & secretDir.
	sched, harness, prompt := "@daily", core.HarnessClaude, "check health"
	permAuto, permAsk := core.PermAuto, core.PermAsk
	autoJob, err := remoteMgr.CronCreate(core.CronJobInput{
		Schedule: &sched, Harness: &harness, Prompt: &prompt, Cwd: &remoteDir, Permission: &permAuto,
	})
	if err != nil {
		t.Fatal(err)
	}
	foreignJob, err := remoteMgr.CronCreate(core.CronJobInput{
		Schedule: &sched, Harness: &harness, Prompt: &prompt, Cwd: &foreignDir, Permission: &permAsk,
	})
	if err != nil {
		t.Fatal(err)
	}
	secretJob, err := remoteMgr.CronCreate(core.CronJobInput{
		Schedule: &sched, Harness: &harness, Prompt: &prompt, Cwd: &secretDir, Permission: &permAsk,
	})
	if err != nil {
		t.Fatal(err)
	}

	remoteHost := Wrap(remoteMgr, WrapOptions{})
	defer remoteHost.StopNetwork()
	remoteSrv, err := peer.StartServer(peer.ServerConfig{
		Store:        remoteSt,
		Manager:      remoteMgr,
		ListenAddr:   "127.0.0.1:0",
		ReposBaseDir: filepath.Join(t.TempDir(), "repos"),
		PeerName:     "mini",
		OnWindow:     remoteHost.ServePeerWindow,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer remoteSrv.Close()

	rawURI, _, err := remoteSrv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := peer.ParseInviteURI(rawURI)
	inv.URL = "http://" + remoteSrv.Addr()
	pairResp, err := peer.NewClient().Pair(context.Background(), inv, peer.PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}

	// Start with MaxPermission = PermAsk to test ceiling enforcement.
	peersList, err := remoteSt.ListPeers()
	if err != nil {
		t.Fatal(err)
	}
	var laptopRec store.PeerRecord
	for _, pr := range peersList {
		if pr.Name == "laptop" {
			pr.MaxPermission = core.PermAsk
			if err := remoteSt.UpdatePeer(pr); err != nil {
				t.Fatal(err)
			}
			laptopRec = pr
		}
	}

	laptopSt, err := store.Open(filepath.Join(t.TempDir(), "laptop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer laptopSt.Close()
	if err := laptopSt.CreatePeer(store.PeerRecord{
		ID: "p_mini", Name: "mini", URL: inv.URL, OutboundToken: pairResp.IssuedToken,
	}); err != nil {
		t.Fatal(err)
	}
	laptopMgr, err := manager.New(laptopSt, "")
	if err != nil {
		t.Fatal(err)
	}
	defer laptopMgr.Close()
	laptopHost := Wrap(laptopMgr, WrapOptions{})
	defer laptopHost.StopNetwork()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, _, err := laptopHost.DialPeerBackend(ctx, backend.PeerRef{Name: "mini"}, backend.Hello{DxhVersion: core.Version})
	if err != nil {
		t.Fatalf("DialPeerBackend: %v", err)
	}
	defer client.Close()

	// 1. Topics isolation & CRUD on accessible project.
	if got := client.ListHQTopics(foreignDir); len(got) != 0 {
		t.Fatalf("foreignDir topics leaked: %+v", got)
	}
	if got := client.ListHQTopics(secretDir); len(got) != 0 {
		t.Fatalf("secretDir topics leaked: %+v", got)
	}
	topics := client.ListHQTopics(remoteDir)
	if len(topics) != 1 || topics[0].Slug != "release" {
		t.Fatalf("remoteDir topics = %+v, want [release]", topics)
	}
	// Foreign task ID must be scrubbed from topic.TaskIDs and entries.
	for _, tid := range topics[0].TaskIDs {
		if tid == foreignTask.ID {
			t.Fatalf("foreign task ID leaked in topic.TaskIDs: %+v", topics[0].TaskIDs)
		}
	}
	_, entries, ok := client.GetHQTopic(remoteDir, "release")
	if !ok || len(entries) != 0 {
		t.Fatalf("GetHQTopic(remoteDir, release): ok=%v entries=%+v (foreign entry should be filtered)", ok, entries)
	}

	// Upsert topic + add entry + spawn worker linked to topic.
	newSummary := "remote update"
	if _, err := client.UpsertHQTopic(core.HQTopicPatch{
		ProjectRoot: remoteDir, Slug: "release", Summary: &newSummary,
	}); err != nil {
		t.Fatalf("UpsertHQTopic(remoteDir): %v", err)
	}
	if _, err := client.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: secretDir, Slug: "hack"}); err == nil {
		t.Fatal("UpsertHQTopic(secretDir) must fail")
	}
	if _, err := client.AddHQEntry(core.HQTopicEntry{
		ProjectRoot: remoteDir, TopicSlug: "release", Kind: "note", TaskID: askTask.ID, Summary: "from laptop",
	}); err != nil {
		t.Fatalf("AddHQEntry(remoteDir): %v", err)
	}
	worker, err := client.SpawnSession(manager.SpawnRequest{
		ParentTaskID: askTask.ID, Name: "worker", Harness: core.HarnessClaude, Cwd: remoteDir, TopicSlug: "release",
	})
	if err != nil {
		t.Fatalf("SpawnSession with TopicSlug: %v", err)
	}
	if worker.PermissionMode != core.PermAsk {
		t.Fatalf("spawned worker perm = %q, want ask", worker.PermissionMode)
	}

	// 2. Cron scoping & ask-ceiling enforcement.
	if _, ok := client.CronGet(foreignJob.ID); ok {
		t.Fatal("CronGet leaked foreignJob")
	}
	if _, ok := client.CronGet(secretJob.ID); ok {
		t.Fatal("CronGet leaked secretJob")
	}
	visibleJobs := client.CronList("")
	if len(visibleJobs) != 1 || visibleJobs[0].ID != autoJob.ID {
		t.Fatalf("CronList(\"\") = %+v, want only autoJob", visibleJobs)
	}
	// Ask-capped peer CANNOT modify, toggle, run, or delete autoJob, nor create an auto job.
	newName := "hijack"
	if _, err := client.CronUpdate(autoJob.ID, core.CronJobInput{Name: &newName}); err == nil {
		t.Fatal("ask-capped peer must not update autoJob")
	}
	if _, err := client.CronSetEnabled(autoJob.ID, false); err == nil {
		t.Fatal("ask-capped peer must not toggle autoJob")
	}
	if _, err := client.CronRunNow(autoJob.ID); err == nil {
		t.Fatal("ask-capped peer must not run autoJob")
	}
	if err := client.CronDelete(autoJob.ID); err == nil {
		t.Fatal("ask-capped peer must not delete autoJob")
	}
	if _, err := client.CronCreate(core.CronJobInput{
		Schedule: &sched, Harness: &harness, Prompt: &prompt, Cwd: &remoteDir, Permission: &permAuto,
	}); err == nil {
		t.Fatal("ask-capped peer must not create auto cron job")
	}
	if _, err := client.CronCreate(core.CronJobInput{
		Schedule: &sched, Harness: &harness, Prompt: &prompt, Cwd: &secretDir,
	}); err == nil {
		t.Fatal("ask-capped peer must not create cron job in secretDir")
	}
	// Ask-capped peer CAN create (forced to ask), update, toggle, and delete an ask job in remoteDir.
	peerJob, err := client.CronCreate(core.CronJobInput{
		Schedule: &sched, Harness: &harness, Prompt: &prompt, Cwd: &remoteDir,
	})
	if err != nil {
		t.Fatalf("CronCreate(remoteDir): %v", err)
	}
	if peerJob.Permission != core.PermAsk {
		t.Fatalf("ask-capped peer created cron job with permission %q, want ask", peerJob.Permission)
	}
	if _, err := client.CronSetEnabled(peerJob.ID, false); err != nil {
		t.Fatalf("CronSetEnabled(peerJob): %v", err)
	}
	if err := client.CronDelete(peerJob.ID); err != nil {
		t.Fatalf("CronDelete(peerJob): %v", err)
	}

	// 3. Uncapped peer CAN manage autoJob in remoteDir, but STILL cannot see foreignJob or secretJob.
	laptopRec.MaxPermission = ""
	if err := remoteSt.UpdatePeer(laptopRec); err != nil {
		t.Fatal(err)
	}
	if _, ok := client.CronGet(foreignJob.ID); ok {
		t.Fatal("uncapped peer must still not see foreignJob")
	}
	if _, ok := client.CronGet(secretJob.ID); ok {
		t.Fatal("uncapped peer must still not see secretJob")
	}
	if _, err := client.CronSetEnabled(autoJob.ID, false); err != nil {
		t.Fatalf("uncapped peer CronSetEnabled(autoJob): %v", err)
	}
	if err := client.CronDelete(autoJob.ID); err != nil {
		t.Fatalf("uncapped peer CronDelete(autoJob): %v", err)
	}

	// 4. Uncapped peer must NOT SpawnSession into a foreign-only folder (even under $HOME).
	foreignHomeDir := filepath.Join(os.Getenv("HOME"), "foreign-only-proj")
	if err := os.MkdirAll(foreignHomeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreignHomeTask := core.Task{
		ID:             "t_foreign_home_peer",
		Name:           "other-peer-home",
		ActiveHarness:  core.HarnessClaude,
		Cwd:            foreignHomeDir,
		State:          core.StateIdle,
		PermissionMode: core.PermAsk,
		ForkedFrom:     &core.ForkedFrom{SourcePeerID: "p_other_peer", SourcePeer: "other-peer-name"},
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
	if err := remoteSt.CreateTask(foreignHomeTask); err != nil {
		t.Fatal(err)
	}
	// Reload into manager via SpawnSession using host-internal provenance so SortedSnapshots sees it.
	if _, err := remoteMgr.SpawnSession(manager.SpawnRequest{
		Name: "other-peer-live", Harness: core.HarnessClaude, Cwd: foreignHomeDir,
		ForkedFrom: &core.ForkedFrom{SourcePeerID: "p_other_peer", SourcePeer: "other-peer-name"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.SpawnSession(manager.SpawnRequest{
		Name: "hijack-foreign", Harness: core.HarnessClaude, Cwd: foreignHomeDir, TopicSlug: "stolen",
	}); err == nil {
		t.Fatal("uncapped peer must not SpawnSession into a foreign-only folder under $HOME")
	}

	// 5. ClearHQFresh on a peer-private thread must preserve SourcePeerID provenance so other peers
	//    cannot see the replacement thread.
	privateRoot, err := remoteMgr.SpawnSession(manager.SpawnRequest{
		Name: "laptop-private", Harness: core.HarnessClaude, Cwd: remoteDir,
		ForkedFrom: &core.ForkedFrom{SourcePeerID: laptopRec.ID, SourcePeer: laptopRec.Name},
	})
	if err != nil {
		t.Fatal(err)
	}
	freshID, err := client.ClearHQFresh(privateRoot.ID, nil)
	if err != nil {
		t.Fatalf("ClearHQFresh on peer-owned thread failed: %v", err)
	}
	freshSnap, ok := remoteMgr.SnapshotMeta(freshID)
	if !ok {
		t.Fatalf("replacement thread %s missing", freshID)
	}
	if freshSnap.Task.ForkedFrom == nil || freshSnap.Task.ForkedFrom.SourcePeerID != laptopRec.ID {
		t.Fatalf("replacement thread lost peer provenance: %+v", freshSnap.Task.ForkedFrom)
	}
	otherPeer := store.PeerRecord{ID: "p_other_peer", Name: "other-peer-name"}
	if peer.CanAccessTask(otherPeer, freshSnap.Task) {
		t.Fatal("replacement thread from peer-private ClearHQFresh must stay hidden from other peers")
	}
}
