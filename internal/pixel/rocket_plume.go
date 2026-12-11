package pixel

import "math"

// The flames. Each is drawn in its own frame, d dots downstream of the engines' exit plane and
// w dots across, so it trails along the flight path however far the stack has pitched over.
// Its life is noise carried downstream by the flow clock: ragged edges that billow and stream
// away, turbulence moving through the body of the flame, a length that flickers and a core that
// breathes, shimmering shock diamonds anchored near the nozzles, and streaks of glowing gas and
// soot trailing off the end. Each cell takes one colour, from its centre, so the flame's colour
// regions flow cell by cell while its edges stay ragged at dot level.

// rkPlume is one engine cluster's flame.
type rkPlume struct {
	thrust float64 // 0..1
	te     float64 // typing's swell
	fl     rkFlare // Enter
	out    float64 // 0..1: how far it has gone out after cutoff (it fades and falls away)
	centre bool    // the centre engine is burning
}

// rkBand is what one spot of flame looks like.
type rkBand struct {
	mat   pixelMat
	ink   uint8
	solid bool // part of the flame's body (cells share one colour), not a contour or streak
}

// rkWave is a smooth wobble in [-1, 1] at phase x (FMA-safe).
func rkWave(x float64) float64 {
	s, _ := mbSinCos(x)
	return s
}

// plumeFrame returns the screen origin of a flame leaving the engines at m metres (u across),
// and its downstream and across unit vectors.
func (v rocketView) plumeFrame(m, u float64) (ox, oy, dx, dy, lx, ly float64) {
	ox, oy = v.cam.at(m, u)
	return ox, oy, -v.cam.sa, v.cam.ca, v.cam.ca, v.cam.sa
}

