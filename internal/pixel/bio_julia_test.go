package pixel

import (
	"fmt"
	"image"
	"math"
	"math/cmplx"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// juState is the walk at loop time q with nothing typed: idle drift alone.
func juState(q float64) ambientState {
	return ambientState{drift: wrapModF(q-juOpenQ, 1) * juIdleLoop}
}

// juHoldState is the middle of the hold at stop k.
func juHoldState(k int) ambientState {
	for i, it := range juLoop {
		if it.hold() && it.stop == k {
			return juState(juQ(i, 0.5))
		}
	}
	panic("no hold")
}

func juFrame(cols, rows int, an spaceAnchor, st ambientState, s *juliaBio) *image.RGBA {
	c := newDotCanvas(cols*2, rows*4)
	if s == nil {
		s = &juliaBio{}
	}
	s.draw(c, an, st, 0)
	return canvasPNG(c)
}

// TestJuliaStripPNG renders the scene for looking at:
//
//	DXH_BIO_STRIP=/tmp/math-julia go test ./internal/pixel -run TestJuliaStripPNG
//
// every named set in the gallery (120×40), the TUI's column (184×44 beside the prose) and the
// narrow fallback (100×30); the whole walk; and Enter frame by frame.
func TestJuliaStripPNG(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir>")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gallery := CenteredAnchor(120, 40)
	column := proseAnchor(184, 2, 42)
	narrow := proseAnchor(100, 2, 28)
	colCrop := image.Rect(113*8, 0, 184*8, 44*16)
	var holds, cols, nar []*image.RGBA
	for k := range juStops {
		t0 := time.Now()
		holds = append(holds, juFrame(120, 40, gallery, juHoldState(k), nil))
		t.Logf("%s: %v", juStops[k].name, time.Since(t0))
		cols = append(cols, mbCropScale(juFrame(184, 44, column, juHoldState(k), nil), colCrop, 1))
		nar = append(nar, juFrame(100, 30, narrow, juHoldState(k), nil))
	}
	writePNG(t, dir+"/julia_holds.png", mbGrid(holds, 2))
	writePNG(t, dir+"/julia_holds_column.png", mbGrid(cols, 4))
	writePNG(t, dir+"/julia_holds_narrow.png", mbGrid(nar, 2))
	// The whole walk, 36 frames.
	var walk, walkCol []*image.RGBA
	for k := 0; k < 36; k++ {
		st := juState(float64(k) / 36)
		walk = append(walk, juFrame(120, 40, gallery, st, nil))
		walkCol = append(walkCol, mbCropScale(juFrame(184, 44, column, st, nil), colCrop, 1))
	}
	writePNG(t, dir+"/julia_walk_a.png", mbGrid(walk[:18], 3))
	writePNG(t, dir+"/julia_walk_b.png", mbGrid(walk[18:], 3))
	writePNG(t, dir+"/julia_walk_column.png", mbGrid(walkCol, 9))
	// Enter, frame by frame, at four holds and on a crossing.
	for _, sz := range []struct {
		name       string
		cols, rows int
		an         spaceAnchor
		crop       image.Rectangle
	}{{"gallery", 120, 40, gallery, image.Rectangle{}}, {"column", 184, 44, column, colCrop}} {
		var shots []*image.RGBA
		for _, st0 := range []ambientState{juHoldState(juRabbit), juHoldState(juSiegel), juHoldState(juDendrite), juHoldState(juAirplane), juState(juQ(11, 0.5))} {
			for _, age := range []int{0, 2, 4, 7, 10, 14, 17} {
				st := st0
				st.event = pixelEventTicks - age
				img := juFrame(sz.cols, sz.rows, sz.an, st, nil)
				if !sz.crop.Empty() {
					img = mbCropScale(img, sz.crop, 1)
				}
				shots = append(shots, img)
			}
		}
		writePNG(t, dir+"/julia_enter_"+sz.name+".png", mbGrid(shots, 7))
	}
}

// TestJuliaCropPNG writes the TUI's column (cols 113–184 of a 184×44 terminal) at twice
// size: the rabbit, the Siegel disk and the dendrite, still and mid-Enter.
func TestJuliaCropPNG(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir>")
	}
	column := proseAnchor(184, 2, 42)
	colCrop := image.Rect(113*8, 0, 184*8, 44*16)
	var shots []*image.RGBA
	for _, k := range []int{juRabbit, juSiegel, juDendrite, juCauliflower, juSanMarco, juBasilica} {
		st := juHoldState(k)
		shots = append(shots, mbCropScale(juFrame(184, 44, column, st, nil), colCrop, 1))
		st.event = pixelEventTicks - 7
		shots = append(shots, mbCropScale(juFrame(184, 44, column, st, nil), colCrop, 1))
	}
	writePNG(t, dir+"/julia_crop_a.png", mbGrid(shots[:4], 2))
	writePNG(t, dir+"/julia_crop_b.png", mbGrid(shots[4:8], 2))
	writePNG(t, dir+"/julia_crop_c.png", mbGrid(shots[8:], 2))
}

