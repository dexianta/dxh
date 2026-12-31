package pixel

import "math"

// Ice fishing in half-blocks: the igloo glowing at its door, the fisher and the hole, the husky
// that comes out now and then. Everything keeps the braille scene's clock (icefish.go).

var (
	iceFisher = newSprite(
		".........fffff..........",
		".......fffffffff........",
		"......ffpppppppff.......",
		".....ffpppppppppff......",
		".....fpppppppppppf......",
		".....fpppppppppppf......",
		".....fpppppppppppf......",
		".....ffpppppppppff......",
		"......fdpppppppdf.......",
		".......ddddddddd........",
		".....pppppppppppp.......",
		"....pppppppppppppp......",
		"...ppppppppppppppppp....",
		"...pppppppppppppppppppp.",
		"...pppppppppppppddpppppm",
		"...ppppppppppppppp.dppmm",
		"...ppppppppppppppp...mm.",
		"..ppppppppppppppppp.....",
		"..ppppppppppppppppp.....",
		"..ppppppppppppppppp.....",
		".ddddddddddddddddddd....",
		".wwwwwwwwwwwwwwwwwww....",
		".wrwwrwwrwwrwwrwwrww....",
		"..wwwwwwwwwwwwwwwww.....",
		"...bbbbb.....bbbbb......",
		"...bbbbb.....bbbbb......",
	)
	iceFisherPal = newPal("", 'f', 0xf2e6d2, 'p', 0xc07c48, 'd', 0x86512f, 'm', 0x8c4038, 'w', 0xeee4d4, 'r', 0xb0433a, 'b', 0x5c4638)

	huskySits = newSprite(
		"..g.......g..",
		"..gg.....gg..",
		"..gpg...gpg..",
		"..ggggggggg..",
		".ggwwgggwwgg.",
		".gwkwgggwkwg.",
		".gwwwwgwwwwg.",
		"..gwwkkkwwg..",
		"...wwwkwww...",
		"..ggwwwwwgg..",
		".gggwwwwwggg.",
		".gggwwwwwggg.",
		"ggggwwwwwgggg",
		"ggggwwwwwgggg",
		"gggwwwgwwwggg",
		".wwwww.wwwww.",
	)
	huskyStands = newSprite(
		".................g.g..",
		"................ggggg.",
		".gg.............gwkggg",
		"ggwg............gwwwwk",
		"gw.g...........gggwww.",
		".g.gg.........gggww...",
		"...ggggggggggggggww...",
		"...ggggggggggggggw....",
		"...gggggggggggggww....",
		"...gggwwwwwwwwwwww....",
		"...gggw......gww......",
		"...ggw.......gww......",
		"...ggw.......gww......",
		"...gw........gw.......",
		"...ww........ww.......",
	)
	huskyWalks = newSprite(
		".................g.g..",
		"................ggggg.",
		".gg.............gwkggg",
		"ggwg............gwwwwk",
		"gw.g...........gggwww.",
		".g.gg.........gggww...",
		"...ggggggggggggggww...",
		"...ggggggggggggggw....",
		"...gggggggggggggww....",
		"...gggwwwwwwwwwwww....",
		"...ggwg......wgww.....",
		"..gg..gw.....gw.gw....",
		"..gw...gw...gw...gw...",
		".gw....gw...gw....w...",
		".ww....ww...ww....ww..",
	)
	huskyPal = newPal("", 'g', 0x4c5568, 'w', 0xe6eaf2, 'k', 0x1c2028, 'p', 0xc49a96)

	iceLamp = newSprite(
		"..kk..",
		".k..k.",
		".kkkk.",
		"kyyyyk",
		"kyYYyk",
		"kyYYyk",
		"kyyyyk",
		"kkkkkk",
	)
	iceLampPal = newPal("yY", 'k', 0x4a4038, 'y', 0xffc45c, 'Y', 0xfff0b8)
)

