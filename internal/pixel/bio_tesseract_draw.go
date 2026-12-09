package pixel

import "math"

// Drawing the tesseract scene: the figure in "world" units — vertical dots, x divided by the
// dots' aspect so circles stay round — inside a unit ball (the circumscribed 3-sphere's
// shadow) centred in the open area. A depth buffer gives nearer edges the last word.

const tessAspect = 1.15 // terminal dots are a little narrower than tall

// tessGeom places the unit ball on the canvas.
type tessGeom struct {
	cx, cy float64 // its centre (dots)
	r      float64 // its radius (vertical dots)
}

// tessFrame centres the ball in the open column beside the prose when there is one, else in
// the whole chat area, as big as fits.
func tessFrame(c *dotCanvas, an spaceAnchor) tessGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, bw := w/2, w
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, bw, top, bottom = an.cx, 2*an.r, an.top, math.Min(an.bottom, float64(c.h))
	}
	r := math.Min((bottom-top)/2, bw/2/tessAspect) * 0.93 / tessSilhouette
	return tessGeom{cx: cx, cy: (top + bottom) / 2, r: math.Max(r, 8)}
}

// screen maps a projected point to dots.
func (g tessGeom) screen(p tessProj) (x, y float64) {
	return g.cx + float64(p.x*g.r*tessAspect), g.cy - float64(p.y*g.r)
}

// --- the depth buffer ------------------------------------------------------------------------

type tessPainter struct {
	c     *dotCanvas
	z     []int16
	front []int32 // near tube-core dots, for the crossing gaps
}

const tessZNone = math.MinInt16

// plot sets a dot (z towards the viewer, unit-ball units) if nothing nearer holds it; dens < 1
// thins it with a grain fixed to the screen.
func (p *tessPainter) plot(x, y int, z float64, ink uint8, dens float64) bool {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h {
		return false
	}
	if dens < 1 && (dens <= 0 || hash01(x*7919+y*104729, 4811) >= dens) {
		return false
	}
	q := int16(clampF(math.Round(z*8000), -32000, 32000))
	k := y*p.c.w + x
	if q < p.z[k] {
		return false
	}
	p.z[k] = q
	p.c.set(x, y, ink)
	return true
}

// gaps clears the dots right beside each near tube core that lie well behind it, so crossings
// read as over and under.
func (p *tessPainter) gaps(depth float64) {
	w := p.c.w
	lim := int(depth * 8000)
	for _, k := range p.front {
		zf := int(p.z[k])
		x, y := int(k)%w, int(k)/w
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nx, ny := x+d[0], y+d[1]
			if nx < 0 || ny < 0 || nx >= w || ny >= p.c.h {
				continue
			}
			if zn := p.z[ny*w+nx]; zn != tessZNone && int(zn) < zf-lim {
				p.c.clear(nx, ny)
				p.z[ny*w+nx] = tessZNone
			}
		}
	}
}

// --- colour --------------------------------------------------------------------------------

// tessMats are the w hues, far side of 4-space to near, each lit / body / dim.
var tessMats = [4][3]pixelMat{
	{matTesIndigoLit, matTesIndigo, matTesIndigoDim},
	{matTesCyanLit, matTesCyan, matTesCyanDim},
	{matTesGoldLit, matTesGold, matTesGoldDim},
	{matTesCoralLit, matTesCoral, matTesCoralDim},
}

const (
	tessLit = iota
	tessBody
	tessDim
)

// tessHue picks a dot's w hue, dithering across the boundaries between them so the ramp is
// smooth along an edge.
func tessHue(w float64, x, y int) int {
	// w = ±½ (the tesseract's two cubes at rest) falls in the middle of the outer hues.
	h := clampF(2+float64(3*w), 0, 3.9999)
	i := int(h)
	f := h - float64(i)
	switch {
	case f < 0.3 && i > 0 && dither(x, y, 0.5-f/0.6):
		return i - 1
	case f > 0.7 && i < 3 && dither(x, y, (f-0.7)/0.6):
		return i + 1
	}
	return i
}

// --- the scene ------------------------------------------------------------------------------

type tessView struct {
	g   tessGeom
	p   *tessPainter
	s   *tesseractBio
	cxw float64 // the double rotation's cosines and sines
	sxw float64
	cyz float64
	syz float64
}

