package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

func saveTestIdentity(mgr *manager.Manager) func(Identity) error {
	return func(id Identity) error {
		b, err := json.Marshal(id)
		if err != nil {
			return err
		}
		return mgr.SaveSetting("test_remote_identity", string(b))
	}
}

func TestPhoneWorkspace(t *testing.T) {
	path := t.TempDir() + "/devices.json"
	dir, err := OpenDeviceDirectory(path)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Devices: dir, OpenRelay: true})
	t.Cleanup(srv.Close)
	// Keep the same public origin while swapping in a fresh relay process.
	var current atomic.Pointer[Server]
	current.Store(srv)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { current.Load().Handler().ServeHTTP(w, r) }))
	t.Cleanup(ts.Close)

	start := func(name string, id Identity) *Agent {
		t.Helper()
		mgr := newTestManagerForRelay(t)
		a, err := StartAgent(mgr, AgentConfig{
			ServerURL: ts.URL, PeerName: name, Identity: id,
			OnIdentity:   saveTestIdentity(mgr),
			OnPeerBridge: func(_ context.Context, c net.Conn, _, _ string) { defer c.Close(); _, _ = io.Copy(c, c) },
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(a.StopKeepingLink)
		waitForCondition(t, 5*time.Second, name+" registration", func() bool { return a.Status().Connected })
		return a
	}
	api := func(key, action, id string, want int) []DeviceSummary {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"action": action, "id": id})
		req := httptest.NewRequest(http.MethodPost, "/api/devices", strings.NewReader(string(body)))
		req.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s returned %d, want %d: %s", action, w.Code, want, w.Body.String())
		}
		var data struct{ Members []DeviceSummary }
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
		}
		return data.Members
	}
	owner, _ := core.RandomToken(32)
	other, _ := core.RandomToken(32)
	enroll := func(a *Agent, key string) {
		t.Helper()
		id, secret := parseShareURL(t, a.Status().ShareURL)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		phone, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/client?tunnel="+id, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer phone.CloseNow()
		if err = writeWSJSON(ctx, phone, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret), E2E: true}); err != nil {
			t.Fatal(err)
		}
		enc := waitForClientType(t, phone, "e2e", nil)
		e2e := DeriveE2EKey(secret)
		raw, err := DecryptE2E(e2e, enc.IV, enc.CT)
		var state ClientEnvelope
		if err != nil || json.Unmarshal(raw, &state) != nil || !validDeviceToken(state.DeviceChallenge) {
			t.Fatalf("missing enrollment challenge in %q: %v", state.Type, err)
		}
		api(key, "add", id, 409)
		offer := ClientEnvelope{Type: "device_offer", DeviceOwner: deviceDigest(key), DeviceChallenge: state.DeviceChallenge}
		if err = writeWSJSON(ctx, phone, offer); err != nil {
			t.Fatal(err)
		}
		waitForClientType(t, phone, "e2e", nil)
		api(key, "add", id, 409)
		raw, _ = json.Marshal(offer)
		iv, ct, err := EncryptE2E(e2e, raw)
		if err != nil {
			t.Fatal(err)
		}
		if err = writeWSJSON(ctx, phone, ClientEnvelope{Type: "e2e", IV: iv, CT: ct}); err != nil {
			t.Fatal(err)
		}
		waitForCondition(t, 4*time.Second, "offer", func() bool { srv.mu.Lock(); defer srv.mu.Unlock(); return srv.tunnels[id].offer.owner != "" })
		api(deviceDigest(key), "add", id, 409)
		api(key, "add", id, 200)
		waitForCondition(t, 6*time.Second, "workspace reconnect", func() bool { return a.RelayPeerHubActive() && len(a.Status().Members) > 0 })
	}
	a, b := start("desktop", Identity{}), start("mini", Identity{})
	enroll(a, owner)
	if b.RelayPeerHubActive() || len(a.RelayPeers()) != 0 {
		t.Fatal("unenrolled peer visible")
	}
	enroll(b, owner)
	waitForCondition(t, 4*time.Second, "mutual discovery", func() bool { return len(a.RelayPeers()) == 1 && len(b.RelayPeers()) == 1 })
	aid, bid := a.CurrentIdentity(), b.CurrentIdentity()
	if aid.DeviceKey == bid.DeviceKey || aid.DeviceKey == "" || len(api(other, "list", "", 200)) != 0 {
		t.Fatal("workspace credentials or isolation")
	}
	api(other, "remove", bid.TunnelID, 404)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{owner, aid.DeviceKey, bid.DeviceKey, aid.ClientSecret} {
		if strings.Contains(string(data), secret) {
			t.Fatal("directory stored a raw credential")
		}
	}
	reopened, err := OpenDeviceDirectory(path)
	if err != nil || len(reopened.Devices) != 2 {
		t.Fatalf("directory reload: %v", err)
	}
	b.StopKeepingLink()
	waitForCondition(t, 4*time.Second, "offline membership", func() bool {
		m := a.Status().Members
		return len(a.RelayPeers()) == 0 && len(m) == 2 && (!m[0].Online || !m[1].Online)
	})
	a.StopKeepingLink()
	srv.Close()
	srv = NewServer(ServerConfig{Devices: reopened, OpenRelay: true})
	current.Store(srv)
	t.Cleanup(srv.Close)
	a = start("desktop", aid)
	b = start("mini", bid)
	waitForCondition(t, 5*time.Second, "restored peer", func() bool { return len(a.RelayPeers()) == 1 && b.RelayPeerHubActive() })
	if a.Status().DeviceRevision != 2 || len(a.Status().Members) != 2 {
		t.Fatal("relay restart lost membership or revision")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	c, err := a.DialPeerConn(ctx, bid.TunnelID)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	if _, err = c.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 5)
	if _, err = io.ReadFull(c, buf); err != nil || string(buf) != "hello" {
		t.Fatalf("bridge: %q, %v", buf, err)
	}
	api(owner, "remove", bid.TunnelID, 200)
	if _, err = c.Read(buf); err == nil || os.IsTimeout(err) {
		t.Fatalf("removed bridge still open: %v", err)
	}
	waitForCondition(t, 5*time.Second, "revoked peer", func() bool {
		return len(a.RelayPeers()) == 0 && len(a.Status().Members) == 1 && b.Status().Connected && !b.RelayPeerHubActive()
	})
	enroll(b, other)
	if a.Status().DeviceRevision != 3 || b.Status().DeviceRevision != 1 {
		t.Fatal("workspace revisions are not independent")
	}
	if len(a.RelayPeers()) != 0 || len(b.RelayPeers()) != 0 {
		t.Fatal("cross-workspace discovery")
	}
	if conn, err := a.DialPeerConn(ctx, bid.TunnelID); err == nil {
		conn.Close()
		t.Fatal("cross-workspace bridge")
	}
	dirPath := filepath.Dir(path)
	// Temporarily move the backing directory so the relay cannot persist a change.
	movedPath := filepath.Join(t.TempDir(), "moved")
	if err := os.Rename(dirPath, movedPath); err != nil {
		t.Fatal(err)
	}
	confirmed, revokeErr := b.RevokeWorkspaceLink()
	if err := os.Rename(movedPath, dirPath); err != nil {
		t.Fatal(err)
	}
	if confirmed || revokeErr == nil || !b.RelayPeerHubActive() {
		t.Fatalf("revocation with unavailable storage: confirmed=%v err=%v active=%v", confirmed, revokeErr, b.RelayPeerHubActive())
	}
	if members := api(other, "list", "", 200); len(members) != 1 {
		t.Fatalf("failed revoke unexpectedly changed membership: %+v", members)
	}
	if confirmed, err := b.RevokeWorkspaceLink(); !confirmed || err != nil {
		t.Fatalf("workspace revocation retry: confirmed=%v err=%v", confirmed, err)
	}
	b.StopKeepingLink()
	reopened, err = OpenDeviceDirectory(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.Devices[bid.TunnelID]; ok {
		t.Fatal("acknowledged revocation did not survive directory reload")
	}
	a.StopKeepingLink()
	api(owner, "remove", aid.TunnelID, 200)
	a = start("desktop", aid)
	if a.RelayPeerHubActive() {
		t.Fatal("offline revocation did not stick")
	}
}

