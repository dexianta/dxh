package remote

import (
	"fmt"
	"strings"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

type remoteHQState struct {
	topics     []core.HQTopic
	hasHistory bool
}

const freshThreadMessage = "Fresh thread ready"

var remoteHQErrorCopy = strings.NewReplacer("HQ topic slug", "topic slug")

func (a *Agent) hqProjectRootForCwd(cwd string) string {
	if a.isWorkMode() && a.cfg.WorkProjectsRoot != "" {
		if valid, _, err := a.resolveWorkProjectCwd(cwd, false); err == nil && valid != "" {
			return valid
		}
	}
	return hq.ProjectRoot(cwd)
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
	projectRoot := a.hqProjectRootForCwd(snap.Task.Cwd)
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
	taskID := strings.TrimSpace(msg.TaskID)
	snap, ok := a.mgr.SnapshotMeta(taskID)
	if !ok || snap.Task.Archived {
		return out, fmt.Errorf("thread unavailable")
	}
	action := msg.Action
	if action == "clear" && strings.TrimSpace(msg.Text) == "--fresh" {
		action = "clear_fresh"
	}
	if (action == "clear" || action == "clear_fresh") && snap.Task.ParentTaskID != "" {
		return out, fmt.Errorf("clear from the top-level thread")
	}
	snaps := a.mgr.SortedSnapshots()
	parents := manager.SubagentParents(snaps)
	root := hq.ThreadRoot(taskID, snaps, parents)
	rootSnap, ok := a.mgr.SnapshotMeta(root)
	if !ok || rootSnap.Task.Archived {
		return out, fmt.Errorf("main thread unavailable")
	}
	projectRoot := a.hqProjectRootForCwd(rootSnap.Task.Cwd)
	out.TaskID = root
	switch action {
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
	case "topic_add":
		active := core.HQTopicActive
		patch := core.HQTopicPatch{ProjectRoot: projectRoot, Slug: msg.TopicSlug, Status: &active, LinkTaskIDs: []string{taskID}}
		if title := strings.TrimSpace(msg.Title); title != "" {
			patch.Title = &title
		}
		if _, err := a.mgr.UpsertHQTopic(patch); err != nil {
			return out, err
		}
		out = a.hqThreadResult(root)
		out.Message = "Topic linked to this thread"
	case "topic_auto":
		sub := strings.ToLower(strings.TrimSpace(msg.Text))
		if sub == "" {
			sub = "status"
		}
		switch sub {
		case "status":
			state := "on"
			if !a.mgr.TopicMonitorEnabled() {
				state = "off"
			}
			out = a.hqThreadResult(root)
			out.Message = fmt.Sprintf("Background Topic Monitor: %s (%s)", state, a.mgr.TopicMonitorProvider())
		case "on", "off":
			if err := a.mgr.SaveSetting(manager.TopicsAutoMonitorSetting, sub); err != nil {
				return out, err
			}
			out = a.hqThreadResult(root)
			out.Message = "Background Topic Monitor turned " + sub
		case "now", "run", "refresh":
			n, err := a.mgr.RefreshHQTopics(projectRoot)
			if err != nil {
				return out, err
			}
			out = a.hqThreadResult(root)
			if n == 0 {
				out.Message = "Topics up to date"
			} else if n == 1 {
				out.Message = "Updated 1 project topic"
			} else {
				out.Message = fmt.Sprintf("Updated %d project topics", n)
			}
		default:
			return out, fmt.Errorf("use /topics auto on, off, or now")
		}
	case "clear":
		snap, ok := a.mgr.Snapshot(root)
		if !ok {
			return out, fmt.Errorf("main thread unavailable")
		}
		workers := hq.ChildWorkers(root, snaps, parents)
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
