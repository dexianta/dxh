package peer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// B1: A failing post-checkout hook must leave no worktree directory, no registered
// worktree entry, and no dxh/fork-* branch behind in the peer's repo.
func TestForkToPeer_FailingPostCheckoutHookLeavesNoLeftovers(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	gitT(t, so.mini, "fetch", "--quiet", "origin")
	r.registerMiniRepo(t, "t_mini_clone", so.mini, time.Now())

	hookPath := filepath.Join(so.mini, ".git", "hooks", "post-checkout")
	if err := os.WriteFile(hookPath, []byte("#!/bin/sh\necho 'hook exploded' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	src := sourceTask(t, r.laptop, "hook-fail", so.laptop, core.HarnessAgy, "", "", core.PermAuto, 2)
	_, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, CarryContext: true}, "", "")
	if err == nil {
		t.Fatalf("expected ForkToPeer to fail when post-checkout hook exits 1")
	}

	// Verify zero leftover worktrees or dxh/fork-* branches in mini's clone.
	if out := gitT(t, so.mini, "worktree", "list", "--porcelain"); strings.Contains(out, "hook-fail") {
		t.Errorf("leftover worktree registered after hook failure:\n%s", out)
	}
	if branches := gitT(t, so.mini, "branch", "--list", "dxh/fork-*"); branches != "" {
		t.Errorf("leftover branch after hook failure: %q", branches)
	}
	wtContainer := manager.WorktreeContainerDir(filepath.Join(r.home, ".dxh", "worktrees"), "laptop", manager.FirstRootCommit(context.Background(), so.laptop))
	if entries, err := os.ReadDir(wtContainer); err == nil && len(entries) > 0 {
		t.Errorf("leftover worktree dir after hook failure: %v", entries)
	}
}

