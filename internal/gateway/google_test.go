package gateway

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func fakeGoogle(t *testing.T) (Config, *atomic.Int32) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	var fetches atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		w.Header().Set("Cache-Control", "public, max-age=3600")
		jsonResponse(w, map[string]any{"keys": []any{map[string]string{"kid": "k", "kty": "RSA", "alg": "RS256", "n": enc(key.N.Bytes()), "e": "AQAB"}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.FormValue("code"), ".")
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if len(parts) != 3 || enc(sum[:]) != parts[1] || len(r.FormValue("code_verifier")) != 43 || r.FormValue("client_secret") != "secret" || r.FormValue("client_id") != "client" || r.FormValue("grant_type") != "authorization_code" || !strings.HasSuffix(r.FormValue("redirect_uri"), callbackPath) {
			t.Error("bad code exchange")
			reject(w, 400)
			return
		}
		claims := map[string]any{"iss": "https://accounts.google.com", "aud": "client", "sub": "subject", "nonce": parts[0], "email_verified": true, "email": alice, "name": "Alice", "exp": now() + 60, "nbf": now() - 1}
		alg := "RS256"
		switch parts[2] {
		case "bare":
			claims["iss"] = "accounts.google.com"
		case "skew":
			claims["nbf"] = now() + 30
		case "exchange":
			http.Error(w, "private details", 400)
			return
		case "nonce", "iss", "aud":
			claims[parts[2]] = "unexpected"
		case "unverified":
			claims["email_verified"] = false
		case "expired":
			claims["exp"] = now() - 1
		case "future":
			claims["nbf"] = now() + 100
		case "algorithm":
			alg = "none"
		case "takeover":
			claims["sub"] = "different"
		case "rebind":
			claims["email"] = "other@example.org"
		}
		header, _ := json.Marshal(map[string]string{"alg": alg, "kid": "k"})
		payload, _ := json.Marshal(claims)
		raw := enc(header) + "." + enc(payload)
		digest := sha256.Sum256([]byte(raw))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			t.Error(err)
			return
		}
		if parts[2] == "signature" {
			sig[0] ^= 1
		}
		jsonResponse(w, map[string]string{"id_token": raw + "." + enc(sig)})
	})
	fake := httptest.NewServer(mux)
	t.Cleanup(fake.Close)
	return Config{GoogleClientID: "client", GoogleClientSecret: "secret", GoogleTokenURL: fake.URL + "/token", GoogleJWKSURL: fake.URL + "/jwks", GoogleAuthURL: fake.URL + "/auth"}, &fetches
}

func TestGoogle(t *testing.T) {
	cfg, fetches := fakeGoogle(t)
	p := setup(t, cfg)
	if err := p.store.AddUser(alice, "", false); err != nil {
		t.Fatal(err)
	}
	const failed = "/?auth_error=signin_failed"
	const denied = "/?auth_error=not_authorized"
	for _, test := range []struct{ kind, location string }{
		{"state", failed}, {"nonce", failed}, {"iss", failed}, {"aud", failed}, {"signature", failed}, {"algorithm", failed},
		{"unverified", failed}, {"expired", failed}, {"future", failed}, {"exchange", failed}, {"error", failed}, {"cancel", "/?auth_error=access_denied"},
		{"valid", "/"}, {"bare", "/"}, {"skew", "/"}, {"takeover", denied}, {"rebind", denied},
	} {
		t.Run(test.kind, func(t *testing.T) {
			w := p.request("/api/gateway/auth/google/start", "", nil)
			location, err := url.Parse(w.Header().Get("Location"))
			if err != nil {
				t.Fatal(err)
			}
			q := location.Query()
			if location.Path != "/auth" || q.Get("code_challenge_method") != "S256" || q.Get("redirect_uri") != p.url+callbackPath || q.Get("nonce") == "" || q.Get("state") == "" {
				t.Fatal("invalid OIDC request")
			}
			c := w.Result().Cookies()[0]
			if c.MaxAge != 300 || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Fatal("bad state cookie")
			}
			state := q.Get("state")
			if test.kind == "state" {
				state = "bad"
			}
			path := callbackPath + "?state=" + state + "&code=" + q.Get("nonce") + "." + q.Get("code_challenge") + "." + test.kind
			if test.kind == "cancel" {
				path = callbackPath + "?state=" + state + "&error=access_denied&error_description=private"
			}
			if test.kind == "error" {
				path += "&error=server_error&error_description=private"
			}
			w = p.request(path, "", c)
			if w.Code != 303 || w.Header().Get("Location") != test.location || strings.Contains(w.Body.String(), "private") {
				t.Fatalf("got %d %q, want redirect to %q", w.Code, w.Header().Get("Location"), test.location)
			}
			if replay := p.request(path, "", c); replay.Code != 303 || replay.Header().Get("Location") != failed {
				t.Fatal("callback replay")
			}
			var session *http.Cookie
			for _, cookie := range w.Result().Cookies() {
				if cookie.Name == "dxh-gw-session" {
					session = cookie
				}
			}
			if (session != nil) != (test.location == "/") {
				t.Fatal("unexpected session issuance")
			}
			if session != nil && !strings.Contains(p.request(mePath, "", session).Body.String(), alice) {
				t.Fatal("wrong user")
			}
		})
	}
	if fetches.Load() != 1 {
		t.Fatal("JWKS cache missed")
	}
	var sub string
	if err := p.store.db.QueryRow("SELECT google_sub FROM gateway_users WHERE email=?", alice).Scan(&sub); err != nil || sub != "subject" {
		t.Fatal("subject binding failed")
	}
}

