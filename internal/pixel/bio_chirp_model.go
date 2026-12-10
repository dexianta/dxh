package pixel

import (
	"math"
	"sync"
)

// The chirp's physics, in geometric units with the binary's total (detector-frame) mass M = 1:
// lengths in GM/c², times in GM/c³ (chirpMs seconds). Everything the picture needs is read off
// one table over physical time t (t = 0 at the waveform's peak), built once: the gravitational-
// wave phase Φ(t) (the orbital phase is Φ/2), its amplitude A(t) and frequency f(t), and the
// screen time u(t) the slow motion has reached by then.

const (
	chirpMsun   = 4.925490947e-6                                 // GM☉/c³, seconds
	chirpM1     = 36.0                                           // M☉, source frame (LIGO, PRL 116, 061102)
	chirpM2     = 29.0                                           // M☉
	chirpMfin   = 62.0                                           // M☉, the remnant
	chirpSpin   = 0.67                                           // the remnant's dimensionless spin
	chirpZ      = 0.09                                           // redshift: what the detectors measure is (1+z) times slower
	chirpKmPerM = 1.476625 * (chirpM1 + chirpM2)                 // GM/c² in km (source frame), for the readout
	chirpMs     = (chirpM1 + chirpM2) * (1 + chirpZ) * chirpMsun // GM/c³ in seconds, as measured
	chirpQ1     = chirpM1 / (chirpM1 + chirpM2)                  // the heavier hole's share of M
	chirpQ2     = chirpM2 / (chirpM1 + chirpM2)
	chirpMf     = chirpMfin / (chirpM1 + chirpM2) // the remnant's mass in M

	chirpF0Hz   = 30.0  // the new binary forms at a gravitational-wave frequency of 30 Hz
	chirpPeakHz = 150.0 // the quadrupole formula is followed to here, the amplitude's peak
	chirpLIGOHz = 35.0  // where LIGO first heard GW150914
	chirpOpenHz = 36.0  // a fresh clock opens here, two orbits in
	chirpTabDt  = 0.5   // table step (M)
	chirpFadeM  = 80.0  // the new binary fades in over this long (M)

	// The slow motion: screen seconds per M of physical time. It starts at chirpS0 times slower
	// than life at 30 Hz and slows a little with the frequency (∝ f^q), then much more round the merger
	// (chirpSRD), and speeds up again once the ringdown has left, so the last ripples clear.
	chirpS0     = 150.0
	chirpSq     = 0.15
	chirpSRD    = 480.0
	chirpSTail  = 30.0
	chirpHoldS  = 2.0 // seconds the settled remnant holds before the next binary forms
	chirpEndM   = 90.0
	chirpWave   = 1.0 / 8          // the waves' speed on screen, in c (a liberty: really c)
	chirpDelayM = 6.9e-3 / chirpMs // L1 → H1 arrival delay (6.9 ms) in M
)

// chirpQNM is the remnant's fundamental (ℓ = m = 2, n = 0) quasinormal mode from the fits of
// Berti, Cardoso & Will, PRD 73, 064030 (2006), Table VIII: M_f ω = 1.5251 − 1.1568 (1−χ)^0.1292,
// Q = 0.7 + 1.4187 (1−χ)^−0.4990, τ = Q/(π f). Returns f (cycles per M) and τ (M).
func chirpQNM(mf, chi float64) (f, tau float64) {
	w := 1.5251 - float64(1.1568*math.Pow(1-chi, 0.1292))
	q := 0.7 + float64(1.4187*math.Pow(1-chi, -0.4990))
	f = w / float64(2*math.Pi*mf)
	return f, q / float64(math.Pi*f)
}

// chirpKerrShadow is the radius (in units of the hole's mass) of a Kerr hole's shadow seen
// from along its spin axis: the photons that reach a polar observer have no angular momentum
// about the axis (ξ = 0), so their spherical orbit has r³ − 3r² + a²r + a² = 0, and the shadow
// is the circle α² + β² = η + a², η = r³(4a² − r(r−3)²)/(a²(r−1)²). 3√3 at a = 0.
func chirpKerrShadow(a float64) float64 {
	if a < 1e-6 {
		return bhBc
	}
	a2 := a * a
	lo, hi := 1.0, 3.0
	for i := 0; i < 80; i++ {
		r := (lo + hi) / 2
		v := float64(float64(r*r)*(r-3)) + float64(a2*r) + a2
		if v < 0 {
			lo = r
		} else {
			hi = r
		}
	}
	r := (lo + hi) / 2
	eta := float64(r*r*r) * (float64(4*a2) - float64(r*float64((r-3)*(r-3)))) / float64(a2*float64((r-1)*(r-1)))
	return math.Sqrt(eta + a2)
}

