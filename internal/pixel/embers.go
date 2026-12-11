package pixel

import "math"

// /pixel embers — night, and embers drifting up from a fire just below the picture. Each one
// wavers on the turbulent updraft (a sway, a slowing climb, now and then a swirl) and cools as
// it rises: yellow-white, orange, deep red, dark. Typing feeds the fire: more embers, rising
// faster and higher. Enter: a log settles, and one crisp gust of sparks rises from one spot
// as a warm glow washes up from the bottom edge and dims.
//
// Like rain, it's a pure function of the clock. Each ember slot i is reborn every period on
// the ember clock; the age u of its current life (0 at the bottom, 1 the end of its path)
// sets where it is and how hot. Typing never moves an ember: it runs the clock faster, burns
// each ember longer (so it climbs higher before it goes dark), warms more slots into view,
// throws more two-dot sparks and brightens the fire's glow along the bottom edge. What typing
// lights follows the typing-only throttle (st.typed), so Enter's surge never lights or puts
// out an ember: it only stirs the updraft (the clock runs on with the distance).

const (
	emberIdleRate = 25.0     // ember clock per unit of drift (one per tick at rest)
	emberTypeRate = 0.25     // ember clock per dot typed (flat out, about 1.8× the rest pace)
	emberLifeFrac = 0.6      // the share of a slot's period its ember burns (the rest it waits)
	emberCutRest  = 0.7      // how far along its path an ember goes dark at rest…
	emberCutFed   = 1.0      // …and when the fire is fed flat out
	emberSalt     = 0xE3BE00 // base salt for the embers' hashes
)

// emberView is the scene's layout, in dots.
type emberView struct {
	w, top, bottom float64
	fx             float64 // the fire's middle, just below the bottom edge
	spread         float64 // how far either side of it embers are born
}

func emberLayout(c *dotCanvas, an spaceAnchor, st ambientState) emberView {
	v := emberView{w: float64(c.w), top: an.chatTop, bottom: math.Min(an.chatBottom, float64(c.h))}
	v.fx = clampF(an.cx+float64(0.15*an.r*st.vary(emberSalt+1, 0)), 0, v.w)
	v.spread = an.r * 0.8
	return v
}

// emberClock is the ember clock: one unit a tick at rest, faster as you type.
func emberClock(st ambientState) float64 {
	return float64(st.drift*emberIdleRate) + float64(st.pos*emberTypeRate)
}

// emberFeed is how hard typing is feeding the fire (0..1): the throttle with Enter's surge
// left out, which only stirs the updraft (the clock).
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

func drawEmbersField(c *dotCanvas, an spaceAnchor, st ambientState) {
	v := emberLayout(c, an, st)
	band := v.bottom - v.top
	if band < 12 {
		return
	}
	clock := emberClock(st)
	feed := emberFeed(st)
	sw := int(v.w)

	// The fire's light along the bottom edge: a dotted warm line, unbroken and warmer over
	// the fire, and a fainter line one row up over the fire's middle. How far the warm stretch
	// reaches breathes slowly, a cell at a time.
	glowAt := func(x float64) float64 {
		d := (x - v.fx) / (an.r * 0.9)
		return math.Exp(-d * d)
	}
	base := int(v.bottom) - 1
	breath := st.mix(emberSalt + 2)
	for x := 0; x < sw; x++ {
		g := glowAt(float64(x))
		b := 0.8 + float64(0.35*noise1(float64(float64(x)*0.02)+float64(clock*0.008), breath))
		g *= b * (1 + float64(0.35*feed)) // a fed fire burns brighter
		switch {
		case g > 0.55:
			emberPut(c, x, base, inkFar, matEmberGlow)
		case x%2 == 0:
			emberPut(c, x, base, inkFar, matEmberGlowFar)
		}
		if g > 0.45 && x%4 == 0 {
			emberPut(c, x, base-5, inkFar, matEmberGlowFar)
		}
	}

	// The embers: n0 slots always burn; as many again twice over light as typing feeds the
	// fire (typing alone, so Enter's surge never lights or puts out an ember).
	te := st.typedEnergy()
	n0 := int(clampF(an.r*0.34, 8, 48))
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
		h := band * (0.45 + float64(0.4*hash01(k, heights)))
		h = math.Min(h, band-2)
		climb := 1 - math.Pow(1-u, 1.8) // quick off the fire, slowing as the updraft cools
		y := v.bottom + 1 - float64(h*climb)
		// The updraft's eddies: a slow wander that widens with height, a gentle sway, and
		// the embers fanning out a little as the plume spreads.
		age := float64(u * path)
		wander := float64((3 + float64(16*u)) * (noise1(float64(age*0.035)+float64(float64(k%977)*3.7), sways) - 0.5) * 2)
		sway := float64(1.6 * math.Sin(float64(age*0.16)+float64(6.28*hash01(k, sways+1))))
		x := x0 + wander + sway + float64((x0-v.fx)*0.35*u)
		// Now and then an eddy catches one and swirls it round a small loop.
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
		if y < v.top || y >= float64(base-1) {
			continue
		}
		ink, mat := emberHeat(u+cool, te)
		gx, gy := roundInt(x), roundInt(y)
		emberPut(c, gx, gy, ink, mat)
		// A two-dot spark: a bigger flake, hot enough to streak.
		if hash01(k, winks+2) < 0.12+float64(0.15*te) && u+cool < 0.45 {
			emberPut(c, gx, gy+1, ink, mat)
		}
	}

	// Enter: a log settles. Fresh char flares and one gust of sparks rises from one spot,
	// while a warm glow washes up from the bottom edge and dims.
	if st.event > 0 {
		drawEmberLog(c, an, st, v)
	}
}

