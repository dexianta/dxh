package pixel

import "math"

// The mandelbrot scene's arithmetic. Escape-time iteration is chaotic: near the set's boundary
// one rounding difference changes how many steps an orbit takes to escape, so every float
// product here that meets a sum is wrapped in an explicit float64() conversion (Go fuses
// a*b+c into one multiply-add on arm64 but not in WebAssembly, and a conversion forbids the
// fusion). For the same reason the scene never calls math.Exp, Log, Pow, Sin or Cos — their
// results differ by an ulp between builds — and uses the polynomials below, built from
// nothing but +, −, ×, ÷ (each IEEE-exact on every target), Frexp and Ldexp.

const (
	mbLn2    = 0.6931471805599453
	mbLn2Inv = 1.4426950408889634
	mbTwoPi  = 2 * math.Pi
)

// mbExp is e^x, FMA-safe (|x| ≲ 700).
func mbExp(x float64) float64 {
	k := math.Floor(float64(x*mbLn2Inv) + 0.5)
	r := x - float64(k*mbLn2)
	// Taylor to r^13 on |r| ≤ ln2/2: error under 1e-16.
	t := 1.0
	for n := 13; n >= 1; n-- {
		t = 1 + float64(float64(r*t)/float64(n))
	}
	return math.Ldexp(t, int(k))
}

// mbLog is the natural logarithm, FMA-safe (x > 0; 0 and below give a large negative).
func mbLog(x float64) float64 {
	if x <= 0 {
		return -745
	}
	m, e := math.Frexp(x) // x = m·2^e, m in [0.5, 1)
	if m < math.Sqrt2/2 {
		m *= 2
		e--
	}
	// log m = 2·atanh(s), s = (m−1)/(m+1), |s| < 0.172.
	s := (m - 1) / (m + 1)
	s2 := float64(s * s)
	t := 0.0
	for n := 19; n >= 1; n -= 2 {
		t = 1/float64(n) + float64(s2*t)
	}
	return float64(float64(2*s)*t) + float64(float64(e)*mbLn2)
}

// mbLog2 is log base 2, FMA-safe.
func mbLog2(x float64) float64 { return float64(mbLog(x) * mbLn2Inv) }

// mbSinCos is (sin θ, cos θ), FMA-safe, for any θ.
func mbSinCos(theta float64) (sin, cos float64) {
	a := wrapModF(theta, mbTwoPi) // exact (math.Mod is)
	q := int(math.Floor(float64(a*(2/math.Pi)) + 0.5))
	r := a - float64(float64(q)*(math.Pi/2)) // |r| ≤ π/4 (to within rounding)
	r2 := float64(r * r)
	// Taylor series to r^17 / r^16: error under 1e-17 on |r| ≤ π/4.
	s, c := 0.0, 0.0
	for n := 17; n >= 3; n -= 2 {
		s = float64(1-float64(r2*s)) / float64((n-1)*n)
	}
	s = float64(r * float64(1-float64(r2*s)))
	for n := 16; n >= 2; n -= 2 {
		c = float64(1-float64(r2*c)) / float64((n-1)*n)
	}
	c = 1 - float64(r2*c)
	switch q & 3 {
	case 1:
		return c, -s
	case 2:
		return -s, -c
	case 3:
		return -c, s
	}
	return s, c
}

// mbPoint is what the iteration learns about one c.
type mbPoint struct {
	inside bool    // in the set (as far as the iteration can tell)
	nu     float64 // smooth escape count (outside)
	de     float64 // distance estimate to the set, in the plane's units (outside)
	period int     // the attracting cycle's period (inside, when the periodicity check found it)
	steps  int     // steps iterated
}

// mbBailout² — orbits are followed past |z| = 2 (where escape is already certain) out to
// |z| = 2^8, which makes the smooth count and the distance estimate accurate.
const mbBail2 = 65536.0

// mbIterate runs z ← z² + c from z = 0 for at most maxIt steps, tracking dz/dc for the
// distance estimate and checking for periodicity (Brent's method: an orbit that returns
// to within √eps2 of a saved point has settled on an attracting cycle, so c is inside).
func mbIterate(cx, cy float64, maxIt int, eps2 float64) mbPoint {
	return mbOrbit(0, 0, 0, 0, cx, cy, 1, maxIt, eps2)
}

