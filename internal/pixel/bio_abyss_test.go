package pixel

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

// abyssRun steps a fresh abyss scene: typing at vel for the first typeTicks ticks, Enter at
// enterAt (if ≥ 0), and returns the Motion after n ticks.
func abyssRun(n int, vel float64, typeTicks, enterAt int) *Motion {
	return abyssRunSeed(0, n, vel, typeTicks, enterAt)
}

func abyssRunSeed(seed uint32, n int, vel float64, typeTicks, enterAt int) *Motion {
	mo := &Motion{Pos: 300, Seed: seed}
	for i := 0; i < n; i++ {
		if i < typeTicks {
			mo.Vel = vel
		}
		if i == enterAt {
			mo.Send(SceneAbyss, true)
		}
		mo.Step(SceneAbyss, true)
	}
	return mo
}

func abyssShot(mo *Motion, cols, rows int, an spaceAnchor, crop bool) *image.RGBA {
	c := newDotCanvas(cols*2, rows*4)
	mo.bio.abyss.draw(c, an, mo.state(SceneAbyss), mo.Tick)
	img := canvasPNG(c)
	if crop {
		return abyssCrop(img, an)
	}
	return img
}

// abyssCrop cuts the anchor's open area out of a canvasPNG (4 px per dot each way).
func abyssCrop(src *image.RGBA, an spaceAnchor) *image.RGBA {
	r := image.Rect(int(an.cx-an.r)*4, int(an.top)*4, int(an.cx+an.r)*4, int(an.bottom)*4).Intersect(src.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), src, r.Min, draw.Src)
	return out
}

// abyssGrid lays images out n to a row.
func abyssGrid(imgs []*image.RGBA, n int) *image.RGBA {
	var rows []*image.RGBA
	for i := 0; i < len(imgs); i += n {
		row := imgs[i:min(len(imgs), i+n)]
		for len(row) < n && i > 0 { // pad the last row so every row is as wide
			blank := image.NewRGBA(imgs[0].Bounds())
			draw.Draw(blank, blank.Bounds(), &image.Uniform{pngBackground}, image.Point{}, draw.Src)
			row = append(row, blank)
		}
		rows = append(rows, stack(row, 4, true))
	}
	return stack(rows, 0, false)
}

