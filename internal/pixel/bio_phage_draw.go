package pixel

import "math"

// Drawing the phage scene. The head and the sheath are ray-cast dot by dot (so their facets,
// capsomers and rings are sampled crisply at each dot), the rest is splatted from its
// surfaces; a depth buffer sorts it all out. The cell envelope below is drawn in cross
// section, as if cut through the phage's axis.

const t4Aspect = 1.15 // terminal dots are a little narrower than tall

// The light comes from the upper left, in front; ramp thresholds split its value into
// materials.
var (
	t4Light = t4Vec{-0.5, 0.62, 0.6}.unit()
	t4Half  = t4Light.add(t4Vec{0, 0, 1}).unit()
)

// t4Ramp is a material's tones from the highlight down to the deepest shade.
type t4Ramp [5]pixelMat

var (
	// The capsid goes from ivory through a cool pale blue and silver to slate.
	t4CapRamp     = t4Ramp{matPhageCapLit, matPhageTailLit, matPhageCap, matPhageCapShade, matPhageCapDeep}
	t4TailRamp    = t4Ramp{matPhageTailLit, matPhageTail, matPhageTail, matPhageTailDim, matPhageTailDim}
	t4PlateRamp   = t4Ramp{matPhageCapLit, matPhagePlate, matPhagePlate, matPhageTailDim, matPhageTailDim}
	t4WhiskerRamp = t4Ramp{matPhageTail, matPhageTailDim, matPhageTailDim, matPhageTailDim, matPhageTailDim}
	t4GhostRamp   = t4Ramp{matPhageCapShade, matPhageCapShade, matPhageCapDeep, matPhageCapDeep, matPhageTailDim}
)

// t4Shade lights a view-space unit normal: 0 (unlit) … ~1.3 (specular).
func t4Shade(n t4Vec) float64 {
	d := math.Max(0, n.dot(t4Light))
	s := 0.0
	if h := n.dot(t4Half); h > 0.85 {
		s = math.Pow(h, 28)
	}
	return 0.1 + float64(0.82*d) + float64(0.45*s)
}

// t4CosA and t4SinA are cos and sin for small angles, as polynomials (the same on every
// build, and cheap per point).
func t4CosA(a float64) float64 { aa := float64(a * a); return 1 - aa/2 + float64(aa*aa)/24 }
func t4SinA(a float64) float64 { return a - float64(float64(a*a)*a)/6 }

// --- the painter -----------------------------------------------------------------------

type t4Painter struct {
	c     *dotCanvas
	z     []float32
	glass []bool  // dots where the head's shell is a shadowed, see-through facet
	front []int32 // fibre dots, for the crossing gaps
}

const t4ZNone = -1e30

// reset readies the painter for a frame on c, reusing its buffers.
func (p *t4Painter) reset(c *dotCanvas) {
	if cap(p.z) < c.w*c.h {
		p.z = make([]float32, c.w*c.h)
	}
	p.c, p.z, p.front = c, p.z[:c.w*c.h], p.front[:0]
	for i := range p.z {
		p.z[i] = t4ZNone
	}
	if cap(p.glass) < c.w*c.h {
		p.glass = make([]bool, c.w*c.h)
	}
	p.glass = p.glass[:c.w*c.h]
	clear(p.glass)
}

// plot sets a dot if nothing nearer holds it (z in Å, nearer is larger). dens < 1 thins it
// with a grain fixed to the screen.
func (p *t4Painter) plot(x, y int, z float64, ink uint8, dens float64) bool {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h {
		return false
	}
	if dens <= 0 || dens < 1 && hash01(x*7919+y*104729, 7701) >= dens {
		return false
	}
	k := y*p.c.w + x
	if float32(z) < p.z[k] {
		return false
	}
	p.z[k] = float32(z)
	p.c.set(x, y, ink)
	return true
}

// over sets a dot regardless of depth (light seen through things: the genome streaming down
// the tail).
func (p *t4Painter) over(x, y int, ink uint8, dens float64) {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h {
		return
	}
	if dens < 1 && hash01(x*7919+y*104729, 7702) >= dens {
		return
	}
	p.z[y*p.c.w+x] = 1e9
	p.c.set(x, y, ink)
}

// gaps opens a dot's gap beside each recorded fibre dot over whatever lies well behind it,
// so a fibre crossing the sheath or another fibre reads as in front.
func (p *t4Painter) gaps(depth float64) {
	w := p.c.w
	for _, k := range p.front {
		zf := p.z[k]
		x, y := int(k)%w, int(k)/w
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nx, ny := x+d[0], y+d[1]
			if nx < 0 || ny < 0 || nx >= w || ny >= p.c.h {
				continue
			}
			if zn := p.z[ny*w+nx]; zn > t4ZNone && zn < zf-float32(depth) {
				p.c.clear(nx, ny)
				p.z[ny*w+nx] = t4ZNone
			}
		}
	}
}

