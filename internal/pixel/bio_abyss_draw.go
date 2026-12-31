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
	v.k = clampF(v.k, 16, 150)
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
		{24, 0.035, 0.010, matAbyssSnowFar, inkFar},
		{37, 0.07, 0.018, matAbyssVeil, inkFar},
		{74, 0.15, 0.034, matAbyssBell, inkMid},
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
	return abyssBell{i: i, rc: rc, hc: hc, rm: float64(rc * (1 - float64(0.08*c))), md: float64(rc * 0.27)}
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
	// The bell moves a whole dot at a time, so its shading holds still on it. What hangs from it
	// glides: each strand crosses to the next dot in its own time, not all of them at once.
	free := l
	free.ox, free.oy = v.at(p.x, p.y)
	switch i {
	case abyssMedusa:
		s.drawTentacles(c, v, free, b, i, 14, 1.05, 0.3)
		s.drawOralArms(c, v, free, b)
	case abyssHydro:
		s.drawTentacles(c, v, free, b, i, 8, 0.36, 0.3)
	case abyssAtolla:
		s.drawAtollaTentacles(c, v, l, b)
	}
	s.drawBell(c, l, b, p)
}

// chord is how much jelly a line of sight at (u, w) goes through: the bell's thickness, less the
// hollow inside it. A shell shows best at its edge, where you look along its wall.
func (b abyssBell) chord(u, w float64) float64 {
	inner := float64(-.02 * b.hc)
	through := func(r, h, base float64) float64 {
		q := 1 - float64(u/r*u/r) - float64((w-base)/h*(w-base)/h)
		if q <= 0 {
			return 0
		}
		return r * math.Sqrt(q)
	}
	return math.Max(0, through(b.rc, b.hc, 0)-through(b.rc*.84, b.hc*.74, inner)) / b.rc
}

// drawBell paints a bell as clear jelly, lit a little from above and by its own margin: bright
// along its edge, all but empty in the middle, with its canals and gonads showing through, and
// a scalloped hem that glows.
func (s *abyssBio) drawBell(c *dotCanvas, l abyssLocal, b abyssBell, p abyssPose) {
	far := abyssKinds[b.i].scale < 0.7
	dim, body, rim := matAbyssVeil, matAbyssBell, matAbyssPale
	rimInk := inkNear
	switch {
	case b.i == abyssAtolla:
		dim, body, rim = matAbyssAtolla, matAbyssAtollaIn, matAbyssAtollaIn
	case far:
		dim, body, rim, rimInk = matAbyssSnowFar, matAbyssVeil, matAbyssVeil, inkMid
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
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			u, w := l.from(x, y)
			if math.Abs(u) >= b.rc {
				continue
			}
			f := u / b.rm
			low := 0.0
			if f*f < 1 {
				low = -b.md * math.Sqrt(1-float64(f*f))
			}
			if w > b.prof(u) || w < low {
				continue
			}
			up := clampF(w/b.hc, 0, 1)
			in := float64(b.chord(u, math.Max(0, w)) * (.42 + float64(.78*up))) // the light comes from above
			if w < 0 {                                                          // looking up into the opening
				in = .1
			}
			in += float64(.16*alarm) + float64(.1*math.Exp(-9*up)) // and from the hem
			if b.i == abyssAtolla {
				in = float64(in*.8) + .06
			}
			if b.i == abyssMedusa && b.nearGonad(u, w) {
				continue // clear jelly round them, so they show crisp
			}
			dx, dy := x-int(l.ox), y-int(l.oy)
			switch grain := evenNoise(dx+512, dy+512); {
			case in > .42 && grain < float64(1.5*in)-.2:
				c.use(body)
				c.set(x, y, inkMid)
			case in > .09 && grain < float64(.95*in)-.02:
				c.use(dim)
				c.set(x, y, inkFar)
			}
		}
	}
	switch b.i {
	case abyssAtolla: // the coronal groove, between the dome and the marginal zone, and its red stomach
		gr := float64(0.56 * b.rc)
		c.use(rim)
		s.ellipse(c, l, gr, gr*0.24, b.prof(gr), func(a float64, front bool) (bool, uint8) { return front, inkMid })
		s.ellipse(c, l, float64(.22*b.rc), float64(.1*b.rc), float64(.5*b.hc), func(float64, bool) (bool, uint8) { return true, inkMid })
		s.ellipse(c, l, float64(.12*b.rc), float64(.05*b.rc), float64(.5*b.hc), func(float64, bool) (bool, uint8) { return true, inkMid })
	case abyssMedusa:
		s.drawBellInside(c, l, b)
	default:
		c.use(matAbyssVeil) // its stomach hangs in the middle like a clapper
		for k := 0.; k < 1; k += .06 {
			x, y := l.at(0, float64(b.hc*(.8-float64(.7*k))))
			c.set(roundInt(x), roundInt(y), inkMid)
		}
	}
	// The outline, brightest where the light falls on it.
	const steps = 64
	px, py := 0., 0.
	for n := 0; n <= steps; n++ {
		ph := -math.Pi/2 + float64(math.Pi*float64(n)/steps)
		u := b.rc * math.Sin(ph)
		x, y := l.at(u, b.prof(u))
		c.use(rim)
		if math.Abs(ph) > 1.15 {
			c.use(body)
		}
		if n > 0 {
			c.lineF(px, py, x, y, rimInk)
		}
		px, py = x, y
	}
	s.drawHem(c, l, b, p, dim, rim, rimInk)
}

