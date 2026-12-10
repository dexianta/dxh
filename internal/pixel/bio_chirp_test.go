package pixel

import (
	"image"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type chirpShotSize struct {
	name       string
	cols, rows int
	an         spaceAnchor
	crop       [2]int // columns shown
}

func chirpShotSizes() []chirpShotSize {
	return []chirpShotSize{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 40), [2]int{112, 184}},
		{"narrow", 100, 30, proseAnchor(100, 2, 27), [2]int{0, 100}},
	}
}

// chirpStateAt is a state whose clock puts the loop at physical time t (GM/c³ from the peak).
func chirpStateAt(t float64) ambientState {
	m := chirpGet()
	u := m.uAt(t) - m.uOpen
	if u < 0 {
		u += m.uLoop
	}
	return ambientState{drift: u / chirpIdleRate}
}

func chirpShot(sz chirpShotSize, s *chirpBio, st ambientState) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	s.draw(c, sz.an, st, 0)
	return dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestChirpStrip renders the chirp for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/gw go test ./internal/pixel -run TestChirpStrip
//
// a whole loop frame by frame, idle against typing, and Enter, at gallery size, in the TUI's
// right-hand column and on a narrow terminal, plus 3× crops of the holes and the grid.
func TestChirpStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	m := chirpGet()
	loop := []float64{m.t0 + 20, m.t0 + 60, -550, -400, -250, -120, -50, -20, -8, -3, 0, 3, 7, 12, 18, 26, 36, 50, 65, 80, 150, m.tLast - 5}
	for _, sz := range chirpShotSizes() {
		var s chirpBio
		var frames []*image.RGBA
		for _, tt := range loop {
			frames = append(frames, chirpShot(sz, &s, chirpStateAt(tt)))
		}
		per := 4
		if sz.name == "column" {
			per = 7
		}
		writePNG(t, dir+"/chirp_loop_"+sz.name+".png", dnaGrid(frames, per))

		for _, tc := range []struct {
			name string
			t    float64
		}{{"early", -500}, {"late", -40}, {"merger", 1}, {"ringdown", 14}} {
			still := chirpShot(sz, &s, chirpStateAt(tc.t))
			writePNG(t, dir+"/chirp_"+tc.name+"_"+sz.name+".png", still)
			if sz.name != "narrow" {
				b := still.Bounds()
				v := chirpViewFor(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
				cc := (int(v.cx)/2 - sz.crop[0])
				cr := int(v.cy) / 4
				zoom := dnaCropCells(still, max(0, cc-18), min(b.Dx()/8, cc+18), max(0, cr-10), cr+10)
				writePNG(t, dir+"/chirp_zoom_"+tc.name+"_"+sz.name+".png", dnaUpscale(zoom, 3))
			}
		}

		// Idle, then typing, from the same moment.
		var mot []*image.RGBA
		for _, typing := range []bool{false, true} {
			mo := Motion{Drift: chirpStateAt(m.t0 + 200).drift}
			for i := 0; i < 4; i++ {
				for k := 0; k < 12; k++ {
					if typing {
						mo.Key(false)
					}
					mo.Step(SceneChirp, true)
				}
				mot = append(mot, chirpShot(sz, &mo.bio.chirp, mo.state(SceneChirp)))
			}
		}
		writePNG(t, dir+"/chirp_motion_"+sz.name+".png", dnaGrid(mot, 4))

		// Enter, frame by frame.
		var ev []*image.RGBA
		mo := Motion{Drift: chirpStateAt(-60).drift}
		mo.Step(SceneChirp, true)
		mo.Send(SceneChirp, true)
		for age := 0; age < int(chirpEnterLife); age++ {
			switch age {
			case 0, 3, 8, 14, 18, 22, 26, 30, 34, 39:
				ev = append(ev, chirpShot(sz, &mo.bio.chirp, mo.state(SceneChirp)))
			}
			mo.Step(SceneChirp, true)
		}
		writePNG(t, dir+"/chirp_enter_"+sz.name+".png", dnaGrid(ev, 5))
	}
}

// TestChirpOne writes one frame at physical time DXH_CHIRP_T per size.
func TestChirpOne(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" || os.Getenv("DXH_CHIRP_T") == "" {
		t.Skip("set DXH_BIO_STRIP and DXH_CHIRP_T")
	}
	tt, _ := strconv.ParseFloat(os.Getenv("DXH_CHIRP_T"), 64)
	for _, sz := range chirpShotSizes() {
		var s chirpBio
		writePNG(t, dir+"/chirp_one_"+sz.name+".png", chirpShot(sz, &s, chirpStateAt(tt)))
	}
}

