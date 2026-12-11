package pixel

import (
	"fmt"
	"image"
	"math"
	"os"
	"strings"
	"testing"
)

// rocketAt sets a fresh classic clock to mission time t of the first launch.
func rocketAt(mo *Motion, t float64) {
	mo.Pos, mo.Vel, mo.Typed, mo.TypedPos = 0, 0, 0, 0
	mo.Drift = (t + rocketPad) / rocketIdleRate
}

func rocketMission(mo *Motion) float64 { return rocketClock(mo.state(SceneRocket)).t }

// TestRocketStrips writes strips and GIFs of the climb for eyeballing:
//
//	DXH_ROCKET_STRIP=/tmp/rocket go test ./internal/pixel -run TestRocketStrips
func TestRocketStrips(t *testing.T) {
	dir := os.Getenv("DXH_ROCKET_STRIP")
	if dir == "" {
		t.Skip("set DXH_ROCKET_STRIP=<dir> to write strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const cols, rows = 120, 40
	an := CenteredAnchor(cols, rows)
	shot := func(mo *Motion) *image.RGBA {
		cells, _ := mo.Frame(SceneRocket, cols, rows, an, nil)
		return cellsPNG(cells, cols, rows)
	}
	var notes strings.Builder
	only := os.Getenv("DXH_ROCKET_ONLY") // e.g. "ascent,staging"
	want := func(name string) bool { return only == "" || strings.Contains(only, name) }

	// 1. The whole ascent, a frame every 30 s of mission time, then the coast.
	if want("ascent") {
		var mo Motion
		var fr []*image.RGBA
		times := []float64{-6, 0}
		for s := 30.0; s <= 690; s += 30 {
			times = append(times, s)
		}
		times = append(times, 720, 780, 840, 885)
		notes.WriteString("ascent frames (row-major, 6 a row):")
		for _, tm := range times {
			rocketAt(&mo, tm)
			fr = append(fr, shot(&mo))
			fmt.Fprintf(&notes, " [%s]", mo.Readout(SceneRocket, nil))
		}
		notes.WriteString("\n")
		writePNG(t, dir+"/rocket_ascent.png", shoreGrid(fr, 6))
	}
	// 2. Staging frame by frame (every 0.1 s of real time at idle pace), then the ring and the
	// tower, then S-II cutoff.
	if want("staging") {
		for _, run := range []struct {
			name           string
			from, to, step float64
			per            int
		}{{"staging", 161.2, 170.2, 0.1, 10}, {"skirt_tower", 191.8, 201.8, 0.25, 8}, {"sii_cutoff", 547.6, 556.6, 0.2, 9}} {
			var mo Motion
			var fr []*image.RGBA
			for tm := run.from; tm < run.to; tm += run.step {
				rocketAt(&mo, tm)
				fr = append(fr, shot(&mo))
			}
			writePNG(t, dir+"/rocket_"+run.name+".png", shoreGrid(fr, run.per))
		}
	}
	// 3. Enter at 20 fps from the moment it fires until it has faded, at four moments.
	if want("enter") {
		for _, at := range []struct {
			name string
			t    float64
		}{{"low", 25}, {"high", 130}, {"j2", 300}, {"coast", 780}} {
			var mo Motion
			rocketAt(&mo, at.t)
			mo.Send(SceneRocket, true)
			var fr []*image.RGBA
			var gs []*image.Paletted
			for range 48 {
				im := shot(&mo)
				fr = append(fr, im)
				gs = append(gs, shorePaletted(im))
				mo.Advance(SceneRocket, true, shoreFrameAt)
			}
			writePNG(t, dir+"/rocket_enter_"+at.name+".png", shoreGrid(fr, 8))
			if at.name == "low" {
				writeShoreGIF(t, dir+"/rocket_enter.gif", gs)
			}
			fmt.Fprintf(&notes, "enter at T+%.0f: mission clock moved %.1f s over 2.4 s (idle alone: 2.4 s)\n", at.t, rocketMission(&mo)-at.t)
		}
	}
	// 4. TUI-like frames: prose down the left, the scene only in the blank cells.
	if want("tui") {
		const tc, tr = 184, 44
		ta := proseAnchor(tc, 2, 40)
		var fr []*image.RGBA
		for _, tm := range []float64{-3, 20, 100, 166, 420, 790} {
			var mo Motion
			rocketAt(&mo, tm)
			cells, _ := mo.Frame(SceneRocket, tc, tr, ta, nil)
			fr = append(fr, shoreProse(cells, tc, tr, 2, 40))
		}
		writePNG(t, dir+"/rocket_tui.png", stack(fr, 6, false))
	}
	// 5. 3x zooms: the rocket near the ground, and staging.
	if want("zoom") {
		crop := image.Rect(int(an.cx-70)*4, int(an.chatTop)*4, int(an.cx+70)*4, int(an.chatBottom)*4)
		var zs []*image.RGBA
		for _, tm := range []float64{-1, 6, 18} {
			var mo Motion
			rocketAt(&mo, tm)
			zs = append(zs, shoreZoom(shot(&mo), crop, 3))
		}
		writePNG(t, dir+"/rocket_zoom_ground.png", stack(zs, 6, true))
		zs = nil
		for _, tm := range []float64{160, 162.5, 163.2, 165, 168} {
			var mo Motion
			rocketAt(&mo, tm)
			zs = append(zs, shoreZoom(shot(&mo), crop, 3))
		}
		writePNG(t, dir+"/rocket_zoom_staging.png", stack(zs, 6, true))
		for _, z := range []struct {
			name  string
			times []float64
		}{{"skirt_tower", []float64{192, 193, 195, 198.2, 199, 200.5}}, {"sii_sep", []float64{548, 549.2, 550, 552.5, 556, 562}}} {
			zs = nil
			for _, tm := range z.times {
				var mo Motion
				rocketAt(&mo, tm)
				zs = append(zs, shoreZoom(shot(&mo), crop, 3))
			}
			writePNG(t, dir+"/rocket_zoom_"+z.name+".png", stack(zs, 6, true))
		}
		// Enter's flare up close, near the ground and on the J-2s: frames 0, 1, 3, 6, 12, 20, 30.
		for _, at := range []struct {
			name string
			t    float64
		}{{"low", 25}, {"j2", 300}, {"pad", -3}} {
			var mo Motion
			rocketAt(&mo, at.t)
			mo.Send(SceneRocket, true)
			zs = nil
			for f := range 31 {
				switch f {
				case 0, 1, 3, 6, 12, 20, 30:
					zs = append(zs, shoreZoom(shot(&mo), crop, 3))
				}
				mo.Advance(SceneRocket, true, shoreFrameAt)
			}
			writePNG(t, dir+"/rocket_zoom_enter_"+at.name+".png", stack(zs, 6, true))
		}
	}
	// 6. GIFs at 20 fps: liftoff (T-9 to T+16) and staging (T+2:40 to T+2:52), at idle pace.
	if want("gif") {
		for _, g := range []struct {
			name     string
			from, to float64
		}{{"liftoff", -9.5, 16}, {"staging", 160, 172}} {
			var mo Motion
			rocketAt(&mo, g.from)
			var gs []*image.Paletted
			for rocketMission(&mo) < g.to {
				gs = append(gs, shorePaletted(shot(&mo)))
				mo.Advance(SceneRocket, true, shoreFrameAt)
			}
			writeShoreGIF(t, dir+"/rocket_"+g.name+".gif", gs)
		}
	}
	// The plume's life: 10 consecutive frames at 20 fps, 3x, at four moments; and how many of
	// its cells change a frame, and how many of those change colour rather than coming or going.
	if want("life") {
		for _, at := range []struct {
			name string
			t    float64
		}{{"low", 20}, {"maxq", 85}, {"ball", 150}, {"j2", 320}} {
			var mo Motion
			rocketAt(&mo, at.t)
			crop := image.Rect(int(an.cx-90)*4, int(an.chatTop+(an.chatBottom-an.chatTop)*0.3)*4, int(an.cx+40)*4, int(an.chatBottom)*4)
			var zs []*image.RGBA
			var gs []*image.Paletted
			var prev []Cell
			changed, flips, lit, n := 0, 0, 0, 0
			for f := range 60 {
				cells, _ := mo.Frame(SceneRocket, cols, rows, an, nil)
				im := cellsPNG(cells, cols, rows)
				if f < 10 {
					zs = append(zs, shoreZoom(im, crop, 3))
				}
				gs = append(gs, shorePaletted(shoreZoom(im, crop, 2)))
				if prev != nil {
					n++
					for i, c := range cells {
						if c.Bits != 0 {
							lit++
						}
						if c != prev[i] {
							changed++
							if c.Bits != 0 && prev[i].Bits != 0 && c.Mat != prev[i].Mat {
								flips++
							}
						}
					}
				}
				prev = cells
				mo.Advance(SceneRocket, true, shoreFrameAt)
			}
			writePNG(t, dir+"/rocket_life_"+at.name+".png", shoreGrid(zs, 5))
			writeShoreGIF(t, dir+"/rocket_life_"+at.name+".gif", gs)
			fmt.Fprintf(&notes, "life at T+%.0f: %.0f lit, %.1f cells change a frame, %.1f of them change colour\n", at.t, float64(lit)/float64(n), float64(changed)/float64(n), float64(flips)/float64(n))
		}
	}
	// Pace: how fast typing runs the clock.
	{
		for _, every := range []int{1, 2, 4} {
			var mo Motion
			for i := range 500 { // a minute of steady typing
				if i%every == 0 {
					mo.Key(false)
				}
				mo.Step(SceneRocket, true)
			}
			fmt.Fprintf(&notes, "typing a key every %d ticks for 60 s: the clock ran %.0f s (%.1fx)\n", every, rocketMission(&mo)+rocketPad, (rocketMission(&mo)+rocketPad)/60)
		}
	}
	notes.WriteString(rocketPaceReport())
	if err := os.WriteFile(dir+"/notes.txt", []byte(notes.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + notes.String())
}

// rocketPaceReport measures, at 20 fps, lit cells and the share that change a frame at several
// moments of the climb (idle, typing, Enter), next to rain's.
func rocketPaceReport() string {
	var b strings.Builder
	const cols, rows = 120, 40
	an := CenteredAnchor(cols, rows)
	measure := func(sc Scene, start float64, mode string) (float64, float64) {
		var mo Motion
		if sc == SceneRocket {
			rocketAt(&mo, start)
		} else {
			for range 200 {
				mo.Step(sc, true)
			}
		}
		if mode == "enter" {
			mo.Send(sc, true)
		}
		var prev []Cell
		changed, lit, frames := 0, 0, 0
		for f := range 120 {
			if mode == "typing" && f%3 == 0 {
				mo.Key(false)
			}
			if mode == "enter" && f >= 44 {
				break
			}
			cells, _ := mo.Frame(sc, cols, rows, an, nil)
			if prev != nil {
				frames++
				for i, c := range cells {
					if c.Bits != 0 {
						lit++
					}
					if c != prev[i] {
						changed++
					}
				}
			}
			prev = cells
			mo.Advance(sc, true, shoreFrameAt)
		}
		return float64(lit) / float64(frames), float64(changed) / float64(frames)
	}
	for _, mode := range []string{"idle", "typing", "enter"} {
		l, ch := measure(SceneRain, 0, mode)
		fmt.Fprintf(&b, "pace 120x40 rain          %-6s: %4.0f lit, %5.1f change a frame (%.1f%%)\n", mode, l, ch, 100*ch/math.Max(l, 1))
		for _, start := range []float64{-5, 30, 120, 300, 780} {
			l, ch := measure(SceneRocket, start, mode)
			fmt.Fprintf(&b, "pace 120x40 rocket T%+5.0f %-6s: %4.0f lit, %5.1f change a frame (%.1f%%)\n", start, mode, l, ch, 100*ch/math.Max(l, 1))
		}
	}
	return b.String()
}

// The readout follows the flight record, and the clock runs at real time when idle.
func TestRocketTimeline(t *testing.T) {
	var mo Motion
	for _, c := range []struct {
		t    float64
		want string
	}{{-5, "T−00:05 · ignition"}, {83, "T+01:23 · max-Q · 14 km"}, {162, "T+02:42 · staging · 66 km"}, {200, "T+03:20 · tower off · 93 km"}, {750, "in orbit · 191 km"}} {
		rocketAt(&mo, c.t)
		if got := mo.Readout(SceneRocket, nil); got != c.want {
			t.Errorf("T%+.0f: readout %q, want %q", c.t, got, c.want)
		}
		if n := len([]rune(mo.Readout(SceneRocket, nil))); n > 30 {
			t.Errorf("T%+.0f: readout %d runes", c.t, n)
		}
	}
	rocketAt(&mo, 100)
	for range 250 { // 30 s
		mo.Step(SceneRocket, true)
	}
	if got := rocketMission(&mo); math.Abs(got-130) > 0.01 {
		t.Errorf("idle: 30 s on the clock should be 30 s of mission time, got T+%.2f", got)
	}
	// Launches follow one another, each starting on the pad.
	for _, seed := range varietySeeds {
		mo := Motion{Seed: seed}
		prev := rocketClock(mo.state(SceneRocket))
		for d := 0.0; d < 2000; d += 1 {
			mo.Drift = d
			rt := rocketClock(mo.state(SceneRocket))
			if rt.loop != prev.loop && (rt.loop != prev.loop+1 || rt.t > -rocketPad+4 || prev.t < rocketOrbit+100) {
				t.Fatalf("seed %#x: launch %d at T%+.0f followed by launch %d at T%+.0f", seed, prev.loop, prev.t, rt.loop, rt.t)
			}
			prev = rt
		}
	}
}

// Enter flares the engines at every stage of the climb: it lights something within its first
// frames, only ever adds light, and leaves no trace once it has faded.
func TestRocketEnterAddsLightAndLeavesNoTrace(t *testing.T) {
	const cols, rows = 120, 40
	an := proseAnchor(cols, 2, 36)
	for _, seed := range varietySeeds {
		for _, at := range []float64{-4, 2, 25, 100, 150, 163, 300, 600, 705, 780} {
			var mo, calm Motion
			mo.Seed, calm.Seed = seed, seed
			rocketAt(&mo, at)
			rocketAt(&calm, at)
			mo.Send(SceneRocket, true)
			calm.Vel = mo.Vel
			lit := 0
			for f := range 46 {
				cells, _ := mo.Frame(SceneRocket, cols, rows, an, nil)
				still, _ := calm.Frame(SceneRocket, cols, rows, an, nil)
				n := 0
				for i, c := range cells {
					if c != still[i] {
						n++
					}
					if still[i].Bits&^c.Bits != 0 {
						t.Fatalf("seed %#x T%+.0f frame %d: Enter blanked dots", seed, at, f)
					}
				}
				if f >= 1 && f <= 4 {
					lit = max(lit, n)
				}
				if f == 45 && n != 0 {
					t.Fatalf("seed %#x T%+.0f: the flare left %d cells changed after it faded", seed, at, n)
				}
				mo.Advance(SceneRocket, true, shoreFrameAt)
				calm.Advance(SceneRocket, true, shoreFrameAt)
			}
			if lit < 3 {
				t.Errorf("seed %#x T%+.0f: Enter changed only %d cells in its first frames", seed, at, lit)
			}
		}
	}
}

// The shared ambient checks (ambient_test.go), run for the rocket until it joins their lists.
func TestRocketAmbientChecks(t *testing.T) {
	sc := SceneRocket
	for _, seed := range varietySeeds {
		mo := Motion{Seed: seed}
		cells, _ := mo.Frame(sc, 180, 56, CenteredAnchor(180, 56), nil)
		if lit := litCells(cells); lit < 200 {
			t.Errorf("seed %#x: only %d lit cells on a fresh clock", seed, lit)
		}
		mo = Motion{Seed: seed, Pos: 2e6, Drift: 5e5, Vel: 1}
		cells, _ = mo.Frame(sc, 180, 56, CenteredAnchor(180, 56), nil)
		if lit := litCells(cells); lit < 40 {
			t.Errorf("seed %#x: only %d lit cells on a long-running clock", seed, lit)
		}
		if got := mo.Readout(sc, nil); got == "" || strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
			t.Errorf("seed %#x: readout %q on a long-running clock", seed, got)
		}
	}
	for _, seed := range varietySeeds {
		for _, size := range ambientSizes {
			cols, rows := size[0], size[1]
			top, bottom := 3, rows-4
			an := proseAnchor(cols, top, bottom)
			for k := range 3 {
				var calm, mo Motion
				mo.Seed, calm.Seed = seed, seed
				for i := range 30 + 25*k {
					if i%3 == 0 {
						mo.Key(false)
						calm.Key(false)
					}
					mo.Step(sc, true)
					calm.Step(sc, true)
				}
				mo.Send(sc, true)
				calm.Vel = mo.Vel
				differs := false
				for age := 0; age < pixelEventTicks; age++ {
					mo.Step(sc, true)
					calm.Step(sc, true)
					cells, _ := mo.Frame(sc, cols, rows, an, nil)
					again, _ := mo.Frame(sc, cols, rows, an, nil)
					still, _ := calm.Frame(sc, cols, rows, an, nil)
					for i, c := range cells {
						if c != again[i] {
							t.Fatalf("seed %#x %dx%d: a frame drawn twice differs", seed, cols, rows)
						}
						if c == still[i] {
							continue
						}
						differs = true
						added := c.Bits &^ still[i].Bits
						if row := i / cols; row == bottom+1 {
							added &^= 0x09
						}
						if row := i / cols; seed != 0 && added != 0 && (row < top || row > bottom) {
							t.Fatalf("seed %#x %dx%d Enter %d: Enter lit a cell outside the chat band (row %d)", seed, cols, rows, k, row)
						}
					}
				}
				if !differs {
					t.Errorf("seed %#x %dx%d Enter %d: Enter changed nothing", seed, cols, rows, k)
				}
			}
		}
	}
	pace := func(seed uint32, typing bool) float64 {
		mo := Motion{Seed: seed}
		var prev []Cell
		changed := 0
		for i := range 80 {
			if typing {
				mo.Key(false)
			}
			mo.Step(sc, true)
			cells, _ := mo.Frame(sc, 120, 40, CenteredAnchor(120, 40), nil)
			if i >= 20 {
				for j, c := range cells {
					if c.Bits != prev[j].Bits {
						changed++
					}
				}
			}
			prev = cells
		}
		return float64(changed) / 60
	}
	for _, typing := range []bool{false, true} {
		classic := pace(0, typing)
		for _, seed := range varietySeeds[1:] {
			if r := pace(seed, typing) / math.Max(classic, 1); r < 0.6 || r > 1.6 {
				t.Errorf("seed %#x typing=%v: pace %.2f of the classic's", seed, typing, r)
			}
		}
	}
	an := spaceAnchor{cx: 150, cy: 76, r: 84, top: 8, bottom: 144, chatTop: 8, chatBottom: 144}
	for _, seed := range []uint32{0, replaySeed, 0xC0FFEE} {
		seen := map[string]bool{}
		for k := range 6 {
			c := newDotCanvas(240, 144)
			drawRocketField(c, an, ambientState{pos: 500, drift: 30, vel: 1, event: 13, eventPos: 100 + 61*float64(k), seed: seed})
			seen[string(c.ink)] = true
		}
		switch {
		case seed == 0 && len(seen) != 1:
			t.Errorf("the classic Enter should be the same wherever it fires, got %d", len(seen))
		case seed != 0 && len(seen) < 3:
			t.Errorf("seed %#x: 6 Enters drew only %d different flourishes", seed, len(seen))
		}
	}
}

// Every note the rocket can show is short and plain (the shared length test only reaches the
// standing notes from a fresh clock).
func TestRocketNotes(t *testing.T) {
	all := append([]string{rocketLiftoffNote, rocketMaxQNote, rocketStagingNote, rocketSkirtNote, rocketTowerNote,
		rocketCutoffNote, rocketOrbitNote, rocketFlareKeroNote, rocketFlareBallNote, rocketFlareHydroNote, rocketGlintNote}, rocketNotes...)
	for _, n := range all {
		if r := len([]rune(n)); r > 170 || strings.Contains(n, "!") {
			t.Errorf("note of %d runes (or with an exclamation mark): %q", r, n)
		}
	}
	// Each event's note shows during it.
	var mo Motion
	for _, c := range []struct {
		t    float64
		note string
		send bool
	}{{2, rocketLiftoffNote, false}, {85, rocketMaxQNote, false}, {165, rocketStagingNote, false}, {195, rocketSkirtNote, false},
		{200, rocketTowerNote, false}, {550, rocketCutoffNote, false}, {720, rocketOrbitNote, false},
		{20, rocketFlareKeroNote, true}, {140, rocketFlareBallNote, true}, {300, rocketFlareHydroNote, true}, {780, rocketGlintNote, true}} {
		rocketAt(&mo, c.t)
		mo.Event = 0
		if c.send {
			mo.Send(SceneRocket, true)
			mo.Advance(SceneRocket, true, 1)
		}
		if got, _ := mo.triviaNow(SceneRocket); got != c.note {
			t.Errorf("T%+.0f: note %q, want %q", c.t, got, c.note)
		}
	}
}

// TestRocketLongReplay writes a long replay of the rocket (typing bursts and an Enter every 211
// ticks, through staging, orbit and into the next launch, at varied seeds and three sizes) to
// compare the WebAssembly build with native byte for byte; a node script outside the repo plays
// the same through pixel.wasm:
//
//	DXH_ROCKET_REPLAY=/tmp/rocket-native.bin go test ./internal/pixel -run TestRocketLongReplay
func TestRocketLongReplay(t *testing.T) {
	path := os.Getenv("DXH_ROCKET_REPLAY")
	if path == "" {
		t.Skip("set DXH_ROCKET_REPLAY=<file> to write the replay")
	}
	var out []byte
	for _, run := range []struct {
		cols, rows int
		seed       uint32
	}{{120, 40, replaySeed}, {184, 44, 0xC0FFEE}, {72, 30, 0}} {
		mo := Motion{Seed: run.seed}
		for s := 0; s < 12000; s++ {
			if s%500 < 200 && s%3 != 0 {
				mo.Key(false)
				mo.Key(s%7 == 0)
			}
			if s%211 == 50 {
				mo.Send(SceneRocket, true)
			}
			mo.Step(SceneRocket, true)
			if s%12 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneRocket, run.cols, run.rows, CenteredAnchor(run.cols, run.rows), nil)
			for _, c := range cells {
				out = append(out, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, figure := mo.Status(SceneRocket, nil)
			out = append(out, caption+"\t"+figure+"\n"...)
		}
		t.Logf("%dx%d seed %#x: replay reached launch %d, T%+.0f", run.cols, run.rows, run.seed, rocketClock(mo.state(SceneRocket)).loop, rocketMission(&mo))
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}
