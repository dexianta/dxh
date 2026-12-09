package pixel

import (
	"math"
	"testing"
)

// Saturn grows with the open column right of the prose: on a big terminal it's far bigger
// than on a small one, the whole ring system stays on screen on the right, and the globe
// stays inside the open column.
func TestSaturnFillsTheOpenColumn(t *testing.T) {
	small := spaceAnchor{cx: 290, cy: 110, r: 62, top: 40, bottom: 176, chatTop: 4, chatBottom: 176}
	big := spaceAnchor{cx: 470, cy: 170, r: 120, top: 50, bottom: 296, chatTop: 4, chatBottom: 296}
	gs := saturnFrame(newDotCanvas(360, 176), small)
	cb := newDotCanvas(600, 300)
	gb := saturnFrame(cb, big)
	if gb.rp < 90 || gb.rp < gs.rp*1.6 || gs.rp < 45 {
		t.Fatalf("Saturn should be as big as the black hole: rp %.1f (small screen %.1f)", gb.rp, gs.rp)
	}
	for _, tc := range []struct {
		g  saturnGeom
		w  int
		an spaceAnchor
	}{{gs, 360, small}, {gb, 600, big}} {
		// The globe sits in the open column (the rings may sweep off-screen, like the hole's disk).
		if left, right := tc.g.cx-1.15*tc.g.rp, tc.g.cx+1.15*tc.g.rp; left < tc.an.cx-tc.an.r-0.1*tc.g.rp || right > float64(tc.w) {
			t.Fatalf("the globe (%.1f..%.1f) should sit inside the open column (%.1f..%d)", left, right, tc.an.cx-tc.an.r, tc.w)
		}
		if top, bottom := tc.g.cy-saturnOuter*saturnTilt*tc.g.rp, tc.g.cy+saturnOuter*saturnTilt*tc.g.rp; top < tc.an.top || bottom > tc.an.bottom {
			t.Fatalf("the rings (%.1f..%.1f) should fit the open area (%.0f..%.0f)", top, bottom, tc.an.top, tc.an.bottom)
		}
	}
	// And it is drawn there: dots on the B ring's left ansa (the right one may be off-screen).
	drawSaturnField(cb, big, ambientState{})
	lit := 0
	for y := int(gb.cy - 12); y <= int(gb.cy+12); y++ {
		for x := int(math.Max(0, gb.cx-1.8*1.15*gb.rp)); x <= int(gb.cx-1.3*1.15*gb.rp); x++ {
			if m := cb.matAt(x, y); cb.at(x, y) != inkNone && (m == matRingBright || m == matRingA) {
				lit++
			}
		}
	}
	if lit < 20 {
		t.Fatalf("expected the ring's right ansa to be drawn, found %d ring dots", lit)
	}
}

// Shadows follow the sun: the globe darkens the rings straight behind it (away from the sun)
// but not the rings on the sunward side, and the rings' shadow falls on the globe just south
// of the equator, where it shows above the near rings.
func TestSaturnShadowsFollowTheSun(t *testing.T) {
	v := newSaturnView()
	sa, sm := v.sa/math.Hypot(v.sa, v.sm), v.sm/math.Hypot(v.sa, v.sm)
	if !v.inShadow(-sa*1.6, -sm*1.6) {
		t.Fatalf("the B ring straight behind the globe should be in its shadow")
	}
	if v.inShadow(sa*1.6, sm*1.6) || v.inShadow(-sm*1.6, sa*1.6) {
		t.Fatalf("rings off to the side of or towards the sun must be sunlit")
	}
	// March down the globe's central meridian: the B ring's shadow crosses the visible
	// southern hemisphere, in front of the near rings (so we can see it).
	shadow := 0
	for Y := -0.9; Y < 0.9; Y += 0.005 {
		z, pa, pm, pn, ok := v.globe(0.2, Y)
		if !ok || pn >= 0 {
			continue
		}
		tt := -pn / v.sn
		r := math.Hypot(pa+tt*v.sa, pm+tt*v.sm)
		rFront := math.Hypot(0.2, Y/v.sB) // the ring plane under this point of the screen
		inFront := ringAt(rFront).tau > 0 && Y*v.cB/v.sB > z
		if ringAt(r).tau > 1 && !inFront {
			shadow++
		}
	}
	if shadow == 0 {
		t.Fatalf("expected the B ring's shadow to show on the globe south of the equator")
	}
	// The ring profile has its famous gaps.
	for _, r := range []float64{1.99, 2.217} {
		if ringAt(r).bright > 0.15 {
			t.Fatalf("r=%.3f should be (nearly) empty: %+v", r, ringAt(r))
		}
	}
	if ringAt(1.8).bright <= ringAt(2.1).bright || ringAt(2.1).bright <= ringAt(1.4).bright {
		t.Fatalf("B ring should outshine the A ring, which outshines the C ring")
	}
}

