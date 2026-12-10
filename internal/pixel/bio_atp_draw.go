package pixel

import "math"

// Drawing the atp scene. The machine is modelled in ångströms — y up the rotor axis from the
// middle of the membrane, z towards the viewer — and seen orthographically from slightly
// above. Solid parts are ray-cast dot by dot (spheres, ellipsoids, and tubes as runs of
// spheres) into a depth buffer that also remembers which part owns each dot, so the boundaries
// between subunits can be cut as fine dark seams. Protons, nucleotides and the specks of the
// matrix and the intermembrane space are drawn over it, depth-tested.

const atpAspect = dnaAspect // terminal dots are a little narrower than tall

// The model's proportions (Å).
const (
	atpPitch    = 0.30  // we look down on it this much (radians, ~17°)
	atpMem      = 20.0  // the bilayer's half-thickness, head groups and all
	atpCutZ     = -10.0 // the membrane is cut away in front of this plane, just behind the axis
	atpMemBack  = 80.0  // and runs this far back behind it
	atpRingOut  = 21.5  // the c-ring's outer helices: axis radius
	atpRingIn   = 13.5  // its inner helices
	atpHelixOut = 6.6
	atpHelixIn  = 4.0
	atpRingTop  = 27.0 // the ring's top (matrix side) and bottom
	atpRingBot  = -27.0
	atpHeadY    = 106.0 // the α3β3 head's centre…
	atpHeadOut  = 47.0  // …its outer reach off the axis…
	atpHeadTop  = 40.0  // …and its crown, above the centre
	atpLipid    = 8.0   // lipid spacing in the bilayer
	atpYTop     = 160.0
	atpYBottom  = -64.0 // the view spans this much (screen-up Å) at most
	atpXLeft    = -54.0
	atpXRight   = 68.0
)

// Part ids in the ownership buffer: seams are cut where two parts meet.
const (
	atpIDNone uint8 = iota
	atpIDMem
	atpIDLobe                  // + 0..5: the head's six subunits
	atpIDC     = atpIDLobe + 6 // + 0..15: the c-ring's helices
	atpIDFoot  = atpIDC + 16
	atpIDGamma = atpIDFoot + 1
	atpIDStalk = atpIDGamma + 1
	atpIDOSCP  = atpIDStalk + 1
	atpIDA     = atpIDOSCP + 1
)

type av3 struct{ x, y, z float64 }

func (a av3) add(b av3) av3     { return av3{a.x + b.x, a.y + b.y, a.z + b.z} }
func (a av3) sub(b av3) av3     { return av3{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a av3) mul(k float64) av3 { return av3{float64(a.x * k), float64(a.y * k), float64(a.z * k)} }
func (a av3) dot(b av3) float64 { return float64(a.x*b.x) + float64(a.y*b.y) + float64(a.z*b.z) }
func (a av3) norm() av3         { return a.mul(1 / math.Sqrt(math.Max(a.dot(a), 1e-12))) }
func atpCyl(az, r, y float64) av3 {
	return av3{float64(r * math.Sin(az)), y, float64(r * math.Cos(az))}
}

// atpGeom places the model on the canvas.
type atpGeom struct {
	s           float64 // dots (down the screen) per Å
	cx, cy      float64 // where the view origin (the membrane's middle on the axis) lands
	cp, sp      float64 // cos, sin of the look down
	top, bottom float64 // the open area
	bandL       float64 // the membrane's extent across the canvas (dots)
	bandR       float64
	light, half av3 // the key light and the highlight's half-vector (view space)
}

// atpFrame stands the machine in the open area: as tall as it allows, in the right-hand column
// beside the prose when there is one, else across the middle of the canvas.
func atpFrame(c *dotCanvas, an spaceAnchor) atpGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, bw := w/2, w
	bandL, bandR := 0.0, w
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, bw, top, bottom = an.cx, 2*an.r, an.top, math.Min(an.bottom, float64(c.h))
		bandL, bandR = an.cx-an.r, an.cx+an.r
	}
	bh := bottom - top
	cp, sp := math.Cos(atpPitch), math.Sin(atpPitch)
	s := math.Min(bh*0.96/(atpYTop-atpYBottom), bw*0.94/atpAspect/(atpXRight-atpXLeft))
	s = math.Max(s, 0.2)
	// The model's middle (horizontally: between the head's left and the stalk's right).
	midX := (atpXLeft + atpXRight) / 2
	midY := (atpYTop + atpYBottom) / 2
	light := av3{-0.5, 0.62, 0.6}.norm()
	return atpGeom{
		s:  s,
		cx: cx - float64(midX*s*atpAspect), cy: (top+bottom)/2 + float64(midY*s),
		cp: cp, sp: sp, top: top, bottom: bottom, bandL: bandL, bandR: bandR,
		light: light, half: light.add(av3{0, 0, 1}).norm(),
	}
}

// view turns a model point into view space: X right, Y up the screen, Z towards the viewer.
func (g atpGeom) view(p av3) av3 {
	return av3{p.x, float64(p.y*g.cp) - float64(p.z*g.sp), float64(p.y*g.sp) + float64(p.z*g.cp)}
}

// dir turns a model direction into view space.
func (g atpGeom) dir(d av3) av3 { return g.view(d) }

// screen maps view X, Y to dots.
func (g atpGeom) screen(X, Y float64) (float64, float64) {
	return g.cx + float64(X*g.s*atpAspect), g.cy - float64(Y*g.s)
}

