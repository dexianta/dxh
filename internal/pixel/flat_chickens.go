package pixel

// /pixel chickens as a mixed scene: the yard, the fence and the birds in 2×3 blocks, a few stars
// and the rooster's breath in dots.

// birdCoat is a bird's colours, each from shade to light.
type birdCoat struct{ neck, body, wing, tail []frgb }

func hexes(c ...uint32) (r []frgb) {
	for _, v := range c {
		r = append(r, hexc(v))
	}
	return r
}

var birdCoats = []birdCoat{
	{hexes(0x5a4f50, 0x988878, 0xcdb795, 0xf2deb6, 0xfff4d8), hexes(0x4b4249, 0x7d7069, 0xb5a187, 0xdfc9a1, 0xfaeac6), hexes(0x453c44, 0x6f635f, 0xa08d78, 0xc9b38e, 0xe6d2aa), hexes(0x453c44, 0x6f635f, 0xa08d78, 0xc9b38e, 0xe6d2aa)},
	{hexes(0x4a2a22, 0x81462a, 0xb86c35, 0xe09a4e, 0xf6c27c), hexes(0x351f1f, 0x5c3124, 0x8a4929, 0xb56a35, 0xd98f4a), hexes(0x2b1a1c, 0x482720, 0x6c3824, 0x8f4f2b, 0xb06a38), hexes(0x1c1519, 0x2c1f20, 0x432a25, 0x5a372a, 0x744933)},
	{hexes(0x2c2932, 0x4a454c, 0x716a69, 0x9d938a, 0xc6baa9), hexes(0x211f28, 0x36323b, 0x544e54, 0x786f6d, 0x9c9187), hexes(0x1c1a23, 0x2c2932, 0x423d44, 0x5e5759, 0x7b7270), hexes(0x18171e, 0x211f28, 0x302d35, 0x433e44, 0x595256)},
	{hexes(0x3c2622, 0x6e4126, 0xa8692c, 0xd89b3f, 0xf2c469), hexes(0x20181c, 0x35211f, 0x542d22, 0x773f28, 0x985632), hexes(0x2a1a1c, 0x4c2420, 0x7a3325, 0xa3482c, 0xc26238), hexes(0x12171b, 0x192629, 0x213b39, 0x2f5850, 0x4d7f6e)},
}

// bird draws a bird with its feet at (x, y), the light falling on it from the upper left.
func (f *flatArt) bird(s *flatSprite, x, y float64, flip bool, coat *birdCoat, lit float64) {
	x0, y0 := int(x)-s.w/4*2, int(y)-s.h
	cw, ch := s.w/2, s.h/3
	for j := range s.h {
		for i := range s.w {
			k := i
			if flip {
				k = s.w - 1 - i
			}
			b := s.at(k, j)
			if b == '.' {
				continue
			}
			// It's round: lighter towards the light and on top, darker beneath, a cell at a time.
			u, v := (float64(i/2)+.5)/float64(cw)*2-1, (float64(j/3)+.5)/float64(ch)*2-1
			up := clampF(.35-float64(.75*u)-float64(1.05*v), -1.3, 1.1)
			tone := func(p []frgb, up float64) frgb {
				return p[int(clampF(lit*float64(len(p))+up, 0, float64(len(p)-1)))]
			}
			var c frgb
			switch b {
			case 'h':
				c = tone(coat.neck, up*.8+.2)
			case 'b':
				c = tone(coat.body, up)
			case 'w':
				c = tone(coat.wing, up)
			case 'v':
				c = tone(coat.wing, up-.9)
			case 't', 'g':
				c = tone(coat.tail, up)
			case 'T', 'G':
				c = tone(coat.tail, up-1.1)
			case 'H':
				c = tone(coat.neck, up*.8-.6)
			case 'c', 'r':
				c = tone([]frgb{hexc(0x4a1c22), hexc(0x842a2a), hexc(0xd44c3e), hexc(0xe4584a)}, up*.5+.3)
			case 'k', 'l':
				c = tone([]frgb{hexc(0x4c3627), hexc(0xa0703a), hexc(0xbd8640), hexc(0xe2ae58)}, up*.3+.2)
			case 'e':
				c = hexc(0x120f14)
			}
			f.dot(x0+i, y0+j, c)
		}
	}
}

// stepIn is a colour from a ramp, in clean steps.
func stepIn(p []frgb, t float64) frgb {
	return p[min(int(clampF(t, 0, 1)*float64(len(p))), len(p)-1)]
}

// yardNoise breaks up the edges of the light on the ground.
func yardNoise(x, y float64) float64 { return bhNoiseP(x*.07+4096, y*.55+4096, 1<<16, 61) - .5 }

