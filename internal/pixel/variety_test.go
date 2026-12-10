package pixel

import (
	"flag"
	"image"
	"image/color"
	"image/draw"
	"os"
	"strconv"
	"strings"
	"testing"
)

// varietySeeds are the seeds scene tests loop their invariants over: the classic scene (0)
// and a handful of varied showings; with -short (as CI runs, under the race detector) just
// the classic and one varied showing (TestMain).
var varietySeeds = []uint32{0, 1, replaySeed, 0xC0FFEE, 0x5EED5, 0xBADC0DE}

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		varietySeeds = []uint32{0, replaySeed}
	}
	os.Exit(m.Run())
}

// At seed 0 every helper is neutral, so the classic scenes draw exactly as they always did;
// at any other seed they vary, deterministically.
func TestVarietyIsNeutralAtSeedZero(t *testing.T) {
	var classic ambientState
	for idx := range 50 {
		if classic.vary(7, idx) != 0 || classic.pick(7, idx, 5) != 0 || classic.chance(7, idx, 0.99) || classic.mix(7) != 7 {
			t.Fatalf("seed 0 should be neutral (index %d)", idx)
		}
	}
	varied := ambientState{seed: replaySeed}
	seen := map[int]bool{}
	for idx := range 200 {
		v := varied.vary(7, idx)
		if v < -1 || v >= 1 || v != varied.vary(7, idx) {
			t.Fatalf("vary out of range or unstable: %v", v)
		}
		seen[varied.pick(7, idx, 4)] = true
	}
	if len(seen) != 4 || varied.mix(7) == 7 {
		t.Fatal("a varied seed should reach every choice and reseed salts")
	}
	if NextSeed(0) != 0 || NextSeed(replaySeed) == 0 || NextSeed(replaySeed) == replaySeed {
		t.Fatal("NextSeed keeps classic classic and rolls a varied seed on")
	}
}

// TestVarietySheet renders, for eyeballing, each scene across the variety seeds (rows: seed 0
// first) at a few moments (columns: the opening, a while in, just after an Enter, and much
// later just after another Enter):
//
//	DXH_VARIETY_SHEET=/tmp/variety go test ./internal/pixel -run TestVarietySheet
//	DXH_VARIETY_SCENES=hole,dna … to limit it to some scenes
func TestVarietySheet(t *testing.T) {
	dir := os.Getenv("DXH_VARIETY_SHEET")
	if dir == "" {
		t.Skip("set DXH_VARIETY_SHEET=<dir> to write variety contact sheets")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	only := map[Scene]bool{}
	for _, name := range strings.Split(os.Getenv("DXH_VARIETY_SCENES"), ",") {
		if sc, ok := Alias(strings.TrimSpace(name)); ok {
			only[sc] = true
		}
	}
	Warm()
	const cols, rows = 120, 40
	an := CenteredAnchor(cols, rows)
	for _, sc := range Scenes() {
		if len(only) > 0 && !only[sc] {
			continue
		}
		var lines []*image.RGBA
		for _, seed := range varietySeeds {
			mo := Motion{Seed: seed}
			var shots []*image.RGBA
			shoot := func() {
				cells, _ := mo.Frame(sc, cols, rows, an, nil)
				shots = append(shots, cellsPNG(cells, cols, rows))
			}
			shoot()
			for mo.Tick < 400 {
				mo.Step(sc, true)
			}
			shoot()
			mo.Send(sc, true)
			for range 6 {
				mo.Step(sc, true)
			}
			shoot()
			for mo.Tick < 1494 {
				mo.Step(sc, true)
			}
			mo.Send(sc, true)
			for range 6 {
				mo.Step(sc, true)
			}
			shoot()
			lines = append(lines, stack(shots, 6, true))
		}
		writePNG(t, dir+"/variety_"+string(sc)+".png", stack(lines, 0, false))
	}
}

// litCells counts a frame's lit cells.
func litCells(cells []Cell) int {
	n := 0
	for _, c := range cells {
		if c.Bits != 0 {
			n++
		}
	}
	return n
}

// cellsPNG paints a Frame's cells like canvasPNG paints a canvas.
func cellsPNG(cells []Cell, cols, rows int) *image.RGBA {
	const cellW, cellH = 8, 16
	img := image.NewRGBA(image.Rect(0, 0, cols*cellW, rows*cellH))
	draw.Draw(img, img.Bounds(), &image.Uniform{pngBackground}, image.Point{}, draw.Src)
	for i, c := range cells {
		if c.Bits == 0 {
			continue
		}
		col, row := i%cols, i/cols
		v, _ := strconv.ParseUint(strings.TrimPrefix(WebHex(c.Ink, c.Mat, "#7AA2F7"), "#"), 16, 32)
		rgb := color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xFF}
		for dy := 0; dy < 4; dy++ {
			for dx := 0; dx < 2; dx++ {
				if rune(c.Bits)&brailleBits[dy][dx] == 0 {
					continue
				}
				cx, cy := col*cellW+dx*4+2, row*cellH+dy*4+2
				for py := -1; py <= 1; py++ {
					for px := -1; px <= 1; px++ {
						if px*px+py*py <= 1 {
							img.Set(cx+px, cy+py, rgb)
						}
					}
				}
			}
		}
	}
	return img
}
