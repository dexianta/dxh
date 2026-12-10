package pixel

import (
	"fmt"
	"strings"
	"testing"
)

// The maths scenes' variety (julia, apollonian, penrose, primes, sunflower, fourier, zeta,
// hopf, tesseract): the invariants every showing keeps, whatever its seed.

var mathsScenes = []Scene{
	SceneJulia, SceneApollonian, ScenePenrose, ScenePrimes, SceneSunflower,
	SceneFourier, SceneZeta, SceneHopf, SceneTesseract,
}

func litCells(cells []Cell) int {
	n := 0
	for _, c := range cells {
		if c.Bits != 0 {
			n++
		}
	}
	return n
}

// Every showing opens with plenty to see, survives a clock days long, and draws the same
// frame twice for the same state.
func TestMathsVarietyOpensSurvivesAndIsStable(t *testing.T) {
	Warm()
	an := CenteredAnchor(180, 56)
	for _, sc := range mathsScenes {
		for _, seed := range varietySeeds {
			mo := Motion{Seed: seed}
			a, _ := mo.Frame(sc, 180, 56, an, nil)
			if n := litCells(a); n < 200 {
				t.Fatalf("%s seed %x: only %d lit cells on a fresh clock", sc, seed, n)
			}
			b, _ := mo.Frame(sc, 180, 56, an, nil)
			for i := range a {
				if a[i] != b[i] {
					t.Fatalf("%s seed %x: the same state drew two different frames", sc, seed)
				}
			}
			long := Motion{Pos: 2e6, Drift: 5e5, Vel: 1, Seed: seed}
			cells, _ := long.Frame(sc, 180, 56, an, nil)
			if n := litCells(cells); n < 40 {
				t.Fatalf("%s seed %x: only %d lit cells on a long-running clock", sc, seed, n)
			}
			if got := long.Readout(sc, nil); got == "" || strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
				t.Fatalf("%s seed %x: readout %q on a long-running clock", sc, seed, got)
			}
		}
	}
}

// Variety keeps to the open space: beside the prose a varied showing puts no more into the
// prose's columns than the classic one does (give or take a little), and keeps its pace — no
// more of the picture changing from one tick to the next than in the classic scene, at rest
// and through Enter.
func TestMathsVarietyKeepsToTheOpenSpaceAndItsPace(t *testing.T) {
	Warm()
	const cols, rows = 184, 44
	an := proseAnchor(cols, 2, 42)
	prose := 16 + 2 + 94 + 3 // the prose's right edge (columns), as proseAnchor
	type run struct{ inProse, maxChange int }
	// The classic scene is watched for longer: variety opens a showing at another point of
	// its story, so the varied one is held to the pace the classic keeps over that stretch.
	measure := func(sc Scene, seed uint32, ticks int) run {
		mo := Motion{Seed: seed}
		var r run
		var prev []Cell
		for tick := 0; tick < ticks; tick++ {
			if tick%100 == 0 {
				mo.Send(sc, true)
			}
			mo.Step(sc, true)
			if tick < 60 {
				continue
			}
			cells, _ := mo.Frame(sc, cols, rows, an, nil)
			in := 0
			for i, c := range cells {
				if col, row := i%cols, i/cols; c.Bits != 0 && col < prose && row >= 2 && row <= 42 {
					in++
				}
			}
			r.inProse = max(r.inProse, in)
			if prev != nil {
				ch := 0
				for i := range cells {
					if (cells[i].Bits != 0) != (prev[i].Bits != 0) {
						ch++
					}
				}
				r.maxChange = max(r.maxChange, ch)
			}
			prev = cells
		}
		return r
	}
	for _, sc := range mathsScenes {
		classic := measure(sc, 0, 760)
		for _, seed := range varietySeeds[1:] {
			got := measure(sc, seed, 160)
			if got.inProse > classic.inProse*5/4+40 {
				t.Errorf("%s seed %x: %d lit cells over the prose, against %d classic", sc, seed, got.inProse, classic.inProse)
			}
			if got.maxChange > classic.maxChange*3/2+60 {
				t.Errorf("%s seed %x: up to %d cells change in a tick, against %d classic", sc, seed, got.maxChange, classic.maxChange)
			}
		}
	}
}

