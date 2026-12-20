package pixel

import (
	"fmt"
	"math"
	"strings"
)

// ---------------------------------------------------------------------------------------
// /pixel blackhole shows a Schwarzschild black hole anchored in the vertical center of a deep-
// space system: a lensed galactic dust band and starfield behind it, a distant warm companion
// star feeding a curved tidal gas stream into the outer disk, a silent crescent world orbiting
// behind and in front of the hole, faint polar jets that pulse on infall, and passing objects
// drawn into capture spirals (blackhole_scene.go, blackhole_pass.go). The camera stays locked at
// the iconic near-edge-on view (84.5°, rolled 6°) while the accretion disk itself stays alive
// with Keplerian shear, breathing spiral density waves, magnetic glints, and capture flares.
// Each dot of the lens sends a light ray back towards the hole (blackhole_lens.go) and
// shows what it meets first:
//
//   - the disk's near side, crossing in front of the shadow as a thin streaky band;
//   - the disk's far side, which you could not see in flat space: its light is bent up over
//     the top of the hole into the big arc, and under the bottom into a thinner band;
//   - light that went once or twice round the hole before reaching you: the thin photon ring
//     hugging the shadow;
//   - nothing — the shadow, every ray inside b_c = 3√3 GM/c² falls in;
//   - or the sky behind, whose few faint stars are lensed too (pushed out from the hole, the
//     ones right behind it seen on the far side as well).
//
// The light: each ring of gas radiates the Novikov–Thorne flux F(r), zero at the innermost
// stable orbit (ISCO, 6 GM/c²) and peaking at 9.55; it orbits at Ω = √(M/r³), so the side
// coming towards us (the right) is Doppler-boosted and the receding side dimmed, and all of it is
// redshifted climbing out of the well. With g = ν_obs/ν_emit for each ray (exact for every
// image, from the photon's conserved angular momentum) the observed colour temperature is g·T(r)
// and the bolometric intensity g⁴·F(r) — so one temperature ramp gives both: deep ember red,
// orange, amber, gold, pale cream (white is kept for Enter's hot spot).
//
// The gas: fine streaks along the orbits — each thin ring of gas (a dot of radius) is lit in long
// runs or left dark, its threshold riding with the gas — and brighter clumps (noise in ln r and
// the co-moving angle φ − Ω(r)·t), so the inner gas laps the outer and each clump shears into an
// arc. Clumps live one inner orbit and are re-seeded as they fade (two layers, cross-faded), so
// the pattern never winds up into mush, and nothing is dithered against the screen, so the disk
// flows instead of shimmering.
//
// Idle, the disk turns slowly (an orbit at the ISCO takes ~30 s); typing makes time run faster
// (up to ~9×). Enter lights a hot spot at 7.5 M that laps the hole once (~8 s) and fades: it
// starts just behind the hole, so it shows at once in the arcs over the top and under the
// bottom (a point behind a black hole is smeared towards an Einstein ring), blazes white as it
// swings towards you on the right (g⁴), crosses the band in front of the shadow and catches
// the photon ring on the way — all three image orders, which the readout counts.
//
// Variety (variety.go): each Enter's spot is a little its own — where just behind the hole it
// lights, how bright, plump and sheared it is; sometimes a small second clump rides with it or
// it comes split in two, sometimes its halo burns a shade warmer — on the same 7.5 M orbit. Each
// showing has its own clumps and streaks, and starts its camera lap at its own point in one of
// the opening view's two holds, so it opens on the same view but climbs or dips first.
//
// Facts it keeps: b_c = 3√3 M (the shadow's radius, 5.196 GM/c²); the ISCO at 6 M; the orbits
// of light, d²u/dφ² = 3Mu² − u, integrated exactly (RK4, checked against their first integral,
// the turning points and the weak-field bending 4M/b + 15πM²/4b²); Kepler's Ω = M^½ r^{−3/2};
// the exact g = √(1−3M/r) / (1 + Ω·α·sin i) for every image; I ∝ g⁴F (bolometric); the disk
// opaque, so the first crossing wins; images ordered by the number of half-turns about the hole.
//
// Liberties: the hole doesn't spin (Schwarzschild, not Kerr); as the camera climbs towards
// face-on it backs off a little and its exposure steepens (a photographer's choice, not
// physics), and the band of light that went once round the hole is drawn as the photon ring's
// thread out to 0.7 M from b_c rather than 0.3; the disk is infinitely thin and
// ends at 28 M (softly, from 23 M); brightness goes through a tone curve (I^0.55, then a soft
// saturation) so the receding side doesn't vanish and the bright side keeps its lanes; the
// streaks and clumps are procedural noise, not simulated turbulence; the lensed stars sit at a
// fixed 18 M behind the hole; the higher-order images are narrower than a dot, so dots
// straddling the critical curve are lit if any part of them would be (the photon ring is drawn
// one dot wide); light-travel delays between images are ignored (the hot spot shows in all its
// images at once); and the hot spot laps faster than the gas around it, so you see the whole lap.

