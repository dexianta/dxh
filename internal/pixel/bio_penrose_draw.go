package pixel

import "math"

// Drawing /pixel penrose. The tiling is a round medallion centred on the sun: inside it the
// tiles are drawn in full — fine outlines (periwinkle round the kites, rose round the darts),
// a light wash of rose in the darts (the kites are left dark, so the darts' stars and bow
// ties read at a glance), and over them the matching arcs, gold and teal, the brightest
// thing in the picture. Towards the rim the arcs dim and the wash thins out, and beyond it
// the tiling goes on as a faint dotted texture, so the medallion is a lit window onto a
// plane that never ends. Each frame shows one or two generations: the current one and,
// inside a ring spreading out from the centre, the next, φ times finer.
//
// The braille cell has one colour, so the arcs are drawn in the strongest ink: a cell an
// arc passes through shows only the arc (the canvas drops its fainter dots), which keeps
// the curves clean where they cross the outlines and the wash.

const (
	penPhi       = 1.618033988749895
	penLnPhi     = 0.48121182505960347
	penTurn      = -math.Pi / 10 // the sun turned so one kite's axis points straight up
	penFrontA    = 0.45          // the ring sets out from the centre at this point of a generation…
	penFrontB    = 0.92          // …crosses the medallion's rim at this one…
	penFrontC    = 0.97          // …and hurries on through the faint texture, off the canvas by this
	penSoft      = 4.0           // the ring's ragged edge (dots)
	penSeamA     = 0.22          // the next generation's new edges start to show, faintly…
	penSeamB     = 0.45          // …and are as clear as they get when the ring sets out
	penSeamMax   = 0.35          // (their density then)
	penShineK    = 2.6           // the shimmer's wavelength, in short edges
	penShineV    = 0.25          // wavelengths the shimmer travels per unit of drift…
	penShineVT   = 0.004         // …and per dot typed
	penDartWash  = 0.3           // the darts' wash: dot density at full strength
	penCore      = 0.66          // the medallion is at full strength out to this share of its radius…
	penRim       = 1.0           // …and has faded into the texture by its rim (inside the open area)
	penTraceV    = 8.5           // Enter: the light spreads to the rim in this many ticks…
	penTraceC    = 4.25          // …and runs along the curves twice as fast…
	penTraceHead = 0.6           // …a bright head (ticks)…
	penTraceTail = 5.0           // …trailing a glow this many short edges long
)

// penScratch is drawing's working memory, reused frame to frame.
type penScratch struct {
	lv    penLevels
	still penLevels // the backdrop's
	shine []float64 // per cell: the shimmer (NaN until needed)
	cur   penCurves // the matching curves of the two generations in view (for Enter)
	next  penCurves
}

// penView places the tiling on the canvas for one frame.
type penView struct {
	w, h      int
	cx, cy    float64    // the sun's centre (dots)
	bx, by    [4]float64 // the unit steps 1, ω, ω², ω³ on the canvas
	box       mbBox      // the open column (beyond it only the faint texture)
	clip      mbBox      // the halves worth generating meet this box
	feather   bool
	rad       float64 // the medallion's radius (dots)
	core, rim float64 // full strength out to core, faded out by rim (dots)
	e0        float64 // a short edge at the start of a generation (dots)
	unit      float64 // a short edge of the current generation (dots)
	front     float64 // the hand-over ring's radius (dots)
	far       float64 // the canvas's far corner from the centre (dots)
	traceV    float64 // Enter: how fast the light spreads (dots a tick)…
	traceC    float64 // …and runs along the curves
	seam      float64 // the next generation's new edges, ahead of the ring (density)
	shineK    float64 // the shimmer's wave number (per dot)
	shinePh   float64 // and its phase
	age       float64 // Enter: ticks since it fired (−1 when none)
	gen       int     // the current generation (0 … 3)

	crest  [2]float64 // where the shimmer lights the gold arcs, and the teal (variety)
	lx, ly float64    // Enter: where its light sets out from (the centre at seed 0)
}

