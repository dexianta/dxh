package tui

import (
	"image"
	"image/color"
	"strconv"

	"github.com/dexianta/dxh/internal/pixel"
)

// HalfBlockCells converts a native 1×2-pixel-per-cell HDFrame (CellArtW=1, CellArtH=2,
// PixelScale=1) into a [rows][cols] grid of styled truecolor half-block cells (`▀`, `▄`, `█`).
//
// Why half-blocks are fast and keyboard-responsive in every terminal (including iTerm2 + tmux):
//   - Plain UTF-8 glyphs + standard 24-bit SGR (zero Kitty graphics, zero PNG/zlib encode,
//     zero base64/tmux DCS passthrough, zero combining diacritics, zero GPU texture uploads).
//   - On a typical 1:2 Retina terminal cell (e.g. 18×34 px), each half-block pixel is a crisp
//     ~1:1 square (18×17 px) with zero Braille gaps and zero linear-filter blur.
//   - Empty cells stay "" (plain space) and single-half cells omit background SGR so the
//     user's real terminal background shines through seamlessly (never drawing a dark box).
//   - Dual-color cells emit a single combined CSI sequence (`\x1b[38;2;...;48;2;...m▀\x1b[0m`)
//     so mergeSGRRuns collapses adjacent identical cells without ever bleeding background color.
func HalfBlockCells(f *pixel.HDFrame) [][]string {
	return HalfBlockCellsThemed(f, false)
}

// HalfBlockCellsThemed converts f into a [rows][cols] grid of styled half-block cells,
// adapting translucent glow attenuation for dark or light terminal backgrounds.
func HalfBlockCellsThemed(f *pixel.HDFrame, lightTheme bool) [][]string {
	if f == nil || f.FullCols <= 0 || f.FullRows <= 0 {
		return nil
	}
	flat := make([]string, f.FullRows*f.FullCols)
	cells := make([][]string, f.FullRows)
	for r := 0; r < f.FullRows; r++ {
		cells[r] = flat[r*f.FullCols : (r+1)*f.FullCols]
	}
	if f.Empty() {
		return cells
	}
	img := f.Image
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w <= 0 || h <= 0 {
		return cells
	}
	pix := img.Pix
	stride := img.Stride
	minAlpha := uint8(28)
	if lightTheme {
		minAlpha = 48
	}
	// Sample cell (bc, br) top and bottom sub-pixels cleanly (works for 1×2 native and scaled frames).
	cellW := max(1, w/max(1, f.BoxCols))
	cellH := max(2, h/max(1, f.BoxRows))
	midX := cellW / 2
	topYOff := cellH / 4
	botYOff := (cellH * 3) / 4

	var buf [64]byte
	for br := 0; br < f.BoxRows; br++ {
		sr := f.MinRow + br
		if sr < 0 || sr >= f.FullRows {
			continue
		}
		rowTop := min(h-1, br*cellH+topYOff) * stride
		rowBot := min(h-1, br*cellH+botYOff) * stride
		rowCells := cells[sr]
		topY := sr * 2
		botY := topY + 1
		for bc := 0; bc < f.BoxCols; bc++ {
			sc := f.MinCol + bc
			if sc < 0 || sc >= f.FullCols {
				continue
			}
			pxOff := min(w-1, bc*cellW+midX) * 4
			it := rowTop + pxOff
			ib := rowBot + pxOff
			at := pix[it+3]
			ab := pix[ib+3]
			if at < minAlpha && ab < minAlpha {
				continue
			}
			var top, bot hbPixel
			if at >= minAlpha {
				top = halfBlockResolve(color.NRGBA{R: pix[it], G: pix[it+1], B: pix[it+2], A: at}, sc, topY, lightTheme)
			}
			if ab >= minAlpha {
				bot = halfBlockResolve(color.NRGBA{R: pix[ib], G: pix[ib+1], B: pix[ib+2], A: ab}, sc, botY, lightTheme)
			}
			if !top.on && !bot.on {
				continue
			}
			rowCells[sc] = formatHalfBlockCell(buf[:0], top, bot)
		}
	}
	return cells
}

// HalfBlockRenderImage renders a visual PNG preview of how HalfBlockCells looks on a terminal
// background (each half-block pixel drawn as cellPxW × cellPxH/2 solid rectangle).
func HalfBlockRenderImage(f *pixel.HDFrame, bg color.RGBA, cellPxW, cellPxH int) *image.RGBA {
	return HalfBlockRenderImageThemed(f, bg, cellPxW, cellPxH, false)
}

