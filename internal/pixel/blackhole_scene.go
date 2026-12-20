package pixel

import "math"

// Cosmic system around the centered black hole:
//   - a distant lensed background galaxy sheared into a tangential Einstein arc (+ faint counter-arc);
//   - a companion red giant in the upper-left feeding a sweeping curved tidal gas stream into the disk;
//   - a dark crescent world (with a tiny orbiting moon) gliding behind and in front of the hole,
//     lit gold on its accretion-disk-facing hemisphere with a cool blue terminator glint;
//   - faint relativistic polar jets along the spin axis that brighten when matter plunges in;
//   - organic accretion-disk flares from captured visitors and inner-disk magnetic reconnection.

const (
	bhCompanionPeriod = 960.0 // ticks (~115 s) for one stately outer orbit of the companion red giant
	bhPlanetPeriod    = 540.0 // ticks (~65 s) for one calm orbit of the crescent world
	bhMoonPeriod      = 112.0 // ticks (~13.5 s) for the moon around the crescent world
	bhGlintPeriod     = 96.0  // ticks (~11.5 s) between subtle magnetic reconnection knots in the disk
	bhImpactLife      = 46.0  // ticks (~5.5 s) a captured visitor's impact flare shears round the disk
)

// ambientDiskFlares returns organic, warm accretion-disk flares currently active:
// capture-impact flares from visitors plunging into the inner disk, plus subtle
// periodic magnetic reconnection knots so the disk stays visibly dynamic at rest.
func (field bhView) ambientDiskFlares(st ambientState, now float64) []bhSpot {
	var out []bhSpot
	if now < 0 {
		return out
	}

	// 1. Capture impact flare (only for captured bodies, not slingshot ships).
	slot := int(now / bhSlot)
	for s := max(0, slot-1); s <= slot; s++ {
		p := field.passForSlot(st, s)
		if p.slingshot {
			continue
		}
		impactStart := p.start + 0.86*p.duration
		age := now - impactStart
		if age < 0 || age >= bhImpactLife {
			continue
		}
		u := age / bhImpactLife
		env := smoothstep(0, 0.14, u) * (1 - smoothstep(0.55, 1, u))
		impactTheta := p.angle + p.sweep*(0.3*0.86*0.86+0.7*math.Pow(0.86, 4))
		phi0 := wrapModF(impactTheta/(2*math.Pi), 1)
		out = append(out, bhSpot{
			r:       8.2,
			phiT:    phi0 + bhSpin*0.72*u,
			amp:     0.88 * env,
			width:   1.7 + 3.0*u,
			rad:     1.1,
			age:     age,
			warm:    true,
			natural: true,
		})
	}

	// 2. Subtle inner-disk magnetic reconnection knot: blooms smoothly in the inner rings,
	//    shears along the Keplerian flow, and fades back into the disk.
	gSlot := int(now / bhGlintPeriod)
	gSalt := st.mix(9210)
	gStart := float64(gSlot)*bhGlintPeriod + 10 + 26*hash01(gSlot, gSalt)
	gLife := 44.0 + 14.0*hash01(gSlot, gSalt+1)
	if age := now - gStart; age >= 0 && age < gLife {
		u := age / gLife
		env := smoothstep(0, 0.22, u) * (1 - smoothstep(0.58, 1, u))
		r := 7.4 + 3.2*hash01(gSlot, gSalt+2)
		phi0 := 0.15 + 0.70*hash01(gSlot, gSalt+3)
		out = append(out, bhSpot{
			r:       r,
			phiT:    phi0 + bhSpin*0.48*u,
			amp:     0.58 * env,
			width:   1.5 + 2.6*u,
			rad:     0.95,
			age:     age,
			warm:    true,
			natural: true,
		})
	}

	return out
}

// jetPower returns [0, 1] measuring how strongly the polar jets should brighten right now,
// driven by Enter's hot spot or a captured visitor plunging into the inner disk.
func (field bhView) jetPower(st ambientState, now float64, spots []bhSpot) float64 {
	power := 0.0
	for _, sp := range spots {
		if p := clampF(sp.amp*0.85, 0, 1); p > power {
			power = p
		}
	}
	if now >= 0 {
		slot := int(now / bhSlot)
		for s := max(0, slot-1); s <= slot; s++ {
			p := field.passForSlot(st, s)
			if p.slingshot {
				continue
			}
			age := now - (p.start + 0.84*p.duration)
			if age >= 0 && age < 38 {
				u := age / 38
				pulse := smoothstep(0, 0.16, u) * (1 - smoothstep(0.45, 1, u)) * 0.75
				if pulse > power {
					power = pulse
				}
			}
		}
	}
	return clampF(power, 0, 1)
}

