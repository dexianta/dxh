package pixel

import (
	"math"
	"strings"
	"testing"
)

// The ambient scenes (neon, aurora, rain, snow, currents, fireflies) vary in small details
// from one showing and one Enter to the next (variety.go). These hold their invariants at every
// variety seed, at the sizes the replay and the TUI use.

var ambientScenes = []Scene{SceneNeon, SceneAurora, SceneRain, SceneShore, ScenePond, SceneEmbers, SceneIcefish, SceneSnow, SceneCurrents, SceneFireflies, SceneRocket}

var ambientSizes = [][2]int{{184, 44}, {120, 40}, {72, 30}, {180, 56}}

// Every showing opens with plenty to see, and still draws after days of typing.
func TestAmbientOpensAndSurvivesAtEverySeed(t *testing.T) {
	Warm()
	for _, sc := range ambientScenes {
		for _, seed := range varietySeeds {
			mo := Motion{Seed: seed}
			cells, _ := mo.Frame(sc, 180, 56, CenteredAnchor(180, 56), nil)
			if lit := litCells(cells); lit < 200 {
				t.Errorf("%s seed %#x: only %d lit cells on a fresh clock", sc, seed, lit)
			}
			mo = Motion{Seed: seed, Pos: 2e6, Drift: 5e5, Vel: 1}
			cells, _ = mo.Frame(sc, 180, 56, CenteredAnchor(180, 56), nil)
			if lit := litCells(cells); lit < 40 {
				t.Errorf("%s seed %#x: only %d lit cells on a long-running clock", sc, seed, lit)
			}
			if got := mo.Readout(sc, nil); got == "" || strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
				t.Errorf("%s seed %#x: readout %q on a long-running clock", sc, seed, got)
			}
		}
	}
}

// Enter shows (the frame differs from the same moment without it), what it lights stays inside
// the chat band beside the prose, and a frame drawn twice is the same frame.
func TestAmbientEnterStaysInPictureAtEverySeed(t *testing.T) {
	Warm()
	for _, sc := range ambientScenes {
		for _, seed := range varietySeeds {
			for _, size := range ambientSizes {
				cols, rows := size[0], size[1]
				top, bottom := 3, rows-4
				an := proseAnchor(cols, top, bottom)
				for k := range 3 { // a few Enters, each its own
					var calm, mo Motion
					mo.Seed, calm.Seed = seed, seed
					for i := range 30 + 25*k {
						if i%3 == 0 {
							mo.Key(false)
							calm.Key(false)
						}
						mo.Step(sc, true)
						calm.Step(sc, true)
					}
					mo.Send(sc, true)
					calm.Vel = mo.Vel // Send lifts the throttle; compare like with like
					differs := false
					for age := 0; age < pixelEventTicks; age++ {
						mo.Step(sc, true)
						calm.Step(sc, true)
						cells, _ := mo.Frame(sc, cols, rows, an, nil)
						again, _ := mo.Frame(sc, cols, rows, an, nil)
						still, _ := calm.Frame(sc, cols, rows, an, nil)
						for i, c := range cells {
							if c != again[i] {
								t.Fatalf("%s seed %#x %dx%d: a frame drawn twice differs", sc, seed, cols, rows)
							}
							if c == still[i] {
								continue
							}
							differs = true
							// (The classic neon flare's rays can reach above the band and the
							// classic bolt a dot or two below it: seed 0 keeps them as they were.
							// A dot just under the band is rounding, as in every scene.)
							added := c.Bits &^ still[i].Bits
							if row := i / cols; row == bottom+1 {
								added &^= 0x09 // the cell's top row of dots
							}
							if row := i / cols; seed != 0 && added != 0 && (row < top || row > bottom) {
								t.Fatalf("%s seed %#x %dx%d Enter %d: Enter lit a cell outside the chat band (row %d)", sc, seed, cols, rows, k, row)
							}
						}
					}
					if !differs {
						t.Errorf("%s seed %#x %dx%d Enter %d: Enter changed nothing", sc, seed, cols, rows, k)
					}
				}
			}
		}
	}
}

// A varied showing keeps the classic's pace: about as many cells change from one tick to the
// next, idle and flat out.
func TestAmbientPaceAtEverySeed(t *testing.T) {
	Warm()
	const cols, rows = 120, 40
	an := CenteredAnchor(cols, rows)
	pace := func(sc Scene, seed uint32, typing bool) float64 {
		mo := Motion{Seed: seed}
		var prev []Cell
		changed := 0
		for i := range 80 {
			if typing {
				mo.Key(false)
			}
			mo.Step(sc, true)
			cells, _ := mo.Frame(sc, cols, rows, an, nil)
			if i >= 20 {
				for j, c := range cells {
					if c.Bits != prev[j].Bits {
						changed++
					}
				}
			}
			prev = cells
		}
		return float64(changed) / 60
	}
	for _, sc := range ambientScenes {
		for _, typing := range []bool{false, true} {
			classic := pace(sc, 0, typing)
			for _, seed := range varietySeeds[1:] {
				p := pace(sc, seed, typing)
				if r := p / math.Max(classic, 1); r < 0.6 || r > 1.6 {
					t.Errorf("%s seed %#x typing=%v: %.0f cells change a tick, the classic %.0f", sc, seed, typing, p, classic)
				}
			}
		}
	}
}

