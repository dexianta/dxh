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
// /pixel blackhole: a swirling particle accretion disk around a black shadow, its far side
// lensed up and over the top, the whole system rolled a little off level. The core sits low in the open space to the right of the
// conversation while the disk sweeps across the whole screen behind it. Inner gas orbits
// fastest; typing spins the disk up and smears it into streaks (at rest it turns very
// slowly), and Enter fires tapered jets with bright knots from both poles.

const (
	holeTilt     = 0.1  // vertical squash of the disk (nearly edge-on, so it stays a thin band)
	holeRoll     = -0.7 // the whole system tilts ~40° to the left, so the jets cut diagonally across the screen
	holeSpinDots = 70.0 // dots of travel per radian at the inner edge
	holeIdleRate = 1.5  // spin per dot of idle drift
)

// holeGeometry places the hole: core in the open area below the floating cards, a little
// left of its centre and just above mid-height (sized so the halo and lower arc fit), with the
// disk reaching the far edge of the screen. Narrow screens centre it.
func holeGeometry(c *dotCanvas, an spaceAnchor) (cx, cy, rs, R float64) {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	openH := an.bottom - an.top
	if an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx = an.cx - an.r*0.12
		cy = an.top + openH*0.47
		rs = math.Min(an.r*0.5, openH*0.26)
	} else {
		cx, cy = w/2, (top+bottom)/2
		rs = math.Min(w*0.1, (bottom-top)*0.22)
	}
	rs = math.Max(rs, 6)
	R = math.Max(cx, w-cx) * 1.05
	return cx, cy, rs, R
}

