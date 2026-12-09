package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

const (
	pixelArtSettingKey   = "pixel_art"
	pixelSceneSettingKey = "pixel_scene"
	pixelColorSettingKey = "pixel_color" // "mono" = greys + harness accent; default full colour
	pixelEventTicks      = 18            // micro-event length (ticks) after Enter
)

type pixelSceneKind string

const (
	pixelSceneWarp      pixelSceneKind = "warp"      // global starfield behind the chat
	pixelSceneEuropa    pixelSceneKind = "europa"    // mission-tour trajectory plot behind the chat
	pixelSceneHole      pixelSceneKind = "blackhole" // black hole behind the chat
	pixelScenePulsar    pixelSceneKind = "pulsar"    // neutron star sweeping its beams
	pixelSceneBinary    pixelSceneKind = "binary"    // twin stars spiralling to a merger
	pixelSceneComet     pixelSceneKind = "comet"     // comet on its orbit round the sun
	pixelSceneJupiter   pixelSceneKind = "jupiter"   // Jupiter, the Great Red Spot and the Galilean moons
	pixelSceneSaturn    pixelSceneKind = "saturn"    // ringed planet with a probe diving through the rings
	pixelSceneEarth     pixelSceneKind = "earth"     // Earth from orbit, day into night
	pixelSceneNebula    pixelSceneKind = "nebula"    // star nursery: pillars of gas, newborn stars
	pixelSceneCollision pixelSceneKind = "collision" // two galaxies merging (N-body)
	pixelSceneTransit   pixelSceneKind = "transit"   // planets crossing a star, with its light curve
	pixelSceneGalaxy    pixelSceneKind = "galaxy"    // spiral galaxy
	pixelSceneNeon      pixelSceneKind = "neon"      // synthwave grid
	pixelSceneAurora    pixelSceneKind = "aurora"    // northern lights
	pixelSceneRain      pixelSceneKind = "rain"      // rainstorm
	pixelSceneSnow      pixelSceneKind = "snow"      // snowfall / blizzard
	pixelSceneCurrents  pixelSceneKind = "currents"  // flow field
	pixelSceneFireflies pixelSceneKind = "fireflies" // wandering lights
	pixelSceneRadar     pixelSceneKind = "radar"     // sessions as blips
	pixelSceneDisco     pixelSceneKind = "disco"     // dance room behind the chat
)

// pixelSceneOrder is the click-to-cycle order (and the /pixel option order).
var pixelSceneOrder = []pixelSceneKind{
	pixelSceneWarp,
	pixelSceneEuropa,
	pixelSceneHole,
	pixelScenePulsar,
	pixelSceneBinary,
	pixelSceneComet,
	pixelSceneSaturn,
	pixelSceneJupiter,
	pixelSceneEarth,
	pixelSceneNebula,
	pixelSceneCollision,
	pixelSceneTransit,
	pixelSceneGalaxy,
	pixelSceneNeon,
	pixelSceneAurora,
	pixelSceneRain,
	pixelSceneSnow,
	pixelSceneCurrents,
	pixelSceneFireflies,
	pixelSceneRadar,
	pixelSceneDisco,
}

// pixelSceneAlias maps a /pixel argument (or a persisted value) to a scene.
func pixelSceneAlias(raw string) (pixelSceneKind, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "warp", "space", "stars", "starfield", "hyperspace":
		return pixelSceneWarp, true
	case "europa", "clipper", "tour", "trajectory", "orbit", "orbits", "planets", "solar", "system", "orrery":
		return pixelSceneEuropa, true
	case "blackhole", "black-hole", "hole", "singularity", "horizon":
		return pixelSceneHole, true
	case "pulsar", "neutron", "neutronstar", "lighthouse", "magnetar":
		return pixelScenePulsar, true
	case "binary", "twin", "twins", "binarystar", "binary-star", "merger", "kilonova", "inspiral":
		return pixelSceneBinary, true
	case "comet", "halley", "tail":
		return pixelSceneComet, true
	case "jupiter", "jovian", "galilean", "io", "ganymede", "callisto", "redspot", "red-spot", "grs", "sl9":
		return pixelSceneJupiter, true
	case "saturn", "rings", "ringed", "cassini":
		return pixelSceneSaturn, true
	case "earth", "iss", "planet", "home", "blue":
		return pixelSceneEarth, true
	case "nebula", "pillars", "nursery", "creation":
		return pixelSceneNebula, true
	case "collision", "merger-galaxies", "antennae", "collide", "mice", "tidal":
		return pixelSceneCollision, true
	case "transit", "exoplanet", "exoplanets", "kepler", "lightcurve", "planet-hunter":
		return pixelSceneTransit, true
	case "galaxy", "spiral", "milkyway":
		return pixelSceneGalaxy, true
	case "neon", "synthwave", "outrun", "grid", "retro":
		return pixelSceneNeon, true
	case "aurora", "borealis", "northern", "lights":
		return pixelSceneAurora, true
	case "rain", "storm", "rainstorm", "thunder":
		return pixelSceneRain, true
	case "snow", "blizzard", "winter", "snowfall":
		return pixelSceneSnow, true
	case "currents", "current", "flow", "wind", "flowfield":
		return pixelSceneCurrents, true
	case "fireflies", "firefly", "glow":
		return pixelSceneFireflies, true
	case "radar", "sonar", "scope":
		return pixelSceneRadar, true
	case "disco", "party", "club", "dance", "dancefloor":
		return pixelSceneDisco, true
	}
	return "", false
}