// unscreen maps a dot back to view X, Y.
func (g atpGeom) unscreen(x, y int) (float64, float64) {
	return (float64(x) - g.cx) / float64(g.s*atpAspect), (g.cy - float64(y)) / g.s
}

// --- the depth and ownership buffers ------------------------------------------------------

type atpPainter struct {
	c  *dotCanvas
	z  []float32
	id []uint8
}

const atpZNone = -1e30

func newATPPainter(c *dotCanvas, zs []float32, ids []uint8) *atpPainter {
	n := c.w * c.h
	if cap(zs) < n {
		zs = make([]float32, n)
	}
	if cap(ids) < n {
		ids = make([]uint8, n)
	}
	p := &atpPainter{c: c, z: zs[:n], id: ids[:n]}
	for i := range p.z {
		p.z[i] = atpZNone
		p.id[i] = atpIDNone
	}
	return p
}

// solid claims a dot for an opaque part at depth z (nearer is larger) if nothing nearer has
// it: the dot is drawn when the dither lets it through, and cleared otherwise (the part
// still hides what is behind it).
func (p *atpPainter) solid(x, y int, z float64, id uint8, mat pixelMat, ink uint8, dens float64) {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h {
		return
	}
	k := y*p.c.w + x
	if float32(z) <= p.z[k] {
		return
	}
	p.z[k], p.id[k] = float32(z), id
	if dither(x, y, dens) {
		p.c.use(mat)
		p.c.set(x, y, ink)
	} else {
		p.c.clear(x, y)
	}
}

// hide claims a dot for a clear part at depth z: it hides what lies behind it but leaves the
// dot as it is.
func (p *atpPainter) hide(x, y int, z float64, id uint8) {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h {
		return
	}
	k := y*p.c.w + x
	if float32(z) > p.z[k] {
		p.z[k], p.id[k] = float32(z), id
	}
}

// over draws a dot on top of whatever is there if it is nearer (it doesn't hide anything).
func (p *atpPainter) over(x, y int, z float64, mat pixelMat, ink uint8) bool {
	if x < 0 || y < 0 || x >= p.c.w || y >= p.c.h {
		return false
	}
	if float32(z) < p.z[y*p.c.w+x] {
		return false
	}
	p.c.use(mat)
	p.c.set(x, y, ink)
	return true
}

// seams cuts a dot-wide dark line where two parts meet, on the farther side, so subunits
// read as separate bodies.
func (p *atpPainter) seams() {
	w, h := p.c.w, p.c.h
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			k := y*w + x
			a := p.id[k]
			if a <= atpIDMem {
				continue
			}
			for _, d := range [2][2]int{{1, 0}, {0, 1}} {
				nx, ny := x+d[0], y+d[1]
				if nx >= w || ny >= h {
					continue
				}
				j := ny*w + nx
				b := p.id[j]
				if b <= atpIDMem || b == a {
					continue
				}
				if p.z[j] < p.z[k] {
					p.c.clear(nx, ny)
				} else {
					p.c.clear(x, y)
				}
			}
		}
	}
}

// --- lighting -----------------------------------------------------------------------------

// atpSkin is a part's materials: lit body, shaded side, highlight, and — for the parts lit
// as solid forms — the core shadow.
type atpSkin struct{ body, dim, lit, deep pixelMat }

// atpRim is the rim light's direction (view space).
var atpRim = av3{0.78, 0.25, -0.57}

var (
	atpSkinAlpha  = atpSkin{matATPAlpha, matATPAlphaDim, matATPLit, matATPHeadDeep}
	atpSkinBeta   = atpSkin{matATPBeta, matATPBetaDim, matATPLit, matATPHeadDeep}
	atpSkinRotor  = atpSkin{matATPRotor, matATPRotorDim, matATPRotorLit, matATPRotorDim}
	atpSkinStator = atpSkin{matATPStator, matNone, matATPLit, matNone}
)

// shade lights one dot of a part with view-space normal n: a highlight, the lit body, then
// the shaded side thinning into shadow. bias brightens (or, negative, darkens) it.
func (v *atpView) shade(x, y int, z float64, n av3, id uint8, sk atpSkin, bias float64) {
	g := v.g
	diff := math.Max(0, n.dot(g.light))
	tone := 0.1 + float64(0.9*diff) + bias
	// A cool rim from behind on the right, so the shadowed side keeps its edge.
	if r := n.dot(atpRim); r > 0 {
		tone += float64(0.45 * float64(r*r))
	}
	spec := 0.0
	if h := n.dot(g.half); h > 0.8 {
		spec = math.Pow(h, v.gloss)
	}
	if v.solidForm {
		// A solid form, as the dna's tubes are lit: highlight, body, shade and core shadow
		// in bands of solid colour, so it stays round all the way to the terminator; the rim
		// light lifts the far edge back into the shade band.
		switch {
		case (spec > 0.55 || tone > v.litTone) && bias > -0.15:
			v.p.solid(x, y, z, id, sk.lit, inkNear, 1)
		case tone > 0.6:
			v.p.solid(x, y, z, id, sk.body, inkNear, 1)
		case tone > 0.4:
			v.p.solid(x, y, z, id, sk.dim, inkNear, 1)
		default:
			v.p.solid(x, y, z, id, sk.deep, inkMid, 1)
		}
		return
	}
	switch {
	case (spec > 0.55 || tone > v.litTone) && bias > -0.15:
		v.p.solid(x, y, z, id, sk.lit, inkNear, 1)
	case tone > 0.57:
		v.p.solid(x, y, z, id, sk.body, inkNear, 1)
	case tone > 0.42:
		v.p.solid(x, y, z, id, sk.dim, inkMid, 1)
	case tone > 0.28:
		v.p.solid(x, y, z, id, sk.dim, inkMid, 0.7)
	case tone > 0.17:
		v.p.solid(x, y, z, id, sk.dim, inkFar, 0.45)
	default:
		v.p.solid(x, y, z, id, sk.dim, inkFar, 0.2)
	}
}

