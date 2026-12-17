package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel ripple: water drops falling into a still basin with a live 2D surface-wave
// simulation. Every droplet falls from above, impacts the water with a tiny luminous crown,
// and injects a crater into a 160×104 damped wave-equation heightfield whose concentric
// ripples travel outward, constructively and destructively interfere where fronts cross,
// and glint under moonlight from the upper left.
//
// At rest, a lone drop falls every few seconds so the surface breathes calmly. Typing
// increases the drop rate smoothly with your speed (with organic spatial and size
// randomness): slow typing brings a gentle patter, fast typing brings a lively shower of
// crisscrossing interference rings. Enter drops a much larger, heavier droplet that carves
// a deep crater, throws up a splash crown of arcing beads (some landing nearby to spark
// secondary mini-ripples), and sends bold waves across the entire basin.

const (
	rippleToast    = "✦ ripple · the faster you type, the more drops hit the water · Enter drops a big one"
	rippleAnimated = true

	ripMaxDrops    = 36
	ripMaxSplashes = 48

	ripIdleDropRate   = 0.020 // ~1 calm ambient drop every ~6s at rest
	ripBigSplashTicks = 42    // ticks an Enter heavy drop stays highlighted in trivia/readout
)

type ripFallingDrop struct {
	active bool
	gx, gy float64 // impact point in wave-grid coords
	z      float64 // height above surface (grid units; hits at <= 0)
	vz     float64 // downward speed (grid units / tick)
	radius float64 // crater radius in grid cells
	amp    float64 // wave impulse amplitude
	big    bool    // Enter's heavy droplet
}

type ripSplashBead struct {
	active    bool
	gx, gy    float64 // horizontal position in wave-grid coords
	vx, vy    float64 // horizontal drift (grid units / tick)
	z, vz     float64 // vertical arc above water (hits back down at z <= 0)
	big       bool
	secondary bool // if true, spawns a delicate mini-ripple when it lands back on the water
}

type rippleBio struct {
	fld          *ripField
	rng          uint32
	seed         uint32
	dropCredit   float64
	nextThresh   float64
	prevTypedPos float64
	drops        [ripMaxDrops]ripFallingDrop
	splashes     [ripMaxSplashes]ripSplashBead
	recentX      [3]float64
	recentY      [3]float64
	recentN      int
	recentDrops  float64 // exponentially smoothed drops/sec for HUD readout
	totalDrops   int
	lastBigTick  int // tick of most recent Enter heavy drop (-9999 if none)
	warmed       bool
}

func (s *rippleBio) nextRand() uint32 {
	x := s.rng
	if x == 0 {
		x = 0x6D2B79F5
	}
	x ^= x << 13
	x ^= x >> 17
	x ^= x << 5
	s.rng = x
	return x
}

func (s *rippleBio) rand01() float64 {
	return float64(s.nextRand()&0xFFFFFF) / float64(1<<24)
}

func (s *rippleBio) ensure(st ambientState) {
	if s.fld != nil && s.seed == st.seed {
		return
	}
	seedMix := uint32(0x9E3779B9) ^ (st.seed * 0x85EBCA6B)
	if seedMix == 0 {
		seedMix = 0x9E3779B9
	}
	*s = rippleBio{
		fld:          newRipField(),
		rng:          seedMix,
		seed:         st.seed,
		nextThresh:   0.85,
		prevTypedPos: st.typedPos,
		lastBigTick:  -9999,
	}
	// Pre-warm with one calm expanding ring so the opening frame feels serene and liquid.
	cx1, cy1 := s.pickDropSpot(false)
	s.fld.injectDrop(cx1, cy1, 2.3, 0.95)
	for i := 0; i < 16; i++ {
		s.fld.step()
	}
	s.warmed = true
}

