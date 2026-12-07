package tui

import "math"

// pixelBiome is the terrain a stretch of world belongs to; each has its own hero.
type pixelBiome int

const (
	biomeMeadow pixelBiome = iota // the runner
	biomeSea                      // harbor light (sailboat)
	biomeSky                      // night mail (biplane)
	biomeRail                     // mountain express (steam loco)
	biomeWorks                    // keystroke works (factory, fixed camera)
)

const (
	journeyLegLen   = 640.0 // dots of travel per journey leg
	journeyRamp     = 110.0 // takeoff / landing stretch at either end of the sky leg
	pixelEventTicks = 18    // micro-event length (ticks) after Enter
)

var journeyLegs = [...]pixelBiome{biomeMeadow, biomeSea, biomeSky, biomeRail}

func sceneBiome(s pixelSceneKind) pixelBiome {
	switch s {
	case pixelSceneBoat:
		return biomeSea
	case pixelScenePlane:
		return biomeSky
	case pixelSceneTrain:
		return biomeRail
	case pixelSceneFactory:
		return biomeWorks
	default:
		return biomeMeadow
	}
}

func biomeLabel(b pixelBiome) string {
	switch b {
	case biomeSea:
		return "sea"
	case biomeSky:
		return "sky"
	case biomeRail:
		return "rails"
	case biomeWorks:
		return "works"
	default:
		return "meadow"
	}
}

// pixelWorld is one frame of a scene. Every moving thing is a pure function of distance
// travelled (pos) and speed (vel) — never of wall-clock ticks — so the world freezes the
// instant the throttle reaches zero.
type pixelWorld struct {
	c        *dotCanvas
	w, h, gy int
	journey  bool
	fixed    pixelBiome
	pos, vel float64
	event    int     // micro-event ticks remaining (0 = none)
	eventAge int     // ticks since the micro-event fired
	eventWX  float64 // hero world x when it fired
	working  bool    // agent turn / subagents / background work running → lamps lit
	hour     float64 // local time of day (sky)
	camX     float64 // world x at screen x = 0 (ground layer)
	heroWX   float64 // hero anchor (left edge) in world space
	heroX    int     // hero anchor on screen
	biome    pixelBiome
}

func newPixelWorld(w, h int, scene pixelSceneKind, pos, vel float64, event int, eventPos float64, working bool, hour float64) *pixelWorld {
	p := &pixelWorld{
		c: newDotCanvas(w, h), w: w, h: h, gy: h - 4,
		journey: scene == pixelSceneJourney, fixed: sceneBiome(scene),
		pos: pos, vel: vel, event: event, working: working, hour: hour,
	}
	if event > 0 {
		p.eventAge = pixelEventTicks - event
	}
	const start = 3.0
	p.heroWX = pos + start
	p.eventWX = eventPos + start
	// Lead room: the hero rolls in from the left edge, then holds a third of the way in
	// with open space ahead while the world scrolls past. Speed nudges it forward a touch
	// (and it eases back as you coast), like a camera catching up.
	lead := float64(w) * 0.22
	base := math.Min(p.heroWX, lead)
	p.camX = p.heroWX - base
	p.heroX = roundInt(base + math.Min(4, p.vel*1.6))
	p.biome = p.biomeAt(p.heroWX + 8)
	return p
}

func (p *pixelWorld) biomeAt(wx float64) pixelBiome {
	if !p.journey {
		return p.fixed
	}
	leg := int(math.Floor(wx / journeyLegLen))
	return journeyLegs[wrapMod(leg, len(journeyLegs))]
}

// terrainAt is the ground under world x; the sky leg keeps water under its takeoff run
// and rails under its landing approach so the journey never jump-cuts.
func (p *pixelWorld) terrainAt(wx float64) pixelBiome {
	b := p.biomeAt(wx)
	if b == biomeSky && p.journey {
		t := wrapModF(wx, journeyLegLen)
		if t < journeyRamp {
			return biomeSea
		}
		if t > journeyLegLen-journeyRamp {
			return biomeRail
		}
	}
	return b
}

// skyAltitude is 0 on the water / runway and 1 at cruise.
func (p *pixelWorld) skyAltitude(wx float64) float64 {
	if !p.journey {
		return 1
	}
	t := wrapModF(wx, journeyLegLen)
	return smoothstep(20, journeyRamp, t) * (1 - smoothstep(journeyLegLen-journeyRamp, journeyLegLen-20, t))
}

func (p *pixelWorld) colWX(sx int) float64 { return p.camX + float64(sx) }

func (p *pixelWorld) draw() *dotCanvas {
	p.drawSky()
	if p.fixed == biomeWorks && !p.journey {
		p.drawWorks()
		return p.c
	}
	p.drawFar()
	p.drawMid()
	p.drawNear()
	p.drawGround()
	p.drawLandmarks()
	switch p.biome {
	case biomeSea:
		p.drawBoat()
	case biomeSky:
		p.drawPlane()
	case biomeRail:
		p.drawTrain()
	default:
		p.drawRunner()
	}
	p.drawForeground()
	return p.c
}

// ---------------------------------------------------------------------------------------
// Sky: the sun and moon follow your real clock.

func (p *pixelWorld) night() bool { return p.hour < 5.5 || p.hour >= 19.5 }

func (p *pixelWorld) sunX() float64 { return float64(p.w) * 0.80 }

// lowSun reports a dawn/dusk sun sitting on the horizon (big, striped, reflected in water).
func (p *pixelWorld) lowSun() bool {
	return (p.hour >= 5.5 && p.hour < 7.5) || (p.hour >= 17 && p.hour < 19.5)
}

