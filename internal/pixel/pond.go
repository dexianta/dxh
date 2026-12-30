package pixel

import "math"

// /pixel pond — rain on a still pond at night, seen at a slant from the bank. Each drop that
// lands sends out one thin ring (now and then a faint second ring inside it) that spreads at a
// steady speed and fades as it widens; rings cross and pass through each other. Typing brings
// the rain on, from a drizzle of a few rings to a shower of many. Enter: a carp rises, a silver
// flank turning just under the surface, and one wide bright ring spreads from where it rose.
//
// Like rain, it's a pure function of the clock. The drops come from lanes: lane i drops again
// every period ticks of real time (drift), each drop at its own spot, and the rain's intensity
// decides which lanes are falling. A ring's size and fade go by its age in real time only, so
// typing changes how many rings there are, never how fast they spread.

const (
	pondSalt     = 0x90DD00 // base salt for the pond's hashes
	pondTicks    = 1 / warpIdleDrift
	pondWrap     = 1 << 20 // the real-time clock wraps (in ticks: about 35 hours)
	pondBankY    = 0.13    // the far bank, as a share of the chat band from its top
	pondVanish   = 0.16    // the vanishing line sits this share of the water's depth above the bank
	pondLaneArea = 380.0   // dots² of water per lane
	pondMaxLanes = 200     // safety cap on lanes
	pondLifeMin  = 12.0    // a ring's life, in ticks (small drops)
	pondLifeMax  = 22.0    // … and big drops
	pondReach    = 0.17    // how far a ring spreads in 22 ticks at the bottom of the view (share of the water's depth)
	pondGate     = 0.12    // how softly a lane fades in as the rain grows
	pondInner    = 0.35    // how often a drop sends a faint second ring inside the first
	pondStreak   = 0.35    // how often a falling drop shows as a faint streak
	pondBreak    = 0.3     // a ring this faint starts breaking up into dashes
	pondSegs     = 48      // segments in a ring's outline (fixed, so a fading ring's dashes hold still)
	pondGlintEnd = 2.6     // the carp's glint is gone by this tick of the micro-event, and its ring sets out
	pondCarpEnd  = 17.0    // the carp's ring is gone by this tick
)

// pondView is the pond's layout on the canvas, in dots.
type pondView struct {
	w, top, bottom float64
	bank, hz       float64 // the far bank, and the vanishing line just above it
	speed          float64 // how fast a ring spreads at the bottom of the view (dots a tick)
	mx             float64 // the moon's reflection (the moon is out of the picture, high up)
}

func pondLayout(c *dotCanvas, an spaceAnchor, st ambientState) pondView {
	v := pondView{w: float64(c.w), top: an.chatTop, bottom: math.Min(an.chatBottom, float64(c.h))}
	h := v.bottom - v.top
	v.bank = math.Round(v.top + float64(h*pondBankY))
	v.hz = v.bank - float64((v.bottom-v.bank)*pondVanish)
	v.speed = clampF(float64((v.bottom-v.bank)*pondReach), 10, 34) / 22
	v.mx = clampF(an.cx+float64(an.r*(0.4+float64(0.2*st.vary(pondSalt+1, 0)))), 6, v.w-6)
	return v
}

// scale is perspective at row y: 1 at the bottom of the view, shrinking to 0 at the vanishing
// line; flat is how squashed a circle on the water looks there (height over width).
func (v pondView) scale(y float64) float64 { return (y - v.hz) / (v.bottom - v.hz) }
func (v pondView) flat(y float64) float64  { return 0.1 + float64(0.3*v.scale(y)) }

// glitter is the half-width of the moon's broken reflection at row y.
func (v pondView) glitter(y float64) float64 { return 1.5 + float64(6*v.scale(y)) }

// pondPlot sets dots on the water only, and never dims one: a brighter dot already there stays.
type pondPlot struct {
	c    *dotCanvas
	v    pondView
	moon bool // rings crossing the moon's reflection catch its light
}

