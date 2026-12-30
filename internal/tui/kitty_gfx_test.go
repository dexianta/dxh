package tui

import (
	"image"
	"image/color"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi/kitty"

	"github.com/dexianta/dxh/internal/pixel"
)

func TestDetectKittyGraphicsAndTmuxClients(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	// iTerm2 3.7.11 inside tmux -> supported + inTmux.
	c := DetectKittyGraphics(env(map[string]string{
		"TMUX":                "/tmp/tmux-501/default,123,0",
		"TERM_PROGRAM":        "tmux",
		"LC_TERMINAL":         "iTerm2",
		"LC_TERMINAL_VERSION": "3.7.11",
	}))
	if !c.Supported || !c.InTmux || c.Terminal != "iTerm2" {
		t.Fatalf("expected iTerm2 3.7.11 inside tmux supported, got %+v", c)
	}

	// Older iTerm2 3.5.9 -> Braille fallback.
	cOld := DetectKittyGraphics(env(map[string]string{
		"LC_TERMINAL":         "iTerm2",
		"LC_TERMINAL_VERSION": "3.5.9",
	}))
	if cOld.Supported {
		t.Fatalf("expected iTerm2 3.5.9 unsupported, got %+v", cOld)
	}

	// Ghostty & Kitty supported; Apple Terminal unsupported.
	if !DetectKittyGraphics(env(map[string]string{"GHOSTTY_RESOURCES_DIR": "/Applications/Ghostty.app"})).Supported {
		t.Fatalf("expected Ghostty supported")
	}
	if !DetectKittyGraphics(env(map[string]string{"KITTY_WINDOW_ID": "1"})).Supported {
		t.Fatalf("expected Kitty supported")
	}
	if DetectKittyGraphics(env(map[string]string{"TERM_PROGRAM": "Apple_Terminal"})).Supported {
		t.Fatalf("expected Apple Terminal unsupported")
	}

	// Multi-client tmux: all supported -> HD; mixed with non-Kitty client -> Braille fallback.
	base := KittyCaps{InTmux: true}
	if got := ApplyTmuxClientTermTypes(base, "iTerm2 3.7.11\nxterm-ghostty\n"); !got.Supported {
		t.Fatalf("expected all-Kitty tmux clients supported, got %+v", got)
	}
	if got := ApplyTmuxClientTermTypes(base, "iTerm2 3.7.11\nxterm-256color\n"); got.Supported {
		t.Fatalf("expected mixed tmux clients to fall back to Braille, got %+v", got)
	}
}

func TestKittyImageRingDelayedDeleteAndIsolation(t *testing.T) {
	ring := NewKittyImageRingWithBase(0x234500)

	// Frame 1: upload slot 0, nothing retired yet.
	id1, ret1 := ring.Next()
	if id1 != 0x234500 || ret1 != 0 {
		t.Fatalf("frame 1: got id=%#x retire=%#x", id1, ret1)
	}
	// Frame 2: upload slot 1, slot 0 MUST NOT be retired yet (still on screen during tmux ?2026 swap).
	id2, ret2 := ring.Next()
	if id2 != 0x234501 || ret2 != 0 {
		t.Fatalf("frame 2: got id=%#x retire=%#x (must not delete prev frame)", id2, ret2)
	}
	// Frame 3: upload slot 2, now slot 0 (2 frames old) is retired? Wait: slot 0 is retired on frame 3!
	// Slot 2 is idx=2 -> retireIdx=(2+1)%3 = 0 -> retires id1 (from 2 frames ago), keeping id2 alive!
	id3, ret3 := ring.Next()
	if id3 != 0x234502 || ret3 != id1 {
		t.Fatalf("frame 3: got id=%#x retire=%#x want retire=%#x", id3, ret3, id1)
	}
	// DeleteAll emits targeted d=I,i=<id>,q=2 for live slots only, never d=a/d=A.
	del := string(ring.DeleteAll(true))
	if !strings.Contains(del, "a=d,d=I,i=") || strings.Contains(del, "d=a") || strings.Contains(del, "d=A") {
		t.Fatalf("unexpected DeleteAll payload: %q", del)
	}
	if !strings.Contains(del, "\x1bPtmux;") {
		t.Fatalf("expected tmux DCS passthrough in DeleteAll")
	}
	if ring.HasLive() {
		t.Fatalf("expected no live slots after DeleteAll")
	}
}

