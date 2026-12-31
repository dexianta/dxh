package pixel

// Notes for /pixel chickens (chickens.go).

const (
	chickensCornNote = "Corn! A hen can't chew, so she swallows a grain whole. A muscular pouch, the gizzard, grinds it up with small stones she has swallowed."
	chickensCrowNote = "Roosters crow before dawn by an inner clock, before there's any light to see. The top rooster goes first, and the others follow in order of rank."
)

var chickensNotes = []string{
	"A walking chicken holds its head still while its body moves on, then jerks it forward to catch up. That keeps what it sees steady.",
	"The pecking order is real. A Norwegian, Thorleif Schjelderup-Ebbe, described it in the 1920s after watching hens since he was a boy.",
	"Hens scratch at the ground to turn up seeds and insects, then step back to see what's there. Chicks do it within days of hatching.",
	"Chickens come from the red junglefowl of Southeast Asia, which still lives wild in the forests there.",
	"Chickens see colour better than we do: their eyes have four kinds of colour cone to our three, one of them for violet light.",
	"A rooster that finds something good often calls the hens over and lets them eat it, picking it up and dropping it to show them.",
}

// triviaChickens: the corn's note while Enter's handful is about, the rooster's while he crows.
func triviaChickens(mo *Motion, st ambientState) (event string, standing []string) {
	lying, flying := mo.yard.corn()
	switch {
	case mo.yard.fed > 0 && mo.yard.fed < 12 && lying+flying > 1:
		return chickensCornNote, chickensNotes
	case mo.yard.crowing():
		return chickensCrowNote, chickensNotes
	}
	return "", chickensNotes
}
