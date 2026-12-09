package tui

import (
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/pixel"
)

// inkColor is a dot's theme grey by depth, with the hero in the harness accent.
func inkColor(ink uint8, hero lipgloss.AdaptiveColor) lipgloss.AdaptiveColor {
	switch ink {
	case pixel.InkFar:
		return colorSubtle
	case pixel.InkMid:
		return colorDim
	case pixel.InkNear:
		return colorMuted
	case pixel.InkLight:
		return colorBright
	default:
		return hero
	}
}

// colorPalette colours a scene by material. On light themes every swatch is darkened so it
// keeps contrast against a pale background.
func colorPalette(hero lipgloss.AdaptiveColor) func(uint8, pixel.Mat) lipgloss.TerminalColor {
	cache := map[pixel.Mat]lipgloss.TerminalColor{}
	return func(ink uint8, mat pixel.Mat) lipgloss.TerminalColor {
		if c, ok := cache[mat]; ok {
			return c
		}
		dark, ok := pixel.MatHex(mat)
		if !ok {
			return inkColor(ink, hero)
		}
		c := lipgloss.AdaptiveColor{Light: pixel.ShadeHex(dark, 0.62), Dark: dark}
		cache[mat] = c
		return c
	}
}

// monoPalette colours a scene in greys by depth, with the hero in its accent colour.
func monoPalette(hero lipgloss.AdaptiveColor) func(uint8, pixel.Mat) lipgloss.TerminalColor {
	return func(ink uint8, _ pixel.Mat) lipgloss.TerminalColor { return inkColor(ink, hero) }
}
