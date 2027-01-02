package pixel

import (
	"math"
	"strconv"
)

// /pixel ducks: two drakes, a duck, and another with her ducklings in a line behind her, on dark
// water at night. They paddle about, tip up to feed and drift. Typing drops them the odd oat;
// Enter throws a handful, and they all race for it, trailing wakes.
//
// It's a small simulation, in the pixels of the mixed drawing (flat_ducks.go): x from the pool's
// middle, y down from its far edge. The dots version (below) shows the same one.

const (
	pondHalf  = 100.0
	pondFar   = 11.0 // the ducks keep this far from the far edge
	pondNear  = 40.0
	pondStep  = .06 // the simulation's longest step, in seconds
	pondOats  = 20
	pondMost  = 60  // oats about at once
	wakeLasts = 1.5 // seconds
	ringLasts = 1.5
	duckReach = 8.0 // from a duck's middle to its bill, when it dabs
	babyReach = 4.0
)

const (
	duckDrake = iota
	duckMother
	duckHen
	duckBaby
)

// What a duck is up to.
const (
	duckFloats = iota
	duckSwims
	duckTips
	duckDabs
)

type duck struct {
	kind         int
	x, y, vx, vy float64
	px, py       float64 // where it's drawn: a duck goes a whole terminal cell at a time
	tx, ty       float64 // where it's going
	face, turned float64 // +1 to the right, and seconds since it last turned round
	doing        int
	left, age    float64 // seconds of that to go, and gone
	oat          int     // the one it's after (its number, +1)
	side         float64 // which way it will be facing when it gets there
	since        float64 // how far it has swum since it last left a ripple
	row          int     // a duckling's place in the line
	wary         float64 // it hasn't noticed the oats yet
}

// wakeDot is one of the ripples a duck leaves, running out to one side of its track.
type wakeDot struct {
	x, y, vx, vy, age, big float64
	of                     int // whose, and which side
}

type waterRing struct{ x, y, age, big float64 }

type duckPond struct {
	on         bool
	half, near float64
	ducks      []duck
	oats       []corn
	wake       []wakeDot
	rings      []waterRing
	trail      [][2]float64 // where the mother has been, the latest last
	n, ids     int
	salt       uint32
	feed, t    float64
	fed        float64 // seconds since Enter's handful, 0 if none
}

func (q *duckPond) rnd() float64 { q.n++; return hash01(q.n, q.salt) }

// begin puts the ducks on the water and lets them settle, so it opens on them already about.
func (q *duckPond) begin(seed uint32) {
	if !q.on {
		q.settle(pondHalf, pondNear, varyMix(seed, 9700))
	}
}

// ducksFor is who there's room for, the mother second, and how many ducklings she has.
func ducksFor(half float64) (kinds []int, ducklings int) {
	if half < 75 {
		return []int{duckDrake, duckMother}, 3
	}
	return []int{duckDrake, duckMother, duckHen, duckDrake}, 5
}

func (q *duckPond) settle(half, near float64, salt uint32) {
	*q = duckPond{on: true, half: half, near: near, salt: salt}
	kinds, ducklings := ducksFor(half)
	for i, k := range kinds {
		d := duck{kind: k, face: 1, left: float64(2 * q.rnd())}
		d.x = float64(half * .78 * (2*float64(i)/float64(len(kinds)-1) - 1))
		if len(kinds) == 2 {
			d.x *= .6 // (her ducklings come behind her, in the middle)
		}
		d.y = pondFar + float64((near-pondFar)*math.Mod(.25+float64(.62*float64(i)), 1))
		d.tx, d.ty = d.x, d.y
		q.ducks = append(q.ducks, d)
	}
	m := q.ducks[1]
	for i := range 90 {
		q.trail = append(q.trail, [2]float64{m.x - 90 + float64(i), m.y - 3 + float64(i)/30})
	}
	for i := range ducklings {
		q.ducks = append(q.ducks, duck{kind: duckBaby, row: i, face: 1, x: m.x - 18 - float64(11*float64(i)), y: m.y})
	}
	for range 260 {
		q.step(pondStep, 0)
	}
}

