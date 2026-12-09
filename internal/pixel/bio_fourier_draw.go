package pixel

import "math"

// Drawing the fourier scene. Shape units (the drawing's larger half-extent is 1, y down) map
// to dots with x stretched by the dots' aspect, so circles stay round on screen.

const (
	fourierAspect   = 1.1  // terminal dots are a little narrower than tall
	fourierFill     = 0.84 // how much of the open area the drawing fills
	fourierMinRing  = 5.0  // the smallest circle drawn (dots of radius)
	fourierMaxRings = 30   // the most circles drawn
	fourierMinArm   = 5.0  // the shortest arm drawn on its own (dots)
	fourierHot      = 0.012
	fourierFresh    = 0.4
	fourierSkelTail = 0.3 // the loop the skeleton's pen leaves bright behind it
)

// fourierGeom places a drawing on the canvas.
type fourierGeom struct {
	cx, cy float64 // the drawing's centre (dots)
	s      float64 // dots per shape unit, up the screen
}

// fourierFrame fits a drawing into the open area: the right-hand column beside the prose when
// there is one, else the whole chat area.
func fourierFrame(c *dotCanvas, an spaceAnchor, sh *fourierShape) fourierGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, bw := w/2, w
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, bw, top, bottom = an.cx, 2*an.r, an.top, math.Min(an.bottom, float64(c.h))
	}
	halfW, halfH := math.Max(1, bw/2), math.Max(1, (bottom-top)/2)
	s := fourierFill * math.Min(halfW/float64(sh.halfW*fourierAspect), halfH/sh.halfH)
	return fourierGeom{cx: cx, cy: (top + bottom) / 2, s: math.Max(s, 0.5)}
}

// at maps a point (shape units, about the drawing's centre) to dots.
func (g fourierGeom) at(x, y float64) (float64, float64) {
	return g.cx + float64(float64(x*g.s)*fourierAspect), g.cy + float64(y*g.s)
}

// fourierJoint is a joint of the chain: where a term's vector ends (dots), and the radius of
// its circle (dots, up the screen).
type fourierJoint struct {
	x, y, rad float64
	k         int
}

type fourierView struct {
	c   *dotCanvas
	s   *fourierBio
	sh  *fourierShape
	g   fourierGeom
	ox  float64 // the chain's origin, c_0 (dots)
	oy  float64
	j   []fourierJoint
	enc float64 // Enter's skeleton, 0 (none) … 1 (in full)
}

func drawFourier(c *dotCanvas, an spaceAnchor, st ambientState, s *fourierBio) {
	shapes := fourierShapes()
	drawFourierSpecks(c)
	if s.re == nil {
		s.re, s.im = make([]float64, fourierM), make([]float64, fourierM)
		s.sre, s.sim = make([]float64, fourierM), make([]float64, fourierM)
	}
	if s.prev >= 0 && s.prevFade > 0 {
		v := newFourierView(c, an, s, &shapes[s.prev])
		v.faded(s.prevN, s.prevFade)
	}
	v := newFourierView(c, an, s, &shapes[s.d])
	if e := s.enterPhase(st); e >= 0 {
		v.enc = smoothstep(0, 0.12, e) * (1 - smoothstep(0.65, 1, e))
	}
	v.chain()
	v.circles()
	v.skeletonCircles()
	v.skeletonCurve()
	v.trail()
	v.arms()
	v.skeletonChain()
	v.tip()
}

func newFourierView(c *dotCanvas, an spaceAnchor, s *fourierBio, sh *fourierShape) *fourierView {
	g := fourierFrame(c, an, sh)
	ox, oy := g.at(sh.dcRe, sh.dcIm)
	return &fourierView{c: c, s: s, sh: sh, g: g, ox: ox, oy: oy}
}

// drawFourierSpecks scatters a few faint motes over the whole canvas, dealt out per terminal
// cell so a resize never moves them.
func drawFourierSpecks(c *dotCanvas) {
	c.use(matFourierSpeck)
	for row := 0; row*4 < c.h; row++ {
		for col := 0; col*2 < c.w; col++ {
			n := col*7919 + row*104729
			if hash01(n, 8101) < 0.04 {
				c.set(col*2+int(hash01(n, 8102)*2), row*4+int(hash01(n, 8103)*4), inkFar)
			}
		}
	}
}

