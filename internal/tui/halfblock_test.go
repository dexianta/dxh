package tui

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/pixel"
)

func TestHalfBlockCellsFormattingAndSGRMerge(t *testing.T) {
	// 4×1 cells = 4×2 pixels:
	//   col 0: top only (transparent bottom) -> ▀ without 48;2
	//   col 1: bottom only (transparent top) -> ▄ without 48;2
	//   col 2: identical top & bottom        -> █ without 48;2
	//   col 3: distinct top & bottom         -> combined single CSI 38;2;...;48;2;...m▀\x1b[0m
	img := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 120, B: 40, A: 255})
	img.SetNRGBA(1, 1, color.NRGBA{R: 40, G: 180, B: 255, A: 255})
	img.SetNRGBA(2, 0, color.NRGBA{R: 90, G: 200, B: 110, A: 255})
	img.SetNRGBA(2, 1, color.NRGBA{R: 90, G: 200, B: 110, A: 255})
	img.SetNRGBA(3, 0, color.NRGBA{R: 240, G: 200, B: 100, A: 255})
	img.SetNRGBA(3, 1, color.NRGBA{R: 20, G: 30, B: 60, A: 255})

	f := &pixel.HDFrame{
		FullCols: 6, FullRows: 1,
		MinCol: 1, MinRow: 0,
		BoxCols: 4, BoxRows: 1,
		CellArtW: 1, CellArtH: 2, PixelScale: 1,
		Image: img,
	}
	cells := HalfBlockCells(f)
	if len(cells) != 1 || len(cells[0]) != 6 {
		t.Fatalf("unexpected grid shape %dx%d", len(cells), len(cells[0]))
	}
	if cells[0][0] != "" || cells[0][5] != "" {
		t.Fatalf("expected empty padding cells, got %q and %q", cells[0][0], cells[0][5])
	}
	if got, want := cells[0][1], "\x1b[38;2;255;120;40m▀\x1b[0m"; got != want {
		t.Fatalf("top-only cell = %q want %q", got, want)
	}
	if got, want := cells[0][2], "\x1b[38;2;40;180;255m▄\x1b[0m"; got != want {
		t.Fatalf("bot-only cell = %q want %q", got, want)
	}
	if got, want := cells[0][3], "\x1b[38;2;90;200;110m█\x1b[0m"; got != want {
		t.Fatalf("solid cell = %q want %q", got, want)
	}
	if got, want := cells[0][4], "\x1b[38;2;240;200;100;48;2;20;30;60m▀\x1b[0m"; got != want {
		t.Fatalf("dual cell = %q want %q", got, want)
	}

	// Adjacent identical dual-color cells must collapse into one SGR run via mergeSGRRuns,
	// while a following single-half cell MUST keep the reset so background never bleeds.
	dual := cells[0][4]
	topOnly := cells[0][1]
	merged := mergeSGRRuns(dual + dual + topOnly + " hello")
	wantMerged := "\x1b[38;2;240;200;100;48;2;20;30;60m▀▀\x1b[0m\x1b[38;2;255;120;40m▀\x1b[0m hello"
	if merged != wantMerged {
		t.Fatalf("mergeSGRRuns mismatch:\n got: %q\nwant: %q", merged, wantMerged)
	}
}

func TestHalfBlockLightThemeThresholdAndSubImage(t *testing.T) {
	// Sub-image with non-zero Rect.Min and translucent alpha=36 (visible on dark at Bayer 0, hidden on light).
	backing := image.NewNRGBA(image.Rect(0, 0, 6, 6))
	sub := backing.SubImage(image.Rect(2, 2, 4, 4)).(*image.NRGBA)
	sub.SetNRGBA(2, 2, color.NRGBA{R: 220, G: 140, B: 60, A: 36})
	sub.SetNRGBA(3, 2, color.NRGBA{R: 200, G: 100, B: 40, A: 255})

	f := &pixel.HDFrame{
		FullCols: 4, FullRows: 2,
		MinCol: 0, MinRow: 0,
		BoxCols: 2, BoxRows: 1,
		CellArtW: 1, CellArtH: 2, PixelScale: 1,
		Image: sub,
	}
	darkCells := HalfBlockCellsThemed(f, false)
	lightCells := HalfBlockCellsThemed(f, true)
	if darkCells[0][0] == "" {
		t.Fatalf("expected faint alpha=36 pixel at Bayer(0,0) to render on dark theme")
	}
	if lightCells[0][0] != "" {
		t.Fatalf("expected faint alpha=36 pixel to be skipped on light theme, got %q", lightCells[0][0])
	}
	if want := "\x1b[38;2;200;100;40m▀\x1b[0m"; lightCells[0][1] != want {
		t.Fatalf("opaque sub-image pixel = %q want %q", lightCells[0][1], want)
	}
	preview := HalfBlockRenderImageThemed(f, color.RGBA{R: 0xf6, G: 0xf8, B: 0xfa, A: 0xff}, 4, 8, true)
	if got := preview.RGBAAt(4, 0); got != (color.RGBA{R: 200, G: 100, B: 40, A: 255}) {
		t.Fatalf("preview sub-image pixel = %v want (200,100,40,255)", got)
	}
}

