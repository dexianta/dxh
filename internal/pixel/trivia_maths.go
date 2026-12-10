package pixel

import "fmt"

// Trivia notes for the maths scenes (julia, apollonian, penrose, primes, sunflower, fourier, zeta, hopf, tesseract). Each function returns the note
// for an event on screen now ("" for none) and the scene's standing notes; see trivia.go.
//
// Trivia runs every frame, so these only read: no lazy set-up and no memo writes (fourier's
// ensure, primes' spiral and diagonal caches, apollonian's quadruple, hopf's pair-picking and
// the tesseract's polytope build are all left alone).

// --- julia ---------------------------------------------------------------------------------

const (
	juliaOrbitNote  = "The gold beads are the orbit of 0: 0, then c, then c² + c, and on. Where 0 ends up decides the whole picture: any cycle that attracts must pull 0 in."
	juliaEscapeNote = "The gold beads are the orbit of 0: 0, then c, then c² + c, and on. Here it flies off to infinity, so the set has no inside and falls to dust."
	juliaDustNote   = "Here c has left the Mandelbrot set, so 0's orbit escapes to infinity and the Julia set shatters into dust: infinitely many points, no two joined."
)

// juliaHoldNotes name each held set, by stop.
var juliaHoldNotes = [...]string{
	juCauliflower: "The cauliflower, c = 1/4, at the cusp of the Mandelbrot set's heart. Every point inside drifts towards 1/2, ever more slowly, and never quite gets there.",
	juSiegel:      "A Siegel disk: near its centre z² + c just turns points round, 0.618 of a turn a step, on closed curves (the rings). Siegel proved in 1942 such disks exist.",
	juSanMarco:    "San Marco, c = −3/4. Points inside creep towards −1/2, hopping from side to side each step, ever more slowly.",
	juBasilica:    "The basilica, c = −1: 0 goes to −1 and back to 0, a cycle of two. Every point inside falls into that rhythm, swapping between the two shades each step.",
	juAirplane:    "The airplane, c ≈ −1.755: 0 comes back to itself every three steps. It is the real root of the rabbit's equation, c³ + 2c² + c + 1 = 0.",
	juRabbit:      "The Douady rabbit, c ≈ −0.12 + 0.74i, named for Adrien Douady: 0 hops round a cycle of three, so the inside comes in three shades, a body and two ears.",
	juDendrite:    "The dendrite, c = i: 0 goes to i, −1 + i, −i, then bounces between −1 + i and −i for ever. The set has no inside at all, only branching filaments.",
}

var juliaNotes = []string{
	"The filled Julia set: the points z whose orbit under z ↦ z² + c stays bounded. Its edge, the Julia set proper, is where the map is chaotic.",
	"The little map in the corner is the Mandelbrot set, c the gold dot. For c inside it the Julia set is one connected piece; outside, it is dust.",
	"The faint lines outside are equipotentials: points on one line escape to infinity at the same rate, like contours of the field round a charged shape.",
	"Every Julia set of z² + c looks the same turned upside down, because z and −z land on the same point after one step.",
	"Gaston Julia and Pierre Fatou worked out how these sets behave around 1918, some sixty years before computers could draw them.",
}

func triviaJulia(mo *Motion, st ambientState) (event string, standing []string) {
	at := juWalk(juClock(st))
	it := &juLoop[at.item]
	if st.event > 0 {
		if !it.hold() && juDynamics(at.cx, at.cy, false).escaped {
			return juliaEscapeNote, juliaNotes
		}
		return juliaOrbitNote, juliaNotes
	}
	if it.hold() {
		return juliaHoldNotes[it.stop], juliaNotes
	}
	if juDynamics(at.cx, at.cy, false).escaped {
		return juliaDustNote, juliaNotes
	}
	return "", juliaNotes
}

// --- apollonian ----------------------------------------------------------------------------