// The notes follow the varied showing: they name what it opens on and what Enter lights.
func TestMathsVarietyNotesFollowTheShowing(t *testing.T) {
	Warm()
	const cols, rows = 120, 40
	an := CenteredAnchor(cols, rows)
	for _, seed := range varietySeeds {
		name := fmt.Sprintf("seed %x", seed)

		// fourier: the note before the first frame names the drawing that frame shows.
		var mo Motion
		mo.Seed = seed
		st := mo.state(SceneFourier)
		st.event = pixelEventTicks
		before, _ := triviaFourier(&mo, st)
		mo.Frame(SceneFourier, cols, rows, an, nil)
		if want := fourierSkeletonNote(fourierShapes()[mo.bio.fourier.d].cum[fourierSkeleton]); before != want {
			t.Fatalf("%s: fourier's note before its first frame is for another drawing", name)
		}

		// tesseract: the standing notes open on the polytope shown.
		mo = Motion{Seed: seed}
		_, standing := triviaTesseract(&mo, mo.state(SceneTesseract))
		mo.Frame(SceneTesseract, cols, rows, an, nil)
		if standing[0] != tessNotes[mo.bio.tesseract.at] {
			t.Fatalf("%s: the tesseract's notes are for another polytope than the one shown", name)
		}

		// primes: the notes for the spiral from 41 exactly when the readout counts from 41.
		mo = Motion{Seed: seed}
		mo.Frame(ScenePrimes, cols, rows, an, nil)
		_, standing = triviaPrimes(&mo, mo.state(ScenePrimes))
		r := mo.bio.primes.readout(mo.state(ScenePrimes), mo.Tick)
		if strings.HasPrefix(r, "41 …") != (standing[0] == primesNotes41[0]) {
			t.Fatalf("%s: primes' notes and readout disagree on the spiral (%q)", name, r)
		}

		// apollonian, penrose, hopf, primes: Enter's note shows while its light does, and is
		// gone after it.
		for _, sc := range []Scene{SceneApollonian, ScenePenrose, SceneHopf, ScenePrimes} {
			mo = Motion{Seed: seed}
			for range 80 {
				mo.Step(sc, true)
			}
			mo.Send(sc, true)
			mo.Step(sc, true)
			mo.Frame(sc, cols, rows, an, nil)
			note := func() string {
				st := mo.state(sc)
				var ev string
				switch sc {
				case SceneApollonian:
					ev, _ = triviaApollonian(&mo, st)
				case ScenePenrose:
					ev, _ = triviaPenrose(&mo, st)
				case SceneHopf:
					ev, _ = triviaHopf(&mo, st)
				case ScenePrimes:
					ev, _ = triviaPrimes(&mo, st)
				}
				return ev
			}
			if note() == "" {
				t.Fatalf("%s %s: no note while Enter's light shows", name, sc)
			}
			for range 60 {
				mo.Step(sc, true)
			}
			mo.Frame(sc, cols, rows, an, nil)
			if ev := note(); ev != "" && ev != penroseSplitNote {
				t.Fatalf("%s %s: Enter's note %q lingers after it", name, sc, ev)
			}
		}

		// zeta: while the readout names the next zero, the note names the same one.
		mo = Motion{Seed: seed}
		for tick := 0; tick < 300; tick++ {
			if tick%60 == 10 {
				mo.Send(SceneZeta, true)
			}
			mo.Step(SceneZeta, true)
			r := mo.bio.zeta.readout(mo.state(SceneZeta), mo.Tick)
			ev, _ := triviaZeta(&mo, mo.state(SceneZeta))
			if t0, ok := strings.CutPrefix(r, "next zero · t = "); ok && !strings.Contains(ev, "t = "+t0) {
				t.Fatalf("%s: readout %q but note %q", name, r, ev)
			}
		}
	}
}