// --- the view ---------------------------------------------------------------------------

type t4View struct {
	p            *t4Painter
	sc           float64 // Å per dot (vertically)
	ox, oy       float64 // the world origin, in dots (x divided by the aspect)
	top, bottom  float64
	bandL, bandR float64 // the envelope's horizontal extent (dots)
	fadeW        float64 // and its fade at each end
	ct, st       float64 // the look down
	w, h         int
	clock        float64
}

// t4Frame fits the scene: in the TUI's right-hand column when there is one, else centred on
// the canvas, as tall as the open height allows.
func t4Frame(c *dotCanvas, an spaceAnchor) t4View {
	w, h := float64(c.w), float64(c.h)
	top, bottom := an.chatTop, math.Min(an.chatBottom, h)
	cx, bw := w/2, w
	column := false
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, bw, top, bottom = an.cx, 2*an.r, an.top, math.Min(an.bottom, h)
		column = true
	}
	sc := math.Max((t4Top-t4Bottom)/(bottom-top), 2*t4Reach/(bw/t4Aspect))
	v := t4View{
		sc: sc, ox: cx / t4Aspect,
		oy:  (top+bottom)/2 + (t4Top+t4Bottom)/2/sc,
		top: top, bottom: bottom, bandL: 0, bandR: w, fadeW: 0,
		ct: t4CosA(t4Tilt), st: t4SinA(t4Tilt), w: c.w, h: c.h,
	}
	if column {
		v.bandL, v.bandR, v.fadeW = cx-float64(1.02*an.r), cx+float64(1.02*an.r), 16
	}
	return v
}

// tilt is how much of the look down applies at world point P: all of it on the phage, none
// at the cell surface, so the envelope reads as a true cross-section under the fibres' tips.
func t4TiltAt(P t4Vec) float64 { return dnaSmooth(-30, 230, P.y-t4Surface(P.x)) }

// proj maps a world point to dots, and its depth (Å, nearer is larger).
func (v *t4View) proj(P t4Vec) (x, y, z float64) {
	a := float64(t4Tilt * t4TiltAt(P))
	ca, sa := t4CosA(a), t4SinA(a)
	up := float64(P.y*ca) - float64(P.z*sa)
	z = float64(P.z*ca) + float64(P.y*sa)
	return float64((v.ox + P.x/v.sc) * t4Aspect), v.oy - up/v.sc, z
}

// toView turns a world direction into the (fully tilted) view.
func (v *t4View) toView(n t4Vec) t4Vec {
	return t4Vec{n.x, float64(n.y*v.ct) - float64(n.z*v.st), float64(n.z*v.ct) + float64(n.y*v.st)}
}

// worldAt is the world X and the view's "up" (Å) at dot (x, y).
func (v *t4View) worldAt(x, y int) (X, up float64) {
	return float64((float64(x)/t4Aspect - v.ox) * v.sc), float64((v.oy - float64(y)) * v.sc)
}

// unview maps a point in the fully tilted view (X, up, towards) back to the world.
func (v *t4View) unview(X, up, t float64) t4Vec {
	return t4Vec{X, float64(up*v.ct) + float64(t*v.st), float64(t*v.ct) - float64(up*v.st)}
}

// put plots one lit sample in a ramp's material: val is its light, dens its coverage.
func (v *t4View) put(x, y int, z, val float64, r t4Ramp, dens float64) bool {
	m, ink := r[4], uint8(inkNear)
	switch {
	case val > 0.78:
		m = r[0]
	case val > 0.62:
		m = r[1]
	case val > 0.45:
		m = r[2]
	case val > 0.26:
		m = r[3]
	default:
		ink, dens = inkMid, float64(dens*0.75)
	}
	v.p.c.use(m)
	return v.p.plot(x, y, z, ink, dens)
}

// splat plots a world point with a world normal (culling what faces away).
func (v *t4View) splat(P, N t4Vec, r t4Ramp, dens, bias float64) bool {
	nv := v.toView(N)
	if nv.z < -0.15 {
		return false
	}
	x, y, z := v.proj(P)
	return v.put(roundInt(x), roundInt(y), z, t4Shade(nv)+bias, r, dens)
}

// step is the splatting stride in Å: under half a dot.
func (v *t4View) step() float64 { return float64(0.42 * v.sc) }

// --- the background and the cell envelope ---------------------------------------------

// specks scatters the faint motes of the medium across the whole canvas, drifting slowly.
func (v *t4View) specks() {
	w, h := float64(v.w), float64(v.h)
	c := v.p.c
	c.use(matNone)
	for i := 0; i < int(float64(w*h)*0.0021); i++ {
		x := wrapModF(float64(hash01(i, 7711)*w)+float64(v.clock*0.006*(hash01(i, 7712)-0.5)), w)
		y := wrapModF(float64(hash01(i, 7713)*h)+float64(v.clock*0.003*(hash01(i, 7714)-0.5)), h)
		c.set(int(x), int(y), inkFar)
	}
}

