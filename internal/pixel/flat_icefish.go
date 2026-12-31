package pixel

import "math"

// Ice fishing in fine blocks and dots: the braille scene (icefish.go), its layout, sky, snow
// and clock as they are, with its solid things given form. The snow house is a real dome of
// blocks seen from a little above, its passage coming out towards us, lit from inside and by
// the moon behind; he kneels with his back to us, the doorway's light down one side of him; and
// that light lies on the snow between them, with his shadow in it. Nothing else.
//
// Lengths are in braille dots (2 across a cell, 4 down); a block pixel is 1 wide and 4/3 high.

const iceDotH = 4.0 / fineH

type iceVec struct{ x, y, z float64 } // right, up, towards us

func (a iceVec) dot(b iceVec) float64 { return a.x*b.x + a.y*b.y + a.z*b.z }
func (a iceVec) unit() iceVec {
	n := math.Sqrt(a.dot(a))
	return iceVec{a.x / n, a.y / n, a.z / n}
}

// iceHouse is the snow house, its passage always to the right (the picture is mirrored for the
// other side), on ground that rises huskyTilt dots up the picture for each dot further off.
type iceHouse struct {
	x, y, dir      float64 // the middle of its floor, on the canvas
	r, h           float64 // the dome
	ax, az         float64 // the way its passage points
	rt, ht, ri, hi float64 // the passage, outside and in
	l              float64 // how far the passage's mouth is from the middle
	sin, cos       float64 // the view's tilt
}

func newIceHouse(v iceView) *iceHouse {
	h := &iceHouse{x: v.gx + .5, dir: v.dir, r: .98 * v.gr, h: .9 * v.gh, sin: huskyTilt}
	h.cos = math.Sqrt(1 - h.sin*h.sin)
	const way = 30 * math.Pi / 180
	h.ax, h.az = math.Sin(way), math.Cos(way)
	h.rt, h.ht = .38*h.r, .46*h.r
	h.ri, h.hi = .25*h.r, .34*h.r
	h.l = 1.32 * h.r
	h.y = v.ob - h.az*h.l*h.sin // (its doorway's foot where the braille one's is)
	return h
}

// mouth is the foot of its doorway on the canvas.
func (h *iceHouse) mouth() (x, y float64) {
	return h.x + h.dir*h.ax*h.l, h.y + h.az*h.l*h.sin
}

// ground is the spot on the snow at canvas (x, y), from the middle of its floor.
func (h *iceHouse) ground(x, y float64) iceVec {
	return iceVec{(x - h.x) * h.dir, 0, (y - h.y) / h.sin}
}

type icePartOf uint8

const (
	iceNone icePartOf = iota
	iceDome
	icePassage
	iceArch
	iceInside
)

// quad is the first and last way along o + t·d into the unit circle or ball (a, b, c being its
// quadratic).
func quad(a, b, c float64) (float64, float64, bool) {
	q := b*b - a*c
	if q < 0 || a == 0 {
		return 0, 0, false
	}
	q = math.Sqrt(q)
	return (-b - q) / a, (-b + q) / a, true
}

