package tui

import "math"

// Ambient scenes drawn behind the whole chat, in the spirit of warp: typing is the throttle,
// a slow drift keeps them breathing when you stop, and Enter is a moment. Every one is a pure
// function of (pos, drift, vel, event) except life, which is a real cellular automaton.

// ambientState is everything a scene needs to draw one frame.
type ambientState struct {
	pos      float64 // distance typed
	drift    float64 // idle drift accumulated while the scene is shown
	vel      float64 // current throttle
	event    int     // Enter micro-event ticks remaining
	eventPos float64 // pos when Enter fired (seeds per-event randomness)
}

func (s ambientState) eventAge() int {
	if s.event <= 0 {
		return 0
	}
	return pixelEventTicks - s.event
}

// eventPhase runs 0 → 1 over the micro-event (0 when none).
func (s ambientState) eventPhase() float64 {
	if s.event <= 0 {
		return 0
	}
	return float64(s.eventAge()) / pixelEventTicks
}

// energy maps the throttle to 0..1 (0 holding, 1 flat out).
func (s ambientState) energy() float64 { return smoothstep(0, pixelMaxVel*0.85, s.vel) }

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
	boost := warpBoost(st.vel, 0)
	flare := math.Sin(st.eventPhase() * math.Pi)

	// Night sky.
	for i := 0; i < int(w*(horizon-top)/420); i++ {
		c.use(matWarpMid)
		ink := inkFar
		if hash01(i, 903) < 0.2 {
			ink = inkMid
		}
		c.set(int(hash01(i, 901)*w), int(top+hash01(i, 902)*(horizon-top-4)), ink)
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
		c.use(matNeonSunTop)
		for k := 0; k < 14; k++ {
			a := math.Pi + float64(k)/13*math.Pi
			for d := sr * 1.15; d < sr*(1.4+flare*1.2); d += 1.5 {
				c.set(roundInt(vx+math.Cos(a)*d), roundInt(sunCY+math.Sin(a)*d*0.8), inkNear)
			}
		}
	}
	// Wireframe mountains either side of the sun.
	c.use(matNeonMountain)
	prev := -1
	for x := 0; x < int(w); x++ {
		d := math.Abs(float64(x) - vx)
		amp := smoothstep(sr*1.05, sr*1.9, d) * (horizon - top) * 0.45
		hgt := amp * (0.65*noise1(float64(x)*0.03, 31) + 0.35*noise1(float64(x)*0.11, 32))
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
		if x%7 == 0 { // wire hatching down the slopes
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
		c.use(matDiscoCyan)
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
	n := int(math.Min(900, w*(ground-top)/70))
	// Puddle line.
	c.use(matRainFar)
	for x := 0; x < int(w); x += 3 {
		c.set(x, int(ground)+1, inkFar)
	}
	span := ground - top + 12
	for i := 0; i < n; i++ {
		if hash01(i, 921) > intensity {
			continue
		}
		sp := 0.75 + 0.5*hash01(i, 922)
		y := top - 10 + wrapModF(hash01(i, 923)*span+fall*sp, span)
		x := wrapModF(hash01(i, 924)*w+(y-top)*lean, w)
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
		x := an.cx + (hash01(seed, 931)-0.5)*an.r*1.4
		y := top
		c.use(matLightning)
		for k := 0; y < ground && k < 60; k++ {
			nx := x + (hash01(seed+k, 932)-0.5)*14
			ny := y + 4 + hash01(seed+k, 933)*6
			c.lineF(x, y, nx, ny, inkLight)
			if hash01(seed+k, 934) < 0.18 { // forks
				c.lineF(nx, ny, nx+(hash01(seed+k, 935)-0.5)*24, ny+10, inkNear)
			}
			x, y = nx, ny
		}
	}
}

// ---------------------------------------------------------------------------------------
// /pixel currents — particles riding a slowly morphing flow field, like a live wind map.

func currentAngle(x, y, tau float64, vortex *[3]float64) float64 {
	a := 2 * math.Pi * (noise2(x*0.011, y*0.022+tau*0.01, 41)*1.4 + noise2(x*0.03+tau*0.004, y*0.05, 42)*0.4)
	if vortex != nil && vortex[2] > 0 {
		dx, dy := x-vortex[0], y-vortex[1]
		d := math.Hypot(dx, dy*2)
		k := vortex[2] * math.Exp(-d/70)
		a = a*(1-k) + (math.Atan2(dy, dx)+math.Pi/2+0.4)*k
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
	var vortex *[3]float64
	if st.event > 0 {
		vortex = &[3]float64{an.cx, bottom - 18, math.Sin(st.eventPhase() * math.Pi)}
	}
	mats := []pixelMat{matCurrentA, matCurrentB, matCurrentC}
	n := int(math.Min(520, w*(bottom-top)/150))
	for i := 0; i < n; i++ {
		sp := 0.7 + 0.6*hash01(i, 941)
		lt := flow*sp + hash01(i, 942)*life
		cyc := int(math.Floor(lt / life))
		age := lt - float64(cyc)*life
		x := hash01(i*31+cyc, 943) * w
		y := top + hash01(i*31+cyc, 944)*(bottom-top)
		steps := int(age / step)
		pts := make([][2]float64, 0, steps+1)
		pts = append(pts, [2]float64{x, y})
		for s := 0; s < steps; s++ {
			a := currentAngle(x, y, tau, vortex)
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
	// Stars behind the curtains.
	for i := 0; i < int(w*(bottom-top)/520); i++ {
		c.use(matWarpFar)
		c.set(int(hash01(i, 951)*w), int(top+hash01(i, 952)*(bottom-top)), inkFar)
	}
	// Two curtains: a faint violet one behind, a green one in front. Each hangs from a folded
	// lower edge and is made of vertical rays that shimmer sideways over time.
	for layer := 0; layer < 2; layer++ {
		front := layer == 1
		lt := tau * (0.8 + 0.4*float64(layer))
		offset := float64(layer) * 37
		baseY := top + band*(0.5+0.18*float64(layer))
		for x := 0; x < int(w); x++ {
			fx := float64(x) + offset
			fold := band*0.16*math.Sin(fx*0.014+lt*0.03) + band*0.2*(noise1(fx*0.01+lt*0.01, 53+uint32(layer))-0.5)
			base := baseY + fold
			height := band * (0.35 + 0.5*noise1(fx*0.02-lt*0.015, 55+uint32(layer)))
			ray := math.Pow(0.5+0.5*math.Sin(fx*0.5+3*noise1(fx*0.04+lt*0.025, 57)), 3)
			ray *= 0.55 + 0.45*math.Pow(0.5+0.5*math.Sin(fx*0.09-lt*0.22), 2) // travelling shimmer
			if !front {
				ray *= 0.55
			}
			if ray < 0.04 {
				continue
			}
			for y := int(base); y > int(base-height) && y > int(top); y-- {
				f := (base - float64(y)) / height
				dens := intensity * ray * math.Pow(1-f, 1.2)
				ink := inkMid
				switch {
				case !front:
					c.use(matAuroraViolet)
					ink = inkFar
				case f < 0.1:
					ink = inkNear
					if flare > 0.3 {
						c.use(matAuroraPink)
					} else {
						c.use(matAuroraGreen)
					}
					dens = math.Min(1, dens*1.6)
				case f < 0.45:
					c.use(matAuroraGreen)
				case f < 0.75:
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

func drawFirefliesField(c *dotCanvas, an spaceAnchor, st ambientState) {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	tau := st.drift*3 + st.pos*0.9
	e := st.energy()
	sync := 0.0
	if st.event > 0 {
		sync = math.Sin(st.eventPhase() * math.Pi)
	}
	n := int(math.Min(200, math.Max(36, w*(bottom-top)/480)))
	for i := 0; i < n; i++ {
		rate := 0.6 + 0.8*hash01(i, 961)
		wander := 22 + 30*e
		x := hash01(i, 962)*w + wander*(noise1(tau*0.012*rate+float64(i)*7.3, 963)-0.5)*2
		y := top + hash01(i, 964)*(bottom-top) + wander*0.5*(noise1(tau*0.012*rate+float64(i)*3.1, 965)-0.5)*2
		if y < top || y >= bottom {
			continue
		}
		glow := math.Pow(math.Max(0, math.Sin(tau*0.05*rate+hash01(i, 966)*2*math.Pi)), 3)
		glow = math.Max(glow, sync)
		gx, gy := roundInt(x), roundInt(y)
		if glow < 0.15 {
			c.use(matFireflyHalo)
			c.set(gx, gy, inkFar)
			continue
		}
		c.use(matFireflyHalo)
		r := 1.5 + glow*2.5
		c.disc(x, y, r, inkMid, func(xx, yy int) bool {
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
	pile := func(x float64) float64 { return depth * (0.55 + 0.45*noise1(x*0.04, 71)) }
	gust := 0.0
	if st.event > 0 {
		gust = math.Sin(st.eventPhase()*math.Pi) * 1.6
	}
	n := int(math.Min(700, w*(ground-top)/110))
	span := ground - top + 8
	for i := 0; i < n; i++ {
		sp := 0.5 + 0.7*hash01(i, 971)
		y := top - 4 + wrapModF(hash01(i, 972)*span+fall*sp, span)
		x := wrapModF(hash01(i, 973)*w+windX*sp+math.Sin(fall*0.06*sp+hash01(i, 974)*6.28)*3, w)
		if gust > 0 {
			dx, dy := x-an.cx, (y-an.cy)*2
			d := math.Hypot(dx, dy)
			if d < an.r {
				a := gust * (1 - d/an.r)
				ca, sa := math.Cos(a), math.Sin(a)
				x, y = an.cx+dx*ca-dy*sa, an.cy+(dx*sa+dy*ca)/2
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
// /pixel radar — a sweep circling the open space; every session is a blip.

type radarBlip struct {
	id, name string
	state    int // 0 idle, 1 running, 2 needs you, 3 error
}

type radarLabel struct {
	col, row int
	text     string
	alert    bool
}

func drawRadarField(c *dotCanvas, an spaceAnchor, st ambientState, blips []radarBlip) []radarLabel {
	cx, cy := an.cx, an.cy
	R := math.Max(10, math.Min(an.r*0.85, (an.bottom-an.top)/2-3))
	sweep := st.drift*0.6 + st.pos*0.08
	// Rings and crosshair.
	c.use(matRadarRing)
	for _, rr := range []float64{R / 3, 2 * R / 3, R} {
		for a := 0.0; a < 2*math.Pi; a += 2.4 / rr {
			c.set(roundInt(cx+math.Cos(a)*rr), roundInt(cy+math.Sin(a)*rr), inkFar)
		}
	}
	for d := -R; d <= R; d += 3 {
		c.set(roundInt(cx+d), roundInt(cy), inkFar)
		c.set(roundInt(cx), roundInt(cy+d), inkFar)
	}
	// Afterglow wedge trailing the sweep, then the beam itself.
	c.use(matRadarDim)
	for a := sweep - 1.2; a < sweep; a += 0.025 {
		f := 1 - (sweep-a)/1.2
		for d := 2.0; d < R; d += 2 {
			x, y := roundInt(cx+math.Cos(a)*d), roundInt(cy+math.Sin(a)*d)
			if dither(x, y, 0.32*f*f) {
				c.set(x, y, inkMid)
			}
		}
	}
	c.use(matRadar)
	c.lineF(cx, cy, cx+math.Cos(sweep)*R, cy+math.Sin(sweep)*R, inkLight)
	// Blips: one per session, lit as the sweep passes; ones that need you always flash.
	var labels []radarLabel
	for _, b := range blips {
		theta := hash01(int(hashString(b.id)), 981) * 2 * math.Pi
		r := R * (0.22 + 0.7*hash01(int(hashString(b.id)), 982))
		x, y := cx+math.Cos(theta)*r, cy+math.Sin(theta)*r
		ago := wrapModF(sweep-theta, 2*math.Pi)
		glow := math.Exp(-ago * 1.3)
		alert := b.state == 2 || b.state == 3
		size := 1.0
		if b.state == 1 {
			size += 0.8 * (0.5 + 0.5*math.Sin(sweep*6+theta)) // running sessions pulse
		}
		switch {
		case alert:
			c.use(matRadarAlert)
			c.disc(x, y, size+0.5, inkLight, nil)
		case glow > 0.15:
			c.use(matRadar)
			c.disc(x, y, size*(0.7+0.6*glow), inkLight, nil)
		default:
			c.use(matRadarDim)
			c.set(roundInt(x), roundInt(y), inkMid)
		}
		if alert || glow > 0.25 {
			labels = append(labels, radarLabel{col: roundInt(x+5) / 2, row: roundInt(y) / 4, text: radarName(b.name), alert: alert})
		}
	}
	// Enter: a ping ring racing outward.
	if st.event > 0 {
		r := 3 + st.eventPhase()*R*1.3
		c.use(matRadar)
		for a := 0.0; a < 2*math.Pi; a += 1.6 / r {
			c.set(roundInt(cx+math.Cos(a)*r), roundInt(cy+math.Sin(a)*r), inkNear)
		}
	}
	return labels
}

func hashString(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h & 0x7FFFFFFF
}

// radarName keeps labels short and single-width.
func radarName(name string) string {
	var out []rune
	for _, r := range name {
		if len(out) >= 14 {
			break
		}
		if r < 0x20 || r > 0x7E {
			r = '·'
		}
		out = append(out, r)
	}
	return string(out)
}

// ---------------------------------------------------------------------------------------
// /pixel galaxy — a spiral galaxy turning; typing spins it, Enter lights a supernova.

func drawGalaxyField(c *dotCanvas, an spaceAnchor, st ambientState) {
	cx, cy := an.cx, an.cy
	R := an.r * 0.95
	tilt := 0.42
	rot := st.drift*0.02 + st.pos*0.012
	smear := math.Min(0.05, st.vel*0.02)
	drawBackdropStars(c, 991, 0.0012)
	n := int(math.Min(1400, math.Max(300, R*11)))
	for i := 0; i < n; i++ {
		u := hash01(i, 992)
		r := R * (0.05 + 0.95*math.Pow(u, 0.85))
		onArm := hash01(i, 993) < 0.72
		var theta float64
		if onArm {
			arm := float64(i%2) * math.Pi
			theta = arm + 2.4*math.Log(r/(R*0.05)) + (hash01(i, 994)-0.5)*0.55
		} else {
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
		case hash01(i, 996) < 0.05:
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
	// Enter: a supernova somewhere in the arms.
	if st.event > 0 {
		seed := int(st.eventPos)
		r := R * (0.35 + 0.4*hash01(seed, 998))
		th := hash01(seed, 999)*2*math.Pi + rot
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

// ---------------------------------------------------------------------------------------
// /pixel life — Conway's Game of Life living in the blank space. Every keystroke seeds a few
// cells and pushes the generations forward; when you stop it keeps evolving, slowly.

const (
	lifeCell    = 2   // dots per cell side
	lifeGenDots = 3.0 // dots of typing per generation
	lifeIdleGen = 0.6 // generations per dot of idle drift
)

type lifeState struct {
	w, h      int
	cells     []uint8 // age of each live cell (0 = dead), capped at 255
	gen       int
	seeded    int     // keystrokes already turned into seeds
	lastEvent float64 // eventPos of the last Enter already handled
}

func (l *lifeState) idx(x, y int) int { return wrapMod(y, l.h)*l.w + wrapMod(x, l.w) }

func (l *lifeState) alive() int {
	n := 0
	for _, a := range l.cells {
		if a > 0 {
			n++
		}
	}
	return n
}

func (l *lifeState) soup(x0, y0, w, h int, density float64, salt int) {
	for y := y0; y < y0+h; y++ {
		for x := x0; x < x0+w; x++ {
			if hash01(x*7919+y*104729+salt, 1001) < density {
				l.cells[l.idx(x, y)] = 1
			}
		}
	}
}

func (l *lifeState) stamp(x0, y0 int, rows []string) {
	for dy, row := range rows {
		for dx, ch := range row {
			if ch == '#' {
				l.cells[l.idx(x0+dx, y0+dy)] = 1
			}
		}
	}
}

var lifeGliders = [][]string{
	{".#.", "..#", "###"},
	{"#..", "#.#", "##."},
	{"###", "#..", ".#."},
	{".##", "#.#", "..#"},
}

func (l *lifeState) step() {
	next := make([]uint8, len(l.cells))
	for y := 0; y < l.h; y++ {
		for x := 0; x < l.w; x++ {
			n := 0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if (dx != 0 || dy != 0) && l.cells[l.idx(x+dx, y+dy)] > 0 {
						n++
					}
				}
			}
			i := y*l.w + x
			switch a := l.cells[i]; {
			case a > 0 && (n == 2 || n == 3):
				if a < 255 {
					a++
				}
				next[i] = a
			case a == 0 && n == 3:
				next[i] = 1
			}
		}
	}
	l.cells = next
	l.gen++
}

// advanceLife brings the automaton up to date for this frame (bounded work per frame).
func (m *Model) advanceLife(cols, rows int, st ambientState) *lifeState {
	w, h := cols*2/lifeCell, rows*4/lifeCell
	l := m.life
	if l == nil || l.w != w || l.h != h {
		l = &lifeState{w: w, h: h, cells: make([]uint8, w*h)}
		l.soup(0, 0, w, h, 0.16, 7)
		l.gen = int(st.pos/lifeGenDots + st.drift*lifeIdleGen)
		l.seeded = m.pixelKeystrokes
		m.life = l
	}
	// Each keystroke drops a small soup patch somewhere.
	for ; l.seeded < m.pixelKeystrokes; l.seeded++ {
		k := l.seeded
		x, y := int(hash01(k, 1002)*float64(w)), int(hash01(k, 1003)*float64(h))
		l.soup(x, y, 5, 4, 0.45, k)
	}
	// Enter: a ring of gliders flying out from the centre.
	if st.event > 0 && l.lastEvent != st.eventPos {
		l.lastEvent = st.eventPos
		for i := 0; i < 8; i++ {
			a := float64(i) / 8 * 2 * math.Pi
			l.stamp(w/2+int(math.Cos(a)*10), h/2+int(math.Sin(a)*6), lifeGliders[i%4])
		}
	}
	target := int(st.pos/lifeGenDots + st.drift*lifeIdleGen)
	for steps := 0; l.gen < target && steps < 6; steps++ {
		l.step()
	}
	if l.gen < target-6 {
		l.gen = target - 6 // don't fall hopelessly behind after a burst
	}
	// Keep it alive: reseed when the population dwindles.
	if l.alive() < w*h/90 {
		l.soup(int(hash01(l.gen, 1004)*float64(w)), int(hash01(l.gen, 1005)*float64(h)), w/4, h/3, 0.3, l.gen)
	}
	return l
}

func drawLifeField(c *dotCanvas, l *lifeState) {
	for y := 0; y < l.h; y++ {
		for x := 0; x < l.w; x++ {
			a := l.cells[y*l.w+x]
			if a == 0 {
				continue
			}
			ink, mat := inkMid, matLifeOld
			switch {
			case a <= 2:
				ink, mat = inkLight, matLifeBorn
			case a <= 12:
				ink, mat = inkNear, matLifeYoung
			}
			c.use(mat)
			for dy := 0; dy < lifeCell; dy++ {
				for dx := 0; dx < lifeCell; dx++ {
					if dx == lifeCell-1 && dy == lifeCell-1 && a > 12 {
						continue // older cells read a little softer
					}
					c.set(x*lifeCell+dx, y*lifeCell+dy, ink)
				}
			}
		}
	}
}
