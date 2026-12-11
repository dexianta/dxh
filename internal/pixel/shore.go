package pixel

import "math"

// /pixel shore — night on a beach, looking out to sea. A few swell lines roll in from the
// horizon; the nearest rises, steepens and breaks, its lip curling over where the break peels
// along it; a thin lace of foam slides up the dark sand and back, leaving a fading high-water
// line. Typing raises the surf. Enter lights the breaking crest electric blue, as
// dinoflagellates flash where the breaking water stirs them: the light runs along the crest,
// brightest at its leading edge, spills into the lace and fades.
//
// Like rain, it's a pure function of the clock: wave n reaches the break line when the wave
// clock passes n, so every crest, lip and lace is drawn from its own age u = clock − n.

const (
	shoreIdleRate = 1.0 / 3  // wave cycles per unit of drift (0.04 a tick: a wave every 75 ticks, 9 s, at rest)
	shoreTypeRate = 0.009    // wave cycles per dot typed (flat out, a wave every 3 s)
	shoreLambda   = 0.9      // swell spacing, in perspective depth units (the break line is at depth 1)
	shoreRise     = 0.45     // the share of a cycle a swell takes to rise into a breaker before the break line
	shoreBore     = 0.42     // the share of a cycle the broken wave takes from the break line to the waterline
	shoreSwash    = 0.8      // the share the lace takes to run up the sand and slide back
	shorePeel     = 0.3      // how long the break takes to peel from its peak out to the wave's ends
	shoreGlowRun  = 8.0      // how fast Enter's glow runs along the crest (dots a tick)
	shoreGlowTau  = 4.0      // how fast a stretch of glow fades once lit (ticks)
	shoreGlowSeed = 10.0     // the stretch (± dots) that lights at once, before the glow runs on
	shoreGlowEnd  = 18.0     // the glow is gone by the micro-event's end (ticks)
	shoreSpill    = 2.0      // ticks before the glow spills from the crest into the lace on the sand
	shoreGlint    = 0.07     // how often a stretch of the lace glints faintly blue at rest
	shoreFar      = 1.5      // swell lines closer than this to the horizon (dots) aren't drawn
	shoreGap      = 2.2      // nor those closer than this to the next one in
	shoreHorizonY = 0.36     // the horizon, as a share of the chat band from its top
	shoreBreakY   = 0.64     // the break line
	shoreWaterY   = 0.76     // the still waterline, where the sand starts
	shoreMaxWaves = 40       // safety cap on swell lines
	shoreSalt     = 0x5A0E00 // base salt for the shore's hashes
)

// shoreView is the shore's layout on the canvas, in dots.
type shoreView struct {
	w, top, bottom float64
	hz, yb, ys     float64 // horizon, break line, still waterline
	vx             float64 // where the swell lines converge, far out
	mx, my, rm     float64 // the moon (rm 0: no moon)
}

func shoreLayout(c *dotCanvas, an spaceAnchor, st ambientState) shoreView {
	v := shoreView{w: float64(c.w), top: an.chatTop, bottom: math.Min(an.chatBottom, float64(c.h)), vx: an.cx}
	h := v.bottom - v.top
	v.hz = math.Round(v.top + float64(h*shoreHorizonY))
	v.yb = v.top + float64(h*shoreBreakY)
	v.ys = v.top + float64(h*shoreWaterY)
	v.rm = clampF(float64(h*0.028), 2.5, 6)
	v.mx = clampF(an.cx+float64(an.r*(0.45+float64(0.15*st.vary(shoreSalt+1, 0)))), v.rm+2, v.w-v.rm-2)
	v.my = v.top + float64((v.hz-v.top)*0.4)
	if v.hz-v.top < 4*v.rm {
		v.rm = 0
	}
	return v
}

// shoreClock is the wave clock: whole numbers are waves reaching the break line.
func shoreClock(st ambientState) float64 {
	return float64(st.drift*shoreIdleRate) + float64(st.pos*shoreTypeRate)
}

// depth is wave age u's distance out, in perspective units: 1 at the break line and nearer.
func shoreDepth(u float64) float64 { return math.Max(1, 1-float64(u*shoreLambda)) }