// sphere ray-casts a ball (model centre, radius in Å).
func (v *atpView) sphere(c av3, r float64, id uint8, sk atpSkin, bias float64) {
	g := v.g
	vc := g.view(c)
	sx, sy := g.screen(vc.x, vc.y)
	rx, ry := float64(r*g.s*atpAspect), float64(r*g.s)
	r2 := float64(r * r)
	for y := int(math.Floor(sy - ry)); y <= int(math.Ceil(sy+ry)); y++ {
		for x := int(math.Floor(sx - rx)); x <= int(math.Ceil(sx+rx)); x++ {
			X, Y := g.unscreen(x, y)
			dx, dy := X-vc.x, Y-vc.y
			d2 := float64(dx*dx) + float64(dy*dy)
			if d2 > r2 {
				continue
			}
			dz := math.Sqrt(r2 - d2)
			n := av3{dx / r, dy / r, dz / r}
			if v.drumMix > 0 {
				n = n.mul(1 - v.drumMix).add(v.drum.mul(v.drumMix)).norm()
			}
			v.shade(x, y, vc.z+dz, n, id, sk, bias)
		}
	}
}

// tube runs a chain of balls along a path (model points), radius r(t) for t 0..1 along it.
func (v *atpView) tube(pts []av3, r func(t float64) float64, id uint8, sk atpSkin, bias float64) {
	n := len(pts) - 1
	for i := 0; i < n; i++ {
		a, b := pts[i], pts[i+1]
		seg := math.Sqrt(b.sub(a).dot(b.sub(a)))
		ra := r(float64(i) / float64(n))
		steps := int(math.Ceil(seg / math.Max(0.6, float64(0.32*ra))))
		for s := 0; s < steps; s++ {
			f := float64(s) / float64(steps)
			t := (float64(i) + f) / float64(n)
			v.sphere(a.add(b.sub(a).mul(f)), r(t), id, sk, bias)
		}
	}
	v.sphere(pts[n], r(1), id, sk, bias)
}

// atpEllipsoid is an ellipsoid: centre, three orthonormal axes and their semi-axes (model).
type atpEllipsoid struct {
	c     av3
	ax    [3]av3
	r     [3]float64
	id    uint8
	sk    atpSkin
	bias  float64
	globe float64 // how much the normal leans to the enclosing body's (0..1)…
	gc    av3     // …centred here (model)…
	gr    av3     // …with these semi-axes (view x, y, z)
}

// ellipsoid ray-casts e: for each dot, the nearer hit, its normal and its local coordinates.
func (v *atpView) ellipsoid(e atpEllipsoid) {
	g := v.g
	vc := g.view(e.c)
	var ax [3]av3
	rmax := 0.0
	for i := range ax {
		ax[i] = g.dir(e.ax[i])
		rmax = math.Max(rmax, e.r[i])
	}
	sx, sy := g.screen(vc.x, vc.y)
	rx, ry := float64(rmax*g.s*atpAspect), float64(rmax*g.s)
	for y := int(math.Floor(sy - ry)); y <= int(math.Ceil(sy+ry)); y++ {
		for x := int(math.Floor(sx - rx)); x <= int(math.Ceil(sx+rx)); x++ {
			X, Y := g.unscreen(x, y)
			dx, dy := X-vc.x, Y-vc.y
			var A, B [3]float64
			var aa, ab, bb float64
			for i := range ax {
				A[i] = (float64(dx*ax[i].x) + float64(dy*ax[i].y)) / e.r[i]
				B[i] = ax[i].z / e.r[i]
				aa += float64(A[i] * A[i])
				ab += float64(A[i] * B[i])
				bb += float64(B[i] * B[i])
			}
			disc := float64(ab*ab) - float64(bb*(aa-1))
			if disc < 0 {
				continue
			}
			t := (-ab + math.Sqrt(disc)) / bb
			var l [3]float64
			var n av3
			for i := range ax {
				l[i] = A[i] + float64(B[i]*t)
				n = n.add(ax[i].mul(l[i] / e.r[i]))
			}
			bias := e.bias
			n = n.norm()
			if e.globe > 0 {
				// Lumps on one round body: the domain's own normal leaned towards the
				// whole head's, so it is lit as one knob.
				gv := g.view(e.gc)
				gn := av3{(X - gv.x) / e.gr.x, (Y - gv.y) / e.gr.y, (vc.z + t - gv.z) / e.gr.z}.norm()
				n = n.mul(1 - e.globe).add(gn.mul(e.globe)).norm()
			}
			v.shade(x, y, vc.z+t, n, e.id, e.sk, bias)
		}
	}
}

// --- the scene ----------------------------------------------------------------------------

