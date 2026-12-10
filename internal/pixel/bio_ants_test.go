package pixel

import (
	"fmt"
	"image"
	"math"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// antsStats summarises the colony for tuning: ants out, laden, on trail, near each twig end.
func (s *antsBio) stats() string {
	var carry, out, home int
	for _, a := range s.ants {
		switch a.state {
		case antCarry:
			carry++
		case antOut:
			out++
		case antHome:
			home++
		}
	}
	f := ""
	for _, fd := range s.foods {
		if fd.active {
			f += fmt.Sprintf(" %d/%d", fd.amount, fd.max)
		}
	}
	return fmt.Sprintf("sc %2d step %5d out %3d carry %3d search %3d home %2d delivered %5d short %.2f bridge %4.1f foods%s",
		s.scouting, s.step, s.out, carry, out, home, s.delivered, s.short, s.bridge, f)
}

// antsShot draws the colony as it stands on a cols×rows canvas.
func antsShot(mo *Motion, cols, rows int, an spaceAnchor) *image.RGBA {
	c := newDotCanvas(cols*2, rows*4)
	mo.bio.ants.draw(c, an, mo.state(SceneAnts), mo.Tick)
	return canvasPNG(c)
}

// TestAntsStrips writes the colony over time, at several sizes, typing and on Enter:
//
//	DXH_BIO_STRIP=/tmp/bio-ants go test ./internal/pixel -run TestAntsStrips
func TestAntsStrips(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write the strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gallery := CenteredAnchor(120, 40)
	column := proseAnchor(184, 2, 41)
	narrow := proseAnchor(100, 2, 27)

	// Idle: the first frame, then every 30 s for six minutes (gallery size), two per row.
	var mo Motion
	var shots []*image.RGBA
	for k := 0; k <= 12; k++ {
		shots = append(shots, antsShot(&mo, 120, 40, gallery))
		t.Logf("%3ds  %s  %q", k*30, mo.bio.ants.stats(), mo.Readout(SceneAnts, nil))
		for i := 0; i < 250; i++ {
			mo.Step(SceneAnts, true)
		}
	}
	var rows []*image.RGBA
	for i := 0; i < len(shots); i += 3 {
		row := shots[i:min(i+3, len(shots))]
		for len(row) < 3 {
			row = append(row, shots[0])
		}
		rows = append(rows, stack(row, 6, true))
	}
	writePNG(t, dir+"/ants_idle.png", stack(rows, 0, false))

	// Sizes: the TUI's right column, the narrow fallback, the gallery — fresh, and after 2 min.
	for _, sz := range []struct {
		name       string
		cols, rows int
		an         spaceAnchor
	}{{"column", 184, 44, column}, {"narrow", 100, 30, narrow}, {"gallery", 120, 40, gallery}} {
		var a Motion
		first := antsShot(&a, sz.cols, sz.rows, sz.an)
		for i := 0; i < 1000; i++ {
			a.Step(SceneAnts, true)
		}
		writePNG(t, dir+"/ants_"+sz.name+".png", stack([]*image.RGBA{first, antsShot(&a, sz.cols, sz.rows, sz.an)}, 6, false))
	}

	// Typing: a burst of keys for 20 s, then calm again.
	var ty Motion
	for i := 0; i < 300; i++ {
		ty.Step(SceneAnts, true)
	}
	var typing []*image.RGBA
	for k := 0; k < 6; k++ {
		for i := 0; i < 60; i++ {
			if k < 3 && i%2 == 0 {
				ty.Key(false)
				ty.Key(false)
			}
			ty.Step(SceneAnts, true)
		}
		typing = append(typing, antsShot(&ty, 120, 40, gallery))
		t.Logf("typing %d  %s  %q", k, ty.bio.ants.stats(), ty.Readout(SceneAnts, nil))
	}
	writePNG(t, dir+"/ants_typing.png", stack([]*image.RGBA{stack(typing[:3], 6, true), stack(typing[3:], 6, true)}, 0, false))

	// Enter: the crumb lands, then scouts find it and a trail forms.
	var en Motion
	for i := 0; i < 300; i++ {
		en.Step(SceneAnts, true)
	}
	en.Send(SceneAnts, true)
	var enter []*image.RGBA
	for _, at := range []int{0, 4, 10, 60, 150, 300} {
		for en.Tick < 300+at {
			en.Step(SceneAnts, true)
		}
		enter = append(enter, antsShot(&en, 120, 40, gallery))
		t.Logf("enter +%d  %s  %q", at, en.bio.ants.stats(), en.Readout(SceneAnts, nil))
	}
	writePNG(t, dir+"/ants_enter.png", stack([]*image.RGBA{stack(enter[:3], 6, true), stack(enter[3:], 6, true)}, 0, false))
}

// crop cuts the clip area of a view out of a canvas PNG (8×16 pixels a cell).
func antsCrop(img *image.RGBA, v antView) *image.RGBA {
	r := image.Rect(v.x0/2*8, v.y0/4*16, (v.x1+1)/2*8, (v.y1+3)/4*16).Intersect(img.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		for x := 0; x < r.Dx(); x++ {
			out.Set(x, y, img.At(r.Min.X+x, r.Min.Y+y))
		}
	}
	return out
}

// TestAntsDetail writes the TUI column close up (first frame, 1, 2 and 4 minutes) and one
// gallery frame at full size.
func TestAntsDetail(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir>")
	}
	column := proseAnchor(184, 2, 41)
	v := antsFrame(newDotCanvas(368, 176), column)
	var mo Motion
	var shots []*image.RGBA
	for _, at := range []int{0, 500, 1000, 2000} {
		for mo.Tick < at {
			mo.Step(SceneAnts, true)
		}
		shots = append(shots, antsCrop(antsShot(&mo, 184, 44, column), v))
	}
	writePNG(t, dir+"/ants_column_detail.png", stack(shots, 6, true))
	var g Motion
	for g.Tick < 700 {
		g.Step(SceneAnts, true)
	}
	frame := antsShot(&g, 120, 40, CenteredAnchor(120, 40))
	writePNG(t, dir+"/ants_gallery_frame.png", frame)
	// Close up round the nest, twice the size.
	z := image.NewRGBA(image.Rect(0, 0, 1000, 820))
	for y := 0; y < 820; y++ {
		for x := 0; x < 1000; x++ {
			z.Set(x, y, frame.At(150+x/2, 150+y/2))
		}
	}
	writePNG(t, dir+"/ants_zoom.png", z)
}

