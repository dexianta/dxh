package pixel

import "math"

// /pixel sparrows as a mixed scene: the wire and the sparrows in 2×3 blocks, a few stars in dots.

func drawFlatSparrows(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, _ HDOptions) {
	w, rows := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, w*rows), reuseMats(mo.hdBuf.dotMat, w*rows)
	dc := &dotCanvas{w: w, h: rows, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
	drawBackdropStars(dc, st.mix(1601), .0008)
	f.dots(dc)
	q := &mo.wire
	q.begin(st.seed)
	cx, base := 2*math.Round((f.lo+f.hi)/4), 3*math.Round((f.top+f.h()*.55)/3)
	q.fit((f.hi-f.lo)/2, f.hi-an.cards*.5-cx, base-f.top-26)
	for x := int(f.lo); x < int(f.hi); x++ {
		dx := float64(x) - cx
		l := math.Exp(-dx * dx / (q.half * q.half * .5))
		f.dot(x, int(math.Round(base+q.at(dx))), stepIn(hexes(0x2c2a2e, 0x3d3a3e, 0x514d50, 0x66605f), .15+.85*l))
	}
	for _, flying := range []bool{false, true} {
		for i := range q.birds {
			b := &q.birds[i]
			if (b.doing >= sparFlies) != flying {
				continue
			}
			lit := .42 + .22*math.Exp(-b.px*b.px/(q.half*q.half*.6))
			if flying {
				f.animal(b.pose(), cx+b.px, base+b.py, b.face < 0, &sparrowHide, lit, .8)
				continue
			}
			y := base + b.py
			if b.hops != 0 && b.hop > .08 {
				y -= 1
			}
			f.animal(b.pose(), cx+b.px, y, b.face < 0, &sparrowHide, lit, 1)
		}
	}
}
