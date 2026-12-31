package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	startPath  = "/api/gateway/auth/email/start"
	magicPath  = "/api/gateway/auth/magic"
	verifyPath = "/api/gateway/auth/email/verify"
	hostsPath  = "/api/gateway/hosts"
	mePath     = "/api/gateway/auth/me"
	alice      = "alice@example.org"
)

type message struct {
	To               []string
	From, HTML, Text string
}
type portal struct {
	*Server
	t     *testing.T
	url   string
	inbox chan message
}

func setup(t *testing.T, c Config) *portal {
	t.Helper()
	p := &portal{t: t, inbox: make(chan message, 40)}
	mail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m message
		if r.Method != "POST" || r.URL.Path != "/emails" || r.Header.Get("Authorization") != "Bearer test-key" || json.NewDecoder(r.Body).Decode(&m) != nil || m.From != "dxh@example.org" {
			t.Error("invalid Resend request")
			w.WriteHeader(400)
			return
		}
		p.inbox <- m
	}))
	t.Cleanup(mail.Close)
	c.ResendAPIKey = "test-key"
	c.ResendBaseURL = mail.URL
	c.ResendFrom = "dxh@example.org"
	c.DBPath = t.TempDir() + "/gateway.db"
	ts := httptest.NewUnstartedServer(nil)
	p.url = "http://" + ts.Listener.Addr().String()
	if c.PublicURL == "" {
		c.PublicURL = p.url
	}
	s, err := NewServer(c)
	if err != nil {
		t.Fatal(err)
	}
	p.Server = s
	ts.Config.Handler = s
	ts.Start()
	t.Cleanup(ts.Close)
	t.Cleanup(s.Close)
	return p
}

func (p *portal) request(path, body string, c *http.Cookie) *httptest.ResponseRecorder {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, p.url+path, strings.NewReader(body))
	r.Header.Set("Origin", p.cfg.PublicURL)
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w
}
func (p *portal) check(path, body string, c *http.Cookie, status int) *httptest.ResponseRecorder {
	p.t.Helper()
	w := p.request(path, body, c)
	if w.Code != status {
		p.t.Fatalf("%s HTTP %d want %d", strings.Split(path, "?")[0], w.Code, status)
	}
	return w
}

func (p *portal) challenge(email string) (string, string) {
	p.t.Helper()
	p.check(startPath, fmt.Sprintf(`{"email":%q}`, email), nil, 200)
	select {
	case m := <-p.inbox:
		code := regexp.MustCompile(`code in DXH: ([0-9]{6})\b`).FindStringSubmatch(m.Text)
		link := regexp.MustCompile(`/api/gateway/auth/magic\?token=[A-Za-z0-9_-]+`).FindString(m.Text)
		if len(m.To) != 1 || m.To[0] != strings.ToLower(email) || len(code) != 2 || link == "" || !strings.Contains(m.HTML, code[1]) || !strings.Contains(m.HTML, `href="`+p.cfg.PublicURL+link+`"`) {
			p.t.Fatal("incorrect mail payload")
		}
		return code[1], link
	case <-time.After(4 * time.Second):
		p.t.Fatal("login email missing")
	}
	return "", ""
}
func verify(email, code string) string { return fmt.Sprintf(`{"email":%q,"code":%q}`, email, code) }
func (p *portal) signIn(email string) *http.Cookie {
	p.t.Helper()
	code, _ := p.challenge(email)
	return p.check(verifyPath, verify(email, code), nil, 200).Result().Cookies()[0]
}

func magicBody(link string) string {
	return fmt.Sprintf(`{"token":%q}`, strings.TrimPrefix(link, magicPath+"?token="))
}

func TestMagicPrefetch(t *testing.T) {
	p := setup(t, Config{})
	if w := p.check(magicPath, "", nil, 303); w.Header().Get("Location") != "/?auth_error=invalid_link" {
		t.Fatal("missing invalid link redirect")
	}
	if w := p.check(magicPath+"?token=a%2Bb%26x%3D1", "", nil, 303); w.Header().Get("Location") != "/?magic=a%2Bb%26x%3D1" {
		t.Fatal("unescaped token")
	}
	code, link := p.challenge(alice)
	for range 2 {
		w := p.check(link, "", nil, 303)
		if w.Header().Get("Location") != "/?magic="+strings.TrimPrefix(link, magicPath+"?token=") || len(w.Result().Cookies()) != 0 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("unsafe magic redirect")
		}
	}
	for _, origin := range []string{"", "https://evil.example.org"} {
		r := httptest.NewRequest("POST", magicPath, strings.NewReader(magicBody(link)))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("unexpected magic POST status %d", w.Code)
		}
	}
	p.check(verifyPath, verify(alice, code), nil, 200)
	p.check(magicPath, magicBody(link), nil, 401)
}

