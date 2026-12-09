package pixel

import (
	"image"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

// prState is the scene state at a loop phase (loop 0 grows from 1, loop 1 from 41).
func prState(phase float64, loop int) ambientState {
	t := phase - primesOpen + float64(loop) + 2
	return ambientState{pos: t * primesTypeLoop}
}

type prShotSize struct {
	name       string
	cols, rows int
	an         spaceAnchor
	crop       [2]int
}

func prShotSizes() []prShotSize {
	return []prShotSize{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 40), [2]int{112, 184}},
		{"col56", 184, 44, NewAnchor(305, 86, 56, 8, 164, 8, 164), [2]int{120, 184}},
		{"narrow", 100, 30, proseAnchor(100, 2, 27), [2]int{0, 100}},
	}
}

func prShot(sz prShotSize, s *primesBio, st ambientState) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	s.draw(c, sz.an, st, 0)
	return dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestPrimesStrip renders the primes scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/math-primes go test ./internal/pixel -run TestPrimesStrip
//
// the loop's stages, a zoomed crop, Enter frame by frame and the wind-back, at gallery size,
// in the TUI's right-hand column, and on a narrow terminal.
func TestPrimesStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range prShotSizes() {
		var s primesBio
		for _, loop := range []int{0, 1} {
			var grow []*image.RGBA
			for _, ph := range []float64{0.004, 0.02, 0.05, 0.07, 0.1, 0.15, 0.2, 0.25, 0.3, 0.38, 0.5, 0.65, 0.8, 0.88} {
				grow = append(grow, prShot(sz, &s, prState(ph, loop)))
			}
			writePNG(t, dir+"/primes_grow"+strconv.Itoa(loop)+"_"+sz.name+".png", dnaGrid(grow, 7))
		}
		full := prShot(sz, &s, prState(0.88, 0))
		writePNG(t, dir+"/primes_full_"+sz.name+".png", full)
		b := full.Bounds()
		zoom := dnaCropCells(full, b.Dx()/8/2-14, b.Dx()/8/2+14, sz.rows/2-9, sz.rows/2+9)
		writePNG(t, dir+"/primes_zoom_"+sz.name+".png", dnaUpscale(zoom, 3))

		// The wind-back and the start of the next loop.
		var back []*image.RGBA
		for _, ph := range []float64{0.93, 0.945, 0.96, 0.975, 0.99, 0.999, 1.003, 1.02} {
			back = append(back, prShot(sz, &s, prState(ph, 0)))
		}
		writePNG(t, dir+"/primes_loop_"+sz.name+".png", dnaGrid(back, 4))

		// Enter, frame by frame, in a few places.
		for _, ph := range []float64{0.015, 0.05, 0.12, 0.3, 0.8} {
			for _, loop := range []int{0, 1} {
				var ev []*image.RGBA
				st := prState(ph, loop)
				st.eventPos = st.pos
				for age := 0; age < pixelEventTicks; age += 2 {
					st.event = pixelEventTicks - age
					ev = append(ev, prShot(sz, &s, st))
				}
				t.Logf("%s ph %.2f loop %d: %q", sz.name, ph, loop, s.readout(st, 0))
				writePNG(t, dir+"/primes_enter_"+strconv.FormatFloat(ph, 'f', 2, 64)+"_"+strconv.Itoa(loop)+"_"+sz.name+".png", dnaGrid(ev, 5))
			}
		}
	}
}

