package main

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/tui"
)

func TestReloadOutputKeepsAltScreenAcrossExec(t *testing.T) {
	var buf bytes.Buffer
	out := &reloadOutput{out: &buf}

	// Normal writes pass straight through.
	if _, err := out.Write([]byte("hello world")); err != nil {
		t.Fatalf("normal write failed: %v", err)
	}
	if buf.String() != "hello world" {
		t.Fatalf("expected pass-through, got %q", buf.String())
	}
	buf.Reset()

	// Shutdown for reload keeps alt-screen & hides cursor, while still disabling mouse/paste/focus.
	out.KeepAltScreenOnExit()
	shutdownSeqs := []string{
		seqEraseLine,
		"\r",
		"\x1b[?2004l",
		seqShowCursor,
		"\x1b[?1003l",
		"\x1b[?1006l",
		"\x1b[?1004l",
		seqExitAltScreen,
		seqShowCursor,
	}
	for _, s := range shutdownSeqs {
		if _, err := out.Write([]byte(s)); err != nil {
			t.Fatalf("shutdown write %q failed: %v", s, err)
		}
	}
	got := buf.String()
	for _, forbidden := range []string{seqExitAltScreen, seqShowCursor, seqEraseLine} {
		if strings.Contains(got, forbidden) {
			t.Fatalf("expected %q to be stripped on reload exit, got %q", forbidden, got)
		}
	}
	for _, kept := range []string{"\x1b[?2004l", "\x1b[?1003l", "\x1b[?1006l", "\x1b[?1004l"} {
		if !strings.Contains(got, kept) {
			t.Fatalf("expected %q to pass through on reload exit, got %q", kept, got)
		}
	}
	if !out.KeptAltScreen() {
		t.Fatalf("expected KeptAltScreen() == true")
	}

	// Fallback restore (e.g. exec error) exits alt-screen & restores cursor exactly once.
	buf.Reset()
	out.RestoreMainScreen()
	if buf.String() != seqExitAltScreen+seqWrapOn+seqShowCursor {
		t.Fatalf("expected restore to emit exit-alt+wrap-on+show-cursor, got %q", buf.String())
	}
	buf.Reset()
	out.RestoreMainScreen()
	if buf.Len() != 0 {
		t.Fatalf("expected second RestoreMainScreen to be a no-op, got %q", buf.String())
	}
}

func TestReloadOutputInheritedAltScreenWrapsFirstFrameAtomically(t *testing.T) {
	var buf bytes.Buffer
	out := &reloadOutput{out: &buf}
	out.suppressEnterAlt.Store(true)

	// Bubble Tea startup sequence on inherited alt-screen.
	startupSeqs := []string{
		"\x1b[?25l",
		seqEnterAltScreen,
		seqEraseScreen,
		seqCursorHome,
		"\x1b[?25l",
		"\x1b[?2004h",
		"\x1b[?1003h",
		"\x1b[?1006h",
		"\x1b[?1004h",
	}
	for _, s := range startupSeqs {
		if _, err := out.Write([]byte(s)); err != nil {
			t.Fatalf("startup write %q failed: %v", s, err)
		}
	}
	beforeFrame := buf.String()
	if strings.Contains(beforeFrame, seqEnterAltScreen) || strings.Contains(beforeFrame, seqEraseScreen) {
		t.Fatalf("expected enter-alt and premature erase-screen to be stripped before first frame, got %q", beforeFrame)
	}
	if !strings.Contains(beforeFrame, "\x1b[?1003h") {
		t.Fatalf("expected mouse tracking enable to pass through, got %q", beforeFrame)
	}

	// First rendered frame should clear + paint inside a single synchronized update block.
	buf.Reset()
	frame1 := seqCursorHome + "\rrow1\r\nrow2"
	if _, err := out.Write([]byte(frame1)); err != nil {
		t.Fatalf("first frame write failed: %v", err)
	}
	wantFrame1 := seqSyncStart + seqEraseScreen + seqCursorHome + frame1 + seqSyncEnd
	if buf.String() != wantFrame1 {
		t.Fatalf("unexpected first frame output:\n got: %q\nwant: %q", buf.String(), wantFrame1)
	}

	// Subsequent frames pass through untouched (no sync wrapper overhead).
	buf.Reset()
	frame2 := seqCursorHome + "row1\r\nrow2-updated"
	if _, err := out.Write([]byte(frame2)); err != nil {
		t.Fatalf("second frame write failed: %v", err)
	}
	if buf.String() != frame2 {
		t.Fatalf("expected subsequent frames to pass straight through, got %q", buf.String())
	}
}

