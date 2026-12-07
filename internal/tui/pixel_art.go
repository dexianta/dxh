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
	pixelArtSettingKey  = "pixel_art"
	pixelPropSettingKey = "pixel_prop"
)

type pixelPropKind string

const (
	pixelPropBloom pixelPropKind = "bloom"
	pixelPropFlame pixelPropKind = "flame"
	pixelPropEQ    pixelPropKind = "eq"
)

func parsePixelProp(raw string) pixelPropKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "flame", "fire", "campfire":
		return pixelPropFlame
	case "eq", "equalizer", "bars", "synth":
		return pixelPropEQ
	default:
		return pixelPropBloom
	}
}

func nextPixelProp(cur pixelPropKind) pixelPropKind {
	switch cur {
	case pixelPropBloom:
		return pixelPropFlame
	case pixelPropFlame:
		return pixelPropEQ
	default:
		return pixelPropBloom
	}
}

func pixelPropLabel(p pixelPropKind) string {
	switch p {
	case pixelPropFlame:
		return "campfire"
	case pixelPropEQ:
		return "equalizer"
	default:
		return "bloom"
	}
}

// noteTypingActivity boosts reactive typing heat on each composer keystroke/edit.
func (m *Model) noteTypingActivity(delta float64) {
	if delta <= 0 {
		return
	}
	m.typingKeystrokes++
	m.typingHeat += delta
	if m.typingHeat > 1.0 {
		m.typingHeat = 1.0
	}
}

// decayTypingActivity smoothly cools typing heat on each 120ms tick, resting at a
// gentle floor while a draft is sitting in the composer.
func (m *Model) decayTypingActivity() {
	m.pixelTick++
	floor := 0.0
	if m.mode == modeChat && len(m.inputRunes) > 0 {
		floor = min(0.36, 0.08+float64(len(m.inputRunes))/180.0)
	}
	if m.typingHeat > floor {
		m.typingHeat *= 0.88
		if m.typingHeat < floor {
			m.typingHeat = floor
		}
	} else if m.typingHeat < floor {
		m.typingHeat = floor
	}
	if m.typingHeat < 0.02 && floor == 0 {
		m.typingHeat = 0
	}
}

// typingIntensityLevel maps typingHeat [0..1] to discrete levels 0..5.
func (m *Model) typingIntensityLevel() int {
	h := m.typingHeat
	switch {
	case h >= 0.82:
		return 5
	case h >= 0.60:
		return 4
	case h >= 0.40:
		return 3
	case h >= 0.22:
		return 2
	case h >= 0.06:
		return 1
	default:
		return 0
	}
}

// setPixelCommand handles /pixel [on|off|bloom|flame|eq].
func (m *Model) setPixelCommand(args string) {
	arg := strings.ToLower(strings.TrimSpace(args))
	switch arg {
	case "on", "show":
		m.pixelArtOff = false
	case "off", "hide":
		m.pixelArtOff = true
	case "bloom", "tree", "plant":
		m.pixelArtOff = false
		m.pixelProp = pixelPropBloom
		_ = m.mgr.SaveSetting(pixelPropSettingKey, string(m.pixelProp))
	case "flame", "fire", "campfire":
		m.pixelArtOff = false
		m.pixelProp = pixelPropFlame
		_ = m.mgr.SaveSetting(pixelPropSettingKey, string(m.pixelProp))
	case "eq", "equalizer", "bars", "synth":
		m.pixelArtOff = false
		m.pixelProp = pixelPropEQ
		_ = m.mgr.SaveSetting(pixelPropSettingKey, string(m.pixelProp))
	case "":
		m.pixelArtOff = !m.pixelArtOff
	default:
		m.setErrorToast("Usage: /pixel [on|off|bloom|flame|eq]")
		return
	}
	val := ""
	if m.pixelArtOff {
		val = "off"
	}
	if err := m.mgr.SaveSetting(pixelArtSettingKey, val); err != nil {
		m.setErrorToast("Save pixel setting failed: " + err.Error())
		return
	}
	if m.pixelArtOff {
		m.setToast("Pixel art hidden · /pixel on to bring it back")
	} else {
		m.setToast(fmt.Sprintf("✦ Pixel art ON (%s) · /pixel [bloom|flame|eq|off]", pixelPropLabel(m.pixelProp)))
	}
}

