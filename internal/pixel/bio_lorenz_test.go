package pixel

import (
	"image"
	"math"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type lorenzShotSize struct {
	name       string
	cols, rows int
	an         spaceAnchor
	crop       [2]int // columns shown
}

func lorenzShotSizes() []lorenzShotSize {
	return []lorenzShotSize{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 40), [2]int{112, 184}},
		{"narrow", 100, 30, proseAnchor(100, 2, 27), [2]int{0, 100}},
	}
}

func lorenzShot(sz lorenzShotSize, mo *Motion) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	mo.bio.lorenz.draw(c, sz.an, mo.state(SceneLorenz), mo.Tick)
	return dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestLorenzStrip renders the lorenz scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/sci-lorenz go test ./internal/pixel -run TestLorenzStrip
//
// a still and a 3× crop, a slow turn, idle then typing, and Enter's butterfly effect frame by
// frame until the two particles have parted, at gallery size, in the TUI's right-hand column
// and on a narrow terminal.
func TestLorenzStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range lorenzShotSizes() {
		var mo Motion
		still := lorenzShot(sz, &mo)
		writePNG(t, dir+"/lorenz_still_"+sz.name+".png", still)
		b := still.Bounds()
		zoom := dnaCropCells(still, b.Dx()/8/2-16, b.Dx()/8/2+16, sz.rows/2-10, sz.rows/2+10)
		writePNG(t, dir+"/lorenz_zoom_"+sz.name+".png", dnaUpscale(zoom, 3))

		per := 4
		if sz.name == "column" {
			per = 6
		}
		// A slow turn: every 90 ticks (~11 s) at rest.
		var turn []*image.RGBA
		mo = Motion{}
		for i := 0; i < 8; i++ {
			turn = append(turn, lorenzShot(sz, &mo))
			for k := 0; k < 130; k++ {
				mo.Step(SceneLorenz, true)
			}
		}
		writePNG(t, dir+"/lorenz_turn_"+sz.name+".png", dnaGrid(turn, per))

		// Idle, then typing: a frame every 12 ticks.
		var motion []*image.RGBA
		mo = Motion{}
		for i := 0; i < 8; i++ {
			for k := 0; k < 12; k++ {
				if i >= 4 && k%2 == 0 {
					mo.Key(false)
					mo.Key(false)
				}
				mo.Step(SceneLorenz, true)
			}
			motion = append(motion, lorenzShot(sz, &mo))
		}
		writePNG(t, dir+"/lorenz_motion_"+sz.name+".png", dnaGrid(motion, per))

		// The time-lapse tick by tick: eight consecutive frames from just after Enter.
		var lapse []*image.RGBA
		mo = Motion{}
		mo.Send(SceneLorenz, true)
		for age := 0; age < 34; age++ {
			if age >= 26 {
				lapse = append(lapse, lorenzShot(sz, &mo))
			}
			mo.Step(SceneLorenz, true)
		}
		writePNG(t, dir+"/lorenz_lapse_"+sz.name+".png", dnaGrid(lapse, per))

		// Enter: the twin released, the time-lapse, the peel.
		var ev []*image.RGBA
		mo = Motion{}
		for i := 0; i < 20; i++ {
			mo.Step(SceneLorenz, true)
		}
		mo.Send(SceneLorenz, true)
		shots, forked := 0, 0
		for age := 0; age < 1200 && shots < 28; age++ {
			sim := mo.bio.lorenz.sim
			if (forked == 0 && sim.gap() > 1) || (forked > 0 && forked < 3 && age%4 == 0) {
				// A 3× crop round the head as the two fork.
				g := lorenzFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an, mo.state(SceneLorenz))
				hx, hy, _ := g.project(sim.head().p)
				col, row := int(hx)/2-sz.crop[0], int(hy)/4
				fork := dnaCropCells(lorenzShot(sz, &mo), col-14, col+14, row-7, row+7)
				writePNG(t, dir+"/lorenz_fork"+string(rune('0'+forked))+"_"+sz.name+".png", dnaUpscale(fork, 3))
				forked++
			}
			early := age == 0 || age == 2 || age == 5 || age == 10 || age == 20 || age == 40 || age == 60 || age == 80
			if early || (age > 80 && sim.gap() >= 0.1 && age%10 == 0) {
				ev = append(ev, lorenzShot(sz, &mo))
				t.Logf("%s shot %d: age %d gap %.3g readout %q", sz.name, shots, age, sim.gap(), mo.Readout(SceneLorenz, nil))
				shots++
			}
			mo.Step(SceneLorenz, true)
		}
		en := 4
		if sz.name == "column" {
			en = 8
		}
		writePNG(t, dir+"/lorenz_enter_"+sz.name+".png", dnaGrid(ev, en))
	}
}