// drawKerosene draws the F-1s' flame: bright orange-yellow with a dark, fuel-rich sheath just
// below the nozzles and shock diamonds at low altitude, swelling into a wide, soft plume ball
// that drifts and breathes as the air thins.
func (v rocketView) drawKerosene(c *dotCanvas, p rkPlume) {
	if p.thrust <= 0 {
		return
	}
	if p.fl.k > 0 { // Enter only adds light: the flame as it is, then the flare over it
		calm := p
		calm.fl = rkFlare{}
		v.drawKerosene(c, calm)
	}
	s := v.cam.s
	ex := chrSmooth(6, 62, v.alt)
	hr := float64(rocketHeight * v.s0)
	W := float64(2 * rkR1 * s)
	half0 := W / 2
	F := v.flow
	salt := v.salt + 101
	flick := 1 + float64(0.07*(2*chrNoise(float64(F*0.035), salt)-1)) + float64(0.03*(2*chrNoise(float64(F*0.13), salt+1)-1))
	L := hr * (0.95 + float64(0.6*ex)) * (1 + float64(0.15*p.te)) * (1 + float64(0.12*p.fl.k)) * p.thrust * flick
	if L < 2 {
		return
	}
	// The plume ball high up: it swells and drifts a little from side to side.
	rb := math.Min(float64(hr*0.36), float64(v.an.r*0.5)) * ex * (1 + float64(0.06*(2*chrNoise(float64(F*0.012), salt+2)-1)))
	drift := float64(rb*0.06) * (2*chrNoise(float64(F*0.008), salt+3) - 1)
	qs := 1 - float64(0.72*ex) // the solid flame shrinks inside the ball
	soot := float64((3+float64(2*(1-ex)))*s/0.6) * (1 - chrSmooth(0.2, 0.5, ex))
	breath := float64(0.06 * rkWave(float64(F*2*math.Pi/52)))
	hwAt := func(d float64) float64 {
		f := d / L
		hc := half0 + 1.5 + float64(d*0.07)
		if f > 0.7 {
			hc *= 1 - float64((f-0.7)/0.3*0.75)
		}
		sn, _ := mbSinCos(float64(math.Pi * math.Min(f, 1)))
		hb := float64(half0*(1-f)) + float64(rb*math.Sqrt(math.Max(0, sn)))
		return math.Max(0.6, float64(hc*(1-ex))+float64(hb*ex))
	}
	// Shock diamonds: knots in the core near the nozzles, close-packed at sea level and drawn
	// out as the air thins; each shimmers, its place and size wavering.
	sd := 1 - chrSmooth(0.1, 0.4, ex)
	sp := float64(W*1.2) * (1 + float64(1.5*ex))
	type knot struct{ d, a, b float64 }
	var knots []knot
	if sd > 0 && p.out == 0 {
		for k := 1; k <= 5; k++ {
			dk := float64(W*0.7) + float64(float64(k)*sp) + float64(float64(sp*0.04)*rkWave(float64(F/9)+float64(k)))
			if dk > L*0.72 {
				break
			}
			b := math.Min(float64(hwAt(dk)*0.45), float64(W*0.45)) * (1 - float64(0.1*float64(k))) * (0.88 + float64(0.24*chrNoise(float64(F*0.05)+float64(k*7), salt+4)))
			b *= 1 + float64(0.45*p.fl.k)
			knots = append(knots, knot{dk, float64(sp*0.3) * (1 + float64(0.3*p.fl.k)), b})
		}
	}
	// band is the flame at (d, w): ok false outside it.
	band := func(d, w float64) (rkBand, bool) {
		if d < 0 {
			return rkBand{}, false
		}
		f := d / L
		hw := hwAt(d)
		side := 0.0
		if w < drift {
			side = 31
		}
		ne := chrNoise2(float64((d-F)/float64(5+float64(5*ex))), side+float64(F*0.004), salt+5)
		amp := float64((0.08 + float64(0.35*math.Min(f, 1.2))) * (1 - float64(0.55*ex)))
		hwE := hw * (1 + float64(amp*(2*ne-1)))
		q := math.Abs(w-drift) / hwE
		// Streaks of glowing gas and soot trailing off the end of the flame.
		if f > 0.72 {
			reach := float64(hwAt(L*0.72)*1.3) + float64((d-L*0.72)*0.25)
			if math.Abs(w-drift) < reach && f < 1.55 && p.out < 0.5 {
				st := chrNoise2(float64((d-float64(F*1.3))/9), float64((w-drift)/2)+float64(F*0.006), salt+6)
				if st > 0.6+float64(0.28*chrSmooth(0.75, 1.55, f)) {
					if f < 1.1 {
						return rkBand{matRocketRed, inkMid, false}, true
					}
					return rkBand{matRocketSoot, inkFar, false}, true
				}
			}
		}
		if q > 1 || f > 1 {
			return rkBand{}, false
		}
		if p.out > 0 { // going out: what's left shrinks to a dull red core and is gone
			if q > 0.45*(1-p.out) || f > 1-p.out {
				return rkBand{}, false
			}
			return rkBand{matRocketRed, inkMid, true}, true
		}
		if q > qs { // inside the plume ball: streamers flowing through it (its edge is drawn apart)
			sn := chrNoise2(float64((d-float64(F*1.2))/10), float64(w/2.2), salt+7)
			if sn > 0.8 {
				return rkBand{matRocketBallDim, inkFar, false}, true
			}
			return rkBand{}, false
		}
		for _, kn := range knots {
			if math.Abs(d-kn.d)/kn.a+math.Abs(w-drift)/kn.b <= 1 {
				if p.fl.k > 0.35 {
					return rkBand{matFlash, inkNear, true}, true
				}
				return rkBand{matRocketCore, inkNear, true}, true
			}
		}
		if d < soot && q > 0.35 {
			return rkBand{matRocketSoot, inkMid, true}, true
		}
		nt := chrNoise2(float64((d-F)/7), float64(w/3.5)+float64(F*0.01), salt+8)
		in := float64((1-float64(q*q))*(1-chrSmooth(0.55, 1, f))) + float64((nt-0.5)*0.5*(0.3+f)) + breath + float64(0.08*p.te)
		if p.fl.k > 0 {
			g := (f - p.fl.pulse) / 0.08
			in += float64(0.3*p.fl.k) + float64(0.5*p.fl.k*mbExp(-float64(g*g)))
		}
		switch {
		case in > 0.92 && q < 0.3 && f < float64(0.8-float64(0.55*ex)) && len(knots) == 0:
			return rkBand{matRocketCore, inkNear, true}, true // white only where no diamonds show
		case in > 0.55:
			return rkBand{matRocketYellow, inkNear, true}, true
		case in > 0.25:
			return rkBand{matRocketOrange, inkMid, true}, true
		}
		return rkBand{matRocketRed, inkMid, true}, true
	}
	ox, oy, ddx, ddy, lx, ly := v.plumeFrame(0, 0)
	if p.out > 0 {
		back := float64(p.out * 27 * s / 0.6)
		ox, oy = ox+float64(back*ddx), oy+float64(back*ddy)
	}
	reachW := float64(math.Max(half0+2+float64(L*0.08), rb+half0)*1.6) + 4
	clip := v.padClip()
	v.drawField(c, ox, oy, ddx, ddy, lx, ly, L*1.6, reachW, band, clip)
	// The plume ball's soft edge: a ragged glowing contour either side, billowing as the
	// turbulence streams along it, and a fainter one inside.
	if ex <= 0.2 || p.out > 0 {
		return
	}
	ink := inkMid
	if p.fl.k > 0.35 {
		ink = inkNear
	}
	for _, sd := range []float64{-1, 1} {
		side := 0.0
		if sd < 0 {
			side = 31
		}
		var px, py float64
		for d := 0.0; d <= L; d++ {
			f := d / L
			ne := chrNoise2(float64((d-F)/float64(5+float64(5*ex))), side+float64(F*0.004), salt+5)
			amp := float64((0.08 + float64(0.35*f)) * (1 - float64(0.55*ex)))
			hwE := hwAt(d) * (1 + float64(amp*(2*ne-1)))
			wx := drift + float64(sd*hwE)
			x := ox + float64(d*ddx) + float64(wx*lx)
			y := oy + float64(d*ddy) + float64(wx*ly)
			if d > 0 && y < clip && py < clip {
				c.use(matRocketBall)
				rkLine(c, px, py, x, y, ink)
			}
			px, py = x, y
		}
	}
}

