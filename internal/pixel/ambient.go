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
// /pixel neon — a synthwave grid rushing towards you under a striped sunset.

func drawNeonField(c *dotCanvas, an spaceAnchor, st ambientState) {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	horizon := math.Round(top + (bottom-top)*0.42)
	vx := an.cx
	t := st.pos*0.9 + st.drift*5
	boost := Boost(st.vel, 0)
	flare := math.Sin(st.eventPhase() * math.Pi)

	// Night sky: each showing scatters its own stars, a few more or fewer.
	stars := w * (horizon - top) / 420
	if st.seed != 0 {
		stars *= 1 + float64(0.3*st.vary(904, 0))
	}
	for i := 0; i < int(stars); i++ {
		c.use(matWarpMid)
		ink := inkFar
		if hash01(i, st.mix(903)) < 0.2 {
			ink = inkMid
		}
		c.set(int(hash01(i, st.mix(901))*w), int(top+hash01(i, st.mix(902))*(horizon-top-4)), ink)
	}
	// The sun: a striped disc sinking into the horizon, gold at the crown to hot pink below.
	sr := math.Max(6, math.Min(an.r*0.3, (horizon-top)*0.85))
	sunCY := horizon - sr*0.3
	for y := int(sunCY - sr); y < int(horizon); y++ {
		fy := (float64(y) - (sunCY - sr)) / (2 * sr)
		if fy > 0.42 {
			gap := 1 + int((fy-0.42)*6)
			if wrapMod(y, gap+3) < gap {
				continue
			}
		}
		switch {
		case fy < 0.33:
			c.use(matNeonSunTop)
		case fy < 0.6:
			c.use(matNeonSunMid)
		default:
			c.use(matNeonSunLow)
		}
		ink := inkNear
		if flare > 0.3 {
			ink = inkLight
		}
		half := math.Sqrt(math.Max(0, sr*sr-(float64(y)-sunCY)*(float64(y)-sunCY)))
		for x := int(vx - half); x <= int(vx+half); x++ {
			c.set(x, y, ink)
		}
	}
	if flare > 0.05 {
		// Each Enter flares its own way: how many rays, how finely dashed, and which side of
		// the sun throws them furthest (the classic flare is an even crown of 14).
		ek := st.eventKey()
		rays := 14 + roundInt(3*st.vary(905, ek))
		dash := 1.5 + float64(0.35*st.vary(906, ek))
		hot := math.Pi * (1.5 + float64(0.38*st.vary(907, ek))) // where the flare leans: left … right
		lean := 0.9 * math.Abs(st.vary(908, ek))                // how hard it leans (0: even)
		c.use(matNeonSunTop)
		for k := 0; k < rays; k++ {
			a := math.Pi + float64(k)/float64(rays-1)*math.Pi
			reach := sr * (1.4 + flare*1.2)
			if lean > 0 {
				da := (a - hot) / 0.55
				reach += float64(float64(sr*flare) * float64(lean*math.Exp(-da*da)) * 1.2)
			}
			for d := sr * 1.15; d < reach; d += dash {
				y := roundInt(sunCY + math.Sin(a)*d*0.8)
				if st.seed != 0 && float64(y) < top { // a varied flare stays under the chat's top
					break
				}
				c.set(roundInt(vx+math.Cos(a)*d), y, inkNear)
			}
		}
	}
	// Wireframe mountains either side of the sun.
	// Each showing raises its own range: the ridgeline, its height and the hatching's step.
	c.use(matNeonMountain)
	prev := -1
	ridge, crag := st.mix(31), st.mix(32)
	tall := 1 + float64(0.18*st.vary(33, 0))
	hatch := st.pick(34, 0, 7)
	for x := 0; x < int(w); x++ {
		d := math.Abs(float64(x) - vx)
		amp := smoothstep(sr*1.05, sr*1.9, d) * (horizon - top) * 0.45
		amp *= tall
		hgt := amp * (0.65*noise1(float64(x)*0.03, ridge) + 0.35*noise1(float64(x)*0.11, crag))
		y := roundInt(horizon - 1 - hgt)
		if amp < 0.5 {
			prev = -1
			continue
		}
		c.set(x, y, inkMid)
		if prev >= 0 && absInt(prev-y) > 1 {
			for yy := min(prev, y) + 1; yy < max(prev, y); yy++ {
				c.set(x, yy, inkMid)
			}
		}
		prev = y
		if (x+hatch)%7 == 0 { // wire hatching down the slopes
			for yy := y + 2; yy < int(horizon); yy += 2 {
				c.set(x, yy, inkFar)
			}
		}
	}
	// Horizon and the grid floor.
	c.use(matNeonGrid)
	c.line(0, int(horizon), int(w)-1, int(horizon), inkNear)
	phase := wrapModF(t/10, 1)
	for i := 0; i < 36; i++ {
		d := float64(i) + 1 - phase
		if d < 0.6 {
			continue
		}
		y := horizon + (bottom-horizon)/d
		if y >= bottom || y <= horizon+0.5 {
			continue
		}
		ink, mat := inkFar, matNeonGridFar
		switch {
		case d < 2.5:
			ink, mat = inkNear, matNeonGrid
		case d < 7:
			ink, mat = inkMid, matNeonGrid
		}
		c.use(mat)
		if d < 7 {
			c.line(0, roundInt(y), int(w)-1, roundInt(y), ink)
			continue
		}
		// Far lines crowd towards the horizon: thin them so it stays a grid, not a wall.
		dens := 6 / d * 0.7
		yy := roundInt(y)
		if c.at(0, yy) != inkNone && d > 12 {
			continue
		}
		for x := 0; x < int(w); x++ {
			if dither(x, yy, dens) {
				c.set(x, yy, ink)
			}
		}
	}
	lane := 18.0
	// Only lanes that leave through the bottom or at a real angle; the outermost ones would
	// run almost flat along the horizon and smear into a solid band.
	maxK := int(math.Ceil(w * 1.3 / (lane * 3)))
	for k := -maxK; k <= maxK; k++ {
		bx := vx + float64(k)*lane*3
		c.use(matNeonGrid)
		ink := inkMid
		if absInt(k) > 6 {
			ink = inkFar
		}
		c.lineF(vx+float64(k)*0.6, horizon+1, bx, bottom-1, ink)
	}
	// Flat out: cyan speed lines streaking along the floor.
	if boost > 0.02 {
		c.use(matNeonSpeed)
		for j := 0; j < int(boost*36); j++ {
			y := horizon + (bottom-horizon)*(0.25+0.75*hash01(j, 911))
			dir := 1.0
			if j%2 == 1 {
				dir = -1
			}
			x := wrapModF(hash01(j, 912)*w+dir*t*7, w)
			length := 8 + 26*boost*(y-horizon)/(bottom-horizon)
			c.lineF(x, y, x+dir*length, y, inkNear)
		}
	}
}