func (p pondPlot) dot(x, y int, ink uint8, mat pixelMat) {
	fy := float64(y)
	if fy <= p.v.bank || fy >= p.v.bottom || p.c.at(x, y) > ink {
		return
	}
	if p.moon && ink >= inkMid && mat == matPondRing && math.Abs(float64(x)-p.v.mx) < p.v.glitter(fy) {
		mat = matPondGlint
	}
	p.c.use(mat)
	p.c.set(x, y, ink)
}

// line is a 1-dot Bresenham line through dot.
func (p pondPlot) line(x0, y0, x1, y1 float64, ink uint8, mat pixelMat) {
	ax, ay, bx, by := roundInt(x0), roundInt(y0), roundInt(x1), roundInt(y1)
	dx, dy := absInt(bx-ax), -absInt(by-ay)
	sx, sy := 1, 1
	if ax > bx {
		sx = -1
	}
	if ay > by {
		sy = -1
	}
	err := dx + dy
	for {
		p.dot(ax, ay, ink, mat)
		if ax == bx && ay == by {
			return
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			ax += sx
		}
		if e2 <= dx {
			err += dx
			ay += sy
		}
	}
}

// ellipse draws a ring on the water: centre (cx, cy), half-width a, half-height b, from angle
// a0 for span radians (2π: the whole ring). dens < 1 dashes it, keyed to the ring's own
// segments (key), so a fading ring's gaps spread with it rather than crawl.
func (p pondPlot) ellipse(cx, cy, a, b, a0, span float64, ink uint8, mat pixelMat, dens float64, key int, salt uint32) {
	if a < 1.5 {
		return
	}
	b = math.Max(b, 1) // at least three dot rows, so a far ring still reads as a ring
	segs := pondSegs
	if span < 2*math.Pi {
		segs = max(4, int(float64(pondSegs)*span/(2*math.Pi)))
	}
	px, py := 0.0, 0.0
	for k := 0; k <= segs; k++ {
		th := a0 + float64(span*float64(k)/float64(segs))
		x, y := cx+float64(a*math.Cos(th)), cy+float64(b*math.Sin(th))
		if k > 0 && (dens >= 1 || hash01(key*64+k, salt) < dens) {
			p.line(px, py, x, y, ink, mat)
		}
		px, py = x, y
	}
}

// pondVelBack is the throttle back then, ago ticks before now, had nobody typed since: friction
// run backwards (it only overestimates, since typing and Enter only ever add). It lets a ring
// born in a shower live out its life as the shower eases, rather than vanish mid-spread.
func pondVelBack(vel, ago float64) float64 {
	if vel <= 0 || ago <= 0 {
		return vel
	}
	k := pixelDrag / (1 - pixelFriction)
	return math.Min(MaxVel, float64((vel+k)*math.Pow(pixelFriction, -ago))-k)
}

// pondIntensity is how hard it's raining at the typing throttle vel (st.typed, not Enter's surge): a drizzle at rest, a shower flat out.
func pondIntensity(vel float64) float64 {
	return 0.1 + float64(0.9*smoothstep(0, MaxVel*0.85, vel))
}

// pondDrop is one drop of lane i: where it lands and when.
type pondDrop struct {
	id         int
	x, y       float64
	age, life  float64 // ticks since it landed (negative: still falling); its ring's life
	inner, vis bool    // a second ring inside the first; a visible streak as it falls
}

