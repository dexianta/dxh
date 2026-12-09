package pixel

import "math"

// The dive: a logarithmic spiral into a minibrot. A minibrot of period p is, very nearly, an
// affine copy of the whole set: M′ ≈ n + σ·M, with n its nucleus (where the critical orbit
// returns to 0 after p steps) and σ a complex number carrying its size and its tilt. The map
// T(c) = n + σc has a fixed point F = n/(1 − σ), right beside n. Its fractional powers
// T^u(c) = F + σ^u·(c − F), 0 ≤ u ≤ 1, are a zoom about F that also turns, by arg σ in all;
// applied to the opening view of the whole set they carry it, at u = 1, onto the same view
// of the minibrot. So the dive ends where it began, as a whole Mandelbrot set, and loops.

// mbTarget is a minibrot to dive into. Everything here is a constant worked out once, so
// no build needs a transcendental function to place the view.
type mbTarget struct {
	name     string
	period   int
	nx, ny   float64 // the nucleus n
	sx, sy   float64 // σ
	ix, iy   float64 // 1/σ
	fx, fy   float64 // F = n/(1 − σ)
	lnSize   float64 // ln|σ|
	turn     float64 // the angle turned over the dive (arg σ, plus whole turns)
	readouts []mbPlace
}

// mbPlace names the stretch of the dive from depth (log10 of the zoom) on.
type mbPlace struct {
	depth float64
	name  string
}

// The opening view: the whole set, centred, with a margin.
const (
	mbC0x   = -0.765
	mbC0y   = 0.0
	mbHalfW = 1.36 // the set spans −2 … 0.47 along the real axis…
	mbHalfH = 1.24 // …and ±1.13 along the imaginary
)

// mbFrame is where the opening view sits on the canvas: its middle and half-sizes (dots).
// A tall, narrow frame (the TUI's column beside the prose) stands the set upright, its
// antenna pointing up, so it fills the column.
type mbFrame struct {
	gx, gy, hx, hy float64
	upright        bool
}

// fit is the plane's length per dot that fits a box of half-sizes (rx along the real axis,
// ry along the imaginary) in the frame.
func (fr mbFrame) fit(rx, ry float64) float64 {
	w := fr.hx / mbStretch
	if fr.upright {
		rx, ry = ry, rx
	}
	return math.Max(rx/w, ry/fr.hy)
}

// openScale is the plane's length per dot that fits the whole set in the frame.
func (fr mbFrame) openScale() float64 { return fr.fit(mbHalfW, mbHalfH) }

// turn rotates the frame's offset k (plane units, as if the set lay flat) to the frame's
// orientation: a quarter turn for upright, so the negative real axis points up.
func (fr mbFrame) turn(kx, ky float64) (float64, float64) {
	if fr.upright {
		return -ky, kx
	}
	return kx, ky
}

// view is the dive's view at u (0 opens on the whole set, 1 is the same view of the
// minibrot; u < 0 is further out than the opening).
func (tg *mbTarget) view(fr mbFrame, u float64) mbView {
	// σ^u = e^{u ln|σ|}·e^{i u turn}
	r := mbExp(float64(u * tg.lnSize))
	sn, cs := mbSinCos(float64(u * tg.turn))
	px, py := float64(r*cs), float64(r*sn)
	s0 := fr.openScale()
	ax, ay := fr.turn(float64(px*s0), float64(py*s0))
	qx, qy := mbC0x-tg.fx, mbC0y-tg.fy
	return mbView{
		gx: fr.gx, gy: fr.gy,
		ax: ax, ay: ay,
		bx: tg.fx + float64(float64(px*qx)-float64(py*qy)),
		by: tg.fy + float64(float64(px*qy)+float64(py*qx)),
	}
}

// surelyInside reports c well inside the target minibrot's main cardioid or its period-2
// disc: c is carried back onto the whole set by T⁻¹ and tested there with an 8% margin,
// so the affine likeness (good to about 0.1% for these minibrots) can't mislead it.
func (tg *mbTarget) surelyInside(cx, cy float64) bool {
	dx, dy := cx-tg.nx, cy-tg.ny
	// c′ = (c − n)/σ
	px := float64(dx*tg.ix) - float64(dy*tg.iy)
	py := float64(dx*tg.iy) + float64(dy*tg.ix)
	if px < -1.3 || px > 0.3 || py < -0.7 || py > 0.7 {
		return false
	}
	// Push c′ 8% further out from a point inside both, then test.
	return mbInMain(float64((px+0.2)*1.08)-0.2, float64(py*1.08))
}
