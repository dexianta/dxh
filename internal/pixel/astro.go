package pixel

import (
	"fmt"
	"math"
)

// Astro scenes drawn behind the whole chat, like warp and the black hole: everything is a pure
// function of distance typed (pos) and idle drift, so typing drives the motion and the scene
// keeps a slow idle life of its own.

// astroCentre puts a scene's centrepiece in the open area right of the prose (centred on
// narrow screens), and returns a comfortable size for it in dots.
func astroCentre(c *dotCanvas, an spaceAnchor) (cx, cy, size float64) {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	openH := an.bottom - an.top
	if an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		return an.cx, an.top + openH*0.48, clampF(math.Min(an.r, openH*0.5), 24, 110)
	}
	return w / 2, (top + bottom) / 2, clampF(math.Min(w*0.22, (bottom-top)*0.4), 18, 90)
}

// astroLoopSalt is a hash salt reseeded for the showing and for loop idx, so a layout drawn
// with it comes out differently each time round: the salt itself at seed 0 (the classic
// scene, the same every loop).
func astroLoopSalt(st ambientState, salt uint32, idx int) uint32 {
	if st.seed == 0 {
		return salt
	}
	return st.mix(salt) ^ uint32(idx)*0x9E3779B1
}

// noiseGrid evaluates a smooth field once per 2×2 block of dots — the fields these scenes
// threshold and dither change over a dozen dots or more — so full-screen scenes stay cheap
// to redraw on every tick.
type noiseGrid struct {
	stride int
	vals   []float32
	fn     func(x, y float64) float64
}

func newNoiseGrid(w, h int, fn func(x, y float64) float64) *noiseGrid {
	g := &noiseGrid{stride: w/2 + 1, fn: fn}
	g.vals = make([]float32, g.stride*(h/2+1))
	for i := range g.vals {
		g.vals[i] = -1
	}
	return g
}

func (g *noiseGrid) at(x, y int) float64 {
	bx, by := x>>1, y>>1
	i := by*g.stride + bx
	if x < 0 || y < 0 || bx >= g.stride || i >= len(g.vals) {
		return g.fn(float64(x), float64(y))
	}
	if v := g.vals[i]; v >= 0 {
		return float64(v)
	}
	v := g.fn(float64(bx*2), float64(by*2))
	g.vals[i] = float32(v)
	return v
}

// ---------------------------------------------------------------------------------------
// /pixel pulsar: a neutron star — a tiny blazing core inside a rotating dipole magnetosphere,
// wrapped in the wisps of the supernova that made it — whose two lighthouse beams sweep round
// across the whole screen. The magnetic axis is tilted from the spin axis, and the spin axis
// is tipped towards us, so once a turn the north beam brushes our line of sight and the star
// pulses. Idle it turns slowly (the readout shows the first pulsar's 1.337 s period); typing
// spins it up towards the Crab's 33 ms; Enter is a glitch — a starquake flash and shock ring.

const (
	pulsarIncl     = 0.8  // magnetic axis tilt from the spin axis (~46°)
	pulsarView     = 0.72 // spin axis tipped towards us (~41°), so a beam brushes our line of sight
	pulsarRoll     = -0.3 // the spin axis leans a little off vertical on screen
	pulsarSpinDots = 6.0  // dots of travel per radian of spin
	pulsarIdleRate = 6.0  // spin per dot of idle drift (~20 s a turn at rest)
)

// pulsarSpin is the spin phase (radians).
func pulsarSpin(pos, drift float64) float64 {
	return (pos + drift*pulsarIdleRate) / pulsarSpinDots
}

// pulsarAxis is the magnetic axis at spin phase phi as a unit vector in screen terms
// (x right, y down, z towards the viewer).
func pulsarAxis(phi float64) (x, y, z float64) {
	return pulsarView3(math.Sin(pulsarIncl)*math.Cos(phi), -math.Cos(pulsarIncl), math.Sin(pulsarIncl)*math.Sin(phi))
}

// pulsarView3 turns a vector from the star's own frame (spin axis along -y) into screen terms:
// the spin axis tipped towards the viewer, then leant on screen.
func pulsarView3(x, y, z float64) (float64, float64, float64) {
	cv, sv := math.Cos(pulsarView), math.Sin(pulsarView)
	y, z = y*cv+z*sv, -y*sv+z*cv // tip the spin axis towards the viewer
	cr, sr := math.Cos(pulsarRoll), math.Sin(pulsarRoll)
	x, y = x*cr-y*sr, x*sr+y*cr // and lean it on screen
	return x, y, z
}

