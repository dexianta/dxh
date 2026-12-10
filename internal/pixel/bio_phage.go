package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel phage: bacteriophage T4, the "lunar lander" virus, standing over the surface of an
// E. coli cell and turning slowly about its long axis. Its prolate head is a faceted,
// elongated icosahedron tiled with capsomers, lit from the upper left; through the facets
// turned from the light you glimpse the genome packed inside. Below the head hang the collar
// and its whiskers, the contractile sheath (rings of subunits whose grooves wind round it),
// the baseplate, and six long kinked tail fibres reaching down to the cell. The cell's
// envelope is drawn in cross-section: the LPS fringe, the outer membrane, the peptidoglycan
// mesh, the inner membrane, and the ribosome-crowded cytoplasm beneath.
//
// At rest the phage hovers on its fibres, turning about once every 100 s, its fibre tips
// brushing the LPS. Typing walks it along the surface — the fibres stepping in two alternating
// tripods, the envelope sliding by beneath — and turns it faster. Enter is the infection, over
// about 27 s: the long fibres bind receptors one by one, the baseplate switches from hexagon to
// star and the fibres, used as levers, pull it down to the surface; the short tail fibres
// unfold and grip the LPS; the sheath contracts from the baseplate up — its rings turning on
// each other, so the tube and the head above spin almost a full turn as the tube drills
// through the outer membrane; it pauses while the gp5 lysozyme at its tip digests the cell
// wall, then the inner membrane bulges up to fuse with it, and the genome streams down the
// tail into the cytoplasm as the head empties. The surface slides slowly on, the empty ghost
// fading as it goes, and a new phage drifts down, fibres folded, opening them as it nears.
// Enter during the infection is ignored.
//
// What it gets right (Leiman et al. 2010, Virology J 7:355; Rao et al. 2023, Viruses 15:527;
// Hu et al. 2015, PNAS 112:E4919):
//   - The head is a prolate icosahedron 1195 × 860 Å, elongated along a five-fold axis: two
//     end caps of five equilateral faces and ten elongated faces round the middle, the tail
//     at the unique portal vertex. Its capsomers are gp23* hexamers ~140 Å apart (so the
//     head's 86 nm width falls out of T = 13: each end-cap edge is √13 spacings, the lattice
//     vector (h, k) = (3, 1), whose rows run ~14° off the edges, with one handedness all
//     over), each with a Hoc knob at its centre; the other 11 vertices are gp24* pentamers
//     (drawn brass).
//   - The tail is to scale against the head: a sheath 925 × 240 Å of 23 rings of six gp18
//     subunits (138), each ring 40.6 Å tall and turned 17.2° on the one below — a six-start
//     helix — round a 90 Å tube. Contracted it is 420 × 330 Å and each ring turns 32.9°. The
//     contraction starts at the baseplate and runs up to the neck, turning the tube almost a
//     full turn (it drills rather than punctures). Above the sheath sit the gp15
//     terminator, the neck and the 300 Å collar with six 530 Å fibritin whiskers.
//   - The baseplate is a dome-like hexagon 520 Å across that opens into a flat six-armed star
//     610 Å across. Six long tail fibres (700 Å proximal half, 740 Å distal, kinked at the
//     knee) attach at its corners; six short fibres lie folded beneath it until the switch.
//   - Infection: long-fibre tips (gp37) bind OmpC or rough LPS reversibly, which lets the
//     virion walk the surface; the baseplate's switch to the star, with the fibres as levers,
//     pulls it down; the short fibres (gp12) bind the LPS core irreversibly; the sheath
//     contracts, the tube crosses the outer membrane and pauses while gp5's lysozyme digests
//     the peptidoglycan; the inner membrane bulges outward to fuse with the tube's tip; the
//     ~169 kb genome (168,903 bp; ~171 kb packed, with its terminal redundancy) enters the
//     cytoplasm and the head is left an empty ghost.
//   - The envelope is to scale: outer membrane ~7.5 nm with LPS outside, a periplasm ~21 nm
//     with the thin peptidoglycan layer near the outer membrane, and an inner membrane
//     ~7.5 nm. The LPS fringe is short: T4's classic host, E. coli B, has no O antigen.
//
// What it stylises: the capsid isn't see-through (the genome glimpsed through its shaded
// facets is a window), and its capsomers are only hinted, by a pore at each hexamer's centre;
// the fibres' tips are spread wide and down (free virions often hold them folded back along
// the sheath until they bind — as the arriving phage does here); the walk is drawn as a
// tripod gait, a picture of fibres binding and letting go; the fibres' globular domains are
// beads and the short fibres are simpler; the infection is slowed to watchable seconds
// (contraction really takes milliseconds, injection tens of seconds); the packed genome is a
// few loose coils (really a near-crystalline spool 2.5 nm apart), it flows down the tail as
// light, and in the cell it is one coiling strand; the section through the cell runs
// obliquely along the rod, so its surface curves more gently than the cell's 0.5 µm radius.

