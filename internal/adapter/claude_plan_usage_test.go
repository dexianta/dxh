package adapter

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

const claudeUsageMock = `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") == "control_request" and msg["request"].get("subtype") == "get_usage":
        sys.stdout.write(json.dumps({"type": "control_response", "response": {"subtype": "success",
            "request_id": msg["request_id"], "response": {"subscription_type": "max", "rate_limits_available": True,
            "rate_limits": {"seven_day": {"utilization": 48, "resets_at": "2026-12-11T10:00:00+00:00"}}}}}) + "\n")
        sys.stdout.flush()
`

// A live claude session answers get_usage over its control channel (no new process).
func TestClaudePlanUsageOverControlChannel(t *testing.T) {
	mock := writeMockScript(t, "mock-claude-usage", claudeUsageMock)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl := NewClaudeAdapter()
	defer cl.Close()
	if _, err := cl.Start(ctx, StartOptions{Cwd: t.TempDir(), BinaryPath: mock}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	raw, err := cl.PlanUsage(ctx)
	if err != nil {
		t.Fatalf("PlanUsage: %v", err)
	}
	var got struct {
		Plan       string `json:"subscription_type"`
		RateLimits struct {
			SevenDay struct {
				Utilization float64 `json:"utilization"`
			} `json:"seven_day"`
		} `json:"rate_limits"`
	}
	if err := json.Unmarshal(raw, &got); err != nil || got.Plan != "max" || got.RateLimits.SevenDay.Utilization != 48 {
		t.Fatalf("unexpected get_usage response (%v): %s", err, raw)
	}
	var _ PlanUsageReporter = cl
}
