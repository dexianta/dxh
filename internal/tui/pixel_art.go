package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

const (
	pixelArtSettingKey   = "pixel_art"
	pixelSceneSettingKey = "pixel_scene"
	pixelColorSettingKey = "pixel_color" // "mono" = greys + harness accent; default full colour
	pixelCanvasRows      = 6             // terminal rows of braille art (24 dots tall); +1 caption row when it fits
	pixelMinCols         = 24
)

type pixelSceneKind string

const (
	pixelSceneJourney   pixelSceneKind = "journey"
	pixelSceneRunner    pixelSceneKind = "runner"
	pixelSceneBoat      pixelSceneKind = "boat"
	pixelScenePlane     pixelSceneKind = "plane"
	pixelSceneTrain     pixelSceneKind = "train"
	pixelSceneFactory   pixelSceneKind = "factory"
	pixelSceneWarp      pixelSceneKind = "warp"      // global starfield behind the chat
	pixelSceneEuropa    pixelSceneKind = "europa"    // mission-tour trajectory plot behind the chat
	pixelSceneHole      pixelSceneKind = "blackhole" // black hole behind the chat
	pixelSceneDisco     pixelSceneKind = "disco"     // dance room behind the chat
	pixelSceneNeon      pixelSceneKind = "neon"      // synthwave grid
	pixelSceneRain      pixelSceneKind = "rain"      // rainstorm
	pixelSceneCurrents  pixelSceneKind = "currents"  // flow field
	pixelSceneAurora    pixelSceneKind = "aurora"    // northern lights
	pixelSceneFireflies pixelSceneKind = "fireflies" // wandering lights
	pixelSceneSnow      pixelSceneKind = "snow"      // snowfall / blizzard
	pixelSceneRadar     pixelSceneKind = "radar"     // sessions as blips
	pixelSceneLife      pixelSceneKind = "life"      // Conway's Game of Life
	pixelSceneGalaxy    pixelSceneKind = "galaxy"    // spiral galaxy
)

// isSpaceScene reports scenes drawn behind the whole chat rather than in the corner canvas.
func isSpaceScene(s pixelSceneKind) bool {
	switch s {
	case pixelSceneWarp, pixelSceneEuropa, pixelSceneHole, pixelSceneDisco, pixelSceneNeon, pixelSceneRain,
		pixelSceneCurrents, pixelSceneAurora, pixelSceneFireflies, pixelSceneSnow, pixelSceneRadar,
		pixelSceneLife, pixelSceneGalaxy:
		return true
	}
	return false
}

// pixelSceneOrder is the click-to-cycle order (and the /pixel option order).
var pixelSceneOrder = []pixelSceneKind{
	pixelSceneJourney, pixelSceneRunner, pixelSceneBoat,
	pixelScenePlane, pixelSceneTrain, pixelSceneFactory,
	pixelSceneWarp, pixelSceneNeon, pixelSceneRain, pixelSceneCurrents, pixelSceneAurora,
	pixelSceneFireflies, pixelSceneSnow, pixelSceneGalaxy, pixelSceneEuropa, pixelSceneHole,
	pixelSceneRadar, pixelSceneLife, pixelSceneDisco,
}

// pixelSceneAlias maps a /pixel argument (or a persisted value) to a scene.
func pixelSceneAlias(raw string) (pixelSceneKind, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "journey", "world", "auto", "longway":
		return pixelSceneJourney, true
	case "runner", "run", "hero", "platformer":
		return pixelSceneRunner, true
	case "boat", "ship", "sail", "sailboat":
		return pixelSceneBoat, true
	case "plane", "airplane", "jet", "flight", "mail":
		return pixelScenePlane, true
	case "train", "express", "rail", "loco":
		return pixelSceneTrain, true
	case "factory", "works", "plant", "conveyor":
		return pixelSceneFactory, true
	case "warp", "space", "stars", "starfield", "hyperspace":
		return pixelSceneWarp, true
	case "europa", "clipper", "tour", "trajectory", "jupiter", "orbit", "orbits", "planets", "solar", "system", "orrery":
		return pixelSceneEuropa, true
	case "blackhole", "black-hole", "hole", "singularity", "horizon":
		return pixelSceneHole, true
	case "disco", "party", "club", "dance", "dancefloor":
		return pixelSceneDisco, true
	case "neon", "synthwave", "outrun", "grid", "retro":
		return pixelSceneNeon, true
	case "rain", "storm", "rainstorm", "thunder":
		return pixelSceneRain, true
	case "currents", "current", "flow", "wind", "flowfield":
		return pixelSceneCurrents, true
	case "aurora", "borealis", "northern", "lights":
		return pixelSceneAurora, true
	case "fireflies", "firefly", "glow":
		return pixelSceneFireflies, true
	case "snow", "blizzard", "winter", "snowfall":
		return pixelSceneSnow, true
	case "radar", "sonar", "scope":
		return pixelSceneRadar, true
	case "life", "gameoflife", "conway", "cells":
		return pixelSceneLife, true
	case "galaxy", "spiral", "milkyway":
		return pixelSceneGalaxy, true
	}
	return "", false
}

