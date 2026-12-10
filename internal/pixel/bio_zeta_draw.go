package pixel

import "math"

const (
	zetaAspect = 1.1  // terminal dots are a little narrower than tall
	zetaPad    = 0.12 // ζ-plane margin round the curve's bounding box
	zetaSweep  = 20.0 // the oscilloscope's sweep, in units of t
	zetaRecent = 30.0 // pace units of long exposure drawn brighter (the last few loops)
	zetaClear  = 6    // the long exposure stays this many dots clear of the origin's target
)

// zetaGeom places the ζ-plane and the oscilloscope strip on the canvas (all in dots).
type zetaGeom struct {
	ox, oy     float64 // ζ = 0
	sx, sy     float64 // dots per unit of ζ, across and up
	x0, x1     float64 // the plot's left and right
	y0, y1     float64 // its top and bottom
	rx0, rx1   float64 // the open region's left and right
	ry0, ry1   float64 // its top and bottom
	strip      bool
	sTop, sBot float64 // the oscilloscope's top and bottom
	sBase, sZ  float64 // its baseline, and its half-height in dots
}

// zetaFrame fits the curve's bounding box, true to aspect, into the open area beside the chat
// (or the whole canvas when there is no clear column), with the oscilloscope below it.
func zetaFrame(c *dotCanvas, an spaceAnchor, cv *zetaCurve) zetaGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, bw := w/2, w
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, bw, top, bottom = an.cx, 2*an.r, an.top, math.Min(an.bottom, float64(c.h))
	}
	g := zetaGeom{rx0: cx - bw/2, rx1: cx + bw/2, ry0: top, ry1: bottom}
	bh := bottom - top
	plotH, stripH, gap := bh-6, 0.0, 0.0
	if bh >= 96 {
		bh -= 4 // the oscilloscope stays off the bottom row, where the HUD sits
		stripH = clampF(math.Round(bh*0.14), 18, 28)
		gap = math.Round(clampF(bh*0.04, 5, 10))
		plotH = bh - stripH - gap - 4
		g.strip = true
	}
	reLo, reHi := cv.minRe-zetaPad, cv.maxRe+zetaPad
	imLo, imHi := cv.minIm-zetaPad, cv.maxIm+zetaPad
	sy := math.Max(1, math.Min(plotH/(imHi-imLo), (bw-6)/((reHi-reLo)*zetaAspect)))
	g.sy, g.sx = sy, float64(sy*zetaAspect)
	pw, ph := float64((reHi-reLo)*g.sx), float64((imHi-imLo)*sy)
	block := ph
	if g.strip {
		block += gap + stripH
	}
	g.x0, g.x1 = math.Round(cx-pw/2), math.Round(cx+pw/2)
	g.y0 = math.Round(top + (bh-block)/2)
	g.y1 = g.y0 + math.Round(ph)
	g.ox = g.x0 - float64(reLo*g.sx)
	g.oy = g.y0 + float64(imHi*sy)
	if g.strip {
		g.sTop = g.y1 + gap
		g.sBot = g.sTop + stripH
		g.sBase = math.Round((g.sTop + g.sBot) / 2)
		g.sZ = stripH/2 - 1
	}
	return g
}

// at maps ζ to dots.
func (g *zetaGeom) at(re, im float64) (int, int) {
	return roundInt(g.ox + float64(re*g.sx)), roundInt(g.oy - float64(im*g.sy))
}

// zetaLine calls fn for each dot of a Bresenham line from (x0, y0), excluded, to (x1, y1).
func zetaLine(x0, y0, x1, y1 int, fn func(x, y int)) {
	dx, dy := absInt(x1-x0), -absInt(y1-y0)
	sx, sy := 1, 1
	if x0 > x1 {
		sx = -1
	}
	if y0 > y1 {
		sy = -1
	}
	err := dx + dy
	for x0 != x1 || y0 != y1 {
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			x0 += sx
		}
		if e2 <= dx {
			err += dx
			y0 += sy
		}
		fn(x0, y0)
	}
}

