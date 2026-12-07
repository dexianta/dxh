package tui

import "math"

// Space scenes drawn behind the whole chat (like warp), anchored in the open area to the
// right of the prose. Everything turns with distance travelled (pixelPos), so typing drives
// the motion and the sky freezes the moment you stop.

// spaceAnchor is where a centred space object sits, in dots: centre and horizontal radius,
// plus the open area's top (the "ceiling", below the floating cards) and bottom (the floor).
type spaceAnchor struct {
	cx, cy, r           float64
	top, bottom         float64 // open area below the floating cards (dots)
	chatTop, chatBottom float64 // the whole chat area (dots), for full-screen scenes
}

// drawBackdropStars scatters a sparse, still field of distant stars.
func drawBackdropStars(c *dotCanvas, salt uint32, density float64) {
	n := int(float64(c.w*c.h) * density)
	for i := 0; i < n; i++ {
		x := int(hash01(i, salt) * float64(c.w))
		y := int(hash01(i, salt+1) * float64(c.h))
		ink, mat := inkFar, matWarpFar
		if hash01(i, salt+2) < 0.18 {
			ink, mat = inkMid, matWarpMid
		}
		c.use(mat)
		c.set(x, y, ink)
	}
}

// ---------------------------------------------------------------------------------------
// /pixel orbit: a little planetary system seen from slightly above. Planets keep Kepler's
// rhythm (inner ones race, outer ones drift), and the whole system turns as you type.

type orbitPlanet struct {
	a     float64 // orbit radius as a fraction of the system radius
	size  float64 // disc radius in dots
	mat   pixelMat
	band  pixelMat // gas-giant band colour (matNone = plain)
	ring  bool
	moon  bool
	phase float64
}

var orbitPlanets = []orbitPlanet{
	{a: 0.20, size: 1.2, mat: matPlanetRock, phase: 0.3},
	{a: 0.33, size: 1.8, mat: matPlanetCream, phase: 2.1},
	{a: 0.47, size: 2.0, mat: matPlanetBlue, moon: true, phase: 4.0},
	{a: 0.61, size: 1.6, mat: matPlanetRust, phase: 5.3},
	{a: 0.83, size: 3.4, mat: matPlanetGas, band: matPlanetBand, ring: true, phase: 1.2},
	{a: 1.00, size: 2.4, mat: matPlanetIce, phase: 3.6},
}

const (
	orbitTilt      = 0.34  // vertical squash of the orbital plane
	orbitTravelDot = 160.0 // dots of travel per radian at the innermost orbit's pace scale
)

// orbitAngle is planet p's angle after `travel` (Kepler: ω ∝ a^-1.5).
func orbitAngle(p orbitPlanet, travel float64) float64 {
	return p.phase + travel*math.Pow(1/p.a, 1.5)
}

// orbitDay reports the blue planet's year and day-of-year for the HUD.
func orbitDay(pos float64) (year, day int) {
	p := orbitPlanets[2]
	turns := (orbitAngle(p, pos/orbitTravelDot) - p.phase) / (2 * math.Pi)
	return int(turns) + 1, int((turns-math.Floor(turns))*365) + 1
}

