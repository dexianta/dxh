package pixel

import "math"

// The Saturn V stack and the pieces it sheds.

// The stack's parts, in metres from the base of the first stage (Saturn V: S-IC 42 m, S-II
// 24.9 m, S-IVB 17.9 m and 6.6 m across, the Apollo spacecraft and its escape tower on top).
const (
	rkSIC   = 42.0  // top of the S-IC
	rkRing  = 45.5  // top of the S-II's aft interstage (the ring that drops at 3:12)
	rkSII   = 67.0  // top of the S-II; the taper to the S-IVB runs to 72
	rkTaper = 72.0  // base of the S-IVB
	rkIU    = 85.8  // the instrument unit
	rkSLA   = 86.8  // the spacecraft adapter, tapering up to the service module
	rkSM    = 95.3  // the service module
	rkCM    = 97.5  // the command module's cone under its boost cover
	rkLES   = 100.6 // the launch escape tower, to the tip
	rkBell2 = 42.8  // the J-2 bells hang below the S-II, inside the ring
	rkBell3 = 70.0  // the S-IVB's J-2 bell hangs inside the taper
	rkR1    = 5.05  // the first and second stages' radius (m)
	rkR3    = 3.3   // the S-IVB's
	rkRC    = 1.95  // the service module's
)

// halfWidth is the stack's radius (m) at m metres; thin parts are kept at least about a dot
// and a half across (minR), so they don't crawl as the stack turns.
func rkHalfWidth(m, minR float64) float64 {
	r := 0.0
	switch {
	case m < 3.5:
		r = rkR1 + 1.2 // the fins and engine fairings
	case m < rkSII:
		r = rkR1
	case m < rkTaper:
		r = lerpF(rkR1, rkR3, (m-rkSII)/(rkTaper-rkSII))
	case m < rkSLA:
		r = rkR3
	case m < rkSM:
		r = lerpF(rkR3, rkRC, (m-rkSLA)/(rkSM-rkSLA))
	case m < rkCM:
		r = rkRC
	case m < rkLES:
		r = lerpF(rkRC, 0.4, (m-rkCM)/(rkLES-rkCM))
	default:
		r = 0.6
	}
	return math.Max(r, minR)
}

// rkPart is what the stack is made of at m metres up its axis and u metres across, within the
// piece [lo, hi) (ok false: nothing there). upright allows the one-dot seams between stages,
// which would crawl on a turning stack.
func rkPart(m, u, lo, hi, minR float64, upright bool, dot float64) (pixelMat, bool) {
	if m < lo || m >= hi || m < 0 {
		return 0, false
	}
	au := math.Abs(u)
	switch {
	case m < 1.4: // the S-IC's five F-1 bells
		if au < rkR1 && wrapModF(u+100, 4.1) < 2.6 {
			return matRocketMetal, true
		}
		return 0, false
	case m < rkRing && lo >= rkBell2: // the S-II's J-2 bells, once the ring has gone
		if math.Abs(au-3.4) < math.Max(0.9, minR) || au < math.Max(0.9, minR) {
			return matRocketMetal, true
		}
		return 0, false
	case m < rkTaper && lo >= rkBell3: // the S-IVB's one J-2, once the S-II has gone
		if au < math.Max(1.0, minR) {
			return matRocketMetal, true
		}
		return 0, false
	}
	if au > rkHalfWidth(m, minR) {
		return 0, false
	}
	if upright {
		for _, s := range [...]float64{rkSIC, rkRing, rkSII} {
			if m >= s && m < s+dot {
				return 0, false
			}
		}
	}
	switch {
	case m < 3.5 && au > rkR1:
		return matRocketBlack, true // a fin
	case (m >= 1.5 && m < 17) || (m >= 37.5 && m < rkSIC): // the S-IC's black panels, low down and at the top
		if u > 1.7 {
			return matRocketBlack, true
		}
	case m >= 19 && m < 25.5: // the intertank's checker, the other way round
		if u < -1.7 {
			return matRocketBlack, true
		}
	case m >= rkTaper && m < rkTaper+3.5: // the S-IVB's aft skirt
		if u > 0.6 {
			return matRocketBlack, true
		}
	case m >= rkIU && m < rkSLA:
		return matRocketMetal, true
	case m >= rkLES && m < 104.5: // the escape tower's lattice
		return matRocketMetal, true
	case m >= 109.4:
		return matRocketBlack, true // the escape tower's nose
	}
	return matRocketWhite, true
}

