package pixel

import "math"

// The inset: a small map of the Mandelbrot set in the open area's top-right corner, the
// walk's whole route traced faintly over it and a bright mark at the current c — where in
// the parameter plane this K_c comes from.

// The map's window on the parameter plane.
const (
	juMapX0, juMapX1 = -2.08, 0.58
	juMapY           = 1.2 // ±
)

// juInset is the map computed for one placement: which of its dots are the set's outline,
// and which the route.
type juInset struct {
	box   mbBox // in canvas dots
	scale float64
	ink   []uint8 // per dot of the box: 0 none, 1 route, 2 outline
}

// at is the dot on the canvas over parameter c.
func (m *juInset) at(cx, cy float64) (int, int) {
	x := float64(m.box.x0) + float64(float64((cx-juMapX0)/m.scale)*mbStretch)
	y := float64(m.box.y0) + float64((juMapY-cy)/m.scale)
	return int(math.Floor(x)), int(math.Floor(y))
}

// juInsetBox places the map: about a quarter of the open area's width, at least 18 columns,
// snapped to whole terminal cells so it never shares a cell with the picture. It sits top
// right — or, when the picture stands upright, top left: a Julia set is symmetric under
// z ↦ −z, so it reaches into opposite corners alike, and turning it a quarter turn swaps the
// pairs; this way the same sets (the rabbit's, the dendrite's) keep clear of it either way.
func juInsetBox(box mbBox, c *dotCanvas, upright bool) (mbBox, float64) {
	x0, x1, y0 := max(box.x0, 0), min(box.x1, c.w), max(box.y0, 0)
	w := int(clampF(float64(x1-x0)*0.24, 36, 60)) &^ 1
	scale := float64((juMapX1 - juMapX0) * mbStretch / float64(w))
	h := (int(float64(2*juMapY/scale)) + 3) &^ 3
	y0 = (y0 + 7) &^ 3
	if upright {
		x0 = (x0 + 5) &^ 1
		return mbBox{x0, y0, x0 + w, y0 + h}, scale
	}
	x1 = (x1 - 4) &^ 1
	return mbBox{x1 - w, y0, x1, y0 + h}, scale
}

func juBuildInset(box mbBox, scale float64) *juInset {
	m := &juInset{box: box, scale: scale}
	w, h := box.x1-box.x0, box.y1-box.y0
	in := make([]bool, (w+2)*(h+2))
	for y := -1; y <= h; y++ {
		for x := -1; x <= w; x++ {
			cx := juMapX0 + float64(float64(float64(float64(x)+0.5)/mbStretch)*scale)
			cy := juMapY - float64((float64(y)+0.5)*scale)
			p := mbIterate(cx, cy, 400, 1e-20)
			in[(y+1)*(w+2)+x+1] = p.inside || p.de < float64(0.35*scale)
		}
	}
	m.ink = make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := (y+1)*(w+2) + x + 1
			if in[i] && (!in[i-1] || !in[i+1] || !in[i-w-2] || !in[i+w+2]) {
				m.ink[y*w+x] = 2
			}
		}
	}
	for k := 0; k < 900; k++ {
		at := juWalk(float64(k) / 900)
		x, y := m.at(at.cx, at.cy)
		x, y = x-box.x0, y-box.y0
		if x >= 0 && y >= 0 && x < w && y < h && m.ink[y*w+x] == 0 && k%3 == 0 {
			m.ink[y*w+x] = 1
		}
	}
	return m
}

// draw paints the map, clearing its box first, and marks c.
func (m *juInset) draw(c *dotCanvas, cx, cy float64) {
	w := m.box.x1 - m.box.x0
	for y := m.box.y0; y < m.box.y1; y++ {
		for x := m.box.x0; x < m.box.x1; x++ {
			c.set(x, y, inkNone)
			switch m.ink[(y-m.box.y0)*w+x-m.box.x0] {
			case 1:
				c.use(matJuDeep)
				c.set(x, y, inkFar)
			case 2:
				c.use(matJuMap)
				c.set(x, y, inkMid)
			}
		}
	}
	x, y := m.at(cx, cy)
	c.use(matJuMapLit)
	for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
		c.set(x+d[0], y+d[1], inkNear)
	}
	c.set(x, y, inkLight)
}
