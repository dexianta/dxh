package peer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/uploads"
	"github.com/dexianta/dxh/internal/workspace"
)

const (
	maxPeerStreamFrameBytes = 4 << 20
	maxPeerTimelineItems    = 1000
	peerOlderHistoryStep    = 1000
	maxPeerTimelineLimit    = 8000
	maxPeerItemTextBytes    = 32 << 10
	peerStreamDebounce      = 80 * time.Millisecond

	// MaxStreamImages and MaxStreamImageBytes cap the images one prompt from a viewer carries
	// (send_prompt_images). A pasted screenshot is rarely over 4 MB.
	MaxStreamImages     = 8
	MaxStreamImageBytes = 16 << 20
	// maxPeerStreamActionBytes bounds one viewer message: the images, base64 in JSON, plus
	// room for the prompt's text.
	maxPeerStreamActionBytes = MaxStreamImageBytes/3*4 + 4<<20
	// maxPeerFilesReplyBytes bounds a list_files answer (paths), well inside a frame.
	maxPeerFilesReplyBytes = 1 << 20
)

// StreamEnvelope is sent from the peer server to a viewing client over GET /api/peer/ws.
type StreamEnvelope struct {
	Artifact       *core.Artifact        `json:"artifact,omitempty"`
	ArtifactRef    string                `json:"artifact_ref,omitempty"`
	Type           string                `json:"type"` // "state" | "action_result" | "artifact" | "models" | "files" | "error"
	PeerName       string                `json:"peer_name,omitempty"`
	DXHVersion     string                `json:"dxh_version,omitempty"`
	SelectedTaskID string                `json:"selected_task_id,omitempty"`
	Sessions       []PeerTaskSummary     `json:"sessions,omitempty"`
	Task           *manager.TaskSnapshot `json:"task,omitempty"`
	OK             bool                  `json:"ok,omitempty"`
	Message        string                `json:"message,omitempty"`
	Error          string                `json:"error,omitempty"`
	// Models answers "list_models": this host's model list for one harness.
	Models *discover.ProviderModels `json:"models,omitempty"`
	// Features lists what this host's stream does beyond the original actions (state frames);
	// a viewer offers those only when listed, so an older host is told apart without versions.
	Features []string `json:"features,omitempty"`
	// Files answers "list_files": the selected session's folder, relative paths (Error set if
	// it couldn't be listed).
	Files []string `json:"files,omitempty"`
	// Parked replaces the selected folder's notes and parked discussions when present.
	Parked *[]core.ParkedItem `json:"parked,omitempty"`
	// ReplyTo is the ID of the action an action_result answers (send_prompt_images).
	ReplyTo string `json:"reply_to,omitempty"`
}

// StreamAction is sent from a viewing client to the peer server over GET /api/peer/ws.
type StreamAction struct {
	Type     string              `json:"type"` // "select_task" | "send_prompt" | "send_prompt_images" | "answer_input" | "cancel" | "set_permission" | "set_model" | "list_models" | "list_files" | "read_artifact"
	TaskID   string              `json:"task_id,omitempty"`
	Text     string              `json:"text,omitempty"`
	Mode     core.PermissionMode `json:"mode,omitempty"`
	Decision *core.InputDecision `json:"decision,omitempty"`
	// set_model (PeerFeatureModels): the session's new model and effort, as /model takes them.
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// list_models (PeerFeatureModels): which harness's models; empty means the task's harness.
	Harness core.Harness `json:"harness,omitempty"`
	// send_prompt_images (PeerFeatureImages): the prompt's images, sent as bytes; the host
	// saves them itself. A separate action type, so a relay in between that predates Images
	// (and drops them) gets the prompt refused instead of sent without its images.
	Images []StreamImage `json:"images,omitempty"`
	// ID, if set, comes back as ReplyTo on the action's result (send_prompt_images).
	ID string `json:"id,omitempty"`
	// NoteID (PeerFeatureNoteEdit): the note update_note rewrites with Text, or the note or
	// parked discussion delete_parked removes. Only items the peer is shown can be named.
	NoteID string `json:"note_id,omitempty"`
	// QueueID (PeerFeatureQueue / PeerFeatureSubagents): the queued prompt remove_queued
	// or move_queued_subagent acts on, which must still be the session's last (TaskSnapshot.QueuedPromptIDs).
	QueueID string `json:"queue_id,omitempty"`
	// Force (PeerFeatureHistory): forces a full reload on sync_history.
	Force bool `json:"force,omitempty"`
}

