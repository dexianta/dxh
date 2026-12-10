package pixel

import (
	"math"
	"strings"
	"testing"
)

// The skies that vary in small details (jupiter, saturn, earth, nebula, collision, transit,
// galaxy): their invariants hold in every showing, not only the classic one.
var astroBScenes = []Scene{SceneJupiter, SceneSaturn, SceneEarth, SceneNebula, SceneCollision, SceneTransit, SceneGalaxy}

func astroBLit(cells []Cell) int {
	n := 0
	for _, c := range cells {
		if c.Bits != 0 {
			n++
		}
	}
	return n
}

func astroBDiff(a, b []Cell) int {
	n := 0
	for i := range a {
		if a[i] != b[i] {
			n++
		}
	}
	return n
}

// Every showing opens with something to see, differs from the classic one, and still draws
// itself (and reads out) on a long-running clock.
func TestAstroBVarietyOpensDiffersAndSurvives(t *testing.T) {
	Warm()
	an := CenteredAnchor(180, 56)
	for _, sc := range astroBScenes {
		classic, _ := (&Motion{}).Frame(sc, 180, 56, an, nil)
		for _, seed := range varietySeeds {
			mo := Motion{Seed: seed}
			cells, _ := mo.Frame(sc, 180, 56, an, nil)
			if lit := astroBLit(cells); lit < 200 {
				t.Fatalf("%s seed %#x: only %d lit cells on a fresh clock", sc, seed, lit)
			}
			if seed != 0 && astroBDiff(cells, classic) < 20 {
				t.Fatalf("%s seed %#x: the showing should differ from the classic one", sc, seed)
			}
			if got := mo.Readout(sc, nil); got == "" {
				t.Fatalf("%s seed %#x: no readout", sc, seed)
			}
			long := Motion{Seed: seed, Pos: 2e6, Drift: 5e5, Vel: 1}
			cells, _ = long.Frame(sc, 180, 56, an, nil)
			if lit := astroBLit(cells); lit < 40 {
				t.Fatalf("%s seed %#x: only %d lit cells on a long-running clock", sc, seed, lit)
			}
			if got := long.Readout(sc, nil); got == "" || strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
				t.Fatalf("%s seed %#x: readout %q on a long-running clock", sc, seed, got)
			}
		}
	}
}

// Enter shows, in the picture, at every seed and at different moments: the frame with the
// micro-event differs clearly from the same frame without it.
func TestAstroBVarietyEnterShows(t *testing.T) {
	Warm()
	an := CenteredAnchor(120, 40)
	for _, sc := range []Scene{SceneSaturn, SceneEarth, SceneCollision, SceneTransit, SceneGalaxy} {
		for _, seed := range varietySeeds {
			for _, pos := range []float64{37, 911.5, 4242} {
				mo := Motion{Seed: seed, Pos: pos, Tick: 50}
				mo.Send(sc, true)
				mo.Vel = 0
				mo.Step(sc, true)
				with, _ := mo.Frame(sc, 120, 40, an, nil)
				quiet := mo
				quiet.Event = 0
				without, _ := quiet.Frame(sc, 120, 40, an, nil)
				if d := astroBDiff(with, without); d < 4 {
					t.Fatalf("%s seed %#x pos %.0f: Enter changed only %d cells", sc, seed, pos, d)
				}
			}
		}
	}
}

