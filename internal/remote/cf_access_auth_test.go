package remote

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func signTestCFJWT(t *testing.T, priv *rsa.PrivateKey, kid, alg string, claims map[string]any) string {
	t.Helper()
	hdrBytes, err := json.Marshal(map[string]any{"alg": alg, "kid": kid, "typ": "JWT"})
	if err != nil {
		t.Fatal(err)
	}
	payBytes, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	h := base64.RawURLEncoding.EncodeToString(hdrBytes)
	p := base64.RawURLEncoding.EncodeToString(payBytes)
	signing := h + "." + p
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func startTestJWKSServer(t *testing.T, kid string, pub *rsa.PublicKey) *httptest.Server {
	t.Helper()
	nB64 := base64.RawURLEncoding.EncodeToString(pub.N.Bytes())
	eB64 := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes())
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{
				{"kid": kid, "kty": "RSA", "alg": "RS256", "use": "sig", "n": nB64, "e": eB64},
			},
		})
	}))
}

func TestCFAccessBrowserLoginEndToEndAndSecurity(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	otherPriv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	const (
		teamDomain = "causalfoundry.cloudflareaccess.com"
		audTag     = "test-aud-tag-123456"
		kid        = "cf-key-1"
	)
	jwksSrv := startTestJWKSServer(t, kid, &priv.PublicKey)
	defer jwksSrv.Close()

	acctPath := filepath.Join(t.TempDir(), "accounts.json")
	cfCfg := &CFAccessConfig{
		TeamDomain:   teamDomain,
		Audience:     audTag,
		AccountsFile: acctPath,
		AllowedRules: ParseAllowedAuthRules("@causalfoundry.ai, dxe.tang@gmail.com"),
		CertsURL:     jwksSrv.URL,
	}

	srv := NewServer(ServerConfig{CFAccess: cfCfg})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx := context.Background()

	// 1. Probe without a token detects browser_login=true cleanly.
	probeRes, err := ProbeServer(ctx, ts.URL, "", true)
	if err != nil {
		t.Fatalf("ProbeServer without token failed: %v", err)
	}
	if !probeRes.AuthRequired || !probeRes.BrowserLogin {
		t.Fatalf("expected AuthRequired=true BrowserLogin=true, got %+v", probeRes)
	}

	// 2. Start device login and confirm pending poll.
	sess, err := StartBrowserLogin(ctx, ts.URL, true)
	if err != nil {
		t.Fatalf("StartBrowserLogin: %v", err)
	}
	if sess.DeviceCode == "" || sess.UserCode == "" || !strings.Contains(sess.VerifyURL, sess.UserCode) {
		t.Fatalf("unexpected login session: %+v", sess)
	}
	poll1, err := PollBrowserLogin(ctx, ts.URL, sess.DeviceCode, true)
	if err != nil || poll1.Status != "pending" {
		t.Fatalf("expected pending poll, got %+v err=%v", poll1, err)
	}

	makeJWT := func(signer *rsa.PrivateKey, alg, email, aud string, exp time.Time) string {
		return signTestCFJWT(t, signer, kid, alg, map[string]any{
			"iss":   "https://" + teamDomain,
			"aud":   []string{aud},
			"email": email,
			"exp":   exp.Unix(),
		})
	}

	// 3. Reject missing JWT, forged JWT, wrong audience, expired JWT, and disallowed email.
	badCases := []struct {
		name       string
		jwt        string
		wantStatus int
	}{
		{"missing JWT", "", http.StatusUnauthorized},
		{"forged signature", makeJWT(otherPriv, "RS256", "dexian@causalfoundry.ai", audTag, time.Now().Add(time.Hour)), http.StatusUnauthorized},
		{"alg none", makeJWT(priv, "none", "dexian@causalfoundry.ai", audTag, time.Now().Add(time.Hour)), http.StatusUnauthorized},
		{"wrong audience", makeJWT(priv, "RS256", "dexian@causalfoundry.ai", "other-aud", time.Now().Add(time.Hour)), http.StatusUnauthorized},
		{"expired JWT", makeJWT(priv, "RS256", "dexian@causalfoundry.ai", audTag, time.Now().Add(-5*time.Minute)), http.StatusUnauthorized},
		{"disallowed domain suffix", makeJWT(priv, "RS256", "attacker@evilcausalfoundry.ai", audTag, time.Now().Add(time.Hour)), http.StatusForbidden},
		{"disallowed email", makeJWT(priv, "RS256", "stranger@gmail.com", audTag, time.Now().Add(time.Hour)), http.StatusForbidden},
	}
	for _, tc := range badCases {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/auth/login?code="+sess.UserCode, nil)
		if tc.jwt != "" {
			req.Header.Set("Cf-Access-Jwt-Assertion", tc.jwt)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: GET failed: %v", tc.name, err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.wantStatus {
			t.Fatalf("%s: got HTTP %d, want %d", tc.name, resp.StatusCode, tc.wantStatus)
		}
	}

	// 4. Valid allowed user gets confirmation form with CSRF token.
	validJWT := makeJWT(priv, "RS256", "Dexian@CausalFoundry.ai", audTag, time.Now().Add(time.Hour))
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/auth/login?code="+sess.UserCode, nil)
	req.Header.Set("Cf-Access-Jwt-Assertion", validJWT)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid GET /auth/login failed: HTTP %d body=%s", resp.StatusCode, string(bodyBytes))
	}
	csrfMatch := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindSubmatch(bodyBytes)
	if len(csrfMatch) < 2 {
		t.Fatalf("expected CSRF hidden input in login confirmation page:\n%s", string(bodyBytes))
	}
	csrf := string(csrfMatch[1])

	// Wrong CSRF must be rejected.
	badForm := url.Values{"code": {sess.UserCode}, "csrf": {"wrong-csrf"}}
	badPost, _ := http.NewRequest(http.MethodPost, ts.URL+"/auth/login", strings.NewReader(badForm.Encode()))
	badPost.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	badPost.Header.Set("Cf-Access-Jwt-Assertion", validJWT)
	badResp, err := http.DefaultClient.Do(badPost)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad CSRF, got %d", badResp.StatusCode)
	}

	// 5. Valid POST approves device, persists accounts.json (0600), and hot-registers workspace auth.
	form := url.Values{"code": {sess.UserCode}, "csrf": {csrf}}
	postReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/auth/login", strings.NewReader(form.Encode()))
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postReq.Header.Set("Cf-Access-Jwt-Assertion", validJWT)
	postResp, err := http.DefaultClient.Do(postReq)
	if err != nil {
		t.Fatal(err)
	}
	postResp.Body.Close()
	if postResp.StatusCode != http.StatusOK {
		t.Fatalf("valid POST /auth/login failed: HTTP %d", postResp.StatusCode)
	}

	info, err := os.Stat(acctPath)
	if err != nil {
		t.Fatalf("expected accounts.json persisted: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected accounts.json mode 0600, got %o", perm)
	}

	// 6. Poll receives workspace key once, then expires (one-time delivery).
	approved, err := PollBrowserLogin(ctx, ts.URL, sess.DeviceCode, true)
	if err != nil || approved.Status != "approved" || approved.Email != "dexian@causalfoundry.ai" || !IsWorkspaceKey(approved.WorkspaceKey) {
		t.Fatalf("expected approved login with dxw1_ key, got %+v err=%v", approved, err)
	}
	replay, err := PollBrowserLogin(ctx, ts.URL, sess.DeviceCode, true)
	if err != nil || replay.Status != "expired" {
		t.Fatalf("expected second poll to return expired (one-time delivery), got %+v err=%v", replay, err)
	}

	// 7. Returned workspace key works immediately against the running relay (hot-reloaded!).
	authedProbe, err := ProbeServer(ctx, ts.URL, approved.WorkspaceKey, true)
	if err != nil || !authedProbe.AuthRequired {
		t.Fatalf("expected newly provisioned workspace key accepted without restart, got %+v err=%v", authedProbe, err)
	}

	// 8. A second machine signing in as the same email gets the EXACT SAME workspace key (even across server restart!).
	srv2 := NewServer(ServerConfig{CFAccess: cfCfg})
	defer srv2.Close()
	ts2 := httptest.NewServer(srv2.Handler())
	defer ts2.Close()

	// Previously saved key already works on restarted server immediately.
	if _, err := ProbeServer(ctx, ts2.URL, approved.WorkspaceKey, true); err != nil {
		t.Fatalf("expected persisted account key to work after server restart: %v", err)
	}

	sess2, err := StartBrowserLogin(ctx, ts2.URL, true)
	if err != nil {
		t.Fatal(err)
	}
	get2, _ := http.NewRequest(http.MethodGet, ts2.URL+"/auth/login?code="+sess2.UserCode, nil)
	get2.Header.Set("Cf-Access-Jwt-Assertion", validJWT)
	r2, err := http.DefaultClient.Do(get2)
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := io.ReadAll(r2.Body)
	r2.Body.Close()
	csrf2 := string(regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindSubmatch(b2)[1])
	p2Req, _ := http.NewRequest(http.MethodPost, ts2.URL+"/auth/login", strings.NewReader(url.Values{"code": {sess2.UserCode}, "csrf": {csrf2}}.Encode()))
	p2Req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	p2Req.Header.Set("Cf-Access-Jwt-Assertion", validJWT)
	p2Resp, err := http.DefaultClient.Do(p2Req)
	if err != nil {
		t.Fatal(err)
	}
	p2Resp.Body.Close()

	approved2, err := PollBrowserLogin(ctx, ts2.URL, sess2.DeviceCode, true)
	if err != nil || approved2.WorkspaceKey != approved.WorkspaceKey {
		t.Fatalf("expected second login for same email to return identical workspace key (%q vs %q, err=%v)", approved2.WorkspaceKey, approved.WorkspaceKey, err)
	}
}