func (p *pixelWorld) drawSky() {
	c, gy := p.c, float64(p.gy)
	sx := p.sunX()
	switch {
	case p.night():
		// Thin crescent and a scatter of stars.
		mx, my, r := sx, 5.0, 3.6
		c.use(matMoon)
		c.disc(mx, my, r, inkNear, func(x, y int) bool {
			dx, dy := float64(x)-(mx+1.9), float64(y)-(my-0.5)
			return dx*dx+dy*dy > r*r
		})
		c.use(matStar)
		for i := 0; i < 9; i++ {
			x := int(hash01(i, 101) * float64(p.w))
			y := 1 + int(hash01(i, 202)*(gy-11))
			if math.Abs(float64(x)-mx) < 6 && float64(y) < my+5 {
				continue
			}
			ink := inkFar
			if hash01(i, 303) > 0.7 {
				ink = inkMid
			}
			c.set(x, y, ink)
		}
	case p.lowSun():
		// Big retro sunset: a disc sliced into thinning stripes toward the horizon.
		r := 6.5
		cy := gy - 2.5
		if p.hour < 12 {
			cy += 1.5 * (1 - (p.hour-5.5)/2) // rising
		} else {
			cy += 1.5 * (p.hour - 17) / 2.5 // setting
		}
		c.disc(sx, cy, r, inkMid, func(x, y int) bool {
			if float64(y) >= gy {
				return false
			}
			fromTop := float64(y) - (cy - r)
			// Gold at the crown, orange through the middle, coral at the horizon.
			switch {
			case fromTop < r*0.45:
				c.use(matSunHigh)
			case fromTop < r*0.85:
				c.use(matSunMid)
			default:
				c.use(matSunLow)
			}
			switch {
			case fromTop < r*0.55:
				return true
			case fromTop < r*0.95:
				return wrapMod(y, 3) != 0
			default:
				return wrapMod(y, 2) == 0
			}
		})
	default:
		// Day: a small quiet ring high in the sky.
		elev := clampF(math.Sin(math.Pi*(p.hour-6)/12), 0, 1)
		cy := gy - 6 - elev*(gy-10)
		c.use(matSunHigh)
		c.ring(roundInt(sx), roundInt(cy), 2, inkMid)
	}
}

// ---------------------------------------------------------------------------------------
// Far layer: hazy ridges, islands, mountains — stippled, slow parallax.

func (p *pixelWorld) drawFar() {
	c := p.c
	off := p.camX * 0.16
	prev := -1
	for sx := 0; sx < p.w; sx++ {
		lwx := off + float64(sx)
		var ridge, fill float64
		switch p.biomeAt(p.colWX(sx)) {
		case biomeMeadow:
			c.use(matHill)
			ridge = float64(p.gy) - 3 - 7*noise1(lwx/20, 3)
			fill = 0.20
		case biomeRail:
			c.use(matMountain)
			n := noise1(lwx/13, 7)
			n2 := noise1(lwx/5, 8)
			ridge = float64(p.gy) - 3 - 12*n*n - 1.5*n2*n
			fill = 0.12
		case biomeSea:
			c.use(matIsland)
			n := noise1(lwx/16, 9)
			if n < 0.62 {
				prev = -1
				continue
			}
			ridge = float64(p.gy) - 1 - (n-0.62)*16
			fill = 0.25
		default:
			prev = -1
			continue
		}
		ry := roundInt(ridge)
		c.set(sx, ry, inkFar)
		if prev >= 0 && absInt(prev-ry) > 1 {
			lo, hi := min(prev, ry), max(prev, ry)
			for y := lo + 1; y < hi; y++ {
				c.set(sx, y, inkFar)
			}
		}
		prev = ry
		// A short hazy falloff under the ridge line, then open air down to the ground.
		for y := ry + 1; y < p.gy && y <= ry+4; y++ {
			if dither(int(lwx), y, fill*(1-float64(y-ry)/5)) {
				c.set(sx, y, inkFar)
			}
		}
	}
	// Distant lighthouses on the sea headlands (lamp lit at night / while working).
	p.eachSlot(0.12, 230, 20, func(k int, x float64) {
		if p.biomeAt(p.colWX(roundInt(x))) != biomeSea || hash01(k, 41) < 0.35 {
			return
		}
		bx := roundInt(x)
		base := p.gy - 1
		c.use(matIsland)
		for y := 0; y < 8; y++ {
			half := 1
			if y < 3 {
				half = 0
			}
			c.set(bx-half, base-y, inkMid)
			c.set(bx+half, base-y, inkMid)
		}
		c.set(bx, base-8, inkMid)
		lamp := inkMid
		if p.night() || p.working {
			lamp = inkLight
		}
		if p.night() {
			c.use(matBeam)
			c.lineStep(bx+2, base-8, bx+9, base-10, inkFar, 2)
			c.lineStep(bx-2, base-8, bx-9, base-10, inkFar, 2)
		}
		c.use(matLamp)
		c.set(bx, base-9, lamp)
	})
}

// eachSlot walks procedural objects spaced `slot` dots apart in a parallax layer, calling
// fn with the slot index and its screen x (with deterministic jitter).
func (p *pixelWorld) eachSlot(parallax, slot float64, margin int, fn func(k int, sx float64)) {
	off := p.camX * parallax
	first := int(math.Floor((off - float64(margin)) / slot))
	last := int(math.Ceil((off + float64(p.w+margin)) / slot))
	for k := first; k <= last; k++ {
		wx := float64(k)*slot + hash01(k, 7)*slot*0.4
		fn(k, wx-off)
	}
}