const apollonianEnterNote = "In gold, the gap between three kissing circles; traced in light, the circle filling it. Descartes: their curvatures obey (a+b+c+d)² = 2(a²+b²+c²+d²)."

var apollonianNotes = []string{
	"Each number is a circle's curvature, 1 over its radius. Start from −1, 2, 2, 3 (the outer circle counts negative) and every circle's is a whole number.",
	"Descartes found the rule for four kissing circles in a 1643 letter to Princess Elisabeth of Bohemia; Soddy found it again in 1936 and wrote it as a poem.",
	"The dive loops: zoomed in 4,867 times and turned, the gasket looks exactly as it did. The curvatures grow 4,867-fold, but the picture repeats.",
	"The dust the circles never cover has dimension about 1.3057: more than a curve, less than an area.",
	"Apollonius of Perga asked, around 200 BC, for the circles touching three given ones. Answer him in every gap, for ever, and you get this gasket.",
}

func triviaApollonian(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		_, f := apClock(st)
		if _, ok := apEnterGapFor(st, apEventStart(st, f)); ok {
			return apollonianEnterNote, apollonianNotes
		}
	}
	return "", apollonianNotes
}

// --- penrose -------------------------------------------------------------------------------

const (
	penroseEnterNote = "The light runs along Penrose's matching arcs. Across every edge they join up, into closed rings round the centre and long winding worms."
	penroseSplitNote = "Behind the spreading ring each kite and dart has split into kites and darts 1.618 times smaller (the golden ratio). Four splits on, the picture repeats."

	// The split note shows while the hand-over ring is well out across the medallion — a
	// stretch of the time it is there (penFrontA to penFrontB), so other notes get a turn.
	penroseSplitFrom, penroseSplitTo = 0.55, 0.85
)

var penroseNotes = []string{
	"Kites and darts, Roger Penrose's tiles from 1974. They cover the whole plane, yet the pattern never repeats, however far you go.",
	"There are about 1.618 kites for every dart: the golden ratio. A ratio that isn't a fraction is one reason the pattern can never repeat.",
	"The tiling is five-fold symmetric about its centre, impossible for a repeating pattern. In 1982 Dan Shechtman found such order in an alloy: a quasicrystal.",
	"A kite and a dart make a rhombus that could tile like wallpaper. The matching arcs forbid it: join them across every edge and only Penrose tilings are left.",
	"Every patch you see turns up again, infinitely often, all across the plane, yet the whole never repeats.",
}

func triviaPenrose(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		return penroseEnterNote, penroseNotes
	}
	if f := wrapModF(penClock(st), 1); f >= penroseSplitFrom && f < penroseSplitTo {
		return penroseSplitNote, penroseNotes
	}
	return "", penroseNotes
}

// --- primes --------------------------------------------------------------------------------

const (
	primesEulerNote = "The glint runs along Euler's n² + n + 41, prime for every n from 0 to 39: forty primes in a row, down the middle of this spiral."
	primesRichNote  = "The glint runs along one of the diagonals richest in primes. Each diagonal follows a quadratic; some dodge small factors, so they hit many primes."
)

// primesCommon are the notes for either spiral.
var primesCommon = []string{
	"Ulam doodled this in 1963 through a dull talk: the numbers on a square spiral, the primes circled. They crowd onto diagonal lines.",
	"Teal marks twin primes, pairs two apart like 11 and 13 or 17 and 19. Whether there are infinitely many twins is still unknown.",
	"Primes thin out slowly as numbers grow: with the spiral full grown, about one number in four near the centre is prime, one in ten at the rim.",
	"Each step along the spiral swaps chessboard colour. Primes past 2 are odd, so they sit on one colour, and no diagonal mixes odd and even.",
}

// primesNotes are the notes for Ulam's spiral, from 1, and primesNotes41 those for the
// spiral from 41 (where the squares no longer line up on the corners).
var (
	primesNotes = append(append([]string(nil), primesCommon...),
		"The faint line out through the corners holds the perfect squares, 4, 9, 16, 25 and on, which are never prime.")
	primesNotes41 = append([]string{
		"This spiral starts from 41, not 1. Its middle diagonal is Euler's n² + n + 41: forty primes in a row, the run broken only by 41².",
	}, primesCommon...)
)

