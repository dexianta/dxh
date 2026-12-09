package pixel

import (
	"fmt"
	"math"
	"sort"
)

// The orbital scene's physics: hydrogen's eigenstates ψ_nlm = R_nl(r)·Y_lm(θ, φ) in atomic
// units (lengths in Bohr radii a₀), with the real ("cubic") angular functions chemists draw,
// their energies and the lines between them, and the fixed clouds of sample points the scene
// draws them with.
//
// Every number here is computed with explicit float64(a*b) around products that feed a sum,
// and with orbExp rather than math.Exp (whose arm64 assembly fuses), so native and wasm
// builds sample bit-identical clouds.

// orbKind is a real angular function: the s, p, d and f shapes of the textbooks.
type orbKind uint8

const (
	orbS     orbKind = iota // s: a sphere
	orbPz                   // p z: two lobes along the axis
	orbPx                   // p x: the same, across it
	orbDz2                  // d z²: two lobes along the axis and a ring round its waist
	orbDxz                  // d xz: four lobes between the axis and x
	orbDxy                  // d xy: four lobes between x and y
	orbDx2y2                // d x²−y²: four lobes along x and y
	orbFz3                  // f z³: two lobes along the axis and two cones round it
	orbFxyz                 // f xyz: eight lobes, one per octant
	orbKinds
)

var orbKindInfo = [orbKinds]struct {
	l, m  int    // angular momentum and |m| (real orbitals with m ≠ 0 mix +m and −m)
	label string // the suffix after "nl": "", " z", " x²−y²", …
	ymax2 float64
}{
	orbS:     {0, 0, "", 1 / (4 * math.Pi)},
	orbPz:    {1, 0, " z", 3 / (4 * math.Pi)},
	orbPx:    {1, 1, " x", 3 / (4 * math.Pi)},
	orbDz2:   {2, 0, " z²", 5 / (4 * math.Pi)},
	orbDxz:   {2, 1, " xz", 15 / (16 * math.Pi)},
	orbDxy:   {2, 2, " xy", 15 / (16 * math.Pi)},
	orbDx2y2: {2, 2, " x²−y²", 15 / (16 * math.Pi)},
	orbFz3:   {3, 0, " z³", 7 / (4 * math.Pi)},
	orbFxyz:  {3, 2, " xyz", 105 / (108 * math.Pi)},
}

// orbMaxN is the highest shell the scene uses (Enter can lift the electron to n = 5).
const orbMaxN = 5

// orbState is one eigenstate: shell n and angular shape.
type orbState struct {
	n    int
	kind orbKind
}

func (o orbState) l() int { return orbKindInfo[o.kind].l }

// slot indexes the state in fixed-size tables (no maps: iteration order must not matter).
func (o orbState) slot() int { return (o.n-1)*int(orbKinds) + int(o.kind) }

// name is the chemist's label: "1s", "2p z", "3d x²−y²", "4f xyz".
func (o orbState) name() string {
	return fmt.Sprintf("%d%c%s", o.n, "spdf"[o.l()], orbKindInfo[o.kind].label)
}

// quantum is "n=3 l=2 m=0" (or |m| for the real orbitals that mix ±m).
func (o orbState) quantum() string {
	k := orbKindInfo[o.kind]
	if k.m == 0 {
		return fmt.Sprintf("n=%d l=%d m=0", o.n, k.l)
	}
	return fmt.Sprintf("n=%d l=%d |m|=%d", o.n, k.l, k.m)
}

// --- energies and lines --------------------------------------------------------------------

const (
	orbRydbergEV = 13.6057      // hydrogen's ionisation energy scale, eV (E_n = −13.6 eV / n²)
	orbRydbergH  = 1.09677583e7 // R_H, per metre (the reduced-mass Rydberg constant)
	orbPlanckEVs = 4.135667e-15 // h, eV·s
)

// orbEnergy is E_n in eV.
func orbEnergy(n int) float64 { return -orbRydbergEV / float64(n*n) }

// orbGap is |E_a − E_b| in eV.
func orbGap(a, b int) float64 { return math.Abs(orbEnergy(a) - orbEnergy(b)) }

// orbWavelength is the line between shells a and b in nm (vacuum), from the Rydberg formula
// 1/λ = R_H (1/n₁² − 1/n₂²); 0 when a == b.
func orbWavelength(a, b int) float64 {
	lo, hi := min(a, b), max(a, b)
	if lo == hi {
		return 0
	}
	inv := orbRydbergH * (1/float64(lo*lo) - 1/float64(hi*hi))
	return 1e9 / inv
}

