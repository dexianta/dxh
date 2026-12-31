package pixel

import (
	"math"
	"reflect"
	"slices"
	"testing"
)

// TestChickensEatTheCorn: over ten minutes, with a handful every one, the birds stay in the yard,
// don't stand in each other, and clear each handful soon; and every so often he crows.
func TestChickensEatTheCorn(t *testing.T) {
	q := &henYard{}
	near, pairs, crows := 0, 0, 0
	for k := range 12000 { // twentieths of a second
		if k%1200 == 600 {
			q.send(7)
		}
		q.advance(.05, 0, 7)
		for i := range q.birds {
			b := &q.birds[i]
			if math.Abs(b.x) > q.half+1e-9 || b.y < yardFar-1e-9 || b.y > q.near+1e-9 || math.Abs(b.px-b.x) > 3.7 || math.Abs(b.py-b.y) > 5.5 {
				t.Fatalf("step %d: bird %d is at (%.1f, %.1f), drawn at (%.0f, %.0f)", k, i, b.x, b.y, b.px, b.py)
			}
			for j := range i {
				pairs++
				if apart(b.x-q.birds[j].x, b.y-q.birds[j].y) < 12 {
					near++
				}
			}
		}
		if q.crowing() {
			crows++
		}
		if k%1200 == 840 && len(q.grain) > 0 {
			t.Fatalf("step %d: %d grains are left 12 s after the handful", k, len(q.grain))
		}
	}
	if part := float64(near) / float64(pairs); part > .02 {
		t.Fatalf("two birds are in the same place %.1f%% of the time", 100*part)
	}
	if crows < 100 {
		t.Fatalf("he crowed for only %d of 12000 steps", crows)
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