// TestAbyssStrips writes time strips of the scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/bio-abyss go test ./internal/pixel -run TestAbyssStrips
func TestAbyssStrips(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sizes := []struct {
		name       string
		cols, rows int
		an         spaceAnchor
		crop       bool
	}{
		{"gallery", 120, 40, CenteredAnchor(120, 40), false},
		{"tui", 184, 44, proseAnchor(184, 2, 38), true},
		{"wide", 184, 44, CenteredAnchor(184, 44), false},
		{"narrow", 100, 30, proseAnchor(100, 2, 26), false},
	}
	for _, sz := range sizes {
		// One frame, whole canvas, fresh and after a while.
		var fresh Motion
		writePNG(t, fmt.Sprintf("%s/abyss_%s_fresh.png", dir, sz.name), abyssShot(&fresh, sz.cols, sz.rows, sz.an, false))
		// The siphonophore passing (its crossing is a function of the idle clock).
		sm := abyssRun(240, 0, 0, -1)
		sm.Drift = IdleDrift * abyssSiphPass * 0.2
		writePNG(t, fmt.Sprintf("%s/abyss_%s_siph.png", dir, sz.name), abyssShot(sm, sz.cols, sz.rows, sz.an, false))
		// A close look at one moment.
		if sz.crop || sz.name == "gallery" {
			zm := abyssRun(240, 0, 0, -1)
			writePNG(t, fmt.Sprintf("%s/abyss_%s_zoom.png", dir, sz.name), abyssZoom(abyssShot(zm, sz.cols, sz.rows, sz.an, true)))
		}
		// A full stroke of the pale medusa, tick by tick.
		mo := abyssRun(300, 0, 0, -1)
		for mo.bio.abyss.j[abyssMedusa].q != 0 {
			mo.Step(SceneAbyss, true)
		}
		var shots []*image.RGBA
		for k := 0; k < 32; k++ {
			if k%2 == 0 {
				shots = append(shots, abyssZoom(abyssAround(mo, sz.cols, sz.rows, sz.an, abyssMedusa, 0.4, 0.6)))
			}
			mo.Step(SceneAbyss, true)
		}
		writePNG(t, fmt.Sprintf("%s/abyss_%s_stroke.png", dir, sz.name), abyssGrid(shots, 8))
		// One whole frame a moment into the alarm.
		am := abyssRun(260, 0, 0, 254)
		writePNG(t, fmt.Sprintf("%s/abyss_%s_alarmframe.png", dir, sz.name), abyssShot(am, sz.cols, sz.rows, sz.an, false))
		// The alarm, close up, every tick.
		mo = abyssRun(260, 0, 0, -1)
		mo.Send(SceneAbyss, true)
		shots = nil
		for k := 0; k < 48; k++ {
			if k%3 == 0 {
				shots = append(shots, abyssZoom(abyssAround(mo, sz.cols, sz.rows, sz.an, abyssAtolla, 0.32, 0.4)))
			}
			mo.Step(SceneAbyss, true)
		}
		writePNG(t, fmt.Sprintf("%s/abyss_%s_alarm.png", dir, sz.name), abyssGrid(shots, 8))
		// A minute of idle (every 25 ticks), a typing burst and the alarm (every 2 ticks).
		for _, run := range []struct {
			name          string
			vel           float64
			typing, enter int
			every, n      int
		}{{"idle", 0, 0, -1, 25, 20}, {"typing", 2.6, 1000, -1, 3, 16}, {"enter", 0, 0, 200, 3, 24}} {
			mo := abyssRun(200, run.vel, run.typing, -1)
			var shots []*image.RGBA
			for k := 0; k < run.n; k++ {
				if k == 0 && run.enter >= 0 {
					mo.Send(SceneAbyss, true)
				}
				shots = append(shots, abyssShot(mo, sz.cols, sz.rows, sz.an, true))
				for i := 0; i < run.every; i++ {
					if run.typing > 0 {
						mo.Vel = run.vel
					}
					mo.Step(SceneAbyss, true)
				}
			}
			writePNG(t, fmt.Sprintf("%s/abyss_%s_%s.png", dir, sz.name, run.name), abyssGrid(shots, 4))
		}
	}
}

// abyssZoom doubles an image's size (for looking at details).
func abyssZoom(src *image.RGBA) *image.RGBA {
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*2, b.Dy()*2))
	for y := 0; y < b.Dy()*2; y++ {
		for x := 0; x < b.Dx()*2; x++ {
			out.Set(x, y, src.At(x/2, y/2))
		}
	}
	return out
}

// abyssAround crops a frame to a box around jelly i (half-size in world units).
func abyssAround(mo *Motion, cols, rows int, an spaceAnchor, i int, hw, hh float64) *image.RGBA {
	c := newDotCanvas(cols*2, rows*4)
	mo.bio.abyss.draw(c, an, mo.state(SceneAbyss), mo.Tick)
	v := abyssFrame(c, an)
	p := mo.bio.abyss.j[i]
	x0, y0 := v.at(p.x-hw, p.y-hh*0.8)
	x1, y1 := v.at(p.x+hw, p.y+hh*1.2)
	src := canvasPNG(c)
	r := image.Rect(int(x0)*4, int(y0)*4, int(x1)*4, int(y1)*4).Intersect(src.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), src, r.Min, draw.Src)
	return out
}

// Every abyss material has a colour, and the toast introduces the scene and mentions Enter.
func TestAbyssMaterialsAndToast(t *testing.T) {
	for m := matAbyssSnowFar; m <= matAbyssAtollaIn; m++ {
		if h, ok := MatHex(m); !ok || h == "" {
			t.Fatalf("material %d has no colour", m)
		}
	}
	if !strings.Contains(abyssToast, "Enter") || !strings.HasPrefix(Toast(SceneAbyss), "✦ abyss · ") {
		t.Fatalf("toast %q", abyssToast)
	}
}