// TestLorenzEnterTiming reports how long Enter's butterfly effect takes to show, released at
// many moments: ticks until the gap is visible (0.5, a dot or two), until the two are far apart
// on different wings (when the twin starts to linger, then fade), and that they always get there.
func TestLorenzEnterTiming(t *testing.T) {
	// How many of 50 twins part onto different wings is a sample of a chaotic flow: ~45 on
	// average, between ~39 and ~48 from one showing (or one seed's release directions) to the
	// next. The classic showing must reach 44; the varied ones 44 on average, and none fewer
	// than 38.
	pooled, varied := 0, 0
	for _, seed := range varietySeeds {
		split := lorenzEnterTiming(t, seed)
		switch {
		case seed == 0 && split < 44: // all reach different wings; a few only for a moment
			t.Errorf("the twins ended up on different wings in only %d of 50 releases", split)
		case seed != 0 && split < 38:
			t.Errorf("seed %#x: the twins ended up on different wings in only %d of 50 releases", seed, split)
		case seed != 0:
			pooled, varied = pooled+split, varied+1
		}
	}
	if varied >= 3 && pooled < 44*varied { // an average needs a few showings (-short runs one)
		t.Errorf("varied showings: the twins ended up on different wings in only %d of %d releases", pooled, 50*varied)
	}
}

// lorenzEnterTiming releases 50 twins over a showing at seed (each its own way at a varied
// seed), times the butterfly effect, and counts the twins that parted onto different wings.
func lorenzEnterTiming(t *testing.T, seed uint32) int {
	var toDot, toApart []int
	split := 0
	base := newLorenzSim(seed)
	for k := 0; k < 50; k++ {
		s := base.clone()
		for i := 0; i < k*37; i++ {
			s.tick(0)
		}
		s.release(k * 7919)
		dot, apart, run, wings := -1, -1, 0, false
		for age := 1; age < 3000 && s.twin.on; age++ {
			s.tick(0)
			// Both shown, on different wings, for a second running.
			if s.twin.visible() > 0.5 && s.gap() > 5 && (s.p.x > 0) != (s.twin.q.x > 0) {
				if run++; run == 8 {
					wings = true
				}
			} else {
				run = 0
			}
			if dot < 0 && s.gap() > 0.5 {
				dot = age
			}
			if apart < 0 && s.twin.apart >= 0 {
				apart = age
			}
		}
		if wings {
			split++
		}
		toDot = append(toDot, dot)
		toApart = append(toApart, apart)
	}
	sort.Ints(toDot)
	sort.Ints(toApart)
	t.Logf("seed %#x: ticks to a dot apart: min %d median %d max %d", seed, toDot[0], toDot[25], toDot[49])
	t.Logf("seed %#x: ticks until far apart on different wings: min %d median %d max %d", seed, toApart[0], toApart[25], toApart[49])
	t.Logf("seed %#x: on different wings for a second or more before the twin fades: %d of 50", seed, split)
	if toDot[0] < 30 || toDot[25] > 200 || toApart[0] < 0 || toApart[25] > 600 {
		t.Fatalf("seed %#x: the butterfly effect takes too long: %v", seed, toApart)
	}
	return split
}

