package pixel

import (
	"math"
	"testing"
)

// Drawn several times a tick, a scene glides: its drift and distance move a little every
// frame, and after a whole tick's worth of frames it is where one Step would have put it.
func TestAdvanceInFractionsGlidesToWhereStepsGo(t *testing.T) {
	var whole, glide Motion
	lastDrift := 0.0
	for tick := 0; tick < 40; tick++ {
		if tick%9 == 0 { // typing now and then
			whole.Key(false)
			glide.Key(false)
		}
		if tick == 20 {
			whole.Send(SceneHole, true)
			glide.Send(SceneHole, true)
		}
		whole.Step(SceneHole, true)
		for f := 0; f < 5; f++ {
			glide.Advance(SceneHole, true, 0.2)
			if glide.Drift <= lastDrift {
				t.Fatalf("tick %d frame %d: the drift should move every frame", tick, f)
			}
			lastDrift = glide.Drift
		}
		if glide.Tick != whole.Tick || glide.Event != whole.Event || glide.Vel != whole.Vel ||
			math.Abs(glide.Drift-whole.Drift) > 1e-9 || math.Abs(glide.Pos-whole.Pos) > 1e-9 {
			t.Fatalf("after tick %d, frames ended at tick %d drift %v pos %v vel %v, Step at tick %d drift %v pos %v vel %v",
				tick, glide.Tick, glide.Drift, glide.Pos, glide.Vel, whole.Tick, whole.Drift, whole.Pos, whole.Vel)
		}
	}
}
