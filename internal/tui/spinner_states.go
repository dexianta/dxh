package tui

import (
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Every spinner style brings icons for the states that don't move, in the same visual language
// and as wide as the spinner itself, so a list reads as one set of icons and its titles stay in
// line whatever each row is doing.

type spinState int

const (
	spinUnread  spinState = iota // something new to read
	spinIdle                     // nothing going on
	spinBlocked                  // waits for the user
	spinError
	spinDone
	spinPaused
	spinStateCount
)

// stateIcons are a style's icons, by spinState. An empty one is drawn as a square of half-block
// pixels in the state's colour.
type stateIcons [spinStateCount]string

var (
	brailleStates = stateIcons{spinUnread: "⣿⣿", spinIdle: "⣏⣹", spinBlocked: "⣠⣄", spinError: "⡱⢎", spinDone: "⢄⠔", spinPaused: "⡇⢸"}
	pixelStates   = stateIcons{}

	// Without colours the pixel squares need shapes of their own.
	pixelStatesPlain = stateIcons{spinUnread: "██", spinIdle: "░░", spinBlocked: "▟▙", spinError: "▚▞", spinDone: "▗▞", spinPaused: "▀▀"}
)

// style is the colour a state has unless the caller knows better.
func (st spinState) style() lipgloss.Style {
	switch st {
	case spinUnread:
		return styleUnreadBadge
	case spinBlocked:
		return styleWarnBadge
	case spinError:
		return styleErrBadge
	case spinDone:
		return styleToolOK
	case spinPaused:
		return styleMuted
	}
	return styleIdleBadge
}

// stateIcon draws the chosen style's icon for a state on a background (nil: none).
func stateIcon(st spinState, bg lipgloss.TerminalColor) string {
	style := st.style()
	if st == spinIdle && bg != nil {
		style = styleMuted // dim is too faint on a selected row
	}
	return stateIconIn(st, style, bg)
}

// stateIconIn is stateIcon in the colour of style.
func stateIconIn(st spinState, style lipgloss.Style, bg lipgloss.TerminalColor) string {
	if bg != nil {
		style = style.Background(bg)
	}
	if activeSpinner.states[st] != "" || lipgloss.ColorProfile() == termenv.Ascii {
		return style.Render(stateShape(st))
	}
	top, bottom := style.GetForeground(), style.GetForeground()
	switch st {
	case spinIdle:
		dark := mixColor(colorDim, colorPillBg, 0.5)
		top, bottom = dark, dark
	case spinPaused:
		bottom = colorPillBg
	}
	return lipgloss.NewStyle().Foreground(top).Background(bottom).Render("▀▀")
}

// stateShape is the icon as plain text, for text drawn in a single colour.
func stateShape(st spinState) string {
	if icon := activeSpinner.states[st]; icon != "" {
		return icon
	}
	return pixelStatesPlain[st]
}