// StreamImage is one image sent with a prompt: the sender's name for it and its bytes.
type StreamImage struct {
	Name string `json:"name,omitempty"`
	Data []byte `json:"data"`
}

// Features a host lists in its state frames.
const (
	// PeerFeatureModels: the host answers set_model and list_models.
	PeerFeatureModels = "models"
	// PeerFeatureFiles: the host answers list_files (for @ mentions).
	PeerFeatureFiles = "files"
	// PeerFeatureImages: the host takes send_prompt_images.
	PeerFeatureImages = "images"
	// PeerFeatureNotes: the host shares the selected folder's notes and accepts save_note.
	PeerFeatureNotes = "notes"
	// PeerFeatureNoteEdit: the host also accepts update_note and delete_parked for the notes
	// and parked discussions it shares.
	PeerFeatureNoteEdit = "note_edit"
	// PeerFeatureQueue: the host accepts send_queued, remove_queued and send_prompt_now.
	PeerFeatureQueue = "queue"
	// PeerFeatureSubagents: the host accepts spawn_subagent and move_queued_subagent.
	PeerFeatureSubagents = "subagents"
	// PeerFeatureHistory: the host accepts load_older_history, trim_timeline and sync_history,
	// and preserves HasOlderHistory on streamed snapshots.
	PeerFeatureHistory = "history"
	// PeerFeatureSessionOps: the host accepts rename_task, compact_task and kill_task.
	PeerFeatureSessionOps = "session_ops"
)

// TrimmedForWire reports whether text is a timeline item the host cut short for the stream
// (trimSnapshotForWire), so it isn't the whole of what was written.
func TrimmedForWire(text string) bool {
	return len(text) == maxPeerItemTextBytes+len("\n…") && strings.HasSuffix(text, "\n…")
}

// CanAccessTask reports whether peer p may view or interact with task t.
func CanAccessTask(p store.PeerRecord, t core.Task) bool {
	return peerCanAccessTask(p, t)
}

func peerCanAccessTask(p store.PeerRecord, t core.Task) bool {
	if t.ForkedFrom != nil && t.ForkedFrom.SourcePeerID != "" && t.ForkedFrom.SourcePeerID != p.ID {
		return false
	}
	return true
}

