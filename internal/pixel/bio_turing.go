package pixel

// ---------------------------------------------------------------------------------------
// /pixel turing: a patch of skin patterning itself by reaction–diffusion. Two chemicals react
// and spread across a small periodic grid (a torus, tiled across the canvas); the pattern
// they make is drawn as pigment, lit from the upper left, at full strength in a soft-edged
// patch in the open space and faintly beyond it. Over about 23 minutes at rest the reaction's
// rates walk round six named regimes of the Gray–Scott model: leopard spots → labyrinth →
// holes → coral → mitosis → worms → back. (A varied showing opens on leopard spots too, but
// walks the other five in its own order each lap, and lays its opening spots and the points
// the regimes bloom from out its own way.) Each new regime blooms out from a point near the
// middle (about 100 s), then holds (about 130 s). Typing runs the chemistry faster (5 steps a
// tick at rest, up to 20). Enter wipes a patch clean, leaving one seed in its middle, and the
// pattern grows back into it.
//
// What it gets right:
//   - Turing's mechanism (A. M. Turing, "The Chemical Basis of Morphogenesis", 1952): two
//     substances that react and diffuse can turn a uniform mixture into a stationary pattern.
//     The uniform state is stable without diffusion, but diffusion destabilises it when the
//     inhibiting influence spreads faster than the activator: local activation, long-range
//     inhibition. The pattern's wavelength comes from the rates, not the size of the tissue:
//     here spots and stripes keep the same spacing at every canvas size.
//   - The model is Gray–Scott (Gray & Scott, 1983–85; mapped by J. E. Pearson, "Complex
//     Patterns in a Simple System", Science 1993). The reactions are U + 2V → 3V (v is
//     autocatalytic) and V → P, in a reactor fed with U at rate F:
//     ∂u/∂t = Du∇²u − uv² + F(1−u),   ∂v/∂t = Dv∇²v + uv² − (F+k)v.
//     As in Pearson's runs Du = 2Dv (0.192 and 0.096 cells² a step here, with an isotropic
//     3×3 Laplacian, against Pearson's 0.2 and 0.1) and dt = 1. The substrate u spreads twice
//     as fast as the pattern-maker v and is used up around every spot: inhibition by
//     depletion. The faint grain on the bare skin is u, thinning where the pattern has used
//     it up.
//   - The regimes, each checked by growing it from Pearson-style seeds (TestTuringRegimesPNG):
//     leopard spots F .030 k .062; labyrinth F .029 k .057; holes (the negative of spots)
//     F .039 k .058; coral F .0545 k .062 (Karl Sims' "coral growth"); mitosis F .0367
//     k .0649, whose spots grow, elongate and split in two (self-replicating spots, also seen
//     in a real gel reactor: Lee, McCormick, Pearson & Swinney, Nature 1994); worms F .078
//     k .061. Spots, stripes and labyrinths in real chemistry: Castets, Dulos, Boissonade &
//     De Kepper (1990), Ouyang & Swinney (1991), in the CIMA reaction.
//   - History matters: the same rates can hold a maze or a field of spots depending on what
//     was there before, so a settled maze barely changes when only the rates move. That is
//     why each transition sweeps a front across the skin that melts the old pattern (see the
//     liberties) and the new regime regrows from the fragments in its own way.
//   - Biology: walking the rates is what an allelic series does. Zebrafish carrying
//     different alleles of leopard (connexin 41.8) have stripes, broken stripes, labyrinths
//     or spots, as a reaction–diffusion model predicts when one parameter shifts (Asai et al.,
//     1999; Watanabe et al., 2006). The angelfish Pomacanthus rearranges its stripes as it
//     grows, as such a model predicts (Kondo & Asai, Nature 1995). When pigment cells are
//     killed with a laser in a patch of zebrafish skin, they grow back and the stripes
//     re-form (Yamaguchi, Yoshimoto & Kondo, PNAS 2007): Enter. Turing-type mechanisms are
//     also behind the spacing of hair follicles (WNT/DKK, Sick et al., 2006), digits
//     (Bmp–Sox9–Wnt, Raspopovic et al., 2014), and ideas about mammal coats since Murray (1981).
//
// Liberties: strictly, Turing's instability needs a uniform state for diffusion to
// destabilise. Gray–Scott's bare state (u = 1, v = 0) is stable to small disturbances at
// every F and k, and at most of these rates it is the only uniform state (they lie past the
// saddle-node line F = 4(F+k)²), so the spots, labyrinths and worms here grow from finite
// seeds and spread, a close cousin of Turing's mechanism with the same local activation and
// depletion-driven inhibition; only under holes is there a second uniform state that breaks
// up in Turing's way. Gray–Scott is a model chemistry, not the molecules (or, in fish, the
// interacting pigment cells) of any animal. "Coral", "worms", "holes" and "mitosis" are the
// reaction–diffusion community's descriptive names (Pearson, Munafo, Sims), not biology,
// and "leopard" spots are plain spots, not a leopard's rosettes. The walk through the rates,
// the blooming front, and the band of raised kill rate (+.006) that melts the old pattern
// at the front are devices of the scene; the colours are an artist's choice per regime.
// The opening is seeded with spots at roughly their own spacing and relaxed for 380 steps,
// so the first frame is a field of young spots, some still dividing, that settles into an
// even leopard pattern over the next minute or so.
//
// The simulation lives in bio_turing_sim.go (float32, written so that native and
// WebAssembly round identically) and is drawn by bio_turing_draw.go.

