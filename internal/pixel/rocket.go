package pixel

import (
	"fmt"
	"math"
)

// /pixel rocket — a Saturn V climbs to orbit, in a tracking shot that keeps it in the open
// space while the world falls away: the pad, the tower and the clouds drop below, the sky
// thins to black and fills with stars, and Earth's limb rises and curves beneath, its clouds
// drifting past. The ascent follows Apollo 11's flight record at real pace: liftoff, the
// gravity turn, max-Q, staging at 2:41 (the spent S-IC tumbles away, five J-2s light with
// their faint blue flame), the interstage ring and the escape tower, S-II cutoff at 9:08 and
// the S-IVB into orbit at 11:49. Then a few minutes' coast into an orbital sunset, a fade to
// night, and dawn on the pad for the next launch. Typing runs the clock faster and swells the
// plume. Enter flares the engines: the shock diamonds flash, the core burns white and a pulse
// of light runs down the flame, settling back in about 2 s.
//
// Every frame is a pure function of the clock: mission time places every part, and the
// plume's turbulence is noise carried downstream by a flow clock.
//
// The scene's files: rocket.go (timeline, camera, the frame), rocket_stack.go (the vehicle
// and the pieces it sheds), rocket_plume.go (the flames), rocket_world.go (sky, pad, Earth).

