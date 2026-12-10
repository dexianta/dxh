package pixel

import "math"

// /pixel mitosis: the division — chromosomes condensing, captured, aligned and pulled apart; the
// spindle that does it; the furrow that cuts the cell in two; and Enter's photoactivation.

// mitKaryotype is the fly's haploid set: arm lengths (cell radii), how far out on the metaphase
// plate the chromosome sits, and how wide its arms open there.
var mitKaryotype = [4]struct{ long, short, rho, open float64 }{
	{0.25, 0.23, 0.36, 0.55}, // chromosome 2: metacentric
	{0.28, 0.26, 0.43, 0.50}, // chromosome 3: metacentric, the largest
	{0.27, 0.03, 0.27, 0.00}, // X: acrocentric
	{0.05, 0.035, 0.07, 0.4}, // chromosome 4: the dot
}

// mitChromTimes is when chromosome i's kinetochores are captured: first one sister (by the pole
// on side first), then the other, and when it has finished congressing to the plate.
func mitChromTimes(l mitLife, i int) (tA, tB, done, first float64) {
	tA = mitPrometa + 0.01 + 0.03*hash01(i, l.salt+41)
	tB = tA + 0.008 + 0.017*hash01(i, l.salt+42)
	first = 1
	if hash01(i, l.salt+43) < 0.5 {
		first = -1
	}
	return tA, tB, tB + 0.065, first
}

// mitAttached counts the kinetochores attached to the spindle at u (of 16).
func mitAttached(l mitLife, u float64) int {
	n := 0
	for i := 0; i < 8; i++ {
		tA, tB, _, _ := mitChromTimes(l, i)
		if u >= tA {
			n++
		}
		if u >= tB {
			n++
		}
	}
	return n
}

type mitVec [3]float64 // (p, q, z): along the axis, across it, and towards the viewer

// mitTilt is how far the spindle leans out of the image plane: the metaphase plate is seen a
// little obliquely, as a narrow lens rather than a line.
const mitTilt = 0.38

// view is where along the axis a point appears once the tilt is taken into account.
func (a mitVec) view() float64 { return a[0] + float64(a[2]*mitTilt) }

func (a mitVec) add(b mitVec) mitVec { return mitVec{a[0] + b[0], a[1] + b[1], a[2] + b[2]} }
func (a mitVec) scale(k float64) mitVec {
	return mitVec{float64(a[0] * k), float64(a[1] * k), float64(a[2] * k)}
}
func (a mitVec) lerp(b mitVec, t float64) mitVec {
	return mitVec{a[0] + float64((b[0]-a[0])*t), a[1] + float64((b[1]-a[1])*t), a[2] + float64((b[2]-a[2])*t)}
}
func (a mitVec) unit() mitVec {
	n := math.Sqrt(float64(a[0]*a[0]) + float64(a[1]*a[1]) + float64(a[2]*a[2]))
	if n < 1e-9 {
		return mitVec{1, 0, 0}
	}
	return mitVec{a[0] / n, a[1] / n, a[2] / n}
}

// mitChromatid is one sister chromatid, ready to draw, in the mother's frame.
type mitChromatid struct {
	cen        mitVec // its centromere
	kin        mitVec // its kinetochore
	ctrl, tip  [2]mitVec
	length     [2]float64
	wiggle     float64 // prophase: the thread still coils
	phase      float64
	width      float64 // fraction of full thickness
	bright     float64
	kinVis     float64
	pole       float64 // the pole it faces: +1 or -1
	attachedAt float64
}

