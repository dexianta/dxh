package pixel

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"math/cmplx"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// antRun steps a fresh antenna scene: typing at vel for the first typeTicks ticks, Enter at
// enterAt (if ≥ 0), and returns the Motion after n ticks.
func antRun(n int, vel float64, typeTicks, enterAt int) *Motion {
	return antRunSeed(0, n, vel, typeTicks, enterAt)
}

// antRunSeed is antRun at a variety seed.
func antRunSeed(seed uint32, n int, vel float64, typeTicks, enterAt int) *Motion {
	mo := &Motion{Pos: 300, Seed: seed}
	for i := 0; i < n; i++ {
		if i < typeTicks {
			mo.Vel = vel
		}
		if i == enterAt {
			mo.Send(SceneAntenna, true)
		}
		mo.Step(SceneAntenna, true)
	}
	return mo
}

// antTypeRun is a fresh run to tick end, typing at vel from tick from for n ticks.
func antTypeRun(from, n int, vel float64, end int) *Motion {
	m := &Motion{Pos: 300}
	for i := 0; i < end; i++ {
		if i >= from && i < from+n {
			m.Vel = vel
		}
		m.Step(SceneAntenna, true)
	}
	return m
}

func antShot(mo *Motion, cols, rows int, an spaceAnchor) (*image.RGBA, *dotCanvas) {
	c := newDotCanvas(cols*2, rows*4)
	mo.bio.antenna.draw(c, an, mo.state(SceneAntenna), mo.Tick)
	return canvasPNG(c), c
}

// antZoom cuts a w×h-dot window centred on the antenna out of a canvasPNG (4 px per dot) and
// scales it up by z.
func antZoom(src *image.RGBA, c *dotCanvas, an spaceAnchor, w, h, z int) *image.RGBA {
	g := antFrame(c, an)
	r := image.Rect((g.x0-w/2)*4, (g.y0-h/2)*4, (g.x0+w/2)*4, (g.y0+h/2)*4)
	out := image.NewRGBA(image.Rect(0, 0, r.Dx()*z, r.Dy()*z))
	draw.Draw(out, out.Bounds(), &image.Uniform{pngBackground}, image.Point{}, draw.Src)
	for y := 0; y < r.Dy()*z; y++ {
		for x := 0; x < r.Dx()*z; x++ {
			p := image.Pt(r.Min.X+x/z, r.Min.Y+y/z)
			if p.In(src.Bounds()) {
				out.Set(x, y, src.At(p.X, p.Y))
			}
		}
	}
	return out
}

func antGrid(imgs []*image.RGBA, n int) *image.RGBA {
	var rows []*image.RGBA
	for i := 0; i < len(imgs); i += n {
		row := imgs[i:min(len(imgs), i+n)]
		for len(row) < n && i > 0 {
			blank := image.NewRGBA(imgs[0].Bounds())
			draw.Draw(blank, blank.Bounds(), &image.Uniform{pngBackground}, image.Point{}, draw.Src)
			row = append(row, blank)
		}
		rows = append(rows, stack(row, 4, true))
	}
	return stack(rows, 0, false)
}

