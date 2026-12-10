package pixel

import (
	"image"
	"image/draw"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

// t4Crop cuts a canvasPNG image down to terminal columns [c0, c1) and rows [r0, r1).
func t4Crop(img *image.RGBA, c0, c1, r0, r1 int) *image.RGBA {
	r := image.Rect(c0*8, r0*16, c1*8, r1*16).Intersect(img.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), img, r.Min, draw.Src)
	return out
}

// t4Zoom enlarges an image n times, for judging detail.
func t4Zoom(img *image.RGBA, n int) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*n, b.Dy()*n))
	for y := 0; y < b.Dy()*n; y++ {
		for x := 0; x < b.Dx()*n; x++ {
			out.Set(x, y, img.At(b.Min.X+x/n, b.Min.Y+y/n))
		}
	}
	return out
}

// t4Grid lays frames out in rows of n.
func t4Grid(imgs []*image.RGBA, n int) *image.RGBA {
	var rows []*image.RGBA
	for i := 0; i < len(imgs); i += n {
		row := append([]*image.RGBA(nil), imgs[i:min(i+n, len(imgs))]...)
		for len(row) < n {
			row = append(row, image.NewRGBA(imgs[0].Bounds()))
		}
		rows = append(rows, stack(row, 6, true))
	}
	return stack(rows, 0, false)
}

type t4Size struct {
	name       string
	cols, rows int
	an         spaceAnchor
	crop       [2]int // columns shown
}

func t4Sizes() []t4Size {
	return []t4Size{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 40), [2]int{112, 184}},
		{"narrow", 100, 30, proseAnchor(100, 2, 27), [2]int{0, 100}},
	}
}

