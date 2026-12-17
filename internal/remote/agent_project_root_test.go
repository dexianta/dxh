package remote

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestRemoteProjectRoot_OutsideWorktreesRollUpToProjectNotHome(t *testing.T) {
	home := t.TempDir()
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	t.Setenv("HOME", home)

	// 1. Existing-clone fork worktree under ~/.dxh/worktrees/microset-1a2b3c4d/fix
	projDir := filepath.Join(home, "code", "microset")
	wtGitDir := filepath.Join(projDir, ".git", "worktrees", "fix")
	wtDir := filepath.Join(home, ".dxh", "worktrees", "microset-1a2b3c4d", "fix")
	for _, d := range []string{wtGitDir, wtDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+wtGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := projectRootForRemoteFolder(wtDir); got != projDir {
		t.Fatalf("projectRootForRemoteFolder(%q) = %q, want %q (never $HOME)", wtDir, got, projDir)
	}

	// 2. Isolated bare-mirror worktree under ~/.dxh/worktrees/other-deadbeef/try
	isoGitDir := filepath.Join(home, ".dxh", "repos", "other-deadbeef", "bare.git", "worktrees", "try")
	isoWT := filepath.Join(home, ".dxh", "worktrees", "other-deadbeef", "try")
	for _, d := range []string{isoGitDir, isoWT} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(isoWT, ".git"), []byte("gitdir: "+isoGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := projectRootForRemoteFolder(isoWT); got != manager.CatalogTabRemoteForks {
		t.Fatalf("projectRootForRemoteFolder(isolated) = %q, want %q", got, manager.CatalogTabRemoteForks)
	}

	// 3. buildSessionsPayload populates ProjectRoot on SessionSummary and resolves folders cleanly.
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	task, err := mgr.CreateTask("fork: microset work", core.HarnessClaude, wtDir)
	if err != nil {
		t.Fatal(err)
	}
	ag := &Agent{mgr: mgr}
	sessions, folders := ag.buildSessionList()
	var found *SessionSummary
	for i := range sessions {
		if sessions[i].TaskID == task.ID {
			found = &sessions[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected session summary for %s", task.ID)
	}
	if found.ProjectRoot != projDir {
		t.Fatalf("SessionSummary.ProjectRoot = %q, want %q", found.ProjectRoot, projDir)
	}
	for _, f := range folders {
		if f == home {
			t.Fatalf("folders must not include $HOME (%q): %v", home, folders)
		}
	}
	hasProj := false
	for _, f := range folders {
		if f == projDir {
			hasProj = true
		}
	}
	if !hasProj {
		t.Fatalf("expected %q in folders list, got %v", projDir, folders)
	}
}
