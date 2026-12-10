package pixel

import (
	"math"
	"strings"
)

// Trivia notes for the space scenes (warp, europa, quasar, supernova, pulsar, binary, comet,
// jupiter, saturn, earth, nebula, collision, transit, galaxy). Each function returns the note
// for an event on screen now ("" for none) and the scene's standing notes; see trivia.go.
//
// Scenes whose picture changes a lot over their cycle (the quasar's zoom, the supernova's life,
// the collision's stages, Earth's day and night) pick their standing notes by what's on screen,
// with the same number of notes in each list so the turn-taking runs on smoothly. A note about
// something that only shows some of the time (a moon's shadow, the Great Red Spot) has a
// fallback for when it's out of sight. Notes for Enter's micro-event last only as long as it
// does (about two seconds), so they're kept short.

// --- warp --------------------------------------------------------------------------------

const (
	warpJumpNote  = "Warp jump: science fiction. Nothing with mass can reach the speed of light, let alone pass it."
	warpHyperNote = "Hyperspace comes from science fiction: a shortcut outside ordinary space. As far as we know, nothing can travel faster than light."
)

var warpNotes = []string{
	"Stars stream out from the centre because that's where you're heading: things ahead seem to spread apart as you near them, like snow in headlights.",
	"Near light speed the real view would change: stars would bunch up towards the point ahead and turn bluer, while those behind would redden and fade.",
	"Light takes 4.2 years to reach the nearest star, Proxima Centauri. At Voyager 1's speed the trip would take over 70,000 years.",
	"The black between the stars is emptier than any vacuum made on Earth: about one atom in every cubic centimetre.",
}

func triviaWarp(mo *Motion, st ambientState) (event string, standing []string) {
	switch {
	case st.event > 0:
		return warpJumpNote, warpNotes
	case Boost(st.vel, 0) >= 0.5: // the "hyperspace" caption, with the tunnel of light strips
		return warpHyperNote, warpNotes
	}
	return "", warpNotes
}

// --- europa ------------------------------------------------------------------------------

const (
	europaFlybyNote = "Flyby: each loop is timed to meet Europa near its low point. The real Europa Clipper plans 49 flybys, some just 25 km above the ice."
	europaFlashNote = "A flash marks Europa, a moon of ice a little smaller than our own Moon."
)

var europaNotes = []string{
	"A mission's flight plan: Europa Clipper loops round Jupiter, not Europa, because the radiation near Europa would soon wreck it.",
	"Each loop is a long ellipse: the craft races past Jupiter at the near end and crawls at the far end, as Kepler's second law says.",
	"Each new loop is swung round a little from the last, so the flybys pass over different parts of Europa and build up this rosette.",
	"Under Europa's ice lies a salty ocean with perhaps twice the water of all Earth's oceans. Clipper is on its way to judge whether it could host life.",
	"Europa Clipper launched in October 2024 and reaches Jupiter in 2030. The dot on the inner ring is Europa, circling Jupiter every 3.55 days.",
}

func triviaEuropa(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		return europaFlashNote, europaNotes
	}
	t := europaTime(st.pos, st.drift)
	if phase := t/europaOrbitT - math.Floor(t/europaOrbitT); phase < 0.025 || phase > 0.975 {
		return europaFlybyNote, europaNotes // the close-approach glint round Europa
	}
	return "", europaNotes
}

// --- quasar ------------------------------------------------------------------------------

const quasarFlareNote = "Flare: a new blob races down the jet, seeming to outrun light, an illusion of near-light speed aimed almost at us."