const (
	bhIncl      = 84.5 * math.Pi / 180 // the opening inclination (90° is exactly edge-on)
	bhRoll      = -6 * math.Pi / 180   // the opening roll (clockwise)
	bhStretch   = 1.15                 // a dot is a little narrower than it is tall
	bhScale     = 0.34                 // compact enough for the surrounding cosmic system while keeping the shadow & photon ring crisp
	bhHalfW     = 10.0                 // half-width (M) of the bright inner arcs that must fit the open area
	bhHalfH     = 12.5                 // half-height (M) of the whole shape: arc, band, under-band
	bhIdleRate  = 9.2                  // M of disk time per unit of idle drift
	bhTypeRate  = 0.92                 // M of disk time per dot typed
	bhShearT    = 92.0                 // a clump's life (M): one orbit at the ISCO
	bhFlareR    = 7.5                  // the hot spot's orbit (M)
	bhFlareLife = 64                   // ticks for its one lap
	bhToneGamma = 0.55                 // brightness tone curve, at the opening view
	bhSpin      = -1.0                 // the disk turns clockwise seen from above: its right side comes towards us
)

const (
	holeToast = "✦ event horizon · a centered black hole fed by a companion star, an orbiting world & passing objects · typing speeds up the disk · Enter lights a hot spot"
)

// bhView is where the hole sits on a canvas and how big it is drawn.
type bhView struct {
	w, h   int
	cx, cy float64 // the hole's centre (dots)
	s      float64 // dots per M, vertically
}

// Keep the shadow and the bright inner arcs in the open column beside the prose.
// On narrow terminals use the whole chat, just as the standalone gallery does.
func bhViewFor(c *dotCanvas, an spaceAnchor) bhView {
	w, h := float64(c.w), float64(c.h)
	cx, half := w/2, w/2
	top, bottom := an.chatTop, math.Min(an.chatBottom, h)
	if an.r >= 30 && an.bottom-an.top >= 40 && an.cx > w*0.55 {
		cx, half = an.cx, an.r
		top, bottom = an.top, math.Min(an.bottom, h)
	}
	fit := math.Min(half/(bhHalfW*bhStretch), (bottom-top)/(2*bhHalfH))
	// A third of the original linear scale. Keep a legible ring on small
	// terminals and leave room for a flight path on very large displays.
	scale := clampF(float64(fit*bhScale), 1, 3.2)
	return bhView{w: roundInt(2 * half), h: roundInt(bottom - top), cx: cx, cy: (top + bottom) / 2, s: scale}
}

// Keep the black hole anchored steadily in the vertical (and horizontal) center
// of its open field: a supermassive black hole doesn't bob around the sky.
func (v bhView) move(st ambientState, now float64) bhView {
	v.cx = math.Round(v.cx)
	v.cy = math.Round(v.cy)
	return v
}

// Keep each lens in its own coordinates. Beyond 30 M even the outer edge
// of the disk is out of sight. Only the background stars remain there.
func (v bhView) lens() bhView {
	x, y := math.Ceil(30*bhStretch*v.s), math.Ceil(30*v.s)
	return bhView{w: int(2 * x), h: int(2 * y), cx: x, cy: y, s: v.s}
}

// bhMap is the lensing map for one view and camera inclination: for every dot that sees the
// disk, which image it is and where on the disk it looks, plus everything about it that doesn't
// change with time. It can be traced a few rows at a time (buildRows).
type bhMap struct {
	v               bhView
	k               int // inclination bhGridDeg(k)
	si, ci, sr, cr  float64
	s, gamma, ringW float64 // ringW: how far out from b_c light that went round the hole counts as the photon ring; dots per M at this inclination (the camera backs off as it climbs) and the exposure
	next            int     // rows traced so far
	used            int     // when the memo last handed it out
	at              []int32 // per dot: a disk entry below, bhNothing (shadow), or bhSky
	// disk entries
	ord  []int8    // image order: 0 direct, 1 once round, 2 twice
	r    []float64 // radius on the disk (M)
	phiT []float64 // azimuth on the disk, in turns (0 the receding side, ¼ the far side)
	omT  []float64 // Ω, in turns per M of time
	lr   []float64 // ln r
	g4   []float64 // g⁴
	tone []float64 // the tone-mapped brightness g⁴F/F_peak
	ring []bool    // on the photon ring (images that went round the hole, at the critical curve)
	col  []uint8   // colour class of g·T
	ink  []uint8
	rc   []int32 // the thin ring of gas the dot sees (one per dot of radius)
	nth  []int32 // the streak pattern's period round that ring
}

// What a dot sees when it misses the disk.
const (
	bhNothing int32 = -1
	bhSky     int32 = -2
)

