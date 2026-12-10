package pixel

import (
	"fmt"
	"image"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

type atpShotSize struct {
	name       string
	cols, rows int
	an         spaceAnchor
	crop       [2]int // columns shown
}

func atpShotSizes() []atpShotSize {
	return []atpShotSize{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 40), [2]int{112, 184}},
		{"narrow", 100, 30, proseAnchor(100, 2, 27), [2]int{0, 100}},
	}
}

func atpShot(sz atpShotSize, s *atpBio, st ambientState) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	s.draw(c, sz.an, st, 0)
	return dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestATPStrip renders the atp scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/mol-atp go test ./internal/pixel -run TestATPStrip
//
// a still and a 3× crop of the head and the ring, a full turn of the rotor frame by frame,
// idle then typing, and Enter's surge — at gallery size, in the TUI's right-hand column, and
// on a narrow terminal.
func TestATPStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range atpShotSizes() {
		var s atpBio
		still := atpShot(sz, &s, ambientState{pos: 120, drift: 40})
		writePNG(t, dir+"/atp_still_"+sz.name+".png", still)
		b := still.Bounds()
		w := b.Dx() / 8
		zoom := dnaCropCells(still, w/2-18, w/2+18, 0, sz.rows*3/5)
		writePNG(t, dir+"/atp_zoom_"+sz.name+".png", dnaUpscale(zoom, 3))
		low := dnaCropCells(still, w/2-18, w/2+18, sz.rows*11/20, sz.rows)
		writePNG(t, dir+"/atp_zoomlow_"+sz.name+".png", dnaUpscale(low, 3))
		g := atpFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		_, my := g.screen(0, 0)
		r0 := int(my)/4 - 5
		mem := dnaCropCells(still, 0, 24, r0, r0+9)
		writePNG(t, dir+"/atp_membrane_"+sz.name+".png", dnaUpscale(mem, 3))

		per := 4
		if sz.name == "column" {
			per = 6
		}
		// One proton's step, frame by frame (the ring repeats every step): the proton
		// climbing a's entry channel, the ring turning 45°, the last one leaving.
		var turn []*image.RGBA
		for i := 0; i < 16; i++ {
			p := 3.2 + float64(i)/10
			img := atpShot(sz, &s, ambientState{pos: p / atpTypeRate, drift: 0})
			w := img.Bounds().Dx() / 8
			turn = append(turn, dnaUpscale(dnaCropCells(img, w/2-4, w/2+22, sz.rows/2-2, sz.rows-6), 2))
		}
		writePNG(t, dir+"/atp_turn_"+sz.name+".png", dnaGrid(turn, 8))
		// A full turn of the rotor: eight protons, three ATP, a frame every third of a proton.
		var full []*image.RGBA
		for i := 0; i < 24; i++ {
			p := 0.1 + float64(i)/3
			full = append(full, atpShot(sz, &s, ambientState{pos: p / atpTypeRate}))
		}
		writePNG(t, dir+"/atp_fullturn_"+sz.name+".png", dnaGrid(full, 8))

		var idle []*image.RGBA
		mo := Motion{Pos: 100}
		for i := 0; i < 8; i++ {
			for k := 0; k < 12; k++ {
				if i >= 4 {
					mo.Key(false)
				}
				mo.Step(SceneATP, true)
			}
			idle = append(idle, atpShot(sz, &mo.bio.atp, mo.state(SceneATP)))
		}
		writePNG(t, dir+"/atp_motion_"+sz.name+".png", dnaGrid(idle, per))

		var ev []*image.RGBA
		mo = Motion{Pos: 100}
		for i := 0; i < 10; i++ {
			mo.Step(SceneATP, true)
		}
		mo.Send(SceneATP, true)
		for age := 0; age <= atpSurgeShow; age++ {
			if age%6 == 0 {
				ev = append(ev, atpShot(sz, &mo.bio.atp, mo.state(SceneATP)))
			}
			mo.Step(SceneATP, true)
		}
		writePNG(t, dir+"/atp_enter_"+sz.name+".png", dnaGrid(ev, per))
	}
}

