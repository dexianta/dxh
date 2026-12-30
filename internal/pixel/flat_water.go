package pixel

import "math"

// The water scenes in half-blocks: the pond, the shore and the deep sea.

// under draws with the braille scene's own code, then paints its dots in half-block pixels:
// for the specks that need no light (marine snow, plankton).
func (f *flatArt) under(mo *Motion, opt HDOptions, draw func(c *dotCanvas)) {
	b := &mo.hdBuf
	w, h := f.c.w*2, f.c.h*2
	b.dotInk, b.dotMat = reuseBytes(b.dotInk, w*h), reuseMats(b.dotMat, w*h)
	c := &dotCanvas{w: w, h: h, ink: b.dotInk, mat: b.dotMat}
	draw(c)
	dotsOnto(f.c, c, f.c.w, f.c.h/2, opt, 1, 2)
}

// ---------------------------------------------------------------------------------------
// pond: rain on a pond under the moon, lily pads, and the carp that lives there.

var (
	lotus = newSprite(
		"....p....",
		"..p.P.p..",
		".pPpPpPp.",
		"pPPPPPPPp",
		".pPPyPPp.",
		"..ppppp..",
	)
	lotusPal = newPal("", 'p', 0xe08aa8, 'P', 0xffd0dc, 'y', 0xf6d469)

	pondWater = [5]frgb{hexc(0x2c4258), hexc(0x24384d), hexc(0x1d2f42), hexc(0x182838), hexc(0x14222f)}
)

const flatWaterSalt = 0xF1A7C0

