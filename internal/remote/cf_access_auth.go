package remote

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

const (
	maxPendingDeviceLogins = 128
	deviceLoginTTL         = 5 * time.Minute
	deviceLoginPollSec     = 2
	cfAccessJWKSTTL        = 10 * time.Minute
	cfAccessJWKSMinRefresh = 15 * time.Second
	cfAccessClockSkew      = 30 * time.Second
)

// CFAccessConfig enables browser SSO device-login on /auth/login using Cloudflare Access.
// Cloudflare Access enforces Google/IdP login at the edge on /auth/login* and injects a signed
// Cf-Access-Jwt-Assertion header; dxh server cryptographically verifies that JWT against
// Cloudflare's JWKS before issuing or looking up the user's personal workspace key.
type CFAccessConfig struct {
	// TeamDomain is your Cloudflare Access team domain (e.g. "causalfoundry.cloudflareaccess.com").
	TeamDomain string
	// Audience is the Cloudflare Access Application Audience (AUD) tag.
	Audience string
	// AccountsFile is the 0600 JSON file mapping normalized email -> personal dxw1_... workspace key.
	AccountsFile string
	// AllowedRules optionally restricts which verified emails may sign in (defense-in-depth
	// alongside the Cloudflare Access policy). Each entry is an exact email ("alice@gmail.com")
	// or a domain suffix ("@causalfoundry.ai"). Empty allows any email verified by Cloudflare Access.
	AllowedRules []string
	// CertsURL optionally overrides https://<TeamDomain>/cdn-cgi/access/certs (for tests).
	CertsURL string
	// HTTPClient optionally overrides the HTTP client used to fetch JWKS certs (for tests).
	HTTPClient *http.Client
}