// Drawing doesn't move time: the same state draws the same frame, and a scene that hasn't
// ticked yet still opens mid-life (and the same every time) without starting the simulation.
func TestAbyssDrawIsPure(t *testing.T) {
	an := CenteredAnchor(120, 40)
	var fresh Motion
	a, _ := fresh.Frame(SceneAbyss, 120, 40, an, nil)
	b, _ := fresh.Frame(SceneAbyss, 120, 40, an, nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("a fresh scene drew two different frames")
		}
	}
	if fresh.bio.abyss.started {
		t.Fatalf("drawing started the simulation")
	}
	// The first tick carries on from the frame shown before it.
	fresh.Step(SceneAbyss, true)
	if fresh.bio.abyss.now != (&abyssBio{}).view(ambientState{}).now+1 {
		t.Fatalf("the first tick didn't carry on from the first frame")
	}
	mo := abyssRun(90, 2, 40, 60)
	a, _ = mo.Frame(SceneAbyss, 120, 40, an, nil)
	b, _ = mo.Frame(SceneAbyss, 120, 40, an, nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("frame changed without a tick")
		}
	}
}

// The scene only swims while it's shown, and the same inputs always give the same water.
func TestAbyssDeterministicAndOnlyWhenShown(t *testing.T) {
	a, b := abyssRun(400, 2.2, 150, 250), abyssRun(400, 2.2, 150, 250)
	if a.bio.abyss.j != b.bio.abyss.j || a.bio.abyss.rings != b.bio.abyss.rings {
		t.Fatalf("two identical runs diverged")
	}
	now := a.bio.abyss.now
	a.Step(SceneAbyss, false)
	a.Step(SceneWarp, true)
	if a.bio.abyss.now != now {
		t.Fatalf("the jellies should hold still while another scene (or none) is shown")
	}
}

// The readout is the depth and the water's temperature (cooler deeper), or the alarm.
func TestAbyssReadout(t *testing.T) {
	mo := abyssRun(10, 0, 0, -1)
	for i := 0; i < 900; i++ {
		if i == 600 {
			mo.Send(SceneAbyss, true)
		}
		mo.Step(SceneAbyss, true)
		r := mo.Readout(SceneAbyss, nil)
		if n := len([]rune(r)); n == 0 || n > 28 {
			t.Fatalf("readout %q", r)
		}
		alarm := i >= 600 && i < 600+abyssAlarmLen-1
		if alarm != strings.Contains(r, "burglar alarm") {
			t.Fatalf("tick %d: readout %q", i, r)
		}
		if !alarm && (!strings.Contains(r, " m · ") || !strings.HasSuffix(r, " °C")) {
			t.Fatalf("readout %q", r)
		}
	}
	// Deeper reads deeper and colder.
	var shallow abyssBio
	shallow.start(ambientState{})
	deep := shallow
	deep.j[abyssAtolla].y += 40 // 24 m deeper
	read := func(b *abyssBio) (m int, c float64) {
		r := strings.ReplaceAll(b.readout(ambientState{}, 0), ",", "")
		if _, err := fmt.Sscanf(r, "%d m · %f", &m, &c); err != nil {
			t.Fatalf("readout %q: %v", r, err)
		}
		return m, c
	}
	m1, c1 := read(&shallow)
	m2, c2 := read(&deep)
	if m2 <= m1 || c2 >= c1 || c1 < 3 || c1 > 5 {
		t.Fatalf("deeper should read deeper and colder: %d m %.1f °C vs %d m %.1f °C", m1, c1, m2, c2)
	}
	long := Motion{Pos: 2e6, Drift: 5e5, Vel: 1}
	if r := long.Readout(SceneAbyss, nil); strings.Contains(r, "NaN") || strings.Contains(r, "Inf") {
		t.Fatalf("long clock: %q", r)
	}
}