// orbBeatFS is the quantum beat's real period h/ΔE in femtoseconds (0 if degenerate).
func orbBeatFS(a, b int) float64 {
	if a == b {
		return 0
	}
	return orbPlanckEVs / orbGap(a, b) * 1e15
}

// orbBeats is how many beats the scene shows over a transition: more for a bigger energy gap,
// but compressed (the real ratio between Lyman α and Paschen α is ~15×, drawn ~2×) so the
// fast ones don't strobe and the slow ones still slosh. Degenerate states don't beat.
func orbBeats(a, b int) float64 {
	if a == b {
		return 0
	}
	return 1 + float64(0.55*math.Sqrt(orbGap(a, b)))
}

// orbLineName is a line's wavelength as the readout shows it: "656 nm", "122 nm UV",
// "1876 nm IR".
func orbLineName(a, b int) string {
	lam := orbWavelength(a, b)
	s := fmt.Sprintf("%.0f nm", lam)
	switch {
	case lam < 380:
		s += " UV"
	case lam > 750:
		s += " IR"
	}
	return s
}

// --- wavefunctions ------------------------------------------------------------------------

// orbExp is e^x (for x up to ~700), bit-identical on every platform: x = k·ln2 + f, e^f by its Taylor
// series (|f| ≤ ln2/2), scaled by 2^k built from the exponent bits.
func orbExp(x float64) float64 {
	if x < -700 {
		return 0
	}
	const ln2Hi, ln2Lo = 6.93147180369123816490e-01, 1.90821492927058770002e-10
	k := math.Floor(x/math.Ln2 + 0.5)
	f := (x - float64(k*ln2Hi)) - float64(k*ln2Lo)
	p := 1.0 / 39916800 // 1/11!
	for _, c := range [...]float64{1.0 / 3628800, 1.0 / 362880, 1.0 / 40320, 1.0 / 5040, 1.0 / 720,
		1.0 / 120, 1.0 / 24, 1.0 / 6, 0.5, 1, 1} {
		p = c + float64(p*f)
	}
	ki := int(k)
	if ki < -1022 {
		return 0
	}
	return p * math.Float64frombits(uint64(ki+1023)<<52)
}

// orbLaguerre is the associated Laguerre polynomial L_k^(α)(x), by its recurrence.
func orbLaguerre(k, alpha int, x float64) float64 {
	a := float64(alpha)
	l0, l1 := 1.0, 1+a-x
	if k == 0 {
		return l0
	}
	for j := 1; j < k; j++ {
		fj := float64(j)
		l0, l1 = l1, (float64((2*fj+1+a-x)*l1)-float64((fj+a)*l0))/(fj+1)
	}
	return l1
}

func orbFactorial(n int) float64 {
	f := 1.0
	for i := 2; i <= n; i++ {
		f *= float64(i)
	}
	return f
}

// orbRadialNorm is R_nl's normalisation, √((2/n)³ (n−l−1)! / (2n (n+l)!)).
func orbRadialNorm(n, l int) float64 {
	q := 2 / float64(n)
	return math.Sqrt(q * q * q * orbFactorial(n-l-1) / (2 * float64(n) * orbFactorial(n+l)))
}

// orbRadial is R_nl(r) = N ρ^l e^(−ρ/2) L_(n−l−1)^(2l+1)(ρ), ρ = 2r/n, normalised so that
// ∫ R² r² dr = 1. It has n−l−1 roots: the radial nodes.
func orbRadial(n, l int, norm, r float64) float64 {
	rho := 2 * r / float64(n)
	p := 1.0
	for i := 0; i < l; i++ {
		p *= rho
	}
	return norm * p * orbExp(-rho/2) * orbLaguerre(n-l-1, 2*l+1, rho)
}

// orbAngular is the real spherical harmonic of the given kind at the unit direction (x, y, z),
// normalised so that ∫ Y² dΩ = 1. Its l nodal surfaces are planes and cones through the
// nucleus: the angular nodes.
func orbAngular(k orbKind, x, y, z float64) float64 {
	const (
		cS   = 0.28209479177387814 // ½√(1/π)
		cP   = 0.4886025119029199  // √(3/4π)
		cDz2 = 0.31539156525252005 // ¼√(5/π)
		cDxz = 1.0925484305920792  // ½√(15/π)
		cDx2 = 0.5462742152960396  // ¼√(15/π)
		cFz3 = 0.3731763325901154  // ¼√(7/π)
		cFxy = 2.890611442640554   // ½√(105/π)
	)
	switch k {
	case orbS:
		return cS
	case orbPz:
		return cP * z
	case orbPx:
		return cP * x
	case orbDz2:
		return cDz2 * (float64(3*z*z) - 1)
	case orbDxz:
		return cDxz * float64(x*z)
	case orbDxy:
		return cDxz * float64(x*y)
	case orbDx2y2:
		return cDx2 * (float64(x*x) - float64(y*y))
	case orbFz3:
		return cFz3 * z * (float64(5*z*z) - 3)
	case orbFxyz:
		return cFxy * float64(x*y) * z
	}
	return 0
}