// Two notes that hold at every zoom, then two for what the zoom shows: the disk, the lit gas,
// the host galaxy's stars, its shells (only while they're in view), and the widest view.
var (
	quasarNotes = []string{
		"A quasar is a giant black hole swallowing gas so fast that the gas, heated as it swirls in, outshines its whole galaxy.",
		"The jets leave along the black hole's spin axis at nearly light speed. The one heading our way looks far brighter: its light is beamed forward.",
	}
	quasarDiskNotes = []string{
		"The dusty doughnut round the disk is the torus. From the side it hides the bright centre, so the same beast looks quite different from other angles.",
		"The dots whirling round the centre are gas clouds orbiting at thousands of km per second. Their speed is how astronomers weigh the black hole.",
	}
	quasarConeNotes = []string{
		"The faint cones along the jet are gas thousands of light-years out, lit up by the quasar's ultraviolet like dust in a torch beam.",
		"Quasar means quasi-stellar: in early photos they looked like stars, the core too small to resolve. 3C 273 was the first identified, in 1963.",
	}
	quasarHostNotes = []string{
		"The faint stars filling the view belong to the host galaxy, an old elliptical. All its billions of stars together are outshone by the quasar.",
		"The bright knots along the jet are shocks, where faster gas in the jet runs into slower gas ahead and lights up.",
	}
	quasarShellNotes = []string{
		"The thin arcs round the galaxy are shells: stars from a smaller galaxy it swallowed. Mergers like that may be what feeds the black hole.",
		quasarLobeNote,
	}
	quasarWideNotes = []string{
		quasarLobeNote,
		"The smudges around are neighbouring galaxies. The jets reach far past them: end to end they're several times the width of the Milky Way.",
	}
)

const quasarLobeNote = "The jets end in hotspots, slamming into the thin gas between galaxies, then billow into lobes, drawn in false colour: they shine in radio waves."

func triviaQuasar(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		event = quasarFlareNote
	}
	stage := quasarDiskNotes
	switch z := quasarZoom(quasarTime(st.pos, st.drift)); {
	case z >= 5.2: // the shells have shrunk into the core's glare
		stage = quasarWideNotes
	case z >= 4.4: // the host's shells, 40,000–70,000 light-years out, are in view
		stage = quasarShellNotes
	case z >= 3:
		stage = quasarHostNotes
	case z >= 1.4:
		stage = quasarConeNotes
	}
	return event, []string{quasarNotes[0], stage[0], quasarNotes[1], stage[1]}
}

// --- supernova ---------------------------------------------------------------------------

const (
	snDimNote      = "A dust cloud is drifting across the star's face, as in Betelgeuse's Great Dimming of 2019–20, when it faded enough to notice by eye."
	snCollapseNote = "Core collapse: the iron core caves in within a second. Neutrinos escape first: in 1987 detectors caught two dozen, hours before the light."
	snBreakoutNote = "Shock breakout: the blast bursts through the surface in a flash. At its peak a supernova can shine like a billion suns."
	snEchoNote     = "Light echo: the flash, long gone, reflecting off dust further and further away."
	snCoreNote     = "The dot at the centre is what's left of the core: a neutron star about 20 km across but heavier than the Sun."
)

var (
	snGiantNotes = []string{
		"A red supergiant like Betelgeuse: in the Sun's place it would reach beyond the orbit of Mars. Its surface has only a few giant boiling cells.",
		"Only stars over about eight times the Sun's mass die like this. The Sun will end quietly, as a white dwarf.",
		"The star slowly swells and shrinks. Betelgeuse does the same, over roughly 400 days.",
		"The faint ring and dusty clumps are gas the star has shed. SN 1987A had a ring like this, thrown off some 20,000 years before it exploded.",
	}
	snDebrisNotes = []string{
		"The debris keeps the star's layers in order: iron from the core deepest, then silicon and sulfur, oxygen, and the hydrogen envelope outermost.",
		"The fingers grow as thin gas ahead slows the denser debris: heavy stuff pushing into light can't stay smooth (the Rayleigh–Taylor instability).",
		snCoreNote,
		"When the blast wave reaches the ring of gas the star shed, the ring lights up bead by bead, as SN 1987A's ring did.",
	}
	snRemnantNotes = []string{
		"The debris has slowed into a remnant. Cassiopeia A, about 340 years old, is some 10 light-years across and still expanding.",
		"Supernovae scatter the elements they made: much of the oxygen you breathe was forged in stars like this one.",
		snCoreNote,
		"Over tens of thousands of years the remnant fades and its gas mixes into the clouds where new stars, and planets, form.",
	}
)

