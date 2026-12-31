package pixel

import "math"

// The weather scenes in half-blocks: rain, snow, fireflies and the northern lights. Each has
// something for its light to fall on beside the prose (a street lamp and a wet street, a stone
// lantern in the snow, a meadow, mountains over a lake), and the weather itself falls behind
// the whole chat, as it always has.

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
// rain: a street lamp in the rain, a cat keeping dry under an umbrella somebody left.

var (
	lampHead = newSprite(
		"......k......",
		".....kkk.....",
		"...kkkkkkk...",
		"..kkkkkkkkk..",
		".kkkkkkkkkkk.",
		"..kyyyyyyyk..",
		"..kyYYYYYyk..",
		"..kyYYYYYyk..",
		"...yYYYYYy...",
		"...kyYYYyk...",
		"...kkyyykk...",
		".....kkk.....",
		"......k......",
	)
	lampPal     = newPal("yY", 'k', 0x5a6478, 'y', 0xffc766, 'Y', 0xfff0bd)
	umbrellaPal = newPal("", 'r', 0xd8484e, 'R', 0xf07a70, 'd', 0xa83244, 'k', 0x6a7080)
	umbrella    = newSprite(
		"...............kk...............",
		"............rrrRRrrr............",
		".........rrrrRRRrrrrddd.........",
		".......rrrrrRRRRrrrrrdddd.......",
		".....rrrrrrRRRRrrrrrrrddddd.....",
		"....rrrrrrrRRRRrrrrrrrrddddd....",
		"...rrrrrrrRRRRRrrrrrrrrdddddd...",
		"..rrrrrrrrRRRRRrrrrrrrrrdddddd..",
		".rrrrrrrrrRRRRRrrrrrrrrrddddddd.",
		".rrrrrrrrrRRRRRrrrrrrrrrddddddd.",
		"rr..rrrr..RRRRR..rrrrrr..ddd..dd",
		"......r.....RR.....rr.....d.....",
	)
)

