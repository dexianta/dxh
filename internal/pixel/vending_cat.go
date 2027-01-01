package pixel

import "math"

// /pixel vending's cat. Every few minutes one comes out of the dark, climbs the cherry tree if
// there is one, and springs onto the machine, where it's warm. It sits there a while, looks about,
// washes, as often as not curls up, then stretches, jumps down and walks off. Enter has it look down
// to see who's buying.
//
// Like the rest of the scene it's a function of the clock: each vcatSlot seconds have at most one
// visit, and the slot's hash says when, which cat, and what it does up there. The same visit is
// drawn in blocks and in dots: all of it is laid out in the pixels of the blocks.

const (
	vcatSlot   = 210.0
	vcatVisit  = 80.0 // no visit takes longer
	vcatChance = .8
	vcatPace   = 18.0  // pixels a second, walking
	vcatPull   = 195.0 // gravity, the machine being 1.83 m tall: a leap takes as long as a cat's
	vcatClimbs = 16.0  // pixels a second, up the tree
	vcatReach  = 88.0  // how far from the machine the dark begins
)

// vcatPlace is the ground it has to cover, y down: the roof from x0 to x1, and the tree's trunk if
// there is one.
type vcatPlace struct {
	ground, roof, x0, x1 float64
	tree                 bool
	trunk                float64
	far                  float64 // where it comes from
	low                  bool    // there's no room for it over the machine: it sits beside it
	tight                bool    // nor beside it: it doesn't come
}

// vcatTall is how much room it needs over the machine.
const vcatTall = 14.0

// vcatNow is the cat at a moment: its middle at x, its feet at y.
type vcatNow struct {
	body, head, tail *flatSprite
	hx, hy           int // its head's top left, from its body's
	x, y             float64
	flip             bool // facing left
	turn             bool // only its head is turned the other way
	up               bool // it's settled
	down             bool // it's on the ground, its tail not over an edge
	which            int  // which cat it is
}