const (
	phageToast    = "✦ phage · typing walks T4 across the cell · Enter lands it and injects its DNA"
	phageAnimated = false
)

// The scene's rates.
const (
	t4IdleSpin = 0.187 // radians per unit of idle drift (a turn every ~100 s at rest)
	t4TypeSpin = 0.002 // radians per unit typed
	t4WalkRate = 5.0   // Å walked per unit typed
	t4Stride   = 420.0 // Å per step cycle
	t4Pan      = 900.0 // Å the surface slides as the ghost is left behind (a slow walk's pace)
)

// The infection, tick by tick (one tick is 120 ms).
const (
	t4Bind0   = 4  // the first long fibre binds (then one every two ticks)
	t4Switch0 = 16 // the baseplate begins to open into the star…
	t4Switch1 = 30 // …and has pulled the phage down to the surface
	t4Short0  = 26 // the short fibres unfold…
	t4Short1  = 38 // …and grip the LPS
	t4Con0    = 40 // the sheath contracts, drilling the tube…
	t4Con1    = 52 // …through the outer membrane, to the cell wall
	t4Digest1 = 62 // the lysozyme has opened the peptidoglycan
	t4Con2    = 68 // the last of the contraction drives the tube on…
	t4Fuse0   = 62 // …and the inner membrane bulges up to meet it
	t4Fuse1   = 70
	t4Inj0    = 70  // the genome streams in…
	t4Inj1    = 130 // …all 169 kb
	t4Reset0  = 142 // the ghost slides away and fades…
	t4Arrive0 = 160 // …as a new phage drifts down into view
	t4End     = 222
)

// phageBio remembers the infection under way: its age, and the turn and walk it began at.
type phageBio struct {
	story   bool
	age     int
	psi0    float64
	w0      float64
	yb0     float64
	tips0   [6]t4Vec
	walkOff float64   // walk skipped by the infection (its pan), so nothing jumps after it
	vel     float64   // the throttle at the last tick (Enter boosts it before send)
	sent    bool      // Enter has been seen: no more previews from the event alone
	loops   int       // infections finished (variety: each new phage and landing differs)
	painter t4Painter // scratch buffers, reused frame to frame
}

// t4Spin is the free phage's turn.
func t4Spin(st ambientState) float64 {
	spin := float64(st.drift*t4IdleSpin) + float64(st.pos*t4TypeSpin)
	if st.seed != 0 { // variety: each showing finds the phage turned its own way
		spin += float64(math.Pi * st.vary(t4SaltSpin, 0))
	}
	return wrapModF(spin, 2*math.Pi)
}

// walk is how far the free phage has walked (Å).
func (s *phageBio) walk(st ambientState) float64 { return float64(st.pos*t4WalkRate) + s.walkOff }

// t4FreePhage poses a phage at rest or walking: hovering on its fibres, which brush the LPS,
// or striding in two alternating tripods as the surface slides by. drop lifts it (arriving).
func t4FreePhage(st ambientState, fan int, psi, walk, x, drop float64) t4Phage {
	e := st.energy()
	p := t4Phage{seed: st.seed, fan: fan, x: x, psi: psi, full: 1, fade: 1, amp: 1}
	sway := float64(1.7 + float64(0.5*st.vary(t4SaltWiggle, 0)))
	bob := float64(32 * math.Sin(wrapModF(float64(st.drift*1.4), 2*math.Pi)))
	p.yb = t4Surface(x) + t4Lerp(t4Hover, t4WalkLow, e) + bob + drop
	p.build()
	for i := 0; i < 6; i++ {
		rest := p.tipRest(i, t4TipRho)
		// Each tip is planted for most of its cycle (sliding back as the body moves on),
		// then lifts and swings forward.
		const stance = 0.55
		g := wrapModF(walk/t4Stride+float64(i%2)/2, 1)
		var off, lift float64
		if g < stance {
			off = float64(t4Stride * (stance/2 - g))
		} else {
			t := (g - stance) / (1 - stance)
			off = float64(t4Stride * (float64(stance*t) - stance/2))
			lift = float64(80 * math.Sin(float64(math.Pi*t)))
		}
		idle := 48 + float64(40*math.Sin(wrapModF(float64(st.drift*1.1), 2*math.Pi)+float64(float64(i)*sway)))
		tx := rest.x + float64(off*e)
		ty := t4Surface(tx) + t4Lerp(idle, lift, e)
		ty = math.Max(ty, p.yb-640)
		p.tips[i] = t4Vec{tx, ty, rest.z}
		// Arriving from above, the fibres are folded back along the sheath (as free virions
		// carry them) and open as it nears the cell.
		if fold := dnaSmooth(150, 1000, drop); fold > 0 {
			a := float64(i) * math.Pi / 3
			h := p.hip(i)
			in := p.world(t4Vec{float64((h.x + float64(110*math.Cos(a))) * 1), h.y - 60, h.z + float64(110*math.Sin(a))})
			p.tips[i] = p.tips[i].lerp(in, fold)
		}
		if ty-t4Surface(tx) < 12 {
			p.bound[i] = 0.3
		}
	}
	return p
}