func triviaSupernova(mo *Motion, st ambientState) (event string, standing []string) {
	sky := &mo.supernova
	u, _ := snPhase(sky.time(st.pos, st.drift))
	switch {
	case u < snBreakout || u >= snRebirth:
		standing = snGiantNotes
	case u < snRemnant:
		standing = snDebrisNotes
	default:
		standing = snRemnantNotes
	}
	if st.event > 0 { // Enter after the star has gone: a light echo
		if eu, _ := snPhase(sky.time(st.eventPos, st.drift)); eu >= snBreakout && eu < snRebirth {
			return snEchoNote, standing
		}
	}
	switch {
	case u >= snDimFrom && u < snDimTo:
		event = snDimNote
	case u >= snNeutrinos && u < snBreakout:
		event = snCollapseNote
	case u >= snBreakout && u < snFireball:
		event = snBreakoutNote
	}
	return event, standing
}

// --- pulsar ------------------------------------------------------------------------------

const pulsarGlitchNote = "Glitch: the spin suddenly jumps, probably as faster-spinning superfluid inside hands some of its spin to the crust."

var pulsarNotes = []string{
	"A pulsar is a dead star's core: a neutron star about 20 km across, heavier than the Sun, spinning up to hundreds of times a second.",
	"Its beams come from the magnetic poles, tilted from the spin axis, so they sweep round like a lighthouse's. We see a pulse when one crosses us.",
	"The loops are its magnetic field, about a trillion times stronger than Earth's, swung round as the star spins.",
	"The ring and the two jets are its wind nebula: particles flung from its equator light the ring, and jets run along the spin axis, as in the Crab.",
	"The web of red and green threads is the wreck of the star that made it. The Crab Nebula's star was seen exploding in 1054.",
	"At rest the HUD reads 1.337 s, the first pulsar, found by Jocelyn Bell Burnell in 1967. Typing spins it up towards the Crab's 33 ms.",
}

func triviaPulsar(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		return pulsarGlitchNote, pulsarNotes
	}
	return "", pulsarNotes
}

// --- binary ------------------------------------------------------------------------------

const (
	binaryNovaNote    = "Nova: gas piled on the small star ignites in a nuclear blast. Unlike a supernova, the star survives."
	binaryMergerNote  = "Merger: the two stars spiral together and become one, in a flash and a last burst of gravitational waves sweeping out across space."
	binaryShellNote   = "The glowing shell is gas flung out in the merger. When neutron stars merge it's called a kilonova, and it forges gold; one was seen in 2017."
	binaryNewPairNote = "A new pair: the cloud gathers into two clumps that swing into orbit. Many stars are born in pairs, from one collapsing cloud that splits."
)

var binaryNotes = []string{
	"The orange star has swollen past its Roche lobe, the zone its own gravity rules, so gas spills from its pointed tip towards its partner.",
	"The stream misses the small star: the orbit swings it aside, so it winds onto a disk that glows hottest, blue-white, near the centre.",
	"Where the stream strikes the disk's rim it makes a bright hot spot, which in real systems adds a hump to the light once every orbit.",
	"The faint spiral stands for gravitational waves, ripples in space itself. They carry off energy, so the pair spirals closer and faster: the chirp.",
}

func triviaBinary(mo *Motion, st ambientState) (event string, standing []string) {
	bp := binaryAt(st.pos, st.drift)
	switch {
	case bp.u >= binaryShellEnd:
		return binaryNewPairNote, binaryNotes
	case bp.u >= binaryMergeAt+0.4*(binaryShellEnd-binaryMergeAt): // the ripple has swept past
		return binaryShellNote, binaryNotes
	case bp.u >= binaryMergeAt:
		return binaryMergerNote, binaryNotes
	case st.event > 0:
		return binaryNovaNote, binaryNotes
	}
	return "", binaryNotes
}

// --- comet -------------------------------------------------------------------------------

