package pixel

import (
	"math"
	"strconv"
	"time"
)

// Shared by three night scenes, /pixel vending (vending.go), /pixel train (train.go) and
// /pixel steam (steam.go): their colours, a pen that keeps the picture beside the prose, the day's weather
// and the cherry petals.

// --- the day's weather -------------------------------------------------------------------

// streetWeather is what falls on the vending machine's street.
type streetWeather int

const (
	weatherRain streetWeather = iota
	weatherSnow
	weatherBlossom
)

// streetWeathers is the cycle, one a day.
var streetWeathers = [...]streetWeather{weatherRain, weatherSnow, weatherBlossom}

// String names the weather in the HUD.
func (w streetWeather) String() string {
	switch w {
	case weatherSnow:
		return "snow"
	case weatherBlossom:
		return "cherry blossom"
	}
	return "rain"
}

// DayNumber is the calendar day t falls on where t is, counted from 1970-01-01: it goes up by
// one at each local midnight, whatever the clocks do. Set Motion.Day to it.
func DayNumber(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// weather is the day's weather: the day number round the cycle, so a whole day has one.
func (s ambientState) weather() streetWeather {
	return streetWeathers[wrapMod(s.day, len(streetWeathers))]
}

// --- colours ----------------------------------------------------------------------------

// tones is a run of materials shading from one colour to another.
type tones struct {
	base pixelMat
	n    int
}

// at is the shade t of the way along (0..1).
func (r tones) at(t float64) pixelMat {
	return r.base + pixelMat(clampF(float64(t*float64(r.n-1))+0.5, 0, float64(r.n-1)))
}

// streetMats is how many materials those scenes, the chickens and the other animals use
// (TestStreetMaterialsAllUsed).
const streetMats = 126 + 46 + 61 + 12 + 30

var streetNext = matStreetBase

// shades registers n materials running evenly through the stops.
func shades(n int, stops ...uint32) tones {
	r := tones{base: streetNext, n: n}
	for i := 0; i < n; i++ {
		c := stops[0]
		if n > 1 {
			at := float64(i*(len(stops)-1)) / float64(n-1)
			j := min(int(at), len(stops)-2)
			c = mixRGB(stops[j], stops[j+1], at-float64(j))
		}
		h := strconv.FormatUint(uint64(c)|1<<24, 16)[1:]
		hex := "#" + h
		pixelPaletteDark[streetNext] = [3]string{hex, hex, hex}
		streetNext++
	}
	return r
}

// shade registers a single colour.
func shade(c uint32) pixelMat { return shades(1, c).base }

func mixRGB(a, b uint32, t float64) uint32 {
	var out uint32
	for _, s := range [3]uint{16, 8, 0} {
		va, vb := float64(a>>s&255), float64(b>>s&255)
		out |= uint32(lerpF(va, vb, t)+0.5) << s
	}
	return out
}

var (
	toneSteel = shades(6, 0x2E3950, 0x5D6D8E, 0xB4C0D8) // poles, wires, frames
	toneSnow  = shades(7, 0x3E4B68, 0x8595BA, 0xF1F5FF) // snow, from far or shaded to lit
	toneRain  = shades(5, 0x2E3A54, 0x6F86A8, 0xC9DDF2) // rain, from far to lit
	tonePetal = shades(6, 0x4A3444, 0xF29BB8, 0xFFD3E0) // petals, from far or shaded to lit
	toneWarm  = shades(6, 0x46536F, 0xD8C89C, 0xFFF6DE) // whatever crosses the headlamps
	matBark   = shade(0x6A5560)
	matWhite  = shade(0xF3F7FF)
	matYellow = shade(0xC9A24A)
)

// --- the pen ----------------------------------------------------------------------------

// pen draws into the open space beside the prose: nothing outside the chat band, and solid
// things fade out over the last dots before the prose.
type pen struct {
	c        *dotCanvas
	top, bot int
	// Dots at x < l0 or x > r1 are dropped; they thin out over l0..l1 and r0..r1.
	l0, l1, r0, r1 float64
}

// penFade is how many dots a solid thing takes to fade out towards the prose.
const penFade = 22

func newPen(c *dotCanvas, an spaceAnchor) *pen {
	w := float64(c.w)
	p := &pen{c: c, top: int(math.Max(0, an.chatTop)), bot: int(math.Min(float64(c.h), an.chatBottom)), l0: -1, l1: -1, r0: w, r1: w}
	if lo := an.cx - an.r; lo > 12 {
		p.l0, p.l1 = lo-6, lo-6+penFade
	}
	if hi := an.cx + an.r; hi < w-12 {
		p.r0, p.r1 = hi+6-penFade, hi+6
	}
	return p
}

// span is the open space, in dots.
func (p *pen) span(an spaceAnchor) (lo, hi float64) {
	return math.Max(0, an.cx-an.r), math.Min(float64(p.c.w-1), an.cx+an.r)
}

func (p *pen) in(x, y int) bool { return x >= 0 && x < p.c.w && y >= p.top && y < p.bot }

func (p *pen) shows(x, y int) bool {
	if !p.in(x, y) {
		return false
	}
	fx := float64(x)
	if fx < p.l1 {
		return iceDither(x, y, (fx-p.l0)/(p.l1-p.l0), 0x57A1)
	}
	if fx > p.r0 {
		return iceDither(x, y, (p.r1-fx)/(p.r1-p.r0), 0x57A1)
	}
	return true
}

// set lights a dot, whatever is there.
func (p *pen) set(x, y int, ink uint8, mat pixelMat) {
	if p.shows(x, y) {
		p.c.use(mat)
		p.c.set(x, y, ink)
	}
}

// air lights a dot of weather anywhere in the chat band, prose side included, unless
// something at least as strong as over is there.
func (p *pen) air(x, y int, ink, over uint8, mat pixelMat) {
	if p.in(x, y) && p.c.at(x, y) < over {
		p.c.use(mat)
		p.c.set(x, y, ink)
	}
}

func (p *pen) erase(x, y int) {
	if p.in(x, y) {
		p.c.clear(x, y)
	}
}

// wash lights a dot with the given density and blanks it otherwise, so a fill is opaque.
func (p *pen) wash(x, y int, ink uint8, mat pixelMat, dens float64) {
	if iceDither(x, y, dens, 0x57A2) {
		p.set(x, y, ink, mat)
	} else {
		p.erase(x, y)
	}
}

func (p *pen) rect(x0, y0, x1, y1 int, ink uint8, mat pixelMat) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			p.set(x, y, ink, mat)
		}
	}
}