// cloud draws a flat-bottomed cumulus outline (union of three discs).
func (p *pixelWorld) cloud(cx, cy, s float64, ink uint8) {
	discs := [3][3]float64{{cx, cy, 2.4 * s}, {cx + 3.2*s, cy - 1.4*s, 3.1 * s}, {cx + 6.4*s, cy, 2.2 * s}}
	inside := func(x, y int) bool {
		if float64(y) > cy+1 {
			return false
		}
		for _, d := range discs {
			dx, dy := float64(x)-d[0], float64(y)-d[1]
			if dx*dx+dy*dy <= d[2]*d[2] {
				return true
			}
		}
		return false
	}
	for y := int(cy - 5*s - 1); y <= int(cy+2); y++ {
		for x := int(cx - 3*s - 1); x <= int(cx+9*s+1); x++ {
			if inside(x, y) && (!inside(x-1, y) || !inside(x+1, y) || !inside(x, y-1) || !inside(x, y+1)) {
				p.c.set(x, y, ink)
			}
		}
	}
}

// ---------------------------------------------------------------------------------------
// Mid layer: clouds, trees, gulls, pines.

func (p *pixelWorld) drawMid() {
	c := p.c
	// High clouds over the meadow and the sky leg.
	p.eachSlot(0.10, 64, 30, func(k int, x float64) {
		b := p.biomeAt(p.colWX(roundInt(x)))
		if (b != biomeMeadow && b != biomeSky) || hash01(k, 11) < 0.3 {
			return
		}
		c.use(matCloud)
		p.cloud(x, 3+hash01(k, 12)*4, 0.8+hash01(k, 13)*0.4, inkFar)
	})
	// Lower, nearer clouds the plane flies over.
	p.eachSlot(0.55, 58, 30, func(k int, x float64) {
		if p.biomeAt(p.colWX(roundInt(x))) != biomeSky || hash01(k, 14) < 0.35 {
			return
		}
		c.use(matCloud)
		p.cloud(x, float64(p.gy)-1-hash01(k, 15)*3, 0.9+hash01(k, 16)*0.5, inkMid)
	})
	// Meadow bushes.
	p.eachSlot(0.5, 26, 10, func(k int, x float64) {
		if p.biomeAt(p.colWX(roundInt(x))) != biomeMeadow || hash01(k, 21) < 0.45 {
			return
		}
		r := 2.0 + hash01(k, 22)*1.5
		cx, cy := x, float64(p.gy)
		c.use(matBush)
		for y := int(cy - r); y < p.gy; y++ {
			for xx := int(cx - r - 1); xx <= int(cx+r+1); xx++ {
				dx, dy := float64(xx)-cx, float64(y)-cy
				d := dx*dx + dy*dy
				if d <= r*r && d > (r-1.1)*(r-1.1) {
					c.set(xx, y, inkMid)
				}
			}
		}
	})
	// Gulls over the water (wings beat with distance, so they hang still at rest).
	p.eachSlot(0.32, 47, 6, func(k int, x float64) {
		if p.biomeAt(p.colWX(roundInt(x))) != biomeSea || hash01(k, 51) < 0.45 {
			return
		}
		gx, gyy := roundInt(x), 2+int(hash01(k, 52)*6)
		up := wrapMod(int(p.pos/5)+k, 2) == 0
		c.use(matGull)
		c.set(gx, gyy, inkMid)
		c.set(gx+4, gyy, inkMid)
		if up {
			c.set(gx+1, gyy+1, inkMid)
			c.set(gx+3, gyy+1, inkMid)
		} else {
			c.set(gx+1, gyy, inkMid)
			c.set(gx+3, gyy, inkMid)
		}
		c.set(gx+2, gyy+1, inkMid)
	})
	// Pines along the line.
	p.eachSlot(0.45, 17, 8, func(k int, x float64) {
		if p.biomeAt(p.colWX(roundInt(x))) != biomeRail || hash01(k, 61) < 0.6 {
			return
		}
		tx := roundInt(x)
		hgt := 6 + int(hash01(k, 62)*5)
		top := p.gy - 1 - hgt
		c.use(matTree)
		c.line(tx, top, tx-3, p.gy-2, inkMid)
		c.line(tx, top, tx+3, p.gy-2, inkMid)
		c.use(matWood)
		c.line(tx, p.gy-1, tx, p.gy-2, inkMid)
	})
}

// ---------------------------------------------------------------------------------------
// Near layer: telegraph wires, mile posts, the runner's obstacles and sparks.

