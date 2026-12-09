package pixel

import (
	"fmt"
	"math"
)

// The arithmetic behind /pixel primes: where each integer sits on Ulam's square spiral, which
// of them are prime (a sieve — all integer, so native and WebAssembly agree exactly), and the
// diagonal rays the primes crowd onto, each a quadratic polynomial.

// prIndex is the spiral's step at grid point (x, y) (y up): 1 at the origin, 2 to its right,
// then anticlockwise, ring k (the square of half-side k) holding steps (2k−1)²+1 … (2k+1)².
func prIndex(x, y int) int {
	k := max(absInt(x), absInt(y))
	if k == 0 {
		return 1
	}
	b := (2*k - 1) * (2*k - 1)
	switch {
	case x == k && y > -k: // right edge, climbing
		return b + y + k
	case y == k: // top edge, leftwards
		return b + 2*k + (k - x)
	case x == -k: // left edge, descending
		return b + 4*k + (k - y)
	}
	return b + 6*k + (x + k) // bottom edge, rightwards, ending on the odd square (2k+1)²
}

// prCoord is prIndex's inverse: the grid point of step n ≥ 1.
func prCoord(n int) (x, y int) {
	k := prRing(n)
	if k == 0 {
		return 0, 0
	}
	m := n - (2*k-1)*(2*k-1) // 1 … 8k round ring k
	switch {
	case m <= 2*k:
		return k, m - k
	case m <= 4*k:
		return k - (m - 2*k), k
	case m <= 6*k:
		return -k, k - (m - 4*k)
	}
	return m - 6*k - k, -k
}

// prRing is the ring step n lies on: the least k with (2k+1)² ≥ n.
func prRing(n int) int {
	if n <= 1 {
		return 0
	}
	r := prIsqrt(n)
	if r*r < n {
		r++
	}
	return r / 2
}

// prIsqrt is ⌊√n⌋ (math.Sqrt is correctly rounded everywhere; the loops fix the last ulp).
func prIsqrt(n int) int {
	r := int(math.Sqrt(float64(n)))
	for r*r > n {
		r--
	}
	for (r+1)*(r+1) <= n {
		r++
	}
	return r
}

// prSieve is a sieve of Eratosthenes with the prime-counting function alongside.
type prSieve struct {
	composite []bool  // composite[n] for n ≥ 2 (0 and 1 marked too)
	pi        []int32 // pi[n] = π(n), the number of primes ≤ n
}

func newPrSieve(limit int) *prSieve {
	limit = max(limit, 16)
	s := &prSieve{composite: make([]bool, limit+1), pi: make([]int32, limit+1)}
	s.composite[0], s.composite[1] = true, true
	for p := 2; p*p <= limit; p++ {
		if !s.composite[p] {
			for q := p * p; q <= limit; q += p {
				s.composite[q] = true
			}
		}
	}
	var c int32
	for n := 0; n <= limit; n++ {
		if !s.composite[n] {
			c++
		}
		s.pi[n] = c
	}
	return s
}

func (s *prSieve) prime(n int) bool { return n >= 2 && n < len(s.composite) && !s.composite[n] }

// count is π(n), clamped to the sieve.
func (s *prSieve) count(n int) int {
	if n < 0 {
		return 0
	}
	return int(s.pi[min(n, len(s.pi)-1)])
}

// A ray is a run of grid points along a diagonal on which the spiral's numbers follow one
// quadratic, v_j = 4j² + b·j + c (j = 0 at its inner end, the second difference 8: each step
// out crosses one more ring on each of two sides). Every diagonal line through the spiral
// splits into two such rays, either side of where it meets the other diagonal family.
//
// Writing m = 2j + a turns each into one of two shapes: n² + n + C when b ≡ 2 (mod 4), and
// n² + C when b ≡ 0 — so the dense diagonals are values of polynomials like Euler's
// n² + n + 41, sampled at every other n.
type prRay struct {
	x0, y0, dx, dy int // inner end and outward step
	n              int // points within the window
	b, c           int // v_j = 4j² + b·j + c
	tier           uint8
	primes         int // primes on it within the window
}

// poly is the ray's reduced polynomial: (true, C) for n² + n + C, (false, C) for n² + C.
func (r *prRay) poly() (linear bool, cc int) {
	if wrapMod(r.b, 4) == 2 {
		a := (r.b - 2) / 4
		return true, r.c - a*a - a
	}
	a := r.b / 4
	return false, r.c - a*a
}

// polyText writes it: "n² + n + 41", "n² − 17".
func (r *prRay) polyText() string {
	lin, cc := r.poly()
	s := "n²"
	if lin {
		s += " + n"
	}
	switch {
	case cc > 0:
		s += fmt.Sprintf(" + %d", cc)
	case cc < 0:
		s += fmt.Sprintf(" − %d", -cc)
	}
	return s
}

// value is the number at step j along the ray.
func (r *prRay) value(j int) int { return 4*j*j + r.b*j + r.c }

// Richness tiers: a ray's primes against what its length would hold of random odd numbers
// of the same size (prime density near v, measured from the sieve itself, so all integer).
const (
	prTierPlain uint8 = iota
	prTierWarm        // ≥ 1.8× the expected primes
	prTierHot         // ≥ 2.1×
)

