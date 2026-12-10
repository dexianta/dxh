package pixel

import (
	"fmt"
	"math"
	"strconv"
)

// ---------------------------------------------------------------------------------------
// /pixel supernova: the death of a massive star, start to finish. A red supergiant like
// Betelgeuse — a swollen disk only a few giant convection cells across, darkened towards its
// limb, slowly pulsing, wrapped in the dust it sheds and a faint ring of gas it threw off long
// ago — counts down to core collapse. Neutrinos escape first (as they did from SN 1987A, hours
// before the light); then the shock breaks out of the surface in a flash that outshines
// everything, and the debris flies outward in the layers the star built, as in Cassiopeia A:
// iron deepest, then silicon and sulfur, oxygen, and the hydrogen envelope outermost, torn
// into Rayleigh–Taylor fingers behind a thin blast wave. When the blast wave reaches the ring
// it lights it up like a string of beads, as it did around SN 1987A. The shell slows and fades
// into a remnant around a lone neutron star, and in time a new supergiant takes the stage.
// Typing is time; Enter sets the star off early — or, once it has gone, sends a light echo
// rippling out through the dust between the stars.

const (
	snCycleDots   = 2400.0 // dots of travel per life
	snIdleRate    = 6.0    // time per dot of idle drift (~17 min a life at rest)
	snStart       = 0.30   // the scene opens on the supergiant, a while before the end
	snNeutrinos   = 0.445  // the core collapses: neutrinos stream out
	snBreakout    = 0.452  // the shock breaks out of the surface: the flash
	snFireball    = 0.47   // the fireball has blown out; the ejecta take over
	snRemnant     = 0.75   // the shell has slowed; the remnant fades
	snRebirth     = 0.95   // a new supergiant fades in
	snPulseDots   = 110.0  // the supergiant's pulsation period
	snDimFrom     = 0.20   // a "Great Dimming": a dust cloud passes over the star…
	snDimTo       = 0.29   // …and clears
	snStretch     = 1.15   // terminal dots are a little narrower than tall
	snFireballEnd = 1.50   // radius in stellar radii at the handoff to ejecta
)

// supernovaSky remembers time skipped by setting the star off early with Enter.
type supernovaSky struct {
	skip float64 // in lives
	seed uint32  // Motion.Seed, for variety (variety.go)
}

// time is the scene clock in lives: the integer part counts stars, the fraction is how far
// through this one's life (and death) we are.
func (s *supernovaSky) time(pos, drift float64) float64 {
	t := (pos+drift*snIdleRate)/snCycleDots + snStart
	if s != nil {
		t += s.skip
	}
	return t
}

func snPhase(t float64) (u float64, life int) {
	f := math.Floor(t)
	return t - f, int(f)
}

// detonate sets the supergiant off now: the clock jumps to its core collapse. It reports
// false once the star has already exploded (Enter is then a light echo).
func (s *supernovaSky) detonate(pos, drift float64) bool {
	u, _ := snPhase(s.time(pos, drift))
	switch {
	case u < snNeutrinos:
		s.skip += snNeutrinos - u
	case u >= snRebirth: // the next star, still settling in
		s.skip += 1 - u + snNeutrinos
	default:
		return false
	}
	return true
}

// snStar is one life's star: its mass, the tilt of the ring it shed, and the small details
// that make each life's star, dust and debris its own.
type snStar struct {
	mass       float64 // M☉
	ringTilt   float64 // the ring's minor/major axis ratio (its inclination)
	ringAngle  float64 // the ring's position angle on the sky
	cellSalt   uint32
	clumpSalt  uint32
	brightSpot float64 // where on the disk the biggest convection cell rises

	beads      int     // clumps in the ring that light up as beads
	dust       float64 // how many dust clumps it has shed (per dot of radius)…
	dustReach  float64 // …how far out they drift (in stellar radii past 1.2)…
	dustPatchy float64 // …and how patchy they are (the share of directions left bare)
	dimTurn    float64 // the Great Dimming's cloud: turned this far from the lower limb (radians)…
	dimGrain   float64 // …its lumps this fine…
	dimDrift   float64 // …drifting across the disk this way and this fast
	fingers    float64 // the share of outer clumps drawn out into fingers…
	fingerLen  float64 // …how long…
	fingerBend float64 // …and how much they curl
}

