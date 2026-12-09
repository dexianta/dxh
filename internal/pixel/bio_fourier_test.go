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

// fourierPlotCurve draws a shape's partial sum with n terms onto a canvas, scaled to fit.
func fourierPlotCurve(c *dotCanvas, sh *fourierShape, n float64, mat pixelMat) {
	re, im := make([]float64, fourierM), make([]float64, fourierM)
	sh.fourierCurve(n, -1, re, im)
	s := 0.45 * float64(min(c.w, c.h))
	c.use(mat)
	px, py := 0, 0
	for i := 0; i <= fourierM; i++ {
		j := i % fourierM
		x, y := roundInt(float64(c.w)/2+(re[j]+sh.dcRe)*s*1.1), roundInt(float64(c.h)/2+(im[j]+sh.dcIm)*s)
		if i > 0 {
			c.line(px, py, x, y, inkNear)
		}
		px, py = x, y
	}
}

// TestFourierDesigns draws every design at a handful of term counts, for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/math-fourier go test ./internal/pixel -run TestFourierDesigns
func TestFourierDesigns(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	shapes := fourierShapes()
	var rows []*image.RGBA
	for i := range shapes {
		sh := &shapes[i]
		var row []*image.RGBA
		for _, n := range []float64{4, 10, 24, 48, 120, 512} {
			c := newDotCanvas(140, 140)
			fourierPlotCurve(c, sh, n, matFlash)
			row = append(row, canvasPNG(c))
		}
		rows = append(rows, stack(row, 6, true))
		t.Logf("%s: %d terms; energy in 4: %.3f, 10: %.3f, 40: %.3f; error at 40: %.4f, 120: %.4f",
			sh.name, len(sh.terms), sh.cum[4], sh.cum[10], sh.cum[40], sh.fourierError(40), sh.fourierError(120))
	}
	writePNG(t, dir+"/fourier_designs.png", stack(rows, 0, false))
}

type fourierShotSize struct {
	name       string
	cols, rows int
	an         spaceAnchor
	crop       [2]int // columns shown
}

func fourierShotSizes() []fourierShotSize {
	return []fourierShotSize{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 40), [2]int{112, 184}},
		{"narrow", 100, 30, proseAnchor(100, 2, 27), [2]int{0, 100}},
	}
}

func fourierShot(sz fourierShotSize, mo *Motion) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	mo.bio.fourier.draw(c, sz.an, mo.state(SceneFourier), mo.Tick)
	return dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// fourierRunTo steps a fresh scene at rest until drawing d is at phase p (loops).
func fourierRunTo(mo *Motion, d int, p float64) {
	for i := 0; i < 20000; i++ {
		s := &mo.bio.fourier
		if s.started && s.d == d && s.phase >= p {
			return
		}
		mo.Step(SceneFourier, true)
	}
}

