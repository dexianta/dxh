package discover

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func claudeToolResult(ts string, size int) map[string]any {
	return map[string]any{"type": "user", "timestamp": ts, "message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "t", "content": strings.Repeat("x", size)}}}}
}

// writeLongClaudeSession writes a session far longer than the old 4000-line parse cap whose
// title, model, last prompt and last answer all change near the end.
func writeLongClaudeSession(t *testing.T, root string) (path string, last time.Time) {
	t.Helper()
	dir := filepath.Join(root, "-Users-me-proj")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	sb.WriteString(claudeLine(t, map[string]any{"type": "custom-title", "customTitle": "Original name", "sessionId": "long1"}))
	first := claudeUser("start the long job", "2026-11-01T00:00:00Z", map[string]any{"cwd": "/Users/me/proj", "sessionId": "long1"})
	sb.WriteString(claudeLine(t, first))
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 3000; i++ {
		ts := base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
		sb.WriteString(claudeLine(t, claudeUser(fmt.Sprintf("step %d", i), ts, nil)))
		sb.WriteString(claudeLine(t, claudeAssistant(fmt.Sprintf("done %d.", i), ts)))
		if i%100 == 0 {
			sb.WriteString(claudeLine(t, map[string]any{"type": "custom-title", "customTitle": "Original name", "sessionId": "long1"}))
		}
	}
	// Late /rename, then a final exchange separated from the prompt by a lot of tool output.
	sb.WriteString(claudeLine(t, map[string]any{"type": "custom-title", "customTitle": "Renamed late", "sessionId": "long1"}))
	last = base.Add(10 * 24 * time.Hour)
	sb.WriteString(claudeLine(t, claudeUser("final question please", last.Add(-time.Hour).Format(time.RFC3339), nil)))
	for i := 0; i < 30; i++ {
		sb.WriteString(claudeLine(t, claudeToolResult(last.Add(-time.Hour).Format(time.RFC3339), 40_000)))
	}
	sb.WriteString(claudeLine(t, claudeUser("<task-notification>\n<task-id>b9</task-id>\n</task-notification>", last.Add(-time.Minute).Format(time.RFC3339), nil)))
	final := claudeAssistant("All done. Should I push the branch?", last.Format(time.RFC3339))
	final["message"].(map[string]any)["model"] = "claude-newer"
	sb.WriteString(claudeLine(t, final))
	sb.WriteString(claudeLine(t, map[string]any{"type": "last-prompt", "lastPrompt": "final question please", "sessionId": "long1"}))
	path = filepath.Join(dir, "long1.jsonl")
	if err := os.WriteFile(path, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(path, old, old)
	return path, last
}

func TestDiscoverClaudeLongSessionUsesTail(t *testing.T) {
	root := t.TempDir()
	_, last := writeLongClaudeSession(t, root)

	list, err := One(context.Background(), core.HarnessClaude, Options{ClaudeRootDir: root})
	if err != nil || len(list) != 1 {
		t.Fatalf("discover: %v, %d sessions", err, len(list))
	}
	s := list[0]
	if s.Title != "Renamed late" {
		t.Errorf("title = %q, want the late /rename", s.Title)
	}
	if !s.UpdatedAt.Equal(last) {
		t.Errorf("UpdatedAt = %v, want last message %v", s.UpdatedAt, last)
	}
	if s.Model != "claude-newer" {
		t.Errorf("model = %q", s.Model)
	}
	if !s.NeedsReply || !strings.Contains(s.Summary, "Should I push") {
		t.Errorf("needsReply=%v summary=%q", s.NeedsReply, s.Summary)
	}
	if s.PromptPreview != "final question please" {
		t.Errorf("prompt preview = %q", s.PromptPreview)
	}
	if s.Cwd != "/Users/me/proj" || s.SessionID != "long1" {
		t.Errorf("cwd/id = %q / %q", s.Cwd, s.SessionID)
	}
}

func TestClaudeCatalogNewerPromptHidesOlderAnswer(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "p")
	_ = os.MkdirAll(dir, 0o755)
	body := claudeLine(t, claudeUser("first", "2026-12-01T10:00:00Z", map[string]any{"cwd": "/w"})) +
		claudeLine(t, claudeAssistant("Want me to continue?", "2026-12-01T10:00:05Z")) +
		claudeLine(t, claudeUser("yes go on", "2026-12-01T10:01:00Z", nil)) +
		claudeLine(t, claudeUser("[Request interrupted by user]", "2026-12-01T10:01:30Z", nil))
	p := filepath.Join(dir, "s.jsonl")
	_ = os.WriteFile(p, []byte(body), 0o644)
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(p, old, old)
	list, _ := One(context.Background(), core.HarnessClaude, Options{ClaudeRootDir: root})
	if len(list) != 1 {
		t.Fatalf("got %d sessions", len(list))
	}
	if list[0].NeedsReply {
		t.Errorf("an answered question must not be flagged as needing a reply")
	}
	if list[0].PromptPreview != "yes go on" {
		t.Errorf("preview = %q", list[0].PromptPreview)
	}
}

func TestLastUserPromptDeepAndIncremental(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.jsonl")
	body := claudeLine(t, claudeUser("older prompt", "2026-12-01T10:00:00Z", nil)) +
		claudeLine(t, claudeUser("the real latest prompt", "2026-12-01T10:01:00Z", nil))
	for i := 0; i < 40; i++ { // ~1.6 MB of tool output after the prompt
		body += claudeLine(t, claudeToolResult("2026-12-01T10:02:00Z", 40_000))
	}
	body += claudeLine(t, claudeUser("<task-notification><task-id>z</task-id></task-notification>", "2026-12-01T10:03:00Z", nil))
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := QuickTailPeek(core.HarnessClaude, p).LastUser; got == "the real latest prompt" {
		t.Fatalf("test setup: the 64KB peek window should not reach the prompt")
	}
	if got := LastUserPrompt(core.HarnessClaude, p); got != "the real latest prompt" {
		t.Fatalf("LastUserPrompt = %q", got)
	}

	appendLine := func(row map[string]any) {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(claudeLine(t, row))
		_ = f.Close()
	}
	appendLine(claudeToolResult("2026-12-01T10:04:00Z", 100))
	if got := LastUserPrompt(core.HarnessClaude, p); got != "the real latest prompt" {
		t.Fatalf("after appending tool output: %q", got)
	}
	appendLine(claudeUser("brand new prompt", "2026-12-01T10:05:00Z", nil))
	if got := LastUserPrompt(core.HarnessClaude, p); got != "brand new prompt" {
		t.Fatalf("after appending a prompt: %q", got)
	}
}

func TestLastUserPromptCodexSkipsInjectedRows(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rollout.jsonl")
	ri := func(texts ...string) string {
		var parts []string
		for _, tx := range texts {
			parts = append(parts, fmt.Sprintf(`{"type":"input_text","text":%q}`, tx))
		}
		return `{"type":"response_item","payload":{"type":"message","role":"user","content":[` + strings.Join(parts, ",") + `]}}` + "\n"
	}
	body := ri("first ask") +
		ri(`<image name=[Image #1] path="/tmp/a.png">`, "</image>", "does this look right: [Image #1]") +
		ri("# AGENTS.md instructions for /w\n\n<INSTRUCTIONS>x</INSTRUCTIONS>") +
		ri("<environment_context>\n  <cwd>/w</cwd>\n</environment_context>")
	_ = os.WriteFile(p, []byte(body), 0o644)
	if got := LastUserPrompt(core.HarnessCodex, p); got != "does this look right: [Image #1]" {
		t.Fatalf("codex last prompt = %q", got)
	}
}

func TestScanLinesReverse(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.jsonl")
	var lines []string
	for i := 0; i < 2000; i++ {
		lines = append(lines, fmt.Sprintf("line-%d-%s", i, strings.Repeat("y", i%700)))
	}
	_ = os.WriteFile(p, []byte(strings.Join(lines, "\n")), 0o644) // no trailing newline
	var got []string
	res, err := scanLinesReverse(context.Background(), p, 0, 0, func(l []byte) bool {
		got = append(got, string(l))
		return true
	})
	if err != nil || len(got) != len(lines) {
		t.Fatalf("err=%v got %d lines", err, len(got))
	}
	for i := range got {
		if got[i] != lines[len(lines)-1-i] {
			t.Fatalf("line %d mismatch", i)
		}
	}
	if res.read != res.size {
		t.Fatalf("read %d of %d", res.read, res.size)
	}
	// Bounded: never reports a line cut by the byte limit, and stops early on false.
	got = nil
	_, _ = scanLinesReverse(context.Background(), p, 0, 10_000, func(l []byte) bool {
		got = append(got, string(l))
		return true
	})
	for _, g := range got {
		if !strings.HasPrefix(g, "line-") {
			t.Fatalf("partial line reported: %.20q", g)
		}
	}
	n := 0
	_, _ = scanLinesReverse(context.Background(), p, 0, 0, func([]byte) bool { n++; return n < 3 })
	if n != 3 {
		t.Fatalf("early stop: %d calls", n)
	}
}
