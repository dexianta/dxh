package remote

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

type mockAdapter struct {
	h      core.Harness
	events chan core.Event

	mu        sync.Mutex
	prompts   []string
	decisions []core.InputDecision
	cancelled int
	closed    bool
}

func newMockAdapter(h core.Harness) *mockAdapter {
	return &mockAdapter{
		h:      h,
		events: make(chan core.Event, 32),
	}
}

func (a *mockAdapter) Harness() core.Harness { return a.h }

func (a *mockAdapter) Start(ctx context.Context, opts adapter.StartOptions) (string, error) {
	a.events <- core.Event{Type: core.EventSessionReady, SessionID: "native-1", Timestamp: time.Now()}
	return "native-1", nil
}

func (a *mockAdapter) Resume(ctx context.Context, sessionID string, opts adapter.StartOptions) error {
	a.events <- core.Event{Type: core.EventSessionReady, SessionID: sessionID, Timestamp: time.Now()}
	return nil
}

func (a *mockAdapter) emit(evs ...core.Event) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	for _, ev := range evs {
		a.events <- ev
	}
}

func (a *mockAdapter) Prompt(ctx context.Context, text string) error {
	a.mu.Lock()
	a.prompts = append(a.prompts, text)
	a.mu.Unlock()

	if strings.Contains(text, "need-approval") {
		a.emit(
			core.Event{Type: core.EventStateChanged, State: core.StateRunning, Timestamp: time.Now()},
			core.Event{
				Type: core.EventInputRequest,
				InputReq: &core.InputRequest{
					ID:      "perm-1",
					Kind:    core.InputKindPermission,
					Title:   "Run shell command",
					Details: "git push origin main",
					Options: []core.InputOption{
						{ID: "allow_once", Label: "Allow once", Kind: "allow_once"},
						{ID: "deny", Label: "Deny", Kind: "deny"},
					},
				},
				Timestamp: time.Now(),
			},
		)
		return nil
	}
	a.emit(
		core.Event{Type: core.EventStateChanged, State: core.StateRunning, Timestamp: time.Now()},
		core.Event{Type: core.EventTextDelta, Text: "Remote echo: " + core.StripTopicsPromptPrefix(text), Timestamp: time.Now()},
		core.Event{Type: core.EventTurnDone, Timestamp: time.Now()},
	)
	return nil
}

func (a *mockAdapter) Respond(ctx context.Context, d core.InputDecision) error {
	a.mu.Lock()
	a.decisions = append(a.decisions, d)
	a.mu.Unlock()
	a.emit(
		core.Event{Type: core.EventTextDelta, Text: "Approved and finished.", Timestamp: time.Now()},
		core.Event{Type: core.EventTurnDone, Timestamp: time.Now()},
	)
	return nil
}

func (a *mockAdapter) Cancel(ctx context.Context) error {
	a.mu.Lock()
	a.cancelled++
	a.mu.Unlock()
	a.emit(core.Event{Type: core.EventTurnDone, Timestamp: time.Now()})
	return nil
}

func (a *mockAdapter) Close() error {
	a.mu.Lock()
	if !a.closed {
		a.closed = true
		close(a.events)
	}
	a.mu.Unlock()
	return nil
}

func (a *mockAdapter) Events() <-chan core.Event { return a.events }

func parseShareURL(t *testing.T, raw string) (tunnelID, secret string) {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse share url %q: %v", raw, err)
	}
	if !strings.HasPrefix(u.Path, "/r/") {
		t.Fatalf("expected /r/<id> path in %q", raw)
	}
	tunnelID = strings.TrimPrefix(u.Path, "/r/")
	secret = u.Fragment
	if tunnelID == "" || secret == "" {
		t.Fatalf("expected non-empty tunnelID and fragment secret in %q", raw)
	}
	return tunnelID, secret
}

func readClientEnvelope(t *testing.T, conn *websocket.Conn, timeout time.Duration) ClientEnvelope {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, raw, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read client ws: %v", err)
	}
	var env ClientEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal client ws: %v", err)
	}
	return env
}

func waitForClientType(t *testing.T, conn *websocket.Conn, wantType string, pred func(ClientEnvelope) bool) ClientEnvelope {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second) // a busy CI machine is many times slower than a desktop
	for time.Now().Before(deadline) {
		env := readClientEnvelope(t, conn, time.Until(deadline))
		if env.Type == wantType && (pred == nil || pred(env)) {
			return env
		}
	}
	t.Fatalf("timed out waiting for client frame type %q", wantType)
	return ClientEnvelope{}
}