func drawPulsarField(c *dotCanvas, an spaceAnchor, st ambientState) {
	w, h := float64(c.w), float64(c.h)
	cx, cy, size := astroCentre(c, an)
	phi := pulsarSpin(st.pos, st.drift)
	mx, my, mz := pulsarAxis(phi)
	pulse := smoothstep(0.9, 0.995, mz) // the north beam sweeping across our line of sight

	drawBackdropStars(c, 921, 0.0014)
	drawPulsarRemnant(c, cx, cy, size, st)
	drawPulsarWind(c, cx, cy, size, st.pos+st.drift*pulsarIdleRate, st)

	// Beams: a narrow cone along each end of the magnetic axis, out past the screen edge,
	// foreshortened as it swings towards or away from us; faint ghosts trail the sweep.
	diag := math.Hypot(w, h)
	beam := func(sgn, ph float64, frac float64, ghost bool, salt uint32) {
		bx, by, bz := pulsarAxis(ph)
		dx, dy := sgn*bx, sgn*by
		p := math.Hypot(dx, dy)
		if p < 0.05 {
			return // pointing straight at (or away from) us: the pulse flash covers it
		}
		ux, uy := dx/p, dy/p
		nx, ny := -uy, ux
		L := diag * p * 1.1
		towards := sgn*bz > 0
		c.use(matPulsarBeam)
		// The core: a bright line along the axis, breaking into dashes far out.
		if !ghost {
			for t := 3.0; t < L; t += 1 + t/90 {
				ink := inkMid
				switch {
				case t < 18 || (towards && t < L*0.35):
					ink = inkLight
				case t < L*0.45:
					ink = inkNear
				}
				c.set(roundInt(cx+ux*t*1.15), roundInt(cy+uy*t), ink)
			}
		}
		// The glow around it: a tight cone of particles, thinning with distance.
		n := int(L * 0.9 * frac)
		for k := 0; k < n; k++ {
			t := L * math.Pow(hash01(k, salt), 0.85)
			spread := 0.5 + t*0.026
			if ghost {
				spread = 0.4 + t*0.012
			}
			off := (hash01(k, salt+1) + hash01(k, salt+2) - 1) * spread
			ink := inkFar
			if !ghost && (t < L*0.3 || (towards && t < L*0.5)) {
				ink = inkMid
			}
			c.set(roundInt(cx+(ux*t+nx*off)*1.15), roundInt(cy+uy*t+ny*off), ink)
		}
	}
	ghosts := 2 + int(st.vel*1.2)
	for g := ghosts; g >= 1; g-- {
		gp := phi - float64(g)*0.1*(1+st.vel*0.5)
		beam(1, gp, 0.22, true, 930+uint32(g)*4)
		beam(-1, gp, 0.22, true, 950+uint32(g)*4)
	}
	beam(1, phi, 1, false, 925)
	beam(-1, phi, 1, false, 940)

	// The magnetosphere: closed dipole loops (r = L·sin²θ) around the magnetic axis, turning
	// with the star.
	ax, ay, az := mx, my, mz
	e1x, e1y, e1z := ay, -ax, 0.0 // ⟂ to the axis (axis × z)
	if n := math.Hypot(e1x, e1y); n > 1e-6 {
		e1x, e1y = e1x/n, e1y/n
	} else {
		e1x, e1y = 1, 0
	}
	e2x, e2y := ay*e1z-az*e1y, az*e1x-ax*e1z // axis × e1 (x, y: the loops are projected flat)
	c.use(matPulsarField)
	for _, L := range []float64{0.32, 0.55, 0.85} {
		loopL := size * L
		for psi := 0.0; psi < 2*math.Pi-0.01; psi += math.Pi / 3 {
			lx, ly := math.Inf(1), math.Inf(1)
			cp, sp := math.Cos(psi), math.Sin(psi)
			for th := 0.12; th < math.Pi-0.12; th += 0.02 {
				r := loopL * math.Sin(th) * math.Sin(th)
				px := r * (math.Cos(th)*ax + math.Sin(th)*(cp*e1x+sp*e2x))
				py := r * (math.Cos(th)*ay + math.Sin(th)*(cp*e1y+sp*e2y))
				x, y := cx+px*1.15, cy+py
				if math.Hypot(x-lx, y-ly) < 2.2 || math.Hypot(px, py) < 3 {
					continue
				}
				lx, ly = x, y
				ink := inkFar
				if r < loopL*0.3 {
					ink = inkMid
				}
				c.set(roundInt(x), roundInt(y), ink)
			}
		}
	}

	// The star: a glow, the core, and a burst of diffraction spikes on each pulse or glitch.
	glitch := 0.0
	if st.event > 0 {
		glitch = math.Max(0, 1-st.eventPhase()*4)
	}
	flash := math.Max(pulse, glitch)
	rc := 2.2 + 1.3*flash
	c.use(matPulsarGlow)
	c.disc(cx, cy, rc*2.3, inkMid, func(x, y int) bool { return (x+y)%2 == 0 })
	c.use(matPulsarCore)
	c.disc(cx, cy, rc, inkLight, nil)
	ev := st.eventKey() // each glitch is its own: its spikes, and the shape of its shock
	if flash > 0.05 {
		reach := 30.0
		if glitch > 0 {
			reach *= 1 + float64(0.25*st.vary(961, ev))
		}
		spike := 4 + reach*flash
		c.use(matPulsarCore)
		for _, d := range [][2]float64{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			for s := rc; s < spike; s += 1 {
				ink := inkLight
				if s > spike*0.55 {
					ink = inkNear
				}
				c.set(roundInt(cx+d[0]*s*1.6), roundInt(cy+d[1]*s), ink)
			}
		}
		for _, d := range [][2]float64{{1, 1}, {-1, 1}, {1, -1}, {-1, -1}} {
			for s := rc; s < spike*0.4; s += 1 {
				c.set(roundInt(cx+d[0]*s*0.9), roundInt(cy+d[1]*s*0.7), inkNear)
			}
		}
	}
	// Glitch: a starquake shock ring rolling out from the star.
	if st.event > 0 {
		p := st.eventPhase()
		r := 3 + p*size*(1.6*(1+float64(0.15*st.vary(962, ev))))
		ink := inkLight
		switch {
		case p > 0.7:
			ink = inkMid
		case p > 0.35:
			ink = inkNear
		}
		wide := 1.25 * (1 + float64(0.12*st.vary(963, ev)))
		tall := 0.85 * (1 + float64(0.12*st.vary(964, ev)))
		gaps := 0.1 * (1 + float64(0.8*st.vary(965, ev))) // the share of the ring broken away
		gapSalt := astroLoopSalt(st, 960, ev)
		rings := []float64{r, r - 2.2}
		switch st.pick(966, ev, 3) {
		case 1: // a single sharp shock
			rings = rings[:1]
		case 2: // three, more widely spaced
			rings = []float64{r, r - 3, r - 6}
		}
		c.use(matPulsarGlow)
		for _, rr := range rings {
			if rr < 2 {
				continue
			}
			for a := 0.0; a < 2*math.Pi; a += 0.9 / rr {
				if hash01(int(a*100+rr), gapSalt) < gaps {
					continue
				}
				c.set(roundInt(cx+math.Cos(a)*rr*wide), roundInt(cy+math.Sin(a)*rr*tall), ink)
			}
			ink = inkMid
		}
	}
}

