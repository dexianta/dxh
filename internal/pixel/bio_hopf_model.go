package pixel

import "math"

// The hopf scene's mathematics: base points on S², the great circle of S³ over each, and its
// stereographic image in ℝ³ — a round circle whose centre, radius and plane come out in closed
// form — and how the picture moves. Every product that feeds a sum is rounded on its own
// (float64(a*b)) so native builds (fused multiply-adds on arm64) and wasm agree to the bit.

// Points of S³ ⊂ ℂ² are written (x1, y1, x2, y2) with z1 = x1 + i·y1, z2 = x2 + i·y2.
type hopfV4 struct{ x1, y1, x2, y2 float64 }

func (a hopfV4) dot(b hopfV4) float64 {
	return float64(a.x1*b.x1) + float64(a.y1*b.y1) + float64(a.x2*b.x2) + float64(a.y2*b.y2)
}

// hopfMap is the Hopf map S³ → S²: (z1, z2) ↦ (2·z1·z̄2, |z1|² − |z2|²), read as a point
// (Re, Im, height) of ℝ³.
func hopfMap(p hopfV4) cv3 {
	// z1·z̄2 = (x1 + i·y1)(x2 − i·y2)
	re := float64(p.x1*p.x2) + float64(p.y1*p.y2)
	im := float64(p.y1*p.x2) - float64(p.x1*p.y2)
	h := float64(p.x1*p.x1) + float64(p.y1*p.y1) - float64(p.x2*p.x2) - float64(p.y2*p.y2)
	return cv3{2 * re, 2 * im, h}
}

// hopfLift is one point of the fibre over base point b (a unit vector, not the south pole):
// z1 = (1 + b_z)/N, z2 = (b_x − i·b_y)/N with N = √(2(1 + b_z)). The whole fibre is
// e^{iξ}·(z1, z2) for ξ round the circle.
func hopfLift(b cv3) hopfV4 {
	n := math.Sqrt(2 * (1 + b.z))
	return hopfV4{(1 + b.z) / n, 0, b.x / n, -b.y / n}
}

// hopfOnFibre is e^{iξ}·p.
func hopfOnFibre(p hopfV4, xi float64) hopfV4 {
	s, c := math.Sin(xi), math.Cos(xi)
	return hopfV4{
		float64(p.x1*c) - float64(p.y1*s), float64(p.x1*s) + float64(p.y1*c),
		float64(p.x2*c) - float64(p.y2*s), float64(p.x2*s) + float64(p.y2*c),
	}
}

// hopfStereo projects S³ from the point (0, 0, 0, 1) onto ℝ³: (x1, y1, x2)/(1 − y2). The
// fibre through that pole — the one over the south pole of S² — becomes the x2 axis, a
// straight line through infinity.
func hopfStereo(p hopfV4) cv3 {
	k := 1 / (1 - p.y2)
	return cv3{float64(p.x1 * k), float64(p.y1 * k), float64(p.x2 * k)}
}

// hopfCircle is a fibre's stereographic image: centre c, radius r, and an orthonormal pair
// (e1, e2) spanning its plane, so its points are c + r·(cos s·e1 + sin s·e2).
type hopfCircle struct {
	c, e1, e2 cv3
	r         float64
}

func (h hopfCircle) at(s float64) cv3 {
	return h.c.madd(h.e1, float64(h.r*math.Cos(s))).madd(h.e2, float64(h.r*math.Sin(s)))
}

// normal is the unit normal of the circle's plane (e1 × e2).
func (h hopfCircle) normal() cv3 { return h.e1.cross(h.e2) }

// hopfFibreCircle is the circle over base point b. The fibre is the great circle
// u·cos ξ + v·sin ξ with u = (z1, z2) from hopfLift and v = i·u. Its points nearest to and
// furthest from the projection pole are ±w, w the unit direction of the pole's shadow in the
// fibre's plane; by the mirror symmetry through them their images are the ends of a diameter.
// So, with a = |z1| = cos(θ/2) and h = |z2| = sin(θ/2) (θ the base point's angle from the
// north pole): radius 1/a, centre w₁₂₃·h/a² (tan(θ/2) from the origin), and the plane is
// spanned by w₁₂₃ and w′₁₂₃, w′ the direction in the fibre perpendicular to w (it has no
// y2 part).
func hopfFibreCircle(b cv3) hopfCircle {
	u := hopfLift(b)
	v := hopfV4{-u.y1, u.x1, -u.y2, u.x2} // i·u
	h := math.Hypot(u.x2, u.y2)           // |z2|
	a2 := float64(u.x1*u.x1) + float64(u.y1*u.y1)
	a := math.Sqrt(a2)
	var w, wp hopfV4
	if h < 1e-9 { // the north pole's fibre: the unit circle round the axis
		w, wp = u, v
	} else {
		// The pole (0,0,0,1) shadows onto the fibre's plane as u4·u + v4·v (length h).
		w = hopfV4{
			float64(u.y2*u.x1) + float64(v.y2*v.x1), float64(u.y2*u.y1) + float64(v.y2*v.y1),
			float64(u.y2*u.x2) + float64(v.y2*v.x2), float64(u.y2*u.y2) + float64(v.y2*v.y2),
		}
		wp = hopfV4{
			float64(v.y2*u.x1) - float64(u.y2*v.x1), float64(v.y2*u.y1) - float64(u.y2*v.y1),
			float64(v.y2*u.x2) - float64(u.y2*v.x2), float64(v.y2*u.y2) - float64(u.y2*v.y2),
		}
		w = hopfV4{w.x1 / h, w.y1 / h, w.x2 / h, w.y2 / h}
		wp = hopfV4{wp.x1 / h, wp.y1 / h, wp.x2 / h, wp.y2 / h}
	}
	w3 := cv3{w.x1, w.y1, w.x2}
	return hopfCircle{
		c:  w3.mul(h / a2),
		r:  1 / a,
		e1: w3.mul(1 / a),
		e2: cv3{wp.x1, wp.y1, wp.x2}.norm(),
	}
}

