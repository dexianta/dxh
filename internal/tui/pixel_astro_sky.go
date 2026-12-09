package tui

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel comet: a comet on a long elliptical orbit round a small sun — slow and quiet far
// out, whipping round the sun at perihelion (real Kepler timing) — with two tails that both
// point away from the sun: a straight blue ion tail and a curved golden dust tail that lags
// along the orbit. Both grow as it nears the sun. Typing moves it along its orbit; Enter is
// an outburst, a puff of glowing dust from the nucleus.

const (
	cometOrbitDots = 1800.0 // time per orbit (dots of typing)
	cometIdleRate  = 5.0
	cometEcc       = 0.86
	cometSquash    = 0.5  // the orbit seen at an angle
	cometStart     = 0.86 // the scene opens on the way in towards the sun
	cometPeriAU    = 0.59 // perihelion distance for the readout (Halley's is 0.586 AU)
)

type cometGeom struct {
	sx, sy  float64 // the sun
	a, peri float64 // semi-major axis; direction of perihelion (radians, screen)
	size    float64
}

func cometFrame(c *dotCanvas, an spaceAnchor) cometGeom {
	cx, cy, size := astroCentre(c, an)
	sx, sy := cx+size*0.45, cy-size*0.2
	aphelion := math.Max(sx*0.92, size*2.2) // swings out to the far left of the screen
	return cometGeom{sx: sx, sy: sy, a: aphelion / (1 + cometEcc), peri: 0.2, size: size}
}

// cometPhase is the orbital phase (0 at perihelion).
func cometPhase(pos, drift float64) float64 {
	t := (pos+drift*cometIdleRate)/cometOrbitDots + cometStart
	return t - math.Floor(t)
}

// at is the comet's screen position and distance from the sun at orbital phase ph.
func (g cometGeom) at(ph float64) (x, y, r float64) {
	nu := keplerNu(ph-math.Floor(ph), cometEcc)
	r = g.a * (1 - cometEcc*cometEcc) / (1 + cometEcc*math.Cos(nu))
	ang := g.peri + nu
	return g.sx + math.Cos(ang)*r, g.sy + math.Sin(ang)*r*cometSquash, r
}

