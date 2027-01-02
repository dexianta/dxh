package manager

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/dexianta/dxh/internal/core"
)

// extractSessionMentionRefs parses #session and #"Session Name" references from raw user text,
// skipping fenced code blocks, Markdown headings (## / # ), and non-boundary '#' (e.g. C#).
func extractSessionMentionRefs(text string) []string {
	if !strings.ContainsRune(text, '#') {
		return nil
	}
	var refs []string
	seen := make(map[string]bool)
	add := func(ref string) {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return
		}
		key := strings.ToLower(ref)
		if seen[key] {
			return
		}
		seen[key] = true
		refs = append(refs, ref)
	}

	inFence := false
	fenceChar := byte(0)
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			ch := trimmed[0]
			if !inFence {
				inFence = true
				fenceChar = ch
				continue
			}
			if ch == fenceChar {
				inFence = false
				fenceChar = 0
				continue
			}
		}
		if inFence {
			continue
		}

		runes := []rune(line)
		for i := 0; i < len(runes); i++ {
			if runes[i] != '#' {
				continue
			}
			if i > 0 && !unicode.IsSpace(runes[i-1]) {
				continue
			}
			if i+1 >= len(runes) || unicode.IsSpace(runes[i+1]) || runes[i+1] == '#' {
				continue
			}
			if runes[i+1] == '"' {
				// Parse double-quoted session name: #"My Session"
				j := i + 2
				escaped := false
				closed := -1
				for j < len(runes) {
					if escaped {
						escaped = false
					} else if runes[j] == '\\' {
						escaped = true
					} else if runes[j] == '"' {
						closed = j
						break
					}
					j++
				}
				if closed > i+2 {
					rawQuoted := string(runes[i+1 : closed+1])
					if unq, err := strconv.Unquote(rawQuoted); err == nil {
						add(unq)
					} else {
						add(string(runes[i+2 : closed]))
					}
					i = closed
				}
				continue
			}
			j := i + 1
			for j < len(runes) && !unicode.IsSpace(runes[j]) {
				j++
			}
			tok := strings.TrimRight(string(runes[i+1:j]), ",.:;?!)]}'\"`")
			add(tok)
			i = j - 1
		}
	}
	return refs
}

// sessionMentionWireLocked resolves any #session references in rawUserText against live
// non-archived sibling sessions and appends a compact wire-only pointer block so the active
// agent has exact IDs without cluttering the visible user message.
func (m *Manager) sessionMentionWireLocked(mt *managedTask, rawUserText, wire string) string {
	if mt == nil || mt.task.ActiveHarness == core.HarnessWork {
		return wire
	}
	refs := extractSessionMentionRefs(rawUserText)
	if len(refs) == 0 {
		return wire
	}

	curCwd := filepath.Clean(strings.TrimSpace(mt.task.Cwd))
	var resolved []core.Task
	seenID := make(map[string]bool)
	appendTask := func(t core.Task) {
		if seenID[t.ID] {
			return
		}
		seenID[t.ID] = true
		resolved = append(resolved, t)
	}

	for _, ref := range refs {
		// 1. Exact task ID match.
		if other, ok := m.tasks[ref]; ok && other != nil && other.task.ID != mt.task.ID && !other.task.Archived && other.task.ActiveHarness != core.HarnessWork {
			appendTask(other.task)
			continue
		}
		// 2. Exact case-insensitive session name match.
		var matches []core.Task
		for _, other := range m.tasks {
			if other == nil || other.task.ID == mt.task.ID || other.task.Archived || other.task.ActiveHarness == core.HarnessWork {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(other.task.Name), ref) {
				matches = append(matches, other.task)
			}
		}
		if len(matches) == 0 {
			continue
		}
		if len(matches) == 1 {
			appendTask(matches[0])
			continue
		}
		// Prefer a unique match in the same working directory when names collide.
		var sameDir []core.Task
		if curCwd != "" && curCwd != "." {
			for _, cand := range matches {
				if filepath.Clean(strings.TrimSpace(cand.Cwd)) == curCwd {
					sameDir = append(sameDir, cand)
				}
			}
		}
		if len(sameDir) == 1 {
			appendTask(sameDir[0])
			continue
		}
		sort.Slice(matches, func(i, j int) bool {
			if !matches[i].UpdatedAt.Equal(matches[j].UpdatedAt) {
				return matches[i].UpdatedAt.After(matches[j].UpdatedAt)
			}
			return matches[i].ID < matches[j].ID
		})
		for _, cand := range matches[:min(3, len(matches))] {
			appendTask(cand)
		}
	}

	if len(resolved) == 0 {
		return wire
	}
	var b strings.Builder
	b.WriteString(wire)
	b.WriteString("\n\n[dxh session references:")
	for _, t := range resolved {
		label := strings.TrimSpace(t.Name)
		if strings.ContainsAny(label, " \t\r\n\"#") {
			label = strconv.Quote(label)
		}
		fmt.Fprintf(&b, "\n- #%s -> id=%s, harness=%s, state=%s", label, t.ID, t.ActiveHarness, t.State)
		if cwd := core.ShortenHome(t.Cwd); cwd != "" {
			fmt.Fprintf(&b, ", cwd=%s", cwd)
		}
	}
	b.WriteString("\nUse `dxh read <id>` or `dxh send <id>` (or the dxh MCP tools) if you want context from or need to coordinate with a referenced session.]")
	return b.String()
}
