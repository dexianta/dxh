package pixel

import (
	"math"
	"strings"
	"testing"
)

// inView is the share of the birds still flying that are inside the visible sky.
func (f *flock) inView() float64 {
	in := 0
	for i := 0; i < murBirds; i++ {
		if !f.landed[i] && math.Abs(f.p[i*3]) < 40 && f.p[i*3+1] > -34 && f.p[i*3+1] < murGround {
			in++
		}
	}
	return float64(in) / float64(max(1, f.alive))
}

// The flock wheels about the sky but stays in view and in one piece, calm or restless.
func TestStarlingsStaysInViewAndTogether(t *testing.T) {
	for _, seed := range varietySeeds {
		for _, energy := range []float64{0, 1} {
			murCheckInView(t, seed, energy)
		}
	}
}

func murCheckInView(t *testing.T, seed uint32, energy float64) {
	{
		f := &flock{seed: seed}
		for k := 0; k < 6; k++ {
			f.advance(100, energy)
			if share := f.inView(); share < 0.9 {
				t.Fatalf("seed %#x, energy %.0f, step %d: only %.0f%% of the flock in view", seed, energy, f.step, share*100)
			}
			var mx, sx float64
			for i := 0; i < murBirds; i++ {
				mx += f.p[i*3]
			}
			mx /= murBirds
			for i := 0; i < murBirds; i++ {
				sx += (f.p[i*3] - mx) * (f.p[i*3] - mx)
			}
			if spread := math.Sqrt(sx / murBirds); spread > 22 {
				t.Fatalf("seed %#x, energy %.0f, step %d: the flock has scattered (spread %.1f)", seed, energy, f.step, spread)
			}
		}
	}
}

// largestGroup is the share of the flying birds in the biggest group of them that are
// linked bird to bird, each within reach (world units) of the next: one flock, not a scatter.
func (f *flock) largestGroup(reach float64) float64 {
	root := make([]int, murBirds)
	for i := range root {
		root[i] = i
	}
	find := func(i int) int {
		for root[i] != i {
			root[i] = root[root[i]]
			i = root[i]
		}
		return i
	}
	for i := 0; i < murBirds; i++ {
		for j := i + 1; j < murBirds && !f.landed[i]; j++ {
			dx, dy, dz := f.p[i*3]-f.p[j*3], f.p[i*3+1]-f.p[j*3+1], f.p[i*3+2]-f.p[j*3+2]
			if !f.landed[j] && dx*dx+dy*dy+dz*dz < reach*reach {
				root[find(i)] = find(j)
			}
		}
	}
	size := map[int]int{}
	best := 0
	for i := 0; i < murBirds; i++ {
		if !f.landed[i] {
			r := find(i)
			size[r]++
			best = max(best, size[r])
		}
	}
	return float64(best) / float64(max(1, f.alive))
}

// The flock stays one flock, in view, all evening, calm or restless, and comes back
// together after every falcon (each message sent brings one). Steering only by its seven
// nearest neighbours, it used to crumble within a minute into dozens of little clumps
// scattered over the sky (its spread stayed small enough to pass the test above).
func TestStarlingsStayOneFlock(t *testing.T) {
	for _, seed := range varietySeeds {
		for _, energy := range []float64{0, 1} {
			f := &flock{seed: seed}
			f.ensure()
			for f.phase() < murRoost {
				if share := f.largestGroup(3); share < 0.95 {
					t.Fatalf("seed %#x, energy %.0f, step %d: the biggest group holds only %.0f%% of the flock", seed, energy, f.step, share*100)
				}
				if share := f.inView(); share < 0.9 {
					t.Fatalf("seed %#x, energy %.0f, step %d: only %.0f%% of the flock in view", seed, energy, f.step, share*100)
				}
				f.strike()
				f.advance(200, energy)
			}
		}
	}
}

// Enter sends a falcon through the flock: the birds near it are alarmed, and the alarm
// spreads from bird to bird — far beyond the falcon's reach — then dies away.
func TestStarlingsFalconAlarmSpreadsAsAWave(t *testing.T) {
	for _, seed := range varietySeeds {
		for strikes := 0; strikes < 3; strikes++ {
			murCheckFalcon(t, seed, strikes)
		}
	}
}

