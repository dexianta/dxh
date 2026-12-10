package pixel

import (
	"math"
	"math/bits"
)

// The lorenz scene's simulation: Lorenz's three equations integrated with classic RK4, a
// history of where the flow has been (the live trail and, further back, the ghost of the whole
// attractor), the wing of every loop, and the twin Enter releases.
//
// Bit-exactness. The flow is chaotic: a one-ulp difference grows ~e^{0.9 t} and is visible
// within ~40 time units, so the WebAssembly gallery (no fused multiply-add) and native arm64
// (which fuses a*b+c when it can) must do exactly the same arithmetic. Every product that
// feeds a sum is rounded on its own with an explicit float64(…) conversion, the only thing
// Go promises won't be fused; the state is touched only by + − × ÷, sqrt and comparisons;
// and the throttle, which Motion integrates with arithmetic that may fuse, reaches the
// simulation only after rounding to an integer.

const (
	lorenzSigma = 10.0    // σ, the Prandtl number
	lorenzRho   = 28.0    // ρ, the Rayleigh number over its critical value
	lorenzBeta  = 8.0 / 3 // β, the convection cell's aspect factor

	lorenzStepMax = 0.004 // the RK4 step, at most (Lorenz time units)
	lorenzRate    = 0.009 // Lorenz time per tick at rest, at the reference speed
	lorenzTyped   = 1.6   // typing flat out runs the flow up to this much faster again
	lorenzRefV    = 75.0  // flow speed played at the plain rate: faster stretches play slower
	lorenzMaxTick = 0.14  // Lorenz time per tick, at most: the time-lapse flat out, ~1/5 loop a tick

	lorenzHist     = 1 << 14 // points remembered: the trail and the ghost behind it
	lorenzTwinHist = 1 << 12 // points of the twin's path remembered
	lorenzTwinGap  = 1e-8    // how far from the first Enter releases the twin

	// The time-lapse while the twin is still within a hair of the first: up to lorenzLapse
	// times faster, easing to lorenzLapseMid as the gap opens from ~3e-4 to ~0.3 and back to
	// the plain pace as it grows to ~5, where the split shows (the stages are fourth roots of
	// the gap, which take no logarithms to compute).
	lorenzLapse    = 36.0
	lorenzLapseMid = 4.0
	lorenzLapseA   = 0.13 // ⁴√3e-4
	lorenzLapseB   = 0.74 // ⁴√0.3
	lorenzLapseC   = 1.5  // ⁴√5

	lorenzLinger  = 150  // ticks the twin stays on its own wing once they've parted
	lorenzFade    = 60   // and then fades over
	lorenzTwinMax = 2400 // ticks after which the twin fades whatever happened

	lorenzWarmup = 3000 // RK4 steps run off before anything is recorded (the transient)
)

// lorenzVec is a point of the phase space (x, y, z).
type lorenzVec struct{ x, y, z float64 }

// lorenzField is the flow: ẋ = σ(y − x), ẏ = x(ρ − z) − y, ż = xy − βz.
func lorenzField(p lorenzVec) lorenzVec {
	return lorenzVec{
		float64(lorenzSigma * (p.y - p.x)),
		float64(p.x*(lorenzRho-p.z)) - p.y,
		float64(p.x*p.y) - float64(lorenzBeta*p.z),
	}
}

// along is p + h·k.
func (p lorenzVec) along(k lorenzVec, h float64) lorenzVec {
	return lorenzVec{p.x + float64(h*k.x), p.y + float64(h*k.y), p.z + float64(h*k.z)}
}

func (p lorenzVec) norm() float64 {
	return math.Sqrt(float64(p.x*p.x) + float64(p.y*p.y) + float64(p.z*p.z))
}

func (p lorenzVec) dist(q lorenzVec) float64 {
	return lorenzVec{p.x - q.x, p.y - q.y, p.z - q.z}.norm()
}

// ok reports p finite and on (or near) the attractor's bounded region.
func (p lorenzVec) ok() bool {
	return p.x > -80 && p.x < 80 && p.y > -80 && p.y < 80 && p.z > -40 && p.z < 120
}

// lorenzRK4 advances p by h with the classic fourth-order Runge–Kutta step.
func lorenzRK4(p lorenzVec, h float64) lorenzVec {
	h2 := float64(h * 0.5)
	k1 := lorenzField(p)
	k2 := lorenzField(p.along(k1, h2))
	k3 := lorenzField(p.along(k2, h2))
	k4 := lorenzField(p.along(k3, h))
	h6 := h / 6
	sum := func(a, b, c, d float64) float64 {
		return float64(h6 * (a + float64(2*b) + float64(2*c) + d))
	}
	return lorenzVec{
		p.x + sum(k1.x, k2.x, k3.x, k4.x),
		p.y + sum(k1.y, k2.y, k3.y, k4.y),
		p.z + sum(k1.z, k2.z, k3.z, k4.z),
	}
}

