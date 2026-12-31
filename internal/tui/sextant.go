package tui

import (
	"os"
	"strings"
	"unicode/utf8"

	"github.com/dexianta/dxh/internal/pixel"
)

// Mixed pixel scenes (pixel.LookMixed): solid 2×3 blocks for things, "sextants", U+1FB00 on,
// and braille dots for the weather in the cells the things leave empty.

// sextantTerminal reports whether the terminal draws sextants itself, so they meet without gaps
// whatever the font. Others may show a missing-glyph box: they get plain braille scenes.
func sextantTerminal(env func(string) string) bool {
	if env("LC_TERMINAL") == "iTerm2" || env("ITERM_SESSION_ID") != "" || env("KITTY_WINDOW_ID") != "" ||
		env("GHOSTTY_RESOURCES_DIR") != "" || env("WEZTERM_PANE") != "" {
		return true
	}
	switch env("TERM_PROGRAM") {
	case "iTerm.app", "ghostty", "WezTerm", "kitty":
		return true
	}
	term := env("TERM")
	for _, t := range []string{"kitty", "ghostty", "foot", "alacritty", "wezterm"} {
		if strings.Contains(term, t) {
			return true
		}
	}
	return false
}

// HasSextants is whether this terminal does.
var HasSextants = sextantTerminal(os.Getenv)

// sextantRune is the glyph whose lit blocks are bits: left to right, then down, lowest first.
func sextantRune(bits uint8) rune {
	switch bits {
	case 0:
		return ' '
	case 0x15:
		return '▌'
	case 0x2a:
		return '▐'
	case 0x3f:
		return '█'
	}
	r := 0x1FB00 + rune(bits) - 1
	if bits > 0x15 {
		r--
	}
	if bits > 0x2a {
		r--
	}
	return r
}

// BlockCells converts a frame of blocks into styled cells: 2×3 with dots, or half-blocks.
func BlockCells(f *pixel.HDFrame, lightTheme bool) [][]string {
	if f != nil && f.Fine {
		return MixedCells(f, lightTheme)
	}
	return HalfBlockCellsThemed(f, lightTheme)
}

// MixedCells converts a mixed frame into a [rows][cols] grid of styled cells.
func MixedCells(f *pixel.HDFrame, lightTheme bool) [][]string {
	if f == nil || f.FullCols <= 0 || f.FullRows <= 0 {
		return nil
	}
	grid := make([]string, f.FullRows*f.FullCols)
	cells := make([][]string, f.FullRows)
	for r := range cells {
		cells[r] = grid[r*f.FullCols : (r+1)*f.FullCols]
	}
	if f.Empty() {
		return cells
	}
	var buf [64]byte
	for r := 0; r < f.BoxRows; r++ {
		for c := 0; c < f.BoxCols; c++ {
			i := r*f.BoxCols + c
			if !f.CellLit[i] {
				continue
			}
			var px [6]hbPixel
			bits := uint8(0)
			for k := range px {
				if o := (r*3+k/2)*f.Image.Stride + (c*2+k%2)*4; f.Image.Pix[o+3] != 0 {
					px[k] = hbPixel{true, f.Image.Pix[o], f.Image.Pix[o+1], f.Image.Pix[o+2]}
					bits |= 1 << k
				}
			}
			at := &cells[f.MinRow+r][f.MinCol+c]
			if bits != 0 && minContrast > 0 {
				*at = contrastCell(buf[:0], px, bits, lightTheme)
			} else if bits != 0 {
				*at = sextantCell(buf[:0], px, bits)
			} else if f.Dots != nil && f.Dots[i].Bits != 0 {
				d := f.Dots[i]
				b := appendRGBParams(buf[:0], "\x1b[38;2;", d.R, d.G, d.B)
				b = utf8.AppendRune(append(b, 'm'), 0x2800+rune(d.Bits))
				*at = string(append(b, "\x1b[0m"...))
			}
		}
	}
	return cells
}

// sextantCell draws six pixels in one glyph. A full cell has two colours at most, the pair that
// suits its pixels best; one with holes has one, as the terminal's background shows through.
func sextantCell(buf []byte, px [6]hbPixel, bits uint8) string {
	dist := func(a, b hbPixel) int {
		x, y, z := int(a.r)-int(b.r), int(a.g)-int(b.g), int(a.b)-int(b.b)
		return 3*x*x + 6*y*y + z*z
	}
	first, same := -1, true
	for k, p := range px {
		if p.on {
			if first < 0 {
				first = k
			}
			same = same && p == px[first]
		}
	}
	fg, bg := px[first], px[first]
	if !same {
		best := 1 << 40
		for i := range px {
			for j := i; j < 6; j++ {
				if !px[i].on || !px[j].on || bits != 0x3f && i != j {
					continue
				}
				e := 0
				for _, p := range px {
					if p.on {
						e += min(dist(p, px[i]), dist(p, px[j]))
					}
				}
				if e < best {
					best, fg, bg = e, px[i], px[j]
				}
			}
		}
	}
	lit := bits
	if fg != bg {
		lit = 0
		for k, p := range px {
			if dist(p, fg) <= dist(p, bg) {
				lit |= 1 << k
			}
		}
	}
	buf = appendRGBParams(buf, "\x1b[38;2;", fg.r, fg.g, fg.b)
	if fg != bg {
		buf = appendRGBParams(buf, ";48;2;", bg.r, bg.g, bg.b)
	}
	buf = utf8.AppendRune(append(buf, 'm'), sextantRune(lit))
	return string(append(buf, "\x1b[0m"...))
}
