package remote

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestWorkActionResultsAndDirectCleanup(t *testing.T) {
	a := &Agent{ctx: context.Background(), directClients: map[string]*directClient{}, clientTasks: map[string]string{}, devices: map[string]ConnectedDevice{}}
	a.cfg.WorkMode = func() *WorkModeView { return &WorkModeView{} }
	a.cfg.WorkGetMemory = func(context.Context) (string, error) { return "remember", nil }
	a.cfg.WorkAdminDetectSkill = func(context.Context, string) (json.RawMessage, string, string, string, error) {
		return nil, "", "", "partial output", errors.New("setup failed")
	}
	dc, _, err := a.newDirectClient()
	if err != nil {
		t.Fatal(err)
	}
	defer dc.cancel()
	if !a.registerDirectClient(dc, "selected") || a.registerDirectClient(dc, "duplicate") {
		t.Fatal("registration")
	}
	for _, tc := range []struct{ action, memory, message, failure string }{
		{"work_get_memory", "remember", "", ""},
		{"work_admin_detect_skill", "", "partial output", "setup failed"},
		{"work_admin_delete_integration", "", "", "admin access required"},
	} {
		raw, err := json.Marshal(ClientEnvelope{Type: tc.action, ReqID: "req"})
		if err != nil {
			t.Fatal(err)
		}
		a.handleClientFrame(dc.id, raw, true)
		a.wg.Wait()
		data, ok := dc.sendQ.Pop()
		var res ClientEnvelope
		if !ok || json.Unmarshal(data, &res) != nil || res.Type != "action_result" || res.ReqID != "req" || res.OK != (tc.failure == "") || res.Error != tc.failure || res.Message != tc.message || res.Memory != tc.memory {
			t.Fatalf("%s result %s", tc.action, data)
		}
	}
	a.unregisterDirectClient(dc)
	a.unregisterDirectClient(dc)
	if a.directClientCount.Load() != 0 || len(a.devices) != 0 || len(a.clientTasks) != 0 {
		t.Fatal("unbalanced direct cleanup")
	}
}
