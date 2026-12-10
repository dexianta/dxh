package pixel

import "math"

// Drawing the dna scene. Everything is placed in "world" units — vertical dots, with x
// divided by the dots' aspect so circles stay round — on a frame (U up the tilted axis, V
// across it, W towards the viewer), then projected with a slight look down. A small depth
// buffer gives the near side of the helix the last word.

const dnaAspect = 1.15 // terminal dots are a little narrower than tall

// dnaGeom places the helix on the canvas.
type dnaGeom struct {
	cx, cy      float64 // the middle of the axis (world)
	ux, uy      float64 // up the axis (world, y down)
	vx, vy      float64 // across it: (across, up, towards the viewer) is right-handed
	b           float64 // world units per base pair along the axis
	r           float64 // the helix radius
	rt          float64 // the backbone tube's radius
	half        float64 // half the axis length drawn
	top, bottom float64 // where the helix fades out (dots)
	ce, se      float64 // cos, sin of the look down
}

// dnaFrame stands the helix in the open area, top leaning right, as tall as the area and as
// wide as B-DNA's proportions allow with ~2 turns in view (at most ~40% of the width).
func dnaFrame(c *dotCanvas, an spaceAnchor) dnaGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, bw := w/2, w
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, bw, top, bottom = an.cx, 2*an.r, an.top, math.Min(an.bottom, float64(c.h))
	}
	bh := bottom - top
	ct, stl := math.Cos(dnaTilt), math.Sin(dnaTilt)
	pitchPerDiameter := dnaPerTurn / (2 * dnaRadius)
	d := math.Min(0.42*bw/dnaAspect, bh/ct/(dnaTurns*pitchPerDiameter))
	d = math.Max(d, 12)
	r := d / 2
	return dnaGeom{
		cx: cx / dnaAspect, cy: (top + bottom) / 2,
		ux: stl, uy: -ct, vx: ct, vy: stl,
		b: r / dnaRadius, r: r, rt: math.Max(1.2, float64(0.12*r)),
		half: bh/2/ct + r, top: top, bottom: bottom,
		ce: math.Cos(dnaTipView), se: math.Sin(dnaTipView),
	}
}

// project maps a point on the helix's frame — a up the axis, l across, d towards the viewer
// (world units) — to dots, and its depth.
func (g dnaGeom) project(a, l, d float64) (x, y, z float64) {
	s := float64(a*g.ce) - float64(d*g.se) // looking down a little: the far side rides higher
	wx := g.cx + float64(s*g.ux) + float64(l*g.vx)
	wy := g.cy + float64(s*g.uy) + float64(l*g.vy)
	return float64(wx * dnaAspect), wy, float64(d*g.ce) + float64(a*g.se)
}

// --- the depth buffer ----------------------------------------------------------------------

type dnaPainter struct {
	c     *dotCanvas
	z     []int16
	edge  func(y int) float64 // fade at the open area's top and bottom
	front []int32             // near backbone dots, for the crossing gaps
}

const dnaZNone = math.MinInt16

func newDNAPainter(c *dotCanvas, scratch []int16, top, bottom float64) *dnaPainter {
	if cap(scratch) < c.w*c.h {
		scratch = make([]int16, c.w*c.h)
	}
	p := &dnaPainter{c: c, z: scratch[:c.w*c.h]}
	for i := range p.z {
		p.z[i] = dnaZNone
	}
	p.edge = func(y int) float64 {
		f := float64(y)
		return dnaSmooth(top, top+10, f) * dnaSmooth(bottom, bottom-10, f)
	}
	return p
}

// plot sets a dot (z in world units, nearer is larger) if nothing nearer holds it. dens < 1
// thins it with a grain fixed to the screen.
func (p *dnaPainter) plot(x, y int, z float64, ink uint8, dens float64) bool {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h {
		return false
	}
	dens *= p.edge(y)
	if dens <= 0 || dens < 1 && hash01(x*7919+y*104729, 4451) >= dens {
		return false
	}
	q := int16(clampF(math.Round(z*64), -32000, 32000))
	k := y*p.c.w + x
	if q < p.z[k] {
		return false
	}
	p.z[k] = q
	p.c.set(x, y, ink)
	return true
}

