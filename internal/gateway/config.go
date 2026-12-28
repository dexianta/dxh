// Package gateway runs an isolated, account-based portal for individually enrolled dxh servers.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/remote"
)

// DirectClient represents an authenticated WebSocket client handed directly to an
// in-process host handler (used by single-process `dxh work serve`).
type DirectClient struct {
	Ctx       context.Context
	User      User
	SessionID string
	Conn      *websocket.Conn
	RevokeCh  <-chan string
}

// DirectHostConfig embeds one virtual multi-user host inside gateway.Server,
// bypassing external host enrollment and relay hops.
type DirectHostConfig struct {
	HostID       string
	Name         string
	Harnesses    []core.Harness
	HandleClient func(DirectClient)
}

type Config struct {
	Listen, PublicURL, DBPath, RegistrationMode                string
	PreviewDomain                                              string
	AllowedDomains, AllowedOrigins                             []string
	AllowPublicPWA                                             *bool
	ResendAPIKey, ResendFrom, ResendBaseURL                    string
	GoogleClientID, GoogleClientSecret                         string
	GoogleAuthURL, GoogleTokenURL, GoogleJWKSURL, GoogleIssuer string
	DevMailLog, TrustProxyHeaders                              bool
	OpenRelayCoexist                                           bool
	LogWriter                                                  io.Writer
	SessionTTL                                                 time.Duration
	DirectHost                                                 *DirectHostConfig
}

// LoadConfigFile reads only operator settings. Provider secrets and endpoint
// overrides are deliberately absent from this allowlist. Validate after merging
// environment and command-line overrides.
func LoadConfigFile(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()
	var settings *struct {
		PublicURL         string   `json:"public_url"`
		PreviewDomain     string   `json:"preview_domain"`
		Listen            string   `json:"listen"`
		DBPath            string   `json:"db"`
		RegistrationMode  string   `json:"registration"`
		AllowedDomains    []string `json:"allow_domains"`
		AllowedOrigins    []string `json:"allowed_origins"`
		AllowPublicPWA    *bool    `json:"allow_public_pwa"`
		ResendFrom        string   `json:"resend_from"`
		GoogleClientID    string   `json:"google_client_id"`
		TrustProxyHeaders bool     `json:"trust_proxy"`
		SessionTTL        *string  `json:"session_ttl"`
		DevMailLog        bool     `json:"dev_mail_log"`
	}
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&settings); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if settings == nil || dec.Decode(new(any)) != io.EOF {
		return Config{}, fmt.Errorf("%s: expected one JSON object", path)
	}
	c := Config{
		PublicURL: settings.PublicURL, Listen: settings.Listen, DBPath: settings.DBPath,
		PreviewDomain:    settings.PreviewDomain,
		RegistrationMode: settings.RegistrationMode, AllowedDomains: settings.AllowedDomains,
		AllowedOrigins: settings.AllowedOrigins, AllowPublicPWA: settings.AllowPublicPWA,
		ResendFrom: settings.ResendFrom, GoogleClientID: settings.GoogleClientID,
		TrustProxyHeaders: settings.TrustProxyHeaders, DevMailLog: settings.DevMailLog,
	}
	if settings.SessionTTL != nil {
		c.SessionTTL, err = time.ParseDuration(*settings.SessionTTL)
		if err != nil || c.SessionTTL < time.Second {
			return Config{}, errors.New("invalid session_ttl")
		}
	}
	return c, nil
}

// Validate applies server defaults without opening a database or listener.
func (c *Config) Validate() error {
	if err := c.defaults(); err != nil {
		return err
	}
	domain, err := remote.ValidatePreviewDomain(c.PreviewDomain, c.PublicURL)
	if err != nil {
		return err
	}
	c.PreviewDomain = domain
	if c.DBPath == "" {
		return errors.New("gateway database path required")
	}
	if c.Listen == "" {
		c.Listen = ":8787"
	}
	host, port, err := net.SplitHostPort(c.Listen)
	if err != nil || strings.ContainsAny(host, " /\\") {
		return fmt.Errorf("invalid listen address %q", c.Listen)
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return fmt.Errorf("invalid listen port %q", port)
	}
	if c.DirectHost != nil {
		c.DirectHost.HostID = strings.TrimSpace(c.DirectHost.HostID)
		c.DirectHost.Name = strings.TrimSpace(c.DirectHost.Name)
		if c.DirectHost.HostID == "" {
			return errors.New("direct host ID required")
		}
		if c.DirectHost.Name == "" {
			c.DirectHost.Name = "DXH"
		}
		if c.DirectHost.HandleClient == nil {
			return errors.New("direct host handler required")
		}
	}
	return nil
}

func cleanOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery ||
		strings.ContainsAny(raw, "#*%,") || strings.HasSuffix(u.Host, ":") ||
		!(u.Scheme == "https" || u.Scheme == "http" && (strings.EqualFold(u.Hostname(), "localhost") || u.Hostname() == "127.0.0.1")) {
		return "", errors.New("expected HTTPS origin (HTTP allowed on localhost or 127.0.0.1)")
	}
	// net/url permits malformed bracketed literals and multiple port suffixes.
	if strings.HasPrefix(u.Host, "[") {
		if !strings.Contains(u.Hostname(), ":") || net.ParseIP(u.Hostname()) == nil {
			return "", errors.New("invalid IPv6 origin")
		}
	} else if strings.ContainsAny(u.Hostname(), "[]:") {
		return "", errors.New("invalid origin host")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return "", errors.New("invalid origin port")
		}
		u.Host = strings.TrimSuffix(u.Host, ":"+port)
		if !(u.Scheme == "https" && n == 443 || u.Scheme == "http" && n == 80) {
			u.Host += ":" + strconv.FormatUint(n, 10)
		}
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func (c *Config) defaults() error {
	public, err := cleanOrigin(strings.TrimSuffix(strings.TrimSpace(c.PublicURL), "/"))
	if err != nil {
		return fmt.Errorf("public URL: %w", err)
	}
	c.PublicURL = public
	if c.AllowedOrigins == nil && (c.AllowPublicPWA == nil || *c.AllowPublicPWA) {
		c.AllowedOrigins = []string{"https://dexianta.github.io"}
	}
	origins := make([]string, 0, len(c.AllowedOrigins))
	for _, raw := range c.AllowedOrigins {
		origin, err := cleanOrigin(raw)
		if err != nil {
			return fmt.Errorf("allowed origin %q: %w", raw, err)
		}
		if origin != public {
			origins = append(origins, origin)
		}
	}
	c.AllowedOrigins = origins
	switch c.RegistrationMode {
	case "":
		c.RegistrationMode = "open"
	case "open", "invite":
	case "domain":
		if len(c.AllowedDomains) == 0 {
			return errors.New("domain registration requires allowed domains")
		}
		for _, domain := range c.AllowedDomains {
			if emailAddress("user@"+strings.TrimSpace(domain)) == "" {
				return fmt.Errorf("invalid allowed domain %q", domain)
			}
		}
	default:
		return errors.New("registration must be open, domain or invite")
	}
	if c.SessionTTL == 0 {
		c.SessionTTL = 7 * 24 * time.Hour
	}
	if c.SessionTTL < time.Second {
		return errors.New("invalid session TTL")
	}
	if c.LogWriter == nil {
		c.LogWriter = os.Stderr
	}
	if c.ResendBaseURL == "" {
		c.ResendBaseURL = "https://api.resend.com"
	}
	if c.ResendAPIKey != "" && c.ResendFrom == "" {
		return errors.New("RESEND_FROM required with RESEND_API_KEY")
	}
	if c.GoogleClientID == "" && c.GoogleClientSecret != "" {
		return errors.New("Google login requires client ID with client secret")
	}
	if c.GoogleAuthURL == "" {
		c.GoogleAuthURL = "https://accounts.google.com/o/oauth2/v2/auth"
	}
	if c.GoogleTokenURL == "" {
		c.GoogleTokenURL = "https://oauth2.googleapis.com/token"
	}
	if c.GoogleJWKSURL == "" {
		c.GoogleJWKSURL = "https://www.googleapis.com/oauth2/v3/certs"
	}
	if c.GoogleIssuer == "" {
		c.GoogleIssuer = "https://accounts.google.com"
	}
	return nil
}

func emailAddress(raw string) string {
	e := strings.ToLower(strings.TrimSpace(raw))
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e || strings.Count(e, "@") != 1 || len(e) > 254 {
		return ""
	}
	return e
}

func (c Config) allowed(email string, exists bool) bool {
	if email == "" {
		return false
	}
	switch c.RegistrationMode {
	case "open":
		return true
	case "invite":
		return exists
	case "domain":
		_, domain, _ := strings.Cut(email, "@")
		for _, d := range c.AllowedDomains {
			if strings.EqualFold(strings.TrimSpace(d), domain) {
				return true
			}
		}
	}
	return false
}