// shortShare is the share of the laden ants coming home from the food behind the twig, over
// the next n steps, that came round its near end (the short way).
func (s *antsBio) shortShare(n int, e float64) float64 {
	nx, ny, fx, fy := s.lay.twigEnds()
	way := make([]int, antN) // 1 short, 2 long
	var short, long float64
	for k := 0; k < n; k++ {
		s.stepSim(e)
		for i := range s.ants {
			a := &s.ants[i]
			if a.state == antIn {
				way[i] = 0
				continue
			}
			if dx, dy := a.x-nx, a.y-ny; dx*dx+dy*dy < 0.1*0.1 {
				way[i] = 1
			} else if dx, dy := a.x-fx, a.y-fy; dx*dx+dy*dy < 0.1*0.1 {
				way[i] = 2
			}
			if a.state == antCarry && a.site == 1 {
				if dx, dy := a.x-s.lay.nestX, a.y-s.lay.nestY; dx*dx+dy*dy < 0.05*0.05 && way[i] != 0 {
					if way[i] == 1 {
						short++
					} else {
						long++
					}
					way[i] = 0
				}
			}
		}
	}
	return short / math.Max(1, short+long)
}

// Shortest-path selection (Goss et al. 1989): the colony opens using both ways round the twig,
// and over the first few minutes its traffic converges on the short one, calm or typing, and
// wherever a showing lays the twig.
func TestAntsShortWayWins(t *testing.T) {
	energies := []float64{0, 1}
	seeds := varietySeeds
	if testing.Short() {
		energies, seeds = energies[:1], seeds[:2]
	}
	for _, e := range energies {
		antsShortWayWins(t, 0, e)
	}
	for _, seed := range seeds[1:] {
		antsShortWayWins(t, seed, 0)
	}
}

func antsShortWayWins(t *testing.T, seed uint32, e float64) {
	var s antsBio
	s.ensure(ambientState{seed: seed})
	if s.short < 0.35 || s.short > 0.65 {
		t.Fatalf("energy %.0f: the colony should open using both ways, short share %.2f", e, s.short)
	}
	early := s.shortShare(500, e)  // the first minute
	late := s.shortShare(1000, e)  // minutes 1 to 3
	later := s.shortShare(1000, e) // minutes 3 to 5
	t.Logf("seed %#x energy %.0f: laden ants via the short way %.0f%% → %.0f%% → %.0f%%", seed, e, early*100, late*100, later*100)
	if later < 0.8 || later < early {
		t.Fatalf("seed %#x energy %.0f: traffic should converge on the short way: %.0f%% → %.0f%% → %.0f%%", seed, e, early*100, late*100, later*100)
	}
}

