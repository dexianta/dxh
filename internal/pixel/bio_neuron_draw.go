package pixel

import "math"

// Drawing the neuron. Colour comes from materials (slate membrane, pale myelin, cyan for the
// electrical signal, violet for refractory membrane, amber for vesicles and transmitter, rose
// for the next neuron); inks set which dot wins a terminal cell: the spike outranks
// transmitter, which outranks membrane, which outranks the faint texture behind.

func drawNeuron(c *dotCanvas, g *neuronGeom, s *neuronBio) {
	drawNeuronBackground(c, g)
	drawNeuronGlia(c, g)
	drawNeuronPost(c, g, s)
	drawNeuronDendrites(c, g)
	drawNeuronSoma(c, g, s)
	drawNeuronAxon(c, g)
	drawNeuronTerminals(c, g, s)
	drawNeuronInputs(c, g, s)
	drawNeuronSpikes(c, g, s)
	drawNeuronScope(c, g, s)
}

// nTangent is the unit tangent of a polyline at i.
func nTangent(pts []nPt, i int) (float64, float64) {
	a, b := pts[max(0, i-1)], pts[min(len(pts)-1, i+1)]
	dx, dy := b.x-a.x, b.y-a.y
	l := math.Hypot(dx, dy)
	if l < 1e-9 {
		return 1, 0
	}
	return dx / l, dy / l
}

// drawNeurite draws a tapering neurite: a filled body where it is thick, a line where thin.
func drawNeurite(c *dotCanvas, pts []nPt, mat pixelMat, edge, fill uint8) {
	c.use(mat)
	for i, p := range pts {
		if p.r >= 1.05 { // membrane edges either side of a sparser core
			r := p.r - 0.35
			tx, ty := nTangent(pts, i)
			c.set(roundInt(p.x-ty*r), roundInt(p.y+tx*r), edge)
			c.set(roundInt(p.x+ty*r), roundInt(p.y-tx*r), edge)
			if i%2 == 0 {
				c.set(roundInt(p.x), roundInt(p.y), fill)
			}
			continue
		}
		ink := edge
		if p.r < 0.75 {
			ink = fill
		}
		c.set(roundInt(p.x), roundInt(p.y), ink)
	}
}

func drawNeuronBackground(c *dotCanvas, g *neuronGeom) {
	c.use(matNone)
	for _, p := range g.specks {
		c.set(p[0], p[1], inkFar)
	}
	c.use(matNeuronDeep)
	for k, pts := range g.neurites {
		for i, p := range pts {
			if hash01(i*11+k, 4231) < 0.3 {
				c.set(roundInt(p.x), roundInt(p.y), inkFar)
			}
		}
	}
}

func drawNeuronGlia(c *dotCanvas, g *neuronGeom) {
	if len(g.gliaArms) == 0 {
		return
	}
	c.use(matNeuronDeep)
	for _, arm := range g.gliaArms {
		for i, p := range arm {
			if i%2 == 0 || i > len(arm)-4 {
				c.set(roundInt(p.x), roundInt(p.y), inkMid)
			}
		}
	}
	// Short sheaths on the other axons it myelinates, the axons running on out of focus.
	u := g.u
	for _, sh := range g.gliaSheaths {
		x, y, dx, dy := sh[0], sh[1], sh[2], sh[3]
		for t := -14 * u; t <= 14*u; t++ {
			px, py := x+dx*t, y+dy*t
			if math.Abs(t) <= 4.5*u {
				r := 1.5 * u * math.Sqrt(math.Min(1, (4.5*u-math.Abs(t)+0.5)/1.5))
				c.set(roundInt(px-dy*r), roundInt(py+dx*r), inkMid)
				c.set(roundInt(px+dy*r), roundInt(py-dx*r), inkMid)
			} else if wrapMod(int(t), 3) == 0 {
				c.set(roundInt(px), roundInt(py), inkFar)
			}
		}
	}
	gx, gy, r := g.glia.x, g.glia.y, g.glia.r
	c.disc(gx, gy, r, inkMid, func(x, y int) bool { return dither(x, y, 0.7) })
	c.ring(roundInt(gx), roundInt(gy), roundInt(r), inkNear)
}

