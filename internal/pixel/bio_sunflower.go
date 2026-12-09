package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel sunflower: one big sunflower head, face on. Its disc florets sit where Vogel's model
// puts them, floret n at angle n·α and radius c·√n with α the golden angle, so the
// interlocking spirals of a real head appear by themselves: one family winding clockwise, the
// other anticlockwise, their counts consecutive Fibonacci numbers. Five arms of each of the
// two families in contact, evenly spread round, are drawn paler and fuller, so the spirals
// can be followed by eye.
// The disc shows the head in bloom: closed green buds at the centre, a ring of florets open
// and shedding pollen, a day older their stigmas curling orange, and outside them the
// ripening seeds, deep brown-black inside to warm brown at the rim. Thirty-four golden ray
// petals, each creased down the middle, lit along one side of its trough and slightly
// different from the next, overlap round the rim in the order they were made, green bracts
// peek between them, and where there is room the stem and a leaf hang below.
//
// At rest the petals stir and a few pollen grains drift. Typing grows the head: new florets
// are laid down at the centre and the receptacle widens, so the ring of open florets moves
// inwards, ripe seeds spread out behind it and the petals unfurl; the counts at the rim climb
// from 21/34 to 34/55, and on to 55/89 on a big screen (a full head holds as many florets
// as fit the room at a legible spacing: ~200 in the TUI's column, ~390 in the gallery, up to
// 1000 full screen). Enter detunes the golden angle to 360°·13/34 ≈ 137.65° for a few
// seconds and back: the seeds reflow, pivoting about the rim, and the 34 family straightens
// into 34 straight spokes with empty wedges between them — what happens to a plant that
// turns by a rational fraction of the circle, and why the golden angle packs best.
//
// What it gets right:
//   - φ = (1 + √5)/2 ≈ 1.6180339887; the golden angle α = 360°·(1 − 1/φ) = 360°/φ²
//     ≈ 137.5077640°, the smaller of the two arcs the golden ratio cuts the circle into.
//   - Vogel's model ("A better way to construct the sunflower head", Mathematical Biosciences
//     44, 1979): floret n at angle n·α and radius c·√n. The square root gives every floret
//     the same area, so the head is evenly packed from centre to rim.
//   - The spirals are parastichies: the lines joining each floret to its nearest neighbours,
//     which are florets n ± F with F a Fibonacci number. Which two families are in contact
//     depends on how far out you are: 8/13 near the centre, 13/21 from floret ~24, 21/34
//     from ~68, 34/55 from ~188 and 55/89 from ~509 (tested on the point set). Real heads
//     show 34/55 and 55/89 most often, and 89/144 on the biggest.
//   - Why Fibonacci: the turn per floret, α/360° = 2 − φ = [0; 2, 1, 1, 1, …] as a continued
//     fraction, is approximated best by 1/2, 1/3, 2/5, 3/8, 5/13, 8/21, 13/34, 21/55, …,
//     ratios of Fibonacci numbers, so after F_k steps a floret comes back nearly to where it
//     started (34 turns of α miss by −4.74°, 55 by +2.93°), and those near-returns are the
//     spirals. φ's continued fraction is all ones, the slowest-converging there is, which
//     makes it the "most irrational" number (Hurwitz): no fraction ever fits well, so no
//     straight spokes form at any radius and the gaps never line up. Any rational turn p/q
//     sends every q-th floret along the same ray, which is what Enter shows with 13/34.
//   - Growth runs the honest way: a capitulum lays its florets down centripetally, the oldest
//     at the rim and the youngest at the centre, and they open in the same order, in a ring
//     that moves inwards a few rows a day; the ray florets, outermost of all, open first. So
//     Vogel's n counts from the youngest floret at the centre outwards, each new floret takes
//     the next golden-angle turn, and the bracts and rays continue the same sequence outside
//     the disc.
//   - Alan Turing worked on phyllotaxis in his last years (1951–54), trying to derive the
//     Fibonacci patterns from his reaction–diffusion theory of morphogenesis, and wanted
//     sunflower heads counted; the Manchester "Turing's Sunflowers" citizen-science project
//     (2012, published 2016) counted hundreds and found mostly Fibonacci numbers, with a
//     minority of near misses.
//
// Liberties taken: in a real head every floret is laid down in the bud, weeks before the rays
// open, and the receptacle grows on while they ripen; here laying down and blooming run
// together as typing goes. A real head has hundreds to a couple of thousand florets; this one
// stops at what the room holds (at most 1000) so each still shows as a seed at terminal
// resolution. The detuned seeds are a what-if — the petals stay on the golden angle — and
// the head's colours, the light, the petals' flutter and the drifting pollen are for looks.

const (
	sunflowerToast    = "✦ sunflower · typing grows the head, florets opening rim to centre · Enter detunes the golden angle"
	sunflowerAnimated = false
)

const (
	sfGolden = 0.38196601125010515 // α in turns: 1 − 1/φ = 2 − φ (137.50776405°)
	sfDetune = 13.0 / 34.0         // Enter's rational turn: 137.64705882°, every 34th floret on one ray
	sfSpokes = 34

	sfSpacing    = 4.6    // the spacing between florets the head is sized for (dots): any closer and they blur
	sfStartShare = 0.4    // a fresh head has this share of its florets
	sfGrowPos    = 2600.0 // typing distance per e-fold of the growth still to come
	sfGalleryMax = 380.0  // the full head's florets in the gallery, for a readout before any frame

	// Enter's envelope, in ticks: ease off golden, hold the spokes, ease back.
	sfDetuneIn   = 14
	sfDetuneHold = 14
	sfDetuneOut  = 18
	sfDetuneEnd  = sfDetuneIn + sfDetuneHold + sfDetuneOut
)

