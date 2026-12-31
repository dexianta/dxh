package pixel

import (
	"bytes"
	"math"
	"slices"
	"testing"
)

// Every half-block scene draws at any window size, whatever is going on in it, keeps to the chat
// rows, and draws the same picture for the same moment.
func TestFlatScenes(t *testing.T) {
	for scene := range flatScenes {
		for _, size := range [][2]int{{327, 95}, {184, 46}, {140, 30}, {100, 30}, {60, 16}, {40, 9}} {
			cols, rows := size[0], size[1]
			an := NewAnchor(float64(cols), float64(rows)*2, float64(cols)*.8, 8, float64(rows-6)*4, 8, float64(rows-6)*4)
			if cols > 130 { // an open column beside the prose
				an = NewAnchor(float64(cols+105), float64(rows)*2, float64(cols-107)*.95, 8, float64(rows-6)*4, 8, float64(rows-6)*4)
			}
			for seed := uint32(0); seed < 3; seed++ {
				draw := func() *HDFrame {
					mo := Motion{Seed: seed, Day: 3}
					for i := 0; i < 60; i++ {
						if i > 30 {
							mo.Key(false)
						}
						if i == 52 {
							mo.Send(scene, true)
						}
						mo.Step(scene, true)
					}
					return mo.FrameHD(scene, cols, rows, an, HDOptions{HalfBlock: true, Fine: fineScenes[scene], CropTop: 2, CropBottom: rows - 7, HeroHex: "#D97757"})
				}
				f := draw()
				if f.Empty() {
					if rows >= 30 {
						t.Errorf("%s %dx%d seed %d: nothing drawn", scene, cols, rows, seed)
					}
					continue
				}
				if f.MinRow < 2 || f.MinRow+f.BoxRows > rows-6 {
					t.Errorf("%s %dx%d: rows %d..%d leave the chat", scene, cols, rows, f.MinRow, f.MinRow+f.BoxRows)
				}
				if g := draw(); !bytes.Equal(f.Image.Pix, g.Image.Pix) || !slices.Equal(f.Dots, g.Dots) {
					t.Errorf("%s %dx%d: the same moment drew two pictures", scene, cols, rows)
				}
			}
		}
	}
}

// Enter's catch is one fish the whole way: it and the lure never jump, and another Enter while
// it's on the line doesn't start it over.
func TestIceCatch(t *testing.T) {
	for _, dir := range []float64{-1, 1} {
		f := &flatArt{lo: 0, hi: 300}
		const step = .05
		var was iceBite
		for b := step; b < biteEnd; b += step {
			c := f.biteAt(ambientState{seed: 7, eventPos: 40}, b, 150, 100, 150, 156, dir)
			if d := math.Hypot(c.endX-was.endX, c.endY-was.endY); b > step && d > 3.5 {
				t.Errorf("dir %v: the lure jumps %.1f at tick %.2f", dir, d, b)
			}
			if d := math.Hypot(c.x-was.x, c.y-was.y); was.x != 0 && d > 3 {
				t.Errorf("dir %v: the fish jumps %.1f at tick %.2f", dir, d, b)
			}
			was = c
		}
	}
	mo := Motion{Seed: 7}
	mo.Send(SceneIcefish, true)
	for i := 0; i < 10; i++ {
		mo.Step(SceneIcefish, true)
	}
	mo.Send(SceneIcefish, true)
	if mo.bite < 10 {
		t.Errorf("a second Enter started the catch over (tick %.1f)", mo.bite)
	}
	for mo.bite <= biteEnd {
		mo.Step(SceneIcefish, true)
	}
	if mo.Send(SceneIcefish, true); mo.bite > 1 {
		t.Errorf("Enter after a catch didn't start another (tick %.1f)", mo.bite)
	}
}
