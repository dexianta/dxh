package pixel

import (
	"math"
	"sort"
	"sync"
)

// The numbers behind /pixel zeta: ζ(s) by Euler–Maclaurin summation, the Riemann–Siegel theta
// function θ(t) from Stirling's series for log Γ, Hardy's Z(t) = e^{iθ(t)} ζ(½+it), and a
// table of the curve ζ(½+it) for 0 ≤ t ≤ zetaTEnd, built once, with every zero found by
// bisection on Z and put into the table as an exact vertex at the origin.
//
// Every product feeding a sum is rounded explicitly (float64(a*b)) so arm64 can't fuse it
// into an FMA the WebAssembly build doesn't make, and the table's values are snapped to a
// 2⁻³² grid, so a last-bit difference in a math function can't move a dot.

// zetaEMTerms are B₂ₖ/(2k)! for k = 1…7, the Euler–Maclaurin correction coefficients.
var zetaEMTerms = [7]float64{
	1.0 / 12,
	-1.0 / 720,
	1.0 / 30240,
	-1.0 / 1209600,
	1.0 / 47900160,
	-691.0 / 1307674368000,
	1.0 / 74724249600,
}

// zetaEMCut is where Euler–Maclaurin switches from the direct sum to the tail: far enough
// out that |s|/(2πN) stays below ~0.3 and the seven correction terms leave an error far below
// 10⁻⁹ for |t| ≤ 110.
func zetaEMCut(t float64) int { return 12 + int(math.Abs(t)*0.55) }

// zetaEM is ζ(σ + it) by Euler–Maclaurin summation (s ≠ 1):
//
//	ζ(s) = Σ_{n<N} n^{−s} + N^{1−s}/(s−1) + ½N^{−s} + Σ_k B₂ₖ/(2k)! · s(s+1)…(s+2k−2) · N^{−s−2k+1}
func zetaEM(sigma, t float64) (re, im float64) {
	n := zetaEMCut(t)
	// n^{−s} = n^{−σ} (cos(t ln n) − i sin(t ln n)).
	pow := func(k int) (float64, float64) {
		lk := math.Log(float64(k))
		var mag float64
		if sigma == 0.5 {
			mag = 1 / math.Sqrt(float64(k))
		} else {
			mag = math.Exp(-float64(sigma * lk))
		}
		sn, cs := math.Sincos(float64(t * lk))
		return float64(mag * cs), -float64(mag * sn)
	}
	for k := 1; k < n; k++ {
		a, b := pow(k)
		re += a
		im += b
	}
	nr, ni := pow(n) // N^{−s}
	fn := float64(n)
	// N^{1−s}/(s−1) = N·N^{−s}/(σ−1 + it).
	ar, ai := float64(fn*nr), float64(fn*ni)
	dr, di := sigma-1, t
	den := float64(dr*dr) + float64(di*di)
	re += (float64(ar*dr) + float64(ai*di)) / den
	im += (float64(ai*dr) - float64(ar*di)) / den
	re += float64(0.5 * nr)
	im += float64(0.5 * ni)
	// P₁ = s·N^{−s}/N, then P_{k+1} = P_k·(s+2k−1)(s+2k)/N².
	pr := (float64(sigma*nr) - float64(t*ni)) / fn
	pi := (float64(sigma*ni) + float64(t*nr)) / fn
	n2 := float64(fn * fn)
	for k, c := range zetaEMTerms {
		re += float64(c * pr)
		im += float64(c * pi)
		// × (s+2k+1)(s+2k+2) / N², with k counted from 0.
		for _, j := range [2]float64{float64(2*k + 1), float64(2*k + 2)} {
			qr, qi := sigma+j, t
			pr, pi = float64(pr*qr)-float64(pi*qi), float64(pr*qi)+float64(pi*qr)
		}
		pr /= n2
		pi /= n2
	}
	return re, im
}

