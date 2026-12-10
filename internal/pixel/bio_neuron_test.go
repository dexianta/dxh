package pixel

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"strings"
	"testing"
)

// neuronRun steps a fresh neuron scene: typing at vel for the first typeTicks ticks, Enter at
// enterAt (if ≥ 0), and returns the Motion after n ticks.
func neuronRun(n int, vel float64, typeTicks, enterAt int) *Motion {
	mo := &Motion{Pos: 300}
	for i := 0; i < n; i++ {
		if i < typeTicks {
			mo.Vel = vel
		}
		if i == enterAt {
			mo.Send(SceneNeuron, true)
		}
		mo.Step(SceneNeuron, true)
	}
	return mo
}

func neuronShot(mo *Motion, cols, rows int, an spaceAnchor) *image.RGBA {
	c := newDotCanvas(cols*2, rows*4)
	mo.bio.neuron.draw(c, an, mo.state(SceneNeuron), mo.Tick)
	return cropBox(canvasPNG(c), an)
}

// TestNeuronStrips writes time strips of the scene for eyeballing:
//
//	DXH_BIO_STRIP=/tmp/bio-neuron go test ./internal/pixel -run TestNeuronStrips
func TestNeuronStrips(t *testing.T) {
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
	}{
		{"gallery", 120, 40, CenteredAnchor(120, 40)},
		{"tui", 184, 44, proseAnchor(184, 2, 38)},
		{"tui160", 160, 40, proseAnchor(160, 2, 34)},
		{"cards", 160, 40, NewAnchor(268, 94, 44, 48, 140, 8, 140)}, // below a Sessions box and tip card
		{"wide", 184, 44, CenteredAnchor(184, 44)},
		{"narrow", 100, 30, proseAnchor(100, 2, 26)}, // falls back to the chat's centre
	}
	for _, sz := range sizes {
		// A spike travelling from the initial segment to the synapse, tick by tick.
		mo := neuronRun(200, 0, 0, -1)
		for mo.Tick < 2000 && mo.bio.neuron.now-mo.bio.neuron.last[0] != 0 {
			mo.Step(SceneNeuron, true)
		}
		var shots []*image.RGBA
		for k := 0; k <= nABind+2; k++ {
			shots = append(shots, neuronShot(mo, sz.cols, sz.rows, sz.an))
			mo.Step(SceneNeuron, true)
		}
		writePNG(t, fmt.Sprintf("%s/neuron_%s_spike.png", dir, sz.name), grid(shots, 4))
		c := newDotCanvas(sz.cols*2, sz.rows*4)
		mo.bio.neuron.draw(c, sz.an, mo.state(SceneNeuron), mo.Tick)
		writePNG(t, fmt.Sprintf("%s/neuron_%s_frame.png", dir, sz.name), canvasPNG(c))
		writePNG(t, fmt.Sprintf("%s/neuron_%s_zoom.png", dir, sz.name), zoom2(shots[nABind-1]))
		// Idle, typing and Enter, every 3 ticks.
		for _, run := range []struct {
			name          string
			vel           float64
			typing, enter int
		}{{"idle", 0, 0, -1}, {"typing", 2.6, 400, -1}, {"enter", 0, 0, 100}} {
			mo := neuronRun(100, run.vel, run.typing, run.enter)
			var shots []*image.RGBA
			for k := 0; k < 12; k++ {
				if run.enter >= 0 && k == 0 {
					mo.Send(SceneNeuron, true)
				}
				shots = append(shots, neuronShot(mo, sz.cols, sz.rows, sz.an))
				for i := 0; i < 2; i++ {
					if run.typing > 0 {
						mo.Vel = run.vel
					}
					mo.Step(SceneNeuron, true)
				}
			}
			writePNG(t, fmt.Sprintf("%s/neuron_%s_%s.png", dir, sz.name, run.name), grid(shots, 4))
		}
	}
}

// cropBox cuts the anchor's open area out of a canvasPNG (4 px per dot each way).
func cropBox(src *image.RGBA, an spaceAnchor) *image.RGBA {
	r := image.Rect(int(an.cx-an.r)*4, int(an.top)*4, int(an.cx+an.r)*4, int(an.bottom)*4).Intersect(src.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		for x := 0; x < r.Dx(); x++ {
			out.Set(x, y, src.At(r.Min.X+x, r.Min.Y+y))
		}
	}
	return out
}

