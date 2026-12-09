package pixel

import "math"

// Drawing the dna scene: the molecule's strands and base pairs go through a small depth
// buffer so the near side of the helix hides the far side, and a one-dot gap opens behind a
// near backbone where it crosses something further back.

const dnaAspect = 1.15 // terminal dots are a little narrower than tall

// dnaGeom places the molecule on the canvas.
type dnaGeom struct {
	ox, oy float64 // where the axis is at base-pair coordinate 0
	ux, uy float64 // along the axis
	vx, vy float64 // across it: (across, along, towards the viewer) is right-handed
	b      float64 // dots per base pair along the axis
	rl     float64 // the helix radius across the axis, in dots
	sub    int     // samples per base pair along a backbone
}

// dnaFrame lays the molecule along the open area's longer side: upright in the column beside
// the chat, lying down on a wide screen. Its size keeps B-DNA's proportions (rise to radius)
// and leaves room either side for the daughters.
func dnaFrame(c *dotCanvas, an spaceAnchor) dnaGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, cy, bw, bh := w/2, (top+bottom)/2, w, bottom-top
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, cy, bw, bh = an.cx, an.top+float64(openH*0.5), 2*an.r, openH
	}
	need := dnaSep + 1 + 0.25 // radii either side of the axis
	var g dnaGeom
	if bh >= bw/dnaAspect {
		b := math.Min(bh*0.92/(dnaBP+1), bw*0.5*0.94/(need*dnaRadius*dnaAspect))
		b = clampF(math.Floor(b), 4, 8)
		g = dnaGeom{uy: 1, vx: -1, b: b, rl: dnaRadius * b * dnaAspect}
		// Base pairs a whole number of dots apart, each on its own cell row.
		g.oy = math.Floor(cy-float64(b*dnaBP/2)) - float64(0.5*b) + 1
		g.oy -= float64(wrapMod(int(g.oy+float64(0.5*b)), 4)) - 1
		g.ox = math.Floor(cx)
	} else {
		b := math.Min(bw*0.9/(dnaBP+1), bh*0.5*0.94/(need*dnaRadius/dnaAspect))
		b = clampF(math.Floor(b), 3, 9)
		g = dnaGeom{ux: 1, vy: 1, b: b, rl: dnaRadius * b / dnaAspect}
		g.ox = math.Floor(cx-float64(b*dnaBP/2)) - float64(0.5*b)
		g.ox = math.Floor(g.ox+float64(0.5*b)) - float64(0.5*b)
		g.oy = math.Floor(cy)
	}
	g.sub = int(clampF(math.Ceil(g.rl*0.55), 4, 14))
	return g
}

// at maps axis position x (base pairs) and an offset across the axis (radii) to dots.
func (g dnaGeom) at(x, lat float64) (float64, float64) {
	a, l := float64(x*g.b), float64(lat*g.rl)
	return g.ox + float64(a*g.ux) + float64(l*g.vx), g.oy + float64(a*g.uy) + float64(l*g.vy)
}

// --- the depth buffer ----------------------------------------------------------------------

type dnaPainter struct {
	c     *dotCanvas
	z     []int16
	front []int32 // near backbone dots, for the crossing gaps
	grain int     // where on the molecule the next run is: its dissolve grain moves with it
}

const dnaZNone = math.MinInt16

func newDNAPainter(c *dotCanvas, scratch []int16) *dnaPainter {
	if cap(scratch) < c.w*c.h {
		scratch = make([]int16, c.w*c.h)
	}
	p := &dnaPainter{c: c, z: scratch[:c.w*c.h]}
	for i := range p.z {
		p.z[i] = dnaZNone
	}
	return p
}

// dnaInk is a dot's ink by depth (z in radii, +1 nearest).
func dnaInk(z float64) uint8 {
	switch {
	case z > 0.3:
		return inkNear
	case z > -0.4:
		return inkMid
	}
	return inkFar
}

// plot sets a dot if nothing nearer holds it; dens < 1 dithers it out.
func (p *dnaPainter) plot(x, y int, z float64, ink uint8, dens float64) bool {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h || dens <= 0 {
		return false
	}
	if dens < 1 && !dither(x, y, dens) {
		return false
	}
	q := int16(clampF(math.Round(z*256), -32000, 32000))
	k := y*p.c.w + x
	if q < p.z[k] {
		return false
	}
	p.z[k] = q
	p.c.set(x, y, ink)
	return true
}

