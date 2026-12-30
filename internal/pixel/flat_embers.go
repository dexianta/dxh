package pixel

import "math"

// /pixel embers in half-blocks: a campfire as flat 2D pixel art, lit by its own fire. Logs,
// stones, grass and the visiting cat are flat sprites; the flames are flat cut-out shapes one
// inside the other; the fire is a flickering lamp among them. Small flames burn on the logs
// and out of the coals, so the wood is in the fire rather than in front of it.

// fireArt is the campfire's own drawing board: things are placed in units, k pixels each, with
// the fire's middle at (0, 0) on the ground, x to the right (mirrored in some showings), y down.
type fireArt struct {
	f           *flatArt
	st          ambientState
	k, ox, oy   float64
	m           float64 // 1, or -1 mirrored
	t           float64 // the fire's clock, in seconds
	power, wind float64
	lx, ly      float64 // the lamp, in units
	lp          float64
}

func (a *fireArt) X(u float64) int              { return int(math.Floor(a.ox + a.m*u*a.k)) }
func (a *fireArt) Y(v float64) int              { return int(math.Floor(a.oy + v*a.k)) }
func (a *fireArt) unit(x, y int) (u, v float64) { return a.un(float64(x)+.5, float64(y)+.5) }
func (a *fireArt) un(x, y float64) (u, v float64) {
	return (x - a.ox) / a.k * a.m, (y - a.oy) / a.k
}

// blob is flatArt.blob in units.
func (a *fireArt) blob(x0, y0, x1, y1, puff, z float64, in func(u, v float64) bool, col func(u, v float64) frgb, line frgb) {
	X0, X1 := a.X(x0), a.X(x1)
	if X0 > X1 {
		X0, X1 = X1, X0
	}
	a.f.blob(X0-1, a.Y(y0)-1, X1+1, a.Y(y1)+1, puff*a.k, z*a.k,
		func(x, y float64) bool { return in(a.un(x, y)) },
		func(x, y int) frgb { return col(a.unit(x, y)) }, line)
}

func (a *fireArt) light(z float64) {
	a.f.light(flatLamp{x: a.ox + a.m*a.lx*a.k, y: a.oy + a.ly*a.k, z: z * a.k, power: a.lp * 2.6, reach: 72 * a.k, tone: &toneFire})
}

var (
	fireBark     = [3]frgb{hexc(0x6b4430), hexc(0x7d5138), hexc(0x57372a)}
	fireBarkLine = hexc(0x33211d)
	fireEarth    = [5]frgb{hexc(0x241d1b), hexc(0x33261f), hexc(0x4a3324), hexc(0x6b452a), hexc(0x8f5a30)}
	// The flames' five flat colours, from the outside in, and how wide and tall each stands.
	fireCol  = [5]frgb{hexc(0xb8341f), hexc(0xe8621f), hexc(0xf99b2d), hexc(0xffcf55), hexc(0xfff2b4)}
	fireWide = [5]float64{1, .8, .6, .4, .2}
	fireTall = [5]float64{1, .84, .66, .47, .28}
)

const flatEmberSalt = 0xE3F1A0

func fireHash(i, j int, salt uint32) float64 { return hash01(i*73856093^j*19349663, salt) }

func drawFlatEmbers(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	a := &fireArt{f: f, st: st, t: fireClock(st), m: 1}
	if st.pick(flatEmberSalt, 0, 2) == 1 {
		a.m = -1
	}
	a.k = clampF(math.Min(f.w()/250, f.h()/196), .24, .74)
	a.ox = math.Round(f.cx() + f.w()*.04*st.vary(flatEmberSalt+1, 0))
	a.oy = math.Round(f.bot - 30*a.k - clampF(f.h()*.05, 0, 9))
	gu := emberGustOf(st)
	a.power = .72 + .4*st.typedEnergyEased() + .16*gu.g*gu.s
	a.wind = 1.1 * gu.g * gu.dir * gu.s * a.m
	t := a.t
	a.lp = a.power * (.92 + .16*(flatNoise(t*7, 1)-.5) + .1*(flatNoise(t*3.1, 2)-.5))
	a.lx, a.ly = a.wind*8+3*(flatNoise(t*4, 3)-.5), -26*a.power

	stones := a.stones()
	cat := a.findCat(an, opt.ForceCat)
	a.ground(stones, cat)
	a.grass()
	if cat != nil {
		a.cat(cat)
	}
	a.log(-34, -1, 36, -5, 6, -8, 1) // the back log
	a.light(24)
	a.flames()
	a.coals()
	logs := fireFront
	for i, g := range logs {
		a.log(g[0], g[1], g[2], g[3], 6.5, 6+4*float64(i), i+2)
	}
	a.burn()
	licks := a.licks()
	wood := a.woodAt()
	a.light(30)
	a.drawLicks(licks, wood)
	for i, s := range stones {
		a.stone(s, i+1)
	}
	a.light(30)
	a.sparks()
}