// gaps opens a dot's gap beside each near backbone dot over whatever lies well behind it,
// so crossings read as over and under.
func (p *dnaPainter) gaps(depth float64) {
	w := p.c.w
	lim := int(depth * 64)
	for _, k := range p.front {
		zf := int(p.z[k])
		x, y := int(k)%w, int(k)/w
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nx, ny := x+d[0], y+d[1]
			if nx < 0 || ny < 0 || nx >= w || ny >= p.c.h {
				continue
			}
			if zn := p.z[ny*w+nx]; zn != dnaZNone && int(zn) < zf-lim {
				p.c.clear(nx, ny)
				p.z[ny*w+nx] = dnaZNone
			}
		}
	}
}

// glow is a soft bead (radius r world units at dots cx, cy): a bright core and a dithered
// halo, in front of everything.
func (p *dnaPainter) glow(cx, cy, r, vis float64, mat pixelMat) {
	if vis <= 0 || r <= 0 {
		return
	}
	p.c.use(mat)
	rx := float64(r * dnaAspect)
	for y := int(math.Floor(cy - r)); y <= int(math.Ceil(cy+r)); y++ {
		for x := int(math.Floor(cx - rx)); x <= int(math.Ceil(cx+rx)); x++ {
			dx, dy := (float64(x)-cx)/dnaAspect, float64(y)-cy
			rr := math.Sqrt(float64(dx*dx)+float64(dy*dy)) / r
			switch {
			case rr > 1:
			case rr < 0.42:
				p.plot(x, y, 900, inkLight, vis)
			default:
				f := (1 - rr) / 0.58
				p.plot(x, y, 890, inkMid, float64(vis*0.75*f*f))
			}
		}
	}
}

// haze is a faint aura with no core, behind everything (it fills only empty dots).
func (p *dnaPainter) haze(cx, cy, r, dens float64, mat pixelMat) {
	if dens <= 0 || r <= 0 {
		return
	}
	p.c.use(mat)
	rx := float64(r * dnaAspect)
	for y := int(math.Floor(cy - r)); y <= int(math.Ceil(cy+r)); y++ {
		for x := int(math.Floor(cx - rx)); x <= int(math.Ceil(cx+rx)); x++ {
			dx, dy := (float64(x)-cx)/dnaAspect, float64(y)-cy
			rr := math.Sqrt(float64(dx*dx)+float64(dy*dy)) / r
			if rr <= 1 {
				p.plot(x, y, -400, inkFar, dens*(1-float64(rr*rr)))
			}
		}
	}
}

// --- the scene ----------------------------------------------------------------------------

type dnaView struct {
	g     dnaGeom
	p     *dnaPainter
	mo    dnaMotion
	clock float64
	les   []dnaLesion
	seq   uint32 // the seed: which sequence this showing reads
}

func drawDNA(c *dotCanvas, an spaceAnchor, st ambientState, s *dnaBio) {
	clock := dnaClock(st)
	drawDNANucleoplasm(c, clock)
	g := dnaFrame(c, an)
	v := &dnaView{g: g, p: newDNAPainter(c, s.zbuf, g.top, g.bottom), mo: dnaMotionAt(st), clock: clock, les: s.active(st), seq: st.seed}
	s.zbuf = v.p.z
	v.aura()
	v.basePairs()
	v.backbone(dnaTrA)
	v.backbone(dnaTrB)
	v.phosphates()
	v.p.gaps(0.9 * g.r)
	for _, l := range v.les {
		v.repair(l)
	}
}

// drawDNANucleoplasm scatters the faint specks of the nucleus — water, ions — and a few free
// nucleotides drifting by, waiting to be built in.
func drawDNANucleoplasm(c *dotCanvas, clock float64) {
	w, h := float64(c.w), float64(c.h)
	n := int(w * h * 0.0022)
	c.use(matNone)
	for i := 0; i < n; i++ {
		x := wrapModF(float64(hash01(i, 4441)*w)+float64(clock*0.004*(hash01(i, 4442)-0.5)), w)
		y := wrapModF(float64(hash01(i, 4443)*h)-float64(clock*0.002*hash01(i, 4448)), h)
		c.set(int(x), int(y), inkFar)
	}
	for i := 0; i < int(w*h*0.00028); i++ {
		c.use(dnaBaseMat(int(hash01(i, 4444) * 4)))
		x := wrapModF(float64(hash01(i, 4445)*w)+float64(clock*0.01*(hash01(i, 4446)-0.5)), w)
		y := wrapModF(float64(hash01(i, 4447)*h)-float64(clock*0.006*hash01(i, 4449)), h)
		c.set(int(x), int(y), inkFar)
		if hash01(i, 4450) < 0.5 { // a few read as a base on its sugar: two dots
			c.set(int(x)+1, int(y), inkFar)
		}
	}
}

