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

type zetaShotSize struct {
	name       string
	cols, rows int
	an         spaceAnchor
	crop       [2]int // columns shown
}

func zetaShotSizes() []zetaShotSize {
	return []zetaShotSize{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 40), [2]int{112, 184}},
		{"narrow", 100, 30, proseAnchor(100, 2, 27), [2]int{0, 100}},
	}
}

// zetaMotionAt is a Motion whose head is at t (on a fresh pass), at rest.
func zetaMotionAt(t float64) Motion {
	c := zetaData()
	s := c.pts[c.atT(t)].s
	open := c.pts[c.atT(zetaOpenT)].s
	return Motion{Drift: (s - open) / (zetaRestRate / warpIdleDrift)}
}

// zetaMotionAtS is a Motion at pace clock u within the cycle (beyond the pass: the dissolve).
func zetaMotionAtS(u float64) Motion {
	c := zetaData()
	open := c.pts[c.atT(zetaOpenT)].s
	return Motion{Drift: (u - open) / (zetaRestRate / warpIdleDrift)}
}

func zetaShot(sz zetaShotSize, mo *Motion) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	mo.bio.zeta.draw(c, sz.an, mo.state(SceneZeta), mo.Tick)
	return dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestZetaStrip renders the zeta scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/math-zeta go test ./internal/pixel -run TestZetaStrip
//
// the opening frame, a pass from t = 0 to the dissolve and the restart, the head through a
// zero tick by tick, Enter frame by frame, and 3× crops of the origin late in the pass, at
// gallery size, in the TUI's right-hand column and on a narrow terminal.
func TestZetaStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cv := zetaData()
	for _, sz := range zetaShotSizes() {
		per := 4
		if sz.name == "column" {
			per = 6
		}
		var mo Motion
		writePNG(t, dir+"/zeta_still_"+sz.name+".png", zetaShot(sz, &mo))

		// A pass: t = 0.5 … 98.8, the dissolve, the restart.
		var pass []*image.RGBA
		for _, tt := range []float64{0.5, 8, 14.2, 22, 31, 45, 62, 80, 98.84} {
			mo = zetaMotionAt(tt)
			pass = append(pass, zetaShot(sz, &mo))
			t.Logf("%s t=%.2f readout %q", sz.name, tt, mo.Readout(SceneZeta, nil))
		}
		end := cv.pts[cv.zeroAt[len(cv.zeroAt)-1]].s
		for _, du := range []float64{2, 4.5, 6.5, 7.6} {
			mo = zetaMotionAtS(end + du)
			pass = append(pass, zetaShot(sz, &mo))
			t.Logf("%s end+%.1f readout %q", sz.name, du, mo.Readout(SceneZeta, nil))
		}
		writePNG(t, dir+"/zeta_pass_"+sz.name+".png", dnaGrid(pass, per))

		// Through the 4th zero, a frame every 3 ticks at rest.
		var through []*image.RGBA
		mo = zetaMotionAt(cv.zeros[3] - 0.5)
		for i := 0; i < 8; i++ {
			through = append(through, zetaShot(sz, &mo))
			for k := 0; k < 3; k++ {
				mo.Step(SceneZeta, true)
			}
		}
		writePNG(t, dir+"/zeta_zero_"+sz.name+".png", dnaGrid(through, per))

		// Enter at t ≈ 27, every 2 ticks.
		var ev []*image.RGBA
		mo = zetaMotionAt(27)
		mo.Send(SceneZeta, true)
		for age := 0; age <= pixelEventTicks; age++ {
			if age%2 == 0 {
				ev = append(ev, zetaShot(sz, &mo))
				t.Logf("%s enter age %d readout %q", sz.name, age, mo.Readout(SceneZeta, nil))
			}
			mo.Step(SceneZeta, true)
		}
		writePNG(t, dir+"/zeta_enter_"+sz.name+".png", dnaGrid(ev, per))

		// Enter just before a zero: the boosted head crosses it mid-event; the target holds.
		var cross []*image.RGBA
		mo = zetaMotionAtS(cv.pts[cv.zeroAt[4]].s - 1.5)
		mo.Send(SceneZeta, true)
		for age := 0; age <= pixelEventTicks; age++ {
			if age%2 == 0 {
				cross = append(cross, zetaShot(sz, &mo))
				t.Logf("%s crossing enter age %d readout %q", sz.name, age, mo.Readout(SceneZeta, nil))
			}
			mo.Step(SceneZeta, true)
		}
		writePNG(t, dir+"/zeta_entercross_"+sz.name+".png", dnaGrid(cross, per))

		// Singles, full size, mid and late in the pass.
		for _, tt := range []float64{40.2, 92} {
			mo = zetaMotionAt(tt)
			writePNG(t, dir+"/zeta_t"+strconv.Itoa(int(tt))+"_"+sz.name+".png", zetaShot(sz, &mo))
		}

		// Enter in the dissolve, where there is no zero ahead.
		var dis []*image.RGBA
		mo = zetaMotionAtS(end + 2)
		mo.Send(SceneZeta, true)
		for age := 0; age <= pixelEventTicks; age += 2 {
			dis = append(dis, zetaShot(sz, &mo))
			mo.Step(SceneZeta, true)
			mo.Step(SceneZeta, true)
		}
		writePNG(t, dir+"/zeta_enterfade_"+sz.name+".png", dnaGrid(dis, per))

		// 3× crops round the origin: early and late in the pass, the ripple after zero #8
		// at a third and two thirds of the way, and Enter's pulse.
		crop := func(name string, mo *Motion) {
			c := newDotCanvas(sz.cols*2, sz.rows*4)
			g := zetaFrame(c, sz.an, cv)
			ox, oy := g.at(0, 0)
			col, row := ox/2-sz.crop[0], oy/4
			img := zetaShot(sz, mo)
			writePNG(t, dir+"/zeta_"+name+"_"+sz.name+".png", dnaUpscale(dnaCropCells(img, col-12, col+16, row-7, row+7), 3))
		}
		for i, tt := range []float64{cv.zeros[1] + 0.05, 87} {
			mo = zetaMotionAt(tt)
			crop("origin"+string(rune('0'+i)), &mo)
		}
		for i, p := range []float64{0.35, 0.6} {
			mo = zetaMotionAtS(cv.pts[cv.zeroAt[7]].s + p*zetaFlashS)
			crop("ripple"+string(rune('0'+i)), &mo)
		}
		mo = zetaMotionAt(cv.zeros[8] - 2)
		mo.Send(SceneZeta, true)
		for age := 0; age < 14; age++ {
			mo.Step(SceneZeta, true)
		}
		crop("pulse", &mo)
	}
}

