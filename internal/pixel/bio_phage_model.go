package pixel

import "math"

// The phage scene's model: T4's parts and their true sizes (Å), the prolate head as a
// polyhedron, the sheath ring by ring, the long tail fibres' knees, and the cell envelope.
// Everything is placed in "world" Å: X to the right, Y up from the cell surface under the
// phage, Z towards the viewer. The phage's own frame ("local") has y up its tail axis from
// the bottom of the baseplate, and turns about that axis by psi.

// Sizes, Å (Leiman et al. 2010, Virology J 7:355; Rao et al. 2023, Viruses 15:527).
const (
	t4HeadLen  = 1195.0 // the prolate head, apex to apex along its five-fold axis…
	t4HeadR    = 430.0  // …and its pentagons' circumradius (86 nm across)
	t4HeadCap  = 265.7  // an end cap's height: equilateral faces, 0.618 R
	t4Lattice  = 140.0  // gp23* hexamer spacing
	t4TLaevo   = 0.2426 // the T = 13 laevo lattice's turn from a face's edge: atan(√3/7)
	t4Rings    = 23     // gp18 rings (138 subunits, six per ring)
	t4SheathEx = 925.0  // the extended sheath's length and radius…
	t4SheathRE = 120.0
	t4SheathCo = 420.0 // …and contracted (330 Å across)
	t4SheathRC = 165.0
	t4TwistEx  = 17.2 * math.Pi / 180 // each ring's turn on the one below it, extended…
	t4TwistCo  = 32.9 * math.Pi / 180 // …and contracted
	t4InnerR   = 62.0                 // the sheath's bore (120 Å) round the tube (90 Å)
	t4TubeR    = 45.0
	t4TubeLen  = 985.0 // gp19 tube, from the neck to its tip inside the baseplate
	t4NeckH    = 90.0  // gp15 terminator, gp13/gp14 neck
	t4CollarR  = 150.0 // the collar: 300 Å across, 40 Å thick
	t4Whisker  = 530.0 // fibritin
	t4HexR     = 260.0 // the hexagonal baseplate: a dome 520 Å across, 270 Å tall
	t4HexH     = 270.0
	t4StarR    = 305.0 // the star: 610 Å across, 120 Å thick
	t4StarH    = 120.0
	t4LTF1     = 700.0 // the long tail fibre's proximal half (gp34)…
	t4LTF2     = 740.0 // …and distal half (gp35 knee, gp36, gp37 tip)
	t4STF      = 340.0 // gp12 short tail fibre (stylised length)
	t4CellR    = 12000 // the surface's curve: E. coli (r ~0.5 µm) cut obliquely along its length
	t4OMHeads  = 20.0  // the outer membrane: LPS lipid A heads…
	t4OMIn     = 55.0  // …phospholipid heads…
	t4OMBot    = 75.0  // …its inner face
	t4PG0      = 100.0 // peptidoglycan
	t4PG1      = 140.0
	t4IMTop    = 285.0 // the inner (cytoplasmic) membrane
	t4IMBot    = 360.0
	t4LPS      = 55.0 // the LPS core's fringe above the surface (E. coli B is rough)
)

// Layout, Å above the surface under the phage.
const (
	t4Hover   = 420.0  // the baseplate at rest, hovering on its fibres
	t4WalkLow = 340.0  // walking, it rides lower
	t4Landed  = 200.0  // after the switch, the long fibres' levers have pulled it down
	t4TipRho  = 1150.0 // fibre tips' reach from the axis, at rest…
	t4TipLand = 1200.0 // …and bound
	t4Top     = 2840.0 // the highest the head reaches (hover + bob)
	t4Bottom  = -680.0 // the lowest the scene shows (the cytoplasm)
	t4Reach   = 1300.0 // half the width the scene needs
	t4Tilt    = 0.12   // we look down on the phage this much (radians)
)

// t4Vec is a point or direction in Å. Products are rounded on their own (float64(…)) so
// native and wasm builds, with and without fused multiply-add, agree to the bit.
type t4Vec struct{ x, y, z float64 }