// seg draws a straight run of dots from (x0, y0) at depth z0 to (x1, y1) at z1. Backbones
// further back are dotted, so they read dimmer.
func (p *dnaPainter) seg(x0, y0, z0, x1, y1, z1, dens float64, backbone bool) {
	p.segInk(x0, y0, z0, x1, y1, z1, dens, backbone, inkNone)
}

// segInk is seg in a fixed ink (inkNone: by depth).
func (p *dnaPainter) segInk(x0, y0, z0, x1, y1, z1, dens float64, backbone bool, fixed uint8) {
	n := int(math.Ceil(math.Max(math.Abs(x1-x0), math.Abs(y1-y0))))
	if n < 1 {
		n = 1
	}
	for s := 0; s <= n; s++ {
		t := float64(s) / float64(n)
		x, y := roundInt(x0+float64((x1-x0)*t)), roundInt(y0+float64((y1-y0)*t))
		z := z0 + float64((z1-z0)*t)
		if backbone && z < -0.35 && (x+y)&1 == 1 {
			continue
		}
		// Dissolving in or out: a grain fixed to the molecule (not to the screen, which would
		// twinkle as the helix turns), not a lattice.
		if dens < 1 && hash01(p.grain*64+s, 4451) >= dens {
			continue
		}
		ink := fixed
		if ink == inkNone {
			ink = dnaInk(z)
		}
		if p.plot(x, y, z, ink, 1) && backbone && z > 0.35 {
			p.front = append(p.front, int32(y*p.c.w+x))
		}
	}
}

// gaps opens a dot's gap either side of each near backbone dot over whatever lies well
// behind it, so crossings read as over and under.
func (p *dnaPainter) gaps() {
	w := p.c.w
	for _, k := range p.front {
		zf := int(p.z[k])
		x, y := int(k)%w, int(k)/w
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nx, ny := x+d[0], y+d[1]
			if nx < 0 || ny < 0 || nx >= w || ny >= p.c.h {
				continue
			}
			nk := ny*w + nx
			if zn := p.z[nk]; zn != dnaZNone && int(zn) < zf-200 {
				p.c.clear(nx, ny)
				p.z[nk] = dnaZNone
			}
		}
	}
}

// glow is a soft bead: a bright core and a dithered halo, in front of everything.
func (p *dnaPainter) glow(cx, cy, r, vis float64, mat pixelMat) {
	if vis <= 0 || r <= 0 {
		return
	}
	p.c.use(mat)
	for y := int(math.Floor(cy - r)); y <= int(math.Ceil(cy+r)); y++ {
		for x := int(math.Floor(cx - float64(r*dnaAspect))); x <= int(math.Ceil(cx+float64(r*dnaAspect))); x++ {
			dx, dy := (float64(x)-cx)/dnaAspect, float64(y)-cy
			rr := math.Sqrt(float64(dx*dx)+float64(dy*dy)) / r
			if rr > 1 {
				continue
			}
			if rr < 0.45 {
				p.plot(x, y, 3, inkLight, vis)
				continue
			}
			f := (1 - rr) / 0.55
			p.plot(x, y, 2.5, inkMid, vis*0.7*f*f)
		}
	}
}

// haze is a faint dithered aura with no core, behind everything (it fills only empty dots).
func (p *dnaPainter) haze(cx, cy, r, dens float64, mat pixelMat) {
	if dens <= 0 || r <= 0 {
		return
	}
	p.c.use(mat)
	for y := int(math.Floor(cy - r)); y <= int(math.Ceil(cy+r)); y++ {
		for x := int(math.Floor(cx - float64(r*dnaAspect))); x <= int(math.Ceil(cx+float64(r*dnaAspect))); x++ {
			dx, dy := (float64(x)-cx)/dnaAspect, float64(y)-cy
			rr := math.Sqrt(float64(dx*dx)+float64(dy*dy)) / r
			if rr <= 1 {
				p.plot(x, y, -3, inkFar, dens*(1-float64(rr*rr)))
			}
		}
	}
}

// --- the scene ----------------------------------------------------------------------------

type dnaView struct {
	g     dnaGeom
	p     *dnaPainter
	psi   float64 // the helix's turn about its axis
	clock float64
	les   []dnaLesion
}