func parsePixelScene(raw string) pixelSceneKind {
	if s, ok := pixelSceneAlias(raw); ok {
		return s
	}
	return pixelSceneWarp
}

func nextPixelScene(cur pixelSceneKind) pixelSceneKind {
	for i, s := range pixelSceneOrder {
		if s == cur {
			return pixelSceneOrder[(i+1)%len(pixelSceneOrder)]
		}
	}
	return pixelSceneWarp
}

func pixelSceneLabel(s pixelSceneKind) string {
	if s == "" {
		return string(pixelSceneWarp)
	}
	return string(s)
}

// pixelSceneTitle is the quiet gallery-label caption in the corner HUD.
func pixelSceneTitle(s pixelSceneKind) string {
	switch s {
	case pixelSceneHole:
		return "event horizon"
	case pixelSceneWarp, pixelSceneEuropa, pixelScenePulsar, pixelSceneBinary, pixelSceneComet,
		pixelSceneSaturn, pixelSceneJupiter, pixelSceneEarth, pixelSceneNebula, pixelSceneCollision, pixelSceneTransit, pixelSceneGalaxy, pixelSceneNeon, pixelSceneAurora,
		pixelSceneRain, pixelSceneSnow, pixelSceneCurrents, pixelSceneFireflies, pixelSceneRadar,
		pixelSceneDisco:
		return string(s)
	default:
		return string(pixelSceneWarp)
	}
}

// --- Throttle physics (typing = energy) ------------------------------------------------

const (
	pixelImpulseKey  = 0.42 // dots/tick added per typed character
	pixelImpulseEdit = 0.15 // backspace / deletions nudge it a little
	pixelMaxVel      = 3.2
	pixelFriction    = 0.86 // per 120ms tick → ~3s glide from cruising speed
	pixelDrag        = 0.01
	pixelStopVel     = 0.04
	pixelSendBoost   = 2.4
)

// noteTypingActivity feeds the throttle on each composer edit.
func (m *Model) noteTypingActivity(delta float64) {
	if delta <= 0 {
		return
	}
	impulse := pixelImpulseKey
	if delta < 0.08 {
		impulse = pixelImpulseEdit
	}
	m.pixelVel = math.Min(pixelMaxVel, m.pixelVel+impulse)
	now := time.Now()
	m.pixelKeyTimes = append(m.pixelKeyTimes, now)
	if len(m.pixelKeyTimes) > 96 {
		m.pixelKeyTimes = append(m.pixelKeyTimes[:0], m.pixelKeyTimes[len(m.pixelKeyTimes)-96:]...)
	}
}

// triggerPixelSendEvent fires the scene's micro-event when a prompt is sent (Enter):
// a little surge of speed plus a per-scene flourish.
func (m *Model) triggerPixelSendEvent() {
	if m.pixelArtOff {
		return
	}
	m.pixelVel = math.Max(m.pixelVel, pixelSendBoost)
	m.pixelEventTicks = pixelEventTicks
	m.pixelEventPos = m.pixelPos
	switch scene, off, _, _ := m.pixelPreviewState(); {
	case off:
	case scene == pixelSceneNebula:
		m.nebula.detonate(m.nebulaTime(), m.pixelTick) // the most massive star alive goes supernova
	case scene == pixelSceneJupiter:
		m.jupiter.impact(jupiterDays(m.pixelPos, m.warpDriftFor()), m.pixelTick) // a comet strikes
	}
}

// nebulaTime is /pixel nebula's clock: distance typed plus its idle drift.
func (m *Model) nebulaTime() float64 {
	return m.pixelPos + m.warpDriftFor()*nebulaIdleRate
}

