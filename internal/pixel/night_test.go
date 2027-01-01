package pixel

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestClawPlaysEnd: every play ends, Enter during one only brings the next, most lose and some win,
// and the machine never runs out of toys.
func TestClawPlaysEnd(t *testing.T) {
	plays, won, slipped := 0, 0, 0
	for seed := range uint32(40) {
		g := &clawGame{}
		for range 30 {
			before := g.plays
			g.send(seed, 7)
			if !g.on || g.plays != before+1 || g.t != 0 {
				t.Fatalf("seed %d: Enter didn't start a play: %+v", seed, g)
			}
			g.advance(1, seed, 7)
			was := g.play
			g.send(seed, 7)
			if g.plays != before+1 || g.play != was || g.t != 1 {
				t.Fatalf("seed %d: Enter during a play started it over", seed)
			}
			g.again = false
			if g.front[was.slot] == 0 {
				t.Fatalf("seed %d: it went for a toy that isn't there", seed)
			}
			for k := 0; g.on; k++ {
				if k > 400 {
					t.Fatalf("seed %d: still playing after 20 s", seed)
				}
				n := g.now()
				if n.x < clawHome || n.x > 24 || n.y < clawUp || n.y > clawGrab || n.toyUp < 0 || n.toyUp > clawGrab-clawUp {
					t.Fatalf("seed %d, %.2f s in: %+v", seed, g.t, n)
				}
				g.advance(.05, seed, 7)
			}
			plays++
			switch was.end {
			case clawWins:
				won++
				if g.prize == 0 {
					t.Fatalf("seed %d: won, and nothing in the door", seed)
				}
			case clawSlips:
				slipped++
			}
			g.advance(3, seed, 7)
		}
		if g.plays != 30 || g.won == 0 {
			t.Errorf("seed %d: %d plays, %d won", seed, g.plays, g.won)
		}
		g.advance(clawFill+1, seed, 7)
		if slices.Contains(g.front[:], 0) || g.back[1] == 0 || g.back[2] == 0 {
			t.Errorf("seed %d: nobody filled it up again: %v %v", seed, g.front, g.back)
		}
	}
	t.Logf("%d plays: %d won, %d slipped", plays, won, slipped)
	if won*2 > plays || won*6 < plays {
		t.Errorf("%d of %d plays won", won, plays)
	}
	if slipped == 0 || won+slipped == plays {
		t.Errorf("of %d plays, %d slipped and %d won", plays, slipped, won)
	}
}

// TestClawQueuesOnePlay: a second Enter is the next coin, not a third and a fourth.
func TestClawQueuesOnePlay(t *testing.T) {
	g := &clawGame{}
	for range 5 {
		g.send(1, 0)
	}
	for range 1200 {
		g.advance(.05, 1, 0)
	}
	if g.plays != 2 || g.on {
		t.Errorf("five Enters in a row: %d plays", g.plays)
	}
}

// TestClawToysChangeWithTheDay: each day's toys are the same all day, no two the same kind, and over a
// month every kind turns up at the front.
func TestClawToysChangeWithTheDay(t *testing.T) {
	seen, last, same := map[int]bool{}, [3]int{}, 0
	for day := 20800; day < 20830; day++ {
		a, b := &clawGame{}, &clawGame{}
		a.begin(1, day)
		b.begin(9, day)
		if a.front != b.front || a.back != b.back {
			t.Errorf("day %d: two showings have different toys", day)
		}
		all := map[int]bool{}
		for _, k := range append(a.front[:], a.back[1:]...) {
			if k < 1 || k > len(clawToys) || all[k] {
				t.Errorf("day %d: toys %v %v", day, a.front, a.back)
			}
			all[k] = true
		}
		for _, k := range a.front {
			seen[k] = true
		}
		if a.front == last {
			same++
		}
		last = a.front
	}
	if len(seen) != len(clawToys) || same > 3 {
		t.Errorf("in a month %d kinds were at the front, %d days like the day before", len(seen), same)
	}
}

// TestDinerPoursEveryCoffee: each Enter gets its coffee, one waiting at most; he's never anywhere but
// behind the counter, and back at his place at the end.
func TestDinerPoursEveryCoffee(t *testing.T) {
	for seed := range uint32(8) {
		q := &dinerNight{}
		for i := range 6 {
			q.send(seed)
			q.advance(.5, 0, seed)
			at := q.t
			q.send(seed)
			if q.t != at || q.poured != 2*i {
				t.Fatalf("seed %d: Enter while he's at it started him over", seed)
			}
			for k := range 400 {
				for _, p := range dinerPlans {
					if x, _, _ := q.server(p, float64(k)); x < p.alone+len(p.front.cast.head[0]) || x > p.stand+2 || x%2 != 0 {
						t.Fatalf("seed %d: he's at %d", seed, x)
					}
				}
				q.advance(.05, 0, seed)
			}
			if q.on || q.poured != 2*i+2 {
				t.Fatalf("seed %d: after %d Enters, %d coffees, still on: %v", seed, 2*i+2, q.poured, q.on)
			}
			if x, _, _ := q.server(&dinerWide, 0); x != dinerWide.stand {
				t.Errorf("seed %d: he ended up at %d", seed, x)
			}
		}
	}
}