// penDirs are the shimmer's five wave directions, 72° apart (one straight up).
var penDirs = func() (d [5][2]float64) {
	for k := range d {
		p := pz{1, 0, 0, 0}
		for i := 0; i < 2*k; i++ {
			p = p.mulOmega()
		}
		x, y := p.float() // 72°·k
		d[k] = [2]float64{-y, x}
	}
	return d
}()

// penGeometry is the medallion's centre and radius, and the box drawn in full: the open
// column beside the prose in the TUI, else the whole chat area.
func penGeometry(c *dotCanvas, an spaceAnchor) (cx, cy, rad float64, box mbBox) {
	w, h := float64(c.w), float64(c.h)
	if an.r >= 30 && an.bottom-an.top >= 40 && an.cx > w*0.55 { // the open column beside the prose
		top, bottom := an.top, math.Min(an.bottom, h)
		hy := (bottom - top) / 2
		return an.cx, top + hy, math.Min(an.r, hy), mbBox{int(an.cx-an.r) - 2, int(top), int(an.cx+an.r) + 3, int(bottom)}
	}
	top, bottom := an.chatTop, math.Min(an.chatBottom, h)
	hy := (bottom - top) / 2
	return w / 2, top + hy, math.Min(w/2, hy), mbBox{0, 0, c.w, c.h}
}

// penEdge0 is a short edge's length, in dots, at the start of a generation (it grows to φ
// times that before the next generation takes over).
func penEdge0(rad float64) float64 { return clampF(rad/5, 8.5, 15) }

func newPenView(c *dotCanvas, an spaceAnchor, st ambientState) *penView {
	return newPenViewAt(c, an, st, penClock(st))
}

// newPenViewAt is the view at loop position u (0 … 4).
func newPenViewAt(c *dotCanvas, an spaceAnchor, st ambientState, u float64) *penView {
	v := &penView{w: c.w, h: c.h, age: -1}
	v.cx, v.cy, v.rad, v.box = penGeometry(c, an)
	v.feather = mbFeather(v.box, c)
	v.clip = v.box
	v.core, v.rim = float64(v.rad*penCore), float64(v.rad*penRim)

	v.gen = min(int(u), 3)
	f := u - float64(v.gen)
	v.e0 = penEdge0(v.rad)
	scale := float64(v.e0 * mbExp(float64(u*penLnPhi)))
	v.unit = float64(v.e0 * mbExp(float64(f*penLnPhi)))
	sn, cs := mbSinCos(penTurn)
	for i := range penBasis {
		x, y := penBasis[i][0], penBasis[i][1]
		v.bx[i] = float64(scale * (float64(x*cs) - float64(y*sn)))
		v.by[i] = -float64(scale * (float64(x*sn) + float64(y*cs)))
	}

	// The ring: from the centre at penFrontA out across the medallion (slowly, where it can
	// be seen) to its rim at penFrontB, then past the canvas's far corner by penFrontC.
	far := 0.0
	cw, ch := float64(c.w), float64(c.h)
	for _, p := range [4][2]float64{{0, 0}, {cw, 0}, {0, ch}, {cw, ch}} {
		dx, dy := p[0]-v.cx, p[1]-v.cy
		far = math.Max(far, math.Sqrt(float64(dx*dx)+float64(dy*dy)))
	}
	v.far = far
	rim := v.rim + 2*penSoft
	v.front = -penSoft - 1 + float64(rim*mbSmooth(penFrontA, penFrontB, f)) +
		float64(math.Max(far+2*penSoft-rim, 0)*mbSmooth(penFrontB, penFrontC, f))
	v.seam = float64(penSeamMax * mbSmooth(penSeamA, penSeamB, f))

	// The shimmer: five plane waves at 72°, in step at the centre (so it keeps the tiling's
	// 5-fold symmetry), its crests rippling slowly outwards. It is a light over the tiling,
	// not part of it, so its wavelength holds still while the tiles grow (and it runs on
	// unbroken through the loop's seam).
	v.shineK = 2 * math.Pi / float64(penShineK*v.e0)
	travel := float64(st.drift*penShineV) + float64(st.pos*penShineVT)
	v.shinePh = float64(2*math.Pi) * wrapModF(travel, 1)
	v.crest = [2]float64{0.55, 0.55}

	// Enter's light is paced to the medallion, so it takes as long at every size.
	v.traceV, v.traceC = v.rad/penTraceV, v.rad/penTraceC
	v.lx, v.ly = v.cx, v.cy
	if st.event > 0 {
		v.age = float64(st.eventAge())
	}
	if st.seed != 0 {
		v.vary(st)
	}
	return v
}

