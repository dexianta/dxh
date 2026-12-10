package pixel

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
)

// phRightColumn is the TUI's open column beside the prose on a 184×44 terminal.
func phRightColumn() (int, int, spaceAnchor) { return 184, 44, proseAnchor(184, 2, 40) }

// TestPhysarumStrips renders the dish through time for looking at:
//
//	DXH_BIO_STRIP=/tmp/bio-physarum go test ./internal/pixel -run TestPhysarumStrips
func TestPhysarumStrips(t *testing.T) {
	dir := os.Getenv("DXH_BIO_STRIP")
	if dir == "" {
		t.Skip("set DXH_BIO_STRIP=<dir> to write strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	type size struct {
		name       string
		cols, rows int
		an         spaceAnchor
	}
	cols, rows, col := phRightColumn()
	sizes := []size{
		{"gallery", 120, 40, CenteredAnchor(120, 40)},
		{"column", cols, rows, col},
		{"narrow", 100, 30, proseAnchor(100, 2, 27)},
	}
	shot := func(mo *Motion, sz size) *image.RGBA {
		c := newDotCanvas(sz.cols*2, sz.rows*4)
		mo.bio.of(ScenePhysarum).draw(c, sz.an, mo.state(ScenePhysarum), mo.Tick)
		img := canvasPNG(c)
		if sz.name == "column" { // just the open column beside the prose
			x0 := int(sz.an.cx-sz.an.r-6) / 2 * 8
			return phCrop(img, image.Rect(x0, 0, img.Bounds().Dx(), img.Bounds().Dy()))
		}
		return img
	}
	// Idle: the first frame, then every 30 s for six minutes.
	for _, sz := range sizes {
		var mo Motion
		var shots, raws []*image.RGBA
		for k := 0; k <= 12; k++ {
			if k > 0 {
				for i := 0; i < 250; i++ {
					mo.Step(ScenePhysarum, true)
				}
			}
			shots = append(shots, shot(&mo, sz))
			sim := mo.bio.physarum.sim
			if sz.name == "gallery" {
				raws = append(raws, phRaw(sim))
			}
			var vals []int32
			for _, v := range sim.disp {
				if v > 500 {
					vals = append(vals, v)
				}
			}
			sort.Slice(vals, func(a, b int) bool { return vals[a] < vals[b] })
			if sz.name == "gallery" && len(vals) > 0 {
				n := len(vals)
				fmt.Println(k, sim.step, "net", n, "p25", vals[n/4], "p50", vals[n/2], "p75", vals[n*3/4], "p90", vals[n*9/10], "p99", vals[n*99/100], mo.Readout(ScenePhysarum, nil))
			}
		}
		writePNG(t, dir+"/idle_"+sz.name+".png", phGrid(shots, 4))
		writePNG(t, dir+"/first_"+sz.name+".png", shots[0])
		writePNG(t, dir+"/later_"+sz.name+".png", shots[8])
		if sz.name == "gallery" {
			writePNG(t, dir+"/zoom.png", phCrop(shots[8], image.Rect(200, 100, 760, 560)))
		}
		if raws != nil {
			writePNG(t, dir+"/raw.png", phGrid(raws, 7))
		}
	}
	// One shuttle-streaming cycle, ~5 s apart: on a fresh dish, and three minutes on.
	for _, pre := range []int{0, 1500} {
		var mo Motion
		for i := 0; i < pre; i++ {
			mo.Step(ScenePhysarum, true)
		}
		var shots []*image.RGBA
		for k := 0; k < 8; k++ {
			shots = append(shots, phCrop(shot(&mo, sizes[0]), image.Rect(200, 40, 760, 600)))
			for i := 0; i < phWavePeriod/8; i++ {
				mo.Step(ScenePhysarum, true)
			}
		}
		writePNG(t, fmt.Sprintf("%s/pulse_%d.png", dir, pre), phGrid(shots, 4))
	}
	// Typing, then Enter: an oat dropped and reached.
	for _, sz := range sizes {
		var mo Motion
		var shots []*image.RGBA
		for i := 0; i < 600; i++ {
			mo.Step(ScenePhysarum, true)
		}
		shots = append(shots, shot(&mo, sz))
		for i := 0; i < 120; i++ { // a typing burst
			if i%2 == 0 {
				mo.Key(false)
				mo.Key(false)
			}
			mo.Step(ScenePhysarum, true)
		}
		shots = append(shots, shot(&mo, sz))
		for i := 0; i < 200; i++ { // calm again
			mo.Step(ScenePhysarum, true)
		}
		mo.Send(ScenePhysarum, true)
		shots = append(shots, shot(&mo, sz))
		last := 0
		for _, at := range []int{4, 10, 20, 40, 80, 160} {
			for ; last < at; last++ {
				mo.Step(ScenePhysarum, true)
			}
			shots = append(shots, shot(&mo, sz))
			if sz.name == "gallery" {
				fmt.Println("enter +", at, mo.Readout(ScenePhysarum, nil))
			}
		}
		writePNG(t, dir+"/enter_"+sz.name+".png", phGrid(shots, 4))
	}
}

// phGrid lays shots out n to a row.
func phGrid(shots []*image.RGBA, n int) *image.RGBA {
	var rows []*image.RGBA
	for i := 0; i < len(shots); i += n {
		row := append([]*image.RGBA(nil), shots[i:min(i+n, len(shots))]...)
		for len(row) < n {
			row = append(row, image.NewRGBA(shots[0].Bounds()))
		}
		rows = append(rows, stack(row, 4, true))
	}
	return stack(rows, 0, false)
}

// phRaw shows the smoothed trail (yellow, saturating at 6000) and the slime (blue).
func phRaw(sim *physarumSim) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, phN*2, phN*2))
	for y := 0; y < phN; y++ {
		for x := 0; x < phN; x++ {
			v := min(int(sim.disp[y*phN+x])*255/3000, 255)
			sl := int(sim.slime[y*phN+x]) * 70 / 4096
			c := color.RGBA{uint8(v), uint8(v * 8 / 10), uint8(v / 5), 255}
			if v < 40 {
				c.B = uint8(sl)
			}
			if f := int(sim.fan[y*phN+x]) * 255 / 4096; f > 20 && v < 120 {
				c = color.RGBA{uint8(f / 2), uint8(f), uint8(f), 255}
			}
			for dy := 0; dy < 2; dy++ {
				for dx := 0; dx < 2; dx++ {
					img.Set(x*2+dx, y*2+dy, c)
				}
			}
		}
	}
	return img
}