func (p *pen) blank(x0, y0, x1, y1 int) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			p.erase(x, y)
		}
	}
}

func (p *pen) box(x0, y0, x1, y1 int, ink uint8, mat pixelMat) {
	p.rect(x0, y0, x1, y0, ink, mat)
	p.rect(x0, y1, x1, y1, ink, mat)
	p.rect(x0, y0, x0, y1, ink, mat)
	p.rect(x1, y0, x1, y1, ink, mat)
}

// line walks the longer axis a dot at a time, so a stroke is one dot thick.
func (p *pen) line(x0, y0, x1, y1 float64, ink uint8, mat pixelMat) {
	n := math.Ceil(math.Max(math.Abs(x1-x0), math.Abs(y1-y0)))
	if n > 4000 { // a point behind the camera
		return
	}
	n = math.Max(n, 1)
	for i := 0.0; i <= n; i++ {
		t := i / n
		p.set(roundInt(lerpF(x0, x1, t)), roundInt(lerpF(y0, y1, t)), ink, mat)
	}
}

type dotAt struct{ x, y float64 }

// poly blanks a polygon and fills it with the given density.
func (p *pen) poly(ps []dotAt, ink uint8, mat pixelMat, dens float64) {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, q := range ps {
		x0, x1 = math.Min(x0, q.x), math.Max(x1, q.x)
		y0, y1 = math.Min(y0, q.y), math.Max(y1, q.y)
	}
	x0, x1 = math.Max(x0, -1), math.Min(x1, float64(p.c.w))
	y0, y1 = math.Max(y0, float64(p.top-1)), math.Min(y1, float64(p.bot))
	for y := int(math.Floor(y0)); y <= int(math.Ceil(y1)); y++ {
		for x := int(math.Floor(x0)); x <= int(math.Ceil(x1)); x++ {
			fx, fy := float64(x), float64(y)
			in := false
			for i, j := 0, len(ps)-1; i < len(ps); j, i = i, i+1 {
				a, b := ps[i], ps[j]
				if (a.y > fy) != (b.y > fy) && fx < (b.x-a.x)*(fy-a.y)/(b.y-a.y)+a.x {
					in = !in
				}
			}
			if in {
				p.wash(x, y, ink, mat, dens)
			}
		}
	}
}

// disc fills a circle (inkNone blanks it).
func (p *pen) disc(cx, cy, r float64, ink uint8, mat pixelMat) {
	for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
		for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
			if far(float64(x)-cx, float64(y)-cy) > r {
				continue
			}
			if ink == inkNone {
				p.erase(x, y)
			} else {
				p.set(x, y, ink, mat)
			}
		}
	}
}

func (p *pen) ring(cx, cy, r float64, ink uint8, mat pixelMat) {
	n := int(r*9) + 6
	for i := 0; i < n; i++ {
		s, c := mbSinCos(mbTwoPi * float64(i) / float64(n))
		p.set(roundInt(cx+float64(r*c)), roundInt(cy+float64(r*s)), ink, mat)
	}
}

// glow lights only empty dots, falling off fast from peak at r0 to nothing at r1.
func (p *pen) glow(cx, cy, r0, r1, peak float64, mat pixelMat) {
	for y := int(cy - r1); y <= int(cy+r1); y++ {
		for x := int(cx - r1); x <= int(cx+r1); x++ {
			d := far(float64(x)-cx, float64(y)-cy)
			if d < r0 || d > r1 || p.c.at(x, y) != inkNone {
				continue
			}
			k := 1 - (d-r0)/(r1-r0)
			if iceDither(x, y, peak*k*k, 0x57A3) {
				p.set(x, y, inkFar, mat)
			}
		}
	}
}

// far is the distance (dx, dy) spans.
func far(dx, dy float64) float64 { return math.Sqrt(float64(dx*dx) + float64(dy*dy)) }

func sinOf(a float64) float64 { s, _ := mbSinCos(a); return s }

// --- petals -----------------------------------------------------------------------------

// petal draws one tumbling cherry petal: flat, tilted, then edge on.
func petal(put func(x, y int), x, y int, turn float64, big bool) {
	put(x, y)
	if !big {
		return
	}
	switch wrapMod(int(math.Floor(turn)), 4) {
	case 0:
		put(x+1, y)
		put(x+2, y)
	case 1:
		put(x+1, y+1)
		put(x+1, y)
	case 2:
		put(x, y+1)
	case 3:
		put(x-1, y+1)
		put(x, y+1)
	}
}
