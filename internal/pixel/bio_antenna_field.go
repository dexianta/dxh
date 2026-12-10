package pixel

import "math"

// The antenna scene's physics: the exact field of a point (Hertzian) electric dipole on the
// z axis whose moment p(t) is any smooth function of time: here a carrier cos ωt whose
// amplitude follows the typing (slowly, remembered tick by tick), plus the damped bursts
// Enter's spark adds.
//
// With the Hertz vector Π = p(t − r/c)/r ẑ (Gaussian units, outside the source),
// B = (1/c) ∂t ∇×Π and E = ∇×∇×Π. ∇×Π = −sinθ ∂rΠ φ̂ is azimuthal, so E = ∇×(Aφ φ̂) lies in
// the meridian plane and is tangent to the level curves of the flux (stream) function
// Ψ = r sinθ Aφ = −r sin²θ ∂rΠ:
//
//	Ψ(r, θ, t) = sin²θ · [ p(τ)/r + p'(τ)/c ],   τ = t − r/c   (retarded time)
//	E_r = ∂θΨ / (r² sinθ),   E_θ = −∂rΨ / (r sinθ)
//
// (Hertz 1889, Ann. Phys. 36, 1, drew exactly these curves; see also Jackson, Classical
// Electrodynamics, §9.2, and Born & Wolf §2.2.) For p = p0 cos ωt this is
// Ψ = p0 k sin²θ [cos(kr−ωt)/(kr) + sin(kr−ωt)].
//
// Everything here is dimensionless: distance as x = kr (k = 2π/λ), time in carrier periods,
// and Ψ divided by k, so the far-field loops swing between ±sin²θ for a unit carrier.

const (
	antSparkPeak  = 0.3  // a spark's burst peaks this many periods after it fires
	antSparkGain  = 2.6  // …at this many times the carrier's amplitude
	antSparkSlots = 4    // sparks remembered at once
	antSparkLife  = 40.0 // periods after which a spark's packet has left any canvas
	twoPi         = 2 * math.Pi
)

// antEnvelope is a spark's extra amplitude s periods after it fired (s > 0), and its first
// two derivatives: B·q²·e^{2(1−q)}, q = s/s0 — it rises from nothing with zero slope (so
// the field lines never kink where it starts) to B at s0, then rings down.
func antEnvelope(s float64) (e, e1, e2 float64) {
	if s <= 0 {
		return 0, 0, 0
	}
	q := s / antSparkPeak
	x := antSparkGain * math.Exp(2-float64(2*q))
	e = float64(x * float64(q*q))
	e1 = float64(x*float64(2*q*(1-q))) / antSparkPeak
	e2 = float64(x*(2-float64(8*q)+float64(4*float64(q*q)))) / (antSparkPeak * antSparkPeak)
	return e, e1, e2
}

// antGainOf is spark i's strength, as a share of antSparkGain (variety: each Enter's spark is
// a little stronger or weaker): 1 when gains is nil or short.
func antGainOf(gains []float64, i int) float64 {
	if i < len(gains) {
		return gains[i]
	}
	return 1
}

// antAmp is the carrier's amplitude at some moment and its first two derivatives with
// respect to time in periods.
type antAmp struct{ a, a1, a2 float64 }

// antSteady is a steady unit carrier.
var antSteady = antAmp{a: 1}

// antMoment is the dipole moment at a (retarded) time: ph is the carrier's phase in radians,
// drive its amplitude then, ages the sparks' ages then in periods. It returns p and its
// first two derivatives with respect to time in periods.
func antMoment(ph float64, drive antAmp, ages, gains []float64) (p, p1, p2 float64) {
	a, a1, a2 := drive.a, drive.a1, drive.a2
	for i, s := range ages {
		e, e1, e2 := antEnvelope(s)
		if g := antGainOf(gains, i); g != 1 {
			e, e1, e2 = float64(g*e), float64(g*e1), float64(g*e2)
		}
		a, a1, a2 = a+e, a1+e1, a2+e2
	}
	sn, cs := math.Sin(ph), math.Cos(ph)
	p = float64(a * cs)
	p1 = float64(a1*cs) - float64(twoPi*float64(a*sn))
	p2 = float64(a2*cs) - float64(2*twoPi*float64(a1*sn)) - float64(twoPi*twoPi*float64(a*cs))
	return p, p1, p2
}

// antRadial is the field's radial profile at one distance: Ψ = sin²θ·f, and what the
// drawing needs besides.
type antRadial struct {
	f  float64 // the stream function over sin²θ
	fx float64 // ∂f/∂x
	b  float64 // the magnetic field on the equator, times x (→ a unit wave far out)
	a  float64 // the source amplitude that reaches here (1 for the bare carrier)
}

// antRadialAt evaluates the profile at x = kr, for a carrier whose phase is ph radians now,
// whose amplitude was drive when the light now at x left (x/2π periods ago), and sparks of
// the given ages now (periods; ret is scratch for their retarded ages).
func antRadialAt(x, ph float64, drive antAmp, ages, gains, ret []float64) antRadial {
	dt := x / twoPi // the light-travel time out to x, in periods
	ret = ret[:0]
	amp := drive.a
	for i, s := range ages {
		ret = append(ret, s-dt)
		e, _, _ := antEnvelope(s - dt)
		if g := antGainOf(gains, i); g != 1 {
			e = float64(g * e)
		}
		amp += e
	}
	p, p1, p2 := antMoment(ph-x, drive, ret, gains)
	// Ψ/k = sin²θ [p/x + p'/(2π)] with p' per period; B_φ/k² = sinθ [p''/(4π² x) + p'/(2π x²)].
	return antRadial{
		f:  p/x + p1/twoPi,
		fx: -p/float64(x*x) - p1/float64(twoPi*x) - p2/(twoPi*twoPi),
		b:  p2/(twoPi*twoPi) + p1/float64(twoPi*x),
		a:  amp,
	}
}

