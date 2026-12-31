package tui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/pixel"
)

func TestContrastFor(t *testing.T) {
	for k, want := range map[string]float64{"LC_TERMINAL=iTerm2": iTermContrast, "ITERM_SESSION_ID=w0t0p0": iTermContrast,
		"TERM_PROGRAM=iTerm.app": iTermContrast, "TERM_PROGRAM=ghostty": 0, "KITTY_WINDOW_ID=1": 0, "TERM=xterm-256color": 0} {
		name, val, _ := strings.Cut(k, "=")
		if got := contrastFor(func(s string) string {
			if s == name {
				return val
			}
			return ""
		}); got != want {
			t.Errorf("%s: %v, want %v", k, got, want)
		}
	}
}

// contrasted follows iTerm2: at least mc apart, away from the background, back over it at an end.
func TestContrasted(t *testing.T) {
	const mc = .3
	for _, c := range [][2]rgbF{{{44, 56, 96}, {34, 43, 74}}, {{34, 43, 74}, {44, 56, 96}}, {{250, 250, 240}, {240, 240, 230}}, {{10, 10, 10}, {20, 20, 20}}, {{90, 90, 90}, {90, 90, 90}}} {
		got := contrasted(c[0], c[1], mc)
		if d := got.brightness() - c[1].brightness(); d*d < (mc-.001)*(mc-.001) {
			t.Errorf("%v on %v became %v, only %.3f apart", c[0], c[1], got, d)
		}
	}
	far := rgbF{255, 191, 88}
	if got := contrasted(far, rgbF{44, 56, 96}, mc); got != far {
		t.Errorf("a colour already apart moved to %v", got)
	}
}

// cellShown is a styled cell's six pixels as iTerm2 shows them at minimum contrast mc.
func cellShown(t *testing.T, cell string, ground rgbF, mc float64) (out [6]rgbF) {
	t.Helper()
	at := strings.IndexByte(cell, 'm')
	n := strings.Split(cell[2:at], ";")
	num := func(i int) float64 { v, _ := strconv.Atoi(n[i]); return float64(v) }
	F, B := rgbF{num(2), num(3), num(4)}, ground
	if len(n) == 10 {
		B = rgbF{num(7), num(8), num(9)}
	}
	r := []rune(cell[at+1:])[0]
	var fill [6]float64
	found := false
	for _, g := range sparedGlyphs {
		if g.r == r {
			fill, found = g.fill, true
		}
	}
	for b := uint8(1); b < 0x3f && !found; b++ {
		if sextantRune(b) == r {
			for k := range fill {
				fill[k] = float64(b >> k & 1)
			}
			F, found = contrasted(F, B, mc), true
		}
	}
	if !found {
		t.Fatalf("%q: a glyph nothing knows", cell)
	}
	for k, c := range fill {
		for i := range F {
			out[k][i] = c*F[i] + (1-c)*B[i]
		}
	}
	return out
}

// Under iTerm2's minimum contrast a scene keeps its soft shading, which plain sextants lose.
func TestContrastCellsKeepTheScene(t *testing.T) {
	was := minContrast
	defer func() { minContrast = was }()
	const cols, rows = 289, 89
	m := &Model{width: cols}
	ground := rgbF{0x1a, 0x1a, 0x1a}
	for _, sc := range pixel.Scenes() {
		if pixel.BestLook(sc) != pixel.LookMixed {
			continue
		}
		mo := pixel.Motion{Seed: 7}
		for i := 0; i < 40; i++ {
			mo.Step(sc, true)
		}
		f := mo.FrameHD(sc, cols, rows, m.spaceAnchorFor(2, rows-9), pixel.HDOptions{HalfBlock: true, Fine: true, CropTop: 2, CropBottom: rows - 9})
		var off [2]float64
		for v, mc := range []float64{0, iTermContrast} {
			minContrast = mc
			for y, row := range MixedCells(f, false) {
				for x, c := range row {
					if c == "" {
						continue
					}
					if w := lipgloss.Width(c); w != 1 {
						t.Fatalf("%s: %q is %d columns wide", sc, c, w)
					}
					if r := []rune(c[strings.IndexByte(c, 'm')+1:])[0]; r >= 0x2800 && r < 0x2900 {
						continue
					}
					shown := cellShown(t, c, ground, iTermContrast)
					for k := range shown {
						want := ground
						if o := ((y-f.MinRow)*3+k/2)*f.Image.Stride + ((x-f.MinCol)*2+k%2)*4; f.Image.Pix[o+3] != 0 {
							want = hbPixel{true, f.Image.Pix[o], f.Image.Pix[o+1], f.Image.Pix[o+2]}.rgbF()
						}
						off[v] += shown[k].dist(want)
					}
				}
			}
		}
		t.Logf("%s: off by %.0f, %.0f with plain sextants", sc, off[1], off[0])
		if off[0] > 1e7 && off[1] > off[0]*.6 || off[1] > off[0] { // (few dark things: it's nearly right either way)
			t.Errorf("%s: off by %.0f, plain sextants by %.0f", sc, off[1], off[0])
		}
	}
}