// The physical constants come out as GW150914's: the chirp mass, the ringdown's 250 Hz and
// 4 ms, the remnant's shadow.
func TestChirpPhysicsMatchesGW150914(t *testing.T) {
	m := chirpGet()
	mcSrc := m.mc * (chirpM1 + chirpM2)
	if mcSrc < 27.8 || mcSrc > 28.4 {
		t.Errorf("chirp mass %.2f M☉ (source frame), want ≈ 28.1", mcSrc)
	}
	if det := mcSrc * (1 + chirpZ); det < 30 || det > 31 {
		t.Errorf("chirp mass %.2f M☉ as measured, want ≈ 30", det)
	}
	if hz := m.fR / chirpMs; hz < 245 || hz > 255 {
		t.Errorf("ringdown %.1f Hz, want ≈ 250", hz)
	}
	if ms := m.tauD * chirpMs * 1e3; ms < 3.8 || ms > 4.2 {
		t.Errorf("damping time %.2f ms, want ≈ 4", ms)
	}
	// Berti, Cardoso & Will's fit gives M_f ω ≈ 0.374 and Q = 2 for a non-spinning hole.
	f, tau := chirpQNM(1, 0)
	if w := 2 * math.Pi * f; math.Abs(w-0.3683) > 0.006 {
		t.Errorf("Schwarzschild ℓ=2 QNM: Mω = %.4f, want 0.3737 (fit ≈ 0.3683)", w)
	}
	if q := math.Pi * f * tau; math.Abs(q-2.1187) > 1e-3 {
		t.Errorf("Schwarzschild Q = %.4f, want 2.1187", q)
	}
	// The Kerr shadow seen pole-on: 3√3 without spin, smaller with it.
	if r := chirpKerrShadow(1e-9); math.Abs(r-3*math.Sqrt(3)) > 1e-9 {
		t.Errorf("shadow at a=0: %v", r)
	}
	prev := chirpKerrShadow(0.01)
	for a := 0.05; a < 0.99; a += 0.05 {
		r := chirpKerrShadow(a)
		if r >= prev {
			t.Fatalf("pole-on shadow grows with spin at a=%.2f", a)
		}
		prev = r
	}
	if r := chirpKerrShadow(chirpSpin); math.Abs(r-5.0546) > 0.002 {
		t.Errorf("pole-on shadow at a=0.67: %.4f, want 5.0546", r)
	}
	// The spherical photon orbit it uses has no angular momentum about the axis (ξ = 0).
	a := chirpSpin
	lo, hi := 1.0, 3.0
	for i := 0; i < 80; i++ {
		r := (lo + hi) / 2
		if r*r*(r-3)+a*a*r+a*a < 0 {
			lo = r
		} else {
			hi = r
		}
	}
	if r := lo; math.Abs((r*r*(3-r)-a*a*(r+1))/(a*(r-1))) > 1e-9 {
		t.Errorf("ξ ≠ 0 at r = %v", r)
	}
	if m.rShadow < 4.8 || m.rShadow > 4.85 {
		t.Errorf("remnant shadow %.3f GM/c²", m.rShadow)
	}
}

