package tui

import (
	"fmt"
	"math"
	"sync"
	"sync/atomic"
)

// ---------------------------------------------------------------------------------------
// /pixel nebula: a star nursery — dark pillars of dust rising from the bottom of the screen,
// their tips lit into glowing orange and magenta rims by a hot cluster up and to the right,
// all wrapped in drifting teal gas. Newborn stars switch on inside the pillars as you type
// (one every few dozen keystrokes, with a little flash), and Enter sets off a supernova whose
// shock rolls out through the gas.

const (
	nebulaIgniteDots = 160.0 // typing per newborn star
	nebulaIdleRate   = 3.0
	nebulaKeepStars  = 28
)

type nebulaPillar struct {
	x, width, height, lean float64
}

func nebulaPillars(c *dotCanvas, an spaceAnchor) ([]nebulaPillar, float64, float64) {
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, _, size := astroCentre(c, an)
	H := bottom - top
	return []nebulaPillar{
		{x: cx - size*0.95, width: size * 0.34, height: H * 0.74, lean: 0.16},
		{x: cx - size*0.05, width: size * 0.26, height: H * 0.52, lean: 0.1},
		{x: cx + size*0.85, width: size * 0.21, height: H * 0.6, lean: -0.06},
	}, top, bottom
}

// row is pillar p's centre line and half-width at height rise above the floor (ok=false
// above its head).
func (p nebulaPillar) row(rise float64) (mid, hw float64, ok bool) {
	if rise < 0 || rise > p.height+p.width {
		return 0, 0, false
	}
	f := math.Min(1, rise/p.height)
	mid = p.x + rise*p.lean + 8*(noise1(rise*0.04+p.x, 1301)-0.5)
	// A broad base tapering up the column, ragged edges, and a swollen head.
	hw = p.width * (1.35 - 0.8*f) * (0.7 + 0.6*noise1(rise*0.09+p.x*0.3, 1302))
	if f > 0.8 {
		hw = math.Max(hw, p.width*0.62*math.Sin((f-0.8)/0.2*math.Pi/2+0.4))
	}
	if rise > p.height {
		k := (rise - p.height) / (p.width * 0.75)
		hw = p.width * 0.62 * math.Sqrt(math.Max(0, 1-k*k))
	}
	hw += 2.5 * (noise1(rise*0.35, 1317) - 0.5)
	return mid, hw, true
}

