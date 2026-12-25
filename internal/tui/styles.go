package tui

import (
	"io"
	"os"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
)

var (
	colorMuted    = lipgloss.AdaptiveColor{Light: "#6B7280", Dark: "#8B949E"}
	colorDim      = lipgloss.AdaptiveColor{Light: "#9CA3AF", Dark: "#586069"}
	colorSubtle   = lipgloss.AdaptiveColor{Light: "#D1D5DB", Dark: "#30363D"}
	colorText     = lipgloss.AdaptiveColor{Light: "#111827", Dark: "#E6EDF3"}
	colorBright   = lipgloss.AdaptiveColor{Light: "#030712", Dark: "#FFFFFF"}
	colorAccent   = lipgloss.AdaptiveColor{Light: "#2563EB", Dark: "#79C0FF"}
	colorAmber    = lipgloss.AdaptiveColor{Light: "#B45309", Dark: "#F0B429"}
	colorGreen    = lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#56D364"}
	colorRed      = lipgloss.AdaptiveColor{Light: "#B91C1C", Dark: "#F85149"}
	colorAgy      = lipgloss.AdaptiveColor{Light: "#0E7490", Dark: "#56D4DD"}
	colorCodex    = lipgloss.AdaptiveColor{Light: "#15803D", Dark: "#7EE787"}
	colorClaude   = lipgloss.AdaptiveColor{Light: "#C2410C", Dark: "#F4976C"}
	colorPillBg   = lipgloss.AdaptiveColor{Light: "#E5E7EB", Dark: "#21262D"}
	colorSelectBg = lipgloss.AdaptiveColor{Light: "#DBEAFE", Dark: "#212A36"}
	colorUserBg   = lipgloss.AdaptiveColor{Light: "#E5E7EB", Dark: "#343840"}
	colorCmd      = lipgloss.AdaptiveColor{Light: "#7C3AED", Dark: "#D2A8FF"}

	styleBrand             = lipgloss.NewStyle().Bold(true).Foreground(colorCmd)
	styleHeaderTitle       = lipgloss.NewStyle().Bold(true).Foreground(colorBright)
	styleFooterName        = lipgloss.NewStyle().Bold(true).Foreground(colorCmd)
	styleFooterFolder      = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleMuted             = lipgloss.NewStyle().Foreground(colorMuted)
	styleDim               = lipgloss.NewStyle().Foreground(colorDim)
	styleDivider           = lipgloss.NewStyle().Foreground(colorSubtle)
	styleText              = lipgloss.NewStyle().Foreground(colorText)
	styleBold              = lipgloss.NewStyle().Bold(true).Foreground(colorBright)
	styleItalic            = lipgloss.NewStyle().Italic(true).Foreground(colorText)
	styleBoldItalic        = lipgloss.NewStyle().Bold(true).Italic(true).Foreground(colorBright)
	styleStrike            = lipgloss.NewStyle().Strikethrough(true).Foreground(colorMuted)
	styleLink              = lipgloss.NewStyle().Foreground(colorAccent).Underline(true)
	styleLinkBold          = lipgloss.NewStyle().Bold(true).Foreground(colorAccent).Underline(true)
	styleLinkHover         = lipgloss.NewStyle().Bold(true).Foreground(colorBright).Background(colorSelectBg).Underline(true)
	styleUserBar           = lipgloss.NewStyle().Foreground(colorAccent)
	styleUserLabel         = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleUserPromptBg      = lipgloss.NewStyle().Foreground(colorBright).Background(colorUserBg)
	styleUserPromptMutedBg = lipgloss.NewStyle().Foreground(colorText).Background(colorUserBg)
	styleAgentMsgLabel     = lipgloss.NewStyle().Bold(true).Foreground(colorCmd) // ✉ sender of a cross-session message
	styleAgentMsgBar       = lipgloss.NewStyle().Foreground(colorCmd)
	styleQuoteBar          = lipgloss.NewStyle().Foreground(colorDim)
	styleThinking          = lipgloss.NewStyle().Italic(true).Foreground(colorDim)
	styleSystem            = lipgloss.NewStyle().Italic(true).Foreground(colorMuted)
	styleError             = lipgloss.NewStyle().Foreground(colorRed)
	styleToolOK            = lipgloss.NewStyle().Foreground(colorGreen)
	styleToolRun           = lipgloss.NewStyle().Foreground(colorAccent)
	styleToolErr           = lipgloss.NewStyle().Foreground(colorRed)
	styleHeading           = lipgloss.NewStyle().Bold(true).Foreground(colorBright)
	styleHeadingSub        = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleCodeBar           = lipgloss.NewStyle().Foreground(colorSubtle)
	styleCodeLang          = lipgloss.NewStyle().Foreground(colorDim)
	styleCodeText          = lipgloss.NewStyle().Foreground(colorText)
	styleInlineCode        = lipgloss.NewStyle().Foreground(colorAccent)
	styleInlineCodeBold    = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleStreamCur         = lipgloss.NewStyle().Foreground(colorAccent)

	styleWarnBadge = lipgloss.NewStyle().Bold(true).Foreground(colorAmber)
	styleRunBadge  = lipgloss.NewStyle().Foreground(colorAccent)
	styleIdleBadge = lipgloss.NewStyle().Foreground(colorDim)
	styleErrBadge  = lipgloss.NewStyle().Bold(true).Foreground(colorRed)

	// A finished turn's duration in the gutter: the theme's amber, yellow on dark backgrounds.
	styleTurnDuration = lipgloss.NewStyle().Foreground(colorAmber)

	// Inbox attention badges: each state gets its own glyph AND colour (see inbox.go).
	styleAskBadge    = lipgloss.NewStyle().Bold(true).Foreground(colorCmd)
	styleUnreadBadge = lipgloss.NewStyle().Bold(true).Foreground(colorGreen) // finished, new result: not working-blue
	stylePinBadge    = lipgloss.NewStyle().Foreground(colorAmber)

	stylePromptCaret  = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleSlashCmd     = lipgloss.NewStyle().Foreground(colorCmd)
	styleSlashCmdBold = lipgloss.NewStyle().Bold(true).Foreground(colorCmd)
	styleCursorBlock  = lipgloss.NewStyle().Reverse(true)
	styleDrawerTitle  = lipgloss.NewStyle().Bold(true).Foreground(colorBright)
	styleSectionHead  = lipgloss.NewStyle().Bold(true).Foreground(colorMuted)
	styleSelectBar    = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleSelectName   = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	stylePillActive   = lipgloss.NewStyle().Background(colorPillBg).Bold(true).Padding(0, 1)
	stylePillIdle     = lipgloss.NewStyle().Foreground(colorMuted).Padding(0, 1)
	styleKeyHint      = lipgloss.NewStyle().Bold(true).Foreground(colorText)

	styleInputBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorAmber).
			Padding(0, 1)
)

