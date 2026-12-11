package pixel

import "math"

// /pixel warp: a starfield streaming out of the centre of the chat, drawn into the blank
// space behind the conversation. Typing is the throttle — the faster you type, the faster
// you fly forward and the longer the stars stretch; pause and they settle back into still
// points of light. Enter is a warp jump.
//
// Stars only ever land in the blank runs before and after a row's text (and in empty
// rows), a cell clear of any character, never between words, inside tables/code, or in
// the Sessions box / tip card. Every star's depth is a pure function of distance travelled
// (pixelPos), so the field freezes the instant the throttle reaches zero.

const (
	warpNearZ     = 0.06 // closest a star gets before it passes us
	warpCycleDots = 40.0 // dots of travel for a star to fly from the far plane to us
	warpIdleDrift = 0.04 // dots of travel per tick while holding (~2% of a cruising pace; a star takes ~2 min to cross)
)

// drawWarpField paints the classic stars for one frame onto c (vanishing point at the centre).
func drawWarpField(c *dotCanvas, pos, vel float64, event int) {
	drawWarpSky(c, ambientState{pos: pos, vel: vel, event: event})
}

// drawWarpSky paints the stars for one frame onto c: distance travelled is pos plus idle
// drift. The seed reshuffles the field and its mix of near, far and harness-coloured stars
// a little for each showing, and each warp jump's ring of light bursts out a little
// differently.
func drawWarpSky(c *dotCanvas, st ambientState) {
	pos, vel, event := st.pos+st.drift, st.vel, st.event
	w, h := float64(c.w), float64(c.h)
	cx, cy := w/2, h/2
	scale := w * 0.17 // a star at the far plane with lateral offset 1 sits this far out
	n := int(math.Min(320, math.Max(60, w*h/230*(1+float64(0.08*st.vary(405, 0))))))
	sTheta, sLateral, sPhase, sHero := st.mix(401), st.mix(402), st.mix(403), st.mix(404)
	heroShare := 0.1 * (1 + float64(0.4*st.vary(406, 0))) // the share of stars in the harness colour
	nearZ := 0.22 * (1 + float64(0.18*st.vary(407, 0)))   // closer than this a star shines brightest…
	midZ := 0.5 * (1 + float64(0.12*st.vary(408, 0)))     // …and closer than this, brighter than the far ones
	eventAge := 0
	if event > 0 {
		eventAge = pixelEventTicks - event
	}
	// Streak length (in depth) grows with speed; a warp jump stretches everything, and deep
	// in hyperspace the stars smear further still.
	boost := Boost(vel, event)
	dz := math.Min(0.2, vel*0.045) + boost*0.1
	if event > 0 {
		dz += 0.22 * math.Sin(float64(eventAge)/pixelEventTicks*math.Pi)
	}
	travel := pos / warpCycleDots
	if boost > 0.02 {
		drawHyperspaceStripsTurned(c, cx, cy, scale, travel, boost, st.vary(409, 0))
	}
	for i := 0; i < n; i++ {
		theta := hash01(i, sTheta) * 2 * math.Pi
		lateral := 0.15 + 0.85*math.Sqrt(hash01(i, sLateral))
		phase := hash01(i, sPhase)
		z := 1 - (1-warpNearZ)*wrapModF(phase+travel, 1)
		lx, ly := math.Cos(theta)*lateral, math.Sin(theta)*lateral*0.62
		project := func(z float64) (float64, float64) {
			return cx + lx/z*scale, cy + ly/z*scale
		}
		hx, hy := project(z)
		if hx < -2 || hy < -2 || hx > w+2 || hy > h+2 {
			continue
		}
		head, mat := inkFar, matWarpFar
		switch {
		case z < nearZ:
			head, mat = inkLight, matWarpNear
		case z < midZ:
			head, mat = inkNear, matWarpMid
		}
		if hash01(i, sHero) < heroShare {
			head, mat = inkHero, matHero // a few stars carry the harness colour
		}
		if dz > 0.005 {
			tz := math.Min(1, z+dz)
			tx, ty := project(tz)
			mx, my := (tx+hx)/2, (ty+hy)/2
			c.use(matWarpFar)
			c.lineF(tx, ty, mx, my, inkFar) // the tail fades…
			c.use(mat)
			c.lineF(mx, my, hx, hy, head) // …into a bright head
		} else {
			c.use(mat)
			c.set(roundInt(hx), roundInt(hy), head)
		}
	}
	if event > 0 && eventAge < 9 {
		// Warp jump: a ring of light bursting out of the vanishing point (each jump's a little
		// rounder or flatter, faster or slower, sometimes chased by a fainter second ring).
		ev := st.eventKey()
		speed := 7 * (1 + float64(0.2*st.vary(410, ev)))
		squash := 0.55 * (1 + float64(0.15*st.vary(411, ev)))
		step := 0.09 * (1 + float64(0.25*st.vary(412, ev)))
		turn := st.vary(413, ev) * math.Pi
		r := 4 + float64(float64(eventAge)*speed)
		c.use(matFlash)
		for a := 0.0; a < 2*math.Pi; a += step {
			c.set(roundInt(cx+math.Cos(a+turn)*r), roundInt(cy+math.Sin(a+turn)*r*squash), inkLight)
		}
		if st.chance(414, ev, 0.5) && eventAge >= 2 {
			r2 := 4 + float64(float64(eventAge-2)*speed)
			for a := 0.0; a < 2*math.Pi; a += step * 2 {
				c.set(roundInt(cx+float64(math.Cos(a+turn)*r2)), roundInt(cy+float64(math.Sin(a+turn)*r2*squash)), inkNear)
			}
		}
	}
}

