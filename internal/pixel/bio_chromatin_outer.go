package pixel

import "math"

// Drawing the chromatin scene's outer levels: the loops of 30 nm fibre round the chromatids'
// protein scaffold, the chromatids' bodies (banded, pinched at the centromere, kinetochores on
// their outer faces), and Enter's fluorescent label.

const chrFibreHalf = 15.0 // the 30 nm fibre's radius

// loops draws both chromatids' loops of fibre, the anchor loop first into view (it takes over
// from the resolved stretch near N0), then the rest.
func (sc *chrScene) loops() {
	L := sc.L
	anchorVis := chrSmooth(3.0, 3.1, L) // whole from the start, hidden inside the nucleosomes
	otherVis := chrSmooth(3.32, 3.95, L)
	fill := chrSmooth(4.2, 4.8, L) // the rest of the loops pack in as the chromatid condenses
	toBody := chrSmooth(4.3, 4.85, L)
	for _, side := range [2]int{-1, 1} {
		for i := range chrLoopsA {
			lp := &chrLoopsA[i]
			vis := otherVis
			if lp.tier > 0.3 {
				vis *= chrSmooth(lp.tier, lp.tier+0.08, float64(0.3+float64(0.78*fill)))
			}
			if lp.anchor && side < 0 {
				vis = anchorVis
			}
			if vis > 0 {
				sc.p.fade = vis
				sc.loop(lp, side, 1, toBody)
			}
		}
	}
	sc.p.unkey()
	if sv := chrBump(3.45, 3.9, 4.45, 4.85, L); sv > 0 {
		sc.p.fade = sv
		sc.scaffold(-1, 1)
		sc.scaffold(1, 1)
	}
	sc.p.fade = 1
	sc.p.unkey()
}

// chrMirror turns chromatid A's world into its sister's: B stands at A's mirror image.
func chrMirror(p cv3, side int) cv3 {
	if side > 0 {
		p.x = chrSisterSep - p.x
	}
	return p
}

// loopPts walks a loop's points with its directions worked out once.
type loopPts struct {
	f    chrLoopDirs
	base cv3
	r, h float64
	side int
}

func (sc *chrScene) loopWalk(lp *chrLoop, side int) loopPts {
	return loopPts{f: chrLoopFrame(lp.alpha-sc.spin, lp.open), base: lp.base, r: lp.r, h: lp.h, side: side}
}

func (w loopPts) at(tau float64) cv3 { return chrMirror(w.f.at(w.base, w.r, w.h, tau), w.side) }

