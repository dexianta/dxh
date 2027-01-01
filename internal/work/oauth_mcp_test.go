package work

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestOAuthHTTPFlowPKCEAndRefreshAndRevoke(t *testing.T) {
	t.Setenv("TEST_SLACK_CLIENT_SECRET", "super-secret-client-val")

	var (
		mu              sync.Mutex
		lastChallenge   string
		lastVerifier    string
		tokenCalls      int
		refreshCalls    int
		revokeCalls     int
		force401Once    atomic.Bool
		currentAccess   = "tok-initial-secret-123"
		refreshedAccess = "tok-refreshed-secret-456"
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			grant := r.FormValue("grant_type")
			if grant == "authorization_code" {
				tokenCalls++
				lastVerifier = r.FormValue("code_verifier")
				if r.FormValue("client_secret") != "super-secret-client-val" {
					mu.Unlock()
					http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
					return
				}
				sum := sha256.Sum256([]byte(lastVerifier))
				gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
				if gotChallenge != lastChallenge {
					mu.Unlock()
					http.Error(w, `{"error":"invalid_grant","error_description":"pkce mismatch"}`, http.StatusBadRequest)
					return
				}
				tok := currentAccess
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				// Slack-style nested authed_user.access_token response
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"authed_user": map[string]any{
						"id":            "U12345",
						"access_token":  tok,
						"refresh_token": "rt-secret-789",
					},
					"expires_in": 3600,
				})
				return
			}
			if grant == "refresh_token" {
				refreshCalls++
				if r.FormValue("refresh_token") != "rt-secret-789" {
					mu.Unlock()
					http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
					return
				}
				tok := refreshedAccess
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ok": true,
					"authed_user": map[string]any{
						"access_token":  tok,
						"refresh_token": "rt-secret-789",
					},
					"expires_in": 3600,
				})
				return
			}
			mu.Unlock()
			http.Error(w, "bad grant", http.StatusBadRequest)

		case "/api/userinfo":
			if r.Header.Get("Authorization") != "Bearer "+currentAccess {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"user": "dexian@fdry.dev"})

		case "/api/messages":
			auth := r.Header.Get("Authorization")
			if force401Once.CompareAndSwap(true, false) && auth == "Bearer "+currentAccess {
				http.Error(w, `{"error":"token_expired"}`, http.StatusUnauthorized)
				return
			}
			if auth != "Bearer "+currentAccess && auth != "Bearer "+refreshedAccess {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			// Echo token in body to verify redaction strips it before returning to the model.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"messages": []string{"hello"},
				"debug":    strings.TrimPrefix(auth, "Bearer "),
			})

		case "/oauth/revoke":
			mu.Lock()
			revokeCalls++
			mu.Unlock()
			w.WriteHeader(http.StatusOK)

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	cfg := Config{
		DataDir:   dataDir,
		ServerURL: "https://dxh.fdry.dev",
		Integrations: []IntegrationConfig{
			{
				Name:    "slack",
				Label:   "Slack",
				Type:    "http",
				BaseURL: srv.URL + "/api",
				Endpoints: []HTTPEndpointConfig{
					{
						Name:   "list_messages",
						Method: "GET",
						Path:   "/messages",
					},
				},
				OAuth: &OAuthConfig{
					AuthorizeURL:      srv.URL + "/oauth/authorize",
					TokenURL:          srv.URL + "/oauth/token",
					RevokeURL:         srv.URL + "/oauth/revoke",
					UserInfoURL:       srv.URL + "/api/userinfo",
					UserInfoField:     "user",
					ClientID:          "slack-client-id",
					ClientSecretEnv:   "TEST_SLACK_CLIENT_SECRET",
					ExtraAuthParams:   map[string]string{"user_scope": "channels:read,search:read"},
					TokenField:        "authed_user.access_token",
					RefreshTokenField: "authed_user.refresh_token",
				},
			},
		},
	}
	cfg.ApplyDefaults()
	userCfg, err := cfg.ForUser("u_alice")
	if err != nil {
		t.Fatalf("ForUser: %v", err)
	}

	reg := NewRegistry(userCfg)
	defer reg.Close()

	ctx := context.Background()

	// Untrusted redirect_uri origin must be rejected.
	if _, err := reg.StartOAuth(ctx, "slack", "https://evil.example/oauth/callback"); err == nil {
		t.Fatal("expected untrusted redirect_uri origin to fail")
	}

	// Start OAuth with trusted origin.
	startRes, err := reg.StartOAuth(ctx, "slack", "https://dxh.fdry.dev/oauth/callback")
	if err != nil {
		t.Fatalf("StartOAuth: %v", err)
	}
	au, err := url.Parse(startRes.AuthorizeURL)
	if err != nil {
		t.Fatalf("parse authorize URL: %v", err)
	}
	if au.Query().Get("user_scope") != "channels:read,search:read" {
		t.Fatalf("expected extra_auth_params user_scope, got %q", au.Query().Get("user_scope"))
	}
	if au.Query().Get("code_challenge_method") != "S256" || au.Query().Get("code_challenge") == "" {
		t.Fatalf("expected PKCE S256 challenge in authorize URL: %s", startRes.AuthorizeURL)
	}
	mu.Lock()
	lastChallenge = au.Query().Get("code_challenge")
	mu.Unlock()

	// Wrong state must be rejected.
	if _, _, err := reg.CompleteOAuth(ctx, "slack", "code-123", "wrong-state"); err == nil {
		t.Fatal("expected wrong state to fail")
	}

	// Valid completion with empty integration name (mobile redirect fallback resolves by state).
	igName, acct, err := reg.CompleteOAuth(ctx, "", "code-123", startRes.State)
	if err != nil {
		t.Fatalf("CompleteOAuth: %v", err)
	}
	if igName != "slack" || acct != "dexian@fdry.dev" {
		t.Fatalf("got (%q, %q), want (slack, dexian@fdry.dev)", igName, acct)
	}

	// Replaying the same state must fail (single-use).
	if _, _, err := reg.CompleteOAuth(ctx, "slack", "code-123", startRes.State); err == nil {
		t.Fatal("expected replayed OAuth state to fail")
	}

	// Verify per-user 0600 token file exists and is isolated inside user's oauth dir.
	tokPath := filepath.Join(userCfg.UserOAuthDir(), "slack.json")
	fi, err := os.Stat(tokPath)
	if err != nil {
		t.Fatalf("expected saved OAuth token file at %s: %v", tokPath, err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms on token file, got %o", fi.Mode().Perm())
	}

	// Verify Status shows connected & auth_type=oauth.
	sts := reg.Statuses()
	if len(sts) != 1 || !sts[0].Connected || sts[0].AuthType != "oauth" || sts[0].Account != "dexian@fdry.dev" {
		t.Fatalf("unexpected status: %+v", sts)
	}

	// Call HTTP endpoint: token must be attached AND redacted from response body.
	body, err := reg.CallHTTP(ctx, "slack", "list_messages", nil)
	if err != nil {
		t.Fatalf("CallHTTP: %v", err)
	}
	if strings.Contains(body, currentAccess) {
		t.Fatalf("expected access token to be redacted from HTTP response, got: %s", body)
	}

	// Simulate 401 expiry -> must auto-refresh and retry transparently!
	force401Once.Store(true)
	body, err = reg.CallHTTP(ctx, "slack", "list_messages", nil)
	if err != nil {
		t.Fatalf("CallHTTP after 401 refresh: %v", err)
	}
	if strings.Contains(body, refreshedAccess) {
		t.Fatalf("expected refreshed token to be redacted, got: %s", body)
	}
	mu.Lock()
	gotRefresh := refreshCalls
	mu.Unlock()
	if gotRefresh != 1 {
		t.Fatalf("expected 1 refresh call on 401 retry, got %d", gotRefresh)
	}

	// Disconnect must revoke and delete the per-user token file.
	if err := reg.DisconnectIntegration(ctx, "slack"); err != nil {
		t.Fatalf("DisconnectIntegration: %v", err)
	}
	if _, err := os.Stat(tokPath); !os.IsNotExist(err) {
		t.Fatalf("expected token file to be deleted after disconnect")
	}
	mu.Lock()
	gotRevoke := revokeCalls
	mu.Unlock()
	if gotRevoke != 1 {
		t.Fatalf("expected 1 revoke call on disconnect, got %d", gotRevoke)
	}
}

