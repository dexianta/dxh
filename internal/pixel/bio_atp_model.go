package pixel

import "math"

// The atp scene's model. Everything that moves is a closed-form function of one number, P:
// the protons that have passed through the motor so far (it grows without bound, at a rate
// set by idle drift and typing, plus whatever Enter's surges have added). The rotor angle,
// each β subunit's place in the binding-change cycle, every proton's journey and every ATP's
// flight are read off P — so draw is pure and any clock can be drawn cold.

const (
	atpC        = 8 // c subunits in the ring (bovine and human: c8)
	atpCStep    = 2 * math.Pi / atpC
	atpPerTurn  = 3.0               // ATP made per full turn (three catalytic β subunits)
	atpHPerATP  = atpC / atpPerTurn // protons per ATP: c/3 ≈ 2.7
	atpIdleRate = 0.56              // protons per unit of idle drift: one every ~45 ticks at rest
	atpTypeRate = 0.031             // protons per unit typed: flat out, a turn in ~8 s
	atpDwellMax = 0.88              // how nearly the ring stops between protons at rest…
	atpDwellMin = 0.22              // …and flat out, when protons arrive faster than it dwells

	atpSurgeProtons = 8.0 // Enter's surge drives an extra turn's worth of protons through
	atpSurgeTicks   = 72  // over this many ticks (8.6 s)
	atpSurgeShow    = 84  // and its glow lingers a little longer
)

// Variety salts (variety.go).
const (
	atpSaltArrive = 0xA7901 // each proton's timing
	atpSaltHaze   = 0xA7902 // a surge's haze: its grain…
	atpSaltBank   = 0xA7903 // …where along the membrane it crowds thickest, and how much
	atpSaltBankW  = 0xA7904
	atpSaltStream = 0xA7905 // the stream up a's channel: how many, how fast
	atpSaltRate   = 0xA7906
	atpSaltSpecks = 0xA7907 // the compartments' specks, per showing
)

// Where the stator sits, and the three β subunits of the still head (azimuth round the axis,
// radians: 0 faces the viewer, positive turns the near side to the right — anticlockwise
// seen from above, the matrix side).
const (
	atpStatorAz = 85 * math.Pi / 180 // subunit a and the peripheral stalk, on the right
	atpBeta0Az  = -90 * math.Pi / 180
)

// atpP is the protons that have passed so far: idle drift and typing, Enter's surges banked,
// and the one under way.
func atpP(st ambientState, s *atpBio) float64 {
	p := float64(st.drift*atpIdleRate) + float64(st.pos*atpTypeRate)
	if s != nil {
		p += s.banked
		if s.on {
			p += atpSurgeExtra(s.age)
		}
	}
	return p
}

// atpShown is the protons the picture and the readout show: atpP with each proton's step
// moved a little earlier or later (variety: the gradient delivers protons unevenly, not on a
// metronome, so the dwells between steps differ). Each proton's interval gets an offset; the
// warp passes from one offset to the next only round the whole numbers, where the ring all but
// stands still, so the steps themselves keep their pace, and it fades out as the dwells melt
// away with typing. It never runs backwards; at seed 0 it is atpP exactly.
func atpShown(st ambientState, s *atpBio) float64 {
	p := atpP(st, s)
	if st.seed == 0 {
		return p
	}
	d := atpDwell(st.energy(), s.surgeLevel(st))
	amp := float64(0.1 * clampF((d-0.3)/(atpDwellMax-0.3), 0, 1))
	if amp <= 0 {
		return p
	}
	j := math.Floor(p)
	f := p - j
	off := func(k float64) float64 { return st.vary(atpSaltArrive, int(wrapModF(k, 1<<20))) }
	o := off(j)
	switch {
	case f < 0.15:
		prev := off(j - 1)
		o = prev + float64((o-prev)*(f+0.15))/0.3
	case f > 0.85:
		o += float64((off(j+1)-o)*(f-0.85)) / 0.3
	}
	return p + float64(amp*o)
}

// atpSurgeExtra is how many extra protons a surge has driven through by age (ticks): a smooth
// spin-up and wind-down.
func atpSurgeExtra(age int) float64 {
	t := clampF(float64(age)/atpSurgeTicks, 0, 1)
	t3 := float64(float64(t*t) * t)
	return float64(atpSurgeProtons*t3) * (float64(t*float64(6*t)) - float64(15*t) + 10)
}

// atpSurgeGlow is how strongly a surge's flood shows (0..1) at age ticks.
func atpSurgeGlow(age int) float64 {
	a := float64(age)
	return dnaSmooth(0, 5, a) * (1 - dnaSmooth(atpSurgeTicks-24, atpSurgeShow, a))
}

// atpDwell is how strongly the ring pauses between protons: nearly to a stop at rest, hardly
// at all flat out (energy 0..1) or in a surge.
func atpDwell(e, surge float64) float64 {
	a := atpDwellMax - float64((atpDwellMax-atpDwellMin)*e)
	return float64(a * (1 - float64(0.8*surge)))
}

// atpRotor is the rotor's angle (radians, wrapped) after p protons: one c-subunit step per
// proton, each step slowing to a near stop (dwell 0..1) as the ring waits for the next one.
// It equals p steps exactly whenever p is whole, and never runs backwards.
func atpRotor(p, dwell float64) float64 {
	f := wrapModF(p, 1)
	n := wrapModF(p-f, atpC)
	steps := n + f - float64(dwell*math.Sin(2*math.Pi*f))/(2*math.Pi)
	return 2 * math.Pi * wrapModF(steps/atpC, 1)
}

// atpBetaPhase is β subunit i's place in Boyer's binding-change cycle after p protons, 0..3:
// 0–1 open (ADP and phosphate come in), 1–2 loose (bound), 2–3 tight (ATP made); at 3 it
// opens again and lets the ATP go. The three are always a third of a cycle apart, and the
// pattern turns with γ: a full cycle per turn.
func atpBetaPhase(p float64, i int) float64 {
	return 3 * wrapModF(p/atpC+float64(i)/3, 1)
}

// atpBetaAz is β subunit i's azimuth; α subunits sit halfway between.
func atpBetaAz(i int) float64 { return atpBeta0Az + 2*math.Pi*float64(i)/3 }

// atpReleaseAge is how many protons ago β subunit i last let an ATP go (0..c).
func atpReleaseAge(p float64, i int) float64 {
	return wrapModF(p/atpC+float64(i)/3, 1) * atpC
}

// atpCount is the ATP made after p protons (c/3 protons each).
func atpCount(p float64) int {
	if p <= 0 {
		return 0
	}
	return int(math.Floor(p / atpHPerATP))
}

// The c-subunits' proton duty. Subunit k carries its proton round from a's entry half-channel
// (just past a, in the turning direction) for c-1 steps — nearly a full lap through the lipid
// — to a's exit half-channel (just before a), where it lets it go to the matrix; it then
// moves one step on, empty, to the entry channel for the next.
//
// atpCLap is where subunit k is in that lap after p protons, 0..c: 0 at the entry channel
// with a fresh proton, c-1 at the exit channel.
func atpCLap(p float64, k int) float64 { return wrapModF(p+float64(k), atpC) }

// atpCAz is subunit k's azimuth for a rotor angle theta. At whole p, subunit k with lap 0
// sits at the entry channel, half a step past a.
func atpCAz(theta float64, k int) float64 {
	return theta + float64(float64(k)*atpCStep) + atpStatorAz + atpCStep/2
}
