package pixel

import (
	"strings"
	"testing"
)

// The biology scenes (dna, neuron, mitosis, physarum, turing, ants, abyss) vary in small
// details from showing to showing; whatever the seed, each still opens on something to see,
// keeps to the open space beside the chat, survives a long-running clock, moves at its usual
// pace, and answers Enter visibly in the picture.

var bioLifeScenes = []Scene{SceneDNA, SceneNeuron, SceneMitosis, ScenePhysarum, SceneTuring, SceneAnts, SceneAbyss}

func bioLitCells(cells []Cell) (n int) {
	for _, c := range cells {
		if c.Bits != 0 {
			n++
		}
	}
	return n
}

// bioLitLeftOf counts lit cells left of column col (where the chat's prose runs).
func bioLitLeftOf(cells []Cell, cols, col int) (n int) {
	for i, c := range cells {
		if c.Bits != 0 && i%cols < col {
			n++
		}
	}
	return n
}

func TestBioLifeVariedShowingsHoldTheirInvariants(t *testing.T) {
	Warm()
	const cols, rows = 184, 44
	column := proseAnchor(cols, 2, 41)
	prose := int(column.cx-column.r) / 2 // the open column's left edge, in cells
	for _, sc := range bioLifeScenes {
		var classicProse int
		for _, seed := range varietySeeds {
			// Opens on something to see.
			opening := Motion{Seed: seed}
			cells, _ := opening.Frame(sc, 180, 56, CenteredAnchor(180, 56), nil)
			if lit := bioLitCells(cells); lit < 200 {
				t.Fatalf("%s seed %#x: only %d lit cells on a fresh clock", sc, seed, lit)
			}
			// Keeps to the open column beside the prose about as the classic scene does.
			mo := Motion{Seed: seed}
			for range 60 {
				mo.Step(sc, true)
			}
			cells, _ = mo.Frame(sc, cols, rows, column, nil)
			left := bioLitLeftOf(cells, cols, prose)
			if seed == 0 {
				classicProse = left
			} else if left > classicProse+classicProse/4+20 {
				t.Fatalf("%s seed %#x: %d lit cells over the prose (classic %d)", sc, seed, left, classicProse)
			}
			// Pace: a calm tick changes a modest share of the picture.
			before := cells
			mo.Step(sc, true)
			after, _ := mo.Frame(sc, cols, rows, column, nil)
			changed := 0
			for i := range after {
				if after[i] != before[i] {
					changed++
				}
			}
			if lit := bioLitCells(after); changed*2 > lit+50 {
				t.Fatalf("%s seed %#x: %d of %d lit cells changed in one calm tick", sc, seed, changed, lit)
			}
			// Enter shows in the picture, in the open column.
			twin := Motion{Seed: seed} // the same showing, without the Enter
			for range 61 {
				twin.Step(sc, true)
			}
			mo.Pos += 40 // the message just typed
			twin.Pos += 40
			mo.Send(sc, true)
			for range 4 {
				mo.Step(sc, true)
				twin.Step(sc, true)
			}
			lit, _ := mo.Frame(sc, cols, rows, column, nil)
			plain, _ := twin.Frame(sc, cols, rows, column, nil)
			diff := 0
			for i := range lit {
				if lit[i] != plain[i] && i%cols >= prose {
					diff++
				}
			}
			if diff < 8 {
				t.Fatalf("%s seed %#x: Enter changed only %d cells in the open column", sc, seed, diff)
			}
			// A long-running clock.
			long := Motion{Pos: 2e6, Drift: 5e5, Vel: 1, Seed: seed}
			cells, _ = long.Frame(sc, 180, 56, CenteredAnchor(180, 56), nil)
			if lit := bioLitCells(cells); lit < 40 {
				t.Fatalf("%s seed %#x: only %d lit cells on a long-running clock", sc, seed, lit)
			}
			if got := long.Readout(sc, nil); got == "" || strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
				t.Fatalf("%s seed %#x: readout %q on a long-running clock", sc, seed, got)
			}
		}
	}
}

// Varied showings really do differ from the classic one, and from each other.
func TestBioLifeShowingsDiffer(t *testing.T) {
	Warm()
	const cols, rows = 120, 40
	an := CenteredAnchor(cols, rows)
	for _, sc := range bioLifeScenes {
		var frames [][]Cell
		for _, seed := range []uint32{0, replaySeed, 0xC0FFEE} {
			mo := Motion{Seed: seed}
			for range 30 {
				mo.Step(sc, true)
			}
			cells, _ := mo.Frame(sc, cols, rows, an, nil)
			frames = append(frames, cells)
		}
		for a := 0; a < len(frames); a++ {
			for b := a + 1; b < len(frames); b++ {
				diff := 0
				for i := range frames[a] {
					if frames[a][i] != frames[b][i] {
						diff++
					}
				}
				if diff < 20 {
					t.Fatalf("%s: showings %d and %d differ in only %d cells", sc, a, b, diff)
				}
			}
		}
	}
}
