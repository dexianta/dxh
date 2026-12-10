package pixel

import "math"

// Drawing /pixel antenna. Positions are in "world" units — vertical dots, with x divided by
// the dots' aspect so circles stay round — in the antenna's own frame: Z along the rod, X
// across it. The antenna stands upright in a wide open area and lies on its side in a tall
// one, so its doughnut of radiation always spreads along the open area's length.
//
// The field's radial profile is evaluated once a frame on a fine table (Ψ = sin²θ·f(r)), so
// a dot costs a square root and a lookup; then every dot asks: am I on a field line (a
// contour of Ψ at a nonzero multiple of antLevel), on a magnetic ring, or a speck?

const (
	antAspect  = 1.1  // terminal dots are a little narrower than tall
	antLevel   = 0.27 // Ψ between neighbouring field lines (the far-field loops peak at sin²θ)
	antLevelN  = 40   // no lines beyond this many steps (they only crowd the antenna)
	antSpacing = 3.0  // lines closer than this (world dots) are thinned, a level at a time
	antTabStep = 0.25 // the radial table's step (world dots)

	antLineCore = 0.36 // a field line is solid this close to its contour (world dots)…
	antLineEdge = 0.72 // …and dithered away by here

	antLineSamples = 16 // Hertzian dipoles standing in for the rod close to it
)

// antGeom places the scene on the canvas.
type antGeom struct {
	x0, y0 int     // the antenna's centre (dots)
	horiz  bool    // the antenna lies on its side
	lam    float64 // the wavelength (world dots)
	k      float64 // 2π/λ
	h      float64 // the antenna's half-length (world dots)
	reach  float64 // the open area's radius along the radiation (world dots)
}

// antFrame places the antenna in the open column beside the prose, else in the middle of the
// chat, across the open area's long side, sized so ~1.75 wavelengths reach its ends.
func antFrame(c *dotCanvas, an spaceAnchor) antGeom {
	w, h := float64(c.w), float64(c.h)
	top, bottom := an.chatTop, math.Min(an.chatBottom, h)
	cx, hw := w/2, math.Min(an.r, w*0.46)
	if an.r >= 30 && an.bottom-an.top >= 40 && an.cx > w*0.55 {
		cx, hw, top, bottom = an.cx, an.r, an.top, math.Min(an.bottom, h)
	}
	hw /= antAspect
	hh := (bottom - top) / 2
	horiz := hh > hw*1.1
	long, short := hw, hh
	if horiz {
		long, short = hh, hw
	}
	reach := math.Min(long, float64(short*1.3))
	lam := clampF(reach/1.75, 24, 48)
	return antGeom{
		x0: int(math.Floor(cx)), y0: int(math.Floor((top + bottom) / 2)), horiz: horiz,
		lam: lam, k: twoPi / lam,
		h:     math.Round(clampF(float64(0.1*lam), 4, 6)),
		reach: reach,
	}
}

// ant maps a dot to the antenna's frame (X across the rod, Z along it, world units).
func (g antGeom) ant(x, y int) (X, Z float64) {
	sx, sy := float64(x-g.x0)/antAspect, float64(y-g.y0)
	if g.horiz {
		return sy, sx
	}
	return sx, sy
}

// dot maps a point in the antenna's frame to the nearest dot.
func (g antGeom) dot(X, Z float64) (x, y int) {
	if g.horiz {
		X, Z = Z, X
	}
	return g.x0 + roundInt(float64(X*antAspect)), g.y0 + roundInt(Z)
}

// antTable fills tab with the radial profile out to rmax (world dots) at the given clock.
func antTable(tab []antRadial, g antGeom, rmax, now, ph float64, drive *antDrive, ages, gains []float64) []antRadial {
	n := int(rmax/antTabStep) + 3
	if cap(tab) < n {
		tab = make([]antRadial, n)
	}
	tab = tab[:n]
	ret := make([]float64, 0, len(ages))
	for i := range tab {
		x := math.Max(float64(float64(i)*antTabStep), 0.25) * g.k
		tab[i] = antRadialAt(x, ph, drive.amp(now-x/twoPi), ages, gains, ret)
		// The magnetic crests are found on the steady carrier's B (smooth), and drawn as
		// strong as the amplitude that reaches here.
		tab[i].b = float64(antRadialAt(x, ph, antSteady, nil, nil, nil).b * tab[i].a)
	}
	return tab
}

