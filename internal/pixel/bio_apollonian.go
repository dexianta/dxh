package pixel

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------------------------------
// /pixel apollonian: an endless dive into the Apollonian gasket.
//
// Three circles touch each other; the circle Descartes' theorem puts in each curvilinear
// triangle between them makes three smaller triangles, and so on for ever. The scene draws
// every circle bigger than a third of a dot as a crisp ring lit from the upper left (pale and
// white on the big near ones, deepening to indigo in the dust of the cusps), the biggest with
// their curvature written faintly inside, and dives — typing pushes, idle drifts — towards a
// point the gasket's own symmetry holds fixed, so each loop lands on exactly the picture it
// started from, a dive of ×4,867 turned by 54.6°. Its numbers are the true curvatures, whole
// numbers all the way down (the last digits once they are too long to write). Enter lights
// one Descartes quadruple at the middle of the picture: the curvilinear triangle between
// three kissing circles is drawn in gold, and the circle in it is traced round in light with
// its curvature, while the readout gives the arithmetic ("−1+2+3+2√1 = 6"). The readout
// otherwise follows the circle at the middle: "curvature 1,503 · ×1.6e2".
//
// The facts, each checked in the tests:
//   - Apollonius of Perga (c. 200 BC, "Tangencies") asked for the circles touching three given
//     ones; the gasket is his answer applied for ever.
//   - Descartes (1643, a letter to Princess Elisabeth of Bohemia): four mutually tangent
//     circles' curvatures satisfy (k₁+k₂+k₃+k₄)² = 2(k₁²+k₂²+k₃²+k₄²) (an enclosing circle
//     counts negative). Soddy rediscovered it and published it as a poem, "The Kiss Precise"
//     (Nature, 1936). So the two circles touching three given ones have curvatures
//     k₁+k₂+k₃ ± 2√(k₁k₂+k₂k₃+k₃k₁), and the one in a gap is 2(k₁+k₂+k₃) − k₄.
//   - The complex Descartes theorem (Lagarias, Mallows and Wilks, 2002): the same holds for
//     the curvature-times-centre k·z, as complex numbers — which places every circle.
//   - Integrality: start from (−1, 2, 2, 3) — the unit circle around two of radius ½ and one
//     of ⅓ — and every curvature, every k·z and every co-curvature is a whole number
//     (Graham, Lagarias, Mallows, Wilks and Yan, 2003–05).
//   - The Apollonian group: the four moves S_i (k_i → 2(the other three) − k_i), each an
//     involution and each the inversion in a circle through three points of contact, generate
//     the gasket's symmetries. The dive follows g = S₃S₁S₀S₂, a loxodromic Coxeter element:
//     it fixes q ≈ 0.3516 + 0.5689i and shrinks about it by 1/69.76, turning by −152.7°; a loop
//     is g² (curvatures ×4,867 a loop: −1, 2, 2, 3 become 1,503, 4,346, 522, 12,563).
//   - The gasket's residual set has Hausdorff dimension δ ≈ 1.305688 (McMullen, 1998): the
//     number of circles of curvature up to X grows like X^δ (Boyd; Kontorovich and Oh, 2011)
//     — counting them from 2·10⁴ to 2·10⁶ gives 1.3058.

const (
	apollonianToast    = "✦ apollonian · typing dives into the gasket · Enter lights a Descartes quadruple"
	apollonianAnimated = false

	apTypeLoop  = 2000.0 // dots typed per loop of the dive (×4,867)…
	apIdleLoop  = 120.0  // …or units of idle drift (0.04 a tick: 3,000 ticks, 6 minutes)
	apOpen      = 0.0    // where a fresh clock opens: the integer gasket itself
	apEnterSize = 0.25   // Enter's circle, as a share of the frame's short half-size
)

// apollonianBio remembers only what it can work out again: the curvatures n loops down
// (stepped on from the last loop shown) and scratch space for the circles in view.
type apollonianBio struct {
	quad  apQuad
	discs []apDrawn
	pts   []apDot
}

// apClock is the dive: loops completed n and the fraction f of the next.
func apClock(st ambientState) (int, float64) {
	a, b := st.pos/apTypeLoop, st.drift/apIdleLoop
	fa, fb := wrapModF(a, 1), wrapModF(b, 1)
	f := fa + fb + apOpenAt(st)
	n := int(a-fa) + int(b-fb)
	for f >= 1 {
		f--
		n++
	}
	return n, f
}

