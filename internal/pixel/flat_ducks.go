package pixel

import "math"

// /pixel ducks as a mixed scene: the water, the reeds and the ducks in 2×3 blocks, a few stars in
// dots.

func drawFlatDucks(mo *Motion, f *flatArt, _ spaceAnchor, st ambientState, _ HDOptions) {
	w, rows := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, w*rows), reuseMats(mo.hdBuf.dotMat, w*rows)
	dc := &dotCanvas{w: w, h: rows, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
	drawBackdropStars(dc, st.mix(1601), .0008)
	q := &mo.ducks
	q.begin(st.seed)
	cx, foot, half := yardPlace(f.lo, f.hi, f.top, f.bot, fineH)
	foot -= 6
	q.fit(half, f.hi-cx, f.bot-8-foot)
	shore := max(0, int(foot)-9)
	for i := shore * 4 / fineH * w; i < len(dc.ink); i++ {
		dc.ink[i], dc.mat[i] = inkNone, matNone
	}
	f.dots(dc)

	water := hexes(0x1d2126, 0x1e2830, 0x21323d, 0x284150, 0x325264, 0x4a6f82, 0x7da2b0)
	mo.hdBuf.lift = reuseFloats(mo.hdBuf.lift, f.c.w*f.c.h)
	lift := mo.hdBuf.lift // how much lighter ripples make the water
	q.ripples(func(x0, y0, x1, y1, by float64) {
		n := int(max(math.Abs(x1-x0), math.Abs(y1-y0))) + 1
		for k := 0; k <= n; k++ {
			u := float64(k) / float64(n)
			if x, y := int(cx+lerpF(x0, x1, u)), int(foot+lerpF(y0, y1, u)); x >= 0 && x < f.c.w && y >= shore && y < int(f.bot) {
				lift[y*f.c.w+x] = max(lift[y*f.c.w+x], float32(by))
			}
		}
	})
	T := math.Floor(q.t*2) / 2
	for y := shore; y < int(f.bot); y++ {
		for x := int(f.lo); x < int(f.hi); x++ {
			dx, dy := float64(x)-cx, float64(y)-foot
			l := q.light(dx, dy)
			e := l + .17*yardNoise(dx+T*.8, dy)
			if e < .13 {
				continue
			}
			k := min(int((e-.13)/.87*4.4), 3)
			// Low swells: thin lighter lines that come and go.
			if g := bhNoiseP(dx*.045+T*.12+4096, dy*.8+T*.05+4096, 1<<16, 67); g > .80 && l > .22 {
				k++
			}
			if u := float64(lift[y*f.c.w+x]) * min(1, l*2.2); u > .10 {
				k = min(k+1+int(u*2.3), len(water)-1)
			}
			f.dot(x, y, water[k])
		}
	}

	reed := hexes(0x232a27, 0x2f3a31, 0x40503d, 0x566948)
	for i := range 9 { // a few reeds on the far side
		x, y, tall, lean := q.reed(i)
		c := stepIn(reed, .25+.75*q.light(x, 8))
		for k := range int(tall) {
			u := float64(k) / tall
			f.dot(int(cx+x+lean*u*u), int(foot+y)-k, c)
		}
		if i%3 == 1 { // a bulrush
			for k := range 4 {
				f.dot(int(cx+x+lean), int(foot+y)-int(tall)-k+1, hexc(0x5c4030))
			}
		}
	}

	for i := range q.oats {
		if g := &q.oats[i]; g.age >= g.fly {
			f.dot(int(cx+g.x), int(foot+g.y), hexc(0xe6cf95))
		}
	}
	at := q.order()
	for _, i := range at { // what the water shows of them
		d := &q.ducks[i]
		s, h := d.pose()
		l := q.light(d.px, d.py)
		x0, y0 := int(cx+d.px)-s.w/4*2, int(foot+d.py)
		for j := range s.h / 3 {
			if (j+int(q.t*2.5))%3 == 2 && j > 0 {
				continue
			}
			for k := range s.w {
				m := k
				if d.face < 0 {
					m = s.w - 1 - k
				}
				if p := h[s.at(m, s.h-2-2*j)]; p != nil {
					f.dot(x0+k, y0+j, water[min(3, 1+int(l*2.6))].mix(p.c[len(p.c)/2], .30))
				}
			}
		}
	}
	for _, i := range at {
		d := &q.ducks[i]
		s, h := d.pose()
		f.animal(s, cx+d.px, foot+d.py, d.face < 0, h, .26+.46*q.light(d.px, d.py), 1)
	}
	for i := range q.oats {
		if g := &q.oats[i]; g.age < g.fly {
			x, y := g.at()
			f.dot(int(cx+x), int(foot+y), hexc(0xe6cf95))
		}
	}
}
