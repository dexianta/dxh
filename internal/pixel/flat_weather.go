package pixel

import "math"

// The fireflies' meadow in half-blocks.

const flatWeatherSalt = 0xF1A700

// glowMap is light laid over the picture: each source brightens the pixels round it, and what
// stands there shows it in flat steps.
type glowMap struct {
	f *flatArt
	v []float32
}

func (f *flatArt) glows(buf *hdScratch) glowMap {
	n := f.c.bw * f.c.bh
	if cap(buf.glow) < n {
		buf.glow = make([]float32, n)
	}
	g := glowMap{f, buf.glow[:n]}
	clear(g.v)
	return g
}

func (g glowMap) add(cx, cy, r, power float64) {
	c := g.f.c
	x0, x1 := max(c.ox, int(cx-r)), min(c.ox+c.bw-1, int(cx+r))
	y0, y1 := max(c.oy, int(cy-r)), min(c.oy+c.bh-1, int(cy+r))
	for y := y0; y <= y1; y++ {
		dy := float64(y) + .5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + .5 - cx
			if d := (dx*dx + dy*dy) / (r * r); d < 1 {
				g.v[(y-c.oy)*c.bw+x-c.ox] += float32(power * (1 - d) * (1 - d))
			}
		}
	}
}

func (g glowMap) at(x, y int) float64 {
	c := g.f.c
	x, y = x-c.ox, y-c.oy
	if x < 0 || y < 0 || x >= c.bw || y >= c.bh {
		return 0
	}
	return float64(g.v[y*c.bw+x])
}

// stepOf picks a colour from a ramp for v of light (0..1), its edges broken by a little dither.
func stepOf(ramp []frgb, v float64, x, y int) frgb {
	return ramp[int(clampF(v*float64(len(ramp))+(bayer(x, y)-.5)*.35, 0, float64(len(ramp)-1)))]
}

// lineTo draws a pixel line with put.
func lineTo(x0, y0, x1, y1 float64, put func(x, y, i int)) {
	n := int(math.Max(math.Abs(x1-x0), math.Abs(y1-y0))) + 1
	for i := 0; i <= n; i++ {
		u := float64(i) / float64(n)
		put(iround(x0+(x1-x0)*u), iround(y0+(y1-y0)*u), i)
	}
}

// ---------------------------------------------------------------------------------------
// snow: a stone lantern with a candle in it, slowly being snowed in.

var snowFlat = hexc(0xc9d6f2)