// antStream is Ψ (over k) at x = kr and polar angle θ from the antenna's axis.
func antStream(x, theta, ph float64, drive antAmp, ages []float64) float64 {
	s := math.Sin(theta)
	return float64(s*s) * antRadialAt(x, ph, drive, ages, nil, make([]float64, 0, len(ages))).f
}

// antNullX is where the equatorial field null nearest the antenna sits (in kr) at carrier
// phase ph, or 0 if there is none inside x < 4: E vanishes on the equator where ∂f/∂x = 0,
// which for the bare carrier is tan(x − ph) = x − 1/x.
func antNullX(ph float64) float64 {
	prev := antRadialAt(0.02, ph, antSteady, nil, nil, nil).fx
	for x := 0.04; x < 4; x += 0.02 {
		cur := antRadialAt(x, ph, antSteady, nil, nil, nil).fx
		if (prev < 0) != (cur < 0) {
			return x
		}
		prev = cur
	}
	return 0
}

// --- the drive: typing turns the transmitter up --------------------------------------------

const (
	antDriveGain = 0.6  // flat out, the carrier's amplitude rises by this much
	antDriveRate = 2.5  // the drive follows the throttle with this natural rate (per period)
	antHistN     = 2048 // ticks of drive history kept: long enough for light to cross any canvas
	antHistGap   = 0.5  // samples further apart than this (periods) are joined flat
)

// antDriveSample is the drive's amplitude a (and its rate of change a1, per period) at clock t.
type antDriveSample struct{ t, a, a1 float64 }

// antDrive remembers the carrier's amplitude over the last antHistN ticks, so the field far
// out can follow what the antenna did when the light left it. It changes over a period or
// so — slowly next to the carrier, so the wave stays a clean carrier, modulated.
type antDrive struct {
	a, v float64 // the filter: amplitude and its change per period
	on   bool
	hist [antHistN]antDriveSample
	head int // the oldest sample
	n    int
}

// step moves the drive towards target (a critically damped follower, run on the scene's own
// clock, so the amplitude and its slope change smoothly) and records it at clock t.
func (d *antDrive) step(target, t float64) {
	if !d.on {
		d.a, d.on = 1, true
	}
	if d.n > 0 {
		last := d.hist[(d.head+d.n-1)%antHistN]
		dt := t - last.t
		if dt <= 0 {
			return // no time has passed on the scene's clock
		}
		if dt > antHistGap {
			dt = antHistGap // after a long gap, just take a step towards it
		}
		w := antDriveRate
		d.v += float64(float64(float64(float64(w*w)*(target-d.a))-float64(2*w*d.v)) * dt)
		d.a += float64(d.v * dt)
	}
	if d.n == antHistN {
		d.head = (d.head + 1) % antHistN
		d.n--
	}
	d.hist[(d.head+d.n)%antHistN] = antDriveSample{t: t, a: d.a, a1: d.v}
	d.n++
}

func (d *antDrive) at(i int) antDriveSample { return d.hist[(d.head+i)%antHistN] }

// amp is the drive's amplitude at clock t (a cubic Hermite through the samples, so its
// slope is continuous), with its first two derivatives.
func (d *antDrive) amp(t float64) antAmp {
	if d.n == 0 {
		return antSteady
	}
	if first := d.at(0); t <= first.t {
		return antAmp{a: first.a}
	}
	last := d.at(d.n - 1)
	if t >= last.t {
		return antAmp{a: last.a, a1: last.a1}
	}
	lo, hi := 0, d.n-1 // at(lo).t ≤ t < at(hi).t
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if d.at(mid).t <= t {
			lo = mid
		} else {
			hi = mid
		}
	}
	s0, s1 := d.at(lo), d.at(hi)
	h := s1.t - s0.t
	m0, m1 := float64(s0.a1*h), float64(s1.a1*h)
	if h > antHistGap {
		m0, m1 = 0, 0
	}
	u := (t - s0.t) / h
	u2 := float64(u * u)
	u3 := float64(u2 * u)
	a := float64(s0.a*(float64(2*u3)-float64(3*u2)+1)) + float64(m0*(u3-float64(2*u2)+u)) +
		float64(s1.a*(float64(3*u2)-float64(2*u3))) + float64(m1*(u3-u2))
	a1 := (float64(s0.a*(float64(6*u2)-float64(6*u))) + float64(m0*(float64(3*u2)-float64(4*u)+1)) +
		float64(s1.a*(float64(6*u)-float64(6*u2))) + float64(m1*(float64(3*u2)-float64(2*u)))) / h
	a2 := (float64(s0.a*(float64(12*u)-6)) + float64(m0*(float64(6*u)-4)) +
		float64(s1.a*(6-float64(12*u))) + float64(m1*(float64(6*u)-2))) / float64(h*h)
	return antAmp{a: a, a1: a1, a2: a2}
}
