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

// penAll is levels lo … hi of the sun tiling within radius r (tiling units) of the centre.
func penAll(lo, hi int, r float64) *penLevels {
	var g penLevels
	g.build(lo, hi, func(h *penHalf) bool { // the half's bounding box meets the disc's
		x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, p := range [3]pz{h.a, h.b, h.c} {
			x, y := p.float()
			x0, y0, x1, y1 = math.Min(x0, x), math.Min(y0, y), math.Max(x1, x), math.Max(y1, y)
		}
		return x0 < r && y0 < r && x1 > -r && y1 > -r
	})
	return &g
}

func penLen(p, q pz) float64 {
	x0, y0 := p.float()
	x1, y1 := q.float()
	return math.Hypot(x1-x0, y1-y0)
}

func penInside(h penHalf, r float64) bool {
	for _, p := range [3]pz{h.a, h.b, h.c} {
		if x, y := p.float(); math.Hypot(x, y) > r {
			return false
		}
	}
	return true
}

// The arithmetic of Z[ω] is the plane's: ω turns by 36°, φ and 1/φ scale.
func TestPenroseArithmeticIsExact(t *testing.T) {
	phi := (1 + math.Sqrt(5)) / 2
	p := pz{3, -1, 4, 2}
	x, y := p.float()
	for _, tc := range []struct {
		q      pz
		wx, wy float64
	}{
		{p.mulOmega(), x*math.Cos(math.Pi/5) - y*math.Sin(math.Pi/5), x*math.Sin(math.Pi/5) + y*math.Cos(math.Pi/5)},
		{p.mulPhi(), x * phi, y * phi},
		{p.divPhi(), x / phi, y / phi},
	} {
		qx, qy := tc.q.float()
		if math.Hypot(qx-tc.wx, qy-tc.wy) > 1e-12 {
			t.Fatalf("got %.15f,%.15f want %.15f,%.15f", qx, qy, tc.wx, tc.wy)
		}
	}
	// ω has order 10, and φ·(1/φ) = 1 exactly.
	q := p
	for i := 0; i < 10; i++ {
		q = q.mulOmega()
	}
	if q != p || p.mulPhi().divPhi() != p {
		t.Fatalf("ω¹⁰ = %v, φ/φ = %v, want %v", q, p.mulPhi().divPhi(), p)
	}
}

// Every half-tile is the triangle it should be — golden triangle (36°, 72°, 72°, legs φ, base
// 1) or gnomon (36°, 36°, 108°, legs 1, base φ) at its level's scale — and every half
// inside the patch has its mirror half across its axis, so they pair into whole kites and
// darts; no vertex lands inside another tile's edge; and kites outnumber darts by φ.
func TestPenroseDeflationMakesKitesAndDarts(t *testing.T) {
	phi := (1 + math.Sqrt(5)) / 2
	g := penAll(-2, 3, 9)
	for lvl := -2; lvl <= 3; lvl++ {
		hs := g.at(lvl)
		unit := math.Pow(phi, -float64(lvl))
		type key struct {
			dart bool
			a, c pz
		}
		halves := map[key]int{}
		for _, h := range hs {
			halves[key{h.dart, h.a, h.c}]++
			ab, bc, ac := penLen(h.a, h.b)/unit, penLen(h.b, h.c)/unit, penLen(h.a, h.c)/unit
			want := [3]float64{phi, 1, phi} // kite: long edge, short edge, axis
			if h.dart {
				want = [3]float64{phi, 1, 1}
			}
			if math.Abs(ab-want[0]) > 1e-9 || math.Abs(bc-want[1]) > 1e-9 || math.Abs(ac-want[2]) > 1e-9 {
				t.Fatalf("level %d: half %+v has edges %.6f %.6f %.6f, want %v", lvl, h, ab, bc, ac, want)
			}
			// The angle at a: 36° in both (half the kite's 72° head, half the dart's 72° tip).
			ax, ay := h.a.float()
			bx, by := h.b.float()
			cx, cy := h.c.float()
			ang := math.Abs(math.Atan2((bx-ax)*(cy-ay)-(by-ay)*(cx-ax), (bx-ax)*(cx-ax)+(by-ay)*(cy-ay))) * 180 / math.Pi
			if math.Abs(ang-36) > 1e-9 {
				t.Fatalf("level %d: angle at a is %.6f°", lvl, ang)
			}
		}
		kites, darts := 0, 0
		for _, h := range hs {
			if !penInside(h, 6) {
				continue
			}
			if halves[key{h.dart, h.a, h.c}] != 2 {
				t.Fatalf("level %d: half %+v has no mirror half", lvl, h)
			}
			if h.dart {
				darts++
			} else {
				kites++
			}
		}
		if lvl >= 0 {
			verts := map[pz]bool{}
			for _, h := range hs {
				verts[h.a], verts[h.b], verts[h.c] = true, true, true
			}
			var vs []pz
			for v := range verts {
				vs = append(vs, v)
			}
			sort.Slice(vs, func(i, j int) bool { return vs[i].less(vs[j]) })
			for _, h := range hs {
				if !penInside(h, 4) {
					continue
				}
				for _, e := range [3][2]pz{{h.a, h.b}, {h.b, h.c}, {h.a, h.c}} {
					px, py := e[0].float()
					qx, qy := e[1].float()
					dx, dy := qx-px, qy-py
					for _, v := range vs {
						vx, vy := v.float()
						s := ((vx-px)*dx + (vy-py)*dy) / (dx*dx + dy*dy)
						if s > 1e-9 && s < 1-1e-9 && math.Abs((vx-px)*dy-(vy-py)*dx) < 1e-9 {
							t.Fatalf("level %d: vertex %v lies inside edge %v–%v", lvl, v, e[0], e[1])
						}
					}
				}
			}
		}
		t.Logf("level %d: %d halves, within r=6 %d kite and %d dart halves", lvl, len(hs), kites, darts)
	}
}