// pixelLoungeAllowed reports whether the bottom-right Pixel Lounge may render without
// competing with prompts, cards, or focused panels.
func (m *Model) pixelLoungeAllowed(snap manager.TaskSnapshot) bool {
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

// --- Half-block pixel canvas (2 vertical pixels per terminal row) ---

type pixelCanvas struct {
	w, h  int
	cells [][]byte
}

func newPixelCanvas(w, h int) *pixelCanvas {
	if h%2 != 0 {
		h++
	}
	cells := make([][]byte, h)
	for y := 0; y < h; y++ {
		row := make([]byte, w)
		for x := 0; x < w; x++ {
			row[x] = '.'
		}
		cells[y] = row
	}
	return &pixelCanvas{w: w, h: h, cells: cells}
}

func (c *pixelCanvas) set(x, y int, tok byte) {
	if x < 0 || x >= c.w || y < 0 || y >= c.h {
		return
	}
	c.cells[y][x] = tok
}

func (c *pixelCanvas) blit(ox, oy int, rows []string, remap map[byte]byte) {
	for dy, line := range rows {
		for dx := 0; dx < len(line); dx++ {
			ch := line[dx]
			if ch == '.' || ch == ' ' {
				continue
			}
			if remap != nil {
				if r, ok := remap[ch]; ok {
					ch = r
				}
			}
			c.set(ox+dx, oy+dy, ch)
		}
	}
}

func pixelTokenColor(tok byte, primary lipgloss.AdaptiveColor) (lipgloss.AdaptiveColor, bool) {
	switch tok {
	case '.', ' ':
		return lipgloss.AdaptiveColor{}, false
	case 'P':
		return primary, true
	case 'H':
		return colorBright, true
	case 'A':
		return colorAccent, true
	case 'W':
		return colorAmber, true
	case 'G':
		return colorGreen, true
	case 'R':
		return colorRed, true
	case 'C':
		return colorCmd, true
	case 'M':
		return colorMuted, true
	case 'D':
		return colorDim, true
	case 'S':
		return colorSubtle, true
	case 'a':
		return colorAgy, true
	case 'x':
		return colorCodex, true
	case 'c':
		return colorClaude, true
	default:
		return primary, true
	}
}

// render encodes pairs of pixel rows into terminal half-block lines (len = h/2).
func (c *pixelCanvas) render(primary lipgloss.AdaptiveColor) []string {
	out := make([]string, 0, c.h/2)
	for y := 0; y < c.h; y += 2 {
		var b strings.Builder
		for x := 0; x < c.w; x++ {
			tTok := c.cells[y][x]
			bTok := c.cells[y+1][x]
			tCol, tOn := pixelTokenColor(tTok, primary)
			bCol, bOn := pixelTokenColor(bTok, primary)
			switch {
			case !tOn && !bOn:
				b.WriteByte(' ')
			case tOn && !bOn:
				b.WriteString(lipgloss.NewStyle().Foreground(tCol).Render("▀"))
			case !tOn && bOn:
				b.WriteString(lipgloss.NewStyle().Foreground(bCol).Render("▄"))
			case tTok == bTok:
				b.WriteString(lipgloss.NewStyle().Foreground(tCol).Render("█"))
			default:
				b.WriteString(lipgloss.NewStyle().Foreground(tCol).Background(bCol).Render("▀"))
			}
		}
		out = append(out, b.String())
	}
	return out
}

// --- Left-Gutter Pixel Buddy + Reactive Typing Meter / Telemetry ---

type buddyMood int

const (
	moodIdle buddyMood = iota
	moodTyping
	moodWorking
	moodNeedsInput
	moodError
)

func determineBuddyMood(snap manager.TaskSnapshot, typingLvl int) buddyMood {
	if snap.Task.State == core.StateNeedsInput || snap.PendingInput != nil {
		return moodNeedsInput
	}
	if typingLvl >= 1 {
		return moodTyping
	}
	if snap.Task.State == core.StateRunning || len(snap.BgTasks) > 0 || countRunningSubagents(snap.Subagents) > 0 {
		return moodWorking
	}
	if snap.Task.State == core.StateError {
		return moodError
	}
	return moodIdle
}

func renderGutterBuddySprite(harness core.Harness, mood buddyMood, typingLvl, tick, keystrokes int) []string {
	c := newPixelCanvas(10, 8)
	primary := harnessColor(harness)
	if harness == "" {
		primary = colorAccent
	}

	step := (tick / 4) % 2
	if mood == moodTyping {
		step = keystrokes % 2
	}
	blink := mood == moodIdle && (tick%30 == 0 || tick%30 == 1)

	switch harness {
	case core.HarnessCodex:
		// Retro CRT robot buddy
		if mood == moodNeedsInput {
			c.blit(0, 0, []string{
				"....WW....",
				".PPPPPPPP.",
				"PPDDDDDDPP",
				".PDW..WDP.",
				".PDDWWDDP.",
				".PDDDDDDP.",
				".PPPPPPPP.",
				"..P....P..",
			}, nil)
		} else if mood == moodError {
			c.blit(0, 0, []string{
				"..R....R..",
				".PPPPPPPP.",
				".PDDDDDDP.",
				".PDR..RDP.",
				".PDD..DDP.",
				".PDDRRDDP.",
				".PPPPPPPP.",
				"..P....P..",
			}, nil)
		} else {
			eyes := ".PDH..HDP."
			mouth := ".PDDHHDDP."
			if blink {
				eyes = ".PDD..DDP."
			}
			if mood == moodTyping && typingLvl >= 3 {
				mouth = ".PDHHHHDP."
			} else if mood == moodWorking && step == 1 {
				mouth = ".PDDWWDDP."
			}
			top := "..P....P.."
			if mood == moodWorking {
				if step == 0 {
					top = "..A....P.."
				} else {
					top = "..P....A.."
				}
			}
			feet := "..P....P.."
			midSide := ".PDDDDDDP."
			if (mood == moodWorking || mood == moodTyping) && step == 1 {
				midSide = "PPDDDDDDPP"
				feet = "...P..P..."
			}
			c.blit(0, 0, []string{
				top,
				".PPPPPPPP.",
				midSide,
				eyes,
				mouth,
				".PDDDDDDP.",
				".PPPPPPPP.",
				feet,
			}, nil)
		}

	case core.HarnessClaude:
		// Cute pixel crab / spark buddy
		if mood == moodNeedsInput {
			c.blit(0, 0, []string{
				"P...WW...P",
				".PP....PP.",
				"..PPPPPP..",
				".PPPPPPPP.",
				".PPW..WPP.",
				".PPPPPPPP.",
				"..P.PP.P..",
				".P......P.",
			}, nil)
		} else if mood == moodError {
			c.blit(0, 0, []string{
				".P..RR..P.",
				"..P....P..",
				"..PPPPPP..",
				".PPPPPPPP.",
				".PPR..RPP.",
				".PPPPPPPP.",
				"..P.PP.P..",
				"..P....P..",
			}, nil)
		} else {
			claws := ".P......P."
			legs := "..P.PP.P.."
			toes := ".P......P."
			eyes := ".PPH..HPP."
			belly := ".PPPPPPPP."
			if blink {
				eyes = ".PPD..DPP."
			}
			if (mood == moodTyping || mood == moodWorking) && step == 1 {
				claws = "P........P"
				legs = ".P..PP..P."
				toes = "..P....P.."
			}
			if mood == moodTyping && typingLvl >= 3 {
				belly = ".PPPHHPPP."
			}
			c.blit(0, 0, []string{
				claws,
				".PP....PP.",
				"..PPPPPP..",
				".PPPPPPPP.",
				eyes,
				belly,
				legs,
				toes,
			}, nil)
		}

	default:
		// Agy (and default): floating astro-orb with glowing visor & antenna
		if mood == moodNeedsInput {
			c.blit(0, 0, []string{
				"....WW....",
				"....P.....",
				"..PPPPPP..",
				"P.PDDDDP.P",
				".PPWDDWPP.",
				".PPDDDDPP.",
				"..PPPPPP..",
				"...P..P...",
			}, nil)
		} else if mood == moodError {
			c.blit(0, 0, []string{
				"....R.....",
				"....P.....",
				"..PPPPPP..",
				".PPDDDDPP.",
				".PPRDDRPP.",
				".PPDRRDP..",
				"..PPPPPP..",
				"...P..P...",
			}, nil)
		} else {
			tip := "....A....."
			if mood == moodWorking {
				if step == 0 {
					tip = "....W....."
				} else {
					tip = "....H....."
				}
			}
			helmet := "..PPPPPP.."
			eyes := ".PPHDDHPP."
			lower := ".PPDDDDPP."
			thruster := "...P..P..."
			if blink {
				eyes = ".PPDDDDPP."
			}
			if mood == moodTyping && typingLvl >= 2 {
				helmet = ".PPPPPPPP."
			}
			if mood == moodTyping && typingLvl >= 3 {
				lower = ".PPDHHDPP."
			}
			if (mood == moodWorking || mood == moodTyping) && step == 1 {
				thruster = "..A....A.."
			}
			c.blit(0, 0, []string{
				tip,
				"....P.....",
				helmet,
				".PPDDDDPP.",
				eyes,
				lower,
				"..PPPPPP..",
				thruster,
			}, nil)
		}
	}

	// Overlay reactive typing sparks directly onto the buddy's aura!
	if mood == moodTyping {
		sparkCol := byte('A')
		if typingLvl >= 4 {
			sparkCol = 'W'
		}
		if typingLvl >= 5 {
			sparkCol = 'H'
		}
		if typingLvl >= 1 {
			if step == 0 {
				c.set(1, 0, sparkCol)
			} else {
				c.set(8, 0, sparkCol)
			}
		}
		if typingLvl >= 2 {
			c.set(8, 0, 'A')
			c.set(1, 0, sparkCol)
		}
		if typingLvl >= 3 {
			if step == 0 {
				c.set(0, 2, 'W')
				c.set(9, 1, 'C')
			} else {
				c.set(0, 1, 'C')
				c.set(9, 2, 'W')
			}
		}
		if typingLvl >= 4 {
			c.set(0, 0, 'W')
			c.set(9, 0, 'W')
		}
		if typingLvl >= 5 {
			c.set(3, 0, 'H')
			c.set(6, 0, 'H')
		}
	} else if mood == moodWorking {
		if step == 0 {
			c.set(0, 1, 'A')
		} else {
			c.set(9, 1, 'C')
		}
	}

	return c.render(primary)
}

// renderTypingEqualizer renders a reactive 1-row pixel equalizer bar that grows and
// ripples with typingHeat and keystrokes.
func renderTypingEqualizer(width int, heat float64, keystrokes, tick int, primary lipgloss.AdaptiveColor) string {
	bars := []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	n := min(width, 10)
	if n < 4 {
		n = 4
	}
	var b strings.Builder
	phase := float64(keystrokes)*0.95 + float64(tick)*0.22
	for i := 0; i < n; i++ {
		// Bell-shaped envelope peaking toward center + live keystroke wave.
		centerDist := math.Abs(float64(i) - float64(n-1)/2.0)
		env := 1.0 - (centerDist / (float64(n) * 0.72))
		wave := 0.55 + 0.45*math.Sin(phase+float64(i)*1.35)
		val := heat * env * wave
		idx := int(math.Round(val * float64(len(bars)-1)))
		if idx < 0 {
			idx = 0
		}
		if idx >= len(bars) {
			idx = len(bars) - 1
		}
		var col lipgloss.AdaptiveColor
		switch {
		case idx >= 6:
			col = colorBright
		case idx >= 4:
			col = colorAmber
		case idx >= 2:
			col = primary
		default:
			col = colorDim
		}
		b.WriteString(lipgloss.NewStyle().Foreground(col).Render(string(bars[idx])))
	}
	return b.String()
}

// renderPixelContextBar renders a retro segmented context fuel bar (width 8).
func renderPixelContextBar(ctxPct int) string {
	const segs = 8
	filled := (ctxPct*segs + 50) / 100
	if ctxPct > 0 && filled == 0 {
		filled = 1
	}
	if filled > segs {
		filled = segs
	}
	fillCol := colorAccent
	if ctxPct >= 90 {
		fillCol = colorRed
	} else if ctxPct >= 70 {
		fillCol = colorAmber
	}
	var b strings.Builder
	if filled > 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(fillCol).Render(strings.Repeat("▰", filled)))
	}
	if filled < segs {
		b.WriteString(styleDim.Render(strings.Repeat("▱", segs-filled)))
	}
	return b.String()
}