// TestATPOne writes one still per size at protons DXH_ATP_P (and surge age DXH_BIO_AGE).
func TestATPOne(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" || os.Getenv("DXH_ATP_P") == "" {
		t.Skip("set DXH_BIO_STRIP and DXH_ATP_P")
	}
	p, _ := strconv.ParseFloat(os.Getenv("DXH_ATP_P"), 64)
	for _, sz := range atpShotSizes() {
		var s atpBio
		st := ambientState{pos: p / atpTypeRate}
		if a := os.Getenv("DXH_BIO_AGE"); a != "" {
			s.send(st, 0)
			n, _ := strconv.Atoi(a)
			for i := 0; i < n; i++ {
				s.advance(st, i)
			}
		}
		img := atpShot(sz, &s, st)
		writePNG(t, dir+"/atp_one_"+sz.name+".png", img)
		w := img.Bounds().Dx() / 8
		writePNG(t, dir+"/atp_onezoom_"+sz.name+".png", dnaUpscale(dnaCropCells(img, w/2-16, w/2+16, sz.rows/2-10, sz.rows/2+12), 3))
	}
}

// draw is a pure function of the scene's state: two draws give the same frame.
func TestATPDrawIsPure(t *testing.T) {
	var mo Motion
	for i := 0; i < 30; i++ {
		mo.Key(false)
		mo.Step(SceneATP, true)
	}
	mo.Send(SceneATP, true)
	for i := 0; i < 10; i++ {
		mo.Step(SceneATP, true)
	}
	for _, sz := range atpShotSizes() {
		a, _ := mo.Frame(SceneATP, sz.cols, sz.rows, sz.an, nil)
		b, _ := mo.Frame(SceneATP, sz.cols, sz.rows, sz.an, nil)
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("%s: frame changed without a tick at cell %d", sz.name, i)
			}
		}
	}
}

// atpRimDot is where c-subunit k's outer face lands on screen, and its depth.
func atpRimDot(g atpGeom, theta float64, k int) (x, y, z float64) {
	p := g.view(atpCyl(atpCAz(theta, k), atpRingOut+atpHelixOut, 0))
	x, y = g.screen(p.x, p.y)
	return x, y, p.z
}

// F1 stands in the matrix above the membrane, Fo in it; and, making ATP, the rotor turns the
// opposite way to Noji's hydrolysing F1 (anticlockwise seen from the membrane side): seen
// from the matrix side — from above, as here — anticlockwise, its near face moving right.
func TestATPOrientationAndSense(t *testing.T) {
	for _, sz := range atpShotSizes() {
		g := atpFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		_, headY := g.screen(0, g.view(av3{0, atpHeadY, 0}).y)
		_, memY := g.screen(0, 0)
		if headY >= memY-20 {
			t.Fatalf("%s: the head (y %.0f) should stand well above the membrane (y %.0f)", sz.name, headY, memY)
		}
		for _, p := range []float64{0, 0.3, 3.7, 1234.5} {
			th0 := atpRotor(p, atpDwellMax)
			th1 := atpRotor(p+0.05, atpDwellMax)
			for k := 0; k < atpC; k++ {
				x0, _, z0 := atpRimDot(g, th0, k)
				x1, _, _ := atpRimDot(g, th1, k)
				if z0 > float64(0.8*(atpRingOut+atpHelixOut)) && x1 <= x0 {
					t.Fatalf("%s p %.2f: near face of subunit %d moves %.2f dots — not anticlockwise from above", sz.name, p, k, x1-x0)
				}
			}
		}
		// The stator stands on the right, beside the ring and the head, not in front.
		sx, _ := g.screen(atpCyl(atpStatorAz, 60, 90).x, 0)
		hx, _ := g.screen(atpHeadOut, 0)
		if sx < hx-2 {
			t.Fatalf("%s: the peripheral stalk (x %.0f) should clear the head (x %.0f)", sz.name, sx, hx)
		}
	}
}