// vcatAt is the cat at the moment st, if it's there.
func vcatAt(g vcatPlace, st ambientState) (c vcatNow, ok bool) {
	sec := vendTime(st)
	slot := math.Floor(sec / vcatSlot)
	salt := st.mix(vendSalt + 200)
	h := func(k int) float64 { return hash01(int(slot)*64+k, salt) }
	if slot != 0 && h(0) >= vcatChance {
		return c, false
	}
	start := float64((vcatSlot - vcatVisit) * h(1))
	if slot == 0 {
		start = 12 + float64(20*h(1)) // the first comes soon
	}
	t := sec - float64(slot*vcatSlot) - start // what's left of it, as the visit goes on
	if t < 0 || g.low && g.tight {
		return c, false
	}
	c.which = int(3 * h(2))
	in := func(d float64) bool {
		if t < d {
			return true
		}
		t -= d
		return false
	}
	pose := func(s *flatSprite, x, y float64, flip bool) {
		c.body, c.x, c.y, c.flip = s, x, y, flip
	}
	walk := func(a, b, y float64) bool {
		if !in(math.Abs(b-a) / vcatPace) {
			return false
		}
		gone := float64(t * vcatPace)
		x := a + float64(math.Copysign(1, b-a)*gone)
		pose(&vcatWalk[int(gone/3)%len(vcatWalk)], float64(2*math.Round(x/2)), y, b < a)
		return true
	}
	leap := func(ax, ay, bx, by float64) bool {
		top := math.Min(ay, by) - 3
		rise, fall := math.Sqrt(2*(ay-top)/vcatPull), math.Sqrt(2*(by-top)/vcatPull)
		if !in(rise + fall) {
			return false
		}
		s, off := &vcatFall, t-rise
		if off < -.14 && by < ay {
			s = &vcatLeap
		}
		pose(s, lerpF(ax, bx, t/(rise+fall)), top+float64(float64(vcatPull/2*off)*off), bx < ax)
		return true
	}
	still := func(s *flatSprite, d, x, y float64, flip bool) bool {
		if !in(d) {
			return false
		}
		pose(s, x, y, flip)
		return true
	}

	climb := func(x, a, b float64) bool {
		if !in((a - b) / vcatClimbs) {
			return false
		}
		n := int(t * vcatClimbs / 3)
		pose(&vcatClimb, x, a-float64(3*n), n%2 == 1)
		return true
	}

	edge, foot := g.x1-8, g.x1+14
	from := foot // where it goes up
	if g.tree {
		from = float64(2 * math.Round(g.trunk/2))
		foot = from + 12
	}
	seat, base := float64(2*math.Round((g.x0+8+float64((g.x1-g.x0-18)*h(3)))/2)), g.roof
	stay := 20 + float64(30*h(4))
	if g.low {
		seat, base = float64(2*math.Round(g.x1/2))+14, g.ground
		if walk(g.far, seat, g.ground) {
			return c, true
		}
	} else {
		if walk(g.far, from, g.ground) || still(&vcatPerch, 1+float64(1.5*h(5)), from, g.ground, true) {
			return c, true
		}
		if in(.8) { // it makes ready
			pose(&vcatLow, from+float64(wrapMod(int(t*9), 2)), g.ground, true)
			return c, true
		}
		top := g.ground
		if g.tree {
			top = g.roof + 6
			if climb(from, g.ground, top) {
				return c, true
			}
		}
		if leap(from, top, edge, g.roof) || still(&vcatLow, .25, edge, g.roof, true) || walk(edge, seat, g.roof) {
			return c, true
		}
	}
	if in(stay) {
		pose(&vcatSit, seat, base, false)
		c.up, c.down = true, g.low
		c.head, c.hy, c.tail = &vcatHead, -vcatHead.h, &vcatTail[int(1.5+float64(1.49*sinOf(t*1.3)))]
		buying := vendRun(st) > .03 // it looks to see who
		if h(6) < .6 && t > .4*stay && t < stay-2 {
			c.body, c.head, c.hx, c.hy, c.tail = &vcatLump, &vcatHeadShut, 8, 0, nil
			if buying {
				c.head, c.hy = &vcatHead, -3
			} else if sinOf(t*1.6) > 0 {
				c.body = &vcatLumpUp
			}
			return c, true
		}
		beat := int(t / 2.8)
		do, late := h(10+beat), t-float64(2.8*float64(beat))
		switch {
		case buying:
			if !g.low {
				c.head = &vcatHeadDown
			}
		case late < .15 && do < .7:
			c.head = &vcatHeadShut
		case do < .22:
			c.head = &vcatHeadSide
		case do < .40:
			c.head, c.turn = &vcatHeadSide, true
		case do > .78 && t > 3:
			c.body, c.head = &vcatWash, &vcatHeadShut
			if wrapModF(late*1.6, 2) < 1 {
				c.head = &vcatHeadDown
			}
		}
		return c, true
	}
	if still(&vcatBow, 1.1, seat, base, false) {
		return c, true
	}
	if g.low {
		foot = seat
	} else if walk(seat, edge, g.roof) || still(&vcatLow, .5, edge, g.roof, false) ||
		leap(edge, g.roof, foot, g.ground) || still(&vcatLow, .2, foot, g.ground, false) {
		return c, true
	}
	return c, walk(foot, g.far, g.ground)
}

// each goes over its pixels, from its feet up and its middle out: x and y are theirs, b the letter.
// Once it has settled it's drawn on cells cellH pixels high, its feet row rows below the top of one
// (cellH 1: anywhere).
func (c *vcatNow) each(cellH, row int, f func(x, y int, b byte)) {
	part := func(s *flatSprite, x, y, foot int) { // (x, y) is s's top left, as if it faced right
		for j := range max(s.h, foot-y) {
			for i := range s.w {
				k := i
				if s == c.head && c.turn {
					k = s.w - 1 - i
				}
				if b := s.at(k, min(j, s.h-1)); b != 0 && b != ' ' && b != '.' {
					px := x + i
					if c.flip {
						px = -1 - px
					}
					f(px, y+j, b)
				}
			}
		}
	}
	w, top := c.body.w/4*2, -c.body.h
	if c.head == nil {
		part(c.body, -w, top, top)
		return
	}
	if c.hx == 0 { // sitting: its head's up by a whole cell, its body below however tall that makes it
		head := top + 2 + c.hy
		head -= wrapMod(row+head, cellH)
		if c.down {
			part(c.tail, w-1, -c.tail.h, -c.tail.h)
		} else {
			part(c.tail, w-1, -3, -3)
		}
		part(c.body, -w, top, top)
		part(c.head, -w, head, head)
		return
	}
	top -= wrapMod(row+top, cellH)
	part(c.body, -w, top, 0)
	part(c.head, c.hx-w, top+c.hy, top+c.hy)
}

// --- in blocks --------------------------------------------------------------------------

// vcatCoat is a cat's colours, by letter.
type vcatCoat [128]frgb

func newVcatCoat(c, h, d, w, v, e, k uint32) (o vcatCoat) {
	o['c'], o['h'], o['d'], o['w'], o['v'], o['e'], o['k'] = hexc(c), hexc(h), hexc(d), hexc(w), hexc(v), hexc(e), hexc(k)
	o['p'], o['n'] = hexc(0xf0a4a4), hexc(0xe38888)
	return o
}

