package pixel

import "math"

// /pixel sparrows as a mixed scene: the sparrows in 2×3 blocks, the wire and a few stars in
// dots.

func drawFlatSparrows(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, _ HDOptions) {
	w, rows := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, w*rows), reuseMats(mo.hdBuf.dotMat, w*rows)
	dc := &dotCanvas{w: w, h: rows, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
	drawBackdropStars(dc, st.mix(1601), .0008)
	q := &mo.wire
	q.begin(st.seed)
	cx, base, right, aloft := wirePlace(f.lo, f.hi, f.top, f.bot, an.cards*.5, fineH)
	q.fit((f.hi-f.lo)/2, right, aloft)
	f.side = false // they keep clear of the text by themselves
	// The wire is a row of dots: in blocks it would be as thick as a sparrow's leg is long, and
	// break up where it slopes. It thins out towards the text.
	for x := int(f.lo); x < int(f.hi); x++ {
		if from := x - int(f.lo); from < 8 && x%4 != 0 || from < 20 && x%2 != 0 {
			continue
		}
		dx := float64(x) - cx
		y := int(math.Floor((base + q.at(dx)) * 4 / 3))
		if y < 0 || y >= rows {
			continue
		}
		dc.clear(x, y)
		dc.use(toneWire.at(.2 + .8*math.Exp(-dx*dx/(q.half*q.half*.5))))
		dc.set(x, y, inkLight)
	}
	f.dots(dc)
	for _, flying := range []bool{false, true} {
		for i := range q.birds {
			b := &q.birds[i]
			if (b.doing >= sparFlies) != flying {
				continue
			}
			lit := .42 + .22*math.Exp(-b.px*b.px/(q.half*q.half*.6))
			if flying {
				// On whole cells, or its colours run together.
				f.animal(b.pose(), cx+2*math.Round(b.px/2), base+3*math.Round(b.py/3), b.face < 0, &sparrowHide, lit, .8)
				continue
			}
			f.animal(b.pose(), cx+b.px, base+b.py, b.face < 0, &sparrowHide, lit, 1)
		}
	}
}
