package pixel

// The walk: c's curated loop through the Mandelbrot set, holding at each named Julia set and
// travelling between them along paths that stay inside the set (through the main cardioid,
// across bulb roots, along the real axis) except on the legs to and from the dendrite — c = i
// is the tip of a filament, reachable only from outside — which cross the set's complement
// (about a tenth of the loop) and show K_c shattering into dust and closing up again.
//
// Everything here is a pure, FMA-safe function of the loop's time.

// juStop is a named Julia set the walk holds at.
type juStop struct {
	name, short string
	cx, cy      float64
}

// The named sets (see the facts at the top of bio_julia.go).
const (
	juCauliflower = iota
	juSiegel
	juSanMarco
	juBasilica
	juAirplane
	juRabbit
	juDendrite
)

// juGold is the golden mean's fractional part, (√5 − 1)/2: the Siegel disk's rotation number.
const juGold = 0.6180339887498949

var juStops = [...]juStop{
	juCauliflower: {"cauliflower", "cauliflower", 0.25, 0},
	juSiegel:      {"siegel disk", "siegel disk", 0, 0}, // set in init: the cardioid at juGold
	juSanMarco:    {"san marco", "san marco", -0.75, 0},
	juBasilica:    {"basilica", "basilica", -1, 0},
	juAirplane:    {"airplane", "airplane", -1.7548776662466927, 0},
	juRabbit:      {"douady rabbit", "rabbit", -0.12256116687665361, 0.74486176661974424},
	juDendrite:    {"dendrite", "dendrite", 0, 1},
}

func init() {
	juStops[juSiegel].cx, juStops[juSiegel].cy = juCardioid(1, juGold)
}

// juCardioid is the main cardioid's point at internal radius r and angle θ (turns): the c
// whose fixed point has multiplier μ = r·e^{2πiθ}, c = μ/2 − μ²/4.
func juCardioid(r, th float64) (float64, float64) {
	s, co := mbSinCos(float64(mbTwoPi * th))
	mx, my := float64(r*co), float64(r*s)
	m2x := float64(mx*mx) - float64(my*my)
	m2y := float64(2 * float64(mx*my))
	return float64(mx*0.5) - float64(m2x*0.25), float64(my*0.5) - float64(m2y*0.25)
}

// juDisc2 is the period-2 disc's point at internal radius ρ and angle φ: c = −1 + (ρ/4)e^{2πiφ}
// (the 2-cycle's multiplier is ρe^{2πiφ}).
func juDisc2(rho, phi float64) (float64, float64) {
	s, co := mbSinCos(float64(mbTwoPi * phi))
	return -1 + float64(float64(rho*0.25)*co), float64(float64(rho*0.25) * s)
}

// juRoot13 is the root of the period-3 (rabbit) bulb: the cardioid at θ = 1/3.
var juRoot13x, juRoot13y = juCardioid(1, 1.0/3)

// juBulge is 1 − a·sin(πv): a radius dipping into a component and back out to its edge.
func juBulge(a, v float64) float64 {
	s, _ := mbSinCos(float64(v * 3.141592653589793))
	return 1 - float64(a*s)
}

func juLerp(a, b, t float64) float64 { return a + float64((b-a)*t) }

// juItem is a stretch of the loop: a hold at a stop, or a leg (v runs 0 → 1, eased).
type juItem struct {
	w    float64 // share of the loop (relative)
	stop int     // the stop held at, or (for a leg) the stop it heads for
	leg  func(v float64) (float64, float64)
}

func (it *juItem) hold() bool { return it.leg == nil }

// juLoop is the walk, in order. Holds weigh 1; each leg weighs what keeps K_c changing at
// about the same pace everywhere (measured: the share of dots that change from one idle
// tick to the next), so legs where K_c changes fast — through the period-doubling cascade,
// round the period-2 disc, across the dust — are walked more slowly.
var juLoop = []juItem{
	{w: 1, stop: juCauliflower},
	// Round the lower half of the cardioid, dipping inside, out to its edge at the golden angle.
	{w: 1.3, stop: juSiegel, leg: func(v float64) (float64, float64) {
		return juCardioid(juBulge(0.15, v), juLerp(1, juGold, v))
	}},
	{w: 1, stop: juSiegel},
	{w: 1, stop: juSanMarco, leg: func(v float64) (float64, float64) {
		return juCardioid(juBulge(0.1, v), juLerp(juGold, 0.5, v))
	}},
	{w: 1, stop: juSanMarco},
	// Across the root into the period-2 disc, to its centre.
	{w: 0.6, stop: juBasilica, leg: func(v float64) (float64, float64) {
		return juLerp(-0.75, -1, v), 0
	}},
	{w: 1, stop: juBasilica},
	// Down the real axis: the period-doubling cascade, the chaotic stretch past Feigenbaum's
	// point, into the period-3 window.
	{w: 1.5, stop: juAirplane, leg: func(v float64) (float64, float64) {
		return juLerp(-1, juStops[juAirplane].cx, v), 0
	}},
	{w: 1, stop: juAirplane},
	// Back up the axis to the period-4 root, round the top of the period-2 disc, through its
	// root into the cardioid, round to the 1/3 root and into the rabbit's bulb.
	{w: 3.6, stop: juRabbit, leg: juAirplaneToRabbit},
	{w: 1, stop: juRabbit},
	// Out of the bulb across the set's complement to the dendrite's tip (c = i)…
	{w: 1.5, stop: juDendrite, leg: func(v float64) (float64, float64) {
		r := &juStops[juRabbit]
		return juLerp(r.cx, 0, v), juLerp(r.cy, 1, v)
	}},
	{w: 1, stop: juDendrite},
	// …and back in, through the period-4 bulb and round the cardioid to its cusp.
	{w: 2.6, stop: juCauliflower, leg: juDendriteToCusp},
}

