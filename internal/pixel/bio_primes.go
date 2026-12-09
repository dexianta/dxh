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
// then 4 — beads on the faint spiral path — then 2, then 1), easing over one ring each time,
// until every number is one braille dot and the spiral fills the open space: about 15,000
// numbers in the TUI's right-hand column, 23,000 in the gallery. It rests there whole, then
// winds back in to a single number and grows again. Every other loop starts from 41 instead
// of 1, and there one unbroken diagonal of 40 primes runs through the centre: Euler's
// n² + n + 41. Primes on the diagonals richest in primes are gold (with a faint glow along
// the diagonal and slow sparkles drifting out along it), on rich ones amber; twin primes are
// teal; plain primes cool from pale at the dense middle to slate at the rim; the perfect
// squares, never prime, mark the spiral's corner diagonal with a faint line.
//
// Typing grows it (a loop every ~3,600 dots typed, about 1,200 keystrokes), each number
// landing with a glow and the pen haloed; at rest it grows by itself, about a number a second
// at first (a loop every ~12 minutes). Enter sends a rose glint out from the inner end of
// the densest diagonal in view (Euler's, from 41) and names its polynomial for the event's
// two seconds: "n² + n + 41 · 58 of 74 prime", or "n² + n + 41 · 40 in a row". Otherwise
// the readout is the prime-counting function for the numbers on show: "π(14,641) = 1,715".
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
//   - The prime number theorem, π(n) ~ n / ln n: primes thin out slowly outward — about one
//     number in four near the centre, one in ten at the rim. π is counted exactly, by a
//     sieve of Eratosthenes over the numbers on show (all integer arithmetic).
//   - The squares sit on the corners: (2k + 1)² at (k, −k) and (2k)² at (1 − k, k).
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
}

// primesLoop is where the clock is in the loop (0 … 1) and which loop it is.
func primesLoop(st ambientState) (phase float64, loop int) {
	t := float64(st.pos/primesTypeLoop) + float64(st.drift/primesIdleLoop) + primesOpen
	f := math.Floor(t)
	return t - f, int(wrapModF(f, 2))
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

// send is Enter: Motion's event and its surge are all the glint needs.
func (s *primesBio) send(st ambientState, tick int) {}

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
		if g := sp.enterGroup(prPlaced(prGrowth(prEventPhase(st), rf)), st.eventPos); g != nil {
			return g.readout(sp, n)
		}
	}
	last := n + start - 1
	if start == 1 {
		return fmt.Sprintf("π(%s) = %s", prComma(last), prComma(sp.sieve.count(last)))
	}
	return fmt.Sprintf("%d … %s · %s primes", start, prComma(last), prComma(sp.sieve.count(last)-sp.sieve.count(start-1)))
}

// prEventPhase is the loop phase when Enter fired (the glint stays on the diagonal it chose
// even as the spiral grows on under it).
func prEventPhase(st ambientState) float64 {
	t := float64(st.eventPos/primesTypeLoop) + float64(st.drift/primesIdleLoop) + primesOpen
	return t - math.Floor(t)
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