// The Galilean moons keep their 4:2:1 lock in every showing (each showing only starts them
// at a different moment), and the readout, the notes and the picture trace the same moons.
func TestAstroBVarietyJupiterKeepsTheLockAndAgrees(t *testing.T) {
	lambda := func(m jupiterMoon, days float64) float64 { return 2*math.Pi*days/m.period + m.phase }
	for _, seed := range varietySeeds {
		for _, days := range []float64{0, 1.3, 100, 5000} {
			d := days + jupiterMoonEpoch(seed)
			l := lambda(jupiterMoons[0], d) - 3*lambda(jupiterMoons[1], d) + 2*lambda(jupiterMoons[2], d)
			if off := math.Abs(math.Remainder(l-math.Pi, 2*math.Pi)); off > 0.01 {
				t.Fatalf("seed %#x day %.1f: Laplace angle off by %.4f rad", seed, days, off)
			}
		}
		// The Great Red Spot starts on the face we see.
		if lk := newJupiterLook(seed); math.Cos(lk.grsLon) < 0.4 || lk.barges < 4 || lk.barges > 6 {
			t.Fatalf("seed %#x: look %+v", seed, lk)
		}
		mo := Motion{Seed: seed}
		mo.seedSkies()
		for i := 0; i < 3000; i++ {
			mo.Pos = float64(i) * 4.1
			days := jupiterDays(mo.Pos, 0)
			shadow := false
			for _, v := range jupiterMoonsAt(days, seed) {
				shadow = shadow || v.shadow
			}
			if got := jupiterReadout(mo.Pos, 0, &mo.jupiter, 0); shadow != strings.Contains(got, "shadow on Jupiter") {
				t.Fatalf("seed %#x day %.2f: readout %q, shadow %v", seed, days, got, shadow)
			}
			if has := standingHas(&mo, SceneJupiter, jupiterShadowNote); has != shadow {
				t.Fatalf("seed %#x day %.2f: shadow on the clouds %v, shadow note %v", seed, days, shadow, has)
			}
		}
	}
}

// Each comet fragment, however big and wherever it strikes, lands just behind the morning
// limb: its plume rises into view, its note shows, and its scar forms at the site.
func TestAstroBVarietyJupiterImpacts(t *testing.T) {
	an := CenteredAnchor(120, 40)
	for _, seed := range varietySeeds {
		for n, tick := range []int{30, 517, 1203, 2999} {
			mo := Motion{Seed: seed, Tick: tick, Pos: float64(n) * 333}
			mo.Send(SceneJupiter, true)
			im := mo.jupiter.impacts[len(mo.jupiter.impacts)-1]
			days := jupiterDays(mo.Pos, 0)
			if a := math.Remainder(im.lon+jupiterRotation(days, 60), 2*math.Pi); a > -math.Pi/2 || a < -math.Pi/2-0.5 {
				t.Fatalf("seed %#x: impact at screen longitude %.2f, not just behind the left limb", seed, a)
			}
			if lat := im.lat * 180 / math.Pi; lat < -51.6 || lat > -36.4 || im.size < 0.7 || im.size > 1.3 {
				t.Fatalf("seed %#x: impact at %.1f° size %.2f", seed, lat, im.size)
			}
			stepFor(&mo, SceneJupiter, 12)
			if got := eventNote(&mo, SceneJupiter); got != jupiterImpactNote {
				t.Fatalf("seed %#x: the impact should have its note, got %q", seed, got)
			}
			cells, _ := mo.Frame(SceneJupiter, 120, 40, an, nil)
			plume := 0
			for _, c := range cells {
				if c.Bits != 0 && (c.Mat == matFlash || c.Mat == matAstroSun || c.Mat == matJupiterPlume) {
					plume++
				}
			}
			if plume < 3 {
				t.Fatalf("seed %#x tick %d: the plume should show over the limb, %d cells", seed, tick, plume)
			}
			if k := jupiterScar(im.lat*180/math.Pi, im.lon, 1, &mo.jupiter, im.tick+jupiterPlume+10); k != scarCore {
				t.Fatalf("seed %#x: expected a black core at the impact site, got %d", seed, k)
			}
		}
	}
}

// Every dive, at every seed, threads the Cassini Division on the near side of the rings,
// exactly when the readout and the note say so.
func TestAstroBVarietySaturnProbeThreadsTheGap(t *testing.T) {
	c := newDotCanvas(240, 160)
	g := saturnFrame(c, CenteredAnchor(120, 40))
	v := newSaturnView()
	for _, seed := range varietySeeds {
		for lap := 0; lap < 8; lap++ {
			pos := (float64(lap) + 0.2) * saturnProbeDots // s = 0.5
			x, y, s := g.probe(pos, 0, seed)
			if math.Abs(s-0.5) > 1e-9 {
				t.Fatalf("s = %.3f", s)
			}
			dx, dy := x-g.cx, y-g.cy
			cr, sr := math.Cos(-saturnRoll), math.Sin(-saturnRoll)
			X, Y := (dx*cr-dy*sr)/1.15/g.rp, (dx*sr+dy*cr)/g.rp
			rm := Y / v.sB
			if r := math.Hypot(X, rm); math.Abs(r-saturnGap) > 0.01 || rm <= 0 {
				t.Fatalf("seed %#x lap %d: crossing at r=%.3f (near side %v)", seed, lap, r, rm > 0)
			}
			if got := saturnReadout(pos, 0, 1, seed); got != "through the Cassini Division!" {
				t.Fatalf("seed %#x lap %d: readout %q", seed, lap, got)
			}
			// On its way in, it is in the picture.
			if x, y, _ := g.probe(pos-0.1*saturnProbeDots, 0, seed); x < 0 || y < 0 || x >= float64(c.w) || y >= float64(c.h) {
				t.Fatalf("seed %#x lap %d: the probe is off screen at %.0f,%.0f", seed, lap, x, y)
			}
		}
	}
}

