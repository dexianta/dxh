package pixel

import "math"

// Drawing /pixel apollonian. Every circle of the gasket big enough to see is found by walking
// Descartes' tree from the root quadruple (each gap's circle from its three neighbours and
// the circle beyond, in whole numbers), carried through the dive's Möbius map onto the
// canvas, and drawn as a ring lit from the upper left; a gap whose bounding circle (the one
// through its three points of contact) maps off the canvas or under a dot is not entered.

const (
	apAspect  = 1.15 // terminal dots are a little narrower than tall
	apOpenRho = 0.16 // the stretch of the gasket's plane across the frame's short half-size, at a loop's start
	apMinR    = 0.3  // circles under this radius (dots) are left out
	apAngle   = 0.0  // the frame's turn at a loop's start (radians)
)

// apRamp is the colour by size on screen: deep for the big circles, paling as they shrink.
var apRamp = [7]pixelMat{matApDeep, matApBlue, matApAzure, matApTeal, matApAqua, matApMint, matApPale}

// apDrawn is a circle in view: its centre (dots) and radius (in dots down; ×apAspect across).
type apDrawn struct {
	x, y, r float64
	c       apCircle
}

// apFrame is where the dive sits on the canvas.
type apFrame struct {
	gx, gy             float64 // the dive's centre (dots)
	rho                float64 // the frame's short half-size (dots down)
	x0, y0, x1, y1     int     // drawn in full; beyond it (in the TUI) only a faint texture
	feather            bool    // the full box doesn't fill the canvas: its sides fade out
	bx0, bx1, by0, by1 float64 // the canvas about the centre, in dots down (X right, Y up)
	v                  apMob   // the gasket's plane → the canvas about the centre (X right, Y up)
}

// apGeometry frames the dive: in the TUI's open column beside the prose, centred on it;
// anywhere else (the gallery, the narrow fallback) on the whole canvas.
func apGeometry(c *dotCanvas, an spaceAnchor) apFrame {
	w, h := float64(c.w), float64(c.h)
	var fr apFrame
	var hx, hy float64
	if an.r >= 30 && an.bottom-an.top >= 40 && an.cx > w*0.55 {
		top, bottom := an.top, math.Min(an.bottom, h)
		fr.gx, fr.gy, hx, hy = an.cx, (top+bottom)/2, an.r, (bottom-top)/2
		fr.x0, fr.y0, fr.x1, fr.y1 = int(an.cx-an.r)-2, int(top), int(an.cx+an.r)+3, int(bottom)
	} else {
		top, bottom := an.chatTop, math.Min(an.chatBottom, h)
		fr.gx, fr.gy, hx, hy = w/2, (top+bottom)/2, w/2, (bottom-top)/2
		fr.x0, fr.y0, fr.x1, fr.y1 = 0, 0, c.w, c.h
	}
	fr.feather = fr.x0 > 0 || fr.y0 > 0 || fr.x1 < c.w || fr.y1 < c.h
	fr.rho = math.Max(8, math.Min(hx/apAspect, hy))
	fr.bx0, fr.bx1 = -fr.gx/apAspect, (w-fr.gx)/apAspect
	fr.by0, fr.by1 = fr.gy-h, fr.gy
	return fr
}

// view sets the frame's map at fraction f of a loop: the opening frame A (q at the centre,
// apOpenRho of the plane across the short half-size) after the flow g⁻ᶠ.
func (fr *apFrame) view(f float64) {
	tg := &apCoxeter
	n := tg.flow(f)
	sn, cs := mbSinCos(apAngle)
	s := apScale(apZ{cs, sn}, fr.rho/apOpenRho)
	q := apZ{tg.qx, tg.qy}
	// A(z) = s·(z − q) after n: [[s·a − s·q·c, s·b − s·q·d], [c, d]].
	sq := apMul(s, q)
	fr.v = apMob{
		a: apSub(apMul(s, n.a), apMul(sq, n.c)),
		b: apSub(apMul(s, n.b), apMul(sq, n.d)),
		c: n.c,
		d: n.d,
	}
}