// zoom2 doubles an image's size (for looking at details).
func zoom2(src *image.RGBA) *image.RGBA {
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*2, b.Dy()*2))
	for y := 0; y < b.Dy()*2; y++ {
		for x := 0; x < b.Dx()*2; x++ {
			out.Set(x, y, src.At(x/2, y/2))
		}
	}
	return out
}

// grid lays images out per row, n to a row.
func grid(imgs []*image.RGBA, n int) *image.RGBA {
	var rows []*image.RGBA
	for i := 0; i < len(imgs); i += n {
		rows = append(rows, stack(imgs[i:min(len(imgs), i+n)], 4, true))
	}
	w := 0
	for _, r := range rows {
		w = max(w, r.Bounds().Dx())
	}
	for i, r := range rows {
		if r.Bounds().Dx() < w {
			pad := image.NewRGBA(image.Rect(0, 0, w, r.Bounds().Dy()))
			draw.Draw(pad, pad.Bounds(), &image.Uniform{pngBackground}, image.Point{}, draw.Src)
			for y := 0; y < r.Bounds().Dy(); y++ {
				for x := 0; x < r.Bounds().Dx(); x++ {
					pad.Set(x, y, r.At(x, y))
				}
			}
			rows[i] = pad
		}
	}
	return stack(rows, 0, false)
}

// Every neuron material has a colour.
func TestNeuronMaterialsHaveColours(t *testing.T) {
	for m := matNeuronMembrane; m <= matNeuronPostGlow; m++ {
		if h, ok := MatHex(m); !ok || h == "" {
			t.Fatalf("material %d has no colour", m)
		}
	}
	if !strings.Contains(neuronToast, "Enter") || !strings.HasPrefix(Toast(SceneNeuron), "✦ neuron · ") {
		t.Fatalf("toast %q", neuronToast)
	}
}

// neuronSpikes counts spikes over n ticks at a steady throttle.
func neuronSpikes(n int, vel float64) (spikes []int, posts int) {
	mo := &Motion{Pos: 300}
	last, pf := -1, -100
	for i := 0; i < n; i++ {
		mo.Vel = vel
		mo.Step(SceneNeuron, true)
		nb := &mo.bio.neuron
		if nb.last[0] != last {
			last = nb.last[0]
			spikes = append(spikes, last)
		}
		if nb.postFired != pf {
			pf = nb.postFired
			posts++
		}
	}
	return spikes, posts
}

// At rest the neuron fires now and then on its own (every few seconds); typing raises the
// rate (rate coding) up to a steady train, but never to burst rates, and single spikes alone
// don't fire the next neuron.
func TestNeuronRateCoding(t *testing.T) {
	idle, idlePosts := neuronSpikes(600, 0)
	if len(idle) < 6 || len(idle) > 25 {
		t.Fatalf("idle: %d spikes in 600 ticks (72 s), want a spontaneous one every few seconds", len(idle))
	}
	if idlePosts != 0 {
		t.Fatalf("idle: single spikes fired the next neuron %d times", idlePosts)
	}
	prev := len(idle)
	for _, vel := range []float64{1.4, 2.2, MaxVel} {
		sp, _ := neuronSpikes(600, vel)
		if len(sp) < prev {
			t.Fatalf("vel %.1f: %d spikes, fewer than at a slower pace (%d)", vel, len(sp), prev)
		}
		prev = len(sp)
		for i := 1; i < len(sp); i++ {
			if isi := sp[i] - sp[i-1]; isi < 5 {
				t.Fatalf("vel %.1f: interspike interval %d ticks: typing alone shouldn't burst", vel, isi)
			}
		}
	}
	if prev < 3*len(idle) {
		t.Fatalf("typing flat out fires %d spikes, want well over idle's %d", prev, len(idle))
	}
}

// Enter fires a high-frequency burst that summates in the next neuron and fires it, then a
// deeper after-hyperpolarisation.
func TestNeuronEnterFiresABurst(t *testing.T) {
	for _, seed := range varietySeeds {
		for n := 0; n < 6; n++ { // each Enter's volley has its own pattern
			neuronEnterFiresABurst(t, seed, 300+float64(n)*97.3)
		}
	}
}

