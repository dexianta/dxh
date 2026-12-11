package pixel

import (
	"fmt"
	"math"
)

// /pixel rocket — a Saturn V climbs to orbit, in a tracking shot that keeps it in the open
// space while the world falls away: the pad, the tower and the clouds drop below, the sky
// thins to black and fills with stars, and late in the climb Earth's limb rises with its thin
// blue band of air. The ascent follows Apollo 11's flight record at real pace: liftoff, max-Q,
// staging at 2:41 (the spent S-IC tumbles away, five J-2s light with their faint blue flame),
// the interstage ring and the escape tower, S-II cutoff at 9:08, and the S-IVB into orbit at
// 11:49; a few minutes' coast, then a new launch. Typing runs the clock faster and swells the
// plume a little. Enter flares the engines: the shock diamonds flash and the core burns white,
// settling back in about 2 s.
//
// Like rain, it's a pure function of the clock: the mission time places every part.

// The timeline (seconds from range zero), from Apollo 11's flight record (NASA SP-4029: the
// Apollo 11 timeline and ascent tables).
const (
	rocketIgnite  = -8.9   // S-IC engine start command
	rocketThrust  = -1.6   // all five F-1s at full thrust; the holddown arms let go at range zero
	rocketMach1   = 66.3   // Mach 1
	rocketMaxQ    = 83.0   // maximum dynamic pressure
	rocketCECO1   = 135.2  // S-IC centre engine cutoff
	rocketOECO1   = 161.63 // S-IC outboard engine cutoff
	rocketSep1    = 162.3  // S-IC/S-II separation
	rocketStart2  = 163.04 // S-II engine start command
	rocketIgn2    = 164.0  // S-II ignition
	rocketSkirt   = 192.3  // S-II aft interstage jettisoned
	rocketLET     = 197.9  // launch escape tower jettisoned
	rocketCECO2   = 460.62 // S-II centre engine cutoff
	rocketOECO2   = 548.22 // S-II outboard engine cutoff
	rocketSep2    = 549.0  // S-II/S-IVB separation
	rocketIgn3    = 552.2  // S-IVB first burn ignition
	rocketCut3    = 699.33 // S-IVB first burn cutoff
	rocketOrbit   = 709.33 // Earth orbit insertion
	rocketOrbitKm = 191.1  // insertion altitude (103.2 n mi)
)

const (
	rocketIdleRate   = 3.0   // mission seconds per unit of drift (0.04 a 120 ms tick: real time)
	rocketTypeRate   = 0.3   // mission seconds per dot typed (a fast typist runs it ~5x faster)
	rocketLoop       = 900.0 // seconds a launch takes, pad to the end of its coast (classic)
	rocketPad        = 10.0  // seconds on the pad before range zero
	rocketCoastSwing = 40.0  // a varied pair of launches trades up to this much coast (s)
	rocketHeight     = 110.6 // metres, base to the escape tower's tip
	rocketSalt       = 0x5A7E50
)

// rocketTime is where the clock is: which launch, the mission time and that launch's coast.
type rocketTime struct {
	loop  int
	t     float64 // seconds from range zero (negative on the pad)
	coast float64 // seconds of coasting after orbit insertion
}

// rocketClock turns drift and distance typed into mission time. Launches come in pairs of
// fixed total length, so a varied coast is one launch's gain and the next one's loss, and the
// launch is found without counting them.
func rocketClock(st ambientState) rocketTime {
	c := float64(st.drift*rocketIdleRate) + float64(st.pos*rocketTypeRate)
	const pair = 2 * rocketLoop
	k := math.Floor(c / pair)
	u := wrapModF(c, pair)
	d := 0.0
	if st.seed != 0 {
		d = float64(rocketCoastSwing * st.vary(rocketSalt+1, int(k)))
	}
	first := rocketLoop + d
	n := 2 * int(k)
	if u >= first {
		n++
		u -= first
		first = rocketLoop - d
	}
	return rocketTime{loop: n, t: u - rocketPad, coast: first - rocketPad - rocketOrbit}
}

// rocketAltKm is the altitude (km) at mission time t: a power law through Mach 1 and max-Q,
// then straight lines through the flight record's points (3:00 and 3:52 are the launch
// commentary's figures; 5:06 and 7:09 are commentary at approximate times).
func rocketAltKm(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t <= rocketMaxQ {
		return 2.82e-4 * math.Pow(t, 2.44)
	}
	pts := [...][2]float64{
		{rocketMaxQ, 13.57}, {rocketCECO1, 44.0}, {rocketOECO1, 66.1}, {180, 79.6}, {232, 114.8},
		{306, 151.9}, {429, 176.0}, {rocketCECO2, 180.2}, {rocketOECO2, 187.3}, {rocketCut3, rocketOrbitKm},
	}
	for i := 1; i < len(pts); i++ {
		if t <= pts[i][0] {
			a, b := pts[i-1], pts[i]
			f := (t - a[0]) / (b[0] - a[0])
			return a[1] + float64((b[1]-a[1])*f)
		}
	}
	return rocketOrbitKm
}

// rocketPhase names what's happening, for the readout.
func rocketPhase(t float64) string {
	switch {
	case t < rocketIgnite:
		return "on the pad"
	case t < 0:
		return "ignition"
	case t < 13.2:
		return "liftoff"
	case t >= rocketMach1 && t < 76:
		return "Mach 1"
	case t >= 78 && t < 90:
		return "max-Q"
	case t < rocketOECO1:
		return "S-IC"
	case t < 175:
		return "staging"
	case t < rocketSkirt:
		return "S-II"
	case t < rocketLET:
		return "skirt sep"
	case t < 206:
		return "tower off"
	case t < rocketOECO2:
		return "S-II"
	case t < 560:
		return "staging"
	case t < rocketCut3:
		return "S-IVB"
	case t < rocketOrbit:
		return "cutoff"
	}
	return "orbit"
}