const flatIceSalt = 0xF1A7D0

func drawFlatIcefish(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	v := iceLayout(&dotCanvas{w: f.c.w * 2, h: f.c.h * 2}, an, st)
	if f.h() < 20 {
		return
	}
	T, e, dir := iceTime(st), iceWindE(st), v.dir
	q := clampF(math.Min(f.h()/160, f.w()/195), .36, .8) // small, in a big night
	salt := st.mix(flatIceSalt)
	by := math.Round(f.bot - 24*q)
	hz := math.Round(by - 36*q)
	camp := 1.0
	if f.c.dots != nil {
		by, q = math.Round(f.bot-19), .8
		camp = clampF(f.w()/150, .5, 1)
	}
	at := func(d float64) float64 { return math.Round(f.cx() + dir*d*q) } // px out from the middle
	gx, gy, gr, gh := at(-50), by-9*q, 41*q, 42*q
	fx, lx, hx, hy := at(36), at(2), at(64), by+3*q
	if f.c.dots != nil {
		fx, lx = math.Round(f.cx()+dir*37*camp), math.Round(f.cx()+dir*8*camp)
	}
	doorX, doorY := gx+dir*gr*.62, gy+6*q

	// The sky: stars, the crescent, and on some nights a green curtain over the ridges.
	mx, my, mr := f.cx()+dir*f.w()*.33, f.top+(hz-f.top)*.24, 7.5*q
	for i := 0; i < int(f.w()*(hz-f.top)/900); i++ {
		c := hexc(0x59627c)
		if hash01(i, salt+1) > .8 {
			c = hexc(0xc8d2e8)
		}
		f.mote(f.lo+hash01(i, salt+2)*f.w(), f.top+hash01(i, salt+3)*(hz-f.top)*.9, c)
	}
	if env := iceAuroraEnv(st, T); env > .02 {
		f.iceCurtain(env, T, hz, q, salt)
	}
	for y := int(my - mr); y <= int(my+mr); y++ {
		for x := int(mx - mr); x <= int(mx+mr); x++ {
			p, r := (float64(x)+.5-mx)/mr, (float64(y)+.5-my)/mr
			if a := math.Hypot(p+dir*.5, r+.22); p*p+r*r < 1 && a > .92 {
				c := hexc(0xf3edd6)
				if a < 1.08 {
					c = hexc(0xb9b9b4)
				}
				f.dot(x, y, c)
			}
		}
	}

	flick := .92 + .16*flatNoise(T*3.1, salt+8)
	if f.c.dots != nil {
		f.iceCamp(v, st, T, e, by, camp, flick, opt.LightTheme, salt)
	} else {
		// The snow: low cushions, blue under the moon, amber where the door and the lantern reach.
		moon := flatLamp{x: dir * .55, y: -.75, z: .5, power: .62, tone: &toneMoon, far: true}
		door := flatLamp{x: doorX + dir*5*q, y: doorY - 6*q, z: 12 * q, power: 1.7 * flick, reach: 26 * q, tone: &toneLantern}
		lamp := flatLamp{x: lx, y: by - 1*q, z: 11 * q, power: 1.45 * flick, reach: 21 * q, tone: &toneLantern}
		for x := int(f.lo); x < int(f.hi); x++ {
			fx := float64(x)
			for y := int(hz); y < int(f.bot); y++ {
				d := (float64(y) - hz) / (f.bot - hz)
				w := flatNoise(fx*.022/q+float64(y)*.03, salt+9) - flatNoise(fx*.022/q+float64(y)*.03+.12, salt+9)
				ny := -.55 - .5*d
				if opt.LightTheme || f.c.dots != nil { // (on paper, light on the snow is just paper)
					continue
				}
				f.face(x, y, snowFlat.mul(.8), w*5, ny, -1.3*math.Abs(float64(y)-by-2*q)) // (light lies long on the ground)
			}
		}
		f.light(moon, door, lamp)
		if f.c.dots != nil && !opt.LightTheme {
			// The door throws a fan of light out over the snow; the lantern stands in its own small ring.
			f.spill(doorX-40*q, doorY, doorX+60*q, f.bot, func(x, y float64) float64 {
				d := (y - doorY) / (21 * q) // how far out from the doorstep
				u := math.Abs(x-doorX-dir*5*q*d) / (7*q + 13*q*d)
				v := (1.05 - d) * clampF(2.2*(1-u), 0, 1) * (.9 + .1*flick)
				lu, lv := (x-lx)/(13*q), (y-by-3*q)/(5.5*q)
				return math.Max(v, .75*flick*(1-math.Sqrt(lu*lu+lv*lv)))
			})
		}

		// The hole: black water in a rim of ice.
		rx, ry := 9*q, 3.2*q
		for y := int(hy - ry*1.7); y <= int(hy+ry*1.7); y++ {
			for x := int(hx - rx*1.5); x <= int(hx+rx*1.5); x++ {
				dx, dy := (float64(x)+.5-hx)/rx, (float64(y)+.5-hy)/ry
				switch d := math.Hypot(dx, dy); {
				case d < 1:
					c := hexc(0x0d1a28)
					if dy > .3 {
						c = hexc(0x1b3a52)
					}
					f.dot(x, y, c)
				case d < 1.32:
					c := hexc(0xe4f2ff)
					if dy < 0 {
						c = hexc(0x86a4c4)
					}
					f.dot(x, y, c)
				}
			}
		}

		f.igloo(gx, gy, gr, gh, dir, doorX, doorY, q, []flatLamp{moon, door, lamp})

		// Shadows on the snow, away from the lantern.
		shade := func(x, y, w float64) {
			for X := iround(x - w); X <= iround(x+w); X++ {
				u := (float64(X) - x) / w
				for Y := iround(y - 1.6*q*math.Sqrt(math.Max(0, 1-u*u))); Y <= iround(y+1.6*q*math.Sqrt(math.Max(0, 1-u*u))); Y++ {
					f.dark(X, Y)
				}
			}
		}

		// The husky: out of the door, to sit beside him, and home again.
		if hv := iceHuskyVisit(st); hv.on {
			m, b := v.huskyMoment(hv), v.huskyBeats(hv)
			sx, sy := v.huskySpotX(), v.huskySpotY()
			u := (m.x - v.ox) / (sx - v.ox)
			w := (m.y - v.ob) / math.Max(1, sy-v.ob)
			spot := at(17.5)
			x, y := doorX+(spot-doorX)*u, doorY+(by+5*q-doorY)*w
			size := q * (.72 + .28*clampF(u*3, 0, 1))
			s, bob, flip := &huskyStands, 0.0, dir < 0
			switch {
			case hv.t >= b.sitFrom+huskyDown*.5 && hv.t < b.upFrom+huskyDown*.5:
				s = &huskySits
			case hv.t < b.outEnd || hv.t >= b.back:
				if int(T*5)&1 == 0 {
					s = &huskyWalks
				} else {
					bob = -.6
				}
				flip = (dir < 0) != (hv.t >= b.back)
			}
			if m.presence > .5 {
				f.rim = 0
				if f.c.dots == nil {
					shade(x, y, 7*size)
				}
				f.sprite(s, huskyPal, x, y+bob, size, 4, 4, 0, flip)
				f.light(moon, door, flatLamp{x: lamp.x, y: lamp.y, z: 14 * q, power: 1.1 * flick, reach: 34 * q, tone: &toneLantern})
			}
		}

		// The lantern, then him: his back to us, one arm out over the ice.
		shade(fx-dir*1*q, by+.5*q, 13*q)
		f.rim = 0 // (they show whole)
		f.sprite(&iceFisher, iceFisherPal, fx, by+1*q, q, 5, 4, 0, dir < 0)
		f.light(moon, flatLamp{x: lamp.x, y: lamp.y - 6*q, z: 16 * q, power: 2.3 * flick, reach: 34 * q, tone: &toneLantern},
			flatLamp{x: -dir * .7, y: -.3, z: .6, power: .25, tone: &toneLantern, far: true})
		if f.c.dots == nil {
			shade(lx, by+3*q, 4*q)
		}
		f.sprite(&iceLamp, iceLampPal, lx, by+3*q, math.Max(q, .6), 2, 2, 0, false)
		f.light(lamp)

		f.iceLine(st, T, e, fx+dir*11*q, by-10*q, by, hx, hy, q, dir)

	}

	// His breath.
	n := math.Floor(T / iceBreathGap)
	if a := T - n*iceBreathGap - 1.5*hash01(int(n), st.mix(iceSalt+80)); a >= 0 && a <= iceBreathLen {
		u := a / iceBreathLen
		cx, cy := fx+dir*(9+3*a)*q+v.wind*a*(1+4*e)*q, by-(20+4*a)*q
		for i := 0; i < 7-int(5*u); i++ {
			ox, oy := (2*hash01(i+int(n)*7, salt+12)-1)*(1.5+3*u)*q, (2*hash01(i+int(n)*7, salt+13)-1)*(1+1.6*u)*q
			f.mote(cx+ox, cy+oy, hexc(0x9fb0c8).mix(hexc(0x55617a), u))
		}
	}

	// The snow in the air: flurries, driven flat as typing raises the wind.
	w, band := float64(f.c.w), f.h()+4
	wind, fall := (st.drift*iceWindIdle+st.typedPos*iceWindType)*.5*f.speed(), (st.drift*iceFallIdle+st.typedPos*iceFallType)*.5*f.speed()
	intensity := .06 + .5*e
	for i := 0; i < int(math.Min(700, w*band/75)); i++ {
		if hash01(i, salt+14) > intensity {
			continue
		}
		z := hash01(i, salt+15)
		sp := .6 + .8*z
		y := f.top - 2 + wrapModF(hash01(i, salt+16)*band+fall*sp, band)
		x := wrapModF(hash01(i, salt+17)*w+v.wind*wind*sp+.8*math.Sin(T*1.1*sp+6.28*z), w)
		c := hexc(0x66718a)
		if z > .55 {
			c = hexc(0xb4c0d6)
		}
		if z > .86 {
			c = hexc(0xeef3ff)
		}
		if math.Hypot(x-lx, y-by) < 22*q {
			c = hexc(0xffd890)
		}
		if l := e*4*sp - .6; l >= 1 {
			f.streak(x-v.wind*l, y-l*(.22-.12*e), x, y, c.mul(.72))
		}
		f.mote(x, y, c)
		if z > .93 {
			f.mote(x+1, y, c)
		}
	}
	// A gust lifts loose snow off the ice, in low ribbons.
	if env, k, age := v.gust(st, T, e); env > 0 {
		for r := 0; r < 2+int(3*e); r++ {
			id := k*7 + r
			y0 := hz + 4 + (f.bot-hz-6)*hash01(id, salt+18)
			x0 := f.lo + wrapModF(hash01(id, salt+19)*f.w()+v.wind*age*(13+8*hash01(id, salt+20)), f.w())
			for d := 0.0; d < env*q*(16+18*hash01(id, salt+21)); d++ {
				if x := x0 - v.wind*d; x >= f.lo && x < f.hi && (math.Abs(x-fx) > 14*q || y0 > by+2*q) {
					f.mote(x, y0-1.2*math.Sin(x*.12+age*2), hexc(0x8fa0bc))
				}
			}
		}
	}
}

