package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// scopedFixture is a main database with one session and, next to it, an older `dxh .` window's
// database for the same folder: that session under another name, and a session of its own
// whose rows are only in the write-ahead log, as an older dxh that quit uncleanly leaves it.
// It returns the main path and the scoped one, and closes the log's connection on cleanup
// (leaving it open meanwhile keeps the rows uncheckpointed).
func scopedFixture(t *testing.T) (dbPath, scDB string) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "dxsf") // short: a server may serve this database's socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	dbPath = filepath.Join(dir, "dxh.db")
	main, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if err := main.CreateTaskAndRun(
		core.Task{ID: "t_main", Name: "tllm work", CustomName: true, Cwd: "/w/tllm", ActiveHarness: core.HarnessClaude, ActiveRunID: "r_main", CreatedAt: at, UpdatedAt: at},
		core.Run{ID: "r_main", TaskID: "t_main", Harness: core.HarnessClaude, NativeSessionID: "N-shared", Cwd: "/w/tllm", CreatedAt: at, UpdatedAt: at},
	); err != nil {
		t.Fatal(err)
	}
	main.Close()

	scDB = filepath.Join(dir, "scoped", "tllm-0f94aaf1", "dxh.db")
	sc, err := store.Open(scDB)
	if err != nil {
		t.Fatal(err)
	}
	sc.Close()
	db, err := sql.Open("sqlite", scDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		`PRAGMA wal_autocheckpoint = 0`,
		`INSERT INTO tasks (id, name, custom_name, cwd, active_harness, active_run_id, created_at, updated_at) VALUES ('t_sc', 'folder name', 1, '/w/tllm', 'claude', 'r_sc', 1, 2)`,
		`INSERT INTO runs (id, task_id, harness, native_session_id, cwd, created_at, updated_at) VALUES ('r_sc', 't_sc', 'claude', 'N-shared', '/w/tllm', 1, 2)`,
		`INSERT INTO tasks (id, name, cwd, active_harness, active_run_id, created_at, updated_at) VALUES ('t_only', 'only in the folder', '/w/tllm', 'agy', 'r_only', 3, 4)`,
		`INSERT INTO runs (id, task_id, harness, native_session_id, cwd, created_at, updated_at) VALUES ('r_only', 't_only', 'agy', 'N-only', '/w/tllm', 3, 4)`,
		`INSERT INTO session_meta (session_key, last_seen_at, pinned) VALUES ('agy:N-only', 7, 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if fi, err := os.Stat(scDB + "-wal"); err != nil || fi.Size() == 0 {
		t.Fatalf("the fixture's rows aren't in the write-ahead log (%v)", err)
	}
	return dbPath, scDB
}

// fileSums fingerprints the files in dir, or only those named.
func fileSums(t *testing.T, dir string, only ...string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range entries {
		if !e.Type().IsRegular() || len(only) > 0 && !slices.Contains(only, e.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "%s %x\n", e.Name(), sha256.Sum256(data))
	}
	return b.String()
}

func mainTasks(t *testing.T, dbPath string) map[string]string {
	t.Helper()
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tasks, err := st.ListTasks(true)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, task := range tasks {
		out[task.ID] = task.Name
	}
	return out
}

// TestScopedDBsComeOverAtStart: at start the server brings an older `dxh .` window's database
// into the main one, rows still in its write-ahead log included, after backing the main one up.
// The old database and its log are left as they were (reading it touches only its shared-memory
// index), and the working copy is gone.
func TestScopedDBsComeOverAtStart(t *testing.T) {
	dbPath, scDB := scopedFixture(t)
	scDir := filepath.Dir(scDB)
	data := []string{"dxh.db", "dxh.db-wal"}
	before := fileSums(t, scDir, data...)
	var logs []string
	busy := importScopedDBs(dbPath, true, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) })
	if len(busy) != 0 {
		t.Fatalf("waiting for %v", busy)
	}
	tasks := mainTasks(t, dbPath)
	if tasks["t_main"] != "tllm work" || tasks["t_only"] != "only in the folder" || len(tasks) != 2 {
		t.Fatalf("main sessions after: %v (logged %q)", tasks, logs)
	}
	backups, _ := filepath.Glob(filepath.Join(filepath.Dir(dbPath), "backups", "dxh-*-before-scoped-import.db"))
	if len(backups) != 1 {
		t.Fatalf("backups: %v", backups)
	}
	if leftover, _ := filepath.Glob(filepath.Join(filepath.Dir(dbPath), "backups", ".import-*")); len(leftover) != 0 {
		t.Fatalf("the working copy was left behind: %v", leftover)
	}
	if after := fileSums(t, scDir, data...); after != before {
		t.Fatalf("the old database's files changed:\nbefore %s\nafter  %s", before, after)
	}
	// The next start leaves it alone, and makes no second backup.
	logs = nil
	importScopedDBs(dbPath, true, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) })
	if len(logs) != 0 {
		t.Fatalf("a second start did something: %q", logs)
	}
}

// TestAScopedDBStillOpenWaits: a scoped database an older dxh still has open is left byte for
// byte as it is, with no backup and no mark, and the server names the window's pid. Once that
// window quits, the server's check says so, once.
func TestAScopedDBStillOpenWaits(t *testing.T) {
	dbPath, scDB := scopedFixture(t)
	release, sole, _, _ := acquireOwnerLock(scDB, currentTUILockOwner) // the older dxh, as this process
	if !sole {
		t.Fatal("couldn't take the fixture's lock")
	}
	scDir := filepath.Dir(scDB)
	before := fileSums(t, scDir)
	var logs []string
	busy := importScopedDBs(dbPath, true, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) })
	if len(busy) != 1 || busy[0].pid != os.Getpid() || busy[0].name != "tllm-0f94aaf1" {
		t.Fatalf("waiting for %+v, want the fixture's database held by pid %d", busy, os.Getpid())
	}
	if len(logs) != 1 || !strings.Contains(logs[0], fmt.Sprint(os.Getpid())) {
		t.Fatalf("logged %q, want the holder's pid", logs)
	}
	if after := fileSums(t, scDir); after != before {
		t.Fatalf("the open database's files changed:\nbefore %s\nafter  %s", before, after)
	}
	if tasks := mainTasks(t, dbPath); len(tasks) != 1 {
		t.Fatalf("main sessions after: %v", tasks)
	}
	if b, _ := filepath.Glob(filepath.Join(filepath.Dir(dbPath), "backups", "*")); len(b) != 0 {
		t.Fatalf("backed up with nothing to bring over: %v", b)
	}
	w := &scopedWaiting{busy: busy}
	if _, free := w.check(); free {
		t.Fatal("free while the older dxh holds it")
	}
	release()
	if name, free := w.check(); !free || name != "tllm-0f94aaf1" {
		t.Fatalf("not free after the older dxh quit (%q)", name)
	}
	if _, free := w.check(); free {
		t.Fatal("asked to restart twice")
	}
	if busy := importScopedDBs(dbPath, true, func(string, ...any) {}); len(busy) != 0 {
		t.Fatalf("still waiting after it quit: %v", busy)
	}
	if tasks := mainTasks(t, dbPath); tasks["t_only"] == "" {
		t.Fatalf("not brought over at the next start: %v", tasks)
	}
}

// TestTheServerNoticesAScopedDBFreedWithNoWindow: an older `dxh .` window quits with no window
// attaching after; the server's watch notices by itself, once.
func TestTheServerNoticesAScopedDBFreedWithNoWindow(t *testing.T) {
	_, scDB := scopedFixture(t)
	release, sole, _, _ := acquireOwnerLock(scDB, currentTUILockOwner)
	if !sole {
		t.Fatal("couldn't take the fixture's lock")
	}
	w := &scopedWaiting{busy: []scopedBusy{{name: "tllm-0f94aaf1", db: scDB}}}
	freed := make(chan string, 2)
	quit := make(chan struct{})
	defer close(quit)
	watched := make(chan struct{})
	go func() { w.watch(10*time.Millisecond, quit, func(name string) { freed <- name }); close(watched) }()
	time.Sleep(50 * time.Millisecond)
	select {
	case name := <-freed:
		t.Fatalf("%s free while the older dxh holds it", name)
	default:
	}
	release()
	select {
	case name := <-freed:
		if name != "tllm-0f94aaf1" {
			t.Fatalf("freed %q", name)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("never noticed the older dxh quit")
	}
	<-watched
	if _, free := w.check(); free {
		t.Fatal("asked to restart twice")
	}
	(&scopedWaiting{}).watch(time.Hour, quit, func(string) { t.Fatal("nothing to wait for") }) // returns at once
}

// TestScopedImportWaitsWhenTheBackupFails: no backup, no import; the server carries on.
func TestScopedImportWaitsWhenTheBackupFails(t *testing.T) {
	dbPath, _ := scopedFixture(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(dbPath), "backups"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var logs []string
	importScopedDBs(dbPath, true, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) })
	if tasks := mainTasks(t, dbPath); len(tasks) != 1 {
		t.Fatalf("imported without a backup: %v", tasks)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "next start") {
		t.Fatalf("logged %q", logs)
	}
}

// TestABrokenScopedDBLeavesNoBackups: a scoped database that can't come over is tried at each
// start, and each start's backup of the main database goes again when nothing came over.
func TestABrokenScopedDBLeavesNoBackups(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "dxh.db")
	broken := filepath.Join(dir, "scoped", "junk-00000000", "dxh.db")
	if err := os.MkdirAll(filepath.Dir(broken), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte(strings.Repeat("not a database ", 512)), 0o600); err != nil {
		t.Fatal(err)
	}
	for start := 1; start <= 2; start++ {
		var logs []string
		importScopedDBs(dbPath, true, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) })
		if len(logs) != 1 || !strings.Contains(logs[0], "junk-00000000") || !strings.Contains(logs[0], "next start") {
			t.Fatalf("start %d logged %q", start, logs)
		}
		if b, _ := filepath.Glob(filepath.Join(dir, "backups", "*")); len(b) != 0 {
			t.Fatalf("start %d left %v", start, b)
		}
	}
}

// TestScopedImportNeedsAConfirmedOwner: a server that couldn't confirm it holds the main
// database's lock leaves the scoped databases alone.
func TestScopedImportNeedsAConfirmedOwner(t *testing.T) {
	dbPath, _ := scopedFixture(t)
	var logs []string
	importScopedDBs(dbPath, false, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) })
	if tasks := mainTasks(t, dbPath); len(tasks) != 1 || len(logs) != 1 {
		t.Fatalf("sessions %v, logged %q", tasks, logs)
	}
}

// TestAScopedDBWrittenAgainComesOverAgain: an older dxh (a rollback) that writes to a scoped
// database after it came over has what it added brought over at the next start.
func TestAScopedDBWrittenAgainComesOverAgain(t *testing.T) {
	dbPath, scDB := scopedFixture(t)
	importScopedDBs(dbPath, true, func(string, ...any) {})
	time.Sleep(10 * time.Millisecond) // a later modification time on coarse file systems
	db, err := sql.Open("sqlite", scDB)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO tasks (id, name, cwd, active_harness, active_run_id, created_at, updated_at) VALUES ('t_later', 'written after', '/w/tllm', 'codex', 'r_later', 5, 6)`,
		`INSERT INTO runs (id, task_id, harness, native_session_id, cwd, created_at, updated_at) VALUES ('r_later', 't_later', 'codex', 'N-later', '/w/tllm', 5, 6)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	var logs []string
	importScopedDBs(dbPath, true, func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) })
	tasks := mainTasks(t, dbPath)
	if tasks["t_later"] != "written after" || len(tasks) != 3 {
		t.Fatalf("sessions after it was written again: %v (logged %q)", tasks, logs)
	}
}

// TestOnlyTheDefaultDatabaseTakesScopedOnes: older `dxh .` databases belonged to the default
// database (a --db window never had any), so a server for another one leaves them alone.
func TestOnlyTheDefaultDatabaseTakesScopedOnes(t *testing.T) {
	dbPath, _ := scopedFixture(t)
	t.Setenv("HOME", t.TempDir()) // dbPath is then a --db, not the default database
	out := make(chan error, 1)
	go func() { out <- runSessionServer([]string{"--db", dbPath, "--idle", "0"}, testWriter{t}) }()
	sock := serverSocketPath(dbPath)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := backend.Control(context.Background(), sock, backend.ControlRequest{Command: backend.ControlStatus}, nil); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the server never came up")
		}
	}
	if _, err := backend.Control(context.Background(), sock, backend.ControlRequest{Command: backend.ControlStop}, nil); err != nil {
		t.Fatal(err)
	}
	if err := <-out; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dbPath), "backups")); err == nil {
		t.Fatal("a --db server backed up its database to bring over scoped ones")
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM tasks`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("tasks in the --db database: %d, %v (want only its own)", n, err)
	}
}
