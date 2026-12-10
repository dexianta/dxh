package pixel

import "math"

// Drawing the duel: where the arena goes, the backdrop, the two figures (solid shapes filled
// dot by dot, so they hold still when still), and the effects.

const (
	duelNoteCols = 48   // the HUD and note corner's width (columns), kept clear at the bottom right
	duelNoteRows = 6    // its height (rows): the note's lines and the HUD
	duelSpan     = 66.0 // the pair's footprint (figure units): homes, stances, scabbard, circling
	duelNeed     = 58.0 // the narrowest arena (dots) the pair stands in beside the corner
	duelTall     = 44.0 // the least height (dots) they stand in above it
)

// duelStage is where the duel is drawn, in dots.
type duelStage struct {
	x0, x1              float64 // the arena: the fighters and their effects
	l, r                float64 // the open area: the sky
	top                 float64
	ground              float64 // the dot row the feet stand on
	k                   float64 // dots per figure unit (a figure is 40 units tall)
	mid                 float64 // halfway between the fighters' homes
	side                float64 // +1: the samurai stands left, facing right
	cornerX             float64 // the note corner, kept clear: right of cornerX…
	cornerY             float64 // …and below cornerY (∞ when there is none)
	lifted              bool    // too narrow beside the corner: they stand above it
	moonX, moonY, moonR float64
}

func duelStageOf(c *dotCanvas, an spaceAnchor, st ambientState) duelStage {
	w, h := float64(c.w), float64(c.h)
	bottom := math.Min(an.bottom, h)
	g := duelStage{top: math.Max(0, an.top), side: 1, cornerX: w + 1, cornerY: h + 1}
	g.l, g.r = math.Max(2, an.cx-an.r), math.Min(w-3, an.cx+an.r)
	g.ground = bottom - 3
	g.x0, g.x1 = g.l, g.r
	// The web gallery's anchor has no chat (top 0) and no note; in the TUI the corner where the
	// HUD and the note sit stays clear: the arena ends short of it, or, if too little is left,
	// the pair stands above it.
	if an.top > 0 || an.chatTop > 0 {
		edge := math.Min(w, an.cx+an.r/0.95)
		g.cornerX = edge - 2*duelNoteCols
		g.cornerY = bottom - 4*duelNoteRows
		switch {
		case g.cornerX-4-g.l >= duelNeed:
			g.x1 = math.Min(g.r, g.cornerX-4)
		case g.cornerY-3-g.top >= duelTall:
			g.lifted = true
			g.ground = g.cornerY - 3
		default:
			// Too short to stand above the corner as well: they keep to the bottom across
			// the open area, and the note, when it shows, is drawn over them.
			g.cornerX, g.cornerY = w+1, h+1
		}
	}
	g.k = clampF(math.Min((g.x1-g.x0)/duelSpan, (g.ground-g.top)/50), 0.7, 1)
	if st.pick(duelSaltSide, 0, 2) == 1 {
		g.side = -1
	}
	// The footprint leans to the samurai's side (his scabbard); centre it, then let a showing
	// stand the pair a little either way within what's left.
	slack := math.Max(0, (g.x1-g.x0)-float64(duelSpan*g.k))
	g.mid = (g.x0+g.x1)/2 + float64(float64(3*g.k)*g.side) + float64(float64(0.3*slack)*st.vary(duelSaltMid, 0))
	// The moon: high in the open sky, clear of the fighters.
	g.moonR = math.Round(float64(6.5 * g.k))
	fx := 0.72 + float64(0.2*st.vary(duelSaltMoon, 0))
	if st.pick(duelSaltMoon, 1, 2) == 1 {
		fx = 1 - fx
	}
	g.moonX = g.l + float64((g.r-g.l)*fx)
	hi := g.ground - float64(52*g.k) - g.moonR
	fy := 0.3 + float64(0.12*st.vary(duelSaltMoon, 2))
	g.moonY = math.Max(g.top+g.moonR+3, g.top+float64((hi-g.top)*fy))
	if g.moonY > hi {
		g.moonR = 0 // no room for it
	}
	return g
}

// inArena / inSky clip the figures and effects, and the backdrop.
func (g duelStage) inArena(x, y int) bool {
	fx, fy := float64(x), float64(y)
	return fx >= g.x0 && fx <= g.x1 && fy >= g.top && fy <= g.ground+2
}