// drawPiece draws the part of the stack between lo and hi metres placed by cam. Each cell takes
// its material from its centre (so it has one colour however the stack turns), while each dot
// decides only whether it's lit.
func (v rocketView) drawPiece(c *dotCanvas, cam rkCam, lo, hi float64, ink uint8) {
	upright := math.Abs(cam.sa) < 0.02
	minR := 0.75 / cam.s
	dot := 1 / cam.s
	// The piece's screen bounding box.
	x0, y0 := cam.at(lo, 0)
	x1, y1 := cam.at(hi, 0)
	pad := float64((rkR1+1.5)*cam.s) + 2
	bx0, bx1 := math.Min(x0, x1)-pad, math.Max(x0, x1)+pad
	by0, by1 := math.Max(math.Min(y0, y1)-pad, v.top-1), math.Min(math.Max(y0, y1)+pad, v.bottom)
	for cy := int(math.Floor(by0/4)) * 4; cy <= int(by1); cy += 4 {
		for cx := int(math.Floor(bx0/2)) * 2; cx <= int(bx1); cx += 2 {
			cm, cu := cam.local(float64(cx)+1, float64(cy)+2)
			cellMat, cellOK := rkPart(cm, cu, lo, hi, minR, upright, dot)
			for dy := 0; dy < 4; dy++ {
				for dx := 0; dx < 2; dx++ {
					x, y := cx+dx, cy+dy
					m, u := cam.local(float64(x)+0.5, float64(y)+0.5)
					mat, ok := rkPart(m, u, lo, hi, minR, upright, dot)
					if !ok {
						continue
					}
					if cellOK {
						mat = cellMat
					}
					c.use(mat)
					rkSet(c, x, y, ink)
				}
			}
		}
	}
}

// fallen is the camera for a piece let go at tr: it drops back along the flight path behind
// the stack (or, with a negative accel, flies off ahead: the escape tower), receding and
// tumbling.
func (v rocketView) fallen(lo, hi, tr, accel, push, spin, recede, dir float64) rkCam {
	u := v.t - tr
	k := v.cam
	mid := (lo + hi) / 2
	px, py := k.at(mid, 0)
	sc := k.s / 0.6 // the motions are tuned at 0.6 dots a metre
	drop := float64(float64(accel*u*u)+float64(push*u)) * sc
	px -= float64(drop * k.sa) // back along the axis
	py += float64(drop * k.ca)
	ang := dir * float64(spin*float64(u+float64(0.3*u*u)))
	sa, ca := mbSinCos(rocketPitch(v.t) + ang)
	return rkCam{s: k.s / (1 + float64(recede*u)), sa: sa, ca: ca, px: px, py: py, pm: mid}
}

