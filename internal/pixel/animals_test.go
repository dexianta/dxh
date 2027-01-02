package pixel

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestSheepAreGathered: over several whistles, wide windows and narrow, the dog bunches the sheep,
// holds them and lets them go; nobody leaves the hillside, and they seldom stand in each other, or the
// dog in them.
func TestSheepAreGathered(t *testing.T) {
	over, pairs, late, whistles, trod, steps := 0, 0, 0, 0, 0, 0
	for seed := range uint32(12) {
		q := &sheepFold{}
		q.begin(seed)
		half := []float64{96, 82, 50}[seed%3]
		q.fit(half, half*1.18, foldNear)
		var before float64
		for k := range 4800 { // twentieths of a second
			if k%1200 == 400 {
				_, _, before = q.middle()
				q.send(seed)
				whistles++
			}
			was := q.held
			typing := 0.0
			if k%1200 < 300 {
				typing = 1
			}
			q.advance(.05, typing, seed)
			steps++
			if was == 0 && q.held > 0 {
				_, _, wide := q.middle()
				if wide >= 33 {
					late++
				}
				if wide > before+1 {
					t.Errorf("seed %d, step %d: gathered, they reach %.0f, and %.0f before", seed, k, wide, before)
				}
			}
			if k%1200 == 1000 && q.whistle > 0 {
				t.Fatalf("seed %d, step %d: 30 s after the whistle they're still held", seed, k)
			}
			if d := &q.dog; math.Abs(d.x) > q.reach+1e-9 || d.y < foldFar-5-1e-9 || d.y > q.near+5+1e-9 {
				t.Fatalf("seed %d, step %d: the dog is at (%.1f, %.1f)", seed, k, d.x, d.y)
			}
			for i := range q.flock {
				e := &q.flock[i]
				if math.Abs(e.px-q.dog.px) < 14 && math.Abs(e.py-q.dog.py) < 6 {
					trod++
				}
				if math.Abs(e.x) > q.half+1e-9 || e.y < foldFar-1e-9 || e.y > q.near+1e-9 || math.Abs(e.px-e.x) > 3 || math.Abs(e.py-e.y-hillAt(e.x)) > 4.5 {
					t.Fatalf("seed %d, step %d: sheep %d is at (%.1f, %.1f), drawn at (%.0f, %.0f)", seed, k, i, e.x, e.y, e.px, e.py)
				}
				for j := range i {
					if q.whistle == 0 {
						pairs++
						if o := &q.flock[j]; math.Abs(e.px-o.px) < 12 && math.Abs(e.py-o.py) < 6 {
							over++
						}
					}
				}
			}
		}
	}
	t.Logf("%d of %d whistles took over 11 s, %.2f%% of pairs over each other", late, whistles, 100*float64(over)/float64(pairs))
	if trod > steps/25 {
		t.Errorf("the dog is drawn over a sheep %.1f%% of the time", 100*float64(trod)/float64(steps))
	}
	if late > whistles/8 {
		t.Errorf("the dog gave up on %d of %d whistles", late, whistles)
	}
	if part := float64(over) / float64(pairs); part > .03 {
		t.Errorf("two sheep are drawn over each other %.1f%% of the time", 100*part)
	}
}