// Typing makes the jellies pulse more often (and Enter makes the Atolla thrash).
func TestAbyssTypingQuickensTheStrokes(t *testing.T) {
	strokes := func(vel float64) int {
		mo := abyssRun(1, 0, 0, -1)
		before := mo.bio.abyss.j[abyssMedusa].stroke
		for i := 0; i < 900; i++ {
			mo.Vel = vel
			mo.Step(SceneAbyss, true)
		}
		return mo.bio.abyss.j[abyssMedusa].stroke - before
	}
	idle, typing := strokes(0), strokes(2.6)
	if idle < 12 || idle > 40 {
		t.Fatalf("idle: %d strokes in 108 s, want a slow rhythm (one every few seconds)", idle)
	}
	if typing*10 < idle*16 {
		t.Fatalf("typing: %d strokes, want well over idle's %d", typing, idle)
	}
}

// However long they swim, typing or not, the jellies stay in view and apart.
func TestAbyssJelliesStayInView(t *testing.T) {
	type run struct {
		seed uint32
		vel  float64
	}
	runs := []run{{0, 0}, {0, 1.5}, {0, MaxVel}}
	for _, seed := range varietySeeds[1:] { // each showing's jellies wander their own ways
		runs = append(runs, run{seed, 0}, run{seed, MaxVel})
	}
	for _, r := range runs {
		vel := r.vel
		mo := abyssRunSeed(r.seed, 1, 0, 0, -1)
		for i := 0; i < 20000; i++ {
			mo.Vel = vel
			if i%2000 == 999 {
				mo.Send(SceneAbyss, true)
			}
			mo.Step(SceneAbyss, true)
			for j, jl := range mo.bio.abyss.j {
				k := abyssKinds[j]
				if jl.y-k.h < -0.97 || jl.y > 0.75 || math.Abs(jl.x) > 0.9 {
					t.Fatalf("seed %#x vel %.1f tick %d: jelly %d wandered to (%.2f, %.2f)", r.seed, vel, i, j, jl.x, jl.y)
				}
			}
		}
	}
}

// A stroke sheds a wake: plankton flash below the bell a moment after it squeezes, then fade.
func TestAbyssStrokeLightsTheWake(t *testing.T) {
	an := CenteredAnchor(120, 40)
	mo := abyssRun(200, 0, 0, -1)
	md := &mo.bio.abyss.j[abyssMedusa]
	for md.q != 0 {
		mo.Step(SceneAbyss, true)
	}
	sparks := func() (n int) {
		c := newDotCanvas(240, 160)
		b := mo.bio.abyss // only the medusa's wakes
		for i := range b.rings {
			b.rings[i].used = b.rings[i].used && b.rings[i].src == abyssMedusa
		}
		b.drawSparks(c, abyssFrame(c, an))
		for i := range c.ink {
			if c.ink[i] != inkNone {
				n++
			}
		}
		return n
	}
	stroke := md.stroke
	peak, at := 0, 0
	for i := 0; i < 16; i++ {
		mo.Step(SceneAbyss, true)
		if n := sparks(); n > peak {
			peak, at = n, i
		}
	}
	if peak < 12 || at < int(abyssKinds[abyssMedusa].tc)-1 {
		t.Fatalf("a stroke lit %d plankton, brightest %d ticks in", peak, at)
	}
	for i := 0; i < 16; i++ { // ~3.5 s after the stroke
		mo.Step(SceneAbyss, true)
	}
	if md.stroke != stroke {
		t.Fatalf("another stroke came too soon to see the wake fade")
	}
	if n := sparks(); n > peak/4 {
		t.Fatalf("the wake should have faded, %d sparks left of %d", n, peak)
	}
}

// Enter sets off the Atolla's burglar alarm: bright light on its margin that races round
// the bell (a different set of dots lit every tick), then dies away.
func TestAbyssEnterRacesLightRoundTheAtolla(t *testing.T) {
	for _, seed := range varietySeeds {
		for n := 0; n < 3; n++ { // each alarm races round its own way
			abyssEnterRacesLight(t, seed, 200+n*37)
		}
	}
}