// The equations, the fixed points and the chaos, checked against the integrator the scene uses.
func TestLorenzFacts(t *testing.T) {
	cp := lorenzFixed()
	if math.Abs(cp.x-6*math.Sqrt2) > 1e-12 || cp.z != 27 {
		t.Fatalf("C+ = %+v, want (6√2, 6√2, 27)", cp)
	}
	for _, f := range []lorenzVec{{}, cp, {-cp.x, -cp.y, cp.z}} {
		if n := lorenzField(f).norm(); n > 1e-12 {
			t.Fatalf("the flow at fixed point %+v is %g, want 0", f, n)
		}
	}
	// The symmetry: a half-turn about z maps the flow onto itself.
	p := lorenzVec{3.1, -7.4, 22.5}
	a, b := lorenzField(p), lorenzField(lorenzVec{-p.x, -p.y, p.z})
	if a.x != -b.x || a.y != -b.y || a.z != b.z {
		t.Fatalf("the flow isn't symmetric under (x, y, z) → (−x, −y, z): %+v vs %+v", a, b)
	}
	// Bounded, and the largest Lyapunov exponent ≈ 0.906 (Benettin: a neighbour renormalised
	// back to 1e-8 every 0.5 time units).
	p = lorenzVec{1, 1, 1}
	for i := 0; i < 5000; i++ {
		p = lorenzRK4(p, lorenzStepMax)
	}
	q := lorenzVec{p.x + 1e-8, p.y, p.z}
	sum, T := 0.0, 0.0
	for k := 0; k < 1600; k++ {
		for i := 0; i < 125; i++ {
			p, q = lorenzRK4(p, lorenzStepMax), lorenzRK4(q, lorenzStepMax)
			if !p.ok() {
				t.Fatalf("the flow left the attractor: %+v", p)
			}
		}
		d := p.dist(q)
		sum += math.Log(d / 1e-8)
		T += 0.5
		f := 1e-8 / d
		q = lorenzVec{p.x + (q.x-p.x)*f, p.y + (q.y-p.y)*f, p.z + (q.z-p.z)*f}
	}
	if lam := sum / T; math.Abs(lam-0.906) > 0.05 {
		t.Fatalf("largest Lyapunov exponent %.3f, want ≈ 0.906", lam)
	} else {
		t.Logf("largest Lyapunov exponent over %.0f time units: %.3f", T, lam)
	}
}

// The loop symbols are the wing (sign of x) at each crest of z.
func TestLorenzLoopSymbols(t *testing.T) {
	s := newLorenzSim(0)
	loops := s.loops
	for i := 0; i < 2000; i++ {
		before := s.loops
		s.tick(0)
		if s.loops > before && s.loops == before+1 {
			if got, want := s.wings&1 == 1, s.p.x > 0; got != want {
				t.Fatalf("loop %d: symbol %v but x = %.2f", s.loops, got, s.p.x)
			}
		}
	}
	if n := s.loops - loops; n < 15 || n > 40 { // a loop every ~11 s
		t.Fatalf("%d loops in 2000 ticks (4 minutes) at rest", n)
	}
	if w := lorenzWings(0b1011, 4); w != "…RLRR" {
		t.Fatalf("lorenzWings = %q", w)
	}
}

func TestLorenzMaterialsAndToast(t *testing.T) {
	mats := []pixelMat{matLorenzColdFar, matLorenzCold, matLorenzColdLit, matLorenzWarmFar, matLorenzWarm,
		matLorenzWarmLit, matLorenzGhostCold, matLorenzGhostWarm, matLorenzHead, matLorenzTwin, matLorenzTwinDim, matLorenzFixed}
	if len(mats) > 12 || int(matLorenzFixed-matLorenzColdFar) != len(mats)-1 {
		t.Fatalf("lorenz uses %d materials, want at most 12 in one block", len(mats))
	}
	for _, m := range mats {
		if _, ok := MatHex(m); !ok {
			t.Fatalf("material %d has no colour", m)
		}
	}
	if !strings.Contains(lorenzToast, "Enter") || !strings.HasPrefix(lorenzToast, "✦ lorenz · ") {
		t.Fatalf("toast %q", lorenzToast)
	}
}

