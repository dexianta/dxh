package pixel

import "math"

// Drawing /pixel julia.

// juDust is the distance (dots) within which K_c is drawn as the silhouette it makes.
const juDust = 1.1

// juFill is how much of the frame K_c's widest extent fills.
const juFill = 0.9

// juView is the view of the plane for the walk at q: centred on 0 (K_c = −K_c), scaled so
// K_c fills the frame, stood upright in a tall frame — and zoomed out just enough, if need
// be, to keep K_c clear of the inset map's box.
func juView(fr mbFrame, q float64, inset mbBox) mbView {
	h := juExtents(q)
	ex, ey := h[0], h[juDirs/2]
	if fr.upright {
		ex, ey = ey, ex
	}
	s := math.Max(ex/(fr.hx/mbStretch), ey/fr.hy) / juFill
	// Centre on a dot boundary (or a dot's middle) so the mirror z ↦ −z maps dots to dots.
	v := mbView{gx: math.Floor(fr.gx) + 0.5, gy: math.Floor(fr.gy) + 0.5}
	v.ax, v.ay = fr.turn(1, 0)
	// K_c lies in the polygon n·p ≤ h(θ) for the 16 directions n = ±(cos θ, sin θ). At scale
	// 1 the inset's box covers the plane's rectangle with these corners; at scale s, s times
	// them. It is clear of K_c when some side separates them: n·p > h(θ) all over the box.
	var px, py [4]float64
	for k, d := range [4][2]int{{inset.x0 - 2, inset.y0}, {inset.x1, inset.y0}, {inset.x0 - 2, inset.y1 + 2}, {inset.x1, inset.y1 + 2}} {
		px[k], py[k] = v.at(float64(d[0]), float64(d[1]))
	}
	need := math.Inf(1)
	for k := 0; k < 2*juDirs; k++ {
		nx, ny := juDirCS[k%juDirs][0], juDirCS[k%juDirs][1]
		if k >= juDirs {
			nx, ny = -nx, -ny
		}
		m := math.Inf(1)
		for j := range px {
			m = math.Min(m, float64(nx*px[j])+float64(ny*py[j]))
		}
		if m > 0 {
			need = math.Min(need, float64(h[k%juDirs]*1.02)/m)
		}
	}
	s = math.Max(s, need)
	v.ax, v.ay = fr.turn(s, 0)
	return v
}

// juDirs is how many directions (over half a turn) K_c's support is tabled in: θ = kπ/8.
const juDirs = 8

var juDirCS = [juDirs][2]float64{
	{1, 0}, {0.9238795325112867, 0.3826834323650898}, {0.7071067811865476, 0.7071067811865476},
	{0.3826834323650898, 0.9238795325112867}, {0, 1}, {-0.3826834323650898, 0.9238795325112867},
	{-0.7071067811865476, 0.7071067811865476}, {-0.9238795325112867, 0.3826834323650898},
}

// juCap is the step cap: enough to tell slow escapes near J_c from K_c at this scale. At the
// parabolic and Siegel holds every orbit inside runs to the cap (they never settle), so
// there it is a little lower: still ample for the Fatou coordinate and the rings.
const (
	juCap     = 320
	juCapSlow = 240
)

// juLayer is a computed frame: the field and the dynamics it was drawn from.
type juLayer struct {
	f   *juField
	dyn *juDyn
	v   mbView
}

type juMemoKey struct {
	w, h   int
	v      mbView
	box    mbBox
	cx, cy float64
	siegel bool
}

type juMemoEntry struct {
	key  juMemoKey
	used int
	ok   bool
	f    juField
	dyn  juDyn
}

type juMemo struct {
	e     [2]juMemoEntry
	clock int
}

func (m *juMemo) layer(key juMemoKey) juLayer {
	m.clock++
	slot := 0
	for i := range m.e {
		if m.e[i].ok && m.e[i].key == key {
			m.e[i].used = m.clock
			return juLayer{f: &m.e[i].f, dyn: &m.e[i].dyn, v: key.v}
		}
		if m.e[i].used < m.e[slot].used {
			slot = i
		}
	}
	e := &m.e[slot]
	e.key, e.used, e.ok = key, m.clock, true
	e.dyn = juDynamics(key.cx, key.cy, key.siegel)
	k := juKernel{d: &e.dyn, maxIt: juCap, eps2: 1e-8, win: 96, lvScale: juLevelScale(&e.dyn)}
	if e.dyn.siegel || e.dyn.para >= 0 {
		k.maxIt = juCapSlow
	}
	e.f.compute(key.v, k, key.w, key.h, key.box)
	e.f.measureRim()
	return juLayer{f: &e.f, dyn: &e.dyn, v: key.v}
}