// renderToolDNAStrip renders a compact 1-row pixel fingerprint of tool outcomes in the
// latest turn (green=ok, red=err, amber=edit, accent=running).
func renderToolDNAStrip(snap manager.TaskSnapshot, maxDots int) string {
	items := snap.Timeline
	if len(items) == 0 || maxDots < 2 {
		return ""
	}
	start := 0
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Kind == "user" && strings.TrimSpace(items[i].Text) != "" {
			start = i + 1
			break
		}
	}
	var toks []byte
	for i := start; i < len(items); i++ {
		it := &items[i]
		if it.Kind != "tool" || it.Tool == nil {
			continue
		}
		switch {
		case it.Tool.Status == core.ToolFailed:
			toks = append(toks, 'R')
		case it.Tool.Status == core.ToolRunning || it.Tool.Status == core.ToolPending:
			toks = append(toks, 'A')
		case classifyToolBucket(it.Tool.Name) == bucketEdit:
			toks = append(toks, 'W')
		default:
			toks = append(toks, 'G')
		}
	}
	if len(toks) == 0 {
		return ""
	}
	if len(toks) > maxDots {
		toks = toks[len(toks)-maxDots:]
	}
	var b strings.Builder
	for _, tok := range toks {
		col, _ := pixelTokenColor(tok, colorAccent)
		b.WriteString(lipgloss.NewStyle().Foreground(col).Render("▪"))
	}
	return b.String()
}