// The inspiral obeys the quadrupole formula: df/dt = (96/5) π^{8/3} ℳ^{5/3} f^{11/3}, it opens at
// 30 Hz, takes ~0.17 s from 35 Hz to the peak, and the holes sit at Kepler's separation.
func TestChirpFollowsTheQuadrupoleFormula(t *testing.T) {
	m := chirpGet()
	for _, tt := range []float64{-650, -500, -350, -200, -120} {
		_, _, f0 := m.at(tt - 0.5)
		_, _, f1 := m.at(tt + 0.5)
		_, _, f := m.at(tt)
		got := f1 - f0
		want := 96.0 / 5 * math.Pow(math.Pi, 8.0/3) * math.Pow(m.mc, 5.0/3) * math.Pow(f, 11.0/3)
		if math.Abs(got/want-1) > 0.01 {
			t.Errorf("t=%v: df/dt %.4g, quadrupole formula %.4g", tt, got, want)
		}
		// Kepler: a³ Ω² = M, Ω = π f.
		a := m.sepAt(tt)
		if k := a * a * a * (math.Pi * f) * (math.Pi * f); math.Abs(k-1) > 3e-3 {
			t.Errorf("t=%v: a³Ω²/M = %v", tt, k)
		}
	}
	if _, _, f := m.at(m.t0); math.Abs(f/chirpMs-chirpF0Hz) > 0.05 {
		t.Errorf("opens at %.2f Hz", f/chirpMs)
	}
	ms := chirpTauOf(chirpLIGOHz*chirpMs, m.mc) * chirpMs * 1e3
	if ms < 150 || ms > 200 {
		t.Errorf("35 Hz to coalescence: %.0f ms, want ≈ 0.17–0.2 s", ms)
	}
	// The peak: near 150 Hz, with the separation a few hundred km.
	_, _, fp := m.at(m.tPeak)
	if hz := fp / chirpMs; hz < 115 || hz > 160 {
		t.Errorf("peak at %.0f Hz", hz)
	}
	// Amplitude ∝ f^{2/3} through the inspiral.
	_, a1, f1 := m.at(-600)
	_, a2, f2 := m.at(-200)
	if r := (a2 / a1) / math.Pow(f2/f1, 2.0/3); math.Abs(r-1) > 0.01 {
		t.Errorf("h ∝ f^{2/3} off by %.3f", r)
	}
}

// After the peak the signal is the quasinormal ringdown: 250 Hz, decaying by e every 4 ms; and
// the phase and frequency run smoothly from the chirp into it.
func TestChirpRingsDownAndRunsSmoothly(t *testing.T) {
	m := chirpGet()
	_, a1, f1 := m.at(25)
	_, a2, _ := m.at(25 + m.tauD)
	if math.Abs(f1/m.fR-1) > 0.002 {
		t.Errorf("ringdown frequency %.1f Hz", f1/chirpMs)
	}
	if r := a2 / a1; math.Abs(r-math.Exp(-1)) > 0.01 {
		t.Errorf("one damping time: amplitude ×%.3f, want 1/e", r)
	}
	for i := 2; i < m.n; i++ {
		if m.freq[i] < m.freq[i-1]-1e-12 {
			t.Fatalf("frequency falls at t=%v", m.t0+float64(i)*chirpTabDt)
		}
		d1, d0 := m.phase[i]-m.phase[i-1], m.phase[i-1]-m.phase[i-2]
		if math.Abs(d1-d0) > 0.01 {
			t.Fatalf("phase kinks at t=%v", m.t0+float64(i)*chirpTabDt)
		}
		if da, db := m.amp[i]-m.amp[i-1], m.amp[i-1]-m.amp[i-2]; math.Abs(da-db) > 0.005*m.aPeak {
			t.Fatalf("amplitude kinks at t=%v", m.t0+float64(i)*chirpTabDt)
		}
		if m.u[i] <= m.u[i-1] {
			t.Fatalf("screen time stalls at t=%v", m.t0+float64(i)*chirpTabDt)
		}
	}
	// The slow motion is as the header says.
	slow := func(tt float64) float64 {
		return (m.uAt(tt+1) - m.uAt(tt-1)) / 2 / chirpMs
	}
	for _, c := range []struct{ t, lo, hi float64 }{{m.t0 + 1, 145, 155}, {-150, 155, 175}, {10, 470, 490}} {
		if s := slow(c.t); s < c.lo || s > c.hi {
			t.Errorf("t=%v: slowed %.0f×, want %.0f–%.0f", c.t, s, c.lo, c.hi)
		}
	}
	if m.uLoop < 45 || m.uLoop > 75 {
		t.Errorf("the loop takes %.0f s at rest", m.uLoop)
	}
}

// The lens: exact bending a quarter turn round, matching the weak-field limit far out.
func TestChirpLens(t *testing.T) {
	m := chirpGet()
	if math.Abs(m.lensB[0]-bhBc) > 1e-3 {
		t.Errorf("innermost image at b=%v", m.lensB[0])
	}
	for i := 1; i < len(m.lensX); i++ {
		if m.lensX[i] <= m.lensX[i-1] || m.lensB[i] <= m.lensB[i-1] {
			t.Fatalf("lens map not monotonic at %d", i)
		}
	}
	for _, r := range []float64{30, 60, 85} {
		b, _ := m.lensImage(r)
		// u = sin φ/b + (1 − cos φ)²/b² + O(1/b³) at φ = π/2.
		if w := (r + math.Sqrt(r*r+4*r)) / 2; math.Abs(b-w) > 0.02 {
			t.Errorf("r=%v: b=%.4f, weak field %.4f", r, b, w)
		}
		if b <= r {
			t.Errorf("r=%v: image not pushed out", r)
		}
	}
	if _, ok := m.lensImage(4); ok {
		t.Errorf("a point 4M from the hole should be hidden (inside the photon ring's images)")
	}
}

