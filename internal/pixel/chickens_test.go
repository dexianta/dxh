package pixel

import (
	"math"
	"reflect"
	"slices"
	"testing"
)

// TestChickensEatTheCorn: for five minutes, with a handful every one, the birds stay in the yard,
// seldom stand in each other, and clear each handful soon, however small the yard is; and every so
// often he crows.
func TestChickensEatTheCorn(t *testing.T) {
	over, pairs, crows := 0, 0, 0
	for seed := range uint32(12) {
		q := &henYard{}
		q.begin(seed)
		size := [][2]float64{{yardHalf, yardNear}, {56, yardNear}, {66, 25}, {37, yardNear}, {45, 18}, {30, 15}}[seed%6]
		q.fit(size[0], size[1])
		for k := range 6000 { // twentieths of a second
			if k%1200 == 100 {
				q.send(seed)
			}
			q.advance(.05, 0, seed)
			for i := range q.birds {
				b := &q.birds[i]
				if math.Abs(b.x) > q.half+1e-9 || b.y < yardFar-1e-9 || b.y > q.near+1e-9 || math.Abs(b.px-b.x) > 3.7 || math.Abs(b.py-b.y) > 5.5 {
					t.Fatalf("seed %d, step %d: bird %d is at (%.1f, %.1f), drawn at (%.0f, %.0f)", seed, k, i, b.x, b.y, b.px, b.py)
				}
				for j := range i {
					pairs++
					if o := &q.birds[j]; math.Abs(b.px-o.px) < 10 && math.Abs(b.py-o.py) < 7 {
						over++
					}
				}
			}
			if q.crowing() {
				crows++
			}
			if k%1200 == 600 && len(q.grain) > 0 {
				t.Fatalf("seed %d, step %d: %d grains are left 25 s after the handful", seed, k, len(q.grain))
			}
		}
	}
	if part := float64(over) / float64(pairs); part > .03 {
		t.Fatalf("two birds are drawn over each other %.1f%% of the time", 100*part)
	}
	if crows < 600 {
		t.Fatalf("he crowed for only %d of 72000 steps", crows)
	}
}

// TestChickensDrawOnlyLooks: drawing the yard, in blocks or in dots, changes nothing in it.
func TestChickensDrawOnlyLooks(t *testing.T) {
	an := NewAnchor(230, 92, 124, 0, 184, 0, 184)
	for name, draw := range map[string]func(mo *Motion) any{
		"dots": func(mo *Motion) any {
			cells, _ := mo.Frame(SceneChickens, 180, 46, an, nil)
			return slices.Clone(cells)
		},
		"blocks": func(mo *Motion) any {
			f := mo.FrameHD(SceneChickens, 180, 46, an, HDOptions{HalfBlock: true, Fine: true})
			return slices.Clone(f.Image.Pix)
		},
	} {
		mo := &Motion{Seed: 3}
		draw(mo) // the yard takes the window's size
		mo.Send(SceneChickens, true)
		for range 14 {
			mo.Advance(SceneChickens, true, 1)
		}
		was := mo.yard
		was.birds, was.grain = slices.Clone(was.birds), slices.Clone(was.grain)
		if !reflect.DeepEqual(draw(mo), draw(mo)) {
			t.Errorf("%s: two drawings of one moment differ", name)
		}
		if !reflect.DeepEqual(was, mo.yard) {
			t.Errorf("%s: drawing moved the yard on", name)
		}
	}
}

// TestChickensCaption: what it says after a handful.
func TestChickensCaption(t *testing.T) {
	mo := &Motion{Seed: 3}
	mo.Send(SceneChickens, true)
	mo.Advance(SceneChickens, true, 3)
	if got := mo.Readout(SceneChickens, nil); got != "corn!" {
		t.Fatalf("with the corn in the air: %q", got)
	}
	event, _ := triviaChickens(mo, mo.state(SceneChickens))
	if event != chickensCornNote {
		t.Fatalf("the note with the corn in the air: %q", event)
	}
	for range 200 {
		mo.Advance(SceneChickens, true, 1)
	}
	mo.yard.birds[1].do(birdStands, 1) // (in case he's crowing)
	if got := mo.Readout(SceneChickens, nil); got != "fed once" {
		t.Fatalf("with the corn gone: %q", got)
	}
}

// TestChickensStayAsTheMessageBoxGrows: the yard getting shallower and deeper again, as it does when
// the message box grows or a menu opens, moves nobody out and loses no corn.
func TestChickensStayAsTheMessageBoxGrows(t *testing.T) {
	for _, half := range []float64{30, 49, 52, 69, 72, yardHalf} {
		q := &henYard{}
		q.begin(5)
		q.fit(half, yardNear)
		q.send(5)
		q.advance(1.2, 0, 5)
		birds, grain := slices.Clone(q.birds), len(q.grain)
		for near := yardNear; near >= 15; near -= 3 {
			q.fit(half, near)
		}
		q.fit(half, yardNear)
		if len(q.birds) != len(birds) || len(q.grain) != grain || grain == 0 {
			t.Fatalf("half %.0f: %d birds and %d grains, and %d and %d after", half, len(birds), grain, len(q.birds), len(q.grain))
		}
		for i := range birds {
			if b, o := &q.birds[i], &birds[i]; math.Abs(b.x-o.x) > 1e-6 || math.Abs(b.y-o.y) > 1e-6 {
				t.Fatalf("half %.0f: bird %d was at (%.1f, %.1f), and is at (%.1f, %.1f)", half, i, o.x, o.y, b.x, b.y)
			}
		}
	}
}