func abyssEnterRacesLight(t *testing.T, seed uint32, at int) {
	an := CenteredAnchor(120, 40)
	mo := abyssRunSeed(seed, at, 0, 0, -1)
	mo.Pos += float64(at) // a different Enter
	mo.Send(SceneAbyss, true)
	lit := func() map[[2]int]bool {
		c := newDotCanvas(240, 160)
		b := &mo.bio.abyss
		v := abyssFrame(c, an)
		b.draw(c, an, mo.state(SceneAbyss), mo.Tick)
		p := b.j[abyssAtolla]
		x0, y0 := v.at(p.x-0.25, p.y-0.15)
		x1, y1 := v.at(p.x+0.25, p.y+0.1)
		out := map[[2]int]bool{}
		for y := int(y0); y <= int(y1); y++ {
			for x := int(x0); x <= int(x1); x++ {
				if m := c.matAt(x, y); c.at(x, y) == inkLight && (m == matFlash || m == matAbyssSpark) {
					out[[2]int{x, y}] = true
				}
			}
		}
		return out
	}
	moved := 0
	prev := lit()
	if len(prev) == 0 {
		t.Fatalf("seed %#x: Enter: no light on the Atolla", seed)
	}
	for i := 1; i < 40; i++ {
		mo.Step(SceneAbyss, true)
		cur := lit()
		if len(cur) == 0 {
			t.Fatalf("seed %#x tick %d of the alarm: no light on the Atolla", seed, i)
		}
		same := 0
		for p := range cur {
			if prev[p] {
				same++
			}
		}
		if same*2 < len(cur) {
			moved++
		}
		prev = cur
	}
	if moved < 30 {
		t.Fatalf("seed %#x %+v: the light should race round the bell, it moved on only %d ticks of 39", seed, mo.bio.abyss.alarmLk, moved)
	}
	if got := mo.Readout(SceneAbyss, nil); got != "Atolla's burglar alarm" {
		t.Fatalf("readout %q", got)
	}
	for i := 0; i < abyssAlarmLen; i++ {
		mo.Step(SceneAbyss, true)
	}
	if n := len(lit()); n > 3 {
		t.Fatalf("seed %#x: the alarm should be over, %d dots still flashing", seed, n)
	}
}

