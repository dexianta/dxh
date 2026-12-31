package pixel

import "math"

// /pixel blackhole as a mixed scene: the braille scene's own sky, dust, jets, tidal stream and
// passing things in dots, and its disk as a fluid in 2×3 blocks.
//
// The gas is dye in the flow. Clouds of it (noise in ln r and the angle round the hole, warped so
// they curl) are carried by the disk's own Keplerian turning: the inner gas laps the outer, so
// every cloud is drawn out into long trailing filaments. A cloud lives one inner orbit, and three
// generations of them overlap, so the flow never winds up tight and never visibly starts again.
// The filaments are lit from the hot middle, as if they had body; at the rim they thin out into
// dots.

// holePx is one pixel that sees the disk, and what about it doesn't change with time.
type holePx struct {
	at          int32 // its place in the lens's window
	lr, phi, om float64
	tone, heat  float64 // brightness g⁴F, tone-mapped; observed temperature
	rim         float64 // 1 inside, down to 0 at the disk's outer edge
	ring        bool
	inX, inY    float64 // towards the hole, on the screen
	fr, fp      float64 // how much of ln r, and of a turn, the pixel covers
	gas         bhGas
}

// holeFluid is the disk's lensing map in blocks, kept while the view stays the same.
type holeFluid struct {
	view bhView
	k    int
	px   []holePx
	void []int32
	d    []float64 // the gas's density, over the window
}

const holeStretch = bhStretch * 4 / fineH // a block is that much narrower than it is tall

// holeRamp is the gas's colour from its coolest shade to its hottest light, in few clean steps:
// the shade leans to violet, not brown, so the gas has depth and the light is the only warm thing.
var holeRamp = func() (out [14]rgb) {
	stops := []struct {
		t float64
		c uint32
	}{{0, 0x1d1430}, {.14, 0x3a1b3d}, {.29, 0x6e2a40}, {.44, 0xab4434}, {.58, 0xd97433}, {.7, 0xf2a04a}, {.82, 0xfbcb80}, {.92, 0xffe7b8}, {1, 0xfff7e4}}
	for i := range out {
		t := float64(i) / float64(len(out)-1)
		for j := 1; j < len(stops); j++ {
			if a, b := stops[j-1], stops[j]; t <= b.t+1e-9 {
				out[i] = hexc(a.c).mix(hexc(b.c), (t-a.t)/(b.t-a.t)).rgb()
				break
			}
		}
	}
	return out
}()

func holeColour(t float64) frgb {
	c := holeRamp[int(clampF(t, 0, 1)*float64(len(holeRamp)-1)+.5)]
	return frgb{float64(c.r), float64(c.g), float64(c.b)}
}

func (h *holeFluid) look(s *holeScene, v bhView, k int) {
	lens := v.lensHD(holeStretch)
	if h.view == lens && h.k == k && h.px != nil {
		return
	}
	m := s.lensAtHD(lens, k, holeStretch)
	h.view, h.k, h.px, h.void = lens, k, h.px[:0], h.void[:0]
	h.d = make([]float64, len(m.at))
	// The sky between the ring and the gas, closed in all round, is dark too: find what the
	// window's edge can reach, and the rest of the sky is it.
	open := make([]bool, len(m.at))
	var todo []int
	reach := func(x, y int) {
		if i := y*lens.w + x; x >= 0 && y >= 0 && x < lens.w && i < len(m.at) && !open[i] && m.at[i] == bhSky {
			open[i] = true
			todo = append(todo, i)
		}
	}
	for x := 0; x < lens.w; x++ {
		reach(x, 0)
		reach(x, lens.h-1)
	}
	for y := 0; y < lens.h; y++ {
		reach(0, y)
		reach(lens.w-1, y)
	}
	for len(todo) > 0 {
		x, y := todo[len(todo)-1]%lens.w, todo[len(todo)-1]/lens.w
		todo = todo[:len(todo)-1]
		reach(x-1, y)
		reach(x+1, y)
		reach(x, y-1)
		reach(x, y+1)
	}
	for i, e := range m.at {
		if e == bhNothing || e == bhSky && !open[i] {
			h.void = append(h.void, int32(i))
		}
		if e < 0 {
			continue
		}
		g := m.gas(int(e))
		dx, dy := lens.cx-float64(i%lens.w)-.5, lens.cy-float64(i/lens.w)-.5
		n := math.Hypot(dx, dy) + 1e-9
		f := bhFlux(g.r) / bhFluxPeak
		h.px = append(h.px, holePx{at: int32(i), lr: g.lr, phi: g.phiT, om: g.omT, tone: g.tone,
			heat: math.Pow(g.g4*f, .25), rim: 1 - smoothstep(math.Log(bhRout*.62), math.Log(bhRout*.99), g.lr),
			ring: g.ring, inX: dx / n, inY: dy / n, gas: g})
		p := &h.px[len(h.px)-1]
		if near := math.Sin(2*math.Pi*g.phiT) * -1; g.ord == 0 && near > 0 {
			p.rim = lerpF(p.rim, 1, smoothstep(.15, .6, near))
		}
		for _, j := range [...]int{i - 1, i + 1, i - lens.w, i + lens.w} {
			if j < 0 || j >= len(m.at) || m.at[j] < 0 {
				continue
			}
			if o := m.gas(int(m.at[j])); o.ord == g.ord && !o.ring {
				d := o.phiT - g.phiT
				p.fr, p.fp = max(p.fr, math.Abs(o.lr-g.lr)), max(p.fp, math.Abs(d-math.Round(d)))
			}
		}
	}
}

