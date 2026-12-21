package pixel

import "math"

// Ambient scenes drawn behind the whole chat, in the spirit of warp: typing is the throttle,
// a slow drift keeps them breathing when you stop, and Enter is a moment. Every one is a pure
// function of (pos, drift, vel, event); collision plays back a simulation computed once.

// ambientState is everything a scene needs to draw one frame.
type ambientState struct {
	pos       float64 // distance typed
	drift     float64 // idle drift accumulated while the scene is shown
	vel       float64 // current throttle
	event     int     // Enter micro-event ticks remaining
	eventPos  float64 // pos when Enter fired (seeds per-event randomness)
	seed      uint32  // Motion.Seed: picks the small details that vary (variety.go)
	part      float64 // how far into the current tick the clock is (0 ≤ part < 1; Motion.part)
	typed     float64 // the throttle from typing alone, without Enter's surge (Motion.Typed)
	typedPos  float64 // the distance typed at that throttle: pos without Enter's surge (Motion.TypedPos)
	typedEase float64 // typed, eased over about half a second (Motion.TypedEase)
	sends     int     // Enters while the scene was shown (Motion.Sends): the ice fisher's catches
	day       int     // the calendar day (Motion.Day): picks the vending machine's weather
}

func (s ambientState) eventAge() int {
	if s.event <= 0 {
		return 0
	}
	return pixelEventTicks - s.event
}

// eventClock is eventAge carried on through the current tick, so a flourish drawn at 20 fps
// glides between ticks instead of stepping (0 when none).
func (s ambientState) eventClock() float64 {
	if s.event <= 0 {
		return 0
	}
	return float64(s.eventAge()) + s.part
}

// eventPhase runs 0 → 1 over the micro-event (0 when none).
func (s ambientState) eventPhase() float64 {
	if s.event <= 0 {
		return 0
	}
	return float64(s.eventAge()) / pixelEventTicks
}

// energy maps the throttle to 0..1 (0 holding, 1 flat out).
func (s ambientState) energy() float64 { return smoothstep(0, MaxVel*0.85, s.vel) }

// typedEnergy is energy from typing alone, without Enter's surge: for calm scenes whose
// intensity should follow the typist, not jump on every Enter (pond, embers, shore).
func (s ambientState) typedEnergy() float64 { return smoothstep(0, MaxVel*0.85, s.typed) }

// typedEnergyEased is typedEnergy without each keystroke's jolt: for shapes that grow with
// typing (the campfire's tongues), which would otherwise jump with every key.
func (s ambientState) typedEnergyEased() float64 {
	return smoothstep(0, MaxVel*0.85, s.typedEase)
}

// noise2 is smooth 2-D value noise in [0, 1).
func noise2(x, y float64, salt uint32) float64 {
	xi, yi := math.Floor(x), math.Floor(y)
	fx, fy := x-xi, y-yi
	ix, iy := int(xi), int(yi)
	h := func(i, j int) float64 { return hash01(i*73856093^j*19349663, salt) }
	sx, sy := fx*fx*(3-2*fx), fy*fy*(3-2*fy)
	a, b := h(ix, iy), h(ix+1, iy)
	c, d := h(ix, iy+1), h(ix+1, iy+1)
	return (a*(1-sx)+b*sx)*(1-sy) + (c*(1-sx)+d*sx)*sy
}

// ---------------------------------------------------------------------------------------
// /pixel aurora — curtains of light rippling across the top of the sky.