// zetaPublished are the first thirty nontrivial zeros' heights (Odlyzko's tables).
var zetaPublished = []float64{
	14.134725141734693, 21.022039638771555, 25.010857580145688, 30.424876125859513,
	32.935061587739189, 37.586178158825671, 40.918719012147495, 43.327073280914999,
	48.005150881167159, 49.773832477672302, 52.970321477714460, 56.446247697063394,
	59.347044002602353, 60.831778524609809, 65.112544048081606, 67.079810529494173,
	69.546401711173979, 72.067157674481907, 75.704690699083933, 77.144840068874805,
	79.337375020249367, 82.910380854086030, 84.735492980517050, 87.425274613125229,
	88.809111207634465, 92.491899270558484, 94.651344040519886, 95.870634228245309,
	98.831194218193692,
}

// ζ itself: closed forms, the realness of Z, the zeros, and their count.
func TestZetaFacts(t *testing.T) {
	near := func(name string, got, want, tol float64) {
		t.Helper()
		if math.Abs(got-want) > tol {
			t.Fatalf("%s = %.15g, want %.15g (±%g)", name, got, want, tol)
		}
	}
	re, im := zetaEM(2, 0)
	near("ζ(2)", re, math.Pi*math.Pi/6, 1e-13)
	near("Im ζ(2)", im, 0, 0)
	re, _ = zetaEM(0, 0)
	near("ζ(0)", re, -0.5, 1e-13)
	re, _ = zetaEM(-1, 0)
	near("ζ(−1)", re, -1.0/12, 1e-12)
	re, _ = zetaEM(4, 0)
	near("ζ(4)", re, math.Pow(math.Pi, 4)/90, 1e-13)
	re, im = zetaEM(0.5, 0)
	near("ζ(½)", re, -1.4603545088095868, 1e-12)
	// ζ(s̄) = conj ζ(s), and the functional equation's realness: e^{iθ}ζ(½+it) is real.
	r1, i1 := zetaEM(0.5, 37.2)
	r2, i2 := zetaEM(0.5, -37.2)
	near("ζ(½−it) − conj", r1-r2+i1+i2, 0, 1e-10)
	for tt := 0.0; tt <= zetaTEnd; tt += 0.0917 {
		re, im := zetaEM(0.5, tt)
		sn, cs := math.Sincos(zetaTheta(tt))
		if d := sn*re + cs*im; math.Abs(d) > 1e-9 {
			t.Fatalf("Im e^{iθ}ζ(½+it) = %g at t = %.3f", d, tt)
		}
	}
	// θ(t) against its asymptotic series where that is good.
	for _, tt := range []float64{20, 50, 100} {
		as := tt/2*math.Log(tt/(2*math.Pi)) - tt/2 - math.Pi/8 + 1/(48*tt) + 7/(5760*tt*tt*tt)
		near("θ vs series", zetaTheta(tt), as, 1e-7)
	}
	cv := zetaData()
	if len(cv.zeros) != len(zetaPublished) {
		t.Fatalf("%d zeros below %.0f, want %d", len(cv.zeros), zetaTEnd, len(zetaPublished))
	}
	for i, g := range cv.zeros {
		near("zero #"+strconv.Itoa(i+1), g, zetaPublished[i], 1e-9)
		p := cv.pts[cv.zeroAt[i]]
		if p.re != 0 || p.im != 0 || p.z != 0 || p.t != g {
			t.Fatalf("zero #%d isn't a vertex at the origin: %+v", i+1, p)
		}
	}
	// Riemann–von Mangoldt: N(T) = θ(T)/π + 1 + S(T), with |S(T)| < 1 this low.
	for _, T := range []float64{20, 40, 60, 80, 100} {
		n := cv.zerosBefore(T)
		if est := zetaTheta(T)/math.Pi + 1; math.Abs(float64(n)-est) > 1 {
			t.Fatalf("N(%.0f) = %d but θ/π + 1 = %.2f", T, n, est)
		}
	}
}

