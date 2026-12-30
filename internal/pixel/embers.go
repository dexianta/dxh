package pixel

import "math"

// /pixel embers — a campfire at night. A wide, low bed of coals glows on the ground at the
// bottom of the open space, dark char speckled with orange and red that pulses slowly, a soft
// pool of firelight round it and a few dim stones at its edge. A loose pile of charred logs
// sits on it, some lying across, some propped and leaning in: near-black shapes with faint
// brown edges and thin glowing seams. Out of the pile the flames rise two or three times its
// height: tall, wispy tongues, white-yellow at the core and thinning through orange to ragged,
// translucent edges, swaying as they climb, their tips curling over in hooks and tearing off
// as curled wisps. Embers leave the flame tips and drift up on the updraft, wavering (a sway,
// a slowing climb, now and then a swirl) and cooling as they rise: yellow-white, orange, deep
// red, dark. Typing feeds the fire: taller, livelier flames with more tongues, and more embers
// rising higher. Enter: a gust of wind leans the flames over and stretches them out, the coals
// flare, and a stream of extra embers tears off the fire and is carried downwind.
//
// Like rain, it's a pure function of the clock. The flames are shaped dot by dot: each tongue
// is a depth that's solid in its middle and thins towards its edges and tip, torn by turbulence
// carried upward on a flow clock that runs in real time (the rocket plume's trick), and the
// thin part is dithered against a still grain, so the edges stream up as sparse, ragged dots
// rather than sparkle, and each cell takes one colour from the hottest of its dots. Each ember slot i is reborn every period
// on the ember clock; the age u of its current life (0 at the flame tips, 1 the end of its
// path) sets where it is and how hot. Typing never moves an ember: it runs the clock faster,
// burns each ember longer (so it climbs higher before it goes dark), warms more slots into
// view and throws more two-dot sparks. What typing lights follows the typing-only throttle
// (st.typed), so Enter's gust never lights or puts out a flame or an ember of the calm fire:
// it only adds its own light over it, and leaves nothing behind.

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
	fireTongues  = 8    // tongue slots: fireRest always burn, the rest as typing feeds the fire
	fireRest     = 5
	fireLean     = 0.3 // how far a full gust leans the flames: dots sideways per dot up, at the top
	fireSolid    = 4   // flame density past which every dot is lit (below it, dithered)
	fireBehind   = 4   // flame density that shows in front of a log leaning in the fire
)

// emberView is the scene's layout, in dots.
type emberView struct {
	w, top, bottom float64
	fx             float64 // the fire's middle
	gy             float64 // the ground under the fire (the coal bed's middle line)
	by             float64 // where the flames rise from
	Wb             float64 // the coal bed's half-width
	P              float64 // the log pile's height
	W              float64 // the flames' half-width at their base
	H              float64 // the flames' height at rest
	R              float64 // the fire's size, for the embers (how many, how far the gust blows them)
	tipY           float64 // where embers leave the flames
	spread         float64 // how far either side of the middle embers are born
	mirror         bool    // the pile is laid the other way round
	cat            float64 // the visiting cat's size (0: as the bed's width says)
}

func emberLayout(c *dotCanvas, an spaceAnchor, st ambientState) emberView {
	v := emberView{w: float64(c.w), top: an.chatTop, bottom: math.Min(an.chatBottom, float64(c.h))}
	band := v.bottom - v.top
	v.H = clampF(float64(band*0.58), 16, 120)
	v.Wb = clampF(math.Min(float64(an.r*0.6), float64(v.H*0.6)), 12, 70)
	v.H = math.Min(v.H, float64(v.Wb*2.6))
	v.P = float64(v.H * 0.34)
	v.R = float64(v.Wb * 0.65)
	v.W = float64(v.Wb * 0.52)
	v.fx = clampF(an.cx+float64(0.06*an.r*st.vary(emberSalt+1, 0)), v.Wb, v.w-v.Wb)
	v.gy = v.bottom - clampF(float64(v.P*0.36), 3, 14)
	v.by = v.gy - float64(v.P*0.3)
	v.tipY = v.by - float64(v.H*0.7)
	v.spread = float64(v.W * 0.55)
	v.mirror = st.pick(emberSalt+3, 0, 2) == 1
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
	s := 0.6 + float64(0.4*hash01(k, st.mix(emberSalt+31)))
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
	// The picture follows typing eased, so no keystroke jolts a tongue (the readout and notes
	// read it straight, so they answer at once).
	te := st.typedEnergyEased()
	gu := emberGustOf(st)
	logs := v.pile()
	mask := newFireMask(c, logs)
	v.drawCat(c, mask, an, st) // now and then a cat naps by the fire (embers_cat.go)

	v.drawGlow(c, mask, st, T, te, gu)
	v.drawStones(c, mask, st)
	v.drawCoals(c, mask, st, T, gu)
	v.drawFlames(c, mask, st, T, te, gu)
	v.drawLogs(c, mask, logs, st, T)
	v.drawEmbers(c, mask, st, te)
	if st.event > 0 {
		v.drawGustEmbers(c, mask, an, st, gu)
	}
}

// ---------------------------------------------------------------------------------------
// The pile: a few charred logs, some lying across in front, some propped and leaning in.

// fireLog is a log from (x0, y0) to (x1, y1), th dots thick. It hides the fire behind it, but
// above hideY it leans into the flames, and a thick flame in front hides it.
type fireLog struct {
	x0, y0, x1, y1, th float64
	hideY              float64
	k                  int
}

// pileLogs are the logs, back to front, in units of the bed's half-width (x, from the fire's
// middle) and the pile's height (y, up from the ground), with their thickness and the height
// above which the flames lick in front of them.
var pileLogs = [...]struct{ x0, y0, x1, y1, th, hide float64 }{
	{-0.62, 0.34, -0.26, 0.5, 0.8, 0.45}, // a stub lying at the back
	{0.62, 0.0, 0.12, 1.05, 0.95, 0.7},   // propped, leaning in from the right
	{-0.7, 0.1, -0.06, 0.8, 1.0, 0.6},    // propped, leaning in from the left
	{-0.98, -0.02, 0.26, 0.38, 1.05, 9},  // lying across the front, its end in the fire
	{0.98, -0.12, 0.5, 0.1, 1.2, 9},      // a chunky end in front on the right
}

