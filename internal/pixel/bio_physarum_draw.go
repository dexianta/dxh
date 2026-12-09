package pixel

import (
	"fmt"
	"math"
)

// Drawing the dish: the grid is mapped onto a round Petri dish fitted to the open area, and
// sampled per dot (bilinear, in fixed point) so tubes stay smooth at any size.

// phView places the dish on the canvas.
type phView struct {
	cx, cy float64 // the dish's centre (dots)
	rx, ry float64 // its radius across and down (dots); dots are a little narrower than tall
}

func physarumFrame(c *dotCanvas, an spaceAnchor) phView {
	w := float64(c.w)
	openH := an.bottom - an.top
	if an.r >= 30 && openH >= 40 && an.cx > w*0.55 { // the open column beside the prose
		r := math.Min(an.r/snStretch, openH/2) * 0.94
		return phView{cx: an.cx, cy: an.top + openH/2, rx: r * snStretch, ry: r}
	}
	r := math.Max(12, math.Min(an.r/snStretch, openH/2)*0.92) // never a dish too small to draw
	return phView{cx: an.cx, cy: an.cy, rx: r * snStretch, ry: r}
}

// phSampler reads the grid's fields at a dot: positions are grid units ×256.
type phSampler struct {
	col, row []int32 // grid position of each dot column / row (×256)
}

func newPhSampler(c *dotCanvas, v phView) phSampler {
	sx := float64(phDishR) * phOne / v.rx
	sy := float64(phDishR) * phOne / v.ry
	s := phSampler{col: make([]int32, c.w), row: make([]int32, c.h)}
	for x := range s.col {
		s.col[x] = int32(math.Floor(float64((float64(x)+0.5-v.cx)*sx))) + phMid*phOne
	}
	for y := range s.row {
		s.row[y] = int32(math.Floor(float64((float64(y)+0.5-v.cy)*sy))) + phMid*phOne
	}
	return s
}

// bilinear samples field f at grid position (gx, gy) ×256 (cell centres at +128).
func phBilinear(f []int32, gx, gy int32) int32 {
	u, v := gx-128, gy-128
	x0, y0 := int(u>>8), int(v>>8)
	fx, fy := int64(u&255), int64(v&255)
	at := func(x, y int) int64 {
		if x < 0 || y < 0 || x >= phN || y >= phN {
			return 0
		}
		return int64(f[y*phN+x])
	}
	a, b := at(x0, y0), at(x0+1, y0)
	c, d := at(x0, y0+1), at(x0+1, y0+1)
	top := a*(256-fx) + b*fx
	bot := c*(256-fx) + d*fx
	return int32((top*(256-fy) + bot*fy) >> 16)
}

func phBilinear16(f []uint16, gx, gy int32) int32 {
	u, v := gx-128, gy-128
	x0, y0 := int(u>>8), int(v>>8)
	fx, fy := int32(u&255), int32(v&255)
	at := func(x, y int) int32 {
		if x < 0 || y < 0 || x >= phN || y >= phN {
			return 0
		}
		return int32(f[y*phN+x])
	}
	a, b := at(x0, y0), at(x0+1, y0)
	c, d := at(x0, y0+1), at(x0+1, y0+1)
	top := a*(256-fx) + b*fx
	bot := c*(256-fx) + d*fx
	return (top*(256-fy) + bot*fy) >> 16
}

// phGrain is a fixed per-dot random threshold in [0, 256): stochastic dithering that reads as
// organic grain, not a grid, and stays put from frame to frame.
func phGrain(x, y int) int32 { return int32(phHash(uint32(x)*7919+uint32(y), 0xA6A2) & 255) }

// Trail levels (smoothed trail units) for the drawing.
const (
	phLvFilm = 260  // the faintest film of plasmodium: exploring threads
	phLvTube = 520  // enough to be a tube
	phLvMain = 1500 // a main tube, carrying the most
	phCap    = 3200 // beyond this (on and around the oats) it's all one mass

	phSurgeWidth = 12 * 16 // the streaming band's half-width (cells ×16)
)

