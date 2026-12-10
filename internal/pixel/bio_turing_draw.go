package pixel

import "math"

// Drawing /pixel turing: the torus is laid over the canvas at a fixed size (turScale dots a
// cell), centred on the open space, and tiled beyond it. Each dot reads the chemistry
// bilinearly; the autocatalyst v is the pigment, lit from the upper left so each spot and
// stripe has a bright crescent and a shaded side, and the substrate u is a faint grain on the
// bare skin that thins where the pattern has used it up. Inside a soft-edged patch the
// pattern is drawn in full; past it, it carries on faintly across the whole canvas.

const turScale = 1.65 // dots per grid cell

// turGeom is where the torus lands on the canvas: its middle, and the full-strength patch's
// half-width and half-height.
type turGeom struct {
	cx, cy, hx, hy float64
}

func turGeometry(c *dotCanvas, an spaceAnchor) turGeom {
	w, h := float64(c.w), float64(c.h)
	top, bottom := an.top, math.Min(an.bottom, h)
	var g turGeom
	if an.r >= 30 && bottom-top >= 40 && an.cx > w*0.55 { // the open column beside the prose
		g = turGeom{an.cx, (top + bottom) / 2, an.r, (bottom - top) / 2}
	} else {
		top, bottom = an.chatTop, math.Min(an.chatBottom, h)
		g = turGeom{w / 2, (top + bottom) / 2, math.Min(an.r, w*0.42), (bottom - top) / 2}
	}
	// The patch, fade and all, stays within one period of the torus, so no shape is ever
	// seen twice at full strength.
	g.hx, g.hy = math.Min(g.hx, turPatchMax), math.Min(g.hy, turPatchMax)
	return g
}

// turPatchMax is the patch's largest half-extent: its fade ends 1.05× out, just inside half
// the torus's period (turN·turScale/2 ≈ 106 dots).
const turPatchMax = 98.0

// turLayers are the fields drawing reads, one value per grid cell.
type turLayers struct {
	tone  []float32 // how much pigment (0 bare … 1 a spot's heart)
	light []float32 // slope towards the light (+ lit, − shaded)
	grain []float32 // fresh substrate (1 untouched … 0 used up)
	mass  []float32 // how much of the neighbourhood is pigment (a blurred tone)
	tmp   []float32
}

// layers fills l (allocating it the first time) from the chemistry.
func (t *turField) layers(l *turLayers) {
	if l.tone == nil {
		for _, f := range []*[]float32{&l.tone, &l.light, &l.grain, &l.mass, &l.tmp} {
			*f = make([]float32, turN*turN)
		}
	}
	turHalo(t.v)
	for y := 0; y < turN; y++ {
		for x := 0; x < turN; x++ {
			i := turAt(x, y)
			v := t.v[i]
			l.tone[y*turN+x] = turClamp(float32(v-0.07)/0.2, 0, 1)
			l.light[y*turN+x] = t.v[i+turP+1] - t.v[i-turP-1] + float32(0.5*float32(t.v[i+1]-t.v[i-1]+t.v[i+turP]-t.v[i-turP]))
			l.grain[y*turN+x] = turClamp(float32(t.u[i]-0.55)/0.4, 0, 1)
		}
	}
	turBoxBlur(l.mass, l.tmp, l.tone, 7)
}

// turBoxBlur writes into out f averaged over a (2r+1)² box around each cell, wrapping round
// the torus (tmp is scratch).
func turBoxBlur(out, tmp, f []float32, r int) {
	inv := float32(1) / float32(2*r+1)
	for y := 0; y < turN; y++ {
		row := f[y*turN : y*turN+turN]
		var sum float32
		for d := -r; d <= r; d++ {
			sum += row[wrapMod(d, turN)]
		}
		for x := 0; x < turN; x++ {
			tmp[y*turN+x] = float32(sum * inv)
			sum += row[wrapMod(x+r+1, turN)] - row[wrapMod(x-r, turN)]
		}
	}
	for x := 0; x < turN; x++ {
		var sum float32
		for d := -r; d <= r; d++ {
			sum += tmp[wrapMod(d, turN)*turN+x]
		}
		for y := 0; y < turN; y++ {
			out[y*turN+x] = float32(sum * inv)
			sum += tmp[wrapMod(y+r+1, turN)*turN+x] - tmp[wrapMod(y-r, turN)*turN+x]
		}
	}
}

// turTap is one axis of a bilinear lookup: the two grid lines either side and the weight
// of the second.
type turTap struct {
	i0, i1 int
	w      float32
}

func turTaps(n int, centre float64) []turTap {
	taps := make([]turTap, n)
	for d := 0; d < n; d++ {
		g := turN/2 + (float64(d)+0.5-centre)/turScale - 0.5
		f := math.Floor(g)
		i := wrapMod(int(f), turN)
		taps[d] = turTap{i, wrapMod(i+1, turN), float32(g - f)}
	}
	return taps
}

func turLerp(a, b, w float32) float32 { return a + float32((b-a)*w) }

