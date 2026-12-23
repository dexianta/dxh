package peer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func initPeerTestRepo(t *testing.T, originURL string) string {
	t.Helper()
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	runG := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=tester",
			"GIT_AUTHOR_EMAIL=tester@example.com",
			"GIT_COMMITTER_NAME=tester",
			"GIT_COMMITTER_EMAIL=tester@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runG("init", "-b", "main")
	if originURL != "" {
		runG("remote", "add", "origin", originURL)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runG("add", ".")
	runG("commit", "-m", "initial commit")
	return dir
}

func startTestPeerNode(t *testing.T, name string) (*Server, *store.Store, *manager.Manager, string) {
	t.Helper()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	reposDir := filepath.Join(tmp, "repos")
	srv, err := StartServer(ServerConfig{
		Store:        st,
		Manager:      mgr,
		ListenAddr:   "127.0.0.1:0",
		ReposBaseDir: reposDir,
		PeerName:     name,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv, st, mgr, reposDir
}

func TestValidatePeerURL_And_RedirectRejection(t *testing.T) {
	allowed := []string{
		"http://127.0.0.1:8790",
		"http://localhost:8790",
		"http://100.64.12.34:8790",
		"http://mac-mini.tail1234.ts.net:8790",
		"https://peer.example.com",
	}
	for _, u := range allowed {
		if _, err := ValidatePeerURL(u); err != nil {
			t.Fatalf("expected %q allowed, got %v", u, err)
		}
	}
	blocked := []string{
		"http://192.168.1.10:8790",
		"http://example.com:8790",
		"ftp://127.0.0.1:8790",
	}
	for _, u := range blocked {
		if _, err := ValidatePeerURL(u); err == nil {
			t.Fatalf("expected %q rejected", u)
		}
	}

	// Verify Client refuses redirects so bearer tokens never leak.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:9999/steal", http.StatusFound)
	}))
	defer ts.Close()
	cl := NewClient()
	_, err := cl.Info(context.Background(), store.PeerRecord{URL: ts.URL, OutboundToken: "secret"})
	if err == nil || !strings.Contains(err.Error(), "redirects are not allowed") {
		t.Fatalf("expected redirect rejection error, got %v", err)
	}
}

