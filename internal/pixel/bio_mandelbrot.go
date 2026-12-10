package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel mandelbrot: an endless dive into the Mandelbrot set. It opens on the whole set and
// flies down into Seahorse Valley, the cleft between the main cardioid and the period-2
// disc, turning slowly as it goes: past the valley's walls, the seahorses with their curled
// tails, the spirals inside the spirals, six and a half powers of ten down to a minibrot —
// a tiny copy of the whole set, period 25. The filaments round it fall away and the minibrot,
// now the whole set again, carries the dive back to where it started, so it never ends.
//
// Typing dives (a loop every ~2,400 dots typed, about 800 keystrokes; flat out about 90 s);
// at rest it creeps on by itself (a loop every ~8 minutes). Enter sends a pulse of light out
// from the set along its equipotentials: the gold rim flares and a bright band ripples out
// through the bands round the set and fades, over about two seconds, in the picture as it
// is (and Enter's surge of speed carries the dive a touch further in). The readout is the
// zoom and where you are ("×3.2e4 · seahorse tails"), and "equipotential pulse" during Enter.
//
// What it gets right:
//   - The set is the c for which z ← z² + c, from z = 0, stays bounded. Once |z| > 2 the
//     orbit is certain to escape (for |c| ≤ 2; and |c| > 2 escapes at once), so 2 is the
//     escape radius; the scene follows orbits on to |z| = 256 so its smooth colouring is
//     accurate. A point that hasn't escaped is in the set when its orbit settles onto an
//     attracting cycle (Brent's periodicity check); one still undecided at the step cap is
//     drawn as the boundary it is within a hair of.
//   - Colour is the smooth (normalised) escape count ν = n + 1 − log₂(ln|zₙ|), continuous
//     across the steps where the integer count n jumps. ν = 1 − log₂ G(c), where
//     G(c) = lim 2⁻ⁿ ln|zₙ| is the set's Green's function: the electrostatic potential round
//     the set if it were a charged conductor (0 on the set, growing like ln|c| far out). So
//     the colour bands, and Enter's pulse, run along the equipotentials, the level curves
//     of G, which hug the set ever closer as G falls to 0. Brightness is the distance estimate
//     d ≈ |zₙ|·ln|zₙ| / |dzₙ/dc| (half the usual estimate), which the Koebe ¼ theorem puts
//     within a factor of 2 either side of the true distance to the set; measured in dots,
//     the set's dust is where the boundary passes within half a dot.
//   - The main cardioid (the c with an attracting fixed point) and the period-2 disc,
//     |c + 1| ≤ ¼, are skipped exactly without iterating.
//   - The minibrot is real: its nucleus n ≈ −0.7472175904 + 0.1834834814i is where the
//     critical orbit returns exactly to 0 after 25 steps (found by Newton's method), and it
//     is an almost exact affine copy of the set, M′ ≈ n + σ·M with σ ≈ 2.613·10⁻⁷ at 7.4°.
//     σ is fitted so the copy's period-50 disc lands on the minibrot's (as the set's
//     period-2 disc), and the copy's period-75 and period-100 bulbs then land within 0.3% of
//     σ of the minibrot's. The dive is the logarithmic spiral T^u(c) = F + σ^u(c − F) about
//     the fixed point F of T(c) = n + σc, which carries the opening view exactly onto the
//     same view of the minibrot: that is why it loops. Minibrots like this fill the
//     boundary everywhere (the set is self-similar in this sense, though no part is an
//     exact copy).
//
// What it stylises: the set's interior is left dark, and where its filaments are finer than a
// dot it is drawn as the silhouette they make; each frame's colour ramp is equalised to the
// ν in view, so the bands stay balanced at every depth (and the pulse, travelling evenly
// through that ramp, crosses the view at an even pace); the hand-over from minibrot to whole
// set is a clearing spreading out over the filaments, which the copy doesn't share.
//
// Arithmetic: bio_mandelbrot_math.go (written so native and WebAssembly builds iterate to the
// bit), the dive in bio_mandelbrot_dive.go, the adaptive field in bio_mandelbrot_field.go,
// and the painting in bio_mandelbrot_draw.go.

const (
	mandelbrotToast    = "✦ mandelbrot · typing dives into seahorse valley · Enter sends a pulse along the equipotentials"
	mandelbrotAnimated = false

	mbTypeLoop = 2400.0 // dots typed per loop of the dive…
	mbIdleLoop = 160.0  // …or units of idle drift (0.04 a tick: about 8 minutes)
	mbOpenP    = 0.9668 // where a fresh clock opens (loop time): u ≈ 0.015, just into the dive, on the whole set

	// The hand-over to the whole set: from mbSeamA the deep view dissolves into the view
	// of the set itself (zoomed out by the same factor), done by mbSeamB.
	mbSeamA = 0.83
	mbSeamB = 0.92
)

// mbSeahorse is the dive's minibrot (the constants from Newton's method and the copy's fit).
var mbSeahorse = mbTarget{
	name:   "seahorse valley",
	period: 25,
	nx:     -0.74721759042906832, ny: 0.1834834814121058,
	sx: 2.5916595602915038e-07, sy: 3.3501055068940744e-08,
	ix: 3795117.3165481607, iy: -490575.36785607022,
	fx: -0.74721779022937218, fy: 0.18348350393219917,
	lnSize: -15.157511552680042,
	turn:   0.12855202897487841 + 2*math.Pi, // arg σ and one whole turn, anticlockwise
	readouts: []mbPlace{
		{-99, "the whole set"},
		{0.45, "seahorse valley"},
		{1.5, "the valley walls"},
		{2.3, "seahorses"},
		{3.2, "seahorse tails"},
		{4.2, "spirals in spirals"},
		{5.2, "a minibrot"},
	},
}