// Deflating twice is the same tiling again, φ² smaller and turned 36°: the infinite sun is
// self-similar, so the zoom loops. Checked half for half (labels included) over a patch.
func TestPenroseTwoDeflationsAreTheSunAgain(t *testing.T) {
	g := penAll(0, 4, 7)
	type key struct {
		dart    bool
		a, b, c pz
	}
	for _, n := range []int{0, 1, 2} {
		want := map[key]bool{}
		for _, h := range g.at(n) {
			if penInside(h, 5) {
				want[key{h.dart, h.a, h.b, h.c}] = true
			}
		}
		got := map[key]bool{}
		for _, h := range g.at(n + 2) {
			m := func(p pz) pz { return p.mulPhi().mulPhi().mulOmega() }
			h = penHalf{h.dart, m(h.a), m(h.b), m(h.c)}
			if penInside(h, 5) {
				got[key{h.dart, h.a, h.b, h.c}] = true
			}
		}
		if len(want) < 50 || len(got) != len(want) {
			t.Fatalf("level %d: %d halves vs %d", n, len(want), len(got))
		}
		for k := range want {
			if !got[k] {
				t.Fatalf("level %d: half %+v is missing two deflations on", n, k)
			}
		}
	}
	// And four deflations are the same tiling without the turn: the sun, φ⁴ smaller.
	for _, h := range g.at(0) {
		if !penInside(h, 3) {
			continue
		}
		found := false
		for _, k := range g.at(4) {
			m := func(p pz) pz { return p.mulPhi().mulPhi().mulPhi().mulPhi() }
			if k.dart == h.dart && m(k.a) == h.a && m(k.b) == h.b && m(k.c) == h.c {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("half %+v is missing four deflations on", h)
		}
	}
}

// penColumn is the TUI's open column at 184×44, below the Sessions box and tip card, as the
// TUI places it (internal/tui's spaceAnchorFor): the scene's main view.
func penColumn() spaceAnchor { return NewAnchor(298, 96, 63.65, 40, 152, 8, 152) }

// penState is the zoom at loop position u (0 … 4 generations) with nothing typed.
func penState(u float64) ambientState {
	return ambientState{drift: wrapModF(u-penOpen, penLoop) * penIdleLevel}
}

// TestPenroseStripPNG renders the zoom for looking at:
//
//	DXH_BIO_STRIP=/tmp/math-penrose go test ./internal/pixel -run TestPenroseStripPNG
//
// a whole loop in the gallery (120×40) and its seam, a hand-over close up, the TUI's column
// (184×44 beside the prose) and the narrow fallback (100×30), Enter frame by frame, and a
// 3× crop.
func TestPenroseStripPNG(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir>")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	frame := func(cols, rows int, an spaceAnchor, st ambientState) *image.RGBA {
		c := newDotCanvas(cols*2, rows*4)
		(&penroseBio{}).draw(c, an, st, 0)
		return canvasPNG(c)
	}
	gallery := CenteredAnchor(120, 40)
	var loop []*image.RGBA
	for k := 0; k < 16; k++ {
		loop = append(loop, frame(120, 40, gallery, penState(float64(k)/4)))
	}
	writePNG(t, dir+"/penrose_loop.png", mbGrid(loop, 4))
	writePNG(t, dir+"/penrose_loop_a.png", mbGrid(loop[:4], 2))
	var hand []*image.RGBA
	for _, u := range []float64{0.4, 0.5, 0.6, 0.7, 0.8, 0.9, 0.96, 1.0} {
		hand = append(hand, frame(120, 40, gallery, penState(u)))
	}
	writePNG(t, dir+"/penrose_handover.png", mbGrid(hand, 4))
	var seam []*image.RGBA
	for _, u := range []float64{3.9, 3.97, 3.999, 0, 0.03} {
		seam = append(seam, frame(120, 40, gallery, penState(u)))
	}
	writePNG(t, dir+"/penrose_seam.png", mbGrid(seam, 5))
	// The TUI's open column at 184×44 below the Sessions box and tip card (as the TUI places
	// it), and the full-height column when they're gone.
	column := penColumn()
	tall := proseAnchor(184, 2, 42)
	var tl []*image.RGBA
	for _, u := range []float64{0.12, 1.3} {
		tl = append(tl, mbCropScale(frame(184, 44, tall, penState(u)), image.Rect(113*8, 0, 184*8, 44*16), 1))
	}
	writePNG(t, dir+"/penrose_column_tall.png", mbGrid(tl, 2))
	var t160 []*image.RGBA
	for _, u := range []float64{0.12, 1.3} {
		t160 = append(t160, mbCropScale(frame(160, 40, NewAnchor(270, 88, 44.65, 40, 136, 8, 136), penState(u)), image.Rect(108*8, 0, 160*8, 40*16), 1))
	}
	writePNG(t, dir+"/penrose_column_160.png", mbGrid(t160, 2))
	// The hand-over's fine half in the column: f ≈ 0.6 … 0.9, then the next generation.
	var fine []*image.RGBA
	for _, u := range []float64{0.6, 0.75, 0.9, 1.05} {
		fine = append(fine, mbCropScale(frame(184, 44, penColumn(), penState(u)), image.Rect(113*8, 8*16, 184*8, 40*16), 1))
	}
	writePNG(t, dir+"/penrose_column_fine.png", mbGrid(fine, 4))
	narrow := proseAnchor(100, 2, 28)
	var tui, cols []*image.RGBA
	for _, u := range []float64{0.12, 0.7, 1.3, 2.6} {
		tui = append(tui, frame(184, 44, column, penState(u)))
	}
	writePNG(t, dir+"/penrose_column.png", mbGrid(tui, 2))
	for k := 0; k < 8; k++ {
		img := frame(184, 44, column, penState(float64(k)/2))
		cols = append(cols, mbCropScale(img, image.Rect(113*8, 0, 184*8, 44*16), 1))
	}
	writePNG(t, dir+"/penrose_column_loop.png", mbGrid(cols, 4))
	var nar []*image.RGBA
	for _, u := range []float64{0.12, 0.7, 1.5, 3.2} {
		nar = append(nar, frame(100, 30, narrow, penState(u)))
	}
	writePNG(t, dir+"/penrose_narrow.png", mbGrid(nar, 2))
	for _, sz := range []struct {
		name       string
		cols, rows int
		an         spaceAnchor
		crop       image.Rectangle
	}{
		{"gallery", 120, 40, gallery, image.Rectangle{}},
		{"column", 184, 44, column, image.Rect(113*8, 0, 184*8, 44*16)},
	} {
		for _, u := range []float64{0.2, 0.75} {
			var shots []*image.RGBA
			for _, age := range []int{-1, 1, 3, 5, 7, 9, 11, 13, 16} {
				st := penState(u)
				if age >= 0 {
					st.event = pixelEventTicks - age
				}
				img := frame(sz.cols, sz.rows, sz.an, st)
				if !sz.crop.Empty() {
					img = mbCropScale(img, sz.crop, 1)
				}
				shots = append(shots, img)
			}
			writePNG(t, fmt.Sprintf("%s/penrose_enter_%s_%.2f.png", dir, sz.name, u), mbGrid(shots, 3))
		}
	}
	writePNG(t, dir+"/penrose_one.png", frame(120, 40, gallery, penState(0.3)))
	writePNG(t, dir+"/penrose_one_column.png", mbCropScale(frame(184, 44, column, penState(0.3)), image.Rect(113*8, 0, 184*8, 44*16), 1))
	var ec []*image.RGBA
	for _, age := range []int{3, 5, 7} {
		st := penState(0.2)
		st.event = pixelEventTicks - age
		ec = append(ec, mbCropScale(frame(120, 40, gallery, st), image.Rect(240, 80, 720, 560), 2))
	}
	writePNG(t, dir+"/penrose_enter_crop.png", mbGrid(ec, 3))
	big := frame(120, 40, gallery, penState(0.3))
	writePNG(t, dir+"/penrose_crop.png", mbCropScale(big, image.Rect(320, 160, 640, 480), 3))
}