// u is the axial position (base pairs up from the middle) of pair k.
func (v *dnaView) u(k int) float64 { return v.mo.z - float64(k) }

// phase is strand tr's angle round the helix at axial position u (pairs). B (running 5'→3'
// up the axis) leads; A follows across the minor groove.
func (v *dnaView) phase(tr int, u float64) float64 {
	ph := 2*math.Pi*wrapModF((u-v.mo.z)/dnaPerTurn, 1) + v.mo.psi
	if tr == dnaTrA {
		ph += dnaMinor * math.Pi
	}
	return ph
}

// out is the side a lesion's kink and opened strand bulge towards (sign across the axis).
func (l dnaLesion) out() float64 {
	if l.from < 0.5 {
		return -1
	}
	return 1
}

// dnaWindowWeight is 1 over pairs lo..hi (as axial positions ulo ≥ uhi), easing to 0 a
// pair and a half beyond.
func dnaWindowWeight(u, a, b float64) float64 {
	switch {
	case u < a:
		return dnaSmooth(a-1.5, a, u)
	case u > b:
		return 1 - dnaSmooth(b, b+1.5, u)
	}
	return 1
}

// offset is how far (radii, across the axis) the helix at u is pushed: a lesion's kink for
// both strands, and the damaged strand bulging out as the repair enzyme opens the helix.
func (v *dnaView) offset(tr int, u float64) float64 {
	var c float64
	for _, l := range v.les {
		if l.age >= dnaRpEnd {
			continue
		}
		a := float64(l.age)
		ul := v.u(l.k) - 0.5
		kink := float64(0.35*dnaSmooth(dnaRpHit, dnaRpDimer, a)) * (1 - dnaSmooth(dnaRpArrive, dnaRpOpen, a))
		c += float64(l.out() * kink * math.Max(0, 1-math.Abs(u-ul)/4))
		if l.track == tr && l.age >= dnaRpDimer && l.age < dnaRpCut {
			lo, hi := l.window()
			w := dnaWindowWeight(u, v.u(hi)-0.5, v.u(lo)+0.5)
			c += float64(l.out() * 0.6 * dnaSmooth(dnaRpDimer, dnaRpOpen, a) * w)
		}
	}
	return c
}

// point is strand tr's backbone at axial position u, at radius rad (radii): dots and depth,
// and its phase.
func (v *dnaView) point(tr int, u, rad float64) (x, y, z, ph float64) {
	ph = v.phase(tr, u)
	r := v.g.r
	l := float64(r*v.offset(tr, u)) + float64(r*rad*math.Sin(ph))
	x, y, z = v.g.project(float64(u*v.g.b), l, float64(r*rad*math.Cos(ph)))
	return x, y, z, ph
}

// has reports strand tr having nucleotide k (not cut out by a repair).
func (v *dnaView) has(tr, k int) bool {
	for _, l := range v.les {
		if l.track == tr && l.inGap(k) {
			return false
		}
	}
	return true
}

// patched reports nucleotide k of strand tr being fresh repair DNA.
func (v *dnaView) patched(tr, k int) bool {
	for _, l := range v.les {
		if l.track == tr && l.patched(k) {
			return true
		}
	}
	return false
}

// visible is the range of pairs on screen (axial positions within the drawn length).
func (v *dnaView) visible() (k0, k1 int) {
	h := v.g.half / v.g.b
	return int(math.Floor(v.mo.z - h)), int(math.Ceil(v.mo.z + h))
}

// aura is a faint glow along the helix, behind everything.
func (v *dnaView) aura() {
	g := v.g
	v.p.c.use(matNone)
	reach := float64(1.5 * g.r)
	for y := int(g.top); y < int(g.bottom); y++ {
		// The axis crosses this row at a = (y - cy)/uy.
		a := (float64(y) - g.cy) / g.uy
		ax := g.cx + float64(a*g.ux)
		x0, x1 := int((ax-reach)*dnaAspect), int((ax+reach)*dnaAspect)
		for x := x0; x <= x1; x++ {
			l := math.Abs(float64(x)/dnaAspect-ax) / reach
			v.p.plot(x, y, -500, inkFar, float64(0.1*(1-l))*(1-l))
		}
	}
}