func drawFlatPond(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	c := &dotCanvas{w: f.c.w * 2, h: f.c.h * 2} // (for its layout only)
	v := pondLayout(c, an, st)
	if v.bottom-v.bank < 12 {
		return
	}
	s := clampF(math.Min(f.h()/168, f.w()/150), .4, 1)
	bank, bot := v.bank*.5+4*s, f.bot
	salt := st.mix(flatWaterSalt)
	mx := v.mx * .5
	moon := flatLamp{x: (mx - f.cx()) / f.w() * 1.2, y: -.75, z: .55, power: 1.25, tone: &toneMoon, far: true}

	// The water in flat bands, paler towards the far bank where it holds the sky.
	depth := func(y float64) float64 { return (y - bank) / (bot - bank) }
	at := func(x, y int) frgb {
		u := math.Pow(depth(float64(y)), .8)*5 + .35*(bayer(x, y)-.5) + .3*math.Sin(float64(x)*.05+float64(y)*.4)
		return pondWater[int(clampF(u, 0, 4))]
	}
	for y := int(bank); y < int(bot); y++ {
		for x := int(f.lo); x < int(f.hi); x++ {
			f.dot(x, y, at(x, y))
		}
	}
	// The moon in the water: a disc cut into strips that slide as the water moves.
	my, mr := bank+(bot-bank)*.2, 11*s
	for y := int(my - mr); y <= int(my+mr*2.6); y++ {
		d := float64(y) + .5 - my
		hw := 0.0
		if math.Abs(d) < mr {
			hw = math.Sqrt(mr*mr-d*d) * 1.25
		}
		row := y / 2
		k := math.Max(0, d/mr+.2) * .5
		if d > mr*.6 { // its tail, breaking up towards us
			hw = mr * .9 * fireHash(row, int(f.secs*1.6+3*fireHash(row, 7, salt)), salt)
			if row%2 == 0 {
				continue
			}
		}
		off := math.Sin(f.secs*1.4+float64(row)*1.9) * (1 + 3*k) * s
		for x := iround(mx + off - hw); x < iround(mx+off+hw); x++ {
			col := hexc(0xf2ecd2)
			if d > mr*.6 {
				col = hexc(0xa9b4bc)
			} else if math.Hypot(float64(x)-mx-off+mr*.3, d+mr*.2) > mr*.95 {
				col = hexc(0xcdd0c8)
			}
			f.dot(x, y, col)
		}
	}
	// A carp or two under the surface, dim shapes going about their business.
	for i := 0; i < 2; i++ {
		t := f.secs*(.07+.03*hash01(i, salt+1)) + 9*hash01(i, salt+2)
		x := f.cx() + f.w()*.3*math.Sin(t+float64(i)*2.4)
		y := bank + (bot-bank)*(.5+.14*float64(i)+.12*math.Sin(t*1.7+float64(i)))
		dir := 1.0
		if math.Cos(t+float64(i)*2.4) < 0 {
			dir = -1
		}
		f.carp(x, y, dir*(.95+.2*float64(i))*s, .18*math.Sin(f.secs*2.1+float64(i)), .34, i, at)
	}

	// The rings: each a low ridge of water, its moonward side bright, its other side dark.
	bright, pale := hexc(0xaec6dc), hexc(0x5f7f9c)
	pondEach(v, st, func(d pondDrop, lvl float64) {
		x, y := d.x*.5, d.y*.5
		if d.age < .9 && lvl > .4 {
			f.dot(iround(x), iround(y)-1, hexc(0xe6f0fa))
			f.dot(iround(x), iround(y), bright)
		}
		k := lvl * math.Pow(1-d.age/d.life, 1.1)
		a := v.speed * v.scale(d.y) * d.age * .5
		f.ring(x, y, a, a*v.flat(d.y), k, mx, bright, pale, at)
		if ai := a - math.Max(1.5, 3*v.scale(d.y)); d.inner && ai > 1.5 {
			f.ring(x, y, ai, ai*v.flat(d.y), k*.6, mx, bright, pale, at)
		}
	}, func(d pondDrop) {
		x, y := d.x*.5, d.y*.5-7*-d.age*(1+v.scale(d.y))
		for j := 0; j < 3; j++ {
			f.dot(iround(x), iround(y)-j, hexc(0x5b7896))
		}
	})

	// Lily pads, flat on the water, rocking a little; one or two in flower.
	for i := 0; i < 8; i++ {
		u := (float64(i) + .5 + .5*st.vary(flatWaterSalt+3, i)) / 8
		x := f.lo + f.w()*(.12+.8*u)
		dy := .34 + .58*hash01(i, salt+4)
		if i%2 == 1 {
			dy = .72 + .2*hash01(i, salt+4)
		}
		y := bank + (bot-bank)*dy + .6*math.Sin(f.secs*.9+float64(i))
		k := (.55 + .6*depth(y)) * s
		rx, ry := (10+4*hash01(i, salt+5))*k, (4+1.2*hash01(i, salt+5))*k
		cut := 6.28 * hash01(i, salt+6)
		leaf := hexc(0x5f9a62)
		if hash01(i, salt+7) < .35 {
			leaf = hexc(0x7a9a58)
		}
		for X := iround(x - rx); X <= iround(x+rx); X++ { // its shadow on the water
			f.dot(X, iround(y+ry)+1, pondWater[4].mul(.7))
		}
		f.blob(int(x-rx)-1, int(y-ry)-1, int(x+rx)+1, int(y+ry)+1, 2.2, 0, func(X, Y float64) bool {
			p, q := (X-x)/rx, (Y-y)/ry
			if p*p+q*q >= 1 {
				return false
			}
			return math.Abs(math.Remainder(math.Atan2(q, p)-cut, 2*math.Pi)) > .28 || p*p+q*q < .06
		}, func(X, Y int) frgb {
			p, q := (float64(X)+.5-x)/rx, (float64(Y)+.5-y)/ry
			if g := math.Remainder(math.Atan2(q, p)*3.5/math.Pi, 1); math.Abs(g) < .09 && p*p+q*q > .1 {
				return leaf.mul(.8)
			}
			return leaf
		}, leaf.mul(.62))
		if i == 2 || i == 5 && st.chance(flatWaterSalt+8, 0, .6) {
			f.sprite(&lotus, lotusPal, x+rx*.2, y, math.Max(k, .6), 2, 2, 0, false)
		}
	}
	f.light(moon)

	// The far bank: a dark line of grass with a few reeds, their tips catching the moon.
	for x := int(f.lo); x < int(f.hi); x++ {
		h := (3 + 5*flatNoise(float64(x)*.05, salt+9)) * s
		blade := (2 + 7*math.Pow(hash01(x, salt+10), 3)) * s
		if hash01(x, salt+11) < .05 {
			blade += 10 * s
		}
		sway := math.Sin(f.secs*.9+float64(x)*.07) * .8
		n := h + blade
		for j := 0.0; j < n; j++ {
			c := hexc(0x1b2a2c)
			if j > h {
				c = hexc(0x2a4038)
			}
			if j > n-2 && n > 9*s {
				c = hexc(0x8fa694)
			}
			f.dot(x+iround(sway*j/(16*s)), int(bank-j), c)
		}
		f.dot(x, int(bank)+1, pondWater[4])
	}

	// Enter: the carp rises, turns with a flash of its flank, and one wide ring spreads.
	if st.event > 0 {
		ac := st.eventClock()
		cp := pondCarpFor(st, an, v)
		x, y := cp.x*.5, cp.y*.5
		if ac < 6 {
			roll := math.Cos(ac * math.Pi / 3.2)
			sink := .6 * smoothstep(2.4, 6, ac)
			f.carp(x+cp.dir*(ac-2)*1.6*s, y, cp.dir*1.35*s, .5*roll, sink, int(st.eventPos)&1, at)
			if ac > .5 && ac < 2.8 { // the flank's silver, for an instant
				for i := -7; i <= 7; i++ {
					f.dot(iround(x+cp.dir*(ac-2)*1.6*s+float64(i)*s), iround(y-2*s-1.6*s*roll*(1-float64(i*i)/49)), hexc(0xf6fbff))
				}
			}
			for i := 0; i < 5; i++ { // and a few drops thrown up
				u := ac / 5
				f.dot(iround(x+(float64(i)-2)*5*s*(.5+u)), iround(y-(18*u-20*u*u)*(.6+.2*float64(i&1))*s-2), hexc(0xd4e4f2))
			}
		}
		if ac > pondGlintEnd && ac < pondCarpEnd {
			g := (ac - pondGlintEnd) / (pondCarpEnd - pondGlintEnd)
			reach := math.Min((bot-bank)*.75, f.w()*.42) * cp.s
			for j, k := range [3]float64{1, .8, .62} {
				a := 6*s + (reach-6*s)*g*k
				f.ring(x, y, a, a*v.flat(cp.y)*1.1, (1.25-.4*float64(j))*(1-g*.85), mx, hexc(0xe2eefa), hexc(0x7f9fbe), at)
			}
		}
	}
}