func turBilerp(f []float32, tx, ty turTap) float32 {
	r0, r1 := ty.i0*turN, ty.i1*turN
	top := turLerp(f[r0+tx.i0], f[r0+tx.i1], tx.w)
	bot := turLerp(f[r1+tx.i0], f[r1+tx.i1], tx.w)
	return turLerp(top, bot, ty.w)
}

// turEdge is the dither threshold that shapes the pattern's edge at dot (x, y): tone above
// it is lit. Spread between 0.22 and 0.58, so edges are soft and the insides solid.
func turEdge(x, y int) float32 {
	return float32(0.22 + 0.36*(bayer4[y&3][x&3]+0.5)/16)
}

func (s *turingBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	s.ensure(st)
	g := turGeometry(c, an)
	ly := &s.scratch // drawing's scratch space: rebuilt from the chemistry every frame
	s.fld.layers(ly)
	tx, ty := turTaps(c.w, g.cx), turTaps(c.h, g.cy)
	seg, p := turSched(s.steps)
	from, to := turRegimeOf(s.seed, seg-1), turRegimeOf(s.seed, seg)
	for y := 0; y < c.h; y++ {
		Y := float32((float64(y) + 0.5 - g.cy) / g.hy)
		Y2 := float32(Y * Y)
		Y4 := float32(Y2 * Y2)
		for x := 0; x < c.w; x++ {
			X := float32((float64(x) + 0.5 - g.cx) / g.hx)
			X2 := float32(X * X)
			q := float32(X2*X2) + Y4
			m := 1 - turSmooth(float32(q-0.45)/0.75) // the patch: a soft rounded square
			t := turBilerp(ly.tone, tx[x], ty[y])
			edge := turEdge(x, y)
			faint := t > 0.55 && hash01(y*4099+x, 6154) < 0.11 // the pattern carrying on, faint: a sprinkle of dots in each shape
			if m < 0.02 {
				if faint {
					c.use(matTurGround)
					c.set(x, y, inkFar)
				}
				continue
			}
			// Towards the patch's rim the shapes shrink away rather than crumble.
			if float32(t-float32(0.75*(1-m))) > edge {
				l := turBilerp(ly.light, tx[x], ty[y])
				// Broad masses (the sea around holes) are drawn lighter inside, so the pattern
				// stays lace rather than a slab; their edges stay solid.
				if fill := turBilerp(ly.mass, tx[x], ty[y]); fill > 0.6 && l > -0.05 && l < 0.05 {
					if float32(bayer4[y&3][x&3]/16) < float32((fill-0.6)*1.4) {
						continue
					}
				}
				// The shaded side thins out (an ordered dither, so it reads as shade, not wear).
				if sh := turClamp(float32(-l-0.05)/0.3, 0, 0.62); sh > 0 && t < 0.85 && float32(bayer4[y&3][x&3]/16) < sh {
					continue
				}
				pal := to
				if p < 1 {
					cell := ty[y].i0*turN + tx[x].i0
					if hash01((y/4)*977+(x/2), 6141) >= float64(s.bloom.mix(cell, float32(p))) {
						pal = from
					}
				}
				if l > 0.07 && t < 0.9 {
					c.use(pal.rim)
					c.set(x, y, inkLight)
				} else {
					c.use(pal.body)
					c.set(x, y, inkNear)
				}
				continue
			}
			if faint && m < 0.6 {
				c.use(matTurGround)
				c.set(x, y, inkFar)
				continue
			}
			gr := turBilerp(ly.grain, tx[x], ty[y])
			if hash01(y*4099+x, 6151) < float64(float32(m*float32(0.045*gr))) {
				c.use(matTurGround)
				c.set(x, y, inkFar)
			}
		}
	}
	s.drawWound(c, g, st)
}

// drawWound is Enter's moment: a bright ring where the patch was wiped, opening out a little
// and fading, like the flash of the ablating laser.
func (s *turingBio) drawWound(c *dotCanvas, g turGeom, st ambientState) {
	if st.event <= 0 || s.woundAt < 0 {
		return
	}
	ph := st.eventPhase()
	wx := g.cx + float64((s.woundX-turN/2)*turScale)
	wy := g.cy + float64((s.woundY-turN/2)*turScale)
	r := float64(s.woundR*turScale) * (0.85 + float64(0.35*ph))
	fade := 1 - ph
	c.use(matFlash)
	ink := inkLight
	if ph > 0.5 {
		ink = inkNear
	}
	ri := int(r) + 2
	for dy := -ri; dy <= ri; dy++ {
		for dx := -ri; dx <= ri; dx++ {
			x, y := roundInt(wx)+dx, roundInt(wy)+dy
			ex, ey := float64(x)-wx, float64(y)-wy
			d := math.Sqrt(float64(ex*ex) + float64(ey*ey))
			switch {
			case math.Abs(d-r) < 0.75 && hash01(y*4099+x+st.event*7, 6161) < fade:
				c.set(x, y, ink)
			case d < r-1 && hash01(y*4099+x, 6162) < float64(0.12*fade*fade): // the ablated skin's glow
				c.set(x, y, inkMid)
			}
		}
	}
}