// drawStack draws the vehicle, and the stages, ring and tower it sheds, with the flashes and
// small rockets that go with each separation.
func (v rocketView) drawStack(c *dotCanvas, dir float64) {
	t := v.t
	fallInk := func(u float64) uint8 {
		switch {
		case u < 3:
			return inkHero
		case u < 9:
			return inkNear
		}
		return inkMid
	}
	// The vehicle, top down, so the lower stages' skirts cover the bells hidden inside them.
	v.drawPiece(c, v.cam, rkBell3, v.hi, inkHero)
	switch {
	case t < rocketSep2:
		v.drawPiece(c, v.cam, rkBell2, rkTaper, inkHero)
	case t < rocketSep2+25:
		v.drawPiece(c, v.fallen(rkBell2, rkTaper, rocketSep2, 1.0, 1.5, 0.02, 0.04, -dir), rkBell2, rkTaper, fallInk(t-rocketSep2))
	}
	switch {
	case t < rocketSkirt:
		v.drawPiece(c, v.cam, rkSIC, rkRing, inkHero)
	case t < rocketSkirt+20:
		v.drawPiece(c, v.fallen(rkSIC, rkRing, rocketSkirt, 1.5, 1.5, 0.05, 0.06, dir), rkSIC, rkRing, fallInk(t-rocketSkirt))
	}
	switch {
	case t < rocketSep1:
		v.drawPiece(c, v.cam, 0, rkSIC, inkHero)
	case t < rocketSep1+25:
		p := v.fallen(0, rkSIC, rocketSep1, 1.2, 2, 0.025, 0.05, dir)
		v.drawPiece(c, p, 0, rkSIC, fallInk(t-rocketSep1))
		if u := t - rocketSep1; u < 0.8 { // its retrorockets fire as it lets go
			c.use(matRocketCore)
			for _, side := range []float64{-1, 1} {
				x0, y0 := p.at(3, float64(side*(rkR1+0.8)))
				x1, y1 := p.at(float64(3+float64(30*(1-u))), float64(side*(rkR1+3.5)))
				rkLine(c, x0, y0, x1, y1, inkNear)
			}
		}
	}
	if t >= rocketLET && t < rocketLET+12 {
		u := t - rocketLET
		p := v.fallen(rkLES, rocketHeight+1, rocketLET, -3.5, -5, 0.06, 0.02, dir)
		side := float64(float64(1.6*u*u) * p.s / 0.6)
		p.px += float64(side * v.cam.ca)
		p.py += float64(side * v.cam.sa)
		v.drawPiece(c, p, rkLES, rocketHeight+1, fallInk(u))
		if u < 1.5 { // its jettison motor's flame
			c.use(matRocketYellow)
			for _, s := range []float64{-1, 1} {
				x0, y0 := p.at(104, s)
				x1, y1 := p.at(100, s*3)
				rkLine(c, x0, y0, x1, y1, inkNear)
			}
		}
	}

	// Staging's flash: a bright ring seen edge-on at the separation plane, racing outward and
	// gone within a second.
	for _, sep := range []struct{ at, m, size float64 }{{rocketSep1, rkSIC, 1}, {rocketSep2, rkTaper, 0.6}} {
		u := t - sep.at
		if u < 0 || u > 1.1 {
			continue
		}
		half := rkR1 + float64(float64(rocketHeight*0.55*sep.size)*math.Sqrt(u/1.1))
		ink := inkLight
		if u > 0.6 {
			ink = inkNear
		}
		c.use(matFlash)
		x0, y0 := v.cam.at(sep.m, -half)
		x1, y1 := v.cam.at(sep.m, half)
		rkLine(c, x0, y0, x1, y1, ink)
		if u < 0.35 {
			for _, off := range []float64{-0.8, 0.8} {
				x0, y0 := v.cam.at(sep.m+off, -half*0.6)
				x1, y1 := v.cam.at(sep.m+off, half*0.6)
				rkLine(c, x0, y0, x1, y1, ink)
			}
		}
	}
	// Ullage motors settle the propellant before the J-2s light.
	for _, ul := range []struct{ from, to, m float64 }{{rocketSep1, rocketIgn2 + 1.5, rkRing - 1}, {rocketSep2, rocketIgn3 + 1, rkTaper + 2}} {
		if t < ul.from || t >= ul.to {
			continue
		}
		c.use(matRocketYellow)
		for _, side := range []float64{-1, 1} {
			r := rkHalfWidth(ul.m, 0) + 0.5
			x0, y0 := v.cam.at(ul.m, side*r)
			x1, y1 := v.cam.at(ul.m-7, side*(r+2))
			rkLine(c, x0, y0, x1, y1, inkNear)
		}
	}
}
