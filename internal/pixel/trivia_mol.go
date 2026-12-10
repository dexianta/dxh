package pixel

import (
	"fmt"
	"math"
)

// Trivia notes for the molecular, physics and maths scenes (atp, phage, chromatin, orbital, antenna, lorenz, mandelbrot). Each function returns the note
// for an event on screen now ("" for none) and the scene's standing notes; see trivia.go.
//
// Each reads its scene's memory without touching it (no lazy set-up, no scratch writes), and
// every note is built once, here, so a frame's note costs no allocation. Where a scene spends
// minutes on one view (chromatin's level, the orbital being held, the place in the Mandelbrot
// dive), a note on that view takes every other standing turn rather than showing as an event,
// so it follows the view but the sky still gets its quiet stretches.

// triviaAlternate interleaves a note on the current view with the scene's standing notes:
// lead, notes[0], lead, notes[1], …
func triviaAlternate(lead string, notes []string) []string {
	out := make([]string, 0, 2*len(notes))
	for _, n := range notes {
		out = append(out, lead, n)
	}
	return out
}

// --- atp ----------------------------------------------------------------------------------

const atpSurgeNote = "A proton surge: protons pour up through subunit a, and each one turns the teal ring 45°. Eight make a full turn, and the head lets go of three ATP."

var atpNotes = []string{
	"Each pink proton rides the ring nearly a full turn inside the membrane, then leaves into the matrix above. Eight protons turn it once and make three ATP.",
	"The amber β subunits take turns: one lets ADP and phosphate in, one holds them, one makes ATP. Boyer and Walker shared the 1997 Nobel Prize for this.",
	"The lavender stalk down the right is a stator: it holds the six-part head still against the rotor's torque, like the housing of an electric motor.",
	"The head doesn't turn: the teal shaft (γ) turns inside it, its lopsided shape squeezing each β subunit in turn from open to loose to tight.",
	"In 1997 Noji's team saw the shaft of a single enzyme turn, by fixing a glowing filament to it and filming it under a microscope.",
	"The real enzyme spins at up to 100 or more turns a second; here it's slowed about a thousandfold so you can follow each proton.",
}

func triviaAtp(mo *Motion, st ambientState) (event string, standing []string) {
	if mo.bio.atp.on || st.event > 0 {
		return atpSurgeNote, atpNotes
	}
	return "", atpNotes
}

// --- phage --------------------------------------------------------------------------------

// The infection's stages. The readout names nine, some only a second long; the notes take
// them a few at a time, so each stays up long enough to read.
const (
	phageLandNote    = "Landing: the long fibres bind the cell one by one, the baseplate opens from a hexagon into a star, and short fibres unfold to grip the cell for good."
	phageDrillNote   = "The sheath contracts, from 93 nm long to 42, and twists, drilling the tube through the outer membrane. An enzyme at its tip eats through the cell wall."
	phageInjectNote  = "The genome streams down the tail into the cell: one DNA molecule of 169,000 base pairs, about 57 µm long, nearly 500 times the length of the head."
	phageGhostNote   = "Delivered. The empty coat, now called a ghost, stays outside. The phage's genes take over the cell, which soon bursts with a hundred or more new phages."
	phageArrivalNote = "A new T4 drifts down with its fibres folded back along the sheath, as free phages often carry them, and opens them as it nears the cell."
)

// phageArrivalSeen is the infection's age from which the new phage has faded in enough to
// be the thing to explain.
const phageArrivalSeen = t4Arrive0 + 15

var phageNotes = []string{
	"The head is a stretched icosahedron, 120 by 86 nm, tiled with protein. Inside, its DNA is really wound into a spool so tight it's nearly a crystal.",
	"The tail's sheath is 23 stacked rings of six proteins, each ring turned 17° on the one below, so its grooves wind round it like a six-start screw.",
	"The six long, kinked tail fibres are its feelers: their tips bind the cell loosely and let go again, so the phage can walk until it finds a good spot.",
	"Below is E. coli's envelope in cross-section: an outer membrane fringed with sugars (LPS), a thin mesh of peptidoglycan, then the inner membrane.",
	"T4's classic host, E. coli B, has only a short sugar fringe: it lacks the long O-antigen chains that wild E. coli wear.",
}

