package pixel

import (
	"image"
	"image/draw"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// dnaCropCells cuts a canvasPNG image down to terminal columns [c0, c1) and rows [r0, r1).
func dnaCropCells(img *image.RGBA, c0, c1, r0, r1 int) *image.RGBA {
	r := image.Rect(c0*8, r0*16, c1*8, r1*16).Intersect(img.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), img, r.Min, draw.Src)
	return out
}

// dnaUpscale enlarges an image by n, for judging detail.
func dnaUpscale(img *image.RGBA, n int) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*n, b.Dy()*n))
	for y := 0; y < b.Dy()*n; y++ {
		for x := 0; x < b.Dx()*n; x++ {
			out.Set(x, y, img.At(b.Min.X+x/n, b.Min.Y+y/n))
		}
	}
	return out
}

// dnaGrid lays frames out per rows of n.
func dnaGrid(imgs []*image.RGBA, n int) *image.RGBA {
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

type dnaShotSize struct {
	name       string
	cols, rows int
	an         spaceAnchor
	crop       [2]int // columns shown
}

func dnaShotSizes() []dnaShotSize {
	return []dnaShotSize{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 40), [2]int{118, 184}},
		{"narrow", 100, 30, proseAnchor(100, 2, 27), [2]int{0, 100}},
	}
}

func dnaShot(sz dnaShotSize, s *dnaBio, st ambientState) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	s.draw(c, sz.an, st, 0)
	return dnaCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestDNAStrip renders the dna scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/bio-dna go test ./internal/pixel -run TestDNAStrip
//
// a still and a zoomed crop, an idle stretch then typing, and the Enter event, at gallery
// size, in the TUI's right-hand column, and on a narrow terminal.
func TestDNAStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range dnaShotSizes() {
		var s dnaBio
		still := dnaShot(sz, &s, ambientState{pos: 120, drift: 40})
		writePNG(t, dir+"/dna_still_"+sz.name+".png", still)
		b := still.Bounds()
		zoom := dnaCropCells(still, b.Dx()/8/2-14, b.Dx()/8/2+14, sz.rows/2-9, sz.rows/2+9)
		writePNG(t, dir+"/dna_zoom_"+sz.name+".png", dnaUpscale(zoom, 3))

		per := 4
		if sz.name == "column" {
			per = 6
		}
		var idle []*image.RGBA
		mo := Motion{Pos: 100}
		for i := 0; i < 6; i++ {
			for k := 0; k < 15; k++ {
				if i >= 3 {
					mo.Key(false)
				}
				mo.Step(SceneDNA, true)
			}
			idle = append(idle, dnaShot(sz, &mo.bio.dna, mo.state(SceneDNA)))
		}
		writePNG(t, dir+"/dna_motion_"+sz.name+".png", dnaGrid(idle, per))

		var ev []*image.RGBA
		mo = Motion{Pos: 100}
		for i := 0; i < 10; i++ {
			mo.Step(SceneDNA, true)
		}
		mo.Send(SceneDNA, true)
		for age := 0; age <= dnaRpEnd; age++ {
			switch age {
			case 0, 2, 4, 6, 10, 14, 20, 26, 30, 34, 38, 42, 48, 54, 62, 70:
				ev = append(ev, dnaShot(sz, &mo.bio.dna, mo.state(SceneDNA)))
			}
			mo.Step(SceneDNA, true)
		}
		en := 4
		if sz.name == "column" {
			en = 8
		}
		writePNG(t, dir+"/dna_enter_"+sz.name+".png", dnaGrid(ev, en))
	}
}

