package pixel

import (
	"image"
	"math"
	"os"
	"strings"
	"testing"
)

// Variety in the first half of the space scenes (warp, europa, quasar, supernova, pulsar, binary
// and comet): the scenes' invariants hold at every variety seed, and what varies never adds a
// jump of its own.

var astroAScenes = []Scene{SceneWarp, SceneEuropa, SceneQuasar, SceneSupernova, ScenePulsar, SceneBinary, SceneComet}

// astroAFrame draws scene for mo onto a cols×rows canvas. Warp goes through drawWarpSky with
// the showing's state, as Frame would once it passes warp the seed.
func astroAFrame(mo *Motion, sc Scene, cols, rows int, an Anchor) *dotCanvas {
	if sc == SceneWarp {
		c := newDotCanvas(cols*2, rows*4)
		drawWarpSky(c, mo.state(sc))
		return c
	}
	cells, _ := mo.Frame(sc, cols, rows, an, nil)
	c := newDotCanvas(cols*2, rows*4)
	for i, cell := range cells {
		col, row := i%cols, i/cols
		for dy := 0; dy < 4; dy++ {
			for dx := 0; dx < 2; dx++ {
				if rune(cell.Bits)&brailleBits[dy][dx] != 0 {
					c.use(cell.Mat)
					c.set(col*2+dx, row*4+dy, cell.Ink)
				}
			}
		}
	}
	return c
}

// astroALitCells counts the cells with any dot lit.
func astroALitCells(c *dotCanvas) (n int) {
	for row := 0; row < (c.h+3)/4; row++ {
		for col := 0; col < (c.w+1)/2; col++ {
			if bits, _, _ := c.cell(col, row); bits != 0 {
				n++
			}
		}
	}
	return n
}

// astroAChangedCells counts the cells that differ between two frames of the same size.
func astroAChangedCells(a, b *dotCanvas) (n int) {
	for row := 0; row < (a.h+3)/4; row++ {
		for col := 0; col < (a.w+1)/2; col++ {
			ab, ai, am := a.cell(col, row)
			bb, bi, bm := b.cell(col, row)
			if ab != bb || ai != bi || am != bm {
				n++
			}
		}
	}
	return n
}

// Every scene opens with plenty to see, and still draws after days of typing, at every seed.
func TestAstroAVarietyOpensAndSurvivesALongClock(t *testing.T) {
	Warm()
	an := CenteredAnchor(180, 56)
	for _, sc := range astroAScenes {
		for _, seed := range varietySeeds {
			fresh := Motion{Seed: seed}
			if n := astroALitCells(astroAFrame(&fresh, sc, 180, 56, an)); n < 200 {
				t.Errorf("%s seed %#x: only %d lit cells on a fresh clock", sc, seed, n)
			}
			old := Motion{Pos: 2e6, Drift: 5e5, Vel: 1, Seed: seed}
			if n := astroALitCells(astroAFrame(&old, sc, 180, 56, an)); n < 40 {
				t.Errorf("%s seed %#x: only %d lit cells on a long-running clock", sc, seed, n)
			}
		}
	}
}

// A varied showing really differs from the classic one, and the same seed draws the same frame.
func TestAstroAVarietyDiffersAndRepeats(t *testing.T) {
	Warm()
	an := CenteredAnchor(120, 40)
	for _, sc := range astroAScenes {
		classic := Motion{Pos: 400}
		base := astroAFrame(&classic, sc, 120, 40, an)
		for _, seed := range varietySeeds[1:] {
			a, b := Motion{Pos: 400, Seed: seed}, Motion{Pos: 400, Seed: seed}
			fa, fb := astroAFrame(&a, sc, 120, 40, an), astroAFrame(&b, sc, 120, 40, an)
			if astroAChangedCells(fa, fb) != 0 {
				t.Errorf("%s seed %#x: the same state drew two different frames", sc, seed)
			}
			if astroAChangedCells(fa, base) == 0 {
				t.Errorf("%s seed %#x: looks just like the classic scene", sc, seed)
			}
		}
	}
}

// astroAMoments are quiet moments in each scene's story, for Enter.
var astroAMoments = map[Scene][]float64{
	SceneWarp:      {0, 500},
	SceneEuropa:    {150, 1000},
	SceneQuasar:    {0, 700, 1100},
	SceneSupernova: {0, 700}, // the giant (Enter sets it off), the debris (a light echo)
	ScenePulsar:    {0, 400},
	SceneBinary:    {0, 900, 1900},
	SceneComet:     {0, 600, 1150},
}