// vary sets this showing's small details (variety; none at seed 0): the shimmer's phase and
// a touch of its wavelength, how readily it lights each colour of arc (so one showing leans
// gold, another teal), and, per Enter, where the light sets out — the sun itself or a point
// off it, paced to reach the far side of the rim as soon as it would from the centre.
func (v *penView) vary(st ambientState) {
	v.shineK = float64(v.shineK * (1 + float64(0.1*st.vary(0x3B01, 0))))
	v.shinePh = wrapModF(v.shinePh+float64(math.Pi*(st.vary(0x3B02, 0)+1)), 2*math.Pi)
	v.crest = [2]float64{0.55 + float64(0.1*st.vary(0x3B03, 0)), 0.55 + float64(0.1*st.vary(0x3B03, 1))}
	if st.event <= 0 {
		return
	}
	k := st.eventKey()
	if st.chance(0x3B04, k, 0.25) {
		return // from the sun, as it always did
	}
	off := float64(v.rad * (0.22 + float64(0.08*st.vary(0x3B05, k))))
	sn, cs := mbSinCos(float64(math.Pi * st.vary(0x3B06, k)))
	v.lx, v.ly = v.cx+float64(off*cs), v.cy-float64(off*sn)
	v.traceV = (v.rad + off) / penTraceV
	v.traceC = (v.rad + off) / penTraceC
}

// lightR is dot (x, y)'s distance from where Enter's light set out.
func (v *penView) lightR(x, y int) float64 {
	dx, dy := float64(x)+0.5-v.lx, float64(y)+0.5-v.ly
	return math.Sqrt(float64(dx*dx) + float64(dy*dy))
}

// at is p on the canvas.
func (v *penView) at(p pz) (x, y float64) {
	x, y = v.cx, v.cy
	for i := range p {
		a := float64(p[i])
		x += float64(a * v.bx[i])
		y += float64(a * v.by[i])
	}
	return x, y
}

// radius is dot (x, y)'s distance from the centre.
func (v *penView) radius(x, y int) float64 {
	dx, dy := float64(x)+0.5-v.cx, float64(y)+0.5-v.cy
	return math.Sqrt(float64(dx*dx) + float64(dy*dy))
}

// glow is the medallion's strength at dot (x, y): 1 inside its core, fading to 0 at its
// rim, and 0 beyond the open column.
func (v *penView) glow(x, y int) float64 {
	if !v.box.has(x, y) {
		return 0
	}
	g := 1 - mbSmooth(v.core, v.rim, v.radius(x, y))
	if v.feather {
		g = float64(g * (1 - mbFade(v.box, x, y)))
	}
	return g
}

// finer reports a dot the ring has passed: it shows the next generation.
func (v *penView) finer(x, y int) bool {
	return v.radius(x, y) < v.front+float64(penSoft*(hash01(y*7919+x, 7301)-0.5))
}

// keep culls: a half whose bounding box misses the clip box has nothing to draw.
func (v *penView) keep(hf *penHalf) bool {
	ax, ay := v.at(hf.a)
	bx, by := v.at(hf.b)
	cx, cy := v.at(hf.c)
	x0, x1 := math.Min(ax, math.Min(bx, cx)), math.Max(ax, math.Max(bx, cx))
	y0, y1 := math.Min(ay, math.Min(by, cy)), math.Max(ay, math.Max(by, cy))
	return x1 >= float64(v.clip.x0-2) && y1 >= float64(v.clip.y0-2) &&
		x0 <= float64(v.clip.x1+2) && y0 <= float64(v.clip.y1+2)
}

