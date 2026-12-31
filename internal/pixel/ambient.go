package pixel

import "math"

// Ambient scenes drawn behind the whole chat, in the spirit of warp: typing is the throttle,
// a slow drift keeps them breathing when you stop, and Enter is a moment. Every one is a pure
// function of (pos, drift, vel, event); collision plays back a simulation computed once.

// ambientState is everything a scene needs to draw one frame.
type ambientState struct {
	pos       float64 // distance typed
	drift     float64 // idle drift accumulated while the scene is shown
	wind      float64 // how far the rain has blown sideways so far (Motion.rainWind)
	vel       float64 // current throttle
	velEase   float64 // vel, eased over about half a second (Motion.velEase), if eased is set
	eased     bool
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

// firefliesEach places the swarm between top and bottom on a sky w dots wide: where each
// firefly is, how brightly it glows now and how near it is (0 far, 1 close).
func firefliesEach(an spaceAnchor, st ambientState, w, top, bottom float64, each func(x, y, glow, depthZ float64)) {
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
	n := int(math.Min(200, math.Max(36, w*(bottom-top)/460)))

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

		each(x, y, glow, depthZ)
	}
}

func drawFirefliesField(c *dotCanvas, an spaceAnchor, st ambientState) {
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	topDot, botDot := int(math.Ceil(top)), int(math.Floor(bottom))
	setHalo := func(px, py int, ink uint8) {
		if py < topDot || py >= botDot || px < 0 || px >= c.w {
			return
		}
		c.set(px, py, ink)
	}

	firefliesEach(an, st, float64(c.w), top, bottom, func(x, y, glow, depthZ float64) {
		gx, gy := roundInt(x), roundInt(y)
		if glow < 0.15 {
			c.use(matFireflyHalo)
			setHalo(gx, gy, inkFar)
			return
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
	})
}