func drawOrbitField(c *dotCanvas, an spaceAnchor, pos, vel float64, event int) {
	drawBackdropStars(c, 611, 0.0016)
	cx, cy, R := an.cx, an.cy, an.r
	travel := pos / orbitTravelDot
	// Orbits: the far half (upper) is fainter and sparser than the near half.
	for _, p := range orbitPlanets {
		a := p.a * R
		step := 2.2 / a
		c.use(matOrbit)
		for t := 0.0; t < 2*math.Pi; t += step {
			x, y := cx+math.Cos(t)*a, cy+math.Sin(t)*a*orbitTilt
			near := math.Sin(t) > 0
			if !near && wrapMod(int(t/step), 2) == 1 {
				continue
			}
			c.set(roundInt(x), roundInt(y), inkFar)
		}
	}
	// Asteroid belt between the rust world and the giant.
	c.use(matRock)
	for i := 0; i < 70; i++ {
		ra := (0.70 + 0.07*hash01(i, 621)) * R
		t := hash01(i, 622)*2*math.Pi + travel*math.Pow(1/0.72, 1.5)
		c.set(roundInt(cx+math.Cos(t)*ra), roundInt(cy+math.Sin(t)*ra*orbitTilt), inkFar)
	}
	type placed struct {
		p    orbitPlanet
		x, y float64
		t    float64
	}
	var back, front []placed
	for _, p := range orbitPlanets {
		t := orbitAngle(p, travel)
		pl := placed{p, cx + math.Cos(t)*p.a*R, cy + math.Sin(t)*p.a*R*orbitTilt, t}
		if math.Sin(t) < 0 {
			back = append(back, pl)
		} else {
			front = append(front, pl)
		}
	}
	drawPlanet := func(pl placed) {
		p := pl.p
		if p.ring {
			c.use(matRingDust)
			for t := 0.0; t < 2*math.Pi; t += 0.18 {
				if math.Sin(t) < 0 { // far side of the ring sits behind the planet
					c.set(roundInt(pl.x+math.Cos(t)*p.size*2.3), roundInt(pl.y+math.Sin(t)*p.size*0.7), inkMid)
				}
			}
		}
		c.use(p.mat)
		c.disc(pl.x, pl.y, p.size, inkNear, nil)
		if p.band != matNone {
			c.use(p.band)
			c.disc(pl.x, pl.y, p.size, inkNear, func(x, y int) bool { return wrapMod(y, 2) == 0 })
		}
		if p.ring {
			c.use(matRingDust)
			for t := 0.0; t < 2*math.Pi; t += 0.18 {
				if math.Sin(t) >= 0 {
					c.set(roundInt(pl.x+math.Cos(t)*p.size*2.3), roundInt(pl.y+math.Sin(t)*p.size*0.7), inkNear)
				}
			}
		}
		if p.moon {
			mt := pl.t * 9
			c.use(matHero) // a little moon in the harness colour
			c.set(roundInt(pl.x+math.Cos(mt)*5), roundInt(pl.y+math.Sin(mt)*2), inkHero)
		}
	}
	for _, pl := range back {
		drawPlanet(pl)
	}
	// The star: a hot core in a soft dithered corona that breathes with speed.
	rs := math.Max(3, R*0.07)
	glow := rs * (1.9 + math.Min(0.6, vel*0.2))
	c.use(matSunMid)
	c.disc(cx, cy, glow, inkNear, func(x, y int) bool {
		d := math.Hypot(float64(x)-cx, float64(y)-cy) / glow
		return dither(x, y, 0.55*(1-d))
	})
	c.use(matSunHigh)
	c.disc(cx, cy, rs, inkLight, nil)
	for _, pl := range front {
		drawPlanet(pl)
	}
	// Enter: a comet swings through, its tail always pointing away from the star.
	if event > 0 {
		t := float64(pixelEventTicks-event) / pixelEventTicks
		hx := cx - R*1.1 + t*R*2.2
		hy := cy - R*orbitTilt*1.6 + math.Sin(t*math.Pi)*R*orbitTilt*1.4
		dx, dy := hx-cx, hy-cy
		d := math.Hypot(dx, dy)
		if d > 0 {
			c.use(matContrail)
			for k := 1; k <= 14; k++ {
				f := float64(k)
				if dither(int(hx)+k, int(hy), 1-f/15) {
					c.set(roundInt(hx+dx/d*f*1.4), roundInt(hy+dy/d*f*0.7), inkMid)
				}
			}
		}
		c.use(matFlash)
		c.disc(hx, hy, 1.2, inkLight, nil)
	}
}

// ---------------------------------------------------------------------------------------
// /pixel blackhole: an accretion disk swirling around a black shadow, its far side lensed
// up and over the top. Inner gas orbits fastest; typing spins the disk up and smears it
// into streaks, and Enter fires twin jets from the poles.

const (
	holeTilt      = 0.17 // vertical squash of the disk
	holeTravelDot = 70.0 // dots of travel per radian at the inner edge
)