// stepPixelMotion advances the scene one tick: position integrates velocity, friction
// glides it to a calm stop, and ambient scenes keep a slow idle drift.
func (m *Model) stepPixelMotion() {
	m.pixelTick++
	if m.pixelEventTicks > 0 {
		m.pixelEventTicks--
	}
	effScene, effOff, _, _ := m.pixelPreviewState()
	if sceneDrifts(effScene) && !effOff {
		m.warpDrift += warpIdleDrift
	}
	if effScene == pixelSceneNebula && !effOff {
		m.nebula.advance(m.nebulaTime(), m.pixelTick) // births and natural supernovae
	}
	if m.pixelVel <= 0 {
		m.pixelVel = 0
		return
	}
	m.pixelPos += m.pixelVel
	m.pixelVel = m.pixelVel*pixelFriction - pixelDrag
	if m.pixelVel < pixelStopVel {
		m.pixelVel = 0
	}
}

// pixelPreviewState returns the effective (scene, off, mono) while the user is picking an
// option in the `/pixel ` dropdown, without mutating saved settings.
func (m *Model) pixelPreviewState() (scene pixelSceneKind, off, mono, previewing bool) {
	scene, off, mono = m.pixelScene, m.pixelArtOff, m.pixelMono
	if m.mode != modeChat || m.slashHidden {
		return scene, off, mono, false
	}
	argActive, argCmd, _, argOpts := slashArgDropdownState(string(m.inputRunes))
	if !argActive || argCmd.Name != "pixel" || len(argOpts) == 0 {
		return scene, off, mono, false
	}
	cur := m.slashCursor
	if cur < 0 {
		cur = 0
	}
	if cur >= len(argOpts) {
		cur = len(argOpts) - 1
	}
	val := strings.ToLower(strings.TrimSpace(argOpts[cur].Value))
	switch val {
	case "on":
		return scene, false, mono, true
	case "off":
		return scene, true, mono, true
	case "color":
		return scene, false, false, true
	case "mono":
		return scene, false, true, true
	default:
		if s, ok := pixelSceneAlias(val); ok {
			return s, false, mono, true
		}
	}
	return scene, off, mono, false
}

// nudgePixelPreview gives a gentle burst of speed when stepping through /pixel options so
// every scene immediately comes alive as you browse them.
func (m *Model) nudgePixelPreview() {
	if m.pixelVel < 1.35 {
		m.pixelVel = 1.35
	}
}

// pixelWPM estimates typing speed over the last few seconds (0 once you pause).
func (m *Model) pixelWPM(now time.Time) int {
	n := len(m.pixelKeyTimes)
	if n == 0 || now.Sub(m.pixelKeyTimes[n-1]) > 2500*time.Millisecond {
		return 0
	}
	const window = 6 * time.Second
	count := 0
	for i := n - 1; i >= 0 && now.Sub(m.pixelKeyTimes[i]) <= window; i-- {
		count++
	}
	return count * 2 // chars per 6s → per minute (×10) → words (÷5)
}

// --- /pixel ----------------------------------------------------------------------------

