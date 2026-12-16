package peer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// DefaultReposDir returns ~/.dxh/repos where isolated remote fork mirrors and worktrees live.
func DefaultReposDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".dxh", "repos"), nil
}

// BundleResult describes a temporary git bundle file produced for remote transfer.
type BundleResult struct {
	Mode      string // "none" | "incremental" | "full"
	Prereq    string // the commit the bundle builds on ("" for a full bundle)
	Path      string // temp file path (empty when Mode == "none"); caller must remove
	RefName   string // refs/dxh/fork/<forkID>
	TipCommit string
	SizeBytes int64
}

// CreateForkBundle creates a named-ref git bundle for snap: incremental from BaseCommit
// when peerHasBase, else self-contained. When !snap.HasDirtyWIP && peerHasBase, returns
// Mode="none" with no bundle file (avoids git's empty-bundle error).
func CreateForkBundle(ctx context.Context, snap manager.GitSnapshot, forkID string, peerHasBase bool) (BundleResult, error) {
	prereq := ""
	if peerHasBase {
		prereq = snap.BaseCommit
	}
	return CreateForkBundleFrom(ctx, snap, forkID, prereq)
}

// CreateForkBundleFrom creates a bundle holding only what the peer lacks beyond prereq, a
// commit the peer has and that is an ancestor of (or equal to) the tip: Mode="none" when
// prereq is the tip, "incremental" (^prereq) otherwise, and a self-contained "full" bundle
// when prereq is empty.
func CreateForkBundleFrom(ctx context.Context, snap manager.GitSnapshot, forkID, prereq string) (BundleResult, error) {
	var res BundleResult
	if snap.WorktreeTop == "" || snap.TipCommit == "" || forkID == "" {
		return res, errors.New("incomplete snapshot or fork ID")
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
	}

	refName := "refs/dxh/fork/" + sanitizeSlug(forkID)
	res.RefName = refName
	res.TipCommit = snap.TipCommit
	res.Prereq = prereq

	if prereq != "" && prereq == snap.TipCommit {
		res.Mode = "none"
		return res, nil
	}

	// Pin tip to a unique temporary ref so git bundle create always has a named ref
	// (bare SHAs fail with "Refusing to create empty bundle").
	if _, err := manager.GitWithEnv(ctx, snap.WorktreeTop, nil, "update-ref", refName, snap.TipCommit); err != nil {
		return res, fmt.Errorf("pin temp fork ref: %w", err)
	}
	defer func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = manager.GitWithEnv(cleanCtx, snap.WorktreeTop, nil, "update-ref", "-d", refName)
	}()

	tmpFile, err := os.CreateTemp("", "dxh-fork-bundle-*.bundle")
	if err != nil {
		return res, fmt.Errorf("create temp bundle file: %w", err)
	}
	bundlePath := tmpFile.Name()
	_ = tmpFile.Close()
	_ = os.Chmod(bundlePath, 0o600)

	args := []string{"bundle", "create", bundlePath}
	if prereq != "" {
		res.Mode = "incremental"
		args = append(args, "^"+prereq, refName)
	} else {
		res.Mode = "full"
		args = append(args, refName)
	}
	if _, err := manager.GitWithEnv(ctx, snap.WorktreeTop, nil, args...); err != nil {
		_ = os.Remove(bundlePath)
		return res, fmt.Errorf("git bundle create (%s): %w", res.Mode, err)
	}
	info, err := os.Stat(bundlePath)
	if err != nil {
		_ = os.Remove(bundlePath)
		return res, err
	}
	res.Path = bundlePath
	res.SizeBytes = info.Size()
	return res, nil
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

// IsolatedMirrorDir computes the stable bare-mirror container directory under reposBaseDir.
func IsolatedMirrorDir(reposBaseDir, repoName, rootCommit string) string {
	slug := sanitizeSlug(repoName)
	if slug == "" {
		slug = "repo"
	}
	if IsValidHexSHA(rootCommit) {
		slug += "-" + strings.ToLower(rootCommit[:8])
	}
	return filepath.Join(reposBaseDir, slug)
}

