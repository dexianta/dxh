package pixel

import "math"

// Drawing /pixel slits. The apparatus is laid along a beam axis — top to bottom in a tall
// open column, left to right otherwise — in units of the detector's half-width S (dots):
// the laser, its plane waves, the barrier and its slits (at 0), the diffracted waves, the
// detector band seen face-on and the histogram beyond it.

const (
	slitsAcross    = 1.12  // half-width of the barrier and the waves (units)
	slitsBarrier   = 0.05  // the barrier's thickness
	slitsBeamGap   = 0.36  // plane waves between the laser and the barrier
	slitsLaserLen  = 0.28  // the laser's housing
	slitsBandGap   = 0.045 // between the waves and the detector
	slitsBand      = 0.3   // the detector band's depth
	slitsHistGap   = 0.1   // between the detector and the histogram (≥ a cell, so flashes never touch it)
	slitsHistLen   = 0.27  // the histogram's tallest bar
	slitsGhost     = 16    // ticks the fringes take to sink to a ghost (or come back)
	slitsFront     = -(slitsBarrier + slitsBeamGap + slitsLaserLen)
	slitsBack      = slitsL + slitsBandGap + slitsBand + slitsHistGap + slitsHistLen
	slitsSpeed     = 0.3 / warpIdleDrift                // the waves' crawl: dots per unit of idle drift (~0.3 dots a tick at any size)
	slitsLaserHalf = 1.5*slitsD/2 + slitsWidth/2 + 0.16 // the housing, wide enough for every run's beam
)

// slitsGeom places the apparatus: the slits' midpoint (bx, by) and S dots to a unit.
type slitsGeom struct {
	vert   bool
	bx, by float64
	s      float64
}

func slitsLayout(c *dotCanvas, an spaceAnchor) slitsGeom {
	w, h := float64(c.w), float64(c.h)
	x0, x1, y0, y1 := 0.0, w, an.chatTop, math.Min(an.chatBottom, h)
	if an.r >= 30 && an.bottom-an.top >= 40 && an.cx > w*0.55 { // the open column beside the prose
		x0, x1, y0, y1 = math.Max(0, an.cx-an.r), math.Min(w, an.cx+an.r), an.top, math.Min(an.bottom, h)
	}
	y1 -= 4 // clear of the HUD's row
	rw, rh := x1-x0, y1-y0
	g := slitsGeom{vert: rh > rw*1.1}
	across, along := rh, rw
	if g.vert {
		across, along = rw, rh
	}
	g.s = math.Max(10, math.Min((across/2-3)/slitsAcross, (along-6)/(slitsBack-slitsFront)))
	start := float64(float64((x0+x1)/2) - float64((slitsBack-slitsFront)*g.s)/2)
	if g.vert {
		start = float64((y0+y1)/2) - float64((slitsBack-slitsFront)*g.s)/2
		g.bx, g.by = math.Round((x0+x1)/2), math.Round(start-float64(slitsFront*g.s))
	} else {
		g.bx, g.by = math.Round(start-float64(slitsFront*g.s)), math.Round((y0+y1)/2)
	}
	return g
}

// dot maps a point u across and y along the beam (units) to the canvas.
func (g slitsGeom) dot(u, y float64) (int, int) {
	if g.vert {
		return int(math.Round(g.bx + float64(u*g.s))), int(math.Round(g.by + float64(y*g.s)))
	}
	return int(math.Round(g.bx + float64(y*g.s))), int(math.Round(g.by + float64(u*g.s)))
}

// unit maps a dot back to (across, along) units.
func (g slitsGeom) unit(x, y int) (float64, float64) {
	if g.vert {
		return (float64(x) - g.bx) / g.s, (float64(y) - g.by) / g.s
	}
	return (float64(y) - g.by) / g.s, (float64(x) - g.bx) / g.s
}