// look is what the house shows at (sx, sy), right and up from the middle of its floor.
func (h *iceHouse) look(sx, sy float64) (part icePartOf, p, n iceVec) {
	o, d := iceVec{sx, sy * h.cos, -sy * h.sin}, iceVec{0, -h.sin, -h.cos}
	at := func(t float64) iceVec { return iceVec{o.x, o.y + t*d.y, o.z + t*d.z} }
	best := math.Inf(1)
	take := func(k icePartOf, t float64, q, m iceVec) {
		if t < best && q.y >= -.01 {
			best, part, p, n = t, k, q, m.unit()
		}
	}
	ball := func(k icePartOf, r, up float64) {
		a := d.y*d.y/(up*up) + d.z*d.z/(r*r)
		b := o.y*d.y/(up*up) + o.z*d.z/(r*r)
		c := o.x*o.x/(r*r) + o.y*o.y/(up*up) + o.z*o.z/(r*r) - 1
		if t, _, ok := quad(a, b, c); ok {
			q := at(t)
			take(k, t, q, iceVec{q.x / (r * r), q.y / (up * up), q.z / (r * r)})
		}
	}
	ball(iceDome, h.r, h.h)

	// Along the passage: s out from the middle, q across it.
	s0, ds := o.x*h.ax+o.z*h.az, d.z*h.az
	q0, dq := o.x*h.az-o.z*h.ax, -d.z*h.ax
	tube := func(rx, up float64) (float64, float64, bool) {
		return quad(dq*dq/(rx*rx)+d.y*d.y/(up*up), q0*dq/(rx*rx)+o.y*d.y/(up*up), q0*q0/(rx*rx)+o.y*o.y/(up*up)-1)
	}
	side := func(k icePartOf, rx, up, l float64) {
		if t, _, ok := tube(rx, up); ok {
			q := at(t)
			if s := s0 + t*ds; s > 0 && s <= l {
				a := (q0 + t*dq) / (rx * rx)
				take(k, t, q, iceVec{a * h.az, q.y / (up * up), -a * h.ax})
			}
		}
	}
	side(icePassage, h.rt, h.ht, h.l)
	t := (h.l - s0) / ds
	if q, y := q0+t*dq, o.y+t*d.y; y >= -.01 && t < best {
		switch {
		case q*q/(h.ri*h.ri)+y*y/(h.hi*h.hi) < 1: // in at the doorway: its floor, or its wall
			_, far, _ := tube(h.ri, h.hi)
			best, part = t, iceInside
			if floor := o.y / h.sin; floor < far {
				far = floor
			}
			p, n = at(far), iceVec{0, 1, 0}
		case q*q/(h.rt*h.rt)+y*y/(h.ht*h.ht) < 1:
			take(iceArch, t, at(t), iceVec{h.ax, 0, h.az})
		}
	}
	return
}

// block is which of its snow blocks p is in, the light on that block, and how warm it is with
// the lamp's light coming through.
func (h *iceHouse) block(part icePartOf, p iceVec) (id int, n iceVec) {
	switch part {
	case iceDome:
		courses := clampF(math.Round(h.r/7.5), 3, 5) // (fewer, bigger blocks in a small house)
		lat, lon := math.Asin(clampF(p.y/h.h, 0, 1))/(math.Pi/2), math.Atan2(p.x, p.z)/(2*math.Pi)+.5
		row := math.Floor(lat*courses + .35*(lon-.5)) // laid in a spiral, as they are
		row = clampF(row, 0, courses-1)
		mid := (row + .5) / courses * math.Pi / 2
		count := math.Max(3, math.Round(2.6*courses*math.Cos(mid)))
		col := math.Floor(lon*count + .5*math.Mod(row, 2) + .23*row)
		a := ((col+.5-.5*math.Mod(row, 2)-.23*row)/count - .5) * 2 * math.Pi
		return 64*int(row) + int(col) + 1, iceVec{math.Cos(mid) * math.Sin(a), math.Sin(mid), math.Cos(mid) * math.Cos(a)}
	case icePassage, iceArch:
		s, q := p.x*h.ax+p.z*h.az, p.x*h.az-p.z*h.ax
		a := math.Atan2(p.y/h.ht, q/h.rt) / math.Pi * 5
		id = 1000 + int(math.Floor(a))
		if part == icePassage {
			id += 16 * int(1+math.Floor((h.l-s)/(.42*h.r)+.5*math.Mod(math.Floor(a), 2)))
		}
	}
	return id, iceVec{}
}

var (
	iceSnowRamp  = [7]frgb{hexc(0x222b49), hexc(0x2c3860), hexc(0x3a4a7c), hexc(0x4e629c), hexc(0x7288bf), hexc(0xa6b9e3), hexc(0xe0e9fb)}
	iceSeepRamp  = [4]frgb{hexc(0x6a5068), hexc(0xb0703f), hexc(0xf0a04a), hexc(0xffd07c)}
	iceLampRamp  = [5]frgb{hexc(0xa85428), hexc(0xe27f34), hexc(0xffae4c), hexc(0xffd27c), hexc(0xfff2c6)}
	iceFurRamp   = [7]frgb{hexc(0x2e211c), hexc(0x412c21), hexc(0x5d3b26), hexc(0x86502b), hexc(0xbd7434), hexc(0xf0a24c), hexc(0xffd796)}
	iceTrimRamp  = [5]frgb{hexc(0x57504a), hexc(0x7f7464), hexc(0xb3a284), hexc(0xe6d2a8), hexc(0xfff0cc)}
	iceMoonLight = iceVec{.55, .78, -.12}.unit()
)

