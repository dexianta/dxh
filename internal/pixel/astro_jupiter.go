package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel jupiter: the giant planet as Hubble and Juno show it. Creamy zones and thick
// orange-brown belts at their real latitudes, with wavy, streaky edges; blue-grey hot spots
// along the North Equatorial Belt's southern edge trailing festoons into the bright
// Equatorial Zone; the Great Red Spot at 22°S in the pale "hollow" it carves into the South
// Equatorial Belt, with its turbulent wake, Oval BA and the String of Pearls further south;
// grey, mottled poles. The disk is 6.5% oblate and darkens towards the limb, with a slight
// phase on the dawn side. It turns in Jupiter's ten-hour day, west to east (left to
// right), the equatorial band (System I) slipping ahead of the rest (System II) by its real
// 0.9%.
//
// The four Galilean moons swing back and forth in a line at their true periods and in their
// 1:2:4 Laplace resonance, and the light is traced properly: they cross in front of the
// planet, cast black shadow dots on its clouds, vanish behind it or go dark in its shadow.
// Typing is time; Enter drops a comet fragment onto Jupiter, as Shoemaker-Levy 9 did in
// 1994: it strikes just behind the morning limb, a fireball plume rises over the edge and
// falls back, and a dark scar with a crescent of ejecta rotates into view and slowly fades.

const (
	// Time: about a minute per Jovian day at rest, ~8 s when typing fast. The moons keep their
	// real periods relative to the rotation, so Io circles in ~4½ min at rest.
	jupiterDayDots  = 300.0   // dots of typing per Earth day
	jupiterIdleRate = 6.0     // time per dot of idle drift
	jupiterRotDays  = 0.41364 // a Jovian day (System II, 9 h 55 m 40.6 s)
	jupiterSysI     = 1.00876 // the equatorial band's rate relative to System II (9 h 50 m 30 s)
	jupiterSysILat  = 9.5     // |latitude| where the equatorial current gives way, inside the dark belts
	jupiterOblate   = 0.935   // polar / equatorial radius
	jupiterMoonTilt = 0.05    // the moons' orbits seen almost edge-on

	jupiterPlume     = 64   // ticks from impact until the plume has fallen back (~8 s)
	jupiterScarTicks = 4800 // an impact scar fades over ~10 minutes
	jupiterMaxScars  = 6
	jupiterGRSLat    = -22.4 // the Great Red Spot's latitude (degrees)
	jupiterGRSLon    = -0.25 // its System II longitude (radians), near the centre at day 0
	jupiterImpactLat = -44.0 // SL9's fragments all struck near 44°S
)

// The Sun, as seen from Jupiter: a little to our right (a phase angle of ~11°, close to the
// most Earth ever sees), so the left-hand limb, where the clouds turn into view, is the
// dawn side; shadows fall to the left of the moons and eclipses happen left of the planet,
// in the open sky beside it.
var jupiterSun = func() [3]float64 {
	x, y, z := 0.2, -0.03, 0.98
	n := math.Sqrt(x*x + y*y + z*z)
	return [3]float64{x / n, y / n, z / n}
}()

type jupiterMoon struct {
	name   string
	period float64 // days
	a      float64 // orbital radius, Jupiter radii (drawn compressed)
	radius float64 // km
	mat    pixelMat
	phase  float64 // orbital longitude at t = 0, radians
}

// The Galilean moons. Their longitudes satisfy the Laplace resonance λIo − 3λEuropa +
// 2λGanymede = 180°, and the periods (to the microday) keep it that way.
var jupiterMoons = []jupiterMoon{
	{"Io", 1.769138, 5.905, 1821, matIo, 4.4},
	{"Europa", 3.551181, 9.397, 1561, matEuropaMoon, 4.4 + 0.5},
	{"Ganymede", 7.154553, 14.99, 2634, matGanymede, 4.4 + (math.Pi+1.5)/2},
	{"Callisto", 16.689018, 26.37, 2410, matCallisto, 2.2},
}

// jupiterSky is the scene's memory (on the Model): comet impacts, so a scar stays where it
// struck and turns with the planet.
type jupiterSky struct {
	impacts []jupiterImpact
	seed    uint32 // Motion.Seed, for variety (variety.go)
}

type jupiterImpact struct {
	lat, lon float64 // radians; lon in System II
	tick     int
	size     float64 // the fragment's size: its plume and scar scale with it (1 is classic)
	salt     uint32  // reshuffles its plume's debris (0 is classic)
}

// jupiterLook is one showing's small details (variety.go): where the Great Red Spot and its
// companions start, how many barges ride the NEB, and a salt for the belts' small eddies
// (rifts, hot spots and their festoons, barges, the Red Spot's wake, the polar storms). The
// banding itself, its latitudes and the rates of turn never change. Seed 0 is the classic.
type jupiterLook struct {
	grsLon    float64 // the Great Red Spot's System II longitude (radians)
	ba, pearl float64 // Oval BA and the first of the String of Pearls, east of it (turns)
	barges    int
	eddy      uint32 // xor'd into the eddies' salts
}

