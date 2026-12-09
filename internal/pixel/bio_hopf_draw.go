package pixel

import (
	"math"
	"sync"
)

// Drawing the hopf scene. ℝ³ (the stereographic image of S³) is turned to the camera — x
// right, y up, z towards the viewer — with a mild perspective. Every fibre is a glossy tube
// round its circle: a dense run of small spheres splatted into a depth buffer, each dot lit
// from its sphere's normal (diffuse from the upper left, a specular glint, and a depth cue
// that lets the far side of the structure sink back). A resolve pass then gives every
// braille cell to the tube nearest in it — a cell shows one colour — so a fibre passing
// under another breaks cleanly for a cell instead of lending it its colour.

const hopfAspect = 1.15 // terminal dots are a little narrower than tall

// hopfGeom places the picture on the canvas.
type hopfGeom struct {
	cx, cy      float64 // the origin of ℝ³ (dots)
	s           float64 // vertical dots per unit of ℝ³
	rot         cmat3   // ℝ³ → camera
	dist        float64 // the camera's distance (units), for the perspective
	reach       float64 // the structure's bounding radius (units)
	rt          float64 // a tube's radius (vertical dots)
	top, bottom float64 // the open area's top and bottom (dots)
	left, right float64 // and its sides
	axisLen     float64 // how far the axis is drawn each way (units)
	icx, icy    float64 // the base sphere inset's centre (dots)…
	ir          float64 // …and radius (vertical dots)
}

// hopfOuter is the outermost ring's polar angle at its furthest lean.
func hopfOuter() float64 {
	return hopfRingSpecs[len(hopfRingSpecs)-1].theta + hopfTiltMax
}

// hopfReach is the outermost torus's bounding radius, (1 + sin(θ/2))/cos(θ/2).
func hopfReach() float64 {
	th := hopfOuter()
	return (1 + math.Sin(th/2)) / math.Cos(th/2)
}

func hopfFrame(c *dotCanvas, an spaceAnchor, pose hopfPose) hopfGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, bw := w/2, w
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, bw, top, bottom = an.cx, 2*an.r, an.top, math.Min(an.bottom, float64(c.h))
	}
	h := bottom - top
	ex, ey := hopfExtent()
	// At its very widest (a rare pose) it may brush the edges, where it fades.
	s := float64(1.06 * math.Min((bw/2-2)/float64(ex*hopfAspect), (h/2-2)/ey))
	s = math.Max(s, 5)
	reach := hopfReach()
	g := hopfGeom{
		cx: cx, cy: top + h/2, s: s, reach: reach, dist: hopfPersp * reach,
		rt:  clampF(float64(0.034*s), 1.05, 2.1),
		top: top, bottom: bottom, left: cx - bw/2, right: cx + bw/2,
		axisLen: math.Hypot(bw/hopfAspect, h) / 2 / s,
		rot:     hopfCamera(pose, hopfLean),
	}
	// The base sphere, small in the open area's lower left; where there's room to spare, the
	// structure moves right or up to give it its corner.
	g.ir = clampF(float64(0.085*math.Min(bw/hopfAspect, h)), 7, 15)
	g.icx = g.left + float64(g.ir*hopfAspect) + 4
	g.icy = bottom - g.ir - 4
	needX, needY := float64(ex*hopfAspect*s), float64(ey*s)
	wantX := g.left + float64(1.4*g.ir*hopfAspect) + 4 + needX
	g.cx = math.Max(g.cx, math.Min(wantX, g.right-needX-2))
	wantY := bottom - float64(1.4*g.ir) - 4 - needY
	g.cy = math.Min(g.cy, math.Max(wantY, top+needY+2))
	return g
}

// hopfLean is the camera's roll: the axis's top leans a touch to the right (radians).
const hopfLean = 0.12

var (
	hopfExtentOnce sync.Once
	hopfExtentX    float64
	hopfExtentY    float64
)

