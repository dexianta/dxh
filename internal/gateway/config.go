// Package gateway runs an isolated, account-based portal for individually enrolled dxh servers.
package gateway

import (
	"errors"
	"io"
	"net/mail"
	"net/url"
	"os"
	"strings"
	"time"
)

type Config struct {
	PublicURL, DBPath, RegistrationMode                        string
	AllowedDomains                                             []string
	ResendAPIKey, ResendFrom, ResendBaseURL                    string
	GoogleClientID, GoogleClientSecret                         string
	GoogleAuthURL, GoogleTokenURL, GoogleJWKSURL, GoogleIssuer string
	DevMailLog, TrustProxyHeaders                              bool
	LogWriter                                                  io.Writer
	SessionTTL                                                 time.Duration
}

func (c *Config) defaults() error {
	c.PublicURL = strings.TrimSuffix(strings.TrimSpace(c.PublicURL), "/")
	u, err := url.Parse(c.PublicURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(c.PublicURL, "#") ||
		!(u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")) {
		return errors.New("public URL must be an HTTPS origin (HTTP allowed on localhost or 127.0.0.1)")
	}
	if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
		u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
	}
	c.PublicURL = u.Scheme + "://" + strings.ToLower(u.Host)
	switch c.RegistrationMode {
	case "":
		c.RegistrationMode = "open"
	case "open", "invite":
	case "domain":
		if len(c.AllowedDomains) == 0 {
			return errors.New("domain registration requires allowed domains")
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
	if (c.GoogleClientID == "") != (c.GoogleClientSecret == "") {
		return errors.New("Google login requires both client ID and secret")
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