func drawDNA(c *dotCanvas, an spaceAnchor, st ambientState, s *dnaBio) {
	clock := dnaClock(st)
	drawDNANucleoplasm(c, clock)
	v := &dnaView{g: dnaFrame(c, an), p: newDNAPainter(c, s.zbuf), clock: clock, les: s.active(st)}
	s.zbuf = v.p.z
	v.psi = dnaTurn(st)
	mols := dnaMols(dnaPhase(s.cycleTime(st)))
	for _, m := range mols {
		v.molecule(m)
	}
	v.p.gaps()
	for _, m := range mols {
		v.enzymes(m)
	}
	for _, m := range mols {
		for _, l := range v.les {
			if l.k == m.k {
				v.repair(m, l)
			}
		}
	}
}

// dnaTurn is the helix's angle about its axis: it turns with the clock, a little less eagerly
// with typing than the forks run (so it never strobes) and a little more at rest.
func dnaTurn(st ambientState) float64 {
	spin := float64(st.pos*0.8) + float64(st.drift*dnaIdleRate*1.2)
	return 2 * math.Pi * wrapModF(float64(spin*dnaSpin), 1)
}

// drawDNANucleoplasm scatters the faint specks of the nucleus around the molecule, and a few
// free nucleotides waiting to be built in.
func drawDNANucleoplasm(c *dotCanvas, clock float64) {
	w, h := float64(c.w), float64(c.h)
	n := int(w * h * 0.0022)
	c.use(matNone)
	for i := 0; i < n; i++ {
		x := wrapModF(float64(hash01(i, 4441)*w)+float64(clock*0.004*(hash01(i, 4442)-0.5)), w)
		c.set(int(x), int(hash01(i, 4443)*h), inkFar)
	}
	for i := 0; i < int(w*h*0.00025); i++ {
		c.use(dnaBaseMat(int(hash01(i, 4444) * 4)))
		x := wrapModF(float64(hash01(i, 4445)*w)+float64(clock*0.01*(hash01(i, 4446)-0.5)), w)
		c.set(int(x), int(hash01(i, 4447)*h), inkFar)
	}
}

// phase is strand tr's angle round its helix at axis position x.
func (v *dnaView) phase(tr int, x float64) float64 {
	ph := float64(2*math.Pi*x/dnaPerTurn) + v.psi
	if tr == dnaTrB || tr == dnaTrA2 {
		ph += dnaMinor * math.Pi
	}
	return ph
}

// inDuplex reports strand tr being one of lesion l's double helix.
func (l dnaLesion) inDuplex(tr int) bool {
	switch l.duplex {
	case dnaArmA:
		return tr == dnaTrA || tr == dnaTrA2
	case dnaArmB:
		return tr == dnaTrB || tr == dnaTrB2
	}
	return tr == dnaTrA || tr == dnaTrB
}

// out is the side a lesion's kink and opened strand bulge towards (radii sign).
func (l dnaLesion) out() float64 {
	if l.duplex == dnaArmB || l.duplex == dnaParent && l.from < 0.5 {
		return -1
	}
	return 1
}

// dnaWindowWeight is 1 over pairs lo..hi, easing to 0 a pair and a half beyond.
func dnaWindowWeight(x float64, lo, hi int) float64 {
	a, b := float64(lo), float64(hi)+1
	switch {
	case x < a:
		return dnaSmooth(a-1.5, a, x)
	case x > b:
		return 1 - dnaSmooth(b, b+1.5, x)
	}
	return 1
}

// lat is strand tr's offset across the axis (radii) at x: its daughter's swing, any lesion's
// kink, and the damaged strand bulging out as the repair enzyme opens the helix.
func (v *dnaView) centre(m dnaMol, tr int, x float64) float64 {
	c := float64(m.sep * m.open(x))
	if tr == dnaTrB || tr == dnaTrB2 {
		c = -c
	}
	for _, l := range v.les {
		if l.k != m.k || !l.inDuplex(tr) || l.age >= dnaRpEnd {
			continue
		}
		a := float64(l.age)
		kink := 0.4 * dnaSmooth(dnaRpHit, dnaRpDimer, a) * (1 - dnaSmooth(dnaRpArrive, dnaRpOpen, a))
		c += float64(l.out() * kink * math.Max(0, 1-math.Abs(x-float64(l.i)-1)/4))
	}
	return c
}