func neuronEnterFiresABurst(t *testing.T, seed uint32, pos float64) {
	mo := &Motion{Pos: pos, Seed: seed}
	for i := 0; i < 120; i++ {
		mo.Step(SceneNeuron, true)
	}
	mo.Send(SceneNeuron, true)
	nb := &mo.bio.neuron
	start := nb.now
	var spikes []int
	last, burst, fired, deepest := nb.last[0], false, false, int32(0)
	for i := 0; i < 40; i++ {
		mo.Step(SceneNeuron, true)
		if nb.last[0] != last {
			last = nb.last[0]
			spikes = append(spikes, last-start)
		}
		if strings.HasPrefix(mo.Readout(SceneNeuron, nil), "burst") {
			burst = true
		}
		if nb.postFired == nb.now {
			fired = true
		}
		if i > 16 && i < 30 {
			deepest = min(deepest, nb.v)
		}
	}
	if len(spikes) < 3 || spikes[2]-spikes[0] > 10 || spikes[0] > 6 {
		t.Fatalf("seed %#x pos %v: expected a burst of three or more spikes soon after Enter, got %v", seed, pos, spikes)
	}
	if !burst || !fired {
		t.Fatalf("seed %#x pos %v: burst readout %v, next neuron fired %v", seed, pos, burst, fired)
	}
	if deepest > -7400 {
		t.Fatalf("seed %#x pos %v: expected a deep after-hyperpolarisation after the burst, lowest %d", seed, pos, deepest)
	}
}

// The membrane potential at the soma has the real shape: rest at −70 mV, a threshold near
// −55, an overshoot past +30, an undershoot below rest, and back.
func TestNeuronWaveform(t *testing.T) {
	mo := &Motion{Pos: 300}
	nb := &mo.bio.neuron
	for nb.hs < 600 || nb.now-nb.last[0] != 0 {
		mo.Step(SceneNeuron, true)
	}
	at := func(back int) int { return int(nb.trace[wrapMod(nb.hs-1-back, nTraceLen)]) * 10 }
	peak, pk := -10000, 0
	for b := 0; b < 3; b++ {
		if v := at(b); v > peak {
			peak, pk = v, b
		}
	}
	if peak < 3000 || peak > 4000 {
		t.Fatalf("overshoot %d, want +30…+40 mV", peak)
	}
	if before := at(pk + 1); before < nThresh || before > nThresh+1500 {
		t.Fatalf("the sample before the peak is %d, want near threshold (−55 mV)", before)
	}
	for i := 0; i < 6; i++ {
		mo.Step(SceneNeuron, true)
	}
	low := 0
	for b := 0; b < 12; b++ {
		low = min(low, at(b))
	}
	if low > -7500 || low < -8500 {
		t.Fatalf("after-hyperpolarisation %d, want −75…−85 mV", low)
	}
	quiet := &neuronBio{}
	quiet.start(ambientState{}, false)
	quiet.v = -6000
	quiet.inputs = [nInputRing]neuronInput{}
	quiet.volley = 1 << 30
	quiet.acc = -1 << 30
	for i := 0; i < 80; i++ {
		quiet.advance(ambientState{}, 0)
	}
	if quiet.v < nRest-100 || quiet.v > nRest+100 {
		t.Fatalf("rest %d, want −70 mV", quiet.v)
	}
}

// A spike leaves the initial segment and runs one way to the terminals, a node per tick:
// the white-hot flare moves steadily down the axon and never back.
func TestNeuronSpikeRunsOneWayNodeToNode(t *testing.T) {
	an := CenteredAnchor(120, 40)
	mo := &Motion{Pos: 300}
	nb := &mo.bio.neuron
	for nb.now < 100 || nb.now-nb.last[0] != 0 {
		mo.Step(SceneNeuron, true)
	}
	born := nb.last[0]
	prev := -1
	for k := 1; k < nSites; k++ {
		mo.Step(SceneNeuron, true)
		if nb.last[0] != born {
			break // another spike started: the front is ambiguous from here
		}
		c := newDotCanvas(240, 160)
		nb.draw(c, an, mo.state(SceneNeuron), mo.Tick)
		g := nb.geom
		site := g.sites[k]
		p := g.axon[site]
		if c.at(roundInt(p.x), roundInt(p.y)) != inkLight || c.matAt(roundInt(p.x), roundInt(p.y)) != matFlash {
			t.Fatalf("tick %d: node %d isn't flaring", k, k)
		}
		if site <= prev {
			t.Fatalf("tick %d: the front went backwards (%d → %d)", k, prev, site)
		}
		if k > 1 {
			q := g.axon[g.sites[k-2]]
			if c.matAt(roundInt(q.x), roundInt(q.y)) != matNeuronRefract {
				t.Fatalf("tick %d: the node two behind should be refractory", k)
			}
		}
		prev = site
	}
}