// chain works out the joints: each term's vector, scaled by its weight and the chain's growth,
// added to the last, largest first.
func (v *fourierView) chain() {
	s, sh := v.s, v.sh
	frac := wrapModF(s.phase, 1)
	gr := s.grow()
	x, y := v.ox, v.oy
	for r, t := range sh.terms {
		w := fourierWeight(s.n, r)
		if w <= 0 {
			break
		}
		a := 2 * math.Pi * wrapModF(float64(float64(t.k)*frac), 1)
		sn, cs := math.Sincos(a)
		f := float64(w*gr) * v.g.s
		dx := float64(t.re*cs) - float64(t.im*sn)
		dy := float64(t.re*sn) + float64(t.im*cs)
		x += float64(float64(dx*f) * fourierAspect)
		y += float64(dy * f)
		v.j = append(v.j, fourierJoint{x: x, y: y, rad: float64(t.amp * f), k: t.k})
	}
}

// centre is the centre of the r-th circle: the joint before it.
func (v *fourierView) centre(r int) (float64, float64) {
	if r == 0 {
		return v.ox, v.oy
	}
	return v.j[r-1].x, v.j[r-1].y
}

// ellipse draws the circle of radius rad dots round (cx, cy), every dot of it kept if keep
// says so (nil: all).
func (v *fourierView) ellipse(cx, cy, rad float64, ink uint8, keep func(i int) bool) {
	n := int(math.Ceil(2 * math.Pi * rad * fourierAspect * 1.15))
	for i := 0; i < n; i++ {
		if keep != nil && !keep(i) {
			continue
		}
		sn, cs := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		v.c.set(roundInt(cx+float64(float64(cs*rad)*fourierAspect)), roundInt(cy+float64(sn*rad)), ink)
	}
}

// circles draws the larger, slower epicycles: thin and faint, each in its own gentle tint.
// The fast small ones would only flicker; they stay inside the pen.
func (v *fourierView) circles() {
	tints := [4]pixelMat{matFourierCircA, matFourierCircB, matFourierCircC, matFourierCircD}
	turn := fourierRate * v.s.speed // loops per tick
	drawn := 0
	for r, jt := range v.j {
		if drawn >= fourierMaxRings {
			break
		}
		if jt.rad < fourierMinRing || float64(float64(absInt(jt.k))*turn) > 0.125 {
			continue
		}
		cx, cy := v.centre(r)
		ink := inkFar
		if r < 3 {
			ink = inkMid
		}
		v.c.use(tints[r%4])
		v.ellipse(cx, cy, jt.rad, ink, nil)
		drawn++
	}
}

// trailLevel colours the trail by its age in loops: white-hot at the pen, gold, then the
// older amber of a loop ago. While the chain folds away (fold 0 → 1) the gold dims to amber
// dash by dash.
func fourierTrailLevel(age float64, i int, fold float64) (pixelMat, uint8) {
	switch {
	case fold > 0 && hash01(i/6, 8161) < fold:
		return matFourierOld, inkNear
	case age < fourierHot:
		return matFourierHot, inkLight
	case age < fourierFresh:
		return matFourierInk, inkHero
	}
	return matFourierOld, inkNear
}

// trail draws what the pen has drawn: the partial sum with the terms in use, over the part
// of the loop it has passed (the whole loop once it has gone round).
func (v *fourierView) trail() {
	s := v.s
	if s.phase <= 0 {
		return
	}
	v.sh.fourierCurve(s.n, -1, s.re, s.im)
	done := s.phase >= 1
	fold := float64(s.retract) / fourierRetract
	last := fourierM
	if !done {
		last = int(s.phase * fourierM)
	}
	px, py := v.g.at(s.re[0]+v.sh.dcRe, s.im[0]+v.sh.dcIm)
	for i := 1; i <= last; i++ {
		j := i % fourierM
		x, y := v.g.at(s.re[j]+v.sh.dcRe, s.im[j]+v.sh.dcIm)
		age := s.phase - float64(i)/fourierM
		if done {
			age = wrapModF(age, 1)
		}
		mat, ink := fourierTrailLevel(age, i, fold)
		v.c.use(mat)
		v.c.lineF(px, py, x, y, ink)
		px, py = x, y
	}
	if !done && len(v.j) > 0 { // on to the pen
		tip := v.j[len(v.j)-1]
		v.c.use(matFourierHot)
		v.c.lineF(px, py, tip.x, tip.y, inkLight)
	}
}

