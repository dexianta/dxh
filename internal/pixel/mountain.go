package pixel

import "math"

// The view behind /pixel train and /pixel steam: a moon, a snow mountain and the falling snow,
// standing on the horizon of the train's own view (train.go). It is most of the picture; the
// train runs along the bottom of it, and on a long run one mountain gives way to another.

var (
	matMoon  = shade(0xFFF4D6)
	tonePeak = shades(7, 0x33405E, 0x6F82AC, 0xDDE7FF)
)

type country struct {
	p      *pen
	st     ambientState
	lo, hi int // the picture's span, in dots
	top    int
	base   int // the horizon
	w, h   float64
	s      float64 // its scale: 1 in a band 300 dots high
	run, t float64 // metres run, seconds
	salt   uint32
}

func layCountry(v trainView, an spaceAnchor, st ambientState) country {
	lo, hi := v.p.span(an)
	c := country{p: v.p, st: st, lo: v.left, hi: v.right, top: v.p.top, base: roundInt(v.cy) + 2}
	c.w, c.h = hi-lo, float64(v.p.bot-v.p.top)
	c.s = clampF(math.Min(c.h/300, c.w/300), 0.42, 1.25)
	c.run, c.t = v.run, trainTime(st)
	c.salt = st.mix(trainSalt + 100)
	return c
}

func (v country) draw() {
	v.stars()
	v.moon()
	v.mountains()
	v.snow()
}

func (v country) stars() {
	n := int(v.w * v.h / 1500)
	for i := 0; i < n; i++ {
		x := v.lo + int(hash01(i, v.salt+1)*float64(v.hi-v.lo))
		y := v.top + int(hash01(i, v.salt+2)*hash01(i, v.salt+3)*v.h*0.7)
		tw := 0.5 + float64(0.5*sinOf(float64(v.t*(0.4+float64(0.5*hash01(i, v.salt+4))))+float64(6.3*hash01(i, v.salt+5))))
		ink, mat := inkFar, toneSteel.at(0.35)
		if hash01(i, v.salt+6) > 0.8 {
			ink, mat = inkMid, toneSteel.at(0.55+float64(0.45*tw))
		} else if tw < 0.15 {
			continue
		}
		v.p.set(x, y, ink, mat)
	}
}

func (v country) moon() {
	r := math.Round(15 * math.Max(v.s, 0.6))
	cx, cy := float64(v.lo)+float64(v.w*0.24), float64(v.top)+float64(v.h*0.16)
	for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
		for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
			fx, fy := float64(x)-cx, float64(y)-cy
			d := far(fx, fy)
			if d > r {
				continue
			}
			sea := chrNoise2(float64(fx/r*2.6)+3, float64(fy/r*2.6)+7, 0x7A1B09)
			if sea > 0.62 && d < r-2 {
				v.p.wash(x, y, inkHero, matMoon, 0.6)
			} else {
				v.p.set(x, y, inkHero, matMoon)
			}
		}
	}
	v.p.glow(cx, cy, r+1, r*2.6, 0.22, toneSteel.at(0.5))
}

// peak is one summit of a mountain, in units of the mountain's height: how far it stands to the
// side of the middle, how high it is, how far its slopes reach left and right, and the width of
// the crater on top, if it's a volcano.
type peak struct{ x, h, left, right, crater float64 }

// mountains are the ones the line passes, one after another, each the tallest summits first.
var mountains = [...][]peak{
	{{0, 1, 1.32, 1.32, 0}, {-0.54, 0.5, 0.86, 0.86, 0}, {0.54, 0.42, 0.8, 0.8, 0}}, // a great pyramid with two shoulders
	{{0, 0.8, 1.7, 1.7, 0.1}},                                // a wide old volcano
	{{-0.3, 0.95, 1.1, 0.95, 0}, {0.34, 0.78, 0.9, 1.15, 0}}, // twin peaks
	{{0.02, 1.02, 0.72, 0.95, 0}, {-0.6, 0.36, 0.8, 0.7, 0}}, // a lone horn
	{{-0.12, 0.8, 0.7, 0.7, 0}, {0.42, 0.72, 0.62, 0.8, 0}, {-0.62, 0.62, 0.8, 0.6, 0}, {0.92, 0.46, 0.6, 0.7, 0}}, // a jagged ridge
}

// passing is how many metres the train runs from one mountain to the next: about four minutes
// at rest, sooner with typing. misting is how many of them each takes to go into the mist, and to
// come out of it.
const passing, misting = 768.0, 60.0