func triviaPrimes(mo *Motion, st ambientState) (event string, standing []string) {
	_, loop := primesLoop(st)
	standing = primesNotes
	if primesStart(loop) == 41 {
		standing = primesNotes41
	}
	if st.event > 0 {
		// No glint when no diagonal was long enough to trace (a spiral of a few numbers): the
		// diagonal the frame picked for this Enter, if it has picked one yet.
		if p := &mo.bio.primes.pick; p.sp != nil && p.seed == st.eventPos && p.g == nil {
			return "", standing
		}
		// From 41 the densest diagonal is Euler's, until the spiral winds back in.
		if primesStart(loop) == 41 && mo.bio.primes.eventPhase(st) < 0.9 {
			return primesEulerNote, standing
		}
		return primesRichNote, standing
	}
	return "", standing
}

// --- sunflower -----------------------------------------------------------------------------

const sunflowerDetuneNote = "What if each seed turned 13/34 of a circle, not the golden angle? Every 34th seed lines up: 34 spokes, with wasted space between them."

var sunflowerNotes = []string{
	"Each seed sits 137.5° round from the last: the golden angle. Spirals appear by themselves, their counts neighbouring Fibonacci numbers, like 21 and 34.",
	"Seed n sits √n from the centre, so every seed gets the same room: Vogel's 1979 model of the sunflower head.",
	"The golden ratio is the number fractions match worst, so at no distance from the centre do the seeds line up into spokes, or the gaps between them.",
	"Florets are laid down at the centre and open in a ring moving inwards: green buds in the middle, pollen in the ring, ripening seeds outside.",
	"Alan Turing studied sunflower spirals in his last years. In 2016 a citizen-science project that counted hundreds of heads found mostly Fibonacci numbers.",
	"Real sunflower heads most often show 34 and 55 spirals, or 55 and 89; the biggest, 89 and 144.",
}

func triviaSunflower(mo *Motion, st ambientState) (event string, standing []string) {
	if age := mo.bio.sunflower.detuneAge(st); age >= 0 && age < sfDetuneEnd {
		return sunflowerDetuneNote, sunflowerNotes
	}
	return "", sunflowerNotes
}

// --- fourier -------------------------------------------------------------------------------

// fourierNewFor is how far (loops) into a drawing its arrival note shows.
const fourierNewFor = 0.1

// fourierArticle names a drawing in a sentence.
var fourierArticle = map[string]string{
	"hummingbird": "a hummingbird",
	"treble clef": "a treble clef",
	"maple leaf":  "a maple leaf",
	"seahorse":    "a seahorse",
	"pi":          "π",
}

func fourierNewNote(name string) string {
	if a, ok := fourierArticle[name]; ok {
		name = a
	}
	return "Next, " + name + ". The chain starts with a few circles, so the trail begins as a blob; each circle added brings lumps, then corners."
}

// fourierDoodleNote is a doodle's arrival note.
func fourierDoodleNote(name string) string {
	return "Next, a " + name + ", made up just now. Any closed path, even one scrawled at random, can be drawn by circles turning on circles."
}

func fourierSkeletonNote(share float64) string {
	return fmt.Sprintf("Lit: the %d largest circles, and the rough shape they draw alone. They hold %.0f%% of the energy (all the radii squared, summed).", fourierSkeleton, 100*share)
}

