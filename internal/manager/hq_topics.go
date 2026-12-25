package manager

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

const UpdateHQTopics = "hq_topics"

// HQProjectRoot resolves the project directory used by the shared HQ ledger.
func HQProjectRoot(dir string) string {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "." {
		return clean
	}
	root := ResolveProjectRootForCwd(clean)
	if root != "" && root != CatalogTabRemoteForks {
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			return filepath.Clean(root)
		}
	}
	return clean
}

func (m *Manager) ListHQTopics(projectRoot string) []core.HQTopic {
	topics, _ := m.store.ListHQTopics(projectRoot)
	return topics
}

func (m *Manager) GetHQTopic(projectRoot, slug string) (core.HQTopic, []core.HQTopicEntry, bool) {
	topic, entries, ok, err := m.store.GetHQTopic(projectRoot, core.NormalizeHQTopicSlug(slug))
	return topic, entries, ok && err == nil
}

func newHQTopic(projectRoot, slug string) core.HQTopic {
	title := strings.ReplaceAll(slug, "-", " ")
	first, size := utf8.DecodeRuneInString(title)
	return core.HQTopic{
		ProjectRoot: projectRoot, Slug: slug, Title: string(unicode.ToUpper(first)) + title[size:],
		Status: core.HQTopicActive,
	}
}

func (m *Manager) UpsertHQTopic(patch core.HQTopicPatch) (core.HQTopic, error) {
	m.hqTopicsMu.Lock()
	topic, err := m.upsertHQTopic(patch)
	m.hqTopicsMu.Unlock()
	if err == nil {
		m.notify("", UpdateHQTopics)
	}
	return topic, err
}

func (m *Manager) upsertHQTopic(patch core.HQTopicPatch) (core.HQTopic, error) {
	root, slug := strings.TrimSpace(patch.ProjectRoot), core.NormalizeHQTopicSlug(patch.Slug)
	if root == "" || slug == "" {
		return core.HQTopic{}, fmt.Errorf("project root and HQ topic slug are required")
	}
	topic, exists, err := m.store.HQTopic(root, slug)
	if err != nil {
		return topic, err
	}
	if !exists {
		topic = newHQTopic(root, slug)
	}
	if patch.Title != nil {
		topic.Title = strings.TrimSpace(*patch.Title)
	}
	if patch.Status != nil {
		status, ok := core.ParseHQTopicStatus(string(*patch.Status))
		if !ok {
			return topic, fmt.Errorf("invalid HQ topic status %q", *patch.Status)
		}
		topic.Status = status
	}
	if patch.Summary != nil {
		topic.Summary = strings.TrimSpace(*patch.Summary)
	}
	if patch.NextStep != nil {
		topic.NextStep = strings.TrimSpace(*patch.NextStep)
	}
	topic.Decisions = patchHQList(topic.Decisions, patch.AddDecisions, patch.SetDecisions, patch.ReplaceDecisions)
	topic.OpenQuestions = patchHQList(topic.OpenQuestions, patch.AddQuestions, patch.SetQuestions, patch.ReplaceQuestions)
	topic.Refs = patchHQList(topic.Refs, patch.AddRefs, patch.SetRefs, patch.ReplaceRefs)
	topic.Keywords = patchHQList(topic.Keywords, patch.AddKeywords, patch.SetKeywords, patch.ReplaceKeywords)
	topic.TaskIDs = patchHQList(topic.TaskIDs, patch.LinkTaskIDs, nil, false)
	topic.UpdatedAt = time.Now().UTC()
	if err := m.store.UpsertHQTopic(topic); err != nil {
		return topic, err
	}
	topic, _, err = m.store.HQTopic(root, slug)
	return topic, err
}

func patchHQList(old, add, set []string, replace bool) []string {
	if replace {
		old = set
	}
	out := make([]string, 0, len(old)+len(add))
	seen := make(map[string]bool, cap(out))
	for _, values := range [][]string{old, add} {
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value != "" && !seen[value] {
				seen[value] = true
				out = append(out, value)
			}
		}
	}
	return out
}

