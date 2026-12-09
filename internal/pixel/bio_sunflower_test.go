package pixel

import (
	"fmt"
	"image"
	"math"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// sfCrop cuts r out of src and scales it up k times (nearest neighbour).
func sfCrop(src *image.RGBA, r image.Rectangle, k int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, r.Dx()*k, r.Dy()*k))
	for y := 0; y < r.Dy()*k; y++ {
		for x := 0; x < r.Dx()*k; x++ {
			out.Set(x, y, src.At(r.Min.X+x/k, r.Min.Y+y/k))
		}
	}
	return out
}

// sfGrid lays images out perRow to a row.
func sfGrid(imgs []*image.RGBA, perRow int) *image.RGBA {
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

// sfShot draws one frame of the scene.
func sfShot(cols, rows int, an spaceAnchor, st ambientState, s *sunflowerBio) *image.RGBA {
	c := newDotCanvas(cols*2, rows*4)
	if s == nil {
		s = &sunflowerBio{}
	}
	s.draw(c, an, st, 0)
	return canvasPNG(c)
}

// TestSunflowerStripPNG renders the scene for looking at:
//
//	DXH_BIO_STRIP=/tmp/math-sunflower go test ./internal/pixel -run TestSunflowerStripPNG
//
// the head growing in the gallery (120×40), idle stirring, Enter's detune tick by tick and
// back, the TUI's column (184×44 with the prose to the left), the narrow fallback (100×30)
// and 3× crops of the seeds and petals.
func TestSunflowerStripPNG(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir>")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gallery := CenteredAnchor(120, 40)
	column := proseAnchor(184, 2, 42)
	narrow := proseAnchor(100, 2, 28)
	colCrop := image.Rect(113*8, 0, 184*8, 44*16)

	var grow []*image.RGBA
	for _, pos := range []float64{0, 300, 1000, 2200, 4000, 1e6} {
		grow = append(grow, sfShot(120, 40, gallery, ambientState{pos: pos, drift: 30}, nil))
	}
	writePNG(t, dir+"/sunflower_grow.png", sfGrid(grow, 3))

	var idle []*image.RGBA
	for k := 0; k < 6; k++ {
		idle = append(idle, sfShot(120, 40, gallery, ambientState{pos: 4000, drift: 30 + float64(k)*0.04*8}, nil))
	}
	writePNG(t, dir+"/sunflower_idle.png", sfGrid(idle, 3))

	for _, sz := range []struct {
		name       string
		cols, rows int
		an         spaceAnchor
		crop       image.Rectangle
		pos        float64
	}{
		{"gallery", 120, 40, gallery, image.Rectangle{}, 4000},
		{"gallery_young", 120, 40, gallery, image.Rectangle{}, 0},
		{"column", 184, 44, column, colCrop, 4000},
	} {
		var shots []*image.RGBA
		for age := -1; age <= sfDetuneEnd; age += 2 {
			s := &sunflowerBio{}
			if age >= 0 {
				s.on, s.age = true, age
			}
			img := sfShot(sz.cols, sz.rows, sz.an, ambientState{pos: sz.pos, drift: 30}, s)
			if !sz.crop.Empty() {
				img = sfCrop(img, sz.crop, 1)
			}
			shots = append(shots, img)
		}
		writePNG(t, dir+"/sunflower_enter_"+sz.name+".png", sfGrid(shots, 6))
	}

	var col []*image.RGBA
	for _, pos := range []float64{0, 1000, 4000, 1e6} {
		col = append(col, sfCrop(sfShot(184, 44, column, ambientState{pos: pos, drift: 30}, nil), colCrop, 1))
	}
	writePNG(t, dir+"/sunflower_column.png", sfGrid(col, 4))
	writePNG(t, dir+"/sunflower_column_full.png", sfShot(184, 44, column, ambientState{pos: 4000, drift: 30}, nil))
	writePNG(t, dir+"/sunflower_narrow.png", sfShot(100, 30, narrow, ambientState{pos: 4000, drift: 30}, nil))

	big := sfShot(120, 40, gallery, ambientState{pos: 4000, drift: 30}, nil)
	writePNG(t, dir+"/sunflower_gallery.png", big)
	writePNG(t, dir+"/sunflower_crop_seeds.png", sfCrop(big, image.Rect(400, 160, 640, 380), 3))
	writePNG(t, dir+"/sunflower_crop_petals.png", sfCrop(big, image.Rect(560, 20, 860, 260), 3))
	writePNG(t, dir+"/sunflower_crop_disc.png", sfCrop(big, image.Rect(290, 130, 670, 510), 2))
}

// sfPoints places the florets of a frame (physical units, y up) with the angle detuned by e.
func sfPoints(an spaceAnchor, w, h int, st ambientState, e float64) (sfGeom, []sfSeed) {
	c := newDotCanvas(w, h)
	v := &sfView{c: c, g: sfFrame(c, an, st), st: st, e: e}
	v.turn = sfGolden + (sfDetune-sfGolden)*e
	return v.g, v.florets(nil)
}

var sfFib = []int{1, 2, 3, 5, 8, 13, 21, 34, 55, 89, 144, 233}

// The golden angle and the reasons for Fibonacci: α = 360°(1 − 1/φ) = 360°/φ²; its
// continued fraction's convergents are ratios of Fibonacci numbers; F·α misses a whole turn
// by less and less, alternately ahead and behind; 13/34 is one of the convergents.
func TestSunflowerGoldenAngle(t *testing.T) {
	phi := (1 + math.Sqrt(5)) / 2
	if math.Abs(sfGolden-(1-1/phi)) > 1e-16 || math.Abs(sfGolden-1/(phi*phi)) > 1e-15 {
		t.Fatalf("sfGolden %.17f, 1 − 1/φ %.17f", sfGolden, 1-1/phi)
	}
	if deg := 360 * sfGolden; math.Abs(deg-137.50776405) > 1e-8 {
		t.Fatalf("golden angle %.10f°", deg)
	}
	// Continued fraction of 2 − φ: [0; 2, 1, 1, 1, …]; convergents F_k / F_{k+2}
	// (F_0 = 0, F_1 = 1, …).
	fib := []int{0, 1, 1, 2, 3, 5, 8, 13, 21, 34, 55, 89, 144, 233}
	x, h0, h1, k0, k1 := sfGolden, 1.0, 0.0, 0.0, 1.0
	var conv [][2]int
	for i := 0; i < 12; i++ {
		a := math.Floor(x)
		if i == 1 && a != 2 || i > 1 && a != 1 {
			t.Fatalf("partial quotient %d is %v", i, a)
		}
		h0, h1 = a*h0+h1, h0
		k0, k1 = a*k0+k1, k0
		conv = append(conv, [2]int{int(h0), int(k0)})
		x = 1 / (x - a)
	}
	for i := 1; i < len(conv); i++ {
		p, q := conv[i][0], conv[i][1]
		if p != fib[i] || q != fib[i+2] {
			t.Fatalf("convergent %d is %d/%d, want %d/%d", i, p, q, fib[i], fib[i+2])
		}
	}
	if conv[7] != [2]int{13, 34} || sfDetune != 13.0/34.0 {
		t.Fatalf("13/34 should be a convergent: %v", conv[7])
	}
	prev := 1.0
	for i, f := range sfFib[3:] {
		miss := float64(f)*sfGolden - math.Round(float64(f)*sfGolden)
		if math.Abs(miss) >= prev || (i > 0 && math.Signbit(miss) == math.Signbit(float64(sfFib[i+2])*sfGolden-math.Round(float64(sfFib[i+2])*sfGolden))) {
			t.Fatalf("F=%d misses a whole turn by %.5f", f, miss)
		}
		prev = math.Abs(miss)
	}
	if m := 360 * (34*sfGolden - 13); math.Abs(m+4.736) > 1e-3 {
		t.Fatalf("34 turns miss by %.4f°", m)
	}
	if m := 360 * (55*sfGolden - 21); math.Abs(m-2.927) > 1e-3 {
		t.Fatalf("55 turns miss by %.4f°", m)
	}
}

// The parastichies, measured on the florets as drawn: a floret's nearest neighbours are the
// florets F on and back for consecutive Fibonacci numbers F — the pair sfContactPair names at
// that index — and each family winds the way sfWinding says, on the screen.
func TestSunflowerParastichiesAreFibonacci(t *testing.T) {
	// A big head (1000 florets) to see every pair up to 55/89.
	an := CenteredAnchor(300, 100)
	g, seeds := sfPoints(an, 600, 400, ambientState{pos: 1e6}, 0)
	if g.mmax < 900 {
		t.Fatalf("expected a big head, got %v florets", g.mmax)
	}
	n := len(seeds)
	idx := func(i int) float64 { return g.m - float64(i) } // seeds[i] is floret j = i+1
	isFib := map[int]bool{}
	for _, f := range sfFib {
		isFib[f] = true
	}
	for _, band := range [][2]float64{{30, 60}, {90, 170}, {230, 480}, {560, 900}} {
		count := map[int]int{}
		total := 0
		for i := 0; i < n; i++ {
			ni := idx(i)
			if ni < band[0] || ni >= band[1] {
				continue
			}
			type nb struct {
				d float64
				k int
			}
			best := []nb{{math.Inf(1), 0}, {math.Inf(1), 0}, {math.Inf(1), 0}, {math.Inf(1), 0}}
			for k := 0; k < n; k++ {
				if k == i {
					continue
				}
				d := math.Hypot(seeds[k].x-seeds[i].x, seeds[k].y-seeds[i].y)
				for b := range best {
					if d < best[b].d {
						copy(best[b+1:], best[b:])
						best[b] = nb{d, absInt(k - i)}
						break
					}
				}
			}
			for _, b := range best {
				count[b.k]++
			}
			total++
		}
		lo, hi := sfContactPair((band[0] + band[1]) / 2)
		if !isFib[lo] || !isFib[hi] || hi != sfFib[slices(sfFib, lo)+1] {
			t.Fatalf("pair %d/%d is not consecutive Fibonacci", lo, hi)
		}
		// Each floret has two neighbours in each contact family (one in, one out).
		if count[lo] < total*3/2 || count[hi] < total*3/2 {
			t.Errorf("florets %v: nearest-neighbour steps %v (of %d florets), want mostly %d and %d", band, count, total, lo, hi)
		}
		t.Logf("florets %v: %d/%d (%d florets: %d×%d, %d×%d)", band, lo, hi, total, count[lo], lo, count[hi], hi)
	}
	// The thresholds in sfContactFrom: the pair changes exactly there, by the distances
	// between florets n and n + F in Vogel's model.
	pairAt := func(n int) (int, int) {
		type nb struct {
			d float64
			f int
		}
		var l []nb
		for _, f := range sfFib[2:] {
			r1, r2 := math.Sqrt(float64(n)), math.Sqrt(float64(n+f))
			dt := 2 * math.Pi * (float64(f)*sfGolden - math.Round(float64(f)*sfGolden))
			l = append(l, nb{math.Sqrt(r1*r1 + r2*r2 - 2*r1*r2*math.Cos(dt)), f})
		}
		for i := range l {
			for k := i + 1; k < len(l); k++ {
				if l[k].d < l[i].d {
					l[i], l[k] = l[k], l[i]
				}
			}
		}
		return min(l[0].f, l[1].f), max(l[0].f, l[1].f)
	}
	for n := 8; n < 3000; n++ {
		lo, hi := pairAt(n)
		wl, wh := sfContactPair(float64(n))
		if lo != wl || hi != wh {
			t.Fatalf("floret %d: nearest families %d/%d, sfContactPair says %d/%d", n, lo, hi, wl, wh)
		}
	}
	// Winding on the screen: follow family F outwards from a floret near the middle of its
	// range and see which way the screen angle turns (screen y points down).
	for _, f := range []int{13, 21, 34, 55, 89} {
		var turn float64
		for i := 0; i+f < n && i < 400; i++ {
			a, b := seeds[i+f], seeds[i] // seeds[i] is further out than seeds[i+f]
			ax, ay := g.dot(a.x, a.y)
			bx, by := g.dot(b.x, b.y)
			// Screen-frame angles, measured clockwise-positive as a viewer sees them.
			ta := math.Atan2(ay-g.cy, (ax-g.cx)/sfAspect)
			tb := math.Atan2(by-g.cy, (bx-g.cx)/sfAspect)
			turn += math.Remainder(tb-ta, 2*math.Pi)
		}
		want := "↺"
		if turn > 0 { // y down: a positive screen angle step turns clockwise
			want = "↻"
		}
		if got := sfWinding(f); got != want {
			t.Errorf("family %d winds %s on the screen, sfWinding says %s", f, want, got)
		}
	}
}

// Five arms of each family are tinted, spread evenly round the head: arm a lies near the
// angle −a·α, so the tinted arms' angles leave no gap much wider than a fifth of a turn.
func TestSunflowerTintedArmsAreSpreadEvenly(t *testing.T) {
	for _, f := range []int{13, 21, 34, 55, 89, 144} {
		var at []float64
		for a := 0; a < f; a++ {
			if sfTinted(f, a) {
				at = append(at, wrapModF(-float64(a)*sfGolden, 1))
			}
		}
		if len(at) != 5 {
			t.Fatalf("family %d: %d arms tinted, want 5", f, len(at))
		}
		sort.Float64s(at)
		widest := 1 - at[len(at)-1] + at[0]
		for i := 1; i < len(at); i++ {
			widest = math.Max(widest, at[i]-at[i-1])
		}
		if widest > 0.27 {
			t.Fatalf("family %d: the tinted arms leave a gap of %.2f turns (%v)", f, widest, at)
		}
	}
}

func slices(xs []int, v int) int {
	for i, x := range xs {
		if x == v {
			return i
		}
	}
	return -1
}

// Enter's rational turn 13/34 puts the florets on exactly 34 rays; the golden angle puts
// every floret on a ray of its own.
func TestSunflowerDetuneMakesSpokes(t *testing.T) {
	an := CenteredAnchor(120, 40)
	rays := func(e float64) int {
		g, seeds := sfPoints(an, 240, 160, ambientState{pos: 4000}, e)
		var angles []float64
		for _, s := range seeds {
			if math.Hypot(s.x, s.y) > 0.3*g.R {
				angles = append(angles, wrapModF(math.Atan2(s.y, s.x), 2*math.Pi))
			}
		}
		distinct := 0
		for i, a := range angles {
			dup := false
			for _, b := range angles[:i] {
				if math.Abs(math.Remainder(a-b, 2*math.Pi)) < 1e-9 {
					dup = true
					break
				}
			}
			if !dup {
				distinct++
			}
		}
		if e == 0 && distinct != len(angles) {
			t.Fatalf("golden: %d florets on %d rays", len(angles), distinct)
		}
		return distinct
	}
	if got := rays(1); got != sfSpokes {
		t.Fatalf("detuned: %d rays, want %d", got, sfSpokes)
	}
	rays(0)
}

// Drawing is a pure function of the state: twice, or with a fresh scene, gives the same frame
// — growing, idle, detuned.
func TestSunflowerDrawIsPure(t *testing.T) {
	for _, an := range []spaceAnchor{CenteredAnchor(184, 44), proseAnchor(184, 2, 42)} {
		for _, age := range []int{-1, 5, 20, 40} {
			st := ambientState{pos: 1300, drift: 77, vel: 1.2}
			var s sunflowerBio
			if age >= 0 {
				s.on, s.age = true, age
			}
			a, b, c := newDotCanvas(368, 176), newDotCanvas(368, 176), newDotCanvas(368, 176)
			s.draw(a, an, st, 0)
			s.draw(b, an, st, 0)
			fresh := sunflowerBio{on: s.on, age: s.age}
			fresh.draw(c, an, st, 0)
			for i := range a.ink {
				if a.ink[i] != b.ink[i] || a.mat[i] != b.mat[i] || a.ink[i] != c.ink[i] || a.mat[i] != c.mat[i] {
					t.Fatalf("age %d: frames differ at dot %d", age, i)
				}
			}
		}
	}
}

// The head fills the open area and stays in it: in the TUI's column it keeps off the prose,
// and in the gallery it spans most of the height.
func TestSunflowerFitsTheOpenArea(t *testing.T) {
	col := proseAnchor(184, 2, 42)
	c := newDotCanvas(368, 176)
	(&sunflowerBio{}).draw(c, col, ambientState{pos: 1e6, drift: 3, vel: MaxVel}, 0)
	lo, hi := c.w, 0
	for y := 0; y < c.h; y++ {
		for x := 0; x < c.w; x++ {
			if c.at(x, y) >= inkNear {
				lo, hi = min(lo, x), max(hi, x)
			}
		}
	}
	if float64(lo) < col.cx-col.r || float64(hi) > col.cx+col.r || float64(hi-lo) < 1.6*col.r {
		t.Fatalf("column: the head spans dots %d–%d, the open area %.0f–%.0f", lo, hi, col.cx-col.r, col.cx+col.r)
	}
	g := newDotCanvas(240, 160)
	(&sunflowerBio{}).draw(g, CenteredAnchor(120, 40), ambientState{pos: 1e6}, 0)
	top, bottom := g.h, 0
	for y := 0; y < g.h; y++ {
		for x := 0; x < g.w; x++ {
			if g.at(x, y) >= inkNear {
				top, bottom = min(top, y), max(bottom, y)
			}
		}
	}
	if bottom-top < g.h*85/100 {
		t.Fatalf("gallery: the head spans rows %d–%d of %d", top, bottom, g.h)
	}
}

// Typing grows the head: more florets, a bigger disc, the counts at the rim climbing the
// Fibonacci numbers; it settles, and idle drift alone never grows it.
func TestSunflowerTypingGrowsTheHead(t *testing.T) {
	an := CenteredAnchor(120, 40)
	var prev sfGeom
	var pairs []string
	for k, pos := range []float64{0, 500, 1500, 4000, 1e5, 2e6} {
		g, seeds := sfPoints(an, 240, 160, ambientState{pos: pos, drift: 1e5}, 0)
		if k > 0 && (g.m < prev.m || g.R < prev.R) {
			t.Fatalf("pos %.0f: the head shrank (%.1f florets, R %.2f)", pos, g.m, g.R)
		}
		if math.Abs(float64(len(seeds))-math.Ceil(g.m)) > 0 {
			t.Fatalf("pos %.0f: %d florets drawn for %.2f", pos, len(seeds), g.m)
		}
		lo, hi := sfContactPair(g.m)
		pairs = append(pairs, fmt.Sprint(lo, "/", hi))
		prev = g
	}
	if pairs[0] != "21/34" || pairs[len(pairs)-1] != "34/55" {
		t.Fatalf("gallery rim pairs %v: want 21/34 growing to 34/55", pairs)
	}
	if g, _ := sfPoints(an, 240, 160, ambientState{pos: 0, drift: 9e5}, 0); g.m != sfStartShare*g.mmax {
		t.Fatalf("idle drift grew the head to %.1f florets", g.m)
	}
	// Bigger views hold bigger heads, at the same spacing.
	small, _ := sfPoints(proseAnchor(184, 2, 42), 368, 176, ambientState{pos: 1e6}, 0)
	big, _ := sfPoints(CenteredAnchor(300, 80), 600, 320, ambientState{pos: 1e6}, 0)
	if !(small.mmax < 260 && big.mmax > 700) || math.Abs(small.d-sfSpacing) > 0.05 || big.d < small.d {
		t.Fatalf("column %v florets (spacing %.2f), big view %v (%.2f)", small.mmax, small.d, big.mmax, big.d)
	}
}

// Enter stays in the picture: the frame keeps its framing (the petals and everything outside
// the disc are untouched), the florets reflow smoothly — no floret moves more than a fraction
// of the spacing in a tick, and the rim stays put — and it is golden again when it ends.
// A second Enter while it runs carries on from the same angle.
func TestSunflowerEnterDetunesInThePicture(t *testing.T) {
	for _, tc := range []struct {
		name string
		an   spaceAnchor
		w, h int
	}{{"gallery", CenteredAnchor(120, 40), 240, 160}, {"column", proseAnchor(184, 2, 42), 368, 176}} {
		st := ambientState{pos: 2500, drift: 40}
		plain := newDotCanvas(tc.w, tc.h)
		(&sunflowerBio{}).draw(plain, tc.an, st, 0)
		g0, prevSeeds := sfPoints(tc.an, tc.w, tc.h, st, 0)
		worst := 0.0
		s := &sunflowerBio{}
		s.send(st, 0)
		for tick := 0; tick <= sfDetuneEnd; tick++ {
			_, e := s.alpha(st)
			g, seeds := sfPoints(tc.an, tc.w, tc.h, st, e)
			for i := range seeds {
				ax, ay := g.dot(seeds[i].x, seeds[i].y)
				bx, by := g.dot(prevSeeds[i].x, prevSeeds[i].y)
				worst = math.Max(worst, math.Hypot(ax-bx, ay-by))
			}
			if d := math.Hypot(seeds[0].x-prevSeeds[0].x, seeds[0].y-prevSeeds[0].y); d > 1e-9 {
				t.Fatalf("%s: the rim floret moved %.3g", tc.name, d)
			}
			prevSeeds = seeds
			c := newDotCanvas(tc.w, tc.h)
			s.draw(c, tc.an, st, 0)
			for y := 0; y < c.h; y++ {
				for x := 0; x < c.w; x++ {
					dx, dy := (float64(x)-g0.cx)/sfAspect, float64(y)-g0.cy
					if math.Hypot(dx, dy) > g0.R+g0.d && c.at(x, y) != plain.at(x, y) {
						t.Fatalf("%s tick %d: the detune changed dot %d,%d outside the disc", tc.name, tick, x, y)
					}
				}
			}
			if tick == sfDetuneEnd {
				for i := range c.ink {
					if c.ink[i] != plain.ink[i] || c.mat[i] != plain.mat[i] {
						t.Fatalf("%s: not golden again after the detune", tc.name)
					}
				}
			}
			s.advance(st, tick)
		}
		t.Logf("%s: the fastest floret moves %.2f dots a tick (spacing %.2f)", tc.name, worst, g0.d)
		if worst > 0.6*g0.d {
			t.Fatalf("%s: a floret jumps %.2f dots in a tick (spacing %.2f)", tc.name, worst, g0.d)
		}
		if s.on {
			t.Fatalf("%s: the detune should be over", tc.name)
		}
	}
	// Enter again, at every point of a detune: the angle carries on within a tick's change.
	step := 0.0
	for a := 1; a < sfDetuneEnd; a++ {
		step = math.Max(step, math.Abs(sfEnvelope(a)-sfEnvelope(a-1)))
	}
	for a := 0; a < sfDetuneEnd; a++ {
		s := &sunflowerBio{on: true, age: a}
		before := sfEnvelope(a)
		s.send(ambientState{}, 0)
		if d := sfEnvelope(s.age) - before; d < -1e-12 || d > step+1e-12 || !s.on {
			t.Fatalf("Enter again at age %d: the angle jumps by %.3f (a tick moves it %.3f)", a, d, step)
		}
	}
	// An Enter the scene wasn't sent (a preview) still shows the detune.
	var fresh sunflowerBio
	if _, e := fresh.alpha(ambientState{event: pixelEventTicks - sfDetuneIn}); e < 0.99 {
		t.Fatalf("preview: detuned %.2f", e)
	}
}

// The scene moves calmly: from one tick to the next, idle or typing flat out (the head still
// growing), only a small share of the lit cells change.
func TestSunflowerMovesCalmlyAndSmoothly(t *testing.T) {
	an := CenteredAnchor(180, 56)
	for _, tc := range []struct {
		name  string
		vel   float64
		pos   float64
		limit float64
	}{{"idle", 0, 2000, 0.05}, {"typing while growing", MaxVel, 300, 0.2}, {"typing grown", MaxVel, 1e5, 0.12}} {
		mo := Motion{Pos: tc.pos, Drift: 50}
		mo.Vel = tc.vel
		mo.Step(SceneSunflower, true)
		prev, _ := mo.Frame(SceneSunflower, 180, 56, an, nil)
		var flips, lit float64
		for k := 0; k < 16; k++ {
			mo.Vel = tc.vel
			mo.Step(SceneSunflower, true)
			cells, _ := mo.Frame(SceneSunflower, 180, 56, an, nil)
			for j := range cells {
				if cells[j].Bits != 0 || prev[j].Bits != 0 {
					lit++
					if cells[j] != prev[j] {
						flips++
					}
				}
			}
			prev = cells
		}
		share := flips / lit
		t.Logf("%s: %.1f%% of lit cells change a tick", tc.name, share*100)
		if share > tc.limit {
			t.Fatalf("%s: %.0f%% of lit cells change every tick", tc.name, share*100)
		}
	}
}

// The readout fits the HUD through growth, typing and every tick of Enter, and says what is
// shown; the toast names Enter.
func TestSunflowerReadoutAndToast(t *testing.T) {
	if !strings.Contains(sunflowerToast, "Enter") || !strings.HasPrefix(sunflowerToast, "✦ sunflower · ") {
		t.Fatalf("toast %q", sunflowerToast)
	}
	s := &sunflowerBio{}
	if r := s.readout(ambientState{}, 0); r != "21 ↺ · 34 ↻ · 137.508°" {
		t.Fatalf("fresh readout %q", r)
	}
	if r := s.readout(ambientState{pos: 1e6}, 0); r != "34 ↻ · 55 ↺ · 137.508°" {
		t.Fatalf("grown readout %q", r)
	}
	if r := s.readout(ambientState{pos: 300, vel: 2}, 0); !strings.HasSuffix(r, "florets · 34/55") && !strings.HasSuffix(r, "florets · 21/34") {
		t.Fatalf("typing readout %q", r)
	}
	var seen []string
	s.send(ambientState{}, 0)
	for tick := 0; tick < sfDetuneEnd; tick++ {
		r := s.readout(ambientState{pos: 2e6}, 0)
		if n := utf8.RuneCountInString(r); n > 28 || n == 0 || strings.Contains(r, "NaN") {
			t.Fatalf("tick %d: readout %q (%d runes)", tick, r, n)
		}
		if len(seen) == 0 || seen[len(seen)-1] != r {
			seen = append(seen, r)
		}
		s.advance(ambientState{}, tick)
	}
	joined := strings.Join(seen, " | ")
	for _, want := range []string{"detuning", "137.65° · 34 spokes", "back to golden"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Enter's readouts never say %q: %s", want, joined)
		}
	}
	for _, mm := range []float64{120, 200, 380, 1000} {
		s := &sunflowerBio{mmax: mm}
		for _, st := range []ambientState{{}, {pos: 1e6}, {pos: 1e6, vel: 3}} {
			if r := s.readout(st, 0); utf8.RuneCountInString(r) > 28 {
				t.Fatalf("readout %q is too long", r)
			}
		}
	}
}