// fireFront are the two crossed logs in front, each from its sawn end to the fire's middle.
var fireFront = [2][4]float64{{-43, 3, 20, -15}, {44, 4, -14, -13}}

type fireStone struct{ x, y, rx, ry float64 }

func (a *fireArt) stones() [8]fireStone {
	s := [8]fireStone{{-59, 5, 8, 6}, {-43, 12, 8, 6}, {-26, 16, 8, 5.5}, {-9, 18, 8, 5.5}, {10, 18, 8, 5.5}, {28, 16, 8, 5.5}, {45, 12, 8, 6}, {60, 5, 8, 6}}
	for i := range s {
		s[i].x += 2 * a.st.vary(flatEmberSalt+2, i)
		s[i].rx += a.st.vary(flatEmberSalt+3, i)
		s[i].ry += .7 * a.st.vary(flatEmberSalt+4, i)
	}
	return s
}

// ground is the earth in flat steps of light, broken up by grit, with shadows thrown outwards.
func (a *fireArt) ground(stones [8]fireStone, cat *flatCat) {
	type shadow struct{ x, y, l, r float64 }
	var sh [9]shadow
	n := 0
	add := func(x, y, r float64) {
		y = (y - 3) * 3.4
		sh[n] = shadow{x, y, math.Hypot(x, y), r}
		n++
	}
	for _, s := range stones {
		add(s.x, s.y+s.ry*.7, s.rx*.85)
	}
	if cat != nil {
		u, v := a.un(cat.x, cat.y)
		add(u, v, 10*cat.lam)
	}
	rim, grit := a.st.mix(flatEmberSalt+5), a.st.mix(flatEmberSalt+6)
	for y := a.Y(-13); y < int(a.f.bot); y++ {
		for x := int(a.ox - 124*a.k); x <= int(a.ox+124*a.k); x++ {
			dx, v0 := a.unit(x, y)
			dy := (v0 - 3) * 3.4
			if dy < 0 {
				dy *= 2.6
			}
			d := math.Hypot(dx, dy) + 5*(fireHash(x/3, y, grit)-.5)
			lim := 112 + 10*flatNoise(dx*.09, rim)
			if d > lim {
				continue
			}
			v := a.lp * 4.9 * math.Pow(1-d/125, 1.35)
			for _, s := range sh[:n] { // behind the thing, seen from the fire
				along := (dx*s.x + dy*s.y) / s.l
				if along <= s.l || along >= s.l+46 {
					continue
				}
				if off := math.Abs(dx*s.y-dy*s.x) / s.l; off < s.r*(1+(along-s.l)*.012) {
					v -= 1.5 * (1 - (along-s.l)/46)
				}
			}
			i := int(clampF(v, 0, 4))
			if i == 0 && d > lim-14 && (x+y)&1 == 0 {
				continue
			}
			c := fireEarth[i]
			if fireHash(x, y, grit+1) < .035 {
				c = c.mul(1.35)
			}
			a.f.dot(x, y, c)
		}
	}
}

// grass is a few tufts at the rim of the light, bending in the gust.
func (a *fireArt) grass() {
	salt := a.st.mix(flatEmberSalt + 7)
	for i := 0; i < 15; i++ {
		u := (fireHash(i, 1, salt) - .5) * 200
		if math.Abs(u) < 62 {
			continue
		}
		v := 4 + 22*fireHash(i, 2, salt)
		side := -a.m
		if u < 0 {
			side = a.m
		}
		for k := -1; k <= 1; k++ {
			hgt := 2 + int(3*fireHash(i, k+5, salt+1))
			for j := 0; j < hgt; j++ {
				lean := a.m * (float64(k)*(1.5+float64(j)*.22) + a.wind*float64(j*j)*.09)
				a.f.face(a.X(u)+iround(lean), a.Y(v)-j, hexc(0x6f7f45), side*1.2, -.5, 0)
			}
		}
	}
}

