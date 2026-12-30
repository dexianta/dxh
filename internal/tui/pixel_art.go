package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dexianta/dxh/internal/pixel"
)

// The /pixel scenes themselves (drawing, physics, readouts) live in internal/pixel; this file
// wires them to the composer, the settings and the slash command.

const (
	pixelArtSettingKey    = "pixel_art"
	pixelSceneSettingKey  = "pixel_scene"
	pixelColorSettingKey  = "pixel_color"  // "mono" = greys + harness accent; default full colour
	pixelRenderSettingKey = "pixel_render" // "hd", "braille", or "" ("auto")
	pixelTriviaSettingKey = "pixel_trivia" // "off" hides the notes on what the scene shows
)

func normalizePixelRenderMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "hd", "retina", "kitty", "pixels":
		return "hd"
	case "halfblock", "half", "blocks", "block":
		return "halfblock"
	case "braille", "dots", "classic":
		return "braille"
	default:
		return ""
	}
}

// SetKittyStager connects the TUI to the terminal output wrapper for HD Kitty graphics frames.
func (m *Model) SetKittyStager(stager KittyFrameStager, caps KittyCaps) {
	m.kittyStager = stager
	if caps.CellAspect <= 0 {
		caps.CellAspect = 2.05
	}
	m.kittyCaps = caps
}

func (m *Model) pixelHalfBlockActive() bool {
	return m.pixelRenderMode == "halfblock"
}

func (m *Model) pixelHDActive() bool {
	if m.kittyStager == nil || m.pixelRenderMode == "halfblock" {
		return false
	}
	switch m.pixelRenderMode {
	case "braille":
		return false
	case "hd":
		return true
	default:
		// In auto mode, enable HD only on supported terminals AND only for the
		// flagship HD-crafted scenes (blackhole and embers) until other scenes are opted in.
		return m.kittyCaps.Supported && (m.pixelScene == pixel.SceneHole || m.pixelScene == pixel.SceneEmbers)
	}
}

func (m *Model) clearKittyGraphics() {
	if m.kittyStager == nil {
		return
	}
	m.kittyStager.ClearKittyImages(m.kittyCaps.InTmux)
}

// noteTypingActivity feeds the throttle on each composer edit.
func (m *Model) noteTypingActivity(delta float64) {
	if delta <= 0 {
		return
	}
	m.pix.Key(delta < 0.08)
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
	scene, off, _, _, _ := m.pixelPreviewState()
	m.pix.Send(scene, !off)
}

// While a scene is on screen and the terminal has focus, it's drawn about 20 times a second
// instead of once a tick (120ms), moved on by the time that has actually passed, so the same
// scene glides where it used to step, at the same speed. Out of focus, or with no scene
// showing, it's back to once a tick.
//
// A scene that fills a big screen with finely coloured dots sends the terminal a lot every
// frame (chirp's grid at 320×90, over 200 KB), more than some terminals draw 20 times a second
// without falling behind, and then typing lags. So frames come no faster than the terminal
// gets pixelFrameBudget bytes a second, down to once a tick; motion keeps its speed, as each
// frame moves on by the time that has passed.
const (
	pixelFrameEvery    = 50 * time.Millisecond
	pixelHDFrameEvery  = 140 * time.Millisecond // ~7 fps calm pixel-art cadence for Kitty HD (keeps iTerm2/tmux CPU tiny)
	pixelTickLength    = 120 * time.Millisecond // one pixel.Motion tick
	pixelFrameMaxGap   = 250 * time.Millisecond // after a stall (sleep, a busy moment), don't leap
	pixelFrameBudget   = 2 << 20                // bytes a second the scene's rows may send
)

type pixelFrameMsg time.Time

func pixelFrameCmd(every time.Duration) tea.Cmd {
	return tea.Tick(every, func(t time.Time) tea.Msg { return pixelFrameMsg(t) })
}

// pixelFrameInterval is the time to the next frame: 50ms, or longer when the last frame's
// scene rows were big (see pixelFrameBudget), but never longer than a tick.
func pixelFrameInterval(rowBytes int) time.Duration {
	every := time.Duration(float64(rowBytes) / pixelFrameBudget * float64(time.Second))
	return min(max(every, pixelFrameEvery), pixelTickLength)
}

func (m *Model) activePixelFrameInterval() time.Duration {
	if m.pixelHDActive() {
		return max(pixelHDFrameEvery, pixelFrameInterval(m.warpCache.rowBytes))
	}
	return pixelFrameInterval(m.warpCache.rowBytes)
}