// ParseAllowedAuthRules splits a comma/whitespace-separated allowlist string into normalized rules.
func ParseAllowedAuthRules(raw string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == ';'
	}) {
		p := strings.ToLower(strings.TrimSpace(part))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

type accountRecord struct {
	WorkspaceKey string    `json:"workspace_key"`
	CreatedAt    time.Time `json:"created_at"`
}

type accountsFilePayload struct {
	Users map[string]accountRecord `json:"users"`
}

type pendingDeviceLogin struct {
	deviceCode   string
	userCode     string
	csrfToken    string
	expiresAt    time.Time
	approved     bool
	email        string
	workspaceKey string
}

type cfAccessAuth struct {
	cfg        CFAccessConfig
	teamDomain string
	issuer     string
	certsURL   string
	httpClient *http.Client
	allowed    []string

	jwksMu      sync.Mutex
	jwksKeys    map[string]*rsa.PublicKey
	jwksFetched time.Time

	acctMu   sync.Mutex
	accounts map[string]accountRecord

	loginMu     sync.Mutex
	byDevice    map[string]*pendingDeviceLogin
	byUserCode  map[string]*pendingDeviceLogin
}

func normalizeCFTeamDomain(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimRight(s, "/")
	if idx := strings.IndexByte(s, '/'); idx >= 0 {
		s = s[:idx]
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func newCFAccessAuth(cfg CFAccessConfig) (*cfAccessAuth, error) {
	team := normalizeCFTeamDomain(cfg.TeamDomain)
	if team == "" {
		return nil, errors.New("cloudflare access team domain is required")
	}
	aud := strings.TrimSpace(cfg.Audience)
	if aud == "" {
		return nil, errors.New("cloudflare access audience (AUD) is required")
	}
	certsURL := strings.TrimSpace(cfg.CertsURL)
	if certsURL == "" {
		certsURL = "https://" + team + "/cdn-cgi/access/certs"
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 8 * time.Second}
	}
	var allowed []string
	for _, r := range cfg.AllowedRules {
		if nr := strings.ToLower(strings.TrimSpace(r)); nr != "" {
			allowed = append(allowed, nr)
		}
	}
	a := &cfAccessAuth{
		cfg:        cfg,
		teamDomain: team,
		issuer:     "https://" + team,
		certsURL:   certsURL,
		httpClient: hc,
		allowed:    allowed,
		jwksKeys:   make(map[string]*rsa.PublicKey),
		accounts:   make(map[string]accountRecord),
		byDevice:   make(map[string]*pendingDeviceLogin),
		byUserCode: make(map[string]*pendingDeviceLogin),
	}
	if err := a.loadAccounts(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *cfAccessAuth) loadAccounts() error {
	path := strings.TrimSpace(a.cfg.AccountsFile)
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read accounts file: %w", err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	var payload accountsFilePayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("parse accounts file: %w", err)
	}
	for email, rec := range payload.Users {
		norm := strings.ToLower(strings.TrimSpace(email))
		if norm == "" || !IsWorkspaceKey(rec.WorkspaceKey) {
			continue
		}
		if _, _, err := WorkspaceVerifiers(rec.WorkspaceKey); err != nil {
			continue
		}
		a.accounts[norm] = rec
	}
	return nil
}

func (a *cfAccessAuth) saveAccountsLocked() error {
	path := strings.TrimSpace(a.cfg.AccountsFile)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	payload := accountsFilePayload{Users: make(map[string]accountRecord, len(a.accounts))}
	for k, v := range a.accounts {
		payload.Users[k] = v
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func (a *cfAccessAuth) existingVerifiers() map[string]string {
	a.acctMu.Lock()
	defer a.acctMu.Unlock()
	out := make(map[string]string, len(a.accounts))
	for _, rec := range a.accounts {
		if h, d, err := WorkspaceVerifiers(rec.WorkspaceKey); err == nil {
			out[h] = d
		}
	}
	return out
}

func (a *cfAccessAuth) getOrCreateWorkspaceKey(email string) (key, hostVerifier, dirVerifier string, err error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	if norm == "" || !strings.Contains(norm, "@") {
		return "", "", "", errors.New("invalid email")
	}
	a.acctMu.Lock()
	defer a.acctMu.Unlock()
	if rec, ok := a.accounts[norm]; ok {
		h, d, err := WorkspaceVerifiers(rec.WorkspaceKey)
		if err == nil {
			return rec.WorkspaceKey, h, d, nil
		}
	}
	key, _, err = NewWorkspaceKey()
	if err != nil {
		return "", "", "", err
	}
	h, d, err := WorkspaceVerifiers(key)
	if err != nil {
		return "", "", "", err
	}
	a.accounts[norm] = accountRecord{
		WorkspaceKey: key,
		CreatedAt:    time.Now().UTC(),
	}
	if err := a.saveAccountsLocked(); err != nil {
		delete(a.accounts, norm)
		return "", "", "", fmt.Errorf("persist account: %w", err)
	}
	return key, h, d, nil
}

func (a *cfAccessAuth) isEmailAllowed(email string) bool {
	norm := strings.ToLower(strings.TrimSpace(email))
	if norm == "" || !strings.Contains(norm, "@") {
		return false
	}
	if len(a.allowed) == 0 {
		return true
	}
	for _, rule := range a.allowed {
		if strings.HasPrefix(rule, "@") {
			if strings.HasSuffix(norm, rule) && len(norm) > len(rule) {
				return true
			}
		} else if norm == rule {
			return true
		}
	}
	return false
}

// verifyRequestJWT extracts and cryptographically verifies Cloudflare Access's RS256 JWT
// from Cf-Access-Jwt-Assertion (header) or CF_Authorization (cookie).
func (a *cfAccessAuth) verifyRequestJWT(r *http.Request) (string, error) {
	token := strings.TrimSpace(r.Header.Get("Cf-Access-Jwt-Assertion"))
	if token == "" {
		if c, err := r.Cookie("CF_Authorization"); err == nil {
			token = strings.TrimSpace(c.Value)
		}
	}
	if token == "" {
		return "", errors.New("missing Cloudflare Access JWT (protect /auth/login with Cloudflare Access)")
	}
	return a.verifyJWT(token, time.Now())
}

func (a *cfAccessAuth) verifyJWT(token string, now time.Time) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", errors.New("malformed JWT")
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", errors.New("invalid JWT header encoding")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return "", errors.New("invalid JWT header JSON")
	}
	if hdr.Alg != "RS256" {
		return "", fmt.Errorf("unsupported JWT algorithm %q", hdr.Alg)
	}
	if strings.TrimSpace(hdr.Kid) == "" {
		return "", errors.New("missing JWT kid")
	}

	pub, err := a.lookupRSAPublicKey(hdr.Kid)
	if err != nil {
		return "", err
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", errors.New("invalid JWT signature encoding")
	}
	signedInput := parts[0] + "." + parts[1]
	digest := sha256.Sum256([]byte(signedInput))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sigBytes); err != nil {
		return "", errors.New("invalid JWT signature")
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", errors.New("invalid JWT payload encoding")
	}
	var claims struct {
		Aud   json.RawMessage `json:"aud"`
		Iss   string          `json:"iss"`
		Email string          `json:"email"`
		Exp   int64           `json:"exp"`
		Nbf   int64           `json:"nbf"`
	}
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return "", errors.New("invalid JWT claims JSON")
	}

	if claims.Exp <= 0 || now.After(time.Unix(claims.Exp, 0).Add(cfAccessClockSkew)) {
		return "", errors.New("expired Cloudflare Access JWT")
	}
	if claims.Nbf > 0 && now.Add(cfAccessClockSkew).Before(time.Unix(claims.Nbf, 0)) {
		return "", errors.New("Cloudflare Access JWT not yet valid")
	}
	if strings.TrimRight(strings.ToLower(strings.TrimSpace(claims.Iss)), "/") != a.issuer {
		return "", fmt.Errorf("unexpected JWT issuer %q", claims.Iss)
	}
	if !jwtAudienceMatches(claims.Aud, a.cfg.Audience) {
		return "", errors.New("JWT audience mismatch")
	}

	email := strings.ToLower(strings.TrimSpace(claims.Email))
	if email == "" || !strings.Contains(email, "@") {
		return "", errors.New("JWT missing verified email claim")
	}
	return email, nil
}