func TestDeviceOfferRequiresSavedIdentity(t *testing.T) {
	challenge, _ := core.RandomToken(32)
	owner, _ := core.RandomToken(32)
	var saved Identity
	var saveErr = errors.New("identity storage unavailable")
	a := &Agent{
		cfg: AgentConfig{
			ServerURL: "https://relay.example",
			OnIdentity: func(id Identity) error {
				if saveErr != nil {
					return saveErr
				}
				saved = id
				return nil
			},
		},
		tunnelID:        "machine1",
		status:          AgentStatus{Connected: true},
		deviceChallenge: challenge,
		wsSendQ:         newBoundedQueue(4, 4096),
		clientTasks:     map[string]string{"phone": ""},
	}
	approval := ClientEnvelope{DeviceOwner: deviceDigest(owner), DeviceChallenge: challenge}
	a.prepareDevice("phone", approval)
	if a.wsSendQ.Len() != 0 || a.deviceKey != "" || a.deviceChallenge != challenge {
		t.Fatal("failed save changed the enrollment or queued an offer")
	}
	saveErr = nil
	a.prepareDevice("phone", approval)
	raw, ok := a.wsSendQ.Pop()
	var offer HostEnvelope
	if !ok || json.Unmarshal(raw, &offer) != nil || offer.Type != "device_offer" ||
		!validDeviceToken(saved.DeviceKey) || offer.DeviceKey != saved.DeviceKey || saved.DeviceRelay != a.cfg.ServerURL {
		t.Fatal("enrollment did not offer the saved device credential")
	}
}