// log is a log from its sawn end (ax, ay): bark in patches, grooves, some cracks glowing.
func (a *fireArt) log(ax, ay, bx, by, r, z float64, seed int) {
	dx, dy := bx-ax, by-ay
	L := math.Hypot(dx, dy)
	dx, dy = dx/L, dy/L
	salt := a.st.mix(flatEmberSalt + 10 + uint32(seed))
	uv := func(x, y float64) (float64, float64) { return (x-ax)*dx + (y-ay)*dy, -(x-ax)*dy + (y-ay)*dx }
	x0, x1 := math.Min(ax, bx)-r-3, math.Max(ax, bx)+r+3
	y0, y1 := math.Min(ay, by)-r-3, math.Max(ay, by)+r+3
	a.blob(x0, y0, x1, y1, r, z, func(x, y float64) bool {
		u, v := uv(x, y)
		return u > 0 && u < L && math.Abs(v) < r+.7*math.Sin(u*.21+float64(seed))
	}, func(x, y float64) frgb {
		u, v := uv(x, y)
		row := int(math.Floor((v + r) / 3.2))
		k := int(math.Floor((u + 9*fireHash(row, 1, salt)) / (7 + 6*fireHash(row, 2, salt))))
		return fireBark[int(3*fireHash(k, row, salt+1))%3]
	}, fireBarkLine)
	X0, X1 := a.X(x0), a.X(x1)
	if X0 > X1 {
		X0, X1 = X1, X0
	}
	for y := a.Y(y0); y <= a.Y(y1); y++ {
		for x := X0; x <= X1; x++ {
			ux, uy := a.unit(x, y)
			u, v := uv(ux, uy)
			if u < 2 || u > L-2 || math.Abs(v) > r-1.6 {
				continue
			}
			p := a.f.at(x, y)
			if p == nil || !p.on {
				continue
			}
			row := int(math.Floor((v + r) * a.k))
			g := int(math.Floor((u + 14*fireHash(row, 3, salt)) / 9))
			if fireHash(g, row, salt+2) >= .2 {
				continue
			}
			if math.Hypot(ux, (uy+6)*1.6) < 30 && fireHash(g, row, salt+3) < .55 {
				p.emit = true
				p.c = hexc(0xb5321c).mix(hexc(0xffa63a), math.Floor(4*flatNoise(a.t*1.6+float64(g*7+row), salt))/3)
			} else {
				p.c = fireBarkLine
			}
		}
	}
	// The sawn end: pale wood with rings, facing us.
	q := func(x, y float64) float64 { u, v := uv(x, y); return u*u/(r*r*.36) + v*v/(r*r) }
	a.blob(ax-r-2, ay-r-2, ax+r+2, ay+r+2, 2, z+r, func(x, y float64) bool { return q(x, y) < 1 },
		func(x, y float64) frgb {
			if int(math.Sqrt(q(x, y))*2.6)%2 == 1 {
				return hexc(0xb98a5a)
			}
			return hexc(0xd9b07a)
		}, hexc(0x4a2f24))
}

func (a *fireArt) stone(s fireStone, i int) {
	salt := a.st.mix(flatEmberSalt + 20)
	a.blob(s.x-s.rx-2, s.y-s.ry-2, s.x+s.rx+2, s.y+s.ry+2, math.Min(s.rx, s.ry)*.95, 14, func(x, y float64) bool {
		g := math.Atan2(y-s.y, x-s.x)
		k := 1 + .1*math.Sin(g*3+float64(i)*2) + .06*math.Sin(g*5+float64(i))
		u, v := math.Abs((x-s.x)/s.rx/k), math.Abs((y-s.y)/s.ry/k)
		return math.Pow(u, 2.4)+math.Pow(v, 2.4) < 1
	}, func(x, y float64) frgb {
		if fireHash(int(x/2+300), int(y/2+300), salt+uint32(i)) < .1 {
			return hexc(0x8b867f)
		}
		return hexc(0xa8a39c)
	}, hexc(0x45414a))
}

// --- the fire ---------------------------------------------------------------------------

var flatTongues = [7]struct{ x, w, h, ph, sp float64 }{
	{-21, 8, 34, 0.3, 1.1}, {20, 9, 40, 2.2, .95}, {-9, 13, 66, 4.0, .85}, {9, 12, 58, 5.3, 1},
	{0, 15, 84, 1.2, .75}, {-15, 6, 24, 3.1, 1.3}, {15, 6, 26, .8, 1.25},
}

