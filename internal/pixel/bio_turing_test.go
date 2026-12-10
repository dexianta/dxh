package pixel

import (
	"image"
	"image/color"
	"os"
	"testing"
	"time"
	"unicode/utf8"
)

// turingShot draws the Motion's turing frame on a cols×rows canvas at anchor an.
func turingShot(mo *Motion, cols, rows int, an spaceAnchor) *image.RGBA {
	c := newDotCanvas(cols*2, rows*4)
	mo.bio.turing.draw(c, an, mo.state(SceneTuring), mo.Tick)
	return canvasPNG(c)
}

// stepTuringTo runs the scene's clock until its simulation reaches step n (idle).
func stepTuringTo(mo *Motion, n int) {
	for mo.bio.turing.fld == nil || mo.bio.turing.steps < n {
		mo.Step(SceneTuring, true)
	}
}

// TestTuringStrips renders the scene through its walk as PNG strips:
//
//	DXH_BIO_STRIP=/tmp/bio-turing go test ./internal/pixel -run TestTuringStrips -count=1
func TestTuringStrips(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gallery := func(mo *Motion) *image.RGBA { return turingShot(mo, 120, 40, CenteredAnchor(120, 40)) }
	column := func(mo *Motion) *image.RGBA { return turingShot(mo, 184, 44, proseAnchor(184, 2, 41)) }
	narrow := func(mo *Motion) *image.RGBA { return turingShot(mo, 100, 30, proseAnchor(100, 2, 27)) }

	// The first frame, at every size (and full-screen, where the patch stays within one period).
	writePNG(t, dir+"/turing_first_fullscreen.png", turingShot(&Motion{}, 240, 60, CenteredAnchor(240, 60)))
	var first Motion
	writePNG(t, dir+"/turing_first_gallery.png", gallery(&first))
	writePNG(t, dir+"/turing_first_column.png", column(&first))
	writePNG(t, dir+"/turing_first_narrow.png", narrow(&first))

	// The walk: every transition (a third and two thirds in) and every regime as it holds.
	var mo Motion
	stepTuringTo(&mo, 0)
	var walk, cols []*image.RGBA
	for seg := 1; seg <= len(turRegimes); seg++ {
		base := seg * turSegment
		var row, crow []*image.RGBA
		for _, at := range []int{base + turTrans/3, base + turTrans*2/3, base + turTrans + turHold*3/4} {
			stepTuringTo(&mo, at)
			row = append(row, gallery(&mo))
			crow = append(crow, column(&mo))
			t.Logf("step %d: %s", mo.bio.turing.steps, mo.Readout(SceneTuring, nil))
		}
		walk = append(walk, stack(row, 6, true))
		cols = append(cols, stack(crow, 6, true))
	}
	writePNG(t, dir+"/turing_walk_gallery.png", stack(walk, 0, false))
	writePNG(t, dir+"/turing_walk_column.png", stack(cols, 0, false))

	// Enter: a patch wiped and regrowing, in the opening spots and in the labyrinth.
	var heal []*image.RGBA
	for _, at := range []int{0, turSegment + turTrans + 2000} {
		var ev Motion
		stepTuringTo(&ev, at)
		ev.Send(SceneTuring, true)
		var row []*image.RGBA
		for _, k := range []int{3, 15, 40, 80, 160, 300} {
			row = append(row, gallery(&ev))
			for ; k > 0; k-- {
				ev.Step(SceneTuring, true)
			}
		}
		heal = append(heal, stack(row, 6, true))
	}
	writePNG(t, dir+"/turing_enter.png", stack(heal, 0, false))
}

// TestTuringRegimesPNG renders each named regime on its own, grown from a few seeds for
// 6000 steps, as greyscale maps of v: the check that each (F, k) gives the pattern it's named for.
func TestTuringRegimesPNG(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	var maps []*image.RGBA
	for _, r := range turRegimes {
		fld := newTurField()
		fld.setFK(r.f, r.k)
		// Pearson-style perturbations: 40 squares of u = ½, v = ¼ (plus a little noise).
		for i := 0; i < 40; i++ {
			cx, cy := int(hash01(i, 77)*turN), int(hash01(i, 78)*turN)
			for dy := -3; dy <= 3; dy++ {
				for dx := -3; dx <= 3; dx++ {
					j := turAt(wrapMod(cx+dx, turN), wrapMod(cy+dy, turN))
					fld.u[j], fld.v[j] = 0.5, 0.25+float32(0.1*hash01(j, 79))
				}
			}
		}
		for i := 0; i < 6000; i++ {
			fld.step(1)
		}
		maps = append(maps, turFieldGray(fld))
	}
	writePNG(t, dir+"/turing_regimes.png", stack(maps, 6, true))
}