// phageStage is the note for the infection at age a (ticks).
func phageStage(a int) string {
	switch {
	case a < t4Con0: // the long fibres bind, the baseplate switches, the short fibres grip
		return phageLandNote
	case a < t4Inj0: // the sheath contracts, gp5 digests the wall, the membranes fuse
		return phageDrillNote
	case a < t4Inj1:
		return phageInjectNote
	case a < phageArrivalSeen:
		return phageGhostNote
	}
	return phageArrivalNote
}

func triviaPhage(mo *Motion, st ambientState) (event string, standing []string) {
	s := &mo.bio.phage
	switch {
	case s.story:
		return phageStage(s.age), phageNotes
	case st.event > 0 && !s.sent: // a preview, posed as moment() poses it
		return phageStage(t4Switch1 + int(float64(st.eventAge())*1.8)), phageNotes
	}
	return "", phageNotes
}

// --- chromatin ----------------------------------------------------------------------------

// chrTriviaLabel is how long the label's note shows after Enter (the label itself glows on
// for minutes).
const chrTriviaLabel = triviaShown

const chrLabelNote = "The green spot is a gene lit by dCas9–GFP: a Cas9 enzyme that can't cut, guided by RNA to one DNA sequence, carrying a jellyfish's glowing protein."

// chrLevelNotes describe the levels the flight passes, as chrLevelName names them.
var chrLevelNotes = [6]string{
	"The double helix, 2 nm wide: two strands joined by A–T and G–C base pairs, twisting once every 10.5 pairs.",
	"A nucleosome: 147 base pairs of DNA wrapped 1.65 times round a spool of eight histone proteins. Histone H1 sits where the DNA enters and leaves.",
	"Beads on a string, the 10 nm fibre: nucleosomes threaded along the DNA, with short stretches of bare linker DNA between them.",
	"The 30 nm fibre: nucleosomes folded into a two-start zigzag. It's the textbook picture, but in most living nuclei chromatin is far less regular than this.",
	"As a cell gets ready to divide, condensin reels the fibre into loops, each tens to hundreds of thousands of base pairs long, all round a central scaffold.",
	"A chromosome ready to divide, about 1.4 µm across: two identical sister chromatids joined at the centromere, the pinch. Each goes to one daughter cell.",
}

var chromatinNotes = []string{
	"A human cell holds about two metres of DNA, packed into a nucleus too small to see without a microscope.",
	"From bare double helix to chromosome, the DNA's length is packed about 10,000-fold.",
	"Histones barely change across life: the H4 of peas and of cows differ in just two of their 102 amino acids.",
	"A chromosome's bands are where a stain takes darker or lighter. They match sister to sister, because the two chromatids are exact copies.",
}

var chrTrivia = func() (t [len(chrLevelNotes)][]string) {
	for i, lead := range chrLevelNotes {
		t[i] = triviaAlternate(lead, chromatinNotes)
	}
	return t
}()

// chrTriviaLevel is the level nearest the view (0 the helix … 5 the chromosome).
func chrTriviaLevel(st ambientState) int {
	return min(max(int(math.Round(chrLevelAt(chrClock(st)))), 0), len(chrLevelNotes)-1)
}

func triviaChromatin(mo *Motion, st ambientState) (event string, standing []string) {
	standing = chrTrivia[chrTriviaLevel(st)]
	if l := mo.bio.chromatin.active(st); l.on && l.age < chrTriviaLabel {
		return chrLabelNote, standing
	}
	return "", standing
}

// --- orbital ------------------------------------------------------------------------------

var orbitalNotes = []string{
	"The dots sit where the electron is likely to be found: their density is the probability, |ψ|². There's no orbit; this cloud is all there is to say.",
	"Amber and azure are the wavefunction's sign, plus and minus. One atom's sign can't be seen, but it decides how orbitals join into chemical bonds.",
	"The empty shells, planes and cones in a cloud are nodes, where the electron is never found. An orbital in shell n has n − 1 of them.",
	"The dot at the centre is the proton, really some 60,000 times smaller than the 1s cloud's radius. Each cloud is zoomed to fill the view: a 4p one is ~15 times wider.",
	"The energy of shell n is −13.6 eV / n². Low shells hold the electron tightest: it takes 13.6 eV to pull it free from 1s.",
}

