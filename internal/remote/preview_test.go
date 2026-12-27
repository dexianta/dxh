package remote

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestValidatePreviewDomain(t *testing.T) {
	for _, tc := range []struct {
		domain, publicURL, want string
		invalid                 bool
	}{
		{"", "https://relay.example.org", "", false},
		{" Preview.Example.NET. ", "https://relay.example.org:8787", "preview.example.net", false},
		{"preview.localhost", "http://localhost:8787", "preview.localhost", false},
		{"localhost", "http://127.0.0.1:8787", "localhost", false},
		{"*.example.org", "https://relay.example.net", "", true},
		{"*.localhost", "http://localhost:8787", "", true},
		{"relay.example.org", "https://RELAY.example.org:8787", "", true},
		{"example.org", "https://relay.example.org", "", true},
		{"preview.localhost", "https://relay.example.org", "", true},
		{"-preview.example.org", "https://relay.example.net", "", true},
		{"preview..example.org", "https://relay.example.net", "", true},
		{"https://preview.example.org", "https://relay.example.net", "", true},
		{"preview.example.org:443", "https://relay.example.net", "", true},
		{"preview example.org", "https://relay.example.net", "", true},
	} {
		got, err := ValidatePreviewDomain(tc.domain, tc.publicURL)
		if got != tc.want || (err != nil) != tc.invalid {
			t.Errorf("ValidatePreviewDomain(%q, %q) = %q, %v", tc.domain, tc.publicURL, got, err)
		}
	}
}

func previewDevServer(t *testing.T) (*httptest.Server, int, chan struct{}) {
	t.Helper()
	secondEvent := make(chan struct{})
	dev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		port := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr).Port
		origin := fmt.Sprintf("http://localhost:%d", port)
		if r.Host != fmt.Sprintf("localhost:%d", port) || r.Header.Get(previewOriginHeader) != "" {
			t.Errorf("unexpected upstream host or forwarded origin: %q, %q", r.Host, r.Header.Get(previewOriginHeader))
			http.Error(w, "bad preview rewrite", http.StatusBadRequest)
			return
		}
		for _, c := range r.Cookies() {
			if isPreviewCookieName(c.Name) {
				t.Errorf("preview session cookie %q reached the dev server", c.Name)
			}
		}
		switch r.URL.Path {
		case "/":
			http.SetCookie(w, &http.Cookie{Name: "app", Value: "value", Path: "/"})
			_, _ = io.WriteString(w, "preview app")
		case "/api/echo":
			if r.Method != http.MethodPost || r.Header.Get("Origin") != origin || r.Header.Get("Referer") != origin+"/?from=dxh" {
				t.Errorf("upstream method or origin: %s %q %q", r.Method, r.Header.Get("Origin"), r.Header.Get("Referer"))
			}
			if got := strings.Join(r.Header.Values("Cookie"), "; "); got != "app=value; prefs=blue; extra=example" {
				t.Errorf("upstream app cookies: %q", got)
			}
			_, _ = io.Copy(w, r.Body)
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: first\n\n")
			_ = http.NewResponseController(w).Flush()
			select {
			case <-secondEvent:
				_, _ = io.WriteString(w, "data: second\n\n")
			case <-r.Context().Done():
			}
		case "/hmr":
			if r.Header.Get("Origin") != origin {
				t.Errorf("HMR origin was %q", r.Header.Get("Origin"))
				http.Error(w, "bad origin", http.StatusForbidden)
				return
			}
			ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"vite-hmr"}})
			if err != nil {
				t.Error(err)
				return
			}
			defer ws.CloseNow()
			for {
				typ, data, err := ws.Read(r.Context())
				if err != nil || ws.Write(r.Context(), typ, data) != nil {
					return
				}
			}
		case "/redirect":
			w.Header().Set("Location", fmt.Sprintf("http://%s:%d/next%%2Fpart?ok=yes#dev", r.URL.Query().Get("host"), port))
			w.WriteHeader(http.StatusTemporaryRedirect)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(dev.Close)
	return dev, dev.Listener.Addr().(*net.TCPAddr).Port, secondEvent
}

func dialPreviewControl(t *testing.T, status AgentStatus, base string, client *http.Client, direct bool) *websocket.Conn {
	t.Helper()
	tid, secret := parseShareURL(t, status.ShareURL)
	if !direct {
		secret = DeriveRelayAuthToken(secret)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/ws/client?tunnel="+tid, &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	if err := writeWSJSON(ctx, ws, ClientEnvelope{Type: "auth", Token: secret}); err != nil {
		t.Fatal(err)
	}
	waitForClientType(t, ws, "auth_ok", nil)
	return ws
}