// prSpiral is the window a scene draws: the square of half-side rf, numbered from start, with
// every point's ray in each diagonal family and every number's primality, twin-ness and tier.
type prSpiral struct {
	rf, start int
	sieve     *prSieve
	rays      []prRay
	rayAt     [2][]int32 // ray index per point, for the (1,1) and (1,−1) families
	flags     []uint8    // per point (row-major from (−rf, −rf))
}

const (
	prfPrime  uint8 = 1 << iota
	prfTwin         // p with p − 2 or p + 2 prime
	prfSquare       // a perfect square: the spiral's corners, never prime
	prfWarm
	prfHot
)

func (sp *prSpiral) at(x, y int) int { return (y+sp.rf)*(2*sp.rf+1) + x + sp.rf }

func (sp *prSpiral) value(x, y int) int { return prIndex(x, y) + sp.start - 1 }

func newPrSpiral(rf, start int) *prSpiral {
	side := 2*rf + 1
	top := side*side + start + 600 // headroom for twins and the density window
	sp := &prSpiral{rf: rf, start: start, sieve: newPrSieve(top), flags: make([]uint8, side*side)}
	for f := range sp.rayAt {
		sp.rayAt[f] = make([]int32, side*side)
	}
	sv := sp.sieve
	for y := -rf; y <= rf; y++ {
		for x := -rf; x <= rf; x++ {
			v := sp.value(x, y)
			var fl uint8
			if sv.prime(v) {
				fl |= prfPrime
				if sv.prime(v-2) || sv.prime(v+2) {
					fl |= prfTwin
				}
			}
			if q := prIsqrt(v); q*q == v {
				fl |= prfSquare
			}
			sp.flags[sp.at(x, y)] = fl
		}
	}
	sp.findRays(0, 1, 1)
	sp.findRays(1, 1, -1)
	return sp
}

// findRays walks every diagonal line of one family across the window and splits it into
// rays wherever the second difference stops being 8.
func (sp *prSpiral) findRays(fam, dx, dy int) {
	rf := sp.rf
	var xs, ys, vs []int
	for d := -2 * rf; d <= 2*rf; d++ {
		xs, ys, vs = xs[:0], ys[:0], vs[:0]
		// The line through (d, 0) along (dx, dy), clipped to the window, in order of x.
		for x := -rf; x <= rf; x++ {
			y := (x - d) * dy * dx
			if y < -rf || y > rf {
				continue
			}
			xs, ys, vs = append(xs, x), append(ys, y), append(vs, sp.value(x, y))
		}
		for i := 0; i < len(xs); {
			end := i + 1
			for end+1 < len(xs) && vs[end+1]-2*vs[end]+vs[end-1] == 8 {
				end++
			}
			end = min(end, len(xs)-1)
			sp.addRun(fam, xs[i:end+1], ys[i:end+1], vs[i:end+1])
			i = end + 1
		}
	}
}

// addRun adds one quadratic run of a diagonal as rays running outward: a run through the
// bottom of its parabola (the line passes the centre) is two rays, out either way.
func (sp *prSpiral) addRun(fam int, xs, ys, vs []int) {
	lo := 0
	for i := range vs {
		if vs[i] < vs[lo] {
			lo = i
		}
	}
	sp.addRay(fam, xs[lo], ys[lo], 1, len(xs)-lo)
	if lo > 0 {
		sp.addRay(fam, xs[lo-1], ys[lo-1], -1, lo)
	}
}

// addRay adds the ray of n points from (x0, y0) along the run (dir +1 with x, −1 against).
func (sp *prSpiral) addRay(fam, x0, y0, dir, n int) {
	r := prRay{n: n, x0: x0, y0: y0, dx: dir}
	r.dy = dir
	if fam == 1 {
		r.dy = -dir
	}
	v0 := sp.value(r.x0, r.y0)
	r.c = v0
	if n > 1 {
		r.b = sp.value(r.x0+r.dx, r.y0+r.dy) - v0 - 4
	}
	sv := sp.sieve
	ew := 0 // expected primes × prDensityW
	for j := 0; j < n; j++ {
		v := sp.value(r.x0+j*r.dx, r.y0+j*r.dy)
		if sv.prime(v) {
			r.primes++
		}
		if v&1 == 1 {
			lo := max(0, v-prDensityW)
			ew += sv.count(lo+2*prDensityW) - sv.count(lo)
		}
	}
	// Shrunk towards the mean (+2 on both sides) so a short ray needs more than luck; even
	// rays hold no primes past 2 and stay plain.
	obs := (r.primes + 2) * prDensityW * 20
	exp := ew + 2*prDensityW
	switch {
	case n < prTierMinLen:
		// A stub clipped by the window's edge: too short to read as a line.
	case ew > 0 && obs >= 42*exp:
		r.tier = prTierHot
	case ew > 0 && obs >= 36*exp:
		r.tier = prTierWarm
	}
	id := int32(len(sp.rays))
	sp.rays = append(sp.rays, r)
	for j := 0; j < n; j++ {
		p := sp.at(r.x0+j*r.dx, r.y0+j*r.dy)
		sp.rayAt[fam][p] = id
		switch r.tier {
		case prTierHot:
			sp.flags[p] |= prfHot
		case prTierWarm:
			sp.flags[p] |= prfWarm
		}
	}
}

// prDensityW is the half-width of the window the local prime density is measured over: the
// expected count is Σ (primes among the 2W numbers round v) / W, i.e. per odd number.
const prDensityW = 300

// prTierMinLen is the fewest points a ray needs to be coloured as a rich diagonal.
const prTierMinLen = 8
