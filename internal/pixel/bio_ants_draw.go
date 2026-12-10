package pixel

import "math"

// antView maps the colony's world onto the open area: world (0, 0) at its centre, the same
// scale both ways (dots are a little narrower than tall), and a clip rectangle outside which
// only the soil shows.
type antView struct {
	cx, cy, sx, sy float64
	x0, y0, x1, y1 int // the clip, in dots (x1, y1 exclusive)
}

// antFit is the part of the world (±antFit) every view shows.
const antFit = 0.62

func antsFrame(c *dotCanvas, an spaceAnchor) antView {
	top, bottom := math.Max(0, an.top), math.Min(an.bottom, float64(c.h))
	halfW := an.r
	halfH := (bottom - top) / 2
	sy := math.Max(4, math.Min(halfW/(antFit*snStretch), halfH/antFit)) // (never 0, however cramped)
	v := antView{cx: an.cx, cy: (top + bottom) / 2, sy: sy, sx: float64(sy * snStretch)}
	v.x0 = max(0, int(math.Floor(an.cx-halfW)))
	v.x1 = min(c.w, int(math.Ceil(an.cx+halfW)))
	v.y0, v.y1 = int(top), int(bottom)
	return v
}

func (v antView) at(x, y float64) (float64, float64) {
	return v.cx + float64(x*v.sx), v.cy + float64(y*v.sy)
}

func (v antView) world(x, y int) (float64, float64) {
	return (float64(x) + 0.5 - v.cx) / v.sx, (float64(y) + 0.5 - v.cy) / v.sy
}

func (v antView) in(x, y int) bool { return x >= v.x0 && x < v.x1 && y >= v.y0 && y < v.y1 }

// edge fades things out over the last few dots of the clip, so it has no hard border.
func (v antView) edge(x, y int) float64 {
	d := min(min(x-v.x0, v.x1-1-x), min(y-v.y0, v.y1-1-y))
	return smoothstep(0, 9, float64(d))
}

// antNoise2 is smooth 2-D value noise in [0, 1), written so it rounds the same everywhere.
func antNoise2(x, y float64, salt uint32) float64 {
	xi, yi := math.Floor(x), math.Floor(y)
	fx, fy := x-xi, y-yi
	ix, iy := int(xi), int(yi)
	h := func(i, j int) float64 { return hash01(i*73856093^j*19349663, salt) }
	sx, sy := float64(fx*fx)*(3-2*fx), float64(fy*fy)*(3-2*fy)
	a, b := h(ix, iy), h(ix+1, iy)
	c, d := h(ix, iy+1), h(ix+1, iy+1)
	top := a + float64((b-a)*sx)
	bot := c + float64((d-c)*sx)
	return top + float64((bot-top)*sy)
}

func (s *antsBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	s.ensure(st)
	v := antsFrame(c, an)
	s.drawGround(c, v)
	s.drawNest(c, v)
	drawAntObstacles(c, v, s.lay)
	s.drawFood(c, v)
	s.drawAnts(c, v)
}

// drawGround: sparse soil grain over the whole canvas (a little richer, in clumps, over the
// colony's patch), and the two pheromone trails as faint coloured dust.
func (s *antsBio) drawGround(c *dotCanvas, v antView) {
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			idx := y*c.w + x
			g := hash01(idx, 1601)
			if !v.in(x, y) {
				if g < 0.010 {
					c.use(matAntSoil)
					c.set(x, y, inkFar)
				}
				continue
			}
			fade := v.edge(x, y)
			wx, wy := v.world(x, y)
			clump := antNoise2(float64(wx*9), float64(wy*9), 1602)
			soil := 0.010 + float64(float64(0.05*float64(clump*clump))*fade)
			// The trails, where the world is: the food trail's amber core with a faint haze of
			// dust round it, and the home trail's teal threads wherever ants have explored.
			if math.Abs(wx) < 1 && math.Abs(wy) < 1 {
				fv := antSample(s.food, wx, wy)
				core := smoothstep(0.22, 0.85, fv)
				if t := hash01(idx, 1603); core > 0 && t < float64(float64(0.3*core)*fade) {
					c.use(matAntFood)
					ink := inkFar
					if core > 0.6 && t < float64(0.14*core) {
						ink = inkMid
					}
					c.set(x, y, ink)
					continue
				}
				if haze := smoothstep(0.04, 0.25, fv); haze > 0 && hash01(idx, 1605) < float64(float64(0.02*haze)*fade) {
					c.use(matAntNest)
					c.set(x, y, inkFar)
					continue
				}
				h := smoothstep(0.06, 0.5, antSample(s.home, wx, wy))
				if h > 0 && hash01(idx, 1604) < float64(float64(0.12*h)*fade) {
					c.use(matAntHome)
					c.set(x, y, inkFar)
					continue
				}
			}
			if g < soil {
				c.use(matAntSoil)
				c.set(x, y, inkFar)
			}
		}
	}
}