// juExtentsSlow measures K_c's support h(θ) = max x·cos θ + y·sin θ for θ = kπ/8 (of the
// region inside the equipotential G = 0.004, a hair outside K_c, so dust and filaments count).
func juExtentsSlow(cx, cy float64) [juDirs]float64 {
	const n = 440
	var h [juDirs]float64
	for i := 0; i < n; i++ {
		for j := 0; j < n/2; j++ { // K_c = −K_c: half the plane
			x0, y0 := -2.2+4.4*(float64(i)+0.5)/n, -2.2+4.4*(float64(j)+0.5)/n
			x, y := x0, y0
			g := 0.0
			for k := 1; k <= 600; k++ {
				x, y = x*x-y*y+cx, 2*x*y+cy
				if r2 := x*x + y*y; r2 > 1e12 {
					g = 0.5 * math.Log(r2) / math.Pow(2, float64(k))
					break
				}
			}
			if g > 0.004 {
				continue
			}
			for k := range h {
				h[k] = math.Max(h[k], math.Abs(x0*juDirCS[k][0]+y0*juDirCS[k][1]))
			}
		}
	}
	return h
}

// TestJuliaFitTable checks the framing table against K_c itself; DXH_JULIA_FIT=1 prints a
// fresh one.
func TestJuliaFitTable(t *testing.T) {
	if os.Getenv("DXH_JULIA_FIT") != "" {
		var b strings.Builder
		for k := 0; k < juFitN; k++ {
			at := juWalk(float64(k) / juFitN)
			e := juExtentsSlow(at.cx, at.cy)
			b.WriteString("{")
			for a := range e {
				if a > 0 {
					b.WriteString(", ")
				}
				fmt.Fprintf(&b, "%.3f", e[a])
			}
			b.WriteString("},")
			if k%2 == 1 {
				b.WriteString("\n")
			}
		}
		t.Logf("\n%s", b.String())
		return
	}
	for k := 0; k < juFitN; k += 7 {
		at := juWalk(float64(k) / juFitN)
		e := juExtentsSlow(at.cx, at.cy)
		for a := range e {
			if math.Abs(e[a]-juFitTable[k][a]) > 0.03 {
				t.Fatalf("sample %d: K_c's extents are %.3f; the table says %v", k, e, juFitTable[k])
			}
		}
	}
}

