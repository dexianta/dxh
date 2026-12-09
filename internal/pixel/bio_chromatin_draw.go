package pixel

import "math"

// Drawing the chromatin scene's molecular levels: the nucleoplasm behind, then the resolved
// stretch near N0 — its DNA (a detailed double helix when big enough, a lit tube when not),
// each histone octamer (ray-cast as a lit drum, coloured by histone), linker histone H1 and
// the histone tails.

// --- the background -------------------------------------------------------------------------

// background scatters the specks of the nucleus in layers a factor of four apart in scale, so
// as the flight zooms, specks stream out from (or in towards) the middle at every scale.
func (sc *chrScene) background() {
	c := sc.c
	k := sc.camW.k
	cx, cy := sc.box.cx, sc.box.cy
	w, h := float64(c.w), float64(c.h)
	size := 1.5
	for o := 0; o < 9; o++ {
		ts := float64(size * k) // a tile's size on screen
		vis := chrSmooth(26, 60, ts) * (1 - chrSmooth(200, 420, ts))
		if vis > 0 {
			wx0 := sc.bg.x + (0-cx)/float64(k*chrAspect)
			wx1 := sc.bg.x + (w-cx)/float64(k*chrAspect)
			wy0 := sc.bg.y - (h-cy)/k
			wy1 := sc.bg.y + cy/k
			for iy := int(math.Floor(wy0 / size)); iy <= int(math.Floor(wy1/size)); iy++ {
				for ix := int(math.Floor(wx0 / size)); ix <= int(math.Floor(wx1/size)); ix++ {
					cell := ix*7919 + iy*104729 + o*15485863
					for n := 0; n < 5; n++ {
						id := cell*7 + n
						if hash01(id, 4701) >= vis {
							continue
						}
						px := float64((float64(ix)+hash01(id, 4702))*size) - sc.bg.x
						py := float64((float64(iy)+hash01(id, 4703))*size) - sc.bg.y
						x := roundInt(cx + float64(px*k*chrAspect))
						y := roundInt(cy - float64(py*k))
						ink := uint8(inkFar)
						mat := matNone
						switch r := hash01(id, 4704); {
						case r < 0.06 && sc.L < 1.6:
							mat = [4]pixelMat{matDNAA, matDNAT, matDNAG, matDNAC}[int(hash01(id, 4705)*4)]
						case r < 0.16:
							ink = inkMid
						}
						c.use(mat)
						c.set(x, y, ink)
					}
				}
			}
		}
		size *= 4
	}
}

// --- the resolved stretch ----------------------------------------------------------------------

func (sc *chrScene) onCanvas(x, y, margin float64) bool {
	return x > -margin && y > -margin && x < float64(sc.c.w)+margin && y < float64(sc.c.h)+margin
}