// taskProject is PeerTaskSummary.Project for a session in cwd. A fork in an isolated mirror
// has no checkout on this host to belong to.
func taskProject(cwd string) string {
	root := manager.ResolveProjectRootForCwd(cwd)
	if root == manager.CatalogTabRemoteForks || root == filepath.Clean(cwd) {
		return ""
	}
	return root
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request, p store.PeerRecord) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(maxPeerStreamActionBytes)
	defer conn.Close(websocket.StatusNormalClosure, "closed")

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	catalogOnly := r.URL.Query().Get("catalog_only") == "1"

	var (
		selMu          sync.Mutex
		selectedTaskID = strings.TrimSpace(r.URL.Query().Get("task_id"))
		writeMu        sync.Mutex
		filesBusy      sync.Mutex // one list_files at a time per stream
		historyMu      sync.Mutex
		historyLimits  = map[string]int{}
		historyTouched = map[string]bool{}
	)
	defer func() {
		historyMu.Lock()
		ids := make([]string, 0, len(historyTouched))
		for id := range historyTouched {
			ids = append(ids, id)
		}
		historyMu.Unlock()
		for _, id := range ids {
			s.mgr.TrimTimelineWindow(id)
		}
	}()
	var parkedRevision atomic.Uint64
	if !catalogOnly {
		defer s.mgr.Watch(func(update manager.Update) {
			if update.Kind == "parked" || update.Kind == "tasks" {
				parkedRevision.Add(1)
			}
		})()
	}
	var lastParked struct {
		taskID   string
		cwd      string
		revision uint64
	}

	writeFrame := func(env StreamEnvelope) error {
		b, err := json.Marshal(env)
		if err != nil {
			return err
		}
		if len(b) > maxPeerStreamFrameBytes {
			// Fallback: trim older timeline items until the frame fits, marking HasOlderHistory.
			if env.Task != nil && len(env.Task.Timeline) > 20 {
				cp := *env.Task
				for len(cp.Timeline) > 20 && len(b) > maxPeerStreamFrameBytes {
					drop := max(1, len(cp.Timeline)/3)
					if len(cp.Timeline)-drop < 20 {
						drop = len(cp.Timeline) - 20
					}
					cp.Timeline = cp.Timeline[drop:]
					cp.HasOlderHistory = true
					env.Task = &cp
					b, err = json.Marshal(env)
					if err != nil {
						return err
					}
				}
			}
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wCtx, wCancel := context.WithTimeout(ctx, 10*time.Second)
		defer wCancel()
		return conn.Write(wCtx, websocket.MessageText, b)
	}

	buildState := func() StreamEnvelope {
		snaps := s.mgr.SortedSnapshots()
		summaries := make([]PeerTaskSummary, 0, len(snaps))
		var bestDefault string
		var selectedFound bool

		selMu.Lock()
		curSel := selectedTaskID
		selMu.Unlock()

		for _, sn := range snaps {
			if sn.Task.Archived || !peerCanAccessTask(p, sn.Task) {
				continue
			}
			needsInput := sn.Task.State == core.StateNeedsInput || sn.PendingInput != nil
			summaries = append(summaries, PeerTaskSummary{
				TaskID:        sn.Task.ID,
				Name:          sn.Task.Name,
				Harness:       sn.Task.ActiveHarness,
				State:         sn.Task.State,
				NeedsInput:    needsInput,
				AttentionNote: sn.Task.AttentionNote,
				Cwd:           sn.Task.Cwd,
				Project:       taskProject(sn.Task.Cwd),
				UpdatedAt:     sn.Task.UpdatedAt,
			})
			if curSel != "" && sn.Task.ID == curSel {
				selectedFound = true
			}
			if bestDefault == "" {
				bestDefault = sn.Task.ID
			} else if needsInput {
				// Prefer a session needing attention if nothing was explicitly selected yet.
				if curSel == "" {
					bestDefault = sn.Task.ID
				}
			}
		}
		if catalogOnly {
			return StreamEnvelope{Type: "state", PeerName: s.peerName, Sessions: summaries}
		}
		if !selectedFound {
			curSel = bestDefault
			selMu.Lock()
			selectedTaskID = curSel
			selMu.Unlock()
		}

		var taskSnap *manager.TaskSnapshot
		var parked *[]core.ParkedItem
		if curSel != "" {
			if sn, ok := s.mgr.Snapshot(curSel); ok && peerCanAccessTask(p, sn.Task) {
				historyMu.Lock()
				limit := historyLimits[curSel]
				historyMu.Unlock()
				if limit <= 0 {
					limit = maxPeerTimelineItems
				}
				trimmed := trimSnapshotForWire(sn, limit)
				taskSnap = &trimmed
				revision := parkedRevision.Load()
				if curSel != lastParked.taskID || sn.Task.Cwd != lastParked.cwd || revision != lastParked.revision {
					items := s.streamParked(p, sn.Task)
					if items == nil {
						items = []core.ParkedItem{}
					}
					parked = &items
					lastParked.taskID, lastParked.cwd, lastParked.revision = curSel, sn.Task.Cwd, revision
				}
			}
		}
		if taskSnap == nil {
			lastParked.taskID = ""
		}
		return StreamEnvelope{
			Type:       "state",
			PeerName:   s.peerName,
			DXHVersion: core.Version,
			Features: []string{
				PeerFeatureModels,
				PeerFeatureFiles,
				PeerFeatureImages,
				PeerFeatureNotes,
				PeerFeatureNoteEdit,
				PeerFeatureQueue,
				PeerFeatureSubagents,
				PeerFeatureHistory,
				PeerFeatureSessionOps,
			},
			SelectedTaskID: curSel,
			Sessions:       summaries,
			Task:           taskSnap,
			Parked:         parked,
		}
	}

	// Push initial state immediately.
	if err := writeFrame(buildState()); err != nil {
		return
	}
	if catalogOnly {
		return
	}

	// Subscribe to Manager updates and coalesce rapid streaming deltas cleanly.
	subCh, unsub := s.mgr.SubscribeUpdates()
	defer unsub()

	pushCh := make(chan struct{}, 1)
	triggerPush := func() {
		select {
		case pushCh <- struct{}{}:
		default:
		}
	}

	go func() {
		defer core.RecoverPanic("peer.stream")
		defer cancel()
		var timer *time.Timer
		var timerC <-chan time.Time
		for {
			select {
			case <-ctx.Done():
				if timer != nil {
					timer.Stop()
				}
				return
			case <-subCh:
				if timer == nil {
					timer = time.NewTimer(peerStreamDebounce)
					timerC = timer.C
				}
			case <-timerC:
				timer = nil
				timerC = nil
				if err := writeFrame(buildState()); err != nil {
					return
				}
			case <-pushCh:
				if timer != nil {
					timer.Stop()
					timer = nil
					timerC = nil
				}
				if err := writeFrame(buildState()); err != nil {
					return
				}
			}
		}
	}()

	// Read client actions until disconnect.
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var act StreamAction
		if err := json.Unmarshal(data, &act); err != nil {
			_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "invalid action JSON"})
			continue
		}
		tid := strings.TrimSpace(act.TaskID)
		if tid == "" {
			selMu.Lock()
			tid = selectedTaskID
			selMu.Unlock()
		}
		switch act.Type {
		case "save_note":
			frame := StreamEnvelope{Type: "action_result", ReplyTo: act.ID}
			sn, ok := s.mgr.SnapshotMeta(tid)
			switch {
			case !ok || sn.Task.Archived || !peerCanAccessTask(p, sn.Task):
				frame.Error = "task is not accessible to this peer"
			case len(act.Text) > maxPeerNoteBytes:
				frame.Error = "note exceeds 32 KiB"
			default:
				note, err := s.mgr.SaveNote(tid, act.Text)
				if err != nil {
					frame.Error = err.Error()
				} else {
					frame.OK = true
					frame.Message = "✎ Saved note: " + note.Title
				}
			}
			_ = writeFrame(frame)
			if frame.OK {
				triggerPush()
			}
		case "send_queued", "remove_queued", "send_prompt_now":
			// Steering or interrupting can take seconds: keep reading meanwhile.
			go func() {
				defer core.RecoverPanic("peer.stream.queue")
				frame := s.queueActionForPeer(p, tid, act)
				_ = writeFrame(frame)
				if frame.OK {
					triggerPush()
				}
			}()
		case "spawn_subagent", "move_queued_subagent":
			go func() {
				defer core.RecoverPanic("peer.stream.subagent")
				frame := s.subagentActionForPeer(p, tid, act)
				_ = writeFrame(frame)
				if frame.OK {
					triggerPush()
				}
			}()
		case "rename_task", "compact_task", "kill_task":
			go func() {
				defer core.RecoverPanic("peer.stream.session_op")
				frame := s.sessionOpForPeer(p, tid, act)
				_ = writeFrame(frame)
				if frame.OK {
					triggerPush()
				}
			}()
		case "load_older_history":
			go func() {
				defer core.RecoverPanic("peer.stream.history")
				frame := s.loadOlderHistoryForPeer(ctx, p, tid, act, &historyMu, historyLimits, historyTouched)
				_ = writeFrame(frame)
				if frame.OK {
					triggerPush()
				}
			}()
		case "trim_timeline":
			if tid != "" {
				historyMu.Lock()
				delete(historyLimits, tid)
				delete(historyTouched, tid)
				historyMu.Unlock()
				if sn, ok := s.mgr.SnapshotMeta(tid); ok && peerCanAccessTask(p, sn.Task) {
					s.mgr.TrimTimelineWindow(tid)
					triggerPush()
				}
			}
		case "sync_history":
			go func() {
				defer core.RecoverPanic("peer.stream.sync_history")
				frame := s.syncHistoryForPeer(ctx, p, tid, act)
				_ = writeFrame(frame)
				if frame.OK {
					triggerPush()
				}
			}()
		case "update_note", "delete_parked":
			frame := s.editParkedForPeer(p, tid, act)
			_ = writeFrame(frame)
			if frame.OK {
				triggerPush()
			}
		case "read_artifact":
			sn, ok := s.mgr.SnapshotMeta(tid)
			if !ok || sn.Task.Archived || !peerCanAccessTask(p, sn.Task) {
				_ = writeFrame(StreamEnvelope{Type: "artifact", SelectedTaskID: tid, ArtifactRef: act.Text, Error: "Session attachment unavailable"})
				continue
			}
			art, err := s.mgr.ReadArtifact(tid, act.Text)
			frame := StreamEnvelope{Type: "artifact", SelectedTaskID: tid, ArtifactRef: act.Text}
			if err != nil {
				frame.Error = "Session attachment unavailable"
			} else {
				frame.Artifact = &art
			}
			if err := writeFrame(frame); err != nil {
				return
			}
		case "select_task":
			if tid != "" {
				sn, ok := s.mgr.Snapshot(tid)
				if !ok || !peerCanAccessTask(p, sn.Task) {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
					continue
				}
				selMu.Lock()
				selectedTaskID = tid
				selMu.Unlock()
				triggerPush()
			}
		case "send_prompt":
			if tid == "" || strings.TrimSpace(act.Text) == "" {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task_id and text required"})
				continue
			}
			sn, ok := s.mgr.Snapshot(tid)
			if !ok || !peerCanAccessTask(p, sn.Task) {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
				continue
			}
			// Enforce peer MaxPermission ceiling: a PermAsk-capped peer cannot drive a PermAuto task.
			if p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot prompt an auto-permission session"})
				continue
			}
			if err := s.mgr.SendPrompt(tid, act.Text); err != nil {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: err.Error()})
			} else {
				triggerPush()
			}
		case "answer_input":
			if tid == "" || act.Decision == nil {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task_id and decision required"})
				continue
			}
			sn, ok := s.mgr.Snapshot(tid)
			if !ok || !peerCanAccessTask(p, sn.Task) {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
				continue
			}
			// A PermAsk-capped peer cannot answer approvals on an auto-permission session or grant allow_always.
			dec := *act.Decision
			if p.MaxPermission == core.PermAsk {
				if sn.Task.PermissionMode == core.PermAuto {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot answer input on an auto-permission session"})
					continue
				}
				if dec.Action == "allow_always" {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot grant allow_always"})
					continue
				}
			}
			if err := s.mgr.RespondInput(tid, dec); err != nil {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: err.Error()})
			} else {
				triggerPush()
			}
		case "cancel":
			if tid != "" {
				sn, ok := s.mgr.Snapshot(tid)
				if !ok || !peerCanAccessTask(p, sn.Task) {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
					continue
				}
				if p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot cancel an auto-permission session"})
					continue
				}
				if err := s.mgr.CancelTurn(tid); err != nil {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: err.Error()})
				} else {
					triggerPush()
				}
			}
		case "set_permission":
			if tid == "" || (act.Mode != core.PermAuto && act.Mode != core.PermAsk) {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "invalid permission mode"})
				continue
			}
			sn, ok := s.mgr.Snapshot(tid)
			if !ok || !peerCanAccessTask(p, sn.Task) {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
				continue
			}
			if p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot modify an auto-permission session"})
				continue
			}
			// Respect receiver's peer ceiling.
			eff := applyReceiverPermissionCeiling(act.Mode, p.MaxPermission, s.mgr.ProviderPermissions(sn.Task.ActiveHarness).DefaultMode)
			if err := s.mgr.SetPermissionMode(tid, eff); err != nil {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: err.Error()})
			} else {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: true, Message: fmt.Sprintf("Permission mode: %s", eff)})
				triggerPush()
			}
		case "set_model":
			if tid == "" {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task_id required"})
				continue
			}
			sn, ok := s.mgr.Snapshot(tid)
			if !ok || !peerCanAccessTask(p, sn.Task) {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "task is not accessible to this peer"})
				continue
			}
			if p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "peer max_permission=ask cannot modify an auto-permission session"})
				continue
			}
			model, effort := strings.TrimSpace(act.Model), strings.TrimSpace(act.Effort)
			// A live switch can wait on the harness for seconds: keep reading (cancel, answers) meanwhile.
			go func() {
				defer core.RecoverPanic("peer.stream.set_model")
				if err := s.mgr.SetTaskModelEffort(tid, model, effort); err != nil {
					_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: err.Error()})
					return
				}
				label := model
				if after, ok := s.mgr.Snapshot(tid); ok {
					label = after.Task.Model
					if after.Task.Effort != "" {
						label += " · " + after.Task.Effort
					}
				}
				if strings.TrimSpace(label) == "" {
					label = "the harness's default"
				}
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: true, Message: "Session model: " + label})
				triggerPush()
			}()
		case "send_prompt_images":
			reply := func(ok bool, errText string) {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: ok, Error: errText, ReplyTo: act.ID})
			}
			if tid == "" {
				reply(false, "task_id required")
				continue
			}
			if len(act.Images) == 0 {
				reply(false, "the prompt's images didn't arrive, so it wasn't sent")
				continue
			}
			sn, ok := s.mgr.Snapshot(tid)
			if !ok || !peerCanAccessTask(p, sn.Task) {
				reply(false, "task is not accessible to this peer")
				continue
			}
			if p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto {
				reply(false, "peer max_permission=ask cannot prompt an auto-permission session")
				continue
			}
			// Saved here under names this host picks; nothing the viewer sends is a path.
			imgs := make([]uploads.Image, len(act.Images))
			for i, im := range act.Images {
				imgs[i] = uploads.Image{Name: im.Name, Data: im.Data}
			}
			atts, err := uploads.Save(imgs, MaxStreamImages, MaxStreamImageBytes)
			if err != nil {
				reply(false, err.Error())
				continue
			}
			if err := s.mgr.SendPromptWithAttachments(tid, act.Text, atts); err != nil {
				for _, a := range atts {
					_ = os.Remove(a.Path)
				}
				reply(false, err.Error())
				continue
			}
			// Said either way, so the viewer knows when to let go of the prompt it kept.
			reply(true, "")
			triggerPush()
		case "list_files":
			sn, ok := s.mgr.SnapshotMeta(tid)
			if tid == "" || !ok || sn.Task.Archived || !peerCanAccessTask(p, sn.Task) {
				_ = writeFrame(StreamEnvelope{Type: "files", SelectedTaskID: tid, Error: "task is not accessible to this peer"})
				continue
			}
			if p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto {
				_ = writeFrame(StreamEnvelope{Type: "files", SelectedTaskID: tid, Error: "peer max_permission=ask cannot prompt an auto-permission session"})
				continue
			}
			if !filesBusy.TryLock() {
				_ = writeFrame(StreamEnvelope{Type: "files", SelectedTaskID: tid, Error: "busy"})
				continue
			}
			// The session's own folder on this host; the viewer names only the session.
			cwd := sn.Task.Cwd
			go func() {
				defer filesBusy.Unlock()
				defer core.RecoverPanic("peer.stream.list_files")
				list := s.listFiles
				if list == nil {
					list = workspace.ListFiles
				}
				_ = writeFrame(StreamEnvelope{Type: "files", SelectedTaskID: tid, Files: capFileList(list(cwd))})
			}()
		case "list_models":
			h := act.Harness
			if h == "" && tid != "" {
				if sn, ok := s.mgr.SnapshotMeta(tid); ok && peerCanAccessTask(p, sn.Task) {
					h = sn.Task.ActiveHarness
				}
			}
			if h != core.HarnessAgy && h != core.HarnessCodex && h != core.HarnessClaude {
				_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: "unknown harness"})
				continue
			}
			go func() {
				defer core.RecoverPanic("peer.stream.list_models")
				mctx, mcancel := context.WithTimeout(ctx, 12*time.Second)
				defer mcancel()
				fetch := s.fetchModels
				if fetch == nil {
					fetch = discover.FetchModels
				}
				pm := fetch(mctx, h)
				pm.Harness = h
				_ = writeFrame(StreamEnvelope{Type: "models", Models: &pm})
			}()
		default:
			_ = writeFrame(StreamEnvelope{Type: "action_result", OK: false, Error: fmt.Sprintf("unknown action %q", act.Type)})
		}
	}
}