// zetaView is one frame being drawn.
type zetaView struct {
	c   *dotCanvas
	g   zetaGeom
	n   zetaNow
	st  ambientState
	cv  *zetaCurve
	tr  int // the bright trail's first vertex
	oxI int // the origin, in dots
	oyI int
}

func drawZeta(c *dotCanvas, an spaceAnchor, st ambientState) {
	n := zetaAt(st)
	v := &zetaView{c: c, g: zetaFrame(c, an, n.c), n: n, st: st, cv: n.c}
	v.oxI, v.oyI = v.g.at(0, 0)
	v.tr, _, _ = n.c.atS(n.u - zetaTrailS)
	v.paper()
	v.axes()
	if v.g.strip {
		v.scope()
	}
	v.ghost()
	v.grams()
	v.phasor()
	v.ahead()
	v.trail()
	v.origin()
	v.head()
}

// keep is the dissolve after the last zero: dots drop out at random as fade goes 0 → 1.
func (v *zetaView) keep(x, y int) bool {
	return v.n.fade <= 0 || hash01(x*7919+y*104729, 7401) >= v.n.fade
}

// paper is faint graph paper: a small cross at every integer point of the ζ-plane, over the
// open region.
func (v *zetaView) paper() {
	g := &v.g
	c := v.c
	c.use(matZetaGrid)
	bot := g.ry1
	if g.strip {
		bot = g.y1 + 2
	}
	for m := math.Ceil((g.rx0 - g.ox) / g.sx); ; m++ {
		x := roundInt(g.ox + float64(m*g.sx))
		if float64(x) > g.rx1 {
			break
		}
		for k := math.Ceil((g.oy - bot) / g.sy); ; k++ {
			y := roundInt(g.oy - float64(k*g.sy))
			if float64(y) < g.ry0 {
				break
			}
			if m == 0 || k == 0 {
				continue // the axes carry these
			}
			c.set(x, y, inkFar)
			c.set(x-1, y, inkFar)
			c.set(x+1, y, inkFar)
			c.set(x, y-1, inkFar)
			c.set(x, y+1, inkFar)
		}
	}
}

// axes draws the real and imaginary axes, dotted, with a tick at each integer.
func (v *zetaView) axes() {
	g := &v.g
	c := v.c
	c.use(matZetaAxis)
	for x := int(g.x0); x <= int(g.x1); x++ {
		if wrapMod(x-v.oxI, 2) == 0 {
			c.set(x, v.oyI, inkFar)
		}
	}
	for y := int(g.y0); y <= int(g.y1); y++ {
		if wrapMod(y-v.oyI, 2) == 0 {
			c.set(v.oxI, y, inkFar)
		}
	}
	for m := math.Ceil((g.x0 - g.ox) / g.sx); ; m++ {
		x := roundInt(g.ox + float64(m*g.sx))
		if float64(x) > g.x1 {
			break
		}
		if m != 0 {
			c.set(x, v.oyI-1, inkFar)
			c.set(x, v.oyI+1, inkFar)
		}
	}
	for k := math.Ceil((g.oy - g.y1) / g.sy); ; k++ {
		y := roundInt(g.oy - float64(k*g.sy))
		if float64(y) < g.y0 {
			break
		}
		if k != 0 {
			c.set(v.oxI-1, y, inkFar)
			c.set(v.oxI+1, y, inkFar)
		}
	}
}