// pickDropSpot chooses an organic random impact point on the water surface while avoiding
// crowding the very edge or landing right on top of the last couple of drops.
func (s *rippleBio) pickDropSpot(centerBiased bool) (gx, gy float64) {
	marginX := float64(ripSponge + 10)
	marginY := float64(ripSponge + 8)
	minX, maxX := marginX, float64(ripW)-marginX
	minY, maxY := marginY, float64(ripH)-marginY
	if centerBiased {
		// Enter's heavy drop aims near the middle third with pleasant randomness.
		cx, cy := float64(ripW)*0.5, float64(ripH)*0.5
		spanX, spanY := float64(ripW)*0.22, float64(ripH)*0.20
		gx = cx + (s.rand01()-0.5)*2*spanX
		gy = cy + (s.rand01()-0.5)*2*spanY
		return clampF(gx, minX, maxX), clampF(gy, minY, maxY)
	}
	bestX, bestY := minX+s.rand01()*(maxX-minX), minY+s.rand01()*(maxY-minY)
	bestDist := -1.0
	// Best-of-3 blue-noise-style rejection so consecutive drops scatter naturally.
	for attempt := 0; attempt < 3; attempt++ {
		x := minX + s.rand01()*(maxX-minX)
		y := minY + s.rand01()*(maxY-minY)
		dMin := 1e9
		n := min(s.recentN, len(s.recentX))
		for i := 0; i < n; i++ {
			dx, dy := x-s.recentX[i], y-s.recentY[i]
			d := math.Hypot(dx, dy)
			if d < dMin {
				dMin = d
			}
		}
		if n == 0 || dMin > bestDist {
			bestDist = dMin
			bestX, bestY = x, y
		}
	}
	slot := s.recentN % len(s.recentX)
	s.recentX[slot], s.recentY[slot] = bestX, bestY
	s.recentN++
	return bestX, bestY
}

func (s *rippleBio) spawnDrop(big bool) {
	slot := -1
	for i := range s.drops {
		if !s.drops[i].active {
			slot = i
			break
		}
	}
	if slot < 0 {
		// Overwrite the oldest non-big slot if saturated.
		slot = 0
		for i := range s.drops {
			if !s.drops[i].big {
				slot = i
				break
			}
		}
	}
	gx, gy := s.pickDropSpot(big)
	if big {
		// Enter's heavy drop: bigger teardrop falling from higher up, deep wide crater.
		s.drops[slot] = ripFallingDrop{
			active: true,
			gx:     gx,
			gy:     gy,
			z:      20.0 + s.rand01()*5.0,
			vz:     5.0 + s.rand01()*0.8,
			radius: 3.8 + s.rand01()*0.8,
			amp:    2.1 + s.rand01()*0.5,
			big:    true,
		}
		return
	}
	// Regular typing / ambient drop: varied size, strength, and short drop height.
	sizeMix := s.rand01()
	s.drops[slot] = ripFallingDrop{
		active: true,
		gx:     gx,
		gy:     gy,
		z:      9.0 + s.rand01()*8.0,
		vz:     4.6 + s.rand01()*1.4,
		radius: 1.55 + sizeMix*1.05,
		amp:    0.55 + sizeMix*0.45,
		big:    false,
	}
}

func (s *rippleBio) spawnSplash(gx, gy float64, big bool) {
	count := 2
	if big {
		count = 5
	}
	baseAngle := s.rand01() * 2 * math.Pi
	for k := 0; k < count; k++ {
		slot := -1
		for i := range s.splashes {
			if !s.splashes[i].active {
				slot = i
				break
			}
		}
		if slot < 0 {
			break
		}
		ang := baseAngle + (float64(k)/float64(count))*2*math.Pi + (s.rand01()-0.5)*0.45
		spd := 0.7 + s.rand01()*0.7
		vz := 1.5 + s.rand01()*0.9
		secondary := false
		if big {
			spd = 1.2 + s.rand01()*1.3
			vz = 2.6 + s.rand01()*1.5
			secondary = k < 2 // two crown beads splash back down into subtle secondary rings
		}
		s.splashes[slot] = ripSplashBead{
			active:    true,
			gx:        gx + math.Cos(ang)*0.6,
			gy:        gy + math.Sin(ang)*0.6,
			vx:        math.Cos(ang) * spd,
			vy:        math.Sin(ang) * spd,
			z:         0.6,
			vz:        vz,
			big:       big,
			secondary: secondary,
		}
	}
}

