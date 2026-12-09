package pixel

import "math"

// The slits scene's physics, in units of the detector's half-width (the screen spans −1…1
// across the beam). Each slit is a row of coherent Huygens point sources across its width,
// each sending out a cylindrical wave e^{ikr}/√r; ψ₁ and ψ₂ are the two slits' sums. The
// same function draws the waves, builds the screen's intensity and samples where each
// photon lands, so the moiré and the fringes always agree.

const (
	slitsLamBase = 0.11 // λ of 532 nm light, drawn (screen half-widths): not to scale
	slitsWidth   = 0.13 // each slit's width a
	slitsD       = 0.72 // the slits' spacing d, centre to centre (first runs)
	slitsL       = 1.45 // slits to screen
	slitsSub     = 6    // Huygens sources per slit (≤ 0.26 λ apart at 405 nm)
	slitsBins    = 1024 // the screen's intensity table
)

// slitsCfg is one run's apparatus: the laser's wavelength and the slits' spacing.
type slitsCfg struct {
	nm  int     // vacuum wavelength (nm)
	lam float64 // drawn wavelength
	d   float64 // slit spacing, centre to centre
	far bool    // the slits moved further apart than the first run's
}

// The runs, in turn: the same slits under green, red and violet light (fringe spacing grows
// with λ), then the green again with the slits half as far apart again (finer fringes, the
// same single-slit envelope).
var slitsCfgs = [4]slitsCfg{
	{nm: 532, lam: slitsLamBase, d: slitsD},
	{nm: 633, lam: float64(slitsLamBase * 633 / 532), d: slitsD},
	{nm: 405, lam: float64(slitsLamBase * 405 / 532), d: slitsD},
	{nm: 532, lam: slitsLamBase, d: 1.5 * slitsD, far: true},
}

// slitsAmp is the two slits' fields at a point x across and y along from the slits (y > 0),
// scaled by √(distance from the slits' midpoint) so the drawing doesn't fade with distance.
// Each is returned as its real and imaginary parts plus its mean distance in wavelengths
// (the unwrapped phase, for telling one wavefront from the next).
type slitsAmp struct {
	re, im [2]float64
	cyc    [2]float64
}

func slitsField(cfg slitsCfg, x, y float64) slitsAmp {
	var out slitsAmp
	norm := math.Sqrt(math.Hypot(x, y)) / slitsSub
	minR := 0.5 * cfg.lam
	for j := 0; j < 2; j++ {
		centre := float64(cfg.d * (float64(j) - 0.5))
		for i := 0; i < slitsSub; i++ {
			xs := centre + float64(slitsWidth*((float64(i)+0.5)/slitsSub-0.5))
			r := math.Max(minR, math.Hypot(x-xs, y))
			ph := 2 * math.Pi * wrapModF(r/cfg.lam, 1)
			a := norm / math.Sqrt(r)
			out.re[j] += float64(a * math.Cos(ph))
			out.im[j] += float64(a * math.Sin(ph))
		}
		out.cyc[j] = math.Hypot(x-centre, y) / cfg.lam
	}
	return out
}

// slitsIntensity is the brightness at x on the screen: |ψ₁+ψ₂|² with both slits open and
// unmarked, |ψ₁|²+|ψ₂|² when the photon's path is marked.
func slitsIntensity(cfg slitsCfg, x float64, whichPath bool) float64 {
	f := slitsField(cfg, x, slitsL)
	if whichPath {
		return float64(f.re[0]*f.re[0]) + float64(f.im[0]*f.im[0]) + float64(f.re[1]*f.re[1]) + float64(f.im[1]*f.im[1])
	}
	re, im := f.re[0]+f.re[1], f.im[0]+f.im[1]
	return float64(re*re) + float64(im*im)
}

// slitsTable is the screen's cumulative intensity across slitsBins equal bins, for drawing
// each photon's landing place.
type slitsTable struct {
	cdf [slitsBins + 1]float64
}

func newSlitsTable(cfg slitsCfg, whichPath bool) *slitsTable {
	t := &slitsTable{}
	for b := 0; b < slitsBins; b++ {
		x := -1 + (float64(b)+0.5)*2/slitsBins
		t.cdf[b+1] = t.cdf[b] + slitsIntensity(cfg, x, whichPath)
	}
	total := t.cdf[slitsBins]
	for b := range t.cdf {
		t.cdf[b] /= total
	}
	return t
}

// sample maps u in [0, 1) to a place on the screen (−1…1) by inverting the table.
func (t *slitsTable) sample(u float64) float64 {
	lo, hi := 0, slitsBins
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if t.cdf[mid] <= u {
			lo = mid
		} else {
			hi = mid
		}
	}
	span := t.cdf[lo+1] - t.cdf[lo]
	f := 0.5
	if span > 0 {
		f = clampF((u-t.cdf[lo])/span, 0, 1)
	}
	return -1 + (float64(lo)+f)*2/slitsBins
}

// share is the probability of landing between x0 and x1 (−1…1).
func (t *slitsTable) share(x0, x1 float64) float64 {
	return t.at(x1) - t.at(x0)
}

func (t *slitsTable) at(x float64) float64 {
	p := clampF((x+1)/2, 0, 1) * slitsBins
	b := int(p)
	if b >= slitsBins {
		return 1
	}
	return t.cdf[b] + float64((t.cdf[b+1]-t.cdf[b])*(p-float64(b)))
}

// slitsTables caches the tables per run and mode (they take a fraction of a millisecond).
type slitsTables struct {
	t [len(slitsCfgs)][2]*slitsTable
}

func (s *slitsTables) of(cfg int, whichPath bool) *slitsTable {
	m := 0
	if whichPath {
		m = 1
	}
	if s.t[cfg][m] == nil {
		s.t[cfg][m] = newSlitsTable(slitsCfgs[cfg], whichPath)
	}
	return s.t[cfg][m]
}