// antLerp reads the table at radius r (world dots).
func antLerp(tab []antRadial, r float64) antRadial {
	q := r / antTabStep
	i := int(q)
	if i >= len(tab)-1 {
		i = len(tab) - 2
	}
	t := q - float64(i)
	p0, p1 := tab[i], tab[i+1]
	return antRadial{
		f:  p0.f + float64((p1.f-p0.f)*t),
		fx: p0.fx + float64((p1.fx-p0.fx)*t),
		b:  p0.b + float64((p1.b-p0.b)*t),
		a:  p0.a + float64((p1.a-p0.a)*t),
	}
}

// antRing is a magnetic ring's crest: where B on the equator peaks, at radius r (world
// dots), with its strength (B·kr: ±1 for the bare carrier far out).
type antRing struct {
	r, b float64
}

// antRings finds the crests of B on the equator (local extrema of B·r) from the table.
func antRings(tab []antRadial, g antGeom) []antRing {
	var out []antRing
	start := int(float64(0.45*g.lam) / antTabStep)
	for i := max(start, 1); i < len(tab)-1; i++ {
		b0, b1, b2 := tab[i-1].b/tab[i-1].a, tab[i].b/tab[i].a, tab[i+1].b/tab[i+1].a
		if (b1 > b0 && b1 >= b2 && b1 > 0) || (b1 < b0 && b1 <= b2 && b1 < 0) {
			// A parabola through the three samples puts the crest between them.
			den := b0 - float64(2*b1) + b2
			off := 0.0
			if den != 0 {
				off = clampF(0.5*(b0-b2)/den, -0.5, 0.5)
			}
			out = append(out, antRing{r: float64((float64(i) + off) * antTabStep), b: tab[i].b})
		}
	}
	return out
}

func drawAntenna(c *dotCanvas, an spaceAnchor, st ambientState, s *antennaBio, tick int) {
	g := antFrame(c, an)
	now := s.clock(st, tick)
	ph := twoPi * wrapModF(now, 1) // the carrier's phase now
	ages, gains := s.sparkAges(st, tick)
	// The furthest dot from the antenna.
	dx := math.Max(float64(g.x0), float64(c.w-g.x0)) / antAspect
	dy := math.Max(float64(g.y0), float64(c.h-g.y0))
	s.tab = antTable(s.tab, g, math.Hypot(dx, dy)+g.h+2, now, ph, &s.drive, ages, gains)
	rings := antRings(s.tab, g)
	antField(c, g, s.tab)
	antMarks(c, g, rings)
	antAntenna(c, g, st, ph, s.drive.amp(now), ages, gains)
}

// antField paints every dot: a field line, else perhaps a speck.
func antField(c *dotCanvas, g antGeom, tab []antRadial) {
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			X, Z := g.ant(x, y)
			r2 := float64(X*X) + float64(Z*Z)
			r := math.Sqrt(r2)
			if r < 1 {
				continue
			}
			s2 := float64(X*X) / r2 // sin²θ
			fade := antFade(g, r)
			if antLine(c, g, tab, x, y, X, Z, r, s2, fade) {
				continue
			}
			antSpeck(c, g, x, y, s2, r/g.lam)
		}
	}
}

// antFade thins everything beyond the open area: full strength within it, a faint trace
// past it.
func antFade(g antGeom, r float64) float64 {
	return 1 - float64(0.9*dnaSmooth(g.reach*0.95, g.reach*1.6, r))
}

