package pixel

import "math"

// Drawing the chirp: the grid of space and its waves, the holes (shadows, photon rings, the
// flash), and the strain strip along the bottom. Physical positions are in GM/c² about the
// binary's centre of mass, y up; dots are a little narrower than tall, so x is stretched by
// chirpAsp to keep circles round.

const (
	chirpAsp         = 1.12
	chirpFill        = 0.74   // how much of the picture's half-height the opening binary reaches
	chirpZoom        = 0.15   // the camera eases in this much as the binary closes
	chirpGrid        = 4      // the grid's spacing (dots)
	chirpSway        = 0.6    // dots: how far the grid sways along its circles at the waves' peak
	chirpHaloDots    = 4.0    // the photon ring's glow fades out over this many dots
	chirpBunch       = 0.25   // the grid's in-between dots show where the wave squeezes past this
	chirpStarD       = 6.0    // M: how far behind the binary the stars' bending acts (sets the Einstein rings, √(4·m·D))
	chirpStarBendMax = 3.0    // rays bent further than this (rad) show nothing: the photon ring's own
	chirpStarDensity = 0.009  // share of the sky's dots holding a star
	chirpStarNear0   = 2.0    // shadow radii: out from here the stars' lensing eases…
	chirpStarNear1   = 3.5    // …to the pair's steady pull alone here
	chirpStarCrowd   = 10.0   // a dot covering more sky than this many dots shows its stars as a glow
	chirpStarDrift   = 0.8    // dots a screen second the sky drifts behind
	chirpStarWrap    = 2048.0 // the sky repeats every this many dots
	chirpMPerDot     = 3.0    // strip: M of physical time per dot (≈ 1 ms)
	chirpStripPost   = 45.0   // strip: the window stops scrolling here (M after the peak)
	chirpTailFade0   = 46.0   // M after the peak: the waves left on the grid fade from here…
	chirpTailFade1   = 80.0   // …to here, before time speeds up again
	chirpEnterSlide  = 0.45   // Enter: H1 slides back and flips from here…
	chirpEnterMatch  = 0.75   // …to here
)

// chirpExtent is how far from the centre the opening binary reaches (M): the lighter hole's
// orbit plus its shadow.
func chirpExtent(m *chirpModel) float64 {
	a := m.sepAt(m.t0)
	return math.Max(float64(chirpQ1*a)+float64(bhBc*chirpQ2), float64(chirpQ2*a)+float64(bhBc*chirpQ1))
}

// chirpView places the scene: the binary's centre and scale, and the strip.
type chirpView struct {
	cx, cy, s  float64 // centre (dots) and dots per M, up the screen
	sx0, sx1   int     // the strip's ends (dots)
	sTop, sBot int     // its top and bottom
	bx0, bx1   float64 // the waves show bright only between these columns (dots)…
	by0, by1   float64 // …and rows; elsewhere (behind the prose) the grid stays faint
	fade       float64 // on a narrow screen, the waves' brightness fades out this far from the centre (dots; 0: no fade)
}

// chirpViewFor fits the scene into the open column beside the prose when there is one, else
// the whole chat area: the strip along the bottom (clear of the HUD's row), the binary centred
// above it.
func chirpViewFor(c *dotCanvas, an spaceAnchor) chirpView {
	w, h := float64(c.w), float64(c.h)
	x0, x1 := 0.0, w
	y0, y1 := an.chatTop, math.Min(an.chatBottom, h)
	column := false
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		x0, x1, y0, y1 = an.cx-an.r, an.cx+an.r, an.top, math.Min(an.bottom, h)
		column = true
	}
	stripH := clampF(math.Round(float64((y1-y0)*0.11)/2)*2, 10, 24)
	sBot := math.Round(y1 - 7)
	sTop := sBot - stripH
	halfH := math.Max(4, (sTop-6-y0)/2)
	halfW := math.Max(4, (x1-x0)/2)
	ext := chirpExtent(chirpGet())
	s := chirpFill * math.Min(halfW/float64(ext*chirpAsp), halfH/ext)
	cx := math.Round((x0 + x1) / 2)
	sw := math.Round(math.Min(float64(0.86*(x1-x0)), 320) / 2)
	v := chirpView{cx: cx, cy: math.Round(y0 + halfH), s: math.Max(s, 1),
		sx0: int(cx - sw), sx1: int(cx + sw), sTop: int(sTop), sBot: int(sBot),
		bx0: x0, bx1: x1, by0: y0, by1: y1}
	if !column {
		// The chat's centre, behind the prose: bright waves only round the binary.
		v.fade = float64(2.4*halfH) * chirpAsp
	}
	return v
}

