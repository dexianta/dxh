package pixel

import "math"

// The julia scene's arithmetic, written as bio_mandelbrot_math.go is: every product that
// meets a sum is rounded on its own (float64(a*b)), so arm64's fused multiply-adds can't make
// the native build iterate differently from WebAssembly, and no math.Exp, Log, Sin, Cos,
// Pow, Hypot or Atan2 — only +, −, ×, ÷, Sqrt (IEEE-exact everywhere) and the mb polynomials.

// juMaxP is the longest cycle the colouring follows.
const juMaxP = 4

// juCritSteps is how long the critical orbit is followed to find where it settles.
const juCritSteps = 6000

// juDyn is what the scene knows about the map z ↦ z² + c before drawing a dot of it: where
// the critical point's orbit goes. Its fate decides the whole picture (Fatou–Julia): it
// escapes exactly when K_c is dust; when it is drawn into an attracting (or parabolic) cycle,
// that cycle's basins are K_c's interior, and their order round the cycle colours them.
type juDyn struct {
	cx, cy  float64
	escaped bool // c ∉ M
	p       int  // the cycle the interior is coloured by (0: none followed)
	refs    [juMaxP][2]float64
	base    int     // the step refs[0] was taken at, mod p
	mult    float64 // |Λ|, the cycle's multiplier (the product of 2z round it)
	ax, ay  float64 // α, the fixed point the cardioid's sets turn about
	siegel  bool    // c is the Siegel disk's: its interior is ringed by invariant curves
	para    int     // c is a parabolic hold's: juCauliflower or juSanMarco (else −1)
	edge2   float64 // Siegel: the critical orbit's mean |z − α|², the disk's rim
}

// juPeriodHint is the period of the hyperbolic component the walk's c lies in — or on the
// edge of, for the parabolic holds — from the walk's own geometry: the period-2 disc, the
// main cardioid, the rabbit's bulb, the period-4 bulb on the way home, and on the real axis
// the period-4 disc and the period-3 window. The critical orbit then confirms it.
func juPeriodHint(cx, cy float64) int {
	x1 := cx + 1
	y2 := float64(cy * cy)
	if float64(x1*x1)+y2 <= 0.0625 {
		return 2
	}
	xq := cx - 0.25
	q := float64(xq*xq) + y2
	if float64(q*float64(q+xq)) <= float64(0.25*y2) {
		return 1
	}
	if cy == 0 {
		switch {
		case cx < -1.25 && cx >= -1.3680989:
			return 4
		case cx <= -1.75 && cx >= -1.7685:
			return 3
		}
		return 0
	}
	r := &juStops[juRabbit]
	dx, dy := cx-r.cx, cy-r.cy
	if float64(dx*dx)+float64(dy*dy) < 0.01 {
		return 3
	}
	dx, dy = cx-juBulb4x, cy-juBulb4y
	if float64(dx*dx)+float64(dy*dy) < 0.0025 {
		return 4
	}
	return 0
}

// juAlpha is the fixed point α = (1 − √(1 − 4c))/2 (the principal root: the attracting or
// indifferent one, in and on the cardioid).
func juAlpha(cx, cy float64) (float64, float64) {
	wx, wy := 1-float64(4*cx), float64(-4*cy)
	r := math.Sqrt(float64(wx*wx) + float64(wy*wy))
	sx := math.Sqrt(float64(0.5 * (r + wx)))
	sy := math.Sqrt(float64(0.5 * math.Max(r-wx, 0)))
	if wy < 0 {
		sy = -sy
	}
	return float64(0.5 * (1 - sx)), float64(-0.5 * sy)
}

