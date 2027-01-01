package pixel

import "math"

// Mixed scenes draw with two kinds of mark. Things (a train, an igloo) are solid flat art in
// blocks of 2×3 to a terminal cell, three times as fine as half-blocks. Tiny things in the air
// (snow, sparks, stars) are braille dots, 2×4 to a cell: as solid blocks they turn to noise.
// A cell holds one or the other, and things win.

// fineScenes are the scenes drawn this way.
var fineScenes = map[Scene]bool{SceneIcefish: true, SceneHole: true, SceneVending: true, SceneTrain: true, SceneSteam: true, SceneJupiter: true, SceneChickens: true, SceneSheep: true, SceneSparrows: true, SceneDucks: true, SceneClaw: true, SceneDiner: true}

// Look is how a scene looks best on a terminal with 24-bit colour and room beside the prose.
type Look uint8

const (
	LookBraille Look = iota // dots alone
	LookBlocks              // half-blocks
	LookMixed               // 2×3 blocks for things, dots for the air
)

// BestLookOn is scene's best look on a terminal with or without the fine 2×3 blocks. A mixed scene
// without them is its braille self, but the black hole has half-blocks of its own.
func BestLookOn(scene Scene, fine bool) Look {
	l := BestLook(scene)
	if l == LookMixed && !fine {
		if scene == SceneHole {
			return LookBlocks
		}
		return LookBraille
	}
	return l
}

// BestLook is scene's best look.
func BestLook(scene Scene) Look {
	switch {
	case fineScenes[scene]:
		return LookMixed
	case scene == SceneEmbers:
		return LookBlocks
	}
	return LookBraille
}

// The pixels of a mixed scene, to a cell.
const fineW, fineH = 2, 3

// DotCell is one cell's braille dots (the glyph is U+2800 + Bits) and their colour.
type DotCell struct {
	Bits    uint8
	R, G, B uint8
}

var brailleBit = [4][2]uint8{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

// putDot lights the dot at (x, y), in dots. A cell has one colour: its brightest dot's.
func (c *RGBACanvas) putDot(x, y int, col rgb) {
	if x < 0 || y < 0 || x >= c.dotCols*2 {
		return
	}
	i := y/4*c.dotCols + x/2
	if i >= len(c.dots) {
		return
	}
	d := &c.dots[i]
	d.Bits |= brailleBit[y%4][x%2]
	if int(col.r)+int(col.g)+int(col.b) >= int(d.R)+int(d.G)+int(d.B) {
		d.R, d.G, d.B = col.r, col.g, col.b
	}
}

// solidCell is whether a cell of a mixed scene has any block in it.
func (c *RGBACanvas) solidCell(col, row int) bool {
	for y := row * fineH; y < (row+1)*fineH; y++ {
		for x := col * fineW; x < (col+1)*fineW; x++ {
			if lx, ly := x-c.ox, y-c.oy; lx >= 0 && ly >= 0 && lx < c.bw && ly < c.bh && c.pix[(ly*c.bw+lx)*4+3] != 0 {
				return true
			}
		}
	}
	return false
}

// pixel is the solid pixel at (x, y), if there's one.
func (c *RGBACanvas) pixel(x, y int) (frgb, bool) {
	x, y = x-c.ox, y-c.oy
	if x < 0 || y < 0 || x >= c.bw || y >= c.bh {
		return frgb{}, false
	}
	p := c.pix[(y*c.bw+x)*4:]
	return frgb{float64(p[0]), float64(p[1]), float64(p[2])}, p[3] != 0
}

// mote puts a tiny thing at (x, y) in pixels, anywhere in the chat, behind the prose too: a
// braille dot in a mixed scene, else a pixel.
func (f *flatArt) mote(x, y float64, c frgb) {
	if y < f.top || y >= f.bot {
		return
	}
	if f.c.dots == nil {
		f.sky(iround(x), iround(y), c)
		return
	}
	f.c.putDot(int(math.Floor(x)), int(math.Floor(y*4/fineH)), c.rgb())
}

// streak is a mote drawn out into a line.
func (f *flatArt) streak(x0, y0, x1, y1 float64, c frgb) {
	if f.c.dots == nil {
		lineTo(x0, y0, x1, y1, func(x, y, _ int) { f.sky(x, y, c) })
		return
	}
	n := int(max(math.Abs(x1-x0), math.Abs(y1-y0)*4/fineH)) + 1
	for i := 0; i <= n; i++ {
		u := float64(i) / float64(n)
		f.mote(x0+(x1-x0)*u, y0+(y1-y0)*u, c)
	}
}

// speed is how many of its pixels make one half-block pixel: weather crosses the screen at the
// same pace in either.
func (f *flatArt) speed() float64 {
	if f.c.dots == nil {
		return 1
	}
	return 1.6
}

// spill lays lamplight on the ground in x0..x1, y0..y1: level is how strong it is at a point,
// 0..1. Light has no surface of its own, so it's bright dots, thinner where it's weaker (dim
// orange in solid blocks is brown, and looks like earth); only where it's strongest is it solid.
func (f *flatArt) spill(x0, y0, x1, y1 float64, level func(x, y float64) float64) {
	dy := fineH / 4.0
	for y := math.Max(y0, f.top); y < math.Min(y1, f.bot); y += dy {
		for x := math.Floor(math.Max(x0, f.lo)); x < math.Min(x1, f.hi); x++ {
			v := level(x+.5, y)
			if v < .03 {
				continue
			}
			row := int(math.Floor(y / dy))
			b := bayer(int(x), row)
			c := hexc(0x9a6a3c)
			if v > .3 {
				c = hexc(0xd2934e)
			}
			if v > .55 {
				c = hexc(0xffc873)
			}
			if v > .92 {
				f.dot(int(x), int(y), hexc(0xffd287))
			} else if b < v*.95 {
				f.mote(x, (float64(row)+.5)*dy, c)
			}
		}
	}
}
