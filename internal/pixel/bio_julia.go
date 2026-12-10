package pixel

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------------------
// /pixel julia: the filled Julia set K_c of z ↦ z² + c, big and centred, morphing as c walks
// a slow loop through the Mandelbrot set and holds at the famous sets: the cauliflower, the
// Siegel disk, San Marco, the basilica, the airplane, the Douady rabbit and the dendrite.
// J_c is drawn as crisp ice line art (the distance estimate, as /pixel mandelbrot draws its
// set); K_c's interior is a calm half-tone, a little denser just inside J_c, each basin
// tinted by where in the attracting cycle it is (the rabbit's body and its ears, each in its
// own colour); round it the exterior's equipotentials lie as faint lines. When the walk
// holds, the interior blooms: the level curves of how fast its points settle (the parabolic
// petals' Fatou levels, the Siegel disk's invariant circles) and J_c where basins of
// different phase meet ease in, and ease out before it moves on. A small map of the
// Mandelbrot set in the corner marks c in gold, the loop's route traced over it.
//
// Typing walks c on (a loop every ~4,000 dots typed, about 1,300 keystrokes; flat out about
// two and a half minutes, ~8 s a set); idle, it drifts round by itself (a loop every ~13½
// minutes, ~40 s a set). Enter traces the orbit of the critical point 0 into the picture, a
// gold bead an iterate, for two seconds: 0 → c (the gold point on the map) → c² + c → … —
// hopping round the attracting cycle, creeping into a parabolic point, circling the Siegel
// disk, landing on the dendrite's repelling 2-cycle, flying off when K_c is dust. The
// readout is the set and c ("basilica · c −1.00"; "douady rabbit · −0.12+0.74i", whose "c"
// is dropped to fit), "→ basilica" on the way to one, "cantor dust" outside M, and during
// Enter where 0's orbit goes ("orbit of 0 → 3-cycle").
//
// What it gets right (each checked numerically in bio_julia_test.go):
//   - K_c is the set of z whose orbit under f(z) = z² + c stays bounded; J_c, the Julia set,
//     is its boundary, where the dynamics is chaotic. Once |z| > max(2, |c|) the orbit is
//     certain to escape. The exterior is coloured by the smooth escape count ν, which is
//     1 − log₂ of K_c's Green's function: its whole values are equipotentials G = 2⁻ᵏ·G₀.
//     J_c's outline is the distance estimate |z|·ln|z| / |dz/dz₀|, as in /pixel mandelbrot.
//   - K_c is connected exactly when c is in the Mandelbrot set M — when 0, the critical
//     point, has a bounded orbit — and otherwise it is a Cantor dust. c = i is the tip of a
//     filament of M with no interior round it, so the legs out to the dendrite and back
//     cross M's complement (about a tenth of the loop) and K_c shatters there; the way home
//     re-enters M through the period-4 bulb (centre ≈ 0.28227 + 0.53006i, where f⁴(0) = 0),
//     a four-eared rabbit.
//   - Every attracting cycle attracts the critical point (Fatou), so there is at most one, and
//     following 0's orbit finds it. K_c's interior is then its basin: components carried
//     round the cycle by f. A point's phase is which cycle point its orbit keeps pace with;
//     the components holding 0 are untinted, those holding f(0) = c and f²(0) wear the two
//     tints — the rabbit's ears.
//   - The basilica, c = −1: 0 → −1 → 0, a superattracting 2-cycle (multiplier 0).
//   - The Douady rabbit, c ≈ −0.12256 + 0.74486i: 0 → c → c² + c → 0, period 3; it is a root
//     of (c² + c)² + c = 0, i.e. c³ + 2c² + c + 1 = 0, whose real root c ≈ −1.75488 is the
//     airplane (the same superattracting 3-cycle, on the real axis) and whose third root is
//     the rabbit's mirror image.
//   - The cauliflower, c = ¼ (the main cardioid's cusp): the fixed point ½ is parabolic, its
//     multiplier exactly 1. San Marco, c = −¾ (the root of the period-2 disc): the fixed
//     point −½ has multiplier −1. The interiors are parabolic basins, ringed by the level
//     curves of the Fatou coordinate (Φ(f(z)) = Φ(z) + 1).
//   - The Siegel disk, c = μ/2 − μ²/4 with μ = e^{2πiθ}, θ = (√5 − 1)/2 (c ≈ −0.39054 −
//     0.58679i, on the cardioid's edge): the fixed point α has multiplier μ, an irrational
//     rotation of bounded type, so f is conjugate to that rotation on a disk round α (Siegel
//     1942). The orbits there circle for ever on invariant curves, drawn as its rings; 0's
//     orbit is dense on the disk's rim.
//   - The dendrite, c = i: 0 → i → −1 + i → −i → −1 + i → …, landing after two steps on a
//     repelling 2-cycle (a Misiurewicz point): K_c has no interior, a tree of filaments.
//   - On the map, the cardioid is the c whose fixed point attracts (c = μ/2 − μ²/4,
//     |μ| < 1), the period-2 disc |c + 1| < ¼, and the walk enters bulbs across their roots
//     (μ = e^{2πi·p/q} on the cardioid), where the cycle's multiplier passes through 1.
//
// What it stylises: the interior's level curves, and J_c between basins, are drawn at the
// holds only — while c moves they sweep through the basins (how fast an orbit settles
// changes quickly with the cycle's multiplier) and the finest basins reshuffle at the scale
// of a dot, which would shimmer; the tints fade out as the attracting cycle weakens (its
// multiplier |Λ| → 1, near a bulb's edge), so no colour changes at a stroke; the legs are
// paced so K_c changes at about the same rate all round the loop; K_c is framed afresh as it
// changes shape (from a table of its measured extents).
//
// Arithmetic: bio_julia_math.go (FMA-safe, as bio_mandelbrot_math.go, whose exp, log and
// sincos it shares), the walk in bio_julia_path.go, the adaptive field in
// bio_julia_field.go, the map in bio_julia_inset.go and the painting in bio_julia_draw.go.