// Whatever stretch of the world a showing flies over, the stars show only over the night
// side and never in front of the planet.
func TestAstroBVarietyEarthStarsOnlyAtNight(t *testing.T) {
	an := spaceAnchor{cx: 290, cy: 110, r: 62, top: 40, bottom: 176, chatTop: 4, chatBottom: 176}
	for _, seed := range varietySeeds {
		for _, tc := range []struct {
			pos     float64
			day     bool
			minimum int
		}{{210, true, 0}, {1500, false, 10}} {
			c := newDotCanvas(360, 176)
			drawEarthField(c, an, ambientState{pos: tc.pos, seed: seed})
			g := earthFrame(c, an)
			n := 0
			for y := 0; y < c.h; y++ {
				for x := 0; x < c.w; x++ {
					if m := c.matAt(x, y); c.at(x, y) != inkNone && (m == matWarpFar || m == matWarpMid) {
						if float64(y) >= g.limbY(float64(x)) {
							t.Fatalf("seed %#x: a star in front of the Earth at %d,%d", seed, x, y)
						}
						n++
					}
				}
			}
			if (tc.day && n != 0) || n < tc.minimum {
				t.Fatalf("seed %#x pos %.0f: %d stars", seed, tc.pos, n)
			}
		}
	}
}

// The notes and the HUD keep their windows at every seed: the transit's dip note and readout
// exactly while one of that showing's planets crosses, Saturn's moon-shadow note and readout
// together, and the collision's stage notes with the shared run.
func TestAstroBVarietyNotesKeepTheirWindows(t *testing.T) {
	for _, seed := range varietySeeds {
		mo := Motion{Seed: seed}
		sys := transitSystemFor(seed)
		saw := false
		for p := 0.0; p < 3000; p += 7 {
			mo.Pos = p
			_, crossing := sys.flux(p)
			saw = saw || crossing > 0
			if got := eventNote(&mo, SceneTransit); (got == transitDipNote) != (crossing > 0) {
				t.Fatalf("seed %#x pos %.0f: crossing %d, note %q", seed, p, crossing, got)
			}
			if got := mo.Readout(SceneTransit, nil); strings.HasPrefix(got, "transit") != (crossing > 0) || !strings.Contains(got, "transit") && !strings.HasPrefix(got, "3 planets") {
				t.Fatalf("seed %#x pos %.0f: crossing %d, readout %q", seed, p, crossing, got)
			}
		}
		if !saw {
			t.Fatalf("seed %#x: no planet ever crossed", seed)
		}
		shadows := 0
		for p := 0.0; p < 20000; p += 13 {
			mo.Pos = p
			if s := wrapModF(p/saturnProbeDots+0.3, 1); math.Abs(s-0.5) < 0.04 {
				continue // the readout is about the probe then
			}
			got := mo.Readout(SceneSaturn, nil)
			has := standingHas(&mo, SceneSaturn, saturnShadowNote)
			if has != strings.HasSuffix(got, "shadow on Saturn") {
				t.Fatalf("seed %#x pos %.0f: readout %q, shadow note %v", seed, p, got, has)
			}
			if has {
				shadows++
			}
		}
		if shadows == 0 {
			t.Fatalf("seed %#x: no moon's shadow ever fell on Saturn", seed)
		}
		mo.Pos = 0
		if !standingHas(&mo, SceneCollision, collisionApproachNotes[0]) {
			t.Fatalf("seed %#x: at the start the galaxies are approaching", seed)
		}
	}
}

