package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/dexianta/dxh/internal/remote"
)

const (
	pwaOrigin    = "https://dexianta.github.io"
	logoutPath   = "/api/gateway/auth/logout"
	exchangePath = "/api/gateway/auth/exchange"
)

func (p *portal) api(method, path, origin, body, bearer string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, p.url+path, strings.NewReader(body))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if method == "OPTIONS" {
		r.Header.Set("Access-Control-Request-Method", "POST")
		r.Header.Set("Access-Control-Request-Headers", "authorization,content-type")
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w
}

func (p *portal) cross(method, path, body, bearer string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
	p.t.Helper()
	w := p.api(method, path, pwaOrigin, body, bearer, cookie)
	h := w.Header()
	if w.Code != status || h.Get("Access-Control-Allow-Origin") != pwaOrigin || h.Get("Vary") != "Origin" ||
		h.Get("Access-Control-Allow-Headers") != "Authorization, Content-Type" || h.Get("Access-Control-Allow-Methods") != "GET, POST, OPTIONS" ||
		h.Get("Access-Control-Max-Age") != "600" || h.Get("Access-Control-Allow-Credentials") != "" || len(h.Values("Set-Cookie")) != 0 {
		p.t.Fatalf("%s %s: got HTTP %d, want %d with credential-free CORS", method, path, w.Code, status)
	}
	return w
}

func checkBearer(t *testing.T, w *httptest.ResponseRecorder, email string) string {
	t.Helper()
	var reply struct {
		OK    bool
		Token string
		User  map[string]string
	}
	if json.Unmarshal(w.Body.Bytes(), &reply) != nil || !reply.OK || reply.Token == "" || len(reply.User) != 5 || reply.User["email"] != email || reply.User["id"] == "" || reply.User["role"] != "user" || reply.User["status"] != "active" {
		t.Fatal("missing token or incorrect user")
	}
	return reply.Token
}

func TestGatewayCORS(t *testing.T) {
	p := setup(t, Config{})
	if w := p.cross("OPTIONS", verifyPath, "", "", nil, 204); w.Body.Len() != 0 {
		t.Fatal("preflight body")
	}
	if w := p.cross("GET", "/api/gateway/config", "", "", nil, 200); !strings.Contains(w.Body.String(), `"public_pwa_enabled":true`) {
		t.Fatal("public PWA not enabled")
	}
	for _, origin := range []string{"https://evil.org", "null", pwaOrigin + ".evil.org", "http://dexianta.github.io", ""} {
		for _, method := range []string{"OPTIONS", "POST"} {
			if w := p.api(method, startPath, origin, "{}", "", nil); w.Code != 403 || w.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("allowed %s %q", method, origin)
			}
		}
	}
	p.cross("OPTIONS", hostsPath+"/join", "", "", nil, 204)
	p.cross("POST", hostsPath+"/join", "{}", "", nil, 403)
	if w := p.api("GET", hostsPath, "https://evil.org", "", "", nil); w.Code != 403 {
		t.Fatal("unknown origin")
	}
	if w := p.api("POST", startPath, p.url, `{"email":"invalid"}`, "", nil); w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("same-origin CORS")
	}
	disabled := setup(t, Config{AllowedOrigins: []string{}})
	if w := disabled.api("OPTIONS", verifyPath, pwaOrigin, "", "", nil); w.Code != 403 {
		t.Fatal("preflight when disabled")
	}
	if w := disabled.request("/api/gateway/config", "", nil); !strings.Contains(w.Body.String(), `"public_pwa_enabled":false`) {
		t.Fatal("incorrect config")
	}
}

func TestCrossOriginSessions(t *testing.T) {
	p := setup(t, Config{})
	cookie := p.signIn("bob@example.org")
	p.cross("POST", startPath, `{"email":"alice@example.org"}`, "", cookie, 200)
	var code string
	select {
	case m := <-p.inbox:
		_, text, _ := strings.Cut(m.Text, "Enter this code in DXH: ")
		code, _, _ = strings.Cut(text, "\n")
	case <-time.After(4 * time.Second):
		t.Fatal("missing OTP")
	}
	bearer := checkBearer(t, p.cross("POST", verifyPath, verify(alice, code), "", cookie, 200), alice)
	host := p.enroll(alice)
	p.cross("GET", hostsPath, "", "", cookie, 401)
	p.cross("GET", hostsPath, "", "invalid", cookie, 401)
	for _, origin := range []string{p.url, ""} {
		if p.api("GET", hostsPath, origin, "", bearer, nil).Code != 401 {
			t.Fatal("Bearer accepted on portal")
		}
		if p.api("GET", hostsPath, origin, "", bearer, cookie).Code != 200 {
			t.Fatal("missing portal cookie auth")
		}
	}
	if w := p.cross("GET", mePath, "", bearer, cookie, 200); !strings.Contains(w.Body.String(), alice) {
		t.Fatal("wrong session")
	}
	if w := p.cross("GET", hostsPath, "", bearer, cookie, 200); !strings.Contains(w.Body.String(), host.HostID) {
		t.Fatal("missing host")
	}
	_, link := p.challenge(alice)
	other := checkBearer(t, p.cross("POST", magicPath, magicBody(link), "", cookie, 200), alice)
	p.cross("POST", logoutPath, "{}", bearer, cookie, 200)
	p.cross("GET", hostsPath, "", bearer, cookie, 401)
	p.cross("GET", hostsPath, "", other, nil, 200)
	p.check(hostsPath, "", cookie, 200)
}

