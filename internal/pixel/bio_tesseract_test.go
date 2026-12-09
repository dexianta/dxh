package pixel

import (
	"image"
	"math"
	"os"
	"strconv"
	"testing"
)

func tessShot(sz dnaShotSize, s *tesseractBio, st ambientState) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	s.draw(c, sz.an, st, 0)
	return dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestTesseractStrip renders the tesseract scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/math-tesseract go test ./internal/pixel -run TestTesseractStrip
//
// each polytope at rest and zoomed crops, the tesseract at rest (the icon), turning inside out
// frame by frame over a half turn in the xw plane, spinning under typing, and Enter's morph
// from each polytope to the next, at gallery size, in the TUI's right-hand column, and on a
// narrow terminal.
func TestTesseractStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range dnaShotSizes() {
		per := 3
		if sz.name == "column" {
			per = 6
		}
		var all []*image.RGBA
		for k := 0; k < tessTour; k++ {
			s := tesseractBio{at: k}
			img := tessShot(sz, &s, ambientState{pos: 0, drift: 6})
			all = append(all, img)
			if k == tessT8 || k == tessT120 || k == tessT600 {
				b := img.Bounds()
				zoom := dnaCropCells(img, b.Dx()/8/2-16, b.Dx()/8/2+16, sz.rows/2-10, sz.rows/2+10)
				writePNG(t, dir+"/tess_zoom_"+tessPolytopes()[k].name+"_"+sz.name+".png", dnaUpscale(zoom, 3))
			}
		}
		writePNG(t, dir+"/tess_all_"+sz.name+".png", dnaGrid(all, per))
		var fresh tesseractBio
		icon := tessShot(sz, &fresh, ambientState{})
		writePNG(t, dir+"/tess_icon_"+sz.name+".png", icon)
		b := icon.Bounds()
		writePNG(t, dir+"/tess_icon_zoom_"+sz.name+".png", dnaUpscale(dnaCropCells(icon, b.Dx()/8/2-16, b.Dx()/8/2+16, sz.rows/2-10, sz.rows/2+10), 3))

		// A half turn in the xw plane, frame by frame: the tesseract turning inside out.
		var turn []*image.RGBA
		for i := 0; i < 12; i++ {
			var s tesseractBio
			d := float64(i) * (math.Pi / 11) / tessIdleTurn
			turn = append(turn, tessShot(sz, &s, ambientState{drift: d}))
		}
		writePNG(t, dir+"/tess_turn_"+sz.name+".png", dnaGrid(turn, per*2))

		// Typing: a burst of keys spins it faster, then it glides back to the idle pace.
		var typing []*image.RGBA
		mo := Motion{}
		for i := 0; i < 12; i++ {
			for k := 0; k < 3; k++ {
				if i < 6 {
					mo.Key(false)
				}
				mo.Step(SceneTesseract, true)
			}
			typing = append(typing, tessShot(sz, &mo.bio.tesseract, mo.state(SceneTesseract)))
		}
		writePNG(t, dir+"/tess_typing_"+sz.name+".png", dnaGrid(typing, per*2))

		// Enter: the morph from each polytope to the next.
		for k := 0; k < tessTour; k++ {
			var ev []*image.RGBA
			mo := Motion{}
			mo.bio.tesseract = tesseractBio{at: k}
			for i := 0; i < 5; i++ {
				mo.Step(SceneTesseract, true)
			}
			mo.Send(SceneTesseract, true)
			for age := 0; age <= tessMorphTicks+2; age++ {
				if age%3 == 0 {
					ev = append(ev, tessShot(sz, &mo.bio.tesseract, mo.state(SceneTesseract)))
				}
				mo.Step(SceneTesseract, true)
			}
			writePNG(t, dir+"/tess_enter"+string(rune('0'+k))+"_"+sz.name+".png", dnaGrid(ev, per*2))
		}
	}
}

// tessWant is what each polytope must be: counts, vertex degree, its Schläfli symbol's p
// (faces are p-gons) and r (cells round an edge), its dual, and its cells.
type tessWant struct {
	v, e, f, c   int
	deg, p, r    int
	dual         int
	cellV, cellE int
}

