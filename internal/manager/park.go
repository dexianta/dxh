package manager

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/dexianta/dxh/internal/core"
)

type pendingParkRequest struct {
	topic          string
	cwd            string
	branch         string
	sourceHarness  core.Harness
	sourceTaskID   string
	sourceNativeID string
	sourceTitle    string
	timelineLen    int
	startedAt      time.Time
}

// DefaultParkedDir returns ~/.dxh/parked where self-contained parked Markdown briefs are saved.
func DefaultParkedDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".dxh", "parked")
}

// DefaultNotesDir returns ~/.dxh/notes where quick /note Markdown files are saved.
func DefaultNotesDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".dxh", "notes")
}

// SetParkedDir overrides where parked .md files are written (useful for tests).
func (m *Manager) SetParkedDir(dir string) {
	m.mu.Lock()
	m.parkedDir = dir
	m.mu.Unlock()
}

// BuildParkPrompt builds a self-packaged prompt asking the active agent to distill
// the discussion into a portable, self-contained Markdown brief for future continuation
// or delegation to another harness.
func BuildParkPrompt(topic string) string {
	topic = strings.TrimSpace(topic)
	var intro string
	if topic != "" {
		intro = fmt.Sprintf("Park this discussion about %q so we can cleanly revisit it later or hand it off to another coding agent in a fresh session.", topic)
	} else {
		intro = "Park this discussion so we can cleanly revisit it later or hand it off to another coding agent in a fresh session."
	}
	return intro + "\n\n" + strings.TrimSpace(`
Write a concise, self-contained Markdown brief covering:
- A descriptive `+"`# Title`"+` on the first line
- **Goal & Context** — what problem or idea we are exploring and why
- **Decisions & Findings** — concrete conclusions, key file paths, constraints, and tradeoffs already established
- **Current State** — what is already done vs. untouched (mention branch/files if relevant)
- **Next Steps & Open Questions** — exact starting point to resume or delegate from

Output only the Markdown brief directly in your reply. Do not edit repository files or run commands unless needed to verify a path.`)
}

// ParkTask sends a self-packaged summarization prompt to the active session and arms
// automatic capture of the resulting Markdown brief into ~/.dxh/parked and SQLite when
// the turn finishes.
func (m *Manager) ParkTask(taskID, topic string) error {
	m.mu.Lock()
	mt, ok := m.tasks[taskID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("task not found: %s", taskID)
	}
	if mt.task.State == core.StateRunning {
		m.mu.Unlock()
		return fmt.Errorf("wait for the current turn to finish (or Ctrl+C) before /park")
	}
	cwd := mt.task.Cwd
	req := &pendingParkRequest{
		topic:          strings.TrimSpace(topic),
		cwd:            cwd,
		branch:         currentGitBranch(cwd),
		sourceHarness:  mt.task.ActiveHarness,
		sourceTaskID:   mt.task.ID,
		sourceNativeID: mt.nativeID,
		sourceTitle:    mt.task.Name,
		timelineLen:    len(mt.timeline),
		startedAt:      time.Now(),
	}
	mt.pendingPark = req
	m.mu.Unlock()

	if err := m.SendPrompt(taskID, BuildParkPrompt(topic)); err != nil {
		m.mu.Lock()
		if cur, ok := m.tasks[taskID]; ok && cur.pendingPark == req {
			cur.pendingPark = nil
		}
		m.mu.Unlock()
		return err
	}
	return nil
}

