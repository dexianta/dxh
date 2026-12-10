package pixel

import (
	"fmt"
	"math"
)

// /pixel europa — a mission-tour trajectory plot in the style of a flight-dynamics display:
// a faint blueprint grid and star dust, Jupiter with Europa's orbit ring, and a rosette of
// thin elliptical orbits, each swung a little further round than the last. The spacecraft
// flies the newest loop (fast at perijove, slow at apojove — real Kepler timing); typing is
// mission time, each completed loop joins the rosette, and Enter is a Europa flyby flash.

const (
	europaOrbitT    = 300.0 // mission time per orbit (dots of typing)
	europaStartLoop = 14    // the tour opens a dozen-odd loops in, so the rosette is already there
	europaKeepLoops = 18    // older loops fade out of the plot
	europaStretchX  = 1.55  // loops are drawn wider than tall to fill a wide terminal
	europaIdleRate  = 3.0   // mission time per dot of idle drift
	europaMargin    = 2.5   // breathing room from canvas edges so the craft disc stays visible
	europaMaxCenter = 0.58  // pull Jupiter left toward this share of canvas width when right margin is tight
)

// europaTime is mission time: typed distance plus a slow idle cruise, offset so the tour is
// already under way.
func europaTime(pos, drift float64) float64 {
	return pos + drift*europaIdleRate + europaStartLoop*europaOrbitT
}

// europaGeom is the plot's frame: Jupiter's position, Europa's orbit radius, and the longest
// apojove that fits inside the visible canvas above and to both sides of the planet; and the
// showing's seed, which picks where the tour's petal swing starts (0: the classic tour).
type europaGeom struct {
	cx, cy, rJup, rEuropa, maxApo float64
	seed                          uint32
}

func europaFrame(c *dotCanvas, an spaceAnchor) europaGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	height := math.Max(0, bottom-top)
	cy := bottom - height*0.24

	// Vertical clearance above Jupiter sets the ideal full-height apojove.
	maxApoV := math.Max(0, math.Min((cy-top)*0.97, cy-top-europaMargin))

	// spaceAnchorFor places an.cx near the right edge (~75-86% of canvas width on wide
	// terminals), which pushes right-swinging petals and Clipper off-screen. Shift Jupiter
	// left enough for right-swinging petals to fit, pulling at most back to europaMaxCenter
	// of the canvas width (anchors already further left, such as w/2 on narrow screens, stay put).
	cx := an.cx
	idealRight := maxApoV*europaStretchX + europaMargin
	if rightCap := math.Max(w*europaMaxCenter, w-idealRight); cx > rightCap {
		cx = rightCap
	}

	// Clamp apojove against both top clearance and left/right canvas edges so symmetrical
	// petals and the Clipper spacecraft stay inside the visible canvas.
	horizRoom := math.Max(0, math.Min(cx, w-cx)-europaMargin)
	maxApo := math.Min(maxApoV, horizRoom/europaStretchX)

	rJup := clampF(height*0.035, 1, 6)
	if maxApo > 0 {
		rJup = math.Min(rJup, math.Max(1, maxApo*0.22))
	}
	return europaGeom{cx: cx, cy: cy, rJup: rJup, rEuropa: rJup * 3, maxApo: maxApo}
}

// europaLoop describes orbit k: perijove grazing Europa's orbit, an apojove that varies a little,
// and a line of apsides that swings back and forth like a petal tour, so loops gather into
// bundles rather than spinning evenly round.
//
// The seed starts the swing at a different point (always swinging round the top, where the
// plot has room) and redraws the loops' small differences in size.
func europaLoop(k int, g europaGeom) (q, apo, apsis float64) {
	swing := math.Pi * varyJitter(g.seed, 1105, 0)
	wobble := math.Pi * varyJitter(g.seed, 1106, 0)
	q = g.rEuropa * (0.96 + 0.08*hash01(k, varyMix(g.seed, 1101)))
	apo = g.maxApo * (0.74 + 0.26*noise1(float64(k)*0.45, varyMix(g.seed, 1102)))
	apsis = -math.Pi/2 + 0.95*math.Sin(float64(float64(k)*0.29)+swing) + 0.12*math.Sin(float64(float64(k)*1.9)+wobble)
	return q, apo, apsis
}

// europaMoonAngle returns Europa's prograde orbital angle during loop `loop` at phase [0, 1).
// Phase-locked to a 4:1 resonance (matching Europa Clipper's ~14.2d orbit vs Europa's 3.55d
// period) plus the perijove rotation between loop and loop+1, so Europa actually meets the
// spacecraft at perijove on every flyby with no jump across loop boundaries.
func europaMoonAngle(loop int, phase float64, g europaGeom) float64 {
	_, _, apsisCur := europaLoop(loop, g)
	_, _, apsisNext := europaLoop(loop+1, g)
	periStart := apsisCur + math.Pi
	periEnd := apsisNext + math.Pi
	return periStart + phase*(4*2*math.Pi+(periEnd-periStart))
}