// holeScene remembers the lensing maps (a memo: each view and inclination is traced once, most
// of them ahead of time in advance) and the hot spots Enter lit.
type holeScene struct {
	memo   [bhMemoMaps]*bhMap
	uses   int
	view   bhView // the view last drawn, for advance to trace ahead
	seen   bool
	cam    float64 // the camera's clock (bhCycle a lap), run on by advance while the scene is shown
	traced int     // rows draw had to trace itself (rather than advance ahead of time)
	flares [2]bhFlare
}

type bhFlare struct {
	on   bool
	tick int    // when Enter lit it
	look bhLook // where it lit up, and how it looks
}

func (s *holeScene) send(st ambientState, tick int) {
	slot := 0
	if s.flares[0].on && (!s.flares[1].on || s.flares[1].tick < s.flares[0].tick) {
		slot = 1
	}
	s.flares[slot] = bhFlare{on: true, tick: tick, look: bhFlareLook(st, tick)}
}

// bhLook is how one hot spot looks. Its orbit (bhFlareR, so its speed) and its one lap are
// fixed; the rest varies a little from one Enter to the next (seed 0: always the classic spot).
type bhLook struct {
	phi0      float64 // where it lights (turns)
	amp       float64 // its peak brightness
	rad       float64 // its radial size: the Gaussian's 2σ² (M²)
	w0, shear float64 // its length along the orbit as it lights, and how much its lap stretches it (M)
	twin      float64 // a second clump's offset along the orbit (turns; 0, none)
	twinAmp   float64 // the second clump's brightness, a share of the first's…
	twinW     float64 // …and its length
	warm      bool    // its halo pale cream rather than blue-white (its core still white)
}

// bhFlareLook is the look of the hot spot an Enter fired at tick lights. At a varied seed, each
// Enter's spot starts somewhere in 0.31–0.43 turns — every start that still shows it within a
// second or so in both the arc over the top and the band under the bottom — and is a little
// brighter or fainter, plumper or slimmer, sheared more or less; sometimes a small second clump
// rides with it, or it comes split in two; sometimes its halo burns a shade warmer.
func bhFlareLook(st ambientState, tick int) bhLook {
	l := bhLook{phi0: bhFlareStart(st.eventPos), amp: 1.1, rad: 0.7, w0: 1.4, shear: 2.2}
	if st.seed == 0 {
		return l
	}
	key := st.eventKey() ^ tick*7919
	l.phi0 = 0.37 + float64(0.06*st.vary(9072, key))
	l.amp = 1.1 + float64(0.2*st.vary(9073, key))
	l.rad = 0.7 + float64(0.2*st.vary(9074, key))
	l.w0 = 1.4 + float64(0.35*st.vary(9075, key))
	l.shear = 2.2 + float64(0.8*st.vary(9076, key))
	side := 1.0
	if st.chance(9079, key, 0.5) {
		side = -1
	}
	switch k := st.pick(9077, key, 20); {
	case k >= 17: // split in two, nearly alike
		l.twin = side * (0.045 + float64(0.008*st.vary(9078, key)))
		l.twinAmp, l.twinW = 0.85, 1
		l.w0, l.shear = float64(0.8*l.w0), float64(0.8*l.shear)
	case k >= 12: // a small second clump, ahead or behind
		l.twin = side * (0.075 + float64(0.015*st.vary(9078, key)))
		l.twinAmp, l.twinW = 0.55+float64(0.1*st.vary(9080, key)), 0.7
	}
	l.warm = st.chance(9081, key, 0.3)
	return l
}

// bhFlareStart is where a hot spot lights: just behind the hole, a little to the left, so it
// shows at once in the arcs over the top and under the bottom, swings round towards you on the
// right at its brightest, and fades crossing in front of the shadow and away to the left.
func bhFlareStart(seed float64) float64 {
	return 0.33 + float64(0.06*hash01(int(wrapModF(seed*13.7, 1<<20)), 9071))
}

// bhSpot is one hot spot or natural accretion flare in the frame: where it is and how bright.
type bhSpot struct {
	r                     float64 // orbital radius (M); 0 means bhFlareR
	phiT, amp, width, rad float64
	age                   float64
	warm                  bool
	natural               bool // true for organic disk flares (heated gold/cream, never Enter's white flash)
}

// spots lists the hot spots now alight: those remembered, or — if Enter came without a send (a
// preview) — one made up from the event.
func (s *holeScene) spots(st ambientState, tick int) []bhSpot {
	var out []bhSpot
	recent := false
	for _, f := range s.flares {
		if !f.on {
			continue
		}
		age := tick - f.tick
		if age < 0 || age >= bhFlareLife {
			continue
		}
		recent = recent || age < pixelEventTicks
		out = f.look.spots(out, float64(age))
	}
	if st.event > 0 && !recent {
		// Keyed on the event alone: a caller holding tick still mustn't re-roll it each frame.
		out = bhFlareLook(st, 0).spots(out, float64(st.eventAge()))
	}
	return out
}

