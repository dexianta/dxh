package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestListFilesGitHandlesUnicodeSpacesAndIgnoredEmptyRepo(t *testing.T) {
	repo := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, out)
		}
	}
	run("init", "-q")

	// Empty repo containing only a gitignored file must NOT fall back to WalkDir and expose it.
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".env\n.gitignore\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ListFiles(repo); len(got) != 0 {
		t.Fatalf("expected empty list for git repo with only ignored files, got %v", got)
	}

	// Non-ASCII filename and filename with leading/trailing spaces must come back unquoted.
	unicodeFile := "café résumé.txt"
	spacedFile := " lead space.txt"
	for _, name := range []string{unicodeFile, spacedFile} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte("ok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := ListFiles(repo)
	if !slices.Contains(got, unicodeFile) {
		t.Fatalf("expected unquoted unicode filename %q in %v", unicodeFile, got)
	}
	if !slices.Contains(got, spacedFile) {
		t.Fatalf("expected spaced filename %q in %v", spacedFile, got)
	}
	if slices.Contains(got, ".env") {
		t.Fatalf("ignored .env should not appear in %v", got)
	}
}