// igloo is the dome: courses of snow blocks getting smaller towards the crown, and a low arched
// tunnel whose door glows.
func (f *flatArt) igloo(x, y, r, h, dir, doorX, doorY, q float64, lamps []flatLamp) {
	courses := 5.0
	block, seam := hexc(0xdfe8f6), hexc(0x9fb0cc)
	rim := f.rim
	if f.c.dots != nil { // in fine pixels it's a solid little house, its blocks lit by the moon
		f.rim, courses = 0, 4
		block, seam = block.mul(.82), seam.mul(.82)
	}
	for Y := int(y - h); Y <= int(y+3*q); Y++ {
		for X := int(x - r); X <= int(x+r); X++ {
			nx := (float64(X) + .5 - x) / r
			ny := (y - float64(Y) - .5) / h
			foot := 0.0
			if ny < 0 { // its foot curves towards us
				foot = -ny * h
				if foot > 3*q*math.Sqrt(math.Max(0, 1-nx*nx)) {
					continue
				}
				ny = 0
			}
			d := nx*nx + ny*ny
			if d >= 1 {
				continue
			}
			nz := math.Sqrt(1 - d)
			lat := math.Asin(clampF(ny+.06*nz, 0, 1)) / (math.Pi / 2) * courses
			c := block
			row := math.Floor(lat)
			lon := math.Atan2(nx, nz)
			n := math.Max(3, math.Round(9*math.Cos((row+.5)/courses*math.Pi/2)))
			at := lon/math.Pi*n + .5*math.Mod(row, 2) + .13*row
			px := courses / (math.Pi / 2) / h // a pixel, in courses
			pw := n / math.Pi / (r * math.Max(.25, nz))
			tint := .94 + .1*fireHash(int(row), int(math.Floor(at)), 0x1CE)
			c = c.mul(tint)
			if lat-row < px*1.1/math.Max(.35, math.Cos((row)/courses*math.Pi/2)) && row > 0 || at-math.Floor(at) < pw {
				c = seam
				if g := dir * nx; f.c.dots == nil && g < .5 && fireHash(X/4, Y/3, 0x1D0) < .72 { // its joints, faintly
					c = hexc(0x475268)
					if g > .1 {
						c = hexc(0x5d6a84)
					}
					f.set(X, Y, litPx{c: c, emit: true})
					continue
				}
				// a little of the light inside seeps through on the door's side
				if g := dir*nx - .15 - .5*ny; f.c.dots == nil && g > 0 && fireHash(X/3, Y/2, 0x1CF) < g*1.2 {
					c = hexc(0xffb765)
				}
			}
			if d > 1-3/r && f.c.dots == nil { // its round outline, brighter towards the moon
				c = hexc(0x5b6880)
				if dir*nx+.4*ny > .3 {
					c = hexc(0xb4c4e0)
				}
				f.set(X, Y, litPx{c: c, emit: true})
				continue
			}
			f.face(X, Y, c, 2.2*nx, -1.9*ny-.1, nz*r*.4)
		}
	}
	if f.c.dots != nil { // (its door faces away from its own walls)
		f.light(lamps[0])
	} else {
		f.light(lamps...)
	}
	f.rim = rim
	// The tunnel: an arch of blocks round the doorway.
	aw, ah := 14.5*q, 17*q
	iw, ih := 8.5*q, 11.5*q
	for Y := int(doorY - ah); Y <= int(doorY); Y++ {
		for X := int(doorX - aw); X <= int(doorX+aw); X++ {
			dx, dy := float64(X)+.5-doorX, doorY-float64(Y)-.5
			o := math.Hypot(dx/aw, dy/ah)
			i := math.Hypot(dx/iw, dy/ih)
			switch {
			case o >= 1:
			case i < 1: // the glow inside, brightest low down where the lamp stands
				c := hexc(0xf08a3a)
				if g := math.Hypot(dx/iw, dy/ih*.8); g < .45 {
					c = hexc(0xffedb0)
				} else if g < .74 {
					c = hexc(0xffc863)
				}
				f.set(X, Y, litPx{c: c, emit: true})
			default:
				// Its blocks are dark: a warm inner edge, the joints, and a pale outline.
				a := math.Atan2(dy, dx) / math.Pi * 7
				switch {
				case i < 1.16:
					f.set(X, Y, litPx{c: hexc(0xb07848), emit: true})
				case o > 1-1.5/aw:
					f.set(X, Y, litPx{c: hexc(0x8e9cb8), emit: true})
				case a-math.Floor(a) < .14:
					f.set(X, Y, litPx{c: hexc(0x5d6a84), emit: true})
				case f.c.dots != nil:
					f.set(X, Y, litPx{c: hexc(0x6a799f), emit: true})
				default:
					f.dark(X, Y)
				}
			}
		}
	}
	f.light(lamps...)
}

