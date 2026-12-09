package pixel

import "math"

// Drawing /pixel mandelbrot. Two things are read off every dot outside the set:
//   - its smooth escape count ν: colour and tone. The ramp runs from deep indigo far out
//     through violet and magenta to amber and pale gold at the set, so each colour band is
//     an equipotential wrapping round it; the bands far out are a faint stipple, denser and
//     warmer further in.
//   - its distance to the set, in dots. Where the boundary passes within half a dot the
//     set's dust is drawn as a lace, its colour still following ν so the spirals inside it
//     read; a faint glow falls off around it, and a few dots right on the filaments spark.
// The set itself is dark.

var (
	mbRamp      = [9]pixelMat{matMbIndigo, matMbViolet, matMbPurple, matMbPlum, matMbMagenta, matMbRose, matMbAmber, matMbGold, matMbPale}
	mbJuliaRamp = [9]pixelMat{matMbIndigo, matMbIndigo, matMbViolet, matMbViolet, matMbJulia, matMbJulia, matMbJulia, matMbJuliaHi, matMbJuliaHi}
)

// mbTone turns ν into a place on the ramp (0 far out … 1 at the set) by equalising the
// frame's own histogram of ν: each band of the ramp covers an equal share of the plane in
// view, so the colours spread evenly at any depth.
type mbTone struct {
	lo   float64
	cdf  [mbToneBins + 1]float64 // over the whole plane in view…
	dust [mbToneBins + 1]float64 // …and over the set's dust alone

	// broad is the dust's tone blurred over a dozen dots, on the 4-dot lattice: inside the
	// dust ν changes from dot to dot as chaotically as the filaments do, so the dust takes its
	// colour from this instead, and the spiral arms shade smoothly along their length.
	broad  []float64
	bw, bh int
}

// broadAt samples the blurred dust tone at dot (x, y).
func (m *mbTone) broadAt(x, y int) float64 {
	gx, gy := x>>2, y>>2
	tx, ty := float64(x&3)*0.25, float64(y&3)*0.25
	i := gy*m.bw + gx
	return mbBilerp(m.broad[i], m.broad[i+1], m.broad[i+m.bw], m.broad[i+m.bw+1], tx, ty)
}

const (
	mbToneBins  = 128
	mbToneScale = 18.0 // bins per unit of ln(1 + ν − lo)
)

func (m *mbTone) bin(nu float64) float64 {
	d := nu - m.lo
	if d < 0 {
		d = 0
	}
	return float64(mbLog(1+d) * mbToneScale)
}

func (m *mbTone) tone(nu float64) float64 { return m.lookup(&m.cdf, nu) }

// dustTone places ν among the dust's own: the colour bands within the set's filaments.
func (m *mbTone) dustTone(nu float64) float64 { return m.lookup(&m.dust, nu) }

func (m *mbTone) lookup(cdf *[mbToneBins + 1]float64, nu float64) float64 {
	b := m.bin(nu)
	if b >= mbToneBins {
		return 1
	}
	i := int(b)
	fr := b - float64(i)
	return cdf[i] + float64((cdf[i+1]-cdf[i])*fr)
}

// mbToneFor builds the tone map from every other dot of field f inside box.
func mbToneFor(f *mbField, box mbBox) *mbTone {
	m := &mbTone{}
	x0, y0 := max(box.x0, 0)&^1, max(box.y0, 0)&^1
	x1, y1 := min(box.x1, f.w), min(box.y1, f.h)
	lo := math.Inf(1)
	for y := y0; y < y1; y += 2 {
		for x := x0; x < x1; x += 2 {
			if kind, nu, _ := f.at(x, y); kind == mbOut && nu < lo {
				lo = nu
			}
		}
	}
	if math.IsInf(lo, 1) {
		lo = 0
	}
	m.lo = lo
	var hist, dust [mbToneBins]int
	for y := y0; y < y1; y += 2 {
		for x := x0; x < x1; x += 2 {
			kind, nu, d := f.at(x, y)
			if kind != mbOut {
				continue
			}
			b := min(int(m.bin(nu)), mbToneBins-1)
			hist[b]++
			if d < f.dust {
				dust[b]++
			}
		}
	}
	mbCumulate(&m.cdf, &hist)
	mbCumulate(&m.dust, &dust)
	m.blur(f)
	return m
}

