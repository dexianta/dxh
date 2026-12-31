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

// The mountains go by as far-off things do from a train: each comes in on the right and falls
// back towards where the line runs out, shrinking into the haze, never jumping or sliding the
// other way, and there's always one in view.
func TestMountainsGoBackIntoTheDistance(t *testing.T) {
	const cols, rows = 333, 90
	an := proseAnchor(cols, 3, rows-6)
	at := func(run float64) (country, *dotCanvas) {
		c := newDotCanvas(cols*2, rows*4)
		st := ambientState{drift: run / trainCruise / trainSecs}
		return layCountry(layTrain(newPen(c, an), an, st), an, st), c
	}
	type seen struct{ x, h, clear float64 }
	was := map[int]seen{}
	shapes := map[int]bool{}
	for run := 0.0; run < 6*mountainApart; run += 2 {
		v, _ := at(run)
		ms := v.sightings()
		if len(ms) == 0 {
			t.Fatalf("no mountain in view %.0f m on", run)
		}
		now := map[int]seen{}
		for _, m := range ms {
			now[m.i] = seen{m.x, m.h, m.clear}
			shapes[wrapMod(v.st.pick(trainSalt+101, 0, len(mountains))+m.i, len(mountains))] = true
			if p, ok := was[m.i]; ok {
				if m.x > p.x+0.01 || m.h > p.h+0.01 || m.clear > p.clear+1e-9 {
					t.Fatalf("%.0f m on, mountain %d came nearer: %+v after %+v", run, m.i, now[m.i], p)
				}
				if m.x < float64(v.hi) && (p.x-m.x > 4 || p.h-m.h > 2) { // once its middle is in view
					t.Fatalf("%.0f m on, mountain %d jumped: %+v after %+v", run, m.i, now[m.i], p)
				}
			}
		}
		was = now
	}
	if len(shapes) < 4 {
		t.Errorf("only %d different mountains went by", len(shapes))
	}
	// Drawn, a mountain neither blinks out nor swells from one tick to the next at rest.
	dots := func(run float64) (n int) {
		v, c := at(run)
		v.mountains()
		for _, k := range c.ink {
			if k != 0 {
				n++
			}
		}
		return n
	}
	for run := 0.0; run < 2*mountainApart; run += 7 {
		a, b := dots(run), dots(run+0.4)
		if a < 500 || max(a-b, b-a) > a/25 {
			t.Errorf("%.0f m on: the mountains went from %d dots to %d in a tick", run, a, b)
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

// The mixed 2×3 vending machine stays small and cute even on ultrawide screens, and renders
// all three daily weathers plus the Enter sale cleanly.
func TestFlatVendingCompactAndDistinctWeathers(t *testing.T) {
	const cols, rows = 327, 95
	an := NewAnchor(float64(cols+105), float64(rows)*2, float64(cols-107)*.95, 8, float64(rows-6)*4, 8, float64(rows-6)*4).WithCards(92)
	opt := HDOptions{HalfBlock: true, Fine: true, CropTop: 2, CropBottom: rows - 7}
	for _, day := range []int{0, 1, 2} {
		mo := Motion{Seed: 3, Day: day}
		for range 20 {
			mo.Step(SceneVending, true)
		}
		f := mo.FrameHD(SceneVending, cols, rows, an, opt)
		if f.Empty() {
			t.Fatalf("day %d: empty frame", day)
		}
		minC, maxC, minR, maxR := cols, -1, rows, -1
		for r := 0; r < f.BoxRows; r++ {
			for c := 0; c < f.BoxCols; c++ {
				hasSolid := false
				for ay := 0; ay < f.CellArtH && !hasSolid; ay++ {
					for ax := 0; ax < f.CellArtW; ax++ {
						if f.Image.Pix[(r*f.CellArtH+ay)*f.Image.Stride+(c*f.CellArtW+ax)*4+3] > 0 {
							hasSolid = true
							break
						}
					}
				}
				if hasSolid {
					minC, maxC = min(minC, f.MinCol+c), max(maxC, f.MinCol+c)
					minR, maxR = min(minR, f.MinRow+r), max(maxR, f.MinRow+r)
				}
			}
		}
		solidW, solidH := maxC-minC+1, maxR-minR+1
		// Rain/snow solid footprint is just the mini machine + tiny bin (<= 26 cols × 16 rows);
		// cherry blossom adds the petite sapling beside it (<= 34 cols × 22 rows).
		maxW, maxH := 26, 16
		if day == int(weatherBlossom) {
			maxW, maxH = 34, 22
		}
		if solidW > maxW || solidH > maxH {
			t.Errorf("day %d: vending solid footprint %dx%d exceeds compact cap %dx%d", day, solidW, solidH, maxW, maxH)
		}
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
