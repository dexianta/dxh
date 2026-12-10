package pixel

// Trivia notes for /pixel duel. The event notes follow the beat under way (bio_duel.go) and
// the rest after an exchange (zanshin, chiburi, nōtō); while they circle the standing notes
// take their turns. The sparring itself is the scene's invention, and the notes say so; what
// they state about the sword, its forms and the clothes is fact.

const (
	duelNoteIai     = "Iai: drawing the sword and cutting in one motion, straight from the scabbard. Iaidō, the art built on it, practises the draw, cut and return as set forms."
	duelNoteKesa    = "Kesa-giri: a diagonal cut down from the shoulder, named for the line of a Buddhist monk's kesa, the robe worn draped over one shoulder."
	duelNoteTsuki   = "Tsuki: a thrust. The katana is above all a cutting sword, but sword schools teach the thrust too; in kendo its target is the throat."
	duelNoteKiriage = "Kiri-age: a cut rising from below, the reverse of a downward diagonal. Every cut is driven from the hips and the whole body, not the arms alone."
	duelNoteParry   = "Uke-nagashi, receiving and letting flow: rather than meeting a blow head on, the raised blade lets it glance off, so the counter can follow at once."
	duelNoteTekko   = "Tekkō: covers for the back of the hand and the wrist, of cloth in everyday dress or with iron plates in armour. The monk's are iron, up to the elbow."
	duelNoteKick    = "A front kick drives the ball of the foot or the heel straight out from a raised knee. It reaches further than a fist, but leaves one foot on the ground."
	duelNoteHigh    = "A high kick reaches far but is slow to land and leaves the kicker on one leg. Rather than meet it, the samurai ducks under it."
	duelNoteClash   = "Steel striking iron throws sparks: tiny shavings torn off, hot enough to burn in the air. A real katana's hard edge would chip doing this."
	duelNoteZanshin = "Zanshin, the remaining mind: after a cut the swordsman stays alert and in guard, ready for whatever comes back, before he lowers the sword."
	duelNoteChiburi = "Chiburi: in iaidō's forms, a sharp flick of the blade after the cut, standing for clearing it before it goes back into the scabbard."
	duelNoteNoto    = "Nōtō: returning the blade to the scabbard. The left hand brings the scabbard's mouth to meet it and the blade slides home slowly, eyes on the opponent."
)

var duelNotes = []string{
	"Kaito the samurai and Tetsu the monk are this scene's own: tetsu is Japanese for iron, after his iron-guarded forearms. Nobody wins; the forms come round again.",
	"A katana's curve, its sori, comes largely from the quench: the hard edge, cooled fast under thin clay, turns to martensite, expands and bows the blade.",
	"Hakama: wide, pleated trousers, five pleats in front and two behind. Their wide legs are often said to hide the footwork beneath them.",
	"The katana was worn edge up, thrust through the sash at the left hip, so that it could be drawn and cut in a single motion: the idea behind iai.",
	"Wandering monks were a familiar sight on old Japan's roads: pilgrims, mendicants, and komusō, who played the flute under woven basket hats.",
	"Cherry blossoms fall within a week or two of opening. In Japanese art their brief beauty stands for transience, and came to be linked with the warrior's life.",
}

func triviaDuel(mo *Motion, st ambientState) (event string, standing []string) {
	return duelEventNote(mo.bio.duel.view(st), duelClock(st)), duelNotes
}

// duelEventNote is the note for what is happening at t ("" while they circle).
func duelEventNote(ms []duelMove, t float64) string {
	mv, p, ok, rest := duelNow(ms, t)
	if ok {
		switch mv.kind {
		case duelIai:
			return duelNoteIai
		case duelKesa:
			return duelNoteKesa
		case duelTsuki:
			return duelNoteTsuki
		case duelKiriage:
			return duelNoteKiriage
		case duelPunch:
			return duelNoteParry
		case duelPunch2:
			return duelNoteTekko
		case duelKick:
			return duelNoteKick
		case duelHighKick:
			return duelNoteHigh
		case duelClash:
			if p < 0.55 {
				return duelNoteClash
			}
			return duelNoteZanshin
		}
	}
	switch {
	case rest < duelRestBack:
		return ""
	case rest < duelRestFlick:
		return duelNoteZanshin
	case rest < 29.5:
		return duelNoteChiburi
	case rest < 47:
		return duelNoteNoto
	}
	return ""
}