func (v emberView) pile() []fireLog {
	th := clampF(float64(v.P*0.27), 4, 11)
	out := make([]fireLog, len(pileLogs))
	for i, p := range pileLogs {
		x0, x1 := p.x0, p.x1
		if v.mirror {
			x0, x1 = -x0, -x1
		}
		out[i] = fireLog{
			x0: v.fx + float64(x0*v.Wb), y0: v.gy - float64(p.y0*v.P),
			x1: v.fx + float64(x1*v.Wb), y1: v.gy - float64(p.y1*v.P),
			th: float64(th * p.th), hideY: v.gy - float64(p.hide*v.P), k: i,
		}
	}
	return out
}

// local is (x, y) in the log's own frame: u along it from its first end, s across it (signed),
// and its length.
func (l fireLog) local(x, y float64) (u, s, n float64) {
	dx, dy := l.x1-l.x0, l.y1-l.y0
	n = math.Sqrt(float64(dx*dx) + float64(dy*dy))
	ex, ey := dx/n, dy/n
	u = float64((x-l.x0)*ex) + float64((y-l.y0)*ey)
	s = float64((y-l.y0)*ex) - float64((x-l.x0)*ey)
	return
}

// radius is the log's half-thickness at u: a little knobbly.
func (l fireLog) radius(u float64) float64 {
	return float64(l.th*0.5) * (0.9 + float64(0.2*chrNoise(u/3.5+float64(float64(l.k)*9.1), emberSalt+61)))
}

// inside reports whether the dot centre (x, y) is on the log: its ends sawn a little ragged.
func (l fireLog) inside(x, y float64) bool {
	u, s, n := l.local(x, y)
	e := float64(1.4 * chrNoise(float64(s*0.8)+float64(float64(l.k)*7.3), emberSalt+62))
	return u >= e-0.7 && u <= n+0.7-e && math.Abs(s) <= l.radius(u)
}

// box is the log's bounding box in dots, clipped to the canvas.
func (l fireLog) box(c *dotCanvas) (x0, y0, x1, y1 int) {
	x0, x1 = int(math.Max(0, math.Min(l.x0, l.x1)-l.th)), int(math.Min(float64(c.w-1), math.Max(l.x0, l.x1)+l.th))
	y0, y1 = int(math.Max(0, math.Min(l.y0, l.y1)-l.th)), int(math.Min(float64(c.h-1), math.Max(l.y0, l.y1)+l.th))
	return
}

// fireMask is where the logs are, dot by dot. A cell shows one colour, its brightest dot's,
// so the logs are drawn mostly as darkness: the fire behind them is left unlit on their dots,
// a silhouette cut out of the light, and their faint edges are drawn only in cells where no
// fire glows (or they'd take its colour).
type fireMask struct {
	w, h, cols, rows int
	log              []uint8 // the front-most log on the dot (its index + 1; 0 none)
	cov              []uint8 // how it covers the dot: the flame depth that shows in front of it (dots; coverFront: none)
	logs             []uint8 // how many of the cell's dots a log covers
	glow             []bool  // the calm fire (coals, flames) glows in the cell
}

func newFireMask(c *dotCanvas, logs []fireLog) *fireMask {
	m := &fireMask{w: c.w, h: c.h, cols: (c.w + 1) / 2, rows: (c.h + 3) / 4}
	m.log = make([]uint8, c.w*c.h)
	m.logs = make([]uint8, m.cols*m.rows)
	m.glow = make([]bool, m.cols*m.rows)
	m.cov = make([]uint8, c.w*c.h)
	for i, l := range logs {
		x0, y0, x1, y1 := l.box(c)
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				if l.inside(float64(x)+0.5, float64(y)+0.5) {
					if m.log[y*c.w+x] == 0 {
						m.logs[m.cell(x, y)]++
					}
					m.log[y*c.w+x] = uint8(i + 1)
					// Above hideY a thick tongue shows in front of the log; lower down it takes a
					// thicker one, and lower still none, so the flame thins into the log rather
					// than stopping on a line.
					need := fireBehind + math.Max(0, float64(float64(float64(y)+0.5-l.hideY)*0.9))
					m.cov[y*c.w+x] = uint8(math.Min(coverFront, need))
				}
			}
		}
	}
	return m
}

func (m *fireMask) cell(x, y int) int { return (y/4)*m.cols + x/2 }

func (m *fireMask) in(x, y int) bool { return x >= 0 && y >= 0 && x < m.w && y < m.h }

func (m *fireMask) isLog(x, y int) bool { return m.in(x, y) && m.log[y*m.w+x] != 0 }

// coverFront is a log the flames never show in front of.
const coverFront = 255

// cover is how the logs cover the dot: 0 open, else the flame depth (dots) that shows in front
// of the log there (coverFront: none).
func (m *fireMask) cover(x, y int) int {
	if !m.in(x, y) {
		return 0
	}
	return int(m.cov[y*m.w+x])
}

// logCell reports whether any log touches the dot's cell.
func (m *fireMask) logCell(x, y int) bool { return m.in(x, y) && m.logs[m.cell(x, y)] > 0 }

// bark reports whether the cell shows a log's edge: a log in it and no calm glow behind.
func (m *fireMask) bark(x, y int) bool {
	return m.logCell(x, y) && !m.glow[m.cell(x, y)]
}

// put lights a dot like emberPut, but never on a log or where its edge shows.
func (m *fireMask) put(c *dotCanvas, x, y int, ink uint8, mat pixelMat) {
	if m.isLog(x, y) || m.bark(x, y) {
		return
	}
	emberPut(c, x, y, ink, mat)
}

