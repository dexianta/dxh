package pixel

import (
	"math"
	"sync"
)

// The apollonian scene's arithmetic: the gasket's circles in exact whole numbers, and the
// Möbius flow the dive follows. Like the mandelbrot scene's, every float product that meets a
// sum is wrapped in an explicit float64() conversion (Go fuses a*b+c into one multiply-add on
// arm64 but not in WebAssembly, and a conversion forbids the fusion), and the only
// transcendental functions are mbExp and mbSinCos (polynomials, FMA-safe): native and wasm
// builds draw the same dots.

// --- complex numbers, multiplied without fusing ---------------------------------------------

type apZ struct{ x, y float64 }

func apAdd(a, b apZ) apZ { return apZ{a.x + b.x, a.y + b.y} }
func apSub(a, b apZ) apZ { return apZ{a.x - b.x, a.y - b.y} }
func apMul(a, b apZ) apZ {
	return apZ{float64(a.x*b.x) - float64(a.y*b.y), float64(a.x*b.y) + float64(a.y*b.x)}
}
func apScale(a apZ, s float64) apZ { return apZ{float64(a.x * s), float64(a.y * s)} }
func apAbs2(a apZ) float64         { return float64(a.x*a.x) + float64(a.y*a.y) }
func apConj(a apZ) apZ             { return apZ{a.x, -a.y} }
func apDiv(a, b apZ) apZ {
	d := apAbs2(b)
	return apZ{(float64(a.x*b.x) + float64(a.y*b.y)) / d, (float64(a.y*b.x) - float64(a.x*b.y)) / d}
}

// apMob is the Möbius map z ↦ (a·z + b)/(c·z + d).
type apMob struct{ a, b, c, d apZ }

func (m *apMob) at(z apZ) apZ {
	return apDiv(apAdd(apMul(m.a, z), m.b), apAdd(apMul(m.c, z), m.d))
}

// circle maps the circle with centre o and radius r: the image's centre and radius, and
// whether the map's pole lies inside it (then the disc goes to the outside of the image).
// A circle through the pole would map to a line; it comes back with an enormous radius.
func (m *apMob) circle(o apZ, r float64) (apZ, float64, bool) {
	if m.c == (apZ{}) {
		s := apDiv(m.a, m.d)
		return apAdd(apMul(s, o), apDiv(m.b, m.d)), float64(math.Sqrt(apAbs2(s)) * r), false
	}
	// m(z) = a/c − k/(z − z₀), with the pole z₀ = −d/c and k = (ad − bc)/c².
	u := apAdd(o, apDiv(m.d, m.c)) // o − z₀
	h := apAbs2(u) - float64(r*r)
	if math.Abs(h) < 1e-300 {
		h = 1e-300
	}
	k := apDiv(apSub(apMul(m.a, m.d), apMul(m.b, m.c)), apMul(m.c, m.c))
	// z ↦ 1/(z − z₀) sends the circle to the one with centre conj(u)/h and radius r/|h|.
	centre := apSub(apDiv(m.a, m.c), apMul(k, apScale(apConj(u), 1/h)))
	return centre, float64(math.Sqrt(apAbs2(k))*r) / math.Abs(h), h < 0
}

// --- the gasket's circles -----------------------------------------------------------------

// apCircle is an oriented circle in Lagarias–Mallows–Wilks coordinates: its curvature k, k
// times its centre (x, y), and its co-curvature kb = k|centre|² − 1/k (the curvature of its
// image under inversion in the unit circle). Every one of these is a whole number for every
// circle of the (−1, 2, 2, 3) gasket, and they are linear: a circle born in the gap between
// a, b and c, opposite d, is 2(a + b + c) − d in all four at once (Descartes' theorem and its
// complex form). m writes the circle as a combination of the root quadruple's four circles
// (whole numbers too), which is how a circle's curvature deeper in the dive is found.
type apCircle struct {
	k, x, y, kb float64
	m           [4]float64
}

// apRoot is the root quadruple (−1, 2, 2, 3): the unit circle (curvature −1: it encloses the
// rest), two circles of radius ½ at ±½, and one of radius ⅓ at ⅔i.
var apRoot = [4]apCircle{
	{k: -1, x: 0, y: 0, kb: 1, m: [4]float64{1, 0, 0, 0}},
	{k: 2, x: 1, y: 0, kb: 0, m: [4]float64{0, 1, 0, 0}},
	{k: 2, x: -1, y: 0, kb: 0, m: [4]float64{0, 0, 1, 0}},
	{k: 3, x: 0, y: 2, kb: 1, m: [4]float64{0, 0, 0, 1}},
}