// Frames are quick: the TUI redraws every tick.
func TestSunflowerFrameTimes(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	an := CenteredAnchor(184, 44)
	t0 := time.Now()
	(&sunflowerBio{}).draw(newDotCanvas(368, 176), an, ambientState{}, 0)
	first := time.Since(t0)
	var s sunflowerBio
	const n = 40
	t0 = time.Now()
	for k := 0; k < n; k++ {
		if k == 10 {
			s.send(ambientState{}, 0)
		}
		s.draw(newDotCanvas(368, 176), an, ambientState{pos: float64(k * 200), drift: float64(k), vel: 2}, 0)
		s.advance(ambientState{}, k)
	}
	mean := time.Since(t0) / n
	t.Logf("184×44: first frame %v, mean %v", first, mean) // strict only on request: a busy machine makes this flaky
	if os.Getenv("DXH_SUNFLOWER_STRICT") != "" && (mean > 3*time.Millisecond || first > 30*time.Millisecond) {
		t.Fatalf("too slow: first %v, mean %v", first, mean)
	}
}

func BenchmarkSunflowerFrame(b *testing.B) {
	an := CenteredAnchor(184, 44)
	mo := Motion{Pos: 3000}
	for i := 0; i < b.N; i++ {
		mo.Step(SceneSunflower, true)
		mo.Frame(SceneSunflower, 184, 44, an, nil)
	}
}