// drawPulsarRemnant draws the supernova remnant the pulsar was born in, like the Crab: a web of
// thin filaments — glowing hydrogen red, with threads of oxygen green — through a lumpy oval
// shell, densest towards its rim, where the line of sight runs through the most of it. Each
// showing tangles its web, and lumps its shell, afresh.
func drawPulsarRemnant(c *dotCanvas, cx, cy, size float64, st ambientState) {
	R := size * 2.1
	n := int(R * R * 1.3)
	sAng, sRad, sLump, sRim := st.mix(922), st.mix(923), st.mix(927), st.mix(928)
	sWeb, sOxygen := st.mix(924), st.mix(926)
	for k := 0; k < n; k++ {
		a := hash01(k, sAng) * 2 * math.Pi
		q := 0.3 + 0.7*math.Sqrt(hash01(k, sRad))
		q *= 0.88 + 0.24*noise1(a*2.5, sLump) // a lumpy, not circular, shell
		if hash01(k, sRim) > 0.25+0.75*smoothstep(0.5, 0.95, q) {
			continue
		}
		x := cx + math.Cos(a)*q*R*1.25
		y := cy + math.Sin(a)*q*R*0.78
		// Filaments: the contour lines of a smooth noise field form a tangled web.
		if math.Abs(noise2(x*0.045+y*0.03, y*0.075-x*0.02, sWeb)-0.5) > 0.03 {
			continue
		}
		c.use(matPulsarFilament)
		if noise2(x*0.02+3, y*0.03, sOxygen) > 0.62 {
			c.use(matPulsarOxygen)
		}
		c.set(roundInt(x), roundInt(y), inkFar)
	}
}