// apRootK is the root quadruple's curvatures.
var apRootK = [4]float64{-1, 2, 2, 3}

// apChild is the circle in the gap between a, b and c on the far side from d: the other
// root of Descartes' quadratic, k = 2(a + b + c) − d.
func apChild(a, b, c, d *apCircle) apCircle {
	var e apCircle
	e.k = 2*(a.k+b.k+c.k) - d.k
	e.x = 2*(a.x+b.x+c.x) - d.x
	e.y = 2*(a.y+b.y+c.y) - d.y
	e.kb = 2*(a.kb+b.kb+c.kb) - d.kb
	for i := range e.m {
		e.m[i] = 2*(a.m[i]+b.m[i]+c.m[i]) - d.m[i]
	}
	return e
}

// apDual is the circle through the three points where a, b and c touch, crossing all three
// at right angles; oriented so the gap between them opposite d is its inside. (Inversion in
// it fixes a, b and c and swaps d with the circle in the gap: it is the Apollonian group's
// generator for that gap.)
func apDual(a, b, c, d *apCircle) apCircle {
	return apCircle{
		k:  (a.k + b.k + c.k - d.k) / 2,
		x:  (a.x + b.x + c.x - d.x) / 2,
		y:  (a.y + b.y + c.y - d.y) / 2,
		kb: (a.kb + b.kb + c.kb - d.kb) / 2,
	}
}

func (c *apCircle) centre() apZ             { return apZ{c.x / c.k, c.y / c.k} }
func (c *apCircle) radius() float64         { return 1 / math.Abs(c.k) }
func (c *apCircle) label(q *apQuad) float64 { return q.dot(&c.m) }

// inside reports z inside the oriented circle: k|z|² − 2 Re(conj(k·centre)·z) + kb < 0.
func (c *apCircle) inside(z apZ) bool {
	return float64(c.k*apAbs2(z))-float64(2*(float64(c.x*z.x)+float64(c.y*z.y)))+c.kb < 0
}

// apTouch is where circles a and b touch.
func apTouch(a, b *apCircle) apZ {
	s := a.k + b.k
	return apZ{(a.x + b.x) / s, (a.y + b.y) / s}
}

// --- the dive -----------------------------------------------------------------------------

// apTarget is the symmetry the dive loops on: g = s₄∘s₃∘s₂∘s₁, a product of inversions in
// the four dual circles of the root quadruple (a Coxeter element of the Apollonian group). It
// maps the gasket onto itself and is loxodromic: it pulls everything towards its attracting
// fixed point q (by |λ| ≈ 1/69.76 a time, turning by arg λ ≈ 152.7°) and pushes it away
// from its repelling one p. In w = (z − q)/(z − p) it is exactly w ↦ λw, so its fractional
// powers gᵗ (w ↦ λᵗw) are a smooth flow, and g⁻ᵗ, carried back from w, is a zoom into q that
// turns as it goes and lands, at t = 1, on the very same picture. The dive follows it a full
// loop at a time; the loop's element is g² here (×4,867 and a 54.6° turn a loop: a calmer
// spiral than g's own). Everything is worked out once, by hand-checked Möbius algebra
// (TestApollonianTargetIsASymmetry), so no build needs to.
type apTarget struct {
	word    [4]int        // the dual circles, in the order the inversions are applied
	power   int           // the loop is gᵖᵒʷᵉʳ
	qx, qy  float64       // the attracting fixed point (the dive's centre)
	px, py  float64       // the repelling one
	lnScale float64       // ln|λ| for the loop's element (negative: it shrinks)
	turn    float64       // its rotation (arg λ, on the branch nearest zero)
	s       [4][4]float64 // g on Descartes quadruples: the root's images have curvatures s·(−1, 2, 2, 3)
}

// apCoxeter is the dive's symmetry: dual inversions 3, 1, 0, 2 (opposite the circles of
// curvature 3, 2, −1, 2 in turn), whose attracting point sits in the gap between the root's
// 3-circle, a 2-circle and the 6-circle tucked against them and the outer circle.
var apCoxeter = apTarget{
	word:    [4]int{3, 1, 0, 2},
	power:   2,
	qx:      0.35157758425414276,
	qy:      0.56886448100578313,
	px:      -0.35157758425414282,
	py:      -0.56886448100578313,
	lnScale: 2 * -4.2451002476201412,
	turn:    2*-2.6649577299700606 + 2*math.Pi,
}