// c8: eight protons a turn, one c-subunit step each, three ATP a turn (8/3 ≈ 2.7 H⁺ per ATP);
// the ring rests with a subunit at each of a's half-channels; each proton rides c-1 steps.
func TestATPStoichiometry(t *testing.T) {
	if atpC != 8 || math.Abs(atpHPerATP-8.0/3) > 1e-12 {
		t.Fatalf("c%d, %.3f H⁺/ATP", atpC, atpHPerATP)
	}
	for _, p := range []float64{0, 0.37, 5.5, 1e3 + 0.2, 7e6 + 0.81} {
		a, b := atpRotor(p, 0.5), atpRotor(p+atpC, 0.5)
		if d := math.Abs(math.Remainder(a-b, 2*math.Pi)); d > 1e-6 {
			t.Fatalf("p %.2f: a turn takes %d protons, off by %.2g rad", p, atpC, d)
		}
		if n := atpCount(p+3*atpC) - atpCount(p); n != 9 {
			t.Fatalf("p %.2f: %d ATP in three turns, want 9", p, n)
		}
	}
	for n := 0; n < 40; n++ {
		p := float64(n)
		for _, dw := range []float64{atpDwellMin, atpDwellMax} {
			th := atpRotor(p, dw)
			if d := math.Abs(math.Remainder(th-p*atpCStep, 2*math.Pi)); d > 1e-6 {
				t.Fatalf("p %d: rotor %.3f, want %d whole steps", n, th, n)
			}
		}
		entry, exit := 0, 0
		th := atpRotor(p, 0.5)
		for k := 0; k < atpC; k++ {
			rel := math.Remainder(atpCAz(th, k)-atpStatorAz, 2*math.Pi)
			lap := atpCLap(p, k)
			switch {
			case math.Abs(rel-atpCStep/2) < 1e-6:
				entry++
				if math.Abs(lap) > 1e-9 {
					t.Fatalf("p %d: the subunit at the entry channel is at lap %.2f", n, lap)
				}
			case math.Abs(rel+atpCStep/2) < 1e-6:
				exit++
				if math.Abs(lap-(atpC-1)) > 1e-9 {
					t.Fatalf("p %d: the subunit at the exit channel is at lap %.2f", n, lap)
				}
			}
		}
		if entry != 1 || exit != 1 {
			t.Fatalf("p %d: %d subunits at the entry channel, %d at the exit", n, entry, exit)
		}
	}
	// The rotor never runs backwards.
	prev := atpRotor(0, atpDwellMax)
	for s := 1; s < 2000; s++ {
		th := atpRotor(float64(s)*0.01, atpDwellMax)
		if math.Remainder(th-prev, 2*math.Pi) < -1e-12 {
			t.Fatalf("rotor ran backwards at p %.2f", float64(s)*0.01)
		}
		prev = th
	}
}

// Boyer's binding change: the three β sites are always in three different states — open,
// loose, tight — and each passes through them in that order, letting an ATP go as it opens.
func TestATPBindingChange(t *testing.T) {
	for s := 0; s < 4000; s++ {
		p := float64(s) * 0.013
		seen := [3]bool{}
		for i := 0; i < 3; i++ {
			q := atpBetaPhase(p, i)
			seen[int(q)] = true
			// Order: a little later, it has moved on (or wrapped from tight to open).
			q2 := atpBetaPhase(p+0.01, i)
			if q2 < q && !(q > 2.9 && q2 < 0.1) {
				t.Fatalf("p %.3f β%d: phase %.3f → %.3f runs backwards", p, i, q, q2)
			}
			if q2 < q && atpReleaseAge(p+0.01, i) > 0.05 {
				t.Fatalf("p %.3f β%d: opened without releasing", p, i)
			}
		}
		if !seen[0] || !seen[1] || !seen[2] {
			t.Fatalf("p %.3f: β states %v, want one each of open, loose, tight", p, seen)
		}
	}
}