func drawPondField(c *dotCanvas, an spaceAnchor, st ambientState) {
	v := pondLayout(c, an, st)
	if v.bottom-v.bank < 12 {
		return
	}
	plot := pondPlot{c: c, v: v, moon: true}
	tau := wrapModF(float64(st.drift*pondTicks), pondWrap) // real time, in ticks
	sw := int(v.w)

	// The far bank: a faint dotted line with a gentle lie to it.
	bankSalt := st.mix(pondSalt + 2)
	c.use(matPondBank)
	for x := 0; x < sw; x += 4 {
		y := v.bank - math.Round(float64(2*noise1(float64(x)*0.025, bankSalt)))
		c.set(x, int(y), inkFar)
	}

	// The moon's reflection: a few short dashes under where the moon would be, brightest by the
	// far bank and dying away towards you, each one breaking up and re-forming now and then.
	rows := int((v.bottom - v.bank) / 9)
	wob, brk := st.mix(pondSalt+3), st.mix(pondSalt+4)
	for j := 0; j < rows; j++ {
		f := (float64(j) + 0.5) / float64(rows)
		y := v.bank + 2 + float64((v.bottom-v.bank)*0.5*math.Pow(f, 1.4))
		s := v.scale(y)
		ph := float64(tau*0.025) + float64(j)*1.7
		if slot := int(math.Floor(float64(tau/14) + float64(5*hash01(j, brk)))); hash01(j*131+slot, brk) < 0.25+float64(0.5*f) {
			continue // broken by a passing ripple
		}
		hw := v.glitter(y) * (1 - float64(0.6*f)) * (0.3 + float64(0.7*noise1(ph, wob)))
		off := float64(2*s) * (noise1(float64(ph*0.7)+40, wob) - 0.5) * 2
		if hw < 1 {
			continue
		}
		plot.line(v.mx+off-hw, y, v.mx+off+hw, y, inkFar, matPondMoon)
	}

	// The drops.
	dashS := st.mix(pondSalt + 18)
	pondEach(v, st, func(d pondDrop, lvl float64) {
		drawPondRing(plot, d, lvl, v, dashS)
	}, func(d pondDrop) { // still falling: a few show, faintly
		fall := 12 + float64(10*v.scale(d.y))
		tip := d.y - float64(fall*-d.age)
		c.use(matPondStreak)
		y0 := math.Max(v.top, tip-4)
		if tip > v.top {
			c.lineF(d.x-float64(0.25*(tip-y0)), y0, d.x, tip, inkFar)
		}
	})

	drawPondCarp(plot, an, st, v)
}

// pondEach goes through the drops, lane by lane: each ring on the water now (lvl: how fully its
// lane is falling), and each drop about to land that shows as it falls (its age below 0).
func pondEach(v pondView, st ambientState, ring func(d pondDrop, lvl float64), falling func(d pondDrop)) {
	tau := wrapModF(float64(st.drift*pondTicks), pondWrap) // real time, in ticks
	n := int(math.Min(pondMaxLanes, v.w*(v.bottom-v.bank)/pondLaneArea))
	gate, lifeS, gapS, phaseS := st.mix(pondSalt+10), st.mix(pondSalt+11), st.mix(pondSalt+12), st.mix(pondSalt+13)
	xs, ys, innerS, streakS := st.mix(pondSalt+14), st.mix(pondSalt+15), st.mix(pondSalt+16), st.mix(pondSalt+17)
	drop := func(i int, k, thr, age, life float64) pondDrop {
		id := i*104729 + int(wrapModF(k, pondWrap))*7919
		d := pondDrop{id: id, age: age, life: life}
		// Where it lands across the pond: the lanes falling at any intensity start out evenly
		// spread (their thresholds are), and each drop steps on by the golden ratio from the
		// last, give or take, so the rings land all over rather than bunching by chance.
		u := float64(float64(thr+0.1)*6.25) + float64(wrapModF(k, pondWrap)*0.6180339887) + float64(0.12*(hash01(id, xs)-0.5))
		d.x = wrapModF(u, 1) * v.w
		d.y = v.bank + 3 + float64((v.bottom-v.bank-5)*math.Pow(hash01(id, ys), 0.75))
		d.inner = hash01(id, innerS) < pondInner
		d.vis = hash01(id, streakS) < pondStreak
		return d
	}
	for i := 0; i < n; i++ {
		// Lanes join the rain at evenly spread thresholds (a golden-ratio sequence), so every
		// showing has as many drops falling at rest; which lanes those are varies.
		thr := wrapModF(float64(float64(i)*0.6180339887)+hash01(0, gate), 1) - 0.1
		life := pondLifeMin + float64((pondLifeMax-pondLifeMin)*wrapModF(float64(float64(i)*0.5698402910)+hash01(0, lifeS), 1))
		period := life * (1.3 + float64(1.7*wrapModF(float64(float64(i)*0.4142135624)+hash01(0, gapS), 1)))
		// Phases spread evenly too (a second low-discrepancy sequence), so the rain is never
		// bunched in time: any moment, a fresh one included, has its share of rings.
		t := tau + float64(period*wrapModF(float64(float64(i)*0.7548776662)+hash01(0, phaseS), 1))
		k := math.Floor(t / period)
		age := t - float64(k*period)
		// This lane's current ring, if it was raining hard enough when it landed.
		if age < life {
			lvl := smoothstep(thr, thr+pondGate, pondIntensity(pondVelBack(st.typed, age)))
			if lvl > 0 {
				ring(drop(i, k, thr, age, life), lvl)
			}
		}
		// The next drop, falling (only a few show at all, faintly).
		if ahead := period - age; ahead < 1.6 {
			if lvl := smoothstep(thr, thr+pondGate, pondIntensity(st.typed)); lvl > 0.5 {
				if d := drop(i, k+1, thr, -ahead, life); d.vis {
					falling(d)
				}
			}
		}
	}
}

