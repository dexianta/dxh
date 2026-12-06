package discover

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

func writeTranscript(t *testing.T, rows ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(rows, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	return p
}

// Rows as current Claude Code writes them: conversation rows interleaved with bookkeeping.
const (
	rowUser       = `{"type":"user","message":{"role":"user","content":"fix the bug"}}`
	rowToolUse    = `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}}]}}`
	rowAnswer     = `{"type":"assistant","message":{"content":[{"type":"text","text":"Done — fixed."}]}}`
	rowAPIReq     = `{"type":"api-request","requestId":"r1"}`
	rowDataFlow   = `{"type":"data-flow-records","records":[]}`
	rowAttachment = `{"type":"attachment","attachment":{"type":"queued_command"}}`
	rowLastPrompt = `{"type":"last-prompt","prompt":"fix the bug"}`
	rowTurnDur    = `{"type":"system","subtype":"turn_duration","durationMs":12000}`
	rowAway       = `{"type":"system","subtype":"away_summary","content":"…"}`
)

func TestClaudeActivityIgnoresBookkeepingRows(t *testing.T) {
	cases := []struct {
		name   string
		rows   []string
		active bool
	}{
		{"tool running then bookkeeping", []string{rowUser, rowToolUse, rowAPIReq, rowDataFlow, rowAttachment, rowLastPrompt}, true},
		{"prompt sent, model thinking", []string{rowUser, rowAPIReq, rowDataFlow}, true},
		{"turn finished", []string{rowUser, rowAnswer, rowTurnDur, rowAway, rowDataFlow}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			active, note := ProbeTranscriptActivity(core.HarnessClaude, writeTranscript(t, tc.rows...))
			if active != tc.active {
				t.Fatalf("active=%v (%q), want %v", active, note, tc.active)
			}
		})
	}
}
