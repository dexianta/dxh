package pixel

import "math"

// /pixel embers — a bonfire at night. Crossed logs sit on the ground at the bottom of the open
// space, coals glowing under them and a soft pool of firelight around, and a few flame tongues
// rise out of the stack: white-yellow low over the logs, thinning through orange to red tips
// that lick, merge, split and now and then tear off as a wisp that fades. Embers leave the
// flame tips and drift up on the updraft, wavering (a sway, a slowing climb, now and then a
// swirl) and cooling as they rise: yellow-white, orange, deep red, dark. Typing feeds the
// fire: taller, livelier flames with more tongues, and more embers rising higher. Enter: a
// gust of wind leans the flames over and stretches them out, the coals flare, and a stream of
// extra embers tears off the fire and is carried downwind.
//
// Like rain, it's a pure function of the clock. The flames are noise carried upward on a flow
// clock that runs in real time (the rocket plume's trick), so they stream rather than sparkle,
// and each cell takes one colour from the hottest of its dots. Each ember slot i is reborn
// every period on the ember clock; the age u of its current life (0 at the flame tips, 1 the
// end of its path) sets where it is and how hot. Typing never moves an ember: it runs the
// clock faster, burns each ember longer (so it climbs higher before it goes dark), warms more
// slots into view and throws more two-dot sparks. What typing lights follows the typing-only
// throttle (st.typed), so Enter's gust never lights or puts out a flame or an ember of the
// calm fire: it only adds its own light over it, and leaves nothing behind.

const (
	emberIdleRate = 25.0     // ember clock per unit of drift (one per tick at rest)
	emberTypeRate = 0.25     // ember clock per dot typed (flat out, about 1.8× the rest pace)
	emberLifeFrac = 0.6      // the share of a slot's period its ember burns (the rest it waits)
	emberCutRest  = 0.7      // how far along its path an ember goes dark at rest…
	emberCutFed   = 1.0      // …and when the fire is fed flat out
	emberSalt     = 0xE3BE00 // base salt for the embers' hashes

	fireTimeIdle = 3.0  // fire seconds per unit of drift (real time: 0.12 s a tick)
	fireTimeType = 0.03 // fire seconds per dot typed (flat out, about 1.8× the rest pace)
	fireFlow     = 11.0 // dots a fire second the flame's turbulence streams upward
	fireTongues  = 6    // tongue slots: three always burn, the rest as typing feeds the fire
	fireLean     = 0.55 // how far a full gust leans the flames: dots sideways per dot up, at the top
)

// emberView is the scene's layout, in dots.
type emberView struct {
	w, top, bottom float64
	fx             float64 // the fire's middle
	gy             float64 // the ground under the fire
	by             float64 // where the flames rise from
	R              float64 // the fire's half-width (the logs' reach)
	W              float64 // the flames' half-width at their base
	H              float64 // the flames' height at rest
	tipY           float64 // where embers leave the flames
	spread         float64 // how far either side of the middle embers are born
}

func emberLayout(c *dotCanvas, an spaceAnchor, st ambientState) emberView {
	v := emberView{w: float64(c.w), top: an.chatTop, bottom: math.Min(an.chatBottom, float64(c.h))}
	band := v.bottom - v.top
	S := math.Min(an.r, float64(band*0.62))
	v.R = clampF(float64(S*0.34), 10, 46)
	v.fx = clampF(an.cx+float64(0.08*an.r*st.vary(emberSalt+1, 0)), v.R, v.w-v.R)
	v.gy = v.bottom - clampF(float64(v.R*0.32), 4, 12)
	v.by = v.gy - float64(v.R*0.12)
	v.W = float64(v.R * 0.55)
	v.H = float64(v.R * 1.7)
	v.tipY = v.by - float64(v.H*0.6)
	v.spread = float64(v.W * 0.55)
	return v
}

// emberClock is the ember clock: one unit a tick at rest, faster as you type.
func emberClock(st ambientState) float64 {
	return float64(st.drift*emberIdleRate) + float64(st.pos*emberTypeRate)
}

// fireClock is the flames' clock, in seconds: real time at rest, a little faster as you type
// (typing alone: Enter's surge never hurries the flames).
func fireClock(st ambientState) float64 {
	return float64(st.drift*fireTimeIdle) + float64(st.typedPos*fireTimeType)
}

// emberFeed is how hard typing is feeding the fire (0..1): the throttle with Enter's surge
// left out.
func emberFeed(st ambientState) float64 { return st.typedEnergy() }