func drawNebulaField(c *dotCanvas, an spaceAnchor, st ambientState) {
	pillars, top, bottom := nebulaPillars(c, an)
	t := st.pos + st.drift*nebulaIdleRate
	flow := t * 0.0015
	cx, _, size := astroCentre(c, an)
	// The ionising cluster, up and to the right.
	lx, ly := cx+size*1.3, top+(bottom-top)*0.12

	drawBackdropStars(c, 1303, 0.0012)

	// Supernova shock (Enter): the radius it has reached, to light the gas it passes.
	shockX, shockY, shockR := 0.0, 0.0, -1.0
	if st.event > 0 {
		shockX = cx + size*(hash01(int(st.eventPos), 1304)-0.5)*2
		shockY = top + (bottom-top)*(0.2+0.5*hash01(int(st.eventPos), 1305))
		shockR = 2 + st.eventPhase()*size*1.8
	}

	gas := newNoiseGrid(c.w, c.h, func(x, y float64) float64 {
		return noise2(x*0.025+flow, y*0.04, 1308)*0.7 + noise2(x*0.07-flow, y*0.09, 1309)*0.3
	})
	type pillarRow struct {
		mid, hw float64
		ok      bool
	}
	rows := make([]pillarRow, len(pillars))
	for y := int(top); y <= int(bottom); y++ {
		fy := float64(y)
		for i, p := range pillars {
			mid, hw, ok := p.row(bottom - fy)
			rows[i] = pillarRow{mid, hw, ok}
		}
		for x := 0; x < c.w; x++ {
			fx := float64(x)
			h := hash01(x*7919+y*31, 1306)
			inside, lit := -1.0, false
			for i, p := range pillars {
				if !rows[i].ok {
					continue
				}
				ragged := (hash01(x*131+y*977, 1318) - 0.5) * 1.4
				if e := rows[i].hw + ragged - math.Abs(fx-rows[i].mid); e > inside {
					inside = e
					// The rim faces the cluster: up and to the right.
					lit = fx > p.x+(bottom-fy)*p.lean-1 || bottom-fy > p.height*0.85
				}
			}
			switch {
			case inside > 0 && inside < 2.2 && lit:
				if h < 0.75 {
					if noise2(fx*0.08, fy*0.08+flow, 1307) > 0.5 {
						c.use(matNebulaOrange)
					} else {
						c.use(matNebulaMagenta)
					}
					c.set(x, y, inkNear)
				}
			case inside > 0:
				if h < 0.22 {
					c.use(matNebulaDust)
					c.set(x, y, inkFar)
				}
			default:
				// Glowing gas: brightest towards the cluster, in drifting wisps.
				if h > 0.9 && shockR < 0 {
					continue // never dense enough to draw here
				}
				g := gas.at(x, y)
				near := 1 - math.Min(1, math.Hypot(fx-lx, (fy-ly)*1.6)/(size*4))
				dens := (g - 0.5) * 1.5 * (0.25 + 0.95*near)
				if shockR > 0 && math.Abs(math.Hypot((fx-shockX)/1.2, fy-shockY)-shockR) < 3 {
					dens += 0.5
				}
				if h > dens {
					continue
				}
				mat, ink := matNebulaTeal, inkFar
				if g > 0.72 {
					ink = inkMid
				}
				if near > 0.6 && g > 0.6 {
					mat = matNebulaMagenta
				}
				c.use(mat)
				c.set(x, y, ink)
			}
		}
	}

	// The cluster that lights it all.
	c.use(matPulsarCore)
	for k := 0; k < 14; k++ {
		sx := lx + (hash01(k, 1310)-0.5)*size*0.6
		sy := ly + (hash01(k, 1311)-0.5)*size*0.3
		c.set(roundInt(sx), roundInt(sy), inkLight)
		if k < 4 {
			c.set(roundInt(sx)-1, roundInt(sy), inkNear)
			c.set(roundInt(sx)+1, roundInt(sy), inkNear)
			c.set(roundInt(sx), roundInt(sy)-1, inkNear)
			c.set(roundInt(sx), roundInt(sy)+1, inkNear)
		}
	}

	// Newborn stars inside the pillars: one switches on every nebulaIgniteDots of typing.
	born := int(t / nebulaIgniteDots)
	for k := max(0, born-nebulaKeepStars); k <= born; k++ {
		p := pillars[int(hash01(k, 1312)*float64(len(pillars)))%len(pillars)]
		rise := p.height * (0.35 + 0.6*hash01(k, 1313))
		sx := p.x + rise*p.lean + (hash01(k, 1314)-0.5)*p.width*0.8
		sy := bottom - rise
		age := t - float64(k)*nebulaIgniteDots
		c.use(matPulsarCore)
		if age < 40 { // ignition: a flash with spikes
			f := 1 - age/40
			c.set(roundInt(sx), roundInt(sy), inkLight)
			for _, d := range [][2]float64{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				for s := 1.0; s < 2+6*f; s++ {
					c.set(roundInt(sx+d[0]*s*1.4), roundInt(sy+d[1]*s), inkNear)
				}
			}
			continue
		}
		ink := inkNear
		if hash01(k, uint32(1315+int(t/12)%7)) > 0.75 {
			ink = inkLight // twinkle
		}
		c.set(roundInt(sx), roundInt(sy), inkLight)
		for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			c.set(roundInt(sx)+d[0], roundInt(sy)+d[1], ink)
		}
	}

	// The supernova itself.
	if shockR > 0 {
		p := st.eventPhase()
		c.use(matFlash)
		c.disc(shockX, shockY, 1+4*math.Sin(p*math.Pi), inkLight, nil)
		c.use(matNebulaMagenta)
		for a := 0.0; a < 2*math.Pi; a += 1.1 / shockR {
			if hash01(int(a*100), 1316) < 0.2 {
				continue
			}
			c.set(roundInt(shockX+math.Cos(a)*shockR*1.2), roundInt(shockY+math.Sin(a)*shockR), inkNear)
		}
	}
}

