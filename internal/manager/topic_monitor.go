package manager

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
)

const (
	// TopicsAutoMonitorSetting toggles automatic background Topic summarization ("on" by default, "off" disables).
	TopicsAutoMonitorSetting     = "topics_auto_monitor"
	topicsMonitorFingerprintsKey = "topics_monitor_fingerprints"

	defaultTopicMonitorDebounce    = 25 * time.Second
	defaultTopicMonitorCooldown    = 2 * time.Minute
	defaultTopicMonitorStartupWait = 8 * time.Second
	topicMonitorRecentWindow       = 48 * time.Hour
	topicMonitorCallTimeout        = 60 * time.Second
	topicMonitorMaxTopicsPerPass   = 8
	topicMonitorMaxSessionsPerPass = 10
	topicMonitorMaxPromptChars     = 9000
	topicMonitorMaxRecentEntries   = 12
)

// TopicMonitorRunner runs a background prompt for topic summarization and returns (response, backendLabel, err).
type TopicMonitorRunner func(ctx context.Context, preferred core.Harness, prompt string) (string, string, error)

// TopicMonitorEnabled reports whether automatic background Topic monitoring is turned on.
func (m *Manager) TopicMonitorEnabled() bool {
	return !m.topicMonDisabled.Load()
}

// TopicMonitorProvider returns a short label of the LLM provider used by the background Topic Monitor.
func (m *Manager) TopicMonitorProvider() string {
	return adapter.BackgroundProviderLabel(m.Setting, "")
}

// SetTopicMonitorRunner overrides the background LLM runner (used in tests).
func (m *Manager) SetTopicMonitorRunner(fn TopicMonitorRunner) {
	m.topicMonMu.Lock()
	m.topicMonRunner = fn
	m.topicMonMu.Unlock()
}

// SetTopicMonitorTimings overrides debounce/cooldown/startup waits (used in tests).
func (m *Manager) SetTopicMonitorTimings(debounce, cooldown, startupWait time.Duration) {
	m.topicMonMu.Lock()
	m.topicMonDebounce = debounce
	m.topicMonCooldown = cooldown
	m.topicMonStartupWait = startupWait
	m.topicMonMu.Unlock()
}

// StartTopicMonitor starts the server-side background Topic monitor loop. Only the process
// owning the database calls this (via Host.StartOwnerWork).
func (m *Manager) StartTopicMonitor() {
	m.topicMonMu.Lock()
	defer m.topicMonMu.Unlock()
	if m.topicMonDone != nil || m.topicMonClosed {
		return
	}
	if m.topicMonDirty == nil {
		m.topicMonDirty = make(map[string]time.Time)
	}
	if m.topicMonLastRun == nil {
		m.topicMonLastRun = make(map[string]time.Time)
	}
	if m.topicMonFailures == nil {
		m.topicMonFailures = make(map[string]int)
	}
	if m.topicMonInFlight == nil {
		m.topicMonInFlight = make(map[string]chan struct{})
	}
	m.topicMonDone = make(chan struct{})
	m.topicMonStartupAt = time.Now().Add(m.topicMonitorStartupWaitLocked())
	go m.topicMonitorLoop(m.topicMonDone)
}