// TestFourierStrip renders the fourier scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/math-fourier go test ./internal/pixel -run TestFourierStrip
//
// the opening still and a 3× crop; each drawing being traced at rest; few against many terms;
// a transition; and Enter frame by frame — at gallery size, in the TUI's right-hand column and
// on a narrow terminal.
func TestFourierStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	nd := len(fourierShapes())
	for _, sz := range fourierShotSizes() {
		per := 4
		if sz.name == "column" {
			per = 6
		}
		var mo Motion
		still := fourierShot(sz, &mo)
		writePNG(t, dir+"/fourier_still_"+sz.name+".png", still)
		tx, ty := fourierTipDots(&mo, sz)
		col, row := int(tx)/2-sz.crop[0], int(ty)/4
		zoom := dnaCropCells(still, col-18, col+18, row-11, row+11)
		writePNG(t, dir+"/fourier_zoom_"+sz.name+".png", dnaUpscale(zoom, 3))

		// Each drawing at rest: a third drawn, finished, lingering.
		var draws []*image.RGBA
		mo = Motion{}
		for d := 0; d < nd; d++ {
			for _, p := range []float64{0.3, 0.75, 1.3} {
				fourierRunTo(&mo, (d+1)%nd, p)
				draws = append(draws, fourierShot(sz, &mo))
			}
		}
		writePNG(t, dir+"/fourier_draws_"+sz.name+".png", dnaGrid(draws, 3))

		// Terms: the same moment of each drawing with 3, 8, 20, 40, 120, 512 terms.
		var terms []*image.RGBA
		mo = Motion{}
		for d := 0; d < nd; d++ {
			fourierRunTo(&mo, (d+1)%nd, 1.05)
			for _, n := range []float64{3, 8, 20, 40, 120, 512} {
				m := mo
				m.bio.fourier.n = n
				m.bio.fourier.re = nil
				terms = append(terms, fourierShot(sz, &m))
			}
		}
		writePNG(t, dir+"/fourier_terms_"+sz.name+".png", dnaGrid(terms, 6))

		// A transition: the chain folds away, the drawing fades, the next chain unfurls.
		var trans []*image.RGBA
		mo = Motion{}
		fourierRunTo(&mo, 1, 1.5)
		for i := 0; len(trans) < 12; i++ {
			if i%8 == 0 {
				trans = append(trans, fourierShot(sz, &mo))
			}
			mo.Step(SceneFourier, true)
		}
		writePNG(t, dir+"/fourier_transition_"+sz.name+".png", dnaGrid(trans, per))

		// Typing: a frame every 12 ticks, typing from the third.
		var typing []*image.RGBA
		mo = Motion{}
		fourierRunTo(&mo, 2, 0.2)
		for i := 0; i < 12; i++ {
			for k := 0; k < 12; k++ {
				if i >= 2 && k%2 == 0 {
					mo.Key(false)
					mo.Key(false)
				}
				mo.Step(SceneFourier, true)
			}
			typing = append(typing, fourierShot(sz, &mo))
			t.Logf("%s typing %d: %q", sz.name, i, mo.Readout(SceneFourier, nil))
		}
		writePNG(t, dir+"/fourier_typing_"+sz.name+".png", dnaGrid(typing, per))

		// Enter, every 3 ticks: on the clef (a stroke) and on the seahorse (an outline).
		var ev []*image.RGBA
		for _, d := range []int{1, 3} {
			mo = Motion{}
			fourierRunTo(&mo, d, 1.1)
			mo.Send(SceneFourier, true)
			for age := 0; age <= fourierEnterLen+3; age++ {
				if age%3 == 0 {
					ev = append(ev, fourierShot(sz, &mo))
				}
				mo.Step(SceneFourier, true)
			}
		}
		writePNG(t, dir+"/fourier_enter_"+sz.name+".png", dnaGrid(ev, 13))
	}
}

// fourierTipDots is where the pen is drawn (dots).
func fourierTipDots(mo *Motion, sz fourierShotSize) (float64, float64) {
	s := &mo.bio.fourier
	s.ensure()
	v := newFourierView(newDotCanvas(sz.cols*2, sz.rows*4), sz.an, s, &fourierShapes()[s.d])
	v.chain()
	if len(v.j) == 0 {
		return v.ox, v.oy
	}
	t := v.j[len(v.j)-1]
	return t.x, t.y
}

// fourierChainAt is the end of the chain (shape units, about c_0) at a moment of the loop,
// with every term in use at full weight up to n.
func fourierChainAt(sh *fourierShape, n float64, phase float64) (float64, float64) {
	x, y := 0.0, 0.0
	for r, t := range sh.terms {
		w := fourierWeight(n, r)
		if w <= 0 {
			break
		}
		sn, cs := math.Sincos(2 * math.Pi * wrapModF(float64(t.k)*phase, 1))
		x += w * (t.re*cs - t.im*sn)
		y += w * (t.re*sn + t.im*cs)
	}
	return x, y
}