// renderLeftGutterPixelWidget builds the compact left-gutter buddy + reactive meter.
func (m *Model) renderLeftGutterPixelWidget(snap manager.TaskSnapshot, gutterW, maxRows int) []string {
	if gutterW < 12 || maxRows < 4 {
		return nil
	}
	typingLvl := m.typingIntensityLevel()
	mood := determineBuddyMood(snap, typingLvl)
	primary := harnessColor(snap.Task.ActiveHarness)
	if snap.Task.ActiveHarness == "" {
		primary = colorAccent
	}

	out := renderGutterBuddySprite(snap.Task.ActiveHarness, mood, typingLvl, m.pixelTick, m.typingKeystrokes)

	if maxRows >= 5 {
		if typingLvl >= 1 {
			eqW := min(gutterW-2, 10)
			out = append(out, renderTypingEqualizer(eqW, m.typingHeat, m.typingKeystrokes, m.pixelTick, primary))
		} else if snap.ContextTokens > 0 && snap.ContextWindow > 0 {
			ctxPct := min(100, (snap.ContextTokens*100)/snap.ContextWindow)
			if ctxPct > 0 {
				out = append(out, renderPixelContextBar(ctxPct))
			}
		}
	}
	if maxRows >= 6 && typingLvl == 0 {
		if dna := renderToolDNAStrip(snap, min(gutterW-2, 10)); dna != "" {
			out = append(out, dna)
		}
	}
	return out
}