// span fills u-hw..u+hw on pixel row y.
func (a *fireArt) span(u, hw float64, y int, c frgb) {
	if hw <= 0 {
		return
	}
	mid := a.ox + a.m*u*a.k
	for x := int(math.Ceil(mid - hw*a.k - .5)); float64(x)+.5 < mid+hw*a.k; x++ {
		a.f.dot(x, y, c)
	}
}

// flames are the big tongues and the pieces that tear off their tips, each colour inside the last.
func (a *fireArt) flames() {
	t, power, wind := a.t, a.power, a.wind
	var beat [7]float64
	var ph [7]float64
	for i, g := range flatTongues {
		ph[i] = g.ph + 3*a.st.vary(flatEmberSalt+30, i)
		beat[i] = .82 + .26*flatNoise(t*2.3*g.sp+ph[i]*9, 40+uint32(i))
	}
	type piece struct{ x, y, r, sk, lean float64 }
	var bits [4]piece
	for i := range bits {
		per := 1.5 + .21*float64(i)
		p := t/per + float64(i)*.37
		k := int(math.Floor(p))
		u := p - math.Floor(p)
		bits[i] = piece{
			x:    (fireHash(k, i, 5)-.5)*26 + 4*math.Sin(u*5+float64(i)) + wind*(10+40*u),
			y:    -(50+20*fireHash(k, i, 6))*power - u*46*power,
			r:    (4.6 - .5*float64(i%3)) * (1 - u) * 1.05,
			sk:   .35 * math.Sin(t*5+float64(i)*2),
			lean: wind * -.6,
		}
	}
	for lv := range fireCol {
		for y := a.Y(-125); y < a.Y(4); y++ {
			_, v := a.unit(0, y)
			up := -5 - v
			for i, g := range flatTongues {
				h := g.h * beat[i] * power * fireTall[lv]
				if up < -5 || up > h {
					continue
				}
				s := clampF(up/h, 0, 1)
				S := up / (g.h * power)
				cx := g.x*(1-.35*S) + (2+7*S)*S*math.Sin(S*5.2-t*4.6*g.sp+ph[i]) + wind*S*S*(4+26*g.h/84)*math.Min(1, g.h/50)
				hw := g.w * fireWide[lv] * (.62 + .55*math.Sin(math.Pi*math.Min(1, s*1.25+.22))) * math.Pow(1-s, .62) * (1 + .16*math.Sin(S*11-t*7*g.sp+ph[i]*2))
				a.span(cx, hw, y, fireCol[lv])
			}
			for _, b := range bits {
				r := b.r * fireWide[lv]
				dy := v - b.y
				if r < .7 || lv > 3 || dy > r || dy < -2.6*r {
					continue
				}
				hw := r * (1 + dy/(r*2.6))
				if dy >= 0 {
					hw = math.Sqrt(r*r - dy*dy)
				}
				a.span(b.x-dy*(b.sk+b.lean), hw, y, fireCol[lv])
			}
		}
	}
}

func (a *fireArt) coals() {
	salt := a.st.mix(flatEmberSalt + 40)
	gust := math.Abs(a.wind) * .25
	for y := a.Y(-3); y <= a.Y(6); y++ {
		for x := int(a.ox - 34*a.k); x <= int(a.ox+34*a.k); x++ {
			u, v := a.unit(x, y)
			if u*u/(34*34)+(v-1)*(v-1)/30 > 1 {
				continue
			}
			r := int(math.Floor((v + 10) / 3))
			k := fireHash(int(math.Floor((u+100+float64(r&1)*2)/4)), r, salt)
			g := k + flatNoise(a.t*1.3+k*50, 71) + gust
			c := hexc(0x3a1a18)
			switch {
			case g > 1.4:
				c = hexc(0xffc04a)
			case g > 1.05:
				c = hexc(0xef6a22)
			case g > .75:
				c = hexc(0xa8301d)
			}
			a.f.dot(x, y, c)
		}
	}
}