func jwtAudienceMatches(raw json.RawMessage, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" || len(raw) == 0 {
		return false
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return subtle.ConstantTimeCompare([]byte(single), []byte(want)) == 1
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		for _, v := range list {
			if subtle.ConstantTimeCompare([]byte(v), []byte(want)) == 1 {
				return true
			}
		}
	}
	return false
}

func (a *cfAccessAuth) lookupRSAPublicKey(kid string) (*rsa.PublicKey, error) {
	a.jwksMu.Lock()
	defer a.jwksMu.Unlock()

	now := time.Now()
	if pub, ok := a.jwksKeys[kid]; ok && now.Sub(a.jwksFetched) < cfAccessJWKSTTL {
		return pub, nil
	}
	if !a.jwksFetched.IsZero() && now.Sub(a.jwksFetched) < cfAccessJWKSMinRefresh {
		if pub, ok := a.jwksKeys[kid]; ok {
			return pub, nil
		}
		return nil, fmt.Errorf("unknown Cloudflare Access signing key %q", kid)
	}
	keys, err := a.fetchJWKS()
	if err != nil {
		if pub, ok := a.jwksKeys[kid]; ok {
			return pub, nil
		}
		return nil, fmt.Errorf("fetch Cloudflare Access certs: %w", err)
	}
	a.jwksKeys = keys
	a.jwksFetched = now
	pub, ok := a.jwksKeys[kid]
	if !ok {
		return nil, fmt.Errorf("unknown Cloudflare Access signing key %q", kid)
	}
	return pub, nil
}

