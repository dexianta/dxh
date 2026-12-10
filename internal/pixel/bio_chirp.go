package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel chirp: two black holes spiral together and merge, shaking spacetime with
// gravitational waves — GW150914, the first ever heard (LIGO, 14 September 2015).
//
// Seen face-on, the two holes are black shadows, each rimmed by a bright photon ring with a soft
// glow, orbiting their centre of mass, closer and faster as the waves carry their orbital energy
// away. Far behind them lies a sparse field of stars, and each hole bends their light: near a
// shadow the sky is squeezed into a glowing band hugging the ring, stars smear into arcs, and
// they swim as the holes swing round. Space is a faint grid of dots in the orbital plane; the
// waves pass through it as a two-armed spiral of squeeze (blue, the dots bunched) and stretch
// (violet, the dots spread), brightening as the chirp proceeds. Along the
// bottom a strip traces the strain h(t) as a detector would record it — sweeping up in
// frequency and amplitude, the chirp — with a marker in step with the picture. At the merger
// there is a brief flash, the two shadows run together into one larger, lopsided one that
// rings down — a few fading rings spread out — and settles. Then the remnant dissolves, a new binary
// forms far apart where it was, and the loop begins again (just under a minute at rest).
//
// Typing runs time faster (up to 2.2×). Enter shows the two LIGO detectors on the strip: the
// signal reached Livingston (L1, blue) first and Hanford (H1, red) 6.9 ms later, upside down;
// H1's trace is then shifted back by the 6.9 ms and inverted, and lies on L1's — the same wave.
//
// Variety (variety.go; none at seed 0): each lap's orbit starts at its own angle and turns one
// way or the other (as if seen from either side), so its spiral lies and winds differently; each
// showing lays out its own sky, drifting its own way, a little denser or sparser, and shifts
// where the grid's lines fall; each Enter's H1 slides back and lands at slightly different
// moments. The 6.9 ms, the inversion, the masses, frequencies, timing and strain never vary.
//
// Facts it keeps (GW150914: Abbott et al., PRL 116, 061102 (2016), and the LVC's companion
// papers; quasinormal modes: Berti, Cardoso & Will, PRD 73, 064030 (2006)):
//   - Masses 36 and 29 M☉ (source frame); the remnant 62 M☉ with spin 0.67; 3.0 M☉c² radiated
//     in gravitational waves (none of it as light), at a peak of 3.6×10⁵⁶ erg/s (3.6×10⁴⁹ W,
//     200 M☉c² a second). Distance ~410 Mpc (1.3 billion light years), z ≈ 0.09, so the
//     detectors saw everything (1+z) slower: in their frame the masses are ~39 + 32 M☉, which
//     is what sets the frequencies below (LIGO: total mass ≳ 70 M☉ in the detector frame).
//   - The inspiral follows the quadrupole formula: chirp mass ℳ = (m₁m₂)^{3/5}/(m₁+m₂)^{1/5}
//     (28 M☉; 30.6 M☉ as measured — LIGO read ℳ ≃ 30 M☉ straight off f and df/dt),
//     f = 2 f_orb, df/dt = (96/5) π^{8/3} (Gℳ/c³)^{5/3} f^{11/3}, so f ∝ τ^{−3/8} before
//     coalescence. LIGO: "over 0.2 s, the signal increases in frequency and amplitude in about
//     8 cycles from 35 to 150 Hz, where the amplitude reaches a maximum"; here 35 Hz to the peak
//     takes 0.16 s and the peak comes at ~135 Hz. The amplitude grows as h ∝ ℳ^{5/3} f^{2/3}/r
//     (the strain reached Earth at 1.0×10⁻²¹). The separation is Kepler's a³ = G M/(π f)²
//     (Newtonian point masses): ~940 km at 30 Hz, 840 km at 35 Hz, ~340 km near the peak (LIGO:
//     "≃350 km apart" at a 75 Hz orbit); from 30 Hz they have five and a half orbits left.
//   - The shadows: radius 3√3 Gm/c² for each Schwarzschild hole (2.9 and 2.3 times
//     G(m₁+m₂)/c² for these masses, so they touch at ~77 Hz, a ≈ 5.2); the remnant, a Kerr hole
//     seen along its spin axis, 5.05 GM_f/c² (computed here from its polar photon orbits, those
//     with no angular momentum about the axis; 3√3 = 5.20 without spin).
//   - Lensing: each ray is traced (exact Schwarzschild bending, the orbit equation integrated)
//     a quarter turn to the plane the hole sits in. Seen in its own plane a hole pushes everything
//     back by about its mass and hides what lies within ~4.3 Gm/c² of it but for the photon ring.
//     Starlight from far behind is bent by the full angle α(b) (4Gm/(c²b) far out, growing
//     without bound towards the shadow's edge, 3√3 Gm/c²): a star right behind a hole shows as
//     an Einstein ring of radius √(4 Gm D/c²) for a sky a distance D behind (wider by a third
//     or so this close, where the bending outgrows 4Gm/(c²b)), and the rays that
//     graze the shadow bring light from all over the sky, squeezed into a thin bright band.
//   - The ringdown is the remnant's fundamental (ℓ = m = 2) quasinormal mode, from Berti,
//     Cardoso & Will's fit (Table VIII): M_f ω = 1.5251 − 1.1568 (1−χ)^0.1292, Q = 0.7 + 1.4187
//     (1−χ)^−0.499 — 250 Hz and a damping time of 4.0 ms (Q ≈ 3.2) for these numbers, so each
//     ring is about a third as strong as the one before.
//   - The waves: in the orbital plane only the + polarization survives, h₊ ∝ cos 2(θ − Φ(t −
//     r/v))/r with Φ the orbital phase at the retarded time — a trailing two-armed spiral that
//     records the chirp. Free particles in the plane are stretched and squeezed across the
//     wave's path (along circles round the binary), never along it: that is how the dots sway.
//   - It reached Livingston first and Hanford 6.9 ms later (the sites are ~3,000 km apart, so
//     ~10 ms is the most it could be); LIGO's famous plot shows H1 shifted by those 6.9 ms and
//     inverted "to account for the detectors' relative orientations".
//
// Liberties: time is slowed — ~150× at 30 Hz, ~165× late in the inspiral and ~480× through
// the merger and ringdown, then sped up again once the last ripples have faded on their way out
// (they fade rather than leave, else the speed-up would strobe them; the whole event takes a
// quarter of a second). The waves cross the screen at an eighth of light's speed, so their spiral
// winds within the view (a true wavelength is 80 GM/c² at 35 Hz, wider than the view); the
// strain is exaggerated some 10²⁰-fold; the grid's tint shows r·h₊ (as relativists plot it)
// through a soft tone curve (√ of the amplitude), and where it squeezes hard extra dots fill in
// between the grid's, while the dots' small sway keeps the true 1/r. The merger itself is not solved (that takes
// numerical relativity): the quadrupole chirp is followed to the peak, then its frequency rolls
// smoothly up to the ringdown's 250 Hz and its amplitude over into the ringdown's decay. The
// shadows run together as a smooth union of discs, a little before the discs touch (the real
// shapes, traced by Bohn et al. 2015, are stranger); the remnant's lopsidedness is its ringing
// ℓ = m = 2 shape, exaggerated; the flash, a white shell racing out faster than the waves, is
// artistic (merging black holes give out no light). Lensing: only the push near each shadow is
// kept (the far one is the same everywhere, so unseen, and would only make the grid jitter as
// the holes swing), the two holes' bendings are simply added, the remnant's lens is
// Schwarzschild's, and the partner's dark image on each photon ring is drawn schematically
// (as wide as the partner looks from the hole, on the far side). The stars sit as if 6 GM/c²
// behind the binary (thin-lens geometry with the exact bending angles, the holes' bendings
// added; rays bent past 3 radians are left dark), so the Einstein rings sit close round the
// shadows, 1.4–1.8 shadow radii out (a real sky, far further back, rings far wider); a few
// shadow radii out only the pair's steady pull (all its mass at the centre) is kept, else the
// whole sky would wobble as the holes swing; where so much sky is squeezed into a dot that its
// stars would blur, they are drawn as a dithered glow as dense as their number; the sky drifts
// slowly behind so the settled remnant's lens has stars to work on; and the ring's glow is
// drawn, not traced. At the hand-off the remnant dissolves before the new pair appears. The camera eases in a little
// as the binary closes; the binary starts at 30 Hz (just below LIGO's band then) and fades in
// as the camera eases back out; the detector traces are noise-free and the same size.