// chirpChirpMass is the chirp mass ℳ = (m₁m₂)^{3/5}/(m₁+m₂)^{1/5}, in units of m₁ + m₂ when
// given the shares q1, q2.
func chirpChirpMass(q1, q2 float64) float64 { return math.Pow(q1*q2, 0.6) }

// chirpTauOf is the quadrupole formula's time to coalescence at gravitational-wave frequency
// f (per M): τ = (5/256) ℳ^{−5/3} (π f)^{−8/3}.
func chirpTauOf(f, mc float64) float64 {
	return 5.0 / 256 * math.Pow(mc, -5.0/3) * math.Pow(math.Pi*f, -8.0/3)
}

// chirpFreqOf inverts it: f = (1/π) (5/(256 τ))^{3/8} ℳ^{−5/8}.
func chirpFreqOf(tau, mc float64) float64 {
	return math.Pow(5/float64(256*tau), 3.0/8) * math.Pow(mc, -5.0/8) / math.Pi
}

// chirpModel is the whole history of one binary, from forming to settled.
type chirpModel struct {
	mc, fR, tauD, rShadow float64 // chirp mass; the ringdown's frequency and damping time; the remnant's shadow radius (M)
	tc                    float64 // the quadrupole formula's coalescence (the peak is t = 0)
	t0, tLast             float64 // the binary forms; the loop ends (and the next binary forms)
	n                     int
	phase, amp, freq, u   []float64
	aPeak, tPeak          float64 // the amplitude's maximum and when
	uLoop                 float64 // screen seconds round the loop
	uOpen                 float64 // where a fresh clock opens (mid-inspiral)
	lensX, lensB          []float64
	defl                  []float64 // a ray's full bending (radians) past one hole, by row (see buildBend)
	bendU                 []float64 // the same by b_c/b, evenly (read without a logarithm)
}

var (
	chirpOnce  sync.Once
	chirpTable *chirpModel
)

func chirpGet() *chirpModel {
	chirpOnce.Do(func() { chirpTable = chirpBuild() })
	return chirpTable
}

// chirpNewtonian is the quadrupole inspiral's frequency and amplitude at τ before coalescence
// (0, 0 once it is past: the merger has taken over).
func chirpNewtonian(tau, mc float64) (f, a float64) {
	if tau <= 0 {
		return 0, 0
	}
	f = chirpFreqOf(tau, mc)
	// h ∝ ℳ^{5/3} f^{2/3} / r: up to the distance, 4ℳ(πℳf)^{2/3}.
	return f, float64(4*mc) * math.Pow(float64(math.Pi*mc)*f, 2.0/3)
}

func chirpBuild() *chirpModel {
	m := &chirpModel{mc: chirpChirpMass(chirpQ1, chirpQ2)}
	m.fR, m.tauD = chirpQNM(chirpMf, chirpSpin)
	m.rShadow = float64(chirpKerrShadow(chirpSpin) * chirpMf)
	m.tc = chirpTauOf(chirpPeakHz*chirpMs, m.mc)
	f0 := chirpF0Hz * chirpMs
	m.t0 = m.tc - chirpTauOf(f0, m.mc)
	_, a0 := chirpNewtonian(m.tc, m.mc) // the amplitude at the peak, where the ringdown takes over
	sigma := func(t, f float64) float64 {
		s := chirpS0 * math.Pow(f/f0, chirpSq)
		b := smoothstep(-80, -4, t)
		s = float64(s*(1-b)) + float64(chirpSRD*b)
		e := smoothstep(45, chirpEndM, t)
		s = float64(s*(1-e)) + float64(chirpSTail*e)
		return s * chirpMs
	}
	// The table runs on past the end of the ripples for the hold.
	tEnd := chirpEndM + chirpHoldS/(chirpSTail*chirpMs)
	m.n = int(math.Ceil((tEnd-m.t0)/chirpTabDt)) + 1
	m.tLast = m.t0 + float64(float64(m.n-1)*chirpTabDt)
	m.phase = make([]float64, m.n)
	m.amp = make([]float64, m.n)
	m.freq = make([]float64, m.n)
	m.u = make([]float64, m.n)
	var prevF, prevS float64
	for i := 0; i < m.n; i++ {
		t := m.t0 + float64(float64(i)*chirpTabDt)
		fN, aN := chirpNewtonian(m.tc-t, m.mc)
		// The frequency: the quadrupole chirp, rolling smoothly over into the ringdown's.
		inv := 1 / (m.fR * m.fR * m.fR * m.fR)
		if fN > 0 {
			inv += 1 / (fN * fN * fN * fN)
		}
		f := math.Pow(inv, -0.25)
		// The amplitude: the chirp's, rolling over into the ringdown's exponential decay.
		aR := a0 * math.Exp(-t/m.tauD)
		aR2, aN2 := aR*aR, aN*aN
		ia := 1 / (aR2 * aR2 * aR2)
		if aN > 0 {
			ia += 1 / (aN2 * aN2 * aN2)
		}
		a := math.Pow(ia, -1.0/6)
		a *= smoothstep(m.t0, m.t0+chirpFadeM, t)
		s := sigma(t, f)
		if i > 0 {
			m.phase[i] = m.phase[i-1] + float64(math.Pi*float64((prevF+f)*chirpTabDt))
			m.u[i] = m.u[i-1] + float64(0.5*float64((prevS+s)*chirpTabDt))
		}
		m.freq[i], m.amp[i] = f, a
		if a > m.aPeak {
			m.aPeak, m.tPeak = a, t
		}
		prevF, prevS = f, s
	}
	m.uLoop = m.u[m.n-1]
	m.uOpen = m.uAt(m.tc - chirpTauOf(chirpOpenHz*chirpMs, m.mc)) // a fresh clock opens mid-inspiral
	m.buildLens()
	m.buildBend()
	return m
}