// TestPrimesOne writes frames per size at the loop phases DXH_PR_PHASE (comma-separated;
// loop DXH_PR_LOOP, Enter age DXH_PR_AGE):
//
//	DXH_BIO_STRIP=/tmp/math-primes DXH_PR_PHASE=0.3,0.4 go test ./internal/pixel -run TestPrimesOne
func TestPrimesOne(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" || os.Getenv("DXH_PR_PHASE") == "" {
		t.Skip("set DXH_BIO_STRIP and DXH_PR_PHASE")
	}
	loop, _ := strconv.Atoi(os.Getenv("DXH_PR_LOOP"))
	for _, sz := range prShotSizes() {
		var s primesBio
		var imgs []*image.RGBA
		for _, f := range strings.Split(os.Getenv("DXH_PR_PHASE"), ",") {
			ph, _ := strconv.ParseFloat(f, 64)
			st := prState(ph, loop)
			if a := os.Getenv("DXH_PR_AGE"); a != "" {
				n, _ := strconv.Atoi(a)
				st.event, st.eventPos = pixelEventTicks-n, st.pos
			}
			imgs = append(imgs, prShot(sz, &s, st))
			t.Logf("%s %.3f: %q", sz.name, ph, s.readout(st, 0))
		}
		writePNG(t, dir+"/primes_one_"+sz.name+".png", dnaGrid(imgs, min(4, len(imgs))))
		if os.Getenv("DXH_PR_ZOOM") != "" {
			b := imgs[0].Bounds()
			z := dnaCropCells(imgs[0], b.Dx()/8/2-16, b.Dx()/8/2+16, sz.rows/2-10, sz.rows/2+10)
			writePNG(t, dir+"/primes_onezoom_"+sz.name+".png", dnaUpscale(z, 3))
		}
	}
}

// The spiral is numbered as Ulam drew it: 1 at the centre, 2 to its right, then
// anticlockwise; consecutive numbers are neighbours, prCoord inverts prIndex, and the odd
// squares sit on the down-right diagonal, the even ones up-left.
func TestPrimesSpiralNumbering(t *testing.T) {
	want := map[int][2]int{1: {0, 0}, 2: {1, 0}, 3: {1, 1}, 4: {0, 1}, 5: {-1, 1}, 6: {-1, 0}, 7: {-1, -1}, 8: {0, -1}, 9: {1, -1}, 10: {2, -1}}
	for n, p := range want {
		if x, y := prCoord(n); x != p[0] || y != p[1] {
			t.Fatalf("%d at (%d, %d), want %v", n, x, y, p)
		}
	}
	px, py := 0, 0
	for n := 1; n <= 60000; n++ {
		x, y := prCoord(n)
		if prIndex(x, y) != n {
			t.Fatalf("prIndex(prCoord(%d)) = %d", n, prIndex(x, y))
		}
		if n > 1 && absInt(x-px)+absInt(y-py) != 1 {
			t.Fatalf("%d is not next to %d", n, n-1)
		}
		px, py = x, y
	}
	for k := 1; k < 100; k++ {
		if x, y := prCoord((2*k + 1) * (2*k + 1)); x != k || y != -k {
			t.Fatalf("(2k+1)² at (%d, %d)", x, y)
		}
		if x, y := prCoord(4 * k * k); x != -k+1 || y != k {
			t.Fatalf("(2k)² at (%d, %d)", x, y)
		}
	}
}

// The sieve counts primes exactly: π(10ᵏ).
func TestPrimesPrimeCounting(t *testing.T) {
	sv := newPrSieve(100000)
	for n, want := range map[int]int{10: 4, 100: 25, 1000: 168, 10000: 1229, 100000: 9592} {
		if got := sv.count(n); got != want {
			t.Fatalf("π(%d) = %d, want %d", n, got, want)
		}
	}
	for _, p := range []int{2, 3, 5, 7, 41, 1601, 99991} {
		if !sv.prime(p) {
			t.Fatalf("%d not prime", p)
		}
	}
	for _, q := range []int{0, 1, 4, 1681, 99999} {
		if sv.prime(q) {
			t.Fatalf("%d prime", q)
		}
	}
}

// Every ray is one quadratic, 4j² + bj + c, running outward, and reduces to n² + n + C or
// n² + C at every other n.
func TestPrimesRaysAreQuadratics(t *testing.T) {
	for _, start := range []int{1, 41} {
		sp := newPrSpiral(40, start)
		seen := 0
		for _, r := range sp.rays {
			lin, cc := r.poly()
			for j := 0; j < r.n; j++ {
				x, y := r.x0+j*r.dx, r.y0+j*r.dy
				v := sp.value(x, y)
				if v != r.value(j) {
					t.Fatalf("ray at (%d,%d) step %d: %d, polynomial gives %d", r.x0, r.y0, j, v, r.value(j))
				}
				if j > 0 && v <= r.value(j-1) {
					t.Fatalf("ray at (%d,%d) runs inward", r.x0, r.y0)
				}
				g := prGroup{linear: lin, cc: cc}
				if g.at(g.arg(v)) != v {
					t.Fatalf("%d is not a value of %s", v, r.polyText())
				}
				seen++
			}
		}
		if side := 81; seen != 2*side*side {
			t.Fatalf("rays cover %d points, want each point twice (%d)", seen, 2*side*side)
		}
	}
}

