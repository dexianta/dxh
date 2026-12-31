package pixel

import "math"

// The half-block look every /pixel scene shares: flat 2D pixel art with 3D light. A thing is a
// flat sprite, each of its pixels knowing its own colour, which way its surface leans and how
// far forward it stands. Lamps (a fire, the moon, a lantern, a firefly) then light the sprites
// in a few flat steps: no gradients, no perspective, no textures. Depth comes from light alone.
//
// One pixel is a terminal column wide and half a row tall, which is about square.

// frgb is a colour, 0..255 a channel.
type frgb [3]float64

func hexc(v uint32) frgb {
	return frgb{float64(v >> 16), float64(v >> 8 & 255), float64(v & 255)}
}

func (c frgb) mul(f float64) frgb { return frgb{c[0] * f, c[1] * f, c[2] * f} }
func (c frgb) mix(d frgb, t float64) frgb {
	return frgb{c[0] + (d[0]-c[0])*t, c[1] + (d[1]-c[1])*t, c[2] + (d[2]-c[2])*t}
}
func (c frgb) rgb() rgb { return rgb{clampU8(c[0]), clampU8(c[1]), clampU8(c[2])} }

// litPx is one pixel of a sprite waiting to be lit.
type litPx struct {
	c          frgb
	nx, ny, nz float32 // which way its surface faces (x right, y down, z towards us)
	z          float32 // how far forward it stands
	on, emit   bool    // emit: it glows by itself, and takes no light
}

// toneStep is what one flat step of light does to a colour.
type toneStep struct{ mul, add frgb }

// toneSet is a lamp's five steps, from shade to full light, and where each begins.
type toneSet [5]toneStep

var toneAt = [4]float64{.16, .42, .8, 1.25}

// toneFire is the campfire's light: night blue in the shade, up to a hot orange rim.
var toneFire = toneSet{
	{mul: frgb{.25, .25, .34}},
	{mul: frgb{.46, .38, .40}},
	{mul: frgb{.8, .62, .5}},
	{mul: frgb{1.05, .86, .6}, add: frgb{12, 0, 0}},
	{mul: frgb{1.15, 1, .75}, add: frgb{40, 26, 0}},
}

// lampTones is the five steps for a lamp of one colour over a shade of another (both 0..1).
func lampTones(shade, lamp frgb) toneSet {
	var t toneSet
	for i, k := range [5]float64{0, .3, .6, .85, 1} {
		c := shade.mix(lamp, k)
		t[i] = toneStep{mul: c}
		if i == 4 {
			t[i].add = lamp.mul(26)
		}
	}
	return t
}

var (
	toneMoon    = lampTones(frgb{.24, .27, .38}, frgb{.92, 1.0, 1.12})
	toneLantern = lampTones(frgb{.24, .25, .36}, frgb{1.12, .92, .62})
)

// flatLamp is a light in the scene, in pixels. A lamp with far set is the moon: it lights
// everything from one direction, however far away.
type flatLamp struct {
	x, y, z float64
	power   float64
	reach   float64 // where its light has fallen to half
	tone    *toneSet
	far     bool
}

// flatArt is a half-block picture being drawn: the canvas, the open space beside the prose and
// the sprites waiting for light.
type flatArt struct {
	c              *RGBACanvas
	lo, hi         float64 // the open space beside the prose
	top, bot       float64
	side           bool // there is prose on the left: solid things dissolve towards it
	px             []litPx
	dist           []float32
	bx0, by0       int // the pixels set since the last light
	bx1, by1       int
	secs           float64 // real seconds the scene has been shown
	mono, bareEdge bool
	// rim is how brightly the moon must light a thing for it to show; dimmer, it's left dark. The
	// scenes lie behind a conversation: they draw what the light touches and leave the rest.
	rim float64
}

// flatFade is how many pixels a solid thing takes to dissolve towards the prose.
const flatFade = 16

func newFlatArt(c *RGBACanvas, an spaceAnchor, st ambientState, buf *hdScratch) *flatArt {
	f := &flatArt{c: c, secs: st.drift * 3, rim: .78}
	f.lo, f.hi = (an.cx-an.r)*.5, (an.cx+an.r)*.5
	f.side = an.cx > float64(c.w)*1.1
	if f.side {
		f.lo, f.hi = (an.cx-an.r/.95)*.5, (an.cx+an.r/.95)*.5
	}
	f.lo, f.hi = math.Max(0, f.lo), math.Min(float64(c.w), f.hi)
	f.top, f.bot = math.Max(0, an.chatTop*.5), math.Min(float64(c.h), an.chatBottom*.5)
	n := c.bw * c.bh
	if cap(buf.lit) < n {
		buf.lit = make([]litPx, n)
	}
	f.px = buf.lit[:n]
	clear(f.px)
	if cap(buf.dist) < n {
		buf.dist = make([]float32, n)
	}
	f.dist = buf.dist[:n]
	f.resetBox()
	return f
}

