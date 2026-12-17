package manager

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	// Resolve symlinks (macOS /var -> /private/var) so path comparisons match git rev-parse output.
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	runGitTest := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=tester",
			"GIT_AUTHOR_EMAIL=tester@example.com",
			"GIT_COMMITTER_NAME=tester",
			"GIT_COMMITTER_EMAIL=tester@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGitTest("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "app.go"), []byte("package sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitTest("add", ".")
	runGitTest("commit", "-m", "initial")
	return dir
}

func TestForkTask_DirtySnapshot_And_ForkOfFork(t *testing.T) {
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

	// Create source task in subdirectory `sub/` with conversation history referencing repo root.
	subDir := filepath.Join(repo, "sub")
	srcTask, err := mgr.CreateTask("source-work", core.HarnessClaude, subDir)
	if err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	mgr.tasks[srcTask.ID].timeline = append(mgr.tasks[srcTask.ID].timeline,
		TimelineItem{Kind: "user", Harness: core.HarnessClaude, Text: "Inspect " + filepath.Join(repo, "README.md")},
		TimelineItem{Kind: "assistant", Harness: core.HarnessClaude, Text: "Edited " + filepath.Join(repo, "sub", "app.go")},
	)
	mgr.mu.Unlock()

	// Make both tracked and untracked changes in source repo (and a staged change to verify index untouched).
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello modified\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "newfile.txt"), []byte("untracked content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", repo, "add", "README.md")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add README.md: %v\n%s", err, out)
	}

	// Fork #1 from source task.
	res1, err := mgr.ForkTask(context.Background(), ForkRequest{
		SourceTaskID: srcTask.ID,
		Name:         "try-alt",
		Worktree:     true,
		CarryContext: true,
	})
	if err != nil {
		t.Fatalf("ForkTask #1 failed: %v", err)
	}
	if res1.UsedSharedFolder {
		t.Fatalf("expected isolated worktree, got shared folder")
	}
	if res1.Task.ParentTaskID != "" {
		t.Fatalf("expected empty ParentTaskID for independence, got %q", res1.Task.ParentTaskID)
	}
	if res1.Task.ForkedFrom == nil {
		t.Fatalf("expected ForkedFrom metadata")
	}
	if res1.Task.ForkedFrom.SourceTaskID != srcTask.ID || res1.Task.ForkedFrom.SourcePeer != "local" {
		t.Fatalf("unexpected ForkedFrom: %+v", res1.Task.ForkedFrom)
	}
	if filepath.Clean(res1.Task.Cwd) != filepath.Join(res1.WorktreePath, "sub") {
		t.Fatalf("expected subdir preserved: got %q, want %q", res1.Task.Cwd, filepath.Join(res1.WorktreePath, "sub"))
	}

	// Verify dirty tracked & untracked files were carried into fork #1.
	gotReadme, err := os.ReadFile(filepath.Join(res1.WorktreePath, "README.md"))
	if err != nil || string(gotReadme) != "hello modified\n" {
		t.Fatalf("fork README.md = %q (err=%v), want modified", string(gotReadme), err)
	}
	gotNew, err := os.ReadFile(filepath.Join(res1.WorktreePath, "newfile.txt"))
	if err != nil || string(gotNew) != "untracked content\n" {
		t.Fatalf("fork newfile.txt = %q (err=%v), want untracked content", string(gotNew), err)
	}

	// Verify source repo index still has README.md staged (untouched by temp-index snapshot).
	stagedOut, err := runGitReadOnly(context.Background(), repo, "diff", "--cached", "--name-only")
	if err != nil || stagedOut != "README.md" {
		t.Fatalf("source staged files = %q (err=%v), want README.md", stagedOut, err)
	}

	// Verify path rewriting rewrote the whole source repo top-level path (not just sub/).
	if !strings.Contains(res1.Task.PendingHandoff, filepath.Join(res1.WorktreePath, "README.md")) {
		t.Fatalf("expected top-level source path rewritten in PendingHandoff:\n%s", res1.Task.PendingHandoff)
	}
	if !strings.Contains(res1.Task.PendingHandoff, "WORKSPACE BOUNDARY") {
		t.Fatalf("expected WORKSPACE BOUNDARY notice in PendingHandoff")
	}

	// Now verify Fork #2 OF Fork #1 (linked worktree -> .git is a file!) does NOT nest worktrees!
	if err := os.WriteFile(filepath.Join(res1.WorktreePath, "nested.txt"), []byte("from fork 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res2, err := mgr.ForkTask(context.Background(), ForkRequest{
		SourceTaskID: res1.Task.ID,
		Name:         "second-level",
		Worktree:     true,
		CarryContext: true,
	})
	if err != nil {
		t.Fatalf("ForkTask #2 (fork of fork) failed: %v", err)
	}
	pf, err := PreflightFork(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	wantParent := WorktreeContainerDir(filepath.Join(home, ".dxh", "worktrees"), filepath.Base(repo), pf.RootCommit)
	if filepath.Dir(res2.WorktreePath) != wantParent {
		t.Fatalf("fork-of-fork nested! got %q, want parent %q", res2.WorktreePath, wantParent)
	}
	if _, err := os.Stat(filepath.Join(repo, ".dxh")); !os.IsNotExist(err) {
		t.Fatalf("expected nothing created inside repo checkout, found %s", filepath.Join(repo, ".dxh"))
	}
	gotNested, err := os.ReadFile(filepath.Join(res2.WorktreePath, "nested.txt"))
	if err != nil || string(gotNested) != "from fork 1\n" {
		t.Fatalf("fork #2 missing nested.txt: %q (err=%v)", string(gotNested), err)
	}

	// Verify PendingHandoff survives SQLite reload (simulating /reload or restart before first prompt).
	mgr2, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	snap2, ok := mgr2.Snapshot(res1.Task.ID)
	if !ok {
		t.Fatalf("reloaded manager missing fork #1")
	}
	if !snap2.PendingHandoff {
		t.Fatalf("expected PendingHandoff to survive Manager reload")
	}
	if snap2.Task.ForkedFrom == nil || snap2.Task.ForkedFrom.SourceTaskID != srcTask.ID {
		t.Fatalf("expected ForkedFrom to survive reload, got %+v", snap2.Task.ForkedFrom)
	}
}