// The colony stays alive for half an hour: food keeps coming home, no ant gets lost, food is
// always out or on its way, and everything stays in the world.
func TestAntsColonyKeepsForaging(t *testing.T) {
	steps := 15000 // half an hour
	if testing.Short() {
		steps = 3000
	}
	antsKeepForaging(t, 0, steps)
	for _, seed := range varietySeeds[1:] {
		antsKeepForaging(t, seed, 3000)
	}
}

func antsKeepForaging(t *testing.T, seed uint32, steps int) {
	var s antsBio
	s.ensure(ambientState{seed: seed})
	last := 0
	for k := 1; k <= steps; k++ {
		s.stepSim(0)
		if k%1000 == 0 {
			if got := s.delivered - last; got < 150 {
				t.Fatalf("seed %#x step %d: only %d crumbs home in the last 2 minutes", seed, k, got)
			}
			last = s.delivered
		}
		if k%250 == 0 {
			out := 0
			for _, a := range s.ants {
				if a.state != antIn {
					out++
					if math.Abs(a.x) > antWorld || math.Abs(a.y) > antWorld || s.lay.blocked(a.x, a.y, 0) {
						t.Fatalf("seed %#x step %d: an ant at (%.2f, %.2f), off the world or inside the twig", seed, k, a.x, a.y)
					}
					if a.state == antCarry && a.age > 2000 {
						t.Fatalf("step %d: a laden ant lost for %d steps at (%.2f, %.2f)", k, a.age, a.x, a.y)
					}
				}
			}
			if out != s.out {
				t.Fatalf("step %d: counted %d ants out, the colony thinks %d", k, out, s.out)
			}
		}
	}
}

// Typing brings more foragers out, faster; when it stops they drift back in.
func TestAntsTypingBringsOutForagers(t *testing.T) {
	var mo Motion
	for i := 0; i < 100; i++ {
		mo.Step(SceneAnts, true)
	}
	calm := mo.bio.ants.out
	for i := 0; i < 150; i++ {
		mo.Key(false)
		mo.Step(SceneAnts, true)
	}
	busy := mo.bio.ants.out
	if busy < calm*2 {
		t.Fatalf("typing should bring out more foragers: %d → %d", calm, busy)
	}
	for i := 0; i < 1500; i++ {
		mo.Step(SceneAnts, true)
	}
	if back := mo.bio.ants.out; back > calm+30 {
		t.Fatalf("after typing stops the foragers should drift back in: %d out (%d at rest)", back, calm)
	}
}

// Enter drops a crumb in the part of the world every view shows, a short walk from the nest;
// scouts find it, and a trail forms to it within half a minute or so.
func TestAntsEnterDropsACrumb(t *testing.T) {
	for _, seed := range varietySeeds {
		antsEnterDropsACrumb(t, seed)
	}
}

func antsEnterDropsACrumb(t *testing.T, seed uint32) {
	base := Motion{Seed: seed}
	for i := 0; i < 300; i++ {
		base.Step(SceneAnts, true)
	}
	quick := 0
	for k := 0; k < 4; k++ {
		mo := base
		s := &mo.bio.ants
		s.home = append([]int32(nil), base.bio.ants.home...)
		s.food = append([]int32(nil), base.bio.ants.food...)
		s.tmp = make([]int32, len(s.tmp))
		mo.Pos = 1000 + float64(k)*137.3
		mo.Send(SceneAnts, true)
		var crumb *antFood
		for i := range s.foods {
			if f := &s.foods[i]; f.active && f.slot < 0 {
				crumb = f
			}
		}
		if crumb == nil {
			t.Fatal("Enter should drop a crumb")
		}
		if math.Abs(crumb.x) > antSpot || math.Abs(crumb.y) > antSpot || s.lay.blocked(crumb.x, crumb.y, 0.05) {
			t.Fatalf("seed %#x: the crumb landed somewhere hidden or on the twig: (%.2f, %.2f)", seed, crumb.x, crumb.y)
		}
		if got := mo.Readout(SceneAnts, nil); !strings.Contains(got, "crumb") {
			t.Fatalf("readout on Enter: %q", got)
		}
		for i := 0; i < 300; i++ {
			mo.Step(SceneAnts, true)
		}
		if crumb.home >= 20 {
			quick++
		}
		// By now there's a food trail most of the way from the crumb to the nest.
		on := 0
		for j := 1; j < 10; j++ {
			x := crumb.x + (s.lay.nestX-crumb.x)*float64(j)/10
			y := crumb.y + (s.lay.nestY-crumb.y)*float64(j)/10
			for d := -0.05; d <= 0.05; d += 0.01 {
				if antSample(s.food, x+d, y) > 0.15 || antSample(s.food, x, y+d) > 0.15 {
					on++
					break
				}
			}
		}
		t.Logf("seed %#x crumb at (%.2f, %.2f): %d loads home in 36 s, trail at %d of 9 points", seed, crumb.x, crumb.y, crumb.home, on)
		if crumb.home >= 20 && on < 6 {
			t.Fatalf("expected a food trail between the crumb and the nest, found it at %d of 9 points", on)
		}
	}
	if quick < 3 {
		t.Fatalf("seed %#x: a trail should form to most crumbs within 36 s: %d of 4 did", seed, quick)
	}
}