func TestEmailLogin(t *testing.T) {
	p := setup(t, Config{PublicURL: "https://portal.example.org/"})
	code, link := p.challenge("Alice@Example.org")
	var id, codeHash, magicHash string
	if err := p.store.db.QueryRow("SELECT id,code_hash,magic_hash FROM gateway_login_challenges").Scan(&id, &codeHash, &magicHash); err != nil || codeHash != hash(id+code) || magicHash != hash(strings.Split(link, "=")[1]) {
		t.Fatal("invalid challenge hashes", err)
	}
	cookie := p.check(verifyPath, verify(alice, code), nil, 200).Result().Cookies()[0]
	if cookie.Name != "__Host-dxh-gw-session" || !cookie.Secure || !cookie.HttpOnly || cookie.Path != "/" || cookie.Domain != "" || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge != 604800 {
		t.Fatal("insecure cookie")
	}
	p.check(magicPath, magicBody(link), nil, 401)
	p.check(verifyPath, verify(alice, code), nil, 401)
	if !strings.Contains(p.check(mePath, "", cookie, 200).Body.String(), alice) {
		t.Fatal("wrong session")
	}
	code, link = p.challenge(alice)
	p.check(link, "", nil, 303)
	w := p.check(magicPath, magicBody(link), nil, 200)
	if strings.TrimSpace(w.Body.String()) != `{"ok":true}` || len(w.Result().Cookies()) != 1 {
		t.Fatal("magic login")
	}
	p.check(magicPath, magicBody(link), nil, 401)
	p.check(verifyPath, verify(alice, code), nil, 401)
	code, link = p.challenge(alice)
	if _, err := p.store.db.Exec("UPDATE gateway_login_challenges SET expires_at=0"); err != nil {
		t.Fatal(err)
	}
	p.check(verifyPath, verify(alice, code), nil, 401)
	p.check(magicPath, magicBody(link), nil, 401)
	code, link = p.challenge(alice)
	wrong := "123456"
	if wrong == code {
		wrong = "123457"
	}
	for i := 0; i < 5; i++ {
		p.check(verifyPath, verify(alice, wrong), nil, 401)
	}
	p.check(verifyPath, verify(alice, code), nil, 401)
	p.check(magicPath, magicBody(link), nil, 401)
	p.challenge(alice)
	p.check(startPath, `{"email":"ALICE@example.org"}`, nil, 429)
	if _, err := p.store.db.Exec("UPDATE gateway_sessions SET expires_at=0"); err != nil {
		t.Fatal(err)
	}
	p.check(hostsPath, "", cookie, 401)
}

func TestPolicyOriginAndAssets(t *testing.T) {
	for _, bad := range []string{"", "http://gateway.org", "https://gateway.org/path", "https://foo@bar", "https://gateway.org?x=y"} {
		if err := (&Config{PublicURL: bad}).defaults(); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, mode := range []string{"invite", "domain"} {
		p := setup(t, Config{RegistrationMode: mode, AllowedDomains: []string{"example.org"}})
		if mode == "invite" {
			if err := p.store.AddUser(alice, "Alice", true); err != nil {
				t.Fatal(err)
			}
		}
		blocked := p.check(startPath, `{"email":"unknown@other.org"}`, nil, 200)
		allowed := p.check(startPath, `{"email":"alice@example.org"}`, nil, 200)
		if blocked.Body.String() != allowed.Body.String() {
			t.Fatal("enumeration")
		}
		var n int
		if err := p.store.db.QueryRow("SELECT count(*) FROM gateway_login_challenges WHERE email!=?", alice).Scan(&n); err != nil || n != 0 {
			t.Fatal("ineligible login")
		}
		for _, origin := range []string{"", "null", "https://evil.org", p.url + "/x"} {
			r := httptest.NewRequest("POST", startPath, nil)
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
			w := httptest.NewRecorder()
			p.ServeHTTP(w, r)
			if w.Code != 403 {
				t.Fatalf("allowed origin %q", origin)
			}
		}
	}
	p := setup(t, Config{RegistrationMode: "invite"})
	for i := 0; i < 30; i++ {
		p.check(startPath, fmt.Sprintf(`{"email":"test%d@example.org"}`, i), nil, 200)
	}
	p.check(startPath, `{"email":"different@example.org"}`, nil, 429)
	for _, path := range []string{"/", "/oauth/callback", "/sw.js", "/manifest.webmanifest", "/jsqr.min.js", "/icons/icon.svg", "/apple-touch-icon.png", "/healthz", "/api/gateway/config"} {
		w := p.check(path, "", nil, 200)
		if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal(path)
		}
		if path == "/oauth/callback" {
			csp := w.Header().Get("Content-Security-Policy")
			if !strings.Contains(csp, "'sha256-") || !strings.Contains(csp, "frame-ancestors 'none'") || w.Header().Get("Referrer-Policy") != "no-referrer" {
				t.Fatal("invalid oauth callback headers")
			}
		}
		if path == "/" {
			csp := w.Header().Get("Content-Security-Policy")
			if !strings.Contains(w.Body.String(), `<meta name="dxh-gateway" content="1">`) || !strings.Contains(csp, "'sha256-") || !strings.Contains(csp, "frame-ancestors 'none'") || strings.Contains(csp, "ts.net") {
				t.Fatal("invalid gateway PWA")
			}
		}
	}
}

