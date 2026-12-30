package pixel

import (
	"image"
	"math"
	"strconv"
)

// HDOptions controls high-resolution straight-RGBA pixel-art rendering.
type HDOptions struct {
	// ArtScale is logical art pixels per Braille dot (used when CellArtW/CellArtH are 0).
	// 2 (default) gives 4×8 square logical art pixels per terminal cell (4× Braille density + full per-pixel RGBA).
	// 1 gives 2×4 per cell; 3 gives 6×12 per cell.
	ArtScale int
	// PixelScale is the integer nearest-neighbor upscale multiplier applied to the logical art canvas
	// before output (default 2 -> crisp sharp pixel edges on Retina GPU renderers).
	PixelScale int
	// CellPxW and CellPxH are the real terminal cell dimensions in pixels (from TIOCGWINSZ, e.g. 18×34).
	// When ExactRetina is true and CellPxW/CellPxH are set, the canvas renders at an exact integer
	// divisor of the physical cell (e.g. 9×17 for 18×34 = exact 2×2 Retina device pixels per art pixel)
	// with zero fractional GPU scaling.
	CellPxW, CellPxH int
	// ExactRetina switches from chunky retro 4×8 (×2 NN) pixels to exact 1/2-cell Retina pixels (e.g. 9×17 on 18×34).
	ExactRetina bool
	// CellAspect is cell height / cell width (default 2.05, or CellPxH/CellPxW when known).
	CellAspect float64
	// MaxRawBytes caps uncompressed RGBA bytes of the emitted HDFrame.Image (default 6 MiB)
	// so large monitors stay fast to zlib-compress and inflate in the terminal.
	MaxRawBytes int
	// CropTop and CropBottom restrict the emitted bounding box to terminal rows [CropTop, CropBottom]
	// inclusive. When both are 0, the full [0, rows-1] range is considered.
	CropTop, CropBottom int
	// Mono renders in atmospheric greys with HeroHex accent (matching /pixel mono).
	Mono bool
	// LightTheme adapts contrast and shadows for light terminal backgrounds.
	LightTheme bool
	// HeroHex is the harness accent colour (e.g. "#58A6FF").
	HeroHex string
	// ForceCat forces the visiting campfire cat to appear immediately in embers (used by demos/previews).
	ForceCat bool
}

// HDFrame holds one HD pixel-art frame cropped to the tight cell-aligned bounding box of lit pixels.
type HDFrame struct {
	FullCols, FullRows int
	MinCol, MinRow     int
	BoxCols, BoxRows   int
	// CellArtW and CellArtH are the logical art pixels per cell used to render this frame.
	CellArtW, CellArtH int
	// PixelScale is the integer nearest-neighbor upscale multiplier applied to Image.
	PixelScale int
	// CellLit is row-major (BoxRows × BoxCols): true when the cell contains at least one visible pixel.
	CellLit []bool
	// Image is straight non-premultiplied RGBA (*image.NRGBA) for Kitty f=32 / PNG output.
	Image *image.NRGBA
}

// Empty reports whether the frame has no visible pixels.
func (f *HDFrame) Empty() bool {
	return f == nil || f.Image == nil || f.BoxCols <= 0 || f.BoxRows <= 0
}

type rgb struct{ r, g, b uint8 }
type rgba struct{ r, g, b, a uint8 }

func hexToRGB(hex string) (rgb, bool) {
	if len(hex) != 7 || hex[0] != '#' {
		return rgb{}, false
	}
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return rgb{}, false
	}
	return rgb{uint8(v >> 16), uint8(v >> 8), uint8(v)}, true
}

func (c rgb) scale(f float64) rgb {
	return rgb{
		r: clampU8(float64(c.r) * f),
		g: clampU8(float64(c.g) * f),
		b: clampU8(float64(c.b) * f),
	}
}

func lerpRGB(a, b rgb, t float64) rgb {
	t = clampF(t, 0, 1)
	return rgb{
		r: uint8(float64(a.r) + (float64(b.r)-float64(a.r))*t + 0.5),
		g: uint8(float64(a.g) + (float64(b.g)-float64(a.g))*t + 0.5),
		b: uint8(float64(a.b) + (float64(b.b)-float64(a.b))*t + 0.5),
	}
}

