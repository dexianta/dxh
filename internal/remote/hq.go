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

const (
	openMainThreadMessage = "Open a thread with Topics & sub-agents enabled first"
	freshThreadMessage    = "Fresh thread ready · Topic index loaded"
)

// The shared HQ package also serves clients with their own UI copy.
var remoteHQErrorCopy = strings.NewReplacer(
	"open HQ first", openMainThreadMessage,
	"this session is already an agent under an HQ; promote a top-level session instead", "This session is already a sub-agent. Enable Topics & sub-agents from a main thread.",
	"HQ folder unavailable", "Project folder unavailable",
	"install agy, codex or claude to use HQ", "Install agy, codex or claude to use topics and sub-agents",
	"create fresh HQ:", "Could not start a fresh thread:",
	"create HQ:", "Could not create the thread:",
	"created a session but could not save HQ:", "Could not enable topics and sub-agents for the new thread:",
	"finish the current HQ turn", "Finish the current turn in Main",
	"during HQ clear", "while clearing the view",
	"HQ changed during clear", "Main changed while clearing the view",
	"could not save HQ ledger", "Could not save topic history",
	"could not save HQ history", "Could not save thread history",
	"replacement HQ", "replacement thread",
	"HQ topic slug", "topic slug",
)

func remoteHQDisplayName(name, cwd string) string {
	name = hq.DisplayName(name, cwd)
	if folder, ok := strings.CutPrefix(name, "HQ · "); ok && (folder == filepath.Base(cwd) || folder == filepath.Base(hq.ProjectRoot(cwd))) {
		return "Main · " + folder
	}
	return name
}

func remoteHQHistoryLabel(name string) string {
	if name == "HQ" || name == "Coordinator" {
		return "Main"
	}
	return name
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
		out.Message = "Topics & sub-agents enabled"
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
				return out, fmt.Errorf("could not create the project folder: %w", err)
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
		return out, fmt.Errorf("%s", openMainThreadMessage)
	}
	rootSnap, ok := a.mgr.SnapshotMeta(root)
	if !ok || rootSnap.Task.Archived {
		return out, fmt.Errorf("Main thread unavailable")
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
		for i := range out.HQHits {
			for j := range out.HQHits[i].Entries {
				entry := &out.HQHits[i].Entries[j]
				if entry.Kind == "clear" {
					entry.Actor = remoteHQHistoryLabel(entry.Actor)
				}
			}
		}
		records, err := hq.History(a.mgr, root)
		if err != nil {
			out.Message = "Could not load earlier thread summaries"
			return out, nil
		}
		for i := range records {
			records[i].Name = remoteHQHistoryLabel(records[i].Name)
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
		out.Message = freshThreadMessage
	case "topic_status":
		status, ok := core.ParseHQTopicStatus(msg.TopicStatus)
		if !ok {
			return out, fmt.Errorf("Invalid topic status")
		}
		if _, err := a.mgr.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: projectRoot, Slug: msg.TopicSlug, Status: &status}); err != nil {
			return out, err
		}
		out = a.hqThreadResult(root)
		out.Message = "Topic status updated"
	case "clear":
		snap, ok := a.mgr.Snapshot(root)
		if !ok {
			return out, fmt.Errorf("Main thread unavailable")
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
		return out, fmt.Errorf("Unknown topics and sub-agents action")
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