// backbone draws strand tr's sugar-phosphate backbone as a lit tube: a highlight along its
// upper-left edge, shadow on the far edge, and the strand behind the axis dimmer.
// dnaSliceGap is the most dots apart the backbone's cross-sections may fall on screen.
const dnaSliceGap = 0.5

func (v *dnaView) backbone(tr int) {
	g := v.g
	// The light comes from up the axis, the left and in front.
	const lu, lv, lw = 0.62, -0.52, 0.59
	speed := 1 + float64(2*math.Pi*dnaRadius/dnaPerTurn)
	step := 0.3 / speed // pairs per sample, at most
	h := g.half / g.b
	// Cross-sections come at most dnaSliceGap dots apart on screen, so the tube fills solid.
	// Spaced evenly along the axis instead, they fell up to 3 dots apart where the strand
	// sweeps sideways over a crest; the gaps between them read as stripes fixed to the
	// screen, the strand slid under them as it turned, and the crests shimmered.
	for u := -h; u <= h; {
		x, y, z, ph := v.point(tr, u, 1)
		// The tube's direction on screen, from a neighbouring sample, and across it.
		x2, y2, _, _ := v.point(tr, u+step, 1)
		du := step
		if d := math.Hypot(x2-x, y2-y); d > dnaSliceGap {
			du = float64(step*dnaSliceGap) / d
		}
		uNow := u
		u += du
		k := int(math.Floor(v.mo.z - uNow + 0.5))
		if !v.has(tr, k) {
			continue
		}
		tx, ty := (x2-x)/dnaAspect, y2-y
		tl := math.Hypot(tx, ty)
		if tl == 0 {
			continue
		}
		nx, ny := -ty/tl, tx/tl // across the tube (world, y down)
		// Its components along the axis (up) and across it, to light it.
		nu, nvv := float64(nx*g.ux)+float64(ny*g.uy), float64(nx*g.vx)+float64(ny*g.vy)
		near := math.Cos(ph)
		mat := matDNAStrand
		if v.patched(tr, k) {
			mat = matDNAEnzyme
		}
		for o := -g.rt; o <= g.rt+1e-9; o += 0.55 {
			t := o / g.rt
			bulge := math.Sqrt(math.Max(0, 1-float64(t*t)))
			shade := float64(t*(float64(nu*lu)+float64(nvv*lv))) + float64(bulge*lw)
			shade *= 0.62 + float64(0.38*(near+1)/2)
			px := roundInt(x + float64(o*nx*dnaAspect))
			py := roundInt(y + float64(o*ny))
			pz := z + float64(bulge*g.rt)
			ink, m, dens := uint8(inkNear), mat, 1.0
			switch {
			case near < -0.2:
				// Behind the axis: a faint grey strand, thinning as it goes round the back.
				ink, m, dens = inkFar, matNone, 0.35+float64(0.35*(near+1)/0.8)
				if shade > 0.55 {
					ink, dens = inkMid, 0.7
				}
			case shade > 0.86 && near > 0.2:
				m = matDNALit // same ink as the body, so a cell turns bright only where most of it is
			case shade > 0.3:
				if near < 0.35 { // round the side: thinner
					dens = 0.55 + float64(0.45*(near+0.2)/0.55)
				}
			default:
				ink, m, dens = inkMid, matNone, 0.8
			}
			v.p.c.use(m)
			if v.p.plot(px, py, pz, ink, dens) && near > 0.3 && math.Abs(t) < 0.5 {
				v.p.front = append(v.p.front, int32(py*v.p.c.w+px))
			}
		}
	}
}

// phosphates punctuates each backbone with a bead between nucleotides.
func (v *dnaView) phosphates() {
	g := v.g
	k0, k1 := v.visible()
	pr := math.Max(0.9, float64(0.55*g.rt))
	for _, tr := range [2]int{dnaTrA, dnaTrB} {
		for k := k0; k <= k1; k++ {
			if !v.has(tr, k) || !v.has(tr, k+1) {
				continue
			}
			u := v.u(k) - 0.5
			x, y, z, ph := v.point(tr, u, 1)
			near := math.Cos(ph)
			ink, mat := uint8(inkNear), matDNALit
			if near < 0 {
				ink, mat = inkMid, matDNAStrand
			}
			if v.patched(tr, k) {
				mat = matDNAEnzyme
			}
			v.p.c.use(mat)
			rx := float64(pr * dnaAspect)
			for py := int(math.Floor(y - pr)); py <= int(math.Ceil(y+pr)); py++ {
				for px := int(math.Floor(x - rx)); px <= int(math.Ceil(x+rx)); px++ {
					dx, dy := (float64(px)-x)/dnaAspect, float64(py)-y
					if float64(dx*dx)+float64(dy*dy) <= float64(pr*pr)+0.15 {
						v.p.plot(px, py, z+float64(1.15*g.rt), ink, 1)
					}
				}
			}
		}
	}
}