// drawNest: a low crater of excavated soil round a dark entrance.
func (s *antsBio) drawNest(c *dotCanvas, v antView) {
	px, py := v.at(s.lay.nestX, s.lay.nestY)
	const rIn, rOut = 0.026, 0.12
	rx, ry := rOut*v.sx, rOut*v.sy
	c.use(matAntNest)
	for y := int(py - ry - 1); y <= int(py+ry+1); y++ {
		for x := int(px - rx - 1); x <= int(px+rx+1); x++ {
			if !v.in(x, y) {
				continue
			}
			wx, wy := v.world(x, y)
			dx, dy := wx-s.lay.nestX, wy-s.lay.nestY
			d := math.Sqrt(float64(dx*dx) + float64(dy*dy))
			if d < rIn {
				c.clear(x, y) // the entrance: dark
				continue
			}
			if d > rOut {
				continue
			}
			// Densest on the crater's rim, thinning down its outer slope.
			ang := math.Atan2(dy, dx)
			rim := rIn + 0.012 + float64(0.006*antNoise(float64(ang*2.2)+4, 1611))
			var p float64
			if d < rim {
				p = 0.55 + float64(0.4*smoothstep(rIn, rim, d))
			} else {
				p = float64(0.9 * (1 - smoothstep(rim, rOut, d)))
				p = float64(p * (0.55 + float64(0.6*antNoise2(float64(wx*60), float64(wy*60), 1612))))
			}
			h := hash01(y*c.w+x, 1613)
			if h < p {
				ink := inkMid
				if d < rim+0.008 && h < float64(p*0.7) {
					ink = inkNear
				}
				c.set(x, y, ink)
			}
		}
	}
}

// drawAntObstacles: the twig and the pebbles.
func drawAntObstacles(c *dotCanvas, v antView, lay *antLayout) {
	for _, sg := range lay.twig {
		ax, ay := v.at(sg.x0, sg.y0)
		bx, by := v.at(sg.x1, sg.y1)
		pad := float64(sg.r*v.sx) + 1
		for y := int(math.Min(ay, by) - pad); y <= int(math.Max(ay, by)+pad); y++ {
			for x := int(math.Min(ax, bx) - pad); x <= int(math.Max(ax, bx)+pad); x++ {
				if !v.in(x, y) {
					continue
				}
				wx, wy := v.world(x, y)
				d2 := antSegDist2(sg, wx, wy)
				if d2 >= float64(sg.r*sg.r) {
					continue
				}
				// Grey bark at the edges, the wood showing brown along the middle.
				ink := inkNear
				if hash01(y*c.w+x, 1621) < 0.25 {
					ink = inkMid
				}
				if d2 < float64(float64(0.3*sg.r)*sg.r) && hash01(y*c.w+x, 1623) < 0.7 {
					c.use(matAntNest)
				} else {
					c.use(matAntStone)
				}
				c.set(x, y, ink)
			}
		}
	}
	c.use(matAntStone)
	for i, p := range lay.pebbles {
		px, py := v.at(p.x, p.y)
		rx, ry := float64(p.r*v.sx)+1, float64(p.r*v.sy)+1
		for y := int(py - ry); y <= int(py+ry); y++ {
			for x := int(px - rx); x <= int(px+rx); x++ {
				if !v.in(x, y) {
					continue
				}
				wx, wy := v.world(x, y)
				dx, dy := wx-p.x, wy-p.y
				d := math.Sqrt(float64(dx*dx)+float64(dy*dy)) / p.r
				if d >= 1 {
					continue
				}
				// Lit from the upper left: a dithered body, denser towards the light, and a
				// small bright highlight.
				lit := float64(-(dx + dy) / p.r * 0.5)
				hx, hy := dx/p.r+0.35, dy/p.r+0.35
				h := hash01(y*c.w+x+i*7, 1622)
				switch {
				case float64(hx*hx)+float64(hy*hy) < 0.09:
					c.set(x, y, inkNear)
				case h < 0.42+float64(0.4*lit):
					c.set(x, y, inkMid)
				}
			}
		}
	}
}