// The readout is short and alive at any clock.
func TestATPReadout(t *testing.T) {
	for _, mo := range []Motion{{}, {Pos: 300, Drift: 30}, {Pos: 2e6, Drift: 5e5}, {Pos: 7e7}, {Pos: 4e9}} {
		got := mo.Readout(SceneATP, nil)
		if n := len([]rune(got)); n == 0 || n > 28 || strings.Contains(got, "NaN") {
			t.Fatalf("readout %q (%d runes)", got, n)
		}
	}
	mo := Motion{Pos: 3000}
	if got, want := mo.Readout(SceneATP, nil), fmt.Sprintf("%d ATP · 2.7 H⁺/ATP", atpCount(3000*atpTypeRate)); got != want {
		t.Fatalf("readout %q", got)
	}
	mo.Send(SceneATP, true)
	if got := mo.Readout(SceneATP, nil); !strings.HasPrefix(got, "H⁺ surge · ") {
		t.Fatalf("readout in a surge %q", got)
	}
	if atpThousands(1204) != "1,204" || atpThousands(999) != "999" || atpThousands(1234567) != "1,234,567" {
		t.Fatalf("thousands")
	}
	if !strings.Contains(atpToast, "Enter") {
		t.Fatalf("toast %q", atpToast)
	}
}

// Enter's surge drives a turn's worth of extra protons through — three more ATP — floods
// the intermembrane space, and keeps them when it's over (nothing jumps back).
func TestATPEnterSurge(t *testing.T) {
	run := func(send bool) (Motion, []float64) {
		mo := Motion{Pos: 500, Drift: 20}
		var ps []float64
		for i := 0; i < 120; i++ {
			if send && i == 5 {
				mo.Send(SceneATP, true)
			} else if i == 5 {
				mo.Vel = math.Max(mo.Vel, pixelSendBoost) // the same boost, no surge
			}
			mo.Step(SceneATP, true)
			ps = append(ps, atpP(mo.state(SceneATP), &mo.bio.atp))
		}
		return mo, ps
	}
	_, calm := run(false)
	mo, surge := run(true)
	if d := surge[len(surge)-1] - calm[len(calm)-1]; math.Abs(d-atpSurgeProtons) > 1e-6 {
		t.Fatalf("surge added %.2f protons, want %.0f", d, atpSurgeProtons)
	}
	peak := 0.0
	for i := 1; i < len(surge); i++ {
		if surge[i] < surge[i-1] {
			t.Fatalf("protons ran backwards at tick %d", i)
		}
		peak = math.Max(peak, surge[i]-surge[i-1])
	}
	// Fast but not a blur: at most ~a third of a proton step a tick, a few dots at the rim.
	g := atpFrame(newDotCanvas(368, 176), proseAnchor(184, 2, 40))
	x0, _, _ := atpRimDot(g, -atpStatorAz-atpCStep/2, 0) // the subunit facing us
	x1, _, _ := atpRimDot(g, -atpStatorAz-atpCStep/2+float64(peak*atpCStep), 0)
	t.Logf("surge: peak %.2f protons a tick, %.1f dots at the rim (column)", peak, x1-x0)
	if peak > 0.26 || x1-x0 > 4.4 {
		t.Fatalf("surge peaks at %.2f protons, %.1f dots a tick", peak, x1-x0)
	}
	if mo.bio.atp.on {
		t.Fatalf("the surge should be over")
	}
	for _, seed := range varietySeeds {
		atpSurgeLooks(t, seed)
	}
}