func iceTone[T ~[]frgb](ramp T, v float64) frgb {
	return ramp[int(clampF(v*float64(len(ramp)), 0, float64(len(ramp))-1))]
}

func (h *iceHouse) draw(f *flatArt, warm float64) {
	x0, x1 := iround(h.x-1.6*h.r), iround(h.x+1.6*h.r)
	y0, y1 := iround((h.y-h.h-2)/iceDotH), iround((h.y+.6*h.r)/iceDotH)
	w := x1 - x0 + 1
	ids := make([]int, w*(y1-y0+2))
	foot := make([]int, w) // the row of cells the doorway's opening reaches down to
	lamp := iceVec{h.ax * .5 * h.r, .12 * h.h, h.az * .5 * h.r}
	for Y := y0; Y <= y1; Y++ {
		for X := x0; X <= x1; X++ {
			part, p, n := h.look((float64(X)+.5-h.x)*h.dir, h.y-(float64(Y)+.5)*iceDotH)
			if part == iceNone {
				if foot[X-x0] == Y/fineH+1 { // (its threshold: the light's dots can't share these cells)
					f.dot(X, Y, iceLampRamp[2])
				}
				continue
			}
			if part == iceInside {
				foot[X-x0] = Y/fineH + 1
			}
			id, bn := h.block(part, p)
			i := (Y-y0+1)*w + X - x0
			ids[i] = id
			d := iceVec{p.x - lamp.x, p.y - lamp.y, p.z - lamp.z}
			glow := warm * clampF(1.32-math.Sqrt(d.dot(d))/(.72*h.r), 0, 1)
			if part == iceInside {
				s := (p.x*h.ax + p.z*h.az) / h.l
				b := 1.12 - .62*s
				if p.y > .1 {
					b -= .1 + .55*p.y/h.hi
				}
				f.dot(X, Y, iceTone(iceLampRamp[:], b*warm))
				continue
			}
			if part == iceDome { // each block nearly flat
				n = iceVec{n.x*.2 + bn.x*.8, n.y*.2 + bn.y*.8, n.z*.2 + bn.z*.8}.unit()
			}
			v := .1 + .16*(.5+.5*n.y) + .55*math.Max(0, n.dot(iceMoonLight)) + .05*(fireHash(id, 7, 0x1CE)-.5)
			if part == iceArch {
				v = .66
			}
			if part == icePassage {
				v += .08
			}
			up, left := ids[i-w], 0
			if X > x0 {
				left = ids[i-1]
			}
			seam := id != 0 && (up != 0 && up != id || left != 0 && left != id)
			corner := seam && (id < 1000) != (up != 0 && up < 1000 || up == 0 && left < 1000) // where the passage joins the dome
			c := iceTone(iceSnowRamp[:], v)
			switch {
			case corner && part != iceArch:
				c = iceSnowRamp[0]
			case part == iceArch:
				s := p.x*h.az - p.z*h.ax
				if math.Hypot(s/h.ri, p.y/h.hi) < 1.22 { // the light catches its inner edge
					c = hexc(0xe09a5a)
				}
			case seam && glow > .12 && part == iceDome:
				c = iceTone(iceSeepRamp[:], glow*1.05)
			case seam:
				c = iceTone(iceSnowRamp[:], v-.17)
			case part == iceDome || part == icePassage:
				c = c.mix(hexc(0xc07a78), .5*clampF(glow*1.5-.75, 0, 1))
			}
			f.dot(X, Y, c)
		}
	}
}

// iceSnowLight is the warm light lying on the snow: from the doorway and the lantern, less what
// he stands in the way of.
type iceSnowLight struct {
	h            *iceHouse
	door, lamp   iceVec
	him          iceVec
	girth, scale float64
	warm         float64
}

