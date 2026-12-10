package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/pixel"
)

// duelModel opens /pixel duel on a w×h terminal.
func duelModel(t *testing.T, scene pixel.Scene, w, h int) *Model {
	t.Helper()
	m, task := newPixelTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	snap, _ := m.mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "pixel", string(scene))
	if m.pixelScene != scene {
		t.Fatalf("expected %s, got %s", scene, m.pixelScene)
	}
	m.toast = ""
	return m
}

// The duel's fighters stand on the bottom edge of the open area (on the row just above the
// HUD's) at every width, and its note sits above them, never on their rows, right-aligned at
// the HUD's right edge; nothing is drawn in the HUD's row.
func TestPixelDuelNoteSitsAboveTheFighters(t *testing.T) {
	skipPixelInShort(t)
	for _, sz := range []struct{ w, h int }{{160, 40}, {184, 44}, {240, 50}} {
		m := duelModel(t, pixel.SceneDuel, sz.w, sz.h)
		shown := 0
		for step := 0; step < 400; step++ {
			switch {
			case step%120 < 12:
				m.insertInputRune('a')
			case step%120 == 40:
				m.triggerPixelSendEvent()
			}
			m.stepPixelMotion()
			if step%4 != 0 {
				continue
			}
			view := strings.Split(stripANSI(m.View()), "\n")
			bottom := m.chatProseEndY
			an := m.spaceAnchorFor(2, bottom)
			ceil, ok := m.pix.NoteCeiling(pixel.SceneDuel, m.width, m.height, an)
			if !ok {
				t.Fatal("the duel should report how high its figures reach")
			}
			ceilRow := int(ceil) / 4
			gutter := timelineLeftGutter(m.width)
			openL := gutter + 2 + min(94, m.width-gutter-6) + 3
			braille := func(row int) int {
				n := 0
				for x, r := range []rune(view[row]) {
					if x >= openL && isBrailleRune(r) {
						n++
					}
				}
				return n
			}
			if braille(bottom-1) == 0 {
				t.Fatalf("%dx%d step %d: the fighters should stand on the row above the HUD's", sz.w, sz.h, step)
			}
			for x, r := range []rune(view[bottom]) {
				if x >= openL && isBrailleRune(r) {
					t.Fatalf("%dx%d step %d: art in the HUD's row at column %d: %q", sz.w, sz.h, step, x, view[bottom])
				}
			}
			if m.pixelNoteEndY >= 0 {
				shown++
				if m.pixelNoteEndY >= ceilRow-1 {
					t.Fatalf("%dx%d step %d: the note (rows %d–%d) runs into the fighters' rows (from %d)", sz.w, sz.h, step, m.pixelNoteTopY, m.pixelNoteEndY, ceilRow)
				}
				if m.pixelNoteEndY != ceilRow-2 {
					t.Fatalf("%dx%d step %d: the note should end a row of air above the fighters, at %d, not %d", sz.w, sz.h, step, ceilRow-2, m.pixelNoteEndY)
				}
				right := 0
				for y := m.pixelNoteTopY; y <= m.pixelNoteEndY; y++ {
					right = max(right, len([]rune(strings.TrimRight(view[y], " "))))
				}
				if !pixelShown(m) || right != m.pixelStripEndX+1 {
					t.Fatalf("%dx%d step %d: the note should be right-aligned at the HUD's edge (%d), ends at %d", sz.w, sz.h, step, m.pixelStripEndX+1, right)
				}
			}
		}
		t.Logf("%dx%d: the note showed in %d of 100 frames", sz.w, sz.h, shown)
		if shown == 0 {
			t.Fatalf("%dx%d: the duel's note never showed", sz.w, sz.h)
		}
	}
}

// Every other scene's note sits exactly where it always has: its last row just above the HUD.
func TestPixelOtherScenesKeepTheirNoteAboveTheHUD(t *testing.T) {
	skipPixelInShort(t)
	for _, scene := range []pixel.Scene{pixel.SceneHole, pixel.SceneRain, pixel.SceneDNA} {
		for _, sz := range []struct{ w, h int }{{160, 40}, {184, 44}, {240, 50}} {
			m := duelModel(t, scene, sz.w, sz.h)
			if _, ok := m.pix.NoteCeiling(scene, m.width, m.height, m.spaceAnchorFor(2, m.chatProseEndY)); ok {
				t.Fatalf("%s should report no ceiling", scene)
			}
			m.View()
			if m.pixelNoteEndY < 0 {
				t.Fatalf("%s %dx%d: expected its opening note", scene, sz.w, sz.h)
			}
			if m.pixelNoteEndY != m.pixelStripTopY-1 {
				t.Fatalf("%s %dx%d: the note should end just above the HUD (row %d), ends at %d", scene, sz.w, sz.h, m.pixelStripTopY-1, m.pixelNoteEndY)
			}
		}
	}
}
