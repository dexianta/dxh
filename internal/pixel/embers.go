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
// each ember longer (so it climbs higher before it goes dark), throws more two-dot sparks and
// brightens the fire's glow along the bottom edge.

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

// emberFeed is how hard typing is feeding the fire (0..1).
func emberFeed(st ambientState) float64 { return st.energy() }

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

	// The fire's light along the bottom edge: a dotted warm line, brightest over the fire,
	// and a faint glow above it there that breathes slowly, a stretch at a time.
	glowAt := func(x float64) float64 {
		d := (x - v.fx) / (an.r * 0.9)
		return math.Exp(-d * d)
	}
	base := int(v.bottom) - 1
	breath := st.mix(emberSalt + 2)
	for x := 0; x < sw; x += 2 {
		mat := matEmberGlowFar
		if glowAt(float64(x)) > 0.45 {
			mat = matEmberGlow
		}
		emberPut(c, x, base, inkFar, mat)
	}
	for x := 0; x < sw; x++ {
		g := glowAt(float64(x))
		if g < 0.15 {
			continue
		}
		b := 0.55 + float64(0.45*noise1(float64(float64(x)*0.03)+float64(clock*0.006), breath))
		b *= 1 + float64(0.6*feed) // a fed fire burns brighter
		for k := 1; k <= 8; k++ {
			dens := float64(g*b) * (0.36 - float64(0.042*float64(k)))
			if dither(x, base-k, dens) {
				emberPut(c, x, base-k, inkFar, matEmberGlowFar)
			}
		}
	}

	// The embers.
	n := int(clampF(an.r*0.28, 8, 40))
	cutMax := emberCutRest + float64((emberCutFed-emberCutRest)*feed)
	periods, phases := st.mix(emberSalt+10), st.mix(emberSalt+11)
	births, heights, sways, swirls, winks := st.mix(emberSalt+13), st.mix(emberSalt+14), st.mix(emberSalt+15), st.mix(emberSalt+16), st.mix(emberSalt+17)
	for i := 0; i < n; i++ {
		cut := cutMax
		path := 60 + float64(30*hash01(i, periods)) // ember clock its whole path takes
		period := path / emberLifeFrac
		// Phases are spread evenly over the slots, so about as many burn at any moment.
		ph := clock + float64(period*((float64(i)+float64(0.8*hash01(i, phases)))/float64(n)))
		g := int(math.Floor(ph / period))
		u := wrapModF(ph, period) / path
		// Each life is its own ember: where it's born, how high it climbs, how it sways.
		k := i*7919 + g
		if hash01(k, winks) < 0.25 { // some wink out early
			cut *= 0.35 + float64(0.4*hash01(k, winks+1))
		}
		if u >= cut {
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
		if y < v.top || y >= v.bottom {
			continue
		}
		ink, mat := emberHeat(u, feed)
		gx, gy := roundInt(x), roundInt(y)
		emberPut(c, gx, gy, ink, mat)
		// A two-dot spark: a bigger flake, hot enough to streak.
		if hash01(k, winks+2) < 0.12+float64(0.15*feed) && u < 0.45 {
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

func drawEmberLog(c *dotCanvas, an spaceAnchor, st ambientState, v emberView) {
	band := v.bottom - v.top
	ac := st.eventClock()
	ek := st.eventKey()
	bx := emberLogAt(st, an, v)
	base := v.bottom - 1

	// The glow: rises fast from the bottom edge, brightens, then dims (gone by tick 17).
	env := smoothstep(0, 1.5, ac) * math.Exp(-math.Max(0, ac-1.5)/4.5) * (1 - smoothstep(12, 17, ac))
	if env > 0.02 {
		hw := math.Min(band*0.3, 26) * smoothstep(0, 3, ac)
		half := an.r * 0.45
		for x := int(bx - float64(2*half)); x <= int(bx+float64(2*half)); x++ {
			dx := (float64(x) - bx) / half
			gx := math.Exp(-dx * dx)
			for y := int(base); y >= int(base-hw) && float64(y) >= v.top; y-- {
				f := (base - float64(y)) / math.Max(hw, 1)
				dens := float64(env*gx) * math.Pow(1-f, 1.6) * 0.6
				if !dither(x, y, dens) {
					continue
				}
				if dens > 0.3 {
					emberPut(c, x, y, inkMid, matEmberGlowHot)
				} else {
					emberPut(c, x, y, inkFar, matEmberGlow)
				}
			}
		}
	}

	// The sparks: one fan from one point, flung up fast and slowing as the gust spends itself,
	// short bright tails shrinking to dots as they cool.
	sparks := 22 + int(float64(6*st.vary(emberSalt+31, ek)))
	cone := 0.62 + float64(0.1*st.vary(emberSalt+32, ek))
	lean := float64(0.12 * st.vary(emberSalt+33, ek))
	reach := math.Min(band*0.6, 96)
	seed := int(st.eventPos)
	pos := func(j int, t float64) (float64, float64) {
		a := lean + float64(cone*(2*hash01(seed+j, st.mix(emberSalt+34))-1))
		s := 0.45 + float64(0.55*hash01(seed+j, st.mix(emberSalt+35)))
		d := float64(reach*s) * (1 - math.Exp(-t/3.2))
		wob := float64(2.5 * (t / 16) * (noise1(float64(t*0.25)+float64(float64(j)*5.3), st.mix(emberSalt+36)) - 0.5) * 2)
		return bx + float64(d*math.Sin(a)) + wob, base - float64(d*math.Cos(a)) - float64(0.6*t)
	}
	for j := 0; j < sparks; j++ {
		life := 6.5 + float64(5*hash01(seed+j, st.mix(emberSalt+37)))
		if ac >= life {
			continue
		}
		u := ac / life
		var ink uint8
		var mat pixelMat
		switch {
		case u < 0.14:
			ink, mat = inkNear, matEmberFlare
		case u < 0.24:
			ink, mat = inkNear, matEmberWhite
		case u < 0.5:
			ink, mat = inkNear, matEmberOrange
		case u < 0.75:
			ink, mat = inkMid, matEmberRed
		default:
			ink, mat = inkFar, matEmberDark
		}
		x1, y1 := pos(j, ac)
		tail := float64(0.55 * (1 - smoothstep(0.2, 0.5, u)))
		x0, y0 := pos(j, math.Max(0, ac-tail))
		steps := int(math.Ceil(math.Hypot(x1-x0, y1-y0)*2)) + 1
		for s := 0; s <= steps; s++ {
			f := float64(s) / float64(steps)
			px, py := x0+float64((x1-x0)*f), y0+float64((y1-y0)*f)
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
