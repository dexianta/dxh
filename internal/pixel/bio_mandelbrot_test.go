package pixel

import (
	"image"
	"math"
	"math/cmplx"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// mbState is the dive at u (0 … 1) with nothing typed: idle drift alone.
func mbState(u float64) ambientState { return mbStateSeed(u, 0) }

// mbStateSeed is the dive at u at a variety seed (whose showing opens elsewhere).
func mbStateSeed(u float64, seed uint32) ambientState {
	return ambientState{drift: wrapModF(mbLoopTime(u)-mbOpenAt(seed), 1) * mbIdleLoop, seed: seed}
}

// mbLoopTime inverts mbPace: the loop time p at which the dive is at u.
func mbLoopTime(u float64) float64 {
	lo, hi := u-0.2, u+0.2
	for k := 0; k < 60; k++ {
		m := (lo + hi) / 2
		if m-mbPaceAmp*math.Sin(2*math.Pi*(m-mbPaceAt))/(2*math.Pi) < u {
			lo = m
		} else {
			hi = m
		}
	}
	return wrapModF(lo, 1)
}

// mbCropScale cuts r out of src and scales it up k times (nearest neighbour).
func mbCropScale(src *image.RGBA, r image.Rectangle, k int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, r.Dx()*k, r.Dy()*k))
	for y := 0; y < r.Dy()*k; y++ {
		for x := 0; x < r.Dx()*k; x++ {
			out.Set(x, y, src.At(r.Min.X+x/k, r.Min.Y+y/k))
		}
	}
	return out
}

func mbGrid(imgs []*image.RGBA, perRow int) *image.RGBA {
	var rows []*image.RGBA
	for i := 0; i < len(imgs); i += perRow {
		row := append([]*image.RGBA(nil), imgs[i:min(i+perRow, len(imgs))]...)
		for len(row) < perRow {
			row = append(row, image.NewRGBA(imgs[0].Bounds()))
		}
		rows = append(rows, stack(row, 4, true))
	}
	return stack(rows, 4, false)
}

// TestMandelbrotStripPNG renders the dive for looking at:
//
//	DXH_BIO_STRIP=/tmp/sci-mandelbrot go test ./internal/pixel -run TestMandelbrotStripPNG
//
// a full dive in the gallery (120×40), the seam, the TUI's column (184×44 with the prose to
// the left) and the narrow fallback (100×30), Enter's pulse, and a 3× crop.
func TestMandelbrotStripPNG(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir>")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	frame := func(cols, rows int, an spaceAnchor, st ambientState, s *mandelbrotBio) *image.RGBA {
		c := newDotCanvas(cols*2, rows*4)
		if s == nil {
			s = &mandelbrotBio{}
		}
		s.draw(c, an, st, 0)
		return canvasPNG(c)
	}
	gallery := CenteredAnchor(120, 40)
	var dive []*image.RGBA
	for k := 0; k < 12; k++ {
		dive = append(dive, frame(120, 40, gallery, mbState(float64(k)/12), nil))
	}
	writePNG(t, dir+"/mandelbrot_dive.png", mbGrid(dive, 4))
	writePNG(t, dir+"/mandelbrot_dive_a.png", mbGrid(dive[:6], 2))
	writePNG(t, dir+"/mandelbrot_dive_b.png", mbGrid(dive[6:], 2))
	var seam []*image.RGBA
	for _, u := range []float64{0.80, 0.83, 0.86, 0.88, 0.90, 0.92, 0.95, 0.999, 0.0, 0.015} {
		seam = append(seam, frame(120, 40, gallery, mbState(u), nil))
	}
	writePNG(t, dir+"/mandelbrot_seam.png", mbGrid(seam, 5))
	column := proseAnchor(184, 2, 42)
	narrow := proseAnchor(100, 2, 28)
	var tui, cols []*image.RGBA
	for _, u := range []float64{0.015, 0.2, 0.45, 0.7, 0.86} {
		tui = append(tui, frame(184, 44, column, mbState(u), nil))
	}
	writePNG(t, dir+"/mandelbrot_column.png", mbGrid(tui, 2))
	// The column alone (cols 113–184), every stretch of the dive.
	for k := 0; k < 14; k++ {
		img := frame(184, 44, column, mbState(float64(k)/14), nil)
		cols = append(cols, mbCropScale(img, image.Rect(113*8, 0, 184*8, 44*16), 1))
	}
	writePNG(t, dir+"/mandelbrot_column_dive.png", mbGrid(cols, 7))
	var nar []*image.RGBA
	for _, u := range []float64{0.015, 0.3, 0.6, 0.85} {
		nar = append(nar, frame(100, 30, narrow, mbState(u), nil))
	}
	writePNG(t, dir+"/mandelbrot_narrow.png", mbGrid(nar, 2))
	// Enter's pulse at three depths — the opening, the seahorse tails, deep — in the gallery
	// and in the TUI's column (cropped to it).
	for _, sz := range []struct {
		name       string
		cols, rows int
		an         spaceAnchor
		crop       image.Rectangle
	}{
		{"gallery", 120, 40, gallery, image.Rectangle{}},
		{"column", 184, 44, column, image.Rect(113*8, 0, 184*8, 44*16)},
	} {
		var shots []*image.RGBA
		for _, u := range []float64{0.015, 0.45, 0.75} {
			for _, age := range []int{-1, 0, 2, 4, 7, 10, 13, 16} {
				st := mbState(u)
				if age >= 0 {
					st.event = pixelEventTicks - age
				}
				img := frame(sz.cols, sz.rows, sz.an, st, nil)
				if !sz.crop.Empty() {
					img = mbCropScale(img, sz.crop, 1)
				}
				shots = append(shots, img)
			}
		}
		writePNG(t, dir+"/mandelbrot_enter_"+sz.name+".png", mbGrid(shots, 8))
	}
	big := frame(120, 40, gallery, mbState(0.5), nil)
	writePNG(t, dir+"/mandelbrot_crop.png", mbCropScale(big, image.Rect(240, 100, 720, 420), 3))
}