// drawLensedGalaxy projects a small distant spiral galaxy behind the black hole through
// the exact same Schwarzschild lensing map as the stars, shearing it into a delicate
// tangential Einstein arc (plus a faint counter-arc on the far side of the ring).
func (v bhView) drawLensedGalaxy(c *dotCanvas, st ambientState) {
	salt := st.mix(7460)
	// Place the source galaxy in the upper-right behind the hole so it shears into a thin,
	// graceful concentric Einstein arc clearly separated from the accretion disk's top arch.
	ang := -0.78 + st.vary(9350, 0)*0.18
	srcR := 14.5 + st.vary(9351, 0)*1.8 // in M
	gx0 := math.Cos(ang) * srcR * bhStretch * v.s
	gy0 := math.Sin(ang) * srcR * v.s
	// Tangential unit vector around the black hole so the lensed image reads as a thin arc.
	tx, ty := -math.Sin(ang), math.Cos(ang)
	rx, ry := math.Cos(ang), math.Sin(ang)
	arcLen := 5.2 * v.s
	arcThick := 0.85 * v.s

	for i := 0; i < 42; i++ {
		// Smooth bell distribution along the tangential arc, thin radially.
		s := (hash01(i, salt) + hash01(i, salt+1) - 1.0) // [-1, 1] peaked at 0
		n := (hash01(i, salt+2) - 0.5) * 2
		// Gently curve the source slightly along the Einstein circle as well.
		x := gx0 + (tx*s*arcLen + rx*n*arcThick) * bhStretch
		y := gy0 + ty*s*arcLen + ry*n*arcThick
		r := math.Hypot(x/bhStretch, y) / v.s
		if r < 0.2 {
			continue
		}
		s1 := bhStarRadius(r) / r
		core := 1 - math.Abs(s)
		ink, mat := inkFar, matShoreStar
		switch {
		case core > 0.78 && math.Abs(n) < 0.45:
			ink, mat = inkMid, matCometIon
		case core > 0.48:
			ink, mat = inkFar, matBHStar
		default:
			ink, mat = inkFar, matBHStarDim
		}
		c.use(mat)
		c.set(int(math.Floor(v.cx+x*s1)), int(math.Floor(v.cy+y*s1)), ink)

		// Faint secondary counter-arc on the opposite lower-left side of the Einstein ring.
		if i%3 == 0 && r < 22 {
			s2 := -bhStarRadius(-r) / r
			c.use(matShoreStar)
			c.set(int(math.Floor(v.cx+x*s2)), int(math.Floor(v.cy+y*s2)), inkFar)
		}
	}
}

// companionPos returns the orbiting red-orange donor giant's centre, radius, and whether it
// is on the near side (front=true) or far side (front=false) of the black hole.
// Returns ok=false when the column is too narrow to hold it cleanly outside the accretion disk.
func (field bhView) companionPos(v bhView, st ambientState, now float64) (cx, cy, rad float64, front bool, ok bool) {
	if field.w < 104 || field.h < 76 {
		return 0, 0, 0, false, false
	}
	// Stately tilted outer orbit starting in the upper-left quadrant, gliding slowly behind
	// the black hole and sweeping across the foreground with its tidal stream following it.
	phase := now*(2*math.Pi/bhCompanionPeriod) - 2.38 + st.vary(9301, 0)*math.Pi
	rx := clampF(float64(field.w)*0.40, 21*bhStretch*v.s, float64(field.w)*0.44)
	ry := clampF(float64(field.h)*0.33, 14*v.s, float64(field.h)*0.39)
	const tilt = 10 * math.Pi / 180
	ct, stilt := math.Cos(tilt), math.Sin(tilt)
	ox := rx * math.Cos(phase)
	oy := ry * math.Sin(phase)
	cx = v.cx + ox*ct - oy*stilt
	cy = v.cy + ox*stilt + oy*ct
	rad = clampF(1.85*v.s, 2.8, 4.6)
	front = math.Sin(phase) >= 0
	if math.Hypot((cx-v.cx)/(bhStretch*v.s), (cy-v.cy)/v.s) < 12 {
		return 0, 0, 0, false, false
	}
	return cx, cy, rad, front, true
}