func (g duelStage) inSky(x, y int) bool {
	fx, fy := float64(x), float64(y)
	if fx < g.l || fx > g.r || fy < g.top || fy > g.ground+2 {
		return false
	}
	return !(fx >= g.cornerX && fy >= g.cornerY)
}

// duelPen draws one fighter's shapes onto the canvas: figure units in its own frame, mapped to
// dots from its home and facing, clipped to the arena.
type duelPen struct {
	c        *dotCanvas
	g        *duelStage
	hx, face float64 // home (dot column) and facing (+1 right)
	ink      uint8
	shadow   bool // silhouetted by the clash's flash: every part in shadow
}

func (p *duelPen) at(v duelVec) duelVec {
	return duelVec{p.hx + float64(p.face*float64(v.x*p.g.k)), p.g.ground - float64(v.y*p.g.k)}
}

func (p *duelPen) set(x, y int, ink uint8, m pixelMat) {
	if !p.g.inArena(x, y) {
		return
	}
	if p.shadow && ink != inkLight {
		m = matDuelShadow
	}
	p.c.use(m)
	p.c.set(x, y, ink)
}

// capsule fills a limb: a segment from a to b (figure units) with radii ra at a, rb at b.
func (p *duelPen) capsule(a, b duelVec, ra, rb float64, m pixelMat) {
	A, B := p.at(a), p.at(b)
	ra, rb = float64(ra*p.g.k), float64(rb*p.g.k)
	rm := math.Max(ra, rb)
	x0, x1 := int(math.Floor(math.Min(A.x, B.x)-rm)), int(math.Ceil(math.Max(A.x, B.x)+rm))
	y0, y1 := int(math.Floor(math.Min(A.y, B.y)-rm)), int(math.Ceil(math.Max(A.y, B.y)+rm))
	d := B.sub(A)
	l2 := float64(d.x*d.x) + float64(d.y*d.y)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			q := duelVec{float64(x) - A.x, float64(y) - A.y}
			t := 0.0
			if l2 > 1e-9 {
				t = clampF((float64(q.x*d.x)+float64(q.y*d.y))/l2, 0, 1)
			}
			e := q.sub(d.mul(t))
			r := lerpF(ra, rb, t)
			if float64(e.x*e.x)+float64(e.y*e.y) <= float64(r*r)+0.25 {
				p.set(x, y, p.ink, m)
			}
		}
	}
}

func (p *duelPen) disc(o duelVec, r float64, m pixelMat) { p.capsule(o, o, r, r, m) }

// poly fills a polygon (figure units), any simple shape.
func (p *duelPen) poly(pts []duelVec, m pixelMat) {
	w := make([]duelVec, len(pts))
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for i, v := range pts {
		w[i] = p.at(v)
		x0, x1 = math.Min(x0, w[i].x), math.Max(x1, w[i].x)
		y0, y1 = math.Min(y0, w[i].y), math.Max(y1, w[i].y)
	}
	for y := int(math.Floor(y0)); y <= int(math.Ceil(y1)); y++ {
		for x := int(math.Floor(x0)); x <= int(math.Ceil(x1)); x++ {
			if duelInside(w, float64(x), float64(y)) {
				p.set(x, y, p.ink, m)
			}
		}
	}
}

func duelInside(w []duelVec, x, y float64) bool {
	in := false
	for i, j := 0, len(w)-1; i < len(w); j, i = i, i+1 {
		a, b := w[i], w[j]
		if (a.y > y) != (b.y > y) {
			cx := a.x + float64((b.x-a.x)*((y-a.y)/(b.y-a.y)))
			if x < cx {
				in = !in
			}
		}
	}
	return in
}

// line draws a 1-dot line (figure units) by sampling it finely; bow bends it (units, to the
// left of a→b) in an arc peaking at its middle — a katana's curve.
func (p *duelPen) line(a, b duelVec, bow float64, ink uint8, m pixelMat) {
	A, B := p.at(a), p.at(b)
	d := B.sub(A)
	n := int(math.Ceil(d.len()*1.6)) + 1
	nrm := duelVec{-d.y, d.x}
	if l := nrm.len(); l > 1e-9 {
		nrm = nrm.mul(float64(bow*p.g.k*p.face) / l)
	}
	lx, ly := math.MinInt, math.MinInt
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		q := A.add(d.mul(t)).add(nrm.mul(math.Sin(float64(math.Pi * t))))
		x, y := roundInt(q.x), roundInt(q.y)
		if x != lx || y != ly {
			p.set(x, y, ink, m)
			lx, ly = x, y
		}
	}
}

