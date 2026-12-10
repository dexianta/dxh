package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel quasar: a supermassive black hole feeding so fast that its disk outshines its whole
// galaxy, seen across six orders of magnitude. Typing zooms out. Closest in: the white-hot
// accretion disk, clouds of gas whipping round it, and the dusty torus that hides it from some
// angles, with the jets leaving along its axis. Further out the core becomes a point too bright
// to resolve — "quasi-stellar" — with cones of gas it lights up; then the host galaxy, an old
// elliptical with shells from a past merger, faint beside it; then the jets, dead straight,
// knotted, the one coming towards us far brighter than the one going away, running out a
// million light-years to hotspots and billowing radio lobes, with the galaxy's neighbours
// around it. Then it dives back in. Enter is a flare: the core brightens and a new knot races
// out down the jet at an apparent six times the speed of light (an illusion of a blob moving
// at nearly c almost straight at us, as seen in 3C 273).

const (
	qCycleDots  = 1400.0
	qIdleRate   = 6.0  // time per dot of idle drift (~12 min a zoom at rest)
	qStart      = 0.0  // the scene opens close in, on the disk and torus
	qOut        = 0.80 // zooming out until here…
	qHold       = 0.86 // …lingering on the whole system…
	qDecades    = 5.8  // …across this many powers of ten…
	qNearField  = 2.0  // …from a field this many light-years across (half-width)
	qJetLy      = 450e3
	qLobeLy     = 140e3
	qHostLy     = 15e3 // the host's effective radius
	qAxis       = -0.38
	qInclDisk   = 0.42 // the disk and torus seen this much edge-on (minor/major)
	qApparentC  = 6
	qFlareKnots = 0.6 // how far down the visible jet the flare's knot gets
)

// quasarZoom is the view at scene time t: log10 of the field's half-width over qNearField.
func quasarZoom(t float64) float64 {
	u := t - math.Floor(t)
	switch {
	case u < qOut:
		// Steady in log scale, so every keystroke widens the view by the same factor.
		return qDecades * u / qOut
	case u < qHold:
		return qDecades
	default:
		return qDecades * (1 - smoothstep(qHold, 1, u))
	}
}

func quasarTime(pos, drift float64) float64 {
	return (pos+drift*qIdleRate)/qCycleDots + qStart
}

// qView maps the quasar's world (light-years, x along the jet) to the screen.
type qView struct {
	cx, cy float64
	k      float64 // dots per light-year
	ca, sa float64
}

func (v qView) at(x, y float64) (float64, float64) {
	return v.cx + (x*v.ca-y*v.sa)*v.k*snStretch, v.cy + (x*v.sa+y*v.ca)*v.k
}

func drawQuasarField(c *dotCanvas, an spaceAnchor, st ambientState) {
	cx, cy, size := astroCentre(c, an)
	t := quasarTime(st.pos, st.drift)
	z := quasarZoom(t)
	half := qNearField * math.Pow(10, z) // the field's half-width, in light-years
	v := qView{cx: cx, cy: cy, k: size * 1.5 / half, ca: math.Cos(qAxis), sa: math.Sin(qAxis)}
	clock := t * qCycleDots
	flare := 0.0
	if st.event > 0 {
		flare = 1 - st.eventPhase()
	}

	// The lobes and the neighbours only show at the widest view, so they can change from one
	// zoom out to the next (the lap flips when the view is closest in).
	lap := int(math.Floor(t))
	drawBackdropStars(c, 1601, 0.0012)
	if z > 4.2 {
		drawQNeighbours(c, v, smoothstep(4.2, 5, z), st, lap)
	}
	if z > 3.4 {
		drawQLobes(c, v, smoothstep(3.4, 4.4, z), clock, st, lap)
	}
	if z > 2.2 {
		drawQHost(c, v, smoothstep(2.2, 3.2, z), z)
	}
	if z > 0.6 && z < 4.2 {
		drawQCones(c, v, smoothstep(0.6, 1.4, z)*(1-smoothstep(3.2, 4.2, z)))
	}
	drawQJets(c, v, clock, st)
	if z < 2 {
		drawQDisk(c, v, 1-smoothstep(1.2, 2, z), clock)
	}
	// Each flare is its own: brighter or softer, its knot bigger or smaller.
	ev := st.eventKey()
	drawQCore(c, v, size, smoothstep(0.8, 1.6, z), flare*(1+float64(0.2*st.vary(1671, ev))))
	if st.event > 0 {
		drawQFlareKnotSized(c, v, st.eventPhase(), 1+float64(0.25*st.vary(1672, ev)), 1.8*(1+float64(0.2*st.vary(1673, ev))))
	}
}