func TestPeerPair_Revoke_Fork_Idempotency_CleanBase_And_PullBack(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	miniSrv, miniStore, miniMgr, _ := startTestPeerNode(t, "mini")
	client := NewClient()

	// 1. Mint one-time invite on mini & pair from laptop.
	rawURI, _, err := miniSrv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// Replace tailscale IP if detected with loopback for local test determinism.
	inv, err := ParseInviteURI(rawURI)
	if err != nil {
		t.Fatalf("ParseInviteURI(%q): %v", rawURI, err)
	}
	inv.URL = "http://" + miniSrv.Addr()

	// Duplicate/invalid caller name must not burn the invite.
	if _, err := client.Pair(ctx, inv, PairRequest{CallerName: "local"}); err == nil {
		t.Fatalf("expected reserved name 'local' rejected")
	}

	pairResp, err := client.Pair(ctx, inv, PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatalf("Pair failed: %v", err)
	}
	if pairResp.PeerName != "mini" || pairResp.IssuedToken == "" {
		t.Fatalf("unexpected PairResponse: %+v", pairResp)
	}

	// Second use of the same one-time invite MUST fail.
	if _, err := client.Pair(ctx, inv, PairRequest{CallerName: "intruder"}); err == nil {
		t.Fatalf("expected second use of single-use invite rejected")
	}

	miniPeer := store.PeerRecord{
		Name:          "mini",
		URL:           inv.URL,
		OutboundToken: pairResp.IssuedToken,
	}

	// Verify /api/peer/info works with issued per-peer token.
	info, err := client.Info(ctx, miniPeer)
	if err != nil || info.PeerName != "mini" {
		t.Fatalf("Info failed: %+v err=%v", info, err)
	}

	// 2. Dirty remote fork into isolated ~/.dxh/repos on mini.
	laptopRepo := initPeerTestRepo(t, "https://github.com/dexianta/sample.git")
	if err := os.WriteFile(filepath.Join(laptopRepo, "main.go"), []byte("package main\n// dirty edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(laptopRepo, "untracked.txt"), []byte("hello from laptop\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	snap, err := manager.SnapshotRepoState(ctx, laptopRepo, manager.SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	resRepo, err := client.ResolveRepo(ctx, miniPeer, ResolveRepoRequest{
		RepoName:   "sample",
		OriginURL:  snap.OriginURL,
		RootCommit: snap.RootCommit,
		BaseCommit: snap.BaseCommit,
	})
	if err != nil {
		t.Fatalf("ResolveRepo failed: %v", err)
	}
	if resRepo.IsolatedHasBase {
		t.Fatalf("expected isolated_has_base=false on fresh mini")
	}

	forkID := "fk_test_1"
	bundleRes, err := CreateForkBundle(ctx, snap, forkID, resRepo.IsolatedHasBase)
	if err != nil {
		t.Fatalf("CreateForkBundle failed: %v", err)
	}
	defer os.Remove(bundleRes.Path)
	if bundleRes.Mode != "full" {
		t.Fatalf("expected full bundle, got %q", bundleRes.Mode)
	}

	// Clamp receiver permission to PermAsk to verify receiver ceiling!
	pRec, err := miniStore.GetPeerByName("laptop")
	if err != nil {
		t.Fatal(err)
	}
	pRec.MaxPermission = core.PermAsk
	if err := miniStore.UpdatePeer(*pRec); err != nil {
		t.Fatal(err)
	}

	fb := core.ForkBundle{
		Version:        core.ForkBundleVersion,
		ForkID:         forkID,
		RepoName:       "sample",
		OriginURL:      snap.OriginURL,
		RootCommit:     snap.RootCommit,
		BaseCommit:     snap.BaseCommit,
		WIPCommit:      snap.WIPCommit,
		HasDirtyWIP:    snap.HasDirtyWIP,
		BundleMode:     bundleRes.Mode,
		Branch:         snap.Branch,
		Title:          "commute-task",
		HandoffContext: "Continue refactoring main.go",
		Harness:        core.HarnessCodex,
		PermissionMode: core.PermAuto, // sender asks auto -> mini must clamp to ask!
		Origin: core.ForkedFrom{
			SourcePeer:   "spoofed-name", // mini must overwrite from authenticated peer!
			SourceCwd:    laptopRepo,
			SourceRepo:   "sample",
			SourceBranch: snap.Branch,
		},
	}

	forkResp, err := client.SendFork(ctx, miniPeer, fb, bundleRes.Path)
	if err != nil {
		t.Fatalf("SendFork failed: %v", err)
	}
	if !forkResp.Isolated || forkResp.TaskID == "" || forkResp.Duplicate {
		t.Fatalf("unexpected ForkResponse: %+v", forkResp)
	}

	// Verify files restored cleanly on mini, authoritative lineage set, permission clamped!
	gotMain, err := os.ReadFile(filepath.Join(forkResp.Cwd, "main.go"))
	if err != nil || !strings.Contains(string(gotMain), "dirty edit") {
		t.Fatalf("remote main.go = %q (err=%v)", string(gotMain), err)
	}
	gotUntracked, err := os.ReadFile(filepath.Join(forkResp.Cwd, "untracked.txt"))
	if err != nil || string(gotUntracked) != "hello from laptop\n" {
		t.Fatalf("remote untracked.txt = %q (err=%v)", string(gotUntracked), err)
	}
	miniSnap, ok := miniMgr.Snapshot(forkResp.TaskID)
	if !ok {
		t.Fatalf("mini missing created task %s", forkResp.TaskID)
	}
	if miniSnap.Task.ForkedFrom == nil || miniSnap.Task.ForkedFrom.SourcePeer != "laptop" || miniSnap.Task.ForkedFrom.SourcePeerID != pRec.ID {
		t.Fatalf("expected authoritative lineage from 'laptop' (%s), got %+v", pRec.ID, miniSnap.Task.ForkedFrom)
	}
	if miniSnap.Task.PermissionMode != core.PermAsk {
		t.Fatalf("expected receiver ceiling PermAsk, got %s", miniSnap.Task.PermissionMode)
	}
	if miniSnap.Task.ParentTaskID != "" {
		t.Fatalf("expected empty ParentTaskID, got %q", miniSnap.Task.ParentTaskID)
	}

	// 3. Idempotent retry of same ForkID must NOT create a duplicate task!
	retryResp, err := client.SendFork(ctx, miniPeer, fb, bundleRes.Path)
	if err != nil {
		t.Fatalf("retry SendFork failed: %v", err)
	}
	if !retryResp.Duplicate || retryResp.TaskID != forkResp.TaskID {
		t.Fatalf("expected idempotent duplicate returning %s, got %+v", forkResp.TaskID, retryResp)
	}

	// 4. Clean fork when receiver already has base_commit -> bundle_mode="none" (no empty bundle error!).
	cleanRepo := initPeerTestRepo(t, "https://github.com/dexianta/sample.git")
	// Use laptopRepo reset cleanly so it shares the exact base commit mini already fetched.
	_, _ = manager.GitWithEnv(ctx, laptopRepo, nil, "checkout", "--", "main.go")
	_ = os.Remove(filepath.Join(laptopRepo, "untracked.txt"))
	_ = cleanRepo
	cleanSnap, err := manager.SnapshotRepoState(ctx, laptopRepo, manager.SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	resRepo2, err := client.ResolveRepo(ctx, miniPeer, ResolveRepoRequest{
		RepoName:   "sample",
		OriginURL:  cleanSnap.OriginURL,
		RootCommit: cleanSnap.RootCommit,
		BaseCommit: cleanSnap.BaseCommit,
	})
	if err != nil || !resRepo2.IsolatedHasBase {
		t.Fatalf("expected isolated_has_base=true after first fork, got %+v err=%v", resRepo2, err)
	}
	cleanBundle, err := CreateForkBundle(ctx, cleanSnap, "fk_clean_2", resRepo2.IsolatedHasBase)
	if err != nil {
		t.Fatalf("CreateForkBundle(clean) failed: %v", err)
	}
	if cleanBundle.Mode != "none" || cleanBundle.Path != "" {
		t.Fatalf("expected bundle_mode=none for clean fork with existing base, got %+v", cleanBundle)
	}
	fb2 := fb
	fb2.ForkID = "fk_clean_2"
	fb2.HasDirtyWIP = false
	fb2.WIPCommit = ""
	fb2.BundleMode = "none"
	fb2.Title = "clean-followup"
	forkResp2, err := client.SendFork(ctx, miniPeer, fb2, "")
	if err != nil {
		t.Fatalf("SendFork(bundle_mode=none) failed: %v", err)
	}
	if forkResp2.TaskID == "" || forkResp2.TaskID == forkResp.TaskID {
		t.Fatalf("unexpected second fork response: %+v", forkResp2)
	}

	// 5. Pull-back delta: make changes on mini's fork, export delta, fetch into laptopRepo!
	if err := os.WriteFile(filepath.Join(forkResp.Cwd, "commute_result.txt"), []byte("finished on mini\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tasksResp, err := client.ListTasks(ctx, miniPeer)
	if err != nil || len(tasksResp.Tasks) != 2 {
		t.Fatalf("expected 2 peer tasks owned by laptop, got %+v err=%v", tasksResp, err)
	}
	deltaPath, _, hasChanges, err := client.ExportDelta(ctx, miniPeer, forkResp.TaskID, snap.BaseCommit)
	if err != nil || !hasChanges || deltaPath == "" {
		t.Fatalf("ExportDelta failed: hasChanges=%v path=%q err=%v", hasChanges, deltaPath, err)
	}
	defer os.Remove(deltaPath)

	pulledBranch, err := FetchDeltaBundle(ctx, laptopRepo, deltaPath, "mini", "commute-task")
	if err != nil {
		t.Fatalf("FetchDeltaBundle failed: %v", err)
	}
	if !strings.HasPrefix(pulledBranch, "dxh/from-mini/") {
		t.Fatalf("unexpected pulled branch %q", pulledBranch)
	}
	// Verify file exists on pulledBranch without modifying laptop's checked-out branch!
	content, err := manager.GitReadOnly(ctx, laptopRepo, "show", pulledBranch+":commute_result.txt")
	if err != nil || content != "finished on mini" {
		t.Fatalf("pulled branch missing commute_result.txt: %q err=%v", content, err)
	}
	curBr, _ := manager.GitReadOnly(ctx, laptopRepo, "rev-parse", "--abbrev-ref", "HEAD")
	if curBr != "main" {
		t.Fatalf("laptop checked-out branch changed to %q", curBr)
	}

	// 6. Revocation: deleting 'laptop' on mini immediately revokes its inbound token!
	deleted, err := miniStore.DeletePeerByName("laptop")
	if err != nil || !deleted {
		t.Fatalf("DeletePeerByName failed: deleted=%v err=%v", deleted, err)
	}
	if _, err := client.Info(ctx, miniPeer); err == nil {
		t.Fatalf("expected revoked peer token to fail /api/peer/info")
	}
}

func TestPeerFork_ExistingAndNewDirModes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	miniSrv, miniStore, miniMgr, _ := startTestPeerNode(t, "mini")
	client := NewClient()

	rawURI, _, err := miniSrv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := ParseInviteURI(rawURI)
	inv.URL = "http://" + miniSrv.Addr()
	pairResp, err := client.Pair(ctx, inv, PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	miniPeer := store.PeerRecord{Name: "mini", URL: inv.URL, OutboundToken: pairResp.IssuedToken}

	origin := "https://github.com/dexianta/demo-existing.git"
	laptopRepo := initPeerTestRepo(t, origin)
	// mini's copy is a clone (same root commit), not a second `git init` whose root only
	// matches when both commits land in the same second.
	miniExistingRepo := filepath.Join(realTempDir(t), "demo-existing")
	gitT(t, filepath.Dir(miniExistingRepo), "clone", "--quiet", laptopRepo, miniExistingRepo)
	gitT(t, miniExistingRepo, "remote", "set-url", "origin", origin)
	// Register miniExistingRepo as a known task folder in mini's SQLite store.
	if _, err := miniMgr.CreateTask("mini-local", core.HarnessAgy, miniExistingRepo); err != nil {
		t.Fatal(err)
	}
	// Make a dirty edit on mini's main checkout to prove existing-mode fork never touches it.
	if err := os.WriteFile(filepath.Join(miniExistingRepo, "main.go"), []byte("package main\n// mini local wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Dirty edit on laptop.
	if err := os.WriteFile(filepath.Join(laptopRepo, "main.go"), []byte("package main\n// laptop fork edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := manager.SnapshotRepoState(ctx, laptopRepo, manager.SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}

	resRepo, err := client.ResolveRepo(ctx, miniPeer, ResolveRepoRequest{
		RepoName:   "demo-existing",
		OriginURL:  snap.OriginURL,
		RootCommit: snap.RootCommit,
		BaseCommit: snap.BaseCommit,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resRepo.Matches) != 1 || resRepo.Matches[0].Path != miniExistingRepo || resRepo.Matches[0].MatchBy != "origin" {
		t.Fatalf("expected existing match %q by origin, got %+v", miniExistingRepo, resRepo.Matches)
	}

	bRes, err := CreateForkBundle(ctx, snap, "fk_existing_1", false)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(bRes.Path)

	// Unapproved path for dest_mode=existing must be rejected (403).
	badFB := core.ForkBundle{
		Version:     core.ForkBundleVersion,
		ForkID:      "fk_existing_bad",
		RepoName:    "demo-existing",
		OriginURL:   snap.OriginURL,
		RootCommit:  snap.RootCommit,
		BaseCommit:  snap.BaseCommit,
		WIPCommit:   snap.WIPCommit,
		HasDirtyWIP: snap.HasDirtyWIP,
		BundleMode:  bRes.Mode,
		DestMode:    "existing",
		DestPath:    t.TempDir(),
		Title:       "bad-existing",
		Harness:     core.HarnessAgy,
	}
	if _, err := client.SendFork(ctx, miniPeer, badFB, bRes.Path); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected 403 for unapproved existing path, got %v", err)
	}

	// Approved existing repo path succeeds and leaves mini's main checkout untouched!
	goodFB := badFB
	goodFB.ForkID = "fk_existing_1"
	goodFB.DestPath = miniExistingRepo
	goodFB.Title = "existing-work"
	exResp, err := client.SendFork(ctx, miniPeer, goodFB, bRes.Path)
	if err != nil {
		t.Fatalf("SendFork(existing) failed: %v", err)
	}
	if exResp.Isolated {
		t.Fatalf("expected Isolated=false for existing mode")
	}
	gotMiniMain, _ := os.ReadFile(filepath.Join(miniExistingRepo, "main.go"))
	if !strings.Contains(string(gotMiniMain), "mini local wip") {
		t.Fatalf("mini main checkout was modified! got %q", string(gotMiniMain))
	}
	gotForkMain, _ := os.ReadFile(filepath.Join(exResp.Cwd, "main.go"))
	if !strings.Contains(string(gotForkMain), "laptop fork edit") {
		t.Fatalf("existing fork missing laptop edit: got %q", string(gotForkMain))
	}
	_ = miniStore
}

func TestSecurityAndSafetyFixes(t *testing.T) {
	// 1. URL credential stripping.
	gotURL := manager.NormalizeOriginURL("https://user:ghp_secret123@github.com/DexianTa/DXH.git/")
	if strings.Contains(gotURL, "secret") || strings.Contains(gotURL, "user") || gotURL != "https://github.com/dexianta/dxh" {
		t.Fatalf("NormalizeOriginURL leaked credentials or mis-normalized: %q", gotURL)
	}

	// 2. Strict receiver permission ceiling: receiverDefault=ask beats requested=auto & peerMax=auto.
	if p := applyReceiverPermissionCeiling(core.PermAuto, core.PermAuto, core.PermAsk); p != core.PermAsk {
		t.Fatalf("expected PermAsk when receiverDefault=ask, got %s", p)
	}
	if p := applyReceiverPermissionCeiling(core.PermAuto, core.PermAsk, core.PermAuto); p != core.PermAsk {
		t.Fatalf("expected PermAsk when peerMax=ask, got %s", p)
	}
	if p := applyReceiverPermissionCeiling(core.PermAuto, core.PermAuto, core.PermAuto); p != core.PermAuto {
		t.Fatalf("expected PermAuto when all allow auto, got %s", p)
	}

	// 3. Checkout containment blocks traversal and symlink escapes.
	wt := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(wt, "escape")); err != nil {
		t.Fatal(err)
	}
	if got := resolveContainedRelDir(wt, "../outside"); got != wt {
		t.Fatalf("expected traversal rejected, got %q", got)
	}
	if got := resolveContainedRelDir(wt, "escape"); got != wt {
		t.Fatalf("expected symlink escape rejected, got %q", got)
	}
	if got := IsolatedMirrorDir("/tmp/repos", "demo", "../../etc/passwd"); strings.Contains(got, "..") {
		t.Fatalf("IsolatedMirrorDir allowed unsafe root commit: %q", got)
	}

	// 4. ExcludeSecrets skips .env files during remote snapshot.
	repo := initPeerTestRepo(t, "")
	if err := os.WriteFile(filepath.Join(repo, ".env.local"), []byte("API_KEY=secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := manager.SnapshotRepoState(context.Background(), repo, manager.SnapshotOptions{ExcludeSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	if snap.HasDirtyWIP || len(snap.SkippedFiles) != 1 || snap.SkippedFiles[0] != ".env.local" {
		t.Fatalf("expected .env.local excluded from remote snapshot, got dirty=%v skipped=%v", snap.HasDirtyWIP, snap.SkippedFiles)
	}
}

func TestPeerRemoteUpdate(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	called := false
	srv, err := StartServer(ServerConfig{
		Store:        st,
		Manager:      mgr,
		ListenAddr:   "127.0.0.1:0",
		ReposBaseDir: filepath.Join(tmp, "repos"),
		PeerName:     "mini",
		OnUpdate: func(_ context.Context, req UpdatePeerRequest) (UpdatePeerResponse, error) {
			called = true
			return UpdatePeerResponse{
				PreviousVersion: "0.2.64",
				LatestVersion:   "0.2.65",
				Updated:         !req.CheckOnly,
				Reloading:       !req.CheckOnly,
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	cl := NewClient()
	rawURI, _, err := srv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := ParseInviteURI(rawURI)
	inv.URL = "http://" + srv.Addr()
	pr, err := cl.Pair(ctx, inv, PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	peerRec := store.PeerRecord{Name: "mini", URL: inv.URL, OutboundToken: pr.IssuedToken}

	resp, err := cl.Update(ctx, peerRec, UpdatePeerRequest{TargetVersion: "v99.0.0"})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if !called || !resp.Updated || !resp.Reloading || resp.LatestVersion != "0.2.65" {
		t.Fatalf("unexpected UpdatePeerResponse: %+v", resp)
	}

	// Downgrade and Force reinstall must be rejected.
	called = false
	if _, err := cl.Update(ctx, peerRec, UpdatePeerRequest{TargetVersion: "v0.1.0"}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected 403 for downgrade, got %v", err)
	}
	if _, err := cl.Update(ctx, peerRec, UpdatePeerRequest{Force: true}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected 403 for force reinstall, got %v", err)
	}
	// PermAsk-capped peer cannot trigger host updates.
	pRec, _ := st.GetPeerByName("laptop")
	pRec.MaxPermission = core.PermAsk
	if err := st.UpdatePeer(*pRec); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.Update(ctx, peerRec, UpdatePeerRequest{}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected 403 for PermAsk peer update, got %v", err)
	}
	if called {
		t.Fatalf("OnUpdate must not be invoked for rejected peer update requests")
	}
}

func TestPeerStreamWS(t *testing.T) {
	ctx := context.Background()
	miniSrv, miniStore, miniMgr, _ := startTestPeerNode(t, "mini")
	cl := NewClient()

	t1, err := miniMgr.CreateTask("first-session", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t2, err := miniMgr.CreateTask("second-session", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	rawURI, _, err := miniSrv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := ParseInviteURI(rawURI)
	inv.URL = "http://" + miniSrv.Addr()
	pr, err := cl.Pair(ctx, inv, PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	miniPeer := store.PeerRecord{Name: "mini", URL: inv.URL, OutboundToken: pr.IssuedToken}

	catalogCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := cl.CatalogSessions(catalogCtx, miniPeer)
	if err != nil || len(rows) != 2 {
		t.Fatalf("catalog: %v, %v", rows, err)
	}
	for _, row := range rows {
		if row.Harness != core.HarnessAgy && row.Harness != core.HarnessCodex {
			t.Fatalf("missing harness in catalog summary: %+v", row)
		}
	}

	stream, err := cl.DialStream(ctx, miniPeer, t1.ID)
	if err != nil {
		t.Fatalf("DialStream failed: %v", err)
	}
	defer stream.Close()

	// 1. Initial state frame must include both sessions and t1 snapshot.
	select {
	case env := <-stream.Frames():
		if env.Type != "state" || env.SelectedTaskID != t1.ID || len(env.Sessions) != 2 || env.Task == nil || env.Task.Task.Name != "first-session" {
			t.Fatalf("unexpected initial stream frame: %+v", env)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for initial stream frame")
	}

	id := strings.Repeat("a", 64)
	art := core.Artifact{Name: "mockup.png", MIME: "image/png", Data: []byte("original image bytes")}
	if err := miniStore.SaveArtifact(t1.ID, id, art); err != nil {
		t.Fatal(err)
	}
	for _, taskID := range []string{t1.ID, t2.ID} {
		if err := stream.Send(StreamAction{Type: "read_artifact", TaskID: taskID, Text: core.ArtifactLink(id, art.Name)}); err != nil {
			t.Fatal(err)
		}
		select {
		case frame := <-stream.Frames():
			if frame.Type != "artifact" || frame.SelectedTaskID != taskID {
				t.Fatalf("unexpected response %v", frame.Type)
			}
			if taskID == t1.ID {
				if frame.Artifact == nil || string(frame.Artifact.Data) != string(art.Data) {
					t.Fatal("peer attachment transfer failed")
				}
			} else if frame.Artifact != nil || frame.Error == "" {
				t.Fatal("attachment crossed sessions")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no attachment response")
		}
	}

	// 2. Switch to t2 via select_task and verify pushed state updates immediately.
	if err := stream.Send(StreamAction{Type: "select_task", TaskID: t2.ID}); err != nil {
		t.Fatal(err)
	}
	select {
	case env := <-stream.Frames():
		if env.Type != "state" || env.SelectedTaskID != t2.ID || env.Task == nil || env.Task.Task.Name != "second-session" {
			t.Fatalf("expected switched stream frame for t2, got %+v", env)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for select_task stream frame")
	}
}

func TestPeerStreamWS_CrossPeerIsolationAndPermAsk(t *testing.T) {
	ctx := context.Background()
	miniSrv, miniStore, miniMgr, _ := startTestPeerNode(t, "mini")
	cl := NewClient()

	// Create a task forked from peerB.
	peerBTask, err := miniMgr.CreateForkedTask(core.Task{
		Name:           "peer-b-secret",
		Cwd:            t.TempDir(),
		ActiveHarness:  core.HarnessAgy,
		PermissionMode: core.PermAsk,
		ForkedFrom:     &core.ForkedFrom{SourcePeerID: "peer-b-id", SourcePeer: "peer-b"},
	}, nil, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	autoTask, err := miniMgr.CreateTask("local-auto", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = miniMgr.SetPermissionMode(autoTask.ID, core.PermAuto)

	rawURI, _, err := miniSrv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := ParseInviteURI(rawURI)
	inv.URL = "http://" + miniSrv.Addr()
	pr, err := cl.Pair(ctx, inv, PairRequest{CallerName: "peer-a"})
	if err != nil {
		t.Fatal(err)
	}
	pRec, _ := miniStore.GetPeerByName("peer-a")
	pRec.MaxPermission = core.PermAsk
	if err := miniStore.UpdatePeer(*pRec); err != nil {
		t.Fatal(err)
	}
	peerA := store.PeerRecord{Name: "mini", URL: inv.URL, OutboundToken: pr.IssuedToken}

	stream, err := cl.DialStream(ctx, peerA, peerBTask.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	// Initial frame must NOT include peerB's forked task.
	select {
	case env := <-stream.Frames():
		for _, s := range env.Sessions {
			if s.TaskID == peerBTask.ID {
				t.Fatalf("peer-a must not see peer-b's forked task %s", peerBTask.ID)
			}
		}
		if env.SelectedTaskID == peerBTask.ID {
			t.Fatalf("peer-a must not select peer-b's forked task")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for initial stream frame")
	}

	// Selecting or cancelling peerB's task must fail.
	if err := stream.Send(StreamAction{Type: "select_task", TaskID: peerBTask.ID}); err != nil {
		t.Fatal(err)
	}
	select {
	case env := <-stream.Frames():
		if env.Type != "action_result" || env.OK {
			t.Fatalf("expected action_result error for peer-b task, got %+v", env)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for select_task denial")
	}

	// PermAsk peer must be blocked from cancelling or modifying PermAuto tasks.
	if err := stream.Send(StreamAction{Type: "cancel", TaskID: autoTask.ID}); err != nil {
		t.Fatal(err)
	}
	select {
	case env := <-stream.Frames():
		if env.Type != "action_result" || env.OK || !strings.Contains(env.Error, "max_permission=ask") {
			t.Fatalf("expected max_permission=ask denial for cancel, got %+v", env)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for cancel denial")
	}
}
