package pixel

import (
	"fmt"
	"math"
	"sort"
	"sync"
	"sync/atomic"
)

// ---------------------------------------------------------------------------------------
// /pixel nebula: a star nursery — dark pillars of dust rising from the bottom of the screen,
// their tips lit into glowing orange and magenta rims by a hot cluster up and to the right,
// all wrapped in drifting teal gas. New stars switch on inside the pillars as you type (one
// every few dozen keystrokes, with a little flash), each with a mass: most are small and warm
// and shine on, but about one in three is a massive blue star that burns out within a few
// more births and explodes — a flash, a shock that lights up the gas and the pillar rims as
// it rolls past, then a faint glowing remnant around the neutron star left behind. Enter
// detonates the most massive star alive (with none, one of the cluster's giants goes).

const (
	nebulaIgniteDots   = 160.0 // nebula time per newborn star (dots of typing)
	nebulaIdleRate     = 3.0
	nebulaKeepStars    = 60  // births drawn (older small stars have drifted out of the nursery)
	nebulaMassiveShare = 0.3 // share of newborns massive enough to end as supernovae
	nebulaIgniteTicks  = 14  // a newborn's ignition flash (~1.7 s)
	nebulaBlastTicks   = 34  // a supernova's flash and shock (~4 s); then the remnant
	nebulaRemnants     = 4   // remnants kept glowing
	nebulaGiants       = 4   // the cluster's giants, which can go when no pillar star can
	nebulaGiantAway    = 20 * nebulaBlastTicks
)

// nebulaStar is star k's life, fixed at its birth (nebula time, in dots).
type nebulaStar struct {
	massive    bool
	mass       float64 // solar masses
	born, dies float64 // dies is +Inf for small stars: they outlive any nursery
}

func nebulaStarAt(k int) nebulaStar {
	s := nebulaStar{born: float64(k) * nebulaIgniteDots, dies: math.Inf(1)}
	if k == 0 || hash01(k, 1320) < nebulaMassiveShare {
		s.massive = true
		s.mass = 8 + 32*hash01(k, 1321)
		// The heavier, the shorter the life: from ~12 births' worth down to ~4.
		s.dies = s.born + nebulaIgniteDots*(12-8*(s.mass-8)/32)
	} else {
		s.mass = 0.3 + 1.7*hash01(k, 1322)
	}
	return s
}

// nebulaSky is the nebula's memory, kept on the Model: the tick each star ignited and each
// supernova went off — so a star blown up with Enter stays gone, and flashes and shocks play
// out in real time however fast you type. Keys ≥ 0 are pillar stars; −1−n is cluster giant n.
type nebulaSky struct {
	seed     uint32 // Motion.Seed, for variety (variety.go)
	births   map[int]int
	blasts   map[int]int
	killed   map[int]bool // pillar stars set off early with Enter
	giants   int          // cluster giants set off with Enter
	lastTick int
}

// advance records births and natural deaths up to nebula time t at this tick. Opening the
// scene (or coming back to it) marks whatever already happened as long past: no flashes.
func (s *nebulaSky) advance(t float64, tick int) {
	if s.births == nil {
		s.births, s.blasts, s.killed = map[int]int{}, map[int]int{}, map[int]bool{}
	}
	fresh := tick-s.lastTick > 2
	s.lastTick = tick
	at := tick
	if fresh {
		at = tick - 10*nebulaBlastTicks
	}
	born := int(t / nebulaIgniteDots)
	for k := max(0, born-nebulaKeepStars); k <= born; k++ {
		if _, ok := s.births[k]; !ok {
			s.births[k] = at
		}
		if _, gone := s.blasts[k]; !gone && t >= nebulaStarAt(k).dies {
			s.blasts[k] = at
		}
	}
	for k := range s.births { // stars that have left the nursery
		if k < born-nebulaKeepStars {
			delete(s.births, k)
			delete(s.blasts, k)
		}
	}
	for k, when := range s.blasts { // a giant's place in the cluster fills again
		if k < 0 && tick-when > nebulaGiantAway {
			delete(s.blasts, k)
		}
	}
}

// detonate sets off the most massive star alive at nebula time t (Enter); with none, one of
// the cluster's giants goes. Reports whether anything exploded.
func (s *nebulaSky) detonate(t float64, tick int) bool {
	s.advance(t, tick)
	born := int(t / nebulaIgniteDots)
	best, bestMass := 0, 0.0
	for k := max(0, born-nebulaKeepStars); k <= born; k++ {
		st := nebulaStarAt(k)
		if _, gone := s.blasts[k]; gone || !st.massive || t >= st.dies {
			continue
		}
		if st.mass > bestMass {
			best, bestMass = k, st.mass
		}
	}
	if bestMass > 0 {
		s.blasts[best] = tick
		s.killed[best] = true
		return true
	}
	for n := 0; n < nebulaGiants; n++ {
		g := -1 - (s.giants+n)%nebulaGiants
		if _, gone := s.blasts[g]; !gone {
			s.blasts[g] = tick
			s.giants++
			return true
		}
	}
	return false
}

// supernovae counts every explosion so far: natural deaths plus those set off with Enter.
func (s *nebulaSky) supernovae(t float64) int {
	n := 0
	if s != nil {
		n = len(s.killed) + s.giants
	}
	for k := 0; k <= int(t/nebulaIgniteDots); k++ {
		if st := nebulaStarAt(k); st.massive && t >= st.dies && (s == nil || !s.killed[k]) {
			n++
		}
	}
	return n
}

// exploding reports a supernova in its first moments (for the readout).
func (s *nebulaSky) exploding(tick int) bool {
	if s == nil {
		return false
	}
	for _, at := range s.blasts {
		if age := tick - at; age >= 0 && age < nebulaBlastTicks/2 {
			return true
		}
	}
	return false
}

type nebulaPillar struct {
	x, width, height, lean float64
	salt                   uint32 // reshapes its ragged outline (0 is classic)
}

