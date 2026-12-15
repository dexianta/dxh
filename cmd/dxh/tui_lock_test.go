package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAcquireTUILockDetectsSecondInstanceAndMetadata(t *testing.T) {
	// Also verifies parent directory creation on first launch.
	db := filepath.Join(t.TempDir(), "nested", "dxh.db")
	release, sole, confirmed, owner := acquireExclusiveTUILock(db)
	if !sole || !confirmed {
		t.Fatalf("first lock should be acquired with confirmed ownership, got sole=%v confirmed=%v", sole, confirmed)
	}
	if owner.PID != os.Getpid() {
		t.Fatalf("expected owner PID %d, got %d", os.Getpid(), owner.PID)
	}

	_, sole2, confirmed2, owner2 := acquireExclusiveTUILock(db)
	if sole2 || confirmed2 {
		t.Fatalf("second lock on the same db must report another instance")
	}
	if owner2.PID != os.Getpid() {
		t.Fatalf("second caller should see holder PID %d, got %d", os.Getpid(), owner2.PID)
	}

	release()
	release3, held3 := acquireTUILock(db)
	if !held3 {
		t.Fatalf("lock should be acquirable after release")
	}
	release3()
}

func TestBuildTmuxAttachPlan(t *testing.T) {
	owner := tuiLockOwner{
		PID:         4242,
		TmuxSocket:  "/tmp/tmux-501/default",
		TmuxSession: "dxh",
		TmuxPane:    "%3",
	}

	// Outside tmux -> attach-session to owner's session.
	gotOutside := buildTmuxAttachPlan(owner, "", "")
	wantOutside := tmuxAttachPlan{
		action: "attach",
		args:   []string{"-S", "/tmp/tmux-501/default", "attach-session", "-t", "dxh"},
	}
	if !reflect.DeepEqual(gotOutside, wantOutside) {
		t.Fatalf("outside tmux plan mismatch:\n got  %+v\n want %+v", gotOutside, wantOutside)
	}

	// Inside same tmux server, different pane -> switch-client directly to pane.
	gotSame := buildTmuxAttachPlan(owner, "/tmp/tmux-501/default", "%9")
	wantSame := tmuxAttachPlan{
		action: "switch",
		args:   []string{"-S", "/tmp/tmux-501/default", "switch-client", "-t", "%3"},
	}
	if !reflect.DeepEqual(gotSame, wantSame) {
		t.Fatalf("same tmux plan mismatch:\n got  %+v\n want %+v", gotSame, wantSame)
	}

	// Inside different tmux server -> refuse to nest.
	gotDiff := buildTmuxAttachPlan(owner, "/tmp/tmux-501/other", "%1")
	if gotDiff.action != "" {
		t.Fatalf("different tmux server must not nest, got %+v", gotDiff)
	}

	// Owner not running in tmux -> no plan.
	gotNoTmux := buildTmuxAttachPlan(tuiLockOwner{PID: 4242}, "", "")
	if gotNoTmux.action != "" {
		t.Fatalf("non-tmux owner should produce empty plan, got %+v", gotNoTmux)
	}
}

func TestFormatAlreadyRunningMessageAndFlags(t *testing.T) {
	msgWithTmux := formatAlreadyRunningMessage("/tmp/dxh.db", tuiLockOwner{PID: 123, TmuxSession: "dxh"})
	if !strings.Contains(msgWithTmux, "pid 123") || !strings.Contains(msgWithTmux, `tmux attach -t dxh`) {
		t.Fatalf("expected PID and tmux attach hint, got:\n%s", msgWithTmux)
	}

	msgNoTmux := formatAlreadyRunningMessage("/tmp/dxh.db", tuiLockOwner{PID: 456})
	if !strings.Contains(msgNoTmux, "pid 456") || !strings.Contains(msgNoTmux, "--db <path>") {
		t.Fatalf("expected PID and --db hint, got:\n%s", msgNoTmux)
	}

	opts, err := parseTUIFlags([]string{"--db", "/tmp/alt.db", "--no-attach"})
	if err != nil {
		t.Fatalf("parseTUIFlags: %v", err)
	}
	if opts.dbPath != "/tmp/alt.db" || !opts.noAttach {
		t.Fatalf("unexpected parsed flags: %+v", opts)
	}
	if _, err := parseTUIFlags([]string{"stray"}); err == nil {
		t.Fatalf("expected error for unexpected positional arg")
	}
}