// ring draws a ripple on the water: a ridge lit on the side facing the moon at mx, dark on the
// other, thinning as its strength k (0..1) fades.
func (f *flatArt) ring(x, y, a, b, k, mx float64, bright, pale frgb, water func(x, y int) frgb) {
	if a < 1.2 || k <= .05 {
		return
	}
	b = math.Max(b, .8)
	n := int(2*math.Pi*a*.9) + 8
	th0 := math.Atan2(-1, (mx-x)/f.w()*2)
	lx, ly := 1<<30, 0
	for i := 0; i < n; i++ {
		th := 2 * math.Pi * float64(i) / float64(n)
		X, Y := iround(x+a*math.Cos(th)-.5), iround(y+b*math.Sin(th)-.5)
		if X == lx && Y == ly {
			continue
		}
		lx, ly = X, Y
		l := .5 + .5*math.Cos(th-th0)
		c := pale
		switch {
		case l*k > .52:
			c = bright
		case l < .25:
			c = water(X, Y).mul(.62)
		}
		if k < .3 {
			if i%3 == 0 {
				continue
			}
			c = c.mix(water(X, Y), .5)
		}
		f.dot(X, Y, c)
		if a > 5 && l > .3 && k > .35 { // the trough just inside it
			f.dot(iround(x+(a-1.4)*math.Cos(th)-.5), iround(y+(b-1)*math.Sin(th)-.5), water(X, Y).mul(.74))
		}
	}
}

// carp is a koi seen from above, size |k| (its sign the way it swims), bent by bend and sunk
// (0 at the surface … 1 lost in the dark water).
func (f *flatArt) carp(x, y, k, bend, sunk float64, coat int, water func(x, y int) frgb) {
	size, dir := math.Abs(k), 1.0
	if k < 0 {
		dir = -1
	}
	white, red := hexc(0xf0ece2), hexc(0xe8623a)
	if coat&1 == 1 {
		white, red = hexc(0xe9a23c), hexc(0xd9822e)
	}
	put := func(u, w float64, c frgb) {
		X, Y := iround(x+dir*u*size), iround(y+(w-bend*7*(1-u*u/90))*size*.7)
		f.dot(X, Y, c.mix(water(X, Y), sunk))
	}
	for u := -14.0; u <= 12; u += .5 {
		t := (u + 14) / 26
		half := 4.3 * math.Sin(math.Pi*math.Pow(t, .72))
		if u < -9 { // the tail's fan
			half = 1 + (-9-u)*.75
		}
		swim := math.Sin(f.secs*5+u*.3) * math.Max(0, 2-u*.2) * .35
		for w := -half; w <= half; w += .5 {
			if u < -11.5 && math.Abs(w) < (-11.5-u)*1.2 { // its fork
				continue
			}
			c := white
			if n := math.Sin(u*.62+float64(coat)*2) + .5*math.Sin(w*1.1+u*.3); n > .35 {
				c = red
			}
			if u < -9 {
				c = white.mul(.86)
			}
			if w > half-1.2 {
				c = c.mul(.68)
			}
			put(u, w+swim, c)
		}
	}
	for _, w := range [2]float64{-4.6, 4.6} { // its fins
		for u := 1.0; u < 5; u += .5 {
			put(u, w*(1-.08*u), white.mul(.8))
		}
	}
}

// ---------------------------------------------------------------------------------------
// shore: waves breaking on a beach under the moon; Enter lights the breakers blue.

var rowboat = newSprite(
	"rr..................................",
	"rRrr...........................rrrr.",
	".rWRrrr....................rrrrRWRr.",
	".rwWWRRrrrrr.........rrrrrrRRWWWwr..",
	"..rwwwWWWRRRrrrrrrrrrRRRRWWWWwwwr...",
	"..bbwwwwwwwWWWWWWWWWWWWWwwwwwwbbb...",
	"...bbbbwwwwwwwwwwwwwwwwwwwwbbbbb....",
	"....BbbbbbbbbbbbbbbbbbbbbbbbbbB.....",
	".....BBBbbbbbbbbbbbbbbbbbbbBBB......",
	"......BBBBBBBBBBBBBBBBBBBBBBB.......",
	".........BBBBBBBBBBBBBBBBB..........",
)
var rowboatPal = newPal("", 'r', 0xb4826a, 'R', 0xd8a884, 'W', 0xe6e0d0, 'w', 0xbfc0ba, 'b', 0x4f7f8c, 'B', 0x3a5f6c)