func phCrop(img *image.RGBA, r image.Rectangle) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		for x := 0; x < r.Dx(); x++ {
			out.Set(x, y, img.At(r.Min.X+x, r.Min.Y+y))
		}
	}
	return out
}

func BenchmarkPhysarumWarmup(b *testing.B) {
	for i := 0; i < b.N; i++ {
		newPhysarumDish(0x5EED)
	}
}

func BenchmarkPhysarumStep(b *testing.B) {
	sim := newPhysarumDish(0x5EED)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sim.stepOnce()
		sim.tend()
	}
}

func BenchmarkPhysarumDraw(b *testing.B) {
	var mo Motion
	mo.Step(ScenePhysarum, true)
	an := CenteredAnchor(184, 44)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c := newDotCanvas(368, 176)
		mo.bio.physarum.draw(c, an, mo.state(ScenePhysarum), mo.Tick)
	}
}

// phFlips steps mo n ticks at vel and returns the mean share of the plasmodium's cells that
// change ink (or appear/disappear) per tick.
func phFlips(mo *Motion, n int, vel float64, cols, rows int, an spaceAnchor) float64 {
	prev, _ := mo.Frame(ScenePhysarum, cols, rows, an, nil)
	var flips, lit float64
	for k := 0; k < n; k++ {
		mo.Vel = vel
		mo.Step(ScenePhysarum, true)
		cells, _ := mo.Frame(ScenePhysarum, cols, rows, an, nil)
		for j := range cells {
			if phLiving(cells[j].Mat) || phLiving(prev[j].Mat) {
				lit++
				if cells[j].Ink != prev[j].Ink || (cells[j].Bits == 0) != (prev[j].Bits == 0) {
					flips++
				}
			}
		}
		prev = cells
	}
	return flips / lit
}

func phLiving(m Mat) bool {
	return m == matPhLemon || m == matPhYellow || m == matPhGold || m == matPhOchre
}

// phCount counts the cells of a frame made of each material.
func phCount(cells []Cell) map[Mat]int {
	n := map[Mat]int{}
	for _, c := range cells {
		if c.Bits != 0 {
			n[c.Mat]++
		}
	}
	return n
}