func previewCommand(t *testing.T, ws *websocket.Conn, msg ClientEnvelope) ClientEnvelope {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	msg.ReqID = previewRandomHex(8)
	if err := writeWSJSON(ctx, ws, msg); err != nil {
		t.Fatal(err)
	}
	return waitForClientType(t, ws, "action_result", func(r ClientEnvelope) bool { return r.ReqID == msg.ReqID })
}

type previewBrowser struct {
	client       *http.Client
	base, origin string
	cookie       *http.Cookie
}

func (b *previewBrowser) request(t *testing.T, method, path, body string, cookies bool, want int) (*http.Response, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	req := b.newRequest(t, ctx, method, path, body, cookies)
	resp, err := b.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != want {
		t.Fatalf("%s %s: status=%d want=%d, body=%q, err=%v", method, path, resp.StatusCode, want, data, err)
	}
	return resp, string(data)
}

func (b *previewBrowser) newRequest(t *testing.T, ctx context.Context, method, path, body string, cookies bool) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = strings.SplitN(b.origin, "://", 2)[1]
	// A browser may send this header, but only the broker can assert an origin.
	req.Header.Set(previewOriginHeader, "https://unrelated.example")
	if cookies && b.cookie != nil {
		req.AddCookie(b.cookie)
	}
	if method == http.MethodPost {
		req.Header.Set("Origin", b.origin)
		req.Header.Set("Referer", b.origin+"/?from=dxh")
		req.AddCookie(&http.Cookie{Name: "app", Value: "value"})
		req.AddCookie(&http.Cookie{Name: "prefs", Value: "blue"})
		req.Header.Add("Cookie", "extra=example")
	}
	return req
}

func (b *previewBrowser) redeem(t *testing.T, authURL, next string, secure bool) {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil || u.Host == "" || u.Path != previewAuthPath || len(u.Query().Get("ticket")) != 68 {
		t.Fatalf("bad preview auth URL: %v", err)
	}
	r, _ := b.request(t, http.MethodGet, u.RequestURI(), "", false, http.StatusFound)
	if r.Header.Get("Location") != next || r.Header.Get("Cache-Control") != "no-store" ||
		r.Header.Get("Referrer-Policy") != "no-referrer" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("invalid auth redirect headers: %v", r.Header)
	}
	cookies := r.Cookies()
	if len(cookies) != 1 {
		t.Fatal("expected one preview cookie")
	}
	b.cookie = cookies[0]
	if c := b.cookie; !isPreviewCookieName(c.Name) || c.Name == previewCookie || len(c.Value) != 64 || c.Domain != "" || !c.HttpOnly ||
		c.Path != "/" || c.Secure != secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 7200 {
		t.Fatal("incorrect preview cookie attributes")
	}
	b.request(t, http.MethodGet, u.RequestURI(), "", false, http.StatusUnauthorized)
}

