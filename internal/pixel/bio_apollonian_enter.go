package pixel

import (
	"math"
	"strconv"
)

// The apollonian scene's numerals (each big circle's curvature, faint, at its centre) and
// Enter's moment (one Descartes quadruple lit: the curvilinear triangle between three kissing
// circles, and the circle Descartes' theorem puts in it).

// apDigits is a 3×5 dot font: each row's three bits, left to right; 10 is the minus sign and
// 11 the two dots that stand for the leading digits too many to write.
var apDigits = [12][5]uint8{
	{7, 5, 5, 5, 7}, {2, 6, 2, 2, 7}, {7, 1, 7, 4, 7}, {7, 1, 7, 1, 7}, {5, 5, 7, 1, 1},
	{7, 4, 7, 1, 7}, {7, 4, 7, 5, 7}, {7, 1, 1, 1, 1}, {7, 5, 7, 5, 7}, {7, 5, 7, 1, 7},
	{0, 0, 7, 0, 0}, {0, 0, 0, 0, 5},
}

const (
	apNumMin      = 10.0 // circles this big (dots) show their curvature, faintly…
	apNumFull     = 13.0 // …and a shade clearer from here
	apNumBold     = 24.0 // in double-size figures from here, if they fit
	apNumMax      = 9    // the most glyphs written in one circle
	apTrailDigits = 6    // the last digits written of a curvature of ten digits or more
)

// apNumWidth is the width in dots of n glyphs at scale sc, measured across (in dots down).
func apNumWidth(n, sc int) float64 { return float64(float64((4*n-1)*sc) / apAspect) }

// apLabel is what circle c's numeral says at loop quadruple q, in at most n glyphs: the
// whole curvature up to nine digits, and beyond that '‥' and its last six (exact at any
// depth, from q.trail). ok is false if it doesn't fit.
func apLabel(c *apCircle, q *apQuad, n int) (string, bool) {
	k := c.label(q)
	if q.exact(&c.m) && k < 1e9 {
		t := apInt(k)
		return t, len(t) <= n
	}
	if k < 0 || n < apTrailDigits+1 {
		return "", false
	}
	t := strconv.FormatInt(q.trail(&c.m)+apTrailMod, 10) // a leading 1 keeps the zeros
	return ":" + t[len(t)-apTrailDigits:], true
}

// numeral writes circle d's curvature at its centre, faintly, if it fits inside the circle and
// the frame (a numeral is written whole or not at all). bright is Enter's flare.
func (p *apPainter) numeral(d *apDrawn, q *apQuad, bright bool) {
	if d.outside || (d.r < apNumMin && !(bright && d.r >= 6)) {
		return
	}
	sc := 1
	if d.r >= apNumBold || (bright && d.r >= 12) {
		sc = 2
	}
	var txt string
	for ; sc >= 1; sc-- {
		n := min(apNumMax, int((float64(0.9*d.r*apAspect)/float64(sc)+1)/4))
		if t, ok := apLabel(&d.c, q, n); ok && apNumWidth(len(t), sc) <= float64(0.9*d.r) {
			txt = t
			break
		}
	}
	if txt == "" {
		return
	}
	wd := (4*len(txt) - 1) * sc
	x0 := int(math.Floor(d.x - float64(wd)/2 + 0.5))
	y0 := int(math.Floor(d.y - float64(5*sc)/2 + 0.5))
	for _, pt := range [4][2]int{{x0, y0}, {x0 + wd - 1, y0}, {x0, y0 + 5*sc - 1}, {x0 + wd - 1, y0 + 5*sc - 1}} {
		if !p.solid(pt[0], pt[1]) {
			return
		}
	}
	ink, mat := inkFar, matApNumeral
	if d.r < apNumFull {
		mat = matApDust
	}
	if bright {
		ink, mat = inkLight, matApGlow
	}
	for i, ch := range txt {
		g := 11
		switch {
		case ch >= '0' && ch <= '9':
			g = int(ch - '0')
		case ch == '-':
			g = 10
		}
		for row := 0; row < 5; row++ {
			for col := 0; col < 3; col++ {
				if apDigits[g][row]&(4>>col) == 0 {
					continue
				}
				for dy := 0; dy < sc; dy++ {
					for dx := 0; dx < sc; dx++ {
						x, y := x0+(i*4+col)*sc+dx, y0+row*sc+dy
						if bright {
							p.over(x, y, ink, mat)
						} else {
							p.put(x, y, ink, mat)
						}
					}
				}
			}
		}
	}
}

// place maps a circle of the gasket into view (ok false if it is too big or small to draw).
func (p *apPainter) place(c *apCircle) (apDrawn, bool) {
	o, r, flip := p.fr.v.circle(c.centre(), c.radius())
	if r < 0.5 || r > 1e6 {
		return apDrawn{}, false
	}
	x, y := p.fr.dots(o)
	return apDrawn{x: x, y: y, r: r, c: *c, outside: (c.k < 0) != flip}, true
}