// B1: Cancelling a materialize context mid-checkout sends SIGTERM to the process group and
// cleans up any locked/partial worktree and dxh/fork-* branch using a fresh context.
func TestMaterializeExistingFork_CancelledContextCleansUpLeftovers(t *testing.T) {
	home := realTempDir(t)
	t.Setenv("HOME", home)
	so := newSharedOrigin(t)
	gitT(t, so.mini, "fetch", "--quiet", "origin")

	marker := filepath.Join(home, "hook-started")
	hookPath := filepath.Join(so.mini, ".git", "hooks", "post-checkout")
	script := "#!/bin/sh\ntouch " + marker + "\nsleep 15\n"
	if err := os.WriteFile(hookPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	snap, err := manager.SnapshotRepoState(context.Background(), so.laptop, manager.SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bres, err := CreateForkBundleFrom(context.Background(), snap, "fk_cancel", so.pushed)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(bres.Path)

	fb := core.ForkBundle{
		ForkID:      "fk_cancel",
		RepoName:    "laptop",
		RootCommit:  snap.RootCommit,
		BaseCommit:  snap.BaseCommit,
		WIPCommit:   snap.WIPCommit,
		HasDirtyWIP: snap.HasDirtyWIP,
		BundleMode:  bres.Mode,
		Title:       "cancel-me",
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(marker); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
	}()

	start := time.Now()
	_, matErr := MaterializeExistingFork(ctx, so.mini, fb, bres.Path)
	elapsed := time.Since(start)
	if matErr == nil {
		t.Fatalf("expected MaterializeExistingFork to fail on cancelled context")
	}
	if elapsed > 10*time.Second {
		t.Fatalf("cancelled materialize took too long (%v); SIGTERM to process group may not have worked", elapsed)
	}

	if out := gitT(t, so.mini, "worktree", "list", "--porcelain"); strings.Contains(out, "cancel-me") {
		t.Errorf("leftover worktree registered after cancel:\n%s", out)
	}
	if branches := gitT(t, so.mini, "branch", "--list", "dxh/fork-*"); branches != "" {
		t.Errorf("leftover branch after cancel: %q", branches)
	}
	wtContainer := manager.WorktreeContainerDir(filepath.Join(home, ".dxh", "worktrees"), "laptop", snap.RootCommit)
	if entries, err := os.ReadDir(wtContainer); err == nil && len(entries) > 0 {
		t.Errorf("leftover worktree dir after cancel: %v", entries)
	}
}

// B2: Bare+worktrees, --separate-git-dir, and submodule checkouts must have zero files
// created inside them (no .dxh/, completely clean git status).
func TestMaterializeExistingFork_SpecialRepoLayoutsStayClean(t *testing.T) {
	home := realTempDir(t)
	t.Setenv("HOME", home)
	so := newSharedOrigin(t)
	snap, err := manager.SnapshotRepoState(context.Background(), so.laptop, manager.SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bres, err := CreateForkBundleFrom(context.Background(), snap, "fk_layouts", "")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(bres.Path)

	checkLayout := func(t *testing.T, name, checkoutDir string) {
		t.Helper()
		fb := core.ForkBundle{
			ForkID:      "fk_layouts",
			RepoName:    "proj-" + name,
			RootCommit:  snap.RootCommit,
			BaseCommit:  snap.BaseCommit,
			WIPCommit:   snap.WIPCommit,
			HasDirtyWIP: snap.HasDirtyWIP,
			BundleMode:  bres.Mode,
			Title:       "layout-" + name,
		}
		mat, err := MaterializeExistingFork(context.Background(), checkoutDir, fb, bres.Path)
		if err != nil {
			t.Fatalf("%s: MaterializeExistingFork: %v", name, err)
		}
		if !strings.HasPrefix(mat.WorktreePath, filepath.Join(home, ".dxh", "worktrees")+string(filepath.Separator)) {
			t.Fatalf("%s: worktree landed at %q, want under ~/.dxh/worktrees/", name, mat.WorktreePath)
		}
		if _, err := os.Stat(filepath.Join(checkoutDir, ".dxh")); !os.IsNotExist(err) {
			t.Errorf("%s: stray .dxh created inside checkout %s", name, checkoutDir)
		}
		if st := gitT(t, checkoutDir, "status", "--porcelain"); st != "" {
			t.Errorf("%s: checkout git status dirtied:\n%s", name, st)
		}
	}

	// Layout 1: bare + linked worktree (git clone --bare proj/.bare && git worktree add proj/main)
	t.Run("bare+worktree", func(t *testing.T) {
		proj := realTempDir(t)
		bareDir := filepath.Join(proj, ".bare")
		mainWT := filepath.Join(proj, "main")
		gitT(t, proj, "clone", "--bare", "--quiet", so.origin, bareDir)
		gitT(t, bareDir, "worktree", "add", "--quiet", mainWT, "main")
		checkLayout(t, "bare", mainWT)
	})

	// Layout 2: --separate-git-dir
	t.Run("separate-git-dir", func(t *testing.T) {
		base := realTempDir(t)
		sepGit := filepath.Join(base, "meta.git")
		workDir := filepath.Join(base, "work")
		gitT(t, base, "clone", "--separate-git-dir", sepGit, "--quiet", so.origin, workDir)
		checkLayout(t, "sep", workDir)
	})

	// Layout 3: submodule checkout (commonDir = parent/.git/modules/sub)
	t.Run("submodule", func(t *testing.T) {
		parent := realTempDir(t)
		gitT(t, parent, "init", "-b", "main")
		gitT(t, parent, "commit", "--allow-empty", "-m", "parent init")
		gitT(t, parent, "-c", "protocol.file.allow=always", "submodule", "add", "--quiet", so.origin, "sub")
		gitT(t, parent, "commit", "-m", "add sub")
		checkLayout(t, "sub", filepath.Join(parent, "sub"))
	})
}

// B3: When the peer only has a repo matching by root_commit (different origin URL), the
// default destination must fall back to the isolated mirror — never silently land in it.
func TestForkToPeer_OriginOnlyDefault(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	gitT(t, so.mini, "remote", "set-url", "origin", "https://example.invalid/different-org/fork.git")
	r.registerMiniRepo(t, "t_rootonly", so.mini, time.Now())

	src := sourceTask(t, r.laptop, "origin-check", so.laptop, core.HarnessAgy, "", "", core.PermAuto, 2)
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer default: %v", err)
	}
	if !resp.Isolated {
		t.Fatalf("expected root_commit-only match to fall back to isolated mirror, got isolated=false at %q", resp.WorktreePath)
	}

	// Explicit --existing against the root_commit-only clone still works when requested.
	resp2, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, Name: "explicit-root"}, "existing", so.mini)
	if err != nil {
		t.Fatalf("ForkToPeer explicit existing: %v", err)
	}
	if resp2.Isolated {
		t.Fatalf("expected explicit existing destination to attach to clone, got isolated=true")
	}
	if got := manager.ReadWorktreeCommonDir(resp2.WorktreePath); got != filepath.Join(so.mini, ".git") {
		t.Fatalf("explicit existing common dir = %q, want %s/.git", got, so.mini)
	}
}