// t4Dent is what a phage does to the envelope: the tube's hole through the outer membrane,
// the dimple as it punches through, the inner membrane bulging up to its tip, and the
// lysozyme's work on the peptidoglycan.
type t4Dent struct{ x, hole, dimple, bulge, digest float64 }

// envelope draws the cell's surface in cross-section, layer by layer as crisp curves: the
// LPS fringe, the outer membrane's two leaflets, the peptidoglycan mesh, the inner
// membrane's two leaflets, and the cytoplasm's ribosomes below. walk is how far the surface
// has slid past (Å), so its texture moves with it.
func (v *t4View) envelope(walk float64, dents []t4Dent) {
	c := v.p.c
	sc := v.sc
	shift := wrapModF(walk, 1e6)
	x0, x1 := int(math.Max(0, math.Floor(v.bandL))), int(math.Min(float64(v.w-1), math.Ceil(v.bandR)))
	yMax := int(math.Min(float64(v.h-1), math.Ceil(v.oy-t4Bottom/sc+8)))
	for x := x0; x <= x1; x++ {
		edge := 1.0
		if v.fadeW > 0 {
			edge = dnaSmooth(v.bandL, v.bandL+v.fadeW, float64(x)) * dnaSmooth(v.bandR, v.bandR-v.fadeW, float64(x))
		}
		if edge <= 0 {
			continue
		}
		X, _ := v.worldAt(x, 0)
		var hole, dimple, bulge, digest float64
		for _, d := range dents {
			dx := X - d.x
			if math.Abs(dx) < 60 {
				hole = math.Max(hole, d.hole)
			}
			dimple += float64(d.dimple * math.Exp(-float64(dx*dx)/float64(220*220)))
			bulge += float64(d.bulge * math.Exp(-float64(dx*dx)/float64(240*240)))
			digest = math.Max(digest, float64(d.digest*math.Exp(-float64(dx*dx)/float64(170*170))))
		}
		// The column's place on the moving surface, so textures travel with it.
		ux := int(math.Floor((X + shift) / (sc / t4Aspect)))
		surf := v.oy - (t4Surface(X)-float64(dimple*28))/sc
		row := func(D float64) int { return int(math.Round(surf + D/sc)) }
		dot := func(y int, ink uint8, mat pixelMat, dens float64) {
			if y < 0 || y > yMax || dens <= 0 {
				return
			}
			if dens*edge < 1 && hash01(ux*7919+y*104729, 7721) >= float64(dens*edge) {
				return
			}
			c.use(mat)
			v.p.plot(x, y, -1e6, ink, 1)
		}
		// The LPS core: a sparse fringe of short sugar chains on the outer leaflet.
		if h := hash01(ux, 7722); h < 0.55 {
			top := row(-float64(t4LPS * (0.4 + float64(0.6*hash01(ux, 7724)))))
			for y := row(-8) - 1; y >= top; y-- {
				ink := uint8(inkFar)
				if y == top {
					ink = inkMid
				}
				dot(y, ink, matPhageMemDim, 0.9)
			}
		}
		omO, omI := row(8), row(t4OMBot-8)
		imO, imI := row(t4IMTop+8-bulge), row(t4IMBot-8-float64(0.8*bulge))
		if hole < 0.5 {
			// The outer membrane: lipid A heads outside, phospholipid heads in, tails between.
			dot(omO, inkNear, matPhageMembrane, 1)
			for y := omO + 1; y < omI; y++ {
				if wrapMod(ux, 3) == 0 { // the lipid tails, faint
					dot(y, inkFar, matPhageMemDim, 0.5)
				}
			}
			dot(omI, inkMid, matPhageMembrane, 0.9)
		}
		// Peptidoglycan: glycan strands along the surface, peptide cross-links between.
		pg := row((t4PG0 + t4PG1) / 2)
		pgm, pgd := matPhageMemDim, 1.0
		if digest > 0.05 {
			pgm, pgd = matPhagePlate, 1-float64(0.7*digest)
		}
		if wrapMod(ux, 6) != 5 {
			dot(pg, inkMid, pgm, pgd)
		}
		if wrapMod(ux, 6) == 2 {
			dot(pg-1, inkMid, pgm, float64(0.8*pgd))
			dot(pg+1, inkMid, pgm, float64(0.8*pgd))
		}
		// The periplasm between: a few proteins adrift.
		for y := omI + 1; y < imO; y++ {
			if y != pg && y != pg-1 && y != pg+1 {
				dot(y, inkFar, matPhageMemDim, 0.05)
			}
		}
		// The inner membrane.
		dot(imO, inkNear, matPhageMembrane, 1)
		for y := imO + 1; y < imI; y++ {
			if wrapMod(ux, 3) == 0 { // the lipid tails, faint
				dot(y, inkFar, matPhageMemDim, 0.5)
			}
		}
		dot(imI, inkMid, matPhageMembrane, 0.9)
		// The cytoplasm: crowded with ribosomes, fading into the depth.
		for y := imI + 1; y <= yMax; y++ {
			deep := clampF(float64(y-imI)/float64(max(1, yMax-imI)), 0, 1)
			if hash01(ux*131+y*71, 7723) < 0.025 {
				dot(y, inkMid, matPhageMemDim, 1-float64(0.6*deep))
				continue
			}
			dot(y, inkFar, matPhageMemDim, 0.16-float64(0.1*deep))
		}
	}
}