// emberPut lights a dot, only ever raising its ink (so nothing drawn later dims or blanks
// what's already there).
func emberPut(c *dotCanvas, x, y int, ink uint8, mat pixelMat) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h || ink < c.at(x, y) {
		return
	}
	c.use(mat)
	c.set(x, y, ink)
}

// emberHeat is an ember's ink and colour at age u along its path: its temperature, cooling
// as it rises. A fed fire burns hotter, so its embers stay bright longer (feed only recolours
// embers already aloft: it never adds or removes one).
func emberHeat(u, feed float64) (uint8, pixelMat) {
	u /= 1 + float64(0.6*feed)
	switch {
	case u < 0.1:
		return inkNear, matEmberWhite
	case u < 0.3:
		return inkNear, matEmberOrange
	case u < 0.55:
		return inkMid, matEmberRed
	}
	return inkFar, matEmberDark
}

// fireGust is Enter's gust: how hard it blows now (0..1), which way (±1) and how strong this
// one is. Each gust has its own side and strength.
type fireGust struct {
	g, dir, s float64
	ac        float64 // Enter's clock (ticks)
}

func emberGustOf(st ambientState) fireGust {
	if st.event <= 0 {
		return fireGust{}
	}
	ac := st.eventClock()
	k := int(st.eventPos)
	dir := 1.0
	if hash01(k, st.mix(emberSalt+30)) < 0.5 {
		dir = -1
	}
	s := 0.75 + float64(0.25*hash01(k, st.mix(emberSalt+31)))
	// It gets up fast, blows, and eases off, gone by tick 15.
	g := chrSmooth(0, 2.2, ac+0.8) * (1 - chrSmooth(6, 15, ac))
	return fireGust{g: g, dir: dir, s: s, ac: ac}
}

func drawEmbersField(c *dotCanvas, an spaceAnchor, st ambientState) {
	v := emberLayout(c, an, st)
	band := v.bottom - v.top
	if band < 12 {
		return
	}
	T := fireClock(st)
	te := st.typedEnergy()
	gu := emberGustOf(st)
	logs := v.frontLogs()
	mask := newFireMask(c, logs)

	v.drawGlow(c, st, T, te)
	v.drawBackSticks(c)
	v.drawCoals(c, mask, st, T, gu)
	v.drawFlames(c, mask, st, T, te, gu)
	v.drawEmbers(c, mask, st, te)
	if st.event > 0 {
		v.drawGustEmbers(c, mask, an, st, gu)
	}
	v.drawLogs(c, mask, logs, T)
}

// ---------------------------------------------------------------------------------------
// The stack: two logs crossed in front, a few sticks leaning in behind.

// fireLog is a log from (x0, y0) to (x1, y1), th dots thick.
type fireLog struct{ x0, y0, x1, y1, th float64 }

// frontLogs are the two crossed logs in front of the flames.
func (v emberView) frontLogs() [2]fireLog {
	R := v.R
	th := clampF(float64(R*0.15), 4, 6.5)
	return [2]fireLog{
		{v.fx - float64(R*0.82), v.gy - float64(th*0.5), v.fx + float64(R*0.7), v.gy - float64(R*0.86), th},
		{v.fx + float64(R*0.82), v.gy - float64(th*0.5), v.fx - float64(R*0.66), v.gy - float64(R*0.8), th},
	}
}

// dist is how far (x, y) is from the log's axis.
func (l fireLog) dist(x, y float64) float64 {
	dx, dy := l.x1-l.x0, l.y1-l.y0
	t := clampF((float64((x-l.x0)*dx)+float64((y-l.y0)*dy))/(float64(dx*dx)+float64(dy*dy)), 0, 1)
	px, py := l.x0+float64(t*dx), l.y0+float64(t*dy)
	return math.Sqrt(float64((x-px)*(x-px)) + float64((y-py)*(y-py)))
}

// box is the log's bounding box in dots, clipped to the canvas.
func (l fireLog) box(c *dotCanvas) (x0, y0, x1, y1 int) {
	x0, x1 = int(math.Max(0, math.Min(l.x0, l.x1)-l.th)), int(math.Min(float64(c.w-1), math.Max(l.x0, l.x1)+l.th))
	y0, y1 = int(math.Max(0, math.Min(l.y0, l.y1)-l.th)), int(math.Min(float64(c.h-1), math.Max(l.y0, l.y1)+l.th))
	return
}