// The pillars keep their order and stay on screen in every showing, so new stars and
// supernovae are born where we can see them.
func TestAstroBVarietyNebulaPillars(t *testing.T) {
	c := newDotCanvas(240, 160)
	an := CenteredAnchor(120, 40)
	for _, seed := range varietySeeds {
		ps, top, bottom := nebulaPillars(c, an, seed)
		for i, p := range ps {
			if p.x < 0 || p.x >= float64(c.w) || p.height < (bottom-top)*0.4 || p.height > (bottom-top)*0.85 {
				t.Fatalf("seed %#x pillar %d: %+v", seed, i, p)
			}
			if i > 0 && p.x <= ps[i-1].x {
				t.Fatalf("seed %#x: pillars out of order", seed)
			}
		}
	}
}

// Calm: at rest, a varied showing changes about as many cells per tick as the classic one.
func TestAstroBVarietyKeepsThePace(t *testing.T) {
	Warm()
	an := CenteredAnchor(120, 40)
	pace := func(sc Scene, seed uint32) int {
		mo := Motion{Seed: seed, Pos: 500}
		stepFor(&mo, sc, 20)
		total := 0
		prev, _ := mo.Frame(sc, 120, 40, an, nil)
		for range 10 {
			mo.Step(sc, true)
			cells, _ := mo.Frame(sc, 120, 40, an, nil)
			total += astroBDiff(prev, cells)
			prev = cells
		}
		return total
	}
	for _, sc := range astroBScenes {
		classic := pace(sc, 0)
		for _, seed := range varietySeeds[1:] {
			if got := pace(sc, seed); float64(got) > float64(classic)*2+40 || float64(got) < float64(classic)/2-40 {
				t.Fatalf("%s seed %#x: %d cells changed over 10 ticks, the classic %d", sc, seed, got, classic)
			}
		}
	}
}

// The biggest plume, from the southernmost strike, still falls back within 1.3 radii of the
// disk's centre: the room there is when the disk is as big as the open area allows.
func TestAstroBVarietyJupiterPlumeStaysInView(t *testing.T) {
	an := CenteredAnchor(120, 40)
	g := jupiterFrame(newDotCanvas(240, 160), an)
	for _, tc := range []struct{ lat, size float64 }{{-51.5, 1.3}, {-46.5, 1}, {-36.5, 0.7}} {
		low := 0.0
		for age := 0; age < jupiterPlume; age++ {
			c := newDotCanvas(240, 400) // room below, so nothing is clipped
			drawJupiterPlume(c, g, jupiterImpact{lat: tc.lat * math.Pi / 180, lon: -math.Pi/2 - 0.27, size: tc.size}, 0, age)
			for y := 0; y < c.h; y++ {
				for x := 0; x < c.w; x++ {
					if c.at(x, y) != inkNone {
						low = math.Max(low, (float64(y)-g.cy)/g.rj)
					}
				}
			}
		}
		if low > 1.3 {
			t.Fatalf("lat %.1f size %.2f: the plume reaches %.2f radii below the centre", tc.lat, tc.size, low)
		}
	}
}

// Enter's supernova shows at every seed: a pillar star's, and once none is left, a cluster
// giant's (both layouts are reseeded per showing).
func TestAstroBVarietyNebulaEnterShows(t *testing.T) {
	an := CenteredAnchor(120, 40)
	flash := func(mo *Motion) int {
		cells, _ := mo.Frame(SceneNebula, 120, 40, an, nil)
		n := 0
		for _, c := range cells {
			if c.Bits != 0 && c.Mat == matFlash {
				n++
			}
		}
		return n
	}
	for _, seed := range varietySeeds {
		mo := Motion{Seed: seed, Tick: 1000, Pos: 3000}
		stepFor(&mo, SceneNebula, 3)
		giant := false
		for i := 0; i < 60 && !giant; i++ {
			mo.Send(SceneNebula, true)
			giant = mo.nebula.giants > 0
			mo.Vel = 0
			stepFor(&mo, SceneNebula, 2)
			if n := flash(&mo); n < 6 {
				t.Fatalf("seed %#x Enter %d (giant %v): only %d flash cells", seed, i, giant, n)
			}
			stepFor(&mo, SceneNebula, nebulaBlastTicks)
		}
		if !giant {
			t.Fatalf("seed %#x: never reached the cluster's giants", seed)
		}
	}
}
