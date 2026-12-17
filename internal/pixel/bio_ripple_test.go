package pixel

import (
	"math"
	"strings"
	"testing"
)

func TestRippleWaveSymmetryAndStability(t *testing.T) {
	f := newRipField()
	cx, cy := float64(ripW/2), float64(ripH/2)
	f.injectDrop(cx, cy, 3.2, 2.2)

	for step := 0; step < 36; step++ {
		f.step()
	}
	// Check isotropic symmetry at equal distance along axial and diagonal axes.
	hEast, _, _ := f.sampleBilinear(cx+14, cy)
	hWest, _, _ := f.sampleBilinear(cx-14, cy)
	hNorth, _, _ := f.sampleBilinear(cx, cy-14)
	hDiag, _, _ := f.sampleBilinear(cx+14*(math.Sqrt2/2), cy+14*(math.Sqrt2/2))

	if math.Abs(hEast-hWest) > 1e-4 || math.Abs(hEast-hNorth) > 1e-4 {
		t.Fatalf("axial symmetry broken: E=%f W=%f N=%f", hEast, hWest, hNorth)
	}
	if math.Abs(hEast-hDiag) > 0.08 {
		t.Fatalf("9-point Laplacian should stay near-isotropic: axial=%f diag=%f", hEast, hDiag)
	}

	// Ensure energy remains finite and decays cleanly over time.
	peakMid := f.peakAmplitude()
	for step := 0; step < 300; step++ {
		f.step()
	}
	peakLate := f.peakAmplitude()
	if math.IsNaN(peakLate) || math.IsInf(peakLate, 0) || peakLate >= peakMid {
		t.Fatalf("wave should decay smoothly without blowing up: mid=%f late=%f", peakMid, peakLate)
	}
}

func TestRippleTypingRateAndEnterBigDrop(t *testing.T) {
	// Idle motion: only a slow ambient trickle of drops.
	var idle Motion
	idle.Seed = 42
	for i := 0; i < 60; i++ {
		idle.Step(SceneRipple, true)
	}
	idleDrops := idle.bio.ripple.totalDrops

	// Fast typing: dramatically more drops hit the water.
	var fast Motion
	fast.Seed = 42
	for i := 0; i < 60; i++ {
		fast.Key(false)
		if i%2 == 0 {
			fast.Key(false)
		}
		fast.Step(SceneRipple, true)
	}
	fastDrops := fast.bio.ripple.totalDrops
	if fastDrops <= idleDrops+10 {
		t.Fatalf("fast typing should spawn many more drops than idle: idle=%d fast=%d", idleDrops, fastDrops)
	}

	// Enter drops a visibly bigger, heavier droplet than a regular drop.
	var big Motion
	big.Seed = 7
	big.Step(SceneRipple, true)
	big.Send(SceneRipple, true)
	if !strings.Contains(big.Readout(SceneRipple, nil), "heavy drop") {
		t.Fatalf("expected heavy drop readout right after Enter, got %q", big.Readout(SceneRipple, nil))
	}
	if got := big.TriviaNote(SceneRipple); got != rippleBigNote {
		t.Fatalf("expected heavy drop trivia note after Enter, got %q", got)
	}
	var maxPeak float64
	for i := 0; i < 15; i++ {
		big.Step(SceneRipple, true)
		if p := big.bio.ripple.fld.peakAmplitude(); p > maxPeak {
			maxPeak = p
		}
	}
	if maxPeak < 1.2 {
		t.Fatalf("expected Enter's big drop to create a strong wave peak (>= 1.2), got %f", maxPeak)
	}
}

func TestRippleRandomnessAndRendering(t *testing.T) {
	var a, b Motion
	a.Seed = 101
	b.Seed = 202
	for i := 0; i < 12; i++ {
		a.Key(false)
		b.Key(false)
		a.Step(SceneRipple, true)
		b.Step(SceneRipple, true)
	}
	an := CenteredAnchor(120, 36)
	fa, _ := a.Frame(SceneRipple, 120, 36, an, nil)
	fb, _ := b.Frame(SceneRipple, 120, 36, an, nil)

	nonEmptyA := 0
	diff := 0
	for i := range fa {
		if fa[i].Bits != 0 {
			nonEmptyA++
		}
		if fa[i] != fb[i] {
			diff++
		}
	}
	if nonEmptyA < 40 {
		t.Fatalf("expected visible wave dots on frame, got only %d cells", nonEmptyA)
	}
	if diff == 0 {
		t.Fatalf("different seeds should produce distinct randomized drop patterns")
	}

	// Verify aliases & small-viewport rendering don't panic.
	for _, alias := range []string{"ripple", "drop", "drops", "water", "splash", "tank"} {
		if sc, ok := Alias(alias); !ok || sc != SceneRipple {
			t.Fatalf("Alias(%q) = (%q, %v), want (%q, true)", alias, sc, ok, SceneRipple)
		}
	}
	_, _ = a.Frame(SceneRipple, 24, 10, CenteredAnchor(24, 10), nil)
}
