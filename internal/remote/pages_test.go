package remote

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPagesPhoneAPI(t *testing.T) {
	token := strings.Repeat("x", 43)
	s := NewServer(ServerConfig{WorkspaceAuth: map[string]string{"host": token}})
	defer s.Close()
	request := func(method, path, origin, preflight, auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"hosts":[]}`))
		r.Header.Set("Origin", origin)
		if preflight != "" {
			r.Header.Set("Access-Control-Request-Method", preflight)
		}
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct{ path, method, headers string }{
		{"/api/workspace", "GET", "Authorization, If-None-Match"},
		{"/api/hosts/status", "POST", "Content-Type"},
	} {
		w := request("OPTIONS", tc.path, pagesOrigin, tc.method, "")
		h := w.Header()
		if w.Code != http.StatusNoContent || h.Get("Access-Control-Allow-Origin") != pagesOrigin ||
			h.Get("Access-Control-Allow-Methods") != tc.method || h.Get("Access-Control-Allow-Headers") != tc.headers ||
			h.Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("preflight %s: %d %v", tc.path, w.Code, h)
		}
		w = request(tc.method, tc.path, pagesOrigin, "", token)
		if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != pagesOrigin ||
			w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatalf("phone response %s: %d %v", tc.path, w.Code, w.Header())
		}
		if tc.method == "GET" && (w.Header().Get("ETag") == "" || w.Header().Get("Access-Control-Expose-Headers") != "ETag") {
			t.Fatal("phone cannot read the workspace revision")
		}
		for _, other := range []string{"http://dexianta.github.io", pagesOrigin + ".invalid", "null"} {
			if request("OPTIONS", tc.path, other, tc.method, "").Code != 403 ||
				request(tc.method, tc.path, other, "", token).Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("unexpected access from %s", other)
			}
		}
		if request("OPTIONS", tc.path, pagesOrigin, "DELETE", "").Code != 403 {
			t.Fatal("wrong preflight method accepted")
		}
	}
	w := request("GET", "/api/workspace", pagesOrigin, "", "")
	if w.Code != 401 || w.Header().Get("Access-Control-Allow-Origin") != pagesOrigin {
		t.Fatal("Pages must receive a readable 401 on invalid pairing")
	}
	if request("GET", "/api/host/check", pagesOrigin, "", "").Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("Pages must not have CORS access to host endpoints")
	}
}

func TestPagesDirectOrigin(t *testing.T) {
	patterns := (&Agent{}).directAllowedOriginPatterns("device.test", 443)
	if !directOriginAllowed(pagesOrigin, patterns) || !directOriginAllowed("https://device.test", patterns) ||
		directOriginAllowed("http://dexianta.github.io", patterns) || directOriginAllowed(pagesOrigin+".invalid", patterns) {
		t.Fatal("wrong direct origin policy")
	}
}

func TestRelayServerDoesNotServePWA(t *testing.T) {
	s := NewServer(ServerConfig{})
	defer s.Close()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	// All PWA asset endpoints return 404 on a relay server so phones load the PWA from GitHub Pages.
	for _, path := range []string{
		"/manifest.webmanifest",
		"/sw.js",
		"/jsqr.min.js",
		"/apple-touch-icon.png",
		"/icons/icon.svg",
		"/icons/icon-192.png",
		"/icons/icon-512.png",
		"/icons/icon-maskable-512.png",
	} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s on relay: status=%d, want 404", path, resp.StatusCode)
		}
	}

	// Root and /r/{id} return a script-free notice directing users to GitHub Pages.
	for _, path := range []string{"/", "/r/demo-tunnel"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		body := string(raw)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: status=%d, want 200", path, resp.StatusCode)
		}
		if !strings.Contains(body, pagesAppURL) {
			t.Fatalf("GET %s missing GitHub Pages link %q", path, pagesAppURL)
		}
		for _, forbidden := range []string{"<script", "manifest.webmanifest", "serviceWorker", "dxh_remote_hosts"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("GET %s on relay must not serve PWA content (%q)", path, forbidden)
			}
		}
		if got := resp.Header.Get("Content-Security-Policy"); !strings.Contains(got, "default-src 'none'") {
			t.Fatalf("GET %s missing strict CSP, got %q", path, got)
		}
	}

	// Relay health check remains active.
	hResp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	hResp.Body.Close()
	if hResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz: status=%d, want 200", hResp.StatusCode)
	}
}