// penLine visits the dots of segment p–q, the same dots whichever way round it is given.
func (v *penView) penLine(p, q pz, dot func(x, y int)) {
	if q.less(p) {
		p, q = q, p
	}
	x0, y0 := v.at(p)
	x1, y1 := v.at(q)
	dx, dy := x1-x0, y1-y0
	n := max(int(math.Ceil(math.Max(math.Abs(dx), math.Abs(dy)))), 1)
	px, py := math.MinInt, math.MinInt
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		x, y := int(math.Floor(x0+float64(dx*t))), int(math.Floor(y0+float64(dy*t)))
		if x != px || y != py {
			dot(x, y)
			px, py = x, y
		}
	}
}

// penArc visits the dots of the circular arc about ctr from p0 to p1 (|p0 − ctr| = |p1 −
// ctr|, less than a half turn apart), with t running 0 → 1 along it.
func (v *penView) penArc(ctr, p0, p1 pz, dot func(x, y int, t float64)) {
	ox, oy := v.at(ctr)
	ax, ay := v.at(p0)
	bx, by := v.at(p1)
	ax, ay, bx, by = ax-ox, ay-oy, bx-ox, by-oy
	r := math.Sqrt(float64(ax*ax) + float64(ay*ay))
	chord := math.Sqrt(float64((bx-ax)*(bx-ax)) + float64((by-ay)*(by-ay)))
	n := int(math.Ceil(float64(chord*2.2))) + 2
	px, py := math.MinInt, math.MinInt
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		x, y := ax+float64((bx-ax)*t), ay+float64((by-ay)*t)
		l := math.Sqrt(float64(x*x) + float64(y*y))
		if l == 0 {
			continue
		}
		k := r / l
		qx, qy := int(math.Floor(ox+float64(x*k))), int(math.Floor(oy+float64(y*k)))
		if qx != px || qy != py {
			dot(qx, qy, t)
			px, py = qx, qy
		}
	}
}

// penArcs are a half-tile's two matching arcs: (centre, end on an edge, end on the axis)
// for the gold one (round a kite's head, radius 1, or a dart's tip, radius 1/φ) and the
// teal one (round a kite's tail, radius 1/φ, or a dart's notch, radius 1/φ²), in short
// edges. Each meets its edge and the axis at golden-ratio points, exactly in Z[ω], so arcs
// from neighbouring tiles meet where they cross.
func penArcs(hf *penHalf) (gold, teal [3]pz) {
	a, b, c := hf.a, hf.b, hf.c
	if !hf.dart {
		gold = [3]pz{a, a.add(b.sub(a).divPhi()), a.add(c.sub(a).divPhi())}
		teal = [3]pz{c, c.add(b.sub(c).divPhi()), c.add(a.sub(c).divPhi().divPhi())}
		return gold, teal
	}
	gold = [3]pz{a, a.add(b.sub(a).divPhi().divPhi()), a.add(c.sub(a).divPhi())}
	teal = [3]pz{c, c.add(b.sub(c).divPhi().divPhi()), c.add(a.sub(c).divPhi().divPhi())}
	return gold, teal
}

// penArcLen is the length of a half-tile's arc, in short edges: its radius times the
// half-tile's angle there (kite head 36°, tail 72°; dart tip 36°, notch 108°).
func penArcLen(dart, teal bool) float64 {
	switch {
	case !dart && !teal:
		return math.Pi / 5
	case !dart:
		return 2 * math.Pi / 5 / penPhi
	case !teal:
		return math.Pi / 5 / penPhi
	}
	return 3 * math.Pi / 5 / (penPhi * penPhi)
}