// The Riemann–Siegel formula (main sum and its first correction, C₀) agrees with the curve.
func TestZetaRiemannSiegel(t *testing.T) {
	worst, late := 0.0, 0.0
	for tt := 15.0; tt <= 100; tt += 0.013 {
		tau := math.Sqrt(tt / (2 * math.Pi))
		n := math.Floor(tau)
		p := tau - n
		if math.Abs(math.Cos(2*math.Pi*p)) < 0.05 {
			continue // C₀'s removable singularity: no use to a plain evaluation
		}
		th := zetaTheta(tt)
		z := 0.0
		for k := 1.0; k <= n; k++ {
			z += 2 / math.Sqrt(k) * math.Cos(th-tt*math.Log(k))
		}
		sign := 1.0
		if int(n)%2 == 0 {
			sign = -1
		}
		z += sign / math.Sqrt(tau) * math.Cos(2*math.Pi*(p*p-p-1.0/16)) / math.Cos(2*math.Pi*p)
		d := math.Abs(z - zetaZ(tt))
		worst = math.Max(worst, d)
		if tt > 60 {
			late = math.Max(late, d)
		}
	}
	t.Logf("Riemann–Siegel (to C₀) vs Euler–Maclaurin: worst %.3g, past t = 60 %.3g", worst, late)
	if worst > 0.015 || late > 0.006 {
		t.Fatalf("Riemann–Siegel disagrees: %.3g (%.3g past 60)", worst, late)
	}
}