// juBulb4 is the centre of the period-4 bulb at the cardioid's 1/4 root (0 → c → … → 0 after
// four steps; Newton's method), and juRoot14 that root.
const juBulb4x, juBulb4y = 0.2822713907669139, 0.5300606175785253

var juRoot14x, juRoot14y = juCardioid(1, 0.25)

// juDendriteToCusp is the leg home: from c = i across the complement into the period-4 bulb
// (a four-eared rabbit), out through its root and round the cardioid's upper half to the cusp.
// It slows right down as it crosses into the bulb — where the dust closes up into K_c (the
// parabolic implosion), and K_c changes fastest — and pauses at the bulb's centre.
func juDendriteToCusp(v float64) (float64, float64) {
	const a, b = 0.6, 0.68
	switch {
	case v < a:
		w := 1 - v/a
		w = 1 - float64(w*w)
		return juLerp(0, juBulb4x, w), juLerp(1, juBulb4y, w)
	case v < b:
		w := (v - a) / (b - a)
		w = float64(w * w)
		return juLerp(juBulb4x, juRoot14x, w), juLerp(juBulb4y, juRoot14y, w)
	}
	w := (v - b) / (1 - b)
	return juCardioid(juBulge(0.12, w), juLerp(0.25, 0, w))
}

// juAirplaneToRabbit is the long leg from the airplane to the rabbit: four pieces, each given
// a share of v roughly in proportion to how fast K_c changes along it, so the pace stays even.
func juAirplaneToRabbit(v float64) (float64, float64) {
	const a, b, c = 0.2, 0.6, 0.92
	switch {
	case v < a: // the real axis, out of the window and back up to the period-4 root
		return juLerp(juStops[juAirplane].cx, -1.25, v/a), 0
	case v < b: // the top of the period-2 disc, φ ½ → 0
		w := (v - a) / (b - a)
		return juDisc2(juBulge(0.25, w), juLerp(0.5, 0, w))
	case v < c: // the cardioid's upper half, θ ½ → ⅓
		w := (v - b) / (c - b)
		return juCardioid(juBulge(0.12, w), juLerp(0.5, 1.0/3, w))
	}
	w := (v - c) / (1 - c) // root → the rabbit's centre
	r := &juStops[juRabbit]
	return juLerp(juRoot13x, r.cx, w), juLerp(juRoot13y, r.cy, w)
}

var juLoopW = func() float64 {
	s := 0.0
	for _, it := range juLoop {
		s += it.w
	}
	return s
}()

// juAt is where the walk is at loop time q (0 … 1): the item, how far through it (0 … 1,
// linear), and c.
type juAt struct {
	item   int
	u      float64 // linear progress through the item
	cx, cy float64
}

func juWalk(q float64) juAt {
	t := float64(wrapModF(q, 1) * juLoopW)
	for i := range juLoop {
		it := &juLoop[i]
		if t < it.w || i == len(juLoop)-1 {
			u := clampF(t/it.w, 0, 1)
			at := juAt{item: i, u: u}
			if it.hold() {
				at.cx, at.cy = juStops[it.stop].cx, juStops[it.stop].cy
			} else {
				at.cx, at.cy = it.leg(mbSmooth(0, 1, u))
			}
			return at
		}
		t -= it.w
	}
	return juAt{}
}

// juQ is the loop time a hold's middle (or a given point u through item i) falls at.
func juQ(i int, u float64) float64 {
	t := 0.0
	for k := 0; k < i; k++ {
		t += juLoop[k].w
	}
	return float64(t+float64(u*juLoop[i].w)) / juLoopW
}

// juHoldQ is the loop time u of the way through the hold at stop k.
func juHoldQ(k int, u float64) float64 {
	for i := range juLoop {
		if juLoop[i].hold() && juLoop[i].stop == k {
			return juQ(i, u)
		}
	}
	return 0
}