// Euler's n² + n + 41 is prime for n = 0 … 39 and 41² at n = 40. From 41 it is the main
// diagonal, 40 primes unbroken; on Ulam's spiral from 1 its values from n = 40 on run along
// x − y = ±40, and those are the two richest diagonals there.
func TestPrimesEulersPolynomial(t *testing.T) {
	sv := newPrSieve(5000)
	for n := 0; n < 40; n++ {
		if !sv.prime(n*n + n + 41) {
			t.Fatalf("n = %d: %d not prime", n, n*n+n+41)
		}
	}
	if 40*40+40+41 != 41*41 {
		t.Fatal("n = 40 should give 41²")
	}
	sp := newPrSpiral(30, 41)
	for d := -19; d <= 20; d++ {
		if v := sp.value(d, d); !sv.prime(v) {
			t.Fatalf("(%d, %d) holds %d, not prime", d, d, v)
		}
	}
	if sp.value(-20, -20) != 1681 {
		t.Fatalf("the run should end on 41² at (−20, −20)")
	}
	for m := 40; m < 120; m++ {
		x, y := prCoord(m*m + m + 41)
		if absInt(x-y) != 40 {
			t.Fatalf("m = %d lands at (%d, %d), off x − y = ±40", m, x, y)
		}
	}
	u := newPrSpiral(60, 1)
	var hot []string
	for _, r := range u.rays {
		if r.tier == prTierHot {
			hot = append(hot, r.polyText())
		}
	}
	euler := 0
	for _, h := range hot {
		if h == "n² + n + 41" {
			euler++
		}
	}
	if euler != 2 {
		t.Fatalf("Euler's two diagonals should be among the richest: %v", hot)
	}
	// Enter from 41, once the run is all on show, says so.
	var s primesBio
	st := prState(0.8, 1)
	st.event, st.eventPos = 10, st.pos
	s.draw(newDotCanvas(240, 160), CenteredAnchor(120, 40), st, 0)
	if got := s.readout(st, 0); got != "n² + n + 41 · 40 in a row" {
		t.Fatalf("Enter from 41 reads %q", got)
	}
}

// The readout is the prime-counting function for the numbers on show, short at any clock
// and during Enter.
func TestPrimesReadout(t *testing.T) {
	var s primesBio
	an := CenteredAnchor(120, 40)
	s.draw(newDotCanvas(240, 160), an, prState(0.88, 0), 0)
	rf := s.rf
	n := (2*rf + 1) * (2*rf + 1)
	if got, want := s.readout(prState(0.88, 0), 0), "π("+prComma(n)+") = "+prComma(newPrSieve(n).count(n)); got != want {
		t.Fatalf("readout %q, want %q", got, want)
	}
	for _, mo := range []Motion{{}, {Pos: 300, Drift: 30}, {Pos: 2e6, Drift: 5e5}, {Pos: 7e7}, {Pos: 1234, Event: 9, EventPos: 1230}} {
		for _, ph := range []float64{0, 0.1, 0.5, 0.9, 0.97} {
			mo := mo
			mo.Pos += ph * primesTypeLoop
			for _, sc := range []*primesBio{{}, &s} {
				got := sc.readout(mo.state(ScenePrimes), 0)
				if k := len([]rune(got)); k == 0 || k > 28 {
					t.Fatalf("readout %q (%d runes)", got, k)
				}
			}
		}
	}
	if prComma(16129) != "16,129" || prComma(7) != "7" || prComma(1234567) != "1,234,567" {
		t.Fatal("prComma")
	}
}