func (s *rippleBio) advance(st ambientState, tick int) {
	s.ensure(st)

	// Measure typing speed & newly typed distance.
	e := st.typedEnergy()
	deltaTyped := st.typedPos - s.prevTypedPos
	if deltaTyped < 0 {
		deltaTyped = 0
	}
	s.prevTypedPos = st.typedPos

	// Drop rate scales smoothly with typing speed: tranquil trickle at rest,
	// crisp distinct drops when typing fast without turning into noisy chop.
	rate := ripIdleDropRate + 0.12*e + 0.65*e*e
	s.dropCredit += rate + deltaTyped*0.06

	spawnedThisTick := 0
	for s.dropCredit >= s.nextThresh && spawnedThisTick < 2 {
		s.dropCredit -= s.nextThresh
		// Randomize next spacing ±35% so drops never feel mechanical.
		s.nextThresh = 0.65 + s.rand01()*0.70
		s.spawnDrop(false)
		spawnedThisTick++
	}
	if s.dropCredit > 1.5 {
		s.dropCredit = 1.5
	}

	// Advance falling drops and inject impacts when they hit z <= 0.
	impacts := 0
	for i := range s.drops {
		d := &s.drops[i]
		if !d.active {
			continue
		}
		d.vz += 1.05 // gravity acceleration
		d.z -= d.vz
		if d.z <= 0 {
			d.active = false
			s.fld.injectDrop(d.gx, d.gy, d.radius, d.amp)
			s.spawnSplash(d.gx, d.gy, d.big)
			s.totalDrops++
			impacts++
			if d.big {
				s.lastBigTick = tick
			}
		}
	}

	// Advance arcing splash crown beads; secondary big-drop beads splash back down into mini-ripples.
	for i := range s.splashes {
		p := &s.splashes[i]
		if !p.active {
			continue
		}
		p.gx += p.vx
		p.gy += p.vy
		p.z += p.vz
		p.vz -= 0.95 // gravity
		if p.z <= 0 {
			p.active = false
			if p.secondary && p.gx > ripSponge && p.gx < ripW-ripSponge && p.gy > ripSponge && p.gy < ripH-ripSponge {
				s.fld.injectDrop(p.gx, p.gy, 1.35, 0.42+s.rand01()*0.22)
			}
		}
	}

	// Exponential moving average of drops/sec (8.33 ticks/sec at 120ms/tick).
	instRate := float64(impacts) * (1000.0 / 120.0)
	s.recentDrops = s.recentDrops*0.86 + instRate*0.14

	// Advance 2D surface wave equation.
	for sub := 0; sub < ripSubSteps; sub++ {
		s.fld.step()
	}
}

func (s *rippleBio) send(st ambientState, tick int) {
	s.ensure(st)
	s.spawnDrop(true)
	s.lastBigTick = tick
}

func (s *rippleBio) readout(st ambientState, tick int) string {
	if s.fld == nil {
		return "still water"
	}
	if s.lastBigTick >= 0 && tick-s.lastBigTick < 18 {
		return "heavy drop · splash"
	}
	e := st.typedEnergy()
	peak := s.fld.peakAmplitude()
	switch {
	case e >= 0.70 || s.recentDrops >= 8.0:
		return fmt.Sprintf("shower · %.0f drops/s", math.Max(s.recentDrops, 4+e*10))
	case e >= 0.25 || s.recentDrops >= 2.2:
		return fmt.Sprintf("patter · %.1f/s", math.Max(s.recentDrops, 1.5+e*5))
	case peak >= 0.55:
		return "interference"
	case peak >= 0.14:
		return "rippling"
	default:
		return "still water"
	}
}

// --- trivia -------------------------------------------------------------------------------

const rippleBigNote = "A heavy drop carves a deep cavity in the surface; as it collapses, a splash crown and secondary droplets launch rings that interfere with the primary wave."

var rippleNotes = []string{
	"Each ripple solves the 2D wave equation on a 160×104 surface grid: where two crests meet, their heights add cleanly (constructive interference).",
	"Water ripples are driven by gravity at long wavelengths and surface tension at short ones — capillary ripples outrun the deeper trough behind them.",
	"Typing faster raises the drop rate with randomized spacing and drop sizes; pressing Enter plunges a heavier droplet straight into the basin.",
	"The highlights on every ring come from 3D surface normals catching moonlight from the upper left, so crests gleam on one side and shade on the other.",
}

func triviaRipple(mo *Motion, st ambientState) (event string, standing []string) {
	standing = rippleNotes
	s := &mo.bio.ripple
	if s.fld != nil && s.lastBigTick >= 0 && mo.Tick-s.lastBigTick < ripBigSplashTicks {
		return rippleBigNote, standing
	}
	return "", standing
}