func t4Shot(sz t4Size, mo *Motion) *image.RGBA {
	cells, _ := mo.Frame(ScenePhage, sz.cols, sz.rows, sz.an, nil)
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	// Re-render through the canvas to reuse canvasPNG (Frame resolves cells; draw again).
	_ = cells
	mo.bio.phage.draw(c, sz.an, mo.state(ScenePhage), mo.Tick)
	return t4Crop(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestPhageStrip renders the phage scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/mol-phage go test ./internal/pixel -run TestPhageStrip
//
// a still and a 3× zoom, a slow turn, idle then typing, the whole Enter infection frame by
// frame and the loop back — at gallery size, in the TUI's right-hand column, and on a
// narrow terminal.
func TestPhageStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range t4Sizes() {
		mo := Motion{Pos: 120, Drift: 40}
		still := t4Shot(sz, &mo)
		writePNG(t, dir+"/phage_still_"+sz.name+".png", still)
		b := still.Bounds()
		w := b.Dx() / 8
		zoom := t4Crop(still, w/2-16, w/2+16, 2, sz.rows/2+6)
		writePNG(t, dir+"/phage_zoom_"+sz.name+".png", t4Zoom(zoom, 3))

		per := 6
		// A slow turn: every 40 ticks (~5 s) at rest.
		var turn []*image.RGBA
		mo = Motion{Pos: 100}
		for i := 0; i < 6; i++ {
			for k := 0; k < 40; k++ {
				mo.Step(ScenePhage, true)
			}
			turn = append(turn, t4Shot(sz, &mo))
		}
		writePNG(t, dir+"/phage_turn_"+sz.name+".png", t4Grid(turn, per))

		// Idle, then typing.
		var walk []*image.RGBA
		mo = Motion{Pos: 100}
		for i := 0; i < 12; i++ {
			for k := 0; k < 4; k++ {
				if i >= 4 {
					mo.Key(false)
				}
				mo.Step(ScenePhage, true)
			}
			walk = append(walk, t4Shot(sz, &mo))
		}
		writePNG(t, dir+"/phage_walk_"+sz.name+".png", t4Grid(walk, per))

		// The infection, and the loop back.
		var ev []*image.RGBA
		mo = Motion{Pos: 100}
		for i := 0; i < 10; i++ {
			mo.Step(ScenePhage, true)
		}
		mo.Send(ScenePhage, true)
		for age := 0; age <= t4End+10; age++ {
			if age%6 == 0 || age >= t4Con0 && age <= t4Con1+2 && age%2 == 0 {
				ev = append(ev, t4Shot(sz, &mo))
			}
			mo.Step(ScenePhage, true)
		}
		writePNG(t, dir+"/phage_enter_"+sz.name+".png", t4Grid(ev, per))
	}
}

// TestPhageOne writes one still per size at DXH_BIO_POS / DXH_BIO_DRIFT, DXH_BIO_AGE ticks
// into the infection if set.
func TestPhageOne(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" || os.Getenv("DXH_BIO_POS") == "" {
		t.Skip("set DXH_BIO_STRIP and DXH_BIO_POS")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pos, _ := strconv.ParseFloat(os.Getenv("DXH_BIO_POS"), 64)
	drift, _ := strconv.ParseFloat(os.Getenv("DXH_BIO_DRIFT"), 64)
	for _, sz := range t4Sizes() {
		mo := Motion{Pos: pos, Drift: drift}
		if a := os.Getenv("DXH_BIO_AGE"); a != "" {
			mo.Send(ScenePhage, true)
			mo.Vel = 0
			n, _ := strconv.Atoi(a)
			mo.bio.phage.age = n
		}
		still := t4Shot(sz, &mo)
		writePNG(t, dir+"/phage_one_"+sz.name+".png", still)
		w := still.Bounds().Dx() / 8
		writePNG(t, dir+"/phage_one_zoom_"+sz.name+".png", t4Zoom(t4Crop(still, w/2-16, w/2+16, 2, sz.rows/2+6), 3))
	}
}

// The head is T4's prolate icosahedron to scale: 1195 × 860 Å, end caps of equilateral faces
// whose edges are the T = 13 lattice vector (3, 1) on a 140 Å lattice, and 11 gp24 vertices.
func TestPhageHeadIsAProlateIcosahedron(t *testing.T) {
	verts := map[[3]int64]bool{}
	pents := map[[3]int64]bool{}
	var top, bot, wide float64
	for _, f := range t4Head {
		for k, v := range f.v {
			key := [3]int64{int64(math.Round(v.x)), int64(math.Round(v.y)), int64(math.Round(v.z))}
			verts[key] = true
			if f.pent[k] {
				pents[key] = true
			}
			top, bot = math.Max(top, v.y), math.Min(bot, v.y)
			wide = math.Max(wide, math.Hypot(v.x, v.z))
		}
		if f.n.dot(f.v[0].sub(t4Vec{0, t4HeadLen / 2, 0})) <= 0 {
			t.Fatalf("a face's normal points inwards")
		}
	}
	if len(verts) != 12 || len(pents) != 11 {
		t.Fatalf("%d vertices, %d pentamers; want 12 and 11", len(verts), len(pents))
	}
	if l, w := top-bot, 2*wide; math.Abs(l-1195) > 1 || math.Abs(w-860) > 1 {
		t.Fatalf("head %.0f × %.0f Å, want 1195 × 860", l, w)
	}
	edge := math.Sqrt(13) * t4Lattice
	caps := 0
	for _, f := range t4Head {
		e := [3]float64{f.v[1].sub(f.v[0]).norm(), f.v[2].sub(f.v[1]).norm(), f.v[0].sub(f.v[2]).norm()}
		if math.Abs(e[0]-edge) > 0.01*edge {
			t.Fatalf("a face's lattice edge is %.0f Å, want √13 × 140 = %.0f", e[0], edge)
		}
		if math.Abs(e[1]-edge) < 0.01*edge && math.Abs(e[2]-edge) < 0.01*edge {
			caps++
		}
	}
	if caps != 10 {
		t.Fatalf("%d equilateral (end-cap) faces, want 10", caps)
	}
	// The (3, 1) lattice vector along each face's edge lands on a lattice point.
	ds, dt := t4LatticeAt(edge, 0)
	if math.Hypot(ds, dt) > 1 {
		t.Fatalf("the face's far vertex is %.1f Å off the lattice", math.Hypot(ds, dt))
	}
}

// The sheath: 23 rings, 925 × 240 Å extended and 420 × 330 Å contracted, driving the tube
// through the envelope to the inner membrane; the long fibres keep their halves' lengths.
func TestPhageTailContractsToScale(t *testing.T) {
	p := t4Phage{amp: 1}
	p.build()
	if l := p.ringY[t4Rings] - p.ringY[0]; math.Abs(l-925) > 0.5 || p.ringR[0] != 120 {
		t.Fatalf("extended sheath %.0f Å long, radius %.0f", l, p.ringR[0])
	}
	if p.tubeTip < 0 {
		t.Fatalf("the extended tube shows below the baseplate")
	}
	p = t4Phage{amp: 1, cont: 1, sw: 1}
	p.build()
	if l := p.ringY[t4Rings] - p.ringY[0]; math.Abs(l-420) > 0.5 || math.Abs(p.ringR[22]-165) > 0.01 {
		t.Fatalf("contracted sheath %.0f Å long, radius %.0f", l, p.ringR[22])
	}
	if tw := (p.ringTw[t4Rings] - p.ringTw[0]) / t4Rings * 180 / math.Pi; math.Abs(tw-32.9) > 0.01 {
		t.Fatalf("contracted twist %.1f° a ring", tw)
	}
	// Landed, the tube's tip crosses the outer membrane and the periplasm to the inner one.
	tip := t4Landed + p.tubeTip
	if tip > -t4PG1 || tip < -t4IMBot {
		t.Fatalf("the tube's tip reaches %.0f Å, want between the cell wall and the inner membrane", tip)
	}
	// Mid-contraction, the wave has started at the baseplate: rings at the bottom are further on.
	p = t4Phage{amp: 1, cont: 0.4}
	p.build()
	if !(p.ringC[0] > p.ringC[12] && p.ringC[12] >= p.ringC[22]) {
		t.Fatalf("contraction should run up from the baseplate: %.2f %.2f %.2f", p.ringC[0], p.ringC[12], p.ringC[22])
	}
	for _, st := range []ambientState{{}, {pos: 300, drift: 40, vel: MaxVel}} {
		fp := t4FreePhage(st, 0, 0.7, 1234, 0, 0)
		for i := 0; i < 6; i++ {
			hip, knee, tip := fp.knee(i)
			if a, b := knee.sub(hip).norm(), tip.sub(knee).norm(); math.Abs(a-700) > 1 || math.Abs(b-740) > 1 {
				t.Fatalf("fibre %d halves %.0f and %.0f Å", i, a, b)
			}
			if knee.y < hip.y {
				t.Fatalf("fibre %d's knee is below its hip", i)
			}
		}
	}
}

// draw is a pure function of the scene's state.
func TestPhageDrawIsPure(t *testing.T) {
	var mo Motion
	for i := 0; i < 30; i++ {
		mo.Key(false)
		mo.Step(ScenePhage, true)
	}
	mo.Send(ScenePhage, true)
	for i := 0; i < 50; i++ {
		mo.Step(ScenePhage, true)
	}
	a, _ := mo.Frame(ScenePhage, 120, 40, CenteredAnchor(120, 40), nil)
	b, _ := mo.Frame(ScenePhage, 120, 40, CenteredAnchor(120, 40), nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("frame changed without a tick at cell %d", i)
		}
	}
}