func (f *flatArt) resetBox() { f.bx0, f.by0, f.bx1, f.by1 = 1<<30, 1<<30, -1, -1 }

func (f *flatArt) w() float64  { return f.hi - f.lo }
func (f *flatArt) h() float64  { return f.bot - f.top }
func (f *flatArt) cx() float64 { return (f.lo + f.hi) / 2 }

// bayer is the 4×4 ordered threshold at (x, y), 0..1.
func bayer(x, y int) float64 { return (bayer4[y&3][x&3] + .5) / 16 }

// clear reports whether a solid thing shows at (x, y): inside the scene's rows, and dissolved
// over the last pixels before the prose.
func (f *flatArt) shows(x, y int) bool {
	if float64(y) < f.top || float64(y) >= f.bot {
		return false
	}
	if !f.side {
		return true
	}
	d := (float64(x) + .5 - f.lo) / flatFade
	return d > 0 && (d >= 1 || d > bayer(x, y))
}

// dot paints a pixel as it is.
func (f *flatArt) dot(x, y int, c frgb) {
	if f.shows(x, y) {
		f.c.setOpaque(x, y, c.rgb())
	}
}

// dark leaves a pixel empty, hiding whatever is behind it: the terminal's own dark is the night.
func (f *flatArt) dark(x, y int) {
	if f.shows(x, y) {
		f.c.erase(x, y)
	}
}

// sky lights a pixel anywhere in the chat, behind the prose too.
func (f *flatArt) sky(x, y int, c frgb) {
	if float64(y) >= f.top && float64(y) < f.bot {
		f.c.setOpaque(x, y, c.rgb())
	}
}

func (f *flatArt) run(x0, x1 float64, y int, c frgb) {
	for x := iround(x0); x < iround(x1); x++ {
		f.dot(x, y, c)
	}
}

func iround(v float64) int { return int(math.Floor(v + .5)) }

// at is the pixel waiting for light at (x, y), nil off the canvas.
func (f *flatArt) at(x, y int) *litPx {
	lx, ly := x-f.c.ox, y-f.c.oy
	if lx < 0 || ly < 0 || lx >= f.c.bw || ly >= f.c.bh {
		return nil
	}
	return &f.px[ly*f.c.bw+lx]
}

func (f *flatArt) set(x, y int, p litPx) {
	q := f.at(x, y)
	if q == nil {
		return
	}
	p.on = true
	*q = p
	f.bx0, f.bx1 = min(f.bx0, x), max(f.bx1, x)
	f.by0, f.by1 = min(f.by0, y), max(f.by1, y)
}

// flat sets a pixel of a flat surface facing us and a little (nx, ny) aside.
func (f *flatArt) face(x, y int, c frgb, nx, ny, z float64) {
	n := math.Sqrt(nx*nx + ny*ny + 1)
	f.set(x, y, litPx{c: c, nx: float32(nx / n), ny: float32(ny / n), nz: float32(1 / n), z: float32(z)})
}