// capFileList keeps a list_files answer within workspace.MaxFiles paths and
// maxPeerFilesReplyBytes.
func capFileList(files []string) []string {
	n, size := 0, 0
	for _, f := range files {
		if n >= workspace.MaxFiles || size+len(f)+3 > maxPeerFilesReplyBytes {
			break
		}
		size += len(f) + 3 // quotes and comma in the JSON
		n++
	}
	return files[:n]
}

func trimSnapshotForWire(sn manager.TaskSnapshot, maxItems int) manager.TaskSnapshot {
	if maxItems <= 0 {
		maxItems = maxPeerTimelineItems
	}
	hasOlder := sn.HasOlderHistory
	if len(sn.Timeline) > maxItems {
		sn.Timeline = append([]manager.TimelineItem(nil), sn.Timeline[len(sn.Timeline)-maxItems:]...)
		hasOlder = true
	} else {
		sn.Timeline = append([]manager.TimelineItem(nil), sn.Timeline...)
	}
	for i := range sn.Timeline {
		if len(sn.Timeline[i].Text) > maxPeerItemTextBytes {
			sn.Timeline[i].Text = sn.Timeline[i].Text[:maxPeerItemTextBytes] + "\n…"
		}
	}
	if len(sn.LatestThought) > 4096 {
		sn.LatestThought = sn.LatestThought[:4096] + "…"
	}
	sn.HasOlderHistory = hasOlder
	return sn
}