// faded is the last drawing dissolving, dash by dash: amber dimming to ember, then gone.
func (v *fourierView) faded(n, fade float64) {
	s := v.s
	v.sh.fourierCurve(n, -1, s.re, s.im)
	px, py := v.g.at(s.re[0]+v.sh.dcRe, s.im[0]+v.sh.dcIm)
	for i := 1; i <= fourierM; i++ {
		j := i % fourierM
		x, y := v.g.at(s.re[j]+v.sh.dcRe, s.im[j]+v.sh.dcIm)
		switch dash := i / 6; {
		case hash01(dash, 8111) >= 2*fade: // gone
		case hash01(dash, 8112) < 2*fade-1: // still amber
			v.c.use(matFourierOld)
			v.c.lineF(px, py, x, y, inkNear)
		default:
			v.c.use(matFourierFaint)
			v.c.lineF(px, py, x, y, inkMid)
		}
		px, py = x, y
	}
}

// arms draws the vectors tip to tail, bright thin lines, as long as they are more than a dot or
// two long; the many tiny ones after them merge into the pen.
func (v *fourierView) arms() {
	if len(v.j) == 0 {
		return
	}
	v.c.use(matFourierArm)
	px, py := v.ox, v.oy
	for _, jt := range v.j {
		if jt.rad < fourierMinArm {
			break
		}
		v.c.lineF(px, py, jt.x, jt.y, inkNear)
		px, py = jt.x, jt.y
	}
	tip := v.j[len(v.j)-1]
	v.c.lineF(px, py, tip.x, tip.y, inkNear)
	v.c.set(roundInt(v.ox), roundInt(v.oy), inkNear)
}

// tip is the pen: a white-hot point with a soft glow.
func (v *fourierView) tip() {
	if len(v.j) == 0 {
		return
	}
	t := v.j[len(v.j)-1]
	v.c.use(matFourierHot)
	for k := 0; k < 14; k++ {
		sn, cs := math.Sincos(2 * math.Pi * float64(k) / 14)
		if hash01(k, 8121) < 0.6 {
			v.c.set(roundInt(t.x+float64(cs*2.6*fourierAspect)), roundInt(t.y+float64(sn*2.6)), inkNear)
		}
	}
	v.c.use(matFourierTip)
	for _, o := range [4][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		v.c.set(roundInt(t.x-0.5)+o[0], roundInt(t.y-0.5)+o[1], inkLight)
	}
}

// skeletonCircles lights the few largest circles, the skeleton of the drawing, in a cool
// tint, each dissolving in and out dot by dot.
func (v *fourierView) skeletonCircles() {
	if v.enc <= 0 {
		return
	}
	v.c.use(matFourierSkel)
	for r := 0; r < min(fourierSkeleton, len(v.j)); r++ {
		jt := v.j[r]
		if jt.rad < 2.5 {
			continue
		}
		cx, cy := v.centre(r)
		v.ellipse(cx, cy, jt.rad, inkMid, func(i int) bool { return hash01(i+r*977, 8141) < v.enc })
	}
}

// skeletonCurve is Enter's ghost: the rough shape the few largest circles alone draw — the
// path of the joint after them, a second pen. The whole loop shows faintly, in dashes; the
// stretch it has just drawn, brighter, follows the skeleton's pen.
func (v *fourierView) skeletonCurve() {
	if v.enc <= 0 {
		return
	}
	s := v.s
	v.sh.fourierCurve(fourierSkeleton, -1, s.sre, s.sim)
	v.c.use(matFourierSkel)
	frac := wrapModF(s.phase, 1)
	px, py := v.g.at(s.sre[0]+v.sh.dcRe, s.sim[0]+v.sh.dcIm)
	for i := 1; i <= fourierM; i++ {
		j := i % fourierM
		x, y := v.g.at(s.sre[j]+v.sh.dcRe, s.sim[j]+v.sh.dcIm)
		age := wrapModF(frac-float64(i)/fourierM, 1)
		switch {
		case age < fourierSkelTail*v.enc:
			v.c.lineF(px, py, x, y, inkNear)
		case (i/5)%2 == 0 && hash01(i/10, 8131) < v.enc:
			v.c.lineF(px, py, x, y, inkFar)
		}
		px, py = x, y
	}
}

// skeletonChain lights the arms of the few largest terms and the joint where they end: the
// skeleton's pen, riding its ghost.
func (v *fourierView) skeletonChain() {
	if v.enc <= 0 || len(v.j) == 0 {
		return
	}
	k := min(fourierSkeleton, len(v.j))
	v.c.use(matFourierSkel)
	px, py := v.ox, v.oy
	for r := 0; r < k; r++ {
		jt := v.j[r]
		if v.enc > 0.3 {
			v.c.lineF(px, py, jt.x, jt.y, inkNear)
		}
		px, py = jt.x, jt.y
	}
	if v.enc > 0.15 {
		for _, o := range [4][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
			v.c.set(roundInt(px-0.5)+o[0], roundInt(py-0.5)+o[1], inkLight)
		}
	}
}
