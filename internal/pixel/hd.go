package pixel

import (
	"image"
	"math"
	"strconv"
)

// HDOptions controls high-resolution straight-RGBA pixel-art rendering.
type HDOptions struct {
	// ArtScale is logical art pixels per Braille dot (used when neither ExactRetina nor FullRetina is set).
	// 2 (default) gives 4×8 square logical art pixels per terminal cell (4× Braille density + full per-pixel RGBA).
	// 1 gives 2×4 per cell; 3 gives 6×12 per cell.
	ArtScale int
	// PixelScale is the integer nearest-neighbor upscale multiplier applied to the logical art canvas
	// before output (default 2 -> crisp sharp pixel edges on Retina GPU renderers).
	PixelScale int
	// CellPxW and CellPxH are the real terminal cell dimensions in pixels (from TIOCGWINSZ, e.g. 18×34).
	CellPxW, CellPxH int
	// ExactRetina renders at 1/2 physical cell size (e.g. 9×17 on 18×34 cells, 1 art px = 2×2 Retina px).
	ExactRetina bool
	// FullRetina renders at 1:1 native physical cell size (e.g. 18×34 on 18×34 cells, zero GPU scaling).
	// Logical pixel-art is rendered at half-cell resolution and integer 2× nearest-neighbor upscaled to 1:1
	// physical device pixels so every pixel edge is razor-sharp with zero linear filtering blur.
	FullRetina bool
	// HalfBlock renders natively at 1×2 square truecolor pixels per terminal cell (for ▀/▄/█
	// text-grid rendering with zero Kitty graphics / GPU texture overhead).
	HalfBlock bool
	// Fine says the terminal can draw 2×3 blocks (sextants), so with HalfBlock the mixed scenes
	// (fine.go) come as those and braille dots.
	Fine bool
	// MaxBoxCols and MaxBoxRows optionally cap the rendered diorama window (in terminal cells)
	// centered on the anchor so Kitty HD stays lightweight even on 327×95 displays.
	MaxBoxCols, MaxBoxRows int
	// CellAspect is cell height / cell width (default 2.05, or CellPxH/CellPxW when known).
	CellAspect float64
	// MaxRawBytes caps uncompressed RGBA bytes of the emitted HDFrame.Image (default 6 MiB)
	// so large monitors (e.g. 327×95) stay fast to encode and inflate in the terminal.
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
	// Image is straight non-premultiplied RGBA (*image.NRGBA) for Kitty f=100 / f=32 output.
	Image *image.NRGBA
	// Fine: Image has 2×3 pixels a cell, and Dots (as CellLit) the braille that fills the cells
	// Image leaves empty.
	Fine bool
	Dots []DotCell
}

// Empty reports whether the frame has no visible pixels.
func (f *HDFrame) Empty() bool {
	return f == nil || f.Image == nil || f.BoxCols <= 0 || f.BoxRows <= 0
}

// hdScratch holds reusable per-Motion buffers so steady-state HD animation avoids
// multi-megabyte per-frame allocations on the UI goroutine.
type hdScratch struct {
	canvasPix []uint8
	imagePix  []uint8
	litFull   []bool
	logID     []uint8
	logCov    []float32
	dotInk    []uint8
	dotMat    []pixelMat
	lit       []litPx   // sprites waiting for light (flat.go)
	dist      []float32 // a sprite's distance from its edge
	glow      []float32 // light laid over the picture
	lift      []float32 // ripples on water (flat_ducks.go)
	dots      []DotCell
}

func reuseMats(buf []pixelMat, n int) []pixelMat {
	if cap(buf) < n {
		return make([]pixelMat, n)
	}
	out := buf[:n]
	clear(out)
	return out
}

func reuseFloats(buf []float32, n int) []float32 {
	if cap(buf) < n {
		return make([]float32, n)
	}
	out := buf[:n]
	clear(out)
	return out
}

func reuseBytes(buf []uint8, n int) []uint8 {
	if cap(buf) < n {
		return make([]uint8, n)
	}
	out := buf[:n]
	clear(out)
	return out
}

