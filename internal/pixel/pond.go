package pixel

import "math"

// /pixel pond: rain on a still pond at night, seen at a slant from the bank. The water is black
// but for what it mirrors: the moon, a round pale image that the ripples bend and break, and a
// little of the sky far off. Each drop that lands sends out a train of rings, the short waves
// running ahead of the long ones, and leaves calm water in the middle; rings cross and pass
// through each other. You see them best where they face you, so their near and far sides are
// bright and their flanks faint. Typing brings the rain on, from a drizzle of a few rings to a
// shower of many. Enter: a carp rises under the moon's side of the pond, and one wide train of
// rings spreads from where it rose, rocking the moon as it goes through.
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
	pondReach    = 0.21    // how far a ring spreads in 22 ticks at the bottom of the view (share of the water's depth)
	pondGate     = 0.12    // how softly a lane fades in as the rain grows
	pondInner    = 0.35    // how often a drop sends out a ring more
	pondStreak   = 0.35    // how often a falling drop shows as a faint streak
	pondGlintEnd = 3.2     // the carp has gone under again by this tick of the micro-event
	pondCarpEnd  = 17.0    // and its rings are gone by this one
)

// pondView is the pond's layout on the canvas, in dots.
type pondView struct {
	w, top, bottom float64
	bank, hz       float64 // the far bank, and the vanishing line just above it
	speed          float64 // how fast a ring spreads at the bottom of the view (dots a tick)
	mx             float64 // where the moon's image is (the moon itself is out of the picture, high up)
}

func pondLayout(c *dotCanvas, an spaceAnchor, st ambientState) pondView {
	v := pondView{w: float64(c.w), top: an.chatTop, bottom: math.Min(an.chatBottom, float64(c.h))}
	h := v.bottom - v.top
	v.bank = math.Round(v.top + float64(h*pondBankY))
	v.hz = v.bank - float64((v.bottom-v.bank)*pondVanish)
	v.speed = clampF(float64((v.bottom-v.bank)*pondReach), 10, 44) / 22
	v.mx = clampF(an.cx+float64(an.r*(0.4+float64(0.2*st.vary(pondSalt+1, 0)))), 6, v.w-6)
	return v
}

// scale is perspective at row y: 1 at the bottom of the view, shrinking to 0 at the vanishing
// line; flat is how squashed a circle on the water looks there (height over width).
func (v pondView) scale(y float64) float64 { return (y - v.hz) / (v.bottom - v.hz) }
func (v pondView) flat(y float64) float64  { return 0.1 + float64(0.3*v.scale(y)) }

// pondPlot sets dots on the water only, and never dims one: a brighter dot already there stays.
type pondPlot struct {
	c *dotCanvas
	v pondView
}

func (p pondPlot) dot(x, y int, ink uint8, mat pixelMat) {
	fy := float64(y)
	if fy <= p.v.bank || fy >= p.v.bottom || p.c.at(x, y) > ink {
		return
	}
	p.c.use(mat)
	p.c.set(x, y, ink)
}

// pondShade is how the water is drawn where it's that bright (0 dark … 1 the moon's own light).
func pondShade(in float64) (pixelMat, uint8) {
	switch {
	case in > .78:
		return matPondFlash, inkNear
	case in > .5:
		return matPondBig, inkMid
	case in > .3:
		return matPondRingNew, inkMid
	case in > .17:
		return matPondRing, inkFar
	}
	return matPondRingFar, inkFar
}

// pondTrain is one splash's rings: a train of waves spreading from (x, y).
type pondTrain struct {
	x, y, s, flat float64 // where, and the perspective there
	front         float64 // how far the first wave has got (dots across)
	gap           float64 // from the first crest to the next: they lengthen inwards, and as they go
	crests        int
	high          float64 // how steep they are now
	key           int
}

// crest is how far out the k-th wave is (0 the first), and how much of the train's height it has:
// most in the middle of the train.
func (tr *pondTrain) crest(k int) (r, share float64) {
	f := float64(k)
	r = tr.front - float64(tr.gap*(f+float64(.16*f*f)))
	mid := float64(float64(tr.crests-1) * .4)
	d := (f - mid) / (float64(tr.crests) * .55)
	return r, math.Exp(-float64(d * d))
}