// fourierSamples is a design's samples, centred and scaled as the scene's shape (about c_0).
func fourierSamples(d fourierDesign, sh *fourierShape) (xs, ys []float64) {
	rx, ry := fourierResample(fourierDense(d))
	minX, maxX, minY, maxY := rx[0], rx[0], ry[0], ry[0]
	for i := range rx {
		minX, maxX = math.Min(minX, rx[i]), math.Max(maxX, rx[i])
		minY, maxY = math.Min(minY, ry[i]), math.Max(maxY, ry[i])
	}
	cx, cy := (minX+maxX)/2, (minY+maxY)/2
	sc := 2 / math.Max(maxX-minX, maxY-minY)
	for i := range rx {
		rx[i] = (rx[i]-cx)*sc - sh.dcRe
		ry[i] = (ry[i]-cy)*sc - sh.dcIm
	}
	return rx, ry
}

// The mathematics: the chain's end is the series; with every term it passes through every
// sample; the terms are sorted by length; by Parseval the error at the samples is the energy
// left out, which falls as terms are added, and keeping the largest beats keeping the lowest
// frequencies.
func TestFourierFacts(t *testing.T) {
	shapes := fourierShapes()
	designs := fourierDesigns()
	re, im := make([]float64, fourierM), make([]float64, fourierM)
	for i := range shapes {
		sh := &shapes[i]
		xs, ys := fourierSamples(designs[i], sh)
		if len(sh.terms) != fourierM-1 {
			t.Fatalf("%s: %d terms, want %d", sh.name, len(sh.terms), fourierM-1)
		}
		for r := 1; r < len(sh.terms); r++ {
			if sh.terms[r].amp > sh.terms[r-1].amp+1e-12 {
				t.Fatalf("%s: term %d is longer than term %d", sh.name, r, r-1)
			}
		}
		// Every term: the samples exactly.
		sh.fourierCurve(fourierM, -1, re, im)
		for j := range re {
			if d := math.Hypot(re[j]-xs[j], im[j]-ys[j]); d > 1e-9 {
				t.Fatalf("%s: all terms miss sample %d by %g", sh.name, j, d)
			}
		}
		// The chain's end is the partial sum, at the samples and between them.
		for _, n := range []float64{3, 40, 512} {
			sh.fourierCurve(n, -1, re, im)
			for _, j := range []int{0, 77, 300, 811} {
				x, y := fourierChainAt(sh, n, float64(j)/fourierM)
				if d := math.Hypot(x-re[j], y-im[j]); d > 1e-9 {
					t.Fatalf("%s: the chain's end is %g from the curve at sample %d", sh.name, d, j)
				}
			}
		}
		// Parseval: mean squared error at the samples = energy left out; falls with n.
		prev := math.Inf(1)
		for _, n := range []int{1, 2, 4, 8, 16, 32, 64, 128, 256, 512} {
			sh.fourierCurve(float64(n), -1, re, im)
			mse := 0.0
			for j := range re {
				mse += (re[j]-xs[j])*(re[j]-xs[j]) + (im[j]-ys[j])*(im[j]-ys[j])
			}
			mse /= fourierM
			left := (1 - sh.cum[n]) * sh.energy
			if math.Abs(mse-left) > 1e-9*sh.energy+1e-12 {
				t.Fatalf("%s n=%d: squared error %g but energy left out %g", sh.name, n, mse, left)
			}
			if e := sh.fourierError(float64(n)); e > prev || math.Abs(e*e*sh.energy-left) > 1e-9 {
				t.Fatalf("%s n=%d: error %g (before %g)", sh.name, n, e, prev)
			} else {
				prev = e
			}
			// The n lowest frequencies do no better than the n largest terms.
			byFreq := append([]fourierTerm(nil), sh.terms...)
			sort.SliceStable(byFreq, func(a, b int) bool { return absInt(byFreq[a].k) < absInt(byFreq[b].k) })
			low := 0.0
			for _, tm := range byFreq[n:] {
				low += tm.amp * tm.amp
			}
			if low < left-1e-12 {
				t.Fatalf("%s n=%d: the lowest frequencies beat the largest terms", sh.name, n)
			}
		}
		t.Logf("%s: error %.1f%% at 8 terms, %.1f%% at 40, %.2f%% at 128, %.3f%% at 512",
			sh.name, 100*sh.fourierError(8), 100*sh.fourierError(40), 100*sh.fourierError(128), 100*sh.fourierError(512))
		if sh.fourierError(512) > 0.002 {
			t.Fatalf("%s: 512 terms still %.2f%% off", sh.name, 100*sh.fourierError(512))
		}
	}
}

