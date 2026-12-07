package tui

import (
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// dotCanvas is a braille-resolution drawing surface: every terminal cell holds a 2×4 grid
// of dots, so a 36-column strip becomes a 72-dot-wide panorama. Each dot carries an ink (a
// depth/value class: which dot wins its cell, and its grey in mono mode) and a material
// (its colour in the colour palette, chosen with the pen before drawing).
type dotCanvas struct {
	w, h int
	ink  []uint8
	mat  []pixelMat
	pen  pixelMat
}

// Inks, weakest to strongest. In mono mode scenery recedes with distance in greys
// (atmospheric perspective) and the hero alone wears the harness accent colour.
const (
	inkNone  uint8 = iota
	inkFar         // colorSubtle — distant ridges, stars, faint glints
	inkMid         // colorDim — trees, poles, clouds, smoke
	inkNear        // colorMuted — ground, rails, water crests, buildings
	inkHero        // harness accent — the vehicle / the powered machine
	inkLight       // colorBright — lamps, sparks, micro-events
)

func newDotCanvas(w, h int) *dotCanvas {
	return &dotCanvas{w: w, h: h, ink: make([]uint8, w*h), mat: make([]pixelMat, w*h)}
}

// use selects the material for subsequent drawing and returns the previous one.
func (c *dotCanvas) use(m pixelMat) pixelMat {
	prev := c.pen
	c.pen = m
	return prev
}

func (c *dotCanvas) set(x, y int, ink uint8) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	c.ink[y*c.w+x] = ink
	c.mat[y*c.w+x] = c.pen
}

func (c *dotCanvas) matAt(x, y int) pixelMat {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return matNone
	}
	return c.mat[y*c.w+x]
}

func (c *dotCanvas) at(x, y int) uint8 {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return inkNone
	}
	return c.ink[y*c.w+x]
}

func (c *dotCanvas) clear(x, y int) { c.set(x, y, inkNone) }

// line draws a 1-dot Bresenham line.
func (c *dotCanvas) line(x0, y0, x1, y1 int, ink uint8) {
	c.lineStep(x0, y0, x1, y1, ink, 1)
}

// lineStep draws every step-th dot of a line (dotted strokes read lighter / further away).
func (c *dotCanvas) lineStep(x0, y0, x1, y1 int, ink uint8, step int) {
	if step < 1 {
		step = 1
	}
	dx := absInt(x1 - x0)
	dy := -absInt(y1 - y0)
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	err := dx + dy
	for i := 0; ; i++ {
		if i%step == 0 {
			c.set(x0, y0, ink)
		}
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			x0 += sx
		}
		if e2 <= dx {
			err += dx
			y0 += sy
		}
	}
}

func (c *dotCanvas) lineF(x0, y0, x1, y1 float64, ink uint8) {
	c.line(roundInt(x0), roundInt(y0), roundInt(x1), roundInt(y1), ink)
}

// ring draws a crisp midpoint circle outline.
func (c *dotCanvas) ring(cx, cy, r int, ink uint8) {
	if r <= 0 {
		c.set(cx, cy, ink)
		return
	}
	x, y, d := r, 0, 1-r
	for x >= y {
		for _, p := range [8][2]int{{x, y}, {y, x}, {-y, x}, {-x, y}, {-x, -y}, {-y, -x}, {y, -x}, {x, -y}} {
			c.set(cx+p[0], cy+p[1], ink)
		}
		y++
		if d < 0 {
			d += 2*y + 1
		} else {
			x--
			d += 2*(y-x) + 1
		}
	}
}

// disc fills a circle; keep(x, y) may veto individual dots (dithering, stripes, clipping).
func (c *dotCanvas) disc(cx, cy, r float64, ink uint8, keep func(x, y int) bool) {
	r2 := r * r
	for y := int(math.Floor(cy - r)); y <= int(math.Ceil(cy+r)); y++ {
		for x := int(math.Floor(cx - r)); x <= int(math.Ceil(cx+r)); x++ {
			dx, dy := float64(x)-cx, float64(y)-cy
			if dx*dx+dy*dy <= r2 && (keep == nil || keep(x, y)) {
				c.set(x, y, ink)
			}
		}
	}
}