// box is the canvas rectangle spanned by the units rectangle u0..u1 × y0..y1.
func (g slitsGeom) box(u0, u1, y0, y1 float64) (x0, y0d, x1, y1d int) {
	ax, ay := g.dot(u0, y0)
	bx, by := g.dot(u1, y1)
	return min(ax, bx), min(ay, by), max(ax, bx), max(ay, by)
}

// slitsCache holds the diffracted waves' two complex amplitudes and their phases in cycles
// for every dot between the barrier and the detector (they depend only on the canvas, the
// layout and the run's apparatus).
type slitsCache struct {
	w, h, cfg      int
	g              slitsGeom
	x0, y0, nw, nh int
	re, im, cyc    [2][]float32
	in             []bool
}

func (s *slitsBio) field(c *dotCanvas, g slitsGeom, cfg int) *slitsCache {
	if k := s.cache; k != nil && k.w == c.w && k.h == c.h && k.cfg == cfg && k.g == g {
		return k
	}
	k := &slitsCache{w: c.w, h: c.h, cfg: cfg, g: g}
	x0, y0, x1, y1 := g.box(-slitsAcross, slitsAcross, 0, slitsL)
	x0, y0, x1, y1 = max(0, x0), max(0, y0), min(c.w-1, x1), min(c.h-1, y1)
	k.x0, k.y0 = x0, y0
	k.nw, k.nh = max(0, x1-x0+1), max(0, y1-y0+1)
	n := k.nw * k.nh
	for j := 0; j < 2; j++ {
		k.re[j], k.im[j], k.cyc[j] = make([]float32, n), make([]float32, n), make([]float32, n)
	}
	k.in = make([]bool, n)
	sc := slitsCfgs[cfg]
	for yy := 0; yy < k.nh; yy++ {
		for xx := 0; xx < k.nw; xx++ {
			u, y := g.unit(x0+xx, y0+yy)
			if y <= 0.2/g.s || y > slitsL || math.Abs(u) > slitsAcross {
				continue
			}
			i := yy*k.nw + xx
			f := slitsField(sc, u, y)
			k.in[i] = true
			// Drawn with the cylindrical waves' 1/√r fall-off taken out, so the far crests
			// stay as visible as the near ones.
			gain := math.Sqrt(math.Hypot(u, y))
			for j := 0; j < 2; j++ {
				k.re[j][i], k.im[j][i], k.cyc[j][i] = float32(f.re[j]*gain), float32(f.im[j]*gain), float32(f.cyc[j])
			}
		}
	}
	s.cache = k
	return k
}

// slitsMats are a wavelength's landing flash, lasting mark and wave.
func slitsMats(cfg int) (hit, mark, wave pixelMat) {
	switch slitsCfgs[cfg].nm {
	case 633:
		return matSlitsRedHit, matSlitsRed, matSlitsRedWave
	case 405:
		return matSlitsVioHit, matSlitsVio, matSlitsVioWave
	}
	return matSlitsGreenHit, matSlitsGreen, matSlitsGreenWave
}

// slitsView is what one frame needs to know.
type slitsView struct {
	c      *dotCanvas
	g      slitsGeom
	s      *slitsBio
	cfg    int     // the apparatus in place
	d      float64 // the slits' spacing (sliding between runs)
	light  float64 // the waves' strength: 0 shutter shut … 1 open
	wp     float64 // the polarisers: 0 out … 1 in
	ghost  float64 // the main run's marks sinking to a ghost while they're in
	mix    float64 // the waves turning from interference to a mixture while they're in
	t      float64 // the waves' phase (cycles, 0…1)
	whole  int     // and its whole cycles (wrapped), numbering the wavefronts
	energy float64
}