// Gibbs: the partial sums of a square wave overshoot the jump by ~8.95% of it, however many
// terms (the transform and partial sums are the scene's own).
func TestFourierGibbsOvershoot(t *testing.T) {
	xs, ys := make([]float64, fourierM), make([]float64, fourierM)
	for i := range xs {
		xs[i] = 1
		if i >= fourierM/2 {
			xs[i] = -1
		}
	}
	xs[0], xs[fourierM/2] = 0, 0 // the jumps' midpoints
	_, _, terms := fourierCoefficients(xs, ys)
	for _, kmax := range []int{15, 31, 63} {
		peak := math.Inf(-1)
		for i := 0; i < 4000; i++ {
			ph := 0.15 * float64(i) / 4000 // just after the jump at 0
			v := 0.0
			for _, tm := range terms {
				if absInt(tm.k) <= kmax {
					sn, cs := math.Sincos(2 * math.Pi * float64(tm.k) * ph)
					v += tm.re*cs - tm.im*sn
				}
			}
			peak = math.Max(peak, v)
		}
		over := (peak - 1) / 2 // as a share of the jump (from −1 to 1)
		t.Logf("|k| ≤ %d: overshoot %.2f%% of the jump", kmax, 100*over)
		if over < 0.085 || over > 0.095 {
			t.Fatalf("|k| ≤ %d: overshoot %.2f%%, want ≈ 8.95%%", kmax, 100*over)
		}
	}
}

// The truncated series misses most near the drawing's corners: at a moderate number of terms
// the worst error on the maple leaf is beside one of its sharp points.
func TestFourierRingsAtCorners(t *testing.T) {
	shapes := fourierShapes()
	designs := fourierDesigns()
	for i, d := range designs {
		if d.name != "maple leaf" {
			continue
		}
		sh := &shapes[i]
		xs, ys := fourierSamples(d, sh)
		re, im := make([]float64, fourierM), make([]float64, fourierM)
		sh.fourierCurve(40, -1, re, im)
		worst, at := 0.0, 0
		for j := range re {
			if e := math.Hypot(re[j]-xs[j], im[j]-ys[j]); e > worst {
				worst, at = e, j
			}
		}
		// Measure in samples: the worst error sits within 8 samples of a local turn of the path.
		turn := func(j int) float64 {
			a := wrapMod(j-3, fourierM)
			b := wrapMod(j+3, fourierM)
			ux, uy := xs[j]-xs[a], ys[j]-ys[a]
			vx, vy := xs[b]-xs[j], ys[b]-ys[j]
			return math.Abs(math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy))
		}
		sharp := 0.0
		for o := -8; o <= 8; o++ {
			sharp = math.Max(sharp, turn(wrapMod(at+o, fourierM)))
		}
		t.Logf("maple leaf, 40 terms: worst error %.3f at sample %d, sharpest turn nearby %.0f°", worst, at, sharp*180/math.Pi)
		if sharp < math.Pi/3 {
			t.Fatalf("the worst error (sample %d) is not beside a corner", at)
		}
	}
}