// iceCurtain is the aurora: broad rays standing on a folded hem, far off over the ridges.
func (f *flatArt) iceCurtain(env, T, hz, q float64, salt uint32) {
	for x := int(f.lo); x < int(f.hi); x += 2 {
		u := (float64(x) - f.lo) / f.w()
		pos := float64(x)/q + T*.4
		ray := flatNoise(pos*.3, salt+30)*.5 + flatNoise(pos*.07, salt+31)*.6
		b := env * ray * math.Min(1, 5*u*(1-u))
		foot := f.top + (hz-f.top)*(.62-.12*u) + 5*q*math.Sin(pos*.045) + 2*q*math.Sin(pos*.13-T*.05)
		high := (14 + 34*ray) * q
		for y := int(math.Max(f.top, foot-high)); y <= int(foot); y++ {
			t := (foot - float64(y)) / high
			v := b * math.Pow(clampF(1-t, 0, 1), .8)
			hue, lv := 0, -1
			if t > .6 {
				hue = 1
			}
			switch {
			case v > .5:
				lv = 2
			case v > .3:
				lv = 1
			case v > .1:
				lv = 0
			}
			if lv >= 0 && f.c.dots != nil { // a veil of dots, thicker where it's brighter
				for i := 0; i < 2; i++ {
					if bayer(x+i, y) < v*.9 {
						f.mote(float64(x+i), float64(y), auroraRamps[hue][lv])
					}
				}
			} else if lv >= 0 {
				f.dot(x, y, auroraRamps[hue][lv])
				f.dot(x+1, y, auroraRamps[hue][lv])
			}
		}
	}
}