// basePairs draws each pair as its two bases reaching in from the backbones: a stem for the
// sugar link, then the base's rings — two (fused) for a purine, A or G, which reaches further,
// one for a pyrimidine, C or T — and across the gap between them their hydrogen bonds, two
// dots for A–T and three for G–C.
func (v *dnaView) basePairs() {
	k0, k1 := v.visible()
	for k := k0; k <= k1; k++ {
		v.basePair(k)
	}
}

func (v *dnaView) basePair(k int) {
	g := v.g
	u := v.u(k)
	inner := 1 - float64(0.8*g.rt/g.r)
	ax, ay, az, aph := v.point(dnaTrA, u, inner)
	bx, by, bz, bph := v.point(dnaTrB, u, inner)
	baseA := dnaTrackBase(v.seq, dnaTrA, k)
	hasA, hasB := v.has(dnaTrA, k), v.has(dnaTrB, k)
	paired := hasA && hasB
	for _, l := range v.les {
		if l.unpaired(k) {
			paired = false
		}
	}
	// The purine takes the longer share of the span.
	fa := 0.43
	if !dnaPyrimidine(baseA) {
		fa = 0.57
	}
	mx, my, mz := ax+float64((bx-ax)*fa), ay+float64((by-ay)*fa), az+float64((bz-az)*fa)
	span := math.Hypot((bx-ax)/dnaAspect, by-ay)
	gap := math.Min(1.1, float64(0.08*span)) / math.Max(span, 1e-9) // as a share of the span
	if hasA {
		reach := 1 - gap/fa
		if !paired {
			reach = 0.8
		}
		v.base(dnaTrA, k, ax, ay, az, mx, my, mz, reach, math.Cos(aph))
	}
	if hasB {
		reach := 1 - gap/(1-fa)
		if !paired {
			reach = 0.8
		}
		v.base(dnaTrB, k, bx, by, bz, mx, my, mz, reach, math.Cos(bph))
	}
	// Hydrogen bonds across the middle: 2 for A–T, 3 for G–C.
	if paired && span > 7 && g.b >= 4.5 {
		rows := []float64{-1, 1}
		if baseA == dnaG || baseA == dnaC {
			rows = []float64{-1.2, 0, 1.2}
		}
		v.p.c.use(matNone)
		for _, r := range rows {
			px, py := mx+float64(r*g.ux*dnaAspect), my+float64(r*g.uy)
			if mz > -0.4*g.r {
				v.p.plot(roundInt(px), roundInt(py), mz, inkNear, 1)
			}
		}
	}
}