func (c *dotCanvas) fillRect(x0, y0, x1, y1 int, ink uint8) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			c.set(x, y, ink)
		}
	}
}

func (c *dotCanvas) rect(x0, y0, x1, y1 int, ink uint8) {
	c.line(x0, y0, x1, y0, ink)
	c.line(x0, y1, x1, y1, ink)
	c.line(x0, y0, x0, y1, ink)
	c.line(x1, y0, x1, y1, ink)
}

// sprite stamps a hand-drawn bitmap. '#' hero, '*' light, 'o' near, 'x' mid, ',' far;
// anything else is transparent. flip mirrors it horizontally.
func (c *dotCanvas) sprite(ox, oy int, rows []string) {
	for dy, row := range rows {
		for dx, ch := range row {
			if ink := spriteInk(ch); ink != inkNone {
				c.set(ox+dx, oy+dy, ink)
			}
		}
	}
}

func spriteInk(ch rune) uint8 {
	switch ch {
	case '#':
		return inkHero
	case '*':
		return inkLight
	case 'o':
		return inkNear
	case 'x':
		return inkMid
	case ',':
		return inkFar
	}
	return inkNone
}

// bayer4 is the classic 4×4 ordered-dither matrix; dithering gives 1-bit gradients
// (hazy ridges, sunsets, water glitter) without needing more colours.
var bayer4 = [4][4]float64{
	{0, 8, 2, 10},
	{12, 4, 14, 6},
	{3, 11, 1, 9},
	{15, 7, 13, 5},
}

// dither reports whether a dot at (x, y) is lit for the given density in [0, 1]. Callers
// pass layer-world x so patterns travel with their layer instead of shimmering.
func dither(x, y int, density float64) bool {
	if density <= 0 {
		return false
	}
	if density >= 1 {
		return true
	}
	return density > (bayer4[wrapMod(y, 4)][wrapMod(x, 4)]+0.5)/16
}

func inkColor(ink uint8, hero lipgloss.AdaptiveColor) lipgloss.AdaptiveColor {
	switch ink {
	case inkFar:
		return colorSubtle
	case inkMid:
		return colorDim
	case inkNear:
		return colorMuted
	case inkLight:
		return colorBright
	default:
		return hero
	}
}