// loop draws one loop as a lit tube of fibre, its surface flecked with nucleosomes' colours
// while they're big enough to tell, shading to the chromosome's colours further out.
func (sc *chrScene) loop(lp *chrLoop, side int, vis, toBody float64) {
	cam := &sc.camW
	k := cam.k
	base := chrMirror(lp.base, side)
	walk := sc.loopWalk(lp, side)
	tip := walk.at(0.5)
	bx, by, _ := cam.proj(base)
	tx, ty, _ := cam.proj(tip)
	reach := float64((lp.r/2+lp.h+chrFibreHalf)*k*chrAspect) + 2
	if !sc.onCanvas((bx+tx)/2, (by+ty)/2, reach) {
		return
	}
	rf := math.Max(0.45, float64(chrFibreHalf*k)*(1-float64(0.3*chrSmooth(0.5, 0.15, k))))
	if lp.anchor && side < 0 {
		rf *= 1 - float64(0.22*(1-chrSmooth(3.4, 3.75, sc.L))) // inside the nucleosomes while they fade
	}
	length := 2*lp.r + float64(3*lp.h)
	spacing := 0.8
	if rf > 2 {
		spacing = 1.0 // thick tubes: neighbouring cross-sections overlap anyway
	}
	n := max(10, int(float64(length*k)/spacing))
	view := cam.rot[2] // towards the viewer, in the world
	lx, ly, lz := sc.light.x, sc.light.y, sc.light.z
	speck := float64(0.3 * chrSmooth(0.09, 0.3, k) * (1 - toBody))
	band := chrBand(lp.y)
	ostep := 0.6
	if rf > 3 {
		ostep = 0.85
	}
	// Once the chromatid's body is solid, only the loops' outer reaches show, as its fringe.
	inner := float64(0.72 * chrRadius(lp.y) * chrSmooth(0.55, 0.9, toBody))
	px0, py0, _ := cam.proj(walk.at(0))
	for s := 1; s <= n; s++ {
		tau := float64(s) / float64(n)
		p := walk.at(tau)
		x, y, z := cam.proj(p)
		dx, dy := (x-px0)/chrAspect, y-py0
		px0, py0 = x, y
		if !sc.onCanvas(x, y, rf+2) {
			continue
		}
		if inner > 0 {
			if d := p.sub(base); float64(d.x*d.x)+float64(d.z*d.z) < float64(inner*inner) {
				continue
			}
		}
		dl := math.Hypot(dx, dy)
		if dl < 1e-9 {
			continue
		}
		nx, ny := -dy/dl, dx/dl
		lit := float64(nx*lx) - float64(ny*ly)
		near := p.sub(base).dot(view) / math.Max(lp.r, 1)
		u := float64(tau * length) // nm along the loop
		for o := -rf; o <= rf+1e-9; o += ostep {
			tt := o / rf
			bulge := math.Sqrt(math.Max(0, 1-float64(tt*tt)))
			shade := float64(tt*lit) + float64(bulge*lz)
			shade *= 0.7 + float64(0.3*clampF(near, -1, 1))
			qx, qy := roundInt(x+float64(o*nx*chrAspect)), roundInt(y+float64(o*ny))
			// Choices fixed to the fibre (a patch along it and across), so they travel with it.
			cell := int(math.Floor(u/11))*13 + int(math.Floor(float64((tt+1)*1.6)))
			body := hash01(cell+lp.id(side), 4761) < toBody
			sc.p.keyTo(lp.id(side)*131 + int(math.Floor(u/40))) // fades in patches along the loop
			ink, mat := uint8(inkNear), matChrFibre
			switch {
			case body && band > 0.5:
				mat = matChrBand
				if shade > 0.8 {
					mat = matChrBody
				}
			case body && shade > 0.82:
				mat = matChrBodyLit
			case body:
				mat = matChrBody
			case shade > 0.86 && hash01(cell+lp.id(side), 4762) < 0.5:
				mat = matDNALit
			default:
				if hash01(cell+lp.id(side), 4763) < speck {
					mat = [4]pixelMat{matChrH3, matChrH4, matChrH2A, matChrH2B}[int(hash01(cell, 4764)*4)]
				}
			}
			dens := vis
			switch {
			case shade < 0.22 && body:
				mat = matChrBand
			case shade < 0.22:
				ink, mat = inkMid, matNone
			case near < -0.55:
				ink, mat, dens = inkFar, matNone, float64(0.8*vis)
			case near < -0.1:
				ink = inkMid
			}
			sc.c.use(mat)
			sc.p.plot(qx, qy, z+float64(bulge*rf), ink, dens)
		}
	}
}

// id is a number for the loop, distinct per side, for its flecks.
func (lp *chrLoop) id(side int) int {
	return int(lp.y*7) + side*100003
}

// scaffold draws chromatid side's protein axis — condensin and topoisomerase II — as a coiled
// string of beads where the loops leave from.
func (sc *chrScene) scaffold(side int, vis float64) {
	cam := &sc.camW
	k := cam.k
	pr := math.Max(0.8, float64(11*k))
	for y := chrCentroY - chrArmQ + 60; y < chrCentroY+chrArmP-60; y += 16 {
		ang := float64(2*math.Pi*y)/280 - sc.spin
		off := cv3{float64(38 * math.Cos(ang)), 0, float64(38 * math.Sin(ang))}
		p := chrMirror(chrScaffoldAt(-1, y).add(off), side)
		x, sy, z := cam.proj(p)
		if !sc.onCanvas(x, sy, pr+2) {
			continue
		}
		sc.p.keyTo(int(y)*3 + side)
		sc.c.use(matChrScaffold)
		rx := float64(pr * chrAspect)
		for qy := int(math.Floor(sy - pr)); qy <= int(math.Ceil(sy+pr)); qy++ {
			for qx := int(math.Floor(x - rx)); qx <= int(math.Ceil(x+rx)); qx++ {
				dx, dy := (float64(qx)-x)/chrAspect, float64(qy)-sy
				if d2 := float64(dx*dx) + float64(dy*dy); d2 <= float64(pr*pr)+0.2 {
					ink := uint8(inkNear)
					if dx+dy > 0.3*pr {
						ink = inkMid
					}
					sc.p.plot(qx, qy, z+math.Sqrt(math.Max(0, float64(pr*pr)-d2)), ink, vis)
				}
			}
		}
	}
}

