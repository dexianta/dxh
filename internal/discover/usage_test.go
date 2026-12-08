package discover

import (
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func TestParseCodexRateLimitsJSON(t *testing.T) {
	future := time.Now().Add(6 * 24 * time.Hour).Unix()
	raw := []byte(`{
		"ordinaryUsageAllowed": true,
		"rateLimits": {
			"limitId": "codex",
			"primary": {"usedPercent": 12.5, "windowDurationMins": 300, "resetsAt": ` + formatInt64(future) + `},
			"secondary": {"usedPercent": 48, "windowDurationMins": 10080, "resetsAt": ` + formatInt64(future) + `},
			"credits": {"hasCredits": false, "unlimited": false, "balance": "0"},
			"planType": "prolite"
		},
		"rateLimitResetCredits": {"availableCount": 2}
	}`)

	u, ok := ParseCodexRateLimitsJSON(raw)
	if !ok {
		t.Fatalf("expected ParseCodexRateLimitsJSON to succeed")
	}
	if u.Plan != "prolite" || u.ResetCredits != 2 {
		t.Fatalf("unexpected plan/resetCredits: %+v", u)
	}
	if len(u.Windows) != 2 {
		t.Fatalf("expected 2 windows (5h + Weekly), got %+v", u.Windows)
	}
	if u.Windows[0].Label != "5h" || u.Windows[0].UsedPercent != 12.5 {
		t.Fatalf("unexpected primary window: %+v", u.Windows[0])
	}
	if u.Windows[1].Label != "Weekly" || u.Windows[1].UsedPercent != 48 {
		t.Fatalf("unexpected secondary window: %+v", u.Windows[1])
	}

	// Verify snake_case rollout session log fallback parses cleanly too.
	snakeRaw := []byte(`{
		"limit_id": "codex",
		"primary": {"used_percent": 31.0, "window_minutes": 10080, "resets_at": ` + formatInt64(future) + `},
		"plan_type": "plus"
	}`)
	u2, ok := ParseCodexRateLimitsJSON(snakeRaw)
	if !ok || u2.Plan != "plus" || len(u2.Windows) != 1 || u2.Windows[0].Label != "Weekly" || u2.Windows[0].UsedPercent != 31 {
		t.Fatalf("unexpected snake_case parse result: ok=%v u=%+v", ok, u2)
	}
}

func TestParseClaudeRateLimitJSON(t *testing.T) {
	future := time.Now().Add(4 * time.Hour).Unix()
	raw := []byte(`{
		"status": "allowed_warning",
		"rateLimitType": "seven_day",
		"utilization": 0.72,
		"resetsAt": ` + formatInt64(future) + `
	}`)
	w, ok := ParseClaudeRateLimitJSON(raw)
	if !ok {
		t.Fatalf("expected ParseClaudeRateLimitJSON to succeed")
	}
	if w.Label != "Weekly" || !w.HasPercent || w.UsedPercent < 71.9 || w.UsedPercent > 72.1 || w.Status != "allowed_warning" {
		t.Fatalf("unexpected claude window: %+v", w)
	}
	if w.ResetsAt.Unix() != future {
		t.Fatalf("expected resetsAt=%d, got %d", future, w.ResetsAt.Unix())
	}
}

func TestMergeUsageWindows(t *testing.T) {
	now := time.Now()
	existing := []core.UsageWindow{
		{Label: "Weekly", WindowMins: 10080, UsedPercent: 20, HasPercent: true, ResetsAt: now.Add(48 * time.Hour)},
		{Label: "Expired", WindowMins: 300, UsedPercent: 99, HasPercent: true, ResetsAt: now.Add(-10 * time.Minute)},
	}
	incoming := []core.UsageWindow{
		{Label: "5h", WindowMins: 300, UsedPercent: 15, HasPercent: true, ResetsAt: now.Add(3 * time.Hour)},
		{Label: "Weekly", WindowMins: 10080, UsedPercent: 25, HasPercent: true, ResetsAt: now.Add(48 * time.Hour)},
	}
	merged := MergeUsageWindows(existing, incoming, now)
	if len(merged) != 2 {
		t.Fatalf("expected 2 non-expired windows, got %+v", merged)
	}
	if merged[0].Label != "5h" || merged[0].UsedPercent != 15 {
		t.Fatalf("expected 5h first, got %+v", merged[0])
	}
	if merged[1].Label != "Weekly" || merged[1].UsedPercent != 25 {
		t.Fatalf("expected updated Weekly second, got %+v", merged[1])
	}

	// Primary windows always sort ahead of prefixed/named extra pools even when shorter.
	withExtras := MergeUsageWindows(nil, []core.UsageWindow{
		{Label: "3P Weekly", WindowMins: 10080, UsedPercent: 0, HasPercent: true},
		{Label: "Weekly", WindowMins: 10080, UsedPercent: 23, HasPercent: true, ResetsAt: now.Add(48 * time.Hour)},
		{Label: "3P 5h", WindowMins: 300, UsedPercent: 0, HasPercent: true},
		{Label: "5h", WindowMins: 300, UsedPercent: 4, HasPercent: true, ResetsAt: now.Add(2 * time.Hour)},
	}, now)
	wantOrder := []string{"5h", "Weekly", "3P 5h", "3P Weekly"}
	if len(withExtras) != len(wantOrder) {
		t.Fatalf("expected %d windows, got %+v", len(wantOrder), withExtras)
	}
	for i, want := range wantOrder {
		if withExtras[i].Label != want {
			t.Fatalf("window[%d] = %q, want %q (all=%+v)", i, withExtras[i].Label, want, withExtras)
		}
	}
}

func TestParseAgyUsageJSON(t *testing.T) {
	reset5h := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	resetWeekly := time.Now().UTC().Add(96 * time.Hour).Truncate(time.Second)
	raw := []byte(`{
		"status": "SUCCESS",
		"command": {
			"name": "usage",
			"data": {
				"groups": [
					{
						"name": "Gemini Models",
						"buckets": [
							{"id": "gemini-weekly", "name": "Weekly Limit Remaining", "window": "weekly", "remaining_fraction": 0.77, "reset_time": "` + resetWeekly.Format(time.RFC3339) + `"},
							{"id": "gemini-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": 0.96, "reset_time": "` + reset5h.Format(time.RFC3339) + `"}
						]
					},
					{
						"name": "Claude and GPT models",
						"buckets": [
							{"id": "3p-weekly", "name": "Weekly Limit Remaining", "window": "weekly", "remaining_fraction": 1, "reset_time": "1970-01-01T00:00:00Z"},
							{"id": "3p-5h", "name": "Five Hour Limit Remaining", "window": "5h", "remaining_fraction": 0, "reset_time": "1970-01-01T00:00:00Z"}
						]
					}
				]
			}
		}
	}`)

	u, ok := ParseAgyUsageJSON(raw)
	if !ok {
		t.Fatalf("expected ParseAgyUsageJSON to succeed")
	}
	if u.Harness != core.HarnessAgy || u.Source != "agy usage" {
		t.Fatalf("unexpected metadata: %+v", u)
	}
	if len(u.Windows) != 4 {
		t.Fatalf("expected 4 windows (5h, Weekly, 3P 5h, 3P Weekly), got %+v", u.Windows)
	}
	if u.Windows[0].Label != "5h" || u.Windows[0].UsedPercent < 3.9 || u.Windows[0].UsedPercent > 4.1 || !u.Windows[0].ResetsAt.Equal(reset5h) {
		t.Fatalf("unexpected 5h window: %+v", u.Windows[0])
	}
	if u.Windows[1].Label != "Weekly" || u.Windows[1].UsedPercent < 22.9 || u.Windows[1].UsedPercent > 23.1 || !u.Windows[1].ResetsAt.Equal(resetWeekly) {
		t.Fatalf("unexpected Weekly window: %+v", u.Windows[1])
	}
	if u.Windows[2].Label != "3P 5h" || u.Windows[2].Status != "rejected" || u.Windows[2].UsedPercent != 100 || !u.Windows[2].ResetsAt.IsZero() {
		t.Fatalf("unexpected 3P 5h window (epoch reset must stay zero): %+v", u.Windows[2])
	}
	if u.Windows[3].Label != "3P Weekly" || u.Windows[3].UsedPercent != 0 || !u.Windows[3].ResetsAt.IsZero() {
		t.Fatalf("unexpected 3P Weekly window: %+v", u.Windows[3])
	}
}

func formatInt64(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