// at maps a physical point to dots.
func (v chirpView) at(x, y float64) (float64, float64) {
	return v.cx + float64(float64(x*v.s)*chirpAsp), v.cy - float64(y*v.s)
}

// phys maps a dot to the physical plane.
func (v chirpView) phys(X, Y int) (float64, float64) {
	return (float64(X) - v.cx) / float64(v.s*chirpAsp), (v.cy - float64(Y)) / v.s
}

// chirpHole is one hole: where it is (M), its mass and shadow radius (M).
type chirpHole struct{ x, y, m, R float64 }

// chirpFrame is everything about the binary at one moment.
type chirpFrame struct {
	t, phase float64
	or       chirpOrient
	holes    [2]chirpHole
	w        float64 // binary → remnant (0 → 1)
	vis      float64 // this binary (and its remnant) fading in as it forms
	prev     float64 // the last loop's remnant, fading out as the binary forms
	eps      float64 // the remnant's ringing lopsidedness
	flash    float64
	amp      float64 // the waves' amplitude now (share of the peak)
}

func (m *chirpModel) frameAt(t float64) chirpFrame { return m.frameOf(t, chirpOrient{0, 1}) }

func (m *chirpModel) frameOf(t float64, or chirpOrient) chirpFrame {
	ph, amp, _ := m.at(t)
	a := m.sepAt(t)
	orb := ph / 2
	if or.sense != 1 || or.psi != 0 {
		orb = float64(or.sense*orb) + or.psi
	}
	co, si := math.Cos(orb), math.Sin(orb)
	fr := chirpFrame{t: t, phase: ph, or: or, amp: amp / m.aPeak}
	fr.holes[0] = chirpHole{x: -float64(chirpQ2 * a * co), y: -float64(chirpQ2 * a * si), m: chirpQ1, R: bhBc * chirpQ1}
	fr.holes[1] = chirpHole{x: float64(chirpQ1 * a * co), y: float64(chirpQ1 * a * si), m: chirpQ2, R: bhBc * chirpQ2}
	fr.w = smoothstep(-8, 5, t)
	// The hand-off: the last remnant dissolves, then the new pair appears where it was (the
	// stars' lensing flows from the one into the two).
	fr.prev = 1 - smoothstep(m.t0, m.t0+0.4*chirpFadeM, t)
	fr.vis = smoothstep(m.t0+0.3*chirpFadeM, m.t0+chirpFadeM, t)
	fr.eps = 0.2 * fr.amp * smoothstep(-8, 0, t)
	fr.flash = smoothstep(-5, -1, t) * (1 - smoothstep(0, 11, t))
	return fr
}

// waveArg is 2(θ − the holes' angle) for the wave's phase ph (that orbital angle being ph/2 as
// the classic pair turns): h₊ ∝ cos of it.
func (fr *chirpFrame) waveArg(th, ph float64) float64 {
	if fr.or.sense != 1 || fr.or.psi != 0 {
		return float64(2*(th-fr.or.psi)) - float64(fr.or.sense*ph)
	}
	return float64(2*th) - ph
}

// chirpEnter is Enter's detector traces: how many ticks ago (−1: not now) and the beats when
// H1 starts sliding back and when it lies on L1 (shares of the traces' life).
type chirpEnter struct{ age, slide, match float64 }

// chirpLook is a showing's small touches (all neutral at seed 0): where the grid's lines fall,
// the stars' layout, which way they drift and how many there are.
type chirpLook struct {
	gx, gy         int
	sky            uint32
	driftX, driftY float64
	dens           float64
}

