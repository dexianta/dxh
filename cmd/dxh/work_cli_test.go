package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/gateway"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/work"
)

func TestWorkCLIInitAndCheck(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "work.json")

	var out bytes.Buffer
	if err := runWorkCLI([]string{"init", "--out", cfgPath}, &out); err != nil {
		t.Fatalf("work init failed: %v", err)
	}
	if !strings.Contains(out.String(), cfgPath) {
		t.Fatalf("expected output path in init output, got %q", out.String())
	}
	if _, err := os.Stat(cfgPath); err != nil {
		t.Fatalf("config file not created: %v", err)
	}

	// Second init without --force must fail cleanly.
	out.Reset()
	if err := runWorkCLI([]string{"init", "--out", cfgPath}, &out); err == nil {
		t.Fatal("expected error when overwriting existing config without --force")
	}

	// Validate generated config via `work check`.
	out.Reset()
	if err := runWorkCLI([]string{"check", "--config", cfgPath, "--data-dir", filepath.Join(dir, "data")}, &out); err != nil {
		t.Fatalf("work check failed: %v", err)
	}
	got := out.String()
	for _, want := range []string{"DXH Work", "configuration OK", "deepseek-chat", "Markfile"} {
		if !strings.Contains(got, want) {
			t.Errorf("work check output missing %q:\n%s", want, got)
		}
	}

	if err := runWorkCLI([]string{"check", "--config", cfgPath, "--harness", "vsh"}, &out); err == nil {
		t.Fatal("obsolete mode accepted")
	}
	t.Setenv("DXH_WORK_HARNESS", "vsh")
	if err := runWorkCLI([]string{"check", "--config", cfgPath}, &out); err == nil || !strings.Contains(err.Error(), "DXH_WORK_HARNESS") {
		t.Fatalf("obsolete environment setting: %v", err)
	}
	t.Setenv("DXH_WORK_HARNESS", "")
	if err := os.WriteFile(cfgPath, []byte(`{"harness":"vsh"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := work.LoadConfigFile(cfgPath); err == nil || !strings.Contains(err.Error(), "harness") {
		t.Fatalf("obsolete JSON setting: %v", err)
	}

}

func TestWorkRuntimeBootsAndServesProjects(t *testing.T) {
	dir := t.TempDir()
	cfg := work.Config{
		Title:           "Acme Work",
		Listen:          "127.0.0.1:0",
		DataDir:         filepath.Join(dir, "data"),
		DefaultProjects: []string{"General", "Q2 Ops"},
		LLM: work.LLMConfig{
			BaseURL: "http://127.0.0.1:18080/v1",
			Model:   "company-llm",
		},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	rt, err := startWorkRuntime(cfg, nil, false)
	if err != nil {
		t.Fatalf("startWorkRuntime: %v", err)
	}
	defer rt.Close()

	projects := cfg.ListProjects()
	if len(projects) != 2 {
		t.Fatalf("expected 2 default projects, got %v", projects)
	}
	st := rt.agent.Status()
	if !st.Active || !st.LocalMode || st.ServerURL == "" {
		t.Fatalf("unexpected agent status: %+v", st)
	}
}

type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func waitForOTP(t *testing.T, logBuf *syncBuf, email string) string {
	t.Helper()
	re := regexp.MustCompile(`(?s)` + regexp.QuoteMeta(email) + `\s*\n[^\n]*\b(\d{6})\b`)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if m := re.FindStringSubmatch(logBuf.String()); len(m) == 2 {
			return m[1]
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for OTP for %s in logs:\n%s", email, logBuf.String())
	return ""
}

func readWSFrame(t *testing.T, ctx context.Context, conn *websocket.Conn) remote.ClientEnvelope {
	t.Helper()
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, raw, err := conn.Read(rctx)
	if err != nil {
		t.Fatalf("ws read: %v", err)
	}
	var env remote.ClientEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal ws frame: %v (%s)", err, string(raw))
	}
	return env
}

func TestWorkMultiUserAuthIsolation(t *testing.T) {
	dir := t.TempDir()
	logBuf := &syncBuf{}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srvURL := "http://" + ln.Addr().String()

	cfg := work.Config{
		Title:           "CF Work",
		Listen:          "127.0.0.1:0",
		DataDir:         filepath.Join(dir, "cf-work"),
		DefaultProjects: []string{"General"},
		Auth: &work.AuthConfig{
			PublicURL:        srvURL,
			RegistrationMode: "domain",
			AllowedDomains:   []string{"causalfoundry.ai"},
			AllowedOrigins:   []string{"https://dexianta.github.io"},
			DevMailLog:       true,
		},
		LLM: work.LLMConfig{
			BaseURL: "http://127.0.0.1:18080/v1",
			Model:   "company-llm",
		},
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	reg := work.NewRegistry(cfg)
	pool := newWorkUserPool(cfg, reg, logBuf)
	defer pool.Close()

	gwCfg, err := buildWorkGatewayConfig(cfg, pool.HandleClient, logBuf)
	if err != nil {
		t.Fatalf("buildWorkGatewayConfig: %v", err)
	}
	gw, err := gateway.NewServer(gwCfg)
	if err != nil {
		t.Fatalf("gateway.NewServer: %v", err)
	}
	defer gw.Close()
	ts := httptest.NewUnstartedServer(gw.Handler())
	ts.Listener = ln
	ts.Start()
	defer ts.Close()

	// External host endpoints must be disabled (404) in single-process DirectHost mode.
	for _, ep := range []struct{ method, path string }{
		{"POST", "/api/gateway/hosts/join"},
		{"GET", "/api/host/check"},
		{"GET", "/ws/host"},
	} {
		req, _ := http.NewRequest(ep.method, srvURL+ep.path, strings.NewReader(`{}`))
		if ep.method == "POST" {
			req.Header.Set("Origin", srvURL)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", ep.method, ep.path, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Fatalf("%s %s: status=%d, want 404", ep.method, ep.path, res.StatusCode)
		}
	}

	// 1. Unauthorized domain must not receive an OTP code.
	{
		req, _ := http.NewRequest("POST", srvURL+"/api/gateway/auth/email/start", strings.NewReader(`{"email":"outsider@gmail.com"}`))
		req.Header.Set("Origin", srvURL)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		time.Sleep(100 * time.Millisecond)
		if strings.Contains(logBuf.String(), "outsider@gmail.com") {
			t.Fatalf("unexpected OTP sent to unauthorized domain:\n%s", logBuf.String())
		}
	}

	// 2. Sign in Alice (same-origin cookie).
	aliceJar, _ := cookiejar.New(nil)
	aliceClient := &http.Client{Jar: aliceJar}
	postJSON := func(cli *http.Client, origin, token, path, body string) (*http.Response, []byte) {
		req, _ := http.NewRequest("POST", srvURL+path, strings.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := cli.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		return res, b
	}
	res, _ := postJSON(aliceClient, srvURL, "", "/api/gateway/auth/email/start", `{"email":"alice@causalfoundry.ai"}`)
	if res.StatusCode != 200 {
		t.Fatalf("alice email start status=%d", res.StatusCode)
	}
	aliceOTP := waitForOTP(t, logBuf, "alice@causalfoundry.ai")
	res, _ = postJSON(aliceClient, srvURL, "", "/api/gateway/auth/email/verify", `{"email":"alice@causalfoundry.ai","code":"`+aliceOTP+`"}`)
	if res.StatusCode != 200 {
		t.Fatalf("alice email verify status=%d", res.StatusCode)
	}

	// Fetch hosts for Alice: must return single virtual online "CF Work" host.
	reqHosts, _ := http.NewRequest("GET", srvURL+"/api/gateway/hosts", nil)
	reqHosts.Header.Set("Origin", srvURL)
	resHosts, err := aliceClient.Do(reqHosts)
	if err != nil {
		t.Fatal(err)
	}
	var hosts []gateway.Host
	if err := json.NewDecoder(resHosts.Body).Decode(&hosts); err != nil {
		t.Fatal(err)
	}
	resHosts.Body.Close()
	if len(hosts) != 1 || hosts[0].ID != "cf-work" || hosts[0].Name != "CF Work" || !hosts[0].Online {
		t.Fatalf("unexpected virtual hosts for Alice: %+v", hosts)
	}

	// Open Alice's WebSocket (same-origin cookie).
	wsURL := "ws" + strings.TrimPrefix(srvURL, "http") + "/ws/gateway/client?host=cf-work"
	cookieHdr := http.Header{"Origin": {srvURL}}
	for _, c := range aliceJar.Cookies(reqHosts.URL) {
		cookieHdr.Add("Cookie", c.Name+"="+c.Value)
	}
	aliceWS, _, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: cookieHdr})
	if err != nil {
		t.Fatalf("dial alice WS: %v", err)
	}
	defer aliceWS.CloseNow()

	authFrame := readWSFrame(t, t.Context(), aliceWS)
	if authFrame.Type != "authed" || authFrame.TunnelID != "cf-work" || !authFrame.HostOnline {
		t.Fatalf("unexpected alice authed frame: %+v", authFrame)
	}
	syncFrame := readStateSync(t, t.Context(), aliceWS)
	if syncFrame.Type != "state_sync" || syncFrame.WorkMode == nil || !syncFrame.WorkMode.Enabled || syncFrame.WorkMode.Title != "CF Work" {
		t.Fatalf("unexpected alice state_sync: type=%s work=%+v", syncFrame.Type, syncFrame.WorkMode)
	}
	aliceRoot := syncFrame.WorkMode.ProjectsRoot

	// Alice creates a private project and writes a secret file inside it.
	createReq, _ := json.Marshal(map[string]any{"type": "create_project", "req_id": "req-p1", "name": "Alice Secret"})
	if err := aliceWS.Write(t.Context(), websocket.MessageText, createReq); err != nil {
		t.Fatal(err)
	}
	var createdOK bool
	for i := 0; i < 6 && !createdOK; i++ {
		f := readWSFrame(t, t.Context(), aliceWS)
		if f.Type == "action_result" && f.ReqID == "req-p1" {
			if !f.OK {
				t.Fatalf("alice create_project failed: %s", f.Error)
			}
			createdOK = true
		}
	}
	if !createdOK {
		t.Fatal("did not receive create_project action_result for Alice")
	}
	aliceSecretFile := filepath.Join(aliceRoot, "Alice-Secret", "payroll.txt")
	if err := os.WriteFile(aliceSecretFile, []byte("TOP_SECRET_ALICE_DATA"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Sign in Bob via cross-origin distributed PWA (Bearer token).
	pwaOrigin := "https://dexianta.github.io"
	res, _ = postJSON(http.DefaultClient, pwaOrigin, "", "/api/gateway/auth/email/start", `{"email":"bob@causalfoundry.ai"}`)
	if res.StatusCode != 200 {
		t.Fatalf("bob email start status=%d", res.StatusCode)
	}
	bobOTP := waitForOTP(t, logBuf, "bob@causalfoundry.ai")
	res, body := postJSON(http.DefaultClient, pwaOrigin, "", "/api/gateway/auth/email/verify", `{"email":"bob@causalfoundry.ai","code":"`+bobOTP+`"}`)
	if res.StatusCode != 200 {
		t.Fatalf("bob email verify status=%d body=%s", res.StatusCode, string(body))
	}
	var bobAuth struct {
		OK    bool   `json:"ok"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &bobAuth); err != nil || !bobAuth.OK || bobAuth.Token == "" {
		t.Fatalf("unexpected bob verify body: %s", string(body))
	}

	bobWS, _, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {pwaOrigin}},
	})
	if err != nil {
		t.Fatalf("dial bob cross-origin WS: %v", err)
	}
	defer bobWS.CloseNow()
	authSend, _ := json.Marshal(map[string]string{"type": "auth", "token": bobAuth.Token})
	if err := bobWS.Write(t.Context(), websocket.MessageText, authSend); err != nil {
		t.Fatal(err)
	}

	bobAuthed := readWSFrame(t, t.Context(), bobWS)
	if bobAuthed.Type != "authed" {
		t.Fatalf("unexpected bob authed frame: %+v", bobAuthed)
	}
	bobSync := readStateSync(t, t.Context(), bobWS)
	if bobSync.Type != "state_sync" || bobSync.WorkMode == nil {
		t.Fatalf("unexpected bob state_sync: %+v", bobSync)
	}
	if bobSync.WorkMode.ProjectsRoot == aliceRoot {
		t.Fatalf("ISOLATION FAILURE: Bob shares ProjectsRoot with Alice (%s)", aliceRoot)
	}
	for _, f := range bobSync.Folders {
		if strings.Contains(f, "Alice-Secret") {
			t.Fatalf("ISOLATION FAILURE: Bob can see Alice's project in folders: %v", bobSync.Folders)
		}
	}

	// Bob tries to read Alice's secret file directly over WS -> MUST be denied!
	stealReq, _ := json.Marshal(map[string]any{"type": "read_file", "req_id": "req-steal", "path": aliceSecretFile})
	if err := bobWS.Write(t.Context(), websocket.MessageText, stealReq); err != nil {
		t.Fatal(err)
	}
	var gotDenied bool
	for i := 0; i < 6 && !gotDenied; i++ {
		f := readWSFrame(t, t.Context(), bobWS)
		if f.Type == "file_content" && f.ReqID == "req-steal" {
			if f.OK || f.Error == "" || (f.File != nil && strings.Contains(f.File.Content, "TOP_SECRET_ALICE_DATA")) {
				t.Fatalf("ISOLATION FAILURE: Bob read Alice's file! frame=%+v", f)
			}
			gotDenied = true
		}
	}
	if !gotDenied {
		t.Fatal("expected file_content denial for Bob's cross-user read attempt")
	}

	// 4. Revoke Alice -> her active direct WS must receive a `revoked` frame promptly!
	authStore, err := gateway.OpenStore(cfg.AuthDBPath())
	if err != nil {
		t.Fatal(err)
	}
	users, err := authStore.Users()
	authStore.Close()
	if err != nil {
		t.Fatal(err)
	}
	var aliceUID string
	for _, u := range users {
		if u.Email == "alice@causalfoundry.ai" {
			aliceUID = u.ID
		}
	}
	if aliceUID == "" {
		t.Fatal("alice user not found in auth.db")
	}
	if err := gw.RevokeUser(aliceUID); err != nil {
		t.Fatalf("RevokeUser: %v", err)
	}
	var gotRevoked bool
	for i := 0; i < 6 && !gotRevoked; i++ {
		f := readWSFrame(t, t.Context(), aliceWS)
		if f.Type == "revoked" {
			gotRevoked = true
		}
	}
	if !gotRevoked {
		t.Fatal("expected Alice's live WS to receive a revoked frame upon RevokeUser")
	}

	// 5. Verify WarmCronUsers wakes only users with enabled scheduled jobs.
	aliceRT, err := pool.GetOrStart(aliceUID)
	if err != nil {
		t.Fatal(err)
	}
	if err := aliceRT.store.CreateCronJob(core.CronJob{
		ID:          "cj-alice-1",
		Name:        "Daily brief",
		ProjectRoot: filepath.Join(aliceRoot, "General"),
		Harness:       core.HarnessWork,
		SessionMode:   core.CronSessionReuse,
		OverlapPolicy: core.CronOverlapSkip,
		Prompt:        "Summarize today",
		Schedule:    "0 9 * * *",
		Enabled:     true,
		NextRunAt:   time.Now().Add(time.Hour),
		CreatedAt:   time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	pool2 := newWorkUserPool(cfg, reg, logBuf)
	defer pool2.Close()
	warmed := pool2.WarmCronUsers(cfg.AuthDBPath())
	if warmed != 1 {
		t.Fatalf("WarmCronUsers = %d, want 1 (only Alice has an enabled cron job)", warmed)
	}
}

// DXH_DEVICE_BROWSER=1 go test -v -run TestWorkMultiUserAuthBrowser ./cmd/dxh
func TestWorkMultiUserAuthBrowser(t *testing.T) {
	if os.Getenv("DXH_DEVICE_BROWSER") != "1" {
		t.Skip("requires Playwright Chromium")
	}
	if runtime.GOOS == "windows" {
		t.Skip("shell stub requires POSIX /bin/sh")
	}
	dir := t.TempDir()
	logBuf := &syncBuf{}

	// Stub Markfile CLI + mock device-code auth server to verify per-user Connect/Disconnect in Chromium!
	stubCLI := filepath.Join(dir, "fake-markfile")
	if err := os.WriteFile(stubCLI, []byte("#!/bin/sh\n[ \"${1:-}\" = \"logout\" ] && rm -f \"$XDG_CONFIG_HOME/markfile/config.json\"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var mfApproved atomic.Bool
	mfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/cli/start":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"device_code":"dev_browser_1","user_code":"BR-4242","expires_in":120,"interval":1}`))
		case "/api/v1/auth/cli/token":
			if !mfApproved.Load() {
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"status":"pending"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"token":"mf_browser_secret_token","user":{"email":"alice@causalfoundry.ai"}}`))
		case "/approve":
			mfApproved.Store(true)
			_, _ = w.Write([]byte("ok"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mfSrv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srvURL := "http://" + ln.Addr().String()

	cfg := work.Config{
		Title:           "CF Work",
		Listen:          "127.0.0.1:0",
		DataDir:         filepath.Join(dir, "cf-work"),
		DefaultProjects: []string{"General"},
		Auth: &work.AuthConfig{
			PublicURL:        srvURL,
			RegistrationMode: "domain",
			AllowedDomains:   []string{"causalfoundry.ai"},
			DevMailLog:       true,
		},
		LLM: work.LLMConfig{
			BaseURL: "http://127.0.0.1:18080/v1",
			Model:   "company-llm",
		},
		Integrations: []work.IntegrationConfig{{
			Name:             "markfile",
			Label:            "Markfile",
			Description:      "Per-user company knowledge",
			Type:             "cli",
			Command:          stubCLI,
			AllowSubcommands: []string{"list", "read"},
			PerUserConfig:    true,
			DeviceAuth: &work.DeviceAuthConfig{
				ServerURL:     mfSrv.URL,
				ConfigRelPath: "markfile/config.json",
				LogoutCommand: "logout",
			},
		}},
	}
	cfg.ApplyDefaults()
	reg := work.NewRegistry(cfg)
	pool := newWorkUserPool(cfg, reg, logBuf)
	defer pool.Close()
	gwCfg, err := buildWorkGatewayConfig(cfg, pool.HandleClient, logBuf)
	if err != nil {
		t.Fatal(err)
	}
	gw, err := gateway.NewServer(gwCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	ts := httptest.NewUnstartedServer(gw.Handler())
	ts.Listener = ln
	ts.Start()
	defer ts.Close()

	// Small helper endpoint on a side server so Playwright can fetch the dev OTP from logBuf.
	otpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		email := r.URL.Query().Get("email")
		re := regexp.MustCompile(`(?s)` + regexp.QuoteMeta(email) + `\s*\n[^\n]*\b(\d{6})\b`)
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			if m := re.FindStringSubmatch(logBuf.String()); len(m) == 2 {
				_, _ = w.Write([]byte(m[1]))
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		http.Error(w, "otp timeout", http.StatusGatewayTimeout)
	}))
	defer otpSrv.Close()

	script := `
const assert = require('assert');
const { chromium } = require('playwright');
const baseURL = process.env.WORK_URL;
const otpURL = process.env.OTP_URL;

async function signIn(browser, email) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 800 }, serviceWorkers: 'block' });
  const page = await ctx.newPage();
  const errs = [];
  page.on('pageerror', e => errs.push(e.message));
  await page.goto(baseURL);
  await page.waitForSelector('#gwEmail', { state: 'visible', timeout: 10000 });
  await page.fill('#gwEmail', email);
  await page.click('#gwEmailForm button[type="submit"]');
  await page.waitForSelector('#gwCode', { state: 'visible', timeout: 10000 });
  const res = await fetch(otpURL + '?email=' + encodeURIComponent(email));
  assert.strictEqual(res.status, 200);
  const code = (await res.text()).trim();
  await page.fill('#gwCode', code);
  await page.click('#gwCodeForm button[type="submit"]');
  // Must auto-connect straight into CF Work with zero extra host clicks!
  await page.waitForFunction(() =>
    document.documentElement.dataset.gateway === 'workspace' &&
    document.documentElement.dataset.workMode === '1',
    null,
    { timeout: 15000 }
  );
  assert.strictEqual(await page.locator('#hqTab').textContent(), 'Topics');
  return { ctx, page, errs };
}

