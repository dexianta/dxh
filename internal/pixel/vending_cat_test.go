package pixel

import (
	"math"
	"testing"
)

// TestVendingCatVisits: now and then a cat comes, climbs up, stays and goes again, every move one a
// cat could make, and it's never anywhere it couldn't be.
func TestVendingCatVisits(t *testing.T) {
	place := vcatPlace{ground: 180, roof: 142, x0: 100, x1: 134, hasBin: true, bin: 142, lid: 166, far: 200}
	bare, low, none := place, place, place
	bare.hasBin = false
	low.low = true
	none.low, none.hasBin = true, false
	for name, g := range map[string]vcatPlace{"by the bin": place, "without a bin": bare, "no room on top": low} {
		visits, up, cats := 0, 0, [3]int{}
		const slots, seeds = 12, 12
		for seed := range uint32(seeds) {
			var was vcatNow
			there := false
			for k := range int(slots * vcatSlot * 20) {
				c, ok := vcatAt(g, ambientState{drift: float64(k) / 20 / vendSecs, seed: seed})
				at := func() string { return name }
				switch {
				case ok && !there:
					visits++
					cats[c.which]++
					if math.Abs(c.x-g.far) > 3 || c.y != g.ground {
						t.Fatalf("%s: seed %d, %.2f s: it appears at (%.1f, %.1f)", at(), seed, float64(k)/20, c.x, c.y)
					}
				case !ok && there && math.Abs(was.x-g.far) > 3:
					t.Fatalf("%s: seed %d, %.2f s: it vanishes at (%.1f, %.1f)", at(), seed, float64(k)/20, was.x, was.y)
				case ok && there && (math.Abs(c.x-was.x) > 3.1 || math.Abs(c.y-was.y) > 6.5):
					t.Fatalf("%s: seed %d, %.2f s: from (%.1f, %.1f) to (%.1f, %.1f) in a twentieth of a second", at(), seed, float64(k)/20, was.x, was.y, c.x, c.y)
				}
				if ok {
					if c.y > g.ground+1e-9 || c.y < g.roof-3.1 || g.low && c.y < g.lid-3.1 || c.body == nil {
						t.Fatalf("%s: seed %d, %.2f s: it's at (%.1f, %.1f)", at(), seed, float64(k)/20, c.x, c.y)
					}
					if c.up {
						up++
						want, x0, x1 := g.roof, g.x0+5, g.x1-5
						if g.low {
							want, x0, x1 = g.lid, g.bin-1, g.bin+1
						}
						if c.y != want || c.x < x0 || c.x > x1 || c.head == nil {
							t.Fatalf("%s: seed %d, %.2f s: it sits at (%.1f, %.1f)", at(), seed, float64(k)/20, c.x, c.y)
						}
					}
				}
				was, there = c, ok
			}
		}
		if visits < slots*seeds*6/10 || visits > slots*seeds*95/100 || cats[0] == 0 || cats[1] == 0 || cats[2] == 0 {
			t.Errorf("%s: %d visits in %d, by each cat %v", name, visits, slots*seeds, cats)
		}
		if secs := float64(up) / 20 / float64(visits); secs < 25 || secs > 45 {
			t.Errorf("%s: it stays up %.0f s", name, secs)
		}
	}
	for k := range 4000 {
		if _, ok := vcatAt(none, ambientState{drift: float64(k) / 20}); ok {
			t.Fatal("it comes though there's nowhere for it to go")
		}
	}
}

// TestVendingCatFaceFitsTheCells: a cell of the terminal shows two colours (one, if something shows
// through), so a third would spoil its face.
func TestVendingCatFaceFitsTheCells(t *testing.T) {
	for k, s := range []*flatSprite{&vcatHead, &vcatHeadSide, &vcatHeadDown, &vcatHeadShut} {
		if s.w != 10 || s.h != 6 {
			t.Fatalf("head %d is %d by %d", k, s.w, s.h)
		}
		for y := 0; y < s.h; y += fineH {
			for x := 0; x < s.w; x += fineW {
				seen := map[byte]bool{}
				for j := range fineH {
					for i := range fineW {
						seen[s.at(x+i, y+j)] = true
					}
				}
				if len(seen) > 2 {
					t.Errorf("head %d has %d colours in the cell at (%d, %d)", k, len(seen), x, y)
				}
			}
		}
	}
}