type atpView struct {
	g         atpGeom
	p         *atpPainter
	st        ambientState
	prot      float64 // protons so far
	theta     float64 // the rotor's angle
	surge     float64 // Enter's flood, 0..1
	e         float64 // typing energy, 0..1
	clock     float64 // for drifting specks
	gloss     float64 // the highlight's tightness for the part being drawn…
	litTone   float64 // …and the tone past which it is all highlight
	rotorBias float64 // the rotor's extra light in a surge
	solidForm bool    // light in solid bands (the head)
	drum      av3     // when set, sphere normals lean towards this (the c-ring's outward normal)
	drumMix   float64 // by this much
}

func drawATP(c *dotCanvas, an spaceAnchor, st ambientState, s *atpBio) {
	g := atpFrame(c, an)
	v := &atpView{g: g, st: st, prot: atpShown(st, s), e: st.energy(), surge: s.surgeLevel(st)}
	v.theta = atpRotor(v.prot, atpDwell(v.e, v.surge))
	v.clock = st.pos + float64(st.drift*12)
	v.p = newATPPainter(c, s.zbuf, s.idbuf)
	s.zbuf, s.idbuf = v.p.z, v.p.id

	v.specks()
	v.membrane()
	v.gloss, v.litTone, v.solidForm = 8, 0.71, true
	v.rotorBias = float64(0.14 * v.surge)
	v.cRing()
	v.centralStalk()
	v.litTone, v.solidForm = 0.8, false
	v.subunitA()
	v.stalk()
	v.gloss, v.litTone, v.solidForm = 44, 9, true
	v.head()
	v.solidForm = false
	v.p.seams()
	v.flood()
	v.protons()
	v.nucleotides()
}

// specks scatters the faint particles of the two compartments: water and ions everywhere,
// ADP and phosphate in the matrix above, and protons in the intermembrane space below —
// several times more of them there than above, as the gradient has it (and more still as
// typing pumps it up).
func (v *atpView) specks() {
	c := v.p.c
	w, h := float64(c.w), float64(c.h)
	g := v.g
	_, memY := g.screen(0, float64(-atpMem*g.cp))
	n := int(w * h * 0.0016)
	sm := v.st.mix(atpSaltSpecks) ^ atpSaltSpecks // 0 at seed 0: the classic scatter
	c.use(matNone)
	for i := 0; i < n; i++ {
		x := wrapModF(float64(hash01(i, 5101^sm)*w)+float64(v.clock*0.004*(hash01(i, 5102^sm)-0.5)), w)
		y := wrapModF(float64(hash01(i, 5103^sm)*h)-float64(v.clock*0.002*hash01(i, 5104^sm)), h)
		c.set(int(x), int(y), inkFar)
	}
	// Protons: dense below the membrane, sparse above.
	np := int(float64(w*h*0.0009) * (1 + float64(0.8*v.e) + float64(1.2*v.surge)))
	c.use(matATPProton)
	for i := 0; i < np; i++ {
		x := wrapModF(float64(hash01(i, 5111^sm)*w)+float64(v.clock*0.02*(hash01(i, 5112^sm)-0.5)), w)
		y := wrapModF(float64(hash01(i, 5113^sm)*h)+float64(v.clock*0.012*(hash01(i, 5114^sm)-0.5)), h)
		if y < memY && hash01(i, 5115^sm) > 0.16 {
			continue // the matrix keeps about one in six
		}
		c.set(int(x), int(y), inkFar)
	}
	// ADP and phosphate drifting in the matrix.
	c.use(matATPADP)
	for i := 0; i < int(w*h*0.00022); i++ {
		x := wrapModF(float64(hash01(i, 5121^sm)*w)+float64(v.clock*0.008*(hash01(i, 5122^sm)-0.5)), w)
		y := wrapModF(float64(hash01(i, 5123^sm)*h)+float64(v.clock*0.005*(hash01(i, 5124^sm)-0.5)), h)
		if y > memY-8 {
			continue
		}
		c.set(int(x), int(y), inkFar)
		if hash01(i, 5125^sm) < 0.6 {
			c.set(int(x)+1, int(y), inkFar)
		}
	}
}

// membrane draws the inner mitochondrial membrane as a slab of lipid bilayer cut away in
// front of the rotor's axis: on the cut face, the two leaflets' head groups and their tails
// meeting in the middle; on top, the matrix-side leaflet's head groups receding into the
// distance. The slab hides what is inside it.
func (v *atpView) membrane() {
	g := v.g
	c := v.p.c
	yFaceLo := float64(-atpMem*g.cp) - float64(atpCutZ*g.sp)
	yFaceHi := float64(atpMem*g.cp) - float64(atpCutZ*g.sp)
	yTopHi := float64(atpMem*g.cp) + float64(atpMemBack*g.sp)
	_, py0 := g.screen(0, yTopHi)
	_, py1 := g.screen(0, yFaceLo)
	for y := int(math.Floor(py0)); y <= int(math.Ceil(py1)); y++ {
		for x := max(int(g.bandL), 0); x < int(g.bandR) && x < c.w; x++ {
			X, Y := g.unscreen(x, y)
			if Y < yFaceLo || Y > yTopHi {
				continue
			}
			if Y <= yFaceHi {
				// The cut face: model y from screen Y at z = cut.
				my := (Y + float64(atpCutZ*g.sp)) / g.cp
				v.faceDot(x, y, X, my, float64(my*g.sp)+float64(atpCutZ*g.cp))
				continue
			}
			// The top surface: model z from screen Y at y = +mem.
			mz := (float64(atpMem*g.cp) - Y) / g.sp
			v.topDot(x, y, X, mz, float64(atpMem*g.sp)+float64(mz*g.cp))
		}
	}
}