// zetaTheta is the Riemann–Siegel theta function θ(t) = arg Γ(¼ + it/2) − (t/2) ln π, the
// phase that makes Z(t) = e^{iθ(t)} ζ(½+it) real. arg Γ comes from Stirling's series at
// w = z + 10, shifted back down with Γ(z) = Γ(z+10) / (z(z+1)…(z+9)); exact to ~10⁻¹³ for
// every t ≥ 0.
func zetaTheta(t float64) float64 {
	const shift = 10
	x, y := 0.25, t/2
	wr, wi := x+shift, y
	// Im[(w − ½) ln w − w + ½ ln 2π] = (wr − ½)·arg w + wi·ln|w| − wi.
	arg := math.Atan2(wi, wr)
	mod2 := float64(wr*wr) + float64(wi*wi)
	g := float64((wr-0.5)*arg) + float64(wi*0.5*math.Log(mod2)) - wi
	// + Σ B₂ⱼ/(2j(2j−1) w^{2j−1}), j = 1…5: Im of 1/w^m by repeated division.
	ir, ii := wr/mod2, -wi/mod2 // 1/w
	w2r, w2i := float64(ir*ir)-float64(ii*ii), 2*float64(ir*ii)
	pr, pi := ir, ii
	for _, c := range [5]float64{1.0 / 12, -1.0 / 360, 1.0 / 1260, -1.0 / 1680, 1.0 / 1188} {
		g += float64(c * pi)
		pr, pi = float64(pr*w2r)-float64(pi*w2i), float64(pr*w2i)+float64(pi*w2r)
	}
	for k := 0; k < shift; k++ {
		g -= math.Atan2(y, x+float64(k))
	}
	return g - float64(y*math.Log(math.Pi))
}

// zetaZ is Hardy's Z(t) = e^{iθ(t)} ζ(½+it), real for real t, |Z(t)| = |ζ(½+it)|.
func zetaZ(t float64) float64 {
	re, im := zetaEM(0.5, t)
	sn, cs := math.Sincos(zetaTheta(t))
	return float64(cs*re) - float64(sn*im)
}

// --- the table ---------------------------------------------------------------------------

const (
	zetaTEnd  = 101.0 // the table runs 0 ≤ t ≤ zetaTEnd: past the 29th zero (98.83) and a little beyond
	zetaDT    = 0.01  // the table's step in t
	zetaSnap  = 1 << 32
	zetaPaceK = 0.9 // pace: the head covers arc length plus zetaPaceK per unit of t
)

// zetaPoint is one vertex of the curve: t, ζ(½+it), Z(t), and the pace clock at t.
type zetaPoint struct {
	t, re, im, z float64
	s            float64 // the pace clock: arc length so far + zetaPaceK·t
}

// zetaCurve is the precomputed curve.
type zetaCurve struct {
	pts                        []zetaPoint
	zeros                      []float64 // the zeros 0 < γ ≤ zetaTEnd, ascending
	zeroAt                     []int     // index of each zero's vertex in pts
	grams                      []zetaGram
	minRe, maxRe, minIm, maxIm float64
	maxZ                       float64
}

// zetaGram is where the curve crosses the real axis away from the origin: there ζ(½+it) is
// real and nonzero, so e^{−iθ(t)} is ±1 and t is a Gram point, θ(t) = nπ.
type zetaGram struct{ t, re, s float64 }

var (
	zetaOnce  sync.Once
	zetaTable *zetaCurve
)

// zetaData is the curve, built on first use.
func zetaData() *zetaCurve {
	zetaOnce.Do(func() { zetaTable = buildZetaCurve() })
	return zetaTable
}

func zetaSnapF(v float64) float64 { return math.Round(v*zetaSnap) / zetaSnap }

func zetaSample(t float64) zetaPoint {
	re, im := zetaEM(0.5, t)
	sn, cs := math.Sincos(zetaTheta(t))
	z := float64(cs*re) - float64(sn*im)
	return zetaPoint{t: t, re: zetaSnapF(re), im: zetaSnapF(im), z: zetaSnapF(z)}
}