// hopfExtent is how far the structure reaches across and up the screen (units, with the
// perspective) at its widest over every pose it takes: worked out once, by sampling.
func hopfExtent() (ex, ey float64) {
	hopfExtentOnce.Do(func() {
		dist := hopfPersp * hopfReach()
		for it := 0; it <= 2; it++ {
			for id := 0; id < 6; id++ {
				for ie := 0; ie <= 2; ie++ {
					for is := 0; is < 8; is++ {
						pose := hopfPose{
							spin: 2 * math.Pi * float64(is) / 8,
							tilt: hopfTiltMax * float64(it) / 2,
							tdir: 2 * math.Pi * float64(id) / 6,
							elev: (hopfElev + float64(hopfElevSwing*float64(ie-1))) * math.Pi / 180,
						}
						rot := hopfCamera(pose, hopfLean)
						for _, f := range hopfBases(pose) {
							if f.ring == hopfSouth {
								continue
							}
							hc := hopfFibreCircle(f.base)
							for k := 0; k < 36; k++ {
								q := rot.apply(hc.at(2 * math.Pi * float64(k) / 36))
								pf := dist / (dist - q.z)
								hopfExtentX = math.Max(hopfExtentX, math.Abs(float64(q.x*pf)))
								hopfExtentY = math.Max(hopfExtentY, math.Abs(float64(q.y*pf)))
							}
						}
					}
				}
			}
		}
	})
	return hopfExtentX, hopfExtentY
}

// hopfCamera turns ℝ³ to the camera: raised by elev (looking down on the equatorial plane)
// and rolled by lean (the axis's top to the right).
func hopfCamera(pose hopfPose, lean float64) cmat3 {
	ce, se := math.Cos(pose.elev), math.Sin(pose.elev)
	cl, sl := math.Cos(lean), math.Sin(lean)
	view := cmat3{{1, 0, 0}, {0, se, ce}, {0, -ce, se}}
	roll := cmat3{{cl, sl, 0}, {-sl, cl, 0}, {0, 0, 1}}
	return roll.times(view)
}

// project maps a point of ℝ³ to dots, its depth (dots, nearer is larger) and the
// perspective's scale there.
func (g *hopfGeom) project(p cv3) (x, y, z, f float64) {
	q := g.rot.apply(p)
	f = g.dist / (g.dist - q.z)
	k := float64(f * g.s)
	return g.cx + float64(q.x*k*hopfAspect), g.cy - float64(q.y*k), float64(q.z * g.s), f
}

// --- the depth buffer ----------------------------------------------------------------------

// How a dot is lit, dimmest to brightest. A hole holds its depth (it hides what is behind)
// but shows nothing: the dither of a tube in shadow.
const (
	hopfHole uint8 = iota
	hopfFaint
	hopfDim
	hopfBody
	hopfGlint
	hopfLit // lit by Enter
)

type hopfBuf struct {
	w, h int
	dim  float64 // how far the fibre being drawn steps back (0 not at all … 1)
	z    []float32
	fib  []int16 // the fibre holding the dot, −1 for none
	tone []uint8
	// the open area, whose edges the picture fades out over
	top, bot, left, right float64
}

const hopfZNone = -1e30

func (s *hopfBio) buffer(c *dotCanvas, g *hopfGeom) *hopfBuf {
	n := c.w * c.h
	b := &s.buf
	if cap(b.z) < n {
		b.z, b.fib, b.tone = make([]float32, n), make([]int16, n), make([]uint8, n)
	}
	b.w, b.h = c.w, c.h
	b.z, b.fib, b.tone = b.z[:n], b.fib[:n], b.tone[:n]
	for i := range b.z {
		b.z[i], b.fib[i], b.tone[i] = hopfZNone, -1, hopfHole
	}
	b.top, b.bot, b.left, b.right = g.top, g.bottom, g.left, g.right
	b.dim = 0
	return b
}

// edge fades what's drawn over the open area's edges.
func (b *hopfBuf) edge(x, y int) float64 {
	f, e := float64(y), 1.0
	if f < b.top+8 || f > b.bot-8 {
		e = dnaSmooth(b.top, b.top+8, f) * dnaSmooth(b.bot, b.bot-8, f)
	}
	if fx := float64(x); fx < b.left+6 || fx > b.right-6 {
		e *= dnaSmooth(b.left, b.left+6, fx) * dnaSmooth(b.right, b.right-6, fx)
	}
	return e
}