// blob stamps the shape in as a cushion: its surface leans outwards over the last puff pixels
// before its edge, which is drawn in line (an edge pixel; line[0] < 0 for none).
func (f *flatArt) blob(x0, y0, x1, y1 int, puff, z float64, in func(x, y float64) bool, col func(x, y int) frgb, line frgb) {
	x0, y0 = max(x0, f.c.ox-1), max(y0, f.c.oy-1)
	x1, y1 = min(x1, f.c.ox+f.c.bw), min(y1, f.c.oy+f.c.bh)
	// (a border one pixel wide all round, always empty, saves every bounds check below)
	w, h := x1-x0+3, y1-y0+3
	if w <= 2 || h <= 2 || w*h > len(f.dist) {
		return
	}
	m := f.dist[:w*h]
	for i := range m {
		m[i] = 0
	}
	any := false
	for y := y0; y <= y1; y++ {
		row := m[(y-y0+1)*w:]
		for x := x0; x <= x1; x++ {
			if in(float64(x)+.5, float64(y)+.5) {
				row[x-x0+1] = 1e6
				any = true
			}
		}
	}
	if !any {
		return
	}
	for y := 1; y < h-1; y++ {
		for i := y*w + 1; i < y*w+w-1; i++ {
			if m[i] > 0 {
				m[i] = min(m[i], m[i-1]+1, m[i-w]+1, m[i-w-1]+1.41, m[i-w+1]+1.41)
			}
		}
	}
	for y := h - 2; y > 0; y-- {
		for i := y*w + w - 2; i > y*w; i-- {
			if m[i] > 0 {
				m[i] = min(m[i], m[i+1]+1, m[i+w]+1, m[i+w+1]+1.41, m[i+w-1]+1.41)
			}
		}
	}
	p := float32(math.Max(puff, 1))
	hh := func(i int) float64 {
		d := min(m[i], p)
		return math.Sqrt(math.Max(0, float64(p*p-(p-d)*(p-d))))
	}
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			if m[i] == 0 {
				continue
			}
			l, r, u, d := hh(i-1), hh(i+1), hh(i-w), hh(i+w)
			ul, ur, dl, dr := hh(i-w-1), hh(i-w+1), hh(i+w-1), hh(i+w+1)
			gx := r - l + .5*(dr-dl+ur-ul)
			gy := d - u + .5*(dr-ur+dl-ul)
			n := math.Sqrt(gx*gx + gy*gy + 9)
			X, Y := x0+x-1, y0+y-1
			c := line
			if m[i] > 1 || line[0] < 0 {
				c = col(X, Y)
			}
			f.set(X, Y, litPx{c: c, nx: float32(-gx / n), ny: float32(-gy / n), nz: float32(3 / n), z: float32(z + hh(i))})
		}
	}
}

// noLine draws a blob without a dark outline.
var noLine = frgb{-1}

// oval is a blob in one colour.
func (f *flatArt) oval(cx, cy, rx, ry, puff, z float64, c, line frgb) {
	f.blob(int(cx-rx-1), int(cy-ry-1), int(cx+rx+1), int(cy+ry+1), puff, z,
		func(x, y float64) bool { u, v := (x-cx)/rx, (y-cy)/ry; return u*u+v*v < 1 },
		func(x, y int) frgb { return c }, line)
}

// level is how much light the lamps throw on p at (x, y), and the lamp that throws most.
func litLevel(p *litPx, x, y int, lamps []flatLamp) (float64, *toneSet) {
	best, tone := 0.0, lamps[0].tone
	for i := range lamps {
		l := &lamps[i]
		if l.power <= 0 {
			continue
		}
		dx, dy, dz := l.x-float64(x)-.5, l.y-float64(y)-.5, l.z-float64(p.z)
		if l.far {
			d := math.Sqrt(l.x*l.x + l.y*l.y + l.z*l.z)
			dx, dy, dz = l.x/d, l.y/d, l.z/d
			if v := (float64(p.nx)*dx + float64(p.ny)*dy + float64(p.nz)*dz) * l.power; v > best {
				best, tone = v, l.tone
			}
			continue
		}
		dz += math.Abs(dx) * .22 // a lamp beside a thing still catches its face
		d2 := dx*dx + dy*dy + dz*dz
		d := math.Sqrt(d2)
		v := (float64(p.nx)*dx + float64(p.ny)*dy + float64(p.nz)*dz) / d * l.power / (1 + d2/(l.reach*l.reach))
		if v > best {
			best, tone = v, l.tone
		}
	}
	return best, tone
}

// light lights every sprite set since the last call, in flat steps, and paints them.
func (f *flatArt) light(lamps ...flatLamp) {
	for y := f.by0; y <= f.by1; y++ {
		for x := f.bx0; x <= f.bx1; x++ {
			p := f.at(x, y)
			if !p.on {
				continue
			}
			if p.emit {
				f.dot(x, y, p.c)
			} else {
				v, tone := litLevel(p, x, y, lamps)
				if tone == &toneMoon && v < f.rim {
					f.dark(x, y)
					*p = litPx{}
					continue
				}
				f.dot(x, y, tone.shade(p.c, v+(bayer(x, y)-.5)*.07))
			}
			*p = litPx{}
		}
	}
	f.resetBox()
}

