package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel mandelbrot: an endless dive into the Mandelbrot set. It opens on the whole set and
// flies down into Seahorse Valley, the cleft between the main cardioid and the period-2
// disc, turning slowly as it goes: past the valley's walls, the seahorses with their curled
// tails, the spirals inside the spirals, six and a half powers of ten down to a minibrot —
// a tiny copy of the whole set, period 25. The filaments round it fall away and the minibrot,
// now the whole set again, carries the dive back to where it started, so it never ends.
//
// Typing dives (a loop every ~2,400 dots typed, about 800 keystrokes; flat out about 90 s);
// at rest it creeps on by itself (a loop every ~8 minutes). Enter picks the point of the set
// nearest the middle of the view (inside it if it can) and blooms that c's Julia set out
// from it over the dive, holds it for a few seconds, and lets it fade back. The readout is the zoom and where you are ("×3.2e4 · seahorse tails"), and
// during Enter the c whose Julia set is showing.
//
// What it gets right:
//   - The set is the c for which z ← z² + c, from z = 0, stays bounded. Once |z| > 2 the
//     orbit is certain to escape (for |c| ≤ 2; and |c| > 2 escapes at once), so 2 is the
//     escape radius; the scene follows orbits on to |z| = 256 so its smooth colouring is
//     accurate. A point that hasn't escaped is in the set when its orbit settles onto an
//     attracting cycle (Brent's periodicity check); one still undecided at the step cap is
//     drawn as the boundary it is within a hair of.
//   - Colour is the smooth (normalised) escape count ν = n + 1 − log₂(ln|zₙ|), continuous
//     across the steps where the integer count n jumps; its level curves are the set's
//     equipotentials (ν is, to within a constant, −log₂ of the Green's function, the
//     potential of the charged set). Brightness is the distance estimate
//     d ≈ |zₙ|·ln|zₙ| / |dzₙ/dc| (half the usual estimate), which the Koebe ¼ theorem puts
//     within a factor of 2 either side of the true distance to the set; measured in dots,
//     the set's dust is where the boundary passes within half a dot.
//   - The main cardioid (the c with an attracting fixed point) and the period-2 disc,
//     |c + 1| ≤ ¼, are skipped exactly without iterating.
//   - The minibrot is real: its nucleus n ≈ −0.7472175904 + 0.1834834814i is where the
//     critical orbit returns exactly to 0 after 25 steps (found by Newton's method), and it
//     is an almost exact affine copy of the set, M′ ≈ n + σ·M with σ ≈ 2.613·10⁻⁷ at 7.4°.
//     σ is fitted so the copy's period-50 disc lands on the minibrot's (as the set's
//     period-2 disc), and the copy's period-75 and period-100 bulbs then land within 0.3% of
//     σ of the minibrot's. The dive is the logarithmic spiral T^u(c) = F + σ^u(c − F) about
//     the fixed point F of T(c) = n + σc, which carries the opening view exactly onto the
//     same view of the minibrot: that is why it loops. Minibrots like this fill the
//     boundary everywhere (the set is self-similar in this sense, though no part is an
//     exact copy).
//   - Julia sets and the Mandelbrot set: c is in M exactly when its Julia set Jc is
//     connected (otherwise Jc is a Cantor dust); inside the main cardioid Jc is a quasicircle,
//     in the period-2 disc it is the basilica. Near a boundary point, Jc tends to look like M
//     looks near c — seahorses for a c in Seahorse Valley. Tan Lei proved it for Misiurewicz
//     points (asymptotically, Jc magnified at c and M magnified at c converge to the same
//     shape); for other boundary points it is a strong resemblance, not a theorem.
//
// What it stylises: the set's interior is left dark; each frame's colour ramp is equalised
// to the ν in view, so the bands stay balanced at every depth; the hand-over from minibrot to
// whole set is a dissolve over the filaments, which the copy doesn't share; the Julia set is
// shown at its own scale, framed like the opening view.
//
// Arithmetic: bio_mandelbrot_math.go (written so native and WebAssembly builds iterate to the
// bit), the dive in bio_mandelbrot_dive.go, the adaptive field in bio_mandelbrot_field.go,
// and the painting in bio_mandelbrot_draw.go.