// TestDNAOne writes one still at the scene state DXH_BIO_POS / DXH_BIO_DRIFT (and Enter
// age DXH_BIO_AGE) per size.
func TestDNAOne(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" || os.Getenv("DXH_BIO_POS") == "" {
		t.Skip("set DXH_BIO_STRIP and DXH_BIO_POS")
	}
	pos, _ := strconv.ParseFloat(os.Getenv("DXH_BIO_POS"), 64)
	drift, _ := strconv.ParseFloat(os.Getenv("DXH_BIO_DRIFT"), 64)
	for _, sz := range dnaShotSizes() {
		var s dnaBio
		st := ambientState{pos: pos, drift: drift, eventPos: pos}
		if a := os.Getenv("DXH_BIO_AGE"); a != "" {
			s.send(st, 0)
			n, _ := strconv.Atoi(a)
			for i := 0; i < n; i++ {
				s.advance(st, i)
			}
		}
		writePNG(t, dir+"/dna_one_"+sz.name+".png", dnaShot(sz, &s, st))
	}
}

// The helix stands upright, leaning right at the top, at every size — and is right-handed
// as seen: following a strand across the near face, it climbs from lower left to upper right
// (as an upright right-handed screw thread does), tilt and all.
func TestDNAIsUprightTiltedAndRightHanded(t *testing.T) {
	for _, sz := range dnaShotSizes() {
		c := newDotCanvas(sz.cols*2, sz.rows*4)
		g := dnaFrame(c, sz.an)
		// Up the axis: the top leans right by 10–15°.
		bx, by, _ := g.project(-g.half, 0, 0)
		tx, ty, _ := g.project(g.half, 0, 0)
		lean := math.Atan2((tx-bx)/dnaAspect, by-ty) * 180 / math.Pi
		if lean < 10 || lean > 15 {
			t.Fatalf("%s: axis leans %.1f°, want 10–15° to the right", sz.name, lean)
		}
		// It spans the open height.
		if span := by - ty; span < (g.bottom-g.top)*0.95 {
			t.Fatalf("%s: helix spans %.0f of %.0f dots", sz.name, span, g.bottom-g.top)
		}
		v := &dnaView{g: g}
		for _, tr := range []int{dnaTrA, dnaTrB} {
			for u := -10.0; u < 10; u += 0.05 {
				x0, y0, z0, _ := v.point(tr, u, 1)
				x1, y1, z1, _ := v.point(tr, u+0.05, 1)
				if math.Min(z0, z1) < 0.9*g.r { // only the near face
					continue
				}
				// In the helix's own frame (up the axis, across it), the near face of a
				// right-handed strand climbs as it runs across to the right.
				dx, dy := (x1-x0)/dnaAspect, y1-y0
				along := float64(dx*g.ux) + float64(dy*g.uy) // up the axis
				across := float64(dx*g.vx) + float64(dy*g.vy)
				if along*across <= 0 {
					t.Fatalf("%s strand %d: near face runs %+.2f up, %+.2f across — left-handed", sz.name, tr, along, across)
				}
			}
		}
	}
}

// B-DNA's proportions: ~10.5 pairs a turn, a pitch about 1.8 diameters, and grooves of
// unequal width — measured along the axis between where the two backbones cross the
// helix's front, about 22 Å (major) to 12 Å (minor).
func TestDNAIsBForm(t *testing.T) {
	if r := dnaPerTurn / (2 * dnaRadius); r < 1.7 || r > 1.85 {
		t.Fatalf("pitch/diameter %.2f", r)
	}
	g := dnaFrame(newDotCanvas(368, 176), proseAnchor(184, 2, 40))
	if p := dnaPerTurn * g.b / (2 * g.r); math.Abs(p-dnaPerTurn/(2*dnaRadius)) > 1e-9 {
		t.Fatalf("drawn pitch/diameter %.2f", p)
	}
	v := &dnaView{g: g}
	var cross []float64
	for s := 0; s < 4200; s++ {
		u := float64(s) * 0.005
		for _, tr := range []int{dnaTrA, dnaTrB} {
			a, b := math.Sin(v.phase(tr, u)), math.Sin(v.phase(tr, u+0.005))
			if a <= 0 && b > 0 && math.Cos(v.phase(tr, u)) > 0 {
				cross = append(cross, u)
			}
		}
	}
	sort.Float64s(cross)
	g1, g2 := cross[1]-cross[0], cross[2]-cross[1]
	if math.Abs(g1+g2-dnaPerTurn) > 0.05 {
		t.Fatalf("grooves %.2f + %.2f should make a turn", g1, g2)
	}
	if ratio := math.Max(g1, g2) / math.Min(g1, g2); ratio < 1.6 || ratio > 2.0 {
		t.Fatalf("major/minor groove %.2f, want ~22/12", ratio)
	}
	// The diameter is a good share of the TUI column, and ~2 turns stand in its height.
	if d := 2 * g.r * dnaAspect; d < 0.33*2*proseAnchor(184, 2, 40).r {
		t.Fatalf("diameter %.0f dots in a %.0f-dot column", d, 2*proseAnchor(184, 2, 40).r)
	}
	if turns := (g.bottom - g.top) / (dnaPerTurn * g.b); turns < 1.8 || turns > 4 {
		t.Fatalf("%.1f turns in view", turns)
	}
}