// HalfBlockRenderImageThemed renders a visual PNG preview of HalfBlockCellsThemed.
func HalfBlockRenderImageThemed(f *pixel.HDFrame, bg color.RGBA, cellPxW, cellPxH int, lightTheme bool) *image.RGBA {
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
	if w <= 0 || h <= 0 {
		return out
	}
	pix := img.Pix
	stride := img.Stride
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
		rowTop := min(h-1, br*cellH+topYOff) * stride
		rowBot := min(h-1, br*cellH+botYOff) * stride
		topY := (f.MinRow + br) * 2
		botY := topY + 1
		for bc := 0; bc < f.BoxCols; bc++ {
			pxOff := min(w-1, bc*cellW+midX) * 4
			it := rowTop + pxOff
			ib := rowBot + pxOff
			if top, ok := halfBlockColor(color.NRGBA{R: pix[it], G: pix[it+1], B: pix[it+2], A: pix[it+3]}, f.MinCol+bc, topY, lightTheme); ok {
				fill(bc*cellPxW, br*cellPxH, cellPxW, halfH, top)
			}
			if bot, ok := halfBlockColor(color.NRGBA{R: pix[ib], G: pix[ib+1], B: pix[ib+2], A: pix[ib+3]}, f.MinCol+bc, botY, lightTheme); ok {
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
func halfBlockResolve(c color.NRGBA, x, y int, lightTheme bool) hbPixel {
	minAlpha := uint8(28)
	if lightTheme {
		minAlpha = 48
	}
	if c.A < minAlpha {
		return hbPixel{}
	}
	if c.A >= 235 {
		return hbPixel{on: true, r: c.R, g: c.G, b: c.B}
	}
	// Translucent pixel (glow/star/dust): ordered Bayer dither based on alpha.
	thr := (hbBayer4[y&3][x&3] + 1) * 16 // 16..256
	if int(c.A) < thr {
		return hbPixel{}
	}
	if lightTheme {
		// On light terminals, keep translucent glow crisp rather than darkening it toward soot.
		return hbPixel{on: true, r: c.R, g: c.G, b: c.B}
	}
	// On dark terminals, gently dim surviving sparse glow pixels so halos read as subtle atmosphere.
	scale := 0.45 + 0.55*(float64(c.A)/255.0)
	return hbPixel{
		on: true,
		r:  uint8(float64(c.R)*scale + 0.5),
		g:  uint8(float64(c.G)*scale + 0.5),
		b:  uint8(float64(c.B)*scale + 0.5),
	}
}

func halfBlockColor(c color.NRGBA, x, y int, lightTheme bool) (color.RGBA, bool) {
	p := halfBlockResolve(c, x, y, lightTheme)
	if !p.on {
		return color.RGBA{}, false
	}
	return color.RGBA{R: p.r, G: p.g, B: p.b, A: 255}, true
}

func appendRGBParams(b []byte, prefix string, r, g, bVal uint8) []byte {
	b = append(b, prefix...)
	b = strconv.AppendInt(b, int64(r), 10)
	b = append(b, ';')
	b = strconv.AppendInt(b, int64(g), 10)
	b = append(b, ';')
	return strconv.AppendInt(b, int64(bVal), 10)
}

func formatHalfBlockCell(buf []byte, top, bot hbPixel) string {
	switch {
	case !top.on && !bot.on:
		return ""
	case top.on && !bot.on:
		buf = appendRGBParams(buf, "\x1b[38;2;", top.r, top.g, top.b)
		buf = append(buf, "m▀\x1b[0m"...)
		return string(buf)
	case !top.on && bot.on:
		buf = appendRGBParams(buf, "\x1b[38;2;", bot.r, bot.g, bot.b)
		buf = append(buf, "m▄\x1b[0m"...)
		return string(buf)
	case top.r == bot.r && top.g == bot.g && top.b == bot.b:
		buf = appendRGBParams(buf, "\x1b[38;2;", top.r, top.g, top.b)
		buf = append(buf, "m█\x1b[0m"...)
		return string(buf)
	default:
		// Combined single SGR lets mergeSGRRuns collapse identical adjacent dual-color cells
		// while preserving \x1b[0m before transparent/different cells so backgrounds never bleed.
		buf = appendRGBParams(buf, "\x1b[38;2;", top.r, top.g, top.b)
		buf = appendRGBParams(buf, ";48;2;", bot.r, bot.g, bot.b)
		buf = append(buf, "m▀\x1b[0m"...)
		return string(buf)
	}
}
