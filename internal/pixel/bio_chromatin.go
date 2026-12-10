package pixel

import "math"

// ---------------------------------------------------------------------------------------
// /pixel chromatin: how two metres of DNA fit in a nucleus — a flight from the double helix
// out to a whole metaphase chromosome and back, through the levels of packaging, each one
// growing out of the one before. It opens on the double helix, 2 nm wide, turning, as
// /pixel dna draws it (the classic showing; others open on another level, flying out or back
// in). Pulling back, the helix becomes linker DNA leaving a nucleosome: a
// histone octamer (its four histones coloured) with DNA wrapped round it, linker histone H1
// on the dyad where the DNA comes in and goes out. Further out, beads on a string — the 10 nm
// fibre; then the beads fold up into the 30 nm fibre; that fibre loops out from a protein
// scaffold, loop after loop all round it; and the loops, packed along two sister chromatids
// joined at the centromere, make the X of a metaphase chromosome, banded, about 1.4 µm
// across. Then it dives back in. Typing flies (out, then back in); at rest it drifts on
// slowly, lingering on each level, and everything turns slowly in view (the nucleosome, held
// at three-quarters, only rocks).
//
// Enter brings a fluorescent label — dCas9 fused to GFP — onto the DNA in the middle of the
// flight's path (in varied showings a few base pairs along, from its own angle). It lands with a flash, and its green glow marks that locus at every level
// after: on the helix, on its nucleosome's linker, in the fibre, in a loop, and finally as a
// pair of green spots on the chromosome — one on each sister chromatid, since they are
// identical copies.
//
// What it gets right:
//   - B-DNA is a right-handed double helix 2 nm wide, ~10.5 base pairs a turn, 0.34 nm a
//     pair; A–T and G–C pairs, as /pixel dna draws them.
//   - The nucleosome core: 147 bp of DNA wrapped in ~1.65 turns of a flat, left-handed
//     superhelix (radius ~4.2 nm, pitch ~2.5 nm) round a histone octamer — two each of H2A,
//     H2B, H3 and H4. The whole particle is a disc ~11 nm across and ~5.5 nm tall.
//   - The octamer's layout: the (H3–H4)₂ tetramer holds the central DNA either side of the
//     dyad (to about SHL ±3), an H2A–H2B dimer holds each flank (SHL ±3 to ±6), one on each
//     face of the disc, H2B next to H4; H3's N-terminal helix sits by the DNA's entry and exit.
//     The histone tails reach out between and beyond the gyres.
//   - Linker histone H1 sits outside the octamer, on the dyad, where the entering and leaving
//     DNA cross, and the linker DNA runs on to the next nucleosome — a repeat of 230 bp here
//     (147 wrapped + 53 linker; real repeats run ~160–240).
//   - The 10 nm fibre — "beads on a string" — is nucleosomes on linker DNA, a zigzag.
//   - The 30 nm fibre is drawn as the two-start zigzag model (six nucleosomes per 11 nm, two
//     stacks winding round the axis, linkers crossing it). Honest note: it is well seen in vitro
//     and in a few special nuclei (e.g. chicken red blood cells), but cryo-EM and ChromEMT find
//     little or no regular 30 nm fibre in most living nuclei, where chromatin is an irregular,
//     variably packed chain. This level is the textbook picture.
//   - In mitosis, condensin extrudes the fibre into loops (each loop here ~1 µm of fibre, ~570
//     nucleosomes, ~130 kb — real loops run ~50–400 kb) radiating from a central axis of condensin and topoisomerase IIα
//     — the "scaffold" seen when histones are stripped away.
//   - The metaphase chromosome is two sister chromatids, each ~0.7 µm wide (so ~1.4 µm across),
//     identical copies held together at the centromere — the primary constriction — where the
//     kinetochores sit on opposite faces. Their bands match, sister to sister.
//   - Overall the DNA is packed ~10,000-fold in length, from naked double helix to metaphase
//     chromosome.
//
// What it stylises: the levels are nested exactly for the flight (in a real nucleus they are
// not so tidy); the histone surfaces are smooth coloured regions on a drum (really a knot of
// α-helices); close up, the nucleosome is drawn as a spool — its DNA a little slimmer and the
// octamer filling out to it, so the wrap reads as thread, each turn half sunk in the rim — and
// it holds its three-quarter view, rocking, rather than turning (the turn rests there); the octamer's colours, the DNA's blue, the band pattern (really a Giemsa stain
// on fixed cells, here drawn as if stained) and the chromosome's DAPI blue are false colour;
// a chromatid carries ~160 loops instead of ~1,000+, which are tidier petals than real loops,
// and the sisters' loops are drawn as mirror images; the chromosome is a modest 4.3 µm long;
// the label is a small glowing bead (a single dCas9–GFP is far too faint to see at the
// chromosome's scale — live imaging uses many copies at repeats).