// The colony only lives while it's shown; the same inputs give the same colony; drawing (at
// any size, any number of times) never moves it on, and draws the same frame twice.
func TestAntsDeterministicAndOnlyWhenShown(t *testing.T) {
	var a, b Motion
	for i := 0; i < 120; i++ {
		if i%3 == 0 {
			a.Key(false)
			b.Key(false)
		}
		if i == 40 {
			a.Send(SceneAnts, true)
			b.Send(SceneAnts, true)
		}
		a.Step(SceneAnts, true)
		b.Step(SceneAnts, true)
		a.Frame(SceneAnts, 100+i, 30+i%7, CenteredAnchor(100+i, 30+i%7), nil) // resizes on one only
	}
	if a.bio.ants.ants != b.bio.ants.ants || a.bio.ants.step != b.bio.ants.step {
		t.Fatal("two identical runs diverged (or drawing moved the colony)")
	}
	step := a.bio.ants.step
	a.Step(SceneAnts, false)
	a.Step(SceneWarp, true)
	if a.bio.ants.step != step {
		t.Fatal("the colony should hold still while another scene (or none) is shown")
	}
	f1, _ := a.Frame(SceneAnts, 184, 44, proseAnchor(184, 2, 41), nil)
	f2, _ := a.Frame(SceneAnts, 184, 44, proseAnchor(184, 2, 41), nil)
	for i := range f1 {
		if f1[i] != f2[i] {
			t.Fatal("two frames with no tick between differ")
		}
	}
	// A fresh scene draws the same colony it then goes on to step from.
	var fresh, stepped Motion
	fresh.Frame(SceneAnts, 120, 40, CenteredAnchor(120, 40), nil)
	fresh.Step(SceneAnts, true)
	stepped.Step(SceneAnts, true)
	if fresh.bio.ants.ants != stepped.bio.ants.ants {
		t.Fatal("drawing a fresh scene first should not change where the colony goes")
	}
}

// The ants walk calmly and smoothly: under a dot a tick at rest, a dot and a half or so when
// typing; and few of the lit cells change from one tick to the next.
func TestAntsMoveCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range []struct {
		cols, rows int
		an         spaceAnchor
	}{{120, 40, CenteredAnchor(120, 40)}, {184, 44, proseAnchor(184, 2, 41)}} {
		v := antsFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		for _, tc := range []struct {
			vel, maxMove, maxFlip float64
		}{{0, 1.0, 0.12}, {2.6, 1.7, 0.25}} {
			var mo Motion
			for i := 0; i < 200; i++ {
				mo.Vel = tc.vel
				mo.Step(SceneAnts, true)
			}
			prevCells, _ := mo.Frame(SceneAnts, sz.cols, sz.rows, sz.an, nil)
			var move, moved, flips, lit, turn float64
			const ticks = 30
			for k := 0; k < ticks; k++ {
				prev := mo.bio.ants.ants
				mo.Vel = tc.vel
				mo.Step(SceneAnts, true)
				for i, a := range mo.bio.ants.ants {
					p := prev[i]
					if a.state == antIn || p.state == antIn || a.state != p.state {
						continue
					}
					x0, y0 := v.at(p.x, p.y)
					x1, y1 := v.at(a.x, a.y)
					move += math.Hypot(x1-x0, y1-y0)
					turn += math.Abs(antAngle(a.th - p.th))
					moved++
				}
				cells, _ := mo.Frame(SceneAnts, sz.cols, sz.rows, sz.an, nil)
				for j := range cells {
					if cells[j].Bits != 0 || prevCells[j].Bits != 0 {
						lit++
						if cells[j].Ink != prevCells[j].Ink || cells[j].Mat != prevCells[j].Mat {
							flips++
						}
					}
				}
				prevCells = cells
			}
			perTick, share, wobble := move/moved, flips/lit, turn/moved
			t.Logf("%dx%d vel %.1f: %.2f dots a tick, turning %.3f rad a tick, %.1f%% of lit cells change", sz.cols, sz.rows, tc.vel, perTick, wobble, share*100)
			if perTick > tc.maxMove {
				t.Fatalf("vel %.1f: ants move %.2f dots a tick, want at most %.1f", tc.vel, perTick, tc.maxMove)
			}
			if wobble > 0.12 {
				t.Fatalf("vel %.1f: ants turn %.3f rad a tick on average: jittery", tc.vel, wobble)
			}
			if share > tc.maxFlip {
				t.Fatalf("vel %.1f: %.0f%% of the lit cells change every tick", tc.vel, share*100)
			}
		}
	}
}