// resolveContainedRelDir validates relDir and ensures the resulting directory stays strictly
// inside wtPath even after resolving symlinks (blocking path traversal and symlink escapes).
func resolveContainedRelDir(wtPath, relDir string) string {
	relDir = strings.Trim(strings.TrimSpace(filepath.ToSlash(relDir)), "/")
	if relDir == "" || filepath.IsAbs(relDir) {
		return wtPath
	}
	for _, seg := range strings.Split(relDir, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return wtPath
		}
	}
	sub := filepath.Join(wtPath, filepath.FromSlash(relDir))
	st, err := os.Stat(sub)
	if err != nil || !st.IsDir() {
		return wtPath
	}
	realWT, err1 := filepath.EvalSymlinks(wtPath)
	realSub, err2 := filepath.EvalSymlinks(sub)
	if err1 != nil || err2 != nil {
		return wtPath
	}
	realWT = filepath.Clean(realWT)
	realSub = filepath.Clean(realSub)
	if realSub == realWT || strings.HasPrefix(realSub, realWT+string(filepath.Separator)) {
		return sub
	}
	return wtPath
}

// MaterializeResult reports the paths created on the receiving peer.
type MaterializeResult struct {
	WorktreePath string
	WorkCwd      string
	Branch       string
	Isolated     bool
}

// MaterializeIsolatedFork unpacks a fork bundle into ~/.dxh/repos/<repo>/bare.git + worktrees/<slug>.
func MaterializeIsolatedFork(ctx context.Context, reposBaseDir string, b core.ForkBundle, bundlePath string) (MaterializeResult, error) {
	var res MaterializeResult
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
	}
	mirrorRoot := IsolatedMirrorDir(reposBaseDir, b.RepoName, b.RootCommit)
	bareDir := filepath.Join(mirrorRoot, "bare.git")
	wtBase := filepath.Join(mirrorRoot, "worktrees")
	if err := os.MkdirAll(wtBase, 0o755); err != nil {
		return res, fmt.Errorf("create worktree base: %w", err)
	}
	if _, err := os.Stat(filepath.Join(bareDir, "HEAD")); os.IsNotExist(err) {
		if _, err := manager.GitWithEnv(ctx, mirrorRoot, nil, "init", "--bare", bareDir); err != nil {
			return res, fmt.Errorf("init bare mirror: %w", err)
		}
	}

	tip, err := ingestBundleIntoRepo(ctx, bareDir, b, bundlePath)
	if err != nil {
		return res, err
	}

	wtPath, workCwd, branch, err := addForkWorktree(ctx, bareDir, wtBase, b, tip)
	if err != nil {
		return res, err
	}
	res = MaterializeResult{
		WorktreePath: wtPath,
		WorkCwd:      workCwd,
		Branch:       branch,
		Isolated:     true,
	}
	return res, nil
}

// MaterializeExistingFork fetches the fork bundle into an already-validated existing repo on the peer
// and creates a clean isolated worktree under <repoDir>/.dxh/worktrees/<slug> without touching its main checkout.
func MaterializeExistingFork(ctx context.Context, repoDir string, b core.ForkBundle, bundlePath string) (MaterializeResult, error) {
	var res MaterializeResult
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
	}
	top, err := manager.GitReadOnly(ctx, repoDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return res, fmt.Errorf("target path is not a git repo: %w", err)
	}
	commonDir, _ := manager.GitReadOnly(ctx, top, "rev-parse", "--path-format=absolute", "--git-common-dir")
	mainRoot := top
	if commonDir != "" && filepath.Base(commonDir) == ".git" {
		mainRoot = filepath.Dir(commonDir)
		manager.EnsureGitInfoExclude(commonDir, ".dxh/worktrees/")
	}
	wtBase := filepath.Join(mainRoot, ".dxh", "worktrees")
	if err := os.MkdirAll(wtBase, 0o755); err != nil {
		return res, fmt.Errorf("create worktree dir: %w", err)
	}

	tip, err := ingestBundleIntoRepo(ctx, mainRoot, b, bundlePath)
	if err != nil {
		return res, err
	}
	wtPath, workCwd, branch, err := addForkWorktree(ctx, mainRoot, wtBase, b, tip)
	if err != nil {
		return res, err
	}
	return MaterializeResult{
		WorktreePath: wtPath,
		WorkCwd:      workCwd,
		Branch:       branch,
		Isolated:     false,
	}, nil
}