const (
	mandelbrotToast    = "✦ mandelbrot · typing dives into seahorse valley · Enter blooms a Julia set"
	mandelbrotAnimated = false

	mbTypeLoop = 2400.0 // dots typed per loop of the dive…
	mbIdleLoop = 160.0  // …or units of idle drift (0.04 a tick: about 8 minutes)
	mbOpenP    = 0.9668 // where a fresh clock opens (loop time): u ≈ 0.015, just into the dive, on the whole set

	// The hand-over to the whole set: from mbSeamA the deep view dissolves into the view
	// of the set itself (zoomed out by the same factor), done by mbSeamB.
	mbSeamA = 0.83
	mbSeamB = 0.92

	// Enter: the Julia set blooms (ticks), holds, and fades.
	mbJuliaIn   = 8
	mbJuliaHold = 34
	mbJuliaOut  = 14
	mbJuliaEnd  = mbJuliaIn + mbJuliaHold + mbJuliaOut
)

// mbSeahorse is the dive's minibrot (the constants from Newton's method and the copy's fit).
var mbSeahorse = mbTarget{
	name:   "seahorse valley",
	period: 25,
	nx:     -0.74721759042906832, ny: 0.1834834814121058,
	sx: 2.5916595602915038e-07, sy: 3.3501055068940744e-08,
	ix: 3795117.3165481607, iy: -490575.36785607022,
	fx: -0.74721779022937218, fy: 0.18348350393219917,
	lnSize: -15.157511552680042,
	turn:   0.12855202897487841 + 2*math.Pi, // arg σ and one whole turn, anticlockwise
	readouts: []mbPlace{
		{-99, "the whole set"},
		{0.45, "seahorse valley"},
		{1.5, "the valley walls"},
		{2.3, "seahorses"},
		{3.2, "seahorse tails"},
		{4.2, "spirals in spirals"},
		{5.2, "a minibrot"},
	},
}

// mbClock is how far through the loop the dive is (0 … 1): the loop's time, paced by
// mbPace.
func mbClock(st ambientState) float64 {
	return mbPace(wrapModF(float64(st.pos/mbTypeLoop)+float64(st.drift/mbIdleLoop)+mbOpenP, 1))
}

// mbPace turns the loop's time p into the dive's place u, lingering where the spirals are
// big enough to read at terminal resolution (the seahorses and their tails, about ×10²–×10⁴,
// where the dive goes at 0.6× speed) and hurrying through the finest tangle just before the
// minibrot (1.4×). The warp is smooth and periodic, so the loop stays seamless
// and the zoom never jerks: u = p − a·sin 2π(p − p0) / 2π.
func mbPace(p float64) float64 {
	sn, _ := mbSinCos(float64(mbTwoPi * (p - mbPaceAt)))
	return wrapModF(p-float64(float64(mbPaceAmp*sn)/mbTwoPi), 1)
}

const (
	mbPaceAt  = 0.33 // the slowest place (the fastest is half a loop on)
	mbPaceAmp = 0.4  // 0.6× speed there, 1.4× opposite
)

// mandelbrotBio remembers Enter's Julia set and the fields last drawn (a memo: drawing the
// same state twice draws the same frame, computed once).
type mandelbrotBio struct {
	julia mbJulia
	memo  mbMemo
}

// mbJulia is Enter's Julia set: its c and how many ticks since it was asked for.
type mbJulia struct {
	on     bool
	cx, cy float64
	age    int
}

func (s *mandelbrotBio) advance(st ambientState, tick int) {
	if s.julia.on {
		s.julia.age++
		if s.julia.age >= mbJuliaEnd {
			s.julia = mbJulia{}
		}
	}
}