// fit makes the pool as big as there's room for (half either way, and room to its right), everything
// on it moving over in proportion, or puts more or fewer ducks on it.
func (q *duckPond) fit(half, room, near float64) {
	half, near = max(20, min(pondHalf, half*1.04, room-12)), clampF(near, pondFar+10, pondNear)
	if half == q.half && near == q.near {
		return
	}
	if kinds, ducklings := ducksFor(half); len(kinds)+ducklings != len(q.ducks) {
		q.settle(half, near, q.salt)
		return
	}
	kx, ky := half/q.half, (near-pondFar)/(q.near-pondFar)
	fy := func(y float64) float64 { return pondFar + float64((y-pondFar)*ky) }
	for i := range q.ducks {
		d := &q.ducks[i]
		d.x, d.tx, d.y, d.ty = float64(d.x*kx), float64(d.tx*kx), fy(d.y), fy(d.ty)
	}
	for i := range q.oats {
		q.oats[i].x, q.oats[i].y = float64(q.oats[i].x*kx), fy(q.oats[i].y)
	}
	for i := range q.trail {
		q.trail[i] = [2]float64{float64(q.trail[i][0] * kx), fy(q.trail[i][1])}
	}
	q.wake, q.rings = q.wake[:0], q.rings[:0]
	q.half, q.near = half, near
	q.snap()
}

// snap moves where they're drawn by whole cells, and only once they've gone most of one.
func (q *duckPond) snap() {
	for i := range q.ducks {
		d := &q.ducks[i]
		if math.Abs(d.x-d.px) > 1.5 {
			d.px = float64(2 * math.Round(d.x/2))
		}
		if math.Abs(d.y-d.py) > 2.3 {
			d.py = float64(3 * math.Round(d.y/3))
		}
	}
}

// pondPlace is where the pool goes in the open space (lo..hi) and the chat's rows (top..bot, down to a
// terminal row): its middle, its far edge, and how far it may go either way and towards us, in pixels
// of the mixed drawing. It keeps above the small notes in the corner if there's the height.
func pondPlace(lo, hi, top, bot, down float64) (cx, foot, half, near float64) {
	cx, foot, half = yardPlace(lo, hi, top, bot, down)
	above := math.Max(bot-float64(17*down), top+float64(down*math.Round((bot-top)*.5/down)))
	foot = math.Min(foot-float64(2*down), top+float64(down*math.Floor((above-top)/down)))
	return cx, foot, half, float64((bot-foot)*fineH/down) - 15
}

// advance moves the pool on by secs, oats falling as fast as you type (typing: 0..1).
func (q *duckPond) advance(secs, typing float64, seed uint32) {
	q.begin(seed)
	n := max(1, int(math.Ceil(secs/pondStep-1e-9)))
	for range n {
		q.step(secs/float64(n), typing)
	}
	if q.fed > 0 {
		q.fed += secs
	}
}

// send is the handful of oats.
func (q *duckPond) send(seed uint32) {
	q.begin(seed)
	q.fed = 1e-3
	q.toss(pondOats, 8, (pondFar+q.near)/2, q.half*.66, 14)
	for i := range q.ducks {
		q.ducks[i].wary = .2 + float64(.5*q.rnd())
	}
}

// toss throws n oats from beside the text, to land in the ellipse of w by h round (x, y).
func (q *duckPond) toss(n int, x, y, w, h float64) {
	for range min(n, pondMost-len(q.oats)) {
		sn, cs := math.Sincos(q.rnd() * 2 * math.Pi)
		r := math.Sqrt(q.rnd())
		g := corn{x0: -q.half - 40 - float64(8*q.rnd()), y0: q.near - 22 - float64(6*q.rnd()), fly: .75 + float64(.4*q.rnd()), high: 30 + float64(16*q.rnd()), id: q.ids}
		g.x = clampF(x+float64(w*r*cs), -q.half, q.half)
		g.y = clampF(y+float64(h*r*sn), pondFar-2, q.near)
		q.ids++
		q.oats = append(q.oats, g)
	}
}

func (d *duck) do(what int, secs float64) { d.doing, d.left, d.age = what, secs, 0 }

func (d *duck) reach() float64 {
	if d.kind == duckBaby {
		return babyReach
	}
	return duckReach
}