// apOpenAt is where this showing's dive opens (variety): the integer gasket itself at seed 0,
// otherwise up to two thirds of a loop down (the curvatures already in the hundreds).
func apOpenAt(st ambientState) float64 {
	if st.seed == 0 {
		return apOpen
	}
	return apOpen + float64(0.33*(st.vary(0x2A01, 0)+1))
}

// apEventStart is the fraction f at which the current Enter fired, on the current loop's
// clock (below 0 if the loop has turned since): Enter's surge carries the dive on, and what
// it lights is chosen where the dive was when it fired.
func apEventStart(st ambientState, f float64) float64 {
	return f + (st.eventPos-st.pos)/apTypeLoop - float64(float64(st.eventAge())*warpIdleDrift)/apIdleLoop
}

func (s *apollonianBio) advance(st ambientState, tick int) {}

// send is Enter: what it lights is a function of the event (see apEnterGap).
func (s *apollonianBio) send(st ambientState, tick int) {}

func (s *apollonianBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawApollonian(c, an, st, s)
}

func (s *apollonianBio) readout(st ambientState, tick int) string {
	n, f := apClock(st)
	q := apQuadAt(&apCoxeter, &s.quad, n)
	if st.event > 0 {
		if g, ok := apEnterGapFor(st, apEventStart(st, f)); ok {
			return apDescartesText(&g, &q)
		}
	}
	e := apFocus(f)
	depth := float64(float64(float64(n)+f)*-apCoxeter.lnScale) / math.Ln10
	k := e.label(&q)
	if q.exact(&e.m) {
		if t := "curvature " + apThousands(k) + " · " + mbZoomText(depth); len([]rune(t)) <= 28 {
			return t
		}
		if t := "k " + apThousands(k) + " · " + mbZoomText(depth); len([]rune(t)) <= 28 {
			return t
		}
	}
	if t := "k ≈ " + apSci(&e.m, &q) + " · " + mbZoomText(depth); len([]rune(t)) <= 28 {
		return t
	}
	return "k ≈ " + apSci(&e.m, &q) // days down: the curvature alone
}

// apFocus is the circle the readout follows: along the nest of gaps closing in on q, the
// first whose circle is in the middle of the picture and under a third of the frame's short
// half-size across.
func apFocus(f float64) apCircle {
	walk := apWalk()
	v := apCoxeter.flow(f)
	for i := range walk {
		e := &walk[i].e
		if r, ok := apCentral(&v, e); ok && r < apOpenRho*0.33 {
			return *e
		}
	}
	return walk[len(walk)-1].e
}

// apCentral is circle e's radius after the flow v, and whether it is in the middle of the
// picture: its centre within the frame's short half-size of q, its disc the inside of the
// ring. (Early circles of the nest end up far off by the end of a loop: the flow carries
// what it doesn't magnify towards p, its other fixed point, small.)
func apCentral(v *apFlow, e *apCircle) (float64, bool) {
	o, r, flip := v.circle(e.centre(), e.radius())
	d := apAbs2(apSub(o, apZ{apCoxeter.qx, apCoxeter.qy}))
	return r, !flip && d < float64(apOpenRho*apOpenRho)
}

// apEnterGap is the gap Enter lights, chosen where the dive was when Enter fired (f0, on the
// current loop's clock): along the nest closing in on q, the gap whose new circle is nearest
// a quarter of the frame's short half-size across — a hero, at the middle of the picture.
func apEnterGap(f0 float64) (apGap, bool) {
	best, _ := apEnterBest(f0)
	if best < 0 {
		return apGap{}, false
	}
	return apWalk()[best], true
}

// apEnterBest is the index in apWalk of apEnterGap's gap (−1 for none), and the flow at f0.
func apEnterBest(f0 float64) (int, apFlow) {
	walk := apWalk()
	v := apCoxeter.flow(f0)
	best, bestD := -1, 0.0
	for i := range walk {
		r, ok := apCentral(&v, &walk[i].e)
		if !ok {
			continue
		}
		d := math.Abs(mbLog(r / float64(apOpenRho*apEnterSize)))
		if best < 0 || d < bestD {
			best, bestD = i, d
		}
	}
	return best, v
}