// Starlight: the full Schwarzschild bending agrees with the black hole scene's independently
// traced table and with the weak-field series, and rays inside the shadow's edge are lost; a
// star right behind a hole makes an Einstein ring between the shadow and about √(4mD).
func TestChirpStarlightBends(t *testing.T) {
	m := chirpGet()
	for _, b := range []float64{5.3, 5.6, 6, 7, 9, 12, 20, 40, 70} {
		got, want := m.bend(b), bhEscape(b)-math.Pi
		if math.Abs(got/want-1) > 0.01 {
			t.Errorf("b=%v: bent %.4f rad, the black hole's table says %.4f", b, got, want)
		}
	}
	for _, b := range []float64{100, 300} {
		if got, want := m.bend(b), chirpBendFar(b); math.Abs(got/want-1) > 1e-3 {
			t.Errorf("b=%v: bent %.5f, weak field %.5f", b, got, want)
		}
	}
	if a := m.bend(5.19); !math.IsInf(a, 1) {
		t.Errorf("a ray inside the shadow's edge escapes (bent %v)", a)
	}
	// The Einstein ring of each hole: θ = D·α(θ/m), solved by bisection.
	for _, mass := range []float64{chirpQ1, chirpQ2, chirpMf} {
		lo, hi := float64(bhBc*mass)*1.0001, 10*mass+chirpStarD
		for i := 0; i < 60; i++ {
			mid := (lo + hi) / 2
			if mid < chirpStarD*m.bend(mid/mass) {
				lo = mid
			} else {
				hi = mid
			}
		}
		weak := math.Sqrt(4 * mass * chirpStarD)
		// Strong-field bending widens it a little past the weak-field radius.
		t.Logf("mass %.2f: Einstein ring at %.2f M, %.2f shadow radii (weak field %.2f M)", mass, lo, lo/(bhBc*mass), weak)
		if R := bhBc * mass; lo < 1.05*R || lo > 1.8*R || lo < weak || lo > 1.5*weak {
			t.Errorf("mass %.2f: Einstein ring at %.2f M (shadow %.2f, weak field %.2f)", mass, lo, R, weak)
		}
	}
}

// The stars: far from the holes they hold still as the binary swings (only the slow drift and
// the camera's easing move them, a dot every second or so); near the shadows they swim.
func TestChirpStarsSwimNearTheHolesOnly(t *testing.T) {
	m := chirpGet()
	an := CenteredAnchor(180, 56)
	draw := func(st ambientState) *dotCanvas {
		c := newDotCanvas(360, 224)
		var s chirpBio
		s.draw(c, an, st, 0)
		return c
	}
	st := chirpStateAt(-300)
	a := draw(st)
	st.drift += IdleDrift
	b := draw(st)
	tt, _ := chirpNow(st)
	fr := m.frameAt(tt)
	v := chirpViewFor(a, an)
	v.s *= 1 + float64(chirpZoom*m.zoomAt(tt))
	var farStars, farMoved, nearStars, nearMoved int
	for y := 0; y < a.h; y++ {
		for x := 0; x < a.w; x++ {
			i := y*a.w + x
			starA := a.mat[i] == matBHStar || a.mat[i] == matBHStarDim
			starB := b.mat[i] == matBHStar || b.mat[i] == matBHStarDim
			if !starA && !starB {
				continue
			}
			px, py := v.phys(x, y)
			near := math.MaxFloat64
			for _, h := range fr.holes {
				near = math.Min(near, math.Hypot(px-h.x, py-h.y)/h.R)
			}
			moved := starA != starB
			switch {
			case near > chirpStarNear1+1:
				farStars++
				if moved {
					farMoved++
				}
			case near < 2:
				nearStars++
				if moved {
					nearMoved++
				}
			}
		}
	}
	t.Logf("far: %d star dots, %d changed a tick; near: %d, %d changed", farStars, farMoved, nearStars, nearMoved)
	if farStars < 40 || nearStars < 40 {
		t.Fatalf("too few stars: %d far, %d near the holes", farStars, nearStars)
	}
	far, near := float64(farMoved)/float64(farStars), float64(nearMoved)/float64(nearStars)
	if far > 0.35 || near < 2.5*far || near < 0.5 {
		t.Errorf("a tick changes %.0f%% of the far star dots and %.0f%% of those near the holes", 100*far, 100*near)
	}
}