// --- the figures --------------------------------------------------------------------------

// drawSamurai: far arm, scabbard and far leg first, then the body, the near leg and arm, the
// head, and the sword on top.
func drawSamurai(p *duelPen, b duelBody) {
	// far arm (the left)
	p.capsule(b.shoulder, b.elbowB, 1.3, 1.2, matDuelGiDim)
	p.capsule(b.elbowB, b.handB, 1.15, 1.0, matDuelGiDim)
	p.disc(b.handB, 1.0, matDuelSkin)
	// scabbard at the left hip
	p.capsule(b.mouth, b.sayaEnd, 0.6, 0.55, matDuelHilt)
	// far leg, then the hakama between the legs, then the near leg
	samLeg(p, b.hip, b.kneeB, b.ankleB, matDuelHakamaDim)
	waist := b.hip.add(dv(0, 2.2))
	p.poly([]duelVec{waist.add(dv(-2.6, 0)), waist.add(dv(2.6, 0)),
		b.kneeF.lerp(b.hip, 0.15).add(dv(1.2, 0)), b.kneeB.lerp(b.hip, 0.15).add(dv(-1.2, 0))}, matDuelHakama)
	// torso: the kimono, the hakama's waist over it
	p.capsule(b.hip.add(dv(0, 1)), b.shoulder, 2.4, 2.75, matDuelGi)
	p.capsule(b.hip, b.hip.lerp(b.shoulder, 0.3), 2.65, 2.6, matDuelHakama)
	samLeg(p, b.hip, b.kneeF, b.ankleF, matDuelHakama)
	// head: face, hair at the back and top, the topknot folded forward
	p.disc(b.head, 3.05, matDuelSkin)
	p.hair(b.head, 3.05)
	p.capsule(b.head.add(dv(-0.6, 3.2)), b.head.add(dv(1.4, 3.4)), 0.75, 0.6, matDuelHair)
	// near arm (the right)
	p.capsule(b.shoulder, b.elbowF, 1.35, 1.2, matDuelGi)
	p.capsule(b.elbowF, b.handF, 1.15, 1.0, matDuelGi)
	p.disc(b.handF, 1.05, matDuelSkin)
	// the sword: hilt and guard, then the blade, bright
	p.capsule(b.pommel, b.tsuba, 0.55, 0.55, matDuelHilt)
	p.disc(b.tsuba, 0.75, matDuelHilt)
	if b.shown > 0.02 {
		p.line(b.tsuba, b.tip, 0.55, inkLight, matDuelBlade)
	}
}

// samLeg is a hakama leg: wide, flaring to the ankle, with the foot (a white tabi) below.
func samLeg(p *duelPen, hip, knee, ankle duelVec, m pixelMat) {
	p.capsule(hip, knee, 2.4, 2.45, m)
	p.capsule(knee, ankle.add(dv(0, 0.6)), 2.45, 3.0, m)
	p.capsule(ankle, ankle.add(dv(2.1, -0.75)), 0.75, 0.7, matDuelGiDim)
}

// hair darkens the back and crown of a head (seen side-on, facing +x).
func (p *duelPen) hair(o duelVec, r float64) {
	R := float64(r * p.g.k)
	O := p.at(o)
	for y := int(math.Floor(O.y - R)); y <= int(math.Ceil(O.y+R)); y++ {
		for x := int(math.Floor(O.x - R)); x <= int(math.Ceil(O.x+R)); x++ {
			dx, dy := float64(x)-O.x, float64(y)-O.y
			if float64(dx*dx)+float64(dy*dy) > float64(R*R)+0.25 {
				continue
			}
			fwd := float64(dx*p.face) / p.g.k // forward of the centre, units
			up := -dy / p.g.k
			if fwd < float64(0.9*up)-0.9 || up > 1.6 {
				p.set(x, y, p.ink, matDuelHair)
			}
		}
	}
}

