package manager

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestOutsideWorktree_NameConflictsAndNonASCII(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := initTestGitRepo(t)
	pf, err := PreflightFork(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	container := WorktreeContainerDir(filepath.Join(home, ".dxh", "worktrees"), filepath.Base(repo), pf.RootCommit)

	dbPath := filepath.Join(t.TempDir(), "dxh.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	// 1. First fork lands at ~/.dxh/worktrees/<repo>-<root8>/fix-auth on branch dxh/fork-fix-auth.
	r1, err := mgr.ForkTask(context.Background(), ForkRequest{Cwd: repo, Name: "Fix Auth", Harness: core.HarnessAgy, Worktree: true})
	if err != nil {
		t.Fatalf("fork 1: %v", err)
	}
	if r1.WorktreePath != filepath.Join(container, "fix-auth") || r1.Branch != "dxh/fork-fix-auth" {
		t.Fatalf("fork 1 got path=%q branch=%q, want %q / dxh/fork-fix-auth", r1.WorktreePath, r1.Branch, filepath.Join(container, "fix-auth"))
	}
	if _, err := os.Stat(filepath.Join(repo, ".dxh")); !os.IsNotExist(err) {
		t.Fatalf("nothing should be created inside project repo, found .dxh")
	}

	// 2. Folder + branch collision -> both get -2.
	r2, err := mgr.ForkTask(context.Background(), ForkRequest{Cwd: repo, Name: "Fix Auth", Harness: core.HarnessAgy, Worktree: true})
	if err != nil {
		t.Fatalf("fork 2: %v", err)
	}
	if r2.WorktreePath != filepath.Join(container, "fix-auth-2") || r2.Branch != "dxh/fork-fix-auth-2" {
		t.Fatalf("fork 2 got path=%q branch=%q, want fix-auth-2 / dxh/fork-fix-auth-2", r2.WorktreePath, r2.Branch)
	}

	// 3. Branch-only collision (pre-create branch dxh/fork-fix-auth-3 without folder) -> both skip to -4.
	if _, err := runGitWithEnv(context.Background(), repo, nil, "branch", "dxh/fork-fix-auth-3", "HEAD"); err != nil {
		t.Fatalf("pre-create branch: %v", err)
	}
	// 4. Folder-only collision (pre-create folder fix-auth-4 without branch) -> both skip to -5.
	if err := os.MkdirAll(filepath.Join(container, "fix-auth-4"), 0o755); err != nil {
		t.Fatal(err)
	}
	r3, err := mgr.ForkTask(context.Background(), ForkRequest{Cwd: repo, Name: "Fix Auth", Harness: core.HarnessAgy, Worktree: true})
	if err != nil {
		t.Fatalf("fork 3: %v", err)
	}
	if r3.WorktreePath != filepath.Join(container, "fix-auth-5") || r3.Branch != "dxh/fork-fix-auth-5" {
		t.Fatalf("fork 3 got path=%q branch=%q, want fix-auth-5 / dxh/fork-fix-auth-5", r3.WorktreePath, r3.Branch)
	}

	// 5. Non-ASCII name falls back to "session" and "dxh/fork-session".
	r4, err := mgr.ForkTask(context.Background(), ForkRequest{Cwd: repo, Name: "日本語テスト", Harness: core.HarnessAgy, Worktree: true})
	if err != nil {
		t.Fatalf("fork non-ASCII: %v", err)
	}
	if r4.WorktreePath != filepath.Join(container, "session") || r4.Branch != "dxh/fork-session" {
		t.Fatalf("non-ASCII fork got path=%q branch=%q, want session / dxh/fork-session", r4.WorktreePath, r4.Branch)
	}
}

func TestGCWorktrees_RemovesOutsideLegacyLockedAndDeletesBranches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := initTestGitRepo(t)

	dbPath := filepath.Join(t.TempDir(), "dxh.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	// 1. Create an outside fork, archive it, and lock its worktree (simulating a locked leftover).
	fOut, err := mgr.ForkTask(context.Background(), ForkRequest{Cwd: repo, Name: "locked-outside", Harness: core.HarnessAgy, Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	mgr.tasks[fOut.Task.ID].task.Archived = true
	cp := mgr.tasks[fOut.Task.ID].task
	mgr.mu.Unlock()
	if err := st.UpdateTask(cp); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitWithEnv(context.Background(), repo, nil, "worktree", "lock", "--reason", "manual", fOut.WorktreePath); err != nil {
		t.Fatalf("git worktree lock: %v", err)
	}

	// 2. Also create a legacy in-repo worktree under <repo>/.dxh/worktrees/fork-legacy.
	legacyWT := filepath.Join(repo, ".dxh", "worktrees", "fork-legacy")
	if err := os.MkdirAll(filepath.Dir(legacyWT), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitWithEnv(context.Background(), repo, nil, "worktree", "add", "-b", "dxh/fork-legacy", legacyWT, "HEAD"); err != nil {
		t.Fatalf("legacy worktree add: %v", err)
	}

	// GC with force=true must remove BOTH the locked outside worktree and the legacy worktree,
	// AND delete both dxh/fork-* branches.
	gcRes, err := mgr.GCWorktrees(context.Background(), repo, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(gcRes.Removed) != 2 {
		t.Fatalf("expected 2 removed worktrees (outside locked + legacy), got %+v", gcRes)
	}
	for _, p := range []string{fOut.WorktreePath, legacyWT} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("worktree %s still exists after GC", p)
		}
	}
	for _, br := range []string{fOut.Branch, "dxh/fork-legacy"} {
		if _, err := runGitReadOnly(context.Background(), repo, "show-ref", "--verify", "refs/heads/"+br); err == nil {
			t.Errorf("branch %s was not deleted by GC", br)
		}
	}
}

func TestNormalizeOriginURL_AllFormsAndSSHAlias(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := strings.Join([]string{
		"Host github.com",
		"  HostName ssh.github.com",
		"  Port 443",
		"  User git",
		"Host github-work",
		"  HostName github.com",
		"  User git",
		"Host corp-a",
		"  HostName git.corp.internal",
		"  Port 2222",
		"Host corp-b",
		"  HostName git.corp.internal",
		"  Port 2223",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(sshDir, "config"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	want := "https://github.com/dexianta/dxh"
	cases := []string{
		"https://github.com/dexianta/dxh",
		"https://github.com/dexianta/dxh.git",
		"https://github.com/DexianTa/DXH.git/",
		"https://ghp_secret@github.com/dexianta/dxh.git",
		"https://user:pass@github.com:443/dexianta/dxh.git",
		"http://github.com:80/dexianta/dxh.git",
		"git@github.com:dexianta/dxh.git",
		"git@github.com:dexianta/dxh",
		"ssh://git@github.com/dexianta/dxh.git",
		"ssh://git@github.com:22/dexianta/dxh",
		"ssh://git:secret@github.com/dexianta/dxh.git",
		"git://github.com/dexianta/dxh.git",
	}
	for _, raw := range cases {
		if got := NormalizeOriginURL(raw); got != want {
			t.Errorf("NormalizeOriginURL(%q) = %q, want %q", raw, got, want)
		}
	}

	if _, err := exec.LookPath("ssh"); err == nil {
		// GitHub port-443 config must NOT break matching git@github.com against https://github.com.
		if !OriginURLsMatch("git@github.com:dexianta/dxh.git", "https://github.com/dexianta/dxh.git") {
			t.Errorf("expected git@github.com to match https://github.com even with HostName ssh.github.com")
		}
		for _, aliasURL := range []string{
			"git@github-work:dexianta/dxh.git",
			"github-work:dexianta/dxh.git",
			"ssh://github-work/dexianta/dxh.git",
		} {
			if !OriginURLsMatch(aliasURL, want) {
				t.Errorf("OriginURLsMatch(%q, %q) = false, want true", aliasURL, want)
			}
		}
		// Distinct SSH ports on the same hostname must NOT collide.
		if OriginURLsMatch("git@corp-a:team/app.git", "git@corp-b:team/app.git") {
			t.Errorf("expected distinct SSH alias ports (2222 vs 2223) not to match")
		}
	}
}

func TestResolveRemoteBase_WithoutOriginHEAD(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bare := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git -C %s %v: %v\n%s", dir, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(bare, "init", "--bare", "-b", "main")

	// Build local repo with init + remote add + fetch (so refs/remotes/origin/HEAD is NOT set).
	repo := t.TempDir()
	git(repo, "init", "-b", "main")
	git(repo, "remote", "add", "origin", bare)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(repo, "add", ".")
	git(repo, "commit", "-m", "base")
	baseSHA := git(repo, "rev-parse", "HEAD")
	git(repo, "push", "origin", "main")
	git(repo, "fetch", "origin")

	// Create a local branch with NO upstream and an unpushed commit.
	git(repo, "checkout", "-b", "feature-no-upstream")
	if err := os.WriteFile(filepath.Join(repo, "b.txt"), []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(repo, "add", ".")
	git(repo, "commit", "-m", "local work")

	// Explicitly delete origin/HEAD (git >= 2.48 sets it on fetch via followRemoteHEAD).
	_, _ = runGitWithEnv(context.Background(), repo, nil, "symbolic-ref", "-d", "refs/remotes/origin/HEAD")
	if _, err := runGitReadOnly(context.Background(), repo, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/HEAD"); err == nil {
		t.Fatalf("precondition failed: expected refs/remotes/origin/HEAD to be absent")
	}

	got := resolveRemoteBase(context.Background(), repo, "feature-no-upstream")
	if got != baseSHA {
		t.Fatalf("resolveRemoteBase without origin/HEAD = %q, want %q (origin/main)", got, baseSHA)
	}

	// Also test custom default branch name (neither main nor master, e.g. trunk).
	git(repo, "update-ref", "refs/remotes/origin/trunk", baseSHA)
	git(repo, "update-ref", "-d", "refs/remotes/origin/main")
	gotTrunk := resolveRemoteBase(context.Background(), repo, "feature-no-upstream")
	if gotTrunk != baseSHA {
		t.Fatalf("resolveRemoteBase fallback to origin/trunk = %q, want %q", gotTrunk, baseSHA)
	}
}

func TestHandoffSkippedFilesSurviveClampAndClampIsRuneSafe(t *testing.T) {
	// 1. Rune-safe clamp must never split multi-byte UTF-8 characters.
	utf8Str := strings.Repeat("日本語🚀", 100)
	for _, limit := range []int{1, 2, 3, 4, 5, 7, 10, 11, 13, 17} {
		got := clampStringBytes(utf8Str, limit)
		if len(got) > limit {
			t.Fatalf("clampStringBytes(limit=%d) len=%d > limit", limit, len(got))
		}
		if !utf8.ValidString(got) {
			t.Fatalf("clampStringBytes(limit=%d) produced invalid UTF-8: %q", limit, got)
		}
	}

	// 2. Skipped files must survive the 24 KiB clamp even when conversation history is huge.
	var tl []TimelineItem
	bigMsg := strings.Repeat("discussion about architecture and files ", 40) // ~1600 bytes each
	for i := 0; i < 20; i++ {
		tl = append(tl,
			TimelineItem{Kind: "user", Text: bigMsg},
			TimelineItem{Kind: "assistant", Harness: core.HarnessClaude, Text: bigMsg + "日本語🚀"},
		)
	}
	handoff := BuildForkHandoff(ForkHandoffInput{
		TaskName:     "huge-thread",
		From:         core.HarnessClaude,
		SourceTop:    "/tmp/src",
		TargetTop:    ".",
		Timeline:     tl,
		SkippedFiles: []string{".env.local", "certs/prod.pem"},
	})
	clamped := clampStringBytes(handoff, maxPersistedHandoffBytes)
	if !utf8.ValidString(clamped) {
		t.Fatalf("clamped handoff is not valid UTF-8")
	}
	if !strings.Contains(clamped, "## Untracked files not copied to this machine") || !strings.Contains(clamped, ".env.local") || !strings.Contains(clamped, "certs/prod.pem") {
		t.Fatalf("skipped files list did not survive 24 KiB clamp:\n%s", clamped[:min(600, len(clamped))])
	}
}

func TestNoPromptEnvOverridesAskpass(t *testing.T) {
	env := NoPromptEnv([]string{"PATH=/usr/bin", "GIT_ASKPASS=/usr/local/bin/gui-askpass", "GIT_TERMINAL_PROMPT=1"})
	vals := make(map[string]string)
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok {
			vals[k] = v
		}
	}
	if vals["GIT_ASKPASS"] != "" {
		t.Errorf("GIT_ASKPASS = %q, want empty", vals["GIT_ASKPASS"])
	}
	if vals["GIT_TERMINAL_PROMPT"] != "0" {
		t.Errorf("GIT_TERMINAL_PROMPT = %q, want 0", vals["GIT_TERMINAL_PROMPT"])
	}
	if vals["SSH_ASKPASS_REQUIRE"] != "never" {
		t.Errorf("SSH_ASKPASS_REQUIRE = %q, want never", vals["SSH_ASKPASS_REQUIRE"])
	}
	if vals["GCM_INTERACTIVE"] != "never" {
		t.Errorf("GCM_INTERACTIVE = %q, want never", vals["GCM_INTERACTIVE"])
	}
}

func TestSnapshot_LiteralPathspecsDoNotStageSkippedSecrets(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := initTestGitRepo(t)
	// Create a secret file (.env) and an allowed file whose name contains a wildcard (*.env).
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("TOP_SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "x*.env"), []byte("harmless\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "*.env"), []byte("wildcard name\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := SnapshotRepoState(context.Background(), repo, SnapshotOptions{ExcludeSecrets: true})
	if err != nil {
		t.Fatalf("SnapshotRepoState: %v", err)
	}
	files, err := runGitReadOnly(context.Background(), repo, "ls-tree", "-r", "--name-only", snap.TipCommit)
	if err != nil {
		t.Fatal(err)
	}
	for _, ln := range strings.Split(files, "\n") {
		if strings.TrimSpace(ln) == ".env" {
			t.Fatalf("secret .env leaked into WIP commit via wildcard pathspec! tree:\n%s", files)
		}
	}
}

func TestAllocateForkWorktree_ConcurrentAllocationDoesNotDeleteWinner(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repoA := initTestGitRepo(t)
	repoB := initTestGitRepo(t)
	headA, err := runGitReadOnly(context.Background(), repoA, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	headB, err := runGitReadOnly(context.Background(), repoB, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	sharedBase := filepath.Join(home, ".dxh", "worktrees", "shared-container")

	type res struct {
		wt  string
		br  string
		err error
	}
	ch := make(chan res, 2)
	go func() {
		wt, br, err := AllocateForkWorktree(context.Background(), repoA, sharedBase, "same-name", headA, headA, false, nil)
		ch <- res{wt, br, err}
	}()
	go func() {
		wt, br, err := AllocateForkWorktree(context.Background(), repoB, sharedBase, "same-name", headB, headB, false, nil)
		ch <- res{wt, br, err}
	}()
	r1, r2 := <-ch, <-ch
	if r1.err != nil || r2.err != nil {
		t.Fatalf("concurrent allocation failed: r1=%+v r2=%+v", r1, r2)
	}
	if r1.wt == r2.wt {
		t.Fatalf("both allocations got the same path %q", r1.wt)
	}
	for _, r := range []res{r1, r2} {
		if st, err := os.Stat(filepath.Join(r.wt, ".git")); err != nil || st.IsDir() {
			t.Fatalf("allocated worktree %s missing .git file: %v", r.wt, err)
		}
	}
}

func TestGCWorktrees_ProtectsInFlightDetachedAndUnmergedBranches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := initTestGitRepo(t)
	dbPath := filepath.Join(t.TempDir(), "dxh.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	// 1. Tracked pending fork worktree is skipped by GC even when no task exists yet.
	pf, _ := PreflightFork(context.Background(), repo)
	wtBase := WorktreeContainerDir(filepath.Join(home, ".dxh", "worktrees"), filepath.Base(repo), pf.RootCommit)
	wtInFlight, _, err := AllocateForkWorktree(context.Background(), repo, wtBase, "inflight", pf.BaseCommit, pf.BaseCommit, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	untrack := mgr.TrackPendingForkWorktree(wtInFlight)
	gcInFlight, err := mgr.GCWorktrees(context.Background(), repo, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(gcInFlight.Removed) != 0 {
		t.Fatalf("GC removed in-flight tracked worktree: %+v", gcInFlight)
	}
	untrack()

	// 2. Clean detached-HEAD worktree with unique commit is preserved by non-forced GC.
	wtDetached, brDetached, err := AllocateForkWorktree(context.Background(), repo, wtBase, "detached", pf.BaseCommit, pf.BaseCommit, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runGitWithEnv(context.Background(), wtDetached, nil, "checkout", "--detach", "HEAD"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitWithEnv(context.Background(), repo, nil, "branch", "-D", brDetached); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDetached, "detached.txt"), []byte("unique\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitWithEnv(context.Background(), wtDetached, nil, "add", "detached.txt"); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
	if _, err := runGitWithEnv(context.Background(), wtDetached, env, "commit", "-m", "detached work"); err != nil {
		t.Fatal(err)
	}
	gcDet, err := mgr.GCWorktrees(context.Background(), repo, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range gcDet.Removed {
		if r == wtDetached {
			t.Fatalf("non-forced GC removed detached-HEAD worktree with unmerged commit!")
		}
	}

	// 3. Forced GC removes a worktree with unmerged commits on dxh/fork-*, but preserves its branch!
	wtUnmerged, brUnmerged, err := AllocateForkWorktree(context.Background(), repo, wtBase, "keep-branch", pf.BaseCommit, pf.BaseCommit, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtUnmerged, "keep.txt"), []byte("committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitWithEnv(context.Background(), wtUnmerged, nil, "add", "keep.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitWithEnv(context.Background(), wtUnmerged, env, "commit", "-m", "unmerged fork commit"); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.GCWorktrees(context.Background(), repo, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wtUnmerged); !os.IsNotExist(err) {
		t.Errorf("expected forced GC to remove worktree %s", wtUnmerged)
	}
	if _, err := runGitReadOnly(context.Background(), repo, "show-ref", "--verify", "refs/heads/"+brUnmerged); err != nil {
		t.Errorf("forced GC deleted branch %s even though it had unmerged commits!", brUnmerged)
	}
}