func TestHalfBlockWarpRowPreservesProse(t *testing.T) {
	stars := make([]string, 30)
	for i := range stars {
		stars[i] = "\x1b[38;2;240;180;90;48;2;10;15;25m▀\x1b[0m"
	}
	line := "    hello world"
	out := mergeSGRRuns(warpRow(line, stars, 30, func(int) bool { return false }))
	if !strings.Contains(out, "hello world") {
		t.Fatalf("prose missing after warpRow: %q", out)
	}
	// Never emit Kitty graphics or tmux DCS passthrough sequences.
	if strings.Contains(out, "\x1b_G") || strings.Contains(out, "\x1bPtmux;") {
		t.Fatalf("unexpected graphics/DCS escape in half-block output: %q", out)
	}
	// Columns before and after prose (past margins) should receive half-blocks.
	if !strings.Contains(out, "▀") {
		t.Fatalf("expected half-block glyphs in open columns: %q", out)
	}
}

func TestPixelDrawsEachSceneItsBestWay(t *testing.T) {
	var m Model
	t.Setenv("TMUX", "")
	// Braille where the terminal has no 24-bit colour, blocks elsewhere.
	m.pixelScene, m.width, m.height = pixel.SceneTrain, 200, 50
	if m.pixelHalfBlockActive() {
		t.Fatalf("it should fall back to braille without truecolor")
	}
	useTrueColor(t)
	defer func(v bool) { HasSextants = v }(HasSextants)
	HasSextants = true
	m.width = 100
	if m.pixelHalfBlockActive() {
		t.Fatalf("it should keep braille in a window with no room beside the prose")
	}
	m.width = 200
	m.pixelScene = pixel.SceneHole
	if !m.pixelHalfBlockActive() {
		t.Fatalf("it should enable halfblock for blackhole")
	}
	m.pixelScene = pixel.SceneEmbers
	if !m.pixelHalfBlockActive() {
		t.Fatalf("it should enable halfblock for embers")
	}
	m.pixelScene = pixel.SceneTrain
	if !m.pixelHalfBlockActive() {
		t.Fatalf("it should draw the train in blocks and dots")
	}
	HasSextants = false
	if m.pixelHalfBlockActive() {
		t.Fatalf("it should keep the train in braille where the terminal lacks 2×3 blocks")
	}
	HasSextants = true
	for _, sc := range []pixel.Scene{pixel.SceneRain, pixel.SceneSnow} {
		if m.pixelScene = sc; m.pixelHalfBlockActive() {
			t.Fatalf("it should keep %s in braille", sc)
		}
	}
	m.pixelScene = pixel.SceneVending
	if !m.pixelHalfBlockActive() {
		t.Fatalf("it should draw vending in blocks and dots")
	}
	m.pixelScene = pixel.SceneTrain

	HasSextants, m.height = true, mixedRowsMin-1
	if m.pixelHalfBlockActive() {
		t.Fatalf("the train should stay in braille in a short window")
	}
	// The black hole has half-blocks of its own for where the fine ones can't be drawn.
	m.pixelScene = pixel.SceneHole
	for _, c := range []struct {
		sextants bool
		height   int
	}{{true, 50}, {false, 50}, {true, mixedRowsMin - 1}} {
		HasSextants, m.height = c.sextants, c.height
		if !m.pixelHalfBlockActive() {
			t.Errorf("blackhole should be in blocks with sextants %v, %d rows", c.sextants, c.height)
		}
		if got, want := FineBlocks(m.height), c.sextants && c.height >= mixedRowsMin; got != want {
			t.Errorf("fine blocks with sextants %v, %d rows: %v", c.sextants, c.height, got)
		}
	}
}

