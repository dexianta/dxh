package peer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// ForkToPeer forks a local session onto peer p: the manager resolves the source and its
// settings exactly as for a local fork (manager.PrepareRemoteFork), then this uploads the
// smallest git bundle the peer needs and asks it to create (and, with a prompt, start) the
// task.
//
// destMode "" picks the default: a worktree attached to the peer's own copy of the
// repository when it matches by origin URL (most recently used first), else the isolated
// mirror. A match on root commit alone is never chosen silently as the default (the modal
// still offers it explicitly). Explicit modes are "isolated", "existing" (destPath
// canonicalised and approved by the peer) and "new_dir". When the peer's copy lacks the
// fork's commits it is asked to fetch from its matching remote first, so the bundle carries
// only unpushed commits and work in progress; when that fails the bundle is self-contained.
//
// Retries of the same source and settings within forkRetryWindow reuse the same fork_id,
// and after a timeout or network error on SendFork, ForkToPeer queries GET /api/peer/fork
// before reporting failure so a fork that succeeded on the peer is never reported as failed
// or duplicated.
//
// The returned Notes merge sender-side notes (files left behind, what the peer fetched) with
// the receiver's (harness fallback, prompt dispatch failure) so the caller can show them.
func ForkToPeer(ctx context.Context, mgr *manager.Manager, p store.PeerRecord, req manager.ForkRequest, destMode, destPath string) (ForkResponse, error) {
	return ForkToPeerWithClient(ctx, mgr, nil, p, req, destMode, destPath)
}

// ForkToPeerWithClient is ForkToPeer using a caller-supplied peer Client (e.g. pinned to a
// specific remote.Agent's RelayDialFunc so a mid-fork relay reconnect cannot divert requests).
func ForkToPeerWithClient(ctx context.Context, mgr *manager.Manager, cl *Client, p store.PeerRecord, req manager.ForkRequest, destMode, destPath string) (ForkResponse, error) {
	if p.URL == "" {
		return ForkResponse{}, fmt.Errorf("peer %q has no outbound URL", p.Name)
	}
	plan, err := mgr.PrepareRemoteFork(ctx, req)
	if err != nil {
		return ForkResponse{}, err
	}
	fb, snap := plan.Bundle, plan.Snapshot
	notes := append([]string(nil), plan.Notes...)

	if cl == nil {
		cl = newForkClient()
	}
	// Key retries on the user's requested destination (before resolve-repo maps "" to
	// isolated vs existing) so a clone appearing between attempts still reuses the fork_id.
	reqDestMode, reqDestPath := destMode, destPath
	retryKey := forkRetryKey(p, req, fb, snap, reqDestMode, reqDestPath)
	reusedID, wasRetry := checkoutForkID(retryKey, fb.ForkID)
	fb.ForkID = reusedID
	fb.Origin.ForkID = reusedID
	if wasRetry {
		// Before resolving/rebuilding a bundle on retry, check if the peer already finished it.
		if st, found, err := cl.ForkStatus(ctx, p, fb.ForkID); err == nil && found && st.Status == "dispatched" && st.Fork != nil {
			clearForkID(retryKey)
			recovered := *st.Fork
			recovered.Notes = append(notes, recovered.Notes...)
			return recovered, nil
		}
	}

	resolveReq := ResolveRepoRequest{
		RepoName:   fb.RepoName,
		OriginURL:  fb.OriginURL,
		RootCommit: fb.RootCommit,
		BaseCommit: fb.BaseCommit,
		RemoteBase: snap.RemoteBase,
	}
	resolved, err := cl.ResolveRepo(ctx, p, resolveReq)
	if err != nil {
		return ForkResponse{}, fmt.Errorf("resolve repo on @%s: %w", p.Name, err)
	}

	if destMode == "" {
		destMode, destPath = "isolated", ""
		// Only default to the peer's own clone when its origin URL matches too; a
		// root_commit-only match (e.g. an upstream/fork repo) falls back to isolated.
		if len(resolved.Matches) > 0 && resolved.Matches[0].MatchBy == "origin" {
			destMode, destPath = "existing", resolved.Matches[0].Path
		}
	}
	prereq := ""
	switch destMode {
	case "isolated":
		if resolved.IsolatedHasBase {
			prereq = fb.BaseCommit
		} else if resolved.IsolatedHasRemoteBase && snap.RemoteBase != "" {
			prereq = snap.RemoteBase
		}
	case "existing":
		var match *RepoMatch
		for i := range resolved.Matches {
			if resolved.Matches[i].Path == destPath {
				match = &resolved.Matches[i]
				break
			}
		}
		if match != nil && match.HasBase {
			prereq = fb.BaseCommit
		} else {
			// Also run catchUpPeerRepo when destPath isn't an exact string match (e.g.
			// ~/code/repo, trailing slash or symlink): the peer canonicalises it through
			// approvedMatch, reports whether it already has the commits, and fetches if needed.
			var canonPath, note string
			prereq, canonPath, note = catchUpPeerRepo(ctx, cl, p, resolveReq, destPath, snap)
			if canonPath != "" {
				destPath = canonPath
			}
			if note != "" {
				notes = append(notes, note)
			}
		}
	}

	bundleRes, err := CreateForkBundleFrom(ctx, snap, fb.ForkID, prereq)
	if err != nil {
		return ForkResponse{}, err
	}
	if bundleRes.Path != "" {
		defer os.Remove(bundleRes.Path)
	}
	if bundleCreatedHook != nil {
		bundleCreatedHook(bundleRes)
	}
	if err := checkBundleSize(bundleRes.SizeBytes); err != nil {
		return ForkResponse{}, err
	}
	fb.BundleMode = bundleRes.Mode
	fb.DestMode = destMode
	fb.DestPath = destPath

	resp, err := cl.SendFork(ctx, p, fb, bundleRes.Path)
	if err != nil {
		// If SendFork failed on a timeout/disconnect/5xx (not a clear 4xx refusal), ask
		// the peer whether it already created this fork_id before reporting failure.
		if recovered, ok := recoverForkAfterError(cl, p, fb.ForkID, err); ok {
			clearForkID(retryKey)
			recovered.Notes = append(notes, recovered.Notes...)
			return recovered, nil
		}
		return ForkResponse{}, err
	}
	clearForkID(retryKey)
	resp.Notes = append(notes, resp.Notes...)
	return resp, nil
}