// sfContactFrom lists where each pair of parastichy families becomes the pair in contact:
// from floret sfContactFrom[k].n outwards the nearest neighbours are n ± lo and n ± hi
// (checked against the point set in the tests).
var sfContactFrom = [...]struct {
	n      float64
	lo, hi int
}{{0, 5, 8}, {8, 8, 13}, {24, 13, 21}, {68, 21, 34}, {188, 34, 55}, {509, 55, 89}, {1361, 89, 144}}

// sfContactPair is the pair of parastichy families in contact at floret n.
func sfContactPair(n float64) (lo, hi int) {
	k := 0
	for k+1 < len(sfContactFrom) && n >= sfContactFrom[k+1].n {
		k++
	}
	return sfContactFrom[k].lo, sfContactFrom[k].hi
}

// sfWinding is the way the parastichy family F turns, followed outwards on the screen: "↻"
// clockwise or "↺" anticlockwise. F florets on, the angle has moved F·α, a whole number of
// turns plus a little: forwards (anticlockwise, as the angle runs) or backwards.
func sfWinding(f int) string {
	u := float64(float64(f) * sfGolden)
	if u-math.Round(u) < 0 {
		return "↻"
	}
	return "↺"
}

// sfMaxFor is how many florets a full-grown head of disc radius r (dots) holds: as many as
// fit at sfSpacing, so a bigger view shows a bigger, richer head.
func sfMaxFor(r float64) float64 {
	return clampF(math.Round(sq(1.905*r/sfSpacing)), 120, 1000)
}

func sq(x float64) float64 { return x * x }

// sfGrowth runs 0 → 1 as typing grows the head from a fresh one to its full size.
func sfGrowth(st ambientState) float64 {
	return 1 - math.Exp(-math.Max(st.pos, 0)/sfGrowPos)
}

// sfFlorets is how many florets the head has, of mmax when full grown.
func sfFlorets(st ambientState, mmax float64) float64 {
	return mmax * (sfStartShare + float64((1-sfStartShare)*sfGrowth(st)))
}

// sfEnvelope is how far Enter has detuned the angle, age ticks after it.
func sfEnvelope(age int) float64 {
	a := float64(age)
	switch {
	case age < 0:
		return 0
	case age < sfDetuneIn:
		return smoothstep(0, sfDetuneIn, a)
	case age < sfDetuneIn+sfDetuneHold:
		return 1
	case age < sfDetuneEnd:
		return 1 - smoothstep(sfDetuneIn+sfDetuneHold, sfDetuneEnd, a)
	}
	return 0
}

// sunflowerBio remembers Enter's detune (and keeps a scratch buffer for drawing).
type sunflowerBio struct {
	on    bool
	age   int     // ticks since the detune began
	owner []int16 // scratch: which petal or bract holds each dot
	seeds []sfSeed
	bins  []int32
	next  []int32
	mmax  float64 // the full head's florets in the last frame drawn, for the readout
}

// detuneAge is the age of the detune being shown, or -1: the one under way, else — for an
// Enter that came without a send (a preview) — one made up from the event.
func (s *sunflowerBio) detuneAge(st ambientState) int {
	if s.on {
		return s.age
	}
	if st.event > 0 {
		return st.eventAge()
	}
	return -1
}

// alpha is the turn per floret now, and how far off golden it is (0 … 1).
func (s *sunflowerBio) alpha(st ambientState) (turn, e float64) {
	e = sfEnvelope(s.detuneAge(st))
	return sfGolden + float64((sfDetune-sfGolden)*e), e
}

func (s *sunflowerBio) advance(st ambientState, tick int) {
	if !s.on {
		return
	}
	s.age++
	if s.age >= sfDetuneEnd {
		s.on, s.age = false, 0
	}
}

// send detunes the angle. If a detune is already under way it carries on from where it is:
// rising, it keeps rising; holding, it holds afresh; easing back, it turns round and rises
// again from the same angle.
func (s *sunflowerBio) send(st ambientState, tick int) {
	if !s.on {
		s.on, s.age = true, 0
		return
	}
	switch {
	case s.age < sfDetuneIn:
	case s.age < sfDetuneIn+sfDetuneHold:
		s.age = sfDetuneIn
	default:
		e := sfEnvelope(s.age)
		a := 0
		for a < sfDetuneIn && sfEnvelope(a) < e {
			a++
		}
		s.age = a
	}
}

func (s *sunflowerBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawSunflower(c, an, st, s)
}

func (s *sunflowerBio) readout(st ambientState, tick int) string {
	if age := s.detuneAge(st); age >= 0 && age < sfDetuneEnd {
		turn, _ := s.alpha(st)
		deg := 360 * turn
		switch {
		case age >= sfDetuneIn && age < sfDetuneIn+sfDetuneHold:
			return fmt.Sprintf("%.2f° · %d spokes", deg, sfSpokes)
		case age < sfDetuneIn:
			return fmt.Sprintf("%.3f° · detuning", deg)
		}
		return fmt.Sprintf("%.3f° · back to golden", deg)
	}
	mmax := s.mmax
	if mmax == 0 {
		mmax = sfGalleryMax
	}
	m := sfFlorets(st, mmax)
	lo, hi := sfContactPair(m)
	if st.vel > 0 {
		return fmt.Sprintf("%d florets · %d/%d", int(m), lo, hi)
	}
	return fmt.Sprintf("%d %s · %d %s · 137.508°", lo, sfWinding(lo), hi, sfWinding(hi))
}