func drawCometField(c *dotCanvas, an spaceAnchor, st ambientState) {
	g := cometFrame(c, an)
	ph := cometPhase(st.pos, st.drift)
	nx, ny, r := g.at(ph)
	rp := g.a * (1 - cometEcc)
	act := clampF(1.5*math.Pow(rp/r, 1.1), 0.06, 1) // activity: tails grow near the sun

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

	// The sun.
	c.use(matAstroSun)
	c.disc(g.sx, g.sy, 7.5, inkMid, func(x, y int) bool { return (x+y)%2 == 0 })
	c.disc(g.sx, g.sy, 4, inkLight, nil)
	for i := 0; i < 8; i++ {
		a := float64(i) * math.Pi / 4
		for s := 5.0; s < 10; s++ {
			c.set(roundInt(g.sx+math.Cos(a)*s*1.3), roundInt(g.sy+math.Sin(a)*s*0.9), inkNear)
		}
	}

	// Anti-sunward direction at the nucleus.
	ax, ay := nx-g.sx, (ny-g.sy)/cometSquash
	an0 := math.Hypot(ax, ay)
	ax, ay = ax/an0, ay/an0*cometSquash
	an0 = math.Hypot(ax, ay)
	ax, ay = ax/an0, ay/an0

	// Dust tail: grains pushed away from the sun but left behind by the comet's motion, so
	// the tail fans out and bends back along the orbit.
	vx, vy, _ := g.at(ph + 0.0005)
	vx, vy = vx-nx, vy-ny
	if vn := math.Hypot(vx, vy); vn > 0 {
		vx, vy = vx/vn, vy/vn
	}
	c.use(matCometDust)
	ld := act * g.size * 3
	nd := int(40 + 380*act)
	for k := 0; k < nd; k++ {
		sd := math.Pow(hash01(k, 1002), 0.8) * ld
		bend := sd * sd / math.Max(ld, 1) * 0.6
		spread := (hash01(k, 1003) - 0.5) * (1 + sd*0.16)
		x := nx + ax*sd*1.15 - vx*bend - ay*spread
		y := ny + ay*sd - vy*bend + ax*spread
		ink := inkFar
		switch {
		case sd < ld*0.15:
			ink = inkNear
		case sd < ld*0.5:
			ink = inkMid
		}
		c.set(roundInt(x), roundInt(y), ink)
	}

	// Ion tail: straight out from the sun, thin, with a few kinks in the solar wind.
	c.use(matCometIon)
	li := act * g.size * 4.2
	for s := 3.0; s < li; s += 1 {
		kink := (noise1(s*0.05+st.drift*0.02+st.pos*0.01, 1004) - 0.5) * 6 * (s / li)
		x, y := nx+ax*s*1.15-ay*kink, ny+ay*s+ax*kink
		ink := inkFar
		switch {
		case s < li*0.3:
			ink = inkNear
		case s < li*0.65:
			ink = inkMid
		}
		if s > li*0.65 && int(s)%2 == 0 {
			continue
		}
		c.set(roundInt(x), roundInt(y), ink)
	}

	// Coma and nucleus.
	coma := 1.8 + 3.2*act
	if st.event > 0 {
		coma += 3 * math.Sin(st.eventPhase()*math.Pi)
	}
	c.use(matCometComa)
	c.disc(nx, ny, coma*1.5, inkMid, func(x, y int) bool { return hash01(x*131+y, 1005) < 0.45 })
	c.disc(nx, ny, coma*0.6, inkNear, nil)
	c.disc(nx, ny, 1.1, inkLight, nil)

	// Enter: an outburst — a shell of dust rolling out from the nucleus.
	if st.event > 0 {
		p := st.eventPhase()
		rr := 2 + p*g.size*0.6
		ink := inkNear
		if p > 0.5 {
			ink = inkMid
		}
		c.use(matCometDust)
		for a := 0.0; a < 2*math.Pi; a += 1.2 / rr {
			if hash01(int(a*80), 1006) < 0.3 {
				continue
			}
			c.set(roundInt(nx+math.Cos(a)*rr*1.2), roundInt(ny+math.Sin(a)*rr*0.8), ink)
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
// /pixel saturn: a huge ringed planet low on the screen, lit from the upper left, its rings
// a broad band across the background — the faint C ring, the bright B ring, the dark Cassini
// Division, the A ring with the Encke gap — with the planet's shadow falling across them. A
// little probe dives through the Cassini Division; typing flies it (and turns the rings,
// inner ones faster), and Enter is its camera flash, which catches the ring's dark spokes.

const (
	saturnProbeDots = 900.0 // time per probe pass
	saturnIdleRate  = 4.0
	saturnTilt      = 0.3   // ring ellipse squash (we see the rings at ~17°)
	saturnRoll      = -0.12 // the whole system leans a little
	saturnGap       = 1.99  // Cassini Division radius (planet radii)
)

type saturnGeom struct {
	cx, cy, rp float64
}

func saturnFrame(c *dotCanvas, an spaceAnchor) saturnGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	_, _, size := astroCentre(c, an)
	rp := clampF(math.Min(size*0.45, (bottom-top)*0.22), 10, 46)
	// Hug the right edge (where the blank space is beside the prose), whole rings on screen.
	reach := 2.35 * rp * 1.15 // the outer A ring's half-width on screen
	cx := math.Max(w-reach-2, math.Min(reach+2, w/2))
	return saturnGeom{cx: cx, cy: top + (bottom-top)*0.55, rp: rp}
}

// ringDensity is how full the ring plane is at r planet radii (0 = empty).
func ringDensity(r float64) float64 {
	switch {
	case r < 1.24 || r > 2.27:
		return 0
	case r < 1.53: // C ring: faint
		return 0.22
	case r < 1.95: // B ring: bright and dense
		return 0.88
	case r < 2.03: // Cassini Division
		return 0
	case r > 2.2 && r < 2.23: // Encke gap
		return 0
	default: // A ring
		return 0.55
	}
}

// saturnProbe is the probe's position and its progress (0..1) along its dive.
func (g saturnGeom) probe(pos, drift float64) (x, y, s float64) {
	t := (pos+drift*saturnIdleRate)/saturnProbeDots + 0.3
	s = t - math.Floor(t)
	// Crossing point: the Cassini Division on the front-right of the rings.
	gx, gy := g.ringPoint(saturnGap, 0.55)
	x0, y0 := gx-g.rp*3.2, gy-g.rp*2.4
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

func drawSaturnField(c *dotCanvas, an spaceAnchor, st ambientState) {
	g := saturnFrame(c, an)
	t := st.pos + st.drift*saturnIdleRate
	spin := t * 0.004
	drawBackdropStars(c, 1101, 0.0015)

	cr, sr := math.Cos(-saturnRoll), math.Sin(-saturnRoll)
	inPlanet := func(x, y float64) bool {
		dx, dy := x-g.cx, y-g.cy
		lx, ly := dx*cr-dy*sr, dx*sr+dy*cr
		return math.Hypot(lx/1.15, ly/0.9) < g.rp
	}
	spokes := st.event > 0
	rings := func(front bool) {
		x0, x1 := int(g.cx-2.4*g.rp*1.15)-2, int(g.cx+2.4*g.rp*1.15)+2
		y0, y1 := int(g.cy-2.4*g.rp*saturnTilt-g.rp*0.4)-2, int(g.cy+2.4*g.rp*saturnTilt+g.rp*0.4)+2
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				dx, dy := float64(x)-g.cx, float64(y)-g.cy
				lx, ly := dx*cr-dy*sr, dx*sr+dy*cr // undo the roll
				px, py := lx/1.15, ly/saturnTilt
				r := math.Hypot(px, py) / g.rp
				d := ringDensity(r)
				if d == 0 || (ly > 0) != front {
					continue
				}
				if !front && inPlanet(float64(x), float64(y)) {
					continue // behind the planet
				}
				theta := math.Atan2(py, px)
				// Fine ringlets, and clumps that orbit (inner ones faster).
				d *= 0.7 + 0.6*noise1(r*38, 1102)
				d *= 0.85 + 0.3*noise2(theta*5-spin*math.Pow(r, -1.5), r*12, 1103)
				// The planet's shadow falls on the far rings behind it, away from the sun.
				if !front && px > g.rp*0.15 && px < g.rp*1.1 && py < 0 {
					d *= 0.15
				}
				if spokes && r > 1.6 && r < 1.94 && math.Sin(theta*9+1.3) > 0.8 {
					d *= 0.2 // the B ring's dark spokes
				}
				if hash01(x*7919+y*31, 1104) > d {
					continue
				}
				ink, mat := inkMid, matRingDim
				if r > 1.53 && r < 1.95 {
					ink, mat = inkNear, matRingBright
				}
				c.use(mat)
				c.set(x, y, ink)
			}
		}
	}
	rings(false)

	// The planet: banded, oblate, lit from the upper left, with a dark night side.
	sx, sy, sz := -0.55, -0.45, 0.7
	sn := math.Sqrt(sx*sx + sy*sy + sz*sz)
	sx, sy, sz = sx/sn, sy/sn, sz/sn
	for y := int(g.cy - g.rp*1.1); y <= int(g.cy+g.rp*1.1); y++ {
		for x := int(g.cx - g.rp*1.3); x <= int(g.cx+g.rp*1.3); x++ {
			dx, dy := float64(x)-g.cx, float64(y)-g.cy
			lx, ly := dx*cr-dy*sr, dx*sr+dy*cr
			nx, ny := lx/1.15/g.rp, ly/0.9/g.rp
			q := nx*nx + ny*ny
			if q > 1 {
				continue
			}
			nz := math.Sqrt(1 - q)
			light := nx*sx + ny*sy + nz*sz
			band := noise1(ny*9+0.3, 1105)
			if light <= 0.02 {
				if hash01(x*131+y, 1106) < 0.12 {
					c.use(matSaturnNight)
					c.set(x, y, inkFar)
				}
				continue
			}
			mat := matSaturn
			ink := inkFar
			switch {
			case light > 0.6:
				ink = inkNear
			case light > 0.3:
				ink = inkMid
			}
			if band > 0.55 {
				mat = matSaturnBand
				if ink == inkNear {
					ink = inkMid
				}
			}
			if light < 0.3 && hash01(x*131+y, 1107) > light*3 {
				continue // soft terminator
			}
			c.use(mat)
			c.set(x, y, ink)
		}
	}
	rings(true)

	// The probe: a bright point with a short trail, diving through the Cassini Division.
	px, py, s := g.probe(st.pos, st.drift)
	if s < 0.75 {
		c.use(matWarpMid)
		for k := 1; k <= 9; k++ {
			tx, ty, ts := g.probe(st.pos-float64(k)*5, st.drift)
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
			c.disc(px, py, 1+4*f, inkLight, func(x, y int) bool { return (x+y)%2 == 0 })
		}
	}
}

// saturnReadout: where the probe is on its dive.
func saturnReadout(pos, drift, vel float64) string {
	t := (pos+drift*saturnIdleRate)/saturnProbeDots + 0.3
	s := t - math.Floor(t)
	switch {
	case math.Abs(s-0.5) < 0.03:
		return "through the Cassini Division!"
	case s > 0.5:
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
// oceans, land and clouds scrolling past on the day side, a thin blue atmosphere on the limb,
// then across the terminator into night: city lights, a green airglow line and aurora
// curtains on the horizon, and a sunrise flare on the limb each time we come back round.
// The space station drifts overhead. Typing flies the orbit; Enter sets off lightning in the
// clouds below.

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

	drawBackdropStars(c, 1201, 0.0012)

	surfV := func(x, y float64) float64 { return math.Pow(math.Max(0, y-g.limbY(x)), 0.75) * 2.2 }
	landG := newNoiseGrid(c.w, c.h, func(x, y float64) float64 {
		return noise2((x+scroll)*0.016, surfV(x, y)*0.05, 1205)
	})
	cloudG := newNoiseGrid(c.w, c.h, func(x, y float64) float64 {
		return noise2((x+scroll)*0.03+o*3, surfV(x, y)*0.09, 1206)
	})

	for x := 0; x < c.w; x++ {
		fx := float64(x)
		ly := g.limbY(fx)
		if math.IsInf(ly, 1) || ly > bottom+1 {
			continue
		}
		sp := g.sunPhase(o, fx, 0)
		day := sp < 0.5
		twilight := math.Min(math.Abs(sp-0.5), math.Min(sp, 1-sp)) < 0.035
		u := fx + scroll
		// Atmosphere on the limb: blue by day, orange at the terminator, airglow by night.
		switch {
		case twilight:
			c.use(matDiskWarm)
			c.set(x, roundInt(ly-1), inkNear)
			c.set(x, roundInt(ly-2), inkMid)
		case day:
			c.use(matAtmo)
			c.set(x, roundInt(ly-1), inkNear)
			if x%2 == 0 {
				c.set(x, roundInt(ly-2), inkMid)
			}
		default:
			c.use(matAirglow)
			if x%2 == 0 {
				c.set(x, roundInt(ly-4), inkFar)
			}
			// Aurora curtains rising off the horizon.
			a := noise1(u*0.012+st.drift*0.01, 1202)
			// Curtains rise gradually going into the night instead of starting at a hard edge.
			deep := smoothstep(0.035, 0.12, math.Min(math.Abs(sp-0.5), 1-sp))
			if a > 0.5 && x%2 == 0 && deep > 0 {
				h := (6 + 22*(a-0.5)*2*noise1(u*0.07+st.pos*0.02, 1203)) * deep
				for k := 0.0; k < h; k++ {
					if hash01(x*977+int(k), 1204) > 0.55 {
						continue
					}
					mat, ink := matAuroraGreen, inkMid
					if k > h*0.65 {
						mat, ink = matAuroraViolet, inkFar
					}
					c.use(mat)
					c.set(x, roundInt(ly-6-k), ink)
				}
			}
		}
		// The surface below the limb, foreshortened towards the edge.
		for y := int(math.Ceil(ly)); y <= int(bottom); y++ {
			depth := float64(y) - ly
			day := g.sunPhase(o, fx, depth) < 0.5
			v := math.Pow(depth, 0.75) * 2.2
			land := landG.at(x, y) > 0.56
			cloud := cloudG.at(x, y) > 0.6
			h := hash01(x*7919+y, 1207)
			switch {
			case day && cloud:
				if h < 0.55 {
					c.use(matEarthCloud)
					c.set(x, y, inkNear)
				}
			case day && land:
				if h < 0.42 {
					c.use(matEarthLand)
					c.set(x, y, inkMid)
				}
			case day:
				if h < 0.22 {
					c.use(matEarthOcean)
					c.set(x, y, inkFar)
				}
			case land && !cloud:
				// City lights: clusters on land.
				cell := hash01(int(math.Floor(u/3))*131+int(math.Floor(v/2)), 1208)
				if cell < 0.08 && h < 0.7 {
					c.use(matEarthCity)
					c.set(x, y, inkNear)
				}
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

	// The space station drifting overhead.
	iss := (st.pos+st.drift*earthIdleRate)/700 + 0.4
	iss -= math.Floor(iss)
	ix := float64(c.w) + 20 - iss*(float64(c.w)+40)
	iy := top + (bottom-top)*0.18
	if ix > -10 && ix < float64(c.w)+10 {
		c.use(matPulsarCore)
		c.lineF(ix-3, iy, ix+3, iy, inkLight)
		c.use(matISSPanel)
		for _, side := range []float64{-1, 1} {
			c.fillRect(roundInt(ix+side*5-1), roundInt(iy-2), roundInt(ix+side*5+1), roundInt(iy+2), inkNear)
		}
	}

	// Enter: lightning flickering through the clouds below.
	if st.event > 0 && st.eventAge()%3 != 2 {
		c.use(matFlash)
		for k := 0; k < 4; k++ {
			bx := float64(c.w) * hash01(int(st.eventPos)+k, 1209)
			ly := g.limbY(bx)
			if math.IsInf(ly, 1) || ly > bottom-3 {
				continue
			}
			by := ly + 3 + (bottom-ly-3)*hash01(int(st.eventPos)+k, 1210)
			r := 2.5 + 2.5*hash01(k+st.eventAge(), 1211)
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