// draw is a pure function of the state: two draws match, and drawing moves nothing on.
func TestLorenzDrawIsPure(t *testing.T) {
	var mo Motion
	for i := 0; i < 40; i++ {
		mo.Step(SceneLorenz, true)
	}
	mo.Send(SceneLorenz, true)
	for i := 0; i < 100; i++ {
		mo.Step(SceneLorenz, true)
	}
	sim := mo.bio.lorenz.sim
	n, p, q := sim.n, sim.p, sim.twin.q
	a, _ := mo.Frame(SceneLorenz, 184, 44, proseAnchor(184, 2, 40), nil)
	b, _ := mo.Frame(SceneLorenz, 184, 44, proseAnchor(184, 2, 40), nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("two draws differ at cell %d", i)
		}
	}
	if sim.n != n || sim.p != p || sim.twin.q != q {
		t.Fatal("drawing moved the flow on")
	}
	// The preview (Enter's event on a never-stepped scene) doesn't touch the live state.
	var fresh lorenzBio
	c := newDotCanvas(240, 160)
	fresh.draw(c, CenteredAnchor(120, 40), ambientState{event: 10}, 0)
	if fresh.sim.twin.on || fresh.sim.ticks != 0 {
		t.Fatal("the preview released a twin into the live state")
	}
}

// The same script gives the same scene, and a scene that isn't shown doesn't move.
func TestLorenzDeterministicAndOnlyWhenShown(t *testing.T) {
	run := func() *Motion {
		var mo Motion
		for i := 0; i < 400; i++ {
			if i%50 < 10 {
				mo.Key(i%7 == 0)
			}
			if i == 120 {
				mo.Send(SceneLorenz, true)
			}
			mo.Step(SceneLorenz, true)
		}
		return &mo
	}
	a, b := run(), run()
	sa, sb := a.bio.lorenz.sim, b.bio.lorenz.sim
	if sa.p != sb.p || sa.t != sb.t || sa.n != sb.n || sa.twin != sb.twin || sa.wings != sb.wings || sa.loops != sb.loops {
		t.Fatal("two runs of the same script differ")
	}
	for i := range sa.hist {
		if sa.hist[i] != sb.hist[i] {
			t.Fatal("two runs of the same script remember different paths")
		}
	}
	before := a.bio.lorenz.sim.n
	for i := 0; i < 10; i++ {
		a.Step(SceneLorenz, false)
	}
	if a.bio.lorenz.sim.n != before {
		t.Fatal("the flow moved while the scene wasn't shown")
	}
}

func TestLorenzReadout(t *testing.T) {
	check := func(r string) {
		t.Helper()
		if n := utf8.RuneCountInString(r); n == 0 || n > 28 || strings.Contains(r, "NaN") || strings.Contains(r, "Inf") {
			t.Fatalf("readout %q (%d runes)", r, n)
		}
	}
	var mo Motion
	r := mo.Readout(SceneLorenz, nil)
	if !strings.HasPrefix(r, "…") || !strings.HasSuffix(r, " loops") {
		t.Fatalf("resting readout %q", r)
	}
	check(r)
	mo.Send(SceneLorenz, true)
	if r := mo.Readout(SceneLorenz, nil); r != "Δ 1e−8 → 1.0e−8 · t+0.0" {
		t.Fatalf("readout at the release %q", r)
	}
	seen := map[byte]bool{}
	for i := 0; i < 1500; i++ {
		mo.Step(SceneLorenz, true)
		r := mo.Readout(SceneLorenz, nil)
		check(r)
		if strings.HasPrefix(r, "Δ") {
			seen['d'] = true
			if strings.Contains(r, "e−") {
				seen['e'] = true
			}
		} else if seen['d'] {
			seen['b'] = true // back to the loops once the twin has faded
		}
	}
	if !seen['e'] || !seen['b'] {
		t.Fatalf("readout never went through the gap and back: %v", seen)
	}
	for _, d := range []float64{1e-8, 3.2e-5, 0.0999, 0.42, 3.14, 14.7, 1e9} {
		check("Δ 1e−8 → " + lorenzGap(d) + " · t+21.7")
	}
	if g := lorenzGap(3.2e-5); g != "3.2e−5" {
		t.Fatalf("lorenzGap(3.2e-5) = %q", g)
	}
	if c := lorenzCount(1234567); c != "1,234,567" {
		t.Fatalf("lorenzCount = %q", c)
	}
	big := Motion{Pos: 2e6, Drift: 5e5, Vel: 1}
	check(big.Readout(SceneLorenz, nil))
}

// A fresh scene opens on a whole butterfly: both wings lit, the head bright.
func TestLorenzOpensOnTheWholeButterfly(t *testing.T) {
	for _, seed := range varietySeeds {
		lorenzOpens(t, seed)
	}
}

