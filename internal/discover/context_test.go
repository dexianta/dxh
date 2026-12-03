package discover

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

func TestProbeSessionContext(t *testing.T) {
	dir := t.TempDir()

	// 1. Claude JSONL: latest assistant usage sums input + cache_read + cache_creation.
	claudePath := filepath.Join(dir, "claude.jsonl")
	claudeLog := strings.Join([]string{
		`{"type":"assistant","message":{"model":"claude-sonnet-4-6","usage":{"input_tokens":1000,"cache_read_input_tokens":20000,"cache_creation_input_tokens":4000}}}`,
		`{"type":"assistant","message":{"model":"claude-sonnet-4-6","usage":{"input_tokens":2000,"cache_read_input_tokens":140000,"cache_creation_input_tokens":8000}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(claudePath, []byte(claudeLog), 0o644); err != nil {
		t.Fatal(err)
	}
	sc := ProbeSessionContext(core.HarnessClaude, claudePath, "sonnet")
	if sc.UsedTokens != 150000 || sc.WindowTokens != 200000 || sc.Percent() != 75 || sc.Estimated {
		t.Fatalf("unexpected claude context probe: %+v pct=%d", sc, sc.Percent())
	}

	// 2. Codex JSONL: uses token_count last_token_usage + model_context_window.
	codexPath := filepath.Join(dir, "codex.jsonl")
	codexLog := `{"type":"event_msg","payload":{"type":"token_count","info":{"model_context_window":272000,"last_token_usage":{"input_tokens":136000,"total_tokens":138000}}}}` + "\n"
	if err := os.WriteFile(codexPath, []byte(codexLog), 0o644); err != nil {
		t.Fatal(err)
	}
	sc = ProbeSessionContext(core.HarnessCodex, codexPath, "gpt-5.4")
	if sc.UsedTokens != 136000 || sc.WindowTokens != 272000 || sc.Percent() != 50 || sc.Estimated {
		t.Fatalf("unexpected codex context probe: %+v pct=%d", sc, sc.Percent())
	}

	// 3. Agy JSONL: estimates from post-CHECKPOINT bytes when token counts are omitted.
	agyPath := filepath.Join(dir, "agy.jsonl")
	bigBefore := strings.Repeat("x", 12000)
	afterCkpt := strings.Repeat("y", 4000)
	agyLog := `{"type":"USER_INPUT","content":"` + bigBefore + `"}` + "\n" +
		`{"type":"CHECKPOINT","status":"DONE","content":"compacted"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","content":"` + afterCkpt + `"}` + "\n"
	if err := os.WriteFile(agyPath, []byte(agyLog), 0o644); err != nil {
		t.Fatal(err)
	}
	sc = ProbeSessionContext(core.HarnessAgy, agyPath, "gemini-4-neon")
	if !sc.Estimated || sc.WindowTokens != 1_000_000 || sc.UsedTokens < 900 || sc.UsedTokens > 2000 {
		t.Fatalf("expected agy post-checkpoint estimate ~1000 tokens, got %+v", sc)
	}
}