// t4Moment is what to draw: the free phage, or the infection at some age.
type t4Moment struct {
	story bool
	age   int
	seed  uint32 // variety: the seed…
	loop  int    // …and which infection this is
	psi0  float64
	w0    float64
	yb0   float64
	tips0 [6]t4Vec
}

func (s *phageBio) moment(st ambientState) t4Moment {
	if s.story {
		return t4Moment{story: true, age: s.age, seed: st.seed, loop: s.loops, psi0: s.psi0, w0: s.w0, yb0: s.yb0, tips0: s.tips0}
	}
	if st.event > 0 && !s.sent { // Enter without a send (a preview): show the infection's climax
		m := s.start(st)
		m.age = t4Switch1 + int(float64(st.eventAge())*1.8)
		return m
	}
	return t4Moment{}
}

// start captures the free phage as the infection begins (its tips relative to its axis).
func (s *phageBio) start(st ambientState) t4Moment {
	psi := t4Spin(st)
	w := s.walk(st)
	p := t4FreePhage(st, s.loops, psi, w, 0, 0)
	return t4Moment{story: true, seed: st.seed, loop: s.loops, psi0: psi, w0: w, yb0: p.yb, tips0: p.tips}
}

func (s *phageBio) advance(st ambientState, tick int) {
	s.vel = st.vel
	if !s.story {
		return
	}
	s.age++
	if s.age >= t4End {
		s.story = false
		s.walkOff += s.w0 + t4PanFor(st.seed, s.loops) - s.walk(st)
		s.loops++
	}
}

func (s *phageBio) send(st ambientState, tick int) {
	s.sent = true
	if s.story {
		return
	}
	// Pose the phage as it was last drawn: Enter's surge of speed came just before this.
	st.vel = s.vel
	m := s.start(st)
	s.story, s.age = true, 0
	s.psi0, s.w0, s.yb0, s.tips0 = m.psi0, m.w0, m.yb0, m.tips0
}

// t4StopTurn is how much further (in ticks of idle turn) the phage turns once it starts to
// land: it slows to a stop over ten ticks.
func t4StopTurn(a float64) float64 {
	if a >= 10 {
		return 5
	}
	return a - float64(a*a)/20
}

// infected poses the infecting phage at the moment's age, and how far the surface has panned.
// t4PanFor is how far the surface slides on as infection loop's ghost is left behind (Å):
// t4Pan, or (variety, per infection) 65–110% of it, so each new phage comes down on a
// different stretch of the cell (never much further: the slide is a slow walk's pace).
func t4PanFor(seed uint32, loop int) float64 {
	v := varyJitter(seed, t4SaltPan, loop)
	if v > 0 {
		v = float64(0.1 * v)
	} else {
		v = float64(0.35 * v)
	}
	return float64(t4Pan * (1 + v))
}

// t4BindOrder is the order infection loop's long fibres bind in: alternating round the
// baseplate (0, 3, 1, 4, 2, 5), or (variety) the same pattern begun at another fibre or run
// the other way round.
func t4BindOrder(seed uint32, loop int) [6]int {
	order := [6]int{0, 3, 1, 4, 2, 5}
	r := varyPick(seed, t4SaltOrder, loop, 12)
	for k := range order {
		i := order[k]
		if r >= 6 {
			i = 6 - i
		}
		order[k] = wrapMod(i+r, 6)
	}
	return order
}

