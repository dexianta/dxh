package remote

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

type remoteHQState struct {
	topics     []core.HQTopic
	hasHistory bool
}

func (a *Agent) readHQState(root string) remoteHQState {
	snap, ok := a.mgr.SnapshotMeta(root)
	if !ok {
		return remoteHQState{}
	}
	projectRoot := hq.ProjectRoot(snap.Task.Cwd)
	topics := a.mgr.ListHQTopics(projectRoot)
	for _, topic := range topics {
		if topic.EntryCount > 0 {
			return remoteHQState{topics: topics, hasHistory: true}
		}
	}
	return remoteHQState{
		topics: topics, hasHistory: hq.HasHistory(a.mgr, root) || len(a.mgr.ListHQEntries(projectRoot, "", 1)) > 0,
	}
}

func (a *Agent) hqAction(msg ClientEnvelope) (ClientEnvelope, error) {
	var out ClientEnvelope
	if msg.Action == "promote" {
		if err := hq.Promote(a.mgr, msg.TaskID); err != nil {
			return out, err
		}
		out = a.hqThreadResult(msg.TaskID)
		out.Message = "HQ enabled for this thread"
		return out, nil
	}
	if msg.Action == "create" || (msg.Action == "open" && (msg.Cwd != "" || msg.TaskID == "")) {
		dir := core.ExpandHome(strings.TrimSpace(msg.Cwd))
		if dir == "" {
			dir = a.cfg.DefaultCwd
		}
		if !filepath.IsAbs(dir) {
			return out, fmt.Errorf("choose a project folder on this host")
		}
		dir = filepath.Clean(dir)
		if msg.Create {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return out, fmt.Errorf("create HQ folder: %w", err)
			}
		}
		installed := func() []core.Harness {
			return discover.InstalledHarnesses([]core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude})
		}
		var id string
		var err error
		if msg.Action == "create" {
			id, err = hq.Create(a.mgr, dir, strings.TrimSpace(msg.Text), installed)
		} else {
			id, err = hq.Open(a.mgr, dir, installed)
		}
		if err != nil {
			return out, err
		}
		out = a.hqThreadResult(id)
		a.unarchiveHQFolder(out.Cwd)
		return out, nil
	}
	// Resolve the requested HQ thread before reading history or saving cutoffs.
	root := msg.TaskID
	if !hq.IsRoot(a.mgr, root) {
		return out, fmt.Errorf("open HQ first")
	}
	rootSnap, ok := a.mgr.SnapshotMeta(root)
	if !ok || rootSnap.Task.Archived {
		return out, fmt.Errorf("HQ unavailable")
	}
	projectRoot := hq.ProjectRoot(rootSnap.Task.Cwd)
	out.TaskID = root
	action := msg.Action
	if action == "clear" && strings.TrimSpace(msg.Text) == "--fresh" {
		action = "clear_fresh"
	}
	switch action {
	case "open":
		out = a.hqThreadResult(root)
		a.unarchiveHQFolder(projectRoot)
	case "history":
		if query := strings.TrimSpace(msg.Text); query != "" {
			out.HQHits = a.mgr.SearchHQ(projectRoot, query, 100)
		} else {
			for _, topic := range a.mgr.ListHQTopics(projectRoot) {
				out.HQHits = append(out.HQHits, core.HQSearchHit{
					Topic: topic, Entries: a.mgr.ListHQEntries(projectRoot, topic.Slug, 10),
				})
			}
			if entries := a.mgr.ListHQEntries(projectRoot, "", 50); len(entries) > 0 {
				out.HQHits = append(out.HQHits, core.HQSearchHit{
					Topic: core.HQTopic{ProjectRoot: projectRoot, Title: "General"}, Entries: entries,
				})
			}
		}
		records, err := hq.History(a.mgr, root)
		if err != nil {
			out.Message = "Could not load earlier HQ summaries"
			return out, nil
		}
		for i := range records {
			// The first history format stored the generated HQ label as a title.
			if records[i].Name == "Coordinator" {
				records[i].Name = "HQ"
			}
		}
		hits := hq.Search(records, msg.Text)
		// Search covers all records, and the reply includes the newest matches.
		if len(hits) > 100 {
			out.Message = "Showing newest 100 matches"
			hits = hits[:100]
		}
		out.HQHistory = hits
	case "clear_fresh":
		id, err := hq.ClearFresh(a.mgr, root, nil, msg.HQCleared)
		if err != nil {
			return out, err
		}
		out = a.hqThreadResult(id)
	case "topic_status":
		status, ok := core.ParseHQTopicStatus(msg.TopicStatus)
		if !ok {
			return out, fmt.Errorf("invalid HQ topic status")
		}
		if _, err := a.mgr.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: projectRoot, Slug: msg.TopicSlug, Status: &status}); err != nil {
			return out, err
		}
		out = a.hqThreadResult(root)
		out.Message = "Topic status updated"
	case "clear":
		snap, ok := a.mgr.Snapshot(root)
		if !ok {
			return out, fmt.Errorf("HQ unavailable")
		}
		snaps := a.mgr.SortedSnapshots()
		roots := hq.Roots(hq.RootKeys(a.mgr), snaps, nil)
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

func (a *Agent) hqThreadResult(id string) ClientEnvelope {
	result := ClientEnvelope{TaskID: id, HQRoot: id}
	if snap, ok := a.mgr.SnapshotMeta(id); ok {
		result.Cwd = hq.ProjectRoot(snap.Task.Cwd)
		state := a.readHQState(id)
		result.HQTopics, result.HQHasHistory = state.topics, state.hasHistory
	}
	return result
}

func (a *Agent) unarchiveHQFolder(projectRoot string) {
	a.folderArchiveMu.Lock()
	defer a.folderArchiveMu.Unlock()
	if _, archived := a.mgr.ArchivedFolders()[projectRoot]; archived {
		a.mgr.ToggleFolderArchive(projectRoot)
	}
}
