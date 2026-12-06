package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenKeepsDataPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".dxh")
	// An existing install with the old, world-readable permissions.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "dxh.db")
	if err := os.WriteFile(dbPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := st.SetSetting("remote_identity:local", `{"client_secret":"x"}`); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	defer st.Close()

	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Fatalf("data dir perms = %o, want 700", fi.Mode().Perm())
	}
	for _, f := range []string{dbPath, dbPath + "-wal"} {
		fi, err := os.Stat(f)
		if err != nil {
			continue // WAL may not exist yet on some platforms
		}
		if fi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s perms = %o, want no group/other access", filepath.Base(f), fi.Mode().Perm())
		}
	}
}

func TestOpenDoesNotTouchForeignParentDirs(t *testing.T) {
	shared := t.TempDir()
	if err := os.Chmod(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := Open(filepath.Join(shared, "custom.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	st.Close()
	if fi, _ := os.Stat(shared); fi.Mode().Perm() != 0o755 {
		t.Fatalf("a non-.dxh parent dir must keep its perms, got %o", fi.Mode().Perm())
	}
}
