package tui

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// /pixel warp: a starfield streaming out of the centre of the chat, drawn into the blank
// space behind the conversation. Typing is the throttle — the faster you type, the faster
// you fly forward and the longer the stars stretch; pause and they settle back into still
// points of light. Enter is a warp jump.
//
// Stars only ever land in the blank runs before and after a row's text (and in empty
// rows), a cell clear of any character, never between words, inside tables/code, or in
// the Sessions box / tip card. Every star's depth is a pure function of distance travelled
// (pixelPos), so the field freezes the instant the throttle reaches zero.

const (
	warpNearZ      = 0.06 // closest a star gets before it passes us
	warpCycleDots  = 40.0 // dots of travel for a star to fly from the far plane to us
	warpTextGapL   = 1    // blank columns kept before a row's text
	warpTextGapR   = 2    // blank columns kept after a row's text
	warpMinRows    = 4    // chat rows needed before the field draws at all
	warpMinCols    = 40   // terminal columns needed
	warpHUDGapCols = 1    // breathing room between the HUD and the right edge
	warpIdleDrift  = 0.04 // dots of travel per tick while holding (~2% of a cruising pace; a star takes ~2 min to cross)
)

type warpCacheKey struct {
	scene      pixelSceneKind
	anchor     spaceAnchor
	cols, rows int
	pos, vel   float64
	drift      float64
	event      int
	extra      uint64 // scene-specific state (radar blips)
	harness    core.Harness
	theme      string
	mono       bool
}

type warpRenderCache struct {
	key    warpCacheKey
	cells  [][]string  // [row][col] styled braille glyph, "" when empty
	labels []warpLabel // text written into the sky (radar contacts), placed whole or not at all
	ok     bool
}

// warpLabel is a short run of styled text to place in open sky at (col, row).
type warpLabel struct {
	col, row int
	glyphs   []string
}