func rocketReadout(st ambientState) string {
	t := rocketClock(st).t
	if t >= rocketOrbit {
		return fmt.Sprintf("in orbit · %.0f km", rocketOrbitKm)
	}
	sign, a := "+", t
	if t < 0 {
		sign, a = "−", -t
	}
	s := int(a)
	stamp := fmt.Sprintf("T%s%02d:%02d", sign, s/60, s%60)
	alt := rocketAltKm(t)
	if alt < 1 {
		return stamp + " · " + rocketPhase(t)
	}
	return fmt.Sprintf("%s · %s · %.0f km", stamp, rocketPhase(t), alt)
}

// rocketView is the scene's layout on the canvas, in dots.
type rocketView struct {
	w, top, bottom, h float64
	s                 float64 // dots per metre of rocket
	W                 int     // the first stage's width (even: whole cells)
	x0                int     // its left edge (even: on the cell grid)
	cx                float64 // the stack's axis
	yb                float64 // the base of the stack on the pad (a cell boundary)
	split             float64 // the roll pattern's black panels start this far off the axis
	loop              int     // which launch
	tod               int     // time of day: 0 morning (classic), 1 midday, 2 dusk, 3 night
	salt              uint32  // this launch's own hash salt
}

func rocketLayout(c *dotCanvas, an spaceAnchor, st ambientState, rt rocketTime) rocketView {
	v := rocketView{w: float64(c.w), top: an.chatTop, bottom: math.Min(an.chatBottom, float64(c.h)), loop: rt.loop}
	v.h = v.bottom - v.top
	hr := clampF(float64(v.h*0.42), 34, 130)
	v.s = hr / rocketHeight
	v.W = 2 * max(2, roundInt(float64(hr*10.1/rocketHeight)/2))
	v.x0 = 2 * int(math.Floor((an.cx-float64(v.W)/2)/2))
	v.cx = float64(v.x0) + float64(v.W)/2
	v.yb = 4 * math.Round((v.top+float64(v.h*0.58))/4)
	v.split = float64(2*((v.W+3)/4)) - float64(v.W)/2
	v.tod = st.pick(rocketSalt+2, rt.loop, 4)
	v.salt = rocketSalt + 3
	if st.seed != 0 {
		v.salt = st.mix(rocketSalt + 3 + uint32(rt.loop)*7919)
	}
	return v
}

// rkSet lights a dot unless something brighter is already there (a tie: the later wins).
func rkSet(c *dotCanvas, x, y int, ink uint8) {
	if ink >= c.at(x, y) {
		c.set(x, y, ink)
	}
}

// rkLine is a line drawn with rkSet.
func rkLine(c *dotCanvas, x0, y0, x1, y1 float64, ink uint8) {
	ax, ay, bx, by := roundInt(x0), roundInt(y0), roundInt(x1), roundInt(y1)
	dx, dy := absInt(bx-ax), -absInt(by-ay)
	sx, sy := 1, 1
	if ax > bx {
		sx = -1
	}
	if ay > by {
		sy = -1
	}
	err := dx + dy
	for {
		rkSet(c, ax, ay, ink)
		if ax == bx && ay == by {
			return
		}
		e2 := 2 * err
		if e2 >= dy {
			err += dy
			ax += sx
		}
		if e2 <= dx {
			err += dx
			ay += sy
		}
	}
}

// --- the stack ---------------------------------------------------------------------------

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
)

// snap4 rounds a height in dots to a cell row, so the roll pattern's bands fill whole cells.
func snap4(d float64) float64 { return 4 * math.Round(d/4) }

// halfWidth is the stack's half-width (dots) at m metres.
func (v rocketView) halfWidth(m float64) float64 {
	W := float64(v.W)
	wv, wc := float64(W*0.653), float64(W*0.386)
	switch {
	case m < 3.5:
		return W/2 + 1 // the fins and engine fairings
	case m < rkSII:
		return W / 2
	case m < rkTaper:
		return W/2 + float64((wv/2-W/2)*(m-rkSII)/(rkTaper-rkSII))
	case m < rkSLA:
		return wv / 2
	case m < rkSM:
		return wv/2 + float64((wc/2-wv/2)*(m-rkSLA)/(rkSM-rkSLA))
	case m < rkCM:
		return wc / 2
	case m < rkLES:
		return math.Max(1, wc/2-float64((wc/2-0.5)*(m-rkCM)/(rkLES-rkCM)))
	}
	return 1
}