func drawFlatRain(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	s := clampF(math.Min(f.h()/168, f.w()/150), .4, 1)
	street := math.Round(f.bot - 26*s)
	lx := math.Round(f.lo + f.w()*(.6+.07*st.vary(flatWeatherSalt+1, 0)))
	base := street + 6*s
	ly := base - 98*s
	ux, uy := lx-34*s, base+4*s // the umbrella's middle, on the ground
	age, flash := st.eventAge(), 0.0
	if st.event > 0 && age < 7 {
		flash = [7]float64{1, .9, .25, .8, .6, .3, .15}[age]
	}
	flick := 1 - .1*math.Floor(2*flatNoise(f.secs*5, st.mix(flatWeatherSalt+2)))
	lamp := flatLamp{x: lx, y: ly + 4, z: 14, power: 2.4 * flick, reach: 62 * s, tone: &toneLantern}
	bolt := flatLamp{x: lx + 40, y: f.top, z: 60, power: 3 * flash, reach: 400, tone: &toneMoon}

	// The wet street: flat bands, the lamp's light lying on it in broken strips.
	wet := [5]frgb{hexc(0x1d222c), hexc(0x252b38), hexc(0x3a3a40), hexc(0x6a5638), hexc(0xb48a4a)}
	salt := st.mix(flatWeatherSalt + 3)
	tick := f.secs * 4
	for y := int(street); y < int(f.bot); y++ {
		v := float64(y) - street
		for x := int(f.lo); x < int(f.hi); x++ {
			dx := (float64(x) - lx) / (70 * s)
			dy := (float64(y) - base) / (26 * s)
			l := 2.6 * flick * (1 - dx*dx - dy*dy)
			// its reflection: a column of strips under the lamp, trembling
			row, strip := int(v)/2, false
			if w := (5 + 5*fireHash(row, int(tick+3*fireHash(row, 1, salt)), salt)) * s; math.Abs(float64(x)-lx+2*math.Sin(tick*.6+float64(row))) < w && y > int(base) && row%2 == 0 {
				l, strip = l+1.6, true
			}
			if flash > 0 {
				l = math.Max(l, 1.4*flash)
			}
			c := wet[int(clampF(l, 0, 4))]
			if flash > .5 {
				c = c.mix(hexc(0x9fb4e0), .3*flash)
			}
			switch {
			case y == int(street) && l <= 1.6:
				if chrNoise(float64(x)*.05, salt) > .4 { // the kerb, in a few broken strokes
					if f.c.dots != nil {
						f.mote(float64(x), float64(y), wet[1].mul(1.7))
					} else {
						f.dot(x, y, wet[1].mul(1.5))
					}
				}
			case f.c.dots != nil && !opt.LightTheme: // (its light is laid on below)
				if strip && l > 1.8 || flash > .5 && bayer(x, y) < .3 {
					f.dot(x, y, c)
				}
			case l > 1.6 && (!opt.LightTheme || l > 3):
				f.dot(x, y, c)
			}
		}
	}
	if f.c.dots != nil && !opt.LightTheme {
		f.spill(lx-64*s, street, lx+64*s, f.bot, func(x, y float64) float64 {
			u, v := (x-lx)/(56*s), (y-base)/(19*s)
			return .55 * flick * (1 - math.Sqrt(u*u+v*v))
		})
	}
	// The post, its foot and its lantern.
	for y := int(ly); y < int(base); y++ {
		hw := 1.0
		if float64(y) > base-8*s {
			hw = 2
		}
		for x := lx - hw; x <= lx+hw; x++ {
			f.face(int(x), y, hexc(0x5a6478), (x-lx)*.8, -.4, 2)
		}
	}
	f.oval(lx, base, 5*s+1, 2.4*s, 3, 2, hexc(0x5a6478), hexc(0x2c3340))
	f.sprite(&lampHead, lampPal, lx, ly+4*s, math.Max(s, .6), 3, 4, 0, false)
	// The cat under its umbrella.
	size := math.Max(s*.95, .55)
	cat := &catSitting
	pal := catGinger
	if st.chance(flatWeatherSalt+4, 0, .4) {
		pal = catDark
	}
	lineTo(ux+3*s, uy-1, ux+3*s, uy-26*size, func(x, y, i int) { f.face(x, y, hexc(0x8a90a0), .3, 0, 1) })
	f.sprite(cat, pal, ux-4*s, uy, size, 5, 3, 0, true)
	f.sprite(&umbrella, umbrellaPal, ux+1*s, uy-18*size, size, 7, 6, 0, false)
	f.rim = 0
	f.light(lamp, bolt)

	// The rain: it falls behind the whole chat, and shows warm where the lamp lights it.
	w := float64(f.c.w) * 2
	top := f.top * 2
	cold := [3]frgb{hexc(0x33405a), hexc(0x4d6285), hexc(0x86a2cc)}
	warm := [3]frgb{hexc(0x8a7450), hexc(0xd2aa66), hexc(0xffe3a6)}
	splash := func(x, y float64, age float64, c frgb) {
		switch {
		case age < 1.6:
			f.mote(x-1, y-1, c)
			f.mote(x+1, y-1, c)
		case age < 3.6:
			f.mote(x-2, y-2, c.mul(.8))
			f.mote(x+2, y-2, c.mul(.8))
			f.mote(x, y, c.mul(.7))
		default:
			f.mote(x-2, y, c.mul(.55))
			f.mote(x+2, y, c.mul(.55))
		}
	}
	n := int(math.Min(760, w*(f.bot*2-top)/86))
	fast := st // (it falls as fast in finer pixels)
	fast.drift *= f.speed()
	fast.pos *= f.speed()
	span := (f.bot-f.top)*2 + 18
	for i := 0; i < n; i++ {
		x, y, lean, z := rainDrop(i, fast, w, top, span)
		if !rainShows(i, fast, x, y) {
			continue
		}
		x, y = x*.5, y*.5
		// Each drop lands somewhere of its own on the street, or on the umbrella.
		land := street + 1 + (f.bot-street-2)*hash01(i, salt+9)
		if f.side && x < f.lo {
			land = f.bot + 9
		}
		if d := math.Abs(x-ux) / (16 * size); d < 1 {
			land = uy - (30-11*(1-math.Sqrt(1-d*d)))*size
		}
		tone, k := &cold, 0
		if z > .36 {
			k = 1
		}
		if z > .74 {
			k = 2
		}
		dx, dy := (x-lx)/(54*s), (y-ly)/(100*s)
		if dy > 0 && math.Abs(dx) < .25+.75*dy && dy < 1.05 || dx*dx+dy*dy < .05 {
			tone = &warm
		}
		if flash > .5 {
			k = 2
		}
		if y >= land {
			if y-land < 4 && k > 0 {
				splash(x-(y-land)*lean, land, y-land, tone[k])
			}
			continue
		}
		l := 1 + 1.4*z + st.vel*1.2*(.65+.72*z)
		f.streak(x-l*lean, y-l, x, y, tone[k])
	}
	if flash > 0 {
		f.bolt(st, lx+30*s, street, flash)
	}
}