func TestFourierMaterialsAndToast(t *testing.T) {
	mats := []pixelMat{matFourierCircA, matFourierCircB, matFourierCircC, matFourierCircD, matFourierArm, matFourierTip,
		matFourierHot, matFourierInk, matFourierOld, matFourierFaint, matFourierSkel, matFourierSpeck}
	if len(mats) > 12 || int(matFourierSpeck-matFourierCircA) != len(mats)-1 {
		t.Fatalf("fourier uses %d materials, want at most 12 in one block", len(mats))
	}
	for _, m := range mats {
		if _, ok := MatHex(m); !ok {
			t.Fatalf("material %d has no colour", m)
		}
	}
	if !strings.Contains(fourierToast, "Enter") || !strings.HasPrefix(fourierToast, "✦ fourier · ") {
		t.Fatalf("toast %q", fourierToast)
	}
}

// draw is a pure function of the state: two draws match, and drawing moves nothing on.
func TestFourierDrawIsPure(t *testing.T) {
	var mo Motion
	for i := 0; i < 400; i++ {
		if i%40 < 8 {
			mo.Key(false)
		}
		if i == 390 {
			mo.Send(SceneFourier, true)
		}
		mo.Step(SceneFourier, true)
	}
	s := mo.bio.fourier
	for _, an := range []spaceAnchor{proseAnchor(184, 2, 40), CenteredAnchor(184, 44)} {
		a, _ := mo.Frame(SceneFourier, 184, 44, an, nil)
		b, _ := mo.Frame(SceneFourier, 184, 44, an, nil)
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("two draws differ at cell %d", i)
			}
		}
	}
	g := mo.bio.fourier
	if g.d != s.d || g.phase != s.phase || g.n != s.n || g.enter != s.enter || g.ticks != s.ticks {
		t.Fatal("drawing moved the scene on")
	}
}

// The same script gives the same scene, and a scene that isn't shown doesn't move.
func TestFourierDeterministicAndOnlyWhenShown(t *testing.T) {
	run := func() *Motion {
		var mo Motion
		for i := 0; i < 3000; i++ {
			if i%300 < 60 && i%2 == 0 {
				mo.Key(i%7 == 0)
			}
			if i%410 == 120 {
				mo.Send(SceneFourier, true)
			}
			mo.Step(SceneFourier, true)
		}
		return &mo
	}
	a, b := run(), run()
	sa, sb := a.bio.fourier, b.bio.fourier
	if sa.d != sb.d || sa.phase != sb.phase || sa.n != sb.n || sa.prevFade != sb.prevFade || sa.speed != sb.speed {
		t.Fatal("two runs of the same script differ")
	}
	before := a.bio.fourier.phase
	for i := 0; i < 10; i++ {
		a.Step(SceneFourier, false)
	}
	if a.bio.fourier.phase != before {
		t.Fatal("the scene moved while it wasn't shown")
	}
}

// At rest the scene goes through its drawings in turn, each drawn in ~36 s and lingering,
// starting from one circle and settling on a moderate number of terms; typing adds terms up
// to 512.
func TestFourierCycle(t *testing.T) {
	var mo Motion
	shapes := fourierShapes()
	mo.Step(SceneFourier, true)
	start := mo.bio.fourier.d
	seen := map[int]int{}
	last := start
	for i := 0; i < 20000 && len(seen) < len(shapes)+1; i++ {
		mo.Step(SceneFourier, true)
		s := &mo.bio.fourier
		if s.d != last {
			if s.d != (last+1)%len(shapes) || s.n != fourierStartTerms {
				t.Fatalf("drawing %d followed %d with %.1f terms", s.d, last, s.n)
			}
			seen[s.d] = mo.Tick
			last = s.d
		}
		if s.phase >= 1 && s.n < shapes[s.d].idle-0.5 {
			t.Fatalf("%s drawn with only %.1f terms at rest", shapes[s.d].name, s.n)
		}
	}
	if len(seen) < len(shapes) {
		t.Fatalf("only %d drawings shown", len(seen))
	}
	per := float64(seen[(start+2)%len(shapes)]-seen[(start+1)%len(shapes)]) * 0.12
	t.Logf("a drawing every %.0f s at rest", per)
	if per < 45 || per > 90 {
		t.Fatalf("a drawing every %.0f s at rest", per)
	}
	// Typing flat out from the start of a drawing: how soon it is sharp.
	d := mo.bio.fourier.d
	for mo.bio.fourier.d == d {
		mo.Step(SceneFourier, true)
	}
	d = mo.bio.fourier.d
	reached := map[int]float64{}
	for i := 0; mo.bio.fourier.d == d; i++ {
		mo.Key(false)
		mo.Key(false)
		mo.Step(SceneFourier, true)
		for _, n := range []int{40, 128, 512} {
			if _, ok := reached[n]; !ok && mo.bio.fourier.n >= float64(n)-0.5 {
				reached[n] = float64(i) * 0.12
			}
		}
	}
	t.Logf("typing flat out, %s reaches 40 terms in %.0f s, 128 in %.0f s, 512 in %.0f s",
		shapes[d].name, reached[40], reached[128], reached[512])
	if _, ok := reached[512]; !ok {
		t.Fatalf("typing flat out, %s never reached 512 terms", shapes[d].name)
	}
}