// orbShapes describe each kind's cloud and its angular nodes.
var orbShapes = [orbKinds]string{
	orbS:     "a sphere, the same in every direction",
	orbPz:    "two lobes of opposite sign along its axis, split by an empty plane",
	orbPx:    "two lobes of opposite sign across its axis, split by an empty plane",
	orbDz2:   "two lobes along its axis and a ring round its waist, split by two empty cones",
	orbDxz:   "four lobes between its axis and x, split by two empty planes",
	orbDxy:   "four lobes in a cross between x and y, split by two empty planes",
	orbDx2y2: "four lobes along x and y, split by two empty planes",
	orbFz3:   "two lobes along its axis and two cone-shaped rings round it, split by an empty plane and two empty cones",
	orbFxyz:  "eight lobes, one in each corner of a cube, split by three empty planes",
}

// orbHoldNote is the note on an orbital being held.
func orbHoldNote(o orbState) string {
	if o.n == 1 {
		return "1s, the ground state: a sphere, densest right at the proton, with no nodes at all. The electron is as low as it can go, at −13.6 eV."
	}
	note := o.name() + ": " + orbShapes[o.kind] + "."
	switch r := o.n - o.l() - 1; r {
	case 0:
	case 1:
		note += " Inside is one empty shell, a radial node."
	default:
		note += " Inside are " + [...]string{"", "", "two", "three", "four"}[r] + " empty shells, radial nodes."
	}
	return note
}

// orbBeatNote is the note on the tour's change from a to b.
func orbBeatNote(a, b orbState) string {
	if a.n == b.n {
		return a.name() + " → " + b.name() + ": both have the same energy, so the mix doesn't beat. The cloud leans to one side, a hybrid, and holds still."
	}
	return fmt.Sprintf("%s → %s: midway the electron is in both at once, so its cloud sloshes to and fro, really every %s (10⁻¹⁵ s). That's how atoms give off light.",
		a.name(), b.name(), orbFS(orbBeatFS(a.n, b.n)))
}

// orbLineText is a line's wavelength and what kind of light it is: "656 nm red (Balmer), in
// its true colour".
func orbLineText(lo, hi int) string {
	series := [...]string{"", "Lyman", "Balmer", "Paschen", "Brackett"}[lo]
	lam := orbWavelength(lo, hi)
	if lam >= 380 && lam <= 750 {
		colour := "violet"
		switch {
		case lam > 620:
			colour = "red"
		case lam > 450:
			colour = "blue-green"
		}
		return fmt.Sprintf("%.0f nm %s (%s), in its true colour", lam, colour, series)
	}
	kind := "ultraviolet"
	if lam > 750 {
		kind = "infrared"
	}
	return fmt.Sprintf("%.0f nm %s (%s), in a stand-in colour", lam, kind, series)
}

// The photon's notes, by the shells it joins: its flight and absorption, the excited state,
// and the emission.
type orbJumpNotes struct{ absorb, excited, emit string }

var orbJumpTrivia = func() (t [orbMaxN + 1][orbMaxN + 1]orbJumpNotes) {
	for lo := 1; lo < orbMaxN; lo++ {
		for hi := lo + 1; hi <= orbMaxN; hi++ {
			gap := orbGap(lo, hi)
			t[lo][hi] = orbJumpNotes{
				absorb: fmt.Sprintf("A photon arrives: %s. Its %.2f eV fits the gap from shell %d to %d exactly, so the electron takes it and climbs.",
					orbLineText(lo, hi), gap, lo, hi),
				excited: fmt.Sprintf("Excited: the electron sits in shell %d, %.2f eV up, its cloud swollen. A real atom stays excited only nanoseconds; here it waits seconds.",
					hi, gap),
				emit: fmt.Sprintf("The electron falls back to shell %d and emits a photon of the same %.0f nm line. It leaves across the cloud's sloshing, never along it.",
					lo, orbWavelength(lo, hi)),
			}
		}
	}
	return t
}()

const (
	orbStimNote    = "A second photon of the same line arrives while the atom is excited. It triggers the fall, and the atom sends out an exact twin of it: stimulated emission."
	orbStimOutNote = "Two identical photons leave together, same line, same direction. Laser is short for light amplification by stimulated emission of radiation."
	orbPhotonNote  = "A photon flies in. Its energy matches the gap between two of hydrogen's shells exactly, so the electron can absorb it and jump up."
)

// orbTourTrivia holds, for each step of the tour, the note on the change to the next and the
// standing notes with the held orbital's note in every other turn.
var orbTourTrivia = func() (t [len(orbTour)]struct {
	beat     string
	standing []string
}) {
	for i, a := range orbTour {
		t[i].beat = orbBeatNote(a, orbTour[(i+1)%len(orbTour)])
		t[i].standing = triviaAlternate(orbHoldNote(a), orbitalNotes)
	}
	return t
}()

