package pixel

import "math"

// Drawing the lorenz scene. The attractor turns about its own z axis (its axis of symmetry)
// and is seen a little from above; points are projected at draw time from the flow's own
// coordinates, so a resize never disturbs the simulation. A depth buffer gives the near side
// the last word.

const (
	lorenzAspect = 1.1  // terminal dots are a little narrower than tall
	lorenzZc     = 24.6 // the attractor's middle height (z runs ~2 to ~47)
	lorenzFitW   = 28.0 // half-width to make room for: the broadest views (~30 at the very outermost loops)
	lorenzFitH   = 26.0 // half-height (z, and the depth the look-down tips into view)
	lorenzTilt   = 0.2  // the look down (radians, ~11°)

	lorenzIdleTurn = 0.024  // turns per unit of idle drift: once round in ~2 minutes
	lorenzTypeTurn = 0.0006 // turns per unit typed
	lorenzTurn0    = 0.07   // the opening view, a little round from the classic x–z face
	lorenzDwell    = 0.22   // how unevenly it turns (0: evenly)
	lorenzEdgeOn   = 2.36   // the turn (radians) at which the wings are seen edge-on

	lorenzTrail = 3.4 // Lorenz time the bright trail covers (about four loops)
	lorenzComet = 5.5 // dots of the head's white-hot tail
	lorenzDash  = 7   // the ghost is thinned in dashes of this many points, so it reads as streaks
)

// lorenzGeom places the attractor on the canvas.
type lorenzGeom struct {
	cx, cy      float64 // where its axis meets its mid-height (dots)
	s, sx       float64 // dots per Lorenz unit, up and across
	cp, sp      float64 // the turn about z
	ce, se      float64 // the look down
	top, bottom float64
}

// lorenzTurn is the view's turn (radians): idle drift turns it slowly, typing faster. It
// lingers on the broad views, wings spread, and hurries past the edge-on ones (at ~135° and
// ~315°, where the wings line up behind each other).
func lorenzTurn(st ambientState) float64 {
	turns := wrapModF(float64(st.drift*lorenzIdleTurn)+float64(st.pos*lorenzTypeTurn)+lorenzTurn0, 1)
	th := float64(2 * math.Pi * turns)
	return th + float64(lorenzDwell*math.Sin(2*(th-lorenzEdgeOn)))
}

// lorenzFrame fits the attractor into the open area: in the right-hand column beside the
// prose when there is one, else across the chat area. The scale doesn't change as it turns.
func lorenzFrame(c *dotCanvas, an spaceAnchor, st ambientState) lorenzGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, bw := w/2, w
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, bw, top, bottom = an.cx, 2*an.r, an.top, math.Min(an.bottom, float64(c.h))
	}
	halfW, halfH := bw/2-1, (bottom-top)/2-2
	s := math.Max(0.6, math.Min(halfH/lorenzFitH, halfW/(lorenzFitW*lorenzAspect)))
	phi := lorenzTurn(st)
	return lorenzGeom{
		cx: cx, cy: (top + bottom) / 2, s: s, sx: float64(s * lorenzAspect),
		cp: math.Cos(phi), sp: math.Sin(phi), ce: math.Cos(lorenzTilt), se: math.Sin(lorenzTilt),
		top: top, bottom: bottom,
	}
}

// project maps a point of the phase space to dots, and its depth (Lorenz units, nearer is
// larger). Facing it, x runs to the right, z up and −y towards the viewer, turned by φ.
func (g *lorenzGeom) project(p lorenzVec) (x, y, d float64) {
	a := float64(p.x*g.cp) + float64(p.y*g.sp) // across
	b := float64(p.x*g.sp) - float64(p.y*g.cp) // towards the viewer
	v := p.z - lorenzZc
	u := float64(v*g.ce) - float64(b*g.se) // up the screen: the near side dips
	d = float64(b*g.ce) + float64(v*g.se)
	return g.cx + float64(a*g.sx), g.cy - float64(u*g.s), d
}

// lorenzNear is 0 on the far side of the attractor, 1 on the near side.
func lorenzNear(d float64) float64 { return clampF((d+20)/40, 0, 1) }

// --- the depth buffer ----------------------------------------------------------------------

type lorenzPainter struct {
	c *dotCanvas
	z []int16
}

const lorenzZNone = math.MinInt16