// partAt is what the stack is made of dd dots above its base and xo dots off its axis, within
// the piece [lo, hi) metres (ok false: nothing there).
func (v rocketView) partAt(dd, xo, lo, hi float64) (pixelMat, bool) {
	m := dd / v.s
	if m < lo || m >= hi || dd < 0 {
		return 0, false
	}
	ax := math.Abs(xo)
	switch {
	case dd < 1.2: // the S-IC's five F-1 bells in a row
		if ax < float64(v.W)/2 && wrapMod(int(math.Floor(xo+100)), 2) == 0 {
			return matRocketMetal, true
		}
		return 0, false
	case m < rkRing && lo >= rkBell2: // the S-II's J-2 bells, once the ring has gone
		third := float64(v.W) / 3
		if math.Abs(ax-third) < 0.6 || ax < 0.6 {
			return matRocketMetal, true
		}
		return 0, false
	case m < rkTaper && lo >= rkBell3: // the S-IVB's one J-2, once the S-II has gone
		if ax < 0.6 {
			return matRocketMetal, true
		}
		return 0, false
	}
	if ax > v.halfWidth(m) {
		return 0, false
	}
	seam := func(mm float64) bool { r := math.Round(mm * v.s); return dd >= r && dd < r+1 }
	if seam(rkSIC) || seam(rkRing) || seam(rkSII) {
		return 0, false
	}
	band := func(m0, m1 float64) bool { return dd >= snap4(m0*v.s) && dd < snap4(m1*v.s) }
	switch {
	case m < 3.5 && ax > float64(v.W)/2:
		return matRocketBlack, true // a fin
	case band(1.5, 17) || band(39.5, rkSIC): // the S-IC's black panels, low down and at the top
		if xo >= v.split {
			return matRocketBlack, true
		}
	case band(19, 25.5): // the intertank's checker, the other way round
		if xo < -v.split {
			return matRocketBlack, true
		}
	case band(rkTaper, rkTaper+3.5): // the S-IVB's aft skirt
		if xo >= v.split-1 {
			return matRocketBlack, true
		}
	case m >= rkIU && m < rkSLA:
		return matRocketMetal, true
	case m >= rkLES && m < 104.5: // the escape tower's lattice
		if wrapMod(int(dd), 2) == 0 || ax > 0.6 {
			return matRocketMetal, true
		}
		return 0, false
	case m >= 109.4:
		return matRocketBlack, true // the escape tower's nose
	}
	return matRocketWhite, true
}

// rkPiece is a piece of the stack placed on screen: standing where it is, or tumbling away
// (turned by ang, shrunk by k as it recedes) once it has let go.
type rkPiece struct {
	lo, hi  float64 // metres
	px, py  float64 // the screen point its pivot is at
	pivotDD float64 // the pivot's height in dots above the stack's base
	ang, k  float64
}

func (v rocketView) toScreen(p rkPiece, xo, dd float64) (float64, float64) {
	lx, ly := float64(xo*p.k), float64(-(dd-p.pivotDD)*p.k)
	ca, sa := math.Cos(p.ang), math.Sin(p.ang)
	return p.px + float64(lx*ca) - float64(ly*sa), p.py + float64(lx*sa) + float64(ly*ca)
}

func (v rocketView) drawPiece(c *dotCanvas, p rkPiece, ink uint8) {
	ca, sa := math.Cos(p.ang), math.Sin(p.ang)
	cy := p.py - float64((float64((p.lo+p.hi)/2*v.s)-p.pivotDD)*p.k)
	ext := float64((float64((p.hi-p.lo)*v.s)+float64(v.W))*p.k) + 2
	if p.ang == 0 && p.k == 1 {
		ext = float64((p.hi-p.lo)*v.s)/2 + float64(v.W)
	}
	for y := int(math.Floor(cy - ext)); y <= int(math.Ceil(cy+ext)); y++ {
		if float64(y) < v.top-1 || float64(y) > v.bottom {
			continue
		}
		for x := int(math.Floor(p.px - ext)); x <= int(math.Ceil(p.px+ext)); x++ {
			dx, dy := float64(x)+0.5-p.px, float64(y)+0.5-p.py
			lx := (float64(dx*ca) + float64(dy*sa)) / p.k
			ly := (float64(-dx*sa) + float64(dy*ca)) / p.k
			if m, ok := v.partAt(p.pivotDD-ly, lx, p.lo, p.hi); ok {
				c.use(m)
				rkSet(c, x, y, ink)
			}
		}
	}
}

// fallen places a piece let go at tr: it drops behind the climbing stack (or, with a negative
// accel, flies off ahead: the escape tower), receding and tumbling.
func (v rocketView) fallen(lo, hi, tr, t, accel, push, spin, recede, dir float64) rkPiece {
	u := t - tr
	sc := v.s / 0.6 // the motions are tuned at 0.6 dots a metre
	mid := float64((lo + hi) / 2 * v.s)
	drop := float64(float64(accel*u*u)+float64(push*u)) * sc
	p := rkPiece{lo: lo, hi: hi, pivotDD: mid, px: v.cx, py: v.yb - mid + drop, k: 1 / (1 + float64(recede*u))}
	p.ang = dir * float64(spin*float64(u+float64(0.3*u*u)))
	return p
}

// --- the plume ---------------------------------------------------------------------------

// rkPlume is one engine cluster's flame: where it leaves the engines and how it's burning.
type rkPlume struct {
	y0     float64 // the engines' exit plane (screen y)
	thrust float64 // 0..1
	ex     float64 // how far the thin air lets it spread (0 at sea level, 1 near vacuum)
	te     float64 // typing's swell
	flare  float64 // Enter (0..1)
	clip   float64 // nothing below this (the launch platform's deck, on the pad)
	knot   float64 // Enter's brightest knot along the flame, as a share of its length
	centre bool    // the centre engine is burning
	out    float64 // 0..1: how far the flame has gone out after cutoff (it fades and falls away)
}