func reuseBools(buf []bool, n int) []bool {
	if cap(buf) < n {
		return make([]bool, n)
	}
	out := buf[:n]
	clear(out)
	return out
}

func reuseFloat32s(buf []float32, n int) []float32 {
	if cap(buf) < n {
		return make([]float32, n)
	}
	out := buf[:n]
	clear(out)
	return out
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

// shadePick is rampPick for the canvas's style: dithered between two steps, or, in flat art,
// whichever step is nearer (with a hint of dither right at the border between them).
func (c *RGBACanvas) shadePick(ramp []rgb, t float64, x, y int) rgb {
	if !c.flat || len(ramp) < 2 {
		return rampPick(ramp, t, x, y)
	}
	v := clampF(t, 0, 1)*float64(len(ramp)-1) + .16*(bayer(x, y)-.5)
	return ramp[int(clampF(math.Round(v), 0, float64(len(ramp)-1)))]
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
//
// Internally it supports a cropped backing window (ox, oy, bw, bh) inside logical
// dimensions (w, h) so full-screen scenes on 327×95 displays only allocate and scan
// the visible region.
type RGBACanvas struct {
	w, h   int     // logical full-screen dimensions
	ox, oy int     // backing window origin in logical pixels
	bw, bh int     // backing window dimensions
	pix    []uint8 // 4 bytes/pixel over [0..bw)×[0..bh): R, G, B, A (non-premultiplied)
	flat   bool    // half-block art: clean flat steps of colour, no dither

	dots    []DotCell // a mixed scene's braille, by terminal cell (nil: none)
	dotCols int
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
	return &RGBACanvas{w: w, h: h, bw: w, bh: h, pix: make([]uint8, w*h*4)}
}

func newWindowRGBACanvas(fullW, fullH, ox, oy, bw, bh int, scratch *hdScratch) *RGBACanvas {
	if fullW < 1 {
		fullW = 1
	}
	if fullH < 1 {
		fullH = 1
	}
	if ox < 0 {
		ox = 0
	}
	if oy < 0 {
		oy = 0
	}
	if bw < 1 {
		bw = 1
	}
	if bh < 1 {
		bh = 1
	}
	if ox+bw > fullW {
		bw = max(1, fullW-ox)
	}
	if oy+bh > fullH {
		bh = max(1, fullH-oy)
	}
	need := bw * bh * 4
	var pix []uint8
	if scratch != nil {
		scratch.canvasPix = reuseBytes(scratch.canvasPix, need)
		pix = scratch.canvasPix
	} else {
		pix = make([]uint8, need)
	}
	return &RGBACanvas{w: fullW, h: fullH, ox: ox, oy: oy, bw: bw, bh: bh, pix: pix}
}

// Width returns the canvas logical width in art pixels.
func (c *RGBACanvas) Width() int { return c.w }

// Height returns the canvas logical height in art pixels.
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
	if x0 < c.ox {
		x0 = c.ox
	}
	if y0 < c.oy {
		y0 = c.oy
	}
	if x1 >= c.ox+c.bw {
		x1 = c.ox + c.bw - 1
	}
	if y1 >= c.oy+c.bh {
		y1 = c.oy + c.bh - 1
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
	lx, ly := x-c.ox, y-c.oy
	if lx < 0 || ly < 0 || lx >= c.bw || ly >= c.bh {
		return
	}
	i := (ly*c.bw + lx) * 4
	c.pix[i] = col.r
	c.pix[i+1] = col.g
	c.pix[i+2] = col.b
	c.pix[i+3] = col.a
}

func (c *RGBACanvas) setOpaque(x, y int, col rgb) {
	lx, ly := x-c.ox, y-c.oy
	if lx < 0 || ly < 0 || lx >= c.bw || ly >= c.bh {
		return
	}
	i := (ly*c.bw + lx) * 4
	c.pix[i] = col.r
	c.pix[i+1] = col.g
	c.pix[i+2] = col.b
	c.pix[i+3] = 255
}

func (c *RGBACanvas) alphaAt(x, y int) uint8 {
	lx, ly := x-c.ox, y-c.oy
	if lx < 0 || ly < 0 || lx >= c.bw || ly >= c.bh {
		return 0
	}
	return c.pix[(ly*c.bw+lx)*4+3]
}

// blend composites straight RGBA src over dst using Porter-Duff source-over.
func (c *RGBACanvas) blend(x, y int, src rgba) {
	if src.a == 0 {
		return
	}
	lx, ly := x-c.ox, y-c.oy
	if lx < 0 || ly < 0 || lx >= c.bw || ly >= c.bh {
		return
	}
	i := (ly*c.bw + lx) * 4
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
	if alpha == 0 {
		return
	}
	lx, ly := x-c.ox, y-c.oy
	if lx < 0 || ly < 0 || lx >= c.bw || ly >= c.bh {
		return
	}
	i := (ly*c.bw + lx) * 4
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
	x0 := max(c.ox, int(math.Floor(cx-rx)))
	x1 := min(c.ox+c.bw-1, int(math.Ceil(cx+rx)))
	y0 := max(c.oy, int(math.Floor(cy-ry)))
	y1 := min(c.oy+c.bh-1, int(math.Ceil(cy+ry)))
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

// hush quiets a picture that lies behind a conversation: colours nearly grey, the warm lights
// keeping some of theirs, and everything drawn back towards the paper (its grey level), so the
// text stays the brightest thing on the screen. keep is how much of its colour it keeps at all.
func (c *RGBACanvas) hush(paper, keep float64) {
	for i := 0; i < len(c.pix); i += 4 {
		if c.pix[i+3] == 0 {
			continue
		}
		r, g, b := float64(c.pix[i]), float64(c.pix[i+1]), float64(c.pix[i+2])
		l := 0.3*r + 0.59*g + 0.11*b
		warm := clampF((r-b-20)/80, 0, 1)
		sat, k := keep*(0.55+0.25*warm), 0.36+0.1*warm+0.36*math.Abs(l-paper)/255
		for j, v := range [3]float64{r, g, b} {
			c.pix[i+j] = clampU8(paper + (l+(v-l)*sat-paper)*k)
		}
	}
}

// erase makes a pixel empty again.
func (c *RGBACanvas) erase(x, y int) {
	x, y = x-c.ox, y-c.oy
	if x >= 0 && y >= 0 && x < c.bw && y < c.bh {
		c.pix[(y*c.bw+x)*4+3] = 0
	}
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
		if c.pix[i+3] != 0 {
			q := opt.themed(rgb{c.pix[i], c.pix[i+1], c.pix[i+2]}, hero)
			c.pix[i], c.pix[i+1], c.pix[i+2] = q.r, q.g, q.b
		}
	}
	for i := range c.dots {
		if d := &c.dots[i]; d.Bits != 0 {
			q := opt.themed(rgb{d.R, d.G, d.B}, hero)
			d.R, d.G, d.B = q.r, q.g, q.b
		}
	}
}

// themed is colour q in a mono or light theme.
func (opt HDOptions) themed(q, hero rgb) rgb {
	r, g, b := float64(q.r), float64(q.g), float64(q.b)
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
		lum := 0.299*r + 0.587*g + 0.114*b
		if lum > 0 {
			maxC := math.Max(r, math.Max(g, b))
			minC := math.Min(r, math.Min(g, b))
			chroma := (maxC - minC) / 255.0
			u := lum / 255.0
			// Compress highlights so white/pale pixels remain crisp against light
			// terminal backgrounds, while keeping dark details uncrushed and
			// saturated hues (amber/gold/cyan) rich instead of turning muddy olive.
			hiDrop := u * u * (0.32 - 0.14*chroma)
			newLum := lum * (1.0 - hiDrop)
			satBoost := 1.0 + 0.45*u*(1.0-0.4*chroma)
			r = newLum + (r-lum)*satBoost
			g = newLum + (g-lum)*satBoost
			b = newLum + (b-lum)*satBoost
		}
	}
	return rgb{clampU8(r), clampU8(g), clampU8(b)}
}

// ToHDFrame crops the logical canvas to the tight cell-aligned bounding box inside [cropTop..cropBottom]
// and produces a straight-RGBA *image.NRGBA scaled by pixelScale, strictly honoring maxRawBytes
// (stepping pixelScale down first, and downsampling cleanly if pixelScale==1 still exceeds maxRawBytes).
func (c *RGBACanvas) ToHDFrame(cols, rows, cellW, cellH, pixelScale, cropTop, cropBottom, maxRawBytes int) *HDFrame {
	return c.toHDFrameWithScratch(cols, rows, cellW, cellH, pixelScale, cropTop, cropBottom, maxRawBytes, nil)
}

func (c *RGBACanvas) toHDFrameWithScratch(cols, rows, cellW, cellH, pixelScale, cropTop, cropBottom, maxRawBytes int, scratch *hdScratch) *HDFrame {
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

	// Only scan cells that intersect the backing window [c.ox..c.ox+c.bw, c.oy..c.oy+c.bh].
	scanCol0 := max(0, c.ox/cellW)
	scanCol1 := min(cols-1, (c.ox+c.bw-1)/cellW)
	scanRow0 := max(cropTop, c.oy/cellH)
	scanRow1 := min(cropBottom, (c.oy+c.bh-1)/cellH)
	if scanCol1 < scanCol0 || scanRow1 < scanRow0 {
		return &HDFrame{FullCols: cols, FullRows: rows}
	}

	var litFull []bool
	if scratch != nil {
		scratch.litFull = reuseBools(scratch.litFull, cols*rows)
		litFull = scratch.litFull
	} else {
		litFull = make([]bool, cols*rows)
	}

	minCol, maxCol := cols, -1
	minRow, maxRow := rows, -1
	winX1 := c.ox + c.bw
	winY1 := c.oy + c.bh
	for row := scanRow0; row <= scanRow1; row++ {
		y0 := max(c.oy, row*cellH)
		y1 := min(winY1, (row+1)*cellH)
		for col := scanCol0; col <= scanCol1; col++ {
			x0 := max(c.ox, col*cellW)
			x1 := min(winX1, (col+1)*cellW)
			lit := c.dots != nil && c.dots[row*cols+col].Bits != 0
		cellLoop:
			for y := y0; y < y1; y++ {
				base := (y - c.oy) * c.bw * 4
				for x := x0; x < x1; x++ {
					if c.pix[base+(x-c.ox)*4+3] != 0 {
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

	boxCols := maxCol - minCol + 1
	boxRows := maxRow - minRow + 1
	cellLit := make([]bool, boxCols*boxRows)
	var dots []DotCell
	if c.dots != nil {
		dots = make([]DotCell, boxCols*boxRows)
		for r := 0; r < boxRows; r++ {
			copy(dots[r*boxCols:(r+1)*boxCols], c.dots[(minRow+r)*cols+minCol:])
		}
	}
	for r := 0; r < boxRows; r++ {
		srcRow := (minRow + r) * cols
		dstRow := r * boxCols
		copy(cellLit[dstRow:dstRow+boxCols], litFull[srcRow+minCol:srcRow+minCol+boxCols])
	}

	srcX0 := minCol * cellW
	srcY0 := minRow * cellH
	srcW := boxCols * cellW
	srcH := boxRows * cellH

	// Strictly enforce maxRawBytes: step pixelScale down first; if pixelScale==1 still exceeds
	// maxRawBytes (e.g. full-screen 327×95 ExactRetina), compute an integer downsample stride.
	if maxRawBytes > 0 {
		for pixelScale > 1 && srcW*pixelScale*srcH*pixelScale*4 > maxRawBytes {
			pixelScale--
		}
	}
	down := 1
	if maxRawBytes > 0 && pixelScale == 1 && srcW*srcH*4 > maxRawBytes {
		for (srcW/down)*(srcH/down)*4 > maxRawBytes && down < 4 {
			down++
		}
	}

	dstW := max(1, (srcW*pixelScale)/down)
	dstH := max(1, (srcH*pixelScale)/down)
	var img *image.NRGBA
	if scratch != nil {
		scratch.imagePix = reuseBytes(scratch.imagePix, dstW*dstH*4)
		img = &image.NRGBA{Pix: scratch.imagePix, Stride: dstW * 4, Rect: image.Rect(0, 0, dstW, dstH)}
	} else {
		img = image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	}
	dstPix := img.Pix
	dstStride := img.Stride

	switch {
	case down > 1:
		// Nearest-point downsample preserving crisp pixel edges and non-transparent hits.
		for dy := 0; dy < dstH; dy++ {
			sy := srcY0 + dy*down
			if sy < c.oy || sy >= winY1 {
				continue
			}
			srcRowOff := (sy - c.oy) * c.bw * 4
			dstRowOff := dy * dstStride
			for dx := 0; dx < dstW; dx++ {
				sx := srcX0 + dx*down
				if sx < c.ox || sx >= winX1 {
					continue
				}
				si := srcRowOff + (sx-c.ox)*4
				a := c.pix[si+3]
				if a == 0 {
					// Check the adjacent pixel inside the down×down block so 1px stars/sparks aren't dropped.
					for by := 0; by < down && a == 0; by++ {
						ny := sy + by
						if ny < c.oy || ny >= winY1 {
							continue
						}
						rOff := (ny - c.oy) * c.bw * 4
						for bx := 0; bx < down; bx++ {
							nx := sx + bx
							if nx < c.ox || nx >= winX1 {
								continue
							}
							ni := rOff + (nx-c.ox)*4
							if c.pix[ni+3] > a {
								si = ni
								a = c.pix[ni+3]
								break
							}
						}
					}
					if a == 0 {
						continue
					}
				}
				di := dstRowOff + dx*4
				dstPix[di] = c.pix[si]
				dstPix[di+1] = c.pix[si+1]
				dstPix[di+2] = c.pix[si+2]
				dstPix[di+3] = a
			}
		}

	case pixelScale == 1:
		for sy := 0; sy < srcH; sy++ {
			y := srcY0 + sy
			if y < c.oy || y >= winY1 {
				continue
			}
			copyX0 := max(srcX0, c.ox)
			copyX1 := min(srcX0+srcW, winX1)
			if copyX1 <= copyX0 {
				continue
			}
			srcOff := ((y-c.oy)*c.bw + (copyX0 - c.ox)) * 4
			dstOff := sy*dstStride + (copyX0-srcX0)*4
			copy(dstPix[dstOff:dstOff+(copyX1-copyX0)*4], c.pix[srcOff:srcOff+(copyX1-copyX0)*4])
		}

	default:
		for sy := 0; sy < srcH; sy++ {
			y := srcY0 + sy
			if y < c.oy || y >= winY1 {
				continue
			}
			srcRowOff := (y - c.oy) * c.bw * 4
			dy0 := sy * pixelScale
			firstDstRow := dy0 * dstStride
			sxStart := max(0, c.ox-srcX0)
			sxEnd := min(srcW, winX1-srcX0)
			for sx := sxStart; sx < sxEnd; sx++ {
				x := srcX0 + sx
				si := srcRowOff + (x-c.ox)*4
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
		Fine:       c.dots != nil,
		Dots:       dots,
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
		opt.MaxRawBytes = 6 << 20 // 6 MiB raw RGBA cap keeps encode + terminal decode snappy on 327×95 displays
	}

	// HalfBlock: native 1×2 square pixels per terminal cell (0 Kitty overhead).
	if opt.HalfBlock {
		return 1, 2, 1, 0.5, 0.5
	}

	// FullRetina: 1/2-cell logical art upscaled 2× nearest-neighbor to exact 1:1 device pixels
	// (e.g. 9×17 logical -> 18×34 physical on Retina iTerm2), eliminating Metal linear filtering blur.
	if opt.FullRetina && opt.CellPxW >= 8 && opt.CellPxH >= 16 && opt.CellPxW%2 == 0 && opt.CellPxH%2 == 0 {
		cw := opt.CellPxW / 2
		ch := opt.CellPxH / 2
		if cw >= 4 && ch >= 8 && cw <= 14 && ch <= 28 {
			return cw, ch, 2, float64(cw) / 2.0, float64(ch) / 4.0
		}
	}

	// ExactRetina: 1/2-cell pixels at 1× (e.g. 9×17 on 18×34), crisp and lightweight.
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
		cards:      an.cards * sx,
		behind:     an.behind,
		chatBottom: an.chatBottom * sy,
	}
}

// FrameHD renders one HD pixel-art frame of scene on a cols×rows terminal grid.
// Flagship scenes (blackhole, embers) render with bespoke high-resolution pixel-art pipelines
// into a tightly windowed reusable buffer; all other scenes upgrade to per-pixel truecolor RGBA.
func (mo *Motion) FrameHD(scene Scene, cols, rows int, an Anchor, opt HDOptions) *HDFrame {
	if cols <= 0 || rows <= 0 {
		return &HDFrame{FullCols: cols, FullRows: rows}
	}
	cellW, cellH, pixelScale, scaleX, scaleY := opt.resolveGrid()
	fine := opt.HalfBlock && opt.Fine && fineScenes[scene]
	if fine {
		// Twice as many pixels across as half-blocks have, and half as many again down.
		cellW, cellH = fineW, fineH
		an = scaleAnchorXY(an, fineW, fineH/2.0)
	}
	cropTop, cropBottom := opt.CropTop, opt.CropBottom
	if cropTop < 0 {
		cropTop = 0
	}
	if cropBottom <= 0 || cropBottom >= rows {
		cropBottom = rows - 1
	}
	if cropTop > cropBottom {
		return &HDFrame{FullCols: cols, FullRows: rows}
	}

	// Determine the tight active cell window so we only allocate, clear, draw, and scan
	// the columns/rows that the scene can actually occupy (skips chat prose on 327×95 displays).
	winCol0, winCol1 := 0, cols-1
	winRow0, winRow1 := cropTop, cropBottom
	effAn := an
	if (scene == SceneHole && !fine || scene == SceneEmbers) && an.r >= 30 && an.cx > float64(cols)*1.1 {
		// Scene is anchored in the open side column beside chat prose.
		halfCols := int(math.Ceil(an.r/2.0/0.95)) + 6
		centerCol := int(math.Round(an.cx / 2.0))
		winCol0 = max(0, centerCol-halfCols)
		winCol1 = min(cols-1, centerCol+halfCols)
	}
	// Optional compact diorama cap (used by ultra-light Kitty HD so 327×95 displays stay tiny & fast).
	if opt.MaxBoxCols > 0 && winCol1-winCol0+1 > opt.MaxBoxCols {
		centerCol := int(math.Round(an.cx / 2.0))
		if centerCol < winCol0 || centerCol > winCol1 {
			centerCol = (winCol0 + winCol1) / 2
		}
		half := opt.MaxBoxCols / 2
		winCol0 = max(0, min(cols-opt.MaxBoxCols, centerCol-half))
		winCol1 = min(cols-1, winCol0+opt.MaxBoxCols-1)
		effAn.cx = float64(winCol0 + winCol1 + 1) // *2 / 2
		effAn.r = float64(winCol1-winCol0+1) * 0.95
	}
	if opt.MaxBoxRows > 0 && winRow1-winRow0+1 > opt.MaxBoxRows {
		centerRow := int(math.Round(an.cy / 4.0))
		if centerRow < winRow0 || centerRow > winRow1 {
			centerRow = (winRow0 + winRow1) / 2
		}
		half := opt.MaxBoxRows / 2
		winRow0 = max(cropTop, min(cropBottom-opt.MaxBoxRows+1, centerRow-half))
		winRow1 = min(cropBottom, winRow0+opt.MaxBoxRows-1)
		effAn.top = float64(winRow0) * 4
		effAn.bottom = float64(winRow1+1) * 4
		effAn.chatTop = effAn.top
		effAn.chatBottom = effAn.bottom
		effAn.cy = (effAn.top + effAn.bottom) / 2
	}

	// Cap (cellW, cellH) BEFORE drawing when the active viewport would exceed MaxRawBytes
	// so we never waste CPU drawing pixels only to downsample them afterwards (and keep
	// 1-pixel features like the black hole's photon ring intact without down=2 thinning).
	if !opt.HalfBlock && opt.MaxRawBytes > 0 {
		winCols := winCol1 - winCol0 + 1
		winRows := winRow1 - winRow0 + 1
		// Blackhole and embers occupy roughly ~60% of the open side column (elliptical crop);
		// full-width scenes occupy the entire viewport.
		fillFactor := 1.0
		if scene == SceneHole || scene == SceneEmbers {
			fillFactor = 0.62
		}
		estRaw := func(cw, ch, ps int) int {
			return int(float64(winCols*cw*ps*winRows*ch*ps*4) * fillFactor)
		}
		for pixelScale > 1 && estRaw(cellW, cellH, pixelScale) > opt.MaxRawBytes {
			pixelScale--
		}
		for estRaw(cellW, cellH, 1) > opt.MaxRawBytes && (cellW > 2 || cellH > 4) {
			cellW = max(2, cellW-1)
			cellH = max(4, int(math.Round(float64(cellW)*opt.CellAspect)))
		}
		scaleX, scaleY = float64(cellW)/2.0, float64(cellH)/4.0
	}

	st := mo.state(scene)
	c := newWindowRGBACanvas(
		cols*cellW, rows*cellH,
		winCol0*cellW, winRow0*cellH,
		(winCol1-winCol0+1)*cellW, (winRow1-winRow0+1)*cellH,
		&mo.hdBuf,
	)
	if fine {
		if cap(mo.hdBuf.dots) < cols*rows {
			mo.hdBuf.dots = make([]DotCell, cols*rows)
		}
		c.dots, c.dotCols = mo.hdBuf.dots[:cols*rows], cols
		clear(c.dots)
	}

	switch {
	case opt.HalfBlock && mo.drawFlat(c, scene, effAn, st, opt):
	case scene == SceneHole:
		c.flat = opt.HalfBlock
		mo.holeHD.flares = mo.hole.flares
		mo.holeHD.cam = mo.hole.cam
		mo.holeHD.drawHD(c, effAn, st, mo.Tick, opt, scaleX, scaleY)
	case scene == SceneEmbers:
		drawEmbersHD(c, effAn, st, opt, scaleX, scaleY, &mo.hdBuf)
	default:
		mo.drawGenericHD(c, scene, cols, rows, effAn, opt, cellW, cellH)
	}

	quiet := opt.HalfBlock && !fine && scene != SceneHole && scene != SceneEmbers
	keep := 1.0
	if scene == SceneVending { // (a big red box full of colours)
		keep = .6
	}
	if quiet && !opt.LightTheme {
		c.hush(28, keep)
	}
	c.applyPostTheme(opt)
	if quiet && opt.LightTheme {
		c.hush(248, keep)
	}
	return c.toHDFrameWithScratch(cols, rows, cellW, cellH, pixelScale, winRow0, winRow1, opt.MaxRawBytes, &mo.hdBuf)
}

func (mo *Motion) drawGenericHD(dst *RGBACanvas, scene Scene, cols, rows int, an Anchor, opt HDOptions, cellW, cellH int) {
	dcW, dcH := cols*2, rows*4
	mo.hdBuf.dotInk = reuseBytes(mo.hdBuf.dotInk, dcW*dcH)
	mo.hdBuf.dotMat = reuseMats(mo.hdBuf.dotMat, dcW*dcH)
	dc := &dotCanvas{w: dcW, h: dcH, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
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
	case SceneJupiter:
		mo.jupiter.draw(dc, an, st, mo.Tick)
	case SceneChickens:
		mo.yard.draw(dc, an, st)
	case SceneSheep:
		mo.fold.draw(dc, an, st)
	case SceneSparrows:
		mo.wire.draw(dc, an, st)
	case SceneDucks:
		mo.ducks.draw(dc, an, st)
	case SceneClaw:
		mo.claw.draw(dc, an, st)
	case SceneDiner:
		mo.diner.draw(dc, an, st)
	default:
		mo.hole.draw(dc, an, mo.state(SceneHole), mo.Tick)
	}
	dotsOnto(dst, dc, cols, rows, opt, cellW, cellH)
}

// dotsOnto paints what's drawn on a braille canvas in the canvas's own pixels.
func dotsOnto(dst *RGBACanvas, dc *dotCanvas, cols, rows int, opt HDOptions, cellW, cellH int) {
	heroRGB, ok := hexToRGB(opt.HeroHex)
	if !ok {
		heroRGB = rgb{0x58, 0xA6, 0xFF}
	}
	var matCache [matCount]rgb
	var matHas [matCount]bool
	var inkCache [inkLight + 1]rgb
	for k := uint8(0); k <= inkLight; k++ {
		if k == inkHero {
			inkCache[k] = heroRGB
		} else if hex, ok := InkHex(k); ok {
			if c, ok2 := hexToRGB(hex); ok2 {
				inkCache[k] = c
			} else {
				inkCache[k] = heroRGB
			}
		} else {
			inkCache[k] = heroRGB
		}
	}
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
		if int(ink) < len(inkCache) {
			return inkCache[ink]
		}
		return heroRGB
	}

	sx := float64(cellW) / 2.0
	sy := float64(cellH) / 4.0
	if cellW == 1 && cellH == 2 {
		// Half-block downsample: each 2×2 Braille dot block maps cleanly to one square
		// half-block pixel. Pick the highest-priority ink in each 2×2 block so bright stars,
		// highlights, and hero accents never get overwritten by adjacent dim background dots.
		py0 := max(0, dst.oy)
		py1 := min(rows*2, dst.oy+dst.bh)
		px0 := max(0, dst.ox)
		px1 := min(cols, dst.ox+dst.bw)
		for py := py0; py < py1; py++ {
			y0 := py * 2
			row0 := y0 * dc.w
			hasY1 := y0+1 < dc.h
			row1 := (y0 + 1) * dc.w
			for px := px0; px < px1; px++ {
				x0 := px * 2
				bestInk := uint8(inkNone)
				bestMat := matNone
				if x0 < dc.w {
					if k := dc.ink[row0+x0]; k != inkNone {
						bestInk, bestMat = k, dc.mat[row0+x0]
					}
					if x0+1 < dc.w {
						if k := dc.ink[row0+x0+1]; k != inkNone {
							m := dc.mat[row0+x0+1]
							if k > bestInk || (k == bestInk && bestMat == matNone && m != matNone) {
								bestInk, bestMat = k, m
							}
						}
					}
					if hasY1 {
						if k := dc.ink[row1+x0]; k != inkNone {
							m := dc.mat[row1+x0]
							if k > bestInk || (k == bestInk && bestMat == matNone && m != matNone) {
								bestInk, bestMat = k, m
							}
						}
						if x0+1 < dc.w {
							if k := dc.ink[row1+x0+1]; k != inkNone {
								m := dc.mat[row1+x0+1]
								if k > bestInk || (k == bestInk && bestMat == matNone && m != matNone) {
									bestInk, bestMat = k, m
								}
							}
						}
					}
				}
				if bestInk != inkNone {
					dst.setOpaque(px, py, resolveColor(bestInk, bestMat))
				}
			}
		}
		return
	}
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