// The scene is calm: a jelly moves well under a dot a tick, idle or typing, and from tick to
// tick only a small part of the picture changes (a stroke, the odd flake crossing a cell);
// the flashes of light are the one exception, and they stay local.
func TestAbyssMovesCalmlyAndSmoothly(t *testing.T) {
	flash := func(m Mat) bool {
		return m == matFlash || m == matAbyssSpark || m == matAbyssGlow || m == matAbyssEmber
	}
	for _, sz := range []struct {
		cols, rows int
		an         spaceAnchor
	}{{184, 44, proseAnchor(184, 2, 38)}, {184, 44, CenteredAnchor(184, 44)}} {
		k := abyssFrame(newDotCanvas(sz.cols*2, sz.rows*4), sz.an).k
		for _, tc := range []struct {
			vel                   float64
			maxMove               float64
			mean, worst, allWorst float64
		}{{0, 0.8, 0.08, 0.22, 0.28}, {2.6, 0.9, 0.08, 0.22, 0.3}} {
			mo := abyssRun(150, tc.vel, 150, -1)
			prev, _ := mo.Frame(SceneAbyss, sz.cols, sz.rows, sz.an, nil)
			var sum, worst, allSum, allWorst, fastest float64
			const ticks = 240
			for i := 0; i < ticks; i++ {
				before := mo.bio.abyss.j
				mo.Vel = tc.vel
				mo.Step(SceneAbyss, true)
				for j := range before {
					d := math.Hypot(mo.bio.abyss.j[j].x-before[j].x, mo.bio.abyss.j[j].y-before[j].y) * k
					fastest = math.Max(fastest, d)
				}
				cells, _ := mo.Frame(SceneAbyss, sz.cols, sz.rows, sz.an, nil)
				var lit, flips, all float64
				for j := range cells {
					if cells[j].Bits == 0 && prev[j].Bits == 0 {
						continue
					}
					lit++
					if cells[j].Ink != prev[j].Ink || cells[j].Mat != prev[j].Mat {
						all++
						if !flash(cells[j].Mat) && !flash(prev[j].Mat) {
							flips++
						}
					}
				}
				sum += flips / lit
				worst = math.Max(worst, flips/lit)
				allSum += all / lit
				allWorst = math.Max(allWorst, all/lit)
				prev = cells
			}
			if fastest > tc.maxMove {
				t.Fatalf("vel %.1f: a jelly moved %.2f dots in a tick, want ≤ %.1f", tc.vel, fastest, tc.maxMove)
			}
			if sum/ticks > tc.mean || worst > tc.worst || allWorst > tc.allWorst {
				t.Fatalf("vel %.1f: %.1f%% of lit cells change a tick besides the flashes (worst %.1f%%), want ≤ %.0f%% (≤ %.0f%%); with them, worst %.1f%% (≤ %.0f%%)",
					tc.vel, 100*sum/ticks, 100*worst, 100*tc.mean, 100*tc.worst, 100*allWorst, 100*tc.allWorst)
			}
			t.Logf("k %.0f vel %.1f: fastest jelly %.2f dots/tick; lit cells changing a tick: %.1f%% besides flashes (worst %.1f%%), %.1f%% with them (worst %.1f%%)",
				k, tc.vel, fastest, 100*sum/ticks, 100*worst, 100*allSum/ticks, 100*allWorst)
		}
	}
}

// The snow is dealt out over the screen, not the canvas: a wider or taller canvas shows the
// same flakes where the two overlap, so a resize never moves them.
func TestAbyssSnowHoldsStillOnResize(t *testing.T) {
	small, big := newDotCanvas(200, 120), newDotCanvas(320, 160)
	drawAbyssSnow(small, abyssView{top: 0, bottom: 120}, 77, abyssLamp{})
	drawAbyssSnow(big, abyssView{top: 0, bottom: 120}, 77, abyssLamp{})
	diff := 0
	for y := 0; y < 120; y++ {
		for x := 2; x < 198; x++ {
			if small.at(x, y) != big.at(x, y) {
				diff++
			}
		}
	}
	if diff != 0 {
		t.Fatalf("%d snow dots moved with the canvas size", diff)
	}
}

// The scene draws without trouble on any canvas, from tiny to huge, mid-alarm too.
func TestAbyssDrawsAtAnySize(t *testing.T) {
	mo := abyssRun(140, 2.4, 100, 120)
	for _, sz := range [][2]int{{20, 6}, {40, 10}, {60, 16}, {72, 30}, {100, 30}, {160, 40}, {240, 70}} {
		for _, an := range []spaceAnchor{CenteredAnchor(sz[0], sz[1]), proseAnchor(sz[0], 1, sz[1]-2),
			NewAnchor(float64(sz[0])*1.5, 30, 12, 20, 44, 0, float64(sz[1])*4)} {
			c := newDotCanvas(sz[0]*2, sz[1]*4)
			mo.bio.abyss.draw(c, an, mo.state(SceneAbyss), mo.Tick)
		}
	}
}