// drawMonk: far arm and leg, the robe, the near leg, the head, the near arm.
func drawMonk(p *duelPen, b duelBody) {
	p.capsule(b.shoulder, b.elbowB, 1.4, 1.3, matDuelRobeDim)
	p.capsule(b.elbowB, b.handB, 1.3, 1.15, matDuelIronDim)
	p.disc(b.handB, 1.2, matDuelSkin)
	monkLeg(p, b.hip, b.kneeB, b.ankleB, matDuelRobeDim, matDuelWrapDim)
	// the robe: body, and its skirt to above the knees
	p.capsule(b.hip.add(dv(0, 0.5)), b.shoulder, 2.6, 2.9, matDuelRobe)
	p.poly([]duelVec{b.hip.add(dv(-2.6, 1.5)), b.hip.add(dv(2.6, 1.5)),
		b.hip.lerp(b.kneeF, 0.78).add(dv(1.9, 0)), b.hip.lerp(b.kneeB, 0.78).add(dv(-1.9, 0))}, matDuelRobe)
	// the sash
	p.capsule(b.hip.lerp(b.shoulder, 0.16).add(dv(-2.6, 0)), b.hip.lerp(b.shoulder, 0.16).add(dv(2.6, 0)), 0.55, 0.55, matDuelRobeDim)
	monkLeg(p, b.hip, b.kneeF, b.ankleF, matDuelRobe, matDuelWrap)
	p.disc(b.head, 3.0, matDuelSkin)
	p.capsule(b.shoulder, b.elbowF, 1.45, 1.35, matDuelRobe)
	p.capsule(b.elbowF, b.handF, 1.35, 1.2, matDuelIron)
	p.disc(b.handF, 1.25, matDuelSkin)
}

func monkLeg(p *duelPen, hip, knee, ankle duelVec, robe, wrap pixelMat) {
	p.capsule(hip, knee, 1.9, 1.7, robe)
	p.capsule(knee, ankle, 1.55, 1.3, wrap)
	p.capsule(ankle, ankle.add(dv(2.1, -0.75)), 0.75, 0.7, matDuelSkin)
}

// --- the scene ----------------------------------------------------------------------------

// duelHomes is where each fighter's home is (dot columns) and which way each faces.
func (g duelStage) homes() (sx, sf, mx, mf float64) {
	half := float64(duelGap * g.k / 2)
	return g.mid - float64(half*g.side), g.side, g.mid + float64(half*g.side), -g.side
}

// duelWorld maps a fighter-frame point to dots.
func duelWorld(g *duelStage, home, face float64, v duelVec) duelVec {
	return duelVec{home + float64(face*float64(v.x*g.k)), g.ground - float64(v.y*g.k)}
}

func drawDuel(c *dotCanvas, an spaceAnchor, st ambientState, ms []duelMove) {
	g := duelStageOf(c, an, st)
	t := duelClock(st)
	salt := st.mix(duelSaltCircle)
	sx, sf, mx, mf := g.homes()
	sp, mp := duelPosesAt(ms, t, salt)
	sb, mb := sp.solve(true), mp.solve(false)

	clash, clashAge, clashP, clashKey := duelLastClash(&g, ms, t, salt)

	duelBackdrop(c, &g, st, t, clash, clashAge, clashP)
	// the clash's flash, in the air around the two
	if clash && clashAge >= 0.6 && clashAge < 2.8 {
		duelFlash(c, &g, clashP, clashAge)
	}
	duelDust(c, &g, ms, t, salt)
	duelTrails(c, &g, ms, t, salt)
	shadow := clash && clashAge >= 0.6 && clashAge < 2.2
	ink := inkNear
	if shadow {
		ink = inkHero
	}
	drawMonk(&duelPen{c: c, g: &g, hx: mx, face: mf, ink: ink, shadow: shadow}, mb)
	drawSamurai(&duelPen{c: c, g: &g, hx: sx, face: sf, ink: inkHero, shadow: shadow}, sb)
	duelSparks(c, &g, st, ms, t, salt)
	if clash {
		duelSlash(c, &g, clashP, clashAge)
		duelBurst(c, &g, st, clashKey, clashP, clashAge)
	}
}

// duelLastClash finds Enter's clash if it is recent: its age (ticks) and where blade met iron.
func duelLastClash(g *duelStage, ms []duelMove, t float64, salt uint32) (bool, float64, duelVec, int) {
	for i := len(ms) - 1; i >= 0; i-- {
		if ms[i].kind != duelClash {
			continue
		}
		age := t - ms[i].at
		if age < 0 || age > 30 {
			return false, 0, duelVec{}, 0
		}
		at := ms[i].at + float64(duelMoves[duelClash].contact*ms[i].dur)
		return true, age, duelContactAt(g, ms[:i+1], at, salt), ms[i].idx
	}
	return false, 0, duelVec{}, 0
}