func (l *iceSnowLight) at(g iceVec) float64 {
	door := 0.0
	from := func(s iceVec) (dx, dz, d, lit float64) {
		dx, dz = g.x-s.x, g.z-s.z
		d = math.Hypot(dx, dz)
		t := clampF(((l.him.x-s.x)*dx+(l.him.z-s.z)*dz)/math.Max(1, d*d), 0, 1)
		off := math.Hypot(s.x+t*dx-l.him.x, s.z+t*dz-l.him.z)
		return dx, dz, d, clampF((off-l.girth)/(.35*l.girth), 0, 1)
	}
	// (from the nearest part of the doorway's width)
	h := l.h
	q := clampF(g.x*h.az-g.z*h.ax-l.door.x*h.az+l.door.z*h.ax, -h.ri, h.ri)
	dx, dz, d, lit := from(iceVec{l.door.x + q*h.az, 0, l.door.z - q*h.ax})
	if out := (dx*h.ax + dz*h.az) / math.Max(.5, d); out > 0 {
		door = l.warm * 1.25 * lit * math.Pow(out, .8) / (1 + math.Pow(d/(15*l.scale), 2))
	}
	_, _, d, lit = from(l.lamp)
	return door + l.warm*.8*lit/(1+math.Pow(d/(7*l.scale), 2))
}

// iceFisher draws him, kneeling with his back to us: the doorway's light down his near side, a
// thread of moonlight on the other.
func (f *flatArt) iceFisher(v iceView, stir, puff, warm float64) {
	s := v.s
	part := func(X, Y int) (icePart, float64, float64) {
		u, w := v.dir*(float64(X)-v.fx)/s, (v.by+.5-(float64(Y)+.5)*iceDotH)/s
		return icePartAt(u, w, stir, puff), u, w
	}
	for Y := iround((v.by - 27*s) / iceDotH); Y <= iround((v.by+4*s)/iceDotH); Y++ {
		for X := iround(v.fx - 15*s); X <= iround(v.fx+15*s); X++ {
			p, u, w := part(X, Y)
			if p == icePartNone {
				continue
			}
			var n iceVec // across (from the house), up, towards us
			switch p {
			case icePartHood, icePartRuff:
				a, b := u/iceHoodRX/1.15, (w-iceHoodV)/iceHoodRY/1.15
				n = iceVec{a, b, math.Sqrt(math.Max(.02, 1-a*a-b*b))}
			case icePartMitten:
				n = iceVec{.2, .3, .9}
			default:
				hw := iceHalfWidth(w)
				if hw < 1 {
					hw = 10
				}
				a := clampF(u/hw, -1, 1)
				if u > hw+.5 { // his arm
					a = .3
				}
				n = iceVec{a, .12 + .5*clampF((w-11)/5, 0, 1), math.Sqrt(math.Max(.02, 1-a*a))}
			}
			door := math.Max(0, -n.x*.94-n.z*.3+n.y*.05)
			lamp := math.Max(0, -n.x*.75+n.z*.42-n.y*.3) * clampF(1.1-w/26, 0, 1)
			moon := math.Max(0, n.x*.6+n.y*.72-n.z*.2)
			fur := chrNoise(u*1.7+40, 0x1CF1)*.6 + chrNoise(u*.9+w*.55+80, 0x1CF2)*.4 - .5
			l := .1 + warm*(.9*door*door+.12*door+.5*lamp)
			if p == icePartBody && w > 14 { // in under the hood
				l *= .55
			}
			right, _, _ := part(X+int(v.dir), Y)
			above, _, _ := part(X, Y-1)
			var c frgb
			switch p {
			case icePartTrim:
				c = iceTone(iceTrimRamp[:], l+.12)
			case icePartRuff:
				c = iceTone(iceTrimRamp[:], l+.2)
				if moon > .5 {
					c = hexc(0xb9c9ec)
				}
			case icePartMitten:
				c = hexc(0x9a6a44)
			case icePartBoot:
				c = iceTone(iceFurRamp[:], l*.7)
			default:
				c = iceTone(iceFurRamp[:], l+.2*fur+.04)
				if p == icePartBody && w > 2.2 && w < 3.5 { // the band sewn above the hem
					c = iceTone(iceFurRamp[:], l*.6)
					if int(math.Floor(u/1.8+20))%2 == 0 {
						c = iceTone(iceTrimRamp[:], l-.05)
					}
				}
				if (right == icePartNone || above == icePartNone) && moon > .42 && u > 0 {
					c = hexc(0x8ea4d6)
				}
			}
			f.dot(X, Y, c)
		}
	}
}