func newLorenzPainter(c *dotCanvas, scratch []int16) *lorenzPainter {
	if cap(scratch) < c.w*c.h {
		scratch = make([]int16, c.w*c.h)
	}
	p := &lorenzPainter{c: c, z: scratch[:c.w*c.h]}
	for i := range p.z {
		p.z[i] = lorenzZNone
	}
	return p
}

// plot sets a dot if nothing nearer holds it (z in Lorenz units, nearer is larger; ties go to
// the newcomer, so later points of the path lie over earlier ones).
func (p *lorenzPainter) plot(x, y int, z float64, ink uint8) bool {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h {
		return false
	}
	q := int16(clampF(math.Round(z*64), -32000, 32000))
	k := y*p.c.w + x
	if q < p.z[k] {
		return false
	}
	p.z[k] = q
	p.c.set(x, y, ink)
	return true
}

// --- materials ---------------------------------------------------------------------------

// lorenzWingMat is a wing's colour at a brightness level (0 dim … 2 lit): cool for the left
// wing (round C−, x < 0), warm for the right (round C+).
func lorenzWingMat(right bool, level int) pixelMat {
	if right {
		return [3]pixelMat{matLorenzWarmFar, matLorenzWarm, matLorenzWarmLit}[level]
	}
	return [3]pixelMat{matLorenzColdFar, matLorenzCold, matLorenzColdLit}[level]
}

// lorenzRight decides a point's wing, blending over the narrow middle with a grain fixed to
// the point (so it doesn't shimmer as the view turns).
func lorenzRight(p lorenzVec, i int) bool {
	if p.x > 1 || p.x < -1 {
		return p.x > 0
	}
	return hash01(i, 7105) < lorenzSmooth(-1, 1, p.x)
}

// --- the scene ----------------------------------------------------------------------------

type lorenzView struct {
	g   lorenzGeom
	p   *lorenzPainter
	sim *lorenzSim
	st  ambientState
}

func drawLorenz(c *dotCanvas, an spaceAnchor, st ambientState, sim *lorenzSim, scratch *[]int16) {
	drawLorenzSpecks(c)
	v := &lorenzView{g: lorenzFrame(c, an, st), p: newLorenzPainter(c, *scratch), sim: sim, st: st}
	*scratch = v.p.z
	from := v.trailStart()
	v.ghost(from)
	v.fixedPoints()
	v.trail(from)
	v.twinTrail(from)
	v.heads()
	v.knockout()
}

// drawLorenzSpecks scatters a few faint motes over the whole canvas, dealt out per terminal
// cell so a resize never moves them.
func drawLorenzSpecks(c *dotCanvas) {
	c.use(matNone)
	for row := 0; row*4 < c.h; row++ {
		for col := 0; col*2 < c.w; col++ {
			n := col*7919 + row*104729
			if hash01(n, 7101) < 0.045 {
				c.set(col*2+int(hash01(n, 7102)*2), row*4+int(hash01(n, 7103)*4), inkFar)
			}
		}
	}
}

// trailStart is the oldest point of the bright trail.
func (v *lorenzView) trailStart() int {
	s := v.sim
	lo := max(0, s.n-lorenzHist)
	t0 := s.t - lorenzTrail
	i := s.n - 1
	for i > lo && s.at(i-1).t >= t0 {
		i--
	}
	return i
}

// ghost is the long exposure: every point the flow has passed through before the bright trail,
// faint and thinned in dashes, in its wing's shadow colour. It shows the whole shape of the attractor even
// where the trail hasn't been lately.
func (v *lorenzView) ghost(to int) {
	s := v.sim
	lo := max(0, s.n-lorenzHist)
	span := float64(max(1, to-lo))
	for i := lo; i < to; i++ {
		pt := s.at(i)
		x, y, d := v.g.project(pt.p)
		age := float64(i-lo) / span // 0 oldest … 1 newest
		dens := float64(0.12+float64(0.28*lorenzNear(d))) * lorenzSmooth(0, 0.15, age)
		if hash01(i/lorenzDash, 7111) >= dens {
			continue
		}
		mat := matLorenzGhostCold
		if lorenzRight(pt.p, i) {
			mat = matLorenzGhostWarm
		}
		v.p.c.use(mat)
		v.p.plot(roundInt(x), roundInt(y), d-200, inkFar)
	}
}