// snStarAt is life's star. The seed (0: the classic scene) varies everything but its mass,
// which the readout states: every life, and every showing, has its own star.
func snStarAt(life int, seed uint32) snStar {
	s := snStar{
		mass:       12 + 13*hash01(life, 7001),
		ringTilt:   0.3 + 0.2*hash01(life, 7002),
		ringAngle:  (hash01(life, 7003) - 0.5) * 0.7,
		cellSalt:   7100 + uint32(life&0xFFFF)*3,
		clumpSalt:  7400 + uint32(life&0xFFFF)*5,
		brightSpot: hash01(life, 7004) * 2 * math.Pi,
		beads:      28, dust: 9, dustReach: 0.9, dustPatchy: 0.45,
		dimGrain: 2.5, dimDrift: 40,
		fingers: 0.55, fingerLen: 1, fingerBend: 1,
	}
	if seed == 0 {
		return s
	}
	vary := func(salt uint32) float64 { return varyJitter(seed, salt, life) }
	s.ringTilt = 0.27 + float64(0.26*hash01(life, varyMix(seed, 7002)))
	s.ringAngle = (hash01(life, varyMix(seed, 7003)) - 0.5) * 0.9
	s.cellSalt = varyMix(seed, 7100) + uint32(life&0xFFFF)*3
	s.clumpSalt = varyMix(seed, 7400) + uint32(life&0xFFFF)*5
	s.brightSpot = hash01(life, varyMix(seed, 7004)) * 2 * math.Pi
	s.beads = 22 + varyPick(seed, 7010, life, 13) // 22–34
	s.dust *= 1 + float64(0.3*vary(7011))
	s.dustReach *= 1 + float64(0.3*vary(7012))
	s.dustPatchy += float64(0.08 * vary(7013))
	s.dimTurn = 0.8 * vary(7014)
	s.dimGrain *= 1 + float64(0.3*vary(7015))
	s.dimDrift *= 1 + float64(0.35*vary(7016))
	if varyChance(seed, 7017, life, 0.4) {
		s.dimDrift = -s.dimDrift
	}
	s.fingers *= 1 + float64(0.3*vary(7018))
	s.fingerLen *= 1 + float64(0.25*vary(7019))
	s.fingerBend *= 1 + float64(0.6*vary(7020))
	return s
}

// snGeom is the scene's framing: the star's centre and size, and the reach of its debris.
type snGeom struct {
	cx, cy float64
	r      float64 // the supergiant's radius
	reach  float64 // the blast wave's final radius
	ring   float64 // the circumstellar ring's radius
}

func supernovaFrame(c *dotCanvas, an spaceAnchor) snGeom {
	cx, cy, size := astroCentre(c, an)
	// Leave room for the irregular edge of the shock, even beside the chat.
	horizontal := min(cx, float64(c.w)-cx) / snStretch
	vertical := min(cy-an.chatTop, min(an.chatBottom, float64(c.h))-cy)
	reach := max(1, min(size*1.6, horizontal, vertical)*0.90)
	return snGeom{cx: cx, cy: cy, r: min(size*0.46, reach*0.49), reach: reach, ring: reach * 0.83}
}

// snShell is the blast wave's radius at expansion e (0 at the fireball, 1 at rebirth): fast
// at first, then slowing as it sweeps up the gas around it.
func snShell(g snGeom, e float64) float64 {
	start := g.r * snFireballEnd
	return start + (g.reach-start)*(1-math.Pow(1-clampF(e, 0, 1), 2.4))
}

