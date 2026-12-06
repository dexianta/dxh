package discover

import (
	"fmt"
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
	// Rewritten in place (same inode — what a delete+recreate can look like on Linux),
	// larger, with no prompt in the bytes past the old size.
	inPlace := claudePromptRow(t, "delta four") + claudeLine(t, claudeAssistant("padding padding padding padding padding padding", "2026-12-01T10:00:05Z"))
	if err := os.WriteFile(p, []byte(inPlace), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LastUserPrompt(core.HarnessClaude, p); got != "delta four" {
		t.Fatalf("rewritten in place: got %q, want %q", got, "delta four")
	}
	// Deleted and recreated, larger, with no prompt in the bytes past the old size.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	body := claudePromptRow(t, "charlie three") + claudeLine(t, claudeAssistant("a long answer that pads the file well past the old size, and then some more padding", "2026-12-01T10:00:05Z"))
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LastUserPrompt(core.HarnessClaude, p); got != "charlie three" {
		t.Fatalf("recreated file: got %q, want %q", got, "charlie three")
	}
}

// /usage must not keep a replaced transcript's records: a file rewritten in place (same
// inode) with different, longer content is parsed from scratch.
func TestUsageCacheNoticesFileRewrittenInPlace(t *testing.T) {
	now := time.Now().UTC()
	root := t.TempDir()
	proj := filepath.Join(root, "-w")
	_ = os.MkdirAll(proj, 0o755)
	asst := func(in int) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"usage":{"input_tokens":%d,"output_tokens":1}}}`+"\n",
			now.Add(-time.Minute).Format(time.RFC3339Nano), in)
	}
	p := filepath.Join(proj, "a.jsonl")
	if err := os.WriteFile(p, []byte(asst(100)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, b7d := scanClaudeLocalUsageIn(root, now); b7d.InputTokens != 100 {
		t.Fatalf("first scan: %+v", b7d)
	}
	if err := os.WriteFile(p, []byte(asst(7)+asst(8)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, b7d := scanClaudeLocalUsageIn(root, now); b7d.InputTokens != 15 || b7d.Messages != 2 {
		t.Fatalf("rewritten file must be parsed from scratch, got %+v", b7d)
	}
}
