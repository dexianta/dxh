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
	if w <= 0 || bottom <= top {
		return
	}
	// Smooth flight clock: gently quickens as you type without ever rubber-banding or
	// teleporting fireflies when velocity rises or decays.
	tau := st.drift*2.4 + st.typedPos*0.30
	e := st.typedEnergyEased()
	sync := 0.0
	var wave fireflyWave
	if st.event > 0 {
		sync = math.Sin(st.eventPhase() * math.Pi)
		wave = fireflyWaveFor(st, an, w, top, bottom)
	}
	// Each showing has its own swarm: where each firefly hovers, its curved flight path, and blink cadence.
	rates, xs, ys, xWander, yWander, blinks := st.mix(961), st.mix(962), st.mix(964), st.mix(963), st.mix(965), st.mix(966)
	roam := 1 + float64(0.25*st.vary(971, 0))
	topDot, botDot := int(math.Ceil(top)), int(math.Floor(bottom))
	n := int(math.Min(200, math.Max(36, w*(bottom-top)/460)))

	setHalo := func(px, py int, ink uint8) {
		if py < topDot || py >= botDot || px < 0 || px >= c.w {
			return
		}
		c.set(px, py, ink)
	}

	for i := 0; i < n; i++ {
		rate := 0.6 + 0.8*hash01(i, rates)
		depthZ := hash01(i+19, rates) // 0 = distant faint firefly, 1 = close warm firefly
		// Smooth two-harmonic lazy curving flight (bounded args for long-running clocks).
		ax1 := (10 + 14*hash01(i, xWander)) * roam * (0.65 + 0.45*depthZ)
		ax2 := (4 + 7*hash01(i+13, xWander)) * roam
		ay1 := (4.5 + 6.5*hash01(i, yWander)) * roam * (0.65 + 0.45*depthZ)
		ay2 := (2.0 + 3.5*hash01(i+29, yWander)) * roam

		fx1 := 0.055 + 0.045*hash01(i+7, xWander)
		fx2 := 0.13 + 0.08*hash01(i+23, xWander)
		fy1 := 0.048 + 0.042*hash01(i+11, yWander)
		fy2 := 0.11 + 0.07*hash01(i+31, yWander)

		px1 := hash01(i+3, xs) * 2 * math.Pi
		px2 := hash01(i+5, xWander) * 2 * math.Pi
		py1 := hash01(i+9, ys) * 2 * math.Pi
		py2 := hash01(i+17, yWander) * 2 * math.Pi

		dx := ax1*math.Sin(math.Mod(tau*fx1*rate+px1, 2*math.Pi)) + ax2*math.Sin(math.Mod(tau*fx2*rate+px2, 2*math.Pi))
		dy := ay1*math.Sin(math.Mod(tau*fy1*rate+py1, 2*math.Pi)) + ay2*math.Sin(math.Mod(tau*fy2*rate+py2, 2*math.Pi))

		x := wrapModF(hash01(i, xs)*w+dx, w)
		// Keep vertical base well inside the chat band so loops glide naturally without clipping off.
		margin := math.Min(10, (bottom-top)*0.15)
		y := top + margin + hash01(i, ys)*math.Max(1, bottom-top-2*margin) + dy
		if y < top || y >= bottom {
			continue
		}

		// Natural bioluminescent pulse: quiet rest, quick warm ignition, lingering golden fade.
		cycle := wrapModF(tau*0.042*rate+hash01(i, blinks), 1.0)
		var glow float64
		switch {
		case cycle < 0.14:
			glow = smoothstep(0, 0.14, cycle)
		case cycle < 0.54:
			u := (cycle - 0.14) / 0.40
			glow = math.Exp(-3.6 * u)
		default:
			glow = 0
		}
		// Active typing gently stirs more fireflies awake into a warm shimmer.
		if e > 0.05 {
			shimmer := 0.5 + 0.5*math.Sin(math.Mod(tau*0.18*rate+px2, 2*math.Pi))
			glow = math.Max(glow, e*0.42*shimmer)
		}
		glow = math.Max(glow, wave.flash(x, y, sync, st.eventPhase()))

		gx, gy := roundInt(x), roundInt(y)
		if glow < 0.15 {
			c.use(matFireflyHalo)
			setHalo(gx, gy, inkFar)
			continue
		}

		// Clean, monotonic concentric halo (no screen-space dither strobing as fireflies glide).
		c.use(matFireflyHalo)
		// Inner 4-neighbor soft bloom (present for every lit firefly >= 0.15).
		innerInk := inkFar
		if glow >= 0.42 {
			innerInk = inkMid
		}
		setHalo(gx-1, gy, innerInk)
		setHalo(gx+1, gy, innerInk)
		setHalo(gx, gy-1, innerInk)
		setHalo(gx, gy+1, innerInk)

		if glow >= 0.36 {
			// Soft diagonal corners.
			diagInk := inkFar
			if glow >= 0.72 && depthZ > 0.35 {
				diagInk = inkMid
			}
			setHalo(gx-1, gy-1, diagInk)
			setHalo(gx+1, gy-1, diagInk)
			setHalo(gx-1, gy+1, diagInk)
			setHalo(gx+1, gy+1, diagInk)
		}
		if glow >= 0.62 && depthZ > 0.25 {
			// Wide warm lantern aura on bright flashes.
			setHalo(gx-2, gy, inkFar)
			setHalo(gx+2, gy, inkFar)
			setHalo(gx, gy-2, inkFar)
			setHalo(gx, gy+2, inkFar)
		}
		if glow >= 0.85 && depthZ > 0.55 {
			setHalo(gx-2, gy-1, inkFar)
			setHalo(gx+2, gy-1, inkFar)
			setHalo(gx-2, gy+1, inkFar)
			setHalo(gx+2, gy+1, inkFar)
		}

		c.use(matFirefly)
		coreInk := inkNear
		if glow >= 0.32 {
			coreInk = inkLight
		}
		setHalo(gx, gy, coreInk)
		if glow > 0.72 {
			setHalo(gx+1, gy, inkLight)
		}
	}
}

