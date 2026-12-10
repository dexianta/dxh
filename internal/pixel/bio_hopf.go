package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel hopf: the Hopf fibration. The 3-sphere S³ — the unit vectors (z1, z2) of ℂ² — is
// filled exactly once by great circles, one over every point of the ordinary sphere S²;
// projected stereographically into space those circles become the picture: round rings, every
// one linked once with every other. The fibres drawn sit over two arcs of latitude on S² (the
// inset, lower left, shows them in their colours): 22 over most of a circle at 85° from the
// north pole sweep out a big twisted band of a torus, and 12 over the longitudes it leaves out,
// at 50°, a smaller pale torus nested inside, seen through the band's gap; the north pole's fibre,
// the unit circle, is their common core (white, fine), and the south pole's is the straight
// line through the hole — a circle through infinity (grey). Every fibre is a glossy tube,
// coloured as in Niles Johnson's pictures — hue by its base point's longitude, lightness by
// latitude (the inner torus pale) — lit from the upper left with the torus's sheen on its
// shoulder, its inside and far side thinning into the dark.
//
// At rest S³ turns slowly: the base points flow round their circles of latitude, so every
// fibre glides round its torus into the next one's place (once round in ~3 min), while a
// slower turn leans the circles' axis a little off the pole and back so the tori breathe into
// Dupin cyclides; the camera bobs. Typing speeds the flow. Enter (in place, ~4 s): one fibre
// lights white from one point round both ways (its hidden back dashed, x-ray style), the
// disc it bounds fades in, and where a second fibre passes through that disc — once — a spark
// flares and the second lights up pale in its hue, the two shown linked, while the rest
// steps back half-greyed; then all returns as it was.
//
// What it gets right:
//   - Hopf (1931): the map h(z1, z2) = (2·z1·z̄2, |z1|² − |z2|²) takes S³ ⊂ ℂ² onto S² ⊂ ℂ×ℝ;
//     the fibre over each point is the circle e^{iξ}·(z1, z2), a great circle of S³ (tested).
//   - Stereographic projection from (0, 0, 0, 1) carries circles to circles (or a line, for
//     the circle through the pole); the fibre over a point θ from the north pole becomes a
//     circle of radius 1/cos(θ/2), its centre tan(θ/2) from the origin.
//   - The fibres over a circle of latitude fill a torus of revolution (major radius
//     1/cos(θ/2), minor tan(θ/2)) and lie on it as Villarceau circles, each winding once round
//     both ways (tested); the tori nest round the north pole's fibre, the unit circle.
//   - Any two fibres are linked with linking number 1 — the Hopf invariant of h, which is why
//     h is not homotopic to a constant and π₃(S²) ≠ 0 — so each passes exactly once through
//     the disc another bounds (Gauss's linking integral, tested pairwise).
//   - A unitary turn of ℂ² turns S³ carrying fibres to fibres and S² by the matching rotation
//     (SU(2) → SO(3)): the motion is exactly that, and the inset follows it.
//   - Where it turns up: the unit quaternions double-covering rotations (S³ → SO(3)); a
//     qubit's states (normalised amplitudes modulo phase = the Bloch sphere); Dirac's magnetic
//     monopole (the charge-1 U(1) bundle over S²); rigid-body and Kepler-problem symmetries;
//     Hopfions — knotted light fields and liquid-crystal and magnetic solitons.
//
// What it stylises: the fibres are tubes (real fibres are 1-dimensional) and only 36 of a
// continuum; tubes thin where they crowd on screen; the colours are 6 hues by longitude, not
// a smooth wheel, in two lightnesses, not a gradient; shade is shown by thinning, not
// darkening (the palette holds 12 colours); the camera has a mild perspective; the cyclide
// breathing is kept small so no fibre swells past the frame.

const (
	hopfToast    = "✦ hopf · every pair of circles links once · typing turns S³ · Enter links two fibres"
	hopfAnimated = false
)

// hopfBio remembers Enter's pair and a scratch depth buffer.
type hopfBio struct {
	story hopfStory
	buf   hopfBuf // scratch
}

// hopfStory is Enter's moment: fibres a and b (indices into the base points) lit in turn.
type hopfStory struct {
	on   bool
	age  int
	a, b int
}