// mbClock is how far through the loop the dive is (0 … 1): the loop's time, paced by
// mbPace.
func mbClock(st ambientState) float64 {
	return mbPace(wrapModF(mbRaw(st), 1))
}

// mbRaw is the loop time unwrapped: whole loops and the time into this one.
func mbRaw(st ambientState) float64 {
	return float64(st.pos/mbTypeLoop) + float64(st.drift/mbIdleLoop) + mbOpenAt(st.seed)
}

// Variety salts (variety.go).
const (
	mbSaltOpen  = 0x3B801 // where in the dive a showing opens…
	mbSaltWhole = 0x3B802 // …or whether on the whole set, as always
	mbSaltBands = 0x3B803 // the equipotential bands' phase, per loop
	mbSaltPulse = 0x3B804 // the pulse's look, per Enter
)

// mbOpenAt is where a fresh clock opens (loop time): mbOpenP, on the whole set, at seed 0 and
// in a third of the varied showings; else somewhere down the spiralling dive, so a showing can
// open already turned and zoomed into the valley, its seahorses or their tails.
func mbOpenAt(seed uint32) float64 {
	if seed == 0 || varyChance(seed, mbSaltWhole, 0, 1.0/3) {
		return mbOpenP
	}
	return float64(0.35 * (varyJitter(seed, mbSaltOpen, 0) + 1)) // 0 … 0.7
}

// mbLoop is the number of the loop the dive is on (it turns over where mbClock wraps to 0).
func mbLoop(st ambientState) int {
	raw := mbRaw(st)
	n := math.Floor(raw)
	return int(wrapModF(n+math.Floor(mbPaceRaw(raw-n)), 1<<20))
}

// mbBands is the equipotential bands' phase (0..1) at this point of the dive: 0 at seed 0,
// else each loop's own, passing from one loop's to the next over the hand-over to the whole
// set, so the bands drift gently out (or in) to their new places rather than jumping.
func mbBands(st ambientState) float64 {
	if st.seed == 0 {
		return 0
	}
	n := mbLoop(st)
	ph := func(k int) float64 { return float64(0.5 * (st.vary(mbSaltBands, wrapMod(k, 1<<20)) + 1)) }
	a := ph(n)
	if u := mbClock(st); u > mbSeamA {
		b := ph(n + 1)
		d := wrapModF(b-a+0.5, 1) - 0.5 // the shorter way round
		a += float64(d * mbSmooth(mbSeamA, mbSeamB, u))
	}
	return wrapModF(a, 1)
}

// mbPace turns the loop's time p into the dive's place u, lingering where the spirals are
// big enough to read at terminal resolution (the seahorses and their tails, about ×10²–×10⁴,
// where the dive goes at 0.6× speed) and hurrying through the finest tangle just before the
// minibrot (1.4×). The warp is smooth and periodic, so the loop stays seamless
// and the zoom never jerks: u = p − a·sin 2π(p − p0) / 2π.
func mbPace(p float64) float64 { return wrapModF(mbPaceRaw(p), 1) }

// mbPaceRaw is mbPace before wrapping (just below 0 or past 1 near the ends of a loop).
func mbPaceRaw(p float64) float64 {
	sn, _ := mbSinCos(float64(mbTwoPi * (p - mbPaceAt)))
	return p - float64(float64(mbPaceAmp*sn)/mbTwoPi)
}

const (
	mbPaceAt  = 0.33 // the slowest place (the fastest is half a loop on)
	mbPaceAmp = 0.4  // 0.6× speed there, 1.4× opposite
)

// mandelbrotBio remembers the fields last drawn (a memo: drawing the same state twice draws
// the same frame, computed once). Enter's pulse is a function of the event alone.
type mandelbrotBio struct {
	memo mbMemo
}

func (s *mandelbrotBio) advance(st ambientState, tick int) {}

// send is Enter: Motion's event and surge are all the pulse needs.
func (s *mandelbrotBio) send(st ambientState, tick int) {}

func (s *mandelbrotBio) readout(st ambientState, tick int) string {
	if st.event > 0 {
		return "equipotential pulse"
	}
	u := mbClock(st)
	if u >= mbSeamB {
		return "×1 · the whole set again"
	}
	depth := float64(-u*mbSeahorse.lnSize) / math.Ln10
	name := ""
	for _, p := range mbSeahorse.readouts {
		if depth >= p.depth {
			name = p.name
		}
	}
	return mbZoomText(depth) + " · " + name
}

// mbZoomText writes a magnification: "×1", "×42", "×3.2e5".
func mbZoomText(depth float64) string {
	if depth < 2 {
		return fmt.Sprintf("×%.0f", mbExp(float64(depth*math.Ln10)))
	}
	e := math.Floor(depth)
	m := mbExp(float64((depth - e) * math.Ln10))
	if m >= 9.95 {
		m, e = 1, e+1
	}
	return fmt.Sprintf("×%.1fe%.0f", m, e)
}

func (s *mandelbrotBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawMandelbrot(c, an, st, s)
}