// pixelFramesWanted: the scene is on screen and the terminal has focus.
func (m *Model) pixelFramesWanted() bool {
	if !m.focused || !m.inSessionChat() {
		return false
	}
	snap, ok := m.chatMeta()
	return ok && m.warpActive(snap)
}

// startPixelFrames starts the frame loop when it's wanted and not yet running.
func (m *Model) startPixelFrames(now time.Time) tea.Cmd {
	if m.pixelFrameOn || !m.pixelFramesWanted() {
		return nil
	}
	m.pixelFrameOn, m.pixelFrameAt = true, now
	return pixelFrameCmd(m.activePixelFrameInterval())
}

// pixelFrame moves the scene on by the time since the last frame and asks for the next one;
// when the scene is no longer wanted the loop ends and the tick moves it again.
func (m *Model) pixelFrame(now time.Time) tea.Cmd {
	if !m.pixelFrameOn {
		return nil
	}
	if !m.pixelFramesWanted() {
		m.pixelFrameOn = false
		return nil
	}
	gap := min(max(now.Sub(m.pixelFrameAt), 0), pixelFrameMaxGap)
	m.pixelFrameAt = now
	scene, off, _, _, _ := m.pixelPreviewState()
	m.pix.Advance(scene, !off, float64(gap)/float64(pixelTickLength))
	return pixelFrameCmd(m.activePixelFrameInterval())
}

// stepPixelMotion advances the scene one tick: position integrates velocity, friction
// glides it to a calm stop, and ambient scenes keep a slow idle drift.
func (m *Model) stepPixelMotion() {
	scene, off, _, _, _ := m.pixelPreviewState()
	m.pix.Step(scene, !off)
}

// pixelPreviewState returns the effective (scene, off, mono, renderMode) while the user is picking an
// option in the `/pixel ` dropdown, without mutating saved settings.
func (m *Model) pixelPreviewState() (scene pixel.Scene, off, mono bool, renderMode string, previewing bool) {
	scene, off, mono, renderMode = m.pixelScene, m.pixelArtOff, m.pixelMono, m.pixelRenderMode
	if !m.inSessionChat() || m.slashHidden {
		return scene, off, mono, renderMode, false
	}
	argActive, argCmd, _, argOpts := slashArgDropdownState(string(m.inputRunes))
	if !argActive || argCmd.Name != "pixel" || len(argOpts) == 0 {
		return scene, off, mono, renderMode, false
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
		return scene, false, mono, renderMode, true
	case "off":
		return scene, true, mono, renderMode, true
	case "hd":
		return scene, false, mono, "hd", true
	case "halfblock":
		return scene, false, mono, "halfblock", true
	case "braille":
		return scene, false, mono, "braille", true
	case "auto":
		return scene, false, mono, "", true
	case "color":
		return scene, false, false, renderMode, true
	case "mono":
		return scene, false, true, renderMode, true
	default:
		if s, ok := pixel.Alias(val); ok {
			return s, false, mono, renderMode, true
		}
	}
	return scene, off, mono, renderMode, false
}