// Every pair is A–T or G–C — a purine (two rings) with a pyrimidine (one) — held by two
// hydrogen bonds or three.
func TestDNAPairsAreComplementary(t *testing.T) {
	for _, seed := range varietySeeds {
		dnaPairsAreComplementary(t, seed)
	}
	// Each showing reads its own stretch of sequence.
	same := 0
	for k := 0; k < 200; k++ {
		if dnaBase(0, k) == dnaBase(replaySeed, k) {
			same++
		}
	}
	if same > 120 {
		t.Fatalf("a varied showing should read a different sequence (%d/200 alike)", same)
	}
}

func dnaPairsAreComplementary(t *testing.T, seed uint32) {
	letters := map[[2]byte]bool{{'A', 'T'}: true, {'T', 'A'}: true, {'G', 'C'}: true, {'C', 'G'}: true}
	at := 0
	for k := -5000; k < 5000; k++ {
		a, b := dnaTrackBase(seed, dnaTrA, k), dnaTrackBase(seed, dnaTrB, k)
		if !letters[[2]byte{dnaLetter(a), dnaLetter(b)}] {
			t.Fatalf("seed %#x pair %d: %c–%c", seed, k, dnaLetter(a), dnaLetter(b))
		}
		if dnaPyrimidine(a) == dnaPyrimidine(b) {
			t.Fatalf("pair %d: two %v", k, dnaPyrimidine(a))
		}
		if a == dnaA || a == dnaT {
			at++
		}
	}
	if at < 4000 || at > 6000 {
		t.Fatalf("AT share %d/10000", at)
	}
}

// draw is a pure function of the scene's state: two draws give the same frame.
func TestDNADrawIsPure(t *testing.T) {
	var mo Motion
	for i := 0; i < 30; i++ {
		mo.Key(false)
		mo.Step(SceneDNA, true)
	}
	mo.Send(SceneDNA, true)
	for i := 0; i < 10; i++ {
		mo.Step(SceneDNA, true)
	}
	a, _ := mo.Frame(SceneDNA, 120, 40, CenteredAnchor(120, 40), nil)
	b, _ := mo.Frame(SceneDNA, 120, 40, CenteredAnchor(120, 40), nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("frame changed without a tick at cell %d", i)
		}
	}
}

func dnaMatCells(cells []Cell, m pixelMat) (n int) {
	for _, c := range cells {
		if c.Bits != 0 && c.Mat == m {
			n++
		}
	}
	return n
}

// Enter, wherever the helix has got to: a photon strikes two adjacent pyrimidines on one
// strand (thymines when there are any) near the middle of the view, the dimer shows violet,
// and the repair ends with the stretch patched.
func TestDNAEnterRepairsAThymineDimer(t *testing.T) {
	tt, all := 0, 0
	for _, seed := range varietySeeds {
		tt += dnaEnterRepairsADimer(t, seed)
		all += 24
	}
	if 2*tt <= all {
		t.Fatalf("thymine dimers should be the commonest: %d of %d", tt, all)
	}
}