func TestFourierReadout(t *testing.T) {
	check := func(r string) {
		t.Helper()
		if n := utf8.RuneCountInString(r); n == 0 || n > 28 || strings.Contains(r, "NaN") || strings.Contains(r, "Inf") {
			t.Fatalf("readout %q", r)
		}
	}
	var mo Motion
	for i := range fourierShapes() {
		for _, n := range []float64{0, 0.4, 1, 1.6, 37, 99.6, 512} {
			s := &mo.bio.fourier
			s.ensure()
			s.d, s.n = i, n
			check(mo.Readout(SceneFourier, nil))
		}
	}
	mo.bio.fourier.n = 1
	if r := mo.Readout(SceneFourier, nil); !strings.HasSuffix(r, " · 1 term") {
		t.Fatalf("readout %q", r)
	}
	mo.Send(SceneFourier, true)
	r := mo.Readout(SceneFourier, nil)
	check(r)
	if !strings.Contains(r, "circles") || !strings.Contains(r, "%") {
		t.Fatalf("Enter's readout %q", r)
	}
	t.Logf("Enter: %q", r)
}

func TestFourierDrawsAtAnySize(t *testing.T) {
	var mo Motion
	mo.Send(SceneFourier, true)
	for i := 0; i < 50; i++ {
		mo.Step(SceneFourier, true)
	}
	for _, sz := range [][2]int{{1, 1}, {20, 6}, {40, 10}, {72, 30}, {100, 30}, {184, 44}, {300, 90}} {
		for _, an := range []spaceAnchor{CenteredAnchor(sz[0], sz[1]), proseAnchor(sz[0], 1, sz[1]-2),
			NewAnchor(float64(sz[0])*1.5, 30, 12, 20, 44, 0, float64(sz[1])*4)} {
			c := newDotCanvas(sz[0]*2, sz[1]*4)
			mo.bio.fourier.draw(c, an, mo.state(SceneFourier), mo.Tick)
		}
	}
}

// Enter is additive and stays in the picture: nothing lit without it goes dark with it, the
// drawing and its moment are the same, and it is over in a few seconds.
func TestFourierEnterIsAdditive(t *testing.T) {
	var mo Motion
	fourierRunTo(&mo, 2, 1.2)
	plain := mo
	plain.bio.fourier.re = nil
	mo.Send(SceneFourier, true)
	plain.Vel = mo.Vel
	for age := 0; age < 60; age++ {
		mo.Step(SceneFourier, true)
		plain.Step(SceneFourier, true)
		if mo.bio.fourier.d != plain.bio.fourier.d || mo.bio.fourier.phase != plain.bio.fourier.phase {
			t.Fatal("Enter moved the drawing on")
		}
		for _, sz := range fourierShotSizes() {
			a := newDotCanvas(sz.cols*2, sz.rows*4)
			b := newDotCanvas(sz.cols*2, sz.rows*4)
			mo.bio.fourier.draw(a, sz.an, mo.state(SceneFourier), mo.Tick)
			plain.bio.fourier.draw(b, sz.an, plain.state(SceneFourier), plain.Tick)
			lost, extra := 0, 0
			for i := range a.ink {
				if b.ink[i] != inkNone && a.ink[i] == inkNone {
					lost++
				}
				if a.ink[i] != b.ink[i] || a.mat[i] != b.mat[i] {
					extra++
				}
			}
			if lost > 0 {
				t.Fatalf("%s, %d ticks after Enter: %d dots went dark", sz.name, age, lost)
			}
			if age >= fourierEnterLen && extra > 0 {
				t.Fatalf("%s: Enter still shows %d ticks on", sz.name, age)
			}
		}
	}
}