// base is where wave age u sits (dots down the canvas): a swell line in perspective out at
// sea, the broken wave running in to the waterline, then the lace running up the sand (run
// dots at most) and sliding back.
func (v shoreView) base(u, run float64) float64 {
	switch {
	case u < 0:
		return v.hz + (v.yb-v.hz)/shoreDepth(u)
	case u < shoreBore:
		f := u / shoreBore
		return v.yb + float64((v.ys-v.yb)*float64(f*(1.2-float64(0.2*f))))
	}
	return v.ys + float64(run*math.Sin(shoreSwashPhase(u)*math.Pi))
}

// shoreSwashPhase runs 0 → 1 over the lace's run up the sand and back: quick up, slower back.
func shoreSwashPhase(u float64) float64 {
	s := clampF((u-shoreBore)/shoreSwash, 0, 1)
	if s < 0.4 {
		return s / 0.4 * 0.5
	}
	return 0.5 + float64((s-0.4)/0.6*0.5)
}

// shoreGlow is Enter's light: it starts at x0 and runs along the crest both ways, each stretch
// flaring as the glow reaches it and fading over a few ticks; dark again by the event's end.
type shoreGlow struct {
	on       bool
	x0, ac   float64
	run, max float64
}

func shoreGlowFor(st ambientState, an spaceAnchor, w float64) shoreGlow {
	if st.event <= 0 {
		return shoreGlow{}
	}
	// Each Enter lights its own stretch of crest, in the picture's span (an.cx ± an.r), as
	// rain's bolt strikes its own spot; a varied showing also runs it a little faster or slower.
	ek := st.eventKey()
	x0 := an.cx + float64((hash01(int(st.eventPos), st.mix(shoreSalt+2))-0.5)*float64(an.r*0.7))
	lo, hi := math.Max(w*0.04, an.cx-an.r), math.Min(w*0.96, an.cx+an.r)
	return shoreGlow{
		on:  true,
		x0:  clampF(x0, lo, hi),
		ac:  st.eventClock(),
		run: shoreGlowRun * (1 + float64(0.25*st.vary(shoreSalt+3, ek))),
		max: float64(an.r * 1.6), // the wave itself bounds where the light lands
	}
}

// at is the glow's level (0..1) at x, delay ticks behind the crest (the lace lights later).
func (g shoreGlow) at(x, delay float64) float64 {
	if !g.on {
		return 0
	}
	d := math.Abs(x - g.x0)
	if d > g.max {
		return 0
	}
	la := g.ac - delay - math.Max(0, d-shoreGlowSeed)/g.run // ticks since the glow reached x
	rise := clampF((la+0.5)/0.5, 0, 1)
	decay := math.Exp(-math.Max(la, 0) / shoreGlowTau)
	fade := 1 - shoreStep(shoreGlowEnd-5, shoreGlowEnd, g.ac)
	edge := shoreStep(g.max, g.max-12, d)
	return rise * decay * fade * edge
}

// shoreGlowLevel is the glow at its starting point: > 0 while Enter's light shows.
func shoreGlowLevel(st ambientState) float64 {
	g := shoreGlow{on: st.event > 0, ac: st.eventClock(), run: shoreGlowRun, max: 100}
	return g.at(0, 0)
}

// shoreWave is one wave's own shape, fixed for its life.
type shoreWave struct {
	x    float64 // its peak's offset from the vanishing point at the break line (it breaks there first)
	half float64 // its half-length at the break line
	run  float64 // how far its lace runs up the sand
	h    float64 // its crest's height as it breaks
	ph   float64 // its gentle undulation's phase
}

func (v shoreView) wave(n int, an spaceAnchor, st ambientState, e float64) shoreWave {
	hs := func(k uint32) float64 { return hash01(n, st.mix(shoreSalt+20+k)) }
	return shoreWave{
		x: float64((hs(0) - 0.5) * float64(an.r*0.5)),
		// (as wide as the picture's span allows: beside prose, its open column)
		half: math.Max(24, math.Min(float64(v.w*(0.2+float64(0.1*hs(1)))), float64(an.r*(0.65+float64(0.3*hs(1)))))),
		run:  math.Min(float64((v.bottom-v.top)*(0.065+float64(0.03*hs(2)))), v.bottom-v.ys-2),
		h:    3.5 + float64(1.5*hs(3)) + float64(1.5*e),
		ph:   float64(2 * math.Pi * hs(4)),
	}
}