// warpActive reports whether the global starfield should draw this frame. It steps aside for
// a pending prompt, /btw or shell cards and a focused sidebar; the dock lives below the
// composer, outside the rows the stars use, so it doesn't hide the sky.
func (m *Model) warpActive(snap manager.TaskSnapshot) bool {
	if m.pixelArtOff || m.mode != modeChat || m.sidebarFocused || m.width < warpMinCols {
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
	return true
}

// drawWarpField paints the stars for one frame onto c (vanishing point at the centre).
func drawWarpField(c *dotCanvas, pos, vel float64, event int) {
	w, h := float64(c.w), float64(c.h)
	cx, cy := w/2, h/2
	scale := w * 0.17 // a star at the far plane with lateral offset 1 sits this far out
	n := int(math.Min(320, math.Max(60, w*h/230)))
	eventAge := 0
	if event > 0 {
		eventAge = pixelEventTicks - event
	}
	// Streak length (in depth) grows with speed; a warp jump stretches everything, and deep
	// in hyperspace the stars smear further still.
	boost := warpBoost(vel, event)
	dz := math.Min(0.2, vel*0.045) + boost*0.1
	if event > 0 {
		dz += 0.22 * math.Sin(float64(eventAge)/pixelEventTicks*math.Pi)
	}
	travel := pos / warpCycleDots
	if boost > 0.02 {
		drawHyperspaceStrips(c, cx, cy, scale, travel, boost)
	}
	for i := 0; i < n; i++ {
		theta := hash01(i, 401) * 2 * math.Pi
		lateral := 0.15 + 0.85*math.Sqrt(hash01(i, 402))
		phase := hash01(i, 403)
		z := 1 - (1-warpNearZ)*wrapModF(phase+travel, 1)
		lx, ly := math.Cos(theta)*lateral, math.Sin(theta)*lateral*0.62
		project := func(z float64) (float64, float64) {
			return cx + lx/z*scale, cy + ly/z*scale
		}
		hx, hy := project(z)
		if hx < -2 || hy < -2 || hx > w+2 || hy > h+2 {
			continue
		}
		head, mat := inkFar, matWarpFar
		switch {
		case z < 0.22:
			head, mat = inkLight, matWarpNear
		case z < 0.5:
			head, mat = inkNear, matWarpMid
		}
		if hash01(i, 404) < 0.1 {
			head, mat = inkHero, matHero // a few stars carry the harness colour
		}
		if dz > 0.005 {
			tz := math.Min(1, z+dz)
			tx, ty := project(tz)
			mx, my := (tx+hx)/2, (ty+hy)/2
			c.use(matWarpFar)
			c.lineF(tx, ty, mx, my, inkFar) // the tail fades…
			c.use(mat)
			c.lineF(mx, my, hx, hy, head) // …into a bright head
		} else {
			c.use(mat)
			c.set(roundInt(hx), roundInt(hy), head)
		}
	}
	if event > 0 && eventAge < 9 {
		// Warp jump: a ring of light bursting out of the vanishing point.
		r := 4 + float64(eventAge)*7
		c.use(matFlash)
		for a := 0.0; a < 2*math.Pi; a += 0.09 {
			c.set(roundInt(cx+math.Cos(a)*r), roundInt(cy+math.Sin(a)*r*0.55), inkLight)
		}
	}
}

// warpDriftFor is the idle drift that affects this scene's frame (only warp drifts; the other
// space scenes hold perfectly still at rest, so their cache isn't invalidated by it).
func (m *Model) warpDriftFor() float64 {
	if sceneDrifts(m.pixelScene) {
		return m.warpDrift
	}
	return 0
}

// warpBoost is how deep into hyperspace we are: 0 at an ordinary pace, rising to 1 flat
// out (very fast typing). A warp jump (Enter) briefly punches through too.
func warpBoost(vel float64, event int) float64 {
	b := smoothstep(1.9, 2.9, vel)
	if event > 0 {
		age := float64(pixelEventTicks-event) / pixelEventTicks
		b = math.Max(b, 0.75*math.Sin(age*math.Pi))
	}
	return b
}

// drawHyperspaceStrips draws the tunnel: rings of evenly spaced light strips, laid out like
// lights on tunnel walls, rushing outward past us. Unlike the random stars they're regular
// and in step, so at speed they read as a structure you're flying through. Each strip has a
// bright leading edge and a fading tail; they fade in with boost.
func drawHyperspaceStrips(c *dotCanvas, cx, cy, scale, travel, boost float64) {
	const rings, strips = 8, 16
	maxR := math.Hypot(float64(c.w), float64(c.h))
	for k := 0; k < rings; k++ {
		z := 1 - (1-warpNearZ)*wrapModF(float64(k)/rings+travel, 1)
		r := scale * 1.1 / z
		if r > maxR {
			continue
		}
		ink, mat := inkFar, matWarpFar
		switch {
		case z < 0.25:
			ink, mat = inkLight, matWarpNear
		case z < 0.55:
			ink, mat = inkNear, matWarpStrip
		}
		seg := r * (0.12 + 0.3*boost) * (1 - z*0.5)
		for s := 0; s < strips; s++ {
			a := float64(s)*2*math.Pi/strips + float64(k%2)*math.Pi/strips
			ca, sa := math.Cos(a), math.Sin(a)*0.62
			px, py := -math.Sin(a), math.Cos(a)*0.62
			sink, smat := ink, mat
			if s%4 == 0 && k%2 == 0 {
				sink, smat = max(ink, inkHero), matHero // some strips glow in the harness colour
			}
			c.use(smat)
			for d := 0.0; d < seg; d += 0.8 {
				f := d / seg // 0 at the tail, 1 at the leading edge
				x, y := cx+ca*(r+d), cy+sa*(r+d)
				dens := boost * (0.2 + 0.8*f)
				ix, iy := roundInt(x), roundInt(y)
				if dither(ix, iy, dens) {
					c.set(ix, iy, sink)
				}
				if z < 0.55 && dither(ix+1, iy+2, dens*0.75) {
					c.set(roundInt(x+px), roundInt(y+py), sink)
				}
			}
		}
	}
}

// warpCells renders the starfield as a grid of styled braille cells (cached while at rest).
func (m *Model) warpCells(snap manager.TaskSnapshot, cols, rows int, an spaceAnchor) [][]string {
	st := ambientState{pos: m.pixelPos, drift: m.warpDriftFor(), vel: m.pixelVel, event: m.pixelEventTicks, eventPos: m.pixelEventPos}
	var blips []radarBlip
	extra := uint64(0)
	if m.pixelScene == pixelSceneRadar {
		blips = m.radarBlips()
		for _, b := range blips {
			extra = extra*1099511628211 + uint64(hashString(b.id+b.name)) + uint64(b.state)
		}
	}
	if m.pixelScene == pixelSceneNebula || m.pixelScene == pixelSceneJupiter {
		extra = uint64(m.pixelTick) // flashes, shocks and impacts animate in real time
	}
	key := warpCacheKey{
		scene: m.pixelScene, anchor: an,
		cols: cols, rows: rows, pos: m.pixelPos, vel: m.pixelVel, event: m.pixelEventTicks,
		drift: st.drift, extra: extra,
		harness: snap.Task.ActiveHarness, theme: ActiveThemeID(), mono: m.pixelMono,
	}
	if m.warpCache.ok && m.warpCache.key == key {
		return m.warpCache.cells
	}
	c := newDotCanvas(cols*2, rows*4)
	var labels []radarLabel
	switch m.pixelScene {
	case pixelSceneNeon:
		drawNeonField(c, an, st)
	case pixelSceneRain:
		drawRainField(c, an, st)
	case pixelSceneCurrents:
		drawCurrentsField(c, an, st)
	case pixelSceneAurora:
		drawAuroraField(c, an, st)
	case pixelSceneFireflies:
		drawFirefliesField(c, an, st)
	case pixelSceneSnow:
		drawSnowField(c, an, st)
	case pixelSceneRadar:
		labels = drawRadarField(c, an, st, blips)
	case pixelSceneGalaxy:
		drawGalaxyField(c, an, st)
	case pixelSceneEuropa:
		drawEuropaField(c, an, st)
	case pixelSceneHole:
		drawBlackHoleField(c, an, st)
	case pixelScenePulsar:
		drawPulsarField(c, an, st)
	case pixelSceneBinary:
		drawBinaryField(c, an, st)
	case pixelSceneComet:
		drawCometField(c, an, st)
	case pixelSceneSaturn:
		drawSaturnField(c, an, st)
	case pixelSceneJupiter:
		drawJupiterField(c, an, st, &m.jupiter, m.pixelTick)
	case pixelSceneEarth:
		drawEarthField(c, an, st)
	case pixelSceneNebula:
		drawNebulaField(c, an, st, &m.nebula, m.pixelTick)
	case pixelSceneCollision:
		drawCollisionField(c, an, st)
	case pixelSceneTransit:
		drawTransitField(c, an, st)
	case pixelSceneDisco:
		drawDiscoField(c, an, m.pixelPos, m.pixelVel, m.pixelEventTicks)
	default:
		drawWarpField(c, m.pixelPos+m.warpDrift, m.pixelVel, m.pixelEventTicks)
	}
	hero := colorAccent
	if snap.Task.ActiveHarness != "" {
		hero = harnessColor(snap.Task.ActiveHarness)
	}
	palette := colorPalette(hero, periodNight)
	if m.pixelMono {
		palette = monoPalette(hero)
	}
	type key2 struct {
		ink uint8
		mat pixelMat
	}
	styles := map[key2]lipgloss.Style{}
	cells := make([][]string, rows)
	for row := 0; row < rows; row++ {
		cells[row] = make([]string, cols)
		for col := 0; col < cols; col++ {
			bits, ink, mat := c.cell(col, row)
			if bits == 0 {
				continue
			}
			k := key2{ink, mat}
			st, ok := styles[k]
			if !ok {
				st = lipgloss.NewStyle().Foreground(palette(ink, mat))
				styles[k] = st
			}
			cells[row][col] = st.Render(string(rune(0x2800) + bits))
		}
	}
	// Radar labels: session names written beside their blips.
	var placed []warpLabel
	for _, lb := range labels {
		style := lipgloss.NewStyle().Foreground(palette(inkMid, matRadar))
		if lb.alert {
			style = lipgloss.NewStyle().Foreground(palette(inkLight, matRadarAlert))
		}
		if lb.row < 0 || lb.row >= rows {
			continue
		}
		wl := warpLabel{col: lb.col, row: lb.row}
		for _, r := range lb.text {
			wl.glyphs = append(wl.glyphs, style.Render(string(r)))
		}
		placed = append(placed, wl)
	}
	m.warpCache = warpRenderCache{key: key, cells: cells, labels: placed, ok: true}
	return cells
}

// labelFits reports whether n cells starting at col are open sky on this row: blank in the
// rendered line (with a column of air either side), clear of the floating cards, and wholly
// outside the row's text span — so a label is drawn whole or not at all.
func labelFits(line string, col, n, width int, blocked func(x int) bool) bool {
	plain := stripANSISimple(line)
	runes := []rune(plain)
	if lipgloss.Width(plain) != len(runes) {
		return false
	}
	first, last := -1, -1
	for x, r := range runes {
		if r != ' ' && !blocked(x) {
			if first < 0 {
				first = x
			}
			last = x
		}
	}
	for x := col - 1; x <= col+n; x++ {
		if x < 0 || x >= width || blocked(x) || (x < len(runes) && runes[x] != ' ') {
			return false
		}
	}
	return first < 0 || col+n-1 < first-warpTextGapL || col > last+warpTextGapR
}

// radarBlips lists every session as a radar contact.
func (m *Model) radarBlips() []radarBlip {
	var out []radarBlip
	for _, it := range m.orderedSidebarSnapshots() {
		s := it.snap
		state := 0
		switch {
		case s.Task.State == core.StateNeedsInput:
			state = 2
		case s.Task.State == core.StateError:
			state = 3
		case s.Task.State == core.StateRunning || len(s.BgTasks) > 0 || countRunningSubagents(s.Subagents) > 0:
			state = 1
		}
		name := s.Task.Name
		if name == "" {
			name = s.Task.ID
		}
		out = append(out, radarBlip{id: s.Task.ID, name: name, state: state})
	}
	return out
}

// ambientReadout is the HUD's live figure for the ambient scenes.
func (m *Model) ambientReadout() string {
	st := ambientState{pos: m.pixelPos, drift: m.warpDrift, vel: m.pixelVel}
	e := st.energy()
	moving := m.pixelVel > 0
	switch m.pixelScene {
	case pixelSceneNeon:
		if !moving {
			return "cruising"
		}
		return fmt.Sprintf("%.0f km/h", 60+e*180)
	case pixelSceneRain:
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
	case pixelSceneCurrents:
		if !moving {
			return "calm"
		}
		return fmt.Sprintf("%.0f kn", 4+e*36)
	case pixelSceneAurora:
		return fmt.Sprintf("kp %d", 1+int(e*8))
	case pixelSceneFireflies:
		if !moving {
			return "dusk"
		}
		return "stirring"
	case pixelSceneSnow:
		depth := math.Min(7, st.drift*0.01+st.pos*0.004)
		if e > 0.45 {
			return fmt.Sprintf("blizzard · %.1f cm", depth*2)
		}
		return fmt.Sprintf("%.1f cm", depth*2)
	case pixelSceneRadar:
		blips := m.radarBlips()
		need := 0
		for _, b := range blips {
			if b.state == 2 || b.state == 3 {
				need++
			}
		}
		contacts := fmt.Sprintf("%d contacts", len(blips))
		if len(blips) == 1 {
			contacts = "1 contact"
		}
		if need > 0 {
			return fmt.Sprintf("%s · %d need you", contacts, need)
		}
		return contacts
	case pixelSceneGalaxy:
		return fmt.Sprintf("%.0f Myr", (st.pos*0.012+st.drift*0.02)/(2*math.Pi)*250)
	case pixelSceneEuropa:
		return europaReadout(st.pos, st.drift, st.vel)
	case pixelScenePulsar:
		return pulsarReadout(st.vel, st.event > 0)
	case pixelSceneBinary:
		return binaryReadout(st.pos, st.drift, st.vel)
	case pixelSceneComet:
		return cometReadout(st.pos, st.drift, st.vel)
	case pixelSceneSaturn:
		return saturnReadout(st.pos, st.drift, st.vel)
	case pixelSceneJupiter:
		return jupiterReadout(st.pos, st.drift, &m.jupiter, m.pixelTick)
	case pixelSceneEarth:
		return earthReadout(st.pos, st.drift)
	case pixelSceneNebula:
		return nebulaReadout(st.pos+st.drift*nebulaIdleRate, &m.nebula, m.pixelTick)
	case pixelSceneCollision:
		return collisionReadout(st.pos, st.drift)
	case pixelSceneTransit:
		return transitReadout(st.pos, st.drift, st.vel)
	case pixelSceneHole:
		if !moving {
			return "holding"
		}
		return fmt.Sprintf("spin %.0f%%", 100*math.Min(1, m.pixelVel/pixelMaxVel))
	}
	return ""
}

// sceneDrifts reports scenes that keep a slow idle motion when you stop typing.
func sceneDrifts(s pixelSceneKind) bool {
	switch s {
	case pixelSceneWarp, pixelSceneNeon, pixelSceneRain, pixelSceneCurrents, pixelSceneAurora,
		pixelSceneFireflies, pixelSceneSnow, pixelSceneRadar, pixelSceneGalaxy,
		pixelSceneEuropa, pixelSceneHole, pixelScenePulsar, pixelSceneBinary, pixelSceneComet,
		pixelSceneSaturn, pixelSceneJupiter, pixelSceneEarth, pixelSceneNebula, pixelSceneCollision,
		pixelSceneTransit:
		return true
	}
	return false
}

type warpRect struct{ x0, x1, y0, y1 int }

func (r warpRect) has(x, y int) bool { return x >= r.x0 && x <= r.x1 && y >= r.y0 && y <= r.y1 }

// composeWarp draws the ambient scene into the blank space of a rendered Chat frame.
func (m *Model) composeWarp(frame string) string {
	if m.mode != modeChat {
		return frame
	}
	snap, ok := m.mgr.Snapshot(m.activeTaskID)
	if !ok || !m.warpActive(snap) {
		return frame
	}
	lines := strings.Split(frame, "\n")
	top, bottom := 2, m.chatProseEndY
	if bottom >= len(lines) {
		bottom = len(lines) - 1
	}
	rows := bottom - top + 1
	if rows < warpMinRows {
		return frame
	}
	var keepOut []warpRect
	if m.sidebarEndY >= m.sidebarTopY && m.sidebarEndX >= m.sidebarX && m.sidebarTopY >= top {
		keepOut = append(keepOut, warpRect{m.sidebarX - 1, m.sidebarEndX + 1, m.sidebarTopY, m.sidebarEndY})
	}
	if m.tipEndY >= m.tipTopY && m.tipEndX >= m.tipX {
		keepOut = append(keepOut, warpRect{m.tipX - 1, m.tipEndX + 1, m.tipTopY, m.tipEndY})
	}
	// The field spans the whole screen so its vanishing point stays put at the centre even as
	// the composer grows or a dropdown opens mid-typing; only the chat rows are sampled. It's
	// rendered before the HUD so the readout matches the frame.
	cells := m.warpCells(snap, m.width, m.height, m.spaceAnchorFor(top, bottom))
	// HUD: a one-line readout at the bottom-right of the chat, if that corner is blank.
	hud := m.warpHUD()
	hudW := lipgloss.Width(hud)
	hudX := m.width - warpHUDGapCols - hudW
	hudY := bottom
	if hudX > 0 && pixelRowClear(lines[hudY], hudX-warpTextGapR) && !rectsHit(keepOut, hudX, hudY) && !rectsHit(keepOut, hudX+hudW-1, hudY) {
		keepOut = append(keepOut, warpRect{hudX - 1, hudX + hudW, hudY, hudY})
		m.pixelStripX, m.pixelStripEndX, m.pixelStripTopY, m.pixelStripEndY = hudX, hudX+hudW-1, hudY, hudY
	} else {
		hud = ""
	}
	for y := top; y <= bottom && y < len(cells); y++ {
		blocked := func(x int) bool { return rectsHit(keepOut, x, y) }
		row := cells[y]
		for _, lb := range m.warpCache.labels {
			if lb.row != y || !labelFits(lines[y], lb.col, len(lb.glyphs), m.width, blocked) {
				continue
			}
			if &row[0] == &cells[y][0] {
				row = append([]string(nil), cells[y]...)
			}
			for i, g := range lb.glyphs {
				row[lb.col+i] = g
			}
		}
		lines[y] = warpRow(lines[y], row, m.width, blocked)
	}
	if hud != "" {
		lines[hudY] = overlayRightBox(lines[hudY], hudX, hud, m.width)
	}
	return strings.Join(lines, "\n")
}

func rectsHit(rs []warpRect, x, y int) bool {
	for _, r := range rs {
		if r.has(x, y) {
			return true
		}
	}
	return false
}

// spaceAnchorFor places europa / black-hole scenes in the biggest open area: the column to
// the right of the prose (whose width is capped, so the anchor stays steady as text scrolls),
// below the Sessions box and tip card. Narrow screens fall back to the chat's centre.
func (m *Model) spaceAnchorFor(top, bottom int) spaceAnchor {
	gutter := timelineLeftGutter(m.width)
	proseRight := gutter + 2 + min(94, m.width-gutter-6) + 3
	openL, openR := proseRight, m.width-2
	openTop := top
	if m.sidebarEndY >= m.sidebarTopY && m.sidebarTopY >= top {
		openTop = max(openTop, m.sidebarEndY+1)
	}
	if m.tipEndY >= m.tipTopY {
		openTop = max(openTop, m.tipEndY+1)
	}
	if openR-openL >= 34 && bottom-openTop >= 10 {
		cx := float64(openL+openR) / 2
		cy := float64(openTop+bottom) / 2
		return spaceAnchor{cx: cx*2 + 1, cy: cy*4 + 2, r: float64(openR-openL) * 0.95,
			top: float64(openTop) * 4, bottom: float64(bottom+1) * 4,
			chatTop: float64(top) * 4, chatBottom: float64(bottom+1) * 4}
	}
	cx := float64(m.width) / 2
	cy := float64(top+bottom) / 2
	return spaceAnchor{cx: cx * 2, cy: cy*4 + 2, r: math.Min(float64(m.width)*0.8, 140),
		top: float64(top) * 4, bottom: float64(bottom+1) * 4,
		chatTop: float64(top) * 4, chatBottom: float64(bottom+1) * 4}
}

// warpHUD is the corner readout for the space scenes.
func (m *Model) warpHUD() string {
	title := lipgloss.NewStyle().Foreground(colorMuted).Italic(true)
	dim := lipgloss.NewStyle().Foreground(colorDim)
	name := "✦ " + pixelSceneTitle(m.pixelScene)
	wpm := ""
	if w := m.pixelWPM(m.currentNow()); w > 0 && m.pixelVel > 0 {
		wpm = fmt.Sprintf(" · %d wpm", w)
	}
	switch {
	case m.pixelPreviewing:
		return title.Render(name) + dim.Render(" · preview · Enter to keep")
	case m.pixelHovered:
		return title.Render(name) + dim.Render(" · click ↻ "+string(nextPixelScene(m.pixelScene)))
	case m.pixelScene != pixelSceneWarp && sceneDrifts(m.pixelScene):
		return title.Render(name) + dim.Render(" · "+m.ambientReadout()+wpm)
	case m.pixelScene == pixelSceneDisco:
		if m.pixelVel <= 0 {
			return title.Render(name) + dim.Render(" · paused")
		}
		bpm := 90 + m.pixelVel/pixelMaxVel*70
		return title.Render(name) + dim.Render(fmt.Sprintf(" · %.0f bpm", bpm)+wpm)
	case m.pixelScene == pixelSceneHole:
		state := " · holding"
		if m.pixelVel > 0 {
			state = fmt.Sprintf(" · spin %.0f%%", 100*math.Min(1, m.pixelVel/pixelMaxVel))
		}
		return title.Render(name) + dim.Render(state+wpm)
	case m.pixelVel > 0:
		readout := ""
		if wpm := m.pixelWPM(m.currentNow()); wpm > 0 {
			readout = fmt.Sprintf(" · %d wpm", wpm)
		}
		label := "warp"
		if warpBoost(m.pixelVel, 0) >= 0.5 {
			label = "hyperspace"
		}
		return title.Render(fmt.Sprintf("✦ %s %.1f", label, 1+m.pixelVel/pixelMaxVel*8)) + dim.Render(readout)
	default:
		return title.Render("✦ holding") + dim.Render(fmt.Sprintf(" · %.2f ly", m.pixelPos/4000))
	}
}

// warpRow writes star cells into the blank runs before and after a row's text. A cell is
// blank only if it is an unstyled space (no background, not part of a link); interior gaps
// between words are never touched, and text keeps a small clear margin.
func warpRow(line string, stars []string, width int, blocked func(x int) bool) string {
	// Pass 1: classify columns.
	info := make([]bool, 0, width) // true = unstyled space
	var bg, link bool
	for i := 0; i < len(line); {
		if line[i] == 0x1b {
			n, sgr, osc := scanEscape(line[i:])
			if sgr != "" {
				bg = sgrBackground(sgr, bg)
			}
			if osc != "" {
				link = oscOpensLink(osc)
			}
			i += n
			continue
		}
		r, size := decodeRune(line[i:])
		rw := runewidth.RuneWidth(r)
		if rw == 0 {
			i += size
			continue
		}
		free := r == ' ' && !bg && !link
		for k := 0; k < rw; k++ {
			info = append(info, free && rw == 1)
		}
		i += size
	}
	lineW := len(info)
	if lineW != lipgloss.Width(line) {
		// Our per-rune count disagrees with lipgloss (emoji presentation, ZWJ, ambiguous
		// widths): leave the row untouched rather than risk shifting or wrapping it.
		return line
	}
	// The row's text spans first..last. Floating cards (blocked cells) don't count as text:
	// the open sky between the prose and the Sessions box / tip card is fair game.
	first, last := -1, -1
	for x, free := range info {
		if !free && !blocked(x) {
			if first < 0 {
				first = x
			}
			last = x
		}
	}
	isFree := func(x int) bool {
		if x < 0 || x >= width || x >= len(stars) || stars[x] == "" || blocked(x) {
			return false
		}
		if first < 0 { // an empty row
			return true
		}
		return x < first-warpTextGapL || x > last+warpTextGapR
	}
	// Pass 2: rebuild, swapping free blank cells for stars.
	var b strings.Builder
	b.Grow(len(line) + 64)
	active := ""
	col := 0
	for i := 0; i < len(line); {
		if line[i] == 0x1b {
			n, sgr, _ := scanEscape(line[i:])
			if sgr != "" {
				if isSGRReset(sgr) {
					active = ""
				} else {
					active += sgr
				}
			}
			b.WriteString(line[i : i+n])
			i += n
			continue
		}
		r, size := decodeRune(line[i:])
		rw := runewidth.RuneWidth(r)
		if rw == 1 && r == ' ' && isFree(col) {
			if active != "" {
				b.WriteString("\x1b[0m")
			}
			b.WriteString(stars[col])
			b.WriteString(active)
		} else {
			b.WriteString(line[i : i+size])
		}
		col += rw
		i += size
	}
	// Past the end of the rendered text the row is open space.
	var tail strings.Builder
	pending := 0
	for x := lineW; x < width; x++ {
		if isFree(x) {
			tail.WriteString(strings.Repeat(" ", pending))
			pending = 0
			tail.WriteString(stars[x])
		} else {
			pending++
		}
	}
	if tail.Len() > 0 {
		if active != "" {
			b.WriteString("\x1b[0m")
		}
		b.WriteString(tail.String())
	}
	return b.String()
}

// scanEscape measures the escape sequence at s[0] (ESC), returning its byte length plus the
// full sequence when it is an SGR (CSI … m) or an OSC.
func scanEscape(s string) (n int, sgr, osc string) {
	if len(s) < 2 {
		return len(s), "", ""
	}
	switch s[1] {
	case '[':
		j := 2
		for j < len(s) && (s[j] < 0x40 || s[j] > 0x7E) {
			j++
		}
		if j < len(s) {
			j++
		}
		if s[j-1] == 'm' {
			return j, s[:j], ""
		}
		return j, "", ""
	case ']':
		j := 2
		for j < len(s) {
			if s[j] == 0x07 {
				return j + 1, "", s[:j+1]
			}
			if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
				return j + 2, "", s[:j+2]
			}
			j++
		}
		return len(s), "", s
	default:
		return 2, "", ""
	}
}

