package manager

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
)

type usageReportingAdapter struct {
	*fakeAdapter
	asked int
}

func (u *usageReportingAdapter) PlanUsage(ctx context.Context) (json.RawMessage, error) {
	u.asked++
	return json.RawMessage(`{"subscription_type":"max","rate_limits_available":true,"rate_limits":{"seven_day":{"utilization":48}}}`), nil
}

// With a Claude session live, plan usage comes from that session's control channel.
func TestLiveClaudeSessionAnswersPlanUsage(t *testing.T) {
	mgr := newTestMgr(t)
	var ura *usageReportingAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		ura = &usageReportingAdapter{fakeAdapter: newFakeAdapter(h, nil, nil)}
		return ura, nil
	})
	if _, ok := mgr.liveClaudePlanUsage(context.Background()); ok {
		t.Fatalf("no live Claude session yet: should fall back to the probe")
	}
	task, _ := mgr.CreateTask("c", core.HarnessClaude, t.TempDir())
	if err := mgr.SendPrompt(task.ID, "hi"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		mgr.mu.RLock()
		defer mgr.mu.RUnlock()
		return mgr.tasks[task.ID].liveAdapter != nil
	})
	raw, ok := mgr.liveClaudePlanUsage(context.Background())
	if !ok || ura.asked != 1 || len(raw) == 0 {
		t.Fatalf("expected the live session to answer: ok=%v asked=%d", ok, ura.asked)
	}
}