// rampPick selects a colour from a curated pixel-art palette ramp using 4×4 ordered Bayer dithering,
// giving crisp pixel-art shading transitions rather than blurry gradients.
func rampPick(ramp []rgb, t float64, x, y int) rgb {
	n := len(ramp)
	if n == 0 {
		return rgb{}
	}
	if n == 1 || t <= 0 {
		return ramp[0]
	}
	if t >= 1 {
		return ramp[n-1]
	}
	v := t * float64(n-1)
	i := int(v)
	if i >= n-1 {
		return ramp[n-1]
	}
	frac := v - float64(i)
	if frac > (bayer4[wrapMod(y, 4)][wrapMod(x, 4)]+0.5)/16.0 {
		return ramp[i+1]
	}
	return ramp[i]
}

// bayerPass reports whether pixel (x, y) passes a 4×4 ordered Bayer threshold for density in [0, 1].
func bayerPass(x, y int, density float64) bool {
	if density <= 0 {
		return false
	}
	if density >= 1 {
		return true
	}
	return density > (bayer4[wrapMod(y, 4)][wrapMod(x, 4)]+0.5)/16.0
}

// RGBACanvas is a scene-independent, straight-RGBA logical pixel-art drawing surface
// with transparent background (alpha = 0). Any pixel scene can draw directly onto it
// and convert to a cropped, nearest-neighbor-scaled HDFrame via ToHDFrame.
type RGBACanvas struct {
	w, h int
	pix  []uint8 // 4 bytes/pixel: R, G, B, A (non-premultiplied)
}

// rgbaCanvas is an internal alias kept for concise scene code.
type rgbaCanvas = RGBACanvas

// NewRGBACanvas creates a transparent straight-RGBA pixel canvas of width w and height h.
func NewRGBACanvas(w, h int) *RGBACanvas {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return &RGBACanvas{w: w, h: h, pix: make([]uint8, w*h*4)}
}

func newRGBACanvas(w, h int) *rgbaCanvas { return NewRGBACanvas(w, h) }

// Width returns the canvas width in logical art pixels.
func (c *RGBACanvas) Width() int { return c.w }

// Height returns the canvas height in logical art pixels.
func (c *RGBACanvas) Height() int { return c.h }

// Set writes a straight RGBA pixel directly at (x, y), ignoring out-of-bounds coordinates.
func (c *RGBACanvas) Set(x, y int, r, g, b, a uint8) {
	c.set(x, y, rgba{r: r, g: g, b: b, a: a})
}

// SetOpaque writes an opaque (alpha = 255) RGB pixel at (x, y).
func (c *RGBACanvas) SetOpaque(x, y int, r, g, b uint8) {
	c.setOpaque(x, y, rgb{r: r, g: g, b: b})
}

// Blend composites straight RGBA over the existing pixel at (x, y) using source-over alpha.
func (c *RGBACanvas) Blend(x, y int, r, g, b, a uint8) {
	c.blend(x, y, rgba{r: r, g: g, b: b, a: a})
}

// AddGlow adds translucent luminous glow at (x, y).
func (c *RGBACanvas) AddGlow(x, y int, r, g, b, alpha uint8) {
	c.addGlow(x, y, rgb{r: r, g: g, b: b}, alpha)
}

// FillRect fills the inclusive rectangle [x0..x1, y0..y1] with straight RGBA.
func (c *RGBACanvas) FillRect(x0, y0, x1, y1 int, r, g, b, a uint8) {
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 >= c.w {
		x1 = c.w - 1
	}
	if y1 >= c.h {
		y1 = c.h - 1
	}
	col := rgba{r: r, g: g, b: b, a: a}
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			c.set(x, y, col)
		}
	}
}

// AlphaAt returns the alpha channel at (x, y), or 0 when out of bounds.
func (c *RGBACanvas) AlphaAt(x, y int) uint8 { return c.alphaAt(x, y) }

func (c *RGBACanvas) set(x, y int, col rgba) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	i := (y*c.w + x) * 4
	c.pix[i] = col.r
	c.pix[i+1] = col.g
	c.pix[i+2] = col.b
	c.pix[i+3] = col.a
}

func (c *RGBACanvas) setOpaque(x, y int, col rgb) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	i := (y*c.w + x) * 4
	c.pix[i] = col.r
	c.pix[i+1] = col.g
	c.pix[i+2] = col.b
	c.pix[i+3] = 255
}

func (c *RGBACanvas) alphaAt(x, y int) uint8 {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return 0
	}
	return c.pix[(y*c.w+x)*4+3]
}