// The polynomials that stand in for math.Exp, Log, Sin and Cos (FMA-safe) are accurate.
func TestMandelbrotMathIsAccurate(t *testing.T) {
	worst := 0.0
	note := func(d float64) {
		if d > worst {
			worst = d
		}
	}
	for i := -3000; i <= 3000; i++ {
		x := float64(i) * 0.0173
		note(math.Abs(mbExp(x/3)-math.Exp(x/3)) / math.Exp(x/3))
		s, c := mbSinCos(x * 40)
		note(math.Abs(s - math.Sin(x*40)))
		note(math.Abs(c - math.Cos(x*40)))
		if x > 0 {
			note(math.Abs(mbLog(x) - math.Log(x)))
			note(math.Abs(mbLog(x*1e-9) - math.Log(x*1e-9)))
		}
	}
	if worst > 1e-13 {
		t.Fatalf("worst error %.3g", worst)
	}
}

// Iterating two orbits side by side gives exactly what iterating each alone gives, for the
// Mandelbrot set.
func TestMandelbrotBatchMatchesSingleOrbits(t *testing.T) {
	jobs := make([]mbJob, 501)
	for k := range jobs {
		jobs[k] = mbJob{px: -0.76 + float64(k)*1e-4, py: 0.1127 + float64(k%7)*1e-3, slot: int32(k)}
	}
	for _, k := range []mbKernel{{maxIt: 900, eps2: 1e-24}, {maxIt: 300, eps2: 1e-16}} {
		seen := 0
		mbBatch(jobs, &k, func(s int32, p mbPoint) {
			x, y, dx, dy, cx, cy, one := k.start(jobs[s])
			if q := mbOrbit(x, y, dx, dy, cx, cy, one, k.maxIt, k.eps2); p != q {
				t.Fatalf("cap %d job %d: %+v vs %+v", k.maxIt, s, p, q)
			}
			seen++
		})
		if seen != len(jobs) {
			t.Fatalf("%d answers for %d jobs", seen, len(jobs))
		}
	}
}