// nebulaPillars are the three pillars. In a varied showing (variety.go) each stands a
// little to one side, is a little wider or narrower, taller or shorter, leans a little more
// or less, and has its own ragged outline; they keep their order and rough proportions.
func nebulaPillars(c *dotCanvas, an spaceAnchor, seed uint32) ([]nebulaPillar, float64, float64) {
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, _, size := astroCentre(c, an)
	H := bottom - top
	ps := []nebulaPillar{
		{x: cx - size*0.95, width: size * 0.34, height: H * 0.74, lean: 0.16},
		{x: cx - size*0.05, width: size * 0.26, height: H * 0.52, lean: 0.1},
		{x: cx + size*0.85, width: size * 0.21, height: H * 0.6, lean: -0.06},
	}
	if seed != 0 {
		for i := range ps {
			p := &ps[i]
			p.x += float64(size * 0.08 * varyJitter(seed, 1331, i))
			p.width *= 1 + float64(0.12*varyJitter(seed, 1332, i))
			p.height *= 1 + float64(0.1*varyJitter(seed, 1333, i))
			p.lean += float64(0.05 * varyJitter(seed, 1334, i))
			p.salt = varyMix(seed, uint32(i+1))
		}
	}
	return ps, top, bottom
}

// row is pillar p's centre line and half-width at height rise above the floor (ok=false
// above its head).
func (p nebulaPillar) row(rise float64) (mid, hw float64, ok bool) {
	if rise < 0 || rise > p.height+p.width {
		return 0, 0, false
	}
	f := math.Min(1, rise/p.height)
	mid = p.x + rise*p.lean + 8*(noise1(rise*0.04+p.x, 1301^p.salt)-0.5)
	// A broad base tapering up the column, ragged edges, and a swollen head.
	hw = p.width * (1.35 - 0.8*f) * (0.7 + 0.6*noise1(rise*0.09+p.x*0.3, 1302^p.salt))
	if f > 0.8 {
		hw = math.Max(hw, p.width*0.62*math.Sin((f-0.8)/0.2*math.Pi/2+0.4))
	}
	if rise > p.height {
		k := (rise - p.height) / (p.width * 0.75)
		hw = p.width * 0.62 * math.Sqrt(math.Max(0, 1-k*k))
	}
	hw += 2.5 * (noise1(rise*0.35, 1317^p.salt) - 0.5)
	return mid, hw, true
}