const (
	chromatinToast    = "✦ chromatin · typing flies from DNA out to a chromosome · Enter lights up a gene"
	chromatinAnimated = false

	chrLabelFlash = 20   // ticks the label takes to land and flash
	chrLabelSay   = 45   // the readout names it this long
	chrLabelLife  = 6000 // ticks it glows for (12 min)…
	chrLabelFade  = 600  // …fading out over the last of them
	chrLabelBP    = 116  // where it binds: on N0's exit linker
	chrRockT1     = 640  // clock units per rock of the nucleosome
)

// chromatinBio remembers the label and keeps scratch buffers between frames.
type chromatinBio struct {
	label chrLabel
	zbuf  []float32
	chain *chrChain
}

// chrLabel is Enter's fluorescent label: ticks since it was brought in.
type chrLabel struct {
	on    bool
	age   int
	shift float64 // variety, per Enter: base pairs from chrLabelBP along N0's exit linker…
	fly   float64 // …and the turn of the way its bead flies in from
}

// bp is the base pair the label binds.
func (l chrLabel) bp() float64 { return chrLabelBP + l.shift }

// Variety salts (variety.go).
const (
	chrSaltGene  = 0xC4801 // which gene Enter lights, per Enter
	chrSaltStart = 0xC4802 // the level a showing opens on…
	chrSaltBack  = 0xC4803 // …and whether it is flying back in
	chrSaltFly   = 0xC4804 // the way the label's bead flies in, per Enter
)

// chrGeneShift is where along N0's exit linker Enter's gene lies, base pairs from chrLabelBP:
// 0 at seed 0, else up to 12 back towards N0 — as far as it can go and still be in view from
// the opening helix all the way through to the nucleosome.
func chrGeneShift(st ambientState) float64 {
	if st.seed == 0 {
		return 0
	}
	return -math.Round(float64(6 * (st.vary(chrSaltGene, st.eventKey()) + 1)))
}

// chrFlyIn is the way Enter's bead flies in from, turned from the classic up-and-left (0 at
// seed 0): more from above or more from the left, per Enter.
func chrFlyIn(st ambientState) float64 {
	v := st.vary(chrSaltFly, st.eventKey())
	if v > 0 {
		return float64(0.45 * v) // towards straight down from above
	}
	return float64(0.4 * v) // towards straight in from the left
}

// chrStart is the clock a showing opens at (variety, per showing): the helix, as always, at
// seed 0; else one of the six levels, held there, on the way out or the way back in.
func chrStart(seed uint32) float64 {
	if seed == 0 {
		return 0
	}
	level := varyPick(seed, chrSaltStart, 0, 6)
	total, at := 0.0, 0.0
	for i, w := range chrLegs {
		total += w
		if i < level {
			at += w
		}
	}
	u := chrHold + float64((0.5-2*chrHold)*(at/total))
	if level == 0 {
		u = 0
	}
	if varyChance(seed, chrSaltBack, 0, 0.5) && level < 5 {
		u = 1 - u
	}
	return float64(u * chrCycle)
}

// active is the label to show: the one remembered, or — if Enter came without a send (a
// preview) — one made up from the event.
func (s *chromatinBio) active(st ambientState) chrLabel {
	if s.label.on && s.label.age < chrLabelLife {
		return s.label
	}
	if st.event > 0 {
		return chrLabel{on: true, age: st.eventAge(), shift: chrGeneShift(st), fly: chrFlyIn(st)}
	}
	return chrLabel{}
}

func (s *chromatinBio) advance(st ambientState, tick int) {
	if s.label.on && s.label.age < chrLabelLife {
		s.label.age++
	}
}

func (s *chromatinBio) send(st ambientState, tick int) {
	s.label = chrLabel{on: true, shift: chrGeneShift(st), fly: chrFlyIn(st)}
}

func (s *chromatinBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawChromatin(c, an, st, s)
}

