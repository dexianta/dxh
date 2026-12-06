package discover

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestLocalUsageScansAreIncremental(t *testing.T) {
	now := time.Now().UTC()
	root := t.TempDir()
	proj := filepath.Join(root, "-w")
	_ = os.MkdirAll(proj, 0o755)
	asst := func(ago time.Duration, in, out, cr, cc int) string {
		return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d}}}`+"\n",
			now.Add(-ago).Format(time.RFC3339Nano), in, out, cr, cc)
	}
	p1 := filepath.Join(proj, "a.jsonl")
	body := asst(time.Hour, 10, 20, 1, 2) + // 5h + 7d
		asst(48*time.Hour, 100, 200, 0, 0) + // 7d only
		asst(10*24*time.Hour, 9999, 9999, 0, 0) + // too old
		`{"type":"cost-state","totalCostUSD":1.5}` + "\n" +
		`{"type":"user","message":{"content":"no usage here"}}` + "\n"
	if err := os.WriteFile(p1, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	b5h, b7d := scanClaudeLocalUsageIn(root, now)
	want7d := core.LocalUsageBucket{InputTokens: 110, OutputTokens: 220, CacheTokens: 3, Messages: 2, Sessions: 1, CostUSD: 1.5}
	want5h := core.LocalUsageBucket{InputTokens: 10, OutputTokens: 20, CacheTokens: 3, Messages: 1, Sessions: 1}
	if b7d != want7d || b5h != want5h {
		t.Fatalf("first scan: 5h=%+v 7d=%+v", b5h, b7d)
	}

	// Unchanged files are not read again.
	before := usageBytesParsed.Load()
	if b5h2, b7d2 := scanClaudeLocalUsageIn(root, now); b5h2 != b5h || b7d2 != b7d {
		t.Fatalf("cached scan changed totals: %+v %+v", b5h2, b7d2)
	}
	if got := usageBytesParsed.Load() - before; got != 0 {
		t.Fatalf("unchanged transcript re-read %d bytes", got)
	}

	// Appends are parsed alone; a half-written line waits until it is complete.
	add := asst(time.Minute, 1, 2, 0, 0)
	f, _ := os.OpenFile(p1, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(add + add[:20])
	_ = f.Close()
	before = usageBytesParsed.Load()
	b5h, b7d = scanClaudeLocalUsageIn(root, now)
	if got := usageBytesParsed.Load() - before; got != int64(len(add)) {
		t.Fatalf("append scan read %d bytes, want %d", got, len(add))
	}
	if b7d.Messages != 3 || b5h.InputTokens != 11 || b5h.OutputTokens != 22 {
		t.Fatalf("after append: 5h=%+v 7d=%+v", b5h, b7d)
	}
	f, _ = os.OpenFile(p1, os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(add[20:])
	_ = f.Close()
	if _, b7d = scanClaudeLocalUsageIn(root, now); b7d.Messages != 4 || b7d.InputTokens != 112 {
		t.Fatalf("completed line not counted once: %+v", b7d)
	}

	// Rewritten (shrunk) files are rescanned from scratch.
	_ = os.WriteFile(p1, []byte(asst(time.Hour, 5, 5, 0, 0)), 0o644)
	if _, b7d = scanClaudeLocalUsageIn(root, now); b7d.Messages != 1 || b7d.InputTokens != 5 || b7d.CostUSD != 0 {
		t.Fatalf("after rewrite: %+v", b7d)
	}
}

func TestAgyLocalUsageScan(t *testing.T) {
	now := time.Now().UTC()
	brain := t.TempDir()
	logs := filepath.Join(brain, "s1", ".system_generated", "logs")
	_ = os.MkdirAll(logs, 0o755)
	body := fmt.Sprintf(`{"type":"PLANNER_RESPONSE","created_at":%q,"input_tokens":7,"output_tokens":3,"cache_read_tokens":2}`+"\n", now.Add(-time.Hour).Format(time.RFC3339Nano)) +
		fmt.Sprintf(`{"type":"PLANNER_RESPONSE","created_at":%q,"input_tokens":70,"output_tokens":30}`+"\n", now.Add(-30*time.Hour).Format(time.RFC3339Nano))
	_ = os.WriteFile(filepath.Join(logs, "transcript.jsonl"), []byte(body), 0o644)
	b5h, b7d := scanAgyLocalUsageIn(brain, now)
	if b7d != (core.LocalUsageBucket{InputTokens: 77, OutputTokens: 33, CacheTokens: 2, Messages: 2, Sessions: 1}) ||
		b5h != (core.LocalUsageBucket{InputTokens: 7, OutputTokens: 3, CacheTokens: 2, Messages: 1, Sessions: 1}) {
		t.Fatalf("agy usage 5h=%+v 7d=%+v", b5h, b7d)
	}
}
