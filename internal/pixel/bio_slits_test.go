package pixel

import (
	"image"
	"image/draw"
	"math"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// slitsShot draws s onto a fresh w×h canvas.
func slitsShot(s *slitsBio, w, h int, an spaceAnchor, st ambientState) *image.RGBA {
	c := newDotCanvas(w, h)
	s.draw(c, an, st, 0)
	return canvasPNG(c)
}

// slitsZoom enlarges the part of img inside r by k (nearest neighbour).
func slitsZoom(img *image.RGBA, r image.Rectangle, k int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, r.Dx()*k, r.Dy()*k))
	for y := 0; y < r.Dy()*k; y++ {
		for x := 0; x < r.Dx()*k; x++ {
			out.Set(x, y, img.At(r.Min.X+x/k, r.Min.Y+y/k))
		}
	}
	return out
}

// slitsRunFor steps s n ticks at throttle vel.
func slitsRunFor(s *slitsBio, st *ambientState, n int, vel float64) {
	for i := 0; i < n; i++ {
		st.vel = vel
		st.drift += warpIdleDrift
		if st.event > 0 {
			st.event--
		}
		s.advance(*st, 0)
	}
}

// TestSlitsStrip renders the scene's life as PNG strips for looking at:
//
//	DXH_BIO_STRIP=/tmp/sci-slits go test ./internal/pixel -run TestSlitsStrip
func TestSlitsStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write the strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const gap = 6
	type view struct {
		name string
		w, h int
		an   spaceAnchor
	}
	views := []view{
		{"gallery", 240, 160, CenteredAnchor(120, 40)},
		{"column", 368, 176, proseAnchor(184, 2, 41)},
		{"narrow", 368, 176, NewAnchor(300, 92, 56, 8, 168, 8, 168)},
		{"fallback", 200, 120, proseAnchor(100, 2, 26)},
	}
	for _, vw := range views {
		// The build-up: fresh (pre-warmed), then idle for a while, then typing.
		var s slitsBio
		st := ambientState{pos: 300, drift: 30}
		var shots []*image.RGBA
		shots = append(shots, slitsShot(&s, vw.w, vw.h, vw.an, st))
		slitsRunFor(&s, &st, 600, 0)
		shots = append(shots, slitsShot(&s, vw.w, vw.h, vw.an, st))
		slitsRunFor(&s, &st, 60, 2.6)
		shots = append(shots, slitsShot(&s, vw.w, vw.h, vw.an, st))
		// Enter: the polarisers go in.
		s.send(st, 0)
		st.event = pixelEventTicks
		slitsRunFor(&s, &st, 10, 0)
		shots = append(shots, slitsShot(&s, vw.w, vw.h, vw.an, st))
		slitsRunFor(&s, &st, 200, 0)
		shots = append(shots, slitsShot(&s, vw.w, vw.h, vw.an, st))
		// Back to fringes, then the run completes and the next begins.
		slitsRunFor(&s, &st, 80, 0)
		shots = append(shots, slitsShot(&s, vw.w, vw.h, vw.an, st))
		for len(s.main.hits) < slitsFull-5 {
			slitsRunFor(&s, &st, 1, 3)
		}
		slitsRunFor(&s, &st, 8, 0)
		shots = append(shots, slitsShot(&s, vw.w, vw.h, vw.an, st))
		slitsRunFor(&s, &st, slitsHold-2, 0)
		shots = append(shots, slitsShot(&s, vw.w, vw.h, vw.an, st))
		slitsRunFor(&s, &st, 40, 1)
		shots = append(shots, slitsShot(&s, vw.w, vw.h, vw.an, st))
		for len(s.main.hits) < 1500 {
			slitsRunFor(&s, &st, 1, 2)
		}
		shots = append(shots, slitsShot(&s, vw.w, vw.h, vw.an, st))
		// The other runs, built up.
		for k := 0; k < 3; k++ {
			for s.hold == 0 {
				slitsRunFor(&s, &st, 1, 3)
			}
			slitsRunFor(&s, &st, slitsHold+1, 0)
			for len(s.main.hits) < 2400 {
				slitsRunFor(&s, &st, 1, 3)
			}
			shots = append(shots, slitsShot(&s, vw.w, vw.h, vw.an, st))
		}
		row := 4
		var rows []*image.RGBA
		for i := 0; i < len(shots); i += row {
			part := shots[i:min(len(shots), i+row)]
			for len(part) < row {
				part = append(part, image.NewRGBA(shots[0].Bounds()))
			}
			rows = append(rows, stack(part, gap, true))
		}
		writePNG(t, dir+"/slits_"+vw.name+".png", stackRows(rows))
	}
	// A 3× crop of the gallery's slits and waves, three consecutive ticks.
	var s slitsBio
	st := ambientState{pos: 300, drift: 30}
	slitsRunFor(&s, &st, 300, 0)
	var crops []*image.RGBA
	for k := 0; k < 3; k++ {
		img := slitsShot(&s, 240, 160, CenteredAnchor(120, 40), st)
		crops = append(crops, slitsZoom(img, image.Rect(120, 60, 520, 580), 3))
		slitsRunFor(&s, &st, 1, 0)
	}
	writePNG(t, dir+"/slits_crop.png", stack(crops, gap, true))
	// Which-path, consecutive ticks across a wrap of the waves' phase (3×).
	s = slitsBio{}
	st = ambientState{pos: 300, drift: 30}
	slitsRunFor(&s, &st, 10, 0)
	s.send(st, 0)
	slitsRunFor(&s, &st, 20, 0)
	g := slitsLayout(newDotCanvas(240, 160), CenteredAnchor(120, 40))
	phase := func() float64 {
		return wrapModF(float64(st.drift*slitsSpeed)/float64(slitsCfgs[s.main.cfg].lam*g.s), 1)
	}
	for k := 0; k < 200 && phase() < 0.9; k++ {
		slitsRunFor(&s, &st, 1, 0)
	}
	crops = crops[:0]
	for k := 0; k < 6; k++ {
		img := slitsShot(&s, 240, 160, CenteredAnchor(120, 40), st)
		crops = append(crops, slitsZoom(img, image.Rect(120, 60, 520, 580), 2))
		slitsRunFor(&s, &st, 1, 0)
	}
	writePNG(t, dir+"/slits_wp_wrap.png", stack(crops, gap, true))
	// 3× crops of the TUI column: building, which-path, and a later run.
	s = slitsBio{}
	st = ambientState{pos: 300, drift: 30}
	an := proseAnchor(184, 2, 41)
	col := func() *image.RGBA {
		return slitsZoom(slitsShot(&s, 368, 176, an, st), image.Rect(880, 0, 1472, 704), 2)
	}
	crops = []*image.RGBA{col()}
	slitsRunFor(&s, &st, 300, 0)
	crops = append(crops, col())
	s.send(st, 0)
	slitsRunFor(&s, &st, 200, 0)
	crops = append(crops, col())
	writePNG(t, dir+"/slits_column_crop.png", stack(crops, gap, true))
}

