package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func useTrueColor(t *testing.T) {
	t.Helper()
	profile, dark := lipgloss.ColorProfile(), lipgloss.HasDarkBackground()
	lipgloss.SetColorProfile(termenv.TrueColor)
	lipgloss.SetHasDarkBackground(true)
	rebuildStyles()
	t.Cleanup(func() {
		lipgloss.SetColorProfile(profile)
		lipgloss.SetHasDarkBackground(dark)
		rebuildStyles()
	})
}

// The spinner is two dense braille cells in distinct vivid foreground colors, and every
// tick of the cycle looks different.
func TestPixelSpinnerIsTwoColouredBrailleCells(t *testing.T) {
	useTrueColor(t)
	seen := make(map[string]bool)
	for _, spin := range spinnerFrames {
		got := renderSpinner(spin, "task-1")
		if w := lipgloss.Width(got); w != pixelSpinWidth {
			t.Fatalf("frame %q is %d columns wide, want %d", got, w, pixelSpinWidth)
		}
		plain := stripANSI(got)
		if len([]rune(plain)) != 2 || strings.Count(got, "38;2;") != 2 {
			t.Fatalf("each cell needs a vivid foreground of its own: %q", got)
		}
		seen[got] = true
	}
	if len(seen) != len(spinnerFrames) {
		t.Fatalf("%d distinct frames in %d ticks", len(seen), len(spinnerFrames))
	}
}

// Left and right cells always carry different theme colors and sweep across all four vivid colors.
func TestPixelSpinnerDualColorWave(t *testing.T) {
	seenLeft := make(map[lipgloss.AdaptiveColor]bool)
	for tick := range len(spinnerFrames) {
		left, right := spinWheelColors(tick, pixelSpinPhase{})
		if left == right {
			t.Errorf("tick %d: left and right colors should differ: %v", tick, left)
		}
		seenLeft[left] = true
	}
	for _, vivid := range []lipgloss.AdaptiveColor{colorAccent, colorCmd, colorGreen, colorAmber} {
		if !seenLeft[vivid] {
			t.Errorf("the wave never hits the theme's %v", vivid)
		}
	}
}

func TestPixelSpinnerPhasesDifferAcrossItems(t *testing.T) {
	phases, positions := make(map[pixelSpinPhase]int), make(map[int]int)
	for i := range 64 {
		key := fmt.Sprintf("cr_%012x", i)
		phase := spinPhase(key)
		if phase != spinPhase(key) {
			t.Fatal("an item's phase must not change")
		}
		phases[phase]++
		positions[phase.position]++
	}
	if len(phases) < 16 || len(positions) < 4 {
		t.Fatalf("64 similar IDs give %d phases over %d positions", len(phases), len(positions))
	}
}

// Without colours the wave still moves across shapes; other text is drawn as given.
func TestSpinnerWithoutColoursAndWithPlainText(t *testing.T) {
	seen := make(map[string]bool)
	for _, spin := range spinnerFrames {
		got := renderSpinner(spin, "")
		if lipgloss.Width(got) != pixelSpinWidth {
			t.Fatalf("%q is not %d wide", got, pixelSpinWidth)
		}
		seen[got] = true
	}
	if len(seen) != len(spinnerFrames) {
		t.Fatalf("want %d distinct shapes, got %v", len(spinnerFrames), seen)
	}
	for _, plain := range []string{"⟳", "*", ""} {
		if got := stripANSI(renderSpinner(plain, "x")); got != plain {
			t.Errorf("%q drawn as %q", plain, got)
		}
	}
}