func t4MatCells(cells []Cell, mats ...pixelMat) (n int) {
	for _, c := range cells {
		for _, m := range mats {
			if c.Bits != 0 && c.Mat == m {
				n++
			}
		}
	}
	return n
}

// Enter plays the infection through: fibres bind, the sheath contracts, the genome streams
// into the cell as the head empties, and a new phage takes over without a jump.
func TestPhageEnterInfects(t *testing.T) {
	for si, sz := range t4Sizes() {
		seed := varietySeeds[si%len(varietySeeds)] // seed 0 at the first size, varied after
		mo := Motion{Pos: 400, Drift: 20, Seed: seed}
		for i := 0; i < 10; i++ {
			mo.Key(false)
			mo.Step(ScenePhage, true)
		}
		mo.Send(ScenePhage, true)
		s := &mo.bio.phage
		if !s.story {
			t.Fatalf("Enter started no infection")
		}
		seen := map[string]bool{}
		var dnaFull, dnaLate int
		for age := 0; age < t4End; age++ {
			if age == 5 {
				mo.Send(ScenePhage, true) // ignored mid-story
				if s.age != 5 {
					t.Fatalf("a second Enter restarted the story")
				}
			}
			r := mo.Readout(ScenePhage, nil)
			if n := len([]rune(r)); n == 0 || n > 28 {
				t.Fatalf("readout %q (%d runes)", r, n)
			}
			for _, w := range []string{"long fibres bound", "hexagon → star", "short fibres", "sheath contracting", "lysozyme", "inner membrane", "injecting", "delivered", "new T4"} {
				if strings.Contains(r, w) {
					seen[w] = true
				}
			}
			if age == t4Inj0+6 || age == t4Inj1-4 {
				cells, _ := mo.Frame(ScenePhage, sz.cols, sz.rows, sz.an, nil)
				n := t4MatCells(cells, matPhageDNA)
				if age == t4Inj0+6 {
					dnaFull = n
				} else {
					dnaLate = n
				}
			}
			mo.Step(ScenePhage, true)
		}
		if len(seen) != 9 {
			t.Fatalf("%s: readouts seen %v", sz.name, seen)
		}
		if dnaLate <= dnaFull || dnaLate < 8 {
			t.Fatalf("%s: genome in the cell %d → %d cells; it should grow", sz.name, dnaFull, dnaLate)
		}
		if s.story {
			t.Fatalf("the story didn't end")
		}
		// The new phage carries on where the story's pan left it.
		st := mo.state(ScenePhage)
		if pan := t4PanFor(seed, 0); math.Abs(s.walk(st)-(s.w0+pan)) > 1e-6 {
			t.Fatalf("walk jumps after the story: %.1f vs %.1f", s.walk(st), s.w0+pan)
		}
	}
}