// burn chars the wood towards the middle of the fire, and lets its edges there glow.
func (a *fireArt) burn() {
	f := a.f
	type cell struct{ x, y int }
	open := func(x, y int) bool { p := f.at(x, y); return p == nil || !p.on }
	for y := f.by0; y <= f.by1; y++ {
		for x := f.bx0; x <= f.bx1; x++ {
			p := f.at(x, y)
			if p == nil || !p.on || p.emit {
				continue
			}
			u, _ := a.unit(x, y)
			heat := 1 - math.Abs(u)/40
			if heat < 0 {
				continue
			}
			g := clampF(1.05-heat*.8, .42, 1)
			p.c = frgb{p.c[0] * g, p.c[1] * g * .74, p.c[2] * g * .8}
			if !open(x, y-1) && !open(x, y+1) && !open(x-1, y) && !open(x+1, y) {
				continue
			}
			switch g := heat*1.25 + .7*(flatNoise(float64(x)*.35+a.t*1.1, 96)-.5) + math.Abs(a.wind)*.2; {
			case g > .95:
				p.emit, p.c = true, hexc(0xffb347)
			case g > .62:
				p.emit, p.c = true, hexc(0xe8621f)
			case g > .38:
				p.emit, p.c = true, hexc(0x9c2f1c)
			}
		}
	}
}

// woodAt remembers where the front logs are, before they're lit and forgotten.
func (a *fireArt) woodAt() func(x, y int) bool {
	f := a.f
	x0, y0, w, h := f.bx0, f.by0, f.bx1-f.bx0+1, f.by1-f.by0+1
	if w <= 0 || h <= 0 || w*h > len(f.dist) {
		return func(int, int) bool { return false }
	}
	on := f.dist[:w*h] // (free until the next blob, after the licks are drawn)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			on[y*w+x] = 0
			if f.at(x0+x, y0+y).on {
				on[y*w+x] = 1
			}
		}
	}
	return func(x, y int) bool {
		x, y = x-x0, y-y0
		return x >= 0 && y >= 0 && x < w && y < h && on[y*w+x] > 0
	}
}

// fireLick is a small flame that burns on the wood itself: it starts on the face of a front log
// or in the gap under it, curls over its edge and joins the fire behind. Each lives about a
// second, then another starts somewhere else.
type fireLick struct{ x, y, w, h, ph float64 }

func (a *fireArt) licks() []fireLick {
	out := make([]fireLick, 0, 16)
	add := func(i int, per float64, at func(k int) fireLick) {
		p := a.t/per + fireHash(i, 3, 90)
		k := int(math.Floor(p))
		u := p - math.Floor(p)
		l := at(k)
		l.h *= math.Pow(math.Sin(math.Pi*u), .6) * (.55 + .6*a.power)
		l.w *= .6 + .4*math.Sin(math.Pi*u)
		l.ph = float64(i)*1.7 + float64(k)
		if l.h > 4 {
			out = append(out, l)
		}
	}
	for i := 0; i < 9; i++ { // on the logs, thickest near the middle of the fire
		g := fireFront[i%2]
		add(i, 1+.9*fireHash(i, 1, 91), func(k int) fireLick {
			u := .34 + .62*fireHash(k, i, 92)
			x := g[0] + (g[2]-g[0])*u
			return fireLick{x: x, y: g[1] + (g[3]-g[1])*u + 5*fireHash(k, i, 93) - 4.5, w: 2.8 + 2.4*fireHash(k, i, 94),
				h: 10 + 17*math.Max(0, 1-math.Abs(x)/34)*(.5+.5*fireHash(k, i, 95))}
		})
	}
	for i := 20; i < 24; i++ { // out of the coals, up over the logs' lower edges
		add(i, .7+.6*fireHash(i, 1, 91), func(k int) fireLick {
			return fireLick{x: (fireHash(k, i, 92) - .5) * 44, y: 4 - 2*fireHash(k, i, 93), w: 2.4 + 1.8*fireHash(k, i, 94), h: 9 + 9*fireHash(k, i, 95)}
		})
	}
	return out
}