var fourierNotes = []string{
	"Each circle turns a whole number of times per loop, riding on the rim of the one before. Added tip to tail they retrace the drawing: a Fourier series.",
	"The circles come from a fast Fourier transform of 1024 points along the drawing. Gauss used the same trick around 1805, unpublished, on asteroid orbits.",
	"Typing adds circles and the drawing sharpens. Keeping the largest ones is the best any number of circles can do (Parseval's theorem).",
	"Corners come out rounded, with ripples beside them that fade as circles are added. At a jump the sum always overshoots by about 9%: the Gibbs phenomenon.",
	"Ptolemy drew the planets' paths as circles riding on circles, around AD 150. Given enough circles, any closed path can be drawn that way.",
	"Fourier claimed in 1807 that any function is a sum of waves. The idea came from his work on how heat spreads.",
}

func triviaFourier(mo *Motion, st ambientState) (event string, standing []string) {
	s := &mo.bio.fourier
	sh := &fourierShapes()[fourierFirst(st.seed)] // a scene not yet drawn opens on the showing's first drawing
	if s.started {
		sh = s.shape()
	}
	if (s.started && s.enter < fourierEnterLen) || st.event > 0 {
		return fourierSkeletonNote(sh.cum[fourierSkeleton]), fourierNotes
	}
	if s.started && s.retract == 0 && s.phase < fourierNewFor {
		if s.doodle {
			return fourierDoodleNote(sh.name), fourierNotes
		}
		return fourierNewNote(sh.name), fourierNotes
	}
	return "", fourierNotes
}

// --- zeta ----------------------------------------------------------------------------------

const zetaDoneNote = "That was all 29 zeros with t below 100, every one on the line. Proving that all of them are would win the Clay Institute's million-dollar prize."

func zetaNextNote(t float64) string {
	return fmt.Sprintf("Lit: the way to the next zero, at t = %.3f. The curve runs exactly through 0 there, as the trace below crosses its line.", t)
}

func zetaZeroNote(k int, t float64) string {
	if k == 0 {
		return fmt.Sprintf("ζ is exactly 0 here, at t = %.4f: the first zero on the line. The Riemann Hypothesis says every nontrivial zero lies on this line.", t)
	}
	return fmt.Sprintf(zetaZeroNotes[(k-1)%len(zetaZeroNotes)], k+1, t)
}

// zetaZeroNotes take turns as the zeros pass (one every 11s or so at rest), so the note
// doesn't repeat itself.
var zetaZeroNotes = []string{
	"Zero #%d, at t = %.3f: ζ is exactly 0. The Riemann Hypothesis says every nontrivial zero is on this line. Unproven since 1859.",
	"Zero #%d, at t = %.3f. Computers have checked over ten trillion zeros, in order up the line, and every one of them lies on it.",
	"Zero #%d, at t = %.3f. The gaps between zeros have the same statistics as the energy levels of heavy atomic nuclei, a link still unexplained.",
	"Zero #%d, at t = %.3f. The zeros crowd closer as t climbs: near t = 100 they come about every 2.3, against 6.9 between the first two.",
}

var zetaNotes = []string{
	"The bright head traces ζ(½ + it) as t climbs. The loops grow wider, and the curve runs exactly through 0 at every zero.",
	"Riemann's 1859 paper tied ζ's zeros to how the primes are spread out, and guessed they all lie on this line. Still unproven; a million-dollar prize awaits.",
	"The trace along the bottom is Hardy's Z(t), the same function made real; it crosses its line at the zeros. Hardy proved in 1914 there are infinitely many.",
	"The gold ticks are Gram points, where the curve crosses the real axis away from 0, almost always on the right. Apart from the zeros, it meets the axis only there.",
	"The loops lean to the right of 0 because ζ(½ + it), averaged along the line, comes to 1.",
}

func triviaZeta(mo *Motion, st ambientState) (event string, standing []string) {
	n := zetaAt(st)
	if k, ok := n.target(st); ok {
		return zetaNextNote(n.c.zeros[k]), zetaNotes
	}
	if k, behind, ok := n.lastZero(); ok && behind <= zetaFlashS*1.6 { // as the readout
		return zetaZeroNote(k, n.c.zeros[k]), zetaNotes
	}
	if n.fade > 0 {
		return zetaDoneNote, zetaNotes
	}
	return "", zetaNotes
}