// Drawing doesn't move time: the same state draws the same frame, and a scene that hasn't
// ticked yet still opens mid-life, alive (and the same every time).
func TestNeuronDrawIsPure(t *testing.T) {
	an := CenteredAnchor(120, 40)
	var fresh Motion
	a, _ := fresh.Frame(SceneNeuron, 120, 40, an, nil)
	b, _ := fresh.Frame(SceneNeuron, 120, 40, an, nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("a fresh scene drew two different frames")
		}
	}
	if fresh.bio.neuron.started {
		t.Fatalf("drawing started the simulation")
	}
	mo := neuronRun(90, 2, 40, 60)
	a, _ = mo.Frame(SceneNeuron, 120, 40, an, nil)
	b, _ = mo.Frame(SceneNeuron, 120, 40, an, nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("frame changed without a tick")
		}
	}
}

// The readout stays short and alive.
func TestNeuronReadout(t *testing.T) {
	seen := map[string]bool{}
	mo := &Motion{Pos: 300}
	for i := 0; i < 400; i++ {
		if i > 150 && i < 250 {
			mo.Vel = 2.4
		}
		if i == 300 {
			mo.Send(SceneNeuron, true)
		}
		mo.Step(SceneNeuron, true)
		r := mo.Readout(SceneNeuron, nil)
		if n := len([]rune(r)); n == 0 || n > 24 {
			t.Fatalf("readout %q", r)
		}
		f := strings.Fields(r)
		seen[f[len(f)-1]] = true
	}
	for _, want := range []string{"resting", "spike", "mV", "Hz"} {
		if !seen[want] {
			t.Fatalf("never read %q: %v", want, seen)
		}
	}
}

// The scene is calm: at rest almost nothing changes from tick to tick (the scope's sweep, the
// odd input); a travelling spike or a typing stream changes a small region, never the whole.
func TestNeuronMovesCalmlyAndSmoothly(t *testing.T) {
	an := proseAnchor(184, 2, 38)
	for _, tc := range []struct {
		vel       float64
		mean, max float64
	}{{0, 0.04, 0.12}, {2.4, 0.08, 0.16}} {
		mo := &Motion{Pos: 300}
		for i := 0; i < 80; i++ {
			mo.Vel = tc.vel
			mo.Step(SceneNeuron, true)
		}
		prev, _ := mo.Frame(SceneNeuron, 184, 44, an, nil)
		var sum, worst float64
		const ticks = 60
		for k := 0; k < ticks; k++ {
			mo.Vel = tc.vel
			mo.Step(SceneNeuron, true)
			cells, _ := mo.Frame(SceneNeuron, 184, 44, an, nil)
			var lit, flips float64
			for j := range cells {
				if cells[j].Bits != 0 || prev[j].Bits != 0 {
					lit++
					if cells[j].Ink != prev[j].Ink || cells[j].Mat != prev[j].Mat {
						flips++
					}
				}
			}
			share := flips / lit
			sum += share
			worst = math.Max(worst, share)
			prev = cells
		}
		if sum/ticks > tc.mean || worst > tc.max {
			t.Fatalf("vel %.1f: %.1f%% of lit cells change a tick on average (worst %.1f%%), want ≤ %.0f%% (≤ %.0f%%)",
				tc.vel, 100*sum/ticks, 100*worst, 100*tc.mean, 100*tc.max)
		}
		t.Logf("vel %.1f: %.1f%% of lit cells change a tick on average, worst %.1f%%", tc.vel, 100*sum/ticks, 100*worst)
	}
}

// The scene draws without trouble on any canvas, from tiny to huge, with spikes, inputs and
// a burst in flight.
func TestNeuronDrawsAtAnySize(t *testing.T) {
	mo := neuronRun(140, 2.4, 100, 120)
	for _, sz := range [][2]int{{20, 6}, {40, 10}, {60, 16}, {72, 30}, {100, 30}, {160, 40}, {240, 70}} {
		for _, an := range []spaceAnchor{CenteredAnchor(sz[0], sz[1]), proseAnchor(sz[0], 1, sz[1]-2),
			NewAnchor(float64(sz[0])*1.5, 30, 12, 20, 44, 0, float64(sz[1])*4)} {
			for k := 0; k < 12; k++ {
				c := newDotCanvas(sz[0]*2, sz[1]*4)
				mo.bio.neuron.draw(c, an, mo.state(SceneNeuron), mo.Tick)
				mo.Step(SceneNeuron, true)
			}
		}
	}
}