// blur builds the broad tone: the dust tone at each lattice point (the set's body and the
// undecided count as the top of the ramp), averaged over the 3×3 lattice points round it.
func (m *mbTone) blur(f *mbField) {
	m.bw, m.bh = f.w/4+2, f.h/4+2
	raw := make([]float64, m.bw*m.bh)
	lastX, lastY := (f.w+3)/4*4, (f.h+3)/4*4 // the field's last lattice column and row
	for gy := 0; gy < m.bh; gy++ {
		for gx := 0; gx < m.bw; gx++ {
			x, y := min(gx*4, lastX), min(gy*4, lastY)
			kind, nu, _ := f.at(x, y)
			v := 1.0
			if kind == mbOut {
				v = m.dustTone(nu)
			}
			raw[gy*m.bw+gx] = v
		}
	}
	m.broad = make([]float64, len(raw))
	for gy := 0; gy < m.bh; gy++ {
		for gx := 0; gx < m.bw; gx++ {
			sum, n := 0.0, 0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if x, y := gx+dx, gy+dy; x >= 0 && y >= 0 && x < m.bw && y < m.bh {
						sum += raw[y*m.bw+x]
						n++
					}
				}
			}
			m.broad[gy*m.bw+gx] = sum / float64(n)
		}
	}
}

// mbCumulate turns a histogram into its cumulative distribution.
func mbCumulate(cdf *[mbToneBins + 1]float64, hist *[mbToneBins]int) {
	n := 0
	for _, v := range hist {
		n += v
	}
	if n == 0 {
		n = 1
	}
	acc := 0
	for i, v := range hist {
		acc += v
		cdf[i+1] = float64(acc) / float64(n)
	}
}

// mbLayer is one picture to paint from: a field, its tone map and its colours.
type mbLayer struct {
	f    *mbField
	tone *mbTone
	ramp *[9]pixelMat
}

// paint draws dot (x, y) from the layer; faint (outside the open area) is only a sparse, dim
// indigo stipple.
//
// Structure is the hero. Where the set comes within mbDust dots (the distance estimate,
// interpolated between samples, so its contour is smooth) it is drawn as a silhouette: a
// crisp outline in gold and amber, a dim plum half-tone inside it (at braille resolution
// the filaments themselves are finer than a dot, so they are drawn as the shapes they make,
// not as speckle). The set's dark body has a gold rim. Round the silhouettes a thin glow
// fades into the open plane, which is a quiet indigo-violet stipple in the equipotential
// bands.
func (l *mbLayer) paint(c *dotCanvas, x, y int, faint bool) {
	kind, nu, d := l.f.at(x, y)
	if faint {
		if kind != mbIn && hash01(y*7919+x, 7105) < 0.022 {
			c.use(matMbIndigo)
			c.set(x, y, inkFar)
		}
		return
	}
	th := (bayer4[y&3][x&3] + 0.5) / 16
	t := 1.0
	switch kind {
	case mbIn:
		return
	case mbEdge:
		d = 0
	default:
		t = l.tone.tone(nu)
	}
	ramp := l.ramp
	// The rim: a dot touching the set's dark body, so every bulb has a crisp edge.
	if l.f.touchesInside(x, y) {
		c.use(ramp[7])
		c.set(x, y, inkNear)
		return
	}
	dust := l.f.dust
	if d < dust {
		tb := l.tone.broadAt(x, y)
		if l.f.dustEdge(x, y, dust) {
			// The silhouette's outline: gold where the set is densest, amber elsewhere.
			c.use(ramp[6+int(float64(tb*1.99))])
			c.set(x, y, inkNear)
			return
		}
		// Inside it a calm half-tone, a touch denser where the filaments are closest.
		if float64(0.14+float64(0.16*tb)+float64(0.1*clampF(1-d*2, 0, 1))) > th {
			c.use(ramp[3+int(float64(tb*1.99))])
			c.set(x, y, inkMid)
		}
		return
	}
	// The glow round the silhouettes, thinning out over a few dots…
	tt := float64(t * 8)
	i := int(tt)
	band := tt - float64(i)
	open := float64(0.02+float64(0.06*t)) * float64(0.6+float64(0.8*band))
	glow := 0.0
	if d < 10 {
		glow = float64(0.3 * mbExp(-(d-dust)/1.6))
	}
	if glow > open && glow > th {
		c.use(ramp[2+min(i/4, 1)])
		c.set(x, y, inkFar)
		return
	}
	// …and the open plane: a quiet stipple in the equipotential bands.
	if open > th {
		c.use(ramp[min(i/2, 3)])
		c.set(x, y, inkFar)
	}
}

