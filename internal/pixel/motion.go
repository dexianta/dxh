package pixel

import (
	"fmt"
	"math"
)

// Motion is the scenes' shared clock: distance typed (Pos), throttle (Vel), idle drift, the
// Enter micro-event and real-time ticks — plus the memory of the stateful scenes (the nebula's
// births and supernovae, Jupiter's comet scars). Everything a scene draws is a function of it.
//
// The physics is tuned per tick (dxh ticks every 120 ms): call Step once per tick, Key per
// keystroke and Send on Enter.
type Motion struct {
	Pos, Vel, Drift float64
	Typed           float64 // the throttle from typing alone: Vel without Enter's surge, for scenes that follow typing calmly
	TypedPos        float64 // the distance typed at that throttle: Pos without Enter's surge (a clock typing alone moves)
	TypedEase       float64 // Typed eased over about half a second: follows typing without each keystroke's jolt
	Event           int     // micro-event ticks left after Enter
	EventPos        float64 // Pos when the micro-event fired
	Sends           int     // Enters while the scene was shown, since it was picked (the ice fisher's catch count)
	Tick            int
	Seed            uint32  // picks each showing's small details (variety.go); 0 is the classic scene
	part            float64 // how far into the next tick Advance has gone (0 ≤ part < 1)

	nebula    nebulaSky
	jupiter   jupiterSky
	supernova supernovaSky
	starlings flock
	hole      holeScene  // the black hole's lensing maps and hot spots (blackhole.go)
	bio       bioScenes  // dna, neuron, mitosis, physarum, turing, ants, abyss (bio.go)
	held      triviaHeld // the last event note, kept up long enough to read (trivia.go)
}

// EventTicks is the micro-event's length in ticks; IdleDrift is the drift added per tick.
const (
	EventTicks = pixelEventTicks
	IdleDrift  = warpIdleDrift
)

// Key feeds the throttle for one keystroke (edit: a deletion, which nudges it less).
func (mo *Motion) Key(edit bool) {
	impulse := pixelImpulseKey
	if edit {
		impulse = pixelImpulseEdit
	}
	mo.Vel = math.Min(MaxVel, mo.Vel+impulse)
	mo.Typed = math.Min(MaxVel, mo.Typed+impulse)
}

// Send fires the micro-event (Enter): a surge of speed plus, while the scene is shown (active),
// its flourish — the nebula's heaviest star goes supernova, a comet strikes Jupiter, a falcon
// dives through the starlings.
func (mo *Motion) Send(scene Scene, active bool) {
	mo.Vel = math.Max(mo.Vel, pixelSendBoost)
	mo.Event = pixelEventTicks
	mo.EventPos = mo.Pos
	if !active {
		return
	}
	mo.Sends++
	mo.seedSkies()
	switch scene {
	case SceneNebula:
		mo.nebula.detonate(mo.nebulaTime(scene), mo.Tick)
	case SceneJupiter:
		mo.jupiter.impact(jupiterDays(mo.Pos, mo.DriftFor(scene)), mo.Tick)
	case SceneSupernova:
		mo.supernova.detonate(mo.Pos, mo.DriftFor(scene))
	case SceneStarlings:
		mo.starlings.strike()
	case SceneHole:
		mo.hole.send(mo.state(scene), mo.Tick)
	}
	if b := mo.bio.of(scene); b != nil {
		b.send(mo.state(scene), mo.Tick)
	}
}

// Step advances one tick: the event counts down, a shown (active) drifting scene keeps its
// idle drift, the nebula records births and natural supernovae, and position integrates the
// throttle as friction glides it to a calm stop.
func (mo *Motion) Step(scene Scene, active bool) { mo.Advance(scene, active, 1) }