func drawSupernovaField(c *dotCanvas, an spaceAnchor, st ambientState, sky *supernovaSky) {
	g := supernovaFrame(c, an)
	t := sky.time(st.pos, st.drift)
	u, life := snPhase(t)
	star := snStarAt(life, st.seed)
	dust := st.mix(7602) // the interstellar dust's layout, per showing

	drawBackdropStars(c, 1501, 0.0014)
	drawSNDust(c, dust)

	switch {
	case u < snBreakout:
		drawSNRing(c, g, star, 0.35, 0)
		shudder := smoothstep(snNeutrinos, snBreakout, u)
		drawSNGiant(c, g, star, t, u, 1, shudder)
	case u < snFireball:
		drawSNRing(c, g, star, 0.35, 0)
		drawSNFlash(c, g, star, (u-snBreakout)/(snFireball-snBreakout))
	case u < snRebirth:
		e := (u - snFireball) / (snRebirth - snFireball)
		shell := snShell(g, e)
		lit := smoothstep(g.ring*0.92, g.ring*1.07, shell) * (1 - smoothstep(0.55, 0.88, e))
		drawSNEjecta(c, g, star, e, shell, u, lit)
	default:
		next := snStarAt(life+1, st.seed)
		grow := smoothstep(snRebirth, 1, u)
		drawSNRing(c, g, next, 0.35*grow, 0)
		drawSNGiant(c, g, next, t, u, grow, 0)
	}

	// Enter after the star has gone: a light echo — the flash, long since passed, reflecting
	// off sheets of dust further and further out.
	if st.event > 0 {
		if eu, _ := snPhase(sky.time(st.eventPos, st.drift)); eu >= snBreakout && eu < snRebirth {
			ev := st.eventKey() // each echo sweeps out a little faster or slower, thicker or thinner
			drawSNEcho(c, g, st.eventPhase(), dust, 1.3*(1+float64(0.15*st.vary(7021, ev))), 1+float64(0.3*st.vary(7022, ev)))
		}
	}
}

// drawSNGiant draws the red supergiant: a disk a few huge convection cells across, darker and
// redder towards the limb, pulsing slowly, its surface boiling as time passes. vis fades it in;
// shudder (0..1) is the core collapsing underneath it.
func drawSNGiant(c *dotCanvas, g snGeom, star snStar, t, u, vis, shudder float64) {
	if vis <= 0 {
		return
	}
	dots := t * snCycleDots
	r := g.r * (1 + 0.035*math.Sin(2*math.Pi*dots/snPulseDots)) * (0.35 + 0.65*vis)
	if shudder > 0 {
		r *= 1 + 0.03*shudder*math.Sin(dots*2.7)
	}
	// The Great Dimming: a dust cloud drifting across the lower part of the disk.
	dim := smoothstep(snDimFrom, snDimFrom+0.02, u) * (1 - smoothstep(snDimTo-0.02, snDimTo, u))
	boil := dots / 180 // the cells slowly reshape
	bx, by := math.Cos(star.brightSpot)*0.45, math.Sin(star.brightSpot)*0.35
	for y := int(g.cy - r - 2); y <= int(g.cy+r+2); y++ {
		for x := int(g.cx - r*snStretch - 2); x <= int(g.cx+r*snStretch+2); x++ {
			dx, dy := (float64(x)-g.cx)/snStretch/r, (float64(y)-g.cy)/r
			rr := math.Hypot(dx, dy)
			edge := 1 + 0.035*(noise2(math.Atan2(dy, dx)*3, boil*0.5, star.cellSalt+9)-0.5)
			if rr > edge {
				continue
			}
			mu := math.Sqrt(math.Max(0, 1-rr*rr/(edge*edge)))
			cell := 0.65*noise2(dx*1.8+boil*0.13, dy*1.8-boil*0.07, star.cellSalt) +
				0.35*noise2(dx*4.5+boil*0.3, dy*4.5, star.cellSalt+1)
			cell = smoothstep(0.25, 0.75, cell) // a few big cells, with dark lanes between
			spot := math.Exp(-((dx-bx)*(dx-bx) + (dy-by)*(dy-by)) * 5)
			b := math.Pow(mu, 0.5) * (0.3 + 0.6*cell + 0.3*spot)
			if dim > 0 {
				ddx, ddy := dx, dy // the cloud comes in over the lower limb, or turned from it
				if star.dimTurn != 0 {
					sn, cn := math.Sincos(star.dimTurn)
					ddx, ddy = float64(dx*cn)-float64(dy*sn), float64(dy*cn)+float64(dx*sn)
				}
				cloud := smoothstep(0.1, 0.6, ddy+0.25*noise2(ddx*3, boil*0.2, star.cellSalt+5)) *
					smoothstep(0.35, 0.65, noise2(ddx*star.dimGrain+u*star.dimDrift, ddy*star.dimGrain, star.cellSalt+6))
				b *= 1 - 0.65*dim*cloud
			}
			if shudder > 0 {
				b *= 1 + 0.25*shudder*math.Sin(dots*3.1+rr*9)
			}
			b *= 0.4 + 0.6*vis
			if !dither(x, y, 0.3+0.75*b) {
				continue
			}
			switch {
			case b > 0.82:
				c.use(matSNGiantCore)
				c.set(x, y, inkLight)
			case b > 0.52:
				c.use(matSNGiant)
				c.set(x, y, inkNear)
			case b > 0.32:
				c.use(matSNGiantLimb)
				c.set(x, y, inkMid)
			default:
				c.use(matSNGiantLane)
				c.set(x, y, inkFar)
			}
		}
	}
	// The dust it has shed: faint clumps drifting out beyond the disk.
	c.use(matSNDust)
	n := int(g.r * star.dust * vis)
	for k := 0; k < n; k++ {
		a := hash01(k, star.clumpSalt) * 2 * math.Pi
		d := g.r * (1.2 + star.dustReach*math.Pow(hash01(k, star.clumpSalt+1), 0.7))
		if noise2(math.Cos(a)*3+7, math.Sin(a)*3, star.clumpSalt+2) < star.dustPatchy {
			continue
		}
		c.set(roundInt(g.cx+math.Cos(a)*d*snStretch), roundInt(g.cy+math.Sin(a)*d), inkFar)
	}
}