// blend composites straight RGBA src over dst using Porter-Duff source-over.
func (c *RGBACanvas) blend(x, y int, src rgba) {
	if src.a == 0 || x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	i := (y*c.w + x) * 4
	if src.a == 255 || c.pix[i+3] == 0 {
		c.pix[i] = src.r
		c.pix[i+1] = src.g
		c.pix[i+2] = src.b
		c.pix[i+3] = src.a
		return
	}
	sa := float64(src.a) / 255.0
	da := float64(c.pix[i+3]) / 255.0
	outA := sa + da*(1-sa)
	if outA <= 0 {
		return
	}
	inv := 1.0 / outA
	da1 := da * (1 - sa)
	c.pix[i] = clampU8((float64(src.r)*sa + float64(c.pix[i])*da1) * inv)
	c.pix[i+1] = clampU8((float64(src.g)*sa + float64(c.pix[i+1])*da1) * inv)
	c.pix[i+2] = clampU8((float64(src.b)*sa + float64(c.pix[i+2])*da1) * inv)
	c.pix[i+3] = clampU8(outA * 255.0)
}

// addGlow adds subtle luminous pixel-art glow on top of existing pixels or transparent space.
func (c *RGBACanvas) addGlow(x, y int, col rgb, alpha uint8) {
	if alpha == 0 || x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	i := (y*c.w + x) * 4
	da := c.pix[i+3]
	if da == 0 {
		c.pix[i] = col.r
		c.pix[i+1] = col.g
		c.pix[i+2] = col.b
		c.pix[i+3] = alpha
		return
	}
	f := float64(alpha) / 255.0
	if da == 255 {
		c.pix[i] = clampU8(float64(c.pix[i]) + float64(col.r)*f)
		c.pix[i+1] = clampU8(float64(c.pix[i+1]) + float64(col.g)*f)
		c.pix[i+2] = clampU8(float64(c.pix[i+2]) + float64(col.b)*f)
		return
	}
	df := float64(da) / 255.0
	outA := math.Min(1.0, df+f*(1.0-df*0.45))
	if outA <= 0 {
		return
	}
	r := math.Min(255, (float64(c.pix[i])*df+float64(col.r)*f)/outA)
	g := math.Min(255, (float64(c.pix[i+1])*df+float64(col.g)*f)/outA)
	b := math.Min(255, (float64(c.pix[i+2])*df+float64(col.b)*f)/outA)
	c.pix[i] = clampU8(r)
	c.pix[i+1] = clampU8(g)
	c.pix[i+2] = clampU8(b)
	c.pix[i+3] = clampU8(outA * 255.0)
}