func drawShoreField(c *dotCanvas, an spaceAnchor, st ambientState) {
	v := shoreLayout(c, an, st)
	if v.bottom-v.top < 12 {
		return
	}
	e := st.typedEnergy() // the surf follows typing, not Enter's surge
	clock := shoreClock(st)
	glow := shoreGlowFor(st, an, v.w)

	// put draws one dot of a feature Enter's glow can light (weight: how strongly; delay: how
	// many ticks behind the crest it lights). The glow only ever raises a dot's ink and recolours it.
	put := func(x, y int, ink uint8, mat pixelMat, weight, delay float64) {
		if weight > 0 && glow.on {
			g := float64(glow.at(float64(x), delay) * weight)
			switch {
			case g > 0.55:
				ink, mat = max(ink, inkNear), matShoreGlowHot
			case g > 0.25:
				ink, mat = max(ink, inkNear), matShoreGlow
			case g > 0.08:
				ink, mat = max(ink, inkMid), matShoreGlowDim
			}
		}
		c.use(mat)
		c.set(x, y, ink)
	}

	// The sky: a few faint stars and the moon.
	stars := int(v.w * (v.hz - v.top) / 1500)
	c.use(matShoreStar)
	for i := 0; i < stars; i++ {
		x := int(hash01(i, st.mix(shoreSalt+10)) * v.w)
		y := int(v.top + float64(hash01(i, st.mix(shoreSalt+11))*(v.hz-v.top-3)))
		if v.rm > 0 && math.Hypot(float64(x)-v.mx, float64(y)-v.my) < v.rm*2.5 {
			continue
		}
		c.set(x, y, inkFar)
	}
	if v.rm > 0 {
		c.use(matShoreMoon)
		c.disc(v.mx, v.my, v.rm, inkMid, nil)
	}
	// The sand: a scatter of grains, just enough to say it's there.
	c.use(matShoreSand)
	for y := int(v.ys) + 2; y < int(v.bottom); y++ {
		for x := 0; x < int(v.w); x++ {
			if hash01(x*7919+y*104729, st.mix(shoreSalt+12)) < 0.002 {
				c.set(x, y, inkFar)
			}
		}
	}
	// The glitter path: moonlight caught on the swell in a column under the moon.
	inGlitter := func(x, y float64) bool {
		return v.rm > 0 && math.Abs(x-v.mx) < float64(v.rm*1.5)+float64((y-v.hz)*0.3)
	}
	if v.rm > 0 {
		tk := float64(st.drift*25) + float64(st.pos*0.3) // about a tick a tick at rest
		c.use(matShoreGlitter)
		for i := 0; i < 8; i++ {
			fy := hash01(i, st.mix(shoreSalt+13))
			y := v.hz + 2 + float64((v.yb-v.hz-2)*float64(fy*fy))
			half := float64(v.rm*1.5) + float64((y-v.hz)*0.3)
			x := v.mx + float64((float64(2*hash01(i, st.mix(shoreSalt+14)))-1)*half)
			slot := int(math.Floor(tk/4 + float64(4*hash01(i, st.mix(shoreSalt+15)))))
			if hash01(i*131+slot, st.mix(shoreSalt+16)) < 0.4 {
				c.set(roundInt(x), roundInt(y), inkFar)
			}
		}
	}

	// Enter lights the breaking crest; if none is breaking just now, the next one rising.
	breaking := false
	n0 := int(math.Floor(clock))
	for n := n0 - 1; n <= n0+1; n++ {
		if u := clock - float64(n); u >= -shoreRise && u < shoreBore {
			breaking = true
		}
	}
	crestLit := func(u float64) float64 {
		if breaking {
			return shoreStep(-shoreRise-0.25, -shoreRise+0.1, u)
		}
		return shoreStep(-shoreRise-0.4, -shoreRise, u)
	}

waves:
	for n := n0 - 1; n <= n0+shoreMaxWaves; n++ {
		u := clock - float64(n)
		w := v.wave(n, an, st, e)
		switch {
		case u < -shoreRise: // a swell line rolling in
			z := shoreDepth(u)
			y := v.base(u, 0)
			if y-v.hz < shoreFar || float64((v.yb-v.hz)*shoreLambda)/float64(z*z) < shoreGap {
				break waves // the rest are further out still
			}
			v.drawSwell(put, n, u, w, y, z, e, crestLit(u), inGlitter)
		case u < shoreBore: // rising, breaking, running in
			v.drawBreaker(put, u, w, e, crestLit(u))
		case u < shoreBore+shoreSwash: // the lace on the sand
			v.drawLace(put, n, u, w, e, st.mix(shoreSalt+25))
		}
	}
}