// padClip is the screen y below which the flame is hidden on the pad (in the flame trench
// under the launch platform's deck), or the bottom of the band once clear of it.
func (v rocketView) padClip() float64 {
	_, by := v.cam.at(0, 0)
	if v.t < 0.5 {
		return by
	}
	return by + float64(v.alt*1000*v.s0)
}

// drawField paints a flame given by band over the region from (ox, oy) to length dots
// downstream and reach dots either side, one colour per cell from its centre.
func (v rocketView) drawField(c *dotCanvas, ox, oy, ddx, ddy, lx, ly, length, reach float64, band func(d, w float64) (rkBand, bool), clip float64) {
	// The region's screen bounding box.
	xs := []float64{ox + float64(reach*lx), ox - float64(reach*lx), ox + float64(length*ddx) + float64(reach*lx), ox + float64(length*ddx) - float64(reach*lx)}
	ys := []float64{oy + float64(reach*ly), oy - float64(reach*ly), oy + float64(length*ddy) + float64(reach*ly), oy + float64(length*ddy) - float64(reach*ly)}
	bx0, bx1, by0, by1 := xs[0], xs[0], ys[0], ys[0]
	for i := 1; i < 4; i++ {
		bx0, bx1 = math.Min(bx0, xs[i]), math.Max(bx1, xs[i])
		by0, by1 = math.Min(by0, ys[i]), math.Max(by1, ys[i])
	}
	bx0, bx1 = math.Max(bx0, 0), math.Min(bx1, v.w-1)
	by0, by1 = math.Max(by0, v.top), math.Min(math.Min(by1, v.bottom-1), clip-1)
	at := func(x, y float64) (rkBand, bool) {
		rx, ry := x-ox, y-oy
		return band(float64(rx*ddx)+float64(ry*ddy), float64(rx*lx)+float64(ry*ly))
	}
	for cy := int(math.Floor(by0/4)) * 4; cy <= int(by1); cy += 4 {
		for cx := int(math.Floor(bx0/2)) * 2; cx <= int(bx1); cx += 2 {
			cb, cok := at(float64(cx)+1, float64(cy)+2)
			for dy := 0; dy < 4; dy++ {
				y := cy + dy
				if float64(y) >= clip || float64(y) < v.top || float64(y) >= v.bottom {
					continue
				}
				for dx := 0; dx < 2; dx++ {
					x := cx + dx
					b, ok := at(float64(x)+0.5, float64(y)+0.5)
					if !ok {
						continue
					}
					if b.solid && cok && cb.solid {
						b = cb
					}
					c.use(b.mat)
					rkSet(c, x, y, b.ink)
				}
			}
		}
	}
}

