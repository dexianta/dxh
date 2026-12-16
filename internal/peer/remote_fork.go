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
// task. destMode is "isolated" (default), "existing" (destPath from the peer's resolve-repo)
// or "new_dir". The returned Notes merge sender-side notes (files left behind) with the
// receiver's (harness fallback, prompt dispatch failure) so the caller can show them.
func ForkToPeer(ctx context.Context, mgr *manager.Manager, p store.PeerRecord, req manager.ForkRequest, destMode, destPath string) (ForkResponse, error) {
	if p.URL == "" {
		return ForkResponse{}, fmt.Errorf("peer %q has no outbound URL", p.Name)
	}
	plan, err := mgr.PrepareRemoteFork(ctx, req)
	if err != nil {
		return ForkResponse{}, err
	}
	fb, snap := plan.Bundle, plan.Snapshot

	cl := NewClient()
	resolved, err := cl.ResolveRepo(ctx, p, ResolveRepoRequest{
		RepoName:   fb.RepoName,
		OriginURL:  fb.OriginURL,
		RootCommit: fb.RootCommit,
		BaseCommit: fb.BaseCommit,
	})
	if err != nil {
		return ForkResponse{}, fmt.Errorf("resolve repo on @%s: %w", p.Name, err)
	}

	if destMode == "" {
		destMode = "isolated"
	}
	peerHasBase := false
	switch destMode {
	case "isolated":
		peerHasBase = resolved.IsolatedHasBase
	case "existing":
		for _, m := range resolved.Matches {
			if m.Path == destPath {
				peerHasBase = m.HasBase
				break
			}
		}
	}

	bundleRes, err := CreateForkBundle(ctx, snap, fb.ForkID, peerHasBase)
	if err != nil {
		return ForkResponse{}, err
	}
	if bundleRes.Path != "" {
		defer os.Remove(bundleRes.Path)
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
	resp.Notes = append(plan.Notes, resp.Notes...)
	return resp, nil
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