func chirpLookOf(st ambientState) chirpLook {
	l := chirpLook{sky: st.mix(5113), driftX: 1, dens: chirpStarDensity}
	if st.seed == 0 {
		return l
	}
	l.gx, l.gy = st.pick(chirpSaltGrid, 0, chirpGrid), st.pick(chirpSaltGrid, 1, chirpGrid)
	a := float64(math.Pi * st.vary(chirpSaltDrift, 0))
	l.driftX, l.driftY = math.Cos(a), math.Sin(a)
	l.dens = float64(chirpStarDensity * (1 + float64(0.2*st.vary(chirpSaltDense, 0))))
	return l
}

// zoomAt is how far the camera has eased in (0 … 1): with the closing binary, held through
// the merger and the settled remnant, and back out as the next binary forms.
func (m *chirpModel) zoomAt(t float64) float64 {
	z := 1.0
	if t < m.tPeak {
		a0 := m.sepAt(m.t0)
		z = smoothstep(0, 1, (a0-m.sepAt(t))/(a0-m.sepAt(m.tPeak)))
	}
	return math.Max(z, 1-smoothstep(m.t0, m.t0+chirpFadeM, t))
}

// nearR is the radius (M) inside which the binary's near field, not its waves, holds sway.
func (fr *chirpFrame) nearR(m *chirpModel) float64 {
	bin := 0.0
	for _, h := range fr.holes {
		bin = math.Max(bin, math.Hypot(h.x, h.y)+h.R)
	}
	return float64(bin*(1-fr.w)) + float64(m.rShadow*fr.w)
}

func drawChirp(c *dotCanvas, an spaceAnchor, st ambientState, enter chirpEnter) {
	m := chirpGet()
	v := chirpViewFor(c, an)
	t, u := chirpNow(st)
	fr := m.frameOf(t, chirpOrientOf(st))
	look := chirpLookOf(st)
	s0 := v.s
	v.s *= 1 + float64(chirpZoom*m.zoomAt(t))
	drawChirpGrid(c, v, m, &fr, look)
	drawChirpStars(c, v, m, &fr, look, s0, chirpClock(st))
	drawChirpHoles(c, v, m, &fr)
	drawChirpFlash(c, v, m, &fr)
	drawChirpStrip(c, v, m, t, u, enter)
}

// --- the grid and its waves ------------------------------------------------------------

