package remote

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func dialTestPhoneClient(t *testing.T, relayURL, shareURL string) *websocket.Conn {
	t.Helper()
	parts := strings.SplitN(shareURL, "#", 2)
	if len(parts) != 2 {
		t.Fatalf("bad share URL %q", shareURL)
	}
	tunnelID := parts[0][strings.LastIndex(parts[0], "/")+1:]
	secret := parts[1]

	wsURL := "ws" + strings.TrimPrefix(relayURL, "http") + "/ws/client?tunnel=" + tunnelID
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial client ws: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })

	authFrame, _ := json.Marshal(ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)})
	if err := conn.Write(ctx, websocket.MessageText, authFrame); err != nil {
		t.Fatalf("write auth: %v", err)
	}
	authOK := readClientEnvelope(t, conn, 3*time.Second)
	if authOK.Type != "auth_ok" || !authOK.Online {
		t.Fatalf("expected auth_ok online=true, got %+v", authOK)
	}
	waitForClientType(t, conn, "state_sync", nil)
	return conn
}

func sendAndAwaitActionResult(t *testing.T, conn *websocket.Conn, req ClientEnvelope) ClientEnvelope {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal req: %v", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, b); err != nil {
		t.Fatalf("write req: %v", err)
	}
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read response for %q: %v", req.ReqID, err)
		}
		var env ClientEnvelope
		if json.Unmarshal(raw, &env) != nil {
			continue
		}
		if env.Type == "action_result" && env.ReqID == req.ReqID {
			return env
		}
	}
}

func TestRemoteAgentUpdateAndRestartServerPromptWhenBusy(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	srv := NewServer(ServerConfig{})
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	var (
		mu           sync.Mutex
		busyReason   = "work (agy)"
		restartCalls []bool
	)
	agent, err := StartAgent(mgr, AgentConfig{
		ServerURL:     httpSrv.URL,
		AllowInsecure: true,
		WorkReason: func() string {
			mu.Lock()
			defer mu.Unlock()
			return busyReason
		},
		OnUpdate: func(_ context.Context, checkOnly bool, targetVersion string) (UpdateOutcome, error) {
			if checkOnly {
				return UpdateOutcome{CurrentVersion: "0.4.12", LatestVersion: "0.4.13", UpToDate: false}, nil
			}
			return UpdateOutcome{
				CurrentVersion: "0.4.12",
				LatestVersion:  "0.4.13",
				ExecutablePath: "/opt/bin/dxh",
				Updated:        true,
			}, nil
		},
		OnRestartServer: func(now bool) error {
			mu.Lock()
			restartCalls = append(restartCalls, now)
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	defer agent.Stop()

	var shareURL string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		s := agent.Status()
		if s.Connected && s.ShareURL != "" {
			shareURL = s.ShareURL
			break
		}
	}
	if shareURL == "" {
		t.Fatal("agent never connected to relay")
	}

	conn := dialTestPhoneClient(t, httpSrv.URL, shareURL)

	// 1. /update while busy installs and reports server_busy + ongoing work so the PWA prompts.
	res := sendAndAwaitActionResult(t, conn, ClientEnvelope{Type: "update_host", ReqID: "r1"})
	if !res.OK || !res.ServerBusy || res.Version != "0.4.13" || len(res.Ongoing) != 1 || res.Ongoing[0] != "work (agy)" {
		t.Fatalf("expected server_busy update result, got %+v", res)
	}

	// 2. /reload ("prompt") while busy reports server_busy without calling OnRestartServer yet.
	res = sendAndAwaitActionResult(t, conn, ClientEnvelope{Type: "restart_server", ReqID: "r2", Action: "prompt"})
	if !res.OK || !res.ServerBusy || len(res.Ongoing) != 1 {
		t.Fatalf("expected server_busy prompt result, got %+v", res)
	}
	mu.Lock()
	if len(restartCalls) != 0 {
		t.Fatalf("prompt while busy must not trigger restart, got %v", restartCalls)
	}
	mu.Unlock()

	// 3. Confirming "when_idle" calls OnRestartServer(false).
	res = sendAndAwaitActionResult(t, conn, ClientEnvelope{Type: "restart_server", ReqID: "r3", Action: "when_idle"})
	if !res.OK || res.Restarting {
		t.Fatalf("expected when_idle ack, got %+v", res)
	}

	// 4. Confirming "now" calls OnRestartServer(true) and marks Restarting=true.
	res = sendAndAwaitActionResult(t, conn, ClientEnvelope{Type: "restart_server", ReqID: "r4", Action: "now"})
	if !res.OK || !res.Restarting {
		t.Fatalf("expected restarting ack for now, got %+v", res)
	}

	// 5. When idle, "prompt" restarts immediately (now=false triggers immediately when idle).
	mu.Lock()
	busyReason = ""
	mu.Unlock()
	res = sendAndAwaitActionResult(t, conn, ClientEnvelope{Type: "restart_server", ReqID: "r5", Action: "prompt"})
	if !res.OK || res.ServerBusy || !res.Restarting {
		t.Fatalf("expected idle prompt to restart immediately, got %+v", res)
	}

	// 6. When idle, /update reports Restarting=true without ServerBusy.
	res = sendAndAwaitActionResult(t, conn, ClientEnvelope{Type: "update_host", ReqID: "r6"})
	if !res.OK || res.ServerBusy || !res.Restarting || res.Version != "0.4.13" {
		t.Fatalf("expected idle update to report restarting directly, got %+v", res)
	}

	mu.Lock()
	gotCalls := append([]bool(nil), restartCalls...)
	mu.Unlock()
	wantCalls := []bool{false, true, false}
	if len(gotCalls) != len(wantCalls) {
		t.Fatalf("restartCalls = %v, want %v", gotCalls, wantCalls)
	}
	for i := range wantCalls {
		if gotCalls[i] != wantCalls[i] {
			t.Fatalf("restartCalls[%d] = %v, want %v (all=%v)", i, gotCalls[i], wantCalls[i], gotCalls)
		}
	}
}