// The HUD and the toast: short, alive, mentioning Enter.
func TestAntsReadoutAndToast(t *testing.T) {
	if !strings.Contains(Toast(SceneAnts), "Enter") || !strings.HasPrefix(Toast(SceneAnts), "✦ ants · ") {
		t.Fatalf("toast %q", Toast(SceneAnts))
	}
	var mo Motion
	seen := map[string]bool{}
	for i := 0; i < 2000; i++ {
		if i%400 == 100 {
			mo.Send(SceneAnts, true)
		}
		if i > 1500 {
			mo.Key(false)
		}
		mo.Step(SceneAnts, true)
		r := mo.Readout(SceneAnts, nil)
		if r == "" || utf8.RuneCountInString(r) > 28 || strings.Contains(r, "NaN") {
			t.Fatalf("tick %d: readout %q", i, r)
		}
		seen[strings.SplitN(r, " ", 2)[1]] = true
	}
	for _, want := range []string{"crumbs home · 110 out", "crumb falls · scouts out"} {
		if !seen[want] {
			t.Errorf("never read %q", want)
		}
	}
	hasShort := false
	for k := range seen {
		hasShort = hasShort || strings.HasPrefix(k, "way ")
	}
	if !hasShort {
		t.Error("never read the short way's share")
	}
}

// Every ant material has a colour.
func TestAntsMaterialsHaveColours(t *testing.T) {
	for m := matAntSoil; m <= matAntNest; m++ {
		if h, ok := MatHex(m); !ok || h == "" {
			t.Fatalf("material %d has no colour", m)
		}
	}
}

// Time budgets (native): the first frame, warm-up included, a tick, and a full-screen draw.
// Generous limits here (machines vary and tests run in parallel); the benchmarks give the
// real figures.
func TestAntsFitTheirTimeBudget(t *testing.T) {
	t0 := time.Now()
	var mo Motion
	mo.Frame(SceneAnts, 184, 44, proseAnchor(184, 2, 41), nil)
	first := time.Since(t0)
	t1 := time.Now()
	for i := 0; i < 100; i++ {
		mo.Vel = 2.5
		mo.Step(SceneAnts, true)
	}
	step := time.Since(t1) / 100
	t2 := time.Now()
	for i := 0; i < 20; i++ {
		mo.Frame(SceneAnts, 184, 44, CenteredAnchor(184, 44), nil)
	}
	draw := time.Since(t2) / 20
	t.Logf("first frame %v, advance %v, draw 184×44 %v", first, step, draw)
	if testing.Short() {
		return // -short runs under -race in CI, where timings mean little
	}
	if first > 150*time.Millisecond || step > 10*time.Millisecond || draw > 20*time.Millisecond {
		t.Fatalf("too slow: first frame %v, advance %v, draw %v", first, step, draw)
	}
}

func BenchmarkAntsFirstFrame(b *testing.B) {
	for i := 0; i < b.N; i++ {
		var mo Motion
		mo.Frame(SceneAnts, 184, 44, proseAnchor(184, 2, 41), nil)
	}
}

func BenchmarkAntsAdvance(b *testing.B) {
	var mo Motion
	for i := 0; i < 300; i++ {
		mo.Step(SceneAnts, true)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mo.Vel = 2.5
		mo.Step(SceneAnts, true)
	}
}

func BenchmarkAntsDraw(b *testing.B) {
	var mo Motion
	for i := 0; i < 300; i++ {
		mo.Step(SceneAnts, true)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c := newDotCanvas(368, 176)
		mo.bio.ants.draw(c, CenteredAnchor(184, 44), mo.state(SceneAnts), mo.Tick)
	}
}

// A cramped or empty open area still draws (no NaNs, nothing out of bounds).
func TestAntsSurviveACrampedView(t *testing.T) {
	var mo Motion
	for _, an := range []spaceAnchor{{}, {cx: 10, cy: 10, r: 0, top: 10, bottom: 10}, {cx: 50, cy: 20, r: 3, top: 18, bottom: 22, chatBottom: 40}} {
		mo.Frame(SceneAnts, 60, 12, an, nil)
	}
}