func turFieldGray(t *turField) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, turN*2, turN*2))
	for y := 0; y < turN*2; y++ {
		for x := 0; x < turN*2; x++ {
			g := uint8(clampF(float64(t.v[turAt(x/2, y/2)])*600, 0, 255))
			img.Set(x, y, color.RGBA{g, g, g, 255})
		}
	}
	return img
}

// turCover is the share of the grid the pattern covers.
func turCover(f *turField) float64 {
	n := 0
	for y := 0; y < turN; y++ {
		for x := 0; x < turN; x++ {
			if f.v[turAt(x, y)] > 0.15 {
				n++
			}
		}
	}
	return float64(n) / (turN * turN)
}

func turFrame(mo *Motion) []Cell {
	cells, _ := mo.Frame(SceneTuring, 184, 44, proseAnchor(184, 2, 41), nil)
	return cells
}

// turChanged is the share of lit cells that differ between two frames.
func turChanged(a, b []Cell) float64 {
	lit, ch := 0, 0
	for i := range a {
		if a[i].Bits != 0 || b[i].Bits != 0 {
			lit++
			if a[i] != b[i] {
				ch++
			}
		}
	}
	return float64(ch) / float64(max(lit, 1))
}

// The very first frame (nothing stepped yet) is already a developed leopard pattern, and
// cheap enough that cycling through the scenes doesn't stall the TUI.
func TestTuringOpensDevelopedAndQuickly(t *testing.T) {
	var mo Motion
	start := time.Now()
	cells := turFrame(&mo)
	took := time.Since(start)
	// The budget is ~30 ms (BenchmarkTuringFirstFrame measures it); only logged here, as
	// CI runs with -race on shared machines.
	t.Logf("first frame at 184×44: %v", took)
	lit := 0
	for _, c := range cells {
		if c.Bits != 0 {
			lit++
		}
	}
	if lit < 300 {
		t.Fatalf("only %d lit cells on the first frame", lit)
	}
	if cov := turCover(mo.bio.turing.fld); cov < 0.08 || cov > 0.4 {
		t.Fatalf("the opening pattern covers %.0f%% of the skin, want a developed spot pattern", cov*100)
	}
	if got := mo.Readout(SceneTuring, nil); got != "leopard · f .030 k .062" {
		t.Fatalf("opening readout %q", got)
	}
}

// Drawing never moves time on, and the first tick carries on from exactly what the first
// frame showed (nothing jumps).
func TestTuringDrawIsPureAndContinuous(t *testing.T) {
	var mo Motion
	a := turFrame(&mo)
	if b := turFrame(&mo); turChanged(a, b) != 0 {
		t.Fatalf("two draws with nothing between differ")
	}
	mo.Step(SceneTuring, true)
	if ch := turChanged(a, turFrame(&mo)); ch > 0.1 {
		t.Fatalf("the first tick changed %.0f%% of the lit cells", ch*100)
	}
}

// Patterns creep: at rest only a few cells change a tick; typing quickens it visibly
// without strobing.
func TestTuringMovesCalmlyAndSmoothly(t *testing.T) {
	pace := func(vel float64, at int) (mean, worst float64) {
		var mo Motion
		stepTuringTo(&mo, at)
		const ticks = 30
		for k := 0; k < ticks; k++ {
			mo.Vel = vel
			a := turFrame(&mo)
			mo.Step(SceneTuring, true)
			ch := turChanged(a, turFrame(&mo))
			mean += ch / ticks
			worst = max(worst, ch)
		}
		return mean, worst
	}
	for _, at := range []int{0, turSegment + turTrans/2, 3*turSegment + turTrans/3} {
		idle, idleWorst := pace(0, at)
		typing, typingWorst := pace(MaxVel, at)
		t.Logf("step %d: idle %.1f%% (worst %.1f%%), typing %.1f%% (worst %.1f%%) of lit cells a tick",
			at, idle*100, idleWorst*100, typing*100, typingWorst*100)
		if idleWorst > 0.1 {
			t.Fatalf("step %d: %.0f%% of lit cells change in an idle tick, want a slow creep", at, idleWorst*100)
		}
		if typingWorst > 0.25 {
			t.Fatalf("step %d: %.0f%% of lit cells change in a typing tick, too fast", at, typingWorst*100)
		}
		if typing < idle*1.8 {
			t.Fatalf("step %d: typing (%.1f%%) should visibly quicken the idle pace (%.1f%%)", at, typing*100, idle*100)
		}
	}
}

// A whole lap of the walk: every regime arrives in turn with its own rates, and the pattern
// never dies out or floods the skin.
func TestTuringWalksEveryRegimeAndStaysAlive(t *testing.T) {
	if testing.Short() {
		t.Skip("a whole lap of the walk is slow in -short mode")
	}
	for _, seed := range []uint32{0, replaySeed} {
		turWalksEveryRegime(t, seed)
	}
}