// stackRows stacks images of possibly different widths in a column.
func stackRows(imgs []*image.RGBA) *image.RGBA {
	w, h := 0, 0
	for _, im := range imgs {
		w = max(w, im.Bounds().Dx())
		h += im.Bounds().Dy()
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), &image.Uniform{pngBackground}, image.Point{}, draw.Src)
	y := 0
	for _, im := range imgs {
		draw.Draw(out, image.Rect(0, y, im.Bounds().Dx(), y+im.Bounds().Dy()), im, image.Point{}, draw.Src)
		y += im.Bounds().Dy()
	}
	return out
}

// slitsCanvas draws s on the gallery canvas.
func slitsCanvas(s *slitsBio, st ambientState) *dotCanvas {
	c := newDotCanvas(240, 160)
	s.draw(c, CenteredAnchor(120, 40), st, 0)
	return c
}

func slitsSame(a, b *dotCanvas) bool {
	for i := range a.ink {
		if a.ink[i] != b.ink[i] || a.mat[i] != b.mat[i] {
			return false
		}
	}
	return true
}

// Drawing never moves the experiment on: a never-stepped scene shows the same pre-warmed
// frame every time, and so does a running one between ticks; the first tick starts from
// exactly what was shown.
func TestSlitsDrawIsPure(t *testing.T) {
	st := ambientState{pos: 300, drift: 30}
	var s slitsBio
	a, b := slitsCanvas(&s, st), slitsCanvas(&s, st)
	if !slitsSame(a, b) {
		t.Fatal("two draws of a fresh scene differ")
	}
	var fresh slitsBio
	fresh.advance(st, 0)
	s.advance(st, 0)
	if s.now != fresh.now || len(s.main.hits) != len(fresh.main.hits) || s.serial != fresh.serial {
		t.Fatalf("drawing first changed the simulation: now %d/%d, hits %d/%d", s.now, fresh.now, len(s.main.hits), len(fresh.main.hits))
	}
	slitsRunFor(&s, &st, 30, 1.5)
	if !slitsSame(slitsCanvas(&s, st), slitsCanvas(&s, st)) {
		t.Fatal("two draws of a running scene differ")
	}
}

