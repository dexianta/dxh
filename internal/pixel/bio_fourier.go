package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel fourier: Fourier epicycles. A drawing — a hummingbird, a treble clef, a maple leaf,
// a seahorse, π — is taken apart by the discrete Fourier transform into rotating vectors, and
// put back together by spinning them: circles on circles, the largest first, each turning a
// whole number of times per loop, each centred on the rim of the one before. The tip of the
// chain draws the picture, and its glowing trail stays behind, fading slowly. When a drawing is
// done it lingers while the chain goes round again, then the chain folds back into its centre,
// the drawing fades, and a new chain unfurls to draw the next.
//
// The number of terms is the lesson. Each new drawing starts from one circle — the trail a
// plain ellipse — and gains terms as it draws, so the blob grows lumps, then corners, then the
// picture; at rest it settles on a moderate number (~40), its corners still rounded and
// rippling. Typing adds terms (and quickens the pen), up to 512 of the 1024: the picture
// sharpens until it is exact to well under a dot. Terms fade in, never pop. The readout is the
// drawing and the terms in use. Enter shows the skeleton: the arms of the eight largest terms light up, and the
// rough shape they alone draw (the path of the joint where they end) appears over the picture for a few seconds — most
// of a drawing is in its few largest terms; the readout gives their share of the energy.
//
// What it gets right:
//   - Joseph Fourier claimed in 1807 (his memoir on heat to the Paris Institute) that any
//     function can be written as a sum of sines and cosines, and published the theory in
//     "Théorie analytique de la chaleur" (1822). For a closed curve z(t) = x(t) + i·y(t) the
//     series is z(t) = Σ c_k e^{2πi·k·t}: each term a vector of length |c_k| turning k times per
//     loop (k < 0 turns the other way), starting at angle arg c_k. Chained tip to tail, their
//     sum at time t is the point z(t): that is why the tip reproduces the curve.
//   - The coefficients are the discrete Fourier transform of 1024 points evenly spaced along
//     the drawing's length, c_k = (1/N) Σ z_n e^{−2πi·k·n/N}, computed once with a radix-2
//     fast Fourier transform (the algorithm Cooley and Tukey published in 1965, and Gauss had
//     used unpublished around 1805 to interpolate asteroid orbits). With all 1024 terms the
//     chain passes through every sample exactly. The c_0 term is the drawing's centroid: the
//     chain's fixed origin.
//   - The terms are chained largest first, and the n in use are the n largest. By Parseval's
//     theorem the mean squared distance between the partial sum and the samples is the sum of
//     |c_k|² over the terms left out, so keeping the largest is the best any n terms can do,
//     and the error falls as n grows (the tests check both).
//   - Epicycles: Apollonius of Perga, Hipparchus (2nd century BC) and Ptolemy (Almagest,
//     ~AD 150) modelled the planets with circles riding on circles. Any closed path can be
//     drawn that way given enough of them: a Fourier series is exactly a chain of epicycles.
//   - Where the curve has a corner, the truncated series rounds it off and leaves ripples
//     beside it, fading as terms are added. Where a function jumps (here, the pen's velocity
//     at a corner) the partial sums overshoot by ~9% of the jump however many terms are used,
//     the overshoot only narrowing: the Gibbs phenomenon, found by Henry Wilbraham in 1848 and
//     again by J. Willard Gibbs in 1899 (the tests measure 8.9% on a square wave).
//
// Between pictures a varied showing (any seed but the classic 0) draws a doodle made up on the
// spot (bio_fourier_doodle.go): a scribble, a spiky star, a random walk or a tangle of loops.
//
// Liberties: the drawings are sampled evenly along their length, so the pen keeps a steady
// pace (a real series for a hand-drawn curve would follow the hand's speed); terms fade in by
// weight rather than appearing whole; and only the larger, slower circles are drawn — the
// hundreds of tiny ones still turn, inside the bright point of the pen.

