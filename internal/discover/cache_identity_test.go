package discover

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func claudePromptRow(t *testing.T, text string) string {
	t.Helper()
	return claudeLine(t, claudeUser(text, "2026-12-01T10:00:00Z", nil))
}

// The last-prompt cache must not serve a replaced transcript's old prompt: same size
// rewritten in place, or deleted and recreated larger.
func TestLastUserPromptNoticesReplacedFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.jsonl")
	if err := os.WriteFile(p, []byte(claudePromptRow(t, "alpha one")), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LastUserPrompt(core.HarnessClaude, p); got != "alpha one" {
		t.Fatalf("got %q", got)
	}
	// Same size, different content and mtime.
	if err := os.WriteFile(p, []byte(claudePromptRow(t, "bravo one")), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(p, later, later)
	if got := LastUserPrompt(core.HarnessClaude, p); got != "bravo one" {
		t.Fatalf("same-size rewrite: got %q, want %q", got, "bravo one")
	}
	// Deleted and recreated, larger, with no prompt in the bytes past the old size.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	body := claudePromptRow(t, "charlie three") + claudeLine(t, claudeAssistant("a long answer that pads the file well past the old size", "2026-12-01T10:00:05Z"))
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LastUserPrompt(core.HarnessClaude, p); got != "charlie three" {
		t.Fatalf("recreated file: got %q, want %q", got, "charlie three")
	}
}
