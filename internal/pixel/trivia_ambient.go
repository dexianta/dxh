package pixel

import "math"

// Trivia notes for the quiet ambient scenes (aurora, snow, fireflies, shore).

func ambientSwell(st ambientState) float64 { return math.Sin(st.eventPhase() * math.Pi) }

const (
	auroraSubstormNote = "A substorm: energy stored in Earth's magnetic field snaps loose. The curtains brighten, and fast electrons reach below 100 km, where nitrogen glows pink."
	auroraStormNote    = "kp 5 or more is a geomagnetic storm, and the aurora spreads away from the poles. In the great storm of 1859, people saw it as far south as Cuba."
)

var auroraNotes = []string{
	"Green is oxygen, struck by fast electrons about 100 to 250 km up. Violet and blue come from nitrogen; red from oxygen higher still.",
	"The curtains hang straight down because the electrons spiral along Earth's magnetic field lines, which plunge almost vertically near the poles.",
	"An auroral curtain can be thousands of kilometres long yet only a kilometre or so thick. Seen from below, its folds look like drapes.",
	"The kp figure is the planetary K-index, 0 to 9: how disturbed Earth's magnetic field is. Typing stirs it up here, and the curtains brighten with it.",
	"Most auroral electrons aren't fresh from the Sun: the solar wind loads Earth's magnetic field with energy, which flings the field's own electrons down.",
}

func triviaAurora(mo *Motion, st ambientState) (event string, standing []string) {
	switch {
	case st.event > 0 && ambientSwell(st) > 0.3: // the pink lower edge (drawAuroraField)
		return auroraSubstormNote, auroraNotes
	case st.event == 0 && 1+int(st.energy()*8) >= 5: // the readout's kp
		return auroraStormNote, auroraNotes
	}
	return "", auroraNotes
}

const (
	snowGustNote     = "A gust whirls the snow into an eddy. Wind curling behind trees, walls and ridges slows down and drops its snow, which is how drifts build up."
	snowBlizzardNote = "A blizzard is about wind, not snowfall: US forecasters need 35 mph (56 km/h) winds and snow cutting visibility to 400 m, for three hours."
)

var snowNotes = []string{
	"A classic snowflake has six arms, because water freezes into a hexagonal lattice. The arms grow alike since all six meet the same air on the way down.",
	"Snowflakes fall at about 1 m/s, slow enough to sway. The nearer, bigger flakes here fall faster than the far ones, which gives the scene its depth.",
	"Snow is white though ice is clear: light bounces off countless crystal faces and comes back out in every colour at once.",
	"Fresh snow can be over 90% air. The air between the crystals soaks up sound, which is why a snowy night is so quiet.",
	"The depth counter shows the drift piling up. On average 10 cm of snow melts down to about 1 cm of water, though wet snow holds much more.",
}

func triviaSnow(mo *Motion, st ambientState) (event string, standing []string) {
	switch {
	case st.event > 0 && ambientSwell(st) > 0: // the swirl (drawSnowField)
		return snowGustNote, snowNotes
	case st.event == 0 && st.energy() > 0.45: // streaking flakes and the readout's "blizzard"
		return snowBlizzardNote, snowNotes
	}
	return "", snowNotes
}

const firefliesSyncNote = "Flashing in sync: in the Smoky Mountains, Photinus carolinus fireflies flash together in bursts. Each male keeps time with his neighbours; none leads."

var firefliesNotes = []string{
	"Fireflies are beetles, not flies. They make light by mixing luciferin with oxygen, helped by an enzyme, luciferase: cold light, with almost no heat.",
	"Each species has its own flash code. Males flash as they fly; a female answers from the grass after a set delay, and he homes in on her.",
	"A firefly switches its lantern on with oxygen: a nerve signal lets oxygen reach the light-making cells, and they flash.",
	"Firefly larvae glow too. The light is thought to be a warning: fireflies carry bitter defensive chemicals that predators learn to avoid.",
	"Photuris females copy other species' answering flashes to lure their males in, then eat them. Researchers call them femmes fatales.",
}

func triviaFireflies(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 && ambientSwell(st) >= 0.15 { // every firefly lit (drawFirefliesField)
		return firefliesSyncNote, firefliesNotes
	}
	return "", firefliesNotes
}

const shoreGlowNote = "Stirred by the breaking wave, dinoflagellates flash blue: in each cell the enzyme luciferase makes luciferin give off light, in flashes about a tenth of a second long."

var shoreNotes = []string{
	"Blue nights on the beach often come with red tides: blooms of dinoflagellates such as Lingulodinium polyedra, dense enough to tint the water red-brown by day.",
	"Dinoflagellates are single-celled plankton. They flash when the water around them is sheared or stirred: by a breaking wave, a swimmer's hand, a boat's wake.",
	"Noctiluca scintillans, known as sea sparkle, is another dinoflagellate that lights up breaking waves.",
	"In shallow water a wave slows and steepens. When its crest outruns the water beneath it, the crest pitches forward and the wave breaks.",
	"A wave often breaks first at its peak, and the break then runs along the crest either way. Surfers call this peeling, and ride just ahead of it.",
	"Swell lines crowd together towards the horizon: evenly spaced waves look closer together the further away they are. Type faster and the surf builds.",
}

func triviaShore(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 && shoreGlowLevel(st) > 0 { // the glow on the breakers (drawShoreField)
		return shoreGlowNote, shoreNotes
	}
	return "", shoreNotes
}