func drawFlatFireflies(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	type fly struct{ x, y, glow, z float64 }
	var flies [220]fly
	n := 0
	firefliesEach(an, st, float64(f.c.w)*2, f.top*2, f.bot*2, func(x, y, glow, z float64) {
		if n < len(flies) {
			flies[n] = fly{x * .5, y * .5, glow, z}
			n++
		}
	})
	s := clampF(f.h()/168, .4, 1)
	g := f.glows(&mo.hdBuf)
	for _, b := range flies[:n] {
		if b.glow >= .15 {
			g.add(b.x, b.y, (11+11*b.z)*math.Max(s, .7), .8*b.glow)
		}
	}
	salt := st.mix(flatWeatherSalt + 50)
	sway := func(x float64) float64 {
		return 1.6*math.Sin(f.secs*.8+x*.045) + .9*math.Sin(f.secs*1.7+x*.11)
	}
	// Three rows of grass, the far one dim and short, the near one tall.
	rows := [3]struct {
		base, tall float64
		ramp       [5]frgb
	}{
		{f.bot - 34*s, 13 * s, [5]frgb{hexc(0x1b2526), hexc(0x24352c), hexc(0x3c5732), hexc(0x6f8a3c), hexc(0xb4c456)}},
		{f.bot - 18*s, 19 * s, [5]frgb{hexc(0x18241f), hexc(0x233c29), hexc(0x3f6a31), hexc(0x7da03e), hexc(0xd0da62)}},
		{f.bot - 3*s, 24 * s, [5]frgb{hexc(0x131c19), hexc(0x1d3222), hexc(0x35592b), hexc(0x6f9638), hexc(0xdce56e)}},
	}
	for r, row := range rows {
		rs := salt + uint32(r)*7
		ground := func(x float64) float64 { return row.base - 7*s*(flatNoise(x*.02, rs)-.5) }
		for x := int(f.lo); x < int(f.hi); x++ { // the ground between the blades
			for y := iround(ground(float64(x))) - 1; y < int(f.bot); y++ {
				if v := g.at(x, y) * .7; v > .3 {
					f.dot(x, y, stepOf(row.ramp[:4], v, x, y))
				} else {
					f.dark(x, y)
				}
			}
		}
		for i := 0; i < int(f.w()*.9); i++ {
			x := f.lo + f.w()*hash01(i, rs+1)
			tall := row.tall * (.35 + .65*hash01(i, rs+2)) * (.7 + .6*flatNoise(x*.03, rs+3))
			lean := (hash01(i, rs+4)-.5)*8*s + sway(x)*s
			y0 := ground(x)
			hue := 1.0
			if hash01(i, rs+5) < .3 {
				hue = .8
			}
			for h := 0.0; h < tall; h++ {
				u := h / tall
				X, Y := iround(x+lean*u*u), iround(y0-h)
				v := g.at(X, Y) + .1*u
				if v < .22 { // in the dark: only a blade here and there, faintly
					if i%4 == 0 && u > .3 {
						f.dot(X, Y, hexc(0x3a4a3c))
					}
					continue
				}
				f.dot(X, Y, stepOf(row.ramp[:], v, X, Y).mul(hue))
				if u < .45 && r > 0 {
					f.dot(X+1, Y, stepOf(row.ramp[:], v*.6, X, Y).mul(hue))
				}
			}
			// Here and there a seed head or a small white flower.
			X, Y := iround(x+lean), iround(y0-tall)
			switch k := hash01(i, rs+6); {
			case r > 0 && k < .05:
				c := stepOf([]frgb{hexc(0x33403f), hexc(0x66766a), hexc(0xb9c49a), hexc(0xf4f3c8)}, g.at(X, Y), X, Y)
				f.dot(X-1, Y, c)
				f.dot(X+1, Y, c)
				f.dot(X, Y-1, c)
				f.dot(X, Y+1, c)
				f.dot(X, Y, hexc(0xc9a14a).mul(.5+.5*math.Min(1, g.at(X, Y))))
			case r > 0 && k < .11:
				for j := 0; j < int(4*s)+1; j++ {
					f.dot(X, Y-j, stepOf([]frgb{hexc(0x2b2a22), hexc(0x4c4128), hexc(0x8a7038), hexc(0xd9b964)}, g.at(X, Y-j), X, Y))
				}
			}
		}
	}
	// The fireflies over it all, and behind the chat.
	halo, core := hexc(0x8a9a34), hexc(0xf8ff9e)
	for _, b := range flies[:n] {
		X, Y := iround(b.x), iround(b.y)
		if b.glow < .15 {
			f.sky(X, Y, hexc(0x3c4430))
			continue
		}
		c := core
		if b.glow < .45 {
			c = hexc(0xc9d95c)
		}
		ring := halo.mul(.45 + .55*b.glow)
		f.sky(X, Y, c)
		if b.glow > .35 {
			f.sky(X-1, Y, ring)
			f.sky(X+1, Y, ring)
			f.sky(X, Y-1, ring)
			f.sky(X, Y+1, ring)
		}
		if b.glow > .7 && b.z > .4 {
			f.sky(X+1, Y, c)
			f.sky(X, Y+1, c)
			f.sky(X+1, Y+1, c)
			for _, d := range [8][2]int{{-1, 0}, {-1, 1}, {2, 0}, {2, 1}, {0, -1}, {1, -1}, {0, 2}, {1, 2}} {
				f.sky(X+d[0], Y+d[1], ring)
			}
		}
	}
}