// fireMask is where the front logs are, dot by dot. A cell shows one colour, its brightest
// dot's, so a log can't be drawn dark over the fire in a cell it shares with flame. Cells
// mostly log show bark and nothing else; at a log's edges, where the calm fire glows behind
// it, its dots are left dark, a silhouette cut out of the light, and where nothing glows
// behind, its bark is drawn.
type fireMask struct {
	w, cols, rows int
	log           []bool  // a front log covers the dot
	logs          []uint8 // how many of the cell's dots a log covers
	glow          []bool  // the calm fire glows in the cell
}

func newFireMask(c *dotCanvas, logs [2]fireLog) *fireMask {
	m := &fireMask{w: c.w, cols: (c.w + 1) / 2, rows: (c.h + 3) / 4}
	m.log = make([]bool, c.w*c.h)
	m.logs = make([]uint8, m.cols*m.rows)
	m.glow = make([]bool, m.cols*m.rows)
	for _, l := range logs {
		x0, y0, x1, y1 := l.box(c)
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				if !m.log[y*c.w+x] && l.dist(float64(x)+0.5, float64(y)+0.5) <= l.th/2 {
					m.log[y*c.w+x] = true
					m.logs[(y/4)*m.cols+x/2]++
				}
			}
		}
	}
	return m
}

func (m *fireMask) cell(x, y int) int { return (y/4)*m.cols + x/2 }

func (m *fireMask) in(x, y int) bool { return x >= 0 && y >= 0 && x < m.w && y/4 < m.rows }

func (m *fireMask) isLog(x, y int) bool { return m.in(x, y) && m.log[y*m.w+x] }

// solid reports whether a log fills most of the cell: it shows bark, and nothing glows there.
func (m *fireMask) solid(x, y int) bool { return m.in(x, y) && m.logs[m.cell(x, y)] >= 4 }

// bark reports whether the cell shows a log's bark: mostly log, or with no calm glow behind.
func (m *fireMask) bark(x, y int) bool {
	if !m.in(x, y) {
		return false
	}
	i := m.cell(x, y)
	return m.logs[i] >= 4 || (m.logs[i] > 0 && !m.glow[i])
}

// put lights a dot like emberPut, but never on a log or where its bark shows.
func (m *fireMask) put(c *dotCanvas, x, y int, ink uint8, mat pixelMat) {
	if m.isLog(x, y) || m.bark(x, y) {
		return
	}
	emberPut(c, x, y, ink, mat)
}

// glowPut lights a dot of the calm fire (coals, flames) off the logs, and marks its cell as
// glowing behind them.
func (m *fireMask) glowPut(c *dotCanvas, x, y int, ink uint8, mat pixelMat) {
	if !m.in(x, y) || y >= len(m.log)/m.w || m.isLog(x, y) || m.solid(x, y) {
		return
	}
	m.glow[m.cell(x, y)] = true
	emberPut(c, x, y, ink, mat)
}

// drawLogs draws the front logs: dark bark, its upper edge catching the firelight where it
// faces the flames, the light breathing with them.
func (v emberView) drawLogs(c *dotCanvas, m *fireMask, logs [2]fireLog, T float64) {
	for li, l := range logs {
		reach := 1.1 + float64(0.25*chrNoise(float64(T*0.8)+float64(li*17), emberSalt+60))
		x0, y0, x1, y1 := l.box(c)
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				px, py := float64(x)+0.5, float64(y)+0.5
				if l.dist(px, py) > l.th/2 || !m.bark(x, y) {
					continue
				}
				// The rim facing up into the fire, nearest the flames, is lit.
				lit := l.dist(px, py+1) > l.th/2 && math.Abs(px-v.fx)/v.W < float64(0.75*reach)
				c.use(matFireLog)
				ink := inkFar
				if lit {
					c.use(matFireLogLit)
					ink = inkMid
				}
				c.set(x, y, ink)
			}
		}
	}
}