func drawNeuronDendrites(c *dotCanvas, g *neuronGeom) {
	for _, b := range g.dend {
		mat := matNeuronMembrane
		if b.depth >= 2 {
			mat = matNeuronDeep
		}
		edge, fill := inkNear, inkMid
		if b.depth >= 2 {
			edge = inkMid
		}
		drawNeurite(c, b.pts, mat, edge, fill)
	}
	c.use(matNeuronMembrane)
	for _, sp := range g.spines {
		hx, hy := sp.x+sp.dx*sp.length, sp.y+sp.dy*sp.length
		c.set(roundInt(float64(sp.x+sp.dx*(sp.length*0.55))), roundInt(float64(sp.y+sp.dy*(sp.length*0.55))), inkMid)
		c.set(roundInt(hx), roundInt(hy), inkNear)
	}
}

// neuronDepol is how far the soma is from rest towards threshold (0 at rest, 1 at threshold).
func neuronDepol(v int32) float64 {
	return clampF(float64(v-nRest)/float64(nThresh-nRest), 0, 1.3)
}

func drawNeuronSoma(c *dotCanvas, g *neuronGeom, s *neuronBio) {
	sx, sy, R := g.somaX, g.somaY, g.somaR
	since := s.now - s.last[0]
	flash := 0.0 // the spike invading the soma from the initial segment
	switch since {
	case 0:
		flash = 1
	case 1:
		flash = 0.55
	case 2:
		flash = 0.25
	}
	depol := neuronDepol(s.v)
	if s.sp >= 0 {
		depol = 1.3
	}
	nx, ny, nr := sx+0.08*R, sy+0.06*R, 0.44*R // the nucleus, a little off centre
	ext := R * 1.6
	for y := int(sy - ext); y <= int(sy+ext); y++ {
		for x := int(sx - ext); x <= int(sx+ext); x++ {
			dx, dy := float64(x)-sx, float64(y)-sy
			d := math.Hypot(dx, dy)
			e := g.somaEdge(math.Atan2(dy, dx))
			if d > e {
				continue
			}
			if d > e-1.05 {
				switch {
				case flash > 0.5:
					c.use(matNeuronSpike)
					c.set(x, y, inkHero)
				default:
					c.use(matNeuronMembrane)
					c.set(x, y, inkNear)
				}
				continue
			}
			nd := math.Hypot(float64(x)-nx, (float64(y)-ny)*1.1)
			if nd < nr+0.5 { // the nucleus: a clear envelope around a pale nucleolus
				switch {
				case nd > nr-0.6:
					c.use(matNeuronMembrane)
					c.set(x, y, inkNear)
				case math.Hypot(float64(x)-nx-0.2*nr, float64(y)-ny+0.2*nr) < 0.3*nr+0.4:
					c.use(matNeuronMyelin)
					c.set(x, y, inkNear)
				}
				continue
			}
			// The cytoplasm: slate, flushed with cyan as the membrane depolarises.
			glow := math.Max(flash, 0.5*depol*depol)
			if glow > 0.04 && dither(x, y, glow*0.75) {
				c.use(matNeuronSpike)
				ink := inkMid
				if flash > 0.5 {
					ink = inkHero
				}
				c.set(x, y, ink)
				continue
			}
			if dither(x+1, y+2, 0.5) {
				c.use(matNeuronMembrane)
				c.set(x, y, inkMid)
			}
		}
	}
}

func drawNeuronAxon(c *dotCanvas, g *neuronGeom) {
	u := g.u
	// The hillock and the bare axon running through it all.
	c.use(matNeuronMembrane)
	for i, p := range g.axon {
		if p.r >= 1.05 {
			c.disc(p.x, p.y, p.r, inkMid, func(x, y int) bool { return dither(x, y, 0.6) })
		}
		if i <= g.termTo {
			c.set(roundInt(p.x), roundInt(p.y), inkNear)
		}
	}
	// Myelin: pale sheaths with rounded (paranodal) ends, wrapped lamellae hinted by hatching.
	rm := 2.5 * u
	c.use(matNeuronMyelin)
	for _, m := range g.myelin {
		for i := m[0]; i < m[1]; i++ {
			p := g.axon[i]
			tx, ty := nTangent(g.axon, i)
			nx, ny := -ty, tx
			e := float64(min(i-m[0], m[1]-1-i)) + 0.6
			rr := rm * math.Sqrt(math.Min(1, e/2.2))
			c.set(roundInt(p.x+nx*rr), roundInt(p.y+ny*rr), inkNear)
			c.set(roundInt(p.x-nx*rr), roundInt(p.y-ny*rr), inkNear)
			for t := -rr + 1; t <= rr-1+1e-9; t += 1 {
				x, y := roundInt(p.x+nx*t), roundInt(p.y+ny*t)
				if dither(x, y, 0.22) {
					c.set(x, y, inkMid)
				} else {
					c.clear(x, y)
				}
			}
		}
	}
}