// index finds t in the table: the sample below and the fraction to the next.
func (m *chirpModel) index(t float64) (int, float64) {
	x := (t - m.t0) / chirpTabDt
	if x <= 0 {
		return 0, 0
	}
	if x >= float64(m.n-1) {
		return m.n - 2, 1
	}
	i := int(x)
	return i, x - float64(i)
}

// at is the waveform at physical time t: GW phase, amplitude and frequency. Times before the
// binary formed are the previous loop's settled tail (the loop is seamless).
func (m *chirpModel) at(t float64) (phase, amp, freq float64) {
	if t < m.t0 {
		// (no further back than the remnant's settling: the strip's window reaches back past
		// the whole of the last loop)
		t = math.Max(t+m.tLast-m.t0, chirpEndM)
	}
	i, f := m.index(t)
	return lerpF(m.phase[i], m.phase[i+1], f), lerpF(m.amp[i], m.amp[i+1], f), lerpF(m.freq[i], m.freq[i+1], f)
}

// uAt is the screen time (seconds into the loop) at physical time t.
func (m *chirpModel) uAt(t float64) float64 {
	i, f := m.index(t)
	return lerpF(m.u[i], m.u[i+1], f)
}

// tAt is the physical time at screen time u (0 ≤ u < uLoop).
func (m *chirpModel) tAt(u float64) float64 {
	lo, hi := 0, m.n-1
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if m.u[mid] <= u {
			lo = mid
		} else {
			hi = mid
		}
	}
	d := m.u[hi] - m.u[lo]
	f := 0.0
	if d > 0 {
		f = clampF((u-m.u[lo])/d, 0, 1)
	}
	return m.t0 + float64((float64(lo)+f)*chirpTabDt)
}

// sepAt is the holes' separation at t (Kepler's a = (M/Ω²)^{1/3}, Ω = π f), from the
// quadrupole chirp; it reaches 0 at the formula's coalescence.
func (m *chirpModel) sepAt(t float64) float64 {
	fN, _ := chirpNewtonian(m.tc-t, m.mc)
	if fN <= 0 {
		return 0
	}
	return math.Pow(math.Pi*fN, -2.0/3)
}

// --- lensing ---------------------------------------------------------------------------

// buildLens tabulates how one Schwarzschild hole (unit mass) shows the plane it sits in, seen
// face-on: the ray reaching the screen at impact parameter b first crosses the plane a quarter
// turn round, at r = 1/u(b, π/2) from the hole (d²u/dφ² = 3u² − u, integrated by RK4). Points
// of the plane at r are seen at b(r) > r: pushed out from the hole, crowding onto its shadow.
func (m *chirpModel) buildLens() {
	const n = 220
	m.lensX = make([]float64, 0, n)
	m.lensB = make([]float64, 0, n)
	for k := 0; k < n; k++ {
		b := bhBc + float64(1e-4*math.Exp(float64(k)*0.062))
		if b > 90 {
			break
		}
		r := chirpPlaneHit(b)
		if r <= 0 {
			continue
		}
		if len(m.lensX) > 0 && r <= m.lensX[len(m.lensX)-1] {
			continue // keep it monotonic
		}
		m.lensX = append(m.lensX, r)
		m.lensB = append(m.lensB, b)
	}
}