func TestCrossOriginAgent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := setup(t, Config{})
	host := p.enroll(alice)
	other := p.enroll("bob@example.org")
	cookie := p.signIn(alice)
	login := func() string {
		code, _ := p.challenge(alice)
		return checkBearer(t, p.cross("POST", verifyPath, verify(alice, code), "", nil, 200), alice)
	}
	bearer := login()
	dial := func(hostID, typ, raw, want string) *websocket.Conn {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		headers := http.Header{"Origin": {pwaOrigin}, "Cookie": {cookie.String()}, "Authorization": {"Bearer " + bearer}}
		addr := "ws" + strings.TrimPrefix(p.url, "http") + "/ws/gateway/client?host=" + hostID
		conn, _, err := websocket.Dial(ctx, addr, &websocket.DialOptions{HTTPHeader: headers})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.CloseNow() })
		conn.SetReadLimit(remote.MaxHostFrameBytes)
		if err := wsjson.Write(ctx, conn, map[string]string{"type": typ, "token": raw}); err != nil {
			t.Fatal(err)
		}
		var first remote.ClientEnvelope
		if err := wsjson.Read(ctx, conn, &first); err != nil || first.Type != want {
			t.Fatalf("first frame %q want %q: %v", first.Type, want, err)
		}
		switch want {
		case "revoked":
			if _, _, err := conn.Read(ctx); first.Reason == "" || websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("policy close: %v", err)
			}
		case "error":
			if _, _, err := conn.Read(ctx); first.Error != "host offline" || websocket.CloseStatus(err) == -1 {
				t.Fatalf("offline close: %v", err)
			}
		case "authed":
			if first.TunnelID != hostID || first.HostName != "Laptop" || !first.HostOnline || !first.Online {
				t.Fatal("missing host details")
			}
		}
		return conn
	}
	dial(host.HostID, "auth", bearer, "error")
	browserAgent(t, p, host, "alice")
	dial(other.HostID, "auth", bearer, "revoked")
	dial(host.HostID, "auth", "bad", "revoked")
	dial(host.HostID, "ping", bearer, "revoked")
	dial(host.HostID+"&token="+bearer, "auth", "", "revoked")
	expired := login()
	if _, err := p.store.db.Exec("UPDATE gateway_sessions SET expires_at=0 WHERE token_hash=?", hash(expired)); err != nil {
		t.Fatal(err)
	}
	dial(host.HostID, "auth", expired, "revoked")
	c := dial(host.HostID, "auth", bearer, "authed")
	readType(t, c, "state_sync")
	if err := wsjson.Write(t.Context(), c, remote.ClientEnvelope{Type: "ping"}); err != nil {
		t.Fatal(err)
	}
	readType(t, c, "pong")
	p.cross("POST", logoutPath, "{}", bearer, cookie, 200)
	revoked(t, c)
	dial(host.HostID, "auth", bearer, "revoked")
	p.check(hostsPath, "", cookie, 200)
}

func TestCrossOriginLimits(t *testing.T) {
	p := setup(t, Config{})
	if cap(p.pendingAuth) != 64 {
		t.Fatal("unexpected pending auth capacity")
	}
	for range 64 {
		p.pendingAuth <- struct{}{}
	}
	for range 60 {
		p.cross("POST", exchangePath, `{"code":"gwcode_invalid"}`, "", nil, 401)
		if p.api("GET", "/ws/gateway/client", pwaOrigin, "", "", nil).Code != 503 {
			t.Fatal("pending upgrade limit")
		}
	}
	p.cross("POST", exchangePath, "{}", "", nil, 429)
	if p.api("GET", "/ws/gateway/client", pwaOrigin, "", "", nil).Code != 429 {
		t.Fatal("ws-auth rate limit")
	}
}