// TestDinerTraffic: a car every half a minute or so, more while you type, and its lights cross the
// whole front.
func TestDinerTraffic(t *testing.T) {
	cars := func(typing float64) (n int) {
		q := &dinerNight{}
		lit := map[int]bool{}
		for range 20 * 600 {
			was := q.car
			q.advance(.05, typing, 3)
			if was == 0 && q.car > 0 {
				n++
			}
			for x := 0; x < 108; x += 2 {
				g := q.beam(float64(x), 50)
				if math.IsNaN(g) || g > 1 {
					t.Fatalf("%.2f s in, the beam at %d is %f", q.car, x, g)
				}
				if g > .3 {
					lit[x] = true
				}
			}
		}
		if len(lit) != 54 {
			t.Errorf("only %d of 54 columns were ever lit", len(lit))
		}
		return n
	}
	if calm, busy := cars(0), cars(1); calm < 8 || calm > 24 || busy < 2*calm {
		t.Errorf("in ten minutes, %d cars, and %d while typing", calm, busy)
	}
}

// TestNightScenesDrawOnlyLooks: drawing them, in blocks or in dots, changes nothing, from hardly any
// room to a huge screen.
func TestNightScenesDrawOnlyLooks(t *testing.T) {
	for _, sc := range []Scene{SceneClaw, SceneDiner} {
		for _, sz := range [][2]int{{180, 50}, {12, 4}, {40, 8}, {60, 100}, {500, 140}, {100, 30}, {297, 6}, {230, 60}} {
			an := CenteredAnchor(sz[0], sz[1])
			mo := &Motion{Seed: 3, Day: 20819}
			for range 30 {
				mo.Send(sc, true)
				mo.Advance(sc, true, 5.5)
				claw, diner := mo.claw, mo.diner
				a, _ := mo.Frame(sc, sz[0], sz[1], an, nil)
				b, _ := mo.Frame(sc, sz[0], sz[1], an, nil)
				if !reflect.DeepEqual(a, b) {
					t.Errorf("%s, %v: two drawings of one moment differ", sc, sz)
				}
				blocks := func() []byte {
					if f := mo.FrameHD(sc, sz[0], sz[1], an, HDOptions{HalfBlock: true, Fine: true}); f.Image != nil {
						return slices.Clone(f.Image.Pix)
					}
					return nil
				}
				if !slices.Equal(blocks(), blocks()) {
					t.Errorf("%s, %v, in blocks: two drawings of one moment differ", sc, sz)
				}
				if claw != mo.claw || diner != mo.diner {
					t.Errorf("%s, %v: drawing moved it on", sc, sz)
				}
			}
		}
	}
}

var dinerPlans = []*dinerPlan{&dinerLarge, &dinerMiddle, &dinerWide, &dinerNarrow, &dinerSmall}

// TestDinerProportions: as in the painting, there's about as much window over the man's hat as there is
// man, or more, and everyone's between the corner and the kitchen door, nobody on top of anybody.
func TestDinerProportions(t *testing.T) {
	for _, p := range dinerPlans {
		g, cast := p.front, p.front.cast
		him := len(cast.alone[0]) + len(cast.head)
		hat := g.counter + 8 - him
		if over := hat - g.glass(p.alone); over*100 < him*80 {
			t.Errorf("%d wide: %d over his hat, and he's %d", p.w, over, him)
		}
		at := []int{p.tip, p.alone, p.cups[0]}
		if p.man >= 0 {
			at = append(at, p.man, p.woman, p.cups[1])
		}
		if at = append(append(at, p.stand), p.urns...); !slices.IsSorted(append(at, p.door, p.w-g.frame-g.doorW)) {
			t.Errorf("%d wide: out of order: %v, %d", p.w, at, p.door)
		}
		for cup, to := range p.cups {
			q := &dinerNight{on: true, cup: cup}
			q.t = q.round().there + .01
			if x, doing, _ := q.server(p, 0); x != to+cast.reach || doing != dinerPours {
				t.Errorf("%d wide: he's at %d when he should be pouring at %d", p.w, x, to+cast.reach)
			}
		}
		for _, art := range append([][]string{cast.man, cast.head, cast.bent, cast.stands, cast.urn, cast.pot, cast.woman[0], cast.woman[1]}, cast.alone[:]...) {
			for _, row := range art {
				for i := range len(row) {
					if _, ok := dinerPal[row[i]]; !ok && row[i] != '.' {
						t.Errorf("%d wide: no colour %q", p.w, row[i])
					}
				}
			}
		}
		for x := range p.w {
			if top := 3 - g.roof(x); top > p.tall {
				t.Errorf("%d wide: at %d the roof is %d high, over %d", p.w, x, top, p.tall)
			}
			for _, e := range [][2]int{{g.roof(x), g.sign(x)}, {g.sign(x), g.glass(x)}, {g.glass(x), g.ceiling}, {g.sill(x) + 3, g.foot(x) + 1}} {
				if e[1] == g.ceiling && x < g.lit {
					continue
				}
				if e[1]-e[0] < 3 && e[1] != e[0] { // (or three colours would meet in a cell)
					t.Errorf("%d wide: at %d, a band from %d to %d", p.w, x, e[0], e[1])
				}
			}
		}
	}
}