// orbJumpNote is the note for Enter's photon at its age, mirroring the jump's readout.
func orbJumpNote(j *orbJump) string {
	if j.from.n < 1 || j.to.n <= j.from.n || j.to.n > orbMaxN {
		return orbPhotonNote
	}
	n := &orbJumpTrivia[j.from.n][j.to.n]
	switch a := j.age; {
	case a < orbJFlight+orbJAbsorb:
		return n.absorb
	case j.stim && a >= j.stimAt && a < j.emitAt:
		return orbStimNote
	case a < j.emitAt:
		return n.excited
	case j.stim:
		return orbStimOutNote
	}
	return n.emit
}

func triviaOrbital(mo *Motion, st ambientState) (event string, standing []string) {
	s := &mo.bio.orbital
	tour := s.at(st) // where the tour opens, if the scene hasn't been shown yet
	t := wrapModF(tour, orbTourLen)
	i := min(int(t/orbStation), len(orbTour)-1)
	standing = orbTourTrivia[i].standing
	switch {
	case s.jump.on:
		return orbJumpNote(&s.jump), standing
	case st.event > 0 && !(s.sent && st.eventPos == s.sentPos): // a preview, as active() has it
		return orbPhotonNote, standing
	case orbHoldPhase(tour) < 0:
		return orbTourTrivia[i].beat, standing
	}
	return "", standing
}

// --- antenna ------------------------------------------------------------------------------

const (
	antSparkNote = "Hertz's spark: a jolt across the gap makes the charge ring three or four times harder than the transmitter drives it, then die away."
	antPulseNote = "The spark's burst leaves as a bright packet of loops at the speed of light. Hertz made and caught waves like this in the late 1880s: the first radio waves."
)

var antennaNotes = []string{
	"Close in, the field lines run from one sphere to the other. Further out they pinch off into closed loops and glide away: that is the wave leaving.",
	"New loops appear about a fifth of a wavelength out; each pinches off just as the spheres' charge passes through zero. Neighbours circle opposite ways.",
	"Nothing is radiated along the antenna's own axis. The power is strongest broadside, side-on to the rod, in a doughnut all round it.",
	"The rod glows with current and the spheres with charge, a quarter cycle apart: the current is strongest just as the spheres empty.",
	"The ⊙ and × are the magnetic field, out of and into the screen. Far out it rises and falls in step with the electric field, at right angles to it.",
	"This is a 2 m wave at 150 MHz, a VHF radio frequency. Here time runs about a billion times slower, so you can watch each cycle.",
}

// antTriviaPulse is the spark's age (periods) by which its packet has run out past the open
// area (~1.75 wavelengths to its ends) and the note on it goes; the readout follows it on.
const antTriviaPulse = 3.0

// antYoungestSpark is the age (carrier periods) of the newest spark on screen, found as the
// readout finds it (without its scratch buffer), or +Inf for none.
func antYoungestSpark(s *antennaBio, st ambientState, tick int) float64 {
	now := s.clock(st, tick)
	youngest := math.Inf(1)
	recent := false
	for _, k := range s.sparks {
		if !k.on {
			continue
		}
		if age := now - k.at; age >= 0 && age < antSparkLife {
			youngest = math.Min(youngest, age)
		}
		recent = recent || k.eventPos == st.eventPos
	}
	if st.event > 0 && !recent {
		youngest = math.Min(youngest, float64(float64(st.eventAge())*antRate(st)))
	}
	return youngest
}

func triviaAntenna(mo *Motion, st ambientState) (event string, standing []string) {
	switch y := antYoungestSpark(&mo.bio.antenna, st, mo.Tick); {
	case y < 1: // the surge has rung down by about a period after the spark
		return antSparkNote, antennaNotes
	case y < antTriviaPulse:
		return antPulseNote, antennaNotes
	}
	return "", antennaNotes
}

// --- lorenz -------------------------------------------------------------------------------

const (
	lorenzTwinNote  = "A twin was released 0.00000001 away. They still look like one dot, so the flow is sped up while the unseen gap grows, on average 2.5-fold per unit of time."
	lorenzPeelNote  = "The green twin began a hundred-millionth away, and nothing here is random, yet the gap has grown until the two go their own ways: the butterfly effect."
	lorenzApartNote = "Now on different wings. Lorenz found this in 1961, when restarting a weather model from a printout rounded to three decimals gave a different forecast."
)