// chirpPlaneHit is where the ray of impact parameter b (unit mass) first crosses the plane
// through the hole perpendicular to the line of sight: r at φ = π/2 (≤ 0 if it fell in).
func chirpPlaneHit(b float64) float64 {
	const steps = 400
	h := math.Pi / 2 / steps
	u, w := 0.0, 1/b
	for s := 0; s < steps; s++ {
		u, w = bhRK4(u, w, h)
		if u >= 0.5 {
			return 0
		}
	}
	return 1 / u
}

// lensImage is where a point of the plane r (unit mass) from a hole is seen: impact b. ok is
// false for points too close to the hole to be seen directly (only in the photon ring).
func (m *chirpModel) lensImage(r float64) (float64, bool) {
	xs := m.lensX
	if r < xs[0] {
		return 0, false
	}
	last := len(xs) - 1
	if r >= xs[last] {
		// Weak field: u ≈ 1/b + 1/b² a quarter turn round, so r = b²/(b+1).
		return (r + math.Sqrt(float64(r*r)+float64(4*r))) / 2, true
	}
	lo, hi := 0, last
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if xs[mid] <= r {
			lo = mid
		} else {
			hi = mid
		}
	}
	f := (r - xs[lo]) / (xs[hi] - xs[lo])
	return lerpF(m.lensB[lo], m.lensB[hi], f), true
}

// --- the bending of starlight ------------------------------------------------------------

const (
	chirpBendD0   = 1e-3 // the bending table's rows: b − b_c from here…
	chirpBendStep = 0.08 // …in log steps of this…
	chirpBendRows = 140  // …out to b ≈ 77 (unit mass); the weak-field series takes over there
	chirpBendH    = 0.004
	chirpBendN    = 4096 // the even table's steps in b_c/b
)

// buildBend tabulates how far one Schwarzschild hole (unit mass) bends a ray that passes at
// impact parameter b: the orbit equation d²u/dφ² = 3u² − u integrated (RK4) from far away
// until the ray is far away again, at φ = π + α.
func (m *chirpModel) buildBend() {
	m.defl = make([]float64, chirpBendRows)
	for k := range m.defl {
		b := bhBc + float64(chirpBendD0*math.Exp(float64(k)*chirpBendStep))
		u, w, phi := 0.0, 1/b, 0.0
		for {
			u1, w1 := bhRK4(u, w, chirpBendH)
			if u1 < 0 {
				phi += float64(chirpBendH * u / (u - u1)) // the crossing, linearly
				break
			}
			u, w, phi = u1, w1, phi+chirpBendH
		}
		m.defl[k] = phi - math.Pi
	}
	m.bendU = make([]float64, chirpBendN+1)
	for i := 1; i < chirpBendN; i++ {
		m.bendU[i] = m.bendLog(bhBc * chirpBendN / float64(i))
	}
	m.bendU[chirpBendN] = m.defl[0]
}

// chirpBendFar is the weak-field bending past a unit mass: 4/b + 15π/4b² + 128/3b³.
func chirpBendFar(b float64) float64 {
	ib := 1 / b
	return float64(ib * (4 + float64(ib*(float64(15*math.Pi/4)+float64(ib*128.0/3)))))
}

// bendLog is how far a ray passing a unit mass at impact parameter b is bent (radians), read
// off the log-spaced table (only while building the even one).
func (m *chirpModel) bendLog(b float64) float64 {
	d := b - bhBc
	k := math.Log(d/chirpBendD0) / chirpBendStep
	if k <= 0 {
		return m.defl[0]
	}
	if k >= chirpBendRows-1 {
		return chirpBendFar(b)
	}
	i := int(k)
	return lerpF(m.defl[i], m.defl[i+1], k-float64(i))
}

// bend is how far a ray passing a unit mass at impact parameter b is bent (radians); +Inf if
// it falls in. It is read off a table even in b_c/b, filled from the log-spaced one.
func (m *chirpModel) bend(b float64) float64 {
	x := bhBc / b * chirpBendN
	if x >= chirpBendN {
		return math.Inf(1)
	}
	i := int(x)
	return lerpF(m.bendU[i], m.bendU[i+1], x-float64(i))
}