// penConj is p reflected in the real axis (ω ↦ ω⁻¹ = ω⁹).
func penConj(p pz) pz {
	var out pz
	w := pz{1, 0, 0, 0}
	var pows [10]pz
	for k := range pows {
		pows[k] = w
		w = w.mulOmega()
	}
	for i := range p {
		q := pows[(10-i)%10]
		for j := range q {
			out[j] += p[i] * q[j]
		}
	}
	return out
}

// The matching rule: every arc ends where it leaves its tile, at a golden-ratio point of an
// edge or the axis, and there it meets exactly one other arc of its own colour, so the
// arcs join into smooth curves. (On the axis the gold and teal arcs of a tile touch: the
// head arc reaches 1 along the axis, φ long, and the tail arc 1/φ back from the tail.) Round the sun the gold arcs close into a circle of ten
// 36° arcs, radius 1.
func TestPenroseArcsJoinIntoCurves(t *testing.T) {
	for _, lvl := range []int{0, 1, 3} {
		g := penAll(lvl, lvl, 8)
		type end struct {
			p    pz
			teal bool
		}
		type spot struct {
			p    pz
			teal bool
		}
		ends := map[spot]int{}
		var inner []end
		for _, h := range g.at(lvl) {
			gold, teal := penArcs(&h)
			for k, a := range [2][3]pz{gold, teal} {
				// The arc is a true circular arc: both ends equidistant from its centre.
				if math.Abs(penLen(a[0], a[1])-penLen(a[0], a[2])) > 1e-9 {
					t.Fatalf("level %d: arc %v is no circle", lvl, a)
				}
				for _, e := range a[1:] {
					ends[spot{e, k == 1}]++
					if penInside(h, 6) {
						inner = append(inner, end{e, k == 1})
					}
				}
			}
		}
		for _, e := range inner {
			if n := ends[spot{e.p, e.teal}]; n != 2 {
				t.Fatalf("level %d: arc end %v (teal %v) is shared by %d arcs of its colour", lvl, e.p, e.teal, n)
			}
		}
		t.Logf("level %d: %d arc ends checked", lvl, len(inner))
	}
	// The circle round the sun: the gold arcs of its ten kite halves, radius 1 (in short
	// edges), 36° each.
	var cv penCurves
	v := &penView{w: 1000, h: 1000, cx: 500, cy: 500, age: 0, e0: 10, unit: 10}
	for i := range penBasis {
		v.bx[i], v.by[i] = 10*penBasis[i][0], -10*penBasis[i][1]
	}
	hs := penAll(0, 0, 3).at(0)
	cv.build(v, hs, 10)
	var ring []int
	for i, h := range hs {
		if !h.dart && h.a == (pz{}) {
			ring = append(ring, 2*i)
		}
	}
	if len(ring) != 10 {
		t.Fatalf("the sun has %d kite halves, want 10", len(ring))
	}
	// Follow the curve from one of them: ten arcs and it closes, 2π long.
	total, key, steps := 0.0, int32(ring[0]*2), 0
	for {
		a, e := key/2, key%2
		total += cv.length[a]
		steps++
		key = cv.link[a][1-e]
		if key < 0 || steps > 20 {
			t.Fatalf("the circle round the sun is open after %d arcs", steps)
		}
		if key/2 == int32(ring[0]) {
			break
		}
	}
	if steps != 10 || math.Abs(total-2*math.Pi*10) > 1e-9 {
		t.Fatalf("the circle round the sun is %d arcs, %.4f dots long, want 10 and 2π·10", steps, total)
	}
}