// duelContactAt is where blade meets iron at t (dots): the closest approach of the blade to the
// monk's forearms.
func duelContactAt(g *duelStage, ms []duelMove, t float64, salt uint32) duelVec {
	sx, sf, mx, mf := g.homes()
	sp, mp := duelPosesAt(ms, t, salt)
	sb, mb := sp.solve(true), mp.solve(false)
	a, b := duelWorld(g, sx, sf, sb.tsuba), duelWorld(g, sx, sf, sb.tip)
	best, bp := math.Inf(1), a.lerp(b, 0.7)
	for _, arm := range [][2]duelVec{{mb.elbowF, mb.handF}, {mb.elbowB, mb.handB}} {
		c, d := duelWorld(g, mx, mf, arm[0]), duelWorld(g, mx, mf, arm[1])
		for i := 0; i <= 12; i++ {
			q := c.lerp(d, float64(i)/12)
			e := b.sub(a)
			l2 := float64(e.x*e.x) + float64(e.y*e.y)
			u := 0.0
			if l2 > 1e-9 {
				u = clampF((float64((q.x-a.x)*e.x)+float64((q.y-a.y)*e.y))/l2, 0, 1)
			}
			on := a.add(e.mul(u))
			if dd := on.sub(q).len(); dd < best {
				best, bp = dd, on.lerp(q, 0.5)
			}
		}
	}
	return bp
}

// --- the backdrop -------------------------------------------------------------------------

func duelBackdrop(c *dotCanvas, g *duelStage, st ambientState, t float64, clash bool, clashAge float64, clashP duelVec) {
	put := func(x, y int, ink uint8, m pixelMat) {
		if g.inSky(x, y) {
			c.use(m)
			c.set(x, y, ink)
		}
	}
	sky := st.mix(duelSaltSky)
	// a few faint stars, still
	hi := g.ground - float64(54*g.k)
	if hi > g.top+6 {
		n := 4 + int(float64((g.r-g.l)*(hi-g.top))/2600)
		for i := 0; i < min(n, 14); i++ {
			x := g.l + float64(hash01(i, sky)*(g.r-g.l))
			y := g.top + 2 + float64(hash01(i, sky+1)*(hi-g.top-2))
			if g.moonR > 0 && math.Hypot(x-g.moonX, y-g.moonY) < g.moonR+6 {
				continue
			}
			put(roundInt(x), roundInt(y), inkFar, matDuelMoonDim)
		}
	}
	// the moon: a dim full disc, a few darker seas, a faint halo
	if g.moonR > 0 {
		R := g.moonR
		mx, my := math.Round(g.moonX), math.Round(g.moonY)
		maria := [...][3]float64{{-0.3, -0.25, 0.3}, {0.2, -0.35, 0.22}, {0.05, 0.25, 0.26}, {-0.4, 0.2, 0.16}}
		for y := int(my - R - 4); y <= int(my+R+4); y++ {
			for x := int(mx - R - 4); x <= int(mx+R+4); x++ {
				dx, dy := float64(x)-mx, float64(y)-my
				d := math.Sqrt(float64(dx*dx) + float64(dy*dy))
				switch {
				case d <= R+0.3:
					m := matDuelMoon
					for _, q := range maria {
						ex, ey := dx-float64(q[0]*R), dy-float64(q[1]*R)
						if float64(ex*ex)+float64(ey*ey) <= float64(float64(q[2]*R)*float64(q[2]*R)) {
							m = matDuelMare
						}
					}
					put(x, y, inkMid, m)
				case d <= R+3.5 && dither(x, y, 0.16*(1-(d-R)/3.5)):
					put(x, y, inkFar, matDuelMoonDim)
				}
			}
		}
	}
	// the ground: a dotted line under the arena, fading at its ends
	gy := int(g.ground) + 1
	for x := int(math.Ceil(g.x0)); x <= int(g.x1); x++ {
		f := math.Min(float64(x)-g.x0, g.x1-float64(x)) / 14
		if x%2 == 0 && (f >= 1 || dither(x, 1, f)) {
			put(x, gy, inkFar, matDuelGround)
		}
	}
	duelPetals(c, g, st, t, clash, clashAge, clashP, put)
}