// B4: Retrying after a client timeout or error recovers the already-created fork via
// GET /api/peer/fork (and reuses the same fork_id on retry) with zero duplicates.
func TestForkToPeer_RetryIdempotencyAndStatusRecovery(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	gitT(t, so.mini, "fetch", "--quiet", "origin")
	r.registerMiniRepo(t, "t_mini_clone", so.mini, time.Now())
	src := sourceTask(t, r.laptop, "retry-safe", so.laptop, core.HarnessAgy, "", "", core.PermAuto, 2)

	// 1. Force SendFork's client to time out while the server finishes creating the fork,
	//    then confirm ForkToPeer queries GET /api/peer/fork and returns the task cleanly.
	prevWait := forkLaunchWait
	forkLaunchWait = 1200 * time.Millisecond
	t.Cleanup(func() { forkLaunchWait = prevWait })

	// Slow the mini adapter slightly so SendFork (with a short timeout) times out AFTER the
	// task is created, while ForkStatus recovers it once dispatched.
	var firstClient atomic.Int32
	prevNewClient := newForkClient
	newForkClient = func() *Client {
		cl := NewClient()
		if firstClient.Add(1) == 1 {
			// Enough for ResolveRepo, short enough for SendFork during slow launch.
			cl.http.Timeout = 150 * time.Millisecond
		}
		return cl
	}
	t.Cleanup(func() { newForkClient = prevNewClient })

	// First test direct ForkStatus + retry reuse by pre-seeding a dispatched fork_id in the
	// sender's retry cache (simulating a dropped connection where even ForkStatus couldn't
	// reach the peer yet, so the user retried manually).
	newForkClient = prevNewClient // restore for clean manual-retry subtest first
	resp1, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, Name: "idemp-manual"}, "", "")
	if err != nil {
		t.Fatalf("first fork: %v", err)
	}
	// Verify GET /api/peer/fork?fork_id=... returns status=dispatched and the same task.
	miniSnap := r.miniTask(t, resp1.TaskID)
	forkID := miniSnap.Task.ForkedFrom.ForkID
	st, found, err := NewClient().ForkStatus(context.Background(), r.miniPeer, forkID)
	if err != nil || !found {
		t.Fatalf("ForkStatus(%s): found=%v err=%v", forkID, found, err)
	}
	if st.Status != "dispatched" || st.Fork == nil || st.Fork.TaskID != resp1.TaskID {
		t.Fatalf("unexpected ForkStatus: %+v", st)
	}

	// Unknown fork_id returns found=false (HTTP 404).
	_, foundUnknown, err := NewClient().ForkStatus(context.Background(), r.miniPeer, "fk_does_not_exist")
	if err != nil || foundUnknown {
		t.Fatalf("expected 404 for unknown fork_id, got found=%v err=%v", foundUnknown, err)
	}

	// Simulate user retrying after a transient failure: cache the forkID under the retry key
	// (keyed on the requested "", "" destination), then call ForkToPeer again with the exact
	// same request -> must reuse forkID and return Duplicate=true with the SAME TaskID and NO second worktree!
	plan, err := r.laptop.PrepareRemoteFork(context.Background(), manager.ForkRequest{SourceTaskID: src.ID, Name: "idemp-manual"})
	if err != nil {
		t.Fatal(err)
	}
	key := forkRetryKey(r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, Name: "idemp-manual"}, plan.Bundle, plan.Snapshot, "", "")
	checkoutForkID(key, forkID)

	resp2, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, Name: "idemp-manual"}, "", "")
	if err != nil {
		t.Fatalf("retried fork: %v", err)
	}
	if !resp2.Duplicate || resp2.TaskID != resp1.TaskID || resp2.WorktreePath != resp1.WorktreePath {
		t.Fatalf("retry created duplicate instead of reusing fork_id: resp1=%+v resp2=%+v", resp1, resp2)
	}
	if branches := strings.Fields(gitT(t, so.mini, "branch", "--list", "--format=%(refname:short)", "dxh/fork-idemp-manual*")); len(branches) != 1 {
		t.Fatalf("expected exactly 1 fork branch after retry, got %v", branches)
	}

	// 2. Simulate a transport disconnect right after POST /api/peer/fork succeeds on the
	//    peer: ForkToPeer must automatically query GET /api/peer/fork and return the task
	//    without reporting failure or creating a duplicate.
	var postCount atomic.Int32
	var getCount atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/api/peer/fork" && req.Method == http.MethodPost {
			postCount.Add(1)
			// Forward to real mini server so it commits the fork, then hijack/drop the
			// response connection so the client sees a transport error!
			rec := httptest.NewRecorder()
			r.miniSrv.Handler().ServeHTTP(rec, req)
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if req.URL.Path == "/api/peer/fork" && req.Method == http.MethodGet {
			getCount.Add(1)
		}
		r.miniSrv.Handler().ServeHTTP(w, req)
	}))
	defer proxy.Close()

	proxyPeer := r.miniPeer
	proxyPeer.URL = proxy.URL
	recovered, err := ForkToPeer(context.Background(), r.laptop, proxyPeer, manager.ForkRequest{SourceTaskID: src.ID, Name: "recover-drop"}, "", "")
	if err != nil {
		t.Fatalf("expected ForkToPeer to recover after dropped response via GET /api/peer/fork, got %v", err)
	}
	if postCount.Load() != 1 || getCount.Load() < 1 {
		t.Fatalf("expected 1 POST and >=1 GET status check, got post=%d get=%d", postCount.Load(), getCount.Load())
	}
	if recovered.TaskID == "" || !recovered.Duplicate {
		t.Fatalf("unexpected recovered response: %+v", recovered)
	}
	if branches := strings.Fields(gitT(t, so.mini, "branch", "--list", "--format=%(refname:short)", "dxh/fork-recover-drop*")); len(branches) != 1 {
		t.Fatalf("expected exactly 1 branch after dropped-response recovery, got %v", branches)
	}
}