func dnaEnterRepairsADimer(t *testing.T, seed uint32) int {
	an := CenteredAnchor(120, 40)
	tt := 0
	for n := 0; n < 24; n++ {
		mo := Motion{Pos: float64(n) * 137.3, Drift: float64(n) * 11, Seed: seed}
		mo.Step(SceneDNA, true)
		mo.Send(SceneDNA, true)
		s := &mo.bio.dna
		var l *dnaLesion
		for i := range s.lesions {
			if s.lesions[i].on {
				l = &s.lesions[i]
			}
		}
		if l == nil {
			t.Fatalf("%d: Enter made no lesion", n)
		}
		b0, b1 := dnaTrackBase(mo.Seed, l.track, l.k), dnaTrackBase(mo.Seed, l.track, l.k+1)
		if !dnaPyrimidine(b0) || !dnaPyrimidine(b1) || l.tt != (b0 == dnaT && b1 == dnaT) {
			t.Fatalf("%d: dimer on %c%c", n, dnaLetter(b0), dnaLetter(b1))
		}
		if l.tt {
			tt++
		}
		if d := l.k - dnaCentre(mo.state(SceneDNA)); d < -9 || d > 9 {
			t.Fatalf("%d: lesion %d pairs from the middle", n, d)
		}
		uv := 0
		for age := 0; age < dnaRpEnd; age++ {
			if age == 8 {
				cells, _ := mo.Frame(SceneDNA, 120, 40, an, nil)
				uv = dnaMatCells(cells, matDNAUV)
				if got := mo.Readout(SceneDNA, nil); got != "UV · thymine dimer" && got != "UV · pyrimidine dimer" {
					t.Fatalf("%d: readout %q", n, got)
				}
			}
			if age == 50 {
				cells, _ := mo.Frame(SceneDNA, 120, 40, an, nil)
				if dnaMatCells(cells, matDNAEnzyme) < 3 {
					t.Fatalf("%d: no repair enzyme or patch to see", n)
				}
			}
			mo.Step(SceneDNA, true)
		}
		if uv < 6 {
			t.Fatalf("%d: only %d violet cells for the dimer", n, uv)
		}
		lo, hi := l.window()
		for k := lo; k <= hi; k++ {
			if !l.patched(k) || l.inGap(k) {
				t.Fatalf("%d: nucleotide %d not patched after the repair", n, k)
			}
		}
		if got := mo.Readout(SceneDNA, nil); !strings.HasPrefix(got, "…") {
			t.Fatalf("%d: readout after the repair %q", n, got)
		}
	}
	// Thymine dimers are the commonest; a varied showing welds a C/T pair now and then.
	if tt < 18 && (seed == 0 || tt < 8) {
		t.Fatalf("seed %#x: only %d of 24 dimers were thymine dimers", seed, tt)
	}
	return tt
}

// The readout is short and alive at any clock, and reads the stretch passing the middle.
func TestDNAReadout(t *testing.T) {
	for _, mo := range []Motion{{}, {Pos: 300, Drift: 30}, {Pos: 2e6, Drift: 5e5}, {Pos: 7e7}} {
		got := mo.Readout(SceneDNA, nil)
		if n := len([]rune(got)); n == 0 || n > 28 {
			t.Fatalf("readout %q (%d runes)", got, n)
		}
	}
	mo := Motion{Pos: 3000}
	c := dnaCentre(mo.state(SceneDNA))
	want := ""
	for k := c - 3; k <= c+3; k++ {
		want += string(dnaLetter(dnaBase(mo.Seed, k)))
	}
	if got := mo.Readout(SceneDNA, nil); !strings.HasPrefix(got, "…"+want+"…") {
		t.Fatalf("readout %q, want the sequence %s", got, want)
	}
	if dnaCount(840) != "840 bp" || dnaCount(1240) != "1,240 bp" || dnaCount(12400) != "12.4 kb" || dnaCount(3.07e6) != "3.07 Mb" {
		t.Fatalf("counts")
	}
}

