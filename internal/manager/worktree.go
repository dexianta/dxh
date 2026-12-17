package manager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// worktreeAllocMu serializes fork worktree name reservation across local forks and the
// peer server within one dxh process so concurrent forks targeting the same outside
// container (~/.dxh/worktrees/<repo>-<root8>/) can never pick or delete each other's path.
var worktreeAllocMu sync.Mutex

// DefaultWorktreesDir returns ~/.dxh/worktrees where local and remote fork worktrees live,
// keeping project checkouts completely untouched.
func DefaultWorktreesDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".dxh", "worktrees"), nil
}

// IsValidHexSHA reports whether s is a canonical 40-character hexadecimal Git object ID.
func IsValidHexSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < 40; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// SanitizeSlug turns s into a lowercase ASCII path/branch slug bounded to maxLen bytes.
func SanitizeSlug(s string, maxLen int) string {
	if maxLen <= 0 {
		maxLen = 36
	}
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
		if b.Len() >= maxLen {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// WorktreeContainerDir returns <worktreesBaseDir>/<repo-slug>-<root8>, grouping a repo's
// fork worktrees outside the project folder while distinguishing repos with the same name.
func WorktreeContainerDir(worktreesBaseDir, repoName, rootCommit string) string {
	slug := SanitizeSlug(repoName, 36)
	if slug == "" {
		slug = "repo"
	}
	if IsValidHexSHA(rootCommit) {
		slug += "-" + strings.ToLower(rootCommit[:8])
	}
	return filepath.Join(worktreesBaseDir, slug)
}

// ForkWorktreeName computes the base worktree folder name <name> (for folder
// ~/.dxh/worktrees/<repo>-<root8>/<name> and branch dxh/fork-<name>) before any -2/-3
// collision suffix. Non-ASCII or empty names fall back to "session".
func ForkWorktreeName(targetBranch, title string) string {
	stripPrefixes := func(raw string) string {
		s := strings.TrimSpace(raw)
		s = strings.TrimPrefix(s, "dxh/")
		s = strings.TrimPrefix(s, "dxh-")
		for strings.HasPrefix(strings.ToLower(s), "fork-") || strings.HasPrefix(strings.ToLower(s), "fork:") {
			s = strings.TrimSpace(s[5:])
		}
		return s
	}
	base := SanitizeSlug(stripPrefixes(targetBranch), 36)
	if base == "" {
		base = SanitizeSlug(stripPrefixes(title), 36)
	}
	if base == "" {
		base = "session"
	}
	return base
}

// ReadWorktreeGitDir reads a linked worktree's .git file and returns the resolved gitdir
// path (e.g. <repo>/.git/worktrees/<name>), or "" if wtPath does not have a .git file.
func ReadWorktreeGitDir(wtPath string) string {
	raw, err := os.ReadFile(filepath.Join(wtPath, ".git"))
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(raw))
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = strings.TrimSpace(line[:nl])
	}
	target, ok := strings.CutPrefix(line, "gitdir:")
	if !ok {
		return ""
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(wtPath, target)
	}
	return filepath.Clean(target)
}

// ReadWorktreeCommonDir resolves a linked worktree's common git directory without spawning git.
func ReadWorktreeCommonDir(wtPath string) string {
	gitDir := ReadWorktreeGitDir(wtPath)
	if gitDir == "" {
		return ""
	}
	if raw, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		rel := strings.TrimSpace(string(raw))
		if rel != "" {
			if !filepath.IsAbs(rel) {
				rel = filepath.Join(gitDir, rel)
			}
			return filepath.Clean(rel)
		}
	}
	// Legacy fallback: <commonDir>/worktrees/<name>
	if filepath.Base(filepath.Dir(gitDir)) == "worktrees" {
		return filepath.Clean(filepath.Dir(filepath.Dir(gitDir)))
	}
	return ""
}

// WriteWorktreeProjectRoot records the logical project checkout root inside the worktree's
// git admin directory (<gitdir>/dxh-project-root) so Catalog tab grouping works for all
// repository layouts (including bare+worktrees and --separate-git-dir) without dirtying
// git status or running git on render.
func WriteWorktreeProjectRoot(wtPath, projectRoot string) {
	projectRoot = strings.TrimSpace(projectRoot)
	if wtPath == "" || projectRoot == "" {
		return
	}
	gitDir := ReadWorktreeGitDir(wtPath)
	if gitDir == "" {
		return
	}
	_ = os.WriteFile(filepath.Join(gitDir, "dxh-project-root"), []byte(filepath.Clean(projectRoot)+"\n"), 0o644)
}