// From orbit the sunlit Earth drowns out the stars: none over the day side, some over the
// night side, and never any in front of the planet.
func TestEarthStarsOnlyOverTheNightSide(t *testing.T) {
	an := spaceAnchor{cx: 290, cy: 110, r: 62, top: 40, bottom: 176, chatTop: 4, chatBottom: 176}
	stars := func(pos float64) (n int, c *dotCanvas, g earthGeom) {
		c = newDotCanvas(360, 176)
		drawEarthField(c, an, ambientState{pos: pos})
		g = earthFrame(c, an)
		for y := 0; y < c.h; y++ {
			for x := 0; x < c.w; x++ {
				if m := c.matAt(x, y); c.at(x, y) != inkNone && (m == matWarpFar || m == matWarpMid) {
					if float64(y) >= g.limbY(float64(x)) {
						t.Fatalf("pos %.0f: a star in front of the Earth at %d,%d", pos, x, y)
					}
					n++
				}
			}
		}
		return n, c, g
	}
	if n, _, _ := stars(210); n != 0 { // midday under the whole screen
		t.Fatalf("expected no stars over the day side, found %d", n)
	}
	if n, _, _ := stars(1500); n < 10 { // deep in the night
		t.Fatalf("expected stars over the night side, found %d", n)
	}
}

// Both tails point away from the sun all round the orbit: the ion tail almost straight out,
// the dust tail (which lags along the orbit) still on the far side of the nucleus.
func TestCometTailsPointAwayFromTheSun(t *testing.T) {
	an := spaceAnchor{cx: 470, cy: 170, r: 120, top: 50, bottom: 296, chatTop: 4, chatBottom: 296}
	for _, pos := range []float64{60, 150, 230, 252, 280, 330, 400, 500} {
		c := newDotCanvas(600, 300)
		st := ambientState{pos: pos}
		drawCometField(c, an, st)
		g := cometFrame(c, an)
		nx, ny, _ := g.at(cometPhase(st.pos, st.drift))
		ax, ay := nx-g.sx, (ny-g.sy)/cometSquash // anti-sunward, in the orbit plane
		an0 := math.Hypot(ax, ay)
		ax, ay = ax/an0, ay/an0
		check := func(name string, minCos float64, mats ...pixelMat) {
			sx, sy, n := 0.0, 0.0, 0
			for y := 0; y < c.h; y++ {
				for x := 0; x < c.w; x++ {
					if c.at(x, y) == inkNone {
						continue
					}
					for _, m := range mats {
						if c.matAt(x, y) == m {
							dx, dy := float64(x)-nx, (float64(y)-ny)/cometSquash
							if d := math.Hypot(dx, dy); d > 6 {
								sx, sy, n = sx+dx/d, sy+dy/d, n+1
							}
						}
					}
				}
			}
			if n < 15 {
				return // a faint tail far from the sun, or off screen
			}
			if cos := (sx*ax + sy*ay) / math.Hypot(sx, sy); cos < minCos {
				t.Fatalf("pos %.0f: %s tail points %.0f° off the anti-sun direction", pos, name, math.Acos(cos)*180/math.Pi)
			}
		}
		check("ion", 0.9, matCometIon)
		check("dust", 0.35, matCometDust, matCometDustFar)
	}
}

