package remote

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// The PWA turns supervision on and off, and is told who supervises.
func TestSuperviseFromThePhone(t *testing.T) {
	old := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(core.Harness) bool { return true })
	t.Cleanup(func() { discover.SetHarnessInstalledFn(old) })
	srv := NewServer(ServerConfig{OpenRelay: true})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	task, err := mgr.CreateTask("worker", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	agent, err := StartAgent(mgr, AgentConfig{ServerURL: ts.URL, AllowInsecure: true, DefaultTaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for !agent.Status().Connected {
		if ctx.Err() != nil {
			t.Fatal("the agent didn't connect")
		}
		time.Sleep(15 * time.Millisecond)
	}
	phone, _, err := websocket.Dial(ctx, strings.Replace(ts.URL, "http://", "ws://", 1)+"/ws/client?tunnel="+agent.Status().TunnelID, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer phone.CloseNow()
	send := func(e ClientEnvelope) {
		t.Helper()
		if err := writeWSJSON(ctx, phone, e); err != nil {
			t.Fatal(err)
		}
	}
	send(ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(agent.CurrentIdentity().ClientSecret)})
	_ = waitForClientType(t, phone, "state_sync", nil)

	send(ClientEnvelope{Type: "supervise", ReqID: "on", TaskID: task.ID, Supervise: &core.SuperviseRequest{Harness: core.HarnessCodex, Instruction: "tests pass"}})
	if res := waitForClientType(t, phone, "action_result", func(e ClientEnvelope) bool { return e.ReqID == "on" }); !res.OK {
		t.Fatalf("on: %+v", res)
	}
	sync := waitForClientType(t, phone, "state_sync", nil)
	if s := sync.Task.Supervision; !s.On() || s.Harness != core.HarnessCodex || s.Instruction != "tests pass" {
		t.Fatalf("supervision = %+v", s)
	}
	if !slices.Contains(sync.Supervisors, core.HarnessCodex) {
		t.Fatalf("supervisors = %v", sync.Supervisors)
	}
	if len(sync.Sessions) != 1 || sync.Sessions[0].SupervisedBy != core.HarnessCodex {
		t.Fatalf("sessions = %+v", sync.Sessions)
	}

	send(ClientEnvelope{Type: "supervise", Action: "off", ReqID: "off", TaskID: task.ID})
	if res := waitForClientType(t, phone, "action_result", func(e ClientEnvelope) bool { return e.ReqID == "off" }); !res.OK {
		t.Fatalf("off: %+v", res)
	}
	if sync = waitForClientType(t, phone, "state_sync", nil); sync.Task.Supervision != nil {
		t.Fatalf("still on: %+v", sync.Task.Supervision)
	}

	send(ClientEnvelope{Type: "supervise", ReqID: "bad", TaskID: "nope"})
	if res := waitForClientType(t, phone, "action_result", func(e ClientEnvelope) bool { return e.ReqID == "bad" }); res.OK || res.Error == "" {
		t.Fatalf("a missing session: %+v", res)
	}
}
