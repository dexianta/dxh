package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel comet: a comet on a long elliptical orbit round a small sun — slow and quiet far
// out, whipping round the sun at perihelion (real Kepler timing). Its head is a green coma
// (C₂ glowing in sunlight) round a bright nucleus, with jets of gas fanning out sunward and
// curling as the nucleus turns. Both tails point away from the sun: a straight blue ion tail
// of fine streamers riding the solar wind, kinked by gusts and now and then snapped off in a
// disconnection event, and a broad, curved golden dust tail — grains pushed out by sunlight
// and left behind along the orbit — brightest near the head. Both grow as it nears the sun.
// Typing moves it along its orbit; Enter is an outburst, a puff of glowing dust.

const (
	cometOrbitDots = 1800.0 // time per orbit (dots of typing)
	cometIdleRate  = 5.0
	cometEcc       = 0.86
	cometSquash    = 0.5   // the orbit seen at an angle
	cometStart     = 0.86  // the scene opens on the way in towards the sun
	cometPeriAU    = 0.59  // perihelion distance for the readout (Halley's is 0.586 AU)
	cometDustAge   = 0.025 // oldest dust drawn (orbits since release)
	cometDustSteps = 48
)

type cometGeom struct {
	sx, sy  float64 // the sun
	a, peri float64 // semi-major axis; direction of perihelion (radians, screen)
	size    float64
	squash  float64 // the orbit seen at an angle (minor over major on screen)
}

func cometFrame(c *dotCanvas, an spaceAnchor) cometGeom {
	cx, cy, size := astroCentre(c, an)
	sx, sy := cx+size*0.45, cy-size*0.2
	aphelion := math.Max(sx*0.92, size*2.2) // swings out to the far left of the screen
	return cometGeom{sx: sx, sy: sy, a: aphelion / (1 + cometEcc), peri: 0.2, size: size, squash: cometSquash}
}

// cometLap counts the comet's laps from aphelion to aphelion (a little past it), and how far
// the orbit has eased from lap k's lie towards the next (0..1), around aphelion, where the
// comet is slowest and quietest.
func cometLap(st ambientState) (k int, ease float64) {
	t := (st.pos+st.drift*cometIdleRate)/cometOrbitDots + cometStart - 0.6
	f := math.Floor(t)
	return int(f), smoothstep(0.8, 1, t-f)
}

// lapped is the orbit as this showing and lap tilt and turn it (unchanged at seed 0): each
// lap lies a little differently, easing from one lie to the next around aphelion. Only the
// orbit's lie changes, never its shape or timing, which the readout and notes state.
func (g cometGeom) lapped(st ambientState) cometGeom {
	if st.seed == 0 {
		return g
	}
	k, ease := cometLap(st)
	up0, down0 := cometReach(g.peri)
	peri := func(n int) float64 { return 0.2 + float64(0.15*st.vary(1020, n)) }
	squash := func(n int) float64 {
		// Seen a little more or less edge-on, but never reaching higher or lower on screen
		// than the classic orbit does, so it stays in the open area.
		up, down := cometReach(peri(n))
		return min(cometSquash*(1+float64(0.12*st.vary(1021, n))), cometSquash*up0/up, cometSquash*down0/down)
	}
	g.peri = peri(k) + float64((peri(k+1)-peri(k))*ease)
	g.squash = squash(k) + float64((squash(k+1)-squash(k))*ease)
	return g
}

// cometReach is how far the orbit reaches above and below the sun, unsquashed, per unit of
// semi-major axis, with perihelion towards peri.
func cometReach(peri float64) (up, down float64) {
	for i := 0; i < 256; i++ {
		nu := float64(i) / 256 * 2 * math.Pi
		r := (1 - cometEcc*cometEcc) / (1 + cometEcc*math.Cos(nu))
		y := float64(math.Sin(peri+nu) * r)
		up, down = max(up, -y), max(down, y)
	}
	return up, down
}

// cometPhase is the orbital phase (0 at perihelion).
func cometPhase(pos, drift float64) float64 {
	t := (pos+drift*cometIdleRate)/cometOrbitDots + cometStart
	return t - math.Floor(t)
}

// orbit is the comet's position relative to the sun in the orbit plane (unsquashed) at
// orbital phase ph, and its distance from the sun.
func (g cometGeom) orbit(ph float64) (x, y, r float64) {
	nu := keplerNu(ph-math.Floor(ph), cometEcc)
	r = g.a * (1 - cometEcc*cometEcc) / (1 + cometEcc*math.Cos(nu))
	ang := g.peri + nu
	return math.Cos(ang) * r, math.Sin(ang) * r, r
}

// at is the comet's screen position and distance from the sun at orbital phase ph.
func (g cometGeom) at(ph float64) (x, y, r float64) {
	ox, oy, r := g.orbit(ph)
	return g.sx + ox, g.sy + oy*g.squash, r
}

// activity is how strongly the nucleus outgasses at distance r: tails grow near the sun.
func (g cometGeom) activity(r float64) float64 {
	rp := g.a * (1 - cometEcc)
	return clampF(1.5*math.Pow(rp/r, 1.1), 0.06, 1)
}

