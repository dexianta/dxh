package manager

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

const (
	// DefaultForkMaxUntrackedFileBytes skips individual untracked files larger than 10 MiB
	// unless the user explicitly opts in, avoiding accidentally snapshotting dumps or builds.
	DefaultForkMaxUntrackedFileBytes = 10 << 20

	// maxPersistedHandoffBytes bounds tasks.pending_handoff in SQLite.
	maxPersistedHandoffBytes = 24 << 10
)

// Snapshot errors for folders a remote fork cannot carry at all.
var (
	ErrNotGitRepo = errors.New("not a git repository")
	ErrUnbornHead = errors.New("repository has no commits yet (unborn HEAD)")
)

// ForkPreflight describes repository state and potential warnings before forking.
type ForkPreflight struct {
	IsGitRepo      bool
	HasCommits     bool
	HasConflicts   bool
	IsShallow      bool
	UsesLFS        bool
	MainRepoRoot   string
	WorktreeTop    string
	RelDir         string
	Branch         string
	BaseCommit     string
	OriginURL      string
	RootCommit     string
	DirtyTracked   bool
	UntrackedCount int
	UntrackedBytes int64
	LargeFiles     []string // repo-relative untracked paths > DefaultForkMaxUntrackedFileBytes
	SecretFiles    []string // repo-relative untracked paths matching likely secret patterns
	Warnings       []string
}

// HasLocalChanges reports whether the working tree has tracked modifications or untracked
// non-ignored files that warrant isolating into a separate git worktree.
func (pf ForkPreflight) HasLocalChanges() bool {
	return pf.DirtyTracked || pf.UntrackedCount > 0
}

// GitSnapshot holds the immutable commit objects produced by SnapshotRepoState.
type GitSnapshot struct {
	MainRepoRoot string
	WorktreeTop  string
	CommonDir    string
	RelDir       string
	Branch       string
	OriginURL    string
	RootCommit   string
	BaseCommit   string
	TreeSHA      string // deterministic tree SHA of the working tree snapshot
	WIPCommit    string // empty when working tree matched HEAD
	TipCommit    string // WIPCommit if dirty, else BaseCommit
	// RemoteBase is the merge-base of HEAD with the branch's upstream on origin (or, with
	// no upstream, with origin's default branch): the newest commit origin already holds.
	// A peer that has it, or can fetch it, needs only the commits after it. Empty when
	// there is no such remote-tracking ref.
	RemoteBase   string
	HasDirtyWIP  bool
	DiffStat     string
	SkippedFiles []string
	UsesLFS      bool
}

// SnapshotOptions configures SnapshotRepoState.
type SnapshotOptions struct {
	IncludeLargeFiles bool
	ExcludeSecrets    bool  // when true (default for remote transfers), skip untracked files matching looksLikeSecretFile
	MaxFileBytes      int64 // 0 -> DefaultForkMaxUntrackedFileBytes
}

// ForkRequest describes a local session fork operation.
type ForkRequest struct {
	// Source identification (at most one of SourceTaskID or SourceSession; both empty = blank fork in Cwd).
	SourceTaskID  string
	SourceSession *discover.Session

	// Fallback directory when no source is set.
	Cwd string

	// Target task overrides (empty = inherit from source / defaults).
	Name           string
	Harness        core.Harness
	Model          string
	Effort         string
	PermissionMode core.PermissionMode

	// Fork behavior.
	Worktree          bool // true = isolated git worktree with dirty snapshot; false = shared folder
	CarryContext      bool // true = carry conversation history (native fork or rich handoff)
	IncludeLargeFiles bool // true = include untracked files above DefaultForkMaxUntrackedFileBytes
	AllowRunning      bool // true = allow snapshotting even if source task is currently running
	ReuseIfEmpty      bool // true = if source is an unused 0-turn session switching harness in shared folder, switch in-place

	// Optional initial prompt to dispatch immediately after creation.
	Prompt string

	// LaunchEnv is the environment of the window asking for the fork, which the fork's harness
	// starts from (SetLaunchEnv). The server sets it; it never crosses the wire.
	LaunchEnv []string `json:"-"`
}

// ContinueOnRequest is the phone's "Fork to": a new session on harness in the same folder,
// carrying the source's conversation (/fork <harness> --shared). A session keeps one harness for life, since each harness
// keeps its own history: moving one to another is a new conversation that starts from a summary.
func ContinueOnRequest(sourceTaskID string, harness core.Harness) ForkRequest {
	return ForkRequest{SourceTaskID: sourceTaskID, Harness: harness, CarryContext: true}
}

// ForkResult reports the created task and workspace details.
type ForkResult struct {
	Task             core.Task
	Branch           string
	WorktreePath     string
	UsedSharedFolder bool
	ReusedInPlace    bool // true when an unused 0-turn session switched harness in-place
	NativeFork       bool // true when the fork branches the source's native session directly
	Notes            []string
}

// GCResult summarizes /fork gc worktree cleanup.
type GCResult struct {
	Removed []string
	Skipped []string // worktrees kept because active, dirty, or containing unmerged commits
}

// PreflightFork inspects cwd without mutating git state.
func PreflightFork(ctx context.Context, cwd string) (ForkPreflight, error) {
	var pf ForkPreflight
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return pf, errors.New("empty directory")
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}

	top, err := runGitReadOnly(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		// Only Git's explicit non-repository diagnostic permits a shared fork.
		if strings.HasPrefix(err.Error(), "fatal: not a git repository (or any of the parent directories)") || strings.HasPrefix(err.Error(), "fatal: not a git repository (or any parent up to mount point") {
			return pf, nil
		}
		return pf, err
	}
	pf.IsGitRepo = true
	pf.WorktreeTop = filepath.Clean(top)

	commonDir, _ := resolveGitCommonDir(ctx, pf.WorktreeTop)
	pf.MainRepoRoot = mainRepoRootFromCommonDir(pf.WorktreeTop, commonDir)

	if prefix, err := runGitReadOnly(ctx, cwd, "rev-parse", "--show-prefix"); err == nil {
		pf.RelDir = strings.Trim(strings.TrimSpace(prefix), "/")
	}

	if shallow, err := runGitReadOnly(ctx, pf.WorktreeTop, "rev-parse", "--is-shallow-repository"); err == nil && shallow == "true" {
		pf.IsShallow = true
		pf.Warnings = append(pf.Warnings, "shallow clone detected")
	}

	if head, err := runGitReadOnly(ctx, pf.WorktreeTop, "rev-parse", "--verify", "HEAD^{commit}"); err == nil && head != "" {
		pf.HasCommits = true
		pf.BaseCommit = head
	} else {
		// An unborn HEAD must be symbolic and its target must be absent.
		ref, refErr := runGitReadOnly(ctx, top, "symbolic-ref", "-q", "HEAD")
		if refErr != nil || !strings.HasPrefix(ref, "refs/heads/") {
			return pf, fmt.Errorf("cannot resolve HEAD: %w", err)
		}
		cmd := exec.CommandContext(ctx, "git", "-C", top, "show-ref", "--verify", "--quiet", ref)
		cmd.Env = NoPromptEnv(nil)
		prepareGitCmd(cmd)
		var exit *exec.ExitError
		if check := cmd.Run(); !errors.As(check, &exit) || exit.ExitCode() != 1 {
			if ctx.Err() != nil {
				return pf, ctx.Err()
			}
			return pf, fmt.Errorf("cannot resolve HEAD: %w", err)
		}
	}
	if br, err := runGitReadOnly(ctx, pf.WorktreeTop, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && br != "" && br != "HEAD" {
		pf.Branch = br
	}
	if origin, err := runGitReadOnly(ctx, pf.WorktreeTop, "remote", "get-url", "origin"); err == nil {
		pf.OriginURL = NormalizeOriginURL(origin)
	}
	if pf.HasCommits {
		pf.RootCommit = resolveFirstRootCommit(ctx, pf.WorktreeTop)
	}

	// Check unresolved merge conflicts.
	if unmerged, err := runGitReadOnly(ctx, pf.WorktreeTop, "diff", "--name-only", "--diff-filter=U"); err == nil && strings.TrimSpace(unmerged) != "" {
		pf.HasConflicts = true
		pf.Warnings = append(pf.Warnings, "unresolved merge conflicts present")
	}

	// Check LFS usage in .gitattributes.
	if attrData, err := os.ReadFile(filepath.Join(pf.WorktreeTop, ".gitattributes")); err == nil {
		if strings.Contains(string(attrData), "filter=lfs") {
			pf.UsesLFS = true
			pf.Warnings = append(pf.Warnings, "Git LFS detected (checkout skips LFS smudge)")
		}
	}

	// Check tracked modifications without touching the index.
	if statusOut, err := runGitReadOnly(ctx, pf.WorktreeTop, "status", "--porcelain", "--untracked-files=no"); err != nil {
		return pf, err
	} else if strings.TrimSpace(statusOut) != "" {
		pf.DirtyTracked = true
	}

	// Scan untracked non-ignored files for size & secret warnings.
	if rawUntracked, err := runGitReadOnlyRaw(ctx, pf.WorktreeTop, "ls-files", "--others", "--exclude-standard", "-z"); err != nil {
		return pf, err
	} else if len(rawUntracked) > 0 {
		for _, part := range bytes.Split(rawUntracked, []byte{0}) {
			rel := string(part)
			if rel == "" {
				continue
			}
			full := filepath.Join(pf.WorktreeTop, filepath.FromSlash(rel))
			info, statErr := os.Lstat(full)
			if statErr != nil || info.IsDir() {
				continue
			}
			pf.UntrackedCount++
			pf.UntrackedBytes += info.Size()
			if info.Size() > DefaultForkMaxUntrackedFileBytes {
				pf.LargeFiles = append(pf.LargeFiles, rel)
			}
			if looksLikeSecretFile(rel) {
				pf.SecretFiles = append(pf.SecretFiles, rel)
			}
		}
	}
	if len(pf.LargeFiles) > 0 {
		pf.Warnings = append(pf.Warnings, fmt.Sprintf("%d untracked file(s) >10 MiB will be skipped by default", len(pf.LargeFiles)))
	}
	if len(pf.SecretFiles) > 0 {
		pf.Warnings = append(pf.Warnings, fmt.Sprintf("%d untracked file(s) look like local secrets (%s)", len(pf.SecretFiles), strings.Join(pf.SecretFiles[:min(3, len(pf.SecretFiles))], ", ")))
	}
	return pf, ctx.Err()
}