// --- the base points -------------------------------------------------------------------------

// The fibres drawn: base points spread evenly over arcs of circles of latitude on S² (polar
// angle from the north pole, how many, the share of the circle and where it starts), plus the
// two poles — the north pole's fibre is the unit circle round the axis, the south pole's the
// axis itself. The inner arc takes the longitudes the outer one leaves out: at every turn round
// the axis a fibre over longitude φ sits at the same angle round its torus's tube, so the
// outer band's gap always looks in on the inner band.
type hopfRingSpec struct {
	theta float64
	n     int
	arc   float64 // the share of the circle the base points spread over (1 = all round)…
	from  float64 // …starting at this longitude (turns)
}

var hopfRingSpecs = []hopfRingSpec{
	{50 * math.Pi / 180, 12, 0.45, 0.55},
	{85 * math.Pi / 180, 22, 0.62, 0},
}

const hopfHues = 6 // colours round the wheel

// hopfFibreCount is how many fibres are drawn.
func hopfFibreCount() int {
	n := 2
	for _, r := range hopfRingSpecs {
		n += r.n
	}
	return n
}

// hopfTiltMax is how far the rings' common axis leans off the pole at most (radians).
const hopfTiltMax = 13 * math.Pi / 180

// hopfPose is how the picture stands at one moment.
type hopfPose struct {
	spin       float64 // the base points' turn round the polar axis (radians, wrapped)
	tilt, tdir float64 // the rings' axis leans tilt off the north pole, towards longitude tdir
	elev       float64 // the camera's height above the equatorial plane (radians)
}

// Paces, per unit of idle drift (0.04 a tick, ~20 a minute) and per unit typed.
const (
	hopfIdleSpin = 0.105 // radians of flow per unit drift: once round in ~3 min at rest
	hopfTypeSpin = 0.006 // radians of flow per unit typed
	hopfTypeSlow = 0.02  // typing's share in the slow breathing
)

// hopfPoseAt: S³ turns. A unitary turn of ℂ² carries fibres to fibres and turns S² to match,
// so the base points flow round their rings and every fibre glides round its torus into the
// next one's place; a second, slower turn leans the rings' axis a little off the pole and
// back, the leaning axis itself wandering round, so the tori breathe into Dupin cyclides and
// back; and the camera bobs gently up and down.
//
// Variety: a showing opens at its own place in each of these turns — the fibres further round,
// the rings leaning more or less and towards another side, the camera higher or lower.
func hopfPoseAt(st ambientState) hopfPose {
	flow := float64(st.drift*hopfIdleSpin) + float64(st.pos*hopfTypeSpin)
	slow := st.drift + float64(st.pos*hopfTypeSlow)
	var ow, od, oe float64
	if st.seed != 0 {
		flow += float64(math.Pi * (st.vary(0x8A02, 0) + 1))
		ow = float64(0.2 * st.vary(0x8A02, 1))
		od = float64(0.5 * (st.vary(0x8A02, 2) + 1))
		oe = float64(0.5 * (st.vary(0x8A02, 3) + 1))
	}
	tw := wrapModF(slow/80+0.25+ow, 1) // the breathing: ~4 min at rest, opening half leaned
	td := wrapModF(slow/140+od, 1)     // the lean's wander: ~7 min
	te := wrapModF(slow/110+oe, 1)     // the camera's bob: ~5½ min
	return hopfPose{
		spin: 2 * math.Pi * wrapModF(flow/(2*math.Pi), 1),
		tilt: float64(hopfTiltMax * (0.5 - float64(0.5*math.Cos(2*math.Pi*tw)))),
		tdir: 2 * math.Pi * td,
		elev: (hopfElev + float64(hopfElevSwing*math.Sin(2*math.Pi*te))) * math.Pi / 180,
	}
}