// lorenzSmooth is smoothstep with each product rounded on its own.
func lorenzSmooth(e0, e1, x float64) float64 {
	t := clampF((x-e0)/(e1-e0), 0, 1)
	return float64(float64(t*t) * (3 - float64(2*t)))
}

// lorenzFixed is C+, the unstable fixed point at the heart of the right wing (C− = −x, −y).
func lorenzFixed() lorenzVec {
	r := math.Sqrt(lorenzBeta * (lorenzRho - 1))
	return lorenzVec{r, r, lorenzRho - 1}
}

// lorenzPt is a remembered point of the path and the Lorenz time it was there.
type lorenzPt struct {
	p lorenzVec
	t float64
}

// lorenzTwin is the second particle Enter releases a hair's breadth from the first.
type lorenzTwin struct {
	on     bool
	q      lorenzVec
	from   int        // the history index of its first point
	t0     float64    // Lorenz time it was released
	age    int        // ticks since
	slowed [2]float64 // how far each stage of the time-lapse has eased off (0 → 1, never back)
	apart  int        // age when the two were first far apart on different wings (-1: not yet)
}

// visible is how much of the twin to draw (1 → 0 as it fades out).
func (w *lorenzTwin) visible() float64 {
	if !w.on {
		return 0
	}
	end := lorenzTwinMax
	if w.apart >= 0 {
		end = min(end, w.apart+lorenzLinger)
	}
	return 1 - lorenzSmooth(float64(end), float64(end+lorenzFade), float64(w.age))
}

// lorenzSim is the flow's state: the particle, its history and the twin.
type lorenzSim struct {
	p     lorenzVec
	t     float64 // Lorenz time
	n     int     // points recorded
	hist  []lorenzPt
	twin  lorenzTwin
	tw    []lorenzVec // the twin's path, by history index (mod lorenzTwinHist)
	zdot  float64     // ż at the last step, to catch each loop's crest
	loops int
	wings uint64 // the wing of each loop, newest in bit 0 (1 = right, x > 0)
	ticks int    // ticks stepped (the pre-warm included)
	seed  uint32 // variety (variety.go): where the flow starts, per showing
}

// Variety salts (variety.go).
const (
	lorenzSaltStart = 0x10E01 // the flow's starting point, per showing
	lorenzSaltTwin  = 0x10E02 // which way, from the head, Enter's twin is released
)

// newLorenzSim starts the flow off the attractor and runs off the transient, then plays it at
// the resting pace until the history is full, so the very first frame already shows the whole
// butterfly. It depends on nothing outside but the seed (where it starts), so it is the same
// wherever it's set up.
func newLorenzSim(seed uint32) *lorenzSim {
	s := &lorenzSim{hist: make([]lorenzPt, lorenzHist), tw: make([]lorenzVec, lorenzTwinHist), seed: seed}
	s.reseed()
	return s
}

func (s *lorenzSim) reseed() {
	s.p, s.t, s.n, s.loops, s.wings, s.ticks = lorenzStart(s.seed), 0, 0, 0, 0, 0
	s.twin = lorenzTwin{}
	for i := 0; i < lorenzWarmup; i++ {
		s.p = lorenzRK4(s.p, lorenzStepMax)
	}
	s.zdot = lorenzField(s.p).z
	for s.n < lorenzHist+lorenzHist/8 {
		s.tick(0)
	}
	// Open with the trail's last few loops on both wings (two round each, in some order), the
	// head just over the crest of the latest.
	for i := 0; i < 4000; i++ {
		before := s.loops
		s.tick(0)
		if s.loops != before && bits.OnesCount64(s.wings&15) == 2 && s.wings&3 != 0 && s.wings&3 != 3 {
			break
		}
	}
	for i := 0; i < 24; i++ {
		s.tick(0)
	}
	s.ticks = 0
}

// lorenzStart is where the flow starts, before it settles onto the attractor: Lorenz's own
// (0, 1, 1.05) at seed 0, else somewhere near the butterfly, so each showing opens on a
// different stretch of the path (clear of the z axis, which leads only into the origin).
func lorenzStart(seed uint32) lorenzVec {
	if seed == 0 {
		return lorenzVec{0, 1, 1.05}
	}
	j := func(i int) float64 { return varyJitter(seed, lorenzSaltStart, i) }
	p := lorenzVec{float64(10 * j(0)), float64(10 * j(1)), 25 + float64(15*j(2))}
	if math.Abs(p.x)+math.Abs(p.y) < 2 {
		p.y += 3
	}
	return p
}

// lorenzThrottle rounds the throttle to 1/64ths, so the simulation sees the same value on
// every build (Motion's own arithmetic may round differently in its last bit).
func lorenzThrottle(vel float64) int { return int(math.Round(vel * 64)) }