func isEmptyGutterLine(line string, gutterBlank string) bool {
	if line == "" {
		return true
	}
	return strings.HasPrefix(line, gutterBlank)
}

func overlayLeftGutterLine(line string, gutterW int, widget string) string {
	avail := gutterW - 1 // leave 1 blank space before the turn rail
	w := lipgloss.Width(widget)
	padLeft := (avail - w) / 2
	if padLeft < 0 {
		padLeft = 0
	}
	padRight := avail - padLeft - w
	if padRight < 0 {
		padRight = 0
	}
	cell := strings.Repeat(" ", padLeft) + widget + strings.Repeat(" ", padRight) + " "
	if line == "" {
		return cell
	}
	return cell + line[gutterW:]
}

// overlayLeftGutterPixelBuddy draws the left-gutter pixel buddy into the bottom-most
// clean empty gutter span of the visible timeline without overwriting marginalia.
func (m *Model) overlayLeftGutterPixelBuddy(mainLines []string, snap manager.TaskSnapshot, topY, limitY int) {
	if m.pixelArtOff {
		return
	}
	gutterW := timelineLeftGutter(m.width)
	if gutterW < 12 || limitY < topY+4 || limitY >= len(mainLines) {
		return
	}
	gutterBlank := strings.Repeat(" ", gutterW)

	// Find the bottom-most contiguous run of empty gutter rows of height >= 4.
	bestStart, bestEnd := -1, -1
	y := limitY
	for y >= topY {
		if !isEmptyGutterLine(mainLines[y], gutterBlank) {
			y--
			continue
		}
		runEnd := y
		for y >= topY && isEmptyGutterLine(mainLines[y], gutterBlank) {
			y--
		}
		runStart := y + 1
		runLen := runEnd - runStart + 1
		if runLen >= 4 {
			bestStart, bestEnd = runStart, runEnd
			break
		}
	}
	if bestStart < 0 {
		return
	}

	availRows := bestEnd - bestStart + 1
	// Leave 1 breathing row above/below when the empty span has extra space.
	maxWidgetRows := availRows
	if availRows >= 7 {
		maxWidgetRows = 6
	} else if availRows >= 6 {
		maxWidgetRows = 5
	}
	widget := m.renderLeftGutterPixelWidget(snap, gutterW, maxWidgetRows)
	if len(widget) == 0 || len(widget) > availRows {
		return
	}

	anchorBottom := bestEnd
	if availRows-len(widget) >= 2 {
		anchorBottom = bestEnd - 1 // 1 calm blank row right above the duration tag (e.g. 56s)
	}
	startY := anchorBottom - len(widget) + 1
	for i, wl := range widget {
		rowY := startY + i
		mainLines[rowY] = overlayLeftGutterLine(mainLines[rowY], gutterW, wl)
	}
}

// --- Right-Side Multi-Agent Pixel Lounge ("Agent Terrarium") ---

type loungeAgent struct {
	harness core.Harness
	state   core.TaskState
	unread  bool
	active  bool
	working bool
}

func (m *Model) collectLoungeAgents(activeSnap manager.TaskSnapshot, maxAgents int) []loungeAgent {
	ordered := m.orderedSidebarSnapshots()
	agents := make([]loungeAgent, 0, min(maxAgents, max(1, len(ordered))))

	// Put active session first so it's always visible, then others in sidebar order.
	addSnap := func(s manager.TaskSnapshot, isActive bool) {
		if len(agents) >= maxAgents {
			return
		}
		working := s.Task.State == core.StateRunning || countRunningSubagents(s.Subagents) > 0 || len(s.BgTasks) > 0
		unread := false
		if !working && s.Task.State != core.StateNeedsInput && s.Task.State != core.StateError {
			u, q := m.sessionUnreadOrQuestion(s)
			unread = u || q
		}
		agents = append(agents, loungeAgent{
			harness: s.Task.ActiveHarness,
			state:   s.Task.State,
			unread:  unread,
			active:  isActive,
			working: working,
		})
	}

	addSnap(activeSnap, true)
	for _, it := range ordered {
		if it.snap.Task.ID == activeSnap.Task.ID {
			continue
		}
		addSnap(it.snap, false)
	}
	return agents
}