// Advance moves the scene on by ticks, which may be a fraction (a tick is 120ms). The idle
// drift and the distance typed move continuously, so a terminal drawing more often than once
// a tick shows them gliding rather than stepping; what changes in whole ticks (the event
// countdown, the throttle easing off, the skies that keep a memory) changes as each tick
// completes. From a whole tick, Advance(1) is exactly one Step.
func (mo *Motion) Advance(scene Scene, active bool, ticks float64) {
	for ticks > 0 {
		step := math.Min(ticks, 1-mo.part)
		ticks -= step
		mo.part += step
		whole := mo.part >= 1-1e-9
		if whole {
			mo.part = 0
			mo.Tick++
			if mo.Event > 0 {
				mo.Event--
			}
		}
		if active && Drifts(scene) {
			mo.Drift += float64(warpIdleDrift * step)
		}
		if whole {
			mo.tickSkies(scene, active)
		}
		mo.glide(step, whole)
	}
}

// tickSkies steps the scenes that keep a memory, once a tick.
func (mo *Motion) tickSkies(scene Scene, active bool) {
	mo.seedSkies()
	if active && scene == SceneNebula {
		mo.nebula.advance(mo.nebulaTime(scene), mo.Tick)
	}
	if active && scene == SceneStarlings {
		mo.starlings.advance(murSteps(mo.Vel), smoothstep(0, MaxVel*0.85, mo.Vel))
	}
	if b := mo.bio.of(scene); active && b != nil {
		b.advance(mo.state(scene), mo.Tick)
	}
	if active && scene == SceneHole {
		mo.hole.advance(mo.state(scene), mo.Tick)
	}
	if active {
		mo.holdTrivia(scene)
	}
}

// glide carries the position on at the current throttle for part of a tick; friction eases
// the throttle off once a tick, gliding it to a calm stop.
func (mo *Motion) glide(step float64, whole bool) {
	// The eased throttle closes on Typed a little every step (a first-order lag of about half a
	// second), so a shape that grows with typing swells and settles instead of jumping on each
	// keystroke. Plain arithmetic, so it comes out the same on every platform.
	mo.TypedEase += float64((mo.Typed - mo.TypedEase) * (step / (pixelEaseTicks + step)))
	if mo.TypedEase < 1e-4 {
		mo.TypedEase = 0
	}
	if mo.Vel <= 0 {
		mo.Vel, mo.Typed = 0, 0
		return
	}
	mo.Pos += float64(mo.Vel * step)
	mo.TypedPos += float64(mo.Typed * step)
	if !whole {
		return
	}
	mo.Vel = mo.Vel*pixelFriction - pixelDrag
	if mo.Vel < pixelStopVel {
		mo.Vel = 0
	}
	// Typing's own throttle eases off the same way (written so no platform fuses it).
	mo.Typed = min(float64(mo.Typed*pixelFriction)-pixelDrag, mo.Vel) // never above the throttle
	if mo.Typed < pixelStopVel {
		mo.Typed = 0
	}
}

// Reset forgets the stateful scenes' memory (a fresh nebula, Jupiter without scars, the
// supernova back on its own clock, a new flock).
func (mo *Motion) Reset() {
	mo.nebula = nebulaSky{}
	mo.jupiter = jupiterSky{}
	mo.supernova = supernovaSky{}
	mo.starlings = flock{}
	mo.hole = holeScene{}
	mo.bio = bioScenes{}
	mo.Sends = 0
}

// DriftFor is the idle drift that moves this scene's frame (0 for scenes that hold still).
func (mo *Motion) DriftFor(scene Scene) float64 {
	if Drifts(scene) {
		return mo.Drift
	}
	return 0
}

func (mo *Motion) nebulaTime(scene Scene) float64 {
	return mo.Pos + mo.DriftFor(scene)*nebulaIdleRate
}

func (mo *Motion) state(scene Scene) ambientState {
	return ambientState{pos: mo.Pos, drift: mo.DriftFor(scene), vel: mo.Vel, event: mo.Event, eventPos: mo.EventPos, seed: mo.Seed, typed: mo.Typed, typedPos: mo.TypedPos, typedEase: mo.TypedEase, part: mo.part, sends: mo.Sends}
}