// MaterializeNewDirFork initializes a brand-new repository at destDir using git init + git fetch <bundle>
// (never git clone <bundle>, which fails on non-HEAD single-ref bundles), restores origin, and checks out the branch.
func MaterializeNewDirFork(ctx context.Context, destDir string, b core.ForkBundle, bundlePath string) (res MaterializeResult, err error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
	}
	if bundlePath == "" {
		return res, errors.New("new_dir fork requires a full git bundle")
	}
	_, statErr := os.Stat(destDir)
	createdDir := os.IsNotExist(statErr)
	cleanupOnErr := false // set only once destDir is known to be absent or empty
	defer func() {
		if err == nil || !cleanupOnErr {
			return
		}
		// Leave the destination as we found it (absent or empty) so a retry can succeed.
		if createdDir {
			_ = os.RemoveAll(destDir)
			return
		}
		if entries, readErr := os.ReadDir(destDir); readErr == nil {
			for _, e := range entries {
				_ = os.RemoveAll(filepath.Join(destDir, e.Name()))
			}
		}
	}()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return res, fmt.Errorf("create destination folder: %w", err)
	}
	entries, err := os.ReadDir(destDir)
	if err != nil {
		return res, err
	}
	if len(entries) > 0 {
		return res, fmt.Errorf("destination folder %q is not empty", destDir)
	}
	cleanupOnErr = true

	if _, err := manager.GitWithEnv(ctx, destDir, nil, "init"); err != nil {
		return res, fmt.Errorf("git init: %w", err)
	}
	tip, err := ingestBundleIntoRepo(ctx, destDir, b, bundlePath)
	if err != nil {
		return res, err
	}
	if strings.TrimSpace(b.OriginURL) != "" {
		_, _ = manager.GitWithEnv(ctx, destDir, nil, "remote", "add", "origin", strings.TrimSpace(b.OriginURL))
	}

	rawBr := strings.TrimSpace(b.TargetBranch)
	rawBr = strings.TrimPrefix(strings.TrimPrefix(rawBr, "dxh/"), "dxh-")
	for strings.HasPrefix(strings.ToLower(rawBr), "fork-") || strings.HasPrefix(strings.ToLower(rawBr), "fork:") {
		rawBr = strings.TrimSpace(rawBr[5:])
	}
	slug := sanitizeSlug(rawBr)
	if slug == "" {
		slug = sanitizeSlug(b.Title)
	}
	if slug == "" {
		slug = "session"
	}
	branch := "dxh/fork-" + slug
	env := append(os.Environ(), "GIT_LFS_SKIP_SMUDGE=1")
	if _, err := manager.GitWithEnv(ctx, destDir, env, "checkout", "-b", branch, tip); err != nil {
		return res, fmt.Errorf("git checkout branch: %w", err)
	}
	if b.HasDirtyWIP && b.BaseCommit != "" {
		if _, err := manager.GitWithEnv(ctx, destDir, env, "reset", "--mixed", b.BaseCommit); err != nil {
			return res, fmt.Errorf("restore dirty working tree: %w", err)
		}
	}
	workCwd := resolveContainedRelDir(destDir, b.RelDir)
	return MaterializeResult{
		WorktreePath: destDir,
		WorkCwd:      workCwd,
		Branch:       branch,
		Isolated:     false,
	}, nil
}