// drawQDisk draws the engine up close: the dusty torus (its far side behind the disk, its near
// side in front), the white-hot disk, and the broad-line clouds orbiting fast between them.
func drawQDisk(c *dotCanvas, v qView, vis, clock float64) {
	if vis <= 0.02 {
		return
	}
	// Disk-plane coordinates: the disk lies perpendicular to the jet axis (y in world), seen
	// tilted, so its circle squashes along the jet direction.
	plane := func(r, a float64) (float64, float64) {
		return v.at(math.Sin(a)*r*qInclDisk, math.Cos(a)*r)
	}
	torus := func(front bool) {
		for r := 0.85; r <= 1.75; r += 0.6 / (v.k + 1) * 2 {
			thick := 1 - math.Abs(r-1.3)/0.45
			for a := 0.0; a < 2*math.Pi; a += 0.8 / (r*v.k + 1) {
				side := math.Sin(a)
				if (side > 0) != front {
					continue
				}
				x, y := plane(r, a)
				dust := noise2(a*5, r*12, 1611)
				innerRim := (1 - smoothstep(0.94, 1.33, r)) * (0.42 - 0.58*side)
				d := (thick*(0.14+0.66*dust) + 0.34*innerRim) * vis
				if dither(roundInt(x), roundInt(y), d) {
					mat, ink := matQTorus, inkFar
					if innerRim > 0.25 && dust > 0.30 {
						mat, ink = matQLobe, inkMid
					}
					c.use(mat)
					c.set(roundInt(x), roundInt(y), ink)
				}
			}
		}
	}
	torus(false)
	// Spiral streaks in the disk lead into its white-hot centre.
	for r := 0.02; r <= 0.45; r += 0.5 / (v.k + 1) {
		heat := 1 - r/0.45
		winding := math.Log1p(r*18)*5 - clock*0.035
		for a := 0.0; a < 2*math.Pi; a += 0.7 / (r*v.k + 1) {
			x, y := plane(r, a)
			arm := 0.5 + 0.5*math.Sin(2*a+winding)
			if !dither(roundInt(x), roundInt(y), (0.24+0.54*heat+0.50*arm)*vis) {
				continue
			}
			ink, mat := inkNear, matQDisk
			if heat+0.20*arm > 0.63 {
				ink, mat = inkLight, matQCore
			} else if heat < 0.34 && arm < 0.46 {
				ink, mat = inkMid, matQLobe
			}
			c.use(mat)
			c.set(roundInt(x), roundInt(y), ink)
		}
	}
	// Broad-line clouds, orbiting at a few thousand km/s.
	c.use(matQClouds)
	for k := 0; k < 110; k++ {
		r := 0.5 + 0.25*hash01(k, 1612)
		a := hash01(k, 1613)*2*math.Pi + clock*0.05/(r*r)
		x, y := plane(r, a)
		if hash01(k, 1614) < vis {
			c.set(roundInt(x), roundInt(y), inkNear)
		}
	}
	torus(true)
}

// drawQCones draws the ionisation cones: gas along the jet axis lit green-blue by the quasar's
// ultraviolet, out to a few thousand light-years. Their filaments are self-similar in log
// radius, so they read as structure at every zoom on the way out.
func drawQCones(c *dotCanvas, v qView, vis float64) {
	if vis <= 0.02 {
		return
	}
	const reach, half = 3000.0, 0.55 // light-years; half-opening angle (radians)
	c.use(matQCone)
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			if !dither(x, y, 0.35*vis) {
				continue // never denser than this: skip the maths
			}
			dx, dy := (float64(x)-v.cx)/snStretch/v.k, (float64(y)-v.cy)/v.k
			along, across := dx*v.ca+dy*v.sa, -dx*v.sa+dy*v.ca
			r := math.Hypot(along, across)
			if r > reach || r < 0.6 {
				continue
			}
			ang := math.Atan2(math.Abs(across), math.Abs(along))
			if ang > half {
				continue
			}
			side := uint32(1)
			if along < 0 {
				side = 2
			}
			fil := noise2(math.Log(r)*2.2, ang*9, 1621+side)
			d := math.Pow(1-ang/half, 0.6) * smoothstep(0.3, 0.75, fil) * (1 - smoothstep(reach*0.4, reach, r))
			if !dither(x, y, d*0.35*vis) {
				continue
			}
			ink := inkFar
			if d > 0.55 {
				ink = inkMid
			}
			c.set(x, y, ink)
		}
	}
}

