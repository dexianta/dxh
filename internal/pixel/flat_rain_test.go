package pixel

import "testing"

// The rain's things are drawn for whole cells: a cell shows two colours, or one where there's a
// hole in it.
func TestFlatRainSpritesFitCells(t *testing.T) {
	for name, s := range map[string]*flatSprite{"lantern": &rainLantern, "foot": &rainFoot, "cat": &rainCatSits} {
		if s.w%fineW != 0 || s.h%fineH != 0 {
			t.Errorf("the %s is %d×%d, not whole cells", name, s.w, s.h)
		}
		for _, r := range s.rows {
			if len(r) != s.w {
				t.Errorf("a row of the %s is %d wide, not %d: %q", name, len(r), s.w, r)
			}
		}
		for y := 0; y < s.h; y += fineH {
			for x := 0; x < s.w; x += fineW {
				seen := map[byte]bool{}
				for i := range fineW * fineH {
					seen[s.at(x+i%fineW, y+i/fineW)] = true
				}
				if len(seen) > 2 {
					t.Errorf("the %s has %d colours in the cell at column %d, row %d", name, len(seen), x, y)
				}
			}
		}
	}
}

// Whatever the window and however hard it rains, the lamp and the cat stand whole, on cells and
// clear of the prose, and no rain falls under the umbrella.
func TestFlatRainKeepsTheCatDry(t *testing.T) {
	for _, size := range [][2]int{{289, 89}, {333, 90}, {240, 70}, {200, 50}, {160, 45}} {
		for _, seed := range []uint32{1, 7, 21} {
			mo := Motion{Seed: seed}
			for range 60 {
				mo.Key(false)
				mo.Step(SceneRain, true)
			}
			for frame := range 40 {
				fr := mo.FrameHD(SceneRain, size[0], size[1], trainWindow(size[0], size[1]), HDOptions{HalfBlock: true, Fine: true})
				at := func(x, y int) (frgb, bool) {
					c := fr.Image.NRGBAAt(x-fr.MinCol*fineW, y-fr.MinRow*fineH)
					return frgb{float64(c.R), float64(c.G), float64(c.B)}, c.A != 0
				}
				x0, y0 := -1, 0 // the cat's upper left corner, found by its eye
				for y := fr.MinRow * fineH; y < size[1]*fineH && x0 < 0; y++ {
					for x := fr.MinCol * fineW; x < size[0]*fineW && x0 < 0; x++ {
						if c, on := at(x, y); on && c == rainCat.c['e'] {
							x0, y0 = x-4, y-4
						}
					}
				}
				if x0 < 0 || x0%fineW != 0 || y0%fineH != 0 {
					t.Fatalf("%v seed %d: the cat is missing or off the cells: (%d, %d)", size, seed, x0, y0)
				}
				for j := range rainCatSits.h {
					for i := range rainCatSits.w {
						if ch := rainCatSits.at(i, j); ch != '.' {
							if c, on := at(x0+i, y0+j); !on || c != rainCat.c[ch] {
								t.Fatalf("%v seed %d: the cat isn't whole: its pixel (%d, %d) is %v, %v", size, seed, i, j, c, on)
							}
						}
					}
				}
				for row := y0 / fineH; row < y0/fineH+3; row++ { // (lower down there's lamplight on the street)
					for col := x0/fineW + 2; col < x0/fineW+16; col++ {
						if d := fr.Dots[(row-fr.MinRow)*fr.BoxCols+col-fr.MinCol]; d.Bits != 0 {
							t.Fatalf("%v seed %d, frame %d: rain under the umbrella at column %d, row %d", size, seed, frame, col, row)
						}
					}
				}
				mo.Advance(SceneRain, true, 50.0/120)
			}
		}
	}
}