// TestSparrowsComeBack: after a clap they're all off at once, and all back soon, each on its own
// bit of wire, however short the wire is.
func TestSparrowsComeBack(t *testing.T) {
	for seed := range uint32(16) {
		q := &sparrowWire{}
		q.begin(seed)
		half := []float64{170, 109, 62, 36}[seed%4]
		q.fit(half, half-[]float64{92, 0}[seed/4%2], []float64{84, 40}[seed%2])
		n := len(q.birds)
		for k := range 3600 { // twentieths of a second
			if k%600 == 100 {
				q.send(seed)
			}
			typing := 0.0
			if k%600 > 400 {
				typing = 1
			}
			q.advance(.05, typing, seed)
			if k%600 == 116 && q.air() != n {
				t.Fatalf("seed %d, step %d: %d of %d are in the air .8 s after the clap", seed, k, q.air(), n)
			}
			if k%600 == 400 && (q.air() > 0 || q.clap > 0) {
				t.Fatalf("seed %d, step %d: %d of %d are still up 15 s after the clap", seed, k, q.air(), n)
			}
			for i := range q.birds {
				b := &q.birds[i]
				if math.Abs(b.x) > q.half || b.y > wireSag+20 || b.y < -q.aloft-40 {
					t.Fatalf("seed %d, step %d: bird %d is at (%.1f, %.1f), half %.0f", seed, k, i, b.x, b.y, q.half)
				}
				if b.px-8 < -q.half-4 {
					t.Fatalf("seed %d, step %d: bird %d is over the text, %.0f from the middle of %.0f", seed, k, i, b.px, q.half)
				}
				if half > 100 && b.doing == sparFlies && b.y < -44 && b.x+6 > q.right {
					t.Fatalf("seed %d, step %d: bird %d flies behind the note window, at (%.1f, %.1f)", seed, k, i, b.x, b.y)
				}
				for j := range i {
					if o := &q.birds[j]; b.doing < sparFlies && o.doing < sparFlies && math.Abs(b.x-o.x) < 15 {
						t.Fatalf("seed %d, step %d: birds %d and %d of %d sit %.1f apart", seed, k, i, j, n, math.Abs(b.x-o.x))
					}
				}
			}
		}
	}
}

// TestDucksEatTheOats: with a handful every minute, they stay on the water, clear each one, and the
// ducklings are back in line behind their mother afterwards.
func TestDucksEatTheOats(t *testing.T) {
	strays, looks := 0, 0
	for seed := range uint32(12) {
		q := &duckPond{}
		q.begin(seed)
		half := []float64{96, 86, 50}[seed%3]
		q.fit(half, half*1.18, pondNear)
		for k := range 4800 { // twentieths of a second
			if k%1200 == 100 {
				q.send(seed)
			}
			q.advance(.05, 0, seed)
			for i := range q.ducks {
				d := &q.ducks[i]
				if math.Abs(d.x) > q.half+1e-9 && d.kind != duckBaby || math.Abs(d.x) > q.half+12 || d.y < pondFar-6 || d.y > q.near+6 || math.IsNaN(d.x+d.y) || math.Abs(d.px-d.x) > 3 || math.Abs(d.py-d.y) > 4.5 {
					t.Fatalf("seed %d, step %d: duck %d is at (%.1f, %.1f), drawn at (%.0f, %.0f)", seed, k, i, d.x, d.y, d.px, d.py)
				}
				if d.kind == duckBaby && k%1200 > 900 {
					looks++
					x, y := q.behind(19 + 11*float64(d.row))
					if math.Hypot(d.x-x, d.y-y) > 16 {
						strays++
					}
				}
			}
			if k%1200 == 700 && len(q.oats) > 0 {
				t.Fatalf("seed %d, step %d: %d oats are left 30 s after the handful", seed, k, len(q.oats))
			}
		}
	}
	if strays > looks/20 {
		t.Errorf("a duckling is out of line %.1f%% of the time", 100*float64(strays)/float64(looks))
	}
}

// TestAnimalsDrawOnlyLooks: drawing them, in blocks or in dots, changes nothing.
func TestAnimalsDrawOnlyLooks(t *testing.T) {
	an := NewAnchor(230, 92, 124, 0, 184, 0, 184)
	for _, sc := range []Scene{SceneSheep, SceneSparrows, SceneDucks} {
		for name, draw := range map[string]func(mo *Motion) any{
			"dots": func(mo *Motion) any {
				cells, _ := mo.Frame(sc, 180, 46, an, nil)
				return slices.Clone(cells)
			},
			"blocks": func(mo *Motion) any {
				f := mo.FrameHD(sc, 180, 46, an, HDOptions{HalfBlock: true, Fine: true})
				return slices.Clone(f.Image.Pix)
			},
		} {
			mo := &Motion{Seed: 3}
			draw(mo) // it takes the window's size
			mo.Send(sc, true)
			for range 14 {
				mo.Advance(sc, true, 1)
			}
			fold, wire, ducks := mo.fold, mo.wire, mo.ducks
			fold.flock, wire.birds = slices.Clone(fold.flock), slices.Clone(wire.birds)
			ducks.ducks, ducks.oats, ducks.wake = slices.Clone(ducks.ducks), slices.Clone(ducks.oats), slices.Clone(ducks.wake)
			if !reflect.DeepEqual(draw(mo), draw(mo)) {
				t.Errorf("%s, %s: two drawings of one moment differ", sc, name)
			}
			if !reflect.DeepEqual(fold, mo.fold) || !reflect.DeepEqual(wire, mo.wire) || !reflect.DeepEqual(ducks, mo.ducks) {
				t.Errorf("%s, %s: drawing moved it on", sc, name)
			}
		}
	}
}