// bolt is Enter's lightning, from the top of the sky to the ground.
func (f *flatArt) bolt(st ambientState, x, ground, flash float64) {
	seed, k := int(st.eventPos), uint32(flatWeatherSalt+20)
	x = clampF(x+f.w()*.5*(hash01(seed, st.mix(k))-.6), f.lo+24, f.hi-10)
	y := f.top
	white, blue := hexc(0xf4f7ff), hexc(0x8fa8ee)
	if flash < .5 {
		white, blue = hexc(0x9aaee0), hexc(0x4d5f94)
	}
	for i := 0; y < ground && i < 60; i++ {
		nx := clampF(x+(hash01(seed+i, st.mix(k+1))-.5)*16, f.lo+18, f.hi-4)
		ny := math.Min(ground, y+4+7*hash01(seed+i, st.mix(k+2)))
		lineTo(x, y, nx, ny, func(X, Y, j int) {
			f.dot(X-1, Y, blue)
			f.dot(X+1, Y, blue)
		})
		lineTo(x, y, nx, ny, func(X, Y, j int) { f.dot(X, Y, white) })
		if hash01(seed+i, st.mix(k+3)) < .28 {
			bx := nx + (hash01(seed+i, st.mix(k+4))-.5)*34
			lineTo(nx, ny, bx, ny+9, func(X, Y, j int) { f.dot(X, Y, blue) })
		}
		x, y = nx, ny
	}
}

// ---------------------------------------------------------------------------------------
// snow: a stone lantern with a candle in it, slowly being snowed in.

var snowFlat = hexc(0xc9d6f2)