// ---------------------------------------------------------------------------------------
// /pixel rain — a slanting rainstorm; typing turns drizzle into a downpour.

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
// /pixel currents — particles riding a slowly morphing flow field, like a live wind map.

// whirlpool is Enter's vortex: where it sits, how hard it pulls (0..1), how far its pull
// reaches, and which way it turns (+1 the classic way, -1 the other).
type whirlpool struct{ x, y, pull, reach, spin float64 }

// currentAngle is the flow's heading at (x, y); field reseeds the noise (0: the classic flow).
func currentAngle(x, y, tau float64, field uint32, vortex *whirlpool) float64 {
	a := 2 * math.Pi * (noise2(x*0.011, y*0.022+tau*0.01, 41^field)*1.4 + noise2(x*0.03+tau*0.004, y*0.05, 42^field)*0.4)
	if vortex != nil && vortex.pull > 0 {
		dx, dy := x-vortex.x, y-vortex.y
		d := math.Hypot(dx, dy*2)
		k := vortex.pull * math.Exp(-d/vortex.reach)
		if vortex.spin < 0 {
			a = a*(1-k) + (math.Atan2(dy, dx)-math.Pi/2-0.4)*k
		} else {
			a = a*(1-k) + (math.Atan2(dy, dx)+math.Pi/2+0.4)*k
		}
	}
	return a
}