// Performance: the first frame (which simulates a few seconds of history), a tick, and a
// full-screen frame. Best of several runs, so a busy machine doesn't fail it.
func TestAbyssIsQuick(t *testing.T) {
	best := func(n int, f func()) time.Duration {
		b := time.Duration(math.MaxInt64)
		for i := 0; i < n; i++ {
			t0 := time.Now()
			f()
			b = min(b, time.Since(t0))
		}
		return b
	}
	an := proseAnchor(184, 2, 38)
	first := best(5, func() {
		var mo Motion
		mo.Frame(SceneAbyss, 184, 44, an, nil)
	})
	mo := abyssRun(200, 2.4, 200, 150)
	adv := best(5, func() {
		for i := 0; i < 1000; i++ {
			mo.bio.abyss.advance(mo.state(SceneAbyss), mo.Tick)
		}
	}) / 1000
	mo = abyssRun(200, 2.4, 200, 190)
	var draw time.Duration
	for _, a := range []spaceAnchor{an, CenteredAnchor(184, 44)} {
		draw = max(draw, best(10, func() { mo.Frame(SceneAbyss, 184, 44, a, nil) }))
	}
	t.Logf("first frame %v, advance %v, draw at 184×44 %v", first, adv, draw)
	if first > 60*time.Millisecond || adv > 4*time.Millisecond || draw > 10*time.Millisecond {
		t.Fatalf("too slow: first frame %v, advance %v, draw %v", first, adv, draw)
	}
}

// Typing comes in bursts that build the throttle and let it coast away, and Enter comes
// mid-stroke: every stroke still sheds exactly one vortex ring, and the bells never jump.
func TestAbyssStrokesHoldTogetherThroughBursts(t *testing.T) {
	mo := abyssRun(1, 0, 0, -1)
	b := &mo.bio.abyss
	var sheds, strokes [abyssJellies]int
	var lastShed [abyssJellies]int
	start := [abyssJellies]int{}
	for i := range b.j {
		start[i] = b.j[i].stroke
	}
	for s := 0; s < 6000; s++ {
		if s%90 < 14 && s%2 == 0 { // a burst of typing every ~11 s
			mo.Key(false)
			mo.Key(s%6 == 0)
		}
		if s%1500 == 777 {
			mo.Send(SceneAbyss, true)
		}
		before := b.j
		mo.Step(SceneAbyss, true)
		for i := range b.j {
			if d := math.Abs(b.j[i].c - before[i].c); d > 0.6 {
				t.Fatalf("tick %d: jelly %d's bell jumped by %.2f", s, i, d)
			}
		}
		for _, r := range b.rings {
			if r.used && r.born == b.now {
				if lastShed[r.src] != 0 && b.j[r.src].stroke-strokes[r.src] != 1 {
					t.Fatalf("tick %d: jelly %d shed a ring %d strokes after its last", s, r.src, b.j[r.src].stroke-strokes[r.src])
				}
				sheds[r.src]++
				lastShed[r.src] = s
				strokes[r.src] = b.j[r.src].stroke
			}
		}
	}
	for i := range b.j {
		if n := b.j[i].stroke - start[i]; sheds[i] < n-1 || sheds[i] > n+1 {
			t.Fatalf("jelly %d: %d strokes but %d rings", i, n, sheds[i])
		}
	}
}

// TestAbyssLongReplay writes a long replay of the scene (bursts of typing, two alarms, three
// sizes) for comparing the WebAssembly build with native over thousands of ticks:
//
//	DXH_ABYSS_REPLAY=/tmp/abyss-native.bin go test ./internal/pixel -run TestAbyssLongReplay
func TestAbyssLongReplay(t *testing.T) {
	path := os.Getenv("DXH_ABYSS_REPLAY")
	if path == "" {
		t.Skip("set DXH_ABYSS_REPLAY=<file> to write the replay")
	}
	var out []byte
	for _, sz := range [][2]int{{184, 44}, {72, 30}, {120, 40}} {
		var mo Motion
		for s := 0; s < 4000; s++ {
			if s%97 < 12 && s%2 == 0 {
				mo.Key(false)
				mo.Key(s%6 == 0)
			}
			if s == 700 || s == 2600 {
				mo.Send(SceneAbyss, true)
			}
			mo.Step(SceneAbyss, true)
			if s%2 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneAbyss, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]), nil)
			for _, c := range cells {
				out = append(out, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, figure := mo.Status(SceneAbyss, nil)
			out = append(out, caption+"\t"+figure+"\n"...)
		}
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}