// spots adds the hot spot age ticks after it lit (and its second clump, if it has one): it
// flares up fast, laps the hole once and fades, stretching along its orbit as it goes
// (Keplerian shear).
func (l bhLook) spots(out []bhSpot, age float64) []bhSpot {
	u := age / bhFlareLife
	env := smoothstep(0, 0.1, u) * (1 - smoothstep(0.62, 1, u))
	sp := bhSpot{phiT: l.phi0 + float64(bhSpin*u), amp: l.amp * env, width: l.w0 + float64(l.shear*u), rad: l.rad, age: age, warm: l.warm}
	out = append(out, sp)
	if l.twin != 0 {
		sp.phiT += l.twin
		sp.amp = float64(sp.amp * l.twinAmp)
		sp.width = float64(sp.width * l.twinW)
		out = append(out, sp)
	}
	return out
}

func drawBlackHoleField(c *dotCanvas, an spaceAnchor, st ambientState) {
	var s holeScene
	s.draw(c, an, st, 0)
}

// bhClock is the disk's time (M): idle drift runs it slowly, typing fast.
func bhClock(st ambientState) float64 {
	return float64(st.drift*bhIdleRate) + float64(st.pos*bhTypeRate)
}

func (s *holeScene) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	_, k, f := bhCamera(s.camNow(st))
	s.drawAt(c, an, st, tick, k, f)
}

// drawAt draws the frame with the camera f of the way from map k to map k+1.
func (s *holeScene) drawAt(c *dotCanvas, an spaceAnchor, st ambientState, tick, k int, f float64) {
	now := float64(tick) + st.part
	field := bhViewFor(c, an)
	v := field.move(st, now)
	scale, _, _ := bhGridLook(v, k)
	if f > 0 {
		next, _, _ := bhGridLook(v, k+1)
		scale = lerpF(scale, next, f)
	}
	v.s = scale

	spots := s.spots(st, tick)
	ambientFlares := field.ambientDiskFlares(st, now)
	jetPower := field.jetPower(st, now, spots)

	v.drawStars(c, st)
	v.drawLensedGalaxy(c, st)
	field.drawCompanion(c, v, st, now, false)
	v.drawJets(c, st, now, jetPower)
	field.drawPlanet(c, v, st, now, false)
	s.drawDisk(c, field.lens(), int(v.cx), int(v.cy), st, tick, k, f, ambientFlares)
	field.drawCompanion(c, v, st, now, true)
	field.drawPlanet(c, v, st, now, true)
	field.drawPass(c, v, st, now)
}

func (s *holeScene) drawDisk(c *dotCanvas, v bhView, cx, cy int, st ambientState, tick, k int, f float64, ambientFlares []bhSpot) {
	s.view, s.seen = v, true
	a := s.lensAt(v, k)
	b := a
	if f > 0 {
		b = s.lensAt(v, k+1)
	}
	t := bhClock(st)
	// Two layers of clumps, each living bhShearT and cross-faded with the other.
	var lay [2]struct {
		tau, w float64
		salt   uint32
	}
	for L := range lay {
		x := (t + float64(L)*bhShearT/2) / bhShearT
		cyc := math.Floor(x)
		f := x - cyc
		sn := math.Sin(math.Pi * f)
		lay[L].tau = float64(f * bhShearT)
		lay[L].w = float64(sn * sn)
		lay[L].salt = st.mix(7100) + uint32(int64(wrapModF(cyc, 1<<20)))*2 + uint32(L)
	}
	// Slow azimuthal spiral wave & accretion tide so the disk evolves organically even at rest.
	wavePhase := t * (2 * math.Pi / 145.0)
	tidePhase := t * (2 * math.Pi / 220.0)
	// Each showing's gas has its own clumps and streaks (the same at seed 0).
	streakSalt, alongSalt := st.mix(7177), st.mix(7178)
	spots := s.spots(st, tick)
	ox, oy := cx-int(v.cx), cy-int(v.cy)
	for d := range a.at {
		x, y := ox+d%v.w, oy+d/v.w
		if x < 0 || y < 0 || x >= c.w || y >= c.h {
			continue
		}
		g, e := bhGasAt(a, b, d, f)
		if e == bhSky {
			continue
		}
		k := y*c.w + x
		// The shadow and even the dark lanes of the opaque disk hide stars.
		c.ink[k], c.mat[k] = inkNone, matNone
		if e == bhNothing {
			continue
		}
		hot, warm := 0.0, 0.0
		for _, sp := range spots {
			glow := bhSpotGlow(&g, sp)
			hot += glow
			if sp.warm {
				warm += glow
			}
		}
		surge := 0.0
		for _, sp := range ambientFlares {
			surge += bhSpotGlow(&g, sp)
		}
		if g.ring {
			if hot > 0.2 {
				c.ink[k], c.mat[k] = inkLight, matBHFlare
				continue
			}
			// The photon ring: light that went round the hole, a thin unbroken thread;
			// brightens slightly to cream when a natural infall flare crosses it.
			col := int(g.col)
			if surge > 0.35 && col < len(bhRamp)-1 {
				col++
			}
			c.ink[k], c.mat[k] = g.ink, bhRamp[col]
			continue
		}
		// Where the gas is: its co-moving angle now.
		th := g.phiT - float64(g.omT*t)
		th -= math.Floor(th)
		// Slow spiral density wave + gentle accretion tide so inner & mid rings breathe and shift.
		spiral := 1.0 + 0.22*math.Sin(float64(2*math.Pi*g.phiT)-float64(3.2*g.lr)+wavePhase) +
			0.12*math.Sin(float64(4*math.Pi*g.phiT)-float64(5.0*g.lr)+tidePhase)
		// Brightness saturates softly, so even the brightest gas keeps a few dark lanes.
		v := float64(0.93*(1-math.Exp(-float64(1.5*g.tone)*bhClumps(&g, &lay)*spiral))) + hot + 0.65*surge
		// Each thin ring of gas has its own threshold, varying slowly along the orbit and
		// travelling with the gas: a ring is lit in long runs — the streaks — whose ends sweep
		// round as the clumps pass.
		rc := int(g.rc)
		along := bhNoiseP(float64(rc)*0.61, float64(th*float64(g.nth)), int(g.nth), alongSalt)
		thr := 0.05 + float64(0.9*(float64(0.7*hash01(rc, streakSalt))+float64(0.3*along)))
		if v <= thr {
			continue
		}
		if hot > 0.2 {
			// The hot spot: its gas glows white-hot, along the same streaks.
			ink, mat := inkNear, matBHWhite
			if warm > float64(0.5*hot) {
				mat = matBHCream // a warmer spot: its halo the disk's own hottest colour
			}
			if hot > 0.55 {
				ink, mat = inkLight, matBHFlare
			}
			c.ink[k], c.mat[k] = ink, mat
			continue
		}
		col := int(g.col)
		if (v > 0.84 || surge > 0.28) && col < len(bhRamp)-1 {
			col++ // brightest streaks and infall surges run hotter
		}
		if surge > 0.58 && col < len(bhRamp)-1 {
			col++
		}
		ink := g.ink
		if surge > 0.45 && ink < inkNear {
			ink = inkNear
		}
		c.ink[k], c.mat[k] = ink, bhRamp[col]
	}
}