// lorenzOpens checks the opening frame at one variety seed.
func lorenzOpens(t *testing.T, seed uint32) {
	mo := Motion{Seed: seed}
	cells, _ := mo.Frame(SceneLorenz, 120, 40, CenteredAnchor(120, 40), nil)
	count := map[pixelMat]int{}
	for _, c := range cells {
		if c.Bits != 0 {
			count[c.Mat]++
		}
	}
	for _, m := range []pixelMat{matLorenzCold, matLorenzWarm, matLorenzHead, matLorenzGhostCold, matLorenzGhostWarm, matLorenzFixed} {
		if count[m] == 0 {
			t.Fatalf("seed %#x: material %d missing from the opening frame: %v", seed, m, count)
		}
	}
	if count[matLorenzColdLit]+count[matLorenzWarmLit] < 20 {
		t.Fatalf("seed %#x: too little bright trail on the opening frame: %v", seed, count)
	}
}

// The flow recovers from anything: a blown-up state starts afresh.
func TestLorenzSurvivesABlowUp(t *testing.T) {
	var mo Motion
	mo.Step(SceneLorenz, true)
	mo.Send(SceneLorenz, true)
	sim := mo.bio.lorenz.sim
	sim.p = lorenzVec{math.NaN(), 1, 1}
	sim.twin.q = lorenzVec{math.Inf(1), 0, 0}
	mo.Step(SceneLorenz, true)
	if !sim.p.ok() || sim.twin.on {
		t.Fatalf("still blown up: %+v twin %v", sim.p, sim.twin.on)
	}
	mo.Frame(SceneLorenz, 120, 40, CenteredAnchor(120, 40), nil)
	check := mo.Readout(SceneLorenz, nil)
	if strings.Contains(check, "NaN") {
		t.Fatalf("readout %q", check)
	}
}

// The scene draws without trouble on any canvas, from tiny to huge, mid-event too.
func TestLorenzDrawsAtAnySize(t *testing.T) {
	var mo Motion
	mo.Send(SceneLorenz, true)
	for i := 0; i < 150; i++ {
		mo.Step(SceneLorenz, true)
	}
	for _, sz := range [][2]int{{1, 1}, {20, 6}, {40, 10}, {72, 30}, {100, 30}, {184, 44}, {300, 90}} {
		for _, an := range []spaceAnchor{CenteredAnchor(sz[0], sz[1]), proseAnchor(sz[0], 1, sz[1]-2),
			NewAnchor(float64(sz[0])*1.5, 30, 12, 20, 44, 0, float64(sz[1])*4)} {
			c := newDotCanvas(sz[0]*2, sz[1]*4)
			mo.bio.lorenz.draw(c, an, mo.state(SceneLorenz), mo.Tick)
		}
	}
}

// lorenzHeadDots is where the head is drawn (dots).
func lorenzHeadDots(mo *Motion, cols, rows int, an spaceAnchor) (float64, float64) {
	g := lorenzFrame(newDotCanvas(cols*2, rows*4), an, mo.state(SceneLorenz))
	x, y, _ := g.project(mo.bio.lorenz.sim.head().p)
	return x, y
}