// The light comes from the upper left, in front (camera space); the eye looks down −z.
var (
	hopfLight = cv3{-0.5, 0.62, 0.6}.norm()
	hopfHalf  = cv3{-0.5, 0.62, 1.6}.norm() // halfway between the light and the eye
)

// splat draws one small sphere of a tube — radius rt (vertical dots) at dots (x, y), depth
// z — into the buffer, each dot lit from the sphere's normal and sn, the normal (camera
// space) of the torus the fibre lies on (zero for a lone fibre). zn is the sphere's depth in
// the structure (−1 at the very back, 1 at the very front); glow > 0 lights it for Enter.
func (b *hopfBuf) splat(x, y, z, rt, zn float64, sn cv3, fib int16, glow, dens float64) {
	rx := float64(rt * hopfAspect)
	x0, x1 := max(int(math.Ceil(x-rx)), 0), min(int(math.Floor(x+rx)), b.w-1)
	y0, y1 := max(int(math.Ceil(y-rt)), 0), min(int(math.Floor(y+rt)), b.h-1)
	if x0 > x1 || y0 > y1 {
		return
	}
	cue := dnaSmooth(-1.0, 0.55, zn) // 0 at the back … 1 in front
	// The torus's own light: its outside lit from the upper left; where we see its inside (the
	// far wall through the hole, the shell's inner face through a gap) it is in shade.
	surf, shine, inside := 1.0, 0.0, false
	if sn != (cv3{}) {
		if sn.z < 0 {
			sn, inside = sn.mul(-1), true
		}
		surf = 0.18 + float64(0.82*math.Max(0, sn.dot(hopfLight)))
		if inside {
			surf *= 0.6
		} else {
			// The torus's sheen: a broad highlight on its shoulder towards the light.
			h := math.Max(0, sn.dot(hopfHalf))
			h2 := float64(h * h)
			h4 := float64(h2 * h2)
			h8 := float64(h4 * h4)
			shine = float64(h8 * h8)
		}
	}
	r2 := float64(rt * rt)
	for py := y0; py <= y1; py++ {
		dy := y - float64(py)
		for px := x0; px <= x1; px++ {
			dx := (float64(px) - x) / hopfAspect
			d2 := float64(dx*dx) + float64(dy*dy)
			if d2 > r2 {
				continue
			}
			nz := math.Sqrt(r2 - d2)
			k := py*b.w + px
			pz := float32(z + nz)
			if pz <= b.z[k] {
				continue
			}
			b.z[k], b.fib[k] = pz, fib
			n := cv3{dx / rt, dy / rt, nz / rt}
			b.tone[k] = hopfTone(n, surf, shine, cue, glow, float64(dens*b.edge(px, py)*(1-float64(0.45*b.dim))), b.dim, inside, px, py)
		}
	}
}

// hopfTone lights one dot of a tube: n its surface normal (camera space), surf the torus's
// light there, cue its depth cue, glow Enter's light, fade the open area's edge.
func hopfTone(n cv3, surf, shine, cue, glow, fade, dim float64, inside bool, x, y int) uint8 {
	if fade <= 0 || !dither(x, y, fade) {
		return hopfHole
	}
	if glow > 0 && dither(x, y, glow) {
		return hopfLit
	}
	diff := math.Max(0, n.dot(hopfLight))
	h := math.Max(0, n.dot(hopfHalf))
	spec := float64(h * h) // the tube's own roundness
	lum := float64(surf * (0.55 + float64(0.45*diff)) * (0.3 + float64(0.7*cue)))
	if dim > 0 {
		lum *= 1 - dim
		shine *= 1 - dim
	}
	switch {
	case float64(shine*spec) > hopfGlintAt && cue > 0.4:
		return hopfGlint
	case lum > hopfBodyLum && !inside:
		return hopfBody
	case lum > hopfDimLum:
		return hopfDim
	case lum > 0.1:
		if dither(x, y, 0.75) {
			return hopfFaint
		}
	default:
		if dither(x, y, 0.4) {
			return hopfFaint
		}
	}
	return hopfHole
}