var tessWants = [tessTour]tessWant{
	tessT8:   {16, 32, 24, 8, 4, 4, 3, tessT16, 8, 12},         // cubes
	tessT16:  {8, 24, 32, 16, 6, 3, 4, tessT8, 4, 6},           // tetrahedra
	tessT24:  {24, 96, 96, 24, 8, 3, 3, tessT24, 6, 12},        // octahedra
	tessT600: {120, 720, 1200, 600, 12, 3, 5, tessT120, 4, 6},  // tetrahedra
	tessT120: {600, 1200, 720, 120, 4, 5, 3, tessT600, 20, 30}, // dodecahedra
	tessT5:   {5, 10, 10, 5, 4, 3, 3, tessT5, 4, 6},            // tetrahedra
}

// tessDualDirs are the directions of polytope k's cell centres, in its own pose: the vertices
// of its dual, in the dual's raw coordinates (the 24-cell's dual is the other 24-cell,
// (±1, ±1, 0, 0) permuted).
func tessDualDirs(k int) [][4]float64 {
	var raw [][4]float64
	switch k {
	case tessT8:
		raw = tessCrossVerts()
	case tessT16:
		raw = tessTesseractVerts()
	case tessT24:
		raw = tessAllPerms([4]float64{1, 1, 0, 0})
	case tessT600:
		raw = tess120Verts()
	case tessT120:
		raw = tess600Verts()
	case tessT5:
		for _, v := range tess5Verts() {
			raw = append(raw, [4]float64{-v[0], -v[1], -v[2], -v[3]})
		}
	}
	m := tessPoseMatrix(tessPolytopes()[k].preRotate)
	out := make([][4]float64, len(raw))
	for i, v := range raw {
		out[i] = tessApply(m, v)
	}
	return out
}

func tessAdjacency(p *tessPoly) [][]int {
	adj := make([][]int, p.v)
	for _, e := range p.edges {
		adj[e[0]] = append(adj[e[0]], int(e[1]))
		adj[e[1]] = append(adj[e[1]], int(e[0]))
	}
	return adj
}

// tessPlanar reports the points spanning no more than a plane.
func tessPlanar(pts [][4]float64) bool {
	var basis [][4]float64
	for _, q := range pts[1:] {
		d := [4]float64{q[0] - pts[0][0], q[1] - pts[0][1], q[2] - pts[0][2], q[3] - pts[0][3]}
		for _, b := range basis {
			k := tessDot(d, b)
			for i := range d {
				d[i] -= k * b[i]
			}
		}
		if n := math.Sqrt(tessDot(d, d)); n > 1e-7 {
			if len(basis) == 2 {
				return false
			}
			for i := range d {
				d[i] /= n
			}
			basis = append(basis, d)
		}
	}
	return true
}

// tessFaces lists the 2-faces: the planar cycles of p edges in the graph.
func tessFaces(p *tessPoly, size int) [][]int {
	adj := tessAdjacency(p)
	var faces [][]int
	path := make([]int, 0, size)
	var walk func(v int)
	walk = func(v int) {
		path = append(path, v)
		defer func() { path = path[:len(path)-1] }()
		if len(path) == size {
			for _, n := range adj[v] {
				// Close the cycle, counting each once (its second vertex below its last).
				if n == path[0] && path[1] < path[size-1] {
					pts := make([][4]float64, size)
					for i, k := range path {
						pts[i] = p.verts[k]
					}
					if tessPlanar(pts) {
						faces = append(faces, append([]int(nil), path...))
					}
				}
			}
			return
		}
		for _, n := range adj[v] {
			if n <= path[0] {
				continue
			}
			seen := false
			for _, k := range path {
				seen = seen || k == n
			}
			if !seen {
				walk(n)
			}
		}
	}
	for s := 0; s < p.v; s++ {
		walk(s)
	}
	return faces
}

