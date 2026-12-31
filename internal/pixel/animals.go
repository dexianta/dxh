package pixel

import "math"

// Small animals for the mixed scenes (sheep.go, sparrows.go, ducks.go): sprites on the terminal's
// own cells (2×3), so each cell needs only two or three colours, shaded a cell at a time by a light
// from the upper left.

// pelt is one letter's colours, from shade to light, and how much lighter it is drawn than the
// rest of the animal.
type pelt struct {
	c  []frgb
	up float64
}

// hide is an animal's colours, by letter.
type hide [128]*pelt

// with gives the letter b the colours c.
func (h hide) with(b byte, up float64, c ...uint32) hide {
	h[b] = &pelt{hexes(c...), up}
	return h
}

// animal draws s with its feet at (x, y), x its middle, facing right unless flip: lit is how light it
// is there, round how much one side of it is lighter than the other.
func (f *flatArt) animal(s *flatSprite, x, y float64, flip bool, h *hide, lit, round float64) {
	x0, y0 := int(x)-s.w/4*2, int(y)-s.h
	cw, ch := float64((s.w+1)/2), float64((s.h+2)/3)
	for j := range s.h {
		for i := range s.w {
			k := i
			if flip {
				k = s.w - 1 - i
			}
			p := h[s.at(k, j)]
			if p == nil {
				continue
			}
			u, v := float64((float64(i/2)+.5)/cw*2)-1, float64((float64(j/3)+.5)/ch*2)-1
			up := float64(clampF(.35-float64(.75*u)-float64(1.05*v), -1.3, 1.1)*round) + p.up
			f.dot(x0+i, y0+j, p.c[int(clampF(float64(lit*float64(len(p.c)))+up, 0, float64(len(p.c)-1)))])
		}
	}
}

// --- the dots version -------------------------------------------------------------------

// dotPelt is one letter's shades in dots, and how much lighter it is drawn than the rest.
type dotPelt struct {
	tones
	up float64
}

type dotHide [128]dotPelt

// with gives letters the shades c.
func (h dotHide) with(letters string, up float64, c tones) dotHide {
	for _, b := range letters {
		h[b] = dotPelt{c, up}
	}
	return h
}

// dotField is the part of a dot canvas a scene may draw in.
type dotField struct {
	c                *dotCanvas
	lo, hi, top, bot int
}

func newDotField(c *dotCanvas, an spaceAnchor) dotField {
	p := newPen(c, an)
	return dotField{c, int(math.Max(0, an.cx-an.r)), int(math.Min(float64(c.w), an.cx+an.r)), p.top, p.bot}
}

func (d dotField) put(x, y int, ink uint8, m pixelMat) {
	if x >= d.lo && x < d.hi && y >= d.top && y < d.bot {
		d.c.use(m)
		d.c.set(x, y, ink)
	}
}

// animal draws s with its feet just above row foot, x its middle, facing right unless flip. A dot is
// as wide as a pixel of the mixed drawing, and three quarters as tall.
func (d dotField) animal(s *flatSprite, x, foot int, flip bool, h *dotHide, l float64) {
	x0, rows := x-s.w/4*2, s.h*4/3
	for j := range rows {
		for i := range s.w {
			k := i
			if flip {
				k = s.w - 1 - i
			}
			b := s.at(k, j*3/4)
			switch p := &h[b]; {
			case b == 'e': // an eye
				d.c.clear(x0+i, foot-rows+j)
			case p.n > 0:
				lit := .25 + float64(.6*l) - float64(.35*(float64(j)/float64(rows)-.5)) - float64(.2*(float64(i)/float64(s.w)-.5))
				d.put(x0+i, foot-rows+j, inkLight, p.at(lit+p.up))
			}
		}
	}
}