// stoneLantern is a Japanese garden lantern standing on (x, y), its parts simple flat shapes:
// foot, post, platform, the fire box with its paper windows, and a wide roof with curled eaves.
func (f *flatArt) stoneLantern(x, y, s, snow float64) (fire float64) {
	stone, dark := hexc(0x99a0b0), hexc(0x4a5060)
	if f.c.dots != nil { // (small, a dark outline round every piece only muddles it)
		dark = hexc(0x7d8496)
	}
	slab := func(top, bot, w0, w1, z float64) { // a turned piece: w0 half-wide at its top, w1 at its foot
		f.blob(int(x-math.Max(w0, w1)*s)-1, int(y-top*s)-1, int(x+math.Max(w0, w1)*s)+1, int(y-bot*s)+1, 4*s, z,
			func(X, Y float64) bool {
				v := (y - Y) / s
				if v < bot || v > top {
					return false
				}
				return math.Abs(X-x) < (w1+(w0-w1)*(v-bot)/(top-bot))*s
			}, func(X, Y int) frgb {
				if fireHash(X/3, Y/2, 0x57A0E) < .16 {
					return stone.mul(.84)
				}
				return stone
			}, dark)
	}
	slab(6, 0, 11, 15, 6)
	slab(10, 5, 8, 10, 6)
	slab(28, 9, 5, 5.5, 5)
	slab(20, 17, 6.5, 6.5, 6)
	slab(33, 27, 15, 9, 7)
	slab(49, 32, 10, 10, 6)
	fire = y - 40.5*s
	for Y := iround(y - 46*s); Y <= iround(y-35*s); Y++ { // the windows glow
		for X := iround(x - 7.5*s); X <= iround(x+7.5*s); X++ {
			dx := (float64(X) + .5 - x) / s
			if math.Abs(dx) < .8 {
				continue
			}
			c := hexc(0xffb84d)
			if d := math.Hypot(dx, (float64(Y)+.5-fire-1.5*s)/s); d < 4.6 {
				c = hexc(0xffeeb0)
			} else if d < 6.6 {
				c = hexc(0xffd277)
			}
			f.set(X, Y, litPx{c: c, emit: true})
		}
	}
	// The roof, a curve from its peak out to eaves that turn up, and the snow lying on it.
	roof := func(dx float64) float64 {
		u := math.Abs(dx) / (22 * s)
		return y - (66-17.5*math.Pow(u, .7)+3.5*math.Pow(u, 6))*s
	}
	for X := int(x - 22*s); X <= int(x+22*s); X++ {
		dx := float64(X) + .5 - x
		if math.Abs(dx) > 22*s {
			continue
		}
		u := dx / (22 * s)
		r := roof(dx)
		eave := iround(math.Min(y-47.5*s, r+(7+6*(1-u*u))*s))
		deep := (2 + snow) * s * (1 - .75*u*u*u*u)
		if f.c.dots != nil {
			// The candle is under the roof: it warms the edge of the eaves, and the moon has the
			// snow on top.
			for Y := iround(r); Y <= eave; Y++ {
				c := hexc(0x4d5468)
				if Y > eave-2 && math.Abs(u) < .75 {
					c = hexc(0xa9794a)
				}
				f.set(X, Y, litPx{c: c, emit: true})
			}
			c := hexc(0xb4c2e2)
			if u < -.1 {
				c = hexc(0xe6edfb)
			} else if u > .5 {
				c = hexc(0x8696bc)
			}
			for Y := iround(r - deep); Y <= iround(r+1.2*s); Y++ {
				f.set(X, Y, litPx{c: c, emit: true})
			}
			continue
		}
		for Y := iround(r); Y <= eave; Y++ {
			f.face(X, Y, stone, u*1.1, -.5+(float64(Y)-r)*.16/s, 8)
		}
		for Y := iround(r - deep); Y <= iround(r+1.2*s); Y++ {
			f.face(X, Y, snowFlat, u*1.1, -.9, 10)
		}
	}
	f.oval(x, y-68*s, 4*s, 4.5*s, 4*s, 9, stone, dark)
	f.oval(x, y-71*s-snow*.4*s, 3.6*s, 2.2*s+snow*.3*s, 3, 10, snowFlat, noLine)
	return fire
}

