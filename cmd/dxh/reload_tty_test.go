package main

import (
	"bytes"
	"fmt"
	"image"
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

func TestReloadOutputKittyLifecycleNoFlickerAndNoRaces(t *testing.T) {
	var buf bytes.Buffer
	out := &reloadOutput{out: &buf}
	ring := tui.NewKittyImageRingWithBase(0x123400)
	img := image.NewNRGBA(image.Rect(0, 0, 9, 17))

	stageView := func() (uint32, []byte) {
		id := ring.NextID()
		up, err := tui.EncodeKittyVirtualImage(img, id, 1, 1, tui.KittyFormatPalettedPNG, true)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		out.StageKittyImage(id, up, true)
		frame := []byte("row0\r\n" + tui.KittyPlaceholderCell(id, 0, 0) + "\r\n")
		return id, frame
	}

	// 1. Skipped View() calls between 16ms Bubble Tea flushes must NEVER delete the currently
	//    visible on-screen image before ?2026h, and skipped IDs must never be uploaded.
	var onScreen uint32
	for i := 0; i < 16; i++ {
		id, frame := stageView()
		var skippedID uint32
		if i%3 == 1 {
			skippedID = id
			id, frame = stageView() // Bubble Tea coalesces and flushes only the newer frame
		}
		buf.Reset()
		if _, err := out.Write(frame); err != nil {
			t.Fatalf("write %d: %v", i, err)
		}
		s := buf.String()
		syncIdx := strings.Index(s, seqSyncStart)
		if syncIdx < 0 {
			t.Fatalf("write %d: expected ?2026h sync wrapper", i)
		}
		pre := s[:syncIdx]
		if onScreen != 0 && strings.Contains(pre, fmt.Sprintf("a=d,d=I,i=%d,", onScreen)) {
			t.Fatalf("write %d: deleted currently visible image %d before ?2026h swap!", i, onScreen)
		}
		if skippedID != 0 && strings.Contains(pre, fmt.Sprintf("i=%d,", skippedID)) {
			t.Fatalf("write %d: uploaded skipped frame id %d", i, skippedID)
		}
		if !strings.Contains(pre, fmt.Sprintf("i=%d,", id)) {
			t.Fatalf("write %d: did not upload displayed frame id %d", i, id)
		}
		onScreen = id
	}

	// 2. Out-of-order race: View() stages N+1 before Bubble Tea flushes N -> Write(N) still uploads N!
	idN, frameN := stageView()
	idN1, frameN1 := stageView()
	buf.Reset()
	if _, err := out.Write(frameN); err != nil {
		t.Fatalf("write N: %v", err)
	}
	if !strings.Contains(buf.String(), fmt.Sprintf("i=%d,", idN)) {
		t.Fatalf("expected Write(N) to upload idN=%d even after idN+1 was staged", idN)
	}
	buf.Reset()
	if _, err := out.Write(frameN1); err != nil {
		t.Fatalf("write N+1: %v", err)
	}
	if !strings.Contains(buf.String(), fmt.Sprintf("i=%d,", idN1)) {
		t.Fatalf("expected Write(N+1) to still have idN+1=%d staged", idN1)
	}

	// 3. Composer-only diff (no placeholders, no ClearKittyImages) keeps the visible image untouched.
	buf.Reset()
	if _, err := out.Write([]byte("composer keystroke")); err != nil {
		t.Fatalf("composer write: %v", err)
	}
	if strings.Contains(buf.String(), fmt.Sprintf("a=d,d=I,i=%d,", idN1)) {
		t.Fatalf("composer diff must not delete visible image %d", idN1)
	}

	// 4. ClearKittyImages followed immediately by a new upload before flush must NEVER delete the new ID.
	out.ClearKittyImages(true)
	idFresh, frameFresh := stageView()
	buf.Reset()
	if _, err := out.Write(frameFresh); err != nil {
		t.Fatalf("fresh write: %v", err)
	}
	if strings.Contains(buf.String(), fmt.Sprintf("a=d,d=I,i=%d,", idFresh)) {
		t.Fatalf("must not delete freshly uploaded image %d", idFresh)
	}
	if !strings.Contains(buf.String(), fmt.Sprintf("i=%d,", idFresh)) {
		t.Fatalf("expected fresh image %d uploaded", idFresh)
	}

	// 5. First frame after /reload (suppressEnterAlt=true) uploads its staged Kitty image too.
	reloadBuf := &bytes.Buffer{}
	reloadOut := &reloadOutput{out: reloadBuf}
	reloadOut.suppressEnterAlt.Store(true)
	idRel := ring.NextID()
	upRel, _ := tui.EncodeKittyVirtualImage(img, idRel, 1, 1, tui.KittyFormatPalettedPNG, true)
	reloadOut.StageKittyImage(idRel, upRel, true)
	frameRel := []byte(seqCursorHome + "\r" + tui.KittyPlaceholderCell(idRel, 0, 0) + "\r\n")
	if _, err := reloadOut.Write(frameRel); err != nil {
		t.Fatalf("reload first frame write: %v", err)
	}
	rs := reloadBuf.String()
	if !strings.Contains(rs, fmt.Sprintf("i=%d,", idRel)) || !strings.Contains(rs, seqSyncStart) {
		t.Fatalf("expected reload first frame to upload Kitty image %d before sync frame", idRel)
	}

	// 6. FlushKittyCleanup deletes only owned IDs (never d=a/d=A).
	buf.Reset()
	out.FlushKittyCleanup()
	clean := buf.String()
	if !strings.Contains(clean, fmt.Sprintf("a=d,d=I,i=%d,q=2", idFresh)) {
		t.Fatalf("expected FlushKittyCleanup to delete on-screen id %d, got %q", idFresh, clean)
	}
	if strings.Contains(clean, "d=a") || strings.Contains(clean, "d=A") {
		t.Fatalf("FlushKittyCleanup must never emit d=a/d=A: %q", clean)
	}
}