func (m *Manager) DeleteHQTopic(projectRoot, slug string) error {
	slug = core.NormalizeHQTopicSlug(slug)
	if projectRoot == "" || slug == "" {
		return fmt.Errorf("project root and HQ topic slug are required")
	}
	m.hqTopicsMu.Lock()
	err := m.store.DeleteHQTopic(projectRoot, slug)
	m.hqTopicsMu.Unlock()
	if err == nil {
		m.notify("", UpdateHQTopics)
	}
	return err
}

func (m *Manager) LinkTaskToHQTopic(projectRoot, slug, taskID string) error {
	slug, taskID = core.NormalizeHQTopicSlug(slug), strings.TrimSpace(taskID)
	if projectRoot == "" || slug == "" || taskID == "" {
		return fmt.Errorf("project root, HQ topic slug, and task ID are required")
	}
	m.hqTopicsMu.Lock()
	err := m.store.LinkHQTopicTask(projectRoot, slug, taskID)
	m.hqTopicsMu.Unlock()
	if err == nil {
		m.notify("", UpdateHQTopics)
	}
	return err
}

func (m *Manager) HQTopicForTask(taskID string) (projectRoot, slug string, ok bool) {
	projectRoot, slug, ok, err := m.store.HQTopicForTask(taskID)
	return projectRoot, slug, ok && err == nil
}

func (m *Manager) AddHQEntry(e core.HQTopicEntry) (core.HQTopicEntry, error) {
	e.ProjectRoot = strings.TrimSpace(e.ProjectRoot)
	e.Summary = strings.TrimSpace(e.Summary)
	slug := core.NormalizeHQTopicSlug(e.TopicSlug)
	if e.TopicSlug != "" && slug == "" {
		return e, fmt.Errorf("invalid HQ topic slug %q", e.TopicSlug)
	}
	e.TopicSlug = slug
	e.Kind = strings.ToLower(strings.TrimSpace(e.Kind))
	if e.Kind == "" {
		e.Kind = "note"
	}
	switch e.Kind {
	case "milestone", "decision", "handoff", "clear", "note", "worker":
	default:
		return e, fmt.Errorf("invalid HQ entry kind %q", e.Kind)
	}
	if e.ProjectRoot == "" || e.Summary == "" {
		return e, fmt.Errorf("project root and entry summary are required")
	}
	entry, err := m.store.AddHQEntry(e)
	if err == nil {
		m.notify("", UpdateHQTopics)
	}
	return entry, err
}

func (m *Manager) ListHQEntries(projectRoot, topicSlug string, limit int) []core.HQTopicEntry {
	slug := core.NormalizeHQTopicSlug(topicSlug)
	if slug == "" && topicSlug != "" {
		return nil
	}
	entries, _ := m.store.ListHQEntries(projectRoot, slug, limit)
	return entries
}

func (m *Manager) SearchHQ(projectRoot, query string, limit int) []core.HQSearchHit {
	hits, _ := m.store.SearchHQ(projectRoot, query, limit)
	return hits
}

func (m *Manager) BuildHQIndex(projectRoot string) string {
	return m.BuildHQIndexForRoot(projectRoot, "")
}

func (m *Manager) BuildHQIndexForRoot(projectRoot, rootID string) string {
	return m.buildHQIndex(projectRoot, rootID, m.SortedSnapshots)
}

