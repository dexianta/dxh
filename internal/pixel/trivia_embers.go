package pixel

// Notes for /pixel embers (embers.go).

const (
	embersLogNote     = "A gust feeds a fire more oxygen, so it flares, and carries embers downwind. Wind-blown embers start spot fires far ahead of a wildfire's front."
	embersRoaringNote = "A roaring fire: more heat makes a stronger updraft, drawing in more air, so the flames stand taller and more embers fly up, faster and higher."
)

var embersNotes = []string{
	"A flame's yellow and orange is glowing soot: tiny carbon particles at over 1000 °C, shining as any hot body does. Hotter soot glows yellow, cooler soot red.",
	"An ember's colour is its temperature, as with any glowing body: yellow-white is hottest, then orange, then deep red as it cools.",
	"Hot things first glow a dim red at about 525 °C, the Draper point. A cooler ember is still hot, but almost all its glow is infrared.",
	"A fire needs heat, fuel and oxygen, the fire triangle. Take any one away, by smothering, cooling or letting the wood burn out, and it goes out.",
	"A fire breathes: the hot gas above it is lighter than the air around, so it rises, and fresh air is drawn in at the base to feed the flames.",
	"A teepee or log-cabin stack burns well because it leaves gaps: air flows in at the bottom and up through the middle, and the logs heat each other.",
	"Wood burns in stages. It dries, then heat breaks it down into gases (pyrolysis) that burn as flames, and what's left is char, glowing without a flame.",
}

func triviaEmbers(mo *Motion, st ambientState) (event string, standing []string) {
	switch {
	case st.event > 0: // the gust (emberGustOf, drawGustEmbers)
		return embersLogNote, embersNotes
	case embersReadout(st) == "bonfire · roaring":
		return embersRoaringNote, embersNotes
	case embersCatVisit(st).stage != catGone: // the cat, below the gust and the roar (embers_cat.go)
		return embersCatNote, embersNotes
	}
	return "", embersNotes
}