func drawBlackHoleField(c *dotCanvas, an spaceAnchor, st ambientState) {
	h := float64(c.h)
	cx, cy, rs, R := holeGeometry(c, an)
	// at maps a point in the hole's own frame (x along the disk, y towards its south pole)
	// onto the screen, applying the roll.
	cr, sr := math.Cos(holeRoll), math.Sin(holeRoll)
	at := func(lx, ly float64) (float64, float64) {
		return cx + lx*cr - ly*sr, cy + lx*sr + ly*cr
	}
	rin := rs * 1.55 // inner edge of the disk
	spin := (st.pos + st.drift*holeIdleRate) / holeSpinDots
	flare := 0.0
	if st.event > 0 {
		flare = math.Sin(st.eventPhase() * math.Pi)
	}
	drawBackdropStars(c, 711, 0.0014)
	// Starlight bends around the hole: clear a lensing halo in the backdrop.
	for y := int(cy - rs*2.2); y <= int(cy+rs*2.2); y++ {
		for x := int(cx - rs*2.6); x <= int(cx+rs*2.6); x++ {
			if math.Hypot((float64(x)-cx)/1.15, float64(y)-cy) < rs*2.1 {
				c.clear(x, y)
			}
		}
	}
	// Temperature by distance from the inner edge; the side coming towards us runs hotter.
	diskMat := func(r float64, approaching bool) (uint8, pixelMat) {
		k := r / rin
		if approaching {
			k *= 0.9
		}
		switch {
		case k < 1.35:
			return inkLight, matDiskHot
		case k < 2.6:
			return inkNear, matDiskWarm
		case k < 6:
			return inkMid, matDiskCool
		default:
			return inkFar, matDiskEmber
		}
	}
	n := int(math.Min(1500, math.Max(300, R*4.5)))
	smear := math.Min(0.22, st.vel*0.07)
	if st.event > 0 {
		smear += 0.08
	}
	// Particle k orbits at radius r with angular speed ∝ r^-1.5 (inner gas races).
	particle := func(k int) (r, phi, omega float64) {
		u := hash01(k, 731)
		r = rin + (R-rin)*math.Pow(u, 1.7) // denser near the hole, thinning out to the far edge
		omega = math.Pow(rin/r, 1.5)
		phi = hash01(k, 732)*2*math.Pi + spin*omega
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
			x, y := at(math.Cos(phi)*r, math.Sin(phi)*r*holeTilt)
			c.use(mat)
			if smear > 0.01 {
				tail := phi - smear*omega
				tx, ty := at(math.Cos(tail)*r, math.Sin(tail)*r*holeTilt)
				c.lineF(tx, ty, x, y, ink)
			} else {
				c.set(roundInt(x), roundInt(y), ink)
			}
		}
	}
	// 1. Far side of the disk, behind the hole.
	drawParticles(false)
	// 2. The far side lensed into a halo over the top (and a thin one underneath).
	for k := 0; k < n; k++ {
		r, phi, _ := particle(k)
		if r > rin*2.2 {
			continue
		}
		ink, mat := diskMat(r, math.Cos(phi) < 0)
		a := math.Mod(phi, 2*math.Pi)
		lr := rs * (1.18 + 0.55*clampF((r-rin)/(rin*1.2), 0, 1))
		c.use(mat)
		ux, uy := at(math.Cos(a)*lr*1.08, -math.Abs(math.Sin(a))*lr) // upper arc
		c.set(roundInt(ux), roundInt(uy), ink)
		if k%3 == 0 { // fainter lower arc
			bx, by := at(math.Cos(a)*lr*0.98, math.Abs(math.Sin(a))*lr*0.82)
			c.set(roundInt(bx), roundInt(by), inkMid)
		}
	}
	// 3. The shadow: nothing escapes — but it isn't dead. A faint glow softens the rim and a
	// very dim swirl turns inside, as if the hole were dragging space round with it.
	for y := int(cy - rs - 1); y <= int(cy+rs+1); y++ {
		for x := int(cx - rs - 1); x <= int(cx+rs+1); x++ {
			if math.Hypot(float64(x)-cx, float64(y)-cy) <= rs {
				c.clear(x, y)
			}
		}
	}
	c.use(matDiskEmber)
	for y := int(cy - rs); y <= int(cy+rs); y++ {
		for x := int(cx - rs); x <= int(cx+rs); x++ {
			d := math.Hypot(float64(x)-cx, float64(y)-cy)
			if d > rs-1 || d < rs*0.72 {
				continue
			}
			f := (d - rs*0.72) / (rs * 0.28) // 0 deep inside → 1 at the rim
			if dither(x, y, 0.26*f*f) {
				c.set(x, y, inkFar)
			}
		}
	}
	for arm := 0; arm < 3; arm++ {
		for s := 0.0; s < 1; s += 0.6 / rs {
			r := rs * (0.16 + 0.58*s)
			th := float64(arm)*2*math.Pi/3 + 2.8*s + spin*1.6
			x, y := roundInt(cx+math.Cos(th)*r), roundInt(cy+math.Sin(th)*r)
			if dither(x, y, 0.42*(1-s*0.5)) {
				c.set(x, y, inkFar)
			}
		}
	}
	// 4. Photon ring: brighter on the side swinging towards us, with two hot spots orbiting it
	// so the rim shimmers (they race when you type, drift at rest). A fainter secondary ring
	// sits just inside. The whole ring flares on Enter.
	ax, ay := at(-1, 0)
	approach := math.Atan2(ay-cy, ax-cx)
	angDiff := func(a, b float64) float64 { return math.Remainder(a-b, 2*math.Pi) }
	hot := [2]float64{spin * 2.2, spin*2.2 + math.Pi}
	ringR := rs + 1
	for t := 0.0; t < 2*math.Pi; t += 0.45 / ringR {
		b := 0.5 + 0.4*math.Cos(angDiff(t, approach))
		for _, hs := range hot {
			d := angDiff(t, hs)
			b += 0.9 * math.Exp(-d*d/0.05)
		}
		b += flare * 0.6
		x, y := cx+math.Cos(t)*ringR, cy+math.Sin(t)*ringR
		if !dither(roundInt(x), roundInt(y), math.Min(1, b*1.25)) {
			continue // the dim side breaks into a dotted thread
		}
		switch {
		case b > 1.05:
			c.use(matFlash)
		case b > 0.6:
			c.use(matDiskHot)
		default:
			c.use(matDiskWarm)
		}
		c.set(roundInt(x), roundInt(y), inkLight)
		if b > 0.95 { // bright stretches run thicker
			c.set(roundInt(cx+math.Cos(t)*(ringR+1)), roundInt(cy+math.Sin(t)*(ringR+1)), inkLight)
		}
	}
	c.use(matDiskWarm)
	r2 := rs - 1.8
	for t := 0.0; t < 2*math.Pi; t += 0.9 / r2 {
		b := 0.45 + 0.45*math.Cos(angDiff(t, approach)) + flare*0.3
		x, y := roundInt(cx+math.Cos(t)*r2), roundInt(cy+math.Sin(t)*r2)
		if dither(x, y, 0.6*b) {
			c.set(x, y, inkMid)
		}
	}
	// The inner edge of the disk passes in front of the shadow as a clean, glowing band.
	for phi := 0.05; phi < math.Pi-0.05; phi += 0.4 / rin {
		for r := rin; r < rin*1.6; r += 0.8 {
			lx := math.Cos(phi) * r
			if math.Abs(lx) > rs*1.25 {
				continue
			}
			x, y := at(lx, math.Sin(phi)*r*holeTilt)
			ix, iy := roundInt(x), roundInt(y)
			k := math.Pow(rin/r, 2)
			if !dither(ix, iy, 0.62*k+flare*0.2) {
				continue
			}
			if k > 0.7 {
				c.use(matDiskHot)
				c.set(ix, iy, inkLight)
			} else {
				c.use(matDiskWarm)
				c.set(ix, iy, inkNear)
			}
		}
	}
	// 5. Near side of the disk sweeps in front of the shadow.
	drawParticles(true)
	// Jets: a faint beam from each pole running all the way to the screen edge, brighter as
	// you type (knots of light ride up the beam with the spin) and a bright burst on Enter.
	w := float64(c.w)
	energy := smoothstep(0, pixelMaxVel*0.85, st.vel)
	burst := 0.0
	if st.event > 0 {
		burst = math.Sin(st.eventPhase() * math.Pi)
	}
	reach := math.Hypot(w, h)
	c.use(matJet)
	for _, sgn := range []float64{-1, 1} {
		for d := rs + 2; d < reach; d += 0.7 {
			px, py := at(0, sgn*d)
			if px < -4 || py < -4 || px > w+4 || py > h+4 {
				break
			}
			f := (d - rs) / reach
			width := 0.5 + f*5 + burst*1.2
			base := 0.24 + 0.3*energy + 0.45*burst
			pulse := 0.75 + 0.25*math.Sin(d*0.35-spin*6)
			for o := -width; o <= width; o += 0.7 {
				k := base * pulse * (1 - f*0.55) * (1 - math.Abs(o)/(width+0.5))
				jx, jy := at(o, sgn*d)
				x, y := roundInt(jx), roundInt(jy)
				if dither(x, y, k) {
					ink := inkMid
					if math.Abs(o) < 0.8 && k > 0.35 {
						ink = inkNear
					}
					c.set(x, y, ink)
				}
			}
		}
	}
	// Knots riding up the beam: driven by the spin while typing, racing out on Enter.
	knots := 0
	switch {
	case burst > 0:
		knots = 4
	case energy > 0.25:
		knots = 2
	}
	c.use(matFlash)
	for k := 0; k < knots; k++ {
		phase := math.Mod(spin*0.35+float64(k)/float64(max(knots, 1))+st.eventPhase()*1.5, 1)
		d := rs + 2 + phase*math.Min(reach, h*1.2)
		for _, sgn := range []float64{-1, 1} {
			kx, ky := at(0, sgn*d)
			c.disc(kx, ky, 1.1+burst*0.6, inkLight, nil)
		}
	}
}
