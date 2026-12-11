package pixel

const pondCarpNote = "A carp rising to feed: its flank flashes silver as it turns just under the surface, and the swirl it leaves sends out one wide ring."

var pondNotes = []string{
	"Raindrop ripples are capillary-gravity waves: surface tension and gravity both pull the water flat. On water they can't run slower than about 23 cm/s.",
	"Rings from different drops pass straight through each other: where they cross, the small waves simply add up (superposition) and carry on unchanged.",
	"A drop's splash throws up a thin crown of water; then the crater it punched collapses and a jet shoots up from the middle, sometimes pinching off a droplet.",
	"A ring fades as it widens: the same energy is spread round an ever longer circle, and the water's viscosity damps the shortest ripples first.",
	"Carp mostly root in the mud for food, but on warm evenings they also rise to suck insects off the surface. Type faster and the drizzle turns to a shower.",
}

// triviaPond: the carp's note while Enter's glint and ring are on the water (drawPondCarp
// draws them across the micro-event), the standing notes otherwise.
func triviaPond(mo *Motion, st ambientState) (event string, standing []string) {
	if st.event > 0 {
		return pondCarpNote, pondNotes
	}
	return "", pondNotes
}
