package tui

import (
	"math"
	"os"
	"unicode/utf8"
)

// iTerm2's Minimum Contrast setting moves a glyph's colour away from its background when the two
// are close. It spares the classic blocks (halves, quarters, eighths) and means to spare sextants
// too, but does not: a mixed scene's soft shading turns into hard light and dark patches. The
// setting can't be asked for, so in iTerm2 each cell takes the glyph and colours that look most
// like its pixels once the contrast has been forced, a sextant only where it comes out unharmed.

// iTermContrast is the minimum contrast to draw for: a common setting, about a third of the slider.
const iTermContrast = 0.3

// contrastFor is the minimum contrast this terminal may force on sextants; 0 is none.
func contrastFor(env func(string) string) float64 {
	if env("LC_TERMINAL") == "iTerm2" || env("ITERM_SESSION_ID") != "" || env("TERM_PROGRAM") == "iTerm.app" {
		return iTermContrast
	}
	return 0
}

var minContrast = contrastFor(os.Getenv)

type rgbF [3]float64

func (p hbPixel) rgbF() rgbF { return rgbF{float64(p.r), float64(p.g), float64(p.b)} }

func (c rgbF) pixel() hbPixel {
	return hbPixel{true, uint8(c[0] + .5), uint8(c[1] + .5), uint8(c[2] + .5)}
}

// brightness is iTerm2's own measure, 0 to 1.
func (c rgbF) brightness() float64 { return (.30*c[0] + .59*c[1] + .11*c[2]) / 255 }

func (c rgbF) dist(o rgbF) float64 {
	x, y, z := c[0]-o[0], c[1]-o[1], c[2]-o[2]
	return 3*x*x + 6*y*y + z*z
}

// contrasted is the colour iTerm2 shows for f on b at minimum contrast mc.
func contrasted(f, b rgbF, mc float64) rgbF {
	m, o := f.brightness(), b.brightness()
	need := mc - math.Abs(m-o)
	if need <= 0 {
		return f
	}
	t := m + need
	if m < o {
		if t = m - need; t < 0 && min(o+mc, 1)-o > o {
			t = o + mc
		}
	} else if t > 1 && o-max(o-mc, 0) > 1-o {
		t = o - mc
	}
	t = min(max(t, 0), 1)
	end := rgbF{}
	if m < t {
		end = rgbF{255, 255, 255}
	}
	if span := end.brightness() - m; span != 0 {
		p := min(1, max(0, (t-m)/span))
		for i := range f {
			f[i] += p * (end[i] - f[i])
		}
	}
	return f
}

// sparedGlyph is a block iTerm2 leaves alone, and how much of each sixth of the cell it fills.
type sparedGlyph struct {
	r    rune
	fill [6]float64
}

var sparedGlyphs = func() (gs []sparedGlyph) {
	add := func(r rune, rects ...[4]float64) { // x0, y0, x1, y1
		g := sparedGlyph{r: r}
		for k := range g.fill {
			x, y := float64(k%2)/2, float64(k/2)/3
			for _, q := range rects {
				g.fill[k] += 6 * max(0, min(q[2], x+.5)-max(q[0], x)) * max(0, min(q[3], y+1./3)-max(q[1], y))
			}
		}
		gs = append(gs, g)
	}
	add('█', [4]float64{0, 0, 1, 1})
	add('▌', [4]float64{0, 0, .5, 1})
	add('▐', [4]float64{.5, 0, 1, 1})
	add('▀', [4]float64{0, 0, 1, .5})
	for n := 1; n < 8; n++ {
		add('▀'+rune(n), [4]float64{0, 1 - float64(n)/8, 1, 1})
	}
	nw, ne, sw, se := [4]float64{0, 0, .5, .5}, [4]float64{.5, 0, 1, .5}, [4]float64{0, .5, .5, 1}, [4]float64{.5, .5, 1, 1}
	add('▖', sw)
	add('▗', se)
	add('▘', nw)
	add('▝', ne)
	add('▙', nw, sw, se)
	add('▚', nw, se)
	add('▛', nw, ne, sw)
	add('▜', nw, ne, se)
	add('▞', ne, sw)
	add('▟', ne, sw, se)
	return gs
}()

type cellKey struct {
	px    [6]hbPixel
	light bool
}

// contrastCells remembers solved cells: a scene's things hardly change from frame to frame.
var contrastCells = map[cellKey]string{}