// Boost is how deep into hyperspace we are: 0 at an ordinary pace, rising to 1 flat
// out (very fast typing). A warp jump (Enter) briefly punches through too.
func Boost(vel float64, event int) float64 {
	b := smoothstep(1.9, 2.9, vel)
	if event > 0 {
		age := float64(pixelEventTicks-event) / pixelEventTicks
		b = math.Max(b, 0.75*math.Sin(age*math.Pi))
	}
	return b
}

// drawHyperspaceStrips draws the tunnel: rings of evenly spaced light strips, laid out like
// lights on tunnel walls, rushing outward past us. Unlike the random stars they're regular
// and in step, so at speed they read as a structure you're flying through. Each strip has a
// bright leading edge and a fading tail; they fade in with boost.
func drawHyperspaceStrips(c *dotCanvas, cx, cy, scale, travel, boost float64) {
	drawHyperspaceStripsTurned(c, cx, cy, scale, travel, boost, 0)
}

// drawHyperspaceStripsTurned draws the tunnel with its strips turned by turn (-1..1) of a
// strip's spacing, so each showing's tunnel sits at its own angle.
func drawHyperspaceStripsTurned(c *dotCanvas, cx, cy, scale, travel, boost, turn float64) {
	const rings, strips = 8, 16
	maxR := math.Hypot(float64(c.w), float64(c.h))
	for k := 0; k < rings; k++ {
		z := 1 - (1-warpNearZ)*wrapModF(float64(k)/rings+travel, 1)
		r := scale * 1.1 / z
		if r > maxR {
			continue
		}
		ink, mat := inkFar, matWarpFar
		switch {
		case z < 0.25:
			ink, mat = inkLight, matWarpNear
		case z < 0.55:
			ink, mat = inkNear, matWarpStrip
		}
		seg := r * (0.12 + 0.3*boost) * (1 - z*0.5)
		for s := 0; s < strips; s++ {
			a := float64(s)*2*math.Pi/strips + float64(k%2)*math.Pi/strips + turn*math.Pi/strips
			ca, sa := math.Cos(a), math.Sin(a)*0.62
			px, py := -math.Sin(a), math.Cos(a)*0.62
			sink, smat := ink, mat
			if s%4 == 0 && k%2 == 0 {
				sink, smat = max(ink, inkHero), matHero // some strips glow in the harness colour
			}
			c.use(smat)
			for d := 0.0; d < seg; d += 0.8 {
				f := d / seg // 0 at the tail, 1 at the leading edge
				x, y := cx+ca*(r+d), cy+sa*(r+d)
				dens := boost * (0.2 + 0.8*f)
				ix, iy := roundInt(x), roundInt(y)
				if dither(ix, iy, dens) {
					c.set(ix, iy, sink)
				}
				if z < 0.55 && dither(ix+1, iy+2, dens*0.75) {
					c.set(roundInt(x+px), roundInt(y+py), sink)
				}
			}
		}
	}
}

// Drifts reports scenes that keep a slow idle motion when you stop typing.
func Drifts(s Scene) bool {
	switch s {
	case SceneWarp, SceneNeon, SceneRain, SceneShore, ScenePond, SceneEmbers, SceneIcefish, SceneRocket, SceneCurrents, SceneAurora,
		SceneFireflies, SceneStarlings, SceneSnow, SceneGalaxy,
		SceneEuropa, SceneHole, SceneQuasar, SceneSupernova, ScenePulsar, SceneBinary, SceneComet,
		SceneSaturn, SceneJupiter, SceneEarth, SceneNebula, SceneCollision,
		SceneTransit, SceneDNA, SceneNeuron, SceneMitosis, ScenePhysarum, SceneTuring, SceneAnts, SceneAbyss,
		SceneATP, ScenePhage, SceneChromatin, SceneOrbital, SceneAntenna, SceneLorenz, SceneMandelbrot, SceneChirp,
		SceneJulia, SceneApollonian, ScenePenrose, ScenePrimes, SceneSunflower, SceneFourier, SceneZeta, SceneHopf, SceneTesseract:
		return true
	}
	return false
}
