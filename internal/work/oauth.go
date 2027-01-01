package work

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// OAuthStartResult holds the browser authorization URL returned when a user clicks Connect
// on an OAuth-backed HTTP or remote MCP integration.
type OAuthStartResult struct {
	Integration  string `json:"integration"`
	AuthorizeURL string `json:"authorize_url"`
	State        string `json:"state"`
	ExpiresAt    int64  `json:"expires_at"`
}

type pendingOAuthState struct {
	integration       string
	state             string
	codeVerifier      string
	redirectURI       string
	authorizeURL      string
	tokenURL          string
	revokeURL         string
	userInfoURL       string
	userInfoField     string
	clientID          string
	clientSecret      string
	clientSecretEnv   string
	secretFromStore   bool
	tokenAuthMethod   string
	tokenField        string
	refreshTokenField string
	expiresAt         time.Time
	gen               uint64
}

type savedOAuthToken struct {
	AccessToken       string `json:"access_token"`
	RefreshToken      string `json:"refresh_token,omitempty"`
	TokenType         string `json:"token_type,omitempty"`
	Scope             string `json:"scope,omitempty"`
	Account           string `json:"account,omitempty"`
	ExpiresAt         int64  `json:"expires_at,omitempty"`
	TokenURL          string `json:"token_url,omitempty"`
	RevokeURL         string `json:"revoke_url,omitempty"`
	ClientID          string `json:"client_id,omitempty"`
	ClientSecret      string `json:"client_secret,omitempty"` // only for dynamically registered MCP clients (0600 file)
	ClientSecretEnv   string `json:"client_secret_env,omitempty"`
	TokenAuthMethod   string `json:"token_auth_method,omitempty"`
	TokenField        string `json:"token_field,omitempty"`
	RefreshTokenField string `json:"refresh_token_field,omitempty"`
}

type cachedDCRClient struct {
	ClientID        string `json:"client_id"`
	ClientSecret    string `json:"client_secret,omitempty"`
	TokenAuthMethod string `json:"token_auth_method,omitempty"`
	RegistrationURL string `json:"registration_url"`
	RedirectURI     string `json:"redirect_uri"`
	RegisteredAt    int64  `json:"registered_at"`
}

type discoveredOAuthMeta struct {
	AuthorizeURL         string
	TokenURL             string
	RevokeURL            string
	RegistrationEndpoint string
	ScopesSupported      []string
	Resource             string
}

func oauthEqual(a, b *OAuthConfig) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	return bytes.Equal(aj, bj)
}

