package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/dexianta/dxh/internal/core"
)

// Store persists dxh tasks, attached harness runs, and normalized event history in SQLite.
type Store struct {
	db *sql.DB
}

// DefaultDBPath returns ~/.dxh/dxh.db.
func DefaultDBPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".dxh", "dxh.db"), nil
}

// Open initializes or opens the SQLite database at path.
func Open(path string) (*Store, error) {
	if path != ":memory:" {
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
		// The DB holds transcripts, drafts, notes and the remote-control link secrets: keep
		// dxh's own data dir private. Only tighten a directory that is dxh's (never e.g. the
		// parent of a custom DB path like /tmp).
		if filepath.Base(dir) == ".dxh" {
			_ = os.Chmod(dir, 0o700)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single writer avoids SQLITE_BUSY under concurrent streaming goroutines.
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if path != ":memory:" {
		for _, f := range []string{path, path + "-wal", path + "-shm"} {
			_ = os.Chmod(f, 0o600) // private to the user (existing installs were 0644)
		}
	}
	return s, nil
}

func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	stmts := []string{
		`PRAGMA journal_mode = WAL;`,
		`PRAGMA synchronous = NORMAL;`,
		`PRAGMA busy_timeout = 5000;`,
		`PRAGMA foreign_keys = ON;`,
		`CREATE TABLE IF NOT EXISTS tasks (
			id TEXT PRIMARY KEY,
			parent_task_id TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL,
			custom_name INTEGER NOT NULL DEFAULT 0,
			cwd TEXT NOT NULL,
			active_harness TEXT NOT NULL,
			active_run_id TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			effort TEXT NOT NULL DEFAULT '',
			permission_mode TEXT NOT NULL DEFAULT 'auto',
			state TEXT NOT NULL DEFAULT 'idle',
			attention_note TEXT NOT NULL DEFAULT '',
			archived INTEGER NOT NULL DEFAULT 0,
			forked_from TEXT NOT NULL DEFAULT '',
			pending_handoff TEXT NOT NULL DEFAULT '',
			model_pending INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS runs (
			id TEXT PRIMARY KEY,
			task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
			harness TEXT NOT NULL,
			native_session_id TEXT NOT NULL DEFAULT '',
			cwd TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_runs_task ON runs(task_id, updated_at DESC);`,
		`CREATE TABLE IF NOT EXISTS events (
			seq INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
			run_id TEXT NOT NULL DEFAULT '',
			harness TEXT NOT NULL DEFAULT '',
			type TEXT NOT NULL,
			payload TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS artifact_messages (
            task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
            original_hash BLOB NOT NULL, created_ms INTEGER NOT NULL, linked_text TEXT NOT NULL,
            PRIMARY KEY(task_id,original_hash,created_ms)
        );`,
		`CREATE TABLE IF NOT EXISTS session_artifacts (
            task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE, id TEXT NOT NULL,
            name TEXT NOT NULL, mime TEXT NOT NULL, data BLOB NOT NULL,
            PRIMARY KEY(task_id,id,name)
        );`,
		`CREATE TABLE IF NOT EXISTS user_attachments (
            task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
            prompt_hash BLOB NOT NULL,
            created_ms INTEGER NOT NULL,
            attachments TEXT NOT NULL,
            PRIMARY KEY(task_id, prompt_hash, created_ms)
        );`,
		`CREATE TABLE IF NOT EXISTS work_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			role TEXT NOT NULL,
			content TEXT NOT NULL DEFAULT '',
			reasoning TEXT NOT NULL DEFAULT '',
			tool_calls TEXT NOT NULL DEFAULT '',
			tool_call_id TEXT NOT NULL DEFAULT '',
			tool_name TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_work_messages_session ON work_messages(session_id, id);`,
		`CREATE TABLE IF NOT EXISTS work_vsh_commit_keys (
			session_id TEXT NOT NULL,
			idempotency_key TEXT NOT NULL,
			proposal_id TEXT NOT NULL,
			proposal_digest TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'pending',
			summary TEXT NOT NULL DEFAULT '',
			outcomes_json TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (session_id, idempotency_key)
		);`,
		`CREATE TABLE IF NOT EXISTS work_vsh_receipts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			session_id TEXT NOT NULL,
			idempotency_key TEXT NOT NULL,
			proposal_id TEXT NOT NULL,
			proposal_digest TEXT NOT NULL,
			item_index INTEGER NOT NULL,
			item_key TEXT NOT NULL,
			kind TEXT NOT NULL,
			target TEXT NOT NULL,
			content_digest TEXT NOT NULL,
			status TEXT NOT NULL,
			output TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			UNIQUE (session_id, idempotency_key, item_key)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_work_vsh_receipts_key ON work_vsh_receipts(session_id, idempotency_key, item_index);`,
		`CREATE INDEX IF NOT EXISTS idx_events_task_seq ON events(task_id, seq);`,
		`CREATE TABLE IF NOT EXISTS session_meta (
			session_key TEXT PRIMARY KEY,
			last_seen_at INTEGER NOT NULL DEFAULT 0,
			pinned INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE TABLE IF NOT EXISTS parked_items (
			id TEXT PRIMARY KEY,
			kind TEXT NOT NULL DEFAULT 'park',
			title TEXT NOT NULL,
			note TEXT NOT NULL DEFAULT '',
			cwd TEXT NOT NULL DEFAULT '',
			branch TEXT NOT NULL DEFAULT '',
			source_harness TEXT NOT NULL DEFAULT '',
			source_task_id TEXT NOT NULL DEFAULT '',
			source_native_id TEXT NOT NULL DEFAULT '',
			source_title TEXT NOT NULL DEFAULT '',
			file_path TEXT NOT NULL DEFAULT '',
			content TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_parked_updated ON parked_items(updated_at DESC);`,
		`CREATE TABLE IF NOT EXISTS hq_topics (
			project_root TEXT NOT NULL,
			slug TEXT NOT NULL,
			title TEXT NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('active', 'blocked', 'parked', 'done')),
			summary TEXT NOT NULL,
			next_step TEXT NOT NULL,
			decisions TEXT NOT NULL,
			open_questions TEXT NOT NULL,
			refs TEXT NOT NULL,
			keywords TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (project_root, slug)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_hq_topics_updated ON hq_topics(project_root, updated_at DESC);`,
		`CREATE TABLE IF NOT EXISTS hq_topic_tasks (
			project_root TEXT NOT NULL,
			topic_slug TEXT NOT NULL,
			task_id TEXT NOT NULL,
			PRIMARY KEY (project_root, topic_slug, task_id),
			FOREIGN KEY (project_root, topic_slug) REFERENCES hq_topics(project_root, slug) ON DELETE CASCADE
		);`,
		`CREATE INDEX IF NOT EXISTS idx_hq_topic_tasks_task ON hq_topic_tasks(task_id);`,
		`CREATE INDEX IF NOT EXISTS idx_hq_topic_tasks_topic ON hq_topic_tasks(project_root, topic_slug);`,
		`CREATE TABLE IF NOT EXISTS hq_entries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			project_root TEXT NOT NULL,
			topic_slug TEXT NOT NULL,
			kind TEXT NOT NULL CHECK (kind IN ('milestone', 'decision', 'handoff', 'clear', 'note', 'worker')),
			task_id TEXT NOT NULL,
			actor TEXT NOT NULL,
			summary TEXT NOT NULL,
			details TEXT NOT NULL,
			created_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_hq_entries_topic ON hq_entries(project_root, topic_slug, created_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_hq_entries_project ON hq_entries(project_root, created_at DESC);`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS hq_search_fts USING fts5(project_root UNINDEXED, topic_slug UNINDEXED, kind UNINDEXED, ref_id UNINDEXED, text);`,
		`CREATE TABLE IF NOT EXISTS cron_jobs (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			project_root TEXT NOT NULL,
			cwd TEXT NOT NULL,
			schedule TEXT NOT NULL,
			timezone TEXT NOT NULL DEFAULT '',
			one_shot INTEGER NOT NULL DEFAULT 0,
			harness TEXT NOT NULL,
			model TEXT NOT NULL DEFAULT '',
			effort TEXT NOT NULL DEFAULT '',
			permission TEXT NOT NULL DEFAULT '',
			prompt TEXT NOT NULL,
			topic_slug TEXT NOT NULL DEFAULT '',
			session_mode TEXT NOT NULL DEFAULT 'reuse' CHECK (session_mode IN ('fresh', 'reuse')),
			reuse_task_id TEXT NOT NULL DEFAULT '',
			overlap_policy TEXT NOT NULL DEFAULT 'skip' CHECK (overlap_policy IN ('skip', 'queue')),
			enabled INTEGER NOT NULL DEFAULT 1,
			last_run_id TEXT NOT NULL DEFAULT '',
			last_task_id TEXT NOT NULL DEFAULT '',
			last_run_status TEXT NOT NULL DEFAULT '',
			last_run_summary TEXT NOT NULL DEFAULT '',
			last_run_at INTEGER NOT NULL DEFAULT 0,
			next_run_at INTEGER NOT NULL DEFAULT 0,
			run_count INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_cron_jobs_project ON cron_jobs(project_root, name);`,
		`CREATE INDEX IF NOT EXISTS idx_cron_jobs_due ON cron_jobs(enabled, next_run_at);`,
		`CREATE TABLE IF NOT EXISTS cron_runs (
			id TEXT PRIMARY KEY,
			job_id TEXT NOT NULL REFERENCES cron_jobs(id) ON DELETE CASCADE,
			task_id TEXT NOT NULL DEFAULT '',
			trigger_kind TEXT NOT NULL CHECK (trigger_kind IN ('schedule', 'manual')),
			status TEXT NOT NULL CHECK (status IN ('running', 'ok', 'error', 'skipped', 'cancelled')),
			summary TEXT NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT '',
			started_at INTEGER NOT NULL,
			finished_at INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE INDEX IF NOT EXISTS idx_cron_runs_job ON cron_runs(job_id, started_at DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_cron_runs_running ON cron_runs(job_id) WHERE status = 'running';`,
		`CREATE TABLE IF NOT EXISTS provider_usage (
			harness TEXT PRIMARY KEY,
			payload TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS provider_permissions (
			harness TEXT PRIMARY KEY,
			payload TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS session_drafts (
			task_id TEXT PRIMARY KEY,
			text TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS app_settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS peers (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			url TEXT NOT NULL DEFAULT '',
			outbound_token TEXT NOT NULL DEFAULT '',
			inbound_token_hash TEXT NOT NULL DEFAULT '',
			max_permission TEXT NOT NULL DEFAULT '',
			last_seen_at INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_peers_inbound_hash ON peers(inbound_token_hash);`,
		`CREATE TABLE IF NOT EXISTS fork_requests (
			peer_id TEXT NOT NULL,
			fork_id TEXT NOT NULL,
			status TEXT NOT NULL,
			worktree_path TEXT NOT NULL DEFAULT '',
			branch TEXT NOT NULL DEFAULT '',
			task_id TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (peer_id, fork_id)
		);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate (%s): %w", stmt[:min(40, len(stmt))], err)
		}
	}
	// Checked column upgrades for pre-existing databases (never swallow real SQLite errors).
	colMigrations := []struct {
		table, col, alter string
	}{
		{"tasks", "permission_mode", `ALTER TABLE tasks ADD COLUMN permission_mode TEXT NOT NULL DEFAULT 'auto'`},
		{"tasks", "model", `ALTER TABLE tasks ADD COLUMN model TEXT NOT NULL DEFAULT ''`},
		{"tasks", "effort", `ALTER TABLE tasks ADD COLUMN effort TEXT NOT NULL DEFAULT ''`},
		{"tasks", "parent_task_id", `ALTER TABLE tasks ADD COLUMN parent_task_id TEXT NOT NULL DEFAULT ''`},
		{"tasks", "custom_name", `ALTER TABLE tasks ADD COLUMN custom_name INTEGER NOT NULL DEFAULT 0`},
		{"tasks", "forked_from", `ALTER TABLE tasks ADD COLUMN forked_from TEXT NOT NULL DEFAULT ''`},
		{"tasks", "pending_handoff", `ALTER TABLE tasks ADD COLUMN pending_handoff TEXT NOT NULL DEFAULT ''`},
		{"tasks", "model_pending", `ALTER TABLE tasks ADD COLUMN model_pending INTEGER NOT NULL DEFAULT 0`},
		{"parked_items", "kind", `ALTER TABLE parked_items ADD COLUMN kind TEXT NOT NULL DEFAULT 'park'`},
		{"session_meta", "archived_at", `ALTER TABLE session_meta ADD COLUMN archived_at INTEGER NOT NULL DEFAULT 0`},
		{"session_meta", "marked_unread", `ALTER TABLE session_meta ADD COLUMN marked_unread INTEGER NOT NULL DEFAULT 0`},
	}
	for _, cm := range colMigrations {
		if err := s.ensureColumn(cm.table, cm.col, cm.alter); err != nil {
			return err
		}
	}
	if err := s.migrateQuestionDismissals(); err != nil {
		return err
	}
	if err := s.migrateDraftsToNotes(); err != nil {
		return err
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 1;`); err != nil {
		return fmt.Errorf("set schema user_version: %w", err)
	}
	return nil
}

func (s *Store) ensureColumn(table, column, alterStmt string) error {
	var present int
	if err := s.db.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&present); err != nil {
		return fmt.Errorf("check column %s.%s: %w", table, column, err)
	}
	if present > 0 {
		return nil
	}
	if _, err := s.db.Exec(alterStmt); err != nil {
		return fmt.Errorf("add column %s.%s: %w", table, column, err)
	}
	return nil
}

func (s *Store) migrateQuestionDismissals() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var present int
	if err := tx.QueryRow(`SELECT count(*) FROM pragma_table_info('session_meta') WHERE name = 'question_dismissed_at'`).Scan(&present); err != nil {
		return err
	}
	if present == 0 {
		if _, err := tx.Exec(`ALTER TABLE session_meta ADD COLUMN question_dismissed_at INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
		// Keep previously seen historical questions quiet while resurfacing recent open questions.
		if _, err := tx.Exec(`UPDATE session_meta SET question_dismissed_at = last_seen_at WHERE last_seen_at > 0 AND last_seen_at < ?`, time.Now().Add(-24*time.Hour).UnixNano()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) migrateDraftsToNotes() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO parked_items
		(id, kind, title, note, cwd, source_harness, source_task_id, source_native_id, source_title, content, created_at, updated_at)
		SELECT 'nt-draft-' || d.task_id || '-' || d.updated_at, 'note',
		       substr(trim(substr(ltrim(d.text), 1, instr(ltrim(d.text) || char(10), char(10)) - 1)), 1, 90),
		       d.text, COALESCE(t.cwd, ''), COALESCE(t.active_harness, ''), d.task_id,
		       COALESCE(r.native_session_id, ''), COALESCE(t.name, ''), d.text, d.updated_at, d.updated_at
		FROM session_drafts d
		LEFT JOIN tasks t ON t.id = d.task_id
		LEFT JOIN runs r ON r.id = t.active_run_id
		WHERE length(trim(d.text)) > 0
		ON CONFLICT(id) DO NOTHING`); err != nil {
		return fmt.Errorf("move saved drafts to notes: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM session_drafts`); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CreateTask(t core.Task) error {
	return insertTask(s.db, t)
}

// CreateTaskAndRun saves a new task and its first run in the same transaction.
func (s *Store) CreateTaskAndRun(t core.Task, r core.Run) error {
	return s.createTaskAndRun(t, r, nil)
}

// CreateTaskAndRunInHQTopic creates and tags a worker atomically.
func (s *Store) CreateTaskAndRunInHQTopic(t core.Task, r core.Run, topic core.HQTopic) error {
	return s.createTaskAndRun(t, r, &topic)
}

func (s *Store) createTaskAndRun(t core.Task, r core.Run, topic *core.HQTopic) error {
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
	if topic != nil {
		_, exists, err := getHQTopic(tx, topic.ProjectRoot, topic.Slug)
		if err != nil {
			return err
		}
		if !exists {
			if err := upsertHQTopic(tx, *topic); err != nil {
				return err
			}
		}
		if err := linkHQTopicTask(tx, topic.ProjectRoot, topic.Slug, t.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type sqlExecutor interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func insertTask(db sqlExecutor, t core.Task) error {
	now := time.Now()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	if t.UpdatedAt.IsZero() {
		t.UpdatedAt = now
	}
	if t.State == "" {
		t.State = core.StateIdle
	}
	if t.PermissionMode == "" {
		t.PermissionMode = core.PermAuto
	}
	forkedJSON := marshalForkedFrom(t.ForkedFrom)
	_, err := db.Exec(
		`INSERT INTO tasks (id, parent_task_id, name, custom_name, cwd, active_harness, active_run_id, model, effort, permission_mode, state, attention_note, archived, forked_from, pending_handoff, model_pending, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.ParentTaskID, t.Name, boolToInt(t.CustomName), t.Cwd, string(t.ActiveHarness), t.ActiveRunID, t.Model, t.Effort, string(t.PermissionMode), string(t.State),
		t.AttentionNote, boolToInt(t.Archived), forkedJSON, t.PendingHandoff, boolToInt(t.ModelPending), t.CreatedAt.UnixNano(), t.UpdatedAt.UnixNano(),
	)
	return err
}

func (s *Store) UpdateTask(t core.Task) error {
	if t.UpdatedAt.IsZero() {
		t.UpdatedAt = time.Now()
	}
	if t.PermissionMode == "" {
		t.PermissionMode = core.PermAuto
	}
	forkedJSON := marshalForkedFrom(t.ForkedFrom)
	// Archiving (killing) is final: once a row is archived, later full-row writes — e.g. a
	// snapshot queued before the kill that lands after it — must not resurrect it or roll
	// back its kill time, so they match no row.
	_, err := s.db.Exec(
		`UPDATE tasks
		 SET parent_task_id = ?, name = ?, custom_name = ?, cwd = ?, active_harness = ?, active_run_id = ?, model = ?, effort = ?, permission_mode = ?, state = ?, attention_note = ?, archived = ?, forked_from = ?, pending_handoff = ?, model_pending = ?, updated_at = ?
		 WHERE id = ? AND archived = 0`,
		t.ParentTaskID, t.Name, boolToInt(t.CustomName), t.Cwd, string(t.ActiveHarness), t.ActiveRunID, t.Model, t.Effort, string(t.PermissionMode), string(t.State),
		t.AttentionNote, boolToInt(t.Archived), forkedJSON, t.PendingHandoff, boolToInt(t.ModelPending), t.UpdatedAt.UnixNano(), t.ID,
	)
	return err
}

func (s *Store) GetTask(id string) (*core.Task, error) {
	row := s.db.QueryRow(
		`SELECT id, parent_task_id, name, custom_name, cwd, active_harness, active_run_id, model, effort, permission_mode, state, attention_note, archived, forked_from, pending_handoff, model_pending, created_at, updated_at
		 FROM tasks WHERE id = ?`, id,
	)
	var t core.Task
	var h, pm, st, forkedJSON string
	var customName, arch, modelPending int
	var cr, up int64
	if err := row.Scan(&t.ID, &t.ParentTaskID, &t.Name, &customName, &t.Cwd, &h, &t.ActiveRunID, &t.Model, &t.Effort, &pm, &st, &t.AttentionNote, &arch, &forkedJSON, &t.PendingHandoff, &modelPending, &cr, &up); err != nil {
		return nil, err
	}
	t.CustomName = customName != 0
	t.ModelPending = modelPending != 0
	t.ActiveHarness = core.Harness(h)
	t.PermissionMode = parsePermMode(pm)
	t.State = core.TaskState(st)
	t.Archived = arch != 0
	t.ForkedFrom = unmarshalForkedFrom(forkedJSON)
	t.CreatedAt = time.Unix(0, cr)
	t.UpdatedAt = time.Unix(0, up)
	return &t, nil
}

func (s *Store) ListTasks(includeArchived bool) ([]core.Task, error) {
	q := `SELECT id, parent_task_id, name, custom_name, cwd, active_harness, active_run_id, model, effort, permission_mode, state, attention_note, archived, forked_from, pending_handoff, model_pending, created_at, updated_at
	      FROM tasks`
	if !includeArchived {
		q += ` WHERE archived = 0`
	}
	q += ` ORDER BY updated_at DESC`

	rows, err := s.db.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []core.Task
	for rows.Next() {
		var t core.Task
		var h, pm, st, forkedJSON string
		var customName, arch, modelPending int
		var cr, up int64
		if err := rows.Scan(&t.ID, &t.ParentTaskID, &t.Name, &customName, &t.Cwd, &h, &t.ActiveRunID, &t.Model, &t.Effort, &pm, &st, &t.AttentionNote, &arch, &forkedJSON, &t.PendingHandoff, &modelPending, &cr, &up); err != nil {
			return nil, err
		}
		t.CustomName = customName != 0
		t.ModelPending = modelPending != 0
		t.ActiveHarness = core.Harness(h)
		t.PermissionMode = parsePermMode(pm)
		t.State = core.TaskState(st)
		t.Archived = arch != 0
		t.ForkedFrom = unmarshalForkedFrom(forkedJSON)
		t.CreatedAt = time.Unix(0, cr)
		t.UpdatedAt = time.Unix(0, up)
		out = append(out, t)
	}
	return out, rows.Err()
}

func marshalForkedFrom(f *core.ForkedFrom) string {
	if f == nil {
		return ""
	}
	b, err := json.Marshal(f)
	if err != nil {
		return ""
	}
	return string(b)
}

func unmarshalForkedFrom(raw string) *core.ForkedFrom {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var f core.ForkedFrom
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		return nil
	}
	return &f
}

func parsePermMode(s string) core.PermissionMode {
	if s == string(core.PermAsk) {
		return core.PermAsk
	}
	return core.PermAuto
}

func (s *Store) CreateRun(r core.Run) error {
	return insertRun(s.db, r)
}

func insertRun(db sqlExecutor, r core.Run) error {
	now := time.Now()
	if r.CreatedAt.IsZero() {
		r.CreatedAt = now
	}
	if r.UpdatedAt.IsZero() {
		r.UpdatedAt = now
	}
	_, err := db.Exec(
		`INSERT INTO runs (id, task_id, harness, native_session_id, cwd, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.TaskID, string(r.Harness), r.NativeSessionID, r.Cwd,
		r.CreatedAt.UnixNano(), r.UpdatedAt.UnixNano(),
	)
	return err
}

func (s *Store) UpdateRunSessionID(runID, nativeSessionID string) error {
	_, err := s.db.Exec(
		`UPDATE runs SET native_session_id = ?, updated_at = ? WHERE id = ?`,
		nativeSessionID, time.Now().UnixNano(), runID,
	)
	return err
}

// UpdateEmptyTaskHarness atomically updates an unused task's harness/model/effort/permissions
// and its active run's harness in a single transaction.
func (s *Store) UpdateEmptyTaskHarness(t core.Task, runID string) error {
	if t.UpdatedAt.IsZero() {
		t.UpdatedAt = time.Now()
	}
	if t.PermissionMode == "" {
		t.PermissionMode = core.PermAuto
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	forkedJSON := marshalForkedFrom(t.ForkedFrom)
	if _, err := tx.Exec(
		`UPDATE tasks
		 SET parent_task_id = ?, name = ?, custom_name = ?, cwd = ?, active_harness = ?, active_run_id = ?, model = ?, effort = ?, permission_mode = ?, state = ?, attention_note = ?, archived = ?, forked_from = ?, pending_handoff = ?, model_pending = ?, updated_at = ?
		 WHERE id = ? AND archived = 0`,
		t.ParentTaskID, t.Name, boolToInt(t.CustomName), t.Cwd, string(t.ActiveHarness), t.ActiveRunID, t.Model, t.Effort, string(t.PermissionMode), string(t.State),
		t.AttentionNote, boolToInt(t.Archived), forkedJSON, t.PendingHandoff, boolToInt(t.ModelPending), t.UpdatedAt.UnixNano(), t.ID,
	); err != nil {
		return err
	}
	if runID != "" {
		if _, err := tx.Exec(
			`UPDATE runs SET harness = ?, updated_at = ? WHERE id = ? AND task_id = ?`,
			string(t.ActiveHarness), t.UpdatedAt.UnixNano(), runID, t.ID,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListArchivedNativeSessions returns "<harness>:<native_session_id>" -> the archived
// (killed) task's updated_at for every run of an archived task, so the catalog can keep
// killed sessions hidden even though their native transcripts remain on disk.
func (s *Store) ListArchivedNativeSessions() (map[string]time.Time, error) {
	rows, err := s.db.Query(
		`SELECT r.harness, r.native_session_id, t.updated_at
		 FROM runs r JOIN tasks t ON r.task_id = t.id
		 WHERE t.archived = 1 AND r.native_session_id != ''`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]time.Time)
	for rows.Next() {
		var h, sid string
		var up int64
		if err := rows.Scan(&h, &sid, &up); err != nil {
			return nil, err
		}
		key := h + ":" + sid
		if ts := time.Unix(0, up); ts.After(out[key]) {
			out[key] = ts
		}
	}
	return out, rows.Err()
}

func (s *Store) ListRunsForTask(taskID string) ([]core.Run, error) {
	rows, err := s.db.Query(
		`SELECT id, task_id, harness, native_session_id, cwd, created_at, updated_at
		 FROM runs WHERE task_id = ? ORDER BY updated_at DESC`, taskID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []core.Run
	for rows.Next() {
		var r core.Run
		var h string
		var cr, up int64
		if err := rows.Scan(&r.ID, &r.TaskID, &h, &r.NativeSessionID, &r.Cwd, &cr, &up); err != nil {
			return nil, err
		}
		r.Harness = core.Harness(h)
		r.CreatedAt = time.Unix(0, cr)
		r.UpdatedAt = time.Unix(0, up)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) AppendEvent(ev core.Event) (int64, error) {
	res, err := insertEvent(s.db, ev)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func insertEvent(db sqlExecutor, ev core.Event) (sql.Result, error) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return nil, err
	}
	return db.Exec(
		`INSERT INTO events (task_id, run_id, harness, type, payload, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		ev.TaskID, ev.RunID, string(ev.Harness), string(ev.Type), string(b), ev.Timestamp.UnixNano(),
	)
}

func (s *Store) ClearEvents(taskID string) error {
	_, err := s.db.Exec(`DELETE FROM events WHERE task_id = ?`, taskID)
	return err
}

// AppendEvents inserts evs in a single transaction (one fsync instead of one per event).
func (s *Store) AppendEvents(evs []core.Event) error {
	if len(evs) == 0 {
		return nil
	}
	return s.writeEvents(evs, "")
}

// ReplaceThreadEvents atomically replaces the events of one of taskID's runs with evs, in one
// transaction, so a re-hydrated thread is never observed half-written and costs a single
// commit. Events of the session's other runs stay: that conversation isn't in this thread's
// transcript, so nothing could bring it back.
func (s *Store) ReplaceThreadEvents(taskID, runID string, evs []core.Event) error {
	return s.writeEvents(evs, `DELETE FROM events WHERE task_id = ? AND run_id IN (?, '')`, taskID, runID)
}

// writeEvents runs clear ("" for none) and inserts evs in one transaction.
func (s *Store) writeEvents(evs []core.Event, clear string, args ...any) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if clear != "" {
		if _, err := tx.Exec(clear, args...); err != nil {
			return err
		}
	}
	for _, ev := range evs {
		if _, err := insertEvent(tx, ev); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListEvents(taskID string, limit int) ([]core.Event, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if limit > 0 {
		rows, err = s.db.Query(
			`SELECT seq, payload FROM (
				SELECT seq, payload FROM events WHERE task_id = ? ORDER BY seq DESC LIMIT ?
			 ) ORDER BY seq ASC`, taskID, limit,
		)
	} else {
		rows, err = s.db.Query(
			`SELECT seq, payload FROM events WHERE task_id = ? ORDER BY seq ASC`, taskID,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []core.Event
	for rows.Next() {
		var seq int64
		var payload string
		if err := rows.Scan(&seq, &payload); err != nil {
			return nil, err
		}
		var ev core.Event
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			continue
		}
		ev.Seq = seq
		out = append(out, ev)
	}
	return out, rows.Err()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ListSessionMeta loads all persisted inbox metadata (last seen & pin state) keyed by session_key.
func (s *Store) ListSessionMeta() (map[string]core.SessionMeta, error) {
	rows, err := s.db.Query(`SELECT session_key, last_seen_at, pinned, archived_at, marked_unread, question_dismissed_at FROM session_meta`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]core.SessionMeta)
	for rows.Next() {
		var key string
		var seenNs, archivedNs, dismissedNs int64
		var pinned, markedUnread int
		if err := rows.Scan(&key, &seenNs, &pinned, &archivedNs, &markedUnread, &dismissedNs); err != nil {
			return nil, err
		}
		var seenAt, archivedAt, dismissedAt time.Time
		if seenNs > 0 {
			seenAt = time.Unix(0, seenNs)
		}
		if archivedNs > 0 {
			archivedAt = time.Unix(0, archivedNs)
		}
		if dismissedNs > 0 {
			dismissedAt = time.Unix(0, dismissedNs)
		}
		out[key] = core.SessionMeta{
			Key:                 key,
			LastSeenAt:          seenAt,
			Pinned:              pinned != 0,
			MarkedUnread:        markedUnread != 0,
			ArchivedAt:          archivedAt,
			QuestionDismissedAt: dismissedAt,
		}
	}
	return out, rows.Err()
}

// UpsertSessionMeta persists inbox metadata for one session key.
func (s *Store) UpsertSessionMeta(m core.SessionMeta) error {
	if m.Key == "" {
		return nil
	}
	var seenNs, archivedNs, dismissedNs int64
	if !m.LastSeenAt.IsZero() {
		seenNs = m.LastSeenAt.UnixNano()
	}
	if !m.ArchivedAt.IsZero() {
		archivedNs = m.ArchivedAt.UnixNano()
	}
	if !m.QuestionDismissedAt.IsZero() {
		dismissedNs = m.QuestionDismissedAt.UnixNano()
	}
	_, err := s.db.Exec(
		`INSERT INTO session_meta (session_key, last_seen_at, pinned, archived_at, marked_unread, question_dismissed_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(session_key) DO UPDATE SET last_seen_at = excluded.last_seen_at, pinned = excluded.pinned, archived_at = excluded.archived_at, marked_unread = excluded.marked_unread,
		 question_dismissed_at = max(session_meta.question_dismissed_at, excluded.question_dismissed_at)`,
		m.Key, seenNs, boolToInt(m.Pinned), archivedNs, boolToInt(m.MarkedUnread), dismissedNs,
	)
	return err
}

// SaveParkedItem inserts or updates a self-contained parked discussion brief or quick note.
func (s *Store) SaveParkedItem(p core.ParkedItem) error {
	now := time.Now()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = now
	}
	if p.Kind == "" {
		p.Kind = "park"
	}
	_, err := s.db.Exec(
		`INSERT INTO parked_items
		 (id, kind, title, note, cwd, branch, source_harness, source_task_id, source_native_id, source_title, file_path, content, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   kind = excluded.kind,
		   title = excluded.title,
		   note = excluded.note,
		   cwd = excluded.cwd,
		   branch = excluded.branch,
		   source_harness = excluded.source_harness,
		   source_task_id = excluded.source_task_id,
		   source_native_id = excluded.source_native_id,
		   source_title = excluded.source_title,
		   file_path = excluded.file_path,
		   content = excluded.content,
		   updated_at = excluded.updated_at`,
		p.ID, p.Kind, p.Title, p.Note, p.Cwd, p.Branch, string(p.SourceHarness),
		p.SourceTaskID, p.SourceNativeID, p.SourceTitle, p.FilePath, p.Content,
		p.CreatedAt.UnixNano(), p.UpdatedAt.UnixNano(),
	)
	return err
}

// ListParkedItems returns all parked discussion briefs and notes ordered newest-first.
func (s *Store) ListParkedItems() ([]core.ParkedItem, error) {
	rows, err := s.db.Query(
		`SELECT id, kind, title, note, cwd, branch, source_harness, source_task_id, source_native_id, source_title, file_path, content, created_at, updated_at
		 FROM parked_items
		 ORDER BY updated_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []core.ParkedItem
	for rows.Next() {
		var p core.ParkedItem
		var harness string
		var createdNs, updatedNs int64
		if err := rows.Scan(
			&p.ID, &p.Kind, &p.Title, &p.Note, &p.Cwd, &p.Branch, &harness,
			&p.SourceTaskID, &p.SourceNativeID, &p.SourceTitle, &p.FilePath, &p.Content,
			&createdNs, &updatedNs,
		); err != nil {
			return nil, err
		}
		if p.Kind == "" {
			p.Kind = "park"
		}
		p.SourceHarness = core.Harness(harness)
		p.CreatedAt = time.Unix(0, createdNs)
		p.UpdatedAt = time.Unix(0, updatedNs)
		out = append(out, p)
	}
	return out, rows.Err()
}

// DeleteParkedItem removes a parked discussion brief by ID.
func (s *Store) DeleteParkedItem(id string) error {
	_, err := s.db.Exec(`DELETE FROM parked_items WHERE id = ?`, id)
	return err
}

// SaveProviderUsage persists the latest live provider usage/rate-limit snapshot (e.g. captured from
// Claude rate_limit_event or Codex account/rateLimits/updated) so it survives dxh restarts.
func (s *Store) SaveProviderUsage(u core.ProviderUsage) error {
	if u.Harness == "" {
		return nil
	}
	if u.UpdatedAt.IsZero() {
		u.UpdatedAt = time.Now()
	}
	raw, err := json.Marshal(u)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`INSERT INTO provider_usage (harness, payload, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(harness) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at`,
		string(u.Harness), string(raw), u.UpdatedAt.UnixNano(),
	)
	return err
}

// ListProviderUsage returns persisted live provider usage snapshots keyed by harness.
func (s *Store) ListProviderUsage() (map[core.Harness]core.ProviderUsage, error) {
	rows, err := s.db.Query(`SELECT harness, payload, updated_at FROM provider_usage`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[core.Harness]core.ProviderUsage)
	for rows.Next() {
		var h, payload string
		var updatedNs int64
		if err := rows.Scan(&h, &payload, &updatedNs); err != nil {
			return nil, err
		}
		var u core.ProviderUsage
		if err := json.Unmarshal([]byte(payload), &u); err != nil {
			continue
		}
		if u.Harness == "" {
			u.Harness = core.Harness(h)
		}
		if u.UpdatedAt.IsZero() && updatedNs > 0 {
			u.UpdatedAt = time.Unix(0, updatedNs)
		}
		out[u.Harness] = u
	}
	return out, rows.Err()
}

// SaveProviderPermissions persists per-harness permission, sandbox, and safety guard settings.
func (s *Store) SaveProviderPermissions(p core.ProviderPermissions) error {
	if p.Harness == "" {
		return nil
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now()
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(
		`INSERT INTO provider_permissions (harness, payload, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(harness) DO UPDATE SET payload = excluded.payload, updated_at = excluded.updated_at`,
		string(p.Harness), string(raw), p.UpdatedAt.UnixNano(),
	)
	return err
}

// ListProviderPermissions returns persisted per-harness permission policies keyed by harness.
func (s *Store) ListProviderPermissions() (map[core.Harness]core.ProviderPermissions, error) {
	rows, err := s.db.Query(`SELECT harness, payload, updated_at FROM provider_permissions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[core.Harness]core.ProviderPermissions)
	for rows.Next() {
		var h, payload string
		var updatedNs int64
		if err := rows.Scan(&h, &payload, &updatedNs); err != nil {
			return nil, err
		}
		var p core.ProviderPermissions
		if err := json.Unmarshal([]byte(payload), &p); err != nil {
			continue
		}
		if p.Harness == "" {
			p.Harness = core.Harness(h)
		}
		if p.UpdatedAt.IsZero() && updatedNs > 0 {
			p.UpdatedAt = time.Unix(0, updatedNs)
		}
		out[p.Harness] = p
	}
	return out, rows.Err()
}

// GetSetting returns a persisted global app setting value (empty string if unset).
func (s *Store) GetSetting(key string) (string, error) {
	if strings.TrimSpace(key) == "" {
		return "", nil
	}
	var val string
	err := s.db.QueryRow(`SELECT value FROM app_settings WHERE key = ?`, key).Scan(&val)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return val, err
}

// SettingKeysWithPrefix lists the non-empty settings whose key starts with prefix, the most
// recently saved first.
func (s *Store) SettingKeysWithPrefix(prefix string) ([]string, error) {
	rows, err := s.db.Query(`SELECT key FROM app_settings WHERE substr(key, 1, ?) = ? AND value != '' ORDER BY updated_at DESC`, len(prefix), prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// SetSetting persists a global app setting value in SQLite.
func (s *Store) SetSetting(key, value string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	_, err := s.db.Exec(
		`INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, time.Now().UnixNano(),
	)
	return err
}

// SetSettings saves related settings together so another process cannot load
// a partially updated configuration (for example a new URL with an old token).
func (s *Store) SetSettings(values map[string]string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for key, value := range values {
		if _, err = tx.Exec(`INSERT INTO app_settings(key,value,updated_at) VALUES(?,?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, key, value, time.Now().UnixNano()); err != nil {
			return err
		}
	}
	return tx.Commit()
}