func drawFlatShore(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	v := shoreLayout(&dotCanvas{w: f.c.w * 2, h: f.c.h * 2}, an, st)
	if v.bottom-v.top < 12 {
		return
	}
	e := st.typedEnergy()
	s := clampF(math.Min(f.h()/168, f.w()/150), .4, 1)
	clock := shoreClock(st)
	glow := shoreGlowFor(st, an, v.w)
	salt := st.mix(flatWaterSalt + 20)
	hz, ys := v.hz*.5, v.ys*.5
	mx, my, mr := f.lo+f.w()*(.66+.1*st.vary(shoreSalt+1, 0)), f.top+(hz-f.top)*.42, 8.5*s
	blue := func(x float64, delay, w float64) float64 {
		if !glow.on {
			return 0
		}
		g := 0.0
		for i := -2.0; i <= 2; i++ {
			g += glow.at(x*2+i*22, delay)
		}
		return g / 5 * w
	}
	lit := func(c frgb, g float64, x, y int) frgb { // the sea's own light, in three flat steps
		if g > .02 {
			g += (bayer(x, y) - .5) * .1
		}
		switch {
		case g > .5:
			return c.mix(hexc(0x9df6ff), .85)
		case g > .22:
			return c.mix(hexc(0x35b6ff), .8)
		case g > .07:
			return c.mix(hexc(0x1f6fd0), .6)
		}
		return c
	}

	for i := 0; i < int(f.w()*(hz-f.top)/320); i++ { // stars
		c := hexc(0x59627c)
		if hash01(i, salt+1) > .8 {
			c = hexc(0xc8d2e8)
		}
		f.dot(int(f.lo+hash01(i, salt+2)*f.w()), int(f.top+hash01(i, salt+3)*(hz-f.top-3)), c)
	}
	f.disc(mx, my, mr, hexc(0xf3edd6), hexc(0xd3d0c2))
	// The sea in flat bands, paler towards the horizon.
	sea := [5]frgb{hexc(0x35506e), hexc(0x2a425e), hexc(0x21364f), hexc(0x1a2c42), hexc(0x152436)}
	water := func(x, y int) frgb {
		u := (float64(y) - hz) / (ys - hz)
		return sea[int(clampF(math.Pow(math.Max(0, u), .7)*5+(bayer(x, y)-.5)*.3, 0, 4))]
	}
	for y := int(hz); y < int(ys)+1; y++ {
		half := mr*.9 + (float64(y)-hz)*.24
		for x := int(f.lo); x < int(f.hi); x++ {
			c := water(x, y)
			if y == int(hz) {
				c = hexc(0x5d7a9a)
			}
			// The moon's path: short dashes, wider nearer us, that come and go.
			if d := math.Abs(float64(x) - mx); d < half {
				g := fireHash((x+y*5)/4, y, salt+4)
				tw := flatNoise(f.secs*1.3+g*40, salt+5)
				if (1-d/half)*.62+tw*.5 > .74 {
					c = hexc(0xdfe3da)
					if d > half*.5 {
						c = hexc(0x90a5b8)
					}
				}
			}
			f.dot(x, y, c)
		}
	}
	// The sand: dry and pale further up the beach, dark where the water's just been.
	sand := [4]frgb{hexc(0x3a3d47), hexc(0x4d4a4c), hexc(0x676054), hexc(0x7d735f)}
	for y := int(ys); y < int(f.bot); y++ {
		for x := int(f.lo); x < int(f.hi); x++ {
			u := (float64(y)-ys)/(f.bot-ys) + .12*(flatNoise(float64(x)*.04, salt+6)-.5)
			c := sand[int(clampF(u*4.6+(bayer(x, y)-.5)*.5, 0, 3))]
			if h := fireHash(x, y, salt+7); h < .012 {
				c = c.mul(1.4)
			} else if h > .985 {
				c = c.mul(.75)
			}
			// The waves' glow falls on the wet sand too.
			if near := 1 - (float64(y)-ys)/(26*s); near > 0 && glow.on {
				c = lit(c, blue(float64(x), shoreSpill, .5*near), x, y)
			}
			f.dot(x, y, c)
		}
	}

	// The waves, the far ones first.
	n0 := int(math.Floor(clock))
	last := n0
	for n := n0 + 1; n < n0+shoreMaxWaves; n++ {
		z := shoreDepth(clock - float64(n))
		if (v.hz+(v.yb-v.hz)/z)-v.hz < shoreFar*2 || (v.yb-v.hz)*shoreLambda/(z*z) < shoreGap*1.6 {
			break
		}
		last = n
	}
	crest, foam, foamLow := hexc(0x7d9dbf), hexc(0xf2f7fc), hexc(0x9db8d4)
	for n := last; n >= n0-1; n-- {
		u := clock - float64(n)
		w := v.wave(n, an, st, e)
		cx := (v.vx + w.x/shoreDepth(u)) * .5
		half := math.Max(w.half*.5, f.w()*.33) * (1.15 + .5*hash01(n, salt+8))
		switch {
		case u < -shoreRise: // a swell line: a lit crest over a dark trough
			z := shoreDepth(u)
			y := v.base(u, 0) * .5
			near := clampF((y-hz)/(v.yb*.5-hz), 0, 1)
			hw := half * (.45 + .55*near)
			for x := f.from(cx - hw); x <= f.to(cx+hw); x++ {
				d := math.Abs(float64(x)-cx) / hw
				if d > .8 && bayer(x, n) > (1-d)*5 {
					continue
				}
				if flatNoise(float64(x)*.045+w.ph*9+f.secs*.12, salt+16) < .42-.2*near { // it isn't one unbroken line
					continue
				}
				Y := iround(y + .8*near*math.Sin(float64(x)*.05*z+w.ph))
				c := crest.mix(water(x, Y), .5-.45*near)
				if math.Abs(float64(x)-mx) < mr+(y-hz)*.3 {
					c = hexc(0xd6dde0)
				}
				f.dot(x, Y, lit(c, blue(float64(x), 0, .5*near), x, Y))
				f.dot(x, Y+1, sea[4].mul(.85))
				if near > .55 {
					f.dot(x, Y+2, sea[4])
				}
			}
		case u < shoreBore: // rising, breaking, running in
			f.breaker(v, u, w, cx, half, e, s, salt, lit, blue, foam, foamLow)
		case u < shoreBore+shoreSwash: // the wash on the sand
			sp := shoreSwashPhase(u)
			run := w.run * .5
			back := math.Max(0, (sp-.5)/.5)
			for x := f.from(cx - half*1.1); x <= f.to(cx+half*1.1); x++ {
				d := math.Abs(float64(x)-cx) / (half * 1.1)
				scallop := 2.6 * s * shoreNoise(float64(x)*.09+w.ph*10, shoreSalt+31)
				edge := ys + (run*math.Sin(sp*math.Pi)+scallop)*math.Sqrt(math.Max(0, 1-d*d))
				high := ys + (run+scallop)*math.Sqrt(math.Max(0, 1-d*d))
				g := blue(float64(x), shoreSpill, .8)
				for y := int(ys) - 1; y <= int(high); y++ {
					switch {
					case float64(y) < edge-1.5: // a thin sheet of water, holding the sky
						c := hexc(0x2f4964)
						if fireHash(x/5, y, uint32(n)) < .16 {
							c = hexc(0x4b6a88)
						}
						f.dot(x, y, lit(c, g*.7, x, y))
					case float64(y) <= edge: // its lace edge
						c := foam
						if sp > .5 {
							c = foamLow
						}
						if fireHash(x/2, n, salt+9) < .25*back+.08 {
							continue
						}
						f.dot(x, y, lit(c, g, x, y))
					case sp > .5: // the wet it leaves, drying
						f.dot(x, y, sand[0].mix(hexc(0x2c3644), 1-back))
					}
				}
			}
		}
	}
	// A rowboat hauled up on the dry sand.
	bx := f.lo + f.w()*(.24+.05*st.vary(flatWaterSalt+21, 0))
	by := f.bot - 6*s
	for x := int(bx - 17*s); x < int(bx+17*s); x++ {
		f.dot(x, int(by), sand[0])
		f.dot(x, int(by)+1, sand[1])
	}
	f.sprite(&rowboat, rowboatPal, bx, by, math.Max(s, .5), 4, 4, 0, st.chance(flatWaterSalt+22, 0, .5))
	sea1 := flatLamp{x: glow.x0 * .5, y: ys - 6, z: 14, power: 2.4 * shoreGlowLevel(st), reach: 60 * s, tone: &toneSea}
	f.light(flatLamp{x: (mx - bx) / f.w() * 1.6, y: -.8, z: .55, power: 1.25, tone: &toneMoon, far: true}, sea1)
}