// drawFood: the sugar cube (shrinking, crumbs scattered round it as it's nibbled), seed piles
// (seeds going one by one) and crumbs; and a dropped crumb's puff of dust as it lands.
func (s *antsBio) drawFood(c *dotCanvas, v antView) {
	for fi := range s.foods {
		f := &s.foods[fi]
		if !f.active {
			continue
		}
		frac := float64(f.amount) / float64(f.max)
		px, py := v.at(f.x, f.y)
		age := s.step - f.born
		appear := 1.0
		if f.slot >= 0 {
			appear = smoothstep(0, 30, float64(age))
		}
		salt := uint32(1700 + fi*13 + f.born&0xFFF)
		switch f.kind {
		case foodSugar:
			// Loose grains first, then the cube over them.
			loose := 4 + int(18*(1-frac))
			c.use(matAntSugar)
			for k := 0; k < loose; k++ {
				a := float64(2*math.Pi) * hash01(k, salt)
				r := 0.02 + float64(0.035*hash01(k, salt+1))
				x, y := v.at(f.x+float64(r*math.Cos(a)), f.y+float64(r*math.Sin(a)))
				if hash01(k, salt+2) < appear {
					c.set(roundInt(x), roundInt(y), inkNear)
				}
			}
			side := 0.014 + float64(0.03*math.Sqrt(frac))
			hx, hy := float64(side*v.sx)/2, float64(side*v.sy)/2
			xa, xb := int(math.Round(px-hx)), int(math.Round(px+hx))
			ya, yb := int(math.Round(py-hy)), int(math.Round(py+hy))
			for y := ya; y <= yb; y++ {
				for x := xa; x <= xb; x++ {
					if hash01(y*c.w+x, salt+3) >= appear {
						continue
					}
					// Nibbled corners.
					if (x == xb && y == ya && frac < 0.7) || (x == xa && y == yb && frac < 0.4) {
						continue
					}
					c.set(x, y, inkLight)
				}
			}
		case foodSeeds:
			n := 1 + int(math.Ceil(15*frac))
			c.use(matAntSeed)
			for k := 0; k < n; k++ {
				if hash01(k, salt+4) >= appear {
					continue
				}
				a := float64(2*math.Pi) * hash01(k, salt)
				r := float64(0.034 * math.Sqrt(hash01(k, salt+1)))
				x, y := v.at(f.x+float64(r*math.Cos(a)), f.y+float64(r*math.Sin(a)))
				ix, iy := roundInt(x), roundInt(y)
				c.set(ix, iy, inkLight)
				switch int(hash01(k, salt+2) * 3) {
				case 0:
					c.set(ix+1, iy, inkNear)
				case 1:
					c.set(ix, iy+1, inkNear)
				default:
					c.set(ix+1, iy+1, inkNear)
				}
			}
		default:
			r := 0.012 + float64(0.02*math.Sqrt(frac))
			rx, ry := float64(r*v.sx)+1, float64(r*v.sy)+1
			for y := int(py - ry); y <= int(py+ry); y++ {
				for x := int(px - rx); x <= int(px+rx); x++ {
					wx, wy := v.world(x, y)
					dx, dy := wx-f.x, wy-f.y
					edge := float64(r * (0.75 + float64(0.5*antNoise(float64(math.Atan2(dy, dx)*1.6)+3, salt))))
					if float64(dx*dx)+float64(dy*dy) >= float64(edge*edge) {
						continue
					}
					if hash01(y*c.w+x, salt+5) < 0.18 {
						c.use(matAntSugar) // flecks of sugar in the crumb
					} else {
						c.use(matAntSeed)
					}
					c.set(x, y, inkLight)
				}
			}
			// The crumb lands: a ring of dust puffs out and settles.
			if age < pixelEventTicks {
				t := float64(age) / pixelEventTicks
				ring := 0.03 + float64(0.09*math.Sqrt(t)) + r
				c.use(matFlash)
				const n = 26
				for k := 0; k < n; k++ {
					if hash01(k, salt+6) > 1-t {
						continue // puffs settle one by one
					}
					a := float64(2*math.Pi*float64(k)/n) + float64(0.2*hash01(k, salt+7))
					rr := float64(ring * (0.85 + float64(0.3*hash01(k, salt+8))))
					x, y := v.at(f.x+float64(rr*math.Cos(a)), f.y+float64(rr*math.Sin(a)))
					ink := inkLight
					if t > 0.5 {
						ink = inkNear
					}
					c.set(roundInt(x), roundInt(y), ink)
				}
			}
		}
	}
}

// drawAnts: each forager a short dash along its heading; a laden one with its load (a white
// grain of sugar, a pale seed) held out in front.
func (s *antsBio) drawAnts(c *dotCanvas, v antView) {
	for i := range s.ants {
		a := &s.ants[i]
		if a.state == antIn {
			continue
		}
		px, py := v.at(a.x, a.y)
		hx, hy := math.Cos(a.th), math.Sin(a.th)
		x0, y0 := roundInt(px), roundInt(py)
		if !v.in(x0, y0) {
			continue
		}
		c.use(matAnt)
		c.set(x0, y0, inkHero)
		c.set(roundInt(px-float64(1.1*hx)), roundInt(py-float64(1.1*hy)), inkHero)
		if a.state == antCarry {
			if a.load == foodSugar {
				c.use(matAntSugar)
			} else {
				c.use(matAntSeed)
			}
			c.set(roundInt(px+float64(1.1*hx)), roundInt(py+float64(1.1*hy)), inkLight)
		}
	}
}