// mitChromatids places all 16 chromatids at u: condensing in their territories (centromeres at
// the chromocentre, arms reaching across the nucleus), captured and carried to the plate,
// oscillating there, then pulled to the poles and unwinding.
func mitChromatids(l mitLife, rabl, rn, u, T float64) [16]mitChromatid {
	var out [16]mitChromatid
	cond := mitCond(u)
	res := smoothstep(0.30, 0.37, u) // the sisters resolve
	dec := smoothstep(0.70, 0.815, u)
	anaA := smoothstep(mitAnaphase-0.005, 0.665, u)
	drag := smoothstep(mitAnaphase, 0.60, u)
	tl := smoothstep(0.64, 0.72, u)
	pd := mitPoleDist(u)
	jost := smoothstep(mitPrometa, 0.36, u) * (1 - smoothstep(0.45, 0.50, u))
	kinVis := smoothstep(mitPrometa, mitPrometa+0.03, u) * (1 - smoothstep(mitTelophase, 0.70, u))
	az := 2 * math.Pi * hash01(l.n, varyMix(l.seed, 8501))
	rl := rabl - l.theta
	for i := 0; i < 8; i++ {
		kar := mitKaryotype[i/2]
		h := func(k uint32) float64 { return hash01(i, l.salt+50+k) }
		tA, tB, done, first := mitChromTimes(l, i)
		// Where it sits on the plate: pairs at the four quarters, homologues side by side.
		slot := float64((i + 2*int(hash01(l.n, varyMix(l.seed, 8502))*4)) % 8)
		phi := az + slot*math.Pi/4 + 0.3*(h(1)-0.5)
		rho := kar.rho * (0.25 + 0.75*h(2))
		plate := mitVec{0, float64(rho * math.Cos(phi)), float64(rho * math.Sin(phi))}
		// Arms reach outward in the plate, flopping a little towards one pole or the other.
		pa1 := mitVec{1.3 * (h(3) - 0.5), math.Cos(phi + kar.open), math.Sin(phi + kar.open)}.unit()
		pa2 := mitVec{1.3 * (h(4) - 0.5), math.Cos(phi - kar.open), math.Sin(phi - kar.open)}.unit()
		// Its territory in the nucleus: centromere at the chromocentre, arms reaching away.
		// The centromeres sit round the chromocentre; the arms fan out across the nucleus.
		fan := (float64((i*3)%8)+0.5)/8 - 0.5 + 0.08*(h(8)-0.5)
		ca := rl + math.Pi/2*fan*2.2
		// As they condense they draw in from the chromocentre, spreading through the nucleus.
		reach := rn * (0.58 - 0.75*cond*(0.3+0.7*h(13)))
		spread := rn * (0.16 + 0.42*cond)
		terr := mitVec{float64(reach*math.Cos(rl)) + float64(spread*math.Cos(ca+math.Pi/2)),
			float64(reach*math.Sin(rl)) + float64(spread*math.Sin(ca+math.Pi/2)), 0.3 * (h(7) - 0.5)}
		ta := rl + math.Pi + (2.6+2.4*cond)*fan
		ta1 := mitVec{math.Cos(ta), math.Sin(ta), 0.4 * (h(9) - 0.5)}.unit()
		ta2 := mitVec{math.Cos(ta + 0.22), math.Sin(ta + 0.22), 0.4 * (h(10) - 0.5)}.unit()
		nT := mitVec{-ta1[1], ta1[0], 0}
		if nT[0] < 0 {
			nT = nT.scale(-1)
		}
		cong := smoothstep(tB, done, u)
		turn := smoothstep(tA, done, u)
		mono := smoothstep(tA, tA+0.012, u) * (1 - cong)
		cen := terr.lerp(plate, cong)
		cen[0] += first * 0.1 * mono
		cen[0] += jost * 0.03 * (2*noise1(T/31+float64(i)*3.1, l.salt+61) - 1)
		cen[1] += jost * 0.02 * (2*noise1(T/37+float64(i)*1.9, l.salt+62) - 1)
		// On the plate it oscillates gently, back and forth along the axis.
		osc := smoothstep(done, done+0.02, u) * (1 - anaA)
		cen[0] += osc * 0.022 * math.Sin(2*math.Pi*wrapModF(T/85+h(11), 1))
		nrm := nT.lerp(mitVec{1, 0, 0}, turn).unit()
		a1 := ta1.lerp(pa1, turn).unit()
		a2 := ta2.lerp(pa2, turn).unit()
		delta := (0.004 + 0.02*res) * (1 + 0.3*smoothstep(tB, done, u))
		splay := 0.032 * res
		stretch := 1 + 2.4*(1-cond)
		if u > 0.5 {
			stretch = 1 - 0.3*tl
		}
		focus := 1.0
		for s := 0; s < 2; s++ {
			side := float64(s*2 - 1)
			ch := &out[i*2+s]
			ch.pole = side
			ch.attachedAt = tB
			if side == first {
				ch.attachedAt = tA
			}
			c := cen.add(nrm.scale(side * delta))
			if anaA > 0 {
				c[0] = c[0] + float64((side*(pd-0.2)-c[0])*anaA)
				squeeze := 1 - 0.45*tl
				c[1], c[2] = float64(c[1]*squeeze), float64(c[2]*squeeze)
			}
			focus = 1 - 0.4*smoothstep(0.22, 0.45, math.Abs(c[2]))
			ch.cen = c
			ch.kin = c.add(nrm.scale(side * 0.034))
			back := mitVec{-side, 0, 0}
			for a := 0; a < 2; a++ {
				dir, L := a1, kar.long
				if a == 1 {
					dir, L = a2, kar.short
				}
				L *= stretch
				base := dir.add(back.scale(0.45 * drag)).unit()
				tipDir := dir.add(back.scale(1.5 * drag)).unit()
				ch.ctrl[a] = c.add(base.scale(L * 0.5)).add(nrm.scale(side * splay * 0.3))
				ch.tip[a] = c.add(tipDir.scale(L)).add(nrm.scale(side * splay))
				ch.length[a] = L
			}
			ch.wiggle = 0.045 * (1 - cond) * (1 - smoothstep(0.5, 0.6, u))
			ch.phase = 2 * math.Pi * h(12)
			ch.width = (0.2 + 0.8*cond*cond) * (1 - 0.45*dec)
			ch.bright = (0.35 + 0.65*cond) * focus
			if u > 0.5 {
				ch.bright = (1 - dec) * focus
			}
			ch.bright = math.Min(1, ch.bright*(0.86+0.28*h(14))) // each condenses at its own pace
			ch.kinVis = kinVis
		}
	}
	return out
}