// drawChirpGrid lays the faint grid of space over the whole canvas. Each point sways along the
// circle round the binary through it, by ξ = Ξ·A(t − r/v)·sin 2(θ − Φ(t − r/v)): the tangential
// strain ∂ξ/r∂θ ∝ h₊ ∝ A cos 2(θ − Φ), so the dots bunch where the wave squeezes and spread where
// it stretches. Then it is seen through the holes' lenses and tinted by h₊: blue and brighter
// where it squeezes (with dots between the grid's, bunched), violet where it stretches.
func drawChirpGrid(c *dotCanvas, v chirpView, m *chirpModel, fr *chirpFrame, look chirpLook) {
	rIn := fr.nearR(m)
	sway := chirpSway / v.s
	// The last ripples fade as they leave, before time speeds up again (they would strobe).
	tail := 1 - smoothstep(chirpTailFade0, chirpTailFade1, fr.t)
	ox, oy := wrapMod(int(v.cx)+look.gx, chirpGrid), wrapMod(int(v.cy)+look.gy, chirpGrid)
	x0 := ox - chirpGrid/2
	// The wave is read once a terminal cell (at the first of its two rows of grid points) and
	// shared by both, so a passing crest changes each cell once, not twice.
	type wave struct{ a, sn, sq float64 }
	cache := make([]wave, (c.w-x0)/2+2)
	for Y := oy - chirpGrid/2; Y < c.h; Y += chirpGrid / 2 {
		first := wrapMod(Y, 4) < 2
		for X := x0; X < c.w; X += chirpGrid / 2 {
			// The dots between the grid's show only where the wave squeezes.
			between := wrapMod(X-ox, chirpGrid) != 0 || wrapMod(Y-oy, chirpGrid) != 0
			px, py := v.phys(X, Y)
			r := math.Hypot(px, py)
			if r < 1e-6 {
				continue
			}
			th := math.Atan2(py, px)
			w := &cache[(X-x0)/2]
			if first {
				ph, amp, _ := m.at(fr.t - r/chirpWave)
				a := amp / m.aPeak * smoothstep(float64(rIn*0.25), float64(rIn*0.6), r) * tail
				arg := fr.waveArg(th, ph)
				sn, cs := math.Sin(arg), math.Cos(arg)
				// The tint shows r·h₊, as relativists plot it (the waves' own history, not their
				// 1/r fading), its strength through a soft tone curve so the early, weaker waves
				// show.
				sq := -cs * math.Sqrt(a)
				if v.fade > 0 {
					ex, ey := float64(X)-v.cx, float64(Y)-v.cy
					sq *= 1 - smoothstep(float64(0.55*v.fade), v.fade, math.Sqrt(float64(ex*ex)+float64(ey*ey)))
				}
				*w = wave{a, sn, sq}
			}
			a, sn, sq := w.a, w.sn, w.sq
			if between && sq < chirpBunch {
				continue
			}
			th2 := th + float64(sway*a*sn)/r
			qx, qy := float64(r*math.Cos(th2)), float64(r*math.Sin(th2))
			dx, dy, ok := chirpLens(m, fr, qx, qy, X, Y)
			if !ok {
				continue
			}
			sx, sy := v.at(qx+dx, qy+dy)
			if sx < v.bx0 || sx > v.bx1 || sy < v.by0 || sy > v.by1 {
				if between {
					continue
				}
				sq = 0 // behind the prose the grid stays faint
			}
			ink, mat := inkFar, matChirpGrid
			switch {
			case sq > 0.6:
				ink, mat = inkMid, matChirpCrestHi
			case sq > chirpBunch:
				ink, mat = inkMid, matChirpCrest
			case sq < -0.55:
				mat = matChirpStretchHi
			case sq < -0.15:
				mat = matChirpStretch
			}
			if fr.flash > 0.05 && sq > 0.4 && r < float64(m.rShadow*(1.6+float64(2.5*fr.flash))) {
				ink, mat = inkNear, matChirpCrestHi
			}
			c.use(mat)
			c.set(roundInt(sx), roundInt(sy), ink)
		}
	}
}