const (
	cometOutburstNote   = "Outburst: part of the nucleus gives way, throwing off a cloud of dust."
	cometPerihelionNote = "Perihelion: closest to the sun, the comet moves fastest and boils off the most gas and dust, so its tails are at their longest."
	cometDisconnectNote = "The ion tail is snapping off: a twist in the solar wind's magnetic field cuts it loose, and a new tail grows. NASA saw this happen to comet Encke in 2007."
)

var cometNotes = []string{
	"The green glow round the head is the coma: carbon gas (C₂) glowing in sunlight. Sunlight breaks it up before it can reach the tails.",
	"The straight blue tail is ions, blown back by the solar wind, so it points away from the sun rather than trailing behind the comet.",
	"The broad, curved tail is dust pushed out by sunlight. Heavier grains lag behind along the orbit, which bends it.",
	"The nucleus is a dirty snowball a few km across. Where sunlight warms it, jets of gas burst out sunward and curl as it turns.",
	"Kepler's second law: on its long ellipse the comet crawls far out and whips round the sun, so it spends most of its time far away.",
}

func triviaComet(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		return cometOutburstNote, cometNotes
	}
	ph := cometPhase(st.pos, st.drift)
	nu := keplerNu(ph-math.Floor(ph), cometEcc)
	far := (1 + cometEcc) / (1 + cometEcc*math.Cos(nu)) // distance from the sun over perihelion's
	if far < 1.25 {                                     // the readout's "perihelion!"
		return cometPerihelionNote, cometNotes
	}
	// A disconnection running down the ion tail, as the scene draws it: while the comet is
	// active, and until the break has run off the tail's end.
	act := clampF(1.5*math.Pow(1/far, 1.1), 0.06, 1)
	dc := (st.pos+st.drift*cometIdleRate)/600 + 0.45
	if dc -= math.Floor(dc); dc < 0.3 && act > 0.12 {
		return cometDisconnectNote, cometNotes
	}
	return "", cometNotes
}

// --- jupiter -----------------------------------------------------------------------------

const (
	jupiterImpactNote  = "Impact: a comet fragment has struck just behind the edge, as Shoemaker-Levy 9's did in 1994. Their fireballs rose some 3,000 km above the clouds."
	jupiterScarNote    = "The dark blot is an impact scar, debris from the fireball. Some of Shoemaker-Levy 9's scars were as wide as Earth and lasted for months."
	jupiterGRSNote     = "The Great Red Spot comes round once a turn: a storm wider than Earth that has raged for at least 190 years, shrinking since the 1800s."
	jupiterHotSpotNote = "The blue-grey patches by the bright equator are hot spots, gaps in the clouds onto warmer depths. NASA's Galileo probe dropped into one in 1995."
	jupiterShadowNote  = "The black dot on the clouds is a moon's shadow. Anyone standing under it would see a total eclipse of the Sun."
	jupiterEclipseNote = "A moon has slipped into Jupiter's shadow and gone dark. In 1676 Ole Rømer timed eclipses like this to show that light takes time to travel."
	jupiterIoNote      = "Io, the moon closest in, is the most volcanic world known: Jupiter's tides flex it and heat its insides."
)

var jupiterNotes = []string{
	jupiterGRSNote,
	jupiterHotSpotNote,
	"The pale zones are rising gas capped with ammonia-ice clouds; the brown belts are where it sinks, so we see deeper, darker clouds.",
	"The four moons Galileo saw in 1610 swing back and forth in a line. Io, Europa and Ganymede are locked in step: four orbits, two, one.",
	jupiterShadowNote, // or an eclipse, or Io
	"A day on Jupiter is under ten hours, the shortest of any planet. The spin flattens it: it's about 7% wider at the equator than from pole to pole.",
}