// StreamClient holds an active live WebSocket connection to a remote peer's /api/peer/ws.
type StreamClient struct {
	peerName string
	conn     *websocket.Conn
	ctx      context.Context
	cancel   context.CancelFunc
	frames   chan StreamEnvelope

	mu     sync.Mutex
	err    error
	closed bool
}

// ErrWindowUnsupported is returned by DialWindow when the remote peer predates /api/peer/window.
var ErrWindowUnsupported = errors.New("peer does not support remote host window protocol")

// ErrWindowUnauthorized is returned by DialWindow when the remote peer rejects credentials (401/403).
var ErrWindowUnauthorized = errors.New("peer rejected authentication (pairing revoked or invalid)")

// DialWindow opens a raw authenticated WebSocket to peer p's /api/peer/window endpoint
// (over direct HTTPS/Tailscale or the relay tunnel), with WebSocket compression enabled.
func (c *Client) DialWindow(ctx context.Context, p store.PeerRecord) (*websocket.Conn, error) {
	base, err := ValidatePeerURL(p.URL)
	if err != nil {
		return nil, err
	}
	var (
		u  *url.URL
		hc = c.http
	)
	if targetID, ok := ParseRelayTargetID(base); ok {
		dialer := c.effectiveRelayDialer()
		if dialer == nil {
			return nil, fmt.Errorf("relay peer %q unavailable — connect to your remote server first", p.Name)
		}
		u = &url.URL{
			Scheme: "ws",
			Host:   "relay.peer",
			Path:   "/api/peer/window",
		}
		hc = &http.Client{
			Transport: &http.Transport{
				DisableKeepAlives: true,
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return dialer(ctx, targetID)
				},
			},
			CheckRedirect: rejectPeerRedirect,
		}
	} else {
		u, err = url.Parse(base)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(u.Scheme, "https") {
			u.Scheme = "wss"
		} else {
			u.Scheme = "ws"
		}
		u.Path = strings.TrimRight(u.Path, "/") + "/api/peer/window"
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, 20*time.Second)
	defer dialCancel()

	hdr := http.Header{}
	if p.OutboundToken != "" {
		hdr.Set("Authorization", "Bearer "+p.OutboundToken)
	}
	conn, resp, err := websocket.Dial(dialCtx, u.String(), &websocket.DialOptions{
		HTTPClient:      hc,
		HTTPHeader:      hdr,
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusNotFound, http.StatusNotImplemented:
				return nil, ErrWindowUnsupported
			case http.StatusUnauthorized, http.StatusForbidden:
				return nil, ErrWindowUnauthorized
			}
		}
		return nil, err
	}
	conn.SetReadLimit(256 << 20)
	return conn, nil
}