func drawCurrentsField(c *dotCanvas, an spaceAnchor, st ambientState) {
	w, h := float64(c.w), float64(c.h)
	top, bottom := an.chatTop, math.Min(an.chatBottom, h)
	tau := st.drift*1.2 + st.pos*0.2
	flow := st.drift*2.5 + st.pos*1.3
	e := st.energy()
	trail := 4 + int(e*16)
	const step, life = 2.0, 64.0
	var vortex *whirlpool
	if st.event > 0 {
		vortex = &whirlpool{an.cx, bottom - 18, math.Sin(st.eventPhase() * math.Pi), 70, 1}
		if st.seed != 0 {
			// Each Enter drops its whirlpool somewhere new, its own size, either way round.
			ek := st.eventKey()
			low := math.Max(top, bottom-18)
			vortex.x = clampF(an.cx+float64(0.45*an.r*st.vary(945, ek)), w*0.05, w*0.95)
			vortex.y = low - float64(float64((low-top)*0.55)*float64(0.5+float64(0.5*st.vary(946, ek))))
			vortex.reach = 70 + float64(18*st.vary(947, ek))
			if st.chance(948, ek, 0.5) {
				vortex.spin = -1
			}
		}
	}
	field := st.mix(0) // each showing's flow takes its own shape
	mats := []pixelMat{matCurrentA, matCurrentB, matCurrentC}
	n := int(math.Min(520, w*(bottom-top)/150))
	speeds, ages, xs, ys := st.mix(941), st.mix(942), st.mix(943), st.mix(944)
	for i := 0; i < n; i++ {
		sp := 0.7 + 0.6*hash01(i, speeds)
		lt := flow*sp + hash01(i, ages)*life
		cyc := int(math.Floor(lt / life))
		age := lt - float64(cyc)*life
		x := hash01(i*31+cyc, xs) * w
		y := top + hash01(i*31+cyc, ys)*(bottom-top)
		steps := int(age / step)
		pts := make([][2]float64, 0, steps+1)
		pts = append(pts, [2]float64{x, y})
		for s := 0; s < steps; s++ {
			a := currentAngle(x, y, tau, field, vortex)
			x += math.Cos(a) * step
			y += math.Sin(a) * step * 0.6
			pts = append(pts, [2]float64{x, y})
		}
		fade := math.Min(1, age/10) * math.Min(1, (life-age)/10) // ease in and out
		mat := mats[i%len(mats)]
		from := max(0, len(pts)-1-trail)
		for k := from; k < len(pts); k++ {
			f := float64(k-from+1) / float64(len(pts)-from)
			p := pts[k]
			if p[1] < top || p[1] >= bottom {
				continue
			}
			ink := inkFar
			switch {
			case k == len(pts)-1:
				ink = inkNear
			case f > 0.6:
				ink = inkMid
			}
			if dither(roundInt(p[0]), roundInt(p[1]), fade*(0.35+0.65*f)) {
				c.use(mat)
				c.set(roundInt(p[0]), roundInt(p[1]), ink)
			}
		}
	}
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

// ---------------------------------------------------------------------------------------
// /pixel galaxy — a spiral galaxy turning; typing spins it, Enter lights a supernova.

func drawGalaxyField(c *dotCanvas, an spaceAnchor, st ambientState) {
	cx, cy := an.cx, an.cy
	R := an.r * 0.95
	tilt := 0.42
	rot := st.drift*0.02 + st.pos*0.012
	smear := math.Min(0.05, st.vel*0.02)
	// Each showing's galaxy (variety.go): arms wound a little tighter or looser, turned to
	// their own starting angle, with their own star-forming knots. The rate of turn, and so
	// the 250 Myr a turn the notes and readout give, never changes.
	pitch := 2.4 + float64(0.35*st.vary(990, 0))
	armPh := math.Pi * st.vary(990, 1)
	drawBackdropStars(c, st.mix(991), 0.0012)
	n := int(math.Min(1400, math.Max(300, R*11)))
	for i := 0; i < n; i++ {
		u := hash01(i, 992)
		r := R * (0.05 + 0.95*math.Pow(u, 0.85))
		onArm := hash01(i, 993) < 0.72
		var theta float64
		switch {
		case onArm && st.seed != 0:
			arm := float64(i%2)*math.Pi + armPh
			theta = arm + float64(pitch*math.Log(r/(R*0.05))) + float64((hash01(i, 994)-0.5)*0.55)
		case onArm:
			arm := float64(i%2) * math.Pi
			theta = arm + 2.4*math.Log(r/(R*0.05)) + (hash01(i, 994)-0.5)*0.55
		default:
			theta = hash01(i, 995) * 2 * math.Pi
		}
		omega := 1 + 0.5*(1-u)
		theta += rot * omega
		x, y := cx+math.Cos(theta)*r, cy+math.Sin(theta)*r*tilt
		ink, mat := inkMid, matGalaxyArm
		switch {
		case r < R*0.16:
			ink, mat = inkNear, matGalaxyCore
		case !onArm:
			ink, mat = inkFar, matGalaxyDust
		case hash01(i, st.mix(996)) < 0.05:
			ink, mat = inkNear, matGalaxyNebula
		case hash01(i, 997) < 0.25:
			ink = inkNear
		}
		c.use(mat)
		if smear > 0.01 {
			tt := theta - smear*omega
			c.lineF(cx+math.Cos(tt)*r, cy+math.Sin(tt)*r*tilt, x, y, ink)
		} else {
			c.set(roundInt(x), roundInt(y), ink)
		}
	}
	// The bright bulge.
	c.use(matGalaxyCore)
	core := R * 0.12
	c.disc(cx, cy, core, inkLight, func(x, y int) bool {
		d := math.Hypot(float64(x)-cx, (float64(y)-cy)/tilt*0.6) / core
		return dither(x, y, 0.9*(1-d))
	})
	// Enter: a supernova somewhere in the arms (in a varied showing, right on one of them).
	if st.event > 0 {
		seed := int(st.eventPos)
		r := R * (0.35 + 0.4*hash01(seed, st.mix(998)))
		th := hash01(seed, st.mix(999))*2*math.Pi + rot
		if st.seed != 0 {
			// The arm's angle at this radius, turned as its stars there have turned.
			u := math.Pow((r/R-0.05)/0.95, 1/0.85)
			arm := float64(st.pick(997, st.eventKey(), 2))*math.Pi + armPh
			th = arm + float64(pitch*math.Log(r/(R*0.05))) + float64(rot*(1+float64(0.5*(1-u)))) + float64(0.15*st.vary(998, st.eventKey()))
		}
		sx, sy := cx+math.Cos(th)*r, cy+math.Sin(th)*r*tilt
		p := st.eventPhase()
		c.use(matFlash)
		c.disc(sx, sy, 1.5+2*math.Sin(p*math.Pi), inkLight, nil)
		ring := 3 + p*18
		for a := 0.0; a < 2*math.Pi; a += 0.2 {
			c.set(roundInt(sx+math.Cos(a)*ring), roundInt(sy+math.Sin(a)*ring*0.6), inkNear)
		}
	}
}
