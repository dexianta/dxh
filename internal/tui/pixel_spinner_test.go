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

// The spinner is two half-block cells, each with its own foreground and background, and every
// tick of the cycle looks different.
func TestPixelSpinnerIsTwoColouredHalfBlocks(t *testing.T) {
	useTrueColor(t)
	seen := make(map[string]bool)
	for _, spin := range spinnerFrames {
		got := renderSpinner(spin, "task-1")
		if w := lipgloss.Width(got); w != pixelSpinWidth {
			t.Fatalf("frame %q is %d columns wide, want %d", got, w, pixelSpinWidth)
		}
		if stripANSI(got) != "▀▀" || strings.Count(got, "38;2;") != 2 || strings.Count(got, "48;2;") != 2 {
			t.Fatalf("each cell needs a foreground and a background of its own: %q", got)
		}
		seen[got] = true
	}
	if len(seen) != len(spinnerFrames) {
		t.Fatalf("%d distinct frames in %d ticks", len(seen), len(spinnerFrames))
	}
}

// Clockwise: the head visits TL, TR, BR, BL, with the trail where it was a tick ago, the ember
// where it was two ago, and the pixel ahead of it off.
func TestPixelSpinnerHeadRunsClockwiseWithATrail(t *testing.T) {
	order := []int{pixelTL, pixelTR, pixelBR, pixelBL}
	heads := make(map[lipgloss.AdaptiveColor]bool)
	for tick := range len(spinnerFrames) {
		px := pixelSpinColors(tick, pixelSpinPhase{})
		head := px[order[tick%4]]
		heads[head] = true
		if trail := px[order[(tick+3)%4]]; trail != mixColor(head, colorPillBg, 0.42) {
			t.Errorf("tick %d: trail is %v", tick, trail)
		}
		if ember := px[order[(tick+2)%4]]; ember != mixColor(head, colorPillBg, 0.76) {
			t.Errorf("tick %d: ember is %v", tick, ember)
		}
		if off := px[order[(tick+1)%4]]; off != colorPillBg {
			t.Errorf("tick %d: the pixel ahead of the head is lit: %v", tick, off)
		}
	}
	for _, vivid := range []lipgloss.AdaptiveColor{colorAccent, colorCmd, colorGreen, colorAmber} {
		if !heads[vivid] {
			t.Errorf("the head never takes the theme's %v", vivid)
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
	if len(phases) < 16 || len(positions) != 4 {
		t.Fatalf("64 similar IDs give %d phases over %d corners", len(phases), len(positions))
	}
}

// Without colours only the shape can show movement; other text is drawn as given.
func TestSpinnerWithoutColoursAndWithPlainText(t *testing.T) {
	seen := make(map[string]bool)
	for _, spin := range spinnerFrames[:4] {
		got := renderSpinner(spin, "")
		if lipgloss.Width(got) != pixelSpinWidth {
			t.Fatalf("%q is not %d wide", got, pixelSpinWidth)
		}
		seen[got] = true
	}
	if len(seen) != 4 {
		t.Fatalf("want four shapes, got %v", seen)
	}
	for _, plain := range []string{"⟳", "*", ""} {
		if got := stripANSI(renderSpinner(plain, "x")); got != plain {
			t.Errorf("%q drawn as %q", plain, got)
		}
	}
}