func (p *pixelWorld) drawNear() {
	c := p.c
	// Telegraph poles with sagging wires beside the rails.
	const poleSlot = 38.0
	off := p.camX * 0.8
	first := int(math.Floor((off-poleSlot)/poleSlot)) - 1
	for k := first; float64(k)*poleSlot-off < float64(p.w)+poleSlot; k++ {
		x0 := float64(k)*poleSlot - off
		x1 := x0 + poleSlot
		if p.biomeAt(p.colWX(roundInt(x0))) == biomeRail {
			px, top := roundInt(x0), p.gy-13
			c.use(matWood)
			c.line(px, p.gy-1, px, top, inkMid)
			c.line(px-2, top+1, px+2, top+1, inkMid)
			c.use(matWire)
			if p.biomeAt(p.colWX(roundInt(x1))) == biomeRail {
				for x := px + 1; x < roundInt(x1); x++ {
					t := (float64(x) - x0) / poleSlot
					c.set(x, top+1+roundInt(3*4*t*(1-t)), inkFar)
				}
			}
		}
	}
	// Meadow obstacles the runner hops, each crowned with a spark to collect.
	p.eachObstacle(func(k int, ox float64, kind int) {
		x := roundInt(ox - p.camX)
		switch kind {
		case 0: // rock
			c.use(matRock)
			c.disc(float64(x), float64(p.gy), 2.6, inkNear, func(xx, yy int) bool { return yy < p.gy })
		case 1: // fence
			c.use(matWood)
			c.line(x-2, p.gy-1, x-2, p.gy-4, inkNear)
			c.line(x+2, p.gy-1, x+2, p.gy-4, inkNear)
			c.line(x-3, p.gy-3, x+3, p.gy-3, inkNear)
		default: // stump
			c.use(matWood)
			c.rect(x-1, p.gy-3, x+1, p.gy-1, inkNear)
		}
		sparkWX := ox
		hero := p.heroWX + 4
		c.use(matSpark)
		switch {
		case hero < sparkWX-1:
			sy := p.gy - 13
			c.set(x, sy-1, inkLight)
			c.set(x-1, sy, inkLight)
			c.set(x+1, sy, inkLight)
			c.set(x, sy+1, inkLight)
		case hero-sparkWX < 7:
			// Collected: a tiny burst that expands with distance.
			d := hero - sparkWX + 1
			sy := float64(p.gy - 13)
			for i := 0; i < 4; i++ {
				a := float64(i)*math.Pi/2 + math.Pi/4
				c.set(roundInt(float64(x)+math.Cos(a)*d), roundInt(sy+math.Sin(a)*d*0.8), inkLight)
			}
		}
	})
}

// eachObstacle visits meadow obstacles near the viewport (world x + kind).
func (p *pixelWorld) eachObstacle(fn func(k int, ox float64, kind int)) {
	const slot = 54.0
	first := int(math.Floor((p.camX - 20) / slot))
	last := int(math.Ceil((p.camX + float64(p.w) + 20) / slot))
	for k := first; k <= last; k++ {
		ox := float64(k)*slot + 30 + hash01(k, 71)*18
		if ox < 40 || hash01(k, 72) < 0.2 || p.biomeAt(ox) != biomeMeadow {
			continue
		}
		fn(k, ox, int(hash01(k, 73)*3))
	}
}

// ---------------------------------------------------------------------------------------
// Ground: per-column terrain texture that scrolls 1:1 with the world.

func (p *pixelWorld) drawGround() {
	c := p.c
	lowSun := p.lowSun()
	sunX := p.sunX()
	for sx := 0; sx < p.w; sx++ {
		wx := p.colWX(sx)
		iwx := int(math.Floor(wx))
		switch p.terrainAt(wx) {
		case biomeMeadow:
			c.use(matGrass)
			c.set(sx, p.gy, inkNear)
			if hash01(iwx, 81) < 0.07 {
				c.set(sx, p.gy-1, inkNear)
			}
			c.use(matSoil)
			for y := p.gy + 1; y < p.h; y++ {
				if dither(iwx, y, 0.07) {
					c.set(sx, y, inkFar)
				}
			}
		case biomeSea:
			wave := math.Sin(wx*0.55) + 0.6*math.Sin(wx*0.21+2)
			c.use(matWater)
			if wave > 0.15 {
				c.set(sx, p.gy, inkNear)
			} else if wave > -0.4 {
				c.set(sx, p.gy+1, inkFar)
			}
			c.use(matWaterDeep)
			for y := p.gy + 1; y < p.h; y++ {
				depth := float64(y - p.gy)
				gwx := p.camX*(1+0.3*depth) + float64(sx)
				g := int(math.Floor(gwx))
				if hash01(g/4+y*977, 83) < 0.16 && wrapMod(g, 4) < 2 {
					c.set(sx, y, inkFar)
				}
			}
			if lowSun && math.Abs(float64(sx)-sunX) < 5 {
				c.use(matGlint)
				for y := p.gy + 1; y < p.h; y++ {
					w := 5 - float64(y-p.gy)
					if math.Abs(float64(sx)-sunX) < w && wrapMod(y, 2) == 1 {
						c.set(sx, y, inkMid)
					}
				}
			}
		case biomeRail:
			c.use(matRail)
			c.set(sx, p.gy, inkNear)
			c.use(matSleeper)
			if wrapMod(iwx, 5) == 0 {
				c.set(sx, p.gy+1, inkMid)
			}
			c.use(matBallast)
			for y := p.gy + 2; y < p.h; y++ {
				if dither(iwx, y, 0.08) {
					c.set(sx, y, inkFar)
				}
			}
		case biomeSky:
			// Patchwork fields far below.
			lwx := p.camX*0.3 + float64(sx)
			c.use(matFields)
			ly := p.h - 2 - roundInt(noise1(lwx/18, 91)*2)
			if wrapMod(int(lwx), 2) == 0 {
				c.set(sx, ly, inkFar)
			}
		}
	}
}