func murCheckFalcon(t *testing.T, seed uint32, strikes int) {
	mo := Motion{Seed: seed}
	mo.starlings.strikes = strikes // as if after other falcons: each comes its own way
	for i := 0; i < 50; i++ {
		mo.Step(SceneStarlings, true)
	}
	mo.Send(SceneStarlings, true)
	if got := mo.Readout(SceneStarlings, nil); got != "falcon!" {
		t.Fatalf("Enter: %q", got)
	}
	alarmed := func() (n int) {
		for _, a := range mo.starlings.agit {
			if a > 0.3 {
				n++
			}
		}
		return n
	}
	peak := 0
	for i := 0; i < murFalconSteps; i++ {
		mo.Step(SceneStarlings, true)
		peak = max(peak, alarmed())
	}
	if peak < 100 {
		t.Fatalf("seed %#x, falcon %d: the alarm should spread through the flock, peaked at %d birds", seed, strikes, peak)
	}
	for i := 0; i < 120; i++ {
		mo.Step(SceneStarlings, true)
	}
	if n := alarmed(); n > peak/4 {
		t.Fatalf("seed %#x, falcon %d: the alarm should die away, still %d birds", seed, strikes, n)
	}
	if got := mo.Readout(SceneStarlings, nil); !strings.Contains(got, " birds · roost in ") {
		t.Fatalf("after the falcon: %q", got)
	}
}

// An evening ends with every bird down in the reeds before night; then the next evening's
// birds arrive from the sides and come together in view.
func TestStarlingsEveningCycle(t *testing.T) {
	for _, seed := range varietySeeds {
		for _, e := range []int{0, 3} {
			murCheckEvening(t, seed, e)
		}
	}
}

func murCheckEvening(t *testing.T, seed uint32, e int) {
	f := &flock{seed: seed}
	f.reset(e, int(murRoost*murEvening))
	if got := starlingsReadout(ambientState{}, f); !strings.HasPrefix(got, "going to roost · 1,200") {
		t.Fatalf("roost: %q", got)
	}
	f.advance(int((murNight-murRoost)*murEvening), 0)
	if f.alive != 0 {
		t.Fatalf("seed %#x, evening %d: every bird should be down by nightfall, %d still up", seed, e, f.alive)
	}
	if got := starlingsReadout(ambientState{}, f); got != "roosting · night" {
		t.Fatalf("night: %q", got)
	}
	f.advance(int((1-murNight)*murEvening)+1, 0)
	if f.evening != e+1 || f.alive != murBirds {
		t.Fatalf("a new evening should begin with the whole flock: evening %d, %d birds", f.evening, f.alive)
	}
	if got := starlingsReadout(ambientState{}, f); got != "gathering · 1,200 birds" {
		t.Fatalf("gathering: %q", got)
	}
	f.advance(300, 0)
	if share := f.inView(); share < 0.85 {
		t.Fatalf("seed %#x, evening %d: the arriving birds should come together in view, %.0f%% are", seed, e+1, share*100)
	}
}

// Each showing and each evening has a little of its own character at a varied seed — where
// the roost is, which way the flock is heading, where its arrivals come from — and each falcon
// its own approach, still through the middle of the flock; seed 0 is the classic evening.
func TestStarlingsEveningsVary(t *testing.T) {
	if murEveFor(0, 5) != (murEve{}) {
		t.Fatal("seed 0 should be the classic evening")
	}
	roosts := map[int]bool{}
	away := map[bool]bool{}
	for _, seed := range varietySeeds[1:] {
		for e := 0; e < 8; e++ {
			eve := murEveFor(seed, e)
			if math.Abs(eve.roostX) > 10 || math.Abs(eve.sides) > 0.4 || math.Abs(eve.arriveY) > 4 {
				t.Fatalf("seed %#x, evening %d: out of bounds %+v", seed, e, eve)
			}
			roosts[int(eve.roostX/2)] = true
			away[eve.away] = true
		}
	}
	if len(roosts) < 6 || len(away) < 2 {
		t.Fatalf("the evenings hardly vary: %d roosts, headings %v", len(roosts), away)
	}
	from := map[bool]bool{}
	for _, seed := range varietySeeds[1:] {
		f := &flock{seed: seed}
		f.ensure()
		for k := 0; k < 6; k++ {
			f.strike()
			from[f.fp[0] < 0] = true
			// halfway through its dive it is at the flock's middle as aimed: its path is mirrored
			// about that point
			var mid [3]float64
			for i := 0; i < 3; i++ {
				mid[i] = f.fp[i] + float64(f.fv[i]*float64(murFalconSteps/2)*murDT)
			}
			if d := math.Hypot(f.fv[0], f.fv[1]); d < 30 || mid[1] > murGround {
				t.Fatalf("seed %#x: a falcon dives at %.1f to %v", seed, d, mid)
			}
		}
	}
	if len(from) < 2 {
		t.Fatal("the falcons always come from the same side")
	}
}