const (
	chirpToast    = "✦ chirp · two black holes spiral in and merge, rippling spacetime — typing speeds the inspiral · Enter shows the two LIGO detectors"
	chirpAnimated = false

	chirpIdleRate  = 3.0   // screen seconds per unit of idle drift (drift grows 0.04 a 120 ms tick)
	chirpTypeRate  = 0.045 // screen seconds per dot typed (flat out, 2.2× idle)
	chirpEnterLife = 40.0  // ticks Enter's detector traces stay

	// Variety salts (see variety.go).
	chirpSaltTurn  = 6101 // a lap's orbit: where it starts…
	chirpSaltSense = 6102 // …and which way it turns
	chirpSaltSlide = 6103 // an Enter's beats
	chirpSaltMatch = 6104
	chirpSaltDrift = 6106 // a showing's stars: which way they drift…
	chirpSaltDense = 6107 // …and how many
	chirpSaltGrid  = 6108 // where the grid's lines fall

	// The loop's phases, in physical time (GM/c³ from the peak), shared by the readout and the
	// trivia notes.
	chirpLateT   = -110.0 // the late inspiral, the chirp proper, from here (57 Hz)…
	chirpMergeT  = -20.0  // …the shadows run together from here (98 Hz)…
	chirpRingT   = 6.0    // …the remnant rings down from here…
	chirpRingEnd = 50.0   // …to here; then it settles (to chirpEndM) and holds
)

