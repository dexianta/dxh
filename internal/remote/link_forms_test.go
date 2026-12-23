package remote

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// TestRelaySecretMatchesEitherForm: a phone's token and the relay's stored secret can each be
// the raw secret or its derived form; every pairing of one secret matches, another never does.
func TestRelaySecretMatchesEitherForm(t *testing.T) {
	raw, other := "s3cret-link", "another-link"
	derived := DeriveRelayAuthToken(raw)
	for _, c := range []struct {
		stored, token string
		want          bool
	}{
		{raw, raw, true}, {derived, derived, true}, {derived, raw, true}, {raw, derived, true},
		{raw, other, false}, {derived, DeriveRelayAuthToken(other), false}, {raw, "", false}, {"", raw, false},
	} {
		if got := relaySecretMatches(c.stored, c.token); got != c.want {
			t.Errorf("relaySecretMatches(%q, %q) = %v, want %v", c.stored, c.token, got, c.want)
		}
	}
	if !sameRelaySecret(raw, derived) || !sameRelaySecret(derived, raw) || sameRelaySecret(raw, other) {
		t.Fatal("sameRelaySecret should equate the raw and derived forms of one secret only")
	}
}

// TestHostReRegisteringInTheOtherFormKeepsPhones: a host that reconnects and registers the same
// secret in its other form (its capability probe came out differently) is not rotating its
// link, so connected phones stay, and the relay keeps the derived form.
func TestHostReRegisteringInTheOtherFormKeepsPhones(t *testing.T) {
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	raw := "s3cret-link"
	reg := HostEnvelope{TunnelID: "tunnel-forms", ClientSecret: raw, ReconnectSecret: "reconnect-secret"}
	register := func(secret string) {
		t.Helper()
		reg.ClientSecret = secret
		if _, _, _, err := srv.registerHost(reg, "https://relay.example", "127.0.0.1", newBoundedQueue(16, 1<<16), context.Background(), func() {}); err != nil {
			t.Fatal(err)
		}
	}
	register(raw)
	if _, _, ok := srv.attachClient("tunnel-forms", DeriveRelayAuthToken(raw), "phone1", true, newBoundedQueue(16, 1<<16), make(chan []byte, 1), func() {}); !ok {
		t.Fatal("a phone sending the derived token must attach to a host that registered the raw secret")
	}
	clients := func() (int, string) {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		tn := srv.tunnels["tunnel-forms"]
		return len(tn.clients), tn.clientSecret
	}
	register(DeriveRelayAuthToken(raw))
	if n, stored := clients(); n != 1 || stored != DeriveRelayAuthToken(raw) {
		t.Fatalf("raw → derived re-register: want the phone kept and the derived form stored, got %d phones, stored derived=%v", n, stored == DeriveRelayAuthToken(raw))
	}
	register(raw)
	if n, stored := clients(); n != 1 || stored != DeriveRelayAuthToken(raw) {
		t.Fatalf("derived → raw re-register: want the phone kept and the derived form kept, got %d phones", n)
	}
	register("a-new-link")
	if n, _ := clients(); n != 0 {
		t.Fatal("a genuinely new secret is a rotation and should revoke the phones")
	}
}