// SaveNote immediately saves a lightweight note/idea linked to the active session's
// folder, branch, and source context without sending an LLM turn.
func (m *Manager) SaveNote(taskID, text string) (core.ParkedItem, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return core.ParkedItem{}, fmt.Errorf("note text is required")
	}

	now := time.Now()
	req := &pendingParkRequest{
		topic:     text,
		startedAt: now,
	}

	m.mu.RLock()
	if mt, ok := m.tasks[taskID]; ok {
		req.cwd = mt.task.Cwd
		req.sourceHarness = mt.task.ActiveHarness
		req.sourceTaskID = mt.task.ID
		req.sourceNativeID = mt.nativeID
		req.sourceTitle = mt.task.Name
	}
	m.mu.RUnlock()

	if req.cwd != "" {
		req.branch = currentGitBranch(req.cwd)
	}

	title, raw := noteTitleAndContent(text)

	m.mu.Lock()
	filePath := m.writeNoteMarkdownFileLocked(req.cwd, title, req, raw, now)
	item := core.ParkedItem{
		ID:             newID("nt"),
		Kind:           "note",
		Title:          title,
		Note:           text,
		Cwd:            req.cwd,
		Branch:         req.branch,
		SourceHarness:  req.sourceHarness,
		SourceTaskID:   req.sourceTaskID,
		SourceNativeID: req.sourceNativeID,
		SourceTitle:    req.sourceTitle,
		FilePath:       filePath,
		Content:        raw,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if m.parked == nil {
		m.parked = make(map[string]core.ParkedItem)
	}
	if err := m.store.SaveParkedItem(item); err != nil {
		m.mu.Unlock()
		if item.FilePath != "" {
			_ = os.Remove(item.FilePath)
		}
		return core.ParkedItem{}, err
	}
	m.parked[item.ID] = item
	m.mu.Unlock()
	m.notify(item.ID, "parked")
	return item, nil
}

func noteTitleAndContent(text string) (string, string) {
	firstLine, _, _ := strings.Cut(text, "\n")
	title := truncateLine(strings.TrimSpace(firstLine), 90)
	return title, fmt.Sprintf("# %s\n\n%s\n", title, text)
}