// Each Enter varies: at a varied seed, the same moment drawn for Enters fired at different
// points of the chat (eventPos) comes out differently; at seed 0 only the bolt did.
func TestAmbientEntersVary(t *testing.T) {
	draws := map[Scene]func(*dotCanvas, spaceAnchor, ambientState){
		SceneNeon: drawNeonField, SceneAurora: drawAuroraField, SceneRain: drawRainField,
		SceneSnow: drawSnowField, SceneCurrents: drawCurrentsField, SceneFireflies: drawFirefliesField,
		SceneShore: drawShoreField, ScenePond: drawPondField, SceneEmbers: drawEmbersField, SceneRocket: drawRocketField,
		SceneIcefish: drawIcefishField,
	}
	an := spaceAnchor{cx: 150, cy: 76, r: 84, top: 8, bottom: 144, chatTop: 8, chatBottom: 144}
	for sc, draw := range draws {
		for _, seed := range []uint32{0, replaySeed, 0xC0FFEE} {
			seen := map[string]bool{}
			for k := range 6 {
				c := newDotCanvas(240, 144)
				draw(c, an, ambientState{pos: 500, drift: 30, vel: 1, event: 13, eventPos: 100 + 61*float64(k), seed: seed})
				seen[string(c.ink)] = true
			}
			switch {
			case seed == 0 && sc != SceneRain && sc != SceneShore && sc != ScenePond && sc != SceneEmbers && len(seen) != 1: // their Enter strikes its own spot
				t.Errorf("%s: the classic Enter should be the same wherever it fires, got %d", sc, len(seen))
			case seed != 0 && len(seen) < 3:
				t.Errorf("%s seed %#x: 6 Enters drew only %d different flourishes", sc, seed, len(seen))
			}
		}
	}
}

// What a varied Enter changes lands beside the prose (an.cx ± an.r) as much as the classic's
// does, wherever it puts the gust, the whirlpool, the substorm or the flash's ripple: not
// under the chat text. (Some flourishes, like the sky's flash, change cells everywhere; and a
// showing's layout may put more or less of the scene there, so it's measured against that.)
func TestAmbientEnterLandsBesideTheProse(t *testing.T) {
	Warm()
	for _, sc := range ambientScenes {
		for _, size := range [][2]int{{184, 44}, {180, 56}} {
			cols, rows := size[0], size[1]
			an := proseAnchor(cols, 3, rows-4)
			lo, hi := int((an.cx-an.r)/2), int((an.cx+an.r)/2)
			beside := func(seed uint32) float64 {
				in, all, litIn, lit := 0, 0, 0, 0
				for k := range 6 {
					var calm, mo Motion
					mo.Seed, calm.Seed = seed, seed
					for i := range 30 + 23*k {
						if i%3 == 0 {
							mo.Key(false)
							calm.Key(false)
						}
						mo.Step(sc, true)
						calm.Step(sc, true)
					}
					mo.Send(sc, true)
					calm.Vel = mo.Vel
					for range 9 {
						mo.Step(sc, true)
						calm.Step(sc, true)
						cells, _ := mo.Frame(sc, cols, rows, an, nil)
						still, _ := calm.Frame(sc, cols, rows, an, nil)
						for i, c := range cells {
							col := i % cols
							if still[i].Bits != 0 {
								lit++
								if col >= lo && col <= hi {
									litIn++
								}
							}
							if c != still[i] {
								all++
								if col >= lo && col <= hi {
									in++
								}
							}
						}
					}
				}
				return float64(in) / math.Max(1, float64(all)) / math.Max(0.01, float64(litIn)/math.Max(1, float64(lit)))
			}
			classic := beside(0)
			for _, seed := range varietySeeds[1:] {
				if got := beside(seed); got < 0.85*classic-0.05 {
					t.Errorf("%s seed %#x %dx%d: Enter's change leans beside the prose %.2fx, the classic %.2fx", sc, seed, cols, rows, got, classic)
				}
			}
		}
	}
}