func newJupiterLook(seed uint32) jupiterLook {
	return jupiterLook{
		grsLon: jupiterGRSLon + float64(0.9*varyJitter(seed, 1650, 0)), // always on the face we see at first
		ba:     0.16 + float64(0.045*varyJitter(seed, 1650, 1)),
		pearl:  0.33 + float64(0.04*varyJitter(seed, 1650, 2)),
		barges: 5 + []int{0, 1, -1}[varyPick(seed, 1650, 3, 3)],
		eddy:   varyMix(seed, 0),
	}
}

// jupiterMoonEpoch is how many days on the moons start in this showing: a shift in time, so
// every moon moves on along its own orbit and the 4:2:1 lock still holds exactly.
func jupiterMoonEpoch(seed uint32) float64 {
	return float64(8.4 * varyJitter(seed, 1651, 0)) // up to half of Callisto's orbit either way
}

type jupiterGeom struct {
	cx, cy, rj float64
}

func jupiterFrame(c *dotCanvas, an spaceAnchor) jupiterGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, cy, size := astroCentre(c, an)
	rj := clampF(math.Min(size*0.8, (bottom-top)*0.36), 9, 100)
	cx = math.Min(cx, w-rj*1.15-4)
	return jupiterGeom{cx: cx, cy: cy, rj: rj}
}

// screen maps planet-frame coordinates (Jupiter radii; x right, y down, z towards us) to dots.
func (g jupiterGeom) screen(x, y float64) (float64, float64) {
	return g.cx + x*g.rj*1.15, g.cy + y*g.rj
}

func jupiterDays(pos, drift float64) float64 {
	return (pos + drift*jupiterIdleRate) / jupiterDayDots
}

// jupiterRotation is how far the clouds at latitude lat (degrees) have turned: System I
// inside the equatorial current, System II elsewhere. Rigid bands, so the cloud pattern
// never winds itself up however long the scene runs.
func jupiterRotation(days, lat float64) float64 {
	r := 2 * math.Pi * days / jupiterRotDays
	if math.Abs(lat) < jupiterSysILat {
		r *= jupiterSysI
	}
	return r
}

// insideJupiter reports whether a planet-frame point (x, y) lies within the disk's outline.
func insideJupiter(x, y float64) bool {
	q := y / jupiterOblate
	return x*x+q*q < 1
}

// rayHitsJupiter is the first t > 0 where p + t·d meets the planet's surface.
func rayHitsJupiter(p, d [3]float64) (float64, bool) {
	py, dy := p[1]/jupiterOblate, d[1]/jupiterOblate
	a := d[0]*d[0] + dy*dy + d[2]*d[2]
	b := p[0]*d[0] + py*dy + p[2]*d[2]
	cc := p[0]*p[0] + py*py + p[2]*p[2] - 1
	disc := b*b - a*cc
	if disc < 0 {
		return 0, false
	}
	t := (-b - math.Sqrt(disc)) / a
	return t, t > 0
}

// jupiterMoonView is where a moon is and what the light is doing to it, in Jupiter radii.
type jupiterMoonView struct {
	m        *jupiterMoon
	x, y, z  float64 // z > 0: on our side of Jupiter
	r        float64 // drawn radius (radii exaggerated ×2.4, in their real proportions)
	shadow   bool    // its shadow falls on the visible disk, at (sx, sy)
	sx, sy   float64
	eclipsed bool // in Jupiter's shadow
	hidden   bool // behind the disk
	transit  bool // in front of the disk
}

// jupiterMoonsAt traces every moon and its shadow at time days, in the showing seed picks.
// Orbits run west to east, so a moon crossing in front moves left to right, like the clouds.
func jupiterMoonsAt(days float64, seed uint32) [4]jupiterMoonView {
	var out [4]jupiterMoonView
	days += jupiterMoonEpoch(seed)
	sun := jupiterSun
	for i := range jupiterMoons {
		m := &jupiterMoons[i]
		th := 2*math.Pi*days/m.period + m.phase
		d := 1.75 * math.Pow(m.a/5.905, 0.6) // compressed so all four stay near the planet
		v := jupiterMoonView{m: m, r: 0.09 * m.radius / 2634}
		v.x, v.z = d*math.Cos(th), -d*math.Sin(th)
		v.y = v.z * jupiterMoonTilt
		p := [3]float64{v.x, v.y, v.z}
		if t, ok := rayHitsJupiter(p, [3]float64{-sun[0], -sun[1], -sun[2]}); ok {
			sx, sy, sz := p[0]-t*sun[0], p[1]-t*sun[1], p[2]-t*sun[2]
			if sz > 0 {
				v.shadow, v.sx, v.sy = true, sx, sy
			}
		}
		on := insideJupiter(v.x, v.y)
		v.transit = v.z > 0 && on
		v.hidden = v.z < 0 && on
		if v.z < 0 {
			_, v.eclipsed = rayHitsJupiter(p, sun)
		}
		out[i] = v
	}
	return out
}