// fixedPoints marks the two unstable fixed points the wings wind round, C+ and C−, with small
// crosshairs.
func (v *lorenzView) fixedPoints() {
	cp := lorenzFixed()
	v.p.c.use(matLorenzFixed)
	for _, f := range [2]lorenzVec{cp, {-cp.x, -cp.y, cp.z}} {
		x, y, d := v.g.project(f)
		px, py := roundInt(x), roundInt(y)
		for _, o := range [8][2]int{{-3, 0}, {-2, 0}, {2, 0}, {3, 0}, {0, -2}, {0, -3}, {0, 2}, {0, 3}} {
			v.p.plot(px+o[0], py+o[1], d-1, inkMid)
		}
		v.p.plot(px, py, d-1, inkMid)
	}
}

// trailLevel is a point's brightness — fading with age, dimmer on the far side — as an ink and
// a brightness level, and how densely to draw it.
func lorenzTrailLevel(age, d float64) (ink uint8, level int, dens float64) {
	f := clampF(1-age/lorenzTrail, 0, 1)
	b := float64(f*f) * float64(0.42+float64(0.58*lorenzNear(d)))
	switch {
	case b >= 0.5:
		return inkLight, 2, 1
	case b >= 0.24:
		return inkNear, 1, 1
	case b >= 0.09:
		return inkMid, 0, 1
	}
	return inkMid, 0, b / 0.09
}

// segment draws a line of the path from (x0, y0, d0) to (x1, y1, d1), the far end excluded.
func (v *lorenzView) segment(x0, y0, d0, x1, y1, d1 float64, ink uint8, dens float64, grain int) {
	dx, dy := x1-x0, y1-y0
	n := int(math.Ceil(math.Max(math.Abs(dx), math.Abs(dy))))
	if n < 1 {
		n = 1
	}
	if n > 400 { // a reseed or a wild jump: don't draw a line across the screen
		return
	}
	for k := 0; k < n; k++ {
		t := float64(k) / float64(n)
		if dens < 1 && hash01(grain*31+k, 7121) >= dens {
			continue
		}
		v.p.plot(roundInt(x0+float64(dx*t)), roundInt(y0+float64(dy*t)), d0+float64((d1-d0)*t), ink)
	}
}

// trail draws the recent path, oldest first, fading with age and depth.
func (v *lorenzView) trail(from int) {
	s := v.sim
	if from >= s.n {
		return
	}
	pt := s.at(from)
	px, py, pd := v.g.project(pt.p)
	for i := from + 1; i < s.n; i++ {
		q := s.at(i)
		x, y, d := v.g.project(q.p)
		ink, level, dens := lorenzTrailLevel(s.t-q.t, d)
		v.p.c.use(lorenzWingMat(lorenzRight(q.p, i), level))
		v.segment(px, py, pd, x, y, d, ink, dens, i)
		px, py, pd = x, y, d
	}
}

// twinTrail draws the twin's path where it has left the first one's: until they part it runs
// under the same dots, and the fork shows where they did.
func (v *lorenzView) twinTrail(from int) {
	s := v.sim
	vis := s.twin.visible()
	if vis <= 0 {
		return
	}
	var px, py, pd float64
	have := false
	for i := max(from, s.twin.from); i < s.n; i++ {
		q, ok := s.twinAt(i)
		if !ok {
			have = false
			continue
		}
		x, y, d := v.g.project(q)
		mx, my, _ := v.g.project(s.at(i).p)
		// Within a couple of dots the two paths share a line, and it stays the first's;
		// the twin's own line fades in as they part.
		apart := lorenzSmooth(2, 3.5, math.Hypot(x-mx, y-my))
		if have && apart > 0 {
			ink, level, dens := lorenzTrailLevel(s.t-s.at(i).t, d)
			mat := matLorenzTwin
			if level == 0 {
				mat = matLorenzTwinDim
			}
			v.p.c.use(mat)
			v.segment(px, py, pd-0.3, x, y, d-0.3, ink, float64(dens*vis)*apart, i+1<<20)
		}
		px, py, pd, have = x, y, d, true
	}
}