func drawTesseract(c *dotCanvas, an spaceAnchor, st ambientState, s *tesseractBio) {
	ps := tessPolytopes()
	g := tessFrame(c, an)
	drawTessSpecks(c, g)
	if cap(s.zbuf) < c.w*c.h {
		s.zbuf = make([]int16, c.w*c.h)
	}
	p := &tessPainter{c: c, z: s.zbuf[:c.w*c.h], front: s.front[:0]}
	for i := range p.z {
		p.z[i] = tessZNone
	}
	xw, yz := tessAngles(st)
	v := &tessView{g: g, p: p, s: s, cxw: math.Cos(xw), sxw: math.Sin(xw), cyz: math.Cos(yz), syz: math.Sin(yz)}
	v.ring()
	if s.morph > 0 {
		t := s.morphT()
		out, in := tessEase(t)
		v.figure(ps[s.at], out, 1-dnaSmooth(0.5, 0.85, t))
		v.figure(ps[s.to], in, dnaSmooth(0.15, 0.5, t))
	} else {
		v.figure(ps[s.at], 1, 1)
	}
	p.gaps(0.1)
	s.front = p.front
}

// drawTessSpecks is a faint, still field of specks — the space the figure turns in.
func drawTessSpecks(c *dotCanvas, g tessGeom) {
	w, h := float64(c.w), float64(c.h)
	c.use(matNone)
	for i, n := 0, int(w*h*0.0016); i < n; i++ {
		c.set(int(hash01(i, 4801)*w), int(hash01(i, 4802)*h), inkFar)
	}
}

// ring is the circumscribed 3-sphere's outline: a faint dotted circle round the figure.
func (v *tessView) ring() {
	g := v.g
	rr := float64(g.r * tessSilhouette * 1.015)
	n := int(2 * math.Pi * rr / 3)
	v.p.c.use(matTesIndigoDim)
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		x := g.cx + float64(rr*tessAspect*math.Cos(a))
		y := g.cy + float64(rr*math.Sin(a))
		v.p.plot(roundInt(x), roundInt(y), -2, inkFar, 1)
	}
}

// figure draws one polytope: its edges grown to the share reach of their length out of each
// end (1 whole), and its vertex beads at size bead (0 none).
func (v *tessView) figure(pt *tessPoly, reach, bead float64) {
	if reach <= 0 && bead <= 0 {
		return
	}
	if cap(v.s.proj) < len(pt.verts) {
		v.s.proj = make([]tessProj, len(pt.verts))
	}
	proj := v.s.proj[:len(pt.verts)]
	for i, vt := range pt.verts {
		proj[i] = tessProject(tessRotate(vt, v.cxw, v.sxw, v.cyz, v.syz))
	}
	if reach > 0 {
		for _, e := range pt.edges {
			v.edge(pt, proj[e[0]], proj[e[1]], reach)
		}
	}
	if bead > 0 && pt.bead > 0 {
		for _, q := range proj {
			v.bead(pt, q, bead)
		}
	}
}

// cue is how near a point reads (0 far, 1 near): its 3D depth, and for the dense figures its
// w as well, so the far side of 4-space recedes too.
func tessCue(pt *tessPoly, z, w float64) float64 {
	d := clampF((z+1)/2, 0, 1)
	if pt.crowd > 0 {
		d = float64(d*(1-float64(0.45*pt.crowd))) + float64(0.45*pt.crowd*clampF((w+1)/2, 0, 1))
	}
	return d
}