func (a t4Vec) add(b t4Vec) t4Vec { return t4Vec{a.x + b.x, a.y + b.y, a.z + b.z} }
func (a t4Vec) sub(b t4Vec) t4Vec { return t4Vec{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a t4Vec) mul(s float64) t4Vec {
	return t4Vec{float64(a.x * s), float64(a.y * s), float64(a.z * s)}
}
func (a t4Vec) dot(b t4Vec) float64 {
	return float64(a.x*b.x) + float64(a.y*b.y) + float64(a.z*b.z)
}
func (a t4Vec) cross(b t4Vec) t4Vec {
	return t4Vec{float64(a.y*b.z) - float64(a.z*b.y), float64(a.z*b.x) - float64(a.x*b.z), float64(a.x*b.y) - float64(a.y*b.x)}
}
func (a t4Vec) norm() float64 { return math.Sqrt(a.dot(a)) }
func (a t4Vec) unit() t4Vec {
	if n := a.norm(); n > 0 {
		return a.mul(1 / n)
	}
	return a
}
func t4Lerp(a, b, t float64) float64 { return a + float64((b-a)*t) }
func (a t4Vec) lerp(b t4Vec, t float64) t4Vec {
	return t4Vec{t4Lerp(a.x, b.x, t), t4Lerp(a.y, b.y, t), t4Lerp(a.z, b.z, t)}
}

// --- the head -------------------------------------------------------------------------

// t4Face is one of the head's 20 triangles (local to the head: y up from the portal vertex).
type t4Face struct {
	v      [3]t4Vec
	n      t4Vec   // outward normal
	e1, e2 t4Vec   // in its plane: along v0→v1 (a 505 Å edge, T = 13's), and n × e1
	pent   [3]bool // the vertex carries a gp24 pentamer (all but the portal)
	nb     [3]int  // the face across edge v[k]→v[k+1]
}

// t4Head is the prolate icosahedron, elongated along a five-fold axis: the portal vertex at
// the bottom (the tail's), a pentagon of vertices above it, a second pentagon turned 36° and
// higher, the top vertex — five equilateral faces in each end cap and ten elongated ones
// round the middle.
var t4Head = t4BuildHead()

func t4BuildHead() [20]t4Face {
	var lo, hi [5]t4Vec
	band := t4HeadLen - 2*t4HeadCap
	for k := 0; k < 5; k++ {
		a := 2 * math.Pi * float64(k) / 5
		b := a + math.Pi/5
		hi[k] = t4Vec{float64(t4HeadR * math.Cos(a)), t4HeadCap + band, float64(t4HeadR * math.Sin(a))}
		lo[k] = t4Vec{float64(t4HeadR * math.Cos(b)), t4HeadCap, float64(t4HeadR * math.Sin(b))}
	}
	bot, top := t4Vec{}, t4Vec{0, t4HeadLen, 0}
	var f [20]t4Face
	i := 0
	add := func(a, b, c t4Vec, pa, pb, pc bool) {
		// Orient outward: the normal must point away from the head's middle.
		n := b.sub(a).cross(c.sub(a)).unit()
		if n.dot(a.sub(t4Vec{0, t4HeadLen / 2, 0})) < 0 {
			n = n.mul(-1)
		}
		// e2 is e1 turned a right angle anticlockwise seen from outside, on every face, so
		// the lattice has one handedness all over the head.
		e1 := b.sub(a).unit()
		e2 := n.cross(e1).unit()
		f[i] = t4Face{v: [3]t4Vec{a, b, c}, n: n, e1: e1, e2: e2, pent: [3]bool{pa, pb, pc}}
		i++
	}
	for k := 0; k < 5; k++ {
		k1 := (k + 1) % 5
		// Each face's v0→v1 is a ring edge, so its lattice runs true along it.
		add(hi[k], hi[k1], top, true, true, true)
		add(lo[k], lo[k1], bot, true, true, false)
		add(hi[k], hi[k1], lo[k], true, true, true)
		add(lo[k], lo[k1], hi[k1], true, true, true)
	}
	// Neighbours across each edge.
	same := func(a, b t4Vec) bool { return a.sub(b).norm() < 1e-6 }
	for i := range f {
		for k := 0; k < 3; k++ {
			a, b := f[i].v[k], f[i].v[(k+1)%3]
			for j := range f {
				if j == i {
					continue
				}
				n := 0
				for _, w := range f[j].v {
					if same(w, a) || same(w, b) {
						n++
					}
				}
				if n == 2 {
					f[i].nb[k] = j
				}
			}
		}
	}
	return f
}

// t4LatticeAt places a point (in a face's plane, relative to v0, along e1 and e2) on the
// gp23* lattice: its offset from the nearest hexamer's centre (Å, along e1 and e2).
func t4LatticeAt(s, t float64) (ds, dt float64) {
	cb, sb := math.Cos(-t4TLaevo), math.Sin(-t4TLaevo)
	x := float64(s*cb) + float64(t*sb)
	y := float64(t*cb) - float64(s*sb)
	const a = t4Lattice
	h := float64(a * math.Sqrt(3) / 2)
	j := math.Floor(y / h)
	i := math.Floor(x/a - j/2)
	best := math.Inf(1)
	var bx, by float64
	for dj := 0.0; dj <= 1; dj++ {
		for di := 0.0; di <= 1; di++ {
			px := float64((i+di)*a) + float64((j+dj)*a/2)
			py := float64((j + dj) * h)
			dx, dy := x-px, y-py
			if d := float64(dx*dx) + float64(dy*dy); d < best {
				best, bx, by = d, dx, dy
			}
		}
	}
	return float64(bx*cb) - float64(by*sb), float64(bx*sb) + float64(by*cb)
}

// --- one phage at one moment ----------------------------------------------------------

// t4Phage is one virion's shape and place.
type t4Phage struct {
	seed     uint32  // variety (variety.go): this virion's fibre fan…
	fan      int     // …which, numbered by the infections before it
	x, yb    float64 // its axis (world X) and its baseplate's bottom (world Y)
	psi      float64 // its turn about its long axis
	cp, sp   float64
	sw       float64    // baseplate: hexagon (0) → star (1)
	sf       float64    // short tail fibres: folded (0) → bound to the surface (1)
	cont     float64    // the contraction wave's progress up the sheath (0..1)
	amp      float64    // how far the contracting rings go (0..1)
	full     float64    // the share of the genome still in the head
	inject   float64    // > 0 while the genome streams down the tail (the flow's phase)
	fuse     float64    // the inner membrane has bulged up to the tube's tip (0..1)
	digest   float64    // the gp5 lysozyme at work on the cell wall (0..1)
	fade     float64    // 1 fully drawn … 0 gone
	ghost    bool       // an emptied ghost, after the infection
	tips     [6]t4Vec   // the long fibres' tips (world)
	bound    [6]float64 // each tip's hold on a receptor (0..1)
	glint    [6]float64 // a binding's flash (0..1)
	ringY    [t4Rings + 1]float64
	ringR    [t4Rings]float64
	ringTw   [t4Rings + 1]float64
	ringC    [t4Rings]float64
	plateH   float64
	sheath0  float64 // the sheath's foot (local y)
	apex     float64 // the head's portal vertex (local y)
	tubeTip  float64 // the tube's tip (local y)
	drill    float64 // how far the contracting sheath has turned the tube, neck and head
	built    bool
	tipReach float64
}

// build lays the tail out ring by ring from the baseplate up: contracted rings are shorter,
// wider and turned further, so the head above comes down and the tube is driven out below.
func (p *t4Phage) build() {
	p.cp, p.sp = math.Cos(p.psi), math.Sin(p.psi)
	p.plateH = t4Lerp(t4HexH, t4StarH, p.sw)
	p.sheath0 = t4Lerp(150, 90, p.sw)
	const wave = 5.0
	p.ringY[0], p.ringTw[0] = p.sheath0, 0
	for k := 0; k < t4Rings; k++ {
		front := clampF((float64(p.cont*(t4Rings+wave))-float64(k))/wave, 0, 1)
		c := dnaSmooth(0, 1, front) * p.amp
		p.ringC[k] = c
		p.ringR[k] = t4Lerp(t4SheathRE, t4SheathRC, c)
		p.ringY[k+1] = p.ringY[k] + t4Lerp(t4SheathEx/t4Rings, t4SheathCo/t4Rings, c)
		p.ringTw[k+1] = p.ringTw[k] + t4Lerp(t4TwistEx, t4TwistCo, c)
	}
	top := p.ringY[t4Rings]
	// The rings turn on each other as they contract, so the top of the sheath — and the
	// tube, neck and head fixed to it — turns almost a full turn: the tube drills through.
	p.drill = p.ringTw[t4Rings] - t4Rings*t4TwistEx
	p.apex = top + t4NeckH
	p.tubeTip = top - t4TubeLen
	p.built = true
}

// upper is the part of the phage above the sheath (and the tube), turned by the drill.
func (p *t4Phage) upper() *t4Phage {
	u := *p
	u.psi += p.drill
	u.cp, u.sp = math.Cos(u.psi), math.Sin(u.psi)
	return &u
}

// world maps a local point to the world.
func (p *t4Phage) world(l t4Vec) t4Vec {
	return t4Vec{p.x + float64(l.x*p.cp) + float64(l.z*p.sp), p.yb + l.y, float64(l.z*p.cp) - float64(l.x*p.sp)}
}

// turn maps a local direction to the world.
func (p *t4Phage) turn(d t4Vec) t4Vec {
	return t4Vec{float64(d.x*p.cp) + float64(d.z*p.sp), d.y, float64(d.z*p.cp) - float64(d.x*p.sp)}
}

// local maps a world point back into the phage's frame.
func (p *t4Phage) local(w t4Vec) t4Vec {
	x, z := w.x-p.x, w.z
	return t4Vec{float64(x*p.cp) - float64(z*p.sp), w.y - p.yb, float64(x*p.sp) + float64(z*p.cp)}
}

// plateR is the baseplate's radius at body angle phi and height h (local): a hexagonal dome
// whose corners carry the long fibres, or a flat six-armed star.
func (p *t4Phage) plateR(phi, h float64) float64 {
	hex, star := t4PlateOutline(phi)
	return p.plateProfile(hex, star, h)
}

// t4PlateOutline is the baseplate's footprint at body angle phi: the hexagon's radius (corners
// at multiples of 60°) and the star's (six arms reaching out at the same angles).
func t4PlateOutline(phi float64) (hex, star float64) {
	f := wrapModF(phi+math.Pi/6, math.Pi/3) - math.Pi/6
	g := 0.5 + float64(0.5*math.Cos(6*phi))
	return t4HexR * math.Cos(math.Pi/6) / math.Cos(f), 185 + float64((t4StarR-185)*math.Pow(g, 2.2))
}

// plateProfile narrows the footprint with height: the hexagon domes up to the sheath, the
// star is a slab rounded at its top.
func (p *t4Phage) plateProfile(hex, star, h float64) float64 {
	hh := clampF(h/p.plateH, 0, 1)
	dome := math.Sqrt(math.Max(0, 1-float64(hh*hh)))
	slab := 1.0
	if hh > 0.55 {
		q := (hh - 0.55) / 0.45
		slab = math.Sqrt(math.Max(0, 1-float64(q*q)))
	}
	return t4Lerp(t4Lerp(t4SheathRE+10, hex, dome), t4Lerp(t4SheathRE+20, star, slab), p.sw)
}

// hip is where long fibre i joins the baseplate (gp9, at a corner), local.
func (p *t4Phage) hip(i int) t4Vec {
	a := float64(i) * math.Pi / 3
	h := float64(0.55 * p.plateH)
	r := float64(0.92 * p.plateR(a, h))
	return t4Vec{float64(r * math.Cos(a)), h, float64(r * math.Sin(a))}
}

// knee solves long fibre i's two halves for its tip: the knee rises up and out of the plane
// through hip and tip, as T4's does.
func (p *t4Phage) knee(i int) (hip, knee, tip t4Vec) {
	hip = p.world(p.hip(i))
	tip = p.tips[i]
	d := tip.sub(hip)
	n := d.norm()
	if n > t4LTF1+t4LTF2-1 {
		n = t4LTF1 + t4LTF2 - 1
		tip = hip.add(d.unit().mul(n))
	}
	u := d.unit()
	up := t4Vec{0, 1, 0}
	w := up.sub(u.mul(up.dot(u))).unit()
	ca := clampF((float64(t4LTF1*t4LTF1)+float64(n*n)-float64(t4LTF2*t4LTF2))/float64(2*t4LTF1*n), -1, 1)
	sa := math.Sqrt(math.Max(0, 1-float64(ca*ca)))
	knee = hip.add(u.mul(float64(t4LTF1 * ca))).add(w.mul(float64(t4LTF1 * sa)))
	return hip, knee, tip
}

// tipRest is where fibre i's tip reaches at rest (world, on the surface).
func (p *t4Phage) tipRest(i int, rho float64) t4Vec {
	a := float64(i) * math.Pi / 3
	// Variety: each virion splays its fibres a little unevenly, up to ±9° and ±6% in reach.
	a += float64(0.16 * varyJitter(p.seed, t4SaltFanA, p.fan*6+i))
	rho = float64(rho * (1 + float64(0.06*varyJitter(p.seed, t4SaltFanR, p.fan*6+i))))
	l := p.turn(t4Vec{float64(rho * math.Cos(a)), 0, float64(rho * math.Sin(a))})
	x := p.x + l.x
	return t4Vec{x, t4Surface(x), l.z}
}

// Variety salts (variety.go).
const (
	t4SaltFanA   = 0x7A6E1 // each fibre's splay…
	t4SaltFanR   = 0x7A6E2 // …and reach
	t4SaltWiggle = 0x7A6E3 // the idle fibres' sway, per showing
	t4SaltPan    = 0x7A6E4 // how far the cell slides on under each new phage
	t4SaltDrop   = 0x7A6E5 // which side the new phage drifts in from
	t4SaltOrder  = 0x7A6E6 // the order the fibres bind in
	t4SaltSpecks = 0x7A6E7 // the specks, per showing
	t4SaltSpin   = 0x7A6E8 // the turn it opens at, per showing
)

// t4Surface is the cell's surface height at X (Å): E. coli's gentle curve.
func t4Surface(x float64) float64 { return -float64(x*x) / (2 * t4CellR) }