// The pair's story, tick by tick (one tick is 120 ms).
const (
	hopfEvA      = 0  // fibre a starts to light, outwards both ways from one point…
	hopfEvAFull  = 10 // …and is lit all round
	hopfEvDisc   = 5  // the disc a bounds fades in…
	hopfEvDiscIn = 13 // …and is there
	hopfEvPierce = 13 // b passes through it here: a spark…
	hopfEvBFull  = 23 // …and b lights from there, round to the far side
	hopfEvFade   = 28 // both fade back to their colours
	hopfEvEnd    = 36
)

func (s hopfStory) focus() float64 {
	a := float64(s.age)
	return dnaSmooth(-1, 4, a) * (1 - dnaSmooth(hopfEvFade, hopfEvEnd, a))
}

// active is the story to show: the one under way, or — if Enter came without a send (a
// preview) — one made up from the event.
func (s *hopfBio) active(st ambientState) (hopfStory, bool) {
	if s.story.on && s.story.age < hopfEvEnd {
		return s.story, true
	}
	if st.event > 0 && !(s.story.on && s.story.age < pixelEventTicks) {
		sy := hopfPickPair(hopfPoseAt(st), st)
		sy.age = st.eventAge()
		return sy, true
	}
	return hopfStory{}, false
}

// hopfPickPair chooses Enter's two fibres: on the outer torus, a third of the ring apart (so
// the two circles stand clearly apart), where the second passes through the first one's disc
// well in front and inside the picture, varied by the event. Variety: per Enter the pair may
// stand a quarter or two fifths of the ring apart instead, and the showing deals the choice
// among the best placed afresh.
func hopfPickPair(pose hopfPose, st ambientState) hopfStory {
	seed := st.eventPos
	bases := hopfBases(pose)
	rot := hopfCamera(pose, 0) // the roll doesn't change what's in front
	outer := len(hopfRingSpecs) - 1
	first, n := 0, hopfRingSpecs[outer].n
	for first < len(bases) && bases[first].ring != outer {
		first++
	}
	apart := n / 3
	if st.seed != 0 {
		apart = [3]int{n / 3, n / 4, 2 * n / 5}[st.pick(0x8A01, st.eventKey(), 3)]
	}
	best, bestScore := hopfStory{on: true, a: first, b: first + apart}, math.Inf(-1)
	salt := int(wrapModF(seed*7.31, 1<<20))
	mix := st.mix(4671)
	for j := 0; j < n; j++ {
		for _, step := range [2]int{apart, -apart} {
			k := j + step
			if k < 0 || k >= n {
				continue
			}
			a, b := first+j, first+k
			ca, cb := hopfFibreCircle(bases[a].base), hopfFibreCircle(bases[b].base)
			_, at := hopfLinks(ca, cb)
			q := rot.apply(at)
			// In front, not far off centre, the disc facing the eye a little.
			score := q.z - float64(0.35*math.Hypot(q.x, q.y))
			score += float64(0.4 * math.Abs(ca.normal().dot(rot[2])))
			score += float64(0.8 * hash01(salt+a*31+b*977, mix))
			if score > bestScore {
				best, bestScore = hopfStory{on: true, a: a, b: b}, score
			}
		}
	}
	return best
}

func (s *hopfBio) advance(st ambientState, tick int) {
	if s.story.on && s.story.age < hopfEvEnd {
		s.story.age++
	}
}

func (s *hopfBio) send(st ambientState, tick int) {
	s.story = hopfPickPair(hopfPoseAt(st), st)
}

func (s *hopfBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawHopf(c, an, st, s)
}

func (s *hopfBio) readout(st ambientState, tick int) string {
	if sy, ok := s.active(st); ok {
		switch {
		case sy.age < hopfEvPierce-1:
			return "a fibre: one great circle"
		case sy.age < hopfEvBFull:
			return "another threads its disc"
		}
		return "linked exactly once"
	}
	// At rest, the facts in turn, ~25 s each.
	switch int(wrapModF((st.drift+float64(st.pos*0.1))/10, 3)) {
	case 0:
		return fmt.Sprintf("S³ → S² · %d great circles", hopfFibreCount())
	case 1:
		return "any two fibres link once"
	}
	return "tori of Villarceau circles"
}