// from and to keep a span across the picture inside the open space.
func (f *flatArt) from(x float64) int { return int(math.Max(x, f.lo)) }
func (f *flatArt) to(x float64) int   { return int(math.Min(x, math.Ceil(f.hi)-1)) }

// toneSea is light from glowing water.
var toneSea = lampTones(frgb{.2, .26, .4}, frgb{.55, 1.05, 1.35})

// breaker is a wave from the moment it stands up out of the swell until it reaches the sand: a
// wall of water, clear and lit near its top, its lip pitching over where the break peels along
// it and white water behind.
func (f *flatArt) breaker(v shoreView, u float64, w shoreWave, cx, half, e, s float64, salt uint32, lit func(frgb, float64, int, int) frgb, blue func(x, d, w float64) float64, foam, foamLow frgb) {
	y := v.base(u, 0) * .5
	h := (8.5 + 1.7*w.h) * s * shoreStep(-shoreRise, -.05, u)
	if u > 0 {
		h *= 1 - .55*u/shoreBore
	}
	peel := -1.0
	if u >= 0 {
		peel = half * u / shorePeel * .9
	}
	peak := shoreStep(-.25, 0, u)
	face := [4]frgb{hexc(0x6fb4bc), hexc(0x3f8496), hexc(0x28586f), hexc(0x1b3b54)}
	for x := f.from(cx - half); x <= f.to(cx+half); x++ {
		d := math.Abs(float64(x) - cx)
		taper := shoreStep(half, half*.6, d)
		g := blue(float64(x), 0, 1)
		wob := .8 * math.Sin(float64(x)*.05+w.ph)
		if d < peel { // white water: a tumbling bank of foam
			hh := (h*.55 + 2.6*s*flatNoise(float64(x)*.22+f.secs*2.2, salt+12)) * (.35 + .65*taper)
			for q := 0.0; q < hh+1; q++ {
				c := foam
				switch t := q / (hh + 1); {
				case t > .78:
					c = foamLow.mul(.72)
				case t > .45:
					c = foamLow
				}
				if q > 0 && fireHash(x/2, int(q)+int(f.secs*5), salt+13) < .16 {
					c = foamLow.mul(.85)
				}
				Y := iround(y + wob - hh + q)
				f.dot(x, Y, lit(c, g, x, Y))
			}
			f.dot(x, iround(y+wob)+1, hexc(0x14283c))
			continue
		}
		hh := h * taper * (1 + .45*peak*math.Exp(-(d-math.Max(0, peel))/(16*s)))
		if hh < 1 {
			continue
		}
		top := y + wob - hh
		near := d - peel // how far from where it's breaking
		for q := 0.0; q <= hh; q++ {
			t := q / hh
			c := face[int(clampF(t*4, 0, 3))]
			if q < 1 {
				c = hexc(0xa8c8dc)
				if u > -.15 && d < half*.8 {
					c = foam
				}
			}
			if peel >= 0 && near < 9*s { // under the lip: the dark tube, and the lip over it
				k := near / (9 * s)
				switch {
				case t < .3*(1-k)+.12:
					c = foam
				case t < .75-.4*k:
					c = hexc(0x142c42)
				}
			}
			Y := iround(top + q)
			f.dot(x, Y, lit(c, g*(1-.6*t), x, Y))
		}
		f.dot(x, iround(y+wob)+1, hexc(0x122234))
		if peel >= 0 && near < 5*s && fireHash(x, int(f.secs*8), salt+14) < .5 { // spray
			f.dot(x, iround(top-2-4*s*fireHash(x, int(f.secs*8), salt+15)), lit(foamLow, g, x, int(top)))
		}
	}
}

