package pixel

import (
	"math"
	"sort"
)

// The matching curves, for Enter. Every half-tile carries two arcs, gold and teal, and each
// arc ends at golden-ratio points of the tile's edge and axis: points of Z[ω], so an arc
// meets the next one along exactly, vertex for vertex. Linking arcs that share an end
// strings them into the curves they make — closed rings (round the sun, concentric circles)
// and long "worms". Enter sends a light out from the centre that runs along the curves
// faster than it spreads across the plane: a ring round the centre lights all at once as
// the light reaches it, and a curve leading outwards carries it ahead, a bright head
// trailing a glow, so the curves are drawn out one by one; then it fades.

// penCurves is the curve structure of one generation's arcs (arc 2i is half i's gold arc,
// 2i+1 its teal one; end 0 of an arc is its end on the edge, end 1 its end on the axis).
type penCurves struct {
	ends   []penEnd
	link   [][2]int32   // per arc and end: the arc·2+end it joins (−1: none in view)
	length []float64    // per arc: its length (dots)
	when   [][2]float64 // per arc and end: when the light gets there (ticks after Enter)
}

type penEnd struct {
	p   pz
	key int32 // arc·2 + end (so key/2 % 2 is 1 for a teal arc)
}

// build links the arcs of hs, whose short edges are unit dots long on v's canvas, into
// curves and times the light along them.
func (cv *penCurves) build(v *penView, hs []penHalf, unit float64) {
	n := 2 * len(hs)
	cv.ends = cv.ends[:0]
	cv.link = penGrow(cv.link, n)
	cv.length = penGrow(cv.length, n)
	cv.when = penGrow(cv.when, n)
	for i := range hs {
		gold, teal := penArcs(&hs[i])
		for k, a := range [2][3]pz{gold, teal} {
			arc := 2*i + k
			cv.ends = append(cv.ends, penEnd{a[1], int32(arc * 2)}, penEnd{a[2], int32(arc*2 + 1)})
			for e := 0; e < 2; e++ {
				x, y := v.at(a[1+e])
				dx, dy := x-v.cx, y-v.cy
				cv.when[arc][e] = math.Sqrt(float64(dx*dx)+float64(dy*dy)) / v.traceV
			}
			cv.length[arc] = float64(unit * penArcLen(hs[i].dart, k == 1))
			cv.link[arc] = [2]int32{-1, -1}
		}
	}
	sort.Slice(cv.ends, func(i, j int) bool {
		a, b := &cv.ends[i], &cv.ends[j]
		if a.p != b.p {
			return a.p.less(b.p)
		}
		// A kite's (or a dart's) gold and teal arcs touch on its axis: four arc ends meet
		// there, and gold runs on into gold, teal into teal.
		if ta, tb := a.key/2%2, b.key/2%2; ta != tb {
			return ta < tb
		}
		return a.key < b.key
	})
	for i := 0; i+1 < len(cv.ends); i++ {
		a, b := cv.ends[i], cv.ends[i+1]
		if a.p != b.p || a.key/2%2 != b.key/2%2 || cv.link[a.key/2][a.key%2] >= 0 || cv.link[b.key/2][b.key%2] >= 0 {
			continue
		}
		cv.link[a.key/2][a.key%2] = b.key
		cv.link[b.key/2][b.key%2] = a.key
	}

	// The light reaches each point when it has spread there across the plane, or sooner if
	// it got there along a curve: relax along the arcs until nothing changes.
	for changed, sweeps := true, 0; changed && sweeps < n+2; sweeps++ {
		changed = false
		for a := 0; a < n; a++ {
			dt := cv.length[a] / v.traceC
			w := &cv.when[a]
			for e := 0; e < 2; e++ {
				if t := w[e] + dt; t < w[1-e] {
					w[1-e], changed = t, true
				}
				if l := cv.link[a][e]; l >= 0 {
					o := &cv.when[l/2][l%2]
					if *o < w[e] {
						w[e], changed = *o, true
					} else if w[e] < *o {
						*o, changed = w[e], true
					}
				}
			}
		}
	}
}

// penTrace is Enter's light on one arc.
type penTrace struct {
	on    bool
	when  [2]float64 // when the light reaches the arc's ends (ticks after Enter)
	dt    float64    // and the time it takes to run along it
	now   float64    // the light's age (ticks)
	trail float64    // how long its glow lasts on a point (ticks)
	speed float64    // how fast it spreads across the plane (dots a tick)
	fade  float64    // 1 while it runs, falling to 0 as it fades
}

// trace is Enter's light on arc (at v's moment).
func (cv *penCurves) trace(v *penView, arc int) penTrace {
	if v.age < 0 || arc >= len(cv.when) {
		return penTrace{}
	}
	return penTrace{
		on: true, when: cv.when[arc], dt: cv.length[arc] / v.traceC, now: v.age + 1,
		trail: float64(penTraceTail*v.e0) / v.traceC, speed: v.traceV,
		fade: 1 - mbSmooth(10, float64(pixelEventTicks)-0.5, v.age),
	}
}

// level is the light at point t of the arc, r dots from the centre: 0 none, 1 the glow it
// trails, 2 its bright head.
func (tr penTrace) level(t, r float64) int {
	if !tr.on || tr.fade <= 0 {
		return 0
	}
	at := math.Min(tr.when[0]+float64(t*tr.dt), tr.when[1]+float64((1-t)*tr.dt))
	at = math.Min(at, r/tr.speed)
	switch e := tr.now - at; {
	case e < 0 || e > tr.trail:
		return 0
	case e < penTraceHead && tr.fade > 0.6:
		return 2
	}
	return 1
}

func penGrow[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}