// jupiterNoise is smooth value noise that wraps every `period` units in x (longitude), so
// the clouds have no seam as the planet turns.
func jupiterNoise(x, y float64, period int, salt uint32) float64 {
	xi, yi := math.Floor(x), math.Floor(y)
	fx, fy := x-xi, y-yi
	ix, iy := wrapMod(int(xi), period), int(yi)
	ix1 := ix + 1
	if ix1 == period {
		ix1 = 0
	}
	h := func(i, j int) float64 { return hash01(i*73856093^j*19349663, salt) }
	sx, sy := fx*fx*(3-2*fx), fy*fy*(3-2*fy)
	a, b := h(ix, iy), h(ix1, iy)
	c, d := h(ix, iy+1), h(ix1, iy+1)
	return (a*(1-sx)+b*sx)*(1-sy) + (c*(1-sx)+d*sx)*sy
}

// jupiterProfile is the belt-and-zone darkness (0 white … 1 darkest brown) by latitude,
// from north to south: each band runs from its edge up to the previous one.
var jupiterProfile = []struct{ edge, dark float64 }{
	{40, 0.36},  // North North Temperate Zone, fading into the polar haze
	{36, 0.5},   // North North Temperate Belt
	{29.5, 0.2}, // North Temperate Zone
	{24, 0.64},  // North Temperate Belt
	{18, 0.18},  // North Tropical Zone
	{15, 0.8},   // North Equatorial Belt, northern edge: the barges
	{9.5, 0.86}, // North Equatorial Belt
	{7, 0.92},   // its dark southern edge, where the hot spots sit
	{-7, 0.13},  // Equatorial Zone, the brightest
	{-10, 0.82}, // South Equatorial Belt, northern component
	{-16, 0.68}, // its paler, rifted centre
	{-20, 0.8},  // southern component
	{-27, 0.14}, // South Tropical Zone, home of the Great Red Spot
	{-34, 0.6},  // South Temperate Belt
	{-40, 0.24}, // South Temperate Zone
	{-45, 0.5},  // South South Temperate Belt
	{-90, 0.4},  // the polar haze
}

func jupiterDarkness(lat float64) float64 {
	const soft = 1.0 // degrees of blending across each edge
	i := 0
	for i < len(jupiterProfile)-1 && lat < jupiterProfile[i].edge {
		i++
	}
	d := jupiterProfile[i].dark
	if i > 0 { // the band above
		if t := jupiterProfile[i-1].edge - lat; t < soft {
			d += (jupiterProfile[i-1].dark - d) * 0.5 * (1 - t/soft)
		}
	}
	if i < len(jupiterProfile)-1 { // the band below
		if t := lat - jupiterProfile[i].edge; t < soft {
			d += (jupiterProfile[i+1].dark - d) * 0.5 * (1 - t/soft)
		}
	}
	return d
}

// jupiterTone turns darkness into a cloud colour.
func jupiterTone(d float64) pixelMat {
	switch {
	case d < 0.13:
		return matJupiterZoneHi
	case d < 0.28:
		return matJupiterZone
	case d < 0.4:
		return matJupiterZoneWarm
	case d < 0.53:
		return matJupiterBeltLight
	case d < 0.69:
		return matJupiterBelt
	case d < 0.85:
		return matJupiterDarkBelt
	default:
		return matJupiterBarge
	}
}

// jupiterInk is a colour's brightness class, so mono mode shows the belts too. (Every dot
// of a cell shares its ink, so this never changes which colour a cell takes.)
func jupiterInk(m pixelMat) uint8 {
	switch m {
	case matJupiterZoneHi:
		return inkLight
	case matJupiterZone, matJupiterZoneWarm, matJupiterGRSPale:
		return inkNear
	case matJupiterBeltLight, matJupiterBelt, matJupiterGRS, matJupiterPolar, matJupiterLimb:
		return inkMid
	default:
		return inkFar
	}
}

// jupiterDensity is the share of a colour's dots that are lit: brightness, in braille.
func jupiterDensity(m pixelMat) float64 {
	switch m {
	case matJupiterZoneHi, matJupiterGRS, matJupiterGRSPale, matJupiterScar:
		return 1
	case matJupiterZone:
		return 0.97
	case matJupiterZoneWarm:
		return 0.92
	case matJupiterBeltLight, matJupiterPolar, matJupiterLimb:
		return 0.86
	case matJupiterBelt, matJupiterFestoon, matJupiterScarHalo:
		return 0.8
	case matJupiterDarkBelt, matJupiterPolarDark, matJupiterLimbBelt:
		return 0.72
	}
	return 0.64
}