// iceCatchFish is an Enter's fish, small and a long way off.
var (
	iceCatchFish = newSprite(
		"g...gggg..",
		"gg.gssssgg",
		"ggssssssk.",
		"g...oooo..",
	)
	iceCatchPal = newPal("", 'g', 0x7f9fae, 's', 0xe4eef2, 'o', 0xe9a27c, 'k', 0x10181f)
	campLamp    = newSprite(
		"..k..",
		".k.k.",
		".kkk.",
		"kkkkk",
		"kYYYk",
		"kYYYk",
		"kkkkk",
	)
	campLampSmall = newSprite(
		".k.",
		"yYy",
		"yYy",
	)
	campLampPal = newPal("yY", 'k', 0x736253, 'y', 0xffbf58, 'Y', 0xfff2c0)
)

// stamp draws s as it is, in flat colours, the middle of its feet as near (x, y) as whole cells
// allow: a thing this small keeps its shape only if its colours don't share cells by chance.
func (f *flatArt) stamp(s *flatSprite, p *flatPal, x, y float64) {
	x0, y0 := 2*iround((x-float64(s.w)/2)/2), 3*iround((y-float64(s.h))/3)
	for j := 0; j < s.h; j++ {
		for i := 0; i < s.w; i++ {
			if ch := s.at(i, j); ch != '.' {
				f.dot(x0+i, y0+j, p.c[ch])
			}
		}
	}
}

// fishAt draws the catch at (x, y) in pixels, turned a from level (up is negative).
func (f *flatArt) fishAt(x, y, a, dir, gone float64) {
	s := &iceCatchFish
	sa, ca := math.Sin(a), math.Cos(a)
	for Y := int(y - 6); Y <= int(y+6); Y++ {
		for X := int(x - 7); X <= int(x+7); X++ {
			dx, dy := (float64(X)+.5-x)*dir, (float64(Y)+.5-y)*iceDotH
			u, w := dx*ca+dy*sa+float64(s.w)/2, (dy*ca-dx*sa)/iceDotH+float64(s.h)/2
			if ch := s.at(int(math.Floor(u)), int(math.Floor(w))); ch != '.' && (gone <= 0 || bayer(X, Y) >= gone) {
				f.dot(X, Y, iceCatchPal.c[ch])
			}
		}
	}
}

