package pixel

import (
	"fmt"
	"math"
	"strconv"
)

// ---------------------------------------------------------------------------------------
// /pixel zeta: the Riemann zeta function on the critical line. A bright head traces the value
// of ζ(½ + it) in the complex plane as t climbs: each pass sets out from ζ(½) = −1.4604 on the
// negative real axis, swings round, and then loop after loop, each wider than the last, it
// runs back through the origin, exactly through it, at every nontrivial zero — t = 14.1347,
// 21.0220, 25.0109, 30.4249, 32.9351, … — where the little target at the origin flashes and a
// ripple steps outward. Its trail fades from amber through rose to violet, and behind it a
// faint long exposure of the pass so far builds up the rosette of loops. A faint phasor joins
// the origin to the head, so you can watch |ζ| shrink to nothing at each zero. Small gold
// ticks mark the positive real axis where the curve has lately crossed it, fading a few loops
// later: Gram points. Along the bottom an oscilloscope sweeps out Hardy's Z(t), the same
// function made real, crossing its baseline at the same zeros. After the 29th zero
// (t = 98.83) the picture slowly dissolves and the head sets out from ζ(½) again. A fresh
// scene opens mid-pass (t ≈ 45.5, eight loops drawn) so the rosette is there from the start.
//
// At rest the head glides, a zero every eleven seconds or so, a whole pass in about five
// minutes; typing hurries it along. The head's pace follows the curve's length, not t, so it
// never races round the big loops. Enter looks ahead: the way from the head to the next zero
// lights up, running ahead along the curve into the origin, which pulses, and on the
// oscilloscope the stretch of Z(t) to that crossing is drawn in and marked — for two seconds,
// then it fades and the head carries on. The readout is "ζ(½+it) · t = 33.70", "zero #6 · t =
// 37.586" as one is passed, and "next zero · t = 37.586" on Enter.
//
// What it gets right (the tests check each):
//   - Riemann's 1859 paper "Ueber die Anzahl der Primzahlen unter einer gegebenen Grösse"
//     continued ζ(s) = Σ n^{−s} to the whole complex plane (bar a pole at s = 1), tied its zeros
//     to the primes, and guessed that the nontrivial ones all lie on the critical line Re s = ½.
//     That is the Riemann Hypothesis: still unproven, one of the Clay Institute's seven
//     Millennium Prize problems (2000), with a million dollars for a proof.
//   - ζ is computed here by Euler–Maclaurin summation, to ~10⁻¹⁰: ζ(½) = −1.4603545…,
//     ζ(2) = π²/6, ζ(0) = −½. The zeros are found by bisection on Hardy's Z(t) and agree with
//     the published ones (14.134725…, 21.022040…, 25.010858…, …, 98.831194…) to 10⁻⁹; there are
//     29 with 0 < t < 100, matching the Riemann–von Mangoldt count N(T) = θ(T)/π + 1 + S(T).
//   - Hardy's Z(t) = e^{iθ(t)} ζ(½+it) is real, with |Z(t)| = |ζ(½+it)|, where θ(t) =
//     arg Γ(¼ + it/2) − (t/2) ln π is the Riemann–Siegel theta function (from Stirling's series
//     here). So the zeros on the line are exactly Z's sign changes; Hardy proved in 1914 that
//     there are infinitely many. Riemann's own unpublished way of computing Z, found in his
//     papers by Siegel (1932), is the Riemann–Siegel formula Z(t) = 2 Σ_{n ≤ √(t/2π)} n^{−½}
//     cos(θ(t) − t ln n) + R(t); a test checks the curve against it.
//   - ζ(½+it) = Z(t) e^{−iθ(t)} is real only where Z = 0 or θ(t) is a multiple of π (a Gram
//     point g_n, θ(g_n) = nπ; g₀ = 17.8456): so away from the origin the curve meets the real
//     axis only at Gram points. Gram's law, (−1)ⁿ Z(g_n) > 0, holds for every Gram point here
//     (it first fails at g₁₂₆ ≈ 282.5), so every crossing is on the positive side.
//   - The aspect is true (a circle in the ζ-plane is drawn round) and the scale is fixed for
//     the whole pass, so the loops really do grow; the average of ζ(½+it) over t is 1, which is
//     why the rosette leans right of the origin.
//
// Liberties taken: the head's pace (arc length plus a little t) is for looks, as are the
// colours; the oscilloscope's sweep is ~20 units of t, its height a signed power of Z (so
// the early, small swings still show; the zeros stay put); the run stops after 29 zeros.

const (
	zetaToast    = "✦ zeta · ζ(½+it) through its zeros · typing hurries it · Enter looks ahead"
	zetaAnimated = false
)

// zetaBio is stateless: the picture is a function of the clock (distance typed and idle
// drift) over a curve computed once for the package (zetaData).
type zetaBio struct{}

const (
	zetaRestRate = 0.11 // pace units a tick at rest (drift grows by warpIdleDrift a tick)
	zetaTypeRate = 0.10 // pace units per unit typed (pos grows by vel, up to MaxVel, a tick)
	zetaFadeS    = 7.0  // the dissolve after the last zero, in pace units
	zetaOpenT    = 45.5 // a fresh scene opens here, eight loops drawn, the ninth zero ahead
	zetaTrailS   = 9.0  // the bright trail's length, in pace units
	zetaFlashS   = 2.4  // how long (pace units) the origin flashes after a zero
	zetaEaseS    = 1.2  // a new pass's head eases in over this
)