// SnapshotRepoState captures HEAD plus Git-visible working-tree changes into a synthetic WIP commit
// using a temporary GIT_INDEX_FILE so the source repository's index, working tree, HEAD, and branch
// are never modified.
func SnapshotRepoState(ctx context.Context, cwd string, opts SnapshotOptions) (GitSnapshot, error) {
	var snap GitSnapshot
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
	}

	pf, err := PreflightFork(ctx, cwd)
	if err != nil {
		return snap, err
	}
	if !pf.IsGitRepo {
		return snap, ErrNotGitRepo
	}
	if !pf.HasCommits {
		return snap, ErrUnbornHead
	}
	if pf.HasConflicts {
		return snap, errors.New("repository has unresolved merge conflicts — resolve them before forking")
	}
	if pf.IsShallow {
		return snap, errors.New("shallow clone cannot be safely forked — unshallow first")
	}

	commonDir, err := resolveGitCommonDir(ctx, pf.WorktreeTop)
	if err != nil {
		return snap, fmt.Errorf("resolve git common dir: %w", err)
	}

	snap = GitSnapshot{
		MainRepoRoot: pf.MainRepoRoot,
		WorktreeTop:  pf.WorktreeTop,
		CommonDir:    commonDir,
		RelDir:       pf.RelDir,
		Branch:       pf.Branch,
		OriginURL:    pf.OriginURL,
		RootCommit:   pf.RootCommit,
		BaseCommit:   pf.BaseCommit,
		TipCommit:    pf.BaseCommit,
		RemoteBase:   resolveRemoteBase(ctx, pf.WorktreeTop, pf.Branch),
		UsesLFS:      pf.UsesLFS,
	}

	// Resolve real index path (handles linked worktrees where .git is a file).
	idxPath, err := runGitReadOnly(ctx, pf.WorktreeTop, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil || idxPath == "" {
		idxPath, err = runGitReadOnly(ctx, pf.WorktreeTop, "rev-parse", "--git-path", "index")
		if err != nil {
			return snap, fmt.Errorf("resolve git index path: %w", err)
		}
		if !filepath.IsAbs(idxPath) {
			idxPath = filepath.Join(pf.WorktreeTop, idxPath)
		}
	}

	tmpDir, err := os.MkdirTemp("", "dxh-fork-idx-*")
	if err != nil {
		return snap, fmt.Errorf("create temp index dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	tmpIdx := filepath.Join(tmpDir, "index")
	if err := copyFilePrivate(idxPath, tmpIdx); err != nil && !os.IsNotExist(err) {
		return snap, fmt.Errorf("copy git index: %w", err)
	}

	maxBytes := opts.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = DefaultForkMaxUntrackedFileBytes
	}

	idxEnv := append(os.Environ(),
		"GIT_INDEX_FILE="+tmpIdx,
		"GIT_AUTHOR_NAME=dxh",
		"GIT_AUTHOR_EMAIL=dxh@local",
		"GIT_COMMITTER_NAME=dxh",
		"GIT_COMMITTER_EMAIL=dxh@local",
	)

	// Stage tracked modifications & deletions into the temp index first.
	if _, err := runGitWithEnv(ctx, pf.WorktreeTop, idxEnv, "add", "-u"); err != nil {
		return snap, fmt.Errorf("stage tracked files into temp index: %w", err)
	}

	// Stage untracked non-ignored files, skipping oversized files unless explicitly included.
	if rawUntracked, err := runGitReadOnlyRaw(ctx, pf.WorktreeTop, "ls-files", "--others", "--exclude-standard", "-z"); err != nil {
		return snap, err
	} else if len(rawUntracked) > 0 {
		var toAdd []string
		for _, part := range bytes.Split(rawUntracked, []byte{0}) {
			rel := string(part)
			if rel == "" {
				continue
			}
			full := filepath.Join(pf.WorktreeTop, filepath.FromSlash(rel))
			info, statErr := os.Lstat(full)
			if statErr != nil || info.IsDir() {
				continue
			}
			if !opts.IncludeLargeFiles && info.Size() > maxBytes {
				snap.SkippedFiles = append(snap.SkippedFiles, rel)
				continue
			}
			if opts.ExcludeSecrets && looksLikeSecretFile(rel) {
				snap.SkippedFiles = append(snap.SkippedFiles, rel)
				continue
			}
			toAdd = append(toAdd, rel)
		}
		if len(toAdd) > 0 {
			if err := gitAddPathsFromStdin(ctx, pf.WorktreeTop, idxEnv, toAdd); err != nil {
				return snap, fmt.Errorf("stage untracked files into temp index: %w", err)
			}
		}
	}

	treeSHA, err := runGitWithEnv(ctx, pf.WorktreeTop, idxEnv, "write-tree")
	if err != nil {
		return snap, fmt.Errorf("git write-tree: %w", err)
	}
	snap.TreeSHA = treeSHA
	headTree, err := runGitReadOnly(ctx, pf.WorktreeTop, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return snap, fmt.Errorf("resolve HEAD tree: %w", err)
	}

	if treeSHA != headTree {
		wipSHA, err := runGitWithEnv(ctx, pf.WorktreeTop, idxEnv,
			"commit-tree", treeSHA, "-p", pf.BaseCommit, "--no-gpg-sign", "-m", "dxh: fork WIP snapshot")
		if err != nil {
			return snap, fmt.Errorf("git commit-tree: %w", err)
		}
		snap.WIPCommit = wipSHA
		snap.TipCommit = wipSHA
		snap.HasDirtyWIP = true
		if stat, err := runGitReadOnly(ctx, pf.WorktreeTop, "diff", "--stat", pf.BaseCommit, wipSHA); err == nil {
			snap.DiffStat = strings.TrimSpace(stat)
		}
	}

	return snap, nil
}

// MaterializeLocalWorktree checks out snap into a unique worktree under
// ~/.dxh/worktrees/<repo-slug>-<root8>/<name> on branch dxh/fork-<name>, restoring dirty
// changes cleanly on top of BaseCommit without creating anything inside the project folder.
func MaterializeLocalWorktree(ctx context.Context, snap GitSnapshot, label string) (wtPath, workCwd, branch string, err error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
	}
	if snap.MainRepoRoot == "" || snap.TipCommit == "" {
		return "", "", "", errors.New("incomplete git snapshot")
	}

	wtRootDir, err := DefaultWorktreesDir()
	if err != nil {
		return "", "", "", fmt.Errorf("resolve worktrees dir: %w", err)
	}
	wtBase := WorktreeContainerDir(wtRootDir, filepath.Base(snap.MainRepoRoot), snap.RootCommit)
	baseName := ForkWorktreeName("", label)
	gitRepoDir := snap.WorktreeTop
	if gitRepoDir == "" {
		gitRepoDir = snap.MainRepoRoot
	}

	wtPath, branch, err = AllocateForkWorktree(ctx, gitRepoDir, wtBase, baseName, snap.TipCommit, snap.BaseCommit, snap.HasDirtyWIP, nil)
	if err != nil {
		return "", "", "", err
	}
	WriteWorktreeProjectRoot(wtPath, snap.MainRepoRoot)

	workDir := wtPath
	if snap.RelDir != "" {
		sub := filepath.Join(wtPath, filepath.FromSlash(snap.RelDir))
		if st, statErr := os.Stat(sub); statErr == nil && st.IsDir() {
			workDir = sub
		}
	}
	return wtPath, workDir, branch, nil
}