// edge draws one edge as a lit tube from a to b; with reach < 1 only that share of it, half
// grown out of each end.
func (v *tessView) edge(pt *tessPoly, a, b tessProj, reach float64) {
	g := v.g
	ax, ay := g.screen(a)
	bx, by := g.screen(b)
	dx, dy := bx-ax, by-ay
	tl := math.Hypot(dx/tessAspect, dy)
	if tl < 1e-9 {
		return
	}
	nx, ny := -dy/tl, dx/tl/tessAspect // across the tube (world units, y down)
	// The light comes from the upper left: how much the tube's +n side faces it.
	facing := float64(nx*-0.55) + float64(ny*-0.83)
	rt := math.Min(2.1, float64(pt.tube*g.r*(a.k+b.k)/2))
	n := int(math.Ceil(math.Max(math.Abs(dx), math.Abs(dy)) * 1.1))
	if n < 1 {
		n = 1
	}
	half := reach / 2
	// The dense figures thin their far side harder the smaller the view.
	crowd := math.Min(1.05, float64(pt.crowd*math.Sqrt(72/g.r)))
	floor := math.Max(0.04, 1-float64(0.9*crowd))
	lo, hi := 0.15+float64(0.25*crowd), 0.6+float64(0.2*crowd)
	// Stubs (an edge drawing back into its vertices, or growing out of them) fade as they go.
	fade := dnaSmooth(0, 0.35, reach)
	// A dense figure's further edges are dotted, every step-th dot — a regular pattern that
	// travels with the edge reads as structure where random thinning reads as noise — and
	// the faintest are left out.
	step := 1
	if crowd > 0 {
		mid := floor + float64((1-floor)*dnaSmooth(lo, hi, tessCue(pt, (a.z+b.z)/2, (a.w+b.w)/2)))
		if mid < 0.16 {
			return
		}
		step = min(6, roundInt(1/mid))
		floor, lo, hi = 1, 0, 1
	}
	for s := 0; s <= n; s++ {
		t := float64(s) / float64(n)
		if reach < 1 && t > half && t < 1-half || s%step != 0 {
			continue
		}
		x, y := ax+float64(dx*t), ay+float64(dy*t)
		z, w := a.z+float64((b.z-a.z)*t), a.w+float64((b.w-a.w)*t)
		q := tessCue(pt, z, w)
		dens := float64(fade * (floor + float64((1-floor)*dnaSmooth(lo, hi, q))))
		ink := uint8(inkFar)
		switch {
		case q > 0.55:
			ink = inkNear
		case q > 0.3:
			ink = inkMid
		}
		if rt < 0.55 {
			lvl := tessBody
			if q < 0.4 {
				lvl = tessDim
			}
			px, py := roundInt(x), roundInt(y)
			v.p.c.use(tessMats[tessHue(w, px, py)][lvl])
			v.p.plot(px, py, z, ink, dens)
			continue
		}
		for o := -rt; o <= rt+1e-9; o += 0.6 {
			tt := o / rt
			bulge := math.Sqrt(math.Max(0, 1-float64(tt*tt)))
			shade := float64(tt*facing) + float64(bulge*0.55)
			lvl := tessBody
			switch {
			case q < 0.4 || shade < 0.05:
				lvl = tessDim
			case q > 0.5 && shade > 0.78:
				lvl = tessLit
			}
			px, py := roundInt(x+float64(o*nx*tessAspect)), roundInt(y+float64(o*ny))
			v.p.c.use(tessMats[tessHue(w, px, py)][lvl])
			pz := z + float64(bulge*rt/g.r)
			if v.p.plot(px, py, pz, ink, dens) && q > 0.45 && math.Abs(tt) < 0.5 {
				v.p.front = append(v.p.front, int32(py*v.p.c.w+px))
			}
		}
	}
}

// bead draws a vertex as a small bright ball, lit from the upper left.
func (v *tessView) bead(pt *tessPoly, q tessProj, size float64) {
	g := v.g
	r := float64(pt.bead*g.r*q.k) * size
	if r < 0.5 {
		return
	}
	x, y := g.screen(q)
	cue := tessCue(pt, q.z, q.w)
	ink := uint8(inkNear)
	if cue > 0.5 {
		ink = inkLight
	} else if cue < 0.3 {
		ink = inkMid
	}
	rx := float64(r * tessAspect)
	for py := int(math.Floor(y - r)); py <= int(math.Ceil(y+r)); py++ {
		for px := int(math.Floor(x - rx)); px <= int(math.Ceil(x+rx)); px++ {
			ddx, ddy := (float64(px)-x)/tessAspect, float64(py)-y
			d2 := float64(ddx*ddx) + float64(ddy*ddy)
			if d2 > float64(r*r)+0.2 {
				continue
			}
			lvl := tessBody
			if float64(ddx*-0.55)+float64(ddy*-0.83) > -0.2*r || cue > 0.7 {
				lvl = tessLit
			}
			if cue < 0.35 {
				lvl = tessDim
			}
			v.p.c.use(tessMats[tessHue(q.w, px, py)][lvl])
			v.p.plot(px, py, q.z+float64(r/g.r)+0.02, ink, 1)
		}
	}
}