// The photons are remembered in screen-plane units, so a resize redraws them in place
// rather than scrambling them, and drawing at any size leaves them untouched.
func TestSlitsHitsSurviveResize(t *testing.T) {
	st := ambientState{pos: 300, drift: 30}
	var s slitsBio
	slitsRunFor(&s, &st, 40, 0)
	before := append([]slitsHit(nil), s.main.hits...)
	for _, sz := range [][2]int{{240, 160}, {368, 176}, {200, 120}, {100, 60}} {
		c := newDotCanvas(sz[0], sz[1])
		s.draw(c, CenteredAnchor(sz[0]/2, sz[1]/4), st, 0)
	}
	if len(before) != len(s.main.hits) {
		t.Fatalf("drawing changed the hit count %d → %d", len(before), len(s.main.hits))
	}
	for i := range before {
		if before[i] != s.main.hits[i] {
			t.Fatalf("hit %d moved on a resize", i)
		}
	}
}

// slitsMaxima finds the screen's bright fringes (local maxima of the intensity, −1…1).
func slitsMaxima(cfg slitsCfg, wp bool) (xs, vals []float64) {
	const n = 4000
	prev2, prev := 0.0, 0.0
	for i := 0; i <= n; i++ {
		x := -1 + 2*float64(i)/n
		v := slitsIntensity(cfg, x, wp)
		if i >= 2 && prev > prev2 && prev >= v {
			xs = append(xs, x-2.0/n)
			vals = append(vals, prev)
		}
		prev2, prev = prev, v
	}
	return xs, vals
}

