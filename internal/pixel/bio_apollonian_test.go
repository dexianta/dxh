package pixel

import (
	"fmt"
	"image"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// apState is the dive at loop time T (loops from the opening) with nothing typed.
func apState(T float64) ambientState {
	return ambientState{drift: (T - apOpen) * apIdleLoop}
}

func apFrameAt(cols, rows int, an spaceAnchor, st ambientState, s *apollonianBio) *image.RGBA {
	c := newDotCanvas(cols*2, rows*4)
	if s == nil {
		s = &apollonianBio{}
	}
	s.draw(c, an, st, 0)
	return canvasPNG(c)
}

// TestApollonianStripPNG renders the dive for looking at:
//
//	DXH_BIO_STRIP=/tmp/math-apollonian go test ./internal/pixel -run TestApollonianStripPNG
//
// a loop in the gallery (120×40) and its seam, the TUI's column (184×44 with the prose to
// the left), the narrow fallback (100×30), Enter frame by frame, and a 3× crop.
func TestApollonianStripPNG(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir>")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gallery := CenteredAnchor(120, 40)
	var loop []*image.RGBA
	for k := 0; k < 12; k++ {
		loop = append(loop, apFrameAt(120, 40, gallery, apState(float64(k)/12), nil))
	}
	writePNG(t, dir+"/apollonian_loop.png", mbGrid(loop, 4))
	writePNG(t, dir+"/apollonian_open.png", loop[0])
	var seam []*image.RGBA
	for _, T := range []float64{0.9, 0.95, 0.99, 0.999, 1.0, 1.001, 1.01, 1.05} {
		seam = append(seam, apFrameAt(120, 40, gallery, apState(T), nil))
	}
	writePNG(t, dir+"/apollonian_seam.png", mbGrid(seam, 4))
	column := proseAnchor(184, 2, 42)
	narrow := proseAnchor(100, 2, 28)
	var cols []*image.RGBA
	for k := 0; k < 14; k++ {
		img := apFrameAt(184, 44, column, apState(float64(k)/14), nil)
		cols = append(cols, mbCropScale(img, image.Rect(113*8, 0, 184*8, 44*16), 1))
	}
	writePNG(t, dir+"/apollonian_column.png", mbGrid(cols, 7))
	writePNG(t, dir+"/apollonian_column_full.png", apFrameAt(184, 44, column, apState(0.3), nil))
	var nar []*image.RGBA
	for _, T := range []float64{0, 0.3, 0.6, 0.85} {
		nar = append(nar, apFrameAt(100, 30, narrow, apState(T), nil))
	}
	writePNG(t, dir+"/apollonian_narrow.png", mbGrid(nar, 2))
	for _, sz := range []struct {
		name       string
		cols, rows int
		an         spaceAnchor
		crop       image.Rectangle
	}{
		{"gallery", 120, 40, gallery, image.Rectangle{}},
		{"column", 184, 44, column, image.Rect(113*8, 0, 184*8, 44*16)},
	} {
		var shots []*image.RGBA
		for _, T := range []float64{0, 0.45, 2.8} {
			for _, age := range []int{-1, 0, 2, 4, 6, 8, 10, 13, 16} {
				st := apState(T)
				if age >= 0 {
					st.event = pixelEventTicks - age
					st.eventPos = st.pos
					st.drift += float64(age) * warpIdleDrift
				}
				img := apFrameAt(sz.cols, sz.rows, sz.an, st, nil)
				if !sz.crop.Empty() {
					img = mbCropScale(img, sz.crop, 1)
				}
				shots = append(shots, img)
			}
		}
		for k := 0; k < 3; k++ {
			writePNG(t, dir+"/apollonian_enter_"+sz.name+strconv.Itoa(k)+".png", mbGrid(shots[k*9+1:k*9+9], 4))
		}
	}
	var odd []*image.RGBA // Enter on the narrow fallback, and a tall portrait canvas
	for _, age := range []int{2, 6, 10, 14} {
		st := apState(0.3)
		st.event, st.eventPos = pixelEventTicks-age, st.pos
		st.drift += float64(age) * warpIdleDrift
		odd = append(odd, apFrameAt(100, 30, narrow, st, nil))
	}
	writePNG(t, dir+"/apollonian_enter_narrow.png", mbGrid(odd, 2))
	var tall []*image.RGBA
	for _, T := range []float64{0, 0.3, 0.6, 0.9} {
		tall = append(tall, apFrameAt(60, 80, CenteredAnchor(60, 80), apState(T), nil))
	}
	writePNG(t, dir+"/apollonian_tall.png", mbGrid(tall, 4))
	var deep []*image.RGBA
	for _, T := range []float64{1.4, 2.4, 3.4, 4.4, 5.4, 50.4, 9000.4, 1e5 + 0.4} {
		deep = append(deep, apFrameAt(120, 40, gallery, apState(T), nil))
	}
	writePNG(t, dir+"/apollonian_deep.png", mbGrid(deep, 4))
	big := apFrameAt(120, 40, gallery, apState(0.5), nil)
	writePNG(t, dir+"/apollonian_crop.png", mbCropScale(big, image.Rect(300, 160, 660, 480), 3))
}

func TestApollonianFrameTimes(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	an := CenteredAnchor(184, 44)
	t0 := time.Now()
	s0 := &apollonianBio{}
	s0.draw(newDotCanvas(368, 176), an, ambientState{}, 0)
	first := time.Since(t0)
	var worst, sum time.Duration
	worstT, most := 0.0, 0
	const n = 60
	s := &apollonianBio{}
	for k := 0; k < n; k++ {
		T := float64(k) / n
		c := newDotCanvas(368, 176)
		t0 := time.Now()
		s.draw(c, an, apState(T), 0)
		d := time.Since(t0)
		sum += d
		if d > worst {
			worst, worstT = d, T
		}
		most = max(most, len(s.discs))
	}
	t.Logf("184×44: first frame %v, mean %v, worst %v (T=%.2f), up to %d circles", first, sum/n, worst, worstT, most)
}

// apDots draws the dive at state st on a fresh canvas.
func apDots(w, h int, an spaceAnchor, st ambientState) *dotCanvas {
	c := newDotCanvas(w, h)
	(&apollonianBio{}).draw(c, an, st, 0)
	return c
}

// apChanged is the share of lit dots that differ between two canvases.
func apChanged(a, b *dotCanvas) float64 {
	changed, lit := 0, 0
	for i := range a.ink {
		if a.ink[i] != 0 || b.ink[i] != 0 {
			lit++
			if a.ink[i] != b.ink[i] || a.mat[i] != b.mat[i] {
				changed++
			}
		}
	}
	return float64(changed) / float64(max(1, lit))
}

// The dive loops: the frame a hair before a loop ends is the frame the next loop opens with,
// numerals and all (the curvatures carried on by the Apollonian group), at any depth.
func TestApollonianDiveLoopsSeamlessly(t *testing.T) {
	an := CenteredAnchor(120, 40)
	for _, n := range []float64{1, 2, 7, 400} {
		end := apDots(240, 160, an, apState(n-1e-7))
		start := apDots(240, 160, an, apState(n))
		if share := apChanged(end, start); share > 0.01 {
			t.Fatalf("loop %v: %.1f%% of lit dots jump at the seam", n, share*100)
		}
		var s apollonianBio
		if a, b := s.readout(apState(n-1e-7), 0), s.readout(apState(n), 0); a != b {
			t.Fatalf("loop %v: the readout jumps at the seam: %q → %q", n, a, b)
		}
	}
}

// Drawing is a pure function of the state: drawing twice, or with a fresh scene, gives the
// same frame, also during Enter and after visiting another depth.
func TestApollonianDrawIsPure(t *testing.T) {
	an := CenteredAnchor(184, 44)
	for _, T := range []float64{0.1, 0.83, 3.4} {
		st := apState(T)
		st.event, st.eventPos = 9, st.pos
		var s apollonianBio
		a, b, c := newDotCanvas(368, 176), newDotCanvas(368, 176), newDotCanvas(368, 176)
		s.draw(a, an, st, 0)
		s.draw(newDotCanvas(368, 176), an, apState(T+5), 0)
		s.draw(b, an, st, 0)
		(&apollonianBio{}).draw(c, an, st, 0)
		if apChanged(a, b) != 0 || apChanged(a, c) != 0 {
			t.Fatalf("T=%.2f: frames differ", T)
		}
	}
}

// The dive moves calmly: from one tick to the next the picture's edge moves well under a dot
// idle and a few dots typing flat out (zoom and turn together), and the motion is smooth — the
// rings glide outwards: hardly a cell flickers back to what it was a tick before.
func TestApollonianMovesCalmlyAndSmoothly(t *testing.T) {
	an := CenteredAnchor(180, 56)
	fr := apGeometry(newDotCanvas(360, 224), an)
	edge := math.Hypot(fr.bx1-fr.bx0, fr.by1-fr.by0) / 2 // the canvas's corner, from its middle
	for _, tc := range []struct {
		name       string
		vel, start float64
		maxMove    float64
	}{{"idle", 0, 0.3, 0.6}, {"idle", 0, 0.1, 0.6}, {"idle", 0, 0.5, 0.6}, {"idle", 0, 0.7, 0.6}, {"idle", 0, 0.85, 0.6}, {"idle at the seam", 0, 0.999, 0.6}, {"typing", MaxVel, 0.3, 3.4}, {"typing gently", 1.2, 0.6, 2}} {
		mo := Motion{Drift: apState(tc.start).drift}
		mo.Vel = tc.vel
		mo.Step(SceneApollonian, true)
		_, f0 := apClock(mo.state(SceneApollonian))
		var frames [][]Cell
		var move float64
		for k := 0; k < 14; k++ {
			mo.Vel = tc.vel
			mo.Step(SceneApollonian, true)
			_, f1 := apClock(mo.state(SceneApollonian))
			df := wrapModF(f1-f0, 1)
			f0 = f1
			// One tick of the flow: a zoom by e^(−df·lnScale), turning by df·turn.
			zoom := mbExp(float64(-df * apCoxeter.lnScale))
			sn, cs := mbSinCos(float64(df * apCoxeter.turn))
			move = math.Max(move, edge*math.Hypot(zoom*cs-1, zoom*sn))
			cells, _ := mo.Frame(SceneApollonian, 180, 56, an, nil)
			frames = append(frames, cells)
		}
		var flicker, lit float64
		for k := 2; k < len(frames); k++ {
			a, b, c := frames[k-2], frames[k-1], frames[k]
			for j := range c {
				if c[j].Bits != 0 {
					lit++
					if a[j].Bits == c[j].Bits && b[j].Bits != c[j].Bits {
						flicker++
					}
				}
			}
		}
		t.Logf("%s: the corner moves %.2f dots a tick; %.1f%% of lit cells flicker", tc.name, move, flicker/lit*100)
		if move > tc.maxMove {
			t.Fatalf("%s: the picture's corner moves %.2f dots a tick, want at most %.1f", tc.name, move, tc.maxMove)
		}
		if flicker/lit > 0.02 {
			t.Fatalf("%s: %.1f%% of lit cells flicker back and forth", tc.name, flicker/lit*100)
		}
	}
}

// The readout fits the HUD everywhere along the dive, deep down and during Enter; the toast
// names Enter.
func TestApollonianReadoutAndToast(t *testing.T) {
	if !strings.Contains(apollonianToast, "Enter") || !strings.HasPrefix(apollonianToast, "✦ apollonian · ") {
		t.Fatalf("toast %q", apollonianToast)
	}
	var s apollonianBio
	check := func(st ambientState, what string) string {
		r := s.readout(st, 0)
		if n := utf8.RuneCountInString(r); n > 28 || n == 0 || strings.Contains(r, "NaN") || strings.Contains(r, "Inf") {
			t.Fatalf("%s: readout %q (%d runes)", what, r, n)
		}
		return r
	}
	for k := 0; k < 300; k++ {
		T := float64(k) / 60
		check(apState(T), "T="+strconv.FormatFloat(T, 'f', 3, 64))
		st := apState(T)
		st.event, st.eventPos = 9, st.pos
		check(st, "Enter at T="+strconv.FormatFloat(T, 'f', 3, 64))
	}
	for _, T := range []float64{50.5, 9000.5, 3e6 + 0.5} {
		check(apState(T), "deep")
	}
	if got := check(apState(0), "the opening"); got != "curvature 23 · ×1" {
		t.Fatalf("the opening reads %q", got)
	}
	if got := check(apState(0.5), "half a loop"); !strings.HasPrefix(got, "curvature ") || !strings.Contains(got, "×7") {
		t.Fatalf("half a loop reads %q", got)
	}
	if got := check(apState(5.5), "deep"); !strings.HasPrefix(got, "k ≈ ") {
		t.Fatalf("five loops down reads %q", got)
	}
	if got := apThousands(1204); got != "1,204" {
		t.Fatalf("apThousands(1204) = %q", got)
	}
}

// Enter lights one Descartes quadruple in the picture as it is: the readout's arithmetic is
// Descartes' theorem for the circles it lights (a + b + c + 2√(ab + bc + ca) = e, in whole
// numbers), the light only adds to the frame (nothing of the picture goes dark, the framing
// holds), it is drawn round the middle of the frame, and it has gone when the event ends.
func TestApollonianEnterLightsADescartesQuadruple(t *testing.T) {
	for k, seed := range varietySeeds {
		t.Run(fmt.Sprintf("seed %x", seed), func(t *testing.T) { testApollonianEnter(t, seed, float64(1+7*k)) })
	}
}

// testApollonianEnter checks Enter at one showing's seed, fired typed distance at.
func testApollonianEnter(t *testing.T, seed uint32, at float64) {
	t.Helper()
	for _, tc := range []struct {
		name string
		w, h int
		an   spaceAnchor
		T    float64
	}{
		{"gallery", 240, 160, CenteredAnchor(120, 40), 0},
		{"gallery deep", 240, 160, CenteredAnchor(120, 40), 0.45},
		{"column", 368, 176, proseAnchor(184, 2, 42), 0.7},
		{"column deep", 368, 176, proseAnchor(184, 2, 42), 2.2},
	} {
		var s apollonianBio
		seen := false
		for age := 0; age <= pixelEventTicks; age++ {
			st := apState(tc.T)
			st.seed, st.pos = seed, at
			st.drift -= at / apTypeLoop * apIdleLoop
			st.eventPos = st.pos
			st.drift += float64(age) * warpIdleDrift
			plain := st
			if age < pixelEventTicks {
				st.event = pixelEventTicks - age
			}
			base, lit := apDots(tc.w, tc.h, tc.an, plain), apDots(tc.w, tc.h, tc.an, st)
			gold, glow := 0, 0
			var sx, sy float64
			for i := range base.ink {
				if base.ink[i] != 0 && lit.ink[i] == 0 {
					t.Fatalf("%s age %d: Enter darkened a dot", tc.name, age)
				}
				if lit.ink[i] != base.ink[i] || lit.mat[i] != base.mat[i] {
					switch lit.mat[i] {
					case matApGold:
						gold++
					case matApGlow:
						glow++
					}
					if lit.mat[i] != matApGold && lit.mat[i] != matApGlow {
						t.Fatalf("%s age %d: Enter changed a dot to material %d", tc.name, age, lit.mat[i])
					}
					sx += float64(i % tc.w)
					sy += float64(i / tc.w)
				}
			}
			if age == pixelEventTicks {
				if gold+glow != 0 {
					t.Fatalf("%s: Enter's light lingers after the event", tc.name)
				}
				continue
			}
			if age == 9 {
				if gold < 30 || glow < 30 {
					t.Fatalf("%s: at its height Enter lights %d gold and %d glowing dots", tc.name, gold, glow)
				}
				n := float64(gold + glow)
				fr := apGeometry(lit, tc.an)
				if dx, dy := sx/n-fr.gx, sy/n-fr.gy; math.Hypot(dx/apAspect, dy) > 0.6*fr.rho {
					t.Fatalf("%s: Enter's light is centred %.0f, %.0f dots from the middle", tc.name, dx, dy)
				}
				seen = true
			}
			r := s.readout(st, 0)
			if a, b, c, n, e, ok := apParseDescartes(r); ok {
				if math.Sqrt(n) != math.Trunc(math.Sqrt(n)) || n != a*b+b*c+c*a || e != a+b+c+2*math.Sqrt(n) {
					t.Fatalf("%s: %q isn't Descartes' theorem", tc.name, r)
				}
			} else if !strings.HasPrefix(r, "Descartes") {
				t.Fatalf("%s age %d: readout %q during Enter", tc.name, age, r)
			}
		}
		if !seen {
			t.Fatalf("%s: never checked Enter at its height", tc.name)
		}
	}
}

// apParseDescartes reads "a+b+c+2√n = e" (with − for a negative curvature).
func apParseDescartes(r string) (a, b, c, n, e float64, ok bool) {
	lhs, rhs, found := strings.Cut(r, " = ")
	if !found {
		return
	}
	lhs, sq, found := strings.Cut(lhs, "+2√")
	if !found { // "+2·r" is the same with the root taken
		var root string
		if lhs, root, found = strings.Cut(lhs, "+2·"); !found {
			return
		}
		v, _ := strconv.ParseFloat(root, 64)
		sq = strconv.FormatFloat(float64(v*v), 'f', 0, 64)
	}
	var ks []float64
	num := ""
	flush := func() {
		if num != "" {
			v, _ := strconv.ParseFloat(num, 64)
			ks = append(ks, v)
		}
		num = ""
	}
	for _, ch := range lhs {
		switch ch {
		case '+':
			flush()
		case '−':
			flush()
			num = "-"
		default:
			num += string(ch)
		}
	}
	flush()
	if len(ks) != 3 {
		return
	}
	n, _ = strconv.ParseFloat(sq, 64)
	e, _ = strconv.ParseFloat(rhs, 64)
	return ks[0], ks[1], ks[2], n, e, true
}

// A clock days long opens quickly: the curvatures thousands of loops down are stepped, not
// recomputed per circle.
func TestApollonianLongClockIsQuick(t *testing.T) {
	an := CenteredAnchor(184, 44)
	t0 := time.Now()
	mo := Motion{Pos: 2e6, Drift: 5e5, Vel: 1}
	cells, _ := mo.Frame(SceneApollonian, 184, 44, an, nil)
	if d := time.Since(t0); d > 50*time.Millisecond {
		t.Fatalf("first frame on a long clock took %v", d)
	}
	lit := 0
	for _, c := range cells {
		if c.Bits != 0 {
			lit++
		}
	}
	if lit < 200 {
		t.Fatalf("only %d lit cells on a long clock", lit)
	}
}

// TestApollonianLongReplay writes a long replay — typing in bursts across three loops of the
// dive and their seams, into the depths where the curvatures outgrow exact floats, with Enter
// now and then — to compare the wasm build with native byte for byte (the shared replay is
// only 70 ticks):
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o /tmp/ap/pixel.wasm ./cmd/pixelweb
//	DXH_APOLLONIAN_REPLAY=/tmp/ap/native.bin go test ./internal/pixel -run TestApollonianLongReplay
//	node /tmp/ap/replay.mjs $PWD /tmp/ap/pixel.wasm /tmp/ap/web.bin && cmp /tmp/ap/{native,web}.bin
//
// with replay.mjs playing the same script through web/pixel/pixel-core.js's engine:
//
//	import { readFileSync, writeFileSync } from 'node:fs';
//	const [repo, wasm, outPath] = process.argv.slice(2);
//	const { createEngine } = await import(`${repo}/web/pixel/pixel-core.js`);
//	const engine = await createEngine(readFileSync(wasm));
//	const out = [], enc = new TextEncoder();
//	for (const [cols, rows] of [[184, 44], [72, 30], [120, 40]]) {
//	  engine.start('apollonian', cols, rows);
//	  for (let s = 0; s < 3000; s++) {
//	    if (s % 40 < 30) { engine.key(false); engine.key(s % 7 === 0); }
//	    if (s % 331 === 100) engine.send();
//	    engine.step();
//	    if (s % 4 !== 0) continue;
//	    out.push(engine.frame());
//	    const { caption, figure } = engine.status();
//	    out.push(enc.encode(`${caption}\t${figure}\n`));
//	  }
//	}
//	writeFileSync(outPath, Buffer.concat(out));
func TestApollonianLongReplay(t *testing.T) {
	path := os.Getenv("DXH_APOLLONIAN_REPLAY")
	if path == "" {
		t.Skip("set DXH_APOLLONIAN_REPLAY=<file>")
	}
	var b []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 3000; s++ {
			if s%40 < 30 {
				mo.Key(false)
				mo.Key(s%7 == 0)
			}
			if s%331 == 100 {
				mo.Send(SceneApollonian, true)
			}
			mo.Step(SceneApollonian, true)
			if s%4 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneApollonian, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(SceneApollonian, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// Every phase of the loop has a hero: a whole circle inside the frame at least 0.15 of the
// frame's short half-size across (most phases have one past 0.2, often two), in the gallery
// and in the TUI's column.
func TestApollonianAlwaysHasAHero(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
		an   spaceAnchor
	}{{"gallery", 240, 160, CenteredAnchor(120, 40)}, {"column", 368, 176, proseAnchor(184, 2, 42)}} {
		c := newDotCanvas(tc.w, tc.h)
		fr := apGeometry(c, tc.an)
		worst, under := 1.0, 0
		for k := 0; k < 60; k++ {
			fr.view(float64(k) / 60)
			big := 0.0
			for _, d := range fr.enumerate(nil) {
				rx := float64(apAspect * d.r)
				if !d.outside && d.x-rx >= float64(fr.x0) && d.x+rx < float64(fr.x1) && d.y-d.r >= float64(fr.y0) && d.y+d.r < float64(fr.y1) {
					big = math.Max(big, d.r/fr.rho)
				}
			}
			worst = math.Min(worst, big)
			if big < 0.2 {
				under++
			}
		}
		t.Logf("%s: the biggest whole circle is at least %.2f of the frame; under 0.2 in %d of 60 phases", tc.name, worst, under)
		if worst < 0.15 || under > 8 {
			t.Fatalf("%s: phases without a hero (smallest %.2f, %d under 0.2)", tc.name, worst, under)
		}
	}
}

// Enter fired just before a loop turns stays one moment: the readout's arithmetic doesn't
// change as the loop turns under it (the circles' curvatures carry over), and its light stays
// round the middle of the picture.
func TestApollonianEnterAcrossTheSeam(t *testing.T) {
	an := CenteredAnchor(120, 40)
	for _, start := range []float64{0.997, 0.99} {
		mo := Motion{Drift: apState(start).drift}
		mo.Key(false)
		mo.Step(SceneApollonian, true)
		mo.Send(SceneApollonian, true)
		first := ""
		turned := false
		for k := 0; k < pixelEventTicks-1; k++ {
			mo.Step(SceneApollonian, true)
			st := mo.state(SceneApollonian)
			if n, _ := apClock(st); n >= 1 {
				turned = true
			}
			r := mo.bio.apollonian.readout(st, 0)
			if first == "" {
				first = r
			} else if r != first {
				t.Fatalf("start %.3f tick %d: the readout changed from %q to %q", start, k, first, r)
			}
			if _, _, _, _, _, ok := apParseDescartes(r); !ok && !strings.HasPrefix(r, "Descartes") {
				t.Fatalf("start %.3f: readout %q during Enter", start, r)
			}
			base := st
			base.event = 0
			lit, plain := apDots(240, 160, an, st), apDots(240, 160, an, base)
			var sx, sy, n float64
			for i := range lit.ink {
				if lit.mat[i] != plain.mat[i] && (lit.mat[i] == matApGold || lit.mat[i] == matApGlow) {
					sx += float64(i % 240)
					sy += float64(i / 240)
					n++
				}
			}
			if n > 20 && st.eventAge() <= 11 { // (before the light withdraws along the sides)
				fr := apGeometry(lit, an)
				if math.Hypot((sx/n-fr.gx)/apAspect, sy/n-fr.gy) > 0.6*fr.rho {
					t.Fatalf("start %.3f tick %d: Enter's light has wandered off the middle", start, k)
				}
			}
		}
		if !turned {
			t.Fatalf("start %.3f: the loop never turned during Enter", start)
		}
	}
}