// TestNightScenesStandStill: a taller input box moves them up at most; which form they take and where
// they are from left to right depend on the window's size alone, and on whether there's height for a
// high one at all.
func TestNightScenesStandStill(t *testing.T) {
	for _, hi := range []float64{267, 297, 317, 357, 397, 477, 591, 663} {
		lo := min(hi-64, 241)
		for _, window := range []float64{0, 126, 144, 165, 180, 198, 210, 225, 270} {
			lay := func(bot float64) nightRoom { return layNight(lo, hi, 6, bot, 92, window, false, dinerFit) }
			full := 186.0
			if window > 0 {
				full = window - 15
			}
			want, low := lay(full), lay(90)
			beside, under := hi-92-lo >= 62, window >= nightCards+nightNotes+54
			if free := window - nightCards - nightNotes; under && free < 90 && hi-92-lo >= 142 {
				if under = false; want.tall < dinerMiddle.tall { // (a high one fits beside them)
					t.Errorf("room %v..%v, window %v: a low one, %+v", lo, hi, window, want)
				}
			}
			switch {
			case under && float64(want.x+want.w) < hi-21:
				t.Errorf("room %v..%v, window %v: it isn't at the right: %+v", lo, hi, window, want)
			case under && want.y-want.tall < 25*3: // (to a cell)
				t.Errorf("room %v..%v, window %v: its roof is behind the cards: %+v", lo, hi, window, want)
			case under && want.deep < nightNotes:
				t.Errorf("room %v..%v, window %v: no room for the notes below it: %+v", lo, hi, window, want)
			case beside && !under && float64(want.x+want.w) > hi-91:
				t.Errorf("room %v..%v, window %v: it's behind the note window: %+v", lo, hi, window, want)
			}
			if want.x%2 != 0 || want.y%3 != 0 || float64(want.x) < lo || float64(want.x+want.w) > hi+2 {
				t.Errorf("room %v..%v, window %v: it's at (%d, %d), off the cells", lo, hi, window, want.x, want.y)
			}
			for bot := full; bot > 60; bot -= 3 {
				r, want := lay(bot), want
				if bot-6 < 90 && !under {
					want = low
				}
				if r.x != want.x || r.w != want.w || r.y >= int(bot) || r.y%3 != 0 || r.deep < 3 {
					t.Errorf("room %v..%v, window %v, bottom %v: %+v, not %+v", lo, hi, window, bot, r, want)
				}
			}
		}
	}
}

// TestNightCaptions: what the corner says, and the notes.
func TestNightCaptions(t *testing.T) {
	for _, c := range []struct {
		scene             Scene
		rest, soon, after string
		notes             []string
	}{
		{SceneClaw, "one coin a go", "here it goes", "1 play · ", []string{clawSlipNote, clawWinNote}},
		{SceneDiner, "open late", "one coffee", "1 coffee", []string{dinerPourNote, dinerCarNote}},
	} {
		told := map[string]bool{}
		for seed := range uint32(12) {
			mo := &Motion{Seed: seed}
			if got := mo.Readout(c.scene, nil); got != c.rest {
				t.Errorf("%s before it starts: %q, want %q", c.scene, got, c.rest)
			}
			mo.Advance(c.scene, true, 2)
			mo.Send(c.scene, true)
			mo.Advance(c.scene, true, 2)
			if got := mo.Readout(c.scene, nil); got != c.soon {
				t.Errorf("%s just after Enter: %q, want %q", c.scene, got, c.soon)
			}
			for range 300 {
				mo.Advance(c.scene, true, 1)
				if got := mo.Readout(c.scene, nil); got == "" {
					t.Fatalf("%s: no caption", c.scene)
				}
				if event, standing := mo.triviaNow(c.scene); event != "" {
					told[event] = true
				} else if standing != "" && !slices.Contains(slices.Concat(clawNotes, dinerNotes), standing) {
					t.Fatalf("%s: note %q", c.scene, standing)
				}
			}
			if got := mo.Readout(c.scene, nil); got != "a car goes by" && !strings.HasPrefix(got, c.after) {
				t.Errorf("%s well after Enter: %q, want %q", c.scene, got, c.after)
			}
			for k := range 1000 {
				if k%100 == 0 {
					mo.Send(c.scene, true)
				}
				mo.Advance(c.scene, true, 1)
				event, _ := mo.triviaNow(c.scene)
				told[event] = true
			}
		}
		for _, n := range c.notes {
			if !told[n] {
				t.Errorf("%s never told %q", c.scene, n)
			}
		}
	}
	for _, n := range slices.Concat(clawNotes, dinerNotes, []string{clawSlipNote, clawWinNote, dinerPourNote, dinerCarNote}) {
		if len([]rune(n)) > 170 {
			t.Errorf("note too long (%d runes): %q", len([]rune(n)), n)
		}
	}
}