// drawKerosene draws the F-1s' flame: bright orange-yellow, with shock diamonds and a dark,
// fuel-rich sheath just below the nozzles at sea level, swelling into a wide, soft plume ball
// as the air thins.
func (v rocketView) drawKerosene(c *dotCanvas, an spaceAnchor, p rkPlume) {
	if p.thrust <= 0 {
		return
	}
	if p.flare > 0 { // Enter only adds light: the flame as it is, then the flare over it
		calm := p
		calm.flare = 0
		v.drawKerosene(c, an, calm)
	}
	hr := float64(rocketHeight * v.s)
	half0 := float64(v.W) / 2
	L := hr * (0.95 + float64(0.6*p.ex)) * (1 + float64(0.15*p.te)) * (1 + float64(0.12*p.flare)) * p.thrust
	rb := math.Min(float64(hr*0.42), float64(an.r*0.8)) * p.ex
	qs := 1 - float64(0.72*p.ex) // the solid flame shrinks inside the ball
	qc := float64(0.42*(1-float64(0.45*p.ex))) + float64(0.08*p.te) + float64(0.12*p.flare)
	if !p.centre {
		qc *= 0.75
	}
	soot := (3 + float64(2*(1-p.ex))) * (1 - smoothstep(0.2, 0.5, p.ex))
	hwAt := func(d float64) float64 {
		f := d / L
		hc := half0 + 1.5 + float64(d*0.07)
		if f > 0.7 {
			hc *= 1 - float64((f-0.7)/0.3*0.75)
		}
		hb := float64(half0*(1-f)) + float64(rb*math.Sqrt(math.Max(0, math.Sin(math.Pi*math.Min(f, 1)))))
		return float64(hc*(1-p.ex)) + float64(hb*p.ex)
	}
	var prevL, prevR float64
	edge := false // the contour has started
	for d := 0.0; d < L; d++ {
		y := p.y0 + d
		if y >= p.clip || y >= v.bottom {
			break
		}
		f := d / L
		hw := hwAt(d)
		for x := int(math.Floor(v.cx - hw - 1)); x <= int(math.Ceil(v.cx+hw+1)); x++ {
			xo := float64(x) + 0.5 - v.cx
			q := math.Abs(xo) / hw
			if q > 1 || q > qs || (p.out > 0.6 && q > qc) {
				continue
			}
			switch {
			case p.out > 0.3: // going out: what's left glows dull red
				c.use(matRocketRed)
				rkSet(c, x, int(y), inkMid)
			case d < soot && q > qc*0.7:
				c.use(matRocketSoot)
				rkSet(c, x, int(y), inkMid)
			case q <= qc && f < 0.8:
				if p.flare > 0.35 {
					c.use(matRocketCore)
					rkSet(c, x, int(y), inkNear)
				} else {
					c.use(matRocketYellow)
					rkSet(c, x, int(y), inkNear)
				}
			case f > 0.72:
				c.use(matRocketRed)
				rkSet(c, x, int(y), inkMid)
			default:
				c.use(matRocketOrange)
				rkSet(c, x, int(y), inkMid)
			}
		}
		// The plume ball's soft edge: a thin glowing contour, and a fainter one inside it.
		if p.ex > 0.2 && hw > half0+1 && p.out == 0 {
			l, r := v.cx-hw, v.cx+hw
			ink := inkMid
			if p.flare > 0.35 {
				ink = inkNear
			}
			c.use(matRocketBall)
			if !edge {
				prevL, prevR, edge = l, r, true
			}
			rkLine(c, prevL, y-1, l, y, ink)
			rkLine(c, prevR-1, y-1, r-1, y, ink)
			if p.ex > 0.5 {
				c.use(matRocketBallDim)
				rkSet(c, roundInt(v.cx-float64(hw*0.78)), int(y), inkFar)
				rkSet(c, roundInt(v.cx+float64(hw*0.78))-1, int(y), inkFar)
			}
			prevL, prevR = l, r
		}
	}
	// Shock diamonds: a row of bright knots down the core, close-packed at sea level, drawn
	// out and gone as the air thins.
	sd := 1 - smoothstep(0.1, 0.4, p.ex)
	if sd <= 0 || p.out > 0 {
		return
	}
	sp := float64(v.W) * 1.3 * (1 + float64(1.5*p.ex))
	for k := 0; k < 4; k++ {
		dk := float64(float64(v.W)*0.9) + float64(float64(k)*sp)
		if dk > L*0.7 || p.y0+dk >= p.clip {
			break
		}
		a := sp * 0.36 * (1 + float64(0.3*p.flare))
		b := math.Min(float64(hwAt(dk)*qc), float64(v.W)*0.5) * (1 - float64(0.15*float64(k))) * (1 + float64(0.45*p.flare))
		ink, mat := inkNear, matRocketCore
		if sd > 0.5 && p.flare == 0 { // the flare's pass only adds near ink, so no cell drops its faint dots
			ink = inkLight
		}
		if p.flare > 0.35 {
			mat = matFlash
			if math.Abs(dk/L-p.knot) < 0.12 {
				b *= 1.3
			}
		}
		c.use(mat)
		yc := p.y0 + dk
		for yy := int(math.Ceil(yc - a)); yy <= int(math.Floor(yc+a)); yy++ {
			span := b * (1 - math.Abs(float64(yy)-yc)/a)
			for x := int(math.Floor(v.cx - span)); x < int(math.Ceil(v.cx+span)); x++ {
				if float64(yy) < p.clip {
					rkSet(c, x, yy, ink)
				}
			}
		}
	}
}