// molecules draws the nucleosomes and DNA near N0, faded by vis.
func (sc *chrScene) molecules(vis float64) {
	cam := &sc.camA
	k := cam.k
	ch := sc.ch
	detail := chrSmooth(9.5, 11.5, k)
	tube := 1 - chrSmooth(10.5, 12.5, k)
	// Close in, only the opening view's linker: the rest comes into focus as the flight pulls back.
	focus := chrSmooth(0.3, 0.82, sc.L)
	// Only the opening linker is ever close enough for the full drawing; the rest is the tube.
	dna := func(b0, b1, v float64, hero bool) {
		if hero && detail > 0 {
			sc.p.fade = float64(detail * v)
			sc.helix(b0, b1, 1)
		}
		if tv := tube; tv > 0 || !hero {
			if !hero {
				tv = 1
			}
			sc.p.fade = float64(tv * v)
			sc.duplexTube(b0, b1, 1)
		}
		sc.p.fade = 1
	}
	reach := float64(9*k*chrAspect) + 4
	// At the nucleosome, its neighbours stand back, out of focus, until the beads come into view.
	near := chrSmooth(1.5, 1.9, sc.L)
	for j := -chrChainN; j <= chrChainN; j++ {
		n := ch.n(j)
		x, y, _ := cam.proj(n.c)
		v := float64(vis * focus)
		if j != 0 {
			v = float64(v * near)
		}
		if sc.onCanvas(x, y, reach) && v > 0 {
			sc.p.keyTo(j*3 + 1) // the whole nucleosome fades as one
			sc.p.fade = v
			sc.core(n, j, 1)
			sc.h1(n, j, 1)
			if k >= 2.2 {
				sc.p.fade = float64(v * chrSmooth(2.2, 4, k) * (1 - float64(0.55*chrSpool(sc.L))))
				sc.tails(n, j, 1)
			}
			sc.p.fade = 1
			b := float64(j * chrRepeat)
			if v >= 0.25 || vis >= 1 { // fading out (grey), the wrapped DNA adds nothing
				dna(b-chrHalfWrap, b+chrHalfWrap, v, false)
			}
		}
		if j == chrChainN {
			continue
		}
		x2, y2, _ := cam.proj(ch.n(j + 1).c)
		span := math.Hypot(x2-x, y2-y)
		if sc.onCanvas((x+x2)/2, (y+y2)/2, span/2+reach) {
			b := float64(j * chrRepeat)
			lv := float64(vis * focus * near) // a linker between neighbours
			switch j {
			case 0: // the linker the flight opens on
				lv = vis
			case -1: // the one coming into N0
				lv = float64(vis * focus)
			}
			if lv > 0 && (lv >= 0.25 || vis >= 1) {
				sc.p.keyTo(j*3 + 2)
				dna(b+chrHalfWrap, b+chrRepeat-chrHalfWrap, lv, j == 0)
			}
		}
	}
	sc.p.unkey()
	if detail > 0 {
		sc.p.gaps(0.9 * k * chrDNAR)
	}
}

// chrPhase is strand tr's angle round the helix at base pair b: B leads, A follows across the
// minor groove.
func chrPhase(b float64, tr int) float64 {
	ph := 2 * math.Pi * wrapModF(b/chrPerTurn, 1)
	if tr == chrTrA {
		ph += chrMinor * math.Pi
	}
	return ph
}

// strand is strand tr's backbone at base pair b, at radius rad (helix radii): dots, depth,
// and how far round towards the viewer it is (1 in front of the axis, −1 behind).
func (sc *chrScene) strand(b float64, tr int, rad float64) (x, y, z, near float64) {
	p, t, n := sc.ch.axis(b)
	ph := chrPhase(b, tr)
	radial := n.mul(math.Cos(ph)).madd(t.cross(n), math.Sin(ph))
	x, y, z = sc.camA.proj(p.madd(radial, float64(rad*chrDNAR)))
	return x, y, z, sc.camA.rot.apply(radial).z
}

// helix draws base pairs b0…b1 in full: backbones as lit tubes with their phosphates, and the
// bases between them, as /pixel dna does.
func (sc *chrScene) helix(b0, b1, vis float64) {
	if vis <= 0 {
		return
	}
	k := sc.camA.k
	r := float64(k * chrDNAR)
	rt := math.Max(0.7, math.Min(float64(0.12*r), 3.2))
	if r > 9 {
		rt = math.Max(1.2, float64(0.12*r))
	}
	sc.basePairs(b0, b1, r, rt, vis)
	for _, tr := range [2]int{chrTrA, chrTrB} {
		sc.backbone(b0, b1, tr, r, rt, vis)
	}
	sc.phosphates(b0, b1, r, rt, vis)
}

