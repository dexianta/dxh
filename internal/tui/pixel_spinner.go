package tui

import (
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// The working spinner is a 2x2 matrix of chunky pixels in two terminal cells. Each cell is a
// "▀" whose foreground is the top pixel and whose background is the bottom one. A bright head
// runs clockwise round the matrix, dragging a glowing trail and a dim ember behind it.

// pixelSpinWidth is how many columns the spinner takes.
const pixelSpinWidth = 2

// Pixels in the order the head visits them.
const (
	pixelTL = iota
	pixelTR
	pixelBR
	pixelBL
)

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
	return pixelSpinPhase{position: n % 4, color: n / 4 % len(spinnerFrames)}
}

// pixelSpinColors returns the pixels of a frame, indexed by pixelTL and so on.
func pixelSpinColors(tick int, phase pixelSpinPhase) [4]lipgloss.AdaptiveColor {
	// The head fades through the theme's vivid colours: even steps are a colour itself, odd
	// ones halfway to the next, so the eight-tick cycle closes.
	vivid := [4]lipgloss.AdaptiveColor{colorAccent, colorCmd, colorGreen, colorAmber}
	step := (tick + phase.color) % (2 * len(vivid))
	head := vivid[step/2]
	if step%2 == 1 {
		head = mixColor(head, vivid[(step/2+1)%len(vivid)], 0.5)
	}
	off, at := colorPillBg, tick+phase.position
	var px [4]lipgloss.AdaptiveColor
	px[at%4] = head
	px[(at+3)%4] = mixColor(head, off, 0.42) // the trail
	px[(at+2)%4] = mixColor(head, off, 0.76) // the ember
	px[(at+1)%4] = off
	return px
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

// renderSpinner draws the pixel spinner for the tick spin (one of spinnerFrames) stands for,
// at the phase of the item key names. Any other text is drawn as it is. The result is already
// styled: join it to other text rather than rendering it inside another style.
func renderSpinner(spin, key string) string {
	tick := slices.Index(spinnerFrames, spin)
	if tick < 0 {
		return styleRunBadge.Render(spin)
	}
	phase := spinPhase(key)
	if lipgloss.ColorProfile() == termenv.Ascii {
		// Without colours only the shape can move: the head alone, as half a cell.
		return [4]string{pixelTL: "▀ ", pixelTR: " ▀", pixelBR: " ▄", pixelBL: "▄ "}[(tick+phase.position)%4]
	}
	px := pixelSpinColors(tick, phase)
	cell := func(top, bottom int) string {
		return lipgloss.NewStyle().Foreground(px[top]).Background(px[bottom]).Render("▀")
	}
	return cell(pixelTL, pixelBL) + cell(pixelTR, pixelBR)
}
