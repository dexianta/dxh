package pixel

import "math"

// Trivia notes for the biology scenes (dna, neuron, mitosis, physarum, turing, ants, abyss). Each function returns the note
// for an event on screen now ("" for none) and the scene's standing notes; see trivia.go.
//
// Trivia runs every frame, so these only read the scenes' state: a scene not yet set up
// (nothing drawn or stepped) has no event, and nothing here sets one up.

// --- dna ----------------------------------------------------------------------------------

const (
	dnaNoteDimerTT = "UV light has welded two neighbouring thymines into a dimer, kinking the helix."
	dnaNoteDimer   = "UV light has welded two neighbouring pyrimidines (C or T) into a dimer, kinking the helix."
	dnaNoteRepair  = "Excision repair: the damaged stretch is cut out and rebuilt from the intact strand opposite."
	dnaNotePatch   = "The warm stretch is new DNA: the cell's repair of the UV damage, copied letter for letter from the intact strand opposite."
	dnaNoteCharge  = "The beads along each backbone are phosphates, one per nucleotide, each with a negative charge: they are what make it an acid, deoxyribonucleic acid."
)

var dnaNotes = []string{
	"DNA is a right-handed helix: about 10.5 base pairs a turn, each pair stacked 3.4 Å (about a third of a nanometre) above the last.",
	"The backbones aren't opposite each other, so the grooves between them differ: a wide major groove and a narrow minor one. Proteins read the bases through them.",
	"A pairs with T, held by two hydrogen bonds (two dots); G pairs with C, held by three. The two strands run in opposite directions.",
	"A two-ringed base (A, G) always pairs with a one-ringed one (C, T), so every rung is the same width and the helix stays smooth.",
	dnaNoteCharge, // or, while a repaired patch is in view, dnaNotePatch
}

func triviaDna(mo *Motion, st ambientState) (event string, standing []string) {
	standing = dnaNotes
	patch := false
	centre := dnaCentre(st)
	var latest *dnaLesion
	for _, l := range mo.bio.dna.active(st) {
		if l.age < dnaRpEnd {
			if latest == nil || l.age < latest.age {
				latest = &l
			}
		} else if l.k >= centre-8 && l.k <= centre+8 {
			patch = true
		}
	}
	if patch {
		standing = append(dnaNotes[:len(dnaNotes)-1:len(dnaNotes)-1], dnaNotePatch)
	}
	switch {
	case latest == nil:
		return "", standing
	case latest.age >= dnaRpCut:
		return dnaNoteRepair, standing
	case latest.tt:
		return dnaNoteDimerTT, standing
	}
	return dnaNoteDimer, standing
}

// --- neuron -------------------------------------------------------------------------------

const (
	neuronNoteBurst  = "Enter is a strong, sudden input: the neuron fires a burst, over 100 spikes a second. One spike can't make the next neuron fire, but a burst's worth adds up."
	neuronBurstTicks = 60 // ticks from Enter's volley that the burst and its effect next door are on show
)

var neuronNotes = []string{
	"At the axon's ends each spike opens calcium channels, and vesicles release transmitter across a narrow gap (the synaptic cleft) onto the next neuron's spines.",
	"The axon is wrapped in insulating myelin. The spike is renewed only in the gaps between wraps (nodes of Ranvier, the bright flares), so it leaps node to node.",
	"The cell reaching out to the axon is an oligodendrocyte, which made the myelin. One of them wraps stretches of many different axons at once.",
	"The scope shows the voltage at the cell body: resting near −70 mV, a spike overshooting to about +35 mV, then a dip below rest before it recovers.",
	"Inputs land on the dendrites and fade as they spread to the cell body. Only when several add up does it fire, and every spike is the same size: all or nothing.",
	"The violet trail behind a spike is membrane that has just fired and can't fire again yet. That's why a spike only ever runs one way.",
}

func triviaNeuron(mo *Motion, st ambientState) (event string, standing []string) {
	s := &mo.bio.neuron
	if !s.started {
		return "", neuronNotes
	}
	// Enter's volley is the only strong input; the note lasts from it through the burst to
	// the next neuron's firing and a while after.
	for _, in := range s.inputs {
		if in.used && in.strong && s.now-in.born < neuronBurstTicks {
			return neuronNoteBurst, neuronNotes
		}
	}
	return "", neuronNotes
}