func chirpLit(c *dotCanvas) int {
	n := 0
	for row := 0; row < c.h/4; row++ {
		for col := 0; col < c.w/2; col++ {
			if bits, _, _ := c.cell(col, row); bits != 0 {
				n++
			}
		}
	}
	return n
}

// A fresh clock opens mid-inspiral with waves already on the grid, and every moment of the
// loop draws something; draw is pure.
func TestChirpOpensMidInspiralAndDrawsPurely(t *testing.T) {
	m := chirpGet()
	tt, _ := chirpNow(ambientState{})
	if _, _, f := m.at(tt); math.Abs(f/chirpMs-chirpOpenHz) > 0.5 {
		t.Errorf("a fresh clock opens at %.1f Hz", f/chirpMs)
	}
	an := CenteredAnchor(184, 44)
	var s chirpBio
	for _, seed := range varietySeeds {
		for _, st := range []ambientState{{}, chirpStateAt(-30), chirpStateAt(2), chirpStateAt(14), {pos: 900, drift: 3, vel: 2, event: 9, eventPos: 880}, {drift: 4e7}} {
			st.seed = seed
			chirpCheckPure(t, &s, an, st)
		}
	}
	// Waves on the grid at the opening: some dots squeezed bright.
	for _, seed := range varietySeeds {
		c := newDotCanvas(360, 224)
		s.draw(c, CenteredAnchor(180, 56), ambientState{seed: seed}, 0)
		crest := 0
		for i, k := range c.ink {
			if k != inkNone && (c.mat[i] == matChirpCrest || c.mat[i] == matChirpCrestHi) {
				crest++
			}
		}
		if crest < 40 {
			t.Errorf("seed %#x: only %d squeezed grid dots at the opening", seed, crest)
		}
	}
}

// chirpCheckPure draws st three times (twice with the same memory, once fresh): the frames
// match and light at least 200 cells.
func chirpCheckPure(t *testing.T, s *chirpBio, an spaceAnchor, st ambientState) {
	t.Helper()
	{
		a, b, c := newDotCanvas(368, 176), newDotCanvas(368, 176), newDotCanvas(368, 176)
		s.draw(a, an, st, 5)
		s.draw(b, an, st, 5)
		(&chirpBio{}).draw(c, an, st, 5)
		for i := range a.ink {
			if a.ink[i] != b.ink[i] || a.mat[i] != b.mat[i] || a.ink[i] != c.ink[i] || a.mat[i] != c.mat[i] {
				t.Fatalf("frames differ at dot %d", i)
			}
		}
		if n := chirpLit(a); n < 200 {
			t.Errorf("seed %#x drift %v: only %d lit cells", st.seed, st.drift, n)
		}
	}
}

// The loop is seamless: the frame just before it wraps and just after are nearly the same.
func TestChirpLoopIsSeamless(t *testing.T) {
	m := chirpGet()
	an := CenteredAnchor(120, 40)
	var s chirpBio
	for _, seed := range varietySeeds {
		for lap := 0; lap < 3; lap++ { // (at a varied seed each lap turns its own way)
			at := func(u float64) *dotCanvas {
				c := newDotCanvas(240, 160)
				d := u - m.uOpen
				if d < 0 {
					d += m.uLoop
				}
				d += float64(lap) * m.uLoop
				s.draw(c, an, ambientState{drift: d / chirpIdleRate, seed: seed}, 0)
				return c
			}
			a, b := at(m.uLoop-0.02), at(0.02)
			diff, lit := 0, 0
			for i := range a.ink {
				if a.ink[i] != inkNone || b.ink[i] != inkNone {
					lit++
					if a.ink[i] != b.ink[i] {
						diff++
					}
				}
			}
			if float64(diff) > 0.03*float64(lit) {
				t.Errorf("seed %#x lap %d: %d of %d lit dots change across the seam", seed, lap, diff, lit)
			}
		}
	}
}

