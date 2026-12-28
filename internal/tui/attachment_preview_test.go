package tui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/dexianta/dxh/internal/core"
)

func writeSamplePNG(t *testing.T, dir, name string, w, h int, topCol, botCol color.RGBA) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		c := topCol
		if y >= h/2 {
			c = botCol
		}
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRenderHalfBlockImageColorAndAscii(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 200; x++ {
			if y < 50 {
				img.SetRGBA(x, y, color.RGBA{R: 240, G: 30, B: 40, A: 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{R: 20, G: 200, B: 60, A: 255})
			}
		}
	}

	colorLines := renderHalfBlockImage(img, 30, 8, true)
	if len(colorLines) < 3 || len(colorLines) > 8 {
		t.Fatalf("unexpected color row count: %d", len(colorLines))
	}
	if !strings.Contains(colorLines[0], "▀") || !strings.Contains(colorLines[0], "\x1b[38;2;") {
		t.Fatalf("expected truecolor half-block escapes, got %q", colorLines[0])
	}

	asciiLines := renderHalfBlockImage(img, 30, 8, false)
	if len(asciiLines) != len(colorLines) {
		t.Fatalf("ascii rows %d != color rows %d", len(asciiLines), len(colorLines))
	}
	if strings.Contains(asciiLines[0], "\x1b[") {
		t.Fatalf("ascii fallback must not emit ANSI escapes: %q", asciiLines[0])
	}
}

func TestAttachmentPreviewAutoOpensTogglesSwitchesAndClears(t *testing.T) {
	f := newHQTestFixture(t)
	m := f.m
	m.activeTaskID = f.rootID
	m.mode = modeChat
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})

	dir := t.TempDir()
	img1 := writeSamplePNG(t, dir, "microset-pipelines.png", 320, 160,
		color.RGBA{R: 250, G: 250, B: 252, A: 255}, color.RGBA{R: 230, G: 235, B: 245, A: 255})
	img2 := writeSamplePNG(t, dir, "dark-tui.png", 240, 120,
		color.RGBA{R: 18, G: 22, B: 30, A: 255}, color.RGBA{R: 50, G: 140, B: 240, A: 255})

	// Paste first image -> auto-opens inline preview card while keeping composer editable.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(img1), Paste: true})
	if len(m.attachments) != 1 || !m.attachPreviewOpen() {
		t.Fatalf("expected 1 attachment with auto-open preview, atts=%d open=%v", len(m.attachments), m.attachPreview.open)
	}
	view := m.View()
	assertLayoutFits(t, "attach preview 120x34", view, 120, 34)
	plain := stripANSI(view)
	if !strings.Contains(plain, "microset-pipelines.png") || !strings.Contains(plain, "320×160") || !strings.Contains(plain, "1/1") {
		t.Fatalf("expected filename, dimensions, and 1/1 in preview card:\n%s", plain)
	}
	if m.attachPreview.lineY < 0 || m.attachPreview.boxTopY < 0 {
		t.Fatalf("expected valid hitboxes: lineY=%d boxTopY=%d", m.attachPreview.lineY, m.attachPreview.boxTopY)
	}

	// Typing still goes straight into the composer while preview is visible.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("check this")})
	if string(m.inputRunes) != "check this" {
		t.Fatalf("composer lost keystrokes while preview open: %q", string(m.inputRunes))
	}

	// Paste second image -> jumps preview to 2/2; Alt+[ switches back to 1/2.
	m.addChatAttachments([]core.Attachment{{Path: img2, Name: "dark-tui.png", MimeType: "image/png", Size: 1200}})
	if m.attachPreview.idx != 1 {
		t.Fatalf("expected newly added image selected (idx=1), got %d", m.attachPreview.idx)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("["), Alt: true})
	if m.attachPreview.idx != 0 {
		t.Fatalf("Alt+[ should switch to image 0, got %d", m.attachPreview.idx)
	}

	// Click [✕] in preview header removes only the previewed image (leaves dark-tui.png).
	m.View()
	m.Update(tea.MouseMsg{X: m.attachPreview.remX, Y: m.attachPreview.headY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if len(m.attachments) != 1 || m.attachments[0].Name != "dark-tui.png" {
		t.Fatalf("expected [✕] to remove only first image, remaining=%+v", m.attachments)
	}

	// Esc dismisses preview card without leaving Chat.
	m.View()
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat || m.attachPreviewOpen() {
		t.Fatalf("Esc should hide preview card and stay in modeChat, mode=%v open=%v", m.mode, m.attachPreview.open)
	}

	// Alt+I toggles preview back open; clicking attachment line hides it again.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i"), Alt: true})
	if !m.attachPreviewOpen() {
		t.Fatal("Alt+I should re-open preview card")
	}
	m.View()
	m.Update(tea.MouseMsg{X: 5, Y: m.attachPreview.lineY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if m.attachPreviewOpen() {
		t.Fatal("clicking attachment line should collapse preview card")
	}

	// Layout fits on narrow 76x24 and short 80x16 terminals too.
	m.attachPreview.open = true
	for _, sz := range [][2]int{{76, 24}, {80, 16}, {140, 36}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		assertLayoutFits(t, "attach preview responsive", m.View(), sz[0], sz[1])
	}

	// Ctrl+X clears remaining attachment and closes preview.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	if len(m.attachments) != 0 || m.attachPreviewOpen() {
		t.Fatalf("Ctrl+X should clear attachments and preview: atts=%d open=%v", len(m.attachments), m.attachPreview.open)
	}
}

func TestAttachmentPreviewHandlesUnsupportedAndNoColor(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.Ascii)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })

	bad := filepath.Join(t.TempDir(), "photo.webp")
	if err := os.WriteFile(bad, []byte("not-a-png"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, msg := decodeAndRenderImagePreview(bad, 30, 8, false)
	if !strings.Contains(msg, "Alt+O") {
		t.Fatalf("expected graceful Alt+O fallback for unsupported format, got %q", msg)
	}
}