// mbGeometry places the dive on the canvas: the frame the opening view fills, and the box
// drawn in full (beyond it, in the TUI, only a faint texture).
func mbGeometry(c *dotCanvas, an spaceAnchor) (mbFrame, mbBox) {
	w, h := float64(c.w), float64(c.h)
	var fr mbFrame
	var box mbBox
	if an.r >= 30 && an.bottom-an.top >= 40 && an.cx > w*0.55 { // the open column beside the prose
		top, bottom := an.top, math.Min(an.bottom, h)
		fr = mbFrame{gx: an.cx, gy: (top + bottom) / 2, hx: an.r, hy: (bottom - top) / 2}
		box = mbBox{int(an.cx-an.r) - 2, int(top), int(an.cx+an.r) + 3, int(bottom)}
	} else {
		top, bottom := an.chatTop, math.Min(an.chatBottom, h)
		fr = mbFrame{gx: w / 2, gy: (top + bottom) / 2, hx: w / 2, hy: (bottom - top) / 2}
		box = mbBox{0, 0, c.w, c.h}
	}
	fr.upright = fr.hy > float64(1.25*fr.hx)/mbStretch
	return fr, box
}

// mbCap is the step cap at u: deeper views need longer orbits to tell the set's dust from
// the set.
func mbCap(u float64) int {
	if u < 0 {
		u = 0
	}
	return 200 + int(float64(720*u))
}

// The memo: a few fields, keyed by everything that decides them.
type mbMemoKey struct {
	w, h   int
	v      mbView
	box    mbBox
	julia  bool
	jx, jy float64
}

type mbMemoEntry struct {
	key  mbMemoKey
	used int
	f    mbField
	tone *mbTone
}

type mbMemo struct {
	e     [3]mbMemoEntry
	clock int
}

// layer is the picture for key, computed unless the memo holds it.
func (m *mbMemo) layer(key mbMemoKey, ramp *[9]pixelMat) mbLayer {
	m.clock++
	slot := 0
	for i := range m.e {
		if m.e[i].tone != nil && m.e[i].key == key {
			m.e[i].used = m.clock
			return mbLayer{f: &m.e[i].f, tone: m.e[i].tone, ramp: ramp}
		}
		if m.e[i].used < m.e[slot].used {
			slot = i
		}
	}
	e := &m.e[slot]
	e.key, e.used = key, m.clock
	var target *mbTarget
	if !key.julia {
		target = &mbSeahorse
	}
	e.f.compute(key.v, key.w, key.h, key.box, target, key.julia, key.jx, key.jy)
	e.tone = mbToneFor(&e.f, key.box)
	return mbLayer{f: &e.f, tone: e.tone, ramp: ramp}
}

// diveLayer is the dive's picture at u.
func (s *mandelbrotBio) diveLayer(c *dotCanvas, fr mbFrame, box mbBox, u float64) mbLayer {
	v := mbSeahorse.view(fr, u)
	v.maxIt = mbCap(u)
	return s.memo.layer(mbMemoKey{w: c.w, h: c.h, v: v, box: box}, &mbRamp)
}

// juliaLayer is the Julia set of j, framed like the opening view.
func (s *mandelbrotBio) juliaLayer(c *dotCanvas, fr mbFrame, box mbBox, j mbJulia) mbLayer {
	k := fr.fit(1.7, 1.15)
	ax, ay := fr.turn(k, 0)
	v := mbView{gx: fr.gx, gy: fr.gy, ax: ax, ay: ay, maxIt: 900}
	return s.memo.layer(mbMemoKey{w: c.w, h: c.h, v: v, box: box, julia: true, jx: j.cx, jy: j.cy}, &mbJuliaRamp)
}