// B5: Peer clone checked out on an orphan branch (gh-pages) still matches because the repo
// contains the source's root commit; a shallow clone does not match.
func TestResolveKnownRepos_OrphanBranchMatchesAndShallowDoesNot(t *testing.T) {
	home := realTempDir(t)
	t.Setenv("HOME", home)
	so := newSharedOrigin(t)
	root := manager.FirstRootCommit(context.Background(), so.laptop)

	// Checkout an orphan branch gh-pages in mini's clone.
	gitT(t, so.mini, "checkout", "--orphan", "gh-pages")
	gitT(t, so.mini, "rm", "-rf", "--quiet", ".")
	writeFileT(t, filepath.Join(so.mini, "index.html"), "docs\n")
	gitT(t, so.mini, "add", ".")
	gitT(t, so.mini, "commit", "-m", "orphan gh-pages")

	// Also create a shallow clone (depth=1 of pushed history with multiple commits).
	shallowDir := filepath.Join(realTempDir(t), "shallow")
	gitT(t, filepath.Dir(shallowDir), "clone", "--depth=1", "--quiet", "file://"+so.origin, shallowDir)

	res := ResolveKnownRepos(context.Background(), []string{so.mini, shallowDir}, filepath.Join(home, ".dxh", "repos"), ResolveRepoRequest{
		RepoName:   "laptop",
		OriginURL:  manager.NormalizeOriginURL(so.origin),
		RootCommit: root,
		BaseCommit: so.head,
	})
	if len(res.Matches) != 1 || res.Matches[0].Path != so.mini || res.Matches[0].MatchBy != "origin" {
		t.Fatalf("expected only orphan-branch clone %s to match (and shallow clone excluded), got %+v", so.mini, res.Matches)
	}
}

