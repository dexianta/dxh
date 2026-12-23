package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func initTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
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
	if err := os.WriteFile(filepath.Join(dir, "base.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "base.txt", ".gitignore")
	run("commit", "-q", "-m", "init")
	return dir
}

func TestInspectGitDiffSummary_UnusualFilenamesAndRenames(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()

	// Filename containing spaces and literal " -> " plus a staged rename.
	weirdName := "a -> b (test).txt"
	if err := os.WriteFile(filepath.Join(repo, weirdName), []byte("line1\nline2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", repo, "mv", "base.txt", "renamed file.txt")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git mv: %v\n%s", err, out)
	}

	sum := InspectGitDiffSummary(ctx, repo)
	if sum.Err != "" {
		t.Fatalf("unexpected diff summary error: %s", sum.Err)
	}
	byPath := map[string]DiffFileEntry{}
	for _, f := range sum.Files {
		byPath[f.Path] = f
	}
	if got, ok := byPath[weirdName]; !ok || !got.Untracked || got.Added != 2 {
		t.Fatalf("weird filename missing or misparsed: %+v", sum.Files)
	}
	if got, ok := byPath["renamed file.txt"]; !ok || got.Status != "R" {
		t.Fatalf("renamed file missing or wrong status: %+v", sum.Files)
	}
	if _, leaked := byPath["base.txt"]; leaked {
		t.Fatalf("rename source should not appear as separate entry: %+v", sum.Files)
	}

	lines, errMsg := InspectGitFileDiff(ctx, sum.RepoRoot, weirdName, true)
	if errMsg != "" || !strings.Contains(strings.Join(lines, "\n"), "+line1") {
		t.Fatalf("expected untracked preview for weird filename, got lines=%v err=%q", lines, errMsg)
	}
}

func TestInspectGitFileDiff_BlocksSymlinkIgnoredAndFIFO(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()

	// 1. Secret outside repo linked via untracked symlink inside repo -> MUST fail.
	outside := filepath.Join(t.TempDir(), "secret.key")
	if err := os.WriteFile(outside, []byte("TOP-SECRET-KEY\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "leak.lnk")); err != nil {
		t.Fatal(err)
	}
	if lines, errMsg := InspectGitFileDiff(ctx, repo, "leak.lnk", true); errMsg == "" || len(lines) > 0 {
		t.Fatalf("symlink escape must be blocked, got lines=%v err=%q", lines, errMsg)
	}

	// 2. Gitignored file (.env) -> MUST NOT be readable via untracked=true.
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("API_SECRET=123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if lines, errMsg := InspectGitFileDiff(ctx, repo, ".env", true); errMsg == "" || len(lines) > 0 {
		t.Fatalf("gitignored file must be rejected for untracked=true, got lines=%v err=%q", lines, errMsg)
	}

	// 3. Tracked file requested with untracked=true -> MUST fail.
	if lines, errMsg := InspectGitFileDiff(ctx, repo, "base.txt", true); errMsg == "" || len(lines) > 0 {
		t.Fatalf("tracked file must be rejected for untracked=true, got lines=%v err=%q", lines, errMsg)
	}

	// 4. Non-git directory -> MUST fail immediately (cannot read /etc/passwd or ~/.ssh/id_rsa).
	nonGit := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonGit, "id_rsa"), []byte("PRIVATE"), 0o600); err != nil {
		t.Fatal(err)
	}
	if lines, errMsg := InspectGitFileDiff(ctx, nonGit, "id_rsa", true); errMsg == "" || len(lines) > 0 {
		t.Fatalf("non-git dir must be rejected, got lines=%v err=%q", lines, errMsg)
	}

	// 5. FIFO inside repo -> MUST fail immediately without blocking!
	fifo := filepath.Join(repo, "named.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err == nil {
		if lines, errMsg := InspectGitFileDiff(ctx, repo, "named.fifo", true); errMsg == "" || len(lines) > 0 {
			t.Fatalf("FIFO must be rejected without blocking, got lines=%v err=%q", lines, errMsg)
		}
	}

	// 6. Traversal outside repo -> MUST fail.
	if lines, errMsg := InspectGitFileDiff(ctx, repo, "../escape", true); errMsg == "" || len(lines) > 0 {
		t.Fatalf("traversal path must be rejected, got lines=%v err=%q", lines, errMsg)
	}
}