// drawLandmarks marks journey leg boundaries: a signpost, a pier, a station, a crossing.
func (p *pixelWorld) drawLandmarks() {
	if !p.journey {
		return
	}
	c := p.c
	first := int(math.Floor((p.camX - 30) / journeyLegLen))
	last := int(math.Ceil((p.camX + float64(p.w) + 30) / journeyLegLen))
	for n := first; n <= last; n++ {
		bx := roundInt(float64(n)*journeyLegLen - p.camX)
		switch p.biomeAt(float64(n)*journeyLegLen + 1) {
		case biomeSea: // pier
			c.use(matWood)
			c.line(bx-4, p.gy-2, bx+14, p.gy-2, inkNear)
			for x := bx; x <= bx+14; x += 5 {
				c.line(x, p.gy-1, x, p.gy+2, inkMid)
			}
		case biomeRail: // station: platform, canopy, lamp
			c.use(matStone)
			c.line(bx-14, p.gy-2, bx+4, p.gy-2, inkNear)
			c.use(matBrick)
			c.line(bx-12, p.gy-10, bx-2, p.gy-10, inkNear)
			c.line(bx-12, p.gy-10, bx-12, p.gy-3, inkMid)
			c.line(bx-2, p.gy-10, bx-2, p.gy-3, inkMid)
			c.use(matIron)
			c.line(bx+3, p.gy-3, bx+3, p.gy-9, inkNear)
			lamp := inkNear
			if p.night() || p.working {
				lamp = inkLight
			}
			c.use(matLamp)
			c.set(bx+2, p.gy-9, lamp)
		case biomeMeadow: // level crossing
			c.use(matWood)
			c.line(bx, p.gy-1, bx, p.gy-7, inkNear)
			c.use(matScarf)
			c.line(bx-2, p.gy-9, bx+2, p.gy-5, inkNear)
			c.line(bx-2, p.gy-5, bx+2, p.gy-9, inkNear)
		}
	}
	// A little shimmer as the hero changes vehicle at a boundary.
	center := p.heroWX + 8
	edge := math.Round(center/journeyLegLen) * journeyLegLen
	if d := math.Abs(center - edge); d < 7 && p.pos > 20 {
		cx, cy := float64(p.heroX+8), float64(p.gy-7)
		c.use(matSpark)
		for i := 0; i < 6; i++ {
			a := float64(i)*math.Pi/3 + d*0.3
			r := 6 + d
			c.set(roundInt(cx+math.Cos(a)*r), roundInt(cy+math.Sin(a)*r*0.6), inkLight)
		}
	}
}

// drawForeground adds a fast, sparse layer of grass right at the bottom edge for depth.
func (p *pixelWorld) drawForeground() {
	p.c.use(matGrass)
	off := p.camX * 1.5
	for sx := 0; sx < p.w; sx++ {
		b := p.terrainAt(p.colWX(sx))
		if b != biomeMeadow {
			continue
		}
		g := int(math.Floor(off + float64(sx)))
		if hash01(g/3, 97) < 0.22 && wrapMod(g, 3) == 0 {
			p.c.set(sx, p.h-1, inkMid)
			if hash01(g, 98) < 0.5 {
				p.c.set(sx+1, p.h-2, inkMid)
			}
		}
	}
}

// ---------------------------------------------------------------------------------------
// Heroes.

// The runner: an original little hooded sprinter with a trailing scarf.
var (
	runnerHead = []string{
		"...####...",
		"..######..",
		".#######..",
		"########..",
		"..####.#..",
		"...####...",
	}
	runnerIdle = []string{
		"...####...",
		"..######..",
		"..#.##.#..",
		"..#.##.#..",
		"...####...",
		"...#..#...",
		"...#..#...",
		"..##..##..",
	}
	runnerStride = []string{
		"...####...",
		"..#####.#.",
		".#.####..#",
		"#..####...",
		"...####...",
		"..##..##..",
		".##....#..",
		"##.....##.",
	}
	runnerPass = []string{
		"...####...",
		"...#####..",
		"...####.#.",
		"...####...",
		"...####...",
		"....###...",
		"....#.##..",
		"....#.....",
	}
	runnerJump = []string{
		"#..####..#",
		".#.####.#.",
		"...####...",
		"...####...",
		"...####...",
		"..##..##..",
		"..#....#..",
		"..........",
	}
)

func (p *pixelWorld) drawRunner() {
	c := p.c
	center := p.heroWX + 5
	// Hop whatever is ahead: lift follows a parabola around each obstacle.
	lift := 0.0
	p.eachObstacle(func(k int, ox float64, kind int) {
		if d := math.Abs(center - ox); d < 11 {
			lift = math.Max(lift, 7*(1-(d/11)*(d/11)))
		}
	})
	if p.event > 0 {
		t := float64(p.eventAge) / pixelEventTicks
		lift += 5 * math.Sin(t*math.Pi)
	}
	x := p.heroX
	top := p.gy - 14 - roundInt(lift)
	moving := p.vel > 0.03
	body := runnerIdle
	headDX := 0
	stride := wrapMod(int(p.heroWX/4), 2) == 0
	switch {
	case lift > 0.5:
		body, headDX = runnerJump, 1
	case moving:
		headDX = 1
		if stride {
			body = runnerStride
		} else {
			body = runnerPass
			top--
		}
	}
	c.use(matHero)
	c.sprite(x+headDX, top, runnerHead)
	c.sprite(x, top+6, body)
	c.use(matScarf)
	// Scarf streams behind with speed and ripples with stride; at rest it simply hangs.
	if moving || lift > 0.5 {
		n := 2 + roundInt(math.Min(4, p.vel*2.4))
		phase := 0.0
		if stride {
			phase = math.Pi
		}
		for i := 1; i <= n; i++ {
			c.set(x+headDX+2-i, top+6+roundInt(math.Sin(float64(i)*1.2+phase)*1.0), inkHero)
		}
	} else {
		c.set(x+2, top+7, inkHero)
		c.set(x+2, top+8, inkHero)
	}
	if p.event > 0 && p.eventAge < 12 {
		// Super-jump sparkle trail.
		c.use(matSpark)
		for i := 0; i < 3; i++ {
			c.set(x-2-i*3, top+6+i*2, inkLight)
		}
	}
}