// The facts at the top of bio_julia.go, checked numerically (in plain complex arithmetic).
func TestJuliaFactsHold(t *testing.T) {
	stop := func(k int) complex128 { return complex(juStops[k].cx, juStops[k].cy) }
	f := func(z, c complex128) complex128 { return z*z + c }
	// The rabbit and the airplane are roots of c³ + 2c² + c + 1 (0 returns after 3 steps).
	for _, k := range []int{juRabbit, juAirplane} {
		c := stop(k)
		if p := c*c*c + 2*c*c + c + 1; cmplx.Abs(p) > 1e-12 {
			t.Errorf("%s: c³+2c²+c+1 = %v", juStops[k].name, p)
		}
		z := complex(0, 0)
		for i := 1; i <= 3; i++ {
			z = f(z, c)
			if i < 3 && cmplx.Abs(z) < 0.1 {
				t.Errorf("%s: 0 returns after %d steps", juStops[k].name, i)
			}
		}
		if cmplx.Abs(z) > 1e-12 {
			t.Errorf("%s: f³(0) = %v, want 0", juStops[k].name, z)
		}
	}
	// The basilica: 0 → −1 → 0.
	if c := stop(juBasilica); f(0, c) != -1 || f(-1, c) != 0 {
		t.Errorf("basilica: 0 ↦ %v ↦ %v", f(0, c), f(f(0, c), c))
	}
	// The cauliflower: ½ is fixed with multiplier 2z = 1; San Marco: −½ fixed, multiplier −1.
	for _, tc := range []struct {
		k       int
		z, mult complex128
	}{{juCauliflower, 0.5, 1}, {juSanMarco, -0.5, -1}} {
		c := stop(tc.k)
		if f(tc.z, c) != tc.z || 2*tc.z != tc.mult {
			t.Errorf("%s: f(%v) = %v", juStops[tc.k].name, tc.z, f(tc.z, c))
		}
		if ax, ay := juAlpha(real(c), imag(c)); cmplx.Abs(complex(ax, ay)-tc.z) > 1e-12 {
			t.Errorf("%s: α = %v, want %v", juStops[tc.k].name, complex(ax, ay), tc.z)
		}
	}
	// The Siegel disk: α's multiplier is e^{2πiθ}, θ the golden mean.
	c := stop(juSiegel)
	if cmplx.Abs(c-complex(-0.390540870218400, -0.586787907346969)) > 1e-12 {
		t.Errorf("siegel: c = %v", c)
	}
	ax, ay := juAlpha(real(c), imag(c))
	alpha := complex(ax, ay)
	if cmplx.Abs(f(alpha, c)-alpha) > 1e-12 {
		t.Errorf("siegel: α = %v is not fixed", alpha)
	}
	if mu := 2 * alpha; math.Abs(cmplx.Abs(mu)-1) > 1e-12 || math.Abs(wrapModF(cmplx.Phase(mu)/(2*math.Pi)-juGold, 1)) > 1e-12 {
		t.Errorf("siegel: multiplier %v, want e^{2πi·%.6f}", mu, juGold)
	}
	if math.Abs(juGold-(math.Sqrt(5)-1)/2) > 1e-15 {
		t.Errorf("juGold = %v", juGold)
	}
	// The dendrite: 0 → i → −1+i → −i → −1+i, a repelling 2-cycle (|4·z₁z₂| > 1).
	c = stop(juDendrite)
	z := complex(0, 0)
	var orbit []complex128
	for i := 0; i < 5; i++ {
		z = f(z, c)
		orbit = append(orbit, z)
	}
	want := []complex128{1i, -1 + 1i, -1i, -1 + 1i, -1i}
	for i := range want {
		if orbit[i] != want[i] {
			t.Fatalf("dendrite: orbit %v, want %v", orbit, want)
		}
	}
	if m := cmplx.Abs(4 * (-1 + 1i) * (-1i)); m <= 1 {
		t.Errorf("dendrite: the 2-cycle's multiplier is %v", m)
	}
	// The period-4 bulb the way home passes through: 0 returns after exactly four steps.
	c = complex(juBulb4x, juBulb4y)
	z = 0
	for i := 1; i <= 4; i++ {
		z = f(z, c)
		if i < 4 && cmplx.Abs(z) < 0.1 {
			t.Errorf("period-4 bulb: 0 returns after %d steps", i)
		}
	}
	if cmplx.Abs(z) > 1e-12 {
		t.Errorf("period-4 bulb: f⁴(0) = %v, want 0", z)
	}
	if d := juDynamics(juBulb4x, juBulb4y, false); d.p != 4 {
		t.Errorf("period-4 bulb: the dynamics finds period %d", d.p)
	}
	// Every named c is in M (0's orbit stays bounded), and the scene's dynamics finds the
	// cycle the facts name.
	for k := range juStops {
		d := juDynamics(juStops[k].cx, juStops[k].cy, k == juSiegel)
		if d.escaped {
			t.Errorf("%s: 0's orbit escapes", juStops[k].name)
		}
		wantP := map[int]int{juBasilica: 2, juRabbit: 3, juAirplane: 3, juCauliflower: 1, juSanMarco: 2}[k]
		if d.p != wantP {
			t.Errorf("%s: cycle of period %d, want %d", juStops[k].name, d.p, wantP)
		}
	}
	// The walk stays in M (0's orbit bounded) except on the two legs out to the dendrite
	// and back, and holds at every named set.
	outside, held := 0, map[int]bool{}
	for k := 0; k < 4000; k++ {
		at := juWalk(float64(k) / 4000)
		it := juLoop[at.item]
		if it.hold() {
			held[it.stop] = true
		}
		z := complex(0, 0)
		cc := complex(at.cx, at.cy)
		esc := false
		for i := 0; i < 3000 && !esc; i++ {
			z = z*z + cc
			esc = cmplx.Abs(z) > 2
		}
		if esc {
			outside++
			if it.hold() || (it.stop != juDendrite && juLoop[at.item-1].stop != juDendrite) {
				t.Fatalf("q=%.4f (%s): c = %v is outside M", float64(k)/4000, juStops[it.stop].name, cc)
			}
		}
	}
	if len(held) != len(juStops) {
		t.Errorf("the walk holds at %d of %d sets", len(held), len(juStops))
	}
	t.Logf("%.1f%% of the walk is outside M", float64(outside)/40)
}