// base draws one base from its backbone end (x0, y0) towards the pair's middle (x1, y1),
// reaching that share of the way.
func (v *dnaView) base(tr, k int, x0, y0, z0, x1, y1, z1, reach, near float64) {
	g := v.g
	b := dnaTrackBase(v.seq, tr, k)
	mat := dnaBaseMat(b)
	// A welded dimer leans towards its partner and turns violet.
	var lean float64
	for _, l := range v.les {
		if l.track == tr && l.age >= dnaRpHit && l.age < dnaRpCut && (k == l.k || k == l.k+1) {
			mat = matDNAUV
			lean = float64(0.3*g.b) * dnaSmooth(dnaRpHit, dnaRpDimer, float64(l.age))
			if k == l.k+1 {
				lean = -lean
			}
		}
	}
	dx, dy, dz := float64((x1-x0)*reach), float64((y1-y0)*reach), float64((z1-z0)*reach)
	length := math.Hypot(dx/dnaAspect, dy)
	n := int(math.Ceil(length * 1.4))
	if n < 1 {
		return
	}
	purine := !dnaPyrimidine(b)
	thick := g.b >= 4.5 && length > 5
	rings := 1
	if purine {
		rings = 2
	}
	stem := 0.3 // the sugar link's share of the length
	v.p.c.use(mat)
	for s := 0; s <= n; s++ {
		t := float64(s) / float64(n)
		// The dimer's lean grows towards the base's inner end.
		lx, ly := float64(lean*t*g.ux*dnaAspect), float64(lean*t*g.uy)
		x, y := x0+float64(dx*t)+lx, y0+float64(dy*t)+ly
		z := z0 + float64(dz*t)
		ink, dens := dnaInk(z, g.r), 1.0
		if near < -0.35 {
			dens = 0.7
		}
		if !thick || t < stem {
			v.p.plot(roundInt(x), roundInt(y), z, ink, dens)
			continue
		}
		// The rings: an outline across the stem, closed at each ring's ends.
		f := (t - stem) / (1 - stem) * float64(rings)
		edge := f < 0.12 || f > float64(rings)-0.12 || rings == 2 && math.Abs(f-1) < 0.12
		for _, r := range [3]float64{-1, 0, 1} {
			if r == 0 && !edge {
				continue
			}
			v.p.plot(roundInt(x+float64(r*g.ux*dnaAspect)), roundInt(y+float64(r*g.uy)), z, ink, dens)
		}
	}
}

// dnaInk is a dot's ink by depth (z in world units against the helix radius r).
func dnaInk(z, r float64) uint8 {
	switch {
	case z > 0.3*r:
		return inkNear
	case z > -0.4*r:
		return inkMid
	}
	return inkFar
}

// repair draws Enter's story at lesion l: the photon, the flash, the dimer's violet haze,
// the repair enzyme, the cuts, the cut-out stretch floating away, and the final seal.
func (v *dnaView) repair(l dnaLesion) {
	if l.age >= dnaRpEnd {
		return
	}
	g := v.g
	a := float64(l.age)
	ul := v.u(l.k) - 0.5
	tx, ty, _, _ := v.point(l.track, ul, 1)
	// Out from the helix, across the axis (dots).
	ox, oy := float64(l.out()*g.vx*dnaAspect), float64(l.out()*g.vy)
	// The photon: a violet streak falling on the dimer out of the open space.
	if l.age < dnaRpHit {
		dx, dy := float64(ox*0.8)+float64(g.ux*0.6*dnaAspect), float64(oy*0.8)+float64(g.uy*0.6)
		reach := math.Max(56, float64(g.r*4))
		t := float64(l.age+1) / dnaRpHit
		hx, hy := tx+float64(dx*reach*(1-t)), ty+float64(dy*reach*(1-t))
		v.p.c.use(matDNAUV)
		for s := 0; s < 30; s++ {
			ink, dens := uint8(inkLight), 1.0
			if s > 9 {
				ink, dens = inkNear, 1-float64(s-9)/21
			}
			v.p.plot(roundInt(hx+float64(dx*float64(s))), roundInt(hy+float64(dy*float64(s))), 1000, ink, dens)
		}
	}
	// The flash where it lands, and a violet ring spreading from it.
	if f := a - dnaRpHit; f >= 0 && f < 7 {
		if f < 2 {
			v.p.glow(tx, ty, 3-f, 1, matFlash)
		}
		v.p.c.use(matDNAUV)
		rr := 3 + float64(0.3*g.r*f)
		ink := uint8(inkLight)
		if f >= 3 {
			ink = inkNear
		}
		for s, n := 0, int(rr*7); s < n; s++ {
			ang := 2 * math.Pi * float64(s) / float64(n)
			v.p.plot(roundInt(tx+float64(rr*dnaAspect*math.Cos(ang))), roundInt(ty+float64(rr*math.Sin(ang))), 950, ink, 1-f/7)
		}
	}
	// The dimer glows faintly violet until it's cut out.
	if l.age >= dnaRpHit && l.age < dnaRpCut {
		pulse := 0.5 + float64(0.5*math.Sin(a*0.5))
		v.p.haze(tx, ty, math.Max(4, float64(0.5*g.r)), 0.35+float64(0.2*pulse), matDNAUV)
	}
	lo, hi := l.window()
	ulo, uhi := v.u(lo)+0.5, v.u(hi)-0.5 // the window's ends, up the axis
	// The incisions: a spark at each end of the stretch to come out.
	if l.age >= dnaRpOpen && l.age < dnaRpCut+2 {
		for _, e := range [2]float64{ulo, uhi} {
			sx, sy, _, _ := v.point(l.track, e, 1)
			v.p.glow(sx, sy, 1.6, 1, matFlash)
		}
	}
	// The excised stretch, dimer and all, curling away and dissolving.
	if l.age >= dnaRpCut && l.age < dnaRpGone {
		t := (a - dnaRpCut) / (dnaRpGone - dnaRpCut)
		v.oligo(l, lo, hi, 0.9+float64(2.4*dnaSmooth(0, 1, t)), t, 1-float64(t*t))
	}
	// The repair enzyme: drifts in, settles on the lesion, follows the refill, leaves.
	ex := ul
	if l.age >= dnaRpGone {
		f := clampF(float64(l.filled())+0.5, 0, float64(hi-lo+1))
		if dnaPlus(l.track) {
			ex = ulo - f
		} else {
			ex = uhi + f
		}
	}
	in := dnaSmooth(dnaRpDimer-4, dnaRpArrive, a)
	leave := dnaSmooth(dnaRpSealed, dnaRpEnd, a)
	// It sits on the damaged strand, a little out from it; it comes from and leaves for the
	// open side.
	off := float64((1-in)*3.2) + float64(leave*2.5) + 0.25
	ph := v.phase(l.track, ex)
	lat := v.offset(l.track, ex) + math.Sin(ph) + float64(l.out()*off)
	cx, cy, _ := g.project(float64(ex*g.b), float64(g.r*lat), float64(g.r*math.Cos(ph)))
	v.p.glow(cx, cy, math.Max(3, float64(0.42*g.r)), in*(1-leave), matDNAEnzyme)
	// Ligase's seal: a spark where the patch meets the old strand.
	if l.age >= dnaRpFilled && l.age < dnaRpSealed+2 {
		e := ulo // the patch's 3' end: down the axis for A, up it for B
		if dnaPlus(l.track) {
			e = uhi
		}
		sx, sy, _, _ := v.point(l.track, e, 1)
		v.p.glow(sx, sy, 1.8, 1, matFlash)
	}
}

