package pixel

import (
	"image"
	"image/draw"
	"math"
	"os"
	"sort"
	"strconv"
	"testing"
)

// dnaAtPhase is a scene state whose replication cycle is at phase u (no stalls).
func dnaAtPhase(u float64) ambientState {
	return ambientState{pos: u*dnaCycle - dnaStart*dnaCycle + 10*dnaCycle}
}

// dnaCropCols cuts a canvasPNG image down to terminal columns [from, to).
func dnaCropCols(img *image.RGBA, from, to int) *image.RGBA {
	r := image.Rect(from*8, 0, to*8, img.Bounds().Dy())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), img, r.Min, draw.Src)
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
	crop       [2]int
}

func dnaShotSizes() []dnaShotSize {
	return []dnaShotSize{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 40), [2]int{118, 184}},
		{"narrow", 100, 30, proseAnchor(100, 2, 27), [2]int{0, 100}},
	}
}

// TestDNAStrip renders time strips of the dna scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/bio-dna go test ./internal/pixel -run TestDNAStrip
//
// a full replication cycle, an idle stretch and the Enter event, at gallery size, in the TUI's
// right-hand column, and on a narrow terminal.
func TestDNAStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range dnaShotSizes() {
		shot := func(draw func(c *dotCanvas)) *image.RGBA {
			c := newDotCanvas(sz.cols*2, sz.rows*4)
			draw(c)
			return dnaCropCols(canvasPNG(c), sz.crop[0], sz.crop[1])
		}
		// A whole cycle.
		var cycle []*image.RGBA
		for _, u := range []float64{0.02, 0.12, 0.25, 0.4, 0.55, 0.7, 0.8, 0.88, 0.94} {
			var s dnaBio
			st := dnaAtPhase(u)
			cycle = append(cycle, shot(func(c *dotCanvas) { s.draw(c, sz.an, st, 0) }))
		}
		per := 3
		if sz.name == "column" {
			per = 5
		}
		writePNG(t, dir+"/dna_cycle_"+sz.name+".png", dnaGrid(cycle, per))

		// Idle: a few seconds apart, then typing.
		var idle []*image.RGBA
		mo := Motion{Pos: 100}
		for i := 0; i < 6; i++ {
			for k := 0; k < 12; k++ {
				if i >= 3 {
					mo.Key(false)
				}
				mo.Step(SceneDNA, true)
			}
			idle = append(idle, shot(func(c *dotCanvas) { mo.bio.dna.draw(c, sz.an, mo.state(SceneDNA), mo.Tick) }))
		}
		writePNG(t, dir+"/dna_idle_"+sz.name+".png", dnaGrid(idle, per))

		// Enter, frame by frame.
		var ev []*image.RGBA
		mo = Motion{Pos: 100}
		for i := 0; i < 40; i++ {
			mo.Step(SceneDNA, true)
		}
		mo.Send(SceneDNA, true)
		for age := 0; age <= dnaRpEnd; age++ {
			switch age {
			case 0, 2, 4, 6, 10, 14, 20, 26, 30, 34, 38, 42, 48, 54, 62, 70:
				ev = append(ev, shot(func(c *dotCanvas) { mo.bio.dna.draw(c, sz.an, mo.state(SceneDNA), mo.Tick) }))
			}
			mo.Step(SceneDNA, true)
		}
		en := 2
		if sz.name == "column" {
			en = 4
		}
		writePNG(t, dir+"/dna_enter_"+sz.name+"_a.png", dnaGrid(ev[:8], en))
		writePNG(t, dir+"/dna_enter_"+sz.name+"_b.png", dnaGrid(ev[8:], en))
	}
}

