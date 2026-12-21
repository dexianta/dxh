package pixel

import "math"

// Trivia notes for the deep-sea abyss scene.

const (
	abyssNoteAlarm = "The Atolla's burglar alarm: attacked, it sends blue light racing round its bell, which may startle the attacker or summon a bigger predator to attack it in turn."
	abyssNoteSiph  = "The string of beads far behind is a siphonophore: a colony of specialised animals strung along one stem. Some grow tens of metres long."
	abyssNoteCold  = "About 1,200 m down the water is near 4 °C and no sunlight reaches it. The only light here is made by living things."
	abyssSiphNear  = 0.5 // how near the middle (world units) the siphonophore's float must be for its note
)

var abyssNotes = []string{
	"The blue sparks are plankton that glow only when disturbed, here by the jellies' strokes. Blue carries furthest in seawater, and most deep-sea eyes are tuned to it.",
	"The red jelly is an Atolla. Red light doesn't reach this deep and most animals here can't see it, so red is as good as invisible.",
	"A ring of LEDs mimicking the Atolla's alarm (Edith Widder's e-jelly) drew in the giant squid filmed in its deep-sea home for the first time, in 2012.",
	"The small tall jelly swims by jet, a quick hard squeeze; the wide pale one rows, with gentler strokes that get a second push as the bell refills.",
	"The drifting specks are marine snow: dead plankton, droppings and mucus sinking from above. It's the deep sea's main food.",
	abyssNoteCold, // or, while the siphonophore drifts across the middle, abyssNoteSiph
}

func triviaAbyss(mo *Motion, st ambientState) (event string, standing []string) {
	standing = abyssNotes
	if _, _, _, _, hx := abyssSiph(st.drift, st.seed); math.Abs(hx) < abyssSiphNear {
		standing = append(abyssNotes[:len(abyssNotes)-1:len(abyssNotes)-1], abyssNoteSiph)
	}
	s := &mo.bio.abyss
	if (s.started && s.alarmAge() >= 0) || (!s.started && st.event > 0) {
		return abyssNoteAlarm, standing
	}
	return "", standing
}
