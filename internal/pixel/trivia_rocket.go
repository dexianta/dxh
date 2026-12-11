package pixel

// The rocket's notes. Figures from Apollo 11's flight record (NASA SP-4029) and the Saturn V's
// published specifications.

const (
	rocketLiftoffNote = "Liftoff. Five F-1 engines burn about 13 t of kerosene and liquid oxygen a second, for some 34.5 MN of thrust under a rocket of about 2,900 t."
	rocketMaxQNote    = "Max-Q at 1:23, about 13.6 km up: the air pushes hardest on the rocket here, as speed keeps climbing while the air thins. Apollo 11 felt about 35 kPa."
	rocketStagingNote = "Staging at 2:41, 66 km up: the empty S-IC lets go, its retrorockets push it back, and the S-II's five J-2s light. Shedding dead weight is why rockets stage."
	rocketSkirtNote   = "Skirt separation at 3:12: the ring that sat between the stages, around the J-2 engines, falls away in a second separation about 30 s after the first."
	rocketTowerNote   = "Tower jettison at 3:17: the launch escape tower, there to pull the crew clear in an emergency, fires its own motor and flies off, taking the capsule's cover."
	rocketCutoffNote  = "S-II cutoff at 9:08, about 187 km up. The second stage drops away and the S-IVB's single J-2 burns for another 2.5 minutes to reach orbit."
	rocketOrbitNote   = "Orbit at 11:49, 191 km up at 7.8 km/s: falling around Earth as fast as the ground curves away below. Apollo 11 coasted 2.5 h before heading for the Moon."

	rocketSunsetNote     = "An orbital sunset. In a low orbit the Sun sets about every hour and a half, its light reddening as it passes through the thin band of air on the limb."
	rocketFlareBallNote  = "The F-1s flare. This high, the thin air barely hems the exhaust in, so it spreads into a wide, glowing plume, and the shock diamonds of low altitude are gone."
	rocketFlareKeroNote  = "The F-1s flare. Shock diamonds are where shock waves in the exhaust squeeze it and heat it again, leaving a row of bright knots down the flame."
	rocketFlareHydroNote = "The J-2s flare. Hydrogen and oxygen burn to water vapour with almost no soot, so even at full thrust the flame is pale and nearly see-through."
	rocketGlintNote      = "Sunlight glints off the spacecraft. With no engine burning, the stack and its crew are falling freely, weightless."
)

var rocketNotes = []string{
	"Soon after clearing the tower the Saturn V pitches over and lets gravity bend its path: by the second stage it flies almost level, building speed for orbit.",
	"The Saturn V stood 110.6 m tall. Its first stage, the S-IC, had five F-1 engines making about 34.5 MN of thrust at liftoff.",
	"The black and white stripes on the first stage are a roll pattern: they let engineers watching from the ground see the rocket turn about its long axis.",
	"Kerosene burns orange because its flame is full of soot, specks of carbon glowing hot. Hydrogen burns to water vapour, and its flame is almost invisible.",
	"Shock diamonds form when exhaust leaves the nozzle at a pressure unlike the air around it: it overshoots, shock waves squeeze it, and bright knots line up.",
	"As the air thins, the exhaust leaves the nozzle at a higher pressure than its surroundings and keeps expanding, so the plume swells into a wide, soft ball.",
	"Rockets stage to drop dead weight: an empty stage is only mass to carry. The S-IC alone weighed over 130 t empty, against some 2,000 t of propellant.",
	"The S-II's five J-2 engines and the S-IVB's one burned liquid hydrogen and liquid oxygen, which gives more push per kilogram of propellant than kerosene.",
	"Just below the F-1 nozzles the flame looks dark: the turbines' cooler, fuel-rich exhaust was fed along the nozzle wall to shield it, and burns further down.",
}

// triviaRocket gives the note for the moment of the climb on screen, Enter's flare first.
func triviaRocket(mo *Motion, st ambientState) (event string, standing []string) {
	rt := rocketClock(st)
	t := rt.t
	if t-rocketOrbit > rt.coast-rocketDark { // the night and dawn between launches
		return "", rocketNotes
	}
	if rocketFlare(st) > 0 {
		switch {
		case t >= rocketIgnite && t < rocketOECO1 && rocketAltKm(t) < 25:
			return rocketFlareKeroNote, rocketNotes
		case t >= rocketIgnite && t < rocketOECO1:
			return rocketFlareBallNote, rocketNotes
		case (t >= rocketIgn2 && t < rocketOECO2) || (t >= rocketIgn3 && t < rocketCut3):
			return rocketFlareHydroNote, rocketNotes
		case t >= rocketOECO1:
			return rocketGlintNote, rocketNotes
		}
	}
	switch {
	case t >= rocketIgnite && t < 15:
		return rocketLiftoffNote, rocketNotes
	case t >= 78 && t < 95:
		return rocketMaxQNote, rocketNotes
	case t >= rocketOECO1 && t < 180:
		return rocketStagingNote, rocketNotes
	case t >= rocketSkirt && t < rocketLET:
		return rocketSkirtNote, rocketNotes
	case t >= rocketLET && t < 215:
		return rocketTowerNote, rocketNotes
	case t >= rocketOECO2 && t < 565:
		return rocketCutoffNote, rocketNotes
	case t >= rocketOrbit && t < 740:
		return rocketOrbitNote, rocketNotes
	case t >= rocketOrbit && rocketSunsetOn(st):
		return rocketSunsetNote, rocketNotes
	}
	return "", rocketNotes
}

// rocketSunsetOn reports whether the coast's sunset glows on the limb (drawEarth).
func rocketSunsetOn(st ambientState) bool {
	rt := rocketClock(st)
	if st.pick(rocketSalt+2, rt.loop, 4) == 3 {
		return false // a night launch: no sunset
	}
	tc := rt.t - rocketOrbit
	return tc > rt.coast-140 && tc < rt.coast-62
}