// density is how much gas p sees at disk time t, about 0..1.
func (h *holeFluid) density(p *holePx, t float64, salt uint32) float64 {
	const ages = 3
	// The clouds' three sizes: turns of noise in ln r and round the hole, and their weight. One
	// drawn out finer than the pixels can show is left out, or it would twinkle.
	octs := [...]struct{ r, th, w float64 }{{3.4, 4, .50}, {7.5, 9, .32}, {16, 19, .22}}
	sum, w2 := 0.0, 0.0
	for L := 0; L < ages; L++ {
		x := t/bhShearT + float64(L)/ages
		gen := math.Floor(x)
		age := x - gen
		sn := math.Sin(math.Pi * age)
		w := sn * sn
		if w < .004 {
			continue
		}
		s := salt + uint32(int64(wrapModF(gen, 1<<20)))*7 + uint32(L)*101
		// where this gas was when its cloud was new
		turned := p.om * age * bhShearT
		ph := p.phi - turned
		// eddies: the cloud's own slow curl
		c1 := bhNoiseP(p.lr*4+age*.8, ph*6, 6, s+1) - .5
		c2 := bhNoiseP(p.lr*4+9.3, ph*6+age, 6, s+2) - .5
		lr, th := p.lr+.36*c1, ph+.11*c2
		if curl := 1 - smoothstep(.25, .75, max(p.fr*4.5, p.fp*22)); curl > 0 { // and small whirls, as wide as they are long
			lr += .16 * curl * (bhNoiseP(p.lr*4.5-age*1.3, ph*22, 22, s+8) - .5)
			th += .030 * curl * (bhNoiseP(p.lr*4.5+5.7, ph*22+age, 22, s+9) - .5)
		}
		n, kept := 0.0, 0.0
		for i, o := range octs {
			see := 1 - smoothstep(.31, .8, max(p.fr*(o.r+1.5*math.Abs(turned)*o.th), p.fp*o.th))
			if see <= 0 {
				continue
			}
			q := bhNoiseP(lr*o.r+2*c2*float64(i), th*o.th, int(o.th), s+3+uint32(i)) - .5
			if i == 1 { // the middle size as strands: bright where the noise crosses its middle
				q = .5 - 3.4*math.Abs(q)
				q = max(q, -.5)
			}
			n += see * o.w * q
			kept += see * see * o.w * o.w
		}
		sum += w * n * math.Sqrt(.40/max(kept, .16)) // (what's left keeps its strength)
		w2 += w * w
	}
	return clampF(.5+1.75*sum/math.Sqrt(w2), 0, 1)
}