// zetaRefine finds the zero of Z between a and b (Z(a), Z(b) of opposite sign) by bisection.
func zetaRefine(a, b, za float64) float64 {
	for i := 0; i < 48 && b-a > 1e-12; i++ {
		m := (a + b) / 2
		zm := zetaZ(m)
		if (zm < 0) == (za < 0) {
			a, za = m, zm
		} else {
			b = m
		}
	}
	return (a + b) / 2
}

func buildZetaCurve() *zetaCurve {
	n := int(math.Round(zetaTEnd/zetaDT)) + 1
	c := &zetaCurve{pts: make([]zetaPoint, 0, n+40)}
	var prev zetaPoint
	for i := 0; i < n; i++ {
		p := zetaSample(float64(i) * zetaDT)
		if i > 0 && (p.z < 0) != (prev.z < 0) && p.z != 0 {
			g := zetaRefine(prev.t, p.t, prev.z)
			c.zeros = append(c.zeros, g)
			c.zeroAt = append(c.zeroAt, len(c.pts))
			c.pts = append(c.pts, zetaPoint{t: g}) // exactly through the origin
		}
		c.pts = append(c.pts, p)
		prev = p
	}
	c.minRe, c.maxRe, c.minIm, c.maxIm = math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for i := range c.pts {
		p := &c.pts[i]
		if i > 0 {
			q := c.pts[i-1]
			dr, di := p.re-q.re, p.im-q.im
			p.s = q.s + math.Sqrt(float64(dr*dr)+float64(di*di)) + float64(zetaPaceK*(p.t-q.t))
			p.s = zetaSnapF(p.s)
		}
		if q := c.pts[max(0, i-1)]; i > 0 && q.t > 0 && (q.im < 0) != (p.im < 0) && (q.re != 0 || q.im != 0) && (p.re != 0 || p.im != 0) {
			f := q.im / (q.im - p.im)
			c.grams = append(c.grams, zetaGram{t: q.t + float64((p.t-q.t)*f), re: q.re + float64((p.re-q.re)*f), s: p.s})
		}
		c.minRe, c.maxRe = math.Min(c.minRe, p.re), math.Max(c.maxRe, p.re)
		c.minIm, c.maxIm = math.Min(c.minIm, p.im), math.Max(c.maxIm, p.im)
		c.maxZ = math.Max(c.maxZ, math.Abs(p.z))
	}
	return c
}

// length is the pace clock's span over the whole table.
func (c *zetaCurve) length() float64 { return c.pts[len(c.pts)-1].s }

// atS is the point the pace clock s has reached: the vertex index i with pts[i].s ≤ s and the
// fraction f of the way to the next, and the interpolated point.
func (c *zetaCurve) atS(s float64) (i int, f float64, p zetaPoint) {
	n := len(c.pts)
	i = sort.Search(n, func(k int) bool { return c.pts[k].s > s }) - 1
	if i < 0 {
		return 0, 0, c.pts[0]
	}
	if i >= n-1 {
		return n - 1, 0, c.pts[n-1]
	}
	a, b := c.pts[i], c.pts[i+1]
	f = (s - a.s) / (b.s - a.s)
	lerp := func(u, v float64) float64 { return u + float64((v-u)*f) }
	return i, f, zetaPoint{t: lerp(a.t, b.t), re: lerp(a.re, b.re), im: lerp(a.im, b.im), z: lerp(a.z, b.z), s: s}
}

// atT is the vertex index at or just before t.
func (c *zetaCurve) atT(t float64) int {
	i := sort.Search(len(c.pts), func(k int) bool { return c.pts[k].t > t }) - 1
	return max(0, min(i, len(c.pts)-1))
}

// zerosBefore counts the zeros with γ ≤ t.
func (c *zetaCurve) zerosBefore(t float64) int {
	return sort.Search(len(c.zeros), func(k int) bool { return c.zeros[k] > t })
}