var vcatCoats = [...]vcatCoat{
	newVcatCoat(0xd98f45, 0xf4b56c, 0xa8622c, 0xfff1de, 0xd8bda6, 0x2a2320, 0x4e2f1c), // ginger
	newVcatCoat(0xf1e6da, 0xfffaf0, 0xd9a566, 0xfffaf0, 0xd6c6c0, 0x3a2c2c, 0x6a4c48), // white and ginger
	newVcatCoat(0x7c8499, 0xa9b1c4, 0x555c72, 0xf2f4f8, 0xbac0d0, 0x23283a, 0x2b3144), // grey
}

func (v flatVendLayout) catPlace(f *flatArt, wx streetWeather) vcatPlace {
	g := vcatPlace{
		ground: float64(v.groundY), roof: float64(v.y0), x0: float64(v.x0), x1: float64(v.x1 + v.side),
		tree: v.tree.size > 0, trunk: v.tree.x,
	}
	if wx == weatherSnow { // in the snow lying there, not under it
		g.roof--
	}
	g.far = math.Max(math.Max(g.trunk, g.x1)+22, math.Min(v.lx+vcatReach, f.hi+12))
	g.low, g.tight = g.roof-vcatTall < f.top, f.hi < g.x1+22
	return g
}

func (v flatVendLayout) drawFlatCat(f *flatArt, wx streetWeather, st ambientState) {
	c, ok := vcatAt(v.catPlace(f, wx), st)
	if !ok {
		return
	}
	lit := clampF((vcatReach-math.Abs(c.x-v.lx))/40, 0, 1)
	x0, y0 := iround(c.x), iround(c.y)
	c.each(fineH, wrapMod(y0, fineH), func(x, y int, b byte) {
		if lit > .1 {
			f.dot(x0+x, y0+y, hexc(0x201f25).mix(vcatCoats[c.which][b], lit))
		}
	})
}

// --- in dots ----------------------------------------------------------------------------

// A pixel of the cat is this many dots: the machine is so much bigger in dots.
const vcatDotW, vcatDotH = 2, 2.75

var (
	vcatTones   = [...]tones{shades(3, 0xa8622c, 0xd98f45, 0xf4b56c), shades(3, 0xd9a566, 0xf1e6da, 0xfffaf0), shades(3, 0x555c72, 0x7c8499, 0xa9b1c4)}
	vcatWhite   = shades(2, 0xc8beb8, 0xfff4e6)
	matVcatNose = shade(0xe89090)
)

func (v vendLayout) drawCat(p *pen, an spaceAnchor, st ambientState) {
	_, hi := p.span(an)
	g := vcatPlace{
		ground: float64(v.y1+3) / vcatDotH, roof: float64(v.y0) / vcatDotH, x0: float64(v.x0) / vcatDotW, x1: float64(v.x1+vendSide) / vcatDotW,
	}
	lx := v.lx / vcatDotW
	g.far = math.Max(g.x1+22, math.Min(lx+vcatReach, hi/vcatDotW+12))
	g.low, g.tight = (g.roof-vcatTall)*vcatDotH < float64(p.top), hi/vcatDotW < g.x1+22
	c, ok := vcatAt(g, st)
	if !ok {
		return
	}
	lit := clampF((vcatReach-math.Abs(c.x-lx))/40, 0, 1)
	x0, y0 := vcatDotW*roundInt(c.x), float64(c.y*vcatDotH)
	c.each(1, 0, func(x, y int, b byte) {
		mat, ink := vcatTones[c.which].at(.5), inkLight
		switch b {
		case 'h':
			mat = vcatTones[c.which].at(1)
		case 'd':
			mat = vcatTones[c.which].at(0)
		case 'w':
			mat = vcatWhite.at(1)
		case 'v':
			mat = vcatWhite.at(0)
		case 'p', 'n':
			mat = matVcatNose
		}
		if lit < .6 {
			ink = inkNear
		}
		for dy := roundInt(y0 + float64(float64(y)*vcatDotH)); dy < roundInt(y0+float64(float64(y+1)*vcatDotH)); dy++ {
			for dx := range vcatDotW {
				at := x0 + vcatDotW*x + dx
				p.erase(at, dy)
				if b != 'e' && b != 'k' && iceDither(at, dy, 2*lit, vendSalt+201) {
					p.set(at, dy, ink, mat)
				}
			}
		}
	})
}