// drawSNRing draws the ring of gas the star shed long ago, tilted to the sky. lit (0..1) is
// the blast wave lighting it up: bright beads where it first hits dense clumps.
func drawSNRing(c *dotCanvas, g snGeom, star snStar, faint, lit float64) {
	if faint <= 0.01 && lit <= 0.01 {
		return
	}
	ca, sa := math.Cos(star.ringAngle), math.Sin(star.ringAngle)
	at := func(a float64) (int, int) {
		x, y := math.Cos(a)*g.ring, math.Sin(a)*g.ring*star.ringTilt
		return roundInt(g.cx + (x*ca-y*sa)*snStretch), roundInt(g.cy + x*sa + y*ca)
	}
	if faint > 0.01 {
		step := 1.3 / g.ring
		c.use(matSNRing)
		for a := 0.0; a < 2*math.Pi; a += step {
			x, y := at(a)
			if dither(x, y, faint) {
				c.set(x, y, inkFar)
			}
		}
	}
	if lit <= 0.01 {
		return
	}
	c.use(matSNHotspot)
	beads := star.beads
	for k := 0; k < beads; k++ {
		a := (float64(k) + 0.6*hash01(k, star.clumpSalt+20)) / float64(beads) * 2 * math.Pi
		on := smoothstep(hash01(k, star.clumpSalt+21)*0.6, hash01(k, star.clumpSalt+21)*0.6+0.4, lit)
		if on <= 0.05 {
			continue
		}
		x, y := at(a)
		ink := inkNear
		if on > 0.6 {
			ink = inkLight
		}
		c.set(x, y, ink)
		c.set(x+1, y, ink)
		if on > 0.5 {
			c.set(x, y-1, inkMid)
			c.set(x+1, y+1, inkMid)
		}
	}
}