// oligo draws the cut-out stretch lo..hi of the damaged strand as a loose single strand,
// lifted out across the axis and curling, its bases (the dimer violet) pointing back.
func (v *dnaView) oligo(l dnaLesion, lo, hi int, lift, curl, vis float64) {
	g := v.g
	mid := (v.u(lo) + v.u(hi)) / 2
	at := func(u float64) (float64, float64, float64) {
		d := u - mid
		uu := mid + float64(d*(1-float64(0.35*curl)))
		lat := float64(g.r * l.out() * (lift + float64(0.06*curl*d*d)))
		return g.project(float64(uu*g.b), lat, float64(0.3*g.r))
	}
	v.p.c.use(matDNAStrand)
	px, py, _ := at(v.u(lo) + 0.5)
	for s := 1; s <= (hi-lo+1)*6; s++ {
		x, y, _ := at(v.u(lo) + 0.5 - float64(s)/6)
		v.seg(px, py, x, y, 800, inkNear, vis)
		px, py = x, y
	}
	for k := lo; k <= hi; k++ {
		x, y, _ := at(v.u(k))
		mat := dnaBaseMat(dnaTrackBase(v.seq, l.track, k))
		if k == l.k || k == l.k+1 {
			mat = matDNAUV
		}
		v.p.c.use(mat)
		bx := x - float64(l.out()*0.45*g.r*g.vx*dnaAspect)
		by := y - float64(l.out()*0.45*g.r*g.vy)
		v.seg(x, y, bx, by, 800, inkNear, vis)
	}
	hx, hy, _ := at(v.u(l.k) - 0.5)
	v.p.haze(hx, hy, math.Max(4, float64(0.45*g.r)), float64(0.45*vis), matDNAUV)
}

// seg draws a straight run of dots at one depth.
func (v *dnaView) seg(x0, y0, x1, y1, z float64, ink uint8, dens float64) {
	n := int(math.Ceil(math.Max(math.Abs(x1-x0), math.Abs(y1-y0))))
	for s := 0; s <= n; s++ {
		t := float64(s) / float64(max(n, 1))
		v.p.plot(roundInt(x0+float64((x1-x0)*t)), roundInt(y0+float64((y1-y0)*t)), z, ink, dens)
	}
}