func t4Infected(m t4Moment) (p t4Phage, pan float64) {
	a := float64(m.age)
	pan = float64(t4PanFor(m.seed, m.loop) * dnaSmooth(t4Reset0, t4End, a))
	p = t4Phage{seed: m.seed, fan: m.loop, x: -pan, amp: 1, fade: 1}
	p.psi = m.psi0 + float64(float64(t4IdleSpin*warpIdleDrift)*t4StopTurn(a))
	p.sw = dnaSmooth(t4Switch0, t4Switch1, a)
	p.sf = dnaSmooth(t4Short0, t4Short1, a)
	p.cont = dnaSmooth(t4Con0, t4Con1, a)
	p.amp = 0.75 + float64(0.25*dnaSmooth(t4Digest1, t4Con2, a))
	p.digest = dnaSmooth(t4Con1-2, t4Con1+2, a) * (1 - dnaSmooth(t4Digest1-2, t4Digest1+3, a))
	p.fuse = dnaSmooth(t4Fuse0, t4Fuse1, a)
	inj := clampF((a-t4Inj0)/(t4Inj1-t4Inj0), 0, 1)
	p.full = 1 - inj
	if a >= t4Inj0 && a < t4Inj1+2 {
		p.inject = a - t4Inj0 + 1
	}
	p.ghost = a >= t4Inj1
	p.fade = 1 - dnaSmooth(t4Reset0+4, t4End-20, a)
	surf := t4Surface(p.x)
	p.yb = surf + t4Lerp(m.yb0, t4Landed, dnaSmooth(t4Switch0, t4Switch1, a))
	p.build()
	// The fibres bind in an alternating order, one every two ticks.
	for k, i := range t4BindOrder(m.seed, m.loop) {
		tb := float64(t4Bind0 + 2*k)
		site := p.tipRest(i, t4TipLand)
		from := m.tips0[i].add(t4Vec{p.x, surf, 0})
		p.tips[i] = from.lerp(site, dnaSmooth(tb-4, tb, a))
		if a >= tb {
			p.bound[i] = 1
		}
		if g := a - tb; g >= 0 && g < 3 {
			p.glint[i] = 1 - g/3
		}
	}
	return p, pan
}

func (s *phageBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	v := t4Frame(c, an)
	s.painter.reset(c)
	v.p = &s.painter
	v.clock = st.pos + float64(st.drift*10)
	v.seed = st.seed
	v.specks()
	m := s.moment(st)
	if !m.story {
		p := t4FreePhage(st, s.loops, t4Spin(st), s.walk(st), 0, 0)
		v.envelope(s.walk(st), nil)
		v.drawPhage(&p)
		v.p.gaps(260)
		return
	}
	p, pan := t4Infected(m)
	a := float64(m.age)
	dent := t4Dent{x: p.x, digest: p.digest, bulge: float64(70 * p.fuse)}
	if a >= t4Con0+3 {
		dent.hole = 1
	}
	dent.dimple = dnaSmooth(t4Con0, t4Con0+3, a) * (1 - dnaSmooth(t4Con1, t4Con1+8, a))
	v.envelope(m.w0+pan, []t4Dent{dent})
	v.drawPhage(&p)
	if p.fade > 0 {
		v.flow(&p, clampF((a-t4Inj0)/(t4Inj1-t4Inj0), 0, 1))
	}
	// The puncture: a flash where the tube breaks through the outer membrane.
	if f := a - (t4Con0 + 3); f >= 0 && f < 5 {
		x, y, _ := v.proj(t4Vec{p.x, t4Surface(p.x), 0})
		v.p.c.use(matFlash)
		r := 1 + float64(1.2*f)
		for k := 0; k < 16; k++ {
			ang := 2 * math.Pi * float64(k) / 16
			v.p.over(roundInt(x+float64(r*t4Aspect*math.Cos(ang))), roundInt(y+float64(r*math.Sin(ang))), inkLight, 1-f/5)
		}
	}
	// A new phage drifts down into view as the ghost slides away.
	if a >= t4Arrive0 {
		t := clampF((a-t4Arrive0)/(t4End-4-t4Arrive0), 0, 1)
		// Variety, per infection: it drifts in on a slant, from one side or the other.
		drop := float64(700 * (1 - dnaSmooth(0, 1, t)))
		slant := float64(0.4 * varyJitter(m.seed, t4SaltDrop, m.loop))
		np := t4FreePhage(st, m.loop+1, t4Spin(st), m.w0+pan, float64(slant*drop), drop)
		np.fade = dnaSmooth(0, 0.6, t)
		v.drawPhage(&np)
	}
	v.p.gaps(260)
}

func (s *phageBio) readout(st ambientState, tick int) string {
	m := s.moment(st)
	if !m.story {
		if st.vel > 0.25 {
			return "walking · fibres on LPS"
		}
		return "T4 · 169 kb packed"
	}
	a := m.age
	switch {
	case a < t4Switch0:
		n := 0
		for k := 0; k < 6; k++ {
			if a >= t4Bind0+2*k {
				n++
			}
		}
		return fmt.Sprintf("long fibres bound · %d of 6", n)
	case a < t4Short0+4:
		return "baseplate · hexagon → star"
	case a < t4Con0:
		return "short fibres grip LPS"
	case a < t4Con1:
		return "sheath contracting"
	case a < t4Digest1:
		return "gp5 lysozyme · cell wall"
	case a < t4Inj0:
		return "tube meets inner membrane"
	case a < t4Inj1:
		pct := int(100 * float64(a-t4Inj0) / (t4Inj1 - t4Inj0))
		return fmt.Sprintf("injecting · %d%% of 169 kb", pct)
	case a < t4Reset0:
		return "169 kb delivered"
	}
	return "a new T4 drifts in"
}
