package main

import (
	"bytes"
	"io"
	"os"
	"sync/atomic"
)

const (
	seqEnterAltScreen = "\x1b[?1049h"
	seqExitAltScreen  = "\x1b[?1049l"
	seqEraseScreen    = "\x1b[2J"
	seqEraseLine      = "\x1b[2K"
	seqCursorHome     = "\x1b[H"
	seqShowCursor     = "\x1b[?25h"
	seqSyncStart      = "\x1b[?2026h"
	seqSyncEnd        = "\x1b[?2026l"
)

// reloadOutput wraps stdout for Bubble Tea so an in-place /reload or /update
// never drops out of the alternate screen buffer (which flashes the shell
// scrollback underneath) and paints the first post-reload frame atomically.
//
// Embedding *os.File keeps Bubble Tea's term.File / IsTerminal checks working
// unchanged, while Write intercepts only the brief reload handoff windows.
type reloadOutput struct {
	*os.File
	out              io.Writer
	suppressEnterAlt atomic.Bool
	suppressExitAlt  atomic.Bool
	keptAltScreen    atomic.Bool
}

func newReloadOutput(f *os.File, inheritedAltScreen bool) *reloadOutput {
	ro := &reloadOutput{File: f, out: f}
	if inheritedAltScreen {
		ro.suppressEnterAlt.Store(true)
	}
	return ro
}

// KeepAltScreenOnExit tells Write to suppress Bubble Tea's alt-screen exit and
// cursor-show sequences during the imminent reload shutdown.
func (w *reloadOutput) KeepAltScreenOnExit() {
	w.suppressExitAlt.Store(true)
}

// KeptAltScreen reports whether an alt-screen exit sequence was suppressed so
// the re-exec'd process can inherit the live alt-screen buffer.
func (w *reloadOutput) KeptAltScreen() bool {
	return w.keptAltScreen.Load()
}

// RestoreMainScreen exits alt-screen and restores the cursor if we suppressed
// teardown (for example, if syscall.Exec fails).
func (w *reloadOutput) RestoreMainScreen() {
	w.suppressExitAlt.Store(false)
	if w.keptAltScreen.Swap(false) {
		_, _ = io.WriteString(w.out, seqExitAltScreen+seqShowCursor)
	}
}

func (w *reloadOutput) Write(p []byte) (int, error) {
	if !w.suppressEnterAlt.Load() && !w.suppressExitAlt.Load() {
		return w.out.Write(p)
	}

	if w.suppressEnterAlt.Load() {
		cleaned := stripBytes(p, []byte(seqEnterAltScreen), []byte(seqEraseScreen))
		if len(cleaned) == 0 {
			return len(p), nil
		}
		if isReloadFirstFrame(cleaned) {
			w.suppressEnterAlt.Store(false)
			var buf bytes.Buffer
			buf.Grow(len(seqSyncStart) + len(seqEraseScreen) + len(seqCursorHome) + len(cleaned) + len(seqSyncEnd))
			buf.WriteString(seqSyncStart)
			buf.WriteString(seqEraseScreen)
			buf.WriteString(seqCursorHome)
			buf.Write(cleaned)
			buf.WriteString(seqSyncEnd)
			if _, err := w.out.Write(buf.Bytes()); err != nil {
				return 0, err
			}
			return len(p), nil
		}
		if _, err := w.out.Write(cleaned); err != nil {
			return 0, err
		}
		return len(p), nil
	}

	// suppressExitAlt: keep the last rendered alt-screen frame intact across syscall.Exec.
	if bytes.Contains(p, []byte(seqExitAltScreen)) {
		w.keptAltScreen.Store(true)
	}
	cleaned := stripBytes(p, []byte(seqExitAltScreen), []byte(seqShowCursor))
	if bytes.Equal(cleaned, []byte(seqEraseLine)) {
		return len(p), nil
	}
	cleaned = stripBytes(cleaned, []byte(seqEraseLine))
	if len(cleaned) == 0 {
		return len(p), nil
	}
	if _, err := w.out.Write(cleaned); err != nil {
		return 0, err
	}
	return len(p), nil
}

func stripBytes(src []byte, seqs ...[]byte) []byte {
	out := src
	for _, seq := range seqs {
		if bytes.Contains(out, seq) {
			out = bytes.ReplaceAll(out, seq, nil)
		}
	}
	return out
}

func isReloadFirstFrame(p []byte) bool {
	return bytes.Contains(p, []byte("\r\n")) || bytes.HasPrefix(p, []byte(seqCursorHome+"\r"))
}