// The minibrot is what the scene says: a period-25 nucleus, and an affine copy n + σ·M of
// the whole set — the set's period-2, -3 and -4 nuclei carried over by T land on the
// minibrot's period-50, -75 and -100 nuclei (found by Newton's method from there).
func TestMandelbrotMinibrotIsACopyOfTheSet(t *testing.T) {
	tg := &mbSeahorse
	n := complex(tg.nx, tg.ny)
	sig := complex(tg.sx, tg.sy)
	z := complex(0, 0)
	for i := 1; i <= 25; i++ {
		z = z*z + n
		if i < 25 && cmplx.Abs(z) < 1e-6 {
			t.Fatalf("the nucleus returns to 0 after %d steps, not 25", i)
		}
	}
	if cmplx.Abs(z) > 1e-9 {
		t.Fatalf("z25 = %v, want 0", z)
	}
	if got := 1 / sig; cmplx.Abs(got-complex(tg.ix, tg.iy)) > 1e-9*cmplx.Abs(got) {
		t.Fatalf("1/σ = %v, constants say %v", got, complex(tg.ix, tg.iy))
	}
	if F := n / (1 - sig); cmplx.Abs(F-complex(tg.fx, tg.fy)) > 1e-15 {
		t.Fatalf("F = %v, constants say %v", F, complex(tg.fx, tg.fy))
	}
	if math.Abs(math.Log(cmplx.Abs(sig))-tg.lnSize) > 1e-12 || math.Abs(wrapModF(cmplx.Phase(sig)-tg.turn, 2*math.Pi)) > 1e-12 {
		t.Fatalf("ln|σ| or arg σ disagree with the constants")
	}
	nucleus := func(c complex128, p int) complex128 {
		for it := 0; it < 60; it++ {
			z, dz := complex(0, 0), complex(0, 0)
			for i := 0; i < p; i++ {
				dz = 2*z*dz + 1
				z = z*z + c
			}
			c -= z / dz
		}
		return c
	}
	for _, m := range []struct {
		c      complex128
		p      int
		within float64 // of |σ|
	}{
		{-1, 2, 1e-6},
		{complex(-0.12256116687665361, 0.74486176661974424), 3, 0.004},
		{complex(-0.12256116687665361, -0.74486176661974424), 3, 0.004},
		{-1.7548776662466927, 3, 0.004},
		{-1.3107026413368328, 4, 0.004},
	} {
		want := n + sig*m.c
		got := nucleus(want, 25*m.p)
		if e := cmplx.Abs(got-want) / cmplx.Abs(sig); e > m.within {
			t.Errorf("the set's period-%d nucleus %v lands %.3g·|σ| from the minibrot's", m.p, m.c, e)
		}
	}
}

// The dive loops: at u = 1 the view is T applied to the opening view, so every dot of it
// lies over T(the point under that dot at u = 0); and the frame just before the loop's end
// is (nearly) the frame at its start.
func TestMandelbrotDiveLoopsSeamlessly(t *testing.T) {
	fr := mbFrame{gx: 120, gy: 80, hx: 120, hy: 80}
	tg := &mbSeahorse
	v0, v1 := tg.view(fr, 0), tg.view(fr, 1)
	for _, p := range [][2]float64{{0, 0}, {239, 0}, {120, 80}, {17, 151}} {
		x0, y0 := v0.at(p[0], p[1])
		x1, y1 := v1.at(p[0], p[1])
		// T(c) = n + σc
		tx := tg.nx + x0*tg.sx - y0*tg.sy
		ty := tg.ny + x0*tg.sy + y0*tg.sx
		if d := math.Hypot(tx-x1, ty-y1) / v1.unit(); d > 1e-3 {
			t.Fatalf("dot %v: u=1 is %.3g dots from T(u=0)", p, d)
		}
	}
	// The view's inverse finds a point's dot again, flat or upright.
	for _, f := range []mbFrame{fr, {gx: 300, gy: 90, hx: 60, hy: 85, upright: true}} {
		v := tg.view(f, 0.37)
		for _, p := range [][2]float64{{3, 7}, {250, 120}} {
			cx, cy := v.at(p[0], p[1])
			if x, y := v.dot(cx, cy); math.Hypot(x-p[0], y-p[1]) > 1e-6 {
				t.Fatalf("dot(at(%v)) = %.6f, %.6f", p, x, y)
			}
		}
	}
	an := CenteredAnchor(120, 40)
	end, start := newDotCanvas(240, 160), newDotCanvas(240, 160)
	(&mandelbrotBio{}).draw(end, an, mbState(0.99999), 0)
	(&mandelbrotBio{}).draw(start, an, mbState(0), 0)
	changed, lit := 0, 0
	for i := range end.ink {
		if end.ink[i] != 0 || start.ink[i] != 0 {
			lit++
			if end.ink[i] != start.ink[i] {
				changed++
			}
		}
	}
	if share := float64(changed) / float64(lit); share > 0.05 {
		t.Fatalf("%.0f%% of lit dots jump at the loop's seam", share*100)
	}
}