// drawChirpStars draws a sparse field of background stars, far behind the binary, as its holes
// lens them: each dot's ray is bent by every hole by the exact Schwarzschild angle α(b) (the
// bendings added), and the star it then points at (if any) shows there. Near each shadow the
// sky is pulled into arcs and an Einstein ring round the photon ring; the stars swim as the
// holes swing round, and drift slowly behind.
func drawChirpStars(c *dotCanvas, v chirpView, m *chirpModel, fr *chirpFrame, look chirpLook, s0, clock float64) {
	type lens struct{ x, y, m, w, r2 float64 } // r2: the shadow's radius, squared
	var ls [4]lens
	n := 0
	add := func(x, y, mass, w float64) {
		if w > 0.01 {
			R := float64(bhBc * mass)
			ls[n] = lens{x, y, mass, w, float64(R * R)}
			n++
		}
	}
	bin := float64(fr.vis * (1 - fr.w))
	for _, h := range fr.holes {
		add(h.x, h.y, h.m, bin)
	}
	add(0, 0, chirpMf, float64(fr.vis*fr.w))
	add(0, 0, chirpMf, fr.prev)
	mono := 0.0 // the lenses' total mass
	for k := 0; k < n; k++ {
		mono += float64(ls[k].w * ls[k].m)
	}
	drift := wrapModF(float64(float64(clock*chirpStarDrift)*look.driftX), chirpStarWrap)
	driftY := 0.0
	if look.driftY != 0 {
		driftY = wrapModF(float64(float64(clock*chirpStarDrift)*look.driftY), chirpStarWrap)
	}
	x0, x1 := int(math.Ceil(v.bx0)), min(int(v.bx1), c.w-1)
	y0, y1 := int(math.Ceil(v.by0)), int(math.Min(v.by1, float64(v.sTop-4)))
	if x1 < x0 {
		return
	}
	// Where each dot's ray points on the sky (dots at the camera's widest), this row and the
	// last: their differences give how much sky the dot covers.
	w := x1 - x0 + 1
	rows := make([]float64, 4*w)
	cur, prev := rows[:2*w], rows[2*w:]
	const hidden = math.MaxFloat64
	for Y := y0; Y <= y1; Y++ {
		cur, prev = prev, cur
		for X := x0; X <= x1; X++ {
			i := 2 * (X - x0)
			cur[i] = hidden
			px, py := v.phys(X, Y)
			var dx, dy float64
			near := math.MaxFloat64 // the nearest hole, in its shadow radii (squared)
			for k := 0; k < n; k++ {
				l := ls[k]
				qx, qy := px-l.x, py-l.y
				near = math.Min(near, float64(float64(qx*qx)+float64(qy*qy))/l.r2)
			}
			seen := true
			if near < chirpStarNear1*chirpStarNear1 {
				for k := 0; k < n; k++ {
					l := ls[k]
					qx, qy := px-l.x, py-l.y
					d := math.Sqrt(float64(qx*qx) + float64(qy*qy))
					a := m.bend(d / l.m)
					if a > chirpStarBendMax {
						seen = false
						break
					}
					f := float64(chirpStarD*a) * l.w / d
					dx += float64(qx * f)
					dy += float64(qy * f)
				}
			}
			if !seen {
				continue
			}
			// Far from the holes, only the pair's steady pull (as if all its mass sat at the
			// centre) is kept: the swing of the rest would wobble the whole sky.
			// (the weak-field series: near the centre, between the holes, there is no shadow to
			// fall into)
			if far := smoothstep(chirpStarNear0, chirpStarNear1, math.Sqrt(near)); far > 0 && mono > 0 {
				r := math.Max(math.Sqrt(float64(px*px)+float64(py*py)), 0.05)
				f := float64(chirpStarD*chirpBendFar(r/mono)) / r
				dx = lerpF(dx, float64(px*f), far)
				dy = lerpF(dy, float64(py*f), far)
			}
			sx := float64(float64((px-dx)*s0)*chirpAsp) + drift
			sy := float64((py-dy)*s0) + driftY
			cur[i], cur[i+1] = sx, sy
			dens := 1.0
			if v.fade > 0 {
				ex, ey := float64(X)-v.cx, float64(Y)-v.cy
				if dens = 1 - smoothstep(float64(0.55*v.fade), v.fade, math.Sqrt(float64(ex*ex)+float64(ey*ey))); dens <= 0 {
					continue
				}
			}
			// The patch of sky the dot covers: one dot's worth far from the holes, much more
			// where the lens squeezes a wide stretch of sky into a thin band by a shadow.
			area := 1.0
			if X > x0 && Y > y0 && cur[i-2] != hidden && prev[i] != hidden {
				ax, ay := sx-cur[i-2], sy-cur[i-1]
				bx, by := sx-prev[i], sy-prev[i+1]
				area = math.Abs(float64(ax*by) - float64(ay*bx))
			}
			ink, mat := inkFar, matBHStarDim
			if area > chirpStarCrowd {
				// So much sky that its stars blur into a glow, as dense as their number.
				g := math.Min(float64(look.dens*area)*dens, 0.45)
				if !dither(X, Y, g) {
					continue
				}
				if g > 0.3 {
					ink, mat = inkMid, matBHStar
				}
			} else {
				ix := wrapMod(int(math.Floor(sx)), int(chirpStarWrap))
				iy := int(math.Floor(sy))
				if look.driftY != 0 {
					iy = wrapMod(iy, int(chirpStarWrap))
				}
				hv := hash01(ix*92821^iy*68917, look.sky)
				if hv >= float64(look.dens*dens) {
					continue
				}
				if hv < look.dens/4 {
					ink, mat = inkMid, matBHStar
				}
			}
			c.use(mat)
			c.set(X, Y, ink)
		}
	}
}