func ingestBundleIntoRepo(ctx context.Context, repoDir string, b core.ForkBundle, bundlePath string) (string, error) {
	if b.BundleMode == "none" {
		if b.BaseCommit == "" {
			return "", errors.New("bundle_mode=none requires base_commit")
		}
		if !repoHasCommit(ctx, repoDir, b.BaseCommit) {
			return "", fmt.Errorf("prerequisite commit %s not found in target repo (resend full bundle)", b.BaseCommit)
		}
		return b.BaseCommit, nil
	}
	if bundlePath == "" {
		return "", errors.New("missing git bundle payload")
	}

	expectedRef := "refs/dxh/fork/" + sanitizeSlug(b.ForkID)
	expectedTip := b.BaseCommit
	if b.HasDirtyWIP && b.WIPCommit != "" {
		expectedTip = b.WIPCommit
	}

	// Verify bundle heads and prerequisites against target repo.
	headsOut, err := manager.GitWithEnv(ctx, repoDir, nil, "bundle", "list-heads", bundlePath)
	if err != nil {
		return "", fmt.Errorf("invalid git bundle: %w", err)
	}
	foundTip := ""
	for _, line := range strings.Split(headsOut, "\n") {
		parts := strings.Fields(line)
		if len(parts) >= 2 && parts[1] == expectedRef {
			foundTip = parts[0]
			break
		}
	}
	if foundTip == "" {
		return "", fmt.Errorf("bundle missing expected ref %s", expectedRef)
	}
	if expectedTip != "" && foundTip != expectedTip {
		return "", fmt.Errorf("bundle tip %s does not match declared tip %s", foundTip, expectedTip)
	}

	if _, err := manager.GitWithEnv(ctx, repoDir, nil, "bundle", "verify", bundlePath); err != nil {
		return "", fmt.Errorf("git bundle verify failed: %w", err)
	}

	incomingRef := "refs/dxh/incoming/" + sanitizeSlug(b.ForkID)
	if _, err := manager.GitWithEnv(ctx, repoDir, nil, "-c", "transfer.fsckObjects=true", "fetch", "--no-tags", bundlePath, expectedRef+":"+incomingRef); err != nil {
		return "", fmt.Errorf("fetch fork bundle: %w", err)
	}
	defer func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = manager.GitWithEnv(cleanCtx, repoDir, nil, "update-ref", "-d", incomingRef)
	}()

	// If dirty WIP commit was sent, verify its first parent is BaseCommit.
	if b.HasDirtyWIP && b.BaseCommit != "" {
		parent, err := manager.GitReadOnly(ctx, repoDir, "rev-parse", foundTip+"^1")
		if err != nil || parent != b.BaseCommit {
			return "", fmt.Errorf("WIP commit parent mismatch (got %q, expected %q)", parent, b.BaseCommit)
		}
	}
	return foundTip, nil
}

// ForkWorktreeSlug is the worktree folder and branch suffix a fork gets on the peer
// (".dxh/worktrees/<slug>", branch "dxh/<slug>"), before any "-2" collision suffix. The
// TUI uses it to show the destination before the fork is made.
func ForkWorktreeSlug(targetBranch, title string) string {
	rawLabel := strings.TrimSpace(targetBranch)
	rawLabel = strings.TrimPrefix(rawLabel, "dxh/")
	rawLabel = strings.TrimPrefix(rawLabel, "dxh-")
	for strings.HasPrefix(strings.ToLower(rawLabel), "fork-") || strings.HasPrefix(strings.ToLower(rawLabel), "fork:") {
		rawLabel = strings.TrimSpace(rawLabel[5:])
	}
	baseSlug := sanitizeSlug(rawLabel)
	if baseSlug == "" {
		rawTitle := strings.TrimSpace(title)
		for strings.HasPrefix(strings.ToLower(rawTitle), "fork-") || strings.HasPrefix(strings.ToLower(rawTitle), "fork:") {
			rawTitle = strings.TrimSpace(rawTitle[5:])
		}
		baseSlug = sanitizeSlug(rawTitle)
	}
	if baseSlug == "" {
		baseSlug = "session" // e.g. a title with no ASCII letters or digits
	}
	if !strings.HasPrefix(baseSlug, "fork-") {
		baseSlug = "fork-" + baseSlug
	}
	if len(baseSlug) > 36 {
		baseSlug = strings.TrimRight(baseSlug[:36], "-")
	}
	return baseSlug
}

func addForkWorktree(ctx context.Context, gitRepoDir, wtBase string, b core.ForkBundle, tip string) (wtPath, workCwd, branch string, err error) {
	baseSlug := ForkWorktreeSlug(b.TargetBranch, b.Title)
	env := append(os.Environ(), "GIT_LFS_SKIP_SMUDGE=1")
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
		if _, refErr := manager.GitReadOnly(ctx, gitRepoDir, "show-ref", "--verify", "--quiet", "refs/heads/"+candBranch); refErr == nil {
			continue
		}
		if _, addErr := manager.GitWithEnv(ctx, gitRepoDir, env, "worktree", "add", "-b", candBranch, candPath, tip); addErr != nil {
			return "", "", "", fmt.Errorf("git worktree add: %w", addErr)
		}
		if b.HasDirtyWIP && b.BaseCommit != "" {
			if _, resetErr := manager.GitWithEnv(ctx, candPath, env, "reset", "--mixed", b.BaseCommit); resetErr != nil {
				_, _ = manager.GitWithEnv(ctx, gitRepoDir, env, "worktree", "remove", "--force", candPath)
				return "", "", "", fmt.Errorf("restore dirty working tree: %w", resetErr)
			}
		}
		workDir := resolveContainedRelDir(candPath, b.RelDir)
		return candPath, workDir, candBranch, nil
	}
	return "", "", "", fmt.Errorf("could not allocate unique worktree for %q", baseSlug)
}