func nebulaReadout(pos, drift float64, event bool) string {
	if event {
		return "supernova!"
	}
	born := int((pos+drift*nebulaIdleRate)/nebulaIgniteDots) + 1
	if born == 1 {
		return "1 star born"
	}
	return fmt.Sprintf("%d stars born", born)
}

// ---------------------------------------------------------------------------------------
// /pixel collision: two spiral galaxies falling together, simulated as a restricted N-body
// problem in the manner of Toomre & Toomre (1972): two softened point masses on a parabolic
// encounter, each carrying a disk of test-particle stars (one disk in the orbit plane, one
// tilted), with a touch of dynamical friction so the cores sink together. The first pass
// flings out long tidal tails and a bridge; the cores swing back, merge, and the tails fall
// back and fade before the next encounter begins. The run is computed once and played back:
// typing is time (about 2 billion years), Enter sets off a starburst.

const (
	collideCycleDots = 1700.0
	collideIdleRate  = 5.0
	collideFadeIn    = 0.04 // share of the cycle fading in from nothing
	collideHold      = 0.12 // share of the cycle the merged remnant lingers and fades
	collideMyrPerT   = 48.0 // Myr per simulation time unit (readout)
)

const (
	collideDrag  = 0.15 // dynamical friction strength: first pass, swing out, merge on the return
	collideDragW = 1.5  // … and how close (squared separation) it reaches
)

type collideRun struct {
	frames    [][]float32 // per snapshot: projected x, y for every body (cores first)
	inner     []bool      // particle started in the inner disk
	galaxy    []uint8     // which galaxy a particle belongs to
	sep       []float32   // core separation per snapshot
	dtFrame   float64     // simulation time per snapshot
	firstPass int         // snapshot of the first closest approach
	merged    int         // snapshot from which the cores stay together
}

var (
	collideOnce  sync.Once
	collideKick  sync.Once
	collideReady atomic.Pointer[collideRun]
)

// collisionRun returns the simulation, running it (~50 ms, once) if it hasn't been yet.
func collisionRun() *collideRun {
	collideOnce.Do(func() { collideReady.Store(simulateCollision()) })
	return collideReady.Load()
}

// collisionRunReady returns the simulation if it's done, otherwise starts it in the
// background and returns nil — so the first frame never stalls the UI.
func collisionRunReady() *collideRun {
	if r := collideReady.Load(); r != nil {
		return r
	}
	collideKick.Do(func() { go collisionRun() })
	return nil
}