// The lighting's thresholds: a dot's light above which it is body colour, or thinned, and the
// sheen above which it glints.
const (
	hopfBodyLum = 0.42
	hopfDimLum  = 0.24
	hopfGlintAt = 0.55
)

// resolve gives every 2×4 braille cell to its nearest tube — every dot more than depth
// behind the cell's nearest is dropped — and inks the canvas.
func (b *hopfBuf) resolve(c *dotCanvas, depth float64, mats func(fib int16) hopfMats) {
	w, h := b.w, b.h
	for cy := 0; cy < h; cy += 4 {
		for cx := 0; cx < w; cx += 2 {
			near := float32(hopfZNone)
			for y := cy; y < min(cy+4, h); y++ {
				for x := cx; x < min(cx+2, w); x++ {
					near = max(near, b.z[y*w+x])
				}
			}
			if near <= hopfZNone/2 {
				continue
			}
			lim := near - float32(depth)
			for y := cy; y < min(cy+4, h); y++ {
				for x := cx; x < min(cx+2, w); x++ {
					k := y*w + x
					if b.z[k] < lim || b.tone[k] == hopfHole || b.fib[k] < 0 {
						continue
					}
					m := mats(b.fib[k])
					if m.mute > 0 && b.tone[k] != hopfLit && dither(x, y, m.mute) {
						m.body, m.glint = matNone, matNone
					}
					switch b.tone[k] {
					case hopfFaint: // in shade, far back: sparse
						if !dither(x, y, 0.5) {
							continue
						}
						c.use(m.body)
						c.set(x, y, inkFar)
					case hopfDim: // in shade or further back: thinned
						if !dither(x, y, 0.55) {
							continue
						}
						c.use(m.body)
						c.set(x, y, inkMid)
					case hopfBody:
						c.use(m.body)
						c.set(x, y, inkNear)
					case hopfGlint:
						c.use(m.glint)
						c.set(x, y, inkNear)
					case hopfLit:
						c.use(m.lit)
						c.set(x, y, inkLight)
					}
				}
			}
		}
	}
}

// hopfMats is a fibre's colours: its body (in shade and round the back it thins rather than
// darkens), its glint, and lit by Enter.
type hopfMats struct {
	body, glint, lit pixelMat
	mute             float64 // the share of its dots greyed while Enter's pair shows
}

var (
	hopfVivids = [hopfHues]pixelMat{matHopfRed, matHopfGold, matHopfGreen, matHopfCyan, matHopfBlue, matHopfMagenta}
	hopfPales  = [hopfHues]pixelMat{matHopfRedPale, matHopfGoldPale, matHopfGreenPale, matHopfCyanPale, matHopfBluePale, matHopfMagPale}
)

// hopfMat is a fibre's colours: its base point's longitude on the hue wheel, and its latitude
// in lightness — the inner torus's (nearer the north pole) pale; the north pole's fibre white,
// the south pole's (the axis) grey.
func hopfMat(f hopfFibre) hopfMats {
	switch f.ring {
	case hopfNorth:
		return hopfMats{matFlash, matFlash, matFlash, 0}
	case hopfSouth: // the axis: grey, quiet
		return hopfMats{matNone, matFlash, matFlash, 0}
	}
	if f.ring == 0 {
		return hopfMats{hopfPales[f.hue], matFlash, matFlash, 0}
	}
	return hopfMats{hopfVivids[f.hue], matFlash, matFlash, 0}
}

// --- the scene ----------------------------------------------------------------------------

type hopfView struct {
	g     hopfGeom
	b     *hopfBuf
	pose  hopfPose
	tilt  cmat3 // the rings' lean
	bases []hopfFibre
	circ  []hopfCircle
	mats  []hopfMats
	story hopfStory
	hasSt bool
	// Enter's pair: where b passes through a's disc, and where each starts to light.
	pierce cv3
	startA float64
	startB float64
}

