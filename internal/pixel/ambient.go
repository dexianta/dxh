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
// /pixel snow — layered snowfall drifting on shifting breezes and piling up; typing whips
// up a blizzard, and Enter sends a sweeping gust of wind-whipped snow across the scene.

func drawSnowField(c *dotCanvas, an spaceAnchor, st ambientState) {
	w := float64(c.w)
	top, ground := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	if w <= 0 || ground <= top {
		return
	}
	fall := st.drift*12 + st.pos*1.1
	e := st.energy()
	depth := math.Min(7, st.drift*0.01+st.pos*0.004)
	// Each showing's drift has its own lie: where it banks up and how long its waves run
	// (only its shape: the depth the readout gives is the same).
	drifts, roll := st.mix(71), 0.04
	if st.seed != 0 {
		roll *= 1 + float64(0.35*st.vary(75, 0))
	}
	pile := func(x float64) float64 { return depth * (0.55 + 0.45*noise1(x*roll, drifts)) }

	// Shifting global breeze: an analytical integral of three slow incommensurate waves so
	// the wind naturally drifts one way, pauses in calm air, then swings back the other way.
	windSign := 1.0
	windPhase := 0.0
	if st.seed != 0 {
		windPhase = st.vary(968, 0) * math.Pi
		if st.chance(969, 0, 0.5) {
			windSign = -1.0
		}
	}
	p1 := math.Mod(st.drift*0.18+windPhase, 2*math.Pi)
	p2 := math.Mod(st.drift*0.073+windPhase*1.7+1.1, 2*math.Pi)
	p3 := math.Mod(st.drift*0.37+windPhase*0.6+2.4, 2*math.Pi)
	breezeX := windSign * (18*math.Sin(p1) + 11*math.Sin(p2) + 6*math.Sin(p3))
	breezeVel := windSign * (18*0.18*math.Cos(p1) + 11*0.073*math.Cos(p2) + 6*0.37*math.Cos(p3))
	typingWindX := windSign * st.pos * 0.55

	// Enter sends a sweeping wind gust + flurry ribbon forward across the open canvas
	// (monotonic sweep rather than a reversing warp).
	gustEnv := 0.0
	gustPhase := 0.0
	gustDir := windSign
	gx0, gy0, gr := an.cx, an.cy, an.r
	gustCurve := 0.35
	gustSalt := st.mix(981)
	if st.event > 0 {
		gustPhase = st.eventPhase()
		gustEnv = math.Sin(gustPhase * math.Pi)
		if st.seed != 0 {
			ek := st.eventKey()
			gx0 = clampF(an.cx+float64(0.32*an.r*st.vary(976, ek)), 0, w)
			gy0 = clampF(an.cy+float64((ground-top)*0.2*st.vary(977, ek)), top, ground)
			gr = an.r * (0.85 + float64(0.2*st.vary(978, ek)))
			gr = math.Min(gr, math.Max(w*0.3, (ground-top)*1.2))
			gustCurve = 0.25 + 0.35*math.Abs(st.vary(979, ek))
			if st.chance(980, ek, 0.5) {
				gustDir = -gustDir
			}
			gustSalt = st.mix(981) ^ uint32(ek*2654435761)
		}
	}
	gustBandY := math.Max(14, math.Min(gr*0.55, (ground-top)*0.42))
	gustFrontX := gx0 + gustDir*gr*(1.6*gustPhase-0.8)

	// Bounded time coordinates for smooth 2D turbulent air pockets (safe on long-running clocks).
	turbT := wrapModF(st.drift*0.22+st.pos*0.015, 4096)
	turbSaltX, turbSaltY := st.mix(985), st.mix(986)

	n := int(math.Min(700, w*(ground-top)/110))
	span := ground - top + 8
	sizes, starts, across, sway := st.mix(971), st.mix(972), st.mix(973), st.mix(974)
	crossSalt, freqSalt, flutterSalt, shapeSalt := st.mix(975), st.mix(982), st.mix(983), st.mix(984)

	for i := 0; i < n; i++ {
		depthZ := hash01(i, sizes) // 0 = far dust, 1 = near heavy flake
		sp := 0.42 + 0.86*depthZ

		// Independent per-flake cross-current so neighboring flakes can drift opposite ways.
		crossBias := (hash01(i, crossSalt) - 0.5) * 2.0 // -1..+1
		// Two-frequency leaf-like flutter with randomized amplitude & cadence per flake.
		f1 := 0.045 + 0.055*hash01(i, freqSalt)
		f2 := 0.11 + 0.09*hash01(i, flutterSalt)
		phi1 := hash01(i, sway) * 2 * math.Pi
		phi2 := hash01(i, shapeSalt) * 2 * math.Pi
		amp1 := (2.2 + 3.8*(1-depthZ*0.45)) * (0.65 + 0.7*hash01(i+17, sway))
		amp2 := 1.1 + 1.9*hash01(i+31, flutterSalt)
		ft := math.Mod(fall*sp, 2*math.Pi/0.001)
		flutterX := amp1*math.Sin(math.Mod(ft*f1+phi1, 2*math.Pi)) + amp2*math.Sin(math.Mod(ft*f2+phi2, 2*math.Pi))
		flutterY := (0.9 + 1.4*(1-depthZ*0.5)) * math.Sin(math.Mod(ft*(f1*0.85)+phi2, 2*math.Pi))

		baseY := top - 4 + wrapModF(hash01(i, starts)*span+fall*sp, span)
		baseX := wrapModF(hash01(i, across)*w+(breezeX+typingWindX)*(0.45+0.75*depthZ)+crossBias*st.drift*5.5*(0.5+0.5*depthZ)+flutterX, w)

		// Local 2D wind eddies: nearby pockets swirl, drift left/right, or lift gently in updrafts.
		turbScale := (0.6 + 0.7*depthZ) * (1 + e*0.9)
		eddyX := (noise2(baseX*0.022+turbT*0.35, baseY*0.028-turbT*0.18, turbSaltX) - 0.5) * 16 * turbScale
		eddyY := (noise2(baseX*0.026-turbT*0.22, baseY*0.024+turbT*0.25, turbSaltY) - 0.5) * 6.5 * turbScale

		x := wrapModF(baseX+eddyX, w)
		y := baseY + flutterY + eddyY

		// Sweeping Enter gust pushes flakes monotonically forward as the front passes.
		gustStreak := 0.0
		if gustEnv > 0 {
			dxFront := (x - gustFrontX) / math.Max(16, gr*0.55)
			dyBand := (y - gy0) / gustBandY
			bandR2 := dxFront*dxFront + dyBand*dyBand
			if bandR2 < 1.35 {
				local := math.Exp(-bandR2 * 1.9) * gustEnv
				push := gustDir * local * (9 + 11*depthZ) * (0.45 + 0.55*gustPhase)
				lift := math.Sin(x*0.06+gustPhase*math.Pi) * local * 2.5
				x = wrapModF(x+push, w)
				y += lift
				gustStreak = local * (3.5 + 5.5*depthZ)
			}
		}

		if y < top || y > ground-pile(x) {
			continue
		}

		near := depthZ > 0.84
		mid := !near && depthZ > 0.46
		if near {
			c.use(matSnow)
		} else {
			c.use(matSnowFar)
		}
		gx, gy := roundInt(x), roundInt(y)
		topDot := int(math.Ceil(top))
		botDot := int(math.Floor(ground))

		// Blizzard streaks follow the actual local wind direction (not hardcoded rightward).
		if e > 0.45 {
			dirVel := breezeVel*0.35 + windSign*(e-0.45)*11 + crossBias*2.2
			streakX := clampF(dirVel*(0.45+0.65*depthZ), -14, 14)
			streakY := clampF(1.0+1.4*depthZ, 0.8, 3.0)
			c.lineF(x-streakX, math.Max(top, y-streakY), x, y, inkMid)
		} else if gustStreak > 1.2 {
			c.lineF(x-gustDir*gustStreak, math.Max(top, y-0.6), x, y, inkMid)
		}

		if near {
			c.set(gx, gy, inkNear)
			// Varied near-flake shapes so big flakes don't all look like identical stamps.
			switch int(hash01(i, shapeSalt) * 3) {
			case 0: // classic soft cross
				c.set(gx-1, gy, inkMid)
				c.set(gx+1, gy, inkMid)
				if gy-1 >= topDot {
					c.set(gx, gy-1, inkMid)
				}
				if gy+1 < botDot {
					c.set(gx, gy+1, inkMid)
				}
			case 1: // plump 2x2 snowflake
				c.set(gx+1, gy, inkMid)
				if gy+1 < botDot {
					c.set(gx, gy+1, inkMid)
					c.set(gx+1, gy+1, inkFar)
				}
			default: // delicate tumbling diamond/cluster
				c.set(gx-1, gy, inkMid)
				c.set(gx+1, gy, inkFar)
				if gy-1 >= topDot {
					c.set(gx, gy-1, inkFar)
				}
			}
		} else if mid {
			c.set(gx, gy, inkMid)
			if math.Sin(math.Mod(ft*f2+phi2, 2*math.Pi)) > 0.35 {
				c.set(gx+1, gy, inkFar)
			}
		} else {
			c.set(gx, gy, inkFar)
		}
	}

	// Wind-whipped flurry crystals & light spindrift carried along the Enter gust ribbon.
	if gustEnv > 0.04 {
		flurryN := int(clampF(gr*0.55, 24, 52))
		for i := 0; i < flurryN; i++ {
			u := hash01(i, gustSalt)
			v := (hash01(i, gustSalt+1) - 0.5) * 2.0
			spd := 0.65 + 0.75*hash01(i, gustSalt+2)
			// Each flurry crystal sweeps monotonically forward in gustDir along a gentle arc.
			startX := gx0 - gustDir*gr*(0.85-0.95*u)
			travel := gustDir * gr * 1.15 * gustPhase * spd
			fx := startX + travel
			if fx < 0 || fx >= w {
				continue
			}
			arc := math.Sin(gustPhase*math.Pi*1.2+u*4.2) * gustBandY * gustCurve * 0.35
			fy := gy0 + v*gustBandY*0.78 + arc + gustPhase*3.5*spd
			if fy < top+1 || fy > ground-pile(fx) {
				continue
			}
			// Fade flurry density in and out naturally at the ends of the gust.
			if hash01(i, gustSalt+3) > gustEnv*1.15 {
				continue
			}
			bright := hash01(i, gustSalt+4) > 0.52
			if bright {
				c.use(matSnow)
			} else {
				c.use(matSnowFar)
			}
			tail := gustDir * (2.5 + 5.0*gustEnv*spd)
			if fx-tail >= 0 && fx-tail < w {
				c.lineF(fx-tail, math.Max(top, fy-0.7), fx, fy, inkFar)
			}
			gx, gy := roundInt(fx), roundInt(fy)
			if bright {
				c.set(gx, gy, inkNear)
				c.set(gx-roundInt(gustDir), gy, inkMid)
			} else {
				c.set(gx, gy, inkMid)
			}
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