// Gram points: θ(g_n) = nπ, g₀ ≈ 17.8456; Gram's law holds for all of them here; and every
// crossing of the real axis the curve makes away from the origin is one of them, on the positive
// side.
func TestZetaGramPoints(t *testing.T) {
	gram := func(n int) float64 {
		a, b := 10.0, 120.0
		for i := 0; i < 80; i++ {
			m := (a + b) / 2
			if zetaTheta(m) < float64(n)*math.Pi {
				a = m
			} else {
				b = m
			}
		}
		return (a + b) / 2
	}
	if g := gram(0); math.Abs(g-17.8455995) > 1e-6 {
		t.Fatalf("g₀ = %.7f, want 17.8455995", g)
	}
	if g := gram(1); math.Abs(g-23.1702827) > 1e-6 {
		t.Fatalf("g₁ = %.7f, want 23.1702827", g)
	}
	cv := zetaData()
	var gs []float64
	for n := 0; ; n++ {
		g := gram(n)
		if g > cv.zeros[len(cv.zeros)-1] {
			break
		}
		gs = append(gs, g)
		if z := zetaZ(g); (n%2 == 0) != (z > 0) {
			t.Fatalf("Gram's law fails at g_%d = %.4f: Z = %.4f", n, g, z)
		}
	}
	for _, cr := range cv.grams {
		if cr.t > cv.zeros[len(cv.zeros)-1] || cr.t < 17 {
			continue
		}
		best := math.Inf(1)
		for _, g := range gs {
			best = math.Min(best, math.Abs(g-cr.t))
		}
		if best > 2e-3 || cr.re <= 0 {
			t.Fatalf("a real-axis crossing at t = %.4f (ζ = %.3f) is %.2g from any Gram point", cr.t, cr.re, best)
		}
	}
	t.Logf("%d Gram points g₀…g_%d up to the 29th zero, all obeying Gram's law", len(gs), len(gs)-1)
}

func TestZetaMaterialsAndToast(t *testing.T) {
	mats := []pixelMat{matZetaGrid, matZetaAxis, matZetaGhostFar, matZetaGhost, matZetaViolet, matZetaRose,
		matZetaAmber, matZetaHead, matZetaZero, matZetaFlash, matZetaAhead, matZetaScope}
	if len(mats) > 12 || int(matZetaScope-matZetaGrid) != len(mats)-1 {
		t.Fatalf("zeta uses %d materials, want at most 12 in one block", len(mats))
	}
	for _, m := range mats {
		if _, ok := MatHex(m); !ok {
			t.Fatalf("material %d has no colour", m)
		}
	}
	if !strings.Contains(zetaToast, "Enter") || !strings.HasPrefix(zetaToast, "✦ zeta · ") {
		t.Fatalf("toast %q", zetaToast)
	}
}

// A fresh scene opens with eight loops of the rosette drawn: the head bright, the origin's
// target, the oscilloscope.
func TestZetaOpensOnARosette(t *testing.T) {
	var mo Motion
	cells, _ := mo.Frame(SceneZeta, 180, 56, CenteredAnchor(180, 56), nil)
	count := map[pixelMat]int{}
	lit := 0
	for _, c := range cells {
		if c.Bits != 0 {
			count[c.Mat]++
			lit++
		}
	}
	for _, m := range []pixelMat{matZetaGrid, matZetaAxis, matZetaGhost, matZetaAmber, matZetaHead, matZetaZero, matZetaScope} {
		if count[m] == 0 {
			t.Fatalf("material %d missing from the opening frame: %v", m, count)
		}
	}
	if lit < 200 {
		t.Fatalf("only %d lit cells on the opening frame", lit)
	}
	n := zetaAt(mo.state(SceneZeta))
	if n.zeros != 8 || n.head.t < 44 || n.head.t > 47 {
		t.Fatalf("opens at t = %.2f with %d zeros behind", n.head.t, n.zeros)
	}
}

// draw is a pure function of the state, and the same state always draws the same frame.
func TestZetaDrawIsPure(t *testing.T) {
	mo := zetaMotionAt(33)
	mo.Send(SceneZeta, true)
	for i := 0; i < 5; i++ {
		mo.Step(SceneZeta, true)
	}
	a, _ := mo.Frame(SceneZeta, 184, 44, proseAnchor(184, 2, 40), nil)
	b, _ := mo.Frame(SceneZeta, 184, 44, proseAnchor(184, 2, 40), nil)
	var fresh Motion
	fresh.Pos, fresh.Drift, fresh.Vel, fresh.Event, fresh.EventPos = mo.Pos, mo.Drift, mo.Vel, mo.Event, mo.EventPos
	c, _ := fresh.Frame(SceneZeta, 184, 44, proseAnchor(184, 2, 40), nil)
	for i := range a {
		if a[i] != b[i] || a[i] != c[i] {
			t.Fatalf("frames differ at cell %d", i)
		}
	}
}