func drawSlits(c *dotCanvas, an spaceAnchor, st ambientState, s *slitsBio) {
	g := slitsLayout(c, an)
	v := &slitsView{c: c, g: g, s: s, cfg: s.main.cfg, energy: st.energy()}
	if s.main.hits == nil && s.side.hits != nil {
		v.cfg = s.side.cfg
	}
	n := float64(s.now)
	sc := slitsCfgs[v.cfg]
	v.d = s.dShown
	v.light = smoothstep(0, 1, float64(s.light)/slitsFadeIn)
	if s.sideOn > 0 {
		v.wp = math.Min(smoothstep(float64(s.sideOn), float64(s.sideOn+slitsSlide), n),
			1-smoothstep(float64(s.sideTo), float64(s.sideTo+slitsSlide), n))
		v.mix = math.Min(smoothstep(float64(s.sideOn), float64(s.sideOn+slitsFadeIn), n),
			1-smoothstep(float64(s.sideTo), float64(s.sideTo+slitsFadeIn), n))
		v.ghost = math.Min(smoothstep(float64(s.sideOn), float64(s.sideOn+slitsGhost), n),
			1-smoothstep(float64(s.sideTo), float64(s.sideTo+slitsGhost), n))
	}
	// The waves' phase: whole cycles kept apart, so wavefronts keep their numbers as it wraps.
	ph := float64(st.drift*slitsSpeed) / float64(sc.lam*g.s)
	whole := math.Floor(ph)
	v.t, v.whole = ph-whole, int(wrapModF(whole, 1<<20))

	v.table()
	v.waves()
	v.beam()
	v.laser()
	v.barrier()
	v.detector()
	v.histogram()
}

// table scatters the faint tapped holes of the optical table over the whole canvas, clear
// of the apparatus.
func (v *slitsView) table() {
	x0, y0, x1, y1 := v.g.box(-slitsAcross-0.04, slitsAcross+0.04, slitsFront-0.04, slitsBack+0.03)
	v.c.use(matNone)
	pitch := max(10, int(math.Round(v.g.s*0.2)))
	for y := pitch / 2; y < v.c.h; y += pitch {
		for x := pitch / 2; x < v.c.w; x += pitch {
			if x >= x0 && x <= x1 && y >= y0 && y <= y1 {
				continue
			}
			v.c.set(x, y, inkFar)
		}
	}
}

// waves draws the light beyond the slits: crests of Re(ψ e^{−iωt}). Unmarked, ψ = ψ₁+ψ₂
// and the crests break along the nodal lines; marked, each wavefront leaves through one slit
// or the other (a mixture), so nothing cancels.
func (v *slitsView) waves() {
	if v.light <= 0 {
		return
	}
	k := v.s.field(v.c, v.g, v.cfg)
	_, _, wave := slitsMats(v.cfg)
	v.c.use(wave)
	ph := 2 * math.Pi * v.t
	cs, sn := math.Cos(ph), math.Sin(ph)
	gain := v.light * (0.85 + float64(0.15*v.energy))
	salt := uint32(6200 + v.s.sideOn)
	for yy := 0; yy < k.nh; yy++ {
		for xx := 0; xx < k.nw; xx++ {
			i := yy*k.nw + xx
			if !k.in[i] {
				continue
			}
			x, y := k.x0+xx, k.y0+yy
			u, along := v.g.unit(x, y)
			c1 := float64(float64(k.re[0][i])*cs) + float64(float64(k.im[0][i])*sn)
			c2 := float64(float64(k.re[1][i])*cs) + float64(float64(k.im[1][i])*sn)
			dens := 0.0
			if v.mix < 1 {
				dens = smoothstep(0.3, 1.1, c1+c2)
			}
			if v.mix > 0 {
				w := 0.0
				for j, cj := range [2]float64{c1, c2} {
					e := int(math.Floor(float64(k.cyc[j][i])-v.t+0.5)) - v.whole
					if (hash01(e, salt) < 0.5) == (j == 0) {
						w = math.Max(w, smoothstep(0.15, 0.55, cj))
					}
				}
				dens = float64(dens*(1-v.mix)) + float64(w*v.mix)
			}
			dens *= gain * smoothstep(slitsAcross, slitsAcross-0.14, math.Abs(u)) * smoothstep(slitsL, slitsL-0.05, along)
			if dither(x, y, dens) {
				// Brighter where the light is strong near the slits: a property of the place,
				// not the moment, so crests don't flicker between inks as they pass.
				ink := inkFar
				if along < 0.35 && v.mix < 0.5 {
					re, im := float64(k.re[0][i]+k.re[1][i]), float64(k.im[0][i]+k.im[1][i])
					if float64(re*re)+float64(im*im) > 1.6 {
						ink = inkMid
					}
				}
				v.c.set(x, y, ink)
			}
		}
	}
}