// The walk is continuous: c never jumps from one tick to the next, even typing flat out.
func TestJuliaWalkIsContinuous(t *testing.T) {
	dq := MaxVel / juTypeLoop // a tick flat out
	prev := juWalk(0)
	for k := 1; k <= int(1/dq)+1; k++ {
		at := juWalk(float64(k) * dq)
		if d := math.Hypot(at.cx-prev.cx, at.cy-prev.cy); d > 0.03 {
			t.Fatalf("q=%.4f: c jumps by %.3f in a tick", float64(k)*dq, d)
		}
		prev = at
	}
}

// Drawing is a pure function of the state: drawing twice, or with a fresh scene, gives the
// same frame.
func TestJuliaDrawIsPure(t *testing.T) {
	an := CenteredAnchor(184, 44)
	for _, st := range []ambientState{juHoldState(juRabbit), juState(0.12), juState(0.9), {pos: 1234, drift: 77, event: 9}} {
		var s juliaBio
		a, b, c := newDotCanvas(368, 176), newDotCanvas(368, 176), newDotCanvas(368, 176)
		s.draw(a, an, st, 0)
		s.draw(b, an, st, 0)
		(&juliaBio{}).draw(c, an, st, 0)
		for i := range a.ink {
			if a.ink[i] != b.ink[i] || a.mat[i] != b.mat[i] || a.ink[i] != c.ink[i] || a.mat[i] != c.mat[i] {
				t.Fatalf("%+v: frames differ at dot %d", st, i)
			}
		}
	}
}