func (a *cfAccessAuth) fetchJWKS() (map[string]*rsa.PublicKey, error) {
	resp, err := a.httpClient.Get(a.certsURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, a.certsURL)
	}
	var body struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<10)).Decode(&body); err != nil {
		return nil, err
	}
	out := make(map[string]*rsa.PublicKey, len(body.Keys))
	for _, k := range body.Keys {
		if k.Kty != "RSA" || k.Kid == "" || k.N == "" || k.E == "" {
			continue
		}
		nb, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil || len(nb) == 0 {
			continue
		}
		eb, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil || len(eb) == 0 || len(eb) > 8 {
			continue
		}
		var e int
		for _, b := range eb {
			e = (e << 8) | int(b)
		}
		if e < 3 {
			continue
		}
		out[k.Kid] = &rsa.PublicKey{
			N: new(big.Int).SetBytes(nb),
			E: e,
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no RSA keys found in Cloudflare Access JWKS")
	}
	return out, nil
}

// generateUserCode produces an easy-to-verify 8-character code like "K7M2-9P4Q"
// omitting ambiguous characters (0/O/1/I/L).
func generateUserCode() (string, error) {
	const alphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	var b strings.Builder
	b.Grow(9)
	for i, v := range raw {
		if i == 4 {
			b.WriteByte('-')
		}
		b.WriteByte(alphabet[int(v)%len(alphabet)])
	}
	return b.String(), nil
}

func (a *cfAccessAuth) pruneExpiredLocked(now time.Time) {
	for dev, p := range a.byDevice {
		if now.After(p.expiresAt) {
			delete(a.byDevice, dev)
			delete(a.byUserCode, p.userCode)
		}
	}
}

func (a *cfAccessAuth) reapExpired() {
	a.loginMu.Lock()
	a.pruneExpiredLocked(time.Now())
	a.loginMu.Unlock()
}

func (a *cfAccessAuth) startDeviceLogin() (*pendingDeviceLogin, error) {
	deviceCode, err := core.RandomToken(32)
	if err != nil {
		return nil, err
	}
	csrfToken, err := core.RandomToken(24)
	if err != nil {
		return nil, err
	}
	userCode, err := generateUserCode()
	if err != nil {
		return nil, err
	}

	now := time.Now()
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	a.pruneExpiredLocked(now)
	if len(a.byDevice) >= maxPendingDeviceLogins {
		return nil, errors.New("too many pending logins; try again shortly")
	}
	for i := 0; i < 4; i++ {
		if _, dup := a.byUserCode[userCode]; !dup {
			break
		}
		if next, err := generateUserCode(); err == nil {
			userCode = next
		}
	}
	p := &pendingDeviceLogin{
		deviceCode: deviceCode,
		userCode:   userCode,
		csrfToken:  csrfToken,
		expiresAt:  now.Add(deviceLoginTTL),
	}
	a.byDevice[deviceCode] = p
	a.byUserCode[userCode] = p
	return p, nil
}

// --- Server HTTP handlers ---

func (s *Server) handleAuthStart(w http.ResponseWriter, r *http.Request) {
	if s.cfAuth == nil {
		http.NotFound(w, r)
		return
	}
	p, err := s.cfAuth.startDeviceLogin()
	if err != nil {
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	}
	base := s.publicBaseURL(r)
	verifyURL := base + "/auth/login?code=" + p.userCode
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"device_code": p.deviceCode,
		"user_code":   p.userCode,
		"verify_url":  verifyURL,
		"expires_in":  int(deviceLoginTTL.Seconds()),
		"interval":    deviceLoginPollSec,
	})
}