// hopfFibre is one fibre: its base point, ring (−1 for the poles) and place round the ring.
type hopfFibre struct {
	base  cv3
	ring  int // its ring, or hopfNorth / hopfSouth
	index int // its place round the ring
	hue   int // 0..hopfHues−1: its colour, by longitude
}

const (
	hopfNorth = -1
	hopfSouth = -2
)

// hopfBases lists the base points at a pose: the rings turned by spin, then their axis
// leaned by tilt; the poles stay put (last, north then south).
func hopfBases(p hopfPose) []hopfFibre {
	out := make([]hopfFibre, 0, hopfFibreCount())
	tilt := hopfTiltRot(p)
	for k, r := range hopfRingSpecs {
		st, ct := math.Sin(r.theta), math.Cos(r.theta)
		for j := 0; j < r.n; j++ {
			u := r.from + float64(r.arc*(float64(j)+0.5)/float64(r.n)) // its longitude (turns)
			ph := p.spin + float64(2*math.Pi*u)
			b := cv3{float64(st * math.Cos(ph)), float64(st * math.Sin(ph)), ct}
			hue := wrapMod(int(math.Floor(float64(u*hopfHues)+0.5)), hopfHues)
			out = append(out, hopfFibre{base: tilt.apply(b), ring: k, index: j, hue: hue})
		}
	}
	out = append(out, hopfFibre{base: cv3{0, 0, 1}, ring: hopfNorth}, hopfFibre{base: cv3{0, 0, -1}, ring: hopfSouth})
	return out
}

// hopfTiltRot leans the north pole by tilt towards longitude tdir (a turn about the
// horizontal axis perpendicular to that longitude).
func hopfTiltRot(p hopfPose) cmat3 {
	// Rodrigues about axis k = (−sin tdir, cos tdir, 0).
	kx, ky := -math.Sin(p.tdir), math.Cos(p.tdir)
	s, c := math.Sin(p.tilt), math.Cos(p.tilt)
	t := 1 - c
	return cmat3{
		{float64(t*kx*kx) + c, float64(t * kx * ky), float64(ky * s)},
		{float64(t * kx * ky), float64(t*ky*ky) + c, -float64(kx * s)},
		{-float64(ky * s), float64(kx * s), c},
	}
}

// hopfLinks counts, with sign, how often circle b passes through the flat disc that circle a
// bounds — the linking number of the two (±1 for any two fibres) — and returns where it
// passes through inside the disc (the last such point).
func hopfLinks(a, b hopfCircle) (n int, at cv3) {
	nrm := a.normal()
	// n·(b(s) − a.c) = α cos s + β sin s + γ
	al := float64(b.r * b.e1.dot(nrm))
	be := float64(b.r * b.e2.dot(nrm))
	ga := b.c.sub(a.c).dot(nrm)
	amp := math.Hypot(al, be)
	if amp <= math.Abs(ga) {
		return 0, cv3{}
	}
	phi := math.Atan2(be, al)
	d := math.Acos(-ga / amp)
	for _, s := range [2]float64{phi + d, phi - d} {
		p := b.at(s)
		if p.sub(a.c).length() < a.r {
			// Crossing direction: the sign of the derivative of the plane equation.
			ds := -float64(al*math.Sin(s)) + float64(be*math.Cos(s))
			if ds > 0 {
				n++
			} else {
				n--
			}
			at = p
		}
	}
	return n, at
}

// The camera: its height above the equatorial plane swings hopfElevSwing either side of
// hopfElev (degrees); hopfPersp is its distance in bounding radii.
const (
	hopfElev      = 52.0
	hopfElevSwing = 5.0
	hopfPersp     = 6.0
)

// hopfShellNormal is the outward unit normal at p (ℝ³) of the torus through p — the fibres
// over the circle of S² at p's base point's angle from axis — where the rings' axis is the
// base point ax: the tori are the level sets of f(p) = ax·h(p), which falls outwards.
func hopfShellNormal(p, ax cv3) cv3 {
	const e = 1e-4
	f := func(q cv3) float64 { return hopfMap(hopfUnstereo(q)).dot(ax) }
	g := cv3{
		f(cv3{p.x - e, p.y, p.z}) - f(cv3{p.x + e, p.y, p.z}),
		f(cv3{p.x, p.y - e, p.z}) - f(cv3{p.x, p.y + e, p.z}),
		f(cv3{p.x, p.y, p.z - e}) - f(cv3{p.x, p.y, p.z + e}),
	}
	return g.norm()
}

// hopfUnstereo is stereographic projection's inverse: ℝ³ back onto S³.
func hopfUnstereo(p cv3) hopfV4 {
	q := p.dot(p)
	k := 2 / (q + 1)
	return hopfV4{float64(p.x * k), float64(p.y * k), float64(p.z * k), (q - 1) / (q + 1)}
}