func (m *Manager) buildHQIndex(projectRoot, rootID string, snapshots func() []TaskSnapshot) string {
	topics := m.ListHQTopics(projectRoot)
	if len(topics) == 0 {
		return ""
	}
	live := make(map[string]TaskSnapshot)
	snaps := snapshots()
	for _, s := range snaps {
		if !s.Task.Archived {
			live[s.Task.ID] = s
		}
	}
	var parents map[string]SubagentParent
	if rootID != "" {
		parents = SubagentParents(snaps)
	}
	otherHQ := make(map[string]bool)

	const maxLines = 60
	lines := []string{"HQ Topic Index"}
	var done []core.HQTopic
	var omitted int
	for _, t := range topics {
		if t.Status == core.HQTopicDone {
			done = append(done, t)
			continue
		}
		if len(lines) >= maxLines-3 {
			omitted++
			continue
		}
		line := hqTopicLine(t)
		if t.Summary != "" {
			line += " | " + core.OneLine(t.Summary, 110)
		}
		if t.NextStep != "" {
			line += " | next: " + core.OneLine(t.NextStep, 110)
		}
		var workers []string
		for _, id := range t.TaskIDs {
			if s, ok := live[id]; ok {
				state := s.Task.State
				if s.NeedsReply || s.PendingInput != nil {
					state = core.StateNeedsInput
				} else if s.RunningSubagents > 0 || len(s.BgTasks) > 0 {
					state = core.StateRunning
				}
				label := string(state)
				if owner := parents[id].RootID; owner != "" && owner != rootID {
					other, checked := otherHQ[owner]
					if !checked {
						_, active := live[owner]
						other = active && m.isHQRoot(owner)
						otherHQ[owner] = other
					}
					if other {
						label += ", other HQ"
					}
				}
				workers = append(workers, core.OneLine(s.Task.Name, 28)+" ("+label+")")
			}
		}
		if len(workers) > 0 {
			line += " | workers: " + core.OneLine(strings.Join(workers, ", "), 140)
		}
		lines = append(lines, line)
	}
	if omitted > 0 {
		lines = append(lines, fmt.Sprintf("%d more open topics. Run dxh hq topics to list them.", omitted))
	}
	for _, t := range done[:min(10, len(done), maxLines-2-len(lines))] {
		lines = append(lines, hqTopicLine(t))
	}
	lines = append(lines, fmt.Sprintf("Done (archived topics): %d", len(done)),
		"Run dxh hq search <query> to find older work.")
	return strings.Join(lines, "\n")
}

func hqTopicLine(t core.HQTopic) string {
	return fmt.Sprintf("- [%s] %s — %s", t.Status, t.Slug, core.OneLine(t.Title, 75))
}

func (m *Manager) isHQRoot(id string) bool {
	return m.Setting(core.HQRetiredPrefix+id) == "" &&
		(m.Setting(core.HQRootPrefix+id) != "" || m.Setting(core.LegacyHQRootPrefix+id) != "")
}

func (m *Manager) firstHQPromptLocked(mt *managedTask, text string) string {
	id := mt.task.ID
	key := core.HQNeedsPromptPrefix + id
	needsPrompt := m.Setting(key) != ""
	// Existing HQs may predate the activation marker. Linked workers do not count as HQ turns.
	firstTurn := mt.liveAdapter == nil && mt.nativeID == "" && mt.task.State == core.StateIdle &&
		!mt.hasOlderHistoryLocked() && countConversationTurns(mt.timeline) == 0

	// Older clients can send their own prefix. Build the index here with the receiving HQ's
	// identity, and discard stale copies from clients that still thought the HQ was empty.
	const end = "</ADDITIONAL_METADATA>"
	instructions := strings.TrimSuffix(core.HQInstructions, end+"\n\n")
	rest, supplied := strings.CutPrefix(text, instructions)
	if (!needsPrompt && !firstTurn && !supplied) || !m.isHQRoot(id) {
		return text
	}
	if supplied && (strings.HasPrefix(rest, end) || strings.HasPrefix(rest, "<HQ_TOPIC_INDEX>\n")) {
		if _, body, ok := strings.Cut(rest, end); ok {
			text = strings.TrimPrefix(body, "\n\n")
		}
	}

	if !needsPrompt && !firstTurn {
		return text
	}
	if needsPrompt && m.SaveSetting(key, "") != nil {
		return text
	}
	index := m.buildHQIndex(HQProjectRoot(mt.task.Cwd), id, m.sortedSnapshotsLocked)
	if index == "" {
		index = "HQ Topic Index\nNo topics yet."
	}
	return core.HQPromptPrefix(index) + text
}