// orbPsi is ψ at (x, y, z) in Bohr radii.
func orbPsi(o orbState, norm, x, y, z float64) float64 {
	r := math.Sqrt(float64(x*x) + float64(y*y) + float64(z*z))
	if r < 1e-12 { // the nucleus: only s states reach it (R_nl(0) = 0 for l > 0)
		return orbRadial(o.n, o.l(), norm, 0) * orbAngular(o.kind, 0, 0, 1)
	}
	return orbRadial(o.n, o.l(), norm, r) * orbAngular(o.kind, x/r, y/r, z/r)
}

// --- selection rules ------------------------------------------------------------------------

// orbDipole is the angular part of the electric-dipole matrix element ⟨a| r̂_axis |b⟩ for each
// axis (x, y, z), by quadrature on a grid symmetric under every reflection, so the integrals
// that vanish by symmetry come out zero to rounding. A photon can drive a → b only if one of
// them is non-zero — which needs Δl = ±1 (and the right Δm).
func orbDipole(a, b orbKind) (d [3]float64) {
	const nt, np = 24, 48
	for i := 0; i < nt; i++ {
		th := (float64(i) + 0.5) * math.Pi / nt
		st, ct := math.Sin(th), math.Cos(th)
		w := st * (math.Pi / nt) * (2 * math.Pi / np)
		for j := 0; j < np; j++ {
			ph := (float64(j) + 0.5) * 2 * math.Pi / np
			x, y, z := st*math.Cos(ph), st*math.Sin(ph), ct
			f := orbAngular(a, x, y, z) * orbAngular(b, x, y, z) * w
			d[0] += float64(f * x)
			d[1] += float64(f * y)
			d[2] += float64(f * z)
		}
	}
	return d
}

// orbAllowed reports an electric-dipole transition between a and b: Δl = ±1 and a non-zero
// angular matrix element. axis is the dipole's direction (0 x, 1 y, 2 z): the way the charge
// sloshes during the beat, and the axis a photon is never emitted along.
func orbAllowed(a, b orbState) (axis int, ok bool) {
	if dl := a.l() - b.l(); dl != 1 && dl != -1 {
		return 0, false
	}
	d := orbDipole(a.kind, b.kind)
	best := 0.0
	for i, v := range d {
		if math.Abs(v) > best+1e-9 {
			axis, best = i, math.Abs(v)
		}
	}
	return axis, best > 1e-6
}

// --- the clouds ----------------------------------------------------------------------------

// orbPoint is one sample of an orbital's cloud: where (Bohr radii, the orbital's own frame)
// and ψ there.
type orbPoint struct {
	x, y, z, psi float32
}

// orbPool is an orbital's cloud: orbPoolSize points drawn from |ψ|², each a function of its
// own index alone (so one point's rounding can never shift another). A stationary state shows
// those whose threshold is under ½ (thinned by orbVolume); superpositions use the rest too.
type orbPool struct {
	st   orbState
	norm float64
	pts  []orbPoint
	rFit float64   // the radius holding 97% of the probability
	rad  []float64 // R_nl tabulated every rmax/orbCDFSteps, for quick lookups
	dr   float64
	ref  float64 // a typical |ψ|² where the electron is (the median over the cloud)
}

// radial is R_nl(r), interpolated from the table (0 beyond it).
func (p *orbPool) radial(r float64) float64 {
	f := r / p.dr
	i := int(f)
	if i >= len(p.rad)-1 {
		return 0
	}
	t := f - float64(i)
	return p.rad[i] + float64((p.rad[i+1]-p.rad[i])*t)
}

// psi is ψ at (x, y, z), from the table.
func (p *orbPool) psi(x, y, z float64) float64 {
	r := math.Sqrt(float64(x*x) + float64(y*y) + float64(z*z))
	if r < 1e-9 {
		return p.rad[0] * orbAngular(p.st.kind, 0, 0, 1)
	}
	return p.radial(r) * orbAngular(p.st.kind, x/r, y/r, z/r)
}

const (
	orbPoolSize = 18000 // twice the most points ever shown at once
	orbCDFSteps = 2048
)

// orbRMax is how far out a shell's cloud is tabulated (the probability beyond is < 2·10⁻⁷).
func orbRMax(n int) float64 { return float64(4*n*n + 12) }