// bhGas is the gas one dot sees, as the shading needs it.
type bhGas struct {
	r, phiT, omT, lr, g4, tone float64
	ring                       bool
	ord                        int8
	col, ink                   uint8
	rc, nth                    int32
}

func (m *bhMap) gas(i int) bhGas {
	return bhGas{r: m.r[i], phiT: m.phiT[i], omT: m.omT[i], lr: m.lr[i], g4: m.g4[i], tone: m.tone[i],
		ring: m.ring[i], ord: m.ord[i], col: m.col[i], ink: m.ink[i], rc: m.rc[i], nth: m.nth[i]}
}

// bhGasAt is what dot k sees with the camera f of the way from map a to map b: e ≥ 0 and the gas
// if it sees the disk, else e says what it sees instead. Each dot swaps from one map to the next
// at its own fixed moment, so the picture dissolves from one inclination to the next. (Gliding
// each dot's place on the disk between the two maps instead was tried: it changed more dots a
// tick, not fewer — the streaks' dither re-rolls wherever a dot's ring changes.)
func bhGasAt(a, b *bhMap, k int, f float64) (bhGas, int32) {
	e, m := a.at[k], a
	if f > 0 && bhPick(a, k, f) {
		e, m = b.at[k], b
	}
	if e < 0 {
		return bhGas{}, e
	}
	return m.gas(int(e)), e
}

// bhStreakPeriod is the streak pattern's period round ring rc: a streak every ~16 dots.
func bhStreakPeriod(rcF float64) int32 {
	return int32(math.Max(5, math.Round(float64(2*math.Pi)*float64(rcF+0.5)/16)))
}

// bhClumps is the brightness the gas's clumps give dot i (mean about 1): smooth noise in ln r
// and the co-moving angle, elongated along the orbit, in two cross-faded layers whose shear is
// bounded by their lifetime.
func bhClumps(g *bhGas, lay *[2]struct {
	tau, w float64
	salt   uint32
}) float64 {
	clump := 0.0
	for _, L := range lay {
		if L.w < 0.01 {
			continue
		}
		th := g.phiT - float64(g.omT*L.tau)
		a := bhNoiseP(float64(g.lr*11), float64(th*7), 7, L.salt)
		b := bhNoiseP(float64(g.lr*29), float64(th*17), 17, L.salt+1)
		clump += float64(L.w * (float64(0.6*a) + float64(0.4*b)))
	}
	return 0.24 + float64(1.52*clump)
}

