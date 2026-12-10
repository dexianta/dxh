package pixel

// Trivia notes for /pixel chirp (GW150914). The events follow the loop's phases (chirpLateT …
// chirpRingEnd): the chirp of the late inspiral, the merger, the ringdown, and Enter's two
// detectors. They are spaced so that each, held up for its reading time, leaves the next its
// turn at rest. Facts are from the header of bio_chirp.go (Abbott et al., PRL 116, 061102); the
// scene's liberties (slow motion, slow waves, the exaggerated strain, the flash) are named as
// such.

const (
	chirpNoteChirp   = "The chirp: as the holes close in they orbit faster, so the waves rise in pitch and strength. LIGO heard 8 cycles sweep from 35 to 150 Hz in 0.2 s."
	chirpNoteMerger  = "Merger: the shadows join and the waves peak, carrying 3.6×10⁴⁹ watts. The white flash is artistic: merging black holes give off no light at all."
	chirpNoteRing    = "Ringdown: the merged hole shakes off its lopsidedness, ringing at 250 Hz, each ring a third as strong as the last, until it settles, smooth and spinning."
	chirpNoteEnter   = "The wave reached Livingston (blue) 6.9 ms before Hanford (red), 3,000 km away. Hanford's arms are turned relative to Livingston's, so its trace is inverted."
	chirpNoteShadow  = "Each black disc is a shadow, 2.6 times the horizon's width. Light skimming past is bent: the rim is the photon ring, and nearby stars smear into arcs."
	chirpNoteRemnant = "The merged hole weighs 62 Suns, 3 fewer than the pair: that mass left as gravitational waves. It spins at two thirds of the most a black hole can."
)

var chirpNotes = []string{
	"GW150914, the first gravitational waves ever detected (14 September 2015): two black holes of 36 and 29 Suns, merging 1.3 billion light years away.",
	"A gravitational wave stretches space one way and squeezes it the other, then swaps, twice an orbit. Blue is squeezed, violet stretched (much exaggerated).",
	chirpNoteShadow, // chirpNoteRemnant once they have merged
	"The trace below is the strain h a detector records, the fraction by which the wave changes lengths. The marker is now; the faint curve is still to come.",
	"At its peak the strain reaching Earth was 10⁻²¹: LIGO's 4 km arms changed length by 4×10⁻¹⁸ m, about a 400th of the width of a proton.",
	"Shown 150 to 480 times slower than life, its waves crawling at an eighth of light's speed: the real sweep from 35 Hz to the merger took under 0.2 s.",
}

func triviaChirp(mo *Motion, st ambientState) (event string, standing []string) {
	t, _ := chirpNow(st)
	m := chirpGet()
	standing = chirpNotes
	if t >= m.tPeak && t < m.tLast {
		standing = []string{chirpNotes[0], chirpNotes[1], chirpNoteRemnant, chirpNotes[3], chirpNotes[4], chirpNotes[5]}
	}
	switch {
	case mo.bio.chirp.enterAge(st) >= 0:
		event = chirpNoteEnter
	case t >= chirpLateT && t < chirpMergeT:
		event = chirpNoteChirp
	case t >= chirpMergeT && t < chirpRingT:
		event = chirpNoteMerger
	case t >= chirpRingT && t < chirpRingEnd:
		event = chirpNoteRing
	}
	return event, standing
}