// shade is colour c under v of light: one of the five flat steps.
func (t *toneSet) shade(c frgb, v float64) frgb {
	i := 0
	for i < 4 && v >= toneAt[i] {
		i++
	}
	s := &t[i]
	return frgb{c[0]*s.mul[0] + s.add[0], c[1]*s.mul[1] + s.add[1], c[2]*s.mul[2] + s.add[2]}
}

// flatNoise is smooth noise in one dimension.
func flatNoise(x float64, salt uint32) float64 { return chrNoise(x, salt) }

// drawFlat draws scene as flat half-block art, if it has any: false leaves it to the caller.
func (mo *Motion) drawFlat(c *RGBACanvas, scene Scene, an spaceAnchor, st ambientState, opt HDOptions) bool {
	draw, ok := flatScenes[scene]
	if !ok || c.dots == nil && (scene == SceneIcefish || scene == SceneHole || scene == SceneTrain || scene == SceneSteam || scene == SceneRain) { // (they need the finer pixels)
		return false
	}
	draw(mo, newFlatArt(c, an, st, &mo.hdBuf), an, st, opt)
	return true
}

// flatScenes are the scenes drawn as flat half-block art.
var flatScenes map[Scene]func(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions)

func init() {
	flatScenes = map[Scene]func(*Motion, *flatArt, spaceAnchor, ambientState, HDOptions){
		SceneEmbers:    drawFlatEmbers,
		SceneRain:      drawFlatRain,
		SceneSnow:      drawFlatSnow,
		SceneFireflies: drawFlatFireflies,
		SceneAurora:    drawFlatAurora,
		ScenePond:      drawFlatPond,
		SceneShore:     drawFlatShore,
		SceneAbyss:     drawFlatAbyss,
		SceneIcefish:   drawFlatIcefish,
		SceneHole:      drawFlatHole,
		SceneTrain:     drawFlatTrain,
		SceneSteam:     drawFlatSteam,
	}
}

// flatSprite is a hand-drawn sprite: one letter a pixel, '.' see-through.
type flatSprite struct {
	rows []string
	w, h int
}

func newSprite(rows ...string) flatSprite {
	s := flatSprite{rows: rows, h: len(rows)}
	for _, r := range rows {
		s.w = max(s.w, len(r))
	}
	return s
}

func (s *flatSprite) at(i, j int) byte {
	if j < 0 || j >= s.h || i < 0 || i >= len(s.rows[j]) {
		return '.'
	}
	return s.rows[j][i]
}

// flatPal is a sprite's colours by letter. The letters in glow give their own light.
type flatPal struct {
	c    [128]frgb
	glow string
}

func newPal(glow string, kv ...any) *flatPal {
	p := &flatPal{glow: glow}
	for i := 0; i+1 < len(kv); i += 2 {
		p.c[kv[i].(rune)] = hexc(uint32(kv[i+1].(int)))
	}
	return p
}

// sprite stands s with the middle of its feet at (x, y), size times as big (nearest pixel),
// mirrored if flip, as a cushion of light puff pixels deep. lean shifts its top sideways.
func (f *flatArt) sprite(s *flatSprite, p *flatPal, x, y, size, puff, z, lean float64, flip bool) {
	if size <= 0 {
		return
	}
	w, h := float64(s.w)*size, float64(s.h)*size
	x0, y0 := math.Round(x-w/2), math.Round(y-h)
	at := func(X, Y float64) byte {
		j := int(math.Floor((Y - y0) / size))
		u := X - x0 - math.Round(lean*(1-(Y-y0)/h))
		i := int(math.Floor(u / size))
		if flip {
			i = s.w - 1 - i
		}
		return s.at(i, j)
	}
	pad := int(math.Abs(lean)) + 1
	f.blob(int(x0)-pad, int(y0)-1, int(x0+w)+pad, int(y0+h)+1, puff, z,
		func(X, Y float64) bool { return at(X, Y) != '.' },
		func(X, Y int) frgb { return p.c[at(float64(X)+.5, float64(Y)+.5)] }, noLine)
	if p.glow == "" {
		return
	}
	for Y := int(y0); Y <= int(y0+h); Y++ {
		for X := int(x0) - pad; X <= int(x0+w)+pad; X++ {
			if ch := at(float64(X)+.5, float64(Y)+.5); ch != '.' && indexByte(p.glow, ch) {
				if q := f.at(X, Y); q != nil && q.on {
					q.emit = true
				}
			}
		}
	}
}

func indexByte(s string, c byte) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return true
		}
	}
	return false
}