func (s *chromatinBio) readout(st ambientState, tick int) string {
	if l := s.active(st); l.on && l.age < chrLabelSay {
		return "dCas9–GFP lights up a gene"
	}
	return chrLevelName(chrLevelAt(chrClock(st)))
}

// chrLevelName is the level in view and its scale.
func chrLevelName(L float64) string {
	switch {
	case L < 0.5:
		return "double helix · 2 nm"
	case L < 1.5:
		return "nucleosome · 11 nm"
	case L < 2.5:
		return "beads on a string · 10 nm"
	case L < 3.5:
		return "30 nm fibre"
	case L < 4.5:
		return "loops on a scaffold · 300 nm"
	}
	return "chromosome · 1.4 µm"
}

// --- the flight's path ----------------------------------------------------------------------

// chrHomeT is where the flight looks at each level (before spin) and the opening view.
type chrHomeT struct {
	target [6]cv3 // 0–3 ride with chromatid A's spin; 4–5 stand still
	link   cv3    // the linker's direction at the opening view's target
	view0  cquat
	view1  cquat      // the nucleosome at three-quarters: its disc tilted to us, dyad up
	yaw    [6]float64 // the yaw of the views at levels 2 and 3, turned to meet the nucleosome's
	axis1  cv3        // the nucleosome's own axis, in the camera's frame at level 1
}

// chrQuatAngle is the angle between two rotations (radians).
func chrQuatAngle(a, b cquat) float64 {
	d := math.Abs(float64(a.w*b.w) + float64(a.x*b.x) + float64(a.y*b.y) + float64(a.z*b.z))
	return 2 * math.Acos(math.Min(1, d))
}

// chrNearest is the angle (of 720 round a turn) at which view(φ) comes closest to target.
func chrNearest(target cquat, view func(phi float64) cquat) float64 {
	best, bestA := 0.0, math.Inf(1)
	for i := 0; i < 720; i++ {
		phi := float64(2*math.Pi*float64(i)) / 720
		if a := chrQuatAngle(view(phi), target); a < bestA {
			best, bestA = phi, a
		}
	}
	return best
}

var chrHome = chrBuildHome()

func chrBuildHome() chrHomeT {
	ch := new(chrChain)
	ch.build(0, 0)
	var h chrHomeT
	p, t, _ := ch.axis(chrLabelBP - 3)
	n0 := ch.n(0)
	h.target[0], h.link = p, t
	h.target[1] = n0.c.madd(n0.d, 0.7)
	h.target[2] = chrMol(-2, 0, 0)
	h.target[3] = chrTip
	h.target[4] = cv3{40, 0, 0}
	h.target[5] = cv3{chrSisterSep / 2, chrCentroY + (chrArmP-chrArmQ)/2, 0}
	// Open on the helix as /pixel dna stands it: upright, top leaning right, seen from a
	// little above.
	base0 := cEuler(0, 0.12, -0.21).times(cquatBetween(t, cv3{0, 1, 0}))
	// The nucleosome (held still there, its turn a whole number of turns): a spool standing up
	// — its axis upright on screen, tipped 25° towards us so the top face shows — turned so the
	// dyad (H1, the linkers) faces half towards us; the wrap reads as thread round the spool.
	side := n0.e.mul(math.Cos(0.6)).madd(n0.d, math.Sin(0.6))
	toward := n0.a.mul(math.Sin(0.44)).madd(side, math.Cos(0.44))
	up := n0.a.madd(toward, -n0.a.dot(toward)).norm()
	right := up.cross(toward)
	// Leant over to the right, so the flight swings less to it from the helix and on to the
	// beads.
	h.view1 = cquatAxis(cv3{0, 0, 1}, -0.85).times(cquatFromMat(cmat3{right, up, toward}))
	h.axis1 = h.view1.mat().apply(n0.a)
	// The helix and the beads turn anyway, so their views may be had from any angle round
	// their own axes: take the ones nearest the nucleosome's, so the flight swings least.
	phi0 := chrNearest(h.view1, func(phi float64) cquat { return base0.times(cquatAxis(t, phi)) })
	h.view0 = base0.times(cquatAxis(t, phi0))
	v2 := chrViews[2]
	h.yaw[2] = chrNearest(h.view1, func(phi float64) cquat { return cEuler(phi, v2[1], v2[2]) })
	if h.yaw[2] > math.Pi {
		h.yaw[2] -= 2 * math.Pi
	}
	h.yaw[3] = float64(0.5 * h.yaw[2]) // and back to facing the chromosome by the loops
	return h
}