// ghost is the long exposure: the pass so far, up to the bright trail, faint; the last few
// loops a little brighter. Near the origin, where every loop crosses, it stays out of the
// target.
func (v *zetaView) ghost() {
	pts := v.cv.pts
	c := v.c
	lx, ly := v.g.at(pts[0].re, pts[0].im)
	for i := 1; i <= v.tr && i < len(pts); i++ {
		p := pts[i]
		x, y := v.g.at(p.re, p.im)
		if x == lx && y == ly {
			continue
		}
		mat := matZetaGhostFar
		if p.s > v.n.u-zetaRecent {
			mat = matZetaGhost
		}
		c.use(mat)
		zetaLine(lx, ly, x, y, func(px, py int) {
			if dx, dy := px-v.oxI, py-v.oyI; dx*dx+dy*dy <= zetaClear*zetaClear || !v.keep(px, py) {
				return
			}
			c.set(px, py, inkFar)
		})
		lx, ly = x, y
	}
}

// grams ticks the real axis, just below it, where the curve has lately crossed it: Gram
// points. The newest is bright; each fades out over the next few loops, so the axis stays a
// clean ruler rather than a fence. Those inside the origin's target are left out.
func (v *zetaView) grams() {
	c := v.c
	c.use(matZetaZero)
	for _, gp := range v.cv.grams {
		if gp.t > v.n.head.t {
			break
		}
		age := v.n.u - gp.s
		if age > zetaRecent {
			continue
		}
		x, _ := v.g.at(gp.re, 0)
		if absInt(x-v.oxI) <= zetaClear+1 {
			continue
		}
		ink := inkFar
		if age < 3 {
			ink = inkNear
		} else if age < 10 {
			ink = inkMid
		}
		for _, dy := range [2]int{2, 3} {
			if v.keep(x, v.oyI+dy) && (dy == 2 || age < 10) {
				c.set(x, v.oyI+dy, ink)
			}
		}
	}
}

// phasor is the arrow from 0 to ζ(½+it): a dotted line that shrinks to nothing at a zero.
func (v *zetaView) phasor() {
	hx, hy := v.g.at(v.n.head.re, v.n.head.im)
	c := v.c
	c.use(matZetaAxis)
	k := 0
	zetaLine(v.oxI, v.oyI, hx, hy, func(x, y int) {
		k++
		if k%3 == 0 && v.keep(x, y) {
			c.set(x, y, inkMid)
		}
	})
}

// trailStyle is the bright trail's colour and ink at age a (0 at the head … 1 at its tail).
func zetaTrailStyle(a float64) (pixelMat, uint8) {
	switch {
	case a < 0.08:
		return matZetaAmber, inkHero
	case a < 0.3:
		return matZetaAmber, inkNear
	case a < 0.62:
		return matZetaRose, inkNear
	}
	return matZetaViolet, inkMid
}

// trail is the last stretch behind the head, amber fading through rose to violet.
func (v *zetaView) trail() {
	pts := v.cv.pts
	c := v.c
	n := v.n
	lx, ly := v.g.at(pts[v.tr].re, pts[v.tr].im)
	step := func(p zetaPoint) {
		x, y := v.g.at(p.re, p.im)
		if x == lx && y == ly {
			return
		}
		a := (n.u - p.s) / zetaTrailS
		mat, ink := zetaTrailStyle(a)
		c.use(mat)
		// One dot wide all along, in front of the loops it crosses: the newest stretch stands
		// out by its colour. A terminal cell shows one colour, so older loops' dots sharing a
		// cell with the trail would take its colour and thicken it into blocks; the trail
		// clears them from its cells instead (a second dot beside the line, as it once had,
		// clumped the same way).
		zetaLine(lx, ly, x, y, func(px, py int) {
			if v.keep(px, py) {
				zetaClaimCell(c, px, py)
				c.set(px, py, ink)
			}
		})
		lx, ly = x, y
	}
	for i := v.tr + 1; i <= n.hi && i < len(pts); i++ {
		step(pts[i])
	}
	if n.fade <= 0 {
		step(n.head)
	}
}