func triviaJupiter(mo *Motion, st ambientState) (event string, standing []string) {
	days := jupiterDays(st.pos, st.drift)
	for _, im := range mo.jupiter.impacts {
		if age := mo.Tick - im.tick; age >= 0 && age < jupiterPlume {
			event = jupiterImpactNote
		}
	}
	if event == "" {
		for _, im := range mo.jupiter.impacts {
			age := mo.Tick - im.tick
			// The scar's black heart has mostly faded by the last stretch of its life; before
			// that it shows while it's turned towards us.
			if age >= jupiterPlume && age <= jupiterScarTicks*85/100 && math.Cos(im.lon+jupiterRotation(days, 60)) > 0.3 {
				event = jupiterScarNote
			}
		}
	}
	moon := jupiterIoNote
	moons := jupiterMoonsAt(days, st.seed)
	for _, v := range moons {
		if v.eclipsed && !v.hidden {
			moon = jupiterEclipseNote
		}
	}
	for _, v := range moons {
		if v.shadow {
			moon = jupiterShadowNote
		}
	}
	return event, []string{jupiterNotes[0], jupiterNotes[1], jupiterNotes[2], jupiterNotes[3], moon, jupiterNotes[5]}
}

// --- saturn ------------------------------------------------------------------------------

const (
	saturnSpokesNote = "Spokes: dust lifted off the B ring by static charge, turning with Saturn's magnetic field."
	saturnGapNote    = "The probe is crossing the ring plane through the Cassini Division. In 2017 the real Cassini made 22 dives between the rings and the planet."
	saturnShadowNote = "The black dot on the globe is a moon's shadow: the moon is passing between Saturn and the Sun."
	saturnRingShadow = "The dark band across the globe is the rings' shadow, and Saturn's own shadow cuts across the rings behind it."
)

var saturnNotes = []string{
	"The rings span about 270,000 km yet are mostly only about ten metres thick: countless chunks of water ice, from dust to house-sized.",
	"The dark gap is the Cassini Division, about 4,700 km wide. Bits there would orbit twice for each orbit of the moon Mimas, whose tugs help clear it.",
	"The six-sided pattern round the north pole is a jet stream shaped like a hexagon. Each side is longer than Earth is wide.",
	"The thin gaps in the outer A ring are swept by tiny moons, Pan in the Encke Gap and Daphnis in the Keeler Gap, while two more herd the narrow F ring.",
	saturnShadowNote, // or the rings' shadow, with no moon's shadow on the globe
	"The rings' ice is so clean that some think they're only a few hundred million years old, far younger than Saturn.",
}

func triviaSaturn(mo *Motion, st ambientState) (event string, standing []string) {
	t := st.pos + st.drift*saturnIdleRate
	shadow := saturnRingShadow
	if strings.HasSuffix(saturnMoonEvent(t/saturnDotsPerHour, st.seed), "shadow on Saturn") {
		shadow = saturnShadowNote
	}
	standing = []string{saturnNotes[0], saturnNotes[1], saturnNotes[2], saturnNotes[3], shadow, saturnNotes[5]}
	if st.event > 0 { // the camera flash catches the spokes
		return saturnSpokesNote, standing
	}
	s := t/saturnProbeDots + 0.3
	if s -= math.Floor(s); math.Abs(s-0.5) < 0.03 {
		return saturnGapNote, standing
	}
	return "", standing
}

// --- earth -------------------------------------------------------------------------------

const (
	earthLightningNote = "Lightning: Earth has about 45 flashes every second."
	earthSunsetNote    = "Sunset from orbit: the limb glows red and orange as sunlight skims through the thick lower air, and the clouds catch the last light."
	earthSunriseNote   = "Sunrise from orbit comes in seconds, a flare on the edge of the world. Up here you see about 16 of them a day."
	earthGlintNote     = "The bright patch on the sea is sunglint: the sun mirrored in the water. It sits right below the sun and travels with you."
	earthCloudNote     = "The white swirls are clouds. At any moment they cover about two-thirds of the planet."
)