// Substitution: a kite deflates into kites and darts in Fibonacci numbers, so kites : darts
// → φ. Counted from actual deflations of one kite (whole tiles, two halves each), then in
// the infinite sun tiling over a large disc.
func TestPenroseKitesToDartsTendsToPhi(t *testing.T) {
	phi := (1 + math.Sqrt(5)) / 2
	r := penPow(1)
	hs := []penHalf{{false, pz{}, r, r.mulOmega()}, {false, pz{}, r.mulOmega().mulOmega(), r.mulOmega()}}
	fib := []int{1, 1} // F(1), F(2), …
	for len(fib) < 30 {
		fib = append(fib, fib[len(fib)-1]+fib[len(fib)-2])
	}
	for n := 1; n <= 12; n++ {
		var next []penHalf
		for _, h := range hs {
			next = h.deflate(next)
		}
		hs = next
		k, d := 0, 0
		for _, h := range hs {
			if h.dart {
				d++
			} else {
				k++
			}
		}
		// Two kite halves → 2·F(2n+1) kite halves and 2·F(2n) dart halves: halves go
		// K ← 2K + D, D ← K + D, the matrix [[2 1] [1 1]].
		if k != 2*fib[2*n] || d != 2*fib[2*n-1] {
			t.Fatalf("after %d deflations: %d kite and %d dart halves, want %d and %d", n, k, d, 2*fib[2*n], 2*fib[2*n-1])
		}
		if n == 12 && math.Abs(float64(k)/float64(d)-phi) > 1e-6 {
			t.Fatalf("kites : darts = %.8f, want φ", float64(k)/float64(d))
		}
	}
	g := penAll(5, 5, 40)
	k, d := 0, 0
	for _, h := range g.at(5) {
		if penInside(h, 30) {
			if h.dart {
				d++
			} else {
				k++
			}
		}
	}
	if ratio := float64(k) / float64(d); math.Abs(ratio-phi) > 0.02 {
		t.Fatalf("in a disc of the sun tiling: %d kites to %d darts = %.4f, want ≈ φ", k/2, d/2, ratio)
	} else {
		t.Logf("in a disc of the sun tiling: %d kites to %d darts = %.4f (φ = %.4f)", k/2, d/2, ratio, phi)
	}
}

