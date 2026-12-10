package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel antenna: a dipole antenna radiating — the birth of an electromagnetic wave, drawn
// from the exact solution. A short centre-fed antenna stands in the open space with a sphere
// at each end (Hertz's oscillator) — upright in a wide space, on its side in a tall one, so
// its radiation always spreads along the space's length. Charge sloshes between the spheres,
// which glow red (+) and blue (−) in turn, while the rod glows gold with the current, a
// quarter cycle out of step, ringed by the violet magnetic field it makes. Around it, in the
// plane of the screen, the electric field lines: close in they run from one sphere to the
// other; further out they bulge, pinch off into closed loops and glide away, nested and
// alternating in direction, brightest broadside and fading with distance. Where the wave's
// magnetic field crosses the screen, a ⊙ or × rides out with each crest, and very faint
// specks fill the space, a little denser in the doughnut where the power goes.
//
// At rest the antenna oscillates slowly (a cycle in ~17 s). Typing turns the transmitter up
// (and runs time a little faster): the louder stretch — more field lines, brighter — travels
// out with the wave, and the power in the readout climbs. Enter fires Hertz's spark across the
// feed gap: the dipole rings with a damped surge of three or four times the carrier, time
// hurries for a moment, and a bright packet of loops radiates out through the steady wave.
// The readout gives the scale (a 2 m wave, 150 MHz) and the power radiated, the spark's
// surge, then how far out its packet is.
//
// What it gets right (bio_antenna_field.go has the derivation; bio_antenna_test.go checks it):
//   - The field lines are the exact contours of the Hertzian dipole's flux function
//     Ψ = sin²θ·[p(t−r/c)/r + ṗ(t−r/c)/c] (Hertz 1889; Jackson §9.2): for a steady carrier
//     p0 cos ωt, Ψ ∝ sin²θ·[cos(kr−ωt)/(kr) + sin(kr−ωt)]. Typing's louder drive and the
//     spark's burst go through the same formula, the amplitude's own rates of change
//     included, so they radiate out as exact solutions too, not overlays.
//   - Close to the antenna the rod is a line of such dipoles — one current all along it, its
//     charge on the end spheres, as in Hertz's capacitor-loaded dipole — and Ψ adds up like
//     its sources, so the lines there run from sphere to sphere.
//   - Lines are drawn at equal steps of Ψ, i.e. equal flux between neighbours, so where they
//     crowd the field is strong (thinned close in, where they would merge).
//   - Close in (kr ≪ 1) Ψ → p sin²θ/r: the static dipole's lines, field ∝ 1/r³ in phase with
//     the charge. Far out (kr ≫ 1) Ψ → k p0 sin²θ sin(kr−ωt): a transverse wave whose field
//     falls as 1/r, with E_r/E_θ ~ 1/(kr).
//   - Loops detach because field nulls appear on the equator. For a point dipole they sit
//     where tan(kr−ωt) = kr − 1/kr, and each half cycle a pair is born at kr = √2
//     (r = λ/(√2·π) ≈ 0.225 λ): one is an O-point — the new loop's centre — and rides
//     outward; the other is the X-point where the loop pinches off, sinking into the antenna
//     just as the charge on it passes through zero. The drawn rod, a fifth of a wavelength
//     long, brings the birth in to ≈ 0.185 λ (and right at the wire nulls come and go too).
//   - Neighbouring loops circulate in opposite directions and, far out, sit half a wavelength
//     apart (closer in they run ahead of c: the Ψ = 0 spheres obey kr + arctan(1/kr) = ωt + nπ).
//   - The radiated intensity goes as sin²θ: strongest broadside, none along the axis.
//   - The charge and the current are a quarter cycle apart: the rod is brightest as the
//     spheres empty, and the spheres brightest when the current stops.
//   - Magnetic field lines are circles round the axis (B_φ only): round the rod in step with
//     the current; far out ∝ 1/r and in phase with E, into the screen on one side of the
//     antenna and out of it on the other.
//   - The power radiated goes as the dipole moment squared (P ∝ p0²ω⁴, Larmor).
//
// What it stylises: the antenna is drawn a fifth of a wavelength long (a Hertzian dipole is
// far shorter than λ) with uniform current; its line-of-dipoles field blends into a point
// dipole's two rod lengths out (the blend itself isn't a solution); lines are thinned near the antenna; brightness follows the field's strength
// on a compressed scale and fades past the open space; the magnetic crosses ride the steady
// carrier's crests; time runs some 10⁹ times slower than at 150 MHz, and the spark hurries it.

const (
	antennaToast    = "✦ antenna · typing turns up the transmitter · Enter fires Hertz's spark"
	antennaAnimated = false
)

// The clock, in carrier periods: idle drift (0.04 a tick) runs a cycle in ~17 s; typing at a
// cruise (~2 dots a tick) about doubles that.
const (
	antIdleRate = 0.18   // periods per unit of idle drift
	antTypeRate = 0.0035 // periods per unit typed
)

// The scale the readout quotes: a 2 m wave, 150 MHz, radiating 5 W at rest (typing turns
// the drive up to 1.6×, so ~13 W; a spark's surge, briefly, to ~80 W).
const (
	antLambdaM = 2.0
	antFreqHz  = 299792458 / antLambdaM
	antWatts   = 5.0
)