// drawHydrogen draws J-2 flames: hydrogen burns almost invisibly, so a faint pale blue streak
// from each engine and a barely-there envelope where the exhaust spreads into near vacuum.
func (v rocketView) drawHydrogen(c *dotCanvas, an spaceAnchor, p rkPlume, engines []float64, scale float64) {
	if p.thrust <= 0 {
		return
	}
	if p.flare > 0 {
		calm := p
		calm.flare = 0
		v.drawHydrogen(c, an, calm, engines, scale)
	}
	hr := float64(rocketHeight * v.s)
	L := hr * 0.3 * scale * (1 + float64(0.25*p.te)) * (1 + float64(0.6*p.flare)) * p.thrust
	for _, e := range engines {
		x := int(math.Floor(v.cx + e))
		for d := 0.0; d < L; d++ {
			y := p.y0 + d
			if y >= v.bottom {
				break
			}
			f := d / L
			ink, mat := inkMid, matRocketBlue
			switch {
			case p.flare > 0.3 && f < 0.5:
				ink, mat = inkNear, matRocketBlueHot
			case f > 0.4:
				if wrapMod(int(d), 2) == 1 {
					continue
				}
				ink, mat = inkFar, matRocketBlueDim
			}
			if p.flare > 0.05 && math.Abs(f-p.knot) < 0.08 {
				ink, mat = max(ink, inkNear), matRocketBlueHot
				if p.flare > 0.3 {
					ink = inkNear
				}
			}
			c.use(mat)
			rkSet(c, x, int(y), ink)
			if f < 0.25 && e != 0 {
				rkSet(c, x-1, int(y), ink)
			}
		}
	}
	// The envelope: two dotted curves flaring out below the engines and fading, nearly
	// transparent (open at the bottom, where the exhaust thins to nothing).
	rb := math.Min(float64(hr*0.3*scale), float64(an.r*0.7)) * (1 + float64(0.15*p.flare))
	le := hr * 0.7 * scale * p.thrust
	ink := inkFar
	if p.flare > 0.3 {
		ink = inkMid
	}
	c.use(matRocketBlueDim)
	for d := 1.0; d < le; d++ {
		y := p.y0 + d
		if y >= v.bottom {
			break
		}
		if wrapMod(int(d), 3) != 0 {
			continue
		}
		f := d / le
		if f > 0.55 && ink == inkFar && wrapMod(int(d), 6) != 0 {
			continue // thinning out
		}
		hw := float64(v.W)/2 + float64(rb*math.Sqrt(f))
		rkSet(c, roundInt(v.cx-hw), int(y), ink)
		rkSet(c, roundInt(v.cx+hw)-1, int(y), ink)
	}
}

// --- the world below ---------------------------------------------------------------------

// skyMat is the colour of the sky at altKm for this launch's time of day (false: black).
func (v rocketView) skyMat(altKm float64) (pixelMat, bool) {
	switch {
	case altKm < 9:
		switch v.tod {
		case 2:
			return matRocketSkyDusk, true
		case 3:
			return matRocketIndigoDim, true
		}
		return matRocketSkyBlue, true
	case altKm < 22:
		if v.tod == 3 {
			return matRocketIndigoDim, true
		}
		return matRocketIndigo, true
	case altKm < 36:
		return matRocketIndigoDim, true
	}
	return 0, false
}

func (v rocketView) cloudMat() pixelMat {
	switch v.tod {
	case 2:
		return matRocketCloudDusk
	case 3:
		return matRocketCloudNight
	}
	return matRocketCloud
}

// drawSky draws what tells the altitude: stars coming out as the air thins, thin wisps of sky
// at their own heights falling past, and the cloud deck.
func (v rocketView) drawSky(c *dotCanvas, st ambientState, altKm float64) {
	// Stars: by day they come out above ~30 km; at night a few show from the ground.
	fade := smoothstep(28, 75, altKm)
	if v.tod == 3 {
		fade = 0.3 + float64(0.7*fade)
	}
	if fade > 0 {
		n := int(v.w * v.h / 650)
		for i := 0; i < n; i++ {
			if hash01(i, v.salt+11) > fade {
				continue
			}
			x := int(hash01(i, v.salt+12) * v.w)
			y := int(v.top + float64(hash01(i, v.salt+13)*v.h))
			ink, mat := inkFar, matRocketStarDim
			if hash01(i, v.salt+14) < 0.25 {
				ink, mat = inkMid, matRocketStar
			}
			c.use(mat)
			rkSet(c, x, y, ink)
		}
	}
	// Wisps: thin streaks of sky, each at its own height, falling past at a fortieth of the
	// climb (far behind the rocket): blue low down, then indigo, then gone.
	per := 1000 * v.s / 40
	for k := 0; k < 14; k++ {
		a := 2.5 + float64(2.6*float64(k)) + float64(1.2*hash01(k, v.salt+21))
		mat, ok := v.skyMat(a)
		if !ok {
			continue
		}
		y := v.yb + float64((altKm-a)*per)
		if y < v.top || y >= v.bottom {
			continue
		}
		x := hash01(k, v.salt+22) * v.w
		length := 8 + float64(16*hash01(k, v.salt+23))
		c.use(mat)
		for xx := int(x - length/2); xx < int(x+length/2); xx++ {
			if math.Abs(float64(xx)-x) > length*0.3 && wrapMod(xx, 2) == 1 {
				continue // a tapered streak: solid in the middle, dotted at the ends
			}
			rkSet(c, xx, int(y), inkFar)
		}
	}
	// The cloud deck: a few cumulus tops at its own height, falling past a sixth as fast.
	deck := 2.0
	puffs := 4
	if st.seed != 0 {
		deck = 2.0 + float64(1.1*st.vary(rocketSalt+4, v.loop))
		puffs = 3 + st.pick(rocketSalt+5, v.loop, 4)
	}
	pc := 1000 * v.s / 6
	c.use(v.cloudMat())
	for j := 0; j < puffs; j++ {
		ca := deck + float64(0.25*hash01(j, v.salt+31))
		yBase := v.yb + float64((altKm-ca)*pc)
		bw := 14 + float64(18*hash01(j, v.salt+32))
		if yBase-bw*0.5 > v.bottom || yBase < v.top-2 {
			continue
		}
		xc := hash01(j, v.salt+33) * v.w
		if math.Abs(xc-v.cx) < bw*0.6 { // beside the rocket, not behind it
			xc += math.Copysign(bw*1.1, xc-v.cx+0.01)
		}
		v.drawPuff(c, xc, yBase, bw, j)
	}
}

