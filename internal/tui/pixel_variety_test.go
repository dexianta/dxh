package tui

import "testing"

// A scene switch starts a new showing: a fresh seed (classic stays classic, as in tests) and
// the scenes' memory forgotten, as the web gallery does.
func TestPixelSwitchStartsANewShowing(t *testing.T) {
	var m Model
	m.newPixelShowing()
	if m.pix.Seed != 0 {
		t.Fatalf("the classic scenes (seed 0) should stay classic, got %d", m.pix.Seed)
	}
	m.SeedPixel(0)
	if m.pix.Seed == 0 {
		t.Fatal("a launch seed should never be the classic 0")
	}
	first := m.pix.Seed
	m.newPixelShowing()
	if m.pix.Seed == 0 || m.pix.Seed == first {
		t.Fatalf("a switch should roll a new varied seed, got %d after %d", m.pix.Seed, first)
	}
}