// neuronReleased reports whether vesicle slot j of bouton b is away being recycled, and how
// long ago it fused (-1 if it is home).
func neuronReleased(s *neuronBio, b, j int) int {
	ago := -1
	for _, sp := range s.spikes {
		if !sp.used {
			continue
		}
		a := s.now - sp.born - nAFuse
		if a < 0 || a >= nRefill {
			continue
		}
		pick := int(hash01(sp.born*13+b, 5301) * 6)
		if j == pick || j == (pick+3)%6 {
			if ago < 0 || a < ago {
				ago = a
			}
		}
	}
	return ago
}

func drawNeuronTerminals(c *dotCanvas, g *neuronGeom, s *neuronBio) {
	c.use(matNeuronMembrane)
	for _, t := range g.terms {
		for _, p := range t {
			c.set(roundInt(p.x), roundInt(p.y), inkNear)
		}
	}
	for b, bt := range g.boutons {
		c.use(matNeuronMembrane)
		c.disc(bt.x, bt.y, bt.r, inkMid, func(x, y int) bool {
			d := math.Hypot(float64(x)-bt.x, float64(y)-bt.y)
			return d > bt.r-1
		})
		// Vesicles crowd the active zone facing the cleft.
		c.use(matNeuronAmber)
		for j := 0; j < 6; j++ {
			ang := (float64(j) - 2.5) * 0.55
			rad := bt.r * (0.45 + 0.25*float64(j%2))
			ca, sa := math.Cos(ang), math.Sin(ang)
			vx := bt.x + float64(bt.r*0.15*bt.nx) + rad*(bt.nx*ca-bt.ny*sa)
			vy := bt.y + float64(bt.r*0.15*bt.ny) + rad*(bt.nx*sa+bt.ny*ca)
			switch ago := neuronReleased(s, b, j); {
			case ago < 0:
				c.set(roundInt(vx), roundInt(vy), inkNear)
			case ago == 0: // fusing with the membrane at the cleft
				c.set(roundInt(bt.x+bt.nx*(bt.r-0.5)), roundInt(bt.y+bt.ny*(bt.r-0.5)), inkLight)
			}
		}
	}
}

func drawNeuronPost(c *dotCanvas, g *neuronGeom, s *neuronBio) {
	for _, b := range g.post {
		drawNeurite(c, b.pts, matNeuronPost, inkNear, inkMid)
	}
	c.use(matNeuronPost)
	for _, sp := range g.postSpines {
		c.set(roundInt(float64(sp.x+sp.dx*(sp.length*0.55))), roundInt(float64(sp.y+sp.dy*(sp.length*0.55))), inkMid)
		c.set(roundInt(sp.x+sp.dx*sp.length), roundInt(sp.y+sp.dy*sp.length), inkNear)
	}
	// The spines facing the boutons.
	for _, bt := range g.boutons {
		c.lineF(bt.baseX, bt.baseY, bt.hx, bt.hy, inkMid)
		c.disc(bt.hx, bt.hy, bt.hr, inkNear, nil)
	}
	// Its soma, partly out of view, flushed by summed EPSPs; bright when it fires.
	px, py, R := g.postX, g.postY, g.postR
	depol := clampF(float64(s.postV-nRest)/float64(nThresh-nRest), 0, 1)
	fired := s.now - s.postFired
	for y := int(py - R - 1); y <= int(py+R+1); y++ {
		for x := int(px - R - 1); x <= int(px+R+1); x++ {
			d := math.Hypot(float64(x)-px, float64(y)-py)
			if d > R {
				continue
			}
			switch {
			case fired >= 0 && fired < 3 && dither(x, y, 0.9-0.3*float64(fired)):
				c.use(matNeuronPostGlow)
				c.set(x, y, inkHero)
			case d > R-1.05:
				c.use(matNeuronPost)
				c.set(x, y, inkNear)
			case depol > 0.05 && dither(x, y, 0.6*depol):
				c.use(matNeuronPostGlow)
				c.set(x, y, inkMid)
			case dither(x+2, y, 0.3):
				c.use(matNeuronPost)
				c.set(x, y, inkMid)
			}
		}
	}
}