// DialStream opens a live /api/peer/ws stream to peer p (optionally pre-selecting initialTaskID).
func (c *Client) DialStream(ctx context.Context, p store.PeerRecord, initialTaskID string) (*StreamClient, error) {
	return c.dialStream(ctx, p, initialTaskID, false)
}

// CatalogSessions reads the same roster as the live view. Older peers send
// their usual first frame, which still contains the roster.
func (c *Client) CatalogSessions(ctx context.Context, p store.PeerRecord) ([]PeerTaskSummary, error) {
	stream, err := c.dialStream(ctx, p, "", true)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	select {
	case frame, ok := <-stream.Frames():
		if ok && frame.Type == "state" {
			return frame.Sessions, nil
		}
		if err := stream.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("host did not send a catalog")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Client) dialStream(ctx context.Context, p store.PeerRecord, initialTaskID string, catalogOnly bool) (*StreamClient, error) {
	base, err := ValidatePeerURL(p.URL)
	if err != nil {
		return nil, err
	}
	var (
		u  *url.URL
		hc = c.http
	)
	if targetID, ok := ParseRelayTargetID(base); ok {
		dialer := c.effectiveRelayDialer()
		if dialer == nil {
			return nil, fmt.Errorf("relay peer %q unavailable — connect to your remote server first", p.Name)
		}
		u = &url.URL{
			Scheme: "ws",
			Host:   "relay.peer",
			Path:   "/api/peer/ws",
		}
		hc = &http.Client{
			Transport: &http.Transport{
				DisableKeepAlives: true,
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return dialer(ctx, targetID)
				},
			},
			CheckRedirect: rejectPeerRedirect,
		}
	} else {
		u, err = url.Parse(base)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(u.Scheme, "https") {
			u.Scheme = "wss"
		} else {
			u.Scheme = "ws"
		}
		u.Path = strings.TrimRight(u.Path, "/") + "/api/peer/ws"
	}
	q := u.Query()
	if id := strings.TrimSpace(initialTaskID); id != "" {
		q.Set("task_id", id)
	}
	if catalogOnly {
		q.Set("catalog_only", "1")
	}
	u.RawQuery = q.Encode()

	dialCtx, dialCancel := context.WithTimeout(ctx, 20*time.Second)
	defer dialCancel()

	hdr := http.Header{}
	if p.OutboundToken != "" {
		hdr.Set("Authorization", "Bearer "+p.OutboundToken)
	}
	conn, _, err := websocket.Dial(dialCtx, u.String(), &websocket.DialOptions{
		HTTPClient: hc,
		HTTPHeader: hdr,
	})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(maxPeerStreamFrameBytes)

	sCtx, sCancel := context.WithCancel(context.Background())
	sc := &StreamClient{
		peerName: p.Name,
		conn:     conn,
		ctx:      sCtx,
		cancel:   sCancel,
		frames:   make(chan StreamEnvelope, 32),
	}

	go sc.readLoop()
	return sc, nil
}