func drawCometField(c *dotCanvas, an spaceAnchor, st ambientState) {
	g := cometFrame(c, an).lapped(st)
	ph := cometPhase(st.pos, st.drift)
	t := st.pos + st.drift*cometIdleRate
	ox, oy, r := g.orbit(ph)
	nx, ny := g.sx+ox, g.sy+oy*g.squash
	act := g.activity(r)
	proj := func(x, y float64) (float64, float64) { return nx + x, ny + y*g.squash }

	drawBackdropStars(c, 1001, 0.0016)

	// The orbit, faintly.
	c.use(matWarpFar)
	lx, ly := math.Inf(1), math.Inf(1)
	for k := 0; k < 900; k++ {
		x, y, _ := g.at(float64(k) / 900)
		if math.Hypot(x-lx, y-ly) < 5 {
			continue
		}
		lx, ly = x, y
		c.set(roundInt(x), roundInt(y), inkFar)
	}

	drawCometSun(c, g.sx, g.sy, cometSunClock(st))

	// Directions at the nucleus, in the orbit plane: away from the sun, and along the orbit.
	ux, uy := ox/r, oy/r
	vx, vy, _ := g.orbit(ph + 0.0005)
	vx, vy = vx-ox, vy-oy
	if vn := math.Hypot(vx, vy); vn > 0 {
		vx, vy = vx/vn, vy/vn
	}

	// Dust tail. Sunlight pushes each grain with a share β of the sun's pull, so a grain
	// released with the nucleus's velocity follows its own, weaker-gravity orbit and drifts
	// away. Integrate that drift for a grid of release times and β (the syndynes), then
	// scatter grains across the grid: the tail fans out, bends back along the orbit and is
	// densest near the head. Grains only leave the nucleus as fast as it was active then.
	const sub = 3
	const nT = cometDustSteps * sub
	h := cometDustAge / nT
	gm := 4 * math.Pi * math.Pi * g.a * g.a * g.a
	var px, py, pk [nT + 1]float64
	for i := range px {
		x, y, rr := g.orbit(ph - float64(i)*h)
		px[i], py[i], pk[i] = x, y, gm/(rr*rr*rr)
	}
	betas := [...]float64{0.03, 0.08, 0.16, 0.3, 0.5, 0.8}
	var dX, dY [len(betas)][cometDustSteps + 1]float64
	dmax := 1e-9
	for bi, beta := range betas {
		acc := func(i int, dx, dy float64) (float64, float64) {
			qx, qy := px[i]+dx, py[i]+dy
			q2 := qx*qx + qy*qy
			k := (1 - beta) * gm / (q2 * math.Sqrt(q2))
			return -k*qx + pk[i]*px[i], -k*qy + pk[i]*py[i]
		}
		for j := 1; j <= cometDustSteps; j++ {
			dx, dy, vx, vy := 0.0, 0.0, 0.0, 0.0
			ax, ay := acc(j*sub, 0, 0)
			for i := j * sub; i > 0; i-- { // forward in time, from release to now
				vx, vy = vx+0.5*h*ax, vy+0.5*h*ay
				dx, dy = dx+h*vx, dy+h*vy
				ax, ay = acc(i-1, dx, dy)
				vx, vy = vx+0.5*h*ax, vy+0.5*h*ay
			}
			dX[bi][j], dY[bi][j] = dx, dy
			dmax = math.Max(dmax, math.Hypot(dx, dy))
		}
	}
	var dAct [cometDustSteps + 1]float64
	peak := 1e-9
	for j := range dAct {
		dAct[j] = g.activity(math.Hypot(px[j*sub], py[j*sub]))
		peak = math.Max(peak, dAct[j])
	}
	for j := range dAct {
		dAct[j] /= peak // shapes the tail (more dust from the active spells) without thinning it
	}
	// The physics sets the tail's shape; its length on screen follows the activity (gently
	// compressed), so it stays in frame on the way in and doesn't swamp the screen later.
	tailLen := math.Pow(act, 0.75) * g.size * 3.2
	nd := int(300 + 2700*act)
	for k := 0; k < nd; k++ {
		age := math.Pow(hash01(k, 1002), 1.15) * cometDustSteps
		j := min(int(age), cometDustSteps-1)
		f := age - float64(j)
		if hash01(k, 1007) > dAct[j]+(dAct[j+1]-dAct[j])*f {
			continue
		}
		bq := math.Pow(hash01(k, 1008), 1.3) * float64(len(betas)-1)
		b := min(int(bq), len(betas)-2)
		fb := bq - float64(b)
		lerp := func(m *[len(betas)][cometDustSteps + 1]float64) float64 {
			lo := m[b][j] + (m[b][j+1]-m[b][j])*f
			hi := m[b+1][j] + (m[b+1][j+1]-m[b+1][j])*f
			return lo + (hi-lo)*fb
		}
		ddx, ddy := lerp(&dX), lerp(&dY)
		m := math.Hypot(ddx, ddy)
		if m > 1e-9 {
			sc := tailLen * math.Pow(m/dmax, 0.6) / m
			ddx, ddy = ddx*sc, ddy*sc
		}
		// Ejection speed spreads the grains across the tail, more for older ones.
		spread := (hash01(k, 1003) + hash01(k, 1013) - 1) * (1.5 + age/cometDustSteps*tailLen*0.22)
		ddx += -uy * spread
		ddy += ux * spread
		x, y := proj(ddx, ddy)
		d := math.Hypot(ddx, ddy) / tailLen
		ink, mat := inkFar, matCometDustFar
		switch {
		case d < 0.4:
			ink, mat = inkMid, matCometDust
		}
		c.use(mat)
		c.set(roundInt(x), roundInt(y), ink)
	}

	// Ion tail: fine streamers straight out on the solar wind (tipped back a few degrees by
	// the comet's motion), rippled by gusts, kinks running down them. Every so often the
	// tail snaps off — a disconnection event — and the old tail drifts away as a new one grows.
	ix, iy := ux-vx*0.08, uy-vy*0.08
	if n := math.Hypot(ix, iy); n > 0 {
		ix, iy = ix/n, iy/n
	}
	// The tail's direction on screen.
	sdx, sdy := ix, iy*g.squash
	sn := math.Hypot(sdx, sdy)
	sdx, sdy = sdx/sn, sdy/sn
	pxn, pyn := -sdy, sdx
	li := act * g.size * 4.2
	dc := t/600 + 0.45
	dc -= math.Floor(dc)
	gapAt, gapW := -1.0, 0.0
	if dc < 0.4 && act > 0.12 { // a disconnection, travelling down the tail
		gapAt, gapW = li*(0.08+dc/0.4*1.1), li*0.06+3
	}
	c.use(matCometIon)
	for sIdx := 0; sIdx < 5; sIdx++ {
		fan := (float64(sIdx)-2)*0.03 + (hash01(sIdx, 1014)-0.5)*0.03 // streamers converge on the head
		phase := hash01(sIdx, 1009) * 6
		step := 1.0
		if sIdx != 2 {
			step = 2 + hash01(sIdx, 1015)
		}
		for s := 3.0; s < li; s += step {
			if gapAt >= 0 && s > gapAt-gapW && s < gapAt+gapW {
				continue
			}
			ss := s / li
			off := s * fan
			off += (noise1(s*0.045-t*0.02+phase, 1004) - 0.5) * 7 * ss                // gusts
			off += 4 * ss * math.Exp(-math.Pow((ss-math.Mod(t/400+phase/6, 1))*8, 2)) // a kink running out
			if gapAt >= 0 && s > gapAt {
				off += (s - gapAt) * 0.06 * smoothstep(0, 0.1, dc) // the detached tail drifts and twists away
			}
			ink := inkFar
			switch {
			case sIdx == 2 && ss < 0.3:
				ink = inkNear
			case ss < 0.55 && (sIdx == 2 || ss < 0.25):
				ink = inkMid
			}
			if ss > 0.6 && hash01(int(s)*7+sIdx, 1010) < ss-0.4 {
				continue // fraying out
			}
			c.set(roundInt(nx+sdx*s*1.15+pxn*off), roundInt(ny+sdy*s+pyn*off), ink)
		}
	}

	// The coma: a green C₂ glow round the nucleus, pushed back into a hood downwind.
	ev := st.eventKey()
	coma := (2 + 4.5*act) * math.Max(1, g.size/70)
	if st.event > 0 {
		swell := 3 * (1 + float64(0.3*st.vary(1030, ev))) // each outburst its own size
		coma += swell * math.Sin(st.eventPhase()*math.Pi)
	}
	R := coma * 2.4
	c.use(matCometGreen)
	for y := int(ny - R*1.6); y <= int(ny+R*1.6); y++ {
		for x := int(nx - R*1.9); x <= int(nx+R*1.9); x++ {
			dx, dy := (float64(x)-nx)/1.15, float64(y)-ny
			d := math.Hypot(dx, dy)
			if d < 0.01 {
				continue
			}
			down := (dx*sdx + dy*sdy) / d // +1 downwind, −1 sunward
			reach := R * (1 + 0.45*down)
			if d > reach {
				continue
			}
			dens := 0.85 / (1 + 1.4*math.Pow(d/coma, 1.5)) * smoothstep(reach, reach*0.55, d)
			if hash01(x*131+y*7, 1005) < dens {
				ink := inkMid
				if d < coma*0.9 {
					ink = inkNear
				}
				c.set(x, y, ink)
			}
		}
	}
	// Jets: fans of gas thrown sunward from active spots, curling as the nucleus turns. Each
	// lap the nucleus has its own active spots: how many, how far apart, how they curl and
	// sway (they change round aphelion, where the coma is smallest).
	c.use(matCometComa)
	spin := t * 0.05
	lap, _ := cometLap(st)
	jets := [...]int{3, 4, 3}[st.pick(1022, lap, 3)]
	apart := 0.7 * (1 + float64(0.2*st.vary(1023, lap)))
	curl := 0.45 * (1 + float64(0.3*st.vary(1024, lap)))
	sway := 0.35 * (1 + float64(0.3*st.vary(1025, lap)))
	nightSalt, fanSalt := astroLoopSalt(st, 1011, lap), astroLoopSalt(st, 1012, lap)
	for jet := 0; jet < jets; jet++ {
		base := math.Atan2(-sdy, -sdx) + (float64(jet)-float64(jets-1)/2)*apart + sway*math.Sin(spin+float64(jet)*2.1)
		if hash01(jet+int(spin/(2*math.Pi)), nightSalt) < 0.25 {
			continue // this spot has turned to the night side
		}
		for s := 1.5; s < coma*2.4; s += 0.7 {
			a := base + s/coma*curl // curl
			w := s * 0.28           // the fan opens out
			for k := -2.0; k <= 2; k++ {
				if k != 0 && hash01(int(s*10)+jet*97+int(k)*13, fanSalt) < 0.35+0.12*math.Abs(k)+0.25*s/coma/2.4 {
					continue
				}
				x := nx + (math.Cos(a)*s-math.Sin(a)*k*w*0.5)*1.15
				y := ny + math.Sin(a)*s + math.Cos(a)*k*w*0.5
				ink := inkMid
				if s < coma*0.8 && k == 0 {
					ink = inkNear
				}
				c.set(roundInt(x), roundInt(y), ink)
			}
		}
	}
	// The nucleus inside its bright inner coma.
	c.disc(nx, ny, math.Max(1.2, coma*0.45), inkNear, nil)
	c.disc(nx, ny, 1.1, inkLight, nil)

	// Enter: an outburst — a shell of dust rolling out from the nucleus. Each is its own: how
	// big it grows, and which side of the nucleus gave way, so the shell leans that way,
	// thick on that side and thin on the other.
	if st.event > 0 {
		p := st.eventPhase()
		reach := 0.6 * (1 + float64(0.35*st.vary(1031, ev)))
		rr := 2 + p*g.size*reach
		ink := inkNear
		if p > 0.5 {
			ink = inkMid
		}
		dir := math.Pi * st.vary(1032, ev)
		lean := 0.3 * math.Abs(st.vary(1033, ev))
		ex := nx + float64(math.Cos(dir)*lean*rr*1.2)
		ey := ny + float64(math.Sin(dir)*lean*rr*0.8)
		gapSalt := astroLoopSalt(st, 1006, ev)
		c.use(matCometDust)
		for a := 0.0; a < 2*math.Pi; a += 1.2 / rr {
			gaps := 0.3
			if lean > 0 {
				gaps -= float64(lean * 1.4 * math.Cos(a-dir))
			}
			if hash01(int(a*80), gapSalt) < gaps {
				continue
			}
			c.set(roundInt(ex+math.Cos(a)*rr*1.2), roundInt(ey+math.Sin(a)*rr*0.8), ink)
		}
	}
}

