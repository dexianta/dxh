package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/backend"
)

// TestEachDatabaseHasItsOwnServerFiles: dxh.db keeps server.sock and server.log; any other
// database in the same folder gets its own, so two never share a server.
func TestEachDatabaseHasItsOwnServerFiles(t *testing.T) {
	dir := "/Users/demo/.dxh"
	if got := serverSocketPath(filepath.Join(dir, "dxh.db")); got != filepath.Join(dir, "server.sock") {
		t.Fatalf("default socket = %s", got)
	}
	if got := serverLogPath(filepath.Join(dir, "dxh.db")); got != filepath.Join(dir, "server.log") {
		t.Fatalf("default log = %s", got)
	}
	a, b := serverSocketPath(filepath.Join(dir, "a.db")), serverSocketPath(filepath.Join(dir, "b.db"))
	if a == b || a == filepath.Join(dir, "server.sock") || filepath.Dir(a) != dir {
		t.Fatalf("sockets for a.db and b.db: %s, %s", a, b)
	}
	if la := serverLogPath(filepath.Join(dir, "a.db")); la == serverLogPath(filepath.Join(dir, "b.db")) || !strings.HasSuffix(la, ".log") {
		t.Fatalf("logs for a.db and b.db share %s", la)
	}
	long := serverSocketPath(filepath.Join(dir, strings.Repeat("x", 200)+".db"))
	if n := len(filepath.Base(long)); n > len("server-12345678.sock") {
		t.Fatalf("socket name grows with the database name: %s", long)
	}
}

// TestAWindowForAnotherDatabaseIsRefused: a server refuses a window that names another database,
// even one in its own folder, and takes one that names its own or none (a window before 0.3.1).
func TestAWindowForAnotherDatabaseIsRefused(t *testing.T) {
	sock, db, _ := runTestServer(t)
	other := filepath.Join(filepath.Dir(db), "other.db")
	_, _, err := backend.Dial(context.Background(), sock, backend.Hello{DxhVersion: "test", DB: other})
	var refused *backend.RefusedError
	if !errors.As(err, &refused) || !strings.Contains(err.Error(), "other.db") {
		t.Fatalf("a window for other.db: %v", err)
	}
	for _, want := range []string{db, ""} {
		c, _, err := backend.Dial(context.Background(), sock, backend.Hello{DxhVersion: "test", DB: want})
		if err != nil {
			t.Fatalf("a window for %q: %v", want, err)
		}
		_ = c.Close()
	}
}

// TestServerLogMakesItsFolder: a --db in a folder that doesn't exist yet still gets a server
// log (and so a server) instead of failing to open it.
func TestServerLogMakesItsFolder(t *testing.T) {
	db := filepath.Join(t.TempDir(), "new", "deeper", "work.db")
	f, path, err := openServerLog(db)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := os.Stat(path); err != nil || filepath.Dir(path) != filepath.Dir(db) {
		t.Fatalf("log at %s: %v", path, err)
	}
}