// setPixelCommand handles /pixel [on|off|color|mono|<scene>]; with no argument it toggles.
func (m *Model) setPixelCommand(args string) {
	arg := strings.ToLower(strings.TrimSpace(args))
	switch arg {
	case "on", "show":
		m.pixelArtOff = false
	case "off", "hide":
		m.pixelArtOff = true
	case "color", "colour", "colors", "mono", "monochrome", "minimal":
		m.pixelArtOff = false
		m.pixelMono = arg == "mono" || arg == "monochrome" || arg == "minimal"
		val := ""
		if m.pixelMono {
			val = "mono"
		}
		if err := m.mgr.SaveSetting(pixelColorSettingKey, val); err != nil {
			m.setErrorToast("Save pixel colour failed: " + err.Error())
			return
		}
	case "":
		m.pixelArtOff = !m.pixelArtOff
	default:
		scene, ok := pixelSceneAlias(arg)
		if !ok {
			m.setErrorToast("Usage: /pixel [on|off|color|mono|" + pixelSceneUsage() + "]")
			return
		}
		m.pixelArtOff = false
		m.pixelScene = scene
		if err := m.mgr.SaveSetting(pixelSceneSettingKey, string(scene)); err != nil {
			m.setErrorToast("Save pixel scene failed: " + err.Error())
			return
		}
	}
	val := ""
	if m.pixelArtOff {
		val = "off"
	}
	if err := m.mgr.SaveSetting(pixelArtSettingKey, val); err != nil {
		m.setErrorToast("Save pixel setting failed: " + err.Error())
		return
	}
	switch {
	case m.pixelArtOff:
		m.setToast("Pixel scene hidden · /pixel on to bring it back")
	case arg == "mono" || arg == "monochrome" || arg == "minimal":
		m.setToast("✦ Pixel scene in mono · /pixel color for full colour")
	case m.pixelScene == pixelSceneWarp:
		m.setToast("✦ warp · the faster you type, the faster you fly · Enter to jump")
	case m.pixelScene == pixelSceneEuropa:
		m.setToast("✦ europa · typing is mission time — each loop joins the tour · Enter is a flyby")
	case m.pixelScene == pixelSceneHole:
		m.setToast("✦ event horizon · typing spins up the disk · Enter fires the jets")
	case m.pixelScene == pixelScenePulsar:
		m.setToast("✦ pulsar · typing spins it up · Enter is a glitch")
	case m.pixelScene == pixelSceneBinary:
		m.setToast("✦ binary · typing is time — they spiral in and merge · Enter is a nova")
	case m.pixelScene == pixelSceneComet:
		m.setToast("✦ comet · typing moves it along its orbit · Enter is an outburst")
	case m.pixelScene == pixelSceneJupiter:
		m.setToast("✦ jupiter · typing is time — watch the moons cross · Enter drops a comet")
	case m.pixelScene == pixelSceneSaturn:
		m.setToast("✦ saturn · typing flies the probe through the rings · Enter is its camera flash")
	case m.pixelScene == pixelSceneEarth:
		m.setToast("✦ earth · typing flies the orbit, day into night · Enter is lightning below")
	case m.pixelScene == pixelSceneNebula:
		m.setToast("✦ nebula · new stars switch on as you type · Enter is a supernova")
	case m.pixelScene == pixelSceneCollision:
		m.setToast("✦ collision · typing is time — watch the tidal tails form · Enter is a starburst")
	case m.pixelScene == pixelSceneTransit:
		m.setToast("✦ transit · typing is time — watch the light curve dip · Enter is a flare")
	case m.pixelScene == pixelSceneGalaxy:
		m.setToast("✦ galaxy · typing spins it up · Enter lights a supernova")
	case m.pixelScene == pixelSceneNeon:
		m.setToast("✦ neon · type to race the grid · Enter flares the sun")
	case m.pixelScene == pixelSceneAurora:
		m.setToast("✦ aurora · typing brightens the lights · Enter is a solar flare")
	case m.pixelScene == pixelSceneRain:
		m.setToast("✦ rain · type harder for a downpour · Enter brings lightning")
	case m.pixelScene == pixelSceneSnow:
		m.setToast("✦ snow · type fast for a blizzard · Enter sends a gust")
	case m.pixelScene == pixelSceneCurrents:
		m.setToast("✦ currents · typing stirs the flow · Enter drops a vortex")
	case m.pixelScene == pixelSceneFireflies:
		m.setToast("✦ fireflies · typing stirs them up · Enter makes them pulse together")
	case m.pixelScene == pixelSceneRadar:
		m.setToast("✦ radar · every session is a blip · Enter sends a ping")
	case m.pixelScene == pixelSceneDisco:
		m.setToast("✦ disco · your typing is the beat · Enter drops the bass")
	default:
		m.setToast(fmt.Sprintf("✦ %s · click the HUD to switch · /pixel off to hide", pixelSceneTitle(m.pixelScene)))
	}
}

func pixelSceneUsage() string {
	names := make([]string, len(pixelSceneOrder))
	for i, s := range pixelSceneOrder {
		names[i] = string(s)
	}
	return strings.Join(names, "|")
}

// cyclePixelScene switches to the next scene (click on the HUD) and remembers it.
func (m *Model) cyclePixelScene() {
	m.pixelScene = nextPixelScene(m.pixelScene)
	_ = m.mgr.SaveSetting(pixelSceneSettingKey, string(m.pixelScene))
	m.setToast(fmt.Sprintf("✦ %s · click to switch · /pixel off to hide", pixelSceneTitle(m.pixelScene)))
}

// pixelCanvasHit reports whether (x, y) is on the clickable pixel HUD (Chat only, so a
// rect left over from the last Chat frame can't catch clicks in other views).
func (m *Model) pixelCanvasHit(x, y int) bool {
	return m.mode == modeChat && m.pixelStripEndX >= m.pixelStripX && m.pixelStripEndY >= m.pixelStripTopY &&
		x >= m.pixelStripX && x <= m.pixelStripEndX && y >= m.pixelStripTopY && y <= m.pixelStripEndY
}

func (m *Model) clearPixelCanvasRect() {
	m.pixelStripX, m.pixelStripEndX, m.pixelStripTopY, m.pixelStripEndY = 0, -1, 0, -1
}

// pixelRowClear reports whether a rendered row is blank from column maxCol rightward, so
// the HUD can sit there without hiding a single character of conversation.
func pixelRowClear(line string, maxCol int) bool {
	plain := strings.TrimRight(stripANSISimple(line), " ")
	return lipgloss.Width(plain) <= maxCol
}