func (sc *chrScene) backbone(b0, b1 float64, tr int, r, rt, vis float64) {
	lx, ly, lz := sc.light.x, sc.light.y, sc.light.z
	speed := 1 + float64(2*math.Pi*(chrDNAR/chrRise)/chrPerTurn)
	dotsPerBP := float64(sc.camA.k * chrRise * speed)
	step := math.Max(0.3/speed, 0.7/dotsPerBP)
	n := int((b1 - b0) / step)
	p := sc.p
	for s := 0; s <= n; s++ {
		b := b0 + float64(float64(s)*step)
		x, y, z, near := sc.strand(b, tr, 1)
		if !sc.onCanvas(x, y, rt+2) {
			continue
		}
		x2, y2, _, _ := sc.strand(b+step, tr, 1)
		sc.p.sub(int(math.Floor(b / 4)))
		tx, ty := (x2-x)/chrAspect, y2-y
		tl := math.Hypot(tx, ty)
		if tl == 0 {
			continue
		}
		nx, ny := -ty/tl, tx/tl // across the tube (world, y down)
		lit := float64(nx*lx) - float64(ny*ly)
		mat := matDNAStrand
		if sc.labelled(b) {
			mat = matChrGFP
		}
		for o := -rt; o <= rt+1e-9; o += 0.55 {
			t := o / rt
			bulge := math.Sqrt(math.Max(0, 1-float64(t*t)))
			shade := float64(t*lit) + float64(bulge*lz)
			shade *= 0.62 + float64(0.38*(near+1)/2)
			px := roundInt(x + float64(o*nx*chrAspect))
			py := roundInt(y + float64(o*ny))
			pz := z + float64(bulge*rt)
			ink, m, dens := uint8(inkNear), mat, 1.0
			switch {
			case near < -0.2:
				ink, m, dens = inkFar, matNone, 0.35+float64(0.35*(near+1)/0.8)
				if shade > 0.55 {
					ink, dens = inkMid, 0.7
				}
			case shade > 0.86 && near > 0.2:
				if m == matDNAStrand {
					m = matDNALit
				}
			case shade > 0.3:
				if near < 0.35 {
					dens = 0.55 + float64(0.45*(near+0.2)/0.55)
				}
			default:
				ink, m, dens = inkMid, matNone, 0.8
			}
			p.c.use(m)
			if p.plot(px, py, pz, ink, float64(dens*vis)) && near > 0.3 && math.Abs(t) < 0.5 {
				p.front = append(p.front, int32(py*p.c.w+px))
			}
		}
	}
}

func (sc *chrScene) phosphates(b0, b1, r, rt, vis float64) {
	if r < 4 {
		return
	}
	pr := math.Max(0.9, float64(0.55*rt))
	rx := float64(pr * chrAspect)
	for _, tr := range [2]int{chrTrA, chrTrB} {
		for b := math.Ceil(b0); b < b1; b++ {
			x, y, z, near := sc.strand(b+0.5, tr, 1)
			if !sc.onCanvas(x, y, pr+2) {
				continue
			}
			ink, mat := uint8(inkNear), matDNALit
			if near < 0 {
				ink, mat = inkMid, matDNAStrand
			}
			if sc.labelled(b) {
				mat = matChrGFP
			}
			sc.p.c.use(mat)
			for py := int(math.Floor(y - pr)); py <= int(math.Ceil(y+pr)); py++ {
				for px := int(math.Floor(x - rx)); px <= int(math.Ceil(x+rx)); px++ {
					dx, dy := (float64(px)-x)/chrAspect, float64(py)-y
					if float64(dx*dx)+float64(dy*dy) <= float64(pr*pr)+0.15 {
						sc.p.plot(px, py, z+float64(1.15*rt), ink, vis)
					}
				}
			}
		}
	}
}

// chrSeq is strand A's base at base pair b: a long, gently patchy sequence.
func chrSeq(b int) int {
	n := b * 7919
	at := 0.38 + float64(0.24*chrSmooth(0.3, 0.7, chrNoise(float64(b)/23, 4405)))
	if hash01(n, 4401) < at {
		return chrA + int(hash01(n, 4402)*2)
	}
	return chrG + int(hash01(n, 4403)*2)
}

func chrBaseMat(base int) pixelMat {
	return [4]pixelMat{matDNAA, matDNAT, matDNAG, matDNAC}[base]
}

