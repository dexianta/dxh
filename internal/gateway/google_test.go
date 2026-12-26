package gateway

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGoogle(t *testing.T) {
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
	defer fake.Close()
	p := setup(t, Config{GoogleClientID: "client", GoogleClientSecret: "secret", GoogleTokenURL: fake.URL + "/token", GoogleJWKSURL: fake.URL + "/jwks", GoogleAuthURL: fake.URL + "/auth"})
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
	if err = p.store.db.QueryRow("SELECT google_sub FROM gateway_users WHERE email=?", alice).Scan(&sub); err != nil || sub != "subject" {
		t.Fatal("subject binding failed")
	}
}