// meets reports the disc (centre o, radius r, about the centre in dots down) reaching the
// canvas; covers reports it covering the whole canvas.
func (fr *apFrame) meets(o apZ, r float64) bool {
	dx := math.Max(math.Max(fr.bx0-o.x, o.x-fr.bx1), 0)
	dy := math.Max(math.Max(fr.by0-o.y, o.y-fr.by1), 0)
	return float64(dx*dx)+float64(dy*dy) <= float64((r+1)*(r+1))
}

func (fr *apFrame) covers(o apZ, r float64) bool {
	dx := math.Max(math.Abs(fr.bx0-o.x), math.Abs(o.x-fr.bx1))
	dy := math.Max(math.Abs(fr.by0-o.y), math.Abs(o.y-fr.by1))
	return float64(dx*dx)+float64(dy*dy) < float64((r-1)*(r-1)) && r > 1
}

// dots places a point of the frame's plane (about the centre, dots down, Y up) on the canvas.
func (fr *apFrame) dots(p apZ) (float64, float64) {
	return fr.gx + float64(apAspect*p.x), fr.gy - p.y
}

// enumerate lists every circle in view at least apMinR across.
func (fr *apFrame) enumerate(out []apDrawn) []apDrawn {
	out = out[:0]
	r := &apRoot
	for i := range r {
		out = fr.emit(out, &r[i])
	}
	for i := 0; i < 4; i++ {
		a, b, c, d := apOthers(i)
		out = fr.gap(out, &r[a], &r[b], &r[c], &r[d], 0)
	}
	return out
}

// gap visits the gap between a, b and c opposite d: its circle, then its three smaller gaps.
func (fr *apFrame) gap(out []apDrawn, a, b, c, d *apCircle, depth int) []apDrawn {
	if depth > 400 {
		return out
	}
	if dual := apDual(a, b, c, d); dual.k > 0 {
		// The gap lies inside its dual circle; everything in it is smaller than a third of
		// that circle (the gap's own circle is at most 0.27 of it, for three equal circles).
		o, rr, out2 := fr.v.circle(dual.centre(), dual.radius())
		if out2 {
			if fr.covers(o, rr) { // the gap maps beyond a circle round the whole canvas
				return out
			}
		} else if float64(rr*0.35) < apMinR || !fr.meets(o, rr) {
			return out
		}
	}
	e := apChild(a, b, c, d)
	out = fr.emit(out, &e)
	out = fr.gap(out, a, b, &e, c, depth+1)
	out = fr.gap(out, a, &e, c, b, depth+1)
	return fr.gap(out, &e, b, c, a, depth+1)
}

// emit adds circle e if its ring is in view.
func (fr *apFrame) emit(out []apDrawn, e *apCircle) []apDrawn {
	o, r, _ := fr.v.circle(e.centre(), e.radius())
	if r < apMinR || r > 1e7 || !fr.meets(o, r) || fr.covers(o, r) {
		return out
	}
	x, y := fr.dots(o)
	return append(out, apDrawn{x: x, y: y, r: r, c: *e})
}

// --- painting --------------------------------------------------------------------------------

// apPainter draws onto the canvas, full inside the frame's box and as a faint dotted ghost
// beyond it.
type apPainter struct {
	c   *dotCanvas
	fr  *apFrame
	pts []apDot // scratch
}

func (p *apPainter) put(x, y int, ink uint8, mat pixelMat) {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h {
		return
	}
	if p.faint(x, y) {
		if ink >= inkFar && hash01(y*7919+x, 6151) < 0.3 {
			p.c.use(matApDust)
			p.c.set(x, y, inkFar)
		}
		return
	}
	p.c.use(mat)
	p.c.set(x, y, ink)
}