// contrastCell draws six pixels so that they survive minContrast.
func contrastCell(buf []byte, px [6]hbPixel, bits uint8, light bool) string {
	key := cellKey{px, light}
	if s, ok := contrastCells[key]; ok {
		return s
	}
	r, fg, bg := fitContrast(px, bits, light, minContrast)
	buf = appendRGBParams(buf, "\x1b[38;2;", fg.r, fg.g, fg.b)
	if bg.on {
		buf = appendRGBParams(buf, ";48;2;", bg.r, bg.g, bg.b)
	}
	s := string(append(utf8.AppendRune(append(buf, 'm'), r), "\x1b[0m"...))
	if len(contrastCells) >= 1<<14 {
		clear(contrastCells)
	}
	contrastCells[key] = s
	return s
}

// fitContrast picks the glyph and colours for a cell. One with holes keeps the terminal's own
// background, so bg is off.
func fitContrast(px [6]hbPixel, bits uint8, light bool, mc float64) (r rune, fg, bg hbPixel) {
	const (
		slip  = 6    // the cost of a line changing weight, against one just moving a little
		mud   = 12   // the cost of a mix of colours that aren't neighbours, orange with blue
		close = 1200 // how far apart neighbours are
	)
	ground := rgbF{0x1a, 0x1a, 0x1a}
	if light {
		ground = rgbF{0xfa, 0xf8, 0xf2}
	}
	full := bits == 0x3f
	var p [6]rgbF
	var own []rgbF
	for k := range px {
		p[k] = ground
		if px[k].on {
			p[k] = px[k].rgbF()
			seen := false
			for _, c := range own {
				seen = seen || c == p[k]
			}
			if !seen {
				own = append(own, p[k])
			}
		}
	}
	if full && len(own) == 1 {
		return '█', px[0], hbPixel{}
	}
	mixed := func(c rgbF) float64 {
		m := math.Inf(1)
		for _, o := range own {
			m = min(m, c.dist(o))
		}
		return mud * max(0, m-close)
	}
	best := math.Inf(1)
	try := func(g rune, fill *[6]float64, F, B rgbF, forced bool) {
		S := F
		if forced {
			S = contrasted(F, B, mc)
		}
		e := 0.0
		for k, c := range fill {
			e += c*p[k].dist(S) + (1-c)*p[k].dist(B)
		}
		if e >= best {
			return
		}
		if full {
			var col [2]rgbF
			var row [3]rgbF
			for k, c := range fill {
				for i := range S {
					d := c*S[i] + (1-c)*B[i] - p[k][i]
					col[k%2][i] += d / 3
					row[k/2][i] += d / 2
				}
			}
			var z rgbF
			e += slip * min(3*(col[0].dist(z)+col[1].dist(z)), 2*(row[0].dist(z)+row[1].dist(z)+row[2].dist(z)))
		}
		area := 0.0
		for _, c := range fill {
			area += c
		}
		e += area * mixed(S)
		if full {
			e += (6 - area) * mixed(B)
		}
		if e < best-1e-6 {
			best, r, fg, bg = e, g, F.pixel(), hbPixel{}
			if full && g != '█' {
				bg = B.pixel()
			}
		}
	}
	// means are the best two colours for a shape.
	means := func(fill *[6]float64) (F, B rgbF) {
		area := 0.0
		for k, c := range fill {
			area += c
			for i := range F {
				F[i] += c * p[k][i]
				B[i] += (1 - c) * p[k][i]
			}
		}
		for i := range F {
			F[i] /= area
			B[i] /= max(6-area, 1e-9)
		}
		if !full {
			B = ground
		}
		return F, B
	}
	for i := range sparedGlyphs {
		g := &sparedGlyphs[i]
		F, B := means(&g.fill)
		try(g.r, &g.fill, F, B, false)
		for _, a := range own {
			if !full {
				try(g.r, &g.fill, a, ground, false)
				continue
			}
			for _, b := range own {
				if a != b {
					try(g.r, &g.fill, a, b, false)
				}
			}
		}
	}
	for lit := uint8(1); lit < 0x3f; lit++ {
		if !full && lit != bits {
			continue
		}
		var fill [6]float64
		for k := range fill {
			fill[k] = float64(lit >> k & 1)
		}
		F, B := means(&fill)
		forced := lit != 0x15 && lit != 0x2a
		try(sextantRune(lit), &fill, F, B, forced)
		if !full {
			for _, a := range own {
				try(sextantRune(lit), &fill, a, ground, forced)
			}
		}
	}
	return r, fg, bg
}