// The walk moves calmly: from one tick to the next, idle or typing flat out, only a modest
// share of the lit cells change brightness, at a hold and on the legs; and idle, hardly a
// dot shimmers (changes and changes straight back).
func TestJuliaMovesCalmlyAndSmoothly(t *testing.T) {
	an := CenteredAnchor(180, 56)
	for _, tc := range []struct {
		name  string
		vel   float64
		q     float64
		limit float64
	}{
		{"idle at the rabbit", 0, juHoldQ(juRabbit, 0.5), 0.02},
		{"idle round the cardioid", 0, juQ(1, 0.68), 0.12},
		{"idle down the real axis", 0, juQ(7, 0.41), 0.12},
		{"idle round the period-2 disc", 0, juQ(9, 0.5), 0.12},
		{"idle into the period-4 bulb", 0, juQ(13, 0.5), 0.12},
		{"idle out across the dust", 0, juQ(11, 0.3), 0.12},
		{"typing round the cardioid", MaxVel, juQ(1, 0.4), 0.3},
		{"typing into the rabbit", MaxVel, juQ(9, 0.8), 0.3},
		{"typing out to the dendrite", MaxVel, juQ(11, 0.3), 0.3},
	} {
		mo := Motion{Drift: juState(tc.q).drift}
		mo.Vel = tc.vel
		mo.Step(SceneJulia, true)
		prev, _ := mo.Frame(SceneJulia, 180, 56, an, nil)
		var flips, lit float64
		for k := 0; k < 12; k++ {
			mo.Vel = tc.vel
			mo.Step(SceneJulia, true)
			cells, _ := mo.Frame(SceneJulia, 180, 56, an, nil)
			for j := range cells {
				if cells[j].Bits != 0 || prev[j].Bits != 0 {
					lit++
					if cells[j].Ink != prev[j].Ink {
						flips++
					}
				}
			}
			prev = cells
		}
		share := flips / lit
		t.Logf("%s: %.1f%% of lit cells change a tick", tc.name, share*100)
		if share > tc.limit {
			t.Fatalf("%s: %.0f%% of lit cells change every tick", tc.name, share*100)
		}
		// Shimmer: dots that change and change straight back.
		var s juliaBio
		st := juState(tc.q)
		var fr [3]*dotCanvas
		var back, dots float64
		for k := 0; k < 10; k++ {
			fr[0], fr[1], fr[2] = fr[1], fr[2], newDotCanvas(360, 224)
			s.draw(fr[2], an, st, 0)
			st.drift += IdleDrift
			st.pos += tc.vel
			if fr[0] == nil {
				continue
			}
			for i := range fr[2].ink {
				if fr[2].ink[i] != 0 || fr[1].ink[i] != 0 {
					dots++
					if fr[2].ink[i] != fr[1].ink[i] && fr[2].ink[i] == fr[0].ink[i] {
						back++
					}
				}
			}
		}
		t.Logf("%s: %.1f%% of lit dots flicker (change and change back)", tc.name, 100*back/dots)
		// (Typing, the lines move a dot or more a tick, so a dot a line passes over changes
		// and changes back: only idle motion is checked for shimmer.)
		if tc.vel == 0 && back/dots > 0.02 {
			t.Fatalf("%s: %.1f%% of lit dots flicker", tc.name, 100*back/dots)
		}
	}
}

// Arriving at a hold and leaving it are seamless: the parabolic and Siegel holds iterate
// differently from the legs beside them (their own kernel and step cap at the same c), and
// the holds' detail eases in and out, yet no single idle tick across a hold's ends changes
// more than a few per cent of the lit dots.
func TestJuliaHoldsBeginAndEndSmoothly(t *testing.T) {
	an := CenteredAnchor(180, 56)
	dq := IdleDrift / juIdleLoop
	for k := range juStops {
		for _, u := range []float64{0, 1} {
			q := juHoldQ(k, u)
			var s juliaBio
			var prev *dotCanvas
			for i := -3; i <= 3; i++ {
				c := newDotCanvas(360, 224)
				s.draw(c, an, juState(q+float64(i)*dq), 0)
				if prev != nil {
					lit, flips := 0, 0
					for j := range c.ink {
						if c.ink[j] != 0 || prev.ink[j] != 0 {
							lit++
							if c.ink[j] != prev.ink[j] {
								flips++
							}
						}
					}
					if r := float64(flips) / float64(lit); r > 0.04 {
						t.Fatalf("%s (u=%v), tick %d: %.1f%% of lit dots change at once", juStops[k].name, u, i, 100*r)
					}
				}
				prev = c
			}
		}
	}
}