// duelPetals: a few cherry petals drifting down across the open sky, tumbling as they go. The
// clash's slash cuts those it crosses: they fall in halves until they drift round again.
func duelPetals(c *dotCanvas, g *duelStage, st ambientState, t float64, clash bool, clashAge float64, clashP duelVec, put func(x, y int, ink uint8, m pixelMat)) {
	sky := st.mix(duelSaltSky + 50)
	n := 7 + st.pick(duelSaltSky, 1, 5)
	w, h := g.r-g.l, g.ground-g.top
	if w < 10 || h < 10 {
		return
	}
	wind := 1.0
	if st.pick(duelSaltWind, 0, 2) == 1 {
		wind = -1
	}
	slashT := t - clashAge + 0.8
	for i := 0; i < n; i++ {
		vy := 0.035 + float64(0.03*hash01(i, sky))
		vx := float64(wind * (0.02 + float64(0.035*hash01(i, sky+1))))
		om := 0.06 + float64(0.04*hash01(i, sky+2))
		ph := float64(6.283 * hash01(i, sky+3))
		pos := func(tt float64) (x, y float64, lap int) {
			fy := float64(hash01(i, sky+4)*h) + float64(vy*tt)
			lap = int(math.Floor(fy / h))
			sway := float64(2.5 * math.Sin(wrapModF(float64(om*tt)+ph, 2*math.Pi)))
			x = g.l + wrapModF(float64(hash01(i, sky+5)*w)+float64(vx*tt)+sway, w)
			y = g.top + wrapModF(fy, h)
			return
		}
		x, y, lap := pos(t)
		tumble := int(wrapModF(float64(t*om*0.5)+float64(4*hash01(i, sky+6)), 4))
		far := hash01(i, sky+7) < 0.35
		ink, m := inkMid, matDuelPetal
		if far {
			ink, m = inkFar, matDuelPetalDim
		}
		// cut by the slash?
		if clash && clashAge >= 0.8 {
			cx, cy, clap := pos(slashT)
			if clap == lap && math.Abs(cy-clashP.y) < 2.5 && math.Abs(cx-clashP.x) < float64(0.42*(g.x1-g.x0)) && cx >= g.x0 && cx <= g.x1 {
				a := clashAge - 0.8
				if a < 14 {
					sep := math.Min(3, float64(0.45*a))
					put(roundInt(x-0.6), roundInt(y-sep), ink, m)
					put(roundInt(x+0.6), roundInt(y+sep), ink, m)
				}
				continue
			}
		}
		X, Y := roundInt(x), roundInt(y)
		put(X, Y, ink, m)
		switch tumble {
		case 0:
			put(X+1, Y, ink, m)
		case 1:
			put(X+1, Y+1, ink, m)
		case 2:
			put(X, Y+1, ink, m)
		}
	}
}

// --- effects ------------------------------------------------------------------------------

// duelTrails: a fast blade leaves a curved streak behind its point (and a little of its
// length); a kick leaves a faint one behind the foot.
func duelTrails(c *dotCanvas, g *duelStage, ms []duelMove, t float64, salt uint32) {
	sx, sf, mx, mf := g.homes()
	const n, dt = 10, 0.12
	var tip, mid, foot [n + 1]duelVec
	for j := 0; j <= n; j++ {
		sp, mp := duelPosesAt(ms, t-float64(float64(j)*dt), salt)
		sb, mb := sp.solve(true), mp.solve(false)
		if sb.shown < 0.95 {
			tip[j] = duelVec{math.NaN(), 0}
		} else {
			tip[j] = duelWorld(g, sx, sf, sb.tip)
			mid[j] = duelWorld(g, sx, sf, sb.tsuba.lerp(sb.tip, 0.72))
		}
		foot[j] = duelWorld(g, mx, mf, mb.ankleF)
	}
	set := func(x, y int, ink uint8, m pixelMat) {
		if g.inArena(x, y) {
			c.use(m)
			c.set(x, y, ink)
		}
	}
	seg := func(a, b duelVec, ink uint8, m pixelMat) {
		d := b.sub(a)
		k := int(math.Ceil(d.len()*1.5)) + 1
		for i := 0; i <= k; i++ {
			q := a.add(d.mul(float64(i) / float64(k)))
			set(roundInt(q.x), roundInt(q.y), ink, m)
		}
	}
	for j := 0; j < n; j++ {
		a, b := tip[j], tip[j+1]
		if math.IsNaN(a.x) || math.IsNaN(b.x) {
			continue
		}
		if b.sub(a).len() < 0.9 { // too slow to streak
			continue
		}
		ink, m := inkNear, matDuelTrail
		if j >= n/2 {
			ink, m = inkMid, matDuelTrailDim
		}
		seg(a, b, ink, m)
		if j < n/2 && mid[j].sub(mid[j+1]).len() >= 0.9 {
			seg(mid[j], mid[j+1], inkMid, matDuelTrailDim)
		}
	}
	for j := 0; j < n/2; j++ {
		if foot[j].sub(foot[j+1]).len() >= 1.3 {
			seg(foot[j], foot[j+1], inkFar, matDuelTrailDim)
		}
	}
}