// Every polytope is built exactly: its counts, its symbol, its faces and cells, its dual, and
// Euler's V − E + F − C = 0.
func TestTesseractPolytopesAreExact(t *testing.T) {
	ps := tessPolytopes()
	figure := map[string]int{"{3,3}": 4, "{3,4}": 6, "{4,3}": 8, "{3,5}": 12, "{5,3}": 20}
	var gotF, gotC [tessTour]int
	for k, p := range ps {
		w := tessWants[k]
		if p.v != w.v || p.e != w.e || p.f != w.f || p.c != w.c {
			t.Fatalf("%s: %d v %d e (listed %d f %d c), want %d %d %d %d", p.name, p.v, p.e, p.f, p.c, w.v, w.e, w.f, w.c)
		}
		// On the unit 3-sphere, every edge the same length, every vertex the same degree.
		adj := tessAdjacency(p)
		l0 := tessDist2(p.verts[p.edges[0][0]], p.verts[p.edges[0][1]])
		for i, v := range p.verts {
			if math.Abs(tessDot(v, v)-1) > 1e-9 {
				t.Fatalf("%s: vertex %d off the 3-sphere", p.name, i)
			}
			if len(adj[i]) != w.deg {
				t.Fatalf("%s: vertex %d has %d edges, want %d", p.name, i, len(adj[i]), w.deg)
			}
		}
		for _, e := range p.edges {
			if math.Abs(tessDist2(p.verts[e[0]], p.verts[e[1]])-l0) > 1e-9 {
				t.Fatalf("%s: unequal edges", p.name)
			}
		}
		// The symbol {p,q,r}: p-gon faces, r of them round each edge, and as many edges at a
		// vertex as the vertex figure {q,r} has vertices.
		want := "{" + strconv.Itoa(w.p) + "," + p.schlafli[3:4] + "," + strconv.Itoa(w.r) + "}"
		if p.schlafli != want {
			t.Fatalf("%s: symbol %s, want %s", p.name, p.schlafli, want)
		}
		if n := figure["{"+p.schlafli[3:6]+"}"]; n != w.deg {
			t.Fatalf("%s: vertex figure {%s} has %d vertices, but each vertex has %d edges", p.name, p.schlafli[3:6], n, w.deg)
		}
		faces := tessFaces(p, w.p)
		gotF[k] = len(faces)
		perEdge := map[[2]int]int{}
		for _, f := range faces {
			for i := range f {
				a, b := f[i], f[(i+1)%len(f)]
				perEdge[[2]int{min(a, b), max(a, b)}]++
			}
		}
		for _, e := range p.edges {
			if n := perEdge[[2]int{int(e[0]), int(e[1])}]; n != w.r {
				t.Fatalf("%s: an edge in %d faces, want %d", p.name, n, w.r)
			}
		}
		// The cells: the vertices furthest along each of the dual's vertex directions, each
		// a Platonic solid of the right size — and nothing beyond (each is a facet).
		for _, d := range tessDualDirs(k) {
			best := math.Inf(-1)
			for _, v := range p.verts {
				best = math.Max(best, tessDot(v, d))
			}
			in := map[int]bool{}
			for i, v := range p.verts {
				if tessDot(v, d) > best-1e-9 {
					in[i] = true
				}
			}
			ce := 0
			for _, e := range p.edges {
				if in[int(e[0])] && in[int(e[1])] {
					ce++
				}
			}
			if len(in) != w.cellV || ce != w.cellE {
				t.Fatalf("%s: a cell with %d vertices and %d edges, want %d and %d", p.name, len(in), ce, w.cellV, w.cellE)
			}
			gotC[k]++
		}
		if gotF[k] != p.f || gotC[k] != p.c {
			t.Fatalf("%s: counted %d faces and %d cells, want %d and %d", p.name, gotF[k], gotC[k], p.f, p.c)
		}
		if chi := p.v - p.e + gotF[k] - gotC[k]; chi != 0 {
			t.Fatalf("%s: V − E + F − C = %d", p.name, chi)
		}
	}
	// Duality swaps vertices with cells and edges with faces.
	for k, p := range ps {
		d := ps[tessWants[k].dual]
		if p.v != gotC[tessWants[k].dual] || p.e != gotF[tessWants[k].dual] || d.v != gotC[k] {
			t.Fatalf("%s and %s are not dual", p.name, d.name)
		}
	}
}