// chirpLens is how far the holes' lenses shift a point of the plane at (x, y) (M), and false if
// it is hidden (too close to a hole to be seen but in its photon ring). Each hole shifts it by
// its own exact quarter-turn bending, the shifts added, weighted as the binary becomes the
// remnant and fades in and out. Seen in its own plane a hole pushes everything back by about
// its mass, near and far alike; only the push near the shadow is kept (out to ~2 shadow
// radii), so the grid crowds onto each ring and the far grid stays still as the holes swing.
func chirpLens(m *chirpModel, fr *chirpFrame, x, y float64, X, Y int) (dx, dy float64, ok bool) {
	shift := func(hx, hy, mass, wt float64) bool {
		if wt <= 0.01 {
			return true
		}
		qx, qy := x-hx, y-hy
		R := float64(bhBc * mass)
		if float64(qx*qx)+float64(qy*qy) >= float64(4*R*R) {
			return true // beyond the kept push
		}
		d := math.Hypot(qx, qy)
		b, seen := m.lensImage(d / mass)
		if !seen {
			return !dither(X/chirpGrid, Y/chirpGrid, wt)
		}
		k := float64((b-d/mass)*mass) / d * wt * (1 - smoothstep(float64(1.1*R), float64(2*R), d))
		dx += float64(qx * k)
		dy += float64(qy * k)
		return true
	}
	cur := fr.vis
	for _, h := range fr.holes {
		if !shift(h.x, h.y, h.m, float64(cur*(1-fr.w))) {
			return 0, 0, false
		}
	}
	if !shift(0, 0, chirpMf, float64(cur*fr.w)) || !shift(0, 0, chirpMf, fr.prev) {
		return 0, 0, false
	}
	return dx, dy, true
}

// --- the holes -------------------------------------------------------------------------

// drawChirpHoles draws the shadows (clearing the grid behind them), their photon rings, each
// ring's dark image of its partner, and the merger's flash.
func drawChirpHoles(c *dotCanvas, v chirpView, m *chirpModel, fr *chirpFrame) {
	if fr.prev > 0.01 {
		prev := chirpFrame{w: 1, vis: fr.prev}
		chirpShape(c, v, m, &prev)
	}
	if fr.vis > 0.01 {
		chirpShape(c, v, m, fr)
	}
}