// Typing screws new sequence into view from below; idle only turns it.
func TestDNATypingScrewsIdleTurns(t *testing.T) {
	var mo Motion
	c0 := dnaCentre(mo.state(SceneDNA))
	for i := 0; i < 200; i++ {
		mo.Step(SceneDNA, true)
	}
	if dnaCentre(mo.state(SceneDNA)) != c0 {
		t.Fatalf("idle drift moved the sequence")
	}
	if dnaMotionAt(mo.state(SceneDNA)).psi == 0 {
		t.Fatalf("idle drift should turn the helix")
	}
	for i := 0; i < 200; i++ {
		mo.Key(false)
		mo.Step(SceneDNA, true)
	}
	if dnaCentre(mo.state(SceneDNA)) <= c0+5 {
		t.Fatalf("typing should screw new sequence in (centre %d → %d)", c0, dnaCentre(mo.state(SceneDNA)))
	}
}

// Calm and smooth: at rest it barely moves; typing drives it visibly but without strobing.
func TestDNAMovesCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range dnaShotSizes() {
		g := dnaFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		for _, tc := range []struct {
			vel, maxMove, maxFlip float64
		}{{0, 0.6, 0.12}, {MaxVel, 2.2, 0.33}} {
			for _, start := range []float64{0, 777, 5e4} {
				mo := Motion{Pos: start}
				for i := 0; i < 20; i++ {
					mo.Vel = tc.vel
					mo.Step(SceneDNA, true)
				}
				prev, _ := mo.Frame(SceneDNA, sz.cols, sz.rows, sz.an, nil)
				var flips, lit, worst float64
				for k := 0; k < 20; k++ {
					m0 := dnaMotionAt(mo.state(SceneDNA))
					mo.Vel = tc.vel
					mo.Step(SceneDNA, true)
					m1 := dnaMotionAt(mo.state(SceneDNA))
					turn := math.Abs(wrapModF(m1.psi-m0.psi+math.Pi, 2*math.Pi) - math.Pi)
					worst = math.Max(worst, math.Max(turn*g.r*dnaAspect, (m1.z-m0.z)*g.b))
					cells, _ := mo.Frame(SceneDNA, sz.cols, sz.rows, sz.an, nil)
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
					t.Errorf("%s vel %.1f: moves %.2f dots a tick, want at most %.1f", sz.name, tc.vel, worst, tc.maxMove)
				}
				if share := flips / lit; share > tc.maxFlip {
					t.Errorf("%s vel %.1f: %.0f%% of lit cells change every tick", sz.name, tc.vel, share*100)
				}
				if start == 0 {
					t.Logf("%s vel %.1f: %.2f dots/tick, %.0f%% cells change", sz.name, tc.vel, worst, flips/lit*100)
				}
			}
		}
	}
}

// TestDNALongReplay writes a long dna replay — typing in bursts, Enter now and then — to
// compare the wasm build with native byte for byte (the shared replay is only 70 ticks):
//
//	DXH_DNA_REPLAY=/tmp/dna-native.bin go test ./internal/pixel -run TestDNALongReplay
func TestDNALongReplay(t *testing.T) {
	path := os.Getenv("DXH_DNA_REPLAY")
	if path == "" {
		t.Skip("set DXH_DNA_REPLAY=<file>")
	}
	var b []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 900; s++ {
			if s%60 < 35 {
				mo.Key(false)
				if s%3 == 0 {
					mo.Key(s%9 == 0)
				}
			}
			if s%137 == 40 {
				mo.Send(SceneDNA, true)
			}
			mo.Step(SceneDNA, true)
			cells, _ := mo.Frame(SceneDNA, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat))
			}
			caption, fig := mo.Status(SceneDNA, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkDNAFrame(b *testing.B) {
	mo := Motion{Pos: 300, Drift: 30, Vel: 2}
	mo.Send(SceneDNA, true)
	for i := 0; i < 10; i++ {
		mo.Step(SceneDNA, true)
	}
	an := CenteredAnchor(184, 44)
	for i := 0; i < b.N; i++ {
		mo.Frame(SceneDNA, 184, 44, an, nil)
	}
}