// heads draws the particle — a white-hot comet with a glow in its wing's colour — and the twin:
// a ring round the head while the two are still as one, its own green spark once they part.
func (v *lorenzView) heads() {
	s := v.sim
	h := s.head()
	hx, hy, hd := v.g.project(h.p)
	right := h.p.x > 0
	v.glow(hx, hy, hd, 5.5, 1.3, lorenzWingMat(right, 2))
	v.comet(hx, hy, hd)

	vis := s.twin.visible()
	if vis <= 0 {
		return
	}
	tx, ty, td := v.g.project(s.twin.q)
	v.p.c.use(matLorenzTwin)
	if age := s.twin.age; age < 16 { // the release: a ring of green light opening out
		r := 2.5 + float64(float64(age)*0.9)
		a := 1 - float64(age)/16
		v.ring(hx, hy, hd+2, r, a)
	}
	if math.Hypot(tx-hx, ty-hy) < 2.5 {
		v.ring(hx, hy, hd+2, 2.6, vis)
		return
	}
	v.glow(tx, ty, td, 3, 0.5*vis, matLorenzTwin)
	v.p.c.use(matLorenzTwin)
	for _, o := range [4][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		if vis >= 0.5 || hash01(o[0]+2*o[1], 7131) < vis*2 {
			v.p.plot(roundInt(tx-0.5)+o[0], roundInt(ty-0.5)+o[1], td+3, inkLight)
		}
	}
}

// comet draws the head and its short white-hot tail, two dots wide.
func (v *lorenzView) comet(hx, hy, hd float64) {
	s := v.sim
	v.p.c.use(matLorenzHead)
	px, py, pd := hx, hy, hd
	run := 0.0
	for i := s.n - 2; i >= max(0, s.n-lorenzHist) && run < lorenzComet; i-- {
		x, y, d := v.g.project(s.at(i).p)
		run += math.Hypot(x-px, y-py)
		v.segment(x, y, d+2, px, py, pd+2, inkLight, 1, i)
		if run < lorenzComet*0.5 {
			v.segment(x+1, y, d+2, px+1, py, pd+2, inkLight, 1, i)
		}
		px, py, pd = x, y, d
	}
	for _, o := range [4][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		v.p.plot(roundInt(hx-0.5)+o[0], roundInt(hy-0.5)+o[1], hd+3, inkLight)
	}
}

// glow is a soft dithered halo round (cx, cy), radius r dots, just behind the head.
func (v *lorenzView) glow(cx, cy, cd, r, strength float64, mat pixelMat) {
	v.p.c.use(mat)
	rx := float64(r * lorenzAspect)
	for y := int(math.Floor(cy - r)); y <= int(math.Ceil(cy+r)); y++ {
		for x := int(math.Floor(cx - rx)); x <= int(math.Ceil(cx+rx)); x++ {
			dx, dy := (float64(x)-cx)/lorenzAspect, float64(y)-cy
			rr := math.Sqrt(float64(dx*dx)+float64(dy*dy)) / r
			if rr > 1 {
				continue
			}
			f := 1 - rr
			if hash01(x*7919+y*104729, 7141) < float64(float64(strength*f)*f)+0.08 {
				v.p.plot(x, y, cd+1, inkNear)
			}
		}
	}
}

// ring is a thin circle of radius r dots round (cx, cy), drawn with density a.
func (v *lorenzView) ring(cx, cy, cd, r, a float64) {
	n := int(math.Max(8, 2*math.Pi*r*1.2))
	for k := 0; k < n; k++ {
		if a < 1 && hash01(k, 7151) >= a {
			continue
		}
		th := 2 * math.Pi * float64(k) / float64(n)
		x := cx + float64(float64(math.Cos(th)*r)*lorenzAspect)
		y := cy + float64(math.Sin(th)*r)
		v.p.plot(roundInt(x), roundInt(y), cd, inkNear)
	}
}

// knockout clears the faint motes and ghost dots from every cell the trail passes through, so
// the live path reads as a clean line over the long exposure.
func (v *lorenzView) knockout() {
	c := v.p.c
	for row := 0; row*4 < c.h; row++ {
		for col := 0; col*2 < c.w; col++ {
			top := inkNone
			for dy := 0; dy < 4; dy++ {
				for dx := 0; dx < 2; dx++ {
					top = max(top, c.at(col*2+dx, row*4+dy))
				}
			}
			if top < inkMid {
				continue
			}
			for dy := 0; dy < 4; dy++ {
				for dx := 0; dx < 2; dx++ {
					if x, y := col*2+dx, row*4+dy; c.at(x, y) == inkFar {
						c.clear(x, y)
					}
				}
			}
		}
	}
}