func drawMiniAgent(c *pixelCanvas, ox int, ag loungeAgent, tick, idx, typingLvl, keystrokes int) {
	colTok := byte('A')
	switch ag.harness {
	case core.HarnessAgy:
		colTok = 'a'
	case core.HarnessCodex:
		colTok = 'x'
	case core.HarnessClaude:
		colTok = 'c'
	}
	remap := map[byte]byte{'P': colTok}

	bounce := 0
	if ag.working && ((tick/3)+idx)%2 == 1 {
		bounce = -1
	} else if ag.active && typingLvl >= 2 && keystrokes%2 == 1 {
		bounce = -1
	}
	blink := !ag.working && ag.state != core.StateNeedsInput && ((tick+idx*11)%34 == 0)

	switch ag.harness {
	case core.HarnessCodex:
		eyes := ".PHHP."
		if blink {
			eyes = ".PDDP."
		} else if ag.state == core.StateNeedsInput {
			eyes = ".PWWP."
		} else if ag.state == core.StateError {
			eyes = ".PRRP."
		}
		c.blit(ox, 1+bounce, []string{
			".P..P.",
			"PPPPPP",
			eyes,
			"PPPPPP",
			".P..P.",
		}, remap)
	case core.HarnessClaude:
		claws := "P....P"
		if (ag.working || (ag.active && typingLvl >= 1)) && ((tick/3)+keystrokes+idx)%2 == 1 {
			claws = ".P..P."
		}
		eyes := "PPHHPP"
		if blink {
			eyes = "PPDDPP"
		} else if ag.state == core.StateNeedsInput {
			eyes = "PPWWPP"
		} else if ag.state == core.StateError {
			eyes = "PPRRPP"
		}
		c.blit(ox, 1+bounce, []string{
			claws,
			".PPPP.",
			eyes,
			".PPPP.",
			"P.PP.P",
		}, remap)
	default:
		// Agy mini astro-orb
		eyes := "PPHHPP"
		if blink {
			eyes = "PPDDPP"
		} else if ag.state == core.StateNeedsInput {
			eyes = "PPWWPP"
		} else if ag.state == core.StateError {
			eyes = "PPRRPP"
		}
		c.blit(ox, 1+bounce, []string{
			"..A...",
			".PPPP.",
			eyes,
			".PPPP.",
			".P..P.",
		}, remap)
	}
}

// drawReactiveTypingProp draws a 7×6 half-block pixel prop on the right side of the
// Pixel Lounge that grows & intensifies with typingLvl (0..5) and keystrokes.
func drawReactiveTypingProp(c *pixelCanvas, ox int, prop pixelPropKind, typingLvl int, heat float64, tick, keystrokes int) {
	step := (tick / 3) % 2
	if typingLvl >= 1 {
		step = keystrokes % 2
	}

	switch prop {
	case pixelPropFlame:
		// Pixel campfire: logs at bottom + growing multi-color flame!
		c.blit(ox, 4, []string{
			".M...M.",
			"..MMM..",
		}, nil)
		switch typingLvl {
		case 0:
			if step == 0 {
				c.set(ox+3, 4, 'W')
			} else {
				c.set(ox+3, 4, 'c')
			}
		case 1:
			c.blit(ox, 3, []string{
				"...W...",
				"..cWc..",
			}, nil)
		case 2:
			tip := "...W..."
			if step == 1 {
				tip = "..W...."
			}
			c.blit(ox, 2, []string{
				tip,
				"..cWc..",
				"..cHc..",
			}, nil)
		case 3:
			tip := "...W..."
			if step == 1 {
				tip = "....W.."
			}
			c.blit(ox, 1, []string{
				tip,
				"..cWc..",
				".cWHWc.",
				"..cHc..",
			}, nil)
		case 4:
			sparks := ".W...W."
			if step == 1 {
				sparks = "..W.W.."
			}
			c.blit(ox, 0, []string{
				sparks,
				"..cWc..",
				".cWHWc.",
				".cHHHc.",
				"..cWc..",
			}, nil)
		default: // level 5 overdrive!
			sparks := "H..W..H"
			if step == 1 {
				sparks = ".W.H.W."
			}
			c.blit(ox, 0, []string{
				sparks,
				".cWHWc.",
				".cHHHc.",
				"cWHHHWc",
				".cWHWc.",
			}, nil)
		}

	case pixelPropEQ:
		// 16-bit 4-band pixel equalizer (each band 1px wide with 1px gap inside 7px)
		phase := float64(keystrokes)*0.9 + float64(tick)*0.25
		for b := 0; b < 4; b++ {
			bx := ox + b*2
			wave := 0.45 + 0.55*math.Abs(math.Sin(phase+float64(b)*1.15))
			base := heat
			if base < 0.08 {
				base = 0.14 // subtle ambient idle pulse
			}
			h := int(math.Round(base * wave * 6.0))
			if h < 1 {
				h = 1
			}
			if h > 6 {
				h = 6
			}
			for dy := 0; dy < h; dy++ {
				py := 5 - dy
				var tok byte
				switch {
				case dy >= 5:
					tok = 'H'
				case dy >= 4:
					tok = 'W'
				case dy >= 2:
					tok = 'G'
				default:
					tok = 'A'
				}
				c.set(bx, py, tok)
			}
		}

	default:
		// pixelPropBloom: living pixel bonsai that sprouts & blooms as you type!
		// Pot base at bottom
		c.blit(ox, 5, []string{"..MMM.."}, nil)
		switch typingLvl {
		case 0:
			c.blit(ox, 3, []string{
				"...G...",
				"...G...",
			}, nil)
		case 1:
			c.blit(ox, 2, []string{
				"..G.G..",
				"...G...",
				"...M...",
			}, nil)
		case 2:
			c.blit(ox, 1, []string{
				"..GGG..",
				".G.G.G.",
				"...M...",
				"...M...",
			}, nil)
		case 3:
			canopy := ".GGGGG."
			if step == 1 {
				canopy = ".GAGGG."
			}
			c.blit(ox, 1, []string{
				"..GGG..",
				canopy,
				"..GMG..",
				"...M...",
			}, nil)
		case 4:
			blossom := ".GcGcG."
			if step == 1 {
				blossom = ".GCGCG."
			}
			c.blit(ox, 0, []string{
				"..GGG..",
				blossom,
				".GGGGG.",
				"...M...",
				"...M...",
			}, nil)
		default: // level 5 radiant pixel bloom!
			halo := "W.GGG.W"
			blossom := ".GCHCG."
			if step == 1 {
				halo = ".WGGGW."
				blossom = ".GcHcG."
			}
			c.blit(ox, 0, []string{
				halo,
				blossom,
				"GGGGGGG",
				"..GMG..",
				"...M...",
			}, nil)
		}
	}
}

