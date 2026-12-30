package store

import (
	"encoding/json"
	"errors"
	"time"
)

// ponytail: keep at most 8 MiB of returned JSON per chat. Revisit when
// follow-up tasks routinely need larger tables or older results.
const (
	MaxWorkResultBytes = 1 << 20
	MaxWorkResults     = 8
)

type WorkResult struct {
	ID, Scope, Label string
	Value            []byte
}

type WorkResultInfo struct {
	ID        string    `json:"id"`
	Label     string    `json:"label"`
	Bytes     int       `json:"bytes"`
	CreatedAt time.Time `json:"created_at"`
}

// Save the explicit return and its tool message atomically. The foreign key
// makes removing history remove its results, including during replacement.
func (s *Store) appendWorkResult(msg WorkMessage, tcJSON string) (int64, error) {
	r := msg.Result
	if msg.Role != "tool" || msg.ToolName != "python" || msg.SessionID == "" || r.Scope == "" || r.ID == "" || len(r.Value) > MaxWorkResultBytes || !json.Valid(r.Value) {
		return 0, errors.New("invalid Work result")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	id, err := appendWorkMessage(tx.Exec, msg, tcJSON)
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(`INSERT INTO work_python_results(message_id,result_id,scope,label,value) VALUES(?,?,?,?,?)`, id, r.ID, r.Scope, r.Label, r.Value); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(`DELETE FROM work_python_results WHERE message_id IN (
		SELECT r.message_id FROM work_messages m JOIN work_python_results r ON r.message_id=m.id
		WHERE m.session_id=? ORDER BY m.id DESC LIMIT -1 OFFSET ?)`, msg.SessionID, MaxWorkResults); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func (s *Store) WorkResultValue(sessionID, scope, id string) (json.RawMessage, error) {
	var raw []byte
	err := s.db.QueryRow(`SELECT r.value FROM work_python_results r JOIN work_messages m ON m.id=r.message_id
		WHERE m.session_id=? AND r.scope=? AND r.result_id=?`, sessionID, scope, id).Scan(&raw)
	return json.RawMessage(raw), err
}

func (s *Store) ListWorkResults(sessionID, scope string) ([]WorkResultInfo, error) {
	rows, err := s.db.Query(`SELECT r.result_id,r.label,length(r.value),m.created_at
		FROM work_messages m JOIN work_python_results r ON r.message_id=m.id
		WHERE m.session_id=? AND r.scope=? ORDER BY m.id DESC LIMIT ?`, sessionID, scope, MaxWorkResults)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkResultInfo{}
	for rows.Next() {
		var info WorkResultInfo
		var ns int64
		if err := rows.Scan(&info.ID, &info.Label, &info.Bytes, &ns); err != nil {
			return nil, err
		}
		info.CreatedAt = time.Unix(0, ns).UTC()
		out = append(out, info)
	}
	return out, rows.Err()
}