func randomBase64URL(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func pkceS256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// validateOAuthRedirectURI ensures the browser-supplied OAuth callback URL is an HTTPS
// (or loopback HTTP) /oauth/callback endpoint belonging to a trusted origin of this server.
func (r *Registry) validateOAuthRedirectURI(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if len(r.cfg.OAuthCallbackOrigins) > 0 {
			raw = r.cfg.OAuthCallbackOrigins[0] + "/oauth/callback"
		} else {
			return "", errors.New("missing OAuth redirect_uri")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("invalid OAuth redirect_uri")
	}
	if !isHTTPSOrLoopbackURL(raw) {
		return "", errors.New("OAuth redirect_uri must use https:// (or loopback http://)")
	}
	if u.Path != "/oauth/callback" {
		return "", errors.New("OAuth redirect_uri path must be /oauth/callback")
	}
	origin := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
	if len(r.cfg.OAuthCallbackOrigins) > 0 {
		matched := false
		for _, allowed := range r.cfg.OAuthCallbackOrigins {
			if strings.EqualFold(allowed, origin) {
				matched = true
				break
			}
		}
		if !matched && !(r.cfg.AllowInsecure && isLoopbackHost(u.Hostname())) {
			return "", fmt.Errorf("OAuth redirect_uri origin %q is not trusted by this server", origin)
		}
	} else if !isLoopbackHost(u.Hostname()) {
		return "", fmt.Errorf("OAuth redirect_uri origin %q requires server_url or public_url to be configured", origin)
	}
	return origin + "/oauth/callback", nil
}

// IntegrationAuthType returns "oauth", "device", or "" for the named integration.
func (r *Registry) IntegrationAuthType(name string) string {
	snap := r.cat.Load()
	if snap == nil {
		return ""
	}
	ig, ok := snap.byName[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return ""
	}
	if r.integrationUsesOAuth(ig) {
		return "oauth"
	}
	if ig.DeviceAuth != nil {
		return "device"
	}
	return ""
}

func (r *Registry) integrationUsesOAuth(ig IntegrationConfig) bool {
	switch ig.Type {
	case "http":
		return ig.OAuth != nil
	case "mcp":
		if ig.MCPAuth == "none" || ig.MCPAuth == "header" {
			return false
		}
		if ig.MCPAuth == "oauth" || ig.OAuth != nil {
			return true
		}
		return ig.AuthEnv == "" && ig.AuthHeader == ""
	default:
		return false
	}
}

func (r *Registry) resolveOAuthClientCredentials(igName string, oa *OAuthConfig) (clientID, clientSecret, secretEnv string, fromStore bool, err error) {
	if oa == nil {
		return "", "", "", false, nil
	}
	serverDir := r.cfg.serverRootDataDir()
	var stored storedOAuthClient
	var hasStored bool
	if oa.Provider != "" {
		stored, hasStored = loadStoredOAuthClient(serverDir, oa.Provider)
	}
	if !hasStored && igName != "" {
		stored, hasStored = loadStoredOAuthClient(serverDir, igName)
	}
	return resolveOAuthCredentials(oa, stored)
}

func resolveOAuthCredentials(oa *OAuthConfig, stored storedOAuthClient) (clientID, clientSecret, secretEnv string, fromStore bool, err error) {
	envID, envSec := envFallbackOAuthCredentials(oa.Provider)

	clientID = strings.TrimSpace(oa.ClientID)
	if clientID == "" && oa.ClientIDEnv != "" {
		clientID = strings.TrimSpace(os.Getenv(oa.ClientIDEnv))
	}
	if clientID == "" && stored.ClientID != "" {
		clientID = strings.TrimSpace(stored.ClientID)
	}
	if clientID == "" && envID != "" {
		clientID = envID
	}
	if clientID == "" && (oa.ClientIDEnv != "" || oa.Provider != "") {
		if oa.Provider != "" {
			return "", "", "", false, fmt.Errorf("missing %s OAuth Client ID — configure it in Skills", oa.Provider)
		}
		return "", "", "", false, fmt.Errorf("missing server env %s", oa.ClientIDEnv)
	}

	if oa.ClientSecretEnv != "" {
		secretEnv = oa.ClientSecretEnv
		clientSecret = strings.TrimSpace(os.Getenv(oa.ClientSecretEnv))
	}
	if clientSecret == "" && stored.ClientSecret != "" {
		clientSecret = strings.TrimSpace(stored.ClientSecret)
		fromStore = true
		secretEnv = ""
	}
	if clientSecret == "" && envSec != "" {
		clientSecret = envSec
	}
	if clientSecret == "" && (oa.ClientSecretEnv != "" || oa.Provider == "google" || oa.Provider == "slack") {
		if oa.Provider != "" {
			return "", "", "", false, fmt.Errorf("missing %s OAuth Client Secret — configure it in Skills", oa.Provider)
		}
		return "", "", "", false, fmt.Errorf("missing server env %s", oa.ClientSecretEnv)
	}
	return clientID, clientSecret, secretEnv, fromStore, nil
}

func (r *Registry) oauthConfigReady(ig IntegrationConfig) (bool, string) {
	if ig.OAuth == nil {
		// Remote MCP with OAuth 2.1 auto-discovery + DCR needs no static env vars.
		return true, ""
	}
	_, _, _, _, err := r.resolveOAuthClientCredentials(ig.Name, ig.OAuth)
	if err != nil {
		return false, err.Error()
	}
	return true, ""
}

// StartOAuth begins a per-user OAuth 2.0 / OAuth 2.1 Authorization Code (+ PKCE) flow
// for an HTTP or remote MCP integration.
func (r *Registry) StartOAuth(ctx context.Context, name, redirectURI string) (OAuthStartResult, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	r.mu.Lock()
	ig, ok := r.cat.Load().byName[name]
	startGen := r.gen[name]
	r.mu.Unlock()
	if !ok {
		return OAuthStartResult{}, fmt.Errorf("unknown integration %q", name)
	}
	if !r.integrationUsesOAuth(ig) {
		return OAuthStartResult{}, fmt.Errorf("%s does not use per-user OAuth sign-in", ig.Label)
	}
	cleanRedirect, err := r.validateOAuthRedirectURI(redirectURI)
	if err != nil {
		return OAuthStartResult{}, err
	}

	var authURL, tokenURL, revokeURL, userInfoURL, userInfoField, tokenField, refreshField, tokenAuthMethod string
	var scopes []string
	var extraParams map[string]string
	usePKCE := true
	var clientID, clientSecret, clientSecretEnv string
	var secretFromStore bool

	if ig.OAuth != nil {
		authURL = ig.OAuth.AuthorizeURL
		tokenURL = ig.OAuth.TokenURL
		revokeURL = ig.OAuth.RevokeURL
		userInfoURL = ig.OAuth.UserInfoURL
		userInfoField = ig.OAuth.UserInfoField
		tokenField = ig.OAuth.TokenField
		refreshField = ig.OAuth.RefreshTokenField
		tokenAuthMethod = ig.OAuth.TokenAuthMethod
		scopes = append([]string(nil), ig.OAuth.Scopes...)
		extraParams = ig.OAuth.ExtraAuthParams
		if ig.OAuth.PKCE != nil {
			usePKCE = *ig.OAuth.PKCE
		}
		clientID, clientSecret, clientSecretEnv, secretFromStore, err = r.resolveOAuthClientCredentials(ig.Name, ig.OAuth)
		if err != nil {
			return OAuthStartResult{}, fmt.Errorf("%s OAuth not configured: %w", ig.Label, err)
		}
	}

	// For remote MCP servers, auto-discover OAuth 2.1 endpoints (RFC 9728 / RFC 8414)
	// and dynamically register a public PKCE client (RFC 7591) when not configured statically.
	if ig.Type == "mcp" && (authURL == "" || tokenURL == "" || clientID == "") {
		meta, derr := r.discoverOAuthForMCP(ctx, ig.MCPURL, "")
		if derr != nil {
			return OAuthStartResult{}, fmt.Errorf("discover OAuth for %s: %w", ig.Label, derr)
		}
		if authURL == "" {
			authURL = meta.AuthorizeURL
		}
		if tokenURL == "" {
			tokenURL = meta.TokenURL
		}
		if revokeURL == "" {
			revokeURL = meta.RevokeURL
		}
		if len(scopes) == 0 && len(meta.ScopesSupported) > 0 {
			scopes = meta.ScopesSupported
		}
		if clientID == "" {
			if meta.RegistrationEndpoint == "" {
				return OAuthStartResult{}, fmt.Errorf("%s requires an OAuth client_id (server does not advertise dynamic client registration)", ig.Label)
			}
			dcr, rerr := r.ensureDCRClient(ctx, meta.RegistrationEndpoint, cleanRedirect)
			if rerr != nil {
				return OAuthStartResult{}, fmt.Errorf("register OAuth client with %s: %w", ig.Label, rerr)
			}
			clientID = dcr.ClientID
			clientSecret = dcr.ClientSecret
			if tokenAuthMethod == "" {
				tokenAuthMethod = dcr.TokenAuthMethod
			}
		}
	}

	if !isHTTPSOrLoopbackURL(authURL) || !isHTTPSOrLoopbackURL(tokenURL) || clientID == "" {
		return OAuthStartResult{}, fmt.Errorf("%s is missing valid OAuth authorize_url, token_url, or client_id", ig.Label)
	}

	state, err := randomBase64URL(24)
	if err != nil {
		return OAuthStartResult{}, err
	}
	var verifier string
	if usePKCE {
		verifier, err = randomBase64URL(32)
		if err != nil {
			return OAuthStartResult{}, err
		}
	}

	au, err := url.Parse(authURL)
	if err != nil {
		return OAuthStartResult{}, fmt.Errorf("invalid authorize_url: %w", err)
	}
	q := au.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", cleanRedirect)
	q.Set("state", state)
	if len(scopes) > 0 {
		q.Set("scope", strings.Join(scopes, " "))
	}
	if usePKCE {
		q.Set("code_challenge", pkceS256Challenge(verifier))
		q.Set("code_challenge_method", "S256")
	}
	for k, v := range extraParams {
		k = strings.TrimSpace(k)
		if k != "" && !strings.EqualFold(k, "state") && !strings.EqualFold(k, "redirect_uri") && !strings.EqualFold(k, "client_id") {
			q.Set(k, v)
		}
	}
	au.RawQuery = q.Encode()

	expiresAt := time.Now().Add(10 * time.Minute)
	r.mu.Lock()
	if r.gen[ig.Name] != startGen || r.closeCtx.Err() != nil {
		r.mu.Unlock()
		return OAuthStartResult{}, errors.New("OAuth sign-in was cancelled or superseded")
	}
	r.gen[ig.Name]++
	gen := r.gen[ig.Name]
	// Starting another login supersedes in-flight discovery but does not
	// replace the current credentials. Completion invalidates the session.
	if old := r.mcpSessions[ig.Name]; old != nil {
		next := *old
		next.authGen = gen
		r.mcpSessions[ig.Name] = &next
	}
	if r.oauthPending == nil {
		r.oauthPending = make(map[string]*pendingOAuthState)
	}
	r.oauthPending[ig.Name] = &pendingOAuthState{
		integration:       ig.Name,
		state:             state,
		codeVerifier:      verifier,
		redirectURI:       cleanRedirect,
		authorizeURL:      au.String(),
		tokenURL:          tokenURL,
		revokeURL:         revokeURL,
		userInfoURL:       userInfoURL,
		userInfoField:     userInfoField,
		clientID:          clientID,
		clientSecret:      clientSecret,
		clientSecretEnv:   clientSecretEnv,
		secretFromStore:   secretFromStore,
		tokenAuthMethod:   tokenAuthMethod,
		tokenField:        tokenField,
		refreshTokenField: refreshField,
		expiresAt:         expiresAt,
		gen:               gen,
	}
	r.mu.Unlock()

	return OAuthStartResult{
		Integration:  ig.Name,
		AuthorizeURL: au.String(),
		State:        state,
		ExpiresAt:    expiresAt.Unix(),
	}, nil
}

// CompleteOAuth verifies the single-use state, exchanges the authorization code server-to-server
// using the stored PKCE verifier and server-side client secret, and saves tokens per user.
func (r *Registry) CompleteOAuth(ctx context.Context, name, code, state string) (string, string, error) {
	code = strings.TrimSpace(code)
	state = strings.TrimSpace(state)
	if code == "" || state == "" {
		return "", "", errors.New("missing OAuth code or state")
	}

	// Look up pending OAuth flow by explicit name or matching state token.
	r.mu.Lock()
	var pend *pendingOAuthState
	targetName := strings.ToLower(strings.TrimSpace(name))
	if targetName != "" {
		if p := r.oauthPending[targetName]; p != nil && subtle.ConstantTimeCompare([]byte(p.state), []byte(state)) == 1 {
			pend = p
			delete(r.oauthPending, targetName)
		}
	} else {
		for k, p := range r.oauthPending {
			if p != nil && subtle.ConstantTimeCompare([]byte(p.state), []byte(state)) == 1 {
				pend = p
				targetName = k
				delete(r.oauthPending, k)
				break
			}
		}
	}
	r.mu.Unlock()

	if pend == nil {
		return "", "", errors.New("OAuth sign-in expired or does not match an active request — click Connect again")
	}
	if time.Now().After(pend.expiresAt) {
		return "", "", errors.New("OAuth sign-in timed out — click Connect again")
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", pend.redirectURI)
	if pend.codeVerifier != "" {
		form.Set("code_verifier", pend.codeVerifier)
	}
	authMethod := pend.tokenAuthMethod
	if authMethod == "" {
		if pend.clientSecret != "" {
			authMethod = "client_secret_post"
		} else {
			authMethod = "none"
		}
	}
	if authMethod != "client_secret_basic" {
		form.Set("client_id", pend.clientID)
		if pend.clientSecret != "" && authMethod == "client_secret_post" {
			form.Set("client_secret", pend.clientSecret)
		}
	}

	exCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(exCtx, http.MethodPost, pend.tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if authMethod == "client_secret_basic" && pend.clientSecret != "" {
		req.SetBasicAuth(pend.clientID, pend.clientSecret)
	}

	resp, err := r.noRedirectHTTPClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("OAuth token exchange failed: %w", err)
	}
	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := extractOAuthError(rawBody)
		if msg == "" {
			msg = resp.Status
		}
		return "", "", fmt.Errorf("OAuth token exchange rejected (%d): %s", resp.StatusCode, msg)
	}

	var parsed map[string]any
	if err := json.Unmarshal(rawBody, &parsed); err != nil {
		return "", "", fmt.Errorf("decode OAuth token response: %w", err)
	}
	if okFlag, hasOK := parsed["ok"].(bool); hasOK && !okFlag {
		return "", "", fmt.Errorf("OAuth provider error: %s", extractOAuthError(rawBody))
	}

	tokenField := pend.tokenField
	if tokenField == "" {
		tokenField = "access_token"
	}
	accessTok := lookupDotString(parsed, tokenField)
	if accessTok == "" && tokenField != "access_token" {
		accessTok = lookupDotString(parsed, "access_token")
	}
	if accessTok == "" {
		return "", "", errors.New("OAuth provider did not return an access_token")
	}
	refreshField := pend.refreshTokenField
	if refreshField == "" {
		refreshField = "refresh_token"
	}
	refreshTok := lookupDotString(parsed, refreshField)
	if refreshTok == "" && refreshField != "refresh_token" {
		refreshTok = lookupDotString(parsed, "refresh_token")
	}
	tokenType := lookupDotString(parsed, "token_type")
	if tokenType == "" {
		tokenType = "Bearer"
	}
	scope := lookupDotString(parsed, "scope")
	var expiresAt int64
	if expSec := lookupDotInt64(parsed, "expires_in"); expSec > 0 {
		expiresAt = time.Now().Add(time.Duration(expSec) * time.Second).Unix()
	}

	account := extractAccountFromMap(parsed, pend.userInfoField)
	if account == "" && pend.userInfoURL != "" {
		account = r.fetchOAuthUserInfo(exCtx, pend.userInfoURL, pend.userInfoField, accessTok)
	}
	if account == "" {
		account = "Signed in"
	}

	saved := savedOAuthToken{
		AccessToken:       accessTok,
		RefreshToken:      refreshTok,
		TokenType:         tokenType,
		Scope:             scope,
		Account:           account,
		ExpiresAt:         expiresAt,
		TokenURL:          pend.tokenURL,
		RevokeURL:         pend.revokeURL,
		ClientID:          pend.clientID,
		ClientSecretEnv:   pend.clientSecretEnv,
		TokenAuthMethod:   authMethod,
		TokenField:        pend.tokenField,
		RefreshTokenField: pend.refreshTokenField,
	}
	if pend.clientSecretEnv == "" && !pend.secretFromStore && pend.clientSecret != "" {
		saved.ClientSecret = pend.clientSecret
	}

	r.mu.Lock()
	stillCurrent := r.gen[targetName] == pend.gen && r.closeCtx.Err() == nil
	var saveErr error
	if stillCurrent {
		saveErr = r.saveUserOAuthToken(targetName, saved)
		if saveErr == nil {
			r.gen[targetName]++ // invalidate any refresh of the previous credentials
			delete(r.mcpSessions, targetName)
		}
	}
	r.mu.Unlock()
	if !stillCurrent {
		return "", "", errors.New("OAuth sign-in was cancelled or superseded")
	}
	if saveErr != nil {
		return "", "", fmt.Errorf("save OAuth credentials: %w", saveErr)
	}

	// If this is a remote MCP server, eagerly refresh its per-user tool catalog.
	if snap := r.cat.Load(); snap != nil {
		if ig, ok := snap.byName[targetName]; ok && ig.Type == "mcp" {
			_, _ = r.RefreshMCPTools(ctx, targetName)
		}
	}
	return targetName, account, nil
}

func (r *Registry) fetchOAuthUserInfo(ctx context.Context, infoURL, field, accessToken string) string {
	if !isHTTPSOrLoopbackURL(infoURL) || accessToken == "" {
		return ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, infoURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	resp, err := r.noRedirectHTTPClient.Do(req)
	if err != nil {
		return ""
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal(body, &obj) != nil {
		return ""
	}
	return extractAccountFromMap(obj, field)
}

func extractAccountFromMap(obj map[string]any, preferredField string) string {
	if preferredField != "" {
		if v := lookupDotString(obj, preferredField); v != "" {
			return v
		}
	}
	for _, path := range []string{"email", "user.email", "authed_user.email", "login", "preferred_username", "user", "name", "team.name"} {
		if v := lookupDotString(obj, path); v != "" {
			return v
		}
	}
	return ""
}

func lookupDotString(obj map[string]any, dotPath string) string {
	cur := any(obj)
	for _, seg := range strings.Split(dotPath, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur, ok = m[seg]
		if !ok {
			return ""
		}
	}
	s, _ := cur.(string)
	return strings.TrimSpace(s)
}

func lookupDotInt64(obj map[string]any, dotPath string) int64 {
	cur := any(obj)
	for _, seg := range strings.Split(dotPath, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return 0
		}
		cur, ok = m[seg]
		if !ok {
			return 0
		}
	}
	switch v := cur.(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case json.Number:
		n, _ := v.Int64()
		return n
	default:
		return 0
	}
}

func extractOAuthError(raw []byte) string {
	var e struct {
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
		Message          string `json:"message"`
	}
	if json.Unmarshal(raw, &e) == nil {
		if e.ErrorDescription != "" {
			return e.ErrorDescription
		}
		if e.Error != "" {
			return e.Error
		}
		if e.Message != "" {
			return e.Message
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 240 {
		s = s[:240] + "…"
	}
	return s
}

func (r *Registry) readUserOAuthToken(name string) (savedOAuthToken, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !integrationNameRe.MatchString(name) || r.cfg.DataDir == "" {
		return savedOAuthToken{}, false
	}
	root, err := os.OpenRoot(r.cfg.UserOAuthDir())
	if err != nil {
		return savedOAuthToken{}, false
	}
	defer root.Close()
	fname := name + ".json"
	st, err := root.Lstat(fname)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() || st.Size() > 64<<10 {
		return savedOAuthToken{}, false
	}
	f, err := root.Open(fname)
	if err != nil {
		return savedOAuthToken{}, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return savedOAuthToken{}, false
	}
	var tok savedOAuthToken
	if err := json.Unmarshal(raw, &tok); err != nil || strings.TrimSpace(tok.AccessToken) == "" {
		return savedOAuthToken{}, false
	}
	return tok, true
}

func (r *Registry) saveUserOAuthToken(name string, tok savedOAuthToken) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if !integrationNameRe.MatchString(name) || r.cfg.DataDir == "" {
		return errors.New("invalid integration name or data dir")
	}
	dir := r.cfg.UserOAuthDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	fname := name + ".json"
	if st, err := root.Lstat(fname); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to write through OAuth token symlink")
	}
	payload, err := json.MarshalIndent(tok, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	return writeRootFileAtomic(root, fname, payload, 0o600)
}

func (r *Registry) removeUserOAuthToken(name string) error {
	if !integrationNameRe.MatchString(name) || r.cfg.DataDir == "" {
		return nil
	}
	root, err := os.OpenRoot(r.cfg.UserOAuthDir())
	if err != nil {
		return err
	}
	defer root.Close()
	return root.Remove(name + ".json")
}

// oauthAccessToken returns a valid per-user Bearer token for ig, refreshing automatically
// when close to expiry (or when forceRefresh is true after a 401).
func (r *Registry) oauthAccessToken(ctx context.Context, ig IntegrationConfig, forceRefresh bool) (string, []string, error) {
	r.mu.Lock()
	gen := r.gen[ig.Name]
	current, exists := r.cat.Load().byName[ig.Name]
	closed := r.closeCtx.Err() != nil
	r.mu.Unlock()
	if closed || !exists || !sameAuthConfig(ig, current) {
		return "", nil, errors.New("OAuth configuration changed or registry closed")
	}
	tok, ok := r.readUserOAuthToken(ig.Name)
	if !ok {
		return "", nil, fmt.Errorf("%s is not connected yet — open Skills and click Connect %s", ig.Label, ig.Label)
	}
	needsRefresh := forceRefresh || (tok.ExpiresAt > 0 && time.Now().Add(60*time.Second).Unix() >= tok.ExpiresAt)
	if needsRefresh && tok.RefreshToken != "" && isHTTPSOrLoopbackURL(tok.TokenURL) {
		r.oauthRefreshMu.Lock()
		defer r.oauthRefreshMu.Unlock()
		// Another refresh, reconnect or disconnect may have won while waiting.
		cur, ok := r.readUserOAuthToken(ig.Name)
		r.mu.Lock()
		valid := r.gen[ig.Name] == gen && r.closeCtx.Err() == nil
		r.mu.Unlock()
		if !ok || !valid {
			return "", nil, errors.New("OAuth credentials changed")
		}
		if cur == tok {
			refreshed, err := r.refreshOAuthTokenLocked(ctx, ig, cur)
			r.mu.Lock()
			if r.gen[ig.Name] != gen || r.closeCtx.Err() != nil {
				r.mu.Unlock()
				return "", nil, errors.New("OAuth credentials changed")
			}
			if err == nil {
				err = r.saveUserOAuthToken(ig.Name, refreshed)
			}
			r.mu.Unlock()
			if err == nil {
				tok = refreshed
			} else if forceRefresh || (tok.ExpiresAt > 0 && time.Now().Unix() >= tok.ExpiresAt) {
				return "", nil, fmt.Errorf("%s sign-in expired — open Skills and reconnect %s (%v)", ig.Label, ig.Label, err)
			}
		} else {
			tok = cur
		}
	} else if forceRefresh {
		return "", nil, fmt.Errorf("%s authorization expired — open Skills and reconnect %s", ig.Label, ig.Label)
	}

	var secrets []string
	if len(tok.AccessToken) >= 6 {
		secrets = append(secrets, tok.AccessToken)
	}
	if len(tok.RefreshToken) >= 6 {
		secrets = append(secrets, tok.RefreshToken)
	}
	return tok.AccessToken, secrets, nil
}

func (r *Registry) refreshOAuthTokenLocked(ctx context.Context, ig IntegrationConfig, cur savedOAuthToken) (savedOAuthToken, error) {
	clientID := cur.ClientID
	clientSecret := cur.ClientSecret
	if ig.OAuth != nil {
		if cid, csec, _, _, err := r.resolveOAuthClientCredentials(ig.Name, ig.OAuth); err == nil {
			if cid != "" {
				clientID = cid
			}
			if csec != "" {
				clientSecret = csec
			}
		}
	} else if cur.ClientSecretEnv != "" {
		if v := strings.TrimSpace(os.Getenv(cur.ClientSecretEnv)); v != "" {
			clientSecret = v
		}
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", cur.RefreshToken)
	authMethod := cur.TokenAuthMethod
	if authMethod != "client_secret_basic" {
		if clientID != "" {
			form.Set("client_id", clientID)
		}
		if clientSecret != "" && authMethod != "none" {
			form.Set("client_secret", clientSecret)
		}
	}

	rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(rctx, http.MethodPost, cur.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return cur, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if authMethod == "client_secret_basic" && clientSecret != "" {
		req.SetBasicAuth(clientID, clientSecret)
	}
	resp, err := r.noRedirectHTTPClient.Do(req)
	if err != nil {
		return cur, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return cur, fmt.Errorf("refresh failed (%d): %s", resp.StatusCode, extractOAuthError(raw))
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return cur, err
	}
	tokField := cur.TokenField
	if tokField == "" {
		tokField = "access_token"
	}
	nextTok := lookupDotString(parsed, tokField)
	if nextTok == "" {
		nextTok = lookupDotString(parsed, "access_token")
	}
	if nextTok == "" {
		return cur, errors.New("refresh response missing access_token")
	}
	updated := cur
	updated.AccessToken = nextTok
	refField := cur.RefreshTokenField
	if refField == "" {
		refField = "refresh_token"
	}
	if nr := lookupDotString(parsed, refField); nr != "" {
		updated.RefreshToken = nr
	} else if nr := lookupDotString(parsed, "refresh_token"); nr != "" {
		updated.RefreshToken = nr
	}
	if expSec := lookupDotInt64(parsed, "expires_in"); expSec > 0 {
		updated.ExpiresAt = time.Now().Add(time.Duration(expSec) * time.Second).Unix()
	}
	return updated, nil
}

func (r *Registry) revokeOAuth(ctx context.Context, ig IntegrationConfig, tok savedOAuthToken) {
	revokeURL := tok.RevokeURL
	if revokeURL == "" && ig.OAuth != nil {
		revokeURL = ig.OAuth.RevokeURL
	}
	if isHTTPSOrLoopbackURL(revokeURL) && tok.AccessToken != "" {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		form := url.Values{}
		form.Set("token", tok.AccessToken)
		if req, err := http.NewRequestWithContext(rctx, http.MethodPost, revokeURL, strings.NewReader(form.Encode())); err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if resp, err := r.noRedirectHTTPClient.Do(req); err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				resp.Body.Close()
			}
		}
	}
}

var wwwAuthResourceMetaRe = regexp.MustCompile(`(?i)resource_metadata="([^"]+)"`)

// discoverOAuthForMCP discovers OAuth 2.1 authorization endpoints for a remote MCP server
// per RFC 9728 (Protected Resource Metadata) and RFC 8414 (Authorization Server Metadata).
func (r *Registry) discoverOAuthForMCP(ctx context.Context, mcpURL, wwwAuthHeader string) (discoveredOAuthMeta, error) {
	u, err := url.Parse(strings.TrimSpace(mcpURL))
	if err != nil || !isHTTPSOrLoopbackURL(mcpURL) {
		return discoveredOAuthMeta{}, errors.New("invalid MCP URL")
	}
	origin := strings.ToLower(u.Scheme) + "://" + u.Host

	var prmCandidates []string
	if m := wwwAuthResourceMetaRe.FindStringSubmatch(wwwAuthHeader); len(m) == 2 && isHTTPSOrLoopbackURL(m[1]) {
		prmCandidates = append(prmCandidates, m[1])
	}
	trimmedPath := strings.TrimRight(u.Path, "/")
	if trimmedPath != "" {
		prmCandidates = append(prmCandidates, origin+"/.well-known/oauth-protected-resource"+trimmedPath)
	}
	prmCandidates = append(prmCandidates, origin+"/.well-known/oauth-protected-resource")

	var authServerOrigin string
	var prmScopes []string
	var resourceID string
	for _, cand := range prmCandidates {
		var prm struct {
			Resource             string   `json:"resource"`
			AuthorizationServers []string `json:"authorization_servers"`
			ScopesSupported      []string `json:"scopes_supported"`
		}
		if r.fetchDiscoveryJSON(ctx, cand, &prm) == nil && len(prm.AuthorizationServers) > 0 {
			if isHTTPSOrLoopbackURL(prm.AuthorizationServers[0]) {
				authServerOrigin = strings.TrimRight(prm.AuthorizationServers[0], "/")
				prmScopes = prm.ScopesSupported
				resourceID = prm.Resource
				break
			}
		}
	}
	if authServerOrigin == "" {
		authServerOrigin = origin
	}

	asU, err := url.Parse(authServerOrigin)
	if err != nil || !isHTTPSOrLoopbackURL(authServerOrigin) {
		return discoveredOAuthMeta{}, errors.New("invalid discovered authorization server URL")
	}
	asOrigin := strings.ToLower(asU.Scheme) + "://" + asU.Host
	asPath := strings.TrimRight(asU.Path, "/")
	var asCandidates []string
	if asPath != "" {
		asCandidates = append(asCandidates,
			asOrigin+"/.well-known/oauth-authorization-server"+asPath,
			asOrigin+"/.well-known/openid-configuration"+asPath,
			authServerOrigin+"/.well-known/openid-configuration",
		)
	}
	asCandidates = append(asCandidates,
		asOrigin+"/.well-known/oauth-authorization-server",
		asOrigin+"/.well-known/openid-configuration",
	)

	for _, cand := range asCandidates {
		var asm struct {
			AuthorizationEndpoint string   `json:"authorization_endpoint"`
			TokenEndpoint         string   `json:"token_endpoint"`
			RevocationEndpoint    string   `json:"revocation_endpoint"`
			RegistrationEndpoint  string   `json:"registration_endpoint"`
			ScopesSupported       []string `json:"scopes_supported"`
		}
		if r.fetchDiscoveryJSON(ctx, cand, &asm) == nil && isHTTPSOrLoopbackURL(asm.AuthorizationEndpoint) && isHTTPSOrLoopbackURL(asm.TokenEndpoint) {
			scopes := prmScopes
			if len(scopes) == 0 {
				scopes = asm.ScopesSupported
			}
			out := discoveredOAuthMeta{
				AuthorizeURL:    asm.AuthorizationEndpoint,
				TokenURL:        asm.TokenEndpoint,
				ScopesSupported: scopes,
				Resource:        resourceID,
			}
			if isHTTPSOrLoopbackURL(asm.RevocationEndpoint) {
				out.RevokeURL = asm.RevocationEndpoint
			}
			if isHTTPSOrLoopbackURL(asm.RegistrationEndpoint) {
				out.RegistrationEndpoint = asm.RegistrationEndpoint
			}
			return out, nil
		}
	}
	return discoveredOAuthMeta{}, fmt.Errorf("could not discover OAuth 2.1 metadata at %s", authServerOrigin)
}

func (r *Registry) fetchDiscoveryJSON(ctx context.Context, targetURL string, dst any) error {
	if !isHTTPSOrLoopbackURL(targetURL) {
		return errors.New("unsafe discovery URL")
	}
	dctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(dctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return json.Unmarshal(raw, dst)
}

// ensureDCRClient performs RFC 7591 Dynamic Client Registration once per (registrationEndpoint, redirectURI)
// and caches the client registration in <ServerDataDir>/mcp_clients/ (0600).
func (r *Registry) ensureDCRClient(ctx context.Context, regEndpoint, redirectURI string) (cachedDCRClient, error) {
	if !isHTTPSOrLoopbackURL(regEndpoint) {
		return cachedDCRClient{}, errors.New("invalid registration_endpoint URL")
	}
	sum := sha256.Sum256([]byte(regEndpoint + "\x00" + redirectURI))
	fname := hex.EncodeToString(sum[:16]) + ".json"
	dir := r.cfg.ManagedMCPClientsDir()

	if dir != "" {
		if root, err := os.OpenRoot(dir); err == nil {
			if st, err := root.Lstat(fname); err == nil && st.Mode()&os.ModeSymlink == 0 && st.Mode().IsRegular() && st.Size() <= 32<<10 {
				if f, err := root.Open(fname); err == nil {
					raw, _ := io.ReadAll(io.LimitReader(f, 32<<10))
					f.Close()
					var cached cachedDCRClient
					if json.Unmarshal(raw, &cached) == nil && cached.ClientID != "" {
						root.Close()
						return cached, nil
					}
				}
			}
			root.Close()
		}
	}

	reqBody, _ := json.Marshal(map[string]any{
		"client_name":                "DXH Work",
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(dctx, http.MethodPost, regEndpoint, bytes.NewReader(reqBody))
	if err != nil {
		return cachedDCRClient{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := r.noRedirectHTTPClient.Do(req)
	if err != nil {
		return cachedDCRClient{}, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return cachedDCRClient{}, fmt.Errorf("DCR rejected (%d): %s", resp.StatusCode, extractOAuthError(raw))
	}
	var regResp struct {
		ClientID        string `json:"client_id"`
		ClientSecret    string `json:"client_secret"`
		TokenAuthMethod string `json:"token_endpoint_auth_method"`
	}
	if err := json.Unmarshal(raw, &regResp); err != nil || strings.TrimSpace(regResp.ClientID) == "" {
		return cachedDCRClient{}, errors.New("DCR response missing client_id")
	}
	client := cachedDCRClient{
		ClientID:        strings.TrimSpace(regResp.ClientID),
		ClientSecret:    strings.TrimSpace(regResp.ClientSecret),
		TokenAuthMethod: strings.TrimSpace(regResp.TokenAuthMethod),
		RegistrationURL: regEndpoint,
		RedirectURI:     redirectURI,
		RegisteredAt:    time.Now().Unix(),
	}
	if dir != "" && os.MkdirAll(dir, 0o700) == nil {
		if root, err := os.OpenRoot(dir); err == nil {
			if payload, err := json.MarshalIndent(client, "", "  "); err == nil {
				_ = writeRootFileAtomic(root, fname, append(payload, '\n'), 0o600)
			}
			root.Close()
		}
	}
	return client, nil
}