// Anchor is where a scene centres itself: the open area beside the chat text and the whole
// chat area, in dots (2 per terminal column, 4 per row).
type Anchor = spaceAnchor

// NewAnchor builds an Anchor: the open area's centre (cx, cy) and horizontal half-width r,
// its top and bottom (below any floating cards), and the whole chat area's top and bottom.
func NewAnchor(cx, cy, r, top, bottom, chatTop, chatBottom float64) Anchor {
	return spaceAnchor{cx: cx, cy: cy, r: r, top: top, bottom: bottom, chatTop: chatTop, chatBottom: chatBottom}
}

// CenteredAnchor centres a scene on a cols×rows canvas with no chat text beside it (a
// standalone view, like the web gallery).
func CenteredAnchor(cols, rows int) Anchor {
	h := float64(rows) * 4
	return spaceAnchor{cx: float64(cols), cy: h / 2, r: math.Min(float64(cols)*0.8, 140),
		top: 0, bottom: h, chatTop: 0, chatBottom: h}
}

// Blip is a session a scene can show (State 0 idle, 1 working, 2 needs you, 3 failed); no
// current scene uses them.
type Blip struct {
	ID, Name string
	State    int
}

// Cell is one terminal cell of a frame: braille dot bits (0 = empty; the glyph is
// U+2800 + Bits), the winning ink and its material (colour).
type Cell struct {
	Bits uint8
	Ink  uint8
	Mat  Mat
}

// SkyLabel is text a scene writes into the sky, placed whole or not at all (no current scene
// writes any).
type SkyLabel struct {
	Col, Row int
	Text     string
	Ink      uint8
	Mat      Mat
}

// Frame draws one frame of scene on a cols×rows cell grid: cells row by row, and any labels
// (none of today's scenes write any).
func (mo *Motion) Frame(scene Scene, cols, rows int, an Anchor, blips []Blip) ([]Cell, []SkyLabel) {
	c := newDotCanvas(cols*2, rows*4)
	st := mo.state(scene)
	switch scene {
	case SceneNeon:
		drawNeonField(c, an, st)
	case SceneRain:
		drawRainField(c, an, st)
	case SceneShore:
		drawShoreField(c, an, st)
	case ScenePond:
		drawPondField(c, an, st)
	case SceneEmbers:
		drawEmbersField(c, an, st)
	case SceneIcefish:
		drawIcefishField(c, an, st)
	case SceneRocket:
		drawRocketField(c, an, st)
	case SceneCurrents:
		drawCurrentsField(c, an, st)
	case SceneAurora:
		drawAuroraField(c, an, st)
	case SceneFireflies:
		drawFirefliesField(c, an, st)
	case SceneStarlings:
		drawStarlingsField(c, an, st, &mo.starlings)
	case SceneSnow:
		drawSnowField(c, an, st)
	case SceneGalaxy:
		drawGalaxyField(c, an, st)
	case SceneEuropa:
		drawEuropaField(c, an, st)
	case SceneQuasar:
		drawQuasarField(c, an, st)
	case SceneSupernova:
		drawSupernovaField(c, an, st, &mo.supernova)
	case SceneHole:
		mo.hole.draw(c, an, st, mo.Tick)
	case ScenePulsar:
		drawPulsarField(c, an, st)
	case SceneBinary:
		drawBinaryField(c, an, st)
	case SceneComet:
		drawCometField(c, an, st)
	case SceneSaturn:
		drawSaturnField(c, an, st)
	case SceneJupiter:
		drawJupiterField(c, an, st, &mo.jupiter, mo.Tick)
	case SceneEarth:
		drawEarthField(c, an, st)
	case SceneNebula:
		drawNebulaField(c, an, st, &mo.nebula, mo.Tick)
	case SceneCollision:
		drawCollisionField(c, an, st)
	case SceneTransit:
		drawTransitField(c, an, st)
	case SceneDNA, SceneNeuron, SceneMitosis, ScenePhysarum, SceneTuring, SceneAnts, SceneAbyss,
		SceneChromatin, SceneOrbital,
		SceneAntenna, SceneLorenz, SceneMandelbrot, SceneChirp,
		SceneJulia, SceneApollonian, ScenePenrose, ScenePrimes, SceneSunflower, SceneFourier, SceneZeta, SceneHopf, SceneTesseract, SceneRipple:
		mo.bio.of(scene).draw(c, an, st, mo.Tick)
	default:
		drawWarpSky(c, mo.state(SceneWarp))
	}
	return c.cells(), nil // no current scene writes labels into the sky
}

