package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// BrowserLoginSession describes a pending device-code SSO login started on a relay.
type BrowserLoginSession struct {
	ServerURL  string `json:"server_url"`
	DeviceCode string `json:"device_code"`
	UserCode   string `json:"user_code"`
	VerifyURL  string `json:"verify_url"`
	ExpiresIn  int    `json:"expires_in"`
	Interval   int    `json:"interval"`
}

// BrowserLoginPollResult is the response from polling a pending browser login.
type BrowserLoginPollResult struct {
	Status       string `json:"status"` // "pending", "approved", "expired"
	Email        string `json:"email,omitempty"`
	WorkspaceKey string `json:"workspace_key,omitempty"`
}

// StartBrowserLogin initiates a device-code SSO login flow against serverURL (/api/auth/start).
func StartBrowserLogin(ctx context.Context, serverURL string, allowInsecure bool) (BrowserLoginSession, error) {
	base := normalizeServerURL(serverURL)
	if base == "" {
		return BrowserLoginSession{}, errors.New("server URL is empty")
	}
	if err := CheckRelayURL(base, allowInsecure); err != nil {
		return BrowserLoginSession{}, err
	}
	base = strings.TrimRight(relayHTTPBase(base), "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/auth/start", nil)
	if err != nil {
		return BrowserLoginSession{}, err
	}
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: relayRedirectGuard(allowInsecure)}
	resp, err := client.Do(req)
	if err != nil {
		return BrowserLoginSession{}, fmt.Errorf("cannot start login on %s: %w", base, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return BrowserLoginSession{}, errors.New("server does not have browser login enabled — pass a setup key")
	}
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return BrowserLoginSession{}, fmt.Errorf("login start failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var sess BrowserLoginSession
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&sess); err != nil {
		return BrowserLoginSession{}, fmt.Errorf("invalid login start response: %w", err)
	}
	if sess.DeviceCode == "" || sess.UserCode == "" || sess.VerifyURL == "" {
		return BrowserLoginSession{}, errors.New("incomplete login start response from relay")
	}
	if sess.Interval <= 0 {
		sess.Interval = deviceLoginPollSec
	}
	sess.ServerURL = base
	return sess, nil
}

// PollBrowserLogin checks whether the user has approved deviceCode in their browser (/api/auth/poll).
func PollBrowserLogin(ctx context.Context, serverURL, deviceCode string, allowInsecure bool) (BrowserLoginPollResult, error) {
	base := strings.TrimRight(relayHTTPBase(normalizeServerURL(serverURL)), "/")
	if base == "" {
		return BrowserLoginPollResult{}, errors.New("server URL is empty")
	}
	if err := CheckRelayURL(base, allowInsecure); err != nil {
		return BrowserLoginPollResult{}, err
	}
	body, err := json.Marshal(map[string]string{"device_code": deviceCode})
	if err != nil {
		return BrowserLoginPollResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/auth/poll", bytes.NewReader(body))
	if err != nil {
		return BrowserLoginPollResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 8 * time.Second, CheckRedirect: relayRedirectGuard(allowInsecure)}
	resp, err := client.Do(req)
	if err != nil {
		return BrowserLoginPollResult{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return BrowserLoginPollResult{}, fmt.Errorf("login poll HTTP %d", resp.StatusCode)
	}
	var out BrowserLoginPollResult
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&out); err != nil {
		return BrowserLoginPollResult{}, err
	}
	return out, nil
}