func drawFlatHole(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	w, rows := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, w*rows), reuseMats(mo.hdBuf.dotMat, w*rows)
	dc := &dotCanvas{w: w, h: rows, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
	const up = 4.0 / fineH / 2 // (the anchor comes in half pixels)
	s := &mo.holeHD
	s.flares, s.cam = mo.hole.flares, mo.hole.cam
	now := float64(mo.Tick) + st.part
	field := bhViewFor(dc, spaceAnchor{cx: an.cx / 2, r: an.r / 2, cy: an.cy * up, top: an.top * up, bottom: an.bottom * up,
		chatTop: an.chatTop * up, chatBottom: an.chatBottom * up}).move(st, now)
	_, k, _ := bhCamera(s.camNow(st))
	v := field
	v.s, _, _ = bhGridLook(v, k)
	spots := s.spots(st, mo.Tick)
	surges := field.ambientDiskFlares(st, now)

	// The sky as it was, and what's behind the disk.
	v.drawStars(dc, st)
	v.drawLensedGalaxy(dc, st)
	field.drawCompanion(dc, v, st, now, false)
	v.drawJets(dc, st, now, field.jetPower(st, now, spots))
	f.holeStar(field, v, st, now, false)
	f.holePlanet(field, v, st, now, false)
	f.holeDisk(&mo.fluid, s, v, k, st, spots, surges, dc)
	f.dots(dc)
	clear(dc.ink)
	field.drawCompanion(dc, v, st, now, true)
	f.dotsBefore(dc)
	f.holeStar(field, v, st, now, true)
	f.holePlanet(field, v, st, now, true)
	clear(dc.ink)
	if !holeNoPass {
		field.drawPass(dc, v, st, now)
	}
	f.dotsBefore(dc)
}

var holeNoPass bool // for a test: leave the visitors out

func (f *flatArt) holeDisk(h *holeFluid, s *holeScene, v bhView, k int, st ambientState, spots, surges []bhSpot, dc *dotCanvas) {
	fv := v
	fv.cy, fv.s = v.cy/iceDotH, v.s/iceDotH
	h.look(s, fv, k)
	W := h.view.w
	ox, oy := iround(v.cx)-int(h.view.cx), iround(fv.cy)-int(h.view.cy)
	hide := func(x, y int) { // the sky behind a block
		for j := int(float64(y) * iceDotH); j <= int((float64(y)+.99)*iceDotH); j++ {
			if i := j*dc.w + x; x >= 0 && x < dc.w && j >= 0 && j < dc.h {
				dc.ink[i], dc.mat[i] = inkNone, matNone
			}
		}
	}
	for _, i := range h.void {
		x, y := ox+int(i)%W, oy+int(i)/W
		hide(x, y)
		f.dot(x, y, hexc(0x07070b))
	}
	// At rest the gas creeps a quarter of a pixel a frame: move it when there's something to see.
	const beat = .3
	t := math.Floor(bhClock(st)/beat) * beat
	salt := st.mix(7177)
	for i := range h.d {
		h.d[i] = -1
	}
	for i := range h.px {
		if p := &h.px[i]; !p.ring {
			h.d[p.at] = h.density(p, t, salt)
		}
	}
	at := func(x, y int, def float64) float64 {
		if x < 0 || y < 0 || x >= W || y*W+x >= len(h.d) || h.d[y*W+x] < 0 {
			return def
		}
		return h.d[y*W+x]
	}
	for i := range h.px {
		p := &h.px[i]
		lx, ly := int(p.at)%W, int(p.at)/W
		x, y := ox+lx, oy+ly
		hot, warm, surge := 0.0, 0.0, 0.0
		for _, sp := range spots {
			g := bhSpotGlow(&p.gas, sp)
			hot += g
			if sp.warm {
				warm += g
			}
		}
		for _, sp := range surges {
			surge += bhSpotGlow(&p.gas, sp)
		}
		if p.ring {
			hide(x, y)
			f.dot(x, y, holeColour(.74+.2*p.tone+.3*(hot+surge)))
			continue
		}
		d := h.d[p.at]
		// The side of a filament that faces the hot middle catches its light.
		in := at(lx+iround(p.inX*1.4), ly+iround(p.inY*1.4), d)
		out := at(lx-iround(p.inX*1.4), ly-iround(p.inY*1.4), d)
		relief := clampF((out-in)*1.4, -.4, .4)
		body := smoothstep(.15, .85, d)
		// Bright gas keeps its dark lanes: the light it lets out saturates, the lanes don't.
		gas := (1 - math.Exp(-2.1*p.tone)) * (.30 + .78*body + .46*relief)
		thick := p.rim*1.35 - .35 + .7*(1-p.rim)*(body-.35) - .1*(1-body)
		if thick < .26 || p.rim < .34 { // (the last of it always frays)
			for j := int(math.Ceil(float64(y)*iceDotH - .5)); (float64(j)+.5)/iceDotH < float64(y+1); j++ {
				if h.wisp(p, t, salt+uint32(j&1)) < (thick+.34)*.95 {
					f.c.putDot(x, j, holeColour(.17+.5*gas+.12*p.heat).rgb())
				}
			}
			continue
		}
		hide(x, y)
		c := holeColour(.02 + .22*p.heat + .74*gas + .3*surge)
		if hot > .03 {
			glow := hexc(0xdcebff)
			if warm > .5*hot {
				glow = hexc(0xfff3d6)
			}
			c = c.mix(glow, smoothstep(.03, .42, hot*(.55+.7*body)))
		}
		f.dot(x, y, c)
	}
}