// TestAntennaStrips writes strips of the scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/sci-antenna go test ./internal/pixel -run TestAntennaStrips
func TestAntennaStrips(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gal := CenteredAnchor(120, 40)
	tui := proseAnchor(184, 1, 42)
	narrow := proseAnchor(100, 1, 28)
	// One full period at rest (1/(IdleDrift·antIdleRate) ≈ 139 ticks), eight frames, plus a
	// 3× crop of each.
	var period, zoom []*image.RGBA
	ticks := 1 / (IdleDrift * antIdleRate)
	for i := 0; i < 8; i++ {
		mo := antRun(200+int(float64(i)*ticks/8), 0, 0, -1)
		img, c := antShot(mo, 120, 40, gal)
		period = append(period, img)
		zoom = append(zoom, antZoom(img, c, gal, 64, 48, 3))
	}
	writePNG(t, dir+"/antenna_period.png", antGrid(period, 2))
	writePNG(t, dir+"/antenna_zoom.png", antGrid(zoom, 4))
	// Idle vs typing.
	idle, _ := antShot(antRun(200, 0, 0, -1), 120, 40, gal)
	typing, _ := antShot(antRun(200, 2.4, 200, -1), 120, 40, gal)
	writePNG(t, dir+"/antenna_typing.png", stack([]*image.RGBA{idle, typing}, 4, true))
	// A burst of typing, then quiet: the louder stretch travels out.
	var burst []*image.RGBA
	for _, k := range []int{20, 50, 90, 140} {
		img, _ := antShot(antTypeRun(140, 60, 2.6, 200+k), 120, 40, gal)
		burst = append(burst, img)
	}
	writePNG(t, dir+"/antenna_burst.png", antGrid(burst, 2))
	bimg, bc := antShot(antTypeRun(140, 60, 2.6, 290), 120, 40, gal)
	writePNG(t, dir+"/antenna_burst_zoom.png", antZoom(bimg, bc, gal, 200, 40, 3))
	// The spark and its packet.
	var ev []*image.RGBA
	for _, k := range []int{1, 4, 10, 18, 28, 40, 55, 75} {
		img, _ := antShot(antRun(200+k, 0, 0, 200), 120, 40, gal)
		ev = append(ev, img)
	}
	writePNG(t, dir+"/antenna_event.png", antGrid(ev, 2))
	// The TUI's right column and the narrow fallback.
	var col []*image.RGBA
	for _, k := range []int{0, 30, 60} {
		img, _ := antShot(antRun(200+k, 0, 0, -1), 184, 44, tui)
		col = append(col, img)
	}
	img, _ := antShot(antRun(220, 0, 0, 205), 184, 44, tui)
	col = append(col, img)
	writePNG(t, dir+"/antenna_tui.png", antGrid(col, 1))
	n1, _ := antShot(antRun(200, 0, 0, -1), 100, 30, narrow)
	n2, _ := antShot(antRun(230, 0, 0, 215), 100, 30, narrow)
	writePNG(t, dir+"/antenna_narrow.png", stack([]*image.RGBA{n1, n2}, 4, false))
	fmt.Println("strips in", dir)
}

// antPi is the Hertz potential Π = p(t − r/c)/r at x = kr and time τ (periods), from the
// source alone — an independent route to the field.
func antPi(x, tau float64, sparkAt []float64, mod bool) float64 {
	tr := tau - x/twoPi
	var ages []float64
	for _, s := range sparkAt {
		ages = append(ages, tr-s)
	}
	p, _, _ := antMoment(twoPi*tr, antTestDrive(tr, mod), ages, nil)
	return p / x
}

// antTestDrive is a smoothly modulated carrier amplitude (or a steady one), for checking the
// field stays exact while the drive changes.
func antTestDrive(t float64, mod bool) antAmp {
	if !mod {
		return antSteady
	}
	w := twoPi * 0.3
	return antAmp{a: 1 + 0.5*math.Sin(w*t), a1: 0.5 * w * math.Cos(w*t), a2: -0.5 * w * w * math.Sin(w*t)}
}

// antEFromPi is E = ∇(∇·Π) − (1/c²) ∂²Π/∂t² ẑ by finite differences (c = 2π in x per period).
func antEFromPi(x, th, tau float64, sp []float64, mod bool) (er, et float64) {
	const h, ht = 1e-3, 1e-4
	pi := func(x, t float64) float64 { return antPi(x, t, sp, mod) }
	px := (pi(x+h, tau) - pi(x-h, tau)) / (2 * h)
	pxx := (pi(x+h, tau) - 2*pi(x, tau) + pi(x-h, tau)) / (h * h)
	ptt := (pi(x, tau+ht) - 2*pi(x, tau) + pi(x, tau-ht)) / (ht * ht) / (twoPi * twoPi)
	return math.Cos(th) * (pxx - ptt), -math.Sin(th) * (px/x - ptt)
}

