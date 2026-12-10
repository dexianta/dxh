package pixel

import (
	"math"
	"strings"
	"testing"
)

// The Galilean moons stay locked in the Laplace resonance however long the scene runs:
// λIo − 3λEuropa + 2λGanymede = 180°.
func TestJupiterMoonsKeepTheLaplaceResonance(t *testing.T) {
	lambda := func(m jupiterMoon, days float64) float64 { return 2*math.Pi*days/m.period + m.phase }
	for _, days := range []float64{0, 1.3, 100, 5000} {
		l := lambda(jupiterMoons[0], days) - 3*lambda(jupiterMoons[1], days) + 2*lambda(jupiterMoons[2], days)
		if d := math.Abs(math.Remainder(l-math.Pi, 2*math.Pi)); d > 0.01 {
			t.Fatalf("day %.1f: Laplace angle off by %.4f rad", days, d)
		}
	}
}

// Shadows, eclipses and the readout come from the same light-traced geometry: a shadow on
// the disk means the moon is on our side and the shadow lands on the sunward-away side; an
// eclipsed moon is behind the planet; and the readout names exactly what's happening.
func TestJupiterShadowsEclipsesAndReadoutAgree(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 20000; i++ {
		days := float64(i) * 0.0021
		views := jupiterMoonsAt(days, 0)
		anyShadow := false
		for _, v := range views {
			if v.shadow {
				anyShadow = true
				if v.z <= 0 {
					t.Fatalf("day %.3f: %s casts a shadow on the disk from behind the planet", days, v.m.name)
				}
				if v.sx >= v.x {
					t.Fatalf("day %.3f: %s's shadow should fall to the left, away from the Sun", days, v.m.name)
				}
				if !insideJupiter(v.sx, v.sy) {
					t.Fatalf("day %.3f: %s's shadow is off the disk", days, v.m.name)
				}
			}
			if v.eclipsed && v.z >= 0 {
				t.Fatalf("day %.3f: %s eclipsed on our side of the planet", days, v.m.name)
			}
			if v.transit && v.hidden {
				t.Fatalf("day %.3f: %s both in front and behind", days, v.m.name)
			}
		}
		got := jupiterReadout(days*jupiterDayDots, 0, nil, 0)
		if anyShadow != strings.Contains(got, "shadow on Jupiter") {
			t.Fatalf("day %.3f: readout %q disagrees with the geometry (shadow=%v)", days, got, anyShadow)
		}
		for _, k := range []string{"shadow on Jupiter", "crossing Jupiter", "eclipsed", "behind Jupiter", "day "} {
			if strings.Contains(got, k) {
				seen[k] = true
			}
		}
	}
	for _, k := range []string{"shadow on Jupiter", "crossing Jupiter", "eclipsed", "behind Jupiter", "day "} {
		if !seen[k] {
			t.Fatalf("over 42 days the readout never said %q", k)
		}
	}
}

// Enter drops a comet: the readout cries "impact!" while the plume flies, then goes back to
// the moons; the impact lands behind the morning (left) limb, so the scar turns into view.
func TestJupiterImpactPlumeThenScar(t *testing.T) {
	sky := &jupiterSky{}
	days := 0.37
	sky.impact(days, 500)
	if got := jupiterReadout(days*jupiterDayDots, 0, sky, 510); got != "impact!" {
		t.Fatalf("during the plume: %q", got)
	}
	if got := jupiterReadout(days*jupiterDayDots, 0, sky, 500+jupiterPlume); got == "impact!" {
		t.Fatalf("the plume should have fallen back")
	}
	im := sky.impacts[0]
	a := math.Remainder(im.lon+jupiterRotation(days, 60), 2*math.Pi)
	if a > -math.Pi/2 || a < -math.Pi/2-0.5 {
		t.Fatalf("the impact should be just behind the left limb, at screen longitude %.2f", a)
	}
	// A little later the planet has turned the site onto the disk and the scar shows.
	later := days + 0.2*jupiterRotDays
	lon2 := im.lon // the site's own System II longitude
	if k := jupiterScar(im.lat*180/math.Pi, lon2, 1, sky, 500+jupiterPlume+10); k != scarCore {
		t.Fatalf("expected a black core at the impact site, got %d", k)
	}
	if k := jupiterScar(im.lat*180/math.Pi, lon2, 1, sky, 500+jupiterScarTicks+1); k != scarNone {
		t.Fatalf("the scar should have faded, got %d", k)
	}
	c := newDotCanvas(360, 176)
	an := spaceAnchor{cx: 290, cy: 110, r: 62, top: 40, bottom: 176, chatTop: 4, chatBottom: 176}
	drawJupiterField(c, an, ambientState{pos: later * jupiterDayDots}, sky, 500+jupiterPlume+10)
	scar := 0
	for i := range c.mat {
		if c.mat[i] == matJupiterScarHalo || c.mat[i] == matJupiterScar {
			scar++
		}
	}
	if scar < 8 {
		t.Fatalf("the scar should have rotated into view, found %d scar dots", scar)
	}
	for i := 0; i < jupiterMaxScars+3; i++ {
		sky.impact(days, 600+i)
	}
	if len(sky.impacts) != jupiterMaxScars {
		t.Fatalf("scars should be capped at %d, have %d", jupiterMaxScars, len(sky.impacts))
	}
}

// The clouds turn west to east: a feature near the centre moves right as time passes, and
// the Great Red Spot is on the visible face at the start.
func TestJupiterRotatesLeftToRight(t *testing.T) {
	u2 := func(a, days float64) float64 {
		return wrapModF((a-jupiterRotation(days, 60))/(2*math.Pi), 1)
	}
	if e := jupiterGRSEllipse(u2(jupiterGRSLon, 0), jupiterGRSLat, jupiterGRSLon); e > 0.01 {
		t.Fatalf("the Great Red Spot should start at screen longitude %.2f", jupiterGRSLon)
	}
	dt := 0.05 * jupiterRotDays
	if e := jupiterGRSEllipse(u2(jupiterGRSLon+2*math.Pi*0.05, dt), jupiterGRSLat, jupiterGRSLon); e > 0.01 {
		t.Fatalf("after a twentieth of a turn the spot should have moved right (e=%.3f)", e)
	}
}