// ReadWorktreeProjectRoot returns the project checkout root recorded in the worktree's git
// admin dir, or infers it from /.git/worktrees/ without spawning git. Returns "" when the
// worktree is attached to a bare mirror or cannot be resolved.
func ReadWorktreeProjectRoot(wtPath string) (projectRoot, gitDir string) {
	gitDir = ReadWorktreeGitDir(wtPath)
	if gitDir == "" {
		return "", ""
	}
	if raw, err := os.ReadFile(filepath.Join(gitDir, "dxh-project-root")); err == nil {
		if root := strings.TrimSpace(string(raw)); root != "" {
			return filepath.Clean(root), gitDir
		}
	}
	marker := string(filepath.Separator) + ".git" + string(filepath.Separator) + "worktrees" + string(filepath.Separator)
	if idx := strings.Index(gitDir, marker); idx > 0 {
		return filepath.Clean(gitDir[:idx]), gitDir
	}
	return "", gitDir
}

// AllocateForkWorktree creates a unique git worktree at <wtBase>/<name> on branch
// dxh/fork-<name> (adding a matching -2, -3, ... suffix to both on collision). It claims
// the destination directory atomically with os.Mkdir before running git so concurrent
// callers (including isolated vs existing forks sharing ~/.dxh/worktrees/<repo>-<root8>/)
// never collide or delete another fork's checkout.
//
// If onAlloc is non-nil it is called with the claimed path and branch BEFORE git worktree
// add runs; returning a non-nil error aborts allocation and removes the empty claimed dir.
// On any failure after allocation (failing hook, cancelled context, reset error), only
// worktrees and branches created by this call are cleaned up using a fresh context.
func AllocateForkWorktree(
	ctx context.Context,
	gitRepoDir, wtBase, baseName, tip, baseCommit string,
	hasDirtyWIP bool,
	onAlloc func(wtPath, branch string) error,
) (wtPath, branch string, err error) {
	if err := os.MkdirAll(wtBase, 0o755); err != nil {
		return "", "", fmt.Errorf("create worktree dir: %w", err)
	}
	if baseName == "" {
		baseName = "session"
	}
	env := append(append(NoPromptEnv(nil), SSHBatchEnv(ctx, gitRepoDir)...), "GIT_LFS_SKIP_SMUDGE=1")
	for i := 0; i < 50; i++ {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		name := baseName
		if i > 0 {
			name = fmt.Sprintf("%s-%d", baseName, i+1)
		}
		candPath := filepath.Join(wtBase, name)
		candBranch := "dxh/fork-" + name

		// Atomically reserve candPath and verify candBranch doesn't already exist under
		// the process-wide allocation mutex before releasing it for the slower git checkout.
		worktreeAllocMu.Lock()
		mkErr := os.Mkdir(candPath, 0o755)
		if mkErr != nil {
			worktreeAllocMu.Unlock()
			if errors.Is(mkErr, os.ErrExist) {
				continue
			}
			return "", "", fmt.Errorf("reserve worktree dir: %w", mkErr)
		}
		if _, refErr := runGitReadOnly(ctx, gitRepoDir, "show-ref", "--verify", "--quiet", "refs/heads/"+candBranch); refErr == nil {
			_ = os.Remove(candPath)
			worktreeAllocMu.Unlock()
			continue
		}
		var allocErr error
		if onAlloc != nil {
			allocErr = onAlloc(candPath, candBranch)
		}
		if allocErr != nil {
			_ = os.Remove(candPath)
			worktreeAllocMu.Unlock()
			return "", "", fmt.Errorf("record fork allocation: %w", allocErr)
		}
		worktreeAllocMu.Unlock()

		if _, addErr := runGitWithEnv(ctx, gitRepoDir, env, "-c", "credential.interactive=never", "worktree", "add", "-b", candBranch, candPath, tip); addErr != nil {
			// If an external git process created candBranch right after our show-ref check
			// and candPath is still empty, do NOT delete that pre-existing branch — release
			// our empty placeholder dir and try the next suffix instead.
			if isEmptyDir(candPath) && strings.Contains(strings.ToLower(addErr.Error()), "already exists") {
				_ = os.Remove(candPath)
				continue
			}
			RemoveWorktreeAndBranch(gitRepoDir, candPath, candBranch)
			return "", "", fmt.Errorf("git worktree add: %w", addErr)
		}
		if hasDirtyWIP && baseCommit != "" {
			if _, resetErr := runGitWithEnv(ctx, candPath, env, "-c", "credential.interactive=never", "reset", "--mixed", baseCommit); resetErr != nil {
				RemoveWorktreeAndBranch(gitRepoDir, candPath, candBranch)
				return "", "", fmt.Errorf("restore dirty working tree: %w", resetErr)
			}
		}
		return candPath, candBranch, nil
	}
	return "", "", fmt.Errorf("could not allocate unique fork worktree for %q", baseName)
}