func init() { apCoxeter.s = apWordMatrix(apCoxeter.word) }

// apWordMatrix is the word's action on Descartes quadruples: S_{w₁}·S_{w₂}·S_{w₃}·S_{w₄}, where
// S_i replaces the i-th curvature k_i by 2(the other three) − k_i.
func apWordMatrix(w [4]int) [4][4]float64 {
	var m [4][4]float64
	for i := range m {
		m[i][i] = 1
	}
	for _, g := range w {
		var r [4][4]float64
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				// (m·S_g)[i][j] = Σ_l m[i][l]·S_g[l][j]; S_g is the identity but for row g.
				v := m[i][j]
				if j != g {
					v += float64(2 * m[i][g])
				} else {
					v = -m[i][g]
				}
				r[i][j] = v
			}
		}
		m = r
	}
	return m
}

// apFlow is a view of the gasket's plane along the dive: g⁻ᵗ — a zoom by |λ|⁻ᵗ about q,
// turning by −t·arg λ — and then z ↦ s·(z − q) (the frame; s = 1 for the plane itself). It is
// kept as the chain M⁻¹∘(w ↦ μw)∘M with M(z) = (z − q)/(z − p) rather than multiplied out:
// each link has its pole a fixed, healthy distance away, where the single Möbius map would
// have a pole drifting off to infinity as t → 0 and lose the circles in rounding.
type apFlow struct {
	mu, s apZ
}

var (
	apToW   apMob // M: q ↦ 0, p ↦ ∞
	apFromW apMob // M⁻¹
)

func init() {
	q, p := apZ{apCoxeter.qx, apCoxeter.qy}, apZ{apCoxeter.px, apCoxeter.py}
	one := apZ{1, 0}
	apToW = apMob{a: one, b: apZ{-q.x, -q.y}, c: one, d: apZ{-p.x, -p.y}}
	apFromW = apMob{a: apZ{-p.x, -p.y}, b: q, c: apZ{-1, 0}, d: one}
}

// flow is g⁻ᵗ.
func (tg *apTarget) flow(t float64) apFlow {
	r := mbExp(float64(-t * tg.lnScale))
	sn, cs := mbSinCos(float64(-t * tg.turn))
	return apFlow{mu: apZ{float64(r * cs), float64(r * sn)}, s: apZ{1, 0}}
}

// at maps a point.
func (v *apFlow) at(z apZ) apZ {
	w := apMul(v.mu, apToW.at(z))
	z = apFromW.at(w)
	if v.s == (apZ{1, 0}) {
		return z
	}
	return apMul(v.s, apSub(z, apZ{apCoxeter.qx, apCoxeter.qy}))
}

// circle maps the circle with centre o and radius r, as apMob.circle does.
func (v *apFlow) circle(o apZ, r float64) (apZ, float64, bool) {
	o, r, f1 := apToW.circle(o, r)
	o, r = apMul(v.mu, o), float64(math.Sqrt(apAbs2(v.mu))*r)
	o, r, f2 := apFromW.circle(o, r)
	if v.s != (apZ{1, 0}) {
		o, r = apMul(v.s, apSub(o, apZ{apCoxeter.qx, apCoxeter.qy})), float64(math.Sqrt(apAbs2(v.s))*r)
	}
	return o, r, f1 != f2
}

// --- curvatures deeper in the dive --------------------------------------------------------

// apQuad is the curvatures of the root quadruple's images n loops down, (S^{power·n})·(−1, 2,
// 2, 3), stored as v·2^e so they never overflow; while e is 0 every entry is an exact whole
// number. A circle drawn n loops down is the image of the base circle c, and its curvature is
// c.m·v·2^e.
type apQuad struct {
	n int
	v [4]float64
	e int
	t [4]int64 // the same curvatures modulo apTrailMod: their last digits, exact however deep
}

// apTrailMod keeps a curvature's last nine digits.
const apTrailMod = 1_000_000_000

// trail is c.m·q modulo apTrailMod: the curvature's last nine digits, exact at any depth.
func (q *apQuad) trail(m *[4]float64) int64 {
	var s int64
	for i := range m {
		mi := int64(math.Mod(m[i], apTrailMod)) // m is a whole number below 2⁵³: exact
		s = (s + mi*q.t[i]) % apTrailMod
	}
	return (s + apTrailMod) % apTrailMod
}