func drawFlatSnow(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	s := clampF(math.Min(f.h()/160, f.w()/140), .45, 1)
	depth := math.Min(7, st.drift*.01+st.pos*.004)
	e := st.energy()
	lx := math.Round(f.lo + f.w()*(.6+.08*st.vary(flatWeatherSalt+30, 0)))
	salt := st.mix(flatWeatherSalt + 31)
	hill := func(x float64) float64 {
		return f.bot - 19*s - depth*.8 - 15*s*(flatNoise(x*.017/s, salt)-.5) - 3*s*flatNoise(x*.06/s, salt+1)
	}
	foot := hill(lx) + 5*s
	flick := .88 + .2*flatNoise(f.secs*3.5, salt+2)
	gust, dir := 0.0, 1.0
	if st.chance(969, 0, .5) {
		dir = -1
	}
	if st.event > 0 {
		gust = math.Sin(st.eventPhase() * math.Pi)
		flick *= 1 - .45*gust
		if st.chance(flatWeatherSalt+32, st.eventKey(), .5) {
			dir = -dir
		}
	}
	lampY := foot - 38*s
	lamp := flatLamp{x: lx, y: lampY, z: 16, power: 2.5 * flick, reach: 44 * s, tone: &toneLantern}
	moon := flatLamp{x: -.6, y: -.7, z: .4, power: .45, tone: &toneMoon, far: true}

	// The drifts: cushions of snow, their tops to the sky, lit by the lantern where it reaches.
	for x := int(f.lo); x < int(f.hi); x++ {
		fx := float64(x)
		h := hill(fx)
		slope := (hill(fx+2) - hill(fx-2)) / 4
		for y := int(h); y < int(f.bot) && !opt.LightTheme && f.c.dots == nil; y++ {
			d := float64(y) - h
			// The lantern's pool of light, round, its edge broken; past it the snow is dark.
			px, py := (fx-lx)/(42*s), (float64(y)-foot)/(15*s)
			if r := px*px + py*py; r > 1 || r > .72 && (1-r)/.28 < bayer(x, y) {
				continue
			}
			ny := -1.2 + .12*d
			if d > 6 { // rolling down towards us, in soft waves
				w := flatNoise(fx*.035+float64(y)*.09, salt+3) - .5
				ny, slope = -.3+1.3*w, slope*.6
			}
			f.face(x, y, snowFlat, slope*2.2, ny, -4+d*.6)
		}
	}
	f.light(lamp, moon)
	if f.c.dots != nil && !opt.LightTheme {
		f.spill(lx-60*s, foot-8*s, lx+60*s, f.bot, func(x, y float64) float64 {
			if y < hill(x) {
				return 0
			}
			u, v := (x-lx)/(52*s), (y-foot)/(17*s)
			return flick * .7 * (1 - math.Sqrt(u*u+v*v))
		})
	}
	for x := int(f.lo); x < int(f.hi); x++ { // and just the line of them against the night
		if (opt.LightTheme || math.Abs(float64(x)-lx) > 40*s) && bayer(x, int(hill(float64(x)))) < .8 {
			if f.c.dots != nil {
				f.mote(float64(x), hill(float64(x)), hexc(0x6f7c96))
			} else {
				f.dot(x, int(hill(float64(x))), hexc(0x6f7c96))
			}
		}
	}
	f.stoneLantern(lx, foot, s, depth*.5)
	for x := int(lx - 22*s); x < int(lx+22*s); x++ { // the snow banked against its foot
		u := (float64(x) + .5 - lx) / (22 * s)
		for y := foot - 5*s*(1-u*u)*(.6+.4*flatNoise(float64(x)*.2, salt+5)); y < foot+3*s; y++ {
			if f.c.dots != nil {
				c := hexc(0xf3e2c4)
				if math.Abs(u) > .55 {
					c = hexc(0xb9bccb)
				}
				f.set(x, int(y), litPx{c: c, emit: true})
				continue
			}
			f.face(x, int(y), snowFlat, u, -1.1, 12)
		}
	}
	f.light(lamp, moon)

	// The snow, behind the whole chat: near flakes big and quick, far ones small and slow.
	fall := (st.drift*12 + st.pos*1.1) * .5 * f.speed()
	wind := dir * (10*math.Sin(math.Mod(st.drift*.18, 2*math.Pi)) + 5*math.Sin(math.Mod(st.drift*.41+1, 2*math.Pi)) + st.pos*.5)
	w := float64(f.c.w)
	n := int(math.Min(620, w*f.h()/60))
	span := f.h() + 6
	far, mid, near := hexc(0x59637c), hexc(0x9aa6c0), hexc(0xeef3ff)
	for i := 0; i < n; i++ {
		z := hash01(i, salt+10)
		sp := .42 + .86*z
		sway := 2.4*math.Sin(fall*sp*(.1+.1*hash01(i, salt+11))+6.28*hash01(i, salt+12)) + 1.2*math.Sin(fall*sp*.31+6.28*hash01(i, salt+13))
		y := f.top - 3 + wrapModF(hash01(i, salt+14)*span+fall*sp, span)
		x := wrapModF(hash01(i, salt+15)*w+wind*(.45+.75*z)+sway*(1-.5*e), w)
		streak := 0.0
		if e > .45 {
			streak = dir * (e - .45) * 12 * (.4 + .6*z)
		}
		if gust > 0 { // a gust sweeps across, whirling the flakes up as it goes
			g := math.Exp(-math.Pow((x-lx-dir*f.w()*(1.5*st.eventPhase()-.75))/(f.w()*.28), 2)) * gust
			x = wrapModF(x+dir*g*(10+12*z), w)
			y -= g * 9 * math.Sin(x*.06+st.eventPhase()*5)
			streak += dir * g * (3 + 5*z)
		}
		if y < f.top {
			continue
		}
		if !f.side || x > f.lo+flatFade {
			if y > hill(x)+3*z {
				continue
			}
		}
		c := far
		switch {
		case z > .82:
			c = near
		case z > .46:
			c = mid
		}
		// Near the lantern the flakes catch its light.
		if d := math.Hypot(x-lx, y-lampY) / (40 * s); d < 1 && flick > .5 {
			c = c.mix(hexc(0xffc766), .75)
			if d < .55 {
				c = hexc(0xffe2a0)
			}
		}
		if math.Abs(streak) > 1 {
			f.streak(x-streak, y-.6, x, y, c.mul(.7))
		}
		f.mote(x, y, c)
		if z > .82 {
			f.mote(x+1, y, c)
			if z > .9 {
				f.mote(x, y+1, c)
				f.mote(x+1, y+1, c.mul(.8))
			}
		}
	}
}

