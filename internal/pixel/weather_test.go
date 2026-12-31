package pixel

import (
	"math"
	"testing"
)

var weatherRoom = weatherView{w: 666, top: 8, horizon: 300, floor: 346} // a 333×90 terminal

// typeInWeather shows scene for a while, types for two seconds, a key every 150ms, then
// coasts, calling each frame (20 a second) with the state.
func typeInWeather(scene Scene, seed uint32, enter bool, each func(st ambientState)) {
	mo := Motion{Seed: seed}
	for range 50 {
		mo.Step(scene, true)
	}
	each(mo.state(scene))
	for f := range 120 {
		if f < 40 && f%3 == 0 {
			mo.Key(false)
			each(mo.state(scene)) // the window may draw before the clock moves on
		}
		if enter && f == 44 {
			mo.Send(scene, true)
			each(mo.state(scene))
		}
		mo.Advance(scene, true, 50.0/120)
		each(mo.state(scene))
	}
}

// Typing changes the wind; a drop already falling turns where it is. It used to sit at its
// height times the current slant, so each keystroke shoved the whole sky sideways (drops near
// the ground jumped 5-6 cells in a frame while falling one). And a splash stays where it is.
func TestRainTurnsWithTheWindInsteadOfJumping(t *testing.T) {
	var prev []raindrop
	worst, slid := 0.0, 0.0
	typeInWeather(SceneRain, 7, false, func(st ambientState) {
		cur := make([]raindrop, 1500)
		for i := range cur {
			cur[i] = rainDrop(i, st, weatherRoom)
		}
		for i := range prev {
			a, b := prev[i], cur[i]
			if b.y < a.y { // came round to the top again
				continue
			}
			apart := func(x0, x1 float64) float64 {
				dx := math.Abs(x1 - x0)
				return math.Min(dx, weatherRoom.w-dx)
			}
			// No further than its own slant allows, at its steeper.
			worst = math.Max(worst, apart(a.x, b.x)-float64(math.Max(a.lean, b.lean)*(b.y-a.y)))
			if a.y > a.land {
				slid = math.Max(slid, apart(a.x-float64((a.y-a.land)*a.lean), b.x-float64((b.y-b.land)*b.lean)))
			}
		}
		prev = cur
	})
	if worst > 0.25 {
		t.Errorf("a drop moved %.2f dots further sideways in one frame than its slant allows", worst)
	}
	if slid > 1 {
		t.Errorf("a splash slid %.2f dots in one frame", slid)
	}
}

// Typing swells the rain and easing off settles it, a few drops at a time. The rain used to
// follow the throttle exactly, so each keystroke switched on up to a fifth of the sky's drops
// at once and each tick of coasting switched a tenth of them off: the rain pulsed.
func TestRainSwellsInsteadOfFlickering(t *testing.T) {
	type drop struct{ inSky, shows bool }
	var prev []drop
	first, most, worst := 0, 0, 0.0
	typeInWeather(SceneRain, 7, false, func(st ambientState) {
		cur := make([]drop, 1500)
		n, changed := 0, 0
		for i := range cur {
			d := rainDrop(i, st, weatherRoom)
			cur[i] = drop{d.y > weatherRoom.top && d.y < math.Min(d.land, weatherRoom.floor), rainShows(d, st, weatherRoom.w)}
			if cur[i].inSky && cur[i].shows {
				n++
			}
			// Drops coming over the top or landing don't count: those enter and leave anyway.
			if prev != nil && cur[i].inSky && prev[i].inSky && cur[i].shows != prev[i].shows {
				changed++
			}
		}
		if prev == nil {
			first = n
		}
		most, worst = max(most, n), math.Max(worst, float64(changed)/float64(len(cur)))
		prev = cur
	})
	if most < 3*first {
		t.Errorf("typing should still bring a downpour: at most %d drops, from %d at rest", most, first)
	}
	if worst > 0.05 {
		t.Errorf("%.0f%% of the sky's drops came or went in one frame", worst*100)
	}
}

