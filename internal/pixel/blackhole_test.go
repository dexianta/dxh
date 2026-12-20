package pixel

import (
	"hash/fnv"
	"image"
	"math"
	"os"
	"sort"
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
	// The camera's journey: stills at the inclinations it passes, per size, and a 3× crop of the
	// face-on ring.
	for _, sz := range bhShotSizes() {
		var s holeScene
		var shots []*image.RGBA
		for _, deg := range []float64{84.5, 75, 60, 40, 20, 90, 96} {
			c := newDotCanvas(sz.cols*2, sz.rows*4)
			s.drawAt(c, sz.an, ambientState{pos: 120, drift: 40}, 0, bhGridK(deg), 0)
			shots = append(shots, dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows))
		}
		writePNG(t, dir+"/bh_journey_"+sz.name+".png", dnaGrid(shots, 4))
		face := shots[4]
		writePNG(t, dir+"/bh_faceon_"+sz.name+".png", face)
		v := bhViewFor(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		ccol, crow := int(v.cx/2)-sz.crop[0], int(v.cy/4)
		half := int(v.s*bhBc*bhStretch/2) + 9
		writePNG(t, dir+"/bh_faceon_zoom_"+sz.name+".png", dnaUpscale(dnaCropCells(face, ccol-half, ccol+half, crow-half/2-2, crow+half/2+3), 3))
	}
	// Enter seen from above (the 20° hold): the hot spot laps the ring.
	for _, sz := range bhShotSizes()[:2] {
		mo := Motion{}
		mo.hole.cam = 0.44 * bhCycle
		mo.Step(SceneHole, true)
		mo.Send(SceneHole, true)
		var ev []*image.RGBA
		for age := 0; age < bhFlareLife; age++ {
			if age%6 == 0 {
				ev = append(ev, bhShot(sz, &mo.hole, mo.state(SceneHole), mo.Tick))
			}
			mo.Step(SceneHole, true)
		}
		writePNG(t, dir+"/bh_enter_faceon_"+sz.name+".png", dnaGrid(ev, 4))
	}
	// The camera gliding (blended maps), every 4th tick while it climbs out of the opening view.
	{
		sz := bhShotSizes()[0]
		mo := Motion{}
		mo.hole.cam = 0.08 * bhCycle
		var frames []*image.RGBA
		for k := 0; k < 12*8; k++ {
			mo.Step(SceneHole, true)
			if k%8 == 0 {
				frames = append(frames, bhShot(sz, &mo.hole, mo.state(SceneHole), mo.Tick))
			}
		}
		writePNG(t, dir+"/bh_glide.png", dnaGrid(frames, 4))
	}
	// A whole camera lap in real time at rest: a frame every 10 s (75 ticks).
	for _, sz := range bhShotSizes()[:2] {
		var mo Motion
		var frames []*image.RGBA
		for k := 0; k <= int(bhCycle/IdleDrift); k++ {
			if k%75 == 0 {
				frames = append(frames, bhShot(sz, &mo.hole, mo.state(SceneHole), mo.Tick))
			}
			mo.Step(SceneHole, true)
		}
		writePNG(t, dir+"/bh_lap_"+sz.name+".png", dnaGrid(frames, 6))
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
	for _, st := range []ambientState{bhTestState(120, 40), {pos: 900, drift: 3, vel: 2, event: 9, eventPos: 880},
		{pos: 120, drift: 40, seed: replaySeed}, {pos: 900, drift: 3, vel: 2, event: 9, eventPos: 880, seed: 0xC0FFEE}} {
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

// Measure flicker in the disk's own frame. Moving the entire lens by even a
// single dot changes most braille cells without changing the gas at all.
func bhDiskFrame(mo *Motion, field bhView) *dotCanvas {
	v := field.lens()
	c := newDotCanvas(v.w, v.h)
	st := mo.state(SceneHole)
	_, k, f := bhCamera(mo.hole.camNow(st))
	mo.hole.drawDisk(c, v, int(v.cx), int(v.cy), st, mo.Tick, k, f, field.ambientDiskFlares(st, float64(mo.Tick)+st.part))
	return c
}

// The disk turns calmly: idle, a small share of lit cells change from tick to tick; typing,
// more, but never a shimmer.
func TestBlackHoleMovesCalmly(t *testing.T) {
	an := CenteredAnchor(180, 56)
	for _, seed := range varietySeeds {
		bhCheckCalm(t, an, seed)
	}
}

func bhCheckCalm(t *testing.T, an spaceAnchor, seed uint32) {
	for _, tc := range []struct {
		name  string
		vel   float64
		limit float64
	}{{"idle", 0, 0.08}, {"typing", 2, 0.3}, {"typing flat out", MaxVel, 0.4}} {
		mo := Motion{Pos: 300, Drift: 20, Seed: seed}
		mo.Vel = tc.vel
		mo.Step(SceneHole, true)
		field := bhViewFor(newDotCanvas(360, 224), an)
		prev := bhDiskFrame(&mo, field).cells()
		var flips, lit float64
		for k := 0; k < 15; k++ {
			mo.Vel = tc.vel
			mo.Step(SceneHole, true)
			cells := bhDiskFrame(&mo, field).cells()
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
		t.Logf("seed %#x, %s: %.1f%% of lit cells change a tick", seed, tc.name, share*100)
		if share > tc.limit {
			t.Fatalf("seed %#x, %s: %.0f%% of lit cells change every tick", seed, tc.name, share*100)
		}
	}
}

// The readout fits the HUD and tells the truth; the toast names Enter. During Enter's hot spot
// it counts the spot's images on screen — all three orders at some point in its lap.
func TestBlackHoleReadoutAndToast(t *testing.T) {
	if !strings.Contains(holeToast, "Enter") || !strings.Contains(Toast(SceneHole), "Enter") {
		t.Fatalf("toast %q", holeToast)
	}
	for _, seed := range varietySeeds {
		bhCheckReadout(t, seed)
	}
}

func bhCheckReadout(t *testing.T, seed uint32) {
	an := CenteredAnchor(120, 40)
	mo := Motion{Pos: 100, Seed: seed}
	check := func(r string) {
		if n := utf8.RuneCountInString(r); n == 0 || n > 28 {
			t.Fatalf("readout %q is %d runes", r, n)
		}
	}
	mo.Frame(SceneHole, 120, 40, an, nil)
	idle := mo.Readout(SceneHole, nil)
	check(idle)
	if !strings.HasPrefix(idle, "i = 84.5° · ISCO orbit ") {
		t.Fatalf("idle readout %q", idle)
	}
	mo.Key(false)
	mo.Step(SceneHole, true)
	check(mo.Readout(SceneHole, nil))
	if r := mo.Readout(SceneHole, nil); !strings.HasPrefix(r, "i = 84.5° · orbit ") || !strings.Contains(r, "×") {
		t.Fatalf("typing readout %q", mo.Readout(SceneHole, nil))
	}
	mo.Send(SceneHole, true)
	most := 0
	for age := 0; age < bhFlareLife; age++ {
		mo.Step(SceneHole, true)
		mo.Frame(SceneHole, 120, 40, an, nil)
		r := mo.Readout(SceneHole, nil)
		check(r)
		if age < bhFlareLife-1 && (!strings.HasPrefix(r, "hot spot · 0.43c") || mo.hole.trivia(mo.state(SceneHole), mo.Tick) != holeSpotNote) {
			t.Fatalf("seed %#x, age %d: the hot spot's readout %q, note %q", seed, age, r, mo.hole.trivia(mo.state(SceneHole), mo.Tick))
		}
		if mo.hole.images(mo.state(SceneHole), mo.hole.spots(mo.state(SceneHole), mo.Tick)) == 3 {
			most = 3
			if !strings.HasSuffix(r, "3 images") {
				t.Fatalf("readout %q", r)
			}
		}
	}
	if most != 3 {
		t.Fatalf("seed %#x: the hot spot never showed in all three images", seed)
	}
	for i := 0; i < 30; i++ {
		mo.Step(SceneHole, true)
	}
	if r := mo.Readout(SceneHole, nil); strings.Contains(r, "hot spot") {
		t.Fatalf("seed %#x: the hot spot outlived its lap: %q", seed, r)
	}
	if n := mo.hole.trivia(mo.state(SceneHole), mo.Tick); n != "" {
		t.Fatalf("seed %#x: the hot spot's note outlived it: %q", seed, n)
	}
	long := Motion{Pos: 2e6, Drift: 5e5, Vel: 1}
	check(long.Readout(SceneHole, nil))
}

// Enter's hot spot is drawn in the picture as it is: the frame keeps its framing (the shadow
// stays black), the spot adds a modest number of dots, and it is gone when its lap ends.
func TestBlackHoleEnterIsInPicture(t *testing.T) {
	for _, seed := range varietySeeds {
		for _, an := range []spaceAnchor{proseAnchor(184, 2, 42), CenteredAnchor(184, 44)} {
			for _, pos := range []float64{100, 137.5, 412} {
				bhCheckEnter(t, an, seed, pos)
			}
		}
	}
}

func bhCheckEnter(t *testing.T, an spaceAnchor, seed uint32, pos float64) {
	mo := Motion{Pos: pos, Seed: seed}
	mo.Step(SceneHole, true)
	mo.Send(SceneHole, true)
	field := bhViewFor(newDotCanvas(368, 176), an)
	v := field.lens()
	var prev *dotCanvas
	worst := 0.0
	for age := 0; age < bhFlareLife+2; age++ {
		mo.Step(SceneHole, true)
		c := bhDiskFrame(&mo, field)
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
	t.Logf("seed %#x, pos %v: at most %.1f%% of lit dots change in a tick during the hot spot's lap", seed, pos, worst*100)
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

// TestBlackHoleLongReplay writes a long replay — a whole camera lap and then some (4,000 ticks:
// idle stretches, typing in bursts, Enter now and then) — to compare the wasm build with native
// byte for byte:
//
//	DXH_BLACKHOLE_REPLAY=/tmp/bh-native.bin go test ./internal/pixel -run TestBlackHoleLongReplay
//
// A node script plays the same key/send/step script through pixel.wasm with
// web/pixel/pixel-core.js's engine: engine.start('blackhole', cols, rows) per size, the same
// ticks, and frame() plus status() every 10th tick.
func TestBlackHoleLongReplay(t *testing.T) {
	path := os.Getenv("DXH_BLACKHOLE_REPLAY")
	if path == "" {
		t.Skip("set DXH_BLACKHOLE_REPLAY=<file>")
	}
	var b []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 4000; s++ {
			if s%400 < 60 && s%3 != 0 {
				mo.Key(false)
				mo.Key(s%7 == 0)
			}
			if s%373 == 60 {
				mo.Send(SceneHole, true)
			}
			mo.Step(SceneHole, true)
			if s%10 != 0 {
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

// Pin the compact opening frame and the original inclination and roll.
func TestBlackHoleOpeningView(t *testing.T) {
	k := bhGridK(bhHomeDeg)
	if bhGridRad(k) != bhIncl || bhGridRoll(k) != bhRoll {
		t.Fatalf("grid %d: i=%v roll=%v", k, bhGridRad(k), bhGridRoll(k))
	}
	for _, tc := range []struct {
		cols, rows int
		an         spaceAnchor
		want       uint64
	}{{120, 40, CenteredAnchor(120, 40), 0xf97cbf0b769ee6c5}, {184, 44, proseAnchor(184, 2, 42), 0x239661be8aed00b5}} {
		var s holeScene
		c := newDotCanvas(tc.cols*2, tc.rows*4)
		s.drawAt(c, tc.an, ambientState{pos: 120, drift: 40, vel: 1.5}, 0, k, 0)
		h := fnv.New64a()
		for i := range c.ink {
			// Hash colours, not material numbers: other scenes' palette blocks shift the numbers.
			hex, _ := MatHex(c.mat[i])
			h.Write(append([]byte{c.ink[i]}, hex...))
		}
		if got := h.Sum64(); got != tc.want {
			t.Errorf("%d×%d: frame hash %#x, want %#x", tc.cols, tc.rows, got, tc.want)
		}
	}
	if deg, _, f := bhCamera(0); deg != bhHomeDeg || f != 0 {
		t.Fatalf("a fresh clock opens at %v° (f=%v)", deg, f)
	}
	// Every showing opens at the same view, whichever hold its lap starts in, and stays there
	// a few seconds.
	for _, seed := range append([]uint32{2, 3, 4, 5, 6, 7, 8, 9}, varietySeeds...) {
		var s holeScene
		st := ambientState{seed: seed}
		for k := 0; k < 25; k++ { // 3 s
			if deg, _, f := bhCamera(s.camNow(st)); deg != bhHomeDeg || f != 0 {
				t.Fatalf("seed %#x, tick %d: the camera is at %v° (f=%v)", seed, k, deg, f)
			}
			s.advance(st, k)
		}
	}
}

// Wherever each Enter's hot spot lights, it shows at once in the arcs: within about a second
// and a half, in both the arc over the top (the far side bent up) and the band under the
// bottom (light that went under the hole), at the opening view and the mirror view below the
// plane.
func TestBlackHoleSpotShowsAtOnceInTheArcs(t *testing.T) {
	for _, sz := range bhShotSizes() {
		v := bhViewFor(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		for _, deg := range []float64{84.5, 96.5} {
			m := bhBuild(v.lens(), bhGridK(deg))
			for _, seed := range varietySeeds {
				for ev := 0; ev < 12; ev++ {
					st := ambientState{seed: seed, eventPos: float64(37 * ev)}
					look := bhFlareLook(st, 50*ev)
					first := -1
					for age := 1; age <= 12 && first < 0; age++ {
						var arc, under int
						for _, e := range m.at {
							if e < 0 {
								continue
							}
							g := m.gas(int(e))
							glow := 0.0
							for _, sp := range look.spots(nil, float64(age)) {
								glow += bhSpotGlow(&g, sp)
							}
							switch {
							case glow <= 0.2 || g.ring:
							case g.ord == 0 && g.phiT > 0.1 && g.phiT < 0.4:
								arc++
							case g.ord == 1:
								under++
							}
						}
						// Lit area scales with the square of the linear size.
						if min(arc, under) >= roundInt(30*bhScale*bhScale) {
							first = age
						}
					}
					if first < 0 {
						t.Fatalf("%s at %v°, seed %#x, Enter %d (%+v): the hot spot never showed in both arcs at once", sz.name, deg, seed, ev, look)
					}
				}
			}
		}
	}
}

// A previewed hot spot (an Enter without a send) keeps its look all through the event, even
// drawn with the tick held still.
func TestBlackHolePreviewSpotKeepsItsLook(t *testing.T) {
	var s holeScene
	var first []bhSpot
	for ev := pixelEventTicks; ev >= 1; ev-- {
		st := ambientState{seed: replaySeed, event: ev, eventPos: 321}
		sp := s.spots(st, 0)
		if len(sp) == 0 {
			t.Fatalf("event %d: no hot spot", ev)
		}
		if first == nil {
			first = sp
		}
		if len(sp) != len(first) || sp[0].warm != first[0].warm || sp[0].phiT-first[0].phiT != float64(bhSpin*float64(pixelEventTicks-ev)/bhFlareLife) {
			t.Fatalf("event %d: the spot re-rolled: %+v, first %+v", ev, sp[0], first[0])
		}
	}
}

// Each Enter's hot spot differs a little at a varied seed, within its bounds; at seed 0 it is the
// classic spot.
func TestBlackHoleSpotVaries(t *testing.T) {
	classic := bhFlareLook(ambientState{eventPos: 880}, 7)
	if classic != (bhLook{phi0: bhFlareStart(880), amp: 1.1, rad: 0.7, w0: 1.4, shear: 2.2}) {
		t.Fatalf("seed 0 should be the classic spot: %+v", classic)
	}
	seen := map[[3]bool]bool{}
	starts := map[int]bool{}
	for _, seed := range varietySeeds[1:] {
		for ev := 0; ev < 40; ev++ {
			st := ambientState{seed: seed, eventPos: float64(11 * ev)}
			l := bhFlareLook(st, 3*ev)
			if l.phi0 < 0.31 || l.phi0 >= 0.43 || l.amp < 0.9 || l.amp > 1.3 || l.rad < 0.5 || l.rad > 0.9 {
				t.Fatalf("seed %#x: a hot spot out of bounds: %+v", seed, l)
			}
			seen[[3]bool{l.twin > 0, l.twin < 0, l.warm}] = true
			starts[int(l.phi0*50)] = true
		}
	}
	if len(seen) < 5 || len(starts) < 5 {
		t.Fatalf("the hot spots hardly vary: %d kinds, %d starts", len(seen), len(starts))
	}
}

// The physics holds at every inclination: seen from below the plane (180° − i) the picture is
// the mirror image, with the same light; face-on there is no left–right Doppler asymmetry; the
// shadow's edge stays at b_c whatever the angle.
func TestBlackHoleEveryAngle(t *testing.T) {
	for _, deg := range []float64{20, 45, 60, 75, 84.5, 89.5} {
		i := deg * math.Pi / 180
		si, ci := math.Sin(i), math.Cos(i)
		sm, cm := math.Sin(math.Pi-i), math.Cos(math.Pi-i)
		for _, p := range [][2]float64{{0, 8}, {0, -8}, {7, 2}, {-6.5, -3}, {0, bhBc + 0.05}, {3, -1.2}, {11, 0.5}} {
			h1, ok1 := bhTraceRay(p[0], p[1], si, ci)
			h2, ok2 := bhTraceRay(p[0], -p[1], sm, cm)
			if ok1 != ok2 || ok1 && (h1.ord != h2.ord || math.Abs(h1.r-h2.r) > 1e-9 || math.Abs(h1.g-h2.g) > 1e-9) {
				t.Errorf("i=%v° %v: %+v %v, mirrored %+v %v", deg, p, h1, ok1, h2, ok2)
			}
		}
	}
	// Face-on (nearly): the same light left and right.
	i := 1 * math.Pi / 180
	for _, x := range []float64{8, 11, 16} {
		l, okl := bhTraceRay(-x, 0.4, math.Sin(i), math.Cos(i))
		r, okr := bhTraceRay(x, 0.4, math.Sin(i), math.Cos(i))
		if !okl || !okr || math.Abs(l.g-r.g)/r.g > 0.02 || math.Abs(l.r-r.r) > 1e-6 {
			t.Errorf("face-on x=%v: left %+v right %+v", x, l, r)
		}
	}
	// The shadow and its photon ring, at every angle: along every direction on the screen, no
	// light that went round the hole shows inside b_c; and just outside it — unless the disk in
	// front covers it — there is light that went round, within the width drawn as the ring.
	for _, deg := range []float64{20, 45, 60, 84.5, 90, 96} {
		k := bhGridK(deg)
		si, ci := math.Sin(bhGridRad(k)), math.Cos(bhGridRad(k))
		_, _, ringW := bhGridLook(bhView{s: 5}, k)
		for psi := 0.0; psi < 2*math.Pi; psi += 0.1 {
			cp, sp := math.Cos(psi), math.Sin(psi)
			if h, ok := bhTraceRay(cp*(bhBc-0.02), sp*(bhBc-0.02), si, ci); ok && h.ord > 0 {
				t.Errorf("i=%v° ψ=%.2f: light that went round the hole inside the shadow", deg, psi)
			}
			covered, ring := false, false
			for db := 1e-4; db <= ringW; db *= 1.25 {
				h, ok := bhTraceRay(cp*(bhBc+db), sp*(bhBc+db), si, ci)
				covered = covered || ok && h.ord == 0
				ring = ring || ok && h.ord > 0
			}
			if !covered && !ring {
				t.Errorf("i=%v° ψ=%.2f: no photon ring within %.2f M of b_c", deg, psi, ringW)
			}
		}
	}
}

// The standing notes stay true wherever a showing's camera lap starts: idle, the note about
// the big arc over the top never shows while the camera is below the disk's plane (where the
// arc hangs underneath).
func TestBlackHoleNotesMatchTheCamera(t *testing.T) {
	for _, seed := range append([]uint32{2, 3, 4, 5}, varietySeeds...) {
		mo := Motion{Seed: seed}
		for k := 0; k < 2*int(bhCycle/IdleDrift); k++ {
			mo.Step(SceneHole, true)
			_, note := mo.triviaNow(SceneHole)
			if !strings.Contains(note, "over the top") {
				continue
			}
			if deg, _, _ := bhCamera(mo.hole.camNow(mo.state(SceneHole))); deg > 90 {
				t.Fatalf("seed %#x, tick %d: %q shows with the camera at %.1f°", seed, mo.Tick, note, deg)
			}
		}
	}
}

// The camera stays locked at the iconic near-edge-on angle (84.5°) instead of tilting into a
// flat ring or bobbing across the sky.
func TestBlackHoleCameraJourney(t *testing.T) {
	for k := 0; k <= 2000; k++ {
		if d := bhCamDeg(float64(k) / 2000); math.Abs(d-bhHomeDeg) > 1e-9 {
			t.Fatalf("p=%.5f: camera drifted to %.3f°, want steady %.1f°", float64(k)/2000, d, bhHomeDeg)
		}
	}
	sum := 0.0
	for _, l := range bhJourney {
		sum += l.share
	}
	if math.Abs(sum-1) > 1e-12 {
		t.Fatalf("legs add up to %v", sum)
	}
}

// Tracing ahead in advance changes nothing: the frames are the same as tracing on demand.
func TestBlackHoleTracingAheadIsInvisible(t *testing.T) {
	for _, seed := range []uint32{0, replaySeed, 0xBADC0DE} {
		bhCheckTracingAhead(t, seed)
	}
}

func bhCheckTracingAhead(t *testing.T, seed uint32) {
	an := CenteredAnchor(120, 40)
	a, b := Motion{Seed: seed}, Motion{Seed: seed}
	a.hole.cam, b.hole.cam = 0.2*bhCycle, 0.2*bhCycle // on the way from the opening view to 60° (seed 0)
	for k := 0; k < 120; k++ {
		a.Step(SceneHole, true)
		b.Step(SceneHole, true)
		b.hole = holeScene{cam: b.hole.cam} // b forgets its maps: every frame traced from scratch
		fa, _ := a.Frame(SceneHole, 120, 40, an, nil)
		fb, _ := b.Frame(SceneHole, 120, 40, an, nil)
		for j := range fa {
			if fa[j] != fb[j] {
				t.Fatalf("seed %#x, tick %d: frames differ at cell %d", seed, k, j)
			}
		}
	}
}

// A whole camera lap at 184×44, idle: the time each tick spends tracing ahead (advance) and
// drawing, and how much of the picture changes from tick to tick as the camera moves.
func TestBlackHoleCameraLapTimes(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	an := proseAnchor(184, 2, 42)
	var mo Motion
	mo.Frame(SceneHole, 184, 44, an, nil)
	traced := mo.hole.traced
	n := int(bhCycle/IdleDrift) + 10
	var ticks []time.Duration
	var flips, lit float64
	worstShare := 0.0
	field := bhViewFor(newDotCanvas(368, 176), an)
	prev := bhDiskFrame(&mo, field).cells()
	for k := 0; k < n; k++ {
		t0 := time.Now()
		mo.Step(SceneHole, true)
		mo.Frame(SceneHole, 184, 44, an, nil)
		ticks = append(ticks, time.Since(t0))
		cells := bhDiskFrame(&mo, field).cells()
		var f, l float64
		for j := range cells {
			if cells[j].Bits != 0 || prev[j].Bits != 0 {
				l++
				if cells[j] != prev[j] {
					f++
				}
			}
		}
		flips += f
		lit += l
		worstShare = math.Max(worstShare, f/l)
		prev = cells
	}
	var sum time.Duration
	for _, d := range ticks {
		sum += d
	}
	sorted := append([]time.Duration(nil), ticks...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	t.Logf("lap of %d ticks (advance + frame): mean %v, p99 %v, max %v; %.1f%% of lit cells change a tick (worst %.1f%%)",
		n, sum/time.Duration(n), sorted[n*99/100], sorted[n-1], 100*flips/lit, 100*worstShare)
	if d := mo.hole.traced - traced; d != 0 {
		t.Fatalf("draw had to trace %d rows itself: advance isn't tracing ahead", d)
	}
	// The camera's fastest moments (≈0.29° a tick at rest) change up to about two fifths of the lit
	// cells: the disk visibly reshaping, structures carried from tick to tick (consecutive-tick
	// crops show no boiling), as typing flat out spins the disk.
	if worstShare > 0.5 || flips/lit > 0.2 {
		t.Fatalf("idle, %.0f%% of lit cells change a tick on average, %.0f%% at worst", 100*flips/lit, 100*worstShare)
	}
}

// The black hole stays anchored in the vertical (and horizontal) center of the open column
// without bobbing or invalidating its cached lensing map.
func TestBlackHoleDrift(t *testing.T) {
	for _, sz := range bhShotSizes() {
		c := newDotCanvas(sz.cols*2, sz.rows*4)
		field := bhViewFor(c, sz.an)
		fit := math.Min(float64(field.w)/(2*bhHalfW*bhStretch), float64(field.h)/(2*bhHalfH))
		if field.s > 0.4*fit || field.s < 1 {
			t.Fatalf("%s: wrong lens scale %.2f (full size %.2f)", sz.name, field.s, fit)
		}
		wantX, wantY := math.Round(field.cx), math.Round(field.cy)
		for _, seed := range varietySeeds {
			st := ambientState{seed: seed}
			for i := 0; i <= 900; i += 15 {
				v := field.move(st, float64(i))
				if v.cx != wantX || v.cy != wantY {
					t.Fatalf("%s: black hole moved to (%.1f, %.1f), want anchored (%.1f, %.1f)", sz.name, v.cx, v.cy, wantX, wantY)
				}
			}
		}
		var scene holeScene
		scene.draw(c, sz.an, ambientState{}, 0)
		initial := scene.traced
		for tick := 1; tick <= 100; tick += 5 {
			clear(c.ink)
			clear(c.mat)
			scene.draw(c, sz.an, ambientState{}, tick)
			v := field.move(ambientState{}, float64(tick))
			if c.at(int(v.cx), int(v.cy-3*v.s)) != inkNone {
				t.Fatalf("%s: shadow lost at tick %d", sz.name, tick)
			}
		}
		if scene.traced != initial {
			t.Fatalf("%s: steady black hole retraced %d rows", sz.name, scene.traced-initial)
		}
	}
}

func TestBlackHoleCaptures(t *testing.T) {
	c := newDotCanvas(240, 160)
	field := bhViewFor(c, CenteredAnchor(120, 40))
	kinds := map[int]bool{}
	sawImpactFlare := false
	for slot := 0; slot < 20; slot++ {
		st := ambientState{}
		p, ok := field.visitor(st, float64(slot*bhSlot+45))
		if !ok {
			t.Fatalf("missing pass %d", slot)
		}
		kinds[p.kind] = true
		if _, ok := field.visitor(st, p.start-1); ok {
			t.Fatal("no quiet interval before approach")
		}
		if _, ok := field.visitor(st, p.start+p.duration+bhTail+0.1); ok {
			t.Fatal("tail outlived encounter")
		}
		if !p.slingshot {
			// Captured bodies spiral monotonically into the rim and ignite an accretion flare.
			previous := math.Inf(1)
			for step := 0; step <= 20; step++ {
				u := float64(step) / 20
				now := p.start + u*p.duration
				v := field.move(st, now)
				x, y := p.point(v, u)
				r := math.Hypot((x-v.cx)/bhStretch, y-v.cy)
				if r >= previous || (step == 20 && math.Abs(r-bhBc*v.s) > 1e-8) {
					t.Fatalf("pass %d: radius %.3f at %.2f", slot, r, u)
				}
				previous = r
				clear(c.ink)
				field.drawPass(c, v, st, now)
				n := 0
				for k, ink := range c.ink {
					if ink == inkNone {
						continue
					}
					n++
					dx := float64(k%c.w) + 0.5 - v.cx
					dy := float64(k/c.w) + 0.5 - v.cy
					if math.Hypot(dx/bhStretch, dy) < bhBc*v.s {
						t.Fatalf("pass %d: fragment inside the shadow", slot)
					}
				}
				if step == 0 && n != 0 || step == 10 && n < 8 || step == 20 && n == 0 {
					t.Fatalf("pass %d: %d visible dots at %.2f", slot, n, u)
				}
			}
			impactNow := p.start + 0.92*p.duration
			if flares := field.ambientDiskFlares(st, impactNow); len(flares) > 0 {
				sawImpactFlare = true
			}
			continue
		}
		// Slingshot ships dive to periapsis outside the photon sphere and escape back out.
		v := field.move(st, p.start)
		rStart := math.Hypot((func() float64 { x, _ := p.point(v, 0); return x }()-v.cx)/bhStretch, func() float64 { _, y := p.point(v, 0); return y }()-v.cy)
		rPeri := math.Hypot((func() float64 { x, _ := p.point(v, 0.5); return x }()-v.cx)/bhStretch, func() float64 { _, y := p.point(v, 0.5); return y }()-v.cy)
		rEnd := math.Hypot((func() float64 { x, _ := p.point(v, 1); return x }()-v.cx)/bhStretch, func() float64 { _, y := p.point(v, 1); return y }()-v.cy)
		if !(rPeri < rStart*0.6 && rEnd > rPeri*1.6 && rPeri > bhBc*v.s*2) {
			t.Fatalf("slingshot pass %d: bad radii start=%.1f peri=%.1f end=%.1f", slot, rStart, rPeri, rEnd)
		}
		clear(c.ink)
		field.drawPass(c, v, st, p.start+0.5*p.duration)
		n := 0
		for _, ink := range c.ink {
			if ink != inkNone {
				n++
			}
		}
		if n < 8 {
			t.Fatalf("slingshot pass %d: expected visible ship at periapsis, got %d dots", slot, n)
		}
	}
	if len(kinds) != 4 {
		t.Fatalf("expected all 4 visitor kinds (comet, rock, satellite, slingshot ship), saw %d", len(kinds))
	}
	if !sawImpactFlare {
		t.Fatal("expected captured visitor to trigger an ambient accretion-disk flare")
	}
}

func TestBlackHoleCosmicSceneElements(t *testing.T) {
	c := newDotCanvas(240, 160)
	field := bhViewFor(c, CenteredAnchor(120, 40))
	st := ambientState{pos: 100, drift: 20}
	v := field.move(st, 0)

	// 1. Companion star & tidal stream orbit cleanly outside the black hole shadow (both back and front).
	compFront, compBack := false, false
	minCompX, maxCompX := 1e9, -1e9
	for tick := 0; tick < int(bhCompanionPeriod); tick += 40 {
		sx, _, _, front, ok := field.companionPos(v, st, float64(tick))
		if !ok {
			t.Fatalf("missing companion star at tick %d", tick)
		}
		if front {
			compFront = true
		} else {
			compBack = true
		}
		if sx < minCompX {
			minCompX = sx
		}
		if sx > maxCompX {
			maxCompX = sx
		}
		clear(c.ink)
		field.drawCompanion(c, v, st, float64(tick), front)
		compDots := 0
		for k, ink := range c.ink {
			if ink == inkNone {
				continue
			}
			compDots++
			dx := float64(k%c.w) + 0.5 - v.cx
			dy := float64(k/c.w) + 0.5 - v.cy
			if math.Hypot(dx/bhStretch, dy) < bhBc*v.s {
				t.Fatalf("companion or tidal stream drew inside the black hole shadow at tick %d", tick)
			}
		}
		if compDots < 40 {
			t.Fatalf("expected visible companion star and tidal stream at tick %d, got %d dots", tick, compDots)
		}
	}
	if !compFront || !compBack || maxCompX-minCompX < 40 {
		t.Fatalf("companion star must orbit around the hole (front=%v back=%v span=%.1f)", compFront, compBack, maxCompX-minCompX)
	}

	// 2. Orbiting crescent world passes both behind (front=false) and in front (front=true) of the disk.
	sawFront, sawBack := false, false
	for tick := 0; tick < int(bhPlanetPeriod); tick += 15 {
		_, _, _, front, ok := field.planetOrbit(v, st, float64(tick))
		if !ok {
			t.Fatalf("missing planet at tick %d", tick)
		}
		if front {
			sawFront = true
		} else {
			sawBack = true
		}
	}
	if !sawFront || !sawBack {
		t.Fatalf("planet must orbit both in front and behind disk: front=%v back=%v", sawFront, sawBack)
	}

	// 3. Polar jets strengthen when Enter or an infall flare powers them.
	clear(c.ink)
	v.drawJets(c, st, 10, 0)
	quiet := 0
	for _, ink := range c.ink {
		if ink != inkNone {
			quiet++
		}
	}
	clear(c.ink)
	v.drawJets(c, st, 10, 0.9)
	flaring := 0
	for _, ink := range c.ink {
		if ink != inkNone {
			flaring++
		}
	}
	if flaring <= quiet {
		t.Fatalf("expected polar jets to strengthen on flare: quiet=%d flaring=%d", quiet, flaring)
	}
}
