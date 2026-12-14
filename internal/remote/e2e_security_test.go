package remote

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestRemoteE2EEncryptionAndPerDeviceRevoke(t *testing.T) {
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
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newMockAdapter(h), nil
	})
	task, err := mgr.CreateTask("e2e-task", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	agent, err := StartAgent(mgr, AgentConfig{
		ServerURL:     ts.URL,
		DefaultTaskID: task.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Stop()

	var shareURL string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := agent.Status(); st.Connected && st.ShareURL != "" {
			shareURL = st.ShareURL
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if shareURL == "" {
		t.Fatalf("agent failed to register: %+v", agent.Status())
	}
	tunnelID, secret := parseShareURL(t, shareURL)
	e2eKey := DeriveE2EKey(secret)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/client?tunnel=" + tunnelID

	// 1. Connect phone1 with E2E=true using HMAC-derived relay auth token.
	phone1, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer phone1.CloseNow()
	if err := writeWSJSON(ctx, phone1, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret), E2E: true}); err != nil {
		t.Fatal(err)
	}
	authOK := readClientEnvelope(t, phone1, 3*time.Second)
	if authOK.Type != "auth_ok" || !authOK.E2E {
		t.Fatalf("expected auth_ok with E2E=true, got %+v", authOK)
	}

	// Host's state_sync MUST arrive wrapped as an encrypted "e2e" frame.
	encSync := waitForClientType(t, phone1, "e2e", nil)
	plainSync, err := DecryptE2E(e2eKey, encSync.IV, encSync.CT)
	if err != nil {
		t.Fatalf("decrypt state_sync: %v", err)
	}
	var syncEnv ClientEnvelope
	if err := json.Unmarshal(plainSync, &syncEnv); err != nil {
		t.Fatal(err)
	}
	if syncEnv.Type != "state_sync" || syncEnv.Task == nil || syncEnv.Task.ID != task.ID {
		t.Fatalf("unexpected decrypted state_sync: %+v", syncEnv)
	}

	// Unencrypted action frame from an E2E client must be rejected.
	if err := writeWSJSON(ctx, phone1, ClientEnvelope{Type: "send_prompt", ReqID: "plain1", TaskID: task.ID, Text: "nope"}); err != nil {
		t.Fatal(err)
	}
	encErr := waitForClientType(t, phone1, "e2e", nil)
	plainErr, err := DecryptE2E(e2eKey, encErr.IV, encErr.CT)
	if err != nil {
		t.Fatalf("decrypt error result: %v", err)
	}
	var errRes ClientEnvelope
	_ = json.Unmarshal(plainErr, &errRes)
	if errRes.Type != "action_result" || errRes.OK || !strings.Contains(errRes.Error, "encrypted") {
		t.Fatalf("expected encrypted-frame rejection, got %+v", errRes)
	}

	// Encrypted send_prompt succeeds end-to-end.
	promptRaw, _ := json.Marshal(ClientEnvelope{Type: "send_prompt", ReqID: "enc1", TaskID: task.ID, Text: "secret prompt"})
	iv, ct, err := EncryptE2E(e2eKey, promptRaw)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeWSJSON(ctx, phone1, ClientEnvelope{Type: "e2e", IV: iv, CT: ct}); err != nil {
		t.Fatal(err)
	}
	gotAck := false
	for !gotAck {
		enc := waitForClientType(t, phone1, "e2e", nil)
		plain, err := DecryptE2E(e2eKey, enc.IV, enc.CT)
		if err != nil {
			t.Fatal(err)
		}
		var env ClientEnvelope
		_ = json.Unmarshal(plain, &env)
		if env.Type == "action_result" && env.ReqID == "enc1" && env.OK {
			gotAck = true
		}
	}

	// 2. Connect phone2 and revoke ONLY phone1 via RevokeClient.
	phone2, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer phone2.CloseNow()
	if err := writeWSJSON(ctx, phone2, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)}); err != nil {
		t.Fatal(err)
	}
	_ = waitForClientType(t, phone2, "auth_ok", nil)
	_ = waitForClientType(t, phone2, "state_sync", nil)

	var devs []ConnectedDevice
	for time.Now().Before(time.Now().Add(2 * time.Second)) {
		devs = agent.ConnectedDevices()
		if len(devs) == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(devs) != 2 {
		t.Fatalf("expected 2 connected devices, got %+v", devs)
	}
	var e2eClientID string
	for _, d := range devs {
		if d.E2E {
			e2eClientID = d.ClientID
		}
	}
	if e2eClientID == "" || !agent.RevokeClient(e2eClientID) {
		t.Fatalf("expected RevokeClient(%q) to succeed", e2eClientID)
	}
	waitForClientType(t, phone1, "revoked", nil)

	// phone2 remains connected and responsive to ping.
	if err := writeWSJSON(ctx, phone2, ClientEnvelope{Type: "ping"}); err != nil {
		t.Fatal(err)
	}
	waitForClientType(t, phone2, "pong", nil)
}