// cometSunClock is the sun's own clock: it runs at the scene's idle pace while nobody types,
// but typing only nudges it, so the sun stays calm while the comet races round.
func cometSunClock(st ambientState) float64 {
	return st.pos*0.3 + st.drift*cometIdleRate
}

const (
	cometSunBreath = 30.0  // a breath of the glow (sun-clock units)
	cometSunTurn   = 360.0 // the spots' rotation
	cometSunSpin   = 900.0 // the corona's slow turn
	cometSunProm   = 220.0 // one prominence's life, rising and falling back
	cometSunReach  = 15.0  // no dot of the sun lies further out than this (in dots)
)

// drawCometSun draws the sun at (sx, sy) at sun-clock ts: a white-gold disc with a pair of
// spots turning across it, a softly breathing, gently boiling glow round it, a crown of rays
// that slowly turns, each ray lengthening and shortening, and now and then a small red
// prominence looping off the limb and sinking back. All phases are wrapped, so a clock that
// has run for days draws the same sun as a fresh one.
func drawCometSun(c *dotCanvas, sx, sy, ts float64) {
	breath := 0.5 - 0.5*math.Cos(2*math.Pi*wrapModF(ts, cometSunBreath)/cometSunBreath)
	core := 4.1 + 0.35*breath
	glow := 7 + 1.2*breath
	boil := ts * 0.035 // value noise: no angle, so it needs no wrapping

	// Rays: eight short streamers of the corona, the crown turning slowly, each ray reaching
	// out and drawing back on its own, brightest at the root and fading as it frays.
	spin := 2 * math.Pi * wrapModF(ts, cometSunSpin) / cometSunSpin
	for i := 0; i < 8; i++ {
		a := float64(i)*math.Pi/4 + spin
		reach := 8 + 3*noise1(boil*0.8+float64(i)*3.7, 1602) // ≤ 11
		for s := core + 1; s < reach; s++ {
			f := (s - core) / (reach - core)
			ink, mat := inkNear, matAstroSun
			switch {
			case f > 0.75:
				ink, mat = inkFar, matSunCorona
			case f > 0.45:
				ink, mat = inkMid, matSunGlow
			}
			c.use(mat)
			c.set(roundInt(sx+math.Cos(a)*s*1.3), roundInt(sy+math.Sin(a)*s*0.9), ink)
		}
	}

	// The glow: a dithered halo whose edge breathes in and out, gently mottled.
	c.use(matSunGlow)
	for y := int(sy - glow - 1); y <= int(sy+glow+1); y++ {
		for x := int(sx - glow - 1); x <= int(sx+glow+1); x++ {
			dx, dy := float64(x)-sx, float64(y)-sy
			r := math.Hypot(dx, dy)
			if r <= core || r > glow {
				continue
			}
			dens := (0.45 + 0.15*breath) * smoothstep(glow, glow-2.5, r)
			dens += 0.25 * (noise2(dx*0.5+boil, dy*0.5-boil*0.6, 1605) - 0.5)
			if dither(x, y, dens) {
				c.set(x, y, inkMid)
			}
		}
	}

	// A prominence: an arch of glowing gas rising off the limb, then sinking back. Most
	// lives have one, at a fresh place on the limb each time.
	life := math.Floor(ts / cometSunProm)
	if k := int(wrapModF(life, 1<<20)); hash01(k, 1606) < 0.75 {
		u := ts/cometSunProm - life
		h := 2.6 * smoothstep(0.05, 0.4, u) * (1 - smoothstep(0.6, 0.95, u))
		if h > 0.3 {
			a0 := hash01(k, 1607) * 2 * math.Pi
			span := 0.22 + 0.16*hash01(k, 1608)
			c.use(matSunProminence)
			for p := 0.0; p <= math.Pi; p += 0.35 {
				a := a0 + span*math.Cos(p)
				r := core + 0.6 + h*math.Sin(p)*(1+0.2*math.Sin(p*2+u*6))
				c.set(roundInt(sx+math.Cos(a)*r*1.15), roundInt(sy+math.Sin(a)*r*0.9), inkNear)
			}
		}
	}

	// The disc, white-gold, with a pair of spots carried across it as the sun turns.
	c.use(matAstroSun)
	c.disc(sx, sy, core, inkLight, nil)
	turn := wrapModF(ts, cometSunTurn) / cometSunTurn
	for s := 0; s < 2; s++ {
		v := (turn - 0.2 - 0.08*float64(s)) / 0.55 // crossing the visible face
		if v <= 0 || v >= 1 {
			continue
		}
		lat := (0.3 - 0.5*float64(s)) * core // the follower sits a little north of the leader
		w := core * math.Sqrt(1-lat*lat/(core*core))
		x := sx - math.Cos(math.Pi*v)*w*0.8
		c.clear(roundInt(x), roundInt(sy+lat))
		if s == 0 && v > 0.2 && v < 0.8 { // the leader is the bigger spot, seen face on mid-disc
			c.clear(roundInt(x)+1, roundInt(sy+lat))
		}
	}
}

// cometReadout: distance from the sun and the countdown to perihelion at the current pace.
func cometReadout(pos, drift, vel float64) string {
	ph := cometPhase(pos, drift)
	nu := keplerNu(ph, cometEcc)
	au := cometPeriAU * (1 + cometEcc) / (1 + cometEcc*math.Cos(nu))
	dist := fmt.Sprintf("%.1f AU", au)
	if au < 2 {
		dist = fmt.Sprintf("%.2f AU", au)
	}
	remaining := (1 - ph) * cometOrbitDots
	perSec := (vel + warpIdleDrift*cometIdleRate) / 0.12
	secs := int(remaining / perSec)
	switch {
	case au < cometPeriAU*1.25 || secs < 1:
		return dist + " · perihelion!"
	case secs > 99*60:
		return dist
	}
	return fmt.Sprintf("%s · perihelion in %d:%02d", dist, secs/60, secs%60)
}

// ---------------------------------------------------------------------------------------
// /pixel saturn: the ringed planet filling the open space right of the chat, seen from ~25°
// above the ring plane so the north pole and its hexagon tip towards us. The globe is an
// oblate spheroid lit by a real sun direction (low over the rings, from the left and a little
// in front), so the rings cast their banded shadow across the globe and the globe's shadow
// falls across the rings behind it. The rings follow their real radii: a translucent grey C
// ring, the bright creamy B ring, the dark Cassini Division, the A ring with the Encke and
// Keeler gaps, and the thin F ring. Titan, orange in its haze, wanders round its (compressed)
// orbit. A little probe dives through the Cassini Division; typing flies it (and turns the
// rings, inner ones faster), and Enter is its camera flash, which catches the B ring's spokes.