// orbThreshold is point i's fixed threshold in [0, 1): it decides when the point shows.
func orbThreshold(i int) float64 { return hash01(i, 6101) }

func newOrbPool(o orbState) *orbPool {
	p := &orbPool{st: o, norm: orbRadialNorm(o.n, o.l())}
	l := o.l()
	// The radial distribution r² R², integrated by the trapezoid rule into a table to invert.
	rmax := orbRMax(o.n)
	dr := rmax / orbCDFSteps
	cdf := make([]float64, orbCDFSteps+1)
	p.rad = make([]float64, orbCDFSteps+1)
	p.dr = dr
	p.rad[0] = orbRadial(o.n, l, p.norm, 0)
	prev := 0.0
	for i := 1; i <= orbCDFSteps; i++ {
		r := float64(i) * dr
		R := orbRadial(o.n, l, p.norm, r)
		p.rad[i] = R
		f := float64(r*r) * float64(R*R)
		cdf[i] = cdf[i-1] + float64((prev+f)*0.5*dr)
		prev = f
	}
	total := cdf[orbCDFSteps]
	for i := range cdf {
		cdf[i] /= total
	}
	invert := func(u float64) float64 {
		lo, hi := 0, orbCDFSteps
		for hi-lo > 1 {
			mid := (lo + hi) / 2
			if cdf[mid] <= u {
				lo = mid
			} else {
				hi = mid
			}
		}
		span := cdf[hi] - cdf[lo]
		t := 0.0
		if span > 0 {
			t = (u - cdf[lo]) / span
		}
		return float64(float64(lo)*dr) + float64(t*dr)
	}
	p.rFit = invert(0.97)
	ymax2 := orbKindInfo[o.kind].ymax2 * 1.0001
	salt := uint32(6200 + 17*o.slot())
	p.pts = make([]orbPoint, orbPoolSize)
	for i := range p.pts {
		r := invert(hash01(i, salt))
		// A direction from |Y|², by rejection from the unit ball (no trigonometry, so it's
		// exact everywhere).
		var ux, uy, uz float64
		for a := 0; a < 256; a++ {
			k := i*256 + a
			x := float64(2*hash01(k, salt+1)) - 1
			y := float64(2*hash01(k, salt+2)) - 1
			z := float64(2*hash01(k, salt+3)) - 1
			s2 := float64(x*x) + float64(y*y) + float64(z*z)
			if s2 > 1 || s2 < 1e-4 {
				continue
			}
			s := math.Sqrt(s2)
			x, y, z = x/s, y/s, z/s
			ux, uy, uz = x, y, z
			Y := orbAngular(o.kind, x, y, z)
			if hash01(k, salt+4)*ymax2 < float64(Y*Y) {
				break
			}
		}
		x, y, z := float64(r*ux), float64(r*uy), float64(r*uz)
		p.pts[i] = orbPoint{float32(x), float32(y), float32(z), float32(orbPsi(o, p.norm, x, y, z))}
	}
	d2 := make([]float64, 4001)
	for i := range d2 {
		q := float64(p.pts[i].psi)
		d2[i] = float64(q * q)
	}
	sort.Float64s(d2)
	p.ref = d2[len(d2)/2]
	return p
}

// orbCross holds one orbital's ψ evaluated at another's cloud points (for a superposition of
// the two), cached while the pair is on screen.
type orbCross struct {
	on   bool
	a, b orbState  // a's points, b's ψ
	psi  []float32 // ψ_b at each of a's points
}

// orbClouds is the scene's lazily built clouds and cross-evaluations.
type orbClouds struct {
	pools [orbMaxN * int(orbKinds)]*orbPool
	cross [4]orbCross
	next  int // the cross slot to reuse next
}

func (cl *orbClouds) pool(o orbState) *orbPool {
	k := o.slot()
	if cl.pools[k] == nil {
		cl.pools[k] = newOrbPool(o)
	}
	return cl.pools[k]
}

// crossPsi is ψ_b at each of a's cloud points.
func (cl *orbClouds) crossPsi(a, b orbState) []float32 {
	for i := range cl.cross {
		if c := &cl.cross[i]; c.on && c.a == a && c.b == b {
			return c.psi
		}
	}
	pa, pb := cl.pool(a), cl.pool(b)
	c := &cl.cross[cl.next]
	cl.next = (cl.next + 1) % len(cl.cross)
	if cap(c.psi) < len(pa.pts) {
		c.psi = make([]float32, len(pa.pts))
	}
	c.psi = c.psi[:len(pa.pts)]
	for i, q := range pa.pts {
		c.psi[i] = float32(pb.psi(float64(q.x), float64(q.y), float64(q.z)))
	}
	c.on, c.a, c.b = true, a, b
	return c.psi
}
