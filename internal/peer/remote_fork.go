package peer

import (
	"context"
	"fmt"
	"os"

	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// ForkToPeer forks a local session onto peer p: the manager resolves the source and its
// settings exactly as for a local fork (manager.PrepareRemoteFork), then this uploads the
// smallest git bundle the peer needs and asks it to create (and, with a prompt, start) the
// task.
//
// destMode "" picks the default: a worktree of the peer's own copy of the repository (the
// first resolve-repo match: same root commit, origin URL matches first, then most recently
// used), else the isolated mirror. Explicit modes are "isolated", "existing" (destPath from
// the peer's resolve-repo) and "new_dir". When the peer's copy lacks the fork's commits it
// is asked to fetch from its matching remote first, so the bundle carries only unpushed
// commits and work in progress; when that fails the bundle is self-contained as before.
//
// The returned Notes merge sender-side notes (files left behind, what the peer fetched) with
// the receiver's (harness fallback, prompt dispatch failure) so the caller can show them.
func ForkToPeer(ctx context.Context, mgr *manager.Manager, p store.PeerRecord, req manager.ForkRequest, destMode, destPath string) (ForkResponse, error) {
	if p.URL == "" {
		return ForkResponse{}, fmt.Errorf("peer %q has no outbound URL", p.Name)
	}
	plan, err := mgr.PrepareRemoteFork(ctx, req)
	if err != nil {
		return ForkResponse{}, err
	}
	fb, snap := plan.Bundle, plan.Snapshot
	notes := append([]string(nil), plan.Notes...)

	cl := NewClient()
	resolveReq := ResolveRepoRequest{
		RepoName:   fb.RepoName,
		OriginURL:  fb.OriginURL,
		RootCommit: fb.RootCommit,
		BaseCommit: fb.BaseCommit,
	}
	resolved, err := cl.ResolveRepo(ctx, p, resolveReq)
	if err != nil {
		return ForkResponse{}, fmt.Errorf("resolve repo on @%s: %w", p.Name, err)
	}

	if destMode == "" {
		destMode, destPath = "isolated", ""
		if len(resolved.Matches) > 0 {
			destMode, destPath = "existing", resolved.Matches[0].Path
		}
	}
	prereq := ""
	switch destMode {
	case "isolated":
		if resolved.IsolatedHasBase {
			prereq = fb.BaseCommit
		}
	case "existing":
		var match *RepoMatch
		for i := range resolved.Matches {
			if resolved.Matches[i].Path == destPath {
				match = &resolved.Matches[i]
				break
			}
		}
		switch {
		case match == nil:
			// The receiver rejects a path it didn't return; let it say so.
		case match.HasBase:
			prereq = fb.BaseCommit
		default:
			var note string
			prereq, note = catchUpPeerRepo(ctx, cl, p, resolveReq, destPath, snap)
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
		return ForkResponse{}, err
	}
	resp.Notes = append(notes, resp.Notes...)
	return resp, nil
}

// bundleCreatedHook lets tests inspect the bundle ForkToPeer is about to upload.
var bundleCreatedHook func(BundleResult)

// catchUpPeerRepo asks the peer to make the fork's commits available in its repo at path:
// it reports which of HEAD and the merge-base with origin it has, fetching from its own
// matching remote first when it has neither. It returns the best of those to build the
// bundle on ("" for a self-contained bundle) and a note on what the peer did.
func catchUpPeerRepo(ctx context.Context, cl *Client, p store.PeerRecord, req ResolveRepoRequest, path string, snap manager.GitSnapshot) (prereq, note string) {
	want := []string{snap.BaseCommit}
	if snap.RemoteBase != "" && snap.RemoteBase != snap.BaseCommit {
		want = append(want, snap.RemoteBase)
	}
	req.FetchInto = path
	req.Want = want
	resp, err := cl.ResolveRepo(ctx, p, req)
	if err != nil {
		return "", fmt.Sprintf("Couldn't ask %s to fetch (%v); sent the full history.", p.Name, err)
	}
	rep := resp.Fetch
	if rep == nil {
		return "", "" // an older peer: no fetch support, full bundle as before
	}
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
	return prereq, note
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