func TestRemoteMCPOAuth21DCRSSEAndPythonRouting(t *testing.T) {
	var (
		mu              sync.Mutex
		dcrCalls        int
		sessionCounter  int
		activeSessionID string
		expireSession   atomic.Bool
		sseNext         atomic.Bool
	)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resource":              srv.URL + "/mcp",
				"authorization_servers": []string{srv.URL},
			})

		case "/.well-known/oauth-authorization-server":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/oauth/authorize",
				"token_endpoint":         srv.URL + "/oauth/token",
				"registration_endpoint":  srv.URL + "/oauth/register",
				"scopes_supported":       []string{"read", "write"},
			})

		case "/oauth/register":
			mu.Lock()
			dcrCalls++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"client_id":                  "dcr-client-42",
				"token_endpoint_auth_method": "none",
			})

		case "/oauth/token":
			_ = r.ParseForm()
			if r.FormValue("client_id") != "dcr-client-42" || r.FormValue("code_verifier") == "" {
				http.Error(w, `{"error":"invalid_client"}`, http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "mcp-bearer-secret-999",
				"token_type":   "Bearer",
				"expires_in":   3600,
			})

		case "/mcp":
			if r.Header.Get("Authorization") != "Bearer mcp-bearer-secret-999" {
				w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="`+srv.URL+`/.well-known/oauth-protected-resource"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			raw, _ := io.ReadAll(r.Body)
			var req struct {
				JSONRPC string          `json:"jsonrpc"`
				ID      any             `json:"id"`
				Method  string          `json:"method"`
				Params  json.RawMessage `json:"params"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			switch req.Method {
			case "initialize":
				mu.Lock()
				sessionCounter++
				activeSessionID = "sess-" + string(rune('0'+sessionCounter))
				sid := activeSessionID
				mu.Unlock()
				w.Header().Set("Mcp-Session-Id", sid)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"protocolVersion": "2025-03-26",
						"capabilities":    map[string]any{"tools": map[string]any{}},
						"serverInfo":      map[string]any{"name": "mock-linear", "version": "1.0"},
					},
				})
			case "notifications/initialized":
				w.WriteHeader(http.StatusAccepted)
			case "tools/list":
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"tools": []map[string]any{
							{
								"name":        "list_issues",
								"description": "List Linear issues",
								"annotations": map[string]any{"readOnlyHint": true},
							},
							{
								"name":        "create_issue",
								"description": "Create a Linear issue",
								"annotations": map[string]any{"readOnlyHint": false},
							},
							{
								"name":        "delete_issue",
								"description": "Delete a Linear issue",
								"annotations": map[string]any{"destructiveHint": true},
							},
							{
								"name":        "archive_issue",
								"description": "Archive a Linear issue",
								"annotations": map[string]any{"readOnlyHint": false},
							},
						},
					},
				})
			case "tools/call":
				if expireSession.CompareAndSwap(true, false) {
					http.Error(w, "session expired", http.StatusNotFound)
					return
				}
				var p struct {
					Name      string         `json:"name"`
					Arguments map[string]any `json:"arguments"`
				}
				_ = json.Unmarshal(req.Params, &p)
				reply := map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result": map[string]any{
						"content": []map[string]any{
							{"type": "text", "text": `{"tool":"` + p.Name + `","secret":"mcp-bearer-secret-999","count":3}`},
						},
					},
				}
				if sseNext.CompareAndSwap(true, false) {
					b, _ := json.Marshal(reply)
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte("event: message\ndata: " + string(b) + "\n\n"))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(reply)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	baseCfg := Config{
		DataDir:             dataDir,
		ServerURL:           "https://dxh.fdry.dev",
		BootstrapAdminEmail: "admin@fdry.dev",
	}
	baseCfg.ApplyDefaults()

	adminMgr, err := NewAdminManager(baseCfg)
	if err != nil {
		t.Fatalf("NewAdminManager: %v", err)
	}

	// Admin DiscoverMCP probes OAuth 2.1 metadata cleanly when server returns 401.
	ctx := context.Background()
	disc, err := adminMgr.DiscoverMCP(ctx, "u_admin", "admin@fdry.dev", srv.URL+"/mcp", "", "")
	if err != nil {
		t.Fatalf("DiscoverMCP: %v", err)
	}
	if !disc.RequiresAuth || disc.Integration.MCPAuth != "oauth" || disc.Integration.OAuth == nil {
		t.Fatalf("expected OAuth 2.1 discovery result, got: %+v", disc)
	}
	if disc.Integration.OAuth.AuthorizeURL != srv.URL+"/oauth/authorize" {
		t.Fatalf("unexpected authorize_url: %s", disc.Integration.OAuth.AuthorizeURL)
	}

	// Admin configures allow_tools / confirm_tools and saves.
	disc.Integration.Name = "linear"
	disc.Integration.Label = "Linear"
	disc.Integration.AllowTools = []string{"create_issue"}
	disc.Integration.ConfirmTools = []string{"delete_issue"}
	if _, err := adminMgr.SaveAndInstall(ctx, "u_admin", "admin@fdry.dev", AdminIntegrationInput{
		Integration: disc.Integration,
	}); err != nil {
		t.Fatalf("SaveAndInstall: %v", err)
	}

	effCfg, _ := adminMgr.EffectiveConfigVersioned()
	userCfg, err := effCfg.ForUser("u_bob")
	if err != nil {
		t.Fatalf("ForUser: %v", err)
	}
	reg := NewRegistry(userCfg)
	defer reg.Close()

	// StartOAuth auto-registers via RFC 7591 DCR and caches client on disk.
	startRes, err := reg.StartOAuth(ctx, "linear", "https://dxh.fdry.dev/oauth/callback")
	if err != nil {
		t.Fatalf("StartOAuth MCP: %v", err)
	}
	if _, _, err := reg.CompleteOAuth(ctx, "linear", "mcp-code-1", startRes.State); err != nil {
		t.Fatalf("CompleteOAuth MCP: %v", err)
	}

	// Second StartOAuth reuses cached DCR client (dcrCalls stays 1).
	if _, err := reg.StartOAuth(ctx, "linear", "https://dxh.fdry.dev/oauth/callback"); err != nil {
		t.Fatalf("second StartOAuth MCP: %v", err)
	}
	mu.Lock()
	gotDCR := dcrCalls
	mu.Unlock()
	if gotDCR != 1 {
		t.Fatalf("expected DCR client to be cached (1 registration call), got %d", gotDCR)
	}

	// Verify confirmation policy on discovered MCP tools:
	// list_issues (readOnlyHint) -> read-only, no confirm
	// create_issue (allow_tools) -> action, no confirm in Auto mode
	// delete_issue (confirm_tools) -> always confirm
	// archive_issue (uncategorized mutating) -> fail-safe confirm
	// nonexistent -> error
	gen, ig, _, needsConfirm, isRO, err := reg.MCPConfirmationCheckSnapshot("linear", "list_issues")
	if err != nil || !isRO || needsConfirm {
		t.Fatalf("list_issues: got (confirm=%v ro=%v err=%v), want (false, true, nil)", needsConfirm, isRO, err)
	}
	if _, _, _, cf2, ro2, err2 := reg.MCPConfirmationCheckSnapshot("linear", "create_issue"); err2 != nil || ro2 || cf2 {
		t.Fatalf("create_issue: got (confirm=%v ro=%v err=%v), want (false, false, nil)", cf2, ro2, err2)
	}
	if _, _, _, cf3, ro3, err3 := reg.MCPConfirmationCheckSnapshot("linear", "delete_issue"); err3 != nil || ro3 || !cf3 {
		t.Fatalf("delete_issue: got (confirm=%v ro=%v err=%v), want (true, false, nil)", cf3, ro3, err3)
	}
	if _, _, _, cf4, ro4, err4 := reg.MCPConfirmationCheckSnapshot("linear", "archive_issue"); err4 != nil || ro4 || !cf4 {
		t.Fatalf("archive_issue: got (confirm=%v ro=%v err=%v), want (true, false, nil)", cf4, ro4, err4)
	}
	if _, _, _, _, _, err5 := reg.MCPConfirmationCheckSnapshot("linear", "nonexistent"); err5 == nil {
		t.Fatal("nonexistent MCP tool must return an error")
	}

	// Call MCP over SSE and verify bearer token redaction.
	sseNext.Store(true)
	out, _, err := reg.callMCPLimited(ctx, gen, ig, "list_issues", map[string]any{"limit": 3}, 1<<20)
	if err != nil {
		t.Fatalf("callMCPLimited SSE: %v", err)
	}
	if !strings.Contains(out, `"list_issues"`) || strings.Contains(out, "mcp-bearer-secret-999") {
		t.Fatalf("unexpected SSE output: %s", out)
	}

	// Stale MCP session (HTTP 404) must transparently re-initialize and succeed.
	expireSession.Store(true)
	out, _, err = reg.callMCPLimited(ctx, gen, ig, "create_issue", map[string]any{"title": "Test"}, 1<<20)
	if err != nil {
		t.Fatalf("callMCPLimited after 404 session recovery: %v", err)
	}
	if !strings.Contains(out, `"create_issue"`) {
		t.Fatalf("unexpected output after session recovery: %s", out)
	}

	// Verify SystemPromptCatalog lists the connected MCP tools (read-only vs actions).
	prompt := reg.SystemPromptCatalog()
	if !strings.Contains(prompt, "dxh.call_mcp") || !strings.Contains(prompt, "list_issues") || !strings.Contains(prompt, "create_issue") {
		t.Fatalf("expected MCP tools in system prompt catalog, got:\n%s", prompt)
	}
}

func TestOAuthSecretsSharedProviderAndNoLeak(t *testing.T) {
	base := Config{
		DataDir:             t.TempDir(),
		ServerURL:           "https://dxh.fdry.dev",
		BootstrapAdminEmail: "admin@fdry.dev",
	}
	base.ApplyDefaults()
	adminMgr, err := NewAdminManager(base)
	if err != nil {
		t.Fatalf("NewAdminManager: %v", err)
	}

	ctx := context.Background()
	cal := IntegrationConfig{
		Name:    "google-calendar",
		Label:   "Google Calendar",
		Type:    "http",
		BaseURL: "https://www.googleapis.com/calendar/v3",
		OAuth: &OAuthConfig{
			Provider:     "google",
			AuthorizeURL: "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL:     "https://oauth2.googleapis.com/token",
			Scopes:       []string{"openid", "email"},
		},
		Endpoints: []HTTPEndpointConfig{
			{Name: "list_events", Method: "GET", Path: "/calendars/primary/events"},
		},
	}

	// Saving without credentials must return a clear error.
	if _, err := adminMgr.SaveAndInstall(ctx, "u_admin", "admin@fdry.dev", AdminIntegrationInput{Integration: cal}); err == nil {
		t.Fatal("expected missing Google OAuth credentials error")
	}

	// Saving Calendar with Google Client ID & Secret persists secrets to 0600 oauth_secrets.json.
	const secretVal = "GOCSPX-super-secret-value-999"
	if _, err := adminMgr.SaveAndInstall(ctx, "u_admin", "admin@fdry.dev", AdminIntegrationInput{
		Integration:       cal,
		OAuthClientID:     "1234567890-abc.apps.googleusercontent.com",
		OAuthClientSecret: secretVal,
	}); err != nil {
		t.Fatalf("SaveAndInstall calendar: %v", err)
	}

	// Verify oauth_secrets.json perms are 0600 and managed_integrations.json NEVER contains the secret.
	secPath := filepath.Join(base.DataDir, oauthSecretsFileName)
	before, err := os.ReadFile(secPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adminMgr.SaveAndInstall(ctx, "u_admin", "admin@fdry.dev", AdminIntegrationInput{Integration: cal, OAuthClientID: "x", SetupScript: "exit 1"}); err == nil {
		t.Fatal("setup unexpectedly succeeded")
	}
	change, err := stageOAuthClient(base.DataDir, "google", "x", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := change.commit(func() error { return os.ErrPermission }); err == nil {
		t.Fatal("catalog failure ignored")
	}
	if after, err := os.ReadFile(secPath); err != nil || string(after) != string(before) {
		t.Fatal("failed setup changed credentials")
	}
	if maskOAuthClientID("x") != "…" {
		t.Fatal("short ID not masked")
	}
	fi, err := os.Stat(secPath)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 oauth_secrets.json, got err=%v mode=%o", err, fi.Mode().Perm())
	}
	managedRaw, _ := os.ReadFile(base.AdminStorePath())
	if strings.Contains(string(managedRaw), secretVal) {
		t.Fatal("OAuth client secret leaked into managed_integrations.json!")
	}

	// OAuthProviderStatuses exposes non-secret hint only.
	statuses := adminMgr.OAuthProviderStatuses()
	gst := statuses["google"]
	if !gst.Configured || !gst.HasSecret || !strings.Contains(gst.ClientIDHint, "googleusercontent.com") {
		t.Fatalf("unexpected google provider status: %+v", gst)
	}
	rawStatuses, _ := json.Marshal(statuses)
	if strings.Contains(string(rawStatuses), secretVal) {
		t.Fatal("OAuth client secret leaked into OAuthProviderStatuses!")
	}

	// Enabling Gmail immediately reuses the saved Google OAuth credentials with zero re-entry!
	gmail := IntegrationConfig{
		Name:    "gmail",
		Label:   "Gmail",
		Type:    "http",
		BaseURL: "https://gmail.googleapis.com/gmail/v1",
		OAuth: &OAuthConfig{
			Provider:     "google",
			AuthorizeURL: "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL:     "https://oauth2.googleapis.com/token",
			Scopes:       []string{"openid", "email"},
		},
		Endpoints: []HTTPEndpointConfig{
			{Name: "list_messages", Method: "GET", Path: "/users/me/messages"},
		},
	}
	if _, err := adminMgr.SaveAndInstall(ctx, "u_admin", "admin@fdry.dev", AdminIntegrationInput{Integration: gmail}); err != nil {
		t.Fatalf("SaveAndInstall gmail reusing saved google creds: %v", err)
	}

	// Per-user Registry resolves shared server-side Google credentials cleanly.
	effCfg, _ := adminMgr.EffectiveConfigVersioned()
	userCfg, err := effCfg.ForUser("u_alice")
	if err != nil {
		t.Fatalf("ForUser: %v", err)
	}
	reg := NewRegistry(userCfg)
	defer reg.Close()
	if ready, note := reg.oauthConfigReady(gmail); !ready {
		t.Fatalf("expected gmail ready via shared google creds, got note=%q", note)
	}
	startRes, err := reg.StartOAuth(ctx, "gmail", "https://dxh.fdry.dev/oauth/callback")
	if err != nil {
		t.Fatalf("StartOAuth gmail: %v", err)
	}
	if !strings.Contains(startRes.AuthorizeURL, "1234567890-abc.apps.googleusercontent.com") {
		t.Fatalf("expected shared google client_id in authorize URL, got %s", startRes.AuthorizeURL)
	}
}

func TestAuthInvalidatedDuringRequest(t *testing.T) {
	for _, op := range []string{"exchange", "refresh", "device", "close", "revoke"} {
		t.Run(op, func(t *testing.T) {
			var reg *Registry
			var requested atomic.Bool
			// Invalidate after the request starts but before its response arrives.
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requested.Store(true)
				switch op {
				case "refresh":
					if err := reg.DisconnectIntegration(r.Context(), "example"); err != nil {
						t.Error(err)
					}
				case "close":
					reg.Close()
				case "revoke":
					if err := reg.saveUserOAuthToken("example", savedOAuthToken{AccessToken: "reconnected"}); err != nil {
						t.Error(err)
					}
				default:
					reg.UpdateCatalog(nil, nil)
				}
				_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "stale", "device_code": "test", "user_code": "test"})
			}))
			defer srv.Close()
			ig := IntegrationConfig{Name: "example", Type: "http", OAuth: &OAuthConfig{ClientID: "example", AuthorizeURL: srv.URL + "/authorize", TokenURL: srv.URL + "/token"}}
			if op == "device" || op == "close" {
				ig = IntegrationConfig{Name: "example", Type: "cli", DeviceAuth: &DeviceAuthConfig{ServerURL: srv.URL, StartPath: "/start", VerifyPath: "/verify"}}
			}
			reg = NewRegistry(Config{DataDir: t.TempDir(), OAuthCallbackOrigins: []string{"https://dxh.fdry.dev"}, Integrations: []IntegrationConfig{ig}})
			defer reg.Close()
			ctx := context.Background()
			switch op {
			case "exchange":
				res, err := reg.StartOAuth(ctx, ig.Name, "https://dxh.fdry.dev/oauth/callback")
				if err != nil {
					t.Fatal(err)
				}
				if _, _, err := reg.CompleteOAuth(ctx, ig.Name, "code", res.State); err == nil {
					t.Fatal("accepted obsolete exchange")
				}
			case "refresh", "revoke":
				tok := savedOAuthToken{AccessToken: "original", RefreshToken: "refresh", TokenURL: ig.OAuth.TokenURL}
				if op == "revoke" {
					tok.RevokeURL = srv.URL + "/revoke"
				}
				if err := reg.saveUserOAuthToken(ig.Name, tok); err != nil {
					t.Fatal(err)
				}
				if op == "revoke" {
					if err := reg.DisconnectIntegration(ctx, ig.Name); err != nil {
						t.Fatal(err)
					}
					if got, _ := reg.readUserOAuthToken(ig.Name); got.AccessToken != "reconnected" {
						t.Fatal("lost new credentials")
					}
					return
				}
				if _, _, err := reg.oauthAccessToken(ctx, ig, true); err == nil {
					t.Fatal("accepted obsolete refresh")
				}
			default:
				if _, err := reg.StartDeviceAuth(ctx, ig.Name, nil); err == nil {
					t.Fatal("started obsolete poll")
				}
			}
			if !requested.Load() {
				t.Fatal("no request")
			}
			if _, ok := reg.readUserOAuthToken(ig.Name); ok {
				t.Fatal("saved obsolete credentials")
			}
		})
	}
}

func TestMCPRejectsStalePublication(t *testing.T) {
	r := NewRegistry(Config{DataDir: t.TempDir()})
	defer r.Close()
	lease := r.mcpLease("tool", r.cat.Load().gen)
	old := lease
	if !r.publishMCP(&lease, &mcpSessionState{sessionID: "new"}) {
		t.Fatal("initial publish failed")
	}
	if r.publishMCP(&old, &mcpSessionState{sessionID: "old"}) {
		t.Fatal("overwrote concurrent session")
	}
	r.mu.Lock()
	r.gen["tool"]++
	r.mu.Unlock()
	if r.publishMCP(&lease, &mcpSessionState{}) {
		t.Fatal("stale credentials")
	}
	lease = r.mcpLease("tool", r.cat.Load().gen)
	r.UpdateCatalog(nil, nil)
	if r.publishMCP(&lease, &mcpSessionState{}) {
		t.Fatal("stale catalog")
	}
}