func TestEnvWithReloadAltSetsAndClearsAltScreenFlag(t *testing.T) {
	base := []string{"PATH=/usr/bin", tui.EnvReloadAltScreen + "=1"}
	withAlt := envWithReloadAlt(base, "task-1", "↻ Reloaded", true)
	found := 0
	for _, kv := range withAlt {
		if kv == tui.EnvReloadAltScreen+"=1" {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("expected exactly one %s=1, got %v", tui.EnvReloadAltScreen, withAlt)
	}

	withoutAlt := envWithReloadAlt(base, "task-1", "↻ Reloaded", false)
	for _, kv := range withoutAlt {
		if strings.HasPrefix(kv, tui.EnvReloadAltScreen+"=") {
			t.Fatalf("expected %s to be stripped when keepAltScreen=false, got %v", tui.EnvReloadAltScreen, withoutAlt)
		}
	}
}

func TestReloadOutputWrapsLinesOnlyOutsideItsOwnScreen(t *testing.T) {
	var buf bytes.Buffer
	out := &reloadOutput{out: &buf}
	step := func(in, want string) {
		t.Helper()
		buf.Reset()
		if n, err := io.WriteString(out, in); err != nil || n != len(in) {
			t.Fatalf("write %q = %d, %v", in, n, err)
		}
		if buf.String() != want {
			t.Fatalf("write %q sent %q, want %q", in, buf.String(), want)
		}
	}
	step(seqEnterAltScreen, seqEnterAltScreen+seqWrapOff)
	step("a frame", "a frame")
	step(seqExitAltScreen, seqExitAltScreen+seqWrapOn)

	// A reload keeps the screen, so the next dxh, whatever its version, starts from plain wrapping.
	out.KeepAltScreenOnExit()
	step(seqExitAltScreen, seqWrapOn)
	next := &reloadOutput{out: &buf}
	next.suppressEnterAlt.Store(true)
	out = next
	step(seqEnterAltScreen, seqWrapOff)
}

func TestReloadOutputKittyFrameStaging(t *testing.T) {
	var buf bytes.Buffer
	out := &reloadOutput{out: &buf}

	out.StageKittyFrame([]byte("PRE_KITTY"), nil)
	if _, err := out.Write([]byte("FRAME_BODY")); err != nil {
		t.Fatalf("write with staged kitty frame: %v", err)
	}
	want := "PRE_KITTY" + seqSyncStart + "FRAME_BODY" + seqSyncEnd
	if buf.String() != want {
		t.Fatalf("got %q want %q", buf.String(), want)
	}

	// Subsequent write has no staged frame and passes straight through.
	buf.Reset()
	if _, err := out.Write([]byte("PLAIN")); err != nil {
		t.Fatalf("plain write: %v", err)
	}
	if buf.String() != "PLAIN" {
		t.Fatalf("expected plain pass-through, got %q", buf.String())
	}

	// FlushKittyCleanup emits pending delete commands directly.
	buf.Reset()
	out.StageKittyFrame(nil, []byte("DEL_KITTY"))
	out.FlushKittyCleanup()
	if buf.String() != "DEL_KITTY" {
		t.Fatalf("expected DEL_KITTY, got %q", buf.String())
	}
}