// phTubes finds the tubes: the trail is blurred once (and capped: on and around the oats it
// is all one mass), its ridges — cells higher than their neighbours on both sides in some
// direction — are the tubes' centre lines, and each ridge cell stamps a rounded profile
// whose radius grows with what the tube carries. It returns the profile (256 on a centre
// line, falling to 0 at the tube's wall) and the blurred trail.
func phTubes(sim *physarumSim) (prof, sm []int32) {
	f := sim.disp
	a := make([]int32, phCells)
	sm = make([]int32, phCells)
	for i := range a {
		a[i] = min(f[i], phCap)
	}
	blur := func(src, dst []int32) {
		for y := 1; y < phN-1; y++ {
			for x := 1; x < phN-1; x++ {
				i := y*phN + x
				dst[i] = (src[i-phN-1] + src[i-phN] + src[i-phN+1] + src[i-1] + src[i] + src[i+1] + src[i+phN-1] + src[i+phN] + src[i+phN+1]) / 9
			}
		}
	}
	blur(a, sm)
	blur(sm, a)
	copy(sm, a)
	prof = a
	for i := range prof {
		prof[i] = 0
	}
	for y := 2; y < phN-2; y++ {
		for x := 2; x < phN-2; x++ {
			i := y*phN + x
			v := sm[i]
			if v < phLvTube {
				continue
			}
			if phNearOat(sim, int32(x), int32(y), 3) {
				continue // the mass around a flake is drawn as its collar, not as tubes
			}
			ridge := false
			for _, d := range [4]int{1, phN, phN + 1, phN - 1} {
				if v >= sm[i-d] && v >= sm[i+d] && v >= sm[i-2*d] && v >= sm[i+2*d] && v > (sm[i-2*d]+sm[i+2*d])/2+v/32 {
					ridge = true
					break
				}
			}
			if !ridge {
				continue
			}
			str := min(256, (v-phLvTube)*256/(phCap-phLvTube))
			r := 150 + str*260/256 // the tube's radius, cells ×256
			reach := int(r>>8) + 1
			for dy := -reach; dy <= reach; dy++ {
				for dx := -reach; dx <= reach; dx++ {
					d := isqrt(int32((dx*dx + dy*dy) << 16))
					if d >= r {
						continue
					}
					j := i + dy*phN + dx
					prof[j] = max(prof[j], (r-d)*256/r)
				}
			}
		}
	}
	return prof, sm
}