// --- mitosis ------------------------------------------------------------------------------

const (
	mitNoteFlux  = "Laser-marked tubulin flows to the poles: spindle fibres creep steadily poleward."
	mitNoteFade  = "A laser has marked a patch of microtubules. With no spindle, it simply fades."
	mitNoteProph = "Prophase: the chromosomes condense, each two identical copies (sister chromatids) joined at one point. The two centrosomes head for opposite sides."
	mitNoteProm  = "Prometaphase: the nuclear envelope breaks up. Microtubules from each pole search for the kinetochores (magenta), catch them and haul the chromosomes in."
	mitNoteMeta  = "Metaphase: the chromosomes line up across the middle, all 16 kinetochores attached. Flies, unusually, keep matching chromosomes paired side by side."
	mitNoteAna   = "Anaphase: the glue holding the sisters (cohesin) is cut all at once. Fibres pull each copy to its pole, centre first, arms trailing, and the cell stretches."
	mitNoteTelo  = "Telophase: a set of chromosomes gathers at each pole, a new nuclear envelope forms round it, and the chromosomes start to unwind."
	mitNoteCyto  = "Cytokinesis: a ring of actin and myosin (red) tightens round the middle like a drawstring, squeezing the spindle into a thin bridge that's finally cut."
)

var mitosisNotes = []string{
	"This is a fruit-fly cell. It has just 8 chromosomes, in 4 pairs, and one pair (chromosome 4) is a tiny dot. Our cells have 46.",
	"The colours are stains, as under a fluorescence microscope: DNA blue, microtubules green, and the nucleus's inner lining lavender.",
	"The dark hole in the blue nucleus is the nucleolus, where ribosomes are made. It's mostly RNA and protein, so a DNA stain leaves it dark.",
	"The bright spot in the nucleus is the chromocentre: the chromosomes' centromeres clumped together, on the side they arrived from at the last division.",
	"Between divisions the cell copies its DNA, and its centrosome too: the hub its microtubules grow from. Two side by side means division is near.",
	"The green microtubules keep growing and shrinking at random (dynamic instability), searching the cell. They can't get into the nucleus.",
}

func triviaMitosis(mo *Motion, st ambientState) (event string, standing []string) {
	u, _ := mitClock(st.pos, st.drift)
	if st.event > 0 {
		if eu, _ := mitClock(st.eventPos, st.drift); mitSpindleOn(eu) && u < mitAbscission {
			return mitNoteFlux, mitosisNotes
		}
		return mitNoteFade, mitosisNotes
	}
	switch {
	case u < mitProphase:
		return "", mitosisNotes
	case u < mitPrometa:
		return mitNoteProph, mitosisNotes
	case u < mitMetaphase:
		return mitNoteProm, mitosisNotes
	case u < mitAnaphase:
		return mitNoteMeta, mitosisNotes
	case u < mitTelophase:
		return mitNoteAna, mitosisNotes
	case u < mitCytokinesis:
		return mitNoteTelo, mitosisNotes
	case u < mitAbscission+0.01:
		return mitNoteCyto, mitosisNotes
	}
	return "", mitosisNotes
}

// --- physarum -----------------------------------------------------------------------------

const (
	phNoteReaching = "The oat you dropped seeps chemicals into the agar. The slime mould senses them and grows towards the flake, with no brain or nerves to guide it."
	phNoteReached  = "It has reached your oat and is feeding. Links it no longer needs will fade, leaving short routes between the flakes, with a few loops spare."
	phReachedSteps = 40 // model steps the reached note lingers (~12 s at rest)
)

var physarumNotes = []string{
	"The slime mould is a single cell: one giant bag of cytoplasm with millions of nuclei. Brainless, it still links its food by efficient routes.",
	"Given oat flakes laid out like the cities round Tokyo, it grew a network comparable to the rail system in cost, efficiency and fault tolerance (Tero, 2010).",
	"The brighter swell is cytoplasm sloshing out along the tubes and back (shuttle streaming), pumped by waves of contraction. In life a round trip takes ~100 s.",
	"The faint olive traces are slime it left behind. When foraging it avoids them: an outside memory of where it has already been.",
	"Its tubes keep reorganising: thin, redundant links fade, and the network tends towards a short tree joining the food, keeping a few loops in case one breaks.",
}

