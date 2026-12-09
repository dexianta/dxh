package pixel

import (
	"image"
	"math"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type bhShotSize struct {
	name       string
	cols, rows int
	an         spaceAnchor
	crop       [2]int
}

func bhShotSizes() []bhShotSize {
	narrow := proseAnchor(184, 2, 42)
	narrow.r = 56
	return []bhShotSize{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 42), [2]int{0, 184}},
		{"narrowcol", 184, 44, narrow, [2]int{118, 184}},
		{"small", 100, 30, CenteredAnchor(100, 30), [2]int{0, 100}},
	}
}

func bhShot(sz bhShotSize, s *holeScene, st ambientState, tick int) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	s.draw(c, sz.an, st, tick)
	return dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestBlackHoleStrip renders the black hole for looking at:
//
//	DXH_BIO_STRIP=/tmp/bh go test ./internal/pixel -run TestBlackHoleStrip
//
// stills at gallery size, in the TUI's right-hand column and on a small terminal, a 3× crop
// of the shadow and photon ring, idle against typing, and Enter's hot spot frame by frame.
func TestBlackHoleStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range bhShotSizes() {
		var s holeScene
		still := bhShot(sz, &s, ambientState{pos: 120, drift: 40}, 0)
		writePNG(t, dir+"/bh_still_"+sz.name+".png", still)
		v := bhViewFor(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		ccol, crow := int(v.cx/2)-sz.crop[0], int(v.cy/4)
		half := int(v.s*bhBc*bhStretch/2) + 6
		zoom := dnaCropCells(still, ccol-half, ccol+half, crow-half/2-1, crow+half/2+2)
		writePNG(t, dir+"/bh_zoom_"+sz.name+".png", dnaUpscale(zoom, 3))

		var frames []*image.RGBA
		mo := Motion{Pos: 100}
		for i := 0; i < 6; i++ {
			for k := 0; k < 12; k++ {
				if i >= 3 {
					mo.Key(false)
				}
				mo.Step(SceneHole, true)
			}
			frames = append(frames, bhShot(sz, &mo.hole, mo.state(SceneHole), mo.Tick))
		}
		writePNG(t, dir+"/bh_motion_"+sz.name+".png", dnaGrid(frames, 3))

		var ev []*image.RGBA
		mo = Motion{Pos: 100}
		for i := 0; i < 10; i++ {
			mo.Step(SceneHole, true)
		}
		mo.Send(SceneHole, true)
		for age := 0; age < bhFlareLife; age++ {
			if age < 12 || age%6 == 0 {
				ev = append(ev, bhShot(sz, &mo.hole, mo.state(SceneHole), mo.Tick))
			}
			mo.Step(SceneHole, true)
		}
		writePNG(t, dir+"/bh_enter_"+sz.name+".png", dnaGrid(ev, 6))
	}
	// A long-running clock looks like a fresh one (no wound-up texture).
	var s holeScene
	sz := bhShotSizes()[0]
	writePNG(t, dir+"/bh_longclock.png", stack([]*image.RGBA{
		bhShot(sz, &s, ambientState{pos: 120, drift: 40}, 0),
		bhShot(sz, &s, ambientState{pos: 2e6, drift: 5e5, vel: 1}, 0),
	}, 6, true))
}

// The geodesic integrator keeps the orbit's first integral, (du/dφ)² + u² − 2u³ = 1/b².
func TestBlackHoleGeodesicsKeepTheirInvariant(t *testing.T) {
	for _, b := range []float64{2, 5, bhBc + 0.01, 5.5, 7, 20, 80} {
		u, w := 0.0, 1/b
		worst := 0.0
		for s := 0; s < 4000 && u >= 0 && u < 0.5; s++ {
			u, w = bhRK4(u, w, bhDPhi/bhSub)
			e := w*w + u*u - 2*u*u*u
			worst = math.Max(worst, math.Abs(e*b*b-1))
		}
		if worst > 1e-7 {
			t.Errorf("b=%.3f: first integral drifts by %.2g", b, worst)
		}
	}
}