// B6: --existing with ~/..., trailing slash, or symlink still runs the catch-up fetch and
// uses canonical lock keys; repoLocks does not grow without bound.
func TestForkToPeer_ExistingPathFormsAndBoundedRepoLocks(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	// Put mini's clone inside r.home so ~/... spelling works cleanly; clone from so.mini
	// (which genuinely lacks so.pushed) and point its origin to so.origin.
	inHomeClone := filepath.Join(r.home, "my-clone")
	gitT(t, r.home, "clone", "--quiet", so.mini, inHomeClone)
	gitT(t, inHomeClone, "remote", "set-url", "origin", so.origin)
	r.registerMiniRepo(t, "t_home_clone", inHomeClone, time.Now())

	// Also make a symlink to inHomeClone.
	symClone := filepath.Join(r.home, "clone-link")
	if err := os.Symlink(inHomeClone, symClone); err != nil {
		t.Fatal(err)
	}

	src := sourceTask(t, r.laptop, "tilde-path", so.laptop, core.HarnessAgy, "", "", core.PermAuto, 2)
	bundles := captureBundles(t)

	// Use ~/my-clone/ (tilde + trailing slash) -> catch-up fetch must run and send incremental bundle!
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID}, "existing", "~/my-clone/")
	if err != nil {
		t.Fatalf("ForkToPeer(--existing ~/my-clone/): %v", err)
	}
	if !hasNote(resp.Notes, "mini fetched") {
		t.Errorf("expected catch-up fetch for ~/my-clone/, notes=%q", resp.Notes)
	}
	if len(*bundles) != 1 || (*bundles)[0].res.Mode != "incremental" {
		t.Errorf("expected incremental bundle for ~/my-clone/, got %+v", *bundles)
	}

	// Symlink spelling after fetch already caught up -> incremental bundle without re-fetching.
	_, err = ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, Name: "sym-path"}, "existing", symClone)
	if err != nil {
		t.Fatalf("ForkToPeer(--existing symlink): %v", err)
	}
	if len(*bundles) != 2 || (*bundles)[1].res.Mode != "incremental" {
		t.Errorf("expected incremental bundle for symlink path, got %+v", (*bundles)[1].res)
	}

	// Send several bogus unapproved paths -> repoLocks must stay empty (no unbounded growth).
	for _, bogus := range []string{"/nonexistent/a", "/nonexistent/b", "/nonexistent/c"} {
		_, _ = NewClient().ResolveRepo(context.Background(), r.miniPeer, ResolveRepoRequest{FetchInto: bogus})
	}
	r.miniSrv.mu.Lock()
	lockCount := len(r.miniSrv.repoLocks)
	r.miniSrv.mu.Unlock()
	if lockCount != 0 {
		t.Fatalf("expected repoLocks to be empty when idle, got %d entries", lockCount)
	}
}

// B7: repoHasCommit uses GIT_NO_LAZY_FETCH=1 so probing a missing commit in a partial
// (blob:none) clone never triggers a promisor fetch against an unreachable origin.
func TestRepoHasCommit_PartialCloneNoLazyFetch(t *testing.T) {
	home := realTempDir(t)
	t.Setenv("HOME", home)
	so := newSharedOrigin(t)
	// Enable uploadpack.allowFilter on bare origin so local partial clone works.
	gitT(t, so.origin, "config", "uploadpack.allowFilter", "true")

	partialDir := filepath.Join(realTempDir(t), "partial")
	gitT(t, filepath.Dir(partialDir), "clone", "--filter=blob:none", "--quiet", "file://"+so.origin, partialDir)

	// Break origin so any lazy fetch would fail / hang if attempted.
	if err := os.Rename(so.origin, so.origin+".broken"); err != nil {
		t.Fatal(err)
	}
	// Present commit must still be found locally; missing commit must return false cleanly.
	if !repoHasCommit(context.Background(), partialDir, so.pushed) {
		t.Errorf("expected present commit %s to be found locally in partial clone", so.pushed)
	}
	if repoHasCommit(context.Background(), partialDir, so.head) {
		t.Errorf("expected missing unpushed commit %s to return false", so.head)
	}
}

