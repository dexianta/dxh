package pixel

import (
	"image"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// mitPosAt is the distance typed that puts a fresh clock (no drift) at phase u of life 0.
func mitPosAt(u float64) float64 {
	pos := (u - mitStart) * mitCycleDots
	if pos < 0 {
		pos += mitCycleDots
	}
	return pos
}

// mitTUIAnchor is the open column beside the prose on a 184×44 terminal.
func mitTUIAnchor() spaceAnchor { return proseAnchor(184, 2, 39) }

// mitCardsAnchor is the open column on a 160×40 terminal below the Sessions box and tip card.
func mitCardsAnchor() spaceAnchor {
	return NewAnchor(271, 92, 42.75, 9*4, 36*4, 8, 36*4)
}

// TestMitosisStrips writes time strips of the whole cycle and of Enter, at gallery size and in
// the TUI's right-hand column:
//
//	DXH_BIO_STRIP=/tmp/bio-mitosis go test ./internal/pixel -run TestMitosisStrips
func TestMitosisStrips(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	phases := []float64{0.03, 0.12, 0.2, 0.25, 0.3, 0.345, 0.37, 0.4, 0.43, 0.5, 0.59, 0.62, 0.66, 0.7, 0.74, 0.78, 0.82, 0.85, 0.9, 0.96}
	if s := os.Getenv("DXH_BIO_PHASES"); s != "" {
		phases = nil
		for _, f := range strings.Split(s, ",") {
			if u, err := strconv.ParseFloat(f, 64); err == nil {
				phases = append(phases, u)
			}
		}
	}
	sizes := []struct {
		name       string
		cols, rows int
		an         spaceAnchor
	}{
		{"gallery", 120, 40, CenteredAnchor(120, 40)},
		{"tui", 184, 44, mitTUIAnchor()},
		{"cards", 160, 40, mitCardsAnchor()},
	}
	for _, sz := range sizes {
		var shots []*image.RGBA
		for _, u := range phases {
			c := newDotCanvas(sz.cols*2, sz.rows*4)
			drawMitosisField(c, sz.an, ambientState{pos: mitPosAt(u)})
			shots = append(shots, canvasPNG(c))
			if os.Getenv("DXH_BIO_SINGLE") != "" {
				img := shots[len(shots)-1]
				var out image.Image = img
				if sz.name != "gallery" { // just the open column beside the prose
					b := img.Bounds()
					out = img.SubImage(image.Rect(b.Dx()*58/100, 0, b.Dx(), b.Dy()))
				}
				writePNG(t, dir+"/mitosis_"+sz.name+"_u"+strconv.FormatFloat(u, 'f', 3, 64)+".png", out)
			}
		}
		for row := 0; row*4 < len(shots); row++ {
			end := min(len(shots), row*4+4)
			writePNG(t, dir+"/mitosis_"+sz.name+"_cycle"+string(rune('a'+row))+".png", stack(shots[row*4:end], 6, true))
		}
		// Enter, tick by tick, on the spindle (metaphase) and in interphase.
		for _, ev := range []struct {
			name string
			u    float64
		}{{"flux", 0.5}, {"spot", 0.1}} {
			var shots []*image.RGBA
			for age := 0; age < pixelEventTicks; age += 3 {
				c := newDotCanvas(sz.cols*2, sz.rows*4)
				p := mitPosAt(ev.u)
				drawMitosisField(c, sz.an, ambientState{pos: p + float64(age)*1.5, event: pixelEventTicks - age, eventPos: p})
				shots = append(shots, canvasPNG(c))
			}
			writePNG(t, dir+"/mitosis_"+sz.name+"_enter_"+ev.name+".png", stack(shots, 6, true))
		}
	}
}

// Every phase has its own readout, in order, short enough for the HUD.
func TestMitosisReadoutTellsTheCycle(t *testing.T) {
	want := []struct {
		u      float64
		prefix string
	}{
		{0.03, "interphase · G1"}, {0.1, "S phase"}, {0.18, "G2"}, {0.28, "prophase"},
		{0.4, "prometaphase · "}, {0.5, "metaphase"}, {0.6, "anaphase"}, {0.7, "telophase"},
		{0.77, "cytokinesis · furrow "}, {0.82, "cytokinesis · midbody"}, {0.845, "abscission"}, {0.95, "G1 · two daughter"},
	}
	for _, w := range want {
		got := mitosisReadout(ambientState{pos: mitPosAt(w.u)})
		if !strings.HasPrefix(got, w.prefix) {
			t.Fatalf("u=%.3f: readout %q, want %q…", w.u, got, w.prefix)
		}
	}
	for u := 0.0; u < 1; u += 0.002 {
		got := mitosisReadout(ambientState{pos: mitPosAt(u)})
		if n := utf8.RuneCountInString(got); n == 0 || n > 29 {
			t.Fatalf("u=%.3f: readout %q is %d characters", u, got, n)
		}
	}
	if got := mitosisReadout(ambientState{pos: mitPosAt(0.39)}); !strings.HasSuffix(got, "/16 attached") {
		t.Fatalf("prometaphase: %q", got)
	}
	if got := mitosisReadout(ambientState{pos: mitPosAt(0.5), event: 10, eventPos: mitPosAt(0.5)}); got != "photoactivation · flux" {
		t.Fatalf("Enter on the spindle: %q", got)
	}
	if got := mitosisReadout(ambientState{pos: mitPosAt(0.1), event: 10, eventPos: mitPosAt(0.1)}); got != "photoactivated tubulin" {
		t.Fatalf("Enter in interphase: %q", got)
	}
}

// mitFlips is the share of the lit cells whose ink or colour differs between two frames.
func mitFlips(a, b []Cell) float64 {
	lit, flips := 0.0, 0.0
	for j := range a {
		if a[j].Bits != 0 || b[j].Bits != 0 {
			lit++
			if a[j].Ink != b[j].Ink || a[j].Mat != b[j].Mat {
				flips++
			}
		}
	}
	return flips / math.Max(1, lit)
}

// The cell divides calmly: at rest, typing steadily and flat out, over a whole cycle and across
// the seam into the next one, no tick changes more than a modest share of the picture, and on
// average very little does; the chromosomes never jump.
func TestMitosisMovesCalmlyAndSmoothly(t *testing.T) {
	an := mitTUIAnchor()
	for _, tc := range []struct {
		vel, worst, mean, jump float64
		seed                   uint32
	}{{0, 0.15, 0.04, 0.6, 0}, {2, 0.25, 0.09, 1.8, 0}, {MaxVel, 0.3, 0.11, 2.6, 0},
		{2, 0.25, 0.09, 1.8, replaySeed}, {MaxVel, 0.3, 0.11, 2.6, 0xC0FFEE}} {
		mo := Motion{Pos: 600, Seed: tc.seed}
		prev, _ := mo.Frame(SceneMitosis, 184, 44, an, nil)
		v := mitFrame(newDotCanvas(368, 176), an)
		ticks := int(mitCycleDots/(tc.vel+warpIdleDrift*mitIdleRate)) + 20
		sum, worst, worstU, jump, jumpU, jumpJ := 0.0, 0.0, 0.0, 0.0, 0.0, 0
		for k := 0; k < ticks; k++ {
			u0, n0 := mitClock(mo.Pos, mo.Drift)
			T0 := mitClockT(mo.Pos, mo.Drift)
			mo.Vel = tc.vel
			mo.Step(SceneMitosis, true)
			cells, _ := mo.Frame(SceneMitosis, 184, 44, an, nil)
			share := mitFlips(prev, cells)
			sum += share
			if share > worst {
				worst, worstU = share, u0
			}
			prev = cells
			// How far the chromatids' centromeres move in a tick (in dots).
			u1, n1 := mitClock(mo.Pos, mo.Drift)
			if n0 == n1 && u0 > mitProphase && u1 < 0.8 {
				l := mitLifeAt(n0, v.base, mo.Seed)
				a := mitChromatids(l, 0, 0.52, u0, T0)
				b := mitChromatids(l, 0, 0.52, u1, mitClockT(mo.Pos, mo.Drift))
				for j := range a {
					d := math.Hypot((b[j].cen[0]-a[j].cen[0])*mitStretch, b[j].cen[1]-a[j].cen[1]) * v.r
					if d > jump {
						jump, jumpU, jumpJ = d, u0, j
					}
				}
			}
		}
		mean := sum / float64(ticks)
		if worst > tc.worst || mean > tc.mean {
			t.Fatalf("vel %.1f: %.0f%% of the cells change in the worst tick (u=%.3f; want ≤ %.0f%%), %.1f%% on average (want ≤ %.0f%%)",
				tc.vel, worst*100, worstU, tc.worst*100, mean*100, tc.mean*100)
		}
		if jump > tc.jump {
			t.Fatalf("vel %.1f: chromatid %d moved %.2f dots in one tick at u=%.3f (want ≤ %.1f)", tc.vel, jumpJ, jump, jumpU, tc.jump)
		}
	}
}

// The loop is seamless: the last frame of one life and the first of the next are the same
// picture, give or take a tick's worth of motion.
func TestMitosisLoopsSeamlessly(t *testing.T) {
	an := CenteredAnchor(120, 40)
	for _, seed := range varietySeeds {
		for _, life := range []float64{1, 2, 3, 7} {
			pos := (life-mitStart)*mitCycleDots - 0.3
			end, _ := (&Motion{Pos: pos, Seed: seed}).Frame(SceneMitosis, 120, 40, an, nil)
			start, _ := (&Motion{Pos: pos + 0.6, Seed: seed}).Frame(SceneMitosis, 120, 40, an, nil)
			if share := mitFlips(end, start); share > 0.08 {
				t.Fatalf("seed %#x life %.0f: %.0f%% of the cells change across the seam", seed, life, share*100)
			}
		}
	}
}

// Enter is worth pressing in every phase: the photoactivated mark lights a visible patch of
// white or bright green dots that weren't there.
func TestMitosisEnterIsVisibleInEveryPhase(t *testing.T) {
	an := mitTUIAnchor()
	for _, seed := range varietySeeds {
		for u := 0.0; u < 1; u += 0.05 {
			mitEnterIsVisible(t, an, seed, u)
		}
	}
}

func mitEnterIsVisible(t *testing.T, an spaceAnchor, seed uint32, u float64) {
	p := mitPosAt(u)
	for _, age := range []int{1, 8} {
		st := ambientState{pos: p + float64(age), eventPos: p, seed: seed}
		plain := newDotCanvas(368, 176)
		drawMitosisField(plain, an, st)
		st.event = pixelEventTicks - age
		lit := newDotCanvas(368, 176)
		drawMitosisField(lit, an, st)
		added := 0
		for i := range lit.ink {
			if lit.ink[i] >= inkNear && (lit.mat[i] == matFlash || lit.mat[i] == matMitTubule) &&
				(lit.ink[i] != plain.ink[i] || lit.mat[i] != plain.mat[i]) {
				added++
			}
		}
		if added < 25 {
			t.Fatalf("seed %#x u=%.2f age %d: Enter added only %d bright dots", seed, u, age, added)
		}
	}
}

// The scene opens on something to look at, wherever the anchor is, and every material has a
// colour.
func TestMitosisOpensAndHasColours(t *testing.T) {
	for m := matMitDNADim; m <= matMitActin; m++ {
		if h, ok := MatHex(m); !ok || h == "" {
			t.Fatalf("material %d has no colour", m)
		}
	}
	var mo Motion
	cells, _ := mo.Frame(SceneMitosis, 100, 30, proseAnchor(100, 2, 25), nil)
	lit := 0
	for _, c := range cells {
		if c.Bits != 0 {
			lit++
		}
	}
	if lit < 150 {
		t.Fatalf("narrow terminal: only %d lit cells", lit)
	}
	if !strings.Contains(mitosisToast, "Enter") {
		t.Fatal("the toast must say what Enter does")
	}
}