// wisp is a fine grain that rides with the gas.
func (h *holeFluid) wisp(p *holePx, t float64, salt uint32) float64 {
	th := p.phi - p.om*t
	return hash01(int(math.Floor(p.lr*70))*4099+int(math.Floor((th-math.Floor(th))*260)), salt+77)
}

// ball draws a round world in blocks, lit from (lx, ly): its colours run from its dark side to
// its lit edge.
func (f *flatArt) ball(x, y, r, lx, ly, wrap float64, cols []frgb) {
	own := lx == 0 && ly == 0 // it's a sun: darker towards its edge
	n := math.Hypot(lx, ly) + 1e-9
	lx, ly = lx/n, ly/n
	rx, ry := r*holeStretch, r
	x, y = math.Round(x), math.Round(y)
	for Y := int(y - ry - 1); Y <= int(y+ry+1); Y++ {
		for X := int(x - rx - 1); X <= int(x+rx+1); X++ {
			nx, ny := (float64(X)+.5-x)/rx, (float64(Y)+.5-y)/ry
			q := nx*nx + ny*ny
			if q > 1 {
				continue
			}
			l := nx*lx + ny*ly + wrap*math.Sqrt(1-q)
			if own {
				l = 2*math.Sqrt(1-q) - 1
			}
			i := int((l + 1) / 2 * float64(len(cols)))
			f.dot(X, Y, cols[min(max(i, 0), len(cols)-1)])
		}
	}
}

var (
	holeWorld = []frgb{hexc(0x10131f), hexc(0x10131f), hexc(0x182138), hexc(0x2b456f), hexc(0x9c6a45), hexc(0xecb573), hexc(0xffe9c4)}
	holeMoon  = []frgb{hexc(0x23263a), hexc(0x23263a), hexc(0xc9ad8a), hexc(0xf4e3c6)}
	holeGiant = []frgb{hexc(0x8a2f1c), hexc(0xb5461f), hexc(0xdd7230), hexc(0xf4a350), hexc(0xffcf83), hexc(0xffe6b4)}
)

// holeStar is the giant star that feeds the disk, holePlanet the world going round.
func (f *flatArt) holeStar(field, v bhView, st ambientState, now float64, front bool) {
	if x, y, r, fr, ok := field.companionPos(v, st, now); ok && fr == front {
		f.ball(x, y/iceDotH, r*1.12/iceDotH, 0, 0, 0, holeGiant)
	}
}

func (f *flatArt) holePlanet(field, v bhView, st ambientState, now float64, front bool) {
	x, y, r, fr, ok := field.planetOrbit(v, st, now)
	if !ok || fr != front {
		return
	}
	ph := now*(2*math.Pi/bhMoonPeriod) + 1.1 + st.vary(9325, 0)*math.Pi
	mx, my := x+math.Cos(ph)*r*2.25*bhStretch, y+math.Sin(ph)*r*1.15
	moon := func() {
		if r >= 3 {
			f.ball(mx, my/iceDotH, max(1, r*.27)/iceDotH, v.cx-mx, v.cy-my, 0, holeMoon)
		}
	}
	if math.Sin(ph) < 0 {
		moon()
	}
	f.ball(x, y/iceDotH, r/iceDotH, v.cx-x, v.cy-y, .12, holeWorld)
	if math.Sin(ph) >= 0 {
		moon()
	}
}