func (v *dnaView) bulge(m dnaMol, tr int, x float64) float64 {
	for _, l := range v.les {
		if l.k != m.k || l.track != tr || l.age < dnaRpDimer || l.age >= dnaRpCut {
			continue
		}
		lo, hi := l.window()
		return float64(l.out() * 0.6 * dnaSmooth(dnaRpDimer, dnaRpOpen, float64(l.age)) * dnaWindowWeight(x, lo, hi))
	}
	return 0
}

// point is where strand tr is at axis position x: dots, and depth in radii.
func (v *dnaView) point(m dnaMol, tr int, x float64) (sx, sy, z float64) {
	ph := v.phase(tr, x)
	sx, sy = v.g.at(x+m.shift, v.centre(m, tr, x)+v.bulge(m, tr, x)+math.Sin(ph))
	return sx, sy, math.Cos(ph)
}

// has reports strand tr having its nucleotide at pair i.
func (v *dnaView) has(m dnaMol, tr, i int) bool {
	if i < 0 || i >= dnaBP {
		return false
	}
	if (tr == dnaTrA2 || tr == dnaTrB2) && !m.newAt(tr, i) {
		return false
	}
	for _, l := range v.les {
		if l.k == m.k && l.track == tr && l.inGap(i) {
			return false
		}
	}
	return true
}

// mat is strand tr's backbone colour at pair i: old or new DNA.
func (v *dnaView) mat(m dnaMol, tr, i int) pixelMat {
	if tr == dnaTrA2 || tr == dnaTrB2 {
		return matDNANew
	}
	for _, l := range v.les {
		if l.k == m.k && l.track == tr && l.patched(i) {
			return matDNANew
		}
	}
	return matDNAStrand
}

// fade dissolves the molecule towards the ends of the view, as if it ran on beyond.
func (v *dnaView) fade(m dnaMol, x float64) float64 {
	ends := func(x float64) float64 { return dnaSmooth(0, 2.5, x) * dnaSmooth(dnaBP, dnaBP-2.5, x) }
	return m.vis * math.Min(ends(x), ends(x+m.shift))
}

func (v *dnaView) molecule(m dnaMol) {
	if m.vis <= 0 {
		return
	}
	// Base pairs first, so the backbones win where they meet.
	for i := 0; i < dnaBP; i++ {
		if !m.replicated(i) {
			v.rung(m, i, dnaTrA, dnaTrB)
			continue
		}
		v.rung(m, i, dnaTrA, dnaTrA2)
		v.rung(m, i, dnaTrB, dnaTrB2)
	}
	for _, tr := range [4]int{dnaTrA, dnaTrB, dnaTrA2, dnaTrB2} {
		v.strand(m, tr)
	}
}

func (v *dnaView) strand(m dnaMol, tr int) {
	h := 1 / float64(v.g.sub)
	var px, py, pz float64
	for s := 0; s <= dnaBP*v.g.sub; s++ {
		x := float64(float64(s) * h)
		sx, sy, z := v.point(m, tr, x)
		if s > 0 {
			i := (s - 1) / v.g.sub
			if v.has(m, tr, i) {
				v.p.c.use(v.mat(m, tr, i))
				v.p.grain = (m.k*8+tr)<<12 + s
				v.p.seg(px, py, pz, sx, sy, z, v.fade(m, x-h/2), true)
			}
		}
		px, py, pz = sx, sy, z
	}
}

// dimerTilt is how far (base pairs, along the axis) a base's inner end leans towards its
// welded neighbour: 0 for bases not in a dimer.
func (v *dnaView) dimerTilt(m dnaMol, tr, i int) (float64, bool) {
	for _, l := range v.les {
		if l.k != m.k || l.track != tr || l.age < dnaRpHit || l.age >= dnaRpCut || (i != l.i && i != l.i+1) {
			continue
		}
		t := 0.3 * dnaSmooth(dnaRpHit, dnaRpDimer, float64(l.age))
		if i == l.i+1 {
			t = -t
		}
		return t, true
	}
	return 0, false
}

