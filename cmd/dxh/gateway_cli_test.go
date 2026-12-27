package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/gateway"
	"github.com/dexianta/dxh/internal/store"
)

func TestGatewayCLI(t *testing.T) {
	sock, db, ret := runTestServer(t)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := backend.Control(ctx, sock, backend.ControlRequest{Command: backend.ControlStop}, nil)
		if err != nil {
			t.Error(err)
			return
		}
		select {
		case err := <-ret:
			if err != nil {
				t.Error(err)
			}
		case <-ctx.Done():
			t.Error("server stop timed out")
		}
	}()
	path := t.TempDir() + "/gateway.db"
	ts := httptest.NewUnstartedServer(nil)
	url := "http://" + ts.Listener.Addr().String()
	// The OS user joins over loopback behind the public HTTPS proxy.
	const publicURL = "https://portal.example.org"
	srv, err := gateway.NewServer(gateway.Config{DBPath: path, PublicURL: publicURL + ":443"})
	if err != nil {
		t.Fatal(err)
	}
	ts.Config.Handler = srv
	ts.Start()
	defer ts.Close()
	defer srv.Close()
	t.Setenv("DXH_GATEWAY_DB", path)
	t.Setenv("DXH_GATEWAY_PUBLIC_URL", "") // A separate shell can reuse the origin saved by serve.
	t.Setenv("DXH_GATEWAY_DEV_MAIL_LOG", "true")
	for _, key := range []string{"RESEND_API_KEY", "GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET"} {
		t.Setenv(key, "")
		t.Setenv("DXH_GATEWAY_"+key, "")
	}
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := runGateway(args, &out); err != nil {
			t.Fatal(args[0], err)
		}
		return out.String()
	}
	email := "user@example.org"
	cmd := run("host", "token", email, "--name", "Work Mac", "--ttl", "1h", "--db", path)
	if !strings.Contains(cmd, "dxh gateway join "+publicURL+" --token dxgj_") {
		t.Fatal("missing join command")
	}
	raw := regexp.MustCompile("dxgj_[A-Za-z0-9_-]+").FindString(cmd)
	if s := run("user", "list"); !strings.Contains(s, "0 hosts (pending setup)") || !strings.Contains(s, "last_login=never") {
		t.Fatal(s)
	}
	if s := run("user", "list", "--json"); !strings.Contains(s, email) || !strings.Contains(s, `"host_count": 0`) || strings.Contains(s, "last_login_at") {
		t.Fatal("missing pre-provisioned user")
	}
	if s := run("user", "add", email, "--admin", "--name", "User", "--invite"); !strings.Contains(s, publicURL) {
		t.Fatal("missing invite")
	}
	var users []gateway.User
	if err = json.Unmarshal([]byte(run("user", "list", "--json")), &users); err != nil || len(users) != 1 || users[0].Role != "admin" {
		t.Fatal(users, err)
	}
	args := []string{"join", url, "--token", raw, "--db", db, "--name", "client"}
	hint := run(args...)
	if !strings.Contains(hint, "DXH_SERVER_IDLE=0") || strings.Contains(hint, "dxgh_") {
		t.Fatal("wrong hint")
	}
	if err = runGateway(args, &bytes.Buffer{}); err == nil {
		t.Fatal("replayed join token")
	}
	st, err := store.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	secret, err := st.GetSetting("remote_token")
	if err != nil || !strings.HasPrefix(secret, "dxgh_") {
		t.Fatal("credential missing")
	}
	for k, v := range map[string]string{"remote_server": url, "remote_gateway_mode": "1", "remote_autostart": "relay", "remote_server_url": url, "remote_host_token": secret} {
		if got, err := st.GetSetting(k); err != nil || got != v {
			t.Fatal("wrong setting", k)
		}
	}
	c, _, err := backend.Dial(context.Background(), sock, backend.Hello{DxhVersion: core.Version, DB: db})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	until := time.Now().Add(5 * time.Second)
	for !c.RemoteState().Status.Connected {
		if time.Now().After(until) {
			t.Fatal("agent not started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if state := c.RemoteState(); state.Status.GatewayURL != url || state.HubActive || state.Status.ShareURL != "" {
		t.Fatal("wrong agent mode")
	}
	var hosts []gateway.Host
	data := run("host", "list", email, "--json")
	if strings.Contains(data, secret) || json.Unmarshal([]byte(data), &hosts) != nil || len(hosts) != 1 || hosts[0].Name != "Work Mac" {
		t.Fatal("invalid host list")
	}
	if s := run("user", "list"); !strings.Contains(s, "1 host") || strings.Contains(s, "pending setup") {
		t.Fatal(s)
	}
	if s := run("host", "list"); hosts[0].LastSeen == 0 || !strings.Contains(s, "last_seen="+time.Unix(hosts[0].LastSeen, 0).UTC().Format(time.RFC3339)) {
		t.Fatal(s)
	}
	run("host", "revoke", hosts[0].ID)
	if s := run("user", "list"); !strings.Contains(s, "0 hosts (pending setup)") {
		t.Fatal(s)
	}
	if !strings.Contains(run("host", "list"), "revoked") {
		t.Fatal("host not revoked")
	}
	run("user", "disable", email)
	if err = runGateway([]string{"host", "token", email}, &bytes.Buffer{}); err == nil {
		t.Fatal("issued token to disabled account")
	}
	run("user", "enable", email)
	run("user", "revoke", email)
	run("user", "rm", email)
	if strings.TrimSpace(run("host", "list", "--json")) != "[]" || strings.TrimSpace(run("user", "list", "--json")) != "[]" {
		t.Fatal("stale records")
	}
}

func TestGatewayCLIRejectsInsecure(t *testing.T) {
	if !isKnownSubcommand("gateway") || isTUILaunchArg("gateway") {
		t.Fatal("missing gateway routing")
	}
	for _, args := range [][]string{
		{"join", "http://host.ts.net", "--token", "dxgj_test"},
		{"join", "https://example.org"},
		{"serve", "--public-url", "http://example.org"},
		{"serve", "--public-url", "https://example.org", "--registration", "invalid"},
	} {
		if err := runGateway(args, &bytes.Buffer{}); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestGatewayHTTPServerTimeouts(t *testing.T) {
	srv := gatewayHTTPServer(nil, ":8787")
	if srv.ReadTimeout != 0 || srv.WriteTimeout != 0 || srv.ReadHeaderTimeout != 10*time.Second || srv.IdleTimeout != 120*time.Second {
		t.Fatalf("unexpected gateway timeouts: read=%s write=%s headers=%s idle=%s", srv.ReadTimeout, srv.WriteTimeout, srv.ReadHeaderTimeout, srv.IdleTimeout)
	}
}

func gatewayFile(t *testing.T) (string, string) {
	t.Helper()
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if strings.HasPrefix(key, "DXH_GATEWAY_") || strings.HasPrefix(key, "RESEND_") || strings.HasPrefix(key, "GOOGLE_CLIENT_") {
			t.Setenv(key, "")
		}
	}
	dir := t.TempDir()
	file, db := dir+"/config.json", dir+"/gateway.db"
	data := fmt.Sprintf(`{"public_url":"https://file.example.org","db":%q,"listen":"127.0.0.1:8788","registration":"domain","allow_domains":["example.org"],"allowed_origins":["https://file.app"],"session_ttl":"36h","trust_proxy":true,"dev_mail_log":true,"resend_from":"file@example.org"}`, db)
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return file, db
}

func TestGatewayOfflineConfig(t *testing.T) {
	file, db := gatewayFile(t)
	check := func(args []string, want ...string) {
		t.Helper()
		var out bytes.Buffer
		if err := runGateway(append([]string{"serve", "--check"}, args...), &out); err != nil {
			t.Fatal(err)
		}
		for _, value := range want {
			if !strings.Contains(out.String(), value) {
				t.Errorf("missing %q in %q", value, out.String())
			}
		}
		if strings.Contains(out.String(), "secret") {
			t.Fatal("printed provider secret")
		}
		if _, err := os.Stat(db); !os.IsNotExist(err) {
			t.Fatal("offline check opened database", err)
		}
	}
	t.Setenv("DXH_GATEWAY_CONFIG", file)
	check(nil, "https://file.example.org", "listen=127.0.0.1:8788", "registration=domain", "allow_domains=example.org", "allowed_origins=https://file.app", "session_ttl=36h", "trust_proxy=true", "dev_mail_log=true")
	t.Setenv("DXH_GATEWAY_ALLOWED_ORIGINS", "none")
	check([]string{"--trust-proxy=false"}, "allowed_origins=none", "trust_proxy=false")
	check([]string{"--allowed-origins", "https://flag.app:443,http://localhost:3000"}, "allowed_origins=https://flag.app,http://localhost:3000")
	t.Setenv("DXH_GATEWAY_PUBLIC_URL", "https://env.example.org")
	t.Setenv("DXH_GATEWAY_LISTEN", ":9090")
	t.Setenv("DXH_GATEWAY_ALLOWED_ORIGINS", "https://env.app:443, http://localhost:80")
	t.Setenv("DXH_GATEWAY_REGISTRATION", "invite")
	t.Setenv("DXH_GATEWAY_TRUST_PROXY", "false")
	t.Setenv("DXH_GATEWAY_DEV_MAIL_LOG", "false")
	t.Setenv("DXH_GATEWAY_SESSION_TTL", "12h")
	t.Setenv("RESEND_API_KEY", "mail-secret")
	t.Setenv("GOOGLE_CLIENT_ID", "client")
	t.Setenv("GOOGLE_CLIENT_SECRET", "google-secret")
	check(nil, "https://env.example.org", "listen=:9090", "allowed_origins=https://env.app,http://localhost", "registration=invite", "trust_proxy=false", "dev_mail_log=false", "session_ttl=12h", "email=true", "google=true")
	t.Setenv("DXH_GATEWAY_CONFIG", file+".missing")
	check([]string{"--config", file, "--listen=:9191", "--public-url", "https://flag.example.org", "--trust-proxy", "--dev-mail-log", "--allowed-origins", "none", "--registration", "open"}, "https://flag.example.org", "listen=:9191", "registration=open", "trust_proxy=true", "dev_mail_log=true", "allowed_origins=none")
	for _, args := range [][]string{{"--allowed-origins", "https://bad.org/path"}, {"--listen", "invalid"}, {"--registration", "wrong"}, {"--public-url", "http://bad.org"}} {
		if err := runGateway(append([]string{"serve", "--config", file, "--check"}, args...), &bytes.Buffer{}); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestRelayGatewayMode(t *testing.T) {
	file, db := gatewayFile(t)
	// Occupy a local address so the real gateway startup returns after persisting its URL.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := ln.Addr().String()
	t.Setenv("DXH_GATEWAY_LISTEN", addr)
	t.Setenv("DXH_SERVER_PUBLIC_URL", "https://personal.example.org")
	if err := runRelay([]string{"--gateway-config=", "--listen", addr}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "requires a path") {
		t.Fatal("empty gateway file fell back to personal relay", err)
	}
	for _, viaEnv := range []bool{false, true} {
		args := []string{"--gateway-config", file, "--preview-domain", "preview.example.org"}
		want := "https://file.example.org"
		if viaEnv {
			t.Setenv("DXH_GATEWAY_CONFIG", file)
			t.Setenv("DXH_GATEWAY_LISTEN", "invalid")
			args = []string{"--public-url", "https://override.example.org", "--listen", addr, "--trust-proxy=false"}
			want = "https://override.example.org"
		}
		var out bytes.Buffer
		if err := runRelay(args, &out); err == nil || !strings.Contains(out.String(), "DXH gateway "+want+" listening on "+addr) {
			t.Fatalf("relay %v: %s %v", args, &out, err)
		}
		st, err := gateway.OpenStore(db)
		if err != nil {
			t.Fatal(err)
		}
		got, err := st.PublicURL()
		st.Close()
		if err != nil || got != want {
			t.Fatal(got, err)
		}
		for _, flag := range []string{"--open-relay=false", "--workspace-file=x", "--device-file=x", "--host-token=x", "--peer-hub", "--new-workspace", "--isolate-hosts"} {
			err := runRelay(append(args, flag), &bytes.Buffer{})
			name, _, _ := strings.Cut(flag, "=")
			if err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "gateway-config") {
				t.Errorf("conflict %s: %v", flag, err)
			}
		}
	}
}

func TestGatewayPreviewCLI(t *testing.T) {
	file, _ := gatewayFile(t)
	t.Setenv("DXH_PREVIEW_DOMAIN", "")
	t.Setenv("DXH_GATEWAY_PREVIEW_DOMAIN", "")
	check := func(config, want string, flags ...string) {
		t.Helper()
		var out bytes.Buffer
		args := append([]string{"serve", "--config", config, "--check"}, flags...)
		if err := runGateway(args, &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "preview_domain="+want+"\n") {
			t.Fatalf("expected preview_domain=%s in %q", want, out.String())
		}
	}
	check("../../docs/gateway.example.json", "")
	t.Setenv("DXH_PREVIEW_DOMAIN", "preview.example.net")
	check(file, "preview.example.net")
	t.Setenv("DXH_GATEWAY_PREVIEW_DOMAIN", "gateway-preview.example.net")
	check(file, "gateway-preview.example.net")
	check(file, "flag-preview.example.net", "--preview-domain", "Flag-Preview.Example.NET.")
}