// juDynamics follows the critical orbit for c; siegel asks for the Siegel disk's rings.
func juDynamics(cx, cy float64, siegel bool) juDyn {
	d := juDyn{cx: cx, cy: cy, para: -1}
	for _, k := range [2]int{juCauliflower, juSanMarco} {
		if cx == juStops[k].cx && cy == juStops[k].cy {
			d.para = k
		}
	}
	d.ax, d.ay = juAlpha(cx, cy)
	x, y := 0.0, 0.0
	for n := 1; n <= juCritSteps; n++ {
		xx, yy, xy := float64(x*x), float64(y*y), float64(x*y)
		x, y = float64(xx-yy)+cx, float64(xy+xy)+cy
		if float64(x*x)+float64(y*y) > mbBail2 {
			d.escaped = true
			return d
		}
	}
	if siegel {
		d.siegel = true
		sum := 0.0
		for n := 0; n < 2048; n++ {
			ex, ey := x-d.ax, y-d.ay
			sum += float64(ex*ex) + float64(ey*ey)
			xx, yy, xy := float64(x*x), float64(y*y), float64(x*y)
			x, y = float64(xx-yy)+cx, float64(xy+xy)+cy
		}
		d.edge2 = sum / 2048
		return d
	}
	p := juPeriodHint(cx, cy)
	if p == 0 {
		return d
	}
	// Record the cycle, and check the orbit has really settled onto it.
	var zs [juMaxP + 1][2]float64
	for k := 0; k <= p; k++ {
		zs[k] = [2]float64{x, y}
		xx, yy, xy := float64(x*x), float64(y*y), float64(x*y)
		x, y = float64(xx-yy)+cx, float64(xy+xy)+cy
	}
	ex, ey := zs[p][0]-zs[0][0], zs[p][1]-zs[0][1]
	if float64(ex*ex)+float64(ey*ey) > 1e-6 {
		return d
	}
	d.p = p
	d.base = juCritSteps % p
	m := 1.0
	for k := 0; k < p; k++ {
		d.refs[k] = zs[k]
		m = float64(m * float64(2*math.Sqrt(float64(zs[k][0]*zs[k][0])+float64(zs[k][1]*zs[k][1]))))
	}
	d.mult = m
	return d
}

// Kinds of dot.
const (
	juOut    uint8 = iota // escapes: nu and dist are set
	juIn                  // in K_c's interior: label and level are set
	juEdge                // undecided at the step cap, where K_c has no interior: on J_c
	juUnseen              // not computed yet
	juQueued              // waiting to be iterated
)

// juUnsettled marks the label of an orbit still settling at the step cap (its phase is a
// guess: near J, or when the cycle attracts only weakly).
const juUnsettled uint8 = 0x80

// juPoint is what iterating one z tells.
type juPoint struct {
	kind  uint8
	label uint8   // in: which point of the cycle its basin component visits in step with 0's
	nu    float64 // out: the smooth escape count (its equipotential)
	de    float64 // out: the distance estimate to K_c (plane units)
	level float64 // in: the internal level (steps to settle, smooth), or the Siegel ring
	steps int
}

// juKernel is how dots are iterated for one c.
type juKernel struct {
	d     *juDyn
	maxIt int
	eps2  float64 // settled: the p-step displacement under √eps2
	win   int     // Siegel: the last win steps are averaged for the ring
	// lvScale is the level curves per unit of internal level (juLevelScale): the field is
	// sampled in full where they run.
	lvScale float64
}