var brailleBits = [4][2]rune{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

// render converts the dot grid to braille rows exactly w/2 cells wide. A cell takes the
// colour of its strongest ink (and, among those dots, its most common material). Cells that
// hold hero/light ink drop their faint background dots so the silhouette reads cleanly (a
// 1-cell knockout halo), and same-coloured runs share a single SGR span.
func (c *dotCanvas) render(color func(ink uint8, mat pixelMat) lipgloss.TerminalColor) []string {
	cols, rows := (c.w+1)/2, (c.h+3)/4
	out := make([]string, 0, rows)
	type key struct {
		ink uint8
		mat pixelMat
	}
	styles := map[key]lipgloss.Style{}
	styleFor := func(k key) lipgloss.Style {
		st, ok := styles[k]
		if !ok {
			st = lipgloss.NewStyle().Foreground(color(k.ink, k.mat))
			styles[k] = st
		}
		return st
	}
	for row := 0; row < rows; row++ {
		var b strings.Builder
		var run strings.Builder
		var runKey key
		pendingSpaces := 0
		flush := func() {
			if run.Len() > 0 {
				b.WriteString(styleFor(runKey).Render(run.String()))
				run.Reset()
			}
		}
		for col := 0; col < cols; col++ {
			bits, ink, mat := c.cell(col, row)
			if bits == 0 {
				pendingSpaces++
				continue
			}
			k := key{ink, mat}
			if k != runKey || run.Len() == 0 {
				flush()
				runKey = k
				b.WriteString(strings.Repeat(" ", pendingSpaces))
			} else {
				run.WriteString(strings.Repeat(" ", pendingSpaces))
			}
			pendingSpaces = 0
			run.WriteRune(0x2800 + bits)
		}
		flush()
		b.WriteString(strings.Repeat(" ", pendingSpaces))
		out = append(out, b.String())
	}
	return out
}

// cell resolves one terminal cell: its braille dot bits, the winning ink, and the most
// common material among the dots of that ink. Cells holding hero/light ink drop their
// faint (≤ mid) background dots — a 1-cell knockout halo around the silhouette.
func (c *dotCanvas) cell(col, row int) (bits rune, ink uint8, mat pixelMat) {
	for dy := 0; dy < 4; dy++ {
		for dx := 0; dx < 2; dx++ {
			if k := c.at(col*2+dx, row*4+dy); k > ink {
				ink = k
			}
		}
	}
	var counts [matCount]uint8
	bestN := uint8(0)
	for dy := 0; dy < 4; dy++ {
		for dx := 0; dx < 2; dx++ {
			x, y := col*2+dx, row*4+dy
			k := c.at(x, y)
			if k == inkNone || (ink >= inkHero && k <= inkMid) {
				continue
			}
			bits |= brailleBits[dy][dx]
			if k == ink {
				m := c.matAt(x, y)
				if int(m) < len(counts) {
					counts[m]++
					if counts[m] > bestN {
						mat, bestN = m, counts[m]
					}
				}
			}
		}
	}
	return bits, ink, mat
}

// monoPalette colours a canvas in greys by depth, with the hero in its accent colour.
func monoPalette(hero lipgloss.AdaptiveColor) func(uint8, pixelMat) lipgloss.TerminalColor {
	return func(ink uint8, _ pixelMat) lipgloss.TerminalColor { return inkColor(ink, hero) }
}

// asciiDots renders the raw dot grid ('#' hero, '*' light, 'o' near, 'x' mid, ',' far)
// for eyeballing compositions in tests (DXH_PIXEL_DUMP=1).
func (c *dotCanvas) asciiDots() string {
	var b strings.Builder
	glyph := [...]byte{' ', ',', 'x', 'o', '#', '*'}
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			b.WriteByte(glyph[c.at(x, y)])
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// --- small numeric helpers -------------------------------------------------------------

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func roundInt(v float64) int { return int(math.Round(v)) }

func wrapMod(a, n int) int {
	if n <= 0 {
		return 0
	}
	r := a % n
	if r < 0 {
		r += n
	}
	return r
}

func wrapModF(a, n float64) float64 {
	if n <= 0 {
		return 0
	}
	r := math.Mod(a, n)
	if r < 0 {
		r += n
	}
	return r
}

// hash01 is a tiny deterministic integer hash in [0, 1) for procedural scenery.
func hash01(n int, salt uint32) float64 {
	h := uint32(n)*0x9E3779B1 ^ salt*0x85EBCA77
	h ^= h >> 15
	h *= 0x2C1B3C6D
	h ^= h >> 12
	h *= 0x297A2D39
	h ^= h >> 15
	return float64(h&0xFFFFFF) / float64(0x1000000)
}

// noise1 is smooth 1-D value noise in [0, 1) (cosine-interpolated hash lattice).
func noise1(x float64, salt uint32) float64 {
	i := math.Floor(x)
	f := x - i
	a, b := hash01(int(i), salt), hash01(int(i)+1, salt)
	t := (1 - math.Cos(f*math.Pi)) / 2
	return a*(1-t) + b*t
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func smoothstep(e0, e1, x float64) float64 {
	t := clampF((x-e0)/(e1-e0), 0, 1)
	return t * t * (3 - 2*t)
}