// drawQHost draws the host galaxy: an old elliptical, its light falling off smoothly from the
// centre (a de Vaucouleurs profile), with faint shells left by a merger.
func drawQHost(c *dotCanvas, v qView, vis, z float64) {
	if vis <= 0.02 {
		return
	}
	reach := qHostLy * 6 * v.k
	x0, x1 := max(0, int(v.cx-reach*snStretch)), min(c.w-1, int(v.cx+reach*snStretch))
	y0, y1 := max(0, int(v.cy-reach)), min(c.h-1, int(v.cy+reach))
	const q, pa = 0.72, 0.5 // axis ratio, position angle
	cp, sp := math.Cos(pa), math.Sin(pa)
	// Deep inside the galaxy its stars are a sparse scatter, not a glow: thin it until the
	// whole galaxy fits the view. (Stars are placed at random rather than dithered, so a
	// sparse field doesn't read as a grid.)
	whole := 0.04 + 0.96*smoothstep(3.5, 4.4, z)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			star := hash01(y*c.w+x, 1661)
			if star >= 0.55*whole*vis {
				continue // the host is never denser than this: skip the maths
			}
			dx, dy := (float64(x)-v.cx)/snStretch/v.k, (float64(y)-v.cy)/v.k
			ex, ey := dx*cp+dy*sp, (-dx*sp+dy*cp)/q
			r := math.Hypot(ex, ey) / qHostLy
			light := math.Exp(-7.67 * (math.Pow(r+1e-3, 0.25) - 1)) // relative to r = re
			dens := clampF(0.12*light, 0, 0.55)
			// Shells: thin arcs at a few radii, on alternating sides.
			for i, sr := range []float64{2.6, 3.7, 4.9} {
				side := 1.0
				if i%2 == 1 {
					side = -1
				}
				if math.Abs(r-sr) < 0.12 && ex*side > 0 {
					dens = math.Max(dens, 0.22)
				}
			}
			if star >= dens*whole*vis {
				continue
			}
			ink, mat := inkFar, matQHost
			if light > 4 {
				ink, mat = inkMid, matQHostCore
			}
			c.use(mat)
			c.set(x, y, ink)
		}
	}
}

// qKnots are where the bright knots sit along the jet (fractions of its length).
var qKnots = [...]float64{0.004, 0.012, 0.03, 0.07, 0.13, 0.22, 0.34, 0.5, 0.66, 0.82}

// drawQJets draws straight jets with a bright spine and folds in the surrounding flow. The
// seed slides the bright knots a little along the jet and reshuffles the flow's texture.
func drawQJets(c *dotCanvas, v qView, clock float64, st ambientState) {
	px, py := -v.sa*snStretch, v.ca
	knots := qKnots
	for i := range knots {
		knots[i] *= 1 + float64(0.2*st.vary(1633, i))
	}
	flowSalt, gapSalt := st.mix(1632), st.mix(1631)
	for _, side := range []float64{1, -1} {
		near := side > 0
		lenDots := qJetLy * v.k
		start := math.Max(2.5, 0.08*v.k) // the jets leave from right by the black hole
		for s := start; s < lenDots; s++ {
			r := s / v.k // light-years from the core
			x, y := v.at(side*r, 0)
			if x < -4 || y < -4 || x > float64(c.w)+4 || y > float64(c.h)+4 {
				if s > float64(c.w+c.h)*2 {
					break
				}
				continue
			}
			f := r / qJetLy
			flow := math.Log1p(r)
			knot := smoothstep(0.53, 0.80, noise1(flow*4, flowSalt)) * (1 - smoothstep(0.002, 0.025, f))
			for _, kf := range knots {
				d := (f - kf) / (kf*0.22 + 0.001)
				knot = math.Max(knot, math.Exp(-d*d))
			}
			ink, mat := inkNear, matQJet
			if !near {
				if noise1(flow*5, gapSalt) < 0.45 {
					continue
				}
				ink, mat = inkFar, matQJetSheath
			} else if knot > 0.58 {
				ink, mat = inkLight, matQKnot
			}
			if near {
				width := min(6, (1.25+0.009*s)*(1+0.8*knot))
				fold := math.Sin(flow*5.5 - clock*0.026)
				c.use(matQJetSheath)
				for o := 1.0; o < width; o++ {
					density := (0.75 - 0.5*o/width) * (0.8 + 0.2*knot)
					for _, edge := range []float64{1, -1} {
						xx, yy := roundInt(x+px*o*edge), roundInt(y+py*o*edge)
						if dither(xx, yy, density*(1+0.5*fold*edge)) && c.at(xx, yy) < inkNear {
							c.set(xx, yy, inkMid)
						}
					}
				}
			}
			c.use(mat)
			c.set(roundInt(x), roundInt(y), ink)
		}
	}
}