// duelSparks: where blade meets iron, a spray of sparks flying out and falling, white-hot to
// orange, gone in half a second or so; the clash throws the most.
func duelSparks(c *dotCanvas, g *duelStage, st ambientState, ms []duelMove, t float64, salt uint32) {
	for i, mv := range ms {
		def := duelMoves[mv.kind]
		if def.contact <= 0 {
			continue
		}
		tc := mv.at + float64(def.contact*mv.dur)
		age := t - tc
		if age < 0 || age > 8 {
			continue
		}
		if i+1 < len(ms) && ms[i+1].at <= tc { // cut short before it landed
			continue
		}
		p := duelContactAt(g, ms[:i+1], tc, salt)
		n := 4 + int(9*def.strength)
		if mv.kind == duelClash {
			n = 16 + st.pick(duelSaltSpark, mv.idx, 7)
		}
		ss := st.mix(duelSaltSpark) + uint32(mv.idx*31)
		// sparks fly back towards the samurai's side and up, off the iron
		back := -g.side
		for j := 0; j < n; j++ {
			life := 2.5 + float64(3.5*hash01(j, ss))
			if mv.kind == duelClash {
				life += 1.5
			}
			if age > life {
				continue
			}
			ang := -math.Pi/2 + float64(1.5*(float64(2*hash01(j, ss+1))-1))
			sp := float64(g.k * (1.0 + float64(1.9*hash01(j, ss+2))))
			dir := duelVec{float64(math.Cos(ang) * 0.9), math.Sin(ang)}
			if hash01(j, ss+3) < 0.7 {
				dir.x = math.Abs(dir.x) * back
			} else {
				dir.x = -math.Abs(dir.x) * back
			}
			at := func(a float64) duelVec {
				return p.add(dir.mul(float64(sp * a))).add(dv(0, float64(0.11*float64(a*a))))
			}
			a0 := math.Max(0, age-0.45)
			q0, q1 := at(a0), at(age)
			ink, m := inkLight, matDuelSpark
			if age > 0.55*life {
				ink, m = inkNear, matDuelSparkDim
			}
			d := q1.sub(q0)
			k := int(math.Ceil(d.len())) + 1
			for s := 0; s <= k; s++ {
				q := q0.add(d.mul(float64(s) / float64(k)))
				x, y := roundInt(q.x), roundInt(q.y)
				if g.inArena(x, y) && float64(y) <= g.ground {
					c.use(m)
					c.set(x, y, ink)
				}
			}
		}
	}
}

// duelDust: a small puff along the ground where a foot lands after a long step.
func duelDust(c *dotCanvas, g *duelStage, ms []duelMove, t float64, salt uint32) {
	sx, sf, mx, mf := g.homes()
	puff := func(x float64, age, size float64, key int) {
		if age < 0 || age > 5 {
			return
		}
		for j := 0; j < 5; j++ {
			dir := float64(1 - 2*(j%2))
			r := float64(size * (1.2 + float64(float64(0.8*age)*(0.6+float64(0.5*hash01(j+key, 7120))))))
			y := g.ground - float64(math.Sin(math.Min(math.Pi, float64(age*0.7)))*float64(1.4*hash01(j+key, 7121)))
			px, py := roundInt(x+float64(dir*r)), roundInt(y)
			ink := inkMid
			if age > 2.5 {
				ink = inkFar
			}
			if g.inArena(px, py) {
				c.use(matDuelDust)
				c.set(px, py, ink)
			}
		}
	}
	for i, mv := range ms {
		keys := duelMoves[mv.kind].keys
		for j := 1; j < len(keys); j++ {
			tl := mv.at + float64(keys[j].at*mv.dur)
			if t-tl < 0 || t-tl > 5 || (i+1 < len(ms) && ms[i+1].at < tl) {
				continue
			}
			for f := 0; f < 2; f++ {
				a, b := keys[j-1].s.footF, keys[j].s.footF
				home, face := sx, sf
				who := keys[j].s
				if f == 1 {
					a, b, home, face, who = keys[j-1].m.footF, keys[j].m.footF, mx, mf, keys[j].m
				}
				if math.Abs(b.x-a.x) >= 3.5 && b.y < 0.5 {
					x := duelWorld(g, home, face, who.footF).x
					puff(x, t-tl, g.k, mv.idx*7+j*3+f)
				}
			}
		}
	}
}