// drawBackSticks leans a few sticks in behind the flames, teepee-fashion: only where they
// poke out past the flames do they show.
func (v emberView) drawBackSticks(c *dotCanvas) {
	R, H := v.R, v.H
	sticks := [3][3]float64{
		{-0.72, 0.1, -0.62},
		{0.7, -0.08, -0.66},
		{-0.2, 0.3, -0.7},
	}
	c.use(matFireLog)
	for _, s := range sticks {
		ax, ay := v.fx+float64(s[0]*R), v.gy
		bx, by := v.fx+float64(s[1]*R), v.by+float64(s[2]*H)
		n := int(math.Max(math.Abs(bx-ax), math.Abs(by-ay))) + 1
		for i := 0; i <= n; i++ {
			f := float64(i) / float64(n)
			x, y := ax+float64((bx-ax)*f), ay+float64((by-ay)*f)
			if y < v.top || y >= v.bottom {
				continue
			}
			c.set(roundInt(x), roundInt(y), inkFar)
			c.set(roundInt(x)+1, roundInt(y), inkFar)
		}
	}
}

// drawCoals lays the coal bed under the logs: a low mound glowing red to orange, its colour
// drifting slowly across it as the coals breathe; Enter's gust makes them flare.
func (v emberView) drawCoals(c *dotCanvas, m *fireMask, st ambientState, T float64, gu fireGust) {
	hw := float64(v.R * 0.66)
	ch := clampF(float64(v.R*0.16), 3, 7)
	salt := st.mix(emberSalt + 50)
	for x := int(v.fx - hw); x <= int(v.fx+hw); x++ {
		dx := (float64(x) + 0.5 - v.fx) / hw
		top := v.gy - float64(ch*(1-float64(dx*dx))) - float64(1.2*hash01(x/2, salt))
		for y := int(math.Floor(top)); y <= int(v.gy); y++ {
			if float64(y) >= v.bottom {
				break
			}
			// One colour a cell, from its middle.
			cx, cy := float64(x/2*2)+1, float64(y/4*4)+2
			heat := chrNoise2(cx/7, float64(T*0.35)+cy/9, salt+1)
			heat += float64(0.25*(1-math.Abs((cx-v.fx)/hw))) + float64(0.5*gu.g*gu.s)
			switch {
			case heat > 0.95:
				m.glowPut(c, x, y, inkNear, matFireCoalHot)
			case heat > 0.5:
				m.glowPut(c, x, y, inkNear, matFireCoal)
			default:
				m.glowPut(c, x, y, inkMid, matFireCoalDim)
			}
		}
	}
}

// drawGlow is the firelight on the ground: a few dotted rings, flattened by perspective,
// round the fire's foot, warmest nearest. How far round each one reaches breathes slowly
// with the flames, a dot at a time.
func (v emberView) drawGlow(c *dotCanvas, st ambientState, T, te float64) {
	salt := st.mix(emberSalt + 2)
	rings := [3]struct {
		r   float64
		mat pixelMat
		gap float64
	}{{1.3, matEmberGlowHot, 2.2}, {1.75, matEmberGlow, 2.6}, {2.3, matEmberGlowFar, 3.2}}
	for i, rg := range rings {
		rx := float64(v.R * rg.r)
		ry := float64(rx * 0.2)
		// How far round from the front the ring shows (radians either side), breathing.
		reach := math.Min(1.45, 1.05+float64(0.3*te)+float64(0.4*(chrNoise(float64(T*0.45)+float64(i*13), salt)-0.5)))
		n := int(math.Ceil(float64(math.Pi*rx) / rg.gap))
		for k := -n; k <= n; k++ {
			a := float64(k) * math.Pi / float64(n) // 0 is the front (nearest us, lowest)
			if math.Abs(a) > reach {
				continue
			}
			sn, cs := mbSinCos(a)
			x, y := v.fx+float64(rx*sn), v.gy+float64(ry*cs)
			if y >= v.bottom || y < v.top {
				continue
			}
			emberPut(c, roundInt(x), int(y), inkFar, rg.mat)
		}
	}
}

// ---------------------------------------------------------------------------------------
// The flames.

// fireTongue is one tongue of flame at a moment: its base offset from the fire's middle, its
// half-width at the base, its height, and which slot it is.
type fireTongue struct{ x, w, h, k float64 }