// origin is the target at ζ = 0: a small ring with crosshair ticks, flashing as the curve
// passes through it at a zero, a ripple opening out.
func (v *zetaView) origin() {
	c := v.c
	f := v.n.flash()
	ox, oy := v.oxI, v.oyI
	c.use(matZetaZero)
	for _, o := range [8][2]int{{-6, 0}, {-7, 0}, {6, 0}, {7, 0}, {0, -5}, {0, -6}, {0, 5}, {0, 6}} {
		c.set(ox+o[0], oy+o[1], inkMid)
	}
	ink := inkNear
	if f > 0.35 {
		c.use(matZetaFlash)
		ink = inkLight
	}
	c.ring(ox, oy, 3, ink)
	if f > 0.6 {
		c.disc(float64(ox), float64(oy), 1.5, inkLight, nil)
	}
	if f > 0 {
		c.use(matZetaZero)
		zetaHalo(c, ox, oy, 1-f)
	}
}

// zetaHaloRings are the ripple's rings: radius (dots across, before the aspect), the
// spacing of their dots, and the stretch of the ripple's progress (0 → 1) each is shown for.
var zetaHaloRings = [3]struct{ r, gap, from, to float64 }{
	{5, 1.6, 0, 0.42},
	{8.5, 2.2, 0.2, 0.68},
	{12, 3, 0.45, 0.92},
}

// zetaHalo is a ripple opening out from (cx, cy) as p runs 0 → 1: not a ring sliding outward
// dot by dot, which sparkles, but three fixed rings, each lit in turn and dotted ever more
// sparsely, so the light steps outward and thins as it goes.
func zetaHalo(c *dotCanvas, cx, cy int, p float64) {
	for _, h := range zetaHaloRings {
		if p < h.from || p >= h.to {
			continue
		}
		ink := uint8(inkNear)
		if h.r > 10 {
			ink = inkMid
		}
		n := int(math.Round(float64(2*math.Pi*h.r) / h.gap))
		for i := 0; i < n; i++ {
			a := float64(i) / float64(n) * 2 * math.Pi
			x, y := cx+roundInt(float64(float64(h.r*math.Cos(a))*zetaAspect)), cy+roundInt(float64(h.r*math.Sin(a)))
			if !zetaCellTaken(c, x, y) {
				c.set(x, y, ink)
			}
		}
	}
}

// zetaClaimCell clears the dots in (x, y)'s terminal cell drawn in another colour than the
// pen's, so what's drawn there next shows alone, in its own colour.
func zetaClaimCell(c *dotCanvas, x, y int) {
	x0, y0 := x-wrapMod(x, 2), y-wrapMod(y, 4)
	for dy := 0; dy < 4; dy++ {
		for dx := 0; dx < 2; dx++ {
			if c.at(x0+dx, y0+dy) != inkNone && c.matAt(x0+dx, y0+dy) != c.pen {
				c.clear(x0+dx, y0+dy)
			}
		}
	}
}

// zetaCellTaken reports whether the terminal cell holding dot (x, y) already shows something
// in another colour. A cell has one colour, so a bright ring dot there would repaint the
// loops it shares the cell with; the ring passes behind them instead.
func zetaCellTaken(c *dotCanvas, x, y int) bool {
	x0, y0 := x-wrapMod(x, 2), y-wrapMod(y, 4)
	for dy := 0; dy < 4; dy++ {
		for dx := 0; dx < 2; dx++ {
			if c.at(x0+dx, y0+dy) != inkNone && c.matAt(x0+dx, y0+dy) != c.pen {
				return true
			}
		}
	}
	return false
}

// zetaRing draws a soft ring of radius r, its dots kept with density dens.
func zetaRing(c *dotCanvas, cx, cy, r, dens float64, ink uint8) {
	const n = 64 // a fixed set of angles, so a growing ring keeps its dots and doesn't sparkle
	for i := 0; i < n; i++ {
		if hash01(i, 7411) >= dens {
			continue
		}
		a := float64(i) / float64(n) * 2 * math.Pi
		c.set(roundInt(cx+float64(float64(r*math.Cos(a))*zetaAspect)), roundInt(cy+float64(r*math.Sin(a))), ink)
	}
}