// fourierTrailDots is the current drawing's partial sum with the terms in use (dots).
func fourierTrailDots(mo *Motion, sz fourierShotSize) (xs, ys []float64) {
	s := &mo.bio.fourier
	sh := &fourierShapes()[s.d]
	g := fourierFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an, sh)
	re, im := make([]float64, fourierM), make([]float64, fourierM)
	sh.fourierCurve(s.n, -1, re, im)
	for j := range re {
		x, y := g.at(re[j]+sh.dcRe, im[j]+sh.dcIm)
		xs, ys = append(xs, x), append(ys, y)
	}
	return xs, ys
}

// Calm and smooth: how far the pen moves in a tick, how far the drawing reshapes as terms are
// added (terms fade in, so it flows rather than jumps), and how many lit cells change colour.
func TestFourierMovesCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range fourierShotSizes() {
		for _, tc := range []struct {
			name                string
			vel                 float64
			setup               func(mo *Motion)
			meanMove, maxMove   float64
			maxMorph            float64
			meanFlip, worstFlip float64
		}{
			{"rest", 0, func(mo *Motion) { fourierRunTo(mo, 1, 1.15) }, 3, 4, 0.01, 0.12, 0.16},
			{"gaining terms", 0, func(mo *Motion) { fourierRunTo(mo, 1, 0.15) }, 3, 4.5, 1, 0.18, 0.25},
			{"typing", MaxVel, func(mo *Motion) { fourierRunTo(mo, 2, 0.3) }, 6, 9, 1.3, 0.15, 0.25},
			{"enter", 0, func(mo *Motion) { fourierRunTo(mo, 3, 1.1); mo.Send(SceneFourier, true); mo.Vel = 0 }, 2.5, 4, 0.01, 0.1, 0.3},
			{"transition", 0, func(mo *Motion) { fourierRunTo(mo, 1, 1+fourierLinger-0.01) }, 3, 4, 0.7, 0.12, 0.3},
		} {
			var mo Motion
			tc.setup(&mo)
			prev, _ := mo.Frame(SceneFourier, sz.cols, sz.rows, sz.an, nil)
			const ticks = 60
			var sumMove, maxMove, maxMorph, sumFlip, worstFlip float64
			moves := 0
			for k := 0; k < ticks; k++ {
				x0, y0 := fourierTipDots(&mo, sz)
				tx0, ty0 := fourierTrailDots(&mo, sz)
				d0 := mo.bio.fourier.d
				mo.Vel = tc.vel
				mo.Step(SceneFourier, true)
				x1, y1 := fourierTipDots(&mo, sz)
				if s := &mo.bio.fourier; s.d == d0 && s.retract == 0 && s.phase > 0 {
					d := math.Hypot(x1-x0, y1-y0)
					sumMove += d
					maxMove = math.Max(maxMove, d)
					moves++
					tx1, ty1 := fourierTrailDots(&mo, sz)
					morph := 0.0
					for j := range tx0 {
						morph += math.Hypot(tx1[j]-tx0[j], ty1[j]-ty0[j])
					}
					maxMorph = math.Max(maxMorph, morph/float64(len(tx0)))
				}
				cells, _ := mo.Frame(SceneFourier, sz.cols, sz.rows, sz.an, nil)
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
			mean := sumMove / math.Max(1, float64(moves))
			t.Logf("%s %s: pen %.2f dots/tick (max %.2f), reshaping ≤ %.2f dots/tick, lit cells changing %.1f%% (worst %.1f%%)",
				sz.name, tc.name, mean, maxMove, maxMorph, 100*sumFlip/ticks, 100*worstFlip)
			if mean > tc.meanMove || maxMove > tc.maxMove || maxMorph > tc.maxMorph || sumFlip/ticks > tc.meanFlip || worstFlip > tc.worstFlip {
				t.Errorf("%s %s: too restless", sz.name, tc.name)
			}
		}
	}
}