// chirpShape draws one binary-or-remnant: its shadow is where Σ(R/d)^8 ≥ 1 over the holes (a
// smooth union of the two discs, which runs them together as they close), blended into the
// remnant's lopsided disc. The photon ring is the outline just outside (one dot, crisp).
func chirpShape(c *dotCanvas, v chirpView, m *chirpModel, fr *chirpFrame) {
	ext := 0.0
	for _, h := range fr.holes {
		ext = math.Max(ext, math.Hypot(h.x, h.y)+h.R)
	}
	ext = math.Max(ext, float64(m.rShadow*(1+fr.eps)))
	ext += 2
	fx0, fy0 := v.at(-ext, ext)
	fx1, fy1 := v.at(ext, -ext)
	bx, by := int(fx0)-1, int(fy0)-1
	bw, bh := int(fx1)-bx+3, int(fy1)-by+3
	bin := 1 - fr.w
	// out: how far outside the edge (M, negative inside); dom: the hole nearest in the union.
	out := make([]float32, bw*bh)
	dom := make([]int8, bw*bh)
	for j := 0; j < bh; j++ {
		for i := 0; i < bw; i++ {
			px, py := v.phys(bx+i, by+j)
			F, rLoc, d := 0.0, 0.0, int8(-1)
			if bin > 0 {
				best := 0.0
				for k, h := range fr.holes {
					q := float64(h.R*h.R) / float64(float64((px-h.x)*(px-h.x))+float64((py-h.y)*(py-h.y)))
					q2 := q * q
					term := q2 * q2
					F += float64(bin * term)
					if term > best {
						best, d = term, int8(k)
					}
				}
				rLoc = float64(bin * fr.holes[d].R)
			}
			if fr.w > 0 {
				d2 := float64(px*px) + float64(py*py)
				R := m.rShadow
				if fr.eps > 0 {
					R *= 1 + float64(fr.eps*math.Cos(fr.waveArg(math.Atan2(py, px), fr.phase)))
				}
				q := float64(R*R) / d2
				q2 := q * q
				F += float64(fr.w * float64(q2*q2))
				rLoc += float64(fr.w * R)
			}
			o := float32(1e9)
			if F > 0 {
				o = float32(float64((1/math.Sqrt(math.Sqrt(math.Sqrt(F))) - 1)) * rLoc)
			}
			out[j*bw+i], dom[j*bw+i] = o, d
		}
	}
	inside := func(i, j int) bool {
		return i >= 0 && j >= 0 && i < bw && j < bh && out[j*bw+i] < 0
	}
	ring := func(i, j int) bool {
		return !inside(i, j) && (inside(i-1, j) || inside(i+1, j) || inside(i, j-1) || inside(i, j+1))
	}
	h0, h1 := fr.holes[0], fr.holes[1]
	sep := math.Hypot(h1.x-h0.x, h1.y-h0.y)
	for j := 0; j < bh; j++ {
		for i := 0; i < bw; i++ {
			X, Y := bx+i, by+j
			if !dither(X, Y, fr.vis) {
				continue
			}
			switch {
			case inside(i, j):
				c.set(X, Y, inkNone)
			case ring(i, j):
				mat, ink := matChirpRing, inkLight
				if fr.flash > 0.25 {
					mat = matChirpFlash
				} else if px, py := v.phys(X, Y); bin > 0.5 && sep > 0 && chirpNotch(fr, int(dom[j*bw+i]), px, py, sep) {
					mat, ink = matChirpNotch, inkMid
				}
				c.use(mat)
				c.set(X, Y, ink)
			case fr.flash > 0.25 && (ring(i-1, j) || ring(i+1, j) || ring(i, j-1) || ring(i, j+1)):
				// The flash thickens the ring.
				c.use(matChirpFlash)
				c.set(X, Y, inkNear)
			default:
				// The ring's glow, fading over a few dots outside it (under any star).
				if o := float64(float64(out[j*bw+i]) * v.s); o < chirpHaloDots && dither(X, Y, float64(0.8*(1-o/chirpHaloDots))) {
					c.use(matChirpHalo)
					c.set(X, Y, inkNear)
				}
			}
		}
	}
}

// drawChirpFlash is the merger's flash: a thin bright shell racing out from the remnant as it
// forms, thinning as it goes.
func drawChirpFlash(c *dotCanvas, v chirpView, m *chirpModel, fr *chirpFrame) {
	if fr.flash <= 0.02 {
		return
	}
	R := m.rShadow + float64(1.4*(fr.t+4))
	rd := R * v.s
	n := int(2 * math.Pi * rd * 1.2)
	c.use(matChirpFlash)
	for k := 0; k < n; k++ {
		th := float64(k) / float64(n) * 2 * math.Pi
		for _, dr := range [...]float64{0, 1} {
			x, y := v.at(float64((R+dr/v.s)*math.Cos(th)), float64((R+dr/v.s)*math.Sin(th)))
			X, Y := roundInt(x), roundInt(y)
			if dither(X, Y, float64(fr.flash*(0.85-float64(0.45*dr)))) {
				c.set(X, Y, inkNear)
			}
		}
	}
}

// chirpNotch reports whether the ring of hole i at (px, py) shows its partner: light that
// passed hole i half way round crossed the plane on the far side, so the partner, at angle ψ
// from i and distance sep, shows on i's ring at ψ + π, as wide as it looks from i.
func chirpNotch(fr *chirpFrame, i int, px, py, sep float64) bool {
	h, o := fr.holes[i], fr.holes[1-i]
	psi := math.Atan2(py-h.y, px-h.x)
	toward := math.Atan2(o.y-h.y, o.x-h.x)
	d := wrapModF(psi-toward, 2*math.Pi) - math.Pi // 0 on the far side
	half := math.Max(o.R/sep, 0.08)
	return math.Abs(d) < half
}

// --- the strip -------------------------------------------------------------------------

