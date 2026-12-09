package pixel

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------------------------------
// /pixel apollonian: an endless dive into the Apollonian gasket. (Header facts: see the end
// of this comment once the scene is final.)

const (
	apollonianToast    = "✦ apollonian · typing dives into the gasket · Enter lights a Descartes quadruple"
	apollonianAnimated = false

	apTypeLoop = 720.0 // dots typed per loop of the dive (×4,867)…
	apIdleLoop = 60.0  // …or units of idle drift (0.04 a tick: 1,500 ticks, 3 minutes)
	apOpen     = 0.0   // where a fresh clock opens: the integer gasket itself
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
	f := fa + fb + apOpen
	n := int(a-fa) + int(b-fb)
	for f >= 1 {
		f--
		n++
	}
	return n, f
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
		if g, ok := apEnterGap(apEventStart(st, f)); ok {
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
	return "k ≈ " + apSci(&e.m, &q) + " · " + mbZoomText(depth)
}

// apFocus is the circle the readout follows: along the nest of gaps closing in on q, the
// first whose circle is under a third of the frame's short half-size across.
func apFocus(f float64) apCircle {
	walk := apWalk()
	v := apCoxeter.flow(f)
	for i := range walk {
		e := &walk[i].e
		if _, r, _ := v.circle(e.centre(), e.radius()); r < apOpenRho*0.33 {
			return *e
		}
	}
	return walk[len(walk)-1].e
}

// apEnterGap is the gap Enter lights, chosen where the dive was when Enter fired (f0, on the
// current loop's clock): along the nest closing in on q, the first gap whose new circle is
// under a sixth of the frame's short half-size — big enough to see, near the middle.
func apEnterGap(f0 float64) (apGap, bool) {
	walk := apWalk()
	v := apCoxeter.flow(f0)
	for i := range walk {
		e := &walk[i].e
		if _, r, _ := v.circle(e.centre(), e.radius()); r < apOpenRho*0.17 {
			return walk[i], true
		}
	}
	return apGap{}, false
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
	sum := apInt(a) + "+" + apInt(b) + "+" + apInt(c)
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