// One pass: the head runs from ζ(½) through all 29 zeros, dissolves, and starts again.
func TestZetaLoops(t *testing.T) {
	cv := zetaData()
	end := cv.pts[cv.zeroAt[len(cv.zeroAt)-1]].s
	prevT, prevZeros, restarts := -1.0, 0, 0
	for u := 0.0; u < 2*(end+zetaFadeS); u += 0.05 {
		mo := zetaMotionAtS(u)
		n := zetaAt(mo.state(SceneZeta))
		if n.head.t < prevT {
			restarts++
			if n.head.t > 0.1 || prevZeros != 29 {
				t.Fatalf("restarted at t = %.3f after %d zeros", n.head.t, prevZeros)
			}
		} else if n.zeros < prevZeros {
			t.Fatalf("zeros went back %d → %d", prevZeros, n.zeros)
		}
		prevT, prevZeros = n.head.t, n.zeros
	}
	if restarts != 1 { // at u = end + zetaFadeS
		t.Fatalf("%d restarts over two cycles", restarts)
	}
	// At rest a pass takes a few minutes, a zero every ten seconds or so.
	ticks := (end + zetaFadeS) / zetaRestRate
	t.Logf("a pass at rest: %.0f ticks (%.1f min), %.1f s a zero", ticks, ticks*0.12/60, ticks*0.12/29)
	if ticks*0.12 < 180 || ticks*0.12 > 480 {
		t.Fatalf("a pass takes %.0f s at rest", ticks*0.12)
	}
}

func TestZetaReadout(t *testing.T) {
	check := func(r string) {
		t.Helper()
		if n := utf8.RuneCountInString(r); n == 0 || n > 28 || strings.Contains(r, "NaN") || strings.Contains(r, "Inf") {
			t.Fatalf("readout %q (%d runes)", r, n)
		}
	}
	var mo Motion
	seen := map[string]bool{}
	for i := 0; i < 4000; i++ {
		if i%700 == 300 {
			mo.Send(SceneZeta, true)
		}
		if i%300 < 20 {
			mo.Key(false)
		}
		mo.Step(SceneZeta, true)
		r := mo.Readout(SceneZeta, nil)
		check(r)
		seen[strings.SplitN(r, " ", 2)[0]] = true
	}
	for _, k := range []string{"ζ(½+it)", "zero", "next", "29"} {
		if !seen[k] {
			t.Fatalf("readout never showed %q: %v", k, seen)
		}
	}
	mo = zetaMotionAt(27)
	mo.Send(SceneZeta, true)
	if r := mo.Readout(SceneZeta, nil); r != "next zero · t = 30.425" {
		t.Fatalf("Enter's readout %q", r)
	}
	big := Motion{Pos: 2e6, Drift: 5e5, Vel: 1}
	check(big.Readout(SceneZeta, nil))
}

// The scene draws without trouble on any canvas, mid-event and mid-dissolve too.
func TestZetaDrawsAtAnySize(t *testing.T) {
	cv := zetaData()
	for _, mo := range []Motion{zetaMotionAt(0), zetaMotionAt(55), zetaMotionAtS(cv.pts[cv.zeroAt[28]].s + 3)} {
		mo.Send(SceneZeta, true)
		mo.Step(SceneZeta, true)
		for _, sz := range [][2]int{{1, 1}, {20, 6}, {40, 10}, {72, 30}, {100, 30}, {184, 44}, {300, 90}} {
			for _, an := range []spaceAnchor{CenteredAnchor(sz[0], sz[1]), proseAnchor(sz[0], 1, sz[1]-2),
				NewAnchor(float64(sz[0])*1.5, 30, 12, 20, 44, 0, float64(sz[1])*4)} {
				mo.Frame(SceneZeta, sz[0], sz[1], an, nil)
			}
		}
	}
}

// The whole curve, and the oscilloscope, stay inside the open area.
func TestZetaFitsTheOpenArea(t *testing.T) {
	cv := zetaData()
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
		geo := zetaFrame(c, g.an, cv)
		for _, p := range cv.pts {
			x, y := geo.at(p.re, p.im)
			if float64(x) < geo.rx0 || float64(x) > geo.rx1 || float64(y) < geo.ry0 || float64(y) > geo.ry1 || x < 0 || x >= c.w {
				t.Fatalf("%s: ζ(½+%.2fi) at (%d, %d) outside the open area [%.0f, %.0f]×[%.0f, %.0f]",
					g.name, p.t, x, y, geo.rx0, geo.rx1, geo.ry0, geo.ry1)
			}
		}
		if geo.strip && (geo.sBot > geo.ry1 || geo.sTop < geo.y1) {
			t.Fatalf("%s: the oscilloscope [%.0f, %.0f] overflows", g.name, geo.sTop, geo.sBot)
		}
		t.Logf("%s: %.1f dots per unit, plot %.0f×%.0f, strip %v", g.name, geo.sy, geo.x1-geo.x0, geo.y1-geo.y0, geo.strip)
	}
}