// antEFromPsi is E from the stream function: E_r = ∂θΨ/(x² sinθ), E_θ = −∂xΨ/(x sinθ).
func antEFromPsi(x, th, tau float64, sp []float64, mod bool) (er, et float64) {
	const h = 1e-5
	ages := make([]float64, len(sp))
	for i, s := range sp {
		ages[i] = tau - s
	}
	ph := twoPi * tau
	psi := func(x, th float64) float64 { return antStream(x, th, ph, antTestDrive(tau-x/twoPi, mod), ages) }
	dth := (psi(x, th+h) - psi(x, th-h)) / (2 * h)
	dx := (psi(x+h, th) - psi(x-h, th)) / (2 * h)
	return dth / (x * x * math.Sin(th)), -dx / (x * math.Sin(th))
}

// The field lines drawn are the exact field's: E worked out from the Hertz potential, with
// and without a spark's burst on the way, matches E from the stream function — so it is
// tangent to the contours — and the bare carrier's matches Jackson's closed form (eq. 9.18).
func TestAntennaStreamFunctionIsTheExactField(t *testing.T) {
	for _, sp := range [][]float64{nil, {0.2}, {-0.4, 0.9}, {}} {
		mod := sp != nil && len(sp) == 0 // a modulated drive
		for _, x := range []float64{0.3, 0.8, 1.4, 2.5, 6} {
			for _, th := range []float64{0.3, 0.9, 1.4, 2.2} {
				for _, tau := range []float64{0.1, 0.37, 0.8, 1.3} {
					er, et := antEFromPi(x, th, tau, sp, mod)
					fr, ft := antEFromPsi(x, th, tau, sp, mod)
					mag := math.Hypot(er, et)
					if d := math.Hypot(er-fr, et-ft); d > 1e-4*mag+1e-6 {
						t.Fatalf("sparks %v x=%.1f θ=%.1f τ=%.2f: E from Π (%.5f, %.5f), from Ψ (%.5f, %.5f)",
							sp, x, th, tau, er, et, fr, ft)
					}
					if sp != nil {
						continue
					}
					// Jackson: E = Re{[k²(n×p)×n/r + (3n(n·p) − p)(1/r³ − ik/r²)] e^{i(kr−ωt)}}.
					ph := complex(0, x-twoPi*tau)
					e := cmplx.Exp(ph)
					near := complex(1/(x*x*x), -1/(x*x))
					jr := real(complex(2*math.Cos(th), 0) * near * e)
					jt := real((complex(-math.Sin(th)/x, 0) + complex(math.Sin(th), 0)*near) * e)
					if d := math.Hypot(er-jr, et-jt); d > 1e-4*mag+1e-6 {
						t.Fatalf("x=%.1f θ=%.1f τ=%.2f: E (%.5f, %.5f), Jackson (%.5f, %.5f)", x, th, tau, er, et, jr, jt)
					}
				}
			}
		}
	}
}

