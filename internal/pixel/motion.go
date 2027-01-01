package pixel

import (
	"fmt"
	"math"
)

// Motion is the scenes' shared clock: distance typed (Pos), throttle (Vel), idle drift, the
// Enter micro-event and real-time ticks — plus the memory of the stateful scenes (blackhole,
// abyss). Everything a scene draws is a function of it.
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
	Day             int     // the calendar day (DayNumber), for the weather that changes daily; the host sets it, 0 is the classic day
	Seed            uint32  // picks each showing's small details (variety.go); 0 is the classic scene
	part            float64 // how far into the next tick Advance has gone (0 ≤ part < 1)
	rainWind        float64 // how far the rain has blown sideways: its slant times each bit it fell (weather.go)
	velEase         float64 // Vel eased over about half a second: the weather swells and settles by it (weather.go)

	hole    holeScene    // the black hole's lensing maps and hot spots (blackhole.go)
	holeHD  holeScene    // HD-resolution lensing map cache (hd_blackhole.go)
	fluid   holeFluid    // the disk as a fluid (flat_blackhole.go)
	hdBuf   hdScratch    // reusable pixel/image buffers for FrameHD (hd.go)
	bio     bioScenes    // abyss (bio.go)
	jupiter jupiterScene // the planet, and where comets struck it (flat_jupiter.go)
	yard    henYard      // the chickens, and the corn they're after (chickens.go)
	fold    sheepFold    // the sheep and their dog (sheep.go)
	wire    sparrowWire  // the sparrows, and the wire they sit on (sparrows.go)
	ducks   duckPond     // the ducks, their oats and their wakes (ducks.go)
	claw    clawGame     // the claw machine (claw.go)
	diner   dinerNight   // the diner: who has had coffee, and the traffic (diner.go)
	held    triviaHeld   // the last event note, kept up long enough to read (trivia.go)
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
// its flourish.
func (mo *Motion) Send(scene Scene, active bool) {
	mo.Vel = math.Max(mo.Vel, pixelSendBoost)
	mo.Event = pixelEventTicks
	mo.EventPos = mo.Pos
	if !active {
		return
	}
	mo.Sends++
	if scene == SceneHole {
		mo.hole.send(mo.state(scene), mo.Tick)
	}
	if scene == SceneJupiter {
		mo.jupiter.send(mo.state(scene), mo.Tick)
	}
	switch scene {
	case SceneChickens:
		mo.yard.send(mo.Seed)
	case SceneSheep:
		mo.fold.send(mo.Seed)
	case SceneSparrows:
		mo.wire.send(mo.Seed)
	case SceneDucks:
		mo.ducks.send(mo.Seed)
	case SceneClaw:
		mo.claw.send(mo.Seed, mo.Day)
	case SceneDiner:
		mo.diner.send(mo.Seed)
	}
	if b := mo.bio.of(scene); b != nil {
		b.send(mo.state(scene), mo.Tick)
	}
}

// Step advances one tick.
func (mo *Motion) Step(scene Scene, active bool) { mo.Advance(scene, active, 1) }

// Advance moves the scene on by ticks, which may be a fraction (a tick is 120ms).
func (mo *Motion) Advance(scene Scene, active bool, ticks float64) {
	rain := scene == SceneRain
	for ticks > 0 {
		var fell float64
		if rain {
			fell = rainFall(mo.state(scene))
		}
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
		if active {
			mo.liven(scene, step*yardTick)
		}
		if whole {
			mo.tickSkies(scene, active)
		}
		mo.glide(step, whole)
		if rain {
			// The rain blows sideways by its slant for as far as it fell: a gust turns the
			// drops rather than shoving the whole sky over.
			st := mo.state(scene)
			mo.rainWind += float64(rainLean(st) * (rainFall(st) - fell))
		}
	}
}

// liven moves the animals and the machines on by secs, livelier the faster you type.
func (mo *Motion) liven(scene Scene, secs float64) {
	typing := clampF(mo.TypedEase/MaxVel*2, 0, 1)
	switch scene {
	case SceneChickens:
		mo.yard.advance(secs, typing, mo.Seed)
	case SceneSheep:
		mo.fold.advance(secs, typing, mo.Seed)
	case SceneSparrows:
		mo.wire.advance(secs, typing, mo.Seed)
	case SceneDucks:
		mo.ducks.advance(secs, typing, mo.Seed)
	case SceneClaw:
		mo.claw.advance(secs, mo.Seed, mo.Day)
	case SceneDiner:
		mo.diner.advance(secs, typing, mo.Seed)
	}
}

