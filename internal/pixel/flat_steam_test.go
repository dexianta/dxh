package pixel

import (
	"math"
	"testing"
)

// The engine's end is drawn for whole cells, so it has to stand on them.
func TestFlatSteamStandsOnCells(t *testing.T) {
	for _, r := range steamFront.rows {
		if len(r) != steamFront.w {
			t.Fatalf("a row of the engine's end is %d wide, not %d: %q", len(r), steamFront.w, r)
		}
	}
	for _, size := range [][2]int{{289, 89}, {333, 90}, {240, 70}, {200, 60}} {
		mo := Motion{Seed: 7}
		mo.Step(SceneSteam, true)
		an, st := trainWindow(size[0], size[1]), mo.state(SceneSteam)
		c := &dotCanvas{w: size[0] * 2, h: size[1] * 4}
		c.ink, c.mat = make([]uint8, c.w*c.h), make([]pixelMat, c.w*c.h)
		v := steamOnCells(layTrain(newPen(c, an), an, st))
		if x, y, wide := steamCorner(v); x%fineW != 0 || y%fineH != 0 || wide < 12 {
			t.Errorf("%v: the engine's end is off the cells: corner (%d, %d), %d wide", size, x, y, wide)
		}
	}
}

// The boiler is round: up its side it goes from shade through light and back, and the fire shows
// under the cab.
func TestFlatSteamEngineIsRound(t *testing.T) {
	mo := Motion{Seed: 7}
	mo.Step(SceneSteam, true)
	an, st := trainWindow(289, 89), mo.state(SceneSteam)
	c := &dotCanvas{w: 578, h: 356}
	c.ink, c.mat = make([]uint8, c.w*c.h), make([]pixelMat, c.w*c.h)
	v := layTrain(newPen(c, an), an, st)
	at := func(s, w, h float64) (frgb, bool) {
		q := v.at(s, w, h)
		ds, dw, dh := v.ray(q.x, q.y/iceDotH)
		l := look{ds: ds, dw: dw, dh: dh, far: math.Inf(1)}
		l.engine(v)
		return l.c, !math.IsInf(l.far, 1)
	}
	tone := func(c frgb) int {
		for i, d := range steamIron {
			if c == d {
				return i
			}
		}
		return -1
	}
	var up []int
	for _, a := range []float64{-.7, -.1, .35, .7, 1} {
		q := hoop(3, steamRound, a)
		c, ok := at(q.s, q.w, q.h)
		if !ok {
			t.Fatalf("no boiler at %.2f round it", a)
		}
		up = append(up, tone(c))
	}
	for i := 1; i < len(up); i++ {
		if up[i] <= up[i-1] {
			t.Errorf("up the boiler's side its tones go %v: they should lighten all the way", up)
			break
		}
	}
	if c, ok := at(7.2, .9, 1.1); !ok || c[0] < 200 || c[2] > 120 {
		t.Errorf("no fire under the cab: %v %v", c, ok)
	}
	if _, ok := at(3, 0, 5.5); ok {
		t.Error("there's something of the engine above its domes")
	}
}