// mitBezier is a point on the quadratic curve a → (b) → c.
func mitBezier(a, b, c mitVec, t float64) mitVec {
	w0, w1, w2 := float64((1-t)*(1-t)), float64(2*(1-t)*t), float64(t*t)
	return mitVec{
		float64(w0*a[0]) + float64(w1*b[0]) + float64(w2*c[0]),
		float64(w0*a[1]) + float64(w1*b[1]) + float64(w2*c[1]),
		float64(w0*a[2]) + float64(w1*b[2]) + float64(w2*c[2]),
	}
}

// drawMitChromatid draws one chromatid's two arms as thick glowing strokes: a bright core, a
// DAPI-blue body and a faint halo.
func drawMitChromatid(c *dotCanvas, v *mitView, f mitAxes, ch *mitChromatid) {
	if ch.bright <= 0.03 {
		return
	}
	full := math.Max(0.6, 0.019*v.r)
	wd := math.Max(0.4, full*ch.width)
	for a := 0; a < 2; a++ {
		// A fixed number of samples (thinned below), so a stroke doesn't re-sample itself
		// every time its length ticks over.
		n := int(v.r0*1.8) + 2
		var px, py float64
		for k := 0; k <= n; k++ {
			t := float64(k) / float64(n)
			pt := mitBezier(ch.cen, ch.ctrl[a], ch.tip[a], t)
			if ch.wiggle > 0 {
				// Prophase: the thread still coils about its course.
				w := ch.wiggle * math.Sin(ch.phase+t*ch.length[a]*24)
				dp, dq := ch.tip[a][0]-ch.cen[0], ch.tip[a][1]-ch.cen[1]
				if l := math.Hypot(dp, dq); l > 1e-6 {
					pt[0], pt[1] = pt[0]-float64(w*dq/l), pt[1]+float64(w*dp/l)
				}
			}
			wx, wy := f.world(pt.view(), pt[1])
			sx, sy := v.screen(wx, wy)
			if k > 0 && math.Abs(sx-px) < 0.35 && math.Abs(sy-py) < 0.35 {
				continue
			}
			px, py = sx, sy
			taper := 1 - 0.35*smoothstep(0.75, 1, t)
			mitStamp(c, sx, sy, wd*taper, ch.bright)
		}
	}
}