// drawHydrogen draws J-2 flames: hydrogen burns almost invisibly, so a faint pale blue streak
// from each engine that flickers gently, and a barely-there envelope whose dots stream outward
// where the exhaust spreads into near vacuum.
func (v rocketView) drawHydrogen(c *dotCanvas, p rkPlume, m float64, engines []float64, scale float64) {
	if p.thrust <= 0 {
		return
	}
	if p.fl.k > 0 {
		calm := p
		calm.fl = rkFlare{}
		v.drawHydrogen(c, calm, m, engines, scale)
	}
	F := v.flow
	hr := float64(rocketHeight * v.s0)
	salt := v.salt + 131
	for i, e := range engines {
		ox, oy, ddx, ddy, lx, ly := v.plumeFrame(m, e)
		flick := 1 + float64(0.1*(2*chrNoise(float64(F*0.05)+float64(i*13), salt)-1))
		L := hr * 0.3 * scale * (1 + float64(0.25*p.te)) * (1 + float64(0.6*p.fl.k)) * p.thrust * flick
		for d := 0.0; d < L; d++ {
			f := d / L
			wob := float64(0.5*f) * (2*chrNoise(float64((d-F)/6)+float64(i*7), salt+1) - 1)
			ink, mat := inkMid, matRocketBlue
			switch {
			case p.fl.k > 0.3 && f < 0.5:
				ink, mat = inkNear, matRocketBlueHot
			case f > 0.4:
				if wrapModF(d-float64(F*0.5), 2.6) > 1.2 {
					continue
				}
				ink, mat = inkFar, matRocketBlueDim
			}
			if p.fl.k > 0.05 && math.Abs(f-p.fl.pulse) < 0.08 {
				ink, mat = inkNear, matRocketBlueHot
			}
			x := ox + float64(d*ddx) + float64(wob*lx)
			y := oy + float64(d*ddy) + float64(wob*ly)
			if y < v.top || y >= v.bottom {
				continue
			}
			c.use(mat)
			rkSet(c, int(math.Floor(x)), int(math.Floor(y)), ink)
			if f < 0.25 && e != 0 {
				rkSet(c, int(math.Floor(x-lx)), int(math.Floor(y-ly)), ink)
			}
		}
	}
	// The envelope: two dotted curves flaring out below the engines and fading, nearly
	// transparent, their dots streaming outward.
	ox, oy, ddx, ddy, lx, ly := v.plumeFrame(m, 0)
	rb := math.Min(float64(hr*0.3*scale), float64(v.an.r*0.6)) * (1 + float64(0.15*p.fl.k)) * (1 + float64(0.05*rkWave(float64(F/40))))
	le := hr * 0.7 * scale * p.thrust
	ink := inkFar
	if p.fl.k > 0.3 {
		ink = inkMid
	}
	half := float64(rkR1 * v.cam.s)
	if scale < 1 {
		half = float64(rkR3 * v.cam.s)
	}
	c.use(matRocketBlueDim)
	for d := 1.0; d < le; d += 0.5 {
		f := d / le
		gap := 3.0
		if f > 0.55 {
			gap = 6
		}
		if wrapModF(d-float64(F*0.6), gap) >= 0.5 {
			continue
		}
		hw := half + float64(rb*math.Sqrt(f))
		for _, sd := range []float64{-1, 1} {
			x := ox + float64(d*ddx) + float64(sd*hw*lx)
			y := oy + float64(d*ddy) + float64(sd*hw*ly)
			if y >= v.top && y < v.bottom {
				rkSet(c, int(math.Floor(x)), int(math.Floor(y)), ink)
			}
		}
	}
}