func (m *Manager) ReparentTask(taskID, newParentTaskID string) error {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("task %q not found", taskID)
	}
	seen := map[string]bool{taskID: true}
	for id := newParentTaskID; id != ""; {
		if seen[id] {
			m.mu.Unlock()
			return fmt.Errorf("reparenting task %q would create a cycle", taskID)
		}
		seen[id] = true
		parent := m.tasks[id]
		if parent == nil {
			if id == newParentTaskID {
				m.mu.Unlock()
				return fmt.Errorf("parent task %q not found", id)
			}
			break
		}
		id = parent.task.ParentTaskID
	}
	oldParentID := mt.task.ParentTaskID
	if oldParentID == newParentTaskID {
		m.mu.Unlock()
		return nil
	}
	task := mt.task
	task.ParentTaskID = newParentTaskID
	if err := m.store.UpdateTask(task); err != nil {
		m.mu.Unlock()
		return err
	}
	mt.task = task
	m.linkParent(taskID, newParentTaskID)
	m.mu.Unlock()

	m.notify(taskID, "tasks")
	if oldParentID != "" {
		m.notify(oldParentID, "tasks")
	}
	return nil
}

// ArchivedTaskSnapshot replays the saved transcript of an archived task by exact ID.
func (m *Manager) ArchivedTaskSnapshot(taskID string) (TaskSnapshot, bool) {
	t, err := m.store.GetTask(taskID)
	if err != nil || t == nil || !t.Archived {
		return TaskSnapshot{}, false
	}
	events, err := m.store.ListEvents(taskID, 0)
	if err != nil {
		return TaskSnapshot{}, false
	}
	mt := managedTask{task: *t, streamTextIdx: -1, streamThinkIdx: -1, toolIndex: make(map[string]int)}
	mt.replayEventsLocked(events)
	return TaskSnapshot{Task: *t, Timeline: mt.timeline}, true
}

// HQTurnComplete reports whether this session's own work is clearable,
// independently of DXH workers linked under it.
func (s TaskSnapshot) HQTurnComplete() bool {
	if s.Task.Archived || s.Task.State != core.StateIdle || s.NeedsReply || s.PendingInput != nil ||
		len(s.BgTasks) > 0 || len(s.QueuedPrompts) > 0 {
		return false
	}
	// The catalog hides the reply indicator while a linked worker is running.
	if s.RunningSubagents > 0 && discover.DetectNeedsReply(s.LastAssistant) {
		return false
	}
	for _, sub := range s.Subagents {
		if sub.Status == "running" || sub.Status == "in_progress" {
			return false
		}
	}
	return true
}

// ArchiveHQTask archives a completed session only if its captured transcript
// and work state are still current.
func (m *Manager) ArchiveHQTask(taskID string, timelineRev uint64, root bool) (bool, error) {
	return m.killTask(taskID, m.allowHQArchive(taskID, timelineRev, root))
}

// ArchiveHQRoot transfers pending replies at the same point the old root is archived.
func (m *Manager) ArchiveHQRoot(taskID, newRootID string, timelineRev uint64) (bool, error) {
	// A selected outbox delivery must finish dispatching before we change its destination.
	m.outboxMu.Lock()
	defer m.outboxMu.Unlock()
	return m.killTaskReplacing(taskID, m.allowHQArchive(taskID, timelineRev, true), newRootID)
}

func (m *Manager) allowHQArchive(taskID string, timelineRev uint64, root bool) func(*managedTask) bool {
	return func(mt *managedTask) bool {
		byParent := m.childrenByParentLocked()
		if len(byParent[taskID]) > 0 {
			return false
		}
		s := m.snapshotOfLocked(mt, false, byParent)
		return s.TimelineRev == timelineRev && s.HQTurnComplete() && (root || s.RunningSubagents == 0)
	}
}