// mitStamp paints one disc of a chromosome stroke.
func mitStamp(c *dotCanvas, sx, sy, wd, b float64) {
	reach := int(math.Ceil(wd + 1))
	ix, iy := roundInt(sx), roundInt(sy)
	for oy := -reach; oy <= reach; oy++ {
		for ox := -reach - 1; ox <= reach+1; ox++ {
			x, y := ix+ox, iy+oy
			d := math.Hypot((float64(x)-sx)/mitStretch, float64(y)-sy)
			switch {
			case d <= wd*0.62:
				switch {
				case b > 0.75 || (b > 0.5 && mitGrain(x, y, 8801) < (b-0.5)/0.25):
					mitDot(c, x, y, inkNear, matMitChromosome)
				case b > 0.3:
					mitDot(c, x, y, inkMid, matMitDNA)
				default:
					if dither(x, y, b*2.5) {
						mitDot(c, x, y, inkFar, matMitDNADim)
					}
				}
			case d <= wd:
				switch {
				case b > 0.75 || (b > 0.5 && mitGrain(x, y, 8802) < (b-0.5)/0.25):
					mitDot(c, x, y, inkMid, matMitDNA)
				default:
					if dither(x, y, b*1.6) {
						mitDot(c, x, y, inkFar, matMitDNADim)
					}
				}
			case d <= wd+0.95:
				if dither(x, y, b*0.25) {
					mitDot(c, x, y, inkFar, matMitDNADim)
				}
			}
		}
	}
}

// mitFibre draws a microtubule bundle from (p0, q0) to (p1, q1) in the mother's frame, through
// the control point (pc, qc).
func mitFibre(c *dotCanvas, v *mitView, f mitAxes, p0, q0, pc, qc, p1, q1, dens float64, ink uint8, m pixelMat) {
	if dens <= 0.02 {
		return
	}
	a, b, e := mitVec{p0, q0, 0}, mitVec{pc, qc, 0}, mitVec{p1, q1, 0}
	n := int(math.Hypot(p1-p0, (q1-q0)*mitStretch)*v.r*1.3) + 2
	for k := 0; k <= n; k++ {
		pt := mitBezier(a, b, e, float64(k)/float64(n))
		wx, wy := f.world(pt[0], pt[1])
		sx, sy := v.screen(wx, wy)
		X, Y := roundInt(sx), roundInt(sy)
		if dither(X, Y, dens) {
			mitDot(c, X, Y, ink, m)
		}
	}
}

// mitMother is life cur's cell at u: the interphase cell it grew from, its outline, its
// nucleus, and its centrosomes on their way to becoming the spindle's poles.
type mitMother struct {
	cl                     mitCell
	f                      mitAxes
	sh                     mitShape
	nu                     mitNucleus
	poleX, poleY, poleSide [2]float64
	settle                 float64 // 0 → 1 as the centrosomes take their places as poles
}

func mitMotherAt(prev, cur mitLife, u float64) mitMother {
	var m mitMother
	m.cl = mitCellAt(prev, cur, u+mitBirthAge, true)
	kx, ky := prev.kept()
	m.cl.shift(-kx, -ky)
	m.f = mitAxesAt(m.cl.x, m.cl.y, cur.theta)
	e := mitElong(u)
	m.sh = mitShape{
		d:  mitLobe*e + (mitLobeApart-mitLobe)*smoothstep(0.785, mitAbscission, u),
		rL: m.cl.rc * (1 - (1-mitLobe)*e),
		f:  mitFurrow(u),
	}
	m.nu = m.cl.nuc
	if u >= mitProphase {
		m.nu.fill *= 1 - smoothstep(0.24, mitPrometa+0.01, u)
		m.nu.nucleolus *= 1 - smoothstep(0.235, 0.30, u)
		m.nu.brk = smoothstep(mitPrometa, mitPrometa+0.04, u)
		m.nu.env = 1 - smoothstep(mitPrometa+0.03, 0.42, u)
	}
	// The centrosomes: side by side in G2, they part round the nucleus in prophase and, once
	// the envelope is down, take their places as the spindle's poles.
	sep := smoothstep(mitProphase+0.005, 0.33, u)
	m.settle = smoothstep(mitPrometa, 0.42, u)
	pd := mitPoleDist(u)
	prep := mitPrepAngle(prev.poleAngle(prev.sigma), cur)
	toPlus := mitAngleTo(prep, cur.theta)
	for i := 0; i < 2; i++ {
		side := 1.0
		if (i == 0) != (toPlus > 0) {
			side = -1
		}
		psi := m.cl.psi[i]
		if u >= mitProphase {
			dest := cur.poleAngle(side)
			psi = prep + float64((m.cl.psi[i]-prep)*(1-sep)) + float64(mitAngleTo(prep, dest)*sep)
		}
		ox, oy := m.nu.x+float64(m.cl.orbit*math.Cos(psi)), m.nu.y+float64(m.cl.orbit*math.Sin(psi))
		ax, ay := m.f.world(side*pd, 0)
		m.poleX[i], m.poleY[i] = ox+float64((ax-ox)*m.settle), oy+float64((ay-oy)*m.settle)
		m.poleSide[i] = side
	}
	return m
}

