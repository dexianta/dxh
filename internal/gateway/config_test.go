package gateway

import (
	"os"
	"slices"
	"testing"
	"time"
)

func TestLoadConfigFile(t *testing.T) {
	path := t.TempDir() + "/gateway.json"
	load := func(json string) (Config, error) {
		t.Helper()
		if err := os.WriteFile(path, []byte(json), 0600); err != nil {
			t.Fatal(err)
		}
		return LoadConfigFile(path)
	}
	cfg, err := load(`{
 "public_url":"https://portal.example.org","db":"test.db","listen":":8888",
 "registration":"domain","allow_domains":["example.org"],"allowed_origins":["https://PWA.example.org:443","http://localhost:80","http://127.0.0.1:8080"],
 "allow_public_pwa":false,"resend_from":"dxh@example.org","google_client_id":"app",
 "trust_proxy":true,"session_ttl":"168h","dev_mail_log":true
 }`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBPath != "test.db" || cfg.Listen != ":8888" || cfg.PublicURL != "https://portal.example.org" || cfg.RegistrationMode != "domain" || !slices.Equal(cfg.AllowedDomains, []string{"example.org"}) ||
		cfg.AllowPublicPWA == nil || *cfg.AllowPublicPWA || cfg.ResendFrom != "dxh@example.org" || cfg.GoogleClientID != "app" || !cfg.DevMailLog || !cfg.TrustProxyHeaders || cfg.SessionTTL != 168*time.Hour {
		t.Fatal("missing config values")
	}
	cfg.GoogleClientSecret = "secret"
	if err := cfg.Validate(); err != nil || !slices.Equal(cfg.AllowedOrigins, []string{"https://pwa.example.org", "http://localhost", "http://127.0.0.1:8080"}) {
		t.Fatal(cfg.AllowedOrigins, err)
	}
	for _, bad := range []string{`{"resend_api_key":"secret"}`, `{"GOOGLE_CLIENT_SECRET":"secret"}`, `{"google_client_secret":"secret"}`, `{"google_token_url":"https://evil.org"}`, `{"unknown":true}`, `{"session_ttl":"7days"}`, `{"session_ttl":60}`, `{"session_ttl":"0s"}`, `{} {}`, `{} trailing`, `null`, `[]`} {
		if _, err := load(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, raw := range []string{`{"allow_public_pwa":false}`, `{"allowed_origins":[]}`} {
		cfg, err := load(raw)
		cfg.PublicURL = "https://portal.example.org"
		if err != nil || cfg.defaults() != nil || len(cfg.AllowedOrigins) != 0 {
			t.Errorf("%s unexpectedly enabled origins", raw)
		}
	}
}

func TestGatewayOriginPolicy(t *testing.T) {
	for _, bad := range []string{
		"", "null", "*", "https://*.example.org", "http://example.org", "http://localhost.evil.org",
		"https://x/", "https://x/path", "https://x?", "https://x#", "https://a@x", "https://x:",
		"https://x:65536", "https://x:bad", "https://x\\evil.org", "//example.org", "https://x:80:443",
		"https://[invalid]", "https://example.org,evil.org",
	} {
		cfg := Config{PublicURL: "https://portal.example.org", AllowedOrigins: []string{bad}}
		if cfg.defaults() == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
