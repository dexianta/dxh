package pixel

import "math"

// /pixel shore — night on a beach, looking out to sea. Swell lines roll in from the horizon,
// the nearest wave breaks, peeling along its crest, and its foam washes up the dark sand and
// slides back. Typing raises the surf; Enter lights the breakers blue, as dinoflagellates
// flash where the breaking water shears them.
//
// Like rain, it's a pure function of the clock: wave n reaches the break line when the wave
// clock passes n, so every crest, lip and wash is drawn from its own age u = clock − n.

const (
	shoreIdleRate = 1.0 / 3  // wave cycles per unit of drift (0.04 a tick: a wave every 75 ticks, 9 s, at rest)
	shoreTypeRate = 0.009    // wave cycles per dot typed (flat out, a wave every 3 s)
	shoreLambda   = 0.9      // swell spacing, in perspective depth units (the break line is at depth 1)
	shoreBore     = 0.42     // the share of a cycle the whitewater takes from the break line to the waterline
	shoreSwash    = 0.8      // the share the wash takes to run up the sand and slide back
	shorePeel     = 0.2      // how long the break takes to peel from its first point out to the far edge
	shoreGlowRun  = 8.0      // how fast Enter's glow runs along the crest (dots a tick)
	shoreGlowTau  = 5.0      // how fast a stretch of glow fades once lit (ticks)
	shoreGlowSeed = 14.0     // the stretch (± dots) that lights at once, before the glow runs on
	shoreGlowEnd  = 18.0     // the glow is gone by the micro-event's end (ticks)
	shoreSpray    = 0.3      // the lip's spray density
	shoreGlint    = 0.07     // how often a stretch of the wash glints faintly blue at rest
	shoreFar      = 1.2      // crests closer than this to the horizon (dots) aren't drawn
	shoreSwellThr = 0.5      // a calm swell line's dash threshold (higher: sparser)
	shoreLaceThr  = 0.25     // the uprush's lace gaps
	shoreHorizonY = 0.36     // the horizon, as a share of the chat band from its top
	shoreBreakY   = 0.66     // the break line
	shoreWaterY   = 0.76     // the still waterline, where the sand starts
	shoreRunup    = 0.08     // how far a wash runs up the sand (share of the band), give or take
	shoreMaxWaves = 80       // safety cap on swell lines
	shoreSalt     = 0x5A0E00 // base salt for the shore's hashes
)

// shoreView is the shore's layout on the canvas, in dots.
type shoreView struct {
	w, top, bottom float64
	hz, yb, ys     float64 // horizon, break line, still waterline
	mx, my, rm     float64 // the moon (rm 0: no moon)
}

func shoreLayout(c *dotCanvas, an spaceAnchor, st ambientState) shoreView {
	v := shoreView{w: float64(c.w), top: an.chatTop, bottom: math.Min(an.chatBottom, float64(c.h))}
	h := v.bottom - v.top
	v.hz = math.Round(v.top + float64(h*shoreHorizonY))
	v.yb = v.top + float64(h*shoreBreakY)
	v.ys = v.top + float64(h*shoreWaterY)
	v.rm = clampF(h*0.028, 2.5, 6)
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

// shoreFront is where wave front of age u sits (dots down the canvas): a swell line in
// perspective out at sea (u < 0), the whitewater running in to the waterline, then the wash
// running up the sand and sliding back. run is how far up the sand this wave's wash gets.
func (v shoreView) shoreFront(u, run float64) float64 {
	switch {
	case u < 0:
		z := 1 - float64(u*shoreLambda)
		return v.hz + (v.yb-v.hz)/z
	case u < shoreBore:
		f := u / shoreBore
		return v.yb + float64((v.ys-v.yb)*float64(f*(1.2-0.2*f)))
	}
	s := math.Min(1, (u-shoreBore)/shoreSwash)
	// The uprush is quick, the backwash slower.
	if s < 0.4 {
		s = s / 0.4 * 0.5
	} else {
		s = 0.5 + (s-0.4)/0.6*0.5
	}
	return v.ys + float64(run*math.Sin(s*math.Pi))
}

// shoreGlow is Enter's light at x: it starts at x0 and runs along the crest both ways, each
// stretch flaring as the glow reaches it and fading over a few ticks; everything is dark again
// by the micro-event's end. 0 when there's no event.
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
	x0 := an.cx + float64((hash01(int(st.eventPos), st.mix(shoreSalt+2))-0.5)*an.r)
	lo, hi := math.Max(w*0.04, an.cx-an.r), math.Min(w*0.96, an.cx+an.r)
	return shoreGlow{
		on:  true,
		x0:  clampF(x0, lo, hi),
		ac:  st.eventClock(),
		run: shoreGlowRun * (1 + float64(0.25*st.vary(shoreSalt+3, ek))),
		max: an.r * 0.75,
	}
}