// antennaBio remembers Enter's sparks (in the scene's clock) and scratch for drawing.
type antennaBio struct {
	sparks [antSparkSlots]antSpark
	banked float64 // the rush of sparks no longer remembered (so the clock never runs back)
	drive  antDrive
	tab    []antRadial // scratch: the field's radial profile, rebuilt each frame
	ages   []float64   // scratch
	gains  []float64   // scratch: the sparks' strengths, beside their ages
}

type antSpark struct {
	on       bool
	at       float64 // the clock (periods) when it fired
	tick     int     // and the tick
	eventPos float64 // st.eventPos of the Enter that fired it
	gain     float64 // its strength, a share of antSparkGain (0 read as 1)
}

// Variety salts (variety.go).
const (
	antSaltGain  = 0xA4701 // each spark's strength, per Enter
	antSaltBolt  = 0xA4702 // its bolt's jags and crackle, per Enter
	antSaltPhase = 0xA4703 // the carrier's phase a showing opens at
)

// antSparkGainFor is an Enter's spark strength, as a share of antSparkGain: 1 at seed 0, else
// 0.85–1.15, so the charge rings ~3.2–4 times the carrier at rest ("three or four times").
func antSparkGainFor(st ambientState, key int) float64 {
	return 1 + float64(0.15*st.vary(antSaltGain, key))
}

// antClock is the scene's time in carrier periods before any spark (grows without bound).
func antClock(st ambientState) float64 {
	t := float64(st.drift*antIdleRate) + float64(st.pos*antTypeRate)
	if st.seed != 0 { // variety: each showing opens at its own point of the cycle
		t += float64(0.5 * (st.vary(antSaltPhase, 0) + 1))
	}
	return t
}

// antRate is the clock's pace right now, in periods per tick (ignoring a spark's rush).
func antRate(st ambientState) float64 {
	return float64(warpIdleDrift*antIdleRate) + float64(st.vel*antTypeRate)
}

// A spark also hurries time along for a moment — the whole scene, uniformly, so the field is
// still the exact solution — so its surge peaks within half a second and its packet is well
// on its way after a few: antRush periods over antRushTicks ticks, easing in and out.
const (
	antRush      = 0.4
	antRushTicks = 26
)

func antRushAt(ticks int) float64 {
	if ticks <= 0 {
		return 0
	}
	return float64(antRush * dnaSmooth(0, antRushTicks, float64(ticks)))
}

// clock is the scene's time in carrier periods at this tick: the base clock plus every
// spark's rush. (A preview's made-up spark has none: it lasts only as long as its event, and
// the clock must never run back.)
func (s *antennaBio) clock(st ambientState, tick int) float64 {
	t := antClock(st) + s.banked
	for _, k := range s.sparks {
		if k.on {
			t += antRushAt(tick - k.tick)
		}
	}
	return t
}

// sparkAges lists the live sparks' ages now (periods) into s.ages: those remembered, and — if
// Enter came without a send (a preview) — one made up from the event.
func (s *antennaBio) sparkAges(st ambientState, tick int) (ages, gains []float64) {
	now := s.clock(st, tick)
	out, gs := s.ages[:0], s.gains[:0]
	recent := false
	for _, k := range s.sparks {
		if !k.on {
			continue
		}
		if age := now - k.at; age >= 0 && age < antSparkLife {
			out = append(out, age)
			g := k.gain
			if g == 0 {
				g = 1
			}
			gs = append(gs, g)
		}
		recent = recent || k.eventPos == st.eventPos
	}
	if st.event > 0 && !recent {
		out = append(out, float64(float64(st.eventAge())*antRate(st)))
		gs = append(gs, antSparkGainFor(st, st.eventKey()))
	}
	s.ages, s.gains = out, gs
	return out, gs
}

func (s *antennaBio) advance(st ambientState, tick int) {
	s.drive.step(1+float64(antDriveGain*dnaSmooth(0, MaxVel*0.85, st.vel)), s.clock(st, tick))
}

func (s *antennaBio) send(st ambientState, tick int) {
	now := s.clock(st, tick)
	slot, oldest := 0, math.Inf(1)
	for i, k := range s.sparks {
		if !k.on {
			slot = i
			break
		}
		if k.at < oldest {
			slot, oldest = i, k.at
		}
	}
	if k := s.sparks[slot]; k.on {
		s.banked += antRushAt(tick - k.tick) // keep the time it hurried on
	}
	s.sparks[slot] = antSpark{on: true, at: now, tick: tick, eventPos: st.eventPos, gain: antSparkGainFor(st, st.eventKey())}
}

func (s *antennaBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawAntenna(c, an, st, s, tick)
}

func (s *antennaBio) readout(st ambientState, tick int) string {
	ages, gains := s.sparkAges(st, tick)
	youngest := math.Inf(1)
	amp := s.drive.amp(s.clock(st, tick)).a
	for i, a := range ages {
		youngest = math.Min(youngest, a)
		e, _, _ := antEnvelope(a)
		if g := antGainOf(gains, i); g != 1 {
			e = float64(g * e)
		}
		amp += e
	}
	// The radiated power goes as the dipole moment squared (P ∝ p0²ω⁴).
	watts := float64(antWatts * float64(amp*amp))
	switch {
	case youngest < antSparkPeak+0.25:
		return fmt.Sprintf("spark · %.0f W", watts)
	case youngest < 6:
		// The burst's peak left the antenna at antSparkPeak and travels a wavelength a period.
		return fmt.Sprintf("pulse · %.1f λ out", youngest-antSparkPeak)
	}
	return fmt.Sprintf("λ %.0f m · %.0f MHz · %.1f W", antLambdaM, antFreqHz/1e6, watts)
}
