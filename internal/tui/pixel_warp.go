package tui

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/pixel"
)

// The /pixel compositor: the scene (internal/pixel) is drawn into the blank space behind
// the conversation. Dots only ever land in the blank runs before and after a row's text (and
// in empty rows), a cell clear of any character, never between words, inside tables/code, or
// in the floating box / tip card.

const (
	warpTextGapL   = 1  // blank columns kept before a row's text
	warpTextGapR   = 2  // blank columns kept after a row's text
	warpMinRows    = 4  // chat rows needed before the field draws at all
	warpMinCols    = 40 // terminal columns needed
	warpHUDGapCols = 1  // breathing room between the HUD and the right edge
)

type warpCacheKey struct {
	scene      pixel.Scene
	anchor     pixel.Anchor
	cols, rows int
	pos, vel   float64
	drift      float64
	event      int
	extra      uint64 // scene-specific state (the tick, for animated scenes)
	seed       uint32 // the showing's variety (pixel.Motion.Seed)
	harness    core.Harness
	theme      string
	mono       bool
	hd         bool
	halfBlock  bool
	cropTop    int
	cropBottom int
	day        int // the calendar day, for weather that changes daily
}

type warpRenderCache struct {
	key         warpCacheKey
	cells       [][]string  // [row][col] styled braille or Kitty placeholder glyph, "" when empty
	labels      []warpLabel // text written into the sky, placed whole or not at all
	ok          bool
	glyphs      warpGlyphs // styled glyphs, kept from frame to frame
	rowBytes    int        // the styled bytes of the scene's rows as last drawn (paces frames)
	uploadBytes int        // bytes of Kitty graphics uploaded for this frame (0 for braille)
}

// warpGlyphs remembers each styled braille glyph (its dots, ink and material) for one palette,
// so a frame styles a glyph once, not once per cell: a full-screen scene has thousands of lit
// cells but a few hundred distinct glyphs, and styling each cell anew was most of a frame's
// cost at 20 fps.
type warpGlyphs struct {
	harness core.Harness
	theme   string
	mono    bool
	styled  map[uint32]string // ink<<24 | material<<8 | dots
}

// warpGlyphsMax bounds the cache; past it, it starts afresh.
const warpGlyphsMax = 1 << 16