// The physics: the photons land by the intensity; fringes are λL/d apart near the axis and
// widen with λ; marking the path (|ψ₁|²+|ψ₂|²) leaves no fringes at all.
func TestSlitsFringesFollowThePhysics(t *testing.T) {
	for _, cfg := range slitsCfgs {
		xs, _ := slitsMaxima(cfg, false)
		// The central fringe and its neighbours.
		c := 0
		for i := range xs {
			if math.Abs(xs[i]) < math.Abs(xs[c]) {
				c = i
			}
		}
		if math.Abs(xs[c]) > 0.01 || c == 0 || c == len(xs)-1 {
			t.Fatalf("%d nm: no central bright fringe (%v)", cfg.nm, xs)
		}
		got := (xs[c+1] - xs[c-1]) / 2
		want := cfg.lam * slitsL / cfg.d
		if math.Abs(got/want-1) > 0.08 {
			t.Fatalf("%d nm, d %.2f: fringe spacing %.4f, want λL/d = %.4f", cfg.nm, cfg.d, got, want)
		}
		// Dark fringes between: near-total cancellation by the axis.
		mid := (xs[c] + xs[c+1]) / 2
		lo := math.Inf(1)
		for x := mid - 0.05; x <= mid+0.05; x += 0.0005 {
			lo = math.Min(lo, slitsIntensity(cfg, x, false))
		}
		if peak := slitsIntensity(cfg, 0, false); lo > 0.03*peak {
			t.Fatalf("%d nm: the first dark fringe keeps %.0f%% of the peak", cfg.nm, 100*lo/peak)
		}
		// Which-path: smooth, no fringes (no more than the two single-slit envelopes' humps).
		if wx, _ := slitsMaxima(cfg, true); len(wx) > 2 {
			t.Fatalf("%d nm which-path: %d maxima (%v), want no fringes", cfg.nm, len(wx), wx)
		}
	}
	// Spacing ∝ λ: red fringes are 633/532 as wide as green.
	g, _ := slitsMaxima(slitsCfgs[0], false)
	r, _ := slitsMaxima(slitsCfgs[1], false)
	width := func(xs []float64) float64 {
		best := 0
		for i := range xs {
			if math.Abs(xs[i]) < math.Abs(xs[best]) {
				best = i
			}
		}
		return xs[best+1] - xs[best]
	}
	if ratio := width(r) / width(g); math.Abs(ratio/(633.0/532)-1) > 0.03 {
		t.Fatalf("red/green fringe ratio %.3f, want %.3f", ratio, 633.0/532)
	}
	// Sampled landings match the intensity: a histogram of many photons against the table.
	for _, wp := range []bool{false, true} {
		tab := newSlitsTable(slitsCfgs[0], wp)
		const bins, n = 40, 80000
		var got [bins]float64
		for i := 0; i < n; i++ {
			x := tab.sample(hash01(i, 77))
			got[min(bins-1, int((x+1)/2*bins))]++
		}
		for b := 0; b < bins; b++ {
			x0 := -1 + 2*float64(b)/bins
			want := tab.share(x0, x0+2.0/bins) * n
			if math.Abs(got[b]-want) > 5*math.Sqrt(want)+3 {
				t.Fatalf("which-path %v bin %d: %d photons, want %.0f", wp, b, int(got[b]), want)
			}
		}
	}
}

// The experiment's life: a trickle at rest, a stream when typing, runs that end and begin
// again on the next apparatus, and Enter's which-path exposure that ends on its own.
func TestSlitsRunsAndWhichPath(t *testing.T) {
	st := ambientState{pos: 300, drift: 30}
	var s slitsBio
	s.ensure(st)
	if n := len(s.main.hits); n < 600 || n > slitsFull/2 {
		t.Fatalf("a fresh scene should open partly built, has %d photons", n)
	}
	n0 := len(s.main.hits)
	slitsRunFor(&s, &st, 100, 0)
	idle := len(s.main.hits) - n0
	if idle < 150 || idle > 400 {
		t.Fatalf("at rest: %d photons in 100 ticks, want a gentle trickle", idle)
	}
	n0 = len(s.main.hits)
	slitsRunFor(&s, &st, 50, MaxVel)
	if fast := len(s.main.hits) - n0; fast < 4*idle/2 {
		t.Fatalf("typing: %d photons in 50 ticks vs %d in 100 at rest", fast, idle)
	}
	// Enter: polarisers in, hits go to the which-path run, then they come out by themselves.
	before := len(s.main.hits)
	s.send(st, 0)
	if !s.whichPath() || !strings.Contains(s.readout(st, 0), "which-path") {
		t.Fatalf("Enter should put the polarisers in (readout %q)", s.readout(st, 0))
	}
	slitsRunFor(&s, &st, 100, 0)
	if len(s.main.hits) != before || len(s.side.hits) < 150 {
		t.Fatalf("while marked: main %d → %d, which-path run %d", before, len(s.main.hits), len(s.side.hits))
	}
	slitsRunFor(&s, &st, slitsWPTicks, 0)
	if s.whichPath() || len(s.main.hits) <= before {
		t.Fatalf("the polarisers should come out and the fringes go on building")
	}
	// Runs cycle through every apparatus.
	seen := map[int]bool{s.main.cfg: true}
	for i := 0; i < 20000 && len(seen) < len(slitsCfgs); i++ {
		slitsRunFor(&s, &st, 1, MaxVel)
		seen[s.main.cfg] = true
	}
	if len(seen) != len(slitsCfgs) {
		t.Fatalf("runs visited %d of %d apparatus", len(seen), len(slitsCfgs))
	}
}