// --- the phage ---------------------------------------------------------------------------

// drawPhage draws one virion: head, genome, neck and collar, sheath, baseplate, fibres.
func (v *t4View) drawPhage(p *t4Phage) {
	if !p.built {
		p.build()
	}
	if p.fade <= 0 {
		return
	}
	v.head(p)
	v.genome(p)
	v.neck(p)
	v.sheath(p)
	v.tube(p)
	v.plate(p)
	v.fibres(p)
}

func (p *t4Phage) ramp(r t4Ramp) t4Ramp {
	if p.ghost && p.fade < 1 {
		return t4GhostRamp
	}
	return r
}

// head ray-casts the prolate icosahedron: each dot finds the facet it sees, lit as a flat
// face, then the gp23* capsomer it falls in — a low dome with a Hoc knob at its centre,
// hexagonal grooves between — or a gp24* pentamer at a vertex. Facets turned from the light
// are thin enough to glimpse the genome through.
func (v *t4View) head(p *t4Phage) {
	type plane struct {
		n    t4Vec // view space
		d    float64
		lit  float64
		face int
	}
	var planes [20]plane
	var facing [20]bool
	apex := t4Vec{0, p.apex, 0}
	toV := func(w t4Vec) t4Vec { // world point → view
		return t4Vec{w.x, float64(w.y*v.ct) - float64(w.z*v.st), float64(w.z*v.ct) + float64(w.y*v.st)}
	}
	x0, x1, y0, y1 := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for i, f := range t4Head {
		nw := p.turn(f.n)
		nv := v.toView(nw)
		pv := toV(p.world(f.v[0].add(apex)))
		planes[i] = plane{n: nv, d: nv.dot(pv), lit: t4Shade(nv), face: i}
		facing[i] = nv.z > 0
		for _, q := range f.v {
			x, y, _ := v.proj(p.world(q.add(apex)))
			x0, x1, y0, y1 = math.Min(x0, x), math.Max(x1, x), math.Min(y0, y), math.Max(y1, y)
		}
	}
	r := p.ramp(t4CapRamp)
	for y := int(math.Floor(y0)); y <= int(math.Ceil(y1)); y++ {
		if y < 0 || y >= v.h {
			continue
		}
		for x := int(math.Floor(x0)); x <= int(math.Ceil(x1)); x++ {
			if x < 0 || x >= v.w {
				continue
			}
			X, up := v.worldAt(x, y)
			front, back, fi := math.Inf(1), math.Inf(-1), -1
			miss := false
			for i := range planes {
				pl := &planes[i]
				val := pl.d - float64(pl.n.x*X) - float64(pl.n.y*up)
				switch {
				case pl.n.z > 1e-9:
					if t := val / pl.n.z; t < front {
						front, fi = t, i
					}
				case pl.n.z < -1e-9:
					back = math.Max(back, val/pl.n.z)
				case val < 0:
					miss = true
				}
			}
			if miss || fi < 0 || back > front {
				continue
			}
			q := p.local(v.unview(X, up, front)).sub(apex)
			v.capsomer(p, x, y, front, q, &t4Head[planes[fi].face], planes[fi].lit, r, &facing)
		}
	}
}

// capsomer shades one dot of the head's surface at head point q on face f.
func (v *t4View) capsomer(p *t4Phage, x, y int, z float64, q t4Vec, f *t4Face, lit float64, r t4Ramp, facing *[20]bool) {
	rel := q.sub(f.v[0])
	s, t := rel.dot(f.e1), rel.dot(f.e2)
	ds, dt := t4LatticeAt(s, t)
	off := f.e1.mul(ds / t4Lattice).add(f.e2.mul(dt / t4Lattice))
	// A gp24* pentamer sits on each vertex but the portal.
	pent := false
	for k, vx := range f.v {
		if d := q.sub(vx); f.pent[k] && d.norm() < 0.62*t4Lattice {
			pent = true
			off = d.mul(1 / t4Lattice)
		}
	}
	radial := off.norm()
	val := lit
	dens := 1.0
	// Each capsomer is a low dome; its light leans the facet's a little, and the channel at
	// its centre (under Hoc's knob) shows as a pore.
	n := f.n.add(off.mul(0.9)).unit()
	val = lit + float64(0.5*(t4Shade(v.toView(p.turn(n)))-lit))
	if radial < 0.12 && !pent {
		dens = 0
	}
	// A hair's crease between facets; the silhouette's edges run unbroken.
	for k := 0; k < 3; k++ {
		a, b := f.v[k], f.v[(k+1)%3]
		e := b.sub(a)
		if d := q.sub(a).cross(e).norm() / e.norm(); d < float64(0.7*v.sc) {
			if facing[f.nb[k]] {
				dens = 0
			} else {
				val, dens = val+0.08, 1
			}
		}
	}
	rr := r
	if pent && !p.ghost && lit > 0.3 {
		rr = t4PlateRamp
	}
	// Facets in shadow are thin: the packed genome shows through them.
	if lit < 0.3 {
		dens = float64(dens * 0.5)
		v.p.glass[y*v.w+x] = true
	}
	v.put(x, y, z, val, rr, float64(dens*p.fade))
}

