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

func TestPixelHalfBlockAutoAndModeRouting(t *testing.T) {
	var m Model
	// Default ("auto"): halfblock for blackhole & embers, braille for classic scenes.
	m.pixelRenderMode = ""
	m.pixelScene = pixel.SceneHole
	if !m.pixelHalfBlockActive() {
		t.Fatalf("auto mode should enable halfblock for blackhole")
	}
	m.pixelScene = pixel.SceneEmbers
	if !m.pixelHalfBlockActive() {
		t.Fatalf("auto mode should enable halfblock for embers")
	}
	m.pixelScene = pixel.SceneRain
	if m.pixelHalfBlockActive() {
		t.Fatalf("auto mode should keep braille for rain")
	}

	// Explicit halfblock forces every scene to halfblock; legacy "hd" normalizes to halfblock.
	m.pixelRenderMode = normalizePixelRenderMode("hd")
	if m.pixelRenderMode != "halfblock" {
		t.Fatalf("legacy hd mode should normalize to halfblock, got %q", m.pixelRenderMode)
	}
	if !m.pixelHalfBlockActive() {
		t.Fatalf("halfblock mode should enable halfblock for rain")
	}

	// Explicit braille disables halfblock everywhere.
	m.pixelRenderMode = normalizePixelRenderMode("braille")
	m.pixelScene = pixel.SceneHole
	if m.pixelHalfBlockActive() {
		t.Fatalf("braille mode should disable halfblock for blackhole")
	}
}

func TestHalfBlock327x95PerfAndZeroGraphics(t *testing.T) {
	const cols, rows = 327, 95
	an := pixel.NewAnchor(218*2, 44*4, 105*2, 2*4, 87*4, 2*4, 87*4)
	for _, sc := range []pixel.Scene{pixel.SceneHole, pixel.SceneEmbers, pixel.SceneTrain} {
		var mo pixel.Motion
		mo.Seed = 7
		mo.Step(sc, true)
		t0 := time.Now()
		f := mo.FrameHD(sc, cols, rows, an, pixel.HDOptions{
			HalfBlock:  true,
			CropTop:    2,
			CropBottom: 87,
			HeroHex:    "#D97757",
			ForceCat:   true,
		})
		cells := HalfBlockCells(f)
		dt := time.Since(t0)
		if f.Empty() {
			t.Fatalf("327x95 halfblock %s produced empty frame", sc)
		}
		nonEmpty := 0
		totalBytes := 0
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
		if nonEmpty == 0 {
			t.Fatalf("327x95 halfblock %s produced zero cells", sc)
		}
		t.Logf("327x95 halfblock %-9s: %v  cells=%d  merged_bytes=%d KB  box=%dx%d",
			sc, dt.Round(time.Microsecond), nonEmpty, totalBytes/1024, f.BoxCols, f.BoxRows)
	}
}