// head is the moving point: white-hot, with a soft amber halo.
func (v *zetaView) head() {
	n := v.n
	vis := n.ease * (1 - n.fade)
	if vis <= 0 {
		return
	}
	hx, hy := v.g.at(n.head.re, n.head.im)
	c := v.c
	if vis > 0.4 {
		c.use(matZetaAmber)
		zetaRing(c, float64(hx), float64(hy), 2.6, 0.55*vis, inkMid)
	}
	c.use(matZetaHead)
	c.disc(float64(hx), float64(hy), 0.5+vis, inkLight, nil)
}

// ahead is Enter: the way from the head to the next zero lights up, running ahead along the
// curve into the origin, which pulses as it arrives; then it fades.
func (v *zetaView) ahead() {
	if v.st.event <= 0 {
		return
	}
	k, ok := v.n.target(v.st)
	ph := v.st.eventPhase()
	env := smoothstep(0, 0.1, ph) * (1 - smoothstep(0.62, 1, ph))
	if env <= 0 {
		return
	}
	c := v.c
	if ok {
		zi := v.cv.zeroAt[k]
		from, to := v.n.u, v.cv.pts[zi].s
		front := from + float64((to-from)*smoothstep(0.02, 0.5, ph))
		c.use(matZetaAhead)
		lx, ly := v.g.at(v.n.head.re, v.n.head.im)
		ink := inkNear
		if env < 0.5 {
			ink = inkMid
		}
		d := 0
		fx, fy := lx, ly
		for i := v.n.hi + 1; i <= zi && v.cv.pts[i].s <= front; i++ {
			p := v.cv.pts[i]
			x, y := v.g.at(p.re, p.im)
			if x == lx && y == ly {
				continue
			}
			zetaLine(lx, ly, x, y, func(px, py int) {
				d++
				if d%2 == 0 && hash01(d, 7421) < env*1.6 {
					c.set(px, py, ink)
				}
			})
			lx, ly, fx, fy = x, y, x, y
		}
		if ph < 0.5 {
			c.disc(float64(fx), float64(fy), 1, inkLight, nil)
		}
	}
	// The origin pulses as the light arrives — unless the head has got there first, when the
	// zero's own flash says it. An Enter with no zero ahead (in the dissolve) just pulses it.
	if _, aimed := v.n.aim(v.st); (ok || !aimed) && ph >= 0.45 {
		c.use(matZetaAhead)
		zetaHalo(c, v.oxI, v.oyI, (ph-0.45)/0.55)
	}
}

// --- the oscilloscope ------------------------------------------------------------------------

// zAt is Hardy's Z(t), interpolated from the table.
func (cv *zetaCurve) zAt(t float64) float64 {
	i := cv.atT(t)
	if i >= len(cv.pts)-1 {
		return cv.pts[len(cv.pts)-1].z
	}
	a, b := cv.pts[i], cv.pts[i+1]
	if b.t <= a.t {
		return a.z
	}
	f := (t - a.t) / (b.t - a.t)
	return a.z + float64((b.z-a.z)*f)
}

// zetaScopeGain is the oscilloscope's gentle compression of Z (as a fraction of its largest
// size): Z grows with t, and at a linear scale the first sweeps would be all but flat. A
// signed power keeps the sign, so every zero crosses the baseline exactly where it is.
func zetaScopeGain(z float64) float64 {
	if z < 0 {
		return -math.Pow(-z, 0.62)
	}
	return math.Pow(z, 0.62)
}

