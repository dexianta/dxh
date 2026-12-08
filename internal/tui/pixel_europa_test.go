package tui

import (
	"math"
	"testing"
)

func TestEuropaKeplerUnwrappedAndResonantFlyby(t *testing.T) {
	// 1. keplerNu must increase monotonically from 0 (perijove) -> π (apojove) -> 2π (perijove)
	//    with no jump/wrap at apojove (phase = 0.5).
	const e = 0.72
	prev := -1.0
	for i := 0; i <= 100; i++ {
		ph := float64(i) / 100.0
		nu := keplerNu(ph, e)
		if nu <= prev {
			t.Fatalf("keplerNu not strictly increasing at phase=%.2f: prev=%.4f nu=%.4f", ph, prev, nu)
		}
		prev = nu
	}
	if mid := keplerNu(0.5, e); math.Abs(mid-math.Pi) > 1e-6 {
		t.Fatalf("expected apojove at phase=0.5 to give nu=π, got %.6f", mid)
	}

	// 2. Europa's 4:1 resonant angle meets the spacecraft at perijove at phase=0 and is
	//    continuous (mod 2π) across loop -> loop+1 transitions.
	g := europaGeom{cx: 80, cy: 60, rJup: 5, rEuropa: 15, maxApo: 55}
	for loop := 10; loop < 25; loop++ {
		q, apo, apsis := europaLoop(loop, g)
		sx, sy := europaPoint(g, q, apo, apsis, 0)
		ea0 := europaMoonAngle(loop, 0, g)
		ex := g.cx + math.Cos(ea0)*g.rEuropa*europaStretchX
		ey := g.cy + math.Sin(ea0)*g.rEuropa
		dist := math.Hypot(sx-ex, sy-ey)
		if dist > g.rEuropa*0.1*europaStretchX {
			t.Fatalf("loop %d: expected Europa rendezvous at perijove, got dist=%.2f (craft=%.1f,%.1f moon=%.1f,%.1f)", loop, dist, sx, sy, ex, ey)
		}

		eaEnd := europaMoonAngle(loop, 1, g)
		eaNext := europaMoonAngle(loop+1, 0, g)
		if d := math.Abs(math.Mod(eaEnd-eaNext, 2*math.Pi)); d > 1e-6 && math.Abs(d-2*math.Pi) > 1e-6 {
			t.Fatalf("loop %d -> %d: Europa angle jumped across loop boundary (end=%.4f next=%.4f)", loop, loop+1, eaEnd, eaNext)
		}
	}
}

func TestEuropaFramingKeepsClipperVisible(t *testing.T) {
	cases := []struct {
		name         string
		cols, rows   int
		expectShiftL bool // wide screens with right-anchored an.cx should pull Jupiter left
	}{
		{name: "small-80x24", cols: 80, rows: 24},
		{name: "narrow-120x36", cols: 120, rows: 36},
		{name: "wide-140x42", cols: 140, rows: 42, expectShiftL: true},
		{name: "wide-160x48", cols: 160, rows: 48, expectShiftL: true},
		{name: "wide-180x50", cols: 180, rows: 50, expectShiftL: true},
		{name: "short-wide-180x24", cols: 180, rows: 24, expectShiftL: true},
		{name: "ultrawide-240x50", cols: 240, rows: 50, expectShiftL: true},
		{name: "tall-narrow-60x60", cols: 60, rows: 60},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := Model{
				width:       tc.cols,
				height:      tc.rows,
				sidebarTopY: -1, sidebarEndY: -2,
				tipTopY: -1, tipEndY: -2,
			}
			chatTopRow, chatBottomRow := 2, tc.rows-6
			an := m.spaceAnchorFor(chatTopRow, chatBottomRow)
			c := newDotCanvas(tc.cols*2, tc.rows*4)
			g := europaFrame(c, an)

			top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
			if tc.expectShiftL && g.cx >= an.cx {
				t.Fatalf("expected Jupiter cx (%.1f) to shift left of spaceAnchor cx (%.1f) on %s", g.cx, an.cx, tc.name)
			}
			if g.maxApo <= 0 {
				t.Fatalf("expected positive maxApo, got %.2f", g.maxApo)
			}

			sawRightSwing := false
			sawLeftSwing := false
			for loop := 0; loop < 60; loop++ {
				q, apo, apsis := europaLoop(loop, g)
				if q >= apo {
					t.Fatalf("loop %d: expected perijove q (%.2f) < apojove apo (%.2f)", loop, q, apo)
				}
				e := (apo - q) / (apo + q)
				for step := 0; step <= 100; step++ {
					phase := float64(step) / 100.0
					nu := keplerNu(phase, e)
					sx, sy := europaPoint(g, q, apo, apsis, nu)
					if sx < 0 || sx >= float64(c.w) || sy < top || sy >= bottom {
						t.Fatalf("loop %d phase %.2f: Clipper (%.2f, %.2f) out of bounds x∈[0, %d) y∈[%.1f, %.1f) (cx=%.1f cy=%.1f maxApo=%.1f)",
							loop, phase, sx, sy, c.w, top, bottom, g.cx, g.cy, g.maxApo)
					}
					if sx > g.cx+g.rEuropa*europaStretchX {
						sawRightSwing = true
					}
					if sx < g.cx-g.rEuropa*europaStretchX {
						sawLeftSwing = true
					}

					ea := europaMoonAngle(loop, phase, g)
					ex := g.cx + math.Cos(ea)*g.rEuropa*europaStretchX
					ey := g.cy + math.Sin(ea)*g.rEuropa
					if ex < 0 || ex >= float64(c.w) || ey < top || ey >= bottom {
						t.Fatalf("loop %d phase %.2f: Europa (%.2f, %.2f) out of bounds x∈[0, %d) y∈[%.1f, %.1f)",
							loop, phase, ex, ey, c.w, top, bottom)
					}
				}
			}
			if !sawRightSwing || !sawLeftSwing {
				t.Fatalf("expected rosette to sample both right-swinging (%v) and left-swinging (%v) petals", sawRightSwing, sawLeftSwing)
			}
		})
	}
}