// drawPuff outlines a cumulus top: three bumps over a dotted flat base.
func (v rocketView) drawPuff(c *dotCanvas, xc, yBase, bw float64, j int) {
	bumps := [3][2]float64{{-0.28, 0.24}, {0.02, 0.34}, {0.3, 0.2}}
	for b, bp := range bumps {
		r := bw * bp[1] * (0.9 + float64(0.2*hash01(j*3+b, v.salt+34)))
		bx := xc + float64(bw*bp[0])
		prevX, prevY := 0.0, 0.0
		for a := 0; a <= 16; a++ {
			th := math.Pi * float64(a) / 16
			x := bx - float64(r*math.Cos(th))
			y := yBase - float64(r*0.7*math.Sin(th))
			if a > 0 {
				rkLine(c, prevX, prevY, x, y, inkMid)
			}
			prevX, prevY = x, y
		}
	}
	for x := int(xc - bw*0.55); x < int(xc+bw*0.55); x += 2 {
		rkSet(c, x, int(yBase), inkFar)
	}
}

// drawPad draws the launch site while it's in view: the sea's horizon with a band of haze, the
// ground, the launch platform and its tower with the swing arms, and the flame and smoke out of
// the flame trench.
func (v rocketView) drawPad(c *dotCanvas, t, altKm, thrust, te, flare float64) {
	altM := altKm * 1000
	deck := v.yb + float64(altM*v.s)
	if deck-float64(130*v.s) > v.bottom {
		return
	}
	ground := deck + float64(12*v.s)
	// The horizon and the haze above it sink far more slowly than the pad.
	hz := deck - 3 + float64(altM*v.s/25)
	if mat, ok := v.skyMat(0); ok && hz < v.bottom {
		c.use(matRocketSea)
		for x := 0; x < int(v.w); x += 2 {
			rkSet(c, x, int(hz), inkFar)
		}
		c.use(mat)
		for x := 1; x < int(v.w); x += 4 {
			rkSet(c, x, int(hz-6), inkFar)
		}
	}
	// The ground, and the launch platform under the rocket on its pedestals.
	c.use(matRocketGround)
	for x := 0; x < int(v.w); x++ {
		rkSet(c, x, int(ground), inkMid)
	}
	ml0, ml1 := v.cx-float64(16*v.s), v.cx+float64(30*v.s)
	under := deck + float64(7*v.s)
	c.use(matRocketMetal)
	rkLine(c, ml0, deck, ml1, deck, inkNear)
	rkLine(c, ml0, under, ml1, under, inkMid)
	rkLine(c, ml0, deck, ml0, under, inkMid)
	rkLine(c, ml1, deck, ml1, under, inkMid)
	for _, px := range []float64{ml0 + 2, v.cx - float64(v.W), v.cx + float64(v.W), ml1 - 2} {
		rkLine(c, px, under, px, ground, inkMid)
	}
	// The launch umbilical tower: a lattice beside the rocket with its crane on top, and swing
	// arms that swing away at liftoff.
	tw := float64(2 * max(2, roundInt(float64(6*v.s))))
	tx := float64(v.x0+v.W) + float64(2*max(2, roundInt(float64(3*v.s))))
	top := deck - float64(112*v.s)
	c.use(matRocketTower)
	rkLine(c, tx, deck, tx, top, inkMid)
	rkLine(c, tx+tw-1, deck, tx+tw-1, top, inkMid)
	for y := deck; y > top+tw; y -= tw {
		rkLine(c, tx, y, tx+tw-1, y-tw, inkMid)
	}
	rkLine(c, tx-float64(10*v.s), top, tx+tw+1, top, inkMid) // the hammerhead crane
	if t < 6 {
		swing := 1 - smoothstep(0, 6, t)
		for _, m := range []float64{20, 41, 62, 80} {
			y := deck - float64(m*v.s)
			x1 := float64(v.x0+v.W) + float64((tx-float64(v.x0+v.W))*(1-swing))
			rkLine(c, tx-1, y, x1, y, inkMid)
		}
	}
	// The flame and smoke out of both ends of the flame trench, along the ground.
	if t < rocketIgnite {
		return
	}
	grow := smoothstep(rocketIgnite, rocketIgnite+14, t)
	reach := float64(v.w * 0.32)
	for _, side := range []float64{-1, 1} {
		ox := v.cx + float64(side*float64(14*v.s))
		for _, fl := range []float64{0, flare} { // the jet as it is, then Enter's flare over it
			jet := thrust * (1 - smoothstep(0.03, 0.15, altKm)) * (1 + float64(0.25*te)) * (1 + float64(0.35*fl))
			if jet <= 0 {
				continue
			}
			jl := float64(reach*0.55) * jet
			for d := 0.0; d < jl; d++ {
				f := d / jl
				hh := 1 + float64(2.5*math.Sin(math.Pi*math.Min(1, float64(f*1.3))))
				x := int(ox + float64(side*d))
				for yy := int(ground - hh); yy < int(ground); yy++ {
					ink, mat := inkMid, matRocketOrange
					switch {
					case f < 0.5 && float64(yy) > ground-float64(hh*0.6):
						ink, mat = inkNear, matRocketYellow
						if fl > 0.35 {
							ink, mat = inkNear, matRocketCore
						}
					case f > 0.75:
						mat = matRocketRed
					}
					c.use(mat)
					rkSet(c, x, yy, ink)
				}
			}
			if flare == 0 {
				break
			}
		}
		// Smoke and steam billow outward in a chain of puffs that grows from ignition.
		c.use(matRocketSmoke)
		for j := 0; j < 4; j++ {
			fj := float64(j) / 4
			if grow <= fj {
				break
			}
			g := math.Min(1, (grow-fj)*4)
			r := (6 + float64(float64(j)*3.5)) * v.s / 0.6 * g
			bx := ox + float64(side*float64(reach*float64(0.25+float64(0.22*float64(j))))*grow)
			prevX, prevY := 0.0, 0.0
			for a := 0; a <= 14; a++ {
				th := math.Pi * float64(a) / 14
				x := bx - float64(r*math.Cos(th))
				y := ground - float64(r*math.Sin(th)) - float64(float64(j)*1.5*g)
				if a > 0 {
					rkLine(c, prevX, prevY, x, y, inkMid)
				}
				prevX, prevY = x, y
			}
		}
	}
}