// pace is the Lorenz time one tick covers: the resting rate, quickened by typing, slowed where
// the flow is fast (and quickened where it's slow) so the head glides at a steadier speed, and
// sped up a great deal while a fresh twin is still too close to see.
func (s *lorenzSim) pace(throttle int) float64 {
	e := lorenzSmooth(0, MaxVel*0.85*64, float64(throttle))
	rate := float64(lorenzRate * (1 + float64(lorenzTyped*e)))
	v := math.Max(lorenzField(s.p).norm(), lorenzRefV/4)
	rate = float64(rate * math.Sqrt(lorenzRefV/v))
	if w := &s.twin; w.on {
		ease := lorenzSmooth(0, 16, float64(w.age))
		lapse := 1 + float64((lorenzLapseMid-1)*(1-w.slowed[1])) + float64((lorenzLapse-lorenzLapseMid)*(1-w.slowed[0]))
		rate = float64(rate * (1 + float64((lapse-1)*ease)))
	}
	return math.Min(rate, lorenzMaxTick)
}

// tick moves the flow one tick on, in equal RK4 steps of at most lorenzStepMax.
func (s *lorenzSim) tick(throttle int) {
	T := s.pace(throttle)
	steps := int(math.Ceil(T / lorenzStepMax))
	h := T / float64(steps)
	for i := 0; i < steps; i++ {
		s.p = lorenzRK4(s.p, h)
		if s.twin.on {
			s.twin.q = lorenzRK4(s.twin.q, h)
		}
		s.t += h
		s.hist[s.n&(lorenzHist-1)] = lorenzPt{s.p, s.t}
		if s.twin.on {
			s.tw[s.n&(lorenzTwinHist-1)] = s.twin.q
		}
		s.n++
		// A loop crests where ż turns from rising to falling; its wing is the sign of x.
		zd := lorenzField(s.p).z
		if s.zdot > 0 && zd <= 0 {
			s.loops++
			s.wings <<= 1
			if s.p.x > 0 {
				s.wings |= 1
			}
		}
		s.zdot = zd
	}
	s.ticks++
	if !s.p.ok() {
		s.reseed()
		return
	}
	s.tickTwin()
}

func (s *lorenzSim) tickTwin() {
	w := &s.twin
	if !w.on {
		return
	}
	w.age++
	if !w.q.ok() {
		w.on = false
		return
	}
	d := s.p.dist(w.q)
	// The time-lapse eases off as the gap opens, and never speeds up again.
	q := math.Sqrt(math.Sqrt(d))
	w.slowed[0] = math.Max(w.slowed[0], lorenzSmooth(lorenzLapseA, lorenzLapseB, q))
	w.slowed[1] = math.Max(w.slowed[1], lorenzSmooth(lorenzLapseB, lorenzLapseC, q))
	if w.apart < 0 && d > 5 && (s.p.x > 0) != (w.q.x > 0) {
		w.apart = w.age
	}
	if w.visible() <= 0 {
		w.on = false
	}
}

// release lets the twin go, a hair's breadth (lorenzTwinGap) from the particle: along x at
// seed 0, else (variety) in a direction that differs with each Enter (key).
func (s *lorenzSim) release(key int) {
	q := lorenzVec{s.p.x + lorenzTwinGap, s.p.y, s.p.z}
	if s.seed != 0 {
		// A direction spread evenly over the sphere.
		z := varyJitter(s.seed, lorenzSaltTwin, 2*key)
		a := float64(math.Pi * varyJitter(s.seed, lorenzSaltTwin, 2*key+1))
		r := math.Sqrt(math.Max(0, 1-float64(z*z)))
		g := lorenzTwinGap
		q = lorenzVec{s.p.x + float64(g*float64(r*math.Cos(a))), s.p.y + float64(g*float64(r*math.Sin(a))), s.p.z + float64(g*z)}
	}
	s.twin = lorenzTwin{on: true, q: q, from: s.n, t0: s.t, apart: -1}
}

// gap is the distance between the twin and the particle.
func (s *lorenzSim) gap() float64 { return s.p.dist(s.twin.q) }

// head is the newest recorded point.
func (s *lorenzSim) head() lorenzPt { return s.hist[(s.n-1)&(lorenzHist-1)] }

// at is the recorded point i (i in [n − lorenzHist, n)).
func (s *lorenzSim) at(i int) lorenzPt { return s.hist[i&(lorenzHist-1)] }

// twinAt is the twin's point i, if it was recorded.
func (s *lorenzSim) twinAt(i int) (lorenzVec, bool) {
	w := &s.twin
	if !w.on || i < w.from || i < s.n-lorenzTwinHist || i >= s.n {
		return lorenzVec{}, false
	}
	return s.tw[i&(lorenzTwinHist-1)], true
}

// clone is a deep copy (for previews that must not touch the live state).
func (s *lorenzSim) clone() *lorenzSim {
	c := *s
	c.hist = append([]lorenzPt(nil), s.hist...)
	c.tw = append([]lorenzVec(nil), s.tw...)
	return &c
}