// jupiterLimbTone is a colour seen through the long slant path near the limb.
func jupiterLimbTone(m pixelMat) pixelMat {
	switch m {
	case matJupiterZoneHi, matJupiterZone, matJupiterZoneWarm:
		return matJupiterLimb
	case matJupiterBeltLight, matJupiterBelt, matJupiterDarkBelt, matJupiterBarge, matJupiterGRS, matJupiterGRSPale:
		return matJupiterLimbBelt
	case matJupiterPolar, matJupiterFestoon:
		return matJupiterPolarDark
	}
	return m
}

// jupiterClouds is the cloud colour at latitude lat (degrees) and screen longitude a
// (radians from the central meridian). minLat/minLon are a cell's size in degrees, so small
// features never shrink below one.
func jupiterClouds(lat, a, days, minLat, minLon float64, lk *jupiterLook, sky *jupiterSky, tick int) pixelMat {
	lon := a - jupiterRotation(days, lat) // longitude in the band's own frame
	u := wrapModF(lon/(2*math.Pi), 1)
	lon2 := a - jupiterRotation(days, 60)     // System II longitude
	u2 := wrapModF(lon2/(2*math.Pi), 1)       // … as a fraction of a turn
	degFrom := func(uc, at float64) float64 { // signed degrees of longitude from uc to at
		return (wrapModF(uc-at+0.5, 1) - 0.5) * 360
	}

	// Wavy band edges, and long streaks stretched out by the zonal winds.
	wob := jupiterNoise(u*26, lat*0.2, 26, 1611) - 0.5
	wob += 0.5 * (jupiterNoise(u*61, lat*0.45, 61, 1612) - 0.5)
	le := lat + wob*3.4
	warp := (jupiterNoise(u*9, lat*0.22, 9, 1613) - 0.5) * 0.035
	uw := wrapModF(u+warp, 1)
	streak := 0.65*jupiterNoise(uw*64, lat*0.75, 64, 1614) + 0.35*jupiterNoise(uw*157, lat*1.6, 157, 1615)
	d := jupiterDarkness(le)
	d += (streak - 0.5) * (0.28 + 0.3*d)

	// The Equatorial Zone's ochre haze comes and goes.
	if math.Abs(le) < 7 {
		d += (jupiterNoise(u*14, lat*0.3, 14, 1616) - 0.45) * 0.3
	}
	// White rifts in the belts.
	if d > 0.55 && jupiterNoise(uw*31, lat*0.7, 31, 1617^lk.eddy) > 0.8 {
		d -= 0.24
	}
	mat := jupiterTone(d)

	// The poles: grey-blue, mottled with small storms.
	pole := math.Abs(lat) + (jupiterNoise(u*7, lat*0.08, 7, 1627)-0.5)*9
	if p := smoothstep(41, 55, pole); p > 0 && jupiterNoise(u*40, lat*0.6, 40, 1618^lk.eddy) < p*1.2-0.1 {
		pd := 0.45 + 0.004*(math.Abs(lat)-45) + (jupiterNoise(u*34, lat*0.5, 34, 1619)-0.5)*0.6
		mat = matJupiterPolar
		if pd > 0.5 {
			mat = matJupiterPolarDark
		}
		if jupiterNoise(u*47, lat*0.9, 47, 1620^lk.eddy) > 0.84 {
			mat = matJupiterZone // a little white oval
		}
	}

	// Hot spots on the North Equatorial Belt's southern edge, and the festoons they trail
	// south-west into the Equatorial Zone (they ride the equatorial current).
	if lat > -1 && lat < 10.5 {
		const n = 11
		hu := u * n
		k := math.Floor(hu)
		ki := wrapMod(int(k), n)
		f := (hu - k - 0.5 - (hash01(ki, 1621^lk.eddy)-0.5)*0.4) * 360 / n // degrees from the hot spot
		hl := math.Max(1.3, minLat*0.6)
		hw := math.Max(2.2+3*hash01(ki, 1628^lk.eddy), minLon)
		if math.Hypot(f/hw, (lat-7.2-hash01(ki, 1629^lk.eddy))/hl) < 1 {
			mat = matJupiterFestoon
		} else if hash01(ki, 1622^lk.eddy) < 0.75 && lat < 7 {
			s := (7 - lat) / 6
			fc := -2.5 - 15*math.Pow(s, 1.3) // the plume drifts west as it reaches south
			if math.Abs(f-fc) < math.Max(2.2-1.2*s, minLon*0.55) && s < 0.6+0.4*hash01(ki, 1623^lk.eddy) {
				mat = matJupiterFestoon
			}
		}
	}
	// Dark brown barges along the NEB's northern edge.
	if lat > 12 && lat < 18 {
		for i := 0; i < lk.barges; i++ {
			at := hash01(i, 1624^lk.eddy)
			if math.Hypot(degFrom(u, at)/4.5, (lat-14.6)/math.Max(1.5, minLat*0.6)) < 1 {
				mat = matJupiterBarge
			}
		}
	}

	// The Great Red Spot and its surroundings (System II).
	grs := wrapModF(lk.grsLon/(2*math.Pi), 1)
	dl := degFrom(u2, grs)
	dp := lat - jupiterGRSLat
	if math.Abs(dl) < 70 && dp > -14 && dp < 16 {
		e := jupiterGRSEllipse(u2, lat, lk.grsLon)
		hollow := math.Hypot(dl/15.5, (dp-0.8)/8) < 1
		switch {
		case e < 0.55:
			mat = matJupiterGRS
		case e < 0.82:
			mat = matJupiterGRS
			th := math.Atan2(dp/6.6, dl/10.5)
			if math.Sin(2*th+e*11) > 0.35 { // its spiral arms
				mat = matJupiterGRSPale
			}
		case e < 1.02:
			mat = matJupiterGRSPale
		case e < 1.32:
			mat = matJupiterZoneHi // the pale collar
		case hollow && d > 0.4:
			mat = matJupiterZone // the Red Spot Hollow, a bay in the SEB
		case dl < -11 && dp > 4.5 && dp < 13.5: // the turbulent wake to its west
			w := jupiterNoise(u2*130, lat*0.9, 130, 1625^lk.eddy)
			fade := 1 - (-dl-11)/59
			if w > 0.68-0.12*fade {
				mat = matJupiterZone
			} else if w < 0.28*fade {
				mat = matJupiterBarge
			}
		}
	}
	// Oval BA ("Red Spot Jr."), in the South Temperate Belt.
	if e := math.Hypot(degFrom(u2, grs+lk.ba)/4.4, (lat+33.2)/math.Max(2.9, minLat*0.7)); e < 1 {
		mat = matJupiterZoneHi
		if e < 0.62 {
			mat = matJupiterGRSPale
		}
	}
	// The String of Pearls: white storms strung along 40°S.
	if lat < -37 && lat > -44 {
		for i := 0; i < 8; i++ {
			at := grs + lk.pearl + float64(i)*0.031
			if math.Hypot(degFrom(u2, at)/math.Max(2.4, minLon*0.7), (lat+40.5)/math.Max(1.6, minLat*0.6)) < 1 {
				mat = matJupiterZoneHi
			}
		}
	}

	// Comet impact scars, turning with the clouds.
	switch jupiterScar(lat, lon2, math.Max(minLat, minLon), sky, tick) {
	case scarCore, scarRing:
		mat = matJupiterScar
	case scarHalo:
		mat = matJupiterScarHalo
	}
	return mat
}

