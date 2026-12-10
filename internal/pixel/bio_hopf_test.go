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

type hopfShotSize struct {
	name       string
	cols, rows int
	an         spaceAnchor
	crop       [2]int // columns shown
}

func hopfShotSizes() []hopfShotSize {
	return []hopfShotSize{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 42), [2]int{112, 184}},
		{"narrow", 100, 30, proseAnchor(100, 2, 27), [2]int{0, 100}},
	}
}

func hopfShot(sz hopfShotSize, s *hopfBio, st ambientState) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	s.draw(c, sz.an, st, 0)
	return dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestHopfStrip renders the hopf scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/math-hopf go test ./internal/pixel -run TestHopfStrip
//
// a still and a 3× crop, a slow stretch at rest then typing, and Enter frame by frame, at
// gallery size, in the TUI's right-hand column and on a narrow terminal.
func TestHopfStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range hopfShotSizes() {
		var s hopfBio
		still := hopfShot(sz, &s, ambientState{pos: 120, drift: 40})
		writePNG(t, dir+"/hopf_still_"+sz.name+".png", still)
		b := still.Bounds()
		zoom := dnaCropCells(still, b.Dx()/8/2-16, b.Dx()/8/2+16, sz.rows/2-10, sz.rows/2+10)
		writePNG(t, dir+"/hopf_zoom_"+sz.name+".png", dnaUpscale(zoom, 3))
		inset := dnaCropCells(still, 0, 20, sz.rows-12, sz.rows)
		writePNG(t, dir+"/hopf_inset_"+sz.name+".png", dnaUpscale(inset, 3))

		per := 4
		if sz.name == "column" {
			per = 6
		}
		var idle []*image.RGBA
		mo := Motion{Pos: 100}
		for i := 0; i < 8; i++ {
			for k := 0; k < 60; k++ {
				if i >= 4 {
					mo.Key(false)
				}
				mo.Step(SceneHopf, true)
			}
			idle = append(idle, hopfShot(sz, &mo.bio.hopf, mo.state(SceneHopf)))
		}
		writePNG(t, dir+"/hopf_motion_"+sz.name+".png", dnaGrid(idle, per))

		var ev []*image.RGBA
		mo = Motion{Pos: 100}
		for i := 0; i < 10; i++ {
			mo.Step(SceneHopf, true)
		}
		mo.Send(SceneHopf, true)
		for age := 0; age <= hopfEvEnd; age++ {
			switch age {
			case 0, 2, 4, 6, 8, 10, 12, 13, 14, 16, 18, 20, 23, 26, 30, 34:
				ev = append(ev, hopfShot(sz, &mo.bio.hopf, mo.state(SceneHopf)))
			}
			mo.Step(SceneHopf, true)
		}
		en := 4
		if sz.name == "column" {
			en = 8
		}
		writePNG(t, dir+"/hopf_enter_"+sz.name+".png", dnaGrid(ev, en))
	}
}

// TestHopfOne writes one still at DXH_BIO_POS / DXH_BIO_DRIFT (and Enter age DXH_BIO_AGE).
func TestHopfOne(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" || os.Getenv("DXH_BIO_POS") == "" {
		t.Skip("set DXH_BIO_STRIP and DXH_BIO_POS")
	}
	pos, _ := strconv.ParseFloat(os.Getenv("DXH_BIO_POS"), 64)
	drift, _ := strconv.ParseFloat(os.Getenv("DXH_BIO_DRIFT"), 64)
	for _, sz := range hopfShotSizes() {
		var s hopfBio
		st := ambientState{pos: pos, drift: drift, eventPos: pos}
		if a := os.Getenv("DXH_BIO_AGE"); a != "" {
			s.send(st, 0)
			n, _ := strconv.Atoi(a)
			for i := 0; i < n; i++ {
				s.advance(st, i)
			}
		}
		img := hopfShot(sz, &s, st)
		writePNG(t, dir+"/hopf_one_"+sz.name+".png", img)
		b := img.Bounds()
		zoom := dnaCropCells(img, b.Dx()/8/2-16, b.Dx()/8/2+16, sz.rows/2-10, sz.rows/2+10)
		writePNG(t, dir+"/hopf_one_zoom_"+sz.name+".png", dnaUpscale(zoom, 3))
	}
}