// Calm and smooth: how far the head moves in a tick, and how many lit cells change.
func TestLorenzMovesCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range lorenzShotSizes() {
		for _, tc := range []struct {
			name                string
			vel                 float64
			enter               bool
			meanMove, maxMove   float64
			meanFlip, worstFlip float64
		}{
			{"rest", 0, false, 3, 4.5, 0.05, 0.1},
			{"typing", MaxVel, false, 7, 12, 0.2, 0.35},
			{"time-lapse", 0, true, 45, 120, 0.12, 0.2}, // Enter's fast-forward: the head races, the picture holds
		} {
			var mo Motion
			for i := 0; i < 30; i++ {
				mo.Vel = tc.vel
				mo.Step(SceneLorenz, true)
			}
			if tc.enter {
				mo.Send(SceneLorenz, true)
				for i := 0; i < 20; i++ {
					mo.Vel = 0
					mo.Step(SceneLorenz, true)
				}
			}
			prev, _ := mo.Frame(SceneLorenz, sz.cols, sz.rows, sz.an, nil)
			const ticks = 60
			var sumMove, maxMove, sumFlip, worstFlip float64
			for k := 0; k < ticks; k++ {
				x0, y0 := lorenzHeadDots(&mo, sz.cols, sz.rows, sz.an)
				mo.Vel = tc.vel
				mo.Step(SceneLorenz, true)
				x1, y1 := lorenzHeadDots(&mo, sz.cols, sz.rows, sz.an)
				d := math.Hypot(x1-x0, y1-y0)
				sumMove += d
				maxMove = math.Max(maxMove, d)
				cells, _ := mo.Frame(SceneLorenz, sz.cols, sz.rows, sz.an, nil)
				var lit, flips float64
				for j := range cells {
					if cells[j].Bits != 0 || prev[j].Bits != 0 {
						lit++
						if cells[j].Ink != prev[j].Ink || cells[j].Mat != prev[j].Mat {
							flips++
						}
					}
				}
				sumFlip += flips / lit
				worstFlip = math.Max(worstFlip, flips/lit)
				prev = cells
			}
			t.Logf("%s %s: head %.2f dots/tick (max %.2f), lit cells changing %.1f%% (worst %.1f%%)",
				sz.name, tc.name, sumMove/ticks, maxMove, 100*sumFlip/ticks, 100*worstFlip)
			if sumMove/ticks > tc.meanMove || maxMove > tc.maxMove || sumFlip/ticks > tc.meanFlip || worstFlip > tc.worstFlip {
				t.Errorf("%s %s: too restless", sz.name, tc.name)
			}
		}
	}
}

// Performance: the first frame (which runs off the transient and fills the history), a tick
// (mid time-lapse, the busiest), and a frame at 184×44. Best of several runs.
func TestLorenzIsQuick(t *testing.T) {
	best := func(n int, f func()) time.Duration {
		b := time.Duration(math.MaxInt64)
		for i := 0; i < n; i++ {
			t0 := time.Now()
			f()
			b = min(b, time.Since(t0))
		}
		return b
	}
	first := best(5, func() {
		var mo Motion
		mo.Frame(SceneLorenz, 184, 44, proseAnchor(184, 2, 40), nil)
	})
	var mo Motion
	mo.Send(SceneLorenz, true)
	for i := 0; i < 20; i++ {
		mo.Step(SceneLorenz, true)
	}
	adv := best(5, func() {
		s := mo.bio.lorenz.sim.clone()
		for i := 0; i < 100; i++ {
			s.tick(lorenzThrottle(MaxVel))
		}
	}) / 100
	var draw time.Duration
	for _, a := range []spaceAnchor{proseAnchor(184, 2, 40), CenteredAnchor(184, 44)} {
		draw = max(draw, best(10, func() { mo.Frame(SceneLorenz, 184, 44, a, nil) }))
	}
	t.Logf("first frame %v, advance %v, draw at 184×44 %v", first, adv, draw)
	if first > 60*time.Millisecond || adv > 2*time.Millisecond || draw > 8*time.Millisecond {
		t.Fatalf("too slow: first frame %v, advance %v, draw %v", first, adv, draw)
	}
}

// lorenzReplaySizes cycle frame by frame through the long replay (cmd/pixelweb draws with
// CenteredAnchor, so the replay does too).
var lorenzReplaySizes = [][2]int{{184, 44}, {72, 30}, {120, 40}}

// lorenzReplayScript is the long replay's input at tick s: keys to type, and Enter. Typing
// comes in bursts; Enter every ~15 s early on and again much later, so the chaos has hundreds
// of Lorenz time units to amplify any difference in the arithmetic.
func lorenzReplayScript(s int) (keys int, edit, enter bool) {
	if s%230 < 50 && s%2 == 0 {
		keys = 1 + s%3
	}
	return keys, s%9 == 0, s%1100 == 300 || s == 7777
}