// TestDNAOne writes one frame at cycle phase DXH_BIO_U (and Enter age DXH_BIO_AGE) per size.
func TestDNAOne(t *testing.T) {
	dir, us := os.Getenv("DXH_BIO_STRIP"), os.Getenv("DXH_BIO_U")
	if dir == "" || us == "" {
		t.Skip("set DXH_BIO_STRIP and DXH_BIO_U")
	}
	u, _ := strconv.ParseFloat(us, 64)
	for _, sz := range dnaShotSizes() {
		var s dnaBio
		st := dnaAtPhase(u)
		if a := os.Getenv("DXH_BIO_AGE"); a != "" {
			s.send(st, 0)
			n, _ := strconv.Atoi(a)
			for i := 0; i < n; i++ {
				s.advance(st, i)
			}
		}
		c := newDotCanvas(sz.cols*2, sz.rows*4)
		s.draw(c, sz.an, st, 0)
		writePNG(t, dir+"/dna_one_"+sz.name+".png", dnaCropCols(canvasPNG(c), sz.crop[0], sz.crop[1]))
	}
}

// The helix is right-handed as seen on screen, upright or lying down: upright, its near
// strand climbs from lower left to upper right; lying down (turned a quarter clockwise), it
// runs from upper left to lower right.
func TestDNAIsRightHanded(t *testing.T) {
	for _, sz := range []struct {
		cols, rows int
		an         spaceAnchor
		upright    bool
	}{{184, 44, proseAnchor(184, 2, 40), true}, {120, 40, CenteredAnchor(120, 40), false}} {
		c := newDotCanvas(sz.cols*2, sz.rows*4)
		g := dnaFrame(c, sz.an)
		if upright := g.uy != 0; upright != sz.upright {
			t.Fatalf("%dx%d: upright=%v, want %v", sz.cols, sz.rows, upright, sz.upright)
		}
		v := &dnaView{g: g}
		m := dnaMol{vis: 1, sep: dnaSep}
		// Strand A is nearest the viewer where its phase is 0: x = 0 with psi = 0.
		x0, y0, z0 := v.point(m, dnaTrA, 10.5-0.15)
		x1, y1, z1 := v.point(m, dnaTrA, 10.5+0.15)
		if z0 < 0.9 || z1 < 0.9 {
			t.Fatalf("expected the near side, z %.2f %.2f", z0, z1)
		}
		if sz.upright {
			// Going up the screen (y falling), x must rise.
			if !((y1-y0)*(x1-x0) < 0) {
				t.Fatalf("upright helix is left-handed: (%.1f,%.1f)→(%.1f,%.1f)", x0, y0, x1, y1)
			}
		} else if !((x1-x0)*(y1-y0) > 0) {
			t.Fatalf("lying helix is left-handed: (%.1f,%.1f)→(%.1f,%.1f)", x0, y0, x1, y1)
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
	v := &dnaView{}
	var cross []float64 // where either backbone passes in front of the axis, over one turn
	for s := 0; s < 4200; s++ {
		x := float64(s) * 0.005
		for _, tr := range []int{dnaTrA, dnaTrB} {
			a, b := math.Sin(v.phase(tr, x)), math.Sin(v.phase(tr, x+0.005))
			if a <= 0 && b > 0 && math.Cos(v.phase(tr, x)) > 0 {
				cross = append(cross, x)
			}
		}
	}
	sort.Float64s(cross)
	if len(cross) < 3 {
		t.Fatalf("crossings %v", cross)
	}
	g1, g2 := cross[1]-cross[0], cross[2]-cross[1]
	major, minor := math.Max(g1, g2), math.Min(g1, g2)
	if math.Abs(g1+g2-dnaPerTurn) > 0.05 {
		t.Fatalf("grooves %.2f + %.2f should make a turn", g1, g2)
	}
	if ratio := major / minor; ratio < 1.6 || ratio > 2.0 {
		t.Fatalf("major/minor groove %.2f, want ~22/12", ratio)
	}
}

// Every pair is A–T or G–C, in the parent and both daughters, and each daughter is one old
// strand and one new: the parent's sequence, copied.
func TestDNAPairsAreComplementaryAndSemiConservative(t *testing.T) {
	letters := map[[2]byte]bool{{'A', 'T'}: true, {'T', 'A'}: true, {'G', 'C'}: true, {'C', 'G'}: true}
	v := &dnaView{}
	for k := 0; k < 40; k++ {
		m := dnaMol{k: k, e: dnaReach, vis: 1, sep: dnaSep}
		for i := 0; i < dnaBP; i++ {
			a := dnaTrackBase(k, dnaTrA, i)
			for _, p := range [][2]int{{dnaTrA, dnaTrB}, {dnaTrA, dnaTrA2}, {dnaTrB, dnaTrB2}} {
				pair := [2]byte{dnaLetter(dnaTrackBase(k, p[0], i)), dnaLetter(dnaTrackBase(k, p[1], i))}
				if !letters[pair] {
					t.Fatalf("molecule %d pair %d: %c–%c", k, i, pair[0], pair[1])
				}
			}
			if dnaTrackBase(k, dnaTrB2, i) != a || dnaTrackBase(k, dnaTrA2, i) != dnaTrackBase(k, dnaTrB, i) {
				t.Fatalf("molecule %d pair %d: a daughter doesn't copy the parent", k, i)
			}
			if v.mat(m, dnaTrA, i) != matDNAStrand || v.mat(m, dnaTrB, i) != matDNAStrand ||
				v.mat(m, dnaTrA2, i) != matDNANew || v.mat(m, dnaTrB2, i) != matDNANew {
				t.Fatalf("each daughter should be one old strand and one new")
			}
			if !m.newAt(dnaTrA2, i) || !m.newAt(dnaTrB2, i) {
				t.Fatalf("molecule %d pair %d: copy unfinished when the forks are done", k, i)
			}
		}
	}
	// The origin is AT-rich.
	at := 0
	for k := 0; k < 200; k++ {
		for i := dnaOrigin - 2; i < dnaOrigin+2; i++ {
			if b := dnaBase(k, i); b == dnaA || b == dnaT {
				at++
			}
		}
	}
	if at < 600 {
		t.Fatalf("origin AT share %d/800", at)
	}
}

// New DNA grows 5'→3' only. So on each side the strand whose 3' end faces the fork leads,
// made continuously right behind it; the other is made in fragments away from the fork:
// each grows from its fork end back towards the origin, the newest is nearest the fork, and
// the nicks between them seal oldest first.
func TestDNALeadingAndLaggingStrands(t *testing.T) {
	// On the right the fork moves towards increasing i: the leading strand must run 5'→3'
	// that way, the lagging strand the other way, and each new strand antiparallel to its
	// template.
	for _, c := range []struct{ i, lead, lag int }{{dnaOrigin + 3, dnaTrB2, dnaTrA2}, {dnaOrigin - 4, dnaTrA2, dnaTrB2}} {
		_, right := dnaSide(c.i)
		if !dnaLeading(c.lead, c.i) || dnaLeading(c.lag, c.i) {
			t.Fatalf("pair %d: wrong strand leads", c.i)
		}
		if dnaPlus(c.lead) != right || dnaPlus(c.lag) == right {
			t.Fatalf("pair %d: leading strand must grow 5'→3' towards its fork", c.i)
		}
	}
	if dnaPlus(dnaTrA) == dnaPlus(dnaTrA2) || dnaPlus(dnaTrB) == dnaPlus(dnaTrB2) || dnaPlus(dnaTrA) == dnaPlus(dnaTrB) {
		t.Fatalf("paired strands must be antiparallel")
	}
	prevQ := math.Inf(1)
	for e := 0.0; e <= dnaReach; e += 0.05 {
		m := dnaMol{e: e}
		var sealed []bool
		for j := 0; j*dnaFrag < dnaReach; j++ {
			sealed = append(sealed, dnaLagHas(j*dnaFrag, e))
		}
		for j := 1; j < len(sealed); j++ {
			if sealed[j] && !sealed[j-1] {
				t.Fatalf("e=%.2f: nick %d sealed before nick %d", e, j, j-1)
			}
		}
		for q := 0; q < dnaBP; q++ {
			i := dnaOrigin + q
			if m.newAt(dnaTrB2, i) != (float64(q)+0.5 < e-dnaLead) {
				t.Fatalf("e=%.2f: leading strand broken at %d", e, q)
			}
			if m.newAt(dnaTrA2, i) && float64(q)+0.5 >= e {
				t.Fatalf("e=%.2f: lagging strand ahead of its fork at %d", e, q)
			}
			// Within a fragment, made from the fork end back: present at r implies r+1…F-1.
			if r := q % dnaFrag; r > 0 && r < dnaFrag-1 && dnaLagHas(q, e) && !dnaLagHas(q+1, e) {
				t.Fatalf("e=%.2f: fragment grows towards the fork at %d", e, q)
			}
		}
		// While it works, the lagging polymerase moves away from the fork.
		q, glow := dnaLagPol(e)
		j := int(math.Floor((e-dnaPrime)/dnaFrag)) - 1
		if j >= 0 && glow == 1 && (e-dnaFragStart(j))*dnaLagSpeed < dnaFrag {
			if q > prevQ+1e-9 && e-dnaFragStart(j) > 0.05 {
				t.Fatalf("e=%.2f: lagging polymerase moved towards the fork while building", e)
			}
			prevQ = q
		} else {
			prevQ = math.Inf(1)
		}
		if q > e+1e-9 {
			t.Fatalf("e=%.2f: lagging polymerase ahead of the fork (%.2f)", e, q)
		}
	}
}

// A fresh clock opens with the bubble open and both forks in view.
func TestDNAOpensMidReplication(t *testing.T) {
	var s dnaBio
	u, k := dnaPhase(s.cycleTime(ambientState{}))
	m := dnaMols(u, k)[0]
	if m.e < 4 || m.e > dnaOrigin-3 || m.enz < 1 {
		t.Fatalf("fresh clock: forks %.1f bp out, enzymes %.2f", m.e, m.enz)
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

// dnaMatCells counts a frame's cells of material m.
func dnaMatCells(cells []Cell, m pixelMat) (n int) {
	for _, c := range cells {
		if c.Bits != 0 && c.Mat == m {
			n++
		}
	}
	return n
}

// Enter, at any point of the cycle: a photon strikes two adjacent pyrimidines on one strand
// (thymines when there are any), the dimer shows violet, the forks wait while the repair
// runs even if you type, and it ends patched with new DNA and the forks moving again.
func TestDNAEnterRepairsAThymineDimer(t *testing.T) {
	an := CenteredAnchor(120, 40)
	for n := 0; n < 24; n++ {
		mo := Motion{Pos: float64(n) * dnaCycle / 24}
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
			t.Fatalf("phase %d/24: Enter made no lesion", n)
		}
		b0, b1 := dnaTrackBase(l.k, l.track, l.i), dnaTrackBase(l.k, l.track, l.i+1)
		if !dnaPyrimidine(b0) || !dnaPyrimidine(b1) || l.tt != (b0 == dnaT && b1 == dnaT) {
			t.Fatalf("phase %d/24: dimer on %c%c", n, dnaLetter(b0), dnaLetter(b1))
		}
		if !l.tt {
			t.Logf("phase %d/24: no TT in reach, a %c%c dimer", n, dnaLetter(b0), dnaLetter(b1))
		}
		u0, k0 := dnaPhase(s.cycleTime(mo.state(SceneDNA)))
		uvSeen := 0
		for age := 0; age < dnaRpEnd; age++ {
			if age == 8 {
				cells, _ := mo.Frame(SceneDNA, 120, 40, an, nil)
				uvSeen = dnaMatCells(cells, matDNAUV)
				if got := mo.Readout(SceneDNA, nil); got != "UV · thymine dimer" && got != "UV · pyrimidine dimer" {
					t.Fatalf("phase %d/24: readout %q", n, got)
				}
			}
			mo.Key(false) // typing doesn't hurry the forks past a lesion
			mo.Step(SceneDNA, true)
		}
		if uvSeen < 4 {
			t.Fatalf("phase %d/24: only %d violet cells for the dimer", n, uvSeen)
		}
		u1, k1 := dnaPhase(s.cycleTime(mo.state(SceneDNA)))
		if l.k == k0 && u0 < dnaPartFrom-0.05 && (k1 != k0 || math.Abs(u1-u0) > 0.02) {
			t.Fatalf("phase %d/24: the forks ran on during the repair (%.3f → %.3f)", n, u0, u1)
		}
		lo, hi := l.window()
		for i := lo; i <= hi; i++ {
			if !l.patched(i) || l.inGap(i) {
				t.Fatalf("phase %d/24: pair %d not patched after the repair", n, i)
			}
		}
		if got := mo.Readout(SceneDNA, nil); got == "" || got == "ligase · repaired" {
			t.Fatalf("phase %d/24: readout after the repair %q", n, got)
		}
		before := s.cycleTime(mo.state(SceneDNA))
		mo.Key(false)
		mo.Step(SceneDNA, true)
		mo.Step(SceneDNA, true)
		if s.cycleTime(mo.state(SceneDNA)) <= before {
			t.Fatalf("phase %d/24: forks still stalled after the repair", n)
		}
	}
}

// The readout is short and alive at any clock, and reads the leading strand just made.
func TestDNAReadout(t *testing.T) {
	for _, mo := range []Motion{{}, {Pos: 300, Drift: 30}, {Pos: 2e6, Drift: 5e5}, {Pos: 7e7}} {
		got := mo.Readout(SceneDNA, nil)
		if n := len([]rune(got)); n == 0 || n > 28 {
			t.Fatalf("readout %q (%d runes)", got, n)
		}
	}
	if dnaCount(840) != "840 bp" || dnaCount(1240) != "1,240 bp" || dnaCount(12400) != "12.4 kb" || dnaCount(3.07e6) != "3.07 Mb" {
		t.Fatalf("counts: %s %s %s %s", dnaCount(840), dnaCount(1240), dnaCount(12400), dnaCount(3.07e6))
	}
}

// Calm and smooth: at rest it barely moves; typing drives it visibly but without strobing.
func TestDNAMovesCalmlyAndSmoothly(t *testing.T) {
	for _, sz := range dnaShotSizes() {
		g := dnaFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		for _, tc := range []struct {
			vel, maxMove, maxFlip float64
		}{{0, 0.6, 0.12}, {MaxVel, 2.2, 0.3}} {
			mo := Motion{Pos: 50}
			for i := 0; i < 20; i++ {
				mo.Vel = tc.vel
				mo.Step(SceneDNA, true)
			}
			prev, _ := mo.Frame(SceneDNA, sz.cols, sz.rows, sz.an, nil)
			var flips, lit, worst float64
			for k := 0; k < 30; k++ {
				st0 := mo.state(SceneDNA)
				mo.Vel = tc.vel
				mo.Step(SceneDNA, true)
				st1 := mo.state(SceneDNA)
				d := dnaClock(st1) - dnaClock(st0)
				fork := float64(d/dnaCycle/(dnaForkEnd-dnaFire)*dnaReach) * g.b
				spin := math.Abs(wrapModF(dnaTurn(st1)-dnaTurn(st0)+math.Pi, 2*math.Pi)-math.Pi) * g.rl
				worst = math.Max(worst, math.Max(fork, spin))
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
				t.Fatalf("%s vel %.1f: moves %.2f dots a tick, want at most %.1f", sz.name, tc.vel, worst, tc.maxMove)
			}
			if share := flips / lit; share > tc.maxFlip {
				t.Fatalf("%s vel %.1f: %.0f%% of lit cells change every tick", sz.name, tc.vel, share*100)
			}
			t.Logf("%s vel %.1f: %.2f dots/tick, %.0f%% cells change", sz.name, tc.vel, worst, flips/lit*100)
		}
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

// Enter always finds a site: every molecule, every phase.
func TestDNAEnterAlwaysStrikes(t *testing.T) {
	miss, tt, total := 0, 0, 0
	for k := 0; k < 300; k++ {
		for p := 0; p < 48; p++ {
			var s dnaBio
			st := ambientState{pos: (float64(k)+float64(p)/48)*dnaCycle - dnaStart*dnaCycle + 0.5, event: pixelEventTicks}
			st.eventPos = st.pos
			l, ok := s.strike(st)
			total++
			if !ok {
				miss++
				continue
			}
			if l.tt {
				tt++
			}
		}
	}
	t.Logf("%d misses, %d TT of %d", miss, tt, total)
	if miss > 0 {
		t.Fatalf("Enter found no site %d times in %d", miss, total)
	}
}

// TestDNALongReplay writes a long dna replay — several whole cycles, typing in bursts, Enter
// at different phases — to compare the wasm build with native byte for byte (the shared
// replay only covers 70 ticks):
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
			dnaReplayInput(&mo, s)
			cells, _ := mo.Frame(SceneDNA, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat))
			}
			cap, fig := mo.Status(SceneDNA, nil)
			b = append(b, []byte(cap+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// dnaReplayInput is the long replay's script for tick s (mirrored in the node script).
func dnaReplayInput(mo *Motion, s int) {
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
}

// Calm all the way round: at every phase of the cycle, resting or flat out, and during a
// repair, few cells change from one tick to the next and the slide-in stays gentle.
func TestDNACalmAllCycleLong(t *testing.T) {
	for _, sz := range dnaShotSizes() {
		g := dnaFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an)
		for _, vel := range []float64{0, MaxVel} {
			for p := 0; p < 32; p++ {
				for _, enter := range []bool{false, true} {
					mo := Motion{Pos: float64(p)/32*dnaCycle + 3*dnaCycle}
					mo.Step(SceneDNA, true)
					if enter {
						mo.Send(SceneDNA, true)
						for i := 0; i < 40; i++ { // into the slow middle of the repair
							mo.Step(SceneDNA, true)
						}
					}
					prev, _ := mo.Frame(SceneDNA, sz.cols, sz.rows, sz.an, nil)
					var flips, lit float64
					parting := false
					for k := 0; k < 8; k++ {
						u0, k0 := dnaPhase(mo.bio.dna.cycleTime(mo.state(SceneDNA)))
						mo.Vel = vel
						mo.Step(SceneDNA, true)
						u1, k1 := dnaPhase(mo.bio.dna.cycleTime(mo.state(SceneDNA)))
						if k1 == k0 && u1 > dnaPartFrom {
							// The daughters drifting apart and the parent sliding in move
							// whole molecules, so most cells change; bound the motion instead.
							parting = true
							a, b := dnaMols(u0, k0), dnaMols(u1, k1)
							if d := math.Abs(b[0].sep-a[0].sep) * g.rl; d > 1.5 {
								t.Fatalf("%s vel %.1f: the daughters part %.2f dots a tick", sz.name, vel, d)
							}
							if len(a) == 2 && len(b) == 2 {
								if d := math.Abs(b[1].shift-a[1].shift) * g.b; d > 2 {
									t.Fatalf("%s vel %.1f: the new parent slides %.2f dots a tick", sz.name, vel, d)
								}
							}
						}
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
					limit := 0.15
					if vel > 0 {
						limit = 0.33
					}
					if share := flips / lit; share > limit && !(parting && vel > 0) {
						t.Errorf("%s vel %.1f phase %d/32 enter=%v: %.0f%% of lit cells change a tick", sz.name, vel, p, enter, share*100)
					}
				}
			}
		}
	}
}
