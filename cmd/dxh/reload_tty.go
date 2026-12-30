package main

import (
	"bytes"
	"io"
	"os"
	"sync"
	"sync/atomic"

	"github.com/dexianta/dxh/internal/tui"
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
// It also owns the Kitty HD graphics image lifecycle: Model.View() stages each
// encoded image by ID, and Write() inspects the outgoing Bubble Tea bytes to
// upload ONLY the image ID that actually reached the screen (dropping skipped
// View() frames) and retires a replaced image ID one flush later so tmux's
// immediate passthrough forwarding can never delete an image that is still
// visible inside a ?2026 synchronized update.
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

	kittyMu         sync.Mutex
	kittyStaged     map[uint32][]byte // encoded upload payloads keyed by imageID
	kittyStageOrder []uint32          // insertion order for bounded pruning
	kittyOnScreen   uint32            // imageID currently displayed on screen (0 = none)
	kittyRetire     []uint32          // replaced IDs safe to delete on the next flush
	kittyInTmux     bool
	kittyWantClear  bool
}

func newReloadOutput(f *os.File, inheritedAltScreen bool) *reloadOutput {
	ro := &reloadOutput{File: f, out: f}
	if inheritedAltScreen {
		ro.suppressEnterAlt.Store(true)
	}
	return ro
}

// StageKittyImage registers an encoded Kitty virtual-image upload for imageID.
// The upload is emitted only when a Bubble Tea flush actually writes U+10EEEE cells
// referencing imageID; skipped View() frames are discarded cleanly without uploading.
func (w *reloadOutput) StageKittyImage(imageID uint32, upload []byte, inTmux bool) {
	if imageID == 0 || len(upload) == 0 {
		return
	}
	w.kittyMu.Lock()
	defer w.kittyMu.Unlock()
	w.kittyInTmux = inTmux
	w.kittyWantClear = false
	if w.kittyStaged == nil {
		w.kittyStaged = make(map[uint32][]byte, 4)
	}
	if _, exists := w.kittyStaged[imageID]; !exists {
		w.kittyStageOrder = append(w.kittyStageOrder, imageID)
	}
	w.kittyStaged[imageID] = append([]byte(nil), upload...)
	// Bound staged backlog when many View() calls happen before Bubble Tea flushes.
	const maxStaged = 8
	for len(w.kittyStageOrder) > maxStaged {
		old := w.kittyStageOrder[0]
		w.kittyStageOrder = w.kittyStageOrder[1:]
		if old != imageID {
			delete(w.kittyStaged, old)
		}
	}
}

// ClearKittyImages marks the active Kitty HD image to be retired once the next frame
// clears the placeholder cells off screen (or immediately on FlushKittyCleanup).
func (w *reloadOutput) ClearKittyImages(inTmux bool) {
	w.kittyMu.Lock()
	w.kittyInTmux = inTmux
	w.kittyWantClear = true
	clear(w.kittyStaged)
	w.kittyStageOrder = w.kittyStageOrder[:0]
	w.kittyMu.Unlock()
}

// prepareKittyForFrame inspects an outgoing Bubble Tea write and returns the Kitty
// pre-flush bytes (deletes for already-off-screen retired IDs + upload for the ID
// actually referenced by frameBytes) and whether the write needs ?2026 sync wrapping.
func (w *reloadOutput) prepareKittyForFrame(frameBytes []byte) (pre []byte, needSync bool) {
	frameID := tui.ExtractKittyPlaceholderID(frameBytes)

	w.kittyMu.Lock()
	defer w.kittyMu.Unlock()

	if frameID == 0 && !w.kittyWantClear && len(w.kittyRetire) == 0 {
		return nil, false
	}

	var buf bytes.Buffer
	// 1. Delete IDs that were ALREADY replaced by a previous flush (guaranteed off-screen).
	if len(w.kittyRetire) > 0 {
		for _, id := range w.kittyRetire {
			if id != 0 && id != frameID && id != w.kittyOnScreen {
				buf.Write(tui.EncodeKittyDelete(id, w.kittyInTmux))
			}
		}
		w.kittyRetire = w.kittyRetire[:0]
	}

	// 2. If this flush displays a Kitty placeholder image, upload it if staged and
	//    defer retirement of the previous on-screen image until the NEXT flush.
	if frameID != 0 {
		if up, ok := w.kittyStaged[frameID]; ok {
			buf.Write(up)
			delete(w.kittyStaged, frameID)
			needSync = true
			// Drop older staged frames skipped by Bubble Tea's 16ms flush coalescing;
			// keep any newer ID staged concurrently by a racing View() call.
			kept := w.kittyStageOrder[:0]
			seenFrame := false
			for _, id := range w.kittyStageOrder {
				if id == frameID {
					seenFrame = true
					continue
				}
				if !seenFrame {
					delete(w.kittyStaged, id)
					continue
				}
				kept = append(kept, id)
			}
			w.kittyStageOrder = kept
		}
		if w.kittyOnScreen != 0 && w.kittyOnScreen != frameID {
			w.kittyRetire = append(w.kittyRetire, w.kittyOnScreen)
			needSync = true
		}
		w.kittyOnScreen = frameID
		w.kittyWantClear = false
		return buf.Bytes(), needSync
	}

	// 3. No placeholder cells in this flush and ClearKittyImages was requested:
	//    queue the previously visible image for deletion on the next flush (or shutdown).
	if w.kittyWantClear {
		if w.kittyOnScreen != 0 {
			w.kittyRetire = append(w.kittyRetire, w.kittyOnScreen)
			w.kittyOnScreen = 0
			needSync = true
		}
		w.kittyWantClear = false
	}
	return buf.Bytes(), needSync
}

// FlushKittyCleanup immediately frees every Kitty image ID owned by this process
// (called on TUI exit or before /reload exec).
func (w *reloadOutput) FlushKittyCleanup() {
	w.kittyMu.Lock()
	var buf bytes.Buffer
	seen := make(map[uint32]bool, len(w.kittyRetire)+1)
	if w.kittyOnScreen != 0 {
		seen[w.kittyOnScreen] = true
		buf.Write(tui.EncodeKittyDelete(w.kittyOnScreen, w.kittyInTmux))
		w.kittyOnScreen = 0
	}
	for _, id := range w.kittyRetire {
		if id != 0 && !seen[id] {
			seen[id] = true
			buf.Write(tui.EncodeKittyDelete(id, w.kittyInTmux))
		}
	}
	w.kittyRetire = nil
	clear(w.kittyStaged)
	w.kittyStageOrder = nil
	w.kittyWantClear = false
	w.kittyMu.Unlock()

	if buf.Len() > 0 {
		_, _ = w.out.Write(buf.Bytes())
	}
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
		pre, needSync := w.prepareKittyForFrame(out)
		if len(pre) > 0 || needSync {
			var buf bytes.Buffer
			buf.Grow(len(pre) + len(seqSyncStart) + len(out) + len(seqSyncEnd))
			buf.Write(pre)
			if needSync {
				buf.WriteString(seqSyncStart)
				buf.Write(out)
				buf.WriteString(seqSyncEnd)
			} else {
				buf.Write(out)
			}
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
			pre, _ := w.prepareKittyForFrame(cleaned)
			var buf bytes.Buffer
			buf.Grow(len(pre) + len(seqSyncStart) + len(seqEraseScreen) + len(seqCursorHome) + len(cleaned) + len(seqSyncEnd))
			buf.Write(pre)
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