// Rays outside b_c = 3√3 turn round at r₀ with b² = r₀³/(r₀ − 2) and escape; rays inside fall in.
func TestBlackHoleCaptureAndTurningPoints(t *testing.T) {
	if math.Abs(bhBc-3*math.Sqrt(3)) > 1e-12 {
		t.Fatalf("b_c = %v", bhBc)
	}
	tab := bhTableGet()
	for _, k := range []int{20, 120, 200, 260} {
		b := bhBc + bhRowD(k)
		row := tab.out[k*bhCols : (k+1)*bhCols]
		umax := 0.0
		for _, v := range row {
			if float64(v) < bhSentIn/2 {
				umax = math.Max(umax, float64(v)/b)
			}
		}
		// Solve b² = r³/(r − 2) for the turning point r₀ > 3 by bisection.
		lo, hi := 3.0, 1e4
		for i := 0; i < 200; i++ {
			mid := (lo + hi) / 2
			if mid*mid*mid/(mid-2) < b*b {
				lo = mid
			} else {
				hi = mid
			}
		}
		if got := 1 / umax; math.Abs(got-lo)/lo > 2e-3 {
			t.Errorf("b=%.4f: turning point r=%.4f, want %.4f", b, got, lo)
		}
		if k >= 200 && math.IsInf(tab.esc[k], 1) {
			t.Errorf("b=%.4f: an outside ray never escaped", b)
		}
	}
	for _, k := range []int{190, 215, 235} {
		row := tab.in[k*bhCols : (k+1)*bhCols]
		if row[bhCols-1] != bhSentIn {
			t.Errorf("b=%.4f: an inside ray didn't fall in", tab.bin[k])
		}
	}
	// Near b_c the ray winds round the photon sphere (r = 3) before leaving.
	if e := bhEscape(bhBc + 1e-3); e < 3*math.Pi {
		t.Errorf("b_c + 0.001 sweeps only %.2fπ", e/math.Pi)
	}
}

// Far out the bending is Einstein's 4M/b (plus 15πM²/4b² + 128M³/3b³).
func TestBlackHoleWeakFieldDeflection(t *testing.T) {
	for _, b := range []float64{30, 50, 80} {
		got := bhEscape(b) - math.Pi
		want := 4/b + 15*math.Pi/(4*b*b) + 128/(3*b*b*b)
		if math.Abs(got-want)/want > 0.01 {
			t.Errorf("b=%v: deflection %.5f, want %.5f", b, got, want)
		}
	}
}

// The Novikov–Thorne flux: zero at the ISCO, one peak near 9.55 M, an r⁻³ tail.
func TestBlackHoleDiskFlux(t *testing.T) {
	if bhFlux(6) != 0 || bhFlux(6.001) > 1e-6 {
		t.Fatalf("F(6) = %v, F(6.001) = %v", bhFlux(6), bhFlux(6.001))
	}
	peak, at := 0.0, 0.0
	for r := 6.0; r < 40; r += 0.005 {
		if f := bhFlux(r); f > peak {
			peak, at = f, r
		}
	}
	if math.Abs(at-9.55) > 0.1 || math.Abs(peak-bhFluxPeak)/peak > 1e-3 {
		t.Fatalf("peak %.4g at r=%.2f", peak, at)
	}
	if ratio := bhFlux(4000) / bhFlux(2000); math.Abs(ratio-0.125) > 0.005 {
		t.Fatalf("F(4000)/F(2000) = %.4f, want ≈ 1/8", ratio)
	}
}

// g = √(1 − 3/r) on the line of sight; the right (approaching) side blueshifted, the left red.
func TestBlackHoleRedshift(t *testing.T) {
	si := math.Sin(bhIncl)
	if g := bhRedshift(10, 0, si); math.Abs(g-math.Sqrt(0.7)) > 1e-12 {
		t.Fatalf("g = %v", g)
	}
	right, ok1 := bhTraceRay(9, 0.3, si, math.Cos(bhIncl))
	left, ok2 := bhTraceRay(-9, 0.3, si, math.Cos(bhIncl))
	if !ok1 || !ok2 || right.g <= 1 || left.g >= 0.8 {
		t.Fatalf("right g=%.3f (%v), left g=%.3f (%v)", right.g, ok1, left.g, ok2)
	}
}