// spot is somewhere for duck i to go: the roomiest of a few places.
func (q *duckPond) spot(i int) (x, y float64) {
	best := math.Inf(-1)
	for range 7 {
		a, b := float64(q.half*(float64(2*q.rnd())-1)*(.6+float64(.4*q.rnd()))), pondFar+float64((q.near-pondFar)*q.rnd())
		room := 60.0
		for j := range q.ducks {
			if o := &q.ducks[j]; j != i && o.kind != duckBaby {
				room = min(room, apart(a-o.tx, b-o.ty), apart(a-o.x, b-o.y))
			}
		}
		if far := math.Hypot(a-q.ducks[i].x, b-q.ducks[i].y); far < 25 {
			room -= 20
		} else {
			room -= float64(.15 * far)
		}
		if d := &q.ducks[i]; d.kind == duckMother && (a-d.x)*d.face < 0 {
			room -= float64(30 * clampF((float64(q.half*.75)-math.Abs(d.x))/30, 0, 1)) // she'd double back on her ducklings
		}
		if room > best {
			best, x, y = room, a, b
		}
	}
	return x, y
}

// want is the oat duck i would go for: a near one, that nobody else is by or after.
func (q *duckPond) want(i int, taken map[int]bool) int {
	d := &q.ducks[i]
	best, to := math.Inf(1), -1
	for k := range q.oats {
		g := &q.oats[k]
		if g.age < g.fly || taken[g.id] {
			continue
		}
		far := math.Hypot(g.x-d.x, 1.6*(g.y-d.y))
		if d.oat == g.id+1 {
			far -= 12
		}
		for j := range q.ducks {
			if o := &q.ducks[j]; j != i {
				room, by := 38.0, 70.0
				if d.kind == duckBaby || o.kind == duckBaby {
					room, by = 20, 40
				}
				far += float64(by * math.Max(0, 1-apart(g.x-o.x, g.y-o.y)/room))
				if o.oat > 0 {
					far += float64(.7 * by * math.Max(0, 1-apart(g.x-o.tx, g.y-o.ty)/room))
				}
			}
		}
		if far < best {
			best, to = far, k
		}
	}
	return to
}

// behind is the place on the mother's track that's back along it.
func (q *duckPond) behind(back float64) (x, y float64) {
	for i := len(q.trail) - 1; i > 0; i-- {
		a, b := q.trail[i], q.trail[i-1]
		if back -= math.Hypot(a[0]-b[0], a[1]-b[1]); back <= 0 {
			return b[0], b[1]
		}
	}
	return q.trail[0][0], q.trail[0][1]
}

func (q *duckPond) step(dt, typing float64) {
	q.t += dt
	for q.feed += float64(dt * 1.2 * typing); q.feed >= 1; q.feed-- {
		if len(q.oats) < 8 {
			q.toss(1, 0, (pondFar+q.near)/2, q.half*.6, 13)
		}
	}
	afloat := false
	for k := range q.oats {
		g := &q.oats[k]
		was := g.age
		if g.age += dt; g.age >= g.fly {
			if was < g.fly {
				q.rings = append(q.rings, waterRing{x: g.x, y: g.y, big: .4})
			}
			afloat = true
		}
	}
	taken := map[int]bool{}
	for i := range q.ducks {
		q.move(i, dt, afloat, taken)
	}
	keep := q.wake[:0]
	for _, w := range q.wake {
		w.age += dt
		w.x, w.y = w.x+float64(w.vx*dt), w.y+float64(w.vy*dt)
		if w.age < wakeLasts {
			keep = append(keep, w)
		}
	}
	q.wake = keep
	rings := q.rings[:0]
	for _, r := range q.rings {
		if r.age += dt; r.age < ringLasts {
			rings = append(rings, r)
		}
	}
	q.rings = rings
	q.snap()
}