const (
	saturnProbeDots = 900.0 // time per probe pass
	saturnIdleRate  = 4.0
	saturnTilt      = 0.42  // sin of the ring opening angle (~25°): the north pole shows
	saturnRoll      = -0.12 // the whole system leans a little
	saturnGap       = 1.99  // Cassini Division radius (planet radii)
	saturnFlat      = 0.902 // polar / equatorial radius
	saturnSunElev   = 0.26  // sun's elevation above the ring plane (radians, north)
	saturnSunAz     = 2.1   // sun's azimuth in the ring plane (0 = right, π/2 = towards us)
	saturnOuter     = 2.34  // outermost ring drawn (the F ring), planet radii

	saturnDotsPerHour = 20.0  // typing per hour of Saturn time
	saturnDayHours    = 10.66 // the globe's rotation
	saturnRingHours   = 4.19  // orbital period at one planet radius (Kepler: × r^1.5)
)

// saturnMoon is a moon of Saturn: real orbit and size (the big moons' distances are drawn
// compressed so they parade close to the planet; the shepherds sit in their real gaps).
type saturnMoon struct {
	name     string
	a        float64 // orbital radius, planet radii
	hours    float64 // orbital period
	km       float64 // radius
	mat      pixelMat
	phase    float64
	shepherd bool
}

var saturnMoons = []saturnMoon{
	{"Pan", 2.217, 13.80, 14, matFlash, 0.4, true},             // in the Encke gap
	{"Daphnis", 2.264, 14.15, 4, matFlash, 2.1, true},          // in the Keeler gap
	{"Prometheus", 2.31, 14.71, 43, matFlash, 3.3, true},       // shepherding the F ring inside…
	{"Pandora", 2.35, 15.08, 41, matFlash, 5.0, true},          // …and outside
	{"Mimas", 3.08, 22.62, 198, matIcyMoon, 0.9, false},        //
	{"Enceladus", 3.95, 32.89, 252, matPulsarCore, 2.6, false}, // the brightest: fresh ice
	{"Tethys", 4.89, 45.31, 531, matPulsarCore, 4.2, false},
	{"Dione", 6.26, 65.69, 561, matIcyMoon, 1.7, false},
	{"Rhea", 8.74, 108.42, 764, matIcyMoon, 3.6, false},
	{"Titan", 20.27, 382.69, 2575, matTitan, 1.35, false},
}

// saturnMoonsFor is the moons as a showing places them (variety.go): at seed 0 the classic
// places; otherwise every moon, Titan included, starts at its own point in its orbit. Draw,
// readout and notes all trace the same moons.
func saturnMoonsFor(seed uint32) []saturnMoon {
	if seed == 0 {
		return saturnMoons
	}
	ms := append([]saturnMoon(nil), saturnMoons...)
	for i := range ms {
		salt := uint32(1129)
		if ms[i].shepherd {
			salt = 1124
		}
		ms[i].phase += float64(math.Pi * varyJitter(seed, salt, i))
	}
	return ms
}

// at is the moon's ring-plane position (a along screen-right, m towards us) at hour h.
func (sm saturnMoon) at(h float64) (a, m float64) {
	d := sm.a
	if !sm.shepherd {
		d = 2.55 + 0.8*math.Log(sm.a/3.08)
	}
	lam := sm.phase + 2*math.Pi*h/sm.hours // prograde: right, front, left, behind
	return math.Cos(lam) * d, math.Sin(lam) * d
}

// radius is the moon's drawn radius in dots (sizes exaggerated, proportions kept).
func (sm saturnMoon) radius(g saturnGeom) float64 {
	return math.Max(1.6, g.rp*0.075*math.Pow(sm.km/2575, 0.5))
}

// screen maps view coordinates (planet radii, before the roll) to the canvas.
func (g saturnGeom) screen(X, Y float64) (float64, float64) {
	px, py := X*g.rp*1.15, Y*g.rp
	rc, rs := math.Cos(saturnRoll), math.Sin(saturnRoll)
	return g.cx + px*rc - py*rs, g.cy + px*rs + py*rc
}

type saturnGeom struct {
	cx, cy, rp float64
}

func saturnFrame(c *dotCanvas, an spaceAnchor) saturnGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	openH := an.bottom - an.top
	reach := saturnOuter*1.15 + 0.04 // the F ring's right tip, in planet radii
	if an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		// As big as the black hole: the globe fills the open column right of the prose (where
		// the hole's core sits) and the rings sweep out past the screen's edge and behind the
		// text, like a close flyby.
		rp := clampF(math.Min(an.r*0.8, openH*0.38), 10, 160)
		return saturnGeom{cx: an.cx - an.r*0.12, cy: an.top + openH*0.52, rp: rp}
	}
	rp := clampF(math.Min(w*0.12, (bottom-top)*0.24), 10, 60)
	cx := math.Max(w-reach*rp-2, math.Min(reach*rp+2, w/2))
	return saturnGeom{cx: cx, cy: top + (bottom-top)*0.55, rp: rp}
}

// saturnRing is the ring system at r planet radii: optical depth (0 = empty), brightness (the
// share of dots lit) and material. Radii follow the real rings.
type saturnRing struct {
	tau, bright float64
	mat         pixelMat
}

func ringAt(r float64) saturnRing {
	in := func(a, b float64) bool { return r >= a && r < b }
	switch {
	case r < 1.239 || r > 2.34:
		return saturnRing{}
	case in(2.318, 2.334): // F ring: a thin bright strand
		return saturnRing{0.1, 0.55, matRingA}
	case r >= 2.267:
		return saturnRing{}
	case in(1.239, 1.527): // C ring: dusky, translucent, with plateaus and the Maxwell gap
		if in(1.446, 1.456) || in(1.288, 1.296) {
			return saturnRing{}
		}
		tau, b := 0.08, 0.2
		if in(1.35, 1.36) || in(1.39, 1.41) || in(1.46, 1.47) || in(1.49, 1.51) {
			tau, b = 0.35, 0.38 // plateaus
		}
		return saturnRing{tau, b, matRingC}
	case in(1.527, 1.64): // inner B ring
		return saturnRing{1.2, 0.62, matRingA}
	case in(1.64, 1.905): // B ring core: the brightest, most opaque
		return saturnRing{3.5, 0.9, matRingBright}
	case in(1.905, 1.951): // outer B ring
		return saturnRing{2.2, 0.8, matRingBright}
	case in(1.951, 2.025): // Cassini Division: dark, with faint ringlets
		if r < 1.962 {
			return saturnRing{} // the Huygens gap
		}
		return saturnRing{0.1, 0.1, matRingC}
	case in(2.212, 2.222): // Encke gap
		return saturnRing{}
	case in(2.255, 2.267): // Keeler gap
		if r < 2.262 {
			return saturnRing{}
		}
	}
	// A ring: a little greyer and less dense than the B ring, brighter past the Encke gap.
	b := 0.62
	if r > 2.22 {
		b = 0.68
	}
	return saturnRing{0.6, b, matRingA}
}

// saturnProbe is the probe's position and its progress (0..1) along its dive. In a varied
// showing each dive (each lap of t) threads the Cassini Division at a different point on
// the near side of the rings, coming in at a slightly different angle; the timing, and so
// the readout and the notes, never change.
func (g saturnGeom) probe(pos, drift float64, seed uint32) (x, y, s float64) {
	t := (pos+drift*saturnIdleRate)/saturnProbeDots + 0.3
	s = t - math.Floor(t)
	lap := int(math.Floor(t))
	// Crossing point: the Cassini Division on the front-right of the rings.
	gx, gy := g.ringPoint(saturnGap, 0.55+float64(0.28*varyJitter(seed, 1120, lap)))
	k := math.Min(g.rp, 50)
	x0, y0 := gx-k*3.2, gy-k*2.4
	if seed != 0 { // the approach turns a little either way, and is a little longer or shorter
		turn, reach := 0.3*varyJitter(seed, 1121, lap), 1+float64(0.15*varyJitter(seed, 1122, lap))
		ct, stn := math.Cos(turn), math.Sin(turn)
		dx, dy := float64(k*3.2)*reach, float64(k*2.4)*reach
		x0, y0 = gx-(float64(dx*ct)-float64(dy*stn)), gy-(float64(dx*stn)+float64(dy*ct))
	}
	x = x0 + (gx-x0)*s*2
	y = y0 + (gy-y0)*s*2
	return x, y, s
}

// ringPoint is the screen position of ring radius r (planet radii) at angle theta
// (theta > 0 is the near side).
func (g saturnGeom) ringPoint(r, theta float64) (float64, float64) {
	x, y := math.Cos(theta)*r*g.rp*1.15, math.Sin(theta)*r*g.rp*saturnTilt
	cr, sr := math.Cos(saturnRoll), math.Sin(saturnRoll)
	return g.cx + x*cr - y*sr, g.cy + x*sr + y*cr
}

