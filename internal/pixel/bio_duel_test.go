package pixel

import (
	"image"
	"image/color"
	"image/draw"
	"os"
	"strconv"
	"testing"
)

// duelTUI is a TUI-like layout for the strips: a wide terminal (the user's), the default test
// size, and a narrow one, each with its prose column, note corner and HUD.
type duelLayout struct {
	name       string
	cols, rows int
	top, bot   int // chat rows
	an         spaceAnchor
}

func duelLayouts() []duelLayout {
	return []duelLayout{
		{"wide", 240, 50, 2, 45, proseAnchor(240, 2, 45)},
		{"tui", 184, 44, 2, 39, proseAnchor(184, 2, 39)},
		{"narrow", 160, 40, 2, 35, proseAnchor(160, 2, 35)},
	}
}

// duelShotOf draws the scene's current frame on a cols×rows canvas.
func duelShotOf(mo *Motion, cols, rows int, an spaceAnchor) *dotCanvas {
	c := newDotCanvas(cols*2, rows*4)
	mo.bio.duel.draw(c, an, mo.state(SceneDuel), mo.Tick)
	return c
}

// duelCrop is the arena's cells, with a little room above for the heads and sparks.
func duelCrop(c *dotCanvas, an spaceAnchor, st ambientState, pad int) *image.RGBA {
	g := duelStageOf(c, an, st)
	img := canvasPNG(c)
	c0, c1 := int(g.x0)/2-pad, int(g.x1)/2+pad
	r1 := int(g.ground)/4 + 2
	r0 := r1 - 16
	return dnaCropCells(img, max(0, c0), c1, max(0, r0), r1)
}

// duelTUIFrame paints a TUI-like frame: grey bars for the prose, the note and the HUD (the
// note corner drawn so it is plain it stays clear), and the scene in the blank cells.
func duelTUIFrame(c *dotCanvas, lay duelLayout, note bool) *image.RGBA {
	img := canvasPNG(c)
	text := color.RGBA{0x6E, 0x76, 0x81, 0xFF}
	dim := color.RGBA{0x4A, 0x52, 0x5C, 0xFF}
	bar := func(col0, col1, row int, cl color.RGBA) {
		r := image.Rect(col0*8, row*16+5, col1*8, row*16+11)
		draw.Draw(img, r, &image.Uniform{color.RGBA{0x0D, 0x11, 0x17, 0xFF}}, image.Point{}, draw.Src)
		draw.Draw(img, r, &image.Uniform{cl}, image.Point{}, draw.Src)
	}
	gutter := 0
	switch {
	case lay.cols >= 184:
		gutter = 16
	case lay.cols >= 164:
		gutter = 14
	case lay.cols >= 150:
		gutter = 12
	}
	proseL, proseR := gutter+2, gutter+2+min(94, lay.cols-gutter-6)
	for row := lay.top; row <= lay.bot; row++ {
		if row%5 == 4 {
			continue
		}
		w := 60 + (row*37)%34
		bar(proseL, min(proseR, proseL+w), row, text)
	}
	hudW := 22
	right := lay.cols - 1
	bar(right-hudW, right, lay.bot, dim)
	if note {
		for i := 0; i < 4; i++ {
			bar(right-46, right-[]int{0, 3, 1, 9}[i], lay.bot-4+i, dim)
		}
	}
	// the composer rule
	draw.Draw(img, image.Rect(0, (lay.bot+2)*16+7, lay.cols*8, (lay.bot+2)*16+8), &image.Uniform{dim}, image.Point{}, draw.Src)
	return img
}

