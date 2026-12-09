package pixel

import "math"

// The tiling's arithmetic, exact. Every vertex of a Penrose tiling built from a "sun" by
// deflation lies in Z[ω], ω = e^{iπ/5} (a unit step at 36°): a whole-number combination
// a₀ + a₁ω + a₂ω² + a₃ω³ (ω⁴ = ω³ − ω² + ω − 1, since ω is a root of x⁴ − x³ + x² − x + 1).
// The golden ratio is in there too, φ = ω + ω⁻¹ = ω − ω⁴, and so is 1/φ = φ − 1, so
// deflation — cutting edges at 1/φ of their length — never leaves the integers: tiles share
// their vertices exactly, and the tests can compare tilings vertex for vertex. Only drawing
// turns a vertex into floating point, once, with every product rounded on its own (FMA-safe).

// pz is a point of Z[ω]: a₀ + a₁ω + a₂ω² + a₃ω³.
type pz [4]int64

func (p pz) add(q pz) pz { return pz{p[0] + q[0], p[1] + q[1], p[2] + q[2], p[3] + q[3]} }
func (p pz) sub(q pz) pz { return pz{p[0] - q[0], p[1] - q[1], p[2] - q[2], p[3] - q[3]} }

// mulOmega turns p by 36°: (a₀ + a₁ω + a₂ω² + a₃ω³)·ω with ω⁴ = ω³ − ω² + ω − 1.
func (p pz) mulOmega() pz { return pz{-p[3], p[0] + p[3], p[1] - p[3], p[2] + p[3]} }

// mulPhi scales p by φ = ω − ω⁴ (ω⁴ = −ω⁻¹, so this is ω + ω⁻¹ = 2 cos 36°).
func (p pz) mulPhi() pz {
	w := p.mulOmega()
	w4 := w.mulOmega().mulOmega().mulOmega()
	return w.sub(w4)
}

// divPhi scales p by 1/φ = φ − 1.
func (p pz) divPhi() pz { return p.mulPhi().sub(p) }

// less orders points (any fixed total order: it makes shared edges draw the same way round).
func (p pz) less(q pz) bool {
	for i := range p {
		if p[i] != q[i] {
			return p[i] < q[i]
		}
	}
	return false
}

// The unit steps 1, ω, ω², ω³ in the plane, from square roots alone (IEEE-exact everywhere).
var penBasis = func() (b [4][2]float64) {
	s5 := math.Sqrt(5)
	phi := (1 + s5) / 2
	c36, c72 := phi/2, (phi-1)/2
	s36, s72 := math.Sqrt(10-2*s5)/4, math.Sqrt(10+2*s5)/4
	return [4][2]float64{{1, 0}, {c36, s36}, {c72, s72}, {-c72, s72}}
}()

// float is p in the plane (the tiling's own units).
func (p pz) float() (x, y float64) {
	for i := range p {
		a := float64(p[i])
		x += float64(a * penBasis[i][0])
		y += float64(a * penBasis[i][1])
	}
	return x, y
}

// Half-tiles. Cutting a kite or a dart along its axis of symmetry gives two mirror-image
// Robinson triangles: half a kite is a golden triangle (36°, 72°, 72°), half a dart a golden
// gnomon (36°, 36°, 108°). Every half is stored as (a, b, c):
//
//	kite: a = head (the 72° corner between the long edges), b = side corner, c = tail (144°)
//	dart: a = tip (the 72° corner between the long edges), b = wing (36°), c = the 216° notch
//
// so a–b is a long edge, b–c a short edge, and a–c the axis shared with the mirror half.
type penHalf struct {
	dart    bool
	a, b, c pz
}

