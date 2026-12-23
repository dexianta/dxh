package peer

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/uploads"
)

// subagentActionForPeer runs spawn_subagent or move_queued_subagent (PeerFeatureSubagents)
// against session tid, enforcing task access and the peer's MaxPermission ceiling.
func (s *Server) subagentActionForPeer(p store.PeerRecord, tid string, act StreamAction) StreamEnvelope {
	frame := StreamEnvelope{Type: "action_result", ReplyTo: act.ID}
	sn, ok := s.mgr.SnapshotMeta(tid)
	switch {
	case !ok || sn.Task.Archived || !peerCanAccessTask(p, sn.Task):
		frame.Error = "task is not accessible to this peer"
		return frame
	case p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto:
		frame.Error = "peer max_permission=ask cannot modify an auto-permission session"
		return frame
	}
	switch act.Type {
	case "spawn_subagent":
		var atts []core.Attachment
		if len(act.Images) > 0 {
			imgs := make([]uploads.Image, len(act.Images))
			for i, im := range act.Images {
				imgs[i] = uploads.Image{Name: im.Name, Data: im.Data}
			}
			var err error
			atts, err = uploads.Save(imgs, MaxStreamImages, MaxStreamImageBytes)
			if err != nil {
				frame.Error = err.Error()
				return frame
			}
		}
		h := act.Harness
		if h == "" {
			h = sn.Task.ActiveHarness
		}
		child, err := s.mgr.SpawnSideSubagent(tid, h, act.Text, atts)
		if err != nil {
			for _, a := range atts {
				_ = os.Remove(a.Path)
			}
			frame.Error = err.Error()
			return frame
		}
		frame.OK = true
		frame.Message = fmt.Sprintf("⑂ Running in side sub-agent %q (%s)", child.Name, child.ActiveHarness)
		return frame
	case "move_queued_subagent":
		child, err := s.mgr.MoveQueuedPromptToSubagent(tid, act.QueueID)
		if err != nil {
			frame.Error = err.Error()
			return frame
		}
		frame.OK = true
		frame.Message = fmt.Sprintf("⑂ Moved queued prompt to side sub-agent %q (%s)", child.Name, child.ActiveHarness)
		return frame
	}
	frame.Error = fmt.Sprintf("unknown subagent action %q", act.Type)
	return frame
}

// sessionOpForPeer runs rename_task, compact_task, or kill_task (PeerFeatureSessionOps)
// against session tid, enforcing task access and the peer's MaxPermission ceiling.
func (s *Server) sessionOpForPeer(p store.PeerRecord, tid string, act StreamAction) StreamEnvelope {
	frame := StreamEnvelope{Type: "action_result", ReplyTo: act.ID}
	sn, ok := s.mgr.SnapshotMeta(tid)
	switch {
	case !ok || sn.Task.Archived || !peerCanAccessTask(p, sn.Task):
		frame.Error = "task is not accessible to this peer"
		return frame
	case p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto:
		frame.Error = "peer max_permission=ask cannot modify an auto-permission session"
		return frame
	}
	switch act.Type {
	case "rename_task":
		name := strings.TrimSpace(act.Text)
		if err := s.mgr.RenameTask(tid, name); err != nil {
			frame.Error = err.Error()
			return frame
		}
		frame.OK = true
		frame.Message = "Renamed to " + name
		return frame
	case "compact_task":
		if err := s.mgr.CompactTask(tid, strings.TrimSpace(act.Text)); err != nil {
			frame.Error = err.Error()
			return frame
		}
		frame.OK = true
		frame.Message = "Compacted context — fresh thread ready for your next prompt"
		return frame
	case "kill_task":
		if err := s.mgr.KillTask(tid); err != nil {
			frame.Error = err.Error()
			return frame
		}
		frame.OK = true
		frame.Message = "Killed session " + sn.Task.Name
		return frame
	}
	frame.Error = fmt.Sprintf("unknown session action %q", act.Type)
	return frame
}

// loadOlderHistoryForPeer expands this stream's timeline window for tid and asks the
// manager to load earlier turns if available (PeerFeatureHistory).
func (s *Server) loadOlderHistoryForPeer(
	ctx context.Context,
	p store.PeerRecord,
	tid string,
	act StreamAction,
	historyMu *sync.Mutex,
	historyLimits map[string]int,
	historyTouched map[string]bool,
) StreamEnvelope {
	frame := StreamEnvelope{Type: "action_result", ReplyTo: act.ID}
	sn, ok := s.mgr.Snapshot(tid)
	if !ok || sn.Task.Archived || !peerCanAccessTask(p, sn.Task) {
		frame.Error = "task is not accessible to this peer"
		return frame
	}
	historyMu.Lock()
	cur := historyLimits[tid]
	if cur <= 0 {
		cur = maxPeerTimelineItems
	}
	next := min(maxPeerTimelineLimit, cur+peerOlderHistoryStep)
	historyLimits[tid] = next
	historyTouched[tid] = true
	historyMu.Unlock()

	if len(sn.Timeline) > cur {
		frame.OK = true
		return frame
	}
	if !s.mgr.HasOlderHistory(tid) {
		frame.OK = true
		return frame
	}
	lctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if _, _, err := s.mgr.LoadOlderHistory(lctx, tid); err != nil {
		frame.Error = err.Error()
		return frame
	}
	frame.OK = true
	return frame
}

// syncHistoryForPeer reloads native transcript history for tid (PeerFeatureHistory).
func (s *Server) syncHistoryForPeer(ctx context.Context, p store.PeerRecord, tid string, act StreamAction) StreamEnvelope {
	frame := StreamEnvelope{Type: "action_result", ReplyTo: act.ID}
	sn, ok := s.mgr.SnapshotMeta(tid)
	if !ok || sn.Task.Archived || !peerCanAccessTask(p, sn.Task) {
		frame.Error = "task is not accessible to this peer"
		return frame
	}
	sctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	n, err := s.mgr.SyncHistory(sctx, tid, act.Force)
	if err != nil {
		frame.Error = err.Error()
		return frame
	}
	frame.OK = true
	if n > 0 {
		frame.Message = fmt.Sprintf("Synced %d history item(s)", n)
	} else {
		frame.Message = "History up to date"
	}
	return frame
}