const (
	scarNone = iota
	scarCore
	scarRing
	scarHalo
)

// jupiterScar is which part of an impact scar (if any) lies at latitude lat (degrees) and
// System II longitude lon2 (radians): a black core, a dark ring and a crescent of ejecta
// thrown back along the fragment's path — sheared by the winds and fading in patches.
// cell (degrees) keeps it at least a few cells across on small disks.
func jupiterScar(lat, lon2, cell float64, sky *jupiterSky, tick int) int {
	if sky == nil {
		return scarNone
	}
	latR := lat * math.Pi / 180
	kind := scarNone
	for _, im := range sky.impacts {
		age := tick - im.tick
		if age < jupiterPlume*2/3 || age > jupiterScarTicks {
			continue
		}
		f := float64(age) / jupiterScarTicks
		rc := math.Max(0.042*im.size, 0.85*cell*math.Pi/180) // the core: ~2,500 km, or a cell
		dy := latR - im.lat
		if math.Abs(dy) > 3.6*rc {
			continue
		}
		dx := math.Remainder(lon2-im.lon, 2*math.Pi) * math.Cos(im.lat)
		dx = (dx - 0.6*f*dy) / (1 + 1.6*f) // the winds shear it and stretch it out
		r := math.Hypot(dx, dy) / rc
		az := math.Atan2(-dy, dx)
		patchy := jupiterNoise(wrapModF(dx/rc*2.5+50, 1000), dy/rc*2.5, 1000, 1626+uint32(im.tick))
		off := math.Abs(math.Remainder(az-1.3, 2*math.Pi)) // the crescent opens to the south-east
		crescent := r > 1.3 && r < 2.7+0.6*math.Cos(off) && off < 1.6
		switch {
		case r < 1 && patchy > f*1.1-0.2:
			return scarCore
		case r > 1.3 && r < 1.75 && patchy > f*1.2-0.05:
			kind = scarRing
		case (crescent || r < 1.9) && patchy > f*1.1+0.12 && kind == scarNone:
			kind = scarHalo
		}
	}
	return kind
}

// jupiterGRSEllipse is a point's distance from the Great Red Spot's centre, in units of its
// half-size (1 at its edge); u2 is System II longitude as a fraction of a turn, and grsLon
// the spot's own (radians).
func jupiterGRSEllipse(u2, lat, grsLon float64) float64 {
	dl := (wrapModF(u2-grsLon/(2*math.Pi)+0.5, 1) - 0.5) * 360
	return math.Hypot(dl/10.5, (lat-jupiterGRSLat)/6.6)
}

