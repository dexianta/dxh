package pixel

import "math"

// /pixel ducks as a mixed scene: the water, the reeds and the ducks in 2×3 blocks, a few stars in
// dots.
//
// The water is drawn a terminal cell at a time, as long flat runs of a few blues: its neighbours'
// colours are close, and a cell with more than two of them turns to mud. Ripples and glints are
// thin lines along the bottom of a cell.

var (
	poolBlues = hexes(0x1d2126, 0x1e2830, 0x21323d, 0x284150, 0x325264, 0x4a6f82, 0x7da2b0)
	// How far from the middle of the pool each blue reaches, the darkest first.
	poolReach = [...]float64{1.22, .93, .70, .46}
	reedGreen = hexes(0x2b3530, 0x37453a, 0x485a43, 0x5f7350)
)

// poolLevel is which blue the water is, in cell row j (from the pool's far edge) at x, -1 for none.
// The edges are ragged, each row's its own, and rock gently.
func (q *duckPond) poolLevel(x float64, j int) int {
	dy := (float64(3*j) + 1.5 - float64(.525*q.near)) / (.575 * q.near)
	wide := q.half * 1.12
	side := 0
	if x < 0 {
		side = 1
	}
	for k := len(poolReach) - 1; k >= 0; k-- {
		// (between an ellipse and something squarer: a small pool is no diamond)
		r := poolReach[k]
		in := float64(r*r) - float64(dy*dy)
		at := j*16 + k*2 + side
		rough := float64((hash01(at, 9711)-.5)*.24) + float64(.012*math.Sin(float64(q.t*.5)+float64(6.28*hash01(at, 9712))))
		if in <= 0 { // just past its end: a last streak or two
			if in > -.22 && math.Abs(x-float64(wide*(hash01(j*8+k, 9713)-.5)*.5)) < wide*(.10+float64(.10*hash01(j*8+k, 9714))) {
				return k
			}
			continue
		}
		reach := float64(.5*math.Sqrt(in)) + float64(.5*math.Sqrt(math.Sqrt(in*(float64(r*r)+float64(dy*dy)))))
		if math.Abs(x) < wide*(reach+rough*min(1, reach*2)) {
			return k
		}
	}
	return -1
}