// shimmerAt is the shimmer over cell (col, row): five plane waves summed, 1 where they
// all crest together.
func (v *penView) shimmerAt(s *penScratch, col, row int) float64 {
	i := row*((v.w+1)/2) + col
	if !math.IsNaN(s.shine[i]) {
		return s.shine[i]
	}
	x, y := float64(col*2)+1-v.cx, float64(row*4)+2-v.cy
	g := 0.0
	for _, d := range penDirs {
		_, cs := mbSinCos(float64(v.shineK*(float64(d[0]*x)+float64(d[1]*y))) - v.shinePh)
		g += cs
	}
	s.shine[i] = g / 5
	return s.shine[i]
}

func drawPenrose(c *dotCanvas, an spaceAnchor, st ambientState, s *penScratch) {
	v := newPenView(c, an, st)
	if v.feather {
		penBackdrop(c, an, st, s)
	}
	// Which generations show: the current one until the ring has passed the far corner,
	// the next once the ring has set out (and, for its cracks, once they start to show).
	showCur, showNext := v.front-penSoft/2 < v.far, v.front+penSoft/2 > 0
	hi := v.gen
	if showNext || showCur && v.seam > 0 {
		hi = v.gen + 1
	}
	s.lv.build(v.gen, hi, v.keep)
	cur, next := s.lv.at(v.gen), s.lv.at(v.gen+1)
	cols, rows := (c.w+1)/2, (c.h+3)/4
	if len(s.shine) != cols*rows {
		s.shine = make([]float64, cols*rows)
	}
	for i := range s.shine {
		s.shine[i] = math.NaN()
	}
	inside := func(x, y int) bool { return x >= 0 && y >= 0 && x < c.w && y < c.h }
	if v.age >= 0 && showCur {
		s.cur.build(v, cur, v.unit)
	}
	if v.age >= 0 && showNext {
		s.next.build(v, next, float64(v.unit/penPhi))
	}

	for g, hs := range [2][]penHalf{cur, next} {
		finer := g == 1
		if finer && !showNext || !finer && !showCur {
			continue
		}
		mine := func(x, y int) bool { return inside(x, y) && v.finer(x, y) == finer }

		// The darts' wash: a light stipple of rose (the kites are left dark).
		c.use(matPenDart)
		for i := range hs {
			hf := &hs[i]
			if !hf.dart {
				continue
			}
			v.fillHalf(hf, func(x, y int) {
				if !mine(x, y) {
					return
				}
				if gl := v.glow(x, y); gl > 0 && dither(x, y, float64(penDartWash*gl)) {
					c.set(x, y, inkFar)
				}
			})
		}

		// The outlines: each half's long and short edge (its axis is no edge). Kites first,
		// then darts, so an edge a dart shares is drawn in the dart's rose. Beyond the
		// medallion they are the faint texture, every third dot.
		for pass := 0; pass < 2; pass++ {
			for i := range hs {
				hf := &hs[i]
				if hf.dart != (pass == 1) {
					continue
				}
				mat := matPenEdge
				if hf.dart {
					mat = matPenDartEdge
				}
				edge := func(x, y int) {
					if !mine(x, y) {
						return
					}
					gl := v.glow(x, y)
					if gl > 0 && hash01(y*7919+x, 7313) < float64(2*gl) {
						c.use(mat)
						c.set(x, y, inkMid)
					} else if (x+2*y)%3 == 0 && c.at(x, y) == inkNone && v.box.has(x, y) {
						c.use(matPenFaint)
						c.set(x, y, inkFar)
					}
				}
				v.penLine(hf.a, hf.b, edge)
				v.penLine(hf.b, hf.c, edge)
			}
		}

		// Ahead of the ring, the current generation's tiles start to show the cuts the next
		// will make: the new edges, faintly, like cracks.
		if !finer && v.seam > 0 {
			c.use(matPenEdge)
			for i := range next {
				hf := &next[i]
				crack := func(x, y int) {
					if !inside(x, y) || v.finer(x, y) || c.at(x, y) != inkNone && c.at(x, y) != inkFar {
						return
					}
					if gl := v.glow(x, y); gl > 0 && hash01(y*7919+x, 7317) < float64(v.seam*gl) {
						c.set(x, y, inkMid)
					}
				}
				v.penLine(hf.a, hf.b, crack)
				v.penLine(hf.b, hf.c, crack)
			}
		}

		// The matching arcs, lit where the shimmer crests, dimming towards the rim.
		curves := &s.cur
		if finer {
			curves = &s.next
		}
		for i := range hs {
			hf := &hs[i]
			gold, teal := penArcs(hf)
			for k, a := range [2][3]pz{gold, teal} {
				base, lit, dim := matPenGold, matPenGoldLit, matPenGoldDim
				if k == 1 {
					base, lit, dim = matPenTeal, matPenTealLit, matPenTealDim
				}
				var tr penTrace
				if v.age >= 0 {
					tr = curves.trace(v, 2*i+k)
				}
				v.penArc(a[0], a[1], a[2], func(x, y int, t float64) {
					if !mine(x, y) {
						return
					}
					gl := v.glow(x, y)
					if gl <= 0 || hash01(y*7919+x, 7319) >= float64(2.2*gl) {
						return
					}
					switch lv := tr.level(t, v.lightR(x, y)); {
					case lv == 2:
						c.use(matPenTrace)
						c.set(x, y, inkLight)
					case lv == 1 && hash01(y*7919+x, 7321) < tr.fade:
						c.use(lit)
						c.set(x, y, inkLight)
					case gl < 0.4:
						c.use(dim)
						c.set(x, y, inkHero)
					case v.shimmerAt(s, x>>1, y>>2) > v.crest[k]:
						c.use(lit)
						c.set(x, y, inkHero)
					default:
						c.use(base)
						c.set(x, y, inkHero)
					}
				})
			}
		}
	}
}