type shorePut func(x, y int, ink uint8, mat pixelMat, weight, delay float64)

// drawSwell draws a swell line out at sea: a smooth, thin stroke, shorter the further out it
// is, converging on the vanishing point.
func (v shoreView) drawSwell(put shorePut, n int, u float64, w shoreWave, y, z, e, lit float64, inGlitter func(x, y float64) bool) {
	cx := v.vx + w.x/z
	half := float64(w.half*0.7) / z
	near := clampF((y-v.hz)/(v.yb-v.hz), 0, 1)
	amp := float64(1.2 * near)
	k := float64(0.025 * z)
	for x := int(cx - half); x <= int(cx+half); x++ {
		fx := float64(x)
		d := math.Abs(fx - cx)
		if d > half*0.85 && x%2 != 0 { // its ends thin out
			continue
		}
		yy := y + float64(amp*math.Sin(float64(fx*k)+w.ph))
		ink, mat := inkFar, matShoreSwellFar
		if near > 0.45 {
			mat = matShoreSwell
		}
		if near > 0.25 && inGlitter(fx, yy) {
			mat = matShoreGlitter
		}
		put(x, roundInt(yy), ink, mat, lit, 0)
		if near > 0.6 && d < float64(half*0.7)*shoreHeavy(e) { // a heavier swell stands a little taller
			put(x, roundInt(yy)+1, inkFar, matShoreSwellFar, 0, 0)
		}
	}
}

// drawBreaker draws the wave from the moment it rises out of the swell until it reaches the
// waterline: its crest stands up and steepens into a peak; from the peak the break peels out
// along it both ways, the lip pitching forward and down over the dark tube at each peel point
// and leaving a thin line of whitewater behind.
func (v shoreView) drawBreaker(put shorePut, u float64, w shoreWave, e, lit float64) {
	z := shoreDepth(u)
	y := v.base(u, 0)
	cx := v.vx + w.x/z
	half := float64(w.half*(0.75+float64(0.25*shoreStep(-shoreRise, 0, u)))) / z
	h := float64(w.h * shoreStep(-shoreRise, -0.05, u))
	peel := -1.0 // the broken stretch's half-width around the peak
	if u >= 0 {
		peel = float64(half*u) / shorePeel
	}
	lipLen := float64(1.6*h) + 3 // how far the lip throws, at its fullest
	if peel < float64(0.4*lipLen) {
		peel = -1 // the peak is still pitching: the break opens once it has room for both lips
	}
	lip := math.Min(lipLen, float64(peel*0.8))
	peak := shoreStep(-0.25, 0, u) // the crest steepens into a peak where it will break
	bright := u > -0.15            // and feathers white just before it breaks
	// height is the crest's height at distance d from the wave's middle (on the unbroken side).
	height := func(d float64) float64 {
		taper := shoreStep(half, half*0.75, d)
		from := math.Max(0, d-math.Max(peel, 0))
		return float64(h*taper) * (1 + float64(0.4*peak*math.Exp(-from/lipLen)))
	}
	for x := int(cx - half); x <= int(cx+half); x++ {
		fx := float64(x)
		d := math.Abs(fx - cx)
		if d < peel { // broken
			if d > peel-float64(lip*0.9) { // under the lip: the dark tube
				continue
			}
			// a thin line of whitewater, gently uneven
			yy := y + float64(1.4*shoreNoise(float64(fx*0.15)+float64(w.ph*10), shoreSalt+30))
			put(x, roundInt(yy), inkMid, matShoreFoam, lit, 0)
			if d < float64(half*0.8)*shoreHeavy(e) {
				put(x, roundInt(yy)-1, inkFar, matShoreLace, lit, 0)
			}
			continue
		}
		if d > half*0.85 && x%2 != 0 { // the ends thin out
			continue
		}
		yy := y - height(d) + float64(0.8*math.Sin(float64(fx*0.025)+w.ph))
		ink, mat := inkMid, matShoreSwell
		if bright && d < half*0.8 {
			ink, mat = inkNear, matShoreFoam
		}
		put(x, roundInt(yy), ink, mat, lit, 0)
		if d < float64(half*0.8)*shoreHeavy(e) { // heavier surf: a thicker crest
			put(x, roundInt(yy)+1, inkFar, matShoreSwell, lit, 0)
		}
	}
	if peel < 0 || peel >= half*0.85 {
		return
	}
	// The lip at each peel point: from the peak's top it pitches out over the broken side and
	// curls back under and down in one clean curve, the tube dark beneath it.
	for _, side := range []float64{-1, 1} {
		pp := cx + float64(side*peel)
		top := height(peel)
		if top < 2 {
			continue
		}
		wob := float64(0.8 * math.Sin(float64(pp*0.025)+w.ph))
		ry := float64(top * 0.5)
		steps := int(math.Ceil(float64(2 * (lip + top))))
		for i := 0; i <= steps; i++ {
			th := float64(0.82*math.Pi) * float64(i) / float64(steps)
			ax := pp - float64(side*float64(lip*math.Sin(th)))
			ay := y + wob - ry - float64(ry*math.Cos(th))
			put(roundInt(ax), roundInt(ay), inkNear, matShoreFoam, lit, 0)
		}
		// A wisp of spray off the lip.
		put(roundInt(pp-float64(side*2)), roundInt(y+wob-top-2), inkMid, matShoreFoam, lit, 0)
	}
}