// drawQLobes draws where the jets end: a compact hotspot where each slams into intergalactic
// gas, and the radio lobe billowing back from it (false colour, as radio maps show them).
// Each zoom out (lap) billows its lobes into a slightly different shape.
func drawQLobes(c *dotCanvas, v qView, vis, clock float64, st ambientState, lap int) {
	if vis <= 0.02 {
		return
	}
	for _, side := range []float64{1, -1} {
		sideIdx := 2*lap + int(side+1)/2
		long := 1.5 * (1 + float64(0.15*st.vary(1643, sideIdx)))
		wide := 0.75 * (1 + float64(0.18*st.vary(1644, sideIdx)))
		lumpSalt := astroLoopSalt(st, 1641+uint32(side+1), lap)
		filSalt := astroLoopSalt(st, 1646+uint32(side+1), lap)
		hx, hy := v.at(side*qJetLy, 0)
		lx, ly := v.at(side*(qJetLy-qLobeLy*0.55), 0)
		rl := qLobeLy * v.k
		if rl < 1.5 {
			continue
		}
		box := rl * max(1, long/1.5, wide/0.75) // room for a longer or wider lobe
		for y := max(0, int(ly-box*1.3)); y <= min(c.h-1, int(ly+box*1.3)); y++ {
			for x := max(0, int(lx-box*1.6*snStretch)); x <= min(c.w-1, int(lx+box*1.6*snStretch)); x++ {
				// Lobe coordinates: along the jet (u) and across it (w).
				dx, dy := (float64(x)-lx)/snStretch, float64(y)-ly
				u := (dx*v.ca + dy*v.sa) / rl * side
				w := (-dx*v.sa + dy*v.ca) / rl
				shape := (u*u)/(long*long) + w*w/(wide*wide)
				lumpy := 0.75 + 0.5*noise2(u*2.5+clock*0.002, w*2.5, lumpSalt)
				if shape > lumpy {
					continue
				}
				edge := smoothstep(0.50, 1, shape/lumpy)
				filament := noise2(u*5+clock*0.004, w*6, filSalt)
				dens := (0.10 + 0.25*edge + 0.25*filament) * vis
				if !dither(x, y, dens) {
					continue
				}
				mat, ink := matQJetSheath, inkFar
				if edge > 0.7 && filament > 0.35 {
					mat, ink = matQLobeEdge, inkMid
				} else if filament > 0.52 {
					mat, ink = matQLobe, inkMid
				}
				c.use(mat)
				c.set(x, y, ink)
			}
		}
		c.use(matQHotspot)
		hr := math.Max(1.2, qLobeLy*0.06*v.k)
		c.disc(hx, hy, hr*snStretch, inkLight, func(x, y int) bool { return dither(x, y, 0.85*vis) })
	}
}