// TestDuelStrip renders the duel for eyeballing:
//
//	DXH_DUEL_STRIP=/tmp/duel go test ./internal/pixel -run TestDuelStrip
func TestDuelStrip(t *testing.T) {
	dir := os.Getenv("DXH_DUEL_STRIP")
	if dir == "" {
		t.Skip("set DXH_DUEL_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// TUI-like frames: placement, the note corner clear.
	for _, lay := range duelLayouts() {
		mo := Motion{Drift: 4}
		for i := 0; i < 30; i++ {
			if i%3 == 0 {
				mo.Key(false)
			}
			mo.Step(SceneDuel, true)
		}
		c := duelShotOf(&mo, lay.cols, lay.rows, lay.an)
		writePNG(t, dir+"/duel_tui_"+lay.name+".png", duelTUIFrame(c, lay, true))
	}
	lay := duelLayouts()[0]
	crop := func(mo *Motion) *image.RGBA {
		c := duelShotOf(mo, lay.cols, lay.rows, lay.an)
		return dnaUpscale(duelCrop(c, lay.an, mo.state(SceneDuel), 2), 2)
	}
	// Idle: after an exchange — stepping back, chiburi, nōtō — then circling.
	{
		mo := Motion{Drift: 4}
		mo.Step(SceneDuel, true)
		mo.Key(false)
		for i := 0; i < 12; i++ {
			mo.Step(SceneDuel, true)
		}
		var fr []*image.RGBA
		for i := 0; i < 24; i++ {
			fr = append(fr, crop(&mo))
			for k := 0; k < 5; k++ {
				mo.Step(SceneDuel, true)
			}
		}
		writePNG(t, dir+"/duel_idle.png", dnaGrid(fr, 6))
	}
	// Typing: single keystrokes a second apart, frame every 1.5 ticks; then typing flat out.
	{
		mo := Motion{Drift: 4}
		for i := 0; i < 70; i++ {
			mo.Step(SceneDuel, true)
		}
		var fr []*image.RGBA
		for i := 0; i < 48; i++ {
			if i%8 == 0 {
				mo.Key(false)
			}
			mo.Advance(SceneDuel, true, 1.5)
			fr = append(fr, crop(&mo))
		}
		writePNG(t, dir+"/duel_typing_single.png", dnaGrid(fr, 6))
		fr = nil
		for i := 0; i < 48; i++ {
			mo.Key(false)
			mo.Key(false)
			mo.Advance(SceneDuel, true, 1)
			fr = append(fr, crop(&mo))
		}
		writePNG(t, dir+"/duel_typing_fast.png", dnaGrid(fr, 6))
	}
	// Enter, frame by frame (20 fps for the first ticks), from rest and from mid-exchange.
	for _, from := range []string{"rest", "fight"} {
		mo := Motion{Drift: 4}
		for i := 0; i < 70; i++ {
			mo.Step(SceneDuel, true)
		}
		if from == "fight" {
			for i := 0; i < 14; i++ {
				mo.Key(false)
				mo.Step(SceneDuel, true)
			}
		}
		mo.Send(SceneDuel, true)
		var fr []*image.RGBA
		for f := 0; f < 40; f++ {
			fr = append(fr, crop(&mo))
			step := 50.0 / 120
			if f >= 12 {
				step = 1
			}
			mo.Advance(SceneDuel, true, step)
		}
		writePNG(t, dir+"/duel_enter_"+from+".png", dnaGrid(fr, 5))
	}
	// Zoomed poses at 3×.
	{
		var fr []*image.RGBA
		for _, kind := range []duelKind{duelIai, duelKesa, duelTsuki, duelKiriage, duelPunch, duelPunch2, duelKick, duelHighKick, duelClash} {
			for _, p := range []float64{0.3, 0.5, 0.62} {
				ms := []duelMove{{kind: kind, at: 100, dur: 10, idx: 1}}
				if kind != duelIai {
					ms = append([]duelMove{{kind: duelIai, at: 80, dur: 9}}, ms...)
				}
				st := ambientState{drift: float64((100 + 10*p) * IdleDrift)}
				c := newDotCanvas(lay.cols*2, lay.rows*4)
				drawDuel(c, lay.an, st, ms)
				g := duelStageOf(c, lay.an, st)
				img := canvasPNG(c)
				mc := int(g.mid) / 2
				r1 := int(g.ground)/4 + 2
				fr = append(fr, dnaUpscale(dnaCropCells(img, mc-26, mc+26, r1-14, r1), 3))
			}
		}
		writePNG(t, dir+"/duel_zoom.png", dnaGrid(fr, 3))
		// rest poses
		fr = nil
		for _, tau := range []float64{0, 8, 15, 21, 23, 26, 29.5, 33, 40, 47, 60, 80} {
			ms := []duelMove{{kind: duelKesa, at: 100, dur: 8}}
			st := ambientState{drift: float64((108 + tau) * IdleDrift)}
			c := newDotCanvas(lay.cols*2, lay.rows*4)
			drawDuel(c, lay.an, st, ms)
			g := duelStageOf(c, lay.an, st)
			img := canvasPNG(c)
			mc := int(g.mid) / 2
			r1 := int(g.ground)/4 + 2
			fr = append(fr, dnaUpscale(dnaCropCells(img, mc-26, mc+26, r1-14, r1), 3))
		}
		writePNG(t, dir+"/duel_zoom_rest.png", dnaGrid(fr, 4))
	}
	// The web gallery's view.
	for _, sz := range [][2]int{{120, 40}, {180, 56}} {
		mo := Motion{Drift: 4}
		for i := 0; i < 20; i++ {
			mo.Step(SceneDuel, true)
		}
		mo.Key(false)
		for i := 0; i < 4; i++ {
			mo.Step(SceneDuel, true)
		}
		c := duelShotOf(&mo, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]))
		writePNG(t, dir+"/duel_web_"+strconv.Itoa(sz[0])+".png", canvasPNG(c))
	}
}