// drawMitMother draws life cur's cell at u, from G2 through cytokinesis.
func drawMitMother(c *dotCanvas, v *mitView, prev, cur, next mitLife, u, T float64) {
	if u < mitProphase {
		cl := mitCellAt(prev, cur, u+mitBirthAge, true)
		kx, ky := prev.kept()
		cl.shift(-kx, -ky)
		drawMitCell(c, v, cl, T)
		return
	}
	m := mitMotherAt(prev, cur, u)
	cl, f, sh, nu := m.cl, m.f, m.sh, m.nu
	poleX, poleY, poleSide, settle := m.poleX, m.poleY, m.poleSide, m.settle
	pd := mitPoleDist(u)
	ring := smoothstep(0.60, 0.66, u)
	sty := cl.style(ring)
	sty.granules = 1 - smoothstep(0.80, mitAbscission, u)
	sty.nr = nu.rn * (1 - nu.brk)
	drawMitBody(c, v, f, sh, sty, T)

	b := cl.bounds(sh, true)
	drawMitArray(c, v, &b, poleX[0], poleY[0], cl.ia, T)
	drawMitNucleus(c, v, nu, T)
	mature := smoothstep(mitProphase, 0.32, u) * (1 - smoothstep(0.70, 0.84, u))
	drawMitCentrosome(c, v, poleX[1], poleY[1], mature, cl.fade)
	drawMitCentrosome(c, v, poleX[0], poleY[0], mature, cl.fade)
	if u < mitProphase+0.002 {
		return
	}

	// Asters: microtubules radiating from each centrosome, kept out of the nucleus while it
	// stands, and (once there is a spindle) out of the spindle's own cone.
	aster := smoothstep(mitProphase, 0.30, u) * (1 - smoothstep(0.76, 0.84, u))
	if aster > 0.01 {
		ab := cl.bounds(sh, nu.env > 0.5)
		ab.nr = nu.rn
		ab.density, ab.brightTo = 0.7, 0.05
		for i := 0; i < 2; i++ {
			toward := math.Atan2(f.oy-poleY[i], f.ox-poleX[i])
			for k := 0; k < 15; k++ {
				a := 2 * math.Pi * (float64(k) + 0.7*hash01(k+i*31, cur.salt+71)) / 15
				if settle > 0.5 && math.Abs(mitAngleTo(toward, a)) < 0.75 {
					continue
				}
				life := 0.45 + 0.55*noise1(T/41+float64(k*2+i)*3.7, cur.salt+72)
				length := (0.22 + 0.42*hash01(k+i*31, cur.salt+73)) * aster * life
				mitMarch(c, v, &ab, poleX[i], poleY[i], a, 0.8*(hash01(k+i*31, cur.salt+74)-0.5), length)
			}
		}
	}

	// The chromosomes, and the spindle that moves them.
	if mitCond(u) <= 0 && u < 0.5 {
		drawMitDaughterNuclei(c, v, f, cur, next, u, T)
		return
	}
	chroms := mitChromatids(cur, prev.poleAngle(prev.sigma), nu.rn, u, T)
	spindle := settle
	if spindle > 0.01 {
		var lp [2]float64 // the poles' positions along the axis, in this frame
		for i := 0; i < 2; i++ {
			lp[i], _ = f.local(poleX[i], poleY[i])
		}
		poleAt := func(side float64) (float64, float64) {
			i := 0
			if poleSide[1] == side {
				i = 1
			}
			return f.local(poleX[i], poleY[i])
		}
		// Kinetochore fibres: each captured kinetochore tethered to its pole.
		kf := 1 - smoothstep(mitTelophase, 0.705, u)
		for j := range chroms {
			ch := &chroms[j]
			on := smoothstep(ch.attachedAt, ch.attachedAt+0.012, u) * kf * spindle
			if on <= 0.02 {
				continue
			}
			p0, q0 := poleAt(ch.pole)
			p1, q1 := ch.kin.view(), ch.kin[1]
			mitFibre(c, v, f, p0, q0, (p0+p1)/2, q0+float64((q1-q0)*1.22), p1, q1, 0.9*on, inkMid, matMitTubule)
			// a second, fainter strand of the bundle beside it
			mitFibre(c, v, f, p0, q0+0.02, (p0+p1)/2, q0+float64((q1-q0)*1.3)+0.02, p1, q1+0.018, 0.45*on, inkMid, matMitTubule)
		}
		// The spindle's soft glow: tubulin everywhere between the fibres.
		if glow := spindle * smoothstep(0.36, 0.45, u) * (1 - smoothstep(0.60, 0.68, u)); glow > 0.02 {
			drawMitSpindleGlow(c, v, f, poleAt, glow)
		}
		// Interpolar microtubules, overlapping across the equator.
		ip := smoothstep(0.36, 0.44, u) * (1 - smoothstep(0.70, 0.78, u)) * spindle
		for _, side := range [2]float64{-1, 1} {
			p0, q0 := poleAt(side)
			for k := 0; k < 8; k++ {
				qt := (float64(k)/7 - 0.5) * 0.6
				end := -side * (0.08 + 0.16*hash01(k+int(side+1)*20, cur.salt+81))
				q1 := qt + side*0.015
				ink, m := inkFar, matMitTubuleDim
				if k%3 == 1 {
					ink, m = inkMid, matMitTubule
				}
				mitFibre(c, v, f, p0, q0, (p0+end)/2, q1*1.25, end, q1, 0.42*ip, ink, m)
			}
		}
		// The central spindle: bundles of overlapping microtubules between the separating sets,
		// squeezed by the furrow into the midbody — dark at its very centre (the Flemming body).
		cs := smoothstep(0.585, 0.65, u)
		if cs > 0.01 {
			mb := smoothstep(0.76, 0.81, u)
			span := (pd-0.5)*(1-mb) + 0.15*mb
			room := math.Min(1, sh.half(0)*0.8/0.26)
			for k, qt := range [5]float64{-0.2, -0.1, 0, 0.1, 0.2} {
				n := int(2*span*v.r*1.3) + 2
				for s := 0; s <= n; s++ {
					p := -span + 2*span*float64(s)/float64(n)
					if mb > 0.3 && math.Abs(p) < 0.024 {
						continue
					}
					// Pinched at the midzone by the furrow, splaying towards the nuclei.
					x := math.Abs(p) / math.Max(span, 1e-6)
					q := qt * (room + (1-room)*x) * (0.75 + 0.35*x)
					wx, wy := f.world(p, q+0.01*math.Sin(float64(k)*2.3+p*7))
					sx, sy := v.screen(wx, wy)
					X, Y := roundInt(sx), roundInt(sy)
					switch {
					case math.Abs(p) < 0.075+0.05*mb && dither(X, Y, cs):
						mitDot(c, X, Y, inkNear, matMitTubule)
					case dither(X, Y, 0.55*cs):
						mitDot(c, X, Y, inkMid, matMitTubule)
					}
				}
			}
		}
	}
	drawMitDaughterNuclei(c, v, f, cur, next, u, T)
	for j := range chroms {
		drawMitChromatid(c, v, f, &chroms[j])
	}
	// Kinetochores: a magenta pair at each centromere, one facing each pole.
	for j := range chroms {
		ch := &chroms[j]
		if ch.kinVis*ch.bright <= 0.2 {
			continue
		}
		wx, wy := f.world(ch.kin.view(), ch.kin[1])
		sx, sy := v.screen(wx, wy)
		ink := inkLight
		if ch.kinVis*ch.bright < 0.5 {
			ink = inkNear
		}
		mitDot(c, roundInt(sx), roundInt(sy), ink, matMitKinetochore)
		if v.r > 34 { // big enough to show each as a short bar along the plate
			qx, qy := f.world(ch.kin.view(), ch.kin[1]+0.9/v.r)
			qsx, qsy := v.screen(qx, qy)
			mitDot(c, roundInt(qsx), roundInt(qsy), ink, matMitKinetochore)
		}
	}
}