// ExportDeltaBundle bundles commits since sinceCommit (plus a temp-index WIP snapshot if dirty)
// from a forked task's worktree for pulling back to the source machine.
func ExportDeltaBundle(ctx context.Context, taskCwd, sinceCommit, exportID string) (bundlePath, refName, tipCommit string, hasChanges bool, err error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
	}
	snap, err := manager.SnapshotRepoState(ctx, taskCwd, manager.SnapshotOptions{ExcludeSecrets: true})
	if err != nil {
		return "", "", "", false, err
	}
	if sinceCommit != "" && snap.TipCommit == sinceCommit {
		return "", "", snap.TipCommit, false, nil
	}

	refName = "refs/dxh/export/" + sanitizeSlug(exportID)
	if _, err := manager.GitWithEnv(ctx, snap.WorktreeTop, nil, "update-ref", refName, snap.TipCommit); err != nil {
		return "", "", "", false, fmt.Errorf("pin export ref: %w", err)
	}
	defer func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = manager.GitWithEnv(cleanCtx, snap.WorktreeTop, nil, "update-ref", "-d", refName)
	}()

	tmpFile, err := os.CreateTemp("", "dxh-export-*.bundle")
	if err != nil {
		return "", "", "", false, err
	}
	bundlePath = tmpFile.Name()
	_ = tmpFile.Close()
	_ = os.Chmod(bundlePath, 0o600)

	args := []string{"bundle", "create", bundlePath}
	if sinceCommit != "" && repoHasCommit(ctx, snap.WorktreeTop, sinceCommit) {
		args = append(args, "^"+sinceCommit, refName)
	} else {
		args = append(args, refName)
	}
	if _, err := manager.GitWithEnv(ctx, snap.WorktreeTop, nil, args...); err != nil {
		_ = os.Remove(bundlePath)
		return "", "", "", false, fmt.Errorf("git bundle create (export): %w", err)
	}
	return bundlePath, refName, snap.TipCommit, true, nil
}

// FetchDeltaBundle fetches a pulled-back bundle into refs/heads/dxh/from-<peer>/<slug> in localRepoDir
// without modifying the user's checked-out branch or working tree.
func FetchDeltaBundle(ctx context.Context, localRepoDir, bundlePath, peerName, slug string) (localBranch string, err error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
	}
	headsOut, err := manager.GitWithEnv(ctx, localRepoDir, nil, "bundle", "list-heads", bundlePath)
	if err != nil {
		return "", fmt.Errorf("inspect delta bundle: %w", err)
	}
	srcRef := ""
	for _, line := range strings.Split(headsOut, "\n") {
		parts := strings.Fields(line)
		if len(parts) >= 2 && strings.HasPrefix(parts[1], "refs/dxh/export/") {
			srcRef = parts[1]
			break
		}
	}
	if srcRef == "" {
		return "", errors.New("delta bundle missing refs/dxh/export/* ref")
	}
	if _, err := manager.GitWithEnv(ctx, localRepoDir, nil, "bundle", "verify", bundlePath); err != nil {
		return "", fmt.Errorf("verify delta bundle: %w", err)
	}

	branchSlug := sanitizeSlug(slug)
	if branchSlug == "" {
		branchSlug = time.Now().Format("150405")
	}
	baseBranch := fmt.Sprintf("dxh/from-%s/%s", sanitizeSlug(peerName), branchSlug)
	// Never force-overwrite an existing local branch (the user may have committed on it).
	// Try fast-forward on baseBranch first; if diverged, allocate a fresh suffix (-2, -3, ...).
	for i := 0; i < 50; i++ {
		cand := baseBranch
		if i > 0 {
			cand = fmt.Sprintf("%s-%d", baseBranch, i+1)
		}
		refSpec := fmt.Sprintf("%s:refs/heads/%s", srcRef, cand)
		if _, err := manager.GitWithEnv(ctx, localRepoDir, nil, "-c", "transfer.fsckObjects=true", "fetch", "--no-tags", bundlePath, refSpec); err == nil {
			return cand, nil
		}
	}
	return "", fmt.Errorf("fetch delta bundle: could not allocate non-conflicting branch for %s", baseBranch)
}