// scope is the strip along the bottom: Hardy's Z(t), swept left to right like a heart monitor
// over zetaSweep units of t, the new sweep writing over the last; its baseline is Z = 0, and
// each zero is marked where the trace crosses it.
func (v *zetaView) scope() {
	g := &v.g
	c := v.c
	cv := v.cv
	n := v.n
	L, R := g.x0, g.x1
	wd := R - L
	ht := n.head.t
	page := ht - wrapModF(ht, zetaSweep)
	xb := L + float64(wrapModF(ht, zetaSweep)/zetaSweep*wd)
	xOf := func(t float64) float64 { return L + float64(wrapModF(t, zetaSweep)/zetaSweep*wd) }
	base := int(g.sBase)
	// Baseline and end caps.
	c.use(matZetaGrid)
	for x := int(L); x <= int(R); x += 2 {
		c.set(x, base, inkFar)
	}
	for _, x := range [2]int{int(L), int(R)} {
		for dy := -2; dy <= 2; dy++ {
			c.set(x, base+dy, inkFar)
		}
	}
	yOf := func(t float64) int { return roundInt(g.sBase - float64(zetaScopeGain(cv.zAt(t)/cv.maxZ)*g.sZ)) }
	// The trace, column by column, joined vertically so steep stretches stay unbroken.
	prevY, prevOn := 0, false
	for x := int(L); x <= int(R); x++ {
		f := float64((float64(x) - L) / wd * zetaSweep)
		var t float64
		cur := float64(x) <= xb
		switch {
		case cur:
			t = page + f
		case float64(x) > xb+4 && page-zetaSweep+f >= 0:
			t = page - zetaSweep + f
		default:
			prevOn = false
			continue
		}
		y := yOf(t)
		ink := inkFar
		c.use(matZetaGhost)
		if cur {
			c.use(matZetaScope)
			ink = inkNear
		}
		lo, hi := y, y
		if prevOn {
			lo, hi = min(y, prevY+1), max(y, prevY-1)
			if prevY < y {
				lo = prevY + 1
			} else if prevY > y {
				hi = prevY - 1
			}
			lo, hi = min(lo, y), max(hi, y)
		}
		for yy := lo; yy <= hi; yy++ {
			if v.keep(x, yy) {
				c.set(x, yy, ink)
			}
		}
		prevY, prevOn = y, true
	}
	// Zero marks: this sweep's bright, the last sweep's faint.
	c.use(matZetaZero)
	for i, z := range cv.zeros {
		var ink uint8
		switch {
		case z <= ht && z >= page:
			ink = inkMid
			if i == n.zeros-1 && n.flash() > 0.35 {
				c.use(matZetaFlash)
				ink = inkLight
			}
		case z < page && z >= page-zetaSweep && xOf(z) > xb+4:
			ink = inkFar
		default:
			continue
		}
		x := roundInt(xOf(z))
		for dy := -2; dy <= 2; dy++ {
			if dy != 0 && v.keep(x, base+dy) {
				c.set(x, base+dy, ink)
			}
		}
		c.use(matZetaZero)
	}
	// Enter: the stretch ahead to the next zero, and its crossing marked.
	if k, ok := n.target(v.st); ok {
		ph := v.st.eventPhase()
		env := smoothstep(0, 0.1, ph) * (1 - smoothstep(0.62, 1, ph))
		gz := cv.zeros[k]
		front := ht + float64((gz-ht)*smoothstep(0.02, 0.5, ph))
		c.use(matZetaAhead)
		for t, j := ht, 0; t <= front; j++ {
			x := roundInt(xOf(t))
			if j%2 == 0 && hash01(j, 7431) < env*1.6 {
				c.set(x, yOf(t), inkNear)
			}
			t += zetaSweep / wd
		}
		if env > 0.3 && ph > 0.3 {
			x := roundInt(xOf(gz))
			for _, o := range [6][2]int{{0, -5}, {0, -4}, {-1, -5}, {1, -5}, {0, 4}, {0, 5}} {
				c.set(x+o[0], base+o[1], inkNear)
			}
		}
	}
	// The beam.
	if n.fade <= 0 {
		c.use(matZetaHead)
		c.set(roundInt(xb), yOf(ht), inkLight)
		c.set(roundInt(xb)-1, yOf(ht), inkNear)
	}
}