// Five-fold symmetry about the sun's centre, and a mirror — and no translation symmetry:
// shifting the tiling by any vector between two of its vertices (up to a few tiles long)
// never maps it onto itself.
func TestPenroseSymmetryAndAperiodicity(t *testing.T) {
	g := penAll(2, 2, 10)
	type key struct {
		dart    bool
		a, b, c pz
	}
	set := map[key]bool{}
	for _, h := range g.at(2) {
		set[key{h.dart, h.a, h.b, h.c}] = true
	}
	for _, h := range g.at(2) {
		if !penInside(h, 6) {
			continue
		}
		rot := func(p pz) pz { return p.mulOmega().mulOmega() }
		if !set[key{h.dart, rot(h.a), rot(h.b), rot(h.c)}] {
			t.Fatalf("half %+v turned 72° isn't in the tiling", h)
		}
		if !set[key{h.dart, penConj(h.a), penConj(h.b), penConj(h.c)}] {
			t.Fatalf("half %+v mirrored isn't in the tiling", h)
		}
	}
	// Its centre: level 2 is the sun again (ten kite halves with their heads there), level
	// 1 the star (ten dart halves with their tips there).
	for lvl, dart := range map[int]bool{1: true, 2: false} {
		n := 0
		for _, h := range penAll(lvl, lvl, 2).at(lvl) {
			if h.a == (pz{}) {
				if h.dart != dart {
					t.Fatalf("level %d: a %v half at the centre", lvl, h.dart)
				}
				n++
			}
		}
		if n != 10 {
			t.Fatalf("level %d: %d halves meet at the centre, want 10", lvl, n)
		}
	}
	// Turned 36° it is not the same tiling (the sun turned 36° is the sun upside down).
	missing := 0
	for _, h := range g.at(2) {
		if penInside(h, 6) && !set[key{h.dart, h.a.mulOmega(), h.b.mulOmega(), h.c.mulOmega()}] {
			missing++
		}
	}
	if missing == 0 {
		t.Fatalf("the tiling is symmetric under a 36° turn too")
	}
	// Vertices, and translations between them.
	verts := map[pz]bool{}
	var vs []pz
	for _, h := range g.at(2) {
		for _, p := range [3]pz{h.a, h.b, h.c} {
			if !verts[p] {
				verts[p] = true
				vs = append(vs, p)
			}
		}
	}
	sort.Slice(vs, func(i, j int) bool { return vs[i].less(vs[j]) })
	var near []pz
	for _, p := range vs {
		if x, y := p.float(); math.Hypot(x, y) < 3 {
			near = append(near, p)
		}
	}
	tried := 0
	for _, p := range vs {
		x, y := p.float()
		if math.Hypot(x, y) > 4 || p == (pz{}) {
			continue
		}
		tried++
		all := true
		for _, q := range near {
			if !verts[q.add(p)] {
				all = false
				break
			}
		}
		if all {
			t.Fatalf("shifting by %v maps the patch onto itself", p)
		}
	}
	t.Logf("%d translations tried, none a symmetry", tried)
}

// The tiling diffracts like Shechtman's quasicrystal: its vertices (as point scatterers)
// give a sharp Bragg peak — an intensity growing with the square of the number of
// scatterers — and the same peak in ten directions 36° apart.
func TestPenroseDiffractionIsTenFold(t *testing.T) {
	g := penAll(0, 0, 22)
	var pts [][2]float64
	seen := map[pz]bool{}
	for _, h := range g.at(0) {
		for _, p := range [3]pz{h.a, h.b, h.c} {
			if x, y := p.float(); !seen[p] && math.Hypot(x, y) < 20 {
				seen[p] = true
				pts = append(pts, [2]float64{x, y})
			}
		}
	}
	amp := func(pts [][2]float64, k, ang float64) float64 {
		kx, ky := k*math.Cos(ang), k*math.Sin(ang)
		var re, im float64
		for _, p := range pts {
			s, c := math.Sincos(kx*p[0] + ky*p[1])
			re, im = re+c, im+s
		}
		return math.Hypot(re, im) / float64(len(pts))
	}
	// The strongest peak along the two kinds of symmetry axis, away from the origin.
	bestK, bestAng, best := 0.0, 0.0, 0.0
	for _, ang := range []float64{0, math.Pi / 10} {
		for k := 2.0; k < 14; k += 0.01 {
			if a := amp(pts, k, ang); a > best {
				bestK, bestAng, best = k, ang, a
			}
		}
	}
	// A Bragg peak: its amplitude per scatterer holds up as the patch grows (diffuse
	// scattering would fall like 1/√N; for this many points that is about 0.02).
	var half [][2]float64
	for _, p := range pts {
		if math.Hypot(p[0], p[1]) < 10 {
			half = append(half, p)
		}
	}
	if small := amp(half, bestK, bestAng); best < 0.2 || math.Abs(small-best) > 0.25*best {
		t.Fatalf("no Bragg peak: %.3f per scatterer over %d points, %.3f over %d", best, len(pts), small, len(half))
	}
	for j := 1; j < 10; j++ {
		if a := amp(pts, bestK, bestAng+float64(j)*math.Pi/5); math.Abs(a-best) > 0.02 {
			t.Fatalf("the peak turned %d×36° has %.3f, want %.3f", j, a, best)
		}
	}
	t.Logf("%d scatterers: a Bragg peak at |k| = %.3f (%.0f°) with %.2f of the full amplitude, the same in ten directions", len(pts), bestK, bestAng*180/math.Pi, best)
}