// genome draws the packed DNA inside the head as a spool of coils, layer within layer,
// glimpsed through the shell's shaded facets. It thins as the genome leaves.
func (v *t4View) genome(p *t4Phage) {
	if p.full <= 0.01 || p.ghost {
		return
	}
	pitch := math.Max(float64(2.6*v.sc), 55)
	st := v.step()
	inR := float64(t4HeadR * 0.809) // the pentagon's inradius
	for layer := 0; layer < 3; layer++ {
		f := [3]float64{0.84, 0.6, 0.36}[layer]
		ph0 := float64(layer) * 2.1
		y := float64(0.25 * t4HeadCap)
		for y < t4HeadLen-float64(0.25*t4HeadCap) {
			prof := 1.0
			switch {
			case y < t4HeadCap:
				prof = y / t4HeadCap
			case y > t4HeadLen-t4HeadCap:
				prof = (t4HeadLen - y) / t4HeadCap
			}
			rad := float64(f*inR) * (0.35 + float64(0.65*prof))
			ang := ph0 + float64(2*math.Pi*y/pitch)
			// Advance along the coil by about a step.
			dy := st / math.Max(1, float64(2*math.Pi*rad)/pitch)
			y += dy
			l := t4Vec{float64(rad * math.Cos(ang)), p.apex + y, float64(rad * math.Sin(ang))}
			P := p.world(l)
			x, yy, z := v.proj(P)
			xi, yi := roundInt(x), roundInt(yy)
			if xi < 0 || yi < 0 || xi >= v.w || yi >= v.h || !v.p.glass[yi*v.w+xi] {
				continue
			}
			v.p.c.use(matPhageDNADim)
			v.p.plot(xi, yi, z, inkNear, float64(p.full*0.6))
		}
	}
}

// cyl splats a vertical cylinder (local, round the axis) from y0 to y1, with a lid on top.
func (v *t4View) cyl(p *t4Phage, y0, y1, r float64, rp t4Ramp, lid bool, bias float64) {
	st := v.step()
	n := max(12, int(math.Ceil(float64(2*math.Pi*r)/st)))
	m := max(1, int(math.Ceil((y1-y0)/st)))
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		ca, sa := math.Cos(a), math.Sin(a)
		N := p.turn(t4Vec{ca, 0, sa})
		for j := 0; j <= m; j++ {
			y := y0 + float64((y1-y0)*float64(j)/float64(m))
			v.splat(p.world(t4Vec{float64(r * ca), y, float64(r * sa)}), N, rp, p.fade, bias)
		}
	}
	if !lid {
		return
	}
	up := t4Vec{0, 1, 0}
	for rr := st; rr < r; rr += st {
		k := max(6, int(math.Ceil(float64(2*math.Pi*rr)/st)))
		for i := 0; i < k; i++ {
			a := 2 * math.Pi * float64(i) / float64(k)
			v.splat(p.world(t4Vec{float64(rr * math.Cos(a)), y1, float64(rr * math.Sin(a))}), up, rp, p.fade, bias)
		}
	}
}

// neck draws the tail terminator, the neck, the collar and its six fibritin whiskers.
func (v *t4View) neck(p *t4Phage) {
	top := p.ringY[t4Rings]
	v.cyl(p, top, top+30, 100, p.ramp(t4TailRamp), true, 0)
	v.cyl(p, top+30, p.apex, 68, p.ramp(t4TailRamp), false, 0)
	v.cyl(p, p.apex-48, p.apex-10, t4CollarR, p.ramp(t4PlateRamp), true, 0)
	for i := 0; i < 6; i++ {
		a := float64(i)*math.Pi/3 + math.Pi/6
		dir := t4Vec{float64(math.Cos(a) * 0.74), -0.67, float64(math.Sin(a) * 0.74)}
		root := t4Vec{float64(t4CollarR * math.Cos(a)), p.apex - 30, float64(t4CollarR * math.Sin(a))}
		v.rod(p.world(root), p.world(root.add(dir.mul(t4Whisker))), 4, 3, t4WhiskerRamp, float64(0.6*p.fade), 0, false)
	}
}