// Enter is clearly visible at every seed, and every Enter its own: the event changes plenty of
// cells in the picture, and its note shows while it plays.
func TestAstroAVarietyEnterShowsInPicture(t *testing.T) {
	Warm()
	notes := map[Scene]string{
		SceneWarp: warpJumpNote, SceneEuropa: europaFlashNote, SceneQuasar: quasarFlareNote,
		ScenePulsar: pulsarGlitchNote, SceneBinary: binaryNovaNote, SceneComet: cometOutburstNote,
	}
	an := CenteredAnchor(120, 40)
	shows := func(sc Scene, pos, eventPos float64, seed uint32) (int, Motion) {
		quiet := Motion{Pos: pos, Seed: seed}
		event := Motion{Pos: pos, Seed: seed, Event: pixelEventTicks - 3, EventPos: eventPos}
		return astroAChangedCells(astroAFrame(&quiet, sc, 120, 40, an), astroAFrame(&event, sc, 120, 40, an)), event
	}
	for _, sc := range astroAScenes {
		for _, pos := range astroAMoments[sc] {
			if sc == SceneSupernova && pos == 0 {
				continue // Enter there sets the star off: TestSupernovaEnterSetsItOffThenEchoes
			}
			classic, _ := shows(sc, pos, pos, 0)
			for _, seed := range varietySeeds {
				for k, eventPos := range []float64{pos, pos - 13.7, pos - 91.3} {
					n, event := shows(sc, pos, eventPos, seed)
					if n < min(12, classic) || n < classic*6/10 {
						t.Errorf("%s at %.0f seed %#x Enter %d: only %d cells change (classic %d)", sc, pos, seed, k, n, classic)
					}
					if want, ok := notes[sc]; ok && (sc != SceneBinary || pos < 1500) {
						if got, _ := astroTriviaFns[sc](&event, event.state(sc)); got != want {
							t.Errorf("%s at %.0f seed %#x: Enter's note %q, got %q", sc, pos, seed, want, got)
						}
					}
				}
			}
		}
	}
}

// Every Enter is its own: at a varied seed, Enters fired at different moments draw differently.
func TestAstroAVarietyEntersDiffer(t *testing.T) {
	Warm()
	an := CenteredAnchor(120, 40)
	for _, sc := range astroAScenes {
		pos := astroAMoments[sc][1]
		for _, seed := range varietySeeds[1:] {
			a := Motion{Pos: pos, Seed: seed, Event: pixelEventTicks - 3, EventPos: pos - 13.7}
			b := Motion{Pos: pos, Seed: seed, Event: pixelEventTicks - 3, EventPos: pos - 91.3}
			if astroAChangedCells(astroAFrame(&a, sc, 120, 40, an), astroAFrame(&b, sc, 120, 40, an)) == 0 {
				t.Errorf("%s seed %#x: two Enters drew the same", sc, seed)
			}
		}
	}
}

// What varies per loop never jumps: across each loop's seam the picture changes no more than
// it does in the classic scene (which has its own seams: a new pair taking the stage).
func TestAstroAVarietySeamsDontJump(t *testing.T) {
	Warm()
	an := CenteredAnchor(120, 40)
	seams := map[Scene][]float64{ // typed distance at a seam (drift 0)
		SceneEuropa:    {europaOrbitT, 2 * europaOrbitT},                                         // perijove
		SceneQuasar:    {(1 - qStart) * qCycleDots, (2 - qStart) * qCycleDots},                   // closest in
		SceneSupernova: {(1 - snStart) * snCycleDots, (2 - snStart) * snCycleDots},               // a new star
		SceneBinary:    {(1 - binaryStart) * binaryCycle, (2 - binaryStart) * binaryCycle},       // a new pair
		SceneComet:     {(1 - cometStart) * cometOrbitDots, (1.6 - cometStart) * cometOrbitDots}, // perihelion, past aphelion
	}
	const step = 0.6 // a tick's typing
	for sc, at := range seams {
		for _, seam := range at {
			jump := func(seed uint32) int {
				a := Motion{Pos: seam - step/2, Seed: seed}
				b := Motion{Pos: seam + step/2, Seed: seed}
				return astroAChangedCells(astroAFrame(&a, sc, 120, 40, an), astroAFrame(&b, sc, 120, 40, an))
			}
			classic := jump(0)
			for _, seed := range varietySeeds[1:] {
				if n := jump(seed); n > classic*3/2+40 {
					t.Errorf("%s seam at %.0f seed %#x: %d cells change in a tick (classic %d)", sc, seam, seed, n, classic)
				}
			}
		}
	}
}

// Pace: typing changes about as much of the picture per tick at every seed as in the classic
// scene.
func TestAstroAVarietyKeepsThePace(t *testing.T) {
	Warm()
	an := CenteredAnchor(120, 40)
	pace := func(sc Scene, seed uint32) float64 {
		mo := Motion{Pos: 200, Seed: seed}
		prev := astroAFrame(&mo, sc, 120, 40, an)
		total := 0
		for range 24 {
			mo.Key(false)
			mo.Step(sc, true)
			next := astroAFrame(&mo, sc, 120, 40, an)
			total += astroAChangedCells(prev, next)
			prev = next
		}
		return float64(total) / 24
	}
	for _, sc := range astroAScenes {
		classic := pace(sc, 0)
		for _, seed := range varietySeeds[1:] {
			if p := pace(sc, seed); p < classic*0.5-5 || p > classic*2+5 {
				t.Errorf("%s seed %#x: %.0f cells change a tick, classic %.0f", sc, seed, p, classic)
			}
		}
	}
}