// A fresh dish opens on a grown network: tubes joining several oats, not noise.
func TestPhysarumOpensOnAGrownNetwork(t *testing.T) {
	var oats [][2]int32
	for _, seed := range varietySeeds { // every showing, its oats laid out its own way
		mo := Motion{Seed: seed}
		cells, _ := mo.Frame(ScenePhysarum, 120, 40, CenteredAnchor(120, 40), nil)
		n := phCount(cells)
		tubes := n[matPhYellow] + n[matPhLemon] + n[matPhGold]
		if tubes < 250 || n[matPhOat] < 8 {
			t.Fatalf("seed %#x first frame: %d tube cells, %d oat cells", seed, tubes, n[matPhOat])
		}
		sim := mo.bio.physarum.sim
		if sim.linked < 4 {
			t.Fatalf("seed %#x first frame links only %d oats", seed, sim.linked)
		}
		oats = append(oats, [2]int32{sim.oats[1].x, sim.oats[1].y})
	}
	if oats[0] == oats[len(oats)-1] {
		t.Fatal("a varied showing should lay its oats out elsewhere")
	}
}

// draw only looks: drawing twice gives the same frame, at any size, and doesn't move the
// dish on; and the frame shown before the first tick is the one the first tick carries on
// from (nothing jumps).
func TestPhysarumDrawIsPureAndNothingJumps(t *testing.T) {
	var mo Motion
	cols, rows, col := phRightColumn()
	a, _ := mo.Frame(ScenePhysarum, cols, rows, col, nil)
	mo.Frame(ScenePhysarum, 100, 30, proseAnchor(100, 2, 27), nil) // a resize in between
	mo.Frame(ScenePhysarum, 120, 40, CenteredAnchor(120, 40), nil)
	b, _ := mo.Frame(ScenePhysarum, cols, rows, col, nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("frame changed without a tick (cell %d)", i)
		}
	}
	if sim := mo.bio.physarum.sim; sim.step != phWarmup {
		t.Fatalf("drawing moved the dish on to step %d", sim.step)
	}
	// The first tick changes no more than the ticks after it do.
	diff := func(a, c []Cell) float64 {
		changed, living := 0, 0
		for i := range a {
			if phLiving(a[i].Mat) || phLiving(c[i].Mat) {
				living++
				if a[i] != c[i] {
					changed++
				}
			}
		}
		return float64(changed) / float64(max(1, living))
	}
	mo.Step(ScenePhysarum, true)
	c, _ := mo.Frame(ScenePhysarum, cols, rows, col, nil)
	first := diff(a, c)
	var later float64
	for k := 0; k < 20; k++ {
		mo.Step(ScenePhysarum, true)
		d, _ := mo.Frame(ScenePhysarum, cols, rows, col, nil)
		later += diff(c, d) / 20
		c = d
	}
	t.Logf("first tick changes %.1f%%, later ticks %.1f%%", 100*first, 100*later)
	if first > 2*later+0.02 {
		t.Fatalf("the first tick changed %.1f%% of the plasmodium's cells, later ticks %.1f%%", 100*first, 100*later)
	}
}

// Calm and smooth: at rest only a few percent of the plasmodium's cells change from one
// tick to the next; typing quickens it visibly, but without strobing.
func TestPhysarumGrowsCalmlyAndSmoothly(t *testing.T) {
	share := map[float64]float64{}
	for _, vel := range []float64{0, MaxVel} {
		var mo Motion
		for i := 0; i < 200; i++ {
			mo.Step(ScenePhysarum, true)
		}
		share[vel] = phFlips(&mo, 40, vel, 120, 40, CenteredAnchor(120, 40))
	}
	if share[0] > 0.06 {
		t.Fatalf("at rest %.1f%% of the plasmodium's cells change every tick", 100*share[0])
	}
	if share[MaxVel] > 0.2 {
		t.Fatalf("typing: %.1f%% of the plasmodium's cells change every tick", 100*share[MaxVel])
	}
	if share[MaxVel] < share[0]*2 {
		t.Fatalf("typing should quicken growth (%.1f%% → %.1f%% per tick)", 100*share[0], 100*share[MaxVel])
	}
	if r := float64(phRate(ambientState{vel: MaxVel})) / float64(phRate(ambientState{})); r < 4 {
		t.Fatalf("typing runs the model only %.1f× faster", r)
	}
}

// Enter drops a flake on open agar inside the dish, a little way off the network, and the
// network reaches it within seconds. Pressing Enter again without typing (the same eventPos)
// drops the next one somewhere else.
func TestPhysarumReachesADroppedOat(t *testing.T) {
	for _, seed := range varietySeeds {
		phReachesADroppedOat(t, seed)
	}
}