// chirpBio remembers when Enter showed the detectors (by idle drift, which only runs while the
// scene is shown, so the traces move smoothly between ticks).
type chirpBio struct {
	enter   bool
	enterAt float64 // drift when Enter came
}

// chirpClock is the scene's screen clock (seconds): idle drift runs it, typing faster.
func chirpClock(st ambientState) float64 {
	return float64(st.drift*chirpIdleRate) + float64(st.pos*chirpTypeRate)
}

// chirpLoop is which lap of the loop the clock is on (for per-lap variety).
func chirpLoop(st ambientState) int {
	m := chirpGet()
	return int(math.Floor((chirpClock(st) + m.uOpen) / m.uLoop))
}

// chirpOrient is how a lap's binary lies: the angle its orbit starts from and which way it
// turns (+1 anticlockwise, as classic; −1 seen from the other side), so its spiral's arms lie
// and wind differently each lap at a varied seed. The lap changes while the last remnant (a
// round disc, its waves long gone) dissolves, so nothing jumps.
type chirpOrient struct{ psi, sense float64 }

func chirpOrientOf(st ambientState) chirpOrient {
	if st.seed == 0 {
		return chirpOrient{0, 1}
	}
	k := chirpLoop(st)
	o := chirpOrient{psi: float64(math.Pi * st.vary(chirpSaltTurn, k)), sense: 1}
	if st.pick(chirpSaltSense, k, 2) == 1 {
		o.sense = -1
	}
	return o
}

// chirpNow is where the loop is: physical time t (GM/c³, 0 near the peak) and screen time u.
func chirpNow(st ambientState) (t, u float64) {
	m := chirpGet()
	u = wrapModF(chirpClock(st)+m.uOpen, m.uLoop)
	return m.tAt(u), u
}

func (s *chirpBio) advance(st ambientState, tick int) {}

func (s *chirpBio) send(st ambientState, tick int) {
	s.enter, s.enterAt = true, st.drift
}

// enterAge is how many ticks ago Enter showed the detectors (−1 if not now): remembered, or —
// if Enter came without a send (a preview) — from the event.
func (s *chirpBio) enterAge(st ambientState) float64 {
	if s.enter {
		if a := (st.drift - s.enterAt) / IdleDrift; a >= 0 && a < chirpEnterLife {
			return a
		}
	}
	if st.event > 0 && !s.enter {
		return float64(st.eventAge())
	}
	return -1
}

// enterBeats is when, through this Enter's life (0 … 1), H1 starts sliding back and flipping,
// and when it lies on L1: about 0.45 and 0.75, a little different each Enter at a varied seed
// (the 6.9 ms and the inversion are facts, so only this timing varies).
func (s *chirpBio) enterBeats(st ambientState) (slide, match float64) {
	if st.seed == 0 {
		return chirpEnterSlide, chirpEnterMatch
	}
	key := st.eventKey()
	if s.enter {
		key = int(math.Float64bits(s.enterAt) >> 20)
	}
	slide = chirpEnterSlide + float64(0.05*st.vary(chirpSaltSlide, key))
	return slide, slide + (chirpEnterMatch - chirpEnterSlide) + float64(0.04*st.vary(chirpSaltMatch, key))
}

func (s *chirpBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	slide, match := s.enterBeats(st)
	drawChirp(c, an, st, chirpEnter{s.enterAge(st), slide, match})
}

// readout is the HUD figure: the detectors while Enter shows them; else the frequency and the
// separation through the inspiral, then the merger, the ringdown and the remnant.
func (s *chirpBio) readout(st ambientState, tick int) string {
	if a := s.enterAge(st); a >= 0 {
		slide, match := s.enterBeats(st)
		switch p := a / chirpEnterLife; {
		case p < slide:
			return "L1, then H1 6.9 ms later"
		case p < match:
			return "H1 shifted 6.9 ms, inverted"
		default:
			return "L1 = H1 · one wave"
		}
	}
	m := chirpGet()
	t, _ := chirpNow(st)
	_, _, f := m.at(t)
	switch {
	case t < m.t0+0.8*chirpFadeM:
		return "new binary · 36 + 29 M☉"
	case t < m.tPeak-1:
		km := math.Round(float64(m.sepAt(t)*chirpKmPerM)/10) * 10
		return fmt.Sprintf("f = %.0f Hz · a = %.0f km", f/chirpMs, km)
	case t < chirpRingT:
		return "merger · 62 M☉"
	case t < chirpRingEnd:
		return fmt.Sprintf("ringdown · %.0f Hz", f/chirpMs)
	case t < chirpEndM:
		return "62 M☉ · spin 0.67"
	}
	return "3 M☉c² radiated as waves"
}