// beamHalf is the laser beam's half-width: wide enough to light both slits.
func (v *slitsView) beamHalf() float64 { return v.d/2 + slitsWidth/2 + 0.1 }

// beam draws the laser's plane waves marching to the barrier.
func (v *slitsView) beam() {
	if v.light <= 0 {
		return
	}
	_, _, wave := slitsMats(v.cfg)
	v.c.use(wave)
	half := v.beamHalf()
	lam := slitsCfgs[v.cfg].lam
	x0, y0, x1, y1 := v.g.box(-half, half, -slitsBarrier-slitsBeamGap, -slitsBarrier)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			u, along := v.g.unit(x, y)
			if along >= -slitsBarrier || along < -slitsBarrier-slitsBeamGap {
				continue
			}
			c := math.Cos(2 * math.Pi * wrapModF(along/lam-v.t, 1))
			dens := smoothstep(0.55, 0.95, c) * v.light * (0.8 + float64(0.2*v.energy)) *
				smoothstep(half, half-0.08, math.Abs(u))
			if dither(x, y, dens) {
				ink := inkFar
				if along > -slitsBarrier-slitsBeamGap/2 {
					ink = inkMid
				}
				v.c.set(x, y, ink)
			}
		}
	}
}

// laser draws the housing: a slate box with an inset panel and a pilot lamp, its output
// face glowing in the laser's colour while the shutter is open.
func (v *slitsView) laser() {
	half := slitsLaserHalf
	y0u, y1u := slitsFront, -slitsBarrier-slitsBeamGap
	v.c.use(matSlitsSlate)
	x0, y0, x1, y1 := v.g.box(-half, half, y0u, y1u-0.02)
	v.c.rect(x0, y0, x1, y1, inkNear)
	for x := x0 + 2; x <= x1-2; x += 2 {
		v.c.set(x, y0+2, inkMid)
		v.c.set(x, y1-2, inkMid)
	}
	for y := y0 + 2; y <= y1-2; y += 2 {
		v.c.set(x0+2, y, inkMid)
		v.c.set(x1-2, y, inkMid)
	}
	hit, mark, _ := slitsMats(v.cfg)
	// The pilot lamp, near one corner.
	lx, ly := v.g.dot(half-0.1, y0u+0.08)
	v.c.use(mark)
	ink := inkMid
	if v.light > 0.5 {
		v.c.use(hit)
		ink = inkLight
	}
	v.c.fillRect(lx-1, ly-1, lx, ly, ink)
	if v.light <= 0 {
		return
	}
	ax, ay := v.g.dot(-v.beamHalf()+0.04, y1u)
	bx, by := v.g.dot(v.beamHalf()-0.04, y1u)
	v.c.line(ax, ay, bx, by, ink)
}

