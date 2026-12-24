package remote

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

// Only expose the active coordinator tree. A paired client cannot supply
// arbitrary setting keys or choose which transcripts are saved.
func (a *Agent) hqAction(msg ClientEnvelope) (ClientEnvelope, error) {
	var out ClientEnvelope
	if msg.Action == "open" {
		dir := core.ExpandHome(strings.TrimSpace(msg.Cwd))
		if dir == "" {
			dir = a.cfg.DefaultCwd
		}
		if !filepath.IsAbs(dir) {
			return out, fmt.Errorf("choose a project folder on this host")
		}
		id, err := hq.Open(a.mgr, filepath.Clean(dir), func() []core.Harness {
			return discover.InstalledHarnesses([]core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude})
		})
		out.TaskID = id
		return out, err
	}
	snaps := a.mgr.SortedSnapshots()
	roots := hq.Roots(a.mgr.SettingKeysWithPrefix(hq.RootPrefix), snaps, nil)
	root := roots[msg.TaskID]
	if root == "" || root != msg.TaskID {
		return out, fmt.Errorf("open an HQ coordinator first")
	}
	out.TaskID = root
	switch msg.Action {
	case "history":
		records, err := hq.History(a.mgr, root)
		if err != nil {
			return out, fmt.Errorf("could not load HQ history")
		}
		hits := hq.Search(records, msg.Text)
		// Limit each answer well below the relay budget. Search covers all records.
		if len(hits) > 100 {
			out.Message = "Showing newest 100 matches"
			hits = hits[:100]
		}
		out.HQHistory = hits
	case "clear":
		snap, ok := a.mgr.Snapshot(root)
		if !ok {
			return out, fmt.Errorf("HQ unavailable")
		}
		var workers []manager.TaskSnapshot
		for _, s := range snaps {
			if s.Task.ID != root && roots[s.Task.ID] == root {
				workers = append(workers, s)
			}
		}
		hidden, err := hq.Clear(a.mgr, snap, workers, msg.HQCleared)
		if err != nil {
			return out, err
		}
		out.HQCleared = hidden
		if len(hidden) == 0 {
			out.Message = "No completed work to clear"
		}
	default:
		return out, fmt.Errorf("unknown HQ action")
	}
	return out, nil
}