// Every point of every drawn fibre circle lies over its base point, at any pose.
func TestHopfFibresMapToTheirBasePoint(t *testing.T) {
	for _, st := range []ambientState{{}, {pos: 120, drift: 40}, {pos: 3e4, drift: 777}, {pos: 2e6, drift: 5e5}} {
		pose := hopfPoseAt(st)
		for i, f := range hopfBases(pose) {
			if f.ring == hopfSouth {
				continue
			}
			hc := hopfFibreCircle(f.base)
			for k := 0; k < 24; k++ {
				p := hopfUnstereo(hc.at(2 * 3.14159265 * float64(k) / 24))
				b := hopfMap(p)
				if d := b.sub(f.base).length(); d > 1e-9 {
					t.Fatalf("fibre %d: point %d maps to %v, not its base %v (off %.2g)", i, k, b, f.base, d)
				}
			}
		}
	}
}

// hopfTestStates are poses to check the mathematics at: fresh, part way, and long-running.
var hopfTestStates = []ambientState{{}, {pos: 120, drift: 40}, {pos: 3e4, drift: 777}, {pos: 2e6, drift: 5e5}}

// Every fibre is a great circle of S³: each point of its image, lifted back, is e^{iξ} times
// the base point's lift — |⟨p, u⟩_ℂ| = 1.
func TestHopfFibresAreGreatCircles(t *testing.T) {
	for _, st := range hopfTestStates {
		for i, f := range hopfBases(hopfPoseAt(st)) {
			if f.ring == hopfSouth {
				continue
			}
			u := hopfLift(f.base)
			hc := hopfFibreCircle(f.base)
			for k := 0; k < 24; k++ {
				p := hopfUnstereo(hc.at(2 * math.Pi * float64(k) / 24))
				// ⟨p, u⟩ = z1·ū1 + z2·ū2
				re := p.x1*u.x1 + p.y1*u.y1 + p.x2*u.x2 + p.y2*u.y2
				im := p.y1*u.x1 - p.x1*u.y1 + p.y2*u.x2 - p.x2*u.y2
				if d := math.Abs(math.Hypot(re, im) - 1); d > 1e-9 {
					t.Fatalf("fibre %d: point %d is off the great circle (|⟨p,u⟩| − 1 = %.2g)", i, k, d)
				}
			}
		}
	}
}

// hopfGauss is Gauss's linking integral of two closed curves, sampled n times each.
func hopfGauss(a, b func(s float64) cv3, n int) float64 {
	pa, pb := make([]cv3, n), make([]cv3, n)
	da, db := make([]cv3, n), make([]cv3, n)
	h := 2 * math.Pi / float64(n)
	for k := 0; k < n; k++ {
		s := float64(k) * h
		pa[k], pb[k] = a(s), b(s)
		da[k] = a(s + h/2).sub(a(s - h/2))
		db[k] = b(s + h/2).sub(b(s - h/2))
	}
	sum := 0.0
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			r := pa[i].sub(pb[j])
			l := r.length()
			sum += r.dot(da[i].cross(db[j])) / (l * l * l)
		}
	}
	return sum / (4 * math.Pi)
}

