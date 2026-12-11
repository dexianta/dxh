package pixel

import "testing"

// Typing's own throttle rises with keystrokes and eases off with the throttle, but Enter's
// surge doesn't touch it: calm scenes can follow the typist without jumping on every Enter.
func TestTypedThrottleIgnoresEntersSurge(t *testing.T) {
	var mo Motion
	mo.Send(SceneRain, true)
	if mo.Vel <= 0 || mo.Typed != 0 {
		t.Fatalf("Enter at rest: Vel %v, Typed %v; want a surge in Vel only", mo.Vel, mo.Typed)
	}
	for range 40 {
		mo.Step(SceneRain, true)
	}
	for range 30 {
		mo.Key(false)
	}
	if mo.Typed <= 1 || mo.Typed > mo.Vel {
		t.Fatalf("typing: Typed %v should rise and never pass Vel %v", mo.Typed, mo.Vel)
	}
	for range 400 {
		mo.Step(SceneRain, true)
		if mo.Typed > mo.Vel {
			t.Fatalf("easing off: Typed %v passed Vel %v", mo.Typed, mo.Vel)
		}
	}
	if mo.Vel != 0 || mo.Typed != 0 {
		t.Fatalf("both should come to rest, got Vel %v Typed %v", mo.Vel, mo.Typed)
	}
}