// drawLicks: the darker rims show only against the wood, so a lick melts into the fire behind.
func (a *fireArt) drawLicks(ls []fireLick, wood func(x, y int) bool) {
	for lv := 0; lv < 4; lv++ {
		for _, l := range ls {
			h := l.h * fireTall[lv]
			for y := a.Y(l.y - l.h - 2); y <= a.Y(l.y); y++ {
				_, v := a.unit(0, y)
				up := l.y - v - float64(lv)*.7
				if up < 0 || up > h {
					continue
				}
				s, S := up/h, up/l.h
				cx := l.x + 2.6*S*math.Sin(S*4-a.t*7+l.ph) - l.x*.16*S + a.wind*S*S*8
				hw := l.w * fireWide[lv] * math.Min(1, .35+s*4) * math.Pow(1-s, .7) * 1.25
				mid := a.ox + a.m*cx*a.k
				for x := int(math.Ceil(mid - hw*a.k - .5)); float64(x)+.5 < mid+hw*a.k; x++ {
					if lv > 1 || wood(x, y) {
						a.f.dot(x, y, fireCol[lv])
					}
				}
			}
		}
	}
}

// sparks are single square pixels riding the updraft, cooling as they climb.
func (a *fireArt) sparks() {
	n := 26
	if a.wind != 0 {
		n = 40 // the gust carries off a few more
	}
	for i := 0; i < n; i++ {
		per := 1.8 + 1.6*fireHash(i, 0, 80)
		p := a.t/per + fireHash(i, 1, 80)
		k := int(math.Floor(p))
		u := p - math.Floor(p)
		if i < 26 && fireHash(k, i, 81) > .35+.5*a.power {
			continue
		}
		if i >= 26 && fireHash(k, i, 81) > math.Abs(a.wind) {
			continue
		}
		c := hexc(0xffd36b)
		switch {
		case u > .7:
			c = hexc(0xa03020)
		case u > .4:
			c = hexc(0xf07a2a)
		}
		a.f.dot(a.X((fireHash(k, i, 82)-.5)*44+7*math.Sin(u*7+float64(i))+a.wind*u*90),
			a.Y(-20-u*(90+70*fireHash(k, i, 83))*a.power), c)
	}
}

// --- the cat ----------------------------------------------------------------------------

// The visiting cat's sprites, facing left (the fire). l: its outline, o: its coat, s: its
// stripes, w: its bib and paws, e: its eyes (they catch the fire), n: its nose.
var (
	catSitting = newSprite(
		"..l...l.............",
		".lol.lol............",
		".looloool...........",
		"loossoosol..........",
		"loooooooool.........",
		"oewoewoooool........",
		"lwnwwooooool........",
		".lwwwoooosl.........",
		"..llwwooosol........",
		"...lwwooooosl.......",
		"...lwwoosooool......",
		"...lwwoosoooool.....",
		"...lwoooooosool.....",
		"...lwoooooosoool.ll.",
		"...lwolooooosool.lol",
		"...lwoloosooosol.lol",
		"...lwoloosooooollsol",
		"..lwwwloosooooooool.",
		"..lllwwloooowwoool..",
		".....llllllllllll...",
	)
	catCurled = newSprite(
		"..l....l...............",
		".lol..lol.lllllll......",
		".looooooolloosooosll...",
		"looossoooolsoosooosol..",
		"loooooooooloosooosoosl.",
		"lolloooolloloosooosoosl",
		"loowwnnwwooloooooooosol",
		".lwwwwwwwwlolllllllsool",
		"..llllllllwwoosooosooll",
		"...lwwooosooosooosooll.",
		"....lllllllllllllllll..",
	)
	catWalking = [4]flatSprite{
		newSprite(append(catTorso(), "....lowollllllowlloowl..", "....lwl.lowl.lwl..lowl..", "...lwwl..lwl.lwwl..lwl..", "...lll..lwwl..lll.lwwl..", "........lll.......lll...")...),
		newSprite(append(catTorso(), "....lowllllllloollowl...", ".....lwlwl....lowlwl....", ".....lwwwl....lwlwwl....", ".....llwwl....lwwlll....", "......lll.....lll.......")...),
		newSprite(append(catTorso(), "....llowllllllowllool...", "...lowl.lwl..lowl.lwl...", "..lwwl..lwl.lwwl..lwl...", "..lll..lwwl.lll..lwwl...", ".......lll.......lll....")...),
		newSprite(append(catTorso(), ".....lowlllllloolowl....", ".....lwowl....lwlowl....", ".....lwlwl....lwwlwl....", "....lwwlll...lwwl.lwl...", "....lll......lll..ll....")...),
	}
)

func catTorso() []string {
	return []string{
		"..................lll...",
		"..l..l...........lool...",
		".loolol..........lool...",
		"looosool..........lool..",
		"oewoooool..........lool.",
		"lnwoooooolllllllll.lsol.",
		".lwwoooosoosoosoosolool.",
		"..lllwoooosoosoosooool..",
		".....lwoooosoosoosool...",
		".....lwwoooooooooooool..",
		".....lwwwwwwoooooooool..",
	}
}