// drawLace draws the wash on the sand: a thin scalloped line of foam that runs up, turns and
// slides back, thinning as it goes, and the faint high-water line it leaves, fading.
func (v shoreView) drawLace(put shorePut, n int, u float64, w shoreWave, e float64, glintSalt uint32) {
	s := shoreSwashPhase(u)
	cx := v.vx + w.x
	half := w.half
	back := (s - 0.5) / 0.5 // 0 as it turns, 1 when it's gone
	for x := int(cx - half); x <= int(cx+half); x++ {
		fx := float64(x)
		d := math.Abs(fx - cx)
		if d > half*0.85 && x%2 != 0 {
			continue
		}
		scallop := float64(1.8 * shoreNoise(float64(fx*0.1)+float64(w.ph*10), shoreSalt+31))
		// The high-water line: where the lace turned, shrinking away from its ends as it dries.
		if s > 0.5 && d < float64(half*(0.9-float64(0.9*back))) {
			put(x, roundInt(v.ys+w.run+scallop), inkFar, matShoreLace, 0.4, shoreSpill)
		}
		y := v.base(u, w.run) + scallop
		if s < 0.5 {
			mat := matShoreLace
			// Now and then a stretch of the lace glints faintly blue where it's stirred.
			if s > 0.05 && hash01(n*131+x/10, glintSalt) < shoreGlint {
				mat = matShoreGlowDim
			}
			put(x, roundInt(y), inkMid, mat, 0.8, shoreSpill)
			if d < float64(half*0.8)*shoreHeavy(e) {
				put(x, roundInt(y)-1, inkFar, matShoreLace, 0.6, shoreSpill)
			}
		} else if d < float64(half*(1-float64(0.6*back))) { // the backwash, shortening as it slides back
			put(x, roundInt(y), inkFar, matShoreLace, 0.6, shoreSpill)
		}
	}
}

// shoreNoise is smooth 1-D value noise in [0, 1), like noise1 but with every product that's
// added wrapped, so native and WebAssembly builds round it the same way (no fused multiply-add).
func shoreNoise(x float64, salt uint32) float64 {
	i := math.Floor(x)
	f := x - i
	a, b := hash01(int(i), salt), hash01(int(i)+1, salt)
	t := (1 - math.Cos(float64(f*math.Pi))) / 2
	return float64(a*(1-t)) + float64(b*t)
}

// shoreHeavy is how much of a line heavier surf doubles (0 calm … 1 heavy): it grows from
// the middle out as the throttle rises, so a keystroke lengthens it by a few dots rather than
// switching a whole row on.
func shoreHeavy(e float64) float64 { return shoreStep(0.35, 0.95, e) }

// shoreStep is smoothstep with its product-sum wrapped (see shoreNoise).
func shoreStep(e0, e1, x float64) float64 {
	t := clampF((x-e0)/(e1-e0), 0, 1)
	return t * t * (3 - float64(2*t))
}

// shoreReadout is the HUD figure: the sea state, calm swell up to heavy surf.
func shoreReadout(e float64) string {
	switch {
	case e < 0.15:
		return "swell · calm"
	case e < 0.45:
		return "swell · rising"
	case e < 0.8:
		return "surf · building"
	}
	return "surf · heavy"
}