// Close in, the lines are the static dipole's (Ψ → p sin²θ/r, E ∝ 1/r³ in phase with the
// charge); far out, a transverse wave falling as 1/r, strongest broadside, nothing on the
// axis, loops half a wavelength apart.
func TestAntennaNearAndFarFields(t *testing.T) {
	for _, tau := range []float64{0, 0.13, 0.4, 0.77} {
		p := math.Cos(twoPi * tau)
		x := 1e-3
		if got := antStream(x, 1.1, twoPi*tau, antSteady, nil) * x / math.Pow(math.Sin(1.1), 2); math.Abs(got-p) > 1e-3 {
			t.Fatalf("τ=%.2f: near field Ψ·kr/sin²θ = %.4f, want p = %.4f", tau, got, p)
		}
		er1, et1 := antEFromPsi(0.01, 0.7, tau, nil, false)
		er2, et2 := antEFromPsi(0.02, 0.7, tau, nil, false)
		if r := math.Hypot(er1, et1) / math.Hypot(er2, et2); math.Abs(r-8) > 0.1 && math.Abs(p) > 0.3 {
			t.Fatalf("τ=%.2f: near field falls %.2f× when r doubles, want 8 (1/r³)", tau, r)
		}
	}
	// Far out: |E|·r is the same at 200 and 400 (1/r), ∝ sinθ, and nearly transverse.
	amp := func(x, th float64) (float64, float64) {
		var m, rad float64
		for i := 0; i < 64; i++ {
			er, et := antEFromPsi(x, th, float64(i)/64, nil, false)
			m, rad = math.Max(m, math.Abs(et)*x), math.Max(rad, math.Abs(er)*x)
		}
		return m, rad
	}
	a200, r200 := amp(200, math.Pi/2)
	a400, _ := amp(400, math.Pi/2)
	if math.Abs(a200/a400-1) > 0.01 || r200 > 1e-3*a200 {
		t.Fatalf("far field: r·E_θ %.4f at 200 vs %.4f at 400; r·E_r %.5f", a200, a400, r200)
	}
	for _, th := range []float64{0.2, 0.6, 1.0} {
		a, _ := amp(200, th)
		if math.Abs(a/a200-math.Sin(th)) > 0.01 {
			t.Fatalf("far field at θ=%.1f is %.3f of broadside, want sinθ = %.3f", th, a/a200, math.Sin(th))
		}
	}
	if a, _ := amp(200, 1e-4); a > 1e-3*a200 {
		t.Fatalf("radiation along the axis: %.5f", a)
	}
	// Ψ's zeros (the loops' boundaries) far out sit half a wavelength (kr = π) apart.
	var zeros []float64
	prev := antRadialAt(100, 0.3, antSteady, nil, nil, nil).f
	for x := 100.001; x < 110; x += 0.001 {
		cur := antRadialAt(x, 0.3, antSteady, nil, nil, nil).f
		if (prev < 0) != (cur < 0) {
			zeros = append(zeros, x)
		}
		prev = cur
	}
	for i := 1; i < len(zeros); i++ {
		if d := zeros[i] - zeros[i-1]; math.Abs(d-math.Pi) > 0.01 {
			t.Fatalf("far-field loops %.3f apart in kr, want π (λ/2)", d)
		}
	}
}

// Loops detach where nulls of E are born on the equator: a pair appears at kr = √2 when the
// carrier's phase reaches √2 − arctan(√2 − 1/√2) ≈ 0.799 rad (mod π); the inner one (the
// X-point) sinks into the antenna as the charge passes through zero.
func TestAntennaLoopsPinchOffAtRootTwo(t *testing.T) {
	birth := math.Sqrt2 - math.Atan(math.Sqrt2-1/math.Sqrt2)
	roots := func(ph float64) []float64 {
		var out []float64
		prev := antRadialAt(0.05, ph, antSteady, nil, nil, nil).fx
		for x := 0.051; x < 2.6; x += 0.001 {
			cur := antRadialAt(x, ph, antSteady, nil, nil, nil).fx
			if (prev < 0) != (cur < 0) {
				out = append(out, x)
			}
			prev = cur
		}
		return out
	}
	for _, n := range []float64{0, 1} {
		if r := roots(birth - 0.01 + n*math.Pi); len(r) != 0 {
			t.Fatalf("nulls %v before the birth", r)
		}
		r := roots(birth + 0.002 + n*math.Pi)
		if len(r) != 2 || math.Abs(r[0]-math.Sqrt2) > 0.12 || math.Abs(r[1]-math.Sqrt2) > 0.12 {
			t.Fatalf("expected a pair of nulls near kr = √2 just after the birth, got %v", r)
		}
		if r := roots(math.Pi/2 - 0.001 + n*math.Pi); len(r) == 0 || r[0] > 0.2 {
			t.Fatalf("expected the X-point at the antenna as the charge passes zero, got %v", r)
		}
	}
	if x := antNullX(birth + 0.3); x < 0.2 || x > math.Sqrt2 {
		t.Fatalf("antNullX: %.3f", x)
	}
}

