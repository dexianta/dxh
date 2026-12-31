package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func newTodoID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "td_" + hex.EncodeToString(b[:])
}

func normalizeTodoPriority(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case core.TodoPriorityHigh:
		return core.TodoPriorityHigh
	case core.TodoPriorityLow:
		return core.TodoPriorityLow
	default:
		return core.TodoPriorityNormal
	}
}

func normalizeTodoStatus(st string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "":
		return core.TodoStatusProposed, nil
	case core.TodoStatusProposed, core.TodoStatusOpen, core.TodoStatusDone, core.TodoStatusDismissed:
		return strings.ToLower(strings.TrimSpace(st)), nil
	default:
		return "", fmt.Errorf("invalid todo status %q", st)
	}
}

func sanitizeTodoURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return raw
	}
	return ""
}

// UpsertWorkTodo inserts a todo or deduplicates by SourceKey.
// If an item with the same SourceKey was already marked done or dismissed, it is NOT resurrected
// and (existing, false, nil) is returned. If it is still proposed/open, metadata is refreshed in place.
func (s *Store) UpsertWorkTodo(in core.WorkTodo) (core.WorkTodo, bool, error) {
	if s == nil || s.db == nil {
		return core.WorkTodo{}, false, errors.New("store unavailable")
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return core.WorkTodo{}, false, errors.New("todo title is required")
	}
	in.SourceKey = strings.TrimSpace(in.SourceKey)
	in.Source = strings.TrimSpace(in.Source)
	in.SourceURL = sanitizeTodoURL(in.SourceURL)
	in.Detail = strings.TrimSpace(in.Detail)
	in.SuggestedPrompt = strings.TrimSpace(in.SuggestedPrompt)
	in.DueAt = strings.TrimSpace(in.DueAt)
	in.TaskID = strings.TrimSpace(in.TaskID)
	in.Priority = normalizeTodoPriority(in.Priority)
	st, err := normalizeTodoStatus(in.Status)
	if err != nil {
		return core.WorkTodo{}, false, err
	}
	in.Status = st

	now := time.Now()
	nowMs := now.UnixMilli()

	if in.SourceKey != "" {
		existing, ok, err := s.getWorkTodoBySourceKey(in.SourceKey)
		if err != nil {
			return core.WorkTodo{}, false, err
		}
		if ok {
			if existing.Status == core.TodoStatusDone || existing.Status == core.TodoStatusDismissed {
				return existing, false, nil
			}
			// Refresh active todo in place without duplicating.
			existing.Title = in.Title
			if in.Source != "" {
				existing.Source = in.Source
			}
			if in.SourceURL != "" {
				existing.SourceURL = in.SourceURL
			}
			if in.Detail != "" {
				existing.Detail = in.Detail
			}
			if in.SuggestedPrompt != "" {
				existing.SuggestedPrompt = in.SuggestedPrompt
			}
			existing.Priority = in.Priority
			if in.DueAt != "" {
				existing.DueAt = in.DueAt
			}
			existing.UpdatedAt = now
			_, err = s.db.Exec(
				`UPDATE work_todos SET source=?, source_url=?, title=?, detail=?, suggested_prompt=?, priority=?, due_at=?, updated_at=? WHERE id=?`,
				existing.Source, existing.SourceURL, existing.Title, existing.Detail, existing.SuggestedPrompt, existing.Priority, existing.DueAt, nowMs, existing.ID,
			)
			if err != nil {
				return core.WorkTodo{}, false, fmt.Errorf("update existing work todo: %w", err)
			}
			return existing, false, nil
		}
	}

	if in.ID == "" {
		in.ID = newTodoID()
	}
	in.CreatedAt = now
	in.UpdatedAt = now
	_, err = s.db.Exec(
		`INSERT INTO work_todos (id, source_key, source, source_url, title, detail, suggested_prompt, priority, status, due_at, task_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ID, in.SourceKey, in.Source, in.SourceURL, in.Title, in.Detail, in.SuggestedPrompt, in.Priority, in.Status, in.DueAt, in.TaskID, nowMs, nowMs,
	)
	if err != nil {
		return core.WorkTodo{}, false, fmt.Errorf("insert work todo: %w", err)
	}
	return in, true, nil
}

func scanWorkTodo(row interface{ Scan(dest ...any) error }) (core.WorkTodo, error) {
	var td core.WorkTodo
	var createdMs, updatedMs int64
	if err := row.Scan(
		&td.ID, &td.SourceKey, &td.Source, &td.SourceURL, &td.Title, &td.Detail,
		&td.SuggestedPrompt, &td.Priority, &td.Status, &td.DueAt, &td.TaskID,
		&createdMs, &updatedMs,
	); err != nil {
		return core.WorkTodo{}, err
	}
	td.CreatedAt = time.UnixMilli(createdMs)
	td.UpdatedAt = time.UnixMilli(updatedMs)
	return td, nil
}

func (s *Store) getWorkTodoBySourceKey(key string) (core.WorkTodo, bool, error) {
	row := s.db.QueryRow(
		`SELECT id, source_key, source, source_url, title, detail, suggested_prompt, priority, status, due_at, task_id, created_at, updated_at
		 FROM work_todos WHERE source_key = ? LIMIT 1`, key,
	)
	td, err := scanWorkTodo(row)
	if errors.Is(err, sql.ErrNoRows) {
		return core.WorkTodo{}, false, nil
	}
	if err != nil {
		return core.WorkTodo{}, false, err
	}
	return td, true, nil
}

// GetWorkTodo fetches a single todo by ID.
func (s *Store) GetWorkTodo(id string) (core.WorkTodo, bool, error) {
	if s == nil || s.db == nil {
		return core.WorkTodo{}, false, nil
	}
	row := s.db.QueryRow(
		`SELECT id, source_key, source, source_url, title, detail, suggested_prompt, priority, status, due_at, task_id, created_at, updated_at
		 FROM work_todos WHERE id = ?`, strings.TrimSpace(id),
	)
	td, err := scanWorkTodo(row)
	if errors.Is(err, sql.ErrNoRows) {
		return core.WorkTodo{}, false, nil
	}
	if err != nil {
		return core.WorkTodo{}, false, err
	}
	return td, true, nil
}

// ListWorkTodos lists active todos (and optionally done/dismissed ones), sorted by urgency & recency.
func (s *Store) ListWorkTodos(includeClosed bool, limit int) ([]core.WorkTodo, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	query := `SELECT id, source_key, source, source_url, title, detail, suggested_prompt, priority, status, due_at, task_id, created_at, updated_at
		FROM work_todos`
	if !includeClosed {
		query += ` WHERE status IN ('proposed', 'open')`
	}
	query += ` ORDER BY
		CASE status WHEN 'proposed' THEN 0 WHEN 'open' THEN 1 WHEN 'done' THEN 2 ELSE 3 END,
		CASE priority WHEN 'high' THEN 0 WHEN 'normal' THEN 1 ELSE 2 END,
		updated_at DESC
		LIMIT ?`
	rows, err := s.db.Query(query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.WorkTodo
	for rows.Next() {
		td, err := scanWorkTodo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, td)
	}
	return out, rows.Err()
}

// UpdateWorkTodoStatus transitions a todo's status and optionally attaches a task_id.
func (s *Store) UpdateWorkTodoStatus(id, status, taskID string) (core.WorkTodo, error) {
	if s == nil || s.db == nil {
		return core.WorkTodo{}, errors.New("store unavailable")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return core.WorkTodo{}, errors.New("todo id is required")
	}
	st, err := normalizeTodoStatus(status)
	if err != nil {
		return core.WorkTodo{}, err
	}
	now := time.Now()
	taskID = strings.TrimSpace(taskID)
	var res sql.Result
	if taskID != "" {
		res, err = s.db.Exec(`UPDATE work_todos SET status=?, task_id=?, updated_at=? WHERE id=?`, st, taskID, now.UnixMilli(), id)
	} else {
		res, err = s.db.Exec(`UPDATE work_todos SET status=?, updated_at=? WHERE id=?`, st, now.UnixMilli(), id)
	}
	if err != nil {
		return core.WorkTodo{}, fmt.Errorf("update work todo: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return core.WorkTodo{}, fmt.Errorf("todo %q not found", id)
	}
	td, _, err := s.GetWorkTodo(id)
	return td, err
}

// DeleteWorkTodo permanently removes a todo row by ID.
func (s *Store) DeleteWorkTodo(id string) error {
	if s == nil || s.db == nil {
		return errors.New("store unavailable")
	}
	_, err := s.db.Exec(`DELETE FROM work_todos WHERE id = ?`, strings.TrimSpace(id))
	return err
}
