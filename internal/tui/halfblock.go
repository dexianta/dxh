package tui

import (
	"fmt"
	"image"
	"image/color"

	"github.com/dexianta/dxh/internal/pixel"
)

// HalfBlockCells converts a native 1×2-pixel-per-cell HDFrame (CellArtW=1, CellArtH=2,
// PixelScale=1) into a [rows][cols] grid of styled truecolor half-block cells (`▀`, `▄`, `█`).
//
// Why half-blocks are nearly zero CPU:
//   - Plain UTF-8 glyphs + standard 24-bit SGR (no PNG/zlib encode, no base64, no tmux DCS
//     passthrough, no combining diacritics, no Metal GPU texture uploads in iTerm2).
//   - On an 18×34 Retina font cell, each half-block pixel is 18×17 physical pixels —
//     an almost exact 1:1 square chunky pixel with zero Braille gaps.
//   - Empty cells stay "" (plain space) and single-half cells omit background SGR so the
//     user's real terminal background shines through seamlessly (never drawing a dark box).
func HalfBlockCells(f *pixel.HDFrame) [][]string {
	if f == nil || f.FullCols <= 0 || f.FullRows <= 0 {
		return nil
	}
	cells := make([][]string, f.FullRows)
	for r := 0; r < f.FullRows; r++ {
		cells[r] = make([]string, f.FullCols)
	}
	if f.Empty() {
		return cells
	}
	img := f.Image
	w, h := img.Rect.Dx(), img.Rect.Dy()
	// Sample cell (bc, br) top and bottom sub-pixels cleanly (works for 1×2 native and scaled frames).
	cellW := max(1, w/max(1, f.BoxCols))
	cellH := max(2, h/max(1, f.BoxRows))
	midX := cellW / 2
	topYOff := cellH / 4
	botYOff := (cellH * 3) / 4

	for br := 0; br < f.BoxRows; br++ {
		sr := f.MinRow + br
		if sr < 0 || sr >= f.FullRows {
			continue
		}
		pyTop := min(h-1, br*cellH+topYOff)
		pyBot := min(h-1, br*cellH+botYOff)
		for bc := 0; bc < f.BoxCols; bc++ {
			sc := f.MinCol + bc
			if sc < 0 || sc >= f.FullCols {
				continue
			}
			px := min(w-1, bc*cellW+midX)
			top := halfBlockResolve(img.NRGBAAt(px, pyTop), sc, sr*2)
			bot := halfBlockResolve(img.NRGBAAt(px, pyBot), sc, sr*2+1)
			cells[sr][sc] = formatHalfBlockCell(top, bot)
		}
	}
	return cells
}

// HalfBlockRenderImage renders a visual PNG mockup of how HalfBlockCells looks on a terminal
// background (each half-block pixel drawn as cellPxW × cellPxH/2 solid rectangle).
func HalfBlockRenderImage(f *pixel.HDFrame, bg color.RGBA, cellPxW, cellPxH int) *image.RGBA {
	if f == nil || f.Empty() {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	if cellPxW < 2 {
		cellPxW = 8
	}
	if cellPxH < 4 {
		cellPxH = 16
	}
	halfH := cellPxH / 2
	out := image.NewRGBA(image.Rect(0, 0, f.BoxCols*cellPxW, f.BoxRows*cellPxH))
	for y := 0; y < out.Rect.Dy(); y++ {
		for x := 0; x < out.Rect.Dx(); x++ {
			out.SetRGBA(x, y, bg)
		}
	}
	img := f.Image
	w, h := img.Rect.Dx(), img.Rect.Dy()
	cellW := max(1, w/max(1, f.BoxCols))
	cellH := max(2, h/max(1, f.BoxRows))
	midX := cellW / 2
	topYOff := cellH / 4
	botYOff := (cellH * 3) / 4

	fill := func(x0, y0, rw, rh int, c color.RGBA) {
		for dy := 0; dy < rh; dy++ {
			for dx := 0; dx < rw; dx++ {
				out.SetRGBA(x0+dx, y0+dy, c)
			}
		}
	}
	for br := 0; br < f.BoxRows; br++ {
		pyTop := min(h-1, br*cellH+topYOff)
		pyBot := min(h-1, br*cellH+botYOff)
		for bc := 0; bc < f.BoxCols; bc++ {
			px := min(w-1, bc*cellW+midX)
			if top, ok := halfBlockColor(img.NRGBAAt(px, pyTop), f.MinCol+bc, (f.MinRow+br)*2); ok {
				fill(bc*cellPxW, br*cellPxH, cellPxW, halfH, top)
			}
			if bot, ok := halfBlockColor(img.NRGBAAt(px, pyBot), f.MinCol+bc, (f.MinRow+br)*2+1); ok {
				fill(bc*cellPxW, br*cellPxH+halfH, cellPxW, cellPxH-halfH, bot)
			}
		}
	}
	return out
}

var hbBayer4 = [4][4]int{
	{0, 8, 2, 10},
	{12, 4, 14, 6},
	{3, 11, 1, 9},
	{15, 7, 13, 5},
}

type hbPixel struct {
	on      bool
	r, g, b uint8
}

// halfBlockResolve converts a straight-RGBA pixel into an opaque terminal colour or
// transparent skip, using 4×4 ordered Bayer dithering on translucent glow pixels so
// soft halos never turn into harsh opaque boxes on the terminal background.
func halfBlockResolve(c color.NRGBA, x, y int) hbPixel {
	if c.A < 28 {
		return hbPixel{}
	}
	if c.A >= 235 {
		return hbPixel{on: true, r: c.R, g: c.G, b: c.B}
	}
	// Translucent pixel (glow/star/dust): ordered Bayer dither based on alpha, and gently
	// dim luminance so surviving sparse glow pixels read as subtle atmosphere.
	thr := (hbBayer4[y&3][x&3] + 1) * 16 // 16..256
	if int(c.A) < thr {
		return hbPixel{}
	}
	scale := 0.45 + 0.55*(float64(c.A)/255.0)
	return hbPixel{
		on: true,
		r:  uint8(float64(c.R)*scale + 0.5),
		g:  uint8(float64(c.G)*scale + 0.5),
		b:  uint8(float64(c.B)*scale + 0.5),
	}
}

func halfBlockColor(c color.NRGBA, x, y int) (color.RGBA, bool) {
	p := halfBlockResolve(c, x, y)
	if !p.on {
		return color.RGBA{}, false
	}
	return color.RGBA{R: p.r, G: p.g, B: p.b, A: 255}, true
}

func formatHalfBlockCell(top, bot hbPixel) string {
	switch {
	case !top.on && !bot.on:
		return ""
	case top.on && !bot.on:
		return fmt.Sprintf("\x1b[38;2;%d;%d;%dm▀\x1b[0m", top.r, top.g, top.b)
	case !top.on && bot.on:
		return fmt.Sprintf("\x1b[38;2;%d;%d;%dm▄\x1b[0m", bot.r, bot.g, bot.b)
	case top.r == bot.r && top.g == bot.g && top.b == bot.b:
		return fmt.Sprintf("\x1b[38;2;%d;%d;%dm█\x1b[0m", top.r, top.g, top.b)
	default:
		return fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀\x1b[0m", top.r, top.g, top.b, bot.r, bot.g, bot.b)
	}
}