// bhSpotGlow is how much a hot spot lights the gas g (Doppler-boosted like the gas around it).
func bhSpotGlow(g *bhGas, sp bhSpot) float64 {
	spotR := sp.r
	if spotR <= 0 {
		spotR = bhFlareR
	}
	dr := g.r - spotR
	if dr > 2.8 || dr < -2.8 || sp.amp <= 0 {
		return 0
	}
	d := g.phiT - sp.phiT
	d -= math.Round(d)
	arc := float64(d*2*math.Pi) * spotR
	e := float64(float64(dr*dr)/sp.rad) + float64(arc*arc)/float64(sp.width*sp.width)
	if e > 9 {
		return 0
	}
	return float64(sp.amp*math.Exp(-e)) * g.g4
}

// bhNoiseP is smooth 2-D value noise in [0, 1), periodic in y with period p, FMA-safe.
func bhNoiseP(x, y float64, p int, salt uint32) float64 {
	xi, yi := math.Floor(x), math.Floor(y)
	sx, sy := chrSmooth(0, 1, x-xi), chrSmooth(0, 1, y-yi)
	ix, iy := int(xi), wrapMod(int(yi), p)
	iy1 := wrapMod(iy+1, p)
	h := func(i, j int) float64 { return hash01(i*73856093^j*19349663, salt) }
	top := lerpF(h(ix, iy), h(ix+1, iy), sx)
	bot := lerpF(h(ix, iy1), h(ix+1, iy1), sx)
	return lerpF(top, bot, sy)
}

// bhRamp is the colour temperature ramp, coolest first.
var bhRamp = [...]pixelMat{matBHEmber, matBHRed, matBHOrange, matBHAmber, matBHGold, matBHPale, matBHCream}

// bhColour is the ramp class for an observed temperature (1 = the disk's hottest ring, at rest).
func bhColour(tau float64) uint8 {
	for k, edge := range [...]float64{0.42, 0.52, 0.63, 0.76, 0.9, 1.06} {
		if tau < edge {
			return uint8(k)
		}
	}
	return uint8(len(bhRamp) - 1)
}

// bhHit is where a ray meets the disk.
type bhHit struct {
	ord             int
	r, phi, g, a, b float64
}

// bhTraceRay follows the ray arriving at screen offset (a, be) (in M, in the disk's own unrolled
// frame: a along the line of nodes, be up) back to its first crossing of the disk.
func bhTraceRay(a, be, si, ci float64) (bhHit, bool) {
	b := math.Hypot(a, be)
	if b < 1e-6 {
		return bhHit{}, false
	}
	sp, cp := be/b, a/b
	// The ray's plane holds the line of sight and the screen direction (cp, sp); it meets the
	// disk's plane every half-turn from φ0.
	// (From below the plane, ci < 0, the first crossing comes round the other way.)
	phi0 := wrapModF(math.Pi/2+math.Atan2(float64(si*sp), ci), math.Pi)
	if phi0 < 1e-12 {
		phi0 = math.Pi // crossing at the observer: the next one is behind the hole
	}
	for n := 0; n < 3; n++ {
		phi := phi0 + float64(float64(n)*math.Pi)
		u := bhU(b, phi)
		if u <= 0 || u >= 0.5 {
			break // escaped, or fallen in
		}
		if u < 1/bhRout || u > 1/bhRin {
			continue // through the gap inside the ISCO, or past the disk's edge
		}
		r := 1 / u
		sf, cf := math.Sin(phi), math.Cos(phi)
		az := math.Atan2(float64(float64(sf*sp)*ci)-float64(cf*si), float64(sf*cp))
		return bhHit{ord: n, r: r, phi: az, g: bhRedshift(r, float64(bhSpin*a), si), a: a, b: b}, true
	}
	return bhHit{}, false
}

// bhNewMap starts the lensing map for view v at inclination bhGridDeg(k) (nothing traced yet).
func bhNewMap(v bhView, k int) *bhMap { return bhReuseMap(nil, v, k) }

// bhReuseMap is bhNewMap reusing an old map's storage (if old isn't nil), so tracing ahead tick
// after tick doesn't keep allocating megabytes.
func bhReuseMap(old *bhMap, v bhView, k int) *bhMap {
	i, r := bhGridRad(k), bhGridRoll(k)
	m := &bhMap{v: v, k: k, si: math.Sin(i), ci: math.Cos(i), sr: math.Sin(r), cr: math.Cos(r)}
	m.s, m.gamma, m.ringW = bhGridLook(v, k)
	if old != nil && cap(old.at) >= v.w*v.h {
		m.at = old.at[:v.w*v.h]
		m.ord, m.r, m.phiT, m.omT, m.lr = old.ord[:0], old.r[:0], old.phiT[:0], old.omT[:0], old.lr[:0]
		m.g4, m.tone, m.ring, m.col, m.ink = old.g4[:0], old.tone[:0], old.ring[:0], old.col[:0], old.ink[:0]
		m.rc, m.nth = old.rc[:0], old.nth[:0]
		*old = bhMap{} // the old map is gone: nothing may read it any more
	} else {
		m.at = make([]int32, v.w*v.h)
	}
	return m
}