// Harbor light: a sailboat that bobs with distance, trails a wake, and is mirrored in the
// water below as a broken, dithered reflection.
func (p *pixelWorld) drawBoat() {
	c := p.c
	x := p.heroX
	bob := roundInt(math.Sin(p.heroWX*0.12) * 0.9)
	wl := p.gy + bob // waterline
	// Hull.
	c.use(matHero)
	for row := 0; row < 3; row++ {
		y := wl - 3 + row
		x0 := x + row
		x1 := x + 17 - row*2
		if row == 0 {
			x1 = x + 18
		}
		c.line(x0, y, x1, y, inkHero)
	}
	mast := x + 8
	c.use(matWood)
	c.line(mast, wl-4, mast, wl-17, inkHero)
	c.use(matSail)
	// Mainsail: luff on the mast, boom at the foot, leech bellies out with speed.
	belly := math.Min(2.5, p.vel*1.4)
	topY, footY := float64(wl-16), float64(wl-5)
	c.line(x+2, wl-5, mast, wl-5, inkHero)
	for i := 0; i <= 22; i++ {
		t := float64(i) / 22
		lx := float64(mast) + (float64(x+2)-float64(mast))*t - belly*math.Sin(t*math.Pi)
		ly := topY + (footY-topY)*t
		c.set(roundInt(lx), roundInt(ly), inkHero)
	}
	// Jib.
	c.line(mast+1, wl-15, x+16, wl-4, inkHero)
	c.line(mast+1, wl-5, x+15, wl-5, inkHero)
	// Pennant streams with speed.
	pl := 1 + roundInt(math.Min(3, p.vel*2))
	c.use(matScarf)
	for i := 1; i <= pl; i++ {
		c.set(mast-i, wl-17+wrapMod(i+int(p.heroWX/6), 2), inkHero)
	}
	if p.working || p.night() {
		c.use(matLamp)
		c.set(mast, wl-18, inkLight)
	}
	c.use(matReflection)
	// Reflection: mirror the hero below the waterline, stippled and gently broken.
	for y := wl - 17; y < wl; y++ {
		ry := 2*wl - y
		if ry >= p.h {
			continue
		}
		wob := roundInt(math.Sin(float64(ry)*1.9+p.heroWX*0.2) * 0.7)
		for xx := x - 1; xx <= x+19; xx++ {
			if c.at(xx, y) == inkHero && (xx+ry)%2 == 0 {
				c.set(xx+wob, ry, inkMid)
			}
		}
	}
	// Wake, longer with speed.
	wake := roundInt(math.Min(14, p.vel*7))
	for i := 1; i <= wake; i++ {
		c.use(matContrail)
		if i%2 == 0 {
			c.set(x-i, wl, inkNear)
		}
		c.use(matWater)
		if i > 3 && i%3 == 0 {
			c.set(x-i, wl+1+i/6, inkFar)
		}
	}
	// Enter: a dolphin arcs out of the water ahead.
	if p.event > 0 {
		t := float64(p.eventAge) / pixelEventTicks
		dx := float64(p.heroX) + 28 + t*8
		c.use(matDolphin)
		for i := 0; i < 4; i++ {
			tt := t - float64(i)*0.05
			if tt < 0 {
				continue
			}
			yy := float64(p.gy) - math.Sin(tt*math.Pi)*7
			c.set(roundInt(dx-float64(i)), roundInt(yy), inkLight)
		}
	}
}

// Night mail: a little biplane; climbs as you type harder, takes off from the water and
// lands at the station in journey mode.
var (
	// Cream canvas wings with struts…
	planeWings = []string{
		"........############..",
		"...........#......#...",
		"...........#......#...",
		"......................",
		"......................",
		"......................",
		".......###########....",
	}
	// …on a slim fuselage in the harness colour, with a tall tail fin and a cockpit bump.
	planeBody = []string{
		"......................",
		"#.....................",
		"##....................",
		"###......###..........",
		"###################...",
		".#################....",
		"......................",
	}
	planeGear = []string{
		"..........#.....#.....",
		".........###...###....",
	}
)

func (p *pixelWorld) drawPlane() {
	c := p.c
	alt := p.skyAltitude(p.heroWX + 9)
	ground := float64(p.gy - 9) // sprite top when the wheels/floats touch down
	cruise := float64(p.gy-14) - math.Min(3, p.vel*1.4)
	topF := ground + (cruise-ground)*alt
	if p.event > 0 {
		topF -= 1.5 * math.Sin(float64(p.eventAge)/pixelEventTicks*math.Pi)
	}
	x, top := p.heroX, roundInt(topF)
	c.use(matSail)
	c.sprite(x, top, planeWings)
	c.use(matHero)
	c.sprite(x, top, planeBody)
	if alt < 0.6 {
		c.use(matIron)
		c.sprite(x, top+7, planeGear)
	}
	c.use(matIron)
	// Propeller: a blur when fast, alternating blades when slow, still at rest.
	px := x + 20
	c.set(px-1, top+4, inkHero)
	c.set(px-1, top+5, inkHero)
	switch {
	case p.vel > 0.8:
		for yy := top + 2; yy <= top+7; yy++ {
			c.set(px, yy, inkMid)
		}
	case wrapMod(int(p.heroWX/2), 2) == 0:
		c.line(px, top+2, px, top+7, inkHero)
	default:
		c.line(px, top+4, px, top+5, inkHero)
	}
	if p.working || p.night() {
		c.use(matLamp)
		c.set(x+17, top+6, inkLight)
	}
	c.use(matContrail)
	// Contrail: two thin dotted lines thinning out behind the tail.
	trail := math.Min(26, p.vel*16) * alt
	for i := 1; float64(i) <= trail; i++ {
		fade := 1 - float64(i)/(trail+1)
		if dither(int(p.heroWX)-i, top+4, 0.7*fade) {
			c.set(x-i, top+4, inkFar)
		}
		if dither(int(p.heroWX)-i+2, top+6, 0.5*fade) {
			c.set(x-i, top+6, inkFar)
		}
	}
	// Enter: a parcel floats down under a tiny parachute (it stays in world space).
	if p.event > 0 {
		age := float64(p.eventAge)
		bx := roundInt(p.eventWX + 9 - p.camX + age*0.6)
		by := roundInt(float64(top+7) + age*0.55)
		c.use(matScarf)
		c.ring(bx, by-3, 2, inkLight)
		for xx := bx - 3; xx <= bx+3; xx++ {
			c.clear(xx, by-2)
			c.clear(xx, by-1)
		}
		c.use(matSail)
		c.set(bx-1, by-1, inkLight)
		c.set(bx+1, by-1, inkLight)
		c.use(matCrate)
		c.fillRect(bx-1, by, bx+1, by+1, inkLight)
	}
}

