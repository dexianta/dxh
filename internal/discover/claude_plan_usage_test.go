package discover

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// Trimmed from a real `get_usage` control_response (claude 2.1.x, Max plan).
const claudeGetUsageSample = `{"session":{"total_cost_usd":0},"subscription_type":"max","rate_limits_available":true,
"rate_limits":{"five_hour":null,"seven_day":{"utilization":48,"utilization_precise":47.8,"resets_at":"2099-12-11T10:00:00.170726+00:00"},
"seven_day_opus":null,"seven_day_sonnet":null,"pace":null,"extra_usage":{"is_enabled":false},
"limits":[{"kind":"weekly_all","group":"weekly","percent":48,"resets_at":"2099-12-11T10:00:00.170726+00:00","scope":null,"is_active":true,"percent_precise":47.8},
{"kind":"weekly_scoped","group":"weekly","percent":6,"resets_at":"2099-12-11T10:00:00.170896+00:00","scope":{"model":{"id":null,"display_name":"Fable"},"surface":null},"is_active":false,"percent_precise":5.1}],
"spend":{"percent":0}}}`

func TestParseClaudePlanUsage(t *testing.T) {
	pu, err := parseClaudePlanUsage([]byte(claudeGetUsageSample))
	if err != nil {
		t.Fatal(err)
	}
	if pu.plan != "max" {
		t.Fatalf("plan = %q", pu.plan)
	}
	got := map[string]core.UsageWindow{}
	for _, w := range pu.windows {
		got[w.Label] = w
	}
	if w := got["Weekly"]; !w.HasPercent || w.UsedPercent != 47.8 || w.WindowMins != 10080 || w.ResetsAt.IsZero() {
		t.Fatalf("Weekly window = %+v", w)
	}
	if w := got["Weekly Fable"]; !w.HasPercent || w.UsedPercent != 5.1 {
		t.Fatalf("per-model weekly window = %+v", w)
	}
	if _, ok := got["5h"]; ok {
		t.Fatalf("a null five_hour must not produce a window")
	}
}

func TestFetchClaudeUsageUsesThrottledProbe(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	calls := 0
	orig, origInt := probeClaudePlanUsage, claudeUsageProbeInterval
	probeClaudePlanUsage = func(context.Context) (claudePlanUsage, error) {
		calls++
		return parseClaudePlanUsage([]byte(claudeGetUsageSample))
	}
	claudeUsageProbeInterval = time.Hour
	claudeProbeState.Lock()
	claudeProbeState.last = time.Time{}
	claudeProbeState.Unlock()
	defer func() { probeClaudePlanUsage, claudeUsageProbeInterval = orig, origInt }()

	u := fetchClaudeUsage(context.Background(), core.ProviderUsage{})
	if calls != 1 || u.Plan != "max" || u.Source != "claude usage" || len(u.Windows) == 0 || !u.Windows[0].HasPercent {
		t.Fatalf("first fetch should probe and report plan usage: calls=%d %+v", calls, u)
	}
	// Within the interval: no new claude process; the cached windows are kept.
	u2 := fetchClaudeUsage(context.Background(), u)
	if calls != 1 || len(u2.Windows) == 0 || !u2.Windows[0].HasPercent {
		t.Fatalf("second fetch must reuse the cached result without probing: calls=%d %+v", calls, u2)
	}
}

// A status-only update for the same window (Claude's rate_limit_event far from a limit)
// keeps the measured percentage; a new window period does not inherit it.
func TestMergeKeepsPercentForStatusOnlyUpdate(t *testing.T) {
	now := time.Now()
	resets := now.Add(48 * time.Hour)
	measured := []core.UsageWindow{{Label: "Weekly", WindowMins: 10080, UsedPercent: 47.8, HasPercent: true, ResetsAt: resets}}
	got := MergeUsageWindows(measured, []core.UsageWindow{{Label: "Weekly", WindowMins: 10080, Status: "allowed", ResetsAt: resets.Add(time.Second)}}, now)
	if len(got) != 1 || !got[0].HasPercent || got[0].UsedPercent != 47.8 || got[0].Status != "allowed" {
		t.Fatalf("status-only update blanked the percentage: %+v", got)
	}
	next := MergeUsageWindows(measured, []core.UsageWindow{{Label: "Weekly", WindowMins: 10080, Status: "allowed", ResetsAt: resets.Add(7 * 24 * time.Hour)}}, now)
	if next[0].HasPercent {
		t.Fatalf("a new window period must not inherit the old percentage: %+v", next)
	}
}

func TestRunClaudeControlProbeBoundsStubbornChildOnReturn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix signal semantics")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	script := `#!/bin/sh
trap '' TERM
read _line
printf '{"type":"control_response","response":{"subtype":"success","request_id":"dxh-get_usage","response":{"subscription_type":"max","rate_limits_available":false}}}\n'
sleep 30
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	start := time.Now()
	raw, err := runClaudeControlProbe(context.Background(), "get_usage")
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("expected non-empty response")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("probe waited %v on SIGTERM-ignoring child (want <= ~500ms WaitDelay)", elapsed)
	}

	// Also verify caller cancellation unblocks promptly when a silent child ignores SIGTERM.
	silentScript := `#!/bin/sh
trap '' TERM
sleep 30
`
	if err := os.WriteFile(bin, []byte(silentScript), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start = time.Now()
	if _, err := runClaudeControlProbe(ctx, "get_usage"); err == nil {
		t.Fatal("expected cancellation error on silent child")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("cancelled probe hung %v on silent SIGTERM-ignoring child", elapsed)
	}
}
