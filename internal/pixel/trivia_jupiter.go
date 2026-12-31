package pixel

// Notes for /pixel jupiter (flat_jupiter.go).

const (
	jupiterCometNote = "In July 1994 the pieces of comet Shoemaker-Levy 9 hit Jupiter at about 60 km a second. The dark bruises, some as big as Earth, lasted for months."
	jupiterIoNote    = "Io is crossing in front of Jupiter. Anyone under its shadow, the small dark spot on the clouds, would see a total eclipse of the Sun."
)

var jupiterNotes = []string{
	"The Great Red Spot is a storm wider than Earth. It has been watched since at least the 1830s, and it's shrinking.",
	"Pale zones and brown belts are clouds at different heights, drawn out into stripes by winds that blow opposite ways side by side.",
	"Jupiter turns once in under ten hours, faster than any other planet. The spin flattens it: it's about 7% wider than it is tall.",
	"Io, Europa and Ganymede keep step: each time Ganymede goes round once, Europa goes round twice and Io four times.",
	"Ganymede, the biggest of the moons here, is the biggest in the solar system. It's wider than the planet Mercury.",
	"Io is the most volcanic place we know. Jupiter's pull kneads it as it goes round, and the heat melts the rock inside.",
}

// triviaJupiter: the comet's note from Enter until its flash fades, Io's while its shadow crosses.
func triviaJupiter(mo *Motion, st ambientState) (event string, standing []string) {
	s := &mo.jupiter
	if age, ok := s.lastComet(st, mo.Tick); ok && age < jupFall+20 {
		return jupiterCometNote, jupiterNotes
	}
	if s.ioCrossing(st) {
		return jupiterIoNote, jupiterNotes
	}
	return "", jupiterNotes
}