func parsePixelScene(raw string) pixelSceneKind {
	if s, ok := pixelSceneAlias(raw); ok {
		return s
	}
	return pixelSceneJourney
}

func nextPixelScene(cur pixelSceneKind) pixelSceneKind {
	for i, s := range pixelSceneOrder {
		if s == cur {
			return pixelSceneOrder[(i+1)%len(pixelSceneOrder)]
		}
	}
	return pixelSceneJourney
}

func pixelSceneLabel(s pixelSceneKind) string {
	if s == "" {
		return string(pixelSceneJourney)
	}
	return string(s)
}

// pixelSceneTitle is the quiet gallery-label caption under each scene.
func pixelSceneTitle(s pixelSceneKind) string {
	switch s {
	case pixelSceneRunner:
		return "the runner"
	case pixelSceneBoat:
		return "harbor light"
	case pixelScenePlane:
		return "night mail"
	case pixelSceneTrain:
		return "mountain express"
	case pixelSceneFactory:
		return "keystroke works"
	case pixelSceneWarp:
		return "warp"
	case pixelSceneEuropa:
		return "europa"
	case pixelSceneHole:
		return "event horizon"
	case pixelSceneDisco:
		return "disco"
	case pixelSceneNeon, pixelSceneRain, pixelSceneCurrents, pixelSceneAurora, pixelSceneFireflies,
		pixelSceneSnow, pixelSceneRadar, pixelSceneLife, pixelSceneGalaxy:
		return string(s)
	default:
		return "the long way"
	}
}