// drawMitDaughterNuclei draws the two nuclei re-forming in telophase round each set of
// chromatids: envelope fragments gathering, chromatin unwinding into them.
func drawMitDaughterNuclei(c *dotCanvas, v *mitView, f mitAxes, cur, next mitLife, u, T float64) {
	g := u - mitAbscission
	rn, fill, nucleolus, env := mitNucleusAt(g)
	if env <= 0 && fill <= 0 {
		return
	}
	pd := mitPoleDist(u)
	for _, side := range [2]float64{-cur.sigma, cur.sigma} {
		salt := next.salt
		if side != cur.sigma {
			salt += 4099
		}
		x, y := f.world(side*(pd-mitNucBack), 0)
		drawMitNucleus(c, v, mitNucleus{x: x, y: y, rn: rn, fill: fill, nucleolus: nucleolus, env: env,
			rabl: cur.poleAngle(side), salt: salt, fade: 1}, T)
	}
}

// drawMitRemnant draws the midbody left behind by abscission, riding on one daughter as it
// fades away.
func drawMitRemnant(c *dotCanvas, v *mitView, cur, next mitLife, g float64) {
	fade := 1 - smoothstep(0, 0.08, g)
	if fade <= 0.02 {
		return
	}
	kept := hash01(cur.n, 8601) < 0.5
	cl := mitCellAt(cur, next, g, kept)
	side := cur.sigma
	if !kept {
		side = -side
	}
	f := mitAxesAt(0, 0, cur.theta)
	// It sat between the daughters; it stays on the inheriting one's surface.
	mid := side * (math.Hypot(cl.x, cl.y) - cl.rc - 0.005)
	span := 0.15 * (1 - 0.4*smoothstep(0, 0.08, g))
	n := int(2*span*v.r*1.3) + 2
	for s := 0; s <= n; s++ {
		p := -span + 2*span*float64(s)/float64(n)
		if math.Abs(p) < 0.024 {
			continue
		}
		wx, wy := f.world(mid+p, 0)
		sx, sy := v.screen(wx, wy)
		X, Y := roundInt(sx), roundInt(sy)
		if dither(X, Y, fade) {
			mitDot(c, X, Y, inkNear, matMitTubule)
		}
	}
	wx, wy := f.world(mid, 0)
	sx, sy := v.screen(wx, wy)
	if fade > 0.3 {
		mitDot(c, roundInt(sx), roundInt(sy)-1, inkMid, matMitActin)
		mitDot(c, roundInt(sx), roundInt(sy)+1, inkMid, matMitActin)
	}
}