const (
	fourierToast    = "✦ fourier · typing adds terms and the drawing sharpens · Enter shows the few largest circles"
	fourierAnimated = true // the chain turns on every tick, even at rest
)

const (
	fourierRate       = 1.0 / 300 // loops per tick at rest: ~36 s to draw a picture
	fourierBloom      = 0.08      // loops the new chain takes to unfurl before it starts to draw
	fourierLinger     = 0.6       // loops the finished drawing lingers, the chain going round again
	fourierRetract    = 24        // ticks the chain takes to fold back into its centre
	fourierFadeTicks  = 70        // ticks the last drawing takes to fade
	fourierEnterLen   = 34        // ticks Enter's skeleton shows (~4 s)
	fourierSkeleton   = 8         // the circles in the skeleton
	fourierOpenTicks  = 150       // a fresh scene opens this far into its first drawing
	fourierStartTerms = 3         // the handful of terms a new chain unfurls with

	fourierReshape       = 0.009 // the most a term fading in may move the drawing a tick at rest (shape units)
	fourierReshapeTyping = 0.010 // and the more it may while typing flat out
)

// fourierBio is the drawing under way and how far it has got.
type fourierBio struct {
	started  bool
	d        int     // the drawing
	phase    float64 // loops since it began to draw (negative while the chain unfurls)
	n        float64 // terms in use
	ticks    int     // ticks since the drawing began
	retract  int     // ticks into folding the chain away (0: not yet)
	speed    float64 // the pen's pace, eased (1 at rest)
	prev     int     // the last drawing, fading (−1: none)
	prevN    float64
	prevFade float64 // 1 → 0
	enter    int     // ticks since Enter (fourierEnterLen or more: none showing)
	seed     uint32  // the showing's seed: which drawing opens, and the order they come in

	// The drawing being traced and the one fading: one of the five pictures, or at a varied
	// seed a doodle (bio_fourier_doodle.go), every other drawing. While a doodle shows, d
	// stays on the last picture, for the next one to follow it.
	sh, prevSh *fourierShape
	doodle     bool // the drawing under way is a doodle
	doodles    int  // doodles begun this showing

	re, im, sre, sim []float64 // scratch for the curves
}

// ensure starts the classic scene (seed 0), if it hasn't started.
func (s *fourierBio) ensure() { s.ensureSeed(0) }

// ensureSeed starts the scene, if it hasn't started, for a showing with this seed.
func (s *fourierBio) ensureSeed(seed uint32) {
	if s.started {
		return
	}
	*s = fourierBio{started: true, prev: -1, speed: 1, enter: fourierEnterLen, phase: -fourierBloom, n: fourierStartTerms,
		seed: seed, d: fourierFirst(seed)}
	s.sh = &fourierShapes()[s.d]
	for i := 0; i < fourierOpenTicks; i++ {
		s.step(0)
	}
}

// shape is the drawing being traced; prevShape the one fading.
func (s *fourierBio) shape() *fourierShape {
	if s.sh != nil {
		return s.sh
	}
	return &fourierShapes()[s.d]
}

func (s *fourierBio) prevShape() *fourierShape {
	if s.prevSh != nil {
		return s.prevSh
	}
	return &fourierShapes()[s.prev]
}

// fourierFirst is the drawing a showing opens on (variety): the first at seed 0, else any.
func fourierFirst(seed uint32) int { return varyPick(seed, 0x6E01, 0, len(fourierShapes())) }

// fourierNext is the drawing after d: the next in the list at seed 0; otherwise the showing
// steps through the list by 1, 2, 3 or 4 (five drawings, so each stride still visits all).
func fourierNext(seed uint32, d int) int {
	n := len(fourierShapes())
	return (d + 1 + varyPick(seed, 0x6E02, 0, n-1)) % n
}