// deflate cuts a half-tile into the next generation's (edges 1/φ as long):
//
//	half kite (H, S, T): D on the axis 1 from H, E on the long edge 1 from S →
//	                     kites (S, T, D), (S, E, D) and a half dart (H, D, E)
//	half dart (A, B, C): F on the long edge 1 from A →
//	                     a kite (A, F, C) and a half dart (B, C, F)
//
// (lengths in the old generation's units, short edge 1, long edge φ). This is the one
// labelling of Robinson's triangles under which the halves always pair up again into whole
// kites and darts with no vertex landing on another tile's edge (the tests check it, down
// to the fifth generation). Each new half dart's axis lies along an old edge: its mirror
// half comes from the tile on the other side.
func (h penHalf) deflate(out []penHalf) []penHalf {
	if !h.dart {
		H, S, T := h.a, h.b, h.c
		D := H.add(T.sub(H).divPhi())
		E := S.add(H.sub(S).divPhi())
		return append(out, penHalf{false, S, T, D}, penHalf{false, S, E, D}, penHalf{true, H, D, E})
	}
	A, B, C := h.a, h.b, h.c
	F := A.add(B.sub(A).divPhi())
	return append(out, penHalf{false, A, F, C}, penHalf{true, B, C, F})
}

// penPow is φⁿ (n ≥ 0) as a point of Z[ω].
func penPow(n int) pz {
	p := pz{1, 0, 0, 0}
	for i := 0; i < n; i++ {
		p = p.mulPhi()
	}
	return p
}

// penSun is the sun: five kites with their heads together at the origin, each half's long
// edge reaching radius φ^(n+1) (so its short edges are φⁿ). Tails point along 36°, 108°, …
// (odd multiples of 36°), side corners along 0°, 72°, ….
func penSun(n int) []penHalf {
	var rays [10]pz
	r := penPow(n + 1)
	for k := range rays {
		rays[k] = r
		r = r.mulOmega()
	}
	out := make([]penHalf, 0, 10)
	for i := 0; i < 10; i++ {
		side, tail := rays[i], rays[(i+1)%10]
		if i%2 == 1 {
			side, tail = tail, side
		}
		out = append(out, penHalf{false, pz{}, side, tail})
	}
	return out
}

// penSunDepth is how many generations the generator deflates the sun by to reach level 0
// (short edges 1): a multiple of four, so level 0 sits exactly as the sun does (each pair of
// deflations turns the tiling by 36°, sun → star → sun).
const penSunDepth = 8

// penLevels are the generations of the infinite sun tiling near the origin, culled to what
// keep reports as worth keeping (a box on screen). levels[i] is level lo+i: short edges
// φ^−(lo+i) in the tiling's units.
type penLevels struct {
	lo     int
	levels [][]penHalf
	buf    [2][]penHalf
}

// build deflates the sun down to level hi, keeping levels lo … hi and, at every generation,
// only the halves keep accepts (a half that's dropped has no descendants worth keeping).
func (g *penLevels) build(lo, hi int, keep func(h *penHalf) bool) {
	g.lo = lo
	if cap(g.levels) < hi-lo+1 {
		g.levels = make([][]penHalf, hi-lo+1)
	}
	g.levels = g.levels[:hi-lo+1]
	cur := g.buf[0][:0]
	for _, h := range penSun(penSunDepth) {
		if keep(&h) {
			cur = append(cur, h)
		}
	}
	spare := g.buf[1][:0]
	for lvl := -penSunDepth; lvl <= hi; lvl++ {
		if lvl >= lo {
			i := lvl - lo
			g.levels[i] = append(g.levels[i][:0], cur...)
		}
		if lvl == hi {
			break
		}
		next := spare[:0]
		var kids [3]penHalf
		for _, h := range cur {
			for _, k := range h.deflate(kids[:0]) {
				if keep(&k) {
					next = append(next, k)
				}
			}
		}
		cur, spare = next, cur
	}
	g.buf[0], g.buf[1] = cur, spare
}

// at is level lvl's halves (nil if it wasn't built).
func (g *penLevels) at(lvl int) []penHalf {
	i := lvl - g.lo
	if i < 0 || i >= len(g.levels) {
		return nil
	}
	return g.levels[i]
}