// at is the glow's level (0..1) at x.
func (g shoreGlow) at(x float64) float64 {
	if !g.on {
		return 0
	}
	d := math.Abs(x - g.x0)
	if d > g.max {
		return 0
	}
	la := g.ac - math.Max(0, d-shoreGlowSeed)/g.run // ticks since the glow reached x
	rise := clampF((la+1)/1.5, 0, 1)
	decay := math.Exp(-math.Max(la, 0) / shoreGlowTau)
	fade := 1 - smoothstep(shoreGlowEnd-5, shoreGlowEnd, g.ac)
	edge := smoothstep(g.max, g.max-15, d)
	return rise * decay * fade * edge
}

// shoreGlowLevel is the glow at its starting point: > 0 while Enter's light shows.
func shoreGlowLevel(st ambientState) float64 {
	g := shoreGlow{on: st.event > 0, ac: st.eventClock(), run: shoreGlowRun, max: 100}
	return g.at(0)
}

func drawShoreField(c *dotCanvas, an spaceAnchor, st ambientState) {
	v := shoreLayout(c, an, st)
	if v.bottom-v.top < 12 {
		return
	}
	e := st.energy()
	clock := shoreClock(st)
	glow := shoreGlowFor(st, an, v.w)
	sw := int(v.w)

	// put draws one dot of a feature that Enter's glow can light (weight: how hard the water
	// there is sheared, 0 for none). The glow only ever raises a dot's ink and recolours it.
	put := func(x, y int, ink uint8, mat pixelMat, weight float64) {
		if weight > 0 && glow.on {
			g := float64(glow.at(float64(x)) * weight)
			switch {
			case g > 0.45:
				ink, mat = max(ink, inkNear), matShoreGlowHot
			case g > 0.2:
				ink, mat = max(ink, inkNear), matShoreGlow
			case g > 0.06:
				ink, mat = max(ink, inkMid), matShoreGlowDim
			}
		}
		c.use(mat)
		c.set(x, y, ink)
	}

	// foam is lit where its grain falls under the density, blotched by slow noise: fixed to
	// the canvas, so foam sliding over it uncovers and covers dots rather than dragging a pattern.
	foamSalt, blotchSalt := st.mix(shoreSalt+26), st.mix(shoreSalt+27)
	foam := func(x, y int, dens float64) bool {
		b := noise2(float64(x)*0.09, float64(y)*0.3, blotchSalt)
		return hash01(x*7919+y*104729, foamSalt) < float64(dens*(0.4+1.2*b))
	}

	// The sky: a few faint stars and the moon.
	stars := int(v.w * (v.hz - v.top) / 700)
	c.use(matShoreStar)
	for i := 0; i < stars; i++ {
		x := int(hash01(i, st.mix(shoreSalt+10)) * v.w)
		y := int(v.top + hash01(i, st.mix(shoreSalt+11))*(v.hz-v.top-3))
		if v.rm > 0 && math.Hypot(float64(x)-v.mx, float64(y)-v.my) < v.rm*2.5 {
			continue
		}
		c.set(x, y, inkFar)
	}
	if v.rm > 0 {
		c.use(matShoreMoon)
		c.disc(v.mx, v.my, v.rm, inkMid, nil)
	}
	// The horizon: a faint dotted line.
	c.use(matShoreSwellFar)
	for x := 0; x < sw; x += 2 {
		c.set(x, int(v.hz), inkFar)
	}
	// The sand: a sparse, grainy dark texture that thickens towards you.
	c.use(matShoreSand)
	for y := int(v.ys) + 1; y < int(v.bottom); y++ {
		dens := 0.01 + 0.015*(float64(y)-v.ys)/(v.bottom-v.ys)
		for x := 0; x < sw; x++ {
			if hash01(x*7919+y*104729, st.mix(shoreSalt+12)) < dens {
				c.set(x, y, inkFar)
			}
		}
	}

	// The glitter path: moonlight caught on the swell in a column under the moon.
	inGlitter := func(x, y float64) bool {
		if v.rm == 0 {
			return false
		}
		return math.Abs(x-v.mx) < v.rm*1.5+float64((y-v.hz)*0.35)
	}
	if v.rm > 0 {
		tk := float64(st.drift*25) + float64(st.pos*0.3) // about one a tick at rest
		n := int((v.yb - v.hz) / 2.5)
		c.use(matShoreGlitter)
		for i := 0; i < n; i++ {
			fy := hash01(i, st.mix(shoreSalt+13))
			y := v.hz + 1 + float64((v.yb-v.hz-1)*fy*fy)
			half := v.rm*1.5 + float64((y-v.hz)*0.35)
			x := v.mx + float64((2*hash01(i, st.mix(shoreSalt+14))-1)*half)
			slot := int(math.Floor(tk/3 + 3*hash01(i, st.mix(shoreSalt+15))))
			if hash01(i*131+slot, st.mix(shoreSalt+16)) < 0.3 {
				c.set(roundInt(x), roundInt(y), inkFar)
			}
		}
	}

	// The waves, from the one whose wash is sliding back out to the swell near the horizon.
	n0 := int(math.Floor(clock))
	sprayH := 2 + 6*e
	for n := n0 - 1; n <= n0+shoreMaxWaves; n++ {
		u := clock - float64(n)
		if u > shoreBore+shoreSwash+shorePeel {
			continue
		}
		if u < 0 && v.shoreFront(u, 0)-v.hz < shoreFar {
			break
		}
		xp := v.w * (0.15 + 0.7*hash01(n, st.mix(shoreSalt+20))) // where this wave breaks first
		run := (v.bottom - v.top) * (shoreRunup * (0.8 + 0.4*hash01(n, st.mix(shoreSalt+21))))
		run = math.Min(run, v.bottom-v.ys-2)
		shape, dash, lace := st.mix(shoreSalt+22), st.mix(shoreSalt+23), st.mix(shoreSalt+24)
		for x := 0; x < sw; x++ {
			fx := float64(x)
			pd := shorePeel * math.Min(1, math.Abs(fx-xp)/(0.6*v.w))
			ul := u - pd                   // this stretch's age since it broke
			y := v.shoreFront(u-pd/2, run) // the whitewater reaches the shore first below the peak
			near := clampF((y-v.hz)/(v.yb-v.hz), 0, 1.5)
			y += float64(float64(3*near) * (noise1(float64(fx*0.02)+float64(n)*5.7, shape) - 0.5))
			iy := roundInt(y)
			nz := noise1(float64(fx*(0.03+0.12*(1-math.Min(1, near))))+float64(n)*3.7, dash)
			switch {
			case ul < -0.15: // the swell, rolling in
				// Far crests crowd together: thin them to a sparse texture, not a wall.
				gap := float64((v.yb-v.hz)*shoreLambda) / float64((1-float64(u*shoreLambda))*(1-float64(u*shoreLambda)))
				thr := shoreSwellThr + 0.2*(1-near) - 0.25*e + 0.32*(1-smoothstep(1.2, 4, gap))
				if nz < thr {
					continue
				}
				ink, mat, wt := inkFar, matShoreSwellFar, 0.0
				if near > 0.55 {
					mat, wt = matShoreSwell, 0.3
				}
				if near > 0.8 {
					ink = inkMid
				}
				if near > 0.25 && inGlitter(fx, y) { // (not on the crowded far crests: it clumps)
					ink, mat = max(ink, inkMid), matShoreGlitter
				}
				put(x, iy, ink, mat, wt)
				if near > 0.7 && e > 0.3 && nz > thr+0.15 { // a heavier swell: the near crests stand taller
					put(x, iy+1, inkFar, matShoreSwell, wt)
				}
			case ul < 0: // steepening as the seabed slows it
				f := (ul + 0.15) / 0.15
				if nz < shoreSwellThr-0.4*f-0.25*e {
					continue
				}
				put(x, iy, inkMid, matShoreSwell, 0.55)
				if e > 0.3 { // its face, darker below the crest
					put(x, iy+1, inkFar, matShoreSwell, 0.55)
				}
			case ul < 0.06: // the lip curls over and throws spray
				put(x, iy, inkNear, matShoreFoam, 1)
				for d := 1; d <= int(sprayH); d++ {
					if foam(x, iy-d, float64(shoreSpray*(1-float64(d)/(sprayH+1)))) {
						put(x, iy-d, inkMid, matShoreFoam, 1)
					}
				}
			case u < shoreBore+pd/2: // whitewater running in
				if nz > 0.12 {
					put(x, iy, inkNear, matShoreFoam, 0.9)
				}
				depth := 3 + 7*e + 10*math.Min(ul, 0.3)
				fade := 1 - 0.5*ul/shoreBore
				lit := 1 + 1.5*glow.at(fx) // Enter's light picks out more of the churned foam
				for d := 1; d <= int(depth); d++ {
					dens := float64((0.24+0.22*e)*fade*lit) * (1 - float64(d)/(depth+1))
					if foam(x, iy-d, dens) {
						put(x, iy-d, inkMid, matShoreFoam, 0.75)
					}
				}
			default: // the wash on the sand
				s := (u - pd/2 - shoreBore) / shoreSwash
				if s > 1 {
					continue
				}
				// The furthest reach leaves a fading lace line where it turned.
				if s > 0.4 {
					if mark := roundInt(v.ys + run + float64(2*(noise1(float64(fx*0.05)+float64(n)*2.3, lace)-0.5))); nz > 0.3+0.7*(s-0.4)/0.6 {
						put(x, mark, inkFar, matShoreLace, 0.3)
					}
				}
				if s < 0.4 { // the uprush: a lace front and a thin sheet of foam behind it
					if nz > shoreLaceThr {
						mat := matShoreLace
						// Now and then a stretch of the wash glints faintly blue where it's stirred.
						if hash01(n*131+x/10, st.mix(shoreSalt+25)) < shoreGlint && s > 0.05 {
							mat = matShoreGlowDim
						}
						put(x, iy, inkMid, mat, 0.7)
					}
					for yy := int(v.ys) + 1; yy < iy; yy++ {
						if foam(x, yy, 0.07+0.1*e) {
							put(x, yy, inkFar, matShoreLace, 0.6)
						}
					}
				} else if nz > 0.45 { // the backwash: the edge thins as it slides back
					put(x, iy, inkFar, matShoreLace, 0.5)
				}
			}
		}
	}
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