// dot is c.m·q: the curvature (exact while q.e is 0 and it stays below 2⁵³).
func (q *apQuad) dot(m *[4]float64) float64 {
	s := float64(m[0]*q.v[0]) + float64(m[1]*q.v[1]) + float64(m[2]*q.v[2]) + float64(m[3]*q.v[3])
	if q.e != 0 {
		s = math.Ldexp(s, q.e)
	}
	return s
}

// exact reports whether c.m·q is an exact whole number.
func (q *apQuad) exact(m *[4]float64) bool {
	if q.e != 0 {
		return false
	}
	b := 0.0
	for i := range m {
		b += float64(math.Abs(m[i]) * math.Abs(q.v[i]))
	}
	return b < 1<<53
}

// step carries q one application of S further.
func (q *apQuad) step(s *[4][4]float64) {
	var r [4]float64
	for i := 0; i < 4; i++ {
		r[i] = float64(s[i][0]*q.v[0]) + float64(s[i][1]*q.v[1]) + float64(s[i][2]*q.v[2]) + float64(s[i][3]*q.v[3])
	}
	q.v = r
	var t [4]int64
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			t[i] = (t[i] + int64(s[i][j])*q.t[j]) % apTrailMod
		}
		t[i] = (t[i] + apTrailMod) % apTrailMod
	}
	q.t = t
	big := math.Max(math.Max(math.Abs(r[0]), math.Abs(r[1])), math.Max(math.Abs(r[2]), math.Abs(r[3])))
	if big >= 1<<52 { // beyond exact whole numbers: rescale by a power of two (exactly)
		_, ex := math.Frexp(big)
		sh := ex - 30
		for i := range q.v {
			q.v[i] = math.Ldexp(q.v[i], -sh)
		}
		q.e += sh
	}
}

// apQuadAt returns the quadruple n loops down, stepping on from memo when it can.
func apQuadAt(tg *apTarget, memo *apQuad, n int) apQuad {
	if n < 0 {
		n = 0
	}
	if memo.n > n || (memo.n == 0 && memo.v == [4]float64{}) {
		*memo = apQuad{v: apRootK, t: [4]int64{apTrailMod - 1, 2, 2, 3}}
	}
	for memo.n < n {
		for k := 0; k < tg.power; k++ {
			memo.step(&tg.s)
		}
		memo.n++
	}
	return *memo
}

// --- the walk to the dive's centre ------------------------------------------------------------

// apGap is a curvilinear triangle between three mutually tangent circles a, b, c, opposite d,
// and e, the circle inscribed in it.
type apGap struct {
	a, b, c, d, e apCircle
}

// apWalk is the nest of gaps closing in on q, from the root down: q is in the gasket's
// residual set (on no circle), so every gap on the way down has it in exactly one of its
// three smaller gaps. It is the same at every loop of the dive (g maps the nest onto itself,
// a few gaps deeper), so it is worked out once.
var apWalk = sync.OnceValue(func() []apGap {
	tg := &apCoxeter
	q := apZ{tg.qx, tg.qy}
	r := &apRoot
	var cur apGap
	for i := 0; i < 4; i++ {
		a, b, c, d := apOthers(i)
		dual := apDual(&r[a], &r[b], &r[c], &r[d])
		if dual.inside(q) {
			cur = apGap{a: r[a], b: r[b], c: r[c], d: r[d]}
		}
	}
	var out []apGap
	for {
		cur.e = apChild(&cur.a, &cur.b, &cur.c, &cur.d)
		out = append(out, cur)
		// Down to curvature 10⁷ (three loops of the dive: more than the readout and Enter look
		// for), well before rounding could lose q's side of a dual circle.
		if cur.e.k > 1e7 {
			return out
		}
		g := cur
		next := [3]apGap{
			{a: g.a, b: g.b, c: g.e, d: g.c},
			{a: g.a, b: g.e, c: g.c, d: g.b},
			{a: g.e, b: g.b, c: g.c, d: g.a},
		}
		found := 0
		for _, n := range next {
			dual := apDual(&n.a, &n.b, &n.c, &n.d)
			if dual.inside(q) {
				cur = n
				found++
			}
		}
		if found != 1 {
			panic("apollonian: the walk lost the dive's centre")
		}
	}
})

// apOthers lists the root quadruple's gap opposite circle i: its three circles, then i.
func apOthers(i int) (a, b, c, d int) {
	switch i {
	case 0:
		return 1, 2, 3, 0
	case 1:
		return 0, 2, 3, 1
	case 2:
		return 0, 1, 3, 2
	}
	return 0, 1, 2, 3
}
