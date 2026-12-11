package manager

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// IsGitRepo reports whether dir sits inside a valid Git working tree.
func IsGitRepo(dir string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "--is-inside-work-tree")
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

func sanitizeWorktreeSlug(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 32 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = fmt.Sprintf("parallel-%s", time.Now().Format("150405"))
	}
	return slug
}

// CreateWorktree creates an isolated git worktree under <repoRoot>/.dxh/worktrees/<slug>
// on a new branch dxh/<slug>, and ensures .dxh/worktrees/ is excluded in .git/info/exclude
// so it never dirties the repository's git status.
func CreateWorktree(repoDir, label string) (wtPath, branch string, err error) {
	repoDir = strings.TrimSpace(repoDir)
	if repoDir == "" {
		return "", "", fmt.Errorf("empty repository directory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	runGit := func(dir string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = err.Error()
			}
			return "", fmt.Errorf("%s", msg)
		}
		return strings.TrimSpace(stdout.String()), nil
	}

	top, err := runGit(repoDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", fmt.Errorf("not a git repo: %w", err)
	}
	commonDir, err := runGit(top, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || commonDir == "" {
		commonDir, err = runGit(top, "rev-parse", "--git-common-dir")
		if err == nil && commonDir != "" && !filepath.IsAbs(commonDir) {
			commonDir = filepath.Join(top, commonDir)
		}
	}
	mainRoot := top
	if commonDir != "" {
		commonDir = filepath.Clean(commonDir)
		ensureGitInfoExclude(commonDir, ".dxh/worktrees/")
		// Inside a linked worktree, --show-toplevel is the worktree itself; placing new
		// worktrees under the main repo root avoids nesting .dxh/worktrees/a/.dxh/worktrees/b.
		if filepath.Base(commonDir) == ".git" {
			mainRoot = filepath.Dir(commonDir)
		}
	}

	wtBase := filepath.Join(mainRoot, ".dxh", "worktrees")
	if err := os.MkdirAll(wtBase, 0o755); err != nil {
		return "", "", fmt.Errorf("create worktree dir: %w", err)
	}

	baseSlug := sanitizeWorktreeSlug(label)
	for i := 0; i < 50; i++ {
		slug := baseSlug
		if i > 0 {
			slug = fmt.Sprintf("%s-%d", baseSlug, i+1)
		}
		candPath := filepath.Join(wtBase, slug)
		candBranch := "dxh/" + slug
		if _, statErr := os.Stat(candPath); statErr == nil {
			continue
		}
		// Check if branch already exists.
		if _, refErr := runGit(top, "show-ref", "--verify", "--quiet", "refs/heads/"+candBranch); refErr == nil {
			continue
		}
		if _, addErr := runGit(top, "worktree", "add", "-b", candBranch, candPath, "HEAD"); addErr != nil {
			return "", "", fmt.Errorf("git worktree add: %w", addErr)
		}
		return candPath, candBranch, nil
	}
	return "", "", fmt.Errorf("could not allocate unique worktree name for %q", baseSlug)
}

func ensureGitInfoExclude(gitCommonDir, entry string) {
	excludePath := filepath.Join(gitCommonDir, "info", "exclude")
	_ = os.MkdirAll(filepath.Dir(excludePath), 0o755)
	b, _ := os.ReadFile(excludePath)
	for _, ln := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(ln) == entry {
			return
		}
	}
	f, err := os.OpenFile(excludePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if len(b) > 0 && b[len(b)-1] != '\n' {
		_, _ = f.WriteString("\n")
	}
	_, _ = f.WriteString(entry + "\n")
}
