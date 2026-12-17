package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// PeerRecord stores a registered peer dxh instance with per-peer revocable credentials.
type PeerRecord struct {
	ID               string              `json:"id"`
	Name             string              `json:"name"`
	URL              string              `json:"url,omitempty"`
	OutboundToken    string              `json:"outbound_token,omitempty"`
	InboundTokenHash string              `json:"inbound_token_hash,omitempty"`
	MaxPermission    core.PermissionMode `json:"max_permission,omitempty"`
	LastSeenAt       time.Time           `json:"last_seen_at,omitempty"`
	CreatedAt        time.Time           `json:"created_at"`
}

// ForkRequestRecord tracks idempotent, crash-recoverable remote fork creation per (peer_id, fork_id).
type ForkRequestRecord struct {
	PeerID       string
	ForkID       string
	Status       string // "pending" | "created" | "dispatched"
	WorktreePath string
	Branch       string
	TaskID       string
	UpdatedAt    time.Time
}

var ErrPeerExists = errors.New("peer already exists")

func (s *Store) CreatePeer(p PeerRecord) error {
	now := time.Now()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	var lastSeen int64
	if !p.LastSeenAt.IsZero() {
		lastSeen = p.LastSeenAt.UnixNano()
	}
	_, err := s.db.Exec(
		`INSERT INTO peers (id, name, url, outbound_token, inbound_token_hash, max_permission, last_seen_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.URL, p.OutboundToken, p.InboundTokenHash, string(p.MaxPermission), lastSeen, p.CreatedAt.UnixNano(),
	)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return ErrPeerExists
	}
	return err
}

func (s *Store) UpdatePeer(p PeerRecord) error {
	var lastSeen int64
	if !p.LastSeenAt.IsZero() {
		lastSeen = p.LastSeenAt.UnixNano()
	}
	_, err := s.db.Exec(
		`UPDATE peers
		 SET url = ?, outbound_token = ?, inbound_token_hash = ?, max_permission = ?, last_seen_at = ?
		 WHERE id = ?`,
		p.URL, p.OutboundToken, p.InboundTokenHash, string(p.MaxPermission), lastSeen, p.ID,
	)
	return err
}

func (s *Store) GetPeerByName(name string) (*PeerRecord, error) {
	row := s.db.QueryRow(
		`SELECT id, name, url, outbound_token, inbound_token_hash, max_permission, last_seen_at, created_at
		 FROM peers WHERE name = ?`, strings.TrimSpace(name),
	)
	return scanPeerRow(row)
}

func (s *Store) GetPeerByID(id string) (*PeerRecord, error) {
	row := s.db.QueryRow(
		`SELECT id, name, url, outbound_token, inbound_token_hash, max_permission, last_seen_at, created_at
		 FROM peers WHERE id = ?`, strings.TrimSpace(id),
	)
	return scanPeerRow(row)
}

func (s *Store) GetPeerByInboundTokenHash(hash string) (*PeerRecord, error) {
	hash = strings.TrimSpace(hash)
	if hash == "" {
		return nil, sql.ErrNoRows
	}
	row := s.db.QueryRow(
		`SELECT id, name, url, outbound_token, inbound_token_hash, max_permission, last_seen_at, created_at
		 FROM peers WHERE inbound_token_hash = ?`, hash,
	)
	return scanPeerRow(row)
}

func (s *Store) ListPeers() ([]PeerRecord, error) {
	rows, err := s.db.Query(
		`SELECT id, name, url, outbound_token, inbound_token_hash, max_permission, last_seen_at, created_at
		 FROM peers ORDER BY name ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PeerRecord
	for rows.Next() {
		p, err := scanPeerRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) DeletePeerByName(name string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM peers WHERE name = ?`, strings.TrimSpace(name))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) TouchPeerLastSeen(id string, at time.Time) error {
	if at.IsZero() {
		at = time.Now()
	}
	_, err := s.db.Exec(`UPDATE peers SET last_seen_at = ? WHERE id = ?`, at.UnixNano(), id)
	return err
}

func (s *Store) GetForkRequest(peerID, forkID string) (*ForkRequestRecord, error) {
	row := s.db.QueryRow(
		`SELECT peer_id, fork_id, status, worktree_path, branch, task_id, updated_at
		 FROM fork_requests WHERE peer_id = ? AND fork_id = ?`, peerID, forkID,
	)
	var r ForkRequestRecord
	var upd int64
	if err := row.Scan(&r.PeerID, &r.ForkID, &r.Status, &r.WorktreePath, &r.Branch, &r.TaskID, &upd); err != nil {
		return nil, err
	}
	r.UpdatedAt = time.Unix(0, upd)
	return &r, nil
}

func (s *Store) UpsertForkRequest(r ForkRequestRecord) error {
	return upsertForkRequestExec(s.db, r)
}

// ListActiveForkWorktreePaths returns non-empty worktree_path values for fork_requests
// that are still in flight (pending or created) so /fork gc never removes a remote fork
// while it is being materialized or registered.
func (s *Store) ListActiveForkWorktreePaths() ([]string, error) {
	rows, err := s.db.Query(
		`SELECT DISTINCT worktree_path FROM fork_requests
		 WHERE worktree_path != '' AND status IN ('pending', 'created')`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err == nil && strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out, nil
}

func upsertForkRequestExec(db sqlExecutor, r ForkRequestRecord) error {
	if r.UpdatedAt.IsZero() {
		r.UpdatedAt = time.Now()
	}
	_, err := db.Exec(
		`INSERT INTO fork_requests (peer_id, fork_id, status, worktree_path, branch, task_id, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(peer_id, fork_id) DO UPDATE SET
		   status = excluded.status,
		   worktree_path = excluded.worktree_path,
		   branch = excluded.branch,
		   task_id = excluded.task_id,
		   updated_at = excluded.updated_at`,
		r.PeerID, r.ForkID, r.Status, r.WorktreePath, r.Branch, r.TaskID, r.UpdatedAt.UnixNano(),
	)
	return err
}

// CreateTaskRunAndForkRequest atomically persists a forked task, its initial run, and the
// fork_requests idempotency record in a single SQLite transaction.
func (s *Store) CreateTaskRunAndForkRequest(t core.Task, r core.Run, fr ForkRequestRecord) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := insertTask(tx, t); err != nil {
		return err
	}
	if err := insertRun(tx, r); err != nil {
		return err
	}
	if err := upsertForkRequestExec(tx, fr); err != nil {
		return err
	}
	return tx.Commit()
}

// ListKnownRepoCwds returns distinct working directories recorded in SQLite (tasks + pinned folders),
// enabling millisecond repo resolution without invoking slow native harness discovery. Task
// folders come first, most recently used first; pinned folders follow.
func (s *Store) ListKnownRepoCwds() ([]string, error) {
	seen := make(map[string]bool)
	var out []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}

	rows, err := s.db.Query(`SELECT cwd FROM tasks WHERE cwd != '' GROUP BY cwd ORDER BY MAX(updated_at) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cwd string
		if err := rows.Scan(&cwd); err == nil {
			add(cwd)
		}
	}

	// Include pinned folders from session_meta (keyed as "folder:<path>") or app_settings if present.
	metaRows, err := s.db.Query(`SELECT session_key FROM session_meta WHERE pinned = 1 AND session_key LIKE 'folder:%'`)
	if err == nil {
		defer metaRows.Close()
		for metaRows.Next() {
			var k string
			if err := metaRows.Scan(&k); err == nil {
				add(strings.TrimPrefix(k, "folder:"))
			}
		}
	}
	if raw, err := s.GetSetting("pinned_folders"); err == nil && raw != "" {
		var folders []string
		if json.Unmarshal([]byte(raw), &folders) == nil {
			for _, f := range folders {
				add(f)
			}
		}
	}
	return out, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPeerRow(row *sql.Row) (*PeerRecord, error) {
	p, err := scanPeerRows(row)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func scanPeerRows(row rowScanner) (PeerRecord, error) {
	var p PeerRecord
	var maxPerm string
	var lastSeen, created int64
	if err := row.Scan(&p.ID, &p.Name, &p.URL, &p.OutboundToken, &p.InboundTokenHash, &maxPerm, &lastSeen, &created); err != nil {
		return PeerRecord{}, err
	}
	if maxPerm != "" {
		p.MaxPermission = parsePermMode(maxPerm)
	}
	if lastSeen > 0 {
		p.LastSeenAt = time.Unix(0, lastSeen)
	}
	p.CreatedAt = time.Unix(0, created)
	return p, nil
}