// drawCompanion draws the orbiting companion red giant (Roche-lobe elongated toward the hole)
// and a sweeping Coriolis tidal gas stream feeding into the accretion disk, either behind
// (front=false) or in front of (front=true) the disk.
func (field bhView) drawCompanion(c *dotCanvas, v bhView, st ambientState, now float64, front bool) {
	sx, sy, rad, isFront, ok := field.companionPos(v, st, now)
	if !ok || isFront != front {
		return
	}

	toX, toY := v.cx-sx, v.cy-sy
	dist := math.Hypot(toX, toY)
	if dist < 1 {
		return
	}
	ux, uy := toX/dist, toY/dist
	px, py := -uy, ux

	// 1. Curved tidal accretion stream (Roche-lobe overflow) sweeping from the star's inner
	//    Lagrange point gracefully into the outer disk rim along the prograde orbital curve.
	sr, cr := math.Sin(bhRoll), math.Cos(bhRoll)
	starAngle := math.Atan2((sy-v.cy)/v.s, (sx-v.cx)/(bhStretch*v.s))
	joinAngle := starAngle + 0.42
	diskX := 13.5 * bhStretch * v.s * math.Cos(joinAngle)
	diskY := 3.6 * v.s * math.Sin(joinAngle)
	endX := v.cx + diskX*cr - diskY*sr
	endY := v.cy + diskX*sr + diskY*cr

	p0x, p0y := sx+ux*rad*bhStretch*1.12, sy+uy*rad*1.12
	// Graceful inward Coriolis sweep that glides tangentially into the disk shoulder.
	p1x := lerpF(p0x, endX, 0.36) - px*dist*0.14
	p1y := lerpF(p0y, endY, 0.36) - py*dist*0.14
	p2x := lerpF(p0x, endX, 0.74) - px*dist*0.05
	p2y := lerpF(p0y, endY, 0.74) - py*dist*0.05

	bezier := func(t float64) (x, y float64) {
		it := 1 - t
		b0 := it * it * it
		b1 := 3 * it * it * t
		b2 := 3 * it * t * t
		b3 := t * t * t
		return b0*p0x + b1*p1x + b2*p2x + b3*endX, b0*p0y + b1*p1y + b2*p2y + b3*endY
	}

	flow := bhClock(st) * 0.0085
	streamSalt := st.mix(9310)
	streamN := min(max(int(dist*0.95), 34), 92)
	for i := 0; i < streamN; i++ {
		t := wrapModF(hash01(i, streamSalt)+flow*(0.75+0.5*hash01(i, streamSalt+1)), 1)
		x, y := bezier(t)
		// Funnel narrows leaving L1, stays slender in mid-flight, then fans gently into the disk.
		spread := (1.25*(1-t)*(1-t) + 0.55 + 2.3*t*t) * clampF(v.s*0.52, 0.65, 1.45)
		jitter := (hash01(i, streamSalt+2) + hash01(i, streamSalt+4) - 1.0) * spread
		x += px * jitter
		y += py * jitter
		ix, iy := int(math.Floor(x)), int(math.Floor(y))
		if math.Hypot((float64(ix)+0.5-v.cx)/bhStretch, float64(iy)+0.5-v.cy) < bhBc*v.s*1.15 {
			continue
		}
		var ink uint8
		var mat pixelMat
		switch {
		case t < 0.30:
			ink, mat = inkFar, matBHEmber
			if hash01(i, streamSalt+3) < 0.4 {
				mat = matBHRed
			}
		case t < 0.70:
			ink, mat = inkFar, matBHRed
			if hash01(i, streamSalt+3) < 0.42 {
				ink, mat = inkMid, matBHOrange
			}
		default:
			ink, mat = inkMid, matBHOrange
			if hash01(i, streamSalt+3) < 0.45 {
				mat = matBHAmber
			}
		}
		c.use(mat)
		c.set(ix, iy, ink)
	}

	// 2. Companion red giant: Roche-lobe teardrop elongated toward the black hole,
	//    warm bright photosphere, deep red-orange limb darkening, and delicate corona.
	extX := int(math.Ceil(rad*bhStretch*1.75)) + 1
	extY := int(math.Ceil(rad*1.75)) + 1
	scx, scy := int(math.Floor(sx)), int(math.Floor(sy))
	for j := -extY; j <= extY; j++ {
		for i := -extX; i <= extX; i++ {
			fx := float64(i) / (rad * bhStretch)
			fy := float64(j) / rad
			along := fx*ux + fy*uy
			perp := -fx*uy + fy*ux
			if along > 0 {
				along /= 1.32 // Roche-lobe tidal distortion facing the black hole
			}
			r2 := along*along + perp*perp
			if r2 > 1.04 {
				continue
			}
			ix, iy := scx+i, scy+j
			switch {
			case r2 < 0.24:
				c.use(matBinaryGiantCore)
				c.set(ix, iy, inkLight)
			case r2 < 0.56:
				c.use(matBHGold)
				c.set(ix, iy, inkNear)
			case r2 < 0.82:
				c.use(matBHOrange)
				c.set(ix, iy, inkMid)
			default:
				c.use(matBinaryGiantLimb)
				c.set(ix, iy, inkMid)
			}
		}
	}
	// Delicate outer stellar corona specks.
	for i := 0; i < 12; i++ {
		ang := float64(i)*(2*math.Pi/12) + hash01(i, streamSalt+9)*0.4
		crad := rad * (1.22 + 0.55*hash01(i, streamSalt+10))
		cxDot := int(math.Floor(sx + math.Cos(ang)*crad*bhStretch))
		cyDot := int(math.Floor(sy + math.Sin(ang)*crad))
		c.use(matBHEmber)
		c.set(cxDot, cyDot, inkFar)
	}
}