// drawPulsarWind draws the pulsar wind nebula, as X-ray images of the Crab and Vela show it:
// the wind of particles flung out of the star's equator lights up a tilted torus (an inner ring
// of knots, wisps rippling outward, and a broad doughnut), and two jets run out along the spin
// axis. Both belong to the spin axis, not the magnetic one, so they stay still while the beams
// sweep round. The near side of the torus and the jet tipped towards us shine brighter
// (Doppler boosting of the outflow). The seed beads the inner ring and breaks the wisps
// differently each showing.
func drawPulsarWind(c *dotCanvas, cx, cy, size, clock float64, st ambientState) {
	sKnots, sWisps := st.mix(1907), st.mix(1908)
	sx, sy, sz := pulsarView3(0, -1, 0) // the spin axis's north pole
	e1x, e1y, e1z := pulsarView3(1, 0, 0)
	e2x, e2y, e2z := pulsarView3(0, 0, 1)
	// ring maps a point in the equatorial plane (radius rr, angle th, height h above it) to
	// the screen; z > 0 is the near side.
	ring := func(rr, th, h float64) (x, y, z float64) {
		ct, st := math.Cos(th), math.Sin(th)
		x = rr*(ct*e1x+st*e2x) + h*sx
		y = rr*(ct*e1y+st*e2y) + h*sy
		z = rr*(ct*e1z+st*e2z) + h*sz
		return cx + x*1.15, cy + y, z
	}

	// The torus: a thick doughnut of glowing wind, brighter on its near side.
	c.use(matPulsarTorus)
	rT := size * 0.95
	n := int(size * size * 0.42)
	for k := 0; k < n; k++ {
		th := hash01(k, 1901) * 2 * math.Pi
		d := hash01(k, 1902) + hash01(k, 1903) - 1 // -1..1, peaked in the middle
		rr := rT * (1 + 0.24*d)
		h := rT * 0.2 * (hash01(k, 1904) - 0.5) * (1 - math.Abs(d))
		x, y, z := ring(rr, th, h)
		boost := 0.5 + 0.5*z/rr
		if hash01(k, 1905) > 0.25+0.75*boost*(1-0.6*math.Abs(d)) {
			continue
		}
		ink := inkFar
		if math.Abs(d) < 0.4 && hash01(k, 1906) < 0.45*boost {
			ink = inkMid
		}
		c.set(roundInt(x), roundInt(y), ink)
	}
	// The inner ring: a thin hoop of knots where the wind hits its termination shock.
	rI := size * 0.6
	for th := 0.0; th < 2*math.Pi; th += 0.7 / rI {
		knot := noise1(th*5, sKnots)
		if knot < 0.42 {
			continue
		}
		x, y, z := ring(rI, th, 0)
		ink := inkFar
		if knot > 0.72 && z > -rI*0.3 {
			ink = inkMid
		}
		c.set(roundInt(x), roundInt(y), ink)
	}
	// Wisps: arcs that ripple outward from the ring through the torus and fade.
	for i := 0; i < 2; i++ {
		f := wrapModF(clock/90+float64(i)/2, 1)
		rr := size * (0.64 + 0.5*f)
		for th := 0.0; th < 2*math.Pi; th += 1.1 / rr {
			if noise1(th*2.2+float64(i)*7.3, sWisps) < 0.55+0.35*f {
				continue
			}
			x, y, _ := ring(rr, th, 0)
			c.set(roundInt(x), roundInt(y), inkFar)
		}
	}

	// Jets along the spin axis: a kinked, widening plume, the one tipped towards us brighter;
	// the kinks travel outward.
	pj := math.Hypot(sx, sy)
	ux, uy := sx/pj, sy/pj
	nx, ny := -uy, ux
	c.use(matPulsarJet)
	for _, sgn := range []float64{1, -1} {
		near := sgn*sz > 0
		L := size * 1.5 * pj
		count := int(L * 1.6)
		if !near {
			L *= 0.75
			count = int(L * 1.1)
		}
		salt := uint32(1910)
		if !near {
			salt = 1915
		}
		for k := 0; k < count; k++ {
			t := 4 + L*math.Pow(hash01(k, salt), 1.3) // densest at the base
			kink := math.Sin(t*0.1-clock*0.06) * math.Min(t*0.06, 2.5)
			off := kink + (hash01(k, salt+1)+hash01(k, salt+2)-1)*(0.5+t*0.05)
			ink := inkFar
			if near && t < L*0.3 && hash01(k, salt+3) < 0.5 {
				ink = inkMid
			}
			c.set(roundInt(cx+sgn*(ux*t+nx*off)*1.15), roundInt(cy+sgn*(uy*t+ny*off)), ink)
		}
	}
	// The inner knot: a little bright blob just off the star along the jet.
	c.use(matPulsarTorus)
	kx, ky := cx+ux*size*0.13*1.15, cy+uy*size*0.13
	c.disc(kx, ky, 1.2, inkNear, nil)
}

// pulsarReadout is the HUD figure: the pulse period, from the first pulsar's 1.337 s at rest
// to the Crab's 33 ms flat out.
func pulsarReadout(vel float64, glitch bool) string {
	if glitch {
		return "glitch!"
	}
	rate := (vel + warpIdleDrift*pulsarIdleRate) / pulsarSpinDots
	idle := warpIdleDrift * pulsarIdleRate / pulsarSpinDots
	top := (MaxVel + warpIdleDrift*pulsarIdleRate) / pulsarSpinDots
	k := math.Log(1.337/0.033) / math.Log(top/idle)
	p := 1.337 * math.Pow(idle/math.Max(rate, idle), k)
	if p >= 1 {
		return fmt.Sprintf("P %.3f s", p)
	}
	return fmt.Sprintf("P %.0f ms", p*1000)
}

// ---------------------------------------------------------------------------------------
// /pixel binary: twin stars in a close orbit. The swollen orange star overflows its Roche
// lobe and a stream of gas arcs — bent by the Coriolis force — onto the hot little companion's
// accretion disk, while the pair, losing energy to gravitational waves (a faint two-armed
// spiral rippling out across the whole screen), spirals in faster and faster: the chirp. They
// merge in a flash, one big ripple sweeps the sky, a glowing shell fades, a cloud gathers and
// a new pair forms. Typing is time; Enter sets off a nova on the companion.

const (
	binaryCycle     = 2600.0 // time per life cycle (dots of typing)
	binaryIdleRate  = 6.0    // time per dot of idle drift
	binaryStart     = 0.18   // the scene opens part-way into a cycle
	binaryMergeAt   = 0.80   // share of the cycle spent spiralling in
	binaryShellEnd  = 0.90   // merger flash and shell until here, then a new pair forms
	binaryOrbitDots = 9.0    // time per radian of orbit at the widest separation
	binarySquash    = 0.34   // the orbit seen at an angle
	binaryDonorArm  = 0.625  // donor's distance from the barycentre, as a share of the separation
	binaryPeriod0   = 9.6    // orbital period at the widest separation, hours (readout)
)