func TestForkTask_UnbornHead_And_NonGit_Fallback(t *testing.T) {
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

	// 1. Non-git directory falls back cleanly to shared folder.
	nonGit := t.TempDir()
	res, err := mgr.ForkTask(context.Background(), ForkRequest{
		Cwd:          nonGit,
		Name:         "non-git",
		Harness:      core.HarnessCodex,
		Worktree:     true,
		CarryContext: false,
	})
	if err != nil {
		t.Fatalf("non-git fork failed: %v", err)
	}
	if !res.UsedSharedFolder {
		t.Fatalf("expected UsedSharedFolder=true for non-git dir")
	}

	// 2. Unborn git repo (git init, 0 commits) falls back cleanly to shared folder.
	unborn := t.TempDir()
	if out, err := exec.Command("git", "-C", unborn, "init").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	res2, err := mgr.ForkTask(context.Background(), ForkRequest{
		Cwd:          unborn,
		Name:         "unborn",
		Harness:      core.HarnessCodex,
		Worktree:     true,
		CarryContext: false,
	})
	if err != nil {
		t.Fatalf("unborn repo fork failed: %v", err)
	}
	if !res2.UsedSharedFolder {
		t.Fatalf("expected UsedSharedFolder=true for unborn HEAD repo")
	}
}

func TestPreflightFork_LargeAndSecretWarnings_And_GC(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := initTestGitRepo(t)
	if err := os.WriteFile(filepath.Join(repo, ".env.local"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pf, err := PreflightFork(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(pf.SecretFiles) != 1 || pf.SecretFiles[0] != ".env.local" {
		t.Fatalf("expected .env.local in SecretFiles, got %v", pf.SecretFiles)
	}

	// Snapshot skipping files over 16 bytes.
	if err := os.WriteFile(filepath.Join(repo, "big.bin"), make([]byte, 64), 0o644); err != nil {
		t.Fatal(err)
	}
	snap, err := SnapshotRepoState(context.Background(), repo, SnapshotOptions{
		IncludeLargeFiles: false,
		MaxFileBytes:      16,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.SkippedFiles) != 1 || snap.SkippedFiles[0] != "big.bin" {
		t.Fatalf("expected big.bin skipped, got %v", snap.SkippedFiles)
	}

	// Test GCWorktrees protects active and dirty worktrees, removes clean archived ones.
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

	// Create a clean worktree fork (clean repo first).
	_ = os.Remove(filepath.Join(repo, ".env.local"))
	_ = os.Remove(filepath.Join(repo, "big.bin"))
	f1, err := mgr.ForkTask(context.Background(), ForkRequest{
		Cwd:      repo,
		Name:     "gc-clean",
		Harness:  core.HarnessAgy,
		Worktree: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// While active, GC must skip it.
	gc1, err := mgr.GCWorktrees(context.Background(), repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(gc1.Removed) != 0 || len(gc1.Skipped) == 0 {
		t.Fatalf("expected active worktree skipped, got %+v", gc1)
	}
	// Archive the task (simulate killed in both memory and SQLite), dirty the worktree -> GC must still skip without force.
	mgr.mu.Lock()
	mgr.tasks[f1.Task.ID].task.Archived = true
	archivedCopy := mgr.tasks[f1.Task.ID].task
	mgr.mu.Unlock()
	if err := st.UpdateTask(archivedCopy); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f1.WorktreePath, "unsaved.txt"), []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	gc2, err := mgr.GCWorktrees(context.Background(), repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(gc2.Removed) != 0 {
		t.Fatalf("expected dirty worktree preserved without force, got %+v", gc2)
	}
	// Remove dirty file -> now GC cleans it up!
	_ = os.Remove(filepath.Join(f1.WorktreePath, "unsaved.txt"))
	gc3, err := mgr.GCWorktrees(context.Background(), repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(gc3.Removed) != 1 {
		t.Fatalf("expected clean orphaned worktree removed, got %+v", gc3)
	}
}