func simulateCollision() *collideRun {
	const (
		eps2  = 0.06
		dt    = 0.01
		steps = 4600
		every = 12
		mass  = 1.0
	)
	type v3 struct{ x, y, z float64 }
	add := func(a, b v3, k float64) v3 { return v3{a.x + b.x*k, a.y + b.y*k, a.z + b.z*k} }
	// Cores on a parabolic orbit (relative μ = 2), pericentre q.
	r0, q := 5.5, 1.0
	vrel := math.Sqrt(2 * 2 / r0)
	vt := math.Sqrt(2*2*q) / r0
	vr := -math.Sqrt(vrel*vrel - vt*vt)
	core := [2]v3{{-r0 / 2, 0, 0}, {r0 / 2, 0, 0}}
	cvel := [2]v3{{-vr / 2, -vt / 2, 0}, {vr / 2, vt / 2, 0}}

	var pos, vel []v3
	var inner []bool
	var galaxy []uint8
	disk := func(g int, normalTilt float64) {
		// Disk plane basis: e1, e2 with e1 × e2 = normal (prograde = counter-clockwise).
		e1 := v3{1, 0, 0}
		e2 := v3{0, math.Cos(normalTilt), math.Sin(normalTilt)}
		for i := 0; i < 14; i++ {
			r := 0.25 + 0.1*float64(i)
			n := int(18 + 40*r)
			vc := math.Sqrt(mass * r * r / math.Pow(r*r+eps2, 1.5))
			for k := 0; k < n; k++ {
				a := 2*math.Pi*float64(k)/float64(n) + hash01(i*97+k, uint32(1401+g))*0.5
				ca, sa := math.Cos(a), math.Sin(a)
				p := add(add(core[g], e1, r*ca), e2, r*sa)
				v := add(add(cvel[g], e1, -vc*sa), e2, vc*ca)
				pos = append(pos, p)
				vel = append(vel, v)
				inner = append(inner, r < 0.55)
				galaxy = append(galaxy, uint8(g))
			}
		}
	}
	disk(0, 0)            // in the orbit plane: the classic long tails
	disk(1, math.Pi*0.33) // tilted 60°

	accel := func(p v3) v3 {
		var a v3
		for g := 0; g < 2; g++ {
			dx, dy, dz := core[g].x-p.x, core[g].y-p.y, core[g].z-p.z
			d2 := dx*dx + dy*dy + dz*dz + eps2
			inv := mass / (d2 * math.Sqrt(d2))
			a.x += dx * inv
			a.y += dy * inv
			a.z += dz * inv
		}
		return a
	}
	coreAccel := func() [2]v3 {
		dx, dy, dz := core[1].x-core[0].x, core[1].y-core[0].y, core[1].z-core[0].z
		d2 := dx*dx + dy*dy + dz*dz
		inv := mass / ((d2 + eps2) * math.Sqrt(d2+eps2))
		// Dynamical friction: a drag on each core's velocity that bites when they're close.
		drag := collideDrag * math.Exp(-d2/collideDragW)
		return [2]v3{
			{dx*inv - drag*cvel[0].x, dy*inv - drag*cvel[0].y, dz*inv - drag*cvel[0].z},
			{-dx*inv - drag*cvel[1].x, -dy*inv - drag*cvel[1].y, -dz*inv - drag*cvel[1].z},
		}
	}
	// View: tip the orbit plane away from us and turn it a little.
	inc, rot := 1.0, -0.35
	ci, si, cr, sr := math.Cos(inc), math.Sin(inc), math.Cos(rot), math.Sin(rot)
	project := func(p v3) (float32, float32) {
		x, y := p.x*cr-p.y*sr, p.x*sr+p.y*cr
		y, _ = y*ci-p.z*si, y*si+p.z*ci
		return float32(x), float32(-y)
	}
	run := &collideRun{inner: inner, galaxy: galaxy, dtFrame: dt * every, merged: -1}
	snap := func() {
		f := make([]float32, 0, 2*(len(pos)+2))
		for g := 0; g < 2; g++ {
			x, y := project(core[g])
			f = append(f, x, y)
		}
		for _, p := range pos {
			x, y := project(p)
			f = append(f, x, y)
		}
		run.frames = append(run.frames, f)
		d := math.Sqrt(math.Pow(core[1].x-core[0].x, 2) + math.Pow(core[1].y-core[0].y, 2) + math.Pow(core[1].z-core[0].z, 2))
		run.sep = append(run.sep, float32(d))
	}
	snap()
	ca := coreAccel()
	for s := 1; s <= steps; s++ {
		// Leapfrog: kick, drift, kick.
		for g := 0; g < 2; g++ {
			cvel[g] = add(cvel[g], ca[g], dt/2)
		}
		for i := range pos {
			vel[i] = add(vel[i], accel(pos[i]), dt/2)
		}
		for g := 0; g < 2; g++ {
			core[g] = add(core[g], cvel[g], dt)
		}
		for i := range pos {
			pos[i] = add(pos[i], vel[i], dt)
		}
		ca = coreAccel()
		for g := 0; g < 2; g++ {
			cvel[g] = add(cvel[g], ca[g], dt/2)
		}
		for i := range pos {
			vel[i] = add(vel[i], accel(pos[i]), dt/2)
		}
		if s%every == 0 {
			snap()
		}
	}
	// Key moments: the first closest approach, and when the cores settle together.
	for i := 1; i < len(run.sep)-1; i++ {
		if run.sep[i] < run.sep[i-1] && run.sep[i] <= run.sep[i+1] {
			run.firstPass = i
			break
		}
	}
	for i := len(run.sep) - 1; i >= 0 && run.sep[i] < 0.3; i-- {
		run.merged = i
	}
	return run
}

