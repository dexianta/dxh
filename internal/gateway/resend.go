package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"
)

// Credentials and magic links must never be forwarded to a redirect target.
var providerClient = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (c Config) emailEnabled() bool { return c.ResendAPIKey != "" || c.DevMailLog }

func (c Config) send(ctx context.Context, email, subject, plain, body string) error {
	if c.ResendAPIKey == "" {
		if !c.DevMailLog {
			return errors.New("email delivery unavailable")
		}
		_, err := fmt.Fprintf(c.LogWriter, "[DEV MAIL] %s\n%s\n", email, plain)
		return err
	}
	data, err := json.Marshal(map[string]any{"from": c.ResendFrom, "to": []string{email}, "subject": subject, "text": plain, "html": body})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(c.ResendBaseURL, "/")+"/emails", bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.ResendAPIKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := providerClient.Do(req)
	if err != nil {
		return errors.New("email delivery failed")
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("email delivery returned HTTP %d", res.StatusCode)
	}
	return nil
}

type loginMail struct{ email, code, magic string }

func (c Config) sendLogin(ctx context.Context, m loginMail) error {
	link := c.PublicURL + "/api/gateway/auth/magic?token=" + m.magic
	plain := "Enter this code in DXH: " + m.code + "\nOr sign in here: " + link + "\nBoth expire in 10 minutes. If you did not request this, ignore this email."
	body := `<main style="font:16px system-ui,sans-serif;max-width:480px;margin:auto"><h2>Sign in to DXH</h2><p>Enter this code in the app</p><p style="font:bold 30px monospace;letter-spacing:5px">` + m.code + `</p><p>Or <a href="` + html.EscapeString(link) + `">sign in with this link</a>.</p><p>Both expire in 10 minutes. If you did not request this, ignore this email.</p></main>`
	return c.send(ctx, m.email, "Sign in to DXH", plain, body)
}

func (c Config) Invite(ctx context.Context, email string) error {
	if err := c.defaults(); err != nil {
		return err
	}
	email = emailAddress(email)
	if email == "" {
		return errors.New("invalid email")
	}
	return c.send(ctx, email, "Your DXH invitation", "You've been invited to DXH. Sign in at "+c.PublicURL, `<p>You've been invited to DXH.</p><a href="`+html.EscapeString(c.PublicURL)+`">Sign in to DXH</a>`)
}