// bundleCreatedHook lets tests inspect the bundle ForkToPeer is about to upload.
var bundleCreatedHook func(BundleResult)

// newForkClient is a test seam so tests can inject a shorter HTTP timeout.
var newForkClient = NewClient

// forkRetryWindow bounds how long a failed/timed-out remote fork's fork_id is reused on retry.
var forkRetryWindow = 10 * time.Minute

type cachedForkID struct {
	forkID    string
	createdAt time.Time
}

var (
	recentForkIDsMu sync.Mutex
	recentForkIDs   = make(map[string]cachedForkID)
)

func forkRetryKey(p store.PeerRecord, req manager.ForkRequest, fb core.ForkBundle, snap manager.GitSnapshot, destMode, destPath string) string {
	h := sha256.New()
	write := func(s string) {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	write(p.ID)
	write(p.Name)
	write(p.URL)
	write(req.SourceTaskID)
	write(snap.WorktreeTop)
	write(snap.RelDir)
	write(snap.BaseCommit)
	write(snap.TreeSHA)
	write(destMode)
	write(destPath)
	write(string(fb.Harness))
	write(fb.Model)
	write(fb.Effort)
	write(string(fb.PermissionMode))
	if req.CarryContext {
		write("ctx:1")
	} else {
		write("ctx:0")
	}
	write(fb.Title)
	write(fb.Prompt)
	return hex.EncodeToString(h.Sum(nil))
}

func checkoutForkID(key, freshID string) (string, bool) {
	now := time.Now()
	recentForkIDsMu.Lock()
	defer recentForkIDsMu.Unlock()
	if ent, ok := recentForkIDs[key]; ok && now.Sub(ent.createdAt) <= forkRetryWindow {
		return ent.forkID, true
	}
	if len(recentForkIDs) >= 64 {
		for k, v := range recentForkIDs {
			if now.Sub(v.createdAt) > forkRetryWindow {
				delete(recentForkIDs, k)
			}
		}
		if len(recentForkIDs) >= 64 {
			clear(recentForkIDs)
		}
	}
	recentForkIDs[key] = cachedForkID{forkID: freshID, createdAt: now}
	return freshID, false
}

func clearForkID(key string) {
	recentForkIDsMu.Lock()
	delete(recentForkIDs, key)
	recentForkIDsMu.Unlock()
}

// recoverForkAfterError asks the peer whether forkID already succeeded when SendFork hit a
// timeout, connection drop, or 5xx error. Polls briefly if the fork is still in flight.
func recoverForkAfterError(cl *Client, p store.PeerRecord, forkID string, sendErr error) (ForkResponse, bool) {
	var httpErr *peerHTTPError
	if errors.As(sendErr, &httpErr) && httpErr.StatusCode >= 400 && httpErr.StatusCode < 500 && httpErr.StatusCode != http.StatusConflict {
		return ForkResponse{}, false
	}
	checkClient := NewClient()
	if cl != nil {
		checkClient.relayDialer = cl.relayDialer
	}
	checkClient.http.Timeout = 5 * time.Second
	for attempt := 0; attempt < 4; attempt++ {
		checkCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		st, found, err := checkClient.ForkStatus(checkCtx, p, forkID)
		cancel()
		if err != nil || !found {
			return ForkResponse{}, false
		}
		if st.Status == "dispatched" && st.Fork != nil {
			return *st.Fork, true
		}
		if st.Status != "in_flight" {
			return ForkResponse{}, false
		}
		time.Sleep(400 * time.Millisecond)
	}
	return ForkResponse{}, false
}

// catchUpPeerRepo asks the peer to make the fork's commits available in its repo at path:
// it reports which of HEAD and the merge-base with origin it has, fetching from its own
// matching remote first when it has neither. It returns the best of those to build the
// bundle on ("" for a self-contained bundle), the canonical repo path the peer approved
// ("" if unknown), and a note on what the peer did.
func catchUpPeerRepo(ctx context.Context, cl *Client, p store.PeerRecord, req ResolveRepoRequest, path string, snap manager.GitSnapshot) (prereq, canonPath, note string) {
	want := []string{snap.BaseCommit}
	if snap.RemoteBase != "" && snap.RemoteBase != snap.BaseCommit {
		want = append(want, snap.RemoteBase)
	}
	req.FetchInto = path
	req.Want = want
	resp, err := cl.ResolveRepo(ctx, p, req)
	if err != nil {
		// If the path itself isn't approved on the peer, SendFork will return that clear 403;
		// avoid cluttering notes with a duplicate message before SendFork rejects it.
		var httpErr *peerHTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusForbidden && strings.Contains(httpErr.Message, "not an approved known repository") {
			return "", "", ""
		}
		return "", "", fmt.Sprintf("Couldn't ask %s to fetch (%v); sent the full history.", p.Name, err)
	}
	rep := resp.Fetch
	if rep == nil {
		return "", "", "" // an older peer: no fetch support, full bundle as before
	}
	canonPath = rep.Path
	for _, w := range want {
		for _, h := range rep.Have {
			if h == w {
				prereq = w
				break
			}
		}
		if prereq != "" {
			break
		}
	}
	switch {
	case rep.Attempted && rep.Error != "":
		note = fmt.Sprintf("%s couldn't fetch from %s (%s); sent the full history.", p.Name, rep.Remote, rep.Error)
	case rep.Attempted:
		note = fmt.Sprintf("%s fetched %d commit%s from %s.", p.Name, rep.Commits, plural(rep.Commits), rep.Remote)
		if prereq == "" {
			note += " It still lacks this branch's history, so the full history was sent."
		}
	case prereq == "" && rep.Error != "":
		note = fmt.Sprintf("%s didn't fetch (%s); sent the full history.", p.Name, rep.Error)
	}
	return prereq, canonPath, note
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// checkBundleSize refuses, before uploading, a bundle the receiver would reject; the
// receiver's 413 otherwise surfaces mid-upload as an opaque connection error.
func checkBundleSize(n int64) error {
	if n > MaxForkBundleBytes {
		return fmt.Errorf("git bundle is %.1f MiB, over the %d MiB peer limit — remove large committed or untracked files, or fork into an existing repo on the peer that already has the history",
			float64(n)/(1<<20), MaxForkBundleBytes>>20)
	}
	return nil
}