// disc is the moon: a flat disc with a paler limb and a few darker seas.
func (f *flatArt) disc(x, y, r float64, c, sea frgb) {
	for Y := int(y - r); Y <= int(y+r); Y++ {
		for X := int(x - r); X <= int(x+r); X++ {
			dx, dy := (float64(X)+.5-x)/r, (float64(Y)+.5-y)/r
			if dx*dx+dy*dy >= 1 {
				continue
			}
			k := c
			if (dx+.3)*(dx+.3)+(dy+.2)*(dy+.2) < .1 || (dx-.3)*(dx-.3)+(dy-.25)*(dy-.25) < .06 || (dx-.05)*(dx-.05)*2+(dy+.55)*(dy+.55) < .03 {
				k = sea
			} else if dx*.6+dy*.8 > .74 {
				k = sea.mix(c, .4)
			}
			f.dot(X, Y, k)
		}
	}
}

// ---------------------------------------------------------------------------------------
// abyss: jellyfish lit from inside, in black water.

var (
	toneDeep  = lampTones(frgb{.16, .2, .34}, frgb{.62, .84, 1.12})
	toneAlarm = lampTones(frgb{.16, .2, .34}, frgb{.5, .95, 1.4})
)

func drawFlatAbyss(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	b := mo.bio.of(SceneAbyss).(*abyssBio).view(st)
	dv := abyssFrame(&dotCanvas{w: f.c.w * 2, h: f.c.h * 2}, an)
	dv.k *= 1.3 // (big enough for its bells to be seen as bells)
	v := abyssView{cx: dv.cx * .5, cy: dv.cy * .5, k: dv.k * .5, top: f.top, bottom: f.bot}
	alarm := 0.0
	var al flatLamp
	if a := b.alarmAge(); a >= 0 {
		lk := b.alarmLk
		alarm = abyssAlarmEnvelope(a) * (.75 + .25*math.Cos(2*math.Pi*wrapModF((float64(a)+st.part)/lk.lap, 1)*float64(lk.heads)))
		x, y := v.at(b.j[abyssAtolla].x, b.j[abyssAtolla].y)
		al = flatLamp{x: x, y: y, z: 10, power: 3 * alarm, reach: v.k * .55, tone: &toneAlarm}
	}
	f.under(mo, opt, func(c *dotCanvas) {
		lamp := abyssLamp{x: al.x * 2, y: al.y * 2, r: 1.3 * dv.k, in: alarm}
		drawAbyssSnow(c, dv, st.drift, lamp)
		drawAbyssSiphonophore(c, dv, st.drift, st.seed)
	})
	for _, i := range [...]int{abyssHydro, abyssAtolla, abyssMedusa} {
		f.jelly(b, v, i, al)
	}
	f.under(mo, opt, func(c *dotCanvas) {
		b.drawSparks(c, dv)
		if a := b.alarmAge(); a >= 0 {
			b.drawAlarm(c, dv, a)
		}
	})
}