// faint reports a dot beyond the frame's box (its sides fade over a dozen dots).
func (p *apPainter) faint(x, y int) bool {
	fr := p.fr
	if x < fr.x0 || x >= fr.x1 || y < fr.y0 || y >= fr.y1 {
		return true
	}
	if !fr.feather {
		return false
	}
	e := min(x-fr.x0, fr.x1-1-x)
	return e < 12 && hash01(y*7919+x, 6157) < 1-float64(e)/12
}

// apLight is the light's direction (from the upper left), in the plane with Y up.
var apLightX, apLightY = -0.6, 0.8

// apDot is one dot of a ring on its way to the canvas.
type apDot struct {
	x, y int
	lit  float64 // the light on it: 1 facing the light, −1 away
}

// ring draws circle d as a crisp one-dot ring in its size's colour, lit from the upper left:
// a pale highlight on the side facing the light, a deeper shade on the far side.
func (p *apPainter) ring(d *apDrawn) {
	r := d.r
	if r < 0.75 { // under a dot and a half across: a speck
		p.put(int(math.Floor(d.x)), int(math.Floor(d.y)), inkFar, matApDust)
		return
	}
	ri, ink := apStyle(r)
	if r >= 24 { // the big circles' rings are two dots thick: an inner line first
		in := *d
		in.r = r - 0.9
		for _, pt := range p.outline(&in) {
			mat := apRamp[ri]
			if pt.lit < -0.45 {
				mat = apRamp[max(0, ri-1)]
			}
			p.put(pt.x, pt.y, ink, mat)
		}
	}
	pts := p.outline(d)
	for _, pt := range pts {
		k, mat := ink, apRamp[ri]
		switch {
		case pt.lit > 0.62 && r >= 10: // the highlight
			k, mat = inkLight, matApLit
			if r < 20 {
				k, mat = inkNear, apRamp[min(6, ri+2)]
			}
		case pt.lit > 0.3 && r >= 20: // the highlight's soft edge
			mat = apRamp[min(6, ri+1)]
		case pt.lit < -0.45 && r >= 4: // the far side, deeper
			mat = apRamp[max(0, ri-1)]
			if k > inkFar {
				k--
			}
		}
		p.put(pt.x, pt.y, k, mat)
	}
}

// glow draws the lens edge inside a big circle: a thin arc just inside the ring on the side
// facing the light, a shade paler, tapering off round the sides.
func (p *apPainter) glow(d *apDrawn) {
	if d.r < 14 {
		return
	}
	ri, _ := apStyle(d.r)
	in := *d
	in.r = d.r - 2.6
	if d.r >= 40 {
		in.r = d.r - 3.4
	}
	for i, pt := range p.outline(&in) {
		switch {
		case pt.lit > 0.5:
		case pt.lit > 0.2 && i%2 == 0:
		default:
			continue
		}
		p.put(pt.x, pt.y, inkMid, apRamp[min(6, ri+1)])
	}
}

// apStyle is a ring's shade on the ramp (0 deep, for the biggest, … 6 pale) and its ink, by
// its radius in dots.
func apStyle(r float64) (int, uint8) {
	t := clampF(float64(mbLog2(r)/6), 0, 1) // 0 at a one-dot radius, 1 at 64 dots
	ri := min(6, max(0, int(float64((1-t)*7))))
	switch {
	case r >= 9:
		return ri, inkNear
	case r >= 3:
		return ri, inkMid
	}
	return ri, inkFar
}

