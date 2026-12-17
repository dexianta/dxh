package peer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/manager"
)

// peerFetchTimeout bounds the git fetch a peer runs to catch up with origin before a fork.
var peerFetchTimeout = 60 * time.Second

// ensureForkCommits reports which of want (candidate bundle bases, most useful first) the
// repo at repoDir already has. When it has none of them, it fetches from the repo's own
// remote whose URL matches originURL and checks again. If allowFetch is non-nil it is
// consulted right before a network fetch runs; returning a non-nil error skips the fetch
// and returns that error (after Have was already checked locally). The fetch only moves
// that remote's remote-tracking refs: branches, HEAD, index and working tree are untouched.
var (
	errFetchRateLimited      = errors.New("repository fetch rate-limited; try again shortly")
	errFetchPermissionDenied = errors.New("peer max_permission=ask cannot trigger repository fetches")
)

func ensureForkCommits(ctx context.Context, repoDir, originURL string, want []string, allowFetch func() error) (FetchReport, error) {
	rep := FetchReport{Path: repoDir}
	have := func() []string {
		var out []string
		for _, w := range want {
			if repoHasCommit(ctx, repoDir, w) {
				out = append(out, w)
			}
		}
		return out
	}
	if rep.Have = have(); len(rep.Have) > 0 || len(want) == 0 {
		return rep, nil
	}

	if allowFetch != nil {
		if err := allowFetch(); err != nil {
			return rep, err
		}
	}

	wantOrigin := strings.TrimSpace(originURL)
	if manager.NormalizeOriginURL(wantOrigin) == "" {
		rep.Error = "the source repository has no origin remote"
		return rep, nil
	}
	remote := matchingRemote(ctx, repoDir, wantOrigin)
	if remote == "" {
		rep.Error = "no remote here matches the source's origin"
		return rep, nil
	}
	rep.Remote = remote
	trackPrefix := "refs/remotes/" + remote + "/"
	specs, _ := manager.GitReadOnly(ctx, repoDir, "config", "--get-all", "remote."+remote+".fetch")
	if strings.TrimSpace(specs) == "" {
		rep.Error = fmt.Sprintf("remote %s has no fetch refspec", remote)
		return rep, nil
	}
	positiveSpecs := 0
	for _, spec := range strings.Fields(specs) {
		if strings.HasPrefix(spec, "^") {
			// Negative refspec excludes refs from fetching; it never writes a destination ref.
			continue
		}
		_, dst, ok := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
		if !ok || !strings.HasPrefix(dst, "refs/remotes/") {
			// A mirror-style refspec would move local branches; never fetch with it.
			rep.Error = fmt.Sprintf("remote %s fetches into refs outside refs/remotes/", remote)
			return rep, nil
		}
		positiveSpecs++
	}
	if positiveSpecs == 0 {
		rep.Error = fmt.Sprintf("remote %s has no positive fetch refspec", remote)
		return rep, nil
	}

	before := refTips(ctx, repoDir, trackPrefix)
	rep.Attempted = true
	if err := runPeerFetch(ctx, repoDir, remote); err != nil {
		rep.Error = err.Error()
		rep.Have = have()
		return rep, nil
	}
	after := refTips(ctx, repoDir, trackPrefix)
	if len(after) > 0 {
		args := append([]string{"rev-list", "--count"}, after...)
		if len(before) > 0 {
			args = append(append(args, "--not"), before...)
		}
		if out, err := manager.GitReadOnly(ctx, repoDir, args...); err == nil {
			rep.Commits, _ = strconv.Atoi(strings.TrimSpace(out))
		}
	}
	rep.Have = have()
	return rep, nil
}

// matchingRemote returns the name of repoDir's remote whose URL matches wantOrigin
// (directly or after SSH alias resolution), preferring one called "origin".
func matchingRemote(ctx context.Context, repoDir, wantOrigin string) string {
	out, err := manager.GitReadOnly(ctx, repoDir, "remote")
	if err != nil {
		return ""
	}
	found := ""
	for _, r := range strings.Fields(out) {
		u, err := manager.GitReadOnly(ctx, repoDir, "remote", "get-url", r)
		if err != nil || !manager.OriginURLsMatch(u, wantOrigin) {
			continue
		}
		if r == "origin" {
			return r
		}
		if found == "" {
			found = r
		}
	}
	return found
}

func refTips(ctx context.Context, repoDir, prefix string) []string {
	out, err := manager.GitReadOnly(ctx, repoDir, "for-each-ref", "--format=%(objectname)", prefix)
	if err != nil {
		return nil
	}
	return strings.Fields(out)
}

// runPeerFetch runs `git fetch --no-tags --no-prune-tags --no-write-fetch-head <remote>`
// with the configured remote-tracking refspec, never prompting: no terminal prompts, empty
// GIT_ASKPASS, ssh in batch mode, detached from the TUI's terminal, and terminated with
// SIGTERM to its process group on timeout or cancellation.
func runPeerFetch(ctx context.Context, repoDir, remote string) error {
	ctx, cancel := context.WithTimeout(ctx, peerFetchTimeout)
	defer cancel()
	env := append(append(manager.NoPromptEnv(nil), manager.SSHBatchEnv(ctx, repoDir)...), "GIT_LFS_SKIP_SMUDGE=1")
	cmd := exec.CommandContext(ctx, "git", "-C", repoDir,
		"-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "credential.interactive=never",
		// --no-prune-tags: fetch.pruneTags would otherwise delete the repo's local-only tags.
		// --no-write-fetch-head: never clobber the peer user's FETCH_HEAD.
		"fetch", "--no-tags", "--no-prune-tags", "--no-write-fetch-head", "--no-recurse-submodules", "--quiet", remote)
	cmd.Env = env
	cmd.Stdin = nil
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	manager.PrepareGitCmd(cmd)
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("git fetch %s timed out after %s", remote, peerFetchTimeout)
	}
	return errors.New(scrubGitError(stderr.String(), err))
}

var (
	urlUserinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/@\s]+@`)
	urlQuery    = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^\s?'"]+)\?[^\s'"]+`)
)

// scrubGitError picks git's most specific complaint (the first "fatal:", "error:" or
// "ssh:" line, before the generic "Could not read from remote repository" and the access
// hint), drops URL credentials and query-string tokens, and bounds the length so a note
// shown on another machine is readable and never leaks secrets.
func scrubGitError(stderr string, err error) string {
	msg := ""
	for _, ln := range strings.Split(strings.TrimSpace(stderr), "\n") {
		ln = strings.TrimSpace(ln)
		if rest, ok := cutAnyPrefix(ln, "fatal:", "error:"); ok {
			msg = strings.TrimSpace(rest)
			break
		}
		if strings.HasPrefix(ln, "ssh:") {
			msg = ln
			break
		}
		if msg == "" {
			msg = ln
		}
	}
	if msg == "" && err != nil {
		msg = err.Error()
	}
	msg = urlUserinfo.ReplaceAllString(msg, "$1")
	msg = urlQuery.ReplaceAllString(msg, "$1?<redacted>")
	if r := []rune(msg); len(r) > 240 {
		msg = string(r[:239]) + "…"
	}
	return msg
}

func cutAnyPrefix(s string, prefixes ...string) (string, bool) {
	for _, p := range prefixes {
		if rest, ok := strings.CutPrefix(s, p); ok {
			return rest, true
		}
	}
	return s, false
}