// lipidShown reports lipid li (centred at model x) present: all of them in the middle of the
// band, fewer and fewer towards its ends, so the membrane frays out rather than stopping.
func (v *atpView) lipidShown(li int, x float64) bool {
	g := v.g
	sx := g.cx + float64(x*g.s*atpAspect)
	feather := math.Max(14, float64(0.16*(g.bandR-g.bandL)))
	edge := dnaSmooth(g.bandL, g.bandL+feather, sx) * dnaSmooth(g.bandR, g.bandR-feather, sx)
	return hash01(li, 5173) < edge
}

// faceDot is one dot of the bilayer's cut face at model (X, my): in each leaflet a row of
// round head groups, a little varied, and from each a pair of soft, wavy tails reaching in to
// meet the other leaflet's at the midplane. The lower (intermembrane-side) leaflet is a shade
// darker, and its lipids sit half a step along from the upper ones'. Between them the slab is
// clear — it hides what is behind it but lets the specks show.
func (v *atpView) faceDot(x, y int, X, my, z float64) {
	g := v.g
	leaf, off, mat := 0, 0.0, matATPLipid
	if my < 0 {
		leaf, off, mat = 1, atpLipid/2, matNone // a shade darker: the theme's grey
	}
	i := math.Floor((X - off) / atpLipid)
	li := int(i)*2 + leaf
	cx := float64((i+0.5)*atpLipid) + off + float64((hash01(li, 5171)-0.5)*1.4)
	if !v.lipidShown(li, cx) {
		v.p.hide(x, y, z, atpIDMem)
		return
	}
	u := X - cx
	ay := math.Abs(my)
	rb := 2.35 + float64(0.55*hash01(li, 5172)) // the head group's radius (Å)
	headC := atpMem - rb
	du, dv := float64(u*g.s*atpAspect), float64((ay-headC)*g.s)
	rr := math.Max(1.3, float64(rb*g.s))
	if d2 := float64(du*du) + float64(dv*dv); d2 <= float64(rr*rr)+0.2 {
		ink := uint8(inkNear)
		if leaf == 1 {
			ink = inkMid // the theme's darker grey
		}
		v.p.solid(x, y, z, atpIDMem, mat, ink, 1)
		return
	}
	if ay > 0.6 && ay < headC-rb+0.4 {
		ph := float64(6.28 * hash01(li, 5174))
		for t, side := range [2]float64{-1.2, 1.2} {
			wave := float64(0.5 * math.Sin(float64(ay*0.8)+ph+float64(t)*1.3))
			if math.Abs(float64((u-side-wave)*g.s*atpAspect)) < 0.5 {
				v.p.solid(x, y, z, atpIDMem, matNone, inkFar, 1)
				return
			}
		}
	}
	v.p.hide(x, y, z, atpIDMem)
}

// topDot is one dot of the matrix-side leaflet seen from above: head groups on a staggered
// lattice, fading with distance and towards the band's ends.
func (v *atpView) topDot(x, y int, X, mz, z float64) {
	g := v.g
	back := -(mz - atpCutZ) // Å behind the cut
	row := math.Floor(back / (atpLipid * 0.8))
	off := 0.0
	if int(row)%2 != 0 {
		off = atpLipid / 2
	}
	i := math.Floor((X - off) / atpLipid)
	li := int(i)*64 + int(row)*2 + 1001
	cx := float64((i+0.5)*atpLipid) + off
	u := X - cx
	vv := back - float64((row+0.5)*atpLipid*0.8)
	du, dv := float64(u*g.s*atpAspect), float64(vv*g.sp*g.s)
	fade := 0.8 - float64(0.75*dnaSmooth(0, atpMemBack, back))
	if hash01(li, 5175) < fade && v.lipidShown(li, cx) &&
		float64(du*du)+float64(float64(dv*dv)*3) <= math.Max(1.4, float64(1.8*1.8*g.s*g.s)) {
		ink := uint8(inkMid)
		if back > atpMemBack*0.35 {
			ink = inkFar
		}
		v.p.solid(x, y, z, atpIDMem, matATPLipid, ink, 1)
		return
	}
	v.p.hide(x, y, z, atpIDMem)
}

// cRing draws the c-ring: c hairpins of two α-helices each, an inner ring and an outer ring,
// a little waisted at the membrane's middle, the loops at the top joining each pair.
func (v *atpView) cRing() {
	g := v.g
	for k := 0; k < atpC; k++ {
		az := atpCAz(v.theta, k)
		azIn := az + atpCStep*0.35
		out := func(y float64) av3 {
			f := y / atpRingTop
			r := atpRingOut - float64(1.6*(1-float64(f*f)))
			return atpCyl(az, r, y)
		}
		var po, pi []av3
		for y := atpRingBot; y <= atpRingTop+0.01; y += 4 {
			po = append(po, out(y))
			pi = append(pi, atpCyl(azIn, atpRingIn, y+2))
		}
		// Each helix is lit partly as itself and partly as a facet of the drum, so the
		// ring turns as one cylinder: bright where it faces the light, darkening round its
		// sides and far side, the helices crowding together towards its edges.
		v.drum, v.drumMix = g.dir(atpCyl(az, 1, 0)), 0.55
		v.tube(po, func(float64) float64 { return atpHelixOut }, atpIDC+uint8(2*k), atpSkinRotor, v.rotorBias)
		v.tube(pi, func(float64) float64 { return atpHelixIn }, atpIDC+uint8(2*k+1), atpSkinRotor, v.rotorBias-0.3)
		// The polar loop over the top.
		loop := []av3{out(atpRingTop), atpCyl((az+azIn)/2, (atpRingOut+atpRingIn)/2, atpRingTop+4), atpCyl(azIn, atpRingIn, atpRingTop+2)}
		v.tube(loop, func(float64) float64 { return 3 }, atpIDC+uint8(2*k), atpSkinRotor, v.rotorBias)
	}
	v.drumMix = 0
}