var juTints = [juMaxP]pixelMat{matJuBody, matJuTintA, matJuTintB, matJuTintC}

// juPainter paints dots from a layer.
type juPainter struct {
	juLayer
	tint    float64 // how strongly the basins wear their phase's tint (0 … 1)
	rings   float64 // how strongly the internal level curves show (0 … 1)
	seams   float64 // how strongly J_c shows where basins of different phase meet (0 … 1)
	lvScale float64 // level curves per unit of the internal level
}

// juHoldFade is 1 through a hold's middle, easing to 0 over its first and last fifth: the
// structure only a hold's exact c has (the parabolic petals' Fatou levels, the Siegel disk's
// invariant curves) eases in and out instead of appearing at a stroke.
func juHoldFade(at juAt) float64 {
	if !juLoop[at.item].hold() {
		return 0
	}
	return float64(mbSmooth(0, 0.2, at.u) * mbSmooth(1, 0.8, at.u))
}

// juLevelScale is how many level curves a unit of the internal level crosses. The level
// counts the cycles an orbit takes to settle; near a bifurcation (|Λ| → 1) that count grows
// like 1/ln(1/|Λ|), so it is rescaled by ln(1/|Λ|) (in units of ln 3; strongly attracting
// cycles keep one curve a cycle) and the curves keep their spacing as c moves. The Siegel
// disk's level is its ring's radius, six curves to the rim.
func juLevelScale(d *juDyn) float64 {
	switch {
	case d.siegel:
		return 6
	case d.para >= 0:
		return 0.5 // the petals' Fatou levels, one curve every other step
	case d.para < 0 && d.p > 0 && d.mult > 1e-3:
		return math.Min(1, float64(-mbLog(d.mult)/1.0986))
	}
	return 1
}

// juPainterFor sets how the interior is drawn for the walk at at.
func juPainterFor(l juLayer, at juAt) juPainter {
	pt := juPainter{juLayer: l, lvScale: juLevelScale(l.dyn)}
	d := l.dyn
	fade := juHoldFade(at)
	switch {
	case d.siegel:
		pt.rings = fade
	case d.para >= 0:
		pt.rings = fade
		if d.p > 1 {
			pt.tint = fade
		}
	case d.p > 0:
		// The level curves show at the holds only: while c moves they sweep through the
		// basins (how fast an orbit settles changes quickly with the cycle's multiplier), so
		// they ease in once the walk has stopped and out before it moves on. The tints fade
		// out as the cycle weakens: no colour or line changes at a stroke.
		pt.rings = float64(fade * mbSmooth(0.97, 0.8, d.mult))
		if d.p > 1 {
			pt.tint = mbSmooth(0.97, 0.75, d.mult)
		}
	}
	// J_c between basins of different phase runs through the finest structure, at the scale
	// of a dot, which reshuffles as c moves: drawn at the holds only, while c is still.
	pt.seams = float64(float64(fade*pt.tint) * 1.6)
	return pt
}

func drawJulia(c *dotCanvas, an spaceAnchor, st ambientState, s *juliaBio) {
	fr, box := mbGeometry(c, an)
	q := juClock(st)
	at := juWalk(q)
	it := &juLoop[at.item]
	siegel := it.hold() && it.stop == juSiegel
	ib, isc := juInsetBox(box, c, fr.upright)
	v := juView(fr, q, ib)
	l := s.memo.layer(juMemoKey{w: c.w, h: c.h, v: v, box: box, cx: at.cx, cy: at.cy, siegel: siegel})
	pt := juPainterFor(l, at)
	edge := mbFeather(box, c)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			faint := !box.has(x, y) || (edge && hash01(y*7919+x, 7117) < mbFade(box, x, y))
			pt.paint(c, x, y, faint)
		}
	}
	juKnockout(c, box)
	if s.inset == nil || s.inset.box != ib || s.inset.scale != isc {
		s.inset = juBuildInset(ib, isc)
	}
	s.inset.draw(c, at.cx, at.cy)
	if st.event > 0 {
		juDrawOrbit(c, l.v, box, at.cx, at.cy, st)
	}
}

// juOrbitLen is how many iterates of 0 Enter traces.
const juOrbitLen = 20