// draw is a pure function of the state: two draws give the same frame.
func TestPrimesDrawIsPure(t *testing.T) {
	var mo Motion
	for i := 0; i < 30; i++ {
		mo.Key(false)
		mo.Step(ScenePrimes, true)
	}
	mo.Send(ScenePrimes, true)
	for i := 0; i < 6; i++ {
		mo.Step(ScenePrimes, true)
	}
	a, _ := mo.Frame(ScenePrimes, 120, 40, CenteredAnchor(120, 40), nil)
	b, _ := mo.Frame(ScenePrimes, 120, 40, CenteredAnchor(120, 40), nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("frame changed without a tick at cell %d", i)
		}
	}
}

func prLit(cells []Cell) (n int) {
	for _, c := range cells {
		if c.Bits != 0 {
			n++
		}
	}
	return n
}

// Typing grows the spiral from the centre; idle grows it slowly; it loops.
func TestPrimesGrowsAndLoops(t *testing.T) {
	rf := 60
	prev := 0
	for ph := 0.0; ph < prGrowEnd; ph += 0.01 {
		n := prPlaced(prGrowth(ph, rf))
		if n < prev {
			t.Fatalf("shrank while growing at %.2f", ph)
		}
		prev = n
	}
	if prPlaced(prGrowth(0.9, rf)) != 121*121 || prPlaced(prGrowth(0.99999, rf)) > 4 || prPlaced(prGrowth(0, rf)) != 1 {
		t.Fatal("expected whole at rest, back to the centre at the loop's end")
	}
	var mo Motion
	ph0, _ := primesLoop(mo.state(ScenePrimes))
	for i := 0; i < 500; i++ {
		mo.Step(ScenePrimes, true)
	}
	ph1, _ := primesLoop(mo.state(ScenePrimes))
	if d := ph1 - ph0; d <= 0 || d > 0.15 {
		t.Fatalf("a minute idle moved the loop %.3f", d)
	}
	for i := 0; i < 500; i++ {
		mo.Key(false)
		mo.Step(ScenePrimes, true)
	}
	ph2, _ := primesLoop(mo.state(ScenePrimes))
	if ph2-ph1 < 0.2 {
		t.Fatalf("typing moved the loop only %.3f", ph2-ph1)
	}
	// The pitch only ever eases down a stage as it grows, and the spiral always fits.
	for _, sz := range prShotSizes() {
		fit := prFit(sz.an)
		rf := prFullRing(fit)
		last := 99.0
		for g := 0.0; g <= float64(rf); g += 0.05 {
			p := prPitchAt(g, fit, 1)
			if p > last+1e-9 {
				t.Fatalf("%s: pitch rose at g %.2f", sz.name, g)
			}
			last = p
			if side := float64(2*prRing(prPlaced(g))+1) * p; side > fit+p {
				t.Fatalf("%s: %.0f dots wide in a %.0f fit at g %.2f", sz.name, side, fit, g)
			}
		}
	}
}

// Enter stays in the picture: the same spiral, at the same size, with one diagonal lit —
// everything lit before stays lit, and only a few cells change.
func TestPrimesEnterIsAdditive(t *testing.T) {
	for _, sz := range prShotSizes() {
		for _, loop := range []int{0, 1} {
			for _, ph := range []float64{0.03, 0.15, 0.35, 0.6, 0.88} {
				var s primesBio
				st := prState(ph, loop)
				c0 := newDotCanvas(sz.cols*2, sz.rows*4)
				s.draw(c0, sz.an, st, 0)
				st.eventPos = st.pos
				lit := 0
				for age := 0; age < pixelEventTicks; age++ {
					st.event = pixelEventTicks - age
					c1 := newDotCanvas(sz.cols*2, sz.rows*4)
					s.draw(c1, sz.an, st, 0)
					changed, on := 0, 0
					for row := 0; row < sz.rows; row++ {
						for col := 0; col < sz.cols; col++ {
							b0, _, m0 := c0.cell(col, row)
							b1, _, m1 := c1.cell(col, row)
							if b0 != 0 {
								on++
							}
							if b0 != 0 && b1 == 0 {
								t.Fatalf("%s loop %d ph %.2f age %d: Enter blanked a cell", sz.name, loop, ph, age)
							}
							if b0 != b1 || m0 != m1 {
								changed++
							}
							if m1 == matPrEnter || m1 == matPrGlint {
								lit++
							}
						}
					}
					// A fifth of the picture at most — more while it is still a small
					// doodle (one diagonal of a 3 × 3 square is a third of it).
					limit := 0.2
					switch {
					case on < 150:
						limit = 0.4
					case on < 400:
						limit = 0.34
					}
					if float64(changed) > limit*float64(on) {
						t.Fatalf("%s loop %d ph %.2f age %d: Enter changed %d of %d cells", sz.name, loop, ph, age, changed, on)
					}
				}
				if lit == 0 {
					t.Fatalf("%s loop %d ph %.2f: Enter lit nothing", sz.name, loop, ph)
				}
			}
		}
	}
}