(async () => {
  const browser = await chromium.launch();
  try {
    const alice = await signIn(browser, 'alice@causalfoundry.ai');
    await alice.page.waitForSelector('#drawer.open');
    await alice.page.click('#btnWorkNewProj');
    await alice.page.fill('#workNewProjInput', 'Alice Board');
    await alice.page.click('#btnWorkNewProjSave');
    await alice.page.locator('.folder-row-name', { hasText: 'Alice-Board' }).waitFor({ timeout: 10000 });

    // Alice opens Tools dialog and connects her own Markfile account via device-code flow!
    await alice.page.click('#btnDrawerTools');
    await alice.page.waitForSelector('#workToolsDialog');
    await alice.page.locator('#workToolsBody button[data-tool-connect="markfile"]').click();
    await alice.page.locator('#workToolsBody a.work-auth-link[href*="BR-4242"]').waitFor({ timeout: 10000 });
    assert.ok(!(await alice.page.locator('#workToolsBody').innerText()).includes('BR-4242'), 'Approval code travels in the link, not on screen');
    // Simulate Alice approving in her browser tab -> open dialog auto-flips to Connected!
    await fetch(process.env.MF_APPROVE_URL);
    await alice.page.locator('#workToolsBody .work-status-pill', { hasText: 'Connected' }).waitFor({ timeout: 10000 });
    await alice.page.locator('#workToolsBody .work-tool-acct', { hasText: 'alice@causalfoundry.ai' }).waitFor({ timeout: 10000 });

    const bob = await signIn(browser, 'bob@causalfoundry.ai');
    await bob.page.waitForSelector('#drawer.open');
    await bob.page.waitForTimeout(300);
    assert.strictEqual(await bob.page.locator('.folder-row-name', { hasText: 'Alice-Board' }).count(), 0, 'Bob must not see Alice project');
    // Bob opens Tools -> must still see Markfile NOT connected (zero credential bleed)!
    await bob.page.click('#btnDrawerTools');
    await bob.page.waitForSelector('#workToolsDialog');
    await bob.page.locator('#workToolsBody button[data-tool-connect="markfile"]').waitFor({ timeout: 10000 });
    assert.strictEqual(await bob.page.locator('#workToolsBody', { hasText: 'alice@causalfoundry.ai' }).count(), 0, 'Bob must never see Alice Markfile account');

    // Alice disconnects (two-tap confirmation) -> flips back to Connect Markfile cleanly!
    const discBtn = alice.page.locator('#workToolsBody button[data-tool-disconnect="markfile"]');
    await discBtn.click();
    await alice.page.locator('#workToolsBody button[data-tool-disconnect="markfile"]', { hasText: 'Confirm disconnect' }).click();
    await alice.page.locator('#workToolsBody button[data-tool-connect="markfile"]').waitFor({ timeout: 10000 });

    assert.strictEqual(alice.errs.length, 0, 'Alice page errors: ' + alice.errs.join('; '));
    assert.strictEqual(bob.errs.length, 0, 'Bob page errors: ' + bob.errs.join('; '));
    console.log('Multi-user Auth + Per-user Markfile Connect Chromium E2E passed!');
  } finally {
    await browser.close();
  }
})().catch(e => { console.error(e); process.exit(1); });
`
	cmd := exec.Command("node", "-e", script)
	cmd.Env = append(os.Environ(), "WORK_URL="+ts.URL, "OTP_URL="+otpSrv.URL, "MF_APPROVE_URL="+mfSrv.URL+"/approve")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("multi-user auth browser test failed: %v\n%s", err, string(out))
	}
	t.Log(string(out))
}

func TestWorkOverDXHServerIsolation(t *testing.T) {
	dir := t.TempDir()
	logBuf := &syncBuf{}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srvURL := "http://" + ln.Addr().String()
	authDB := filepath.Join(dir, "server.db")

	// 1. Start central `dxh server` (with optional legacy workspace coexistence!).
	wsKey, wsLine, err := remote.NewWorkspaceKey()
	if err != nil {
		t.Fatal(err)
	}
	wsFile := filepath.Join(dir, "workspaces")
	if err := os.WriteFile(wsFile, []byte(wsLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyAuth, err := loadWorkspaceAuth(wsFile)
	if err != nil {
		t.Fatal(err)
	}

	gw, err := gateway.NewServer(gateway.Config{
		Listen:           "127.0.0.1:0",
		PublicURL:        srvURL,
		DBPath:           authDB,
		RegistrationMode: "domain",
		AllowedDomains:   []string{"causalfoundry.ai"},
		DevMailLog:       true,
		LogWriter:        logBuf,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	legacy := remote.NewServer(remote.ServerConfig{
		PublicURL:     srvURL,
		WorkspaceAuth: legacyAuth,
	})
	defer legacy.Close()

	ts := httptest.NewUnstartedServer(unifiedServerHandler(gw, legacy))
	ts.Listener = ln
	ts.Start()
	defer ts.Close()

	// Verify legacy workspace host-check coexists cleanly on the exact same server!
	{
		_ = wsKey
		hostTok := strings.Fields(wsLine)[0]
		req, _ := http.NewRequest("GET", srvURL+"/api/host/check", nil)
		req.Header.Set("Authorization", "Bearer "+hostTok)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("legacy workspace /api/host/check status=%d, want 200", res.StatusCode)
		}
	}

	// 2. Mint a shared multi-user enrollment token via `dxh server host token --shared`.
	var tokOut bytes.Buffer
	if err := runGateway([]string{"host", "token", "--shared", "--name", "CF Work", "--db", authDB, "--public-url", srvURL}, &tokOut); err != nil {
		t.Fatalf("host token --shared: %v", err)
	}
	joinToken := regexp.MustCompile(`dxgw_[A-Za-z0-9_-]+`).FindString(tokOut.String())
	if joinToken == "" {
		t.Fatalf("expected dxgw_ token in output:\n%s", tokOut.String())
	}

	// 3. Enroll `dxh work` via `dxh work join` -> saves dxgs_ credential.
	workDir := filepath.Join(dir, "work-data")
	var joinOut bytes.Buffer
	if err := runWorkCLI([]string{"join", srvURL, "--token", joinToken, "--name", "CF Work", "--data-dir", workDir}, &joinOut); err != nil {
		t.Fatalf("work join: %v", err)
	}

	// 4. Boot `dxh work` connected outbound to `dxh server` via StartWorkRelay.
	var llmHits atomic.Int32
	fakeLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer fakeLLM.Close()

	wCfg := work.Config{
		Title:           "CF Work",
		DataDir:         workDir,
		ServerURL:       srvURL,
		DefaultProjects: []string{"General"},
		LLM:             work.LLMConfig{BaseURL: fakeLLM.URL + "/v1", Model: "company-llm"},
	}
	wCfg.ApplyDefaults()
	if err := wCfg.ResolveServerToken(); err != nil {
		t.Fatalf("ResolveServerToken: %v", err)
	}
	if err := wCfg.Validate(); err != nil {
		t.Fatalf("work Validate: %v", err)
	}
	if !strings.HasPrefix(wCfg.ServerToken, "dxgs_") {
		t.Fatalf("expected dxgs_ ServerToken loaded from disk, got %q", wCfg.ServerToken)
	}
	// Origin-bound credential must fail closed if server_url changes!
	mismatchCfg := wCfg
	mismatchCfg.ServerURL = "https://other.example.com"
	mismatchCfg.ServerToken = ""
	if err := mismatchCfg.ResolveServerToken(); err == nil {
		t.Fatal("expected ResolveServerToken to reject origin-mismatched server_token")
	}

	// Incompatible host registration: an ordinary agent (MultiUserWork=false) using dxgs_ MUST be rejected!
	{
		wsURL := "ws" + strings.TrimPrefix(srvURL, "http") + "/ws/host"
		badConn, _, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": {"Bearer " + wCfg.ServerToken}},
		})
		if err != nil {
			t.Fatalf("dial incompatible host test: %v", err)
		}
		badReg, _ := json.Marshal(remote.HostEnvelope{
			Type: "register", Protocol: remote.ProtocolVersion, HostName: "Ordinary Laptop",
			Harnesses: []core.Harness{core.HarnessClaude}, MultiUserWork: false,
		})
		_ = badConn.Write(t.Context(), websocket.MessageText, badReg)
		rctx, rcancel := context.WithTimeout(t.Context(), 2*time.Second)
		_, _, readErr := badConn.Read(rctx)
		rcancel()
		badConn.CloseNow()
		if readErr == nil {
			t.Fatal("SECURITY FAILURE: server accepted ordinary host registration with shared dxgs_ credential")
		}
	}

	pool := newWorkUserPoolWithAuth(wCfg, work.NewRegistry(wCfg), logBuf, true)
	defer pool.Close()

	// Use a long AuthLeaseGrace (10s) and short ReconnectBase (50ms) so host revocation below
	// proves immediate HTTP 401 suspension rather than grace-period expiration, and wire the
	// exact production SubmitActiveUsers path.
	relayCli, err := remote.StartWorkRelay(remote.WorkRelayConfig{
		ServerURL:      srvURL,
		HostToken:      wCfg.ServerToken,
		HostName:       wCfg.Title,
		AuthLeaseGrace: 10 * time.Second,
		ReconnectBase:  50 * time.Millisecond,
		AgentForUser: func(userID, userEmail string) (*remote.Agent, error) {
			rt, err := pool.GetOrStartWithEmail(userID, userEmail)
			if err != nil {
				return nil, err
			}
			return rt.agent, nil
		},
		OnActiveUsers: func(activeUIDs []string) {
			pool.SubmitActiveUsers(activeUIDs)
		},
		LogWriter: logBuf,
	})
	if err != nil {
		t.Fatalf("StartWorkRelay: %v", err)
	}
	defer relayCli.Close()

	deadline := time.Now().Add(5 * time.Second)
	for !relayCli.Status().Connected && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if !relayCli.Status().Connected {
		t.Fatalf("work relay failed to connect: %+v", relayCli.Status())
	}
	hostID := relayCli.Status().TunnelID

	// Helper to sign in a user via OTP cookie and open WS to CF Work on `dxh server`.
	signInAndDial := func(email string) (*websocket.Conn, string) {
		jar, _ := cookiejar.New(nil)
		cli := &http.Client{Jar: jar}
		post := func(path, body string) {
			req, _ := http.NewRequest("POST", srvURL+path, strings.NewReader(body))
			req.Header.Set("Origin", srvURL)
			req.Header.Set("Content-Type", "application/json")
			res, err := cli.Do(req)
			if err != nil || res.StatusCode != 200 {
				t.Fatalf("POST %s (%s): err=%v res=%v", path, email, err, res)
			}
			res.Body.Close()
		}
		post("/api/gateway/auth/email/start", `{"email":"`+email+`"}`)
		otp := waitForOTP(t, logBuf, email)
		post("/api/gateway/auth/email/verify", `{"email":"`+email+`","code":"`+otp+`"}`)

		reqH, _ := http.NewRequest("GET", srvURL+"/api/gateway/hosts", nil)
		reqH.Header.Set("Origin", srvURL)
		resH, err := cli.Do(reqH)
		if err != nil {
			t.Fatal(err)
		}
		var hosts []gateway.Host
		if err := json.NewDecoder(resH.Body).Decode(&hosts); err != nil {
			t.Fatal(err)
		}
		resH.Body.Close()
		if len(hosts) != 1 || hosts[0].ID != hostID || !hosts[0].Online || !hosts[0].Shared {
			t.Fatalf("unexpected hosts for %s: %+v", email, hosts)
		}

		wsURL := "ws" + strings.TrimPrefix(srvURL, "http") + "/ws/gateway/client?host=" + hostID
		hdr := http.Header{"Origin": {srvURL}}
		for _, c := range jar.Cookies(reqH.URL) {
			hdr.Add("Cookie", c.Name+"="+c.Value)
		}
		ws, _, err := websocket.Dial(t.Context(), wsURL, &websocket.DialOptions{HTTPHeader: hdr})
		if err != nil {
			t.Fatalf("dial ws (%s): %v", email, err)
		}
		authed := readWSFrame(t, t.Context(), ws)
		if authed.Type != "authed" || !authed.HostOnline {
			t.Fatalf("unexpected authed (%s): %+v", email, authed)
		}
		syncF := readStateSync(t, t.Context(), ws)
		if syncF.Type != "state_sync" || syncF.WorkMode == nil || !syncF.WorkMode.Enabled {
			t.Fatalf("unexpected state_sync (%s): %+v", email, syncF)
		}
		return ws, syncF.WorkMode.ProjectsRoot
	}

	aliceWS, aliceRoot := signInAndDial("alice@causalfoundry.ai")
	defer aliceWS.CloseNow()
	bobWS, bobRoot := signInAndDial("bob@causalfoundry.ai")
	defer bobWS.CloseNow()

	if aliceRoot == bobRoot {
		t.Fatalf("ISOLATION FAILURE: Alice and Bob share ProjectsRoot (%s)", aliceRoot)
	}

	// Alice creates a private project and secret file.
	mkAlice, _ := json.Marshal(map[string]any{"type": "create_project", "req_id": "req-a1", "name": "Alice Board"})
	if err := aliceWS.Write(t.Context(), websocket.MessageText, mkAlice); err != nil {
		t.Fatal(err)
	}
	var aliceCreated bool
	for i := 0; i < 6 && !aliceCreated; i++ {
		f := readWSFrame(t, t.Context(), aliceWS)
		if f.Type == "action_result" && f.ReqID == "req-a1" && f.OK {
			aliceCreated = true
		}
	}
	if !aliceCreated {
		t.Fatal("Alice create_project did not succeed over shared work relay")
	}
	aliceSecret := filepath.Join(aliceRoot, "Alice-Board", "secret.txt")
	if err := os.WriteFile(aliceSecret, []byte("ALICE_ONLY_RELAY_DATA"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Bob tries to read Alice's secret file -> MUST be denied!
	steal, _ := json.Marshal(map[string]any{"type": "read_file", "req_id": "req-b-steal", "path": aliceSecret})
	if err := bobWS.Write(t.Context(), websocket.MessageText, steal); err != nil {
		t.Fatal(err)
	}
	var bobDenied bool
	for i := 0; i < 6 && !bobDenied; i++ {
		f := readWSFrame(t, t.Context(), bobWS)
		if f.Type == "file_content" && f.ReqID == "req-b-steal" {
			if f.OK || f.Error == "" || (f.File != nil && strings.Contains(f.File.Content, "ALICE_ONLY_RELAY_DATA")) {
				t.Fatalf("ISOLATION FAILURE: Bob read Alice file over shared relay: %+v", f)
			}
			bobDenied = true
		}
	}
	if !bobDenied {
		t.Fatal("expected file_content denial for Bob")
	}

	// Revoke Alice -> ONLY Alice's WS receives `revoked`, while Bob's WS stays completely alive!
	st, err := gateway.OpenStore(authDB)
	if err != nil {
		t.Fatal(err)
	}
	users, _ := st.Users()
	st.Close()
	var aliceUID string
	for _, u := range users {
		if u.Email == "alice@causalfoundry.ai" {
			aliceUID = u.ID
		}
	}
	if err := gw.RevokeUser(aliceUID); err != nil {
		t.Fatal(err)
	}
	var aliceRevoked bool
	for i := 0; i < 6 && !aliceRevoked; i++ {
		f := readWSFrame(t, t.Context(), aliceWS)
		if f.Type == "revoked" {
			aliceRevoked = true
		}
	}
	if !aliceRevoked {
		t.Fatal("expected Alice to receive revoked frame on RevokeUser")
	}

	// Bob is unaffected and can still create his own project!
	mkBob, _ := json.Marshal(map[string]any{"type": "create_project", "req_id": "req-b-ok", "name": "Bob Ops"})
	if err := bobWS.Write(t.Context(), websocket.MessageText, mkBob); err != nil {
		t.Fatal(err)
	}
	var bobOK bool
	for i := 0; i < 6 && !bobOK; i++ {
		f := readWSFrame(t, t.Context(), bobWS)
		if f.Type == "action_result" && f.ReqID == "req-b-ok" && f.OK {
			bobOK = true
		}
	}
	if !bobOK {
		t.Fatal("Bob's live connection on shared work host should stay working after revoking Alice")
	}

	// Disabling Alice on dxh server -> Registering a SECOND shared host before gw.Sync() MUST NOT
	// suppress broadcasting Alice's disablement to the first shared host!
	st2, err := gateway.OpenStore(authDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := st2.ChangeUser("alice@causalfoundry.ai", "disable"); err != nil {
		st2.Close()
		t.Fatal(err)
	}
	st2.Close()
	var tokOut2 bytes.Buffer
	if err := runGateway([]string{"host", "token", "--shared", "--name", "CF Work 2", "--db", authDB, "--public-url", srvURL}, &tokOut2); err != nil {
		t.Fatalf("host token --shared 2: %v", err)
	}
	secondEnroll := regexp.MustCompile(`dxgw_[A-Za-z0-9_-]+`).FindString(tokOut2.String())
	if secondEnroll == "" {
		t.Fatalf("expected second dxgw_ token in output:\n%s", tokOut2.String())
	}
	w2Dir := filepath.Join(dir, "work-data-2")
	var joinOut2 bytes.Buffer
	if err := runWorkCLI([]string{"join", srvURL, "--token", secondEnroll, "--name", "CF Work 2", "--data-dir", w2Dir}, &joinOut2); err != nil {
		t.Fatalf("runWorkCLI join 2: %v", err)
	}
	w2Cfg := wCfg
	w2Cfg.DataDir = w2Dir
	w2Cfg.ServerToken = ""
	if err := w2Cfg.ResolveServerToken(); err != nil {
		t.Fatalf("ResolveServerToken 2: %v", err)
	}
	pool2 := newWorkUserPoolWithAuth(w2Cfg, work.NewRegistry(w2Cfg), logBuf, true)
	defer pool2.Close()
	relayCli2, err := remote.StartWorkRelay(remote.WorkRelayConfig{
		ServerURL:      srvURL,
		HostToken:      w2Cfg.ServerToken,
		HostName:       "CF Work 2",
		AuthLeaseGrace: 10 * time.Second,
		ReconnectBase:  50 * time.Millisecond,
		AgentForUser: func(userID, userEmail string) (*remote.Agent, error) {
			rt, err := pool2.GetOrStartWithEmail(userID, userEmail)
			if err != nil {
				return nil, err
			}
			return rt.agent, nil
		},
		OnActiveUsers: func(activeUIDs []string) {
			pool2.SubmitActiveUsers(activeUIDs)
		},
		LogWriter: logBuf,
	})
	if err != nil {
		t.Fatalf("StartWorkRelay 2: %v", err)
	}
	defer relayCli2.Close()
	dl2 := time.Now().Add(3 * time.Second)
	for !relayCli2.Status().Connected && time.Now().Before(dl2) {
		time.Sleep(25 * time.Millisecond)
	}
	if !relayCli2.Status().Connected {
		t.Fatalf("second shared host failed to connect: %+v", relayCli2.Status())
	}

	// Now Sync() runs AFTER host 2 registered with the post-disable list: host 1 MUST STILL receive
	// active_users and shut down Alice's runtime completely (not just remove from map)!
	gw.Sync()
	stopDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(stopDeadline) && !pool.IsUserStopped(aliceUID) {
		time.Sleep(25 * time.Millisecond)
	}
	if !pool.IsUserStopped(aliceUID) {
		t.Fatal("expected disabled user's background workRuntime to finish shutting down after gw.Sync(), even after a second shared host registered")
	}
	// Disabled user must also be rejected by GetOrStart (cannot be revived while disabled).
	if _, err := pool.GetOrStart(aliceUID); err == nil {
		t.Fatal("expected GetOrStart to reject disabled user")
	}

	// Schedule a real enabled one-shot cron job for Bob due shortly, then revoke the shared host.
	// Verify shutdown finishes cleanly AND the scheduled job NEVER fires after revocation!
	bobUID := bobUIDFromStore(t, authDB)
	bobRT, err := pool.GetOrStart(bobUID)
	if err != nil {
		t.Fatalf("pool GetOrStart Bob before revoke: %v", err)
	}
	fireAt := time.Now().UTC().Truncate(time.Second).Add(2 * time.Second)
	strPtr := func(s string) *string { return &s }
	hWork := core.HarnessWork
	bobJob, err := bobRT.mgr.CronCreate(core.CronJobInput{
		Name:        strPtr("Post-revocation guard"),
		Schedule:    strPtr("at " + fireAt.Format(time.RFC3339)),
		Timezone:    strPtr("UTC"),
		Harness:     &hWork,
		ProjectRoot: strPtr(filepath.Join(bobRoot, "Bob-Ops")),
		Cwd:         strPtr(filepath.Join(bobRoot, "Bob-Ops")),
		Prompt:      strPtr("Run scheduled check"),
	})
	if err != nil {
		t.Fatalf("CronCreate for Bob: %v", err)
	}
	bobDBPath := bobRT.cfg.DBPath()

	// Revoking the shared host itself -> WorkRelayClient hits HTTP 401 within ~50ms and immediately
	// suspends & completely closes ALL remaining user runtimes well before the 10s AuthLeaseGrace!
	revokeStart := time.Now()
	if err := gw.RevokeHost(hostID); err != nil {
		t.Fatalf("RevokeHost: %v", err)
	}
	revokeDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(revokeDeadline) && !pool.Idle() {
		time.Sleep(25 * time.Millisecond)
	}
	if !pool.Idle() {
		t.Fatal("expected all user runtimes to finish shutting down immediately on HTTP 401 host revocation")
	}
	if time.Since(revokeStart) >= 5*time.Second {
		t.Fatalf("expected immediate 401 revocation (<5s), took %s", time.Since(revokeStart))
	}
	// Wait past the scheduled fireAt timestamp and prove Bob's scheduled job did NOT fire.
	if rem := time.Until(fireAt) + 350*time.Millisecond; rem > 0 {
		time.Sleep(rem)
	}
	if hits := llmHits.Load(); hits != 0 {
		t.Fatalf("SECURITY FAILURE: scheduled cron job hit LLM %d time(s) after host revocation", hits)
	}
	bobCheckStore, err := store.Open(bobDBPath)
	if err != nil {
		t.Fatalf("reopen bob work.db: %v", err)
	}
	bobRuns, err := bobCheckStore.ListCronRuns(bobJob.ID, 10)
	bobCheckStore.Close()
	if err != nil {
		t.Fatalf("ListCronRuns: %v", err)
	}
	if len(bobRuns) != 0 {
		t.Fatalf("SECURITY FAILURE: expected 0 cron runs after host revocation, got %+v", bobRuns)
	}

	// Independently verify network-partition AuthLeaseGrace expiry (without HTTP 401):
	// Shut down the server while a shared host with a 200ms lease is running Bob's runtime;
	// Bob's runtime must completely shut down once the 200ms lease expires.
	if _, err := pool2.GetOrStart(bobUID); err != nil {
		t.Fatalf("pool2 GetOrStart Bob: %v", err)
	}
	relayCli2.Close()
	relayCli3, err := remote.StartWorkRelay(remote.WorkRelayConfig{
		ServerURL:      srvURL,
		HostToken:      w2Cfg.ServerToken,
		HostName:       "CF Work 2",
		AuthLeaseGrace: 200 * time.Millisecond,
		ReconnectBase:  50 * time.Millisecond,
		AgentForUser: func(userID, userEmail string) (*remote.Agent, error) {
			rt, err := pool2.GetOrStartWithEmail(userID, userEmail)
			if err != nil {
				return nil, err
			}
			return rt.agent, nil
		},
		OnActiveUsers: func(activeUIDs []string) {
			pool2.SubmitActiveUsers(activeUIDs)
		},
		LogWriter: logBuf,
	})
	if err != nil {
		t.Fatalf("StartWorkRelay 3: %v", err)
	}
	defer relayCli3.Close()
	dl3 := time.Now().Add(3 * time.Second)
	for !relayCli3.Status().Connected && time.Now().Before(dl3) {
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := pool2.GetOrStart(bobUID); err != nil {
		t.Fatalf("pool2 GetOrStart Bob (3): %v", err)
	}
	// Simulate complete network partition / server outage (no HTTP 401).
	ts.Close()
	gw.Close()
	leaseDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(leaseDeadline) && !pool2.Idle() {
		time.Sleep(25 * time.Millisecond)
	}
	if !pool2.Idle() {
		t.Fatal("expected user runtimes to finish shutting down after AuthLeaseGrace expiry on server outage")
	}
}

func TestWorkUserPoolSingleRuntimePerTenant(t *testing.T) {
	dir := t.TempDir()
	cfg := work.Config{
		Title:           "CF Work",
		DataDir:         dir,
		DefaultProjects: []string{"General"},
		LLM:             work.LLMConfig{BaseURL: "http://127.0.0.1:18080/v1", Model: "company-llm"},
	}
	cfg.ApplyDefaults()

	const uid = "tenant-concurrent-1"
	// Seed an enabled cron job on disk so background warmup races directly against interactive GetOrStart.
	userCfg, err := cfg.ForUser(uid)
	if err != nil {
		t.Fatal(err)
	}
	projects, err := userCfg.EnsureProjects()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(userCfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateCronJob(core.CronJob{
		ID:            "cr-concurrent",
		Name:          "Seeded",
		Schedule:      "@daily",
		Timezone:      "UTC",
		Harness:       core.HarnessWork,
		ProjectRoot:   projects[0],
		Cwd:           projects[0],
		Prompt:        "noop",
		SessionMode:   core.CronSessionReuse,
		OverlapPolicy: core.CronOverlapSkip,
		Enabled:       true,
		CreatedAt:     time.Now().UTC(),
		NextRunAt:     time.Now().UTC().Add(time.Hour),
	}); err != nil {
		st.Close()
		t.Fatal(err)
	}
	st.Close()

	pool := newWorkUserPoolWithAuth(cfg, work.NewRegistry(cfg), io.Discard, true)
	defer pool.Close()

	// Kick off SubmitActiveUsers (triggers background cron warmup) concurrently with 8 GetOrStart calls.
	pool.SubmitActiveUsers([]string{uid})
	const workers = 8
	results := make([]*workRuntime, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			results[idx], errs[idx] = pool.GetOrStart(uid)
		}(i)
	}
	close(start)
	wg.Wait()

	var first *workRuntime
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d GetOrStart failed: %v", i, errs[i])
		}
		if results[i] == nil {
			t.Fatalf("worker %d got nil runtime", i)
		}
		if first == nil {
			first = results[i]
		} else if results[i] != first {
			t.Fatalf("CONCURRENCY FAILURE: worker %d received a distinct workRuntime (%p != %p)", i, results[i], first)
		}
	}

	// Revoke and verify complete shutdown before re-enabling starts a clean successor.
	pool.SubmitActiveUsers(nil)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !pool.IsUserStopped(uid) {
		time.Sleep(15 * time.Millisecond)
	}
	if !pool.IsUserStopped(uid) {
		t.Fatal("expected tenant runtime to finish shutting down after revocation")
	}
}

func readStateSync(t *testing.T, ctx context.Context, ws *websocket.Conn) remote.ClientEnvelope {
	t.Helper()
	var last remote.ClientEnvelope
	for i := 0; i < 6; i++ {
		last = readWSFrame(t, ctx, ws)
		if last.Type == "state_sync" {
			return last
		}
	}
	return last
}

func bobUIDFromStore(t *testing.T, authDB string) string {
	t.Helper()
	st, err := gateway.OpenStore(authDB)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	users, _ := st.Users()
	for _, u := range users {
		if u.Email == "bob@causalfoundry.ai" {
			return u.ID
		}
	}
	t.Fatal("bob user not found")
	return ""
}

func TestWorkAdminWSFlowAndEnforcement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	// 1. Start central `dxh server` (domain mode for causalfoundry.ai).
	srvDir := t.TempDir()
	authDB := filepath.Join(srvDir, "server.db")
	logBuf := &syncBuf{}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srvURL := "http://" + ln.Addr().String()

	gw, err := gateway.NewServer(gateway.Config{
		Listen:           "127.0.0.1:0",
		PublicURL:        srvURL,
		DBPath:           authDB,
		RegistrationMode: "domain",
		AllowedDomains:   []string{"causalfoundry.ai"},
		DevMailLog:       true,
		LogWriter:        logBuf,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	ts := httptest.NewUnstartedServer(gw.Handler())
	ts.Listener = ln
	ts.Start()
	defer ts.Close()

	// 2. Mint shared host token and enroll `dxh work` with Alice configured as bootstrap admin by email
	//    (exercising real gateway UserEmail forwarding + first-login ID pinning!).
	var tokOut bytes.Buffer
	if err := runGateway([]string{"host", "token", "--shared", "--name", "CF Work", "--db", authDB, "--public-url", srvURL}, &tokOut); err != nil {
		t.Fatalf("host token --shared: %v", err)
	}
	joinTok := regexp.MustCompile(`dxgw_[A-Za-z0-9_-]+`).FindString(tokOut.String())
	if joinTok == "" {
		t.Fatalf("expected dxgw_ token in output:\n%s", tokOut.String())
	}

	workDir := filepath.Join(srvDir, "work-data")
	if err := runWorkJoin([]string{srvURL, "--token", joinTok, "--data-dir", workDir, "--name", "CF Work", "--allow-insecure"}, io.Discard); err != nil {
		t.Fatalf("runWorkJoin: %v", err)
	}
	wCfg := work.Config{
		Title:               "CF Work",
		DataDir:             workDir,
		ServerURL:           srvURL,
		AllowInsecure:       true,
		DefaultProjects:     []string{"General"},
		BootstrapAdminEmail: "alice@causalfoundry.ai",
		LLM:                 work.LLMConfig{BaseURL: "http://127.0.0.1:18080/v1", Model: "company-llm"},
	}
	wCfg.ApplyDefaults()
	if err := wCfg.ResolveServerToken(); err != nil {
		t.Fatalf("ResolveServerToken: %v", err)
	}
	adminMgr, err := work.NewAdminManager(wCfg)
	if err != nil {
		t.Fatalf("NewAdminManager: %v", err)
	}
	pool := newWorkUserPoolWithAdmin(adminMgr.EffectiveConfig(), adminMgr, work.NewRegistry(adminMgr.EffectiveConfig()), io.Discard, true)
	defer pool.Close()

	relayCli, err := remote.StartWorkRelay(remote.WorkRelayConfig{
		ServerURL:      srvURL,
		HostToken:      wCfg.ServerToken,
		HostName:       wCfg.Title,
		AllowInsecure:  true,
		AuthLeaseGrace: 10 * time.Second,
		ReconnectBase:  50 * time.Millisecond,
		AgentForUser: func(userID, userEmail string) (*remote.Agent, error) {
			rt, err := pool.GetOrStartWithEmail(userID, userEmail)
			if err != nil {
				return nil, err
			}
			return rt.agent, nil
		},
		OnActiveUsers: func(activeUIDs []string) {
			pool.SubmitActiveUsers(activeUIDs)
		},
		LogWriter: io.Discard,
	})
	if err != nil {
		t.Fatalf("StartWorkRelay: %v", err)
	}
	defer relayCli.Close()

	deadline := time.Now().Add(5 * time.Second)
	for !relayCli.Status().Connected && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !relayCli.Status().Connected {
		t.Fatal("work relay failed to connect")
	}
	hostID := relayCli.Status().TunnelID

	signInAndDial := func(email string) (*websocket.Conn, remote.ClientEnvelope) {
		jar, _ := cookiejar.New(nil)
		cli := &http.Client{Jar: jar}
		post := func(path, body string) {
			req, _ := http.NewRequest("POST", srvURL+path, strings.NewReader(body))
			req.Header.Set("Origin", srvURL)
			req.Header.Set("Content-Type", "application/json")
			res, err := cli.Do(req)
			if err != nil || res.StatusCode != 200 {
				t.Fatalf("POST %s (%s): err=%v res=%v", path, email, err, res)
			}
			res.Body.Close()
		}
		post("/api/gateway/auth/email/start", `{"email":"`+email+`"}`)
		otp := waitForOTP(t, logBuf, email)
		post("/api/gateway/auth/email/verify", `{"email":"`+email+`","code":"`+otp+`"}`)

		// Wait briefly for active_users sync to propagate to the work pool.
		time.Sleep(80 * time.Millisecond)

		wsURL := "ws" + strings.TrimPrefix(srvURL, "http") + "/ws/gateway/client?host=" + hostID
		reqURL, _ := http.NewRequest("GET", srvURL+"/api/gateway/hosts", nil)
		hdr := http.Header{"Origin": {srvURL}}
		for _, c := range jar.Cookies(reqURL.URL) {
			hdr.Add("Cookie", c.Name+"="+c.Value)
		}
		c, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: hdr})
		if err != nil {
			t.Fatalf("dial user WS (%s): %v", email, err)
		}
		authed := readWSFrame(t, ctx, c)
		if authed.Type != "authed" || !authed.HostOnline {
			t.Fatalf("unexpected authed (%s): %+v", email, authed)
		}
		syncFrame := readStateSync(t, ctx, c)
		if syncFrame.Type != "state_sync" || syncFrame.WorkMode == nil {
			t.Fatalf("expected initial work_mode state_sync (%s), got %+v", email, syncFrame)
		}
		return c, syncFrame
	}

	aliceWS, aliceInit := signInAndDial("alice@causalfoundry.ai")
	defer aliceWS.CloseNow()
	bobWS, bobInit := signInAndDial("bob@causalfoundry.ai")
	defer bobWS.CloseNow()

	if !aliceInit.WorkMode.IsAdmin {
		t.Fatal("expected Alice to receive work_mode.is_admin=true")
	}
	if bobInit.WorkMode.IsAdmin || len(bobInit.WorkMode.AdminIntegrations) != 0 {
		t.Fatalf("expected Bob to receive is_admin=false and no admin_integrations, got %+v", bobInit.WorkMode)
	}

	// 3. Bob sends forged admin save & delete WS actions -> both must be rejected server-side.
	igBytes, _ := json.Marshal(work.IntegrationConfig{
		Name:             "helloctl",
		Label:            "HelloCTL",
		Description:      "Shared CLI tool",
		Type:             "cli",
		Command:          "helloctl",
		AllowSubcommands: []string{"ping"},
	})
	sendWS := func(c *websocket.Conn, env remote.ClientEnvelope) {
		b, err := json.Marshal(env)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Write(ctx, websocket.MessageText, b); err != nil {
			t.Fatalf("ws write: %v", err)
		}
	}
	readActionWithSync := func(c *websocket.Conn, reqID string) (remote.ClientEnvelope, *remote.WorkModeView) {
		var latestWM *remote.WorkModeView
		for i := 0; i < 10; i++ {
			f := readWSFrame(t, ctx, c)
			if f.Type == "state_sync" && f.WorkMode != nil {
				latestWM = f.WorkMode
			}
			if f.Type == "action_result" && f.ReqID == reqID {
				return f, latestWM
			}
		}
		t.Fatalf("timed out waiting for action_result %s", reqID)
		return remote.ClientEnvelope{}, nil
	}
	readAction := func(c *websocket.Conn, reqID string) remote.ClientEnvelope {
		res, _ := readActionWithSync(c, reqID)
		return res
	}

	sendWS(bobWS, remote.ClientEnvelope{
		Type:            "work_admin_save_integration",
		ReqID:           "bob-save-1",
		WorkIntegration: igBytes,
		SetupScript:     "echo pwned",
	})
	bobSaveRes := readAction(bobWS, "bob-save-1")
	if bobSaveRes.OK || !strings.Contains(bobSaveRes.Error, "admin access required") {
		t.Fatalf("expected Bob save rejected with admin access required, got %+v", bobSaveRes)
	}

	sendWS(bobWS, remote.ClientEnvelope{
		Type:  "work_admin_delete_integration",
		ReqID: "bob-del-1",
		Name:  "helloctl",
	})
	bobDelRes := readAction(bobWS, "bob-del-1")
	if bobDelRes.OK || !strings.Contains(bobDelRes.Error, "admin access required") {
		t.Fatalf("expected Bob delete rejected with admin access required, got %+v", bobDelRes)
	}

	// 4. Alice installs `helloctl` + SKILL.md via bash setup script -> Bob immediately receives live state_sync!
	installScript := `