var lorenzNotes = []string{
	"Lorenz's three equations are a pared-down model of a fluid layer heated from below, rolling over and over. The path never repeats, yet never leaves this shape.",
	"The crosshairs mark the steady states at the wings' hearts. Both are unstable: the flow spirals out round one until it's flung across to the other.",
	"The attractor is nearly flat. Every unit of time, volumes shrink almost a million-fold, squeezing the flow onto a sheet of dimension about 2.06.",
	"Half a turn round, the butterfly looks the same with its wings swapped: the equations don't change if x and y both flip sign.",
	"The name came from Lorenz's 1972 talk: does the flap of a butterfly's wings in Brazil set off a tornado in Texas? The shape is a coincidence.",
	"That it is truly chaotic, a strange attractor, was one of Smale's problems for the 21st century, settled by Warwick Tucker's computer-assisted proof in 2002.",
}

func triviaLorenz(mo *Motion, st ambientState) (event string, standing []string) {
	sim := mo.bio.lorenz.sim // nil until the scene is first stepped or drawn
	if st.event > 0 && (sim == nil || sim.ticks == 0 && !sim.twin.on) {
		return lorenzPeelNote, lorenzNotes // a preview: view() draws a twin already peeling away
	}
	if sim == nil || !sim.twin.on || sim.twin.visible() <= 0 {
		return "", lorenzNotes
	}
	switch {
	case sim.twin.apart >= 0:
		return lorenzApartNote, lorenzNotes
	case sim.twin.slowed[0] < 1: // still one dot, time-lapsed (and it never goes back)
		return lorenzTwinNote, lorenzNotes
	}
	return lorenzPeelNote, lorenzNotes
}

// --- mandelbrot ---------------------------------------------------------------------------

const mbPulseNote = "A pulse runs out along the equipotentials. If the set were a charged metal plate, these bands would be its lines of equal voltage."

// mbPlaceNotes describe the stretches of the dive, as mbSeahorse.readouts names them, and
// then the whole set again.
var mbPlaceNotes = [...]string{
	"The whole Mandelbrot set: every c for which z → z² + c, started at 0, stays bounded. The big heart is the main cardioid, the disc beside it the period-2 bulb.",
	"Seahorse Valley: the cleft between the main cardioid and the period-2 disc. The dive heads down into it, turning as it goes.",
	"Down the valley walls. Every bulb you pass holds the points whose orbits settle into a repeating cycle.",
	"Seahorses: curled double spirals reaching in from both sides of the valley, named for their shape.",
	"Down a seahorse's tail, spirals wind round spirals, each like the last but never exactly the same.",
	"Spirals in spirals. The boundary here is as crinkly as a curve can be: its fractal dimension is 2, the same as a filled area (Shishikura, 1998).",
	"A minibrot: a copy of the whole set, about a four-millionth the size, tilted 7.4°. Its heart is the point whose orbit returns exactly to 0 every 25 steps.",
	"The minibrot has become the whole set again. Copies like it are found all along the boundary, which is how the dive can loop for ever.",
}

var mandelbrotNotes = []string{
	"The set is connected: its specks and islands, however lonely they look, are joined by filaments too fine to draw. Douady and Hubbard proved it in 1982.",
	"Once a point's orbit is more than 2 from zero it's sure to fly off to infinity. The colours show how fast each point outside escapes; the dark is the set.",
	"Every minibrot is an almost exact copy of the whole, yet no part of the set is an exact copy of another.",
	"The dive is a logarithmic spiral: each loop zooms in about four million times and turns a little over once, ending on the view it began with.",
}

var mbTrivia = func() (t [len(mbPlaceNotes)][]string) {
	for i, lead := range mbPlaceNotes {
		t[i] = triviaAlternate(lead, mandelbrotNotes)
	}
	return t
}()

// mbTriviaPlace is the stretch of the dive in view, found as the readout finds it: an index
// into mbSeahorse.readouts, or one past its end for the whole set again.
func mbTriviaPlace(st ambientState) int {
	u := mbClock(st)
	if u >= mbSeamB {
		return len(mbSeahorse.readouts)
	}
	depth := float64(-u*mbSeahorse.lnSize) / math.Ln10
	place := 0
	for i, p := range mbSeahorse.readouts {
		if depth >= p.depth {
			place = i
		}
	}
	return place
}

func triviaMandelbrot(mo *Motion, st ambientState) (event string, standing []string) {
	standing = mbTrivia[mbTriviaPlace(st)]
	if st.event > 0 {
		return mbPulseNote, standing
	}
	return "", standing
}