// fourierGain is how many terms to add in a tick: at rest a drawing gains them until it
// reaches its moderate idle count, and typing adds more, multiplying the count (each doubling,
// which is what the eye sees, takes as long). Either way the term fading in may move the
// drawing by at most a fraction of a dot a tick, so the long first terms come in slowly and
// the short later ones quickly: the picture flows from blob to drawing, never jumps.
func (sh *fourierShape) fourierGain(n, vel float64) float64 {
	want := float64(0.1*vel) + float64(float64(n*0.016)*vel)
	if n < sh.idle {
		want += 0.05 + float64(n*0.03)
	}
	r := min(int(n), len(sh.terms)-1)
	reach := fourierReshape + float64(fourierReshapeTyping*smoothstep(0, MaxVel*0.85, vel))
	gain := math.Min(want, reach/math.Max(sh.terms[r].amp, 1e-6))
	if n < sh.idle && n+gain > sh.idle && vel <= 0 {
		gain = sh.idle - n
	}
	return math.Max(0, gain)
}

// step moves the scene one tick on at throttle vel.
func (s *fourierBio) step(vel float64) {
	sh := s.shape()
	e := smoothstep(0, MaxVel*0.85, vel)
	s.speed += float64((1 + float64(1.2*e) - s.speed) * 0.12)
	s.ticks++
	s.phase += float64(fourierRate * s.speed)
	if s.phase > -fourierBloom/2 {
		s.n = math.Min(fourierMaxTerms, s.n+sh.fourierGain(s.n, vel))
	}
	if s.prev >= 0 {
		s.prevFade -= 1.0 / fourierFadeTicks
		if s.prevFade <= 0 {
			s.prev, s.prevFade = -1, 0
		}
	}
	if s.enter < fourierEnterLen {
		s.enter++
	}
	if s.phase >= 1+fourierLinger {
		s.retract++
	}
	if s.retract > fourierRetract {
		s.prev, s.prevN, s.prevFade, s.prevSh = s.d, s.n, 1, s.sh
		if s.seed != 0 && !s.doodle { // a varied showing doodles between pictures
			s.doodle, s.sh = true, fourierDoodle(s.seed, s.doodles)
			s.doodles++
		} else {
			s.doodle = false
			s.d = fourierNext(s.seed, s.d)
			s.sh = &fourierShapes()[s.d]
		}
		s.phase, s.n, s.ticks, s.retract = -fourierBloom, fourierStartTerms, 0, 0
	}
}

func (s *fourierBio) advance(st ambientState, tick int) {
	s.ensureSeed(st.seed)
	s.step(st.vel)
}

func (s *fourierBio) send(st ambientState, tick int) {
	s.ensureSeed(st.seed)
	s.enter = 0
}

// enterPhase is Enter's skeleton, 0 → 1 while it shows (−1: not showing). Enter's event on a
// scene that hasn't been sent to (a preview) shows it too.
func (s *fourierBio) enterPhase(st ambientState) float64 {
	if s.enter < fourierEnterLen {
		return float64(s.enter) / fourierEnterLen
	}
	if st.event > 0 {
		return st.eventPhase()
	}
	return -1
}

// grow is the chain's scale: unfurling from its centre, 1 while it draws, folding away.
func (s *fourierBio) grow() float64 {
	if s.retract > 0 {
		return 1 - smoothstep(0, fourierRetract, float64(s.retract))
	}
	return smoothstep(-fourierBloom, 0, s.phase)
}

func (s *fourierBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	s.ensureSeed(st.seed)
	drawFourier(c, an, st, s)
}

func (s *fourierBio) readout(st ambientState, tick int) string {
	s.ensureSeed(st.seed)
	sh := s.shape()
	if e := s.enterPhase(st); e >= 0 {
		return fmt.Sprintf("%d circles · %d%% of energy", fourierSkeleton, int(math.Round(100*sh.cum[fourierSkeleton])))
	}
	return sh.name + " · " + fourierTermCount(s.n)
}

// fourierTermCount reads a (fractional) number of terms: "1 term", "37 terms".
func fourierTermCount(n float64) string {
	k := max(1, int(math.Round(n)))
	if k == 1 {
		return "1 term"
	}
	return fmt.Sprintf("%d terms", k)
}