func TestGoogleReturnTo(t *testing.T) {
	p := setup(t, Config{GoogleClientID: "app", GoogleClientSecret: "secret"})
	const start = "/api/gateway/auth/google/start?return_to="
	for _, target := range []string{
		"https://evil.org/", "https://dexianta.github.io.evil.org/dxh/", "https://dexianta.github.io@evil.org/", "https://user@dexianta.github.io/", "//dexianta.github.io/dxh/", "/local",
		"http://dexianta.github.io/dxh/", pwaOrigin + ":8443/", pwaOrigin + "?next=evil", pwaOrigin + "?", pwaOrigin + "#foo", pwaOrigin + "#",
		pwaOrigin + "/./dxh", pwaOrigin + "/dxh/%2e", pwaOrigin + "/invalid path",
		pwaOrigin + "/dxh/../admin", pwaOrigin + "//evil.org", pwaOrigin + "/%2e%2e/evil", pwaOrigin + "/%2fevil.org", pwaOrigin + "/%5cevil.org", pwaOrigin + "/%252e%252e/evil", pwaOrigin + "/\\evil.org",
	} {
		w := p.request(start+url.QueryEscape(target), "", nil)
		if w.Code != 400 || w.Header().Get("Location") != "" || len(w.Result().Cookies()) != 0 {
			t.Errorf("accepted return_to %q", target)
		}
	}
	p.check(start+"%zz", "", nil, 400)
	p.check(start+url.QueryEscape(pwaOrigin)+"&return_to=https://evil.org", "", nil, 400)
}