// TestLorenzLongReplay writes a long replay of the scene for comparing the WebAssembly build
// with native byte for byte over thousands of ticks (the shared replay is only 70 ticks, and a
// chaotic flow hides a one-ulp difference for a while):
//
//	DXH_LORENZ_REPLAY=/tmp/lorenz-native.bin go test ./internal/pixel -run TestLorenzLongReplay
//
// then play the same script through pixel.wasm (see lorenzReplayScript) and cmp the two.
func TestLorenzLongReplay(t *testing.T) {
	path := os.Getenv("DXH_LORENZ_REPLAY")
	if path == "" {
		t.Skip("set DXH_LORENZ_REPLAY=<file> to write the replay")
	}
	var out []byte
	var mo Motion
	frames := 0
	for s := 0; s < 9000; s++ {
		keys, edit, enter := lorenzReplayScript(s)
		for k := 0; k < keys; k++ {
			mo.Key(edit && k == 0)
		}
		if enter {
			mo.Send(SceneLorenz, true)
		}
		mo.Step(SceneLorenz, true)
		if s%5 != 0 {
			continue
		}
		sz := lorenzReplaySizes[frames%len(lorenzReplaySizes)]
		frames++
		cells, _ := mo.Frame(SceneLorenz, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
		for _, c := range cells {
			out = append(out, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
		}
		caption, figure := mo.Status(SceneLorenz, nil)
		out = append(out, caption+"\t"+figure+"\n"...)
	}
	t.Logf("%d frames over %.0f Lorenz time units, %d loops", frames, mo.bio.lorenz.sim.t, mo.bio.lorenz.sim.loops)
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

// The butterfly stays inside the open area at every turn of the view, outermost loops included
// (the anchor's half-width r is 95% of the open column, so a dot or two past it is still clear
// of the prose), and never runs off the canvas.
func TestLorenzFitsTheOpenArea(t *testing.T) {
	sim := newLorenzSim(0)
	for _, g := range []struct {
		name       string
		cols, rows int
		an         spaceAnchor
	}{
		{"column 184", 184, 44, proseAnchor(184, 2, 40)},
		{"column 160", 160, 40, proseAnchor(160, 2, 36)},
		{"r 56", 184, 44, NewAnchor(300, 90, 56, 8, 164, 8, 164)},
		{"gallery", 120, 40, CenteredAnchor(120, 40)},
		{"narrow", 100, 30, proseAnchor(100, 2, 27)},
	} {
		c := newDotCanvas(g.cols*2, g.rows*4)
		column := g.an.cx > float64(c.w)*0.55
		var side, edge, vert float64 = -1e9, -1e9, -1e9
		for deg := 0; deg < 360; deg += 3 {
			geo := lorenzFrame(c, g.an, ambientState{drift: (float64(deg)/360 - lorenzTurn0) / lorenzIdleTurn})
			for i := sim.n - lorenzHist; i < sim.n; i++ {
				x, y, _ := geo.project(sim.at(i).p)
				if column {
					side = math.Max(side, math.Max(x-(g.an.cx+g.an.r), (g.an.cx-g.an.r)-x))
				}
				edge = math.Max(edge, math.Max(x-float64(c.w-1), -x))
				vert = math.Max(vert, math.Max(geo.top-y, y-geo.bottom))
			}
		}
		t.Logf("%s: past the column's sides %.1f dots, the canvas %.1f, top/bottom %.1f", g.name, side, edge, vert)
		if side > 3 || edge > 0 || vert > 0 {
			t.Errorf("%s: the attractor overflows (sides %.1f, canvas %.1f, top/bottom %.1f dots)", g.name, side, edge, vert)
		}
	}
}

// Seen from the opening turn's neighbourhood (φ = 0, the classic face): C+ is right of C−, up
// is +z, and the −y side is nearer (x, z, −y right-handed).
func TestLorenzViewIsRightHanded(t *testing.T) {
	g := lorenzGeom{cx: 100, cy: 100, s: 2, sx: 2, cp: 1, sp: 0, ce: 1, se: 0}
	cp := lorenzFixed()
	xr, _, _ := g.project(cp)
	xl, _, _ := g.project(lorenzVec{-cp.x, -cp.y, cp.z})
	_, yHi, _ := g.project(lorenzVec{0, 0, 40})
	_, yLo, _ := g.project(lorenzVec{0, 0, 10})
	_, _, dNear := g.project(lorenzVec{0, -10, 25})
	_, _, dFar := g.project(lorenzVec{0, 10, 25})
	if xr <= xl || yHi >= yLo || dNear <= dFar {
		t.Fatalf("view handedness: C+ at %.0f vs C− %.0f, z=40 at y %.0f vs z=10 %.0f, depth −y %.1f vs +y %.1f", xr, xl, yHi, yLo, dNear, dFar)
	}
}