// TestAnimalsInAnyWindow: from hardly any room to a huge screen, in blocks and in dots, nothing breaks
// and nobody ends up nowhere.
func TestAnimalsInAnyWindow(t *testing.T) {
	for _, sc := range []Scene{SceneSheep, SceneSparrows, SceneDucks} {
		mo := &Motion{Seed: 5}
		for _, sz := range [][2]int{{180, 50}, {12, 4}, {40, 8}, {60, 100}, {500, 140}, {100, 30}, {297, 6}, {230, 60}} {
			an := CenteredAnchor(sz[0], sz[1])
			mo.Send(sc, true)
			for range 6 {
				mo.Frame(sc, sz[0], sz[1], an, nil)
				mo.FrameHD(sc, sz[0], sz[1], an, HDOptions{HalfBlock: true, Fine: true})
				mo.Advance(sc, true, 2)
			}
			for i := range mo.fold.flock {
				if e := &mo.fold.flock[i]; math.IsNaN(e.x+e.y) || math.Abs(e.x) > foldHalf {
					t.Fatalf("%v: sheep %d is at (%f, %f)", sz, i, e.x, e.y)
				}
			}
			for i := range mo.wire.birds {
				if b := &mo.wire.birds[i]; math.IsNaN(b.x+b.y) || math.Abs(b.x) > mo.wire.half {
					t.Fatalf("%v: sparrow %d is at (%f, %f)", sz, i, b.x, b.y)
				}
			}
			for i := range mo.ducks.ducks {
				if d := &mo.ducks.ducks[i]; math.IsNaN(d.x+d.y) || math.Abs(d.x) > pondHalf+12 {
					t.Fatalf("%v: duck %d is at (%f, %f)", sz, i, d.x, d.y)
				}
			}
		}
	}
}

// TestAnimalsKeepTheirPlacesWhenTheChatGrows: a taller input box changes the height, not who's there.
func TestAnimalsKeepTheirPlacesWhenTheChatGrows(t *testing.T) {
	fold, wire, ducks := &sheepFold{}, &sparrowWire{}, &duckPond{}
	fold.begin(5)
	wire.begin(5)
	ducks.begin(5)
	fold.fit(90, 100, 45)
	wire.fit(120, 120, 80)
	ducks.fit(90, 100, 40)
	x, at, to := fold.flock[2].x, wire.birds[1].x, ducks.ducks[3].x
	fold.fit(90, 100, 33)
	wire.fit(120, 120, 52)
	ducks.fit(90, 100, 31)
	if fold.flock[2].x != x || wire.birds[1].x != at || ducks.ducks[3].x != to {
		t.Error("someone moved sideways")
	}
}

// TestAnimalCaptions: what the corner says, and the notes, from rest to well after Enter.
func TestAnimalCaptions(t *testing.T) {
	for _, c := range []struct {
		scene             Scene
		rest, soon, after string
		note              string
	}{
		{SceneSheep, "grazing", "a whistle", "gathered once", sheepWhistleNote},
		{SceneSparrows, "9 on the wire", "clap!", "9 on the wire", sparrowsClapNote},
		{SceneDucks, "paddling about", "oats!", "fed once", ducksOatsNote},
	} {
		mo := &Motion{Seed: 3}
		if got := mo.Readout(c.scene, nil); got == "" {
			t.Errorf("%s: no caption before it starts", c.scene)
		}
		mo.Advance(c.scene, true, 2)
		if got := mo.Readout(c.scene, nil); got != c.rest {
			t.Errorf("%s at rest: %q, want %q", c.scene, got, c.rest)
		}
		mo.Send(c.scene, true)
		mo.Advance(c.scene, true, 3)
		if got := mo.Readout(c.scene, nil); got != c.soon {
			t.Errorf("%s just after Enter: %q, want %q", c.scene, got, c.soon)
		}
		if event, _ := mo.triviaNow(c.scene); event != c.note {
			t.Errorf("%s just after Enter: the note is %q", c.scene, event)
		}
		for range 280 {
			mo.Advance(c.scene, true, 1)
			if got := mo.Readout(c.scene, nil); got == "" || strings.HasPrefix(got, "0 ") {
				t.Fatalf("%s: caption %q", c.scene, got)
			}
		}
		if got := mo.Readout(c.scene, nil); got != c.after {
			t.Errorf("%s well after Enter: %q, want %q", c.scene, got, c.after)
		}
		if event, _ := mo.triviaNow(c.scene); event != "" {
			t.Errorf("%s well after Enter: the note is still %q", c.scene, event)
		}
	}
	for _, n := range slices.Concat(sheepNotes, sparrowsNotes, ducksNotes, []string{sheepWhistleNote, sheepEyeNote, sparrowsClapNote, ducksOatsNote}) {
		if len([]rune(n)) > 170 {
			t.Errorf("note too long (%d runes): %q", len([]rune(n)), n)
		}
	}
}