// ForkTask creates a new independent session forked from an existing managed task or a
// native-only discovered session, optionally snapshotting its git working tree into a new
// isolated worktree and persisting a path-rewritten handoff context.
func (m *Manager) ForkTask(ctx context.Context, req ForkRequest) (ForkResult, error) {
	var res ForkResult
	if ctx == nil {
		ctx = context.Background()
	}

	fp, err := m.resolveFork(ctx, req)
	if err != nil {
		return res, err
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	sourceName, sourceCwd, sourceHarness := fp.sourceName, fp.sourceCwd, fp.sourceHarness
	sourceTimeline, sourceTaskID := fp.sourceTimeline, fp.sourceTaskID
	name, customNamed := fp.name, fp.customNamed
	harness, model, effort, permMode := fp.harness, fp.model, fp.effort, fp.perm

	// If the source session hasn't started any work yet (0 turns, no native thread, no
	// handoff/background work) and the user is switching harnesses in the same folder
	// without naming a separate fork, switch the session in-place instead of leaving an
	// empty orphan session behind.
	if req.ReuseIfEmpty && !req.Worktree && req.SourceTaskID != "" && strings.TrimSpace(req.Name) == "" &&
		req.Harness != "" && fp.sourceEmpty && req.Harness != sourceHarness {
		if switched, ok, err := m.switchEmptyTaskHarness(req.SourceTaskID, harness, model, effort, permMode, req.LaunchEnv); err != nil {
			return res, err
		} else if ok {
			res = ForkResult{
				Task:             switched,
				UsedSharedFolder: true,
				ReusedInPlace:    true,
			}
			if prompt := strings.TrimSpace(req.Prompt); prompt != "" {
				if err := ctx.Err(); err != nil {
					return res, err
				}
				if err := m.SendPrompt(switched.ID, prompt); err != nil {
					return res, fmt.Errorf("switched empty session (%s) but initial prompt failed: %w", switched.ID, err)
				}
			}
			return res, nil
		}
	}

	targetCwd := sourceCwd
	sourceTop := sourceCwd
	targetTop := sourceCwd
	var snap GitSnapshot
	usedWorktree := false

	if req.Worktree {
		m.forkMu.Lock()
		defer m.forkMu.Unlock()
		pf, pfErr := PreflightFork(ctx, sourceCwd)
		if pfErr != nil {
			return res, pfErr
		}
		if !pf.IsGitRepo {
			res.UsedSharedFolder = true
			res.Notes = append(res.Notes, "Not a git repository — forked in shared folder.")
		} else if !pf.HasCommits {
			res.UsedSharedFolder = true
			res.Notes = append(res.Notes, "Repository has no commits yet — forked in shared folder.")
		} else {
			var snapErr error
			snap, snapErr = SnapshotRepoState(ctx, sourceCwd, SnapshotOptions{
				IncludeLargeFiles: req.IncludeLargeFiles,
			})
			if snapErr != nil {
				return res, snapErr
			}
			wtPath, workCwd, branch, matErr := MaterializeLocalWorktree(ctx, snap, name)
			if matErr != nil {
				return res, matErr
			}
			targetCwd = workCwd
			sourceTop = snap.WorktreeTop
			targetTop = wtPath
			res.WorktreePath = wtPath
			res.Branch = branch
			usedWorktree = true
			if len(snap.SkippedFiles) > 0 {
				res.Notes = append(res.Notes, fmt.Sprintf("Skipped %d large untracked file(s) (>10 MiB): %s",
					len(snap.SkippedFiles), strings.Join(snap.SkippedFiles[:min(3, len(snap.SkippedFiles))], ", ")))
			}
			if snap.UsesLFS {
				res.Notes = append(res.Notes, "Git LFS detected — checkout skipped LFS smudge.")
			}
		}
	} else {
		res.UsedSharedFolder = true
		// Only for labels, so a huge repo or a hung git can't hold the fork up.
		gitCtx, cancel := context.WithTimeout(ctx, handoffGitTimeout)
		pf, err := PreflightFork(gitCtx, sourceCwd)
		cancel()
		if err == nil && pf.IsGitRepo {
			snap.MainRepoRoot = pf.MainRepoRoot
			snap.WorktreeTop = pf.WorktreeTop
			snap.RelDir = pf.RelDir
			snap.Branch = pf.Branch
			snap.OriginURL = pf.OriginURL
			snap.BaseCommit = pf.BaseCommit
			sourceTop = pf.WorktreeTop
			targetTop = pf.WorktreeTop
		}
	}

	now := time.Now()
	forkID := newID("fk")
	repoName := filepath.Base(sourceCwd)
	if snap.MainRepoRoot != "" {
		repoName = filepath.Base(snap.MainRepoRoot)
	}
	originPeer := fp.sourcePeer
	if originPeer == "" {
		originPeer = "local"
	}
	origin := &core.ForkedFrom{
		SourcePeer:     originPeer,
		SourcePeerID:   fp.sourcePeerID,
		SourceCwd:      sourceCwd,
		SourceRelDir:   snap.RelDir,
		SourceRepo:     repoName,
		OriginURL:      snap.OriginURL,
		SourceBranch:   snap.Branch,
		BaseCommit:     snap.BaseCommit,
		WIPCommit:      snap.WIPCommit,
		SourceTaskID:   sourceTaskID,
		SourceTaskName: sourceName,
		Isolated:       false,
		ForkID:         forkID,
		ForkedAt:       now,
	}

	var handoff string
	var seedHistory []core.ForkHistoryItem
	canNativeFork := !usedWorktree && req.CarryContext && harness == sourceHarness && fp.sourceNativeID != ""
	if canNativeFork {
		origin.NativeForkFrom = fp.sourceNativeID
		res.NativeFork = true
		seedHistory = ExtractForkHistory(sourceTimeline, sourceTop, targetTop, 30)
	} else if req.CarryContext {
		seedHistory = ExtractForkHistory(sourceTimeline, sourceTop, targetTop, 30)
		handoff = BuildForkHandoff(ForkHandoffInput{
			TaskName:    sourceName,
			From:        sourceHarness,
			Origin:      origin,
			SourceTop:   sourceTop,
			TargetTop:   targetTop,
			TargetCwd:   targetCwd,
			DiffStat:    snap.DiffStat,
			Timeline:    sourceTimeline,
			Steps:       fp.sourceSteps,
			HasWorktree: usedWorktree,
			Transcript:  fp.sourceTranscript,
		})
	} else if usedWorktree {
		// Even in fresh-context mode, inject the workspace boundary so the agent never edits source.
		handoff = forkBoundaryNotice(origin, sourceTop, targetTop, targetCwd)
	}
	handoff = clampStringBytes(handoff, maxPersistedHandoffBytes)

	taskID := newID("t")
	runID := newID("r")
	task := core.Task{
		ID:             taskID,
		ParentTaskID:   "", // Keep independent: lineage lives in ForkedFrom.
		Name:           name,
		CustomName:     customNamed,
		Cwd:            targetCwd,
		ActiveHarness:  harness,
		ActiveRunID:    runID,
		Model:          model,
		Effort:         effort,
		PermissionMode: permMode,
		State:          core.StateIdle,
		ForkedFrom:     origin,
		PendingHandoff: handoff,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	run := core.Run{
		ID:        runID,
		TaskID:    taskID,
		Harness:   harness,
		Cwd:       targetCwd,
		CreatedAt: now,
		UpdatedAt: now,
	}
	err = ctx.Err()
	if err == nil {
		err = m.store.CreateTaskAndRun(task, run)
	}
	if err != nil {
		if usedWorktree && res.WorktreePath != "" {
			RemoveWorktreeAndBranch(snap.MainRepoRoot, res.WorktreePath, res.Branch)
		}
		return res, err
	}

	timeline := m.persistSeededHistory(taskID, harness, seedHistory, now)

	note := formatForkCreatedNote(origin, res.Branch, usedWorktree, req.CarryContext, canNativeFork, res.Notes)
	ev := core.Event{
		TaskID:    taskID,
		RunID:     carriedRunID,
		Harness:   harness,
		Type:      core.EventSystemNote,
		Text:      note,
		Timestamp: now,
	}
	_, _ = m.store.AppendEvent(ev)
	timeline = append(timeline, TimelineItem{
		Kind:      "system",
		Harness:   harness,
		Text:      note,
		Timestamp: now,
		Earlier:   true,
	})

	mt := &managedTask{
		task:           task,
		runs:           []core.Run{run},
		pendingHandoff: handoff,
		lastActivity:   "Fork ready",
		streamTextIdx:  -1,
		streamThinkIdx: -1,
		toolIndex:      make(map[string]int),
		timeline:       timeline,
		launchEnv:      req.LaunchEnv,
	}

	m.mu.Lock()
	m.tasks[task.ID] = mt
	m.linkParent(task.ID, task.ParentTaskID)
	m.writeStatusFileLocked()
	m.mu.Unlock()

	m.notify(task.ID, "tasks")
	res.Task = task

	if prompt := strings.TrimSpace(req.Prompt); prompt != "" {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if err := m.SendPrompt(task.ID, prompt); err != nil {
			return res, fmt.Errorf("fork created (%s) but initial prompt failed: %w", task.ID, err)
		}
	}
	return res, nil
}

// RemoteForkPlan is everything a remote fork sends to a peer, built from the same source
// resolution as a local fork (resolveFork). Bundle is complete except for BundleMode,
// DestMode and DestPath, which depend on what the peer already has.
type RemoteForkPlan struct {
	Bundle   core.ForkBundle
	Snapshot GitSnapshot
	Notes    []string // shown to the user who started the fork
}

// PrepareRemoteFork resolves req like ForkTask and snapshots the source repository for a
// fork onto another machine. It differs from a local fork only where it must:
//   - the source must be a git repository with a commit (there's no shared folder to fall back to);
//   - untracked likely-secret files (.env*, *.pem, ...) are left behind, and reported in Notes;
//   - the target path is unknown here, so source paths in the handoff are rewritten to "."
//     and the receiver adds the workspace boundary naming its real worktree.
func (m *Manager) PrepareRemoteFork(ctx context.Context, req ForkRequest) (RemoteForkPlan, error) {
	var plan RemoteForkPlan
	if ctx == nil {
		ctx = context.Background()
	}
	fp, err := m.resolveFork(ctx, req)
	if err != nil {
		return plan, err
	}
	snap, err := SnapshotRepoState(ctx, fp.sourceCwd, SnapshotOptions{
		ExcludeSecrets:    true,
		IncludeLargeFiles: req.IncludeLargeFiles,
	})
	if errors.Is(err, ErrNotGitRepo) || errors.Is(err, ErrUnbornHead) {
		return plan, fmt.Errorf("remote fork needs a git repository with at least one commit (%s): %w", fp.sourceCwd, err)
	}
	if err != nil {
		return plan, fmt.Errorf("snapshot %s: %w", fp.sourceCwd, err)
	}
	tok, err := core.RandomToken(24)
	if err != nil {
		return plan, err
	}
	forkID := "fk_" + tok
	repoName := filepath.Base(snap.MainRepoRoot)
	origin := core.ForkedFrom{
		SourceCwd:      fp.sourceCwd,
		SourceRelDir:   snap.RelDir,
		SourceRepo:     repoName,
		OriginURL:      snap.OriginURL,
		SourceBranch:   snap.Branch,
		BaseCommit:     snap.BaseCommit,
		WIPCommit:      snap.WIPCommit,
		SourceTaskID:   fp.sourceTaskID,
		SourceTaskName: fp.sourceName,
		ForkID:         forkID,
		ForkedAt:       time.Now(),
	}

	if len(snap.SkippedFiles) > 0 {
		plan.Notes = append(plan.Notes, fmt.Sprintf("Not carried: %d untracked file(s) that look like secrets or exceed 10 MiB (%s)",
			len(snap.SkippedFiles), strings.Join(snap.SkippedFiles[:min(5, len(snap.SkippedFiles))], ", ")))
	}
	if snap.UsesLFS {
		plan.Notes = append(plan.Notes, "Git LFS detected — LFS objects are not transferred.")
	}

	var handoff string
	var history []core.ForkHistoryItem
	if req.CarryContext {
		history = ExtractForkHistory(fp.sourceTimeline, snap.WorktreeTop, ".", 30)
		handoff = BuildForkHandoff(ForkHandoffInput{
			TaskName:  fp.sourceName,
			From:      fp.sourceHarness,
			SourceTop: snap.WorktreeTop,
			TargetTop: ".",
			// No Origin: the receiver writes the one boundary notice with its real path.
			// No TargetCwd: it would `git status` this process's cwd, not the fork.
			DiffStat:     snap.DiffStat,
			Timeline:     fp.sourceTimeline,
			Steps:        fp.sourceSteps,
			SkippedFiles: snap.SkippedFiles,
		})
	} else if len(snap.SkippedFiles) > 0 {
		handoff = strings.TrimSpace(formatSkippedFilesSection(snap.SkippedFiles))
	}

	plan.Snapshot = snap
	plan.Bundle = core.ForkBundle{
		Version:        core.ForkBundleVersion,
		ForkID:         forkID,
		RepoName:       repoName,
		OriginURL:      snap.OriginURL,
		RootCommit:     snap.RootCommit,
		BaseCommit:     snap.BaseCommit,
		WIPCommit:      snap.WIPCommit,
		HasDirtyWIP:    snap.HasDirtyWIP,
		Branch:         snap.Branch,
		RelDir:         snap.RelDir,
		TargetBranch:   "dxh/fork-" + fp.name,
		Title:          fp.name,
		HandoffContext: handoff,
		History:        history,
		Prompt:         req.Prompt,
		Harness:        fp.harness,
		Model:          fp.model,
		Effort:         fp.effort,
		PermissionMode: fp.perm,
		Origin:         origin,
	}
	return plan, nil
}

// forkPlan is a fork's resolved source and target settings. Local (ForkTask) and remote
// (PrepareRemoteFork) forks both build it with resolveFork so the two can't drift.
type forkPlan struct {
	sourceTaskID   string
	sourceName     string
	sourceCwd      string
	sourceHarness  core.Harness
	sourceNativeID string
	sourcePeer     string
	sourcePeerID   string
	sourceTimeline []TimelineItem
	sourceSteps    []core.StepItem
	sourceEmpty    bool
	// sourceTranscript is the source conversation's native transcript ("" if unknown).
	sourceTranscript string

	name        string
	customNamed bool
	harness     core.Harness
	model       string
	effort      string
	perm        core.PermissionMode
}

// isEmptyTaskLocked reports whether mt has not started any conversation or background work yet.
func (m *Manager) isEmptyTaskLocked(mt *managedTask) bool {
	if mt == nil || mt.task.Archived || mt.task.State != core.StateIdle {
		return false
	}
	if mt.nativeID != "" || mt.liveAdapter != nil || mt.launching {
		return false
	}
	if strings.TrimSpace(mt.pendingHandoff) != "" || mt.pendingInput != nil || len(mt.queuedPrompts) > 0 {
		return false
	}
	if mt.task.ForkedFrom != nil && mt.task.ForkedFrom.NativeForkFrom != "" {
		return false
	}
	if hasBackgroundWorkLocked(mt) || len(mt.subagents) > 0 || len(mt.bgTasks) > 0 {
		return false
	}
	for _, other := range m.tasks {
		if !other.task.Archived && other.task.ParentTaskID == mt.task.ID {
			return false
		}
	}
	for _, r := range mt.runs {
		if r.NativeSessionID != "" {
			return false
		}
	}
	return countConversationTurns(mt.timeline) == 0
}

// switchEmptyTaskHarness switches an unused 0-turn session to another harness in-place.
// Returns (task, false, nil) if the task is no longer empty (caller proceeds with normal fork).
func (m *Manager) switchEmptyTaskHarness(taskID string, harness core.Harness, model, effort string, permMode core.PermissionMode, launchEnv []string) (core.Task, bool, error) {
	now := time.Now()
	m.mu.RLock()
	mt, ok := m.tasks[taskID]
	if !ok || !m.isEmptyTaskLocked(mt) {
		m.mu.RUnlock()
		return core.Task{}, false, nil
	}
	tCopy := mt.task
	oldHarness := tCopy.ActiveHarness
	runID := tCopy.ActiveRunID
	m.mu.RUnlock()

	tCopy.ActiveHarness = harness
	tCopy.Model = model
	tCopy.Effort = effort
	tCopy.PermissionMode = permMode
	tCopy.ModelPending = model != ""
	tCopy.UpdatedAt = now
	if !tCopy.CustomName {
		oldAuto := fmt.Sprintf("%s-%s", filepath.Base(tCopy.Cwd), string(oldHarness))
		if tCopy.Name == oldAuto {
			tCopy.Name = fmt.Sprintf("%s-%s", filepath.Base(tCopy.Cwd), string(harness))
		}
	}

	if err := m.store.UpdateEmptyTaskHarness(tCopy, runID); err != nil {
		return core.Task{}, false, err
	}

	m.mu.Lock()
	mt, ok = m.tasks[taskID]
	if !ok || !m.isEmptyTaskLocked(mt) || mt.task.ActiveRunID != runID {
		m.mu.Unlock()
		return core.Task{}, false, nil
	}
	mt.task = tCopy
	for i := range mt.runs {
		if mt.runs[i].ID == runID {
			mt.runs[i].Harness = harness
			mt.runs[i].UpdatedAt = now
		}
	}
	if len(launchEnv) > 0 {
		mt.launchEnv = launchEnv
	}
	mt.lastActivity = "Ready"
	m.writeStatusFileLocked()
	m.mu.Unlock()

	m.notify(taskID, "tasks")
	m.notify(taskID, "state")
	return tCopy, true, nil
}

// forkHydrateBelowTurns: a managed source with fewer user/assistant turns than this in
// memory (adopted native sessions, sessions started outside dxh) is re-read from its native
// transcript; the transcript replaces memory only when it holds more turns.
const forkHydrateBelowTurns = 4

// resolveFork looks up the fork source (managed task, native-only session, or a bare cwd),
// hydrates sparse history, refuses a running source unless allowed, and fills in the target
// name, harness, model, effort and permission mode from the request, the source and the
// provider defaults.
func (m *Manager) resolveFork(ctx context.Context, req ForkRequest) (forkPlan, error) {
	var fp forkPlan
	var (
		sourceName     string
		sourceCwd      string
		sourceHarness  core.Harness
		sourceModel    string
		sourceEffort   string
		sourcePerm     core.PermissionMode
		sourceTimeline []TimelineItem
		sourceSteps    []core.StepItem
		sourceEmpty    bool
		sourceTaskID   string
		sourceNativeID string
		sourcePeer     string
		sourcePeerID   string
		sourceRunning  bool
		transcript     string
	)

	if req.SourceTaskID != "" {
		m.mu.RLock()
		mt, ok := m.tasks[req.SourceTaskID]
		if !ok {
			m.mu.RUnlock()
			return fp, fmt.Errorf("source task %q not found", req.SourceTaskID)
		}
		sourceTaskID = mt.task.ID
		sourceNativeID = mt.nativeID
		transcript = mt.transcriptPath
		sourceName = mt.task.Name
		sourceCwd = mt.task.Cwd
		sourceHarness = mt.task.ActiveHarness
		sourceModel = mt.task.Model
		sourceEffort = mt.task.Effort
		sourcePerm = mt.task.PermissionMode
		sourceEmpty = m.isEmptyTaskLocked(mt)
		if mt.task.ForkedFrom != nil && mt.task.ForkedFrom.SourcePeerID != "" {
			sourcePeer = mt.task.ForkedFrom.SourcePeer
			sourcePeerID = mt.task.ForkedFrom.SourcePeerID
		}
		sourceRunning = mt.task.State == core.StateRunning
		if req.CarryContext && len(mt.timeline) > 0 {
			// Deep-copy TimelineItem (including mutable *ToolEntry) while holding m.mu.RLock
			// so concurrent adapter tool updates cannot race with BuildForkHandoff.
			sourceTimeline = deepCopyTimeline(mt.timeline)
		}
		if req.CarryContext && len(mt.steps) > 0 {
			sourceSteps = append([]core.StepItem(nil), mt.steps...)
		}
		m.mu.RUnlock()
		if transcript == "" && sourceNativeID != "" {
			transcript = discover.LocateTranscript(sourceHarness, sourceNativeID)
		}
		if req.CarryContext {
			sourceTimeline = hydrateSparseTimeline(ctx, sourceHarness, sourceNativeID, sourceCwd, sourceTimeline)
		}
	} else if req.SourceSession != nil {
		s := *req.SourceSession
		sourceName = strings.TrimSpace(s.Title)
		sourceCwd = strings.TrimSpace(s.Cwd)
		if sourceCwd == "" {
			sourceCwd = strings.TrimSpace(req.Cwd) // the folder the user picked, not dxh's own cwd
		}
		sourceHarness = s.Harness
		sourceNativeID = strings.TrimSpace(s.SessionID)
		sourceModel = strings.TrimSpace(s.Model)
		sourceEffort = strings.TrimSpace(s.Effort)
		if req.CarryContext {
			if s.Transcript == "" {
				s.Transcript = discover.LocateTranscript(s.Harness, s.SessionID)
			}
			hist := discover.HydrateHistoryTurns(ctx, s, discover.DefaultHydrateTurns, discover.DefaultHydrateMaxItems).Messages
			sourceTimeline = historyToTimeline(s.Harness, hist)
			transcript = s.Transcript
		}
	} else {
		sourceCwd = strings.TrimSpace(req.Cwd)
	}

	if sourceRunning && !req.AllowRunning {
		return fp, errors.New("source session is currently running — wait for the turn to finish (or cancel it) before forking")
	}

	if sourceCwd == "" {
		if wd, err := os.Getwd(); err == nil {
			sourceCwd = wd
		} else {
			sourceCwd = "."
		}
	}
	if abs, err := filepath.Abs(sourceCwd); err == nil {
		sourceCwd = abs
	}

	harness := req.Harness
	if harness == "" {
		harness = sourceHarness
	}
	if harness == "" {
		harness = core.HarnessAgy
	}
	model := strings.TrimSpace(req.Model)
	effort := strings.TrimSpace(req.Effort)
	if model == "" && harness == sourceHarness {
		model = sourceModel
		if effort == "" {
			effort = sourceEffort
		}
	}
	model, effort = discover.ProfileFor(harness).NormalizeModelEffort(model, effort)

	permMode := req.PermissionMode
	if permMode == "" {
		permMode = sourcePerm
	}
	if permMode == "" {
		permMode = m.ProviderPermissions(harness).DefaultMode
	}
	if permMode == "" {
		permMode = core.PermAuto
	}

	name := strings.TrimSpace(req.Name)
	customNamed := name != ""
	if name == "" {
		name = DefaultForkName(sourceName, sourceCwd, harness)
	}

	fp = forkPlan{
		sourceTaskID:     sourceTaskID,
		sourceName:       sourceName,
		sourceCwd:        sourceCwd,
		sourceHarness:    sourceHarness,
		sourceNativeID:   sourceNativeID,
		sourcePeer:       sourcePeer,
		sourcePeerID:     sourcePeerID,
		sourceTimeline:   sourceTimeline,
		sourceSteps:      sourceSteps,
		sourceEmpty:      sourceEmpty,
		sourceTranscript: transcript,
		name:             name,
		customNamed:      customNamed,
		harness:          harness,
		model:            model,
		effort:           effort,
		perm:             permMode,
	}
	return fp, nil
}

// DefaultForkName is the name a fork gets when none is given: "fork: <source name>"
// (trimmed like any task name), or "<folder>-<harness>" for a source without a name. The
// TUI uses it to preview a remote fork's worktree path before the fork is made.
func DefaultForkName(sourceName, sourceCwd string, harness core.Harness) string {
	if sourceName = strings.TrimSpace(sourceName); sourceName != "" {
		return trimTaskName("fork: " + sourceName)
	}
	return fmt.Sprintf("%s-%s", filepath.Base(sourceCwd), string(harness))
}

// hydrateSparseTimeline swaps a sparse in-memory timeline for the native transcript's
// history when the transcript holds more conversation turns. After a /compact the native
// session only covers the latest thread, so memory wins whenever it has more.
func hydrateSparseTimeline(ctx context.Context, h core.Harness, nativeID, cwd string, mem []TimelineItem) []TimelineItem {
	have := countConversationTurns(mem)
	if nativeID == "" || have >= forkHydrateBelowTurns {
		return mem
	}
	s := discover.Session{
		Harness:    h,
		SessionID:  nativeID,
		Cwd:        cwd,
		Transcript: discover.LocateTranscript(h, nativeID),
	}
	if hydrated := historyToTimeline(h, discover.HydrateHistoryTurns(ctx, s, discover.DefaultHydrateTurns, discover.DefaultHydrateMaxItems).Messages); countConversationTurns(hydrated) > have {
		return hydrated
	}
	return mem
}

// CreateForkedTask registers a pre-materialized forked task (e.g. received from a remote peer)
// into Manager and SQLite atomically, seeding carried conversation history into the visible
// timeline above the fork divider, without dispatching the initial prompt yet.
// When forkReq is non-nil, task + run + fork_requests are committed in one SQLite transaction.
func (m *Manager) CreateForkedTask(task core.Task, history []core.ForkHistoryItem, note string, forkReq *store.ForkRequestRecord) (core.Task, error) {
	now := time.Now()
	if task.ID == "" {
		task.ID = newID("t")
	}
	if task.ActiveRunID == "" {
		task.ActiveRunID = newID("r")
	}
	if task.CreatedAt.IsZero() {
		task.CreatedAt = now
	}
	if task.UpdatedAt.IsZero() {
		task.UpdatedAt = now
	}
	task.ParentTaskID = "" // Always independent; lineage lives in ForkedFrom.
	task.State = core.StateIdle
	task.PendingHandoff = clampStringBytes(task.PendingHandoff, maxPersistedHandoffBytes)

	run := core.Run{
		ID:        task.ActiveRunID,
		TaskID:    task.ID,
		Harness:   task.ActiveHarness,
		Cwd:       task.Cwd,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if forkReq != nil {
		fr := *forkReq
		fr.TaskID = task.ID
		fr.Status = "created"
		if err := m.store.CreateTaskRunAndForkRequest(task, run, fr); err != nil {
			return core.Task{}, err
		}
	} else {
		if err := m.store.CreateTaskAndRun(task, run); err != nil {
			return core.Task{}, err
		}
	}

	timeline := m.persistSeededHistory(task.ID, task.ActiveHarness, history, now)
	if strings.TrimSpace(note) != "" {
		ev := core.Event{
			TaskID:    task.ID,
			RunID:     carriedRunID,
			Harness:   task.ActiveHarness,
			Type:      core.EventSystemNote,
			Text:      note,
			Timestamp: now,
		}
		_, _ = m.store.AppendEvent(ev)
		timeline = append(timeline, TimelineItem{
			Kind:      "system",
			Harness:   task.ActiveHarness,
			Text:      note,
			Timestamp: now,
			Earlier:   true,
		})
	}

	mt := &managedTask{
		task:           task,
		runs:           []core.Run{run},
		pendingHandoff: task.PendingHandoff,
		lastActivity:   "Remote fork ready",
		streamTextIdx:  -1,
		streamThinkIdx: -1,
		toolIndex:      make(map[string]int),
		timeline:       timeline,
	}

	m.mu.Lock()
	m.tasks[task.ID] = mt
	m.linkParent(task.ID, task.ParentTaskID)
	m.writeStatusFileLocked()
	m.mu.Unlock()

	m.notify(task.ID, "tasks")
	return task, nil
}

// TasksForSourcePeer returns snapshots of active tasks whose ForkedFrom.SourcePeerID matches peerID.
func (m *Manager) TasksForSourcePeer(peerID string) []TaskSnapshot {
	if strings.TrimSpace(peerID) == "" {
		return nil
	}
	snaps := m.SortedSnapshots()
	var out []TaskSnapshot
	for _, s := range snaps {
		if s.Task.ForkedFrom != nil && s.Task.ForkedFrom.SourcePeerID == peerID {
			out = append(out, s)
		}
	}
	return out
}

// Store returns the backing SQLite store owned by this Manager.
func (m *Manager) Store() *store.Store {
	return m.store
}

// AllLinkedNativeTasks returns every "<harness>:<native_session_id>" linked to any run
// (current or historical, on any harness, as well as archived peer-owned tasks so killed foreign
// peer sessions remain invisible to other peers) mapped to its task. It decides who may touch a
// thread, so unlike AllLinkedNativeKeys it includes threads a session no longer shows.
func (m *Manager) AllLinkedNativeTasks() map[string]core.Task {
	out := make(map[string]core.Task)
	m.mu.RLock()
	defer m.mu.RUnlock()
	for k, t := range m.archivedPeerNative {
		out[k] = t
	}
	for _, mt := range m.tasks {
		for _, r := range mt.runs {
			if r.NativeSessionID != "" {
				out[string(r.Harness)+":"+r.NativeSessionID] = mt.task
			}
		}
	}
	// A thread's current session wins over one that only used it before.
	for _, mt := range m.tasks {
		if mt.nativeID != "" {
			out[string(mt.task.ActiveHarness)+":"+mt.nativeID] = mt.task
		}
	}
	return out
}

// AllLinkedNativeKeys returns every "<harness>:<native_session_id>" linked to any run of an active task,
// preventing earlier runs from reappearing as stray discovered rows after /compact.
func (m *Manager) AllLinkedNativeKeys() map[string]bool {
	out := make(map[string]bool)
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, mt := range m.tasks {
		if mt.task.Archived {
			continue
		}
		if mt.nativeID != "" {
			out[string(mt.task.ActiveHarness)+":"+mt.nativeID] = true
		}
		for _, r := range mt.ownRunsLocked() {
			if r.NativeSessionID != "" {
				out[string(r.Harness)+":"+r.NativeSessionID] = true
			}
		}
	}
	return out
}

// NormalizeOriginURL normalizes a git remote URL for cross-machine repo matching.

// ForkHandoffInput configures BuildForkHandoff.
type ForkHandoffInput struct {
	TaskName     string
	From         core.Harness
	Origin       *core.ForkedFrom
	SourceTop    string
	TargetTop    string
	TargetCwd    string
	DiffStat     string
	Timeline     []TimelineItem
	Steps        []core.StepItem
	HasWorktree  bool
	SkippedFiles []string
	// Transcript is the source conversation's file on this machine ("" if unknown, or if the
	// fork runs on another one).
	Transcript string
}

func formatSkippedFilesSection(skipped []string) string {
	if len(skipped) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Untracked files not copied to this machine\n")
	for _, f := range skipped[:min(20, len(skipped))] {
		b.WriteString("- " + f + "\n")
	}
	return b.String()
}

// BuildForkHandoff builds a bounded, multi-line, path-rewritten handoff context for a forked session.
func BuildForkHandoff(in ForkHandoffInput) string {
	var b strings.Builder
	if banner := forkBoundaryNotice(in.Origin, in.SourceTop, in.TargetTop, in.TargetCwd); banner != "" {
		b.WriteString(banner)
		b.WriteString("\n\n")
	}

	fromLabel := string(in.From)
	if fromLabel == "" {
		fromLabel = "previous"
	}
	fmt.Fprintf(&b, "Forked conversation context from %s session %q:\n\n", fromLabel, in.TaskName)

	// First, so it survives the 24 KiB handoff clamp: what follows is only an excerpt.
	if in.Transcript != "" {
		fmt.Fprintf(&b, "Below is an excerpt. The full %s transcript is at %s — read or search it when you need more detail; never edit it.\n\n", fromLabel, in.Transcript)
	}

	// Place skipped-files list BEFORE conversation history so it survives the 24 KiB handoff clamp.
	if sec := formatSkippedFilesSection(in.SkippedFiles); sec != "" {
		b.WriteString(sec)
		b.WriteString("\n")
	}

	// Active step checklist (if any), so the receiving harness sees what is done vs pending.
	if len(in.Steps) > 0 {
		b.WriteString("## Current steps\n")
		for _, st := range in.Steps {
			title := rewriteSourcePaths(core.OneLine(st.Title, 140), in.SourceTop, in.TargetTop)
			if title == "" {
				continue
			}
			fmt.Fprintf(&b, "- [%s] %s\n", st.Status, title)
		}
		b.WriteString("\n")
	}

	if len(in.Timeline) > 0 {
		turns := groupHandoffTurns(in.Timeline)
		omittedTurns := 0
		if len(turns) > handoffMaxTurns {
			omittedTurns = len(turns) - handoffMaxTurns
			if firstGoal := strings.TrimSpace(turns[0].user); firstGoal != "" {
				b.WriteString("## Initial goal\n")
				b.WriteString(rewriteSourcePaths(truncateHandoffText(firstGoal, handoffInitialGoalChars), in.SourceTop, in.TargetTop))
				b.WriteString("\n\n")
			}
			turns = turns[omittedTurns:]
		}
		if len(turns) > 0 {
			if omittedTurns > 0 {
				fmt.Fprintf(&b, "## Recent conversation (%d earlier turns omitted)\n", omittedTurns)
			} else {
				b.WriteString("## Recent conversation\n")
			}
			rendered := make([]string, len(turns))
			for i, tr := range turns {
				hot := i >= len(turns)-handoffHotTurns
				userCap, asstCap := handoffWarmUserChars, handoffWarmAssistantChars
				if hot {
					userCap, asstCap = handoffHotUserChars, handoffHotAssistantChars
				}
				chunk, _ := renderHandoffTurn(tr, in.From, in.SourceTop, userCap, asstCap)
				rendered[i] = rewriteSourcePaths(chunk, in.SourceTop, in.TargetTop)
			}

			// Reserve room for diffstat/status tail while keeping as many recent turns as fit.
			budget := handoffTotalMaxChars - b.Len()
			if budget < 2000 {
				budget = 2000
			}
			keepFrom := len(rendered) - 1
			used := len(rendered[keepFrom])
			for i := len(rendered) - 2; i >= 0; i-- {
				if used+len(rendered[i]) > budget {
					break
				}
				used += len(rendered[i])
				keepFrom = i
			}
			if keepFrom > 0 {
				fmt.Fprintf(&b, "(... %d additional turns trimmed to stay concise ...)\n\n", keepFrom)
			}
			for i := keepFrom; i < len(rendered); i++ {
				b.WriteString(rendered[i])
			}
		}
	}

	if in.DiffStat != "" {
		b.WriteString("\n## Uncommitted changes carried into this fork\n")
		ds := in.DiffStat
		if len(ds) > 1000 {
			ds = clampStringBytes(ds, 1000) + "\n..."
		}
		b.WriteString(ds + "\n")
	} else if in.TargetCwd != "" {
		gitCtx, cancel := context.WithTimeout(context.Background(), handoffGitTimeout)
		defer cancel()
		if out, err := runGitReadOnly(gitCtx, in.TargetCwd, "status", "--short"); err == nil && out != "" {
			b.WriteString("\n## Working tree (git status --short)\n")
			if len(out) > 800 {
				out = clampStringBytes(out, 800) + "\n..."
			}
			b.WriteString(out + "\n")
		}
	}

	return strings.TrimSpace(b.String())
}

func forkBoundaryNotice(origin *core.ForkedFrom, sourceTop, targetTop, targetCwd string) string {
	if origin == nil {
		return ""
	}
	srcDesc := origin.SourceCwd
	if origin.SourcePeer != "" && origin.SourcePeer != "local" {
		srcDesc = origin.SourcePeer + ":" + origin.SourceCwd
	}
	branchPart := ""
	if origin.SourceBranch != "" {
		branchPart = fmt.Sprintf(" (branch %s)", origin.SourceBranch)
	}
	if sourceTop != "" && targetTop != "" && filepath.Clean(sourceTop) != filepath.Clean(targetTop) {
		return fmt.Sprintf("WORKSPACE BOUNDARY: This session is a fork of %s%s. Your working directory is %s. %s is the original checkout — do not read or modify files there.",
			srcDesc, branchPart, targetCwd, sourceTop)
	}
	return fmt.Sprintf("Forked from %s%s.", srcDesc, branchPart)
}

func forkSystemPromptBanner(origin *core.ForkedFrom, cwd string) string {
	if origin == nil || origin.SourceCwd == "" || cwd == "" {
		return ""
	}
	// Only inject the strict "never edit original" rule when the fork is in a distinct worktree.
	if filepath.Clean(origin.SourceCwd) == filepath.Clean(cwd) {
		return ""
	}
	src := origin.SourceCwd
	if origin.SourcePeer != "" && origin.SourcePeer != "local" {
		src = origin.SourcePeer + ":" + origin.SourceCwd
	}
	return fmt.Sprintf("You are working in a forked worktree at %s. The original checkout (%s) is separate — keep all file reads and edits strictly inside %s.", cwd, src, cwd)
}

// rewriteSourcePaths replaces occurrences of the source worktree top-level path (both absolute
// and ~-shortened) with targetTop so carried context doesn't point agents back at the source repo.
func rewriteSourcePaths(text, sourceTop, targetTop string) string {
	if text == "" || sourceTop == "" || targetTop == "" {
		return text
	}
	src := filepath.Clean(sourceTop)
	dst := filepath.Clean(targetTop)
	if src == dst {
		return text
	}
	out := strings.ReplaceAll(text, src, dst)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		homeClean := filepath.Clean(home)
		if strings.HasPrefix(src, homeClean+string(filepath.Separator)) {
			shortSrc := "~" + strings.TrimPrefix(src, homeClean)
			shortDst := dst
			if strings.HasPrefix(dst, homeClean+string(filepath.Separator)) {
				shortDst = "~" + strings.TrimPrefix(dst, homeClean)
			}
			out = strings.ReplaceAll(out, shortSrc, shortDst)
		}
	}
	return out
}

func formatForkCreatedNote(origin *core.ForkedFrom, branch string, usedWorktree, carriedContext, nativeFork bool, notes []string) string {
	var parts []string
	src := origin.SourceCwd
	if origin.SourcePeer != "" && origin.SourcePeer != "local" {
		src = origin.SourcePeer + ":" + origin.SourceCwd
	}
	if origin.SourceBranch != "" {
		src += " (" + origin.SourceBranch + ")"
	}
	head := fmt.Sprintf("⑂ Forked from %s", src)
	if usedWorktree && branch != "" {
		head += fmt.Sprintf(" → branch %s", branch)
	}
	if nativeFork {
		head += " · native full history"
	} else if carriedContext {
		head += " · context ready for next prompt"
	}
	parts = append(parts, head)
	parts = append(parts, notes...)
	return strings.Join(parts, "\n")
}

// TrackPendingForkWorktree marks wtPath as actively being created (e.g. by the peer
// server) so a concurrent /fork gc skips it until the returned release func is called.
func (m *Manager) TrackPendingForkWorktree(wtPath string) func() {
	clean := filepath.Clean(strings.TrimSpace(wtPath))
	if clean == "" || clean == "." {
		return func() {}
	}
	m.mu.Lock()
	if m.pendingForkPaths == nil {
		m.pendingForkPaths = make(map[string]int)
	}
	m.pendingForkPaths[clean]++
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		if n := m.pendingForkPaths[clean]; n <= 1 {
			delete(m.pendingForkPaths, clean)
		} else {
			m.pendingForkPaths[clean] = n - 1
		}
		m.mu.Unlock()
	}
}

// GCWorktrees removes orphaned worktrees under ~/.dxh/worktrees/, legacy
// <repo>/.dxh/worktrees/, and legacy ~/.dxh/repos/*/worktrees/. A worktree is only
// considered orphaned when no active (unarchived) task or in-flight remote fork references
// it and — unless force is true — it has no uncommitted changes and no commits unique to
// its branch (or detached HEAD). Removed worktrees delete their dxh/fork-* branch only
// when it has no unmerged unique commits, so --force never destroys committed fork work.
func (m *Manager) GCWorktrees(ctx context.Context, repoDir string, force bool) (GCResult, error) {
	var res GCResult
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
	}

	m.forkMu.Lock()
	defer m.forkMu.Unlock()

	activeCwds := make(map[string]bool)
	m.mu.RLock()
	for _, mt := range m.tasks {
		if mt.task.Archived {
			continue
		}
		if mt.task.Cwd != "" {
			activeCwds[filepath.Clean(mt.task.Cwd)] = true
		}
	}
	for p := range m.pendingForkPaths {
		activeCwds[p] = true
	}
	m.mu.RUnlock()
	// Also consult SQLite directly so worktrees owned by another process, recently committed,
	// or currently in-flight in fork_requests are never removed.
	if dbTasks, err := m.store.ListTasks(false); err == nil {
		for _, t := range dbTasks {
			if t.Cwd != "" {
				activeCwds[filepath.Clean(t.Cwd)] = true
			}
		}
	}
	if pendingPaths, err := m.store.ListActiveForkWorktreePaths(); err == nil {
		for _, p := range pendingPaths {
			activeCwds[filepath.Clean(p)] = true
		}
	}

	isActive := func(wtPath string) bool {
		cleanWT := filepath.Clean(wtPath)
		prefix := cleanWT + string(filepath.Separator)
		for cwd := range activeCwds {
			if cwd == cleanWT || strings.HasPrefix(cwd, prefix) {
				return true
			}
		}
		return false
	}

	worktreeBranch := func(wtPath string) string {
		if br, err := runGitReadOnly(ctx, wtPath, "rev-parse", "--abbrev-ref", "HEAD"); err == nil && br != "" && br != "HEAD" {
			return br
		}
		if gitDir := ReadWorktreeGitDir(wtPath); gitDir != "" {
			if raw, err := os.ReadFile(filepath.Join(gitDir, "HEAD")); err == nil {
				line := strings.TrimSpace(string(raw))
				if ref, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok {
					return strings.TrimSpace(ref)
				}
			}
		}
		return ""
	}

	prunedRepos := make(map[string]bool)
	pruneRepo := func(parentRepo string) {
		if parentRepo == "" || prunedRepos[parentRepo] {
			return
		}
		prunedRepos[parentRepo] = true
		_, _ = runGitWithEnv(ctx, parentRepo, os.Environ(), "worktree", "prune")
	}

	cleanOne := func(parentRepo, wtPath string) {
		if isActive(wtPath) {
			res.Skipped = append(res.Skipped, wtPath+" (active session)")
			return
		}
		branch := worktreeBranch(wtPath)
		hasUnmergedBranch := branch != "" && parentRepo != "" && hasUniqueCommits(ctx, parentRepo, branch)
		if !force {
			if dirty, err := runGitReadOnly(ctx, wtPath, "status", "--porcelain"); err == nil && dirty != "" {
				res.Skipped = append(res.Skipped, wtPath+" (uncommitted changes)")
				return
			}
			if hasUnmergedBranch {
				res.Skipped = append(res.Skipped, wtPath+" (unmerged commits on "+branch+")")
				return
			}
			if branch == "" && parentRepo != "" {
				if headSHA, err := runGitReadOnly(ctx, wtPath, "rev-parse", "--verify", "HEAD^{commit}"); err == nil && headSHA != "" {
					if hasUniqueDetachedCommit(ctx, parentRepo, headSHA) {
						res.Skipped = append(res.Skipped, wtPath+" (unmerged detached commits)")
						return
					}
				}
			}
		}
		if parentRepo == "" {
			if !force {
				res.Skipped = append(res.Skipped, wtPath+" (unknown parent repository)")
				return
			}
			if err := os.RemoveAll(wtPath); err != nil {
				res.Skipped = append(res.Skipped, wtPath+" ("+err.Error()+")")
				return
			}
			res.Removed = append(res.Removed, wtPath)
			return
		}
		args := []string{"worktree", "remove"}
		if force {
			// Double --force removes locked worktrees too.
			args = append(args, "--force", "--force")
		}
		args = append(args, wtPath)
		if _, err := runGitWithEnv(ctx, parentRepo, os.Environ(), args...); err != nil {
			res.Skipped = append(res.Skipped, wtPath+" ("+err.Error()+")")
			return
		}
		// Only delete the branch when it has no unmerged commits unique to it, so --force
		// cleans up dirty/locked worktrees without silently stranding committed fork work.
		if strings.HasPrefix(branch, "dxh/fork-") && !hasUnmergedBranch {
			_, _ = runGitWithEnv(ctx, parentRepo, os.Environ(), "branch", "-D", branch)
		}
		res.Removed = append(res.Removed, wtPath)
	}

	cleanDirGroup := func(parentRepo, wtBase string) {
		entries, err := os.ReadDir(wtBase)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			cleanOne(parentRepo, filepath.Join(wtBase, e.Name()))
		}
		pruneRepo(parentRepo)
	}

	if strings.TrimSpace(repoDir) != "" {
		if top, err := runGitReadOnly(ctx, repoDir, "rev-parse", "--show-toplevel"); err == nil {
			commonDir, _ := resolveGitCommonDir(ctx, top)
			mainRoot := mainRepoRootFromCommonDir(top, commonDir)
			cleanDirGroup(mainRoot, filepath.Join(mainRoot, ".dxh", "worktrees"))
		}
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		// New outside worktrees: ~/.dxh/worktrees/<repo>-<root8>/<name>
		worktreesDir := filepath.Join(home, ".dxh", "worktrees")
		if containers, err := os.ReadDir(worktreesDir); err == nil {
			for _, ce := range containers {
				if !ce.IsDir() {
					continue
				}
				containerDir := filepath.Join(worktreesDir, ce.Name())
				entries, err := os.ReadDir(containerDir)
				if err != nil {
					continue
				}
				var touchedParents []string
				for _, e := range entries {
					if !e.IsDir() {
						continue
					}
					wtPath := filepath.Join(containerDir, e.Name())
					parentRepo := ReadWorktreeCommonDir(wtPath)
					if parentRepo == "" {
						if cd, cdErr := runGitReadOnly(ctx, wtPath, "rev-parse", "--path-format=absolute", "--git-common-dir"); cdErr == nil && cd != "" {
							parentRepo = cd
						}
					}
					cleanOne(parentRepo, wtPath)
					if parentRepo != "" {
						touchedParents = append(touchedParents, parentRepo)
					}
				}
				for _, pr := range touchedParents {
					pruneRepo(pr)
				}
				_ = os.Remove(containerDir) // best-effort remove empty container dir
			}
		}

		// Legacy isolated mirrors: ~/.dxh/repos/<repo>-<root8>/worktrees/<slug>
		reposDir := filepath.Join(home, ".dxh", "repos")
		if repoEntries, err := os.ReadDir(reposDir); err == nil {
			for _, re := range repoEntries {
				if !re.IsDir() {
					continue
				}
				bare := filepath.Join(reposDir, re.Name(), "bare.git")
				wtBase := filepath.Join(reposDir, re.Name(), "worktrees")
				if _, statErr := os.Stat(bare); statErr == nil {
					cleanDirGroup(bare, wtBase)
				}
			}
		}
	}

	return res, nil
}

