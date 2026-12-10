package pixel

import "math"

// The abyss scene's drawing: the world (the jellies' water, half-height 1) mapped onto the
// open area, marine snow over the whole canvas, then the jellies far to near and the sparks.

type abyssView struct {
	cx, cy, k   float64 // screen centre of world (0, 0) and dots per world unit
	top, bottom float64 // the chat area, for the snow
}

func abyssFrame(c *dotCanvas, an spaceAnchor) abyssView {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	openH := an.bottom - an.top
	v := abyssView{top: top, bottom: bottom}
	if an.r >= 30 && openH >= 40 && an.cx > w*0.55 { // the open column beside the prose
		v.cx, v.cy, v.k = an.cx, an.top+float64(openH*0.5), math.Min(an.r, openH*0.5)
	} else {
		v.cx, v.cy, v.k = w/2, (top+bottom)/2, math.Min(an.r, (bottom-top)*0.5)
	}
	v.k = clampF(v.k, 16, 110)
	return v
}

func (v abyssView) at(x, y float64) (float64, float64) {
	return v.cx + float64(x*v.k), v.cy + float64(y*v.k)
}

func (s *abyssBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	v := abyssFrame(c, an)
	b := s.view(st)
	var lamp abyssLamp
	if a := b.alarmAge(); a >= 0 { // the alarm lights up the snow around the Atolla
		p := b.j[abyssAtolla].abyssPose
		lamp.x, lamp.y = v.at(p.x, p.y)
		lamp.r = float64(1.3 * v.k)
		lk := b.alarmLk
		lamp.in = abyssAlarmEnvelope(a) * (0.75 + float64(0.25*math.Cos(2*math.Pi*wrapModF(float64(a)/lk.lap, 1)*float64(lk.heads))))
	}
	drawAbyssSnow(c, v, st.drift, lamp)
	drawAbyssSiphonophore(c, v, st.drift, st.seed)
	for _, i := range [...]int{abyssHydro, abyssAtolla, abyssMedusa} { // far to near
		b.drawJelly(c, v, i)
	}
	b.drawSparks(c, v)
	if a := b.alarmAge(); a >= 0 {
		b.drawAlarm(c, v, a)
	}
}

// ---------------------------------------------------------------------------------------
// Marine snow: three layers of flakes sifting down and drifting with the current, further
// ones smaller, dimmer and slower. Flakes are dealt out over a grid fixed to the screen (and
// periodic, so the falling offset can wrap), not spread over the canvas: a resize only reveals
// or hides flakes, it never moves them.

// abyssLamp is a light in the water (the alarm) that the nearby snow catches.
type abyssLamp struct{ x, y, r, in float64 }