// drawLimb draws Earth's curved limb rising into the bottom of the frame late in the climb: a
// thin bright band of atmosphere above it and a fainter glow above that.
func (v rocketView) drawLimb(c *dotCanvas, altKm float64) {
	rise := smoothstep(95, 185, altKm)
	if rise <= 0 {
		return
	}
	yl := v.bottom + 6 - float64(rise*float64(float64(v.h*0.2)+6))
	R := v.w * 1.6
	xc := v.cx - float64(v.w*0.15)
	bands := []struct {
		off float64
		mat pixelMat
		ink uint8
	}{{0, matRocketEarth, inkMid}, {-2, matRocketAtmo, inkMid}, {-4, matRocketAtmoDim, inkFar}}
	if v.tod == 3 {
		bands[1].mat, bands[1].ink = matRocketAtmoDim, inkFar
	}
	for _, b := range bands {
		c.use(b.mat)
		prev := 0.0
		for x := 0; x < int(v.w); x++ {
			dx := float64(x) + 0.5 - xc
			y := yl + b.off + float64(dx*dx)/(2*R)
			if x > 0 {
				rkLine(c, float64(x-1), prev, float64(x), y, b.ink)
			}
			prev = y
		}
	}
}

// --- Enter -------------------------------------------------------------------------------

// rocketFlare is Enter's pulse: up within a tick, settling back over about 2 s (0 when none).
func rocketFlare(st ambientState) float64 {
	if st.event <= 0 {
		return 0
	}
	ec := st.eventClock()
	f := clampF(ec/0.8, 0, 1) * math.Exp(-math.Max(0, ec-0.8)/5) * (1 - smoothstep(13, 17.5, ec))
	if st.seed != 0 {
		f *= 1 + float64(0.12*st.vary(rocketSalt+6, st.eventKey()))
	}
	return math.Min(1, f)
}

// --- the scene ---------------------------------------------------------------------------