// zetaNow is where the scene is on its loop.
type zetaNow struct {
	c     *zetaCurve
	u     float64   // the pace clock within the cycle
	end   float64   // u at the last zero, where the pass ends and the dissolve begins
	head  zetaPoint // the head (at the last zero during the dissolve)
	hi    int       // the vertex at or before the head
	fade  float64   // 0 during a pass; 0 → 1 over the dissolve
	ease  float64   // 0 → 1 as a new pass's head eases in
	zeros int       // zeros passed this pass
	pass  float64   // which pass this is (the clock's whole cycles)
}

// zetaOpenAt is the t this showing opens at (variety): zetaOpenT at seed 0, with the ninth
// zero ahead; otherwise partway between two zeros, from the fourth ahead to the twentieth,
// so a showing may open with a few loops drawn or with most of the rosette there.
func zetaOpenAt(st ambientState, c *zetaCurve) float64 {
	if st.seed == 0 {
		return zetaOpenT
	}
	k := 3 + st.pick(0x7F01, 0, 17)
	return c.zeros[k-1] + float64((c.zeros[k]-c.zeros[k-1])*(0.35+float64(0.25*(st.vary(0x7F02, 0)+1))))
}

func zetaAt(st ambientState) zetaNow {
	c := zetaData()
	last := c.zeroAt[len(c.zeroAt)-1]
	end := c.pts[last].s
	open := c.pts[c.atT(zetaOpenAt(st, c))].s
	clock := open + float64(st.drift*(zetaRestRate/warpIdleDrift)) + float64(st.pos*zetaTypeRate)
	n := zetaNow{c: c, end: end, u: wrapModF(clock, end+zetaFadeS)}
	n.pass = math.Round((clock - n.u) / (end + zetaFadeS))
	if n.u >= end {
		n.fade = clampF((n.u-end)/zetaFadeS, 0, 1)
		n.hi, n.head = last, c.pts[last]
	} else {
		n.hi, _, n.head = c.atS(n.u)
	}
	n.ease = smoothstep(0, zetaEaseS, n.u)
	n.zeros = c.zerosBefore(n.head.t)
	return n
}

// lastZero is the most recent zero passed (index into c.zeros) and how far behind the head it
// is in pace units; ok is false before the first.
func (n zetaNow) lastZero() (k int, behind float64, ok bool) {
	if n.zeros == 0 {
		return 0, 0, false
	}
	k = n.zeros - 1
	return k, n.u - n.c.pts[n.c.zeroAt[k]].s, true
}

// nextZero is the next zero ahead of the head; ok is false after the last.
func (n zetaNow) nextZero() (k int, ok bool) {
	if n.fade > 0 || n.zeros >= len(n.c.zeros) {
		return 0, false
	}
	return n.zeros, true
}

// target is Enter's zero: the next one ahead of the head when Enter came (so it holds still
// as the head, boosted by the send, hurries towards it), while the event lasts and until the
// head reaches it.
func (n zetaNow) target(st ambientState) (k int, ok bool) {
	k, aimed := n.aim(st)
	if !aimed || k < n.zeros || n.fade > 0 {
		return 0, false
	}
	return k, true
}

// aim is the zero ahead of the head when Enter came, in this pass; aimed is false while no
// Enter is under way, or when it came with no zero ahead (in the dissolve) or in the last pass.
func (n zetaNow) aim(st ambientState) (k int, aimed bool) {
	if st.event <= 0 {
		return 0, false
	}
	then := st
	then.pos = st.eventPos
	then.drift = st.drift - float64(float64(st.eventAge())*warpIdleDrift)
	was := zetaAt(then)
	k, aimed = was.nextZero()
	return k, aimed && was.pass == n.pass
}

// flash is the origin's flash after a zero, 1 → 0.
func (n zetaNow) flash() float64 {
	_, behind, ok := n.lastZero()
	if !ok || behind < 0 || behind > zetaFlashS {
		return 0
	}
	return 1 - smoothstep(0, zetaFlashS, behind)
}

func (s *zetaBio) advance(st ambientState, tick int) {}

func (s *zetaBio) send(st ambientState, tick int) {}

func (s *zetaBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawZeta(c, an, st)
}

func (s *zetaBio) readout(st ambientState, tick int) string {
	n := zetaAt(st)
	if k, ok := n.target(st); ok {
		return "next zero · t = " + strconv.FormatFloat(n.c.zeros[k], 'f', 3, 64)
	}
	if k, behind, ok := n.lastZero(); ok && behind <= zetaFlashS*1.6 {
		return fmt.Sprintf("zero #%d · t = %.3f", k+1, n.c.zeros[k])
	}
	if n.fade > 0 {
		return fmt.Sprintf("%d zeros · t < 100", len(n.c.zeros))
	}
	return "ζ(½+it) · t = " + strconv.FormatFloat(n.head.t, 'f', 2, 64)
}