// renderFloatingPixelLounge builds the framed right-side Multi-Agent Pixel Lounge
// (height = 7 rows, width = boxW).
func (m *Model) renderFloatingPixelLounge(snap manager.TaskSnapshot, boxW int, now time.Time) []string {
	if boxW < 24 {
		return nil
	}
	innerW := boxW - 2
	bStyle := styleDivider
	typingLvl := m.typingIntensityLevel()

	// Time-of-day badge in top border
	hour := now.Local().Hour()
	timeIcon := "☾"
	timeStyle := styleSlashCmd
	switch {
	case hour >= 6 && hour < 17:
		timeIcon = "☀"
		timeStyle = styleWarnBadge
	case hour >= 17 && hour < 20:
		timeIcon = "◐"
		timeStyle = styleWarnBadge
	}

	titleText := "Lounge"
	titleSt := styleMuted
	if typingLvl >= 3 {
		titleText = "Flow"
		titleSt = stylePromptCaret
	}
	if typingLvl >= 5 {
		titleText = "Overdrive"
		titleSt = styleWarnBadge
	}
	topLeft := " " + styleSlashCmd.Render("✦") + " " + titleSt.Render(titleText) + " "
	topRight := " " + timeStyle.Render(timeIcon) + " " + styleDim.Render(now.Local().Format("15:04")) + " "
	topFill := max(0, innerW-1-lipgloss.Width(topLeft)-lipgloss.Width(topRight))
	topBorder := bStyle.Render("╭─") + topLeft + bStyle.Render(strings.Repeat("─", topFill)) + topRight + bStyle.Render("╮")

	// Reserve right 9 columns (1 gap + 7 prop + 1 pad) for the reactive typing prop.
	propW := 7
	propX := innerW - propW - 1
	agentsAreaW := propX - 1
	maxAgents := max(1, min(3, agentsAreaW/7))
	agents := m.collectLoungeAgents(snap, maxAgents)

	// Compute agent x positions spaced comfortably on the left/center.
	agentXs := make([]int, len(agents))
	stride := 7
	if len(agents) > 1 && agentsAreaW >= len(agents)*8 {
		stride = 8
	}
	for i := range agents {
		agentXs[i] = 1 + i*stride
	}

	// Row 1: Sky & per-agent state indicator + typing sparks above reactive prop.
	skyRunes := make([]string, innerW)
	for x := 0; x < innerW; x++ {
		skyRunes[x] = " "
	}
	// Calm ambient stars at night / soft dots by day.
	starChar := "·"
	if hour < 6 || hour >= 20 {
		starChar = "✧"
	}
	starPositions := []int{2, innerW/2 - 1, propX - 2}
	for si, sx := range starPositions {
		if sx >= 0 && sx < innerW {
			if (m.pixelTick/10+si)%3 == 0 {
				skyRunes[sx] = styleDim.Render(starChar)
			}
		}
	}
	// Per-agent live status sign directly over each sprite's head.
	var workingCount, turnCount int
	for i, ag := range agents {
		cx := agentXs[i] + 2
		if cx < 0 || cx >= innerW {
			continue
		}
		switch {
		case ag.state == core.StateNeedsInput:
			turnCount++
			if (m.pixelTick/4)%2 == 0 {
				skyRunes[cx] = styleWarnBadge.Render("!")
			} else {
				skyRunes[cx] = styleWarnBadge.Render("▲")
			}
		case ag.state == core.StateError:
			skyRunes[cx] = styleErrBadge.Render("×")
		case ag.working:
			workingCount++
			skyRunes[cx] = styleRunBadge.Render(spinnerFrames[(m.spinnerIdx+i)%len(spinnerFrames)])
		case ag.unread:
			skyRunes[cx] = styleUnreadBadge.Render("•")
		default:
			if (m.pixelTick/12+i)%2 == 0 {
				skyRunes[cx] = styleDim.Render("z")
			}
		}
	}
	// Rising sparks above the reactive typing prop when typing!
	if typingLvl >= 2 {
		sparkCols := []int{propX + 3, propX + 1, propX + 5}
		nSparks := min(len(sparkCols), typingLvl-1)
		for i := 0; i < nSparks; i++ {
			sx := sparkCols[(i+m.typingKeystrokes)%len(sparkCols)]
			if sx >= 0 && sx < innerW {
				ch := "✧"
				st := stylePromptCaret
				if typingLvl >= 4 {
					ch = "✦"
					st = styleWarnBadge
				}
				skyRunes[sx] = st.Render(ch)
			}
		}
	}
	skyRow := strings.Join(skyRunes, "")

	// Rows 2-4: 6-pixel-tall half-block scene (agents + reactive typing prop).
	canvas := newPixelCanvas(innerW, 6)
	for i, ag := range agents {
		drawMiniAgent(canvas, agentXs[i], ag, m.pixelTick, i, typingLvl, m.typingKeystrokes)
	}
	drawReactiveTypingProp(canvas, propX, m.pixelProp, typingLvl, m.typingHeat, m.pixelTick, m.typingKeystrokes)
	sceneRows := canvas.render(harnessColor(snap.Task.ActiveHarness))

	// Row 5: Pixel ground strip with subtle highlight under active agent & reactive prop.
	var floor strings.Builder
	for x := 0; x < innerW; x++ {
		underActive := len(agents) > 0 && x >= agentXs[0] && x < agentXs[0]+6
		underProp := typingLvl >= 1 && x >= propX && x < propX+propW
		switch {
		case underProp && typingLvl >= 4:
			floor.WriteString(lipgloss.NewStyle().Foreground(colorAmber).Render("▀"))
		case underProp:
			floor.WriteString(lipgloss.NewStyle().Foreground(colorAccent).Render("▀"))
		case underActive:
			floor.WriteString(lipgloss.NewStyle().Foreground(harnessColor(snap.Task.ActiveHarness)).Render("▀"))
		default:
			floor.WriteString(styleDivider.Render("▀"))
		}
	}
	floorRow := floor.String()

	// Bottom border: typing energy bar when typing, otherwise squad summary + click hint.
	var botLeft string
	if typingLvl >= 1 {
		segs := 5
		filled := min(segs, typingLvl)
		barCol := colorAccent
		if typingLvl >= 4 {
			barCol = colorAmber
		}
		bar := lipgloss.NewStyle().Foreground(barCol).Render(strings.Repeat("▰", filled)) +
			styleDim.Render(strings.Repeat("▱", segs-filled))
		botLeft = " " + bar + " " + styleDim.Render(pixelPropLabel(m.pixelProp)) + " "
	} else {
		var parts []string
		if turnCount > 0 {
			parts = append(parts, styleWarnBadge.Render(fmt.Sprintf("▲%d", turnCount)))
		}
		if workingCount > 0 {
			parts = append(parts, styleRunBadge.Render(fmt.Sprintf("✦%d", workingCount)))
		}
		if len(parts) == 0 {
			parts = append(parts, styleDim.Render(pixelPropLabel(m.pixelProp)))
		}
		botLeft = " " + strings.Join(parts, " ") + " "
	}
	botRight := " " + styleDim.Render("click") + " "
	botFill := max(0, innerW-1-lipgloss.Width(botLeft)-lipgloss.Width(botRight))
	var botBorder string
	if lipgloss.Width(botLeft)+lipgloss.Width(botRight)+2 <= innerW {
		botBorder = bStyle.Render("╰─") + botLeft + bStyle.Render(strings.Repeat("─", botFill)) + botRight + bStyle.Render("╯")
	} else {
		botBorder = bStyle.Render("╰" + strings.Repeat("─", innerW) + "╯")
	}

	vBar := bStyle.Render("│")
	out := make([]string, 0, 7)
	out = append(out, topBorder)
	out = append(out, vBar+padStyledWidth(skyRow, innerW)+vBar)
	for _, sr := range sceneRows {
		out = append(out, vBar+padStyledWidth(sr, innerW)+vBar)
	}
	out = append(out, vBar+padStyledWidth(floorRow, innerW)+vBar)
	out = append(out, botBorder)
	return out
}