func drawHopf(c *dotCanvas, an spaceAnchor, st ambientState, s *hopfBio) {
	pose := hopfPoseAt(st)
	g := hopfFrame(c, an, pose)
	v := &hopfView{g: g, b: s.buffer(c, &g), pose: pose, tilt: hopfTiltRot(pose), bases: hopfBases(pose)}
	v.story, v.hasSt = s.active(st)
	v.circ = make([]hopfCircle, len(v.bases))
	v.mats = make([]hopfMats, len(v.bases))
	for i, f := range v.bases {
		v.mats[i] = hopfMat(f)
		if f.ring != hopfSouth {
			v.circ[i] = hopfFibreCircle(f.base)
		}
	}
	if v.hasSt {
		ca, cb := v.circ[v.story.a], v.circ[v.story.b]
		_, v.pierce = hopfLinks(ca, cb)
		v.startA, v.startB = ca.angleOf(v.pierce), cb.angleOf(v.pierce)
		// a lights up white, b in its own hue lightened.
		if f := v.bases[v.story.b]; f.ring > 0 {
			v.mats[v.story.b].lit = hopfPales[f.hue]
		}
	}
	hopfSpecks(c, st)
	for i, f := range v.bases {
		v.b.dim = 0
		if v.hasSt && i != v.story.a {
			// The rest steps back, greying (b too, until it lights).
			back := v.story.focus()
			if i == v.story.b {
				lit, _, _ := v.lit(i)
				back *= 1 - lit
			}
			v.b.dim = float64(0.4 * back)
			v.mats[i].mute = float64(0.38 * back)
		}
		if f.ring == hopfSouth {
			v.axis(i)
		} else {
			v.fibre(i)
		}
	}
	v.b.resolve(c, float64(2.2*g.rt), func(fib int16) hopfMats { return v.mats[fib] })
	if v.hasSt {
		v.enter(c)
		v.hidden(c, v.story.a)
		v.hidden(c, v.story.b)
	}
	v.inset(c)
}

// hopfSpecks scatters a faint, slowly drifting dust over the whole canvas.
func hopfSpecks(c *dotCanvas, st ambientState) {
	w, h := float64(c.w), float64(c.h)
	t := st.drift + float64(st.pos*0.05)
	c.use(matNone)
	for i := 0; i < int(w*h*0.0016); i++ {
		x := wrapModF(float64(hash01(i, 4661)*w)+float64(t*0.03*(hash01(i, 4662)-0.5)), w)
		y := wrapModF(float64(hash01(i, 4663)*h)+float64(t*0.02*(hash01(i, 4664)-0.5)), h)
		c.set(int(x), int(y), inkFar)
	}
}

// fibre draws fibre i as a glossy tube round its circle (the north pole's finer).
func (v *hopfView) fibre(i int) {
	g := &v.g
	hc := v.circ[i]
	f := v.bases[i]
	// Sample every ~0.55 dot of the circle at its largest on screen.
	n := int(math.Ceil(2 * math.Pi * float64(hc.r*g.s) * 1.15 * hopfAspect / 0.55))
	n = max(n, 48)
	lit, spread, from := v.lit(i)
	rt := g.rt
	if f.ring == hopfNorth {
		rt = math.Max(0.8, float64(0.6*rt))
	}
	// Its neighbour on the ring, to thin the tube where the fibres crowd on screen.
	nb := -1
	if f.ring >= 0 {
		nb = i + 1
		if nb >= len(v.bases) || v.bases[nb].ring != f.ring {
			nb = i - 1
		}
	}
	ax := v.tilt.apply(cv3{0, 0, 1})
	for k := 0; k < n; k++ {
		a := 2 * math.Pi * float64(k) / float64(n)
		p := hc.c.madd(hc.e1, float64(hc.r*math.Cos(a))).madd(hc.e2, float64(hc.r*math.Sin(a)))
		x, y, z, fp := g.project(p)
		if y < g.top-6 || y > g.bottom+6 {
			continue
		}
		glow := 0.0
		if lit > 0 {
			// Lit outwards both ways from its starting point.
			d := math.Abs(wrapModF(a-from+math.Pi, 2*math.Pi) - math.Pi)
			if d <= float64(spread*math.Pi) {
				glow = lit
			}
		}
		zn := z / (g.reach * g.s)
		rad, dens := float64(rt*fp), 1.0
		var sn cv3
		if f.ring >= 0 {
			sn = g.rot.apply(hopfShellNormal(p, ax))
			t := g.rot.apply(hc.e2.mul(math.Cos(a)).madd(hc.e1, -math.Sin(a)))
			sp := v.spacing(p, t, v.circ[nb], fp)
			if sp < float64(2*rad)+1.6 && lit == 0 {
				rad = math.Max(0.6, (sp-1.6)/2)
				dens = clampF((sp-0.4)/2.4, 0.35, 1)
			}
		}
		v.b.splat(x, y, z, rad, zn, sn, int16(i), glow, dens)
	}
}

