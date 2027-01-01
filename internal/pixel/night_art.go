package pixel

import "math"

// Shared by /pixel claw (claw.go) and /pixel diner (diner.go): a single thing alight on a dark street.
// Each is drawn once, in the pixels of the mixed drawing, and comes out either as 2×3 blocks or, for
// the web gallery and for terminals without them, as dots.

// nightArt draws from a point on the ground: x to the right, y down, -1 the row just above the ground.
type nightArt struct {
	x, y int
	dot  func(x, y int, c frgb)     // a pixel of a thing
	mote func(x, y float64, c frgb) // a dot of light
	dots bool                       // the dots version: what's behind things should be dim, or it hides them
}

func (k nightArt) p(x, y int, c frgb) { k.dot(k.x+x, k.y+y, c) }

func (k nightArt) box(x0, y0, x1, y1 int, c frgb) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			k.p(x, y, c)
		}
	}
}

// nightPal is a sprite's colours, by letter.
type nightPal map[byte]frgb

func (k nightArt) art(x, y int, pal nightPal, rows ...string) {
	k.artIn(x, y, -1<<30, 1<<30, pal, rows...)
}

// artIn is art, but only its columns x0..x1.
func (k nightArt) artIn(x, y, x0, x1 int, pal nightPal, rows ...string) {
	for j, r := range rows {
		for i := range len(r) {
			if c, ok := pal[r[i]]; ok && x+i >= x0 && x+i <= x1 {
				k.p(x+i, y+j, c)
			}
		}
	}
}

// light is light lying on the ground between x0 and x1, from y0 to deep pixels out, in dots: level is
// how strong it is at a point, d of the way out.
func (k nightArt) light(x0, x1, y0, deep float64, near, far frgb, level func(x, y, d float64) float64) {
	for r := int(math.Floor(y0 / .75)); float64(r)*.75 < deep; r++ {
		y := float64((float64(r) + .5) * .75)
		for x := math.Floor(x0); x < x1; x++ {
			lv := level(x+.5, y, y/deep)
			if bayer(int(x)+1024, r) < lv {
				c := mixIn(far, near, clampF(float64(lv*1.25), 0, 1))
				if k.dots { // (it has too few colours to shade with)
					if c = far; lv > .45 {
						c = near
					}
				}
				k.mote(float64(k.x)+x, float64(k.y)+y, c)
			}
		}
	}
}

// mixIn is a turned t of the way to b (the same on every machine, unlike frgb.mix).
func mixIn(a, b frgb, t float64) (c frgb) {
	for i := range c {
		c[i] = a[i] + float64((b[i]-a[i])*t)
	}
	return c
}

// nightRoom is where a scene stands: in the open space beside the prose, left of the note window if
// it fits there, low on the screen. x and y are on the terminal's cells.
type nightRoom struct {
	x, y int     // its left end, and the ground
	w    int     // how wide the thing is
	tall int     // and how tall
	deep float64 // and below the ground
}

// nightLeast is how high, in pixels, the chat must be for these scenes to be there at all: lower than
// they are tall, it cuts off their roof, but never what goes on under it.
const nightLeast = 48

// nightCards is how far down the note window and the tip under it ever reach, some 26 rows, with the
// input box below the chat. nightNotes is what the notes in the corner need above the caption.
const (
	nightInput = 15
	nightCards = 78 + nightInput
	nightNotes = 12
)

// layNight finds room between lo and hi, top and bot: fit is how wide and tall the thing is that suits
// a given room, and a band of rows so high. window is how high the whole window is, if the thing would
// rather stand as far right as it can, under the cards, and 0 if not. (It doesn't go by the chat: that gets
// lower as you type, and the thing mustn't jump aside.)
func layNight(lo, hi, top, bot, cards, window float64, behind bool, fit func(room, band float64) (w, tall int)) nightRoom {
	// Under the note window if there's the height, and no taller one fits beside it; else beside it if
	// anything fits there; else under it all the same, close to the bottom.
	right, most := hi, 20.0
	w, tall := fit(hi-lo, bot-top)
	if free := window - nightCards - nightNotes; cards > 0 {
		uw, ut := fit(hi-lo, free)
		bw, bt := fit(hi-cards-lo, bot-top)
		// (as tall as it is there before you type anything)
		fw, ft := fit(hi-cards-lo, window-nightInput-6)
		switch {
		case window > 0 && free >= float64(ut) && (ut >= ft || hi-cards-lo < float64(fw)):
			w, tall, most = uw, ut, math.Min(26, free-float64(ut)+nightNotes)
		case hi-cards-lo >= float64(bw):
			right, w, tall = hi-cards, bw, bt
		default: // (there's no height for a tall one there)
			w, tall = fit(hi-lo, 0)
			most = 9
		}
	}
	if behind { // the text is over most of it
		w, tall = fit(0, 0)
	}
	x := (lo + right - float64(w)) / 2
	switch {
	case behind:
		x = hi - float64(w) - 4
	case window > 0 && cards > 0:
		x = right - float64(w) - math.Min(20, (right-lo-float64(w))/4)
	}
	x = math.Max(x, lo+1)
	deep := clampF(bot-top-float64(tall)-3, 5, most)
	r := nightRoom{x: int(math.Ceil(x/2)) * 2, y: int(math.Floor((bot-deep)/3)) * 3}
	r.w, r.tall, r.deep = w, tall, math.Min(bot-float64(r.y), 20)
	return r
}