// The scene draws the same frame twice from the same state, and keeps its toast and readout
// in shape.
func TestAntennaDrawIsPureAndReadsOut(t *testing.T) {
	if !strings.Contains(antennaToast, "Enter") || !strings.HasPrefix(antennaToast, "✦ antenna · ") {
		t.Fatalf("toast %q", antennaToast)
	}
	mo := antRun(60, 2, 20, 40)
	an := CenteredAnchor(120, 40)
	a, _ := mo.Frame(SceneAntenna, 120, 40, an, nil)
	b, _ := mo.Frame(SceneAntenna, 120, 40, an, nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("two draws of one state differ at cell %d", i)
		}
	}
	for _, m := range []*Motion{antRun(1, 0, 0, -1), antRun(60, 2, 20, 40), antRun(45, 0, 0, 40), {Pos: 2e6, Drift: 5e5, Vel: 1}} {
		got := m.Readout(SceneAntenna, nil)
		if n := utf8.RuneCountInString(got); n == 0 || n > 28 || strings.Contains(got, "NaN") {
			t.Fatalf("readout %q (%d runes)", got, n)
		}
	}
	for m := matAntEHot; m <= matAntHaze; m++ {
		if h, ok := MatHex(m); !ok || h == "" {
			t.Fatalf("material %d has no colour", m)
		}
	}
}

// Enter's spark sends a bright packet of loops out through the steady wave: bright lines
// appear well away from the antenna only after it.
func TestAntennaSparkSendsOutAPacket(t *testing.T) {
	an := CenteredAnchor(120, 40)
	hot := func(mo *Motion) int {
		c := newDotCanvas(240, 160)
		mo.bio.antenna.draw(c, an, mo.state(SceneAntenna), mo.Tick)
		g := antFrame(c, an)
		n := 0
		for y := 0; y < c.h; y++ {
			for x := 0; x < c.w; x++ {
				X, Z := g.ant(x, y)
				if math.Hypot(X, Z) > 0.6*g.lam && c.matAt(x, y) == matAntEHot && c.at(x, y) != inkNone {
					n++
				}
			}
		}
		return n
	}
	for _, seed := range varietySeeds {
		calm := hot(antRunSeed(seed, 280, 0, 0, -1))
		after := hot(antRunSeed(seed, 280, 0, 0, 200))
		if calm > 20 || after < 200 {
			t.Fatalf("seed %#x: bright packet dots away from the antenna: %d without a spark, %d after one", seed, calm, after)
		}
	}
}

// Each Enter's spark is a little stronger or weaker at a varied seed, always ringing the
// charge three to four times the carrier (as the note says); at seed 0 every spark is alike.
func TestAntennaSparksVaryWithinRange(t *testing.T) {
	for _, seed := range varietySeeds {
		gains := map[float64]bool{}
		for key := 0; key < 40; key++ {
			g := antSparkGainFor(ambientState{seed: seed}, key*7919)
			gains[g] = true
			if peak := (1 + float64(g*antSparkGain)) / 1; peak < 3 || peak > 4.05 {
				t.Fatalf("seed %#x: a spark rings %.2f times the carrier", seed, peak)
			}
		}
		if seed == 0 && len(gains) != 1 || seed != 0 && len(gains) < 10 {
			t.Fatalf("seed %#x: %d spark strengths in 40", seed, len(gains))
		}
	}
}