// saturnView is the 3-D frame: x right, y down, z towards the viewer, in planet radii, before
// the on-screen roll. The pole (north) tips towards us by the ring opening angle.
type saturnView struct {
	sB, cB     float64    // opening angle
	sa, sm, sn float64    // the sun in ring-plane terms: along e1, along e2 (towards us), along the pole
	sun        [3]float64 // the sun in view terms
}

func newSaturnView() saturnView {
	v := saturnView{sB: saturnTilt, cB: math.Sqrt(1 - saturnTilt*saturnTilt)}
	ce := math.Cos(saturnSunElev)
	v.sa, v.sm, v.sn = ce*math.Cos(saturnSunAz), ce*math.Sin(saturnSunAz), math.Sin(saturnSunElev)
	// e1 = (1,0,0), e2 = (0,sB,cB), N = (0,-cB,sB).
	v.sun = [3]float64{v.sa, v.sm*v.sB - v.sn*v.cB, v.sm*v.cB + v.sn*v.sB}
	return v
}

// globe intersects the view ray through (X, Y) with the spheroid: the near surface's z, its
// ring-plane coordinates (a along e1, m along e2, n along the pole), and whether it hit.
func (v saturnView) globe(X, Y float64) (z, a, m, n float64, ok bool) {
	f2 := saturnFlat * saturnFlat
	A := v.cB*v.cB + v.sB*v.sB/f2
	B := 2 * Y * v.sB * v.cB * (1 - 1/f2)
	C := Y*Y*(v.sB*v.sB+v.cB*v.cB/f2) + X*X - 1
	d := B*B - 4*A*C
	if d < 0 {
		return 0, 0, 0, 0, false
	}
	z = (-B + math.Sqrt(d)) / (2 * A)
	return z, X, Y*v.sB + z*v.cB, -Y*v.cB + z*v.sB, true
}

// inShadow reports whether the planet blocks the sun from the ring-plane point (a, m).
func (v saturnView) inShadow(a, m float64) bool {
	f2 := saturnFlat * saturnFlat
	A := v.sa*v.sa + v.sm*v.sm + v.sn*v.sn/f2
	B := 2 * (a*v.sa + m*v.sm)
	C := a*a + m*m - 1
	return B < 0 && B*B-4*A*C >= 0
}