// The picture repeats exactly after four generations: the last frame of the loop is the
// first, and the zoom never jumps on the way round (nor where one generation hands over to
// the next).
func TestPenroseLoopsSeamlessly(t *testing.T) {
	for _, sz := range []struct {
		an   spaceAnchor
		w, h int
	}{{CenteredAnchor(120, 40), 240, 160}, {proseAnchor(184, 2, 42), 368, 176}, {penColumn(), 368, 176}} {
		draw := func(st ambientState) *dotCanvas {
			c := newDotCanvas(sz.w, sz.h)
			(&penroseBio{}).draw(c, sz.an, st, 0)
			return c
		}
		for _, u := range []float64{1, 2, 3, penLoop} {
			a, b := draw(penState(u-1e-6)), draw(penState(wrapModF(u, penLoop)))
			changed, lit := 0, 0
			for i := range a.ink {
				if a.ink[i] != 0 || b.ink[i] != 0 {
					lit++
					if a.ink[i] != b.ink[i] {
						changed++
					}
				}
			}
			if share := float64(changed) / float64(lit); share > 0.03 {
				t.Fatalf("%d×%d u=%.0f: %.1f%% of lit dots jump", sz.w, sz.h, u, share*100)
			}
		}
	}
}

// Drawing is a pure function of the state.
func TestPenroseDrawIsPure(t *testing.T) {
	an := CenteredAnchor(184, 44)
	for _, u := range []float64{0.1, 0.7, 2.95} {
		for _, ev := range []int{0, 9} {
			st := penState(u)
			st.event = ev
			var s penroseBio
			a, b, c := newDotCanvas(368, 176), newDotCanvas(368, 176), newDotCanvas(368, 176)
			s.draw(a, an, st, 0)
			s.draw(b, an, st, 0)
			(&penroseBio{}).draw(c, an, st, 0)
			for i := range a.ink {
				if a.ink[i] != b.ink[i] || a.mat[i] != b.mat[i] || a.ink[i] != c.ink[i] || a.mat[i] != c.mat[i] {
					t.Fatalf("u=%.2f event %d: frames differ at dot %d", u, ev, i)
				}
			}
		}
	}
}

// The zoom moves calmly: from one tick to the next, idle or typing flat out (through a
// hand-over), only a modest share of the lit cells change brightness, and at rest only a
// modest share even shift a dot — the slow crawl of lines, no shimmer.
func TestPenroseMovesCalmlyAndSmoothly(t *testing.T) {
	for _, view := range []struct {
		name string
		an   spaceAnchor
		w, h int
	}{{"gallery", CenteredAnchor(180, 56), 180, 56}, {"column", penColumn(), 184, 44}} {
		an, w, h := view.an, view.w, view.h
		for _, tc := range []struct {
			name  string
			vel   float64
			start float64
			limit float64
		}{{"idle", 0, 0.2, 0.05}, {"idle, hand-over", 0, 0.6, 0.06}, {"typing", MaxVel, 0.1, 0.25}, {"typing, hand-over", MaxVel, 0.55, 0.3}} {
			mo := Motion{Drift: penState(tc.start).drift}
			mo.Vel = tc.vel
			mo.Step(ScenePenrose, true)
			prev, _ := mo.Frame(ScenePenrose, w, h, an, nil)
			var flips, moved, lit float64
			for k := 0; k < 16; k++ {
				mo.Vel = tc.vel
				mo.Step(ScenePenrose, true)
				cells, _ := mo.Frame(ScenePenrose, w, h, an, nil)
				for j := range cells {
					if cells[j].Bits != 0 || prev[j].Bits != 0 {
						lit++
						if cells[j].Ink != prev[j].Ink {
							flips++
						}
						if cells[j].Bits != prev[j].Bits {
							moved++
						}
					}
				}
				prev = cells
			}
			share := flips / lit
			t.Logf("%s, %s: %.1f%% of lit cells change brightness a tick (%.1f%% shift a dot)", view.name, tc.name, share*100, moved/lit*100)
			if share > tc.limit || (tc.vel == 0 && moved/lit > 0.12) {
				t.Fatalf("%s, %s: %.0f%% of lit cells change brightness (%.0f%% their dots) every tick", view.name, tc.name, share*100, moved/lit*100)
			}
		}
	}
}