// Enter stays in the picture: it only adds to the frame (the preview, the pulse, the mark) and
// is gone once the event ends.
func TestZetaEnterIsAdditive(t *testing.T) {
	for _, sz := range zetaShotSizes() {
		for _, tt := range []float64{3, 27, 61, 97} {
			base := zetaMotionAt(tt)
			for age := 0; age < pixelEventTicks; age += 3 {
				plain := base
				plain.Event = 0
				ev := base
				ev.Event, ev.EventPos = pixelEventTicks-age, base.Pos
				a, _ := plain.Frame(SceneZeta, sz.cols, sz.rows, sz.an, nil)
				b, _ := ev.Frame(SceneZeta, sz.cols, sz.rows, sz.an, nil)
				lost, lit := 0, 0
				for i := range a {
					if a[i].Bits != 0 {
						lit++
						if b[i].Bits == 0 {
							lost++
						}
					}
				}
				if lost > 0 {
					t.Fatalf("%s t=%.0f age %d: Enter blanked %d of %d lit cells", sz.name, tt, age, lost, lit)
				}
			}
		}
	}
}

// zetaHeadDots is where the head is drawn (dots).
func zetaHeadDots(mo *Motion, sz zetaShotSize) (float64, float64) {
	n := zetaAt(mo.state(SceneZeta))
	g := zetaFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an, n.c)
	x, y := g.at(n.head.re, n.head.im)
	return float64(x), float64(y)
}

// Calm and smooth: how far the head moves in a tick, and how many lit cells change.
func TestZetaMovesCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range zetaShotSizes() {
		for _, tc := range []struct {
			name                string
			vel                 float64
			meanMove, maxMove   float64
			meanFlip, worstFlip float64
		}{
			{"rest", 0, 2.5, 4, 0.06, 0.12}, // early in a pass the picture is sparse (5.2%); the worst is a zero's flash
			{"typing", MaxVel, 9, 14, 0.15, 0.3},
		} {
			for _, start := range []float64{20, 50, 85} {
				mo := zetaMotionAt(start)
				prev, _ := mo.Frame(SceneZeta, sz.cols, sz.rows, sz.an, nil)
				const ticks = 60
				var sumMove, maxMove, sumFlip, worstFlip float64
				for k := 0; k < ticks; k++ {
					x0, y0 := zetaHeadDots(&mo, sz)
					mo.Vel = tc.vel
					mo.Step(SceneZeta, true)
					x1, y1 := zetaHeadDots(&mo, sz)
					d := math.Hypot(x1-x0, y1-y0)
					sumMove += d
					maxMove = math.Max(maxMove, d)
					cells, _ := mo.Frame(SceneZeta, sz.cols, sz.rows, sz.an, nil)
					var lit, flips float64
					for j := range cells {
						if cells[j].Bits != 0 || prev[j].Bits != 0 {
							lit++
							if cells[j] != prev[j] {
								flips++
							}
						}
					}
					sumFlip += flips / lit
					worstFlip = math.Max(worstFlip, flips/lit)
					prev = cells
				}
				t.Logf("%s %s from t=%.0f: head %.2f dots/tick (max %.2f), lit cells changing %.1f%% (worst %.1f%%)",
					sz.name, tc.name, start, sumMove/ticks, maxMove, 100*sumFlip/ticks, 100*worstFlip)
				if sumMove/ticks > tc.meanMove || maxMove > tc.maxMove || sumFlip/ticks > tc.meanFlip || worstFlip > tc.worstFlip {
					t.Errorf("%s %s from t=%.0f: too restless", sz.name, tc.name, start)
				}
			}
		}
	}
}