func turWalksEveryRegime(t *testing.T, seed uint32) {
	var s turingBio
	st := ambientState{seed: seed}
	s.ensure(st)
	seen := map[string]bool{}
	for seg := 1; seg <= len(turRegimes); seg++ {
		want := turRegimeOf(seed, seg)
		seen[want.name] = true
		for s.steps < seg*turSegment+turTrans/2 {
			s.advance(st, 0)
		}
		if got := s.readout(st, 0); got != turRegimeOf(seed, seg-1).name+" → "+want.name {
			t.Fatalf("mid-transition readout %q", got)
		}
		if cov := turCover(s.fld); cov < 0.03 || cov > 0.85 {
			t.Fatalf("%s: mid-transition cover %.0f%%", want.name, cov*100)
		}
		for s.steps < (seg+1)*turSegment-5 {
			s.advance(st, 0)
		}
		if got := s.readout(st, 0); got != want.name+" · "+want.fk {
			t.Fatalf("holding readout %q", got)
		}
		if s.fld.f[0] != want.f || s.fld.k[turN*turN-1] != want.k {
			t.Fatalf("%s: rates f %.4f k %.4f", want.name, s.fld.f[0], s.fld.k[0])
		}
		cov := turCover(s.fld)
		t.Logf("seed %#x: %s holds covering %.0f%% of the skin", seed, want.name, cov*100)
		if cov < 0.05 || cov > 0.85 {
			t.Fatalf("seed %#x %s: cover %.0f%%", seed, want.name, cov*100)
		}
	}
	if len(seen) != len(turRegimes) {
		t.Fatalf("seed %#x: a lap should walk every regime, saw %v", seed, seen)
	}
	if want := turRegimeOf(seed, 0); want.name != "leopard" {
		t.Fatalf("seed %#x: the walk should open on leopard spots, not %s", seed, want.name)
	}
}

// Enter wipes a patch (with a seed left in its middle) and the pattern grows back into it,
// among stripes and among spots.
func TestTuringEnterWipesAPatchThatRegrows(t *testing.T) {
	for _, at := range []int{turSegment + turTrans + 2000, 6*turSegment + turTrans + 2000} { // labyrinth, a settled leopard
		turEnterRegrows(t, at, 0)
	}
	turEnterRegrows(t, 2*turSegment+turTrans+2000, replaySeed) // a varied walk, its own wound
}

func turEnterRegrows(t *testing.T, at int, seed uint32) {
	mo := Motion{Seed: seed}
	stepTuringTo(&mo, at)
	mo.Send(SceneTuring, true)
	s := &mo.bio.turing
	inWound := func() float64 {
		n, lit := 0, 0
		for dy := -15; dy <= 15; dy++ {
			for dx := -15; dx <= 15; dx++ {
				if dx*dx+dy*dy > 15*15 || dx*dx+dy*dy < 6*6 {
					continue
				}
				n++
				if s.fld.vAt(int(s.woundX)+dx, int(s.woundY)+dy) > 0.15 {
					lit++
				}
			}
		}
		return float64(lit) / float64(n)
	}
	if got := mo.Readout(SceneTuring, nil); got != "wiped · regrowing" {
		t.Fatalf("readout on Enter %q", got)
	}
	if w := inWound(); w > 0.01 {
		t.Fatalf("the wiped patch still has %.0f%% pattern", w*100)
	}
	for i := 0; i < 400; i++ {
		mo.Step(SceneTuring, true)
	}
	if w := inWound(); w < 0.15 {
		t.Fatalf("after 400 ticks the patch has only %.0f%% pattern back", w*100)
	}
}

// The HUD figure stays short, whatever the walk is doing.
func TestTuringReadoutFits(t *testing.T) {
	for _, from := range turRegimes { // any regime can follow any other in a varied walk
		for _, to := range turRegimes {
			for _, s := range []string{from.name + " → " + to.name, to.name + " · " + to.fk} {
				if n := utf8.RuneCountInString(s); n > 28 {
					t.Fatalf("readout %q is %d characters", s, n)
				}
			}
		}
	}
}

func BenchmarkTuringFirstFrame(b *testing.B) {
	for i := 0; i < b.N; i++ {
		var mo Motion
		turFrame(&mo)
	}
}

func BenchmarkTuringAdvanceTyping(b *testing.B) {
	var s turingBio
	st := ambientState{vel: MaxVel}
	s.ensure(st)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.advance(st, i)
	}
}

func BenchmarkTuringDraw(b *testing.B) {
	var s turingBio
	s.ensure(ambientState{})
	c := newDotCanvas(368, 176)
	an := proseAnchor(184, 2, 41)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.draw(c, an, ambientState{}, 0)
	}
}
