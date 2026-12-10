package pixel

import "testing"

// Turning at 20 frames a second, the helix glides: no row of cells changes much from one frame
// to the next. Backbone slices once fell up to 3 dots apart on the crests, the strand slid under
// their stripes as it turned, and the crest rows changed 35–40% of their cells every frame.
func TestDNAGlidesWithoutShimmer(t *testing.T) {
	const cols, rows = 100, 60
	an := CenteredAnchor(cols, rows)
	for _, seed := range varietySeeds {
		mo := Motion{Seed: seed, Pos: 300}
		for range 50 {
			mo.Step(SceneDNA, true)
		}
		lit, changed := make([]int, rows), make([]int, rows)
		var prev []Cell
		for f := 0; f < 120; f++ {
			mo.Advance(SceneDNA, true, 50.0/120) // the TUI's 20 fps
			cells, _ := mo.Frame(SceneDNA, cols, rows, an, nil)
			if prev != nil {
				for i, c := range cells {
					if c.Bits != 0 {
						lit[i/cols]++
					}
					if c != prev[i] {
						changed[i/cols]++
					}
				}
			}
			prev = cells
		}
		for r := range rows {
			if lit[r] > 119*10 && changed[r]*5 > lit[r] { // rows with ten lit cells or more
				t.Errorf("seed %#x row %d: %d%% of its lit cells change every frame", seed, r, 100*changed[r]/lit[r])
			}
		}
	}
}