// Any two fibres link exactly once: Gauss's integral is ±1 for every pair drawn (the same
// sign throughout — the Hopf invariant), the straight fibre (the axis, a circle through
// infinity) is wound round once by every other, and the disc test Enter uses agrees.
func TestHopfEveryTwoFibresLinkOnce(t *testing.T) {
	for _, st := range hopfTestStates[:3] {
		bases := hopfBases(hopfPoseAt(st))
		var circ []hopfCircle
		var curve []func(s float64) cv3
		for _, f := range bases {
			if f.ring == hopfSouth {
				continue
			}
			// Each circle oriented the way e^{iξ} runs along the fibre.
			hc := hopfFibreCircle(f.base)
			u := hopfLift(f.base)
			p0, p1 := hopfStereo(u), hopfStereo(hopfOnFibre(u, 1e-5))
			s0 := hc.angleOf(p0)
			dir := 1.0
			if p1.sub(p0).dot(hc.e2.mul(math.Cos(s0)).madd(hc.e1, -math.Sin(s0))) < 0 {
				dir = -1
			}
			circ = append(circ, hc)
			curve = append(curve, func(s float64) cv3 { return hc.at(dir * s) })
		}
		sign := 0.0
		for i := range circ {
			for j := i + 1; j < len(circ); j++ {
				lk := hopfGauss(curve[i], curve[j], 160)
				if math.Abs(math.Abs(lk)-1) > 0.05 {
					t.Fatalf("fibres %d and %d: linking number %.3f, want ±1", i, j, lk)
				}
				if sign == 0 {
					sign = math.Copysign(1, lk)
				} else if math.Copysign(1, lk) != sign {
					t.Fatalf("fibres %d and %d link the other way round (%.3f)", i, j, lk)
				}
				if n, _ := hopfLinks(circ[i], circ[j]); n != 1 && n != -1 {
					t.Fatalf("fibres %d and %d: %d passes through the disc, want exactly one", i, j, n)
				}
			}
			// Round the axis: the angle round it grows by one turn.
			wind, prev := 0.0, 0.0
			for k := 0; k <= 200; k++ {
				p := circ[i].at(2 * math.Pi * float64(k) / 200)
				a := math.Atan2(p.y, p.x)
				if k > 0 {
					wind += math.Remainder(a-prev, 2*math.Pi)
				}
				prev = a
			}
			if math.Abs(math.Abs(wind)-2*math.Pi) > 1e-6 {
				t.Fatalf("fibre %d winds %.3f turns round the axis, want one", i, wind/(2*math.Pi))
			}
		}
	}
}

// Unleaned, the fibres over a circle of latitude θ lie on the torus of revolution with major
// radius 1/cos(θ/2) and minor tan(θ/2), each winding once round its tube: Villarceau circles.
func TestHopfFibresAreVillarceauCircles(t *testing.T) {
	pose := hopfPoseAt(ambientState{pos: 777})
	pose.tilt = 0
	for _, f := range hopfBases(pose) {
		if f.ring < 0 {
			continue
		}
		th := hopfRingSpecs[f.ring].theta
		R, r := 1/math.Cos(th/2), math.Tan(th/2)
		hc := hopfFibreCircle(f.base)
		if math.Abs(hc.r-R) > 1e-9 || math.Abs(hc.c.length()-r) > 1e-9 {
			t.Fatalf("ring %d: circle radius %.4f centre %.4f out, want %.4f and %.4f", f.ring, hc.r, hc.c.length(), R, r)
		}
		wind, prev := 0.0, 0.0
		for k := 0; k <= 240; k++ {
			p := hc.at(2 * math.Pi * float64(k) / 240)
			rho := math.Hypot(p.x, p.y)
			if d := math.Hypot(rho-R, p.z) - r; math.Abs(d) > 1e-9 {
				t.Fatalf("ring %d: a fibre leaves its torus by %.2g", f.ring, d)
			}
			a := math.Atan2(p.z, rho-R)
			if k > 0 {
				wind += math.Remainder(a-prev, 2*math.Pi)
			}
			prev = a
		}
		if math.Abs(math.Abs(wind)-2*math.Pi) > 1e-6 {
			t.Fatalf("ring %d: a fibre winds %.3f times round the tube, want once", f.ring, wind/(2*math.Pi))
		}
	}
	// The north pole's fibre is the unit circle; the circle over θ has radius 1/cos(θ/2).
	if hc := hopfFibreCircle(cv3{0, 0, 1}); math.Abs(hc.r-1) > 1e-12 || hc.c.length() > 1e-12 {
		t.Fatalf("north pole's fibre: radius %.3g centre %v", hc.r, hc.c)
	}
}