// drawPondRing draws a drop's ring at its age: a bright point as it lands, then one thin ring
// spreading at a steady speed and fading as it widens (lvl: how fully its lane is falling).
func drawPondRing(p pondPlot, d pondDrop, lvl float64, v pondView, dashS uint32) {
	s := v.scale(d.y)
	if d.age < 0.9 && lvl > 0.4 { // the impact: a tiny bright point for an instant
		p.dot(roundInt(d.x), roundInt(d.y), inkNear, matPondSplash)
	}
	f := d.age / d.life
	b := lvl * math.Pow(1-f, 1.1)
	a := v.speed * s * d.age
	ring := func(a, b float64, key int) {
		ink, mat, dens := inkMid, matPondRing, 1.0
		switch {
		case b > 0.6:
			mat = matPondRingNew
		case b > 0.4:
		case b > pondBreak:
			ink, mat = inkFar, matPondRingFar
		default: // widening further, it breaks up into dashes and is gone
			ink, mat, dens = inkFar, matPondRingFar, b/pondBreak
		}
		p.ellipse(d.x, d.y, a, a*v.flat(d.y), 0, 2*math.Pi, ink, mat, dens, key, dashS)
	}
	ring(a, b, d.id)
	if d.inner {
		if ai := a - math.Max(2, float64(5*s)); ai > 1.2 {
			ring(ai, b*0.5, d.id+1)
		}
	}
}

// pondCarp is where an Enter's carp rises, and how it turns.
type pondCarp struct {
	x, y, s float64 // where, and the perspective scale there
	dir     float64 // which way it turns (+1 or -1)
	tilt    float64 // the glint's angle off the horizontal
}

func pondCarpFor(st ambientState, an spaceAnchor, v pondView) pondCarp {
	seed := int(st.eventPos)
	ek := st.eventKey()
	lo, hi := math.Max(v.w*0.06, an.cx-an.r), math.Min(v.w*0.94, an.cx+an.r)
	x := an.cx + float64((hash01(seed, st.mix(pondSalt+30))-0.5)*float64(an.r*0.8))
	y := v.bank + float64((v.bottom-v.bank)*(0.4+float64(0.32*hash01(seed, st.mix(pondSalt+31)))))
	cp := pondCarp{x: clampF(x, lo, hi), y: y, dir: 1, tilt: 0.25 * st.vary(pondSalt+32, ek)}
	if hash01(seed, st.mix(pondSalt+33)) < 0.5 {
		cp.dir = -1
	}
	cp.s = math.Max(0.3, v.scale(y))
	return cp
}