// atpSurgeLooks checks a surge at one variety seed: calm enough, and clearly a flood.
func atpSurgeLooks(t *testing.T, seed uint32) {
	// Whatever the surge's pace, it drives exactly eight more protons through, and what is
	// shown (the rotor's protons, the ATP count) never runs back: not as Enter's boost lands
	// from rest, nor under bursts of typing.
	for start := 0; start < 50; start++ {
		mo := Motion{Pos: float64(start) * 37.1, Drift: float64(start) * 1.37, Seed: seed}
		calm := mo
		prev := atpShown(mo.state(SceneATP), &mo.bio.atp)
		check := func(what string) {
			p := atpShown(mo.state(SceneATP), &mo.bio.atp)
			if p < prev || atpCount(p) < atpCount(prev) {
				t.Fatalf("seed %#x start %d: %s took the protons shown back from %.4f to %.4f", seed, start, what, prev, p)
			}
			prev = p
		}
		for i := 0; i < 130; i++ {
			if i == 10 {
				mo.Send(SceneATP, true)
				calm.Vel = math.Max(calm.Vel, pixelSendBoost)
				check("Enter")
			}
			if i > 100 && i%3 == 0 {
				mo.Key(false)
				calm.Key(false)
				check("a key")
			}
			mo.Step(SceneATP, true)
			calm.Step(SceneATP, true)
			check("a tick")
		}
		if d := atpP(mo.state(SceneATP), &mo.bio.atp) - atpP(calm.state(SceneATP), &calm.bio.atp); math.Abs(d-atpSurgeProtons) > 1e-6 {
			t.Fatalf("seed %#x start %d: the surge added %.3f protons", seed, start, d)
		}
	}
	an := CenteredAnchor(120, 40)
	// How much of the picture changes a tick while it surges (in the TUI's column).
	sm := Motion{Pos: 500, Drift: 20, Seed: seed}
	sm.Send(SceneATP, true)
	an184 := proseAnchor(184, 2, 40)
	prev, _ := sm.Frame(SceneATP, 184, 44, an184, nil)
	var worstFlip float64
	for i := 0; i < atpSurgeShow; i++ {
		sm.Step(SceneATP, true)
		cells, _ := sm.Frame(SceneATP, 184, 44, an184, nil)
		var tl, tf float64
		for j := range cells {
			if cells[j].Bits != 0 || prev[j].Bits != 0 {
				tl++
				if cells[j] != prev[j] {
					tf++
				}
			}
		}
		worstFlip = math.Max(worstFlip, tf/tl)
		prev = cells
	}
	t.Logf("seed %#x surge: at worst %.0f%% of lit cells change in a tick", seed, worstFlip*100)
	if worstFlip > 0.25 {
		t.Fatalf("seed %#x surge strobes: %.0f%% of lit cells change in a tick", seed, worstFlip*100)
	}
	// Mid-surge, many more protons crowd the intermembrane space than at rest.
	count := func(mo Motion) (n int) {
		cells, _ := mo.Frame(SceneATP, 120, 40, an, nil)
		for _, c := range cells {
			if c.Bits != 0 && c.Mat == matATPProton {
				n++
			}
		}
		return n
	}
	rest := Motion{Pos: 500, Drift: 20, Seed: seed}
	mid := Motion{Pos: 500, Drift: 20, Seed: seed}
	mid.Send(SceneATP, true)
	for i := 0; i < 20; i++ {
		mid.Step(SceneATP, true)
	}
	if a, b := count(rest), count(mid); b < a*3/2 {
		t.Fatalf("seed %#x surge: %d proton cells, at rest %d", seed, b, a)
	}
}

// More protons below the membrane (the intermembrane space) than above it (the matrix).
func TestATPGradient(t *testing.T) {
	c := newDotCanvas(240, 160)
	an := CenteredAnchor(120, 40)
	var s atpBio
	s.draw(c, an, ambientState{pos: 300, drift: 30}, 0)
	g := atpFrame(c, an)
	_, memTop := g.screen(0, float64(atpMem*g.cp)+float64(atpMemBack*g.sp))
	_, memBot := g.screen(0, -atpMem)
	var above, below float64
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			if c.at(x, y) == inkFar && c.matAt(x, y) == matATPProton {
				if float64(y) < memTop {
					above++
				} else if float64(y) > memBot {
					below++
				}
			}
		}
	}
	above /= memTop
	below /= float64(c.h) - memBot
	if below < 3*above {
		t.Fatalf("proton density: %.2f a row below, %.2f above", below, above)
	}
}