// addGlowDisc paints a crisp pixel-art radial halo (quantized Bayer-dithered falloff).
func (c *RGBACanvas) addGlowDisc(cx, cy, rx, ry float64, col rgb, maxAlpha uint8) {
	if rx <= 0 || ry <= 0 || maxAlpha == 0 {
		return
	}
	x0 := max(0, int(math.Floor(cx-rx)))
	x1 := min(c.w-1, int(math.Ceil(cx+rx)))
	y0 := max(0, int(math.Floor(cy-ry)))
	y1 := min(c.h-1, int(math.Ceil(cy+ry)))
	for y := y0; y <= y1; y++ {
		dy := (float64(y) + 0.5 - cy) / ry
		dy2 := dy * dy
		if dy2 >= 1 {
			continue
		}
		for x := x0; x <= x1; x++ {
			dx := (float64(x) + 0.5 - cx) / rx
			d2 := dx*dx + dy2
			if d2 >= 1 {
				continue
			}
			f := 1.0 - math.Sqrt(d2)
			f = f * f
			steps := f * 6.0
			lvl := math.Floor(steps)
			if steps-lvl > (bayer4[wrapMod(y, 4)][wrapMod(x, 4)]+0.5)/16.0 {
				lvl++
			}
			a := clampU8(float64(maxAlpha) * (lvl / 6.0))
			if a > 0 {
				c.addGlow(x, y, col, a)
			}
		}
	}
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

// applyPostTheme adjusts the logical canvas for mono or light terminal themes.
func (c *RGBACanvas) applyPostTheme(opt HDOptions) {
	if !opt.Mono && !opt.LightTheme {
		return
	}
	hero, ok := hexToRGB(opt.HeroHex)
	if !ok {
		hero = rgb{0x58, 0xA6, 0xFF}
	}
	for i := 0; i < len(c.pix); i += 4 {
		a := c.pix[i+3]
		if a == 0 {
			continue
		}
		r, g, b := float64(c.pix[i]), float64(c.pix[i+1]), float64(c.pix[i+2])
		if opt.Mono {
			lum := 0.299*r + 0.587*g + 0.114*b
			if lum > 205 {
				t := clampF((lum-205)/50.0, 0, 1) * 0.55
				r = lum*(1-t) + float64(hero.r)*t
				g = lum*(1-t) + float64(hero.g)*t
				b = lum*(1-t) + float64(hero.b)*t
			} else {
				r, g, b = lum, lum, lum
			}
		}
		if opt.LightTheme {
			r *= 0.68
			g *= 0.68
			b *= 0.68
		}
		c.pix[i] = clampU8(r)
		c.pix[i+1] = clampU8(g)
		c.pix[i+2] = clampU8(b)
	}
}

// ToHDFrame crops the logical canvas to the tight cell-aligned bounding box inside [cropTop..cropBottom]
// and performs crisp integer nearest-neighbor upscaling by pixelScale (automatically stepping pixelScale
// down if raw uncompressed RGBA would exceed maxRawBytes).
func (c *RGBACanvas) ToHDFrame(cols, rows, cellW, cellH, pixelScale, cropTop, cropBottom, maxRawBytes int) *HDFrame {
	if cols <= 0 || rows <= 0 || cellW <= 0 || cellH <= 0 {
		return &HDFrame{FullCols: cols, FullRows: rows}
	}
	if pixelScale < 1 {
		pixelScale = 1
	}
	if cropTop < 0 {
		cropTop = 0
	}
	if cropBottom <= 0 || cropBottom >= rows {
		cropBottom = rows - 1
	}
	if cropTop > cropBottom {
		return &HDFrame{FullCols: cols, FullRows: rows}
	}

	minCol, maxCol := cols, -1
	minRow, maxRow := rows, -1
	litFull := make([]bool, cols*rows)
	for row := cropTop; row <= cropBottom; row++ {
		y0 := row * cellH
		y1 := min(c.h, y0+cellH)
		for col := 0; col < cols; col++ {
			x0 := col * cellW
			x1 := min(c.w, x0+cellW)
			lit := false
		cellLoop:
			for y := y0; y < y1; y++ {
				base := y * c.w * 4
				for x := x0; x < x1; x++ {
					if c.pix[base+x*4+3] != 0 {
						lit = true
						break cellLoop
					}
				}
			}
			if lit {
				litFull[row*cols+col] = true
				if col < minCol {
					minCol = col
				}
				if col > maxCol {
					maxCol = col
				}
				if row < minRow {
					minRow = row
				}
				if row > maxRow {
					maxRow = row
				}
			}
		}
	}
	if maxCol < minCol || maxRow < minRow {
		return &HDFrame{FullCols: cols, FullRows: rows}
	}

	// Kitty Unicode placeholder diacritics cover indices 0..296 (297 cells).
	const maxPlaceholderDim = 296
	if maxCol-minCol+1 > maxPlaceholderDim {
		// Keep centered around the lit span if a huge monitor exceeds 296 cols.
		excess := (maxCol - minCol + 1) - maxPlaceholderDim
		minCol += excess / 2
		maxCol = minCol + maxPlaceholderDim - 1
	}
	if maxRow-minRow+1 > maxPlaceholderDim {
		excess := (maxRow - minRow + 1) - maxPlaceholderDim
		minRow += excess / 2
		maxRow = minRow + maxPlaceholderDim - 1
	}

	boxCols := maxCol - minCol + 1
	boxRows := maxRow - minRow + 1
	cellLit := make([]bool, boxCols*boxRows)
	for r := 0; r < boxRows; r++ {
		srcRow := (minRow + r) * cols
		dstRow := r * boxCols
		for cl := 0; cl < boxCols; cl++ {
			cellLit[dstRow+cl] = litFull[srcRow+minCol+cl]
		}
	}

	srcX0 := minCol * cellW
	srcY0 := minRow * cellH
	srcW := boxCols * cellW
	srcH := boxRows * cellH

	// Step down pixelScale if uncompressed RGBA would exceed maxRawBytes (e.g. giant 327×95 displays).
	if maxRawBytes > 0 {
		for pixelScale > 1 && srcW*pixelScale*srcH*pixelScale*4 > maxRawBytes {
			pixelScale--
		}
	}

	dstW := srcW * pixelScale
	dstH := srcH * pixelScale
	img := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	dstPix := img.Pix
	dstStride := img.Stride

	if pixelScale == 1 {
		for sy := 0; sy < srcH; sy++ {
			y := srcY0 + sy
			if y >= c.h {
				break
			}
			srcOff := (y*c.w + srcX0) * 4
			copyLen := min(srcW, c.w-srcX0) * 4
			if copyLen > 0 {
				copy(dstPix[sy*dstStride:sy*dstStride+copyLen], c.pix[srcOff:srcOff+copyLen])
			}
		}
	} else {
		for sy := 0; sy < srcH; sy++ {
			y := srcY0 + sy
			if y >= c.h {
				break
			}
			srcRowOff := y * c.w * 4
			dy0 := sy * pixelScale
			firstDstRow := dy0 * dstStride
			for sx := 0; sx < srcW; sx++ {
				x := srcX0 + sx
				if x >= c.w {
					break
				}
				si := srcRowOff + x*4
				a := c.pix[si+3]
				if a == 0 {
					continue
				}
				r, g, b := c.pix[si], c.pix[si+1], c.pix[si+2]
				di := firstDstRow + sx*pixelScale*4
				for px := 0; px < pixelScale; px++ {
					dstPix[di] = r
					dstPix[di+1] = g
					dstPix[di+2] = b
					dstPix[di+3] = a
					di += 4
				}
			}
			srcLine := dstPix[firstDstRow : firstDstRow+dstW*4]
			for py := 1; py < pixelScale; py++ {
				rowOff := (dy0 + py) * dstStride
				copy(dstPix[rowOff:rowOff+dstW*4], srcLine)
			}
		}
	}

	return &HDFrame{
		FullCols:   cols,
		FullRows:   rows,
		MinCol:     minCol,
		MinRow:     minRow,
		BoxCols:    boxCols,
		BoxRows:    boxRows,
		CellArtW:   cellW,
		CellArtH:   cellH,
		PixelScale: pixelScale,
		CellLit:    cellLit,
		Image:      img,
	}
}

func (opt *HDOptions) resolveGrid() (cellW, cellH, pixelScale int, scaleX, scaleY float64) {
	if opt.ArtScale < 1 {
		opt.ArtScale = 2
	}
	if opt.ArtScale > 3 {
		opt.ArtScale = 3
	}
	if opt.PixelScale < 1 {
		opt.PixelScale = 2
	}
	if opt.PixelScale > 4 {
		opt.PixelScale = 4
	}
	if opt.CellPxW > 0 && opt.CellPxH > 0 {
		opt.CellAspect = float64(opt.CellPxH) / float64(opt.CellPxW)
	}
	if opt.CellAspect <= 0 {
		opt.CellAspect = 2.05
	}
	if opt.MaxRawBytes <= 0 {
		opt.MaxRawBytes = 6 << 20 // 6 MiB raw RGBA cap keeps zlib + iTerm2 decode snappy on huge screens
	}

	// ExactRetina: pick an exact integer divisor of the physical Retina cell (e.g. 18×34 -> 9×17,
	// so every art pixel maps to exact 2×2 physical pixels with zero fractional GPU blur).
	if opt.ExactRetina && opt.CellPxW >= 8 && opt.CellPxH >= 16 {
		div := 2
		if opt.CellPxW >= 24 && opt.CellPxH >= 48 {
			div = 3
		}
		if opt.CellPxW%div == 0 && opt.CellPxH%div == 0 {
			cw := opt.CellPxW / div
			ch := opt.CellPxH / div
			if cw >= 4 && ch >= 8 && cw <= 14 && ch <= 28 {
				return cw, ch, 1, float64(cw) / 2.0, float64(ch) / 4.0
			}
		}
	}

	cw := 2 * opt.ArtScale
	ch := 4 * opt.ArtScale
	return cw, ch, opt.PixelScale, float64(opt.ArtScale), float64(opt.ArtScale)
}

func scaleAnchorXY(an Anchor, sx, sy float64) Anchor {
	return Anchor{
		cx:         an.cx * sx,
		cy:         an.cy * sy,
		r:          an.r * sx,
		top:        an.top * sy,
		bottom:     an.bottom * sy,
		chatTop:    an.chatTop * sy,
		chatBottom: an.chatBottom * sy,
	}
}

// FrameHD renders one HD pixel-art frame of scene on a cols×rows terminal grid.
// Flagship scenes (blackhole, embers) render with bespoke high-resolution pixel-art pipelines;
// all other scenes automatically upgrade to per-pixel truecolor RGBA with crisp bloom.
func (mo *Motion) FrameHD(scene Scene, cols, rows int, an Anchor, opt HDOptions) *HDFrame {
	if cols <= 0 || rows <= 0 {
		return &HDFrame{FullCols: cols, FullRows: rows}
	}
	cellW, cellH, pixelScale, scaleX, scaleY := opt.resolveGrid()
	st := mo.state(scene)
	c := NewRGBACanvas(cols*cellW, rows*cellH)

	switch scene {
	case SceneHole:
		mo.holeHD.flares = mo.hole.flares
		mo.holeHD.cam = mo.hole.cam
		mo.holeHD.drawHD(c, an, st, mo.Tick, opt, scaleX, scaleY)
	case SceneEmbers:
		drawEmbersHD(c, an, st, opt, scaleX, scaleY)
	default:
		mo.drawGenericHD(c, scene, cols, rows, an, opt, cellW, cellH)
	}

	c.applyPostTheme(opt)
	return c.ToHDFrame(cols, rows, cellW, cellH, pixelScale, opt.CropTop, opt.CropBottom, opt.MaxRawBytes)
}

func (mo *Motion) drawGenericHD(dst *RGBACanvas, scene Scene, cols, rows int, an Anchor, opt HDOptions, cellW, cellH int) {
	dc := newDotCanvas(cols*2, rows*4)
	st := mo.state(scene)
	switch scene {
	case SceneIcefish:
		drawIcefishField(dc, an, st)
	case ScenePond:
		drawPondField(dc, an, st)
	case SceneShore:
		drawShoreField(dc, an, st)
	case SceneAurora:
		drawAuroraField(dc, an, st)
	case SceneRain:
		drawRainField(dc, an, st)
	case SceneFireflies:
		drawFirefliesField(dc, an, st)
	case SceneSnow:
		drawSnowField(dc, an, st)
	case SceneVending:
		drawVendingField(dc, an, st)
	case SceneTrain:
		drawTrainField(dc, an, st)
	case SceneSteam:
		drawSteamField(dc, an, st)
	case SceneAbyss:
		mo.bio.of(scene).draw(dc, an, st, mo.Tick)
	default:
		mo.hole.draw(dc, an, mo.state(SceneHole), mo.Tick)
	}

	heroRGB, ok := hexToRGB(opt.HeroHex)
	if !ok {
		heroRGB = rgb{0x58, 0xA6, 0xFF}
	}
	var matCache [matCount]rgb
	var matHas [matCount]bool
	resolveColor := func(ink uint8, m pixelMat) rgb {
		if m != matNone && m != matHero && int(m) < int(matCount) {
			if matHas[m] {
				return matCache[m]
			}
			if hex, ok := MatHex(m); ok {
				if c, ok2 := hexToRGB(hex); ok2 {
					matCache[m] = c
					matHas[m] = true
					return c
				}
			}
		}
		if ink == inkHero {
			return heroRGB
		}
		if hex, ok := InkHex(ink); ok {
			if c, ok2 := hexToRGB(hex); ok2 {
				return c
			}
		}
		return heroRGB
	}

	sx := float64(cellW) / 2.0
	sy := float64(cellH) / 4.0
	// Pass 1: subtle translucent glow halo around InkLight dots.
	for y := 0; y < dc.h; y++ {
		for x := 0; x < dc.w; x++ {
			k := dc.ink[y*dc.w+x]
			if k != inkLight {
				continue
			}
			col := resolveColor(k, dc.mat[y*dc.w+x])
			cx := (float64(x) + 0.5) * sx
			cy := (float64(y) + 0.5) * sy
			dst.addGlowDisc(cx, cy, sx*2.1, sy*2.1, col, 72)
		}
	}
	// Pass 2: crisp filled pixels for every lit dot (exact cell mapping).
	for y := 0; y < dc.h; y++ {
		y0 := int(math.Floor(float64(y) * sy))
		y1 := int(math.Floor(float64(y+1) * sy))
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < dc.w; x++ {
			k := dc.ink[y*dc.w+x]
			if k == inkNone {
				continue
			}
			col := resolveColor(k, dc.mat[y*dc.w+x])
			x0 := int(math.Floor(float64(x) * sx))
			x1 := int(math.Floor(float64(x+1) * sx))
			if x1 <= x0 {
				x1 = x0 + 1
			}
			for py := y0; py < y1; py++ {
				for px := x0; px < x1; px++ {
					dst.setOpaque(px, py, col)
				}
			}
		}
	}
}