// drawQNeighbours draws the galaxies around it at the widest view: the quasar's group, and
// fainter ones far behind. Each zoom out finds a different neighbourhood.
func drawQNeighbours(c *dotCanvas, v qView, vis float64, st ambientState, lap int) {
	c.use(matQNeighbour)
	n := [...]int{14, 12, 16, 13, 15}[st.pick(1655, lap, 5)]
	sAng, sDist := astroLoopSalt(st, 1651, lap), astroLoopSalt(st, 1652, lap)
	sSize, sFlat := astroLoopSalt(st, 1653, lap), astroLoopSalt(st, 1654, lap)
	for k := 0; k < n; k++ {
		ang := hash01(k, sAng) * 2 * math.Pi
		dist := 0.5e6 + 2.4e6*hash01(k, sDist)
		x, y := v.at(math.Cos(ang)*dist, math.Sin(ang)*dist)
		r := (12e3 + 30e3*hash01(k, sSize)) * v.k
		if r < 0.6 {
			r = 0.6
		}
		q := 0.4 + 0.5*hash01(k, sFlat)
		for yy := int(y - r); yy <= int(y+r); yy++ {
			for xx := int(x - r*snStretch); xx <= int(x+r*snStretch); xx++ {
				dx, dy := (float64(xx)-x)/snStretch/r, (float64(yy)-y)/r/q
				d := dx*dx + dy*dy
				if d > 1 || !dither(xx, yy, (1-d)*0.8*vis) {
					continue
				}
				ink := inkFar
				if d < 0.2 {
					ink = inkMid
				}
				c.set(xx, yy, ink)
			}
		}
	}
}

// drawQCore draws the quasar itself once it's too small to resolve: a point outshining its
// galaxy, with diffraction spikes (point is how much it reads as a point; flare brightens it).
func drawQCore(c *dotCanvas, v qView, size, point, flare float64) {
	if point <= 0.02 && flare <= 0 {
		return
	}
	glow := 1.6 + 1.6*point + 3*flare
	c.use(matQCore)
	c.disc(v.cx, v.cy, glow*1.9*snStretch, inkMid, func(x, y int) bool { return (x+y)%2 == 0 })
	c.disc(v.cx, v.cy, glow*snStretch, inkLight, nil)
	spike := size * (0.25*point + 0.5*flare)
	for _, d := range [][2]float64{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
		for s := glow; s < glow+spike; s++ {
			ink := inkLight
			if s > glow+spike*0.55 {
				ink = inkNear
			}
			c.set(roundInt(v.cx+d[0]*s*snStretch*1.4), roundInt(v.cy+d[1]*s), ink)
		}
	}
}

// drawQFlareKnot draws the knot a flare launches: a bright blob racing out down the near jet.
func drawQFlareKnot(c *dotCanvas, v qView, p float64) { drawQFlareKnotSized(c, v, p, 1, 1.8) }

// drawQFlareKnotSized draws the flare's knot scaled by size, its glow reaching halo times the
// knot's radius.
func drawQFlareKnotSized(c *dotCanvas, v qView, p, size, halo float64) {
	visible := max(0, min(qJetLy*v.k, (float64(c.w)-1-v.cx)/(v.ca*snStretch), v.cy/-v.sa))
	s := min(4, visible) + p*max(0, visible-4)*qFlareKnots
	x, y := v.cx+v.ca*s*snStretch, v.cy+v.sa*s
	r := (3.4 - 1.4*p) * size
	c.use(matQJet)
	c.disc(x, y, r*halo*snStretch, inkNear, func(x, y int) bool { return (x+y)%2 == 0 })
	c.use(matQKnot)
	c.disc(x, y, r*snStretch, inkLight, nil)
}

// quasarReadout is the HUD: what's in view and how wide the view is, or the flare.
func quasarReadout(st ambientState) string {
	if st.event > 0 {
		return fmt.Sprintf("flare · a knot at an apparent %dc", qApparentC)
	}
	z := quasarZoom(quasarTime(st.pos, st.drift))
	what := "the disk and its dusty torus"
	switch {
	case z >= 4.4:
		what = "jets and radio lobes"
	case z >= 3:
		what = "the host galaxy"
	case z >= 1.4:
		what = "gas lit up by the quasar"
	case z >= 0.8:
		what = "the core"
	}
	return what + " · " + qFieldText(2*qNearField*math.Pow(10, z)) + " across"
}

// qFieldText writes a width in light-years readably: "4 ly", "180,000 ly", "1.3 million ly".
func qFieldText(ly float64) string {
	switch {
	case ly >= 1e6:
		return fmt.Sprintf("%.1f million ly", ly/1e6)
	case ly >= 1000:
		return snThousands(int(math.Round(ly/1000)*1000)) + " ly"
	case ly >= 100:
		return fmt.Sprintf("%d ly", int(math.Round(ly/10)*10))
	default:
		return fmt.Sprintf("%.0f ly", ly)
	}
}