// The readout fits the HUD (depth in powers of φ, however long the clock) and names
// Enter's light; the toast names Enter.
func TestPenroseReadoutAndToast(t *testing.T) {
	if !strings.Contains(penroseToast, "Enter") || !strings.HasPrefix(penroseToast, "✦ penrose · ") {
		t.Fatalf("toast %q", penroseToast)
	}
	var s penroseBio
	for _, st := range []ambientState{penState(0), penState(2.5), {pos: 4e5}, {pos: 3e9, drift: 1e8}} {
		r := s.readout(st, 0)
		if n := utf8.RuneCountInString(r); n > 28 || !strings.HasPrefix(r, "×φ^") || strings.Contains(r, "NaN") {
			t.Fatalf("readout %q (%d runes)", r, n)
		}
		st.event = 5
		if r := s.readout(st, 0); utf8.RuneCountInString(r) > 28 || r != "arcs join: rings and worms" {
			t.Fatalf("readout during Enter: %q", r)
		}
	}
	if got := s.readout(ambientState{pos: penTypeLevel * 7}, 0); got != "×φ^7.1 · kites:darts → φ" {
		t.Fatalf("readout %q", got)
	}
}

// Enter lights the matching arcs in the picture as it is: only the arcs change (the
// tiles, their outlines and the framing stay put), the light spreads outwards from the
// centre tick by tick, no tick is a flash, and it leaves no trace.
func TestPenroseEnterLightsTheArcs(t *testing.T) {
	for k, seed := range varietySeeds {
		t.Run(fmt.Sprintf("seed %x", seed), func(t *testing.T) { testPenroseEnter(t, seed, float64(3*k)) })
	}
}

// testPenroseEnter checks Enter at one showing's seed, fired typed distance at (variety
// moves where its light sets out, per Enter: it spreads out from there).
func testPenroseEnter(t *testing.T, seed uint32, at float64) {
	t.Helper()
	state := func(u float64) ambientState {
		st := penState(u)
		st.seed, st.pos, st.eventPos = seed, at, at
		st.drift -= at / penTypeLevel * penIdleLevel
		return st
	}
	for _, tc := range []struct {
		name string
		an   spaceAnchor
		w, h int
	}{{"gallery", CenteredAnchor(120, 40), 240, 160}, {"tall column", proseAnchor(184, 2, 42), 368, 176}, {"column", penColumn(), 368, 176}} {
		for _, u := range []float64{0.2, 0.7, 3.1} {
			var s penroseBio
			plain := newDotCanvas(tc.w, tc.h)
			s.draw(plain, tc.an, state(u), 0)
			fired := state(u)
			fired.event = pixelEventTicks
			v := newPenView(plain, tc.an, fired)
			first := make([]int, tc.w*tc.h) // the tick each dot first lit up (0: never)
			var prev *dotCanvas
			peak := 0
			for age := 0; age < pixelEventTicks; age++ {
				st := state(u)
				st.event = pixelEventTicks - age
				c := newDotCanvas(tc.w, tc.h)
				s.draw(c, tc.an, st, 0)
				heads := 0
				for y := 0; y < tc.h; y++ {
					for x := 0; x < tc.w; x++ {
						i := y*tc.w + x
						if c.ink[i] == plain.ink[i] && c.mat[i] == plain.mat[i] {
							continue
						}
						if plain.ink[i] != inkHero || c.ink[i] != inkLight {
							t.Fatalf("%s u=%.1f age %d: dot %d,%d changed from ink %d to %d — not an arc lighting up", tc.name, u, age, x, y, plain.ink[i], c.ink[i])
						}
						if c.mat[i] == matPenTrace {
							heads++
						}
						if first[i] == 0 {
							first[i] = age + 1
						}
					}
				}
				peak = max(peak, heads)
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
					if share := float64(flips) / float64(n); share > 0.2 {
						t.Fatalf("%s u=%.1f age %d: %.0f%% of lit dots change in a tick — a flash", tc.name, u, age, share*100)
					}
				}
				prev = c
			}
			if peak < 100 {
				t.Fatalf("%s u=%.1f: the light is barely visible (%d dots at its brightest)", tc.name, u, peak)
			}
			// It spreads out from the centre: the further out a dot, the later the light
			// reaches it (on average over rings 25 dots wide).
			var sum, n [5]float64
			for i, a := range first {
				if a > 0 {
					if b := int(v.lightR(i%tc.w, i/tc.w) / 25); b < len(sum) {
						sum[b] += float64(a)
						n[b]++
					}
				}
			}
			prevT := 0.0
			for b := range sum {
				if n[b] < 20 {
					continue
				}
				if m := sum[b] / n[b]; m <= prevT {
					t.Fatalf("%s u=%.1f: the light reaches %d–%d dots out at tick %.1f, no later than nearer in (%.1f)", tc.name, u, b*25, b*25+25, m, prevT)
				} else {
					prevT = m
				}
			}
			after := newDotCanvas(tc.w, tc.h)
			s.draw(after, tc.an, state(u), 0)
			for i := range after.ink {
				if after.ink[i] != plain.ink[i] || after.mat[i] != plain.mat[i] {
					t.Fatalf("%s u=%.1f: the light left a trace", tc.name, u)
				}
			}
		}
	}
}