// tessMaxMove is the furthest any vertex of polytope k moves on screen (dots) between states.
func tessMaxMove(g tessGeom, k int, a, b ambientState) float64 {
	p := tessPolytopes()[k]
	xa, ya := tessAngles(a)
	xb, yb := tessAngles(b)
	worst := 0.0
	for _, v := range p.verts {
		pa := tessProject(tessRotate(v, math.Cos(xa), math.Sin(xa), math.Cos(ya), math.Sin(ya)))
		pb := tessProject(tessRotate(v, math.Cos(xb), math.Sin(xb), math.Cos(yb), math.Sin(yb)))
		ax, ay := g.screen(pa)
		bx, by := g.screen(pb)
		worst = math.Max(worst, math.Hypot(bx-ax, by-ay))
	}
	return worst
}

// Calm and smooth: at rest it turns slowly; typing, and Enter's surge, drive it faster but
// never so fast it strobes.
func TestTesseractMovesCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range dnaShotSizes() {
		g := tessFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		for _, tc := range []struct {
			name           string
			vel            float64
			send           bool
			maxMove, maxFl float64
		}{{"idle", 0, false, 0.7, 0.12}, {"typing", MaxVel, false, 2.6, 0.35}, {"enter", 0, true, 2.6, 0.4}} {
			for _, start := range []float64{0, 777, 5e4} {
				mo := Motion{Pos: start}
				for i := 0; i < 20; i++ {
					mo.Vel = tc.vel
					mo.Step(SceneTesseract, true)
				}
				if tc.send {
					mo.Send(SceneTesseract, true)
				}
				prev, _ := mo.Frame(SceneTesseract, sz.cols, sz.rows, sz.an, nil)
				var flips, lit, worst float64
				for k := 0; k < 24; k++ {
					s0 := mo.state(SceneTesseract)
					if !tc.send {
						mo.Vel = tc.vel
					}
					mo.Step(SceneTesseract, true)
					s1 := mo.state(SceneTesseract)
					for p := 0; p < tessTour; p++ {
						worst = math.Max(worst, tessMaxMove(g, p, s0, s1))
					}
					cells, _ := mo.Frame(SceneTesseract, sz.cols, sz.rows, sz.an, nil)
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
				if worst > tc.maxMove {
					t.Errorf("%s %s: moves %.2f dots a tick, want at most %.1f", sz.name, tc.name, worst, tc.maxMove)
				}
				if share := flips / lit; !tc.send && share > tc.maxFl {
					t.Errorf("%s %s: %.0f%% of lit cells change every tick", sz.name, tc.name, share*100)
				}
				if start == 0 {
					t.Logf("%s %s: %.2f dots/tick, %.0f%% cells change", sz.name, tc.name, worst, flips/lit*100)
				}
			}
		}
	}
}

// Drawing is pure: the same state twice gives the same frame, mid-morph included.
func TestTesseractDrawIsPure(t *testing.T) {
	var mo Motion
	for i := 0; i < 30; i++ {
		mo.Key(false)
		mo.Step(SceneTesseract, true)
	}
	mo.Send(SceneTesseract, true)
	for i := 0; i < 10; i++ {
		mo.Step(SceneTesseract, true)
	}
	for _, sz := range dnaShotSizes() {
		a, _ := mo.Frame(SceneTesseract, sz.cols, sz.rows, sz.an, nil)
		b, _ := mo.Frame(SceneTesseract, sz.cols, sz.rows, sz.an, nil)
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("%s: frame changed without a tick at cell %d", sz.name, i)
			}
		}
	}
}

// tessRestCells is how many cells polytope k (mod the tour) holds at rest, as the morph test
// draws it.
func tessRestCells(k int) int {
	mo := Motion{Pos: 91}
	mo.bio.tesseract = tesseractBio{at: k % tessTour}
	cells, _ := mo.Frame(SceneTesseract, 120, 40, CenteredAnchor(120, 40), nil)
	return tessFigureCells(cells)
}

// tessFigureCells counts the cells the figure itself holds (not the ring or the specks).
func tessFigureCells(cells []Cell) (n int) {
	for _, c := range cells {
		if c.Bits == 0 || c.Ink <= inkFar {
			continue
		}
		for _, h := range tessMats {
			if c.Mat == h[tessLit] || c.Mat == h[tessBody] {
				n++
				break
			}
		}
	}
	return n
}