func isSGRReset(sgr string) bool {
	p := strings.TrimSuffix(strings.TrimPrefix(sgr, "\x1b["), "m")
	return p == "" || p == "0"
}

// sgrBackground folds an SGR sequence into the "has a background (or reverse video)" state.
func sgrBackground(sgr string, bg bool) bool {
	params := strings.Split(strings.TrimSuffix(strings.TrimPrefix(sgr, "\x1b["), "m"), ";")
	for i := 0; i < len(params); i++ {
		switch p := params[i]; p {
		case "", "0", "49", "27":
			bg = false
		case "7", "48":
			bg = true
			if p == "48" && i+1 < len(params) {
				if params[i+1] == "5" {
					i += 2
				} else if params[i+1] == "2" {
					i += 4
				}
			}
		case "38", "58":
			if i+1 < len(params) {
				if params[i+1] == "5" {
					i += 2
				} else if params[i+1] == "2" {
					i += 4
				}
			}
		default:
			if len(p) == 2 && p[0] == '4' && p[1] >= '0' && p[1] <= '7' {
				bg = true
			} else if len(p) == 3 && p[0] == '1' && p[1] == '0' && p[2] >= '0' && p[2] <= '7' {
				bg = true
			}
		}
	}
	return bg
}

// oscOpensLink reports whether an OSC 8 sequence opens a hyperlink (non-empty URI).
func oscOpensLink(osc string) bool {
	body := strings.TrimPrefix(osc, "\x1b]")
	if !strings.HasPrefix(body, "8;") {
		return false
	}
	body = strings.TrimSuffix(strings.TrimSuffix(body, "\x07"), "\x1b\\")
	parts := strings.SplitN(body, ";", 3)
	return len(parts) == 3 && parts[2] != ""
}

func decodeRune(s string) (rune, int) {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return ' ', 1
	}
	return r, size
}