func TestHopfMaterialsAndToast(t *testing.T) {
	for _, m := range append(hopfVivids[:], hopfPales[:]...) {
		if h, ok := MatHex(m); !ok || h == "" {
			t.Fatalf("material %d has no colour", m)
		}
	}
	if !strings.HasPrefix(Toast(SceneHopf), "✦ hopf · ") || !strings.Contains(Toast(SceneHopf), "Enter") {
		t.Fatalf("toast %q", Toast(SceneHopf))
	}
}

func TestHopfDrawIsPure(t *testing.T) {
	var mo Motion
	for i := 0; i < 30; i++ {
		mo.Key(false)
		mo.Step(SceneHopf, true)
	}
	mo.Send(SceneHopf, true)
	for i := 0; i < 15; i++ {
		mo.Step(SceneHopf, true)
	}
	for _, sz := range hopfShotSizes() {
		a, _ := mo.Frame(SceneHopf, sz.cols, sz.rows, sz.an, nil)
		b, _ := mo.Frame(SceneHopf, sz.cols, sz.rows, sz.an, nil)
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("%s: frame changed without a tick at cell %d", sz.name, i)
			}
		}
	}
}

// A fresh scene shows the whole structure straight away, at every size.
func TestHopfOpensLit(t *testing.T) {
	for _, sz := range hopfShotSizes() {
		var mo Motion
		cells, _ := mo.Frame(SceneHopf, sz.cols, sz.rows, sz.an, nil)
		lit := 0
		for _, c := range cells {
			if c.Bits != 0 && c.Mat != matNone {
				lit++
			}
		}
		if lit < 200 {
			t.Fatalf("%s: only %d coloured cells on a fresh scene", sz.name, lit)
		}
	}
}

func TestHopfReadout(t *testing.T) {
	seen := map[string]bool{}
	check := func(mo *Motion) {
		got := mo.Readout(SceneHopf, nil)
		if n := len([]rune(got)); n == 0 || n > 28 {
			t.Fatalf("readout %q (%d runes)", got, n)
		}
		seen[got] = true
	}
	for _, mo := range []Motion{{}, {Pos: 300, Drift: 30}, {Pos: 2e6, Drift: 5e5}, {Pos: 7e7}} {
		check(&mo)
	}
	mo := Motion{}
	for i := 0; i < 900; i++ {
		mo.Step(SceneHopf, true)
		check(&mo)
	}
	mo.Send(SceneHopf, true)
	for i := 0; i <= hopfEvEnd; i++ {
		check(&mo)
		mo.Step(SceneHopf, true)
	}
	for _, want := range []string{"S³ → S² · 36 great circles", "any two fibres link once", "linked exactly once"} {
		if !seen[want] {
			t.Fatalf("never read %q (saw %v)", want, seen)
		}
	}
}

// Enter stays in the picture: the same framing, the pair lit — fibre a white, b in its own
// colour — and over within a few seconds, back to the same picture it would have been.
func TestHopfEnterLightsALinkedPairInPlace(t *testing.T) {
	for _, seed := range varietySeeds {
		t.Run(fmt.Sprintf("seed %x", seed), func(t *testing.T) { testHopfEnter(t, seed) })
	}
}