// B10: Neither the catch-up fetch nor the bundle fetch may overwrite the peer's FETCH_HEAD.
func TestForkToPeer_FetchHeadUnchanged(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	r.registerMiniRepo(t, "t_mini_clone", so.mini, time.Now())

	sentinel := "0123456789abcdef0123456789abcdef01234567\t\tbranch 'keep-me' of sentinel\n"
	fetchHeadPath := filepath.Join(so.mini, ".git", "FETCH_HEAD")
	if err := os.WriteFile(fetchHeadPath, []byte(sentinel), 0o644); err != nil {
		t.Fatal(err)
	}

	src := sourceTask(t, r.laptop, "preserve-fetch-head", so.laptop, core.HarnessAgy, "", "", core.PermAuto, 2)
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	if !hasNote(resp.Notes, "mini fetched") {
		t.Fatalf("precondition failed: expected catch-up fetch to run, notes=%q", resp.Notes)
	}
	got, err := os.ReadFile(fetchHeadPath)
	if err != nil {
		t.Fatalf("read FETCH_HEAD: %v", err)
	}
	if string(got) != sentinel {
		t.Fatalf("FETCH_HEAD was modified!\ngot:  %q\nwant: %q", string(got), sentinel)
	}
}

// B11: A peer capped at max_permission=ask cannot trigger a catch-up fetch (HTTP 403),
// and repeated fetches on the same repo are rate-limited (HTTP 429).
func TestResolveRepo_PermissionCapAndFetchRateLimit(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	r.registerMiniRepo(t, "t_mini_clone", so.mini, time.Now())

	// 1. Cap laptop's peer record on mini at max_permission=ask:
	//    - If the peer already has one of want (no network fetch needed), it still returns 200
	//      with Have populated so incremental bundles keep working!
	//    - If none of want is present and a network fetch would be needed, it returns 403.
	peers, err := r.miniStore.ListPeers()
	if err != nil || len(peers) != 1 {
		t.Fatalf("ListPeers: %v (%d)", err, len(peers))
	}
	peers[0].MaxPermission = core.PermAsk
	if err := r.miniStore.UpdatePeer(peers[0]); err != nil {
		t.Fatal(err)
	}

	req := ResolveRepoRequest{
		RepoName:   "laptop",
		OriginURL:  manager.NormalizeOriginURL(so.origin),
		RootCommit: manager.FirstRootCommit(context.Background(), so.laptop),
		BaseCommit: so.head,
		FetchInto:  so.mini,
		Want:       []string{so.head, so.pushed},
	}
	originBefore := gitT(t, so.mini, "rev-parse", "refs/remotes/origin/main")
	_, err = NewClient().ResolveRepo(context.Background(), r.miniPeer, req)
	if err == nil || !strings.Contains(err.Error(), "max_permission=ask") {
		t.Fatalf("expected 403 for max_permission=ask peer needing fetch, got %v", err)
	}
	if he, ok := err.(*peerHTTPError); !ok || he.StatusCode != http.StatusForbidden {
		t.Fatalf("expected HTTP 403, got %T %v", err, err)
	}
	if got := gitT(t, so.mini, "rev-parse", "refs/remotes/origin/main"); got != originBefore {
		t.Fatalf("fetch ran despite max_permission=ask cap")
	}
	// When mini already has a candidate commit (originBefore), ask-capped peer gets 200 + Have.
	reqHave := req
	reqHave.Want = []string{so.head, originBefore}
	respHave, err := NewClient().ResolveRepo(context.Background(), r.miniPeer, reqHave)
	if err != nil || respHave.Fetch == nil || respHave.Fetch.Attempted || len(respHave.Fetch.Have) != 1 || respHave.Fetch.Have[0] != originBefore {
		t.Fatalf("expected ask-capped peer to receive Have=[%s] without fetching, got resp=%+v err=%v", originBefore, respHave, err)
	}

	// 2. Lift the cap: first fetch for a missing SHA runs; immediate second fetch for a
	//    missing SHA is rate-limited (429), while a query for a commit already present still returns 200.
	peers[0].MaxPermission = core.PermAuto
	if err := r.miniStore.UpdatePeer(peers[0]); err != nil {
		t.Fatal(err)
	}
	missingSHA := "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"
	req.Want = []string{missingSHA}
	resp1, err := NewClient().ResolveRepo(context.Background(), r.miniPeer, req)
	if err != nil || resp1.Fetch == nil || !resp1.Fetch.Attempted {
		t.Fatalf("first fetch expected Attempted=true, got resp=%+v err=%v", resp1, err)
	}

	// Immediate second fetch for missing SHA -> 429 Too Many Requests.
	_, err = NewClient().ResolveRepo(context.Background(), r.miniPeer, req)
	if err == nil {
		t.Fatalf("expected 429 rate-limit error on immediate second fetch")
	}
	if he, ok := err.(*peerHTTPError); !ok || he.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected HTTP 429, got %T %v", err, err)
	}

	// Querying for an already-present commit does NOT fetch and therefore is NOT rate-limited.
	req.Want = []string{so.pushed}
	respOK, err := NewClient().ResolveRepo(context.Background(), r.miniPeer, req)
	if err != nil || respOK.Fetch == nil || respOK.Fetch.Attempted || len(respOK.Fetch.Have) != 1 {
		t.Fatalf("expected 200 with Have=[pushed] and Attempted=false, got resp=%+v err=%v", respOK, err)
	}
}

