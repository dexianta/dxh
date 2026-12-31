package pixel

import (
	"math"
	"testing"
)

func holeFrame(mo *Motion, cols, rows int) *HDFrame {
	an := NewAnchor(float64(cols+105), float64(rows)*2, float64(cols-107)*.95, 8, float64(rows-6)*4, 8, float64(rows-6)*4)
	return mo.FrameHD(SceneHole, cols, rows, an, HDOptions{HalfBlock: true, Fine: true, CropTop: 2, CropBottom: rows - 7})
}

// The gas flows: it moves all the time, faster while you type, and never jumps.
func TestHoleFlows(t *testing.T) {
	const cols, rows = 289, 89
	speed := func(typing bool) float64 {
		mo := Motion{Seed: 7}
		for i := 0; i < 100; i++ {
			mo.Step(SceneHole, true)
		}
		var prev map[int]float64
		sum, n, still := 0.0, 0, 0
		for i := 0; i < 120; i++ {
			if typing && i%2 == 0 {
				mo.Key(false)
			}
			mo.Step(SceneHole, true)
			f := holeFrame(&mo, cols, rows)
			now := map[int]float64{}
			for j := 0; j < len(f.Image.Pix); j += 4 {
				if p := f.Image.Pix[j:]; p[3] != 0 {
					y, x := f.MinRow*3+j/f.Image.Stride, f.MinCol*2+j%f.Image.Stride/4
					now[y*cols*2+x] = .3*float64(p[0]) + .59*float64(p[1]) + .11*float64(p[2])
				}
			}
			step, k := 0.0, 0
			for at, v := range now {
				if o, ok := prev[at]; ok {
					step += math.Abs(v - o)
					k++
				}
			}
			if prev != nil {
				if step == 0 {
					still++
				}
				if step/float64(k) > 14 {
					t.Fatalf("typing %v: the picture jumped by %.1f a pixel in one tick", typing, step/float64(k))
				}
				sum += step / float64(k)
				n++
			}
			prev = now
		}
		if still > n/10 {
			t.Errorf("typing %v: the gas stood still for %d ticks of %d", typing, still, n)
		}
		return sum / float64(n)
	}
	rest, typed := speed(false), speed(true)
	t.Logf("a pixel's change in a tick: %.2f at rest, %.2f typing", rest, typed)
	if typed < rest*1.5 {
		t.Errorf("typing hardly stirs the gas: %.2f against %.2f at rest", typed, rest)
	}
}

// The hole is dark right up to the gas, sky and stars shut out, and its ring of light is whole.
func TestHoleDarkAndRing(t *testing.T) {
	const cols, rows = 289, 89
	mo := Motion{Seed: 7}
	mo.Step(SceneHole, true)
	holeFrame(&mo, cols, rows)
	h := &mo.fluid
	W, cx, cy := h.view.w, h.view.cx, h.view.cy
	kind := map[int]int{}
	for _, i := range h.void {
		kind[int(i)] = 1
	}
	for i := range h.px {
		kind[int(h.px[i].at)] = 2
		if h.px[i].ring {
			kind[int(h.px[i].at)] = 3
		}
	}
	rings, rays := 0, 0
	for a := 0.0; a < 360; a += 2 {
		sn, cs := math.Sincos(a * math.Pi / 180)
		ring, band := false, false
		for r := 0.0; r < 5.9*h.view.s; r += .25 {
			k := kind[int(cy+r*sn)*W+int(cx+r*holeStretch*cs)]
			if k == 0 {
				t.Fatalf("sky shows inside the hole, %.0f degrees round and %.1f M out", a, r/h.view.s)
			}
			ring = ring || k == 3
			band = band || k == 2 && r > 4.6*h.view.s
		}
		if !band {
			rays++
			if ring {
				rings++
			}
		}
	}
	if rays < 60 || rings < rays {
		t.Errorf("the ring shows on %d of the %d rays the gas leaves clear", rings, rays)
	}
}