func (mo *Motion) tickSkies(scene Scene, active bool) {
	if b := mo.bio.of(scene); active && b != nil {
		b.advance(mo.state(scene), mo.Tick)
	}
	if active && scene == SceneHole {
		mo.hole.advance(mo.state(scene), mo.Tick)
	}
	if active && scene == SceneJupiter {
		mo.jupiter.advance(mo.state(scene))
	}
	if active {
		mo.holdTrivia(scene)
	}
}

func (mo *Motion) glide(step float64, whole bool) {
	mo.TypedEase += float64((mo.Typed - mo.TypedEase) * (step / (pixelEaseTicks + step)))
	if mo.TypedEase < 1e-4 {
		mo.TypedEase = 0
	}
	mo.velEase += float64((mo.Vel - mo.velEase) * (step / (pixelEaseTicks + step)))
	if mo.velEase < 1e-4 {
		mo.velEase = 0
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
	mo.Typed = min(float64(mo.Typed*pixelFriction)-pixelDrag, mo.Vel)
	if mo.Typed < pixelStopVel {
		mo.Typed = 0
	}
}

// Reset forgets the stateful scenes' memory.
func (mo *Motion) Reset() {
	mo.hole = holeScene{}
	mo.holeHD = holeScene{}
	mo.bio = bioScenes{}
	mo.jupiter = jupiterScene{}
	mo.yard = henYard{}
	mo.fold = sheepFold{}
	mo.wire = sparrowWire{}
	mo.ducks = duckPond{}
	mo.claw = clawGame{}
	mo.diner = dinerNight{}
	mo.Sends = 0
}

// DriftFor is the idle drift that moves this scene's frame (0 for scenes that hold still).
func (mo *Motion) DriftFor(scene Scene) float64 {
	if Drifts(scene) {
		return mo.Drift
	}
	return 0
}

func (mo *Motion) state(scene Scene) ambientState {
	return ambientState{pos: mo.Pos, drift: mo.DriftFor(scene), wind: mo.rainWind, vel: mo.Vel, velEase: mo.velEase, eased: true, event: mo.Event, eventPos: mo.EventPos, seed: mo.Seed, typed: mo.Typed, typedPos: mo.TypedPos, typedEase: mo.TypedEase, part: mo.part, sends: mo.Sends, day: mo.Day}
}

// Anchor is where a scene centres itself: the open area beside the chat text and the whole
// chat area, in dots (2 per terminal column, 4 per row).
type Anchor = spaceAnchor

// NewAnchor builds an Anchor: the open area's centre (cx, cy) and horizontal half-width r,
// its top and bottom (below any floating cards), and the whole chat area's top and bottom.
func NewAnchor(cx, cy, r, top, bottom, chatTop, chatBottom float64) Anchor {
	return spaceAnchor{cx: cx, cy: cy, r: r, top: top, bottom: bottom, chatTop: chatTop, chatBottom: chatBottom}
}

// WithCards tells the scene that cards float over the anchor's right-most width dots.
func (an spaceAnchor) WithCards(width float64) Anchor {
	an.cards = width
	return an
}

// BehindText tells the scene that the chat's text covers its middle, and only its right is open.
func (an spaceAnchor) BehindText() Anchor {
	an.behind = true
	return an
}

// CenteredAnchor centres a scene on a cols×rows canvas with no chat text beside it.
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

// SkyLabel is text a scene writes into the sky, placed whole or not at all.
type SkyLabel struct {
	Col, Row int
	Text     string
	Ink      uint8
	Mat      Mat
}

// Frame draws one frame of scene on a cols×rows cell grid.
func (mo *Motion) Frame(scene Scene, cols, rows int, an Anchor, blips []Blip) ([]Cell, []SkyLabel) {
	c := newDotCanvas(cols*2, rows*4)
	st := mo.state(scene)
	switch scene {
	case SceneEmbers:
		drawEmbersField(c, an, st)
	case SceneIcefish:
		drawIcefishField(c, an, st)
	case ScenePond:
		drawPondField(c, an, st)
	case SceneShore:
		drawShoreField(c, an, st)
	case SceneAurora:
		drawAuroraField(c, an, st)
	case SceneRain:
		drawRainField(c, an, st)
	case SceneFireflies:
		drawFirefliesField(c, an, st)
	case SceneSnow:
		drawSnowField(c, an, st)
	case SceneVending:
		drawVendingField(c, an, st)
	case SceneTrain:
		drawTrainField(c, an, st)
	case SceneSteam:
		drawSteamField(c, an, st)
	case SceneAbyss:
		mo.bio.of(scene).draw(c, an, st, mo.Tick)
	case SceneJupiter:
		mo.jupiter.draw(c, an, st, mo.Tick)
	case SceneChickens:
		mo.yard.draw(c, an, st)
	case SceneSheep:
		mo.fold.draw(c, an, st)
	case SceneSparrows:
		mo.wire.draw(c, an, st)
	case SceneDucks:
		mo.ducks.draw(c, an, st)
	case SceneClaw:
		mo.claw.draw(c, an, st)
	case SceneDiner:
		mo.diner.draw(c, an, st)
	default:
		mo.hole.draw(c, an, mo.state(SceneHole), mo.Tick)
	}
	return c.cells(), nil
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

// Animated reports scenes whose frame changes every tick even at rest.
func Animated(scene Scene) bool {
	return bioAnimated(scene)
}

// Readout is the scene's live HUD figure.
func (mo *Motion) Readout(scene Scene, blips []Blip) string {
	st := ambientState{pos: mo.Pos, drift: mo.Drift, vel: mo.Vel, event: mo.Event, eventPos: mo.EventPos, seed: mo.Seed, typed: mo.Typed, typedPos: mo.TypedPos, typedEase: mo.TypedEase, sends: mo.Sends, day: mo.Day}
	e := st.energy()
	moving := mo.Vel > 0
	switch scene {
	case SceneHole:
		return mo.hole.readout(mo.state(scene), mo.Tick)
	case SceneEmbers:
		return embersReadout(st)
	case SceneIcefish:
		return icefishReadout(st)
	case ScenePond:
		return pondReadout(st)
	case SceneShore:
		return shoreReadout(st.typedEnergy())
	case SceneAurora:
		return fmt.Sprintf("kp %d", 1+int(e*8))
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
	case SceneFireflies:
		if !moving {
			return "dusk"
		}
		return "stirring"
	case SceneSnow:
		depth := math.Min(7, st.drift*0.01+st.pos*0.004)
		if e > 0.45 {
			return fmt.Sprintf("blizzard · %.1f cm", depth*2)
		}
		return fmt.Sprintf("%.1f cm", depth*2)
	case SceneVending:
		return vendingReadout(st)
	case SceneTrain, SceneSteam:
		return trainReadout(st)
	case SceneAbyss:
		return mo.bio.of(scene).readout(st, mo.Tick)
	case SceneJupiter:
		return mo.jupiter.readout(st, mo.Tick)
	case SceneChickens:
		return mo.yard.readout(st)
	case SceneSheep:
		return mo.fold.readout(st)
	case SceneSparrows:
		return mo.wire.readout()
	case SceneDucks:
		return mo.ducks.readout(st)
	case SceneClaw:
		return mo.claw.readout()
	case SceneDiner:
		return mo.diner.readout()
	}
	return ""
}

// Status is the scene's corner HUD: a caption and its live figure (may be empty).
func (mo *Motion) Status(scene Scene, blips []Blip) (caption, figure string) {
	if !Drifts(scene) {
		scene = DefaultScene
	}
	return Title(scene), mo.Readout(scene, blips)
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

// MatHex is a material's colour on a dark background.
func MatHex(m Mat) (hex string, ok bool) {
	if m == matHero || m == matNone || int(m) >= int(matCount) {
		return "", false
	}
	h := pixelPaletteDark[m][periodNight]
	return h, h != ""
}

// ShadeHex scales a #RRGGBB colour's channels by f (f < 1 darkens; light themes use 0.62).
func ShadeHex(hex string, f float64) string { return shadeHex(hex, f) }

// InkHex is an ink's grey on a dark background (dxh's dark theme).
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

// WebHex is a dot's colour on a standalone dark page.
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

// Warm is kept for callers that pre-warm scenes; no current scene needs pre-warming.
func Warm() {}