func phReachesADroppedOat(t *testing.T, seed uint32) {
	mo := Motion{Seed: seed}
	for i := 0; i < 300; i++ {
		mo.Step(ScenePhysarum, true)
	}
	var spots [][2]int32
	for d := 0; d < 3; d++ {
		mo.Send(ScenePhysarum, true)
		sim := mo.bio.physarum.sim
		var o *phOat
		for k := range sim.oats {
			if p := &sim.oats[k]; p.used && p.dropped && p.born == sim.step {
				o = p
			}
		}
		if o == nil {
			t.Fatalf("seed %#x drop %d: no new flake", seed, d)
		}
		if dx, dy := o.x-phMid, o.y-phMid; dx*dx+dy*dy > phOatReach*phOatReach {
			t.Fatalf("seed %#x drop %d: flake at %d,%d is outside the agar's middle", seed, d, o.x, o.y)
		}
		if got := mo.Readout(ScenePhysarum, nil); got != "reaching for the new oat" {
			t.Fatalf("seed %#x drop %d: readout %q", seed, d, got)
		}
		for _, p := range spots {
			if p == [2]int32{o.x, o.y} {
				t.Fatalf("drop %d landed where an earlier one did", d)
			}
		}
		spots = append(spots, [2]int32{o.x, o.y})
		ticks := 0
		for ; ticks < 500 && o.reached == 0; ticks++ { // about a minute at most
			mo.Step(ScenePhysarum, true)
		}
		if o.reached == 0 {
			t.Fatalf("seed %#x drop %d: not reached after %d ticks", seed, d, ticks)
		}
		for i := 0; i < 100; i++ {
			mo.Step(ScenePhysarum, true)
		}
	}
}

// Left running for a long time — idle, typing in bursts, Enter now and then — the dish stays
// alive: oats run out and new ones appear, the network neither dies away nor clogs the dish,
// and the readout stays short.
func TestPhysarumStaysAliveForever(t *testing.T) {
	if testing.Short() {
		t.Skip("long run")
	}
	var mo Motion
	an := CenteredAnchor(120, 40)
	born := map[int]bool{}
	for tick := 1; tick <= 12000; tick++ { // 24 minutes
		if tick%1500 < 200 && tick%3 == 0 {
			mo.Key(false)
		}
		if tick%2000 == 1000 {
			mo.Send(ScenePhysarum, true)
		}
		mo.Step(ScenePhysarum, true)
		sim := mo.bio.physarum.sim
		for _, o := range sim.oats {
			if o.used {
				born[o.born] = true
			}
		}
		if tick%750 != 0 {
			continue
		}
		cells, _ := mo.Frame(ScenePhysarum, 120, 40, an, nil)
		n := phCount(cells)
		tubes := n[matPhYellow] + n[matPhLemon] + n[matPhGold]
		live := 0
		for k := range sim.oats {
			if sim.oats[k].live() {
				live++
			}
		}
		if tubes < 200 || tubes > 1400 {
			t.Fatalf("tick %d: %d tube cells", tick, tubes)
		}
		if live < 3 {
			t.Fatalf("tick %d: only %d oats left", tick, live)
		}
		if r := mo.Readout(ScenePhysarum, nil); r == "" || len([]rune(r)) > 28 {
			t.Fatalf("tick %d: readout %q", tick, r)
		}
	}
	if len(born) < 12 {
		t.Fatalf("only %d oats over the whole run: the dish isn't being restocked", len(born))
	}
}

func TestPhysarumToastAndMaterials(t *testing.T) {
	if !strings.Contains(physarumToast, "Enter") || !strings.HasPrefix(physarumToast, "✦ physarum · ") {
		t.Fatalf("toast %q", physarumToast)
	}
	for m := matPhLemon; m <= matPhAgar; m++ {
		if h, ok := MatHex(m); !ok || h == "" {
			t.Fatalf("material %d has no colour", m)
		}
	}
}