// iceLine is his stick and line, jigging; and Enter's catch: the stick dips, the water breaks,
// and a fish comes up in an arc to flop on the ice.
func (f *flatArt) iceLine(st ambientState, T, e, handX, handY, by, hx, hy, q, dir float64) {
	tipX, tipY := hx-dir*2*q, by-17*q-4*q*iceJig(T, st)
	line := hexc(0xaebccf)
	fight := -1.0
	if st.event > 0 {
		fight = st.eventClock()
	}
	if fight >= 0 {
		bend := clampF(fight/iceBendIn, 0, 1)
		if r := fight - iceLaunch; r > 0 {
			bend = math.Exp(-r/.9) * math.Cos(r*2.2)
		}
		tipY += 7 * q * bend
		if bend > .3 {
			line = hexc(0xffffff)
		}
	}
	lineTo(tipX, tipY, hx, hy-1, func(X, Y, _ int) { f.dot(X, Y, line) })
	lineTo(handX, handY, tipX, tipY, func(X, Y, _ int) {
		f.dot(X, Y, hexc(0xd8a56a))
		if f.c.dots == nil {
			f.dot(X, Y+1, hexc(0x7a5230))
		}
	})
	if fight < 0 {
		return
	}
	k := iceCatchOf(st)
	r := fight - iceLaunch
	if r >= 0 && r < iceSplashIn { // the splash
		s := r / iceSplashIn
		for i := 0; i < 40; i++ {
			a := float64(i) / 40 * 2 * math.Pi
			if s < .6 || i%2 == 0 {
				f.dot(iround(hx+(10+7*s)*q*math.Cos(a)), iround(hy+(3.6+3*s)*q*math.Sin(a)), hexc(0xe8f6ff))
			}
		}
		for i := 0; i < 9; i++ {
			dx := (float64(i) - 4) * 2.2 * q
			up := (30*s - 36*s*s) * q * (.6 + .4*hash01(i, 0x1CE5))
			if up > 0 {
				f.dot(iround(hx+dx*(.6+1.2*s)), iround(hy-up), hexc(0xd4ecff))
				f.dot(iround(hx+dx*(.6+1.2*s)), iround(hy-up)+1, hexc(0x8fb8dc))
			}
		}
	}
	size := (k.size + 8) * q
	land := clampF(hx+dir*(8+k.far)*q, f.lo+size, f.hi-size*.6)
	landY := hy + 1*q
	switch {
	case r < 0:
	case r < iceFlight:
		s := r / iceFlight
		h := (k.h + 14) * q * 1.3
		x, y := hx+(land-hx)*s, hy+(landY-hy)*s-4*h*s*(1-s)
		a := math.Atan2(-4*h*(1-2*s), land-hx)
		f.fish(x, y, a, size, 0)
		if g := 1 - math.Abs(s-k.glint)/.14; g > 0 {
			for d := -1 - int(3*g); d <= 1+int(3*g); d++ {
				f.dot(iround(x)+d, iround(y)-1, hexc(0xffffff))
				f.dot(iround(x), iround(y)-1+d, hexc(0xffffff))
			}
		}
	case r < iceFlight+iceLie+iceFadeOut:
		l := r - iceFlight
		a := 0.0
		if dir < 0 {
			a = math.Pi
		}
		if l > 1.2 && l < 2 {
			a += .6 * math.Sin((l-1.2)/.8*math.Pi)
		}
		f.fish(land, landY, a, size, math.Max(0, (l-iceLie)/iceFadeOut))
		if l < 1.2 { // the snow it throws up
			for i := 0; i < 9; i++ {
				o := (float64(i) - 4) * (1.6 + 1.8*l) * q
				f.dot(iround(land+o), iround(landY-5*q*math.Sin(float64(i)/8*math.Pi)*(1-l/1.2)-1), hexc(0xf4f9ff))
			}
		}
	}
}