// move is a step of duck i's. The oats taken are other ducks'.
func (q *duckPond) move(i int, dt float64, afloat bool, taken map[int]bool) {
	d := &q.ducks[i]
	d.age += dt
	d.turned += dt
	d.wary -= dt
	top := 10.0
	if d.kind == duckBaby {
		top = 13
	}
	busy := d.doing == duckTips || d.doing == duckDabs
	if busy {
		if d.left -= dt; d.left > 0 && !(d.doing == duckTips && afloat && d.wary <= 0 && d.age > .8) {
			d.vx, d.vy = float64(d.vx*(1-float64(3*dt))), float64(d.vy*(1-float64(3*dt)))
			d.x, d.y = d.x+float64(d.vx*dt), d.y+float64(d.vy*dt)
			if d.doing == duckTips && math.Mod(d.age, .9) < dt {
				q.rings = append(q.rings, waterRing{x: d.x, y: d.y - 1, big: 1})
			}
			return
		}
		if d.doing == duckDabs && d.oat > 0 {
			for k := range q.oats {
				if q.oats[k].id == d.oat-1 {
					q.oats = append(q.oats[:k], q.oats[k+1:]...)
					break
				}
			}
			d.oat = 0
		}
		d.do(duckFloats, .2)
	}
	to := -1
	if afloat && d.wary <= 0 {
		to = q.want(i, taken)
	}
	switch {
	case to >= 0:
		g := &q.oats[to]
		taken[g.id] = true
		if d.oat != g.id+1 { // it picks a side to come at it from, once: turning, it would pick again
			d.oat, d.side = g.id+1, math.Copysign(1, g.x-d.x)
			if math.Abs(g.x-d.x) < d.reach()+2 {
				d.side = d.face
			}
			if math.Abs(g.x-float64(d.side*d.reach())) > q.half {
				d.side = -d.side
			}
		}
		d.tx, d.ty = g.x-float64(d.side*d.reach()), clampF(g.y+1, pondFar, q.near)
		d.doing = duckSwims
		top = 44
		if d.kind == duckBaby {
			top = 38
		}
	case d.kind == duckBaby:
		d.oat = 0
		d.tx, d.ty = q.behind(19 + float64(11*float64(d.row)))
		far := math.Hypot(d.tx-d.x, d.ty-d.y)
		top = clampF(far*2.2, 0, 34)
		d.doing = duckSwims
		if far < 2.5 {
			d.doing = duckFloats
			top = 0
		}
	default:
		d.oat = 0
		if d.doing == duckFloats {
			if d.left -= dt; d.left <= 0 {
				switch r := q.rnd(); {
				case r < .26:
					d.do(duckTips, 2.4+float64(1.8*q.rnd()))
					d.vx, d.vy = float64(d.vx*.3), float64(d.vy*.3)
					q.rings = append(q.rings, waterRing{x: d.x, y: d.y - 1, big: 1.3})
					return
				case r < .38:
					d.do(duckDabs, .5+float64(.6*q.rnd()))
					return
				case r < .5:
					d.left = 1 + float64(2*q.rnd())
				default:
					d.tx, d.ty = q.spot(i)
					d.do(duckSwims, 0)
				}
			}
			top = 0
		}
	}
	dx, dy := d.tx-d.x, d.ty-d.y
	r := math.Hypot(dx, 1.6*dy) + 1e-6
	if d.doing == duckSwims && r < 2.2 && d.kind != duckBaby || to >= 0 && r < 2.2 {
		if to >= 0 {
			d.do(duckDabs, .32+float64(.16*q.rnd()))
			if (q.oats[to].x-d.x)*d.face < 0 {
				d.face, d.turned = -d.face, 0
			}
			q.rings = append(q.rings, waterRing{x: d.x + float64(d.face*d.reach()), y: d.y, big: .7})
			d.vx, d.vy = float64(d.vx*.3), float64(d.vy*.3)
			return
		}
		d.do(duckFloats, 1+float64(2.5*q.rnd()))
		top = 0
	}
	vx, vy := float64(dx/r*top), float64(dy/r*top)
	if r < 9 && top > 8 {
		vx, vy = float64(vx*max(.3, r/9)), float64(vy*max(.3, r/9))
	}
	for j := range q.ducks { // round anyone in the way
		o := &q.ducks[j]
		room, push := 27.0, 38.0
		switch {
		case d.kind == duckBaby && o.kind == duckBaby:
			room = 14.5
		case d.kind == duckBaby:
			room = 22
		case o.kind == duckBaby:
			if room = 20; d.kind == duckMother { // (they're the ones to keep out of her way)
				room = 0
			}
		}
		ex, ey := d.x-o.x, float64(2.4*(d.y-o.y))
		if h := math.Hypot(ex, ey) + .1; j != i && h < room && (to < 0 || r > 7) {
			k := push * (1 - h/room) / h
			vx, vy = vx+float64(ex*k), vy+(ey+.3)*k/2.4
		}
	}
	k := min(1, 2.6*dt)
	if to >= 0 {
		k = min(1, 5*dt)
	}
	d.vx, d.vy = d.vx+float64((vx-d.vx)*k), d.vy+float64((vy-d.vy)*k)
	d.x, d.y = clampF(d.x+float64(d.vx*dt), -q.half, q.half), clampF(d.y+float64(d.vy*dt), pondFar, q.near)
	v := math.Hypot(d.vx, d.vy)
	if math.Abs(d.vx) > 3 && d.vx*d.face < 0 && d.turned > .5 {
		d.face, d.turned = -d.face, 0
	}
	if d.kind == duckMother {
		if e := q.trail[len(q.trail)-1]; math.Hypot(e[0]-d.x, e[1]-d.y) > 1 {
			q.trail = append(q.trail, [2]float64{d.x, d.y})
			if len(q.trail) > 160 {
				q.trail = append(q.trail[:0], q.trail[40:]...)
			}
		}
	}
	// The wake: two lines of ripples running out to either side of its track.
	if d.since += float64(v * dt); d.since > 2.5 && v > 5 {
		d.since = 0
		ux, uy := d.vx/v, d.vy/v
		stern, big := 7.0, 1.0
		if d.kind == duckBaby {
			stern, big = 3, .5
		}
		for _, s := range [...]float64{-1, 1} {
			q.wake = append(q.wake, wakeDot{x: d.x - float64(ux*stern) - float64(uy*s*2), y: d.y - 1 - float64(uy*stern) + float64(ux*s*1.2), vx: float64(-uy * s * (2 + float64(v*.22))), vy: ux * s * (2 + float64(v*.22)) / 2.2, big: float64(big * clampF(v/26, .25, 1)), of: i*2 + int(s+1)/2})
		}
	}
}

