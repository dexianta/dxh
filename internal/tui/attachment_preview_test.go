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

func TestAttachmentChipsClickOpensNativePreviewWithoutInlineBox(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	origOpen := openLink
	var opened []string
	openLink = func(u string) (string, error) {
		opened = append(opened, u)
		return filepath.Base(u), nil
	}
	t.Cleanup(func() { openLink = origOpen })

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

	// Paste first image -> renders compact clickable chip above composer, NO inline half-block card below composer.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(img1), Paste: true})
	if len(m.attachments) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(m.attachments))
	}
	view := m.View()
	assertLayoutFits(t, "attach chip 120x34", view, 120, 34)
	plain := stripANSI(view)
	if !strings.Contains(plain, "📎 microset-pipelines.png (320×160") {
		t.Fatalf("expected filename and dimensions in attachment bar:\n%s", plain)
	}
	if strings.Contains(plain, "▀") || strings.Contains(plain, "[Hide]") || m.belowCardShown != "" {
		t.Fatalf("must not render inline half-block card below composer (belowCardShown=%q):\n%s", m.belowCardShown, plain)
	}
	if m.attachPreview.lineY < 0 || len(m.attachPreview.chips) != 1 {
		t.Fatalf("expected valid chip hitbox, lineY=%d chips=%+v", m.attachPreview.lineY, m.attachPreview.chips)
	}

	// Clicking the paperclip chip pops up the native full-res preview via openLink.
	chip := m.attachPreview.chips[0]
	wantFirst := "file://" + m.attachments[0].Path
	m.Update(tea.MouseMsg{X: chip.x0 + 1, Y: m.attachPreview.lineY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if len(opened) != 1 || opened[0] != wantFirst {
		t.Fatalf("clicking chip should open %q natively, opened=%v", wantFirst, opened)
	}

	// Paste a second image -> both chips appear side-by-side and each opens its own file.
	m.addChatAttachments([]core.Attachment{{Path: img2, Name: "dark-tui.png", MimeType: "image/png", Size: 1200}})
	_ = m.View()
	if len(m.attachPreview.chips) != 2 {
		t.Fatalf("expected 2 clickable chips, got %+v", m.attachPreview.chips)
	}
	c2 := m.attachPreview.chips[1]
	m.Update(tea.MouseMsg{X: c2.x0 + 1, Y: m.attachPreview.lineY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if len(opened) != 2 || !strings.HasSuffix(opened[1], "dark-tui.png") {
		t.Fatalf("clicking second chip should open dark-tui.png natively, opened=%v", opened)
	}

	// Alt+O also pops up the latest image preview.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("o"), Alt: true})
	if len(opened) != 3 || !strings.HasSuffix(opened[2], "dark-tui.png") {
		t.Fatalf("Alt+O should open latest image natively, opened=%v", opened)
	}

	// Clicking [×] on the first chip removes ONLY microset-pipelines.png.
	_ = m.View()
	c1 := m.attachPreview.chips[0]
	m.Update(tea.MouseMsg{X: c1.remX0, Y: m.attachPreview.lineY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if len(m.attachments) != 1 || m.attachments[0].Name != "dark-tui.png" {
		t.Fatalf("clicking [×] on chip 1 should remove only first image, remaining=%+v", m.attachments)
	}

	// Layout fits cleanly across narrow/short/wide sizes.
	for _, sz := range [][2]int{{76, 24}, {80, 16}, {140, 36}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		assertLayoutFits(t, "attach chip responsive", m.View(), sz[0], sz[1])
	}

	// Ctrl+X clears remaining attachment.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	if len(m.attachments) != 0 {
		t.Fatalf("Ctrl+X should clear attachments, got %d", len(m.attachments))
	}
}