func drawFlatDucks(mo *Motion, f *flatArt, _ spaceAnchor, st ambientState, _ HDOptions) {
	w, rows := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, w*rows), reuseMats(mo.hdBuf.dotMat, w*rows)
	dc := &dotCanvas{w: w, h: rows, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
	drawBackdropStars(dc, st.mix(1601), .0008)
	q := &mo.ducks
	q.begin(st.seed)
	f.side = false // the pool ends before the text by itself
	cx, foot, half, near := pondPlace(f.lo, f.hi, f.top, f.bot, fineH)
	q.fit(half, f.hi-cx, near)
	shore := max(0, int(foot)-6)
	for i := shore * 4 / fineH * w; i < len(dc.ink); i++ {
		dc.ink[i], dc.mat[i] = inkNone, matNone
	}
	f.dots(dc)

	// How much lighter ripples make each cell.
	cw, ch := f.c.w/fineW+1, f.c.h/fineH+1
	mo.hdBuf.lift = reuseFloats(mo.hdBuf.lift, cw*ch)
	lift := mo.hdBuf.lift
	q.ripples(func(x0, y0, x1, y1, by float64) {
		n := int(max(math.Abs(x1-x0), math.Abs(y1-y0))) + 1
		for k := 0; k <= n; k++ {
			u := float64(k) / float64(n)
			if x, y := int(cx+lerpF(x0, x1, u))/fineW, int(foot+lerpF(y0, y1, u))/fineH; x >= 0 && x < cw && y >= 0 && y < ch {
				lift[y*cw+x] = max(lift[y*cw+x], float32(by))
			}
		}
	})
	blue := func(x, y int) int { return q.poolLevel(float64(x/fineW*fineW)+1-cx, (y-int(foot)+300)/fineH-100) }
	for y := shore; y < int(f.bot); y += fineH {
		j := (y-int(foot)+300)/fineH - 100
		for x := int(f.lo) / fineW * fineW; x < int(f.hi); x += fineW {
			k := blue(x, y)
			if k < 0 {
				continue
			}
			thin := k // the line along the bottom of the cell
			if g := q.glint(float64(x)-cx, j, k); g > 0 {
				thin = k + g
			}
			if u := lift[y/fineH*cw+x/fineW]; u > .12 {
				thin = max(thin, min(k+1+int(u*2.2), len(poolBlues)-1))
			}
			for i := range fineW * fineH {
				c := poolBlues[k]
				if i/fineW == fineH-1 {
					c = poolBlues[thin]
				}
				f.dot(x+i%fineW, y+i/fineW, c)
			}
		}
	}
	q.drawReeds(f, cx, foot, blue)

	oat := hexc(0xe6cf95)
	for i := range q.oats {
		if g := &q.oats[i]; g.age >= g.fly {
			f.dot(int(cx+g.x), int(foot+g.y), oat)
		}
	}
	at := q.order()
	for _, i := range at { // what the water shows of them, and the water round them
		d := &q.ducks[i]
		s, h := d.pose()
		x0, y0 := int(cx+d.px)-s.w/4*2, int(foot+d.py)
		for j := range fineH {
			for k := range s.w {
				m := k
				if d.face < 0 {
					m = s.w - 1 - k
				}
				if p := h[s.at(m, s.h-1-j)]; p != nil {
					if b := blue(x0+k, y0+j); b >= 0 {
						f.dot(x0+k, y0+j, poolBlues[b].mix(p.c[len(p.c)/2], .30))
					}
				}
			}
		}
		from, to := s.w, 0
		for k := range s.w {
			m := k
			if d.face < 0 {
				m = s.w - 1 - k
			}
			if s.at(m, s.h-2) != '.' {
				from, to = min(from, k), k+1
			}
		}
		for k := from - 3; k < to+3; k++ {
			if b := blue(x0+k, y0-1); b >= 0 {
				f.dot(x0+k, y0-1, poolBlues[min(b+2, len(poolBlues)-1)])
			}
		}
	}
	for _, i := range at {
		d := &q.ducks[i]
		s, h := d.pose()
		f.animal(s, cx+d.px, foot+d.py, d.face < 0, h, .34+.40*q.light(d.px, d.py), 1)
	}
	for i := range q.oats {
		if g := &q.oats[i]; g.age < g.fly {
			x, y := g.at()
			f.dot(int(cx+x), int(foot+y), oat)
		}
	}
}

// glint is how much lighter a line of light makes the bottom of the cell at x in row j, where the
// water is blue k: a few come and go, more of them towards the middle.
func (q *duckPond) glint(x float64, j, k int) int {
	if k < 1 {
		return 0
	}
	const slot = 34.0
	i := int(math.Floor((x + 340 + float64(17*float64(j&1))) / slot))
	at := (j+64)*64 + i
	if hash01(at, 9715) > .16+float64(.13*float64(k)) {
		return 0
	}
	u := math.Mod(float64(q.t*.11)+hash01(at, 9716), 1) * 1.6
	if u >= 1 {
		return 0
	}
	long := math.Sin(math.Pi*u) * (3 + float64(9*hash01(at, 9717)))
	mid := slot*(float64(i)+.5) - 340 - float64(17*float64(j&1)) + float64(8*(hash01(at, 9718)-.5))
	if math.Abs(x+1-mid) >= long {
		return 0
	}
	return 1
}

// drawReeds puts a few reeds on the far side, each a straight stalk in every cell row: one that
// slants through a cell breaks up.
func (q *duckPond) drawReeds(f *flatArt, cx, foot float64, blue func(x, y int) int) {
	for i := range q.reeds() {
		x, y, tall, lean := q.reed(i)
		c := stepIn(reedGreen, .2+.8*hash01(i, 705))
		base := int(foot) + fineH*int(math.Round(y/fineH))
		top := 0
		for k := range int(tall) {
			u := float64(k/fineH*fineH) / tall
			top = int(cx + x + lean*u*u)
			f.dot(top, base-1-k, c)
		}
		if i%3 == 1 { // a bulrush
			head, hx := base-int(tall)/fineH*fineH, top/fineW*fineW
			for k := range 5 {
				for j := range fineW {
					f.dot(hx+j, head-k, hexc(0x6b4632))
				}
			}
			f.dot(top, head-5, c)
		}
		for k := range 5 {
			if b := blue(int(cx+x), base+k); b >= 0 {
				f.dot(int(cx+x), base+k, poolBlues[b].mix(c, .34))
			}
		}
	}
}