// The trivia windows and the readouts hang off clocks the seed never touches: at every seed the
// notes for the supernova's dimming and collapse, the binary's merger and the comet's
// perihelion come and go, and the HUD reads, exactly as in the classic scene.
func TestAstroAVarietyKeepsNotesInStep(t *testing.T) {
	Warm()
	for _, sc := range []Scene{SceneEuropa, SceneQuasar, SceneSupernova, ScenePulsar, SceneBinary, SceneComet} {
		for i := 0; i < 400; i++ {
			pos := float64(i) * 17.3
			classic := Motion{Pos: pos}
			want := classic.Trivia(sc)
			for _, seed := range varietySeeds[1:] {
				mo := Motion{Pos: pos, Seed: seed}
				if got := mo.Trivia(sc); got != want {
					t.Fatalf("%s at %.0f seed %#x: note %q, classic %q", sc, pos, seed, got, want)
				}
				if got, want := mo.Readout(sc, nil), classic.Readout(sc, nil); got != want {
					t.Fatalf("%s at %.0f seed %#x: readout %q, classic %q", sc, pos, seed, got, want)
				}
			}
		}
	}
}

// The supernova's star keeps its layers in order, its mass, a ring and some dust at every
// seed and life.
func TestAstroASupernovaVariesWithinTheFacts(t *testing.T) {
	for _, seed := range varietySeeds {
		for life := 0; life < 40; life++ {
			s, classic := snStarAt(life, seed), snStarAt(life, 0)
			if s.mass != classic.mass {
				t.Fatalf("seed %#x life %d: the mass is stated, it mustn't vary", seed, life)
			}
			if s.beads < 20 || s.dust < 5 || s.dustPatchy > 0.6 || s.fingers <= 0.3 || s.ringTilt < 0.25 || s.ringTilt > 0.55 {
				t.Fatalf("seed %#x life %d: out of range %+v", seed, life, s)
			}
		}
	}
	for i := 1; i < len(snLayers); i++ {
		if snLayers[i].from <= snLayers[i-1].from {
			t.Fatal("the debris's layers keep the star's onion order")
		}
	}
}

// TestAstroAVarietyMoments renders, for eyeballing, each of these scenes across the variety
// seeds (rows) at moments the variety sheet doesn't reach (typing well into each story, and
// Enters at different moments):
//
//	DXH_ASTROA_SHEET=/tmp/dir go test ./internal/pixel -run TestAstroAVarietyMoments
func TestAstroAVarietyMoments(t *testing.T) {
	dir := os.Getenv("DXH_ASTROA_SHEET")
	if dir == "" {
		t.Skip("set DXH_ASTROA_SHEET=<dir> to write the sheets")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	Warm()
	type moment struct {
		pos, vel float64
		event    float64 // eventPos + 1 (0: no Enter)
	}
	moments := map[Scene][]moment{
		SceneWarp:      {{900, 0, 0}, {900, 2, 0}, {900, 3, 0}, {900, 0, 901}, {900, 0, 857}},
		SceneEuropa:    {{0, 0, 0}, {150, 0, 0}, {150, 0, 151}, {150, 0, 117}, {898, 0, 0}},
		SceneQuasar:    {{300, 0, 0}, {1000, 0, 0}, {1100, 0, 0}, {1100, 0, 1101}, {2500, 0, 0}},
		SceneSupernova: {{0, 0, 0}, {600, 0, 0}, {1300, 0, 0}, {2268, 0, 0}, {700, 0, 690}},
		ScenePulsar:    {{0, 0, 0}, {300, 0, 0}, {300, 0, 301}, {300, 0, 250}, {300, 0, 175}},
		SceneBinary:    {{0, 0, 0}, {1000, 0, 0}, {1000, 0, 1001}, {1742, 0, 0}, {2030, 0, 0}},
		SceneComet:     {{0, 0, 0}, {252, 0, 0}, {600, 0, 601}, {1150, 0, 0}, {2052, 0, 0}},
	}
	only := map[Scene]bool{}
	for _, name := range strings.Split(os.Getenv("DXH_VARIETY_SCENES"), ",") {
		if sc, ok := Alias(strings.TrimSpace(name)); ok {
			only[sc] = true
		}
	}
	an := proseAnchor(160, 1, 46)
	for _, sc := range astroAScenes {
		if len(only) > 0 && !only[sc] {
			continue
		}
		var lines []*image.RGBA
		for _, seed := range varietySeeds {
			var shots []*image.RGBA
			for _, m := range moments[sc] {
				mo := Motion{Pos: m.pos, Vel: m.vel, Seed: seed}
				if m.event > 0 {
					mo.Event, mo.EventPos = pixelEventTicks-4, m.event-1
				}
				shots = append(shots, canvasPNG(astroAFrame(&mo, sc, 160, 48, an)))
			}
			lines = append(lines, stack(shots, 6, true))
		}
		writePNG(t, dir+"/moments_"+string(sc)+".png", stack(lines, 0, false))
	}
	_ = math.Pi
}