func (c *dotCanvas) cells() []Cell {
	cols, rows := c.w/2, c.h/4
	cells := make([]Cell, cols*rows)
	for row := 0; row < rows; row++ {
		for col := 0; col < cols; col++ {
			bits, ink, mat := c.cell(col, row)
			cells[row*cols+col] = Cell{Bits: uint8(bits), Ink: ink, Mat: mat}
		}
	}
	return cells
}

// Animated reports scenes whose frame changes every tick even at rest (real-time flashes,
// shocks and impacts), so a renderer mustn't reuse a cached frame for them.
func Animated(scene Scene) bool {
	return scene == SceneNebula || scene == SceneJupiter || scene == SceneStarlings || bioAnimated(scene)
}

// Readout is the scene's live HUD figure ("P 33 ms", "Io's shadow on Jupiter", …).
func (mo *Motion) Readout(scene Scene, blips []Blip) string {
	st := ambientState{pos: mo.Pos, drift: mo.Drift, vel: mo.Vel, event: mo.Event, eventPos: mo.EventPos, seed: mo.Seed, typed: mo.Typed, typedPos: mo.TypedPos, typedEase: mo.TypedEase, sends: mo.Sends}
	e := st.energy()
	moving := mo.Vel > 0
	switch scene {
	case SceneNeon:
		if !moving {
			return "cruising"
		}
		return fmt.Sprintf("%.0f km/h", 60+e*180)
	case SceneRain:
		switch {
		case e < 0.15:
			return "drizzle"
		case e < 0.45:
			return "rain"
		case e < 0.8:
			return "heavy rain"
		default:
			return "downpour"
		}
	case SceneShore:
		return shoreReadout(st.typedEnergy())
	case ScenePond:
		return pondReadout(st)
	case SceneEmbers:
		return embersReadout(st)
	case SceneIcefish:
		return icefishReadout(st)
	case SceneRocket:
		return rocketReadout(st)
	case SceneCurrents:
		if !moving {
			return "calm"
		}
		return fmt.Sprintf("%.0f kn", 4+e*36)
	case SceneAurora:
		return fmt.Sprintf("kp %d", 1+int(e*8))
	case SceneFireflies:
		if !moving {
			return "dusk"
		}
		return "stirring"
	case SceneStarlings:
		return starlingsReadout(st, &mo.starlings)
	case SceneSnow:
		depth := math.Min(7, st.drift*0.01+st.pos*0.004)
		if e > 0.45 {
			return fmt.Sprintf("blizzard · %.1f cm", depth*2)
		}
		return fmt.Sprintf("%.1f cm", depth*2)
	case SceneGalaxy:
		return fmt.Sprintf("%.0f Myr", (st.pos*0.012+st.drift*0.02)/(2*math.Pi)*250)
	case SceneEuropa:
		return europaReadout(st.pos, st.drift, st.vel)
	case ScenePulsar:
		return pulsarReadout(st.vel, st.event > 0)
	case SceneQuasar:
		return quasarReadout(st)
	case SceneSupernova:
		return supernovaReadout(st, &mo.supernova)
	case SceneBinary:
		return binaryReadout(st.pos, st.drift, st.vel)
	case SceneComet:
		return cometReadout(st.pos, st.drift, st.vel)
	case SceneSaturn:
		return saturnReadout(st.pos, st.drift, st.vel, st.seed)
	case SceneJupiter:
		return jupiterReadout(st.pos, st.drift, &mo.jupiter, mo.Tick)
	case SceneEarth:
		return earthReadout(st.pos, st.drift)
	case SceneNebula:
		return nebulaReadout(st.pos+st.drift*nebulaIdleRate, &mo.nebula, mo.Tick)
	case SceneCollision:
		return collisionReadout(st.pos, st.drift)
	case SceneTransit:
		return transitReadout(st.pos, st.drift, st.vel, st.seed)
	case SceneDNA, SceneNeuron, SceneMitosis, ScenePhysarum, SceneTuring, SceneAnts, SceneAbyss,
		SceneChromatin, SceneOrbital,
		SceneAntenna, SceneLorenz, SceneMandelbrot, SceneChirp,
		SceneJulia, SceneApollonian, ScenePenrose, ScenePrimes, SceneSunflower, SceneFourier, SceneZeta, SceneHopf, SceneTesseract, SceneRipple:
		return mo.bio.of(scene).readout(st, mo.Tick)
	case SceneHole:
		return mo.hole.readout(mo.state(scene), mo.Tick)
	}
	return ""
}