// Calm: the holes glide (a couple of dots a tick at the column's scale) and the grid sways
// rather than shimmers — most of the change is the waves' arms sweeping round, strongest late in
// the inspiral; typing runs it faster but smoothly. The plunge and the flash are left out (they
// are the deliberate fast moment).
func TestChirpMovesCalmly(t *testing.T) {
	m := chirpGet()
	for _, sz := range []struct {
		name       string
		cols, rows int
		an         spaceAnchor
	}{{"gallery", 180, 56, CenteredAnchor(180, 56)}, {"tui", 184, 44, proseAnchor(184, 2, 42)}} {
		for _, seed := range varietySeeds {
			chirpCheckPace(t, m, seed, sz.name, sz.cols, sz.rows, sz.an)
		}
	}
}

func chirpCheckPace(t *testing.T, m *chirpModel, seed uint32, size string, cols, rows int, an spaceAnchor) {
	t.Helper()
	for _, tc := range []struct {
		name         string
		from         float64
		vel          float64
		cells, holes float64
	}{
		{"early idle", m.t0 + 150, 0, 0.3, 2.4},
		{"late idle", -150, 0, 0.3, 2.8},
		{"early typing", m.t0 + 150, MaxVel, 0.5, 5.5},
		{"ringdown idle", 15, 0, 0.35, 1},
		{"leaving idle", 62, 0, 0.3, 1},
		{"leaving typing", 62, MaxVel, 0.35, 1},
		{"settled", chirpEndM, 0, 0.05, 0.1}, // only the stars drifting behind
	} {
		mo := Motion{Drift: chirpStateAt(tc.from).drift, Seed: seed}
		mo.Vel = tc.vel
		mo.Step(SceneChirp, true)
		prev, _ := mo.Frame(SceneChirp, cols, rows, an, nil)
		v := chirpViewFor(newDotCanvas(cols*2, rows*4), an)
		hole := func() (float64, float64) {
			st := mo.state(SceneChirp)
			tt, _ := chirpNow(st)
			fr := m.frameOf(tt, chirpOrientOf(st))
			return v.at(fr.holes[1].x, fr.holes[1].y)
		}
		hx, hy := hole()
		var flips, lit, move float64
		const ticks = 15
		for k := 0; k < ticks; k++ {
			mo.Vel = tc.vel
			mo.Step(SceneChirp, true)
			cells, _ := mo.Frame(SceneChirp, cols, rows, an, nil)
			for j := range cells {
				if cells[j].Bits != 0 || prev[j].Bits != 0 {
					lit++
					if cells[j].Bits != prev[j].Bits || cells[j].Ink != prev[j].Ink {
						flips++
					}
				}
			}
			prev = cells
			x, y := hole()
			move = math.Max(move, math.Hypot(x-hx, y-hy)*5/v.s) // as if drawn at 5 dots per M
			hx, hy = x, y
		}
		share := flips / lit
		t.Logf("seed %#x %s %s: %.1f%% of lit cells change a tick; the lighter hole moves ≤ %.2f dots a tick (at 5 dots/M)", seed, size, tc.name, share*100, move)
		if share > tc.cells {
			t.Errorf("seed %#x %s %s: %.0f%% of lit cells change every tick", seed, size, tc.name, share*100)
		}
		if tc.from < 0 && move > tc.holes {
			t.Errorf("seed %#x %s %s: a hole jumps %.2f dots in a tick", seed, size, tc.name, move)
		}
	}
}

// The readout fits the HUD and tells the truth all the way round; the toast names Enter.
func TestChirpReadoutAndToast(t *testing.T) {
	if !strings.Contains(chirpToast, "Enter") || !strings.Contains(Toast(SceneChirp), "Enter") {
		t.Fatalf("toast %q", chirpToast)
	}
	m := chirpGet()
	var s chirpBio
	seen := map[string]bool{}
	for u := 0.0; u < m.uLoop; u += 0.25 {
		st := ambientState{drift: wrapModF(u-m.uOpen, m.uLoop) / chirpIdleRate}
		r := s.readout(st, 0)
		if n := utf8.RuneCountInString(r); n == 0 || n > 28 {
			t.Fatalf("readout %q is %d runes", r, n)
		}
		key := r
		if strings.HasPrefix(r, "f = ") {
			key = "f ="
		}
		seen[key] = true
	}
	for _, want := range []string{"new binary · 36 + 29 M☉", "f =", "merger · 62 M☉", "ringdown · 250 Hz", "62 M☉ · spin 0.67", "3 M☉c² radiated as waves"} {
		if !seen[want] {
			t.Errorf("never reads %q (saw %v)", want, seen)
		}
	}
	// Mid-inspiral at 35 Hz: the separation is Kepler's, ~840 km.
	if r := s.readout(chirpStateAt(m.tc-chirpTauOf(chirpLIGOHz*chirpMs, m.mc)), 0); r != "f = 35 Hz · a = 840 km" {
		t.Errorf("at 35 Hz: %q", r)
	}
	// Enter: the detectors, at every seed and for several Enters in a row.
	for _, seed := range varietySeeds {
		mo := Motion{Drift: 10, Seed: seed}
		for n := 0; n < 3; n++ {
			mo.Step(SceneChirp, true)
			mo.Send(SceneChirp, true)
			var says []string
			for k := 0; k < int(chirpEnterLife)+2; k++ {
				r := mo.Readout(SceneChirp, nil)
				if n := utf8.RuneCountInString(r); n > 28 {
					t.Fatalf("readout %q is %d runes", r, n)
				}
				if len(says) == 0 || says[len(says)-1] != r {
					says = append(says, r)
				}
				mo.Step(SceneChirp, true)
			}
			if len(says) < 4 || !strings.Contains(says[0], "6.9 ms") || !strings.Contains(says[1], "inverted") || says[2] != "L1 = H1 · one wave" {
				t.Errorf("seed %#x Enter %d reads %q", seed, n, says)
			}
		}
	}
}