func drawPhysarum(c *dotCanvas, an spaceAnchor, sim *physarumSim, st ambientState) {
	v := physarumFrame(c, an)
	sp := newPhSampler(c, v)
	const r2 = int64(phDishR*phOne) * int64(phDishR*phOne)
	prof, sm := phTubes(sim)
	// Shuttle streaming: the cytoplasm surges out along the tubes from the pacemaker and back
	// again; a swelling band of brighter plasmodium rides it.
	surge := sim.reach * (256 - phCos[sim.wave*256/phWavePeriod]) / 512

	// Agar texture over the whole canvas: very sparse faint specks.
	c.use(matPhAgar)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			if phHash(uint32(x)*7919+uint32(y), 0xA6A3)&1023 < 5 {
				c.set(x, y, inkFar)
			}
		}
	}
	// The dish's glass rim.
	for a := 0.0; a < 2*math.Pi; a += 0.9 / v.ry {
		x, y := v.cx+float64(math.Cos(a)*(v.rx+2)), v.cy+float64(math.Sin(a)*(v.ry+2))
		lit := math.Cos(a+2.3) > 0.55 // catching the light, upper left
		if !lit && int(a*v.ry/0.9)%3 != 0 {
			continue
		}
		c.use(matPhAgar)
		ink := inkFar
		if lit {
			ink = inkMid
		}
		c.set(roundInt(x), roundInt(y), ink)
	}

	y0, y1 := max(0, int(v.cy-v.ry-1)), min(c.h-1, int(v.cy+v.ry+1))
	x0, x1 := max(0, int(v.cx-v.rx-1)), min(c.w-1, int(v.cx+v.rx+1))
	for y := y0; y <= y1; y++ {
		gy := sp.row[y]
		for x := x0; x <= x1; x++ {
			gx := sp.col[x]
			dx, dy := int64(gx-phMid*phOne), int64(gy-phMid*phOne)
			if dx*dx+dy*dy > r2 {
				continue
			}
			t := phBilinear(sim.disp, gx, gy)
			g := phGrain(x, y)
			if o, in := phOatAt(sim, gx, gy, 0); o != nil {
				drawPhOatDot(c, x, y, o, in, g, t)
				continue
			}
			if o, in := phOatAt(sim, gx, gy, 3*phOne); o != nil && o.live() && o.reached != 0 {
				// The plasmodium gathered round a flake it is feeding on.
				if in > 0 && g < 30+in*3/4 {
					c.use(matPhYellow)
					c.set(x, y, inkNear)
					continue
				}
			}
			if p := phBilinear(prof, gx, gy); p > 0 {
				// A tube: rounded like a cylinder, bright along its crown, darker at its walls.
				tc := phBilinear(sm, gx, gy)
				pulse := int32(0)
				if d := sim.dist[int(gy>>8)*phN+int(gx>>8)]; d >= 0 {
					u := (d - surge) * 16 / phSurgeWidth
					pulse = max(0, 256-u*u)
				}
				switch {
				case p >= 150-pulse/4:
					ink, mat := inkNear, matPhYellow
					if tc >= phLvMain || pulse > 128 {
						ink = inkLight
					}
					if pulse > 96 || phBilinear16(sim.slime, gx, gy) < 1600 {
						mat = matPhLemon
					}
					c.use(mat)
					c.set(x, y, ink)
				case p >= 70:
					c.use(matPhGold)
					c.set(x, y, inkNear)
				default:
					c.use(matPhOchre)
					c.set(x, y, inkMid)
				}
				continue
			}
			if fan := phBilinear(sim.fan, gx, gy); fan >= 700 {
				// The foraging front: fine threads fanning out over fresh agar.
				c.use(matPhLemon)
				ink := inkMid
				if fan >= 2000 {
					ink = inkNear
				}
				c.set(x, y, ink)
				continue
			}
			if t >= phLvFilm {
				if g < min(22, (t-phLvFilm)*22/(phLvTube-phLvFilm)) {
					c.use(matPhOchre)
					c.set(x, y, inkFar)
				}
				continue
			}
			if sl := phBilinear16(sim.slime, gx, gy); sl > 600 && g < (sl-600)/96 {
				c.use(matPhSlime)
				c.set(x, y, inkFar)
				continue
			}
			if phHash(uint32(x)*7919+uint32(y), 0xA6A4)&1023 < 6 {
				c.use(matPhAgar)
				c.set(x, y, inkFar)
			}
		}
	}
	drawPhDrop(c, v, sim, st)
}

// phOatAt is the flake (if any) at grid position (gx, gy) ×256: a rolled oat is an irregular,
// slightly lumpy oval, each turned its own way.
func phOatAt(sim *physarumSim, gx, gy, grow int32) (*phOat, int32) {
	for k := range sim.oats {
		o := &sim.oats[k]
		if !o.used {
			continue
		}
		if in := phOatInside(o, gx, gy, grow); in > 0 {
			return o, in
		}
	}
	return nil, 0
}

// phNearOat reports whether cell (x, y) is within pad cells of a flake's edge.
func phNearOat(sim *physarumSim, x, y, pad int32) bool {
	for k := range sim.oats {
		o := &sim.oats[k]
		if !o.used {
			continue
		}
		dx, dy, r := x-o.x, y-o.y, o.r+pad
		if dx*dx+dy*dy <= r*r {
			return true
		}
	}
	return false
}