// antPoint is a point dipole's Ψ at (X, Z) (world dots from it) and its gradient.
func antPoint(tab []antRadial, k, X, Z float64) (psi, gx, gz float64) {
	r2 := float64(X*X) + float64(Z*Z)
	r := math.Sqrt(r2)
	p := antLerp(tab, r)
	// Ψ = X²·F(r), F = f/r²; F' = f'/r² − 2f/r³.
	F := p.f / r2
	dF := (float64(p.fx*k) - float64(2*F*r)) / r2
	xx := float64(X * X)
	gx = float64(2*X*F) + float64(float64(xx*dF)*X)/r
	gz = float64(float64(xx*dF)*Z) / r
	return float64(xx * F), gx, gz
}

// antPsi is the antenna's Ψ at (X, Z) and its gradient. Far off it is the point dipole's;
// close in, the rod — one current all along it, its charge on the end spheres — is a line
// of point dipoles (Ψ adds up like the sources), so its lines run from sphere to sphere.
func antPsi(tab []antRadial, g antGeom, X, Z, r float64) (psi, gx, gz float64) {
	far := dnaSmooth(3.2*g.h, 4.5*g.h, r)
	if far > 0 {
		psi, gx, gz = antPoint(tab, g.k, X, Z)
	}
	if far >= 1 {
		return psi, gx, gz
	}
	var lp, lx, lz float64
	for j := 0; j < antLineSamples; j++ {
		zj := float64(g.h * (float64(2*j+1)/antLineSamples - 1))
		p, px, pz := antPoint(tab, g.k, X, Z-zj)
		lp, lx, lz = lp+p, lx+px, lz+pz
	}
	w := (1 - far) / antLineSamples
	return float64(psi*far) + float64(lp*w), float64(gx*far) + float64(lx*w), float64(gz*far) + float64(lz*w)
}

// antLine lights a dot on a field line: a contour of Ψ at a nonzero multiple of antLevel.
func antLine(c *dotCanvas, g antGeom, tab []antRadial, x, y int, X, Z, r, s2, fade float64) bool {
	// Inside the rod and the spheres, the antenna draws itself.
	if math.Abs(X) < 1.6 && math.Abs(Z) < g.h+2.6 {
		return false
	}
	psi, gx, gz := antPsi(tab, g, X, Z, r)
	grad := math.Sqrt(float64(gx*gx) + float64(gz*gz))
	if grad < 1e-9 {
		return false
	}
	spacing := antLevel / grad // world dots between neighbouring lines here
	m0 := math.Floor(psi / antLevel)
	best := 0.0
	for _, m := range [2]float64{m0, m0 + 1} {
		if m == 0 || math.Abs(m) > antLevelN {
			continue
		}
		d := math.Abs(psi-float64(m*antLevel)) / grad
		if d > antLineEdge {
			continue
		}
		// Thin crowded lines a level at a time: a line with 2ⁿ dividing its index survives
		// until lines 2ⁿ steps apart would crowd too.
		step := 1.0
		for mi := int(math.Abs(m)); mi%2 == 0 && step < 64; mi /= 2 {
			step *= 2
		}
		keep := dnaSmooth(antSpacing*0.55, antSpacing, float64(spacing*step))
		cov := 1 - dnaSmooth(antLineCore, antLineEdge, d)
		if v := float64(keep * cov); v > best {
			best = v
		}
	}
	if best <= 0 {
		return false
	}
	// Brightness: strong near the antenna and broadside (the far field goes as sinθ/r), and
	// lit up where a spark's packet is passing.
	u := r / g.lam
	a := antLerp(tab, r).a
	sin := math.Sqrt(s2)
	lum := (0.35 + float64(0.65*sin)) / (1 + float64(0.7*u))
	lum += float64(0.55 * clampF(a-1, 0, 2.5))
	lum += float64(0.9 * (1 - dnaSmooth(0.1, 0.3, u)))
	dens := float64(best * fade * clampF(0.2+float64(0.9*lum), 0, 1))
	dens *= 0.25 + float64(0.75*dnaSmooth(0.3, 0.7, sin)) // near the axis the field is weak
	if !dither(x, y, dens) {
		return false
	}
	tier := lum + float64((bayer4[wrapMod(y, 4)][wrapMod(x, 4)]+0.5)/16*0.25) - 0.125
	switch {
	case tier >= 1.15:
		c.use(matAntEHot)
		c.set(x, y, inkNear)
	case tier >= 0.62:
		c.use(matAntE)
		c.set(x, y, inkNear)
	case tier >= 0.36:
		c.use(matAntEMid)
		c.set(x, y, inkMid)
	default:
		c.use(matAntEFar)
		c.set(x, y, inkFar)
	}
	return true
}