// europaPoint is the position on an orbit (focus at Jupiter) at true anomaly nu; apsis is the
// screen direction of apojove.
func europaPoint(g europaGeom, q, apo, apsis, nu float64) (float64, float64) {
	a := (q + apo) / 2
	e := (apo - q) / (apo + q)
	r := a * (1 - e*e) / (1 + e*math.Cos(nu))
	ang := nu + apsis + math.Pi
	return g.cx + math.Cos(ang)*r*europaStretchX, g.cy + math.Sin(ang)*r
}

// keplerNu converts orbital phase (0..1, from perijove) to unwrapped true anomaly in [0, 2π)
// for eccentricity e, so the flown arc traces smoothly from perijove (0) through apojove (π)
// back to perijove (2π) without wrapping at apojove.
func keplerNu(phase, e float64) float64 {
	if phase <= 0 {
		return 0
	}
	if phase >= 1 {
		return 2 * math.Pi
	}
	m := 2 * math.Pi * phase
	ea := m
	if e > 0.8 {
		ea = math.Pi
	}
	for i := 0; i < 12; i++ {
		ea -= (ea - e*math.Sin(ea) - m) / (1 - e*math.Cos(ea))
	}
	nu := 2 * math.Atan2(math.Sqrt(1+e)*math.Sin(ea/2), math.Sqrt(1-e)*math.Cos(ea/2))
	if nu < 0 {
		nu += 2 * math.Pi
	}
	return nu
}

// traceLoop plots an orbit from nu0 to nu1 as evenly spaced dots (spacing in dots), so the
// lines stay fine where loops crowd together near the planet.
func traceLoop(c *dotCanvas, g europaGeom, q, apo, apsis, nu0, nu1, spacing float64, ink uint8, top, bottom float64) {
	lx, ly := math.Inf(1), math.Inf(1)
	for nu := nu0; nu <= nu1; nu += 0.004 {
		x, y := europaPoint(g, q, apo, apsis, nu)
		if math.Hypot(x-lx, y-ly) < spacing {
			continue
		}
		lx, ly = x, y
		if y >= top && y < bottom {
			c.set(roundInt(x), roundInt(y), ink)
		}
	}
}

