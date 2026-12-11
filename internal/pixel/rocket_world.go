package pixel

import "math"

// The world around the climb: stars, the sky's wisps and the cloud deck falling past, the pad
// with its tower and the fire and smoke out of the flame trench, and late on Earth's limb
// rising and curving beneath, its clouds drifting by and, in the coast, an orbital sunset.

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

// skyAt places something at altitude a (km) and downrange position x0 (dots, at launch) that
// sits far behind the rocket: it falls past and drifts back 1/par as fast as the climb.
func (v rocketView) skyAt(a, x0, par float64) (float64, float64) {
	per := float64(1000*v.s0) / par
	y := v.cam.py + float64((v.alt-a)*per)
	x := wrapModF(x0-float64(v.down*per), v.w+60) - 30
	return x, y
}

// drawSky draws what tells the altitude: stars coming out as the air thins, thin wisps of sky
// at their own heights falling past, and the cloud deck.
func (v rocketView) drawSky(c *dotCanvas, st ambientState) {
	// Stars: by day they come out above ~30 km; at night a few show from the ground.
	fade := chrSmooth(28, 75, v.alt)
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
	// Wisps: thin streaks of sky, each at its own height, far behind the rocket: blue low
	// down, then indigo, then gone.
	for k := 0; k < 14; k++ {
		a := 2.5 + float64(2.6*float64(k)) + float64(1.2*hash01(k, v.salt+21))
		mat, ok := v.skyMat(a)
		if !ok {
			continue
		}
		x, y := v.skyAt(a, float64(hash01(k, v.salt+22)*(v.w+60)), 40)
		if y < v.top || y >= v.bottom {
			continue
		}
		length := 8 + float64(16*hash01(k, v.salt+23))
		c.use(mat)
		for xx := int(x - length/2); xx < int(x+length/2); xx++ {
			if math.Abs(float64(xx)-x) > length*0.3 && wrapMod(xx, 2) == 1 {
				continue // a tapered streak: solid in the middle, dotted at the ends
			}
			rkSet(c, xx, int(y), inkFar)
		}
	}
	// The cloud deck: a few cumulus tops at its own height.
	deck := 2.0
	puffs := 4
	if st.seed != 0 {
		deck = 2.0 + float64(1.1*st.vary(rocketSalt+4, v.loop))
		puffs = 3 + st.pick(rocketSalt+5, v.loop, 4)
	}
	c.use(v.cloudMat())
	for j := 0; j < puffs; j++ {
		ca := deck + float64(0.25*hash01(j, v.salt+31))
		bw := 14 + float64(18*hash01(j, v.salt+32))
		x0 := hash01(j, v.salt+33) * (v.w + 60)
		if bx, _ := v.cam.at(0, 0); math.Abs(x0-30-bx) < bw*0.6 { // beside the rocket at launch
			x0 += math.Copysign(bw*1.1, x0-30-bx+0.01)
		}
		xc, yBase := v.skyAt(ca, x0, 6)
		if yBase-bw*0.5 > v.bottom || yBase < v.top-2 {
			continue
		}
		v.drawPuff(c, xc, yBase, bw, j)
	}
}

// drawPuff outlines a cumulus top: three bumps over a dotted flat base.
func (v rocketView) drawPuff(c *dotCanvas, xc, yBase, bw float64, j int) {
	bumps := [3][2]float64{{-0.28, 0.24}, {0.02, 0.34}, {0.3, 0.2}}
	for b, bp := range bumps {
		r := bw * bp[1] * (0.9 + float64(0.2*hash01(j*3+b, v.salt+34)))
		v.arc(c, xc+float64(bw*bp[0]), yBase, r, 0.7, inkMid)
	}
	for x := int(xc - bw*0.55); x < int(xc+bw*0.55); x += 2 {
		rkSet(c, x, int(yBase), inkFar)
	}
}

// arc draws the upper half of an ellipse (r across, r·squash high) standing on y.
func (v rocketView) arc(c *dotCanvas, x, y, r, squash float64, ink uint8) {
	px, py := 0.0, 0.0
	for a := 0; a <= 16; a++ {
		sn, cs := mbSinCos(float64(math.Pi*float64(a)) / 16)
		ax := x - float64(r*cs)
		ay := y - float64(float64(r*squash)*sn)
		if a > 0 {
			rkLine(c, px, py, ax, ay, ink)
		}
		px, py = ax, ay
	}
}