// spacing is how far apart on screen (dots, across the tube) the point p of a fibre — its
// heading t in camera space, its perspective scale fp — and the neighbouring fibre nc are.
func (v *hopfView) spacing(p, t cv3, nc hopfCircle, fp float64) float64 {
	g := &v.g
	q := p.sub(nc.c)
	nrm := nc.normal()
	qp := q.madd(nrm, -q.dot(nrm))
	l := qp.length()
	if l < 1e-9 {
		return 0
	}
	d := g.rot.apply(nc.c.madd(qp, nc.r/l).sub(p))
	k := float64(g.s * fp)
	dx, dy := float64(d.x*k*hopfAspect), float64(d.y*k)
	tx, ty := float64(t.x*hopfAspect), t.y
	tl := math.Hypot(tx, ty)
	if tl < 1e-9 {
		return math.Hypot(dx, dy)
	}
	return math.Abs(float64(dx*ty)-float64(dy*tx)) / tl
}

// axis draws the south pole's fibre: the straight line through infinity (the torus axis),
// fine and fading as it runs off.
func (v *hopfView) axis(i int) {
	g := &v.g
	L := g.axisLen
	n := int(math.Ceil(2 * L * g.s * 1.1 / 0.5))
	lit, _, _ := v.lit(i)
	for k := 0; k <= n; k++ {
		u := -L + float64(2*L*float64(k)/float64(n))
		x, y, z, _ := g.project(cv3{0, 0, u})
		if y < g.top-4 || y > g.bottom+4 {
			continue
		}
		zn := math.Max(z/(g.reach*g.s), -0.4)
		// It fades as it runs away towards infinity.
		fade := 1 - dnaSmooth(0.35*L, L, math.Abs(u))
		if !dither(roundInt(x), roundInt(y), fade) {
			continue
		}
		v.b.splat(x, y, z, 0.62, zn, cv3{}, int16(i), lit, 1)
	}
}

// angleOf is the parameter of the circle's point nearest p.
func (h hopfCircle) angleOf(p cv3) float64 {
	d := p.sub(h.c)
	return math.Atan2(d.dot(h.e2), d.dot(h.e1))
}

// lit is how lit fibre i is by Enter (0…1), how far round from its start the light has
// spread (0…1, both ways), and where it started.
func (v *hopfView) lit(i int) (lit, spread, from float64) {
	if !v.hasSt {
		return 0, 0, 0
	}
	a := float64(v.story.age)
	fade := 1 - dnaSmooth(hopfEvFade, hopfEvEnd, a)
	switch i {
	case v.story.a:
		return dnaSmooth(hopfEvA-1, hopfEvA+1, a) * fade, clampF((a-hopfEvA+1)/(hopfEvAFull-hopfEvA), 0, 1), v.startA
	case v.story.b:
		return dnaSmooth(hopfEvPierce-1, hopfEvPierce+1, a) * fade, clampF((a-hopfEvPierce+1)/(hopfEvBFull-hopfEvPierce), 0, 1), v.startB
	}
	return 0, 0, 0
}