// outline is the ring's dots, in order round it, each once, with the corners of its staircase
// trimmed so it reads as a one-dot line.
func (p *apPainter) outline(d *apDrawn) []apDot {
	pts := p.pts[:0]
	steps, from, span := p.arc(d)
	sn, cs := mbSinCos(from)
	sd, cd := mbSinCos(span / float64(steps))
	for i := 0; i <= steps; i++ {
		x := int(math.Floor(d.x + float64(apAspect*float64(d.r*cs))))
		y := int(math.Floor(d.y - float64(d.r*sn)))
		lit := float64(cs*apLightX) + float64(sn*apLightY)
		n := len(pts)
		switch {
		case n > 0 && pts[n-1].x == x && pts[n-1].y == y:
		case n > 1 && absInt(pts[n-2].x-x) <= 1 && absInt(pts[n-2].y-y) <= 1:
			pts[n-1] = apDot{x, y, lit} // the corner between them is redundant
		default:
			pts = append(pts, apDot{x, y, lit})
		}
		cs, sn = float64(cs*cd)-float64(sn*sd), float64(sn*cd)+float64(cs*sd)
	}
	p.pts = pts
	return pts
}

// arc is how to step round a ring: the number of steps, the angle to start from and the angle
// to cover — all the way round, unless the ring is far bigger than the canvas (then only the
// stretch that can cross it).
func (p *apPainter) arc(d *apDrawn) (steps int, from, span float64) {
	r := d.r
	fr := p.fr
	wx, wy := fr.bx1-fr.bx0, fr.by1-fr.by0
	diag := math.Sqrt(float64(wx*wx) + float64(wy*wy))
	step := 0.55 / float64(r*apAspect)
	from, span = 0, 2*math.Pi
	if r > 2*diag {
		// Towards the canvas's middle from the ring's centre, and a little either side.
		mx, my := (fr.bx0+fr.bx1)/2, (fr.by0+fr.by1)/2
		ox, oy := (d.x-fr.gx)/apAspect, fr.gy-d.y
		dx, dy := mx-ox, my-oy
		l := math.Sqrt(float64(dx*dx) + float64(dy*dy))
		half := math.Min(math.Pi, float64(2.2*diag)/r+0.02)
		from = apAtan2(dy/l, dx/l) - half
		span = 2 * half
	}
	steps = int(span/step) + 1
	return steps, from, span
}

// apAtan2 is the angle of the unit vector (x, y), FMA-safe: reduced to atan t with
// 0 ≤ t ≤ tan(π/12), then a short odd series.
func apAtan2(y, x float64) float64 {
	ax, ay := math.Abs(x), math.Abs(y)
	swap := ay > ax
	t := ay / ax
	if swap {
		t = ax / ay
	}
	off := 0.0
	if t > 0.2679491924311227 { // atan t = π/6 + atan((t√3 − 1)/(√3 + t))
		t = (float64(t*math.Sqrt(3)) - 1) / (math.Sqrt(3) + t)
		off = math.Pi / 6
	}
	a := off + apAtanSeries(t)
	if swap {
		a = math.Pi/2 - a
	}
	if x < 0 {
		a = math.Pi - a
	}
	if y < 0 {
		a = -a
	}
	return a
}

// apAtanSeries is atan t for |t| ≤ tan(π/12): t − t³/3 + t⁵/5 − …
func apAtanSeries(t float64) float64 {
	t2 := float64(t * t)
	s := 0.0
	for n := 25; n >= 3; n -= 2 {
		s = float64(t2 * (1/float64(n) - s))
	}
	// s = t²/3 − t⁴/5 + … ; atan t = t·(1 − s)
	return float64(t * (1 - s))
}

// drawApollonian paints the frame.
func drawApollonian(c *dotCanvas, an spaceAnchor, st ambientState, s *apollonianBio) {
	fr := apGeometry(c, an)
	n, f := apClock(st)
	fr.view(f)
	s.discs = fr.enumerate(s.discs)
	q := apQuadAt(&apCoxeter, &s.quad, n)
	p := &apPainter{c: c, fr: &fr, pts: s.pts}
	for i := range s.discs {
		p.glow(&s.discs[i])
	}
	for i := range s.discs {
		p.ring(&s.discs[i])
	}
	for i := range s.discs {
		p.numeral(&s.discs[i], &q, 1)
	}
	if st.event > 0 {
		p.enter(st, f, &q)
	}
	s.pts = p.pts
}
