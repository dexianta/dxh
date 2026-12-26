package gateway

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type bucket struct {
	count int
	until time.Time
}
type limiter struct {
	mu        sync.Mutex
	entries   map[string]bucket
	nextSweep time.Time
}

func (l *limiter) allow(key string, max int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := time.Now()
	if l.entries == nil {
		l.entries = make(map[string]bucket)
	}
	if t.After(l.nextSweep) {
		for k, b := range l.entries {
			if !t.Before(b.until) {
				delete(l.entries, k)
			}
		}
		l.nextSweep = t.Add(time.Minute)
	}
	b := l.entries[key]
	if !t.Before(b.until) {
		if len(l.entries) >= 50000 {
			return false
		}
		b = bucket{until: t.Add(10 * time.Minute)}
	}
	if b.count >= max {
		return false
	}
	b.count++
	l.entries[key] = b
	return true
}

func (s *Server) ip(r *http.Request) string {
	if s.cfg.TrustProxyHeaders {
		if ip := net.ParseIP(strings.TrimSpace(strings.SplitN(r.Header.Get("X-Forwarded-For"), ",", 2)[0])); ip != nil {
			return ip.String()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) cookie(kind, value string, ttl time.Duration) *http.Cookie {
	c := &http.Cookie{Name: "dxh-gw-" + kind, Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(ttl / time.Second)}
	if strings.HasPrefix(s.cfg.PublicURL, "https://") {
		c.Name = "__Host-" + c.Name
		c.Secure = true
	}
	if ttl <= 0 {
		c.MaxAge = -1
	}
	return c
}

func jsonResponse(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(data)
}
func ok(w http.ResponseWriter)                 { jsonResponse(w, map[string]bool{"ok": true}) }
func reject(w http.ResponseWriter, status int) { http.Error(w, http.StatusText(status), status) }
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(v) != nil {
		reject(w, 400)
		return false
	}
	return true
}

func (s *Server) config(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, map[string]any{"gateway": true, "providers": map[string]bool{"email": s.cfg.emailEnabled(), "google": s.cfg.GoogleClientID != ""}, "registration_mode": s.cfg.RegistrationMode, "public_url": s.cfg.PublicURL})
}

type session struct {
	ID      string
	User    User
	expires int64
}

func (s *Server) session(r *http.Request) (session, error) {
	var a session
	c, err := r.Cookie(s.cookie("session", "", 0).Name)
	if err != nil {
		return a, err
	}
	var last int64
	err = s.store.db.QueryRow(`SELECT s.id,s.expires_at,s.last_seen_at,u.id,u.email,u.name,u.role,u.status
 FROM gateway_sessions s JOIN gateway_users u ON u.id=s.user_id
 WHERE s.token_hash=? AND s.revoked_at IS NULL AND s.expires_at>? AND u.status='active'`, hash(c.Value), now()).Scan(&a.ID, &a.expires, &last, &a.User.ID, &a.User.Email, &a.User.Name, &a.User.Role, &a.User.Status)
	if err == nil && now()-last >= 60 {
		_, _ = s.store.db.Exec("UPDATE gateway_sessions SET last_seen_at=? WHERE id=?", now(), a.ID)
	}
	return a, err
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	a, err := s.session(r)
	if err != nil {
		jsonResponse(w, map[string]bool{"authenticated": false})
		return
	}
	u := a.User
	jsonResponse(w, map[string]any{"authenticated": true, "user": map[string]string{
		"id": u.ID, "email": u.Email, "name": u.Name, "status": u.Status, "role": u.Role,
	}})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cookie("session", "", 0).Name); err == nil {
		var id string
		err = s.store.db.QueryRow("SELECT id FROM gateway_sessions WHERE token_hash=?", hash(c.Value)).Scan(&id)
		if err == nil {
			if s.RevokeSession(id) != nil {
				reject(w, 500)
				return
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			reject(w, 500)
			return
		}
	}
	http.SetCookie(w, s.cookie("session", "", 0))
	ok(w)
}

func (s *Server) startEmail(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.emailEnabled() {
		reject(w, 404)
		return
	}
	var input struct{ Email string }
	if !decode(w, r, &input) {
		return
	}
	email := emailAddress(input.Email)
	if !s.limit.allow("mail:"+s.ip(r), 30) {
		reject(w, 429)
		return
	}
	if email == "" {
		ok(w)
		return
	}
	if !s.limit.allow("email:"+email, 5) {
		reject(w, 429)
		return
	}
	var status string
	err := s.store.db.QueryRow("SELECT status FROM gateway_users WHERE email=?", email).Scan(&status)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		reject(w, 500)
		return
	}
	if status == "disabled" || !s.cfg.allowed(email, status == "active") {
		ok(w)
		return
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		reject(w, 500)
		return
	}
	m := loginMail{email, fmt.Sprintf("%06d", n), token()}
	id := token()
	// Exactly one outstanding challenge per address, shared by both methods.
	_, err = s.store.db.Exec(`INSERT INTO gateway_login_challenges(id,email,code_hash,magic_hash,expires_at,created_at)
 VALUES(?,?,?,?,?,?) ON CONFLICT(email) WHERE consumed_at IS NULL DO UPDATE SET
 id=excluded.id,code_hash=excluded.code_hash,magic_hash=excluded.magic_hash,attempts=0,
 expires_at=excluded.expires_at,created_at=excluded.created_at`, id, email, hash(id+m.code), hash(m.magic), now()+600, now())
	if err != nil {
		reject(w, 500)
		return
	}
	// Do not leak eligibility via provider latency or delivery errors.
	select {
	case s.mail <- m:
	default:
		fmt.Fprintln(s.cfg.LogWriter, "gateway mail queue full")
	}
	ok(w)
}