func drawJupiterField(c *dotCanvas, an spaceAnchor, st ambientState, sky *jupiterSky, tick int) {
	g := jupiterFrame(c, an)
	days := jupiterDays(st.pos, st.drift)
	// The showing's details come from st.seed: the sky only learns the seed on the first tick.
	lk := newJupiterLook(st.seed)
	drawBackdropStars(c, st.mix(1601), 0.0013)
	moons := jupiterMoonsAt(days, st.seed)

	// Moons behind the planet go first, so the disk hides them.
	for i := range moons {
		if moons[i].z < 0 {
			drawJupiterMoon(c, g, moons[i], days)
		}
	}

	// The planet, a cell at a time: every cell gets one cloud colour, and its dots are lit
	// or dark by the light falling there (limb darkening, the dawn terminator).
	sun := jupiterSun
	rx, ry := g.rj*1.15, g.rj*jupiterOblate
	minLat := 4.4 / ry * 180 / math.Pi // a cell, in degrees at the centre of the disk
	minLon := 2.2 / rx * 180 / math.Pi
	cellDeg := math.Max(minLat, minLon)
	scars := false
	if sky != nil {
		for _, im := range sky.impacts {
			if age := tick - im.tick; age >= jupiterPlume*2/3 && age <= jupiterScarTicks {
				scars = true
			}
		}
	}
	col0, col1 := int(g.cx-rx-1)>>1, int(g.cx+rx+1)>>1
	row0, row1 := int(g.cy-ry-1)>>2, int(g.cy+ry+1)>>2
	for row := row0; row <= row1; row++ {
		for col := col0; col <= col1; col++ {
			if col < 0 || row < 0 {
				continue
			}
			nx := (float64(col*2) + 0.5 - g.cx) / rx
			ny := (float64(row*4) + 1.5 - g.cy) / ry
			q := nx*nx + ny*ny
			if q > 1.35 {
				continue
			}
			if q > 0.995 { // a rim cell: sample just inside the edge
				k := math.Sqrt(0.995 / q)
				nx, ny, q = nx*k, ny*k, 0.995
			}
			nz := math.Sqrt(1 - q)
			lat := -math.Asin(ny) * 180 / math.Pi
			a := math.Atan2(nx, nz)
			mat := jupiterClouds(lat, a, days, minLat, minLon, &lk, sky, tick)
			light := nx*sun[0] + ny*sun[1] + nz*sun[2]
			bright := math.Pow(math.Max(light, 0), 0.7) * (0.55 + 0.45*nz)
			if bright < 0.42 && mat != matJupiterScar && mat != matJupiterScarHalo {
				mat = jupiterLimbTone(mat)
			}
			ink := jupiterInk(mat)
			dens := jupiterDensity(mat)
			c.use(mat)
			for dy := 0; dy < 4; dy++ {
				for dx := 0; dx < 2; dx++ {
					x, y := col*2+dx, row*4+dy
					px := (float64(x) - g.cx) / rx
					py := (float64(y) - g.cy) / ry
					pq := px*px + py*py
					if pq > 1 {
						continue
					}
					pz := math.Sqrt(1 - pq)
					pl := px*sun[0] + py*sun[1] + pz*sun[2]
					if pl <= 0 {
						c.clear(x, y) // the night side hides what's behind it
						continue
					}
					// Brightness as dot density: streaks in the clouds, a little limb
					// darkening (the outermost ring stays solid for a clean edge), and an
					// evenly dithered fade into the dawn terminator.
					if !dither(x, y, smoothstep(0, 0.24, pl)) {
						c.clear(x, y)
						continue
					}
					b := dens * (0.8 + 0.2*math.Sqrt(pz))
					if pq > 0.93 {
						b = math.Max(b, 0.9)
					}
					plat := -math.Asin(py) * 180 / math.Pi
					pu := wrapModF((math.Atan2(px, pz)-jupiterRotation(days, plat))/(2*math.Pi), 1)
					if scars && jupiterScar(plat, math.Atan2(px, pz)-jupiterRotation(days, 60), cellDeg, sky, tick) == scarCore {
						c.clear(x, y) // the scar's black heart, traced dot by dot
						continue
					}
					if mat == matJupiterGRS || mat == matJupiterGRSPale {
						// The Great Red Spot's oval, traced dot by dot.
						pu2 := wrapModF((math.Atan2(px, pz)-jupiterRotation(days, 60))/(2*math.Pi), 1)
						if plat > -28 && plat < -16 && jupiterGRSEllipse(pu2, plat, lk.grsLon) > 1.04 {
							c.clear(x, y)
							continue
						}
					}
					n := 0.6*jupiterNoise(pu*72, plat*0.62, 72, 1640) + 0.4*jupiterNoise(pu*160, plat*1.1, 160, 1641)
					if n < b+0.25*(b-0.5) {
						c.set(x, y, ink)
					} else {
						c.clear(x, y)
					}
				}
			}
		}
	}

	// Shadows of the moons: crisp black dots on the clouds.
	for _, v := range moons {
		if !v.shadow {
			continue
		}
		sx, sy := g.screen(v.sx, v.sy)
		r := math.Max(1.6, v.r*g.rj)
		ellipseDots(sx, sy, r*1.15+0.3, r+0.3, func(x, y int, _ float64) {
			if insideJupiter((float64(x)-g.cx)/rx, (float64(y)-g.cy)/g.rj) {
				c.clear(x, y)
			}
		})
	}
	for i := range moons {
		if moons[i].z >= 0 {
			drawJupiterMoon(c, g, moons[i], days)
		}
	}
	if sky != nil {
		for _, im := range sky.impacts {
			drawJupiterPlume(c, g, im, days, tick)
		}
	}
}

