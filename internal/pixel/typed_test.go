package pixel

import (
	"math"
	"testing"
)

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

// The distance typed at typing's own throttle moves only with keystrokes: Enter's surge carries
// Pos on, but not TypedPos, so a scene's clock can follow typing alone.
func TestTypedDistanceIgnoresEntersSurge(t *testing.T) {
	var mo Motion
	mo.Send(SceneRain, true)
	for range 60 {
		mo.Step(SceneRain, true)
	}
	if mo.Pos <= 0 || mo.TypedPos != 0 {
		t.Fatalf("after Enter at rest: Pos %v, TypedPos %v; want only Pos to move", mo.Pos, mo.TypedPos)
	}
	for range 20 {
		mo.Key(false)
		mo.Step(SceneRain, true)
	}
	if mo.TypedPos <= 0 || mo.TypedPos > mo.Pos {
		t.Fatalf("typing: TypedPos %v should grow and stay within Pos %v", mo.TypedPos, mo.Pos)
	}
}

// The eased throttle follows typing without each keystroke's jolt: it rises and settles over
// about half a second, never stepping by more than a fraction of a keystroke in one frame.
func TestTypedEaseFollowsTypingSmoothly(t *testing.T) {
	var mo Motion
	prev := 0.0
	for f := 0; f < 400; f++ {
		if f < 200 && f%3 == 0 {
			mo.Key(false)
		}
		mo.Advance(SceneEmbers, true, 0.05/0.12)
		if d := math.Abs(mo.TypedEase - prev); d > pixelImpulseKey*0.2 {
			t.Fatalf("frame %d: eased throttle stepped %.3f", f, d)
		}
		prev = mo.TypedEase
		if f == 199 && mo.TypedEase < mo.Typed*0.6 {
			t.Fatalf("eased throttle %.2f lags typing %.2f too far", mo.TypedEase, mo.Typed)
		}
	}
	if mo.TypedEase > 0.05 {
		t.Fatalf("eased throttle %.3f hasn't settled after typing stops", mo.TypedEase)
	}
}
