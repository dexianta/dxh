package peer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// ForkToPeer forks a local session onto peer p: it resolves the source, snapshots the
// repository, uploads a git bundle, and asks the peer to create and start the task.
func ForkToPeer(ctx context.Context, mgr *manager.Manager, p store.PeerRecord, req manager.ForkRequest, destMode, destPath string) (ForkResponse, error) {
	peerName := p.Name
	if p.URL == "" {
		return ForkResponse{}, fmt.Errorf("peer %q has no outbound URL", peerName)
	}
	sourceTaskID, sourceSession, cwd, name := req.SourceTaskID, req.SourceSession, req.Cwd, req.Name
	harness, model, effort, perm := req.Harness, req.Model, req.Effort, req.PermissionMode
	carryContext, prompt := req.CarryContext, req.Prompt

	var (
		srcName, srcModel, srcEffort string
		srcHarness                   core.Harness
		srcPerm                      core.PermissionMode
		timeline                     []manager.TimelineItem
	)
	if sourceTaskID != "" {
		if snap, ok := mgr.Snapshot(sourceTaskID); ok {
			if snap.Task.State == core.StateRunning {
				return ForkResponse{}, fmt.Errorf("source session is running — wait for the turn to finish before remote forking")
			}
			srcName = snap.Task.Name
			srcHarness = snap.Task.ActiveHarness
			srcModel = snap.Task.Model
			srcEffort = snap.Task.Effort
			srcPerm = snap.Task.PermissionMode
			cwd = snap.Task.Cwd
			timeline = snap.Timeline
			if carryContext && snap.NativeID != "" {
				// Hydrate full native transcript when in-memory timeline has few turns.
				convTurns := 0
				for _, it := range timeline {
					if (it.Kind == "user" || it.Kind == "assistant") && strings.TrimSpace(it.Text) != "" {
						convTurns++
					}
				}
				if convTurns < 4 {
					s := discover.Session{
						Harness:    snap.Task.ActiveHarness,
						SessionID:  snap.NativeID,
						Cwd:        snap.Task.Cwd,
						Transcript: discover.LocateTranscript(snap.Task.ActiveHarness, snap.NativeID),
					}
					if hist := discover.HydrateHistory(ctx, s, 120); len(hist) > 0 {
						var hydrated []manager.TimelineItem
						for _, hm := range hist {
							if hm.Role == "user" || hm.Role == "assistant" {
								hydrated = append(hydrated, manager.TimelineItem{
									Kind:      hm.Role,
									Harness:   snap.Task.ActiveHarness,
									Text:      hm.Text,
									Timestamp: hm.Timestamp,
								})
							}
						}
						if len(hydrated) > convTurns {
							timeline = hydrated
						}
					}
				}
			}
		}
	} else if sourceSession != nil {
		s := *sourceSession
		srcName = strings.TrimSpace(s.Title)
		srcHarness = s.Harness
		srcModel = strings.TrimSpace(s.Model)
		srcEffort = strings.TrimSpace(s.Effort)
		if s.Cwd != "" {
			cwd = s.Cwd
		}
		if carryContext {
			if s.Transcript == "" {
				s.Transcript = discover.LocateTranscript(s.Harness, s.SessionID)
			}
			if hist := discover.HydrateHistory(ctx, s, 120); len(hist) > 0 {
				for _, hm := range hist {
					if hm.Role == "user" || hm.Role == "assistant" {
						timeline = append(timeline, manager.TimelineItem{
							Kind:      hm.Role,
							Harness:   s.Harness,
							Text:      hm.Text,
							Timestamp: hm.Timestamp,
						})
					}
				}
			}
		}
	}
	if harness == "" {
		harness = srcHarness
	}
	if harness == "" {
		harness = core.HarnessAgy
	}
	if model == "" && harness == srcHarness {
		model = srcModel
		if effort == "" {
			effort = srcEffort
		}
	}
	if perm == "" {
		perm = srcPerm
	}
	if perm == "" {
		perm = core.PermAuto
	}
	if name == "" {
		if srcName != "" {
			name = "fork: " + srcName
		} else {
			name = filepath.Base(cwd)
		}
	}

	// Exclude untracked likely-secret files (.env*, *.pem, *.key, etc.) from remote transfers by default.
	gitSnap, err := manager.SnapshotRepoState(ctx, cwd, manager.SnapshotOptions{ExcludeSecrets: true})
	if err != nil {
		return ForkResponse{}, err
	}

	repoName := filepath.Base(gitSnap.MainRepoRoot)
	cl := NewClient()
	resolved, err := cl.ResolveRepo(ctx, p, ResolveRepoRequest{
		RepoName:   repoName,
		OriginURL:  gitSnap.OriginURL,
		RootCommit: gitSnap.RootCommit,
		BaseCommit: gitSnap.BaseCommit,
	})
	if err != nil {
		return ForkResponse{}, fmt.Errorf("resolve repo on @%s: %w", peerName, err)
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

	forkTok, _ := core.RandomToken(24)
	forkID := "fk_" + forkTok
	bundleRes, err := CreateForkBundle(ctx, gitSnap, forkID, peerHasBase)
	if err != nil {
		return ForkResponse{}, err
	}
	if bundleRes.Path != "" {
		defer os.Remove(bundleRes.Path)
	}

	origin := core.ForkedFrom{
		SourceCwd:      cwd,
		SourceRelDir:   gitSnap.RelDir,
		SourceRepo:     repoName,
		OriginURL:      gitSnap.OriginURL,
		SourceBranch:   gitSnap.Branch,
		BaseCommit:     gitSnap.BaseCommit,
		WIPCommit:      gitSnap.WIPCommit,
		SourceTaskID:   sourceTaskID,
		SourceTaskName: srcName,
		ForkID:         forkID,
		ForkedAt:       time.Now(),
	}

	handoff := ""
	var history []core.ForkHistoryItem
	if carryContext {
		history = manager.ExtractForkHistory(timeline, gitSnap.WorktreeTop, ".", 30)
		handoff = manager.BuildForkHandoff(manager.ForkHandoffInput{
			TaskName:    srcName,
			From:        srcHarness,
			Origin:      &origin,
			SourceTop:   gitSnap.WorktreeTop,
			TargetTop:   ".", // relative on remote; receiver adds its own concrete boundary notice
			TargetCwd:   ".",
			DiffStat:    gitSnap.DiffStat,
			Timeline:    timeline,
			HasWorktree: true,
		})
	}

	fb := core.ForkBundle{
		Version:        core.ForkBundleVersion,
		ForkID:         forkID,
		RepoName:       repoName,
		OriginURL:      gitSnap.OriginURL,
		RootCommit:     gitSnap.RootCommit,
		BaseCommit:     gitSnap.BaseCommit,
		WIPCommit:      gitSnap.WIPCommit,
		HasDirtyWIP:    gitSnap.HasDirtyWIP,
		BundleMode:     bundleRes.Mode,
		Branch:         gitSnap.Branch,
		RelDir:         gitSnap.RelDir,
		TargetBranch:   "dxh/fork-" + name,
		DestMode:       destMode,
		DestPath:       destPath,
		Title:          name,
		HandoffContext: handoff,
		History:        history,
		Prompt:         prompt,
		Harness:        harness,
		Model:          model,
		Effort:         effort,
		PermissionMode: perm,
		Origin:         origin,
	}

	resp, err := cl.SendFork(ctx, p, fb, bundleRes.Path)
	if err != nil {
		return ForkResponse{}, err
	}
	return resp, nil
}