func drawSaturnField(c *dotCanvas, an spaceAnchor, st ambientState) {
	g := saturnFrame(c, an)
	t := st.pos + st.drift*saturnIdleRate
	hours := t / saturnDotsPerHour
	rot := 2 * math.Pi * hours / saturnDayHours // how far the globe has turned
	v := newSaturnView()
	drawBackdropStars(c, st.mix(1101), 0.0015)
	// The showing's small details (variety.go): the moons' places (saturnMoonsFor), the
	// spokes' count and phase, the storms' longitudes and the ring clumps.
	spokeN := 7 + float64([]int{0, 1, -1}[st.pick(1123, 0, 3)])
	spokePh := float64(math.Pi * st.vary(1123, 1))
	stormLon := float64(math.Pi * st.vary(1123, 2))
	clumps := st.mix(1103)

	// The big moons' positions, for the shadows they cast on the globe.
	type moonShadow struct{ a, m, r float64 }
	var shadows []moonShadow
	moons := saturnMoonsFor(st.seed)
	for _, sm := range moons {
		if !sm.shepherd {
			a, m := sm.at(hours)
			shadows = append(shadows, moonShadow{a, m, sm.radius(g) / g.rp})
		}
	}

	// The ring profile, sampled once per frame (ringlets included), indexed by radius.
	const rLo, rHi, nProf = 1.2, 2.36, 1400
	var prof [nProf]saturnRing
	encke := math.Max(0.005, 0.8/(1.15*g.rp)) // the Encke gap, at least a dot wide on the ansae
	for i := range prof {
		r := rLo + (rHi-rLo)*float64(i)/nProf
		p := ringAt(r)
		if math.Abs(r-2.217) < encke {
			p = saturnRing{}
		}
		if p.tau > 0 {
			// Fine ringlets: hundreds of narrow ripples in brightness.
			p.bright *= 0.72 + 0.5*noise1(r*70, 1102)*(0.6+0.4*noise1(r*9, 1108))
		}
		prof[i] = p
	}
	profAt := func(r float64) saturnRing {
		i := int((r - rLo) / (rHi - rLo) * nProf)
		if i < 0 || i >= nProf {
			return saturnRing{}
		}
		return prof[i]
	}

	cr, sr := math.Cos(-saturnRoll), math.Sin(-saturnRoll)
	ex := saturnOuter*1.15*g.rp + 3
	ey := saturnOuter*saturnTilt*g.rp + math.Abs(sr)*ex + 3
	spokes := st.event > 0
	spokeActivity := 0.5 + 0.5*math.Sin(hours*0.37) // spokes come and go
	spokeBase := spokeActivity
	if spokes {
		spokeActivity = 1
	}
	// In a varied showing each Enter's flash catches the spokes along its own arc of the ring
	// (on the near side), and its own burst of rays.
	ek := st.eventKey()
	spokeArc := math.Pi/2 + float64(1.1*st.vary(1125, ek))
	f2 := saturnFlat * saturnFlat
	for y := int(g.cy - ey); y <= int(g.cy+ey); y++ {
		if y < 0 || y >= c.h {
			continue
		}
		for x := int(g.cx - ex); x <= int(g.cx+ex); x++ {
			if x < 0 || x >= c.w {
				continue
			}
			dx, dy := float64(x)-g.cx, float64(y)-g.cy
			lx, ly := dx*cr-dy*sr, dx*sr+dy*cr // undo the roll
			X, Y := lx/1.15/g.rp, ly/g.rp

			// The ring plane under this dot.
			rm := Y / v.sB
			rr := math.Sqrt(X*X + rm*rm)
			var ring saturnRing
			zr := 0.0
			if rr > rLo && rr < rHi {
				ring = profAt(rr)
				zr = Y * v.cB / v.sB
			}
			var zp, pa, pm, pn float64
			hit := false
			if X*X+Y*Y <= 1 { // the globe lies inside the unit disc
				zp, pa, pm, pn, hit = v.globe(X, Y)
			}
			if !hit && ring.tau == 0 {
				continue
			}
			front := ring.tau > 0 && (!hit || zr > zp)
			h := hash01(x*7919+y*31, 1104)

			if front {
				// Lit face of the rings; the planet's shadow, and spokes on the flash.
				b := ring.bright
				theta := math.Atan2(rm, X)
				// Clumps and wakes orbiting at Kepler speed — inner ringlets lap outer ones.
				phi := theta - 2*math.Pi*hours/(saturnRingHours*rr*math.Sqrt(rr))
				b *= 0.78 + 0.44*noise2(math.Cos(phi)*6+rr*14, math.Sin(phi)*6, clumps)
				if v.inShadow(X, rm) {
					b = 0
				}
				// Spokes: dark radial wedges over the B ring, turning with the planet itself.
				if rr > 1.62 && rr < 1.92 {
					sp := math.Sin((theta-rot)*spokeN + 2*noise1(rr*3, st.mix(1111)) + spokePh)
					if sp > 0.84 {
						act := spokeActivity
						if spokes && st.seed != 0 {
							off := math.Abs(math.Remainder(theta-spokeArc, 2*math.Pi))
							act = spokeBase + float64((1-spokeBase)*(1-smoothstep(0.6, 1.2, off)))
						}
						b *= 1 - 0.65*act*smoothstep(0.84, 0.95, sp)
					}
				}
				if dither(x, y, b) {
					ink := inkMid
					if ring.mat == matRingBright {
						ink = inkNear
					}
					c.use(ring.mat)
					c.set(x, y, ink)
					continue
				}
				// Between ring particles we see whatever is behind, dimmed by the ring.
				see := math.Exp(-ring.tau / v.sB)
				if !hit || hash01(x*131+y*977, 1109) > see {
					c.clear(x, y)
					continue
				}
			}
			if !hit {
				continue
			}

			// The globe: lit by the sun, shaded by the rings' shadow, banded by latitude.
			nx, ny, nz := pa, pm, pn/f2
			nl := math.Sqrt(nx*nx + ny*ny + nz*nz)
			// Back to view terms for the lighting and the limb.
			wx := nx / nl
			wy := (ny*v.sB - nz*v.cB) / nl
			wz := (ny*v.cB + nz*v.sB) / nl
			light := wx*v.sun[0] + wy*v.sun[1] + wz*v.sun[2]
			sinLat := nz / nl
			if light <= 0 {
				// Night side: faint ringshine on the northern half, then dark.
				if sinLat > 0.05 && h < 0.07 {
					c.use(matSaturnNight)
					c.set(x, y, inkFar)
				} else {
					c.clear(x, y)
				}
				continue
			}
			// Moons' shadows: black dots where a moon blocks the sun.
			shaded := false
			for _, ms := range shadows {
				dxs, dys, dzs := ms.a-pa, ms.m-pm, -pn
				s := dxs*v.sa + dys*v.sm + dzs*v.sn
				if s > 0 && dxs*dxs+dys*dys+dzs*dzs-s*s < ms.r*ms.r {
					shaded = true
					break
				}
			}
			if shaded {
				c.clear(x, y)
				continue
			}
			// The rings' shadow: follow the sunbeam from here to the ring plane.
			if pn < 0 {
				tt := -pn / v.sn
				sa, sm := pa+tt*v.sa, pm+tt*v.sm
				if q := profAt(math.Sqrt(sa*sa + sm*sm)); q.tau > 0 {
					light *= math.Exp(-q.tau / v.sn * 0.5)
				}
			}
			// Limb darkening and the soft terminator.
			d := math.Sqrt(light) * (0.62 + 0.38*math.Sqrt(math.Max(wz, 0)))
			lat := math.Asin(clampF(sinLat, -1, 1)) * 180 / math.Pi
			mat := matSaturn
			// Bands: a bright equatorial zone, darker equatorial belts, then alternating
			// temperate bands that wobble a little with longitude.
			lon := math.Atan2(pm, pa) - rot // longitude in the turning cloud deck
			wob := lat + 1.2*math.Sin(lon*3)
			if lat > 44 && lat < 50 {
				wob += 1.5 * math.Sin(lon*9) // the "ribbon": a wavy jet at 47°N
			}
			switch al := math.Abs(wob); {
			case al < 9:
				mat = matSaturnZone
			case al < 20:
				mat, d = matSaturnBand, d*0.86
			case al < 27:
				mat = matSaturn
			case al < 33:
				mat, d = matSaturnBand, d*0.9
			case al < 42:
				mat = matSaturnZone
			case al < 47:
				mat, d = matSaturnBand, d*0.9
			case al < 60:
				mat = matSaturn
			}
			// Fine streaks inside the bands.
			d *= 0.9 + 0.2*noise1(wob*0.9, 1105)
			// Storms turning with the planet: a Great White Spot at 40°N trailing a bright
			// streak, and small dark ovals at 38°S.
			gws := math.Remainder(lon-1.0-stormLon, 2*math.Pi)
			switch {
			case math.Abs(gws) < 0.35 && math.Abs(lat-40) < 4.5*(1-gws*gws/0.1225):
				mat, d = matSaturnZone, math.Min(1, d*1.35)
			case gws > 0.35 && gws < 1.6 && math.Abs(lat-40) < 2.2:
				mat, d = matSaturnZone, math.Min(1, d*1.12)
			}
			for _, ol := range []float64{0.5, 2.6, 4.4} {
				if math.Hypot(math.Remainder(lon-ol+stormLon, 2*math.Pi)/0.13, (lat+38)/2.2) < 1 {
					mat, d = matSaturnShade, d*0.6
				}
			}
			// The north polar hexagon, its dark rim, and the vortex at the pole.
			if lat > 60 {
				colat := 90 - lat
				psi := lon                                  // the hexagon turns with the planet
				seg := wrapModF(psi, math.Pi/3) - math.Pi/6 // psi grows without bound as the planet turns
				hex := 13.5 * math.Cos(math.Pi/6) / math.Cos(seg)
				switch {
				case colat < 2.2:
					mat, d = matSaturnShade, d*0.55
				case math.Abs(colat-hex) < 1.8:
					mat, d = matSaturnShade, d*0.5
				case colat < hex:
					mat = matSaturnPole
				default:
					mat = matSaturnBand
				}
			}
			if light < 0.22 {
				mat = matSaturnShade
			}
			if dither(x, y, d) {
				ink := inkFar
				if d > 0.3 {
					ink = inkMid
				}
				c.use(mat)
				c.set(x, y, ink)
			} else {
				c.clear(x, y)
			}
		}
	}

	// The moons in the ring plane — hidden while the globe is in front of them. Shepherds
	// are bright specks in their gaps; the big moons are sunlit discs.
	for _, sm := range moons {
		ma, mm := sm.at(hours)
		X, Y, Z := ma, mm*v.sB, mm*v.cB
		if zp, _, _, _, hit := v.globe(X, Y); hit && Z < zp {
			continue
		}
		px, py := g.screen(X, Y)
		if sm.shepherd {
			c.use(sm.mat)
			c.set(roundInt(px), roundInt(py), inkLight)
			continue
		}
		tr := sm.radius(g)
		c.use(sm.mat)
		for yy := int(py - tr - 1); yy <= int(py+tr+1); yy++ {
			for xx := int(px - tr*1.2 - 1); xx <= int(px+tr*1.2+1); xx++ {
				ux, uy := (float64(xx)-px)/1.15/tr, (float64(yy)-py)/tr
				q := ux*ux + uy*uy
				if q > 1 {
					continue
				}
				uz := math.Sqrt(1 - q)
				lit := ux*v.sun[0] + uy*v.sun[1] + uz*v.sun[2]
				switch {
				case lit > 0.75:
					c.set(xx, yy, inkLight) // the sunlit highlight
				case lit > -0.15:
					c.set(xx, yy, inkNear)
				}
			}
		}
	}

	// The probe: a bright point with a short trail, diving through the Cassini Division.
	px, py, s := g.probe(st.pos, st.drift, st.seed)
	if s < 0.75 {
		c.use(matWarpMid)
		for k := 1; k <= 9; k++ {
			tx, ty, ts := g.probe(st.pos-float64(k)*5, st.drift, st.seed)
			if ts > s {
				break // the previous pass: the trail starts fresh with each dive
			}
			ink := inkMid
			if k > 5 {
				ink = inkFar
			}
			c.set(roundInt(tx), roundInt(ty), ink)
		}
		c.use(matFlash)
		c.disc(px, py, 1.4, inkLight, nil)
		if math.Abs(s-0.5) < 0.03 { // the moment it threads the gap
			for _, d := range [][2]float64{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				for k := 2.0; k < 7; k++ {
					c.set(roundInt(px+d[0]*k*1.4), roundInt(py+d[1]*k), inkNear)
				}
			}
		}
		if st.event > 0 { // camera flash
			f := math.Sin(st.eventPhase() * math.Pi)
			if st.seed == 0 {
				c.disc(px, py, 1+4*f, inkLight, func(x, y int) bool { return (x+y)%2 == 0 })
			} else {
				c.disc(px, py, 1+float64((4+1.5*st.vary(1126, ek))*f), inkLight, func(x, y int) bool { return (x+y)%2 == 0 })
				rays := 4 + 2*st.pick(1127, ek, 3)
				turn := math.Pi * st.vary(1128, ek)
				for i := 0; i < rays; i++ {
					a := turn + 2*math.Pi*float64(i)/float64(rays)
					ca, sa := math.Cos(a), math.Sin(a)
					for k := 2.0; k < 3+7*f; k++ {
						c.set(roundInt(px+float64(ca*k*1.4)), roundInt(py+float64(sa*k)), inkNear)
					}
				}
			}
		}
	}
}