func drawAuroraField(c *dotCanvas, an spaceAnchor, st ambientState) {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	tau := st.drift*2.5 + st.pos*0.7
	e := st.energy()
	flare := math.Sin(st.eventPhase() * math.Pi)
	intensity := 0.5 + 0.4*e + 0.35*flare
	band := (bottom - top) * 0.55
	// Stars behind the curtains: each showing has its own sky.
	stars := w * (bottom - top) / 520
	if st.seed != 0 {
		stars *= 1 + float64(0.25*st.vary(950, 0))
	}
	for i := 0; i < int(stars); i++ {
		c.use(matWarpFar)
		c.set(int(hash01(i, st.mix(951))*w), int(top+hash01(i, st.mix(952))*(bottom-top)), inkFar)
	}
	// Each showing hangs its own colour balance: how far the green reaches up the rays before
	// teal and violet take over, and how strong the violet curtain behind glows.
	greenTo := 0.45 + float64(0.12*st.vary(958, 0))
	tealTo := 0.75 + float64(0.1*st.vary(959, 0))
	back := 0.55 + float64(0.2*st.vary(960, 0))
	// Each Enter's substorm breaks out over its own stretch of sky (the classic brightens all).
	stormX, stormW := 0.0, 0.0
	if st.seed != 0 && st.event > 0 {
		ek := st.eventKey()
		stormX = clampF(an.cx+float64(0.5*an.r*st.vary(961, ek)), 0, w)
		stormW = an.r * (0.42 + float64(0.1*st.vary(962, ek)))
	}
	// Two curtains: a faint violet one behind, a green one in front. Each hangs from a folded
	// lower edge and is made of vertical rays that shimmer sideways over time.
	for layer := 0; layer < 2; layer++ {
		front := layer == 1
		lt := tau * (0.8 + 0.4*float64(layer))
		offset := float64(layer) * 37
		offset += float64(500 * st.vary(963, layer)) // each showing folds its curtains its own way
		baseY := top + band*(0.5+0.18*float64(layer))
		foldSalt, heightSalt, raySalt := st.mix(53+uint32(layer)), st.mix(55+uint32(layer)), st.mix(57)
		for x := 0; x < int(w); x++ {
			fx := float64(x) + offset
			fold := band*0.16*math.Sin(fx*0.014+lt*0.03) + band*0.2*(noise1(fx*0.01+lt*0.01, foldSalt)-0.5)
			base := baseY + fold
			height := band * (0.35 + 0.5*noise1(fx*0.02-lt*0.015, heightSalt))
			ray := math.Pow(0.5+0.5*math.Sin(fx*0.5+3*noise1(fx*0.04+lt*0.025, raySalt)), 3)
			ray *= 0.55 + 0.45*math.Pow(0.5+0.5*math.Sin(fx*0.09-lt*0.22), 2) // travelling shimmer
			if !front {
				ray *= back
			}
			if ray < 0.04 {
				continue
			}
			lift, storm := intensity, flare > 0.3
			if stormW > 0 {
				d := (float64(x) - stormX) / stormW
				spot := math.Exp(-d * d)
				lift = 0.5 + float64(0.4*e) + float64(float64(0.35*flare)*(0.25+float64(1.6*spot)))
				storm = storm && spot > 0.45
			}
			for y := int(base); y > int(base-height) && y > int(top); y-- {
				f := (base - float64(y)) / height
				dens := lift * ray * math.Pow(1-f, 1.2)
				ink := inkMid
				switch {
				case !front:
					c.use(matAuroraViolet)
					ink = inkFar
				case f < 0.1:
					ink = inkNear
					if storm {
						c.use(matAuroraPink)
					} else {
						c.use(matAuroraGreen)
					}
					dens = math.Min(1, dens*1.6)
				case f < greenTo:
					c.use(matAuroraGreen)
				case f < tealTo:
					c.use(matAuroraTeal)
					ink = inkFar
				default:
					c.use(matAuroraViolet)
					ink = inkFar
				}
				if dither(x, y, dens) {
					c.set(x, y, ink)
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------------------
// /pixel fireflies — soft lights wandering and blinking; typing stirs them up.

// fireflyWave is how an Enter's flash spreads: the classic flash lights every firefly at once
// (crests 0); a varied one also sends 1–3 bright crests rippling out from (or in to) a spot in
// the swarm, over a softer glow that still keeps every firefly lit.
type fireflyWave struct {
	crests       int
	ox, oy, maxD float64
	inward       bool
}

func fireflyWaveFor(st ambientState, an spaceAnchor, w, top, bottom float64) fireflyWave {
	ek := st.eventKey()
	fw := fireflyWave{crests: st.pick(967, ek, 4)}
	if fw.crests == 0 {
		return fw
	}
	fw.ox = clampF(an.cx+float64(0.6*an.r*st.vary(968, ek)), 0, w)
	fw.oy = top + float64((bottom-top)*(0.5+float64(0.4*st.vary(969, ek))))
	// The crests sweep the picture's span beside the prose (an.cx ± an.r), not the chat text.
	fw.maxD = math.Hypot(math.Max(fw.ox-(an.cx-an.r), an.cx+an.r-fw.ox), math.Max(fw.oy-top, bottom-fw.oy))
	fw.inward = st.chance(970, ek, 0.35)
	return fw
}

// flash is a firefly's synced glow at (x, y), sync being the micro-event's swell: never below
// it while it's under 0.15, and never below 0.15 after, so every firefly is lit (the note's gate).
func (fw fireflyWave) flash(x, y, sync, phase float64) float64 {
	if fw.crests == 0 || sync < 0.15 {
		return sync
	}
	glow := 0.15 + float64(0.6*(sync-0.15))
	const gap = 0.22
	span := 0.95 - float64(gap*float64(fw.crests-1))
	d := math.Hypot(x-fw.ox, y-fw.oy) / fw.maxD
	for m := 0; m < fw.crests; m++ {
		r := (phase - float64(gap*float64(m))) / span * 1.15
		if fw.inward {
			r = 1.1 - r
		}
		k := (d - r) / 0.18
		glow = math.Max(glow, math.Exp(-k*k))
	}
	return glow
}

func drawFirefliesField(c *dotCanvas, an spaceAnchor, st ambientState) {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	tau := st.drift*3 + st.pos*0.9
	e := st.energy()
	sync := 0.0
	var wave fireflyWave
	if st.event > 0 {
		sync = math.Sin(st.eventPhase() * math.Pi)
		wave = fireflyWaveFor(st, an, w, top, bottom)
	}
	// Each showing has its own swarm: where each firefly hovers, how it wanders, how far.
	rates, xs, ys, xWander, yWander, blinks := st.mix(961), st.mix(962), st.mix(964), st.mix(963), st.mix(965), st.mix(966)
	roam := 1 + float64(0.25*st.vary(971, 0))
	n := int(math.Min(200, math.Max(36, w*(bottom-top)/480)))
	for i := 0; i < n; i++ {
		rate := 0.6 + 0.8*hash01(i, rates)
		wander := 22 + 30*e
		wander *= roam
		x := hash01(i, xs)*w + wander*(noise1(tau*0.012*rate+float64(i)*7.3, xWander)-0.5)*2
		y := top + hash01(i, ys)*(bottom-top) + wander*0.5*(noise1(tau*0.012*rate+float64(i)*3.1, yWander)-0.5)*2
		if y < top || y >= bottom {
			continue
		}
		glow := math.Pow(math.Max(0, math.Sin(tau*0.05*rate+hash01(i, blinks)*2*math.Pi)), 3)
		glow = math.Max(glow, wave.flash(x, y, sync, st.eventPhase()))
		gx, gy := roundInt(x), roundInt(y)
		if glow < 0.15 {
			c.use(matFireflyHalo)
			c.set(gx, gy, inkFar)
			continue
		}
		c.use(matFireflyHalo)
		r := 1.5 + glow*2.5
		c.disc(x, y, r, inkMid, func(xx, yy int) bool {
			if st.seed != 0 && (float64(yy) < top || float64(yy) >= bottom) {
				return false // a varied swarm's halos stay inside the chat band
			}
			d := math.Hypot(float64(xx)-x, float64(yy)-y) / r
			return dither(xx, yy, glow*0.6*(1-d*0.7))
		})
		c.use(matFirefly)
		c.set(gx, gy, inkLight)
		if glow > 0.7 {
			c.set(gx+1, gy, inkLight)
		}
	}
}

// ---------------------------------------------------------------------------------------
// /pixel snow — flakes swaying down and piling up; typing whips up a blizzard.

func drawSnowField(c *dotCanvas, an spaceAnchor, st ambientState) {
	w := float64(c.w)
	top, ground := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	fall := st.drift*12 + st.pos*1.1
	windX := st.pos * 0.9
	e := st.energy()
	depth := math.Min(7, st.drift*0.01+st.pos*0.004)
	// Each showing's drift has its own lie: where it banks up and how long its waves run
	// (only its shape: the depth the readout gives is the same).
	drifts, roll := st.mix(71), 0.04
	if st.seed != 0 {
		roll *= 1 + float64(0.35*st.vary(75, 0))
	}
	pile := func(x float64) float64 { return depth * (0.55 + 0.45*noise1(x*roll, drifts)) }
	gust := 0.0
	// Each Enter's gust whirls at its own place, its own size, either way round.
	gx0, gy0, gr := an.cx, an.cy, an.r
	if st.event > 0 {
		gust = math.Sin(st.eventPhase()*math.Pi) * 1.6
		if st.seed != 0 {
			ek := st.eventKey()
			gx0 = clampF(an.cx+float64(0.35*an.r*st.vary(976, ek)), 0, w)
			gy0 = clampF(an.cy+float64((ground-top)*0.2*st.vary(977, ek)), top, ground)
			gr = an.r * (0.85 + float64(0.2*st.vary(978, ek)))
			gr = math.Min(gr, math.Max(w*0.3, (ground-top)*1.2))
			gust *= 1 + float64(0.25*st.vary(979, ek))
			if st.chance(980, ek, 0.5) {
				gust = -gust
			}
		}
	}
	n := int(math.Min(700, w*(ground-top)/110))
	span := ground - top + 8
	sizes, starts, across, sway := st.mix(971), st.mix(972), st.mix(973), st.mix(974)
	for i := 0; i < n; i++ {
		sp := 0.5 + 0.7*hash01(i, sizes)
		y := top - 4 + wrapModF(hash01(i, starts)*span+fall*sp, span)
		x := wrapModF(hash01(i, across)*w+windX*sp+math.Sin(fall*0.06*sp+hash01(i, sway)*6.28)*3, w)
		if gust != 0 {
			dx, dy := x-gx0, (y-gy0)*2
			d := math.Hypot(dx, dy)
			if d < gr {
				a := gust * (1 - d/gr)
				ca, sa := math.Cos(a), math.Sin(a)
				x, y = gx0+dx*ca-dy*sa, gy0+(dx*sa+dy*ca)/2
			}
		}
		if y < top || y > ground-pile(x) {
			continue
		}
		big := sp > 1.0
		if big {
			c.use(matSnow)
		} else {
			c.use(matSnowFar)
		}
		gx, gy := roundInt(x), roundInt(y)
		if e > 0.45 { // blizzard: flakes streak sideways
			c.lineF(x-(e-0.45)*10*sp, y-1, x, y, inkMid)
		}
		if big {
			c.set(gx, gy, inkNear)
			c.set(gx-1, gy, inkMid)
			c.set(gx+1, gy, inkMid)
			c.set(gx, gy-1, inkMid)
			c.set(gx, gy+1, inkMid)
		} else {
			c.set(gx, gy, inkFar)
		}
	}
	// The drift along the ground.
	c.use(matSnowPile)
	for x := 0; x < int(w); x++ {
		ph := pile(float64(x))
		for y := int(ground - ph); y < int(ground); y++ {
			if y == int(ground-ph) || dither(x, y, 0.55) {
				c.set(x, y, inkMid)
			}
		}
	}
}