// barrier draws the wall with its two slits, and the crossed polarisers when they're in.
func (v *slitsView) barrier() {
	v.c.use(matSlitsSlate)
	a := slitsWidth / 2
	x0, y0, x1, y1 := v.g.box(-slitsAcross, slitsAcross, -slitsBarrier, 0)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			u, _ := v.g.unit(x, y)
			if math.Abs(math.Abs(u)-v.d/2) < a {
				continue
			}
			if dither(x, y, smoothstep(slitsAcross+0.02, slitsAcross-0.2, math.Abs(u))) {
				v.c.set(x, y, inkNear)
			}
		}
	}
	if v.wp <= 0 {
		return
	}
	// Polarisers: horizontal hatching over one slit, vertical over the other.
	v.c.use(matSlitsPolar)
	for j, side := range [2]float64{-1, 1} {
		cu := float64(side * v.d / 2)
		px0, py0, px1, py1 := v.g.box(cu-a-0.03, cu+a+0.03, -slitsBarrier-0.1, -slitsBarrier-0.025)
		for y := py0; y <= py1; y++ {
			for x := px0; x <= px1; x++ {
				ru, _ := v.g.unit(x, y)
				if hash01(x*7919+y*104729, 6301) >= v.wp {
					continue
				}
				edge := x == px0 || x == px1 || y == py0 || y == py1
				// Along the slit's length (the barrier's direction) for one, across for the other.
				lineAlongBarrier := y%2 == 0
				if !v.g.vert {
					lineAlongBarrier = x%2 == 0
				}
				lineAcross := int(math.Floor(float64((ru-cu)*v.g.s)))%2 == 0
				if edge || (j == 0 && lineAlongBarrier) || (j == 1 && lineAcross) {
					v.c.set(x, y, inkNear)
				}
			}
		}
	}
}

// detector draws the band, the marks of the photons landed so far, and the newest flashes.
func (v *slitsView) detector() {
	g := v.g
	top, bot := slitsL+slitsBandGap, slitsL+slitsBandGap+slitsBand
	// The band's frame: a faint dotted outline.
	v.c.use(matNone)
	x0, y0, x1, y1 := g.box(-1.02, 1.02, top, bot)
	for x := x0; x <= x1; x += 2 {
		v.c.set(x, y0, inkFar)
		v.c.set(x, y1, inkFar)
	}
	for y := y0; y <= y1; y += 2 {
		v.c.set(x0, y, inkFar)
		v.c.set(x1, y, inkFar)
	}
	s := v.s
	for i := range s.gone {
		v.marks(&s.gone[i], top, bot, 0)
	}
	v.marks(&s.main, top, bot, v.ghost)
	v.marks(&s.side, top, bot, 0)
	for _, r := range []*slitsRun{&s.main, &s.side} {
		v.flashes(r, top, bot)
	}
}

func (v *slitsView) hitDot(h slitsHit, top, bot float64) (int, int) {
	u := float64(h.x)/65535*2 - 1
	y := top + float64((0.07+float64(0.86*float64(h.z)/256))*(bot-top))
	return v.g.dot(u, y)
}

// marks draws a run's lasting marks: dim green, a ghost while the polarisers are in, and
// dissolving dot by dot once the run is over.
func (v *slitsView) marks(r *slitsRun, top, bot float64, ghost float64) {
	if r.hits == nil {
		return
	}
	hit, mark, wave := slitsMats(r.cfg)
	gone := 0.0
	if r.end > 0 {
		gone = float64(v.s.now-r.end) / slitsDissolve
	}
	now := int32(v.s.now)
	for i, h := range r.hits {
		age := now - h.born
		if age < 2 && r.end == 0 {
			continue // still a flash
		}
		if gone > 0 && hash01(i, uint32(6401+r.start)) < gone {
			continue
		}
		x, y := v.hitDot(h, top, bot)
		switch {
		case ghost > 0:
			// Sinking to a sparse ghost as the polarisers go in (a cell it shares with a
			// new mark takes the mark's colour, so most of it must go).
			if k := hash01(i, uint32(6411+r.start)); k > 0.22 && (k-0.22)/0.78 < ghost {
				continue
			}
			if ghost < 0.3+float64(0.6*hash01(i, uint32(6421+r.start))) { // each dims in its own time
				v.c.use(mark)
				v.c.set(x, y, inkNear)
				continue
			}
			v.c.use(wave)
			v.c.set(x, y, inkFar)
		case age < 7 && r.end == 0:
			v.c.use(hit)
			v.c.set(x, y, inkNear)
		default:
			v.c.use(mark)
			v.c.set(x, y, inkNear)
		}
	}
}