// duelFlash: the air lit around the clash for a moment — round the two figures, densest at
// the point — fading once, at fixed dots (an ordered dither), so it only ever thins out.
func duelFlash(c *dotCanvas, g *duelStage, p duelVec, age float64) {
	f := 0.6 * (1 - smoothstep(0.6, 2.6, age))
	cy := math.Min(p.y, g.ground-float64(20*g.k)) // round the bodies, not just the blade
	rx, ry := float64(34*g.k), float64(27*g.k)
	for y := int(cy - 1.3*ry); y <= int(g.ground)+1; y++ {
		for x := int(math.Ceil(math.Max(g.x0, p.x-1.3*rx))); x <= int(math.Min(g.x1, p.x+1.3*rx)); x++ {
			dx, dy := (float64(x)-p.x)/rx, (float64(y)-cy)/ry
			q := float64(dx*dx) + float64(dy*dy)
			ex, ey := (float64(x)-p.x)/8, (float64(y)-p.y)/6
			hot := 1 / (1 + float64(ex*ex) + float64(ey*ey))
			d := f * (float64(0.55*(1-smoothstep(0.35, 1.3, q))) + float64(0.45*hot))
			if d > 0.02 && dither(x, y, d) {
				c.use(matDuelFlash)
				c.set(x, y, inkMid)
			}
		}
	}
}

// duelSlash: one brilliant horizontal line through the point of the clash, flung out across the
// arena and drawn back into the point.
func duelSlash(c *dotCanvas, g *duelStage, p duelVec, age float64) {
	if age < 0.55 || age > 2.6 {
		return
	}
	reach := float64(0.45 * (g.x1 - g.x0))
	grow := smoothstep(0.55, 1.0, age)
	shrink := smoothstep(1.3, 2.6, age)
	lo := p.x - float64(reach*grow) + float64(reach*shrink)
	hi := p.x + float64(reach*grow) - float64(reach*shrink)
	y := roundInt(p.y)
	for x := int(math.Ceil(lo)); x <= int(math.Floor(hi)); x++ {
		if !g.inArena(x, y) {
			continue
		}
		c.use(matFlash)
		c.set(x, y, inkLight)
		near := math.Abs(float64(x)-p.x) < float64(0.3*reach) && age < 1.7
		if near && g.inArena(x, y-1) {
			c.use(matDuelFlash)
			c.set(x, y-1, inkNear)
		}
	}
}

// duelBurst: the clash shakes loose a flurry of petals that fly out, slow, and drift down.
func duelBurst(c *dotCanvas, g *duelStage, st ambientState, key int, p duelVec, age float64) {
	if age < 1.2 || age > 24 {
		return
	}
	a := age - 1.2
	bs := st.mix(duelSaltBurst) + uint32(key*17)
	n := 10 + st.pick(duelSaltBurst, key, 6)
	for j := 0; j < n; j++ {
		ang := -math.Pi/2 + float64(2.6*(float64(2*hash01(j, bs))-1))
		v := float64(g.k * (2.6 + float64(3.6*hash01(j, bs+1))))
		dir := duelVec{math.Cos(ang), float64(0.75 * math.Sin(ang))}
		s := float64(v*a) / (1 + float64(a*0.3)) // slowed by the air
		q := p.add(dir.mul(s))
		q.y += float64(0.05*float64(a*a)) / (1 + float64(a*0.1))
		q.x += float64(1.5 * math.Sin(float64(a*0.35)+float64(6*hash01(j, bs+2))))
		life := 16 + float64(7*hash01(j, bs+3))
		if a > life {
			continue
		}
		ink, m := inkMid, matDuelPetal
		if a > 0.7*life {
			ink, m = inkFar, matDuelPetalDim
		}
		x, y := roundInt(q.x), roundInt(q.y)
		if g.inArena(x, y) && float64(y) <= g.ground {
			c.use(m)
			c.set(x, y, ink)
			if int(a+float64(4*hash01(j, bs+4)))%3 != 0 && g.inArena(x+1, y) {
				c.set(x+1, y, ink)
			}
		}
	}
}