// drawSNFlash draws the white-hot breakout and the cooling fireball as it opens into a shell.
func drawSNFlash(c *dotCanvas, g snGeom, star snStar, f float64) {
	peak := smoothstep(0, 0.06, f) * (1 - smoothstep(0.12, 0.7, f))
	rf := g.r * (1.05 + (snFireballEnd-1.05)*f)
	drawSNBlastFront(c, g, star, rf, 0.82*smoothstep(0.08, 0.65, f))
	hollow := smoothstep(0.32, 1, f)
	hot := 1 - smoothstep(0.16, 0.78, f)
	for y := int(g.cy - rf); y <= int(g.cy+rf); y++ {
		for x := int(g.cx - rf*snStretch); x <= int(g.cx+rf*snStretch); x++ {
			dx, dy := (float64(x)-g.cx)/snStretch/rf, (float64(y)-g.cy)/rf
			rr := math.Hypot(dx, dy)
			if rr > 1 {
				continue
			}
			gas := noise2(dx*4.4+f*1.2, dy*4.4-f*0.8, star.cellSalt)
			b := (1 - rr*rr) * (0.60 + 0.60*gas) * (1 - 0.92*hollow*(1-rr))
			if !dither(x, y, b*(0.78+0.50*hot)) {
				continue
			}
			switch {
			case b*hot > 0.48:
				c.use(matSNFlash)
				c.set(x, y, inkLight)
			case b*(0.48+0.52*hot) > 0.26:
				c.use(matSNFireball)
				c.set(x, y, inkNear)
			case gas > 0.54:
				c.use(matSNSulfur)
				c.set(x, y, inkMid)
			default:
				c.use(matSNHydrogen)
				c.set(x, y, inkMid)
			}
		}
	}
	// Tapered diffraction spikes and individual fragments streaming ahead of the fireball.
	if peak > 0.02 {
		c.use(matSNFlash)
		for k := 0; k < 4; k++ {
			dy, dx := math.Sincos(0.23 + float64(k)*math.Pi/2)
			length := peak * g.reach * (0.30 + 0.26*math.Abs(dx))
			for d := rf * 0.65; d < rf+length; d++ {
				x, y := roundInt(g.cx+dx*d*snStretch), roundInt(g.cy+dy*d)
				if dither(x, y, 1-smoothstep(rf, rf+length, d)) {
					c.set(x, y, inkNear)
				}
			}
		}
	}
	for k := 0; k < 64; k++ {
		if hash01(k, star.clumpSalt+22) > 1-0.65*f {
			continue
		}
		dy, dx := math.Sincos(2 * math.Pi * hash01(k, star.clumpSalt+23))
		d := rf * (0.9 + (0.2+0.5*hash01(k, star.clumpSalt+24))*f)
		c.use(matSNSulfur)
		c.lineF(g.cx+dx*(d-1-2*f)*snStretch, g.cy+dy*(d-1-2*f), g.cx+dx*d*snStretch, g.cy+dy*d, inkMid)
		c.use(matSNFireball)
		c.set(roundInt(g.cx+dx*d*snStretch), roundInt(g.cy+dy*d), inkNear)
	}
}

// The outer shock is sharp and blue, with wider folds of cooling gas just inside it.
func drawSNBlastFront(c *dotCanvas, g snGeom, star snStar, radius, strength float64) {
	if strength <= 0.015 {
		return
	}
	for a := 0.0; a < 2*math.Pi; a += 0.65 / radius {
		dy, dx := math.Sincos(a)
		fold := math.Sin(3*a+star.brightSpot) + 0.48*math.Sin(8*a-star.ringAngle) + 0.25*math.Sin(13*a)
		front := radius * (1 + 0.035*fold + 0.043*math.Cos(2*a-star.brightSpot))
		brightness := 0.36 + 0.64*smoothstep(-1.1, 0.9, fold)
		width := max(2, radius*(0.075+0.03*fold))
		for d := 0.0; d < width; d++ {
			r := front - d
			x, y := roundInt(g.cx+dx*r*snStretch), roundInt(g.cy+dy*r)
			if !dither(x, y, strength*brightness*(1-0.68*d/width)) {
				continue
			}
			mat, ink := matSNRing, inkFar
			switch {
			case d < 1:
				mat, ink = matSNShock, inkNear
			case d < width*0.53:
				mat, ink = matSNIron, inkMid
			case fold > 0.1:
				mat, ink = matSNHydrogen, inkMid
			}
			if c.at(x, y) <= ink {
				c.use(mat)
				c.set(x, y, ink)
			}
		}
	}
}

// The layers of the star, inside out, as the debris carries them: where in the shell each
// sits (a fraction of the blast wave's radius) and its colour.
var snLayers = [...]struct {
	from, to float64
	mat      pixelMat
}{
	{0.40, 0.60, matSNIron},     // the core's iron, deepest
	{0.58, 0.78, matSNSulfur},   // silicon and sulfur
	{0.76, 0.92, matSNOxygen},   // oxygen
	{0.90, 1.00, matSNHydrogen}, // the hydrogen envelope, outermost
}