func TestKittyVirtualEncodingAndPlaceholderWidth(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 16; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 16), G: uint8(y * 8), B: 200, A: 255})
		}
	}

	// Direct zlib RGBA encoding.
	raw, err := EncodeKittyVirtualImage(img, 0x123456, 2, 2, KittyFormatZlibRGBA, false)
	if err != nil {
		t.Fatalf("EncodeKittyVirtualImage zlib: %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, "\x1b_Ga=t,t=d,f=32,o=z,s=16,v=32,i=1193046,q=2,m=") {
		t.Fatalf("missing expected transmit header in %q", s[:min(120, len(s))])
	}
	if !strings.Contains(s, "\x1b_Ga=p,U=1,i=1193046,c=2,r=2,q=2;\x1b\\") {
		t.Fatalf("missing expected U=1 virtual placement command")
	}

	// Tmux passthrough wraps every APC chunk individually.
	tmRaw, err := EncodeKittyVirtualImage(img, 0x123456, 2, 2, KittyFormatPNG, true)
	if err != nil {
		t.Fatalf("EncodeKittyVirtualImage png+tmux: %v", err)
	}
	ts := string(tmRaw)
	if !strings.Contains(ts, "\x1bPtmux;") || !strings.Contains(ts, "f=100") || !strings.Contains(ts, "a=p,U=1") {
		t.Fatalf("unexpected tmux PNG payload: %q", ts[:min(160, len(ts))])
	}

	// Placeholder cells must use raw 24-bit 38;2 SGR, measure 1 cell wide, and survive mergeSGRRuns.
	cellA := KittyPlaceholderCell(0x123456, 3, 7)
	cellB := KittyPlaceholderCell(0x123456, 3, 8)
	if !strings.HasPrefix(cellA, "\x1b[38;2;18;52;86m") {
		t.Fatalf("expected raw 24-bit SGR prefix, got %q", cellA)
	}
	if !strings.ContainsRune(cellA, kitty.Placeholder) {
		t.Fatalf("missing U+10EEEE placeholder rune in %q", cellA)
	}
	if w := lipgloss.Width(cellA); w != 1 {
		t.Fatalf("expected placeholder cell width 1, got %d", w)
	}
	merged := mergeSGRRuns(cellA + cellB)
	if strings.Count(merged, "\x1b[38;2;18;52;86m") != 1 {
		t.Fatalf("expected mergeSGRRuns to merge adjacent placeholder SGR runs, got %q", merged)
	}
	if w := lipgloss.Width(merged); w != 2 {
		t.Fatalf("expected merged 2-cell width 2, got %d", w)
	}
}

type stubKittyStager struct {
	preCount  int
	postCount int
	lastPre   []byte
	lastPost  []byte
}

func (s *stubKittyStager) StageKittyFrame(pre, post []byte) {
	if len(pre) > 0 {
		s.preCount++
		s.lastPre = append([]byte(nil), pre...)
	}
	if len(post) > 0 {
		s.postCount++
		s.lastPost = append([]byte(nil), post...)
	}
}

func TestPixelHDCommandTogglePersistenceAndStaging(t *testing.T) {
	m, _ := newPixelTestModel(t)
	stager := &stubKittyStager{}
	m.SetKittyStager(stager, KittyCaps{Supported: true, InTmux: true, Terminal: "iTerm2", CellPxW: 18, CellPxH: 34, CellAspect: 34.0 / 18.0})
	m.kittyRing = NewKittyImageRingWithBase(0x405060)
	m.width, m.height = 120, 36
	m.pixelArtOff = false
	m.pixelScene = pixel.SceneHole

	// Default auto mode on supported Kitty terminal renders HD placeholders + stages upload.
	viewHD := m.View()
	if !strings.ContainsRune(viewHD, kitty.Placeholder) {
		t.Fatalf("expected U+10EEEE placeholders in HD View()")
	}
	if stager.preCount != 1 || !strings.Contains(string(stager.lastPre), "a=p,U=1") {
		t.Fatalf("expected staged Kitty virtual upload, got preCount=%d", stager.preCount)
	}

	// Still frame hits cache (no redundant upload), until FocusMsg forces re-upload (tmux passthrough recovery).
	_ = m.View()
	if stager.preCount != 1 {
		t.Fatalf("expected cached HD frame not to re-upload, got preCount=%d", stager.preCount)
	}
	m.Update(tea.FocusMsg{})
	_ = m.View()
	if stager.preCount != 2 {
		t.Fatalf("expected FocusMsg to re-upload Kitty image for tmux visibility recovery, got preCount=%d", stager.preCount)
	}

	// /pixel braille switches cleanly to Braille, persists, and schedules targeted Kitty delete.
	m.setPixelCommand("braille")
	if m.pixelHDActive() {
		t.Fatalf("expected /pixel braille to disable HD mode")
	}
	if stager.postCount == 0 || !strings.Contains(string(stager.lastPost), "a=d,d=I,i=") {
		t.Fatalf("expected targeted Kitty delete when switching to braille")
	}
	if again := NewModel(m.mgr); again.pixelRenderMode != "braille" {
		t.Fatalf("expected braille mode persisted, got %q", again.pixelRenderMode)
	}
	viewBraille := m.View()
	if strings.ContainsRune(viewBraille, kitty.Placeholder) {
		t.Fatalf("expected no Kitty placeholders in braille View()")
	}

	// /pixel hd re-enables HD and persists.
	m.setPixelCommand("hd")
	if !m.pixelHDActive() {
		t.Fatalf("expected /pixel hd to re-enable HD mode")
	}
	if again := NewModel(m.mgr); again.pixelRenderMode != "hd" {
		t.Fatalf("expected hd mode persisted, got %q", again.pixelRenderMode)
	}
}
