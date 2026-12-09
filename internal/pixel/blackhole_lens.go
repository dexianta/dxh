package pixel

import (
	"math"
	"sync"
)

// The black hole's optics: light rays in the Schwarzschild metric, traced backwards from the
// observer's screen to the accretion disk (geometric units G = c = M = 1, so lengths are in
// GM/c² and times in GM/c³).
//
// A ray arriving with impact parameter b moves in a plane through the hole. With u = 1/r and φ
// the angle swept in that plane, the orbit obeys
//
//	d²u/dφ² = 3u² − u,   u(0) = 0,  du/dφ(0) = 1/b
//
// (φ = 0 at the observer). Rays with b < b_c = 3√3 fall in — the edge of the shadow — and rays
// just outside it wind round the photon sphere at r = 3 before escaping. The table holds u(φ)
// for a few hundred impact parameters, spaced logarithmically in |b − b_c| on both sides of
// the critical curve (where the images crowd together), at every π/128 of φ up to 3.75π: three
// crossings of the disk plane. It is integrated once (RK4) and shared; every dot of the screen
// then reads its crossings off it by bilinear interpolation.
//
// Products that feed sums are rounded explicitly (float64(a*b)) so that no fused multiply-add
// creeps in: the wasm build must draw the same frames, bit for bit, as native arm64.

const (
	bhBc      = 5.196152422706632 // critical impact parameter 3√3: the shadow's edge
	bhRin     = 6.0               // innermost stable circular orbit
	bhRout    = 28.0              // outer edge of the drawn disk
	bhDPhi    = math.Pi / 128     // table step in φ
	bhCols    = 3*128 + 96        // φ from 0 to 3.75π
	bhSub     = 4                 // RK4 steps per table step
	bhD0      = 1e-5              // smallest |b − b_c| in the table
	bhDH      = 0.055             // log step in |b − b_c|
	bhRowsOut = 290               // b_c + 1e-5 … b_c + 87
	bhRowsIn  = 240               // b_c − 1e-5 … b ≈ 0
	bhSentIn  = 1e3               // b·u after capture (r < 2)
	bhSentOut = -1e3              // b·u after escape
)

// bhTable is b·u(b, φ) on the grid, row-major, plus where each outside ray escapes. Storing
// b·u rather than u keeps rows easy to interpolate between far from the hole, where u ≈ sin φ/b.
type bhTable struct {
	out, in []float32
	esc     []float64 // φ at which an outside row's ray is back at infinity
	bin     []float64 // b of each inside row
}

var (
	bhLensOnce sync.Once
	bhLens     *bhTable
)

func bhTableGet() *bhTable {
	bhLensOnce.Do(func() { bhLens = bhBuildTable() })
	return bhLens
}

// bhRowD is |b − b_c| at table row k.
func bhRowD(k int) float64 { return bhD0 * math.Exp(float64(k)*bhDH) }

func bhBuildTable() *bhTable {
	t := &bhTable{
		out: make([]float32, bhRowsOut*bhCols),
		in:  make([]float32, bhRowsIn*bhCols),
		esc: make([]float64, bhRowsOut),
		bin: make([]float64, bhRowsIn),
	}
	for k := 0; k < bhRowsOut; k++ {
		t.esc[k] = bhTrace(bhBc+bhRowD(k), t.out[k*bhCols:(k+1)*bhCols])
	}
	for k := 0; k < bhRowsIn; k++ {
		b := math.Max(bhBc-bhRowD(k), 0.02)
		t.bin[k] = b
		bhTrace(b, t.in[k*bhCols:(k+1)*bhCols])
	}
	return t
}

// bhAccel is d²u/dφ² = 3u² − u.
func bhAccel(u float64) float64 { return float64(3*float64(u*u)) - u }

// bhRK4 advances (u, du/dφ) by h.
func bhRK4(u, w, h float64) (float64, float64) {
	hh := h / 2
	k1u, k1w := w, bhAccel(u)
	u2, w2 := u+float64(hh*k1u), w+float64(hh*k1w)
	k2u, k2w := w2, bhAccel(u2)
	u3, w3 := u+float64(hh*k2u), w+float64(hh*k2w)
	k3u, k3w := w3, bhAccel(u3)
	u4, w4 := u+float64(h*k3u), w+float64(h*k3w)
	k4u, k4w := w4, bhAccel(u4)
	h6 := h / 6
	su := k1u + float64(2*k2u) + float64(2*k3u) + k4u
	sw := k1w + float64(2*k2w) + float64(2*k3w) + k4w
	return u + float64(h6*su), w + float64(h6*sw)
}

// bhTrace fills row with b·u at φ = j·bhDPhi for one impact parameter and returns the angle
// at which the ray escapes back to infinity (∞ for a ray that falls in). After escape the row
// holds bhSentOut, after capture (r < 2) bhSentIn: neither crosses the disk again.
func bhTrace(b float64, row []float32) float64 {
	u, w := 0.0, 1/b
	h := bhDPhi / bhSub
	esc := math.Inf(1)
	state := 0 // 0 in flight, 1 escaped, 2 captured
	for j := range row {
		if j == 0 {
			row[0] = 0
			continue
		}
		switch state {
		case 1:
			row[j] = bhSentOut
			continue
		case 2:
			row[j] = bhSentIn
			continue
		}
		prev := u
		for s := 0; s < bhSub; s++ {
			u, w = bhRK4(u, w, h)
		}
		switch {
		case u <= 0 && w < 0:
			// Back out to r = ∞ within this step: the sample past it is the ray's linear
			// continuation (just below zero), so interpolation never sees a false crossing.
			esc = float64(float64(j-1)*bhDPhi) + float64(bhDPhi*(prev/(prev-u)))
			row[j] = float32(b * u)
			state = 1
		case u >= 0.5:
			row[j] = bhSentIn
			state = 2
		default:
			row[j] = float32(b * u)
		}
	}
	return esc
}