func TestGoogleExchange(t *testing.T) {
	cfg, _ := fakeGoogle(t)
	const other = "https://other.example.org"
	cfg.AllowedOrigins = []string{pwaOrigin, other}
	p := setup(t, cfg)
	flow := func(kind, wantError string) string {
		t.Helper()
		w := p.check("/api/gateway/auth/google/start?return_to="+url.QueryEscape("https://Dexianta.github.io:443/dxh/"), "", nil, 302)
		location, err := url.Parse(w.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		q := location.Query()
		c := w.Result().Cookies()[0]
		params := url.Values{"state": {q.Get("state")}, "return_to": {"https://evil.org"}, "code": {q.Get("nonce") + "." + q.Get("code_challenge") + "." + kind}}
		if kind == "cancel" {
			params.Set("error", "access_denied")
		}
		if kind == "state" {
			params.Set("state", "bad")
		}
		callback := callbackPath + "?" + params.Encode()
		w = p.check(callback, "", c, 303)
		for _, cookie := range w.Result().Cookies() {
			if cookie.Name != "dxh-gw-oauth" || cookie.MaxAge >= 0 {
				t.Fatal("unexpected session cookie")
			}
		}
		if replay := p.check(callback, "", c, 303); replay.Header().Get("Location") != "/?auth_error=signin_failed" {
			t.Fatal("replayed OAuth state")
		}
		target := w.Header().Get("Location")
		prefix := pwaOrigin + "/dxh/#gw_gateway=" + url.QueryEscape(p.url)
		if wantError != "" {
			if target != prefix+"&gw_error="+wantError {
				t.Errorf("unexpected error redirect %q", target)
			}
			return ""
		}
		raw, ok := strings.CutPrefix(target, prefix+"&gw_code=")
		if !ok || !strings.HasPrefix(raw, "gwcode_") || strings.ContainsAny(raw, "?&#") {
			t.Fatal("invalid fragment redirect")
		}
		var origin string
		var ttl int
		if err := p.store.db.QueryRow("SELECT return_origin,expires_at-created_at FROM gateway_exchange_codes WHERE code_hash=? AND used_at IS NULL", hash(raw)).Scan(&origin, &ttl); err != nil || origin != pwaOrigin || ttl != 60 {
			t.Fatal("code binding", origin, ttl, err)
		}
		return fmt.Sprintf(`{"code":%q}`, raw)
	}
	flow("cancel", "access_denied")
	flow("state", "signin_failed")
	flow("nonce", "signin_failed")
	body := flow("valid", "")
	flow("takeover", "not_authorized")
	p.check(exchangePath, body, nil, 403)
	if w := p.api("POST", exchangePath, other, body, "", nil); w.Code != 401 || w.Header().Get("Access-Control-Allow-Origin") != other {
		t.Fatal("wrong origin accepted")
	}
	var n int
	if err := p.store.db.QueryRow("SELECT count(*) FROM gateway_sessions").Scan(&n); err != nil || n != 0 {
		t.Fatal("session before exchange")
	}
	raw := checkBearer(t, p.cross("POST", exchangePath, body, "", nil, 200), alice)
	if w := p.cross("GET", mePath, "", raw, nil, 200); !strings.Contains(w.Body.String(), `"name":"Alice"`) {
		t.Fatal("missing user")
	}
	p.cross("POST", exchangePath, body, "", nil, 401)
	body = flow("valid", "")
	if _, err := p.store.db.Exec("UPDATE gateway_exchange_codes SET expires_at=? WHERE used_at IS NULL", now()); err != nil {
		t.Fatal(err)
	}
	p.cross("POST", exchangePath, body, "", nil, 401)
	body = flow("valid", "")
	var wg sync.WaitGroup
	statuses := make(chan int, 8)
	for range 8 {
		wg.Go(func() { statuses <- p.api("POST", exchangePath, pwaOrigin, body, "", nil).Code })
	}
	wg.Wait()
	close(statuses)
	wins := 0
	for status := range statuses {
		switch status {
		case 200:
			wins++
		case 401:
		default:
			t.Fatalf("unexpected status %d", status)
		}
	}
	if wins != 1 {
		t.Fatalf("redeemed %d times", wins)
	}
	body = flow("valid", "")
	if err := p.store.ChangeUser(alice, "disable"); err != nil {
		t.Fatal(err)
	}
	p.cross("POST", exchangePath, body, "", nil, 401)
}

func TestGoogleGSITokenLogin(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, map[string]any{"keys": []any{map[string]string{"kid": "k1", "kty": "RSA", "alg": "RS256", "n": enc(key.N.Bytes()), "e": "AQAB"}}})
	}))
	defer jwks.Close()

	sign := func(claims map[string]any) string {
		h, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1"})
		p, _ := json.Marshal(claims)
		raw := enc(h) + "." + enc(p)
		sum := sha256.Sum256([]byte(raw))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		return raw + "." + enc(sig)
	}

	p := setup(t, Config{
		RegistrationMode: "domain",
		AllowedDomains:   []string{"example.org"},
		AllowedOrigins:   []string{pwaOrigin},
		GoogleClientID:   "gsi-client-only",
		GoogleJWKSURL:    jwks.URL,
	})

	// /api/gateway/config advertises GIS mode + client ID, and / returns GIS-safe CSP + COOP.
	cfgRes := p.check("/api/gateway/config", "", nil, 200)
	if !strings.Contains(cfgRes.Body.String(), `"google_mode":"gsi"`) || !strings.Contains(cfgRes.Body.String(), `"google_client_id":"gsi-client-only"`) {
		t.Fatalf("expected GIS config fields, got %s", cfgRes.Body.String())
	}
	home := p.check("/", "", nil, 200)
	if !strings.Contains(home.Header().Get("Content-Security-Policy"), "https://accounts.google.com/gsi/client") {
		t.Fatalf("missing GSI CSP on home page: %s", home.Header().Get("Content-Security-Policy"))
	}
	if home.Header().Get("Cross-Origin-Opener-Policy") != "same-origin-allow-popups" {
		t.Fatalf("missing COOP header: %q", home.Header().Get("Cross-Origin-Opener-Policy"))
	}
	// Secret-based OAuth redirect flow must be disabled in client-ID-only mode.
	p.check("/api/gateway/auth/google/start", "", nil, 404)

	fetchNonce := func(origin string) string {
		var w *httptest.ResponseRecorder
		if origin == "" {
			w = p.check("/api/gateway/auth/google/nonce", `{}`, nil, 200)
		} else {
			w = p.cross("POST", "/api/gateway/auth/google/nonce", `{}`, "", nil, 200)
		}
		var out struct{ Nonce string }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Nonce == "" {
			t.Fatalf("missing nonce: %s", w.Body.String())
		}
		return out.Nonce
	}

	// Valid same-origin GIS login (with Workspace hd + fresh single-use nonce) sets session cookie.
	n1 := fetchNonce("")
	goodTok := sign(map[string]any{
		"iss": "https://accounts.google.com", "aud": "gsi-client-only", "sub": "sub-alice",
		"nonce": n1, "hd": "example.org",
		"email_verified": true, "email": alice, "name": "Alice", "exp": now() + 60, "nbf": now() - 1,
	})
	w := p.check("/api/gateway/auth/google/token", fmt.Sprintf(`{"credential":%q}`, goodTok), nil, 200)
	var sessCookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "dxh-gw-session" {
			sessCookie = c
		}
	}
	if sessCookie == nil || !strings.Contains(p.request(mePath, "", sessCookie).Body.String(), alice) {
		t.Fatalf("same-origin GIS login failed: body=%s", w.Body.String())
	}
	// Replay of the exact same GIS ID token MUST be rejected (single-use nonce consumed).
	p.check("/api/gateway/auth/google/token", fmt.Sprintf(`{"credential":%q}`, goodTok), nil, 401)

	// Missing Workspace `hd` claim in domain mode MUST be rejected (even with matching email suffix).
	nNoHD := fetchNonce("")
	noHDTok := sign(map[string]any{
		"iss": "https://accounts.google.com", "aud": "gsi-client-only", "sub": "sub-alice",
		"nonce": nNoHD,
		"email_verified": true, "email": alice, "name": "Alice", "exp": now() + 60, "nbf": now() - 1,
	})
	p.check("/api/gateway/auth/google/token", fmt.Sprintf(`{"credential":%q}`, noHDTok), nil, 401)

	// Cross-origin distributed PWA GIS login with origin-bound nonce returns bearer token.
	nCross := fetchNonce(pwaOrigin)
	crossTok := sign(map[string]any{
		"iss": "https://accounts.google.com", "aud": "gsi-client-only", "sub": "sub-alice",
		"nonce": nCross, "hd": "example.org",
		"email_verified": true, "email": alice, "name": "Alice", "exp": now() + 60, "nbf": now() - 1,
	})
	raw := checkBearer(t, p.cross("POST", "/api/gateway/auth/google/token", fmt.Sprintf(`{"credential":%q}`, crossTok), "", nil, 200), alice)
	if w := p.cross("GET", mePath, "", raw, nil, 200); !strings.Contains(w.Body.String(), alice) {
		t.Fatalf("cross-origin GIS login failed: %s", w.Body.String())
	}

	// Wrong domain (and wrong hd) -> 401.
	nOut := fetchNonce("")
	outsideTok := sign(map[string]any{
		"iss": "https://accounts.google.com", "aud": "gsi-client-only", "sub": "sub-outsider",
		"nonce": nOut, "hd": "gmail.com",
		"email_verified": true, "email": "outsider@gmail.com", "name": "Outsider", "exp": now() + 60, "nbf": now() - 1,
	})
	p.check("/api/gateway/auth/google/token", fmt.Sprintf(`{"credential":%q}`, outsideTok), nil, 401)

	// Wrong audience -> 401.
	nAud := fetchNonce("")
	badAudTok := sign(map[string]any{
		"iss": "https://accounts.google.com", "aud": "other-client", "sub": "sub-alice",
		"nonce": nAud, "hd": "example.org",
		"email_verified": true, "email": alice, "name": "Alice", "exp": now() + 60, "nbf": now() - 1,
	})
	p.check("/api/gateway/auth/google/token", fmt.Sprintf(`{"credential":%q}`, badAudTok), nil, 401)

	// When a client secret IS configured, GIS endpoints must return 404.
	pSecret := setup(t, Config{GoogleClientID: "oauth-client", GoogleClientSecret: "secret"})
	pSecret.check("/api/gateway/auth/google/nonce", `{}`, nil, 404)
	pSecret.check("/api/gateway/auth/google/token", fmt.Sprintf(`{"credential":%q}`, goodTok), nil, 404)
}