func TestPhoneWorkspaceBrowser(t *testing.T) {
	if os.Getenv("DXH_DEVICE_BROWSER") != "1" {
		t.Skip("requires Playwright with Chromium")
	}
	// Keep native transcript discovery out of the three isolated test hosts.
	t.Setenv("HOME", t.TempDir())
	dir, err := OpenDeviceDirectory(t.TempDir() + "/devices.json")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Devices: dir, OpenRelay: true})
	defer srv.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/r/", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, "web/index.html") })
	mux.Handle("/", srv.Handler())
	ts := httptest.NewServer(mux)
	defer ts.Close()
	start := func(name string) *Agent {
		t.Helper()
		mgr := newTestManagerForRelay(t)
		task, err := mgr.CreateTask(name, core.HarnessCodex, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		a, err := StartAgent(mgr, AgentConfig{ServerURL: ts.URL, PeerName: name, DefaultTaskID: task.ID, OnIdentity: saveTestIdentity(mgr)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(a.StopKeepingLink)
		waitForCondition(t, 5*time.Second, "registration", func() bool { return a.Status().Connected })
		return a
	}
	a, b, c := start("Laptop work"), start("Mini work"), start("Studio work")
	cmd := exec.Command("node", "testdata/phone-devices.cjs")
	cmd.Env = append(os.Environ(), "DXH_TEST_LINK="+a.Status().ShareURL,
		"DXH_TEST_OTHER_LINK="+b.Status().ShareURL, "DXH_TEST_THIRD_LINK="+c.Status().ShareURL)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser test: %v: %s", err, out)
	}
	// The script leaves the first two linked and has forgotten the third.
	waitForCondition(t, 5*time.Second, "the linked pair to see each other", func() bool {
		return len(a.RelayPeers()) == 1 && len(b.RelayPeers()) == 1 && !c.RelayPeerHubActive()
	})
}

func TestDeviceDirectoryGuards(t *testing.T) {
	path := t.TempDir() + "/devices.json"
	if err := os.WriteFile(path, []byte(`{"unrelated":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenDeviceDirectory(path); err == nil {
		t.Fatal("unrecognized directory accepted")
	}
	d, err := OpenDeviceDirectory(t.TempDir() + "/devices.json")
	if err != nil {
		t.Fatal(err)
	}
	rec := deviceRecord{Owner: deviceDigest("phone"), Key: deviceDigest("key"), Name: "mini"}
	if err = d.set("machine1", rec); err != nil {
		t.Fatal(err)
	}
	d.path = t.TempDir() + "/missing/devices.json"
	if err = d.set("machine1", deviceRecord{}); err == nil || d.Revisions[rec.Owner] != 1 || d.Devices["machine1"] != rec {
		t.Fatal("failed write did not roll back")
	}
	for _, cfg := range []ServerConfig{{OpenRelay: true}, {Devices: d, OpenRelay: true, IsolateHosts: true}, {Devices: d, HostToken: "private"}} {
		srv := NewServer(cfg)
		if srv.devicesEnabled() {
			t.Fatal("unexpected phone workspace support")
		}
		srv.Close()
	}
}
