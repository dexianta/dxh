package pixel

import "math"

// The view behind /pixel train and /pixel steam: a moon, one snow mountain and the falling snow,
// standing on the horizon of the train's own view (train.go). It is most of the picture, and it
// stays put, as far-off things do; the train runs along the bottom of it.

var (
	matMoon  = shade(0xFFF4D6)
	tonePeak = shades(7, 0x33405E, 0x6F82AC, 0xDDE7FF)
)

type country struct {
	p      *pen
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
	c := country{p: v.p, lo: v.left, hi: v.right, top: v.p.top, base: roundInt(v.cy) + 2}
	c.w, c.h = hi-lo, float64(v.p.bot-v.p.top)
	c.s = clampF(math.Min(c.h/300, c.w/300), 0.42, 1.25)
	c.run, c.t = v.run, trainTime(st)
	c.salt = st.mix(trainSalt + 100)
	return c
}

func (v country) draw() {
	v.stars()
	v.moon()
	v.mountain()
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

type peak struct{ x, h, wide float64 }

// mountain: a tall peak with a shoulder either side, lit from the left by the moon and sinking
// into mist at its foot.
func (v country) mountain() {
	x, h := float64(v.lo)+float64(v.w*0.68), v.h*0.5
	for _, q := range [3]peak{{0, 1, 1.32}, {-0.54, 0.5, 0.86}, {0.54, 0.42, 0.8}} {
		v.peak(peak{x + float64(q.x*h), q.h * h, q.wide * h})
	}
}

func (v country) peak(q peak) {
	base, salt := float64(v.base)-float64(10*v.s), v.salt+30
	py := base - q.h
	id := int(math.Floor(q.x))
	for x := max(v.lo, int(q.x-q.wide)); x <= min(v.hi, int(q.x+q.wide)); x++ {
		dx := float64(x) - q.x
		// The skyline: straight slopes, easing out towards the foot, with small crags.
		f := math.Abs(dx) / q.wide
		crag := (chrNoise(float64(x)*0.11, salt+uint32(id)) - 0.5) * 9 * v.s * clampF(f*5, 0, 1)
		y0 := py + float64(q.h*(float64(1.25*f)-float64(0.25*f*f))) + crag
		for y := int(y0); y < int(base); y++ {
			depth := (float64(y) - py) / q.h
			if depth < 0 {
				depth = 0
			}
			edge := (chrNoise(float64(y)*0.09, salt+uint32(id)+3) - 0.45) * 60 * v.s * depth
			u := dx / (float64(y) - py + float64(10*v.s))
			n := chrNoise(float64(u*7)+float64(chrNoise2(float64(x)*0.05, float64(y)*0.05, salt+5)*2.4), salt+uint32(id)+7)
			fade := clampF(1-float64(depth*1.12), 0, 1)
			lit := dx < edge
			var dens, tone float64
			ink := inkFar
			if lit {
				dens, tone, ink = 0.95, 0.5+float64(0.5*fade), inkMid
				if n < 0.42 {
					dens, tone = 0.3, 0.3
				}
			} else {
				dens, tone = 0.34, 0.12
				if n < 0.5 {
					dens = 0.06
				}
			}
			if float64(y)-y0 < 1.5 && fade > 0.15 {
				dens, tone = 0.95, math.Max(tone, 0.45)
			}
			if !v.p.shows(x, y) {
				continue
			}
			if iceDither(x, y, dens*fade*fade, 0x57B1) {
				v.p.set(x, y, uint8(ink), tonePeak.at(tone))
			} else {
				v.p.erase(x, y)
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