// planetOrbit computes the crescent world's screen position, radius, and whether it is on the
// near side (front=true) or far side (front=false) of the black hole.
func (field bhView) planetOrbit(v bhView, st ambientState, now float64) (px, py, rad float64, front bool, ok bool) {
	if field.w < 84 || field.h < 60 {
		return 0, 0, 0, false, false
	}
	// Start in the lower-right open space cleanly below the right disk wing,
	// gliding slowly across the lower front, round the left, and behind the hole's shadow.
	phase := now*(2*math.Pi/bhPlanetPeriod) + 1.15 + st.vary(9320, 0)*math.Pi
	rx := math.Min(float64(field.w)*0.40, math.Max(22*bhStretch*v.s, float64(field.w)*0.33))
	ry := math.Min(float64(field.h)*0.33, math.Max(13.0*v.s, float64(field.h)*0.26))
	const tilt = -8 * math.Pi / 180
	ct, stilt := math.Cos(tilt), math.Sin(tilt)
	ox := rx * math.Cos(phase)
	oy := ry * math.Sin(phase)
	px = v.cx + ox*ct - oy*stilt
	py = v.cy + ox*stilt + oy*ct
	rad = clampF(2.05*v.s, 2.8, 5.2)
	front = math.Sin(phase) >= 0
	return px, py, rad, front, true
}