// drawChirpStrip traces the strain along the bottom: a window of physical time that scrolls
// with the signal until it holds the whole chirp and ringdown, the trace so far bright, what's
// to come faint, the marker at now. Enter splits it into the two detectors.
func drawChirpStrip(c *dotCanvas, v chirpView, m *chirpModel, t, u float64, en chirpEnter) {
	enter := en.age
	x0, x1 := v.sx0, v.sx1
	if x1-x0 < 12 {
		return
	}
	half := float64(v.sBot-v.sTop) / 2
	yc := float64(v.sTop) + half
	amp := half - 1
	for y := v.sTop - 2; y <= v.sBot+2; y++ {
		for x := x0 - 3; x <= x1+3; x++ {
			c.set(x, y, inkNone)
		}
	}
	span := float64(float64(x1-x0) * chirpMPerDot)
	end := math.Min(t+float64(0.12*span), chirpStripPost)
	start := end - span
	fade := smoothstep(0.2, 2.6, u) * (1 - smoothstep(m.uLoop-2.6, m.uLoop-0.2, u)) // fresh each loop
	ty := func(tt, sign float64) float64 {
		ph, a, _ := m.at(tt)
		return yc - float64(float64(sign*amp*a/m.aPeak)*math.Cos(ph))
	}
	at := func(x int) float64 { return start + float64((float64(x-x0)+0.5)*chirpMPerDot) }
	// The baseline.
	c.use(matChirpTraceDim)
	for x := x0; x <= x1; x += 3 {
		c.set(x, roundInt(yc), inkFar)
	}
	if fade <= 0 {
		return
	}
	// Enter: the second detector, H1 (Hanford) — later and inverted, then shifted back and
	// flipped onto L1 (Livingston).
	l1 := matChirpTrace
	if enter >= 0 {
		l1 = matChirpL1
		p := enter / chirpEnterLife
		e := smoothstep(en.slide, en.match, p)
		delay := float64(chirpDelayM * (1 - e))
		sign := -math.Cos(math.Pi * e)
		vis := smoothstep(0, 0.1, p) * (1 - smoothstep(0.88, 1, p))
		chirpTrace(c, x0, x1, at, func(tt float64) float64 { return ty(tt-delay, sign) }, t, matChirpH1, inkNear, func(x, y int) bool {
			return dither(x, y, vis) && (x%2 == 0 || e < 1)
		})
	}
	chirpTrace(c, x0, x1, at, func(tt float64) float64 { return ty(tt, 1) }, t, l1, inkNear, func(x, y int) bool {
		return dither(x, y, fade) && (enter < 0 || enter/chirpEnterLife < en.match || x%2 == 1 || c.matAt(x, y) != matChirpH1)
	})
	// What's to come, faint: the template.
	c.use(matChirpTraceDim)
	for x := x0; x <= x1; x++ {
		if tt := at(x); tt > t && x%2 == 0 && dither(x, 0, fade) {
			c.set(x, roundInt(ty(tt, 1)), inkFar)
		}
	}
	// The marker.
	if t <= end && fade > 0.5 {
		xm := x0 + int(math.Floor((t-start)/chirpMPerDot))
		c.use(matChirpMarker)
		for y := v.sTop - 2; y <= v.sBot+2; y += 2 {
			if c.at(xm, y) == inkNone {
				c.set(xm, y, inkMid)
			}
		}
		c.set(xm, roundInt(ty(t, 1)), inkLight)
	}
}

// chirpTrace draws one trace up to now: each column a vertical run joining the curve's heights
// at its two edges, so steep cycles stay unbroken.
func chirpTrace(c *dotCanvas, x0, x1 int, at func(int) float64, y func(float64) float64, now float64, mat pixelMat, ink uint8, keep func(x, y int) bool) {
	c.use(mat)
	prev := y(at(x0) - chirpMPerDot/2)
	for x := x0; x <= x1; x++ {
		tt := at(x)
		if tt-chirpMPerDot/2 > now {
			return
		}
		next := y(math.Min(tt+chirpMPerDot/2, now))
		mid := y(tt)
		lo := math.Min(prev, math.Min(mid, next))
		hi := math.Max(prev, math.Max(mid, next))
		for yy := roundInt(lo); yy <= roundInt(hi); yy++ {
			if keep(x, yy) {
				c.set(x, yy, ink)
			}
		}
		prev = next
	}
}