// mbOrbit iterates z ← z² + c from z0 = (x, y) with derivative (dx, dy), adding one to the
// derivative each step (1 for the Mandelbrot set's dz/dc, 0 for a Julia set's dz/dz0).
func mbOrbit(x, y, dx, dy, cx, cy, one float64, maxIt int, eps2 float64) mbPoint {
	sx, sy := x, y        // the saved point…
	savedAt, next := 0, 1 // …the step it was saved at, and the step the next one will be
	for n := 1; n <= maxIt; n++ {
		// dz ← 2·z·dz (+ 1), with the old z
		ndx := float64(2*float64(float64(x*dx)-float64(y*dy))) + one
		ndy := float64(2 * float64(float64(x*dy)+float64(y*dx)))
		xx, yy := float64(x*x), float64(y*y)
		xy := float64(x * y)
		x, y = float64(xx-yy)+cx, float64(xy+xy)+cy
		dx, dy = ndx, ndy
		r2 := float64(x*x) + float64(y*y)
		if r2 > mbBail2 {
			return mbEscaped(r2, dx, dy, n)
		}
		ex, ey := x-sx, y-sy
		if float64(ex*ex)+float64(ey*ey) < eps2 {
			return mbPoint{inside: true, period: n - savedAt, steps: n}
		}
		if n == next {
			sx, sy, savedAt = x, y, n
			next *= 2
		}
	}
	return mbPoint{inside: true, steps: maxIt}
}

// mbEscaped is the answer for an orbit past the bailout at step n.
func mbEscaped(r2, dx, dy float64, n int) mbPoint {
	// ν = n + 1 − log2(ln|zₙ|): continuous across the step where the orbit escapes.
	lnr := float64(0.5 * mbLog(r2))
	// d ≈ |z|·ln|z| / |dz| (the Koebe bounds put the true distance within a factor of 2
	// either side of this: it is the usual estimate without its factor 2).
	dm := math.Sqrt(float64(dx*dx) + float64(dy*dy))
	return mbPoint{nu: float64(n+1) - mbLog2(lnr), de: float64(math.Sqrt(r2)*lnr) / dm, steps: n}
}

// mbInMain reports c inside the main cardioid or the period-2 disc (no need to iterate).
func mbInMain(cx, cy float64) bool {
	y2 := float64(cy * cy)
	xq := cx - 0.25
	q := float64(xq*xq) + y2
	if float64(q*float64(q+xq)) <= float64(0.25*y2) {
		return true
	}
	x1 := cx + 1
	return float64(x1*x1)+y2 <= 0.0625
}

// mbJob is one point to iterate — c for the Mandelbrot set, z0 for a Julia set — and the
// slot its answer goes to.
type mbJob struct {
	px, py float64
	slot   int32
}

// mbKernel is what mbBatch iterates: the Mandelbrot set (julia false), or the Julia set of
// (jx, jy).
type mbKernel struct {
	julia  bool
	jx, jy float64
	maxIt  int
	eps2   float64
}

// start is the orbit's opening state for job j: z0, dz0, c and the derivative's increment.
func (k *mbKernel) start(j mbJob) (x, y, dx, dy, cx, cy, one float64) {
	if k.julia {
		return j.px, j.py, 1, 0, k.jx, k.jy, 0
	}
	return 0, 0, 0, 0, j.px, j.py, 1
}

