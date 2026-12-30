package main

import (
	"bytes"
	"io"
	"os"
	"sync"
	"sync/atomic"
)

const (
	seqEnterAltScreen = "\x1b[?1049h"
	seqExitAltScreen  = "\x1b[?1049l"
	seqEraseScreen    = "\x1b[2J"
	seqEraseLine      = "\x1b[2K"
	seqCursorHome     = "\x1b[H"
	seqShowCursor     = "\x1b[?25h"
	seqWrapOff        = "\x1b[?7l"
	seqWrapOn         = "\x1b[?7h"
	seqSyncStart      = "\x1b[?2026h"
	seqSyncEnd        = "\x1b[?2026l"
)

// reloadOutput wraps stdout for Bubble Tea so an in-place /reload or /update
// never drops out of the alternate screen buffer (which flashes the shell
// scrollback underneath) and paints the first post-reload frame atomically.
//
// Embedding *os.File keeps Bubble Tea's term.File / IsTerminal checks working
// unchanged, while Write intercepts only the brief reload handoff windows.
//
// It also turns line wrapping off for as long as dxh has the screen. Terminals disagree on
// how wide some symbols are (U+2630 is one cell here, two in tmux 3.8). A full row holding
// one would wrap and scroll the screen on every frame; without wrapping it is cut instead.
type reloadOutput struct {
	*os.File
	out              io.Writer
	suppressEnterAlt atomic.Bool
	suppressExitAlt  atomic.Bool
	keptAltScreen    atomic.Bool

	kittyMu   sync.Mutex
	kittyPre  []byte
	kittyPost []byte
}

// StageKittyFrame queues Kitty graphics upload (pre) and stale-image cleanup (post)
// to be emitted atomically around the next Bubble Tea frame write.
func (w *reloadOutput) StageKittyFrame(pre, post []byte) {
	w.kittyMu.Lock()
	if len(pre) > 0 {
		w.kittyPre = append(w.kittyPre[:0], pre...)
	}
	if len(post) > 0 {
		w.kittyPost = append(w.kittyPost, post...)
	}
	w.kittyMu.Unlock()
}

func (w *reloadOutput) takeKittyFrame() (pre, post []byte) {
	w.kittyMu.Lock()
	pre, post = w.kittyPre, w.kittyPost
	w.kittyPre, w.kittyPost = nil, nil
	w.kittyMu.Unlock()
	return pre, post
}

// FlushKittyCleanup immediately flushes any pending Kitty image deletion commands
// (called during TUI shutdown before leaving the alternate screen).
func (w *reloadOutput) FlushKittyCleanup() {
	_, post := w.takeKittyFrame()
	if len(post) > 0 {
		_, _ = w.out.Write(post)
	}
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
		_, _ = io.WriteString(w.out, seqExitAltScreen+seqWrapOn+seqShowCursor)
	}
}

// WriteString keeps io.WriteString, which Bubble Tea sends its screen switches with, from
// going straight to the embedded file.
func (w *reloadOutput) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *reloadOutput) Write(p []byte) (int, error) {
	if !w.suppressEnterAlt.Load() && !w.suppressExitAlt.Load() {
		out := swapBytes(p, seqEnterAltScreen, seqEnterAltScreen+seqWrapOff)
		out = swapBytes(out, seqExitAltScreen, seqExitAltScreen+seqWrapOn)
		pre, post := w.takeKittyFrame()
		if len(pre) > 0 || len(post) > 0 {
			var buf bytes.Buffer
			buf.Grow(len(pre) + len(seqSyncStart) + len(out) + len(seqSyncEnd) + len(post))
			buf.Write(pre)
			buf.WriteString(seqSyncStart)
			buf.Write(out)
			buf.WriteString(seqSyncEnd)
			buf.Write(post)
			if _, err := w.out.Write(buf.Bytes()); err != nil {
				return 0, err
			}
			return len(p), nil
		}
		if _, err := w.out.Write(out); err != nil {
			return 0, err
		}
		return len(p), nil
	}

	if w.suppressEnterAlt.Load() {
		cleaned := stripBytes(swapBytes(p, seqEnterAltScreen, seqWrapOff), []byte(seqEraseScreen))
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
	cleaned := stripBytes(swapBytes(p, seqExitAltScreen, seqWrapOn), []byte(seqShowCursor))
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

func swapBytes(src []byte, old, new string) []byte {
	if !bytes.Contains(src, []byte(old)) {
		return src
	}
	return bytes.ReplaceAll(src, []byte(old), []byte(new))
}

func isReloadFirstFrame(p []byte) bool {
	return bytes.Contains(p, []byte("\r\n")) || bytes.HasPrefix(p, []byte(seqCursorHome+"\r"))
}
