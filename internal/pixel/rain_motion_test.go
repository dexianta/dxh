package pixel

import (
	"math"
	"testing"
)

// Typing changes the wind; a drop already falling turns where it is. It used to sit at its
// height times the current slant, so each keystroke shoved the whole sky sideways (drops near
// the ground jumped 5-6 cells in a frame while falling one).
func TestRainTurnsWithTheWindInsteadOfJumping(t *testing.T) {
	const w, top, span = 666.0, 8.0, 360.0 // a 333×90 terminal
	var mo Motion
	mo.Seed = 7
	for range 50 {
		mo.Step(SceneRain, true)
	}
	type drop struct{ x, y float64 }
	at := func() []drop {
		st := mo.state(SceneRain)
		out := make([]drop, 920)
		for i := range out {
			x, y, _, _ := rainDrop(i, st, w, top, span)
			out[i] = drop{x, y}
		}
		return out
	}
	prev := at()
	worst := 0.0
	for f := range 100 {
		if f < 40 && f%3 == 0 { // a key every 150ms for two seconds, then coasting
			mo.Key(false)
		}
		mo.Advance(SceneRain, true, 50.0/120) // one 20 fps frame
		cur := at()
		for i := range cur {
			dy := cur[i].y - prev[i].y
			if dy < 0 { // came round to the top again
				continue
			}
			dx := math.Abs(cur[i].x - prev[i].x)
			dx = math.Min(dx, w-dx)
			// The steepest slant is 0.52, ×1.12 for the most slanted drops.
			if over := dx - 0.6*dy; over > worst {
				worst = over
			}
		}
		prev = cur
	}
	if worst > 0.05 {
		t.Fatalf("a drop moved %.2f dots further sideways in one frame than its slant allows", worst)
	}
}

// Typing swells the rain and easing off settles it, a few drops at a time. The rain used to
// follow the throttle exactly, so each keystroke switched on up to a fifth of the sky's drops
// at once and each tick of coasting switched a tenth of them off: the rain pulsed.
func TestRainSwellsInsteadOfFlickering(t *testing.T) {
	const w, top, span = 666.0, 8.0, 360.0 // a 333×90 terminal
	var mo Motion
	mo.Seed = 7
	for range 50 {
		mo.Step(SceneRain, true)
	}
	type drop struct{ inSky, shows bool }
	showing := func() ([]drop, int) {
		st := mo.state(SceneRain)
		out := make([]drop, 920)
		n := 0
		for i := range out {
			x, y, _, _ := rainDrop(i, st, w, top, span)
			out[i] = drop{y > top && y < top+span-18, rainShows(i, st, x, y)}
			if out[i].inSky && out[i].shows {
				n++
			}
		}
		return out, n
	}
	prev, first := showing()
	worst, most := 0.0, first
	for f := range 120 {
		if f < 40 && f%3 == 0 {
			mo.Key(false)
		}
		mo.Advance(SceneRain, true, 50.0/120)
		cur, n := showing()
		changed := 0
		for i := range cur {
			// Drops coming over the top or landing don't count: those enter and leave anyway.
			if cur[i].inSky && prev[i].inSky && cur[i].shows != prev[i].shows {
				changed++
			}
		}
		worst = math.Max(worst, float64(changed)/float64(len(cur)))
		most = max(most, n)
		prev = cur
	}
	if most < 3*first {
		t.Fatalf("typing should still bring a downpour: at most %d drops, from %d at rest", most, first)
	}
	if worst > 0.05 {
		t.Fatalf("%.0f%% of the sky's drops came or went in one frame", worst*100)
	}
}
