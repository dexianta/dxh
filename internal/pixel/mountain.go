package pixel

import "math"

// The view behind /pixel train and /pixel steam: a moon, snow mountains and the falling snow,
// seen through the train's own camera (train.go). It is most of the picture; the train runs
// along the bottom of it, and the mountains go by far out across the snow, as they would.

var (
	matMoon  = shade(0xFFF4D6)
	tonePeak = shades(7, 0x33405E, 0x6F82AC, 0xDDE7FF)
)

type country struct {
	p      *pen
	st     ambientState
	lo, hi int // the picture's span, in dots
	top    int
	w, h   float64
	s      float64 // its scale: 1 in a band 300 dots high
	run, t float64 // metres run, seconds
	salt   uint32
	cam    trainView
}

func layCountry(v trainView, an spaceAnchor, st ambientState) country {
	lo, hi := v.p.span(an)
	c := country{p: v.p, st: st, lo: v.left, hi: v.right, top: v.p.top}
	c.w, c.h = hi-lo, float64(v.p.bot-v.p.top)
	c.s = clampF(math.Min(c.h/300, c.w/300), 0.42, 1.25)
	c.run, c.t = v.run, trainTime(st)
	c.salt = st.mix(trainSalt + 100)
	c.cam = v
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

// The mountains stand far out across the snow beyond the line, one every so often along it,
// and are seen through the train's own camera. Each comes into view on the right, ahead of the
// train and as near as it will come, then falls slowly back towards where the line runs out,
// smaller and fainter, until the haze takes it. The moon and the stars are too far off to move.
const (
	mountainOff   = 256.0 // metres out from the line, give or take
	mountainApart = 480.0 // metres along it from one to the next: about two and a half minutes at rest
	mountainFirst = 236.0 // how far back along the line the first stands, at the start
	mountainBig   = 0.8   // how tall each is as it comes into view, in the picture's heights
)

// sighting is a mountain in view: which of the trip it is, its middle, height and foot on the
// screen, in dots, how far off it is, in metres, and how clear of the haze: 1 clear, 0 lost.
type sighting struct {
	i                    int
	x, h, base, z, clear float64
}

// sightings are the mountains in view, the farthest first.
func (v country) sightings() []sighting {
	cam := v.cam
	along := v.run + mountainFirst
	last := int(math.Floor(along / mountainApart))
	var out []sighting
	for i := last - 3; i <= last+1; i++ {
		n := wrapMod(i, 4096)
		off := mountainOff * (0.75 + float64(0.6*hash01(n, v.salt+20)))
		s := along - float64(float64(i)*mountainApart) + float64((hash01(n, v.salt+21)-0.5)*160)
		ds, dw := s-trainEye.s, -off-trainEye.w
		z := float64(ds*cam.cosYaw) + float64(dw*cam.sinYaw)
		if z < 0.2*off {
			continue // still behind us
		}
		// It's at its nearest as it comes in, so its size is held there until its middle is in
		// the picture; then it shrinks as it goes. near is how far off its middle is then.
		r := (float64(v.hi) - cam.cx) / cam.f
		in := dw * (cam.cosYaw + float64(r*cam.sinYaw)) / (cam.sinYaw - float64(r*cam.cosYaw))
		near := float64(in*cam.cosYaw) + float64(dw*cam.sinYaw)
		far := math.Sqrt(math.Sqrt(float64(z*z*z*z) + float64(near*near*near*near)))
		h := mountainBig * v.h * near / far * (0.9 + float64(0.2*hash01(n, v.salt+22)))
		foot, _ := cam.see(railPt{s, -off, trainGround})
		m := sighting{i: i, x: foot.x, h: h, base: foot.y - float64(0.05*h), z: z}
		m.clear = 1 - chrSmooth(3.2*off, 6.5*off, z)
		lo, hi := 0.0, 0.0
		for _, q := range v.shape(i) {
			lo, hi = math.Min(lo, q.x-q.left), math.Max(hi, q.x+q.right)
		}
		if m.clear <= 0 || m.x+float64(hi*h) < float64(v.lo) || m.x+float64(lo*h) > float64(v.hi) {
			continue
		}
		out = append(out, m)
	}
	for a := 1; a < len(out); a++ {
		for b := a; b > 0 && out[b].z > out[b-1].z; b-- {
			out[b], out[b-1] = out[b-1], out[b]
		}
	}
	return out
}

// shape is the i-th mountain of the trip.
func (v country) shape(i int) []peak {
	return mountains[wrapMod(v.st.pick(trainSalt+101, 0, len(mountains))+i, len(mountains))]
}

// mountains draws those in view, the nearer in front of the farther.
func (v country) mountains() {
	for _, m := range v.sightings() {
		for n, q := range v.shape(m.i) {
			v.peak(q, m.x+float64(q.x*m.h), m.h, m.base, m.clear, v.salt+30+uint32(wrapMod(m.i, 4096)*8+n))
		}
	}
}

// peak draws one summit, its middle at x, h the height of its mountain and its foot at base,
// as far as it's clear of the haze. It's all in proportion to h, so a mountain far off is the
// same mountain, smaller.
func (v country) peak(q peak, x, h, base, clear float64, salt uint32) {
	mid, tall := roundInt(x), float64(q.h*h)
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
		crag := (chrNoise(float64(dx/h*16.5)+400, salt) - 0.5) * 0.06 * h * clampF(f*5, 0, 1)
		y0 := py + float64(tall*drop) + crag
		for y := int(y0); y < int(base); y++ {
			down := float64(y) - py
			depth := math.Max(0, down/tall)
			// Lit from the left by the moon as far as an edge that wanders down from the summit;
			// gullies run down both faces.
			edge := (chrNoise(float64(down/h*13.5)+40, salt+3) - 0.4) * 0.4 * h * depth
			u := dx / (math.Max(0, down) + float64(0.067*h)) * 1.32 * tall / wide
			n := chrNoise(float64(u*7)+float64(chrNoise2(float64(dx/h*7.5)+90, float64(down/h*7.5)+9, salt+5)*2.4)+60, salt+7)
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
			tone *= 0.45 + float64(0.55*clear) // dimmer in the haze, and gone from the foot up
			mist := clampF(float64(clear*1.7)-float64(depth*0.7), 0, 1)
			if mist <= 0 || !v.p.shows(at, y) {
				continue
			}
			// Dithered in place on the screen, like the soft edges of the picture, so the two
			// patterns never beat against each other as a mountain moves through them.
			if iceDither(at, y, dens*fade*fade*mist, 0x57B1) {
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