// Which image is which: the arc over the top is the far side bent up (the direct image); the
// band under the bottom is the far side seen by light that went under the hole (order 1); the
// thin ring at the shadow's edge is the near side seen by light that went right round; the band
// across the middle is the near side, direct.
func TestBlackHoleImages(t *testing.T) {
	si, ci := math.Sin(bhIncl), math.Cos(bhIncl)
	far := func(h bhHit) bool { return math.Sin(h.phi) > 0.5 }
	if h, ok := bhTraceRay(0, 8, si, ci); !ok || h.ord != 0 || !far(h) {
		t.Errorf("top arc: %+v %v", h, ok)
	}
	if h, ok := bhTraceRay(0, -8, si, ci); !ok || h.ord != 1 || !far(h) {
		t.Errorf("under-band: %+v %v", h, ok)
	}
	if h, ok := bhTraceRay(0, -1.5, si, ci); !ok || h.ord != 0 || far(h) {
		t.Errorf("band across the shadow: %+v %v", h, ok)
	}
	if _, ok := bhTraceRay(0, 3.5, si, ci); ok {
		t.Errorf("the shadow above the band should be black")
	}
	found := false
	for db := 1e-4; db < 0.3; db *= 1.2 {
		if h, ok := bhTraceRay(0, bhBc+db, si, ci); ok && h.ord >= 1 && !far(h) {
			found = true
		}
	}
	if !found {
		t.Errorf("no photon ring (a near-side image) just outside b_c over the top")
	}
}

func bhTestState(pos, drift float64) ambientState { return ambientState{pos: pos, drift: drift} }

// Drawing is pure: twice, or with a fresh memo, the same frame.
func TestBlackHoleDrawIsPure(t *testing.T) {
	an := CenteredAnchor(184, 44)
	for _, st := range []ambientState{bhTestState(120, 40), {pos: 900, drift: 3, vel: 2, event: 9, eventPos: 880}} {
		var s holeScene
		a, b, c := newDotCanvas(368, 176), newDotCanvas(368, 176), newDotCanvas(368, 176)
		s.draw(a, an, st, 5)
		s.draw(b, an, st, 5)
		(&holeScene{}).draw(c, an, st, 5)
		for i := range a.ink {
			if a.ink[i] != b.ink[i] || a.mat[i] != b.mat[i] || a.ink[i] != c.ink[i] || a.mat[i] != c.mat[i] {
				t.Fatalf("frames differ at dot %d", i)
			}
		}
	}
}