func drawNebulaField(c *dotCanvas, an spaceAnchor, st ambientState, sky *nebulaSky, tick int) {
	pillars, top, bottom := nebulaPillars(c, an, st.seed)
	t := st.pos + st.drift*nebulaIdleRate
	flow := t * 0.0015
	cx, _, size := astroCentre(c, an)
	// The ionising cluster, up and to the right.
	lx, ly := cx+size*1.3, top+(bottom-top)*0.12
	// Where each newborn star lights up, and the cluster's layout, differ from showing to
	// showing (variety.go); which stars are massive, and when they die, never do.
	starAt := func(k int) (float64, float64) {
		p := pillars[int(hash01(k, st.mix(1312))*float64(len(pillars)))%len(pillars)]
		rise := p.height * (0.35 + 0.6*hash01(k, st.mix(1313)))
		return p.x + rise*p.lean + (hash01(k, st.mix(1314))-0.5)*p.width*0.8, bottom - rise
	}
	giantAt := func(n int) (float64, float64) {
		return lx + (hash01(n, st.mix(1310))-0.5)*size*0.6, ly + (hash01(n, st.mix(1311))-0.5)*size*0.3
	}
	blastAt := func(key int) (float64, float64) {
		if key < 0 {
			return giantAt(-1 - key)
		}
		return starAt(key)
	}

	drawBackdropStars(c, st.mix(1303), 0.0012)

	// Supernovae: shocks still rolling out, and the remnants left behind.
	type shock struct{ x, y, r, p, grow float64 }
	type remnant struct {
		x, y float64
		age  int
	}
	var shocks []shock
	var remnants []remnant
	if sky != nil {
		for key, at := range sky.blasts {
			age := tick - at
			if age < 0 {
				continue
			}
			x, y := blastAt(key)
			if age < nebulaBlastTicks {
				p := float64(age) / nebulaBlastTicks
				// In a varied showing each blast's flash is a little bigger or smaller, its long
				// spikes and its short ones each their own length.
				shocks = append(shocks, shock{x, y, 2 + p*size*1.9, p, 1 + float64(0.25*st.vary(1330, at))})
			} else if key >= 0 {
				remnants = append(remnants, remnant{x, y, age})
			}
		}
	} else { // no memory (previews in tests): natural deaths, already long past
		for k := max(0, int(t/nebulaIgniteDots)-nebulaKeepStars); k <= int(t/nebulaIgniteDots); k++ {
			if t >= nebulaStarAt(k).dies {
				x, y := starAt(k)
				remnants = append(remnants, remnant{x, y, 1 << 20})
			}
		}
	}
	sort.Slice(remnants, func(i, j int) bool { return remnants[i].age < remnants[j].age })
	if len(remnants) > nebulaRemnants {
		remnants = remnants[:nebulaRemnants]
	}
	shockAt := func(fx, fy, width float64) (float64, bool) {
		for _, s := range shocks {
			if math.Abs(math.Hypot((fx-s.x)/1.2, fy-s.y)-s.r) < width {
				return 1 - s.p, true
			}
		}
		return 0, false
	}

	gasS, gasS2, rimS := st.mix(1308), st.mix(1309), st.mix(1307)
	gas := newNoiseGrid(c.w, c.h, func(x, y float64) float64 {
		return noise2(x*0.025+flow, y*0.04, gasS)*0.7 + noise2(x*0.07-flow, y*0.09, gasS2)*0.3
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
					if noise2(fx*0.08, fy*0.08+flow, rimS) > 0.5 {
						c.use(matNebulaOrange)
					} else {
						c.use(matNebulaMagenta)
					}
					ink := inkNear
					if _, hit := shockAt(fx, fy, 6); hit {
						ink = inkLight // a passing shock flares the rim
					}
					c.set(x, y, ink)
				}
			case inside > 0:
				if h < 0.22 {
					c.use(matNebulaDust)
					c.set(x, y, inkFar)
				}
			default:
				// Glowing gas: brightest towards the cluster, in drifting wisps.
				boost, hit := shockAt(fx, fy, 3)
				if h > 0.9 && !hit {
					continue // never dense enough to draw here
				}
				g := gas.at(x, y)
				near := 1 - math.Min(1, math.Hypot(fx-lx, (fy-ly)*1.6)/(size*4))
				dens := (g-0.5)*1.5*(0.25+0.95*near) + 0.55*boost
				if h > dens {
					continue
				}
				mat, ink := matNebulaTeal, inkFar
				if g > 0.72 || boost > 0.4 {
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

	// The cluster that lights it all (a giant that has gone leaves a gap for a while).
	c.use(matPulsarCore)
	for k := 0; k < 14; k++ {
		if k < nebulaGiants && sky != nil {
			if _, gone := sky.blasts[-1-k]; gone {
				continue
			}
		}
		sx, sy := giantAt(k)
		c.set(roundInt(sx), roundInt(sy), inkLight)
		if k < nebulaGiants {
			c.set(roundInt(sx)-1, roundInt(sy), inkNear)
			c.set(roundInt(sx)+1, roundInt(sy), inkNear)
			c.set(roundInt(sx), roundInt(sy)-1, inkNear)
			c.set(roundInt(sx), roundInt(sy)+1, inkNear)
		}
	}

	// Remnants: a glowing shell of debris round the neutron star each explosion left — which
	// blinks, a pulsar now.
	for _, r := range remnants {
		rr := 6 + 4*math.Min(1, float64(r.age-nebulaBlastTicks)/200)
		for a := 0.0; a < 2*math.Pi; a += 0.9 / rr {
			if hash01(int(a*97)+int(r.x), 1323) < 0.3 {
				continue
			}
			wobble := 1 + 0.12*(noise1(a*3+r.x, 1324)-0.5)
			mat := matNebulaMagenta
			if noise1(a*2+r.y, 1325) > 0.55 {
				mat = matNebulaTeal
			}
			c.use(mat)
			c.set(roundInt(r.x+math.Cos(a)*rr*wobble*1.2), roundInt(r.y+math.Sin(a)*rr*wobble), inkMid)
		}
		c.use(matPulsarCore)
		ink := inkMid
		if (tick+int(r.x))%8 == 0 {
			ink = inkLight
		}
		c.set(roundInt(r.x), roundInt(r.y), ink)
	}

	// The stars of the nursery: small warm ones that shine on, big blue ones that won't.
	born := int(t / nebulaIgniteDots)
	for k := max(0, born-nebulaKeepStars); k <= born; k++ {
		s := nebulaStarAt(k)
		if t >= s.dies {
			continue
		}
		if sky != nil {
			if _, gone := sky.blasts[k]; gone {
				continue
			}
		}
		sx, sy := starAt(k)
		x, y := roundInt(sx), roundInt(sy)
		if sky != nil {
			if at, ok := sky.births[k]; ok && tick-at < nebulaIgniteTicks && tick >= at {
				f := 1 - float64(tick-at)/nebulaIgniteTicks // ignition: a flash with spikes
				c.use(matPulsarCore)
				c.set(x, y, inkLight)
				for _, d := range [][2]float64{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					for sp := 1.0; sp < 2+6*f; sp++ {
						c.set(roundInt(sx+d[0]*sp*1.4), roundInt(sy+d[1]*sp), inkNear)
					}
				}
				continue
			}
		}
		twinkle := hash01(k, uint32(1315+int(t/12)%7)) > 0.75
		switch {
		case s.massive:
			c.use(matBinaryHot)
			c.set(x, y, inkLight)
			for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				c.set(x+d[0], y+d[1], inkNear)
			}
			c.set(x-2, y, inkMid)
			c.set(x+2, y, inkMid)
		case k < born-40: // older small stars, settled and dimmer
			c.use(matAstroSun)
			c.set(x, y, inkMid)
		default:
			c.use(matAstroSun)
			ink := inkNear
			if twinkle {
				ink = inkLight
			}
			c.set(x, y, ink)
			c.set(x-1, y, inkMid)
			c.set(x+1, y, inkMid)
		}
	}

	// The explosions themselves: a blinding flash, then the shock rolling out.
	for _, s := range shocks {
		if s.p < 0.3 {
			f := math.Sin(s.p / 0.3 * math.Pi)
			c.use(matBinaryHot)
			fr, cr := 3+10*f, 1.5+5*f
			if s.grow != 1 {
				fr, cr = float64(fr*s.grow), float64(cr*s.grow)
			}
			c.disc(s.x, s.y, fr, inkNear, func(x, y int) bool { return (x+y)%2 == 0 })
			c.use(matFlash)
			c.disc(s.x, s.y, cr, inkLight, nil)
			short := 0.45
			if s.grow != 1 { // the short spikes vary the other way
				short = 0.45 - float64(0.6*(s.grow-1))
			}
			for _, d := range [][2]float64{{1.6, 0}, {-1.6, 0}, {0, 1}, {0, -1}, {1, 0.7}, {-1, 0.7}, {1, -0.7}, {-1, -0.7}} {
				l := 8 + 40*f
				if s.grow != 1 {
					l = float64(l * s.grow)
				}
				if d[0] != 0 && d[1] != 0 {
					l *= short
				}
				for sp := 2.0; sp < l; sp++ {
					ink := inkLight
					if sp > l*0.5 {
						ink = inkNear
					}
					c.set(roundInt(s.x+d[0]*sp), roundInt(s.y+d[1]*sp), ink)
				}
			}
		} else {
			ink := inkNear
			if s.p > 0.7 {
				ink = inkMid
			}
			c.use(matBinaryHot)
			c.disc(s.x, s.y, 2.5*(1.2-s.p), ink, nil)
		}
		outer, inner := inkNear, inkMid
		if s.p > 0.6 {
			outer, inner = inkMid, inkFar
		}
		for i, rr := range []float64{s.r, s.r - 2.5} {
			if rr < 2 {
				continue
			}
			ink := outer
			c.use(matNebulaMagenta)
			if i == 1 {
				ink = inner
				c.use(matNebulaOrange)
			}
			for a := 0.0; a < 2*math.Pi; a += 1.1 / rr {
				if hash01(int(a*100+rr), 1316) < 0.12 {
					continue
				}
				c.set(roundInt(s.x+math.Cos(a)*rr*1.2), roundInt(s.y+math.Sin(a)*rr), ink)
			}
		}
	}
}

// nebulaReadout: stars born and supernovae so far ("supernova!" while one goes off).
func nebulaReadout(t float64, sky *nebulaSky, tick int) string {
	if sky.exploding(tick) {
		return "supernova!"
	}
	born := int(t/nebulaIgniteDots) + 1
	switch sn := sky.supernovae(t); {
	case sn == 1:
		return fmt.Sprintf("%d born · 1 supernova", born)
	case sn > 1:
		return fmt.Sprintf("%d born · %d supernovae", born, sn)
	case born == 1:
		return "1 star born"
	default:
		return fmt.Sprintf("%d stars born", born)
	}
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
	collideStart     = 0.05 // the scene opens just after the fade-in, the galaxies already in view
	collideHold      = 0.06 // share of the cycle the merged remnant lingers and fades
	collideMyrPerT   = 48.0 // Myr per simulation time unit (readout)
)

const (
	collideDrag  = 0.15 // dynamical friction strength: first pass, swing out, merge on the return
	collideDragW = 1.5  // … and how close (squared separation) it reaches
)

// What each star particle stands for, fixed at birth by where it starts in its disk: the old
// stars of the bulge, the mixed light of the disk, young blue clusters along the spiral arms,
// clumps of pink star-forming knots strung along the arms, and a ring of dust round the bulge. The tags ride with the particles, so the colours and lanes follow the dynamics
// out into the tidal tails.
const (
	collideTagDisk uint8 = iota
	collideTagOld
	collideTagYoung
	collideTagKnot
	collideTagDust
)

type collideRun struct {
	frames    [][]float32 // per snapshot: projected x, y for every body (cores first)
	tag       []uint8     // what each particle stands for (collideTag…)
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
	var tag []uint8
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
				// Two trailing logarithmic arms (pitch ~22°) of young stars and knots, and a
				// ring of dust just outside the bulge — a ring, so it stays a lane as the disk
				// shears, crossing in front of the bulge wherever the disk is tilted to us.
				psi := 2 * (a - math.Log(r)/0.4 + float64(g))
				arm := math.Cos(psi)
				t := collideTagDisk
				switch {
				case r < 0.5:
					t = collideTagOld
				case i == 4 || i == 5:
					t = collideTagDust
				case arm > 0.2 && hash01(i*131+k/3, uint32(1408+g)) < 0.16:
					t = collideTagKnot // three neighbours on a ring: a clump
				case arm > 0.4:
					t = collideTagYoung
				}
				tag = append(tag, t)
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
	run := &collideRun{tag: tag, galaxy: galaxy, dtFrame: dt * every, merged: -1}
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
// playable is how many snapshots a cycle plays: the run, cut a little after the cores merge
// — the compact remnant that follows is less to look at than the encounter and its tails.
func (r *collideRun) playable() int {
	if r.merged >= 0 {
		return min(len(r.frames), r.merged+45)
	}
	return len(r.frames)
}

func collideFrame(pos, drift float64, n int) (f float64, vis float64) {
	t := (pos+drift*collideIdleRate)/collideCycleDots + collideStart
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
	// Large, like the black hole's disk: the galaxies' approach and their long tidal tails
	// sweep across the screen and behind the text.
	scale := size * 0.8
	f, vis := collideFrame(st.pos, st.drift, run.playable())
	i0 := int(f)
	i1 := min(i0+1, len(run.frames)-1)
	k := f - float64(i0)
	a, b := run.frames[i0], run.frames[i1]
	// The view (variety.go): the simulation is shared, so each encounter (each lap of the
	// cycle) is seen turned a little in the sky, and sometimes mirrored, as the same kind of
	// collision would look elsewhere. It changes while the cycle is faded out.
	lap := int(math.Floor((st.pos+st.drift*collideIdleRate)/collideCycleDots + collideStart))
	roll := 0.32 * st.vary(1420, lap)
	cr, sr := math.Cos(roll), math.Sin(roll)
	flip := 1.0
	if st.chance(1421, lap, 0.5) {
		flip = -1
	}
	at := func(j int) (float64, float64) {
		x := float64(a[2*j])*(1-k) + float64(b[2*j])*k
		y := float64(a[2*j+1])*(1-k) + float64(b[2*j+1])*k
		if st.seed != 0 {
			x *= flip
			x, y = float64(x*cr)-float64(y*sr), float64(x*sr)+float64(y*cr)
			return cx + float64(x*scale*1.15), cy + float64(y*scale)
		}
		return cx + x*scale*1.15, cy + y*scale
	}
	sep := float64(run.sep[i0])
	c0x, c0y := at(0)
	c1x, c1y := at(1)

	drawBackdropStars(c, st.mix(1402), 0.0014)

	// The galaxies' light: every particle is splatted onto a coarse grid (one cell per 2×2
	// dots) as old, disk, young or star-forming light, or as dust; the bulges are added as
	// smooth profiles; then each dot is dithered from the grid, dimmed where dust lies across
	// it, and coloured by whichever population dominates.
	gw, gh := c.w/2+2, c.h/2+2
	type cellLight struct{ old, disk, young, knot, dust float32 }
	grid := make([]cellLight, gw*gh)
	// Each star's glow grows with the scale (the same shape in galaxy units), so the stars
	// overlap the same way and the light keeps its surface brightness at any size.
	wt := float32(vis)
	kr := max(2, int(math.Round(2*scale/35)))
	kernel := make([]float32, (2*kr+1)*(2*kr+1))
	for dy := -kr; dy <= kr; dy++ {
		for dx := -kr; dx <= kr; dx++ {
			d2 := float64(dx*dx+dy*dy) * 4 / float64(kr*kr)
			kernel[(dy+kr)*(2*kr+1)+dx+kr] = float32(math.Exp(-d2 / 2.2))
		}
	}
	minX, minY, maxX, maxY := gw, gh, 0, 0
	splat := func(x, y float64, f func(cl *cellLight, w float32)) {
		gx, gy := int(x/2), int(y/2)
		if gx < -kr || gy < -kr || gx >= gw+kr || gy >= gh+kr {
			return
		}
		minX, minY = max(0, min(minX, gx-kr)), max(0, min(minY, gy-kr))
		maxX, maxY = min(gw-1, max(maxX, gx+kr)), min(gh-1, max(maxY, gy+kr))
		for dy := -kr; dy <= kr; dy++ {
			yy := gy + dy
			if yy < 0 || yy >= gh {
				continue
			}
			for dx := -kr; dx <= kr; dx++ {
				xx := gx + dx
				if xx < 0 || xx >= gw {
					continue
				}
				f(&grid[yy*gw+xx], kernel[(dy+kr)*(2*kr+1)+dx+kr]*wt)
			}
		}
	}
	knotOf := func(p int, x, y float64) bool {
		if run.tag[p] == collideTagKnot {
			return true
		}
		// Starburst: where the two disks plough into each other the gas is squeezed and
		// fresh clusters light up near the other galaxy's core.
		ox, oy := c1x, c1y
		if run.galaxy[p] == 1 {
			ox, oy = c0x, c0y
		}
		return sep < 1.6 && math.Hypot((x-ox)/1.15, y-oy)/scale < 0.55 && hash01(p, st.mix(1405)) < 0.12
	}
	for j := 2; j < len(a)/2; j++ {
		p := j - 2
		x, y := at(j)
		switch {
		case knotOf(p, x, y):
			splat(x, y, func(cl *cellLight, w float32) { cl.knot += w })
		case run.tag[p] == collideTagOld:
			splat(x, y, func(cl *cellLight, w float32) { cl.old += w })
		case run.tag[p] == collideTagYoung:
			splat(x, y, func(cl *cellLight, w float32) { cl.young += w })
		case run.tag[p] == collideTagDust:
			splat(x, y, func(cl *cellLight, w float32) { cl.disk += w * 0.6 })
			// Dust lies in a thinner sheet than the starlight it dims.
			dr := max(1, kr/2)
			gx, gy := int(x/2), int(y/2)
			for dy := -dr; dy <= dr; dy++ {
				for dx := -dr; dx <= dr; dx++ {
					xx, yy := gx+dx, gy+dy
					if xx < 0 || yy < 0 || xx >= gw || yy >= gh {
						continue
					}
					d2 := float64(dx*dx+dy*dy) / float64(dr*dr)
					grid[yy*gw+xx].dust += wt * float32(math.Exp(-d2*1.6))
				}
			}
		default:
			splat(x, y, func(cl *cellLight, w float32) { cl.disk += w })
		}
	}
	// Bulges: a bright, smooth, exponential glow of old stars round each core.
	rb := scale * 0.13
	for g := 0; g < 2; g++ {
		x, y := at(g)
		gx, gy := int(x/2), int(y/2)
		reach := int(rb*5/2) + 1
		for yy := max(1, gy-reach); yy <= min(gh-2, gy+reach); yy++ {
			for xx := max(1, gx-reach); xx <= min(gw-2, gx+reach); xx++ {
				d := math.Hypot((float64(xx*2)-x)/1.15, float64(yy*2)-y) / rb
				if d > 5 {
					continue
				}
				grid[yy*gw+xx].old += float32(vis * 3.2 * math.Exp(-d))
				minX, minY, maxX, maxY = min(minX, xx), min(minY, yy), max(maxX, xx), max(maxY, yy)
			}
		}
	}
	// A glow needs a few stars overlapping; fainter than that (the thin tails, strays), the
	// stars are drawn one by one below.
	glowMin := float32(0.15 + 1.1*float64(wt))
	for gy := minY; gy <= maxY; gy++ {
		for gx := minX; gx <= maxX; gx++ {
			cl := grid[gy*gw+gx]
			total := float64(cl.old + cl.disk + cl.young + cl.knot)
			if total < float64(glowMin) {
				continue
			}
			// Dust only shows as a dark lane against bright starlight (lone grains flung out
			// into the tails don't hollow out their own glow).
			veil := smoothstep(float64(glowMin)*1.2, float64(glowMin)*4, total)
			L := total * math.Exp(-1.6*math.Min(float64(cl.dust), 1.5)*veil)
			density := 1 - math.Exp(-(L-float64(glowMin)*0.7)*0.45)
			kf, of, yf := float64(cl.knot)/total, float64(cl.old)/total, float64(cl.young)/total
			ink := inkFar
			switch {
			case L > 2.2:
				ink = inkNear
			case L > 0.9:
				ink = inkMid
			}
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					x, y := gx*2+dx, gy*2+dy
					if hash01(x*7907+y*13, 1410) >= density {
						continue // random, not ordered, dither: it reads as a haze of stars
					}
					// Coloured by the population that dominates (yellow bulge, white disk, blue
					// arms, pink knots), with ragged rather than hard borders between them.
					j := (hash01(x*7919+y, 1409) - 0.5) * 0.24
					mat := matCollideDisk
					switch {
					case kf > 0.3+j:
						mat = matCollideKnot
					case of > 0.5+j:
						mat = matCollideOld
						if L > 4 {
							mat = matGalaxyCore
						}
					case yf > 0.32+j:
						mat = matCollideYoung
					}
					c.use(mat)
					c.set(x, y, ink)
				}
			}
		}
	}
	// Point sources over the glow: the brightest young clusters and the pink knots, beads
	// strung along the arms and out into the tails.
	for j := 2; j < len(a)/2; j++ {
		p := j - 2
		if hash01(p, st.mix(1403)) > vis {
			continue
		}
		x, y := at(j)
		gx, gy := int(x/2), int(y/2)
		lone := gx < 0 || gy < 0 || gx >= gw || gy >= gh
		if !lone {
			cl := grid[gy*gw+gx]
			lone = cl.old+cl.disk+cl.young+cl.knot < glowMin
		}
		switch {
		case knotOf(p, x, y):
			c.use(matCollideKnot)
			c.set(roundInt(x), roundInt(y), inkNear)
		case run.tag[p] == collideTagYoung && (lone || hash01(p, 1404) < 0.2):
			c.use(matCollideYoung)
			c.set(roundInt(x), roundInt(y), inkMid)
		case lone:
			c.use(matGalaxyArm) // the outer disk flung into the tails: pale blue
			if run.tag[p] == collideTagOld {
				c.use(matCollideOld)
			}
			ink := inkMid
			d := math.Min(math.Hypot((x-c0x)/1.15, y-c0y), math.Hypot((x-c1x)/1.15, y-c1y)) / scale
			if d > 4 && hash01(p, 1411) < 0.5 {
				ink = inkFar // the far ends of the tails thin out
			}
			c.set(roundInt(x), roundInt(y), ink)
		}
	}
	// The nuclei.
	for g := 0; g < 2; g++ {
		x, y := at(g)
		c.use(matGalaxyCore)
		c.disc(x, y, 1.1*vis+0.3, inkLight, nil)
	}
	// Enter: a starburst flash in one of the cores. In a varied showing each Enter has its
	// own colour (pink, the blue of young clusters, or white), its own size and tilt of the
	// ring, and fresh pink knots of new stars lighting up round the core one after another.
	if st.event > 0 {
		p := st.eventPhase()
		ek := st.eventKey()
		x, y := at(int(hash01(int(st.eventPos), 1406) * 2))
		c.use([]pixelMat{matKilonova, matCollideYoung, matFlash}[st.pick(1430, ek, 3)])
		c.disc(x, y, 2+6*math.Sin(p*math.Pi), inkLight, func(px, py int) bool { return (px*3+py)%2 == 0 })
		r := 3 + p*size*0.8
		if st.seed == 0 {
			for ang := 0.0; ang < 2*math.Pi; ang += 1.2 / r {
				c.set(roundInt(x+math.Cos(ang)*r*1.2), roundInt(y+math.Sin(ang)*r*0.8), inkMid)
			}
		} else {
			r = 3 + float64(p*size*0.8*(1+float64(0.25*st.vary(1431, ek))))
			tilt := 0.5 * st.vary(1432, ek)
			ct, sn := math.Cos(tilt), math.Sin(tilt)
			for ang := 0.0; ang < 2*math.Pi; ang += 1.2 / r {
				ex, ey := math.Cos(ang)*r, math.Sin(ang)*r*0.67
				c.set(roundInt(x+float64((float64(ex*ct)-float64(ey*sn))*1.2)), roundInt(y+float64(ex*sn)+float64(ey*ct)), inkMid)
			}
			c.use(matCollideKnot)
			knots := 6 + st.pick(1433, ek, 9)
			ks := st.mix(1434)
			for i := 0; i < knots; i++ {
				if p < 0.6*hash01(ek*29+i, ks) { // not lit yet
					continue
				}
				ang := hash01(ek*31+i, ks) * 2 * math.Pi
				d := size * (0.12 + float64(0.4*hash01(ek*37+i, ks)))
				kx, ky := x+float64(math.Cos(ang)*d*1.15), y+float64(math.Sin(ang)*d*0.7)
				c.set(roundInt(kx), roundInt(ky), inkLight)
				for _, o := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {2, 0}, {-2, 0}} {
					c.set(roundInt(kx)+o[0], roundInt(ky)+o[1], inkNear)
				}
			}
		}
	}
}