var (
	catGinger = newPal("e", 'l', 0x6a3a22, 'o', 0xe8995c, 's', 0xb9683a, 'w', 0xf7e8d2, 'e', 0xfff0a8, 'n', 0xd9776a)
	catDark   = newPal("e", 'l', 0x332b2e, 'o', 0x857870, 's', 0x5e5453, 'w', 0xe2d8cc, 'e', 0xd9f0a0, 'n', 0xc08078)
)

// flatCat is the visiting cat this frame: embers_cat.go says when it comes, which way it walks
// in and out and where it settles; here it's a flat sprite in its own coat, lit by the fire.
type flatCat struct {
	pal   *flatPal
	s     *flatSprite
	x, y  float64 // its feet, in pixels
	size  float64
	lam   float64 // how much firelight reaches it
	flip  bool
	shows float64 // it gathers out of the dark
}

func (a *fireArt) findCat(an spaceAnchor, force bool) *flatCat {
	st := a.st
	cv := embersCatVisit(st)
	if cv.stage == catGone {
		if !force {
			return nil
		}
		cv = catVisit{stage: catNapping, t: st.drift * catSecPerDrift, arrive: 28, nap: 150, leave: 24, slot: 1, salt: st.mix(catSalt), right: true, ginger: true}
	}
	// Its way is planned on the braille grid (two dots to a pixel), round this fire.
	bc := &dotCanvas{w: a.f.c.w * 2, h: a.f.c.h * 2}
	v := emberView{w: float64(bc.w), top: an.chatTop, bottom: math.Min(an.chatBottom, float64(bc.h)), mirror: a.m < 0}
	v.fx, v.gy = a.ox*2, a.oy*2
	v.Wb, v.H, v.P, v.W = 120*a.k, 168*a.k, 48*a.k, 60*a.k
	v.by = v.gy - v.P*.3
	v.cat = clampF(a.k*3, .8, 2.2)
	sp := v.catSpot(bc, newFireMask(bc, v.pile()), an, cv)
	if !sp.ok {
		return nil
	}
	mo := cv.moment(sp)
	if !mo.on || mo.presence <= 0 {
		return nil
	}
	k := &flatCat{pal: catDark, x: mo.x * .5, y: mo.y*.5 + 2, lam: math.Max(.12, mo.light), shows: mo.presence}
	k.size = clampF(a.k/.74, .5, 1) * clampF(mo.sc/sp.s, .3, 1)
	if cv.ginger {
		k.pal = catGinger
	}
	b := cv.beats(sp)
	left := k.x < a.ox // it sits facing the fire
	k.flip = left
	k.s = &catSitting
	switch {
	case mo.walking:
		// Side on, the way it's walking.
		_, cs := mbSinCos(mo.yaw)
		k.flip = cs > 0
		k.s = &catWalking[int(math.Floor(st.drift*catSecPerDrift*6))&3]
	case cv.stage == catArriving && cv.t < b.sitFrom, cv.stage == catLeaving && cv.t >= b.turnFrom:
		k.s = &catWalking[1]
	case cv.stage == catArriving && cv.t > b.lieFrom+catLieFor*.6, cv.stage == catNapping, cv.stage == catLeaving && cv.t < b.riseFrom:
		k.s = &catCurled
	}
	return k
}

func (a *fireArt) cat(k *flatCat) {
	if k.shows < .2 {
		return
	}
	a.f.sprite(k.s, k.pal, k.x, k.y, k.size, 5, 3, 0, k.flip)
	if k.s == &catCurled { // asleep: its eyes are shut, and its back rises as it breathes
		for y := a.f.by0; y <= a.f.by1; y++ {
			for x := a.f.bx0; x <= a.f.bx1; x++ {
				if p := a.f.at(x, y); p != nil && p.on && p.emit {
					p.emit, p.c = false, k.pal.c['l']
				}
			}
		}
	}
	// It walks in from the dark: the light finds it as it comes.
	a.f.light(flatLamp{x: a.ox + a.m*a.lx*a.k, y: a.oy + a.ly*a.k, z: 30 * a.k, power: a.lp * 3.2 * math.Sqrt(k.lam), reach: 90 * a.k, tone: &toneFire})
}