// heatNear is how close (x, y) is to the heart of the fire (1 there, 0 well away).
func (v emberView) heatNear(x, y float64) float64 {
	dx, dy := (x-v.fx)/v.Wb, (y-v.by)/v.P
	return clampF(1.3-math.Sqrt(float64(dx*dx)+float64(float64(dy*dy)*0.35)), 0, 1)
}

// drawLogs draws the logs over the fire: their char is dark (left unlit), with a few thin
// cracks that glow red, and orange at their hottest, where the fire's heat reaches them,
// brightening and dimming slowly; where no fire glows in a cell, a faint edge outlines them,
// warmest along the top where the firelight catches it.
func (v emberView) drawLogs(c *dotCanvas, m *fireMask, logs []fireLog, st ambientState, T float64) {
	salt := st.mix(emberSalt + 60)
	type dot struct {
		x, y int
		seam float64 // > 0 a glowing crack, how hot
		rim  pixelMat
	}
	for li, l := range logs {
		// A few short cracks a log, each across it or along its grain, each glowing on its
		// own slow swell (only where the fire's heat reaches).
		_, _, ln := l.local(l.x1, l.y1)
		var cracks [3]struct{ u, s, n, g float64 }
		for j := range cracks {
			k := l.k*7 + j
			cr := &cracks[j]
			cr.u = float64(ln * (0.12 + float64(0.76*hash01(k, salt))))
			cr.s = float64(l.th * 0.3 * (2*hash01(k, salt+1) - 1))
			cr.n = 2 + float64(4*hash01(k, salt+2)) // its length along (0: across)
			if hash01(k, salt+3) < 0.5 {
				cr.n = 0
			}
			mx, my := l.x0+float64((l.x1-l.x0)*cr.u/ln), l.y0+float64((l.y1-l.y0)*cr.u/ln)
			cr.g = chrNoise(float64(T*0.25)+float64(float64(k)*3.1), salt+4) * v.heatNear(mx, my)
		}
		x0, y0, x1, y1 := l.box(c)
		x0 -= x0 % 2
		y0 -= y0 % 4
		for cy := y0; cy <= y1; cy += 4 {
			for cx := x0; cx <= x1; cx += 2 {
				var dots [8]dot
				n, hot := 0, 0.0
				for d := 0; d < 8; d++ {
					x, y := cx+d%2, cy+d/2
					if !m.in(x, y) || int(m.log[y*m.w+x]) != li+1 || c.at(x, y) != inkNone {
						continue
					}
					px, py := float64(x)+0.5, float64(y)+0.5
					u, s, _ := l.local(px, py)
					r := l.radius(u)
					seam := 0.0
					for _, cr := range cracks {
						if cr.g < 0.4 {
							continue
						}
						var on bool
						if cr.n == 0 {
							on = math.Abs(u-cr.u-float64(0.5*s)) < 0.6 && math.Abs(s) < float64(r*0.7)
						} else {
							on = math.Abs(s-cr.s) < 0.55 && math.Abs(u-cr.u) < cr.n
						}
						if on {
							seam = math.Max(seam, cr.g)
						}
					}
					rim := matNone
					if !l.inside(px, py-1.2) {
						rim = matFireLogLit // the top edge, catching the light
					} else if (math.Abs(s) > r-1 || u < 0.9 || u > ln-0.9) && chrGrain(x, y, salt+5) < 0.75 {
						rim = matFireLog
					}
					if seam > 0 || rim != matNone {
						dots[n] = dot{x, y, seam, rim}
						n++
						hot = math.Max(hot, seam)
					}
				}
				if n == 0 {
					continue
				}
				// One colour a cell: its cracks' if it has any, else its edge, and that only
				// where no fire glows in the cell.
				if hot > 0 {
					ink, mat := inkMid, matFireSeamDim
					if hot > 0.62 {
						ink, mat = inkNear, matFireSeam
					}
					for _, d := range dots[:n] {
						if d.seam > 0 {
							emberPut(c, d.x, d.y, ink, mat)
						}
					}
					continue
				}
				if m.glow[m.cell(cx, cy)] {
					continue
				}
				for _, d := range dots[:n] {
					emberPut(c, d.x, d.y, inkFar, d.rim)
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------------------
// The ground: the coal bed, the stones round it and the firelight.

// drawCoals lays the coal bed: a wide, low, irregular mound of coals under and round the pile,
// dark char speckled with glowing patches whose heat drifts slowly across it; thicker and
// hotter in the middle, breaking up into scattered embers at its edges. Enter's gust makes
// the coals flare (more of them lit, and hotter: it only adds light).
func (v emberView) drawCoals(c *dotCanvas, m *fireMask, st ambientState, T float64, gu fireGust) {
	salt := st.mix(emberSalt + 50)
	ch, cb := float64(v.P*0.45), float64(v.P*0.3)
	flare := float64(0.4 * gu.g * gu.s)
	heat := func(x, y float64) float64 {
		dx := (x - v.fx) / v.Wb
		// Coals are lumps (still), with dark cracks between; their glow drifts slowly over them.
		lump := chrNoise2(x/2.4, y/1.6, salt+1)
		g := chrNoise2(float64(x/7)+float64(T*0.05), float64(y/3)-float64(T*0.08), salt+2)
		return float64((float64(0.55*g)+float64(0.5*(1-math.Abs(dx)))+0.15)*(0.45+float64(1.1*lump))) - 0.12
	}
	x0 := int(math.Max(0, v.fx-v.Wb))
	x1 := int(math.Min(v.w-1, v.fx+v.Wb))
	y0 := int(math.Max(v.top, v.gy-ch-1))
	y1 := int(math.Min(v.bottom-1, v.gy+cb+1))
	x0 -= x0 % 2
	y0 -= y0 % 4
	for cy := y0; cy <= y1; cy += 4 {
		for cx := x0; cx <= x1; cx += 2 {
			hc := heat(float64(cx)+1, float64(cy)+2) + flare
			ink, mat := inkFar, matFireCoalChar
			switch {
			case hc > 0.78:
				ink, mat = inkNear, matFireCoalHot
			case hc > 0.56:
				ink, mat = inkNear, matFireCoal
			case hc > 0.36:
				ink, mat = inkMid, matFireCoalDim
			}
			lit := false
			for d := 0; d < 8; d++ {
				x, y := cx+d%2, cy+d/2
				if x > x1 || y > y1 || m.isLog(x, y) {
					continue
				}
				px, py := float64(x)+0.5, float64(y)+0.5
				dx := (px - v.fx) / v.Wb
				e := 1 - float64(dx*dx)
				if e <= 0 {
					continue
				}
				se := math.Sqrt(e)
				top := v.gy - float64(float64(ch*se)*(0.5+float64(0.9*chrNoise(px/5, salt+3))))
				bot := v.gy + float64(cb*se)
				if py < top || py > bot {
					continue
				}
				// Dense where it's hot and inside the mound, thinning to scattered embers at
				// its rim.
				edge := chrSmooth(0, 0.45, e) * chrSmooth(0, 2.5, math.Min(py-top, bot-py)+0.6)
				hd := heat(px, py)
				g := chrGrain(x, y, salt+4)
				if float64(float64((hd+flare+0.25)*edge)*1.1) <= g {
					continue
				}
				emberPut(c, x, y, ink, mat)
				// The calm bed alone marks where the fire glows (the gust's flare only adds light).
				if float64(float64((hd+0.25)*edge)*1.1) > g && hd+0.0 > 0.08 {
					lit = true
				}
			}
			if lit {
				m.glow[m.cell(cx, cy)] = true
			}
		}
	}
}

// drawStones sets a few dim stones round the fire ring, at its sides and back: only their
// upper edges, faintly lit.
func (v emberView) drawStones(c *dotCanvas, m *fireMask, st ambientState) {
	salt := st.mix(emberSalt + 55)
	rx := float64(v.Wb * 1.12)
	ry := float64(rx * 0.2)
	for i, a := range [3]float64{1.2, -1.32, 2.05} {
		a += float64(0.12 * (hash01(i, salt) - 0.5))
		sn, cs := mbSinCos(a)
		sx, sy := v.fx+float64(rx*sn), v.gy+float64(ry*cs)
		srx := float64(v.Wb*0.11) * (0.85 + float64(0.3*hash01(i, salt+1)))
		sry := float64(srx * 0.55)
		n := int(math.Ceil(float64(srx * 3)))
		for j := 0; j <= n; j++ {
			th := math.Pi * float64(j) / float64(n)
			ts, tc := mbSinCos(th)
			x, y := roundInt(sx+float64(srx*tc)), roundInt(sy-float64(sry*ts))
			if float64(y) >= v.bottom || float64(y) < v.top || m.logCell(x, y) || chrGrain(x, y, salt+2) < 0.3 {
				continue
			}
			emberPut(c, x, y, inkFar, matFireStone)
		}
	}
}

// drawGlow is the firelight on the ground: a soft, low pool of sparse warm dots round the
// fire's foot, warmest and thickest nearest, breathing slowly with the flames (a dot at a
// time, against a still grain). A fed fire and Enter's gust spread it a little wider.
func (v emberView) drawGlow(c *dotCanvas, m *fireMask, st ambientState, T, te float64, gu fireGust) {
	salt := st.mix(emberSalt + 2)
	rx := float64(v.Wb * 1.9)
	ry := float64(rx * 0.16)
	breath := 0.85 + float64(0.3*chrNoise(float64(T*0.45), salt)) + float64(0.25*te) + float64(0.3*gu.g*gu.s)
	x0 := int(math.Max(0, v.fx-rx))
	x1 := int(math.Min(v.w-1, v.fx+rx))
	y0 := int(math.Max(v.top, v.gy-float64(ry*0.5)))
	y1 := int(math.Min(v.bottom-1, v.gy+ry))
	x0 -= x0 % 2
	y0 -= y0 % 4
	for cy := y0; cy <= y1; cy += 4 {
		for cx := x0; cx <= x1; cx += 2 {
			if m.logCell(cx, cy) {
				continue
			}
			ex, ey := (float64(cx)+1-v.fx)/rx, (float64(cy)+2-v.gy)/ry
			dc := math.Sqrt(float64(ex*ex) + float64(ey*ey))
			mat := matEmberGlowFar
			switch {
			case dc < 0.62:
				mat = matEmberGlowHot
			case dc < 0.8:
				mat = matEmberGlow
			}
			for d := 0; d < 8; d++ {
				x, y := cx+d%2, cy+d/2
				if x > x1 || y > y1 {
					continue
				}
				ex, ey := (float64(x)+0.5-v.fx)/rx, (float64(y)+0.5-v.gy)/ry
				dd := math.Sqrt(float64(ex*ex) + float64(ey*ey))
				if dd >= 1 || dd < 0.4 {
					continue
				}
				dens := float64(0.13*breath) * (1 - dd) / 0.6
				if dens <= chrGrain(x, y, salt+1) {
					continue
				}
				emberPut(c, x, y, inkFar, mat)
			}
		}
	}
}

// ---------------------------------------------------------------------------------------
// The flames.

// fireTongue is one tongue of flame at a moment: its base offset from the fire's middle, its
// half-width at the base, its height, which slot it is, and which way and how far its tip
// curls over (−1..1).
type fireTongue struct{ x, w, h, k, hook, g float64 } // g: how far a fed tongue has grown in (1 at rest)

// tongues are the flame's tongues at fire time T: fireRest always burn, and the rest grow in
// (from nothing, so none pops) as typing feeds the fire. Each wanders slowly, so neighbours
// merge and split, its height breathes on a slow swell and a faster lick, and its tip curls
// over one way, straightens, and curls the other.
//
// Which tongues lead wanders too: each has its own slow vigour (it reshapes every several
// seconds), so the fire is now one tall spire with small licks beside it, now two or three
// of a height, now a broad ragged crown, and the tallest stands in a different place each
// time. The leader is lifted to full height, so the fire never sags as a whole.
func (v emberView) tongues(st ambientState, T, te float64) []fireTongue {
	place := [fireTongues]float64{0.04, -0.42, 0.44, -0.74, 0.72, -0.95, 0.92, 0.22}
	size := [fireTongues]float64{1, 0.94, 0.94, 0.78, 0.78, 0.6, 0.65, 0.9}
	width := [fireTongues]float64{0.4, 0.34, 0.34, 0.26, 0.26, 0.22, 0.22, 0.26}
	salt := st.mix(emberSalt + 40)
	var vig [fireTongues]float64
	peak := 0.0
	for k := 0; k < fireTongues; k++ {
		n := chrNoise(float64(T*0.13)+float64(float64(k)*17.9), salt+5)
		vig[k] = 0.45 + float64(0.65*chrSmooth(0.2, 0.85, n))
		if k < fireRest {
			peak = math.Max(peak, float64(size[k]*vig[k]))
		}
	}
	lift := math.Min(2.4, 1.02/peak)
	if lift < 1 {
		lift = 1
	}
	out := make([]fireTongue, 0, fireTongues)
	for k := 0; k < fireTongues; k++ {
		grow := 1.0
		if k >= fireRest {
			j := float64(k - fireRest)
			grow = chrSmooth(0.15+float64(0.22*j), 0.45+float64(0.22*j), te)
			if grow <= 0 {
				continue
			}
		}
		kf := float64(k)
		vk := math.Min(1.3, vig[k]*lift)
		tall := math.Min(1.08, float64(size[k]*vk))
		p := place[k] + float64(0.08*st.vary(emberSalt+44, k))
		if v.mirror {
			p = -p
		}
		x := float64(v.W*p) + float64(float64(v.W*0.27)*(2*chrNoise(float64(T*0.13)+float64(kf*11.3), salt)-1))
		swell := chrNoise(float64(T*0.55)+float64(kf*7.7), salt+1)
		lick := chrNoise(float64(T*2.1)+float64(kf*5.1), salt+2)
		h := float64(v.H*tall) * (0.76 + float64(0.32*swell) + float64(0.16*(lick-0.5))) * (1 + float64(0.45*te)) * (0.5 + float64(0.5*grow))
		hook := 2*chrNoise(float64(T*0.21)+float64(kf*3.7), salt+3) - 1
		w := float64(v.W*width[k]) * (0.7 + float64(0.35*vk)) * (0.6 + float64(0.4*grow))
		out = append(out, fireTongue{x: x, w: w, h: h, k: kf, hook: hook, g: grow})
	}
	return out
}

// fireArc is a curl of flame: an arc of radius r about (cx, cy), starting at angle a0 and
// turning sweep radians in direction sgn (+1 anticlockwise), th0 dots thick at its start and
// th1 at its end (mid: thickest in the middle instead, drawn to points at both ends), faded
// by fade. A tongue's tip hooking over is one; a scrap torn off and rising is another.
type fireArc struct {
	cx, cy, r, a0, sweep, sgn, th0, th1, fade float64
	mid                                       bool
}

// fireAtan2 is atan2(y, x) to about 1e-5, FMA-safe (the scene must draw the same everywhere).
func fireAtan2(y, x float64) float64 {
	ax, ay := math.Abs(x), math.Abs(y)
	if ax == 0 && ay == 0 {
		return 0
	}
	z := math.Min(ax, ay) / math.Max(ax, ay)
	z2 := float64(z * z)
	p := -0.0117212
	for _, c := range [...]float64{0.05265332, -0.11643287, 0.19354346, -0.33262347, 0.99997726} {
		p = float64(p*z2) + c
	}
	a := float64(p * z)
	if ay > ax {
		a = math.Pi/2 - a
	}
	if x < 0 {
		a = math.Pi - a
	}
	if y < 0 {
		a = -a
	}
	return a
}

// depth is how far inside the arc (px, py) is, in dots (≤ 0 outside), and how far along it.
func (a *fireArc) depth(px, py float64) (float64, float64) {
	reach := a.r + math.Max(a.th0, a.th1)
	dx, dy := px-a.cx, a.cy-py
	if math.Abs(dx) > reach || math.Abs(dy) > reach {
		return -99, 0
	}
	t := wrapModF(float64(a.sgn*(fireAtan2(dy, dx)-a.a0)), 2*math.Pi) / a.sweep
	if t > 1 {
		return -99, 0
	}
	th := a.th0 + float64((a.th1-a.th0)*t)
	if a.mid {
		th = float64(a.th0 * (0.4 + float64(0.6*(1-math.Abs(2*t-1)))))
	}
	return float64((th - math.Abs(math.Sqrt(float64(dx*dx)+float64(dy*dy))-a.r)) * a.fade), t
}

// fireField samples the flame: lit or not at a dot, and how hot.
type fireField struct {
	v      emberView
	ts     []fireTongue
	arcs   []fireArc
	T, F   float64
	lean   float64 // the gust's push: dots sideways per dot up, growing with height
	heat   float64 // the gust's extra heat
	salt   uint32
	rowY   int
	rowW   float64              // the current row's broad sway (dots)
	rowOff [fireTongues]float64 // each tongue's centre in the current row (from the fire's middle)
	rowHW  [fireTongues]float64 // and its half-width there (0: the tongue doesn't reach it)
	rowQ   [fireTongues]float64 // and how far up it the row is (0..1)
	rowHot [fireTongues]float64 // and how hot its core is there
	rowArc []int                // the curls that reach the current row
	rowLo  float64              // where anything of the flame could be lit in the row (from
	rowHi  float64              // the fire's middle)
}

// fireHookAt is how far up a tongue its tip starts to hook over.
const fireHookAt = 0.7

// centre is tongue i's centre line h dots up: it sways on a slow wave and a faster lick that
// travel up it (a little even at its foot, more the higher up), drawn in towards the middle
// as the air rushing in at the base pushes the tongues together.
func (f *fireField) centre(i int, h float64) float64 {
	t := f.ts[i]
	q := math.Max(0, h) / t.h
	sw := chrNoise(float64(f.T*0.55)-h/19+float64(t.k*5.7), f.salt+3)
	lk := chrNoise(float64(f.T*1.7)-h/8+float64(t.k*2.3), f.salt+4)
	sway := float64(float64(t.w*(0.3+float64(1.1*float64(q*math.Sqrt(q)))))*(2*sw-1)) + float64(float64(t.w*0.35)*q*(2*lk-1))
	in := float64(t.x * float64(0.28*math.Min(q, 1)))
	return t.x - in + sway + float64(f.lean*float64(h*h)/f.v.H)
}

// halfWidth is a tongue's half-width a share q of the way up: a full belly tapering to a
// point; a tip that's hooking over gives its straight end up to the hook.
func (t fireTongue) halfWidth(q float64) float64 {
	hw := float64(t.w*math.Pow(math.Max(0, 1-q), 1.05)) * (1 + float64(0.5*q))
	if q > fireHookAt {
		hw *= 1 - float64(chrSmooth(0.3, 0.7, math.Abs(t.hook))*chrSmooth(fireHookAt, 0.9, q))
	}
	return hw
}

// prepare lays out the curls: each tall tongue's hooking tip, and the torn-off scraps.
func (f *fireField) prepare(wisps []fireArc) {
	f.arcs = f.arcs[:0]
	for i, t := range f.ts {
		a := math.Abs(t.hook)
		// A hook fades in as the tongue grows tall and its tip turns, never popping on.
		fade := chrSmooth(0.2, 0.4, a) * chrSmooth(float64(f.v.H*0.22), float64(f.v.H*0.4), t.h) * t.g
		if fade < 0.03 {
			continue
		}
		// The hook leaves the tongue where it starts to curl, tangent to it, and turns over
		// the top to one side, thinning to a point.
		hb := float64(t.h * fireHookAt)
		hw := t.halfWidth(fireHookAt - 0.01)
		r := float64(t.w*(0.45+float64(0.4*a))) + float64(0.5*hw)
		dir, a0, sgn := 1.0, math.Pi, -1.0
		if t.hook < 0 {
			dir, a0, sgn = -1, 0, 1
		}
		f.arcs = append(f.arcs, fireArc{
			cx: f.v.fx + f.centre(i, hb) + float64(dir*r), cy: f.v.by - hb, r: r,
			a0: a0, sweep: float64(math.Pi * (0.3 + float64(0.55*chrSmooth(0.3, 1, a)))), sgn: sgn,
			th0: hw, th1: 0.35, fade: fade,
		})
	}
	f.arcs = append(f.arcs, wisps...)
}

// row prepares the tongues' shape for dot row y: each one's centre and half-width there,
// widened where it slants so a leaning tongue keeps its body.
func (f *fireField) row(y int) {
	f.rowY = y
	py := float64(y) + 0.5
	h := f.v.by - py
	q := clampF(h/f.v.H, 0, 1.4)
	// A slow, broad sway carried up with the flow, so the whole flame snakes as it climbs.
	f.rowW = float64(float64(q*f.v.W) * float64(0.9*(chrNoise((py+f.F)/14, f.salt+8)-0.5)))
	for i, t := range f.ts {
		f.rowHW[i] = 0
		if h < float64(-f.v.P*0.3) || h >= t.h {
			continue
		}
		tq := math.Max(0, h) / t.h
		off := f.centre(i, h)
		slope := f.centre(i, h+1) - off
		f.rowOff[i] = off + f.rowW
		f.rowHW[i] = float64(t.halfWidth(tq) * math.Sqrt(1+float64(slope*slope)))
		if h < 0 {
			// Its foot tapers away into the pile.
			f.rowHW[i] *= 1 + h/float64(f.v.P*0.3)
		}
		f.rowQ[i] = tq
		// Hottest a little above its foot (low down it's still taking in cool air), cooling
		// towards the tip.
		f.rowHot[i] = float64((1.2 - float64(1.05*tq)) * (0.78 + float64(0.22*chrSmooth(-0.05, 0.25, h/t.h))))
	}
	// The row's reach: the body, the tongues and the curls, and the turbulence beyond them.
	const margin = 6
	f.rowLo, f.rowHi = 1e9, -1e9
	if bh := float64(f.v.P * 0.95); h+float64(f.v.P*0.3) < bh {
		f.rowLo, f.rowHi = float64(-f.v.Wb*0.56)-margin, float64(f.v.Wb*0.56)+margin
	}
	for i := range f.ts {
		if hw := f.rowHW[i]; hw > 0 {
			if lo := f.rowOff[i] - hw - margin; lo < f.rowLo {
				f.rowLo = lo
			}
			if hi := f.rowOff[i] + hw + margin; hi > f.rowHi {
				f.rowHi = hi
			}
		}
	}
	f.rowArc = f.rowArc[:0]
	for j := range f.arcs {
		a := &f.arcs[j]
		reach := a.r + a.th0 + a.th1
		if py < a.cy-reach || py > a.cy+reach {
			continue
		}
		f.rowArc = append(f.rowArc, j)
		if lo := a.cx - f.v.fx - reach - margin; lo < f.rowLo {
			f.rowLo = lo
		}
		if hi := a.cx - f.v.fx + reach + margin; hi > f.rowHi {
			f.rowHi = hi
		}
	}
}

// at is the flame at dot x in the current row: its heat, > 0 where it's lit. The flame is a
// depth (how far inside it the dot is, in dots), solid well inside a tongue and thinning
// towards its edges, torn by turbulence that streams upward; where it's thin it's dithered
// against a still grain, more thinly the higher up, so edges and tips break into sparse,
// ragged dots. need: the dot is on a log leaning into the fire, which only a tongue that deep
// in front hides.
func (f *fireField) at(x int, need int) float64 {
	px := float64(x) + 0.5 - f.v.fx
	if px < f.rowLo || px > f.rowHi {
		return 0
	}
	py := float64(f.rowY) + 0.5
	h := f.v.by - py
	q := clampF(h/f.v.H, 0, 1.4)
	// The fire's body: a low, bright mound deep in the pile that the tongues rise out of.
	D, core := -99.0, 0.0
	if need == 0 {
		bw, bh := float64(f.v.Wb*0.56), float64(f.v.P*0.95)
		hb := h + float64(f.v.P*0.3)
		if hb < 0 {
			hb = 0
		}
		ex, ey := px/bw, hb/bh
		sb := 1 - math.Sqrt(float64(ex*ex)+float64(ey*ey))
		D, core = float64(sb*bh), float64(0.6*sb)+0.12
	}
	for i := range f.ts {
		if hw := f.rowHW[i]; hw > 0 {
			d := hw - math.Abs(px-f.rowOff[i])
			if g := f.ts[i].g; g < 1 {
				// A tongue growing in fades in from its middle, never a flat sliver at the
				// foot: until it has grown at all it lies deeper than the turbulence reaches.
				d -= float64((1 - g) * (f.ts[i].w + 5))
			}
			if d > D {
				D = d
			}
			if d > 0 {
				s := d / f.ts[i].w
				if s > 1 {
					s = 1
				}
				if hs := float64(float64(s*math.Sqrt(s))*f.rowHot[i]) + 0.1; hs > core {
					core = hs
				}
			}
		}
	}
	for _, j := range f.rowArc {
		if d, t := f.arcs[j].depth(px+f.v.fx, py); d > D-1 {
			if d > D {
				D = d
			}
			if hs := float64(0.75 - float64(0.45*t)); hs > core {
				core = hs
			}
		}
	}
	if D <= -5 {
		return 0
	}
	// Turbulence streaming up (dots): ragged edges low down, the upper flame torn to scraps.
	X, Y := px+f.v.fx, py+f.F
	n1 := chrNoise2(X/3.4, Y/5.2, f.salt+5) - 0.5
	n2 := chrNoise2(X/1.5, (py+float64(f.F*0.7))/2.1, f.salt+6) - 0.5
	I := D + float64((1.3+float64(2.2*q))*n1) + float64(1.8*n2)
	if I <= 0 || (need > 0 && I < float64(need)) {
		return 0
	}
	if fr := fireSolid * (1 + float64(2.2*q)); I < fr {
		d := I / fr
		g := hash01(x*7919+f.rowY*104729, f.salt+7)
		if float64(d*math.Sqrt(d)) <= g {
			return 0
		}
	}
	// The core is streaky: hotter and cooler strands carried up with the flow. Its still part
	// stops short of white, so white only shows where the moving strands push it over.
	if core > 0.88 {
		core = 0.88
	}
	if core > 0.5 {
		core += float64(0.4 * (chrNoise2(X/2.2, Y/8, f.salt+9) - 0.5))
	}
	return math.Max(0.01, core+float64(0.35*n1)+f.heat)
}

// fireBand is a flame cell's colour at heat h.
func fireBand(h float64) (uint8, pixelMat) {
	switch {
	case h > 0.98:
		return inkNear, matFireCore
	case h > 0.56:
		return inkNear, matFireYellow
	case h > 0.34:
		return inkNear, matFireOrange
	}
	return inkMid, matFireRed
}

// wisps are the torn-off curls alive at fire time T: each slot now and then tears one off a
// tongue's tip, which rises, curls further round, thins and is gone in about two thirds of a
// second.
func (f *fireField) wisps(st ambientState) []fireArc {
	salt := st.mix(emberSalt + 45)
	const life, slots = 0.7, 4
	var out []fireArc
	for j := 0; j < slots; j++ {
		period := 1.3 + float64(1.0*hash01(j, salt))
		ph := f.T + float64(period*hash01(j, salt+1))
		gen := int(math.Floor(ph / period))
		age := wrapModF(ph, period)
		if age >= life {
			continue
		}
		u := age / life
		// Each curl belongs to a tongue slot, not a place in the list (which grows as typing
		// feeds the fire), so none jumps between tongues. A slot not yet grown in lends its
		// curl to a resting tongue, crossfading as it grows.
		slot := int(hash01(gen*31+j, salt+2) * fireTongues)
		g := 0.0
		if i := f.slot(slot); i >= 0 {
			g = f.ts[i].g
			out = f.wisp(out, i, u, g)
		}
		if g < 1 {
			if i := f.slot(slot % fireRest); i >= 0 {
				out = f.wisp(out, i, u, 1-g)
			}
		}
	}
	return out
}

// slot is the list index of tongue slot k, or -1 while it isn't burning.
func (f *fireField) slot(k int) int {
	for i, t := range f.ts {
		if int(t.k) == k {
			return i
		}
	}
	return -1
}

// wisp adds a curl torn off tongue i's tip, u of the way through its short life, faded by
// fade.
func (f *fireField) wisp(out []fireArc, i int, u, fade float64) []fireArc {
	t := f.ts[i]
	hy := float64(t.h * 0.86)
	dir := 1.0
	if t.hook < 0 {
		dir = -1
	}
	r := float64(t.w*0.45) * (0.8 + float64(0.6*u))
	x := f.v.fx + f.centre(i, hy) + float64(dir*r*0.6)
	y := f.v.by - hy - float64(float64(f.v.H*0.32)*u) - r
	// The arc curls further round as it rises.
	sweep := float64(math.Pi * (0.6 + float64(0.45*u)))
	a0 := math.Pi/2 + float64(dir*math.Pi*(0.3+float64(0.6*u))) - float64(0.5*sweep)
	th := float64(t.w*0.22) * (1 - float64(0.5*u))
	// Thin curls fade out rather than vanish at a cut-off.
	fade = float64(fade*(1-float64(0.6*u))) * chrSmooth(0.35, 0.9, th) * chrSmooth(0.5, 1.5, r)
	if fade < 0.03 {
		return out
	}
	return append(out, fireArc{cx: x, cy: y, r: r, a0: a0, sweep: sweep, sgn: 1, th0: math.Max(th, 1), fade: fade, mid: true})
}

// reach is how far above the flames' foot the field's tongues and curls reach, in dots,
// with a little room over.
func (f *fireField) reach() float64 {
	top := 0.0
	for _, t := range f.ts {
		top = math.Max(top, t.h)
	}
	for _, a := range f.arcs {
		top = math.Max(top, f.v.by-(a.cy-a.r-a.th0-a.th1))
	}
	return top + 4
}

// drawFlames draws the flames cell by cell: each dot lit where the flame is, each cell one
// colour from its hottest dot. Under Enter's gust a second, leaning, stretched and hotter flame
// is laid over the calm one (Enter only adds light).
func (v emberView) drawFlames(c *dotCanvas, m *fireMask, st ambientState, T, te float64, gu fireGust) {
	ts := v.tongues(st, T, te)
	salt := st.mix(emberSalt + 41)
	calm := &fireField{v: v, ts: ts, T: T, F: float64(T * fireFlow), salt: salt}
	ws := calm.wisps(st)
	calm.prepare(ws)
	var gust *fireField
	// How high to look: as high as the tongues and curls actually reach this frame, so the
	// scan never cuts a curl off flat (a fixed guess did, and typing moved the cut).
	hMax := calm.reach()
	reach := float64(v.W * 2.6)
	lo, hi := v.fx-reach, v.fx+reach
	if gu.g > 0 {
		gts := make([]fireTongue, len(ts))
		for i, t := range ts {
			t.h *= 1 + float64(0.2*gu.g*gu.s)
			t.w *= 1 + float64(0.1*gu.g*gu.s)
			gts[i] = t
		}
		lean := float64(gu.dir*fireLean*gu.g) * gu.s
		gust = &fireField{v: v, ts: gts, T: T, F: calm.F, lean: lean, heat: float64(0.2 * gu.g), salt: salt}
		gust.prepare(ws)
		hMax = math.Max(hMax, gust.reach())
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
		clear(heat)
		clear(gheat)
		lit := false
		for dy := 0; dy < 4; dy++ {
			y := cy + dy
			if float64(y) < v.top || y > y1 {
				continue
			}
			// Only the stretch of the row the flame could reach.
			calm.row(y)
			lo, hi := calm.rowLo, calm.rowHi
			if gust != nil {
				gust.row(y)
				lo, hi = math.Min(lo, gust.rowLo), math.Max(hi, gust.rowHi)
			}
			xa := int(math.Max(float64(x0), math.Floor(v.fx+lo)))
			xb := int(math.Min(float64(min(x0+cw*2, c.w)-1), math.Ceil(v.fx+hi)))
			for x := xa; x <= xb; x++ {
				cov := m.cover(x, y)
				if cov == coverFront {
					continue
				}
				j := ((x-x0)/2)*8 + dy*2 + (x-x0)%2
				if hv := calm.at(x, cov); hv > 0 {
					heat[j], lit = hv, true
				}
				if gust != nil {
					if hv := gust.at(x, cov); hv > 0 {
						gheat[j], lit = hv, true
					}
				}
			}
		}
		if !lit {
			continue
		}
		for i := 0; i < cw; i++ {
			cx := x0 + i*2
			top := 0.0
			for _, hv := range heat[i*8 : i*8+8] {
				if hv > top {
					top = hv
				}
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
					if hv > top {
						top = hv
					}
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
	n := 32 + int(float64(8*hash01(ek, salt)))
	t := gu.ac + emberGustOn
	// How far downwind they're carried: within the picture's span beside the prose.
	down := math.Min(float64(an.r*0.7), float64(v.R*2.4)) * gu.s
	rise := math.Max(8, v.tipY-v.top)
	for j := 0; j < n; j++ {
		// Front-loaded: a burst as the gust hits, then a thinning stream.
		f := float64(j) / float64(n)
		born := float64(6*float64(f*f)) + float64(0.4*hash01(ek+j, salt+1))
		life := 7 + float64(3.5*hash01(ek+j, salt+2))
		age := t - born
		if age < 0 || age >= life || born+life > 16.5 {
			continue
		}
		u := age / life
		k := ek*31 + j
		// Where it tears loose: anywhere in the fire, from the coal bed (o = 0) up through the
		// flames to their tips (o = 1). The burst stirs the whole bed, so its embers come mostly
		// from low down and across the coals' width; the stream after it from the flames.
		o := hash01(k, salt+7)
		if f < 0.35 {
			o = float64(0.85 * float64(o*o))
		} else {
			o = 0.25 + float64(0.75*o)
		}
		y0 := v.gy - float64(o*(v.gy-v.tipY))
		half := v.Wb*0.85 + float64(o*(float64(v.W*0.55)-float64(v.Wb*0.85)))
		side := 2*hash01(k, salt+3) - 1
		// Higher up, where the gust has the flame leaning at the moment it tears.
		g0 := chrSmooth(0, 2.2, born-emberGustOn+0.8)
		x0 := v.fx + float64(float64(gu.dir*float64(fireLean*gu.s*g0))*float64(float64(o*v.H)*0.55)) + float64(half*side)
		h := rise * (0.25 + float64(0.3*hash01(k, salt+4)))
		if f < 0.35 {
			h *= 1.35 // the burst's first embers are flung higher
		}
		// Embers from low down climb past the flames as well.
		h += float64(0.8 * (y0 - v.tipY))
		climb := 1 - math.Pow(1-u, 1.6)
		y := y0 - float64(h*climb)
		push := float64(down*(0.55+float64(0.45*hash01(k, salt+5)))) * (1 - math.Exp(-u*2.4)) / (1 - math.Exp(-2.4))
		// The burst fans out as it lifts, each ember thrown away from the middle.
		fan := 0.0
		if f < 0.35 {
			fan = float64(float64(side*v.W*(1+float64(0.8*hash01(k, salt+8)))) * climb)
		}
		x := x0 + fan + float64(gu.dir*push) + emberDrift(u, 60, k, salt+6, 0)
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