// The flock only flies while it's shown, and the same inputs always give the same flock.
func TestStarlingsDeterministicAndOnlyWhenShown(t *testing.T) {
	var a, b Motion
	for i := 0; i < 30; i++ {
		a.Step(SceneStarlings, true)
		b.Step(SceneStarlings, true)
		if i == 10 {
			a.Send(SceneStarlings, true)
			b.Send(SceneStarlings, true)
		}
	}
	for i := range a.starlings.p {
		if a.starlings.p[i] != b.starlings.p[i] {
			t.Fatalf("two identical runs diverged at %d", i)
		}
	}
	step := a.starlings.step
	a.Step(SceneStarlings, false)
	a.Step(SceneWarp, true)
	if a.starlings.step != step {
		t.Fatalf("the flock should hold still while another scene (or none) is shown")
	}
}

// Every murmuration material has a colour.
func TestStarlingsMaterialsHaveColours(t *testing.T) {
	for m := matDuskLow; m <= matFalcon; m++ {
		if h, ok := MatHex(m); !ok || h == "" {
			t.Fatalf("material %d has no colour", m)
		}
	}
}

// The flock moves calmly and smoothly: a bird travels a dot or two per tick, even when
// typing makes it restless, and the flock's brightness flows rather than flickering cell by
// cell. (It used to jump ~4 dots a tick at rest and ~12 when typing.)
func TestStarlingsMoveCalmlyAndSmoothly(t *testing.T) {
	an := CenteredAnchor(180, 56)
	v := starlingsFrame(newDotCanvas(360, 224), an)
	for _, seed := range varietySeeds {
		murCheckPace(t, an, v, seed)
	}
}

func murCheckPace(t *testing.T, an spaceAnchor, v murView, seed uint32) {
	for _, tc := range []struct {
		vel, maxMove float64
	}{{0, 2}, {2, 2.8}} {
		mo := Motion{Seed: seed}
		for i := 0; i < 50; i++ {
			mo.Vel = tc.vel
			mo.Step(SceneStarlings, true)
		}
		prev := append([]float64(nil), mo.starlings.p...)
		prevCells, _ := mo.Frame(SceneStarlings, 180, 56, an, nil)
		var move, flips, lit float64
		const ticks = 20
		for k := 0; k < ticks; k++ {
			mo.Vel = tc.vel
			mo.Step(SceneStarlings, true)
			for i := 0; i < murBirds; i++ {
				x0, y0 := v.at(prev[i*3], prev[i*3+1], prev[i*3+2])
				x1, y1 := v.at(mo.starlings.p[i*3], mo.starlings.p[i*3+1], mo.starlings.p[i*3+2])
				move += math.Hypot(x1-x0, y1-y0)
			}
			prev = append(prev[:0], mo.starlings.p...)
			cells, _ := mo.Frame(SceneStarlings, 180, 56, an, nil)
			for j := range cells {
				if cells[j].Bits != 0 || prevCells[j].Bits != 0 {
					lit++
					if cells[j].Ink != prevCells[j].Ink {
						flips++
					}
				}
			}
			prevCells = cells
		}
		if perTick := move / ticks / murBirds; perTick > tc.maxMove {
			t.Fatalf("seed %#x, vel %.0f: birds move %.2f dots a tick, want at most %.1f", seed, tc.vel, perTick, tc.maxMove)
		}
		t.Logf("seed %#x, vel %.0f: %.1f%% flips, %.2f dots a tick", seed, tc.vel, 100*flips/lit, move/ticks/murBirds)
		if share := flips / lit; share > 0.3 {
			t.Fatalf("seed %#x, vel %.0f: %.0f%% of the flock's cells change brightness every tick", seed, tc.vel, share*100)
		}
	}
}

// The scene was first called "murmuration": a saved setting with that name still opens it.
func TestStarlingsAnswersToItsOldName(t *testing.T) {
	if got := Parse("murmuration"); got != SceneStarlings {
		t.Fatalf(`Parse("murmuration") = %q, want starlings`, got)
	}
	if Title(SceneStarlings) != "starlings" || !strings.HasPrefix(Toast(SceneStarlings), "✦ starlings · ") {
		t.Fatalf("title %q, toast %q", Title(SceneStarlings), Toast(SceneStarlings))
	}
}