// abyssTilt is how open the rings inside the pale medusa's bell look: we see it from a little
// below its shoulder.
const abyssTilt = .42

// gonad is where the k-th of the pale medusa's four gonads sits round its stomach, in the
// bell's own frame, and whether it's on the far side.
func (b abyssBell) gonad(k int) (a, u, w float64, far bool) {
	a = float64(math.Pi/2*float64(k)) + .35
	r := float64(b.rc * .37)
	return a, float64(r * math.Cos(a)), float64(b.hc*.5) - float64(r*abyssTilt*math.Sin(a)), math.Sin(a) < 0
}

const gonadR = .19 // of the bell's radius

func (b abyssBell) nearGonad(u, w float64) bool {
	for k := range 4 {
		_, gu, gw, _ := b.gonad(k)
		dx, dy := (u-gu)/b.rc, (w-gw)/(b.rc*abyssTilt)
		if float64(dx*dx)+float64(dy*dy) < (gonadR+.07)*(gonadR+.07) {
			return true
		}
	}
	return false
}

// drawBellInside is what shows through the pale medusa: the canals running down from its
// stomach to the hem, and its four gonads round it, horseshoes with a little warmth in them.
func (s *abyssBio) drawBellInside(c *dotCanvas, l abyssLocal, b abyssBell) {
	c.use(matAbyssVeil)
	const canals = 12
	for k := range canals {
		a := 2 * math.Pi * (float64(k) + .5) / canals
		ca, sa := math.Cos(a), math.Sin(a)
		for q := .42; q < .97; q += .022 {
			ph := q * math.Pi / 2 // down the bell's wall from the top
			r, h := float64(b.rc*.93*math.Sin(ph)), float64(b.hc*.93*math.Cos(ph))
			u, w := float64(r*ca), h-float64(r*.3*sa)
			if b.nearGonad(u, w) {
				continue
			}
			x, y := l.at(u, w)
			if gx, gy := roundInt(x), roundInt(y); c.at(gx, gy) < inkMid && (sa > 0 || int(q*200)%3 == 0) {
				c.set(gx, gy, inkFar)
			}
		}
	}
	for k := range 4 {
		a, gu, gw, far := b.gonad(k)
		c.use(matAbyssWarm)
		ink := inkNear
		if far {
			c.use(matAbyssWarmFar)
			ink = inkMid
		}
		px, py := 0., 0.
		for n := 0; n <= 14; n++ { // open towards the middle
			t := a - 2.2 + float64(4.4*float64(n)/14)
			x, y := l.at(gu+float64(b.rc*gonadR*math.Cos(t)), gw-float64(b.rc*gonadR*abyssTilt*math.Sin(t)))
			if n > 0 {
				c.lineF(px, py, x, y, ink)
			}
			px, py = x, y
		}
	}
}