// A preview (Enter without a send, as the gallery's thumbnails do) shows the infection.
func TestPhagePreviewShowsTheInfection(t *testing.T) {
	var s phageBio
	st := ambientState{pos: 300, drift: 30, event: pixelEventTicks - 7, eventPos: 300}
	if !s.moment(st).story || !strings.Contains(s.readout(st, 0), "contract") && !strings.Contains(s.readout(st, 0), "lysozyme") {
		t.Fatalf("preview readout %q", s.readout(st, 0))
	}
}

// Calm and smooth: at rest it barely moves; typing walks and turns it visibly but without
// strobing.
func TestPhageMovesCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range t4Sizes() {
		v := t4Frame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		for _, tc := range []struct {
			vel, maxMove, maxFlip float64
		}{{0, 0.6, 0.1}, {MaxVel, 2.2, 0.28}} {
			for _, start := range []float64{0, 777, 5e4} {
				mo := Motion{Pos: start}
				for i := 0; i < 20; i++ {
					mo.Vel = tc.vel
					mo.Step(ScenePhage, true)
				}
				prev, _ := mo.Frame(ScenePhage, sz.cols, sz.rows, sz.an, nil)
				var flips, lit, worst float64
				for k := 0; k < 20; k++ {
					s := &mo.bio.phage
					st0 := mo.state(ScenePhage)
					p0 := t4FreePhage(st0, s.loops, t4Spin(st0), s.walk(st0), 0, 0)
					mo.Vel = tc.vel
					mo.Step(ScenePhage, true)
					st1 := mo.state(ScenePhage)
					p1 := t4FreePhage(st1, s.loops, t4Spin(st1), s.walk(st1), 0, 0)
					for i := 0; i < 6; i++ {
						_, k0, _ := p0.knee(i)
						_, k1, _ := p1.knee(i)
						for _, pr := range [][2]t4Vec{{p0.tips[i], p1.tips[i]}, {k0, k1}} {
							x0, y0, _ := v.proj(pr[0])
							x1, y1, _ := v.proj(pr[1])
							worst = math.Max(worst, math.Hypot(x1-x0, y1-y0))
						}
					}
					cells, _ := mo.Frame(ScenePhage, sz.cols, sz.rows, sz.an, nil)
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
					t.Errorf("%s vel %.1f: fibres move %.2f dots a tick, want at most %.1f", sz.name, tc.vel, worst, tc.maxMove)
				}
				if share := flips / lit; share > tc.maxFlip {
					t.Errorf("%s vel %.1f: %.0f%% of lit cells change every tick", sz.name, tc.vel, share*100)
				}
				if start == 0 {
					t.Logf("%s vel %.1f: %.2f dots/tick, %.1f%% cells change", sz.name, tc.vel, worst, flips/lit*100)
				}
			}
		}
	}
}

// The readout is short and alive at any clock; the toast mentions Enter.
func TestPhageReadoutAndToast(t *testing.T) {
	for _, mo := range []Motion{{}, {Pos: 300, Drift: 30, Vel: 2}, {Pos: 2e6, Drift: 5e5}, {Pos: 7e7}} {
		got := mo.Readout(ScenePhage, nil)
		if n := len([]rune(got)); n == 0 || n > 28 || strings.Contains(got, "NaN") {
			t.Fatalf("readout %q", got)
		}
	}
	if !strings.Contains(t4ToastCheck(), "Enter") {
		t.Fatalf("toast %q", t4ToastCheck())
	}
}

