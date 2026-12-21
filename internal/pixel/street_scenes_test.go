package pixel

import (
	"testing"
	"time"
)

// Each weather gets its own picture, which holds up at every size, on a clock that has run for
// days, and drawn twice.
func TestVendingEveryWeather(t *testing.T) {
	for _, size := range ambientSizes {
		cols, rows := size[0], size[1]
		an := proseAnchor(cols, 3, rows-4)
		seen := map[string]int{}
		for day := range streetWeathers {
			for _, clock := range []float64{0, 5e5} {
				mo := Motion{Day: day, Drift: clock, Pos: clock * 3}
				for i := range 20 {
					if i%2 == 0 {
						mo.Key(false)
					}
					mo.Step(SceneVending, true)
				}
				mo.Send(SceneVending, true)
				for range pixelEventTicks + 2 {
					a, _ := mo.Frame(SceneVending, cols, rows, an, nil)
					b, _ := mo.Frame(SceneVending, cols, rows, an, nil)
					if lit := litCells(a); lit < 60 {
						t.Fatalf("day %d %dx%d clock %g: only %d lit cells", day, cols, rows, clock, lit)
					}
					for i := range a {
						if a[i] != b[i] {
							t.Fatalf("day %d %dx%d: the same moment drew two frames", day, cols, rows)
						}
					}
					if clock == 0 && mo.Event == pixelEventTicks-1 {
						key := ""
						for _, c := range a {
							key += string(rune(c.Bits))
						}
						if other, dup := seen[key]; dup {
							t.Fatalf("days %d and %d look the same at %dx%d", other, day, cols, rows)
						}
						seen[key] = day
					}
					mo.Step(SceneVending, true)
				}
			}
		}
	}
}

// The trains take no notice of the day: it always snows there.
func TestTrainAlwaysInSnow(t *testing.T) {
	an := proseAnchor(184, 3, 40)
	for _, sc := range []Scene{SceneTrain, SceneSteam} {
		var first []Cell
		for day := range 3 {
			mo := Motion{Day: day, Drift: 4}
			cells, _ := mo.Frame(sc, 184, 44, an, nil)
			if day == 0 {
				first = cells
				continue
			}
			for i := range cells {
				if cells[i] != first[i] {
					t.Fatalf("%s: day %d changed the picture", sc, day)
				}
			}
		}
	}
}

// The train is a small part of the picture, low in it, however big the window is.
func TestTrainStaysSmallAndLow(t *testing.T) {
	for _, size := range [][2]int{{150, 60}, {240, 70}, {333, 90}, {500, 140}} {
		cols, rows := size[0], size[1]
		p := newPen(newDotCanvas(cols*2, rows*4), proseAnchor(cols, 3, rows-6))
		v := layTrain(p, proseAnchor(cols, 3, rows-6), ambientState{})
		band := float64(p.bot - p.top)
		roof, foot := v.at(0, 0, 3.92).y, v.at(0, 1, trainGround).y
		if tall := (foot - roof) / band; tall > 0.25 {
			t.Errorf("%dx%d: the train fills %.0f%% of the height", cols, rows, 100*tall)
		}
		if low := (foot - float64(p.top)) / band; low < 0.8 || low > 0.97 {
			t.Errorf("%dx%d: the train runs at %.0f%% of the way down", cols, rows, 100*low)
		}
	}
}

// Typing and Enter drive the train on, and the world beside it never jumps between ticks.
func TestTrainRunsSmoothly(t *testing.T) {
	c := newDotCanvas(368, 176)
	run := func(mo *Motion) float64 {
		return layTrain(newPen(c, proseAnchor(184, 3, 40)), proseAnchor(184, 3, 40), mo.state(SceneTrain)).run
	}
	var idle, typed Motion
	last := run(&typed)
	for i := range 200 {
		idle.Step(SceneTrain, true)
		if i%2 == 0 {
			typed.Key(false)
		}
		if i == 100 {
			typed.Send(SceneTrain, true)
		}
		typed.Step(SceneTrain, true)
		now := run(&typed)
		if d := now - last; d <= 0 || d > 2.2 {
			t.Fatalf("tick %d: the train moved %.2f m in 0.12 s", i, d)
		}
		last = now
	}
	if run(&typed) < run(&idle)*1.2 {
		t.Fatalf("typing should drive the train faster: %.1f m against %.1f m idle", run(&typed), run(&idle))
	}
}

// A frame has to fit easily between two of the 20 or so drawn a second.
func TestStreetScenesAreQuick(t *testing.T) {
	for _, sc := range []Scene{SceneVending, SceneTrain, SceneSteam} {
		best := time.Hour
		for day := range 8 {
			mo := Motion{Day: day, Drift: float64(day), Vel: 2}
			start := time.Now()
			mo.Frame(sc, 184, 44, proseAnchor(184, 3, 40), nil)
			best = min(best, time.Since(start))
		}
		t.Logf("%s: %v a frame", sc, best)
		if best > 25*time.Millisecond {
			t.Errorf("%s takes %v a frame", sc, best)
		}
	}
}