// subunitA draws subunit a, the stator's foot in the membrane, pressed against the ring.
func (v *atpView) subunitA() {
	az := atpStatorAz
	radial := atpCyl(az, 1, 0)
	tang := av3{math.Cos(az), 0, -math.Sin(az)}
	v.ellipsoid(atpEllipsoid{
		c:  atpCyl(az, atpRingOut+12, -2),
		ax: [3]av3{radial, av3{0, 1, 0}, tang},
		r:  [3]float64{9, 17, 17},
		id: atpIDA, sk: atpSkinStator, bias: -0.08,
	})
}

// atpStalkPath is the peripheral stalk (b, d, F6), from beside subunit a in the membrane, up
// the head's flank, to OSCP on its crown (azimuth°, radius, height).
var atpStalkPath = [...][3]float64{
	{92, 40, -16}, {93, 44, 16}, {96, 55, 44}, {99, 60, 76}, {99, 60.5, 108},
	{98, 57, 134}, {97, 45, 150}, {96, 26, 158},
}

func (v *atpView) stalk() {
	var pts []av3
	for i := 0; i+1 < len(atpStalkPath); i++ {
		a, b := atpStalkPath[i], atpStalkPath[i+1]
		for s := 0; s < 4; s++ {
			f := float64(s) / 4
			lerp := func(k int) float64 { return a[k] + float64((b[k]-a[k])*f) }
			pts = append(pts, atpCyl(lerp(0)*math.Pi/180, lerp(1), lerp(2)))
		}
	}
	last := atpStalkPath[len(atpStalkPath)-1]
	pts = append(pts, atpCyl(last[0]*math.Pi/180, last[1], last[2]))
	v.tube(pts, func(t float64) float64 { return 6.2 - float64(2.6*dnaSmooth(0.2, 0.6, t)) }, atpIDStalk, atpSkinStator, 0)
	// OSCP, capping the head.
	az := 95 * math.Pi / 180
	v.ellipsoid(atpEllipsoid{
		c:  atpCyl(az, 8, atpHeadY+atpHeadTop+5),
		ax: [3]av3{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}},
		r:  [3]float64{17, 10, 17},
		id: atpIDOSCP, sk: atpSkinStator,
	})
}

// atpDomains are each head subunit's three domains — the N-terminal β-barrel crown, the
// nucleotide-binding domain, the C-terminal helical bundle — as ellipsoids: height above the
// head's centre, distance off the axis, and radial, vertical and tangential semi-axes (Å).
var atpDomains = [3][5]float64{
	{27, 18, 15, 13, 15},
	{4, 28, 19, 18, 19},
	{-21, 26, 17, 14, 17},
}

// head draws α3β3: six subunits alternating round the axis like the segments of an orange,
// each a stack of its three domains. Each β swings its lower half out as its site opens and
// hugs in as it closes.
func (v *atpView) head() {
	for j := 0; j < 6; j++ {
		az := atpBeta0Az + float64(j)*math.Pi/3
		sk := atpSkinAlpha
		open, glow := 0.0, 0.0
		if j%2 == 0 {
			sk = atpSkinBeta
			q := atpBetaPhase(v.prot, j/2)
			open = atpOpenness(q)
			// A warm flush as it opens and lets its ATP go.
			glow = float64(0.3 * math.Max(dnaSmooth(2.6, 3, q), 1-dnaSmooth(0, 0.4, q)))
		}
		radial := atpCyl(az, 1, 0)
		tang := av3{math.Cos(az), 0, -math.Sin(az)}
		for d, dm := range atpDomains {
			rho := dm[1] + float64(float64(d)*2.6*open) // the lower domains swing out
			v.ellipsoid(atpEllipsoid{
				c:  atpCyl(az, rho, atpHeadY+dm[0]),
				ax: [3]av3{radial, {0, 1, 0}, tang},
				r:  [3]float64{dm[2], dm[3], dm[4]},
				id: atpIDLobe + uint8(j), sk: sk, bias: glow + 0.04,
				globe: 0.6, gc: av3{0, atpHeadY + 3, 0}, gr: av3{atpHeadOut, 38, atpHeadOut},
			})
		}
	}
}

// atpOpenness is how open a β site is at phase q: fully open through most of the open phase,
// closing as substrates bind, shut while loose and tight, opening at the end.
func atpOpenness(q float64) float64 {
	switch {
	case q < 1:
		return 1 - dnaSmooth(0.75, 1.15, q)
	case q > 2.8:
		return dnaSmooth(2.8, 3, q)
	}
	return 1 - dnaSmooth(0.75, 1.15, q)
}