// saturnMoonEvent is what a big moon is doing at hour h, if anything notable: its shadow on
// the globe, crossing in front of it, or hidden behind it.
func saturnMoonEvent(h float64, seed uint32) string {
	v := newSaturnView()
	f2 := saturnFlat * saturnFlat
	var shadow, transit, hidden string
	for _, sm := range saturnMoonsFor(seed) {
		if sm.shepherd {
			continue
		}
		ma, mm := sm.at(h)
		X, Y, Z := ma, mm*v.sB, mm*v.cB
		zp, _, _, _, hit := v.globe(X, Y)
		switch {
		case hit && Z > zp && transit == "":
			transit = sm.name + " crossing Saturn"
		case hit && Z < zp && hidden == "":
			hidden = sm.name + " behind Saturn"
		}
		// Its shadow: follow the sunbeam back from the moon to the globe's sunlit face.
		A := v.sa*v.sa + v.sm*v.sm + v.sn*v.sn/f2
		B := -2 * (ma*v.sa + mm*v.sm)
		C := ma*ma + mm*mm - 1
		if d := B*B - 4*A*C; d >= 0 && shadow == "" {
			if s := (-B - math.Sqrt(d)) / (2 * A); s > 0 {
				hm, hn := mm-s*v.sm, -s*v.sn
				if hm*v.cB+hn*v.sB > 0 { // on the side facing us
					shadow = sm.name + "'s shadow on Saturn"
				}
			}
		}
	}
	for _, e := range []string{shadow, transit, hidden} {
		if e != "" {
			return e
		}
	}
	return ""
}

// saturnReadout: the probe threading the rings, a moon event, or the probe's progress.
func saturnReadout(pos, drift, vel float64, seed uint32) string {
	t := (pos+drift*saturnIdleRate)/saturnProbeDots + 0.3
	s := t - math.Floor(t)
	if math.Abs(s-0.5) < 0.03 {
		return "through the Cassini Division!"
	}
	if e := saturnMoonEvent((pos+drift*saturnIdleRate)/saturnDotsPerHour, seed); e != "" {
		return e
	}
	if s > 0.5 {
		return "outbound"
	}
	remaining := (0.5 - s) * saturnProbeDots
	perSec := (vel + warpIdleDrift*saturnIdleRate) / 0.12
	secs := int(remaining / perSec)
	if secs > 99*60 {
		return "inbound"
	}
	return fmt.Sprintf("ring-plane crossing in %d:%02d", secs/60, secs%60)
}

// ---------------------------------------------------------------------------------------
// /pixel earth: the view from orbit — Earth's curved edge along the bottom of the screen,
// oceans, land and clouds scrolling past on the day side under a layered limb (a bright haze,
// a thin blue band fading to black), the sun glinting off the open ocean below the sub-solar
// point; then through the terminator, where the limb turns red and orange and the clouds
// catch the sunset, into night: city lights strung along the coasts and clumped into metro
// areas, a green airglow line and aurora curtains on the horizon, the stars coming out (the
// sunlit Earth drowns them by day), and a sunrise flare on the limb each time we come back
// round. The space station drifts overhead. Typing flies the orbit; Enter sets off lightning
// in the clouds below.

const (
	earthOrbitDots = 3000.0 // time per 92-minute orbit (dots of typing)
	earthIdleRate  = 5.0
	earthOrbitMin  = 92.0
	earthStart     = 0.18
)

type earthGeom struct {
	ex, ey, R float64 // the planet's centre (far below the screen) and radius
	span      float64 // screen dots per orbit of surface travel
}

func earthFrame(c *dotCanvas, an spaceAnchor) earthGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	R := w * 1.25
	limb := bottom - (bottom-top)*0.32
	return earthGeom{ex: an.cx, ey: limb + R, R: R, span: w * 4}
}

func (g earthGeom) limbY(x float64) float64 {
	dx := x - g.ex
	if math.Abs(dx) >= g.R {
		return math.Inf(1)
	}
	return g.ey - math.Sqrt(g.R*g.R-dx*dx)
}

// earthOrbit is the orbital phase (0..1): day for the first half, night for the second, at
// the screen point x.
func (g earthGeom) sunPhase(o, x, depth float64) float64 {
	s := o + (x-g.ex)/g.span + depth*0.0009 // the terminator curves away towards the limb
	return s - math.Floor(s)
}

func earthOrbitAt(pos, drift float64) float64 {
	return (pos+drift*earthIdleRate)/earthOrbitDots + earthStart
}