func TestEnsureForkCommits_AllowsNegativeRefspecAndScrubsQueryTokens(t *testing.T) {
	t.Setenv("HOME", realTempDir(t))
	so := newSharedOrigin(t)
	gitT(t, so.mini, "config", "--add", "remote.origin.fetch", "^refs/heads/ignore/*")
	rep, err := ensureForkCommits(context.Background(), so.mini, so.origin, []string{so.head, so.pushed}, nil)
	if err != nil || !rep.Attempted || rep.Error != "" || len(rep.Have) == 0 {
		t.Fatalf("expected fetch to succeed with safe negative refspec, got rep=%+v err=%v", rep, err)
	}
	got := scrubGitError("fatal: unable to access 'https://git.example/o/r.git?token=supersecret123': 403\n", nil)
	if strings.Contains(got, "supersecret123") || !strings.Contains(got, "?<redacted>") {
		t.Errorf("query token not redacted: %q", got)
	}
}

func TestForkToPeer_IsolatedMirrorUsesRemoteBaseForIncrementalBundle(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	src := sourceTask(t, r.laptop, "iso-inc-1", so.laptop, core.HarnessAgy, "", "", core.PermAuto, 2)
	bundles := captureBundles(t)

	// 1st isolated fork populates the bare mirror with so.pushed and so.head.
	if _, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID}, "isolated", ""); err != nil {
		t.Fatalf("first isolated fork: %v", err)
	}
	if (*bundles)[0].res.Mode != "full" {
		t.Fatalf("expected first isolated fork to send full bundle, got %s", (*bundles)[0].res.Mode)
	}

	// Make a new unpushed commit on laptop (so HEAD moves past mirror's tip, while RemoteBase=so.pushed is in mirror).
	writeFileT(t, filepath.Join(so.laptop, "extra.txt"), "new local commit\n")
	gitT(t, so.laptop, "add", "extra.txt")
	gitT(t, so.laptop, "commit", "-m", "second unpushed")

	if _, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, Name: "iso-inc-2"}, "isolated", ""); err != nil {
		t.Fatalf("second isolated fork: %v", err)
	}
	b2 := (*bundles)[1]
	if b2.res.Mode != "incremental" || len(b2.prereqs) != 1 || b2.prereqs[0] != so.pushed {
		t.Fatalf("expected second isolated fork to use incremental bundle on RemoteBase %s, got mode=%s prereqs=%v", so.pushed, b2.res.Mode, b2.prereqs)
	}
}