// forPalette is the cache for this palette, emptied if the palette changed.
func (g warpGlyphs) forPalette(harness core.Harness, theme string, mono bool) warpGlyphs {
	if g.styled == nil || g.harness != harness || g.theme != theme || g.mono != mono || len(g.styled) > warpGlyphsMax {
		return warpGlyphs{harness: harness, theme: theme, mono: mono, styled: map[uint32]string{}}
	}
	return g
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
	if m.pixelArtOff || !m.inSessionChat() || m.hqSideFocused || m.width < warpMinCols {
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

// warpCells renders the starfield as a grid of styled braille or Kitty HD placeholder cells (cached while at rest).
func (m *Model) warpCells(snap manager.TaskSnapshot, cols, rows int, an pixel.Anchor, cropTop, cropBottom int) [][]string {
	extra := uint64(0)
	if pixel.Animated(m.pixelScene) {
		extra = uint64(m.pix.Tick) // flashes, shocks and impacts animate in real time
	}
	m.pix.Day = pixel.DayNumber(m.currentNow())
	hd := m.pixelHDActive()
	halfBlock := m.pixelHalfBlockActive()
	if !hd {
		m.clearKittyGraphics()
	}
	key := warpCacheKey{
		scene: m.pixelScene, anchor: an,
		cols: cols, rows: rows, pos: m.pix.Pos, vel: m.pix.Vel, event: m.pix.Event,
		drift: m.pix.DriftFor(m.pixelScene), extra: extra, seed: m.pix.Seed,
		harness: snap.Task.ActiveHarness, theme: ActiveThemeID(), mono: m.pixelMono,
		hd: hd, halfBlock: halfBlock, day: m.pix.Day,
	}
	if hd || halfBlock {
		key.cropTop, key.cropBottom = cropTop, cropBottom
	}
	if m.warpCache.ok && m.warpCache.key == key {
		return m.warpCache.cells
	}
	hero := colorAccent
	if snap.Task.ActiveHarness != "" {
		hero = harnessColor(snap.Task.ActiveHarness)
	}
	heroHex := hero.Dark
	if !lipgloss.HasDarkBackground() && hero.Light != "" {
		heroHex = hero.Light
	}
	if halfBlock {
		hbFrame := m.pix.FrameHD(m.pixelScene, cols, rows, an, pixel.HDOptions{
			HalfBlock:  true,
			CellPxW:    m.kittyCaps.CellPxW,
			CellPxH:    m.kittyCaps.CellPxH,
			CellAspect: m.kittyCaps.CellAspect,
			CropTop:    cropTop,
			CropBottom: cropBottom,
			Mono:       m.pixelMono,
			LightTheme: !lipgloss.HasDarkBackground(),
			HeroHex:    heroHex,
		})
		cells := HalfBlockCells(hbFrame)
		m.warpCache = warpRenderCache{key: key, cells: cells, ok: true, glyphs: m.warpCache.glyphs}
		return cells
	}
	if hd {
		// Ultra-light compact Kitty HD diorama: capped to <= 64x30 cells (~200 KB raw,
		// ~8-14 KB paletted PNG) so iTerm2 + tmux stay cool even on 327x95 displays.
		hdFrame := m.pix.FrameHD(m.pixelScene, cols, rows, an, pixel.HDOptions{
			ArtScale:    2,
			PixelScale:  1,
			MaxBoxCols:  64,
			MaxBoxRows:  30,
			MaxRawBytes: 384 << 10,
			CellPxW:     m.kittyCaps.CellPxW,
			CellPxH:     m.kittyCaps.CellPxH,
			CellAspect:  m.kittyCaps.CellAspect,
			CropTop:     cropTop,
			CropBottom:  cropBottom,
			Mono:        m.pixelMono,
			LightTheme:  !lipgloss.HasDarkBackground(),
			HeroHex:     heroHex,
		})
		cells := make([][]string, rows)
		for row := 0; row < rows; row++ {
			cells[row] = make([]string, cols)
		}
		if hdFrame.Empty() {
			m.clearKittyGraphics()
			m.warpCache = warpRenderCache{key: key, cells: cells, ok: true, glyphs: m.warpCache.glyphs}
			return cells
		}
		nextID := m.kittyRing.NextID()
		uploadBytes, err := EncodeKittyVirtualImage(hdFrame.Image, nextID, hdFrame.BoxCols, hdFrame.BoxRows, KittyFormatPalettedPNG, m.kittyCaps.InTmux)
		if err == nil && len(uploadBytes) > 0 {
			for br := 0; br < hdFrame.BoxRows; br++ {
				screenRow := hdFrame.MinRow + br
				if screenRow < 0 || screenRow >= rows {
					continue
				}
				for bc := 0; bc < hdFrame.BoxCols; bc++ {
					if !hdFrame.CellLit[br*hdFrame.BoxCols+bc] {
						continue
					}
					screenCol := hdFrame.MinCol + bc
					if screenCol < 0 || screenCol >= cols {
						continue
					}
					cells[screenRow][screenCol] = KittyPlaceholderCell(nextID, br, bc)
				}
			}
			m.kittyStager.StageKittyImage(nextID, uploadBytes, m.kittyCaps.InTmux)
			m.warpCache = warpRenderCache{key: key, cells: cells, ok: true, glyphs: m.warpCache.glyphs, uploadBytes: len(uploadBytes)}
			return cells
		}
		// Encoding failed unexpectedly: fall through safely to classic Braille.
		m.clearKittyGraphics()
	}
	frame, labels := m.pix.Frame(m.pixelScene, cols, rows, an, nil)
	palette := colorPalette(hero)
	if m.pixelMono {
		palette = monoPalette(hero)
	}
	type key2 struct {
		ink uint8
		mat pixel.Mat
	}
	styles := map[key2]lipgloss.Style{}
	styleFor := func(ink uint8, mat pixel.Mat) lipgloss.Style {
		k := key2{ink, mat}
		st, ok := styles[k]
		if !ok {
			st = lipgloss.NewStyle().Foreground(palette(ink, mat))
			styles[k] = st
		}
		return st
	}
	glyphs := m.warpCache.glyphs.forPalette(snap.Task.ActiveHarness, ActiveThemeID(), m.pixelMono)
	cells := make([][]string, rows)
	for row := 0; row < rows; row++ {
		cells[row] = make([]string, cols)
		for col := 0; col < cols; col++ {
			c := frame[row*cols+col]
			if c.Bits == 0 {
				continue
			}
			k := uint32(c.Ink)<<24 | uint32(c.Mat)<<8 | uint32(c.Bits)
			g, ok := glyphs.styled[k]
			if !ok {
				g = styleFor(c.Ink, c.Mat).Render(string(rune(0x2800 + int(c.Bits))))
				glyphs.styled[k] = g
			}
			cells[row][col] = g
		}
	}
	// Sky labels a scene wrote (none today), placed later only where they fit.
	var placed []warpLabel
	for _, lb := range labels {
		if lb.Row < 0 || lb.Row >= rows {
			continue
		}
		style := styleFor(lb.Ink, lb.Mat)
		wl := warpLabel{col: lb.Col, row: lb.Row}
		for _, r := range lb.Text {
			wl.glyphs = append(wl.glyphs, style.Render(string(r)))
		}
		placed = append(placed, wl)
	}
	m.warpCache = warpRenderCache{key: key, cells: cells, labels: placed, ok: true, glyphs: glyphs}
	return cells
}

// labelFits reports whether n cells starting at col are open sky on this row: blank in the
// rendered line (with a column of air either side), clear of the floating cards, and wholly
// outside the row's text span — so a label is drawn whole or not at all.
func labelFits(line string, col, n, width int, blocked func(x int) bool) bool {
	plain := ansi.Strip(line)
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

type warpRect struct{ x0, x1, y0, y1 int }

func (r warpRect) has(x, y int) bool { return x >= r.x0 && x <= r.x1 && y >= r.y0 && y <= r.y1 }

// composeWarp draws the ambient scene into the blank space of a rendered Chat frame.
func (m *Model) composeWarp(frame string) string {
	snap, ok := m.chatMeta()
	if !ok || !m.warpActive(snap) {
		m.clearKittyGraphics()
		return frame
	}
	lines := strings.Split(frame, "\n")
	top, bottom := 2, m.chatProseEndY
	if bottom >= len(lines) {
		bottom = len(lines) - 1
	}
	rows := bottom - top + 1
	if rows < warpMinRows {
		m.clearKittyGraphics()
		return frame
	}
	var keepOut []warpRect
	if m.hqSideEndY >= m.hqSideTopY && m.hqSideEndX >= m.hqSideX {
		keepOut = append(keepOut, warpRect{m.hqSideX - 1, m.hqSideEndX + 1, m.hqSideTopY, m.hqSideEndY})
	}
	if m.hqDetailRect.x0 > 0 {
		keepOut = append(keepOut, m.hqDetailRect)
	}
	if m.tipEndY >= m.tipTopY && m.tipEndX >= m.tipX {
		keepOut = append(keepOut, warpRect{m.tipX - 1, m.tipEndX + 1, m.tipTopY, m.tipEndY})
	}
	// The field spans the whole screen so its vanishing point stays put at the centre even as
	// the composer grows or a dropdown opens mid-typing; only the chat rows are sampled. It's
	// rendered before the HUD so the readout matches the frame.
	cells := m.warpCells(snap, m.width, m.height, m.spaceAnchorFor(top, bottom), top, bottom)
	// HUD: a one-line readout at the bottom-right of the chat pane, if that corner is blank.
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
	// Trivia: a note on what the scene shows, just above the HUD, if those rows are blank.
	var note []string
	noteX, noteY := 0, 0
	m.pixelNoteX, m.pixelNoteTopY, m.pixelNoteEndY = -1, -1, -1
	if hud != "" {
		note, noteX, noteY = m.placeTrivia(lines, top, hudX+hudW, hudY, keepOut)
		if len(note) > 0 {
			keepOut = append(keepOut, warpRect{noteX - 1, hudX + hudW, noteY, noteY + len(note) - 1})
			m.pixelNoteX, m.pixelNoteTopY, m.pixelNoteEndY = noteX, noteY, noteY+len(note)-1
		}
	}
	rowBytes := 0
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
		lines[y] = mergeSGRRuns(warpRow(lines[y], row, m.width, blocked))
		rowBytes += len(lines[y])
	}
	// Image payloads transfer as a single GPU upload rather than per-cell glyph shaping,
	// so weight them at half the text-cell budget to keep 15-20 fps fluid on 327x95 screens.
	m.warpCache.rowBytes = rowBytes + m.warpCache.uploadBytes/2
	if hud != "" {
		lines[hudY] = overlayRightBox(lines[hudY], hudX, hud, m.width)
	}
	for i, ln := range note {
		lines[noteY+i] = overlayRightBox(lines[noteY+i], noteX, ln, m.width)
	}
	return strings.Join(lines, "\n")
}

// warpTriviaCols is the widest a trivia note runs.
const warpTriviaCols = 46

// placeTrivia lays the scene's note out in the rows just above the HUD, its right edge on the
// HUD's (right), and returns the styled lines and where they go; nothing if the note is off,
// there's no note now, or any of those rows has text or a floating card in the way.
func (m *Model) placeTrivia(lines []string, top, right, hudY int, keepOut []warpRect) ([]string, int, int) {
	if m.pixelTriviaOff || m.pixelPreviewing {
		return nil, 0, 0
	}
	text := m.pix.TriviaNote(m.pixelScene)
	width := min(warpTriviaCols, m.width/3)
	if text == "" || width < 24 {
		return nil, 0, 0
	}
	wrapped := wrapPlain(text, width)
	blockW := 0
	for _, ln := range wrapped {
		blockW = max(blockW, lipgloss.Width(ln))
	}
	x, y := right-blockW, hudY-len(wrapped)
	if y < top || x <= 0 {
		return nil, 0, 0
	}
	for row := y; row < hudY; row++ {
		if !pixelRowClear(lines[row], x-warpTextGapR) || rectsHit(keepOut, x, row) || rectsHit(keepOut, right-1, row) {
			return nil, 0, 0
		}
	}
	style := lipgloss.NewStyle().Foreground(colorDim).Italic(true)
	out := make([]string, len(wrapped))
	for i, ln := range wrapped {
		out[i] = style.Render(ln)
	}
	return out, x, y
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
// full height: the floating box and tip card float over it. Narrow screens fall back to the
// chat's centre.
func (m *Model) spaceAnchorFor(top, bottom int) pixel.Anchor {
	gutter := timelineLeftGutter(m.width)
	proseRight := gutter + 2 + min(94, m.width-gutter-6) + 3
	openL, openR := proseRight, m.width-2
	// The floating box and tip card float over the scene rather than pushing it down: the
	// scene keeps the column's full height, and cells under a card are simply not drawn.
	openTop := top
	if openR-openL >= 34 && bottom-openTop >= 10 {
		cx := float64(openL+openR) / 2
		cy := float64(openTop+bottom) / 2
		return pixel.NewAnchor(cx*2+1, cy*4+2, float64(openR-openL)*0.95,
			float64(openTop)*4, float64(bottom+1)*4, float64(top)*4, float64(bottom+1)*4)
	}
	cx := float64(m.width) / 2
	cy := float64(top+bottom) / 2
	return pixel.NewAnchor(cx*2, cy*4+2, math.Min(float64(m.width)*0.8, 140),
		float64(top)*4, float64(bottom+1)*4, float64(top)*4, float64(bottom+1)*4)
}

// warpHUD is the corner readout for the space scenes.
func (m *Model) warpHUD() string {
	title := lipgloss.NewStyle().Foreground(colorMuted).Italic(true)
	dim := lipgloss.NewStyle().Foreground(colorDim)
	name := "✦ " + pixel.Title(m.pixelScene)
	wpm := ""
	if w := m.pixelWPM(m.currentNow()); w > 0 && m.pix.Vel > 0 {
		wpm = fmt.Sprintf(" · %d wpm", w)
	}
	switch {
	case m.pixelPreviewing:
		return title.Render(name) + dim.Render(" · preview · Enter to keep")
	case m.pixelHovered:
		return title.Render(name) + dim.Render(" · click ↻ "+string(pixel.Next(m.pixelScene)))
	}
	m.pix.Day = pixel.DayNumber(m.currentNow())
	caption, figure := m.pix.Status(m.pixelScene, nil)
	if figure != "" {
		figure = " · " + figure
	}
	return title.Render("✦ "+caption) + dim.Render(figure+wpm)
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
	// the open sky between the prose and the floating box / tip card is fair game.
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

// mergeSGRRuns drops a reset that's immediately followed by the very style it ended. Each
// styled glyph comes wrapped in its colour and a reset, so a run of one colour repeats both
// for every glyph; a full-screen scene's rows come out much shorter, for the terminal to draw
// 20 times a second, and look exactly the same. It merges only when that one style is all
// that was set since the last reset, so nothing set earlier is lost.
func mergeSGRRuns(line string) string {
	if strings.IndexByte(line, 0x1b) < 0 {
		return line
	}
	var b strings.Builder
	b.Grow(len(line))
	open := "" // the style sequences set since the last reset
	for i := 0; i < len(line); {
		if line[i] != 0x1b {
			j := strings.IndexByte(line[i:], 0x1b)
			if j < 0 {
				j = len(line) - i
			}
			b.WriteString(line[i : i+j])
			i += j
			continue
		}
		n, sgr, _ := scanEscape(line[i:])
		if sgr != "" && isSGRReset(sgr) && open != "" && i+n < len(line) && line[i+n] == 0x1b {
			n2, next, _ := scanEscape(line[i+n:])
			if next == open {
				i += n + n2 // the same style straight back: keep it on
				continue
			}
		}
		if sgr != "" {
			if isSGRReset(sgr) {
				open = ""
			} else {
				open += sgr
			}
		}
		b.WriteString(line[i : i+n])
		i += n
	}
	return b.String()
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