// penBackdrop is the faint texture beyond the open column, among the prose: the tiling
// going on, dotted, held still at a fixed scale (the zoom would set it crawling past the
// text, fastest furthest from the centre).
func penBackdrop(c *dotCanvas, an spaceAnchor, st ambientState, s *penScratch) {
	v := newPenViewAt(c, an, st, 0.5)
	v.clip = mbBox{0, 0, c.w, c.h}
	s.still.build(v.gen, v.gen, v.keep)
	c.use(matPenFaint)
	for _, hf := range s.still.at(v.gen) {
		dot := func(x, y int) {
			if x >= 0 && y >= 0 && x < c.w && y < c.h && !v.box.has(x, y) && (x+2*y)%3 == 0 {
				c.set(x, y, inkFar)
			}
		}
		v.penLine(hf.a, hf.b, dot)
		v.penLine(hf.b, hf.c, dot)
	}
}

// fillHalf visits the dots inside a half-tile (centres strictly inside its triangle).
func (v *penView) fillHalf(hf *penHalf, dot func(x, y int)) {
	ax, ay := v.at(hf.a)
	bx, by := v.at(hf.b)
	cx, cy := v.at(hf.c)
	x0 := max(int(math.Floor(math.Min(ax, math.Min(bx, cx)))), 0)
	x1 := min(int(math.Ceil(math.Max(ax, math.Max(bx, cx)))), v.w-1)
	y0 := max(int(math.Floor(math.Min(ay, math.Min(by, cy)))), 0)
	y1 := min(int(math.Ceil(math.Max(ay, math.Max(by, cy)))), v.h-1)
	orient := penCross(ax, ay, bx, by, cx, cy) > 0
	for y := y0; y <= y1; y++ {
		py := float64(y) + 0.5
		for x := x0; x <= x1; x++ {
			px := float64(x) + 0.5
			if (penCross(ax, ay, bx, by, px, py) > 0) != orient ||
				(penCross(bx, by, cx, cy, px, py) > 0) != orient ||
				(penCross(cx, cy, ax, ay, px, py) > 0) != orient {
				continue
			}
			dot(x, y)
		}
	}
}

// penCross is the cross product (b − a) × (p − a): which side of a→b point p is on.
func penCross(ax, ay, bx, by, px, py float64) float64 {
	return float64((bx-ax)*(py-ay)) - float64((by-ay)*(px-ax))
}