func drawFlatChickens(mo *Motion, f *flatArt, _ spaceAnchor, st ambientState, _ HDOptions) {
	w, rows := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, w*rows), reuseMats(mo.hdBuf.dotMat, w*rows)
	dc := &dotCanvas{w: w, h: rows, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
	drawBackdropStars(dc, st.mix(1601), .0008)

	q := &mo.yard
	q.begin(st.seed)
	cx, foot, half := yardPlace(f.lo, f.hi, f.top, f.bot, fineH)
	q.fit(half, clampF(f.bot-4-foot, yardFar+6, yardNear))
	for i := int(foot*4/fineH) * w; i < len(dc.ink); i++ { // no stars on the ground
		dc.ink[i], dc.mat[i] = inkNone, matNone
	}
	f.dots(dc)

	soil := hexes(0x221f20, 0x2c2523, 0x3b2f27, 0x4e3c2c)
	for y := int(foot); y < int(f.bot); y++ {
		for x := int(f.lo); x < int(f.hi); x++ {
			dx, dy := float64(x)-cx, float64(y)-foot
			if l := q.light(dx, dy) + .17*yardNoise(dx, dy); l >= .13 {
				f.dot(x, y, soil[min(int((l-.13)/.87*4.4), 3)])
			}
		}
	}
	for i := range 22 { // straws
		x, y := (hash01(i, 71)-.5)*2.4*q.half, 3+q.near*hash01(i, 72)
		if l := q.light(x, y); l > .2 {
			for k := range 2 + i%3 {
				f.dot(int(cx+x)+k, int(foot+y), stepIn(hexes(0x40342a, 0x5f4b32, 0x7d6340), l*.95))
			}
		}
	}
	for i := -8; i <= 8; i++ { // the fence
		x := int(cx) + 22*i
		wood := stepIn(hexes(0x25222a, 0x352c2d, 0x55422f, 0x7a5b3a), q.light(float64(22*i), 8)*.95)
		if float64(x) < f.lo+10 || float64(x) > f.hi-8 {
			continue
		}
		for y := int(foot) - 13 + (i*i+8)%3/2; y <= int(foot); y++ {
			f.dot(x, y, wood)
			f.dot(x+1, y, wood)
		}
		if float64(x+22) > f.hi-8 {
			continue
		}
		for k := 2; k < 22; k++ {
			f.dot(x+k, int(foot)-9, wood.mul(.72))
			f.dot(x+k, int(foot)-4, wood.mul(.72))
		}
	}

	kernel := func(g *corn, l float64) frgb {
		return hexes(0xb98a3a, 0xe0b04c, 0xf7d777)[min(int(l*2+hash01(g.id, 91)*1.4), 2)]
	}
	for i := range q.grain {
		if g := &q.grain[i]; g.down() {
			f.dot(int(cx+g.x), int(foot+g.y), kernel(g, q.light(g.x, g.y)))
		}
	}
	order := q.order()
	for _, i := range order { // their shadows first, on the ground
		b := &q.birds[i]
		for k := -6.0; k < 14; k++ {
			for d := -1.0; d <= 0; d++ {
				if x := b.px + k; q.light(x, b.py) > .17 && (d < 0 || k > -4 && k < 12) {
					f.dot(int(cx+x), int(foot+b.py+d), hexc(0x1d191b))
				}
			}
		}
	}
	for _, i := range order {
		b := &q.birds[i]
		x, y := cx+b.px, foot+b.py
		f.bird(b.pose(), x, y, b.face < 0, &birdCoats[b.coat], .20+.56*q.light(b.px, b.py))
		if b.kicks() { // the dirt it kicks up
			for k := range 3 {
				f.dot(int(x-b.face*(11+3*float64(k)+2*hash01(k, 95))), int(y)-1-int(3*hash01(k+int(b.age/.44)*3, 96)), hexc(0x5f4b32))
			}
		}
		if b.doing == birdCrows && b.age > 1 { // his breath in the cold
			for k := range 30 {
				if a := (b.age - 1 - .035*float64(k)) / 1.2; a > 0 && a < 1 {
					f.mote(x+b.face*(13+26*a+4*hash01(k, 81)), y-20-8*a+6*(hash01(k, 82)-.5)*(.5+2.4*a), hexc(0xcfc6c0).mul(1-.75*a))
				}
			}
		}
	}
	for i := range q.grain { // the corn in the air
		if g := &q.grain[i]; !g.down() {
			x, y := g.at()
			f.dot(int(cx+x), int(foot+y), kernel(g, .8))
		}
	}
}
