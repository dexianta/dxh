package pixel

import (
	"fmt"
	"math"
	"strings"
)

// ---------------------------------------------------------------------------------------
// /pixel primes: the Ulam spiral. The whole numbers are written out on a square spiral from
// the centre — 1, then 2 to its right, turning anticlockwise — and the primes light up. They
// crowd onto diagonal lines: the mystery Ulam found in 1963.
//
// Each loop opens on Ulam's own doodle, the first numbers written out in digits with the
// primes boxed. As it grows the view pulls back, a whole pitch at a time (12 dots a number,
// then 4 — beads on the faint spiral path — then 2, then 1), easing the zoom over the last
// sixth of each stage's rings (never more than about 9% a tick, even typing flat out),
// until every number is one braille dot and the spiral fills the open space: about 15,000
// numbers in the TUI's right-hand column, 23,000 in the gallery. It rests there whole, then
// winds back in to a single number at that same scale (the view holding still), and grows
// again. Every other loop starts from 41 instead of 1, and there one unbroken diagonal of
// 40 primes runs through the centre: Euler's n² + n + 41. Rays shorter than 8 numbers are
// never coloured as rich, so the gold reads as a few long lines. Primes on the diagonals richest in primes are gold (with a faint glow along
// the diagonal and slow sparkles drifting out along it), on rich ones amber; twin primes are
// teal; plain primes cool from pale at the dense middle to slate at the rim; the perfect
// squares, never prime, mark the spiral's corner diagonal with a faint line.
//
// Typing grows it (a loop every ~3,600 dots typed, about 1,200 keystrokes), each number
// landing with a glow; at rest it grows by itself, about a number a second at first (a loop
// every ~12 minutes). Enter sends a rose glint out from the inner end of the densest
// diagonal in view (Euler's, from 41), re-inking its primes — their boxes in the doodle, a
// fine thread between the beads, the dots themselves later — chosen once as it fires and
// kept for the event's two seconds, while the readout names its polynomial: "n² + n + 41 ·
// 58 of 74 prime", or "n² + n + 41 · 40 in a row". Otherwise the readout is the
// prime-counting function for the numbers on show: "π(14,641) = 1,715".
//
// What it gets right:
//   - Ulam, doodling through a long, dull talk at a meeting in 1963, wrote the integers on a
//     square spiral and circled the primes, and saw them line up along diagonals (Gardner's
//     Scientific American column, March 1964, made the picture famous).
//   - Along any diagonal a step crosses one more ring on each of two sides, so the numbers
//     there follow a quadratic, 4j² + bj + c — which is n² + n + C or n² + C taken at every
//     other n. A diagonal is rich in primes when its polynomial escapes divisibility by the
//     small primes; the Hardy–Littlewood conjecture F (1923) predicts each such polynomial's
//     prime density from exactly that, and the gold diagonals are its rich polynomials
//     (here measured: at least 2.1 times the primes that as many odd numbers of the same
//     size would hold).
//   - Parity alternates like a chessboard (each step along the spiral changes x + y by
//     one), so primes past 2 sit only on one colour, and each diagonal keeps one parity.
//   - Euler (1772): n² + n + 41 is prime for n = 0 … 39, and at n = 40 it is 41². On the
//     spiral from 41 its values are the main diagonal, the 40 primes unbroken from
//     (−19, −19) to (20, 20) and 41² just past the end; on Ulam's spiral from 1 its values
//     from n = 40 on run along x − y = ±40, the two richest diagonals in view.
//   - Twin primes are pairs p, p + 2 (11 and 13, 17 and 19, …); whether there are
//     infinitely many is still open.
//   - Past its unbroken run Euler's polynomial stays rich: 581 of its first 1,000 values
//     are prime, the kind of excess conjecture F quantifies.
//   - The prime number theorem, π(n) ~ n / ln n: primes thin out slowly outward — about one
//     number in four near the centre, one in ten at the rim. π is counted exactly, by a
//     sieve of Eratosthenes over the numbers on show (all integer arithmetic).
//   - The squares sit on the corners: (2k + 1)² at (k, −k) and (2k)² at (1 − k, k).
//   - (The arithmetic here — numbering, π, twins, parity, Euler's run and its 581, the
//     rich diagonals — is checked in bio_primes_test.go; the history is from the sources.)
//
// What it stylises: dots are a touch taller than wide, so the square spiral is a little tall;
// a braille cell shows one colour, so at a dot a number the eight numbers in a cell share
// one, and a gold diagonal's colour spreads to the primes beside it; the pitch changes pass
// through in-between scales for a moment, as a camera pulling back would.

const (
	primesToast    = "✦ primes · typing grows Ulam's spiral · Enter traces the densest diagonal"
	primesAnimated = false

	primesTypeLoop = 3600.0 // dots typed per loop…
	primesIdleLoop = 240.0  // …or units of idle drift (0.04 a tick: 12 minutes)
	primesOpen     = 0.335  // where a fresh clock opens: Ulam's spiral, already well grown

	prGrowEnd = 0.84 // the loop grows until here…
	prHoldEnd = 0.93 // …rests whole until here, then winds back in
)