// Performance: building the table, the first frame, and a frame at 184×44 late in a pass.
func TestZetaIsQuick(t *testing.T) {
	best := func(n int, f func()) time.Duration {
		b := time.Duration(math.MaxInt64)
		for i := 0; i < n; i++ {
			t0 := time.Now()
			f()
			b = min(b, time.Since(t0))
		}
		return b
	}
	build := best(3, func() { buildZetaCurve() })
	mo := zetaMotionAt(95)
	mo.Send(SceneZeta, true)
	var draw time.Duration
	for _, a := range []spaceAnchor{proseAnchor(184, 2, 40), CenteredAnchor(184, 44)} {
		draw = max(draw, best(10, func() { mo.Frame(SceneZeta, 184, 44, a, nil) }))
	}
	t.Logf("table %v, draw at 184×44 %v", build, draw)
	if os.Getenv("DXH_PERF") == "" { // timings only log by default: -race and loaded machines are slower
		return
	}
	if build > 30*time.Millisecond || draw > 4*time.Millisecond {
		t.Fatalf("too slow: table %v, draw %v", build, draw)
	}
}

// Enter's zero is the one ahead when Enter came: it holds while the send's boost hurries the
// head on, and once the head reaches it Enter's light is gone, never jumping to the next.
// Typing through the event, or an Enter just before the last zero that the hurried head
// carries through the dissolve into the next pass, doesn't change that.
func TestZetaEnterHoldsItsZero(t *testing.T) {
	cv := zetaData()
	for z := 0; z < len(cv.zeros); z++ {
		for _, tc := range []struct {
			before float64
			typing bool
		}{{0.3, false}, {1.5, false}, {3, false}, {0.05, true}, {2, true}} {
			mo := zetaMotionAtS(cv.pts[cv.zeroAt[z]].s - tc.before)
			z, _ := zetaAt(mo.state(SceneZeta)).nextZero() // close pairs: an earlier one may come first
			mo.Send(SceneZeta, true)
			for mo.Event > 0 {
				if tc.typing {
					mo.Key(false)
				}
				st := mo.state(SceneZeta)
				n := zetaAt(st)
				if k, ok := n.target(st); ok && (k != z || n.zeros > z) {
					t.Fatalf("Enter %+v before zero #%d: aiming at zero #%d at age %d, %d zeros passed", tc, z+1, k+1, st.eventAge(), n.zeros)
				} else if !ok && n.zeros <= z {
					t.Fatalf("Enter %+v before zero #%d: no target before it's reached (age %d)", tc, z+1, st.eventAge())
				}
				if r := mo.Readout(SceneZeta, nil); strings.HasPrefix(r, "next") && !strings.Contains(r, strconv.FormatFloat(cv.zeros[z], 'f', 3, 64)) {
					t.Fatalf("readout %q aiming past zero #%d", r, z+1)
				}
				mo.Step(SceneZeta, true)
			}
		}
	}
}

// An Enter whose zero lies in the last pass never lights the next one, however far the clock
// has run on since.
func TestZetaEnterStaysInItsPass(t *testing.T) {
	cv := zetaData()
	end := cv.pts[cv.zeroAt[len(cv.zeroAt)-1]].s
	mo := zetaMotionAtS(end - 1)
	mo.Send(SceneZeta, true)
	mo.Event = pixelEventTicks - 4
	mo.Pos += (zetaFadeS + 4) / zetaTypeRate // a burst of typing carries the head into the next pass
	st := mo.state(SceneZeta)
	n := zetaAt(st)
	if n.fade > 0 || n.head.t > cv.zeros[0] {
		t.Fatalf("set-up: t = %.2f, fade %.2f", n.head.t, n.fade)
	}
	if k, ok := n.target(st); ok {
		t.Fatalf("aiming at zero #%d from the last pass", k+1)
	}
}

// Enter always shows: the light running ahead to the next zero, or, in the dissolve with no
// zero ahead, the origin's pulse.
func TestZetaEnterShows(t *testing.T) {
	cv := zetaData()
	end := cv.pts[cv.zeroAt[len(cv.zeroAt)-1]].s
	for _, mo := range []Motion{zetaMotionAt(27), zetaMotionAt(61), zetaMotionAtS(end + 2)} {
		mo.Send(SceneZeta, true)
		seen := 0
		for mo.Event > 0 {
			cells, _ := mo.Frame(SceneZeta, 120, 40, CenteredAnchor(120, 40), nil)
			for _, c := range cells {
				if c.Bits != 0 && c.Mat == matZetaAhead {
					seen++
				}
			}
			mo.Step(SceneZeta, true)
		}
		if seen < 40 {
			t.Fatalf("Enter at u = %.1f lit only %d cells", mo.Drift, seen)
		}
	}
}
