package tui

import (
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// The working spinner is drawn in one of several styles, chosen with /spinner: the built-in
// ones below, and packs people drop in ~/.dxh/spinners (spinner_packs.go). Every frame of every
// style is exactly two columns wide, so changing the style never moves the text around it.

// pixelSpinWidth is how many columns the spinner takes.
const pixelSpinWidth = 2

// spinCell is a glyph and its colours; a nil colour leaves the terminal's own.
type spinCell struct {
	glyph  string
	fg, bg lipgloss.TerminalColor
	bold   bool
}

// spinFrame is one frame: cells that add up to two columns, and what to draw instead when the
// terminal has no colours (empty: the glyphs themselves).
type spinFrame struct {
	cells []spinCell
	plain string
}

// spinnerStyle is one entry of the gallery.
type spinnerStyle struct {
	ID     string
	Desc   string
	Custom bool
	frame  func(tick int, phase pixelSpinPhase) spinFrame
	states stateIcons
}

const defaultSpinnerID = "braille"

var (
	builtinSpinners = []spinnerStyle{
		{ID: defaultSpinnerID, Desc: "Dense two-colour braille wave (default)", frame: brailleWaveFrame, states: brailleStates},
		{ID: "pixel", Desc: "Chunky 2×2 RGB pixels chasing clockwise", frame: pixelChaseFrame, states: pixelStates},
		{ID: "pulse", Desc: "Quadrant blocks breathing in and out", frame: glyphPairs("▗▖", "▟▙", "▛▜", "▝▘", "▚▞", "▛▜", "▟▙", "▗▖"),
			states: stateIcons{spinUnread: "▛▜", spinIdle: "▘▝", spinBlocked: "▟▙", spinError: "▚▞", spinDone: "▗▞", spinPaused: "▖▗"}},
		{ID: "equalizer", Desc: "Two-colour spectrum bars", frame: glyphPairs("▁▅", "▃▇", "▆█", "█▄", "▅▂", "▂▆", "▄█", "▇▃"),
			states: stateIcons{spinUnread: "▆█", spinIdle: "▁▁", spinBlocked: "▇▇", spinError: "▅▂", spinDone: "▄█", spinPaused: "▂▂"}},
		{ID: "orbit", Desc: "A comet circling a braille ring", frame: orbitFrame, states: brailleStates},
		{ID: "dna", Desc: "Cyan and violet strands of a turning helix", frame: dnaFrame, states: brailleStates},
		{ID: "spark", Desc: "Starlight shimmer", frame: glyphPairs("✦·", "✧✦", "⋆✧", "·✦", "✦⋆", "✧·", "⋆✦", "·✧"),
			states: stateIcons{spinUnread: "✦✧", spinIdle: "··", spinBlocked: "✦✦", spinError: "×·", spinDone: "✓·", spinPaused: "✧·"}},
		{ID: "classic", Desc: "One quiet braille dot", frame: classicFrame,
			states: stateIcons{spinUnread: "● ", spinIdle: "○ ", spinBlocked: "▲ ", spinError: "✗ ", spinDone: "✓ ", spinPaused: "◐ "}},
	}
	customSpinners []spinnerStyle
	activeSpinner  = builtinSpinners[0]
	spinnerRev     int // counts reloads: a pack's frames can change under the same name
	spinnerLap     int // how often spinnerFrames has wrapped, for styles of another length
)

// spinnerGallery lists every style, the built-in ones first.
func spinnerGallery() []spinnerStyle {
	return slices.Concat(builtinSpinners, customSpinners)
}

// spinnerByID finds a style by its exact name.
func spinnerByID(id string) (spinnerStyle, bool) {
	for _, s := range spinnerGallery() {
		if s.ID == id {
			return s, true
		}
	}
	return spinnerStyle{}, false
}

// findSpinner resolves what someone typed: a name, else the start of one, else part of one.
func findSpinner(query string) (spinnerStyle, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return spinnerStyle{}, false
	}
	if q == "default" {
		return builtinSpinners[0], true
	}
	if s, ok := spinnerByID(q); ok {
		return s, true
	}
	for _, match := range []func(s, sub string) bool{strings.HasPrefix, strings.Contains} {
		for _, s := range spinnerGallery() {
			if match(s.ID, q) {
				return s, true
			}
		}
	}
	return spinnerStyle{}, false
}

// spinnerCacheKey changes whenever the same tick would be drawn differently.
func spinnerCacheKey() string {
	return fmt.Sprintf("%s#%d#%d", activeSpinner.ID, spinnerRev, spinnerLap)
}

// stepSpinner moves the spinner on by one tick.
func (m *Model) stepSpinner() {
	m.spinnerIdx++
	if m.spinnerIdx >= len(spinnerFrames) {
		m.spinnerIdx = 0
		spinnerLap++
	}
}

