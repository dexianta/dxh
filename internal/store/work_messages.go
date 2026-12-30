package store

import (
	"database/sql"
	"encoding/json"
	"time"
)

// WorkToolCall represents one OpenAI-style function call persisted in a work agent turn.
type WorkToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// WorkMessage is one persisted LLM conversation turn for the built-in work agent loop.
type WorkMessage struct {
	ID         int64          `json:"id,omitempty"`
	SessionID  string         `json:"session_id"`
	Role       string         `json:"role"` // "user" | "assistant" | "tool"
	Content    string         `json:"content,omitempty"`
	Reasoning  string         `json:"reasoning,omitempty"`
	ToolCalls  []WorkToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolName   string         `json:"tool_name,omitempty"`
	CreatedAt  time.Time      `json:"created_at,omitempty"`
	Result     *WorkResult    `json:"-"` // Only attached on append. History carries a bounded preview.
}

func (s *Store) AppendWorkMessage(msg WorkMessage) (int64, error) {
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = time.Now()
	}
	var tcJSON string
	if len(msg.ToolCalls) > 0 {
		b, err := json.Marshal(msg.ToolCalls)
		if err != nil {
			return 0, err
		}
		tcJSON = string(b)
	}
	if msg.Result != nil {
		return s.appendWorkResult(msg, tcJSON)
	}
	return appendWorkMessage(s.db.Exec, msg, tcJSON)
}

func appendWorkMessage(exec func(string, ...any) (sql.Result, error), msg WorkMessage, tcJSON string) (int64, error) {
	res, err := exec(
		`INSERT INTO work_messages (session_id, role, content, reasoning, tool_calls, tool_call_id, tool_name, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		msg.SessionID, msg.Role, msg.Content, msg.Reasoning, tcJSON, msg.ToolCallID, msg.ToolName, msg.CreatedAt.UnixNano(),
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) ListWorkMessages(sessionID string) ([]WorkMessage, error) {
	rows, err := s.db.Query(
		`SELECT id, session_id, role, content, reasoning, tool_calls, tool_call_id, tool_name, created_at
		 FROM work_messages WHERE session_id = ? ORDER BY id ASC`,
		sessionID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkMessage
	for rows.Next() {
		var m WorkMessage
		var tcJSON string
		var ts int64
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &m.Reasoning, &tcJSON, &m.ToolCallID, &m.ToolName, &ts); err != nil {
			return nil, err
		}
		if tcJSON != "" {
			_ = json.Unmarshal([]byte(tcJSON), &m.ToolCalls)
		}
		if ts > 0 {
			m.CreatedAt = time.Unix(0, ts)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ListRecentWorkMessages returns at most limit most-recent messages for sessionID in chronological order.
func (s *Store) ListRecentWorkMessages(sessionID string, limit int) ([]WorkMessage, error) {
	if limit <= 0 {
		return s.ListWorkMessages(sessionID)
	}
	rows, err := s.db.Query(
		`SELECT id, session_id, role, content, reasoning, tool_calls, tool_call_id, tool_name, created_at
		 FROM work_messages WHERE session_id = ? ORDER BY id DESC LIMIT ?`,
		sessionID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rev []WorkMessage
	for rows.Next() {
		var m WorkMessage
		var tcJSON string
		var ts int64
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.Content, &m.Reasoning, &tcJSON, &m.ToolCallID, &m.ToolName, &ts); err != nil {
			return nil, err
		}
		if tcJSON != "" {
			_ = json.Unmarshal([]byte(tcJSON), &m.ToolCalls)
		}
		if ts > 0 {
			m.CreatedAt = time.Unix(0, ts)
		}
		rev = append(rev, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev, nil
}

func (s *Store) ReplaceWorkMessages(sessionID string, msgs []WorkMessage) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM work_messages WHERE session_id = ?`, sessionID); err != nil {
		return err
	}
	for _, msg := range msgs {
		if msg.CreatedAt.IsZero() {
			msg.CreatedAt = time.Now()
		}
		var tcJSON string
		if len(msg.ToolCalls) > 0 {
			b, err := json.Marshal(msg.ToolCalls)
			if err != nil {
				return err
			}
			tcJSON = string(b)
		}
		if _, err := tx.Exec(
			`INSERT INTO work_messages (session_id, role, content, reasoning, tool_calls, tool_call_id, tool_name, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			sessionID, msg.Role, msg.Content, msg.Reasoning, tcJSON, msg.ToolCallID, msg.ToolName, msg.CreatedAt.UnixNano(),
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}