func TestRemoteServerAndAgentEndToEnd(t *testing.T) {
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

	var adMu sync.Mutex
	var lastAdapter *mockAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		a := newMockAdapter(h)
		adMu.Lock()
		lastAdapter = a
		adMu.Unlock()
		return a, nil
	})

	cwd := t.TempDir()
	task, err := mgr.CreateTask("phone-test", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	srv := NewServer(ServerConfig{HostToken: "host-secret-123"})
	defer srv.Close()
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	// 1. Verify wrong host token is rejected with 401.
	badWSURL, _ := buildHostWSURL(httpSrv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	_, resp, dialErr := websocket.Dial(ctx, badWSURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer wrong"}},
	})
	cancel()
	if dialErr == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad host token, got err=%v resp=%v", dialErr, resp)
	}

	// 2. Start Agent with valid host token and wait for registration.
	agent, err := StartAgent(mgr, AgentConfig{
		ServerURL:     httpSrv.URL,
		HostToken:     "host-secret-123",
		DefaultTaskID: task.ID,
		DefaultCwd:    cwd,
	})
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	defer agent.Stop()

	var shareURL string
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		st := agent.Status()
		if st.Connected && st.ShareURL != "" {
			shareURL = st.ShareURL
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if shareURL == "" {
		t.Fatalf("agent did not register in time: %+v", agent.Status())
	}
	tunnelID, secret := parseShareURL(t, shareURL)

	// 3. Verify GET /r/<id> serves HTML with no-store & no-referrer headers.
	pageResp, err := http.Get(httpSrv.URL + "/r/" + tunnelID)
	if err != nil {
		t.Fatalf("GET remote page: %v", err)
	}
	pageResp.Body.Close()
	if pageResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for /r/%s, got %d", tunnelID, pageResp.StatusCode)
	}
	if cc := pageResp.Header.Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("expected Cache-Control: no-store, got %q", cc)
	}
	if rp := pageResp.Header.Get("Referrer-Policy"); rp != "no-referrer" {
		t.Fatalf("expected Referrer-Policy: no-referrer, got %q", rp)
	}

	// 4. Verify client WS with wrong capability secret is rejected.
	clientWSURL := strings.Replace(httpSrv.URL, "http://", "ws://", 1) + "/ws/client?tunnel=" + tunnelID
	badConn, _, err := websocket.Dial(context.Background(), clientWSURL, nil)
	if err != nil {
		t.Fatalf("dial client ws: %v", err)
	}
	_ = writeWSJSON(context.Background(), badConn, ClientEnvelope{Type: "auth", Token: "bad-secret"})
	errEnv := readClientEnvelope(t, badConn, 3*time.Second)
	_ = badConn.CloseNow()
	if errEnv.Type != "auth_err" {
		t.Fatalf("expected auth_err for bad secret, got %+v", errEnv)
	}

	// 5. Connect authenticated phone client and verify state_sync.
	phone, _, err := websocket.Dial(context.Background(), clientWSURL, nil)
	if err != nil {
		t.Fatalf("dial phone ws: %v", err)
	}
	defer phone.CloseNow()

	if err := writeWSJSON(context.Background(), phone, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)}); err != nil {
		t.Fatalf("send auth: %v", err)
	}
	authOK := readClientEnvelope(t, phone, 3*time.Second)
	if authOK.Type != "auth_ok" || !authOK.Online {
		t.Fatalf("expected auth_ok online=true, got %+v", authOK)
	}
	syncEnv := waitForClientType(t, phone, "state_sync", nil)
	if syncEnv.Task == nil || syncEnv.Task.ID != task.ID {
		t.Fatalf("expected state_sync for default task %s, got %+v", task.ID, syncEnv.Task)
	}
	if len(syncEnv.Sessions) == 0 {
		t.Fatalf("expected sessions list in state_sync")
	}

	// 6. Send a prompt from the phone and observe streamed reply back on the phone.
	if err := writeWSJSON(context.Background(), phone, ClientEnvelope{
		Type:   "send_prompt",
		ReqID:  "r1",
		TaskID: task.ID,
		Text:   "hello from iphone",
	}); err != nil {
		t.Fatalf("send_prompt: %v", err)
	}
	upd := waitForClientType(t, phone, "task_update", func(e ClientEnvelope) bool {
		if e.Task == nil {
			return false
		}
		for _, it := range e.Task.Timeline {
			if it.Kind == "assistant" && strings.Contains(it.Text, "Remote echo: hello from iphone") {
				return true
			}
		}
		return false
	})
	if upd.Task.State != core.StateIdle {
		t.Fatalf("expected idle after turn done, got %s", upd.Task.State)
	}

	// 7. Switch to ask mode from phone, trigger a permission prompt, and approve it from the phone.
	_ = writeWSJSON(context.Background(), phone, ClientEnvelope{
		Type:   "set_permission",
		ReqID:  "r2a",
		TaskID: task.ID,
		Mode:   core.PermAsk,
	})
	waitForClientType(t, phone, "state_sync", func(e ClientEnvelope) bool {
		return e.Task != nil && e.Task.PermissionMode == core.PermAsk
	})

	if err := writeWSJSON(context.Background(), phone, ClientEnvelope{
		Type:   "send_prompt",
		ReqID:  "r2",
		TaskID: task.ID,
		Text:   "please run need-approval",
	}); err != nil {
		t.Fatalf("send_prompt approval: %v", err)
	}
	waitForClientType(t, phone, "task_update", func(e ClientEnvelope) bool {
		return e.Task != nil && e.Task.PendingInput != nil && e.Task.PendingInput.ID == "perm-1"
	})

	if err := writeWSJSON(context.Background(), phone, ClientEnvelope{
		Type:   "respond_input",
		ReqID:  "r3",
		TaskID: task.ID,
		Decision: &core.InputDecision{
			RequestID: "perm-1",
			Action:    "allow_once",
			OptionID:  "allow_once",
		},
	}); err != nil {
		t.Fatalf("respond_input: %v", err)
	}
	waitForClientType(t, phone, "task_update", func(e ClientEnvelope) bool {
		if e.Task == nil || e.Task.PendingInput != nil {
			return false
		}
		for _, it := range e.Task.Timeline {
			if it.Kind == "assistant" && strings.Contains(it.Text, "Approved and finished.") {
				return true
			}
		}
		return false
	})

	adMu.Lock()
	gotDecisions := len(lastAdapter.decisions)
	adMu.Unlock()
	if gotDecisions != 1 {
		t.Fatalf("expected 1 adapter decision, got %d", gotDecisions)
	}

	// 8. Control actions from phone: switch harness, change permissions, rename, create new session.
	_ = writeWSJSON(context.Background(), phone, ClientEnvelope{
		Type:    "switch_harness",
		ReqID:   "r4",
		TaskID:  task.ID,
		Harness: core.HarnessClaude,
	})
	// It opens a new claude session and leaves this one on codex.
	waitForClientType(t, phone, "state_sync", func(e ClientEnvelope) bool {
		return e.Task != nil && e.Task.ID != task.ID && e.Task.Harness == core.HarnessClaude
	})
	if s, _ := mgr.SnapshotMeta(task.ID); s.Task.ActiveHarness == core.HarnessClaude {
		t.Fatal("the original session changed harness")
	}
	_ = writeWSJSON(context.Background(), phone, ClientEnvelope{Type: "select_task", TaskID: task.ID})

	_ = writeWSJSON(context.Background(), phone, ClientEnvelope{
		Type:   "set_permission",
		ReqID:  "r5",
		TaskID: task.ID,
		Mode:   core.PermAsk,
	})
	waitForClientType(t, phone, "state_sync", func(e ClientEnvelope) bool {
		return e.Task != nil && e.Task.PermissionMode == core.PermAsk
	})

	_ = writeWSJSON(context.Background(), phone, ClientEnvelope{
		Type:    "create_task",
		ReqID:   "r6",
		Name:    "mobile-spawned",
		Harness: core.HarnessCodex,
		Cwd:     cwd,
	})
	created := waitForClientType(t, phone, "state_sync", func(e ClientEnvelope) bool {
		return e.Task != nil && e.Task.Name == "mobile-spawned" && e.Task.Harness == core.HarnessCodex
	})
	if created.Task.ID == task.ID {
		t.Fatalf("expected newly created task ID different from %s", task.ID)
	}

	// 9. Rotate link: connected phone receives revoked and new secret works.
	newShareURL, err := agent.Rotate()
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	revEnv := waitForClientType(t, phone, "revoked", nil)
	if revEnv.Reason == "" {
		t.Fatalf("expected revoke reason on rotate")
	}
	_, newSecret := parseShareURL(t, newShareURL)
	if newSecret == secret {
		t.Fatalf("expected rotated secret to differ")
	}

	// Verify new secret authenticates cleanly.
	phone2, _, err := websocket.Dial(context.Background(), clientWSURL, nil)
	if err != nil {
		t.Fatalf("dial phone2 ws: %v", err)
	}
	defer phone2.CloseNow()
	_ = writeWSJSON(context.Background(), phone2, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(newSecret)})
	authOK2 := readClientEnvelope(t, phone2, 3*time.Second)
	if authOK2.Type != "auth_ok" {
		t.Fatalf("expected auth_ok with rotated secret, got %+v", authOK2)
	}

	// 10. Stop revokes tunnel and healthz reports 0 tunnels.
	agent.Stop()
	waitForClientType(t, phone2, "revoked", nil)

	hResp, err := http.Get(httpSrv.URL + "/healthz")
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	var health struct {
		Status  string `json:"status"`
		Tunnels int    `json:"tunnels"`
	}
	_ = json.NewDecoder(hResp.Body).Decode(&health)
	hResp.Body.Close()
	if health.Status != "ok" || health.Tunnels != 0 {
		t.Fatalf("expected healthz ok with 0 tunnels after Stop, got %+v", health)
	}
}