// drawPad draws the launch site while it's in view: the sea's horizon, the ground, the launch
// platform and its tower with the swing arms, and the fire and smoke billowing out of both
// ends of the flame trench.
func (v rocketView) drawPad(c *dotCanvas, thrust, te, flare float64) {
	s := v.s0
	altM := v.alt * 1000
	bx, by := v.cam.at(0, 0)
	deck := by + float64(altM*s)
	if deck-float64(130*s) > v.bottom {
		return
	}
	cx := bx - float64(v.down*1000*s) // the pad stays where it is as the rocket heads downrange
	ground := deck + float64(12*s)
	t := v.t
	// The sea's horizon sinks far more slowly than the pad.
	if hz := deck - 3 + float64(altM*s/25); hz < v.bottom {
		c.use(matRocketSea)
		for x := 0; x < int(v.w); x += 3 {
			rkSet(c, x, int(hz), inkFar)
		}
	}
	// The ground, and the launch platform on its pedestals.
	c.use(matRocketGround)
	for x := 0; x < int(v.w); x++ {
		rkSet(c, x, int(ground), inkMid)
	}
	ml0, ml1 := cx-float64(16*s), cx+float64(30*s)
	under := deck + float64(7*s)
	c.use(matRocketMetal)
	rkLine(c, ml0, deck, ml1, deck, inkNear)
	rkLine(c, ml0, under, ml1, under, inkMid)
	rkLine(c, ml0, deck, ml0, under, inkMid)
	rkLine(c, ml1, deck, ml1, under, inkMid)
	for _, px := range []float64{ml0 + 2, cx - float64(10*s), cx + float64(10*s), ml1 - 2} {
		rkLine(c, px, under, px, ground, inkMid)
	}
	// The launch umbilical tower: a lattice beside the rocket with its crane on top, and swing
	// arms that swing away at liftoff.
	tw := float64(2 * max(2, roundInt(float64(6*s))))
	tx := cx + float64(rkR1*s) + float64(2*max(2, roundInt(float64(3*s))))
	top := deck - float64(112*s)
	c.use(matRocketTower)
	rkLine(c, tx, deck, tx, top, inkMid)
	rkLine(c, tx+tw-1, deck, tx+tw-1, top, inkMid)
	for y := deck; y > top+tw; y -= tw {
		rkLine(c, tx, y, tx+tw-1, y-tw, inkMid)
	}
	rkLine(c, tx-float64(10*s), top, tx+tw+1, top, inkMid) // the hammerhead crane
	if t < 6 {
		swing := 1 - chrSmooth(0, 6, t)
		for _, m := range []float64{20, 41, 62, 80} {
			y := deck - float64(m*s)
			edge := cx + float64(rkR1*s)
			rkLine(c, tx-1, y, edge+float64((tx-edge)*(1-swing)), y, inkMid)
		}
	}
	// The fire and smoke out of both ends of the flame trench, along the ground.
	if t < rocketIgnite {
		return
	}
	F := v.flow
	grow := chrSmooth(rocketIgnite, rocketIgnite+14, t)
	reach := float64(v.w * 0.32)
	for i, side := range []float64{-1, 1} {
		ox := cx + float64(side*float64(14*s))
		for _, fl := range []float64{0, flare} { // the jet as it is, then Enter's flare over it
			jet := thrust * (1 - chrSmooth(0.03, 0.15, v.alt)) * (1 + float64(0.25*te)) * (1 + float64(0.35*fl))
			jet *= 1 + float64(0.08*(2*chrNoise(float64(F*0.04)+float64(i*9), v.salt+41)-1))
			if jet <= 0 {
				continue
			}
			jl := float64(reach*0.55) * jet
			for d := 0.0; d < jl; d++ {
				f := d / jl
				sn, _ := mbSinCos(float64(math.Pi * math.Min(1, float64(f*1.3))))
				rag := 1 + float64(0.45*(2*chrNoise2(float64((d-float64(F*0.9))/4), float64(i*5), v.salt+42)-1))
				hh := (1 + float64(2.5*sn)) * rag
				x := int(ox + float64(side*d))
				for yy := int(ground - hh); yy < int(ground); yy++ {
					ink, mat := inkMid, matRocketOrange
					switch {
					case f < 0.5 && float64(yy) > ground-float64(hh*0.6):
						ink, mat = inkNear, matRocketYellow
						if fl > 0.35 {
							mat = matRocketCore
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
		// Smoke and steam billow outward in a chain of puffs that grows from ignition and
		// keeps churning.
		c.use(matRocketSmoke)
		for j := 0; j < 4; j++ {
			fj := float64(j) / 4
			if grow <= fj {
				break
			}
			g := math.Min(1, (grow-fj)*4)
			churn := 1 + float64(0.12*(2*chrNoise(float64(F*0.012)+float64(j*5+i*17), v.salt+43)-1))
			r := (6 + float64(float64(j)*3.5)) * s / 0.6 * g * churn
			bxj := ox + float64(side*float64(reach*float64(0.25+float64(0.22*float64(j))))*grow)
			v.arc(c, bxj, ground-float64(float64(j)*1.5*g), r, 1, inkMid)
		}
	}
}

// drawEarth draws Earth's limb rising into the frame and curving more as the altitude grows:
// a thin band of atmosphere over it, clouds (or, at night, city lights) drifting past below,
// and in the coast an orbital sunset glowing on the limb.
func (v rocketView) drawEarth(c *dotCanvas, st ambientState) {
	rise := chrSmooth(55, 185, v.alt)
	if rise <= 0 {
		return
	}
	yl := v.bottom + 8 - float64(rise*float64(float64(v.h*0.27)+8))
	R := v.w * lerpF(4.5, 1.4, rise)
	xc := v.an.cx - float64(v.an.r*0.2)
	limb := func(x float64) float64 {
		dx := x - xc
		return yl + float64(dx*dx)/(2*R)
	}
	// The coast's sunset: the sun sinks into the limb, lighting the band orange, then night.
	tc := v.t - rocketOrbit
	coast := rocketClock(st).coast
	sunset := 0.0
	night := v.tod == 3
	if tc > 0 && v.tod != 3 { // (a night launch reaches orbit on the night side: no sunset)
		sunset = chrSmooth(coast-150, coast-95, tc) * (1 - chrSmooth(coast-78, coast-58, tc))
		if tc > coast-70 {
			night = true
		}
	}
	xs := v.an.cx - float64(v.an.r*0.55)
	// The surface below the limb: rows of cloud (or city lights) receding to the horizon,
	// nearer rows drifting back faster as the vehicle flies on.
	scroll := float64(v.down * 0.4)
	for k := 1; k <= 4; k++ {
		gap := float64(4 * mbExp(float64(1.4*mbLog(float64(k)))))
		speed := 1 + float64(0.45*float64(k))
		for x := 0; x < int(v.w); x++ {
			y := limb(float64(x)) + gap
			if y >= v.bottom || y < v.top {
				continue
			}
			X := float64(x) + float64(scroll*speed)
			if night {
				if chrNoise(X/2.3, v.salt+60+uint32(k)) > 0.86 && chrNoise(X/23, v.salt+70+uint32(k)) > 0.45 {
					c.use(matRocketCity)
					rkSet(c, x, int(y), inkFar)
				}
				continue
			}
			if chrNoise(X/float64(7+float64(2*float64(k))), v.salt+60+uint32(k)) > 0.7 {
				c.use(matRocketCloud)
				rkSet(c, x, int(y), inkFar)
			}
		}
	}
	// The limb and the band of air over it.
	type band struct {
		off float64
		mat pixelMat
		ink uint8
	}
	bands := []band{{0, matRocketEarth, inkMid}, {-3, matRocketAtmo, inkMid}}
	if night {
		bands[1] = band{-3, matRocketAtmoDim, inkFar}
	}
	for _, b := range bands {
		prev := 0.0
		for x := 0; x < int(v.w); x++ {
			y := limb(float64(x)) + b.off
			mat := b.mat
			if b.off < 0 && sunset > 0 && math.Abs(float64(x)-xs) < float64(float64(v.an.r*0.5)*sunset) {
				mat = matRocketSunset
			}
			c.use(mat)
			if x > 0 {
				rkLine(c, float64(x-1), prev, float64(x), y, b.ink)
			}
			prev = y
		}
	}
	if sunset > 0 {
		// A golden glow over the band near the sun, and the sun's disc sinking into the limb.
		c.use(matRocketSunGlow)
		spread := float64(float64(v.an.r*0.3) * sunset)
		for x := int(xs - spread); x <= int(xs+spread); x++ {
			if wrapMod(x, 2) == 0 {
				rkSet(c, x, int(limb(float64(x))-5), inkMid)
			}
		}
		sink := chrSmooth(coast-110, coast-75, tc)
		r := 2.5
		sy := limb(xs) - 3 - r + float64(sink*(2*r+2))
		c.use(matRocketSun)
		c.disc(xs, sy, r, inkNear, func(x, y int) bool { return float64(y) < limb(float64(x))-3 })
	}
}
