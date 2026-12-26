package gateway

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const callbackPath = "/api/gateway/auth/google/callback"

type googleAuth struct {
	mu      sync.Mutex
	pending map[string]int64
	keyMu   sync.Mutex
	keys    map[string]*rsa.PublicKey
	expires time.Time
}

func (g *googleAuth) remember(value string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending == nil {
		g.pending = make(map[string]int64)
	}
	for k, t := range g.pending {
		if t <= now() {
			delete(g.pending, k)
		}
	}
	if len(g.pending) >= 4096 {
		return false
	}
	g.pending[hash(value)] = now() + 300
	return true
}

func (g *googleAuth) take(value string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := hash(value)
	expiry := g.pending[key]
	delete(g.pending, key)
	return expiry > now()
}

func (s *Server) googleStart(w http.ResponseWriter, r *http.Request) {
	if s.cfg.GoogleClientID == "" {
		reject(w, 404)
		return
	}
	if !s.limit.allow("oidc:"+s.ip(r), 60) {
		reject(w, 429)
		return
	}
	state, nonce, verifier := token(), token(), token()
	value := state + "." + nonce + "." + verifier
	if !s.google.remember(value) {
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
	failed := func() { http.Redirect(w, r, "/?auth_error=signin_failed", http.StatusSeeOther) }
	if s.cfg.GoogleClientID == "" {
		failed()
		return
	}
	clear := s.cookie("oauth", "", 0)
	c, err := r.Cookie(clear.Name)
	http.SetCookie(w, clear)
	if err != nil || !s.google.take(c.Value) {
		failed()
		return
	}
	parts := strings.Split(c.Value, ".")
	q := r.URL.Query()
	if len(parts) != 3 || parts[0] != q.Get("state") {
		failed()
		return
	}
	if q.Get("error") == "access_denied" {
		http.Redirect(w, r, "/?auth_error=access_denied", http.StatusSeeOther)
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
	claims, err := s.verifyJWT(r.Context(), reply.IDToken, parts[1])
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
	if err = s.login(w, r, tx, emailAddress(claims.Email), claims.Name, claims.Sub); errors.Is(err, errDenied) {
		http.Redirect(w, r, "/?auth_error=not_authorized", http.StatusSeeOther)
	} else if err != nil {
		failed()
	} else {
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

type googleClaims struct {
	Iss, Aud, Sub, Nonce, Email, Name string
	Exp, Nbf                          int64
	Verified                          bool `json:"email_verified"`
}

func (s *Server) verifyJWT(ctx context.Context, raw, nonce string) (googleClaims, error) {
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
	if !validIssuer || claims.Aud != s.cfg.GoogleClientID ||
		claims.Exp <= now() || claims.Nbf > now()+30 || claims.Nonce != nonce || !claims.Verified || claims.Sub == "" || emailAddress(claims.Email) == "" {
		return claims, errDenied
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