// drawSNEjecta draws the expanding debris at expansion e with the blast wave at radius shell:
// clumps of each element in their layer, outer ones drawn out into fingers, all thinning and
// dimming as the remnant ages, around the neutron star left behind.
func drawSNEjecta(c *dotCanvas, g snGeom, star snStar, e, shell, u, lit float64) {
	fade := 1 - smoothstep(snRemnant, snRebirth-0.005, u)
	young := 1 - smoothstep(0, 0.35, e)
	drawSNBlastFront(c, g, star, shell, fade*(0.84-0.36*e))
	drawSNRing(c, g, star, 0.28*(1-smoothstep(0.3, 0.7, e)), 0)
	// The debris: clumps scattered over a sphere, each mostly one element.
	const clumps = 90
	per := int(10 + g.r*0.35)
	for k := 0; k < clumps; k++ {
		z := 2*hash01(k, star.clumpSalt+40) - 1
		phi := 2 * math.Pi * hash01(k, star.clumpSalt+41)
		layer := snLayers[min(len(snLayers)-1, int(math.Pow(hash01(k, star.clumpSalt+42), 0.8)*float64(len(snLayers))))]
		frac := layer.from + (layer.to-layer.from)*hash01(k, star.clumpSalt+43)
		size := 0.08 + 0.1*hash01(k, star.clumpSalt+44)
		finger := layer.from >= 0.76 && hash01(k, star.clumpSalt+45) < star.fingers
		c.use(layer.mat)
		if finger {
			// Strands follow the same knots as the debris cloud and fan inward from them.
			length := (0.13 + 0.22*hash01(k, star.clumpSalt+50)) * star.fingerLen
			bend := (hash01(k, star.clumpSalt+51) - 0.5) * 0.75 * star.fingerBend
			projection := math.Sqrt(1 - z*z)
			for q := 0.0; q < 1; q += 0.75 / (shell * length) {
				r := shell * (frac - length*q) * projection
				dy, dx := math.Sincos(phi + bend*q*q)
				x, y := roundInt(g.cx+dx*r*snStretch), roundInt(g.cy+dy*r)
				if dither(x, y, fade*(1-0.72*q)) && c.at(x, y) <= inkMid {
					c.set(x, y, inkMid)
				}
			}
		}
		for j := 0; j < per; j++ {
			if hash01(k*131+j, star.clumpSalt+46) > fade*(0.45+0.55*(1-e*0.6)) {
				continue // the remnant thins out as it ages
			}
			// Each knot sits near its clump's centre on the sphere.
			zz := clampF(z+(hash01(k*131+j, star.clumpSalt+47)-0.5)*size*2, -1, 1)
			pp := phi + (hash01(k*131+j, star.clumpSalt+48)-0.5)*size*2/math.Max(0.2, math.Sqrt(1-z*z))
			s := math.Sqrt(1 - zz*zz)
			rad := shell * frac * (0.97 + 0.06*hash01(k*131+j, star.clumpSalt+49))
			px, py := math.Cos(pp)*s*rad, math.Sin(pp)*s*rad
			x, y := g.cx+px*snStretch, g.cy+py
			ink := inkMid
			switch {
			case young > 0.5 || (e < 0.6 && s > 0.85):
				ink = inkLight // limb-brightened, or still hot
			case e < 0.75 && fade > 0.6:
				ink = inkNear
			case fade < 0.35:
				ink = inkFar
			}
			c.set(roundInt(x), roundInt(y), ink)
		}
	}
	drawSNRing(c, g, star, 0, lit)
	// What's left of the core: a neutron star, a tiny hard point of light.
	if e > 0.02 && fade > 0.05 {
		c.use(matSNCompact)
		c.set(roundInt(g.cx), roundInt(g.cy), inkLight)
		c.set(roundInt(g.cx)+1, roundInt(g.cy), inkLight)
		if fade > 0.4 {
			c.disc(g.cx, g.cy, 2.5, inkFar, func(x, y int) bool { return (x+y)%2 == 0 })
			c.set(roundInt(g.cx), roundInt(g.cy), inkLight)
			c.set(roundInt(g.cx)+1, roundInt(g.cy), inkLight)
		}
	}
}

