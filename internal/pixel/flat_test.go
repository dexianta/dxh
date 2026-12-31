package pixel

import (
	"bytes"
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
