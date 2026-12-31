package pixel

import "math"

// /pixel sheep as a mixed scene: the hill and everyone on it in 2×3 blocks, a few stars in dots.

func drawFlatSheep(mo *Motion, f *flatArt, _ spaceAnchor, st ambientState, _ HDOptions) {
	w, rows := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, w*rows), reuseMats(mo.hdBuf.dotMat, w*rows)
	dc := &dotCanvas{w: w, h: rows, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
	drawBackdropStars(dc, st.mix(1601), .0008)
	q := &mo.fold
	q.begin(st.seed)
	cx, foot, half := yardPlace(f.lo, f.hi, f.top, f.bot, fineH)
	q.fit(half, f.hi-cx, f.bot-5-foot)
	crest := func(x int) int { return int(math.Round(foot + hillAt(float64(x)-cx))) }
	for x := int(f.lo); x < int(f.hi); x++ {
		for y := crest(x) * 4 / fineH; y < rows; y++ {
			if x >= 0 && x < w && y >= 0 {
				dc.ink[y*w+x], dc.mat[y*w+x] = inkNone, matNone
			}
		}
	}
	f.dots(dc)

	grass := hexes(0x1f2321, 0x252c28, 0x2d3831, 0x37463a, 0x435444)
	for x := int(f.lo); x < int(f.hi); x++ {
		top := crest(x)
		for y := top; y < int(f.bot); y++ {
			dx, dy := float64(x)-cx, float64(y-top)
			l := q.light(dx, dy) + .16*yardNoise(dx, dy)
			if l < .13 {
				continue
			}
			f.dot(x, y, grass[min(int((l-.13)/.87*5.2), 4)])
		}
		if l := q.light(float64(x)-cx, 6) + .1*yardNoise(float64(x)-cx, 0); l > .42 { // the crest catches the light, and the grass on it
			f.dot(x, top, stepIn(hexes(0x252c28, 0x37463a, 0x4b5f4b, 0x61775a), l*1.1))
			if hash01(x, 601) < .22 {
				f.dot(x, top-1, stepIn(hexes(0x252c28, 0x37463a, 0x4b5f4b), l*1.1))
			}
		}
	}
	for i := range 46 { // tufts
		x, y := (hash01(i, 611)-.5)*2.5*q.half, 4+(q.near+4)*hash01(i, 612)
		if l := q.light(x, y); l > .2 {
			c := stepIn(hexes(0x37463a, 0x4b5f4b, 0x5d7257), l*.95)
			X, Y := int(cx+x), crest(int(cx+x))+int(y)
			f.dot(X, Y, c)
			f.dot(X+1, Y-1, c)
			if i%3 == 0 {
				f.dot(X+3, Y, c)
			}
		}
	}

	at := func(i int) (px, py float64) {
		if i < 0 {
			return q.dog.px, q.dog.py
		}
		return q.flock[i].px, q.flock[i].py
	}
	all := q.order()
	for _, i := range all { // their shadows
		px, py := at(i)
		for k := -7.0; k < 14; k++ {
			for d := -1.0; d <= 0; d++ {
				if x := px + k; q.light(x, py-hillAt(x)) > .17 && (d < 0 || k > -5 && k < 12) {
					f.dot(int(cx+x), int(foot+py+d), hexc(0x1a1f1d))
				}
			}
		}
	}
	for _, i := range all {
		px, py := at(i)
		l := .24 + .46*q.light(px, py-hillAt(px))
		if i < 0 {
			f.animal(q.dog.pose(), cx+px, foot+py, q.dog.face < 0, &dogHide, l+.08, 1)
			continue
		}
		e, h := &q.flock[i], &sheepHide
		if e.black {
			h = &blackSheep
		}
		f.animal(e.pose(), cx+px, foot+py, e.face < 0, h, l, 1)
	}
}
