package gateway

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const callbackPath = "/api/gateway/auth/google/callback"

type pendingOAuth struct {
	expires          int64
	returnTo, origin string
}

type pendingNonce struct {
	expires int64
	origin  string
}

type googleAuth struct {
	mu      sync.Mutex
	pending map[string]pendingOAuth
	nonces  map[string]pendingNonce
	keyMu   sync.Mutex
	keys    map[string]*rsa.PublicKey
	expires time.Time
}

func (g *googleAuth) issueNonce(origin string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.nonces == nil {
		g.nonces = make(map[string]pendingNonce)
	}
	t := now()
	for k, n := range g.nonces {
		if n.expires <= t {
			delete(g.nonces, k)
		}
	}
	if len(g.nonces) >= 4096 {
		return "", false
	}
	raw := token()
	g.nonces[hash(raw)] = pendingNonce{expires: t + 300, origin: origin}
	return raw, true
}

func (g *googleAuth) consumeNonce(raw, origin string) bool {
	if raw == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	key := hash(raw)
	n, ok := g.nonces[key]
	if !ok {
		return false
	}
	delete(g.nonces, key)
	return n.expires > now() && n.origin == origin
}

func (g *googleAuth) remember(value string, pending pendingOAuth) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending == nil {
		g.pending = make(map[string]pendingOAuth)
	}
	for k, t := range g.pending {
		if t.expires <= now() {
			delete(g.pending, k)
		}
	}
	if len(g.pending) >= 4096 {
		return false
	}
	pending.expires = now() + 300
	g.pending[hash(value)] = pending
	return true
}

func (g *googleAuth) take(value string) (pendingOAuth, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := hash(value)
	pending := g.pending[key]
	delete(g.pending, key)
	return pending, pending.expires > now()
}

func (s *Server) googleStart(w http.ResponseWriter, r *http.Request) {
	if s.cfg.GoogleClientID == "" || s.cfg.GoogleClientSecret == "" {
		reject(w, 404)
		return
	}
	if !s.limit.allow("oidc:"+s.ip(r), 60) {
		reject(w, 429)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q["return_to"]) > 1 {
		reject(w, 400)
		return
	}
	var pending pendingOAuth
	if raw := q.Get("return_to"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.User != nil || strings.ContainsAny(raw, " ?#\\") ||
			strings.Contains(u.Path, "..") || strings.Contains(u.Path, "//") || strings.ContainsAny(u.Path, "\\%\r\n\x00") ||
			strings.Contains(u.Path, "/./") || strings.HasSuffix(u.Path, "/.") {
			reject(w, 400)
			return
		}
		origin, err := cleanOrigin(u.Scheme + "://" + u.Host)
		if err != nil || !slices.Contains(s.cfg.AllowedOrigins, origin) {
			reject(w, 400)
			return
		}
		pending.origin = origin
		pending.returnTo = origin + u.EscapedPath()
	}
	state, nonce, verifier := token(), token(), token()
	value := state + "." + nonce + "." + verifier
	if !s.google.remember(value, pending) {
		reject(w, 429)
		return
	}
	http.SetCookie(w, s.cookie("oauth", value, 5*time.Minute))
	sum := sha256.Sum256([]byte(verifier))
	params := url.Values{
		"client_id": {s.cfg.GoogleClientID}, "redirect_uri": {s.cfg.PublicURL + callbackPath},
		"response_type": {"code"}, "scope": {"openid email profile"}, "nonce": {nonce}, "state": {state},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
	}
	http.Redirect(w, r, s.cfg.GoogleAuthURL+"?"+params.Encode(), http.StatusFound)
}