func testHopfEnter(t *testing.T, seed uint32) {
	t.Helper()
	sz := hopfShotSizes()[0]
	mo, plain := Motion{Seed: seed}, Motion{Seed: seed}
	for i := 0; i < 40; i++ {
		mo.Step(SceneHopf, true)
		plain.Step(SceneHopf, true)
	}
	mo.Send(SceneHopf, true)
	plain.Vel = mo.Vel // Enter's surge of speed, without the moment
	sy := mo.bio.hopf.story
	if !sy.on || sy.a == sy.b {
		t.Fatalf("Enter picked %+v", sy)
	}
	bases := hopfBases(hopfPoseAt(mo.state(SceneHopf)))
	if n, _ := hopfLinks(hopfFibreCircle(bases[sy.a].base), hopfFibreCircle(bases[sy.b].base)); n*n != 1 {
		t.Fatalf("the pair should link once, got %d", n)
	}
	g0 := hopfFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an, hopfPoseAt(mo.state(SceneHopf)))
	white := 0
	for age := 0; age <= hopfEvEnd+1; age++ {
		mo.Step(SceneHopf, true)
		plain.Step(SceneHopf, true)
		g := hopfFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an, hopfPoseAt(mo.state(SceneHopf)))
		if g.s != g0.s || g.cx != g0.cx || g.cy != g0.cy {
			t.Fatalf("Enter moved the framing at age %d", age)
		}
		if age == hopfEvBFull {
			cells, _ := mo.Frame(SceneHopf, sz.cols, sz.rows, sz.an, nil)
			for _, c := range cells {
				if c.Bits != 0 && c.Ink == inkLight && c.Mat == matFlash {
					white++
				}
			}
		}
	}
	if white < 15 {
		t.Fatalf("fibre a should be lit white (%d cells)", white)
	}
	a, _ := mo.Frame(SceneHopf, sz.cols, sz.rows, sz.an, nil)
	b, _ := plain.Frame(SceneHopf, sz.cols, sz.rows, sz.an, nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("after Enter the picture differs from one without it at cell %d", i)
		}
	}
	if float64(hopfEvEnd)*0.12 > 5 {
		t.Fatalf("Enter lasts %.1f s: keep it brief", float64(hopfEvEnd)*0.12)
	}
}

// Calm and smooth: at rest the fibres creep (well under a dot a tick); typing drives them
// visibly but without strobing.
func TestHopfMovesCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range hopfShotSizes() {
		for _, tc := range []struct {
			vel, maxMove, maxFlip float64
		}{{0, 0.6, 0.12}, {MaxVel, 2.2, 0.33}} {
			for _, start := range []float64{0, 777, 5e4} {
				mo := Motion{Pos: start}
				for i := 0; i < 20; i++ {
					mo.Vel = tc.vel
					mo.Step(SceneHopf, true)
				}
				prev, _ := mo.Frame(SceneHopf, sz.cols, sz.rows, sz.an, nil)
				var flips, lit, worst float64
				for k := 0; k < 20; k++ {
					st0 := mo.state(SceneHopf)
					mo.Vel = tc.vel
					mo.Step(SceneHopf, true)
					st1 := mo.state(SceneHopf)
					worst = math.Max(worst, hopfMoved(sz, st0, st1))
					cells, _ := mo.Frame(SceneHopf, sz.cols, sz.rows, sz.an, nil)
					for j := range cells {
						if cells[j].Bits != 0 || prev[j].Bits != 0 {
							lit++
							if cells[j].Ink != prev[j].Ink || cells[j].Mat != prev[j].Mat {
								flips++
							}
						}
					}
					prev = cells
				}
				if worst > tc.maxMove {
					t.Errorf("%s vel %.1f: moves %.2f dots a tick, want at most %.1f", sz.name, tc.vel, worst, tc.maxMove)
				}
				if share := flips / lit; share > tc.maxFlip {
					t.Errorf("%s vel %.1f: %.0f%% of lit cells change every tick", sz.name, tc.vel, share*100)
				}
				if start == 0 {
					t.Logf("%s vel %.1f: %.2f dots/tick, %.0f%% cells change", sz.name, tc.vel, worst, flips/lit*100)
				}
			}
		}
	}
}