// chromosome draws the two chromatids' bodies — the dense cores the loops pack into, lit,
// banded, pinched at the centromere — and the kinetochores on their outer faces there.
func (sc *chrScene) chromosome() {
	vis := chrSmooth(4.15, 4.75, sc.L)
	if vis <= 0 {
		return
	}
	sc.p.fade = vis
	defer func() { sc.p.fade = 1; sc.p.unkey() }()
	vis = 1
	cam := &sc.camW
	k := cam.k
	lx, ly, lz := sc.light.x, sc.light.y, sc.light.z
	step := math.Max(2, 0.7/k)
	for _, side := range [2]int{-1, 1} {
		for y := chrCentroY - chrArmQ; y <= chrCentroY+chrArmP; y += step {
			rad := float64(0.7 * chrRadius(y))
			if rad <= 0 {
				continue
			}
			c := chrScaffoldAt(side, y)
			x, sy, z := cam.proj(c)
			x2, sy2, _ := cam.proj(chrScaffoldAt(side, y+step))
			dx, dy := (x2-x)/chrAspect, sy2-sy
			dl := math.Hypot(dx, dy)
			if dl < 1e-9 {
				continue
			}
			nx, ny := -dy/dl, dx/dl
			lit := float64(nx*lx) - float64(ny*ly)
			r := float64(rad * k)
			if !sc.onCanvas(x, sy, r+2) {
				continue
			}
			band := chrBand(y)
			sc.p.keyTo(int(math.Floor(y/60))*5 + side + 2)
			for o := -r; o <= r+1e-9; o += 0.6 {
				tt := o / r
				bulge := math.Sqrt(math.Max(0, 1-float64(tt*tt)))
				shade := float64(tt*lit) + float64(bulge*lz)
				// A faint grain across it: the loops' arrays packed round the axis.
				grain := chrNoise2(float64(y/55), float64(tt*3), uint32(4781+side))
				shade += float64(0.16 * (grain - 0.5))
				ink, mat := uint8(inkNear), matChrBody
				switch {
				case shade < 0.12:
					ink, mat = inkMid, matNone
				case band > 0.5:
					mat = matChrBand
				case shade > 0.8:
					mat = matChrBodyLit
				case shade < 0.36:
					mat = matChrBand
				}
				sc.c.use(mat)
				sc.p.plot(roundInt(x+float64(o*nx*chrAspect)), roundInt(sy+float64(o*ny)), z+float64(bulge*r), ink, vis)
			}
		}
		// The kinetochore: a small plate on the chromatid's outer face at the centromere.
		kc := chrScaffoldAt(side, chrCentroY).add(cv3{float64(float64(side) * (0.62*chrRadius(chrCentroY) + 40)), 0, 0})
		x, sy, z := cam.proj(kc)
		kr := math.Max(2.2, float64(90*k))
		sc.c.use(matChrH1)
		for qy := int(math.Floor(sy - kr)); qy <= int(math.Ceil(sy+kr)); qy++ {
			for qx := int(math.Floor(x - kr)); qx <= int(math.Ceil(x+kr)); qx++ {
				ddx, ddy := (float64(qx)-x)/(0.55*chrAspect), float64(qy)-sy
				if float64(ddx*ddx)+float64(ddy*ddy) <= float64(kr*kr) {
					sc.p.plot(qx, qy, z+float64(400*k), inkLight, vis)
				}
			}
		}
	}
}

// --- the label --------------------------------------------------------------------------------

// labelLocus is where the label sits, in chromatid A's world (before spin).
func (sc *chrScene) labelLocus() cv3 {
	if sc.L < 3.62 {
		p, _, _ := sc.ch.axis(sc.label.bp())
		return p
	}
	n0, n1 := chrFibreNuc(0), chrFibreNuc(1)
	p, _, _ := newChrLinker(&n0, &n1).at((sc.label.bp() - chrHalfWrap) / float64(chrLinkBP))
	return p
}