// Mountain express: a steam engine + tender. Coupling rods turn with the drivers; smoke
// is laid down in world space so it hangs in the air behind the train and thins out as
// it coasts to a stop.
func (p *pixelWorld) drawTrain() {
	c := p.c
	x, gy := p.heroX, p.gy
	// Tender: a solid block with a heap of coal.
	c.use(matHero)
	c.fillRect(x, gy-8, x+9, gy-4, inkHero)
	c.use(matIron)
	for xx := x + 1; xx <= x+8; xx++ {
		if dither(xx, gy-9, 0.6) {
			c.set(xx, gy-9, inkHero)
		}
	}
	c.line(x+10, gy-5, x+11, gy-5, inkHero) // coupling
	c.use(matHero)
	// Cab with a window cut out (lit when the agent is working, or at night).
	cx := x + 12
	c.line(cx-1, gy-14, cx+7, gy-14, inkHero)
	c.fillRect(cx, gy-13, cx+6, gy-4, inkHero)
	win := inkNone
	if p.working || p.night() {
		win = inkLight
	}
	c.use(matLamp)
	c.fillRect(cx+2, gy-12, cx+4, gy-10, win)
	c.use(matHero)
	// Boiler, smokebox, dome, chimney.
	c.fillRect(cx+7, gy-9, cx+19, gy-4, inkHero)
	c.set(cx+19, gy-9, inkNone)
	c.line(cx+20, gy-8, cx+20, gy-5, inkHero)
	c.disc(float64(cx+11), float64(gy-10), 1.3, inkHero, nil)
	chim := cx + 16
	c.line(chim, gy-10, chim, gy-13, inkHero)
	c.line(chim-1, gy-14, chim+1, gy-14, inkHero)
	// Cowcatcher + headlamp.
	c.use(matIron)
	c.line(cx+20, gy-4, cx+23, gy-1, inkHero)
	c.line(cx+19, gy-3, cx+21, gy-1, inkHero)
	lamp := inkHero
	if p.working || p.night() || p.event > 0 {
		lamp = inkLight
	}
	c.use(matLamp)
	c.set(cx+21, gy-8, lamp)
	if p.event > 0 && p.eventAge < 12 {
		c.use(matBeam)
		c.lineStep(cx+23, gy-8, cx+40, gy-6, inkMid, 2)
		c.lineStep(cx+23, gy-8, cx+40, gy-10, inkMid, 2)
	}
	// Wheels and the coupling rod.
	c.use(matIron)
	a := p.heroWX / 2.2
	pins := make([][2]float64, 0, 3)
	for _, wx := range []int{cx + 3, cx + 9, cx + 15} {
		c.ring(wx, gy-2, 2, inkHero)
		pins = append(pins, [2]float64{float64(wx) + math.Cos(a)*1.2, float64(gy-2) + math.Sin(a)*1.2})
	}
	c.lineF(pins[0][0], pins[0][1], pins[2][0], pins[2][1], inkHero)
	for _, wx := range []int{x + 2, x + 7} {
		c.ring(wx, gy-2, 1, inkHero)
	}
	c.line(cx, gy-3, cx+19, gy-3, inkNone) // daylight between body and running gear
	// Smoke puffs laid in world space at fixed spacing behind the chimney.
	chimWX := p.camX + float64(chim)
	trail := 6 + p.vel*16
	if p.vel < 0.03 {
		trail = 4 // a lone wisp lingers at rest
	}
	const spacing = 6.0
	g0 := math.Floor(chimWX/spacing) * spacing
	c.use(matSmoke)
	for k := 0; k < 12; k++ {
		gx := g0 - float64(k)*spacing
		age := chimWX - gx
		if age > trail {
			break
		}
		sx := gx - p.camX
		sy := float64(gy-16) - math.Min(age*0.16, 5)
		r := 1.0 + age*0.08
		dens := 0.75 * (1 - age/(trail+1))
		c.disc(sx, sy, r, inkMid, func(xx, yy int) bool { return dither(int(gx)+xx, yy, dens) })
	}
	if p.event > 0 {
		// Whistle: a bright plume above the chimney.
		t := float64(p.eventAge)
		c.use(matFlash)
		c.ring(chim, roundInt(float64(gy-18)-t*0.4), 1+roundInt(t*0.2), inkLight)
	}
}

// ---------------------------------------------------------------------------------------
// Keystroke works: a fixed-camera factory powered by your typing.