func drawFlatIcefish(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	dc, an := mo.dotLayer(f, an)
	v := iceLayout(dc, an, st)
	if v.bottom-v.top < 40 {
		return
	}
	T, e := iceTime(st), iceWindE(st)
	h := newIceHouse(v)
	v.ly += math.Round(8 * v.k) // the lantern stands nearer us, clear of the doorway and the dog
	warm := .93 + .14*chrNoise(T*2.6, iceSalt+200)

	// The night, as it was: stars, moon, aurora, the far ice, his breath and the snow.
	v.drawSky(dc, st)
	v.drawAurora(dc, st, T)
	v.drawLand(dc, st)
	v.drawBreath(dc, st, T, e)
	v.drawSnow(dc, st, T, e)
	v.drawSpindrift(dc, st, T, e)
	f.dots(dc)

	for Y := iround((v.my - v.mr) / iceDotH); Y <= iround((v.my+v.mr)/iceDotH); Y++ {
		for X := iround(v.mx - v.mr); X <= iround(v.mx+v.mr); X++ {
			dx, dy := (float64(X)+.5-v.mx)*v.dir/v.mr, ((float64(Y)+.5)*iceDotH-v.my)/v.mr
			if d := math.Hypot(dx+.55, dy+.25); dx*dx+dy*dy < 1 && d > .96 {
				c := hexc(0xf2eddb)
				if d < 1.12 {
					c = hexc(0xb4b6ba)
				}
				f.dot(X, Y, c)
			}
		}
	}

	// The light on the snow.
	light := iceSnowLight{h: h, warm: warm, scale: v.k, girth: 8.5 * v.s}
	light.door = iceVec{h.ax * h.l, 0, h.az * h.l}
	light.lamp = h.ground(v.lx+.5, v.ly+1)
	light.him = h.ground(v.fx+.5, v.by-1)
	if !opt.LightTheme {
		for y := int(h.y); y < int(math.Min(v.bottom, v.by+20*v.k)); y++ {
			for x := int(h.x - 1.3*h.r); x < int(h.x)+int(2.6*h.r*2); x++ {
				X := x
				if v.dir < 0 {
					X = int(2*h.x) - x
				}
				if float64(X) < f.lo || float64(X) >= f.hi {
					continue
				}
				l := light.at(h.ground(float64(X)+.5, float64(y)+.5))
				if l < .05 || .15*bayer(X, y)+.85*iceHash(X, y, iceSalt+201) > l*.78 {
					continue
				}
				c := hexc(0x8a5c36)
				if l > .26 {
					c = hexc(0xd08c48)
				}
				if l > .5 {
					c = hexc(0xffc470)
				}
				f.c.putDot(X, y, c.rgb())
			}
		}
	}

	// Snow banked round the house, thinning out.
	for y := int(h.y - .5*h.r); y < int(h.y+.6*h.r); y++ {
		for x := int(h.x - 1.6*h.r); x < int(h.x+1.6*h.r); x++ {
			g := h.ground(float64(x)+.5, float64(y)+.5)
			d := math.Hypot(g.x, g.z)/h.r - 1
			if float64(x) >= f.lo && float64(x) < f.hi && d < .5 && iceHash(x, y, iceSalt+202) < .75*math.Pow(1-math.Max(0, d)/.5, 3) {
				c := hexc(0x3a4a7c)
				if g.x+g.z*.3 > 0 {
					c = hexc(0x566aa4)
				}
				f.c.putDot(x, y, c.rgb())
			}
		}
	}

	h.draw(f, warm)
	f.iceDog(dc, v, h, st)
	g, _, _ := v.gust(st, T, e)
	f.iceHoleAndLine(v, st, T)
	f.iceFisher(v, 1.2*g*math.Sin(wrapModF(T, 1000)*5), .06*g+.04*e, warm)
	lamp := &campLamp
	if v.k < .75 {
		lamp = &campLampSmall
	}
	f.stamp(lamp, campLampPal, v.lx+.5, (v.ly+2)/iceDotH)
	f.iceFlyingFish(v, st)
}

// dotLayer is an empty braille canvas over f's cells, for f.dots, and an measured in its dots.
func (mo *Motion) dotLayer(f *flatArt, an spaceAnchor) (*dotCanvas, spaceAnchor) {
	w, rows := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, w*rows), reuseMats(mo.hdBuf.dotMat, w*rows)
	const up = iceDotH / 2 // (the anchor comes in half pixels)
	return &dotCanvas{w: w, h: rows, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat},
		spaceAnchor{cx: an.cx / 2, r: an.r / 2, cy: an.cy * up, top: an.top * up, bottom: an.bottom * up,
			chatTop: an.chatTop * up, chatBottom: an.chatBottom * up}
}

// dots puts what's drawn on a braille canvas into the scene's dots.
func (f *flatArt) dots(dc *dotCanvas) { f.dotsOver(dc, nil) }

// dotsBefore does the same for what passes in front of the things already drawn: where there's a
// solid thing in the cell, which would win it, the dot is a pixel of that thing instead.
func (f *flatArt) dotsBefore(dc *dotCanvas) {
	f.dotsOver(dc, func(c, _ frgb) frgb { return c })
}

// dotsOver does it with on's choice of colour for a dot in front of a solid pixel, from both of
// theirs; without it, solid things hide the dots.
func (f *flatArt) dotsOver(dc *dotCanvas, on func(c, under frgb) frgb) {
	var known [matCount]bool
	var col [matCount]rgb
	for i, ink := range dc.ink {
		if ink == inkNone {
			continue
		}
		m := dc.mat[i]
		if !known[m] {
			known[m] = true
			hex, ok := MatHex(m)
			if !ok {
				hex, _ = InkHex(ink)
			}
			col[m], _ = hexToRGB(hex)
		}
		x, y := i%dc.w, i/dc.w
		if on != nil && f.c.solidCell(x/fineW, y/4) {
			c := frgb{float64(col[m].r), float64(col[m].g), float64(col[m].b)}
			if under, ok := f.c.pixel(x, y*fineH/4); ok {
				c = on(c, under)
			}
			f.c.setOpaque(x, y*fineH/4, c.rgb())
			continue
		}
		f.c.putDot(x, y, col[m])
	}
}