// The readout names the set and c, fits the HUD all round the walk and during Enter; the
// toast names Enter.
func TestJuliaReadoutAndToast(t *testing.T) {
	if !strings.Contains(juliaToast, "Enter") || !strings.HasPrefix(juliaToast, "✦ julia · ") {
		t.Fatalf("toast %q", juliaToast)
	}
	var s juliaBio
	seen := map[string]bool{}
	for k := 0; k < 600; k++ {
		st := juState(float64(k) / 600)
		for _, ev := range []int{0, 5} {
			st.event = ev
			r := s.readout(st, 0)
			if n := utf8.RuneCountInString(r); n > 28 || n == 0 || strings.Contains(r, "NaN") {
				t.Fatalf("q=%.3f: readout %q is %d runes", float64(k)/600, r, n)
			}
			seen[r] = true
		}
	}
	for _, r := range []string{
		"douady rabbit · −0.12+0.74i", "basilica · c −1.00", "san marco · c −0.75",
		"siegel disk · c −0.39−0.59i", "dendrite · c 0.00+1.00i", "airplane · c −1.75",
		"cauliflower · c 0.25", "orbit of 0 → 3-cycle", "orbit of 0 → 2-cycle",
		"0 → i → −1+i → −i → −1+i", "orbit of 0 rings the disk", "orbit of 0 → parabolic pt",
		"orbit of 0 escapes",
	} {
		if !seen[r] {
			t.Errorf("the walk never reads %q", r)
		}
	}
	if !seen["→ basilica · c −0.88"] && !seen["→ basilica · c −0.87"] {
		t.Errorf("no leg readout towards the basilica")
	}
}

// Enter traces 0's orbit into the picture as it is: it only adds gold beads and chords (the
// set, its framing and the map are untouched), stays brief — gone when the event ends — and
// is a gentle trace, not a flash.
func TestJuliaEnterTracesTheOrbitInPlace(t *testing.T) {
	for _, tc := range []struct {
		name string
		an   spaceAnchor
		w, h int
	}{{"gallery", CenteredAnchor(120, 40), 240, 160}, {"column", proseAnchor(184, 2, 42), 368, 176}} {
		for _, st0 := range []ambientState{juHoldState(juRabbit), juHoldState(juSiegel), juHoldState(juDendrite), juState(juQ(11, 0.5))} {
			var s juliaBio
			plain := newDotCanvas(tc.w, tc.h)
			s.draw(plain, tc.an, st0, 0)
			lit := 0
			for i := range plain.ink {
				if plain.ink[i] != 0 {
					lit++
				}
			}
			var prev *dotCanvas
			beads := 0
			for age := 0; age < pixelEventTicks; age++ {
				st := st0
				st.event = pixelEventTicks - age
				c := newDotCanvas(tc.w, tc.h)
				s.draw(c, tc.an, st, 0)
				changed := 0
				for i := range c.ink {
					if c.ink[i] == plain.ink[i] && c.mat[i] == plain.mat[i] {
						continue
					}
					changed++
					if m := c.mat[i]; m != matJuMapLit && m != matJuBright {
						t.Fatalf("%s %+v age %d: Enter changed dot %d to %v", tc.name, st0, age, i, m)
					}
				}
				if age == 6 {
					beads = changed
				}
				if changed > lit/4 {
					t.Fatalf("%s age %d: Enter changed %d of %d lit dots — a flash", tc.name, age, changed, lit)
				}
				if prev != nil {
					flips := 0
					for i := range c.ink {
						if c.ink[i] != prev.ink[i] {
							flips++
						}
					}
					if flips > lit/8 {
						t.Fatalf("%s age %d: %d dots change in a tick", tc.name, age, flips)
					}
				}
				prev = c
			}
			if beads < 12 {
				t.Fatalf("%s %+v: the trace is barely visible (%d dots)", tc.name, st0, beads)
			}
			after := newDotCanvas(tc.w, tc.h)
			s.draw(after, tc.an, st0, 0)
			for i := range after.ink {
				if after.ink[i] != plain.ink[i] || after.mat[i] != plain.mat[i] {
					t.Fatalf("%s: the trace left a mark", tc.name)
				}
			}
		}
	}
}