// spinTick is the current tick as the text renderSpinner takes.
func (m *Model) spinTick() string {
	return spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
}

// pixelSpinPhase is where in the animation an item starts, so that items working at the same
// time don't march in lockstep.
type pixelSpinPhase struct{ position, color int }

func spinPhase(key string) pixelSpinPhase {
	if key == "" {
		return pixelSpinPhase{}
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	n := int(h.Sum32() >> 7) // FNV's low bits barely mix the last characters of similar IDs
	return pixelSpinPhase{position: n % len(brailleWaveCells), color: n / len(brailleWaveCells) % len(spinnerFrames)}
}

// renderSpinner draws the chosen style for the tick spin (one of spinnerFrames) stands for, at
// the phase of the item key names. Any other text is drawn as it is. The result is already
// styled: join it to other text rather than rendering it inside another style.
func renderSpinner(spin, key string) string {
	return renderSpinnerOn(spin, key, nil)
}

// renderSpinnerOn is renderSpinner on a background, such as a selected row's (nil: none).
func renderSpinnerOn(spin, key string, bg lipgloss.TerminalColor) string {
	tick := slices.Index(spinnerFrames, spin)
	if tick < 0 {
		st := styleRunBadge
		if bg != nil {
			st = st.Background(bg)
		}
		return st.Render(spin)
	}
	return activeSpinner.render(tick+spinnerLap*len(spinnerFrames), key, bg)
}

// spinnerShape is the frame without its colours, for text drawn in a single colour.
func spinnerShape(spin, key string) string {
	tick := slices.Index(spinnerFrames, spin)
	if tick < 0 {
		return spin
	}
	return activeSpinner.frame(tick+spinnerLap*len(spinnerFrames), spinPhase(key)).shape()
}

func (f spinFrame) shape() string {
	if f.plain != "" {
		return f.plain
	}
	var b strings.Builder
	for _, c := range f.cells {
		b.WriteString(c.glyph)
	}
	return b.String()
}

// spinnerSelectBg is renderSpinnerOn's background for a row that may be selected.
func spinnerSelectBg(selected bool) lipgloss.TerminalColor {
	if selected {
		return colorSelectBg
	}
	return nil
}

func (s spinnerStyle) render(tick int, key string, bg lipgloss.TerminalColor) string {
	f := s.frame(tick, spinPhase(key))
	if lipgloss.ColorProfile() == termenv.Ascii {
		return f.shape()
	}
	var b strings.Builder
	for _, c := range f.cells {
		st := lipgloss.NewStyle().Bold(c.bold)
		if c.fg != nil {
			st = st.Foreground(c.fg)
		}
		if c.bg != nil {
			st = st.Background(c.bg)
		} else if bg != nil {
			st = st.Background(bg)
		}
		b.WriteString(st.Render(c.glyph))
	}
	return b.String()
}

// --- Colours ---

// vividWheelColor fades through the theme's vivid colours: even steps are a colour itself, odd
// ones halfway to the next, so the eight-tick cycle closes.
func vividWheelColor(step int) lipgloss.AdaptiveColor {
	vivid := [4]lipgloss.AdaptiveColor{colorAccent, colorCmd, colorGreen, colorAmber}
	s := ((step % (2 * len(vivid))) + 2*len(vivid)) % (2 * len(vivid))
	base := vivid[s/2]
	if s%2 == 1 {
		return mixColor(base, vivid[(s/2+1)%len(vivid)], 0.5)
	}
	return base
}

// spinWheelColors returns the left and right cells' colours for a frame.
func spinWheelColors(tick int, phase pixelSpinPhase) (left, right lipgloss.AdaptiveColor) {
	step := tick + phase.color
	return vividWheelColor(step), vividWheelColor(step + 2)
}

func mixColor(a, b lipgloss.AdaptiveColor, t float64) lipgloss.AdaptiveColor {
	return lipgloss.AdaptiveColor{Light: mixHex(a.Light, b.Light, t), Dark: mixHex(a.Dark, b.Dark, t)}
}

// mixHex goes from colour a to b ("#RRGGBB") as t goes from 0 to 1.
func mixHex(a, b string, t float64) string {
	from, errA := strconv.ParseUint(strings.TrimPrefix(a, "#"), 16, 32)
	to, errB := strconv.ParseUint(strings.TrimPrefix(b, "#"), 16, 32)
	if errA != nil || errB != nil {
		return a
	}
	var out uint64
	for shift := 16; shift >= 0; shift -= 8 {
		x, y := float64(from>>shift&0xFF), float64(to>>shift&0xFF)
		out = out<<8 | uint64(x+(y-x)*t+0.5)
	}
	return fmt.Sprintf("#%06X", out)
}

// --- Built-in styles ---

// wheelFrame is a pair of glyphs in the theme's two-colour wheel.
func wheelFrame(left, right string, tick int, phase pixelSpinPhase) spinFrame {
	l, r := spinWheelColors(tick, phase)
	return spinFrame{cells: []spinCell{{glyph: left, fg: l, bold: true}, {glyph: right, fg: r, bold: true}}}
}

// glyphPairs animates two-character frames.
func glyphPairs(pairs ...string) func(int, pixelSpinPhase) spinFrame {
	return func(tick int, phase pixelSpinPhase) spinFrame {
		pair := []rune(pairs[(tick+phase.position)%len(pairs)])
		return wheelFrame(string(pair[0]), string(pair[1]), tick, phase)
	}
}

// brailleWaveCells is an 8-frame dense braille loop (7 of 8 dots lit per cell).
var brailleWaveCells = [8]string{"⣾", "⣽", "⣻", "⢿", "⡿", "⣟", "⣯", "⣷"}

func brailleWaveFrame(tick int, phase pixelSpinPhase) spinFrame {
	i := tick + phase.position
	return wheelFrame(brailleWaveCells[i%8], brailleWaveCells[(i+1)%8], tick, phase)
}

// halfBlockFrame draws four pixels, clockwise from the top left, in two "▀" cells: a cell's
// foreground is its top pixel, its background the bottom one.
func halfBlockFrame(px [4]lipgloss.TerminalColor, plain string) spinFrame {
	return spinFrame{plain: plain, cells: []spinCell{
		{glyph: "▀", fg: px[0], bg: px[3]},
		{glyph: "▀", fg: px[1], bg: px[2]},
	}}
}

// pixelChasePlain is the chase without colours, when only the shape can move.
var pixelChasePlain = [8]string{"▀ ", "▀▀", " ▀", " █", " ▄", "▄▄", "▄ ", "█ "}

// pixelChaseFrame runs a bright head clockwise round four pixels, dragging a glowing trail and
// a dim ember behind it.
func pixelChaseFrame(tick int, phase pixelSpinPhase) spinFrame {
	head, off, at := vividWheelColor(tick+phase.color), colorPillBg, tick+phase.position
	var px [4]lipgloss.TerminalColor
	px[at%4] = head
	px[(at+3)%4] = mixColor(head, off, 0.42) // the trail
	px[(at+2)%4] = mixColor(head, off, 0.76) // the ember
	px[(at+1)%4] = off
	return halfBlockFrame(px, pixelChasePlain[at%8])
}

// brailleDots sets dots of a 4×4 grid (x, then y) that spans two braille cells.
func brailleDots(dots ...[2]int) (left, right string) {
	bits := [2][4]rune{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}
	cells := [2]rune{0x2800, 0x2800}
	for _, d := range dots {
		cells[d[0]/2] |= bits[d[0]%2][d[1]]
	}
	return string(cells[0]), string(cells[1])
}

// orbitRing is the edge of the 4×4 grid, clockwise from the top left.
var orbitRing = [12][2]int{{0, 0}, {1, 0}, {2, 0}, {3, 0}, {3, 1}, {3, 2}, {3, 3}, {2, 3}, {1, 3}, {0, 3}, {0, 2}, {0, 1}}

func orbitFrame(tick int, phase pixelSpinPhase) spinFrame {
	const tail = 6
	dots := make([][2]int, tail)
	for i := range dots {
		dots[i] = orbitRing[(tick+phase.position+i)%len(orbitRing)]
	}
	left, right := brailleDots(dots...)
	return wheelFrame(left, right, tick, phase)
}

// dnaFrame turns a helix: two waves running along the cells, a little less than half a turn
// apart like DNA's own grooves, so that no two of the eight frames look the same.
func dnaFrame(tick int, phase pixelSpinPhase) spinFrame {
	turn := float64((tick+phase.position)%8) / 8
	var dots [][2]int
	for x := range 4 {
		for _, apart := range []float64{0, 0.4} {
			y := 1.5 + 1.5*math.Sin(2*math.Pi*(float64(x)/6+turn+apart))
			dots = append(dots, [2]int{x, min(3, max(0, int(math.Round(y))))})
		}
	}
	left, right := brailleDots(dots...)
	// The strands change sides as the helix turns, and so do their colours.
	cross := (1 - math.Cos(2*math.Pi*turn)) / 2
	return spinFrame{cells: []spinCell{
		{glyph: left, fg: mixColor(colorAgy, colorCmd, cross), bold: true},
		{glyph: right, fg: mixColor(colorCmd, colorAgy, cross), bold: true},
	}}
}

func classicFrame(tick int, phase pixelSpinPhase) spinFrame {
	i := (tick + phase.position) % len(spinnerFrames)
	fg := [4]lipgloss.AdaptiveColor{colorAccent, colorAgy, colorCmd, colorGreen}[i/2%4]
	return spinFrame{cells: []spinCell{{glyph: spinnerFrames[i], fg: fg}, {glyph: " "}}}
}