// Drawing is a pure function of the state: drawing twice, or with a fresh scene, gives the
// same frame.
func TestMandelbrotDrawIsPure(t *testing.T) {
	an := CenteredAnchor(184, 44)
	for _, u := range []float64{0.1, 0.83, 0.95} {
		st := mbState(u)
		var s mandelbrotBio
		a, b, c := newDotCanvas(368, 176), newDotCanvas(368, 176), newDotCanvas(368, 176)
		s.draw(a, an, st, 0)
		s.draw(b, an, st, 0)
		(&mandelbrotBio{}).draw(c, an, st, 0)
		for i := range a.ink {
			if a.ink[i] != b.ink[i] || a.mat[i] != b.mat[i] || a.ink[i] != c.ink[i] || a.mat[i] != c.mat[i] {
				t.Fatalf("u=%.2f: frames differ at dot %d", u, i)
			}
		}
	}
}

// The dive moves calmly: from one tick to the next, idle or typing flat out, only a modest
// share of the lit cells change brightness — no shimmer.
func TestMandelbrotMovesCalmlyAndSmoothly(t *testing.T) {
	an := CenteredAnchor(180, 56)
	for _, tc := range []struct {
		name  string
		vel   float64
		start float64
		limit float64
		seed  uint32
	}{{"idle", 0, 0.3, 0.12, 0}, {"typing", MaxVel, 0.3, 0.3, 0}, {"idle deep", 0, 0.7, 0.12, 0}, {"typing flat out at the seam", MaxVel, 0.83, 0.45, 0}, {"typing gently at the seam", 1.2, 0.83, 0.3, 0},
		{"idle, varied", 0, 0.3, 0.12, replaySeed}, {"idle at the seam, varied", 0, 0.86, 0.12, replaySeed}, {"typing flat out at the seam, varied", MaxVel, 0.83, 0.45, 0xC0FFEE}, {"typing gently at the seam, varied", 1.2, 0.83, 0.3, 0x5EED5}} {
		mo := Motion{Drift: mbStateSeed(tc.start, tc.seed).drift, Seed: tc.seed}
		mo.Vel = tc.vel
		mo.Step(SceneMandelbrot, true)
		prev, _ := mo.Frame(SceneMandelbrot, 180, 56, an, nil)
		var flips, lit float64
		for k := 0; k < 12; k++ {
			mo.Vel = tc.vel
			mo.Step(SceneMandelbrot, true)
			cells, _ := mo.Frame(SceneMandelbrot, 180, 56, an, nil)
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
		t.Logf("%s: %.1f%% of lit cells change brightness a tick", tc.name, share*100)
		if share > tc.limit {
			t.Fatalf("%s: %.0f%% of lit cells change brightness every tick", tc.name, share*100)
		}
	}
}

// The readout fits the HUD everywhere along the dive and during Enter; the toast names Enter.
func TestMandelbrotReadoutAndToast(t *testing.T) {
	if !strings.Contains(mandelbrotToast, "Enter") || !strings.HasPrefix(mandelbrotToast, "✦ mandelbrot · ") {
		t.Fatalf("toast %q", mandelbrotToast)
	}
	var s mandelbrotBio
	seen := map[string]bool{}
	for k := 0; k < 400; k++ {
		st := mbState(float64(k) / 400)
		r := s.readout(st, 0)
		if n := utf8.RuneCountInString(r); n > 28 || n == 0 {
			t.Fatalf("u=%.3f: readout %q is %d runes", float64(k)/400, r, n)
		}
		seen[r[strings.Index(r, "·")+len("· "):]] = true
	}
	for _, place := range []string{"the whole set", "seahorse valley", "seahorses", "a minibrot", "the whole set again"} {
		if !seen[place] {
			t.Errorf("the dive never reads %q (saw %v)", place, seen)
		}
	}
	st := mbState(0.4)
	st.event = pixelEventTicks - 3
	if r := s.readout(st, 0); r != "equipotential pulse" {
		t.Fatalf("readout during Enter: %q", r)
	}
	if got := mbZoomText(5.5); got != "×3.2e5" {
		t.Fatalf("mbZoomText(5.5) = %q", got)
	}
}

// Enter sends a pulse out along the equipotentials, in the picture as it is: the frame
// keeps its framing (the set's dark body is untouched), the light it adds travels outwards —
// to lower potential (a lower place on the view's ramp) tick by tick — and it has gone when
// the event ends. It is a gentle
// ping: only a modest share of the lit cells change from tick to tick because of it.
func TestMandelbrotEnterSendsAPulseOutwards(t *testing.T) {
	for si, seed := range varietySeeds {
		for enter := 0; enter < 4; enter++ {
			if seed == 0 && enter > 0 {
				break
			}
			mbPulseOutwards(t, seed, float64(si*1000+enter*137))
		}
	}
}

// mbPulseOutwards checks one Enter's pulse (from eventPos, at a variety seed).
func mbPulseOutwards(t *testing.T, seed uint32, eventPos float64) {
	for _, tc := range []struct {
		name string
		an   spaceAnchor
		w, h int
	}{{"gallery", CenteredAnchor(120, 40), 240, 160}, {"column", proseAnchor(184, 2, 42), 368, 176}} {
		for _, u := range []float64{0.015, 0.45, 0.75} {
			var s mandelbrotBio
			plain := newDotCanvas(tc.w, tc.h)
			s.draw(plain, tc.an, mbStateSeed(u, seed), 0)
			prevLevel := 2.0
			var prev *dotCanvas
			for age := 0; age < pixelEventTicks; age++ {
				st := mbStateSeed(u, seed)
				st.event, st.eventPos = pixelEventTicks-age, eventPos
				c := newDotCanvas(tc.w, tc.h)
				s.draw(c, tc.an, st, 0)
				lit, added, darkChanged := 0, 0.0, 0
				sum := 0.0
				fl := s.memo.e // the dive's field, to read the distance of each added dot
				var f *mbField
				var tone *mbTone
				for i := range fl {
					if fl[i].tone != nil && fl[i].key.w == tc.w {
						f, tone = &fl[i].f, fl[i].tone
					}
				}
				for y := 0; y < tc.h; y++ {
					for x := 0; x < tc.w; x++ {
						i := y*tc.w + x
						if kind, _, _ := f.at(x, y); kind == mbIn && c.ink[i] != plain.ink[i] {
							darkChanged++
						}
						if c.ink[i] != 0 {
							lit++
						}
						if c.ink[i] > plain.ink[i] && c.mat[i] != plain.mat[i] {
							if kind, nu, _ := f.at(x, y); kind == mbOut {
								added++
								sum += tone.tone(nu)
							}
						}
					}
				}
				if darkChanged > 0 {
					t.Fatalf("seed %#x pos %v %s u=%.2f age %d: the pulse drew inside the set", seed, eventPos, tc.name, u, age)
				}
				if age == 4 && added < float64(lit)/50 {
					t.Fatalf("seed %#x pos %v %s u=%.2f: the pulse is barely visible (%v dots of %d)", seed, eventPos, tc.name, u, added, lit)
				}
				if added > 50 && age >= 3 {
					mean := sum / added
					if mean > prevLevel+0.02 {
						t.Fatalf("seed %#x pos %v %s u=%.2f age %d: the pulse moved back towards the set (level %.2f → %.2f)", seed, eventPos, tc.name, u, age, prevLevel, mean)
					}
					prevLevel = mean
				}
				if prev != nil {
					flips, n := 0, 0
					for i := range c.ink {
						if c.ink[i] != 0 || prev.ink[i] != 0 {
							n++
							if c.ink[i] != prev.ink[i] {
								flips++
							}
						}
					}
					share := float64(flips) / float64(n)
					if testing.Verbose() {
						t.Logf("%s u=%.2f age %d: %.1f%% of lit dots change", tc.name, u, age, share*100)
					}
					if share > 0.22 {
						t.Fatalf("seed %#x pos %v %s u=%.2f age %d: %.0f%% of lit dots change in a tick — a flash, not a ping", seed, eventPos, tc.name, u, age, share*100)
					}
				}
				prev = c
			}
			after := newDotCanvas(tc.w, tc.h)
			s.draw(after, tc.an, mbStateSeed(u, seed), 0)
			for i := range after.ink {
				if after.ink[i] != plain.ink[i] || after.mat[i] != plain.mat[i] {
					t.Fatalf("%s u=%.2f: the pulse left a trace", tc.name, u)
				}
			}
		}
	}
}

// Every frame along the dive is quick enough to draw on every tick, at the largest canvas.
func TestMandelbrotFrameTimes(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	an := CenteredAnchor(184, 44)
	t0 := time.Now()
	(&mandelbrotBio{}).draw(newDotCanvas(368, 176), an, ambientState{}, 0)
	first := time.Since(t0)
	var worst, sum time.Duration
	worstU := 0.0
	const n = 60
	for k := 0; k < n; k++ {
		u := float64(k) / n
		s := &mandelbrotBio{}
		c := newDotCanvas(368, 176)
		t0 := time.Now()
		s.draw(c, an, mbState(u), 0)
		d := time.Since(t0)
		sum += d
		if d > worst {
			worst, worstU = d, u
		}
	}
	var s mandelbrotBio
	st := mbState(0.4)
	st.event = pixelEventTicks
	t0 = time.Now()
	s.draw(newDotCanvas(368, 176), an, st, 0)
	enter := time.Since(t0)
	t.Logf("184×44: first frame %v, mean %v, worst %v (u=%.2f), Enter's first frame %v", first, sum/n, worst, worstU, enter)
	if os.Getenv("DXH_MANDELBROT_STRICT") != "" && worst > 12*time.Millisecond {
		t.Fatalf("worst frame %v", worst) // only on request: a busy machine makes this flaky
	}
}

func BenchmarkMandelbrotFrame(b *testing.B) {
	an := CenteredAnchor(184, 44)
	mo := Motion{Drift: 0.5 * mbIdleLoop}
	for i := 0; i < b.N; i++ {
		mo.Step(SceneMandelbrot, true)
		mo.Frame(SceneMandelbrot, 184, 44, an, nil)
	}
}

// TestMandelbrotLongReplay writes a long replay — typing in bursts across two whole loops of
// the dive and their seams, Enter now and then — to compare the wasm build with native byte
// for byte (the shared replay is only 70 ticks, nowhere near the deep end):
//
//	DXH_MANDELBROT_REPLAY=/tmp/mb-native.bin go test ./internal/pixel -run TestMandelbrotLongReplay
//
// A node script plays the same key/send/step script through pixel.wasm with
// web/pixel/pixel-core.js's engine (as web/pixel/check.mjs does for the shared replay):
// engine.start('mandelbrot', cols, rows) per size, the same 2,400 ticks, and frame() plus
// status() every 4th tick.
func TestMandelbrotLongReplay(t *testing.T) {
	path := os.Getenv("DXH_MANDELBROT_REPLAY")
	if path == "" {
		t.Skip("set DXH_MANDELBROT_REPLAY=<file>")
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
				mo.Send(SceneMandelbrot, true)
			}
			mo.Step(SceneMandelbrot, true)
			if s%4 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneMandelbrot, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(SceneMandelbrot, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