// Enter stays in the picture: only the strip changes (no jump of the camera or the scene), and
// it shows two traces, the red one 6.9 ms later and inverted, then laid on the blue.
func TestChirpEnterIsInPicture(t *testing.T) {
	for _, sa := range chirpSeededAnchors([]spaceAnchor{CenteredAnchor(120, 40), proseAnchor(184, 2, 40)}) {
		an := sa.an
		c0 := newDotCanvas(368, 176)
		v := chirpViewFor(c0, an)
		st := chirpStateAt(-80)
		st.seed = sa.seed
		var plain, ev chirpBio
		plain.draw(c0, an, st, 0)
		ev.send(st, 0)
		for _, age := range []float64{0, 5, 12, 20, 26, 32, 39} {
			s := st
			s.drift += age * IdleDrift
			a, b := newDotCanvas(368, 176), newDotCanvas(368, 176)
			plain.draw(a, an, s, 0)
			ev.draw(b, an, s, 0)
			red, blue := 0, 0
			for y := 0; y < a.h; y++ {
				for x := 0; x < a.w; x++ {
					i := y*a.w + x
					inStrip := y >= v.sTop-2 && y <= v.sBot+2 && x >= v.sx0-3 && x <= v.sx1+3
					if !inStrip && (a.ink[i] != b.ink[i] || a.mat[i] != b.mat[i]) {
						t.Fatalf("age %v: Enter changed the picture at %d,%d", age, x, y)
					}
					switch b.mat[i] {
					case matChirpH1:
						red++
					case matChirpL1:
						blue++
					}
				}
			}
			if age > 5 && age < 34 && (red < 20 || blue < 20) {
				t.Errorf("age %v: %d red, %d blue trace dots", age, red, blue)
			}
		}
	}
}

type chirpSeededAnchor struct {
	seed uint32
	an   spaceAnchor
}

// chirpSeededAnchors is every anchor at every variety seed.
func chirpSeededAnchors(ans []spaceAnchor) []chirpSeededAnchor {
	var out []chirpSeededAnchor
	for _, seed := range varietySeeds {
		for _, an := range ans {
			out = append(out, chirpSeededAnchor{seed, an})
		}
	}
	return out
}