// drawHem is the bell's margin: a ring of lappets, the near side crisp with a glow at each one's
// tip, brighter as the bell squeezes; the far side faint through the bell.
func (s *abyssBio) drawHem(c *dotCanvas, l abyssLocal, b abyssBell, p abyssPose, dim, rim pixelMat, rimInk uint8) {
	far := abyssKinds[b.i].scale < 0.7
	lappets := 26.0
	if b.i == abyssAtolla {
		lappets = 22
	} else if b.i == abyssHydro {
		lappets = 8
	}
	s.ellipse(c, l, b.rm, b.md, 0, func(a float64, front bool) (bool, uint8) {
		tip := math.Abs(math.Cos(float64(a*lappets) / 2)) // 1 mid-lappet, 0 between lappets
		if !front {
			c.use(dim)
			return tip > 0.6, inkFar // the far lappets, faintly
		}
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
	if b.i == abyssMedusa { // each lappet's tip hangs a dot lower
		s.ellipse(c, l, b.rm, b.md, -1.2/l.k, func(a float64, front bool) (bool, uint8) {
			c.use(matAbyssGlow)
			return front && math.Abs(math.Cos(float64(a*lappets)/2)) > .72, inkMid
		})
	}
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
		// A bend runs down at about a dot a tick; the water it has to push aside evens it out.
		hp := s.pose(i, sj/0.011)
		for _, ago := range [...]float64{4, 8, 12} {
			q := s.pose(i, sj/0.011+ago)
			hp.vx += q.vx
			hp.vy += q.vy
		}
		hp.vx, hp.vy = float64(hp.vx/4), float64(hp.vy/4)
		const drag = 110.0
		dx, dy := 0.05-float64(hp.vx*drag), 1-float64(hp.vy*drag)
		speed := math.Hypot(hp.vx, hp.vy)
		spread := 1 - float64(0.5*smoothstep(0.0006, 0.0035, speed))
		wave := math.Sin(float64(2*math.Pi*wrapModF(t/(280+float64(130*salt))+salt, 1)) - float64(sj*7))
		ang := -float64(fan*spread*(1-float64(0.4*f))) + float64(sway*f*wave)
		ca, sa := math.Cos(ang), math.Sin(ang)
		dx, dy = float64(dx*ca)-float64(dy*sa), float64(dx*sa)+float64(dy*ca)
		m := math.Hypot(dx, dy)
		bl := float64(smoothstep(0, 0.06, sj))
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
		// The hem pulls its root in as the bell squeezes, and the pull runs down it as a wave,
		// dying away in the water.
		rest := abyssBellOf(i, .3).rm
		for j := 1; j < len(pts); j++ {
			was := abyssBellOf(i, s.pose(i, float64(float64(j)*seg)/0.011).c)
			keep := math.Exp(-float64(1.6 * float64(j) / float64(len(pts))))
			d := float64((rest + float64((was.rm-rest)*keep) - b.rm) * math.Cos(a))
			pts[j][0] += float64(d * l.cs)
			pts[j][1] += float64(d * l.sn)
		}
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

// drawOralArms hangs the medusa's four oral arms from the middle of its bell: long ribbons with
// ruffled edges, wide at the top and drawn out to a thread, that turn as they hang, so they show
// their breadth and then their edge. They lag the bell like the tentacles, but heavier.
func (s *abyssBio) drawOralArms(c *dotCanvas, v abyssView, l abyssLocal, b abyssBell) {
	const seg = 0.007
	t := float64(s.now)
	for _, a := range [...]int{0, 3, 1, 2} { // the far pair first
		side := float64(a) - 1.5
		x, y := l.at(float64(side*0.2*b.rm), -float64(b.md*0.35))
		rx, ry := (x-v.cx)/v.k, (y-v.cy)/v.k
		length := 0.62 + float64(0.3*hash01(a, 7320))
		pts := s.strand(abyssMedusa, rx, ry, int(length/seg), seg, float64(0.22*side/1.5), 0.42, 0.3+float64(0.23*float64(a)))
		turn := float64(2 * math.Pi * wrapModF(t/330+float64(float64(a)*0.29), 1))
		near := a == 1 || a == 2
		edge, fill, ink := matAbyssBell, matAbyssVeil, inkMid
		if !near {
			edge, fill, ink = matAbyssVeil, matAbyssSnowFar, inkFar
		}
		var last [2][2]float64
		for j := 1; j < len(pts); j++ {
			q := float64(j) / float64(len(pts)-1)
			dx, dy := pts[j][0]-pts[j-1][0], pts[j][1]-pts[j-1][1]
			m := math.Hypot(dx, dy)
			nx, ny := -dy/m, dx/m
			wide := .052 * math.Pow(1-q, .8) * (.2 + float64(.8*math.Abs(math.Sin(turn+float64(q*5.5)))))
			for k, sd := range [2]float64{-1, 1} {
				ruffle := float64(.011 * (1 - q) * math.Sin(float64(q*length*(95+float64(24*float64(k))))+turn+float64(2.1*float64(k))))
				off := float64(sd*wide) + ruffle
				ex, ey := v.at(pts[j][0]+float64(off*nx), pts[j][1]+float64(off*ny))
				if j > 1 && (q < .8 || j%3 != 0) {
					c.use(edge)
					c.lineF(last[k][0], last[k][1], ex, ey, ink)
				}
				last[k] = [2]float64{ex, ey}
			}
			// The ribbon between its edges, a thin veil, its specks fixed in the ribbon.
			c.use(fill)
			const lanes = 6
			for k := range lanes {
				if hash01(j*64+k, uint32(7340+a)) > .24 {
					continue
				}
				f := (float64(k) + hash01(j*64+k, uint32(7350+a))) / lanes
				gx, gy := roundInt(last[0][0]+float64((last[1][0]-last[0][0])*f)), roundInt(last[0][1]+float64((last[1][1]-last[0][1])*f))
				if c.at(gx, gy) < ink {
					c.set(gx, gy, inkFar)
				}
			}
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