func collisionReadout(pos, drift float64) string {
	run := collisionRunReady()
	if run == nil {
		return "approaching"
	}
	f, vis := collideFrame(pos, drift, run.playable())
	i := int(f)
	myr := f * run.dtFrame * collideMyrPerT
	switch {
	case vis < 1 && i >= run.playable()-1:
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
//
// The light curve is computed from the same star that is drawn: a quadratic limb-darkening
// law gives the dips their rounded bottoms and soft shoulders (exact overlap areas through
// ingress and egress), and the starspots — turning with the star — dim it a little as they
// come into view (the gentle wave of the baseline) and, when a planet passes over one,
// block less light than bright photosphere would: a little bump inside the dip.

const (
	transitIdleRate = 4.0
	transitWindow   = 1200.0 // time shown across the light curve (dots of typing)
	transitRotation = 3200.0 // the star's rotation period (dots of typing)
	transitU1       = 0.42   // quadratic limb-darkening coefficients (a Sun-like star in visible light)
	transitU2       = 0.26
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

// transitLimb is the star's surface brightness at fraction r of its radius, relative to the
// centre (limb darkening: I(μ) = 1 − u₁(1−μ) − u₂(1−μ)², μ = cos of the view angle).
func transitLimb(r float64) float64 {
	m := 1 - math.Sqrt(math.Max(0, 1-r*r))
	return 1 - transitU1*m - transitU2*m*m
}

// transitDisk is the star's total light in the same units (∫ I dA over the disk, / π).
const transitDisk = 1 - transitU1/3 - transitU2/6

// transitSpot is a starspot: where it sits on the star (longitude, and its height y on the
// disk as a share of the radius), its angular radius, and how much darker than the
// photosphere it is. The spots sit on the planets' transit chords, so planets cross them.
type transitSpot struct {
	lon, y, r, contrast float64
}

var transitSpots = []transitSpot{
	{lon: 0.3, y: 0.16, r: 0.16, contrast: 0.55},
	{lon: 2.4, y: -0.44, r: 0.14, contrast: 0.55},
	{lon: 4.2, y: 0.57, r: 0.15, contrast: 0.55},
	{lon: 3.5, y: 0.08, r: 0.1, contrast: 0.5},
	{lon: 5.4, y: -0.2, r: 0.09, contrast: 0.5},
}

// transitSpin is the star's rotation angle at time t.
func transitSpin(t float64) float64 { return 2 * math.Pi * t / transitRotation }

// spotAt is where spot s is at spin angle spin, as a point on the unit sphere in screen terms
// (z > 0: on the visible face). The star turns the same way the planets orbit.
func (s transitSpot) at(spin float64) (x, y, z float64) {
	cl := math.Sqrt(1 - s.y*s.y)
	return cl * math.Sin(s.lon-spin), s.y, cl * math.Cos(s.lon-spin)
}

// circleOverlap is the area shared by two circles of radii r1 and r2 whose centres are d apart.
func circleOverlap(d, r1, r2 float64) float64 {
	if d >= r1+r2 {
		return 0
	}
	if d <= math.Abs(r1-r2) {
		m := math.Min(r1, r2)
		return math.Pi * m * m
	}
	a1 := r1 * r1 * math.Acos(clampF((d*d+r1*r1-r2*r2)/(2*d*r1), -1, 1))
	a2 := r2 * r2 * math.Acos(clampF((d*d+r2*r2-r1*r1)/(2*d*r2), -1, 1))
	k := (-d + r1 + r2) * (d + r1 - r2) * (d - r1 + r2) * (d + r1 + r2)
	return a1 + a2 - 0.5*math.Sqrt(math.Max(0, k))
}

// transitSystem is one showing's star and planets (variety.go): at seed 0 the classic
// system; otherwise each planet's size and year differ by up to 15% (their order and orbits
// kept), each starts at its own point in its orbit and crosses a little higher or lower,
// and the starspots sit at their own longitudes and sizes — still on the planets' chords,
// so planets still cross them. Draw, readout and notes all trace the same system.
type transitSystem struct {
	planets []transitPlanet
	spots   []transitSpot
	mean    float64 // the baseline averaged over a rotation: the light curve's zero
}

func newTransitSystem(seed uint32) transitSystem {
	sys := transitSystem{planets: transitPlanets, spots: transitSpots}
	if seed != 0 {
		sys.planets = append([]transitPlanet(nil), transitPlanets...)
		sys.spots = append([]transitSpot(nil), transitSpots...)
		for i := range sys.planets {
			p := &sys.planets[i]
			p.period *= 1 + float64(0.15*varyJitter(seed, 1530, i))
			p.radius *= 1 + float64(0.15*varyJitter(seed, 1531, i))
			p.phase = wrapModF(p.phase+float64(0.5*varyJitter(seed, 1532, i)), 1)
			p.impact += float64(0.08 * varyJitter(seed, 1533, i))
		}
		// The star starts turned to its own angle; each spot drifts a little from its place.
		turn := math.Pi * varyJitter(seed, 1534, -1)
		for i := range sys.spots {
			s := &sys.spots[i]
			s.lon = wrapModF(s.lon+turn+float64(0.5*varyJitter(seed, 1534, i)), 2*math.Pi)
			s.r *= 1 + float64(0.15*varyJitter(seed, 1535, i))
			if i < len(sys.planets) { // the spot on planet i's chord follows the chord
				s.y += sys.planets[i].impact - transitPlanets[i].impact
			} else {
				s.y += float64(0.1 * varyJitter(seed, 1536, i))
			}
		}
		// Keep the spots' wave in the light curve in proportion to the dips, as in the
		// classic system, so the dips still stand out (and the spots stay a fair size).
		classic := transitSystem{planets: transitPlanets, spots: transitSpots}
		if k := math.Max(0.6, classic.wave()/sys.wave()); k < 1 {
			for i := range sys.spots {
				sys.spots[i].r *= math.Sqrt(k)
			}
		}
	}
	sum := 0.0
	for i := 0; i < 256; i++ {
		sum += sys.baseline(float64(i) / 256 * transitRotation)
	}
	sys.mean = sum / 256
	return sys
}

var transitClassic = newTransitSystem(0)

// wave is how far the spots swing the baseline over a rotation, in units of the deepest dip.
func (sys *transitSystem) wave() float64 {
	lo, hi := 2.0, 0.0
	for i := 0; i < 128; i++ {
		b := sys.baseline(float64(i) / 128 * transitRotation)
		lo, hi = math.Min(lo, b), math.Max(hi, b)
	}
	dip := 0.0
	for _, p := range sys.planets {
		dip = math.Max(dip, p.radius*p.radius/transitDisk)
	}
	return (hi - lo) / dip
}

// transitSystemFor is the system a showing draws (the classic one, shared, at seed 0).
func transitSystemFor(seed uint32) *transitSystem {
	if seed == 0 {
		return &transitClassic
	}
	sys := newTransitSystem(seed)
	return &sys
}

// baseline is the star's brightness at time t with no planet in front (1 = unspotted):
// each spot on the visible face dims it by its foreshortened, limb-darkened area.
func (sys *transitSystem) baseline(t float64) float64 {
	spin := transitSpin(t)
	flux := 1.0
	for _, s := range sys.spots {
		_, _, z := s.at(spin)
		if z <= 0 {
			continue
		}
		flux -= s.r * s.r * z * transitLimb(math.Sqrt(1-z*z)) * s.contrast / transitDisk
	}
	return flux
}

// flux is the star's total brightness at time t (1 = unspotted, no planet in front), and
// how many planets are crossing.
func (sys *transitSystem) flux(t float64) (float64, int) {
	flux, crossing := sys.baseline(t), 0
	spin := transitSpin(t)
	for _, p := range sys.planets {
		x, y, z := p.at(t)
		if z <= 0 {
			continue
		}
		d := math.Hypot(x, y)
		if d >= 1+p.radius {
			continue
		}
		// The light the planet's silhouette blocks: the photosphere it covers, less the
		// shortfall of any spot under it.
		onDisk := circleOverlap(d, 1, p.radius)
		blocked := onDisk * transitLimb(math.Min(d, 1-0.4*p.radius))
		for _, s := range sys.spots {
			sx, sy, sz := s.at(spin)
			if sz <= 0 {
				continue
			}
			rs := s.r * math.Sqrt(sz) // the foreshortened spot, as a circle of the same area
			over := math.Min(circleOverlap(math.Hypot(x-sx, y-sy), p.radius, rs), onDisk)
			blocked -= over * s.contrast * transitLimb(math.Sqrt(1-sz*sz))
		}
		flux -= math.Max(0, blocked) / (math.Pi * transitDisk)
		crossing++
	}
	return flux, crossing
}

func drawTransitField(c *dotCanvas, an spaceAnchor, st ambientState) {
	g := transitFrame(c, an)
	t := st.pos + st.drift*transitIdleRate
	sys := transitSystemFor(st.seed)
	drawBackdropStars(c, st.mix(1501), 0.0013)

	// Orbits: thin, nearly edge-on ellipses.
	c.use(matWarpFar)
	for _, p := range sys.planets {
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
	for _, p := range sys.planets {
		planet(p, false)
	}

	// The star: limb-darkened (a white-gold centre deepening to orange-red at the limb) and
	// granulated, its spots turning across the face — a dark umbra in a brown penumbra — with
	// bright faculae round them near the limb, and a faint glow just beyond the edge.
	spin := transitSpin(t)
	type spotNow struct{ x, y, z, umbra, penumbra, faculae float64 }
	var spots []spotNow
	for _, s := range sys.spots {
		x, y, z := s.at(spin)
		if z > -s.r*2.5 {
			spots = append(spots, spotNow{x, y, z, math.Cos(s.r * 0.45), math.Cos(s.r), math.Cos(s.r * 2.2)})
		}
	}
	c.use(matStarCorona)
	for y := int(g.cy - g.rs*1.25); y <= int(g.cy+g.rs*1.25); y++ {
		for x := int(g.cx - g.rs*1.15*1.25); x <= int(g.cx+g.rs*1.15*1.25); x++ {
			r := math.Hypot((float64(x)-g.cx)/1.15/g.rs, (float64(y)-g.cy)/g.rs)
			if r <= 1 || r > 1.2 {
				continue
			}
			f := (1.2 - r) / 0.2
			if hash01(x*389+y*7, st.mix(1509)) < 0.45*f*f {
				c.set(x, y, inkFar)
			}
		}
	}
	for y := int(g.cy - g.rs - 1); y <= int(g.cy+g.rs+1); y++ {
		for x := int(g.cx - g.rs*1.15 - 1); x <= int(g.cx+g.rs*1.15+1); x++ {
			dx, dy := (float64(x)-g.cx)/1.15/g.rs, (float64(y)-g.cy)/g.rs
			r := math.Hypot(dx, dy)
			if r > 1 {
				continue
			}
			// Silhouettes of planets in transit.
			hole := false
			for _, p := range sys.planets {
				px, py, pz := p.at(t)
				if pz > 0 && math.Hypot(dx-px, dy-py) < p.radius {
					hole = true
				}
			}
			if hole {
				c.clear(x, y)
				continue
			}
			dz := math.Sqrt(1 - r*r)
			spot := 0 // 1 faculae, 2 penumbra, 3 umbra
			for _, sp := range spots {
				switch dot := dx*sp.x + dy*sp.y + dz*sp.z; {
				case dot > sp.umbra:
					spot = 3
				case dot > sp.penumbra:
					spot = max(spot, 2)
				case dot > sp.faculae && r > 0.55 && noise2(float64(x)*0.5, float64(y)*0.7, st.mix(1510)) > 0.5:
					spot = max(spot, 1)
				}
			}
			switch spot {
			case 3:
				c.clear(x, y)
				continue
			case 2:
				if (x+2*y)%3 == 0 {
					c.clear(x, y)
				} else {
					c.use(matStarSpot)
					c.set(x, y, inkNear)
				}
				continue
			case 1:
				c.use(matStarFacula)
				c.set(x, y, inkNear)
				continue
			}
			b := transitLimb(r)
			// Granulation: a slowly boiling web of slightly darker lanes between convection
			// cells (shaded a step down, not holes — the gas between cells is still glowing).
			if b > 0.8 && math.Abs(noise2(float64(x)*0.3+t*0.004, float64(y)*0.45, st.mix(1502))-0.5) < 0.03 {
				c.use(matStarSurface)
				c.set(x, y, inkMid)
				continue
			}
			switch {
			case b > 0.88:
				c.use(matStarCore)
				c.set(x, y, inkNear)
			case b > 0.64:
				c.use(matStarSurface)
				c.set(x, y, inkNear)
			case b > 0.5 || hash01(x*131+y, 1503) < 0.75:
				c.use(matStarLimb)
				c.set(x, y, inkMid)
			}
		}
	}
	for _, p := range sys.planets {
		planet(p, true)
	}

	// Enter: a flare — a prominence loop off the limb. In a varied showing each Enter's flare
	// has its own count of loops, size and lean, and its spike in the light curve scales with it.
	flare, spike := 0.0, 0.0
	if st.event > 0 {
		p := st.eventPhase()
		flare = math.Sin(p * math.Pi)
		spike = flare
		ek := st.eventKey()
		loops := 3 + []int{0, -1, 1}[st.pick(1520, ek, 3)]
		big := 1 + float64(0.3*st.vary(1521, ek))
		leanK := 0.35 + float64(0.3*st.vary(1522, ek))
		if st.seed != 0 {
			spike = float64(flare * big)
		}
		// Off to one side of the limb (upper left or upper right), never dead centre.
		base := 0.35 + hash01(int(st.eventPos), st.mix(1504))*0.7
		if hash01(int(st.eventPos), st.mix(1507)) < 0.5 {
			base = math.Pi - base
		}
		// A prominence: a few glowing loops of plasma arching off the limb, a bright footpoint.
		for l := 0; l < loops; l++ {
			rr := (0.1 + 0.3*flare) * (1 - 0.22*float64(l))
			rr *= big
			width := 0.5 - 0.1*float64(l)
			ink := inkNear
			if l == 0 {
				ink = inkLight
			}
			c.use(matStarSurface)
			for a := 0.0; a <= math.Pi; a += 0.04 {
				// Ragged, leaning plasma rather than a neat arch.
				lift := rr * math.Sin(a) * (0.8 + 0.5*noise1(a*4+float64(l)*3+flare*2, 1508))
				lean := rr * leanK * math.Sin(a) * math.Sin(a)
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

	// The light curve: brightness over the last transitWindow of time, newest on the right,
	// measured from the star's mean brightness: a faint scatter of measurements (photometric
	// noise) round the model trace.
	c.use(matWarpFar)
	for x := g.gx0; x <= g.gx1; x += 3 {
		c.set(roundInt(x), roundInt(g.gy), inkFar)
	}
	maxDip := 0.0
	for _, p := range sys.planets {
		maxDip = math.Max(maxDip, p.radius*p.radius/transitDisk)
	}
	lowest := g.gy - 1 + g.groom
	level := func(flux float64) float64 {
		return math.Min(g.gy-1+(sys.mean-flux)/maxDip*g.gamp, lowest)
	}
	span := g.gx1 - g.gx0
	bin := transitWindow / span * 1.5 // one measurement every 1.5 dots, fixed in time so they scroll
	c.use(matLightCurveDots)
	for k := math.Ceil((t - transitWindow) / bin); k*bin <= t; k++ {
		x := g.gx1 - (t-k*bin)/transitWindow*span
		flux, _ := sys.flux(k * bin)
		noise := hash01(int(k), st.mix(1511)) + hash01(int(k), st.mix(1512)) + hash01(int(k), st.mix(1513)) - 1.5
		c.set(roundInt(x), roundInt(math.Min(level(flux)+noise*4, lowest)), inkFar)
	}
	c.use(matLightCurve)
	prevY := math.NaN()
	for x := g.gx0; x <= g.gx1; x++ {
		tt := t - (g.gx1-x)/span*transitWindow
		flux, _ := sys.flux(tt)
		y := level(flux)
		if x > g.gx1-3 {
			y -= spike * g.gamp * 0.8 // the flare's spike, right now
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

func transitReadout(pos, drift, vel float64, seed uint32) string {
	t := pos + drift*transitIdleRate
	sys := transitSystemFor(seed)
	flux, crossing := sys.flux(t)
	if crossing > 0 {
		depth := sys.baseline(t) - flux // the dip, not the spots' slow dimming
		if depth*100 < 0.005 {
			return "transit · ingress"
		}
		return fmt.Sprintf("transit · −%.2f%%", depth*100)
	}
	// The next transit: step forward until a planet starts crossing.
	next := 0.0
	for dt := 4.0; dt < 2400; dt += 4 {
		if _, n := sys.flux(t + dt); n > 0 {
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