// rung draws base pair i between strands t1 and t2: both halves if they're paired, else a
// stub for each base present.
func (v *dnaView) rung(m dnaMol, i, t1, t2 int) {
	x := float64(i) + 0.5
	h1, h2 := v.has(m, t1, i), v.has(m, t2, i)
	paired := h1 && h2
	for _, l := range v.les {
		if l.k == m.k && l.inDuplex(t1) && l.inDuplex(t2) && l.unpaired(i) {
			paired = false
		}
		if l.k == m.k && (l.track == t1 || l.track == t2) && l.age >= dnaRpHit+2 && l.age < dnaRpCut && (i == l.i || i == l.i+1) {
			paired = false
		}
	}
	x1, y1, z1 := v.point(m, t1, x)
	x2, y2, z2 := v.point(m, t2, x)
	dens := v.fade(m, x)
	half := func(tr int, ax, ay, az, bx, by, bz, reach float64) {
		mat := dnaBaseMat(dnaTrackBase(m.k, tr, i))
		tilt, dimer := v.dimerTilt(m, tr, i)
		if dimer {
			mat = matDNAUV
			// Lean the inner end along the axis towards the welded neighbour.
			bx += float64(tilt * v.g.b * v.g.ux)
			by += float64(tilt * v.g.b * v.g.uy)
		}
		v.p.c.use(mat)
		const inset = 0.1
		sx, sy, sz := ax+float64((bx-ax)*inset), ay+float64((by-ay)*inset), az+float64((bz-az)*inset)
		ex, ey, ez := ax+float64((bx-ax)*reach), ay+float64((by-ay)*reach), az+float64((bz-az)*reach)
		ink := uint8(inkNone)
		if dimer {
			ink = inkLight
		}
		v.p.grain = (m.k*8+tr)<<12 + i<<1 + 1<<11
		v.p.segInk(sx, sy, sz, ex, ey, ez, dens, false, ink)
	}
	mx, my, mz := (x1+x2)/2, (y1+y2)/2, (z1+z2)/2
	if paired {
		// Each base reaches nearly to the middle: a hair's gap where the hydrogen bonds are.
		gap := 0.86
		if math.Hypot(x2-x1, y2-y1) < 6 {
			gap = 1
		}
		half(t1, x1, y1, z1, mx, my, mz, gap)
		half(t2, x2, y2, z2, mx, my, mz, gap)
		return
	}
	if h1 {
		half(t1, x1, y1, z1, mx, my, mz, 0.9)
	}
	if h2 {
		half(t2, x2, y2, z2, mx, my, mz, 0.9)
	}
}

// enzymes draws the replication machinery: a helicase at each fork, and the polymerases
// behind them — the leading strand's close behind, the lagging strand's at its fragment.
func (v *dnaView) enzymes(m dnaMol) {
	vis := m.enz * m.vis
	if vis <= 0 {
		return
	}
	breathe := 1 + float64(0.06*math.Sin(2*math.Pi*wrapModF(v.clock, 47)/47))
	r := math.Max(2.2, 0.4*v.g.rl/math.Sqrt(dnaAspect)) * breathe
	for _, sgn := range [2]float64{1, -1} {
		lead, lag := dnaTrB2, dnaTrA2
		if sgn < 0 {
			lead, lag = dnaTrA2, dnaTrB2
		}
		// The helicase, prising the strands apart at the fork.
		xf := dnaOrigin + float64(sgn*m.e)
		if xf > -1 && xf < dnaBP+1 {
			v.helicase(m, xf, vis*v.fade(m, clampF(xf, 0, dnaBP)))
		}
		if q := m.e - dnaLead; q > 0 {
			x := dnaOrigin + float64(sgn*q)
			sx, sy := v.g.at(x+m.shift, v.centre(m, lead, x))
			v.p.glow(sx, sy, r, vis*v.fade(m, clampF(x, 0, dnaBP)), matDNAEnzyme)
		}
		// Ligase sealing the nick behind a finished fragment: a brief spark.
		for j := 0; j*dnaFrag < dnaBP; j++ {
			f := (m.e - dnaSealAt(j)) / 0.7
			if f < 0 || f >= 1 {
				continue
			}
			x := dnaOrigin + float64(sgn*(float64(j*dnaFrag)+0.5))
			sx, sy, z := v.point(m, lag, x)
			v.p.c.use(matFlash)
			v.p.plot(roundInt(sx), roundInt(sy), z+2, inkLight, vis*v.fade(m, clampF(x, 0, dnaBP)))
			if f < 0.5 {
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					v.p.plot(roundInt(sx)+d[0], roundInt(sy)+d[1], z+2, inkNear, vis*v.fade(m, clampF(x, 0, dnaBP)))
				}
			}
		}
		q, glow := dnaLagPol(m.e)
		x := dnaOrigin + float64(sgn*q)
		sx, sy := v.g.at(x+m.shift, v.centre(m, lag, x))
		v.p.glow(sx, sy, r*0.9, vis*glow*v.fade(m, clampF(x, 0, dnaBP)), matDNAEnzyme)
	}
}