// Calm and smooth: at rest the ring creeps a proton at a time; typing drives it round
// visibly but without strobing. Measured over whole proton steps, at the peak.
func TestATPMovesCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range atpShotSizes() {
		g := atpFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		for _, tc := range []struct {
			vel, maxMove, maxFlip, maxPeak float64
		}{{0, 0.8, 0.075, 0.14}, {MaxVel, 2.7, 0.21, 0.25}} {
			for si, start := range []float64{0, 777, 5e4, 0, 777, 5e4} {
				mo := Motion{Pos: start, Seed: varietySeeds[min(si/3*2, len(varietySeeds)-1)]} // seed 0, then a varied one
				for i := 0; i < 20; i++ {
					mo.Vel = tc.vel
					mo.Step(SceneATP, true)
				}
				prev, _ := mo.Frame(SceneATP, sz.cols, sz.rows, sz.an, nil)
				var flips, lit, worst, peak float64
				p0 := atpP(mo.state(SceneATP), &mo.bio.atp)
				for k := 0; k < 120; k++ {
					st0 := mo.state(SceneATP)
					th0 := atpRotor(atpShown(st0, &mo.bio.atp), atpDwell(st0.energy(), 0))
					mo.Vel = tc.vel
					mo.Step(SceneATP, true)
					st1 := mo.state(SceneATP)
					th1 := atpRotor(atpShown(st1, &mo.bio.atp), atpDwell(st1.energy(), 0))
					for j := 0; j < atpC; j++ {
						x0, y0, _ := atpRimDot(g, th0, j)
						x1, y1, _ := atpRimDot(g, th1, j)
						worst = math.Max(worst, math.Hypot(x1-x0, y1-y0))
					}
					cells, _ := mo.Frame(SceneATP, sz.cols, sz.rows, sz.an, nil)
					var tl, tf float64
					for j := range cells {
						if cells[j].Bits != 0 || prev[j].Bits != 0 {
							tl++
							if cells[j] != prev[j] {
								tf++
							}
						}
					}
					lit, flips, peak = lit+tl, flips+tf, math.Max(peak, tf/tl)
					prev = cells
				}
				steps := atpP(mo.state(SceneATP), &mo.bio.atp) - p0
				if steps < 1 {
					t.Errorf("%s vel %.1f: only %.2f protons in 120 ticks", sz.name, tc.vel, steps)
				}
				if worst > tc.maxMove {
					t.Errorf("%s vel %.1f: the ring moves %.2f dots a tick, want at most %.1f", sz.name, tc.vel, worst, tc.maxMove)
				}
				if share := flips / lit; share > tc.maxFlip {
					t.Errorf("%s vel %.1f: %.0f%% of lit cells change every tick", sz.name, tc.vel, share*100)
				}
				if peak > tc.maxPeak {
					t.Errorf("%s vel %.1f: at worst %.0f%% of lit cells change in a tick", sz.name, tc.vel, peak*100)
				}
				if start == 0 {
					t.Logf("seed %#x %s vel %.1f: %.2f dots/tick at the rim, %.1f%% cells change (peak %.1f%%), %.1f protons in 120 ticks", mo.Seed, sz.name, tc.vel, worst, flips/lit*100, peak*100, steps)
				}
			}
		}
	}
}