// The sun's flare, the lightning, the substorm and the sync flash only add light, wherever and
// however each Enter throws them (the gust and the whirlpool move what's there instead).
func TestAmbientEnterOnlyAddsLight(t *testing.T) {
	draws := map[Scene]func(*dotCanvas, spaceAnchor, ambientState){
		SceneNeon: drawNeonField, SceneRain: drawRainField, SceneShore: drawShoreField, ScenePond: drawPondField, SceneEmbers: drawEmbersField, SceneAurora: drawAuroraField, SceneFireflies: drawFirefliesField,
		SceneIcefish: drawIcefishField,
	}
	an := spaceAnchor{cx: 150, cy: 76, r: 84, top: 8, bottom: 144, chatTop: 8, chatBottom: 144}
	for sc, draw := range draws {
		for _, seed := range varietySeeds {
			for k := range 4 {
				pos := 300 + 137*float64(k)
				for ev := 1; ev <= pixelEventTicks; ev++ {
					calm, lit := newDotCanvas(240, 144), newDotCanvas(240, 144)
					draw(calm, an, ambientState{pos: pos, drift: 30, vel: 1.5, seed: seed})
					draw(lit, an, ambientState{pos: pos, drift: 30, vel: 1.5, event: ev, eventPos: pos, seed: seed})
					for i, ink := range calm.ink {
						if ink != inkNone && lit.ink[i] == inkNone {
							t.Fatalf("%s seed %#x Enter %d tick %d: Enter blanked a dot", sc, seed, k, ev)
						}
					}
				}
			}
		}
	}
}

// The notes keep their windows at every seed: the substorm's pink edge shows somewhere in the
// sky whenever its note does, however small the stretch of sky an Enter's substorm takes, and a
// varied sync flash still lights every firefly while the sync note shows.
func TestAmbientEnterNotesStillMatchTheirFlourish(t *testing.T) {
	for _, seed := range varietySeeds {
		for _, size := range ambientSizes {
			cols, rows := size[0], size[1]
			an := proseAnchor(cols, 3, rows-4)
			for k := range 6 {
				pos := 200 + 91*float64(k)
				for ev := 1; ev <= pixelEventTicks; ev++ {
					st := ambientState{pos: pos, drift: 30, vel: 1.5, event: ev, eventPos: pos, seed: seed}
					var mo Motion
					note, _ := triviaAurora(&mo, st)
					c := newDotCanvas(cols*2, rows*4)
					drawAuroraField(c, an, st)
					pink := 0 // in the picture's span beside the prose
					for i, m := range c.mat {
						if x := float64(i % c.w); m == matAuroraPink && x >= an.cx-an.r && x <= an.cx+an.r {
							pink++
						}
					}
					if (note == auroraSubstormNote) != (pink > 0) {
						t.Fatalf("seed %#x %dx%d Enter %d tick %d: substorm note %v but %d pink dots", seed, cols, rows, k, ev, note == auroraSubstormNote, pink)
					}
				}
			}
		}
		st := ambientState{seed: seed}
		for k := range 40 {
			st.eventPos = 100 + 37*float64(k)
			wave := fireflyWaveFor(st, spaceAnchor{cx: 150, cy: 80, r: 84}, 300, 10, 150)
			for ev := 1; ev <= pixelEventTicks; ev++ {
				st.event = ev
				sync := ambientSwell(st)
				for i := range 50 {
					x, y := hash01(i, 1)*300, 10+hash01(i, 2)*140
					got := wave.flash(x, y, sync, st.eventPhase())
					if sync >= 0.15 && got < 0.15 || sync < 0.15 && got != sync {
						t.Fatalf("seed %#x Enter %d tick %d: sync %.2f flashes a firefly at %.2f", seed, k, ev, sync, got)
					}
				}
			}
		}
	}
}

// The typing notes line up with the readout at every seed: the downpour note with "downpour",
// the blizzard note with "blizzard", the storm note with kp 5 and up.
func TestAmbientTypingNotesMatchTheReadoutAtEverySeed(t *testing.T) {
	cases := []struct {
		scene Scene
		note  string
		shows func(readout string) bool
	}{
		{SceneRain, rainDownpourNote, func(r string) bool { return r == "downpour" }},
		{SceneSnow, snowBlizzardNote, func(r string) bool { return strings.HasPrefix(r, "blizzard") }},
		{SceneAurora, auroraStormNote, func(r string) bool { return r >= "kp 5" }},
	}
	for _, seed := range varietySeeds {
		for _, c := range cases {
			for v := 0.0; v <= MaxVel; v += 0.02 {
				mo := Motion{Seed: seed, Pos: 400, Drift: 60, Vel: v}
				if got, want := mo.Trivia(c.scene) == c.note, c.shows(mo.Readout(c.scene, nil)); got != want {
					t.Errorf("%s seed %#x vel %.2f: note %v but readout %q", c.scene, seed, v, got, mo.Readout(c.scene, nil))
				}
			}
		}
	}
}
