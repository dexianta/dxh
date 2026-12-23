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
	folder := filepath.Clean(task.Cwd)
	var items []core.ParkedItem
	size := 0
	for _, item := range s.mgr.ListParked() {
		if filepath.Clean(item.Cwd) != folder || item.SourceTaskID == "" {
			continue
		}
		source, ok := s.mgr.SnapshotMeta(item.SourceTaskID)
		if !ok || !peerCanAccessTask(p, source.Task) {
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