// drawMitPhotoactivation is Enter: a laser pulse switches on photoactivatable tubulin. On a
// spindle the marked bar splits in two and each half flows to its pole (poleward flux);
// elsewhere the marked patch spreads and fades.
func drawMitPhotoactivation(c *dotCanvas, v *mitView, prev, cur, next mitLife, u float64, st ambientState) {
	age := st.eventAge()
	ph := st.eventPhase()
	eu, _ := mitClock(st.eventPos, st.drift)
	f := mitAxesAt(0, 0, cur.theta)
	ev := st.eventKey()
	if mitSpindleOn(eu) && u < mitAbscission {
		pd := mitPoleDist(u)
		// Where the laser marks: classically a bar across the middle that splits and flows to
		// both poles; on other Enters a bar further out, on one half-spindle or both, that
		// flows to its own pole.
		from, sides := 0.02, [2]float64{-1, 1}
		if st.chance(8711, ev, 0.6) {
			from = 0.1 + float64(0.16*(st.vary(8712, ev)+1)/2)
			if st.chance(8713, ev, 0.6) {
				one := 1.0
				if st.vary(8714, ev) < 0 {
					one = -1
				}
				sides = [2]float64{one, one}
			}
		}
		off := from + (pd-0.13-from)*0.85*ph
		if from == 0.02 {
			off = 0.02 + (pd-0.15)*0.85*ph
		}
		dens := 1 - 0.6*ph
		for si, side := range sides {
			if si == 1 && sides[0] == sides[1] {
				break
			}
			p := side * off
			half := 0.34*math.Sqrt(math.Max(0, 1-(p/pd)*(p/pd))) + 0.04
			n := int(2*half*v.r*1.2) + 2
			for k := 0; k <= n; k++ {
				q := -half + 2*half*float64(k)/float64(n)
				for _, dp := range [4]float64{-1.4, -0.45, 0.45, 1.4} {
					wx, wy := f.world(p+dp/v.r, q)
					sx, sy := v.screen(wx, wy)
					X, Y := roundInt(sx), roundInt(sy)
					core := math.Abs(dp) < 1
					if !dither(X, Y, dens) {
						continue
					}
					if core && age < 13 {
						mitDot(c, X, Y, inkLight, matFlash)
					} else if core || age < 6 {
						mitDot(c, X, Y, inkNear, matMitTubule)
					}
				}
			}
		}
		if age < 2 {
			gp := 0.0
			if sides[0] == sides[1] {
				gp = sides[0] * from
			}
			mitLaserGlint(c, v, f, gp, 0)
		}
		return
	}
	// No spindle: mark a patch of the microtubule array near the centrosome (or the midbody).
	var tx, ty float64
	// Each Enter aims a little round from the classic spot (up to ~70° either way), a little
	// nearer or further out.
	turn, reach := float64(1.2*st.vary(8715, ev)), 0.2+float64(0.07*st.vary(8716, ev))
	switch {
	case u >= mitAbscission:
		cl := mitCellAt(cur, next, u-mitAbscission, true)
		x0, y0 := cl.centrosome(0)
		a := cl.psi[0] + turn
		tx, ty = x0+float64(reach*math.Cos(a)), y0+float64(reach*math.Sin(a))
	case u >= 0.68:
		tx, ty = 0, 0
	default:
		// Beside a centrosome, out in its microtubules, away from the nucleus.
		m := mitMotherAt(prev, cur, u)
		ox, oy := m.poleX[0]-m.nu.x, m.poleY[0]-m.nu.y
		l := math.Max(1e-6, math.Hypot(ox, oy))
		if turn != 0 {
			cs, sn := math.Cos(turn), math.Sin(turn)
			ox, oy = float64(ox*cs)-float64(oy*sn), float64(ox*sn)+float64(oy*cs)
		}
		tx, ty = m.poleX[0]+float64(reach*ox/l), m.poleY[0]+float64(reach*oy/l)
	}
	r := (0.1 + 0.22*ph) * v.r
	dens := 0.95 * math.Pow(1-ph, 1.1)
	sx, sy := v.screen(tx, ty)
	for y := int(sy - r - 1); y <= int(sy+r+1); y++ {
		for x := int(sx - r*mitStretch - 1); x <= int(sx+r*mitStretch+1); x++ {
			d := math.Hypot((float64(x)-sx)/mitStretch, float64(y)-sy) / r
			if d > 1 || !dither(x, y, dens*(1-0.6*d*d)) {
				continue
			}
			if age < 12 && d < 0.55-0.03*float64(age) {
				mitDot(c, x, y, inkLight, matFlash)
			} else {
				mitDot(c, x, y, inkNear, matMitTubule)
			}
		}
	}
	if age < 2 {
		wx, wy := f.local(tx, ty)
		mitLaserGlint(c, v, f, wx, wy)
	}
}