func (s *Server) googleCallback(w http.ResponseWriter, r *http.Request) {
	var redirect string
	fail := func(code string) {
		target := "/?auth_error=" + code
		if redirect != "" {
			target = redirect + "&gw_error=" + code
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	}
	failed := func() { fail("signin_failed") }
	if s.cfg.GoogleClientID == "" || s.cfg.GoogleClientSecret == "" {
		failed()
		return
	}
	clear := s.cookie("oauth", "", 0)
	c, err := r.Cookie(clear.Name)
	http.SetCookie(w, clear)
	if err != nil {
		failed()
		return
	}
	pending, ok := s.google.take(c.Value)
	if !ok {
		failed()
		return
	}
	if pending.returnTo != "" {
		redirect = pending.returnTo + "#gw_gateway=" + url.QueryEscape(s.cfg.PublicURL)
	}
	parts := strings.Split(c.Value, ".")
	q := r.URL.Query()
	if len(parts) != 3 || parts[0] != q.Get("state") {
		failed()
		return
	}
	if q.Get("error") == "access_denied" {
		fail("access_denied")
		return
	}
	if q.Has("error") || q.Get("code") == "" {
		failed()
		return
	}
	form := url.Values{"client_id": {s.cfg.GoogleClientID}, "client_secret": {s.cfg.GoogleClientSecret},
		"grant_type": {"authorization_code"}, "redirect_uri": {s.cfg.PublicURL + callbackPath}, "code": {q.Get("code")}, "code_verifier": {parts[2]}}
	req, err := http.NewRequestWithContext(r.Context(), "POST", s.cfg.GoogleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		failed()
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := providerClient.Do(req)
	if err != nil {
		failed()
		return
	}
	defer res.Body.Close()
	var reply struct {
		IDToken string `json:"id_token"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&reply) != nil {
		failed()
		return
	}
	claims, err := s.verifyJWT(r.Context(), reply.IDToken, parts[1], true)
	if err != nil {
		failed()
		return
	}
	tx, err := s.store.db.Begin()
	if err != nil {
		failed()
		return
	}
	defer tx.Rollback()
	u, err := s.loginUser(tx, emailAddress(claims.Email), claims.Name, claims.Sub)
	if errors.Is(err, errDenied) {
		fail("not_authorized")
		return
	}
	if err != nil {
		failed()
		return
	}
	if redirect != "" {
		raw := "gwcode_" + token()
		created := now()
		_, err = tx.Exec(`INSERT INTO gateway_exchange_codes(id,code_hash,user_id,return_origin,expires_at,created_at)
 VALUES(?,?,?,?,?,?)`, token(), hash(raw), u.ID, pending.origin, created+60, created)
		if err != nil || tx.Commit() != nil {
			failed()
			return
		}
		http.Redirect(w, r, redirect+"&gw_code="+raw, http.StatusSeeOther)
		return
	}
	raw, err := s.issueSession(tx, r, u.ID)
	if err != nil {
		failed()
		return
	}
	http.SetCookie(w, s.cookie("session", raw, s.cfg.SessionTTL))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) exchange(w http.ResponseWriter, r *http.Request) {
	if !s.allowedCrossOrigin(r) {
		reject(w, 403)
		return
	}
	if !s.limit.allow("exchange:"+s.ip(r), 60) {
		reject(w, 429)
		return
	}
	var in struct{ Code string }
	if !decode(w, r, &in) {
		return
	}
	if !strings.HasPrefix(in.Code, "gwcode_") {
		reject(w, 401)
		return
	}
	tx, err := s.store.db.Begin()
	if err != nil {
		reject(w, 500)
		return
	}
	defer tx.Rollback()
	var u User
	t := now()
	err = tx.QueryRow(`UPDATE gateway_exchange_codes SET used_at=?
 WHERE code_hash=? AND return_origin=? AND used_at IS NULL AND expires_at>? RETURNING user_id`,
		t, hash(in.Code), r.Header.Get("Origin"), t).Scan(&u.ID)
	if err == nil {
		err = tx.QueryRow("SELECT email,name,role,status FROM gateway_users WHERE id=? AND status='active'", u.ID).Scan(&u.Email, &u.Name, &u.Role, &u.Status)
	}
	if errors.Is(err, sql.ErrNoRows) {
		reject(w, 401)
		return
	}
	if err != nil {
		reject(w, 500)
		return
	}
	raw, err := s.issueSession(tx, r, u.ID)
	if err != nil {
		reject(w, 500)
		return
	}
	tokenResponse(w, raw, u)
}

// googleNonce issues a short-lived, single-use, origin-bound nonce for GIS sign-in so
// Google ID tokens cannot be replayed across requests or origins.
func (s *Server) googleNonce(w http.ResponseWriter, r *http.Request) {
	if s.cfg.GoogleClientID == "" || s.cfg.GoogleClientSecret != "" {
		reject(w, 404)
		return
	}
	if !s.limit.allow("oidc:"+s.ip(r), 60) {
		reject(w, 429)
		return
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		origin = s.cfg.PublicURL
	}
	raw, ok := s.google.issueNonce(origin)
	if !ok {
		reject(w, 429)
		return
	}
	jsonResponse(w, map[string]string{"nonce": raw})
}

// googleToken verifies a Google Identity Services (GIS) RS256 ID token when running in
// client-ID-only mode (no client secret required) and issues a gateway session.
func (s *Server) googleToken(w http.ResponseWriter, r *http.Request) {
	if s.cfg.GoogleClientID == "" || s.cfg.GoogleClientSecret != "" {
		reject(w, 404)
		return
	}
	if !s.limit.allow("oidc:"+s.ip(r), 60) {
		reject(w, 429)
		return
	}
	var in struct {
		Credential string `json:"credential"`
	}
	if !decode(w, r, &in) || len(in.Credential) < 20 {
		reject(w, 400)
		return
	}
	claims, err := s.verifyJWT(r.Context(), in.Credential, "", false)
	if err != nil {
		reject(w, 401)
		return
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		origin = s.cfg.PublicURL
	}
	if !s.google.consumeNonce(claims.Nonce, origin) {
		reject(w, 401)
		return
	}
	tx, err := s.store.db.Begin()
	if err != nil {
		reject(w, 500)
		return
	}
	defer tx.Rollback()
	u, err := s.loginUser(tx, emailAddress(claims.Email), claims.Name, claims.Sub)
	if errors.Is(err, errDenied) {
		reject(w, 403)
		return
	}
	if err != nil {
		reject(w, 500)
		return
	}
	raw, err := s.issueSession(tx, r, u.ID)
	if err != nil {
		reject(w, 500)
		return
	}
	if s.allowedCrossOrigin(r) {
		tokenResponse(w, raw, u)
		return
	}
	http.SetCookie(w, s.cookie("session", raw, s.cfg.SessionTTL))
	jsonResponse(w, map[string]any{"ok": true, "user": sessionUser(u)})
}

func withGoogleGSICSP(csp string) string {
	parts := strings.Split(csp, ";")
	for i, part := range parts {
		trimmed := strings.TrimSpace(part)
		switch {
		case strings.HasPrefix(trimmed, "script-src "):
			parts[i] = " " + trimmed + " https://accounts.google.com/gsi/client"
		case strings.HasPrefix(trimmed, "style-src "):
			parts[i] = " " + trimmed + " https://accounts.google.com/gsi/style"
		case strings.HasPrefix(trimmed, "frame-src "):
			parts[i] = " " + trimmed + " https://accounts.google.com/gsi/"
		case strings.HasPrefix(trimmed, "connect-src "):
			parts[i] = " " + trimmed + " https://accounts.google.com/gsi/"
		}
	}
	return strings.TrimSpace(strings.Join(parts, ";"))
}

type googleClaims struct {
	Iss, Aud, Sub, Nonce, Email, Name string
	HD                                string `json:"hd"`
	Exp, Nbf                          int64
	Verified                          bool `json:"email_verified"`
}

func (s *Server) verifyJWT(ctx context.Context, raw, nonce string, requireNonce bool) (googleClaims, error) {
	var claims googleClaims
	var header struct{ Alg, Kid string }
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return claims, errDenied
	}
	decode := base64.RawURLEncoding.Strict().DecodeString
	h, err := decode(parts[0])
	if err != nil || json.Unmarshal(h, &header) != nil || header.Alg != "RS256" || header.Kid == "" {
		return claims, errDenied
	}
	sig, err := decode(parts[2])
	if err != nil {
		return claims, errDenied
	}
	key := s.google.key(ctx, s.cfg.GoogleJWKSURL, header.Kid)
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if key == nil || rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) != nil {
		return claims, errDenied
	}
	data, err := decode(parts[1])
	if err != nil || json.Unmarshal(data, &claims) != nil {
		return claims, errDenied
	}
	validIssuer := claims.Iss == s.cfg.GoogleIssuer || (s.cfg.GoogleIssuer == "https://accounts.google.com" && claims.Iss == "accounts.google.com")
	email := emailAddress(claims.Email)
	if !validIssuer || claims.Aud != s.cfg.GoogleClientID ||
		claims.Exp <= now() || claims.Nbf > now()+30 || (requireNonce && claims.Nonce != nonce) || !claims.Verified || claims.Sub == "" || email == "" {
		return claims, errDenied
	}
	// In domain registration mode, require Google's authoritative Workspace `hd` claim matching
	// both the email's domain and an allowed domain (per Google ID token verification guidance).
	if s.cfg.RegistrationMode == "domain" {
		_, emailDom, _ := strings.Cut(email, "@")
		hd := strings.ToLower(strings.TrimSpace(claims.HD))
		hdAllowed := false
		for _, d := range s.cfg.AllowedDomains {
			if strings.EqualFold(strings.TrimSpace(d), hd) {
				hdAllowed = true
				break
			}
		}
		if hd == "" || !hdAllowed || !strings.EqualFold(hd, emailDom) {
			return claims, errDenied
		}
	}
	return claims, nil
}

func (g *googleAuth) key(ctx context.Context, endpoint, kid string) *rsa.PublicKey {
	g.keyMu.Lock()
	defer g.keyMu.Unlock()
	if k := g.keys[kid]; k != nil && time.Now().Before(g.expires) {
		return k
	}
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil
	}
	res, err := providerClient.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var jwks struct {
		Keys []struct{ Kid, Kty, Use, Alg, N, E string }
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&jwks) != nil {
		return nil
	}
	keys := map[string]*rsa.PublicKey{}
	for _, j := range jwks.Keys {
		if j.Kty != "RSA" || j.Use != "" && j.Use != "sig" || j.Alg != "" && j.Alg != "RS256" {
			continue
		}
		nb, err := base64.RawURLEncoding.DecodeString(j.N)
		if err != nil {
			continue
		}
		eb, err := base64.RawURLEncoding.DecodeString(j.E)
		if err != nil || len(eb) > 4 {
			continue
		}
		n := new(big.Int).SetBytes(nb)
		e := new(big.Int).SetBytes(eb).Int64()
		if n.BitLen() < 2048 || n.BitLen() > 8192 || e < 3 || e > 1<<31-1 || e%2 == 0 {
			continue
		}
		keys[j.Kid] = &rsa.PublicKey{N: n, E: int(e)}
	}
	ttl := 300
	for _, part := range strings.Split(res.Header.Get("Cache-Control"), ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(part), "max-age="); ok {
			if sec, err := strconv.Atoi(v); err == nil {
				ttl = min(max(sec, 0), 3600)
			}
		}
	}
	g.keys = keys
	g.expires = time.Now().Add(time.Duration(ttl) * time.Second)
	return keys[kid]
}