// enter draws the rest of Enter's moment: the disc fibre a bounds, as a faint film, and the
// spark where fibre b passes through it.
func (v *hopfView) enter(c *dotCanvas) {
	g := &v.g
	age := float64(v.story.age)
	fade := 1 - dnaSmooth(hopfEvFade, hopfEvEnd, age)
	film := v.mats[v.story.b].body
	if vis := dnaSmooth(hopfEvDisc, hopfEvDiscIn, age) * fade; vis > 0 {
		hc := v.circ[v.story.a]
		c.use(matNone)
		rs := float64(hc.r * g.s)
		nr := int(math.Ceil(rs / 1.7))
		for ir := 1; ir < nr; ir++ {
			rho := float64(ir) / float64(nr)
			m := int(math.Ceil(2 * math.Pi * float64(rho*rs) * hopfAspect / 1.7))
			for j := 0; j < m; j++ {
				a := 2 * math.Pi * (float64(j) + float64(0.5*float64(ir%2))) / float64(m)
				p := hc.c.madd(hc.e1, float64(hc.r*rho*math.Cos(a))).madd(hc.e2, float64(hc.r*rho*math.Sin(a)))
				x, y, z, _ := g.project(p)
				px, py := roundInt(x), roundInt(y)
				if px < 0 || py < 0 || px >= c.w || py >= c.h || c.at(px, py) != inkNone {
					continue
				}
				if hash01(ir*7919+j, 4691) < float64(0.3*vis) && float32(z) > v.b.z[py*c.w+px]-float32(3*g.rt) {
					c.set(px, py, inkFar)
				}
			}
		}
	}
	// The spark where b threads the disc, then a steady bright point there.
	x, y, _, _ := g.project(v.pierce)
	if f := age - hopfEvPierce; f >= -1 && f < 8 {
		v.glow(c, x, y, 6.5-float64(0.5*f), 1-float64(f/10), matFlash, film)
		rr := 4 + float64(2.2*(f+1))
		c.use(film)
		for k, n := 0, int(rr*8); k < n; k++ {
			a := 2 * math.Pi * float64(k) / float64(n)
			if hash01(k, 4693) < 1-float64(f/8) {
				c.set(roundInt(x+float64(rr*hopfAspect*math.Cos(a))), roundInt(y+float64(rr*math.Sin(a))), inkLight)
			}
		}
	}
	if age >= hopfEvPierce {
		v.glow(c, x, y, 2.2, fade, matFlash, matFlash)
	}
}

// hidden draws the lit part of fibre i where it runs behind other fibres as a dashed line,
// each dash knocking its cell clear (an x-ray view), so the whole circle reads and the pair
// can be seen to link.
func (v *hopfView) hidden(c *dotCanvas, i int) {
	lit, spread, from := v.lit(i)
	if lit <= 0.05 {
		return
	}
	g := &v.g
	m := v.mats[i].lit
	if i == len(v.bases)-1 {
		return // the axis: no dashes
	}
	hc := v.circ[i]
	n := int(math.Ceil(2 * math.Pi * float64(hc.r*g.s) * 1.15 * hopfAspect / 0.5))
	cleared := map[int]bool{}
	run := 0.0 // dots along the screen path, for the dashes
	px0, py0 := math.NaN(), 0.0
	for k := 0; k < n; k++ {
		a := 2 * math.Pi * float64(k) / float64(n)
		d := math.Abs(wrapModF(a-from+math.Pi, 2*math.Pi) - math.Pi)
		p := hc.c.madd(hc.e1, float64(hc.r*math.Cos(a))).madd(hc.e2, float64(hc.r*math.Sin(a)))
		x, y, z, _ := g.project(p)
		if !math.IsNaN(px0) {
			run += math.Hypot((x-px0)/hopfAspect, y-py0)
		}
		px0, py0 = x, y
		if d > float64(spread*math.Pi) {
			continue
		}
		ix, iy := roundInt(x), roundInt(y)
		if ix < 0 || iy < 0 || ix >= c.w || iy >= c.h || float64(iy) < g.top || float64(iy) > g.bottom {
			continue
		}
		k2 := iy*c.w + ix
		if v.b.fib[k2] == int16(i) || float64(v.b.z[k2]) < z+float64(2*g.rt) {
			continue // in view: drawn lit already
		}
		if wrapModF(run, 5) >= 2.5 || !dither(ix, iy, lit) {
			continue
		}
		cell := (iy/4)*c.w + ix/2
		if !cleared[cell] {
			cleared[cell] = true
			for yy := iy / 4 * 4; yy < iy/4*4+4; yy++ {
				for xx := ix / 2 * 2; xx < ix/2*2+2; xx++ {
					c.clear(xx, yy)
				}
			}
		}
		c.use(m)
		c.set(ix, iy, inkLight)
	}
}