// The budgets: the first frame (growing the dish included) must not stall the TUI, which
// cycles through every scene when you click the HUD; a tick and a full-screen frame stay
// cheap. It logs the numbers; DXH_BIO_BUDGET=1 enforces ~30 ms / 2 ms / 3 ms.
func TestPhysarumBudgets(t *testing.T) {
	if testing.Short() {
		t.Skip("timing")
	}
	best := func(n int, f func()) time.Duration {
		b := time.Hour
		for i := 0; i < n; i++ {
			t0 := time.Now()
			f()
			b = min(b, time.Since(t0))
		}
		return b
	}
	first := best(3, func() {
		var mo Motion
		mo.Frame(ScenePhysarum, 184, 44, CenteredAnchor(184, 44), nil)
	})
	var mo Motion
	mo.Step(ScenePhysarum, true)
	tick := best(20, func() {
		mo.Vel = MaxVel
		mo.Step(ScenePhysarum, true)
	})
	frame := best(10, func() { mo.Frame(ScenePhysarum, 184, 44, CenteredAnchor(184, 44), nil) })
	t.Logf("first frame %v, typing tick %v, 184×44 frame %v", first, tick, frame)
	if os.Getenv("DXH_BIO_BUDGET") == "" {
		return // wall time on a shared CI runner proves little; set DXH_BIO_BUDGET=1 to enforce
	}
	if first > 30*time.Millisecond || tick > 2*time.Millisecond || frame > 3*time.Millisecond {
		t.Fatalf("over budget: first frame %v, tick %v, frame %v", first, tick, frame)
	}
}

// Enter pressed again and again, until the dish is full and drops replace live flakes: the
// pulse keeps its pacemaker, the network stays linked, and each new flake must be reached.
func TestPhysarumSurvivesEnterSpam(t *testing.T) {
	var mo Motion
	for i := 0; i < 100; i++ {
		mo.Step(ScenePhysarum, true)
	}
	sim := mo.bio.physarum.sim
	for d := 0; d < 12; d++ {
		mo.Send(ScenePhysarum, true)
		var o *phOat
		for k := range sim.oats {
			if p := &sim.oats[k]; p.used && p.dropped && p.born == sim.step {
				o = p
			}
		}
		for i := 0; i < 24; i++ { // three surveys, at the boosted pace
			mo.Step(ScenePhysarum, true)
		}
		if o.reached != 0 && sim.netGap(o.x, o.y, 6) >= 6 {
			t.Fatalf("drop %d: an isolated flake counts as reached", d)
		}
		if sim.oats[sim.pace].reached == 0 || !sim.oats[sim.pace].live() {
			t.Fatalf("drop %d: the pacemaker is a flake the network hasn't reached", d)
		}
		if sim.linked < 3 {
			t.Fatalf("drop %d: only %d flakes linked", d, sim.linked)
		}
	}
}

// The streaming swell really travels: over one cycle the band's distance along the network
// goes out most of the network's reach and comes back.
func TestPhysarumStreamingGoesOutAndBack(t *testing.T) {
	var mo Motion
	sim := mo.bio.physarum.ensure(mo.state(ScenePhysarum))
	if sim.reach < 30*16 {
		t.Fatalf("a fresh dish's network reaches only %d cells from the pacemaker", sim.reach/16)
	}
	var trace []int32
	for k := 0; k < phWavePeriod; k++ {
		trace = append(trace, sim.reach*(256-phCos[sim.wave*256/phWavePeriod])/512)
		mo.Step(ScenePhysarum, true)
	}
	peak := 0
	for k := range trace {
		if trace[k] > trace[peak] {
			peak = k
		}
	}
	if trace[peak] < 25*16 || trace[0] > 4*16 || trace[len(trace)-1] > 6*16 {
		t.Fatalf("the swell reaches %d cells out, starts at %d and ends at %d", trace[peak]/16, trace[0]/16, trace[len(trace)-1]/16)
	}
	if peak < phWavePeriod/3 || peak > phWavePeriod*2/3 {
		t.Fatalf("the swell turns back at tick %d of %d", peak, phWavePeriod)
	}
}

// Odd anchors (no open area, a zero radius) still draw, and finish.
func TestPhysarumDegenerateAnchors(t *testing.T) {
	var mo Motion
	for _, an := range []spaceAnchor{
		{cx: 50, cy: 40, r: 0, top: 40, bottom: 40, chatTop: 0, chatBottom: 80},
		{cx: 50, cy: 40, r: 30, top: 60, bottom: 20, chatTop: 0, chatBottom: 80},
		{cx: -500, cy: 40, r: 30, top: 0, bottom: 80, chatTop: 0, chatBottom: 80},
	} {
		mo.Frame(ScenePhysarum, 60, 20, an, nil)
	}
}