// drawNeuronInputs draws EPSPs on their way to the soma: a fleck of transmitter where a
// synapse fires, then a cyan glow running inward along the dendrite, shrinking as it goes.
func drawNeuronInputs(c *dotCanvas, g *neuronGeom, s *neuronBio) {
	if len(g.tips) == 0 {
		return
	}
	for _, in := range s.inputs {
		a := s.now - in.born
		if !in.used || a < 0 || a > in.travel {
			continue
		}
		path := g.tips[in.tip%len(g.tips)]
		last := len(path) - 1
		land := int(in.from * float64(last))
		f := float64(a) / float64(in.travel)
		idx := land + int(float64(last-land)*f)
		p := path[min(last, idx)]
		if a == 0 {
			c.use(matNeuronAmber)
			c.set(roundInt(p.x), roundInt(p.y), inkLight)
			continue
		}
		c.use(matNeuronSpike)
		size := 1.0 - 0.6*f
		if in.strong {
			size += 0.5
		}
		if size > 0.9 {
			c.disc(p.x, p.y, size, inkHero, nil)
		} else {
			c.set(roundInt(p.x), roundInt(p.y), inkHero)
		}
		for k := 2; k <= 4; k += 2 { // a short fading trail
			q := path[max(land, min(last, idx-k))]
			c.set(roundInt(q.x), roundInt(q.y), inkNear)
		}
	}
}

func drawNeuronSpikes(c *dotCanvas, g *neuronGeom, s *neuronBio) {
	u := g.u
	for _, sp := range s.spikes {
		a := s.now - sp.born
		if !sp.used || a < 0 || a > nAEnd {
			continue
		}
		if a == 0 { // the initial segment fires first
			c.use(matFlash)
			for i := g.aisFrom; i <= g.aisTo; i++ {
				p := g.axon[i]
				c.set(roundInt(p.x), roundInt(p.y), inkLight)
			}
		}
		for j, site := range g.sites {
			d := a - j
			p := g.axon[site]
			switch d {
			case 0: // the regenerating action potential, and current running on ahead
				c.use(matNeuronSpike)
				c.disc(p.x, p.y, 4.6*u, inkNear, func(x, y int) bool {
					dd := math.Hypot(float64(x)-p.x, float64(y)-p.y)
					return dd > 2.2*u && dither(x, y, 0.75-0.5*dd/(4.6*u))
				})
				if j+1 < len(g.sites) {
					next := g.sites[j+1]
					for i := site + 2; i < next; i++ {
						if float64(i-site) > 0.6*float64(next-site) {
							break
						}
						q := g.axon[i]
						c.set(roundInt(q.x), roundInt(q.y), inkHero)
					}
				}
				c.use(matFlash)
				c.disc(p.x, p.y, 2.1*u, inkLight, nil)
			case 1:
				c.use(matNeuronSpike)
				c.disc(p.x, p.y, 1.7*u, inkHero, nil)
			case 2, 3: // refractory: it can't fire again yet, so the spike can't turn back
				c.use(matNeuronRefract)
				ink := inkHero
				if d == 3 {
					ink = inkNear
				}
				c.disc(p.x, p.y, 1.5*u, ink, nil)
			}
		}
		switch {
		case a == nATerm || a == nATerm+1: // the terminal branches are invaded
			c.use(matNeuronSpike)
			lastSite := g.sites[len(g.sites)-1]
			for i := lastSite; i <= g.termTo; i++ {
				q := g.axon[i]
				c.set(roundInt(q.x), roundInt(q.y), inkHero)
			}
			if a == nATerm+1 {
				for _, t := range g.terms {
					for _, q := range t {
						c.set(roundInt(q.x), roundInt(q.y), inkHero)
					}
				}
			}
		}
		for _, bt := range g.boutons {
			switch {
			case a == nABouton: // Ca²⁺ flooding in
				c.use(matNeuronSpike)
				c.disc(bt.x, bt.y, bt.r+0.3, inkHero, func(x, y int) bool {
					return math.Hypot(float64(x)-bt.x, float64(y)-bt.y) > bt.r-1.2
				})
			case a >= nAFuse && a <= nABind: // transmitter crossing the cleft
				c.use(matNeuronAmber)
				f := float64(a-nAFuse+1) / float64(nABind-nAFuse+1)
				fx, fy := bt.x+bt.nx*bt.r, bt.y+bt.ny*bt.r
				tx, ty := bt.hx-bt.nx*bt.hr, bt.hy-bt.ny*bt.hr
				for k := 0; k < 5; k++ {
					spread := (hash01(sp.born*7+k, 5311) - 0.5) * (1.2 + 2.6*f)
					x := fx + float64((tx-fx)*f) - bt.ny*spread
					y := fy + float64((ty-fy)*f) + bt.nx*spread
					c.set(roundInt(x), roundInt(y), inkNear)
				}
			}
			// Receptors open: the spine head lights and an EPSP spreads down the dendrite.
			if ab := a - nABind; ab >= 0 && ab < 10 {
				c.use(matNeuronPostGlow)
				if ab < 3 {
					c.disc(bt.hx, bt.hy, bt.hr, inkHero, nil)
				}
				path := g.post[0].pts
				front := bt.postFrom - ab*3
				fade := 1 - float64(ab)/10
				for i := front; i <= bt.postFrom && i >= 0; i++ {
					q := path[i]
					if dither(roundInt(q.x), roundInt(q.y), fade*0.9) {
						c.set(roundInt(q.x), roundInt(q.y), inkHero)
					}
				}
			}
		}
	}
}