// Enter steps the tour by one, with a morph in place: no frame goes empty or jumps, and a
// burst of sends (a busy chat) still steps it only once until the morph and its hold are over.
func TestTesseractEnterMorphsOneStepAtATime(t *testing.T) {
	an := CenteredAnchor(120, 40)
	for k := 0; k < tessTour; k++ {
		mo := Motion{Pos: float64(k) * 91}
		mo.bio.tesseract = tesseractBio{at: k}
		mo.Step(SceneTesseract, true)
		before, _ := mo.Frame(SceneTesseract, 120, 40, an, nil)
		base := tessFigureCells(before)
		mo.Send(SceneTesseract, true)
		prev, lowest := base, base
		for i := 0; i < tessMorphTicks+tessCoolTicks-1; i++ {
			if i%4 == 1 {
				mo.Send(SceneTesseract, true) // the user keeps chatting
			}
			mo.Step(SceneTesseract, true)
			cells, _ := mo.Frame(SceneTesseract, 120, 40, an, nil)
			n := tessFigureCells(cells)
			if n < 30 {
				t.Fatalf("%d: tick %d of the morph shows only %d cells of figure", k, i, n)
			}
			lowest = min(lowest, n)
			// Each tick changes at most a fifth of the larger figure (the 120-cell holds ~7× the
			// 5-cell's ink, so a ratio between ticks would be the wrong measure).
			if d := absInt(n - prev); float64(d) > 0.2*float64(max(base, tessRestCells(k+1))) {
				t.Fatalf("%d: tick %d of the morph jumps from %d to %d figure cells", k, i, prev, n)
			}
			prev = n
		}
		t.Logf("%d: at least %d figure cells through the morph (%d at rest)", k, lowest, base)
		s := &mo.bio.tesseract
		if s.at != (k+1)%tessTour || s.morph != 0 {
			t.Fatalf("%d: after a burst of sends the tour is at %d (morph %d), want %d", k, s.at, s.morph, (k+1)%tessTour)
		}
		mo.Step(SceneTesseract, true)
		mo.Send(SceneTesseract, true)
		if s.morph == 0 || s.to != (k+2)%tessTour {
			t.Fatalf("%d: Enter after the hold should step on again", k)
		}
	}
}

// Left alone, each polytope holds a few minutes and then the tour moves on.
func TestTesseractIdleTour(t *testing.T) {
	var mo Motion
	for i := 0; i < tessHoldTicks-1; i++ {
		mo.Step(SceneTesseract, true)
	}
	if s := mo.bio.tesseract; s.at != tessT8 || s.morph != 0 {
		t.Fatalf("the tesseract should hold for %d ticks", tessHoldTicks)
	}
	for i := 0; i < tessMorphTicks+2; i++ {
		mo.Step(SceneTesseract, true)
	}
	if s := mo.bio.tesseract; s.at != tessT16 {
		t.Fatalf("after the hold the tour should move on to the 16-cell, at %d", s.at)
	}
}

// The readout is short and alive in every phase, for every polytope, at any clock.
func TestTesseractReadout(t *testing.T) {
	seen := map[string]bool{}
	for k := 0; k < tessTour; k++ {
		for _, morph := range []int{0, 5} {
			for _, d := range []float64{0, 3, 6, 9, 5e5, 7e7} {
				s := tesseractBio{at: k, to: (k + 1) % tessTour, morph: morph}
				got := s.readout(ambientState{drift: d, pos: d * 3}, 0)
				if n := len([]rune(got)); n == 0 || n > 28 {
					t.Fatalf("readout %q (%d runes)", got, n)
				}
				seen[got] = true
			}
		}
	}
	for _, want := range []string{"8-cell {4,3,3}", "16-cell {3,3,4}", "16v 32e 24f 8c", "→ tesseract {4,3,3}", "24 octahedra · no 3D twin", "600v 1200e 720f 120c", "→ 600-cell {3,3,5}"} {
		if !seen[want] {
			t.Fatalf("readout never shows %q", want)
		}
	}
}