func TestDirectWSPingPong(t *testing.T) {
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

	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	cert := selfSignedLoopbackCert(t)
	agent, err := StartAgent(mgr, AgentConfig{
		ServerURL: ts.URL,
		DirectTLS: &DirectTLSConfig{ListenIP: "127.0.0.1", PublicHost: "127.0.0.1", Port: 0, Certificate: cert},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Stop()

	var shareURL, directURL string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		st := agent.Status()
		if st.Connected && st.ShareURL != "" && st.DirectURL != "" {
			shareURL, directURL = st.ShareURL, st.DirectURL
			break
		}
	}
	tunnelID, secret := parseShareURL(t, shareURL)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	wsURL := "wss" + strings.TrimPrefix(directURL, "https") + "/ws/client?tunnel=" + tunnelID
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: hc})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)}); err != nil {
		t.Fatal(err)
	}
	waitForClientType(t, conn, "auth_ok", nil)
	waitForClientType(t, conn, "state_sync", nil)

	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "ping"}); err != nil {
		t.Fatal(err)
	}
	waitForClientType(t, conn, "pong", nil)
}

func TestBoundedQueueCoalescingAndByteCap(t *testing.T) {
	q := newBoundedQueue(4, 100)
	if !q.Push([]byte("update-1"), "tu:c1") {
		t.Fatal("push 1 failed")
	}
	if !q.Push([]byte("update-2"), "tu:c1") {
		t.Fatal("push 2 failed")
	}
	if !q.Push([]byte("ack-1"), "") {
		t.Fatal("push ack failed")
	}
	// Coalesced: update-2 replaced update-1 in place.
	got1, ok := q.Pop()
	if !ok || string(got1) != "update-2" {
		t.Fatalf("expected coalesced update-2, got %q (%v)", string(got1), ok)
	}
	got2, ok := q.Pop()
	if !ok || string(got2) != "ack-1" {
		t.Fatalf("expected ack-1, got %q (%v)", string(got2), ok)
	}
	// Byte cap: frame larger than maxBytes rejected; non-replaceable frames fill to cap and reject overflow.
	if q.Push(make([]byte, 101), "") {
		t.Fatal("oversized frame must be rejected")
	}
	if !q.Push(make([]byte, 60), "") {
		t.Fatal("60-byte frame should fit")
	}
	if q.Push(make([]byte, 50), "") {
		t.Fatal("second 50-byte non-replaceable frame must exceed 100-byte cap")
	}
}

func TestRemoteGetUsage(t *testing.T) {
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

	mgr.RecordProviderUsage(core.ProviderUsage{
		Harness: core.HarnessClaude,
		Plan:    "max",
		Windows: []core.UsageWindow{
			{Label: "5h", WindowMins: 300, UsedPercent: 25, HasPercent: true, ResetsAt: time.Now().Add(2 * time.Hour)},
			{Label: "Weekly", WindowMins: 10080, UsedPercent: 40, HasPercent: true, ResetsAt: time.Now().Add(48 * time.Hour)},
		},
	})

	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	agent, err := StartAgent(mgr, AgentConfig{ServerURL: ts.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Stop()

	var shareURL string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if status := agent.Status(); status.Connected && status.ShareURL != "" {
			shareURL = status.ShareURL
			break
		}
	}
	tunnelID, secret := parseShareURL(t, shareURL)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/client?tunnel=" + tunnelID
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)}); err != nil {
		t.Fatal(err)
	}
	waitForClientType(t, conn, "auth_ok", nil)
	waitForClientType(t, conn, "state_sync", nil)

	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "get_usage", ReqID: "u1"}); err != nil {
		t.Fatal(err)
	}
	env := waitForClientType(t, conn, "usage_data", func(e ClientEnvelope) bool {
		return e.ReqID == "u1"
	})
	if len(env.Usage) != 3 {
		t.Fatalf("expected 3 harnesses in usage_data, got %d: %+v", len(env.Usage), env.Usage)
	}
	var foundClaude bool
	for _, u := range env.Usage {
		if u.Harness == core.HarnessClaude && u.Plan == "max" && len(u.Windows) == 2 {
			foundClaude = true
		}
	}
	if !foundClaude {
		t.Fatalf("expected claude max usage windows in usage_data, got %+v", env.Usage)
	}
}