const (
	turingToast    = "✦ turing · typing speeds up the chemistry · Enter wipes a patch to regrow"
	turingAnimated = true // the chemistry moves on every tick

	turTrans    = 4200 // steps a transition takes (the new regime blooms out from a point)…
	turHold     = 5400 // …and then holds
	turSegment  = turTrans + turHold
	turWarm     = 380  // steps the opening pattern relaxes before the first frame
	turIdleRate = 5.0  // steps per tick at rest…
	turTypeRate = 15.0 // …plus this many flat out
	turWound    = 22.0 // Enter: the radius of the wiped patch (cells)
	turSpace    = 14.0 // the opening seeds' spacing (cells): they divide into spots as it warms
	turOpenAt   = turTrans + 1500
	turMelt     = float32(0.006) // how much the front raises the kill rate
)

// turRegime is a named point on Pearson's map of the Gray–Scott model.
type turRegime struct {
	name      string
	f, k      float32
	body, rim pixelMat
	fk        string // the rates as the readout shows them
}

// The walk: each regime blooms out of the last, then holds.
var turRegimes = [...]turRegime{
	{"leopard", 0.030, 0.062, matTurOchre, matTurGold, "f .030 k .062"},
	{"labyrinth", 0.029, 0.057, matTurIndigo, matTurSilver, "f .029 k .057"},
	{"holes", 0.039, 0.058, matTurCoral, matTurPeach, "f .039 k .058"},
	{"coral", 0.0545, 0.062, matTurCoral, matTurGold, "f .0545 k .062"},
	{"mitosis", 0.0367, 0.0649, matTurIndigo, matTurGold, "f .0367 k .0649"},
	{"worms", 0.078, 0.061, matTurOchre, matTurPeach, "f .078 k .061"},
}

type turingBio struct {
	fld   *turField
	steps int     // simulation steps taken (the walk's clock)
	acc   float64 // fractional steps carried between ticks
	seg   int     // the segment whose feed/kill map fld holds (-1: none yet)
	phase float32 // …and how far into its transition
	bloom *turBloom

	wounds         int // Enter presses (seeds where the next wound goes)
	woundX, woundY float64
	woundR         float64 // the last wound's radius (cells)
	woundAt        int     // step the last wound was made (-1: none)

	scratch turLayers // draw's working buffers (no state: rebuilt every frame)
	seed    uint32    // the showing the skin was set up for
}

// turSched is where the walk is at step n: segment seg (regime seg mod len, blooming out of
// the one before) and how far through its transition (1 once it holds).
func turSched(n int) (seg int, p float64) {
	seg = n / turSegment
	into := n - seg*turSegment
	return seg, clampF(float64(into)/turTrans, 0, 1)
}

// turRegimeIdx is which regime segment seg holds. Every lap of the walk opens on leopard
// spots; the classic walk (seed 0) then goes labyrinth, holes, coral, mitosis, worms, and a
// varied showing takes those five in its own order each lap.
func turRegimeIdx(seed uint32, seg int) int {
	n := len(turRegimes)
	r := wrapMod(seg, n)
	if seed == 0 || r == 0 {
		return r
	}
	lap := (seg - r) / n
	order := [len(turRegimes) - 1]int{1, 2, 3, 4, 5}
	for i := len(order) - 1; i > 0; i-- { // a shuffle keyed on the lap
		j := varyPick(seed, 6141, lap*8+i, i+1)
		order[i], order[j] = order[j], order[i]
	}
	return order[r-1]
}

