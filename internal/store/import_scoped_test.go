package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

func mkTask(t *testing.T, s *Store, id, parent, name string, custom bool, h core.Harness, native, handoff string, at time.Time) {
	t.Helper()
	task := core.Task{ID: id, ParentTaskID: parent, Name: name, CustomName: custom, Cwd: "/work/proj", ActiveHarness: h,
		ActiveRunID: "r-" + id, PermissionMode: core.PermAuto, State: core.StateIdle, PendingHandoff: handoff, CreatedAt: at, UpdatedAt: at}
	run := core.Run{ID: "r-" + id, TaskID: id, Harness: h, NativeSessionID: native, Cwd: "/work/proj", CreatedAt: at, UpdatedAt: at}
	if err := s.CreateTaskAndRun(task, run); err != nil {
		t.Fatal(err)
	}
}

func count(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func str(t *testing.T, s *Store, q string, args ...any) string {
	t.Helper()
	var v string
	if err := s.db.QueryRow(q, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return v
}

// openCopy is the import's view of a scoped database: a copy, opened once so its schema is
// current (which also turns its saved drafts into notes).
func openCopy(t *testing.T, path string) {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

// TestImportScopedMergesIntoTheMainDatabase: a scoped database whose sessions the main one
// mostly has already. The main database keeps its sessions and names, gaining a note for a name
// given in the `dxh .` window; a sub-agent only the scoped one had comes over under its parent
// here; a never-started session comes over only with a handoff waiting; seen marks keep the
// latest and pins either; notes and a saved draft point at the sessions here. Run again, it
// changes nothing, even with its mark removed.
func TestImportScopedMergesIntoTheMainDatabase(t *testing.T) {
	dir := t.TempDir()
	main, err := Open(filepath.Join(dir, "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	mkTask(t, main, "t_main1", "", "the main name", true, core.HarnessClaude, "N1", "", t0)
	mkTask(t, main, "t_other", "", "unrelated", false, core.HarnessCodex, "N9", "", t0)
	for _, m := range []core.SessionMeta{
		{Key: "claude:N1", LastSeenAt: t0.Add(time.Hour)},
		{Key: "codex:N9", LastSeenAt: t0.Add(5 * time.Hour), MarkedUnread: true},
	} {
		if err := main.UpsertSessionMeta(m); err != nil {
			t.Fatal(err)
		}
	}

	scPath := filepath.Join(dir, "scoped.db")
	sc, err := Open(scPath)
	if err != nil {
		t.Fatal(err)
	}
	mkTask(t, sc, "t_sc1", "", "named in the folder", true, core.HarnessClaude, "N1", "", t0)
	mkTask(t, sc, "t_child", "t_sc1", "a sub-agent", false, core.HarnessCodex, "N2", "", t0.Add(time.Minute))
	mkTask(t, sc, "t_empty", "", "never started", false, core.HarnessClaude, "", "", t0.Add(2*time.Minute))
	mkTask(t, sc, "t_handoff", "", "waiting", false, core.HarnessClaude, "", "context from a park", t0.Add(3*time.Minute))
	for _, m := range []core.SessionMeta{
		{Key: "claude:N1", LastSeenAt: t0.Add(2 * time.Hour), Pinned: true},
		{Key: "codex:N2", LastSeenAt: t0.Add(30 * time.Minute)},
		{Key: "codex:N9", LastSeenAt: t0.Add(time.Hour)},
	} {
		if err := sc.UpsertSessionMeta(m); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []core.ParkedItem{
		{ID: "nt-1", Kind: "note", Title: "on sc1", SourceTaskID: "t_sc1", Content: "remember this", CreatedAt: t0, UpdatedAt: t0},
		{ID: "nt-2", Kind: "note", Title: "on the empty one", SourceTaskID: "t_empty", Content: "and this", CreatedAt: t0, UpdatedAt: t0},
	} {
		if err := sc.SaveParkedItem(p); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sc.db.Exec(`INSERT INTO session_drafts (task_id, text, updated_at) VALUES ('t_child', 'half a thought', ?)`, t0.UnixNano()); err != nil {
		t.Fatal(err)
	}
	// Work the `dxh .` window paused at a /reload, and lost when it was killed.
	for k, v := range map[string]string{
		"interrupted_work": `{"t_sc1":{"reason":"reload","turn":true,"auto_resume":true},"t_child":{"reason":"reload","turn":true,"auto_resume":true},"t_empty":{"reason":"quit"}}`,
		"inflight_work":    `{"t_sc1":{"reason":"crash-scoped"},"t_child":{"reason":"crash","turn":true}}`,
	} {
		if err := sc.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range map[string]string{
		"interrupted_work": `{"t_other":{"reason":"quit"}}`,
		"inflight_work":    `{"t_main1":{"reason":"crash-main"}}`,
	} {
		if err := main.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	sc.Close()
	openCopy(t, scPath)

	before := count(t, main, `SELECT count(*) FROM tasks`)
	got, err := main.ImportScoped(scPath, "proj-0f94aaf1", "files-1", t0.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if want := (ScopedImport{Merged: 1, Added: 2, Skipped: 1, Meta: 3, Notes: 4, Paused: 3}); got != want {
		t.Fatalf("import did %+v, want %+v", got, want)
	}
	if n := count(t, main, `SELECT count(*) FROM tasks`); n != before+2 {
		t.Fatalf("%d sessions after, want %d (the sub-agent and the waiting handoff)", n, before+2)
	}
	if name := str(t, main, `SELECT name FROM tasks WHERE id = 't_main1'`); name != "the main name" {
		t.Fatalf("the main session was renamed %q", name)
	}
	if note := str(t, main, `SELECT content FROM parked_items WHERE source_task_id = 't_main1' AND title LIKE 'Also named%'`); !strings.Contains(note, "named in the folder") {
		t.Fatalf("the other name's note says %q", note)
	}
	if p := str(t, main, `SELECT parent_task_id FROM tasks WHERE id = 't_child'`); p != "t_main1" {
		t.Fatalf("the sub-agent's parent is %q, want the main session t_main1", p)
	}
	if n := count(t, main, `SELECT count(*) FROM runs WHERE task_id = 't_child' AND native_session_id = 'N2'`); n != 1 {
		t.Fatal("the sub-agent's run didn't come over")
	}
	if n := count(t, main, `SELECT count(*) FROM tasks WHERE id = 't_empty'`); n != 0 {
		t.Fatal("a never-started session with nothing in it came over")
	}
	if h := str(t, main, `SELECT pending_handoff FROM tasks WHERE id = 't_handoff'`); h != "context from a park" {
		t.Fatalf("the waiting handoff came over as %q", h)
	}
	meta, err := main.ListSessionMeta()
	if err != nil {
		t.Fatal(err)
	}
	if m := meta["claude:N1"]; !m.LastSeenAt.Equal(t0.Add(2*time.Hour)) || !m.Pinned {
		t.Fatalf("merged marks %+v, want the later seen time and the pin", m)
	}
	if m := meta["codex:N9"]; !m.LastSeenAt.Equal(t0.Add(5*time.Hour)) || !m.MarkedUnread {
		t.Fatalf("marks the main database had later became %+v", m)
	}
	if m := meta["codex:N2"]; !m.LastSeenAt.Equal(t0.Add(30 * time.Minute)) {
		t.Fatalf("the sub-agent's marks %+v", m)
	}
	if src := str(t, main, `SELECT source_task_id FROM parked_items WHERE id = 'nt-1'`); src != "t_main1" {
		t.Fatalf("a note on the merged session points at %q", src)
	}
	if src := str(t, main, `SELECT source_task_id FROM parked_items WHERE id = 'nt-2'`); src != "" {
		t.Fatalf("a note on a session left behind points at %q", src)
	}
	if src := str(t, main, `SELECT source_task_id FROM parked_items WHERE content = 'half a thought'`); src != "t_child" {
		t.Fatalf("the saved draft points at %q", src)
	}
	if ok, err := main.ScopedImported("proj-0f94aaf1", "files-1"); err != nil || !ok {
		t.Fatalf("not marked as brought over (%v)", err)
	}
	if ok, _ := main.ScopedImported("proj-0f94aaf1", "files-2"); ok {
		t.Fatal("marked as brought over though its files changed since")
	}
	if j := str(t, main, `SELECT value FROM app_settings WHERE key = 'interrupted_work'`); !strings.Contains(j, `"t_other"`) ||
		!strings.Contains(j, `"t_main1":{"reason":"reload"`) || !strings.Contains(j, `"t_child"`) || strings.Contains(j, "t_empty") || strings.Contains(j, "t_sc1") {
		t.Fatalf("paused work after: %s", j)
	}
	if j := str(t, main, `SELECT value FROM app_settings WHERE key = 'inflight_work'`); !strings.Contains(j, "crash-main") ||
		strings.Contains(j, "crash-scoped") || !strings.Contains(j, `"t_child"`) {
		t.Fatalf("lost work after: %s", j)
	}

	snapshot := func() string {
		var b strings.Builder
		for _, q := range []string{
			`SELECT group_concat(id || '|' || parent_task_id || '|' || name || '|' || active_run_id, ';') FROM (SELECT * FROM tasks ORDER BY id)`,
			`SELECT group_concat(id || '|' || task_id || '|' || native_session_id, ';') FROM (SELECT * FROM runs ORDER BY id)`,
			`SELECT group_concat(session_key || '|' || last_seen_at || '|' || pinned, ';') FROM (SELECT * FROM session_meta ORDER BY session_key)`,
			`SELECT group_concat(id || '|' || source_task_id, ';') FROM (SELECT * FROM parked_items ORDER BY id)`,
			`SELECT group_concat(key || '|' || value, ';') FROM (SELECT * FROM app_settings WHERE key LIKE '%_work' ORDER BY key)`,
		} {
			b.WriteString(str(t, main, q) + "\n")
		}
		return b.String()
	}
	was := snapshot()
	if again, err := main.ImportScoped(scPath, "proj-0f94aaf1", "files-1", t0.Add(48*time.Hour)); err != nil || again != (ScopedImport{}) {
		t.Fatalf("a second import did %+v (%v), want nothing", again, err)
	}
	// Files changed since (an older dxh wrote to it), or the mark gone: it runs again, and
	// changes nothing that came over already.
	if _, err := main.ImportScoped(scPath, "proj-0f94aaf1", "files-2", t0.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if now := snapshot(); now != was {
		t.Fatalf("importing again after its files changed changed the database:\nbefore %s\nafter  %s", was, now)
	}
	if ok, _ := main.ScopedImported("proj-0f94aaf1", "files-2"); !ok {
		t.Fatal("the mark doesn't record the files it came over as")
	}
	if _, err := main.db.Exec(`DELETE FROM app_settings WHERE key = ?`, scopedImportKey+"proj-0f94aaf1"); err != nil {
		t.Fatal(err)
	}
	if _, err := main.ImportScoped(scPath, "proj-0f94aaf1", "files-2", t0.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if now := snapshot(); now != was {
		t.Fatalf("importing again with the mark removed changed the database:\nbefore %s\nafter  %s", was, now)
	}
}

// TestImportScopedFromAnOldSchema: a scoped database last written by an older dxh, without
// columns added since, comes over once its copy has been opened.
func TestImportScopedFromAnOldSchema(t *testing.T) {
	dir := t.TempDir()
	main, err := Open(filepath.Join(dir, "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	old := filepath.Join(dir, "old.db")
	db, err := sql.Open("sqlite", old)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE tasks (id TEXT PRIMARY KEY, name TEXT NOT NULL, cwd TEXT NOT NULL, active_harness TEXT NOT NULL,
			active_run_id TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT 'idle', attention_note TEXT NOT NULL DEFAULT '',
			archived INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL)`,
		`CREATE TABLE runs (id TEXT PRIMARY KEY, task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE, harness TEXT NOT NULL,
			native_session_id TEXT NOT NULL DEFAULT '', cwd TEXT NOT NULL, created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL)`,
		`CREATE TABLE session_meta (session_key TEXT PRIMARY KEY, last_seen_at INTEGER NOT NULL DEFAULT 0, pinned INTEGER NOT NULL DEFAULT 0)`,
		`INSERT INTO tasks (id, name, cwd, active_harness, active_run_id, created_at, updated_at) VALUES ('t_old', 'old one', '/w', 'claude', 'r_old', 1, 2)`,
		`INSERT INTO runs (id, task_id, harness, native_session_id, cwd, created_at, updated_at) VALUES ('r_old', 't_old', 'claude', 'N-old', '/w', 1, 2)`,
		`INSERT INTO session_meta (session_key, last_seen_at, pinned) VALUES ('claude:N-old', 5, 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	openCopy(t, old)
	got, err := main.ImportScoped(old, "old-1234abcd", "files", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.Added != 1 || got.Meta != 1 {
		t.Fatalf("import did %+v, want the old session and its marks", got)
	}
	if mp := str(t, main, `SELECT model_pending || '|' || permission_mode FROM tasks WHERE id = 't_old'`); mp != "0|auto" {
		t.Fatalf("columns the old schema lacked came over as %q", mp)
	}
	if a := str(t, main, `SELECT archived_at || '|' || pinned FROM session_meta WHERE session_key = 'claude:N-old'`); a != "0|1" {
		t.Fatalf("marks came over as %q", a)
	}
}

// TestImportScopedBringsBackASessionUsedSinceItsKill: a session killed in the main window, then
// used in a `dxh .` one, comes back with its paused work (as discovery shows a killed session
// again once it has news); one killed after its last use there stays killed.
func TestImportScopedBringsBackASessionUsedSinceItsKill(t *testing.T) {
	dir := t.TempDir()
	main, err := Open(filepath.Join(dir, "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	mkTask(t, main, "t_used", "", "killed, used since", false, core.HarnessClaude, "N1", "", t0)
	mkTask(t, main, "t_dead", "", "killed after", false, core.HarnessClaude, "N2", "", t0)
	kill := func(id string, at time.Time) {
		if _, err := main.db.Exec(`UPDATE tasks SET archived = 1, updated_at = ? WHERE id = ?`, at.UnixNano(), id); err != nil {
			t.Fatal(err)
		}
	}
	kill("t_used", t0.Add(time.Hour))
	kill("t_dead", t0.Add(3*time.Hour))

	scPath := filepath.Join(dir, "scoped.db")
	sc, err := Open(scPath)
	if err != nil {
		t.Fatal(err)
	}
	mkTask(t, sc, "t_sc1", "", "", false, core.HarnessClaude, "N1", "", t0.Add(2*time.Hour))
	mkTask(t, sc, "t_sc2", "", "", false, core.HarnessClaude, "N2", "", t0.Add(2*time.Hour))
	if err := sc.SetSetting("interrupted_work", `{"t_sc1":{"reason":"reload","turn":true,"auto_resume":true}}`); err != nil {
		t.Fatal(err)
	}
	sc.Close()
	openCopy(t, scPath)

	got, err := main.ImportScoped(scPath, "proj-1", "files-1", t0.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if got.Merged != 2 || got.Revived != 1 || got.Paused != 1 {
		t.Fatalf("import %+v", got)
	}
	if n := count(t, main, `SELECT archived FROM tasks WHERE id = 't_used'`); n != 0 {
		t.Fatal("a session used since its kill stayed killed")
	}
	if n := count(t, main, `SELECT archived FROM tasks WHERE id = 't_dead'`); n != 1 {
		t.Fatal("a session killed after its last use came back")
	}
	if w := str(t, main, `SELECT value FROM app_settings WHERE key = 'interrupted_work'`); !strings.Contains(w, "t_used") {
		t.Fatalf("paused work %s", w)
	}
}

// TestImportScopedAgainLeavesWorkPickedUpSince: paused work comes over once. Picked back up in
// the main database, it doesn't come back when the scoped files change and the import runs
// again; work paused there since does come over.
func TestImportScopedAgainLeavesWorkPickedUpSince(t *testing.T) {
	dir := t.TempDir()
	main, err := Open(filepath.Join(dir, "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	scPath := filepath.Join(dir, "scoped.db")
	sc, err := Open(scPath)
	if err != nil {
		t.Fatal(err)
	}
	mkTask(t, sc, "t_a", "", "", false, core.HarnessClaude, "N1", "", t0)
	mkTask(t, sc, "t_b", "", "", false, core.HarnessClaude, "N2", "", t0)
	if err := sc.SetSetting("inflight_work", `{"t_a":{"reason":"crash","at":"2026-12-01T09:00:00Z"}}`); err != nil {
		t.Fatal(err)
	}
	sc.Close()
	openCopy(t, scPath)
	if got, err := main.ImportScoped(scPath, "proj-1", "files-1", t0.Add(time.Hour)); err != nil || got.Paused != 1 {
		t.Fatalf("first import %+v, %v", got, err)
	}
	if err := main.SetSetting("inflight_work", `{}`); err != nil { // the server picked it back up
		t.Fatal(err)
	}

	sc, err = Open(scPath) // an older dxh writes to it again, pausing other work
	if err != nil {
		t.Fatal(err)
	}
	if err := sc.SetSetting("inflight_work", `{"t_a":{"reason":"crash","at":"2026-12-01T09:00:00Z"},"t_b":{"reason":"crash","at":"2026-12-02T09:00:00Z"}}`); err != nil {
		t.Fatal(err)
	}
	sc.Close()
	got, err := main.ImportScoped(scPath, "proj-1", "files-2", t0.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	w := str(t, main, `SELECT value FROM app_settings WHERE key = 'inflight_work'`)
	if got.Paused != 1 || strings.Contains(w, "t_a") || !strings.Contains(w, "t_b") {
		t.Fatalf("second import %+v left %s", got, w)
	}
}