// basePairs draws each pair between b0 and b1 as its two bases reaching in from the
// backbones — rings for the purines' two and the pyrimidines' one when there's room — and
// their hydrogen bonds across the gap, two for A–T and three for G–C.
func (sc *chrScene) basePairs(b0, b1, r, rt, vis float64) {
	bv := float64(vis * chrSmooth(2.4, 5, r))
	if bv <= 0 {
		return
	}
	cam := &sc.camA
	gb := float64(cam.k * chrRise) // dots per pair along the axis
	inner := 1 - float64(0.8*rt/r)
	for bi := int(math.Ceil(b0)); float64(bi) <= b1; bi++ {
		b := float64(bi)
		ax, ay, az, anear := sc.strand(b, chrTrA, inner)
		if !sc.onCanvas(ax, ay, 2*r) {
			continue
		}
		bx, by, bz, bnear := sc.strand(b, chrTrB, inner)
		p, t, _ := sc.ch.axis(b)
		_, _, cz := cam.proj(p)
		tc := cam.rot.apply(t)
		ux, uy := tc.x, -tc.y
		if l := math.Hypot(ux, uy); l > 1e-6 {
			ux, uy = ux/l, uy/l
		} else {
			ux, uy = 0, -1
		}
		baseA := chrSeq(bi)
		fa := 0.43
		if !chrPyrimidine(baseA) {
			fa = 0.57
		}
		mx, my, mz := ax+float64((bx-ax)*fa), ay+float64((by-ay)*fa), az+float64((bz-az)*fa)
		span := math.Hypot((bx-ax)/chrAspect, by-ay)
		gap := math.Min(1.1, float64(0.08*span)) / math.Max(span, 1e-9)
		sc.base(baseA, ax, ay, az, mx, my, mz, 1-gap/fa, anear, cz, r, gb, ux, uy, bv)
		sc.base(baseA^1, bx, by, bz, mx, my, mz, 1-gap/(1-fa), bnear, cz, r, gb, ux, uy, bv)
		if span > 7 && gb >= 4.5 && mz-cz > -0.4*r {
			rows := []float64{-1, 1}
			if baseA == chrG || baseA == chrC {
				rows = []float64{-1.2, 0, 1.2}
			}
			sc.p.c.use(matNone)
			for _, o := range rows {
				sc.p.plot(roundInt(mx+float64(o*ux*chrAspect)), roundInt(my+float64(o*uy)), mz, inkNear, bv)
			}
		}
	}
}

// base draws one base from its backbone end towards the pair's middle.
func (sc *chrScene) base(b int, x0, y0, z0, x1, y1, z1, reach, near, cz, r, gb, ux, uy, vis float64) {
	dx, dy, dz := float64((x1-x0)*reach), float64((y1-y0)*reach), float64((z1-z0)*reach)
	length := math.Hypot(dx/chrAspect, dy)
	n := int(math.Ceil(length * 1.4))
	if n < 1 {
		return
	}
	rings := 1
	if !chrPyrimidine(b) {
		rings = 2
	}
	thick := gb >= 4.5 && length > 5
	const stem = 0.3
	sc.p.c.use(chrBaseMat(b))
	for s := 0; s <= n; s++ {
		t := float64(s) / float64(n)
		x, y := x0+float64(dx*t), y0+float64(dy*t)
		z := z0 + float64(dz*t)
		ink, dens := chrDepthInk(z-cz, r), vis
		if near < -0.35 {
			dens *= 0.7
		}
		if !thick || t < stem {
			sc.p.plot(roundInt(x), roundInt(y), z, ink, dens)
			continue
		}
		f := (t - stem) / (1 - stem) * float64(rings)
		edge := f < 0.12 || f > float64(rings)-0.12 || rings == 2 && math.Abs(f-1) < 0.12
		for _, o := range [3]float64{-1, 0, 1} {
			if o == 0 && !edge {
				continue
			}
			sc.p.plot(roundInt(x+float64(o*ux*chrAspect)), roundInt(y+float64(o*uy)), z, ink, dens)
		}
	}
}

// chrDepthInk is a dot's ink by its depth from the helix's axis, against the radius r.
func chrDepthInk(z, r float64) uint8 {
	switch {
	case z > 0.3*r:
		return inkNear
	case z > -0.4*r:
		return inkMid
	}
	return inkFar
}