func hasUniqueDetachedCommit(ctx context.Context, repoDir, headSHA string) bool {
	out, err := runGitReadOnly(ctx, repoDir, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes")
	if err != nil {
		return true // fail safe
	}
	var refs []string
	for _, ref := range strings.Split(out, "\n") {
		if ref = strings.TrimSpace(ref); ref != "" {
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		return true
	}
	args := append([]string{"rev-list", "--count", headSHA, "--not"}, refs...)
	cnt, err := runGitReadOnly(ctx, repoDir, args...)
	if err != nil {
		return true
	}
	return strings.TrimSpace(cnt) != "0"
}

func hasUniqueCommits(ctx context.Context, repoDir, branch string) bool {
	// List all local & remote branches except `branch`; check whether `branch` has commits not reachable from them.
	out, err := runGitReadOnly(ctx, repoDir, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes")
	if err != nil {
		return true // fail safe
	}
	selfRef := "refs/heads/" + branch
	var others []string
	for _, ref := range strings.Split(out, "\n") {
		ref = strings.TrimSpace(ref)
		if ref == "" || ref == selfRef {
			continue
		}
		others = append(others, ref)
	}
	if len(others) == 0 {
		return true
	}
	args := []string{"rev-list", "--count", selfRef, "--not"}
	args = append(args, others...)
	cnt, err := runGitReadOnly(ctx, repoDir, args...)
	if err != nil {
		return true
	}
	return strings.TrimSpace(cnt) != "0"
}

func historyToTimeline(h core.Harness, hist []discover.HistoryMessage) []TimelineItem {
	out := make([]TimelineItem, 0, len(hist))
	for _, e := range hist {
		switch e.Role {
		case "user":
			out = append(out, TimelineItem{
				Kind:      "user",
				Harness:   h,
				Text:      e.Text,
				Timestamp: e.Timestamp,
			})
		case "assistant":
			out = append(out, TimelineItem{
				Kind:      "assistant",
				Harness:   h,
				Text:      e.Text,
				Timestamp: e.Timestamp,
			})
		case "tool":
			out = append(out, TimelineItem{
				Kind:    "tool",
				Harness: h,
				Tool: &ToolEntry{
					Name:   e.ToolName,
					Info:   e.ToolInfo,
					Status: e.ToolState,
				},
				Timestamp: e.Timestamp,
			})
		}
	}
	return out
}

// resolveRemoteBase returns the merge-base of HEAD with the current branch's upstream when
// that upstream lives on origin, else with origin's default branch (refs/remotes/origin/HEAD,
// falling back to origin/main, origin/master, or a remote-tracking ref on origin that
// contains HEAD or shares the closest merge-base), else "". Read-only: it only consults
// refs the last fetch left behind.
func resolveRemoteBase(ctx context.Context, top, branch string) string {
	var tracking string
	if branch != "" {
		if remote, err := runGitReadOnly(ctx, top, "config", "--get", "branch."+branch+".remote"); err == nil && remote == "origin" {
			if ref, err := runGitReadOnly(ctx, top, "rev-parse", "--symbolic-full-name", "@{upstream}"); err == nil && strings.HasPrefix(ref, "refs/remotes/origin/") {
				tracking = ref
			}
		}
	}
	if tracking == "" {
		for _, cand := range []string{"refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master"} {
			if _, err := runGitReadOnly(ctx, top, "rev-parse", "--verify", "--quiet", cand+"^{commit}"); err == nil {
				tracking = cand
				break
			}
		}
	}
	if tracking != "" {
		if mb, err := runGitReadOnly(ctx, top, "merge-base", "HEAD", tracking); err == nil && mb != "" {
			return mb
		}
	}
	// Fallback: any origin remote-tracking ref that already contains HEAD (HEAD itself is pushed),
	// or otherwise the closest merge-base across origin's remote-tracking refs.
	if out, err := runGitReadOnly(ctx, top, "for-each-ref", "--contains", "HEAD", "--count=1", "--format=%(refname)", "refs/remotes/origin/"); err == nil && strings.TrimSpace(out) != "" {
		if mb, err := runGitReadOnly(ctx, top, "merge-base", "HEAD", strings.TrimSpace(out)); err == nil && mb != "" {
			return mb
		}
	}
	out, err := runGitReadOnly(ctx, top, "for-each-ref", "--sort=-committerdate", "--count=20", "--format=%(refname)", "refs/remotes/origin/")
	if err != nil || strings.TrimSpace(out) == "" {
		return ""
	}
	bestMB := ""
	bestDist := -1
	for _, ref := range strings.Fields(out) {
		mb, err := runGitReadOnly(ctx, top, "merge-base", "HEAD", ref)
		if err != nil || mb == "" {
			continue
		}
		cntStr, err := runGitReadOnly(ctx, top, "rev-list", "--count", mb+"..HEAD")
		if err != nil {
			if bestMB == "" {
				bestMB = mb
			}
			continue
		}
		dist, convErr := strconv.Atoi(strings.TrimSpace(cntStr))
		if convErr != nil {
			continue
		}
		if bestDist < 0 || dist < bestDist {
			bestDist = dist
			bestMB = mb
			if dist == 0 {
				break
			}
		}
	}
	return bestMB
}

func resolveGitCommonDir(ctx context.Context, dir string) (string, error) {
	out, err := runGitReadOnly(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err == nil && out != "" {
		return filepath.Clean(out), nil
	}
	out, err = runGitReadOnly(ctx, dir, "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(out) {
		out = filepath.Join(dir, out)
	}
	return filepath.Clean(out), nil
}

func mainRepoRootFromCommonDir(top, commonDir string) string {
	if commonDir != "" && filepath.Base(commonDir) == ".git" {
		return filepath.Dir(commonDir)
	}
	if projRoot, _ := ReadWorktreeProjectRoot(top); projRoot != "" {
		if st, err := os.Stat(projRoot); err == nil && st.IsDir() {
			return projRoot
		}
	}
	return filepath.Clean(top)
}

func resolveFirstRootCommit(ctx context.Context, dir string) string {
	out, err := runGitReadOnly(ctx, dir, "rev-list", "--max-parents=0", "HEAD")
	if err != nil || out == "" {
		return ""
	}
	lines := strings.Fields(out)
	if len(lines) == 0 {
		return ""
	}
	sort.Strings(lines)
	return lines[0]
}

type sshResolvedHost struct {
	host string
	port string
}

var (
	sshAliasCacheMu sync.RWMutex
	sshAliasCache   = make(map[string]sshResolvedHost)
)

// resolveSSHHostAlias resolves an SSH host alias via `ssh -G -F ~/.ssh/config -- <alias>`
// on a best-effort basis (500ms timeout, no network access), returning both HostName and
// Port so aliases on different ports never collapse. Returns (host, explicitPort) unchanged
// when no ~/.ssh/config exists or ssh fails.
func resolveSSHHostAlias(host, explicitPort string) (string, string) {
	host = strings.TrimSpace(host)
	if host == "" || strings.HasPrefix(host, "-") {
		return host, explicitPort
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return host, explicitPort
	}
	cfgPath := filepath.Join(home, ".ssh", "config")
	st, err := os.Stat(cfgPath)
	if err != nil || st.IsDir() {
		return host, explicitPort
	}
	cacheKey := fmt.Sprintf("%s\x00%d\x00%s", cfgPath, st.ModTime().UnixNano(), strings.ToLower(host))
	sshAliasCacheMu.RLock()
	if cached, ok := sshAliasCache[cacheKey]; ok {
		sshAliasCacheMu.RUnlock()
		p := explicitPort
		if p == "" {
			p = cached.port
		}
		return cached.host, p
	}
	sshAliasCacheMu.RUnlock()

	resolved := sshResolvedHost{host: host}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-G", "-F", cfgPath, "--", host)
	cmd.Env = NoPromptEnv(nil)
	prepareGitCmd(cmd)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if cmd.Run() == nil {
		for _, ln := range strings.Split(stdout.String(), "\n") {
			trimmed := strings.TrimSpace(ln)
			if after, ok := strings.CutPrefix(trimmed, "hostname "); ok {
				if h := strings.TrimSpace(after); h != "" {
					resolved.host = h
				}
			} else if after, ok := strings.CutPrefix(trimmed, "port "); ok {
				if p := strings.TrimSpace(after); p != "" && p != "22" {
					resolved.port = p
				}
			}
		}
	}

	sshAliasCacheMu.Lock()
	if len(sshAliasCache) >= 128 {
		clear(sshAliasCache)
	}
	sshAliasCache[cacheKey] = resolved
	sshAliasCacheMu.Unlock()
	p := explicitPort
	if p == "" {
		p = resolved.port
	}
	return resolved.host, p
}

// normalizeOriginVariant normalizes a git remote URL with optional SSH alias resolution.
// Credentials and default ports are stripped; hostnames are lowercased, and paths on
// well-known case-insensitive hosts (github.com, gitlab.com, bitbucket.org) are lowercased
// while preserving path case on self-hosted servers.
func normalizeOriginVariant(raw string, resolveAlias bool) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.TrimSuffix(s, "/")
	s = strings.TrimSuffix(s, ".git")
	s = strings.TrimSuffix(s, "/")

	formatCanonical := func(host, port, pathPart string) string {
		host = strings.ToLower(strings.TrimSpace(host))
		pathPart = strings.TrimLeft(pathPart, "/")
		switch host {
		case "github.com", "gitlab.com", "bitbucket.org":
			pathPart = strings.ToLower(pathPart)
		}
		if port != "" {
			return "https://" + host + ":" + port + "/" + pathPart
		}
		return "https://" + host + "/" + pathPart
	}

	// Handle SCP-style SSH URLs: [user@]host:owner/repo (e.g. git@github.com:o/r or github-work:o/r).
	// Exclude URLs with "://", absolute paths ("/..."), relative paths ("./..."), and Windows drive letters ("C:\...").
	if !strings.Contains(s, "://") && !strings.HasPrefix(s, "/") && !strings.HasPrefix(s, ".") {
		if colon := strings.IndexByte(s, ':'); colon > 1 {
			hostPart := s[:colon]
			pathPart := s[colon+1:]
			if !strings.ContainsAny(hostPart, "/\\") && pathPart != "" && !strings.HasPrefix(pathPart, "\\") {
				if at := strings.LastIndexByte(hostPart, '@'); at >= 0 {
					hostPart = hostPart[at+1:]
				}
				port := ""
				if resolveAlias {
					hostPart, port = resolveSSHHostAlias(hostPart, "")
				}
				return formatCanonical(hostPart, port, pathPart)
			}
		}
	}

	if u, err := url.Parse(s); err == nil && u.Scheme != "" && u.Host != "" {
		scheme := strings.ToLower(u.Scheme)
		u.User = nil
		switch scheme {
		case "ssh", "https", "http", "git":
			host := u.Hostname()
			port := u.Port()
			if scheme == "ssh" {
				if port == "22" {
					port = ""
				}
				if resolveAlias {
					host, port = resolveSSHHostAlias(host, port)
				}
			} else if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
				port = ""
			}
			return formatCanonical(host, port, u.Path)
		default:
			return strings.ToLower(u.String())
		}
	}
	return strings.ToLower(s)
}

// NormalizeOriginURL normalizes equivalent git remote URLs (`git@host:o/r`,
// `ssh://git@host/o/r`, `https://host/o/r`) to a canonical form without credentials.
// It preserves the raw host (so e.g. GitHub's `Host github.com / HostName ssh.github.com`
// config does not rewrite github.com into ssh.github.com); use OriginURLsMatch when
// comparing two URLs so SSH host aliases (e.g. `Host github-work / HostName github.com`)
// still match cleanly.
func NormalizeOriginURL(raw string) string {
	return normalizeOriginVariant(raw, false)
}

// OriginURLsMatch reports whether rawA and rawB refer to the same remote repository,
// matching either directly after normalization OR after best-effort ~/.ssh/config alias
// resolution (so both `Host github.com -> ssh.github.com:443` and `Host github-work ->
// github.com` match `https://github.com/org/repo`).
func OriginURLsMatch(rawA, rawB string) bool {
	aRaw := normalizeOriginVariant(rawA, false)
	bRaw := normalizeOriginVariant(rawB, false)
	if aRaw == "" || bRaw == "" {
		return false
	}
	if aRaw == bRaw {
		return true
	}
	aRes := normalizeOriginVariant(rawA, true)
	bRes := normalizeOriginVariant(rawB, true)
	return aRes == bRaw || aRaw == bRes || aRes == bRes
}

func deepCopyTimeline(src []TimelineItem) []TimelineItem {
	out := make([]TimelineItem, len(src))
	for i, item := range src {
		if item.Tool != nil {
			cp := *item.Tool
			item.Tool = &cp
		}
		if item.Side != nil {
			cp := *item.Side
			item.Side = &cp
		}
		if len(item.Attachments) > 0 {
			item.Attachments = append([]core.Attachment(nil), item.Attachments...)
		}
		out[i] = item
	}
	return out
}

func looksLikeSecretFile(rel string) bool {
	base := strings.ToLower(filepath.Base(rel))
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return true
	}
	for _, ext := range []string{".pem", ".key", ".p12", ".pfx", ".jks"} {
		if strings.HasSuffix(base, ext) {
			return true
		}
	}
	return base == "id_rsa" || base == "id_ed25519" || base == "credentials.json" || base == "secrets.json"
}

func copyFilePrivate(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func runGitReadOnly(ctx context.Context, dir string, args ...string) (string, error) {
	b, err := runGitReadOnlyRaw(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	return trimOutput(b), nil
}

func trimOutput(b []byte) string {
	return strings.TrimSpace(string(b))
}

func runGitReadOnlyRaw(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return runGitReadOnlyRawEnv(ctx, dir, nil, args...)
}

func runGitReadOnlyRawEnv(ctx context.Context, dir string, extraEnv []string, args ...string) ([]byte, error) {
	full := append([]string{"--no-optional-locks", "-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Env = append(append(NoPromptEnv(nil), extraEnv...), "LC_ALL=C")
	prepareGitCmd(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, gitError(&stderr, err)
	}
	return stdout.Bytes(), nil
}

func runGitWithEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	full := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Env = NoPromptEnv(env)
	prepareGitCmd(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", gitError(&stderr, err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func gitError(stderr *bytes.Buffer, err error) error {
	msg := strings.TrimSpace(stderr.String())
	if msg == "" {
		msg = err.Error()
	}
	return errors.New(msg)
}

func gitAddPathsFromStdin(ctx context.Context, dir string, env []string, paths []string) error {
	var in bytes.Buffer
	for _, p := range paths {
		in.WriteString(p)
		in.WriteByte(0)
	}
	cmd := exec.CommandContext(ctx, "git", "--literal-pathspecs", "-C", dir, "add", "--pathspec-from-file=-", "--pathspec-file-nul")
	cmd.Env = NoPromptEnv(env)
	prepareGitCmd(cmd)
	cmd.Stdin = &in
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return gitError(&stderr, err)
	}
	return nil
}

// ExtractForkHistory extracts up to maxMsgs user/assistant messages from timeline for seeding
// into a forked session's visible chat history, rewriting source paths to targetTop.
func ExtractForkHistory(timeline []TimelineItem, sourceTop, targetTop string, maxMsgs int) []core.ForkHistoryItem {
	if maxMsgs <= 0 {
		maxMsgs = 30
	}
	var all []core.ForkHistoryItem
	for _, item := range timeline {
		if item.Kind != "user" && item.Kind != "assistant" {
			continue
		}
		txt := strings.TrimSpace(item.Text)
		if txt == "" {
			continue
		}
		txt = rewriteSourcePaths(txt, sourceTop, targetTop)
		const maxPerMsg = 8000
		if len(txt) > maxPerMsg {
			txt = clampStringBytes(txt, maxPerMsg) + "\n…"
		}
		all = append(all, core.ForkHistoryItem{
			Kind:      item.Kind,
			Harness:   item.Harness,
			Text:      txt,
			Timestamp: item.Timestamp,
		})
	}
	if len(all) > maxMsgs {
		all = all[len(all)-maxMsgs:]
	}
	return all
}

func countConversationTurns(timeline []TimelineItem) int {
	n := 0
	for _, item := range timeline {
		if (item.Kind == "user" || item.Kind == "assistant") && strings.TrimSpace(item.Text) != "" {
			n++
		}
	}
	return n
}

func (m *Manager) persistSeededHistory(taskID string, fallbackHarness core.Harness, history []core.ForkHistoryItem, fallbackTime time.Time) []TimelineItem {
	if len(history) == 0 {
		return nil
	}
	timeline := make([]TimelineItem, 0, len(history)+1)
	for _, item := range history {
		txt := strings.TrimSpace(item.Text)
		if txt == "" {
			continue
		}
		h := item.Harness
		if h == "" {
			h = fallbackHarness
		}
		ts := item.Timestamp
		if ts.IsZero() {
			ts = fallbackTime
		}
		evType := core.EventTextDelta
		kind := "assistant"
		if item.Kind == "user" {
			evType = core.EventUserMessage
			kind = "user"
		}
		_, _ = m.store.AppendEvent(core.Event{
			TaskID:    taskID,
			RunID:     carriedRunID,
			Harness:   h,
			Type:      evType,
			Text:      txt,
			Timestamp: ts,
		})
		if kind == "assistant" {
			_, _ = m.store.AppendEvent(core.Event{
				TaskID:    taskID,
				RunID:     carriedRunID,
				Harness:   h,
				Type:      core.EventTurnDone,
				Timestamp: ts,
			})
		}
		timeline = append(timeline, TimelineItem{
			Kind:      kind,
			Harness:   h,
			Text:      txt,
			Timestamp: ts,
			Earlier:   true,
		})
	}
	return timeline
}

func clampStringBytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