// drawPlanet renders the orbiting crescent world (plus a tiny orbiting moon) either behind
// (front=false) or in front of (front=true) the black hole's accretion disk. Its dark side
// eclipses stars behind it; the hemisphere facing the black hole glows with a warm golden
// crescent and a cool blue ocean/atmosphere sheen along the terminator.
func (field bhView) drawPlanet(c *dotCanvas, v bhView, st ambientState, now float64, front bool) {
	px, py, rad, isFront, ok := field.planetOrbit(v, st, now)
	if !ok || isFront != front {
		return
	}
	lx, ly := v.cx-px, v.cy-py
	ld := math.Hypot(lx, ly)
	if ld < 1 {
		return
	}
	lx, ly = lx/ld, ly/ld

	// Tiny moon orbiting the planet: draw behind planet first if on its far half.
	moonPhase := now*(2*math.Pi/bhMoonPeriod) + 1.1 + st.vary(9325, 0)*math.Pi
	mx := px + math.Cos(moonPhase)*rad*2.25*bhStretch
	my := py + math.Sin(moonPhase)*rad*1.15
	moonFront := math.Sin(moonPhase) >= 0
	drawMoon := func() {
		if rad < 3.0 {
			return
		}
		mcx, mcy := int(math.Floor(mx)), int(math.Floor(my))
		mrad := math.Max(1.0, rad*0.26)
		ext := int(math.Ceil(mrad*bhStretch)) + 1
		for j := -ext; j <= ext; j++ {
			for i := -ext; i <= ext; i++ {
				nx := float64(i) / (mrad * bhStretch)
				ny := float64(j) / mrad
				if nx*nx+ny*ny > 1 {
					continue
				}
				ix, iy := mcx+i, mcy+j
				if ix < 0 || iy < 0 || ix >= c.w || iy >= c.h {
					continue
				}
				k := iy*c.w + ix
				c.ink[k], c.mat[k] = inkNone, matNone
				if nx*lx+ny*ly > 0.05 {
					c.use(matBHPale)
					c.set(ix, iy, inkNear)
				} else {
					c.use(matBHStarDim)
					c.set(ix, iy, inkFar)
				}
			}
		}
	}

	if !moonFront {
		drawMoon()
	}

	extX := int(math.Ceil(rad*bhStretch)) + 1
	extY := int(math.Ceil(rad)) + 1
	bcx, bcy := int(math.Floor(px)), int(math.Floor(py))
	for j := -extY; j <= extY; j++ {
		for i := -extX; i <= extX; i++ {
			nx := float64(i) / (rad * bhStretch)
			ny := float64(j) / rad
			r2 := nx*nx + ny*ny
			if r2 > 1 {
				continue
			}
			ix, iy := bcx+i, bcy+j
			if ix < 0 || iy < 0 || ix >= c.w || iy >= c.h {
				continue
			}
			// Opaque sphere: dark hemisphere eclipses stars behind it.
			k := iy*c.w + ix
			c.ink[k], c.mat[k] = inkNone, matNone

			nz := math.Sqrt(math.Max(0, 1-r2))
			lit := nx*lx + ny*ly + 0.16*nz
			switch {
			case lit > 0.66:
				// Bright limb directly facing the blazing accretion disk.
				c.use(matBHCream)
				c.set(ix, iy, inkLight)
			case lit > 0.44:
				c.use(matBHGold)
				c.set(ix, iy, inkNear)
			case lit > 0.24:
				c.use(matBHAmber)
				c.set(ix, iy, inkMid)
			case lit > 0.08:
				// Cool deep-blue atmospheric / ocean glint along the terminator (Miller's planet).
				if r2 > 0.58 {
					c.use(matCometIon)
					c.set(ix, iy, inkFar)
				} else {
					c.use(matEarthOcean)
					c.set(ix, iy, inkFar)
				}
			case r2 > 0.70:
				// Subtle dark limb silhouette all round so the sphere's full mass reads cleanly.
				c.use(matShoreStar)
				c.set(ix, iy, inkFar)
			}
		}
	}

	if moonFront {
		drawMoon()
	}
}

// drawJets draws faint, collimated relativistic polar outflows along the black hole's spin axis
// (perpendicular to the disk's -6° roll). Whisper-quiet at rest, brightening smoothly when
// captured matter plunges into the disk or Enter lights a hot spot.
func (v bhView) drawJets(c *dotCanvas, st ambientState, now, power float64) {
	ax, ay := -math.Sin(bhRoll), -math.Cos(bhRoll)
	px, py := -ay, ax

	minDist := 11.2 * v.s
	maxDist := math.Min(float64(c.h)*0.45, (23.0+14.0*power)*v.s)
	if maxDist <= minDist+4 {
		return
	}
	knotsPerPole := 12 + int(math.Round(24*power))
	jetSalt := st.mix(9340)
	flow := now * 0.018

	for _, dir := range [...]float64{1, -1} {
		for i := 0; i < knotsPerPole; i++ {
			id := i
			if dir < 0 {
				id += 100
			}
			u := wrapModF(hash01(id, jetSalt)+flow*(0.8+0.4*hash01(id, jetSalt+1)), 1)
			d := lerpF(minDist, maxDist, u)
			halfW := (0.55 + 2.1*u) * clampF(v.s*0.5, 0.6, 1.4)
			off := (hash01(id, jetSalt+2) - 0.5) * 2 * halfW
			x := v.cx + (dir*ax*d+px*off)*bhStretch
			y := v.cy + dir*ay*d + py*off
			ix, iy := int(math.Floor(x)), int(math.Floor(y))
			if ix < 0 || iy < 0 || ix >= c.w || iy >= c.h {
				continue
			}
			fade := 1 - smoothstep(0.55, 1, u)
			if fade <= 0.05 {
				continue
			}
			ink := inkFar
			mat := matShoreStar
			switch {
			case power > 0.35 && u < 0.55 && hash01(id, jetSalt+3) < 0.65:
				ink, mat = inkMid, matCometIon
				if power > 0.65 && u < 0.30 {
					ink, mat = inkNear, matBHWhite
				}
			case power > 0.15 && u < 0.7:
				ink, mat = inkFar, matCometIon
			case hash01(id, jetSalt+3) < 0.45:
				mat = matBHStarDim
			}
			c.use(mat)
			c.set(ix, iy, ink)
		}
	}
}
