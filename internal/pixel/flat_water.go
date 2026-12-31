package pixel

import "math"

// The shore in half-blocks.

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

const flatWaterSalt = 0xF1A7C0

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
			var c frgb
			show := y == int(hz)
			if show {
				c = hexc(0x5d7a9a)
			}
			// The moon's path: short dashes, wider nearer us, that come and go.
			if d := math.Abs(float64(x) - mx); d < half {
				g := fireHash((x+y*5)/4, y, salt+4)
				tw := flatNoise(f.secs*1.3+g*40, salt+5)
				if (1-d/half)*.62+tw*.5 > .74 {
					c, show = hexc(0xdfe3da), true
					if d > half*.5 {
						c = hexc(0x90a5b8)
					}
				}
			}
			if show {
				f.dot(x, y, c)
			}
		}
	}
	// The sand: a few grains that catch the light.
	sand := [4]frgb{hexc(0x3a3d47), hexc(0x4d4a4c), hexc(0x676054), hexc(0x7d735f)}
	for y := int(ys); y < int(f.bot); y++ {
		for x := int(f.lo); x < int(f.hi); x++ {
			u := (float64(y)-ys)/(f.bot-ys) + .12*(flatNoise(float64(x)*.04, salt+6)-.5)
			c := sand[int(clampF(u*4.6+(bayer(x, y)-.5)*.5, 0, 3))]
			show := fireHash(x, y, salt+7) < .012+.02*u
			// The waves' glow falls on the wet sand too.
			if near := 1 - (float64(y)-ys)/(26*s); near > 0 && glow.on {
				if g := blue(float64(x), shoreSpill, .5*near); g > .07 && fireHash(x/2, y, salt+18) < .5*near {
					c, show = lit(c, g, x, y), true
				}
			}
			if show {
				f.dot(x, y, c)
			}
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
				f.dark(x, Y+1)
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
						if g*.7 > .07 && fireHash(x/3, y, uint32(n)+5) < .3 {
							f.dot(x, y, lit(hexc(0x2f4964), g*.7, x, y))
						} else if fireHash(x/5, y, uint32(n)) < .07 {
							f.dot(x, y, hexc(0x4b6a88))
						} else {
							f.dark(x, y)
						}
					case float64(y) <= edge: // its lace edge
						c := foam
						if sp > .5 {
							c = foamLow
						}
						if fireHash(x/2, n, salt+9) < .25*back+.08 {
							continue
						}
						f.dot(x, y, lit(c, g, x, y))
					}
				}
			}
		}
	}
	// A rowboat hauled up on the dry sand.
	bx := f.lo + f.w()*(.24+.05*st.vary(flatWaterSalt+21, 0))
	by := f.bot - 6*s
	f.sprite(&rowboat, rowboatPal, bx, by, math.Max(s, .5), 4, 4, 0, st.chance(flatWaterSalt+22, 0, .5))
	sea1 := flatLamp{x: glow.x0 * .5, y: ys - 6, z: 14, power: 2.4 * shoreGlowLevel(st), reach: 60 * s, tone: &toneSea}
	f.rim = .4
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
				if q > 1.5 && fireHash(x/2, int(q)+int(f.secs*5), salt+17) > .3 {
					f.dark(x, Y) // (mostly just its top shows)
					continue
				}
				f.dot(x, Y, lit(c, g, x, Y))
			}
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
			if q >= 1 && t > .12+.3*peak*bayer(x, int(q)) && (g < .07 || fireHash(x/2, int(q), salt+19) > .3) {
				f.dark(x, Y)
				continue
			}
			f.dot(x, Y, lit(c, g*(1-.6*t), x, Y))
		}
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
