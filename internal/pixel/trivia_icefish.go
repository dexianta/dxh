package pixel

// Notes for /pixel icefish (icefish.go).

const (
	icefishCatchNote  = "A catch through the ice. Inuit have long fished for Arctic char this way, jigging a lure on a short line: lifted and dropped to draw a fish in."
	icefishSquallNote = "Blowing snow: a strong wind lifts loose snow off the ground and carries it along. A falling snowflake drifts down slowly, so wind sweeps it far sideways."
	icefishAuroraNote = "An aurora: charged particles from the Sun, steered in by Earth's magnetic field, make the thin upper air glow. Its common pale green is oxygen's light."
)

// icefishHuskyNotes are the dog's notes, one a visit, up while it's out of the igloo.
var icefishHuskyNotes = []string{
	"Sled dogs like the husky have a double coat: a dense, woolly undercoat under longer guard hairs. To sleep they curl up with the bushy tail over the nose.",
	"Qimmiq is the Inuktitut word for dog. Inuit sled dogs pulled the qamutik, a sled for heavy loads, often in a fan hitch: each dog on its own line.",
	"The Siberian husky comes from the Chukchi people of northeastern Siberia, who bred it to pull light sleds over long distances in the cold.",
}

// icefishHuskyNote is the note for the husky's visit hv.
func icefishHuskyNote(hv huskyVisit) string {
	return icefishHuskyNotes[int(hv.h(40)*float64(len(icefishHuskyNotes)))%len(icefishHuskyNotes)]
}

var icefishNotes = []string{
	"Iglu simply means house in Inuktitut. The snow-block dome is one kind, built in winter, often as a shelter out on the sea ice on hunting trips.",
	"Anorak comes from the Greenlandic anoraq: a hooded pullover of skin, made to keep out the wind.",
	"A fur ruff round a hood holds a pocket of still air in front of the face, so the wind can't strip the warmth from the skin.",
	"Fresh snow is mostly air, porous and soft, so it soaks up sound. That's the hush after a snowfall.",
	"Spindrift is loose snow a gust lifts off the surface and streams along in low ribbons. On open ice the wind also carves snow into sharp ridges called sastrugi.",
}

func triviaIcefish(mo *Motion, st ambientState) (event string, standing []string) {
	switch {
	case st.event > 0: // the catch (drawCatch)
		return icefishCatchNote, icefishNotes
	case st.typedEnergy() >= 0.8: // the squall (icefishReadout)
		return icefishSquallNote, icefishNotes
	case iceAuroraEnv(st, iceTime(st)) > 0.3: // the aurora (drawAurora), while it's well up
		return icefishAuroraNote, icefishNotes
	}
	if hv := iceHuskyVisit(st); hv.on { // the husky's out (drawHusky)
		return icefishHuskyNote(hv), icefishNotes
	}
	return "", icefishNotes
}