func journeyLegPhrase(b pixelBiome) string {
	switch b {
	case biomeSea:
		return "by sea"
	case biomeSky:
		return "by air"
	case biomeRail:
		return "by rail"
	default:
		return "on foot"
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
	if delta >= 0.08 {
		m.pixelKeystrokes++
	}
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
}

// stepPixelMotion advances the world one tick: position integrates velocity, friction
// glides it to a calm stop, and at zero everything holds perfectly still.
func (m *Model) stepPixelMotion() {
	if m.pixelEventTicks > 0 {
		m.pixelEventTicks--
	}
	if sceneDrifts(m.pixelScene) && !m.pixelArtOff {
		// Ambient scenes never quite stop: even holding, they keep a slow, gentle drift.
		m.warpDrift += warpIdleDrift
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
	case m.pixelScene == pixelSceneDisco:
		m.setToast("✦ disco · your typing is the beat · Enter drops the bass")
	case m.pixelScene == pixelSceneNeon:
		m.setToast("✦ neon · type to race the grid · Enter flares the sun")
	case m.pixelScene == pixelSceneRain:
		m.setToast("✦ rain · type harder for a downpour · Enter brings lightning")
	case m.pixelScene == pixelSceneCurrents:
		m.setToast("✦ currents · typing stirs the flow · Enter drops a vortex")
	case m.pixelScene == pixelSceneAurora:
		m.setToast("✦ aurora · typing brightens the lights · Enter is a solar flare")
	case m.pixelScene == pixelSceneFireflies:
		m.setToast("✦ fireflies · typing stirs them up · Enter makes them pulse together")
	case m.pixelScene == pixelSceneSnow:
		m.setToast("✦ snow · type fast for a blizzard · Enter sends a gust")
	case m.pixelScene == pixelSceneRadar:
		m.setToast("✦ radar · every session is a blip · Enter sends a ping")
	case m.pixelScene == pixelSceneLife:
		m.setToast("✦ life · every keystroke seeds cells · Enter launches gliders")
	case m.pixelScene == pixelSceneGalaxy:
		m.setToast("✦ galaxy · typing spins it up · Enter lights a supernova")
	default:
		m.setToast(fmt.Sprintf("✦ %s · type to move it · click the scene to switch", pixelSceneTitle(m.pixelScene)))
	}
}

func pixelSceneUsage() string {
	names := make([]string, len(pixelSceneOrder))
	for i, s := range pixelSceneOrder {
		names[i] = string(s)
	}
	return strings.Join(names, "|")
}

// cyclePixelScene switches to the next scene (click on the canvas) and remembers it.
func (m *Model) cyclePixelScene() {
	m.pixelScene = nextPixelScene(m.pixelScene)
	_ = m.mgr.SaveSetting(pixelSceneSettingKey, string(m.pixelScene))
	m.setToast(fmt.Sprintf("✦ %s · click to switch · /pixel off to hide", pixelSceneTitle(m.pixelScene)))
}

// pixelCanvasHit reports whether (x, y) is on the visible pixel canvas (Chat only, so a
// rect left over from the last Chat frame can't catch clicks in other views).
func (m *Model) pixelCanvasHit(x, y int) bool {
	return m.mode == modeChat && m.pixelStripEndX >= m.pixelStripX && m.pixelStripEndY >= m.pixelStripTopY &&
		x >= m.pixelStripX && x <= m.pixelStripEndX && y >= m.pixelStripTopY && y <= m.pixelStripEndY
}

func (m *Model) clearPixelCanvasRect() {
	m.pixelStripX, m.pixelStripEndX, m.pixelStripTopY, m.pixelStripEndY = 0, -1, 0, -1
}

// pixelRightAllowed reports whether the right-margin scene may be drawn without competing
// with prompts, /btw or shell cards, the dock, or a focused sidebar.
func (m *Model) pixelRightAllowed(snap manager.TaskSnapshot) bool {
	if m.pixelArtOff || m.mode != modeChat || m.sidebarFocused {
		return false
	}
	if snap.PendingInput != nil {
		return false
	}
	if st := m.activeBtw(); st != nil && st.Visible {
		return false
	}
	if st := m.activeShell(); st != nil && st.Visible {
		return false
	}
	if m.dockEndY >= m.dockTopY {
		return false
	}
	return true
}

// pixelRowClear reports whether a rendered row is blank from column maxCol rightward, so
// the scene can sit there without hiding a single character of conversation.
func pixelRowClear(line string, maxCol int) bool {
	plain := strings.TrimRight(stripANSISimple(line), " ")
	return lipgloss.Width(plain) <= maxCol
}

// overlayPixelScene places the scene in the open right column of the chat, bottom-anchored
// just above the composer and strictly below the floating Sessions box / tip card
// (minTopY). It never moves or clips prose: when any target row isn't blank, or there
// isn't room, it simply doesn't draw.
func (m *Model) overlayPixelScene(mainLines []string, snap manager.TaskSnapshot, floatX, floatW, minTopY, maxBottomY int, rightBoxByY map[int]string) {
	if isSpaceScene(m.pixelScene) || floatW < pixelMinCols || floatX < 2 || !m.pixelRightAllowed(snap) {
		return
	}
	if maxBottomY >= len(mainLines) {
		maxBottomY = len(mainLines) - 1
	}
	avail := maxBottomY - minTopY + 1
	caption := true
	switch {
	case avail >= pixelCanvasRows+1:
	case avail >= pixelCanvasRows:
		caption = false
	default:
		return
	}
	n := pixelCanvasRows
	if caption {
		n++
	}
	top := maxBottomY - n + 1
	for y := top; y <= maxBottomY; y++ {
		if y < 0 || !pixelRowClear(mainLines[y], floatX-2) {
			return
		}
	}
	now := m.currentNow()
	lines := m.renderPixelCanvas(snap, floatW, pixelCanvasRows, now)
	if caption {
		lines = append(lines, m.pixelCaption(floatW, now))
	}
	for i, ln := range lines {
		y := top + i
		mainLines[y] = overlayRightBox(mainLines[y], floatX, ln, m.width)
		if rightBoxByY != nil {
			rightBoxByY[y] = ln
		}
	}
	m.pixelStripX, m.pixelStripEndX = floatX, floatX+floatW-1
	m.pixelStripTopY, m.pixelStripEndY = top, top+len(lines)-1
}

// --- Rendering --------------------------------------------------------------------------

type pixelCacheKey struct {
	scene              pixelSceneKind
	cols, rows         int
	pos, vel, eventPos float64
	event              int
	working            bool
	mono               bool
	hourQ              int
	theme              string
	harness            core.Harness
}

type pixelRenderCache struct {
	key   pixelCacheKey
	lines []string
	ok    bool
}

func pixelWorking(snap manager.TaskSnapshot) bool {
	return snap.Task.State == core.StateRunning || len(snap.BgTasks) > 0 || countRunningSubagents(snap.Subagents) > 0
}

// renderPixelCanvas renders the braille scene, exactly cols wide and rows tall. At rest the
// inputs don't change, so frames come straight from the cache (and are byte-identical).
func (m *Model) renderPixelCanvas(snap manager.TaskSnapshot, cols, rows int, now time.Time) []string {
	local := now.Local()
	hourQ := local.Hour()*12 + local.Minute()/5 // 5-minute sky buckets
	key := pixelCacheKey{
		scene: m.pixelScene, cols: cols, rows: rows,
		pos: m.pixelPos, vel: m.pixelVel, eventPos: m.pixelEventPos, event: m.pixelEventTicks,
		working: pixelWorking(snap), mono: m.pixelMono, hourQ: hourQ, theme: ActiveThemeID(), harness: snap.Task.ActiveHarness,
	}
	if m.pixelCache.ok && m.pixelCache.key == key {
		return append([]string(nil), m.pixelCache.lines...)
	}
	world := newPixelWorld(cols*2, rows*4, m.pixelScene, m.pixelPos, m.pixelVel, m.pixelEventTicks, m.pixelEventPos, key.working, float64(hourQ)/12)
	hero := colorAccent
	if snap.Task.ActiveHarness != "" {
		hero = harnessColor(snap.Task.ActiveHarness)
	}
	palette := colorPalette(hero, world.period())
	if m.pixelMono {
		palette = monoPalette(hero)
	}
	lines := world.draw().render(palette)
	m.pixelCache = pixelRenderCache{key: key, lines: lines, ok: true}
	return append([]string(nil), lines...)
}

// pixelCaption is the one-line label under the scene: an italic title on the left and a
// quiet readout on the right (wpm while typing, distance / tally at rest, a hint on hover).
func (m *Model) pixelCaption(cols int, now time.Time) string {
	title := pixelSceneTitle(m.pixelScene)
	if m.pixelScene == pixelSceneJourney {
		w := newPixelWorld(cols*2, pixelCanvasRows*4, m.pixelScene, m.pixelPos, 0, 0, 0, false, 12)
		title += " · " + journeyLegPhrase(w.biome)
	}
	var right string
	switch {
	case m.pixelHovered:
		right = "click ↻ " + string(nextPixelScene(m.pixelScene))
	case m.pixelWPM(now) > 0:
		right = fmt.Sprintf("%d wpm", m.pixelWPM(now))
	case m.pixelScene == pixelSceneFactory:
		right = fmt.Sprintf("%d crates", int(m.pixelPos*0.9/12))
	case m.pixelScene == pixelSceneRunner:
		w := newPixelWorld(cols*2, pixelCanvasRows*4, m.pixelScene, m.pixelPos, 0, 0, 0, false, 12)
		right = fmt.Sprintf("✦ %d", w.sparksCollected())
	default:
		right = fmt.Sprintf("%.2f km", m.pixelPos/600)
	}
	rw := lipgloss.Width(right)
	title = truncateDisplay(title, max(1, cols-rw-2))
	gap := max(1, cols-lipgloss.Width(title)-rw)
	line := lipgloss.NewStyle().Foreground(colorMuted).Italic(true).Render(title) +
		strings.Repeat(" ", gap) +
		lipgloss.NewStyle().Foreground(colorDim).Render(right)
	if w := lipgloss.Width(line); w < cols {
		line += strings.Repeat(" ", cols-w)
	}
	return line
}

// sparksCollected counts the runner's sparks behind it.
func (p *pixelWorld) sparksCollected() int {
	const slot = 54.0
	hero := p.heroWX + 4
	n := 0
	for k := 0; float64(k)*slot <= hero; k++ {
		ox := float64(k)*slot + 30 + hash01(k, 71)*18
		if ox < 40 || hash01(k, 72) < 0.2 || p.biomeAt(ox) != biomeMeadow {
			continue
		}
		if hero >= ox-1 {
			n++
		}
	}
	return n
}