// drawPondCarp is Enter: a carp rises to feed. For an instant its silver flank flashes as it
// turns just under the surface (a short bright curved stroke that rolls over as it turns), a
// faint swirl marks where it went down, and one wide bright ring spreads out and fades.
func drawPondCarp(p pondPlot, an spaceAnchor, st ambientState, v pondView) {
	if st.event <= 0 {
		return
	}
	ac := st.eventClock()
	cp := pondCarpFor(st, an, v)
	p.moon = false
	half := 4 + float64(9*cp.s) // half the flank's length

	// The glint: one thin bent stroke whose bend rolls over as the fish turns, shortening as
	// it dives; bright for an instant, then dimming, gone before the ring sets out.
	if ac < pondGlintEnd {
		mat, ink := matPondCarp, inkNear
		if ac > pondGlintEnd-0.8 {
			mat, ink = matPondRingNew, inkMid
		}
		roll := math.Cos(ac * math.Pi / 3.2)
		l := half * (1 - float64(0.35*smoothstep(0.8, pondGlintEnd, ac)))
		ca, sa := math.Cos(cp.tilt), math.Sin(cp.tilt)
		px, py := 0.0, 0.0
		const n = 24
		for k := 0; k <= n; k++ {
			u := float64(2*float64(k)/n) - 1 // -1 … 1 along the flank
			lx := cp.dir * l * u
			ly := -float64(float64(roll*l*0.4) * (1 - u*u))
			x := cp.x + float64(lx*ca) - float64(ly*sa)
			y := cp.y + float64(lx*sa) + float64(ly*ca)
			if k > 0 {
				p.line(px, py, x, y, ink, mat)
			}
			px, py = x, y
		}
	}
	// The swirl where it went down: two faint short arcs winding round inside the ring.
	if ac > pondGlintEnd && ac < 6.5 {
		r := half*0.6 + float64(0.7*(ac-pondGlintEnd))
		th := cp.dir * float64(0.9*ac)
		for j := 0; j < 2; j++ {
			p.ellipse(cp.x, cp.y, r, r*v.flat(cp.y), th+float64(j)*math.Pi, 1.3, inkFar, matPondRingFar, 1, 0, 0)
		}
	}
	// The ring: one wide bright ring spreading from where it rose, once the glint has gone,
	// and gone itself by the event's end.
	if ac > pondGlintEnd && ac < pondCarpEnd {
		g := (ac - pondGlintEnd) / (pondCarpEnd - pondGlintEnd)
		reach := clampF(float64((v.bottom-v.bank)*0.95), 44, 150) * cp.s
		// It spreads across the picture beside the prose (an.cx ± an.r), not under the chat text.
		reach = math.Max(half*2, math.Min(reach, math.Min(cp.x-(an.cx-an.r), an.cx+an.r-cp.x)))
		a := half + float64((reach-half)*g)
		ink, mat, dens := inkNear, matPondFlash, 1.0
		switch {
		case g < 0.22:
		case g < 0.5:
			mat = matPondBig
		case g < 0.78:
			ink, mat = inkMid, matPondBig
		default:
			ink, mat, dens = inkFar, matPondRingFar, 1-(g-0.78)/0.22
		}
		p.ellipse(cp.x, cp.y, a, a*v.flat(cp.y), 0, 2*math.Pi, ink, mat, dens, int(st.eventPos), st.mix(pondSalt+34))
	}
}

// pondReadout is the HUD figure: how hard it's raining on the pond.
func pondReadout(st ambientState) string {
	switch e := st.typedEnergy(); { // typing brings the rain, not Enter's surge
	case e < 0.1:
		return "pond · still"
	case e < 0.45:
		return "pond · drizzle"
	case e < 0.8:
		return "pond · rain"
	}
	return "pond · shower"
}