func t4ToastCheck() string { s, _ := bioToast(ScenePhage); return s }

// TestPhageLongReplay writes a long phage replay — typing in bursts, Enter twice — to compare
// the wasm build with native byte for byte (the shared replay sees only the story's start):
//
//	DXH_PHAGE_REPLAY=/tmp/phage-native.bin go test ./internal/pixel -run TestPhageLongReplay
func TestPhageLongReplay(t *testing.T) {
	path := os.Getenv("DXH_PHAGE_REPLAY")
	if path == "" {
		t.Skip("set DXH_PHAGE_REPLAY=<file>")
	}
	var b []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 420; s++ {
			if s%90 < 40 {
				mo.Key(false)
				if s%3 == 0 {
					mo.Key(s%9 == 0)
				}
			}
			if s == 45 || s == 260 {
				mo.Send(ScenePhage, true)
			}
			mo.Step(ScenePhage, true)
			cells, _ := mo.Frame(ScenePhage, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(ScenePhage, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkPhageFrame(b *testing.B) {
	for _, age := range []int{-1, 50, 100} {
		mo := Motion{Pos: 300, Drift: 30, Vel: 2}
		if age >= 0 {
			mo.Send(ScenePhage, true)
			mo.bio.phage.age = age
		}
		for _, an := range []spaceAnchor{proseAnchor(184, 2, 40), CenteredAnchor(184, 44)} {
			b.Run(strconv.Itoa(age), func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					mo.Frame(ScenePhage, 184, 44, an, nil)
				}
			})
		}
	}
}

// One handedness all over the head: each face's lattice frame (e1, e2, outward normal) is
// right-handed, so the (3, 1) lattice runs the same way round seen from outside.
func TestPhageLatticeHasOneHandedness(t *testing.T) {
	for i, f := range t4Head {
		if h := f.e1.cross(f.e2).dot(f.n); h < 0.999 {
			t.Fatalf("face %d's lattice frame is mirrored (%.2f)", i, h)
		}
		// Every vertex of the face sits on the lattice anchored at its first.
		for k := 1; k < 3; k++ {
			if f.v[k].sub(f.v[0]).norm() > 520 { // an elongated face's long edges aren't lattice vectors
				continue
			}
			rel := f.v[k].sub(f.v[0])
			ds, dt := t4LatticeAt(rel.dot(f.e1), rel.dot(f.e2))
			if math.Hypot(ds, dt) > 1 {
				t.Fatalf("face %d vertex %d is %.0f Å off its lattice", i, k, math.Hypot(ds, dt))
			}
		}
	}
}

// The sheath's subunits wind up it as a right-handed helix: following a groove up the near
// face, it runs from lower left to upper right.
func TestPhageSheathIsRightHanded(t *testing.T) {
	p := t4Phage{amp: 1}
	p.build()
	// A groove keeps phi + twist(y) constant (the sheath's texture); trace one in 3-D.
	k := (p.ringTw[t4Rings] - p.ringTw[0]) / (p.ringY[t4Rings] - p.ringY[0])
	r := t4SheathRE
	at := func(y float64) t4Vec {
		phi := 1.3 - float64(k*y)
		return p.world(t4Vec{float64(r * math.Cos(phi)), y, float64(r * math.Sin(phi))})
	}
	// Torsion's sign: positive for a right-handed helix.
	h := 1.0
	d1 := at(500 + h).sub(at(500 - h)).mul(0.5 / h)
	d2 := at(500 + h).sub(at(500).mul(2)).add(at(500 - h)).mul(1 / (h * h))
	d3 := at(500 + 2*h).sub(at(500 + h).mul(2)).add(at(500 - h).mul(2)).sub(at(500 - 2*h)).mul(0.5 / (h * h * h))
	if tau := d1.cross(d2).dot(d3); tau <= 0 {
		t.Fatalf("the sheath's helix is left-handed (torsion %.3g)", tau)
	}
}

// Enter from rest doesn't jolt the phage: the infection starts from the pose last drawn.
func TestPhageEnterStartsFromThePoseShown(t *testing.T) {
	mo := Motion{Pos: 500, Drift: 40}
	for i := 0; i < 30; i++ {
		mo.Step(ScenePhage, true)
	}
	s := &mo.bio.phage
	st := mo.state(ScenePhage)
	before := t4FreePhage(st, s.loops, t4Spin(st), s.walk(st), 0, 0)
	mo.Send(ScenePhage, true)
	p, _ := t4Infected(s.moment(mo.state(ScenePhage)))
	if d := math.Abs(p.yb - before.yb); d > 5 {
		t.Fatalf("Enter moved the phage %.0f Å", d)
	}
	for i := range p.tips {
		if d := p.tips[i].sub(before.tips[i]).norm(); d > 30 {
			t.Fatalf("Enter moved fibre %d's tip %.0f Å", i, d)
		}
	}
}

// An Enter late in the infection (ignored) doesn't replay it once it ends.
func TestPhageLateEnterDoesntReplay(t *testing.T) {
	var mo Motion
	mo.Send(ScenePhage, true)
	for mo.bio.phage.age < t4End-6 {
		mo.Step(ScenePhage, true)
	}
	mo.Send(ScenePhage, true)
	for i := 0; i < 20; i++ {
		mo.Step(ScenePhage, true)
		if mo.bio.phage.story {
			continue
		}
		if m := mo.bio.phage.moment(mo.state(ScenePhage)); m.story || mo.Event == 0 && i < 12 {
			t.Fatalf("tick %d after a late Enter: the infection shows again (age %d), event %d", i, m.age, mo.Event)
		}
	}
}

// The infection is calm too, but for the sheath's contraction (a deliberate snap): the scene
// moves at most a couple of dots a tick and few cells change at once — except while the
// surface slides on past the ghost, a camera move no faster than a walk.
func TestPhageInfectionPlaysCalmly(t *testing.T) {
	for _, seed := range varietySeeds {
		for _, sz := range t4Sizes() {
			phageInfectionCalm(t, seed, sz)
		}
	}
}

// phageInfectionCalm plays one infection at one variety seed and size, and its second
// (another landing) at a varied seed.
func phageInfectionCalm(t *testing.T, seed uint32, sz t4Size) {
	v := t4Frame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
	mo := Motion{Pos: 300, Drift: 10, Seed: seed}
	for lap := 0; lap < 2; lap++ {
		if lap == 1 && seed == 0 {
			break
		}
		mo.Send(ScenePhage, true)
		mo.Vel = 0
		prev, _ := mo.Frame(ScenePhage, sz.cols, sz.rows, sz.an, nil)
		p0, pan0 := t4Infected(mo.bio.phage.moment(mo.state(ScenePhage)))
		var share, move, panShare, panMove float64
		for mo.bio.phage.story {
			mo.Step(ScenePhage, true)
			m := mo.bio.phage.moment(mo.state(ScenePhage))
			if !m.story {
				break
			}
			p1, pan1 := t4Infected(m)
			cells, _ := mo.Frame(ScenePhage, sz.cols, sz.rows, sz.an, nil)
			var flips, lit float64
			for j := range cells {
				if cells[j].Bits != 0 || prev[j].Bits != 0 {
					lit++
					if cells[j].Ink != prev[j].Ink || cells[j].Mat != prev[j].Mat {
						flips++
					}
				}
			}
			dy := math.Abs(p1.yb-p0.yb) / v.sc
			switch {
			case m.age >= t4Con0 && m.age <= t4Con2+1: // the snap
			case m.age > t4Reset0:
				panShare = math.Max(panShare, flips/lit)
				panMove = math.Max(panMove, math.Max(dy, math.Abs(pan1-pan0)/v.sc*t4Aspect))
			default:
				share, move = math.Max(share, flips/lit), math.Max(move, dy)
			}
			prev, p0, pan0 = cells, p1, pan1
		}
		if share > 0.3 || move > 2.2 {
			t.Errorf("seed %#x lap %d %s: the infection moves %.2f dots and changes %.0f%% of cells in a tick", seed, lap, sz.name, move, share*100)
		}
		if panMove > 1 || panShare > 0.45 {
			t.Errorf("seed %#x lap %d %s: the slide past the ghost moves %.2f dots and changes %.0f%% of cells in a tick", seed, lap, sz.name, panMove, panShare*100)
		}
		t.Logf("seed %#x lap %d %s: story %.2f dots/tick, %.0f%% cells; slide %.2f dots/tick, %.0f%%", seed, lap, sz.name, move, share*100, panMove, panShare*100)
	}
}