// TestTheyEatAfterAResize: whatever size the window is made while there's food about, the chickens
// and the ducks can get at all of it, and the chickens spread out again once they've room.
func TestTheyEatAfterAResize(t *testing.T) {
	sizes := [][2]float64{{96, 36}, {40, 25}, {70, 46}, {30, 15}, {24, 40}, {96, 15}, {8, 4}, {0, 0}, {96, 36}}
	crowds := 0
	for seed := range uint32(60) {
		var q henYard
		var p duckPond
		run := func(secs, typing float64) {
			for range int(secs * 20) {
				q.advance(.05, typing, seed)
				p.advance(.05, typing, seed)
			}
		}
		run(1, 0)
		for k, s := range sizes {
			q.send(seed)
			p.send(seed)
			run(2+float64(seed%4)/2, 1)
			q.fit(s[0], s[1])
			p.fit(s[0], 200, s[1])
			run(25, 0)
			if len(q.grain)+len(p.oats) > 0 {
				t.Fatalf("seed %d: made %v, %d grains and %d oats are left 25 s later", seed, sizes[:k+1], len(q.grain), len(p.oats))
			}
		}
		lo, hi := math.Inf(1), math.Inf(-1)
		for i := range q.birds {
			lo, hi = min(lo, q.birds[i].x), max(hi, q.birds[i].x)
		}
		if len(q.birds) != len(yardCoats) || !(hi-lo > 75) {
			crowds++
		}
	}
	if crowds > 6 {
		t.Errorf("back in a wide yard, the birds are still crowded together %d times in 60", crowds)
	}
}

// TestBirdsHaveAllTheirColours: a letter with no colour would leave a hole in the bird.
func TestBirdsHaveAllTheirColours(t *testing.T) {
	sparrows := []*flatSprite{&sparSide, &sparFront, &sparSleep, &sparPreen, &sparUp, &sparDown, &sparGlide}
	tips := []*flatSprite{&duckTip, &duckTipKick}
	for _, c := range []struct {
		name    string
		sprites []*flatSprite
		h       *hide
		dots    *dotHide
	}{
		{"sparrow", sparrows, &sparrowHide, &sparrowDots},
		{"drake", append([]*flatSprite{&drakeSwim, &drakeDab}, tips...), &drakeHide, &drakeDots},
		{"duck", append([]*flatSprite{&hennSwim, &hennDab}, tips...), &duckHide, &duckDots},
		{"duckling", []*flatSprite{&duckling, &ducklingDab}, &ducklingHide, &ducklingDots},
	} {
		for k, s := range c.sprites {
			if s.w%fineW != 0 || s.h%fineH != 0 {
				t.Errorf("%s %d is %d×%d, not whole cells", c.name, k, s.w, s.h)
			}
			for j := range s.h {
				if len(s.rows[j]) != s.w {
					t.Errorf("%s %d, row %d is %d wide, not %d", c.name, k, j, len(s.rows[j]), s.w)
				}
				for i := range s.w {
					if b := s.at(i, j); b != '.' && (c.h[b] == nil || b != 'e' && c.dots[b].n == 0) {
						t.Fatalf("%s %d has a %q at (%d, %d), which has no colour", c.name, k, b, i, j)
					}
				}
			}
		}
	}
}