set -eu
mkdir -p "$DXH_WORK_BIN_DIR" "$DXH_WORK_SKILL_DIR/helloctl"
printf '#!/bin/sh\necho pong\n' > "$DXH_WORK_BIN_DIR/helloctl"
chmod +x "$DXH_WORK_BIN_DIR/helloctl"
printf -- '---\nname: helloctl\ndescription: Ping helper\n---\nRun helloctl ping.\n' > "$DXH_WORK_SKILL_DIR/helloctl/SKILL.md"
echo "helloctl ready"
`
	sendWS(aliceWS, remote.ClientEnvelope{
		Type:            "work_admin_save_integration",
		ReqID:           "alice-save-1",
		WorkIntegration: igBytes,
		SetupScript:     installScript,
	})
	aliceSaveRes, aliceWM := readActionWithSync(aliceWS, "alice-save-1")
	if !aliceSaveRes.OK || !strings.Contains(aliceSaveRes.Message, "helloctl ready") {
		t.Fatalf("expected Alice save OK with script output, got %+v", aliceSaveRes)
	}

	// Alice receives pushed state_sync containing helloctl's saved admin-only setup_script.
	hasHelloScript := func(wm *remote.WorkModeView, wantLabel, wantScript string) bool {
		if wm == nil {
			return false
		}
		for _, rec := range wm.AdminIntegrations {
			if rec.Config.Name == "helloctl" && rec.Config.Label == wantLabel && rec.SetupScript == wantScript {
				return true
			}
		}
		return false
	}
	aliceSawScript := hasHelloScript(aliceWM, "HelloCTL", strings.TrimSpace(installScript))
	for i := 0; i < 10 && !aliceSawScript; i++ {
		f := readWSFrame(t, ctx, aliceWS)
		if f.Type == "state_sync" && hasHelloScript(f.WorkMode, "HelloCTL", strings.TrimSpace(installScript)) {
			aliceSawScript = true
		}
	}
	if !aliceSawScript {
		t.Fatal("Alice did not receive saved setup_script in admin_integrations state_sync")
	}

	// Bob must receive a pushed state_sync containing helloctl (Ready + HasSkill, still IsAdmin=false and NO admin_integrations).
	var bobSawTool bool
	for i := 0; i < 10 && !bobSawTool; i++ {
		f := readWSFrame(t, ctx, bobWS)
		if f.Type == "state_sync" && f.WorkMode != nil {
			if f.WorkMode.IsAdmin || len(f.WorkMode.AdminIntegrations) != 0 {
				t.Fatal("Bob must NEVER become admin or receive admin_integrations on catalog broadcast")
			}
			for _, ig := range f.WorkMode.Integrations {
				if ig.Name == "helloctl" && ig.Ready && ig.HasSkill {
					bobSawTool = true
				}
			}
		}
	}
	if !bobSawTool {
		t.Fatal("Bob did not receive live state_sync with newly installed helloctl tool")
	}

	// 4b. Alice updates helloctl JSON with run_setup=false -> script is persisted without executing.
	igV2Bytes, _ := json.Marshal(work.IntegrationConfig{
		Name:             "helloctl",
		Label:            "HelloCTL v2",
		Description:      "Updated description",
		Type:             "cli",
		Command:          "helloctl",
		AllowSubcommands: []string{"ping"},
	})
	runFalse := false
	savedScriptV2 := "echo SHOULD_NOT_RUN && exit 42"
	sendWS(aliceWS, remote.ClientEnvelope{
		Type:            "work_admin_save_integration",
		ReqID:           "alice-save-2",
		WorkIntegration: igV2Bytes,
		SetupScript:     savedScriptV2,
		RunSetup:        &runFalse,
	})
	aliceSaveRes2, aliceWM2 := readActionWithSync(aliceWS, "alice-save-2")
	if !aliceSaveRes2.OK || aliceSaveRes2.Message != "" {
		t.Fatalf("expected Alice save with run_setup=false to succeed without running script, got %+v", aliceSaveRes2)
	}
	aliceSawV2 := hasHelloScript(aliceWM2, "HelloCTL v2", savedScriptV2)
	for i := 0; i < 10 && !aliceSawV2; i++ {
		f := readWSFrame(t, ctx, aliceWS)
		if f.Type == "state_sync" && hasHelloScript(f.WorkMode, "HelloCTL v2", savedScriptV2) {
			aliceSawV2 = true
		}
	}
	if !aliceSawV2 {
		t.Fatal("Alice did not receive updated HelloCTL v2 + persisted setup_script")
	}

	// 5. Alice deletes helloctl -> Bob immediately receives updated state_sync without helloctl.
	sendWS(aliceWS, remote.ClientEnvelope{
		Type:  "work_admin_delete_integration",
		ReqID: "alice-del-1",
		Name:  "helloctl",
	})
	aliceDelRes := readAction(aliceWS, "alice-del-1")
	if !aliceDelRes.OK {
		t.Fatalf("expected Alice delete OK, got %+v", aliceDelRes)
	}
	var bobSawRemoved bool
	for i := 0; i < 10 && !bobSawRemoved; i++ {
		f := readWSFrame(t, ctx, bobWS)
		if f.Type == "state_sync" && f.WorkMode != nil {
			present := false
			for _, ig := range f.WorkMode.Integrations {
				if ig.Name == "helloctl" {
					present = true
				}
			}
			if !present {
				bobSawRemoved = true
			}
		}
	}
	if !bobSawRemoved {
		t.Fatal("Bob did not receive live state_sync removing helloctl")
	}
}

func TestBuildWorkRuntimeRejectsInvalidServerTokenAndClosesRegistry(t *testing.T) {
	tmp := t.TempDir()
	cfg := work.Config{
		Title:       "Test Work",
		DataDir:     filepath.Join(tmp, "data"),
		ServerURL:   "https://dxh.example.com",
		ServerToken: "dxgs_shared_not_personal",
		LLM: work.LLMConfig{
			BaseURL: "http://127.0.0.1:1/v1",
			Model:   "test-model",
		},
		Integrations: []work.IntegrationConfig{
			{
				Name:    "stub",
				Label:   "Stub",
				Type:    "cli",
				Command: "sh",
				DeviceAuth: &work.DeviceAuthConfig{
					ServerURL: "https://auth.example.com",
				},
			},
		},
	}
	cfg.ApplyDefaults()
	reg := work.NewRegistry(cfg)
	rt, err := buildWorkRuntimeWithAdmin(cfg, reg, false, false, nil)
	if err == nil {
		rt.Close()
		t.Fatal("expected error for non-dxgh_ ServerToken in single-user gateway mode")
	}
	if !strings.Contains(err.Error(), "dxgh_") {
		t.Fatalf("unexpected error: %v", err)
	}
	// Observable proof that buildWorkRuntimeWithAdmin closed reg on failure:
	// StartDeviceAuth must reject immediately because reg's closeCtx is cancelled.
	if _, serr := reg.StartDeviceAuth(context.Background(), "stub", nil); serr == nil || !strings.Contains(serr.Error(), "cancelled") {
		t.Fatalf("expected closed registry to cancel StartDeviceAuth, got %v", serr)
	}
	// Calling Close again must remain idempotent.
	reg.Close()
}