// ellipseDots calls fn for every dot inside an ellipse, with its normalised radius².
func ellipseDots(cx, cy, rx, ry float64, fn func(x, y int, q float64)) {
	for y := int(math.Floor(cy - ry)); y <= int(math.Ceil(cy+ry)); y++ {
		for x := int(math.Floor(cx - rx)); x <= int(math.Ceil(cx+rx)); x++ {
			dx, dy := (float64(x)-cx)/rx, (float64(y)-cy)/ry
			if q := dx*dx + dy*dy; q <= 1 {
				fn(x, y, q)
			}
		}
	}
}

// drawJupiterMoon draws a moon as a little lit globe, ringed in black where it crosses the
// bright clouds so it doesn't vanish against them; a moon in Jupiter's shadow is a dim ghost.
func drawJupiterMoon(c *dotCanvas, g jupiterGeom, v jupiterMoonView, days float64) {
	x, y := g.screen(v.x, v.y)
	r := math.Max(1.7, v.r*g.rj)
	rx, ry := r*1.15, r
	if v.transit {
		ellipseDots(x, y, rx+1.2, ry+1.1, func(px, py int, _ float64) { c.clear(px, py) })
	}
	sun := jupiterSun
	if v.eclipsed {
		c.use(matJupiterLimbBelt)
		ellipseDots(x, y, rx, ry, func(px, py int, q float64) {
			if dither(px, py, 0.3) {
				c.set(px, py, inkFar)
			}
		})
		return
	}
	c.use(v.m.mat)
	ellipseDots(x, y, rx, ry, func(px, py int, q float64) {
		nx, ny := (float64(px)-x)/rx, (float64(py)-y)/ry
		l := nx*sun[0] + ny*sun[1] + math.Sqrt(math.Max(0, 1-q))*sun[2]
		if l > 0 && dither(px, py, smoothstep(-0.05, 0.35, l)) {
			c.set(px, py, inkLight)
		}
	})
}