// sheath ray-casts the contractile sheath: 23 rings of six gp18 subunits, each ring turned
// on the one below, so the subunits' grooves wind up it as a six-start helix — steep while
// extended, nearly flat once contracted.
func (v *t4View) sheath(p *t4Phage) {
	yLo, yHi := p.ringY[0], p.ringY[t4Rings]
	rMax := 0.0
	for _, r := range p.ringR {
		rMax = math.Max(rMax, r)
	}
	// Screen bounds.
	bx0, _, _ := v.proj(p.world(t4Vec{-rMax - 10, yLo, 0}))
	bx1, _, _ := v.proj(p.world(t4Vec{rMax + 10, yLo, 0}))
	if bx0 > bx1 {
		bx0, bx1 = bx1, bx0
	}
	pc := t4Vec{p.x, 0, 0}
	_, sy1, _ := v.proj(pc.add(t4Vec{-rMax, p.yb + yLo, rMax}))
	_, sy0, _ := v.proj(pc.add(t4Vec{0, p.yb + yHi, -rMax}))
	rp := p.ramp(t4TailRamp)
	ringAt := func(y float64) int {
		k := 0
		for k < t4Rings-1 && p.ringY[k+1] <= y {
			k++
		}
		return k
	}
	for y := int(math.Floor(sy0)) - 1; y <= int(math.Ceil(sy1))+1; y++ {
		if y < 0 || y >= v.h {
			continue
		}
		for x := int(math.Floor(bx0 - float64(rMax/v.sc))); x <= int(math.Ceil(bx1+float64(rMax/v.sc))); x++ {
			if x < 0 || x >= v.w {
				continue
			}
			X, up := v.worldAt(x, y)
			xr := X - p.x
			// Find the ring this dot sees: its radius depends on the height, which depends
			// (through the look down) on the depth.
			r := rMax
			var Y, Z float64
			hit := true
			for it := 0; it < 3; it++ {
				if math.Abs(xr) >= r {
					hit = false
					break
				}
				Z = math.Sqrt(float64(r*r) - float64(xr*xr))
				Y = (up + float64(Z*v.st)) / v.ct
				r = p.ringR[ringAt(Y-p.yb)]
			}
			ly := Y - p.yb
			if !hit || math.Abs(xr) >= r || ly < yLo || ly > yHi {
				continue
			}
			k := ringAt(ly)
			f := (ly - p.ringY[k]) / (p.ringY[k+1] - p.ringY[k])
			tw := t4Lerp(p.ringTw[k], p.ringTw[k+1], f)
			phw := math.Atan2(Z, xr)
			// Right-handed: a subunit's neighbour in the ring above sits turned back by the
			// twist, as seen in this frame.
			q := wrapModF((phw+p.psi+tw)*3/math.Pi, 6)
			fq := q - math.Floor(q)
			rad := t4Vec{xr / r, 0, Z / r}
			tan := t4Vec{-Z / r, 0, xr / r}
			n := rad.add(tan.mul(float64(0.9 * (fq - 0.5)))).add(t4Vec{0, float64(0.7 * (f - 0.45)), 0}).unit()
			val := t4Shade(v.toView(n))
			dens := 1.0
			if f < 0.24 { // the groove between rings
				val, dens = float64(val*0.8), 0.6
			}
			if fq < 0.17 { // between subunits: the helical groove
				val, dens = float64(val*0.6), 0.08
			}
			v.put(x, y, float64(Z*v.ct)+float64(Y*v.st), val, rp, float64(dens*p.fade))
		}
	}
}

// tube draws the inner tail tube where it shows: below the baseplate, once the sheath has
// driven it out, with the gp5 needle at its tip.
func (v *t4View) tube(p *t4Phage) {
	if p.tubeTip > 0 {
		return
	}
	v.cyl(p, p.tubeTip+40, math.Min(40, p.plateH), t4TubeR, p.ramp(t4TailRamp), false, 0.1)
	// The needle: a short cone.
	st := v.step()
	for y := p.tubeTip - 40; y < p.tubeTip+40; y += st {
		r := t4TubeR * (y - (p.tubeTip - 40)) / 80
		for a := 0.0; a < 2*math.Pi; a += math.Max(0.3, st/math.Max(r, 1)) {
			N := p.turn(t4Vec{math.Cos(a), 0.4, math.Sin(a)})
			v.splat(p.world(t4Vec{float64(r * math.Cos(a)), y, float64(r * math.Sin(a))}), N, p.ramp(t4PlateRamp), p.fade, 0)
		}
	}
}

