package peer

import (
	"encoding/json"
	"path/filepath"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

const (
	maxPeerNoteBytes   = 32 << 10
	maxPeerParkedBytes = 256 << 10
)

// streamParked exposes items linked to accessible sessions in the selected folder.
// The peer never receives the paths to the host's private note storage.
func (s *Server) streamParked(p store.PeerRecord, task core.Task) []core.ParkedItem {
	if task.Cwd == "" {
		return nil
	}
	var items []core.ParkedItem
	size := 0
	for _, item := range s.mgr.ListParked() {
		if !s.peerSeesParked(p, task, item) {
			continue
		}
		item.FilePath = ""
		item.SourceNativeID = ""
		encoded, err := json.Marshal(item)
		if err != nil || size+len(encoded)+1 > maxPeerParkedBytes {
			continue
		}
		size += len(encoded) + 1
		items = append(items, item)
	}
	return items
}

// peerSeesParked: item is in task's folder and linked to a session p may access, the rule
// streamParked shares items by and the edits below are held to.
func (s *Server) peerSeesParked(p store.PeerRecord, task core.Task, item core.ParkedItem) bool {
	if task.Cwd == "" || item.SourceTaskID == "" || filepath.Clean(item.Cwd) != filepath.Clean(task.Cwd) {
		return false
	}
	source, ok := s.mgr.SnapshotMeta(item.SourceTaskID)
	return ok && peerCanAccessTask(p, source.Task)
}

// editParkedForPeer runs update_note or delete_parked against the selected session tid,
// for a note or parked discussion the peer is shown there.
func (s *Server) editParkedForPeer(p store.PeerRecord, tid string, act StreamAction) StreamEnvelope {
	frame := StreamEnvelope{Type: "action_result", ReplyTo: act.ID}
	sn, ok := s.mgr.SnapshotMeta(tid)
	if !ok || sn.Task.Archived || !peerCanAccessTask(p, sn.Task) {
		frame.Error = "task is not accessible to this peer"
		return frame
	}
	var item core.ParkedItem
	found := false
	for _, it := range s.mgr.ListParked() {
		if it.ID == act.NoteID && act.NoteID != "" {
			item, found = it, true
			break
		}
	}
	if !found || !s.peerSeesParked(p, sn.Task, item) {
		frame.Error = "note not found"
		return frame
	}
	switch act.Type {
	case "update_note":
		switch {
		case item.Kind != "note":
			frame.Error = "only notes can be edited"
		case len(act.Text) > maxPeerNoteBytes:
			frame.Error = "note exceeds 32 KiB"
		default:
			note, err := s.mgr.UpdateNote(item.ID, act.Text)
			switch {
			case note.ID == "":
				frame.Error = err.Error()
			case err != nil: // saved, but the host's Markdown copy is stale
				frame.OK, frame.Message = true, "✎ Updated note: "+note.Title+" ("+err.Error()+")"
			default:
				frame.OK, frame.Message = true, "✎ Updated note: "+note.Title
			}
		}
	case "delete_parked":
		if err := s.mgr.DeleteParked(item.ID); err != nil {
			frame.Error = err.Error()
		} else {
			frame.OK, frame.Message = true, "Removed "+item.Title
		}
	}
	return frame
}