// mountains draws the one in view. It stays put, as far-off things do; every so often it sinks
// into the snow and mist, foot first, and another comes out in its place, summit first.
func (v country) mountains() {
	i, clear := v.outlook()
	if clear <= 0 {
		return
	}
	h := v.h * 0.5
	x := float64(v.lo) + float64(v.w*0.68)
	for n, q := range mountains[wrapMod(v.st.pick(trainSalt+101, 0, len(mountains))+i, len(mountains))] {
		v.peak(q, x+float64(q.x*h), h, clear, v.salt+30+uint32(wrapMod(i, 4096)*8+n))
	}
}

// outlook is which mountain of the trip it is, and how clear of the mist: 0 hidden, 1 clear.
func (v country) outlook() (i int, clear float64) {
	i = int(math.Floor(v.run / passing))
	in := v.run - float64(float64(i)*passing)
	clear = chrSmooth(0, misting, passing-in)
	if i > 0 { // the first is there from the start
		clear = math.Min(clear, chrSmooth(0, misting, in))
	}
	return i, clear
}

// peak draws one summit, its middle at x and h the height of its mountain, as far as it's clear
// of the mist.
func (v country) peak(q peak, x, h, clear float64, salt uint32) {
	mid, tall := roundInt(x), float64(q.h*h)
	base := float64(v.base) - float64(10*v.s)
	py := base - tall
	for at := max(v.lo, mid-int(q.left*h)); at <= min(v.hi, mid+int(q.right*h)); at++ {
		gx := at - mid
		dx, wide := float64(gx), q.right*h
		if gx < 0 {
			wide = q.left * h
		}
		// The skyline: slopes easing out towards the foot, with small crags.
		f := math.Abs(dx) / wide
		drop := float64(1.25*f) - float64(0.25*f*f)
		if q.crater > 0 { // a volcano's sweep out from the rim, and dip inside it
			rim := q.crater * h
			f = math.Max(0, math.Abs(dx)-rim) / (wide - rim)
			drop = float64(1.9*f) - float64(0.9*f*f)
			drop += float64(0.03 * clampF(1-math.Abs(dx)/rim, 0, 1))
		}
		crag := (chrNoise(float64(dx*0.11)+400, salt) - 0.5) * 9 * v.s * clampF(f*5, 0, 1)
		y0 := py + float64(tall*drop) + crag
		for y := int(y0); y < int(base); y++ {
			down := float64(y) - py
			depth := math.Max(0, down/tall)
			// Lit from the left by the moon as far as an edge that wanders down from the summit;
			// gullies run down both faces.
			edge := (chrNoise(float64(down*0.09)+40, salt+3) - 0.4) * 60 * v.s * depth
			u := dx / (math.Max(0, down) + float64(10*v.s)) * 1.32 * tall / wide
			n := chrNoise(float64(u*7)+float64(chrNoise2(float64(dx*0.05)+90, float64(down*0.05)+9, salt+5)*2.4)+60, salt+7)
			fade := clampF(1-float64(depth*1.12), 0, 1)
			dens, tone, ink := 0.34, 0.12, inkFar
			switch {
			case dx < edge && n < 0.42:
				dens, tone, ink = 0.3, 0.3, inkMid
			case dx < edge:
				dens, tone, ink = 0.95, 0.5+float64(0.5*fade), inkMid
			case n < 0.5:
				dens = 0.06
			}
			if float64(y)-y0 < 1.5 && fade > 0.15 {
				dens, tone = 0.95, math.Max(tone, 0.45)
			}
			mist := clampF(float64(clear*1.7)-float64(depth*0.7), 0, 1)
			if mist <= 0 || !v.p.shows(at, y) {
				continue
			}
			if iceDither(gx+4096, y, dens*fade*fade*mist, 0x57B1) {
				v.p.set(at, y, uint8(ink), tonePeak.at(tone))
			} else if mist > 0.5 {
				v.p.erase(at, y)
			}
		}
	}
}

// snow falls over the whole picture, the nearer flakes swept back faster.
func (v country) snow() {
	n := int(v.w * v.h / 1700)
	for i := 0; i < n; i++ {
		z := hash01(i, v.salt+100)
		fall := 10 + float64(16*z)
		wide, high := float64(v.hi-v.lo), v.h
		x := wrapModF(float64(hash01(i, v.salt+101)*wide)-float64(v.run*(0.8+float64(4*z)))+float64(4*sinOf(float64(v.t*0.8)+float64(i))), wide)
		y := wrapModF(float64(hash01(i, v.salt+102)*high)+float64(v.t*fall), high)
		ink, mat := inkMid, toneSnow.at(0.35+float64(0.3*z))
		if z > 0.8 {
			ink, mat = inkNear, toneSnow.at(0.9)
		}
		v.p.air(v.lo+int(x), v.top+int(y), uint8(ink), inkNear, mat)
	}
}
