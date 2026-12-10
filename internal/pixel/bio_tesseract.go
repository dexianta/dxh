package pixel

import "fmt"

// ---------------------------------------------------------------------------------------
// /pixel tesseract: the regular convex 4-polytopes, turning in four dimensions. One big
// wireframe fills the open space: its edges are lit tubes, its vertices small bright beads,
// each edge coloured by the fourth coordinate w — indigo on the far side of 4-space, through
// cyan and gold, to coral on the side nearest the 4D eye — and shaded by its 3D depth, the
// far edges dim and thin, crossings opening a hair's gap behind the nearer edge. A faint ring
// is the outline of the circumscribed 3-sphere, the boundary every vertex stays inside.
//
// At rest it turns slowly in a double rotation — the xw and yz planes at once — so the
// tesseract shows its famous cube within a cube, and the inner cube swells through the outer
// one as the hypercube turns itself inside out (nothing passes through anything in 4D: it is
// the projection that turns). Typing spins it faster. Enter morphs to the next polytope in
// the tour — the edges draw back into the vertices, and the next figure's edges grow out of
// its own — in the same place and framing; a burst of messages steps it at most once (it
// waits out the morph and a short hold). Left alone, it moves on every few minutes:
// tesseract → 16-cell → 24-cell → 600-cell → 120-cell → 5-cell → tesseract. The readout
// names the polytope, then its counts, then a fact.
//
// What it gets right:
//   - Ludwig Schläfli (c. 1852, published 1901) found that there are exactly six regular
//     convex polytopes in four dimensions; his symbols {p,q,r} say the faces are p-gons, q of
//     them round each vertex of a cell, r cells round each edge.
//   - The six, with vertices V, edges E, faces F and cells C — V − E + F − C = 0 for every
//     one (the Euler characteristic of the 3-sphere, their boundary, is 0):
//     5-cell {3,3,3}: 5, 10, 10, 5 tetrahedra — the 4-simplex, self-dual;
//     tesseract (8-cell) {4,3,3}: 16, 32, 24, 8 cubes — dual to the 16-cell;
//     16-cell {3,3,4}: 8, 24, 32, 16 tetrahedra — the 4D cross-polytope;
//     24-cell {3,4,3}: 24, 96, 96, 24 octahedra — self-dual, with no 3D analogue;
//     120-cell {5,3,3}: 600, 1200, 720, 120 dodecahedra — dual to the 600-cell;
//     600-cell {3,3,5}: 120, 720, 1200, 600 tetrahedra.
//     Duality swaps V with C and E with F (and reverses the symbol).
//   - The vertices are exact: the tesseract (±½, ±½, ±½, ±½); the 16-cell ±1 on each axis;
//     the 24-cell both together; the 600-cell those 24 and the even permutations of
//     ½(±φ, ±1, ±1/φ, 0) — as quaternions, the binary icosahedral group; the 120-cell its
//     classical 600 points (circumradius √8) mirrored so each sits at the centre of one of
//     the 600-cell's tetrahedra. Edges join the nearest pairs, and the tests
//     count every vertex, edge, face (planar edge cycles) and cell (the vertices touching
//     the dual's vertex directions), and check the symbols and Euler's 0.
//   - Each vertex has as many edges as the vertex figure {q,r} has vertices: 4 (tesseract,
//     120-cell, 5-cell), 6 (16-cell), 8 (24-cell), 12 (600-cell).
//   - The projection is a true perspective from a point on the w axis into 3-space, then a
//     true perspective into the picture; straight edges stay straight. The two rotations
//     are in completely orthogonal planes (xw and yz) — a double rotation, which has no 3D
//     counterpart.
//
// What it stylises: the tubes and beads have thickness (edges have none), the w colours and
// depth fading are cues rather than anything physical, the yz plane turns at 1/φ² of the xw
// rate (any ratio makes a valid double rotation), and the morph between polytopes is a
// dissolve, not a geometric transformation.

const (
	tesseractToast    = "✦ tesseract · 4D polytopes in a double rotation · typing spins · Enter: next one"
	tesseractAnimated = false
)