// binaryPhase is where the pair is in its life cycle: u (0..1) through the cycle, tau
// (0..1) through the inspiral, a the separation as a share of the widest one, phi the
// orbital phase; n counts the cycles (each pair is a new one).
type binaryPhase struct {
	u, tau, a, phi float64
	n              int
}

func binaryAt(pos, drift float64) binaryPhase {
	t := (pos+drift*binaryIdleRate)/binaryCycle + binaryStart
	u := t - math.Floor(t)
	tau := math.Min(u/binaryMergeAt, 0.9995)
	// Gravitational-wave inspiral: a ∝ (1-τ)^¼, so ω ∝ a^-3/2 = (1-τ)^-3/8, integrated.
	a := math.Pow(1-tau, 0.25)
	span := binaryCycle * binaryMergeAt / binaryOrbitDots
	phi := span * 1.6 * (1 - math.Pow(1-tau, 0.625))
	return binaryPhase{u: u, tau: tau, a: a, phi: phi, n: int(math.Floor(t))}
}

func drawBinaryField(c *dotCanvas, an spaceAnchor, st ambientState) {
	w, h := float64(c.w), float64(c.h)
	top, bottom := an.chatTop, math.Min(an.chatBottom, h)
	cx, cy, size := astroCentre(c, an)
	a0 := size * 1.25
	bp := binaryAt(st.pos, st.drift)
	clock := (st.pos + st.drift*binaryIdleRate) // for flows that don't care about the cycle
	// Each pair is its own (per cycle, and per showing): where in their orbit the stars are,
	// the mottling of the donor and the streaks of the disk, the merger's shell, and how the
	// next pair gathers.
	phi := bp.phi + binaryPhaseShift(st, bp.n)
	cellSalt, streakSalt := astroLoopSalt(st, 973, bp.n), astroLoopSalt(st, 974, bp.n)
	ev := st.eventKey()

	drawBackdropStars(c, 971, 0.0014)

	inspiral := bp.u < binaryMergeAt
	sep := a0 * math.Max(bp.a, 0.16)
	// Positions: the donor (A, orange) and the companion (B, hot) about the barycentre.
	angA, angB := phi, phi+math.Pi
	ax, ay := cx+math.Cos(angA)*sep*binaryDonorArm*1.15, cy+math.Sin(angA)*sep*binaryDonorArm*binarySquash
	bx, by := cx+math.Cos(angB)*sep*(1-binaryDonorArm)*1.15, cy+math.Sin(angB)*sep*(1-binaryDonorArm)*binarySquash

	// Gravitational waves: a two-armed spiral of crests moving outward, its arms locked to
	// the orbit, tightening and strengthening as the pair closes in.
	if inspiral {
		lambda := math.Max(7, 70*math.Pow(bp.a, 1.5))
		k := 2 * math.Pi / lambda
		amp := 1 / math.Max(bp.a, 0.2)
		c.use(matGravWave)
		for y := int(top); y < int(bottom); y++ {
			for x := 0; x < c.w; x++ {
				dx, dy := (float64(x)-cx)/1.15, (float64(y)-cy)/0.62
				rr := math.Hypot(dx, dy)
				if rr < sep*0.9 {
					continue
				}
				v := math.Cos(k*rr - 2*phi + 2*math.Atan2(dy, dx))
				if v < 0.93 {
					continue
				}
				if hash01(x*7919+y, 972) > clampF(amp*26/(rr+24), 0, 0.85) {
					continue
				}
				ink := inkFar
				if rr < a0*2.2 && amp > 1.6 {
					ink = inkMid
				}
				c.set(x, y, ink)
			}
		}
	}

	if inspiral {
		rA := sep * 0.22
		rB := 2.6
		rDisk := math.Max(5, sep*0.26)
		// The donor fills its Roche lobe: stretched along the line to its companion and drawn
		// out to a point at L1, limb-darkened (a hot centre fading to a dim red rim), mottled
		// by giant convection cells, and gravity-darkened (cooler) in the neck towards L1.
		donor := func() {
			tx, ty := bx-ax, by-ay
			toward := math.Atan2(ty, tx/1.15)
			for y := int(ay - rA*1.7); y <= int(ay+rA*1.7); y++ {
				for x := int(ax - rA*2.5); x <= int(ax+rA*2.5); x++ {
					dx, dy := (float64(x)-ax)/1.15, float64(y)-ay
					d := math.Hypot(dx, dy)
					cosd := math.Cos(math.Atan2(dy, dx) - toward)
					reff := rA * (1 + 0.1*cosd*cosd + 0.5*math.Pow(math.Max(0, cosd), 6))
					if d > reff {
						continue
					}
					q := d / reff
					mu := math.Sqrt(math.Max(0, 1-q*q)) // limb darkening goes with cos(view angle)
					b := 0.4 + 0.6*mu
					if cosd > 0.6 && q > 0.5 {
						b -= 0.25 * (cosd - 0.6) / 0.4 // gravity darkening at the L1 neck
					}
					b -= 0.12 * smoothstep(0.55, 0.8, noise2(dx*0.35+phi, dy*0.5, cellSalt)) // convection cells
					switch {
					case b > 0.86:
						c.use(matBinaryGiantCore)
						c.set(x, y, inkNear)
					case b > 0.7:
						c.use(matBinaryGiant)
						c.set(x, y, inkNear)
					case b > 0.5 || hash01(x*31+y, 979) < 0.6:
						c.use(matBinaryGiantLimb)
						c.set(x, y, inkMid)
					default:
						c.clear(x, y) // the dim rim breaks up, but still hides what's behind
					}
				}
			}
		}
		// The accretion disk: hottest (white-blue) at its inner edge and cooling through
		// yellow and orange to a dull red rim (T ∝ r^-¾), streaked by Keplerian shear.
		diskSq := binarySquash * 1.4
		rIn := rB + 0.6
		spin := clock * 0.09
		disk := func(front bool) {
			for y := int(by - rDisk*diskSq - 1); y <= int(by+rDisk*diskSq+1); y++ {
				dy := (float64(y) - by) / diskSq
				if (dy > 0) != front {
					continue
				}
				for x := int(bx - rDisk*1.15 - 1); x <= int(bx+rDisk*1.15+1); x++ {
					dx := (float64(x) - bx) / 1.15
					rd := math.Hypot(dx, dy)
					if rd < rIn || rd > rDisk {
						continue
					}
					s := (rd - rIn) / math.Max(rDisk-rIn, 1)
					ang := math.Atan2(dy, dx) - spin*math.Pow(rDisk/rd, 1.5)
					streak := noise2(math.Cos(ang)*2.5+rd*0.15, math.Sin(ang)*2.5, streakSalt)
					if hash01(x*7+y*131, 975) > 1.05-0.55*s+0.35*(streak-0.5) {
						continue
					}
					switch {
					case s < 0.2:
						c.use(matBinaryDiskHot)
						c.set(x, y, inkNear)
					case s < 0.45:
						c.use(matBinaryDisk)
						c.set(x, y, inkNear)
					case s < 0.75:
						c.use(matBinaryDiskOrange)
						c.set(x, y, inkMid)
					default:
						c.use(matBinaryDiskRim)
						c.set(x, y, inkMid)
					}
				}
			}
		}
		// Where the gas stream from L1 strikes the disk's rim: on the side facing the donor,
		// carried a little ahead along the orbit by the stream's swing (the Coriolis force).
		tdx, tdy := (ax-bx)/1.15, (ay-by)/diskSq
		spotAng := math.Atan2(tdy, tdx) + 0.55
		hx := bx + math.Cos(spotAng)*rDisk*0.92*1.15
		hy := by + math.Sin(spotAng)*rDisk*0.92*diskSq
		hotSpot := func() {
			// It glows, and trails heated gas downstream round the rim.
			c.use(matBinaryDisk)
			for a := 0.0; a < 0.9; a += 0.6 / rDisk {
				if hash01(int(a*100), 989) < a {
					continue
				}
				rr := rDisk * (0.92 - 0.1*a)
				c.set(roundInt(bx+math.Cos(spotAng+a)*rr*1.15), roundInt(by+math.Sin(spotAng+a)*rr*diskSq), inkNear)
			}
			c.use(matBinaryDiskHot)
			c.disc(hx, hy, 2.2, inkNear, func(x, y int) bool { return (x+y)%2 == 0 })
			c.use(matFlash)
			c.disc(hx, hy, 1.3, inkLight, nil)
		}
		companion := func() {
			disk(false)
			c.use(matBinaryHot)
			c.disc(bx, by, rB, inkLight, nil)
			disk(true)
			hotSpot()
		}
		// Mass transfer: gas pours from the donor's tip (L1) and swings round onto the disk,
		// deflected along the donor's motion.
		stream := func() {
			if bp.u < 0.05 {
				return
			}
			tx, ty := bx-ax, by-ay
			d := math.Hypot(tx, ty)
			if d < rA+rB+3 {
				return
			}
			ux, uy := tx/d, ty/d
			sx, sy := ax+ux*rA*1.45, ay+uy*rA*1.45*binarySquash // L1 tip
			// Donor's orbital velocity direction (dφ > 0).
			vx, vy := -math.Sin(angA)*1.15, math.Cos(angA)*binarySquash
			vn := math.Hypot(vx, vy)
			vx, vy = vx/vn, vy/vn
			ex, ey := hx, hy
			mx, my := (sx+ex)/2+vx*d*0.28, (sy+ey)/2+vy*d*0.28
			c.use(matBinaryStream)
			n := 60
			if st.event > 0 {
				n = 110
			}
			for k := 0; k < n; k++ {
				s := wrapModF(hash01(k, 976)+clock*0.004, 1)
				q := 1 - s
				x := q*q*sx + 2*q*s*mx + s*s*ex
				y := q*q*sy + 2*q*s*my + s*s*ey
				ink := inkNear
				if s > 0.6 {
					ink = inkMid
				}
				c.set(roundInt(x+(hash01(k, 977)-0.5)*1.5), roundInt(y), ink)
			}
		}
		// Far one first: the side of the orbit with sin(angle) < 0 is away from us.
		if math.Sin(angA) < 0 {
			donor()
			stream()
			companion()
		} else {
			companion()
			stream()
			donor()
		}
		// Enter: a nova on the companion — a flash and a shell of light. Each nova is its
		// own: the flash's size, the shell's speed, shape and breaks, and sometimes a second,
		// slower shell inside it.
		if st.event > 0 {
			p := st.eventPhase()
			flare := 5 * (1 + float64(0.4*math.Abs(st.vary(992, ev)))) // never smaller than the classic
			c.use(matFlash)
			c.disc(bx, by, rB+flare*math.Sin(p*math.Pi), inkLight, nil)
			speed := 0.9 * (1 + float64(0.2*st.vary(993, ev))) // in a0s per event
			wide, tall := 1.15, 0.7*(1+float64(0.2*st.vary(994, ev)))
			gaps, gapSalt := 0.3*(1+float64(0.5*st.vary(995, ev))), astroLoopSalt(st, 978, ev)
			shells := []float64{1}
			if st.chance(996, ev, 0.45) {
				shells = append(shells, 0.6)
			}
			c.use(matBinaryHot)
			for i, sp := range shells {
				r := 3 + p*a0*(speed*sp)
				for ang := 0.0; ang < 2*math.Pi; ang += 1.5 / r {
					if hash01(int(ang*90), gapSalt) < gaps {
						continue
					}
					ink := inkNear
					if p > 0.5 || i > 0 {
						ink = inkMid
					}
					c.set(roundInt(bx+math.Cos(ang)*r*wide), roundInt(by+math.Sin(ang)*r*tall), ink)
				}
			}
		}
		return
	}

	// Merger and aftermath.
	diag := math.Hypot(w, h)
	if bp.u < binaryShellEnd {
		m := (bp.u - binaryMergeAt) / (binaryShellEnd - binaryMergeAt)
		// One big ripple sweeping the whole screen.
		if m < 0.4 {
			r := m / 0.35 * diag
			c.use(matGravWave)
			for ang := 0.0; ang < 2*math.Pi; ang += 0.9 / math.Max(r, 4) {
				for t := -1.0; t <= 1; t++ {
					c.set(roundInt(cx+math.Cos(ang)*(r+t)*1.15), roundInt(cy+math.Sin(ang)*(r+t)*0.62), inkNear)
				}
			}
		}
		// The glowing shell flung out by the merger (a kilonova).
		ink := inkFar
		switch {
		case m < 0.1:
			ink = inkLight
		case m < 0.35:
			ink = inkNear
		case m < 0.7:
			ink = inkMid
		}
		sAng, sRad, sMat := astroLoopSalt(st, 979, bp.n), astroLoopSalt(st, 980, bp.n), astroLoopSalt(st, 981, bp.n)
		for k := 0; k < 420; k++ {
			ang := hash01(k, sAng) * 2 * math.Pi
			r := m * a0 * 2.2 * (0.55 + 0.45*hash01(k, sRad))
			if hash01(k, sMat) < 0.5 {
				c.use(matKilonova)
			} else {
				c.use(matBinaryStream)
			}
			c.set(roundInt(cx+math.Cos(ang)*r*1.15), roundInt(cy+math.Sin(ang)*r*0.85), ink)
		}
		// The flash itself.
		if m < 0.12 {
			f := math.Sin(m / 0.12 * math.Pi)
			r := 3 + 14*f
			c.use(matKilonova)
			c.disc(cx, cy, r*1.5, inkMid, func(x, y int) bool { return hash01(x*131+y, 987) < 0.35 })
			c.use(matFlash)
			c.disc(cx, cy, r, inkNear, func(x, y int) bool {
				d := math.Hypot((float64(x)-cx)/1.15, float64(y)-cy) / r
				return d < 0.55 || hash01(x*137+y, 988) < 1.1-d
			})
			c.disc(cx, cy, r*0.5, inkLight, nil)
			for _, d := range [][2]float64{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				for s := 0.0; s < 10+50*f; s++ {
					c.set(roundInt(cx+d[0]*s*1.6), roundInt(cy+d[1]*s), inkLight)
				}
			}
		}
	}
	// The remnant glows on, fading as the new pair gathers.
	fade := 1.0
	if bp.u >= binaryShellEnd {
		fade = 1 - (bp.u-binaryShellEnd)/(1-binaryShellEnd)
	}
	if fade > 0.15 {
		c.use(matBinaryHot)
		c.disc(cx, cy, 1.2+1.5*fade, inkLight, nil)
	}
	// A new pair forms: a cloud gathers into two clumps that swing into orbit.
	if bp.u >= binaryShellEnd {
		g := (bp.u - binaryShellEnd) / (1 - binaryShellEnd)
		e := smoothstep(0, 1, g)
		next := binaryAt(0, -binaryStart*binaryCycle/binaryIdleRate) // the pair at the start of the next cycle
		n1 := bp.n + 1
		nphi := next.phi + binaryPhaseShift(st, n1)
		turn := -(1 - e) * 1.4 * (1 + float64(0.35*st.vary(997, n1)))
		split := 0.62 + float64(0.08*st.vary(998, n1))       // the share of the cloud the donor gathers
		spread := 1.5 * (1 + float64(0.12*st.vary(999, n1))) // how wide the cloud starts…
		flat := 0.6 * (1 + float64(0.15*st.vary(1000, n1)))  // …and how flattened
		sAng, sRad, sWho := astroLoopSalt(st, 982, n1), astroLoopSalt(st, 983, n1), astroLoopSalt(st, 984, n1)
		sJx, sJy := astroLoopSalt(st, 985, n1), astroLoopSalt(st, 986, n1)
		nax := cx + math.Cos(nphi+turn)*a0*binaryDonorArm*1.15
		nay := cy + math.Sin(nphi+turn)*a0*binaryDonorArm*binarySquash
		nbx := cx + math.Cos(nphi+turn+math.Pi)*a0*(1-binaryDonorArm)*1.15
		nby := cy + math.Sin(nphi+turn+math.Pi)*a0*(1-binaryDonorArm)*binarySquash
		for k := 0; k < 300; k++ {
			ang := hash01(k, sAng) * 2 * math.Pi
			r := a0 * spread * math.Sqrt(hash01(k, sRad))
			sx, sy := cx+math.Cos(ang)*r*1.15, cy+math.Sin(ang)*r*flat
			tx, ty, mat := nax, nay, matBinaryGiant
			if hash01(k, sWho) > split {
				tx, ty, mat = nbx, nby, matBinaryHot
			}
			jx, jy := (hash01(k, sJx)-0.5)*4, (hash01(k, sJy)-0.5)*2
			x, y := sx+(tx+jx-sx)*e, sy+(ty+jy-sy)*e
			ink := inkFar
			if g > 0.6 {
				ink = inkMid
			}
			c.use(mat)
			c.set(roundInt(x), roundInt(y), ink)
		}
		if g > 0.7 {
			s := (g - 0.7) / 0.3
			r := 1 + a0*0.3*s*0.9
			c.use(matBinaryGiantLimb)
			c.disc(nax, nay, r, inkMid, nil)
			c.use(matBinaryGiant)
			c.disc(nax, nay, r*0.86, inkNear, nil)
			c.use(matBinaryGiantCore)
			c.disc(nax, nay, r*0.55, inkNear, nil)
			c.use(matBinaryHot)
			c.disc(nbx, nby, 1+1.2*s, inkLight, nil)
		}
	}
	if st.event > 0 { // a flare off the remnant, each its own size, often with a puff of gas
		p := st.eventPhase()
		flare := 5 * (1 + float64(0.4*math.Abs(st.vary(992, ev)))) // never smaller than the classic
		c.use(matFlash)
		c.disc(cx, cy, 2+flare*math.Sin(p*math.Pi), inkLight, nil)
		if st.chance(1001, ev, 0.65) {
			r := 3 + float64(p*a0*0.6*(1+float64(0.3*st.vary(1002, ev))))
			tall := 0.6 * (1 + float64(0.3*st.vary(1003, ev)))
			gapSalt := astroLoopSalt(st, 1004, ev)
			c.use(matKilonova)
			for ang := 0.0; ang < 2*math.Pi; ang += 1.5 / r {
				if hash01(int(ang*90), gapSalt) < 0.4 {
					continue
				}
				c.set(roundInt(cx+float64(math.Cos(ang)*r*1.15)), roundInt(cy+float64(math.Sin(ang)*r*tall)), inkMid)
			}
		}
	}
}