// centralStalk draws the rotor's top: γ, δ and ε's foot on the ring, with δ and ε bulging to
// one side so the turn shows, and γ's coiled coil rising into the head.
func (v *atpView) centralStalk() {
	th := v.theta
	v.ellipsoid(atpEllipsoid{
		c:  av3{0, atpRingTop + 9, 0},
		ax: [3]av3{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}},
		r:  [3]float64{15, 9, 15},
		id: atpIDFoot, sk: atpSkinRotor,
	})
	v.sphere(atpCyl(th+0.4, 13, atpRingTop+11), 8.5, atpIDFoot, atpSkinRotor, v.rotorBias+0.05)
	// γ's two long helices, wound round each other, bowed towards the bulge.
	for h := 0; h < 2; h++ {
		var pts []av3
		for y := atpRingTop + 14; y <= atpHeadY-20; y += 3 {
			bow := float64(6 * math.Sin(math.Pi*(y-atpRingTop)/(atpHeadY-atpRingTop)))
			ph := th + float64(float64(h)*math.Pi) + float64(y*0.05)
			base := atpCyl(th+0.4, bow, y)
			pts = append(pts, base.add(atpCyl(ph, 3.4, 0)))
		}
		v.tube(pts, func(float64) float64 { return 3.4 }, atpIDGamma, atpSkinRotor, v.rotorBias)
	}
}

// protons draws the protons on their way: riding the c-subunits round through the lipid on
// their glutamates, climbing a's entry half-channel from below, and leaving by its exit
// half-channel into the matrix. The channels run inside a, so protons in them are drawn
// over it.
func (v *atpView) protons() {
	entry := atpStatorAz + atpCStep/2
	exit := atpStatorAz - atpCStep/2
	site := atpRingOut + atpHelixOut - 1.2
	inFrom, inMid, inTo := atpCyl(entry+0.25, atpRingOut+16, -48), atpCyl(entry+0.1, atpRingOut+9, -16), atpCyl(entry, site, 0)
	outFrom, outMid, outTo := atpCyl(exit, site, 0), atpCyl(exit-0.06, atpRingOut+9, 20), atpCyl(exit-0.35, atpRingOut+22, 62)
	for k := 0; k < atpC; k++ {
		lap := atpCLap(v.prot, k)
		az := atpCAz(v.theta, k)
		if lap < atpC-1 {
			v.proton(atpCyl(az, site, 0), 1, 3)
		}
		// The next proton, climbing a's entry channel from the intermembrane space.
		if lap > atpC-0.8 {
			t := (lap - (atpC - 0.8)) / 0.8
			v.proton(atpBezier(inFrom, inMid, inTo, dnaSmooth(0, 1, t)), 1, 16)
		}
		// The last one off, up a's exit channel and away into the matrix.
		if age := wrapModF(v.prot+float64(k)-(atpC-1), atpC); age < 3.5 {
			var p av3
			if age < 1 {
				p = atpBezier(outFrom, outMid, outTo, dnaSmooth(0, 1, age))
			} else {
				p = outTo.add(av3{float64(-6 * (age - 1)), float64(9 * (age - 1)), 0})
			}
			v.proton(p, 1-dnaSmooth(2.2, 3.5, age), 16)
		}
	}
}

// flood is Enter's surge: protons crowding the membrane's underside in a pink haze, and a
// stream of them pouring up a's entry channel.
func (v *atpView) flood() {
	if v.surge <= 0 {
		return
	}
	g := v.g
	c := v.p.c
	_, memBot := g.screen(0, float64(-atpMem*g.cp)-float64(atpCutZ*g.sp))
	depth := math.Max(8, g.bottom-memBot)
	// Each surge floods a little differently (variety, per Enter): its own grain, a bank
	// where the protons crowd thickest somewhere along the membrane, and its own stream.
	key := v.st.eventKey()
	grain := uint32(v.st.pick(atpSaltHaze, key, 1<<16)) * 0x9E3779B1
	bankAmp := float64(0.45 * math.Abs(v.st.vary(atpSaltBankW, key)))
	bankX := g.bandL + float64((g.bandR-g.bandL)*(0.5+float64(0.4*v.st.vary(atpSaltBank, key))))
	bankW := math.Max(8, float64((g.bandR-g.bandL)*0.3))
	c.use(matATPProton)
	for y := int(memBot) + 1; y < int(g.bottom) && y < c.h; y++ {
		f := (float64(y) - memBot) / depth
		dens := float64(v.surge*0.05) + float64(float64(v.surge*0.4)*float64((1-f)*(1-f))*(1-f))
		// Each row drifts on its own beat, so the haze seethes rather than jumps.
		shift := int(wrapModF(float64(v.clock*0.05)+float64(hash01(y, 5152^grain)*8), 64))
		for x := max(int(g.bandL), 0); x < int(g.bandR) && x < c.w; x++ {
			d := dens
			if bankAmp > 0 {
				u := (float64(x) - bankX) / bankW
				d = float64(dens * (1 - bankAmp + float64(float64(2*bankAmp)*math.Exp(-float64(u*u)))))
			}
			if hash01((x+shift)*7919+y*104729, 5151^grain) < d && v.p.z[y*c.w+x] == atpZNone {
				c.set(x, y, inkFar)
			}
		}
	}
	entry := atpStatorAz + atpCStep/2
	from := atpCyl(entry+0.25, atpRingOut+16, -48)
	mid := atpCyl(entry+0.1, atpRingOut+9, -16)
	to := atpCyl(entry, atpRingOut+atpHelixOut-1.2, 0)
	stream := 6 + v.st.pick(atpSaltStream, key, 4) - v.st.pick(atpSaltStream+1, key, 2) // 5..9
	rate := 1.5 + float64(0.3*v.st.vary(atpSaltRate, key))
	for k := 0; k < stream; k++ {
		t := wrapModF(float64(v.prot*rate)+float64(k)/float64(stream), 1)
		v.proton(atpBezier(from, mid, to, t), v.surge, 16)
	}
}