// strandLine draws a tentacle: a line, brighter near its root, thinning to its tip.
func (f *flatArt) strandLine(v abyssView, pts [][2]float64, root, tip frgb, hidden func(x, y int) bool) {
	lx, ly, k := 1<<30, 0, 0
	for j := 1; j < len(pts); j++ {
		x0, y0 := v.at(pts[j-1][0], pts[j-1][1])
		x1, y1 := v.at(pts[j][0], pts[j][1])
		u := float64(j) / float64(len(pts))
		c := root
		switch {
		case u > .66:
			c = tip
		case u > .33:
			c = root.mix(tip, .5)
		}
		lineTo(x0, y0, x1, y1, func(X, Y, _ int) {
			if X == lx && Y == ly || hidden != nil && hidden(X, Y) {
				return
			}
			lx, ly = X, Y
			k++
			if u > .8 && k%2 == 0 {
				return
			}
			f.dot(X, Y, c)
		})
	}
}

func (f *flatArt) jelly(s *abyssBio, v abyssView, i int, alarm flatLamp) {
	p := s.j[i].abyssPose
	b := abyssBellOf(i, p.c)
	// (whole pixels, so the body never shimmers as it drifts)
	l := s.local(v, p)
	body, inner, line := hexc(0xa9c8ee), hexc(0x4d6c9c), hexc(0xe4f0ff)
	root, tip := hexc(0x7fa2d0), hexc(0x33476a)
	switch i {
	case abyssHydro:
		body, inner, line = hexc(0x7f9cc4), hexc(0x3a5276), hexc(0xa6bfe0)
		root, tip = hexc(0x55709a), hexc(0x2a3a56)
	case abyssAtolla:
		body, inner, line = hexc(0xd6394a), hexc(0x6e1f34), hexc(0xff8a7a)
		root, tip = hexc(0xa03348), hexc(0x4a2034)
	}
	inside := func(x, y int) bool { return b.inside(l, x, y) }
	tentacles := func(n int, length, fan float64, front bool) {
		const seg = .028
		for t := 0; t < n; t++ {
			a := 2 * math.Pi * (float64(t) + .5) / float64(n)
			if (math.Sin(a) > 0) != front {
				continue
			}
			lt := length * (.5 + .6*hash01(t, uint32(7300+i)))
			x, y := l.at(b.rm*math.Cos(a), -b.md*math.Sin(a))
			pts := s.strand(i, (x-v.cx)/v.k, (y-v.cy)/v.k, int(lt/seg), seg, fan*math.Cos(a), .18+.16*hash01(t, uint32(7320+i)), hash01(t, uint32(7310+i)))
			if front {
				f.strandLine(v, pts, root, tip, nil)
			} else {
				f.strandLine(v, pts, root.mul(.6), tip.mul(.8), inside)
			}
		}
	}
	switch i {
	case abyssMedusa:
		tentacles(9, 1, .4, false)
		f.oralArms(s, v, l, b)
	case abyssHydro:
		tentacles(8, .36, .3, false)
	}
	// The bell: a cushion of clear jelly over a dark hollow, seen a little from below.
	R := (b.rc + b.hc + b.md) * v.k
	f.blob(int(l.ox-R)-2, int(l.oy-R)-2, int(l.ox+R)+2, int(l.oy+R)+2, math.Min(b.rc, b.hc)*v.k*.8, 0,
		func(x, y float64) bool { return inside(int(math.Floor(x)), int(math.Floor(y))) },
		func(x, y int) frgb {
			u, w := l.from(x, y)
			fr := u / b.rm
			if w < b.md*math.Sqrt(math.Max(0, 1-fr*fr))*.8 { // the hollow under it
				if e := (u/b.rm)*(u/b.rm) + (w/b.md)*(w/b.md); e < .72 {
					return inner
				}
			}
			switch i {
			case abyssMedusa: // the four rings of its horseshoe gonads show through
				gu, gw := math.Abs(u)-b.rc*.32, w-b.hc*.52
				if g := (gu*gu)/(b.rc*b.rc*.05) + gw*gw/(b.hc*b.hc*.07); g < 1 && g > .3 {
					return hexc(0xe0a8ff)
				}
			case abyssAtolla: // its deep groove, and a dark stomach
				if math.Abs(w-b.hc*.36) < .012 {
					return hexc(0x8a2438)
				}
				if u*u/(b.rc*b.rc*.08)+(w-b.hc*.7)*(w-b.hc*.7)/(b.hc*b.hc*.05) < 1 {
					return hexc(0x9a2036)
				}
			}
			if g := math.Remainder(u/b.rc*4.5, 1); math.Abs(g) < .1 { // its canals
				return body.mul(.84)
			}
			return body
		}, line)
	x, y := l.at(0, b.hc*.35)
	glow := 1.9
	if i == abyssHydro {
		glow = 1.2
	}
	// Lit from inside, and by a faint blue from the water above; the Atolla's alarm lights all.
	f.light(flatLamp{x: x, y: y, z: R * .9, power: glow, reach: R * .9, tone: &toneDeep},
		flatLamp{x: -.4, y: -.8, z: .45, power: .95, tone: &toneDeep, far: true}, alarm)
	switch i {
	case abyssMedusa:
		tentacles(9, 1, .4, true)
	case abyssHydro:
		tentacles(8, .36, .3, true)
	case abyssAtolla:
		f.atollaArms(s, v, l, b, root, tip, alarm.power)
	}
	// The margin: a scalloped rim of light.
	for t := 0; t < 64; t++ {
		a := math.Pi * float64(t) / 64
		x, y := l.at(b.rm*math.Cos(a), -b.md*math.Sin(a))
		c := line
		if t%4 == 0 {
			c = line.mul(.7)
		}
		f.dot(iround(x), iround(y), c)
	}
}