// The loops glide rather than strobe: few lit cells change brightness from one tick to the
// next, at rest and typing.
func TestAntennaMovesCalmlyAndSmoothly(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cols  int
		rows  int
		an    spaceAnchor
		vel   float64
		share float64
	}{
		{"gallery idle", 120, 40, CenteredAnchor(120, 40), 0, 0.3},
		{"gallery typing", 120, 40, CenteredAnchor(120, 40), 2, 0.6},
		{"column idle", 184, 44, proseAnchor(184, 1, 42), 0, 0.3},
		{"wide idle", 184, 44, CenteredAnchor(184, 44), 0, 0.3},
		{"large idle", 180, 56, CenteredAnchor(180, 56), 0, 0.3},
		{"after Enter", 120, 40, CenteredAnchor(120, 40), -1, 0.6}, // the event: Send's surge and the packet
		{"after Enter, varied", 120, 40, CenteredAnchor(120, 40), -1, 0.6},
	} {
		var seed uint32
		if strings.HasSuffix(tc.name, "varied") {
			seed = replaySeed
		}
		mo := antRunSeed(seed, 100, 0, 0, -1)
		if tc.vel < 0 { // Enter, and what follows it
			mo.Send(SceneAntenna, true)
			tc.vel = 0
		}
		mo.Vel = tc.vel
		prev, _ := mo.Frame(SceneAntenna, tc.cols, tc.rows, tc.an, nil)
		var flips, lit float64
		for k := 0; k < 30; k++ {
			if tc.vel > 0 {
				mo.Vel = tc.vel
			}
			mo.Step(SceneAntenna, true)
			cells, _ := mo.Frame(SceneAntenna, tc.cols, tc.rows, tc.an, nil)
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
		t.Logf("%s: %.0f%% of lit cells change per tick", tc.name, 100*flips/lit)
		if flips/lit > tc.share {
			t.Fatalf("%s: %.0f%% of lit cells change every tick, want at most %.0f%%", tc.name, 100*flips/lit, 100*tc.share)
		}
	}
}

// A frame is quick to draw: the TUI's 184×44, and the first frame of a fresh scene.
func TestAntennaDrawsQuickly(t *testing.T) {
	an := proseAnchor(184, 1, 42)
	var first Motion
	t0 := time.Now()
	first.Frame(SceneAntenna, 184, 44, an, nil)
	firstMs := time.Since(t0).Seconds() * 1000
	mo := antRun(100, 0, 0, 90)
	const n = 20
	t0 = time.Now()
	for i := 0; i < n; i++ {
		mo.Frame(SceneAntenna, 184, 44, an, nil)
	}
	per := time.Since(t0).Seconds() * 1000 / n
	gal := CenteredAnchor(184, 44)
	t0 = time.Now()
	for i := 0; i < n; i++ {
		mo.Frame(SceneAntenna, 184, 44, gal, nil)
	}
	full := time.Since(t0).Seconds() * 1000 / n
	t.Logf("184×44: first frame %.2f ms, column %.2f ms, centred %.2f ms", firstMs, per, full)
	if testing.Short() || os.Getenv("DXH_PERF") == "" {
		return
	}
	if per > 3 || full > 3 || firstMs > 30 {
		t.Fatalf("too slow: first %.1f ms, column %.1f ms, centred %.1f ms", firstMs, per, full)
	}
}

// Sparks only ever hurry the scene's clock on — however many Enters, it never runs back —
// and a new spark starts at age zero.
func TestAntennaClockNeverRunsBack(t *testing.T) {
	mo := &Motion{Pos: 300}
	prev := math.Inf(-1)
	for i := 0; i < 400; i++ {
		if i%25 == 5 {
			mo.Send(SceneAntenna, true)
			ages, _ := mo.bio.antenna.sparkAges(mo.state(SceneAntenna), mo.Tick)
			for _, a := range ages {
				if a < 0 {
					t.Fatalf("tick %d: a spark of age %.3f", i, a)
				}
			}
		}
		mo.Step(SceneAntenna, true)
		now := mo.bio.antenna.clock(mo.state(SceneAntenna), mo.Tick)
		if now < prev {
			t.Fatalf("tick %d: the clock ran back from %.4f to %.4f", i, prev, now)
		}
		prev = now
	}
}