// Performance: the first frame (which analyses the drawings), a tick, and a frame at 184×44
// with every term in use. Best of several runs.
func TestFourierIsQuick(t *testing.T) {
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
		designs := fourierDesigns()
		for _, d := range designs {
			fourierAnalyse(d)
		}
		var mo Motion
		mo.Frame(SceneFourier, 184, 44, proseAnchor(184, 2, 40), nil)
	})
	var mo Motion
	fourierRunTo(&mo, 2, 1.1)
	mo.bio.fourier.n = fourierMaxTerms
	mo.Send(SceneFourier, true)
	adv := best(5, func() {
		m := mo
		for i := 0; i < 100; i++ {
			m.bio.fourier.step(MaxVel)
		}
	}) / 100
	var draw time.Duration
	for _, a := range []spaceAnchor{proseAnchor(184, 2, 40), CenteredAnchor(184, 44)} {
		draw = max(draw, best(10, func() { mo.Frame(SceneFourier, 184, 44, a, nil) }))
	}
	t.Logf("first frame %v, advance %v, draw at 184×44 %v", first, adv, draw)
	if first > 30*time.Millisecond || adv > time.Millisecond || draw > 3*time.Millisecond {
		t.Fatalf("too slow: first frame %v, advance %v, draw %v", first, adv, draw)
	}
}

// Each drawing, complete, stays inside the open area: the right-hand column beside the prose,
// and the whole canvas in the gallery.
func TestFourierFitsTheOpenArea(t *testing.T) {
	shapes := fourierShapes()
	re, im := make([]float64, fourierM), make([]float64, fourierM)
	for _, sz := range fourierShotSizes() {
		c := newDotCanvas(sz.cols*2, sz.rows*4)
		for i := range shapes {
			sh := &shapes[i]
			g := fourierFrame(c, sz.an, sh)
			sh.fourierCurve(fourierMaxTerms, -1, re, im)
			left, right := 0.0, float64(c.w)
			top, bottom := sz.an.chatTop, sz.an.chatBottom
			if sz.name == "column" {
				left, right, top, bottom = sz.an.cx-sz.an.r, sz.an.cx+sz.an.r, sz.an.top, sz.an.bottom
			}
			minX, maxX, minY, maxY := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
			for j := range re {
				x, y := g.at(re[j]+sh.dcRe, im[j]+sh.dcIm)
				minX, maxX = math.Min(minX, x), math.Max(maxX, x)
				minY, maxY = math.Min(minY, y), math.Max(maxY, y)
			}
			if minX < left || maxX > right || minY < top || maxY > bottom {
				t.Fatalf("%s %s: drawn over x %.0f–%.0f, y %.0f–%.0f; open %.0f–%.0f, %.0f–%.0f",
					sz.name, sh.name, minX, maxX, minY, maxY, left, right, top, bottom)
			}
			// And it is big: it fills most of the area one way or the other.
			if fill := math.Max((maxX-minX)/(right-left), (maxY-minY)/(bottom-top)); fill < 0.75 {
				t.Fatalf("%s %s: fills only %.0f%% of the area", sz.name, sh.name, 100*fill)
			}
		}
	}
}