// drawJupiterPlume is an impact fireball: a flash at the limb, then a plume of hot debris
// flung up and outwards on ballistic arcs, rising over the limb and falling back onto the
// clouds — where the scar forms.
func drawJupiterPlume(c *dotCanvas, g jupiterGeom, im jupiterImpact, days float64, tick int) {
	age := float64(tick - im.tick)
	if age < 0 || age >= jupiterPlume {
		return
	}
	a := im.lon + jupiterRotation(days, 60) // the site's screen longitude
	cl, sl := math.Cos(im.lat), math.Sin(im.lat)
	ca, sa := math.Cos(a), math.Sin(a)
	site := [3]float64{cl * sa, -jupiterOblate * sl, cl * ca}
	up := [3]float64{cl * sa, -sl, cl * ca}
	east := [3]float64{ca, 0, -sa}
	north := [3]float64{-sl * sa, -cl, -sl * ca}
	visible := func(p [3]float64) bool {
		q := p[1] / jupiterOblate
		q = p[0]*p[0] + q*q
		return q >= 1 || p[2] > -0.02
	}

	// The bolide's flash, seen over the limb.
	if age < 6 {
		fx, fy := site[0], site[1]
		if n := math.Hypot(fx, fy/jupiterOblate); n > 0 && site[2] < 0 {
			fx, fy = fx/n*1.01, fy/n*1.01
		}
		x, y := g.screen(fx, fy)
		k := 1 - age/6
		c.use(matFlash)
		c.disc(x, y, 1.2+2.5*k, inkLight, nil)
		for i := 0; i < 4; i++ {
			ang := float64(i)*math.Pi/2 + 0.4
			l := (4 + 10*k) * g.rj / 50
			c.lineF(x, y, x+math.Cos(ang)*l*1.15, y+math.Sin(ang)*l, inkLight)
		}
	}

	// A bigger fragment throws a bigger plume (only a little bigger, so it stays in view).
	grow := 1 + float64(0.6*(im.size-1))

	// The fireball: a compact, white-hot ball climbing out of the atmosphere.
	if age < 18 {
		k := age / 18
		h := 0.28 * math.Sqrt(k) * grow
		rad := (0.03 + 0.08*k) * grow
		for i := 0; i < 110; i++ {
			ang := hash01(i, 1636^im.salt) * 2 * math.Pi
			rr := rad * math.Sqrt(hash01(i, 1637^im.salt))
			var p [3]float64
			for j := range p {
				p[j] = site[j] + up[j]*(h+rr*math.Sin(ang)) + north[j]*rr*math.Cos(ang)
			}
			if !visible(p) {
				continue
			}
			mat := matFlash
			if hash01(i, 1638^im.salt) < k {
				mat = matAstroSun
			}
			x, y := g.screen(p[0], p[1])
			c.use(mat)
			c.set(roundInt(x), roundInt(y), inkLight)
		}
	}

	// The plume: debris on ballistic arcs — the tallest launched first and fastest — mostly
	// thrown back along the path the fragment came in on, so it lands in a crescent.
	const flight = jupiterPlume - 6
	hmax := 0.56 * grow // radii (exaggerated, like the moons, so it reads)
	ps := im.salt
	for k := 0; k < 540; k++ {
		fr := 0.4 + 0.6*hash01(k, 1632^ps)
		T := flight * fr
		t0 := 6 * (1 - fr) * hash01(k, 1631^ps)
		tau := (age - t0) / T
		if tau < 0 || tau > 1 {
			continue
		}
		h := 4 * hmax * fr * fr * (0.4 + 0.6*hash01(k, 1633^ps)) * tau * (1 - tau)
		az := hash01(k, 1634^ps) * 2 * math.Pi
		if hash01(k, 1639^ps) < 0.65 {
			az = -1.3 + (hash01(k, 1634^ps)-0.5)*2
		}
		sp := 0.32 * fr * math.Sqrt(hash01(k, 1635^ps)) * tau * grow
		var p [3]float64
		for i := range p {
			p[i] = site[i] + up[i]*h + (east[i]*math.Cos(az)+north[i]*math.Sin(az))*sp
		}
		if !visible(p) {
			continue
		}
		mat, ink := matJupiterPlume, inkLight
		switch {
		case age < 8:
			mat = matFlash
		case age < 22 && tau < 0.5:
			mat = matAstroSun
		case tau > 0.8:
			mat, ink = matJupiterScarHalo, inkMid
		}
		x, y := g.screen(p[0], p[1])
		c.use(mat)
		c.set(roundInt(x), roundInt(y), ink)
	}
}

// impact drops a comet fragment onto Jupiter at the current time: just behind the morning
// (left-hand) limb, near SL9's latitude, so the plume rises over the edge and the scar then
// rotates into view. In a varied showing each fragment strikes a little north or south of
// the classic latitude and is bigger or smaller, and so are its plume and scar.
func (s *jupiterSky) impact(days float64, tick int) {
	lat := (jupiterImpactLat + float64(5*varyJitter(s.seed, 1652, tick)) + 5*(hash01(tick, 1610)-0.5)) * math.Pi / 180
	// The screen longitude a little behind the left-hand limb, in System II.
	a := -math.Pi/2 - 0.22 - 0.1*hash01(tick, 1609)
	lon := wrapModF(a-jupiterRotation(days, 60), 2*math.Pi)
	size := 1 + float64(0.3*varyJitter(s.seed, 1653, tick))
	salt := uint32(varyPick(s.seed, 1654, tick, 1<<30))
	s.impacts = append(s.impacts, jupiterImpact{lat: lat, lon: lon, tick: tick, size: size, salt: salt})
	if len(s.impacts) > jupiterMaxScars {
		s.impacts = s.impacts[len(s.impacts)-jupiterMaxScars:]
	}
}

// jupiterReadout reports what's happening: an impact, a shadow on the planet, a moon in
// front, eclipsed or hidden — or the date.
func jupiterReadout(pos, drift float64, sky *jupiterSky, tick int) string {
	if sky != nil {
		for _, im := range sky.impacts {
			if age := tick - im.tick; age >= 0 && age < jupiterPlume {
				return "impact!"
			}
		}
	}
	days := jupiterDays(pos, drift)
	var seed uint32
	if sky != nil {
		seed = sky.seed
	}
	var shadow, transit, eclipse, hidden string
	for _, v := range jupiterMoonsAt(days, seed) {
		name := v.m.name
		if v.shadow && shadow == "" {
			shadow = name + "'s shadow on Jupiter"
		}
		if v.transit && transit == "" {
			transit = name + " crossing Jupiter"
		}
		if v.eclipsed && !v.hidden && eclipse == "" {
			eclipse = name + " eclipsed"
		}
		if v.hidden && hidden == "" {
			hidden = name + " behind Jupiter"
		}
	}
	for _, s := range []string{shadow, transit, eclipse, hidden} {
		if s != "" {
			return s
		}
	}
	return fmt.Sprintf("day %.1f", days)
}