func TestRemoteLocalModeAndQR(t *testing.T) {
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

	agent, err := StartAgent(mgr, AgentConfig{LocalListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("start local agent: %v", err)
	}
	defer agent.Stop()

	var shareURL string
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		s := agent.Status()
		if s.Connected && s.ShareURL != "" {
			shareURL = s.ShareURL
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if shareURL == "" {
		t.Fatalf("local agent failed to connect: %+v", agent.Status())
	}
	if !agent.Status().LocalMode {
		t.Fatalf("expected LocalMode=true")
	}

	rows, err := RenderHalfBlockQR(shareURL)
	if err != nil {
		t.Fatalf("render qr: %v", err)
	}
	if len(rows) < 10 {
		t.Fatalf("expected non-trivial QR rows, got %d", len(rows))
	}
}

func TestRemoteHelpersAndValidation(t *testing.T) {
	// Rune-safe auto-name truncation must never split multi-byte UTF-8 characters.
	got := truncateRunesSingleLine("修复手机远程控制连接断开后\n自动重连和中文标题截断的问题测试字符串一二三四五六七八九十", 12)
	if !strings.HasSuffix(got, "…") || strings.Contains(got, "\n") {
		t.Fatalf("unexpected truncated name: %q", got)
	}
	if len([]rune(strings.TrimSuffix(got, "…"))) != 12 {
		t.Fatalf("expected 12 runes before ellipsis, got %q", got)
	}

	// Untrusted X-Forwarded-* headers must be ignored by default in publicBaseURL and pageCSP.
	srv := NewServer(ServerConfig{})
	defer srv.Close()
	req := httptest.NewRequest("GET", "http://relay.local/ws/host", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "evil.example.com")
	if base := srv.publicBaseURL(req); base != "http://relay.local" {
		t.Fatalf("expected untrusted X-Forwarded-* ignored, got %q", base)
	}
	if csp := srv.pageCSP(req); strings.Contains(csp, "evil.example.com") {
		t.Fatalf("expected untrusted X-Forwarded-Host ignored in CSP, got %q", csp)
	}

	// With TrustProxyHeaders=true, valid headers are honored while spoofed/invalid ones are rejected.
	proxySrv := NewServer(ServerConfig{TrustProxyHeaders: true})
	defer proxySrv.Close()
	reqProxy := httptest.NewRequest("GET", "http://relay.local/ws/host", nil)
	reqProxy.Header.Set("X-Forwarded-Proto", "javascript")
	reqProxy.Header.Set("X-Forwarded-Host", "evil.com; script-src 'unsafe-inline'")
	if base := proxySrv.publicBaseURL(reqProxy); base != "http://relay.local" {
		t.Fatalf("expected spoofed forwarded headers rejected, got %q", base)
	}
	reqProxy.Header.Set("X-Forwarded-Proto", "https")
	reqProxy.Header.Set("X-Forwarded-Host", "dxh.example.com")
	if base := proxySrv.publicBaseURL(reqProxy); base != "https://dxh.example.com" {
		t.Fatalf("expected valid trusted forwarded headers, got %q", base)
	}

	// ProbeServer: verifies connectivity, relay identity, and host auth code.
	authSrv := NewServer(ServerConfig{HostToken: "my-host-code"})
	defer authSrv.Close()
	authHTTP := httptest.NewServer(authSrv.Handler())
	defer authHTTP.Close()

	// Wrong code -> 401 error.
	if _, err := ProbeServer(context.Background(), authHTTP.URL, "wrong", false); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 probe error for wrong code, got %v", err)
	}
	// Correct code -> OK with AuthRequired=true.
	res, err := ProbeServer(context.Background(), authHTTP.URL, "my-host-code", false)
	if err != nil {
		t.Fatalf("expected probe success, got %v", err)
	}
	if !res.AuthRequired || res.ServerURL != authHTTP.URL || res.Version == "" {
		t.Fatalf("unexpected probe result: %+v", res)
	}

	// Non-dxh server -> helpful error.
	otherHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello world"))
	}))
	defer otherHTTP.Close()
	if _, err := ProbeServer(context.Background(), otherHTTP.URL, "", false); err == nil || !strings.Contains(err.Error(), "valid dxh relay") {
		t.Fatalf("expected non-dxh relay error, got %v", err)
	}

	// HTTP-only proxy (blocks WebSocket upgrade on /ws/host) -> rejected with WebSocket hint.
	noWS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/host/check" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok","version":"0.1.16","auth_required":false}`))
			return
		}
		http.Error(w, "upgrade not supported", http.StatusUpgradeRequired)
	}))
	defer noWS.Close()
	if _, err := ProbeServer(context.Background(), noWS.URL, "", false); err == nil || !strings.Contains(err.Error(), "WebSocket upgrade failed") {
		t.Fatalf("expected WebSocket upgrade failure error, got %v", err)
	}
}

func TestServerPWAAssetsAndRoutes(t *testing.T) {
	srv := NewServer(ServerConfig{ServePWA: true})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Both "/" and "/r/{tunnelID}" serve the installable PWA app shell.
	for _, path := range []string{"/", "/r/demo-tunnel"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		bodyBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d, want 200", path, resp.StatusCode)
		}
		body := string(bodyBytes)
		for _, want := range []string{
			`rel="manifest" href="/manifest.webmanifest?v=5"`,
			`rel="apple-touch-icon"`,
			`navigator.serviceWorker.register(appBase + 'sw.js')`,
			`dxh_remote_hosts_v1`,
			`connectSheet`,
		} {
			if !strings.Contains(body, want) {
				t.Fatalf("GET %s missing %q", path, want)
			}
		}
		if got := resp.Header.Get("X-Robots-Tag"); !strings.Contains(got, "noindex") {
			t.Fatalf("GET %s missing noindex header, got %q", path, got)
		}
	}

	// 2. Web App Manifest is valid standalone JSON.
	mResp, err := http.Get(ts.URL + "/manifest.webmanifest?v=5")
	if err != nil {
		t.Fatalf("GET manifest: %v", err)
	}
	defer mResp.Body.Close()
	if mResp.StatusCode != http.StatusOK || !strings.Contains(mResp.Header.Get("Content-Type"), "application/manifest+json") {
		t.Fatalf("manifest status=%d ct=%q", mResp.StatusCode, mResp.Header.Get("Content-Type"))
	}
	var manifest struct {
		ID        string `json:"id"`
		ShortName string `json:"short_name"`
		Display   string `json:"display"`
		StartURL  string `json:"start_url"`
		Icons     []struct {
			Src     string `json:"src"`
			Sizes   string `json:"sizes"`
			Purpose string `json:"purpose"`
		} `json:"icons"`
	}
	if err := json.NewDecoder(mResp.Body).Decode(&manifest); err != nil {
		t.Fatalf("decode manifest: %v", err)
	}
	if manifest.ID != "/" || manifest.ShortName != "dxh" || manifest.Display != "standalone" || manifest.StartURL != "/" || len(manifest.Icons) < 3 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}

	// 3. Service Worker serves JS with Service-Worker-Allowed: / and no-cache.
	swResp, err := http.Get(ts.URL + "/sw.js")
	if err != nil {
		t.Fatalf("GET sw.js: %v", err)
	}
	swBytes, _ := io.ReadAll(swResp.Body)
	swResp.Body.Close()
	if swResp.StatusCode != http.StatusOK || !strings.Contains(swResp.Header.Get("Content-Type"), "javascript") {
		t.Fatalf("sw.js status=%d ct=%q", swResp.StatusCode, swResp.Header.Get("Content-Type"))
	}
	if swResp.Header.Get("Service-Worker-Allowed") != "/" {
		t.Fatalf("expected Service-Worker-Allowed: /, got %q", swResp.Header.Get("Service-Worker-Allowed"))
	}
	if !strings.Contains(string(swBytes), "dxh-pwa-v") {
		t.Fatalf("expected cache name in sw.js")
	}
	if !strings.Contains(string(swBytes), "'/manifest.webmanifest?v=5'") {
		t.Fatal("offline cache should contain the manifest linked in the app shell")
	}
	for _, icon := range manifest.Icons {
		if !strings.Contains(string(swBytes), "'"+icon.Src+"'") {
			t.Errorf("manifest icon %q missing from offline cache", icon.Src)
		}
	}

	// 3b. Bundled QR decoder (/jsqr.min.js) serves JS for iPadOS/iOS in-app camera scanning.
	qrResp, err := http.Get(ts.URL + "/jsqr.min.js")
	if err != nil {
		t.Fatalf("GET jsqr.min.js: %v", err)
	}
	qrBytes, _ := io.ReadAll(qrResp.Body)
	qrResp.Body.Close()
	if qrResp.StatusCode != http.StatusOK || !strings.Contains(qrResp.Header.Get("Content-Type"), "javascript") || len(qrBytes) < 10000 {
		t.Fatalf("jsqr.min.js status=%d ct=%q len=%d", qrResp.StatusCode, qrResp.Header.Get("Content-Type"), len(qrBytes))
	}

	// 4. The manifest must point at the actual cache-versioned launcher icons.
	for _, want := range []struct{ path, size, purpose string }{
		{"/icons/icon-192.png", "192x192", "any"},
		{"/icons/icon-512.png", "512x512", "any"},
		{"/icons/icon-maskable-512.png", "512x512", "maskable"},
	} {
		found := false
		for _, icon := range manifest.Icons {
			if u, err := url.Parse(icon.Src); err == nil && u.Path == want.path && u.Query().Get("v") != "" &&
				icon.Sizes == want.size && icon.Purpose == want.purpose {
				found = true
			}
		}
		if !found {
			t.Errorf("missing launcher icon %+v", want)
		}
	}

	// All PNG icon endpoints return valid PNGs with exact dimensions.
	iconChecks := []struct {
		path string
		size int
	}{
		{"/apple-touch-icon.png", 180},
		{"/icons/icon-180.png", 180},
		{"/icons/icon-192.png", 192},
		{"/icons/icon-512.png", 512},
		{"/icons/icon-maskable-512.png", 512},
	}
	for _, tc := range iconChecks {
		resp, err := http.Get(ts.URL + tc.path)
		if err != nil {
			t.Fatalf("GET %s: %v", tc.path, err)
		}
		img, decErr := png.Decode(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || decErr != nil {
			t.Fatalf("GET %s status=%d decodeErr=%v", tc.path, resp.StatusCode, decErr)
		}
		if img.Bounds().Dx() != tc.size || img.Bounds().Dy() != tc.size {
			t.Fatalf("GET %s dims=%dx%d, want %dx%d", tc.path, img.Bounds().Dx(), img.Bounds().Dy(), tc.size, tc.size)
		}
		if _, _, _, a := img.At(0, 0).RGBA(); a != 0xffff {
			t.Errorf("expected full-bleed icon at %s", tc.path)
		}
	}

	// 5. SVG favicon works cleanly.
	svgResp, err := http.Get(ts.URL + "/icons/icon.svg")
	if err != nil {
		t.Fatalf("GET icon.svg: %v", err)
	}
	svgBytes, _ := io.ReadAll(svgResp.Body)
	svgResp.Body.Close()
	if svgResp.StatusCode != http.StatusOK || !strings.Contains(svgResp.Header.Get("Content-Type"), "image/svg+xml") || !strings.Contains(string(svgBytes), "<svg") {
		t.Fatalf("unexpected icon.svg response: status=%d ct=%q", svgResp.StatusCode, svgResp.Header.Get("Content-Type"))
	}
}

func TestSessionPreviewExtraction(t *testing.T) {
	// 1. Assistant markdown reply is cleaned to crisp plain text.
	msg, role := snapshotPreview(manager.TaskSnapshot{
		Timeline: []manager.TimelineItem{
			{Kind: "user", Text: "fix the sidebar"},
			{Kind: "assistant", Text: "## Done\n- **Fixed** [index.html](file:///repo/index.html) and `sw.js`!"},
		},
	})
	if role != "assistant" || msg != "Done Fixed index.html and sw.js!" {
		t.Fatalf("unexpected assistant preview: role=%q msg=%q", role, msg)
	}

	// 2. Unanswered user message shows as user role.
	msg, role = snapshotPreview(manager.TaskSnapshot{
		Timeline: []manager.TimelineItem{
			{Kind: "assistant", Text: "earlier reply"},
			{Kind: "user", Text: "can we add a preview snippet?"},
		},
	})
	if role != "user" || msg != "can we add a preview snippet?" {
		t.Fatalf("unexpected user preview: role=%q msg=%q", role, msg)
	}

	// 3. Pending input takes top priority.
	msg, role = snapshotPreview(manager.TaskSnapshot{
		PendingInput: &core.InputRequest{Title: "Approve command", Details: "git push origin main"},
		Timeline:     []manager.TimelineItem{{Kind: "assistant", Text: "ready to push"}},
	})
	if role != "input" || !strings.Contains(msg, "Approve command") || !strings.Contains(msg, "git push") {
		t.Fatalf("unexpected input preview: role=%q msg=%q", role, msg)
	}

	// 4. Discovered session falls back from Summary to PromptPreview.
	msg, role = discoveredPreview(discover.Session{PromptPreview: "refactor auth middleware"})
	if role != "user" || msg != "refactor auth middleware" {
		t.Fatalf("unexpected discovered fallback preview: role=%q msg=%q", role, msg)
	}
}

func TestRemoteNotesEndToEnd(t *testing.T) {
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
	mgr.SetParkedDir(filepath.Join(t.TempDir(), "parked"))
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newMockAdapter(h), nil
	})

	cwd := t.TempDir()
	task, err := mgr.CreateTask("notes-test", core.HarnessAgy, cwd)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	srv := NewServer(ServerConfig{})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	agent, err := StartAgent(mgr, AgentConfig{
		ServerURL:     ts.URL,
		DefaultTaskID: task.ID,
		DefaultCwd:    cwd,
	})
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	defer agent.Stop()

	deadline := time.Now().Add(5 * time.Second)
	var shareURL string
	for time.Now().Before(deadline) {
		if st := agent.Status(); st.Connected && st.ShareURL != "" {
			shareURL = st.ShareURL
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if shareURL == "" {
		t.Fatalf("agent did not register")
	}
	tunnelID, secret := parseShareURL(t, shareURL)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/client?tunnel=" + tunnelID
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial client: %v", err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)

	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)}); err != nil {
		t.Fatalf("write auth: %v", err)
	}
	_ = waitForClientType(t, conn, "auth_ok", nil)
	_ = waitForClientType(t, conn, "state_sync", nil)

	send := func(env ClientEnvelope) {
		t.Helper()
		if err := writeWSJSON(ctx, conn, env); err != nil {
			t.Fatal(err)
		}
	}
	send(ClientEnvelope{Type: "save_note", ReqID: "n1", TaskID: task.ID, Text: "First thought"})
	first := waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return len(e.Parked) == 1 && e.Parked[0].Kind == "note"
	})
	id := first.Parked[0].ID
	send(ClientEnvelope{Type: "save_note", ReqID: "n2", TaskID: task.ID, Text: "Second thought"})
	waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return len(e.Parked) == 2
	})
	send(ClientEnvelope{Type: "update_note", ReqID: "n3", ItemID: id, Text: "Edited thought"})
	waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return len(e.Parked) == 2 && e.Parked[0].ID == id && e.Parked[0].Note == "Edited thought"
	})
	snap, _ := mgr.Snapshot(task.ID)
	if snap.Live || len(snap.Timeline) > 0 {
		t.Fatal("saving and editing notes should not send any prompts")
	}

	send(ClientEnvelope{Type: "quick_park", ReqID: "p1", TaskID: task.ID, Text: "Parked work"})
	parked := waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return len(e.Parked) == 3 && e.Parked[0].Kind == "park"
	})
	send(ClientEnvelope{Type: "load_parked", ReqID: "p2", TaskID: task.ID, ItemID: parked.Parked[0].ID})
	waitForClientType(t, conn, "action_result", func(e ClientEnvelope) bool {
		return e.ReqID == "p2" && e.OK
	})
	send(ClientEnvelope{Type: "delete_parked", ReqID: "n4", ItemID: id})
	waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return len(e.Parked) == 2
	})
}

func TestSessionAttentionRespectsSeenAndAge(t *testing.T) {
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

	a := &Agent{mgr: mgr}
	now := time.Now()

	// 1. Recent unseen question -> NeedsInput=true, Unread=false.
	if ni, un := a.classifyAttention("claude:s1", core.StateIdle, false, true, false, now.Add(-5*time.Minute)); !ni || un {
		t.Fatalf("expected recent unseen question => needsInput=true unread=false, got ni=%v un=%v", ni, un)
	}

	// 2. Viewing clears unread but keeps the question open until explicitly dismissed.
	mgr.MarkSessionSeen("claude:s1", now)
	if ni, un := a.classifyAttention("claude:s1", core.StateIdle, false, true, false, now.Add(-5*time.Minute)); !ni || un {
		t.Fatalf("expected viewed question to stay open, got ni=%v un=%v", ni, un)
	}
	mgr.DismissSessionQuestion("claude:s1", now.Add(-5*time.Minute))
	if ni, un := a.classifyAttention("claude:s1", core.StateIdle, false, true, false, now.Add(-5*time.Minute)); ni || un {
		t.Fatalf("expected dismissed question to clear, got ni=%v un=%v", ni, un)
	}
	meta, err := st.ListSessionMeta()
	if err != nil || !meta["claude:s1"].QuestionDismissedAt.Equal(now.Add(-5*time.Minute)) {
		t.Fatalf("dismissal did not persist: %+v, %v", meta["claude:s1"], err)
	}
	if ni, _ := a.classifyAttention("claude:s1", core.StateIdle, false, true, false, now.Add(-4*time.Minute)); !ni {
		t.Fatal("dismissing one question also cleared the next one")
	}

	// 3. New turn arriving AFTER LastSeenAt lights up again.
	if ni, un := a.classifyAttention("claude:s1", core.StateIdle, false, false, false, now.Add(5*time.Second)); ni || !un {
		t.Fatalf("expected new reply after seen => needsInput=false unread=true, got ni=%v un=%v", ni, un)
	}

	// 4. Stale unseen session (>24h) ending in "?" must NOT linger in Needs you or Unread.
	if ni, un := a.classifyAttention("claude:old", core.StateIdle, false, true, false, now.Add(-36*time.Hour)); ni || un {
		t.Fatalf("expected >24h unseen question => needsInput=false unread=false, got ni=%v un=%v", ni, un)
	}

	// 5. Real blocking PendingInput stays true even after MarkSessionSeen.
	mgr.MarkSessionSeen("codex:blocked", now)
	if ni, un := a.classifyAttention("codex:blocked", core.StateNeedsInput, false, false, true, now.Add(-1*time.Minute)); !ni || un {
		t.Fatalf("expected blocking input => needsInput=true unread=false, got ni=%v un=%v", ni, un)
	}

	// 6. Discovered "needs_input" (no live PendingInput) clears once read!
	mgr.MarkSessionSeen("agy:disc-wait", now)
	if ni, un := a.classifyAttention("agy:disc-wait", core.StateNeedsInput, false, false, false, now.Add(-1*time.Minute)); ni || un {
		t.Fatalf("expected seen discovered needs_input => needsInput=false unread=false, got ni=%v un=%v", ni, un)
	}

	// 7. Manual MarkSessionUnread pins Unread=true (distinct from Needs you) until marked seen again!
	mgr.MarkSessionUnread("claude:s1")
	if ni, un := a.classifyAttention("claude:s1", core.StateIdle, false, false, false, now.Add(-5*time.Hour)); ni || !un {
		t.Fatalf("expected manual MarkSessionUnread => needsInput=false unread=true, got ni=%v un=%v", ni, un)
	}
	mgr.MarkSessionSeen("claude:s1", now.Add(time.Minute))
	if ni, un := a.classifyAttention("claude:s1", core.StateIdle, false, false, false, now.Add(-5*time.Hour)); ni || un {
		t.Fatalf("expected MarkSessionSeen to clear MarkedUnread, got ni=%v un=%v", ni, un)
	}
}

func TestSaveUploadedImagesValidation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	// Minimal valid 1x1 PNG.
	const tinyPNGB64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

	atts, err := saveUploadedImages([]ImageUpload{
		{Name: "../../shot.png", MimeType: "image/png", Data: "data:image/png;base64," + tinyPNGB64},
	})
	if err != nil {
		t.Fatalf("expected valid PNG upload to succeed, got: %v", err)
	}
	if len(atts) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(atts))
	}
	defer os.Remove(atts[0].Path)
	if atts[0].MimeType != "image/png" || atts[0].Name != "shot.png" || atts[0].Size <= 0 {
		t.Fatalf("unexpected attachment metadata: %+v", atts[0])
	}
	if _, err := os.Stat(atts[0].Path); err != nil {
		t.Fatalf("expected saved file at %q: %v", atts[0].Path, err)
	}

	// Reject non-image payloads even if client claims image/png.
	if _, err := saveUploadedImages([]ImageUpload{
		{Name: "fake.png", MimeType: "image/png", Data: "PGh0bWw+bm90IGFuIGltYWdlPC9odG1sPg=="},
	}); err == nil {
		t.Fatalf("expected non-image payload to be rejected")
	}

	// Reject too many images.
	many := make([]ImageUpload, maxUploadedImages+1)
	for i := range many {
		many[i] = ImageUpload{Name: "a.png", Data: tinyPNGB64}
	}
	if _, err := saveUploadedImages(many); err == nil {
		t.Fatalf("expected >%d images to be rejected", maxUploadedImages)
	}
}

func TestRemotePinnedFoldersSyncAndToggle(t *testing.T) {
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

	dirA := filepath.Join(t.TempDir(), "alpha")
	dirB := filepath.Join(t.TempDir(), "beta")
	dirArchived := filepath.Join(t.TempDir(), "archived")
	// Pin alpha first, then beta, then an archived folder (archived should be excluded).
	if !mgr.ToggleFolderPin(dirA) {
		t.Fatal("expected alpha pinned")
	}
	time.Sleep(5 * time.Millisecond)
	if !mgr.ToggleFolderPin(dirB) {
		t.Fatal("expected beta pinned")
	}
	time.Sleep(5 * time.Millisecond)
	if !mgr.ToggleFolderPin(dirArchived) {
		t.Fatal("expected archived pinned")
	}
	if !mgr.ToggleFolderArchive(dirArchived) {
		t.Fatal("expected archived folder archived")
	}

	task, err := mgr.CreateTask("t1", core.HarnessClaude, dirA)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	agent, err := StartAgent(mgr, AgentConfig{
		ServerURL:     ts.URL,
		DefaultTaskID: task.ID,
		DefaultCwd:    dirA,
	})
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	defer agent.Stop()

	deadline := time.Now().Add(5 * time.Second)
	var shareURL string
	for time.Now().Before(deadline) {
		if st := agent.Status(); st.Connected && st.ShareURL != "" {
			shareURL = st.ShareURL
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if shareURL == "" {
		t.Fatalf("agent did not register")
	}
	tunnelID, secret := parseShareURL(t, shareURL)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/client?tunnel=" + tunnelID
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial client: %v", err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)

	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)}); err != nil {
		t.Fatalf("write auth: %v", err)
	}
	_ = waitForClientType(t, conn, "auth_ok", nil)
	syncEnv := waitForClientType(t, conn, "state_sync", nil)
	if len(syncEnv.PinnedFolders) != 2 || syncEnv.PinnedFolders[0] != dirA || syncEnv.PinnedFolders[1] != dirB {
		t.Fatalf("expected pinned_folders [%q, %q], got %v", dirA, dirB, syncEnv.PinnedFolders)
	}

	// Unpin alpha from mobile -> persists in manager and broadcasts updated pinned_folders.
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "toggle_folder_pin", ReqID: "pf1", Cwd: dirA}); err != nil {
		t.Fatal(err)
	}
	waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return len(e.PinnedFolders) == 1 && e.PinnedFolders[0] == dirB
	})
	if _, stillPinned := mgr.PinnedFolders()[dirA]; stillPinned {
		t.Fatalf("expected %q to be unpinned in manager", dirA)
	}

	// Unpin last active pinned folder (beta) -> broadcasts empty pinned_folders.
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "toggle_folder_pin", ReqID: "pf2", Cwd: dirB}); err != nil {
		t.Fatal(err)
	}
	waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return len(e.PinnedFolders) == 0
	})

	// Pinning from desktop notifies mobile automatically.
	if !mgr.ToggleFolderPin(dirA) {
		t.Fatal("expected desktop re-pin to return true")
	}
	waitForClientType(t, conn, "task_update", func(e ClientEnvelope) bool {
		return len(e.PinnedFolders) == 1 && e.PinnedFolders[0] == dirA
	})
}

func TestRemoteReadFilePreview(t *testing.T) {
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
	subDir := filepath.Join(root, "pkg")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	subFile := filepath.Join(subDir, "hello.go")
	if err := os.WriteFile(subFile, []byte("package pkg\n\nfunc Hello() string {\n\treturn \"hi\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	binFile := filepath.Join(root, "data.bin")
	if err := os.WriteFile(binFile, []byte{0x00, 0x01, 0x02, 0x03}, 0o644); err != nil {
		t.Fatal(err)
	}

	task, err := mgr.CreateTask("t1", core.HarnessClaude, root)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	agent, err := StartAgent(mgr, AgentConfig{
		ServerURL:     ts.URL,
		DefaultTaskID: task.ID,
		DefaultCwd:    root,
	})
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	defer agent.Stop()

	deadline := time.Now().Add(5 * time.Second)
	var shareURL string
	for time.Now().Before(deadline) {
		if st := agent.Status(); st.Connected && st.ShareURL != "" {
			shareURL = st.ShareURL
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if shareURL == "" {
		t.Fatalf("agent did not register")
	}
	tunnelID, secret := parseShareURL(t, shareURL)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/client?tunnel=" + tunnelID
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial client: %v", err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)

	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)}); err != nil {
		t.Fatal(err)
	}
	_ = waitForClientType(t, conn, "auth_ok", nil)
	_ = waitForClientType(t, conn, "state_sync", nil)

	id := strings.Repeat("a", 64)
	art := core.Artifact{Name: "phone.png", MIME: "image/png", Data: []byte("retained image bytes")}
	if err := st.SaveArtifact(task.ID, id, art); err != nil {
		t.Fatal(err)
	}
	ref := core.ArtifactLink(id, art.Name)
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "read_file", ReqID: "artifact", TaskID: task.ID, Path: ref}); err != nil {
		t.Fatal(err)
	}
	asset := waitForClientType(t, conn, "file_content", func(e ClientEnvelope) bool { return e.ReqID == "artifact" })
	if !asset.OK || asset.File == nil || asset.File.Path != ref || asset.File.ImageData != base64.StdEncoding.EncodeToString(art.Data) {
		t.Fatal("paired device did not receive attachment")
	}

	// 1. Relative path with line range.
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "read_file", ReqID: "f1", TaskID: task.ID, Path: "pkg/hello.go:3-5"}); err != nil {
		t.Fatal(err)
	}
	resp := waitForClientType(t, conn, "file_content", func(e ClientEnvelope) bool { return e.ReqID == "f1" })
	if !resp.OK || resp.File == nil || resp.File.RelPath != "pkg/hello.go" || resp.File.FocusStart != 3 || resp.File.FocusEnd != 5 || resp.File.TotalLines != 5 {
		t.Fatalf("unexpected file preview: %+v (file=%+v)", resp, resp.File)
	}

	// 2. Bare basename resolved inside project folder.
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "read_file", ReqID: "f2", TaskID: task.ID, Path: "hello.go:4"}); err != nil {
		t.Fatal(err)
	}
	wantSubFile, _ := filepath.EvalSymlinks(subFile)
	if wantSubFile == "" {
		wantSubFile = subFile
	}
	resp2 := waitForClientType(t, conn, "file_content", func(e ClientEnvelope) bool { return e.ReqID == "f2" })
	if !resp2.OK || resp2.File == nil || resp2.File.Path != wantSubFile || resp2.File.FocusStart != 4 {
		t.Fatalf("expected bare basename resolution to %q, got %+v", wantSubFile, resp2.File)
	}

	// 3. Directory listing.
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "read_file", ReqID: "f3", TaskID: task.ID, Path: root}); err != nil {
		t.Fatal(err)
	}
	resp3 := waitForClientType(t, conn, "file_content", func(e ClientEnvelope) bool { return e.ReqID == "f3" })
	if !resp3.OK || resp3.File == nil || !resp3.File.IsDir || len(resp3.File.Entries) < 2 || !resp3.File.Entries[0].IsDir {
		t.Fatalf("expected directory entries with dirs first, got %+v", resp3.File)
	}

	// 4. Only an explicit download sends binary file contents.
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "read_file", ReqID: "f4", TaskID: task.ID, Path: binFile}); err != nil {
		t.Fatal(err)
	}
	resp4 := waitForClientType(t, conn, "file_content", func(e ClientEnvelope) bool { return e.ReqID == "f4" })
	if !resp4.OK || resp4.File == nil || !resp4.File.DownloadOnly || resp4.File.Content != "" {
		t.Fatalf("expected download-only metadata, got %+v", resp4)
	}
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "download_file", ReqID: "dl", Path: resp4.File.Path, TaskID: task.ID, Chunk: &FileChunk{Size: resp4.File.Size}}); err != nil {
		t.Fatal(err)
	}
	dl := waitForClientType(t, conn, "file_result", func(e ClientEnvelope) bool { return e.ReqID == "dl" })
	if !dl.OK || dl.Chunk == nil || string(dl.Chunk.Data) != "\x00\x01\x02\x03" {
		t.Fatalf("download: %+v", dl)
	}

	// 5. Files outside allowed project roots (absolute, ../ traversal, and symlink escape) must be denied.
	outsideDir := t.TempDir()
	secretFile := filepath.Join(outsideDir, "secret.key")
	if err := os.WriteFile(secretFile, []byte("TOP-SECRET-KEY\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "read_file", ReqID: "f5", TaskID: task.ID, Path: secretFile}); err != nil {
		t.Fatal(err)
	}
	resp5 := waitForClientType(t, conn, "file_content", func(e ClientEnvelope) bool { return e.ReqID == "f5" })
	if resp5.OK {
		t.Fatalf("expected outside-root absolute path rejected, got %+v", resp5.File)
	}
	// Symlink inside project pointing outside must also be rejected.
	escapeLink := filepath.Join(root, "escape.key")
	if err := os.Symlink(secretFile, escapeLink); err == nil {
		if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "read_file", ReqID: "f6", TaskID: task.ID, Path: "escape.key"}); err != nil {
			t.Fatal(err)
		}
		resp6 := waitForClientType(t, conn, "file_content", func(e ClientEnvelope) bool { return e.ReqID == "f6" })
		if resp6.OK {
			t.Fatalf("expected symlink escape rejected, got %+v", resp6.File)
		}
	}
	// Client-supplied msg.Cwd outside project roots must not widen the sandbox.
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "read_file", ReqID: "f7", TaskID: task.ID, Cwd: outsideDir, Path: "secret.key"}); err != nil {
		t.Fatal(err)
	}
	resp7 := waitForClientType(t, conn, "file_content", func(e ClientEnvelope) bool { return e.ReqID == "f7" })
	if resp7.OK {
		t.Fatalf("expected client-supplied Cwd outside roots rejected, got %+v", resp7.File)
	}

	// 6. Huge single-line minified file is capped instead of overflowing WS frame budget.
	bigLine := strings.Repeat("a", maxFilePreviewBytes*2)
	if err := os.WriteFile(filepath.Join(root, "minified.js"), []byte(bigLine), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "read_file", ReqID: "f8", TaskID: task.ID, Path: "minified.js"}); err != nil {
		t.Fatal(err)
	}
	resp8 := waitForClientType(t, conn, "file_content", func(e ClientEnvelope) bool { return e.ReqID == "f8" })
	if !resp8.OK || resp8.File == nil || !resp8.File.Truncated || len(resp8.File.Content) > maxFilePreviewBytes {
		t.Fatalf("expected huge single-line file capped <= %d bytes, got ok=%v trunc=%v len=%d", maxFilePreviewBytes, resp8.OK, resp8.File != nil && resp8.File.Truncated, len(resp8.File.Content))
	}

	// 7. Large self-contained HTML mockup (>1500 lines / >180KB) previews untruncated up to maxHTMLPreviewBytes.
	var htmlBuf strings.Builder
	htmlBuf.WriteString("<!doctype html><html><head><style>body{font-family:sans-serif}</style></head><body>\n")
	for i := 0; i < 2200; i++ {
		htmlBuf.WriteString("<div class=\"card\">Mockup UI style sample row for mobile preview verification</div>\n")
	}
	htmlBuf.WriteString("<!-- END_MOCKUP --></body></html>\n")
	if err := os.WriteFile(filepath.Join(root, "mockup.html"), []byte(htmlBuf.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "read_file", ReqID: "f9", TaskID: task.ID, Path: "mockup.html"}); err != nil {
		t.Fatal(err)
	}
	resp9 := waitForClientType(t, conn, "file_content", func(e ClientEnvelope) bool { return e.ReqID == "f9" })
	if !resp9.OK || resp9.File == nil || resp9.File.Truncated || !strings.Contains(resp9.File.Content, "<!-- END_MOCKUP -->") {
		t.Fatalf("expected 2200-line HTML mockup untruncated, got ok=%v trunc=%v len=%d", resp9.OK, resp9.File != nil && resp9.File.Truncated, len(resp9.File.Content))
	}
}

func TestSnapshotToTaskViewExposesSentAttachmentsWithoutPaths(t *testing.T) {
	ref := core.ArtifactLink(strings.Repeat("b", 64), "screen.png")
	snap := manager.TaskSnapshot{
		Task: core.Task{ID: "t1", Name: "demo", Cwd: "/repo/demo", ActiveHarness: core.HarnessClaude},
		Timeline: []manager.TimelineItem{
			{
				Kind:    "user",
				Harness: core.HarnessClaude,
				Text:    "▸ 📎 1 image(s) (12 KB)\ncheck layout",
				Attachments: []core.Attachment{
					{Path: "/Users/secret/.dxh/attachments/pasted-1.png", Name: "screen.png", MimeType: "image/png", Size: 12345, Ref: ref},
					{Path: "/Users/secret/.ssh/id_rsa", Name: "bad", MimeType: "image/png", Size: 99, Ref: "not-an-artifact"},
				},
			},
		},
	}
	tv := snapshotToTaskView(snap)
	if len(tv.Timeline) != 1 || len(tv.Timeline[0].Attachments) != 1 {
		t.Fatalf("expected 1 valid AttachmentView, got %+v", tv.Timeline)
	}
	att := tv.Timeline[0].Attachments[0]
	if att.Ref != ref || att.Name != "screen.png" || att.MimeType != "image/png" || att.Size != 12345 {
		t.Fatalf("unexpected AttachmentView: %+v", att)
	}
	raw, err := json.Marshal(tv)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "/Users/secret/") {
		t.Fatalf("TaskView JSON leaked host attachment path: %s", string(raw))
	}
}

func TestMobileHTMLPreviewSandboxAndCSP(t *testing.T) {
	srv := NewServer(ServerConfig{})
	req := httptest.NewRequest(http.MethodGet, "https://dxh.example.com/r/demo", nil)
	csp := srv.pageCSP(req)
	if !strings.Contains(csp, "frame-src 'self'") {
		t.Fatalf("expected pageCSP to allow sandboxed srcdoc frames via frame-src 'self', got: %s", csp)
	}

	rawHTML, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}
	html := string(rawHTML)
	for _, needle := range []string{
		"filePreviewKind",
		"btnFileViewport",
		"applyDesktopPreviewScale",
		"frame.setAttribute('sandbox', '')",
		"frame.srcdoc",
		"fv-html-mode",
		"data-note-del",
	} {
		if !strings.Contains(html, needle) {
			t.Fatalf("expected mobile UI index.html to contain %q", needle)
		}
	}
	if strings.Contains(html, "allow-same-origin") {
		t.Fatalf("HTML preview iframe must never grant allow-same-origin")
	}
}

func TestHostTokenIsolatesHostsByDefaultAndPeerHubOptsIn(t *testing.T) {
	// Default shared --host-token: admission gate ONLY, Peer Hub disabled (fail-closed).
	srv := NewServer(ServerConfig{
		HostToken: "shared-relay-gate",
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Missing or wrong gate token is still rejected with 401.
	resp, err := http.Get(ts.URL + "/api/host/check")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without host token, got %d", resp.StatusCode)
	}

	// 2. Valid gate token passes check and reports auth_required=true, peer_hub=false, isolated_hosts=true.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/host/check", nil)
	req.Header.Set("Authorization", "Bearer shared-relay-gate")
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with valid gate token, got %d", resp2.StatusCode)
	}
	var payload struct {
		AuthRequired  bool `json:"auth_required"`
		PeerHub       bool `json:"peer_hub"`
		IsolatedHosts bool `json:"isolated_hosts"`
	}
	if err := json.NewDecoder(resp2.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if !payload.AuthRequired || payload.PeerHub || !payload.IsolatedHosts {
		t.Fatalf("unexpected default isolated host check payload: %+v", payload)
	}

	// 3. Cross-host Peer Hub endpoints must return 403 Forbidden by default even with valid gate token.
	for _, ep := range []string{"/ws/peer-tunnel", "/ws/peer-bridge"} {
		preq, _ := http.NewRequest(http.MethodGet, ts.URL+ep, nil)
		preq.Header.Set("Authorization", "Bearer shared-relay-gate")
		presp, err := http.DefaultClient.Do(preq)
		if err != nil {
			t.Fatal(err)
		}
		presp.Body.Close()
		if presp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s without EnablePeerHub must return 403, got %d", ep, presp.StatusCode)
		}
	}

	// 4. Explicit EnablePeerHub opts into cross-host Peer Hub.
	hubSrv := NewServer(ServerConfig{
		HostToken:     "shared-relay-gate",
		EnablePeerHub: true,
	})
	defer hubSrv.Close()
	hubTS := httptest.NewServer(hubSrv.Handler())
	defer hubTS.Close()

	hreq, _ := http.NewRequest(http.MethodGet, hubTS.URL+"/api/host/check", nil)
	hreq.Header.Set("Authorization", "Bearer shared-relay-gate")
	hresp, err := http.DefaultClient.Do(hreq)
	if err != nil {
		t.Fatal(err)
	}
	defer hresp.Body.Close()
	var hubPayload struct {
		AuthRequired  bool `json:"auth_required"`
		PeerHub       bool `json:"peer_hub"`
		IsolatedHosts bool `json:"isolated_hosts"`
	}
	if err := json.NewDecoder(hresp.Body).Decode(&hubPayload); err != nil {
		t.Fatal(err)
	}
	if !hubPayload.AuthRequired || !hubPayload.PeerHub || hubPayload.IsolatedHosts {
		t.Fatalf("unexpected peer-hub-enabled check payload: %+v", hubPayload)
	}
}

func TestOpenRelayPerIPCapAndRateLimit(t *testing.T) {
	srv := NewServer(ServerConfig{
		OpenRelay:             true,
		WorkspaceAuth:         map[string]string{"ws-host-tok": "ws-dir-tok"},
		MaxTunnelsPerIP:       2,
		HostConnectRatePerSec: 0.01,
		HostConnectBurst:      4,
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Bare /api/host/check succeeds with open_relay=true, auth_required=false, isolated_hosts=true.
	resp, err := http.Get(ts.URL + "/api/host/check")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on open relay host check, got %d", resp.StatusCode)
	}
	var payload struct {
		AuthRequired  bool `json:"auth_required"`
		OpenRelay     bool `json:"open_relay"`
		PeerHub       bool `json:"peer_hub"`
		IsolatedHosts bool `json:"isolated_hosts"`
		Workspace     bool `json:"workspace"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload.AuthRequired || !payload.OpenRelay || payload.PeerHub || !payload.IsolatedHosts || payload.Workspace {
		t.Fatalf("unexpected open relay check payload: %+v", payload)
	}

	// 2. Wrong non-empty token is still rejected with 401; valid workspace token succeeds.
	badReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/host/check", nil)
	badReq.Header.Set("Authorization", "Bearer wrong-token")
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong token in OpenRelay+WorkspaceAuth mode, got %d", badResp.StatusCode)
	}

	// 3. Per-IP tunnel cap (2 per CF-Connecting-IP): 2 from 203.0.113.10 succeed, 3rd fails, 198.51.100.20 succeeds.
	dialAndRegister := func(cfIP string) (*websocket.Conn, HostEnvelope, int, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/host"
		hdr := http.Header{}
		hdr.Set("CF-Connecting-IP", cfIP)
		c, hresp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
		status := 0
		if hresp != nil {
			status = hresp.StatusCode
		}
		if err != nil {
			return nil, HostEnvelope{}, status, err
		}
		if err := writeWSJSON(ctx, c, HostEnvelope{Type: "register", HostName: "host-" + cfIP}); err != nil {
			c.CloseNow()
			return nil, HostEnvelope{}, status, err
		}
		_, raw, err := c.Read(ctx)
		if err != nil {
			c.CloseNow()
			return nil, HostEnvelope{}, status, err
		}
		var env HostEnvelope
		_ = json.Unmarshal(raw, &env)
		return c, env, status, nil
	}

	c1, env1, _, err := dialAndRegister("203.0.113.10")
	if err != nil || env1.Type != "registered" {
		t.Fatalf("first tunnel failed: env=%+v err=%v", env1, err)
	}
	defer c1.CloseNow()

	c2, env2, _, err := dialAndRegister("203.0.113.10")
	if err != nil || env2.Type != "registered" {
		t.Fatalf("second tunnel failed: env=%+v err=%v", env2, err)
	}
	defer c2.CloseNow()

	c3, env3, _, err := dialAndRegister("203.0.113.10")
	if c3 != nil {
		defer c3.CloseNow()
	}
	if err == nil && env3.Type == "registered" {
		t.Fatalf("expected 3rd tunnel from same IP to be rejected by per-IP cap")
	}
	if env3.Type == "error" && !strings.Contains(env3.Error, "per-IP tunnel limit") {
		t.Fatalf("unexpected error on 3rd tunnel: %+v", env3)
	}

	// Different IP succeeds cleanly.
	cOther, envOther, _, err := dialAndRegister("198.51.100.20")
	if err != nil || envOther.Type != "registered" {
		t.Fatalf("tunnel from different IP should succeed: env=%+v err=%v", envOther, err)
	}
	defer cOther.CloseNow()

	// 4. Rate limiter (burst=4 on 203.0.113.10): 3 attempts used, 4th allowed, 5th returns 429.
	_, _, _, _ = dialAndRegister("203.0.113.10") // consumes 4th burst token
	_, _, code, err := dialAndRegister("203.0.113.10")
	if err == nil || code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 Too Many Requests after exhausting burst, got code=%d err=%v", code, err)
	}
}