const (
	juliaToast    = "✦ julia · typing walks c round the Mandelbrot set · Enter traces the orbit of 0"
	juliaAnimated = false

	juTypeLoop = 4000.0 // dots typed per loop of the walk…
	juIdleLoop = 270.0  // …or units of idle drift (0.04 a tick: about 13½ minutes)
)

// juOpenQ is where a fresh clock opens: into the Douady rabbit's hold.
var juOpenQ = juHoldQ(juRabbit, 0.3)

// juOpenStops are the holds a showing may open into (variety): the rabbit first (the classic
// opening), then the other sets with an inside to bloom. The dendrite, all filaments, and the
// dust between are left for the walk to reach.
var juOpenStops = [...]int{juRabbit, juBasilica, juSiegel, juSanMarco, juAirplane, juCauliflower}

// juOpenAt is where this showing's clock opens: the rabbit's hold at seed 0; otherwise one of
// juOpenStops, a little earlier or later into its hold.
func juOpenAt(st ambientState) float64 {
	if st.seed == 0 {
		return juOpenQ
	}
	k := juOpenStops[st.pick(0x1A01, 0, len(juOpenStops))]
	return juHoldQ(k, 0.3+float64(0.12*st.vary(0x1A02, 0)))
}

// juClock is the walk's loop time (0 … 1).
func juClock(st ambientState) float64 {
	return wrapModF(float64(st.pos/juTypeLoop)+float64(st.drift/juIdleLoop)+juOpenAt(st), 1)
}

// juliaBio remembers the fields last drawn (a memo: drawing the same state twice draws the
// same frame, computed once) and the map. Enter's trace is a function of the event alone.
type juliaBio struct {
	memo  juMemo
	inset *juInset
}

func (s *juliaBio) advance(st ambientState, tick int) {}

// send is Enter: Motion's event is all the trace needs.
func (s *juliaBio) send(st ambientState, tick int) {}

func (s *juliaBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawJulia(c, an, st, s)
}

func (s *juliaBio) readout(st ambientState, tick int) string {
	at := juWalk(juClock(st))
	it := &juLoop[at.item]
	d := juDynamics(at.cx, at.cy, it.hold() && it.stop == juSiegel)
	if st.event > 0 {
		return juOrbitText(&d, it)
	}
	name := "→ " + juStops[it.stop].short
	switch {
	case it.hold():
		name = juStops[it.stop].name
	case d.escaped:
		name = "cantor dust"
	}
	r := name + " · " + juCText(at.cx, at.cy)
	if utf8.RuneCountInString(r) > 28 {
		r = strings.Replace(r, "· c ", "· ", 1) // "douady rabbit · −0.12+0.74i"
	}
	return r
}

// juOrbitText says where 0's orbit goes (Enter's readout).
func juOrbitText(d *juDyn, it *juItem) string {
	switch {
	case d.escaped:
		return "orbit of 0 escapes"
	case it.hold() && it.stop == juDendrite:
		return "0 → i → −1+i → −i → −1+i"
	case d.siegel:
		return "orbit of 0 rings the disk"
	case d.para >= 0:
		return "orbit of 0 → parabolic pt"
	case d.p == 1:
		return "orbit of 0 → fixed point"
	case d.p > 1:
		return fmt.Sprintf("orbit of 0 → %d-cycle", d.p)
	}
	return "orbit of 0 stays bounded"
}

// juCText writes c to two places: "c −0.12+0.74i", "c −1.00".
func juCText(cx, cy float64) string {
	num := func(v float64) string {
		if math.Abs(v) < 0.005 {
			v = 0
		}
		return strings.Replace(fmt.Sprintf("%.2f", v), "-", "−", 1)
	}
	if math.Abs(cy) < 0.005 {
		return "c " + num(cx)
	}
	sign := "+"
	if cy < 0 {
		sign = "−"
	}
	return "c " + num(cx) + sign + num(math.Abs(cy)) + "i"
}
