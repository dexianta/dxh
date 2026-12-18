package manager

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dexianta/dxh/internal/core"
)

// ParseSubagentCommand checks whether raw is a `/sub ...` or `/side ...` command.
// When ok is true, harness is an optional explicit harness override (agy|codex|claude)
// or defaultHarness when omitted, and prompt is the remaining task text.
func ParseSubagentCommand(raw string, defaultHarness core.Harness) (harness core.Harness, prompt string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", false
	}
	cmd, rest, _ := strings.Cut(trimmed[1:], " ")
	switch strings.ToLower(strings.TrimSpace(cmd)) {
	case "sub", "side":
	default:
		return "", "", false
	}
	harness, prompt = ParseSubagentArgs(rest, defaultHarness)
	return harness, prompt, true
}

// ParseSubagentArgs parses `[agy|codex|claude] <prompt>` for `/sub` / `/side`.
func ParseSubagentArgs(raw string, defaultHarness core.Harness) (harness core.Harness, prompt string) {
	rest := strings.TrimSpace(raw)
	harness = defaultHarness
	if rest == "" {
		return harness, ""
	}
	first, after, hasAfter := strings.Cut(rest, " ")
	if hasAfter {
		if h, ok := core.ParseHarness(first); ok && strings.TrimSpace(after) != "" {
			return h, strings.TrimSpace(after)
		}
	}
	return harness, rest
}

// BuildSubagentName produces a concise, readable name for a spun-off side sub-agent.
func BuildSubagentName(prompt string, attachments []core.Attachment) string {
	clean := core.OneLine(prompt, 42)
	if clean != "" {
		return clean
	}
	switch len(attachments) {
	case 1:
		return "side task [1 image]"
	case 0:
		return "side task"
	default:
		return fmt.Sprintf("side task [%d images]", len(attachments))
	}
}

// SpawnSideSubagent creates a child sub-agent linked to parentTaskID and immediately
// dispatches prompt (+ optional attachments) in parallel without touching, interrupting,
// or distracting the parent session's active turn or conversation history.
func (m *Manager) SpawnSideSubagent(parentTaskID string, harness core.Harness, prompt string, attachments []core.Attachment) (core.Task, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" && len(attachments) == 0 {
		return core.Task{}, errors.New("prompt or image is required for a side sub-agent")
	}

	m.mu.RLock()
	parent, ok := m.tasks[parentTaskID]
	if !ok {
		m.mu.RUnlock()
		return core.Task{}, fmt.Errorf("parent task %q not found", parentTaskID)
	}
	cwd := parent.task.Cwd
	if harness == "" {
		harness = parent.task.ActiveHarness
	}
	m.mu.RUnlock()

	name := BuildSubagentName(prompt, attachments)
	child, err := m.SpawnSession(SpawnRequest{
		CallerTaskID: parentTaskID,
		ParentTaskID: parentTaskID,
		Name:         name,
		Harness:      harness,
		Cwd:          cwd,
	})
	if err != nil {
		return core.Task{}, err
	}

	if len(attachments) > 0 {
		err = m.SendPromptWithAttachments(child.ID, prompt, attachments)
	} else {
		err = m.SendPrompt(child.ID, prompt)
	}
	if err != nil {
		return child, err
	}

	m.AddSystemNote(parentTaskID, fmt.Sprintf("⑂ Started side sub-agent %q (%s) — running in parallel without distracting this thread.", child.Name, child.ActiveHarness))
	return child, nil
}