// drawSNDust draws faint sheets of interstellar dust across the sky (where light echoes show),
// laid out by salt (st.mix(7602): the classic sky at seed 0).
func drawSNDust(c *dotCanvas, salt uint32) {
	c.use(matSNDust)
	for y := 0; y < c.h; y++ {
		for x := (y * 7) % 5; x < c.w; x += 5 {
			if snDustAt(float64(x), float64(y), salt) > 0.64 && hash01(y*c.w+x, 7601) < 0.22 {
				c.set(x, y, inkFar)
			}
		}
	}
}

// snDustAt is the interstellar dust's density at a dot, in [0, 1).
func snDustAt(x, y float64, salt uint32) float64 {
	return 0.65*noise2(x/46, y/22, salt) + 0.35*noise2(x/13, y/8, salt+1)
}

// drawSNEcho draws a light echo at event phase p: the flash's light reaching ever more distant
// dust and scattering towards us, so a ring sweeps outward wherever there's dust to light:
// speed reaches per event (1.3 classic), its ring spread times as thick (1 classic).
func drawSNEcho(c *dotCanvas, g snGeom, p float64, dust uint32, speed, spread float64) {
	r := g.r*0.8 + p*g.reach*speed
	width := (2.5 + 3*p) * spread
	ink := inkLight
	if p > 0.55 {
		ink = inkNear
	}
	c.use(matSNEcho)
	for a := 0.0; a < 2*math.Pi; a += 0.8 / r {
		for w := -width; w <= width; w += 1 {
			rr := r + w
			x, y := g.cx+math.Cos(a)*rr*snStretch, g.cy+math.Sin(a)*rr
			d := snDustAt(x, y, dust)
			if d < 0.5 || !dither(roundInt(x), roundInt(y), (d-0.45)*3*(1-math.Abs(w)/width)) {
				continue
			}
			c.set(roundInt(x), roundInt(y), ink)
		}
	}
}

// supernovaReadout is the HUD: the star and its countdown, then the explosion, the debris's
// speed and age, and the remnant's age.
func supernovaReadout(st ambientState, sky *supernovaSky) string {
	t := sky.time(st.pos, st.drift)
	u, life := snPhase(t)
	if st.event > 0 {
		if eu, _ := snPhase(sky.time(st.eventPos, st.drift)); eu >= snBreakout && eu < snRebirth {
			return "light echo"
		}
	}
	switch {
	case u < snNeutrinos:
		base := fmt.Sprintf("red supergiant · %.0f M☉", snStarAt(life, 0).mass) // the mass never varies
		if u >= snDimFrom && u < snDimTo {
			return base + " · dimming"
		}
		remaining := (snNeutrinos - u) * snCycleDots
		perSec := (st.vel + warpIdleDrift*snIdleRate) / 0.12
		if secs := int(remaining / perSec); secs <= 99*60 {
			return base + fmt.Sprintf(" · collapse in %d:%02d", secs/60, secs%60)
		}
		return base
	case u < snBreakout:
		return "core collapse · neutrinos!"
	case u < snBreakout+0.004:
		return "shock breakout!"
	case u < snFireball:
		return "peak · a billion suns"
	case u < snRebirth:
		e := (u - snFireball) / (snRebirth - snFireball)
		yr := snAge(e)
		if u < snRemnant {
			v := 10000 / math.Pow(1+yr/150, 0.6)
			return fmt.Sprintf("ejecta %s km/s · %s", snThousands(int(math.Round(v/100))*100), snAgeText(yr))
		}
		return "remnant · " + snAgeText(yr)
	default:
		return "a new supergiant"
	}
}

// snAge is the explosion's age in years at expansion e: weeks at first, then centuries, and
// the faded remnant some ten thousand years old.
func snAge(e float64) float64 {
	re := (snRemnant - snFireball) / (snRebirth - snFireball) // e when the remnant phase begins
	if e < re {
		a := e / re
		return 0.05 + 400*a*a
	}
	return 400 + 9600*math.Pow((e-re)/(1-re), 1.5)
}

func snAgeText(yr float64) string {
	if yr < 1 {
		return fmt.Sprintf("%d days", int(yr*365))
	}
	if yr < 2 {
		return "1 yr"
	}
	if yr >= 1000 {
		yr = math.Round(yr/100) * 100
	}
	return snThousands(int(yr)) + " yr"
}

// snThousands writes n with thousands separators (10,000).
func snThousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