// flashes draws the photons landing this moment: a bright dot with a faint glint.
func (v *slitsView) flashes(r *slitsRun, top, bot float64) {
	if r.hits == nil || r.end > 0 {
		return
	}
	hit, _, _ := slitsMats(r.cfg)
	v.c.use(hit)
	now := int32(v.s.now)
	for i := len(r.hits) - 1; i >= 0; i-- {
		h := r.hits[i]
		age := now - h.born
		if age >= 2 {
			break
		}
		x, y := v.hitDot(h, top, bot)
		v.c.set(x, y, inkLight)
	}
}

// histogram draws the counts across the detector as a bar every other dot, growing
// towards the curve they're heading for (the intensity the photons are drawn from). While
// the polarisers go in or out, the which-path run's chart replaces the main one column by
// column.
func (v *slitsView) histogram() {
	s := v.s
	if s.main.hits != nil {
		v.chart(&s.main, float64(slitsFull), func(h float64) bool { return h >= v.ghost })
	}
	if s.side.hits != nil && v.ghost > 0 {
		v.chart(&s.side, float64(slitsWPTicks*slitsIdleRate)/1000, func(h float64) bool { return h < v.ghost })
	}
}

// chart draws run's histogram in the columns whose hash it keeps.
func (v *slitsView) chart(r *slitsRun, target float64, keep func(h float64) bool) {
	g := v.g
	base := slitsL + slitsBandGap + slitsBand + slitsHistGap
	lo := int(math.Round(float64(-1 * g.s)))
	hi := int(math.Round(g.s))
	n := hi - lo + 1
	mine := func(j int) bool { return keep(hash01(j, 6501)) }
	counts := make([]float64, n+2)
	for _, h := range r.hits {
		u := float64(h.x)/65535*2 - 1
		j := int(math.Round(float64(u*g.s))) - lo
		if j >= 0 && j < n {
			counts[j+1]++
		}
	}
	tab := v.s.tables.of(r.cfg, r.wp)
	share := make([]float64, n)
	best := 0.0
	for j := 0; j < n; j++ {
		u0 := (float64(lo+j) - 0.5) / g.s
		share[j] = tab.share(u0, u0+1/g.s)
		best = math.Max(best, share[j])
	}
	if best <= 0 {
		return
	}
	full := float64(slitsHistLen * g.s)
	// The curve, a faint dotted line.
	v.c.use(matSlitsHist)
	px, py := 0, 0
	for j := 0; j < n; j++ {
		x, y := g.dot(float64(lo+j)/g.s, base+math.Round(float64(share[j]/best)*full)/g.s)
		if j > 0 && mine(j) {
			v.c.lineStep(px, py, x, y, inkFar, 2)
		}
		px, py = x, y
	}
	// The bars.
	_, mark, _ := slitsMats(r.cfg)
	for j := 0; j < n; j++ {
		if (lo+j)%2 != 0 || !mine(j) {
			continue
		}
		u := float64(lo+j) / g.s
		smooth := float64(counts[j]+float64(2*counts[j+1])+counts[j+2]) / 4
		bar := math.Round(math.Min(1.12, smooth/float64(target*best)) * full)
		if bar < 1 {
			continue
		}
		v.c.use(mark)
		ax, ay := g.dot(u, base)
		bx, by := g.dot(u, base+(bar-1)/g.s)
		v.c.line(ax, ay, bx, by, inkMid)
		v.c.use(matSlitsHist)
		v.c.set(bx, by, inkNear)
	}
}