// drawNeuronScope is the oscilloscope: the membrane potential at the soma, swept left to
// right like a monitor, with the threshold dashed and 0 mV dotted.
func drawNeuronScope(c *dotCanvas, g *neuronGeom, s *neuronBio) {
	x0, y0, w, h := g.scopeX, g.scopeY, g.scopeW, g.scopeH
	const vmin, vmax = -880, 420 // tenths of a mV
	vy := func(v int) int {
		f := float64(v-vmin) / float64(vmax-vmin)
		return y0 + h - 1 - roundInt(clampF(f, 0, 1)*float64(h-1))
	}
	// Corner brackets.
	c.use(matNone)
	arm := 3
	for _, cx := range []int{x0, x0 + w - 1} {
		for _, cy := range []int{y0, y0 + h - 1} {
			sx, sy := 1, 1
			if cx > x0 {
				sx = -1
			}
			if cy > y0 {
				sy = -1
			}
			for k := 0; k < arm; k++ {
				c.set(cx+sx*k, cy, inkMid)
				c.set(cx, cy+sy*k, inkMid)
			}
		}
	}
	// Graticule: 0 mV dotted, threshold dashed in amber, rest faint.
	for x := x0 + 2; x < x0+w-2; x++ {
		if wrapMod(x-x0, 6) == 3 {
			c.use(matNone)
			c.set(x, vy(0), inkFar)
		}
		if wrapMod(x-x0, 6) == 0 {
			c.use(matNeuronAmber)
			c.set(x, vy(nThresh/10), inkFar)
		}
	}
	// The trace: one sample per dot, two per tick; the head is the newest sample and a short
	// gap is cleared just ahead of it.
	cols := w - 4
	if cols < 8 {
		return
	}
	const gap = 4
	head := s.hs - 1
	px, py := -1, -1
	c.use(matNeuronSpike)
	for j := 0; j < cols; j++ {
		back := wrapMod(head-j, cols) // samples since the one in this column
		n := head - back
		if back > cols-gap || n < 0 || back >= nTraceLen {
			px = -1
			continue
		}
		v := int(s.trace[wrapMod(n, nTraceLen)])
		x, y := x0+2+j, vy(v)
		if px >= 0 {
			c.line(px, py, x, y, inkNear)
		} else {
			c.set(x, y, inkNear)
		}
		px, py = x, y
		if back == 0 {
			c.use(matFlash)
			c.set(x, y, inkLight)
			c.use(matNeuronSpike)
			px = -1 // the next column holds the oldest sample: don't join across the gap
		}
	}
}
