package remote

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func selfSignedLoopbackCert(t *testing.T) tls.Certificate {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}
}

func TestDirectTailscaleTLSAndRelayIndependence(t *testing.T) {
	srv := NewServer(ServerConfig{})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	defer mgr.Close()

	root := t.TempDir()
	sampleFile := filepath.Join(root, "readme.md")
	if err := os.WriteFile(sampleFile, []byte("# Direct\nhello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	task, err := mgr.CreateTask("direct-demo", core.HarnessClaude, root)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	cert := selfSignedLoopbackCert(t)
	agent, err := StartAgent(mgr, AgentConfig{
		ServerURL:     ts.URL,
		DefaultTaskID: task.ID,
		DefaultCwd:    root,
		DirectTLS: &DirectTLSConfig{
			ListenIP:    "127.0.0.1",
			PublicHost:  "127.0.0.1",
			Port:        0,
			Certificate: cert,
		},
	})
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	defer agent.Stop()

	// Wait for both relay registration and direct TLS listener to come up.
	deadline := time.Now().Add(5 * time.Second)
	var shareURL, directURL string
	for time.Now().Before(deadline) {
		st := agent.Status()
		if st.Connected && st.ShareURL != "" && st.DirectURL != "" {
			shareURL = st.ShareURL
			directURL = st.DirectURL
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if shareURL == "" || directURL == "" {
		t.Fatalf("expected both shareURL and directURL ready, got status=%+v", agent.Status())
	}
	tunnelID, secret := parseShareURL(t, shareURL)

	// 1. Relay client learns direct_url in state_sync.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	relayWSURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/client?tunnel=" + tunnelID
	relayConn, _, err := websocket.Dial(ctx, relayWSURL, nil)
	if err != nil {
		t.Fatalf("dial relay client: %v", err)
	}
	defer relayConn.CloseNow()
	if err := writeWSJSON(ctx, relayConn, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)}); err != nil {
		t.Fatal(err)
	}
	_ = waitForClientType(t, relayConn, "auth_ok", nil)
	relaySync := waitForClientType(t, relayConn, "state_sync", nil)
	if relaySync.DirectURL != directURL {
		t.Fatalf("expected relay state_sync direct_url=%q, got %q", directURL, relaySync.DirectURL)
	}

	// Build TLS dialer trusting our self-signed test cert.
	insecureClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	directWSURL := "wss" + strings.TrimPrefix(directURL, "https") + "/ws/client?tunnel=" + tunnelID

	// 2. Direct TLS endpoint rejects invalid token.
	badConn, _, err := websocket.Dial(ctx, directWSURL, &websocket.DialOptions{HTTPClient: insecureClient})
	if err != nil {
		t.Fatalf("dial direct (bad token): %v", err)
	}
	if err := writeWSJSON(ctx, badConn, ClientEnvelope{Type: "auth", Token: "wrong-token"}); err != nil {
		t.Fatal(err)
	}
	badResp := waitForClientType(t, badConn, "auth_err", nil)
	if badResp.Error == "" {
		t.Fatalf("expected auth_err error message")
	}
	_ = badConn.CloseNow()

	// 2b. …and an empty one; while today's phones, which send the derived token, get in.
	for _, c := range []struct {
		token string
		want  string
	}{{"", "auth_err"}, {DeriveRelayAuthToken(secret), "auth_ok"}} {
		conn, _, err := websocket.Dial(ctx, directWSURL, &websocket.DialOptions{HTTPClient: insecureClient})
		if err != nil {
			t.Fatal(err)
		}
		if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "auth", Token: c.token}); err != nil {
			t.Fatal(err)
		}
		if got := readClientEnvelope(t, conn, 3*time.Second); got.Type != c.want {
			t.Fatalf("direct auth with token %q: want %s, got %+v", c.token, c.want, got)
		}
		_ = conn.CloseNow()
	}

	// 3. Direct TLS endpoint accepts valid token and serves full protocol.
	directConn, _, err := websocket.Dial(ctx, directWSURL, &websocket.DialOptions{HTTPClient: insecureClient})
	if err != nil {
		t.Fatalf("dial direct client: %v", err)
	}
	defer directConn.CloseNow()
	if err := writeWSJSON(ctx, directConn, ClientEnvelope{Type: "auth", Token: secret}); err != nil {
		t.Fatal(err)
	}
	authOK := waitForClientType(t, directConn, "auth_ok", nil)
	if !authOK.Online {
		t.Fatalf("expected direct auth_ok online=true")
	}
	directSync := waitForClientType(t, directConn, "state_sync", nil)
	if directSync.DirectURL != directURL {
		t.Fatalf("expected direct state_sync direct_url=%q, got %q", directURL, directSync.DirectURL)
	}

	// 4. Shut down the relay server completely: direct client must keep working!
	_ = relayConn.CloseNow()
	srv.Close()
	ts.Close()

	if err := writeWSJSON(ctx, directConn, ClientEnvelope{Type: "read_file", ReqID: "rf1", TaskID: task.ID, Path: "readme.md"}); err != nil {
		t.Fatal(err)
	}
	fc := waitForClientType(t, directConn, "file_content", func(e ClientEnvelope) bool { return e.ReqID == "rf1" })
	if !fc.OK || fc.File == nil || !strings.Contains(fc.File.Content, "# Direct") {
		t.Fatalf("expected direct read_file to work with relay offline, got %+v", fc)
	}

	if err := writeWSJSON(ctx, directConn, ClientEnvelope{Type: "list_files", ReqID: "index", TaskID: task.ID}); err != nil {
		t.Fatal(err)
	}
	index := waitForClientType(t, directConn, "file_list", nil)
	if !index.OK || index.FileListView == nil || len(index.Entries) != 1 || index.Entries[0].RelPath != "readme.md" {
		t.Fatalf("direct list_files with relay offline: %+v", index)
	}

	// Pinning a folder on desktop still pushes live task_update directly to the phone even with relay down!
	if !mgr.ToggleFolderPin(root) {
		t.Fatal("expected pin true")
	}
	waitForClientType(t, directConn, "task_update", func(e ClientEnvelope) bool {
		return len(e.PinnedFolders) == 1 && e.PinnedFolders[0] == root
	})

	// 5. Direct /healthz returns CORS header only for allowed origins.
	reqAllowed, _ := http.NewRequest(http.MethodGet, directURL+"/healthz", nil)
	reqAllowed.Header.Set("Origin", directURL)
	respAllowed, err := insecureClient.Do(reqAllowed)
	if err != nil {
		t.Fatalf("GET direct /healthz (allowed origin): %v", err)
	}
	respAllowed.Body.Close()
	if got := respAllowed.Header.Get("Access-Control-Allow-Origin"); got != directURL {
		t.Fatalf("allowed origin ACAO = %q, want %q", got, directURL)
	}

	reqDenied, _ := http.NewRequest(http.MethodGet, directURL+"/healthz", nil)
	reqDenied.Header.Set("Origin", "https://evil.example.com")
	respDenied, err := insecureClient.Do(reqDenied)
	if err != nil {
		t.Fatalf("GET direct /healthz (denied origin): %v", err)
	}
	respDenied.Body.Close()
	if got := respDenied.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("disallowed origin ACAO = %q, want empty", got)
	}

	// 6. Rotating the link revokes active direct clients and rejects the old secret.
	if _, err := agent.Rotate(); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	// Old secret must now be rejected on a fresh direct connection.
	oldConn, _, err := websocket.Dial(ctx, directWSURL, &websocket.DialOptions{HTTPClient: insecureClient})
	if err != nil {
		t.Fatalf("dial direct after rotate: %v", err)
	}
	defer oldConn.CloseNow()
	if err := writeWSJSON(ctx, oldConn, ClientEnvelope{Type: "auth", Token: secret}); err != nil {
		t.Fatal(err)
	}
	_ = waitForClientType(t, oldConn, "auth_err", nil)
}