// collideFrame maps time to a (fractional) snapshot index, and how visible the scene is
// (fading in at the start of a cycle, out at the end).
func collideFrame(pos, drift float64, n int) (f float64, vis float64) {
	t := (pos + drift*collideIdleRate) / collideCycleDots
	u := t - math.Floor(t)
	play := 1 - collideHold
	vis = 1
	if u < collideFadeIn {
		vis = u / collideFadeIn
	}
	if u > play {
		vis = 1 - (u-play)/collideHold
		u = play
	}
	return u / play * float64(n-1), vis
}

func drawCollisionField(c *dotCanvas, an spaceAnchor, st ambientState) {
	run := collisionRunReady()
	if run == nil {
		drawBackdropStars(c, 1402, 0.0014) // the simulation is still being computed
		return
	}
	cx, cy, size := astroCentre(c, an)
	scale := size * 0.5
	f, vis := collideFrame(st.pos, st.drift, len(run.frames))
	i0 := int(f)
	i1 := min(i0+1, len(run.frames)-1)
	k := f - float64(i0)
	a, b := run.frames[i0], run.frames[i1]
	at := func(j int) (float64, float64) {
		x := float64(a[2*j])*(1-k) + float64(b[2*j])*k
		y := float64(a[2*j+1])*(1-k) + float64(b[2*j+1])*k
		return cx + x*scale*1.15, cy + y*scale
	}
	sep := float64(run.sep[i0])

	drawBackdropStars(c, 1402, 0.0014)

	// Stars.
	c0x, c0y := at(0)
	c1x, c1y := at(1)
	for j := 2; j < len(a)/2; j++ {
		p := j - 2
		if hash01(p, 1403) > vis {
			continue
		}
		x, y := at(j)
		mat, ink := matGalaxyArm, inkMid
		if run.galaxy[p] == 1 {
			mat = matCollideB
		}
		if run.inner[p] {
			mat, ink = matGalaxyCore, inkNear
		}
		// Far out in the tails: fainter.
		d := math.Min(math.Hypot(x-c0x, y-c0y), math.Hypot(x-c1x, y-c1y)) / scale
		if d > 2.2 && !run.inner[p] && (d > 5 || hash01(p, 1404) < 0.3) {
			ink = inkFar
		}
		// Starburst: young pink clusters light up where the gas is squeezed near the cores.
		if sep < 1.4 && d < 0.6 && hash01(p, 1405) < 0.3 {
			mat, ink = matKilonova, inkNear
		}
		c.use(mat)
		c.set(roundInt(x), roundInt(y), ink)
	}
	// The two cores: bright bulges.
	for g := 0; g < 2; g++ {
		x, y := at(g)
		c.use(matGalaxyCore)
		c.disc(x, y, 3*vis+0.5, inkMid, func(px, py int) bool { return (px+py)%2 == 0 })
		c.disc(x, y, 1.2*vis+0.3, inkLight, nil)
	}
	// Enter: a starburst flash in one of the cores.
	if st.event > 0 {
		p := st.eventPhase()
		x, y := at(int(hash01(int(st.eventPos), 1406) * 2))
		c.use(matKilonova)
		c.disc(x, y, 2+6*math.Sin(p*math.Pi), inkLight, func(px, py int) bool { return (px*3+py)%2 == 0 })
		r := 3 + p*size*0.8
		for ang := 0.0; ang < 2*math.Pi; ang += 1.2 / r {
			c.set(roundInt(x+math.Cos(ang)*r*1.2), roundInt(y+math.Sin(ang)*r*0.8), inkMid)
		}
	}
}