// glow is a soft bead (radius r vertical dots at cx, cy): a bright core and a dithered halo,
// in front of everything.
func (v *hopfView) glow(c *dotCanvas, cx, cy, r, vis float64, core, halo pixelMat) {
	if vis <= 0 || r <= 0 {
		return
	}
	rx := float64(r * hopfAspect)
	for y := int(math.Floor(cy - r)); y <= int(math.Ceil(cy+r)); y++ {
		for x := int(math.Floor(cx - rx)); x <= int(math.Ceil(cx+rx)); x++ {
			dx, dy := (float64(x)-cx)/hopfAspect, float64(y)-cy
			rr := math.Sqrt(float64(dx*dx)+float64(dy*dy)) / r
			switch {
			case rr > 1:
			case rr < 0.45:
				if dither(x, y, vis) {
					c.use(core)
					c.set(x, y, inkLight)
				}
			default:
				f := (1 - rr) / 0.55
				if dither(x, y, float64(vis*0.8*f*f)) {
					c.use(halo)
					c.set(x, y, inkLight)
				}
			}
		}
	}
}

// --- the base sphere -------------------------------------------------------------------------

// inset draws S² small in the corner, seen by the same camera as ℝ³ (a turn of ℝ³ round the
// axis is the same turn of S² round its poles), with every base point in its fibre's colour
// and the rings they ride.
func (v *hopfView) inset(c *dotCanvas) {
	g := &v.g
	r := g.ir
	cx, cy := g.icx, g.icy
	at := func(b cv3) (float64, float64, float64) {
		q := g.rot.apply(b)
		return cx + float64(q.x*r*hopfAspect), cy - float64(q.y*r), q.z
	}
	// Clear a disc for it, so nothing of the structure shows through.
	rx := float64((r + 3) * hopfAspect)
	for y := int(cy - r - 3); y <= int(cy+r+3); y++ {
		for x := int(cx - rx); x <= int(cx+rx); x++ {
			dx, dy := (float64(x)-cx)/hopfAspect, float64(y)-cy
			if float64(dx*dx)+float64(dy*dy) <= (r+3)*(r+3) {
				c.clear(x, y)
			}
		}
	}
	// The limb.
	c.use(matNone)
	n := int(2 * math.Pi * r * 1.3)
	for k := 0; k < n; k++ {
		a := 2 * math.Pi * float64(k) / float64(n)
		c.set(roundInt(cx+float64(r*hopfAspect*math.Cos(a))), roundInt(cy+float64(r*math.Sin(a))), inkFar)
	}
	// The rings the base points ride, leaned with them: the near halves fine and grey, the far
	// halves dotted.
	tilt := hopfTiltRot(v.pose)
	for _, rs := range hopfRingSpecs {
		st, ct := math.Sin(rs.theta), math.Cos(rs.theta)
		m := int(2 * math.Pi * float64(r*st) * 1.5)
		for j := 0; j < m; j++ {
			a := 2 * math.Pi * float64(j) / float64(m)
			x, y, z := at(tilt.apply(cv3{float64(st * math.Cos(a)), float64(st * math.Sin(a)), ct}))
			if z < 0 && j%3 != 0 {
				continue
			}
			c.set(roundInt(x), roundInt(y), inkFar)
		}
	}
	// The base points, back ones first: each a bead in its fibre's colour.
	for pass := 0; pass < 2; pass++ {
		for i, f := range v.bases {
			x, y, z := at(f.base)
			if (z >= 0) != (pass == 1) {
				continue
			}
			m := v.mats[i]
			c.use(m.body)
			ink, rad := uint8(inkNear), 0.9
			if z < 0 {
				ink, rad = inkMid, 0.5
			}
			if lit, _, _ := v.lit(i); lit > 0.3 {
				c.use(m.lit)
				ink, rad = inkLight, 1.4
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -3; dx <= 3; dx++ {
					ex, ey := float64(dx)/hopfAspect, float64(dy)
					if float64(ex*ex)+float64(ey*ey) <= float64(rad*rad)+0.2 {
						c.set(roundInt(x)+dx, roundInt(y)+dy, ink)
					}
				}
			}
		}
	}
}
