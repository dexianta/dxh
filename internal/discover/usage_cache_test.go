package discover

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func TestDailyUsageAcrossCodexClaudeAgyAndDedup(t *testing.T) {
	// Anchor at local noon so offsets of -1h, -24h, -10d stay cleanly on distinct local dates.
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	todayKey := now.Format("2006-01-02")
	yestKey := now.AddDate(0, 0, -1).Format("2006-01-02")
	day10Key := now.AddDate(0, 0, -10).Format("2006-01-02")

	// 1. Codex: monotonic delta of total_token_usage, duplicate skipping, uncached input split,
	//    and rate-limit fallback extraction.
	codexRoot := t.TempDir()
	future := now.Add(48 * time.Hour).Unix()
	codexBody := strings.Join([]string{
		// Step 1 on day -10: input=1000 (incl 400 cached) -> uncached=600, out=100, cache=400 (total=1100)
		fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1000,"output_tokens":100,"cached_input_tokens":400},"last_token_usage":{"input_tokens":1000,"output_tokens":100,"cached_input_tokens":400}}}}`,
			now.AddDate(0, 0, -10).Format(time.RFC3339Nano)),
		// Duplicate cumulative total -> must be skipped!
		fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1000,"output_tokens":100,"cached_input_tokens":400},"last_token_usage":{"input_tokens":1000,"output_tokens":100,"cached_input_tokens":400}}}}`,
			now.AddDate(0, 0, -10).Add(time.Second).Format(time.RFC3339Nano)),
		// Step 2 today (-1h): delta rawIn=2000, dCache=1500 -> uncached=500, dOut=200, dCache=1500 (total=2200)
		fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":3000,"output_tokens":300,"cached_input_tokens":1900},"last_token_usage":{"input_tokens":2000,"output_tokens":200,"cached_input_tokens":1500}},"rate_limits":{"limit_id":"codex","primary":{"used_percent":12,"window_minutes":300,"resets_at":%d},"plan_type":"prolite"}}}`,
			now.Add(-time.Hour).Format(time.RFC3339Nano), future),
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(codexRoot, "rollout-1.jsonl"), []byte(codexBody), 0o644); err != nil {
		t.Fatal(err)
	}

	cb5, cb7, cDaily, cFB := scanCodexLocalUsageIn(codexRoot, now, nil, false)
	if len(cDaily) != UsageDailyDays {
		t.Fatalf("codex daily len = %d, want %d", len(cDaily), UsageDailyDays)
	}
	// 5h & 7d must ONLY include step 2 (not step 1 from 10 days ago!).
	wantC5 := core.LocalUsageBucket{InputTokens: 500, OutputTokens: 200, CacheTokens: 1500, Messages: 1, Sessions: 1}
	if cb5 != wantC5 || cb7 != wantC5 {
		t.Fatalf("codex 5h=%+v 7d=%+v, want %+v", cb5, cb7, wantC5)
	}
	if cFB.Plan != "prolite" || len(cFB.Windows) != 1 {
		t.Fatalf("codex fallback rate_limits = %+v", cFB)
	}
	byDate := map[string]core.DailyTokenUsage{}
	for _, d := range cDaily {
		byDate[d.Date] = d
	}
	if got := byDate[day10Key]; got.InputTokens != 600 || got.OutputTokens != 100 || got.CacheTokens != 400 || got.TotalTokens() != 1100 || got.Messages != 1 || got.Sessions != 1 {
		t.Fatalf("codex day-10 = %+v", got)
	}
	if got := byDate[todayKey]; got.InputTokens != 500 || got.OutputTokens != 200 || got.CacheTokens != 1500 || got.TotalTokens() != 2200 || got.Messages != 1 || got.Sessions != 1 {
		t.Fatalf("codex today = %+v", got)
	}

	// 2. Claude: multi-block rows sharing message.id are deduplicated (not double-counted),
	//    and daily cost deltas are attributed to the right day.
	claudeRoot := t.TempDir()
	claudeBody := strings.Join([]string{
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"msg_1","usage":{"input_tokens":100,"output_tokens":50,"cache_read_input_tokens":400,"cache_creation_input_tokens":100}}}`,
			now.AddDate(0, 0, -1).Format(time.RFC3339Nano)),
		// Duplicate content block for msg_1 (exact same usage) -> must NOT double-count!
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"msg_1","usage":{"input_tokens":100,"output_tokens":50,"cache_read_input_tokens":400,"cache_creation_input_tokens":100}}}`,
			now.AddDate(0, 0, -1).Add(time.Second).Format(time.RFC3339Nano)),
		// Final block for msg_1 where output_tokens grew from 50 -> 80 -> add ONLY +30 output delta, 0 extra messages!
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"msg_1","usage":{"input_tokens":100,"output_tokens":80,"cache_read_input_tokens":400,"cache_creation_input_tokens":100}}}`,
			now.AddDate(0, 0, -1).Add(2*time.Second).Format(time.RFC3339Nano)),
		fmt.Sprintf(`{"type":"cost-state","timestamp":%q,"totalCostUSD":2.50}`, now.AddDate(0, 0, -1).Format(time.RFC3339Nano)),
		fmt.Sprintf(`{"type":"assistant","timestamp":%q,"message":{"id":"msg_2","usage":{"input_tokens":20,"output_tokens":10,"cache_read_input_tokens":70,"cache_creation_input_tokens":0}}}`,
			now.Add(-30*time.Minute).Format(time.RFC3339Nano)),
		fmt.Sprintf(`{"type":"cost-state","timestamp":%q,"totalCostUSD":3.25}`, now.Add(-30*time.Minute).Format(time.RFC3339Nano)),
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(claudeRoot, "sess.jsonl"), []byte(claudeBody), 0o644); err != nil {
		t.Fatal(err)
	}

	cl5, cl7, clDaily := scanClaudeLocalUsageDailyIn(claudeRoot, now, nil, false)
	if cl5.InputTokens != 20 || cl5.OutputTokens != 10 || cl5.CacheTokens != 70 {
		t.Fatalf("claude 5h = %+v", cl5)
	}
	if cl7.InputTokens != 120 || cl7.OutputTokens != 90 || cl7.CacheTokens != 570 || cl7.CostUSD != 3.25 {
		t.Fatalf("claude 7d = %+v", cl7)
	}
	clByDate := map[string]core.DailyTokenUsage{}
	for _, d := range clDaily {
		clByDate[d.Date] = d
	}
	if got := clByDate[yestKey]; got.InputTokens != 100 || got.OutputTokens != 80 || got.CacheTokens != 500 || got.Messages != 1 || got.CostUSD != 2.50 {
		t.Fatalf("claude yesterday = %+v", got)
	}
	if got := clByDate[todayKey]; got.InputTokens != 20 || got.OutputTokens != 10 || got.CacheTokens != 70 || got.Messages != 1 || got.CostUSD != 0.75 {
		t.Fatalf("claude today = %+v", got)
	}
}

func TestClaudeMissingTimestampUsesFileModAndConcurrentDiskSave(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)
	oldMod := now.AddDate(0, 0, -3)
	oldDayKey := oldMod.Format("2006-01-02")
	todayKey := now.Format("2006-01-02")

	root := t.TempDir()
	p := filepath.Join(root, "old.jsonl")
	body := `{"type":"assistant","message":{"id":"msg_old","usage":{"input_tokens":50,"output_tokens":25,"cache_read_input_tokens":10}}}` + "\n"
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, oldMod, oldMod); err != nil {
		t.Fatal(err)
	}

	b5, b7, daily := scanClaudeLocalUsageDailyIn(root, now, &usageCache{files: make(map[string]*usageFile)}, false)
	if b5.Messages != 0 || b7.Messages != 1 || b7.InputTokens != 50 {
		t.Fatalf("missing-timestamp row should attribute to fileMod (-3d), got 5h=%+v 7d=%+v", b5, b7)
	}
	byDate := map[string]core.DailyTokenUsage{}
	for _, d := range daily {
		byDate[d.Date] = d
	}
	if byDate[oldDayKey].InputTokens != 50 || byDate[todayKey].InputTokens != 0 {
		t.Fatalf("expected tokens on %s, not %s: old=%+v today=%+v", oldDayKey, todayKey, byDate[oldDayKey], byDate[todayKey])
	}

	// Concurrent disk cache saves must not collide on a shared temp filename.
	snap := usageCacheDisk{
		Version: 1,
		Files: map[string]usageFileDisk{
			p: {
				ModUnix:  oldMod.UnixNano(),
				Size:     int64(len(body)),
				Complete: int64(len(body)),
				SeenMsgs: map[string]usageTuple{"msg_old": {In: 50, Out: 25, CacheToks: 10}},
			},
		},
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			saveUsageCacheDisk("test-concurrent", snap)
		}()
	}
	wg.Wait()

	reloaded := &usageCache{files: make(map[string]*usageFile), diskKey: "test-concurrent"}
	reloaded.loadFromDiskLocked()
	entry := reloaded.files[p]
	if entry == nil || len(entry.seenOrder) != 1 || entry.seenOrder[0] != "msg_old" {
		t.Fatalf("reloaded disk entry missing seenOrder: %+v", entry)
	}
	leftovers, _ := filepath.Glob(filepath.Join(home, ".dxh", ".usage-scan-*.tmp"))
	if len(leftovers) != 0 {
		t.Fatalf("leftover temp files after concurrent saves: %v", leftovers)
	}
}