// The screen spans about a quarter of an orbit, so the lists follow the sky over the scene's
// centre, where the readout's day and night are measured.
var (
	earthDayNotes = []string{
		"The thin blue band is the atmosphere seen edge-on. Nine-tenths of all the air lies within 16 km of the ground.",
		earthGlintNote, // or the clouds, with the sun's reflection off screen
		"One orbit takes 92 minutes, so up here day and night last about 45 minutes each.",
		"The little craft with solar panels is the space station, about 400 km up, circling Earth at some 28,000 km/h.",
	}
	earthNightNotes = []string{
		"City lights trace the coasts and gather in clumps where cities sprawl: from orbit, the night side maps where people live.",
		"The faint green line above the horizon is airglow: oxygen about 100 km up, giving back energy it soaked up from sunlight by day.",
		"Aurora curtains rise off the horizon where particles from the Sun, steered by Earth's magnetic field, make oxygen and nitrogen glow.",
		"Stars show only over the night side: by day the sunlit Earth is so bright it drowns them out.",
	}
)

func triviaEarth(mo *Motion, st ambientState) (event string, standing []string) {
	o := earthOrbitAt(st.pos, st.drift)
	s := o - math.Floor(o)
	standing = earthNightNotes
	if s < 0.5 {
		glint := earthGlintNote
		if s < 0.22 || s > 0.37 { // the glint is on screen however the scene is framed
			glint = earthCloudNote
		}
		standing = []string{earthDayNotes[0], glint, earthDayNotes[2], earthDayNotes[3]}
	}
	switch {
	case st.event > 0:
		event = earthLightningNote
	case math.Abs(s-0.5) < 0.03: // the terminator crossing the scene's centre
		event = earthSunsetNote
	case s < 0.03 || s > 0.97: // the sunrise flare beside the scene's centre
		event = earthSunriseNote
	}
	return event, standing
}

// --- nebula ------------------------------------------------------------------------------

const (
	nebulaBirthNote     = "A new star has just switched on inside a pillar: the gas around it collapsed until its core grew hot enough to fuse hydrogen."
	nebulaSupernovaNote = "A massive star has gone supernova: its shock wave lights up the gas and the pillars' rims as it rolls past."
	nebulaNewShellNote  = "The supernova has left a glowing shell round the neutron star it made, which now blinks as a pulsar."
	nebulaRemnantNote   = "The faint shells are supernova remnants. The blinking dot in each is the neutron star left behind, now a pulsar."
	nebulaGasNote       = "The teal haze is gas lit by the cluster: ultraviolet strips its atoms of electrons, and they glow as they win them back."

	nebulaBirthTicks = 60  // a newborn's note: its flash, then a while as the newest star
	nebulaShellTicks = 100 // a pillar star's supernova: its new shell's note, after the shock
)

var nebulaNotes = []string{
	"The dark pillars are cold gas and dust, light-years tall, like the Eagle Nebula's Pillars of Creation. Stars are forming inside them.",
	"The pillar tips glow where ultraviolet from the hot cluster at top right heats them and boils their gas away: they're slowly eroding.",
	"Massive blue stars burn out in a few million years; small warm ones like the Sun last billions. So the big ones die while the nursery is young.",
	"Here about a third of newborns are massive. In real nurseries it's under 1 in 100, but each one outshines thousands of small stars.",
	nebulaRemnantNote, // or the gas, before any star has gone
}

func triviaNebula(mo *Motion, st ambientState) (event string, standing []string) {
	sky := &mo.nebula
	t := st.pos + st.drift*nebulaIdleRate
	last := nebulaGasNote
	for k, at := range sky.blasts {
		age := mo.Tick - at
		switch {
		case age < 0:
		case age < nebulaBlastTicks:
			event = nebulaSupernovaNote
		case k >= 0: // a pillar star leaves a remnant (a cluster giant's place just empties)
			last = nebulaRemnantNote
			if age < nebulaShellTicks && event != nebulaSupernovaNote {
				event = nebulaNewShellNote
			}
		}
	}
	if event == "" {
		for k, at := range sky.births {
			if age := mo.Tick - at; age >= 0 && age < nebulaBirthTicks && t < nebulaStarAt(k).dies {
				if _, gone := sky.blasts[k]; !gone {
					event = nebulaBirthNote
				}
			}
		}
	}
	return event, []string{nebulaNotes[0], nebulaNotes[1], nebulaNotes[2], nebulaNotes[3], last}
}