// angleOf is the angle round drawn circle d of the plane point z.
func (p *apPainter) angleOf(d *apDrawn, z apZ) float64 {
	tx, ty := p.fr.dots(p.fr.v.at(z))
	dx, dy := (tx-d.x)/apAspect, d.y-ty
	l := math.Sqrt(float64(dx*dx) + float64(dy*dy))
	if l == 0 {
		return 0
	}
	return apAtan2(dy/l, dx/l)
}

// side is the arc of circle x that bounds the gap: from where it touches y to where it
// touches z, the way round that passes the gap's circle e.
func (p *apPainter) side(x, y, z *apCircle, e *apDrawn) (apDrawn, float64, float64, bool) {
	d, ok := p.place(x)
	if !ok {
		return d, 0, 0, false
	}
	a0, a1 := p.angleOf(&d, apTouch(x, y)), p.angleOf(&d, apTouch(x, z))
	span := wrapModF(a1-a0, 2*math.Pi)
	// The midpoint of the counter-clockwise arc; if e is nearer the other one, go clockwise.
	ms, mc := mbSinCos(a0 + span/2)
	mx, my := d.x+float64(apAspect*float64(d.r*mc)), d.y-float64(d.r*ms)
	ox, oy := d.x-float64(apAspect*float64(d.r*mc)), d.y+float64(d.r*ms)
	near := float64((mx-e.x)*(mx-e.x)) + float64((my-e.y)*(my-e.y))
	far := float64((ox-e.x)*(ox-e.x)) + float64((oy-e.y)*(oy-e.y))
	if far < near {
		span -= 2 * math.Pi
	}
	return d, a0, span, true
}

// enter is Enter's moment, over its 18 ticks (2 s): the curvilinear triangle between three
// kissing circles is drawn in gold from its corners, its corners spark, and the circle
// Descartes' theorem puts in it is traced round in light with its curvature written large;
// then the light withdraws the way it came, and the picture is as it was.
func (p *apPainter) enter(st ambientState, f float64, q *apQuad) {
	g, ok := apEnterGapFor(st, apEventStart(st, f))
	if !ok {
		return
	}
	age := float64(st.eventAge())
	e, ok := p.place(&g.e)
	if !ok {
		return
	}
	// How much of each stroke is drawn: it grows from its start, then withdraws into its end.
	stroke := func(on0, on1, off0, off1 float64) (float64, float64) {
		return mbSmooth(off0, off1, age), mbSmooth(on0, on1, age)
	}
	// The triangle's sides, each from both of its corners towards its middle.
	lo, hi := stroke(0, 5, 11, 16)
	sides := [3][3]*apCircle{{&g.a, &g.b, &g.c}, {&g.b, &g.c, &g.a}, {&g.c, &g.a, &g.b}}
	for _, sd := range sides {
		if hi <= lo {
			break
		}
		d, a0, span, ok := p.side(sd[0], sd[1], sd[2], &e)
		if !ok {
			continue
		}
		pts := p.outlineArc(&d, apSteps(d.r, math.Abs(span)), a0, span)
		n := len(pts)
		for i, pt := range pts {
			u := math.Min(float64(i), float64(n-1-i)) / math.Max(1, float64(n-1)/2) // 0 at a corner, 1 mid-side
			if u < lo || u > hi {
				continue
			}
			p.over(pt.x, pt.y, inkLight, matApGold)
		}
	}
	// The corners, where the circles kiss.
	if age >= 3 && age < 13 {
		for _, pr := range [3][2]*apCircle{{&g.a, &g.b}, {&g.b, &g.c}, {&g.c, &g.a}} {
			tx, ty := p.fr.dots(p.fr.v.at(apTouch(pr[0], pr[1])))
			x, y := int(math.Floor(tx)), int(math.Floor(ty))
			p.over(x, y, inkLight, matApGlow)
			if age >= 4 && age < 11 {
				for _, o := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
					p.over(x+o[0], y+o[1], inkLight, matApGold)
				}
			}
		}
	}
	// The new circle, traced round from its top (per Enter, from anywhere round it, either
	// way: variety), and its curvature.
	lo, hi = stroke(4, 10, 12, 17.5)
	if hi > lo {
		from, way := math.Pi/2, 2*math.Pi
		if st.seed != 0 {
			from += float64(math.Pi * st.vary(0x2A03, st.eventKey()))
			if st.chance(0x2A04, st.eventKey(), 0.5) {
				way = -way
			}
		}
		pts := p.outlineArc(&e, apSteps(e.r, 2*math.Pi), from, way)
		n := float64(max(1, len(pts)-1))
		for i, pt := range pts {
			if u := float64(i) / n; u >= lo && u <= hi {
				p.over(pt.x, pt.y, inkLight, matApGlow)
			}
		}
	}
	if age >= 8 && age < 15 {
		p.numeral(&e, q, true)
	}
}