// duplexTube draws base pairs b0…b1 as the double helix's surface when it is too small for the
// full drawing: a lit tube whose two backbones wind round it as ridges, the grooves between
// them dark, with the edges of the base pairs showing at the major groove's floor. Smaller
// still it is a plain lit tube, drawn a step fainter so nucleosomes' colours carry.
func (sc *chrScene) duplexTube(b0, b1, vis float64) {
	if vis <= 0 {
		return
	}
	cam := &sc.camA
	k := cam.k
	r := math.Max(0.45, float64(k*chrDNAR)*(1-float64(0.45*chrSmall(k)))*(1-float64(0.42*chrSpool(sc.L))))
	grooves := float64(chrSmooth(1.6, 3, r) * (1 - chrSpool(sc.L))) // the spool's thread is smooth
	spacing := 0.7                                                  // dots between cross-sections
	if r < 1.2 {
		spacing = 0.95
	}
	step := math.Max(0.25, spacing/float64(k*chrRise))
	n := int((b1-b0)/step) + 1
	lx, ly, lz := sc.light.x, sc.light.y, sc.light.z
	rot := cam.rot
	ostep := 0.6
	switch {
	case r > 8:
		ostep = 0.9
	case r > 5:
		ostep = 0.75
	}
	for s := 0; s <= n; s++ {
		b := math.Min(b0+float64(float64(s)*step), b1)
		p, t, nrm := sc.ch.axis(b)
		x, y, z := cam.proj(p)
		if !sc.onCanvas(x, y, r+2) {
			continue
		}
		tc := rot.apply(t)
		tx, ty := tc.x, -tc.y
		tl := math.Hypot(tx, ty)
		if tl < 1e-6 {
			tx, ty, tl = 1, 0, 1
		}
		nx, ny := -ty/tl, tx/tl
		lit := float64(nx*lx) - float64(ny*ly)
		// The strands' directions round the helix here, in camera space: a surface point's
		// angle to each is then a couple of dot products.
		var nc, bc cv3
		var cA, sA, cB, sB float64
		if grooves > 0 {
			nc, bc = rot.apply(nrm), rot.apply(t.cross(nrm))
			phA, phB := chrPhase(b, chrTrA), chrPhase(b, chrTrB)
			cA, sA, cB, sB = math.Cos(phA), math.Sin(phA), math.Cos(phB), math.Sin(phB)
		}
		bp := int(math.Round(b))
		sc.p.sub(int(math.Floor(b / 4))) // fades in patches of four pairs
		label := sc.labelled(b)
		for o := -r; o <= r+1e-9; o += ostep {
			tt := o / r
			bulge := math.Sqrt(math.Max(0, 1-float64(tt*tt)))
			shade := float64(tt*lit) + float64(bulge*lz)
			ink, m := uint8(inkNear), matDNAStrand
			if k < 2 {
				ink = inkMid
			}
			px, py := roundInt(x+float64(o*nx*chrAspect)), roundInt(y+float64(o*ny))
			pz := z + float64(bulge*r)
			if grooves > 0 {
				// The surface's direction (camera space), as cos and sin of its angle round the helix.
				sv := cv3{float64(tt * nx), -float64(tt * ny), bulge}
				cx, sx := sv.dot(nc), sv.dot(bc)
				l := math.Hypot(cx, sx)
				if l < 1e-9 {
					l = 1
				}
				cosA := (float64(cx*cA) + float64(sx*sA)) / l
				sinA := (float64(sx*cA) - float64(cx*sA)) / l
				cosB := (float64(cx*cB) + float64(sx*sB)) / l
				sinB := (float64(sx*cB) - float64(cx*sB)) / l
				// A pattern fixed to the molecule (base pair, side of the helix), so it turns with it.
				q := 0
				if cosA > 0 {
					q++
				}
				if sinA > 0 {
					q += 2
				}
				if math.Abs(cosA) > 0.7 {
					q += 4
				}
				cellID := bp*29 + q
				const open, floor = 0.71, 0.45 // cos 0.78 rad, cos 1.1 rad
				minor := sinB > 0 && sinA < 0
				if !minor && cosA < open && cosB < open && hash01(cellID, 4751) < grooves {
					// The major groove: open, but at its floor the base pairs' edges show. (The
					// minor groove, narrow, stays closed at this size.)
					if cosA < floor && cosB < floor && shade > 0.2 && hash01(cellID, 4753) < 0.5 {
						sc.p.c.use(chrBaseMat(chrSeq(bp) ^ int(hash01(bp, 4752)*2)))
						sc.p.plot(px, py, pz-float64(0.3*r), inkNear, vis)
					} else if vis >= 1 || chrGrain(px, py, 4754) < vis {
						sc.p.hole(px, py, pz-float64(0.3*r))
					}
					continue
				}
			}
			switch {
			case label && m == matDNAStrand:
				m = matChrGFP
			case m != matDNAStrand:
			case shade > 0.84:
				m = matDNALit
			case shade < 0.3:
				ink, m = inkMid, matNone
			}
			sc.p.c.use(m)
			sc.p.plot(px, py, pz, ink, vis)
		}
	}
}