// The readout is short and sensible in every state.
func TestSlitsReadout(t *testing.T) {
	st := ambientState{pos: 300, drift: 30}
	var s slitsBio
	seen := map[string]bool{}
	for i := 0; i < 6000; i++ {
		vel := 0.0
		if i%400 < 200 {
			vel = MaxVel
		}
		if i%1700 == 900 {
			s.send(st, 0)
		}
		slitsRunFor(&s, &st, 1, vel)
		r := s.readout(st, 0)
		if r == "" || utf8.RuneCountInString(r) > 28 || strings.Contains(r, "NaN") {
			t.Fatalf("readout %q", r)
		}
		seen[strings.SplitN(r, " ", 2)[0]] = true
	}
	for _, want := range []string{"which-path", "new", "next"} {
		if !seen[want] {
			t.Fatalf("never read %q (saw %v)", want, seen)
		}
	}
	if !strings.Contains(slitsToast, "Enter") || !strings.HasPrefix(slitsToast, "✦ slits · typing") {
		t.Fatalf("toast %q", slitsToast)
	}
}

// Calm and smooth: the frame moves every tick at rest (slitsAnimated), but only a small
// share of its lit cells change brightness from one tick to the next — at rest, typing,
// across Enter and across the end of a run.
func TestSlitsMoveCalmly(t *testing.T) {
	an := CenteredAnchor(180, 56)
	for _, tc := range []struct {
		name string
		vel  float64
		prep func(mo *Motion)
	}{
		{"rest", 0, nil},
		{"typing", 2, nil},
		{"enter", 0, func(mo *Motion) { mo.Send(SceneSlits, true) }},
		{"which-path", 0, func(mo *Motion) {
			mo.Send(SceneSlits, true)
			for i := 0; i < 40; i++ {
				mo.Step(SceneSlits, true)
			}
		}},
		{"enter in the hold", 2, func(mo *Motion) {
			b := &mo.bio.slits
			for b.hold == 0 {
				mo.Vel = MaxVel
				mo.Step(SceneSlits, true)
			}
			for i := 0; i < 20; i++ {
				mo.Step(SceneSlits, true)
			}
			mo.Send(SceneSlits, true)
		}},
		{"run end", 0, func(mo *Motion) {
			b := &mo.bio.slits
			for b.hold == 0 {
				mo.Vel = MaxVel
				mo.Step(SceneSlits, true)
			}
		}},
	} {
		var mo Motion
		for i := 0; i < 20; i++ {
			mo.Vel = tc.vel
			mo.Step(SceneSlits, true)
		}
		if tc.prep != nil {
			tc.prep(&mo)
		}
		prev, _ := mo.Frame(SceneSlits, 180, 56, an, nil)
		var flips, lit, worst float64
		still := 0
		const ticks = 30
		for k := 0; k < ticks; k++ {
			mo.Vel = tc.vel
			mo.Step(SceneSlits, true)
			cells, _ := mo.Frame(SceneSlits, 180, 56, an, nil)
			changed := false
			var tf, tl float64
			for j := range cells {
				if cells[j] != prev[j] {
					changed = true
				}
				if cells[j].Bits != 0 || prev[j].Bits != 0 {
					tl++
					if cells[j].Ink != prev[j].Ink {
						tf++
					}
				}
			}
			flips, lit = flips+tf, lit+tl
			worst = math.Max(worst, tf/tl)
			if !changed {
				still++
			}
			prev = cells
		}
		share := flips / lit
		t.Logf("%s: %.1f%% of lit cells change brightness a tick (worst tick %.1f%%)", tc.name, share*100, worst*100)
		if worst > 0.2 {
			t.Fatalf("%s: one tick changed %.0f%% of the lit cells", tc.name, worst*100)
		}
		if share > 0.1 {
			t.Fatalf("%s: %.1f%% of lit cells change brightness every tick", tc.name, share*100)
		}
		if tc.name == "rest" && still > 0 {
			t.Fatalf("at rest %d of %d ticks drew the same frame (slitsAnimated is true)", still, ticks)
		}
	}
}