// UpdateNote edits a saved note in place, keeping its folder and source session.
func (m *Manager) UpdateNote(id, text string) (core.ParkedItem, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return core.ParkedItem{}, fmt.Errorf("note text is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	previous, ok := m.parked[id]
	if !ok || previous.Kind != "note" {
		return core.ParkedItem{}, fmt.Errorf("note not found")
	}
	next := previous
	next.Title, next.Content = noteTitleAndContent(text)
	next.Note, next.UpdatedAt = text, time.Now()
	if err := m.store.SaveParkedItem(next); err != nil {
		return core.ParkedItem{}, err
	}
	m.parked[id] = next
	if next.FilePath != "" {
		if err := replaceNoteMarkdown(next); err != nil {
			m.notify(id, "parked")
			return next, fmt.Errorf("note saved, but its Markdown file could not be updated: %w", err)
		}
	}
	m.notify(id, "parked")
	return next, nil
}

func replaceNoteMarkdown(note core.ParkedItem) error {
	original, err := os.ReadFile(note.FilePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	header, _, found := strings.Cut(string(original), "-->\n\n")
	content := note.Content
	if found && strings.HasPrefix(header, "<!-- dxh note\n") {
		content = header + "-->\n\n" + content
	}
	file, err := os.CreateTemp(filepath.Dir(note.FilePath), ".dxh-note-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(content)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), note.FilePath)
}

// QuickPark immediately saves a parked topic/idea brief to disk and SQLite without
// sending an LLM turn, so users can jot down a topic to revisit even while a session
// is actively running or before any conversation turns exist.
func (m *Manager) QuickPark(taskID, topic string) (core.ParkedItem, error) {
	topic = strings.TrimSpace(topic)
	if topic == "" {
		return core.ParkedItem{}, fmt.Errorf("topic is required")
	}

	now := time.Now()
	req := &pendingParkRequest{
		topic:     topic,
		startedAt: now,
	}

	m.mu.RLock()
	if mt, ok := m.tasks[taskID]; ok {
		req.cwd = mt.task.Cwd
		req.sourceHarness = mt.task.ActiveHarness
		req.sourceTaskID = mt.task.ID
		req.sourceNativeID = mt.nativeID
		req.sourceTitle = mt.task.Name
	}
	m.mu.RUnlock()

	if req.cwd != "" {
		req.branch = currentGitBranch(req.cwd)
	}

	title := truncateLine(topic, 90)
	var body strings.Builder
	fmt.Fprintf(&body, "# %s\n\n## Goal & Context\n%s\n\n## Next Steps\n- Pick up and discuss this parked topic.\n", title, topic)
	raw := body.String()

	m.mu.Lock()
	filePath := m.writeParkedMarkdownFileLocked(req.cwd, title, req, raw, now)
	item := core.ParkedItem{
		ID:             newID("pk"),
		Kind:           "park",
		Title:          title,
		Note:           topic,
		Cwd:            req.cwd,
		Branch:         req.branch,
		SourceHarness:  req.sourceHarness,
		SourceTaskID:   req.sourceTaskID,
		SourceNativeID: req.sourceNativeID,
		SourceTitle:    req.sourceTitle,
		FilePath:       filePath,
		Content:        raw,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if m.parked == nil {
		m.parked = make(map[string]core.ParkedItem)
	}
	m.parked[item.ID] = item
	m.mu.Unlock()

	if err := m.store.SaveParkedItem(item); err != nil {
		return core.ParkedItem{}, err
	}
	m.notify(item.ID, "parked")
	return item, nil
}

// LoadParkedIntoTask attaches a parked discussion brief onto an existing task's
// pendingHandoff so the user can immediately pick it up and discuss it in the current chat.
func (m *Manager) LoadParkedIntoTask(taskID, parkedID string) (core.ParkedItem, error) {
	item, ok := m.GetParked(parkedID)
	if !ok {
		return core.ParkedItem{}, fmt.Errorf("parked discussion not found: %s", parkedID)
	}

	handoff := buildParkedHandoff(item)
	now := time.Now()
	notice := fmt.Sprintf("📌 Picked up parked discussion %q", item.Title)
	if item.SourceHarness != "" {
		notice += fmt.Sprintf(" (from %s)", item.SourceHarness)
	}
	notice += " — send your message to discuss."

	m.mu.Lock()
	mt, exists := m.tasks[taskID]
	if !exists {
		m.mu.Unlock()
		return core.ParkedItem{}, fmt.Errorf("task not found: %s", taskID)
	}
	if strings.TrimSpace(mt.pendingHandoff) != "" {
		mt.pendingHandoff = strings.TrimSpace(mt.pendingHandoff) + "\n\n" + handoff
	} else {
		mt.pendingHandoff = handoff
	}
	harness := mt.task.ActiveHarness
	runID := mt.task.ActiveRunID
	mt.timeline = append(mt.timeline, TimelineItem{
		Kind:      "system",
		Harness:   harness,
		Text:      notice,
		Timestamp: now,
	})
	noteEv := core.Event{
		TaskID:    taskID,
		RunID:     runID,
		Harness:   harness,
		Type:      core.EventSystemNote,
		Text:      notice,
		Timestamp: now,
	}
	m.enqueuePersist(func() { _, _ = m.store.AppendEvent(noteEv) })
	m.mu.Unlock()

	m.notify(taskID, "task")
	return item, nil
}

// finalizePendingParkLocked captures the completed assistant reply into a parked Markdown
// brief. Must be called while holding m.mu.
func (m *Manager) finalizePendingParkLocked(mt *managedTask, now time.Time) *core.ParkedItem {
	req := mt.pendingPark
	if req == nil {
		return nil
	}
	mt.pendingPark = nil

	startIdx := req.timelineLen
	if startIdx < 0 || startIdx > len(mt.timeline) {
		startIdx = 0
	}
	var parts []string
	for _, it := range mt.timeline[startIdx:] {
		if it.Kind == "assistant" {
			if txt := strings.TrimSpace(it.Text); txt != "" {
				parts = append(parts, txt)
			}
		}
	}
	raw := unwrapMarkdownFence(strings.TrimSpace(strings.Join(parts, "\n\n")))
	if raw == "" {
		return nil
	}

	title := extractMarkdownTitle(raw)
	if title == "" {
		title = req.topic
	}
	if title == "" {
		title = req.sourceTitle
	}
	if title == "" {
		title = "Parked discussion"
	}

	id := newID("pk")
	filePath := m.writeParkedMarkdownFileLocked(req.cwd, title, req, raw, now)

	item := core.ParkedItem{
		ID:             id,
		Title:          truncateLine(title, 90),
		Note:           req.topic,
		Cwd:            req.cwd,
		Branch:         req.branch,
		SourceHarness:  req.sourceHarness,
		SourceTaskID:   req.sourceTaskID,
		SourceNativeID: req.sourceNativeID,
		SourceTitle:    req.sourceTitle,
		FilePath:       filePath,
		Content:        raw,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if m.parked == nil {
		m.parked = make(map[string]core.ParkedItem)
	}
	m.parked[item.ID] = item
	pCopy := item
	m.enqueuePersist(func() {
		if m.store != nil {
			_ = m.store.SaveParkedItem(pCopy)
		}
	})

	loc := ""
	if filePath != "" {
		loc = " (" + shortHomePath(filePath) + ")"
	}
	msg := fmt.Sprintf("📌 Parked %q%s — run /park (or Alt+P) to pick up & discuss", item.Title, loc)
	mt.timeline = append(mt.timeline, TimelineItem{
		Kind:      "system",
		Harness:   mt.task.ActiveHarness,
		Text:      msg,
		Timestamp: now,
	})
	return &item
}

func (m *Manager) writeNoteMarkdownFileLocked(cwd, title string, req *pendingParkRequest, body string, now time.Time) string {
	baseDir := DefaultNotesDir()
	if m.parkedDir != "" {
		baseDir = filepath.Join(filepath.Dir(m.parkedDir), "notes")
	}
	return writeMarkdownBriefFile(baseDir, "dxh note", cwd, title, req, body, now)
}

func (m *Manager) writeParkedMarkdownFileLocked(cwd, title string, req *pendingParkRequest, body string, now time.Time) string {
	baseDir := m.parkedDir
	if baseDir == "" {
		baseDir = DefaultParkedDir()
	}
	return writeMarkdownBriefFile(baseDir, "dxh parked discussion", cwd, title, req, body, now)
}

func writeMarkdownBriefFile(baseDir, headerLabel, cwd, title string, req *pendingParkRequest, body string, now time.Time) string {
	if baseDir == "" {
		return ""
	}
	proj := "general"
	if cwd != "" {
		if b := slugifyName(filepath.Base(cwd)); b != "" {
			proj = b
		}
	}
	dir := filepath.Join(baseDir, proj)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	slug := slugifyName(title)
	if slug == "" {
		slug = "discussion"
	}
	if len(slug) > 48 {
		slug = strings.TrimRight(slug[:48], "-")
	}
	name := fmt.Sprintf("%s-%s.md", now.Format("20060102-150405.000000000"), slug)
	full := filepath.Join(dir, name)

	var b strings.Builder
	fmt.Fprintf(&b, "<!-- %s\n", headerLabel)
	if req.cwd != "" {
		fmt.Fprintf(&b, "cwd: %s\n", req.cwd)
	}
	if req.branch != "" {
		fmt.Fprintf(&b, "branch: %s\n", req.branch)
	}
	if req.sourceHarness != "" {
		fmt.Fprintf(&b, "source: %s (%s)\n", req.sourceHarness, req.sourceTitle)
	}
	fmt.Fprintf(&b, "saved_at: %s\n", now.Format(time.RFC3339))
	b.WriteString("-->\n\n")
	b.WriteString(body)
	if !strings.HasSuffix(body, "\n") {
		b.WriteByte('\n')
	}

	if err := os.WriteFile(full, []byte(b.String()), 0o644); err != nil {
		return ""
	}
	return full
}

// ListParked returns all parked discussion briefs ordered newest-first.
func (m *Manager) ListParked() []core.ParkedItem {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]core.ParkedItem, 0, len(m.parked))
	for _, p := range m.parked {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out
}

// GetParked looks up a parked discussion by exact ID, prefix, or case-insensitive title.
func (m *Manager) GetParked(query string) (core.ParkedItem, bool) {
	q := strings.TrimSpace(query)
	if q == "" {
		return core.ParkedItem{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if p, ok := m.parked[q]; ok {
		return p, true
	}
	qLow := strings.ToLower(q)
	for _, p := range m.parked {
		if strings.HasPrefix(strings.ToLower(p.ID), qLow) || strings.EqualFold(p.Title, q) {
			return p, true
		}
	}
	for _, p := range m.parked {
		if strings.Contains(strings.ToLower(p.Title), qLow) {
			return p, true
		}
	}
	return core.ParkedItem{}, false
}

// DeleteParked deletes a parked discussion from SQLite and removes its saved .md file if present.
func (m *Manager) DeleteParked(id string) error {
	m.mu.Lock()
	item, ok := m.parked[id]
	if ok {
		delete(m.parked, id)
	}
	m.mu.Unlock()

	if err := m.store.DeleteParkedItem(id); err != nil {
		return err
	}
	if ok && item.FilePath != "" {
		_ = os.Remove(item.FilePath)
	}
	m.notify(id, "parked")
	return nil
}

// CreateTaskFromParked spawns a fresh session on any harness (agy, codex, or claude)
// pre-loaded with a parked discussion brief via pendingHandoff so the new agent immediately
// has full context on the first prompt.
func (m *Manager) CreateTaskFromParked(parkedID, name string, harness core.Harness, cwd, model, effort string) (core.Task, error) {
	item, ok := m.GetParked(parkedID)
	if !ok {
		return core.Task{}, fmt.Errorf("parked discussion not found: %s", parkedID)
	}
	if strings.TrimSpace(name) == "" {
		name = item.Title
	}
	if strings.TrimSpace(cwd) == "" {
		cwd = item.Cwd
	}

	task, err := m.CreateTaskWithOptions(name, harness, cwd, model, effort)
	if err != nil {
		return core.Task{}, err
	}

	handoff := buildParkedHandoff(item)
	now := time.Now()
	notice := fmt.Sprintf("📌 Loaded parked discussion %q", item.Title)
	if item.SourceHarness != "" {
		notice += fmt.Sprintf(" (from %s)", item.SourceHarness)
	}
	notice += " — send your direction to continue."

	noteEv := core.Event{
		TaskID:    task.ID,
		RunID:     task.ActiveRunID,
		Harness:   harness,
		Type:      core.EventSystemNote,
		Text:      notice,
		Timestamp: now,
	}
	m.mu.Lock()
	if mt, exists := m.tasks[task.ID]; exists {
		mt.pendingHandoff = handoff
		mt.timeline = append(mt.timeline, TimelineItem{
			Kind:      "system",
			Harness:   harness,
			Text:      notice,
			Timestamp: now,
		})
	}
	m.enqueuePersist(func() { _, _ = m.store.AppendEvent(noteEv) })
	m.mu.Unlock()

	m.notify(task.ID, "task")
	return task, nil
}

func buildParkedHandoff(item core.ParkedItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Continuing from a parked discussion (%q", item.Title)
	if item.SourceHarness != "" {
		fmt.Fprintf(&b, ", originally discussed with %s", item.SourceHarness)
	}
	if item.Branch != "" {
		fmt.Fprintf(&b, ", branch: %s", item.Branch)
	}
	b.WriteString("):\n")
	if item.FilePath != "" {
		fmt.Fprintf(&b, "Brief file: %s\n", item.FilePath)
	}
	b.WriteString("\n---\n")
	b.WriteString(strings.TrimSpace(item.Content))
	b.WriteString("\n---\n")
	return b.String()
}

func unwrapMarkdownFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	nl := strings.IndexByte(s, '\n')
	if nl < 0 {
		return s
	}
	firstLine := strings.TrimSpace(s[:nl])
	lang := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(firstLine, "```")))
	if lang != "" && lang != "markdown" && lang != "md" {
		return s
	}
	rest := strings.TrimSpace(s[nl+1:])
	if strings.HasSuffix(rest, "```") {
		return strings.TrimSpace(strings.TrimSuffix(rest, "```"))
	}
	return s
}

func extractMarkdownTitle(md string) string {
	for _, ln := range strings.Split(md, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "#") {
			h := strings.TrimSpace(strings.TrimLeft(t, "#"))
			h = strings.TrimRight(h, " #")
			h = strings.ReplaceAll(h, "**", "")
			h = strings.ReplaceAll(h, "`", "")
			if h != "" {
				return h
			}
		}
		// Only inspect the first non-empty line for a heading.
		break
	}
	return ""
}

func slugifyName(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func currentGitBranch(cwd string) string {
	if cwd == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", cwd, "rev-parse", "--abbrev-ref", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	b := strings.TrimSpace(string(out))
	if b == "HEAD" {
		return ""
	}
	return b
}

func shortHomePath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}
