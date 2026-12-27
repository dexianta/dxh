package gateway

import (
	"context"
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
	"github.com/coder/websocket/wsjson"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

func TestGatewayPreviewHostRevocation(t *testing.T) {
	p := setup(t, Config{PreviewDomain: "preview.localhost"})
	cookie := p.signIn(alice)
	enrollment := p.enroll(alice)
	dev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		port := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr).Port
		if r.Host != fmt.Sprintf("localhost:%d", port) || r.Header.Get("Cookie") != "" {
			t.Error("gateway preview did not isolate the upstream request")
			http.Error(w, "bad preview request", http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/hmr" {
			_, _ = io.WriteString(w, "gateway preview")
			return
		}
		ws, err := websocket.Accept(w, r, nil)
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
	}))
	t.Cleanup(dev.Close)
	st, err := store.Open(t.TempDir() + "/dxh.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	agent, err := remote.StartAgent(mgr, remote.AgentConfig{ServerURL: p.url, HostToken: enrollment.HostSecret, GatewayMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(agent.Stop)
	waitFor(t, func() bool { return agent.Status().Connected })

	ctrl := p.dial(cookie, enrollment.HostID, p.url, http.StatusSwitchingProtocols)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	var state remote.ClientEnvelope
	if err := wsjson.Read(ctx, ctrl, &state); err != nil || state.Type != "state_sync" || state.PreviewDomain != "preview.localhost" || state.Previews == nil {
		t.Fatalf("missing preview state: %v", err)
	}
	port := dev.Listener.Addr().(*net.TCPAddr).Port
	if err := wsjson.Write(ctx, ctrl, remote.ClientEnvelope{Type: "preview_open", ReqID: "preview", Port: port}); err != nil {
		t.Fatal(err)
	}
	var reply remote.ClientEnvelope
	for {
		reply = remote.ClientEnvelope{}
		if err := wsjson.Read(ctx, ctrl, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.Type == "action_result" && reply.ReqID == "preview" {
			break
		}
	}
	v := reply.Preview
	if !reply.OK || v == nil || v.Transport != "relay" || v.AuthURL != v.RelayAuthURL {
		t.Fatalf("failed to open gateway preview: %s", reply.Error)
	}
	auth, err := url.Parse(v.AuthURL)
	if err != nil || !strings.HasSuffix(auth.Hostname(), ".preview.localhost") || auth.Port() == "" {
		t.Fatalf("invalid gateway preview origin: %v", err)
	}
	httpClient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(httpClient.CloseIdleConnections)
	get := func(path string, cookie *http.Cookie, want int) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = auth.Host
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != want {
			t.Fatalf("preview %s: got status %d, want %d: %s (%v)", path, resp.StatusCode, want, body, err)
		}
		return resp, string(body)
	}
	get("/", nil, http.StatusUnauthorized)
	res, _ := get(auth.RequestURI(), nil, http.StatusFound)
	cookies := res.Cookies()
	if len(cookies) != 1 || !strings.HasPrefix(cookies[0].Name, "_dxh_pv_") {
		t.Fatal("gateway preview session cookie missing")
	}
	pvCookie := cookies[0]
	if _, body := get("/", pvCookie, http.StatusOK); body != "gateway preview" {
		t.Fatalf("preview body: %q", body)
	}
	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(p.url, "http")+"/hmr", &websocket.DialOptions{
		Host: auth.Host, HTTPHeader: http.Header{"Origin": {v.RelayURL}, "Cookie": {pvCookie.Name + "=" + pvCookie.Value}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	if err = ws.Write(ctx, websocket.MessageText, []byte("reload")); err != nil {
		t.Fatal(err)
	}
	if typ, data, err := ws.Read(ctx); err != nil || typ != websocket.MessageText || string(data) != "reload" {
		t.Fatalf("gateway HMR echo: %q (%v)", data, err)
	}

	admin, err := OpenStore(p.cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if err := admin.RevokeHost(enrollment.HostID); err != nil {
		t.Fatal(err)
	}
	p.Sync()
	get("/", pvCookie, http.StatusNotFound)
	closeCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	if _, _, err := ws.Read(closeCtx); err == nil || closeCtx.Err() != nil {
		t.Fatal("gateway revocation did not close the active preview WebSocket", err)
	}
}

func TestGatewayPreviewDomainValidation(t *testing.T) {
	cfg := Config{PublicURL: "https://gateway.example.org:8443", PreviewDomain: "gateway.example.org", DBPath: ":memory:"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("accepted the gateway host as a preview domain")
	}
}