// ---------------------------------------------------------------------------------------
// fireflies: a meadow at night. Each firefly that lights up lights the grass round it.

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

// ---------------------------------------------------------------------------------------
// aurora: curtains of light over snowy mountains, and all of it again in the lake.

var auroraRamps = [4][4]frgb{
	{hexc(0x1b4434), hexc(0x237a50), hexc(0x43c878), hexc(0xb4ffbe)}, // green, low down
	{hexc(0x183a40), hexc(0x1f6266), hexc(0x35a39a), hexc(0x8cecd0)}, // teal
	{hexc(0x2a2748), hexc(0x443a78), hexc(0x7058b4), hexc(0xb49af0)}, // violet, high up
	{hexc(0x4a2440), hexc(0x8a3a68), hexc(0xe0689a), hexc(0xffc0d4)}, // a substorm's pink edge
}

func drawFlatAurora(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	// It moves slowly: ten steps a second is as smooth, and lets the picture hold still between.
	tau := math.Floor((st.drift*2.5+st.pos*.7)*20) / 20
	e := st.energy()
	flare := math.Sin(st.eventPhase() * math.Pi)
	lift := .62 + .3*e + .3*flare
	H, W := f.h(), f.w()
	shore := math.Round(f.top + H*.77)
	salt := st.mix(flatWeatherSalt + 70)
	stormX, stormW := f.cx(), W
	if st.seed != 0 && st.event > 0 {
		stormX = clampF(f.cx()+.35*W*st.vary(961, st.eventKey()), f.lo, f.hi)
		stormW = W * .3
	}
	// column is the light in one column of curtain k: how bright (0..1), its foot and its top.
	column := func(x float64, k int) (b, foot, high, pink float64) {
		fx := (x-f.lo)*200/math.Max(W, 120) + float64(k)*137
		t := tau * (.8 + .4*float64(k))
		fold := func(u float64) float64 {
			return .55*math.Sin(u*.028+t*.03) + .9*(flatNoise(u*.022+t*.012, salt+uint32(k))-.5) + .16*math.Sin(u*.085-t*.05)
		}
		y := fold(fx)
		// Where the curtain folds back on itself we look along it, and it shines brightest.
		edge := math.Abs(fold(fx+1.5)-fold(fx-1.5)) * 9
		ray := flatNoise(fx*.42+t*.02, salt+9)*.5 + flatNoise(fx*.13-t*.07, salt+10)*.5
		b = lift * (.38 + .5*math.Min(1, edge) + .55*(ray-.4))
		if flare > 0 {
			d := (x - stormX) / stormW
			spot := math.Exp(-d * d)
			b += .35 * flare * spot
			if flare > .3 && spot > .4 {
				pink = 1
			}
		}
		foot = f.top + H*(.44+.07*float64(k)) + y*H*.13
		high = H * (.2 + .3*flatNoise(fx*.05-t*.015, salt+11+uint32(k)) + .1*ray) * (.9 + .25*lift)
		return b, foot, high, pink
	}
	// at is the light at height u up a column (0 its foot, 1 its top): which colour, how bright.
	paint := func(b, u, pink float64) (hue, lv int) {
		v := b * math.Pow(clampF(1-u, 0, 1), .75)
		if u < .05 && b > .4 {
			v *= 1.4
		}
		switch {
		case u < .09 && pink > 0:
			hue = 3
		case u < .48:
			hue = 0
		case u < .74:
			hue = 1
		default:
			hue = 2
		}
		switch {
		case v < .13:
			return hue, -1
		case v < .3:
			return hue, 0
		case v < .5:
			return hue, 1
		case v < .82:
			return hue, 2
		}
		return hue, 3
	}
	// Stars first, then the curtains, the far one dimmer.
	for i := 0; i < int(W*H/420); i++ {
		c := hexc(0x5c6580)
		if hash01(i, salt+20) > .8 {
			c = hexc(0xc4cde4)
		}
		f.dot(int(f.lo+hash01(i, salt+21)*W), int(f.top+hash01(i, salt+22)*(shore-f.top)*.9), c)
	}
	ridge := func(x float64, k int) float64 { // the mountains' outline: far range 0, near range 1
		u := (x-f.lo)/math.Max(W, 120)*6 + float64(k)*31
		p := 1 - math.Abs(2*(flatNoise(u*.9, salt+30+uint32(k)))-1)
		q := 1 - math.Abs(2*(flatNoise(u*2.7, salt+32+uint32(k)))-1)
		return shore - H*(.05+(.17-.05*float64(k))*p*p+.05*q-.03*float64(k))
	}
	step := 2 // rays are two pixels wide: broad strokes, and long runs of one colour
	for x := int(f.lo); x < int(f.hi); x += step {
		X := float64(x) + float64(step)/2
		glow := 0.0
		for k := 0; k < 2; k++ {
			b, foot, high, pink := column(X, k)
			if k == 0 {
				b *= .62
			}
			glow += math.Max(0, b)
			for y := int(math.Max(f.top, foot-high)); y <= int(foot); y++ {
				u := (foot - float64(y)) / high
				hue, lv := paint(b, u, pink)
				if k == 0 { // the far curtain: too faint to see but in a storm
					if flare < .3 {
						continue
					}
					hue, lv = 2, min(lv, 1)
					if u < .12 && bayer(x/step, y) > u/.12 {
						continue
					}
				}
				if lv < 0 {
					continue
				}
				for i := 0; i < step; i++ {
					f.dot(x+i, y, auroraRamps[hue][lv].mul([4]float64{.62, .72, .85, 1}[lv]))
					// ...and the lake: the same light upside down, dimmer, broken by the water.
					if v := shore + (shore-float64(y))*.42; lv > 0 && v > shore+1 && v < f.bot && int(v)%3 != 0 {
						f.dot(x+i+iround(1.3*math.Sin(v*.9+f.secs*.7)), int(v), auroraRamps[hue][max(0, lv-1)].mul(.62))
					}
				}
			}
		}
		// The mountains, flat facets: the face towards the light bright, the other in shade.
		for k := 0; k < 2; k++ {
			for i := 0; i < step; i++ {
				xx := float64(x + i)
				top := ridge(xx, k)
				lean := ridge(xx+2, k) - ridge(xx-2, k)
				bright := glow*.5 + .12
				for y := int(top); y < int(shore); y++ {
					d := float64(y) - top
					snow := d < H*(.05+.03*flatNoise(xx*.35, salt+40)) // snow on the tops, rock below
					face := lean + 1.6*math.Sin(xx*.5+d*.35)*.6
					v := bright * (.75 - .3*clampF(face, -1, 1))
					var c frgb
					if snow {
						c = stepOf([]frgb{hexc(0x3a4860), hexc(0x587a80), hexc(0x86bfa6), hexc(0xd0ffe0)}, v, x+i, y)
					} else {
						c = stepOf([]frgb{hexc(0x1d2532), hexc(0x24333c), hexc(0x2f4b48)}, v, x+i, y)
					}
					switch {
					case snow && v*4 > 1.6 || y == int(top):
						f.dot(x+i, y, c)
					default:
						f.dark(x+i, y)
					}
				}
			}
		}
	}
	// The far shore's line, and a few glints on the water.
	for x := int(f.lo); x < int(f.hi); x++ {
		f.dot(x, int(shore), hexc(0x5f7f86))
	}
}