func drawEuropaField(c *dotCanvas, an spaceAnchor, st ambientState) {
	w, h := float64(c.w), float64(c.h)
	top, bottom := an.chatTop, math.Min(an.chatBottom, h)
	g := europaFrame(c, an)
	g.seed = st.seed
	t := europaTime(st.pos, st.drift)
	loop := int(math.Floor(t / europaOrbitT))
	phase := t/europaOrbitT - float64(loop)

	// Blueprint grid and star dust.
	c.use(matEuropaGrid)
	for x := math.Mod(g.cx, 64); x < w; x += 64 {
		for y := top; y < bottom; y += 2 {
			c.set(roundInt(x), roundInt(y), inkFar)
		}
	}
	for y := g.cy - 48*math.Floor((g.cy-top)/48); y < bottom; y += 48 {
		for x := 0.0; x < w; x += 2 {
			c.set(roundInt(x), roundInt(y), inkFar)
		}
	}
	c.use(matEuropaDust)
	for i := 0; i < int(w*(bottom-top)/150); i++ {
		c.set(int(hash01(i, st.mix(1103))*w), int(top+hash01(i, st.mix(1104))*(bottom-top)), inkFar)
	}

	// The rosette: recent loops crisp, older ones sparser and fainter.
	for k := max(0, loop-europaKeepLoops); k < loop; k++ {
		q, apo, apsis := europaLoop(k, g)
		age := float64(loop-k) / europaKeepLoops
		switch {
		case age <= 0.3:
			c.use(matEuropaLine)
			traceLoop(c, g, q, apo, apsis, -math.Pi, math.Pi, 1.4, inkMid, top, bottom)
		case age <= 0.65:
			c.use(matEuropaLine)
			traceLoop(c, g, q, apo, apsis, -math.Pi, math.Pi, 2.2, inkFar, top, bottom)
		default:
			c.use(matEuropaLineOld)
			traceLoop(c, g, q, apo, apsis, -math.Pi, math.Pi, 3, inkFar, top, bottom)
		}
	}

	// Jupiter (banded), Europa's orbit ring, and Europa.
	for y := int(g.cy - g.rJup); y <= int(g.cy+g.rJup); y++ {
		if wrapMod(y, 3) == 0 {
			c.use(matJupiterBand)
		} else {
			c.use(matJupiter)
		}
		half := math.Sqrt(math.Max(0, g.rJup*g.rJup-(float64(y)-g.cy)*(float64(y)-g.cy)))
		for x := int(g.cx - half*1.2); x <= int(g.cx+half*1.2); x++ {
			c.set(x, y, inkNear)
		}
	}
	c.use(matEuropaLineOld)
	for a := 0.0; a < 2*math.Pi; a += 1.8 / g.rEuropa {
		c.set(roundInt(g.cx+math.Cos(a)*g.rEuropa*europaStretchX), roundInt(g.cy+math.Sin(a)*g.rEuropa), inkFar)
	}
	ea := europaMoonAngle(loop, phase, g)
	ex, ey := g.cx+math.Cos(ea)*g.rEuropa*europaStretchX, g.cy+math.Sin(ea)*g.rEuropa
	c.use(matEuropaMoon)
	c.disc(ex, ey, 1.1, inkLight, nil)

	// The current loop: a faint guide ahead, the flown arc in the harness colour, a bright craft.
	q, apo, apsis := europaLoop(loop, g)
	e := (apo - q) / (apo + q)
	nuNow := keplerNu(phase, e)
	c.use(matEuropaLineOld)
	traceLoop(c, g, q, apo, apsis, nuNow, 2*math.Pi, 3, inkFar, top, bottom)
	c.use(matHero)
	traceLoop(c, g, q, apo, apsis, 0, nuNow, 1, inkHero, top, bottom)
	sx, sy := europaPoint(g, q, apo, apsis, nuNow)
	c.use(matFlash)
	c.disc(sx, sy, 1.4, inkLight, nil)
	// Natural close-approach glint right at perijove flyby, plus manual flyby ring on Enter.
	// Each flyby's glint differs a little (keyed on the perijove it straddles): its size, how
	// its sparks fall, and sometimes a cross of rays or a second, wider ring.
	if phase < 0.025 || phase > 0.975 {
		fly := int(math.Floor(t/europaOrbitT + 0.5))
		gr := 1 + float64(0.18*st.vary(1107, fly))
		rx, ry := 3.2*gr, 2.2*gr
		turn := st.vary(1108, fly) * 0.3
		step := 0.6 * (1 + float64(0.25*st.vary(1109, fly)))
		for a := 0.0; a < 2*math.Pi; a += step {
			c.set(roundInt(ex+math.Cos(a+turn)*rx), roundInt(ey+math.Sin(a+turn)*ry), inkNear)
		}
		switch st.pick(1110, fly, 3) {
		case 1: // a cross of short rays
			for _, d := range [][2]float64{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				for s := 4.2 * gr; s < 6.5*gr; s++ {
					c.set(roundInt(ex+float64(d[0]*s*1.4)), roundInt(ey+float64(d[1]*s*0.8)), inkMid)
				}
			}
		case 2: // a fainter, wider ring of sparks
			for a := 0.0; a < 2*math.Pi; a += step * 1.6 {
				c.set(roundInt(ex+float64(math.Cos(a-turn)*5*gr)), roundInt(ey+float64(math.Sin(a-turn)*3.4*gr)), inkMid)
			}
		}
	}
	if st.event > 0 {
		ev := st.eventKey()
		p := st.eventPhase()
		grow := 14 * (1 + float64(0.25*math.Abs(st.vary(1111, ev)))) // never smaller than the classic flash
		r := 2 + p*grow
		wide := 1.3 * (1 + float64(0.15*math.Abs(st.vary(1112, ev)))) // rounder or wider, never smaller
		tall := 0.8 * (1 + float64(0.2*math.Abs(st.vary(1113, ev))))
		c.use(matFlash)
		for a := 0.0; a < 2*math.Pi; a += 1.4 / r {
			c.set(roundInt(ex+math.Cos(a)*r*wide), roundInt(ey+math.Sin(a)*r*tall), inkNear)
		}
	}
}

// europaReadout is the HUD figure: loop number and the countdown to the next perijove pass,
// at the current pace (typing faster brings the flyby sooner).
func europaReadout(pos, drift, vel float64) string {
	t := europaTime(pos, drift)
	loop := int(math.Floor(t / europaOrbitT))
	remaining := (float64(loop+1)*europaOrbitT - t) // mission time to the next periapsis
	perSec := (vel + warpIdleDrift*europaIdleRate) / 0.12
	secs := int(remaining / perSec)
	if secs > 99*60 {
		return fmt.Sprintf("orbit %d", loop+1)
	}
	return fmt.Sprintf("orbit %d · flyby in %d:%02d", loop+1, secs/60, secs%60)
}