// plate splats the baseplate's side and top: a dome-like hexagon, or a flat star.
func (v *t4View) plate(p *t4Phage) {
	st := v.step()
	H := p.plateH
	n := int(math.Ceil(float64(2*math.Pi*t4StarR) / st))
	m := max(2, int(math.Ceil(H/st)))
	rp := p.ramp(t4PlateRamp)
	const da = 0.01
	dh := math.Max(1, H/40)
	for i := 0; i < n; i++ {
		a := 2 * math.Pi * float64(i) / float64(n)
		ca, sa := math.Cos(a), math.Sin(a)
		ca1, sa1 := math.Cos(a+da), math.Sin(a+da)
		hex, star := t4PlateOutline(a)
		hex1, star1 := t4PlateOutline(a + da)
		// The six pins at the corners stand out a little brighter.
		pin := float64(0.08 * math.Max(0, math.Cos(6*a)))
		for j := 0; j <= m; j++ {
			h := float64(H*float64(j)) / float64(m)
			r := p.plateProfile(hex, star, h)
			P := t4Vec{float64(r * ca), h, float64(r * sa)}
			// The normal from the surface's partial derivatives.
			r1 := p.plateProfile(hex1, star1, h)
			hi, lo := math.Min(H, h+dh), math.Max(0, h-dh)
			r2, r0 := p.plateProfile(hex, star, hi), p.plateProfile(hex, star, lo)
			Pa := t4Vec{float64(r1 * ca1), h, float64(r1 * sa1)}.sub(P)
			Ph := t4Vec{float64((r2 - r0) * ca), hi - lo, float64((r2 - r0) * sa)}
			N := Ph.cross(Pa).unit()
			if N.dot(t4Vec{ca, 0, sa}) < 0 {
				N = N.mul(-1)
			}
			v.splat(p.world(P), p.turn(N), rp, p.fade, pin)
		}
	}
	// Underneath, the short tail fibres: folded in a garland under the hexagon, reaching
	// down to the surface from the star's arms.
	tr := p.ramp(t4TailRamp)
	for i := 0; i < 6; i++ {
		a := float64(i) * math.Pi / 3
		b := a + math.Pi/3
		rA := float64(0.86 * p.plateR(a, 0))
		root := p.world(t4Vec{float64(rA * math.Cos(a)), 8, float64(rA * math.Sin(a))})
		if p.sf < 0.999 {
			// Folded: an arc to the next corner, sagging below the rim.
			mid := (a + b) / 2
			rm := float64(0.72 * p.plateR(mid, 0))
			sag := p.world(t4Vec{float64(rm * math.Cos(mid)), -30, float64(rm * math.Sin(mid))})
			rB := float64(0.86 * p.plateR(b, 0))
			end := p.world(t4Vec{float64(rB * math.Cos(b)), 8, float64(rB * math.Sin(b))})
			vis := float64(p.fade * (1 - p.sf))
			v.rod(root, sag, 11, 11, tr, vis, 0, false)
			v.rod(sag, end, 11, 11, tr, vis, 0, false)
		}
		if p.sf > 0.001 {
			// Unfolded: down and out to the LPS, where its tip grips.
			out := p.turn(t4Vec{math.Cos(a), 0, math.Sin(a)})
			tipX := root.x + float64(out.x*float64(140*p.sf))
			tip := t4Vec{tipX, t4Lerp(root.y, t4Surface(tipX)+10, p.sf), root.z + float64(out.z*float64(140*p.sf))}
			v.rod(root, tip, 12, 9, tr, p.fade, 0, false)
			if p.sf > 0.9 {
				v.rod(tip.add(t4Vec{-14, 0, 0}), tip.add(t4Vec{14, 0, 0}), 14, 14, p.ramp(t4PlateRamp), p.fade, 0.2, false)
			}
		}
	}
}

// rod splats a straight round fibre segment from a to b (world), radius r0 → r1; beads adds
// that many globular domains along it; front records it for the crossing gaps.
func (v *t4View) rod(a, b t4Vec, r0, r1 float64, rp t4Ramp, dens float64, bias float64, front bool) {
	v.beads(a, b, r0, r1, 0, 0, rp, dens, bias, front)
}

func (v *t4View) beads(a, b t4Vec, r0, r1 float64, beads int, amp float64, rp t4Ramp, dens, bias float64, front bool) {
	d := b.sub(a)
	L := d.norm()
	if L <= 0 || dens <= 0 {
		return
	}
	t := d.mul(1 / L)
	ref := t4Vec{0, 1, 0}
	if math.Abs(t.y) > 0.9 {
		ref = t4Vec{1, 0, 0}
	}
	u1 := t.cross(ref).unit()
	u2 := t.cross(u1)
	st := v.step()
	n := int(math.Ceil(L / st))
	for i := 0; i <= n; i++ {
		s := float64(i) / float64(n)
		r := t4Lerp(r0, r1, s)
		if beads > 0 {
			c := math.Cos(float64(math.Pi * float64(beads) * s))
			r += float64(amp * float64(c*c))
		}
		m := max(6, int(math.Ceil(float64(2*math.Pi*r)/st)))
		ctr := a.add(d.mul(s))
		for j := 0; j < m; j++ {
			ang := 2 * math.Pi * float64(j) / float64(m)
			N := u1.mul(math.Cos(ang)).add(u2.mul(math.Sin(ang)))
			P := ctr.add(N.mul(r))
			nv := v.toView(N)
			if nv.z < -0.2 {
				continue
			}
			x, y, z := v.proj(P)
			xi, yi := roundInt(x), roundInt(y)
			if v.put(xi, yi, z, t4Shade(nv)+bias, rp, dens) && front && nv.z > 0.3 {
				v.p.front = append(v.p.front, int32(yi*v.w+xi))
			}
		}
	}
}