// juCritOrbit is the critical point's orbit: 0, c, c² + c, … (ok[k] false once it has
// escaped).
func juCritOrbit(cx, cy float64) (o [juOrbitLen][2]float64, n int) {
	x, y := 0.0, 0.0
	n = 1
	for k := 1; k < juOrbitLen; k++ {
		xx, yy, xy := float64(x*x), float64(y*y), float64(x*y)
		x, y = float64(xx-yy)+cx, float64(xy+xy)+cy
		if float64(x*x)+float64(y*y) > 64 {
			break
		}
		o[k] = [2]float64{x, y}
		n = k + 1
	}
	return o, n
}

// Enter's trace: a new iterate every juOrbitBeat ticks; the chords of the last juOrbitTrail
// steps stay drawn; it all fades over the event's last juOrbitFade ticks.
const (
	juOrbitBeat  = 0.75
	juOrbitTrail = 3
	juOrbitFade  = 5.0
)

// juDrawOrbit is Enter: the orbit of the critical point 0 traced into the picture, one
// iterate after another — each a gold bead, the newest bright, joined to the one before by a
// dotted chord — so you see where 0 goes, which decides everything about K_c: hopping round
// the attracting cycle basin to basin (the rabbit's body to its ears and back), creeping into
// the parabolic point, circling the Siegel disk, landing on the dendrite's repelling 2-cycle,
// or flying off when K_c is dust. Its second bead is c itself (f(0) = c), the point marked
// on the map.
func juDrawOrbit(c *dotCanvas, v mbView, box mbBox, cx, cy float64, st ambientState) {
	o, n := juCritOrbit(cx, cy)
	age := float64(st.eventAge())
	shown := min(int(age/juOrbitBeat)+1, n) // beads drawn so far
	fade := clampF((float64(pixelEventTicks)-age)/juOrbitFade, 0, 1)
	if fade <= 0 {
		return
	}
	// Everything is clipped to the detail box; an orbit flying off (K_c is dust) simply
	// leaves it, its chords drawn only between iterates still in view.
	in := func(x, y float64) bool {
		return x >= float64(box.x0) && x < float64(box.x1) && y >= float64(box.y0) && y < float64(box.y1)
	}
	keep := func(x, y int) bool { return in(float64(x)+0.5, float64(y)+0.5) }
	c.use(matJuMapLit)
	for k := max(1, shown-juOrbitTrail); k < shown && fade >= 1; k++ {
		x0, y0 := v.dot(o[k-1][0], o[k-1][1])
		x1, y1 := v.dot(o[k][0], o[k][1])
		if !in(x0, y0) || !in(x1, y1) {
			continue
		}
		juChord(c, x0, y0, x1, y1, keep)
	}
	for k := 0; k < shown; k++ {
		x, y := v.dot(o[k][0], o[k][1])
		if !in(x, y) {
			continue
		}
		// Older beads thin out as the trace fades.
		if fade < 1 && k < shown-1 && hash01(k*31+int(st.eventPos), 7231) > fade {
			continue
		}
		xi, yi := float64(roundInt(x)), float64(roundInt(y))
		if k == shown-1 {
			c.use(matJuBright)
			c.disc(xi, yi, float64(0.8+float64(1.2*fade)), inkLight, keep)
			continue
		}
		c.use(matJuMapLit)
		c.disc(xi, yi, 1.3, inkLight, keep)
	}
}

// juChord draws a dotted line from (x0, y0) to (x1, y1), every other dot, where keep allows.
func juChord(c *dotCanvas, x0, y0, x1, y1 float64, keep func(x, y int) bool) {
	dx, dy := x1-x0, y1-y0
	steps := int(math.Max(math.Abs(dx), math.Abs(dy)))
	for k := 2; k < steps-1; k += 2 {
		t := float64(k) / float64(steps)
		x, y := roundInt(x0+float64(dx*t)), roundInt(y0+float64(dy*t))
		if keep(x, y) {
			c.set(x, y, inkNear)
		}
	}
}

// juKnockout clears the faint dots from every cell J runs through inside box: a cell shows
// one colour (its strongest ink's), so the fill and glow sharing a cell with the outline
// would be drawn in the outline's ice; without them the cell is the line alone.
func juKnockout(c *dotCanvas, box mbBox) {
	for y0 := max(box.y0, 0) &^ 3; y0 < min(box.y1, c.h); y0 += 4 {
		for x0 := max(box.x0, 0) &^ 1; x0 < min(box.x1, c.w); x0 += 2 {
			line := false
			for y := y0; y < y0+4 && y < c.h; y++ {
				for x := x0; x < x0+2 && x < c.w; x++ {
					line = line || c.ink[y*c.w+x] >= inkNear
				}
			}
			if !line {
				continue
			}
			for y := y0; y < y0+4 && y < c.h; y++ {
				for x := x0; x < x0+2 && x < c.w; x++ {
					if k := c.ink[y*c.w+x]; k > inkNone && k < inkNear {
						c.ink[y*c.w+x], c.mat[y*c.w+x] = inkNone, matNone
					}
				}
			}
		}
	}
}