// antMarks draws the magnetic field where it crosses the plane of the screen: B circles the
// axis, so on the equator it points straight into the screen on one side and out of it on
// the other. At each crest of B a ⊙ (out) or ⊗ (in) rides outward with the wave, on a little
// clearing in the field lines, as strong as the field there.
func antMarks(c *dotCanvas, g antGeom, rings []antRing) {
	for _, rg := range rings {
		str := float64(math.Min(1, math.Abs(rg.b)) * antFade(g, rg.r))
		if str < 0.25 || rg.r > g.reach*1.35 {
			continue
		}
		for _, side := range [2]float64{-1, 1} {
			out := rg.b*side > 0
			cx, cy := g.dot(float64(side*rg.r), 0)
			for dy := -3; dy <= 3; dy++ {
				for dx := -4; dx <= 4; dx++ {
					if d := math.Hypot(float64(dx)/antAspect, float64(dy)); d < 3.2 && c.at(cx+dx, cy+dy) <= inkNear {
						c.clear(cx+dx, cy+dy)
					}
				}
			}
			c.use(matAntBFar)
			ink := uint8(inkMid)
			if str > 0.6 {
				c.use(matAntB)
				ink = inkNear
			}
			if out { // ⊙: the field comes out of the screen
				for i := 0; i < 12; i++ {
					a := float64(i) / 12 * twoPi
					c.set(cx+roundInt(float64(2*math.Cos(a))*antAspect), cy+roundInt(float64(2*math.Sin(a))), ink)
				}
				c.set(cx, cy, ink)
				continue
			}
			for d := -2; d <= 2; d++ { // ×: it goes in
				c.set(cx+d, cy+d, ink)
				c.set(cx+d, cy-d, ink)
			}
		}
	}
}

// antSpeck scatters the faint specks of empty space, a little denser in the doughnut where
// the antenna's power goes (∝ sin²θ).
func antSpeck(c *dotCanvas, g antGeom, x, y int, s2, u float64) {
	torus := float64(s2*s2) * dnaSmooth(0.2, 0.7, u) / (1 + float64(0.4*u*u))
	p := 0.004 + float64(0.03*torus)
	n := x*7919 + y*104729
	if hash01(n, 5101) >= p {
		return
	}
	if hash01(n, 5102) < 0.15+float64(0.85*torus) {
		c.use(matAntHaze)
	} else {
		c.use(matNone)
	}
	c.set(x, y, inkFar)
}