func triviaPhysarum(mo *Motion, st ambientState) (event string, standing []string) {
	sim := mo.bio.physarum.sim
	if sim == nil {
		return "", physarumNotes
	}
	var o *phOat // the newest oat dropped with Enter
	for k := range sim.oats {
		if p := &sim.oats[k]; p.live() && p.dropped && (o == nil || p.born > o.born) {
			o = p
		}
	}
	switch {
	case o == nil:
	case o.reached == 0:
		return phNoteReaching, physarumNotes
	case sim.step-o.reached < phReachedSteps:
		return phNoteReached, physarumNotes
	}
	return "", physarumNotes
}

// --- turing -------------------------------------------------------------------------------

const (
	turNoteWound   = "Enter wiped a patch clean, as a laser can kill the pigment cells in a patch of zebrafish skin. The pattern grows back in, as the fish's stripes do."
	turWoundSteps  = 1500 // model steps the regrowth stays on show (about half a minute at rest)
	turShiftOnShow = 0.5  // the share of a transition its note shows for
)

var turingNotes = []string{
	"Two chemicals react and spread, one faster than the other. In 1952 Alan Turing showed that such a pair can turn an even mixture into spots or stripes.",
	"The spacing comes from the reaction's rates, not the size of the skin: a bigger patch gets more of the pattern, not a bigger one.",
	"The fuel chemical spreads twice as fast as the one making the pattern, and is used up wherever the pattern grows, which keeps its marks apart.",
	"Zebrafish with different versions of one gene, leopard, have stripes, broken stripes, mazes or spots, as such models predict when one rate shifts.",
	"The faint grain on the bare skin is the fuel chemical, thinner where the pattern has used it up.",
}

// turingRegimeNotes follow turRegimes: one for whichever pattern holds now.
var turingRegimeNotes = [len(turRegimes)]string{
	"Leopard spots: each is a peak of the pattern-making chemical, ringed by fuel it has used up. Plain spots, mind, not a real leopard's rosettes.",
	"Labyrinth: a maze of winding stripes at one steady spacing. Its rates barely differ from leopard spots' (f .029 against .030, k .057 against .062).",
	"Holes: spots turned inside out, the pattern everywhere but in the gaps. Of these six, only here can an even mixture break up on its own, as Turing proposed.",
	"Coral: Karl Sims named this regime 'coral growth' for its look. Like holes, worms and mitosis, it's a name for a pattern's look, not biology.",
	"Mitosis: spots grow, stretch and split in two, copying themselves. Self-copying spots like these were also seen in a real chemical gel in 1994.",
	"Worms: the fastest feed of the whole walk, f .078 in the readout, more than twice the feed for leopard spots (.030).",
}

// turingShiftNotes are the transitions' notes, by the regime arriving.
var turingShiftNotes = [len(turRegimes)]string{
	"The reaction's rates are shifting, and spots are taking over from near the middle. Same two chemicals, slightly different rates.",
	"The reaction's rates are shifting, and a labyrinth is spreading from near the middle. Same two chemicals, slightly different rates.",
	"The reaction's rates are shifting, and holes are spreading from near the middle. Same two chemicals, slightly different rates.",
	"The reaction's rates are shifting, and coral is spreading from near the middle. Same two chemicals, slightly different rates.",
	"The reaction's rates are shifting, and dividing spots are spreading from near the middle. Same two chemicals, slightly different rates.",
	"The reaction's rates are shifting, and worms are spreading from near the middle. Same two chemicals, slightly different rates.",
}

func triviaTuring(mo *Motion, st ambientState) (event string, standing []string) {
	s := &mo.bio.turing
	if s.fld == nil { // not set up yet: it opens holding leopard spots
		return "", append(turingNotes[:len(turingNotes):len(turingNotes)], turingRegimeNotes[0])
	}
	seg, p := turSched(s.steps)
	r := wrapMod(seg, len(turRegimes))
	standing = append(turingNotes[:len(turingNotes):len(turingNotes)], turingRegimeNotes[r])
	switch {
	case s.woundAt >= 0 && s.steps-s.woundAt < turWoundSteps:
		return turNoteWound, standing
	case p < turShiftOnShow:
		return turingShiftNotes[r], standing
	}
	return "", standing
}