// TestATPLongReplay writes a long atp replay — typing in bursts, Enter now and then — to
// compare the wasm build with native byte for byte (the shared replay is only 70 ticks):
//
//	DXH_ATP_REPLAY=/tmp/atp-native.bin go test ./internal/pixel -run TestATPLongReplay
func TestATPLongReplay(t *testing.T) {
	path := os.Getenv("DXH_ATP_REPLAY")
	if path == "" {
		t.Skip("set DXH_ATP_REPLAY=<file>")
	}
	var b []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 900; s++ {
			if s%60 < 35 {
				mo.Key(false)
				if s%3 == 0 {
					mo.Key(s%9 == 0)
				}
			}
			if s%137 == 40 {
				mo.Send(SceneATP, true)
			}
			mo.Step(SceneATP, true)
			cells, _ := mo.Frame(SceneATP, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(SceneATP, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkATPFrame(b *testing.B) {
	mo := Motion{Pos: 300, Drift: 30, Vel: 2}
	mo.Send(SceneATP, true)
	for i := 0; i < 10; i++ {
		mo.Step(SceneATP, true)
	}
	an := proseAnchor(184, 2, 40)
	for i := 0; i < b.N; i++ {
		mo.Frame(SceneATP, 184, 44, an, nil)
	}
}

func BenchmarkATPFrameCentred(b *testing.B) {
	mo := Motion{Pos: 300, Drift: 30, Vel: 2}
	mo.Send(SceneATP, true)
	for i := 0; i < 20; i++ {
		mo.Step(SceneATP, true)
	}
	an := CenteredAnchor(184, 44)
	for i := 0; i < b.N; i++ {
		mo.Frame(SceneATP, 184, 44, an, nil)
	}
}

// The first frame (cold buffers) and a steady one, at 184×44 mid-surge.
func TestATPFrameTime(t *testing.T) {
	if os.Getenv("DXH_ATP_PERF") == "" {
		t.Skip("set DXH_ATP_PERF=1")
	}
	for _, an := range []spaceAnchor{proseAnchor(184, 2, 40), CenteredAnchor(184, 44)} {
		mo := Motion{Pos: 300, Drift: 30}
		mo.Send(SceneATP, true)
		for i := 0; i < 20; i++ {
			mo.Step(SceneATP, true)
		}
		t0 := time.Now()
		mo.Frame(SceneATP, 184, 44, an, nil)
		first := time.Since(t0)
		t0 = time.Now()
		for i := 0; i < 50; i++ {
			mo.Frame(SceneATP, 184, 44, an, nil)
		}
		t.Logf("first frame %v, then %v a frame", first, time.Since(t0)/50)
	}
}

// molVarietyScenes are the molecular, physics and maths scenes whose details vary by seed.
var molVarietyScenes = []Scene{SceneATP, ScenePhage, SceneChromatin, SceneOrbital, SceneAntenna, SceneLorenz, SceneMandelbrot}

// At every variety seed each of these scenes opens lit, shows Enter, survives a long-running
// clock, and a varied showing really is a little different from the classic one.
func TestMolScenesHoldAtEverySeed(t *testing.T) {
	type size struct {
		cols, rows int
		an         spaceAnchor
	}
	sizes := []size{{120, 40, CenteredAnchor(120, 40)}, {184, 44, proseAnchor(184, 2, 40)}}
	lit := func(cells []Cell) (n int) {
		for _, c := range cells {
			if c.Bits != 0 {
				n++
			}
		}
		return n
	}
	same := func(a, b []Cell) bool {
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	for _, sc := range molVarietyScenes {
		for _, sz := range sizes {
			var classic [2][]Cell
			for _, seed := range varietySeeds {
				// The opening.
				mo := Motion{Seed: seed}
				open, _ := mo.Frame(sc, sz.cols, sz.rows, sz.an, nil)
				if n := lit(open); n < 200 {
					t.Fatalf("%s seed %#x %d cols: opens with %d lit cells", sc, seed, sz.cols, n)
				}
				// A while in, then Enter, beside the same showing without it.
				for mo.Tick < 60 {
					mo.Step(sc, true)
				}
				calm := Motion{Seed: seed}
				for calm.Tick < 60 {
					calm.Step(sc, true)
				}
				mo.Send(sc, true)
				calm.Vel = math.Max(calm.Vel, pixelSendBoost)
				for range 8 { // (chromatin's label flies in from above the nucleosome's view)
					mo.Step(sc, true)
					calm.Step(sc, true)
				}
				sent, _ := mo.Frame(sc, sz.cols, sz.rows, sz.an, nil)
				quiet, _ := calm.Frame(sc, sz.cols, sz.rows, sz.an, nil)
				if lit(sent) < 200 || same(sent, quiet) {
					t.Fatalf("%s seed %#x %d cols: Enter shows nothing (%d lit cells)", sc, seed, sz.cols, lit(sent))
				}
				if seed == 0 {
					classic = [2][]Cell{open, sent}
				} else if same(open, classic[0]) && same(sent, classic[1]) {
					t.Errorf("%s seed %#x %d cols: looks just like the classic showing", sc, seed, sz.cols)
				}
				// A long-running clock.
				long := Motion{Pos: 5e7, Drift: 3e6, Seed: seed}
				for range 3 {
					long.Step(sc, true)
				}
				long.Send(sc, true)
				for range 3 {
					long.Step(sc, true)
				}
				if cells, _ := long.Frame(sc, sz.cols, sz.rows, sz.an, nil); lit(cells) < 200 {
					t.Fatalf("%s seed %#x %d cols: a long-running clock draws %d lit cells", sc, seed, sz.cols, lit(cells))
				}
			}
		}
	}
}