func drawAbyssSnow(c *dotCanvas, v abyssView, drift float64, lamp abyssLamp) {
	t := drift / warpIdleDrift // ticks shown
	span := math.Max(1, v.bottom-v.top)
	for li, L := range [...]struct {
		tile, fall, side float64
		mat              pixelMat
		ink              uint8
	}{
		{13, 0.028, 0.010, matAbyssSnowFar, inkFar},
		{21, 0.055, 0.016, matAbyssVeil, inkFar},
		{38, 0.10, 0.026, matAbyssBell, inkMid},
	} {
		salt := uint32(7200 + li*10)
		oy := wrapModF(float64(t*L.fall), L.tile*1024)
		ox := wrapModF(float64(t*L.side), L.tile*1024)
		ty0, ty1 := int(math.Floor((v.top-oy)/L.tile))-1, int(math.Floor((v.bottom-oy)/L.tile))+1
		tx0, tx1 := int(math.Floor(-ox/L.tile))-1, int(math.Floor((float64(c.w)-ox)/L.tile))+1
		for ty := ty0; ty <= ty1; ty++ {
			for tx := tx0; tx <= tx1; tx++ {
				id := wrapMod(tx, 1024)*1031 + wrapMod(ty, 1024)
				y := float64(float64(ty)*L.tile) + float64(hash01(id, salt)*L.tile) + oy
				if y < v.top || y >= v.bottom {
					continue
				}
				// The flux thins with depth: fewer flakes lower down.
				if hash01(id, salt+1) > 1-float64(0.4*(y-v.top)/span) {
					continue
				}
				sway := 2 * math.Pi * wrapModF(t/(260+float64(hash01(id, salt+2)*240))+hash01(id, salt+3), 1)
				x := float64(float64(tx)*L.tile) + float64(hash01(id, salt+4)*L.tile) + ox + float64(1.2*math.Sin(sway))
				gx, gy := roundInt(x), roundInt(y)
				mat, ink := L.mat, L.ink
				if li == 2 && hash01(id, salt+7) < 0.75 { // most near flakes are grey-blue, a few pale
					mat = matAbyssVeil
				}
				if li > 0 && hash01(id, salt+5) < 0.05 { // a rare flake lit by luminous bacteria
					mat = matAbyssEmber
				}
				if lamp.in > 0 {
					if d := math.Hypot(x-lamp.x, y-lamp.y) / lamp.r; d < 1 {
						switch in := float64(lamp.in * (1 - d) * (1 - d)); {
						case in > 0.42:
							mat, ink = matAbyssSpark, inkNear
						case in > 0.16:
							mat, ink = matAbyssGlow, inkMid
						case in > 0.03:
							mat = matAbyssEmber
						}
					}
				}
				c.use(mat)
				c.set(gx, gy, ink)
				if li == 2 { // near flakes are loose aggregates of a few dots
					switch int(hash01(id, salt+6) * 5) {
					case 1:
						c.set(gx+1, gy, inkFar)
					case 2:
						c.set(gx, gy+1, inkFar)
					case 3:
						c.set(gx+1, gy+1, inkFar)
						c.set(gx-1, gy, inkFar)
					}
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------------------
// A siphonophore: now and then, far off and dim, a colony drifts across the back of the
// scene: a gas float, a cluster of swimming bells, and a long stem strung with repeating
// groups of feeding and stinging zooids, each trailing a fishing tentacle. A faint wave of
// light runs down it from time to time.

const abyssSiphPass = 3600.0 // ticks to cross the scene

// abyssSiph is where the siphonophore is: the clock t (ticks), which pass it's on, how far
// across (u, 0..1), which way it's heading, and its float's place across the scene (world
// units from the middle). A fresh clock finds it already in view; a showing finds it at its own
// point on its way across, maybe heading the other way, along its own depths (seed 0: the
// classic). The drawing and the trivia note both ask here, so they always agree.
func abyssSiph(drift float64, seed uint32) (t float64, pass int, u, dir, hx float64) {
	t = drift/warpIdleDrift + float64(0.36+float64(0.14*varyJitter(seed, 7504, 0)))*abyssSiphPass
	p := math.Floor(t / abyssSiphPass)
	u = t/abyssSiphPass - p
	pass = int(wrapModF(p, 1<<20))
	dir = 1.0
	if pass%2 == 1 != varyChance(seed, 7505, 0, 0.5) {
		dir = -1
	}
	const span = 2.9
	hx = float64(dir * (-span + float64(2*span*u)))
	return t, pass, u, dir, hx
}

func drawAbyssSiphonophore(c *dotCanvas, v abyssView, drift float64, seed uint32) {
	t, pi, u, dir, hx := abyssSiph(drift, seed)
	const length = 0.95
	hy := 0.35 + float64(0.45*hash01(pi, varyMix(seed, 7501))) + float64(0.05*math.Sin(2*math.Pi*u))
	slope := float64(0.5*hash01(pi, varyMix(seed, 7503))) - 0.3 // the stem trails off up or down
	if math.Abs(hx)-length > float64(c.w)/v.k {
		return // nowhere near the screen
	}
	wave := float64(2 * math.Pi * wrapModF(t/260, 1))
	at := func(s float64) (float64, float64) {
		f := s / length
		y := hy + float64(slope*f) + float64(0.12*math.Sin(math.Pi*f)) + float64(0.04*f*math.Sin(wave-float64(s*7)))
		return v.at(hx-float64(dir*s), y)
	}
	glowAt := float64(wrapModF(t/230, 1) * length * 1.6) // a wave of light running down the stem
	// The float and the swimming bells.
	c.use(matAbyssVeil)
	x, y := at(-0.012)
	c.set(roundInt(x), roundInt(y), inkMid)
	c.set(roundInt(x-dir), roundInt(y), inkFar)
	for n := 0; n < 7; n++ {
		x, y := at(0.012 * float64(n+1))
		side := 1.4
		if n%2 == 0 {
			side = -1.4
		}
		c.set(roundInt(x), roundInt(y+side), inkFar)
		c.set(roundInt(x), roundInt(y+float64(side*1.7)), inkFar)
	}
	// The stem and its zooids.
	step := 1.2 / v.k
	k := 0
	for s := 0.09; s < length; s += step {
		x, y := at(s)
		c.use(matAbyssSnowFar)
		if k++; k%2 == 0 {
			c.set(roundInt(x), roundInt(y), inkFar)
		}
	}
	for n := 0; ; n++ {
		s := 0.1 + float64(0.04*float64(n))
		if s >= length {
			break
		}
		x, y := at(s)
		mat := matAbyssVeil
		if d := math.Abs(s - glowAt); d < 0.05 {
			mat = matAbyssGlow
			if d > 0.025 {
				mat = matAbyssEmber
			}
		}
		c.use(mat)
		c.set(roundInt(x), roundInt(y)+1, inkFar)
		c.use(matAbyssSnowFar)
		drop := 2 + int(hash01(n, 7502)*4)
		for d := 2; d < drop+2; d++ {
			if d%2 == 0 {
				c.set(roundInt(x+float64(0.3*float64(d)*math.Sin(wave+float64(n)))), roundInt(y)+d, inkFar)
			}
		}
	}
}

// ---------------------------------------------------------------------------------------
// The jellies.

// abyssBell is a bell's shape at one moment: the outer profile's height above the margin,
// and the margin ring, seen a little from below as an ellipse.
type abyssBell struct {
	i              int
	rc, hc, rm, md float64 // radius, height, margin ring radius, the ring's half-depth on screen
}

func abyssBellOf(i int, c float64) abyssBell {
	k := abyssKinds[i]
	rc := float64(k.r * (1 - float64(k.squeeze*c)))
	hc := float64(k.h * (1 + float64(k.stretch*c)))
	return abyssBell{i: i, rc: rc, hc: hc, rm: float64(rc * (1 - float64(0.05*c))), md: float64(rc * 0.3)}
}

// prof is the bell's height above the margin at u across it (0 beyond the edge).
func (b abyssBell) prof(u float64) float64 {
	f := math.Abs(u) / b.rc
	if f >= 1 {
		return 0
	}
	switch b.i {
	case abyssHydro: // a tall bell, rounded like a thimble
		return float64(b.hc * math.Pow(1-math.Pow(f, 2.6), 0.7))
	case abyssAtolla: // a low marginal zone, the coronal groove, then the central dome
		h := float64(b.hc * 0.32 * math.Sqrt(1-float64(f*f)))
		if f < 0.6 {
			g := f / 0.6
			h += float64(b.hc * 0.68 * math.Sqrt(1-float64(g*g)))
		}
		return h
	}
	return float64(b.hc * math.Sqrt(1-float64(f*f)))
}

// inside reports whether screen dot (x, y) lies within the bell (above its near margin).
func (b abyssBell) inside(l abyssLocal, x, y int) bool {
	u, w := l.from(x, y)
	f := u / b.rm
	if f*f >= 1 || w > b.prof(u) {
		return false
	}
	return w > -float64(b.md*math.Sqrt(1-float64(f*f)))
}

// abyssLocal maps a jelly's body frame (u across, w up its axis; world units from the margin
// centre) to the screen, about a whole-dot origin so the body never shimmers as it moves.
type abyssLocal struct {
	ox, oy, k, cs, sn float64
}

func (l abyssLocal) at(u, w float64) (float64, float64) {
	// right = (cs, sn), up = (sn, -cs)
	return l.ox + float64(float64(float64(u*l.cs)+float64(w*l.sn))*l.k), l.oy + float64(float64(float64(u*l.sn)-float64(w*l.cs))*l.k)
}

func (l abyssLocal) from(x, y int) (u, w float64) {
	dx, dy := (float64(x)-l.ox)/l.k, (float64(y)-l.oy)/l.k
	return float64(dx*l.cs) + float64(dy*l.sn), float64(dx*l.sn) - float64(dy*l.cs)
}

func (s *abyssBio) local(v abyssView, p abyssPose) abyssLocal {
	x, y := v.at(p.x, p.y)
	return abyssLocal{ox: math.Round(x), oy: math.Round(y), k: v.k, cs: math.Cos(p.tilt), sn: math.Sin(p.tilt)}
}

func (s *abyssBio) drawJelly(c *dotCanvas, v abyssView, i int) {
	p := s.j[i].abyssPose
	b := abyssBellOf(i, p.c)
	l := s.local(v, p)
	switch i {
	case abyssMedusa:
		s.drawTentacles(c, v, l, b, i, 9, 1.0, 0.4)
		s.drawOralArms(c, v, l, b)
	case abyssHydro:
		s.drawTentacles(c, v, l, b, i, 8, 0.36, 0.3)
	case abyssAtolla:
		s.drawAtollaTentacles(c, v, l, b)
	}
	s.drawBell(c, l, b, p)
}

// drawBell paints a translucent bell: a faint body, thicker at the apex, a crisp rim, the
// cavity's inner surface seen through it, and the scalloped margin with its glowing lappets.
func (s *abyssBio) drawBell(c *dotCanvas, l abyssLocal, b abyssBell, p abyssPose) {
	far := abyssKinds[b.i].scale < 0.7
	body, rim := matAbyssVeil, matAbyssBell
	rimInk := inkNear
	dens0, apex := 0.045, 0.09
	switch {
	case b.i == abyssAtolla:
		body, rim = matAbyssAtolla, matAbyssAtollaIn
		dens0, apex = 0.03, 0.05
	case far:
		rim, rimInk = matAbyssVeil, inkMid
	}
	ext := math.Max(b.rc, b.hc) + b.md + 0.02
	x0, x1 := int(l.ox-float64(ext*l.k))-1, int(l.ox+float64(ext*l.k))+1
	y0, y1 := int(l.oy-float64(ext*l.k))-1, int(l.oy+float64(ext*l.k))+1
	alarm := 0.0
	if b.i == abyssAtolla {
		if a := s.alarmAge(); a >= 0 {
			alarm = abyssAlarmEnvelope(a)
		}
	}
	// The body, and (the Atolla) its red stomach.
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			u, w := l.from(x, y)
			if math.Abs(u) >= b.rc {
				continue
			}
			top := b.prof(u)
			f := u / b.rm
			low := 0.0
			if f*f < 1 {
				low = -b.md * math.Sqrt(1-float64(f*f))
			}
			if w > top || w < low {
				continue
			}
			dx, dy := x-int(l.ox), y-int(l.oy)
			if b.i == abyssAtolla {
				su, sw := u/(0.26*b.rc), (w-float64(0.42*b.hc))/(0.26*b.hc)
				if float64(su*su)+float64(sw*sw) <= 1 {
					c.use(matAbyssAtollaIn)
					if dither(dx, dy, 0.4) {
						c.set(x, y, inkMid)
					}
					continue
				}
			}
			dens := dens0 + float64(apex*smoothstep(0.45, 1, w/b.hc)) + float64(0.06*alarm)
			c.use(body)
			if dither(dx, dy, dens) {
				c.set(x, y, inkFar)
			}
		}
	}
	if b.i == abyssAtolla { // the coronal groove, between the dome and the marginal zone
		gr := float64(0.56 * b.rc)
		c.use(rim)
		s.ellipse(c, l, gr, gr*0.24, b.prof(gr), func(a float64, front bool) (bool, uint8) {
			return front && wrapMod(int(a*30), 3) != 0, inkMid
		})
	} else { // the cavity's inner surface, seen through the bell
		c.use(matAbyssVeil)
		ri := float64(b.rm * 0.78)
		for n := 0; n <= 30; n++ {
			u := -ri + float64(2*ri*float64(n)/30)
			w := float64(b.prof(u*b.rc/ri)*0.6) - float64(b.md*0.3)
			if n%2 == 0 {
				x, y := l.at(u, w)
				c.set(roundInt(x), roundInt(y), inkFar)
			}
		}
	}
	// The rim.
	c.use(rim)
	prev := [2]float64{}
	const steps = 48
	for n := 0; n <= steps; n++ {
		ph := -math.Pi/2 + float64(math.Pi*float64(n)/steps)
		u := b.rc * math.Sin(ph)
		x, y := l.at(u, b.prof(u))
		if n > 0 {
			c.lineF(prev[0], prev[1], x, y, rimInk)
		}
		prev = [2]float64{x, y}
	}
	// The margin: a ring of lappets, the near side crisp with a glow at each lappet's tip, a
	// little brighter as the bell squeezes; the far side faint through the bell.
	lappets := 16.0
	if b.i == abyssAtolla {
		lappets = 22
	} else if b.i == abyssHydro {
		lappets = 8
	}
	s.ellipse(c, l, b.rm, b.md, 0, func(a float64, front bool) (bool, uint8) {
		if !front {
			c.use(body)
			return math.Abs(math.Cos(float64(a*lappets)/2)) > 0.85, inkFar // the far lappets, faintly
		}
		tip := math.Abs(math.Cos(float64(a*lappets) / 2)) // 1 mid-lappet, 0 between lappets
		if b.i == abyssAtolla {
			c.use(rim)
			if tip > 0.92 {
				c.use(matAbyssGlow)
			}
			return true, rimInk
		}
		// The translucent bells' margins glow, flaring as the bell squeezes.
		c.use(matAbyssGlow)
		if far {
			c.use(matAbyssEmber)
		}
		if p.c > 0.5 && tip > 0.6 && !far {
			c.use(matAbyssSpark)
		}
		return tip > 0.25, rimInk
	})
}

// ellipse walks a ring of radius r about the axis, w up from the margin, seen from a little
// below (half-depth d on screen). keep decides each dot (and may change the pen) by its angle
// and whether it's on the near side.
func (s *abyssBio) ellipse(c *dotCanvas, l abyssLocal, r, d, w float64, keep func(a float64, front bool) (bool, uint8)) {
	n := max(16, int(math.Ceil(float64(2*math.Pi*r*l.k)*1.3)))
	n = (n + 7) / 8 * 8 // steadier as the ring breathes
	lx, ly := math.MinInt, math.MinInt
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		x, y := l.at(float64(r*math.Cos(a)), w-float64(d*math.Sin(a)))
		gx, gy := roundInt(x), roundInt(y)
		if gx == lx && gy == ly {
			continue
		}
		lx, ly = gx, gy
		if ok, ink := keep(a, math.Sin(a) > 0); ok {
			c.set(gx, gy, ink)
		}
	}
}

// strand follows a tentacle down from its root (world units): each bend is where the bell's
// motion put it a moment ago, so a ripple travels down it and the tip lags. It streams behind
// and bunches while the jelly surges and drifts out as it glides. fan is its outward splay at
// the root (it hangs straighter further down), sway how much it undulates.
func (s *abyssBio) strand(i int, rx, ry float64, n int, seg, fan, sway, salt float64) [][2]float64 {
	pts := make([][2]float64, n+1)
	pts[0] = [2]float64{rx, ry}
	now := s.j[i].abyssPose
	dx0, dy0 := -math.Sin(now.tilt), math.Cos(now.tilt) // straight down the bell's axis
	length := float64(n) * seg
	t := float64(s.now)
	for j := 1; j <= n; j++ {
		sj := float64(float64(j) * seg)
		f := sj / length
		hp := s.pose(i, sj/0.011) // a bend runs down at about a dot a tick
		const drag = 180.0
		dx, dy := 0.05-float64(hp.vx*drag), 1-float64(hp.vy*drag)
		speed := math.Hypot(hp.vx, hp.vy)
		spread := 1 - float64(0.8*smoothstep(0.0006, 0.0035, speed))
		wave := math.Sin(float64(2*math.Pi*wrapModF(t/(190+float64(90*salt))+salt, 1)) - float64(sj*7))
		ang := -float64(fan*spread*(1-float64(0.4*f))) + float64(sway*f*wave)
		ca, sa := math.Cos(ang), math.Sin(ang)
		dx, dy = float64(dx*ca)-float64(dy*sa), float64(dx*sa)+float64(dy*ca)
		m := math.Hypot(dx, dy)
		bl := smoothstep(0, 0.06, sj)
		dx = float64(dx0*(1-bl)) + float64(dx/m*bl)
		dy = float64(dy0*(1-bl)) + float64(dy/m*bl)
		m = math.Hypot(dx, dy)
		pts[j] = [2]float64{pts[j-1][0] + float64(dx/m*seg), pts[j-1][1] + float64(dy/m*seg)}
	}
	return pts
}

// drawAbyssStrand draws a strand as a fine beaded line, solid near its root, its beads
// spacing out towards the tip. Beads sit at fixed distances along the strand, so they travel
// with it as it sways rather than twinkling.
func drawAbyssStrand(c *dotCanvas, v abyssView, pts [][2]float64, ink uint8, solid float64, hidden func(x, y int) bool) {
	var total float64
	for j := 1; j < len(pts); j++ {
		total += float64(math.Hypot(pts[j][0]-pts[j-1][0], pts[j][1]-pts[j-1][1]) * v.k)
	}
	arc, next := 0.0, 0.0
	for j := 1; j < len(pts); j++ {
		x0, y0 := v.at(pts[j-1][0], pts[j-1][1])
		x1, y1 := v.at(pts[j][0], pts[j][1])
		seg := math.Hypot(x1-x0, y1-y0)
		for next <= arc+seg {
			f := (next - arc) / math.Max(seg, 1e-9)
			gx, gy := roundInt(x0+float64((x1-x0)*f)), roundInt(y0+float64((y1-y0)*f))
			s := next / total
			gap := 1.0
			switch {
			case s > 0.7:
				gap = 3
			case s > solid:
				gap = 2
			}
			next += gap
			if hidden != nil && hidden(gx, gy) {
				continue
			}
			kk := ink
			if s > solid && kk > inkFar {
				kk--
			}
			c.set(gx, gy, kk)
		}
		arc += seg
	}
}

func (s *abyssBio) drawTentacles(c *dotCanvas, v abyssView, l abyssLocal, b abyssBell, i, n int, length, fan float64) {
	const seg = 0.028
	for t := 0; t < n; t++ {
		a := 2 * math.Pi * (float64(t) + 0.5) / float64(n)
		front := math.Sin(a) > 0
		lt := length * (0.5 + float64(0.6*hash01(t, uint32(7300+i))))
		u, w := float64(b.rm*math.Cos(a)), -float64(b.md*math.Sin(a))
		x, y := l.at(u, w)
		rx, ry := (x-v.cx)/v.k, (y-v.cy)/v.k
		pts := s.strand(i, rx, ry, int(lt/seg), seg, float64(fan*math.Cos(a)), 0.18+float64(0.16*hash01(t, uint32(7320+i))), hash01(t, uint32(7310+i)))
		c.use(matAbyssVeil)
		ink := inkFar
		if front && abyssKinds[i].scale > 0.7 {
			ink = inkMid
		}
		var hidden func(x, y int) bool
		if !front {
			c.use(matAbyssSnowFar)
			hidden = func(x, y int) bool { return b.inside(l, x, y) }
		}
		drawAbyssStrand(c, v, pts, ink, 0.12, hidden)
	}
}

// drawOralArms hangs the medusa's four frilly oral arms from the middle of its bell: each a
// ruffled ribbon, seen as a line that frills from side to side as the ribbon twists, lagging
// the bell like the tentacles but heavier. The two in front are paler.
func (s *abyssBio) drawOralArms(c *dotCanvas, v abyssView, l abyssLocal, b abyssBell) {
	const seg = 0.012
	t := float64(s.now)
	for _, a := range [...]int{0, 3, 1, 2} { // the far pair first
		side := float64(a) - 1.5
		x, y := l.at(float64(side*0.22*b.rm), -float64(b.md*0.5))
		rx, ry := (x-v.cx)/v.k, (y-v.cy)/v.k
		length := 0.4 + float64(0.18*hash01(a, 7320))
		pts := s.strand(abyssMedusa, rx, ry, int(length/seg), seg, float64(0.3*side/1.5), 0.5, 0.3+float64(0.23*float64(a)))
		twist := float64(2 * math.Pi * wrapModF(t/120+float64(float64(a)*0.29), 1))
		near := a == 1 || a == 2
		lx, ly := math.NaN(), math.NaN()
		for j := 1; j < len(pts); j++ {
			sj := float64(j) / float64(len(pts)-1)
			dx, dy := pts[j][0]-pts[j-1][0], pts[j][1]-pts[j-1][1]
			m := math.Hypot(dx, dy)
			nx, ny := -dy/m, dx/m
			amp := 0.02 * (1 - float64(0.4*sj)) * (0.3 + float64(0.7*math.Abs(math.Sin(twist+float64(sj*4)))))
			off := float64(amp * math.Sin(float64(sj*length*80)+twist))
			sx, sy := v.at(pts[j][0]+float64(off*nx), pts[j][1]+float64(off*ny))
			mat, ink := matAbyssVeil, inkFar
			if near {
				mat, ink = matAbyssBell, inkMid
				if sj > 0.5 {
					mat = matAbyssVeil
				}
			}
			c.use(mat)
			if !math.IsNaN(lx) && (sj < 0.75 || j%2 == 0) {
				c.lineF(lx, ly, sx, sy, ink)
			}
			lx, ly = sx, sy
		}
	}
}

// drawAtollaTentacles draws the Atolla's ring of tentacles held stiffly up and out above its
// bell, and its one long trailing tentacle.
func (s *abyssBio) drawAtollaTentacles(c *dotCanvas, v abyssView, l abyssLocal, b abyssBell) {
	c.use(matAbyssAtolla)
	const n = 16
	for t := 0; t < n; t++ {
		a := 2 * math.Pi * (float64(t) + 0.25) / n
		ca, sa := math.Cos(a), math.Sin(a)
		side := math.Abs(ca) // seen side on, a tentacle shows its whole arc; end on, a stub
		length := b.rc * (0.5 + float64(0.3*hash01(t, 7330))) * (0.55 + float64(0.45*side))
		lu, lw := float64(b.rm*ca), -float64(b.md*sa)
		lx, ly := math.MinInt, math.MinInt
		for q := 0; ; q++ {
			d := float64(0.006 * float64(q))
			if d > length {
				break
			}
			ph := -0.25 + float64(1.6*d/length) // out and a little down, then curling up
			out, up := math.Cos(ph), math.Sin(ph)
			u := lu + float64(ca*out*d)
			w := lw + float64(up*d) - float64(0.24*sa*out*d)
			x, y := l.at(u, w)
			gx, gy := roundInt(x), roundInt(y)
			if gx == lx && gy == ly {
				continue
			}
			lx, ly = gx, gy
			if (sa < 0 || side < 0.5) && q%2 == 1 || sa < 0 && b.inside(l, gx, gy) {
				continue // the far and end-on ones fainter, and hidden behind the bell
			}
			ink := inkFar
			if sa > 0 && side > 0.4 {
				ink = inkMid
			}
			c.set(gx, gy, ink)
		}
	}
	// The long tentacle.
	a := 0.5*math.Pi + 0.5
	x, y := l.at(float64(b.rm*math.Cos(a)), -float64(b.md*math.Sin(a)))
	rx, ry := (x-v.cx)/v.k, (y-v.cy)/v.k
	pts := s.strand(abyssAtolla, rx, ry, 34, 0.03, -0.25, 0.55, 0.71)
	c.use(matAbyssAtolla)
	drawAbyssStrand(c, v, pts, inkMid, 0.4, nil)
}

// ---------------------------------------------------------------------------------------
// Sparks: plankton flashing where a vortex ring sweeps past. The plankton are dealt out on a
// grid fixed in the water (the current carries them), each with a depth; a ring lights each
// one as it passes, and the light fades. A few are copepods that squirt a glowing cloud.

const (
	abyssPlanktonTile = 0.03
	abyssRingTau      = 5.0  // ticks: how quickly a ring slows
	abyssSparkFade    = 4.5  // ticks for a flash to fade to 1/e
	abyssPuffFade     = 15.0 // a glowing cloud lingers
	abyssViewTilt     = 0.24 // nearer plankton sit lower on screen (seen a little from above)
)

func (s *abyssBio) drawSparks(c *dotCanvas, v abyssView) {
	drift := float64(abyssCurrentX * float64(s.now))
	for ri := range s.rings {
		r := &s.rings[ri]
		if !r.used {
			continue
		}
		age := float64(s.now - r.born)
		if age > 3.5*abyssRingTau+5*abyssPuffFade {
			continue
		}
		px, py := -r.ay, r.ax // across the ring
		reach := float64(r.r*1.45) + 0.03
		ex, ey := r.ox-float64(r.ax*r.travel), r.oy-float64(r.ay*r.travel)
		minX, maxX := math.Min(r.ox, ex)-reach, math.Max(r.ox, ex)+reach
		minY, maxY := math.Min(r.oy, ey)-reach, math.Max(r.oy, ey)+reach
		tube := float64(0.2*r.r) + 0.008
		for ty := int(math.Floor(minY / abyssPlanktonTile)); ty <= int(math.Floor(maxY/abyssPlanktonTile)); ty++ {
			for tx := int(math.Floor(minX / abyssPlanktonTile)); tx <= int(math.Floor(maxX/abyssPlanktonTile)); tx++ {
				id := tx*92821 ^ ty*68917
				for q := 0; q < 1; q++ {
					pid := id*3 + q
					x0 := float64(float64(float64(tx)+hash01(pid, 7401)) * abyssPlanktonTile)
					y0 := float64(float64(float64(ty)+hash01(pid, 7402)) * abyssPlanktonTile)
					z := float64(float64(hash01(pid, 7403)*2-1) * 0.3)
					rx, ry := x0-r.ox, y0-r.oy
					behind := -(float64(rx*r.ax) + float64(ry*r.ay))
					f := behind / r.travel
					if f < -0.06 || f >= 0.97 {
						continue
					}
					f = math.Max(0, f)
					hit := float64(-abyssRingTau * math.Log(1-f))
					if age < hit {
						continue
					}
					across := float64(rx*px) + float64(ry*py)
					rho := math.Hypot(across, z)
					d := math.Abs(rho - float64(r.r*(1+float64(0.4*f))))
					if d > tube {
						continue
					}
					puff := hash01(pid, 7404) < 0.12
					fade := abyssSparkFade
					if puff {
						fade = abyssPuffFade
					}
					dt := age - hit
					in := r.strength * (1 - float64(0.5*f)) * math.Sqrt(1-d/tube) * math.Exp(-dt/fade)
					if r.scale < 0.7 {
						in *= 0.7
					}
					sx, sy := v.at(x0+drift, y0+float64(abyssViewTilt*z))
					gx, gy := roundInt(sx), roundInt(sy)
					abyssSpark(c, gx, gy, in)
					if puff && dt > 1 && in > 0.12 { // the cloud spreads as it fades
						sp := 1 + int(dt/6)
						abyssSpark(c, gx+sp, gy, float64(in*0.6))
						abyssSpark(c, gx-sp, gy+1, float64(in*0.5))
					}
				}
			}
		}
	}
}

func abyssSpark(c *dotCanvas, x, y int, in float64) {
	switch {
	case in > 0.62:
		c.use(matAbyssSpark)
		c.set(x, y, inkLight)
	case in > 0.32:
		c.use(matAbyssGlow)
		c.set(x, y, inkNear)
	case in > 0.13:
		c.use(matAbyssEmber)
		c.set(x, y, inkMid)
	}
}

// ---------------------------------------------------------------------------------------
// The burglar alarm: bright spots of blue light chase each other round the Atolla's margin
// and its coronal groove, with a glow thrown on the water around it.

const abyssAlarmLap = 14.0 // ticks for the light to race once round the bell

// abyssAlarmEnvelope is the alarm's brightness at age a: on at once, fading at the end.
func abyssAlarmEnvelope(a int) float64 {
	return 1 - float64(smoothstep(abyssAlarmLen-24, abyssAlarmLen, float64(a))) // on at once
}

func (s *abyssBio) drawAlarm(c *dotCanvas, v abyssView, age int) {
	p := s.j[abyssAtolla].abyssPose
	b := abyssBellOf(abyssAtolla, p.c)
	l := s.local(v, p)
	env := abyssAlarmEnvelope(age)
	lk := s.alarmLk
	heads := lk.heads
	turn := float64(2 * math.Pi * wrapModF(float64(age)/lk.lap, 1))
	if lk.dir < 0 || lk.from != 0 { // this alarm's own way round
		turn = lk.from + float64(lk.dir*turn)
	}
	light := func(ang float64) float64 {
		best := 0.0
		for h := 0; h < heads; h++ {
			head := turn + float64(2*math.Pi*float64(h)/float64(heads))
			behind := wrapModF(head-ang, 2*math.Pi)
			if lk.dir < 0 { // the trail lies the other side of a head running backwards
				behind = wrapModF(ang-head, 2*math.Pi)
			}
			best = math.Max(best, math.Exp(-behind/1.1))
		}
		return float64(best * env)
	}
	draw := func(ang float64, front bool, scale float64) (bool, uint8) {
		in := float64(light(ang) * scale)
		if !front {
			in *= 0.8
		}
		switch {
		case in > 0.85:
			c.use(matFlash)
			return true, inkLight
		case in > 0.55:
			c.use(matAbyssSpark)
			return true, inkLight
		case in > 0.28:
			c.use(matAbyssGlow)
			return true, inkNear
		case in > 0.1:
			c.use(matAbyssEmber)
			return true, inkMid
		}
		return false, 0
	}
	// A band of light: the margin and, a dot further out, its glow on the water.
	s.ellipse(c, l, float64(b.rm*1.02), float64(b.md*1.02), 0, func(ang float64, front bool) (bool, uint8) { return draw(ang, front, 1) })
	s.ellipse(c, l, float64(b.rm*1.12)+float64(1/l.k), float64(b.md*1.12)+float64(1/l.k), 0, func(ang float64, front bool) (bool, uint8) {
		return draw(ang+0.08, front, 0.8)
	})
}