// proton draws one bright proton (vis 0..1 thins it as it fades), lifted towards the viewer
// by lift Å so it shows through what it is passing through.
func (v *atpView) proton(p av3, vis, lift float64) {
	if vis <= 0 {
		return
	}
	g := v.g
	vp := g.view(p)
	x, y := g.screen(vp.x, vp.y)
	ix, iy := roundInt(x), roundInt(y)
	if vis < 1 && hash01(ix*7+iy*131, 5131) > vis {
		return
	}
	for _, d := range [5][2]int{{0, 0}, {1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
		v.p.over(ix+d[0], iy+d[1], vp.z+lift, matATPProton, inkLight)
	}
}

// atpBezier is a quadratic Bézier point.
func atpBezier(a, b, c av3, t float64) av3 {
	u := 1 - t
	return a.mul(float64(u * u)).add(b.mul(float64(2 * u * t))).add(c.mul(float64(t * t)))
}

// nucleotides draws each β site's ligands — ADP and phosphate coming in while it is open,
// held while loose, ATP while tight — and each released ATP floating up into the matrix.
func (v *atpView) nucleotides() {
	for i := 0; i < 3; i++ {
		q := atpBetaPhase(v.prot, i)
		az := atpBetaAz(i)
		site := atpCyl(az-0.28, atpHeadOut-1, atpHeadY-2)
		switch {
		case q > 0.35 && q < 1.05:
			t := dnaSmooth(0.35, 1.0, q)
			from := atpCyl(az-0.5, atpHeadOut+28, atpHeadY-34)
			v.glyph(atpBezier(from, atpCyl(az-0.35, atpHeadOut+12, atpHeadY-2), site, t), 0, 1-float64(0.5*(1-t)))
		case q >= 1.05:
			// Held loose, then squeezed into ATP as the site goes tight.
			v.glyph(site, dnaSmooth(1.85, 2.15, q), 1)
		}
		// The ATP let go most recently by this β, floating off.
		if a := atpReleaseAge(v.prot, i); a < 4.5 {
			t := a / 4.5
			out := atpCyl(az-0.28, atpHeadOut+float64(40*t), atpHeadY-2+float64(52*dnaSmooth(0, 1, t)))
			v.glyph(out, 1, 1-dnaSmooth(0.6, 1, t))
			if a < 0.3 {
				v.sparkle(atpCyl(az-0.28, atpHeadOut+2, atpHeadY-2), 2)
			}
		}
	}
}

// glyph draws a nucleotide: the adenosine as a small ring, its phosphates trailing — three
// for ATP; two and a separate phosphate for ADP + Pi. atp (0..1) dissolves one into the
// other, dot by dot.
func (v *atpView) glyph(p av3, atp, vis float64) {
	if vis <= 0 {
		return
	}
	g := v.g
	vp := g.view(p)
	x, y := g.screen(vp.x, vp.y)
	ix, iy := roundInt(x), roundInt(y)
	z := vp.z + 3
	for n, d := range [...][2]int{{0, 0}, {1, 0}, {-1, 1}, {2, 1}, {0, 2}, {1, 2}, {3, 1}, {4, 1}, {5, 1}, {6, 1}} {
		isATP := hash01(n, 5143) < atp
		if n == 8 && !isATP || n == 9 && isATP {
			continue // ATP's third phosphate, or ADP's loose one
		}
		if vis < 1 && hash01((ix+d[0])*7+(iy+d[1])*131, 5141) > vis {
			continue
		}
		mat := matATPADP
		if isATP {
			mat = matATPATP
		}
		v.p.over(ix+d[0], iy+d[1], z, mat, inkLight) // bright ink, so it wins its cells
	}
	if atp < 1 || vis < 0.5 {
		return
	}
	// A faint glow round a free ATP.
	for _, d := range [...][2]int{{-2, 0}, {-2, 2}, {0, -1}, {2, -1}, {0, 3}, {2, 3}, {4, 0}, {4, 2}, {6, 1}, {-3, 1}} {
		if v.p.c.at(ix+d[0], iy+d[1]) == inkNone {
			v.p.over(ix+d[0], iy+d[1], z, matATPATP, inkFar)
		}
	}
}

// sparkle is a small bright star (a launch, a flash).
func (v *atpView) sparkle(p av3, r int) {
	g := v.g
	vp := g.view(p)
	x, y := g.screen(vp.x, vp.y)
	ix, iy := roundInt(x), roundInt(y)
	for d := -r; d <= r; d++ {
		v.p.over(ix+d, iy, vp.z+4, matFlash, inkLight)
		v.p.over(ix, iy+d, vp.z+4, matFlash, inkLight)
	}
}