// The first key or Enter after a rest builds up the weather, too: it doesn't flash heavy for
// the one frame drawn before the clock moves on.
func TestWeatherBuildsUpFromRest(t *testing.T) {
	for _, scene := range []Scene{SceneRain, SceneSnow} {
		for _, enter := range []bool{false, true} {
			mo := Motion{Seed: 7}
			for range 50 {
				mo.Step(scene, true)
			}
			prev := mo.state(scene).easedVel()
			if enter {
				mo.Send(scene, true)
			} else {
				mo.Key(false)
			}
			for f := range 6 {
				if now := mo.state(scene).easedVel(); now < prev-.02 || now > prev+.35 {
					t.Errorf("%s, enter %v, frame %d: the weather went from %.2f to %.2f", scene, enter, f, prev, now)
				} else {
					prev = now
				}
				mo.Advance(scene, true, 50.0/120)
			}
		}
	}
}

// Rain is as real rain is: big drops fall faster and slant less, near ones go by faster and
// land lower down the window, and heavy rain has the big ones in it.
func TestRainFallsLikeRain(t *testing.T) {
	st := ambientState{drift: 30, wind: 40}
	var light, heavy []float64
	mean := func(v []float64) float64 {
		sum := 0.0
		for _, x := range v {
			sum += x
		}
		return sum / float64(len(v))
	}
	ds := make([]raindrop, 1500)
	for i := range ds {
		ds[i] = rainDrop(i, st, weatherRoom)
		if ds[i].rank < .13 {
			light = append(light, ds[i].size)
		}
		heavy = append(heavy, ds[i].size)
	}
	for i := range ds[1:] {
		a, b := ds[i], ds[i+1]
		if a.size > b.size {
			a, b = b, a
		}
		if a.speed/a.near > b.speed/b.near+1e-9 || a.lean < b.lean-1e-9 {
			t.Fatalf("a drop of size %.2f falls %.2f and slants %.2f, a bigger one (%.2f) %.2f and %.2f", a.size, a.speed/a.near, a.lean, b.size, b.speed/b.near, b.lean)
		}
		if (a.near < b.near) != (a.land < b.land) {
			t.Fatalf("drops %.2f and %.2f near land at %.1f and %.1f", a.near, b.near, a.land, b.land)
		}
	}
	if l, h := mean(light), mean(heavy); h < 1.5*l {
		t.Errorf("drops average %.2f in a downpour, %.2f in a drizzle: they should be bigger", h, l)
	}
}

// Flakes only ever drift: whatever the wind and the gust do, none jumps, and none is flung
// back the way it came once the gust has gone by.
func TestSnowDriftsInsteadOfJumping(t *testing.T) {
	an := spaceAnchor{cx: 480, cy: 170, r: 150, top: 8, bottom: 347, chatTop: 8, chatBottom: 347}
	for _, seed := range []uint32{0, 7, 0xC0FFEE} {
		var prev []snowflake
		var pst ambientState
		jump, back := 0.0, 0.0
		typeInWeather(SceneSnow, seed, true, func(st ambientState) {
			a := snowAirFor(weatherRoom, an, st)
			cur := make([]snowflake, 1100)
			for i := range cur {
				cur[i] = a.flake(i)
			}
			was, _ := snowBlown(pst)
			now, _ := snowBlown(st)
			for i := range prev {
				if cur[i].turn != prev[i].turn {
					continue
				}
				dx := cur[i].x - prev[i].x
				dx -= weatherRoom.w * math.Round(dx/weatherRoom.w)
				// Beyond what the wind itself carries it.
				jump = math.Max(jump, math.Hypot(dx-float64((now-was)*cur[i].near), cur[i].y-prev[i].y)/math.Max(.6, cur[i].near))
				if st.event > 0 {
					back = math.Max(back, -dx*snowWind(st)/math.Max(.6, cur[i].near))
				}
			}
			prev, pst = cur, st
		})
		if jump > 9 {
			t.Errorf("seed %#x: a flake jumped %.1f dots in one frame", seed, jump)
		}
		if back > 4 {
			t.Errorf("seed %#x: the gust threw a flake back %.1f dots in one frame", seed, back)
		}
		t.Logf("seed %#x: at most %.1f dots a frame beside the wind, %.1f back in the gust", seed, jump, back)
	}
}
