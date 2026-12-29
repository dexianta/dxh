package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// WorkVSHCommitKey binds a (session_id, idempotency_key) pair to one frozen VSH proposal
// digest so retries can safely reconcile receipts and conflicting reuses are rejected.
type WorkVSHCommitKey struct {
	SessionID      string    `json:"session_id"`
	IdempotencyKey string    `json:"idempotency_key"`
	ProposalID     string    `json:"proposal_id"`
	ProposalDigest string    `json:"proposal_digest"`
	Status         string    `json:"status"` // "pending" | "committed" | "partial" | "failed" | "unknown" | "denied"
	Summary        string    `json:"summary,omitempty"`
	OutcomesJSON   string    `json:"outcomes_json,omitempty"`
	CreatedAt      time.Time `json:"created_at,omitempty"`
	UpdatedAt      time.Time `json:"updated_at,omitempty"`
}

// WorkVSHReceipt records the durable per-item outcome of a VSH commit_changes execution.
type WorkVSHReceipt struct {
	ID             int64     `json:"id,omitempty"`
	SessionID      string    `json:"session_id"`
	IdempotencyKey string    `json:"idempotency_key"`
	ProposalID     string    `json:"proposal_id"`
	ProposalDigest string    `json:"proposal_digest"`
	ItemIndex      int       `json:"item_index"`
	ItemKey        string    `json:"item_key"`
	Kind           string    `json:"kind"`
	Target         string    `json:"target"`
	ContentDigest  string    `json:"content_digest"`
	Status         string    `json:"status"` // "executing" | "committed" | "failed" | "unknown"
	Output         string    `json:"output,omitempty"`
	Error          string    `json:"error,omitempty"`
	CreatedAt      time.Time `json:"created_at,omitempty"`
}

// ClaimWorkVSHCommitKey atomically claims (sessionID, idempotencyKey) for proposalDigest.
// - If unclaimed, inserts a new 'pending' row and returns (nil, false, nil).
// - If already claimed with the SAME proposalDigest, returns (existing, false, nil).
// - If already claimed with a DIFFERENT proposalDigest, returns (existing, true, nil) without modifying it.
func (s *Store) ClaimWorkVSHCommitKey(sessionID, idempotencyKey, proposalID, proposalDigest string) (*WorkVSHCommitKey, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()

	var existing WorkVSHCommitKey
	var createdNS, updatedNS int64
	err = tx.QueryRow(
		`SELECT session_id, idempotency_key, proposal_id, proposal_digest, status, summary, outcomes_json, created_at, updated_at
		 FROM work_vsh_commit_keys
		 WHERE session_id = ? AND idempotency_key = ?`,
		sessionID, idempotencyKey,
	).Scan(
		&existing.SessionID,
		&existing.IdempotencyKey,
		&existing.ProposalID,
		&existing.ProposalDigest,
		&existing.Status,
		&existing.Summary,
		&existing.OutcomesJSON,
		&createdNS,
		&updatedNS,
	)
	if err == nil {
		if createdNS > 0 {
			existing.CreatedAt = time.Unix(0, createdNS)
		}
		if updatedNS > 0 {
			existing.UpdatedAt = time.Unix(0, updatedNS)
		}
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		if existing.ProposalDigest != proposalDigest {
			return &existing, true, nil
		}
		return &existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}

	now := time.Now().UnixNano()
	if _, err := tx.Exec(
		`INSERT INTO work_vsh_commit_keys
		 (session_id, idempotency_key, proposal_id, proposal_digest, status, summary, outcomes_json, created_at, updated_at)
		 VALUES (?, ?, ?, ?, 'pending', '', '', ?, ?)`,
		sessionID, idempotencyKey, proposalID, proposalDigest, now, now,
	); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return nil, false, nil
}

// UpdateWorkVSHCommitKey records the latest status and JSON outcomes for a claimed commit key.
func (s *Store) UpdateWorkVSHCommitKey(sessionID, idempotencyKey, status, summary, outcomesJSON string) error {
	_, err := s.db.Exec(
		`UPDATE work_vsh_commit_keys
		 SET status = ?, summary = ?, outcomes_json = ?, updated_at = ?
		 WHERE session_id = ? AND idempotency_key = ?`,
		status, summary, outcomesJSON, time.Now().UnixNano(), sessionID, idempotencyKey,
	)
	return err
}