func (b *previewBrowser) echoWS(t *testing.T) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(b.base, "http")+"/hmr", &websocket.DialOptions{
		HTTPClient: b.client, Host: strings.SplitN(b.origin, "://", 2)[1], Subprotocols: []string{"vite-hmr"},
		HTTPHeader: http.Header{"Cookie": {b.cookie.Name + "=" + b.cookie.Value}, "Origin": {b.origin}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	if err = ws.Write(ctx, websocket.MessageText, []byte("hmr update")); err != nil {
		t.Fatal(err)
	}
	typ, data, err := ws.Read(ctx)
	if err != nil || typ != websocket.MessageText || string(data) != "hmr update" || ws.Subprotocol() != "vite-hmr" {
		t.Fatalf("HMR echo: %q %s %v", data, ws.Subprotocol(), err)
	}
	return ws
}

func requirePreviewWSClosed(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, _, err := ws.Read(ctx); err == nil || ctx.Err() != nil {
		t.Fatalf("preview WebSocket stayed open: %v", err)
	}
}

func TestDirectTLSPreview(t *testing.T) {
	_, port, nextEvent := previewDevServer(t)
	relay := NewServer(ServerConfig{})
	ts := httptest.NewServer(relay)
	t.Cleanup(ts.Close)
	t.Cleanup(relay.Close)
	agent, err := StartAgent(newTestManagerForRelay(t), AgentConfig{
		ServerURL: ts.URL, DirectTLS: &DirectTLSConfig{Certificate: selfSignedLoopbackCert(t)},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(agent.Stop)
	waitForCondition(t, 6*time.Second, "agent direct TLS", func() bool {
		state := agent.Status()
		return state.Connected && state.DirectURL != ""
	})
	status := agent.Status()
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	control := dialPreviewControl(t, status, status.DirectURL, client, true)
	state := waitForClientType(t, control, "state_sync", nil)
	if state.Previews == nil || len(state.Previews) != 0 {
		t.Fatal("state_sync did not include empty previews")
	}
	direct, _ := url.Parse(status.DirectURL)
	directPort := agent.CurrentIdentity().DirectPort
	for _, invalid := range []int{0, 65536, directPort} {
		if got := previewCommand(t, control, ClientEnvelope{Type: "preview_open", Port: invalid}); got.OK || got.Error == "" {
			t.Fatalf("accepted port %d at %s", invalid, direct)
		}
	}
	result := previewCommand(t, control, ClientEnvelope{Type: "preview_open", Port: port, PreviewPath: "/?hello=yes", Text: "Dev App"})
	p := result.Preview
	if !result.OK || p == nil || !previewIDPattern.MatchString(p.ID) || len(p.ID) != 27 ||
		p.Transport != "direct" || p.DirectURL == status.DirectURL || p.AuthURL != p.DirectAuthURL ||
		p.Label != "Dev App" || len(result.Previews) != 1 || result.Previews[0].AuthURL != "" {
		t.Fatalf("expected separate direct TLS preview: %+v", result)
	}
	waitForClientType(t, control, "preview_update", func(r ClientEnvelope) bool { return len(r.Previews) == 1 })
	b := &previewBrowser{client: client, base: p.DirectURL, origin: p.DirectURL}
	b.redeem(t, p.AuthURL, "/?hello=yes", true)
	r, body := b.request(t, http.MethodGet, "/", "", true, http.StatusOK)
	if body != "preview app" || len(r.Cookies()) != 1 || r.Cookies()[0].Name != "app" {
		t.Fatal("app response or Set-Cookie lost")
	}
	if _, got := b.request(t, http.MethodPost, "/api/echo", "request body", true, http.StatusOK); got != "request body" {
		t.Fatal("POST body lost")
	}
	for _, host := range []string{"localhost", "127.0.0.1", "[::1]"} {
		r, _ := b.request(t, http.MethodGet, "/redirect?host="+url.QueryEscape(host), "", true, http.StatusTemporaryRedirect)
		if r.Header.Get("Location") != p.DirectURL+"/next%2Fpart?ok=yes#dev" {
			t.Fatalf("redirect origin lost: %q", r.Header.Get("Location"))
		}
	}
	if r, body := b.request(t, http.MethodGet, "/", "", false, http.StatusUnauthorized); r.Header.Get("Cache-Control") != "no-store" || !strings.Contains(body, "reopen from DXH") {
		t.Fatal("missing clean unauthorized response")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	resp, err := b.client.Do(b.newRequest(t, ctx, http.MethodGet, "/events", "", true))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sse := bufio.NewReader(resp.Body)
	line, err := sse.ReadString('\n')
	if resp.StatusCode != http.StatusOK || line != "data: first\n" || err != nil {
		t.Fatalf("SSE first event: %q %v", line, err)
	}
	close(nextEvent)
	rest, err := io.ReadAll(sse)
	if string(rest) != "\ndata: second\n\n" || err != nil {
		t.Fatalf("SSE second event: %q %v", rest, err)
	}
	ws := b.echoWS(t)
	previewURL, _ := url.Parse(p.DirectURL)
	ephemeral, err := net.LookupPort("tcp", previewURL.Port())
	if err != nil {
		t.Fatal(err)
	}
	if got := previewCommand(t, control, ClientEnvelope{Type: "preview_open", Port: ephemeral}); got.OK || !strings.Contains(got.Error, "DXH listener") {
		t.Fatal("preview was able to target itself")
	}
	if got := previewCommand(t, control, ClientEnvelope{Type: "preview_close", PreviewID: p.ID}); !got.OK || got.Previews == nil || len(got.Previews) != 0 {
		t.Fatal("failed to close direct preview")
	}
	requirePreviewWSClosed(t, ws)
	req := b.newRequest(t, ctx, http.MethodGet, "/", "", true)
	if resp, err := b.client.Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("closed direct listener accepted HTTP")
	}
}

func TestRelayWildcardPreview(t *testing.T) {
	_, port, _ := previewDevServer(t)
	ts := httptest.NewUnstartedServer(nil)
	base := "http://" + ts.Listener.Addr().String()
	srv := NewServer(ServerConfig{PublicURL: base, PreviewDomain: "preview.localhost"})
	ts.Config.Handler = srv
	ts.Start()
	t.Cleanup(ts.Close)
	t.Cleanup(srv.Close)
	agent, err := StartAgent(newTestManagerForRelay(t), AgentConfig{ServerURL: ts.URL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(agent.Stop)
	waitForCondition(t, 6*time.Second, "relay registration", func() bool { return agent.Status().Connected })
	control := dialPreviewControl(t, agent.Status(), ts.URL, nil, false)
	state := waitForClientType(t, control, "state_sync", nil)
	if state.PreviewDomain != "preview.localhost" || state.Previews == nil {
		t.Fatalf("preview capability missing from state: %+v", state)
	}
	open := func(path string) PreviewView {
		t.Helper()
		got := previewCommand(t, control, ClientEnvelope{Type: "preview_open", Port: port, PreviewPath: path})
		if !got.OK || got.Preview == nil || got.Preview.Transport != "relay" ||
			got.Preview.RelayAuthURL == "" || got.Preview.AuthURL != got.Preview.RelayAuthURL || got.Preview.DirectURL != "" {
			t.Fatalf("preview_open: %+v", got)
		}
		return *got.Preview
	}
	p := open("//unrelated.example")
	_, publicPort, _ := net.SplitHostPort(ts.Listener.Addr().String())
	if p.RelayURL != "http://"+p.ID+".preview.localhost:"+publicPort {
		t.Fatalf("relay preview URL %q", p.RelayURL)
	}
	client := ts.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	b := &previewBrowser{client: client, base: ts.URL, origin: p.RelayURL}
	b.redeem(t, p.AuthURL, "/", false)
	again := open("/next?q=1")
	if again.ID != p.ID || again.AuthURL == p.AuthURL {
		t.Fatal("preview_open did not reuse port with a fresh ticket")
	}
	if result := previewCommand(t, control, ClientEnvelope{Type: "preview_list"}); !result.OK || len(result.Previews) != 1 {
		t.Fatal("preview_list did not return the open preview")
	}
	for range 4 {
		b.request(t, http.MethodGet, "/", "", true, http.StatusOK)
	}
	if len(agent.previews.bridgeSem) != 1 {
		t.Fatalf("sequential requests did not reuse the bridge: %d active", len(agent.previews.bridgeSem))
	}
	ws := b.echoWS(t)
	srv.mu.Lock()
	srv.tunnels[agent.Status().TunnelID].hostCancel()
	srv.mu.Unlock()
	requirePreviewWSClosed(t, ws)
	waitForCondition(t, 6*time.Second, "preview to re-register after reconnect", func() bool {
		srv.previews.mu.Lock()
		defer srv.previews.mu.Unlock()
		return srv.previews.entries[p.ID] != nil && agent.Status().Connected
	})
	b.request(t, http.MethodGet, "/", "", true, http.StatusOK)
	ws = b.echoWS(t)
	if got := previewCommand(t, control, ClientEnvelope{Type: "preview_close", Port: port}); !got.OK || got.Previews == nil || len(got.Previews) != 0 {
		t.Fatal("failed to close relay preview")
	}
	requirePreviewWSClosed(t, ws)
	b.request(t, http.MethodGet, "/", "", true, http.StatusNotFound)
	p = open("/")
	b.origin = p.RelayURL
	b.redeem(t, p.AuthURL, "/", false)
	ws = b.echoWS(t)
	agent.StopKeepingLink()
	requirePreviewWSClosed(t, ws)
	b.request(t, http.MethodGet, "/", "", true, http.StatusNotFound)
	b.origin = "http://pv-1234567890abcdef.preview.localhost:" + publicPort
	b.request(t, http.MethodGet, "/ws/host", "", false, http.StatusNotFound)
}

func TestLocalPreviewPortValidation(t *testing.T) {
	_, port, _ := previewDevServer(t)
	agent, err := StartAgent(newTestManagerForRelay(t), AgentConfig{LocalListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(agent.Stop)
	waitForCondition(t, 6*time.Second, "local agent", func() bool { return agent.Status().Connected })
	state := agent.Status()
	control := dialPreviewControl(t, state, state.ServerURL, nil, false)
	if r := previewCommand(t, control, ClientEnvelope{Type: "preview_open", Port: agent.CurrentIdentity().LocalPort}); r.OK || !strings.Contains(r.Error, "DXH listener") {
		t.Fatal("accepted the DXH local port")
	}
	unused, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := unused.Addr().(*net.TCPAddr).Port
	unused.Close()
	if r := previewCommand(t, control, ClientEnvelope{Type: "preview_open", Port: closedPort}); r.OK || r.Error != fmt.Sprintf("Nothing is listening on localhost:%d", closedPort) {
		t.Fatalf("unexpected result for unused port: %+v", r)
	}
	r := previewCommand(t, control, ClientEnvelope{Type: "preview_open", Port: port})
	if !r.OK || r.Preview == nil || r.Preview.Transport != "local" || r.Preview.AuthURL != r.Preview.DirectAuthURL {
		t.Fatalf("local preview missing: %+v", r)
	}
	b := &previewBrowser{
		base: r.Preview.DirectURL, origin: r.Preview.DirectURL,
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	b.redeem(t, r.Preview.AuthURL, "/", false)
	b.request(t, http.MethodGet, "/", "", true, http.StatusOK)
	ports := previewCommand(t, control, ClientEnvelope{Type: "preview_ports"})
	if !ports.OK || ports.PreviewPorts == nil || len(ports.Previews) != 1 {
		t.Fatal("missing preview_ports result")
	}
	for _, discovered := range ports.PreviewPorts {
		if discovered.Port == port && (!discovered.Active || discovered.PreviewID != r.Preview.ID) {
			t.Fatal("discovered port did not include the active preview")
		}
	}
}

func TestPreviewBridgeSecret(t *testing.T) {
	b := NewPreviewBroker("preview.localhost", "http://localhost", nil)
	t.Cleanup(b.Close)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+previewBridgePath, b.HandleBridgeWS)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	type credentials struct{ id, secret string }
	keys := make(chan credentials, 1)
	id := "pv-" + previewRandomHex(12)
	if err := b.Register("host", id, func(id, secret string) error {
		keys <- credentials{id, secret}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn := make(chan net.Conn, 1)
	entry := b.entries[id]
	go func() {
		c, _ := b.dialStream(ctx, entry)
		conn <- c
	}()
	var key credentials
	select {
	case key = <-keys:
	case <-ctx.Done():
		t.Fatal("no bridge rendezvous")
	}
	dial := func(secret string, want int) *websocket.Conn {
		t.Helper()
		ws, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+previewBridgePath+"?stream="+key.id,
			&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + secret}}})
		if res == nil || res.StatusCode != want || (err != nil) != (want != http.StatusSwitchingProtocols) {
			t.Fatalf("bridge upgrade status, want %d: %v", want, err)
		}
		return ws
	}
	dial(previewRandomHex(32), http.StatusUnauthorized)
	ws := dial(key.secret, http.StatusSwitchingProtocols)
	defer ws.CloseNow()
	dial(key.secret, http.StatusUnauthorized)
	select {
	case c := <-conn:
		if c == nil {
			t.Fatal("valid secret did not rendezvous")
		}
		_ = c.Close()
	case <-ctx.Done():
		t.Fatal("bridge dial timed out")
	}
	requirePreviewWSClosed(t, ws)
}

func TestPreviewCredentials(t *testing.T) {
	p := newHostPreview(t.Context(), 3000)
	q := newHostPreview(t.Context(), 3001)
	defer p.cancel()
	defer q.cancel()
	ticket := p.newTicket()
	if session := q.redeemTicket(ticket); session != "" {
		t.Fatal("ticket worked on an unrelated preview")
	}
	session := p.redeemTicket(ticket)
	if !p.hasSession(session) || q.hasSession(session) || p.redeemTicket(ticket) != "" {
		t.Fatal("credentials were reusable or worked on another preview")
	}
	ticket = p.newTicket()
	p.tickets[ticket] = time.Now().Add(-time.Second)
	if p.redeemTicket(ticket) != "" {
		t.Fatal("expired ticket accepted")
	}
	for range previewAuthLimit {
		p.redeemTicket(p.newTicket())
	}
	if len(p.sessions) != previewAuthLimit || p.hasSession(session) {
		t.Fatal("session capacity did not evict the oldest session")
	}
	for range previewAuthLimit + 1 {
		p.newTicket()
	}
	if len(p.tickets) != previewAuthLimit {
		t.Fatal("ticket capacity was exceeded")
	}
}

func TestDiscoverListeningPorts(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	ports := DiscoverListeningPorts(t.Context(), nil)
	for _, p := range ports {
		if p.Port == port {
			for _, q := range DiscoverListeningPorts(t.Context(), map[int]bool{port: true}) {
				if q.Port == port {
					t.Fatal("excluded port appeared in discovery")
				}
			}
			return
		}
	}
	if len(ports) != 0 {
		t.Errorf("discovered %d ports but missed loopback port %d", len(ports), port)
	} else {
		t.Log("listener discovery unavailable in this environment")
	}
}