func (s *Server) handleAuthPoll(w http.ResponseWriter, r *http.Request) {
	if s.cfAuth == nil {
		http.NotFound(w, r)
		return
	}
	var req struct {
		DeviceCode string `json:"device_code"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	dev := strings.TrimSpace(req.DeviceCode)
	if dev == "" {
		http.Error(w, "device_code required", http.StatusBadRequest)
		return
	}

	now := time.Now()
	s.cfAuth.loginMu.Lock()
	s.cfAuth.pruneExpiredLocked(now)
	p, ok := s.cfAuth.byDevice[dev]
	if !ok {
		s.cfAuth.loginMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "expired"})
		return
	}
	if !p.approved {
		s.cfAuth.loginMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "pending"})
		return
	}
	email := p.email
	key := p.workspaceKey
	// One-time delivery: remove immediately once claimed by the polling CLI.
	delete(s.cfAuth.byDevice, dev)
	delete(s.cfAuth.byUserCode, p.userCode)
	s.cfAuth.loginMu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":        "approved",
		"email":         email,
		"workspace_key": key,
	})
}

func setAuthPageHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
}

func renderAuthHTML(w http.ResponseWriter, status int, title, bodyHTML string) {
	setAuthPageHeaders(w)
	w.WriteHeader(status)
	_, _ = io.WriteString(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>`+
		html.EscapeString(title)+`</title><style>`+
		`body{margin:0;min-height:100vh;display:grid;place-items:center;padding:24px;background:#14171c;color:#e6edf3;font:15px/1.5 -apple-system,BlinkMacSystemFont,Segoe UI,Roboto,sans-serif}`+
		`main{width:min(420px,100%);background:#1b1f27;border:1px solid #2c3340;border-radius:14px;padding:24px;box-sizing:border-box}`+
		`h1{margin:0 0 8px;font-size:18px}p{margin:0 0 14px;color:#9ca6b2}`+
		`.code{font:700 22px/1.2 ui-monospace,SFMono-Regular,Menlo,monospace;letter-spacing:.12em;color:#79c0ff;background:#11151b;border:1px solid #2c3340;border-radius:10px;padding:12px 14px;text-align:center;margin:14px 0}`+
		`.who{font-size:13px;color:#c9d1d9;margin-bottom:16px}`+
		`.btn{display:block;width:100%;padding:11px 14px;border:0;border-radius:10px;background:#79c0ff;color:#111;font:650 15px/1.2 inherit;cursor:pointer}`+
		`.ok{color:#4ade80;font-weight:700}.err{color:#f87171;font-weight:650}`+
		`</style></head><body><main>`+bodyHTML+`</main></body></html>`)
}

func (s *Server) handleAuthLoginGet(w http.ResponseWriter, r *http.Request) {
	if s.cfAuth == nil {
		http.NotFound(w, r)
		return
	}
	email, err := s.cfAuth.verifyRequestJWT(r)
	if err != nil {
		renderAuthHTML(w, http.StatusUnauthorized, "DXH Sign In",
			`<h1>Sign-in required</h1><p class="err">`+html.EscapeString(err.Error())+`</p>`)
		return
	}
	if !s.cfAuth.isEmailAllowed(email) {
		renderAuthHTML(w, http.StatusForbidden, "DXH Sign In",
			`<h1>Access denied</h1><p class="err">`+html.EscapeString(email)+` is not authorized for this DXH relay.</p>`)
		return
	}

	userCode := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("code")))
	now := time.Now()
	s.cfAuth.loginMu.Lock()
	s.cfAuth.pruneExpiredLocked(now)
	p, ok := s.cfAuth.byUserCode[userCode]
	var csrf string
	var alreadyApproved bool
	if ok {
		csrf = p.csrfToken
		alreadyApproved = p.approved
	}
	s.cfAuth.loginMu.Unlock()

	if !ok {
		renderAuthHTML(w, http.StatusBadRequest, "DXH Sign In",
			`<h1>Link expired or invalid</h1><p>This login code has expired or was already used. Run <code>/remote-server</code> in DXH again to start a fresh sign-in.</p>`)
		return
	}
	if alreadyApproved {
		renderAuthHTML(w, http.StatusOK, "DXH Connected",
			`<h1 class="ok">✓ Already connected</h1><p>You can close this tab and return to DXH.</p>`)
		return
	}

	body := `<h1>Connect your computer to DXH</h1>` +
		`<p>Confirm this code matches the one shown in your terminal:</p>` +
		`<div class="code">` + html.EscapeString(userCode) + `</div>` +
		`<div class="who">Signed in as <strong>` + html.EscapeString(email) + `</strong></div>` +
		`<form method="POST" action="/auth/login">` +
		`<input type="hidden" name="code" value="` + html.EscapeString(userCode) + `">` +
		`<input type="hidden" name="csrf" value="` + html.EscapeString(csrf) + `">` +
		`<button class="btn" type="submit">Approve &amp; connect</button>` +
		`</form>`
	renderAuthHTML(w, http.StatusOK, "DXH Sign In", body)
}