// bhBuild traces a whole map.
func bhBuild(v bhView, k int) *bhMap {
	m := bhNewMap(v, k)
	m.finish()
	return m
}

func (m *bhMap) finish() int { return m.buildRows(m.v.h) }

// buildRows traces up to n more rows of the map — every dot once (and dots straddling the
// critical curve a few times across their width, keeping the brightest light they'd catch) —
// and says how many it traced.
func (m *bhMap) buildRows(n int) int {
	v := m.v
	si, ci, sr, cr := m.si, m.ci, m.sr, m.cr
	sc := m.s
	dot := 1 / sc // a dot, in M
	bright := func(h bhHit) float64 {
		g2 := float64(h.g * h.g)
		return float64(g2*g2) * bhFlux(h.r)
	}
	done := 0
	for ; done < n && m.next < v.h; done++ {
		y := m.next
		m.next++
		for x := 0; x < v.w; x++ {
			dx := (float64(x) + 0.5 - v.cx) / float64(sc*bhStretch)
			dy := (v.cy - float64(y) - 0.5) / sc
			a := float64(dx*cr) + float64(dy*sr)
			be := float64(dy*cr) - float64(dx*sr)
			b := math.Hypot(a, be)
			k := int32(y*v.w + x)
			m.at[k] = bhNothing
			if b > bhRout*1.25 {
				m.at[k] = bhSky
				continue
			}
			h, ok := bhTraceRay(a, be, si, ci)
			if d := b - bhBc; d > -dot && d < dot && (!ok || h.ord > 0) {
				// Straddling the critical curve (and not covered by the disk in front): sample
				// across the dot, and right at the curve, where the higher images pile up.
				for _, db := range [...]float64{-0.5, -0.25, 0.25, 0.5, 1e-1, 1e-2, 1e-3, 1e-4} {
					nb := b + float64(db*dot)
					if db < 0.2 && db > 0 {
						nb = bhBc + db
						if nb < b-0.5*dot || nb > b+0.5*dot {
							continue
						}
					}
					hs, oks := bhTraceRay(float64(a*nb)/b, float64(be*nb)/b, si, ci)
					if oks && (!ok || bright(hs) > bright(h)) {
						h, ok = hs, true
					}
				}
			}
			if !ok {
				if b > bhBc {
					m.at[k] = bhSky
				}
				continue
			}
			m.addDisk(k, h)
		}
	}
	return done
}

func (m *bhMap) addDisk(k int32, h bhHit) {
	f := bhFlux(h.r) / bhFluxPeak
	g2 := float64(h.g * h.g)
	g4 := float64(g2 * g2)
	edge := 1 - smoothstep(bhRout-5, bhRout, h.r) // the disk thins out at its edge
	tone := math.Pow(float64(g4*f)*edge, m.gamma)
	tau := h.g * math.Sqrt(math.Sqrt(f)) // observed temperature, T ∝ F^¼
	lr := math.Log(h.r)
	ring := h.ord > 0 && h.b-bhBc < math.Max(m.ringW, 1.6/m.s)
	ink := inkFar
	switch {
	case ring:
		ink = inkLight
	case tone > 0.75:
		ink = inkNear
	case tone > 0.4:
		ink = inkMid
	}
	rcF := math.Floor(float64(h.r * m.v.s)) // the view's own scale, not the camera's zoom: the gas's rings stay put as it backs off
	m.at[k] = int32(len(m.ord))
	m.ord = append(m.ord, int8(h.ord))
	m.r = append(m.r, h.r)
	m.phiT = append(m.phiT, wrapModF(h.phi/(2*math.Pi), 1))
	m.omT = append(m.omT, bhSpin/float64(float64(h.r*math.Sqrt(h.r))*2*math.Pi))
	m.lr = append(m.lr, lr)
	m.g4 = append(m.g4, g4)
	m.tone = append(m.tone, tone)
	m.ring = append(m.ring, ring)
	m.col = append(m.col, bhColour(tau))
	m.ink = append(m.ink, ink)
	m.rc = append(m.rc, int32(rcF))
	m.nth = append(m.nth, bhStreakPeriod(rcF))
}