// nudgePixelPreview gives a gentle burst of speed when stepping through /pixel options so
// every scene immediately comes alive as you browse them.
func (m *Model) nudgePixelPreview() {
	if m.pix.Vel < 1.35 {
		m.pix.Vel = 1.35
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
	case "hd", "retina", "kitty", "pixels", "halfblock", "half", "blocks", "block", "braille", "dots", "classic", "auto":
		m.pixelArtOff = false
		m.pixelRenderMode = normalizePixelRenderMode(arg)
		if !m.pixelHDActive() {
			m.clearKittyGraphics()
		}
		if err := m.local().SaveSetting(pixelRenderSettingKey, m.pixelRenderMode); err != nil {
			m.setErrorToast("Save pixel renderer failed: " + err.Error())
			return
		}
	case "color", "colour", "colors", "mono", "monochrome", "minimal":
		m.pixelArtOff = false
		m.pixelMono = arg == "mono" || arg == "monochrome" || arg == "minimal"
		val := ""
		if m.pixelMono {
			val = "mono"
		}
		if err := m.local().SaveSetting(pixelColorSettingKey, val); err != nil {
			m.setErrorToast("Save pixel colour failed: " + err.Error())
			return
		}
	case "trivia", "notes":
		m.pixelTriviaOff = !m.pixelTriviaOff
		val, toast := "", "✦ Notes on what the scene shows are on · /pixel trivia to hide them"
		if m.pixelTriviaOff {
			val, toast = "off", "✦ Scene notes hidden · /pixel trivia to show them"
		}
		if err := m.local().SaveSetting(pixelTriviaSettingKey, val); err != nil {
			m.setErrorToast("Save pixel trivia failed: " + err.Error())
			return
		}
		m.setToast(toast)
		return
	case "":
		m.pixelArtOff = !m.pixelArtOff
	default:
		scene, ok := pixel.Alias(arg)
		if !ok {
			m.setErrorToast("Usage: /pixel [on|off|hd|halfblock|braille|auto|color|mono|trivia|" + pixel.Usage() + "]")
			return
		}
		m.pixelArtOff = false
		m.pixelScene = scene
		m.newPixelShowing()
		if err := m.local().SaveSetting(pixelSceneSettingKey, string(scene)); err != nil {
			m.setErrorToast("Save pixel scene failed: " + err.Error())
			return
		}
	}
	val := ""
	if m.pixelArtOff {
		val = "off"
	}
	if err := m.local().SaveSetting(pixelArtSettingKey, val); err != nil {
		m.setErrorToast("Save pixel setting failed: " + err.Error())
		return
	}
	switch {
	case m.pixelArtOff:
		m.clearKittyGraphics()
		m.setToast("Pixel scene hidden · /pixel on to bring it back")
	case arg == "hd" || arg == "retina" || arg == "kitty" || arg == "pixels":
		if m.kittyStager != nil && (m.kittyCaps.Supported || m.pixelRenderMode == "hd") {
			term := m.kittyCaps.Terminal
			if term == "" {
				term = "Kitty graphics"
			}
			m.setToast(fmt.Sprintf("✦ HD pixel art enabled (%s) · /pixel braille to switch back", term))
		} else {
			m.setToast("✦ HD pixel art requested (Braille active on this terminal)")
		}
	case arg == "halfblock" || arg == "half" || arg == "blocks" || arg == "block":
		m.setToast("✦ Solid truecolor half-block pixels (▀/▄) · /pixel hd or /pixel braille to switch")
	case arg == "braille" || arg == "dots" || arg == "classic":
		m.setToast("✦ Classic Braille pixel art · /pixel hd for Retina pixels")
	case arg == "auto":
		if m.pixelHDActive() {
			m.setToast("✦ Pixel renderer: auto (HD active)")
		} else {
			m.setToast("✦ Pixel renderer: auto (Braille active)")
		}
	case arg == "mono" || arg == "monochrome" || arg == "minimal":
		m.setToast("✦ Pixel scene in mono · /pixel color for full colour")
	default:
		m.setToast(pixel.Toast(m.pixelScene))
	}
}

// cyclePixelScene switches to the next scene (click on the HUD) and remembers it.
func (m *Model) cyclePixelScene() {
	m.pixelScene = pixel.Next(m.pixelScene)
	m.newPixelShowing()
	_ = m.local().SaveSetting(pixelSceneSettingKey, string(m.pixelScene))
	m.setToast(fmt.Sprintf("✦ %s · click to switch · /pixel off to hide", pixel.Title(m.pixelScene)))
}

// pixelCanvasHit reports whether (x, y) is on the clickable pixel HUD (Chat only, so a
// rect left over from the last Chat frame can't catch clicks in other views).
func (m *Model) pixelCanvasHit(x, y int) bool {
	return m.inSessionChat() && m.pixelStripEndX >= m.pixelStripX && m.pixelStripEndY >= m.pixelStripTopY &&
		x >= m.pixelStripX && x <= m.pixelStripEndX && y >= m.pixelStripTopY && y <= m.pixelStripEndY
}

func (m *Model) clearPixelCanvasRect() {
	m.pixelStripX, m.pixelStripEndX, m.pixelStripTopY, m.pixelStripEndY = 0, -1, 0, -1
}

// pixelRowClear reports whether a rendered row is blank from column maxCol rightward, so
// the HUD can sit there without hiding a single character of conversation.
func pixelRowClear(line string, maxCol int) bool {
	plain := strings.TrimRight(ansi.Strip(line), " ")
	return lipgloss.Width(plain) <= maxCol
}

// SeedPixel picks the small details that vary from one showing of a scene to the next (a hot
// spot's place, a dust lane's shape); dxh calls it once at launch. Without it the scenes are
// the classic ones, the same every time (as in tests).
func (m *Model) SeedPixel(seed uint32) {
	if seed == 0 {
		seed = 1
	}
	m.pix.Seed = seed
}

// newPixelShowing starts a scene afresh on a switch, as the web gallery does: its memory
// forgotten, and a new seed, so the showing differs in small details from the last.
func (m *Model) newPixelShowing() {
	m.pix.Seed = pixel.NextSeed(m.pix.Seed)
	m.pix.Reset()
}