// Calm and smooth: at rest it grows a few numbers a tick; typing drives it on visibly but
// without strobing.
func TestPrimesMovesCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range prShotSizes() {
		fit := prFit(sz.an)
		rf := prFullRing(fit)
		for _, tc := range []struct{ vel, maxFlip float64 }{{0, 0.08}, {MaxVel, 0.2}} {
			phases := []float64{0.04, 0.2, 0.33, 0.6, 0.8}
			for _, target := range []float64{2.8, 1.4} { // mid pull-back
				ph := 0.0
				for ph < prGrowEnd && prFramePitch(ph, fit, rf, 1) > target {
					ph += 0.0005
				}
				phases = append(phases, ph)
			}
			for _, ph := range phases {
				mo := Motion{Pos: (ph - primesOpen + 3) * primesTypeLoop}
				mo.Vel = tc.vel
				mo.Step(ScenePrimes, true)
				prev, _ := mo.Frame(ScenePrimes, sz.cols, sz.rows, sz.an, nil)
				var flips, lit float64
				trans := false
				for k := 0; k < 20; k++ {
					st := mo.state(ScenePrimes)
					p, l := primesLoop(st)
					g := prGrowth(p, rf)
					pitch := prPitchAt(g, fit, primesStart(l))
					if pitch != float64(int(pitch)) {
						trans = true
					}
					mo.Vel = tc.vel
					mo.Step(ScenePrimes, true)
					cells, _ := mo.Frame(ScenePrimes, sz.cols, sz.rows, sz.an, nil)
					for j := range cells {
						if cells[j].Bits != 0 || prev[j].Bits != 0 {
							lit++
							if cells[j] != prev[j] {
								flips++
							}
						}
					}
					prev = cells
				}
				maxFlip := tc.maxFlip
				if trans {
					// Mid pull-back the whole view moves: every number shifts a little each
					// tick. At rest that is still a slow drift; typing flat out it is a
					// brisk zoom, which TestPrimesZoomIsSlow bounds instead.
					if tc.vel > 0 {
						continue
					}
					maxFlip = 0.3
				}
				if share := flips / lit; share > maxFlip {
					t.Errorf("%s vel %.1f ph %.2f: %.0f%% of lit cells change every tick", sz.name, tc.vel, ph, share*100)
				}
				t.Logf("%s vel %.1f ph %.2f: %.1f%% cells change", sz.name, tc.vel, ph, flips/lit*100)
			}
		}
	}
}

func BenchmarkPrimesFrame(b *testing.B) {
	mo := Motion{Pos: (0.86 - primesOpen + 2) * primesTypeLoop, Vel: 2}
	an := CenteredAnchor(184, 44)
	mo.Frame(ScenePrimes, 184, 44, an, nil)
	for i := 0; i < b.N; i++ {
		mo.Frame(ScenePrimes, 184, 44, an, nil)
	}
}

// The pull-back is a slow zoom even at the fastest typing: the scale (numbers per dot) moves
// a small share a tick, and while the spiral winds back in the view holds still.
func TestPrimesZoomIsSlow(t *testing.T) {
	rate := float64(MaxVel/primesTypeLoop) + float64(warpIdleDrift/primesIdleLoop)
	for _, sz := range prShotSizes() {
		fit := prFit(sz.an)
		rf := prFullRing(fit)
		for _, start := range []int{1, 41} {
			worst := 0.0
			prev := prFramePitch(0, fit, rf, start)
			for ph := rate; ph < 1; ph += rate {
				p := prFramePitch(ph, fit, rf, start)
				if ph >= prHoldEnd && p != 1 {
					t.Fatalf("%s from %d: pitch %.2f while winding back", sz.name, start, p)
				}
				worst = max(worst, absF(prev/p-1))
				prev = p
			}
			if worst > 0.12 {
				t.Errorf("%s from %d: the zoom jumps %.0f%% in a tick", sz.name, start, worst*100)
			}
			t.Logf("%s from %d: zoom moves at most %.1f%% a tick at full typing pace", sz.name, start, worst*100)
		}
	}
}