// mbBatch iterates every job (exactly as mbOrbit would) and hands each answer to done.
// One orbit's steps depend on each other — a multiply, then an add, then the next multiply —
// so a single orbit leaves the processor waiting most of each step; two orbits iterated side
// by side fill those gaps.
func mbBatch(jobs []mbJob, k *mbKernel, done func(slot int32, p mbPoint)) {
	maxIt, eps2 := k.maxIt, k.eps2
	next := 0
	// lane A
	var ax, ay, adx, ady, acx, acy, asx, asy, aOne float64
	an, aSaved, aNext, aJob := 0, 0, 1, -1
	// lane B
	var bx, by, bdx, bdy, bcx, bcy, bsx, bsy, bOne float64
	bn, bSaved, bNext, bJob := 0, 0, 1, -1
	for {
		if aJob < 0 && next < len(jobs) {
			ax, ay, adx, ady, acx, acy, aOne = k.start(jobs[next])
			asx, asy = ax, ay
			an, aSaved, aNext, aJob = 0, 0, 1, next
			next++
		}
		if bJob < 0 && next < len(jobs) {
			bx, by, bdx, bdy, bcx, bcy, bOne = k.start(jobs[next])
			bsx, bsy = bx, by
			bn, bSaved, bNext, bJob = 0, 0, 1, next
			next++
		}
		if aJob < 0 && bJob < 0 {
			return
		}
		if bJob < 0 { // one left: finish it alone
			x, y, dx, dy, cx, cy, one := k.start(jobs[aJob])
			done(jobs[aJob].slot, mbOrbit(x, y, dx, dy, cx, cy, one, maxIt, eps2))
			aJob = -1
			continue
		}
		if aJob < 0 {
			x, y, dx, dy, cx, cy, one := k.start(jobs[bJob])
			done(jobs[bJob].slot, mbOrbit(x, y, dx, dy, cx, cy, one, maxIt, eps2))
			bJob = -1
			continue
		}
		for {
			// both lanes, one step each (as mbOrbit's loop body)
			andx := float64(2*float64(float64(ax*adx)-float64(ay*ady))) + aOne
			andy := float64(2 * float64(float64(ax*ady)+float64(ay*adx)))
			bndx := float64(2*float64(float64(bx*bdx)-float64(by*bdy))) + bOne
			bndy := float64(2 * float64(float64(bx*bdy)+float64(by*bdx)))
			axx, ayy, axy := float64(ax*ax), float64(ay*ay), float64(ax*ay)
			bxx, byy, bxy := float64(bx*bx), float64(by*by), float64(bx*by)
			ax, ay = float64(axx-ayy)+acx, float64(axy+axy)+acy
			bx, by = float64(bxx-byy)+bcx, float64(bxy+bxy)+bcy
			adx, ady, bdx, bdy = andx, andy, bndx, bndy
			an++
			bn++
			ar := float64(ax*ax) + float64(ay*ay)
			br := float64(bx*bx) + float64(by*by)
			aex, aey := ax-asx, ay-asy
			bex, bey := bx-bsx, by-bsy
			aStop := ar > mbBail2 || float64(aex*aex)+float64(aey*aey) < eps2 || an >= maxIt
			bStop := br > mbBail2 || float64(bex*bex)+float64(bey*bey) < eps2 || bn >= maxIt
			if aStop || bStop {
				if aStop {
					done(jobs[aJob].slot, mbFinish(ax, ay, adx, ady, asx, asy, an, aSaved, maxIt, eps2))
					aJob = -1
				} else if an == aNext {
					asx, asy, aSaved = ax, ay, an
					aNext *= 2
				}
				if bStop {
					done(jobs[bJob].slot, mbFinish(bx, by, bdx, bdy, bsx, bsy, bn, bSaved, maxIt, eps2))
					bJob = -1
				} else if bn == bNext {
					bsx, bsy, bSaved = bx, by, bn
					bNext *= 2
				}
				break
			}
			if an == aNext {
				asx, asy, aSaved = ax, ay, an
				aNext *= 2
			}
			if bn == bNext {
				bsx, bsy, bSaved = bx, by, bn
				bNext *= 2
			}
		}
	}
}

// mbFinish is mbOrbit's answer for an orbit stopped at step n with z = (x, y).
func mbFinish(x, y, dx, dy, sx, sy float64, n, savedAt, maxIt int, eps2 float64) mbPoint {
	if r2 := float64(x*x) + float64(y*y); r2 > mbBail2 {
		return mbEscaped(r2, dx, dy, n)
	}
	if ex, ey := x-sx, y-sy; float64(ex*ex)+float64(ey*ey) < eps2 {
		return mbPoint{inside: true, period: n - savedAt, steps: n}
	}
	return mbPoint{inside: true, steps: maxIt}
}