// Fast enough to draw every tick: report the costs (and fail only if wildly over).
func TestSlitsPerformance(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	an := proseAnchor(184, 2, 41)
	st := ambientState{pos: 300, drift: 30}
	var s slitsBio
	t0 := time.Now()
	s.draw(newDotCanvas(368, 176), an, st, 0)
	first := time.Since(t0)
	for len(s.main.hits) < slitsFull-100 {
		slitsRunFor(&s, &st, 1, 1.2)
	}
	s.send(st, 0) // the which-path run too, and the ghost
	slitsRunFor(&s, &st, 120, 1.2)
	c := newDotCanvas(368, 176)
	s.cache = nil // a run change: the waves are recomputed
	t0 = time.Now()
	s.draw(c, an, st, 0)
	rebuild := time.Since(t0)
	t0 = time.Now()
	const reps = 40
	for i := 0; i < reps; i++ {
		s.draw(c, an, st, 0)
	}
	draw := time.Since(t0) / reps
	shown := [2]int{len(s.main.hits), len(s.side.hits)}
	t0 = time.Now()
	for i := 0; i < 200; i++ {
		st.drift += warpIdleDrift
		s.advance(st, 0)
	}
	adv := time.Since(t0) / 200
	t.Logf("184×44: first frame %v, run-change frame %v, draw %v, advance %v (%d + %d photons)",
		first, rebuild, draw, adv, shown[0], shown[1])
	if first > 300*time.Millisecond || rebuild > 300*time.Millisecond || draw > 30*time.Millisecond || adv > 10*time.Millisecond {
		t.Fatalf("too slow: first %v, draw %v, advance %v", first, draw, adv)
	}
}

// The screen's intensity is the plain Huygens sum Σ e^{ikr}/√r over both slits, computed
// here independently (no display gain, no shared code).
func TestSlitsIntensityIsTheDirectSum(t *testing.T) {
	for _, cfg := range slitsCfgs {
		direct := func(x float64, wp bool) float64 {
			k := 2 * math.Pi / cfg.lam
			var re, im [2]float64
			for j, c := range [2]float64{-cfg.d / 2, cfg.d / 2} {
				for i := 0; i < slitsSub; i++ {
					xs := c + slitsWidth*((float64(i)+0.5)/slitsSub-0.5)
					r := math.Hypot(x-xs, slitsL)
					re[j] += math.Cos(k*r) / math.Sqrt(r)
					im[j] += math.Sin(k*r) / math.Sqrt(r)
				}
			}
			if wp {
				return re[0]*re[0] + im[0]*im[0] + re[1]*re[1] + im[1]*im[1]
			}
			return (re[0]+re[1])*(re[0]+re[1]) + (im[0]+im[1])*(im[0]+im[1])
		}
		for _, wp := range []bool{false, true} {
			ref, got0 := direct(0, wp), slitsIntensity(cfg, 0, wp)
			for x := -1.0; x <= 1.0; x += 0.0137 {
				want := direct(x, wp) / ref
				got := slitsIntensity(cfg, x, wp) / got0
				if math.Abs(got-want) > 1e-6 {
					t.Fatalf("%d nm wp=%v x=%.3f: I/I0 = %.6f, direct sum %.6f", cfg.nm, wp, x, got, want)
				}
			}
		}
	}
}