// chrScene is one frame's setup: where we are on the flight and how the world projects.
type chrScene struct {
	c          *dotCanvas
	box        chrBox
	L, t, spin float64
	camA, camW chrCam // chromatid A's world (spinning) and the still world
	bg         cv3    // the point the background zooms about
	p          *chrPainter
	ch         *chrChain
	light      cv3 // towards the light, in camera space
	label      chrLabel
}

func chrSetup(c *dotCanvas, an spaceAnchor, st ambientState, s *chromatinBio) *chrScene {
	t := chrClock(st)
	L := chrLevelAt(t)
	spin := chrSpin(t)
	box := chrBoxOf(c, an)
	// The light, fixed to the view: from the upper left, but round to the upper right at the
	// nucleosome, whose face leans that way.
	light := lerp3(cv3{-0.52, 0.62, 0.59}, cv3{0.5, 0.5, 0.7}, chrSpool(L)).norm()
	sc := &chrScene{c: c, box: box, L: L, t: t, spin: spin, light: light}
	i := int(math.Floor(L))
	if i > 4 {
		i = 4
	}
	if i < 0 {
		i = 0
	}
	h := chrSmooth(0, 1, L-float64(i))
	// The point looked at slides across on a curve that keeps its drift across the screen
	// steady while the zoom changes many-fold (most of the slide comes once zoomed out).
	pan := h
	if r := box.k[i] / box.k[i+1]; r > 1.05 {
		pan = (chrExp(float64(h*chrLn(r))) - 1) / (r - 1)
	}
	spinA := cRotY(spin)
	at := func(j int) cv3 {
		if j <= 3 {
			return spinA.apply(chrHome.target[j])
		}
		return chrHome.target[j]
	}
	tgt := lerp3(at(i), at(i+1), pan)
	sc.bg = lerp3(chrHome.target[i], chrHome.target[i+1], pan)
	// The view: each level's angle, blended; near the helix the turn is about the linker's own
	// axis rather than the chromatid's; out at the loops and the chromosome it rocks gently.
	view := func(j int) cquat {
		switch j {
		case 0:
			return chrHome.view0
		case 1:
			return chrHome.view1
		}
		v := chrViews[j]
		return cEuler(v[0]+chrHome.yaw[j], v[1], v[2])
	}
	q := cnlerp(view(i), view(i+1), h)
	// The nucleosome turns gently back and forth about its own axis, so its face and the wrap
	// keep their angle to us (never face-on, never edge-on) while the spool turns.
	if a := float64(0.55 * chrBump(0.55, 0.85, 1.3, 1.6, L)); a > 0 {
		q = cquatAxis(chrHome.axis1, float64(a*math.Sin(2*math.Pi*wrapModF(t/chrRockT1, 1)))).times(q)
	}
	rock := float64(0.34*chrSmooth(3.4, 4.6, L)) * math.Sin(2*math.Pi*wrapModF(t/chrRockT, 1))
	q = q.times(cquatAxis(cv3{0, 1, 0}, rock))
	if w0 := 1 - chrSmooth(0.05, 0.95, L); w0 > 0 {
		own := cquatAxis(chrHome.link, spin).times(cquatAxis(cv3{0, 1, 0}, -spin))
		q = q.times(cnlerp(cquat{w: 1}, own, w0))
	}
	rot := q.mat()
	k := box.zoom(L)
	sc.camW = chrCam{rot: rot, t: tgt, k: k, cx: box.cx, cy: box.cy}
	sc.camA = chrCam{rot: rot.times(spinA), t: cRotY(-spin).apply(tgt), k: k, cx: box.cx, cy: box.cy}
	sc.p = newChrPainter(c, s.zbuf, box.top, box.bottom)
	s.zbuf = sc.p.z
	if s.chain == nil {
		s.chain = new(chrChain)
	}
	sc.ch = s.chain
	sc.label = s.active(st)
	return sc
}

func drawChromatin(c *dotCanvas, an spaceAnchor, st ambientState, s *chromatinBio) {
	sc := chrSetup(c, an, st, s)
	sc.background()
	L := sc.L
	if mol := 1 - chrSmooth(3.2, 3.62, L); mol > 0 {
		sc.ch.build(L, float64(0.8*chrSmall(sc.camA.k)))
		sc.molecules(mol)
	}
	if L > 3.0 {
		sc.loops()
	}
	if L > 4.15 {
		sc.chromosome()
	}
	sc.drawLabel()
}