// BeginWorkVSHItemExecution atomically writes an 'executing' write-ahead intent row BEFORE
// dispatching an item's side effect. It fails closed if the item is already 'committed',
// 'executing', or 'unknown' (only absent rows or deterministic 'failed' rows may start).
func (s *Store) BeginWorkVSHItemExecution(r WorkVSHReceipt) error {
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var curStatus string
	err = tx.QueryRow(
		`SELECT status FROM work_vsh_receipts
		 WHERE session_id = ? AND idempotency_key = ? AND item_key = ?`,
		r.SessionID, r.IdempotencyKey, r.ItemKey,
	).Scan(&curStatus)
	switch {
	case err == nil:
		if curStatus != "failed" {
			return fmt.Errorf("item %q already has receipt status %q (manual reconciliation required)", r.ItemKey, curStatus)
		}
		if _, err := tx.Exec(
			`UPDATE work_vsh_receipts
			 SET status = 'executing', output = '', error = '', created_at = ?
			 WHERE session_id = ? AND idempotency_key = ? AND item_key = ? AND status = 'failed'`,
			r.CreatedAt.UnixNano(), r.SessionID, r.IdempotencyKey, r.ItemKey,
		); err != nil {
			return err
		}
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.Exec(
			`INSERT INTO work_vsh_receipts
			 (session_id, idempotency_key, proposal_id, proposal_digest, item_index, item_key, kind, target, content_digest, status, output, error, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'executing', '', '', ?)`,
			r.SessionID,
			r.IdempotencyKey,
			r.ProposalID,
			r.ProposalDigest,
			r.ItemIndex,
			r.ItemKey,
			r.Kind,
			r.Target,
			r.ContentDigest,
			r.CreatedAt.UnixNano(),
		); err != nil {
			return err
		}
	default:
		return err
	}
	return tx.Commit()
}

// RecordWorkVSHReceipt durably records a single item outcome. Once an item reaches status
// 'committed', later writes cannot downgrade it.
func (s *Store) RecordWorkVSHReceipt(r WorkVSHReceipt) error {
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	_, err := s.db.Exec(
		`INSERT INTO work_vsh_receipts
		 (session_id, idempotency_key, proposal_id, proposal_digest, item_index, item_key, kind, target, content_digest, status, output, error, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(session_id, idempotency_key, item_key) DO UPDATE SET
		   status = excluded.status,
		   output = excluded.output,
		   error = excluded.error,
		   created_at = excluded.created_at
		 WHERE work_vsh_receipts.status != 'committed'`,
		r.SessionID,
		r.IdempotencyKey,
		r.ProposalID,
		r.ProposalDigest,
		r.ItemIndex,
		r.ItemKey,
		r.Kind,
		r.Target,
		r.ContentDigest,
		r.Status,
		r.Output,
		r.Error,
		r.CreatedAt.UnixNano(),
	)
	return err
}

// ListWorkVSHReceipts lists all recorded item receipts for a commit key ordered by item_index.
func (s *Store) ListWorkVSHReceipts(sessionID, idempotencyKey string) ([]WorkVSHReceipt, error) {
	rows, err := s.db.Query(
		`SELECT id, session_id, idempotency_key, proposal_id, proposal_digest, item_index, item_key, kind, target, content_digest, status, output, error, created_at
		 FROM work_vsh_receipts
		 WHERE session_id = ? AND idempotency_key = ?
		 ORDER BY item_index ASC`,
		sessionID, idempotencyKey,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkVSHReceipt
	for rows.Next() {
		var r WorkVSHReceipt
		var ts int64
		if err := rows.Scan(
			&r.ID,
			&r.SessionID,
			&r.IdempotencyKey,
			&r.ProposalID,
			&r.ProposalDigest,
			&r.ItemIndex,
			&r.ItemKey,
			&r.Kind,
			&r.Target,
			&r.ContentDigest,
			&r.Status,
			&r.Output,
			&r.Error,
			&ts,
		); err != nil {
			return nil, err
		}
		if ts > 0 {
			r.CreatedAt = time.Unix(0, ts)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