// The figure stays inside the 3-sphere's ring and the open area, whatever the rotation.
func TestTesseractFitsTheOpenArea(t *testing.T) {
	for _, sz := range dnaShotSizes() {
		c := newDotCanvas(sz.cols*2, sz.rows*4)
		g := tessFrame(c, sz.an)
		ring := g.r * tessSilhouette
		for k, p := range tessPolytopes() {
			for i := 0; i < 400; i++ {
				st := ambientState{drift: float64(i) * 0.37, pos: float64(i*i) * 0.11}
				xw, yz := tessAngles(st)
				for _, v := range p.verts {
					q := tessProject(tessRotate(v, math.Cos(xw), math.Sin(xw), math.Cos(yz), math.Sin(yz)))
					x, y := g.screen(q)
					if math.Hypot((x-g.cx)/tessAspect, y-g.cy) > ring+1e-6 {
						t.Fatalf("%s %d: a vertex outside the ring", sz.name, k)
					}
					if x < 0 || x >= float64(c.w) || y < sz.an.chatTop || y >= math.Min(sz.an.chatBottom, float64(c.h)) {
						t.Fatalf("%s %d: a vertex off the open area at %.0f,%.0f", sz.name, k, x, y)
					}
				}
			}
		}
	}
}

// At rest the tesseract is the cube within a cube: the half nearer the 4D eye (w > 0) projects
// larger, and a half turn in the xw plane swaps the cubes over — it has turned inside out
// (a quarter turn is halfway: each cube half in, half out).
func TestTesseractTurnsInsideOut(t *testing.T) {
	size := func(xw float64, sign float64) (r float64) {
		for _, v := range tessTesseractVerts() {
			q := tessProject(tessRotate(v, math.Cos(xw), math.Sin(xw), 1, 0))
			if v[3]*sign > 0 {
				r = math.Max(r, math.Sqrt(q.x*q.x+q.y*q.y+q.z*q.z))
			}
		}
		return r
	}
	if out, in := size(0, 1), size(0, -1); out < 1.5*in {
		t.Fatalf("at rest the outer cube (%.2f) should be well outside the inner (%.2f)", out, in)
	}
	if out, in := size(math.Pi, 1), size(math.Pi, -1); in < 1.5*out {
		t.Fatalf("a half turn should swap the cubes (%.2f, %.2f)", out, in)
	}
	if out, in := size(math.Pi/2, 1), size(math.Pi/2, -1); math.Abs(out-in) > 0.05 {
		t.Fatalf("a quarter turn should leave the two halves alike (%.2f, %.2f)", out, in)
	}
	var mo Motion
	if xw, _ := tessAngles(mo.state(SceneTesseract)); xw != 0 {
		t.Fatalf("a fresh scene should open on the cube within a cube")
	}
}

func BenchmarkTesseractFrame(b *testing.B) {
	for _, k := range []int{tessT8, tessT600, tessT120} {
		b.Run(tessPolytopes()[k].name, func(b *testing.B) {
			mo := Motion{Pos: 300, Drift: 30, Vel: 2}
			mo.bio.tesseract = tesseractBio{at: k}
			an := proseAnchor(184, 2, 40)
			for i := 0; i < b.N; i++ {
				mo.Frame(SceneTesseract, 184, 44, an, nil)
			}
		})
	}
	// The heaviest frame: mid-morph from the 600-cell to the 120-cell, 1920 edges.
	b.Run("morph", func(b *testing.B) {
		mo := Motion{Pos: 300, Drift: 30, Vel: 2}
		mo.bio.tesseract = tesseractBio{at: tessT600, to: tessT120, morph: tessMorphTicks / 2}
		an := CenteredAnchor(184, 44)
		for i := 0; i < b.N; i++ {
			mo.Frame(SceneTesseract, 184, 44, an, nil)
		}
	})
}

// TestTesseractLongReplay writes a long tesseract replay — the whole tour by Enter, typing in
// bursts, sends during the morphs — to compare the wasm build with native byte for byte (the
// shared replay is only 70 ticks, one morph):
//
//	DXH_TESS_REPLAY=/tmp/tess-native.bin go test ./internal/pixel -run TestTesseractLongReplay
func TestTesseractLongReplay(t *testing.T) {
	path := os.Getenv("DXH_TESS_REPLAY")
	if path == "" {
		t.Skip("set DXH_TESS_REPLAY=<file>")
	}
	var b []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}} {
		var mo Motion
		for s := 0; s < 900; s++ {
			if s%60 < 25 && s%2 == 0 {
				mo.Key(false)
			}
			if s%120 == 30 || s%120 == 40 {
				mo.Send(SceneTesseract, true)
			}
			mo.Step(SceneTesseract, true)
			if s%4 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneTesseract, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(SceneTesseract, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