func (pt *juPainter) paint(c *dotCanvas, x, y int, faint bool) {
	f := pt.f
	i := f.at(x, y)
	k := f.kind[i]
	h := hash01(y*7919+x, 7205)
	inS := k == juIn || k == juEdge || f.dist[i] < juDust
	if faint {
		if !inS && h < 0.022 {
			c.use(matJuDeep)
			c.set(x, y, inkFar)
		}
		return
	}
	th := (bayer4[y&3][x&3] + 0.5) / 16
	if inS {
		if f.openAround(x, y) {
			// J_c: the silhouette's crisp outline, where it meets the open plane.
			c.use(matJuEdge)
			c.set(x, y, inkNear)
			return
		}
		if k != juIn {
			// Dust (a touch denser, so filaments finer than a dot still read), and K_c where
			// no attracting cycle was found: the silhouette's half-tone.
			if th < juRimTone(f.rim[i]) || (k == juOut && th < 0.3) {
				c.use(matJuBody)
				c.set(x, y, inkMid)
			}
			return
		}
		pt.paintInside(c, x, y, i, th, h)
		return
	}
	pt.paintOutside(c, x, y, i, th, h)
}

// paintInside draws a dot of K_c's interior: a calm half-tone in its basin's tint, the
// level curves of the internal level, and J_c where basins of different phase meet.
func (pt *juPainter) paintInside(c *dotCanvas, x, y, i int, th, h float64) {
	f := pt.f
	lb := f.label[i]
	// An orbit still settling at the step cap (near J_c, or in a weakly attracting basin) has
	// only a guess at its phase and level, which would flicker from frame to frame: it is
	// drawn as plain half-tone.
	if lb&juUnsettled != 0 {
		if th < juRimTone(f.rim[i]) {
			c.use(matJuBody)
			c.set(x, y, inkMid)
		}
		return
	}
	lv := float64(f.level[i] * pt.lvScale)
	contour := false
	for n, j := range [4]int{i - 1, i + 1, i - f.stride, i + f.stride} {
		if (n == 0 && x == 0) || (n == 2 && y == 0) || f.kind[j] != juIn || f.label[j]&juUnsettled != 0 {
			continue
		}
		lj := f.label[j]
		// Basins of different phase touch only across J_c (drawn on one side: right, down).
		if n&1 == 1 && lj != lb && h < pt.seams {
			c.use(matJuEdge)
			c.set(x, y, inkNear)
			return
		}
		vj := float64(f.level[j] * pt.lvScale)
		if vj > lv && vj-lv < 0.5 && math.Floor(vj) != math.Floor(lv) {
			contour = true
		}
	}
	m := matJuBody
	if lb > 0 && hash01(y*7919+x, 7213) < pt.tint {
		m = juTints[lb&3]
	}
	if contour && h < pt.rings {
		if m == matJuBody {
			m = matJuRing
		}
		c.use(m)
		c.set(x, y, inkMid)
		return
	}
	if th < juRimTone(f.rim[i]) {
		c.use(m)
		c.set(x, y, inkMid)
	}
}

// juRimTone is the interior half-tone's density at depth r from the open plane: K_c is a
// little denser just inside J_c, so each piece reads as a lit body, not an outline.
func juRimTone(r uint8) float64 {
	switch r {
	case 0, 1:
		return 0.4
	case 2:
		return 0.3
	case 3:
		return 0.2
	}
	return 0.13
}

// paintOutside draws a dot of the open plane: the glow hugging K_c, the equipotentials
// (whole values of ν: G = 2⁻ᵏ × const) as faint lines, and a sparse stipple.
func (pt *juPainter) paintOutside(c *dotCanvas, x, y, i int, th, h float64) {
	f := pt.f
	d, nu := f.dist[i], f.nu[i]
	if d < 10 {
		if glow := float64(0.3 * mbExp(-(d-juDust)/1.6)); glow > th {
			c.use(matJuGlow)
			c.set(x, y, inkFar)
			return
		}
	}
	if d > 3 {
		for _, j := range [2]int{i + 1, i + f.stride} {
			if f.kind[j] != juOut {
				continue
			}
			// (Only where they run at least eight dots apart: near K_c they crowd together,
			// and the glow says it instead.)
			if nj := f.nu[j]; math.Floor(nj) != math.Floor(nu) && math.Abs(nj-nu) < 0.125 {
				if h < 0.75 {
					c.use(matJuBand)
					c.set(x, y, inkFar)
				}
				return
			}
		}
	}
	if h < 0.018 {
		c.use(matJuDeep)
		c.set(x, y, inkFar)
	}
}

