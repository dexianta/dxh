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
func TestMurmurationStaysInViewAndTogether(t *testing.T) {
	for _, energy := range []float64{0, 1} {
		f := &flock{}
		for k := 0; k < 6; k++ {
			f.advance(100, energy)
			if share := f.inView(); share < 0.9 {
				t.Fatalf("energy %.0f, step %d: only %.0f%% of the flock in view", energy, f.step, share*100)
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
				t.Fatalf("energy %.0f, step %d: the flock has scattered (spread %.1f)", energy, f.step, spread)
			}
		}
	}
}

// Enter sends a falcon through the flock: the birds near it are alarmed, and the alarm
// spreads from bird to bird — far beyond the falcon's reach — then dies away.
func TestMurmurationFalconAlarmSpreadsAsAWave(t *testing.T) {
	var mo Motion
	for i := 0; i < 50; i++ {
		mo.Step(SceneMurmuration, true)
	}
	mo.Send(SceneMurmuration, true)
	if got := mo.Readout(SceneMurmuration, nil); got != "falcon!" {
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
		mo.Step(SceneMurmuration, true)
		peak = max(peak, alarmed())
	}
	if peak < 100 {
		t.Fatalf("the alarm should spread through the flock, peaked at %d birds", peak)
	}
	for i := 0; i < 120; i++ {
		mo.Step(SceneMurmuration, true)
	}
	if n := alarmed(); n > peak/4 {
		t.Fatalf("the alarm should die away, still %d birds", n)
	}
	if got := mo.Readout(SceneMurmuration, nil); !strings.Contains(got, "starlings · roost in ") {
		t.Fatalf("after the falcon: %q", got)
	}
}

// An evening ends with every bird down in the reeds before night; then the next evening's
// birds arrive from the sides and come together in view.
func TestMurmurationEveningCycle(t *testing.T) {
	f := &flock{}
	f.reset(0, int(murRoost*murEvening))
	if got := murmurationReadout(ambientState{}, f); !strings.HasPrefix(got, "going to roost · 1,200") {
		t.Fatalf("roost: %q", got)
	}
	f.advance(int((murNight-murRoost)*murEvening), 0)
	if f.alive != 0 {
		t.Fatalf("every bird should be down by nightfall, %d still up", f.alive)
	}
	if got := murmurationReadout(ambientState{}, f); got != "roosting · night" {
		t.Fatalf("night: %q", got)
	}
	f.advance(int((1-murNight)*murEvening)+1, 0)
	if f.evening != 1 || f.alive != murBirds {
		t.Fatalf("a new evening should begin with the whole flock: evening %d, %d birds", f.evening, f.alive)
	}
	if got := murmurationReadout(ambientState{}, f); got != "starlings gathering · 1,200" {
		t.Fatalf("gathering: %q", got)
	}
	f.advance(300, 0)
	if share := f.inView(); share < 0.85 {
		t.Fatalf("the arriving birds should come together in view, %.0f%% are", share*100)
	}
}

// The flock only flies while it's shown, and the same inputs always give the same flock.
func TestMurmurationDeterministicAndOnlyWhenShown(t *testing.T) {
	var a, b Motion
	for i := 0; i < 30; i++ {
		a.Step(SceneMurmuration, true)
		b.Step(SceneMurmuration, true)
		if i == 10 {
			a.Send(SceneMurmuration, true)
			b.Send(SceneMurmuration, true)
		}
	}
	for i := range a.starlings.p {
		if a.starlings.p[i] != b.starlings.p[i] {
			t.Fatalf("two identical runs diverged at %d", i)
		}
	}
	step := a.starlings.step
	a.Step(SceneMurmuration, false)
	a.Step(SceneWarp, true)
	if a.starlings.step != step {
		t.Fatalf("the flock should hold still while another scene (or none) is shown")
	}
}

// Every murmuration material has a colour.
func TestMurmurationMaterialsHaveColours(t *testing.T) {
	for m := matDuskLow; m <= matFalcon; m++ {
		if h, ok := MatHex(m); !ok || h == "" {
			t.Fatalf("material %d has no colour", m)
		}
	}
}