// The polar hexagon keeps its size however long the clock has run. (Its turning angle grows
// without bound; a modulo that assumed a small angle went negative after a few hours and
// spread a blocky blue-grey patch over the whole north of the planet.)
func TestSaturnHexagonSameSizeOnALongRunningClock(t *testing.T) {
	an := proseAnchor(230, 2, 54)
	pole := func(pos float64) int {
		c := newDotCanvas(460, 240)
		drawSaturnField(c, an, ambientState{pos: pos, drift: 30})
		n := 0
		for i := range c.ink {
			if c.ink[i] != inkNone && c.mat[i] == matSaturnPole {
				n++
			}
		}
		return n
	}
	fresh := pole(300)
	if fresh < 20 {
		t.Fatalf("expected a polar hexagon on a fresh clock, got %d dots", fresh)
	}
	for _, pos := range []float64{4e4, 3e5, 2e6} {
		if n := pole(pos); float64(n) > float64(fresh)*1.4 || float64(n) < float64(fresh)*0.6 {
			t.Fatalf("pos %.0f: the hexagon has %d dots, a fresh clock %d", pos, n, fresh)
		}
	}
}

// The comet's sun is alive: left alone (only the idle drift advancing) its rays, glow and
// spots change, and typing moves it on too; yet it never spreads beyond its small patch of
// sky, however long the clock has run.
func TestCometSunMovesAtRestAndStaysInItsPatch(t *testing.T) {
	an := spaceAnchor{cx: 470, cy: 170, r: 120, top: 50, bottom: 296, chatTop: 4, chatBottom: 296}
	sunDots := func(st ambientState) (*dotCanvas, cometGeom) {
		c := newDotCanvas(600, 300)
		drawCometField(c, an, st)
		g := cometFrame(c, an)
		if nx, ny, _ := g.at(cometPhase(st.pos, st.drift)); math.Hypot(nx-g.sx, ny-g.sy) < 80 {
			t.Fatalf("drift %.0f: the comet is too near the sun for this test", st.drift)
		}
		return c, g
	}
	near := func(g cometGeom, x, y int) bool {
		return math.Abs(float64(x)-g.sx) <= cometSunReach && math.Abs(float64(y)-g.sy) <= cometSunReach
	}
	for _, d := range []float64{0, 4, 30, 500, 2e6} {
		a, g := sunDots(ambientState{pos: 600, drift: d})
		b, _ := sunDots(ambientState{pos: 600, drift: d + 1.7}) // ~5 s of rest
		changed := 0                                            // terminal cells, as they will be seen
		for row := 0; row < a.h/4; row++ {
			for col := 0; col < a.w/2; col++ {
				if !near(g, col*2, row*4) {
					continue
				}
				ab, ai, am := a.cell(col, row)
				bb, bi, bm := b.cell(col, row)
				if ab != bb || ai != bi || am != bm {
					changed++
				}
			}
		}
		if changed < 4 {
			t.Fatalf("drift %.0f: only %d of the sun's cells changed after a few seconds at rest", d, changed)
		}
	}
	if cometSunClock(ambientState{pos: 10}) <= cometSunClock(ambientState{}) {
		t.Fatal("typing must move the sun's clock on")
	}

	sun := func(ts float64) (*dotCanvas, int) {
		c := newDotCanvas(80, 60)
		drawCometSun(c, 40, 30, ts)
		n := 0
		for y := 0; y < c.h; y++ {
			for x := 0; x < c.w; x++ {
				if c.at(x, y) == inkNone {
					continue
				}
				n++
				if dx, dy := math.Abs(float64(x)-40), math.Abs(float64(y)-30); dx > cometSunReach || dy > cometSunReach*0.8 {
					t.Fatalf("ts %.0f: a sun dot at %+.0f,%+.0f, beyond its reach", ts, dx, dy)
				}
			}
		}
		return c, n
	}
	_, fresh := sun(0)
	for _, ts := range []float64{3, 77, 219.5, 1234, 86400, 3e6, 1e9} {
		a, n := sun(ts)
		if n < fresh*2/3 || n > fresh*3/2 {
			t.Fatalf("ts %.0f: %d sun dots, a fresh sun has %d", ts, n, fresh)
		}
		if b, _ := sun(ts); a.asciiDots() != b.asciiDots() {
			t.Fatalf("ts %.0f: the same clock drew two different suns", ts)
		}
		if b, _ := sun(ts + 3); a.asciiDots() == b.asciiDots() {
			t.Fatalf("ts %.0f: a little typing left the sun unchanged", ts)
		}
	}
}