// send is Enter: the Julia set of the point of the set nearest the middle of the view.
func (s *mandelbrotBio) send(st ambientState, tick int) {
	cx, cy := mbCentre(st)
	s.julia = mbJulia{on: true, cx: cx, cy: cy}
}

// activeJulia is the Julia set to show: the one Enter asked for, or — when the frame comes
// with an event but no send (a preview) — one made up from the event.
func (s *mandelbrotBio) activeJulia(st ambientState) (mbJulia, bool) {
	if s.julia.on {
		return s.julia, true
	}
	if st.event > 0 {
		cx, cy := mbCentre(st)
		return mbJulia{on: true, cx: cx, cy: cy, age: st.eventAge()}, true
	}
	return mbJulia{}, false
}

// mbCentre is the point whose Julia set Enter blooms: the point of the set nearest the middle
// of the view, searched for along a spiral out to 60 dots (as the view is drawn 200 dots
// across) — a point in the set, whose Julia set is connected, if there is one, else the
// nearest within a third of a dot of it; the dive's minibrot if there is neither. Near the
// boundary is where a Julia set looks like the set around its c.
func mbCentre(st ambientState) (float64, float64) {
	u := mbShownU(mbClock(st))
	v := mbSeahorse.view(mbFrame{hx: 100, hy: 100}, u)
	unit := v.unit()
	e := math.Min(float64(unit*1e-3), 1e-10)
	const tries = 400
	nearX, nearY, near := 0.0, 0.0, false
	for k := 0; k < tries; k++ {
		r := float64(60 * math.Sqrt(float64(k)/tries))
		sn, cs := mbSinCos(float64(float64(k) * 2.399963229728653)) // the golden angle
		cx, cy := v.at(float64(r*cs), float64(r*sn))
		p := mbIterate(cx, cy, mbCap(u)+300, float64(e*e))
		if p.inside {
			return cx, cy
		}
		if !near && p.de < float64(unit/3) {
			nearX, nearY, near = cx, cy, true
		}
	}
	if near {
		return nearX, nearY
	}
	return mbSeahorse.nx, mbSeahorse.ny
}

// mbShownU is the dive's place that is mostly on screen at u: past the middle of the
// hand-over, the whole set (u − 1).
func mbShownU(u float64) float64 {
	if u >= (mbSeamA+mbSeamB)/2 {
		return u - 1
	}
	return u
}

func (s *mandelbrotBio) readout(st ambientState, tick int) string {
	if j, ok := s.activeJulia(st); ok && j.age < mbJuliaIn+mbJuliaHold {
		return "julia · " + mbComplex(j.cx, j.cy)
	}
	u := mbClock(st)
	if u >= mbSeamB {
		return "×1 · the whole set again"
	}
	depth := float64(-u*mbSeahorse.lnSize) / math.Ln10
	name := ""
	for _, p := range mbSeahorse.readouts {
		if depth >= p.depth {
			name = p.name
		}
	}
	return mbZoomText(depth) + " · " + name
}

// mbZoomText writes a magnification: "×1", "×42", "×3.2e5".
func mbZoomText(depth float64) string {
	if depth < 2 {
		return fmt.Sprintf("×%.0f", mbExp(float64(depth*math.Ln10)))
	}
	e := math.Floor(depth)
	m := mbExp(float64((depth - e) * math.Ln10))
	if m >= 9.95 {
		m, e = 1, e+1
	}
	return fmt.Sprintf("×%.1fe%.0f", m, e)
}

// mbComplex writes c as "−0.7472+0.1835i".
func mbComplex(x, y float64) string {
	sign := "+"
	if y < 0 {
		sign, y = "−", -y
	}
	re := fmt.Sprintf("%.4f", x)
	if x < 0 {
		re = "−" + fmt.Sprintf("%.4f", -x)
	}
	return re + sign + fmt.Sprintf("%.4fi", y)
}

func (s *mandelbrotBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawMandelbrot(c, an, st, s)
}