// tongues are the flame's tongues at fire time T: three always burn, and up to three more
// grow in (from nothing, so none pops) as typing feeds the fire. Each wanders slowly, so
// neighbours merge and split, and its height breathes on a slow swell and a faster lick.
func (v emberView) tongues(st ambientState, T, te float64) []fireTongue {
	place := [fireTongues]float64{0, -0.58, 0.55, -0.98, 0.95, 0.3}
	size := [fireTongues]float64{1, 0.72, 0.68, 0.5, 0.48, 0.82}
	width := [fireTongues]float64{0.44, 0.37, 0.37, 0.28, 0.28, 0.32}
	salt := st.mix(emberSalt + 40)
	out := make([]fireTongue, 0, fireTongues)
	for k := 0; k < fireTongues; k++ {
		grow := 1.0
		if k >= 3 {
			grow = chrSmooth(0.15+float64(0.2*float64(k-3)), 0.45+float64(0.2*float64(k-3)), te)
			if grow <= 0 {
				continue
			}
		}
		kf := float64(k)
		x := float64(v.W*place[k]) + float64(float64(v.W*0.2)*(2*chrNoise(float64(T*0.13)+float64(kf*11.3), salt)-1))
		swell := chrNoise(float64(T*0.55)+float64(kf*7.7), salt+1)
		lick := chrNoise(float64(T*2.1)+float64(kf*5.1), salt+2)
		h := float64(v.H*size[k]) * (0.62 + float64(0.45*swell) + float64(0.16*(lick-0.5))) * (1 + float64(0.55*te)) * grow
		out = append(out, fireTongue{x: x, w: float64(v.W*width[k]) * (0.6 + float64(0.4*grow)), h: h, k: kf})
	}
	return out
}

// fireWisp is a scrap of flame torn off a tongue's tip, rising and shrinking as it fades.
type fireWisp struct{ x, y, r float64 }

// wisps are the torn-off scraps alive at fire time T: each slot tears one off a tongue's tip
// now and then, which rises, shrinks and is gone in about half a second.
func (v emberView) wisps(st ambientState, T float64, ts []fireTongue) []fireWisp {
	salt := st.mix(emberSalt + 45)
	const life, slots = 0.55, 3
	var out []fireWisp
	for j := 0; j < slots; j++ {
		period := 1.5 + float64(1.1*hash01(j, salt))
		ph := T + float64(period*hash01(j, salt+1))
		gen := int(math.Floor(ph / period))
		age := wrapModF(ph, period)
		if age >= life || len(ts) == 0 {
			continue
		}
		u := age / life
		t := ts[int(hash01(gen*31+j, salt+2)*float64(len(ts)))]
		x := v.fx + t.x + float64(float64(t.w*0.6)*(2*hash01(gen*31+j, salt+3)-1))
		y := v.by - float64(t.h*0.92) - float64(float64(v.H*0.35)*u)
		r := float64(t.w*0.3) * (1 - float64(0.7*u))
		if r > 0.8 {
			out = append(out, fireWisp{x, y, r})
		}
	}
	return out
}

// fireField samples the flame: lit or not at a dot, and how hot.
type fireField struct {
	v      emberView
	ts     []fireTongue
	ws     []fireWisp
	T, F   float64
	lean   float64 // the gust's push: dots sideways per dot up, growing with height
	heat   float64 // the gust's extra heat
	salt   uint32
	rowY   int
	rowOff [fireTongues]float64 // each tongue's centre in the current row (from the fire's middle)
	rowHW  [fireTongues]float64 // and its half-width there (0: the tongue doesn't reach it)
	rowQ   [fireTongues]float64 // and how far up it the row is (0..1)
}

// row prepares the tongues' shape for dot row y: each sways on a slow wave and a faster lick
// that travel up it, more the higher up, and tapers from a full belly to a point at its tip.
func (f *fireField) row(y int) {
	f.rowY = y
	h := f.v.by - (float64(y) + 0.5)
	for i, t := range f.ts {
		f.rowHW[i] = 0
		if h < -2 || h >= t.h {
			continue
		}
		q := math.Max(0, h) / t.h
		sw := chrNoise(float64(f.T*0.55)-h/19+float64(t.k*5.7), f.salt+3)
		lk := chrNoise(float64(f.T*1.7)-h/8+float64(t.k*2.3), f.salt+4)
		sway := float64(float64(t.w*1.1)*float64(q*math.Sqrt(q))*(2*sw-1)) + float64(float64(t.w*0.3)*q*(2*lk-1))
		f.rowOff[i] = t.x + sway + float64(f.lean*float64(h*h)/f.v.H)
		f.rowHW[i] = float64(t.w*(1-q)) * (1 + float64(1.1*q))
		f.rowQ[i] = q
	}
}