// oralArms are the medusa's four frilled arms: ribbons that ruffle as they trail.
func (f *flatArt) oralArms(s *abyssBio, v abyssView, l abyssLocal, b abyssBell) {
	const seg = .012
	t := float64(s.now)
	for _, a := range [...]int{0, 3, 1, 2} {
		side := float64(a) - 1.5
		x, y := l.at(side*.22*b.rm, -b.md*.5)
		length := .4 + .18*hash01(a, 7320)
		pts := s.strand(abyssMedusa, (x-v.cx)/v.k, (y-v.cy)/v.k, int(length/seg), seg, .3*side/1.5, .5, .3+.23*float64(a))
		light, dark := hexc(0x7f86b8), hexc(0x4a5080)
		if a == 1 || a == 2 {
			light, dark = hexc(0xe6d2f4), hexc(0x9c8cc4)
		}
		for j := 1; j < len(pts); j++ {
			u := float64(j) / float64(len(pts)-1)
			ruf := math.Sin(u*length*70 + t*.05 + float64(a)*2)
			hw := (1.7 + 1.1*ruf) * (1 - .7*u) * v.k / 80
			sx, sy := v.at(pts[j][0], pts[j][1])
			for q := -hw; q <= hw; q++ {
				c := light
				if q > 0 || ruf < -.3 {
					c = dark
				}
				f.dot(iround(sx+q), iround(sy), c)
			}
		}
	}
}

// atollaArms are its ring of tentacles, held up and out, and the one long one it trails.
func (f *flatArt) atollaArms(s *abyssBio, v abyssView, l abyssLocal, b abyssBell, root, tip frgb, alarm float64) {
	const n = 16
	for t := 0; t < n; t++ {
		a := 2 * math.Pi * (float64(t) + .25) / n
		ca, sa := math.Cos(a), math.Sin(a)
		if sa < -.2 {
			continue
		}
		side := math.Abs(ca)
		length := b.rc * (.5 + .3*hash01(t, 7330)) * (.55 + .45*side)
		for d := 0.0; d <= length; d += .006 {
			ph := -.25 + 1.6*d/length
			x, y := l.at(b.rm*ca+ca*math.Cos(ph)*d, -b.md*sa+math.Sin(ph)*d-.24*sa*math.Cos(ph)*d)
			c := root
			if d > length*.6 {
				c = tip
			}
			if alarm > .6 {
				c = c.mix(hexc(0x3da0e8), .45)
			}
			f.dot(iround(x), iround(y), c)
		}
	}
	a := .5*math.Pi + .5
	x, y := l.at(b.rm*math.Cos(a), -b.md*math.Sin(a))
	f.strandLine(v, s.strand(abyssAtolla, (x-v.cx)/v.k, (y-v.cy)/v.k, 34, .03, -.25, .55, .71), root, tip, nil)
}