// openAround reports a dot of K_c's silhouette with a neighbour out in the open plane.
func (f *juField) openAround(x, y int) bool {
	i := y*f.stride + x
	open := func(j int) bool { return f.kind[j] == juOut && f.dist[j] >= juDust }
	return (x > 0 && open(i-1)) || open(i+1) || open(i+f.stride) || (y > 0 && open(i-f.stride))
}

// juExtents is K_c's support h(θ) = max x·cos θ + y·sin θ (θ = kπ/8) at loop time q,
// interpolated (Catmull–Rom, round the loop) from the table.
func juExtents(q float64) [juDirs]float64 {
	t := float64(wrapModF(q, 1) * juFitN)
	i := int(t)
	f := t - float64(i)
	var out [juDirs]float64
	for a := range out {
		p0 := juFitTable[(i+juFitN-1)%juFitN][a]
		p1 := juFitTable[i%juFitN][a]
		p2 := juFitTable[(i+1)%juFitN][a]
		p3 := juFitTable[(i+2)%juFitN][a]
		out[a] = juCatmull(p0, p1, p2, p3, f)
	}
	return out
}

// juCatmull is the Catmull–Rom spline through p1 (t = 0) and p2 (t = 1), FMA-safe.
func juCatmull(p0, p1, p2, p3, t float64) float64 {
	t2 := float64(t * t)
	t3 := float64(t2 * t)
	a := float64(2 * p1)
	b := float64((p2 - p0) * t)
	c := float64(float64(float64(2*p0)-float64(5*p1)+float64(4*p2)-p3) * t2)
	d := float64(float64(float64(3*p1)-p0-float64(3*p2)+p3) * t3)
	return float64(0.5 * (a + b + c + d))
}

const juFitN = 192

