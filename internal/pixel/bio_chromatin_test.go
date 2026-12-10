package pixel

import (
	"image"
	"image/draw"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// chrCropCells cuts a canvasPNG image down to terminal columns [c0, c1) and rows [r0, r1).
func chrCropCells(img *image.RGBA, c0, c1, r0, r1 int) *image.RGBA {
	r := image.Rect(c0*8, r0*16, c1*8, r1*16).Intersect(img.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), img, r.Min, draw.Src)
	return out
}

// chrUpscale enlarges an image by n, for judging detail.
func chrUpscale(img *image.RGBA, n int) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*n, b.Dy()*n))
	for y := 0; y < b.Dy()*n; y++ {
		for x := 0; x < b.Dx()*n; x++ {
			out.Set(x, y, img.At(b.Min.X+x/n, b.Min.Y+y/n))
		}
	}
	return out
}

// chrGrid lays frames out in rows of n.
func chrGrid(imgs []*image.RGBA, n int) *image.RGBA {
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

type chrShotSize struct {
	name       string
	cols, rows int
	an         spaceAnchor
	crop       [2]int // columns shown
}

// chrShotSizes are the gallery, the TUI's right-hand column and a narrow terminal.
func chrShotSizes() []chrShotSize {
	return []chrShotSize{
		{"gallery", 120, 40, CenteredAnchor(120, 40), [2]int{0, 120}},
		{"column", 184, 44, proseAnchor(184, 2, 40), [2]int{118, 184}},
		{"narrow", 100, 30, proseAnchor(100, 2, 27), [2]int{0, 100}},
	}
}

// chrClockFor is a clock (on the way out) at which the flight is at level L.
func chrClockFor(L float64) float64 {
	lo, hi := 0.0, chrCycle*(0.5-chrHold)
	for i := 0; i < 80; i++ {
		mid := (lo + hi) / 2
		if chrLevelAt(mid) < L {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

func chrShot(sz chrShotSize, s *chromatinBio, st ambientState) *image.RGBA {
	c := newDotCanvas(sz.cols*2, sz.rows*4)
	s.draw(c, sz.an, st, 0)
	return chrCropCells(canvasPNG(c), sz.crop[0], sz.crop[1], 0, sz.rows)
}

// TestChromatinStrip renders the chromatin scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/mol-chromatin go test ./internal/pixel -run TestChromatinStrip
//
// one frame per level, frames across every transition, Enter's label landing and then seen
// at every level, at gallery size, in the TUI's right-hand column and on a narrow terminal,
// plus a 3× crop of the nucleosome.
func TestChromatinStrip(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sz := range chrShotSizes() {
		per := 3
		if sz.name == "column" {
			per = 6
		}
		var levels []*image.RGBA
		for L := 0; L <= 5; L++ {
			var s chromatinBio
			levels = append(levels, chrShot(sz, &s, ambientState{pos: chrClockFor(float64(L))}))
		}
		writePNG(t, dir+"/chromatin_levels_"+sz.name+".png", chrGrid(levels, per))
		if sz.name != "narrow" {
			for i := 0; i < 5; i++ {
				var tr []*image.RGBA
				for _, f := range []float64{0.15, 0.3, 0.42, 0.5, 0.58, 0.7, 0.85} {
					var s chromatinBio
					tr = append(tr, chrShot(sz, &s, ambientState{pos: chrClockFor(float64(i) + f)}))
				}
				writePNG(t, dir+"/chromatin_trans"+strconv.Itoa(i)+"_"+sz.name+".png", chrGrid(tr, 7))
			}
		}
		// Enter: the label landing on the helix, then seen at every level.
		var ev []*image.RGBA
		for _, age := range []int{0, 3, 6, 10, 16, 30} {
			s := chromatinBio{label: chrLabel{on: true, age: age}}
			ev = append(ev, chrShot(sz, &s, ambientState{pos: chrClockFor(0.05)}))
		}
		for L := 1; L <= 5; L++ {
			s := chromatinBio{label: chrLabel{on: true, age: 40}}
			ev = append(ev, chrShot(sz, &s, ambientState{pos: chrClockFor(float64(L))}))
		}
		writePNG(t, dir+"/chromatin_enter_"+sz.name+".png", chrGrid(ev, per*2))
	}
	// The nucleosome close up.
	sz := chrShotSizes()[0]
	var s chromatinBio
	still := chrShot(sz, &s, ambientState{pos: chrClockFor(1)})
	b := still.Bounds()
	zoom := chrCropCells(still, b.Dx()/8/2-22, b.Dx()/8/2+22, sz.rows/2-12, sz.rows/2+12)
	writePNG(t, dir+"/chromatin_zoom_nucleosome.png", chrUpscale(zoom, 3))
	// The chromosome's centromere close up (kinetochores, the pinch, the bands).
	still = chrShot(sz, &chromatinBio{}, ambientState{pos: chrClockFor(5)})
	zoom = chrCropCells(still, 120/2-16, 120/2+16, 40/2-12, 40/2+12)
	writePNG(t, dir+"/chromatin_zoom_chromosome.png", chrUpscale(zoom, 3))
}

// TestChromatinOne writes one frame per size at level DXH_CHR_L (and spin offset DXH_CHR_T,
// label age DXH_CHR_AGE).
func TestChromatinOne(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	ls := os.Getenv("DXH_CHR_L")
	if dir == "" || ls == "" {
		t.Skip("set DXH_BIO_STRIP and DXH_CHR_L")
	}
	L, _ := strconv.ParseFloat(ls, 64)
	dt, _ := strconv.ParseFloat(os.Getenv("DXH_CHR_T"), 64)
	var shots []*image.RGBA
	for _, sz := range chrShotSizes() {
		var s chromatinBio
		if a := os.Getenv("DXH_CHR_AGE"); a != "" {
			n, _ := strconv.Atoi(a)
			s.label = chrLabel{on: true, age: n}
		}
		shots = append(shots, chrShot(sz, &s, ambientState{drift: dt / chrIdleRate, pos: chrClockFor(L)}))
	}
	writePNG(t, dir+"/chromatin_one_gallery.png", shots[0])
	writePNG(t, dir+"/chromatin_one_column.png", shots[1])
	writePNG(t, dir+"/chromatin_one_narrow.png", shots[2])
}

// TestChromatinTurns writes level DXH_CHR_L at size DXH_CHR_SIZE (gallery, column, narrow)
// at four turns of its spin (whole cycles apart, so the level is the same).
func TestChromatinTurns(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	ls := os.Getenv("DXH_CHR_L")
	if dir == "" || ls == "" {
		t.Skip("set DXH_BIO_STRIP and DXH_CHR_L")
	}
	L, _ := strconv.ParseFloat(ls, 64)
	sz := chrShotSizes()[0]
	for _, s := range chrShotSizes() {
		if s.name == os.Getenv("DXH_CHR_SIZE") {
			sz = s
		}
	}
	var shots []*image.RGBA
	for i := 0; i < 4; i++ {
		var s chromatinBio
		shots = append(shots, chrShot(sz, &s, ambientState{pos: chrClockFor(L) + float64(i)*chrCycle}))
	}
	writePNG(t, dir+"/chromatin_turns.png", chrGrid(shots, 2))
}

// The flight goes out from the helix to the chromosome and back in, lingering on each level,
// and loops seamlessly: no jump anywhere, including across the cycle's end.
func TestChromatinFlightLoopsSeamlessly(t *testing.T) {
	if L := chrLevelAt(0); L != 0 {
		t.Fatalf("a fresh clock should open on the helix, L=%.3f", L)
	}
	prev := chrLevelAt(0)
	peak, out := 0.0, true
	for i := 1; i <= 36000; i++ {
		c := float64(i) * chrCycle / 36000
		L := chrLevelAt(c)
		if math.Abs(L-prev) > 0.004 {
			t.Fatalf("clock %.1f: level jumps %.4f → %.4f", c, prev, L)
		}
		if out && L < prev-1e-9 {
			out = false
		}
		if !out && L > prev+1e-9 {
			t.Fatalf("clock %.1f: the dive back in turned round", c)
		}
		peak = math.Max(peak, L)
		prev = L
	}
	if peak < 5-1e-9 || prev > 1e-9 {
		t.Fatalf("should reach the chromosome (peak %.3f) and come home (end %.3f)", peak, prev)
	}
	// Seen through the readout: every level in order on the way out.
	want := []string{"double helix", "nucleosome", "beads on a string", "30 nm fibre", "loops on a scaffold", "chromosome"}
	seen := 0
	for c := 0.0; c < chrCycle/2; c += 1 {
		name := chrLevelName(chrLevelAt(c))
		if seen+1 < len(want) && strings.HasPrefix(name, want[seen+1]) {
			seen++
		}
	}
	if seen != len(want)-1 {
		t.Fatalf("the flight out reached only %q", want[seen])
	}
}

// The readout names the level and its scale (or the label), at most 28 characters, and the
// toast mentions Enter.
func TestChromatinReadoutAndToast(t *testing.T) {
	var s chromatinBio
	for c := 0.0; c < chrCycle; c += 7 {
		got := s.readout(ambientState{pos: c}, 0)
		if n := utf8.RuneCountInString(got); n == 0 || n > 28 {
			t.Fatalf("clock %.0f: readout %q is %d characters", c, got, n)
		}
	}
	s.send(ambientState{}, 0)
	if got := s.readout(ambientState{}, 0); !strings.Contains(got, "GFP") || utf8.RuneCountInString(got) > 28 {
		t.Fatalf("label readout %q", got)
	}
	for i := 0; i < chrLabelSay; i++ {
		s.advance(ambientState{}, i)
	}
	if got := s.readout(ambientState{}, 0); got != "double helix · 2 nm" {
		t.Fatalf("after the label settles the readout is the level again, got %q", got)
	}
	if !strings.Contains(chromatinToast, "Enter") || !strings.HasPrefix(chromatinToast, "✦ chromatin · ") {
		t.Fatalf("toast %q", chromatinToast)
	}
	for L, want := range map[float64]string{0: "double helix · 2 nm", 1: "nucleosome · 11 nm", 2: "beads on a string · 10 nm", 3: "30 nm fibre", 4: "loops on a scaffold · 300 nm", 5: "chromosome · 1.4 µm"} {
		if got := chrLevelName(L); got != want {
			t.Fatalf("level %v: %q, want %q", L, got, want)
		}
	}
}

// The nucleosome: 147 bp in ~1.65 turns of a left-handed superhelix (radius ~4.2 nm, pitch
// ~2.4 nm) round an octamer, H3 at the dyad and H2A–H2B out on the flanks on both faces, H1
// outside the octamer on the dyad; the linker DNA a right-handed double helix.
func TestChromatinNucleosomeFacts(t *testing.T) {
	if chrWrapBP != 147 || chrHalfWrap*2+1 != chrWrapBP || chrWrapTurn != 1.65 {
		t.Fatalf("wrap %d bp, %v turns", chrWrapBP, chrWrapTurn)
	}
	if math.Abs(chrShR-4.18) > 0.1 || math.Abs(chrShPitch-2.39) > 0.1 {
		t.Fatalf("superhelix radius %.2f, pitch %.2f", chrShR, chrShPitch)
	}
	ch := new(chrChain)
	ch.build(0, 0)
	for _, j := range []int{-3, 0, 2} {
		n := ch.n(j)
		// Turning from d towards e (anticlockwise about a, since d × e = a) the DNA moves down
		// a: left-handed.
		p0, _, _ := n.wrap(-chrHalfWrap)
		p1, _, _ := n.wrap(chrHalfWrap)
		turns := (chrPsi(chrHalfWrap) - chrPsi(-chrHalfWrap)) / (2 * math.Pi)
		if math.Abs(turns-1.65) > 1e-9 {
			t.Fatalf("wrap turns %.3f", turns)
		}
		if drop := p1.sub(p0).dot(n.a); drop >= 0 {
			t.Fatalf("nucleosome %d: superhelix is right-handed (rises %.2f along a)", j, drop)
		}
		if d := n.d.cross(n.e).sub(n.a).length(); d > 1e-9 {
			t.Fatalf("nucleosome %d: frame not right-handed", j)
		}
		// The linker DNA: strands wind anticlockwise about the axis as base pairs count on.
		for b := float64(j*chrRepeat) + 80; b < float64(j*chrRepeat)+150; b += 7 {
			p, tt, nn := ch.axis(b)
			_ = p
			r0 := nn.mul(math.Cos(chrPhase(b, chrTrB))).madd(tt.cross(nn), math.Sin(chrPhase(b, chrTrB)))
			_, tt1, nn1 := ch.axis(b + 0.5)
			r1 := nn1.mul(math.Cos(chrPhase(b+0.5, chrTrB))).madd(tt1.cross(nn1), math.Sin(chrPhase(b+0.5, chrTrB)))
			if r0.cross(r1).dot(tt) <= 0 {
				t.Fatalf("linker at bp %.0f: helix is left-handed", b)
			}
		}
	}
	// The octamer's layout, both faces.
	for _, face := range []float64{1, -1} {
		if m, _ := chrHistone(0.01*face, face); m != matChrH3 {
			t.Fatalf("face %v: the dyad should be H3", face)
		}
		for _, want := range []struct {
			f   float64
			mat pixelMat
		}{{0.3, matChrH4}, {0.52, matChrH2B}, {0.8, matChrH2A}} {
			// The angle round from the dyad that this face's gyre reaches at share f.
			ang := float64(want.f*math.Pi*chrWrapTurn) * -face
			if m, _ := chrHistone(math.Remainder(ang, 2*math.Pi), face); m != want.mat {
				t.Fatalf("face %v, share %.2f: histone %d, want %d", face, want.f, m, want.mat)
			}
		}
	}
	if chrH1R <= 0 || chrShR+chrDNAR+0.6*chrH1R-chrH1R < chrShR {
		t.Fatalf("H1 should sit outside the wrapped DNA's axis, on the dyad")
	}
	// The 30 nm fibre: six nucleosomes per 11 nm; nucleosome centres within the 30 nm.
	if n := 11 / chrFibreRise; n < 5.5 || n > 6.5 {
		t.Fatalf("%.1f nucleosomes per 11 nm of fibre", n)
	}
	if chrFibreR+5.5 > 16 {
		t.Fatalf("fibre wider than 30 nm")
	}
}

// Folding from beads on a string into the 30 nm fibre, every nucleosome moves in towards the
// fibre's axis and never through it.
func TestChromatinFoldsWithoutCrossingTheAxis(t *testing.T) {
	for j := -chrChainN; j <= chrChainN; j++ {
		for m := 0.0; m <= 1; m += 0.05 {
			tw := lerpF(chrOpenTwist, chrTwist, m)
			c := lerp3(chrOpenNucTw(j, tw).c, chrFibreNucTw(j, tw).c, m)
			q, _, _, _ := chrAnchorAxis(float64(j) * chrFibreRise)
			axis := lerp3(chrMol(0, c.sub(chrTip).dot(chrTipUp), 0), q, m)
			d := c.sub(axis)
			d = d.madd(chrTipUp, -d.dot(chrTipUp))
			if r := d.length(); r < 4.5 {
				t.Fatalf("nucleosome %d at compaction %.2f is %.1f nm from the fibre's axis", j, m, r)
			}
		}
	}
}

// Linker histone H1 shows on the nucleosome at most turns, and the kinetochores on the
// chromosome.
func TestChromatinShowsH1AndKinetochores(t *testing.T) {
	count := func(L, extra float64, mat pixelMat) int {
		var s chromatinBio
		c := newDotCanvas(240, 160)
		s.draw(c, CenteredAnchor(120, 40), ambientState{pos: chrClockFor(L) + extra}, 0)
		n := 0
		for row := 0; row < 40; row++ {
			for col := 0; col < 120; col++ {
				if _, _, m := c.cell(col, row); m == mat {
					n++
				}
			}
		}
		return n
	}
	seen := 0
	for i := 0; i < 6; i++ {
		if count(1, float64(i)*chrCycle, matChrH1) >= 3 {
			seen++
		}
	}
	if seen < 4 {
		t.Fatalf("H1 shows at only %d of 6 turns of the nucleosome", seen)
	}
	if n := count(5, 0, matChrH1); n < 2 {
		t.Fatalf("kinetochores: %d cells", n)
	}
}

// Two draws with nothing between give the same frame; only advance moves the label on.
func TestChromatinDrawIsPure(t *testing.T) {
	an := CenteredAnchor(120, 40)
	for _, L := range []float64{0, 1.5, 2.6, 3.5, 4.5, 5} {
		var s chromatinBio
		st := ambientState{pos: chrClockFor(L), drift: 3}
		a, b := newDotCanvas(240, 160), newDotCanvas(240, 160)
		s.draw(a, an, st, 0)
		s.draw(b, an, st, 9)
		if a.asciiDots() != b.asciiDots() {
			t.Fatalf("level %.1f: two draws differ", L)
		}
	}
}

// Enter's label shows at every level — on the chromosome, once on each sister chromatid.
func TestChromatinLabelShowsAtEveryLevel(t *testing.T) {
	for si, seed := range varietySeeds {
		for _, shift := range []float64{0, -12, -6} {
			if seed == 0 && shift != 0 {
				continue
			}
			for _, sz := range chrShotSizes() {
				if si > 0 && sz.name != "gallery" && shift == 0 {
					continue
				}
				chrLabelAtEveryLevel(t, seed, shift, sz.an, sz.cols, sz.rows)
			}
		}
	}
}

// chrLabelAtEveryLevel checks a label shifted along the linker shows at every level, for a
// showing at seed (whose clock starts elsewhere).
func chrLabelAtEveryLevel(t *testing.T, seed uint32, shift float64, an spaceAnchor, cols, rows int) {
	for _, L := range []float64{0, 0.5, 1, 1.5, 2, 2.5, 3, 3.5, 4, 4.5, 5} {
		s := chromatinBio{label: chrLabel{on: true, age: 60, shift: shift}}
		c := newDotCanvas(cols*2, rows*4)
		s.draw(c, an, ambientState{pos: chrClockFor(L) - chrStart(seed), seed: seed}, 0)
		var xs []int
		for row := 0; row < rows; row++ {
			for col := 0; col < cols; col++ {
				if _, ink, mat := c.cell(col, row); mat == matChrGFP && ink == inkLight {
					xs = append(xs, col)
				}
			}
		}
		if len(xs) == 0 {
			t.Fatalf("seed %#x shift %v, %d columns, level %v: no label in view", seed, shift, cols, L)
		}
		if L == 5 {
			lo, hi := xs[0], xs[0]
			for _, x := range xs {
				lo, hi = min(lo, x), max(hi, x)
			}
			if hi-lo < 6 {
				t.Fatalf("chromosome: want a spot on each sister, label spans columns %d–%d", lo, hi)
			}
		}
	}
}

// The flight is calm and smooth: at rest and typing, through every level and transition, the
// structure moves a dot or two a tick, and most lit cells keep their brightness and colour tick
// to tick — the hand-over from the fibre to the loops (a cross-dissolve) especially. (For
// scale: /pixel dna at rest changes ~5% of its cells a tick; starlings allows 30%.)
func TestChromatinMovesCalmlyAndSmoothly(t *testing.T) {
	an := CenteredAnchor(180, 56)
	c := newDotCanvas(360, 224)
	for _, tc := range []struct {
		vel, maxMove, maxFlip, maxHandover float64
	}{{0, 0.8, 0.25, 0.2}, {2, 2.6, 0.52, 0.45}, {MaxVel, 4, 0.66, 0.6}} {
		worstMove, worstFlip, worstAt, flipAt, handover := 0.0, 0.0, 0.0, 0.0, 0.0
		for i := 0; i < 220; i++ {
			c0 := float64(i) * chrCycle / 2 / 220
			var s chromatinBio
			step := math.Max(tc.vel, float64(warpIdleDrift*chrIdleRate))
			st0 := ambientState{pos: c0}
			st1 := ambientState{pos: c0 + step}
			// Motion: points of the world (round the target) a tick apart, in the world in view.
			s0 := chrSetup(c, an, st0, &s)
			s1 := chrSetup(c, an, st1, &s)
			cams := [2]*chrCam{&s0.camA, &s1.camA}
			if s0.L > 4.2 {
				cams = [2]*chrCam{&s0.camW, &s1.camW}
			}
			var move float64
			n := 0
			for _, d := range [][2]float64{{40, 0}, {-40, 30}, {0, -50}, {25, 25}, {-30, -20}} {
				a := cams[0]
				local := cv3{d[0] / float64(a.k*chrAspect), -d[1] / a.k, 0}
				p := a.t.add(cv3{a.rot[0].x, a.rot[1].x, a.rot[2].x}.mul(local.x)).add(cv3{a.rot[0].y, a.rot[1].y, a.rot[2].y}.mul(local.y))
				x0, y0, _ := a.proj(p)
				x1, y1, _ := cams[1].proj(p)
				move += math.Hypot(x1-x0, y1-y0)
				n++
			}
			L := chrLevelAt(c0)
			if m := move / float64(n); m > worstMove {
				worstMove, worstAt = m, L
			}
			// Brightness or colour flips between consecutive frames (with a label landing, now
			// and then, partway through).
			var mo, mo2 Motion
			mo.Pos, mo2.Pos = c0, c0+step
			if i%5 == 2 {
				mo.bio.chromatin.label = chrLabel{on: true, age: 30}
				mo2.bio.chromatin.label = chrLabel{on: true, age: 31}
			}
			a, _ := mo.Frame(SceneChromatin, 180, 56, an, nil)
			b, _ := mo2.Frame(SceneChromatin, 180, 56, an, nil)
			var lit, flips float64
			for i := range a {
				if a[i].Bits != 0 || b[i].Bits != 0 {
					lit++
					if a[i].Ink != b[i].Ink || a[i].Mat != b[i].Mat {
						flips++
					}
				}
			}
			f := flips / math.Max(lit, 1)
			if f > worstFlip {
				worstFlip, flipAt = f, L
			}
			if L > 3 && L < 4.2 {
				handover = math.Max(handover, f)
			}
		}
		t.Logf("vel %.1f: worst %.2f dots a tick (at level %.2f); worst %.0f%% of lit cells change a tick (at level %.2f), %.0f%% in the fibre→loops hand-over", tc.vel, worstMove, worstAt, worstFlip*100, flipAt, handover*100)
		if worstMove > tc.maxMove {
			t.Fatalf("vel %.1f: moves %.2f dots a tick at level %.2f, want at most %.1f", tc.vel, worstMove, worstAt, tc.maxMove)
		}
		if worstFlip > tc.maxFlip {
			t.Fatalf("vel %.1f: %.0f%% of lit cells change in a tick at level %.2f", tc.vel, worstFlip*100, flipAt)
		}
		if handover > tc.maxHandover {
			t.Fatalf("vel %.1f: %.0f%% of lit cells change in a tick in the hand-over to the loops", tc.vel, handover*100)
		}
	}
}

func TestChromatinMaterialsHaveColours(t *testing.T) {
	for _, m := range []pixelMat{matChrH3, matChrH4, matChrH2A, matChrH2B, matChrShade, matChrH1, matChrFibre, matChrBody, matChrBodyLit, matChrBand, matChrScaffold, matChrGFP} {
		if hex, ok := MatHex(m); !ok || len(hex) != 7 {
			t.Fatalf("material %d has no colour", m)
		}
	}
}

// BenchmarkChromatinFrame draws a frame at each level and mid-transition (DXH_CHR_L picks one).
func BenchmarkChromatinFrame(b *testing.B) {
	an := CenteredAnchor(184, 44)
	Ls := []float64{0, 0.5, 1, 1.5, 2, 2.5, 3, 3.4, 3.6, 4, 4.5, 5}
	if v := os.Getenv("DXH_CHR_L"); v != "" {
		L, _ := strconv.ParseFloat(v, 64)
		Ls = []float64{L}
	}
	for _, L := range Ls {
		b.Run(strconv.FormatFloat(L, 'f', 1, 64), func(b *testing.B) {
			mo := Motion{Pos: chrClockFor(L)}
			for i := 0; i < b.N; i++ {
				mo.Frame(SceneChromatin, 184, 44, an, nil)
			}
		})
	}
}

// TestChromatinTimings logs the frame time across the whole flight at 184×44, full width and
// in the TUI's right-hand column (DXH_CHR_TIMES=1).
func TestChromatinTimings(t *testing.T) {
	if os.Getenv("DXH_CHR_TIMES") == "" {
		t.Skip("set DXH_CHR_TIMES=1")
	}
	for _, an := range []struct {
		name string
		an   spaceAnchor
	}{{"full", CenteredAnchor(184, 44)}, {"column", proseAnchor(184, 2, 40)}} {
		worst, at := 0.0, 0.0
		for L := 0.0; L <= 5.001; L += 0.05 {
			mo := Motion{Pos: chrClockFor(L)}
			mo.Frame(SceneChromatin, 184, 44, an.an, nil)
			const n = 12
			start := time.Now()
			for i := 0; i < n; i++ {
				mo.Frame(SceneChromatin, 184, 44, an.an, nil)
			}
			if ms := float64(time.Since(start).Microseconds()) / 1000 / n; ms > worst {
				worst, at = ms, L
			}
		}
		var fresh Motion
		start := time.Now()
		fresh.Frame(SceneChromatin, 184, 44, an.an, nil)
		t.Logf("%s: worst %.2f ms a frame (at level %.2f); first frame %.2f ms", an.name, worst, at, float64(time.Since(start).Microseconds())/1000)
	}
}

// TestChromatinLongReplay writes frames from a long flight — out to the chromosome and back,
// twice, Enter now and then — for comparing native with the wasm build byte for byte (the
// standard replay only covers the opening seconds):
//
//	DXH_CHR_REPLAY=/tmp/native.bin go test ./internal/pixel -run TestChromatinLongReplay
func TestChromatinLongReplay(t *testing.T) {
	path := os.Getenv("DXH_CHR_REPLAY")
	if path == "" {
		t.Skip("set DXH_CHR_REPLAY=<file>")
	}
	var b []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 3300; s++ {
			if s%400 < 330 {
				mo.Key(false)
				mo.Key(false)
				mo.Key(s%7 == 0)
			}
			if s%290 == 100 {
				mo.Send(SceneChromatin, true)
			}
			mo.Step(SceneChromatin, true)
			if s%11 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneChromatin, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(SceneChromatin, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