// mitLaserGlint is the laser pulse itself: a small white star.
func mitLaserGlint(c *dotCanvas, v *mitView, f mitAxes, p, q float64) {
	wx, wy := f.world(p, q)
	sx, sy := v.screen(wx, wy)
	x, y := roundInt(sx), roundInt(sy)
	for d := -3; d <= 3; d++ {
		mitDot(c, x+d, y, inkLight, matFlash)
		if d >= -2 && d <= 2 {
			mitDot(c, x, y+d, inkLight, matFlash)
		}
	}
}

// drawMitSpindleGlow fills the spindle's spindle-shaped body with a faint, grainy glow.
func drawMitSpindleGlow(c *dotCanvas, v *mitView, f mitAxes, poleAt func(float64) (float64, float64), glow float64) {
	pm, _ := poleAt(-1)
	pp, _ := poleAt(1)
	mid, half := (pm+pp)/2, (pp-pm)/2
	if half <= 0.05 {
		return
	}
	width := 0.36
	n := int(half * v.r * 2.2)
	for i := -n; i <= n; i++ {
		p := mid + half*float64(i)/float64(n)
		x := math.Abs(p-mid) / half
		w := width * math.Pow(math.Max(0, 1-x*x), 0.75)
		m := int(w * v.r * 2.2)
		for j := -m; j <= m; j++ {
			q := w * float64(j) / float64(max(1, m))
			wx, wy := f.world(p, q)
			sx, sy := v.screen(wx, wy)
			X, Y := roundInt(sx), roundInt(sy)
			d := glow * 0.11 * (1 - float64(j*j)/float64(max(1, m*m))) * (1 - 0.5*x)
			if mitGrain(X, Y, 8701) < d {
				mitDot(c, X, Y, inkFar, matMitTubuleDim)
			}
		}
	}
}