func (p *pixelWorld) drawWorks() {
	c := p.c
	gy := p.gy
	// Faint city skyline far behind.
	c.use(matCity)
	for sx := 30; sx < p.w; sx++ {
		bh := 3 + int(hash01(sx/5, 121)*6)
		top := gy - bh
		prev := gy - (3 + int(hash01((sx-1)/5, 121)*6))
		c.set(sx, top, inkFar)
		if sx > 30 && prev != top {
			for y := min(prev, top); y <= max(prev, top); y++ {
				c.set(sx, y, inkFar)
			}
		}
		if wrapMod(sx, 3) == 0 && wrapMod(top+sx, 4) == 0 {
			c.set(sx, top+2, inkFar) // a lit window or two
		}
	}
	// Ground.
	c.use(matRoad)
	c.line(0, gy, p.w-1, gy, inkNear)
	c.use(matBallast)
	for x := 0; x < p.w; x++ {
		if dither(x, gy+2, 0.12) {
			c.set(x, gy+2, inkFar)
		}
	}
	// Sawtooth-roof works.
	x0, x1, roof := 1, 20, gy-8
	c.use(matBrick)
	c.line(x0, roof, x0, gy, inkNear)
	c.line(x1, roof, x1, gy-6, inkNear)
	for t := 0; t < 3; t++ {
		bx := x0 + t*6
		c.line(bx, roof, bx+5, roof-4, inkNear)
		c.line(bx+5, roof-4, bx+6, roof, inkNear)
	}
	c.line(x0, roof, x1, roof, inkNear)
	win := inkMid
	if p.working {
		win = inkLight
	}
	c.use(matLamp)
	if !p.working {
		c.use(matCity)
	}
	for t := 0; t < 3; t++ {
		c.fillRect(x0+3+t*5, gy-5, x0+4+t*5, gy-4, win)
	}
	c.use(matBrick)
	// Chimney + smoke that drifts with the work done.
	chx := 4
	c.rect(chx, gy-17, chx+2, roof-1, inkNear)
	if p.working {
		c.use(matLamp)
		c.set(chx+1, gy-18, inkLight)
	}
	c.use(matSmoke)
	smoke := smoothstep(0.02, 0.6, p.vel)
	for k := 0; k < 6; k++ {
		age := wrapModF(p.pos*0.35+float64(k)*5, 30)
		sx := float64(chx+1) + age*0.9
		sy := float64(gy-19) - age*0.12
		r := 0.8 + age*0.06
		d := smoke * 0.8 * (1 - age/30)
		c.disc(sx, sy, r, inkMid, func(xx, yy int) bool { return dither(xx+k*3, yy, d) })
	}
	// Flywheel dynamo: the rim is iron, the spokes are your keystrokes.
	fx, fy := 26, gy-6
	c.use(matIron)
	c.ring(fx, fy, 4, inkNear)
	c.use(matHero)
	ang := p.pos * 0.09
	for i := 0; i < 3; i++ {
		a := ang + float64(i)*2*math.Pi/3
		c.lineF(float64(fx), float64(fy), float64(fx)+math.Cos(a)*3, float64(fy)+math.Sin(a)*3, inkHero)
	}
	c.use(matIron)
	c.line(fx, fy+4, fx, gy, inkNear)
	// Conveyor.
	bl, br := 32, p.w-3
	beltY := gy - 5
	c.line(bl, beltY, br, beltY, inkNear)
	for x := bl; x <= br; x++ {
		if wrapMod(x+int(p.pos), 4) == 0 {
			c.set(x, beltY+2, inkMid)
		}
	}
	c.line(bl, beltY, bl, gy, inkNear)
	c.line(br, beltY, br, gy, inkNear)
	c.line(fx+3, fy-3, bl, beltY, inkMid) // drive belt
	// Press.
	pressX := bl + (br-bl)*45/100
	c.line(pressX-4, beltY-1, pressX-4, gy-15, inkNear)
	c.line(pressX+4, beltY-1, pressX+4, gy-15, inkNear)
	c.line(pressX-5, gy-15, pressX+5, gy-15, inkNear)
	// Crates ride left → right; the press stamps each as it passes beneath.
	const spacing = 12.0
	beltLen := math.Max(spacing, math.Floor(float64(br-bl-6)/spacing)*spacing)
	stroke := 0.0
	shift := p.pos * 0.9
	for k := 0; float64(k)*spacing < beltLen; k++ {
		cxF := float64(bl+1) + wrapModF(shift+float64(k)*spacing, beltLen)
		if cxF+5 > float64(br) {
			continue
		}
		cx := roundInt(cxF)
		d := math.Abs(cxF + 2.5 - float64(pressX))
		if d < 3 {
			stroke = math.Max(stroke, 1-d/3)
		}
		if cxF+2.5 > float64(pressX) {
			c.use(matHero)
			c.fillRect(cx, beltY-3, cx+4, beltY-1, inkHero) // stamped: packed solid, in your colour
		} else {
			c.use(matCrate)
			c.rect(cx, beltY-4, cx+4, beltY-1, inkHero) // raw: an empty cardboard box
		}
	}
	headY := gy - 13 + roundInt(stroke*3)
	c.use(matIron)
	c.line(pressX, gy-14, pressX, headY, inkNear)
	c.line(pressX-3, headY, pressX+3, headY, inkHero)
	if p.event > 0 {
		// Enter: the press sparks and the chimney blows a bright smoke ring.
		t := float64(p.eventAge)
		c.use(matSpark)
		for i := 0; i < 5; i++ {
			a := float64(i)*math.Pi/4 + math.Pi
			r := 2 + t*0.4
			c.set(pressX+roundInt(math.Cos(a)*r), beltY-5+roundInt(math.Sin(a)*r*0.6), inkLight)
		}
		c.use(matFlash)
		c.ring(chx+1+roundInt(t*0.5), gy-19-roundInt(t*0.15), 1+roundInt(t*0.15), inkLight)
	}
}