// ---------------------------------------------------------------------------------------
// /pixel rain — drizzle at rest, a slanting downpour as you type; Enter brings lightning.

func drawRainField(c *dotCanvas, an spaceAnchor, st ambientState) {
	w := float64(c.w)
	top, ground := an.chatTop, math.Min(an.chatBottom, float64(c.h))-3
	fall := st.drift*28 + st.pos*2.4
	e := st.energy()
	intensity := 0.07 + 0.93*e
	lean := 0.22 + 0.25*e
	if st.seed != 0 {
		// Each showing has its own wind, a little calmer or gustier, but always within the
		// classic 0.22 → 0.47 slant, leaning further as the rain grows.
		calm := 0.22 + float64(0.06*(1+st.vary(925, 0)))
		lean = calm + float64((0.47-calm)*e)
	}
	n := int(math.Min(900, w*(ground-top)/70))
	// Puddle line.
	c.use(matRainFar)
	for x := 0; x < int(w); x += 3 {
		c.set(x, int(ground)+1, inkFar)
	}
	span := ground - top + 12
	thin, speed, start, across := st.mix(921), st.mix(922), st.mix(923), st.mix(924)
	for i := 0; i < n; i++ {
		if hash01(i, thin) > intensity {
			continue
		}
		sp := 0.75 + 0.5*hash01(i, speed)
		y := top - 10 + wrapModF(hash01(i, start)*span+fall*sp, span)
		x := wrapModF(hash01(i, across)*w+(y-top)*lean, w)
		length := 2 + st.vel*2.6*sp
		near := sp > 1.0
		if near {
			c.use(matRain)
		} else {
			c.use(matRainFar)
		}
		ink := inkMid
		if !near {
			ink = inkFar
		}
		if y < ground {
			c.lineF(x-length*lean, y-length, x, y, ink)
		}
		// Splash as it lands.
		if y >= ground-1 && y < ground+3 {
			c.use(matSplash)
			gx := roundInt(x)
			c.set(gx-1, int(ground)-1, inkNear)
			c.set(gx+1, int(ground)-1, inkNear)
			if near {
				c.set(gx-2, int(ground)-2, inkMid)
				c.set(gx+2, int(ground)-2, inkMid)
			}
		}
	}
	// Enter: lightning — a jagged bolt and a split-second flash across the sky.
	if age := st.eventAge(); st.event > 0 && age < 7 {
		if age < 2 {
			c.use(matLightning)
			for y := int(top); y < int(ground); y++ {
				for x := 0; x < int(w); x++ {
					if dither(x, y, 0.07) {
						c.set(x, y, inkFar)
					}
				}
			}
		}
		seed := int(st.eventPos)
		// Each Enter's bolt has its own shape: where it strikes, how jagged and long its
		// steps, which way it drifts, and how freely it forks (the classic: 14, 4–10, 0.18).
		ek := st.eventKey()
		jag := 14 + float64(6*st.vary(936, ek))
		stride := 1 + float64(0.3*st.vary(937, ek))
		drift := 1.2 * st.vary(938, ek)
		forks := 0.18 + float64(0.1*st.vary(939, ek))
		reach := 24 + float64(10*st.vary(940, ek))
		x := an.cx + (hash01(seed, st.mix(931))-0.5)*an.r*1.4
		// A varied bolt keeps to the picture's span (an.cx ± an.r), on the canvas.
		lo, hi := math.Max(w*0.04, an.cx-an.r), math.Min(w*0.96, an.cx+an.r)
		if st.seed != 0 {
			x = clampF(x, lo, hi)
		}
		y := top
		c.use(matLightning)
		for k := 0; y < ground && k < 60; k++ {
			nx := x + (hash01(seed+k, st.mix(932))-0.5)*jag
			ny := y + 4 + hash01(seed+k, st.mix(933))*6
			fy := ny + 10
			if st.seed != 0 { // a varied bolt strikes the ground and stops there
				nx = clampF(nx+drift, lo, hi)
				ny = math.Min(ground, y+float64(stride*(ny-y)))
				fy = math.Min(ground, ny+10)
			}
			c.lineF(x, y, nx, ny, inkLight)
			if hash01(seed+k, st.mix(934)) < forks { // forks
				c.lineF(nx, ny, nx+(hash01(seed+k, st.mix(935))-0.5)*reach, fy, inkNear)
			}
			x, y = nx, ny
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