func (d *duck) pose() (s *flatSprite, h *hide) {
	switch d.kind {
	case duckBaby:
		if d.doing == duckDabs {
			return &ducklingDab, &ducklingHide
		}
		return &duckling, &ducklingHide
	case duckDrake:
		s, h = &drakeSwim, &drakeHide
		if d.doing == duckDabs {
			s = &drakeDab
		}
	default:
		s, h = &hennSwim, &duckHide
		if d.doing == duckDabs {
			s = &hennDab
		}
	}
	if d.doing == duckTips {
		s = &duckTip
		if math.Mod(d.age, .7) < .3 {
			s = &duckTipKick
		}
	}
	return s, h
}

// light is how light it is at (x, y) on the water.
func (q *duckPond) light(x, y float64) float64 {
	dx, dy := x/(q.half*1.12), (y-float64(.525*q.near))/(.575*q.near)
	return math.Exp(-1.35 * (float64(dx*dx) + float64(dy*dy)))
}

// order is the ducks from the far side of the pool to the near.
func (q *duckPond) order() []int {
	at := make([]int, len(q.ducks))
	for i := range at {
		at[i] = i
		for j := i; j > 0 && q.ducks[at[j]].py < q.ducks[at[j-1]].py; j-- {
			at[j], at[j-1] = at[j-1], at[j]
		}
	}
	return at
}

// ripples calls line along every wake and round every ring, with how strong it is (0..1).
func (q *duckPond) ripples(line func(x0, y0, x1, y1, by float64)) {
	var last [32]*wakeDot
	for i := range q.wake {
		a := &q.wake[i]
		if b := last[a.of]; b != nil && math.Hypot(a.x-b.x, a.y-b.y) < 9 {
			line(b.x, b.y, a.x, a.y, a.big*(1-a.age/wakeLasts))
		}
		last[a.of] = a
	}
	for _, a := range q.rings {
		r := float64((2.5 + float64(8*a.age)) * a.big)
		m := 8 + int(r*5)
		for k := range m {
			sn, cs := math.Sincos(2 * math.Pi * float64(k) / float64(m))
			x, y := a.x+float64(r*cs), a.y+r*sn/2.4
			line(x, y, x, y, .5*(1-a.age/ringLasts))
		}
	}
}

func (q *duckPond) floating() (lying, flying int) {
	for i := range q.oats {
		if g := &q.oats[i]; g.age >= g.fly {
			lying++
		} else {
			flying++
		}
	}
	return lying, flying
}

func (q *duckPond) readout(st ambientState) string {
	lying, flying := q.floating()
	switch {
	case q.fed > 0 && flying > 1:
		return "oats!"
	case q.fed > 0 && lying > 1:
		return strconv.Itoa(lying) + " oats left"
	case st.sends == 1:
		return "fed once"
	case st.sends > 1:
		return "fed " + strconv.Itoa(st.sends) + " times"
	}
	return "paddling about"
}

// --- the dots version -------------------------------------------------------------------