func (s *Server) handleAuthLoginPost(w http.ResponseWriter, r *http.Request) {
	if s.cfAuth == nil {
		http.NotFound(w, r)
		return
	}
	email, err := s.cfAuth.verifyRequestJWT(r)
	if err != nil {
		renderAuthHTML(w, http.StatusUnauthorized, "DXH Sign In",
			`<h1>Sign-in required</h1><p class="err">`+html.EscapeString(err.Error())+`</p>`)
		return
	}
	if !s.cfAuth.isEmailAllowed(email) {
		renderAuthHTML(w, http.StatusForbidden, "DXH Sign In",
			`<h1>Access denied</h1><p class="err">`+html.EscapeString(email)+` is not authorized for this DXH relay.</p>`)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		renderAuthHTML(w, http.StatusBadRequest, "DXH Sign In",
			`<h1>Invalid request</h1><p>Could not read login confirmation form.</p>`)
		return
	}
	userCode := strings.ToUpper(strings.TrimSpace(r.FormValue("code")))
	gotCSRF := strings.TrimSpace(r.FormValue("csrf"))

	now := time.Now()
	s.cfAuth.loginMu.Lock()
	s.cfAuth.pruneExpiredLocked(now)
	p, ok := s.cfAuth.byUserCode[userCode]
	if !ok || subtle.ConstantTimeCompare([]byte(gotCSRF), []byte(p.csrfToken)) != 1 {
		s.cfAuth.loginMu.Unlock()
		renderAuthHTML(w, http.StatusBadRequest, "DXH Sign In",
			`<h1>Link expired or invalid</h1><p>Run <code>/remote-server</code> in DXH again to start a fresh sign-in.</p>`)
		return
	}
	if p.approved {
		s.cfAuth.loginMu.Unlock()
		renderAuthHTML(w, http.StatusOK, "DXH Connected",
			`<h1 class="ok">✓ Already connected</h1><p>You can close this tab and return to DXH.</p>`)
		return
	}
	s.cfAuth.loginMu.Unlock()

	key, hostVerifier, dirVerifier, err := s.cfAuth.getOrCreateWorkspaceKey(email)
	if err != nil {
		renderAuthHTML(w, http.StatusInternalServerError, "DXH Sign In",
			`<h1>Provisioning failed</h1><p class="err">`+html.EscapeString(err.Error())+`</p>`)
		return
	}
	// Hot-register this user's namespace into the live relay without requiring a restart.
	s.addWorkspaceAuth(hostVerifier, dirVerifier)

	s.cfAuth.loginMu.Lock()
	if cur, exists := s.cfAuth.byUserCode[userCode]; exists && cur == p {
		cur.approved = true
		cur.email = email
		cur.workspaceKey = key
	}
	s.cfAuth.loginMu.Unlock()

	renderAuthHTML(w, http.StatusOK, "DXH Connected",
		`<h1 class="ok">✓ Computer connected</h1>`+
			`<p>Signed in as <strong>`+html.EscapeString(email)+`</strong>. Your DXH terminal will finish connecting automatically — you can close this tab.</p>`)
}