func drawRocketField(c *dotCanvas, an spaceAnchor, st ambientState) {
	rt := rocketClock(st)
	v := rocketLayout(c, an, st, rt)
	t := rt.t
	altKm := rocketAltKm(t)
	te := st.typedEnergy()
	flare := rocketFlare(st)
	knot := 0.3
	if st.seed != 0 && st.event > 0 {
		knot = 0.3 + float64(0.2*st.vary(rocketSalt+7, st.eventKey()))
	}
	dir := 1.0
	if st.chance(rocketSalt+8, rt.loop, 0.5) {
		dir = -1
	}

	v.drawSky(c, st, altKm)
	v.drawLimb(c, altKm)
	k1 := smoothstep(rocketIgnite, rocketThrust, t) * (1 - smoothstep(rocketOECO1, rocketOECO1+0.5, t))
	v.drawPad(c, t, altKm, k1, te, flare)

	// The F-1s' flame; on the pad it goes straight down into the trench, and after cutoff its
	// last glow falls away for a moment.
	deck := v.yb + float64(altKm*1000*v.s)
	ex := smoothstep(6, 62, altKm)
	if t < rocketOECO1+0.9 {
		k := smoothstep(rocketIgnite, rocketThrust, t)
		y0, out := v.yb, 0.0
		if t > rocketOECO1 {
			out = (t - rocketOECO1) / 0.9
			y0 += float64((t - rocketOECO1) * 30)
		}
		v.drawKerosene(c, an, rkPlume{y0: y0, thrust: k, ex: ex, te: te, flare: flare, clip: deck, knot: knot, centre: t < rocketCECO1, out: out})
	}
	// The J-2s: five under the S-II (the centre one stops at 7:40), then the S-IVB's one.
	third := float64(v.W) / 3
	k2 := smoothstep(rocketStart2, rocketIgn2+1, t) * (1 - smoothstep(rocketOECO2, rocketOECO2+0.4, t))
	if k2 > 0 {
		engines := []float64{-third, 0, third}
		if t >= rocketCECO2 {
			engines = []float64{-third, third}
		}
		v.drawHydrogen(c, an, rkPlume{y0: v.yb - math.Round(rkSIC*v.s), thrust: k2, ex: 1, te: te, flare: flare, knot: knot}, engines, 1)
	}
	k3 := smoothstep(rocketIgn3-0.2, rocketIgn3+1.2, t) * (1 - smoothstep(rocketCut3, rocketCut3+0.4, t))
	if k3 > 0 {
		v.drawHydrogen(c, an, rkPlume{y0: v.yb - math.Round(rkBell3*v.s), thrust: k3, ex: 1, te: te, flare: flare, knot: knot}, []float64{0}, 0.75)
	}

	// The stack, and the pieces it sheds.
	still := func(lo, hi float64) rkPiece { return rkPiece{lo: lo, hi: hi, px: v.cx, py: v.yb, k: 1} }
	fallInk := func(u float64) uint8 {
		switch {
		case u < 3:
			return inkHero
		case u < 9:
			return inkNear
		}
		return inkMid
	}
	top := rocketHeight + 1
	if t >= rocketLET {
		top = rkLES
	}
	v.drawPiece(c, still(rkBell3, top), inkHero)
	switch {
	case t < rocketSep2:
		v.drawPiece(c, still(rkBell2, rkTaper), inkHero)
	case t < rocketSep2+25:
		v.drawPiece(c, v.fallen(rkBell2, rkTaper, rocketSep2, t, 1.0, 1.5, 0.02, 0.04, -dir), fallInk(t-rocketSep2))
	}
	switch {
	case t < rocketSkirt:
		v.drawPiece(c, still(rkSIC, rkRing), inkHero)
	case t < rocketSkirt+20:
		v.drawPiece(c, v.fallen(rkSIC, rkRing, rocketSkirt, t, 1.5, 1.5, 0.05, 0.06, dir), fallInk(t-rocketSkirt))
	}
	switch {
	case t < rocketSep1:
		v.drawPiece(c, still(0, rkSIC), inkHero)
	case t < rocketSep1+25:
		p := v.fallen(0, rkSIC, rocketSep1, t, 1.2, 2, 0.025, 0.05, dir)
		v.drawPiece(c, p, fallInk(t-rocketSep1))
		if u := t - rocketSep1; u < 0.8 { // its retrorockets fire as it lets go
			c.use(matRocketCore)
			for _, side := range []float64{-1, 1} {
				x0, y0 := v.toScreen(p, float64(side*(float64(v.W)/2+0.5)), 3*v.s)
				x1, y1 := v.toScreen(p, float64(side*(float64(v.W)/2+2.5)), float64((3+float64(18*(1-u)))*v.s))
				rkLine(c, x0, y0, x1, y1, inkLight)
			}
		}
	}
	if t >= rocketLET && t < rocketLET+12 {
		u := t - rocketLET
		p := v.fallen(rkLES, rocketHeight+1, rocketLET, t, -3.5, -5, 0.06, 0.02, dir)
		p.px += float64(dir * float64(float64(1.6*u*u)*v.s/0.6))
		v.drawPiece(c, p, fallInk(u))
		if u < 1.5 { // its jettison motor's flame
			c.use(matRocketYellow)
			for _, side := range []float64{-1, 1} {
				x0, y0 := v.toScreen(p, side, 104*v.s)
				x1, y1 := v.toScreen(p, side*3, 100*v.s)
				rkLine(c, x0, y0, x1, y1, inkLight)
			}
		}
	}

	// Staging's flash: a bright ring seen edge-on at the separation plane, racing outward and
	// gone within a second; ullage motors settle the propellant before the J-2s light.
	for _, sep := range []struct{ at, m, size float64 }{{rocketSep1, rkSIC, 1}, {rocketSep2, rkTaper, 0.6}} {
		u := t - sep.at
		if u < 0 || u > 1.1 {
			continue
		}
		y := v.yb - math.Round(sep.m*v.s)
		half := float64(v.W)/2 + float64(float64(float64(rocketHeight*v.s)*0.55*sep.size)*math.Sqrt(u/1.1))
		ink := inkLight
		if u > 0.6 {
			ink = inkNear
		}
		c.use(matFlash)
		rkLine(c, v.cx-half, y, v.cx+half-1, y, ink)
		if u < 0.35 {
			rkLine(c, v.cx-float64(half*0.6), y-1, v.cx+float64(half*0.6)-1, y-1, ink)
			rkLine(c, v.cx-float64(half*0.6), y+1, v.cx+float64(half*0.6)-1, y+1, ink)
		}
	}
	for _, ul := range []struct{ from, to, m float64 }{{rocketSep1, rocketIgn2 + 1.5, rkRing - 1}, {rocketSep2, rocketIgn3 + 1, rkTaper + 2}} {
		if t < ul.from || t >= ul.to {
			continue
		}
		y := v.yb - math.Round(ul.m*v.s)
		c.use(matRocketYellow)
		for _, side := range []float64{-1, 1} {
			x := v.cx + float64(side*(v.halfWidth(ul.m)+0.5))
			rkLine(c, x, y, x+float64(side*1.5), y+4, inkNear)
		}
	}

	// Enter with no engine burning (the gaps at staging, and the coast): sunlight glints on
	// the spacecraft, a crisp four-pointed star.
	if flare > 0 && k1 <= 0.05 && k2 <= 0.05 && k3 <= 0.05 {
		m := 96.0
		if st.seed != 0 {
			m = 88 + float64(8*(1+st.vary(rocketSalt+9, st.eventKey())))
		}
		gx, gy := v.cx, v.yb-float64(m*v.s)
		r := 2 + float64(6*flare)
		c.use(matFlash)
		rkLine(c, gx-r, gy, gx+r, gy, inkNear)
		rkLine(c, gx, gy-r, gx, gy+r, inkNear)
		if flare > 0.5 {
			d := r * 0.35
			rkLine(c, gx-d, gy-d, gx+d, gy+d, inkNear)
			rkLine(c, gx-d, gy+d, gx+d, gy-d, inkNear)
		}
	}

	// Nothing outside the chat band.
	for y := 0; y < c.h; y++ {
		if float64(y) >= v.top && float64(y) < v.bottom {
			continue
		}
		for x := 0; x < c.w; x++ {
			c.set(x, y, inkNone)
		}
	}
}