// --- collision ---------------------------------------------------------------------------

const collisionStarburstNote = "Starburst: the collision squeezes gas clouds, setting off a burst of new stars."

var (
	collisionNotes = []string{
		"Stars almost never collide: they're so far apart that the galaxies pass through each other. It's gravity that tears them into new shapes.",
		"This is a real kind of simulation: stars as points pulled by the two cores, as Alar and Juri Toomre did in 1972 to explain tidal tails.",
	}
	collisionApproachNotes = []string{
		"Andromeda is falling towards our Milky Way. They may merge like this within ten billion years, though recent studies put the odds near even.",
		"One galaxy lies flat in the plane of their orbit and the other is tilted, so the encounter will pull them into different shapes.",
	}
	collisionTailNotes = []string{
		"Tidal tails: the far side of each disk is flung out into long arcs by the other's pull, as in the Antennae and Mice galaxies.",
		"The pink knots are new star clusters: clouds of gas squeezed in the encounter collapse into stars.",
	}
	collisionMergedNotes = []string{
		"The cores have merged. Given time, two spirals like these settle into one big elliptical galaxy, its stars on random orbits.",
		"The tails fall back over hundreds of millions of years, and the two central black holes sink together and may merge too.",
	}
)

func triviaCollision(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		event = collisionStarburstNote
	}
	stage := collisionApproachNotes
	if run := collideReady.Load(); run != nil { // not collisionRunReady: that starts the run
		f, _ := collideFrame(st.pos, st.drift, run.playable())
		switch i := int(f); {
		case run.merged >= 0 && i >= run.merged:
			stage = collisionMergedNotes
		case i > run.firstPass:
			stage = collisionTailNotes
		}
	}
	return event, []string{collisionNotes[0], stage[0], collisionNotes[1], stage[1]}
}

// --- transit -----------------------------------------------------------------------------

const (
	transitFlareNote = "Flare: a burst of magnetic energy throws a loop of hot gas off the star, spiking its light."
	transitDipNote   = "A planet is crossing its star, blocking a sliver of light, so the light curve dips. Dips that repeat on time give the planet's year."
)

var transitNotes = []string{
	"This is how most known exoplanets were found: Kepler and TESS watched stars for tiny, regular dips in their light.",
	"We only see transits when an orbit is almost exactly edge-on. For an Earth round a Sun-like star the chance is about 1 in 200.",
	"The star is darker at its edge (limb darkening): there we see its cooler upper layers. That's why the dips have rounded bottoms.",
	"Dark starspots turn with the star, making the baseline wave gently. A planet crossing a spot blocks less light: a small bump in the dip.",
	"A dip's depth is the planet's share of the star's disk: Jupiter would dim the Sun by about 1%, Earth by less than 0.01%.",
}

func triviaTransit(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		return transitFlareNote, transitNotes
	}
	if _, crossing := transitSystemFor(st.seed).flux(st.pos + st.drift*transitIdleRate); crossing > 0 {
		return transitDipNote, transitNotes
	}
	return "", transitNotes
}

// --- galaxy ------------------------------------------------------------------------------

const galaxySupernovaNote = "A supernova: for a few weeks one dying star can outshine billions."

var galaxyNotes = []string{
	"The arms aren't fixed crowds of stars: stars drift in and out of them, like cars through a traffic jam. Fixed arms would wind up in a few turns.",
	"The pink knots in the arms are clouds where new stars are forming. Arms are where gas piles up, so they're lit by young, bright, blue stars.",
	"Between the arms there are plenty of stars too: it looks darker only because the brightest, short-lived stars stay near the arms.",
	"The bright bulge is old stars crowded round a central black hole. Ours, in the Milky Way, weighs about four million Suns.",
	"The HUD counts about 250 million years a turn, close to the Sun's own orbit. The Sun has gone round about 20 times.",
}

func triviaGalaxy(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		return galaxySupernovaNote, galaxyNotes
	}
	return "", galaxyNotes
}
