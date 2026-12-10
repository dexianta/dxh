package pixel

import (
	"strings"
	"testing"
)

// The classic scene draws only its five pictures; a varied showing doodles between them, every
// other drawing, each doodle its own, and over a few showings every kind turns up.
func TestFourierDoodlesBetweenPictures(t *testing.T) {
	kinds := map[string]bool{}
	for _, seed := range []uint32{0, replaySeed, 0xC0FFEE, 0x5EED5, 0xBADC0DE} {
		mo := Motion{Seed: seed}
		var seq []bool // doodle or picture, drawing by drawing
		for mo.Tick < 12000 && len(seq) < 8 {
			mo.Key(false)
			mo.Step(SceneFourier, true)
			s := &mo.bio.fourier
			if len(seq) == 0 || s.ticks == 1 {
				seq = append(seq, s.doodle)
				if s.doodle {
					kinds[s.shape().name] = true
					if !strings.Contains(mo.Readout(SceneFourier, nil), s.shape().name) {
						t.Fatalf("seed %#x: the readout should name the doodle %q, got %q", seed, s.shape().name, mo.Readout(SceneFourier, nil))
					}
				}
			}
		}
		if len(seq) < 8 {
			t.Fatalf("seed %#x: only %d drawings in %d ticks", seed, len(seq), mo.Tick)
		}
		for i, doodle := range seq {
			if want := seed != 0 && i%2 == 1; doodle != want {
				t.Fatalf("seed %#x drawing %d: doodle %v, want %v (sequence %v)", seed, i, doodle, want, seq)
			}
		}
	}
	if len(kinds) != fourierDoodleKinds {
		t.Fatalf("every kind of doodle should turn up, got %v", kinds)
	}
}

// Every doodle is a proper drawing for the chain: many terms, energy, a sensible size.
func TestFourierDoodlesAreWellFormed(t *testing.T) {
	for _, seed := range varietySeeds[1:] {
		for k := range 12 {
			sh := fourierDoodle(seed, k)
			if len(sh.terms) < fourierMaxTerms || sh.energy <= 0 || sh.halfW <= 0.2 || sh.halfH <= 0.2 || sh.halfW > 1.0001 || sh.halfH > 1.0001 {
				t.Fatalf("seed %#x doodle %d (%s): %d terms, energy %v, half %v × %v", seed, k, sh.name, len(sh.terms), sh.energy, sh.halfW, sh.halfH)
			}
			if again := fourierDoodle(seed, k); again.terms[0] != sh.terms[0] || again.name != sh.name {
				t.Fatalf("seed %#x doodle %d differs when made again", seed, k)
			}
		}
	}
}

// A doodle arrives with its own note.
func TestFourierDoodleNote(t *testing.T) {
	mo := Motion{Seed: replaySeed}
	for mo.Tick < 12000 {
		mo.Step(SceneFourier, true)
		if s := &mo.bio.fourier; s.doodle && s.ticks == 1 {
			for range 3 {
				mo.Step(SceneFourier, true)
			}
			if got := mo.Trivia(SceneFourier); !strings.Contains(got, "made up just now") || len([]rune(got)) > 170 {
				t.Fatalf("a doodle's arrival note, got %q", got)
			}
			return
		}
	}
	t.Fatal("no doodle came")
}