func absF(v float64) float64 { return math.Abs(v) }

// Enter picks its diagonal once: the polynomial it names (and traces) holds for the whole
// event, at rest or typing on, wherever in the loop it fires.
func TestPrimesEnterHoldsItsDiagonal(t *testing.T) {
	sz := prShotSizes()[1]
	for _, typing := range []bool{false, true} {
		for _, ph := range []float64{0.02, 0.06, 0.13, 0.25, 0.47, 0.83, 0.86, 0.95} {
			for loop := 0; loop < 2; loop++ {
				const drift = 37.0 // an idle clock already running
				mo := Motion{Pos: (ph - primesOpen + float64(loop) + 2 - drift/primesIdleLoop) * primesTypeLoop, Drift: drift}
				mo.Frame(ScenePrimes, sz.cols, sz.rows, sz.an, nil)
				mo.Send(ScenePrimes, true)
				var first string
				for mo.Event > 0 {
					mo.Frame(ScenePrimes, sz.cols, sz.rows, sz.an, nil)
					got, _, _ := strings.Cut(mo.Readout(ScenePrimes, nil), " · ")
					if first == "" {
						first = got
					}
					if got != first {
						t.Fatalf("typing %v ph %.2f loop %d: Enter switched from %q to %q", typing, ph, loop, first, got)
					}
					if typing {
						mo.Key(false)
					}
					mo.Step(ScenePrimes, true)
				}
				if loop == 1 && ph < 0.9 && first != "n² + n + 41" {
					t.Fatalf("from 41 Enter should trace Euler's diagonal, traced %q", first)
				}
			}
		}
	}
}

// The facts the header states, checked: twin primes, the chessboard parity, the prime number
// theorem's thinning, and Euler's polynomial past its famous run (581 primes among its first
// thousand values — the Hardy–Littlewood density for it is over three times that of random
// numbers its size).
func TestPrimesFacts(t *testing.T) {
	sp := newPrSpiral(30, 1)
	for v, twin := range map[int]bool{3: true, 5: true, 11: true, 13: true, 17: true, 19: true, 23: false, 37: false, 41: true, 43: true, 89: false} {
		x, y := prCoord(v)
		if got := sp.flags[sp.at(x, y)]&prfTwin != 0; got != twin {
			t.Fatalf("%d twin = %v, want %v", v, got, twin)
		}
	}
	for _, start := range []int{1, 41} {
		sp := newPrSpiral(30, start)
		for y := -30; y <= 30; y++ {
			for x := -30; x <= 30; x++ {
				if v := sp.value(x, y); v > 2 && sp.sieve.prime(v) && wrapMod(x+y, 2) != 0 {
					t.Fatalf("from %d: odd prime %d on an odd square (%d, %d)", start, v, x, y)
				}
			}
		}
	}
	sv := newPrSieve(1_001_100)
	// π(n) ~ n / ln n, from above, the ratio slowly falling towards 1.
	last := 2.0
	for _, n := range []int{1000, 10000, 100000, 1000000} {
		r := float64(sv.count(n)) * math.Log(float64(n)) / float64(n)
		if r < 1 || r > 1.2 || r > last {
			t.Fatalf("π(%d)·ln n / n = %.3f", n, r)
		}
		last = r
	}
	// One number in four near the centre is prime, about one in ten at a full spiral's rim.
	if sv.count(100) != 25 {
		t.Fatal("π(100) = 25")
	}
	if d := float64(sv.count(24000)-sv.count(22000)) / 2000; d < 0.085 || d > 0.11 {
		t.Fatalf("prime density near 23,000: %.3f", d)
	}
	euler := 0
	for n := 0; n < 1000; n++ {
		if sv.prime(n*n + n + 41) {
			euler++
		}
	}
	if euler != 581 {
		t.Fatalf("n² + n + 41 is prime %d times for n < 1000, want 581", euler)
	}
}