// antAntenna draws the dipole: the rod, the feed gap, the magnetic rings round the rod, the
// two charged spheres, and Enter's spark.
func antAntenna(c *dotCanvas, g antGeom, st ambientState, ph float64, drive antAmp, ages, gains []float64) {
	p, p1, _ := antMoment(ph, drive, ages, gains)
	amp := drive.a
	for i, s := range ages {
		e, _, _ := antEnvelope(s)
		if gn := antGainOf(gains, i); gn != 1 {
			e = float64(gn * e)
		}
		amp += e
	}
	q := p / amp                   // the charge on the +Z sphere (−1..1)
	cur := p1 / float64(twoPi*amp) // the current along the rod (−1..1)
	h := int(g.h)
	// The magnetic field round the rod, in step with the current: a ring round its waist,
	// drawn behind the rod then in front of it.
	antRodRing(c, g, 0, cur, false)
	// The rod, lit by the current.
	for z := -h; z <= h; z++ {
		if absInt(z) <= 1 {
			continue // the feed gap
		}
		x, y := g.dot(0, float64(z))
		c.use(matAntRod)
		ink := uint8(inkNear)
		if math.Abs(cur) > 0.45 && dither(z, 0, (math.Abs(cur)-0.45)/0.4) {
			c.use(matAntCurrent)
			ink = inkLight
		}
		c.set(x, y, ink)
	}
	antRodRing(c, g, 0, cur, true)
	// The spheres, + red and − blue, glowing with their charge.
	antSphere(c, g, g.h, q, amp)
	antSphere(c, g, -g.h, -q, amp)
	// The spark: a jagged bolt across the gap, and a crackle round it, for its first moments.
	if st.event > 0 && st.eventAge() < 7 {
		c.use(matAntSpark)
		k := st.eventAge()
		// Variety, per Enter: the bolt's jags and the crackle's scatter, and a stronger spark
		// crackles a little more.
		jag := uint32(st.pick(antSaltBolt, st.eventKey(), 1<<16)) * 0x9E3779B1
		for z := -2; z <= 2; z++ {
			jog := float64(int(hash01(z+7*k, 5111^jag)*3) - 1)
			x, y := g.dot(jog/antAspect, float64(z))
			c.set(x, y, inkLight)
		}
		n := 10 - k
		if gn := antSparkGainFor(st, st.eventKey()); gn != 1 {
			n = int(math.Round(float64(float64(n) * (1 + float64(2*(gn-1))))))
		}
		for i := 0; i < n; i++ {
			a := float64(hash01(i+31*k, 5112^jag) * twoPi)
			rr := 2 + float64(hash01(i+31*k, 5113^jag)*float64(3+k))
			x, y := g.dot(float64(rr*math.Cos(a)), float64(rr*math.Sin(a)))
			c.set(x, y, inkLight)
		}
	}
}

// antRodRing is one magnetic field line round the rod at Z = zc, its brightness following the
// current; front picks the half in front of the rod (else the half behind it).
func antRodRing(c *dotCanvas, g antGeom, zc, cur float64, front bool) {
	str := math.Abs(cur)
	if str < 0.2 {
		return
	}
	const rr, e = 3.2, 0.45
	c.use(matAntB)
	ink := uint8(inkMid)
	if str > 0.7 {
		ink = inkNear
	}
	for i := 0; i < 28; i++ {
		a := float64(i) / 28 * twoPi
		depth := math.Sin(a)
		if (depth > 0) != front || math.Abs(math.Cos(a)) < 0.3 && !front {
			continue
		}
		if !dither(i, int(zc), (str-0.2)/0.5) {
			continue
		}
		x, y := g.dot(float64(rr*math.Cos(a)), zc+float64(rr*e*depth))
		c.set(x, y, ink)
	}
}

// antSphere is the end of the antenna at Z = z holding charge q (−1..1, a share of the swing).
func antSphere(c *dotCanvas, g antGeom, z, q, amp float64) {
	mat := matAntPlus
	if q < 0 {
		mat = matAntMinus
	}
	aq := math.Abs(q)
	// A glow, wider with more charge (and with a spark's surge), on the empty dots round it.
	gr := float64(2.6 + float64(3.2*aq*math.Min(amp, 2)))
	c.use(mat)
	n := int(gr) + 1
	for dz := -n; dz <= n; dz++ {
		for dx := -n; dx <= n; dx++ {
			d := math.Hypot(float64(dx), float64(dz))
			if d <= 2 || d > gr {
				continue
			}
			x, y := g.dot(float64(dx), z+float64(dz))
			if c.at(x, y) > inkMid {
				continue
			}
			t := 1 - (d-2)/(gr-2)
			if dither(x, y, float64(float64(aq*t)*t)*0.85) {
				c.set(x, y, inkMid)
			}
		}
	}
	// The sphere: a small disc, coloured by its charge, bare metal when nearly empty.
	ink := uint8(inkHero)
	switch {
	case aq < 0.2:
		c.use(matAntRod)
		ink = inkNear
	case aq > 0.7:
		ink = inkLight
	}
	for dz := -2; dz <= 2; dz++ {
		for dx := -2; dx <= 2; dx++ {
			if dx*dx+dz*dz <= 2 || dx*dx+dz*dz == 4 && aq > 0.7 {
				x, y := g.dot(float64(dx)/antAspect, z+float64(dz))
				c.set(x, y, ink)
			}
		}
	}
}
