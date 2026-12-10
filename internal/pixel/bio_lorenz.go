package pixel

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ---------------------------------------------------------------------------------------
// /pixel lorenz: the Lorenz attractor. One particle follows Lorenz's three equations, and its
// glowing trail traces the butterfly in 3D: a few loops round one wing, a swing across, a few
// round the other, never repeating. The left wing (round C−) is drawn in cool blues, the right
// (round C+) in warm ambers; the near side is bright, the far side dim, and the trail fades with
// age into a faint long exposure of everywhere the flow has been, so the whole shape shows even
// where the trail hasn't passed lately. Small crosshairs mark the two fixed points the wings
// wind round. The attractor turns slowly about its z axis, so its wings swing through depth,
// lingering on the broad views and passing quickly edge-on (where it shows how thin it is);
// after half a turn the view is the same with the wings' colours swapped.
//
// At rest it flows slowly, about a loop every ten seconds. Typing quickens the flow and turns
// the view faster. Enter shows the butterfly effect: a second particle, green, is released a
// hundred-millionth of a unit away from the first (1e−8). The flow time-lapses while they are
// still one dot (about twenty seconds to a visible gap), then slows back down as the gap opens;
// they ride together for a while, peel apart (often where the path swings past the origin and
// one goes left, the other right), the fork showing on the trail, and go their own ways until
// they are far apart on different wings; the twin lingers there a while and fades. The readout
// follows the gap (Δ 1e−8 → 3.2e−5 · t+8.4, in Lorenz time since the release); otherwise it
// reads the wing of each loop, newest last, and how many loops it has made.
//
// What it gets right:
//   - The equations are Lorenz's, from "Deterministic Nonperiodic Flow" (Journal of the
//     Atmospheric Sciences, 1963): ẋ = σ(y − x), ẏ = x(ρ − z) − y, ż = xy − βz, with his
//     classic σ = 10, ρ = 28, β = 8/3. They are a three-mode cut of Saltzman's model of a
//     fluid layer heated from below: x is the strength of the convective roll, y the
//     temperature difference between rising and sinking currents, z how far the vertical
//     temperature profile is bent from a straight line. σ is the Prandtl number, ρ the
//     Rayleigh number over its critical value, β a geometric factor of the convection cell.
//   - Integrated with the classic fourth-order Runge–Kutta method, steps of 0.004 or less.
//   - Three fixed points: the origin (a saddle for ρ > 1) and C± = (±√(β(ρ−1)), ±√(β(ρ−1)),
//     ρ−1) = (±8.49, ±8.49, 27). Both C± are unstable for ρ above ≈ 24.74, so the flow spirals
//     out round one until it is flung across to the other.
//   - The flow is dissipative: volumes in phase space shrink by e^{−(σ+1+β)} ≈ e^{−13.7} each
//     unit of time, so everything collapses onto the thin, sheet-like attractor (dimension
//     ≈ 2.06); and the system is unchanged by (x, y, z) → (−x, −y, z), a half-turn about the
//     z axis, so each wing is the other's image under that half-turn.
//   - Sensitive dependence on initial conditions: nearby paths separate on average like e^{λt},
//     with the largest Lyapunov exponent λ ≈ 0.906 (the others 0 and ≈ −14.57), so a gap of
//     1e−8 reaches the size of the attractor after roughly twenty time units. The scene's
//     particles and its Δ readout are the true integration, not a story.
//   - The loop symbols: the readout's L/R is the wing of each loop, taken at its crest, the
//     successive maxima of z that Lorenz plotted against each other in 1963 (the "Lorenz map").
//   - The butterfly: Lorenz found sensitive dependence in 1961, restarting a weather model
//     from a printout rounded to three decimals. In 1963 he wrote of one flap of a sea gull's
//     wings; the butterfly came with his 1972 talk "Predictability: Does the Flap of a
//     Butterfly's Wings in Brazil Set Off a Tornado in Texas?" (its title supplied by Philip
//     Merilees). That the attractor itself looks like a butterfly is a happy coincidence.
//     Warwick Tucker proved in 2002 that it really is a strange attractor (Smale's 14th problem).
//
// Liberties taken: playback runs a little slower where the flow is fast and quicker where it
// is slow, so the head glides; the time-lapse after Enter is ours; the twin is released along
// x (in the classic showing; others release each twin its own way, always 1e−8 away); and the
// trail's length, colours and the slow turn are for looks.

const (
	lorenzToast    = "✦ lorenz · typing quickens the flow · Enter releases a twin 10⁻⁸ away: the butterfly effect"
	lorenzAnimated = true // the flow moves on every tick, even at rest
)

// lorenzBio holds the flow (set up on first use) and a scratch depth buffer.
type lorenzBio struct {
	sim  *lorenzSim
	zbuf []int16
}

func (s *lorenzBio) ensure(st ambientState) *lorenzSim {
	if s.sim == nil {
		s.sim = newLorenzSim(st.seed)
	}
	return s.sim
}

func (s *lorenzBio) advance(st ambientState, tick int) {
	s.ensure(st).tick(lorenzThrottle(st.vel))
}

func (s *lorenzBio) send(st ambientState, tick int) {
	s.ensure(st).release(st.eventKey())
}

func (s *lorenzBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawLorenz(c, an, st, s.view(st), &s.zbuf)
}

// view is the state to draw: the live flow, or — when Enter's event shows on a scene that has
// never been stepped or sent to (a preview) — a copy with a twin already peeling away.
func (s *lorenzBio) view(st ambientState) *lorenzSim {
	sim := s.ensure(st)
	if st.event <= 0 || sim.ticks > 0 || sim.twin.on {
		return sim
	}
	pv := sim.clone()
	pv.release(st.eventKey())
	for i := 0; i < 3000 && pv.twin.on && pv.gap() < 2.5; i++ {
		pv.tick(0)
	}
	return pv
}

func (s *lorenzBio) readout(st ambientState, tick int) string {
	sim := s.ensure(st)
	if sim.twin.on && sim.twin.visible() >= 1 {
		return "Δ 1e−8 → " + lorenzGap(sim.gap()) + fmt.Sprintf(" · t+%.1f", sim.t-sim.twin.t0)
	}
	return lorenzWings(sim.wings, sim.loops) + " · " + lorenzCount(sim.loops) + " loops"
}

// lorenzGap formats the twins' separation: "3.2e−5" while it's tiny, then "0.42", "3.1", "14".
func lorenzGap(d float64) string {
	switch {
	case d < 0.1:
		m, e, _ := strings.Cut(strconv.FormatFloat(d, 'e', 1, 64), "e")
		n, _ := strconv.Atoi(e)
		return m + "e" + strings.Replace(strconv.Itoa(n), "-", "−", 1)
	case d < 10:
		return strconv.FormatFloat(d, 'g', 2, 64)
	}
	return strconv.Itoa(int(math.Min(d, 999)))
}

// lorenzWings is the tail of the loop sequence, oldest first: "…LRRLLRLR".
func lorenzWings(wings uint64, loops int) string {
	n := min(loops, 8)
	b := make([]byte, n)
	for i := range b {
		b[i] = 'L'
		if wings>>(n-1-i)&1 == 1 {
			b[i] = 'R'
		}
	}
	return "…" + string(b)
}

// lorenzCount formats a count with thousands separators: "97", "1,284", "12,409".
func lorenzCount(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