func (sc *StreamClient) readLoop() {
	defer close(sc.frames)
	for {
		_, data, err := sc.conn.Read(sc.ctx)
		if err != nil {
			sc.mu.Lock()
			if !sc.closed {
				sc.err = err
			}
			sc.mu.Unlock()
			return
		}
		var env StreamEnvelope
		if err := json.Unmarshal(data, &env); err != nil {
			continue
		}
		select {
		case sc.frames <- env:
		case <-sc.ctx.Done():
			return
		}
	}
}

func (sc *StreamClient) PeerName() string              { return sc.peerName }
func (sc *StreamClient) Frames() <-chan StreamEnvelope { return sc.frames }

func (sc *StreamClient) Err() error {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.err
}

func (sc *StreamClient) Send(act StreamAction) error {
	b, err := json.Marshal(act)
	if err != nil {
		return err
	}
	// A prompt with images can be megabytes, over a relay: allow it time at 64 KiB/s.
	ctx, cancel := context.WithTimeout(sc.ctx, 10*time.Second+time.Duration(len(b)>>16)*time.Second)
	defer cancel()
	return sc.conn.Write(ctx, websocket.MessageText, b)
}

func (sc *StreamClient) Close() error {
	sc.mu.Lock()
	if sc.closed {
		sc.mu.Unlock()
		return nil
	}
	sc.closed = true
	sc.mu.Unlock()
	sc.cancel()
	if sc.conn != nil {
		return sc.conn.Close(websocket.StatusNormalClosure, "client closed")
	}
	return nil
}

var _ = errors.New