// Variety: at seed 0 every lap is the classic one; at a varied seed each lap's orbit starts at
// its own angle (and some turn the other way), fixed through the lap, and each showing's sky and
// each Enter's beats differ, the beats staying near their classic timing.
func TestChirpVariesByLapShowingAndEnter(t *testing.T) {
	m := chirpGet()
	lapAt := func(seed uint32, lap int, tt float64) chirpOrient {
		// (the clock's laps run from the binary forming to the remnant's hold)
		st := ambientState{drift: (m.uAt(tt) - m.uOpen + float64(lap+1)*m.uLoop) / chirpIdleRate, seed: seed}
		return chirpOrientOf(st)
	}
	for lap := 0; lap < 4; lap++ {
		if o := lapAt(0, lap, -300); o != (chirpOrient{0, 1}) {
			t.Fatalf("seed 0 lap %d turns %+v", lap, o)
		}
	}
	for _, seed := range varietySeeds[1:] {
		seen := map[chirpOrient]bool{}
		senses := map[float64]bool{}
		for lap := 0; lap < 8; lap++ {
			o := lapAt(seed, lap, m.t0+30)
			for _, tt := range []float64{-500, -40, 0, 30, m.tLast - 3} {
				if lapAt(seed, lap, tt) != o {
					t.Fatalf("seed %#x lap %d: the orbit turns mid-lap", seed, lap)
				}
			}
			seen[o], senses[o.sense] = true, true
		}
		if len(seen) < 6 || len(senses) < 2 {
			t.Errorf("seed %#x: laps hardly vary (%d orientations, senses %v)", seed, len(seen), senses)
		}
		if l := chirpLookOf(ambientState{seed: seed}); l.sky == 5113 || l.dens < 0.8*chirpStarDensity || l.dens > 1.2*chirpStarDensity {
			t.Errorf("seed %#x: sky %+v", seed, l)
		}
		var s chirpBio
		beats := map[[2]float64]bool{}
		for k := 0; k < 6; k++ {
			st := ambientState{seed: seed, drift: float64(10 + 7*k)}
			s.send(st, 0)
			slide, match := s.enterBeats(st)
			if slide < 0.39 || slide > 0.51 || match-slide < 0.25 || match > 0.86 {
				t.Errorf("seed %#x Enter %d: beats %.3f, %.3f", seed, k, slide, match)
			}
			beats[[2]float64{slide, match}] = true
		}
		if len(beats) < 4 {
			t.Errorf("seed %#x: Enters keep the same beats", seed)
		}
	}
}

// The strip's marker is now: it sits at the current physical time's place in the window.
func TestChirpStripMarkerKeepsTime(t *testing.T) {
	m := chirpGet()
	an := CenteredAnchor(120, 40)
	for _, tt := range []float64{-500, -100, -20, 5, 30} {
		c := newDotCanvas(240, 160)
		var s chirpBio
		st := chirpStateAt(tt)
		s.draw(c, an, st, 0)
		now, _ := chirpNow(st)
		v := chirpViewFor(c, an)
		span := float64(v.sx1-v.sx0) * chirpMPerDot
		end := math.Min(now+0.12*span, chirpStripPost)
		want := v.sx0 + int(math.Floor((now-(end-span))/chirpMPerDot))
		got := -1
		for x := v.sx0; x <= v.sx1; x++ {
			if c.matAt(x, v.sTop-2) == matChirpMarker && c.at(x, v.sTop-2) != inkNone {
				got = x
			}
		}
		if got != want {
			t.Errorf("t=%v: marker at %d, want %d", tt, got, want)
		}
		_ = m
	}
}

// Frames are quick: the first (which builds the tables) and the rest.
func TestChirpFrameTimes(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	an := proseAnchor(184, 2, 42)
	var s chirpBio
	t0 := time.Now()
	s.draw(newDotCanvas(368, 176), an, ambientState{}, 0)
	first := time.Since(t0)
	const n = 40
	t0 = time.Now()
	for k := 0; k < n; k++ {
		s.draw(newDotCanvas(368, 176), an, chirpStateAt(-60+float64(2*k)), 0)
	}
	each := time.Since(t0) / n
	t.Logf("184×44: first frame %v, then %v a frame", first, each)
	if first > 500*time.Millisecond || each > 100*time.Millisecond {
		t.Errorf("far too slow: first %v, then %v", first, each)
	}
}

// TestChirpLongReplay writes a long replay — two whole loops (inspiral, merger, ringdown, the
// new binary) at rest and typing in bursts, Enter now and then — to compare the wasm build
// with native byte for byte:
//
//	DXH_CHIRP_REPLAY=/tmp/gw-native.bin go test ./internal/pixel -run TestChirpLongReplay
//
// A node script plays the same key/send/step script through pixel.wasm with
// web/pixel/pixel-core.js's engine (as web/pixel/check.mjs does for the shared replay):
// engine.start('chirp', cols, rows) per size, the same 1,000 ticks, and frame() plus status()
// every 5th tick.
func TestChirpLongReplay(t *testing.T) {
	path := os.Getenv("DXH_CHIRP_REPLAY")
	if path == "" {
		t.Skip("set DXH_CHIRP_REPLAY=<file>")
	}
	var b []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 1000; s++ {
			if s%250 < 80 && s%3 != 0 {
				mo.Key(false)
				mo.Key(s%7 == 0)
			}
			if s%97 == 40 {
				mo.Send(SceneChirp, true)
			}
			mo.Step(SceneChirp, true)
			if s%5 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneChirp, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(SceneChirp, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