// slope is how the water leans at (x, y), a dot of it: along x, and towards you.
func (tr *pondTrain) slope(x, y float64) (sx, sy float64) {
	dx, dy := x-tr.x, (y-tr.y)/tr.flat
	r := math.Sqrt(float64(dx*dx) + float64(dy*dy))
	last, _ := tr.crest(tr.crests - 1)
	if r > tr.front+tr.gap || r < last-tr.gap || r < .5 {
		return 0, 0
	}
	// Between crests the water rises and falls once.
	k := (tr.front - r) / tr.gap
	k = (math.Sqrt(1+float64(.64*math.Max(0, k))) - 1) / .32 // crest's spacing, undone
	if tr.front < r {
		k = (tr.front - r) / tr.gap
	}
	d := (k - float64(float64(tr.crests-1)*.4)) / (float64(tr.crests) * .55)
	lean := tr.high * math.Sin(2*math.Pi*k) * math.Exp(-float64(d*d))
	return float64(lean * dx / r), float64(lean * dy / r)
}

// draw draws the crests that show: bright where they face you or lean away, and faint at the
// flanks, breaking up there first as they flatten out.
func (tr *pondTrain) draw(p pondPlot, salt uint32) {
	for k := range tr.crests {
		r, share := tr.crest(k)
		if r < 1.5 {
			break
		}
		in := tr.high * share
		if in < .05 {
			continue
		}
		b := r * tr.flat
		n := max(12, int(math.Ceil(2*math.Pi*r*1.1)))
		n = (n + 7) / 8 * 8
		px, py := math.MinInt, math.MinInt
		for i := range n {
			th := 2 * math.Pi * float64(i) / float64(n)
			sn := math.Sin(th)
			x, y := roundInt(tr.x+float64(r*math.Cos(th))), roundInt(tr.y+float64(b*sn))
			if x == px && y == py {
				continue
			}
			px, py = x, y
			face := .3 + float64(.7*math.Abs(sn))
			if sn < 0 { // the far side leans away from the sky's light
				face *= .82
			}
			lit := in * face
			// A fading ring breaks up in places of its own, which spread with it.
			if lit < .16 && hash01((tr.key*8+k)*512+i*64/n, salt) > lit/.16 {
				continue
			}
			mat, ink := pondShade(lit)
			p.dot(x, y, ink, mat)
		}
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
	inner, vis bool    // it sends out a ring more; it shows as a streak as it falls
}

func drawPondField(c *dotCanvas, an spaceAnchor, st ambientState) {
	v := pondLayout(c, an, st)
	if v.bottom-v.bank < 12 {
		return
	}
	plot := pondPlot{c: c, v: v}
	drawPondGlints(plot, st)

	// The rings on the water now, and the drops still falling.
	var trains []pondTrain
	pondEach(v, st, func(d pondDrop, lvl float64) {
		trains = append(trains, d.train(v, lvl))
	}, func(d pondDrop) {
		fall := 14 + float64(12*v.scale(d.y))
		tip := d.y - float64(fall*-d.age)
		c.use(matPondStreak)
		if tip > v.top {
			c.lineF(d.x, math.Max(v.top, tip-2-float64(4*v.scale(d.y))), d.x, tip, inkFar)
		}
	})
	drawPondMoon(plot, st, trains)
	if tr, ok := pondRise(an, st, v); ok {
		trains = append(trains, tr)
		drawPondMoon(plot, st, trains) // scattered light on top: Enter only ever adds
	}
	breaks := st.mix(pondSalt + 18)
	for i := range trains {
		trains[i].draw(plot, breaks)
	}
	pondEach(v, st, func(d pondDrop, lvl float64) { d.splash(plot, v, lvl) }, func(pondDrop) {})
	drawPondCarp(plot, an, st, v)
}

// drawPondGlints is the sky on the water: short level gleams, thick by the far bank, where you
// look along the water, and soon gone nearer to. They come and go as the water stirs.
func drawPondGlints(p pondPlot, st ambientState) {
	v := p.v
	salt := st.mix(pondSalt + 2)
	tau := float64(st.drift * pondTicks)
	for i := range int(v.w * .3) {
		u := hash01(i, salt)
		y := v.bank + 1 + float64((v.bottom-v.bank)*.42*u*u*u)
		s := v.scale(y)
		x := hash01(i, salt+1) * v.w
		stir := math.Sin(math.Mod(float64(tau*(.02+float64(.03*hash01(i, salt+2)))), 2*math.Pi) + float64(7*hash01(i, salt+3)))
		long := (3 + float64(14*hash01(i, salt+4)*(1-u))) * (.6 + float64(.4*stir))
		mat := matPondBank
		if u < .35 {
			mat = matPondRingFar
		}
		for k := range int(long * (.6 + s)) {
			p.dot(int(x)+k, int(y), inkFar, mat)
		}
	}
}

// pondMoon is the moon's image on the water: where its middle is, and how big.
func (v pondView) moon() (x, y, r float64) {
	h := v.bottom - v.bank
	return v.mx, v.bank + float64(h*.3), clampF(h*.075, 5, 21)
}

// pondSeas are the moon's dark patches, on a disc of radius 1: where, and how big.
var pondSeas = [...][3]float64{{-.34, -.38, .3}, {.2, -.42, .24}, {.42, -.05, .26}, {-.5, .06, .32}, {.02, .1, .2}, {.24, .5, .16}}

// pondMirror is the moon's image at one moment, on water that is never quite still: long low
// swells cut it into level bands, which slide a little from side to side, and break it up nearer
// to you, where a row of the water sees more of the sky.
type pondMirror struct {
	x, y, r float64
	a, b, d float64 // the swells
}

func pondMirrorFor(v pondView, st ambientState) pondMirror {
	tau := float64(st.drift * pondTicks)
	at := func(rate, from float64) float64 { return math.Mod(float64(tau*rate), 2*math.Pi) + from }
	m := pondMirror{a: at(.13, 0), b: at(.057, 2), d: at(.09, 4)}
	m.x, m.y, m.r = v.moon()
	return m
}

// at is how bright the image is at (x, y): 0 for the dark water round it.
func (m *pondMirror) at(x, y float64) float64 {
	down := (y - m.y) / m.r // -1.1 its top … 1.1 its foot, and the glitter below
	if down < -1.1 || down > 3.4 {
		return 0
	}
	near := smoothstep(-.4, 2.2, down)
	band := math.Sin(float64(y*.95) - m.a + float64(.9*math.Sin(float64(y*.23)+m.b)))
	if band < float64(1.5*near)-1.12 { // a slope that shows dark sky instead
		return 0
	}
	x -= m.x + float64((.5+float64(3.2*near))*math.Sin(float64(y*.41)-m.d)) + float64((.4+near)*band)
	half := 0.
	if q := down / 1.1; q < 1 {
		half = m.r * math.Sqrt(1-float64(q*q))
	}
	half = math.Max(half, float64(m.r*.62*math.Exp(-float64(.75*math.Max(0, down-.6))))*(.45+float64(.55*band)))
	if math.Abs(x) > half {
		return 0
	}
	in := .92 - float64(.3*near)
	if down < 1 {
		for _, s := range pondSeas {
			ex, ey := (x/m.r-s[0])/s[2], (down/1.1-s[1])/s[2]
			in -= float64(.42 * math.Exp(-1.3*(float64(ex*ex)+float64(ey*ey))))
		}
	}
	return in
}

// drawPondMoon is the moon mirrored in the water. Every dot of the water shows whatever lies the
// way it leans, so a ripple going through bends the image and scatters it.
func drawPondMoon(p pondPlot, st ambientState, trains []pondTrain) {
	m := pondMirrorFor(p.v, st)
	wide := m.r * 2
	var near []*pondTrain
	for i := range trains {
		tr := &trains[i]
		if a := tr.front + tr.gap; math.Abs(tr.x-m.x) < a+wide && math.Abs(tr.y-m.y) < float64(a*tr.flat)+float64(3.4*m.r) {
			near = append(near, tr)
		}
	}
	for y := math.Ceil(m.y - float64(1.8*m.r)); y <= m.y+float64(3.6*m.r); y++ {
		for x := math.Ceil(m.x - wide); x <= m.x+wide; x++ {
			sx, sy := 0., 0.
			for _, tr := range near {
				px, py := tr.slope(x, y)
				sx += px
				sy += py
			}
			in := m.at(x+float64(sx*m.r*1.1), y+float64(sy*m.r*1.7))
			switch gx, gy := int(x), int(y); {
			case in > .7:
				p.dot(gx, gy, inkNear, matPondFlash)
			case in > 0 && evenNoise(gx, gy) < float64(1.5*in)-.05:
				p.dot(gx, gy, inkMid, matPondBig)
			}
		}
	}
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

// train is the drop's rings now (lvl: how fully its lane is falling). They spread at a steady
// speed and flatten as they widen; a bigger drop (one with longer to live) sends out more.
func (d pondDrop) train(v pondView, lvl float64) pondTrain {
	s := v.scale(d.y)
	f := d.age / d.life
	big := (d.life - pondLifeMin) / (pondLifeMax - pondLifeMin)
	tr := pondTrain{x: d.x, y: d.y, s: s, flat: v.flat(d.y), front: v.speed * s * d.age, key: d.id, crests: 2}
	if big > .35 {
		tr.crests = 3
	}
	if d.inner {
		tr.crests++
	}
	tr.gap = math.Max(2.6, float64(s*(3.4+float64(3.6*f)+float64(2*big))))
	tr.high = lvl * (.62 + float64(.3*big)) * math.Pow(1-f, 1.15)
	return tr
}

// splash is the drop going in: a crown, then a jet out of the middle with a bead on top.
func (d pondDrop) splash(p pondPlot, v pondView, lvl float64) {
	if d.age > 3.4 || lvl < .4 {
		return
	}
	s := v.scale(d.y) * (.6 + float64(.6*(d.life-pondLifeMin)/(pondLifeMax-pondLifeMin)))
	x, y := roundInt(d.x), roundInt(d.y)
	switch {
	case d.age < 1:
		p.dot(x, y, inkNear, matPondSplash)
		if w := roundInt(float64(3 * s * (.5 + d.age))); w > 0 && s > .35 {
			up := roundInt(float64(2 * s))
			p.dot(x-w, y-up, inkMid, matPondRingNew)
			p.dot(x+w, y-up, inkMid, matPondRingNew)
		}
	case s > .4:
		t := (d.age - 1) / 2.4
		up := roundInt(float64(9 * s * 4 * t * (1 - t)))
		for k := 0; k <= up/2; k++ {
			p.dot(x, y-k, inkMid, matPondRingNew)
		}
		p.dot(x, y-up, inkNear, matPondSplash)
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
	x := v.mx + float64((hash01(seed, st.mix(pondSalt+30))-0.5)*float64(an.r*0.9)) // near the moon, whose light its rings scatter
	y := v.bank + float64((v.bottom-v.bank)*(0.4+float64(0.32*hash01(seed, st.mix(pondSalt+31)))))
	cp := pondCarp{x: clampF(x, lo, hi), y: y, dir: 1, tilt: 0.25 * st.vary(pondSalt+32, ek)}
	if hash01(seed, st.mix(pondSalt+33)) < 0.5 {
		cp.dir = -1
	}
	cp.s = math.Max(0.3, v.scale(y))
	return cp
}

// pondRise is the rings the carp sends out: a wide steep train, gone by the event's end.
func pondRise(an spaceAnchor, st ambientState, v pondView) (tr pondTrain, ok bool) {
	ac := st.eventClock()
	if st.event <= 0 || ac < .4 || ac >= pondCarpEnd {
		return tr, false
	}
	cp := pondCarpFor(st, an, v)
	g := ac / pondCarpEnd
	reach := clampF(float64((v.bottom-v.bank)*.95), 44, 170) * cp.s
	// It spreads across the picture beside the prose (an.cx ± an.r), not under the chat text.
	reach = math.Max(24*cp.s, math.Min(reach, math.Min(cp.x-(an.cx-an.r), an.cx+an.r-cp.x)))
	tr = pondTrain{x: cp.x, y: cp.y, s: cp.s, flat: v.flat(cp.y), front: float64(reach * g), crests: 5, key: int(st.eventPos)}
	tr.gap = math.Max(3, float64(cp.s*(6+float64(5*g))))
	tr.high = 1.15 * math.Pow(1-g, .8)
	return tr, true
}

// drawPondCarp is Enter: a carp rises to feed. Its back breaks the surface for an instant as it
// rolls, a thin silver arc, and the water it threw up falls back in.
func drawPondCarp(p pondPlot, an spaceAnchor, st ambientState, v pondView) {
	ac := st.eventClock()
	if st.event <= 0 || ac >= pondGlintEnd {
		return
	}
	cp := pondCarpFor(st, an, v)
	roll := math.Sin(math.Pi * (ac + .5) / (pondGlintEnd + .5))
	half := (3 + float64(10*cp.s)) * (.6 + float64(.4*roll))
	at := float64(cp.dir * (ac - 1) * 3 * cp.s) // it goes forward as it rolls
	n := int(2 * half)
	for k := 0; k <= n; k++ {
		u := float64(2*float64(k)/float64(max(1, n))) - 1
		up := float64((1 - float64(u*u)) * half * .5 * roll)
		x, y := roundInt(cp.x+at+float64(u*half)), cp.y-up+float64(cp.tilt*u*half)
		p.dot(x, roundInt(y), inkNear, matPondCarp)
		if up > 1.6 && k%2 == 0 {
			p.dot(x, roundInt(y)+1, inkNear, matPondFlash)
		}
	}
	for k := range 5 { // drops off its back
		t := ac / pondGlintEnd
		side := float64(k)/2 - 1
		p.dot(roundInt(cp.x+at+float64(side*half*(1+t))), roundInt(cp.y-float64(half*(.5+float64(1.8*t*(1-t))+float64(.25*hash01(k, 7))))), inkNear, matPondFlash)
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