// The tour's pace, in ticks (120 ms).
const (
	tessMorphTicks = 34   // Enter's morph, ~4 s
	tessCoolTicks  = 40   // after a morph, Enter waits this long before stepping again
	tessHoldTicks  = 1500 // left alone, each polytope stays three minutes
	tessReadSpan   = 2.8  // idle drift per readout line (~8 s)
)

// tesseractBio is where the tour has got to. The zero value shows the tesseract at rest.
type tesseractBio struct {
	at    int // the polytope in view (a tour index)
	to    int // the one morphing in, while morph > 0
	morph int // ticks into the morph (0: none)
	cool  int // ticks before Enter may step the tour again
	held  int // ticks since the polytope last changed
	begun bool
	zbuf  []int16
	front []int32
	proj  []tessProj
}

// begin opens the tour, once, on the showing's first polytope (variety): the tesseract at
// seed 0 (where at is left as it is), otherwise one of tessOpeners.
func (s *tesseractBio) begin(st ambientState) {
	if s.begun {
		return
	}
	s.begun = true
	if st.seed != 0 && s.morph == 0 {
		s.at = tessFirst(st.seed)
	}
}

// shown is the polytope in view, without beginning the tour (for trivia, which only reads).
func (s *tesseractBio) shown(st ambientState) int {
	if !s.begun && st.seed != 0 && s.morph == 0 {
		return tessFirst(st.seed)
	}
	return s.at
}

// tessOpeners are the polytopes a showing may open on: all but the 120-cell, whose 600
// corners are a lot to meet first (the tour still comes to it).
var tessOpeners = [...]int{tessT8, tessT16, tessT24, tessT600, tessT5}

func tessFirst(seed uint32) int { return tessOpeners[varyPick(seed, 0x9B01, 0, len(tessOpeners))] }

func (s *tesseractBio) step() {
	s.to = (s.at + 1) % tessTour
	s.morph = 1
	s.held = 0
}

func (s *tesseractBio) advance(st ambientState, tick int) {
	s.begin(st)
	if s.morph > 0 {
		s.morph++
		if s.morph >= tessMorphTicks {
			s.at, s.morph, s.held, s.cool = s.to, 0, 0, tessCoolTicks
		}
		return
	}
	if s.cool > 0 {
		s.cool--
	}
	s.held++
	if s.held >= tessHoldTicks {
		s.step()
	}
}

// send steps the tour on, unless a morph is under way or only just done.
func (s *tesseractBio) send(st ambientState, tick int) {
	s.begin(st)
	if s.morph > 0 || s.cool > 0 {
		return
	}
	s.step()
}

// morphT is the morph's progress, 0..1 (0 when there is none).
func (s *tesseractBio) morphT() float64 {
	if s.morph <= 0 {
		return 0
	}
	return float64(s.morph) / tessMorphTicks
}

func (s *tesseractBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	s.begin(st)
	drawTesseract(c, an, st, s)
}

func (s *tesseractBio) readout(st ambientState, tick int) string {
	s.begin(st)
	ps := tessPolytopes()
	if s.morph > 0 {
		p := ps[s.to]
		return "→ " + p.name + " " + p.schlafli
	}
	p := ps[s.at]
	switch int(wrapModF(st.drift/tessReadSpan, 3)) {
	case 1:
		return tessCounts(p)
	case 2:
		return p.fact
	}
	if s.at == tessT8 {
		return "8-cell " + p.schlafli // the HUD already says "tesseract"
	}
	return p.name + " " + p.schlafli
}

// tessCounts is "16v 32e 24f 8c".
func tessCounts(p *tessPoly) string {
	return fmt.Sprintf("%dv %de %df %dc", p.v, p.e, p.f, p.c)
}

// tessEase splits the morph: the old figure draws back into its vertices over the first
// 60%, the new one grows out of its own from 30%, so there is always a figure to see.
func tessEase(t float64) (out, in float64) {
	return 1 - dnaSmooth(0, 0.6, t), dnaSmooth(0.3, 1, t)
}
