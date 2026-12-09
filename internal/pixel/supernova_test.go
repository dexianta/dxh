package pixel

import (
	"strings"
	"testing"
)

// snPosAt is the distance typed that puts a fresh clock at phase u of the first life.
func snPosAt(u float64) float64 {
	pos := (u - snStart) * snCycleDots
	if pos < 0 {
		pos += snCycleDots
	}
	return pos
}

// The readout tells the star's whole story, in order: the supergiant counting down (with its
// Great Dimming), the collapse and breakout, debris slowing as it ages, the remnant, and the
// next star.
func TestSupernovaLifeStory(t *testing.T) {
	at := func(u float64) string { return supernovaReadout(ambientState{pos: snPosAt(u), vel: 1}, nil) }
	if got := at(0.10); !strings.HasPrefix(got, "red supergiant · ") || !strings.Contains(got, " M☉ · collapse in ") {
		t.Fatalf("supergiant: %q", got)
	}
	if got := at(0.25); !strings.HasSuffix(got, " · dimming") {
		t.Fatalf("great dimming: %q", got)
	}
	for u, want := range map[float64]string{
		0.448: "core collapse · neutrinos!",
		0.453: "shock breakout!",
		0.462: "peak · a billion suns",
		0.97:  "a new supergiant",
	} {
		if got := at(u); got != want {
			t.Fatalf("u=%.3f: got %q, want %q", u, got, want)
		}
	}
	prevV, prevAge, prevShell := 1<<30, -1.0, 0.0
	g := snGeom{r: 40, reach: 150, ring: 90}
	for u := snFireball + 0.002; u < snRebirth; u += 0.004 {
		e := (u - snFireball) / (snRebirth - snFireball)
		if age := snAge(e); age <= prevAge {
			t.Fatalf("u=%.3f: the explosion must keep ageing (%.1f after %.1f yr)", u, age, prevAge)
		} else {
			prevAge = age
		}
		if s := snShell(g, e); s <= prevShell || s > g.reach {
			t.Fatalf("u=%.3f: the blast wave must keep growing up to its reach (%.1f after %.1f)", u, s, prevShell)
		} else {
			prevShell = s
		}
		got := at(u)
		if u < snRemnant {
			v := snVelocity(got)
			if v == 0 || v > prevV {
				t.Fatalf("u=%.3f: ejecta should slow down: %q", u, got)
			}
			prevV = v
		} else if !strings.HasPrefix(got, "remnant · ") {
			t.Fatalf("u=%.3f: remnant: %q", u, got)
		}
	}
}

// snVelocity reads the km/s figure out of an ejecta readout ("ejecta 9,900 km/s · 2 yr").
func snVelocity(s string) int {
	s, _, _ = strings.Cut(strings.TrimPrefix(s, "ejecta "), " km/s")
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n = n*10 + int(r-'0')
		}
	}
	return n
}

// Enter sets the supergiant off early: the core collapses at once and, with Enter's surge of
// speed, the shock breaks out within seconds. Once the star has gone, Enter is a light echo
// lighting up the dust instead.
func TestSupernovaEnterSetsItOffThenEchoes(t *testing.T) {
	var mo Motion
	if got := mo.Readout(SceneSupernova, nil); !strings.HasPrefix(got, "red supergiant") {
		t.Fatalf("fresh scene: %q", got)
	}
	mo.Send(SceneSupernova, true)
	if got := mo.Readout(SceneSupernova, nil); got != "core collapse · neutrinos!" {
		t.Fatalf("Enter should set off the collapse: %q", got)
	}
	exploded := false
	for i := 0; i < 40 && !exploded; i++ {
		mo.Step(SceneSupernova, true)
		got := mo.Readout(SceneSupernova, nil)
		exploded = got == "shock breakout!" || got == "peak · a billion suns"
	}
	if !exploded {
		t.Fatalf("the shock should break out within a few seconds of Enter: %q", mo.Readout(SceneSupernova, nil))
	}
	// Later, among the debris: Enter can't set it off again — it's a light echo.
	mo.Pos += 0.1 * snCycleDots
	for mo.Event > 0 {
		mo.Step(SceneSupernova, true)
	}
	if mo.supernova.detonate(mo.Pos, mo.DriftFor(SceneSupernova)) {
		t.Fatalf("a star that has exploded can't be set off again")
	}
	mo.Send(SceneSupernova, true)
	if got := mo.Readout(SceneSupernova, nil); got != "light echo" {
		t.Fatalf("Enter after the explosion should be a light echo: %q", got)
	}
	an := CenteredAnchor(180, 56)
	echo := 0
	for i := 0; i < 8; i++ {
		mo.Step(SceneSupernova, true)
	}
	c := newDotCanvas(360, 224)
	drawSupernovaField(c, an, mo.state(SceneSupernova), &mo.supernova)
	for i := range c.ink {
		if c.ink[i] != inkNone && c.mat[i] == matSNEcho {
			echo++
		}
	}
	if echo < 20 {
		t.Fatalf("the light echo should light up the dust: %d dots", echo)
	}
}

func TestSupernovaShockFitsInChat(t *testing.T) {
	for _, sz := range [][2]int{{184, 44}, {100, 30}} {
		c := newDotCanvas(sz[0]*2, sz[1]*4)
		an := proseAnchor(sz[0], 2, sz[1]-3)
		g := supernovaFrame(c, an)
		drawSupernovaField(c, an, ambientState{pos: snPosAt(0.78)}, nil)
		left, right := 0, 0
		for i, mat := range c.mat {
			if mat != matSNShock {
				continue
			}
			x, y := i%c.w, i/c.w
			if x == 0 || x == c.w-1 || float64(y) <= an.chatTop || float64(y) >= an.chatBottom-1 {
				t.Fatalf("%d cols: shock front touches the viewport edge at (%d, %d)", sz[0], x, y)
			}
			if float64(x) < g.cx {
				left++
			} else {
				right++
			}
		}
		if left < 10 || right < 10 {
			t.Fatalf("%d cols: expected visible shock on both sides of the remnant, got %d left, %d right", sz[0], left, right)
		}
	}
}

// Every supernova material has a colour (a missing entry would paint it in the accent).
func TestSupernovaMaterialsHaveColours(t *testing.T) {
	for m := matSNGiantCore; m <= matSNEcho; m++ {
		if h, ok := MatHex(m); !ok || h == "" {
			t.Fatalf("material %d has no colour", m)
		}
	}
}