// bhRowAt finds the fractional row for impact parameter b: outside (b > b_c) or inside.
// ok is false past the table's outer edge (the weak-field formula takes over there).
func bhRowAt(b float64) (k float64, outside, ok bool) {
	d := b - bhBc
	outside = d >= 0
	if !outside {
		d = -d
	}
	if d < bhD0 {
		return 0, outside, true
	}
	k = math.Log(d/bhD0) / bhDH
	limit := float64(bhRowsOut - 1)
	if !outside {
		limit = float64(bhRowsIn - 1)
	}
	if k > limit {
		if outside {
			return limit, true, false
		}
		k = limit
	}
	return k, outside, true
}

// bhU is u (= 1/r) where the ray of impact parameter b has swept the angle φ. Values ≤ 0
// mean it has escaped, ≥ 0.5 that it has fallen in.
func bhU(b, phi float64) float64 {
	if phi <= 0 {
		return 0
	}
	k, outside, ok := bhRowAt(b)
	if !ok {
		// Far from the hole: the first-order orbit u = sin φ / b + (1 − cos φ)²/b².
		s, c := math.Sin(phi), math.Cos(phi)
		if phi > math.Pi+0.5 {
			return bhSentOut
		}
		return s/b + float64((1-c)*(1-c))/float64(b*b)
	}
	t := bhTableGet()
	tab := t.out
	rows := bhRowsOut
	if !outside {
		tab, rows = t.in, bhRowsIn
	}
	jf := phi / bhDPhi
	if jf >= bhCols-1 {
		jf = bhCols - 1.000001
	}
	j := int(jf)
	fj := jf - float64(j)
	k0 := int(k)
	k1 := min(k0+1, rows-1)
	fk := k - float64(k0)
	at := func(r int) float64 {
		a, c := float64(tab[r*bhCols+j]), float64(tab[r*bhCols+j+1])
		return lerpF(a, c, fj)
	}
	return lerpF(at(k0), at(k1), fk) / b
}

// bhEscape is the total angle a ray of impact parameter b > b_c sweeps from the observer
// back out to infinity (π for a straight line; more, the closer it grazes the hole).
func bhEscape(b float64) float64 {
	k, _, ok := bhRowAt(b)
	if !ok {
		return math.Pi + 4/b
	}
	t := bhTableGet()
	k0 := int(k)
	k1 := min(k0+1, bhRowsOut-1)
	a, c := t.esc[k0], t.esc[k1]
	if math.IsInf(a, 1) || math.IsInf(c, 1) {
		return math.Inf(1)
	}
	return lerpF(a, c, k-float64(k0))
}

// bhFlux is the Novikov–Thorne (Page–Thorne 1974) flux radiated by each face of a thin disk
// round a Schwarzschild hole, up to the constant 3Ṁ/8π — Page and Thorne's f(x), x = √r, with
// the spin set to zero:
//
//	F(r) = [√r − √6 + (√3/2)·ln((√r + √3)(√6 − √3) / ((√r − √3)(√6 + √3)))] / ((r − 3)·r^{5/2})
//
// zero at the ISCO (no torque there), peaking at r ≈ 9.55, falling as r⁻³ far out.
func bhFlux(r float64) float64 {
	if r <= bhRin {
		return 0
	}
	const s3, s6 = 1.7320508075688772, 2.449489742783178
	sr := math.Sqrt(r)
	lg := math.Log(float64((sr+s3)*(s6-s3)) / float64((sr-s3)*(s6+s3)))
	br := sr - s6 + float64(s3/2*lg)
	return br / float64((r-3)*float64(float64(r*r)*sr))
}

// bhFluxPeak is F's maximum (at r ≈ 9.55), found once.
var bhFluxPeak = func() float64 {
	best := 0.0
	for r := bhRin; r < 20; r += 0.01 {
		best = math.Max(best, bhFlux(r))
	}
	return best
}()

// bhRedshift is g = ν_observed/ν_emitted for light from gas on a circular Keplerian orbit at
// radius r, reaching the screen at x-offset alpha (in M, along the disk's line of nodes) with
// the disk inclined by incl. The photon's angular momentum about the disk's axis is conserved,
// λ = −α·sin i, so for every image alike
//
//	1 + z = (1 + Ω·α·sin i) / √(1 − 3/r),  Ω = r^{−3/2}
//
// — gravitational redshift and the transverse Doppler effect in the square root, the Doppler
// shift of the gas coming towards us (α < 0, the left) or going away (α > 0) in the bracket.
func bhRedshift(r, alpha, sinI float64) float64 {
	om := 1 / (r * math.Sqrt(r))
	return math.Sqrt(1-3/r) / (1 + float64(float64(om*alpha)*sinI))
}
