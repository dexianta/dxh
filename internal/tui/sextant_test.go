package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/pixel"
)

func TestSextantRunes(t *testing.T) {
	seen := map[rune]bool{}
	for b := 0; b < 64; b++ {
		r := sextantRune(uint8(b))
		if seen[r] {
			t.Fatalf("bits %06b share a glyph with another pattern: %U", b, r)
		}
		seen[r] = true
		if w := lipgloss.Width(string(r)); w != 1 {
			t.Fatalf("%U is %d columns wide", r, w)
		}
	}
	// The block's corners: the first glyph is its top left, the last all but that.
	for b, want := range map[uint8]rune{1: 0x1FB00, 0x3e: 0x1FB3B, 0x14: 0x1FB13, 0x16: 0x1FB14, 0x29: 0x1FB27, 0x2b: 0x1FB28} {
		if got := sextantRune(b); got != want {
			t.Fatalf("bits %06b: %U, want %U", b, got, want)
		}
	}
}

func TestSextantCellColours(t *testing.T) {
	red, blue := hbPixel{true, 200, 0, 0}, hbPixel{true, 0, 0, 200}
	if got := sextantCell(nil, [6]hbPixel{red, red, red, blue, blue, blue}, 0x3f); got != "\x1b[38;2;200;0;0;48;2;0;0;200m"+string(sextantRune(7))+"\x1b[0m" {
		t.Fatalf("two colours: %q", got)
	}
	// With a hole the background must show, so there's one colour and none behind it.
	if got := sextantCell(nil, [6]hbPixel{red, red, red, blue, {}, {}}, 0x0f); strings.Contains(got, "48;2") || !strings.Contains(got, string(sextantRune(0x0f))) {
		t.Fatalf("a cell with holes: %q", got)
	}
}

// A mixed scene has both marks, every cell one column wide, and only inside the chat's rows.
func TestMixedScenes(t *testing.T) {
	const cols, rows = 289, 89
	m := &Model{width: cols}
	for _, sc := range pixel.Scenes() {
		if pixel.BestLook(sc) != pixel.LookMixed {
			continue
		}
		mo := pixel.Motion{Seed: 7}
		for i := 0; i < 40; i++ {
			mo.Step(sc, true)
		}
		f := mo.FrameHD(sc, cols, rows, m.spaceAnchorFor(2, rows-9), pixel.HDOptions{HalfBlock: true, Fine: true, CropTop: 2, CropBottom: rows - 9})
		dots, blocks := 0, 0
		for y, row := range MixedCells(f, false) {
			for x, c := range row {
				if c == "" {
					continue
				}
				if y < 2 || y > rows-9 {
					t.Fatalf("%s: drawn outside the chat at %d,%d", sc, x, y)
				}
				if w := lipgloss.Width(c); w != 1 {
					t.Fatalf("%s: %q is %d columns wide", sc, c, w)
				}
				if r := []rune(c[strings.IndexByte(c, 'm')+1:])[0]; r >= 0x2800 && r < 0x2900 {
					dots++
				} else {
					blocks++
				}
			}
		}
		if dots < 20 || blocks < 50 {
			t.Fatalf("%s: %d dots and %d blocks, want both", sc, dots, blocks)
		}
	}
}

func TestSextantTerminal(t *testing.T) {
	for _, c := range []struct {
		k, v string
		want bool
	}{{"LC_TERMINAL", "iTerm2", true}, {"TERM", "xterm-kitty", true}, {"TERM_PROGRAM", "Apple_Terminal", false}, {"TERM", "tmux-256color", false}} {
		if got := sextantTerminal(func(k string) string {
			if k == c.k {
				return c.v
			}
			return ""
		}); got != c.want {
			t.Fatalf("%s=%s: %v", c.k, c.v, got)
		}
	}
}