// --- hopf ----------------------------------------------------------------------------------

const hopfLinkNote = "Lit: one fibre, a great circle of the 3-sphere, and the disc it bounds. Every other circle passes through that disc exactly once, so any two are linked."

var hopfNotes = []string{
	"Each ring is one of a family of circles on the 3-sphere, a sphere in 4D, one per point of an ordinary sphere. The whole family fills the 3-sphere exactly once.",
	"The small globe, lower left, shows the points of the ordinary sphere the rings stand for, in the same colours.",
	"The rings over a line of latitude lie on a torus, each winding once round both ways: Villarceau circles, made by slicing a doughnut at just the right slant.",
	"The straight grey line is a circle too, passing through infinity, where the 4D sphere was projected from. The fine white ring at the core is another.",
	"Heinz Hopf found this in 1931. Because the circles link, wrapping the 3-sphere round an ordinary sphere this way can't be undone.",
	"It turns up in physics: the states of a qubit, Dirac's magnetic monopole, and knotted fields of light called hopfions.",
}

func triviaHopf(mo *Motion, st ambientState) (event string, standing []string) {
	s := &mo.bio.hopf
	if (s.story.on && s.story.age < hopfEvEnd) || st.event > 0 { // as active, without picking a pair
		return hopfLinkNote, hopfNotes
	}
	return "", hopfNotes
}

// --- tesseract -----------------------------------------------------------------------------

// tessNotes describe each polytope, by tour index.
var tessNotes = [tessTour]string{
	tessT8:   "The tesseract, a 4D cube: 16 corners, 32 edges, 24 square faces, 8 cubes. The cube within a cube is its shadow, cast from 4D into 3D.",
	tessT16:  "The 16-cell: 8 corners, each joined to all but its opposite, and 16 tetrahedra. It is the tesseract's dual: swap corners for cells to get one from the other.",
	tessT24:  "The 24-cell: 24 corners, 96 edges, 24 octahedra. It is its own dual, and the one regular 4D shape with no 3D cousin.",
	tessT600: "The 600-cell: 120 corners, 720 edges, 600 tetrahedra, with 12 edges and 20 tetrahedra meeting at every corner.",
	tessT120: "The 120-cell: 600 corners, 1200 edges, 120 dodecahedra. It is dual to the 600-cell: each corner sits at the centre of one of its tetrahedra.",
	tessT5:   "The 5-cell, the simplest: 5 corners, each joined to every other, and 5 tetrahedra. It is the 4D tetrahedron, and its own dual.",
}

var tesseractNotes = []string{
	"Ludwig Schläfli found around 1852 that four dimensions have exactly six regular convex shapes, against the five Platonic solids in three.",
	"As it turns, parts seem to pass through each other. In 4D nothing does: it is the shadow cast into 3D that turns itself inside out.",
	"It turns in two planes at once, xw and yz, which share no direction. This double rotation has no counterpart in 3D, where every turn has an axis.",
	"Colour shows the fourth dimension: indigo on the far side of 4D space, through cyan and gold, to coral nearest you.",
	"Corners minus edges plus faces minus cells comes to 0 for all six shapes, as Euler's formula requires on the 3-sphere, their boundary.",
}

// tessStanding is each polytope's standing notes: its own first, then the general ones.
var tessStanding = func() (out [tessTour][]string) {
	for i := range out {
		out[i] = append([]string{tessNotes[i]}, tesseractNotes...)
	}
	return out
}()

func triviaTesseract(mo *Motion, st ambientState) (event string, standing []string) {
	s := &mo.bio.tesseract
	at := s.shown(st)
	standing = tessStanding[at]
	switch {
	case s.morph > 0: // the next one coming in
		return tessNotes[s.to], standing
	case s.cool > 0: // only just arrived
		return tessNotes[at], standing
	}
	return "", standing
}