// antPsiExact is antPsi without the table: the same point dipoles and blend, each evaluated
// exactly.
func antPsiExact(g antGeom, ph, X, Z float64) float64 {
	point := func(X, Z float64) float64 {
		r2 := X*X + Z*Z
		return X * X / r2 * antRadialAt(g.k*math.Sqrt(r2), ph, antSteady, nil, nil, nil).f
	}
	far := dnaSmooth(3.2*g.h, 4.5*g.h, math.Hypot(X, Z))
	var line float64
	for j := 0; j < antLineSamples; j++ {
		line += point(X, Z-g.h*(float64(2*j+1)/antLineSamples-1)) / antLineSamples
	}
	return far*point(X, Z) + (1-far)*line
}

// The drawing places its lines with Ψ and its gradient read off the radial table: both match
// the exact field (finite differences of it), close to the rod, through the blend, and out.
func TestAntennaDrawnFieldIsPsi(t *testing.T) {
	g := antFrame(newDotCanvas(240, 160), CenteredAnchor(120, 40))
	var drive antDrive
	const ph = 0.7
	tab := antTable(nil, g, 200, 0, ph, &drive, nil, nil)
	for _, p := range [][2]float64{{3, 0.5}, {5, -9}, {12, 4}, {20, 30}, {33, -2}, {45, 17}, {70, -40}} {
		X, Z := p[0], p[1]
		psi, gx, gz := antPsi(tab, g, X, Z, math.Hypot(X, Z))
		want := antPsiExact(g, ph, X, Z)
		const h = 1e-4
		fx := (antPsiExact(g, ph, X+h, Z) - antPsiExact(g, ph, X-h, Z)) / (2 * h)
		fz := (antPsiExact(g, ph, X, Z+h) - antPsiExact(g, ph, X, Z-h)) / (2 * h)
		if math.Abs(psi-want) > 5e-3*math.Abs(want)+1e-4 {
			t.Fatalf("at (%.0f, %.0f): Ψ %.5f, exactly %.5f", X, Z, psi, want)
		}
		if d := math.Hypot(gx-fx, gz-fz); d > 0.02*math.Hypot(fx, fz)+1e-4 {
			t.Fatalf("at (%.0f, %.0f): gradient (%.5f, %.5f), exactly (%.5f, %.5f)", X, Z, gx, gz, fx, fz)
		}
	}
}

// Where the drawn field's nulls are born on the equator, out in open space (beyond the rod's
// half-length; right at the wire the end charges' field and the induction field cancel too):
// the point dipole's pair appears at kr = √2 (0.225 λ); the drawn rod, a line of dipoles a
// fifth of a wavelength long, brings it in a little. Logged, and kept near the point dipole's.
func TestAntennaDrawnNullsAreBornNearRootTwo(t *testing.T) {
	g := antFrame(newDotCanvas(240, 160), CenteredAnchor(120, 40))
	var drive antDrive
	best := math.Inf(1)
	prevRoots := -1
	for i := 0; i < 800; i++ {
		ph := math.Pi * float64(i) / 800
		tab := antTable(nil, g, 120, 0, ph, &drive, nil, nil)
		// Nulls of E on the equator are zeros of ∂Ψ/∂X there.
		var roots []float64
		_, prev, _ := antPsi(tab, g, g.h, 0, g.h)
		for X := g.h + 0.05; X < g.lam; X += 0.05 {
			_, cur, _ := antPsi(tab, g, X, 0, X)
			if (prev < 0) != (cur < 0) {
				roots = append(roots, X)
			}
			prev = cur
		}
		// Two more than a moment ago: a pair has just been born, between its two nulls.
		if prevRoots >= 0 && len(roots) == prevRoots+2 {
			gap := math.Inf(1)
			for j := 1; j < len(roots); j++ {
				if d := roots[j] - roots[j-1]; d < gap {
					gap, best = d, (roots[j]+roots[j-1])/2
				}
			}
		}
		prevRoots = len(roots)
	}
	u := best / g.lam
	t.Logf("drawn null pair born at %.3f λ (h = %.2f λ); point dipole: %.3f λ", u, g.h/g.lam, math.Sqrt2/twoPi)
	if u < 0.17 || u > 0.23 {
		t.Fatalf("drawn null pair born at %.3f λ", u)
	}
}