// fish is an arctic char heading a (radians): a green back, a silver flank and a red belly,
// fading away as gone goes to 1.
func (f *flatArt) fish(x, y, a, size, gone float64) {
	ca, sa := math.Cos(a), math.Sin(a)
	up := 1.0
	if ca < 0 {
		up = -1
	}
	for Y := int(y - size); Y <= int(y+size); Y++ {
		for X := int(x - size); X <= int(x+size); X++ {
			dx, dy := float64(X)+.5-x, float64(Y)+.5-y
			u, w := (dx*ca+dy*sa)/size+.5, (dy*ca-dx*sa)/size*up // 0 its tail … 1 its nose
			th := .17 * math.Pow(math.Max(0, math.Sin(math.Pi*clampF((u-.1)/.9, 0, 1))), .7)
			if u < .22 {
				th = math.Max(.05, (.22-u)*.95)
				if u < .1 && math.Abs(w) < (.1-u)*1.2 {
					continue
				}
			}
			if u < 0 || u > 1 || math.Abs(w) > th || gone > 0 && bayer(X, Y) < gone {
				continue
			}
			c := hexc(0xcfdde6)
			switch {
			case w < -th*.35:
				c = hexc(0x55807c)
			case w > th*.4:
				c = hexc(0xf0785a)
			}
			if u > .82 && u < .9 && w < 0 && w > -th*.5 {
				c = hexc(0x14202a)
			}
			f.dot(X, Y, c)
		}
	}
}