// juFitTable is K_c's support in the juDirs directions at loop times k/juFitN,
// measured by
// TestJuliaFitTable.
var juFitTable = [juFitN][juDirs]float64{
	{0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977}, {0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977},
	{0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977}, {0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977},
	{0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977}, {0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977},
	{0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977}, {0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977},
	{0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977}, {0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977},
	{0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977}, {0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977},
	{0.825, 0.977, 1.061, 1.118, 1.065, 1.118, 1.061, 0.974}, {0.825, 0.987, 1.075, 1.125, 1.075, 1.121, 1.061, 0.968},
	{0.835, 1.004, 1.096, 1.139, 1.085, 1.127, 1.054, 0.950}, {0.855, 1.039, 1.131, 1.163, 1.095, 1.124, 1.039, 0.917},
	{0.905, 1.085, 1.167, 1.182, 1.115, 1.114, 1.011, 0.863}, {0.975, 1.144, 1.209, 1.196, 1.115, 1.097, 0.962, 0.804},
	{1.055, 1.215, 1.245, 1.196, 1.115, 1.065, 0.905, 0.788}, {1.145, 1.281, 1.273, 1.189, 1.095, 1.023, 0.834, 0.874},
	{1.225, 1.330, 1.287, 1.170, 1.065, 0.971, 0.764, 0.969}, {1.305, 1.371, 1.287, 1.143, 1.035, 0.920, 0.700, 1.051},
	{1.345, 1.396, 1.287, 1.108, 1.005, 0.888, 0.700, 1.107}, {1.365, 1.407, 1.280, 1.094, 0.995, 0.875, 0.721, 1.129},
	{1.365, 1.407, 1.280, 1.094, 0.995, 0.875, 0.721, 1.129}, {1.365, 1.407, 1.280, 1.094, 0.995, 0.875, 0.721, 1.129},
	{1.365, 1.407, 1.280, 1.094, 0.995, 0.875, 0.721, 1.129}, {1.365, 1.407, 1.280, 1.094, 0.995, 0.875, 0.721, 1.129},
	{1.365, 1.407, 1.280, 1.094, 0.995, 0.875, 0.721, 1.129}, {1.365, 1.407, 1.280, 1.094, 0.995, 0.875, 0.721, 1.129},
	{1.365, 1.407, 1.280, 1.094, 0.995, 0.875, 0.721, 1.129}, {1.365, 1.407, 1.280, 1.094, 0.995, 0.875, 0.721, 1.129},
	{1.365, 1.407, 1.280, 1.094, 0.995, 0.875, 0.721, 1.129}, {1.365, 1.407, 1.280, 1.094, 0.995, 0.875, 0.721, 1.129},
	{1.365, 1.407, 1.280, 1.094, 0.985, 0.874, 0.728, 1.133}, {1.375, 1.405, 1.266, 1.071, 0.975, 0.861, 0.750, 1.150},
	{1.385, 1.392, 1.230, 1.034, 0.965, 0.851, 0.785, 1.174}, {1.395, 1.383, 1.202, 0.994, 0.945, 0.841, 0.827, 1.203},
	{1.415, 1.374, 1.167, 0.953, 0.925, 0.830, 0.877, 1.240}, {1.425, 1.372, 1.138, 0.912, 0.905, 0.815, 0.919, 1.269},
	{1.455, 1.377, 1.103, 0.862, 0.885, 0.804, 0.969, 1.312}, {1.475, 1.380, 1.082, 0.825, 0.875, 0.799, 1.011, 1.346},
	{1.485, 1.378, 1.068, 0.801, 0.865, 0.797, 1.039, 1.366}, {1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.054, 1.379},
	{1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.061, 1.383}, {1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.061, 1.383},
	{1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.061, 1.383}, {1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.061, 1.383},
	{1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.061, 1.383}, {1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.061, 1.383},
	{1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.061, 1.383}, {1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.061, 1.383},
	{1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.061, 1.383}, {1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.061, 1.383},
	{1.495, 1.383, 1.061, 0.792, 0.855, 0.792, 1.061, 1.383}, {1.515, 1.402, 1.075, 0.783, 0.845, 0.783, 1.075, 1.402},
	{1.545, 1.429, 1.096, 0.764, 0.825, 0.764, 1.096, 1.429}, {1.575, 1.457, 1.117, 0.752, 0.805, 0.752, 1.117, 1.457},
	{1.595, 1.476, 1.131, 0.750, 0.785, 0.750, 1.131, 1.476}, {1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485},
	{1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485}, {1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485},
	{1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485}, {1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485},
	{1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485}, {1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485},
	{1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485}, {1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485},
	{1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485}, {1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485},
	{1.605, 1.485, 1.138, 0.745, 0.775, 0.745, 1.138, 1.485}, {1.615, 1.494, 1.146, 0.739, 0.765, 0.739, 1.146, 1.494},
	{1.625, 1.503, 1.153, 0.734, 0.755, 0.734, 1.153, 1.503}, {1.655, 1.531, 1.174, 0.732, 0.735, 0.732, 1.174, 1.531},
	{1.675, 1.549, 1.188, 0.722, 0.705, 0.722, 1.188, 1.549}, {1.705, 1.577, 1.209, 0.705, 0.685, 0.705, 1.209, 1.577},
	{1.735, 1.605, 1.230, 0.704, 0.645, 0.704, 1.230, 1.605}, {1.765, 1.633, 1.252, 0.697, 0.615, 0.697, 1.252, 1.633},
	{1.795, 1.660, 1.273, 0.692, 0.565, 0.692, 1.273, 1.660}, {1.805, 1.670, 1.280, 0.695, 0.525, 0.695, 1.280, 1.670},
	{1.815, 1.683, 1.294, 0.708, 0.485, 0.708, 1.294, 1.683}, {1.835, 1.697, 1.301, 0.707, 0.445, 0.707, 1.301, 1.697},
	{1.855, 1.716, 1.315, 0.714, 0.405, 0.714, 1.315, 1.716}, {1.865, 1.725, 1.322, 0.718, 0.385, 0.718, 1.322, 1.725},
	{1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734}, {1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734},
	{1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734}, {1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734},
	{1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734}, {1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734},
	{1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734}, {1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734},
	{1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734}, {1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734},
	{1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734}, {1.875, 1.734, 1.329, 0.722, 0.365, 0.722, 1.329, 1.734},
	{1.865, 1.725, 1.322, 0.718, 0.375, 0.718, 1.322, 1.725}, {1.865, 1.725, 1.322, 0.718, 0.395, 0.718, 1.322, 1.725},
	{1.855, 1.716, 1.315, 0.714, 0.425, 0.714, 1.315, 1.716}, {1.835, 1.697, 1.301, 0.707, 0.445, 0.707, 1.301, 1.697},
	{1.815, 1.683, 1.294, 0.708, 0.485, 0.708, 1.294, 1.683}, {1.825, 1.688, 1.294, 0.703, 0.535, 0.703, 1.294, 1.688},
	{1.775, 1.642, 1.259, 0.690, 0.555, 0.690, 1.259, 1.642}, {1.755, 1.623, 1.245, 0.687, 0.605, 0.687, 1.245, 1.623},
	{1.735, 1.605, 1.230, 0.698, 0.645, 0.698, 1.230, 1.605}, {1.715, 1.583, 1.209, 0.705, 0.685, 0.715, 1.216, 1.586},
	{1.695, 1.556, 1.181, 0.685, 0.695, 0.746, 1.223, 1.579}, {1.685, 1.536, 1.153, 0.664, 0.715, 0.774, 1.230, 1.578},
	{1.665, 1.513, 1.131, 0.658, 0.735, 0.798, 1.223, 1.563}, {1.645, 1.491, 1.110, 0.682, 0.765, 0.809, 1.216, 1.548},
	{1.615, 1.460, 1.082, 0.700, 0.785, 0.823, 1.202, 1.525}, {1.595, 1.441, 1.068, 0.713, 0.795, 0.830, 1.188, 1.506},
	{1.565, 1.417, 1.054, 0.736, 0.815, 0.832, 1.167, 1.475}, {1.535, 1.393, 1.039, 0.758, 0.835, 0.820, 1.131, 1.443},
	{1.515, 1.386, 1.047, 0.775, 0.845, 0.805, 1.096, 1.413}, {1.495, 1.379, 1.054, 0.792, 0.855, 0.792, 1.061, 1.383},
	{1.465, 1.329, 0.990, 0.799, 0.875, 0.844, 1.096, 1.378}, {1.435, 1.282, 0.933, 0.815, 0.905, 0.903, 1.131, 1.374},
	{1.405, 1.235, 0.877, 0.830, 0.925, 0.949, 1.167, 1.369}, {1.385, 1.197, 0.827, 0.844, 0.945, 0.990, 1.195, 1.364},
	{1.355, 1.150, 0.771, 0.863, 0.965, 1.036, 1.216, 1.362}, {1.335, 1.117, 0.728, 0.885, 0.995, 1.073, 1.245, 1.368},
	{1.315, 1.079, 0.693, 0.904, 1.015, 1.106, 1.266, 1.364}, {1.285, 1.040, 0.714, 0.928, 1.035, 1.143, 1.287, 1.365},
	{1.265, 1.006, 0.735, 0.950, 1.055, 1.172, 1.301, 1.367}, {1.265, 0.991, 0.742, 0.960, 1.065, 1.187, 1.315, 1.371},
	{1.275, 0.996, 0.735, 0.965, 1.075, 1.200, 1.329, 1.384}, {1.275, 0.996, 0.735, 0.961, 1.075, 1.204, 1.336, 1.388},
	{1.285, 0.996, 0.728, 0.961, 1.075, 1.211, 1.344, 1.397}, {1.285, 0.998, 0.728, 0.961, 1.075, 1.215, 1.351, 1.401},
	{1.285, 0.998, 0.721, 0.961, 1.085, 1.217, 1.351, 1.401}, {1.285, 0.998, 0.721, 0.966, 1.085, 1.217, 1.351, 1.401},
	{1.285, 0.998, 0.721, 0.966, 1.085, 1.217, 1.351, 1.401}, {1.285, 0.998, 0.721, 0.966, 1.085, 1.217, 1.351, 1.401},
	{1.285, 0.998, 0.721, 0.966, 1.085, 1.217, 1.351, 1.401}, {1.285, 0.998, 0.721, 0.966, 1.085, 1.217, 1.351, 1.401},
	{1.285, 0.998, 0.721, 0.966, 1.085, 1.217, 1.351, 1.401}, {1.285, 0.998, 0.721, 0.966, 1.085, 1.217, 1.351, 1.401},
	{1.285, 0.998, 0.721, 0.966, 1.085, 1.217, 1.351, 1.401}, {1.285, 0.998, 0.721, 0.966, 1.085, 1.217, 1.351, 1.401},
	{1.285, 0.998, 0.721, 0.966, 1.085, 1.217, 1.351, 1.401}, {1.285, 0.998, 0.721, 0.966, 1.085, 1.217, 1.351, 1.401},
	{1.285, 0.998, 0.721, 0.967, 1.085, 1.221, 1.351, 1.405}, {1.285, 0.998, 0.728, 0.967, 1.085, 1.226, 1.358, 1.414},
	{1.285, 0.994, 0.721, 0.967, 1.085, 1.234, 1.365, 1.409}, {1.285, 0.990, 0.728, 0.972, 1.095, 1.239, 1.372, 1.422},
	{1.295, 0.986, 0.728, 0.981, 1.105, 1.252, 1.386, 1.425}, {1.295, 0.984, 0.721, 0.978, 1.105, 1.261, 1.393, 1.438},
	{1.305, 0.980, 0.728, 0.987, 1.115, 1.275, 1.407, 1.442}, {1.295, 0.976, 0.728, 0.992, 1.125, 1.282, 1.414, 1.455},
	{1.305, 0.973, 0.728, 0.992, 1.125, 1.297, 1.428, 1.459}, {1.305, 0.974, 0.728, 0.998, 1.135, 1.310, 1.435, 1.463},
	{1.315, 0.970, 0.728, 1.006, 1.145, 1.318, 1.450, 1.476}, {1.315, 0.966, 0.728, 1.006, 1.145, 1.327, 1.457, 1.480},
	{1.305, 0.966, 0.735, 1.012, 1.145, 1.332, 1.464, 1.484}, {1.315, 0.966, 0.735, 1.012, 1.155, 1.332, 1.457, 1.484},
	{1.315, 0.963, 0.735, 1.012, 1.155, 1.336, 1.464, 1.484}, {1.315, 0.963, 0.735, 1.012, 1.155, 1.336, 1.464, 1.484},
	{1.315, 0.963, 0.735, 1.012, 1.155, 1.336, 1.464, 1.484}, {1.315, 0.963, 0.735, 1.012, 1.155, 1.336, 1.464, 1.484},
	{1.315, 0.963, 0.735, 1.012, 1.155, 1.336, 1.464, 1.484}, {1.315, 0.963, 0.735, 1.012, 1.155, 1.336, 1.464, 1.484},
	{1.315, 0.963, 0.735, 1.012, 1.155, 1.336, 1.464, 1.484}, {1.315, 0.963, 0.735, 1.012, 1.155, 1.336, 1.464, 1.484},
	{1.315, 0.963, 0.735, 1.012, 1.155, 1.336, 1.464, 1.484}, {1.315, 0.963, 0.735, 1.012, 1.155, 1.336, 1.464, 1.484},
	{1.315, 0.963, 0.735, 1.012, 1.155, 1.332, 1.457, 1.484}, {1.305, 0.963, 0.735, 1.012, 1.155, 1.336, 1.464, 1.484},
	{1.295, 0.953, 0.742, 1.016, 1.155, 1.328, 1.450, 1.475}, {1.285, 0.939, 0.750, 1.020, 1.155, 1.321, 1.435, 1.452},
	{1.265, 0.924, 0.771, 1.028, 1.155, 1.317, 1.428, 1.443}, {1.235, 0.900, 0.785, 1.035, 1.155, 1.305, 1.414, 1.415},
	{1.215, 0.882, 0.806, 1.048, 1.155, 1.298, 1.393, 1.393}, {1.185, 0.858, 0.827, 1.056, 1.155, 1.290, 1.379, 1.365},
	{1.165, 0.837, 0.849, 1.064, 1.155, 1.288, 1.365, 1.343}, {1.135, 0.819, 0.863, 1.075, 1.155, 1.276, 1.351, 1.315},
	{1.115, 0.795, 0.884, 1.079, 1.155, 1.269, 1.336, 1.297}, {1.095, 0.781, 0.898, 1.087, 1.155, 1.265, 1.322, 1.278},
	{1.075, 0.762, 0.905, 1.096, 1.155, 1.267, 1.315, 1.260}, {1.065, 0.753, 0.912, 1.100, 1.155, 1.263, 1.308, 1.251},
	{1.055, 0.748, 0.919, 1.100, 1.155, 1.259, 1.301, 1.251}, {1.055, 0.748, 0.919, 1.098, 1.155, 1.259, 1.301, 1.247},
	{1.055, 0.755, 0.912, 1.089, 1.145, 1.240, 1.287, 1.239}, {0.975, 0.784, 0.969, 1.112, 1.135, 1.222, 1.237, 1.165},
	{0.915, 0.848, 1.011, 1.120, 1.125, 1.195, 1.188, 1.100}, {0.875, 0.898, 1.032, 1.126, 1.105, 1.172, 1.146, 1.052},
	{0.845, 0.931, 1.047, 1.128, 1.095, 1.152, 1.110, 1.017}, {0.835, 0.955, 1.054, 1.123, 1.075, 1.135, 1.089, 1.000},
	{0.825, 0.968, 1.061, 1.121, 1.075, 1.125, 1.075, 0.987}, {0.825, 0.974, 1.061, 1.118, 1.065, 1.120, 1.068, 0.979},
	{0.825, 0.977, 1.061, 1.116, 1.065, 1.118, 1.061, 0.977}, {0.825, 0.977, 1.061, 1.116, 1.065, 1.116, 1.061, 0.977},
}