// TestPhoneConnectsWhenTheRelayProbeFails: when the host's probe of the relay fails (here the
// relay's /api/host/check is broken) it registers the raw secret; today's phone app sends the
// derived token, and must still get in rather than be told its link was revoked.
func TestPhoneConnectsWhenTheRelayProbeFails(t *testing.T) {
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
	task, err := mgr.CreateTask("probe-task", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	h := srv.Handler()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/host/check" {
			http.Error(w, "probe broken", http.StatusBadGateway)
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer ts.Close()
	agent, err := StartAgent(mgr, AgentConfig{ServerURL: ts.URL, DefaultTaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Stop()
	var shareURL string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && shareURL == ""; time.Sleep(20 * time.Millisecond) {
		if st := agent.Status(); st.Connected {
			shareURL = st.ShareURL
		}
	}
	if shareURL == "" {
		t.Fatalf("agent failed to register: %+v", agent.Status())
	}
	tunnelID, secret := parseShareURL(t, shareURL)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	phone, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/client?tunnel="+tunnelID, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer phone.CloseNow()
	if err := writeWSJSON(ctx, phone, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)}); err != nil {
		t.Fatal(err)
	}
	if got := readClientEnvelope(t, phone, 3*time.Second); got.Type != "auth_ok" {
		t.Fatalf("want auth_ok, got %+v", got)
	}
}

// TestProbeRelayHMACAcceptsWebSocketURLs: a ws:// or wss:// server URL is probed over http(s)
// rather than failing every time.
func TestProbeRelayHMACAcceptsWebSocketURLs(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"hmac_auth":true}`))
	}))
	defer ts.Close()
	if !probeRelayHMAC(context.Background(), "ws"+strings.TrimPrefix(ts.URL, "http"), "", true) {
		t.Fatal("a ws:// relay URL should be probed over http")
	}
}

// TestReadFileDenylistIgnoresCase: on case-insensitive filesystems ~/.SSH is ~/.ssh, so the
// denylist must not be dodged by changing case; other tools' credential files are denied too.
func TestReadFileDenylistIgnoresCase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	for _, p := range []string{".codex/auth.json", ".claude/.credentials.json", ".git-credentials", ".config/gcloud/creds.db"} {
		if !core.IsPrivateHostPath(filepath.Join(home, filepath.FromSlash(p))) {
			t.Errorf("%s should be denied", p)
		}
	}
	if core.IsPrivateHostPath(filepath.Join(home, "code", "project", "main.go")) {
		t.Error("an ordinary project file should not be denied")
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("case folding applies to case-insensitive filesystems")
	}
	for _, p := range []string{".SSH/id_rsa", ".Dxh/deepseek.key", ".AWS/credentials"} {
		if !core.IsPrivateHostPath(filepath.Join(home, filepath.FromSlash(p))) {
			t.Errorf("%s should be denied whatever its case", p)
		}
	}
}

// TestHostKeepsDerivedTokensAfterAFailedProbe: once the relay has said it supports derived
// tokens, a later probe that fails doesn't downgrade the host to registering the raw secret.
func TestHostKeepsDerivedTokensAfterAFailedProbe(t *testing.T) {
	probeOK := true
	orig := relayHMACProbe
	relayHMACProbe = func(context.Context, string, string, bool) bool { return probeOK }
	t.Cleanup(func() { relayHMACProbe = orig })
	a := &Agent{ctx: context.Background()}
	if !a.relayUsesHMAC() {
		t.Fatal("a successful probe should choose derived tokens")
	}
	a.relaySupportsHMAC = true // as the first registration records it
	probeOK = false
	if !a.relayUsesHMAC() {
		t.Fatal("a failed probe on a later reconnect must not downgrade to the raw secret")
	}
}

// TestDeviceCapIsNotARevokedLink: a good link turned away only because the tunnel has its
// maximum of devices hears so, and isn't told its link was revoked (which the phone treats as
// final).
func TestDeviceCapIsNotARevokedLink(t *testing.T) {
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	raw := "s3cret-link"
	reg := HostEnvelope{TunnelID: "tunnel-full", ClientSecret: DeriveRelayAuthToken(raw), ReconnectSecret: "reconnect-secret"}
	if _, _, _, err := srv.registerHost(reg, ts.URL, "127.0.0.1", newBoundedQueue(64, 1<<20), context.Background(), func() {}); err != nil {
		t.Fatal(err)
	}
	for i := range maxClientsPerTunnel {
		if _, _, ok := srv.attachClient("tunnel-full", raw, "phone"+string(rune('A'+i)), false, newBoundedQueue(16, 1<<16), make(chan []byte, 1), func() {}); !ok {
			t.Fatalf("phone %d should attach", i)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	try := func(token string) ClientEnvelope {
		t.Helper()
		phone, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/client?tunnel=tunnel-full", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer phone.CloseNow()
		if err := writeWSJSON(ctx, phone, ClientEnvelope{Type: "auth", Token: token}); err != nil {
			t.Fatal(err)
		}
		return readClientEnvelope(t, phone, 3*time.Second)
	}
	if got := try(DeriveRelayAuthToken(raw)); got.Type != "auth_err" || got.Error != remoteErrTooManyClients {
		t.Fatalf("a good link at the device cap: want %q, got %+v", remoteErrTooManyClients, got)
	}
	if got := try("wrong-link"); got.Error != remoteErrLinkRevoked {
		t.Fatalf("a wrong link should still read as revoked, got %+v", got)
	}
}