func (s *Server) verifyEmail(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.emailEnabled() {
		reject(w, 404)
		return
	}
	var in struct{ Email, Code string }
	if !decode(w, r, &in) {
		return
	}
	if !s.limit.allow("verify:"+s.ip(r), 100) {
		reject(w, 429)
		return
	}
	s.consume(w, r, emailAddress(in.Email), in.Code, "")
}

// A scanner may follow the emailed link. Only a same-origin POST redeems it.
func (s *Server) magicLink(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("token")
	if raw == "" {
		http.Redirect(w, r, "/?auth_error=invalid_link", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/?magic="+url.QueryEscape(raw), http.StatusSeeOther)
}

func (s *Server) magic(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.emailEnabled() {
		reject(w, 404)
		return
	}
	var input struct{ Token string }
	if !decode(w, r, &input) {
		return
	}
	if input.Token == "" {
		reject(w, 401)
		return
	}
	s.consume(w, r, "", "", input.Token)
}

func (s *Server) consume(w http.ResponseWriter, r *http.Request, email, code, magic string) {
	tx, err := s.store.db.Begin()
	if err != nil {
		reject(w, 500)
		return
	}
	defer tx.Rollback()
	var id, expected string
	query := "SELECT id,email,code_hash FROM gateway_login_challenges WHERE consumed_at IS NULL AND attempts<5 AND expires_at>? AND "
	field, key := "email", email
	if magic != "" {
		field, key = "magic_hash", hash(magic)
	}
	if err = tx.QueryRow(query+field+"=?", now(), key).Scan(&id, &email, &expected); err != nil {
		reject(w, 401)
		return
	}
	if magic == "" && subtle.ConstantTimeCompare([]byte(hash(id+code)), []byte(expected)) != 1 {
		_, err = tx.Exec("UPDATE gateway_login_challenges SET attempts=attempts+1,consumed_at=CASE WHEN attempts>=4 THEN ? END WHERE id=?", now(), id)
		if err != nil || tx.Commit() != nil {
			reject(w, 500)
			return
		}
		reject(w, 401)
		return
	}
	if _, err = tx.Exec("UPDATE gateway_login_challenges SET consumed_at=? WHERE id=?", now(), id); err != nil {
		reject(w, 500)
		return
	}
	if err := s.login(w, r, tx, email, "", ""); errors.Is(err, errDenied) {
		reject(w, 403)
	} else if err != nil {
		reject(w, 500)
	} else {
		ok(w)
	}
}

// login commits identity binding, challenge consumption and session issuance together.
func (s *Server) login(w http.ResponseWriter, r *http.Request, tx *sql.Tx, email, name, sub string) error {
	var uid, status, bound string
	err := tx.QueryRow("SELECT id,status,coalesce(google_sub,'') FROM gateway_users WHERE email=?", email).Scan(&uid, &status, &bound)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !s.cfg.allowed(email, err == nil) || status == "disabled" || sub != "" && bound != "" && bound != sub {
		return errDenied
	}
	if uid == "" {
		uid = token()
		if _, err = tx.Exec("INSERT INTO gateway_users(id,email,name,created_at,updated_at) VALUES(?,?,?,?,?)", uid, email, name, now(), now()); err != nil {
			return err
		}
	}
	// The unique index also rejects a subject already linked to a different address.
	_, err = tx.Exec(`UPDATE gateway_users SET google_sub=coalesce(google_sub,nullif(?,'')),last_login_at=?,updated_at=?,
 name=CASE WHEN name='' THEN ? ELSE name END WHERE id=?`, sub, now(), now(), name, uid)
	if err != nil {
		return errDenied
	}
	raw := token()
	_, err = tx.Exec("INSERT INTO gateway_sessions(id,token_hash,user_id,user_agent,ip,expires_at,created_at,last_seen_at) VALUES(?,?,?,?,?,?,?,?)", token(), hash(raw), uid, r.UserAgent(), s.ip(r), time.Now().Add(s.cfg.SessionTTL).Unix(), now(), now())
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	http.SetCookie(w, s.cookie("session", raw, s.cfg.SessionTTL))
	return nil
}