// --- ants ---------------------------------------------------------------------------------

const (
	antsNoteCrumb = "A crumb has fallen near the nest. Scouts are out searching, and the first to find it carries a piece home, marking the way as it goes."
	antsNoteTrail = "A trail to the crumb is forming: each ant carrying a piece home marks the way, nestmates follow it out, and more traffic makes it stronger."
)

var antsNotes = []string{
	"Round one end of the twig is the short way past it. Ants taking it get back sooner and refresh its scent more often, so the colony comes to prefer it.",
	"Ants steer by smell, comparing the scent at their two antennae and turning towards the stronger side.",
	"A slightly stronger trail draws more than its share of ants, so small differences amplify themselves. No ant ever compares the routes.",
	"Trail scent evaporates. When food runs out, ants coming back empty stop marking, and the trail to it fades away.",
	"The pale specks some ants hold are grains of sugar, seeds or crumbs, carried home in their mandibles.",
	"Heading home, an ant keeps a running tally of the distance and direction it has walked (path integration) and leans on it where the trail is faint.",
}

func triviaAnts(mo *Motion, st ambientState) (event string, standing []string) {
	s := &mo.bio.ants
	if !s.started {
		return "", antsNotes
	}
	var crumb *antFood // the newest crumb dropped with Enter
	for i := range s.foods {
		if f := &s.foods[i]; f.active && f.slot < 0 && (crumb == nil || f.born > crumb.born) {
			crumb = f
		}
	}
	switch {
	case crumb == nil:
	case crumb.home == 0:
		return antsNoteCrumb, antsNotes
	case crumb.home <= antNewFind:
		return antsNoteTrail, antsNotes
	}
	return "", antsNotes
}

// --- abyss --------------------------------------------------------------------------------

const (
	abyssNoteAlarm = "The Atolla's burglar alarm: attacked, it sends blue light racing round its bell, which may startle the attacker or summon a bigger predator to attack it in turn."
	abyssNoteSiph  = "The string of beads far behind is a siphonophore: a colony of specialised animals strung along one stem. Some grow tens of metres long."
	abyssNoteCold  = "About 1,200 m down the water is near 4 °C and no sunlight reaches it. The only light here is made by living things."
	abyssSiphNear  = 0.5 // how near the middle (world units) the siphonophore's float must be for its note
)

var abyssNotes = []string{
	"The blue sparks are plankton that glow only when disturbed, here by the jellies' strokes. Blue carries furthest in seawater, and most deep-sea eyes are tuned to it.",
	"The red jelly is an Atolla. Red light doesn't reach this deep and most animals here can't see it, so red is as good as invisible.",
	"A ring of LEDs mimicking the Atolla's alarm (Edith Widder's e-jelly) drew in the giant squid filmed in its deep-sea home for the first time, in 2012.",
	"The small tall jelly swims by jet, a quick hard squeeze; the wide pale one rows, with gentler strokes that get a second push as the bell refills.",
	"The drifting specks are marine snow: dead plankton, droppings and mucus sinking from above. It's the deep sea's main food.",
	abyssNoteCold, // or, while the siphonophore drifts across the middle, abyssNoteSiph
}

func triviaAbyss(mo *Motion, st ambientState) (event string, standing []string) {
	standing = abyssNotes
	if math.Abs(abyssSiphHead(st.drift)) < abyssSiphNear {
		standing = append(abyssNotes[:len(abyssNotes)-1:len(abyssNotes)-1], abyssNoteSiph)
	}
	s := &mo.bio.abyss
	if (s.started && s.alarmAge() >= 0) || (!s.started && st.event > 0) {
		return abyssNoteAlarm, standing
	}
	return "", standing
}

// abyssSiphHead is where the siphonophore's float is across the scene (world units from the
// middle), as drawAbyssSiphonophore places it.
func abyssSiphHead(drift float64) float64 {
	t := drift/warpIdleDrift + 0.36*abyssSiphPass
	pass := math.Floor(t / abyssSiphPass)
	u := t/abyssSiphPass - pass
	dir := 1.0
	if int(wrapModF(pass, 1<<20))%2 == 1 {
		dir = -1
	}
	const span = 2.9
	return float64(dir * (-span + float64(2*span*u)))
}
