package discover

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func writeClaudeSessionJSONL(t *testing.T, dir, sessionID, cwd, prompt string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, sessionID+".jsonl")
	row, _ := json.Marshal(map[string]any{
		"type":      "user",
		"sessionId": sessionID,
		"cwd":       cwd,
		"timestamp": mtime.UTC().Format(time.RFC3339),
		"message":   map[string]any{"role": "user", "content": prompt},
	})
	if err := os.WriteFile(p, append(row, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(p, mtime, mtime)
}

func TestDiscoverClaude_ScopeDirSkipsUnrelatedAndKeepsSubdirsAndWorktrees(t *testing.T) {
	claudeRoot := t.TempDir()
	now := time.Now()

	scopeDir := "/Users/demo/code/dxh"
	// Exact match
	writeClaudeSessionJSONL(t, filepath.Join(claudeRoot, "-Users-demo-code-dxh"), "s-root", scopeDir, "Root task", now.Add(-3*time.Minute))
	// Subdirectory inside scope
	writeClaudeSessionJSONL(t, filepath.Join(claudeRoot, "-Users-demo-code-dxh-internal-tui"), "s-sub", scopeDir+"/internal/tui", "Subdir task", now.Add(-2*time.Minute))
	// Worktree under scope
	writeClaudeSessionJSONL(t, filepath.Join(claudeRoot, "-Users-demo-code-dxh--claude-worktrees-feat"), "s-wt", scopeDir+"/.claude/worktrees/feat", "Worktree task", now.Add(-1*time.Minute))
	// Hyphenated sibling repo (newer mtime! must NOT match or steal LimitPerProv!)
	writeClaudeSessionJSONL(t, filepath.Join(claudeRoot, "-Users-demo-code-dxh-other"), "s-sib", "/Users/demo/code/dxh-other", "Sibling task", now)
	// Completely unrelated repo (pre-filtered before ReadDir!)
	writeClaudeSessionJSONL(t, filepath.Join(claudeRoot, "-Users-demo-code-unrelated"), "s-unrel", "/Users/demo/code/unrelated", "Unrelated task", now)

	list, err := One(context.Background(), core.HarnessClaude, Options{
		ClaudeRootDir: claudeRoot,
		ScopeDir:      scopeDir,
		LimitPerProv:  3,
	})
	if err != nil {
		t.Fatalf("One(claude): %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("got %d sessions (%+v), want 3 (exact + subdir + worktree)", len(list), list)
	}
	gotIDs := map[string]bool{}
	for _, s := range list {
		gotIDs[s.SessionID] = true
	}
	for _, want := range []string{"s-root", "s-sub", "s-wt"} {
		if !gotIDs[want] {
			t.Fatalf("missing expected session %q in %+v", want, gotIDs)
		}
	}
	if gotIDs["s-sib"] || gotIDs["s-unrel"] {
		t.Fatalf("unexpected out-of-scope session in %+v", gotIDs)
	}
}

func TestClaudeProjectDirCouldMatch(t *testing.T) {
	scope := "/Users/demo/code/dxh"
	if !claudeProjectDirCouldMatch("-Users-demo-code-dxh", scope) {
		t.Fatalf("expected exact encoded dir to match")
	}
	if !claudeProjectDirCouldMatch("-Users-demo-code-dxh-internal", scope) {
		t.Fatalf("expected subdir encoded dir to match")
	}
	if !claudeProjectDirCouldMatch("-Users-demo-code-dxh--claude-worktrees-dev", scope) {
		t.Fatalf("expected worktree encoded dir to match")
	}
	if claudeProjectDirCouldMatch("-Users-demo-code-other", scope) {
		t.Fatalf("expected unrelated project dir to be skipped")
	}
}