func drawBlackHoleField(c *dotCanvas, an spaceAnchor, pos, vel float64, event int) {
	cx, cy, R := an.cx, an.cy, an.r
	rs := R * 0.2    // shadow radius
	rin := rs * 1.55 // inner edge of the disk
	travel := pos / holeTravelDot
	drawBackdropStars(c, 711, 0.0014)
	// Starlight bends around the hole: clear a lensing halo in the backdrop.
	for y := int(cy - rs*2.2); y <= int(cy+rs*2.2); y++ {
		for x := int(cx - rs*2.6); x <= int(cx+rs*2.6); x++ {
			if math.Hypot((float64(x)-cx)/1.15, float64(y)-cy) < rs*2.1 {
				c.clear(x, y)
			}
		}
	}
	diskMat := func(r float64, approaching bool) (uint8, pixelMat) {
		t := (r - rin) / (R - rin)
		if approaching {
			t -= 0.2 // Doppler beaming: the side coming towards us runs hotter
		}
		switch {
		case t < 0.1:
			return inkLight, matDiskHot
		case t < 0.5:
			return inkNear, matDiskWarm
		default:
			return inkMid, matDiskCool
		}
	}
	n := int(math.Min(560, math.Max(140, R*4.2)))
	smear := math.Min(0.34, vel*0.11)
	if event > 0 {
		smear += 0.12
	}
	// Particle k orbits at radius r with angular speed ∝ r^-1.5 (inner gas races).
	particle := func(k int) (r, phi, omega float64) {
		u := hash01(k, 731)
		r = rin + (R-rin)*math.Pow(u, 1.5) // denser towards the inner edge
		omega = math.Pow(rin/r, 1.5)
		phi = hash01(k, 732)*2*math.Pi + travel*omega
		return
	}
	drawParticles := func(nearSide bool) {
		for k := 0; k < n; k++ {
			r, phi, omega := particle(k)
			if (math.Sin(phi) >= 0) != nearSide {
				continue
			}
			if nearSide && math.Abs(math.Cos(phi)*r) < rs*1.1 && k%3 != 0 {
				continue // keep the gas crossing in front of the shadow thin, so it stays black
			}
			ink, mat := diskMat(r, math.Cos(phi) < 0)
			x, y := cx+math.Cos(phi)*r, cy+math.Sin(phi)*r*holeTilt
			c.use(mat)
			if smear > 0.01 {
				tail := phi - smear*omega
				c.lineF(cx+math.Cos(tail)*r, cy+math.Sin(tail)*r*holeTilt, x, y, ink)
			} else {
				c.set(roundInt(x), roundInt(y), ink)
			}
		}
	}
	// 1. Far side of the disk, behind the hole.
	drawParticles(false)
	// 2. The far side lensed into a halo over the top (and a thin one underneath).
	for k := 0; k < n/2; k++ {
		r, phi, _ := particle(k)
		if r > rin+(R-rin)*0.35 {
			continue
		}
		ink, mat := diskMat(r, math.Cos(phi) < 0)
		a := math.Mod(phi, 2*math.Pi)
		lr := rs * (1.18 + 0.55*(r-rin)/(R-rin)*2.2)
		ly := cy - math.Abs(math.Sin(a))*lr // upper arc
		c.use(mat)
		c.set(roundInt(cx+math.Cos(a)*lr*1.08), roundInt(ly), ink)
		if k%3 == 0 { // fainter lower arc
			c.set(roundInt(cx+math.Cos(a)*lr*0.98), roundInt(cy+math.Abs(math.Sin(a))*lr*0.82), inkMid)
		}
	}
	// 3. The shadow: nothing escapes.
	for y := int(cy - rs - 1); y <= int(cy+rs+1); y++ {
		for x := int(cx - rs - 1); x <= int(cx+rs+1); x++ {
			if math.Hypot(float64(x)-cx, float64(y)-cy) <= rs {
				c.clear(x, y)
			}
		}
	}
	// 4. Photon ring hugging the shadow.
	c.use(matDiskHot)
	for t := 0.0; t < 2*math.Pi; t += 0.05 {
		c.set(roundInt(cx+math.Cos(t)*(rs+1)), roundInt(cy+math.Sin(t)*(rs+1)), inkLight)
	}
	// 5. Near side of the disk sweeps in front of the shadow.
	drawParticles(true)
	// Enter: twin relativistic jets from the poles.
	if event > 0 {
		age := float64(pixelEventTicks - event)
		length := math.Min(R*0.9, 6+age*5)
		c.use(matJet)
		for d := rs + 2; d < rs+length; d += 1 {
			fade := 1 - (d-rs)/(length+1)
			if dither(int(d), 0, 0.9*fade) {
				c.set(roundInt(cx), roundInt(cy-d), inkLight)
				c.set(roundInt(cx), roundInt(cy+d), inkLight)
			}
			if dither(int(d), 1, 0.4*fade) {
				c.set(roundInt(cx-1), roundInt(cy-d), inkMid)
				c.set(roundInt(cx+1), roundInt(cy+d), inkMid)
			}
		}
	}
}