// binaryPhaseShift is where in their orbit cycle n's stars are, on top of the classic phase
// (0 at seed 0): it holds for the pair's whole life, so the stars never jump.
func binaryPhaseShift(st ambientState, n int) float64 {
	return math.Pi * st.vary(990, n)
}

// binaryReadout is the HUD figure: the orbital period and the countdown to the merger at the
// current pace, then the aftermath.
func binaryReadout(pos, drift, vel float64) string {
	bp := binaryAt(pos, drift)
	switch {
	case bp.u >= binaryShellEnd:
		return "new pair forming"
	case bp.u >= binaryMergeAt+0.03:
		return "kilonova"
	case bp.u >= binaryMergeAt:
		return "merger!"
	}
	p := binaryPeriod0 * math.Pow(bp.a, 1.5)
	period := fmt.Sprintf("%.1f h", p)
	switch {
	case p < 1.0/60:
		period = fmt.Sprintf("%.0f s", p*3600)
	case p < 1:
		period = fmt.Sprintf("%.0f min", p*60)
	}
	remaining := (binaryMergeAt - bp.u) * binaryCycle
	perSec := (vel + warpIdleDrift*binaryIdleRate) / 0.12
	secs := int(remaining / perSec)
	switch {
	case secs > 99*60:
		return "period " + period
	case secs < 1:
		return "period " + period + " · merging"
	}
	return fmt.Sprintf("period %s · merger in %d:%02d", period, secs/60, secs%60)
}
