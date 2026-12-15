package remote

import (
	"context"
	"encoding/json"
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

// TestRelayMoveTellsAnE2EPhone: an E2E phone learns where the host's relay is (state_sync's
// relay_url) and, when the host moves, gets relay_moved with the same link on the new address,
// encrypted like every other message. Leaving for the move doesn't revoke the tunnel.
func TestRelayMoveTellsAnE2EPhone(t *testing.T) {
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
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) { return newMockAdapter(h), nil })
	task, err := mgr.CreateTask("move-task", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	agent, err := StartAgent(mgr, AgentConfig{ServerURL: ts.URL, DefaultTaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	var shareURL string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && shareURL == ""; time.Sleep(20 * time.Millisecond) {
		if s := agent.Status(); s.Connected {
			shareURL = s.ShareURL
		}
	}
	if shareURL == "" {
		t.Fatalf("agent failed to register: %+v", agent.Status())
	}
	tunnelID, secret := parseShareURL(t, shareURL)
	key := DeriveE2EKey(secret)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	phone, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/client?tunnel="+tunnelID, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer phone.CloseNow()
	if err := writeWSJSON(ctx, phone, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret), E2E: true}); err != nil {
		t.Fatal(err)
	}
	if got := readClientEnvelope(t, phone, 3*time.Second); got.Type != "auth_ok" {
		t.Fatalf("want auth_ok, got %+v", got)
	}
	decrypt := func() ClientEnvelope {
		t.Helper()
		enc := waitForClientType(t, phone, "e2e", nil)
		plain, err := DecryptE2E(key, enc.IV, enc.CT)
		if err != nil {
			t.Fatal(err)
		}
		var env ClientEnvelope
		if err := json.Unmarshal(plain, &env); err != nil {
			t.Fatal(err)
		}
		return env
	}
	sync := decrypt()
	for sync.Type != "state_sync" {
		sync = decrypt()
	}
	if sync.RelayURL != ts.URL {
		t.Fatalf("state_sync should carry the current relay %s, got %q", ts.URL, sync.RelayURL)
	}

	if told := agent.AnnounceRelayMove("https://relay-b.example"); told != 1 {
		t.Fatalf("one phone should be told, got %d", told)
	}
	moved := decrypt()
	for moved.Type != "relay_moved" {
		moved = decrypt()
	}
	if want := "https://relay-b.example/r/" + tunnelID + "#" + secret; moved.ShareURL != want {
		t.Fatalf("relay_moved: want %s, got %s", want, moved.ShareURL)
	}

	agent.StopKeepingLink()
	time.Sleep(200 * time.Millisecond)
	srv.mu.Lock()
	_, kept := srv.tunnels[tunnelID]
	srv.mu.Unlock()
	if !kept {
		t.Fatal("leaving for a relay move must not revoke the tunnel")
	}
}