// Every frame round the walk is quick enough to draw on every tick, at the largest canvas.
func TestJuliaFrameTimes(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	an := CenteredAnchor(184, 44)
	t0 := time.Now()
	(&juliaBio{}).draw(newDotCanvas(368, 176), an, ambientState{}, 0)
	first := time.Since(t0)
	var worst, sum time.Duration
	worstQ := 0.0
	const n = 80
	for k := 0; k < n; k++ {
		q := float64(k) / n
		s := &juliaBio{}
		s.draw(newDotCanvas(368, 176), an, juState(q+0.003), 0) // the map is built once
		c := newDotCanvas(368, 176)
		t0 := time.Now()
		s.draw(c, an, juState(q), 0)
		d := time.Since(t0)
		sum += d
		if d > worst {
			worst, worstQ = d, q
		}
	}
	t.Logf("184×44: first frame %v, mean %v, worst %v (q=%.3f)", first, sum/n, worst, worstQ)
	if os.Getenv("DXH_JULIA_STRICT") != "" && worst > 8*time.Millisecond {
		t.Fatalf("worst frame %v", worst) // only on request: a busy machine makes this flaky
	}
}

func BenchmarkJuliaFrame(b *testing.B) {
	an := CenteredAnchor(184, 44)
	mo := Motion{Drift: 0.5 * juIdleLoop}
	for i := 0; i < b.N; i++ {
		mo.Step(SceneJulia, true)
		mo.Frame(SceneJulia, 184, 44, an, nil)
	}
}

// TestJuliaLongReplay writes a long replay — typing in bursts round two whole loops of the
// walk, through every named set, its legs and the dust, Enter now and then — to compare the
// wasm build with native byte for byte (the shared replay is only 70 ticks, nowhere near
// the iteration's hard places):
//
//	DXH_JULIA_REPLAY=/tmp/julia-native.bin go test ./internal/pixel -run TestJuliaLongReplay
//
// and the same script through pixel.wasm with web/pixel/pixel-core.js (as web/pixel/check.mjs
// does for the shared replay), then cmp the two files:
//
//	import { readFileSync, writeFileSync } from 'node:fs';
//	import { createEngine } from './web/pixel/pixel-core.js';
//	const engine = await createEngine(readFileSync(process.argv[2]));
//	const out = [], enc = new TextEncoder();
//	for (const [cols, rows] of [[184, 44], [72, 30], [120, 40]]) {
//	  engine.start('julia', cols, rows);
//	  for (let s = 0; s < 2400; s++) {
//	    if (s % 40 < 30) { engine.key(false); engine.key(s % 7 === 0); }
//	    if (s % 331 === 100) engine.send();
//	    engine.step();
//	    if (s % 4 !== 0) continue;
//	    out.push(engine.frame());
//	    const { caption, figure } = engine.status();
//	    out.push(enc.encode(`${caption}\t${figure}\n`));
//	  }
//	}
//	writeFileSync(process.argv[3], Buffer.concat(out));
func TestJuliaLongReplay(t *testing.T) {
	path := os.Getenv("DXH_JULIA_REPLAY")
	if path == "" {
		t.Skip("set DXH_JULIA_REPLAY=<file>")
	}
	var b []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 2400; s++ {
			if s%40 < 30 {
				mo.Key(false)
				mo.Key(s%7 == 0)
			}
			if s%331 == 100 {
				mo.Send(SceneJulia, true)
			}
			mo.Step(SceneJulia, true)
			if s%4 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneJulia, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(SceneJulia, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
		if sz[0] == 184 {
			t.Logf("the walk went round %.2f loops", float64(mo.Pos/juTypeLoop))
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
