package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel penrose: an endless zoom into a Penrose tiling of kites and darts, drawn as a round
// medallion — a rose window — centred on the "sun", five kites meeting head to head, the one
// point of the plane the tiling is symmetric about (it looks the same turned by 72°, and in
// a mirror). The kites are left dark inside fine periwinkle outlines, the darts washed in
// rose, so their stars and bow ties read at a glance; over them run Penrose's matching arcs,
// gold round the kites' heads and the darts' tips, teal round the kites' tails and the darts'
// notches, joining across the edges into smooth curves and closed rings (round the sun,
// concentric circles). A slow shimmer crosses the arcs: five waves at 72° to one another,
// the way a quasicrystal's density adds up from its five-fold diffraction peaks. Beyond the
// medallion the tiling goes on as a faint dotted texture: the plane never ends.
//
// Typing zooms in (a generation every ~560 dots typed, about 190 keystrokes; flat out about
// 21 s); at rest it creeps on by itself (a generation every ~2½ minutes, the whole loop in
// about 10). The tiles swell to φ times their size; the cuts the next generation will make
// show faintly, like cracks; then a ring spreads slowly out from the centre to the rim, and
// behind it every tile has split into the next generation's kites and darts, φ times
// smaller, with their own arcs — so the picture never runs out. Enter sends a light out from the centre along
// the matching curves, a bright head trailing a glow: it spreads across the plane and runs
// along the curves twice as fast, so each ring round the centre lights all at once as the
// light reaches it and the curves leading outwards carry it ahead, drawing out the long
// "worms"; in about a second it reaches the rim, and it has faded by two, in the picture
// as it is. The readout is the depth, in powers of φ ("×φ^7.4 · kites:darts → φ"), and
// "arcs join: rings and worms" during Enter.
//
// Why kites and darts (P2) rather than rhombs (P3): their matching arcs are the classic
// decoration that closes into circles, and the infinite sun is a P2 tiling with exact
// five-fold symmetry whose deflations cycle sun → star → sun, so the zoom loops exactly.
//
// What it gets right (bio_penrose_test.go checks all of it numerically, bar the recurrence
// of patches and the history):
//   - Roger Penrose's aperiodic tiles (1974; the kites and darts, made famous by Martin
//     Gardner in 1977). The kite's angles are 72°, 72°, 72° and 144°, the dart's 72°, 36°,
//     216° and 36°; both have long edges φ and short edges 1, φ = (1 + √5)/2. Cut along
//     their axes they are Robinson triangles: a golden triangle (36°, 72°, 72°) and a golden
//     gnomon (36°, 36°, 108°).
//   - The tiling is built by substitution (deflation), exactly: half a kite becomes two
//     half kites and a half dart, half a dart a half kite and a half dart, every edge φ
//     times shorter; every old edge is a union of new ones. So kites and darts come in the
//     ratio of the matrix [[2 1] [1 1]]'s eigenvector: kites : darts → φ (Fibonacci
//     numbers: a kite deflates to 2 kites and 1 dart, then 5:3, 13:8, 34:21, …). All vertices are computed in the integers of Z[ω],
//     ω = e^{iπ/5}, where φ = ω + ω⁻¹ — no rounding at all until a point is drawn.
//   - The sun deflates to the "star" (five darts tip to tip) and the star back to the sun,
//     φ² smaller and turned 36°; two generations more and it is the sun as it was, φ⁴
//     smaller. That is why the zoom loops: four generations, the same picture.
//   - Five-fold symmetry about the centre (and a mirror), and no other: it is aperiodic, no
//     translation maps it onto itself, though every patch recurs, near any point, infinitely
//     often.
//   - The matching rules: the arcs. Kites and darts could tile periodically (a kite and a
//     dart make a rhombus); requiring the arcs to run on across every edge forbids that and
//     forces a Penrose tiling. Round the kite's head the arc's radius is 1 and round its tail 1/φ;
//     round the dart's tip 1/φ and round its notch 1/φ²: each cuts its edges in the golden
//     ratio, and every arc meets another of its colour exactly where it leaves its tile.
//   - Shechtman's quasicrystals (1982, Nobel Prize in Chemistry 2011): an Al–Mn alloy whose
//     electron diffraction showed ten-fold symmetry, impossible for a periodic crystal. The
//     tiling's vertices diffract the same way: sharp Bragg peaks, ten-fold symmetric.
//
// Related, not drawn (and not tested): Ammann bars (Robert Ammann, 1970s: straight segments
// in each tile that join into five grids of parallel lines spaced long and short in a
// Fibonacci sequence) and de Bruijn's pentagrid (1981: the rhomb tiling is the dual of five
// grids of parallel lines, and so a slice of a five-dimensional lattice).
//
// What it stylises: tiles are drawn with short edges of about 7–24 dots so the arcs read; the shimmer is a
// light over the tiling, not part of it; the hand-over to the next generation is a ring
// spreading from the centre, where in the mathematics every tile splits at once.
//
// The arithmetic is in bio_penrose_tiles.go, the painting in bio_penrose_draw.go, the
// curves Enter lights in bio_penrose_arcs.go.

const (
	penroseToast    = "✦ penrose · typing zooms into the kites and darts · Enter lights the matching arcs"
	penroseAnimated = false

	penTypeLevel = 560.0 // dots typed per generation of the zoom…
	penIdleLevel = 48.0  // …or units of idle drift (0.04 a tick: about 2½ minutes)
	penLoop      = 4.0   // generations before the picture repeats exactly
	penOpen      = 0.12  // where a fresh clock opens (generations)
)

// penDepth is how many generations the zoom has gone down (it grows without bound).
func penDepth(st ambientState) float64 {
	return float64(st.pos/penTypeLevel) + float64(st.drift/penIdleLevel) + penOpen
}

// penClock is where in the four-generation loop the zoom is (0 … 4).
func penClock(st ambientState) float64 { return wrapModF(penDepth(st), penLoop) }

// penroseBio keeps scratch space for drawing (no state of its own: a frame is a function of
// the clock and Enter's event alone).
type penroseBio struct {
	scratch penScratch
}

func (s *penroseBio) advance(st ambientState, tick int) {}

// send is Enter: Motion's event is all the light along the arcs needs.
func (s *penroseBio) send(st ambientState, tick int) {}

func (s *penroseBio) readout(st ambientState, tick int) string {
	if st.event > 0 {
		return "arcs join: rings and worms"
	}
	// The depth so far, in powers of φ (at most six characters, however long the clock).
	d := penDepth(st)
	depth := fmt.Sprintf("%.1f", math.Floor(d*10)/10)
	switch {
	case d >= 1e6:
		depth = fmt.Sprintf("%.0e", d)
	case d >= 1000:
		depth = fmt.Sprintf("%.0f", math.Floor(d))
	}
	return "×φ^" + depth + " · kites:darts → φ"
}

func (s *penroseBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawPenrose(c, an, st, &s.scratch)
}