// ResolveKnownRepos scans SQLite-recorded cwds + the isolated mirror without running slow harness discovery.
// knownCwds come most recently used first; matches keep that order within each MatchBy
// group, origin matches first.
func ResolveKnownRepos(ctx context.Context, knownCwds []string, reposBaseDir string, req ResolveRepoRequest) ResolveRepoResponse {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}
	var resp ResolveRepoResponse
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		codeDir := filepath.Join(home, "code")
		if st, err := os.Stat(codeDir); err == nil && st.IsDir() {
			resp.DefaultBaseDir = "~/code"
		}
	}

	// Check isolated mirror first.
	if reposBaseDir != "" {
		resp.IsolatedDir = IsolatedMirrorDir(reposBaseDir, req.RepoName, req.RootCommit)
	}
	if reposBaseDir != "" && req.BaseCommit != "" {
		bareDir := filepath.Join(resp.IsolatedDir, "bare.git")
		if repoHasCommit(ctx, bareDir, req.BaseCommit) {
			resp.IsolatedHasBase = true
		}
	}

	wantOrigin := manager.NormalizeOriginURL(req.OriginURL)
	wantRoot := strings.TrimSpace(req.RootCommit)
	seenCommon := make(map[string]bool)
	var originMatches, rootMatches []RepoMatch

	reposBaseClean := filepath.Clean(reposBaseDir)
	for _, cwd := range knownCwds {
		cwd = strings.TrimSpace(cwd)
		if cwd == "" {
			continue
		}
		cleanCwd := filepath.Clean(cwd)
		if reposBaseClean != "" && strings.HasPrefix(cleanCwd, reposBaseClean+string(filepath.Separator)) {
			continue // skip ~/.dxh/repos mirrors
		}
		if st, err := os.Stat(cleanCwd); err != nil || !st.IsDir() {
			continue
		}
		top, err := manager.GitReadOnly(ctx, cleanCwd, "rev-parse", "--show-toplevel")
		if err != nil {
			continue
		}
		commonDir, err := manager.GitReadOnly(ctx, top, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil || commonDir == "" {
			commonDir = top
		}
		commonDir = filepath.Clean(commonDir)
		if seenCommon[commonDir] {
			continue
		}
		seenCommon[commonDir] = true

		mainRoot := top
		if filepath.Base(commonDir) == ".git" {
			mainRoot = filepath.Dir(commonDir)
		}

		// The same repository means the same root commit; a matching origin URL only ranks
		// it first. (Without a root commit to compare, an origin match has to do.)
		if wantRoot != "" && manager.FirstRootCommit(ctx, mainRoot) != wantRoot {
			continue
		}
		matchedBy := ""
		if wantOrigin != "" {
			if rawOrigin, err := manager.GitReadOnly(ctx, mainRoot, "remote", "get-url", "origin"); err == nil {
				if manager.NormalizeOriginURL(rawOrigin) == wantOrigin {
					matchedBy = "origin"
				}
			}
		}
		if matchedBy == "" && wantRoot != "" {
			matchedBy = "root_commit"
		}
		if matchedBy == "" {
			continue
		}
		m := RepoMatch{
			Path:    mainRoot,
			HasBase: req.BaseCommit != "" && repoHasCommit(ctx, mainRoot, req.BaseCommit),
			MatchBy: matchedBy,
		}
		if matchedBy == "origin" {
			originMatches = append(originMatches, m)
		} else {
			rootMatches = append(rootMatches, m)
		}
	}

	resp.Matches = append(originMatches, rootMatches...)
	return resp
}

func repoHasCommit(ctx context.Context, repoDir, sha string) bool {
	sha = strings.TrimSpace(sha)
	if sha == "" || repoDir == "" {
		return false
	}
	_, err := manager.GitReadOnly(ctx, repoDir, "cat-file", "-e", sha+"^{commit}")
	return err == nil
}

func sanitizeSlug(s string) string {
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
		if b.Len() >= 36 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}