// helicase is the ring-shaped helicase at a fork: a hollow halo the parent's strands are
// drawn into, where they part.
func (v *dnaView) helicase(m dnaMol, x, vis float64) {
	if vis <= 0 {
		return
	}
	cx, cy := v.g.at(x+m.shift, 0)
	r := math.Max(2.6, 0.5*v.g.rl/math.Sqrt(dnaAspect))
	v.p.c.use(matDNAEnzyme)
	for y := int(math.Floor(cy - r)); y <= int(math.Ceil(cy+r)); y++ {
		for x := int(math.Floor(cx - float64(r*dnaAspect))); x <= int(math.Ceil(cx+float64(r*dnaAspect))); x++ {
			dx, dy := (float64(x)-cx)/dnaAspect, float64(y)-cy
			rr := math.Sqrt(float64(dx*dx)+float64(dy*dy)) / r
			switch {
			case rr > 1:
			case rr > 0.62:
				v.p.plot(x, y, 3, inkLight, vis)
			default:
				v.p.plot(x, y, 2.5, inkMid, vis*0.22)
			}
		}
	}
}

// repair draws Enter's story at lesion l: the photon, the flash, the enzyme, the cut-out
// stretch floating away, and the sparks of the cuts and the final seal.
func (v *dnaView) repair(m dnaMol, l dnaLesion) {
	if l.age >= dnaRpEnd {
		return
	}
	a := float64(l.age)
	tx, ty, _ := v.point(m, l.track, float64(l.i)+1)
	vis := m.vis
	ox, oy := float64(v.g.vx*l.out()), float64(v.g.vy*l.out()) // out from the helix
	// The photon: a violet streak falling on the dimer out of the open space.
	if l.age < dnaRpHit {
		dx, dy := float64(ox*0.8)-float64(v.g.ux*0.6), float64(oy*0.8)-float64(v.g.uy*0.6)
		reach := math.Max(56, v.g.rl*5)
		t := float64(l.age+1) / dnaRpHit
		hx, hy := tx+float64(dx*reach*(1-t)), ty+float64(dy*reach*(1-t))
		v.p.c.use(matDNAUV)
		for s := 0; s < 26; s++ {
			ink, dens := uint8(inkLight), 1.0
			if s > 8 {
				ink, dens = inkNear, 1-float64(s-8)/18
			}
			v.p.plot(roundInt(hx+float64(dx*float64(s))), roundInt(hy+float64(dy*float64(s))), 4, ink, dens*vis)
		}
	}
	// The flash where it lands, and a violet ring spreading from it.
	if f := a - dnaRpHit; f >= 0 && f < 7 {
		if f < 2 {
			v.p.c.use(matFlash)
			v.p.glow(tx, ty, 2.6-f, vis, matFlash)
		}
		v.p.c.use(matDNAUV)
		rr := 2.5 + float64(0.3*v.g.rl*f)
		n := int(rr * 7)
		ink := uint8(inkLight)
		if f >= 3 {
			ink = inkNear
		}
		for s := 0; s < n; s++ {
			ang := 2 * math.Pi * float64(s) / float64(n)
			v.p.plot(roundInt(tx+float64(rr*dnaAspect*math.Cos(ang))), roundInt(ty+float64(rr*math.Sin(ang))), 3.5, ink, vis*(1-f/7))
		}
	}
	// The dimer glows faintly violet until it is cut out.
	if l.age >= dnaRpHit && l.age < dnaRpCut {
		pulse := 0.5 + float64(0.5*math.Sin(a*0.5))
		v.p.haze(tx, ty, math.Max(4, 0.55*v.g.rl), vis*(0.35+float64(0.2*pulse)), matDNAUV)
	}
	lo, hi := l.window()
	// The incisions: a spark at each end of the stretch to come out.
	if l.age >= dnaRpOpen && l.age < dnaRpCut+2 {
		v.p.c.use(matFlash)
		for _, e := range [2]float64{float64(lo), float64(hi) + 1} {
			sx, sy, _ := v.point(m, l.track, e)
			v.p.plot(roundInt(sx), roundInt(sy), 4, inkLight, vis)
			v.p.plot(roundInt(sx+float64(ox)), roundInt(sy+float64(oy)), 4, inkLight, vis)
		}
	}
	// The excised stretch, dimer and all, lifting away and dissolving.
	if l.age >= dnaRpCut && l.age < dnaRpGone {
		t := (a - dnaRpCut) / (dnaRpGone - dnaRpCut)
		lift := 0.6 + float64(2.2*dnaSmooth(0, 1, t))
		v.oligo(m, l, lo, hi, lift, t, vis*(1-float64(t*t)))
	}
	// The repair enzyme: drifts in, settles on the lesion, follows the refill, leaves.
	var ex float64
	switch {
	case l.age < dnaRpGone:
		ex = float64(l.i) + 1
	default:
		f := clampF(float64(l.filled())+0.5, 0, float64(hi-lo+1))
		if dnaPlus(l.track) {
			ex = float64(lo) + f
		} else {
			ex = float64(hi) + 1 - f
		}
	}
	in := dnaSmooth(dnaRpDimer-4, dnaRpArrive, a)
	leave := dnaSmooth(dnaRpSealed, dnaRpEnd, a)
	off := float64((1-in)*3.5) + float64(leave*2.5)
	cx, cy := v.g.at(ex+m.shift, v.centre(m, l.track, ex)+float64(l.out()*(off+0.35)))
	r := math.Max(2.2, 0.5*v.g.rl/math.Sqrt(dnaAspect))
	v.p.glow(cx, cy, r, vis*in*(1-leave), matDNAEnzyme)
	// Ligase's seal: a spark where the patch meets the old strand.
	if l.age >= dnaRpFilled && l.age < dnaRpSealed+2 {
		e := float64(hi) + 1
		if !dnaPlus(l.track) {
			e = float64(lo)
		}
		sx, sy, _ := v.point(m, l.track, e)
		v.p.c.use(matFlash)
		for _, d := range [5][2]int{{0, 0}, {1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			v.p.plot(roundInt(sx)+d[0], roundInt(sy)+d[1], 4, inkLight, vis)
		}
	}
}

// oligo draws the cut-out stretch lo..hi of the damaged strand as a loose single strand,
// lifted lift radii out from where it was, curling as it goes, its bases (the welded dimer
// violet) pointing back at the gap.
func (v *dnaView) oligo(m dnaMol, l dnaLesion, lo, hi int, lift, curl, vis float64) {
	mid := float64(lo+hi+1) / 2
	at := func(x float64) (float64, float64) {
		d := x - mid
		return v.g.at(mid+m.shift+float64(d*(1-float64(0.35*curl))), v.centre(m, l.track, x)+float64(l.out()*(lift+float64(0.05*curl*d*d))))
	}
	v.p.c.use(matDNAStrand)
	px, py := at(float64(lo))
	for s := 1; s <= (hi-lo+1)*4; s++ {
		x := float64(lo) + float64(s)/4
		sx, sy := at(x)
		v.p.seg(px, py, 1, sx, sy, 1, vis, false)
		px, py = sx, sy
	}
	hx, hy := at(float64(l.i) + 1)
	v.p.haze(hx, hy, math.Max(4, 0.5*v.g.rl), vis*0.45, matDNAUV)
	for i := lo; i <= hi; i++ {
		x := float64(i) + 0.5
		ax, ay := at(x)
		mat := dnaBaseMat(dnaTrackBase(m.k, l.track, i))
		if i == l.i || i == l.i+1 {
			mat = matDNAUV
		}
		bx, by := ax-float64(l.out()*0.45*v.g.rl*v.g.vx), ay-float64(l.out()*0.45*v.g.rl*v.g.vy)
		v.p.c.use(mat)
		v.p.seg(ax, ay, 1, bx, by, 1, vis, false)
	}
}