// hopfMoved is how far (dots) any fibre point moves on screen between two states.
func hopfMoved(sz hopfShotSize, st0, st1 ambientState) float64 {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	p0, p1 := hopfPoseAt(st0), hopfPoseAt(st1)
	g0, g1 := hopfFrame(c, sz.an, p0), hopfFrame(c, sz.an, p1)
	b0, b1 := hopfBases(p0), hopfBases(p1)
	worst := 0.0
	for i := range b0 {
		if b0[i].ring == hopfSouth {
			continue
		}
		h0, h1 := hopfFibreCircle(b0[i].base), hopfFibreCircle(b1[i].base)
		for k := 0; k < 24; k++ {
			x0, y0, _, _ := g0.project(h0.at(2 * math.Pi * float64(k) / 24))
			// The nearest point of the circle a tick on.
			best := math.Inf(1)
			for j := 0; j < 360; j++ {
				x1, y1, _, _ := g1.project(h1.at(2 * math.Pi * float64(j) / 360))
				best = math.Min(best, math.Hypot((x1-x0)/hopfAspect, y1-y0))
			}
			worst = math.Max(worst, best)
		}
	}
	return worst
}

// The structure stays inside the open area at every pose (its edges only fade).
func TestHopfFitsTheOpenArea(t *testing.T) {
	for _, sz := range hopfShotSizes() {
		c := newDotCanvas(sz.cols*2, sz.rows*4)
		for _, st := range hopfTestStates {
			for k := 0; k < 40; k++ {
				st := st
				st.drift += float64(k) * 7.3
				pose := hopfPoseAt(st)
				g := hopfFrame(c, sz.an, pose)
				for _, f := range hopfBases(pose) {
					if f.ring == hopfSouth {
						continue
					}
					hc := hopfFibreCircle(f.base)
					for j := 0; j < 96; j++ {
						x, y, _, _ := g.project(hc.at(2 * math.Pi * float64(j) / 96))
						if x < g.left-3 || x > g.right+3 || y < g.top-3 || y > g.bottom+3 {
							t.Fatalf("%s drift %.0f: a fibre reaches (%.0f, %.0f), outside [%.0f, %.0f]×[%.0f, %.0f]",
								sz.name, st.drift, x, y, g.left, g.right, g.top, g.bottom)
						}
					}
				}
			}
		}
	}
}

func TestHopfIsQuick(t *testing.T) {
	best := func(n int, f func()) time.Duration {
		b := time.Duration(math.MaxInt64)
		for i := 0; i < n; i++ {
			t0 := time.Now()
			f()
			b = min(b, time.Since(t0))
		}
		return b
	}
	first := best(3, func() {
		var mo Motion
		mo.Frame(SceneHopf, 184, 44, proseAnchor(184, 2, 42), nil)
	})
	mo := Motion{Pos: 300, Drift: 30}
	mo.Send(SceneHopf, true)
	for i := 0; i < 16; i++ {
		mo.Step(SceneHopf, true)
	}
	var draw time.Duration
	for _, a := range []spaceAnchor{proseAnchor(184, 2, 42), CenteredAnchor(184, 44)} {
		draw = max(draw, best(10, func() { mo.Frame(SceneHopf, 184, 44, a, nil) }))
	}
	t.Logf("first frame %v, draw at 184×44 %v", first, draw)
	if os.Getenv("DXH_PERF") == "" { // timings only log by default: -race and loaded machines are slower
		return
	}
	if first > 60*time.Millisecond || draw > 12*time.Millisecond {
		t.Fatalf("too slow: first frame %v, draw %v", first, draw)
	}
}

func BenchmarkHopfFrame(b *testing.B) {
	mo := Motion{Pos: 300, Drift: 30, Vel: 2}
	mo.Send(SceneHopf, true)
	for i := 0; i < 16; i++ {
		mo.Step(SceneHopf, true)
	}
	an := CenteredAnchor(184, 44)
	for i := 0; i < b.N; i++ {
		mo.Frame(SceneHopf, 184, 44, an, nil)
	}
}