func turRegimeOf(seed uint32, seg int) turRegime { return turRegimes[turRegimeIdx(seed, seg)] }

func (s *turingBio) ensure(st ambientState) {
	if s.fld != nil && s.seed == st.seed {
		return
	}
	*s = turingBio{seg: -1, woundAt: -1, scratch: s.scratch, seed: st.seed}
	s.fld = newTurField()
	s.steps = turOpenAt - turWarm
	s.syncParams()
	turSeedSpots(s.fld, st.mix(uint32(wrapModF(st.pos, 1<<16))))
	for i := 0; i < turWarm; i++ {
		s.fld.step(1)
	}
	s.steps += turWarm
}

// syncParams loads the feed/kill map for the current step.
func (s *turingBio) syncParams() {
	seg, p := turSched(s.steps)
	if seg == s.seg && float32(p) == s.phase {
		return
	}
	if seg != s.seg {
		s.bloom = newTurBloom(seg, s.seed)
	}
	s.seg, s.phase = seg, float32(p)
	from, to := turRegimeOf(s.seed, seg-1), turRegimeOf(s.seed, seg)
	if p >= 1 {
		s.fld.setFK(to.f, to.k)
		return
	}
	b := s.bloom
	for i := range s.fld.f {
		m := b.mix(i, float32(p))
		s.fld.f[i] = from.f + float32((to.f-from.f)*m)
		melt := float32(float32(4*m) * (1 - m)) // the front itself: a band where the old pattern dissolves
		s.fld.k[i] = from.k + float32((to.k-from.k)*m) + float32(turMelt*melt)
	}
}

func turStepsPerTick(st ambientState) float64 { return turIdleRate + turTypeRate*st.energy() }

func (s *turingBio) advance(st ambientState, tick int) {
	s.ensure(st)
	s.acc += turStepsPerTick(st)
	n := int(s.acc)
	s.acc -= float64(n)
	for ; n > 0; n-- {
		s.fld.step(1)
		s.steps++
		if s.steps%60 == 0 {
			s.syncParams()
		}
		if s.steps%200 == 0 {
			s.rescue()
		}
	}
	s.syncParams()
}

// rescue sows a few fresh spots if the pattern has all but died out (a walk can cross
// ground where nothing survives for a while).
func (s *turingBio) rescue() {
	var sum float32
	for y := 0; y < turN; y += 4 {
		for x := 0; x < turN; x += 4 {
			sum += s.fld.v[turAt(x, y)]
		}
	}
	if sum > 2 {
		return
	}
	for i := 0; i < 6; i++ {
		turDrop(s.fld, hash01(s.steps+i, 6101)*turN, hash01(s.steps+i, 6102)*turN, 3)
	}
}

// send is Enter: a patch of skin is wiped clean (as a laser ablates pigment cells) and the
// pattern regrows into it from its edges.
func (s *turingBio) send(st ambientState, tick int) {
	s.ensure(st)
	s.wounds++
	// Each wound somewhere else near the middle, and a little smaller or larger.
	h := int(wrapModF(st.eventPos, 1<<20)) + s.wounds*31
	s.woundX = turN/2 + (hash01(h, st.mix(6111))-0.5)*30
	s.woundY = turN/2 + (hash01(h, st.mix(6112))-0.5)*30
	s.woundR = turWound * (1 + float64(0.2*st.vary(6113, h)))
	s.woundAt = s.steps
	turWipe(s.fld, s.woundX, s.woundY, s.woundR)
	turDrop(s.fld, s.woundX, s.woundY, 3.5)
}

func (s *turingBio) readout(st ambientState, tick int) string {
	s.ensure(st)
	if st.event > 0 && s.woundAt >= 0 {
		return "wiped · regrowing"
	}
	seg, p := turSched(s.steps)
	to := turRegimeOf(s.seed, seg)
	if p < 1 {
		return turRegimeOf(s.seed, seg-1).name + " → " + to.name
	}
	return to.name + " · " + to.fk
}