func isEmptyDir(path string) bool {
	entries, err := os.ReadDir(path)
	return err == nil && len(entries) == 0
}

// RemoveWorktreeIfBranchMatches removes wtPath and branch only if wtPath does not belong
// to a different branch (guarding pending-recovery cleanup from deleting a live worktree
// that later reused the same directory name).
func RemoveWorktreeIfBranchMatches(gitRepoDir, wtPath, branch string) {
	if wtPath == "" {
		return
	}
	if branch != "" {
		if gitDir := ReadWorktreeGitDir(wtPath); gitDir != "" {
			if raw, err := os.ReadFile(filepath.Join(gitDir, "HEAD")); err == nil {
				line := strings.TrimSpace(string(raw))
				if ref, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok {
					if strings.TrimSpace(ref) != branch {
						return // Another fork now owns this directory on a different branch.
					}
				}
			}
		}
	}
	RemoveWorktreeAndBranch(gitRepoDir, wtPath, branch)
}

// RemoveWorktreeAndBranch forcefully removes a fork worktree (including locked ones via
// -f -f), prunes its admin entry, and deletes its dxh/fork-* branch using a fresh context
// so cleanup completes even when the caller's context was cancelled.
func RemoveWorktreeAndBranch(gitRepoDir, wtPath, branch string) {
	cleanCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if gitRepoDir == "" && wtPath != "" {
		gitRepoDir = ReadWorktreeCommonDir(wtPath)
		if gitRepoDir == "" {
			if cd, err := runGitReadOnly(cleanCtx, wtPath, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil && cd != "" {
				gitRepoDir = cd
			}
		}
	}
	if gitRepoDir != "" && wtPath != "" {
		_, _ = runGitWithEnv(cleanCtx, gitRepoDir, nil, "worktree", "remove", "--force", "--force", wtPath)
	}
	if wtPath != "" {
		_ = os.RemoveAll(wtPath)
		// Best-effort remove now-empty container directory (os.Remove only removes empty dirs).
		_ = os.Remove(filepath.Dir(wtPath))
	}
	if gitRepoDir != "" {
		_, _ = runGitWithEnv(cleanCtx, gitRepoDir, nil, "worktree", "prune")
		if strings.HasPrefix(branch, "dxh/fork-") {
			_, _ = runGitWithEnv(cleanCtx, gitRepoDir, nil, "branch", "-D", branch)
		}
	}
}

// IsGitRepo reports whether dir sits inside a valid Git working tree.
func IsGitRepo(dir string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := runGitReadOnly(ctx, dir, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

func sanitizeWorktreeSlug(s string) string {
	slug := SanitizeSlug(s, 32)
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

	top, err := runGitReadOnly(ctx, repoDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", fmt.Errorf("not a git repo: %w", err)
	}
	commonDir, err := resolveGitCommonDir(ctx, top)
	mainRoot := top
	if err == nil && commonDir != "" {
		ensureGitInfoExclude(commonDir, ".dxh/worktrees/")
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
		if _, refErr := runGitReadOnly(ctx, top, "show-ref", "--verify", "--quiet", "refs/heads/"+candBranch); refErr == nil {
			continue
		}
		if _, addErr := runGitWithEnv(ctx, top, nil, "worktree", "add", "-b", candBranch, candPath, "HEAD"); addErr != nil {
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