// drawLabel draws Enter's label: a bright bead flying in to the locus, a flash and a spreading
// ring where it lands, then a steady green glow — and on the chromosome, its twin on the sister
// chromatid.
func (sc *chrScene) drawLabel() {
	l := sc.label
	if !l.on {
		return
	}
	fade := 1 - chrSmooth(chrLabelLife-chrLabelFade, chrLabelLife, float64(l.age))
	if fade <= 0 {
		return
	}
	// Out at the chromosome the spot settles into its chromatid, towards the outer face, as a
	// FISH spot shows — and its twin sits at the same height on the sister.
	loc := cRotY(sc.spin).apply(sc.labelLocus())
	settle := chrSmooth(4.1, 4.85, sc.L)
	home := chrScaffoldAt(-1, loc.y).add(cv3{-float64(0.45 * chrRadius(loc.y)), 0, float64(0.3 * chrRadius(loc.y))})
	loc = lerp3(loc, home, settle)
	x, y, _ := sc.camW.proj(loc)
	spots := [][2]float64{{x, y}}
	if sc.L > 3.4 {
		sx, sy, _ := sc.camW.proj(chrMirror(loc, 1))
		spots = append(spots, [2]float64{sx, sy})
	}
	k := sc.camA.k
	r := clampF(float64(2.6*k), 3.4, 12)
	a := float64(l.age)
	land := chrLabelFlash / 2.0
	// The way it flies in from: up and to the left, turned by the event's variety.
	dx, dy := 110.0, 70.0
	if l.fly != 0 {
		cf, sf := math.Cos(l.fly), math.Sin(l.fly)
		dx, dy = float64(110*cf)-float64(70*sf), float64(110*sf)+float64(70*cf)
	}
	for _, sp := range spots {
		x, y := sp[0], sp[1]
		if !sc.onCanvas(x, y, 30) {
			continue
		}
		if a < land {
			// Flying in from the open space above and to the left.
			e := 1 - a/land
			fx, fy := x-float64(dx*e*e), y-float64(dy*e*e)
			for s := 0; s < 26; s++ {
				t := float64(s) * 0.05
				for _, w := range [3]float64{-1, 0, 1} {
					sc.p.c.use(matChrGFP)
					sc.p.plot(roundInt(fx-float64(dx*t*e)+float64(w*0.6)), roundInt(fy-float64(dy*t*e)-float64(w*0.9)), 1e6, inkNear, 1-float64(s)/26)
				}
			}
			sc.halo(fx, fy, 10, 0.5)
			sc.p.glow(fx, fy, 4.5, 1, matFlash, matChrGFP)
			continue
		}
		if f := a - land; f < 12 {
			if f < 2 {
				sc.p.glow(x, y, r+3, 1, matFlash, matChrGFP)
			}
			rr := float64(4 + float64(3.2*f))
			sc.p.c.use(matChrGFP)
			for s, n := 0, int(rr*7); s < n; s++ {
				ang := 2 * math.Pi * float64(s) / float64(n)
				sc.p.plot(roundInt(x+float64(rr*chrAspect*math.Cos(ang))), roundInt(y+float64(rr*math.Sin(ang))), 1e6, inkLight, 1-f/12)
			}
		}
		sc.halo(x, y, float64(r*3), float64(0.45*fade))
		sc.p.glow(x, y, r, fade, matChrGFP, matChrGFP)
	}
}

// halo is a faint wide green bloom round the label, over empty space only.
func (sc *chrScene) halo(cx, cy, r, dens float64) {
	sc.c.use(matChrGFP)
	rx := float64(r * chrAspect)
	for y := int(math.Floor(cy - r)); y <= int(math.Ceil(cy+r)); y++ {
		for x := int(math.Floor(cx - rx)); x <= int(math.Ceil(cx+rx)); x++ {
			dx, dy := (float64(x)-cx)/chrAspect, float64(y)-cy
			rr := (float64(dx*dx) + float64(dy*dy)) / float64(r*r)
			if rr <= 1 && sc.c.at(x, y) == inkNone {
				if chrGrain(x, y, 4771) < float64(dens*(1-rr)) {
					sc.c.set(x, y, inkFar)
				}
			}
		}
	}
}