// orbit iterates z ↦ z² + c from z0 = (x, y), tracking dz/dz0 (for the distance estimate)
// and, when the map has a cycle, the p-step displacement that shows the orbit settling.
func (k *juKernel) orbit(x, y float64) juPoint {
	d := k.d
	cx, cy, p := d.cx, d.cy, d.p
	dx, dy := 1.0, 0.0
	var hx, hy, he, he2 [juMaxP]float64 // by n mod p: z, its p-step displacement, the one before
	acc := 0.0
	ring := k.maxIt - k.win
	for n := 1; n <= k.maxIt; n++ {
		ndx := float64(2 * float64(float64(x*dx)-float64(y*dy)))
		ndy := float64(2 * float64(float64(x*dy)+float64(y*dx)))
		xx, yy, xy := float64(x*x), float64(y*y), float64(x*y)
		x, y = float64(xx-yy)+cx, float64(xy+xy)+cy
		dx, dy = ndx, ndy
		r2 := float64(x*x) + float64(y*y)
		if r2 > mbBail2 {
			e := mbEscaped(r2, dx, dy, n)
			return juPoint{kind: juOut, nu: e.nu, de: e.de, steps: n}
		}
		if p > 0 {
			j := n % p
			ex, ey := x-hx[j], y-hy[j]
			e2 := float64(ex*ex) + float64(ey*ey)
			// (At the parabolic holds every orbit runs the full count instead, so all of them
			// read the Fatou coordinate at the same step, where its error is the same smooth
			// function of z.)
			if n > p && e2 < k.eps2 && d.para < 0 {
				lv := float64(n) / float64(p)
				if prev := he[j]; n > 2*p && prev > e2 && prev >= k.eps2 {
					// Smooth: how far past the threshold this last step carried it.
					lv -= mbLog(e2/k.eps2) / mbLog(e2/prev)
				}
				return juPoint{kind: juIn, label: d.label(x, y, n), level: lv, steps: n}
			}
			hx[j], hy[j], he[j], he2[j] = x, y, e2, he[j]
		} else if d.siegel && n > ring {
			ex, ey := x-d.ax, y-d.ay
			acc += float64(ex*ex) + float64(ey*ey)
		}
	}
	switch {
	case d.siegel:
		return juPoint{kind: juIn, level: math.Sqrt(acc / float64(k.win) / d.edge2), steps: k.maxIt}
	case p > 0:
		n := k.maxIt
		lv := float64(n) / float64(p)
		if d.para >= 0 {
			lv = d.fatou(x, y, n)
		} else if j := n % p; he[j] > 0 {
			// Still settling: extrapolate at the rate it is settling (continuous with the
			// settled dots' level, where the displacement reaches the threshold).
			e2, prev := he[j], he2[j]
			if prev > e2 && e2 > k.eps2 {
				lv += math.Min(mbLog(e2/k.eps2)/mbLog(prev/e2), float64(3*lv))
			}
		}
		lb := d.label(x, y, n)
		if d.para < 0 {
			lb |= juUnsettled
		}
		return juPoint{kind: juIn, label: lb, level: lv, steps: n}
	}
	return juPoint{kind: juEdge, steps: k.maxIt}
}

// label is the phase of an orbit that is at (x, y) at step n, near the cycle: 0 if it is in
// step with the critical point's orbit (its component is carried round the cycle with the
// one holding 0), j if in step with f^j(0)'s (the one holding c, for j = 1, …).
func (d *juDyn) label(x, y float64, n int) uint8 {
	best, bk := math.Inf(1), 0
	for k := 0; k < d.p; k++ {
		ex, ey := x-d.refs[k][0], y-d.refs[k][1]
		if e := float64(ex*ex) + float64(ey*ey); e < best {
			best, bk = e, k
		}
	}
	return uint8(((d.base+bk-n)%d.p + d.p) % d.p)
}

// fatou is the parabolic basins' internal level: the real part of the Fatou coordinate Φ,
// which the map moves on by exactly one (Φ(f(z)) = Φ(z) + 1), pulled back from step n. At
// c = ¼, w = z − ½ goes to w + w², and Φ ≈ −1/w; at c = −¾, w = z + ½ goes (under f²) to
// w − 2w³ + w⁴, and Φ ≈ 1/(4w²) counts pairs of steps. Its level curves are the circles
// through the parabolic point that the basins are layered in.
func (d *juDyn) fatou(x, y float64, n int) float64 {
	if d.para == juCauliflower {
		wx, wy := x-0.5, y
		r2 := float64(wx*wx) + float64(wy*wy)
		return float64(-wx/r2) - float64(n)
	}
	wx, wy := x+0.5, y
	r2 := float64(wx*wx) + float64(wy*wy)
	re := float64(wx*wx) - float64(wy*wy) // Re w²
	return float64(re/float64(4*float64(r2*r2))) - float64(n)/2
}