func collisionReadout(pos, drift float64) string {
	run := collisionRunReady()
	if run == nil {
		return "approaching"
	}
	f, vis := collideFrame(pos, drift, len(run.frames))
	i := int(f)
	myr := f * run.dtFrame * collideMyrPerT
	switch {
	case vis < 1 && i >= len(run.frames)-1:
		return "merged · fading"
	case run.merged >= 0 && i >= run.merged:
		return fmt.Sprintf("merged · %.1f Gyr", myr/1000)
	case i > run.firstPass:
		return fmt.Sprintf("tidal tails · %.0f Myr", myr)
	}
	return fmt.Sprintf("approaching · %.0f Myr", myr)
}

// ---------------------------------------------------------------------------------------
// /pixel transit: a planet hunter's view. A big limb-darkened star with three planets on
// nearly edge-on orbits; each time one crosses the star its silhouette dims it, and the light
// curve along the bottom — a live brightness trace, scrolling as time passes — dips. Typing
// is time; Enter is a stellar flare: a prominence on the limb and a spike in the light curve.

const (
	transitIdleRate = 4.0
	transitWindow   = 2600.0 // time shown across the light curve (dots of typing)
)

type transitPlanet struct {
	period, radius, impact, orbit, phase float64 // dots; dots; × star radius; × star radius; 0..1
}

var transitPlanets = []transitPlanet{
	{period: 700, radius: 0.13, impact: 0.15, orbit: 3.0, phase: 0.1},
	{period: 1330, radius: 0.08, impact: -0.45, orbit: 4.6, phase: 0.62},
	{period: 2080, radius: 0.17, impact: 0.58, orbit: 6.2, phase: 0.35},
}

type transitGeom struct {
	cx, cy, rs                float64
	gx0, gx1, gy, gamp, groom float64 // light-curve plot: x range, baseline, dip scale, room below
}

func transitFrame(c *dotCanvas, an spaceAnchor) transitGeom {
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, _, size := astroCentre(c, an)
	H := bottom - top
	rs := clampF(math.Min(size*0.55, H*0.2), 10, 46)
	w := float64(c.w)
	gx1 := math.Min(w-4, cx+size*1.6)
	gx0 := math.Max(4, gx1-size*3.4)
	// The light curve's dips hang below its baseline: leave room for the deepest above the
	// chat's bottom edge (anything lower isn't drawn).
	// (Room for 30% more than the deepest single dip, for two planets crossing at once.)
	gamp := H * 0.13
	groom := gamp * 1.3
	return transitGeom{cx: cx, cy: top + H*0.36, rs: rs, gx0: gx0, gx1: gx1, gy: bottom - 3 - groom, gamp: gamp, groom: groom}
}

// planetAt is where planet p is at time t, relative to the star centre in star radii
// (z > 0: in front of the star).
func (p transitPlanet) at(t float64) (x, y, z float64) {
	th := 2*math.Pi*(t/p.period+p.phase) + math.Pi/2
	return math.Cos(th) * p.orbit, p.impact * math.Sin(th), math.Sin(th)
}

// limb is the star's relative brightness at fraction r of its radius (limb darkening).
func transitLimb(r float64) float64 {
	return 1 - 0.6*(1-math.Sqrt(math.Max(0, 1-r*r)))
}