// rebuildStyles refreshes all derived lipgloss styles after a theme palette switch.
func rebuildStyles() {
	styleBrand = lipgloss.NewStyle().Bold(true).Foreground(colorCmd)
	styleHeaderTitle = lipgloss.NewStyle().Bold(true).Foreground(colorBright)
	styleFooterName = lipgloss.NewStyle().Bold(true).Foreground(colorCmd)
	styleFooterFolder = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleMuted = lipgloss.NewStyle().Foreground(colorMuted)
	styleDim = lipgloss.NewStyle().Foreground(colorDim)
	styleDivider = lipgloss.NewStyle().Foreground(colorSubtle)
	styleText = lipgloss.NewStyle().Foreground(colorText)
	styleBold = lipgloss.NewStyle().Bold(true).Foreground(colorBright)
	styleItalic = lipgloss.NewStyle().Italic(true).Foreground(colorText)
	styleBoldItalic = lipgloss.NewStyle().Bold(true).Italic(true).Foreground(colorBright)
	styleStrike = lipgloss.NewStyle().Strikethrough(true).Foreground(colorMuted)
	styleLink = lipgloss.NewStyle().Foreground(colorAccent).Underline(true)
	styleLinkBold = lipgloss.NewStyle().Bold(true).Foreground(colorAccent).Underline(true)
	styleLinkHover = lipgloss.NewStyle().Bold(true).Foreground(colorBright).Background(colorSelectBg).Underline(true)
	styleUserBar = lipgloss.NewStyle().Foreground(colorAccent)
	styleUserLabel = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleUserPromptBg = lipgloss.NewStyle().Foreground(colorBright).Background(colorUserBg)
	styleUserPromptMutedBg = lipgloss.NewStyle().Foreground(colorText).Background(colorUserBg)
	styleAgentMsgLabel = lipgloss.NewStyle().Bold(true).Foreground(colorCmd) // ✉ sender of a cross-session message
	styleAgentMsgBar = lipgloss.NewStyle().Foreground(colorCmd)
	styleQuoteBar = lipgloss.NewStyle().Foreground(colorDim)
	styleThinking = lipgloss.NewStyle().Italic(true).Foreground(colorDim)
	styleSystem = lipgloss.NewStyle().Italic(true).Foreground(colorMuted)
	styleError = lipgloss.NewStyle().Foreground(colorRed)
	styleToolOK = lipgloss.NewStyle().Foreground(colorGreen)
	styleToolRun = lipgloss.NewStyle().Foreground(colorAccent)
	styleToolErr = lipgloss.NewStyle().Foreground(colorRed)
	styleHeading = lipgloss.NewStyle().Bold(true).Foreground(colorBright)
	styleHeadingSub = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleCodeBar = lipgloss.NewStyle().Foreground(colorSubtle)
	styleCodeLang = lipgloss.NewStyle().Foreground(colorDim)
	styleCodeText = lipgloss.NewStyle().Foreground(colorText)
	styleInlineCode = lipgloss.NewStyle().Foreground(colorAccent)
	styleInlineCodeBold = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleStreamCur = lipgloss.NewStyle().Foreground(colorAccent)

	styleWarnBadge = lipgloss.NewStyle().Bold(true).Foreground(colorAmber)
	styleRunBadge = lipgloss.NewStyle().Foreground(colorAccent)
	styleTurnDuration = lipgloss.NewStyle().Foreground(colorAmber)
	styleIdleBadge = lipgloss.NewStyle().Foreground(colorDim)
	styleErrBadge = lipgloss.NewStyle().Bold(true).Foreground(colorRed)
	styleAskBadge = lipgloss.NewStyle().Bold(true).Foreground(colorCmd)
	styleUnreadBadge = lipgloss.NewStyle().Bold(true).Foreground(colorGreen) // finished, new result: not working-blue
	stylePinBadge = lipgloss.NewStyle().Foreground(colorAmber)

	stylePromptCaret = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleSlashCmd = lipgloss.NewStyle().Foreground(colorCmd)
	styleSlashCmdBold = lipgloss.NewStyle().Bold(true).Foreground(colorCmd)
	styleCursorBlock = lipgloss.NewStyle().Reverse(true)
	styleDrawerTitle = lipgloss.NewStyle().Bold(true).Foreground(colorBright)
	styleSectionHead = lipgloss.NewStyle().Bold(true).Foreground(colorMuted)
	styleSelectBar = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleSelectName = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	stylePillActive = lipgloss.NewStyle().Background(colorPillBg).Bold(true).Padding(0, 1)
	stylePillIdle = lipgloss.NewStyle().Foreground(colorMuted).Padding(0, 1)
	styleKeyHint = lipgloss.NewStyle().Bold(true).Foreground(colorText)

	styleInputBox = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colorAmber).
		Padding(0, 1)
}

