package gateway

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS gateway_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS gateway_users (
 id TEXT PRIMARY KEY, email TEXT UNIQUE NOT NULL CHECK(email=lower(email)), name TEXT NOT NULL DEFAULT '',
 role TEXT NOT NULL DEFAULT 'user' CHECK(role IN ('user','admin')),
 status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','disabled')),
 google_sub TEXT UNIQUE, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, last_login_at INTEGER
);
CREATE TABLE IF NOT EXISTS gateway_hosts (
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES gateway_users(id) ON DELETE CASCADE,
 name TEXT NOT NULL, secret_hash TEXT NOT NULL UNIQUE, dxh_version TEXT NOT NULL,
 harnesses_json TEXT NOT NULL DEFAULT '[]', last_seen_at INTEGER, revoked_at INTEGER, created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS gateway_owner ON gateway_hosts(user_id);
CREATE TABLE IF NOT EXISTS gateway_enroll_tokens (
 id TEXT PRIMARY KEY, token_hash TEXT UNIQUE NOT NULL, user_id TEXT NOT NULL REFERENCES gateway_users(id) ON DELETE CASCADE,
 host_name TEXT NOT NULL, expires_at INTEGER NOT NULL, used_at INTEGER, created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS gateway_login_challenges (
 id TEXT PRIMARY KEY, email TEXT NOT NULL, code_hash TEXT NOT NULL, magic_hash TEXT UNIQUE NOT NULL,
 attempts INTEGER NOT NULL DEFAULT 0, expires_at INTEGER NOT NULL, consumed_at INTEGER, created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS gateway_pending ON gateway_login_challenges(email) WHERE consumed_at IS NULL;
CREATE TABLE IF NOT EXISTS gateway_exchange_codes (
 id TEXT PRIMARY KEY, code_hash TEXT UNIQUE NOT NULL, user_id TEXT NOT NULL REFERENCES gateway_users(id) ON DELETE CASCADE,
 return_origin TEXT NOT NULL, expires_at INTEGER NOT NULL, used_at INTEGER, created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS gateway_sessions (
 id TEXT PRIMARY KEY, token_hash TEXT UNIQUE NOT NULL, user_id TEXT NOT NULL REFERENCES gateway_users(id) ON DELETE CASCADE,
 user_agent TEXT NOT NULL, ip TEXT NOT NULL, expires_at INTEGER NOT NULL, revoked_at INTEGER,
 created_at INTEGER NOT NULL, last_seen_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS gateway_user_sessions ON gateway_sessions(user_id);
`

type Store struct{ db *sql.DB }

func OpenStore(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("gateway database path required")
	}
	dsn := path
	if path != ":memory:" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if err = os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		err = f.Chmod(0600)
		f.Close()
		if err != nil {
			return nil, err
		}
		dsn = (&url.URL{Scheme: "file", Path: abs}).String()
	}
	// BEGIN IMMEDIATE serializes read/consume/write even across CLI and portal processes.
	db, err := sql.Open("sqlite", dsn+"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA journal_mode=WAL;" + schema); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// PublicURL is the last configured portal origin, for CLI invitations and join commands.
func (s *Store) PublicURL() (string, error) {
	var value string
	err := s.db.QueryRow("SELECT value FROM gateway_settings WHERE key='public_url'").Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func token() string            { return base64.RawURLEncoding.EncodeToString(randomBytes(32)) }
func randomBytes(n int) []byte { b := make([]byte, n); rand.Read(b); return b }
func hash(v string) string     { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }
func now() int64               { return time.Now().Unix() }

type User struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	HostCount   int    `json:"host_count"`
	LastLoginAt int64  `json:"last_login_at,omitempty"`
}

type Host struct {
	ID        string          `json:"host_id"`
	UserID    string          `json:"-"`
	Email     string          `json:"user_email,omitempty"`
	Name      string          `json:"name"`
	Online    bool            `json:"online"`
	Version   string          `json:"dxh_version"`
	Harnesses json.RawMessage `json:"harnesses"`
	LastSeen  int64           `json:"last_seen_at"`
	RevokedAt int64           `json:"revoked_at,omitempty"`
}

var errDenied = errors.New("access denied")

func (s *Store) AddUser(email, name string, admin bool) error {
	email = emailAddress(email)
	if email == "" {
		return errors.New("invalid email")
	}
	role := "user"
	if admin {
		role = "admin"
	}
	_, err := s.db.Exec(`INSERT INTO gateway_users(id,email,name,role,created_at,updated_at) VALUES(?,?,?,?,?,?)
 ON CONFLICT(email) DO UPDATE SET name=coalesce(nullif(excluded.name,''),name),
 role=CASE WHEN excluded.role='admin' THEN 'admin' ELSE role END, updated_at=excluded.updated_at`, token(), email, name, role, now(), now())
	return err
}

func (s *Store) Users() ([]User, error) {
	rows, err := s.db.Query(`SELECT u.id,u.email,u.name,u.role,u.status,
 (SELECT count(*) FROM gateway_hosts h WHERE h.user_id=u.id AND h.revoked_at IS NULL),
 coalesce(u.last_login_at,0) FROM gateway_users u ORDER BY u.email`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []User{}
	for rows.Next() {
		var u User
		if err = rows.Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.Status, &u.HostCount, &u.LastLoginAt); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

func (s *Store) ChangeUser(email, action string) error {
	return s.changeUser("email", emailAddress(email), action)
}

func (s *Store) changeUser(field, value, action string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, email string
	if err = tx.QueryRow("SELECT id,email FROM gateway_users WHERE "+field+"=?", value).Scan(&id, &email); err != nil {
		return err
	}
	if action != "enable" {
		if _, err = tx.Exec("UPDATE gateway_sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL", now(), id); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE gateway_login_challenges SET consumed_at=? WHERE email=? AND consumed_at IS NULL", now(), email); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE gateway_exchange_codes SET used_at=? WHERE user_id=? AND used_at IS NULL", now(), id); err != nil {
			return err
		}
		if _, err = tx.Exec("UPDATE gateway_enroll_tokens SET used_at=? WHERE user_id=? AND used_at IS NULL", now(), id); err != nil {
			return err
		}
	}
	switch action {
	case "disable", "enable":
		status := "disabled"
		if action == "enable" {
			status = "active"
		}
		_, err = tx.Exec("UPDATE gateway_users SET status=?,updated_at=? WHERE id=?", status, now(), id)
	case "rm":
		_, err = tx.Exec("DELETE FROM gateway_users WHERE id=?", id)
	case "revoke": // Keep enrolled hosts for the next sign-in.
	default:
		return errors.New("unknown user action")
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) EnrollToken(email, name string, ttl time.Duration) (string, error) {
	email = emailAddress(email)
	if email == "" || ttl < time.Second {
		return "", errors.New("invalid email or token TTL")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO gateway_users(id,email,created_at,updated_at) VALUES(?,?,?,?) ON CONFLICT(email) DO NOTHING", token(), email, now(), now()); err != nil {
		return "", err
	}
	raw := "dxgj_" + token()
	res, err := tx.Exec(`INSERT INTO gateway_enroll_tokens(id,token_hash,user_id,host_name,expires_at,created_at)
 SELECT ?,?,id,?,?,? FROM gateway_users WHERE email=? AND status='active'`, token(), hash(raw), strings.TrimSpace(name), time.Now().Add(ttl).Unix(), now(), email)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", errDenied
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return raw, nil
}

type Enrollment struct {
	HostID     string `json:"host_id"`
	HostSecret string `json:"host_secret"`
	HostName   string `json:"host_name"`
	UserEmail  string `json:"user_email"`
}

func (s *Store) join(raw, name, version string) (Enrollment, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Enrollment{}, err
	}
	defer tx.Rollback()
	var uid, label string
	var result Enrollment
	err = tx.QueryRow(`UPDATE gateway_enroll_tokens SET used_at=? WHERE token_hash=? AND used_at IS NULL AND expires_at>?
 RETURNING user_id,host_name`, now(), hash(raw), now()).Scan(&uid, &label)
	if err != nil {
		return Enrollment{}, err
	}
	if err = tx.QueryRow("SELECT email FROM gateway_users WHERE id=? AND status='active'", uid).Scan(&result.UserEmail); err != nil {
		return Enrollment{}, err
	}
	result.HostID = "gw_" + hex.EncodeToString(randomBytes(6))
	result.HostSecret = "dxgh_" + token()
	result.HostName = label
	if label == "" {
		result.HostName = strings.TrimSpace(name)
	}
	if result.HostName == "" {
		result.HostName = result.HostID
	}
	_, err = tx.Exec("INSERT INTO gateway_hosts(id,user_id,name,secret_hash,dxh_version,created_at) VALUES(?,?,?,?,?,?)", result.HostID, uid, result.HostName, hash(result.HostSecret), version, now())
	if err != nil {
		return Enrollment{}, err
	}
	if err = tx.Commit(); err != nil {
		return Enrollment{}, err
	}
	return result, nil
}

// Hosts lists all enrollments for CLI administration, optionally filtered by email.
func (s *Store) Hosts(email string) ([]Host, error) {
	if email != "" && emailAddress(email) == "" {
		return nil, errors.New("invalid email")
	}
	return s.hosts("", emailAddress(email))
}

func (s *Store) hosts(uid, email string) ([]Host, error) {
	q := `SELECT h.id,h.user_id,u.email,h.name,h.dxh_version,h.harnesses_json,coalesce(h.last_seen_at,0),coalesce(h.revoked_at,0)
 FROM gateway_hosts h JOIN gateway_users u ON u.id=h.user_id WHERE 1=1`
	var args []any
	if uid != "" {
		q += " AND h.user_id=? AND h.revoked_at IS NULL AND u.status='active'"
		args = append(args, uid)
	}
	if email != "" {
		q += " AND u.email=?"
		args = append(args, email)
	}
	rows, err := s.db.Query(q+" ORDER BY h.name,h.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hosts := []Host{}
	for rows.Next() {
		var h Host
		var data string
		if err = rows.Scan(&h.ID, &h.UserID, &h.Email, &h.Name, &h.Version, &data, &h.LastSeen, &h.RevokedAt); err != nil {
			return nil, err
		}
		h.Harnesses = json.RawMessage(data)
		if uid != "" {
			h.Email = ""
		}
		hosts = append(hosts, h)
	}
	return hosts, rows.Err()
}

func (s *Store) RevokeHost(id string) error {
	res, err := s.db.Exec("UPDATE gateway_hosts SET revoked_at=? WHERE id=? AND revoked_at IS NULL", now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return sql.ErrNoRows
	}
	return nil
}