// fibres draws the six long tail fibres: the proximal half (gp34) from the baseplate up and
// out to the knee (gp35), and the beaded distal half (gp36, gp37) down to the tip that finds
// the receptor.
func (v *t4View) fibres(p *t4Phage) {
	tr := p.ramp(t4TailRamp)
	for i := 0; i < 6; i++ {
		hip, knee, tip := p.knee(i)
		v.beads(hip, knee, 20, 17, 3, 5, tr, p.fade, 0, true)
		v.beads(knee, knee.add(t4Vec{0, 0.1, 0}), 30, 30, 0, 0, tr, p.fade, 0.05, true)
		d := tip.sub(knee)
		L := d.norm()
		needle := knee.add(d.mul((L - 150) / L))
		v.beads(knee, needle, 21, 17, 9, 7, tr, p.fade, 0, true)
		v.beads(needle, tip, 11, 8, 0, 0, tr, p.fade, 0, true)
		// The receptor-binding tip: brass once it holds on, flashing as it binds.
		tp := t4TailRamp
		if p.bound[i] > 0.5 {
			tp = t4PlateRamp
		}
		v.beads(tip.add(t4Vec{0, -10, 0}), tip.add(t4Vec{0, 10, 0}), 22, 22, 0, 0, p.ramp(tp), p.fade, 0.1, true)
		if g := p.glint[i]; g > 0 {
			x, y, _ := v.proj(tip)
			v.p.c.use(matFlash)
			xi, yi := roundInt(x), roundInt(y)
			for _, o := range [5][2]int{{0, 0}, {1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				if o != [2]int{0, 0} && g < 0.5 {
					continue
				}
				v.p.over(xi+o[0], yi+o[1], inkLight, 1)
			}
			for _, o := range [4][2]int{{2, 0}, {-2, 0}, {0, 2}, {0, -2}} {
				v.p.over(xi+o[0], yi+o[1], inkNear, float64(g*0.8))
			}
		}
	}
}

// --- the genome on its way --------------------------------------------------------------

// flow draws the genome streaming down the tail — a run of light down its axis — and out
// through the tube's tip into the cytoplasm, where it coils away.
func (v *t4View) flow(p *t4Phage, injected float64) {
	if p.inject > 0 && p.full > 0.005 {
		// Pulses down the axis, from the portal to the tube's tip.
		top, bot := p.apex, p.tubeTip
		gap := math.Max(float64(5*v.sc), 110)
		off := wrapModF(float64(p.inject*45), gap)
		v.p.c.use(matPhageDNA)
		for y := top - off; y > bot; y -= gap {
			x, yy, _ := v.proj(p.world(t4Vec{0, y, 0}))
			v.p.over(roundInt(x), roundInt(yy), inkLight, 1)
			x2, y2, _ := v.proj(p.world(t4Vec{0, y + float64(0.6*v.sc), 0}))
			v.p.over(roundInt(x2), roundInt(y2), inkNear, 0.8)
		}
	}
	if injected <= 0 {
		return
	}
	// The genome in the cell: a strand dropping out of the tip into the cytoplasm, then
	// coiling away along it, loop after loop, below the inner membrane.
	tip := p.world(t4Vec{0, p.tubeTip, 0})
	base := t4Surface(tip.x)
	mid := base - float64(t4IMBot+125)
	total := float64(injected * 6200)
	drop := tip.y - mid
	st := float64(0.45 * v.sc)
	v.p.c.use(matPhageDNA)
	lx, ly := -1, -1
	for s := 0.0; s < total; s += st {
		var P t4Vec
		if s < drop {
			P = t4Vec{tip.x, tip.y - s, 0}
		} else {
			u := s - drop
			ease := dnaSmooth(0, 300, u)
			cx := tip.x + float64(1150*math.Sin(u/2300))
			cy := mid - float64(40*math.Sin(u/700))
			rl := float64(ease * (55 + float64(60*dnaNoise(u/400, 7731))))
			loopX := float64(rl * math.Sin(u/80))
			loopY := float64(rl * (math.Cos(u/80) - 1))
			P = t4Vec{cx + loopX, cy + loopY, 0}
		}
		x, y, _ := v.proj(P)
		xi, yi := roundInt(x), roundInt(y)
		if xi == lx && yi == ly {
			continue
		}
		lx, ly = xi, yi
		ink := uint8(inkNear)
		if total-s < float64(3*v.sc) {
			ink = inkLight
		}
		v.p.plot(xi, yi, 100, ink, p.fade)
	}
}