// phOatInside is how far inside flake o the point (gx, gy) ×256 lies: 256 at the middle, 0 at
// (or beyond) the edge.
func phOatInside(o *phOat, gx, gy, grow int32) int32 {
	dx, dy := gx-o.x*phOne-128, gy-o.y*phOne-128
	r := o.r*phOne + 96 + grow
	if dx > r+r/2 || dx < -r-r/2 || dy > r+r/2 || dy < -r-r/2 {
		return 0
	}
	// Turn into the flake's own frame (one of 16 headings) and squash it into an oval.
	h := int(o.shape%16) * (phDirs / 16)
	cs, sn := phDX[h], phDY[h]
	u := (dx*cs + dy*sn) >> 8
	w := (dy*cs - dx*sn) >> 8
	w = w * 256 / 190
	d2 := int64(u)*int64(u) + int64(w)*int64(w)
	// A lumpy edge: the radius wobbles with the angle (octant by octant, smoothly enough).
	oct := 0
	if u < 0 {
		oct |= 1
	}
	if w < 0 {
		oct |= 2
	}
	if absInt32(u) < absInt32(w) {
		oct |= 4
	}
	rr := int64(r) * int64(232+int32((o.shape>>(4+oct*3))&7)*7) / 256
	if o.spent != 0 {
		rr = rr * 210 / 256 // a husk, shrivelled
	}
	if d2 >= rr*rr {
		return 0
	}
	return int32(256 - d2*256/(rr*rr))
}

// drawPhOatDot paints a dot of a flake: pale beige, its rim shaded, and as the plasmodium
// feeds on it a creeping cover of yellow that spreads in from the edge.
func drawPhOatDot(c *dotCanvas, x, y int, o *phOat, in, g, t int32) {
	if o.spent != 0 { // the husk: dry, dull, dotted
		if g < 150 {
			c.use(matPhOatDim)
			c.set(x, y, inkMid)
		}
		return
	}
	eaten := 256 - o.food*256/max(1, o.full)
	if t >= phLvTube && in < 30+eaten*60/256 && g < 90+eaten*60/256 {
		c.use(matPhYellow) // the plasmodium creeping over it
		c.set(x, y, inkLight)
		return
	}
	if in < 40 && g < 128 {
		c.use(matPhOatDim)
		c.set(x, y, inkLight)
		return
	}
	c.use(matPhOat)
	c.set(x, y, inkLight)
}

// phReadout is the HUD: reaching for a dropped flake, linking the flakes up, or — all linked —
// which way the cytoplasm is streaming.
func phReadout(sim *physarumSim) string {
	live := 0
	for k := range sim.oats {
		o := &sim.oats[k]
		if !o.live() {
			continue
		}
		live++
		if o.dropped && o.reached == 0 {
			return "reaching for the new oat"
		}
	}
	if sim.linked < live {
		return fmt.Sprintf("linking %d of %d oats", sim.linked, live)
	}
	way := "out"
	if sim.wave >= phWavePeriod/2 {
		way = "back"
	}
	return fmt.Sprintf("%d oats · streaming %s", live, way)
}

// drawPhDrop draws the moment a flake lands (Enter): a ring spreading over the agar.
func drawPhDrop(c *dotCanvas, v phView, sim *physarumSim, st ambientState) {
	if st.event <= 0 {
		return
	}
	var o *phOat
	for k := range sim.oats {
		if p := &sim.oats[k]; p.used && p.dropped && (o == nil || p.born > o.born) {
			o = p
		}
	}
	if o == nil {
		return
	}
	f := st.eventPhase()
	kx, ky := v.rx/phDishR, v.ry/phDishR
	cx := v.cx + float64((float64(o.x)+0.5-phMid)*kx)
	cy := v.cy + float64((float64(o.y)+0.5-phMid)*ky)
	r := float64(o.r) + 1.5 + float64(f*9)
	c.use(matPhOat)
	ink := inkMid
	if f > 0.5 {
		ink = inkFar
	}
	for a := 0.0; a < 2*math.Pi; a += 1.2 / (r * ky) {
		if f > 0.6 && int(a*r*ky/1.2)%2 == 1 {
			continue
		}
		c.set(roundInt(cx+float64(math.Cos(a)*r*kx)), roundInt(cy+float64(math.Sin(a)*r*ky)), ink)
	}
}
