package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServerLockDetectsASecondOwnerAndMetadata(t *testing.T) {
	// Also verifies parent directory creation on first launch.
	db := filepath.Join(t.TempDir(), "nested", "dxh.db")
	release, sole, confirmed, owner := acquireServerLock(db)
	if !sole || !confirmed {
		t.Fatalf("first lock should be acquired with confirmed ownership, got sole=%v confirmed=%v", sole, confirmed)
	}
	if owner.PID != os.Getpid() || !owner.Server {
		t.Fatalf("expected a server owner with PID %d, got %+v", os.Getpid(), owner)
	}

	_, sole2, confirmed2, owner2 := acquireServerLock(db)
	if sole2 || confirmed2 {
		t.Fatalf("second lock on the same db must report another owner")
	}
	if owner2.PID != os.Getpid() || !owner2.Server {
		t.Fatalf("second caller should see the server holding it (PID %d), got %+v", os.Getpid(), owner2)
	}

	release()
	release3, held3, _, _ := acquireServerLock(db)
	if !held3 {
		t.Fatalf("lock should be acquirable after release")
	}
	release3()
}

func TestFormatAlreadyRunningMessageAndFlags(t *testing.T) {
	msgServer := formatAlreadyRunningMessage("/tmp/dxh.db", tuiLockOwner{PID: 77, Server: true})
	if !strings.Contains(msgServer, "dxh server (pid 77)") {
		t.Fatalf("expected the server's pid, got:\n%s", msgServer)
	}

	msgWithTmux := formatAlreadyRunningMessage("/tmp/dxh.db", tuiLockOwner{PID: 123, TmuxSession: "dxh"})
	if !strings.HasPrefix(msgWithTmux, "An older dxh (pid 123 in tmux session dxh)") || !strings.Contains(msgWithTmux, "/reload") {
		t.Fatalf("expected the older dxh's pid, tmux session and the /reload hint, got:\n%s", msgWithTmux)
	}

	msgNoTmux := formatAlreadyRunningMessage("/tmp/dxh.db", tuiLockOwner{PID: 456})
	if !strings.HasPrefix(msgNoTmux, "An older dxh (pid 456)") {
		t.Fatalf("expected the older dxh's pid, got:\n%s", msgNoTmux)
	}

	// --no-attach is still accepted (it used to stop a second dxh switching to the first one's
	// tmux pane) and does nothing now.
	opts, err := parseTUIFlags([]string{"--db", "/tmp/alt.db", "--no-attach"})
	if err != nil {
		t.Fatalf("parseTUIFlags: %v", err)
	}
	if opts.dbPath != "/tmp/alt.db" {
		t.Fatalf("unexpected parsed flags: %+v", opts)
	}
	if _, err := parseTUIFlags([]string{"stray"}); err == nil {
		t.Fatalf("expected error for unexpected positional arg")
	}
}