// The disk turns calmly: idle, a small share of lit cells change from tick to tick; typing,
// more, but never a shimmer.
func TestBlackHoleMovesCalmly(t *testing.T) {
	an := CenteredAnchor(180, 56)
	for _, tc := range []struct {
		name  string
		vel   float64
		limit float64
	}{{"idle", 0, 0.08}, {"typing", 2, 0.3}, {"typing flat out", MaxVel, 0.4}} {
		mo := Motion{Pos: 300, Drift: 20}
		mo.Vel = tc.vel
		mo.Step(SceneHole, true)
		prev, _ := mo.Frame(SceneHole, 180, 56, an, nil)
		var flips, lit float64
		for k := 0; k < 15; k++ {
			mo.Vel = tc.vel
			mo.Step(SceneHole, true)
			cells, _ := mo.Frame(SceneHole, 180, 56, an, nil)
			for j := range cells {
				if cells[j].Bits != 0 || prev[j].Bits != 0 {
					lit++
					if cells[j].Ink != prev[j].Ink || cells[j].Bits != prev[j].Bits {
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
	}
}

// The readout fits the HUD and tells the truth; the toast names Enter. During Enter's hot spot
// it counts the spot's images on screen — all three orders at some point in its lap.
func TestBlackHoleReadoutAndToast(t *testing.T) {
	if !strings.Contains(holeToast, "Enter") || !strings.Contains(Toast(SceneHole), "Enter") {
		t.Fatalf("toast %q", holeToast)
	}
	an := CenteredAnchor(120, 40)
	mo := Motion{Pos: 100}
	check := func(r string) {
		if n := utf8.RuneCountInString(r); n == 0 || n > 28 {
			t.Fatalf("readout %q is %d runes", r, n)
		}
	}
	mo.Frame(SceneHole, 120, 40, an, nil)
	idle := mo.Readout(SceneHole, nil)
	check(idle)
	if !strings.HasPrefix(idle, "ISCO 6 GM/c²") {
		t.Fatalf("idle readout %q", idle)
	}
	mo.Key(false)
	mo.Step(SceneHole, true)
	check(mo.Readout(SceneHole, nil))
	if !strings.Contains(mo.Readout(SceneHole, nil), "time ×") {
		t.Fatalf("typing readout %q", mo.Readout(SceneHole, nil))
	}
	mo.Send(SceneHole, true)
	most := 0
	for age := 0; age < bhFlareLife; age++ {
		mo.Step(SceneHole, true)
		mo.Frame(SceneHole, 120, 40, an, nil)
		r := mo.Readout(SceneHole, nil)
		check(r)
		if mo.hole.images(mo.hole.spots(mo.state(SceneHole), mo.Tick)) == 3 {
			most = 3
			if !strings.HasSuffix(r, "3 images") {
				t.Fatalf("readout %q", r)
			}
		}
	}
	if most != 3 {
		t.Fatalf("the hot spot never showed in all three images")
	}
	for i := 0; i < 30; i++ {
		mo.Step(SceneHole, true)
	}
	if r := mo.Readout(SceneHole, nil); strings.Contains(r, "hot spot") {
		t.Fatalf("the hot spot outlived its lap: %q", r)
	}
	long := Motion{Pos: 2e6, Drift: 5e5, Vel: 1}
	check(long.Readout(SceneHole, nil))
}

// Enter's hot spot is drawn in the picture as it is: the frame keeps its framing (the shadow
// stays black), the spot adds a modest number of dots, and it is gone when its lap ends.
func TestBlackHoleEnterIsInPicture(t *testing.T) {
	for _, an := range []spaceAnchor{proseAnchor(184, 2, 42), CenteredAnchor(184, 44)} {
		bhCheckEnter(t, an)
	}
}

func bhCheckEnter(t *testing.T, an spaceAnchor) {
	mo := Motion{Pos: 100}
	mo.Step(SceneHole, true)
	mo.Send(SceneHole, true)
	v := bhViewFor(newDotCanvas(368, 176), an)
	var prev *dotCanvas
	worst := 0.0
	for age := 0; age < bhFlareLife+2; age++ {
		mo.Step(SceneHole, true)
		c := newDotCanvas(368, 176)
		mo.hole.draw(c, an, mo.state(SceneHole), mo.Tick)
		flare := 0
		for i, m := range c.mat {
			if c.ink[i] != 0 && (m == matBHFlare || m == matBHWhite) {
				flare++
			}
		}
		// the middle of the shadow, above the band, stays dark
		for y := int(v.cy - v.s*4.5); y < int(v.cy-v.s*1.2); y++ {
			for x := int(v.cx - v.s*2); x < int(v.cx+v.s*2); x++ {
				if c.at(x, y) != inkNone {
					t.Fatalf("age %d: something drawn inside the shadow at (%d,%d)", age, x, y)
				}
			}
		}
		if prev != nil {
			flips, n := 0, 0
			for i := range c.ink {
				if c.ink[i] != 0 || prev.ink[i] != 0 {
					n++
					if c.ink[i] != prev.ink[i] || c.mat[i] != prev.mat[i] {
						flips++
					}
				}
			}
			if share := float64(flips) / float64(n); share > worst {
				worst = share
			}
		}
		prev = c
		if age >= bhFlareLife && flare > 0 {
			t.Fatalf("age %d: the hot spot is still drawn", age)
		}
		if flare > 2500 {
			t.Fatalf("age %d: %d hot-spot dots — a flash, not a spot", age, flare)
		}
	}
	t.Logf("at most %.1f%% of lit dots change in a tick during the hot spot's lap", worst*100)
	if worst > 0.22 {
		t.Fatalf("%.0f%% of lit dots change in a tick — a flash, not a spot", worst*100)
	}
}

// Every dot reads its ray off the table by interpolation: it agrees with integrating the ray
// directly, for the band in front, the arcs and the photon ring.
func TestBlackHoleTableMatchesDirectIntegration(t *testing.T) {
	direct := func(b, phi float64) float64 {
		u, w := 0.0, 1/b
		n := int(math.Ceil(phi / 0.001))
		h := phi / float64(n)
		for i := 0; i < n; i++ {
			u, w = bhRK4(u, w, h)
			if u >= 0.5 || u < 0 {
				return u
			}
		}
		return u
	}
	for _, tc := range []struct {
		name     string
		b0, b1   float64
		phi, tol float64 // tol: relative error in r
	}{
		{"band", 0.63, 2.7, 0.097, 0.004},
		{"arc over the top", 6.1, 11.9, math.Pi - 0.1, 0.004},
		{"band under the bottom", 6.1, 11.9, math.Pi + 0.1, 0.004},
		{"ring, once round", bhBc + 0.0013, bhBc + 0.29, 2 * math.Pi, 0.01},
		{"ring, twice round", bhBc + 0.00013, bhBc + 0.0029, 3 * math.Pi, 0.01},
	} {
		worst := 0.0
		for k := 0; k <= 40; k++ {
			b := tc.b0 + (tc.b1-tc.b0)*float64(k)/40
			want, got := direct(b, tc.phi), bhU(b, tc.phi)
			if want <= 1/bhRout || want >= 1/bhRin {
				continue // only where the disk is
			}
			e := math.Abs(1/got-1/want) * want
			worst = math.Max(worst, e)
		}
		t.Logf("%s: worst error in r %.2g", tc.name, worst)
		if worst > tc.tol {
			t.Errorf("%s: interpolated r off by %.2g", tc.name, worst)
		}
	}
}

// The first frame (the geodesic table and the lensing map) and later frames are quick.
func TestBlackHoleFrameTimes(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	t0 := time.Now()
	bhTableGet()
	table := time.Since(t0)
	an := proseAnchor(184, 2, 42)
	var s holeScene
	t0 = time.Now()
	s.draw(newDotCanvas(368, 176), an, bhTestState(100, 10), 0)
	first := time.Since(t0)
	const n = 40
	t0 = time.Now()
	for k := 0; k < n; k++ {
		s.draw(newDotCanvas(368, 176), an, bhTestState(100+float64(k), 10), 0)
	}
	each := time.Since(t0) / n
	t.Logf("184×44: table %v, first frame (map) %v, then %v a frame", table, first, each)
}

// TestBlackHoleLongReplay writes a long replay — typing in bursts, idling, Enter now and then —
// to compare the wasm build with native byte for byte:
//
//	DXH_BLACKHOLE_REPLAY=/tmp/bh-native.bin go test ./internal/pixel -run TestBlackHoleLongReplay
//
// A node script plays the same key/send/step script through pixel.wasm with
// web/pixel/pixel-core.js's engine: engine.start('blackhole', cols, rows) per size, the same
// 1,600 ticks, and frame() plus status() every 4th tick.
func TestBlackHoleLongReplay(t *testing.T) {
	path := os.Getenv("DXH_BLACKHOLE_REPLAY")
	if path == "" {
		t.Skip("set DXH_BLACKHOLE_REPLAY=<file>")
	}
	var b []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 1600; s++ {
			if s%200 < 90 && s%3 != 0 {
				mo.Key(false)
				mo.Key(s%7 == 0)
			}
			if s%173 == 60 {
				mo.Send(SceneHole, true)
			}
			mo.Step(SceneHole, true)
			if s%4 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneHole, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(SceneHole, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