// Stars and a faint diagonal galactic dust band stay fixed on the sky and are
// gravitationally lensed by the black hole via the 18 M source-plane projection.
// Nearby stars and dust behind the hole bend into secondary Einstein images.
func (v bhView) drawStars(c *dotCanvas, st ambientState) {
	paintLensed := func(x, y float64, ink uint8, mat pixelMat, secondary bool) {
		r := math.Hypot(x/bhStretch, y) / v.s
		if r == 0 {
			return
		}
		scale := bhStarRadius(r) / r
		c.use(mat)
		c.set(int(math.Floor(v.cx+float64(x*scale))), int(math.Floor(v.cy+float64(y*scale))), ink)
		if secondary && r < 24 {
			s2 := -bhStarRadius(-r) / r
			c.use(matBHStarDim)
			c.set(int(math.Floor(v.cx+float64(x*s2))), int(math.Floor(v.cy+float64(y*s2))), inkFar)
		}
	}

	// Faint diagonal Milky Way dust band crossing behind the black hole, visibly
	// warped around the Einstein ring.
	dustSalt := st.mix(7420)
	dustN := max(48, c.w*c.h/320)
	cosTilt, sinTilt := math.Cos(0.42), math.Sin(0.42)
	bandW := math.Max(14.0, float64(c.h)*0.14)
	for i := 0; i < dustN; i++ {
		along := (hash01(i, dustSalt) - 0.5) * float64(c.w+c.h) * 0.92
		// Triangular-ish Gaussian spread across the band so the core is subtly denser.
		spread := (hash01(i, dustSalt+1) + hash01(i, dustSalt+2) - 1.0) * bandW
		x := along*cosTilt - spread*sinTilt
		y := along*sinTilt + spread*cosTilt
		mat := matShoreStar
		if hash01(i, dustSalt+3) < 0.35 {
			mat = matBHStarDim
		} else if hash01(i, dustSalt+4) < 0.08 {
			mat = matBHEmber
		}
		paintLensed(x, y, inkFar, mat, hash01(i, dustSalt+5) < 0.35)
	}

	salt := st.mix(7401)
	starN := max(40, c.w*c.h/460)
	for i := 0; i < starN; i++ {
		x := float64(hash01(i, salt)*float64(c.w)) - v.cx
		y := float64(hash01(i, salt+1)*float64(c.h)) - v.cy
		bright := hash01(i, salt+2) < 0.22
		ink, mat := inkFar, matBHStarDim
		if bright {
			ink, mat = inkMid, matBHStar
		}
		paintLensed(x, y, ink, mat, true)
	}
}

// b - 18·deflection(b) = r increases monotonically outside the shadow.
func bhStarRadius(r float64) float64 {
	if r > 40 {
		return r + 72/r // weak-field deflection ≈ 4/b
	}
	lo, hi := bhBc, math.Max(0, r)+14
	for range 12 {
		b := (lo + hi) / 2
		if b-18*(bhEscape(b)-math.Pi) < r {
			lo = b
		} else {
			hi = b
		}
	}
	return (lo + hi) / 2
}

// readout is the HUD figure: the hot spot while it's alight (its orbital speed and how many of
// its images are on screen), otherwise the camera's inclination, the ISCO's laps, and how fast
// time is running.
func (s *holeScene) readout(st ambientState, tick int) string {
	if spots := s.spots(st, tick); len(spots) > 0 {
		v := math.Sqrt(1 / (bhFlareR - 2)) // the local orbital speed, √(M/(r − 2M)) in c
		if n := s.images(st, spots); n > 0 {
			word := "images"
			if n == 1 {
				word = "image"
			}
			return fmt.Sprintf("hot spot · %.2fc · %d %s", v, n, word)
		}
		return fmt.Sprintf("hot spot · %.2fc at %.1fM", v, bhFlareR)
	}
	t := bhClock(st)
	period := 2 * math.Pi * math.Pow(bhRin, 1.5) // ≈ 92.3 M
	laps := int(math.Floor(t / period))
	lap := fmt.Sprintf("%d", laps)
	if laps >= 100000 {
		lap = fmt.Sprintf("%dk", laps/1000)
	}
	deg, _, _ := bhCamera(s.camNow(st))
	incl := strings.TrimSuffix(fmt.Sprintf("%.1f", deg), ".0")
	if st.vel <= 0 {
		return fmt.Sprintf("i = %s° · ISCO orbit %s", incl, lap)
	}
	rate := float64(IdleDrift*bhIdleRate) + float64(st.vel*bhTypeRate)
	return fmt.Sprintf("i = %s° · orbit %s · ×%.0f", incl, lap, rate/float64(IdleDrift*bhIdleRate))
}

// images counts the image orders (direct, once round, twice round) in which the hot spots
// show, on the map of the view last drawn nearest the camera now.
func (s *holeScene) images(st ambientState, spots []bhSpot) int {
	if !s.seen {
		return 0
	}
	_, k, f := bhCamera(s.camNow(st))
	if f >= 0.5 {
		k++
	}
	var m *bhMap
	for _, o := range s.memo {
		if o != nil && o.v == s.view && o.k == k && o.next == o.v.h {
			m = o
		}
	}
	if m == nil {
		return 0
	}
	var seen [3]bool
	for i := range m.ord {
		g := m.gas(i)
		for _, sp := range spots {
			if bhSpotGlow(&g, sp) > 0.2 { // drawn in the hot spot's colours
				seen[m.ord[i]] = true
			}
		}
	}
	n := 0
	for _, ok := range seen {
		if ok {
			n++
		}
	}
	return n
}