// transitFlux is the star's total brightness at time t (1 = no planet in front), and how
// many planets are crossing.
func transitFlux(t float64) (float64, int) {
	flux, crossing := 1.0, 0
	for _, p := range transitPlanets {
		x, y, z := p.at(t)
		if z <= 0 {
			continue
		}
		d := math.Hypot(x, y)
		if d >= 1+p.radius {
			continue
		}
		cover := 1.0
		if d > 1-p.radius {
			cover = (1 + p.radius - d) / (2 * p.radius) // partly on the limb
		}
		flux -= p.radius * p.radius * cover * transitLimb(math.Min(d, 1)) / 0.8
		crossing++
	}
	return flux, crossing
}

func drawTransitField(c *dotCanvas, an spaceAnchor, st ambientState) {
	g := transitFrame(c, an)
	t := st.pos + st.drift*transitIdleRate
	drawBackdropStars(c, 1501, 0.0013)

	// Orbits: thin, nearly edge-on ellipses.
	c.use(matWarpFar)
	for _, p := range transitPlanets {
		for a := 0.0; a < 2*math.Pi; a += 0.02 {
			x := g.cx + math.Cos(a)*p.orbit*g.rs*1.15
			y := g.cy + math.Sin(a)*p.impact*g.rs
			if math.Hypot((x-g.cx)/1.15, y-g.cy) < g.rs+1 || int(a*50)%3 != 0 {
				continue
			}
			c.set(roundInt(x), roundInt(y), inkFar)
		}
	}
	// Planets behind the star first.
	planet := func(p transitPlanet, front bool) {
		x, y, z := p.at(t)
		if (z > 0) != front {
			return
		}
		px, py := g.cx+x*g.rs*1.15, g.cy+y*g.rs
		pr := math.Max(1, p.radius*g.rs)
		if !front && math.Hypot(x, y) < 1 {
			return // hidden behind the star
		}
		if front && math.Hypot(x, y) < 1+p.radius {
			return // drawn as a silhouette on the star below
		}
		c.use(matWarpMid)
		c.disc(px, py, pr, inkMid, nil)
	}
	for _, p := range transitPlanets {
		planet(p, false)
	}

	// The star: limb-darkened, with a couple of slowly turning spots.
	spin := t * 0.0008
	for y := int(g.cy - g.rs - 1); y <= int(g.cy+g.rs+1); y++ {
		for x := int(g.cx - g.rs*1.15 - 1); x <= int(g.cx+g.rs*1.15+1); x++ {
			dx, dy := (float64(x)-g.cx)/1.15/g.rs, (float64(y)-g.cy)/g.rs
			r := math.Hypot(dx, dy)
			if r > 1 {
				continue
			}
			// Silhouettes of planets in transit.
			hole := false
			for _, p := range transitPlanets {
				px, py, pz := p.at(t)
				if pz > 0 && math.Hypot(dx-px, dy-py) < p.radius {
					hole = true
				}
			}
			if hole {
				continue
			}
			lon := math.Asin(clampF(dx/math.Sqrt(math.Max(1e-6, 1-dy*dy)), -1, 1)) + spin
			if noise2(lon*7, dy*8, 1502) > 0.91 && r < 0.85 {
				continue // starspots
			}
			b := transitLimb(r)
			ink, mat := inkMid, matStarLimb
			switch {
			case b > 0.85 && hash01(x*977+y+int(t/40), 1506) > 0.1: // granulation shimmer
				ink, mat = inkLight, matStarSurface
			case b > 0.6:
				ink, mat = inkNear, matStarSurface
			}
			if b < 0.6 && hash01(x*131+y, 1503) > 0.8 {
				continue
			}
			c.use(mat)
			c.set(x, y, ink)
		}
	}
	for _, p := range transitPlanets {
		planet(p, true)
	}

	// Enter: a flare — a prominence loop off the limb.
	flare := 0.0
	if st.event > 0 {
		p := st.eventPhase()
		flare = math.Sin(p * math.Pi)
		// Off to one side of the limb (upper left or upper right), never dead centre.
		base := 0.35 + hash01(int(st.eventPos), 1504)*0.7
		if hash01(int(st.eventPos), 1507) < 0.5 {
			base = math.Pi - base
		}
		// A prominence: a few glowing loops of plasma arching off the limb, a bright footpoint.
		for l := 0; l < 3; l++ {
			rr := (0.1 + 0.3*flare) * (1 - 0.22*float64(l))
			width := 0.5 - 0.1*float64(l)
			ink := inkNear
			if l == 0 {
				ink = inkLight
			}
			c.use(matStarSurface)
			for a := 0.0; a <= math.Pi; a += 0.04 {
				// Ragged, leaning plasma rather than a neat arch.
				lift := rr * math.Sin(a) * (0.8 + 0.5*noise1(a*4+float64(l)*3+flare*2, 1508))
				lean := rr * 0.35 * math.Sin(a) * math.Sin(a)
				ox := math.Cos(base)*(1+lift) + math.Sin(base)*(rr*math.Cos(a)*width+lean)
				oy := math.Sin(base)*(1+lift) - math.Cos(base)*(rr*math.Cos(a)*width+lean)
				if hash01(int(a*100)+l*977, 1505) < 0.15 {
					continue
				}
				c.set(roundInt(g.cx+ox*g.rs*1.15), roundInt(g.cy-oy*g.rs), ink)
			}
		}
		c.use(matFlash)
		c.disc(g.cx+math.Cos(base)*g.rs*1.15, g.cy-math.Sin(base)*g.rs, 1.5+2*flare, inkLight, nil)
	}

	// The light curve: brightness over the last transitWindow of time, newest on the right.
	c.use(matWarpFar)
	for x := g.gx0; x <= g.gx1; x += 3 {
		c.set(roundInt(x), roundInt(g.gy), inkFar)
	}
	maxDip := 0.0
	for _, p := range transitPlanets {
		maxDip = math.Max(maxDip, p.radius*p.radius/0.8)
	}
	c.use(matLightCurve)
	prevY := math.NaN()
	for x := g.gx0; x <= g.gx1; x++ {
		tt := t - (g.gx1-x)/(g.gx1-g.gx0)*transitWindow
		flux, _ := transitFlux(tt)
		y := math.Min(g.gy-1+(1-flux)/maxDip*g.gamp, g.gy-1+g.groom)
		if x > g.gx1-3 {
			y -= flare * g.gamp * 0.8 // the flare's spike, right now
		}
		if !math.IsNaN(prevY) && math.Abs(y-prevY) > 1 {
			c.lineF(x-1, prevY, x, y, inkNear)
		} else {
			c.set(roundInt(x), roundInt(y), inkNear)
		}
		prevY = y
	}
	c.use(matFlash)
	c.disc(g.gx1, prevY, 1.2, inkLight, nil) // "now"
}

func transitReadout(pos, drift, vel float64) string {
	t := pos + drift*transitIdleRate
	flux, crossing := transitFlux(t)
	if crossing > 0 {
		if (1-flux)*100 < 0.005 {
			return "transit · ingress"
		}
		return fmt.Sprintf("transit · −%.2f%%", (1-flux)*100)
	}
	// The next transit: step forward until a planet starts crossing.
	next := 0.0
	for dt := 4.0; dt < 2400; dt += 4 {
		if _, n := transitFlux(t + dt); n > 0 {
			next = dt
			break
		}
	}
	perSec := (vel + warpIdleDrift*transitIdleRate) / 0.12
	secs := int(next / perSec)
	switch {
	case next == 0 || secs > 99*60:
		return "3 planets"
	case secs < 1:
		return "3 planets · transit imminent"
	}
	return fmt.Sprintf("3 planets · next transit %d:%02d", secs/60, secs%60)
}