// The timeline (seconds from range zero), from Apollo 11's flight record (NASA SP-4029: the
// Apollo 11 timeline and ascent tables).
const (
	rocketIgnite  = -8.9   // S-IC engine start command
	rocketThrust  = -1.6   // all five F-1s at full thrust; the holddown arms let go at range zero
	rocketPitch0  = 13.2   // pitch and roll program starts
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
	rocketTypeRate   = 0.3   // mission seconds per dot typed, at typing's own throttle (Enter never moves it)
	rocketLoop       = 900.0 // seconds a launch takes, pad to the end of its coast (classic)
	rocketPad        = 10.0  // seconds on the pad before range zero
	rocketCoastSwing = 40.0  // a varied pair of launches trades up to this much coast (s)
	rocketHeight     = 110.6 // metres, base to the escape tower's tip
	rocketFlowIdle   = 90.0  // the plume's flow clock: dots per unit of drift (30 dots a second)
	rocketFlowType   = 0.5   // and per dot typed (typing churns it a little faster)
	rocketFadeOut    = 50.0  // the coast fades to night from this many seconds before its end…
	rocketDark       = 20.0  // …is dark from here…
	rocketDawn       = 8.0   // …and the next launch's pad fades in over the last seconds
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
	c := float64(st.drift*rocketIdleRate) + float64(st.typedPos*rocketTypeRate)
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

// rkInterp interpolates a table of (t, value) points in straight lines, flat past its ends.
func rkInterp(pts [][2]float64, t float64) float64 {
	if t <= pts[0][0] {
		return pts[0][1]
	}
	for i := 1; i < len(pts); i++ {
		if t <= pts[i][0] {
			a, b := pts[i-1], pts[i]
			return lerpF(a[1], b[1], (t-a[0])/(b[0]-a[0]))
		}
	}
	return pts[len(pts)-1][1]
}

// rocketAltKm is the altitude (km) at mission time t: a power law through Mach 1 and max-Q,
// then straight lines through the flight record's points (3:00 and 3:52 are the launch
// commentary's figures; 5:06 and 7:09 are commentary at approximate times).
func rocketAltKm(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t <= rocketMaxQ {
		return 2.82e-4 * mbExp(float64(2.44*mbLog(t)))
	}
	return rkInterp([][2]float64{
		{rocketMaxQ, 13.57}, {rocketCECO1, 44.0}, {rocketOECO1, 66.1}, {180, 79.6}, {232, 114.8},
		{306, 151.9}, {429, 176.0}, {rocketCECO2, 180.2}, {rocketOECO2, 187.3}, {rocketCut3, rocketOrbitKm},
	}, t)
}

// rocketDownKm is the distance flown downrange (km), from the ascent table's ranges (n mi), and
// on at orbital speed (7.79 km/s) through the coast.
func rocketDownKm(t float64) float64 {
	if t > rocketOrbit {
		return 2705 + float64((t-rocketOrbit)*7.79)
	}
	if t <= rocketMach1 {
		f := math.Max(0, t) / rocketMach1
		return float64(1.93 * float64(f*f*f))
	}
	return rkInterp([][2]float64{
		{rocketMach1, 1.93}, {rocketMaxQ, 5.58}, {rocketCECO1, 46.4}, {rocketOECO1, 93.6}, {180, 130},
		{232, 259}, {rocketCECO2, 1114}, {rocketOECO2, 1618}, {rocketCut3, 2633}, {rocketOrbit, 2705},
	}, t)
}

// rocketPitch is how far the vehicle has pitched over from vertical (radians): the gravity
// turn, following the flight path angle worked out from the ascent table (approximate: about
// 26° from vertical at Mach 1, 62° at centre engine cutoff, 68° at staging, level by orbit).
func rocketPitch(t float64) float64 {
	deg := rkInterp([][2]float64{
		{rocketPitch0, 0}, {rocketMach1, 26}, {rocketMaxQ, 38}, {rocketCECO1, 61.6}, {rocketOECO1, 67.8},
		{230, 76}, {300, 82}, {rocketCECO2, 89}, {rocketOrbit, 90},
	}, t)
	return float64(deg*math.Pi) / 180
}

// rocketPhase names what's happening, for the readout.
func rocketPhase(t float64) string {
	switch {
	case t < rocketIgnite:
		return "on the pad"
	case t < 0:
		return "ignition"
	case t < rocketPitch0:
		return "liftoff"
	case t < 40:
		return "pitching over"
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
	rt := rocketClock(st)
	t := rt.t
	if t >= rocketOrbit {
		if t-rocketOrbit > rt.coast-rocketDark {
			return "next launch"
		}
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

// rkCam places the vehicle on screen: metres along its axis (m, from the base of the first
// stage) and across it (u, to the right when upright) map to dots, scaled by s, pitched over
// (nose to the right) by the angle whose sine and cosine are sa and ca, with the point pm
// metres up the axis at (px, py).
type rkCam struct {
	s, sa, ca float64
	px, py    float64
	pm        float64
}

func (k rkCam) at(m, u float64) (float64, float64) {
	a, b := float64((m-k.pm)*k.s), float64(u*k.s)
	return k.px + float64(a*k.sa) + float64(b*k.ca), k.py - float64(a*k.ca) + float64(b*k.sa)
}

// local is the inverse of at: a screen point's metres along and across the axis.
func (k rkCam) local(x, y float64) (m, u float64) {
	dx, dy := x-k.px, y-k.py
	a := float64(dx*k.sa) - float64(dy*k.ca)
	b := float64(dx*k.ca) + float64(dy*k.sa)
	return k.pm + a/k.s, b / k.s
}

// rocketView is the scene's layout and moment, in dots.
type rocketView struct {
	w, top, bottom, h float64
	an                spaceAnchor
	s0                float64 // dots per metre at liftoff
	loop, tod         int     // which launch; its time of day: 0 morning (classic), 1 midday, 2 dusk, 3 night
	salt              uint32  // this launch's own hash salt
	t, alt, down      float64 // mission time, altitude and distance downrange (km)
	flow              float64 // the plume's flow clock (dots)
	cam               rkCam
	lo, hi            float64 // the attached stack runs from lo to hi metres
}

func rocketLayout(c *dotCanvas, an spaceAnchor, st ambientState, loop int, t float64) rocketView {
	v := rocketView{w: float64(c.w), top: an.chatTop, bottom: math.Min(an.chatBottom, float64(c.h)), an: an, loop: loop, t: t}
	v.h = v.bottom - v.top
	v.s0 = clampF(float64(v.h*0.42), 34, 130) / rocketHeight
	v.tod = st.pick(rocketSalt+2, loop, 4)
	v.salt = rocketSalt + 3
	if st.seed != 0 {
		v.salt = st.mix(rocketSalt + 3 + uint32(loop)*7919)
	}
	v.alt, v.down = rocketAltKm(t), rocketDownKm(t)
	v.flow = float64(st.drift*rocketFlowIdle) + float64(st.typedPos*rocketFlowType)

	// The attached stack, and the framing that keeps it readable: as each stage drops away the
	// camera re-centres on what's left and closes in.
	v.lo, v.hi = 0, rocketHeight
	switch {
	case t >= rocketSep2:
		v.lo = rkBell3
	case t >= rocketSkirt:
		v.lo = rkBell2
	case t >= rocketSep1:
		v.lo = rkSIC
	}
	if t >= rocketLET {
		v.hi = rkLES
	}
	e1 := chrSmooth(rocketSep1+1.5, rocketSep1+14, t)
	e2 := chrSmooth(rocketSep2+1.5, rocketSep2+14, t)
	pm := lerpF(lerpF(rocketHeight/2, (rkSIC+rocketHeight)/2, e1), (rkTaper+rkLES)/2, e2)
	zoom := lerpF(lerpF(1, 1.3, e1), 1.75, e2)
	sa, ca := mbSinCos(rocketPitch(t))
	// On the pad the base stands low in the frame; the camera eases up with the climb to hold
	// the vehicle a little above the middle, and drifts right as it pitches over, leaving the
	// open space behind it for the plume.
	padY := v.top + float64(v.h*0.82) - float64(rocketHeight/2*v.s0)
	py := lerpF(padY, v.top+float64(v.h*0.42), chrSmooth(0, 25, t)) + float64(float64(v.h*0.07)*sa)
	px := an.cx + float64(float64(an.r*0.4)*sa)
	v.cam = rkCam{s: float64(v.s0 * zoom), sa: sa, ca: ca, px: px, py: py, pm: pm}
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

// --- Enter -------------------------------------------------------------------------------

// rocketFlare is Enter's pulse: up within a tick, settling back over about 2 s (0 when none).
func rocketFlare(st ambientState) float64 {
	if st.event <= 0 {
		return 0
	}
	ec := st.eventClock()
	f := clampF(ec/0.8, 0, 1) * mbExp(-math.Max(0, ec-0.8)/4.5) * (1 - chrSmooth(11, 16, ec))
	if st.seed != 0 {
		f *= 1 + float64(0.12*st.vary(rocketSalt+6, st.eventKey()))
	}
	return math.Min(1, f)
}

// rkFlare is what Enter does to the flames this moment: how bright (0..1), and where its
// pulse of light has run to along the flame (a share of its length).
type rkFlare struct{ k, pulse float64 }

func rocketFlareNow(st ambientState) rkFlare {
	f := rkFlare{k: rocketFlare(st)}
	if f.k <= 0 {
		return f
	}
	speed := 1.0
	if st.seed != 0 { // each Enter's pulse runs at its own pace
		speed = 1 + float64(0.3*st.vary(rocketSalt+7, st.eventKey()))
	}
	f.pulse = float64(st.eventClock()*speed) / 10
	return f
}

// --- the frame ---------------------------------------------------------------------------

func drawRocketField(c *dotCanvas, an spaceAnchor, st ambientState) {
	rt := rocketClock(st)
	t := rt.t
	tc := t - rocketOrbit // seconds into the coast
	// The last seconds of the coast are the next launch's dawn on the pad.
	if tc > rt.coast-rocketDawn {
		v := rocketLayout(c, an, st, rt.loop+1, -rocketPad)
		v.drawScene(c, st, rkFlare{}, 0)
		rkFade(c, chrSmooth(rt.coast-rocketDawn, rt.coast, tc), v.salt)
		return
	}
	if tc > rt.coast-rocketDark {
		return // night between launches
	}
	v := rocketLayout(c, an, st, rt.loop, t)
	v.drawScene(c, st, rocketFlareNow(st), st.typedEnergy())
	if tc > rt.coast-rocketFadeOut {
		rkFade(c, 1-chrSmooth(rt.coast-rocketFadeOut, rt.coast-rocketDark, tc), v.salt)
	}
}

// drawScene draws one moment of a launch.
func (v rocketView) drawScene(c *dotCanvas, st ambientState, fl rkFlare, te float64) {
	t := v.t
	dir := 1.0
	if st.chance(rocketSalt+8, v.loop, 0.5) {
		dir = -1
	}
	v.drawSky(c, st)
	v.drawEarth(c, st)
	k1 := chrSmooth(rocketIgnite, rocketThrust, t) * (1 - chrSmooth(rocketOECO1, rocketOECO1+0.5, t))
	v.drawPad(c, k1, te, fl.k)

	// The flames.
	if t >= rocketIgnite && t < rocketOECO1+0.9 {
		out := math.Max(0, t-rocketOECO1) / 0.9
		v.drawKerosene(c, rkPlume{thrust: chrSmooth(rocketIgnite, rocketThrust, t), te: te, fl: fl, out: out, centre: t < rocketCECO1})
	}
	k2 := chrSmooth(rocketStart2, rocketIgn2+1, t) * (1 - chrSmooth(rocketOECO2, rocketOECO2+0.4, t))
	if k2 > 0 {
		engines := []float64{-3.4, 0, 3.4}
		if t >= rocketCECO2 {
			engines = []float64{-3.4, 3.4}
		}
		v.drawHydrogen(c, rkPlume{thrust: k2, te: te, fl: fl}, rkSIC, engines, 1)
	}
	k3 := chrSmooth(rocketIgn3-0.2, rocketIgn3+1.2, t) * (1 - chrSmooth(rocketCut3, rocketCut3+0.4, t))
	if k3 > 0 {
		v.drawHydrogen(c, rkPlume{thrust: k3, te: te, fl: fl}, rkBell3, []float64{0}, 0.75)
	}

	v.drawStack(c, dir)

	// Enter with no engine burning (the gaps at staging, and the coast): sunlight glints on
	// the spacecraft, a crisp four-pointed star.
	if fl.k > 0 && k1 <= 0.05 && k2 <= 0.05 && k3 <= 0.05 {
		m := 96.0
		if st.seed != 0 {
			m = 88 + float64(8*(1+st.vary(rocketSalt+9, st.eventKey())))
		}
		gx, gy := v.cam.at(math.Min(m, v.hi-2), 0)
		r := 2 + float64(6*fl.k)
		c.use(matFlash)
		rkLine(c, gx-r, gy, gx+r, gy, inkNear)
		rkLine(c, gx, gy-r, gx, gy+r, inkNear)
		if fl.k > 0.5 {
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

// rkFade fades the frame in or out by whole cells, each at its own moment, from its own colour
// through a dim grey to nothing (k 1: all there, 0: gone), so the picture dissolves cell by
// cell rather than flickering dot by dot.
func rkFade(c *dotCanvas, k float64, salt uint32) {
	if k >= 1 {
		return
	}
	cols, rows := (c.w+1)/2, (c.h+3)/4
	for row := 0; row < rows; row++ {
		for col := 0; col < cols; col++ {
			h := hash01(col*7919+row*104729, salt+77)
			gone := k < float64(h*0.5)
			dim := k < 0.5+float64(h*0.5)
			if !gone && !dim {
				continue
			}
			for dy := 0; dy < 4; dy++ {
				for dx := 0; dx < 2; dx++ {
					x, y := col*2+dx, row*4+dy
					if c.at(x, y) == inkNone {
						continue
					}
					if gone {
						c.set(x, y, inkNone)
						continue
					}
					c.use(matRocketFade)
					c.set(x, y, inkFar)
				}
			}
		}
	}
}
