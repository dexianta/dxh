package remote

import (
	"context"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestRemoteStateSyncAndGetModelsAndSetModel(t *testing.T) {
	srv := NewServer(ServerConfig{OpenRelay: true})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	task, err := mgr.CreateTask("Model Picker Test", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	agent, err := StartAgent(mgr, AgentConfig{
		ServerURL:     ts.URL,
		AllowInsecure: true,
		DefaultTaskID: task.ID,
	})
	if err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	defer agent.Stop()

	var calls atomic.Int32
	agent.connMu.Lock()
	agent.fetchModelsFn = func(_ context.Context, h core.Harness) discover.ProviderModels {
		n := calls.Add(1)
		if h == core.HarnessAgy {
			if n == 1 {
				return discover.ProviderModels{
					Harness: core.HarnessAgy,
					Live:    true,
					Models: []discover.ModelOption{
						{ID: "gemini-4-neon", Label: "Gemini 4 Neon", DefaultEffort: "high", Efforts: []string{"low", "medium", "high", "xhigh"}, CombineEffort: true, IsDefault: true},
						{ID: "gemini-pro-orchestrator", Label: "Orchestrator (Carbon)"},
					},
				}
			}
			// Simulate a failed refetch returning non-live defaults; live cache must be preserved.
			return discover.DefaultProviderModels(h)
		}
		return discover.DefaultProviderModels(h)
	}
	agent.connMu.Unlock()

	deadline := time.Now().Add(5 * time.Second)
	for !agent.Status().Connected {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for agent connection; status=%+v", agent.Status())
		}
		time.Sleep(15 * time.Millisecond)
	}
	status := agent.Status()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	clientWSURL := strings.Replace(ts.URL, "http://", "ws://", 1) + "/ws/client?tunnel=" + status.TunnelID
	phone, _, err := websocket.Dial(ctx, clientWSURL, nil)
	if err != nil {
		t.Fatalf("dial phone ws: %v", err)
	}
	defer phone.CloseNow()

	if err := writeWSJSON(ctx, phone, ClientEnvelope{
		Type:  "auth",
		Token: DeriveRelayAuthToken(agent.CurrentIdentity().ClientSecret),
	}); err != nil {
		t.Fatalf("write auth: %v", err)
	}
	_ = waitForClientType(t, phone, "auth_ok", nil)

	// Initial state_sync carries default provider models for all 3 harnesses.
	syncEnv := waitForClientType(t, phone, "state_sync", nil)
	if len(syncEnv.Models) != 3 {
		t.Fatalf("expected 3 harness model sets in state_sync, got %d: %+v", len(syncEnv.Models), syncEnv.Models)
	}
	byHarness := map[core.Harness]ProviderModelsView{}
	for _, pm := range syncEnv.Models {
		byHarness[pm.Harness] = pm
	}
	if byHarness[core.HarnessAgy].EffortLabel != "Thinking" ||
		byHarness[core.HarnessCodex].EffortLabel != "Reasoning" ||
		byHarness[core.HarnessClaude].EffortLabel != "Effort" {
		t.Fatalf("unexpected effort labels in state_sync: %+v", byHarness)
	}

	// Request live models for agy via get_models.
	if err := writeWSJSON(ctx, phone, ClientEnvelope{
		Type:    "get_models",
		ReqID:   "m1",
		Harness: core.HarnessAgy,
	}); err != nil {
		t.Fatalf("write get_models: %v", err)
	}
	liveEnv := waitForClientType(t, phone, "models_data", func(e ClientEnvelope) bool {
		return e.ReqID == "m1" && !e.Loading
	})
	var agyView ProviderModelsView
	for _, pm := range liveEnv.Models {
		if pm.Harness == core.HarnessAgy {
			agyView = pm
		}
	}
	if !agyView.Live || len(agyView.Models) != 2 {
		t.Fatalf("expected live 2-model agy list, got %+v", agyView)
	}

	// Explicit refresh that returns non-live fallback must not overwrite the live list.
	if err := writeWSJSON(ctx, phone, ClientEnvelope{
		Type:    "get_models",
		ReqID:   "m2",
		Harness: core.HarnessAgy,
		Refresh: true,
	}); err != nil {
		t.Fatalf("write get_models refresh: %v", err)
	}
	refreshEnv := waitForClientType(t, phone, "models_data", func(e ClientEnvelope) bool {
		return e.ReqID == "m2" && !e.Loading
	})
	for _, pm := range refreshEnv.Models {
		if pm.Harness == core.HarnessAgy {
			if !pm.Live || len(pm.Models) != 2 {
				t.Fatalf("live agy model list was downgraded after non-live refresh: %+v", pm)
			}
		}
	}

	// set_model normalizes combined effort and returns a descriptive toast + updated TaskView.
	if err := writeWSJSON(ctx, phone, ClientEnvelope{
		Type:   "set_model",
		ReqID:  "sm1",
		TaskID: task.ID,
		Model:  "gemini-4-neon-xhigh",
		Effort: "",
	}); err != nil {
		t.Fatalf("write set_model: %v", err)
	}
	res := waitForClientType(t, phone, "action_result", func(e ClientEnvelope) bool {
		return e.ReqID == "sm1"
	})
	if !res.OK || !strings.Contains(res.Message, "gemini-4-neon") || !strings.Contains(res.Message, "xhigh") {
		t.Fatalf("unexpected set_model action_result: %+v", res)
	}
	updated := waitForClientType(t, phone, "state_sync", func(e ClientEnvelope) bool {
		return e.Task != nil && e.Task.ID == task.ID && e.Task.Model == "gemini-4-neon-xhigh"
	})
	if updated.Task.Effort != "" {
		t.Fatalf("expected agy combined effort to stay empty separately, got %+v", updated.Task)
	}
}