// at is the flame at dot x in the current row: its heat, > 0 where it's lit.
func (f *fireField) at(x int) float64 {
	px := float64(x) + 0.5 - f.v.fx
	py := float64(f.rowY) + 0.5
	h := f.v.by - py
	edge, heat := -1.0, 0.0
	for i := range f.ts {
		if hw := f.rowHW[i]; hw > 0 {
			s := 1 - math.Abs(px-f.rowOff[i])/hw
			if s > edge {
				edge = s
			}
			if hs := float64(s * (1.22 - float64(1.05*f.rowQ[i]))); hs > heat {
				heat = hs
			}
		}
	}
	for _, w := range f.ws {
		// A small flame of its own: round below, drawn up to a point.
		dy := (py - w.y) / float64(2.2*w.r)
		if dy < -1 || dy > 0.5 {
			continue
		}
		hw := w.r
		if dy < 0 {
			hw = float64(w.r * (1 + dy))
		} else {
			hw = float64(w.r * math.Sqrt(1-float64(4*dy*dy)))
		}
		if s := 1 - math.Abs(px+f.v.fx-w.x)/math.Max(hw, 0.3); s > edge {
			edge = s
			heat = math.Max(heat, float64(0.3*s))
		}
	}
	if edge <= -0.6 {
		return 0
	}
	// Turbulence carried upward on the flow clock: ragged edges that stream up, and the upper
	// flame torn into scraps.
	q := clampF(h/f.v.H, 0, 1.4)
	n := chrNoise2((px+f.v.fx)/4.2, (py+f.F)/5.5, f.salt+5) - 0.5
	if edge+float64((0.25+float64(0.5*q))*n) <= 0.05 {
		return 0
	}
	return math.Max(0.01, heat+float64(0.28*n)+f.heat)
}

// fireBand is a flame cell's colour at heat h.
func fireBand(h float64) (uint8, pixelMat) {
	switch {
	case h > 0.88:
		return inkNear, matFireCore
	case h > 0.58:
		return inkNear, matFireYellow
	case h > 0.3:
		return inkNear, matFireOrange
	}
	return inkMid, matFireRed
}