func TestAtomicConsumption(t *testing.T) {
	p := setup(t, Config{})
	info, err := os.Stat(p.cfg.DBPath)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("insecure database", err)
	}
	var mode string
	if err = p.store.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatal(mode, err)
	}
	other, err := OpenStore(p.cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	raw, err := other.EnrollToken(alice, "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	code, link := p.challenge(alice)
	var wg sync.WaitGroup
	wins := make(chan string, 16)
	for i := range 8 {
		wg.Go(func() {
			db := p.store
			if i%2 == 0 {
				db = other
			}
			if _, err := db.join(raw, "host", "v1"); err == nil {
				wins <- "join"
			}
			var w *httptest.ResponseRecorder
			if i%2 == 0 {
				w = p.request(magicPath, magicBody(link), nil)
			} else {
				w = p.request(verifyPath, verify(alice, code), nil)
			}
			if w.Code == 200 {
				wins <- "login"
			}
		})
	}
	wg.Wait()
	close(wins)
	counts := map[string]int{}
	for x := range wins {
		counts[x]++
	}
	if counts["login"] != 1 || counts["join"] != 1 {
		t.Fatal(counts)
	}
}

func TestOriginAndNativeJoin(t *testing.T) {
	for raw, want := range map[string]string{
		"https://Portal.Example.org:443/": "https://portal.example.org",
		"http://localhost:80":             "http://localhost",
		"http://127.0.0.1:8787":           "http://127.0.0.1:8787",
		"https://[::1]:443":               "https://[::1]",
		"https://portal.example.org:80":   "https://portal.example.org:80",
	} {
		c := Config{PublicURL: raw}
		if err := c.defaults(); err != nil || c.PublicURL != want {
			t.Errorf("%s became %s: %v", raw, c.PublicURL, err)
		}
	}
	p := setup(t, Config{PublicURL: "https://portal.example.org:443"})
	raw, err := p.store.EnrollToken(alice, "Laptop", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"token":%q}`, raw)
	for _, origins := range [][]string{{""}, {"http://localhost"}, {"https://portal.example.org", "https://evil.org"}, nil} {
		r := httptest.NewRequest("POST", p.url+hostsPath+"/join", strings.NewReader(body))
		for _, o := range origins {
			r.Header.Add("Origin", o)
		}
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		want := 403
		if origins == nil {
			want = 200
		}
		if w.Code != want {
			t.Fatalf("origins %q: HTTP %d want %d", origins, w.Code, want)
		}
	}
	p.enroll(alice) // Matching browser Origin is accepted as well.
}

func TestHostEndpointLimits(t *testing.T) {
	p := setup(t, Config{})
	for _, tc := range []struct {
		path, body string
		limit      int
	}{
		{hostsPath + "/join", `{"token":"wrong"}`, 20},
		{"/api/host/check", "", 120},
		{"/ws/host", "", 60},
	} {
		for range tc.limit {
			p.check(tc.path, tc.body, nil, 401)
		}
		p.check(tc.path, tc.body, nil, 429)
		r := httptest.NewRequest("GET", tc.path, nil)
		if tc.body != "" {
			r = httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
		}
		r.RemoteAddr = "192.0.2.42:1234"
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Errorf("%s limit spilled across IPs", tc.path)
		}
	}
	for range 30 {
		p.check(startPath, `{"email":"invalid"}`, nil, 200)
	}
	p.check(startPath, `{"email":"invalid"}`, nil, 429)
}

func TestUserSummary(t *testing.T) {
	p := setup(t, Config{})
	if err := p.store.AddUser(alice, "", false); err != nil {
		t.Fatal(err)
	}
	check := func(count int, loggedIn bool) {
		t.Helper()
		users, err := p.store.Users()
		if err != nil || len(users) != 1 || users[0].HostCount != count || (users[0].LastLoginAt > 0) != loggedIn {
			t.Fatalf("users %+v err %v", users, err)
		}
	}
	check(0, false)
	p.signIn(alice)
	check(0, true)
	first := p.enroll(alice)
	p.enroll(alice)
	check(2, true)
	if err := p.store.RevokeHost(first.HostID); err != nil {
		t.Fatal(err)
	}
	check(1, true)
}