// Status is the scene's corner HUD: a caption (the scene's title, or warp's "hyperspace 7.4"
// / "holding") and its live figure ("P 33 ms"; may be empty).
func (mo *Motion) Status(scene Scene, blips []Blip) (caption, figure string) {
	switch {
	case scene != SceneWarp && Drifts(scene):
		return Title(scene), mo.Readout(scene, blips)
	case mo.Vel > 0:
		label := "warp"
		if Boost(mo.Vel, 0) >= 0.5 {
			label = "hyperspace"
		}
		return fmt.Sprintf("%s %.1f", label, 1+mo.Vel/MaxVel*8), ""
	default:
		return "holding", fmt.Sprintf("%.2f ly", mo.Pos/4000)
	}
}

// --- colour -----------------------------------------------------------------------------

// Mat is what a dot is made of; MatHex gives its colour.
type Mat = pixelMat

// Inks, faintest to brightest. InkHero is drawn in the harness accent colour.
const (
	InkNone  = inkNone
	InkFar   = inkFar
	InkMid   = inkMid
	InkNear  = inkNear
	InkHero  = inkHero
	InkLight = inkLight
)

// MatHex is a material's colour on a dark background. ok is false for dots that take their
// ink's theme grey (or, for the hero, the harness accent) instead of a fixed colour.
func MatHex(m Mat) (hex string, ok bool) {
	if m == matHero || m == matNone || int(m) >= int(matCount) {
		return "", false
	}
	h := pixelPaletteDark[m][periodNight]
	return h, h != ""
}

// ShadeHex scales a #RRGGBB colour's channels by f (f < 1 darkens; light themes use 0.62).
func ShadeHex(hex string, f float64) string { return shadeHex(hex, f) }

// InkHex is an ink's grey on a dark background (dxh's dark theme); ok is false for the hero
// (drawn in the accent colour) and for no ink.
func InkHex(ink uint8) (hex string, ok bool) {
	switch ink {
	case inkFar:
		return "#30363D", true
	case inkMid:
		return "#586069", true
	case inkNear:
		return "#8B949E", true
	case inkLight:
		return "#FFFFFF", true
	}
	return "", false
}

// WebHex is a dot's colour on a standalone dark page: its material's colour, else its ink's
// grey, with the hero in accent.
func WebHex(ink uint8, m Mat, accent string) string {
	if h, ok := MatHex(m); ok {
		return h
	}
	if h, ok := InkHex(ink); ok {
		return h
	}
	return accent
}

// MatCount is the number of materials (for flattened palettes).
const MatCount = int(matCount)

// Warm runs the collision scene's N-body simulation now. Otherwise it starts in the
// background on the scene's first frame (which shows just stars until it's done). Safe to
// call more than once.
func Warm() { collisionRun() }
