package pixel

import "math"

// The apollonian scene's numerals (each big circle's curvature, faint, at its centre) and
// Enter's moment (a Descartes quadruple lit, the mirror between its gap and the circle beyond,
// and the circle the quadruple generates).

// apDigits is a 3×5 dot font: each row's three bits, left to right; 10 is the minus sign.
var apDigits = [11][5]uint8{
	{7, 5, 5, 5, 7}, {2, 6, 2, 2, 7}, {7, 1, 7, 4, 7}, {7, 1, 7, 1, 7}, {5, 5, 7, 1, 1},
	{7, 4, 7, 1, 7}, {7, 4, 7, 5, 7}, {7, 1, 1, 1, 1}, {7, 5, 7, 5, 7}, {7, 5, 7, 1, 7},
	{0, 0, 7, 0, 0},
}

const (
	apNumMin  = 9.0  // circles this big (dots) start showing their curvature…
	apNumFull = 11.5 // …fully from here
	apNumBold = 36.0 // and in double-size figures from here, if they fit
)

// numeral writes circle d's curvature at its centre, faintly, if it fits (and is exact). The
// figures gather dot by dot as the circle grows past apNumMin.
func (p *apPainter) numeral(d *apDrawn, q *apQuad, bright int) {
	if d.r < apNumMin || !q.exact(&d.c.m) {
		return
	}
	if p.faint(int(d.x), int(d.y)) {
		return
	}
	txt := apInt(d.c.label(q))
	sc := 1
	width := func(sc int) float64 { return float64(float64((4*len(txt)-1)*sc) / apAspect) }
	if d.r >= apNumBold && width(2) <= float64(0.95*d.r) {
		sc = 2
	}
	if width(sc) > float64(1.05*d.r) {
		return
	}
	dens := mbSmooth(apNumMin, apNumFull, d.r)
	wd := (4*len(txt) - 1) * sc
	x0 := int(math.Floor(d.x - float64(wd)/2 + 0.5))
	y0 := int(math.Floor(d.y - float64(5*sc)/2 + 0.5))
	ink, mat := inkFar, matApNumeral
	if bright > 1 {
		ink, mat = inkLight, matApGlow
	}
	for i, ch := range txt {
		g := 10
		if ch >= '0' && ch <= '9' {
			g = int(ch - '0')
		}
		for row := 0; row < 5; row++ {
			for col := 0; col < 3; col++ {
				if apDigits[g][row]&(4>>col) == 0 {
					continue
				}
				if dens < 1 && hash01(i*15+row*3+col, 6173) > dens {
					continue
				}
				for dy := 0; dy < sc; dy++ {
					for dx := 0; dx < sc; dx++ {
						p.put(x0+(i*4+col)*sc+dx, y0+row*sc+dy, ink, mat)
					}
				}
			}
		}
	}
}

// trace steps round circle d (all the way, or the stretch that can cross the canvas), calling
// fn with each dot, the step and the unit normal there.
func (p *apPainter) trace(d *apDrawn, from, span float64, fn func(x, y, i int, cs, sn float64)) {
	steps, f0, s0 := p.arc(d)
	if span > 0 {
		f0, s0 = from, span
		steps = int(float64(s0*float64(d.r*apAspect))/0.55) + 1
	}
	sn, cs := mbSinCos(f0)
	sd, cd := mbSinCos(s0 / float64(steps))
	for i := 0; i <= steps; i++ {
		x := d.x + float64(apAspect*float64(d.r*cs))
		y := d.y - float64(d.r*sn)
		fn(int(math.Floor(x)), int(math.Floor(y)), i, cs, sn)
		cs, sn = float64(cs*cd)-float64(sn*sd), float64(sn*cd)+float64(cs*sd)
	}
}

// place maps a circle of the gasket into view (ok false if it is too big or small to draw).
func (p *apPainter) place(c *apCircle) (apDrawn, bool) {
	o, r, _ := p.fr.v.circle(c.centre(), c.radius())
	if r < 0.5 || r > 1e6 {
		return apDrawn{}, false
	}
	x, y := p.fr.dots(o)
	return apDrawn{x: x, y: y, r: r, c: *c}, true
}

// enter is Enter's moment, over its 18 ticks: the quadruple's four circles light up in turn
// (the three round the gap, then the one beyond), the mirror — the circle through the three
// points of contact, which swaps the circle beyond with the circle in the gap — sweeps round
// through them, and the gap's circle, the one the quadruple generates, flares with its
// curvature. Then it all settles back into the picture.
func (p *apPainter) enter(st ambientState, f float64, q *apQuad) {
	g, ok := apEnterGap(apEventStart(st, f))
	if !ok {
		return
	}
	age := float64(st.eventAge())
	fade := 1 - mbSmooth(12, 17.5, age)
	// The quadruple.
	for i, c := range []*apCircle{&g.a, &g.b, &g.c, &g.d} {
		k := float64(mbSmooth(float64(i)*1.3, float64(i)*1.3+2.5, age) * fade)
		if d, ok := p.place(c); ok && k > 0 {
			p.trace(&d, 0, 0, func(x, y, i int, cs, sn float64) {
				if hash01(x*7+y*131, 6179) < k {
					lit := float64(cs*apLightX) + float64(sn*apLightY)
					ink := inkNear
					if lit > -0.2 {
						ink = inkLight
					}
					p.put(x, y, ink, matApGold)
				}
			})
		}
	}
	// The mirror, swept round from the first point of contact through the other two.
	dual := apDual(&g.a, &g.b, &g.c, &g.d)
	sweep := mbSmooth(3.5, 10, age)
	if d, ok := p.place(&dual); ok && sweep > 0 && fade > 0 {
		t := p.fr.v.at(apTouch(&g.a, &g.b))
		tx, ty := p.fr.dots(t)
		dx, dy := (tx-d.x)/apAspect, d.y-ty
		l := math.Sqrt(float64(dx*dx) + float64(dy*dy))
		from := apAtan2(dy/l, dx/l)
		span := float64(2 * math.Pi * sweep)
		p.trace(&d, from, span, func(x, y, i int, cs, sn float64) {
			if i%3 == 0 && hash01(i, 6181) < fade {
				p.put(x, y, inkNear, matApGlow)
			}
		})
	}
	// The points of contact.
	spark := float64(mbSmooth(3, 6, age) * fade)
	for _, pr := range [][2]*apCircle{{&g.a, &g.b}, {&g.b, &g.c}, {&g.c, &g.a}} {
		if spark <= 0 {
			break
		}
		tx, ty := p.fr.dots(p.fr.v.at(apTouch(pr[0], pr[1])))
		x, y := int(math.Floor(tx)), int(math.Floor(ty))
		p.put(x, y, inkLight, matApGlow)
		if spark > 0.5 {
			for _, o := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
				p.put(x+o[0], y+o[1], inkNear, matApGlow)
			}
		}
	}
	// The circle the quadruple generates.
	ke := float64(mbSmooth(7, 10, age) * fade)
	if d, ok := p.place(&g.e); ok && ke > 0 {
		p.trace(&d, 0, 0, func(x, y, i int, cs, sn float64) {
			if hash01(x*7+y*131, 6191) < ke {
				p.put(x, y, inkLight, matApGlow)
			}
		})
		if ke > 0.6 {
			p.numeral(&d, q, 2)
		}
	}
}