// emberLogAt is where Enter's log settles: its own spot each time, in the picture's span.
func emberLogAt(st ambientState, an spaceAnchor, v emberView) float64 {
	x := an.cx + float64((hash01(int(st.eventPos), st.mix(emberSalt+30))-0.5)*an.r)
	lo, hi := math.Max(v.w*0.04, an.cx-float64(an.r*0.8)), math.Min(v.w*0.96, an.cx+float64(an.r*0.8))
	return clampF(x, lo, hi)
}

// emberSparkOn is the lead the sparks get on Enter's clock, so the very first frame already
// shows the fan rather than a knot at its root.
const emberSparkOn = 1.5

func drawEmberLog(c *dotCanvas, an spaceAnchor, st ambientState, v emberView) {
	band := v.bottom - v.top
	ac := st.eventClock()
	ek := st.eventKey()
	bx := emberLogAt(st, an, v)
	base := v.bottom - 1

	// The glow: a soft dome of warm light swelling up from the bottom edge over the log,
	// brightest low in the middle, that brightens and dims (gone by tick 16). It's drawn
	// solid, its warmth graded by colour, not stippled.
	env := smoothstep(0, 1.5, ac) * math.Exp(-math.Max(0, ac-1.5)/4) * (1 - smoothstep(11, 16, ac))
	if env > 0.03 {
		hw := math.Min(band*0.14, 12) * (0.5 + float64(0.5*smoothstep(0, 3, ac)))
		half := an.r * 0.5
		for x := int(bx - float64(1.6*half)); x <= int(bx+float64(1.6*half)); x++ {
			dx := (float64(x) - bx) / half
			gx := math.Exp(-dx * dx)
			top := base - float64(hw*gx*env)
			for y := int(base); float64(y) > top && float64(y) >= v.top; y-- {
				f := (base - float64(y)) / math.Max(hw, 1)
				lvl := float64(env*gx) * (1 - f)
				switch {
				case lvl > 0.7:
					emberPut(c, x, y, inkMid, matEmberGlowHot)
				case lvl > 0.28:
					emberPut(c, x, y, inkFar, matEmberGlow)
				case lvl > 0.1:
					emberPut(c, x, y, inkFar, matEmberGlowFar)
				}
			}
		}
	}

	// The sparks: one fan of streaks from one point, its rays evenly spread, flung up fast and
	// slowing as the gust spends itself. The middle rays fly furthest and burn longest, so the
	// fan settles into an arch that rises, cools and narrows away from its ends.
	sparks := 13 + int(float64(2*st.vary(emberSalt+31, ek)))
	cone := 0.78 + float64(0.08*st.vary(emberSalt+32, ek))
	lean := float64(0.12 * st.vary(emberSalt+33, ek))
	reach := math.Min(band*0.6, 96)
	seed := int(st.eventPos)
	t := ac + emberSparkOn
	for j := 0; j < sparks; j++ {
		q := (float64(j)+0.5+float64(0.5*(hash01(seed+j, st.mix(emberSalt+34))-0.5)))/float64(sparks)*2 - 1
		sp := 0.5 + float64(math.Cos(q*math.Pi/2)*0.4) + float64(0.1*hash01(seed+j, st.mix(emberSalt+35)))
		life := 4 + float64(7*sp) + float64(1.0*hash01(seed+j, st.mix(emberSalt+37)))
		if t >= life {
			continue
		}
		u := t / life
		var ink uint8
		var mat pixelMat
		switch {
		case u < 0.15:
			ink, mat = inkNear, matEmberFlare
		case u < 0.3:
			ink, mat = inkNear, matEmberWhite
		case u < 0.55:
			ink, mat = inkNear, matEmberOrange
		default:
			ink, mat = inkMid, matEmberRed
		}
		a := lean + float64(cone*q)
		sa, ca := math.Sin(a), math.Cos(a)
		d := float64(reach*sp) * (1 - math.Exp(-t/2.4))
		lift := float64(0.5 * t)
		// A streak along its ray while it's fast, shrinking to a dot as it slows; never
		// nearer the root than a few dots.
		tail := float64((1.5 + float64(0.3*d)) * (1 - smoothstep(0.12, 0.4, u)))
		d0 := math.Max(math.Min(5, d), d-tail)
		steps := int(math.Ceil((d-d0)*2)) + 1
		for s := 0; s <= steps; s++ {
			dd := d0 + float64((d-d0)*float64(s)/float64(steps))
			px, py := bx+float64(dd*sa), base-float64(dd*ca)-lift
			if py < v.top || py >= v.bottom {
				continue
			}
			emberPut(c, roundInt(px), roundInt(py), ink, mat)
		}
	}
}

// embersReadout is the HUD figure: how well fed the fire is.
func embersReadout(st ambientState) string {
	switch e := emberFeed(st); {
	case e < 0.15:
		return "embers · low"
	case e < 0.45:
		return "embers · steady"
	case e < 0.8:
		return "embers · lively"
	}
	return "embers · roaring"
}