func renderBrandTitle() string {
	title := styleBrand.Render("❯ DXH")
	v := strings.TrimSpace(core.Version)
	if v == "" {
		return title
	}
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	return title + " " + styleDim.Render(v)
}

var (
	pointerShapeMu     sync.Mutex
	pointerShapeWriter io.Writer = os.Stdout
)

// formatPointerShapeSeq formats an OSC 22 mouse pointer shape sequence (e.g. "pointer" or ""),
// wrapping it in tmux DCS passthrough when running inside tmux.
func formatPointerShapeSeq(shape string, inTmux bool) string {
	osc := "\x1b]22;" + shape + "\x1b\\"
	if inTmux {
		return "\x1bPtmux;" + strings.ReplaceAll(osc, "\x1b", "\x1b\x1b") + "\x1b\\"
	}
	return osc
}

func writePointerShape(shape string) {
	pointerShapeMu.Lock()
	w := pointerShapeWriter
	pointerShapeMu.Unlock()
	if w == nil {
		return
	}
	if f, ok := w.(*os.File); ok && f == os.Stdout {
		if fi, err := f.Stat(); err != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
			return
		}
	}
	_, _ = io.WriteString(w, formatPointerShapeSeq(shape, os.Getenv("TMUX") != ""))
}

// ResetPointerShape restores the terminal's default mouse pointer shape.
func ResetPointerShape() {
	writePointerShape("")
}

func harnessColor(h core.Harness) lipgloss.AdaptiveColor {
	switch h {
	case core.HarnessAgy:
		return colorAgy
	case core.HarnessCodex:
		return colorCodex
	case core.HarnessClaude:
		return colorClaude
	default:
		return colorText
	}
}

func harnessStyle(h core.Harness) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(harnessColor(h))
}

func harnessPillStyle(h core.Harness) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(harnessColor(h)).Background(colorPillBg).Padding(0, 1)
}

// brailleSpinStyle colors the 2x4 braille dot-matrix frames with a smooth
// 4-color cycle from the active theme palette (accent -> cyan -> violet -> green).
func brailleSpinStyle(spin string) lipgloss.Style {
	for i, f := range spinnerFrames {
		if f == spin {
			switch (i / 2) % 4 {
			case 0:
				return lipgloss.NewStyle().Foreground(colorAccent)
			case 1:
				return lipgloss.NewStyle().Foreground(colorAgy)
			case 2:
				return lipgloss.NewStyle().Foreground(colorCmd)
			default:
				return lipgloss.NewStyle().Foreground(colorGreen)
			}
		}
	}
	return styleRunBadge
}

func stateGlyph(s core.TaskState, spinnerChar string) string {
	return stateGlyphBg(s, spinnerChar, false)
}

func stateGlyphBg(s core.TaskState, spinnerChar string, selected bool) string {
	apply := func(st lipgloss.Style) lipgloss.Style {
		if selected {
			return st.Background(colorSelectBg)
		}
		return st
	}
	switch s {
	case core.StateNeedsInput:
		return apply(styleWarnBadge).Render("▲")
	case core.StateRunning:
		if spinnerChar == "" {
			spinnerChar = spinnerFrames[0]
		}
		return apply(brailleSpinStyle(spinnerChar)).Render(spinnerChar)
	case core.StateError:
		return apply(styleErrBadge).Render("✗")
	default:
		if selected {
			return apply(styleMuted).Render("○")
		}
		return styleIdleBadge.Render("○")
	}
}