// --- the histone octamer ------------------------------------------------------------------

// chrHistone is the histone whose surface lies at angle phi round the octamer (from the dyad,
// towards e) on the face side face (+1 the face the a axis points out of): which part of the
// wrapped DNA it holds decides it — H3 at the dyad and by the entry and exit, H4 beside it,
// then H2B and H2A out along the flanks. seam is how close (0…1, 1 on it) the point is to the
// boundary with the next histone.
func chrHistone(phi float64, face float64) (mat pixelMat, seam float64) {
	var psi float64
	if face > 0 { // this face's gyre is the DNA before the dyad (ψ < 0)
		psi = phi
		if psi > 0 {
			psi -= 2 * math.Pi
		}
		psi = -psi
	} else {
		psi = phi
		if psi < 0 {
			psi += 2 * math.Pi
		}
	}
	f := psi / (2 * math.Pi * chrWrapTurn / 2) // 0 at the dyad, 1 at the DNA's end
	edges := [4]float64{0.18, 0.42, 0.64, 1.0}
	for _, e := range edges {
		seam = math.Max(seam, 1-math.Abs(f-e)/0.045)
	}
	switch {
	case f < edges[0]:
		return matChrH3, seam
	case f < edges[1]:
		return matChrH4, seam
	case f < edges[2]:
		return matChrH2B, seam
	case f < edges[3]:
		return matChrH2A, seam
	}
	return matChrH3, seam
}