// drawFlames draws the flames cell by cell: each dot lit where the flame is, each cell one
// colour from its hottest dot. Under Enter's gust a second, leaning, stretched and hotter flame
// is laid over the calm one (Enter only adds light).
func (v emberView) drawFlames(c *dotCanvas, m *fireMask, st ambientState, T, te float64, gu fireGust) {
	ts := v.tongues(st, T, te)
	salt := st.mix(emberSalt + 41)
	calm := &fireField{v: v, ts: ts, ws: v.wisps(st, T, ts), T: T, F: float64(T * fireFlow), salt: salt}
	var gust *fireField
	hMax := v.H * (1 + float64(0.55*te)) * 1.45
	reach := float64(v.W * 2.4)
	lo, hi := v.fx-reach, v.fx+reach
	if gu.g > 0 {
		gts := make([]fireTongue, len(ts))
		for i, t := range ts {
			t.h *= 1 + float64(0.3*gu.g*gu.s)
			t.w *= 1 + float64(0.15*gu.g*gu.s)
			gts[i] = t
		}
		lean := float64(gu.dir*fireLean*gu.g) * gu.s
		gust = &fireField{v: v, ts: gts, ws: calm.ws, T: T, F: calm.F, lean: lean, heat: float64(0.2 * gu.g), salt: salt}
		hMax *= 1 + float64(0.3*gu.g*gu.s)
		side := float64(math.Abs(lean) * hMax * 1.5)
		if lean > 0 {
			hi += side
		} else {
			lo -= side
		}
	}
	y0 := int(math.Max(v.top, v.by-hMax))
	y1 := int(math.Min(v.bottom-1, v.gy))
	x0, x1 := int(math.Max(0, lo)), int(math.Min(v.w-1, hi))
	x0 -= x0 % 2
	y0 -= y0 % 4
	cw := (x1-x0)/2 + 1
	// One pass a cell row: sample the 4×2 dots of every cell along it, then colour each cell.
	heat := make([]float64, cw*8)
	var gheat []float64
	if gust != nil {
		gheat = make([]float64, cw*8)
	}
	for cy := y0; cy <= y1; cy += 4 {
		for dy := 0; dy < 4; dy++ {
			y := cy + dy
			calm.row(y)
			if gust != nil {
				gust.row(y)
			}
			for x := x0; x < x0+cw*2; x++ {
				j := ((x-x0)/2)*8 + dy*2 + (x-x0)%2
				if float64(y) < v.top || y > y1 || x >= c.w || m.isLog(x, y) || m.solid(x, y) {
					heat[j] = 0
					if gust != nil {
						gheat[j] = 0
					}
					continue
				}
				heat[j] = calm.at(x)
				if gust != nil {
					gheat[j] = gust.at(x)
				}
			}
		}
		for i := 0; i < cw; i++ {
			cx := x0 + i*2
			top := 0.0
			for _, hv := range heat[i*8 : i*8+8] {
				top = math.Max(top, hv)
			}
			if top > 0 {
				m.glow[m.cell(cx, cy)] = true
			}
			// The gust lays its flame over the calm one.
			if gust != nil {
				for d, hv := range gheat[i*8 : i*8+8] {
					if hv > heat[i*8+d] {
						heat[i*8+d] = hv
					}
					top = math.Max(top, hv)
				}
			}
			if top <= 0 {
				continue
			}
			ink, mat := fireBand(top)
			for d := 0; d < 8; d++ {
				if heat[i*8+d] <= 0 {
					continue
				}
				if x, y := cx+d%2, cy+d/2; ink >= c.at(x, y) {
					c.use(mat)
					c.set(x, y, ink)
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------------------
// The embers.

// drawEmbers sends the embers up off the flame tips: n0 slots always burn; as many again
// twice over light as typing feeds the fire (typing alone, so Enter never lights or puts out
// an ember).
func (v emberView) drawEmbers(c *dotCanvas, m *fireMask, st ambientState, te float64) {
	clock := emberClock(st)
	rise := v.tipY - v.top
	if rise < 8 {
		return
	}
	n0 := int(clampF(v.R*0.5, 8, 24))
	n1 := 2 * n0
	cutMax := emberCutRest + float64((emberCutFed-emberCutRest)*te)
	periods, phases, thrs := st.mix(emberSalt+10), st.mix(emberSalt+11), st.mix(emberSalt+12)
	births, heights, sways, swirls, winks := st.mix(emberSalt+13), st.mix(emberSalt+14), st.mix(emberSalt+15), st.mix(emberSalt+16), st.mix(emberSalt+17)
	for i := 0; i < n0+n1; i++ {
		// A fed slot warms into view as the fire is fed past its threshold: first a dull ember
		// low down, then hotter and climbing higher (and it cools away again as typing eases).
		cool := 0.0
		slot, of := i, n0
		if i >= n0 {
			thr := 0.03 + float64(0.5*hash01(i, thrs))
			r := clampF((te-thr)/0.4, 0, 1)
			if r <= 0 {
				continue
			}
			cool = float64(0.55 * (1 - r))
			slot, of = i-n0, n1
		}
		cut := cutMax
		path := 60 + float64(30*hash01(i, periods)) // ember clock its whole path takes
		period := path / emberLifeFrac
		// Phases are spread evenly over each set of slots, so about as many burn at any moment.
		ph := clock + float64(period*((float64(slot)+float64(0.8*hash01(i, phases)))/float64(of)))
		g := int(math.Floor(ph / period))
		u := wrapModF(ph, period) / path
		// Each life is its own ember: where it's born, how high it climbs, how it sways.
		k := i*7919 + g
		if hash01(k, winks) < 0.25 { // some wink out early
			cut *= 0.35 + float64(0.4*hash01(k, winks+1))
		}
		if u+cool >= cut {
			continue
		}
		x0 := v.fx + float64(v.spread*(hash01(k, births)+hash01(k, births+1)-1))
		h := rise * (0.45 + float64(0.4*hash01(k, heights)))
		climb := 1 - math.Pow(1-u, 1.8) // quick off the fire, slowing as the updraft cools
		y := v.tipY + 4 - float64(h*climb)
		x := x0 + emberDrift(u, path, k, sways, x0-v.fx)
		x, y = emberSwirl(u, k, swirls, x, y)
		if y < v.top {
			continue
		}
		ink, mat := emberHeat(u+cool, te)
		gx, gy := roundInt(x), roundInt(y)
		m.put(c, gx, gy, ink, mat)
		// A two-dot spark: a bigger flake, hot enough to streak.
		if hash01(k, winks+2) < 0.12+float64(0.15*te) && u+cool < 0.45 {
			m.put(c, gx, gy+1, ink, mat)
		}
	}
}

// emberDrift is an ember's sideways wander on the updraft's eddies at age u: a slow wander
// that widens with height, a gentle sway, and the embers fanning out a little as the plume
// spreads (off is where it was born, from the fire's middle).
func emberDrift(u, path float64, k int, sways uint32, off float64) float64 {
	age := float64(u * path)
	wander := float64((3 + float64(16*u)) * (noise1(float64(age*0.035)+float64(float64(k%977)*3.7), sways) - 0.5) * 2)
	sway := float64(1.6 * math.Sin(float64(age*0.16)+float64(6.28*hash01(k, sways+1))))
	return wander + sway + float64(off*0.35*u)
}

// emberSwirl: now and then an eddy catches an ember and swirls it round a small loop.
func emberSwirl(u float64, k int, swirls uint32, x, y float64) (float64, float64) {
	if s := hash01(k, swirls); s < 0.2 {
		u0, du := 0.25+float64(0.35*hash01(k, swirls+1)), 0.12
		if u > u0 && u < u0+du {
			th := 2 * math.Pi * (u - u0) / du
			r := 2.5 + float64(2.5*hash01(k, swirls+2))
			dir := 1.0
			if s < 0.1 {
				dir = -1
			}
			x += float64(dir * r * math.Sin(th))
			y -= float64(r * (1 - math.Cos(th)))
		}
	}
	return x, y
}

// emberGustOn is the lead the gust's embers get on Enter's clock, so the very first frame
// already shows some torn off the fire.
const emberGustOn = 1.2

// drawGustEmbers is Enter's stream of extra embers: torn off the flames one after another
// while the gust blows, each rising, swaying and cooling as embers do, and carried downwind.
// All are gone before the gust's ticks run out.
func (v emberView) drawGustEmbers(c *dotCanvas, m *fireMask, an spaceAnchor, st ambientState, gu fireGust) {
	ek := int(st.eventPos)
	salt := st.mix(emberSalt + 70)
	n := 20 + int(float64(5*hash01(ek, salt)))
	t := gu.ac + emberGustOn
	// How far downwind they're carried: within the picture's span beside the prose.
	down := math.Min(float64(an.r*0.7), float64(v.R*2.4)) * gu.s
	rise := math.Max(8, v.tipY-v.top)
	for j := 0; j < n; j++ {
		born := float64(6*float64(j)/float64(n)) + float64(0.4*hash01(ek+j, salt+1))
		life := 7 + float64(3.5*hash01(ek+j, salt+2))
		age := t - born
		if age < 0 || age >= life || born+life > 16.5 {
			continue
		}
		u := age / life
		k := ek*31 + j
		// Torn off the leaning flame's upper half, where the gust has it at the moment it tears.
		g0 := chrSmooth(0, 2.2, born-emberGustOn+0.8)
		x0 := v.fx + float64(gu.dir*float64(fireLean*gu.s*g0)*float64(v.H*0.55)) + float64(float64(v.W*0.45)*(2*hash01(k, salt+3)-1))
		h := rise * (0.25 + float64(0.3*hash01(k, salt+4)))
		climb := 1 - math.Pow(1-u, 1.6)
		y := v.tipY - float64(v.H*0.1) - float64(h*climb)
		push := float64(down*(0.55+float64(0.45*hash01(k, salt+5)))) * (1 - math.Exp(-u*2.4)) / (1 - math.Exp(-2.4))
		x := x0 + float64(gu.dir*push) + emberDrift(u, 60, k, salt+6, 0)
		if y < v.top {
			continue
		}
		var ink uint8
		var mat pixelMat
		switch {
		case u < 0.12:
			ink, mat = inkNear, matEmberFlare
		case u < 0.35:
			ink, mat = inkNear, matEmberWhite
		case u < 0.65:
			ink, mat = inkNear, matEmberOrange
		default:
			ink, mat = inkMid, matEmberRed
		}
		gx, gy := roundInt(x), roundInt(y)
		m.put(c, gx, gy, ink, mat)
		// While it's fast, a short streak trailing upwind.
		if u < 0.4 {
			m.put(c, gx-int(gu.dir), gy+1, ink, mat)
		}
	}
}

// embersReadout is the HUD figure: how well fed the fire is.
func embersReadout(st ambientState) string {
	switch e := emberFeed(st); {
	case e < 0.15:
		return "bonfire · low"
	case e < 0.45:
		return "bonfire · steady"
	case e < 0.8:
		return "bonfire · lively"
	}
	return "bonfire · roaring"
}
