package pixel

// Notes for /pixel embers (embers.go).

const (
	embersLogNote     = "A log settles: it cracks open fresh char, which glows at once, and stirs the updraft, so a gust of sparks flies up and the fire brightens."
	embersRoaringNote = "A roaring fire: more heat makes a stronger updraft, so the embers rise faster and climb higher before they cool and go dark."
)

var embersNotes = []string{
	"An ember's colour is its temperature, as with any glowing body: yellow-white is hottest, then orange, then deep red as it cools.",
	"Hot things first glow a dim red at about 525 °C, the Draper point. A cooler ember is still hot, but almost all its glow is infrared.",
	"Embers ride the fire's updraft: hot air is less dense than the cool air around it, so it rises, carrying small flakes of glowing char with it.",
	"Wood burns in stages. It dries, then heat breaks it down into gases (pyrolysis) that burn as flames, and what's left is char, glowing without a flame.",
	"The updraft is turbulent: its eddies make each ember sway and now and then swirl, and the climb slows as the rising air mixes and cools.",
}

func triviaEmbers(mo *Motion, st ambientState) (event string, standing []string) {
	switch {
	case st.event > 0: // the gust of sparks and the glow (drawEmberLog)
		return embersLogNote, embersNotes
	case embersReadout(st) == "embers · roaring":
		return embersRoaringNote, embersNotes
	}
	return "", embersNotes
}