func drawMandelbrot(c *dotCanvas, an spaceAnchor, st ambientState, s *mandelbrotBio) {
	fr, box := mbGeometry(c, an)
	u := mbClock(st)
	// The dive, and over the hand-over the whole set dissolving in.
	var deep, whole mbLayer
	fade := 0.0
	switch {
	case u < mbSeamA:
		deep = s.diveLayer(c, fr, box, u)
	case u >= mbSeamB:
		whole = s.diveLayer(c, fr, box, u-1)
		fade = 1
	default:
		deep = s.diveLayer(c, fr, box, u)
		whole = s.diveLayer(c, fr, box, u-1)
		fade = mbSmooth(mbSeamA, mbSeamB, u)
	}
	// The hand-over's clearing is centred on the minibrot, which (as the dive's fixed point
	// F) sits at the same dot all the way down; it reaches the frame's far corner by the end.
	cx, cy := mbSeahorse.view(fr, u).dot(mbSeahorse.fx, mbSeahorse.fy)
	ex, ey := math.Abs(cx-fr.gx)+fr.hx, math.Abs(cy-fr.gy)+fr.hy
	front := float64(float64(math.Sqrt(float64(ex*ex)+float64(ey*ey))+8) * fade)
	// Enter's Julia set: blooming out from its c (where c lies in the view, held inside the
	// frame), holding, then dissolving away.
	var jl mbLayer
	bloom, gone, bx, by := -1.0, 0.0, fr.gx, fr.gy
	j, hasJulia := s.activeJulia(st)
	if hasJulia {
		jl = s.juliaLayer(c, fr, box, j)
		v := mbSeahorse.view(fr, mbShownU(u))
		px, py := v.dot(j.cx, j.cy)
		bx = clampF(px, fr.gx-fr.hx, fr.gx+fr.hx)
		by = clampF(py, fr.gy-fr.hy, fr.gy+fr.hy)
		ex, ey := math.Abs(bx-fr.gx)+fr.hx, math.Abs(by-fr.gy)+fr.hy
		reach := float64(math.Sqrt(float64(ex*ex)+float64(ey*ey)) * 1.1)
		bloom = float64(reach * mbSmooth(0, mbJuliaIn, float64(j.age+1)))
		gone = clampF(float64(j.age-mbJuliaIn-mbJuliaHold+1)/mbJuliaOut, 0, 1)
	}
	edge := mbFeather(box, c)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			faint := !box.has(x, y) || (edge && hash01(y*7919+x, 7117) < mbFade(box, x, y))
			h := hash01(y*7919+x, 7111)
			if hasJulia && hash01(y*7919+x, 7113) >= gone {
				dx, dy := float64(x)+0.5-bx, float64(y)+0.5-by
				r := math.Sqrt(float64(dx*dx) + float64(dy*dy))
				if r < float64(bloom*float64(0.88+float64(0.24*h))) {
					jl.paint(c, x, y, faint)
					continue
				}
			}
			switch {
			case fade >= 1:
				whole.paint(c, x, y, faint)
			case fade <= 0:
				deep.paint(c, x, y, faint)
			default:
				// A clearing spreads out from the minibrot: inside its soft front the
				// whole set, beyond it the deep view's tangle.
				dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
				r := math.Sqrt(float64(dx*dx) + float64(dy*dy))
				if r < float64(front+float64(14*(h-0.5))) {
					whole.paint(c, x, y, faint)
				} else {
					deep.paint(c, x, y, faint)
				}
			}
		}
	}
	if hasJulia && j.age < mbJuliaIn {
		// The point whose Julia set it is: a ring closing in on it as the bloom opens.
		c.use(matMbOrbit)
		c.ring(roundInt(bx), roundInt(by), 2+(mbJuliaIn-j.age), inkLight)
	}
}

// mbFeather reports a detail box that doesn't fill the canvas: its edges are feathered into
// the faint texture beyond it.
func mbFeather(box mbBox, c *dotCanvas) bool {
	return box.x0 > 0 || box.y0 > 0 || box.x1 < c.w || box.y1 < c.h
}

// mbFade is how far dot (x, y) has faded towards the faint texture beyond the box's left
// and right edges: 1 at the edge, 0 from 12 dots in.
func mbFade(box mbBox, x, y int) float64 {
	e := min(x-box.x0, box.x1-1-x)
	return clampF(1-float64(e)/12, 0, 1)
}

// mbSmooth is smoothstep with its products rounded on their own (FMA-safe).
func mbSmooth(e0, e1, x float64) float64 {
	t := clampF((x-e0)/(e1-e0), 0, 1)
	return float64(t*t) * (3 - float64(2*t))
}