func drawEarthField(c *dotCanvas, an spaceAnchor, st ambientState) {
	g := earthFrame(c, an)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	o := earthOrbitAt(st.pos, st.drift)
	scroll := o * g.span
	// The atmosphere's layers: a few dots each, thicker on taller screens, so each one still
	// spans a terminal cell and keeps its colour.
	layer := clampF((bottom-top)*0.018, 2, 5)

	// terminator returns the signed distance (in orbit phase) from the nearest terminator at
	// sun phase sp: > 0 on the day side, < 0 by night.
	terminator := func(sp float64) float64 {
		d := math.Min(math.Abs(sp-0.5), math.Min(sp, 1-sp))
		if sp < 0.5 {
			return d
		}
		return -d
	}

	// Stars: only over the night side — the sunlit Earth drowns them out.
	n := int(float64(c.w*c.h) * 0.0016)
	for i := 0; i < n; i++ {
		fx, fy := hash01(i, st.mix(1201))*float64(c.w), hash01(i, st.mix(1214))*float64(c.h)
		if fy > g.limbY(fx)-layer*3.2 {
			continue
		}
		dark := smoothstep(0.02, 0.09, -terminator(g.sunPhase(o, fx, 0)))
		if hash01(i, 1215) >= dark {
			continue
		}
		ink, mat := inkFar, matWarpFar
		if hash01(i, 1216) < 0.2 {
			ink, mat = inkMid, matWarpMid
		}
		c.use(mat)
		c.set(int(fx), int(fy), ink)
	}

	surfV := func(x, y float64) float64 { return math.Pow(math.Max(0, y-g.limbY(x)), 0.75) * 2.2 }
	// Each showing flies over a different stretch of the world, under different weather
	// (variety.go): the land, the clouds and the cities are reseeded. The orbit itself, and so
	// sunrise, sunset and the glint, keep their timing.
	landS, cloudS, clumpS, clumpS2 := st.mix(1205), st.mix(1206), st.mix(1212), st.mix(1217)
	landG := newNoiseGrid(c.w, c.h, func(x, y float64) float64 {
		return noise2((x+scroll)*0.016, surfV(x, y)*0.05, landS)
	})
	cloudG := newNoiseGrid(c.w, c.h, func(x, y float64) float64 {
		return noise2((x+scroll)*0.03+o*3, surfV(x, y)*0.09, cloudS)
	})
	// Where people live: metro clumps, evaluated lazily (only on night-side land).
	clumpG := newNoiseGrid(c.w, c.h, func(x, y float64) float64 {
		v := surfV(x, y)
		return 0.6*noise2((x+scroll)*0.055, v*0.16, clumpS) + 0.4*noise2((x+scroll)*0.14, v*0.4, clumpS2)
	})

	// Sunglint: the sun's reflection off the ocean below the sub-solar point.
	ds := 0.25 - (o - math.Floor(o))
	ds -= math.Floor(ds + 0.5)
	gx := g.ex + ds*g.span
	gly := g.limbY(gx)
	gd := (bottom - gly) * 0.42
	gy := gly + gd
	grx, gry := g.span*0.03, math.Max(gd*0.45, 3)
	glint := func(x, y float64) float64 {
		if math.IsInf(gly, 1) {
			return 0
		}
		qx, qy := (x-gx)/grx, (y-gy)/gry
		return math.Exp(-qx*qx - qy*qy)
	}

	for x := 0; x < c.w; x++ {
		fx := float64(x)
		ly := g.limbY(fx)
		if math.IsInf(ly, 1) || ly > bottom+1 {
			continue
		}
		sd := terminator(g.sunPhase(o, fx, 0))
		dayness := smoothstep(-0.015, 0.03, sd)
		tw := 1 - smoothstep(0.004, 0.05, math.Abs(sd-0.008)) // twilight glow, centred just on the day side
		u := fx + scroll
		lyi := roundInt(ly)

		// The limb, layer by layer from the ground up: by day a bright haze, the blue
		// atmosphere and the deep blue fading into black; at the terminator red and orange
		// under the blue; by night only the green airglow line, and the aurora.
		hb := hash01(x*131, 1218)
		for k := 1; float64(k) <= layer*3; k++ {
			fk := float64(k)
			hk := hash01(x*7907+k*31, 1219)
			tw := tw + (hash01(x*7907+k*31, 1220)-0.5)*0.3 // ragged edges between the layers
			var mat pixelMat
			ink, dens := inkMid, 0.0
			switch {
			case tw > 0.3 && fk <= layer*0.7:
				mat, ink, dens = matLimbRed, inkNear, tw
				if tw < 0.6 {
					mat = matLimbOrange
				}
			case tw > 0.3 && fk <= layer*1.4:
				mat, ink, dens = matLimbOrange, inkNear, tw*0.9
				if tw < 0.6 {
					mat = matDiskWarm
				}
			case tw > 0.45 && fk <= layer*2:
				mat, ink, dens = matDiskWarm, inkMid, tw*0.7
			case fk <= layer:
				mat, ink, dens = matAtmoHaze, inkNear, 0.95*dayness
			case fk <= layer*2:
				mat, ink, dens = matAtmo, inkMid, (0.85-0.3*(fk-layer)/layer)*dayness
			default:
				mat, ink, dens = matAtmoDeep, inkFar, (0.45-0.4*(fk-2*layer)/layer)*dayness
			}
			if hk < dens {
				c.use(mat)
				c.set(x, lyi-k, ink)
			}
		}
		night := smoothstep(0.01, 0.06, -sd)
		if night > 0 {
			c.use(matAirglow)
			if x%2 == 0 && hb < night {
				c.set(x, roundInt(ly-layer*1.6), inkFar)
			}
			// Aurora curtains rising off the horizon, deeper into the night.
			a := noise1(u*0.012+st.drift*0.01, st.mix(1202))
			deep := smoothstep(0.035, 0.12, -sd)
			if a > 0.5 && x%2 == 0 && deep > 0 {
				h := (6 + 22*(a-0.5)*2*noise1(u*0.07+st.pos*0.02, st.mix(1203))) * deep * (layer / 3)
				base := ly - layer*1.6 - 2
				for k := 0.0; k < h; k++ {
					if hash01(x*977+int(k), 1204) > 0.55 {
						continue
					}
					mat, ink := matAuroraGreen, inkMid
					if k > h*0.65 {
						mat, ink = matAuroraViolet, inkFar
					}
					c.use(mat)
					c.set(x, roundInt(base-k), ink)
				}
			}
		}

		// The surface below the limb, foreshortened towards the edge.
		for y := int(math.Ceil(ly)); y <= int(bottom); y++ {
			fy := float64(y)
			depth := fy - ly
			ssd := terminator(g.sunPhase(o, fx, depth))
			day := ssd > 0
			lv := landG.at(x, y)
			land := lv > 0.6
			cloud := cloudG.at(x, y) > 0.63
			h := hash01(x*7919+y, 1207)
			lit := 0.35 + 0.65*smoothstep(0, 0.035, ssd) // dimming towards the terminator
			haze := 1 - smoothstep(0, layer*2.5, depth)  // more air to look through near the limb
			switch {
			case day && cloud:
				if h < 0.6*lit {
					mat := matEarthCloud
					if ssd < 0.012 {
						mat = matLimbOrange // clouds catching the sunset
					}
					c.use(mat)
					c.set(x, y, inkNear)
				}
			case day && land:
				if h < 0.42*lit {
					mat := matEarthLand
					if haze > 0.5 {
						mat = matAtmo
					}
					c.use(mat)
					c.set(x, y, inkMid)
				}
			case day:
				if gl := glint(fx, fy) * lit; gl > 0.12 && h < 0.18+0.8*gl {
					// The glint: a warm white core in a silvery sheen on the water.
					mat, ink := matAtmoHaze, inkMid
					switch {
					case gl > 0.82 && h < 0.3:
						mat, ink = matEarthGlint, inkLight
					case gl > 0.5:
						mat, ink = matEarthGlint, inkNear
					}
					c.use(mat)
					c.set(x, y, ink)
				} else if h < (0.2+0.25*haze)*lit {
					mat := matEarthOcean
					if haze > 0.45 {
						mat = matAtmo
					}
					c.use(mat)
					c.set(x, y, inkFar)
				}
			case land && !cloud:
				// City lights: dense along the coasts, in metro clumps, sparse inland.
				coast := 1 - smoothstep(0.6, 0.65, lv)
				metro := smoothstep(0.5, 0.78, clumpG.at(x, y))
				p := 0.015 + 0.55*coast*metro + 0.4*metro*metro
				dim := smoothstep(-0.01, -0.03, ssd) // twilight drowns them
				if h >= p*dim {
					continue
				}
				mat, ink := matEarthCityDim, inkMid
				switch {
				case metro > 0.85 && h < p*0.45:
					mat, ink = matEarthCityCore, inkNear
				case p > 0.18:
					mat, ink = matEarthCity, inkNear
				}
				c.use(mat)
				c.set(x, y, ink)
			case cloud && h < 0.07:
				c.use(matEarthCloud)
				c.set(x, y, inkFar) // moonlit cloud tops
			}
		}
	}

	// Sunrise: a flare on the limb where the terminator crosses back into day.
	sunriseX := g.ex + (1-(o-math.Floor(o)))*g.span
	if sunriseX > g.ex+g.span/2 {
		sunriseX -= g.span
	}
	if sunriseX > -20 && sunriseX < float64(c.w)+20 {
		ly := g.limbY(sunriseX)
		if !math.IsInf(ly, 1) {
			c.use(matAstroSun)
			c.disc(sunriseX, ly-2, 3, inkLight, nil)
			for _, d := range [][2]float64{{1, 0}, {-1, 0}, {0, -1}, {0.7, -0.7}, {-0.7, -0.7}} {
				for k := 3.0; k < 16; k++ {
					ink := inkNear
					if k > 9 {
						ink = inkMid
					}
					c.set(roundInt(sunriseX+d[0]*k*1.5), roundInt(ly-2+d[1]*k), ink)
				}
			}
		}
	}

	// The space station drifting overhead (a little higher or lower each pass, in a varied
	// showing: it changes while the station is off screen).
	iss := (st.pos+st.drift*earthIdleRate)/700 + 0.4
	pass := int(math.Floor(iss))
	iss -= math.Floor(iss)
	ix := float64(c.w) + 20 - iss*(float64(c.w)+40)
	iy := top + float64((bottom-top)*(0.18+float64(0.05*st.vary(1230, pass))))
	if ix > -10 && ix < float64(c.w)+10 {
		c.use(matPulsarCore)
		c.lineF(ix-3, iy, ix+3, iy, inkLight)
		c.use(matISSPanel)
		for _, side := range []float64{-1, 1} {
			c.fillRect(roundInt(ix+side*5-1), roundInt(iy-2), roundInt(ix+side*5+1), roundInt(iy+2), inkNear)
		}
	}

	// Enter: lightning flickering through the clouds below. In a varied showing each Enter
	// has its own count of flashes, and often they bunch in one storm cell.
	if st.event > 0 && st.eventAge()%3 != 2 {
		c.use(matFlash)
		ek := st.eventKey()
		flashes := 4 + []int{0, -1, 1, 2}[st.pick(1231, ek, 4)]
		storm := st.chance(1232, ek, 0.6)
		stormX := float64(c.w) * (0.15 + float64(0.7*hash01(ek, st.mix(1233))))
		for k := 0; k < flashes; k++ {
			bx := float64(c.w) * hash01(int(st.eventPos)+k, st.mix(1209))
			if storm {
				bx = stormX + float64(float64(c.w)*0.14*(hash01(int(st.eventPos)+k, st.mix(1209))-0.5))
			}
			ly := g.limbY(bx)
			if math.IsInf(ly, 1) || ly > bottom-3 {
				continue
			}
			by := ly + 3 + (bottom-ly-3)*hash01(int(st.eventPos)+k, st.mix(1210))
			r := 2.5 + 2.5*hash01(k+st.eventAge(), st.mix(1211))
			c.disc(bx, by, r*1.8, inkNear, func(x, y int) bool { return (x*3+y)%2 == 0 })
			c.disc(bx, by, r, inkLight, nil)
		}
	}
}

// earthReadout: day or night below, and the time to the next sunset or sunrise (orbit
// minutes: a 92-minute orbit).
func earthReadout(pos, drift float64) string {
	o := earthOrbitAt(pos, drift)
	s := o - math.Floor(o)
	if s < 0.5 {
		return fmt.Sprintf("day · sunset in %.0f min", (0.5-s)*earthOrbitMin)
	}
	return fmt.Sprintf("night · sunrise in %.0f min", (1-s)*earthOrbitMin)
}