// apEnterGapFor is the gap this Enter lights (variety): apEnterGap's at seed 0; otherwise,
// per Enter, it or one of its neighbours — the gaps beside it in the gap it was cut from, the
// ones beside the next down, the nest's next gap up or down — any of them whose circle is
// near the middle of the picture and between a third and three times the hero's size.
func apEnterGapFor(st ambientState, f0 float64) (apGap, bool) {
	if st.seed == 0 {
		return apEnterGap(f0)
	}
	walk := apWalk()
	best, v := apEnterBest(f0)
	if best < 0 {
		return apGap{}, false
	}
	want := float64(apOpenRho * apEnterSize)
	cands := []apGap{walk[best]}
	q := apZ{apCoxeter.qx, apCoxeter.qy}
	try := func(g apGap) {
		o, r, flip := v.circle(g.e.centre(), g.e.radius())
		near := apAbs2(apSub(o, q)) < float64(apOpenRho*apOpenRho)*apEnterNear
		if !flip && near && r > want*0.35 && r < want*2.8 {
			cands = append(cands, g)
		}
	}
	for _, i := range [2]int{best - 1, best} {
		if i < 0 || i+1 >= len(walk) {
			continue
		}
		for _, sib := range apSubGaps(&walk[i]) {
			if sib.e != walk[i+1].e {
				try(sib)
			}
		}
	}
	for _, i := range [2]int{best - 1, best + 1} {
		if i >= 0 && i < len(walk) {
			try(walk[i])
		}
	}
	return cands[st.pick(0x2A02, st.eventKey(), len(cands))], true
}

// apEnterNear is how near the middle (squared, a share of the frame's short half-size) a
// neighbouring gap's circle must be for Enter to light it instead of the hero.
const apEnterNear = 0.42 * 0.42

// apSubGaps are the three smaller gaps gap g's new circle cuts it into, each with its own
// new circle.
func apSubGaps(g *apGap) [3]apGap {
	out := [3]apGap{
		{a: g.a, b: g.b, c: g.e, d: g.c},
		{a: g.a, b: g.e, c: g.c, d: g.b},
		{a: g.e, b: g.b, c: g.c, d: g.a},
	}
	for i := range out {
		n := &out[i]
		n.e = apChild(&n.a, &n.b, &n.c, &n.d)
	}
	return out
}

// apDescartesText writes Descartes' theorem for the gap's circles at loop quadruple q:
// "2+3+6+2√36 = 23" (or shorter forms when the numbers are long).
func apDescartesText(g *apGap, q *apQuad) string {
	for _, c := range []*apCircle{&g.a, &g.b, &g.c, &g.e} {
		if !q.exact(&c.m) {
			return "Descartes · k ≈ " + apSci(&g.e.m, q)
		}
	}
	a, b, c, e := g.a.label(q), g.b.label(q), g.c.label(q), g.e.label(q)
	r := (e - a - b - c) / 2 // = √(ab + bc + ca), a whole number
	ks := [3]float64{a, b, c}
	for i := 1; i < 3; i++ { // smallest first
		for j := i; j > 0 && ks[j] < ks[j-1]; j-- {
			ks[j], ks[j-1] = ks[j-1], ks[j]
		}
	}
	sum := ""
	for i, k := range ks {
		switch {
		case k < 0:
			sum += "−" + apInt(-k)
		case i > 0:
			sum += "+" + apInt(k)
		default:
			sum += apInt(k)
		}
	}
	if r < 1<<26 {
		if t := sum + "+2√" + apInt(float64(r*r)) + " = " + apInt(e); len([]rune(t)) <= 28 {
			return t
		}
	}
	if t := sum + "+2·" + apInt(r) + " = " + apInt(e); len([]rune(t)) <= 28 {
		return t
	}
	if t := "Descartes → " + apThousands(e); len([]rune(t)) <= 28 {
		return t
	}
	return "Descartes · k ≈ " + apSci(&g.e.m, q)
}

func apInt(v float64) string { return strconv.FormatFloat(v, 'f', 0, 64) }

// apThousands writes a whole number with thousands separators: 1,204.
func apThousands(v float64) string {
	s := apInt(math.Abs(v))
	var b strings.Builder
	if v < 0 {
		b.WriteByte('-')
	}
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// apSci writes c.m·q in scientific form, "4.1e17", however far down the dive is.
func apSci(m *[4]float64, q *apQuad) string {
	s := float64(m[0]*q.v[0]) + float64(m[1]*q.v[1]) + float64(m[2]*q.v[2]) + float64(m[3]*q.v[3])
	if s <= 0 {
		return "?"
	}
	lg := float64(float64(mbLog(s)+float64(float64(q.e)*mbLn2)) / math.Ln10)
	e := math.Floor(lg)
	mant := mbExp(float64((lg - e) * math.Ln10))
	if mant >= 9.95 {
		mant, e = 1, e+1
	}
	return fmt.Sprintf("%.1fe%.0f", mant, e)
}