// The list opens with the two scenes most asked for, and there's no choosing how a scene is drawn.
func TestPixelOptions(t *testing.T) {
	var opts []slashArgOption
	for _, c := range slashCommands {
		if c.Name == "pixel" {
			opts = c.Options
		}
	}
	scenes := pixel.Scenes()
	if len(opts) < len(scenes)+2 {
		t.Fatalf("only %d options for %d scenes", len(opts), len(scenes))
	}
	if opts[0].Value != "embers" || opts[1].Value != "blackhole" {
		t.Errorf("the list opens with %s and %s", opts[0].Value, opts[1].Value)
	}
	for i, s := range scenes {
		if opts[i].Value != string(s) {
			t.Errorf("option %d is %s, but clicking through the scenes gives %s", i, opts[i].Value, s)
		}
	}
	for _, o := range opts {
		switch o.Value {
		case "auto", "braille", "halfblock":
			t.Errorf("%q is still on offer", o.Value)
		}
	}
}

func TestHalfBlock327x95PerfAndZeroGraphics(t *testing.T) {
	const cols, rows = 327, 95
	an := pixel.NewAnchor(218*2, 44*4, 105*2, 2*4, 87*4, 2*4, 87*4)
	opt := pixel.HDOptions{
		HalfBlock:  true,
		CropTop:    2,
		CropBottom: 87,
		HeroHex:    "#D97757",
		ForceCat:   true,
	}
	for _, sc := range []pixel.Scene{pixel.SceneHole, pixel.SceneEmbers, pixel.SceneTrain} {
		var mo pixel.Motion
		mo.Seed = 7
		mo.Step(sc, true)

		measure := func() (frameDt, cellsDt, mergeDt time.Duration, nonEmpty, totalBytes, boxCols, boxRows int) {
			t0 := time.Now()
			f := mo.FrameHD(sc, cols, rows, an, opt)
			t1 := time.Now()
			if f.Empty() {
				t.Fatalf("327x95 halfblock %s produced empty frame", sc)
			}
			cells := HalfBlockCells(f)
			t2 := time.Now()
			for _, row := range cells {
				var sb strings.Builder
				for _, cell := range row {
					if cell != "" {
						nonEmpty++
						sb.WriteString(cell)
					}
				}
				line := mergeSGRRuns(sb.String())
				totalBytes += len(line)
				if strings.Contains(line, "\x1b_G") || strings.Contains(line, "\x1bPtmux;") {
					t.Fatalf("halfblock emitted Kitty/DCS escape in %s", sc)
				}
			}
			t3 := time.Now()
			if nonEmpty == 0 {
				t.Fatalf("327x95 halfblock %s produced zero cells", sc)
			}
			return t1.Sub(t0), t2.Sub(t1), t3.Sub(t2), nonEmpty, totalBytes, f.BoxCols, f.BoxRows
		}

		// Frame 1 (cold cache).
		fCold, cCold, mCold, coldCells, coldBytes, boxCols, boxRows := measure()

		// Frames 2..20 (warm steady-state cache).
		const warmFrames = 19
		var sumFrame, sumCells, sumMerge, maxTotal time.Duration
		var sumBytes, sumCellsCount int
		for i := 0; i < warmFrames; i++ {
			mo.Step(sc, true)
			fd, cd, md, ne, tb, _, _ := measure()
			sumFrame += fd
			sumCells += cd
			sumMerge += md
			if tot := fd + cd + md; tot > maxTotal {
				maxTotal = tot
			}
			sumBytes += tb
			sumCellsCount += ne
		}
		avgFrame := sumFrame / warmFrames
		avgCells := sumCells / warmFrames
		avgMerge := sumMerge / warmFrames
		avgTotal := avgFrame + avgCells + avgMerge
		avgBytes := sumBytes / warmFrames
		avgNonEmpty := sumCellsCount / warmFrames

		t.Logf("327x95 halfblock %-9s cold=%v (frame=%v cells=%v merge=%v) cells=%d merged=%d B (%.1f KB) box=%dx%d",
			sc, (fCold + cCold + mCold).Round(time.Microsecond), fCold.Round(time.Microsecond), cCold.Round(time.Microsecond), mCold.Round(time.Microsecond),
			coldCells, coldBytes, float64(coldBytes)/1024.0, boxCols, boxRows)
		t.Logf("327x95 halfblock %-9s warm(2..20) avg=%v max=%v (frame=%v cells=%v merge=%v) cells=%d merged=%d B (%.1f KB)",
			sc, avgTotal.Round(time.Microsecond), maxTotal.Round(time.Microsecond),
			avgFrame.Round(time.Microsecond), avgCells.Round(time.Microsecond), avgMerge.Round(time.Microsecond),
			avgNonEmpty, avgBytes, float64(avgBytes)/1024.0)
	}
}
