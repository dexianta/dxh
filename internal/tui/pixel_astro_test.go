package tui

import (
	"strings"
	"testing"
)

// The pulsar's readout runs from the first pulsar's period at rest to the Crab's flat out.
func TestPulsarReadoutSpansFirstPulsarToCrab(t *testing.T) {
	if got := pulsarReadout(0, false); got != "P 1.337 s" {
		t.Fatalf("at rest: got %q", got)
	}
	if got := pulsarReadout(pixelMaxVel, false); got != "P 33 ms" {
		t.Fatalf("flat out: got %q", got)
	}
	if got := pulsarReadout(1, true); got != "glitch!" {
		t.Fatalf("on Enter: got %q", got)
	}
}

// The pair spirals in on a gravitational-wave inspiral: the separation only shrinks and the
// orbit only speeds up, then the cycle passes through merger and aftermath to a new pair.
func TestBinaryInspiralsThenMergesAndReforms(t *testing.T) {
	start := -binaryStart * binaryCycle // pos at the top of a cycle (u = 0)
	prev := binaryAt(start, 0)
	prevStep := 0.0
	for i := 1; i < 200; i++ {
		u := float64(i) / 200 * binaryMergeAt * 0.999
		bp := binaryAt(start+u*binaryCycle, 0)
		if bp.a >= prev.a {
			t.Fatalf("separation must shrink: u=%.3f a=%.3f after %.3f", u, bp.a, prev.a)
		}
		step := bp.phi - prev.phi
		if step <= prevStep*0.999 {
			t.Fatalf("orbit must speed up: u=%.3f step %.4f after %.4f", u, step, prevStep)
		}
		prev, prevStep = bp, step
	}
	at := func(u float64) string { return binaryReadout(start+u*binaryCycle, 0, 2) }
	if got := at(0.1); !strings.HasPrefix(got, "period 9.") || !strings.Contains(got, " h · merger in ") {
		t.Fatalf("early inspiral: got %q", got)
	}
	if got := at(0.7995); !strings.Contains(got, " s") && !strings.Contains(got, "min") {
		t.Fatalf("just before merging the period should be minutes or seconds: got %q", got)
	}
	for u, want := range map[float64]string{0.81: "merger!", 0.85: "kilonova", 0.95: "new pair forming"} {
		if got := at(u); got != want {
			t.Fatalf("u=%.2f: got %q, want %q", u, got, want)
		}
	}
}

// The galaxy collision is a real simulation: a first close pass, a swing back out, and the
// cores settling together well before the end of the run.
func TestCollisionPassesSwingsOutThenMerges(t *testing.T) {
	run := collisionRun()
	if run.firstPass <= 0 || run.merged <= run.firstPass+50 {
		t.Fatalf("expected a first pass well before the merger: first=%d merged=%d", run.firstPass, run.merged)
	}
	apo := float32(0)
	for i := run.firstPass; i < run.merged; i++ {
		apo = max(apo, run.sep[i])
	}
	if apo < 2 {
		t.Fatalf("the cores should swing back out after the first pass, max separation %.2f", apo)
	}
	if run.merged > len(run.frames)*9/10 {
		t.Fatalf("the merger should leave time for the remnant: merged at %d of %d", run.merged, len(run.frames))
	}
}

// Each astro scene's HUD figure reads sensibly at its key moments.
func TestAstroReadouts(t *testing.T) {
	comet := func(ph float64) string { return cometReadout((ph-cometStart+2)*cometOrbitDots, 0, 1) }
	if got := comet(0.001); !strings.Contains(got, "perihelion!") {
		t.Fatalf("comet at perihelion: %q", got)
	}
	if got := comet(0.5); !strings.Contains(got, " AU") || strings.Contains(got, "!") {
		t.Fatalf("comet far out: %q", got)
	}
	saturn := func(s float64) string { return saturnReadout((s-0.3+2)*saturnProbeDots, 0, 1) }
	if got := saturn(0.5); got != "through the Cassini Division!" {
		t.Fatalf("saturn crossing: %q", got)
	}
	if got := saturn(0.2); !strings.HasPrefix(got, "ring-plane crossing in ") {
		t.Fatalf("saturn inbound: %q", got)
	}
	earth := func(o float64) string { return earthReadout((o-earthStart+2)*earthOrbitDots, 0) }
	if got := earth(0.2); !strings.HasPrefix(got, "day · sunset in ") {
		t.Fatalf("earth by day: %q", got)
	}
	if got := earth(0.7); !strings.HasPrefix(got, "night · sunrise in ") {
		t.Fatalf("earth by night: %q", got)
	}
	if got := nebulaReadout(nebulaIgniteDots*5, 0, false); got != "6 stars born" {
		t.Fatalf("nebula: %q", got)
	}
	if got := nebulaReadout(0, 0, true); got != "supernova!" {
		t.Fatalf("nebula on Enter: %q", got)
	}
	if got := collisionReadout(0, 0); !strings.HasPrefix(got, "approaching") {
		t.Fatalf("collision at the start: %q", got)
	}
	transitAt := -1.0
	for tt := 0.0; tt < 3000; tt += 2 {
		if _, n := transitFlux(tt); n > 0 {
			transitAt = tt + 10
			break
		}
	}
	if got := transitReadout(transitAt, 0, 1); !strings.HasPrefix(got, "transit · −") {
		t.Fatalf("during a transit: %q", got)
	}
	if got := transitReadout(transitAt-200, 0, 1); !strings.HasPrefix(got, "3 planets") {
		t.Fatalf("between transits: %q", got)
	}
}

// The transit light curve's dips hang below its baseline; they must fit inside the chat area
// (the compositor never draws below its bottom edge), even at the deepest dip.
func TestTransitLightCurveFitsAboveTheChatBottom(t *testing.T) {
	an := spaceAnchor{cx: 380, cy: 140, r: 80, top: 40, bottom: 236, chatTop: 4, chatBottom: 236}
	c := newDotCanvas(480, 300)
	g := transitFrame(c, an)
	if low := g.gy - 1 + g.groom; low > an.chatBottom-1 {
		t.Fatalf("the deepest dip reaches y=%.1f, below the chat bottom %.0f", low, an.chatBottom)
	}
	for tt := 0.0; tt < 4000; tt += 40 {
		c = newDotCanvas(480, 300)
		drawTransitField(c, an, ambientState{pos: tt})
		for y := int(an.chatBottom); y < c.h; y++ {
			for x := 0; x < c.w; x++ {
				if c.at(x, y) != inkNone && c.matAt(x, y) == matLightCurve {
					t.Fatalf("t=%.0f: light curve drawn below the chat at %d,%d", tt, x, y)
				}
			}
		}
	}
}