// flatNight sets up the mixed drawing: w wide and tall high is the thing that stands there. It lays
// out a few stars, in dots, above the ground.
func flatNight(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, under bool, fit func(room, band float64) (w, tall int)) (nightArt, nightRoom) {
	lo := f.lo
	if f.side {
		lo += flatFade * .65
	}
	window := 0.0
	if under {
		window = float64(f.c.h)
	}
	r := layNight(lo, f.hi, f.top, f.bot, an.cards*.5, window, an.behind, fit)
	dw, dh := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, dw*dh), reuseMats(mo.hdBuf.dotMat, dw*dh)
	dc := &dotCanvas{w: dw, h: dh, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
	drawBackdropStars(dc, st.mix(vendSalt+7), .00065)
	for i := max(0, r.y*4/fineH) * dw; i < len(dc.ink); i++ {
		dc.ink[i], dc.mat[i] = inkNone, matNone
	}
	f.dots(dc)
	return nightArt{x: r.x, y: r.y, dot: f.dot, mote: f.mote}, r
}

// --- the dots version -------------------------------------------------------------------

// nightTones are the colours the dots version has: each colour of the art becomes the nearest.
var nightTones = [...]tones{
	shades(5, 0x3E4652, 0x9AA6B4, 0xFFFFFF), // white, steel
	shades(4, 0x7A5A2E, 0xC99A4E, 0xFFE9A0), // yellow
	shades(4, 0x1F4A50, 0x459C98, 0xBDF0E4), // mint
	shades(4, 0x6E4A64, 0xD79DB9, 0xFFEDEC), // pink
	shades(3, 0x7A2F32, 0xC84A44, 0xF4737A), // red
	shades(3, 0x8A4A2C, 0xD08044, 0xF2C49A), // orange, skin
	shades(3, 0x35456A, 0x4C6796, 0x8FB0DA), // blue
	shades(2, 0x559561, 0x9AD08A),           // green
	shades(2, 0x8A74BD, 0xB7A0E2),           // purple
}

// nightMat is the nearest of those to c.
func nightMat(c [3]int) (m pixelMat) {
	best := 1 << 30
	for _, t := range nightTones {
		for i := range t.n {
			q, _ := hexToRGB(pixelPaletteDark[t.base+pixelMat(i)][periodNight])
			a, b, d := c[0]-int(q.r), c[1]-int(q.g), c[2]-int(q.b)
			if far := 3*a*a + 4*b*b + 2*d*d; far < best {
				best, m = far, t.base+pixelMat(i)
			}
		}
	}
	return m
}

// nightDots collects the art's pixels and turns them into dots: dark ones stay empty, and the
// lighter one is, the more of its dots are lit.
type nightDots struct {
	d    dotField
	x, y int // the corner of what it holds, in the art's pixels
	w, h int
	px   [][3]int // -1: nothing there
	mats map[[3]int]pixelMat
}

func (n *nightDots) mat(c [3]int) pixelMat {
	m, ok := n.mats[c]
	if !ok {
		m = nightMat(c)
		n.mats[c] = m
	}
	return m
}

func inInts(c frgb) [3]int { return [3]int{iround(c[0]), iround(c[1]), iround(c[2])} }

func (n *nightDots) dot(x, y int, c frgb) {
	if x, y = x-n.x, y-n.y; x >= 0 && y >= 0 && x < n.w && y < n.h {
		n.px[y*n.w+x] = inInts(c)
	}
}

func (n *nightDots) mote(x, y float64, c frgb) {
	n.d.put(int(math.Floor(x)), int(math.Floor(y*4/3)), inkNear, n.mat(inInts(c)))
}

// flush puts the collected pixels on the canvas.
func (n *nightDots) flush() {
	for j := range n.h * 4 / 3 {
		for i := range n.w {
			c := n.px[j*3/4*n.w+i]
			x, y := n.x+i, n.y*4/3+j
			if c[0] < 0 || x < n.d.lo || x >= n.d.hi || y < n.d.top || y >= n.d.bot {
				continue
			}
			n.d.c.clear(x, y)
			if lum := 3*c[0] + 5*c[1] + 2*c[2]; (lum-420)*16 > int(bayer4[y&3][x&3])*900 {
				n.d.put(x, y, inkLight, n.mat(c))
			}
		}
	}
}

// dotNight sets up the dots version like flatNight does the mixed one; flush what it collects.
func dotNight(c *dotCanvas, an spaceAnchor, st ambientState, under bool, fit func(room, band float64) (w, tall int)) (nightArt, nightRoom, *nightDots) {
	d := newDotField(c, an)
	lo, hi := float64(d.lo), float64(d.hi)
	if d.lo > 12 {
		lo += 8
	}
	window := 0.0
	if under {
		window = float64(c.h * 3 / 4)
	}
	r := layNight(lo, hi, float64(d.top*3/4), float64(d.bot*3/4), an.cards, window, an.behind, fit)
	drawBackdropStars(c, st.mix(vendSalt+7), .00065)
	for i := max(0, r.y*4/3) * c.w; i < len(c.ink); i++ {
		c.ink[i], c.mat[i] = inkNone, matNone
	}
	over := (r.tall + 5) / 3 * 3
	n := &nightDots{d: d, x: r.x - 8, y: r.y - over, w: r.w + 28, h: over + 12, mats: map[[3]int]pixelMat{}}
	n.px = make([][3]int, n.w*n.h)
	for i := range n.px {
		n.px[i][0] = -1
	}
	return nightArt{x: r.x, y: r.y, dot: n.dot, mote: n.mote, dots: true}, r, n
}