var (
	tonePool = shades(4, 0x21323D, 0x7DA2B0)
	toneReed = shades(3, 0x2F3A31, 0x566948)
	toneBill = shades(2, 0xA58A33, 0xE8CC65)

	drakeDots    = dotHide{}.with("g", 0, shades(3, 0x2A6B53, 0x62B388)).with("wtsS", 0, shades(3, 0x7A7472, 0xDBD7CC)).with("r", 0, shades(2, 0x6D4133, 0xA66C4D)).with("k", -.3, toneWire).with("yo", .2, toneBill)
	duckDots     = dotHide{}.with("mMckSs", 0, shades(3, 0x5A4334, 0xB48D68)).with("rht", 0, shades(2, 0x937556, 0xD3B48C)).with("yo", 0, toneBill)
	ducklingDots = dotHide{}.with("y", 0, shades(3, 0x9B7A30, 0xF7DD82)).with("c", 0, shades(2, 0x5A4428, 0x947241)).with("o", 0, toneBill)
)

// draw is the pool in dots, for the web gallery and for terminals without the finer blocks.
func (q *duckPond) draw(c *dotCanvas, an spaceAnchor, st ambientState) {
	drawBackdropStars(c, st.mix(1601), .0008)
	q.begin(st.seed)
	d := newDotField(c, an)
	cx, foot, half, near := pondPlace(float64(d.lo), float64(d.hi), float64(d.top), float64(d.bot), 4)
	q.fit(half, float64(d.hi)-cx, near)
	down := func(y float64) int { return int(foot + math.Floor(y*4/3)) }
	T := math.Floor(q.t*2) / 2
	for y := down(-9); y < d.bot; y++ {
		for x := d.lo; x < d.hi; x++ {
			c.clear(x, y)
			dx, dy := float64(x)-cx, float64((float64(y)-foot)*.75)
			l := q.light(dx, dy)
			switch g := bhNoiseP(float64(dx*.045)+float64(T*.12)+4096, float64(dy*.8)+float64(T*.05)+4096, 1<<16, 67); {
			case l > .2 && g > .76 && (x+y)%2 == 0: // low swells
				d.put(x, y, inkFar, tonePool.at(l*.6))
			case l > .12 && hash01(y*4099+x, 9710) < l*.1:
				d.put(x, y, inkFar, tonePool.at(l*.35))
			}
		}
	}
	for i := range q.reeds() { // reeds on the far side
		x, y, tall, lean := q.reed(i)
		for k := range int(tall) {
			u := float64(k) / tall
			d.put(int(cx+x+float64(lean*u*u)), down(y-float64(k)), inkMid, toneReed.at(q.light(x, 8)+.2))
		}
	}
	q.ripples(func(x0, y0, x1, y1, by float64) {
		n := int(max(math.Abs(x1-x0), math.Abs(y1-y0))) + 1
		for k := range n {
			u := float64(k) / float64(n)
			x, y := lerpF(x0, x1, u), lerpF(y0, y1, u)
			if l := q.light(x, y); by*l > .08 {
				d.put(int(cx+x), down(y), inkNear, tonePool.at(.3+float64(by*l)))
			}
		}
	})
	for i := range q.oats {
		if g := &q.oats[i]; g.age >= g.fly {
			d.put(int(cx+g.x), down(g.y), inkNear, toneCorn.at(1))
		}
	}
	for _, i := range q.order() {
		b := &q.ducks[i]
		h := &duckDots
		switch b.kind {
		case duckDrake:
			h = &drakeDots
		case duckBaby:
			h = &ducklingDots
		}
		s, _ := b.pose()
		d.animal(s, int(cx+b.px), down(b.py), b.face < 0, h, .15+q.light(b.px, b.py))
	}
	for i := range q.oats {
		if g := &q.oats[i]; g.age < g.fly {
			x, y := g.at()
			d.put(int(cx+x), down(y), inkLight, toneCorn.at(1))
		}
	}
}

// reeds is how many there's room for.
func (q *duckPond) reeds() int {
	if q.half < 75 {
		return 5
	}
	return 9
}

// reed is where reed i stands, how tall it is, and how far over its tip leans and sways.
func (q *duckPond) reed(i int) (x, y, tall, lean float64) {
	sway := math.Round(1.2 * math.Sin(float64(q.t*.8)+float64(float64(i)*.35)))
	tall = float64((11 + float64(11*hash01(i, 703))) * (.7 + float64(.3*min(1, q.half/90))))
	return float64(q.half*.60) + float64(4*float64(i)) + float64(3*hash01(i, 701)), -3 + float64(4*hash01(i, 702)), tall, float64((hash01(i, 704)-.4)*5) + sway
}