// iceDog draws the husky while it's out, from the braille scene's own model of it.
func (f *flatArt) iceDog(dc *dotCanvas, v iceView, h *iceHouse, st ambientState) {
	hv := iceHuskyVisit(st)
	if !hv.on {
		return
	}
	x, y := h.mouth()
	v.ox, v.ob = math.Round(x), math.Round(y)
	m := v.huskyMoment(hv)
	// Solid; in the passage a dark shape against the glow, as there.
	fur := clampF(m.fur, 0, 1)
	m.fur = 2
	clear(dc.ink)
	v.drawHuskyAt(dc, m)
	for Y := 0; Y < f.c.h; Y++ {
		j := int((float64(Y) + .5) * iceDotH)
		if j >= dc.h {
			break
		}
		for X := 0; X < dc.w; X++ {
			if k := j*dc.w + X; dc.ink[k] != inkNone {
				if hex, ok := MatHex(dc.mat[k]); ok {
					f.dot(X, Y, hexc(0x4a3228).mix(hexOf(hex), fur))
				}
			}
		}
	}
}

func hexOf(s string) frgb {
	c, _ := hexToRGB(s)
	return frgb{float64(c.r), float64(c.g), float64(c.b)}
}

// iceHoleAndLine is the hole, and his stick and line, jigging.
func (f *flatArt) iceHoleAndLine(v iceView, st ambientState, T float64) {
	rx, ry := math.Max(3.5, 4.8*v.s), math.Max(1.4, 1.5*v.s)
	for i := 0; i < 40; i++ {
		a := float64(i) / 40 * 2 * math.Pi
		c := hexc(0x5b6fa8)
		if math.Sin(a) > .2 { // its near edge has the moon on it
			c = hexc(0xc3d2f2)
		}
		f.c.putDot(iround(v.hx+rx*math.Cos(a)), iround(v.hy+ry*math.Sin(a)), c.rgb())
	}
	sx, sy := v.at(iceHand[0], iceHand[1])
	tx, ty := v.tip(st, T)
	line := hexc(0x8393b4)
	if st.event > 0 {
		c := st.eventClock()
		bend := clampF(c/iceBendIn, 0, 1)
		if r := c - iceLaunch; r > 0 {
			bend = math.Exp(-r/.9) * math.Cos(r*2.2)
		}
		ty += bend * math.Max(2.5, 3.5*v.k)
		if bend > .3 {
			line = hexc(0xf2f6ff)
		}
	}
	f.streak(tx+.5, ty/iceDotH, v.hx+.5, v.hy/iceDotH, line)
	lineTo(sx, sy/iceDotH, tx, ty/iceDotH, func(X, Y, _ int) { f.dot(X, Y, hexc(0xc98f55)) })
}

// iceFlyingFish is Enter's catch: out of the hole in an arc, to lie on the snow and fade.
func (f *flatArt) iceFlyingFish(v iceView, st ambientState) {
	if st.event <= 0 {
		return
	}
	air := st.eventClock() - iceLaunch
	if air < 0 {
		return
	}
	k := iceCatchOf(st)
	land, _, _ := v.landing(k)
	hy := v.hy / iceDotH
	if s := air / iceSplashIn; s < 1 {
		for i := 0; i < 16; i++ {
			dx := (hash01(i, 0x1CE4)*2 - 1) * 7
			if up := (18*s - 21*s*s) * (.4 + .6*hash01(i, 0x1CE5)); up > 0 {
				f.mote(v.hx+dx*(.4+s), hy-up, hexc(0xc8dcf4))
			}
		}
	}
	switch lie := air - iceFlight; {
	case lie < 0:
		s := air / iceFlight
		up := k.h * v.k / iceDotH
		a := math.Atan2(-4*up*(1-2*s)*iceDotH, math.Abs(land-v.hx))
		f.fishAt(v.hx+(land-v.hx)*s, hy-2-4*up*s*(1-s), a, v.dir, 0)
	case lie < iceLie+iceFadeOut:
		a := 0.0
		if lie < 1.8 {
			a = .5 * math.Sin(lie*5) * (1 - lie/1.8)
		}
		f.fishAt(land, hy-1, a, v.dir, math.Max(0, (lie-iceLie)/iceFadeOut))
	}
}