// core ray-casts nucleosome n's histone octamer: a squat drum with softened rims, lit, its
// surface lumpy and coloured by histone.
func (sc *chrScene) core(n *chrNuc, j int, vis float64) {
	cam := &sc.camA
	k := cam.k
	cc := cam.view(n.c)
	dc, ec, ac := cam.rot.apply(n.d), cam.rot.apply(n.e), cam.rot.apply(n.a)
	sm, sp := chrSmall(k), chrSpool(sc.L)
	R := chrCoreR + float64(1.3*sm) + float64(0.45*sp)
	H := chrCoreH + float64(0.35*sm)
	rb := math.Sqrt(float64(R*R) + float64(H*H))
	sx, sy, _ := cam.screen(cc)
	x0, x1 := int(math.Floor(sx-float64(rb*k*chrAspect))), int(math.Ceil(sx+float64(rb*k*chrAspect)))
	y0, y1 := int(math.Floor(sy-float64(rb*k))), int(math.Ceil(sy+float64(rb*k)))
	x0, y0 = max(x0, 0), max(y0, 0)
	x1, y1 = min(x1, sc.c.w-1), min(y1, sc.c.h-1)
	vd, ve, va := dc.z, ec.z, ac.z // the view ray (−z) in the drum's frame, negated
	aa := float64(vd*vd) + float64(ve*ve)
	bev := math.Min(0.9, float64(0.3*R))
	small := k < 1.6
	for py := y0; py <= y1; py++ {
		Y := (sc.box.cy-float64(py))/k - cc.y
		for px := x0; px <= x1; px++ {
			X := (float64(px)-sc.box.cx)/float64(k*chrAspect) - cc.x
			// The ray is (X, Y, z) − cc in camera space; in drum coordinates it is q0 + z·v.
			q0 := cv3{float64(X*dc.x) + float64(Y*dc.y) - float64(cc.z*dc.z), float64(X*ec.x) + float64(Y*ec.y) - float64(cc.z*ec.z), float64(X*ac.x) + float64(Y*ac.y) - float64(cc.z*ac.z)}
			// Inside the drum's round side for z in [zs0, zs1].
			var zs0, zs1 float64
			rr0 := float64(q0.x*q0.x) + float64(q0.y*q0.y) - float64(R*R)
			if aa < 1e-9 {
				if rr0 > 0 {
					continue
				}
				zs0, zs1 = -1e9, 1e9
			} else {
				bb := float64(q0.x*vd) + float64(q0.y*ve)
				disc := float64(bb*bb) - float64(aa*rr0)
				if disc < 0 {
					continue
				}
				sq := math.Sqrt(disc)
				zs0, zs1 = (-bb-sq)/aa, (-bb+sq)/aa
			}
			// Between its faces for z in [zc0, zc1].
			zc0, zc1 := -1e9, 1e9
			if math.Abs(va) < 1e-9 {
				if math.Abs(q0.z) > H {
					continue
				}
			} else {
				za, zb := (-H-q0.z)/va, (H-q0.z)/va
				zc0, zc1 = math.Min(za, zb), math.Max(za, zb)
			}
			zin, zout := math.Max(zs0, zc0), math.Min(zs1, zc1)
			if zin > zout {
				continue
			}
			z := zout // the nearest point (largest z)
			q := q0.madd(cv3{vd, ve, va}, z)
			rad := math.Hypot(q.x, q.y)
			var nl cv3
			if zout == zs1 && zs1 < zc1 { // the round side
				nl = cv3{q.x / rad, q.y / rad, 0}
				if e := (math.Abs(q.z) - (H - bev)) / bev; e > 0 {
					nl = nl.mul(1-float64(0.6*e)).madd(cv3{0, 0, math.Copysign(1, q.z)}, float64(0.6*e)).norm()
				}
			} else { // a face
				nl = cv3{0, 0, math.Copysign(1, q.z)}
				if e := (rad - (R - bev)) / bev; e > 0 && rad > 0 {
					nl = nl.mul(1-float64(0.6*e)).madd(cv3{q.x / rad, q.y / rad, 0}, float64(0.6*e)).norm()
				}
			}
			ncam := dc.mul(nl.x).madd(ec, nl.y).madd(ac, nl.z)
			shade := ncam.dot(sc.light)
			// Globular lumps: the protein's surface isn't smooth.
			phi := math.Atan2(q.y, q.x)
			if !small && sp < 1 {
				var lump float64
				if zout == zs1 && zs1 < zc1 {
					lump = chrNoise2(float64(phi*4.5), float64(q.z*1.3), uint32(4721+j&7))
				} else {
					lump = chrNoise2(float64(q.x*1.4)+float64(q.z*0.3), float64(q.y*1.4), uint32(4725+j&7))
				}
				shade += float64(0.7 * (1 - sp) * (lump - 0.5))
			}
			sc.p.sub(int(math.Floor(float64((phi+math.Pi)*1.3))) + 16*int(math.Copysign(1, q.z)+1))
			mat, seam := chrHistone(phi, q.z)
			if sm > 0.5 { // too small for the four to tell apart: the faces warm, the rim rose
				mat, seam = matChrH4, 0
				if zout == zs1 && zs1 < zc1 {
					mat = matChrH3
				}
			}
			if zout == zs1 && zs1 < zc1 { // the two faces' histones meet round the rim's middle
				seam = math.Max(seam, 1-math.Abs(q.z)/0.35)
			}
			ink, dens := uint8(inkNear), vis
			if !small && seam > 0.35 {
				shade = math.Min(shade, 0.2)
			}
			switch {
			case shade > 0.9 && !small:
				// A sheen fixed to the surface, so it turns with the octamer.
				if hash01(int(math.Floor(q.x*2.5))*7919+int(math.Floor(q.y*2.5))*104729+int(math.Floor(q.z*2.5))*31+j, 4722) < 0.45 {
					mat = matDNALit
				}
			case shade > 0.32:
			case shade > 0.02:
				mat, ink = matChrShade, inkMid
			default:
				mat, ink, dens = matNone, inkFar, float64(vis*0.8)
			}
			sc.p.c.use(mat)
			sc.p.plot(px, py, float64((cc.z+z)*k), ink, dens)
		}
	}
}

// chrSmall is how far the nucleosomes are drawn as a textbook would at small sizes: the
// octamer swelled to fill the disc, the DNA a thinner line round its rim.
func chrSmall(k float64) float64 { return 1 - chrSmooth(1.4, 2.8, k) }

// chrSpool is how far the nucleosome close up is drawn as a spool (around level 1): the DNA a
// little slimmer and the octamer filling out to it, so the wrap reads as thread on a spool,
// each turn half sunk in the rim with a gap to the next.
func chrSpool(L float64) float64 { return chrBump(0.35, 0.8, 1.4, 1.9, L) }