func (m *Manager) stopTopicMonitor() {
	m.topicMonMu.Lock()
	m.topicMonClosed = true
	cancel := m.topicMonCancel
	done := m.topicMonDone
	m.topicMonMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

func (m *Manager) topicMonitorDebounceLocked() time.Duration {
	if m.topicMonDebounce > 0 {
		return m.topicMonDebounce
	}
	return defaultTopicMonitorDebounce
}

func (m *Manager) topicMonitorCooldownLocked() time.Duration {
	if m.topicMonCooldown > 0 {
		return m.topicMonCooldown
	}
	return defaultTopicMonitorCooldown
}

func (m *Manager) topicMonitorStartupWaitLocked() time.Duration {
	if m.topicMonStartupWait > 0 {
		return m.topicMonStartupWait
	}
	return defaultTopicMonitorStartupWait
}

func topicMonitorBackoff(failures int) time.Duration {
	switch {
	case failures <= 0:
		return 0
	case failures == 1:
		return 2 * time.Minute
	case failures == 2:
		return 5 * time.Minute
	default:
		return 15 * time.Minute
	}
}

// noteTaskTopicActivity marks taskID's project — and, for child sub-agents working in a
// separate worktree or sibling checkout, its thread root's project — as dirty.
func (m *Manager) noteTaskTopicActivity(taskID, cwd string) {
	m.noteTopicActivity(cwd)
	if taskID == "" {
		return
	}
	var rootCwd string
	m.mu.RLock()
	if mt, ok := m.tasks[taskID]; ok && mt.task.ParentTaskID != "" {
		cur := mt
		seen := map[string]bool{taskID: true}
		for cur.task.ParentTaskID != "" && !seen[cur.task.ParentTaskID] {
			next := m.tasks[cur.task.ParentTaskID]
			if next == nil {
				break
			}
			seen[cur.task.ParentTaskID] = true
			cur = next
		}
		rootCwd = cur.task.Cwd
	}
	m.mu.RUnlock()
	if rootCwd != "" && rootCwd != cwd {
		m.noteTopicActivity(rootCwd)
	}
}

// noteTopicActivity marks cwd's project as dirty for debounced background Topic summarization.
// Safe to call from any goroutine without holding m.mu.
func (m *Manager) noteTopicActivity(cwd string) {
	if !m.TopicMonitorEnabled() {
		return
	}
	root := HQProjectRoot(cwd)
	if root == "" || root == "." {
		return
	}
	m.topicMonMu.Lock()
	if m.topicMonDone == nil || m.topicMonClosed {
		m.topicMonMu.Unlock()
		return
	}
	now := time.Now()
	readyAt := now.Add(m.topicMonitorDebounceLocked())
	if last := m.topicMonLastRun[root]; !last.IsZero() {
		if cool := last.Add(m.topicMonitorCooldownLocked()); cool.After(readyAt) {
			readyAt = cool
		}
		if back := last.Add(topicMonitorBackoff(m.topicMonFailures[root])); back.After(readyAt) {
			readyAt = back
		}
	}
	m.topicMonDirty[root] = readyAt
	m.topicMonMu.Unlock()
	m.wakeTopicMonitor()
}

func (m *Manager) scheduleTopicMonitorStartupSweep() {
	m.topicMonMu.Lock()
	if m.topicMonDone == nil || m.topicMonClosed {
		m.topicMonMu.Unlock()
		return
	}
	m.topicMonStartupAt = time.Now().Add(200 * time.Millisecond)
	m.topicMonMu.Unlock()
	m.wakeTopicMonitor()
}

func (m *Manager) wakeTopicMonitor() {
	select {
	case m.topicMonWakeCh <- struct{}{}:
	default:
	}
}

func (m *Manager) topicMonitorLoop(done chan struct{}) {
	defer close(done)
	defer core.CrashOnPanic("manager.topicMonitor")

	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}

	for {
		dueProject, nextWait, runStartup := m.nextTopicMonitorWork(time.Now())
		if runStartup {
			m.queueRecentProjectsForTopicMonitor()
			continue
		}
		if dueProject != "" {
			if m.TopicMonitorEnabled() {
				ctx, cancel := context.WithTimeout(context.Background(), topicMonitorCallTimeout)
				m.topicMonMu.Lock()
				if m.topicMonClosed {
					m.topicMonMu.Unlock()
					cancel()
					return
				}
				m.topicMonCancel = cancel
				m.topicMonMu.Unlock()

				_, err := m.summarizeProjectTopics(ctx, dueProject, false)

				m.topicMonMu.Lock()
				m.topicMonCancel = nil
				m.topicMonLastRun[dueProject] = time.Now()
				if err != nil && !errors.Is(err, context.Canceled) {
					m.topicMonFailures[dueProject]++
					core.LogWarn("topic monitor", "project", dueProject, "err", err)
				} else if err == nil {
					delete(m.topicMonFailures, dueProject)
				}
				m.topicMonMu.Unlock()
				cancel()
			}
			continue
		}

		if nextWait > 0 {
			timer.Reset(nextWait)
		}
		select {
		case <-m.stopWatch:
			return
		case <-m.topicMonWakeCh:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
	}
}

func (m *Manager) nextTopicMonitorWork(now time.Time) (dueProject string, nextWait time.Duration, runStartup bool) {
	m.topicMonMu.Lock()
	defer m.topicMonMu.Unlock()
	if m.topicMonClosed {
		return "", 0, false
	}
	if !m.topicMonStartupAt.IsZero() {
		if !now.Before(m.topicMonStartupAt) {
			m.topicMonStartupAt = time.Time{}
			return "", 0, true
		}
		nextWait = m.topicMonStartupAt.Sub(now)
	}
	var earliestProject string
	var earliestAt time.Time
	for root, at := range m.topicMonDirty {
		if m.topicMonInFlight[root] != nil {
			continue
		}
		if !now.Before(at) {
			if earliestProject == "" || at.Before(earliestAt) || (at.Equal(earliestAt) && root < earliestProject) {
				earliestProject = root
				earliestAt = at
			}
		} else {
			wait := at.Sub(now)
			if nextWait == 0 || wait < nextWait {
				nextWait = wait
			}
		}
	}
	if earliestProject != "" {
		delete(m.topicMonDirty, earliestProject)
		return earliestProject, 0, false
	}
	return "", nextWait, false
}

func (m *Manager) queueRecentProjectsForTopicMonitor() {
	if !m.TopicMonitorEnabled() {
		return
	}
	cutoff := time.Now().Add(-topicMonitorRecentWindow)
	projects := map[string]bool{}
	m.mu.RLock()
	for _, mt := range m.tasks {
		if mt.task.Archived || mt.task.Cwd == "" {
			continue
		}
		if mt.task.UpdatedAt.Before(cutoff) && mt.cachedLastMsg.Before(cutoff) {
			continue
		}
		root := HQProjectRoot(mt.task.Cwd)
		if root != "" && root != "." {
			projects[root] = true
		}
	}
	m.mu.RUnlock()

	if len(projects) == 0 {
		return
	}
	saved := m.loadTopicMonitorFingerprints()
	now := time.Now()
	m.topicMonMu.Lock()
	defer m.topicMonMu.Unlock()
	if m.topicMonClosed {
		return
	}
	var roots []string
	for root := range projects {
		roots = append(roots, root)
	}
	sort.Strings(roots)
	stagger := 0
	for _, root := range roots {
		digest, ok := m.buildProjectTopicDigest(root)
		if !ok || digest.fingerprint == saved[root] {
			continue
		}
		if _, already := m.topicMonDirty[root]; !already {
			m.topicMonDirty[root] = now.Add(time.Duration(stagger) * 2 * time.Second)
			stagger++
		}
	}
}

// RefreshHQTopics immediately runs background Topic summarization for projectRoot (ignoring
// debounce/cooldown/fingerprint cache) and returns the number of topics updated.
func (m *Manager) RefreshHQTopics(projectRoot string) (int, error) {
	root := HQProjectRoot(projectRoot)
	if root == "" || root == "." {
		return 0, errors.New("project root is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), topicMonitorCallTimeout)
	defer cancel()
	return m.summarizeProjectTopics(ctx, root, true)
}

type topicSessionDigest struct {
	TaskID        string
	Name          string
	Harness       core.Harness
	State         core.TaskState
	TurnCount     int
	ToolCount     int
	UpdatedAt     time.Time
	LastUser      string
	LastAssistant string
	Exchanges     []topicExchange
	Steps         []core.StepItem
	Subagents     []topicChildDigest
	LinkedTopic   string
}

type topicExchange struct {
	User      string
	Assistant string
}

type topicChildDigest struct {
	TaskID        string
	Name          string
	Harness       core.Harness
	State         core.TaskState
	LastUser      string
	LastAssistant string
	LinkedTopic   string
	UpdatedAt     time.Time
}

type projectTopicDigest struct {
	projectRoot string
	existing    []core.HQTopic
	sessions    []topicSessionDigest
	validTasks  map[string]time.Time // taskID -> latest activity time in this project
	preferred   core.Harness
	fingerprint string
}

func (m *Manager) buildProjectTopicDigest(projectRoot string) (projectTopicDigest, bool) {
	existing := m.ListHQTopics(projectRoot)
	linkedTopic := make(map[string]string)
	for _, t := range existing {
		for _, id := range t.TaskIDs {
			linkedTopic[id] = t.Slug
		}
	}

	m.mu.RLock()
	childrenByParent := m.childrenByParentLocked()
	var eligible []topicSessionDigest
	validTasks := make(map[string]time.Time)
	var preferred core.Harness
	var latestPreferred time.Time

	for _, mt := range m.tasks {
		if mt.task.Archived || mt.task.Cwd == "" {
			continue
		}
		if HQProjectRoot(mt.task.Cwd) != projectRoot {
			continue
		}
		actAt := mt.task.UpdatedAt
		if mt.cachedLastMsg.After(actAt) {
			actAt = mt.cachedLastMsg
		}
		validTasks[mt.task.ID] = actAt

		// Only collect top-level threads; child workers are folded under their parent.
		if mt.task.ParentTaskID != "" {
			continue
		}

		children := collectTopicDescendantsLocked(mt.task.ID, childrenByParent)
		turns := countTopicUserTurns(mt.timeline)
		tools := 0
		for _, it := range mt.timeline {
			if it.Kind == "tool" {
				tools++
			}
		}
		topicSlug := linkedTopic[mt.task.ID]
		for _, ch := range children {
			if s := linkedTopic[ch.task.ID]; s != "" && topicSlug == "" {
				topicSlug = s
			}
		}

		// Substantial-work gate: skip brand-new empty chats and trivial 1-turn Q&A unless already linked.
		substantial := topicSlug != "" || turns >= 2 || len(children) > 0 || len(mt.subagents) > 0 || tools >= 4 || len(mt.steps) > 0
		if !substantial || (turns == 0 && len(children) == 0 && topicSlug == "") {
			continue
		}

		exchanges := recentTopicExchanges(mt.timeline, 3)
		lastU, lastA := latestUserAssistant(mt.timeline)
		var subs []topicChildDigest
		for _, ch := range children {
			if ch.task.Archived {
				continue
			}
			cu, ca := latestUserAssistant(ch.timeline)
			chAt := ch.task.UpdatedAt
			if ch.cachedLastMsg.After(chAt) {
				chAt = ch.cachedLastMsg
			}
			if chAt.After(actAt) {
				actAt = chAt
			}
			// Child workers may run in a worktree or sibling checkout; still valid links for this thread's project.
			if prev, ok := validTasks[ch.task.ID]; !ok || chAt.After(prev) {
				validTasks[ch.task.ID] = chAt
			}
			subs = append(subs, topicChildDigest{
				TaskID:        ch.task.ID,
				Name:          ch.task.Name,
				Harness:       ch.task.ActiveHarness,
				State:         ch.task.State,
				LastUser:      cu,
				LastAssistant: ca,
				LinkedTopic:   linkedTopic[ch.task.ID],
				UpdatedAt:     chAt,
			})
		}
		// Sort sub-agents with unlinked ones first, then newest activity first, so newly
		// spawned orphan sub-agents always stay at the top of the prompt budget.
		sort.Slice(subs, func(i, j int) bool {
			ui, uj := subs[i].LinkedTopic == "", subs[j].LinkedTopic == ""
			if ui != uj {
				return ui
			}
			if !subs[i].UpdatedAt.Equal(subs[j].UpdatedAt) {
				return subs[i].UpdatedAt.After(subs[j].UpdatedAt)
			}
			return subs[i].TaskID < subs[j].TaskID
		})

		var steps []core.StepItem
		if len(mt.steps) > 0 {
			steps = append([]core.StepItem(nil), mt.steps...)
		}

		if actAt.After(latestPreferred) {
			latestPreferred = actAt
			preferred = mt.task.ActiveHarness
		}

		eligible = append(eligible, topicSessionDigest{
			TaskID:        mt.task.ID,
			Name:          mt.task.Name,
			Harness:       mt.task.ActiveHarness,
			State:         mt.task.State,
			TurnCount:     turns,
			ToolCount:     tools,
			UpdatedAt:     actAt,
			LastUser:      lastU,
			LastAssistant: lastA,
			Exchanges:     exchanges,
			Steps:         steps,
			Subagents:     subs,
			LinkedTopic:   topicSlug,
		})
	}
	m.mu.RUnlock()

	if len(eligible) == 0 {
		return projectTopicDigest{projectRoot: projectRoot, existing: existing, validTasks: validTasks}, false
	}

	sort.Slice(eligible, func(i, j int) bool {
		if !eligible[i].UpdatedAt.Equal(eligible[j].UpdatedAt) {
			return eligible[i].UpdatedAt.After(eligible[j].UpdatedAt)
		}
		return eligible[i].TaskID < eligible[j].TaskID
	})
	if len(eligible) > topicMonitorMaxSessionsPerPass {
		eligible = eligible[:topicMonitorMaxSessionsPerPass]
	}

	fp := computeProjectTopicFingerprint(eligible)
	return projectTopicDigest{
		projectRoot: projectRoot,
		existing:    existing,
		sessions:    eligible,
		validTasks:  validTasks,
		preferred:   preferred,
		fingerprint: fp,
	}, true
}

func collectTopicDescendantsLocked(rootID string, byParent map[string][]*managedTask) []*managedTask {
	var out []*managedTask
	seen := map[string]bool{rootID: true}
	queue := []*managedTask{}
	for _, ch := range byParent[rootID] {
		if !seen[ch.task.ID] {
			seen[ch.task.ID] = true
			queue = append(queue, ch)
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		out = append(out, cur)
		for _, ch := range byParent[cur.task.ID] {
			if !seen[ch.task.ID] {
				seen[ch.task.ID] = true
				queue = append(queue, ch)
			}
		}
	}
	return out
}

func countTopicUserTurns(timeline []TimelineItem) int {
	n := 0
	for _, it := range timeline {
		if it.Kind == "user" && strings.TrimSpace(core.StripTopicsPromptPrefix(it.Text)) != "" {
			n++
		}
	}
	return n
}

func recentTopicExchanges(timeline []TimelineItem, maxExchanges int) []topicExchange {
	var out []topicExchange
	var cur *topicExchange
	for _, it := range timeline {
		switch it.Kind {
		case "user":
			text := core.StripTopicsPromptPrefix(strings.TrimSpace(it.Text))
			if text == "" {
				continue
			}
			out = append(out, topicExchange{User: core.OneLine(text, 220)})
			cur = &out[len(out)-1]
		case "assistant":
			text := strings.TrimSpace(it.Text)
			if text == "" {
				continue
			}
			if cur == nil {
				out = append(out, topicExchange{})
				cur = &out[len(out)-1]
			}
			cur.Assistant = core.OneLine(text, 320)
		}
	}
	if len(out) > maxExchanges {
		out = out[len(out)-maxExchanges:]
	}
	return out
}

func latestUserAssistant(timeline []TimelineItem) (lastUser, lastAssistant string) {
	for i := len(timeline) - 1; i >= 0 && (lastUser == "" || lastAssistant == ""); i-- {
		switch timeline[i].Kind {
		case "user":
			if lastUser == "" {
				lastUser = core.OneLine(core.StripTopicsPromptPrefix(timeline[i].Text), 180)
			}
		case "assistant":
			if lastAssistant == "" {
				lastAssistant = core.OneLine(timeline[i].Text, 240)
			}
		}
	}
	return lastUser, lastAssistant
}

func computeProjectTopicFingerprint(sessions []topicSessionDigest) string {
	// Sort by TaskID so order is deterministic regardless of wall-clock update ordering.
	ordered := append([]topicSessionDigest(nil), sessions...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].TaskID < ordered[j].TaskID })
	h := sha256.New()
	_, _ = h.Write([]byte("v3\n"))
	for _, s := range ordered {
		fmt.Fprintf(h, "T:%s|%s|%s|%d|%s|%s\n", s.TaskID, s.Name, s.State, s.TurnCount, s.LastUser, s.LastAssistant)
		for _, st := range s.Steps {
			fmt.Fprintf(h, "S:%s:%s\n", st.Title, st.Status)
		}
		for _, sub := range s.Subagents {
			fmt.Fprintf(h, "C:%s|%s|%s|%s|%s|%s\n", sub.TaskID, sub.Name, sub.State, sub.LinkedTopic, sub.LastUser, sub.LastAssistant)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

func (m *Manager) loadTopicMonitorFingerprints() map[string]string {
	out := map[string]string{}
	raw := m.Setting(topicsMonitorFingerprintsKey)
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func (m *Manager) saveTopicMonitorFingerprint(projectRoot, fp string) {
	if projectRoot == "" || fp == "" || m.store == nil {
		return
	}
	m.hqTopicsMu.Lock()
	defer m.hqTopicsMu.Unlock()
	mMap := m.loadTopicMonitorFingerprints()
	if mMap[projectRoot] == fp {
		return
	}
	mMap[projectRoot] = fp
	// Cap map size so old temporary folders don't grow forever.
	if len(mMap) > 128 {
		// Retain current projectRoot plus the newest/sorted slice.
		trimmed := map[string]string{projectRoot: fp}
		keys := make([]string, 0, len(mMap))
		for k := range mMap {
			if k != projectRoot {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys[max(0, len(keys)-120):] {
			trimmed[k] = mMap[k]
		}
		mMap = trimmed
	}
	if b, err := json.Marshal(mMap); err == nil {
		_ = m.store.SetSetting(topicsMonitorFingerprintsKey, string(b))
	}
}

func (m *Manager) summarizeProjectTopics(ctx context.Context, projectRoot string, force bool) (int, error) {
	var runner TopicMonitorRunner
	var done chan struct{}
	for {
		m.topicMonMu.Lock()
		if m.topicMonInFlight == nil {
			m.topicMonInFlight = make(map[string]chan struct{})
		}
		if wait := m.topicMonInFlight[projectRoot]; wait != nil {
			m.topicMonMu.Unlock()
			if !force {
				return 0, nil
			}
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		}
		done = make(chan struct{})
		m.topicMonInFlight[projectRoot] = done
		runner = m.topicMonRunner
		m.topicMonMu.Unlock()
		break
	}
	defer func() {
		m.topicMonMu.Lock()
		delete(m.topicMonInFlight, projectRoot)
		m.topicMonMu.Unlock()
		close(done)
	}()

	digest, ok := m.buildProjectTopicDigest(projectRoot)
	if !ok {
		return 0, nil
	}
	if !force {
		if saved := m.loadTopicMonitorFingerprints(); saved[projectRoot] == digest.fingerprint {
			return 0, nil
		}
	}

	prompt := buildTopicMonitorPrompt(digest)
	var raw string
	var err error
	if runner != nil {
		raw, _, err = runner(ctx, digest.preferred, prompt)
	} else if digest.preferred == core.HarnessWork {
		return 0, errors.New("work LLM topic monitor runner is not configured")
	} else {
		raw, _, err = adapter.RunBackgroundPrompt(ctx, nil, m.Setting, digest.preferred, prompt)
	}
	if err != nil {
		return 0, err
	}

	parsed, err := parseTopicMonitorResponse(raw)
	if err != nil {
		return 0, err
	}

	updated := m.applyTopicMonitorResult(digest, parsed)
	m.saveTopicMonitorFingerprint(projectRoot, digest.fingerprint)
	return updated, nil
}

func buildTopicMonitorPrompt(d projectTopicDigest) string {
	var b strings.Builder
	b.WriteString("You are DXH's silent background Topic Monitor for project: " + d.projectRoot + "\n")
	b.WriteString("Group substantial workstreams across these sessions into crisp, actionable Topics.\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Return ONLY valid JSON matching the schema below (no markdown prose outside JSON).\n")
	b.WriteString("- Reuse existing topic slugs whenever work clearly belongs to an existing topic.\n")
	b.WriteString("- Skip trivial Q&A or unrelated small chatter; return {\"topics\": []} if nothing is substantial.\n")
	b.WriteString("- Use only real task_ids listed below; keep summary <= 140 chars and next_step <= 110 chars.\n")
	b.WriteString("- Organize sub-agents under topics: every Sub-agent marked linked_topic=NONE should be linked to its matching existing topic (include BOTH the sub-agent's task_id and its parent session's task_id in task_ids) or given a concise new topic of its own — avoid leaving active/recent sub-agents orphaned.\n")
	b.WriteString("- Status is owned automatically by you from the user/agent conversation (users do not toggle it manually) and must be one of: active, blocked, done.\n")
	b.WriteString("  * \"done\": the requested feature, fix, investigation, or release is finished/shipped/resolved, or the conversation wrapped it up and moved on. Do NOT keep shipped/completed work \"active\" by inventing optional follow-up next_steps; set next_step to \"\" when done.\n")
	b.WriteString("  * \"blocked\": explicitly waiting on user approval, an unanswered question to the user, or a blocking failure.\n")
	b.WriteString("  * \"active\": work currently underway, with running sub-agents or an explicit user-requested next step still pending.\n")
	b.WriteString("- Review Existing Topics too: if an existing open topic is clearly completed or shipped, include it with status=\"done\" so the active list stays focused on live work.\n")
	b.WriteString("- Include \"log\" ONLY when a concrete new milestone or decision happened that is not already reflected.\n\n")
	b.WriteString("JSON schema:\n")
	b.WriteString(`{"topics":[{"slug":"kebab-slug","title":"Short Title (3-6 words)","status":"active|blocked|done","summary":"1-line current state","next_step":"1-line next action or empty","task_ids":["t_..."],"decisions":["optional"],"open_questions":["optional"],"log":{"kind":"milestone|decision|note","summary":"optional 1-line entry"}}]}` + "\n")

	if len(d.existing) > 0 {
		b.WriteString("\nExisting Topics:\n")
		openShown, doneShown := 0, 0
		for _, t := range d.existing {
			if t.Status == core.HQTopicDone {
				if doneShown >= 6 {
					continue
				}
				doneShown++
			} else {
				if openShown >= 14 {
					continue
				}
				openShown++
			}
			fmt.Fprintf(&b, "- slug=%s | status=%s | title=%q | summary=%q | next=%q | tasks=%s\n",
				t.Slug, t.Status, core.OneLine(t.Title, 60), core.OneLine(t.Summary, 120), core.OneLine(t.NextStep, 90), strings.Join(t.TaskIDs, ","))
			if len(t.Decisions) > 0 {
				recent := t.Decisions
				if len(recent) > 3 {
					recent = recent[len(recent)-3:]
				}
				fmt.Fprintf(&b, "  decisions: %s\n", core.OneLine(strings.Join(recent, "; "), 180))
			}
		}
	}

	b.WriteString("\nActive / Recent Sessions:\n")
	for _, s := range d.sessions {
		if b.Len() >= topicMonitorMaxPromptChars {
			break
		}
		fmt.Fprintf(&b, "\nSession %s (%s, %s, state=%s, turns=%d", s.TaskID, core.OneLine(s.Name, 70), s.Harness, s.State, s.TurnCount)
		if s.LinkedTopic != "" {
			fmt.Fprintf(&b, ", linked_topic=%s", s.LinkedTopic)
		}
		b.WriteString(")\n")
		if len(s.Steps) > 0 {
			var stepParts []string
			for _, st := range s.Steps {
				stepParts = append(stepParts, fmt.Sprintf("[%s] %s", st.Status, core.OneLine(st.Title, 60)))
			}
			fmt.Fprintf(&b, "  Steps: %s\n", core.OneLine(strings.Join(stepParts, "; "), 300))
		}
		for _, ex := range s.Exchanges {
			if ex.User != "" {
				fmt.Fprintf(&b, "  User: %s\n", ex.User)
			}
			if ex.Assistant != "" {
				fmt.Fprintf(&b, "  Assistant: %s\n", ex.Assistant)
			}
		}
		for _, sub := range s.Subagents {
			fmt.Fprintf(&b, "  Sub-agent %s (%s, %s, state=%s", sub.TaskID, core.OneLine(sub.Name, 50), sub.Harness, sub.State)
			if sub.LinkedTopic != "" {
				fmt.Fprintf(&b, ", linked_topic=%s", sub.LinkedTopic)
			} else {
				b.WriteString(", linked_topic=NONE")
			}
			b.WriteByte(')')
			switch {
			case sub.LastUser != "" && sub.LastAssistant != "":
				fmt.Fprintf(&b, ": Ask=%q | Result=%q", core.OneLine(sub.LastUser, 110), core.OneLine(sub.LastAssistant, 160))
			case sub.LastAssistant != "":
				fmt.Fprintf(&b, ": %s", core.OneLine(sub.LastAssistant, 180))
			case sub.LastUser != "":
				fmt.Fprintf(&b, ": %s", core.OneLine(sub.LastUser, 140))
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

type topicMonitorResponse struct {
	Topics []topicMonitorItem `json:"topics"`
}

type topicMonitorItem struct {
	Slug          string           `json:"slug"`
	Title         string           `json:"title"`
	Status        string           `json:"status"`
	Summary       string           `json:"summary"`
	NextStep      string           `json:"next_step"`
	TaskIDs       []string         `json:"task_ids"`
	Decisions     []string         `json:"decisions"`
	OpenQuestions []string         `json:"open_questions"`
	Log           *topicMonitorLog `json:"log,omitempty"`
}

type topicMonitorLog struct {
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
}

func parseTopicMonitorResponse(raw string) (topicMonitorResponse, error) {
	s := strings.TrimSpace(raw)
	// Strip optional markdown code fences.
	if strings.HasPrefix(s, "```") {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = s[idx+1:]
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	// Extract outermost JSON object if the model added brief preamble/postscript.
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		s = s[start : end+1]
	}
	var out topicMonitorResponse
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return topicMonitorResponse{}, fmt.Errorf("parse topic monitor JSON: %w", err)
	}
	return out, nil
}

func (m *Manager) applyTopicMonitorResult(d projectTopicDigest, res topicMonitorResponse) int {
	existingBySlug := make(map[string]core.HQTopic, len(d.existing))
	for _, t := range d.existing {
		existingBySlug[t.Slug] = t
	}

	updated := 0
	seenSlugs := map[string]bool{}
	for _, item := range res.Topics {
		if updated >= topicMonitorMaxTopicsPerPass {
			break
		}
		slug := core.NormalizeHQTopicSlug(item.Slug)
		if slug == "" || seenSlugs[slug] {
			continue
		}
		seenSlugs[slug] = true

		// Filter to task IDs that genuinely belong to this project.
		var validLinks []string
		var newestTaskAct time.Time
		seenID := map[string]bool{}
		for _, id := range item.TaskIDs {
			id = strings.TrimSpace(id)
			if actAt, ok := d.validTasks[id]; ok && !seenID[id] {
				seenID[id] = true
				validLinks = append(validLinks, id)
				if actAt.After(newestTaskAct) {
					newestTaskAct = actAt
				}
			}
		}

		existing, hasExisting := existingBySlug[slug]
		// Do not create an orphan topic with zero linked sessions in this project.
		if !hasExisting && len(validLinks) == 0 {
			continue
		}

		status, ok := core.ParseHQTopicStatus(item.Status)
		if !ok || status == core.HQTopicParked {
			status = core.HQTopicActive
		}
		// Keep done topics closed unless a linked session had newer activity after UpdatedAt.
		if hasExisting && existing.Status == core.HQTopicDone {
			if status != existing.Status && !newestTaskAct.After(existing.UpdatedAt) {
				status = existing.Status
			}
		}

		title := core.OneLine(item.Title, 75)
		summary := core.OneLine(item.Summary, 160)
		nextStep := core.OneLine(item.NextStep, 120)
		if status == core.HQTopicDone {
			nextStep = ""
		}

		patch := core.HQTopicPatch{
			ProjectRoot: d.projectRoot,
			Slug:        slug,
			Status:      &status,
			LinkTaskIDs: validLinks,
		}
		if title != "" {
			patch.Title = &title
		}
		if summary != "" {
			patch.Summary = &summary
		}
		if nextStep != "" || status == core.HQTopicDone {
			patch.NextStep = &nextStep
		}
		for _, dec := range item.Decisions {
			if clean := core.OneLine(dec, 160); clean != "" {
				patch.AddDecisions = append(patch.AddDecisions, clean)
			}
		}
		if status == core.HQTopicDone {
			patch.SetQuestions = nil
			patch.ReplaceQuestions = true
		} else if len(item.OpenQuestions) > 0 {
			var qs []string
			for _, q := range item.OpenQuestions {
				if clean := core.OneLine(q, 160); clean != "" {
					qs = append(qs, clean)
				}
			}
			patch.SetQuestions = qs
			patch.ReplaceQuestions = true
		}

		if _, err := m.UpsertHQTopic(patch); err != nil {
			continue
		}
		updated++

		if item.Log != nil {
			logSummary := core.OneLine(item.Log.Summary, 180)
			if logSummary != "" && !m.hasDuplicateHQEntry(d.projectRoot, slug, logSummary) {
				kind := strings.ToLower(strings.TrimSpace(item.Log.Kind))
				switch kind {
				case "milestone", "decision", "note":
				default:
					kind = "milestone"
				}
				entryTaskID := ""
				if len(validLinks) > 0 {
					entryTaskID = validLinks[0]
				}
				_, _ = m.AddHQEntry(core.HQTopicEntry{
					ProjectRoot: d.projectRoot,
					TopicSlug:   slug,
					Kind:        kind,
					TaskID:      entryTaskID,
					Actor:       "topic-monitor",
					Summary:     logSummary,
				})
			}
		}
	}
	return updated
}

func (m *Manager) hasDuplicateHQEntry(projectRoot, slug, summary string) bool {
	norm := strings.ToLower(strings.TrimSpace(summary))
	if norm == "" {
		return true
	}
	recent := m.ListHQEntries(projectRoot, slug, topicMonitorMaxRecentEntries)
	for _, e := range recent {
		en := strings.ToLower(strings.TrimSpace(e.Summary))
		if en == norm || strings.Contains(en, norm) || strings.Contains(norm, en) {
			return true
		}
	}
	return false
}