func TestRemoteCreateTaskPromptsAndCreatesMissingFolder(t *testing.T) {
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
	existingFile := filepath.Join(root, "not-a-dir.txt")
	if err := os.WriteFile(existingFile, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	task, err := mgr.CreateTask("base", core.HarnessClaude, root)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	agent, err := StartAgent(mgr, AgentConfig{
		ServerURL:     ts.URL,
		DefaultTaskID: task.ID,
		DefaultCwd:    root,
	})
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	defer agent.Stop()

	deadline := time.Now().Add(5 * time.Second)
	var shareURL string
	for time.Now().Before(deadline) {
		if status := agent.Status(); status.Connected && status.ShareURL != "" {
			shareURL = status.ShareURL
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if shareURL == "" {
		t.Fatalf("agent did not register")
	}
	tunnelID, secret := parseShareURL(t, shareURL)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/client?tunnel=" + tunnelID
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial client: %v", err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)

	if err := writeWSJSON(ctx, conn, ClientEnvelope{Type: "auth", Token: DeriveRelayAuthToken(secret)}); err != nil {
		t.Fatal(err)
	}
	_ = waitForClientType(t, conn, "auth_ok", nil)
	_ = waitForClientType(t, conn, "state_sync", nil)

	// 1. Missing folder without create_dir returns structured folder_not_found + resolved cwd, and does NOT create it.
	newDir := filepath.Join(root, "nested", "new-app")
	if err := writeWSJSON(ctx, conn, ClientEnvelope{
		Type:    "create_task",
		ReqID:   "c1",
		Harness: core.HarnessCodex,
		Cwd:     newDir,
		Name:    "new-app-task",
	}); err != nil {
		t.Fatal(err)
	}
	res1 := waitForClientType(t, conn, "action_result", func(e ClientEnvelope) bool { return e.ReqID == "c1" })
	if res1.OK || res1.ErrorCode != ErrCodeFolderNotFound || res1.Cwd != newDir {
		t.Fatalf("expected folder_not_found for %q, got %+v", newDir, res1)
	}
	if _, statErr := os.Stat(newDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected missing folder NOT to be created before confirmation, statErr=%v", statErr)
	}

	// 2. Confirming with create_dir=true creates the folder on disk and starts the task there.
	if err := writeWSJSON(ctx, conn, ClientEnvelope{
		Type:      "create_task",
		ReqID:     "c2",
		Harness:   core.HarnessCodex,
		Cwd:       newDir,
		Name:      "new-app-task",
		CreateDir: true,
	}); err != nil {
		t.Fatal(err)
	}
	res2 := waitForClientType(t, conn, "action_result", func(e ClientEnvelope) bool { return e.ReqID == "c2" })
	if !res2.OK || res2.TaskID == "" || !strings.Contains(res2.Message, "Created folder") {
		t.Fatalf("expected folder creation + task creation success, got %+v", res2)
	}
	info, statErr := os.Stat(newDir)
	if statErr != nil || !info.IsDir() {
		t.Fatalf("expected created directory %q on disk, err=%v", newDir, statErr)
	}
	snap, ok := mgr.Snapshot(res2.TaskID)
	if !ok || snap.Task.Cwd != newDir {
		t.Fatalf("expected task cwd=%q, got ok=%v cwd=%q", newDir, ok, snap.Task.Cwd)
	}

	// 3. Relative path resolves against DefaultCwd before prompting and creating.
	wantRel := filepath.Join(root, "rel-proj")
	if err := writeWSJSON(ctx, conn, ClientEnvelope{
		Type:    "create_task",
		ReqID:   "c3",
		Harness: core.HarnessClaude,
		Cwd:     "rel-proj",
	}); err != nil {
		t.Fatal(err)
	}
	res3 := waitForClientType(t, conn, "action_result", func(e ClientEnvelope) bool { return e.ReqID == "c3" })
	if res3.OK || res3.ErrorCode != ErrCodeFolderNotFound || res3.Cwd != wantRel {
		t.Fatalf("expected resolved relative folder_not_found %q, got %+v", wantRel, res3)
	}

	// 4. Regular file path must never trigger folder_not_found (even with create_dir=true).
	if err := writeWSJSON(ctx, conn, ClientEnvelope{
		Type:      "create_task",
		ReqID:     "c4",
		Harness:   core.HarnessClaude,
		Cwd:       existingFile,
		CreateDir: true,
	}); err != nil {
		t.Fatal(err)
	}
	res4 := waitForClientType(t, conn, "action_result", func(e ClientEnvelope) bool { return e.ReqID == "c4" })
	if res4.OK || res4.ErrorCode != "" || !strings.Contains(res4.Error, "not a folder") {
		t.Fatalf("expected non-folder error without folder_not_found, got %+v", res4)
	}

	// 5. Mobile web UI embeds the inline create-folder confirmation flow.
	rawHTML, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}
	html := string(rawHTML)
	for _, needle := range []string{"newFolderConfirm", "btnNewFolderCreate", "btnNewFolderEdit", "folder_not_found", "create_dir"} {
		if !strings.Contains(html, needle) {
			t.Fatalf("expected mobile UI index.html to contain %q", needle)
		}
	}
}

func TestHostsStatusAPIAndMobileHostUI(t *testing.T) {
	srv := NewServer(ServerConfig{DisconnectGrace: 2 * time.Minute})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Register two hosts: one stays online, one drops into disconnect grace (offline).
	onlineSecret := "online-raw-secret-123456"
	offlineSecret := "offline-raw-secret-123456"

	q1 := newBoundedQueue(16, 64<<10)
	ctx1, c1 := context.WithCancel(context.Background())
	t1, _, _, err := srv.registerHost(HostEnvelope{
		Type:            "register",
		TunnelID:        "host-online-1",
		ClientSecret:    DeriveRelayAuthToken(onlineSecret),
		ReconnectSecret: "reconn-1",
		HostName:        "dexians-Mac-Mini.local",
	}, ts.URL, "127.0.0.1", q1, ctx1, c1)
	if err != nil {
		t.Fatalf("register online host: %v", err)
	}

	q2 := newBoundedQueue(16, 64<<10)
	ctx2, c2 := context.WithCancel(context.Background())
	t2, _, _, err := srv.registerHost(HostEnvelope{
		Type:            "register",
		TunnelID:        "host-offline-2",
		ClientSecret:    DeriveRelayAuthToken(offlineSecret),
		ReconnectSecret: "reconn-2",
		HostName:        "macbook-pro.local",
	}, ts.URL, "127.0.0.1", q2, ctx2, c2)
	if err != nil {
		t.Fatalf("register offline host: %v", err)
	}
	srv.markHostOffline(t2.id, q2)

	body := map[string]any{
		"hosts": []map[string]string{
			{"tunnel_id": t1.id, "token": DeriveRelayAuthToken(onlineSecret)},
			{"tunnel_id": t2.id, "token": DeriveRelayAuthToken(offlineSecret)},
			{"tunnel_id": t1.id, "token": "wrong-token"},
			{"tunnel_id": "unknown-tunnel-99", "token": "any-token"},
			{"tunnel_id": "bad id!", "token": "any-token"},
		},
	}
	rawReq, _ := json.Marshal(body)
	resp, err := http.Post(ts.URL+"/api/hosts/status", "application/json", strings.NewReader(string(rawReq)))
	if err != nil {
		t.Fatalf("POST /api/hosts/status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d, want 200", resp.StatusCode)
	}
	var out struct {
		Results []HostStatusView `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(out.Results) != 5 {
		t.Fatalf("got %d results, want 5: %+v", len(out.Results), out.Results)
	}
	if out.Results[0].Status != "online" || !out.Results[0].Online || out.Results[0].HostName != "dexians-Mac-Mini.local" {
		t.Fatalf("result[0] = %+v, want online with host_name", out.Results[0])
	}
	if out.Results[1].Status != "offline" || out.Results[1].Online || out.Results[1].HostName != "macbook-pro.local" {
		t.Fatalf("result[1] = %+v, want offline with host_name", out.Results[1])
	}
	// Wrong token returns metadata-free "offline" (matching unknown tunnel, no existence oracle).
	if out.Results[2].Status != "offline" || out.Results[2].Online || out.Results[2].HostName != "" {
		t.Fatalf("result[2] = %+v, want offline without leaking host_name", out.Results[2])
	}
	if out.Results[3].Status != "offline" || out.Results[3].Online {
		t.Fatalf("result[3] = %+v, want offline for unknown tunnel", out.Results[3])
	}
	if out.Results[4].Status != "invalid" || out.Results[4].Online {
		t.Fatalf("result[4] = %+v, want invalid for malformed tunnel id", out.Results[4])
	}

	// Bad JSON body returns 400.
	badResp, err := http.Post(ts.URL+"/api/hosts/status", "application/json", strings.NewReader("{bad"))
	if err != nil {
		t.Fatalf("POST bad json: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad json status=%d, want 400", badResp.StatusCode)
	}

	// Mobile PWA shell includes prominent host bar, drawer host card, status probing, and flight-mode reconnect guards.
	rawHTML, err := webFS.ReadFile("web/index.html")
	if err != nil {
		t.Fatalf("read embedded index.html: %v", err)
	}
	html := string(rawHTML)
	for _, needle := range []string{
		`id="hostBar"`,
		`id="drawerHostCard"`,
		`id="btnCheckHosts"`,
		`/api/hosts/status`,
		`forceDropSocket`,
		`forceReconnectNow`,
		`relayConnectTimer`,
		`window.addEventListener('offline'`,
		`content-visibility: auto`,
		`contain: layout style paint`,
		`computeTimelineSig`,
		`id="btnLoadEarlier"`,
		`requestAnimationFrame`,
		`id="pwaVersionMain"`,
		`id="pwaVersionDrawer"`,
		`id="pwaVersionMenu"`,
		`id="quickSwitchDialog"`,
		`filterQuickSwitchSessions`,
		`PWA_VERSION`,
		`acquireVoiceWakeLock`,
		`navigator.wakeLock`,
	} {
		if !strings.Contains(html, needle) {
			t.Fatalf("expected mobile UI index.html to contain %q", needle)
		}
	}
	rawSW, err := webFS.ReadFile("web/sw.js")
	if err != nil {
		t.Fatalf("read embedded sw.js: %v", err)
	}
	swVer := regexp.MustCompile(`dxh-pwa-(v\d+)`).FindStringSubmatch(string(rawSW))
	htmlVer := regexp.MustCompile(`const PWA_VERSION = '(v\d+)'`).FindStringSubmatch(html)
	if len(swVer) < 2 || len(htmlVer) < 2 || swVer[1] != htmlVer[1] {
		t.Fatalf("PWA version mismatch between sw.js (%v) and index.html (%v)", swVer, htmlVer)
	}
}