// Enter as it really comes: from Motion.Send, with its surge of speed carrying the zoom on
// while the light runs. The light adds only a little to what the surge itself changes —
// a gentle ping, even as a hand-over sets out.
func TestPenroseEnterThroughMotionIsGentle(t *testing.T) {
	an := penColumn()
	run := func(start float64, enter bool) float64 {
		mo := Motion{Drift: penState(start).drift}
		mo.Step(ScenePenrose, true)
		prev, _ := mo.Frame(ScenePenrose, 184, 44, an, nil)
		if enter {
			mo.Send(ScenePenrose, true)
		} else {
			mo.Vel = pixelSendBoost // the same surge, without the light
		}
		worst := 0.0
		for k := 0; k < pixelEventTicks+2; k++ {
			mo.Step(ScenePenrose, true)
			cells, _ := mo.Frame(ScenePenrose, 184, 44, an, nil)
			flips, lit := 0, 0
			for j := range cells {
				if cells[j].Bits != 0 || prev[j].Bits != 0 {
					lit++
					if cells[j].Ink != prev[j].Ink {
						flips++
					}
				}
			}
			worst = math.Max(worst, float64(flips)/float64(lit))
			prev = cells
		}
		return worst
	}
	for _, start := range []float64{0.2, 0.44, 2.9} {
		with, without := run(start, true), run(start, false)
		t.Logf("u=%.2f: at most %.1f%% of lit cells change brightness a tick (%.1f%% from the surge alone)", start, with*100, without*100)
		if with > 0.4 || with-without > 0.12 {
			t.Fatalf("u=%.2f: Enter changes %.0f%% of lit cells in a tick (the surge alone %.0f%%) — a flash", start, with*100, without*100)
		}
	}
}

// Every frame is quick enough to draw on every tick at the largest canvas.
func TestPenroseFrameTimes(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	for _, view := range []struct {
		name string
		an   spaceAnchor
	}{{"full screen", CenteredAnchor(184, 44)}, {"column", penColumn()}} {
		an := view.an
		t0 := time.Now()
		(&penroseBio{}).draw(newDotCanvas(368, 176), an, ambientState{}, 0)
		first := time.Since(t0)
		var s penroseBio
		var worst, sum time.Duration
		const n = 80
		for k := 0; k < n; k++ {
			st := penState(float64(k) * penLoop / n)
			if k%5 == 0 {
				st.event = pixelEventTicks - k%pixelEventTicks
			}
			c := newDotCanvas(368, 176)
			t0 := time.Now()
			s.draw(c, an, st, 0)
			d := time.Since(t0)
			sum += d
			worst = max(worst, d)
		}
		t.Logf("184×44 %s: first frame %v, mean %v, worst %v", view.name, first, sum/n, worst)
		if os.Getenv("DXH_PENROSE_STRICT") != "" && (worst > 6*time.Millisecond || first > 30*time.Millisecond) {
			t.Fatalf("%s: worst frame %v, first %v", view.name, worst, first)
		}
	}
}

// TestPenroseLongReplay writes a long replay — typing in bursts across a whole loop of the
// zoom (four generations) and its seam, Enter now and then — to compare the wasm build
// with native byte for byte (the shared replay is only 70 ticks):
//
//	DXH_PENROSE_REPLAY=/tmp/pen-native.bin go test ./internal/pixel -run TestPenroseLongReplay
//
// and the same script through pixel.wasm with web/pixel/pixel-core.js's engine (as
// web/pixel/check.mjs does for the shared replay): engine.start('penrose', cols, rows) per
// size, the same 2,400 ticks (key(false), key(s%7==0) on s%40<30; send() on s%331==100;
// step()), and frame() plus status() every 4th tick.
func TestPenroseLongReplay(t *testing.T) {
	path := os.Getenv("DXH_PENROSE_REPLAY")
	if path == "" {
		t.Skip("set DXH_PENROSE_REPLAY=<file>")
	}
	var b []byte
	loops := 0.0
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 2400; s++ {
			if s%40 < 30 {
				mo.Key(false)
				mo.Key(s%7 == 0)
			}
			if s%331 == 100 {
				mo.Send(ScenePenrose, true)
			}
			mo.Step(ScenePenrose, true)
			if s%4 != 0 {
				continue
			}
			cells, _ := mo.Frame(ScenePenrose, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(ScenePenrose, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
		loops = (penDepth(mo.state(ScenePenrose)) - penOpen) / penLoop
	}
	if loops < 1 {
		t.Fatalf("the replay covers only %.2f loops of the zoom", loops)
	}
	t.Logf("%.2f loops of the zoom per size", loops)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