// h1 draws linker histone H1's globular domain sitting on the dyad, just outside the DNA,
// where the entering and leaving linkers cross.
func (sc *chrScene) h1(n *chrNuc, j int, vis float64) {
	cam := &sc.camA
	k := cam.k
	R := chrH1R
	cc := cam.view(n.c.madd(n.d, chrShR+chrDNAR+float64(0.8*R)))
	sx, sy, _ := cam.screen(cc)
	rx, ry := float64(R*k*chrAspect)+1, float64(R*k)+1
	for py := int(math.Floor(sy - ry)); py <= int(math.Ceil(sy+ry)); py++ {
		Y := (sc.box.cy-float64(py))/k - cc.y
		for px := int(math.Floor(sx - rx)); px <= int(math.Ceil(sx+rx)); px++ {
			X := (float64(px)-sc.box.cx)/float64(k*chrAspect) - cc.x
			d2 := float64(X*X) + float64(Y*Y)
			if d2 > float64(R*R) {
				continue
			}
			zz := math.Sqrt(float64(R*R) - d2)
			nrm := cv3{X / R, Y / R, zz / R}
			shade := nrm.dot(sc.light)
			if k > 1.6 {
				shade += float64(0.3 * (chrNoise2(float64(X*2.2), float64(Y*2.2), uint32(4741+j&3)) - 0.5))
			}
			mat, ink, dens := matChrH1, uint8(inkNear), vis
			switch {
			case shade > 0.92 && k > 1.6 && hash01(int(math.Floor(X*3))*7919+int(math.Floor(Y*3))*104729, 4742) < 0.5:
				mat = matDNALit
			case shade < 0.05:
				mat, ink, dens = matNone, inkFar, float64(0.8*vis)
			case shade < 0.4:
				mat, ink = matChrShade, inkMid
			}
			sc.p.c.use(mat)
			sc.p.plot(px, py, float64((cc.z+zz)*k), ink, dens)
		}
	}
}

// chrTailDefs are the histone tails: where each leaves the octamer (angle from the dyad, height
// up the a axis, as shares of the drum) and its histone; the second copy of each histone is
// the first turned about the dyad.
var chrTailDefs = [4]struct {
	phi, h float64
	mat    pixelMat
}{
	{0.55, 0.15, matChrH3},
	{1.55, 0.75, matChrH4},
	{2.45, 0.05, matChrH2B},
	{3.0, -0.6, matChrH2A},
}

// tails draws the histone tails: floppy strands reaching out past the DNA.
func (sc *chrScene) tails(n *chrNuc, j int, vis float64) {
	if vis <= 0 {
		return
	}
	cam := &sc.camA
	for i, td := range chrTailDefs {
		for copy := 0; copy < 2; copy++ {
			phi, h := td.phi, td.h
			if copy == 1 {
				phi, h = -phi, -h
			}
			seed := j*31 + i*2 + copy
			sc.p.c.use(td.mat)
			length := 2 + float64(1.8*hash01(seed, 4731))
			steps := int(length * cam.k * 1.6)
			for s := 0; s <= steps; s++ {
				u := float64(s) / float64(max(steps, 1))
				ang := phi + float64(0.35*math.Sin(float64(u*5)+float64(6.28*hash01(seed, 4732))))
				rad := chrShR + 0.4 + float64(u*length)
				ht := float64(h*chrCoreH) + float64(0.9*math.Sin(float64(u*4)+float64(6.28*hash01(seed, 4733))))
				pt := n.c.madd(n.d, float64(rad*math.Cos(ang))).madd(n.e, float64(rad*math.Sin(ang))).madd(n.a, ht)
				x, y, z := cam.proj(pt)
				sc.p.plot(roundInt(x), roundInt(y), z, inkMid, float64(vis*(0.75-float64(0.45*u))))
			}
		}
	}
}

// labelled reports base pair b inside the label's footprint (once it has landed).
func (sc *chrScene) labelled(b float64) bool {
	l := sc.label
	return l.on && l.age >= chrLabelFlash/2 && math.Abs(b-chrLabelBP) <= 5
}