// primesBio keeps the spirals it has drawn (the sieve and rays for a window size) and the
// last window size it was drawn at, which the readout and Enter's polynomial are counted in.
type primesBio struct {
	spirals [2]*prSpiral // from 1 and from 41
	rf      int          // the full spiral's half-side at the last drawn size

	// Enter's moment, pinned when it fires, so the diagonal it picked stays the one traced
	// while the idle clock runs on under it.
	evPos, evDrift float64
	evSet          bool
	// The diagonal last picked, kept so frames and readouts don't re-rank every ray.
	pick struct {
		sp   *prSpiral
		n    int
		seed float64
		g    *prGroup
	}
}

// primesLoop is where the clock is in the loop (0 … 1) and which loop it is (0: the spiral
// from 1, 1: from 41). Variety: a showing may open on the spiral from 41 instead, a little
// less or more grown.
func primesLoop(st ambientState) (phase float64, loop int) {
	t := float64(st.pos/primesTypeLoop) + float64(st.drift/primesIdleLoop) + primesOpenAt(st)
	f := math.Floor(t)
	return t - f, int(wrapModF(f+float64(st.pick(0x4C01, 0, 2)), 2))
}

// primesOpenAt is where this showing's clock opens: primesOpen at seed 0, otherwise up to
// 0.06 of a loop either side (still well grown, well short of full).
func primesOpenAt(st ambientState) float64 {
	if st.seed == 0 {
		return primesOpen
	}
	return primesOpen + float64(0.06*st.vary(0x4C02, 0))
}

// primesStart is the number at the centre: 1 (Ulam) on even loops, 41 (Euler) on odd ones.
func primesStart(loop int) int {
	if loop == 1 {
		return 41
	}
	return 1
}

// prGrowth is how far grown the spiral is, in rings (0 … rf): it grows at an even number of
// rings, rests whole, and winds back in, faster.
func prGrowth(phase float64, rf int) float64 {
	var w float64
	switch {
	case phase < prGrowEnd:
		w = phase / prGrowEnd
	case phase < prHoldEnd:
		w = 1
	default:
		w = 1 - smoothstep(0, 1, (phase-prHoldEnd)/(1-prHoldEnd))
	}
	return float64(w * float64(rf))
}

// prPlaced is how many numbers are on the spiral at a growth of g rings.
func prPlaced(g float64) int {
	d := float64(2*g) + 1
	return max(1, int(float64(d*d)))
}

// prRate is how many loop-phase units the clock moves in a tick at the current pace.
func prRate(st ambientState) float64 {
	return float64(st.vel/primesTypeLoop) + float64(warpIdleDrift/primesIdleLoop)
}

func (s *primesBio) spiral(rf, start int) *prSpiral {
	i := 0
	if start != 1 {
		i = 1
	}
	if sp := s.spirals[i]; sp != nil && sp.rf == rf && sp.start == start {
		return sp
	}
	sp := newPrSpiral(rf, start)
	s.spirals[i] = sp
	return sp
}

// size is the full spiral's half-side for readouts made away from a frame: the last size
// drawn, or the TUI column's.
func (s *primesBio) size() int {
	if s.rf > 0 {
		return s.rf
	}
	return 60
}

func (s *primesBio) advance(st ambientState, tick int) {}

// send is Enter: it pins the moment, so the diagonal is chosen once for the whole event.
func (s *primesBio) send(st ambientState, tick int) {
	s.evPos, s.evDrift, s.evSet = st.eventPos, st.drift, true
}

func (s *primesBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawPrimes(c, s.frame(an, st), st)
}

func (s *primesBio) readout(st ambientState, tick int) string {
	rf := s.size()
	phase, loop := primesLoop(st)
	start := primesStart(loop)
	sp := s.spiral(rf, start)
	n := prPlaced(prGrowth(phase, rf))
	if st.event > 0 {
		if g := s.enterGroup(sp, st); g != nil {
			return g.readout(sp, n)
		}
	}
	last := n + start - 1
	if start == 1 {
		return fmt.Sprintf("π(%s) = %s", prComma(last), prComma(sp.sieve.count(last)))
	}
	return fmt.Sprintf("%d … %s · %s primes", start, prComma(last), prComma(sp.sieve.count(last)-sp.sieve.count(start-1)))
}

// eventPhase is the loop phase when Enter fired (the glint stays on the diagonal it chose
// even as the spiral grows on under it): the drift pinned by send, or — for a state made
// without send — the live one.
func (s *primesBio) eventPhase(st ambientState) float64 {
	drift := st.drift
	if s.evSet && s.evPos == st.eventPos {
		drift = s.evDrift
	}
	t := float64(st.eventPos/primesTypeLoop) + float64(drift/primesIdleLoop) + primesOpenAt(st)
	return t - math.Floor(t)
}

// enterGroup is the diagonal Enter traces on spiral sp: the densest in view when it fired.
func (s *primesBio) enterGroup(sp *prSpiral, st ambientState) *prGroup {
	n := prPlaced(prGrowth(s.eventPhase(st), sp.rf))
	if p := &s.pick; p.sp == sp && p.n == n && p.seed == st.eventPos {
		return p.g
	}
	g := sp.enterGroup(n, st.eventPos, st.mix(7717))
	s.pick.sp, s.pick.n, s.pick.seed, s.pick.g = sp, n, st.eventPos, g
	return g
}

// prComma writes 16129 as "16,129".
func prComma(n int) string {
	s := fmt.Sprint(n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}
