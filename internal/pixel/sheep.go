package pixel

import (
	"math"
	"strconv"
)

// /pixel sheep: a few sheep grazing on a hillside at night, and the dog that minds them. Typing
// sends it trotting round them; Enter is a whistle: it runs out wide behind them and gathers them
// into a bunch, holds them there with its eye, and lets them drift apart again.
//
// It's a small simulation, in the pixels of the mixed drawing (flat_sheep.go): x from the hill's
// middle, y down the slope from its crest. The dots version (below) shows the same one.

const (
	foldHalf = 104.0 // how far the hillside goes, either way
	foldFar  = 8.0   // the sheep keep this far below the crest
	foldNear = 45.0
	foldStep = .06 // the simulation's longest step, in seconds
)

// What a sheep is up to.
const (
	eweGrazes = iota
	eweWalks
	eweStands
	eweLooks
)

type ewe struct {
	black     bool
	x, y      float64 // its feet
	px, py    float64 // where they're drawn: a sheep goes a whole terminal cell at a time
	tx, ty    float64 // where it's going
	vx, vy    float64 // while it's being gathered
	face      float64 // +1 to the right
	doing     int
	left, age float64 // seconds of that to go, and gone
	going     float64 // how far it has walked
	turned    float64 // since it last turned round
	slow      float64 // how long it takes to notice the whistle
	nibbling  bool    // it walks with its head down
}

// What the dog is up to.
const (
	dogLies = iota
	dogTrots
	dogRuns
	dogCreeps
	dogStands
)

type collie struct {
	x, y, px, py float64
	face         float64
	doing        int
	age, going   float64
	a, way       float64 // the angle on its round it's making for, and which way round
	speed        float64
	turned       float64 // since it last turned round
}

type sheepFold struct {
	on         bool
	flock      []ewe
	dog        collie
	half, near float64 // how wide the hillside is, either way, and how deep
	reach      float64 // how far out the dog may go
	n          int
	salt       uint32
	whistle    float64 // seconds since Enter, 0 when it's over
	held       float64 // seconds they've been bunched
	idle       float64 // seconds since the last key
}

func (q *sheepFold) rnd() float64 { q.n++; return hash01(q.n, q.salt) }

// begin puts the sheep on the hill and lets them settle, so it opens on them already grazing.
func (q *sheepFold) begin(seed uint32) {
	if !q.on {
		q.settle(foldHalf, foldHalf+20, foldNear, varyMix(seed, 9500))
	}
}

// flockFor is how many sheep there's room for.
func flockFor(half float64) int {
	switch {
	case half < 52:
		return 3
	case half < 70:
		return 4
	}
	return 6
}

func (q *sheepFold) settle(half, reach, near float64, salt uint32) {
	*q = sheepFold{on: true, half: half, reach: reach, near: near, salt: salt, idle: 9}
	n := flockFor(half)
	for i := range n {
		e := ewe{black: i == n/2, face: 1, slow: .15 + float64(.5*q.rnd())}
		e.x = float64(half * .85 * (2*float64(i)/float64(n-1) - 1))
		e.y = foldFar + 4 + float64((near-foldFar-6)*math.Mod(.15+float64(.62*float64(i)), 1))
		if q.rnd() < .5 {
			e.face = -1
		}
		e.tx, e.ty, e.left = e.x, e.y, float64(3*q.rnd())
		q.flock = append(q.flock, e)
	}
	q.dog = collie{x: -half - 2, y: near - 8, face: 1, way: 1}
	for range 200 {
		q.step(foldStep, 0)
	}
}

// fit makes the hillside as big as there's room for (half either way, and room to its right),
// everyone moving over in proportion, or puts more or fewer sheep on it.
func (q *sheepFold) fit(half, room, near float64) {
	half, near = max(20, min(foldHalf, half*1.06, room-13)), clampF(near, foldFar+8, foldNear)
	q.reach = min(half+20, room-11)
	if half == q.half && near == q.near {
		return
	}
	if flockFor(half) != len(q.flock) {
		q.settle(half, q.reach, near, q.salt)
		return
	}
	kx, ky := half/q.half, (near-foldFar)/(q.near-foldFar)
	fy := func(y float64) float64 { return foldFar + float64((y-foldFar)*ky) }
	for i := range q.flock {
		e := &q.flock[i]
		e.x, e.tx, e.y, e.ty = float64(e.x*kx), float64(e.tx*kx), fy(e.y), fy(e.ty)
	}
	q.dog.x, q.dog.y = float64(q.dog.x*kx), fy(q.dog.y)
	q.half, q.near = half, near
	q.snap()
}

// advance moves them on by secs, the dog trotting round while you type (typing: 0..1).
func (q *sheepFold) advance(secs, typing float64, seed uint32) {
	q.begin(seed)
	n := max(1, int(math.Ceil(secs/foldStep-1e-9)))
	for range n {
		q.step(secs/float64(n), typing)
	}
}

// send is the whistle.
func (q *sheepFold) send(seed uint32) {
	q.begin(seed)
	q.whistle, q.held = 1e-3, 0
	d := &q.dog
	cx, cy, _ := q.middle()
	d.a = math.Atan2((d.y-cy)*2.4, d.x-cx)
	d.way = 1 // it goes out round the back of them
	if d.x > cx {
		d.way = -1
	}
	if d.doing == dogLies {
		d.doing, d.age = dogStands, 0
	}
}

// middle is the flock's, and how far across it reaches.
func (q *sheepFold) middle() (x, y, wide float64) {
	for i := range q.flock {
		x += q.flock[i].x
		y += q.flock[i].y
	}
	x, y = x/float64(len(q.flock)), y/float64(len(q.flock))
	for i := range q.flock {
		wide = max(wide, math.Abs(q.flock[i].x-x))
	}
	return x, y, wide
}

func (q *sheepFold) step(dt, typing float64) {
	q.idle += dt
	if typing > .06 {
		q.idle = 0
	}
	cx, cy, wide := q.middle()
	if q.whistle > 0 {
		q.whistle += dt
		if q.held > 0 || q.whistle > 3 && wide < 33 || q.whistle > 11 {
			q.held += dt
		}
		if q.held > 6.5 {
			q.whistle, q.held = 0, 0
			for i := range q.flock {
				q.flock[i].do(eweLooks, .4+float64(3.5*q.rnd()))
			}
		}
	}
	q.stepDog(dt, typing, cx, cy, wide)
	for i := range q.flock {
		if q.whistle > q.flock[i].slow {
			q.herd(i, dt, cx, cy)
		} else {
			q.graze(i, dt)
		}
	}
	q.snap()
}

// snap moves where they're drawn by whole cells, and only once they've gone most of one.
func (q *sheepFold) snap() {
	put := func(x, y float64, px, py *float64) {
		if math.Abs(x-*px) > 1.6 {
			*px = float64(2 * math.Round(x/2))
		}
		if s := y + hillAt(x); math.Abs(s-*py) > 2.4 {
			*py = float64(3 * math.Round(s/3))
		}
	}
	for i := range q.flock {
		e := &q.flock[i]
		put(e.x, e.y, &e.px, &e.py)
	}
	put(q.dog.x, q.dog.y, &q.dog.px, &q.dog.py)
}

// hillAt is how far down the crest of the hill is at x.
func hillAt(x float64) float64 {
	u := (x - 34) / 150
	return float64(-15*math.Exp(-u*u)) + float64(4*math.Exp(-(x+70)*(x+70)/2600))
}

func (e *ewe) do(what int, secs float64) { e.doing, e.left, e.age = what, secs, 0 }

func (e *ewe) turn(dx float64) {
	if dx*e.face < 0 && e.turned > .5 && math.Abs(dx) > .1 {
		e.face, e.turned = -e.face, 0
	}
}

// graze is a step of a sheep left to itself.
func (q *sheepFold) graze(i int, dt float64) {
	e := &q.flock[i]
	e.age += dt
	e.turned += dt
	d := &q.dog
	if near := apart(e.x-d.x, e.y-d.y); near < 30 && d.doing == dogTrots && e.doing != eweLooks && e.doing != eweWalks {
		e.do(eweLooks, 1.2+q.rnd())
	}
	if e.doing != eweWalks {
		if e.left -= dt; e.left > 0 {
			return
		}
		switch r := q.rnd(); {
		case r < .50: // a few steps on to fresh grass, head down
			e.nibbling = true
			e.tx, e.ty = clampF(e.x+float64(e.face*(5+float64(8*q.rnd()))), -q.half, q.half), clampF(e.y+float64(6*(q.rnd()-.5)), foldFar, q.near)
			e.do(eweWalks, 0)
		case r < .68 || q.crowded(i):
			e.nibbling = false
			e.tx, e.ty = q.spot(i)
			e.do(eweWalks, 0)
		case r < .80:
			e.do(eweLooks, 1.5+float64(2*q.rnd()))
		default:
			e.do(eweGrazes, 3+float64(4*q.rnd()))
		}
		return
	}
	speed := 11.0
	if e.nibbling {
		speed = 4.5
	}
	dx, dy := e.tx-e.x, e.ty-e.y
	r := math.Hypot(dx, 1.6*dy)
	if r < 1.5 {
		e.do(eweGrazes, 2.5+float64(5*q.rnd()))
		return
	}
	if math.Abs(dx) > 2 {
		e.turn(dx)
	}
	k := min(speed*dt, r) / r
	mx, my := float64(dx*k), float64(dy*k)
	for j := range len(q.flock) + 1 { // round anyone in the way, the dog too
		ox, oy := d.x, d.y
		if j < len(q.flock) {
			ox, oy = q.flock[j].x, q.flock[j].y
		}
		ex, ey := e.x-ox, float64(2.4*(e.y-oy))
		if j != i && math.Hypot(ex, ey) < 24 && ex*dx < 0 {
			if e.nibbling || e.age > 9 {
				e.do(eweGrazes, 2+float64(3*q.rnd()))
				return
			}
			way := 1.0
			if ey < 0 || ey == 0 && i < j {
				way = -1
			}
			mx, my = float64(mx*.35), my+float64(way*speed*dt*.5)
			break
		}
	}
	e.x, e.y = clampF(e.x+mx, -q.half, q.half), clampF(e.y+my, foldFar, q.near)
	e.going += math.Hypot(mx, 1.4*my)
}

// crowded reports whether someone is standing too close to sheep i.
func (q *sheepFold) crowded(i int) bool {
	for j := range q.flock {
		if j != i && apart(q.flock[i].x-q.flock[j].x, q.flock[i].y-q.flock[j].y) < 25 {
			return true
		}
	}
	return false
}

// spot is somewhere for sheep i to go: the roomiest of a few places, better for being near.
func (q *sheepFold) spot(i int) (x, y float64) {
	best := math.Inf(-1)
	for range 8 {
		a, b := float64(q.half*(float64(2*q.rnd())-1)), foldFar+float64((q.near-foldFar)*q.rnd())
		room := 70.0
		for j := range q.flock {
			if o := &q.flock[j]; j != i {
				room = min(room, apart(a-o.tx, b-o.ty), apart(a-o.x, b-o.y))
			}
		}
		room = min(room, apart(a-q.dog.x, b-q.dog.y)*.8)
		if room -= float64(.3 * math.Hypot(a-q.flock[i].x, b-q.flock[i].y)); room > best {
			best, x, y = room, a, b
		}
	}
	return x, y
}

// herd is a step of a sheep that's being gathered: in towards the others, away from the dog, and
// not into anyone.
func (q *sheepFold) herd(i int, dt, cx, cy float64) {
	e, d := &q.flock[i], &q.dog
	e.age += dt
	e.turned += dt
	e.nibbling = false
	dx, dy := cx-e.x, float64((cy-e.y)*2.4)
	r := math.Hypot(dx, dy)
	fx, fy := 0.0, 0.0
	if r > 19 {
		k := min((r-19)/20, 1) / r
		fx, fy = float64(dx*k), float64(dy*k)
	}
	if a, b := e.x-d.x, float64((e.y-d.y)*2.4); math.Hypot(a, b) < 52 && d.doing != dogLies {
		h := math.Hypot(a, b) + .1
		k := 1.1 * (1 - h/52) / h
		fx, fy = fx+float64(a*k), fy+float64(b*k)
	}
	for j := range q.flock {
		if o := &q.flock[j]; j != i {
			a, b := e.x-o.x, float64((e.y-o.y)*2.4)
			if h := math.Hypot(a, b) + .1; h < 20 {
				k := 2.2 * (1 - h/20) / h
				fx, fy = fx+float64(a*k), fy+float64(b*k)
			}
		}
	}
	f := math.Hypot(fx, fy)
	top := 34.0
	if q.held > 0 {
		top = 14
	}
	vx, vy := 0.0, 0.0
	if f > .22 {
		k := top * min(f, 1) / f
		vx, vy = float64(fx*k), fy*k/2.4
	}
	e.vx += float64((vx - e.vx) * min(1, 5*dt))
	e.vy += float64((vy - e.vy) * min(1, 5*dt))
	v := math.Hypot(e.vx, 1.4*e.vy)
	if v < 3 {
		if e.doing != eweLooks {
			e.do(eweLooks, 1)
		}
		e.turn((d.x - e.x) * .02) // it keeps an eye on the dog
		return
	}
	if e.doing != eweWalks {
		e.do(eweWalks, 0)
	}
	if math.Abs(e.vx) > 5 {
		e.turn(e.vx)
	}
	e.x, e.y = clampF(e.x+float64(e.vx*dt), -q.half, q.half), clampF(e.y+float64(e.vy*dt), foldFar, q.near)
	e.going += float64(v * dt)
}

// dogAt is the sheep the dog is about to walk into, or -1.
func (q *sheepFold) dogAt() int {
	for i := range q.flock {
		if e := &q.flock[i]; math.Abs(e.x-q.dog.x) < 26 && math.Abs(e.y-q.dog.y+hillAt(e.x)-hillAt(q.dog.x)) < 8 {
			return i
		}
	}
	return -1
}

// stepDog is a step of the dog's, the flock's middle being at (cx, cy) and reaching wide of it.
func (q *sheepFold) stepDog(dt, typing, cx, cy, wide float64) {
	d := &q.dog
	d.age += dt
	d.turned += dt
	set := func(what int) {
		if d.doing != what {
			d.doing, d.age = what, 0
		}
	}
	round := func(out float64) (x, y float64) {
		sn, cs := math.Sincos(d.a)
		rx := min(wide+out, q.reach)
		return clampF(cx+float64(rx*cs), -q.reach, q.reach), clampF(cy+float64((q.near-foldFar+16)/2*sn), foldFar-5, q.near+5)
	}
	var tx, ty, top float64
	switch {
	case q.whistle > 0 && q.whistle < .45:
		set(dogStands)
		return
	case q.whistle > 0 && q.held == 0:
		set(dogRuns)
		top = 92
		tx, ty = round(34)
		for k := 0; k < 40 && math.Hypot(tx-d.x, 1.6*(ty-d.y)) < 20; k++ {
			d.a += float64(d.way * .06)
			tx, ty = round(34)
		}
	case q.whistle > 0: // it settles in front of them, and holds them with its eye
		side := math.Copysign(1, d.x-cx)
		tx, ty, top = clampF(cx+float64(side*(wide+36)), -q.reach, q.reach), clampF(cy+4, foldFar, q.near), 22
		if math.Hypot(tx-d.x, 1.6*(ty-d.y)) < 3 || d.doing == dogLies {
			set(dogLies)
			d.speed = 0
			d.face = -side
			return
		}
		set(dogCreeps)
	case typing > .06 || q.idle < .5 || d.doing == dogTrots && q.dogAt() >= 0: // (it doesn't stop on top of a sheep)
		set(dogTrots)
		top = 24 + float64(26*typing)
		tx, ty = round(26)
		for k := 0; k < 40 && math.Hypot(tx-d.x, 1.6*(ty-d.y)) < 14; k++ {
			d.a += float64(d.way * .05)
			tx, ty = round(26)
		}
	default:
		if d.doing == dogTrots || d.doing == dogRuns || d.doing == dogCreeps {
			set(dogStands)
		}
		if d.doing == dogStands && d.age > 1.2 {
			set(dogLies)
		}
		if d.doing == dogLies && d.turned > 1 && (cx-d.x)*d.face < 0 {
			d.face, d.turned = -d.face, 0
		}
		d.speed = 0
		d.a = math.Atan2((d.y-cy)*2.4, d.x-cx)
		return
	}
	if i := q.dogAt(); i >= 0 && d.doing == dogTrots { // it goes round a sheep, not through it
		side := math.Copysign(1, d.y-q.flock[i].y)
		if y := q.flock[i].y + float64(side*8); y < foldFar-5 || y > q.near+5 {
			side = -side
		}
		tx, ty = d.x+clampF(tx-d.x, -9, 9), d.y+float64(side*12)
		d.a += float64(d.way * 1.3 * dt) // on round, if that was where it was going
	}
	d.speed += float64((top - d.speed) * min(1, 4*dt))
	dx, dy := tx-d.x, ty-d.y
	r := math.Hypot(dx, 1.6*dy) + 1e-6
	k := min(d.speed*dt, r) / r
	d.x, d.y = d.x+float64(dx*k), d.y+float64(dy*k)
	d.y = clampF(d.y, foldFar-5, q.near+5)
	d.going += float64(d.speed * dt)
	if math.Abs(dx) > 2.5 && dx*d.face < 0 && d.turned > .25 {
		d.face, d.turned = -d.face, 0
	}
}

func (e *ewe) pose() *flatSprite {
	switch e.doing {
	case eweGrazes:
		return &sheepGraze
	case eweWalks:
		half := math.Mod(e.going, 11) < 5.5
		switch {
		case e.nibbling && half:
			return &sheepNibble
		case e.nibbling:
			return &sheepGraze
		case math.Hypot(e.vx, e.vy) > 16 && half:
			return &sheepRun
		case half:
			return &sheepStep
		}
	}
	return &sheepStand
}

func (d *collie) pose() *flatSprite {
	switch d.doing {
	case dogLies:
		return &dogLie
	case dogRuns:
		if math.Mod(d.going, 26) < 13 {
			return &dogRunA
		}
		return &dogRunB
	case dogTrots:
		if math.Mod(d.going, 14) < 7 {
			return &dogTrotA
		}
	case dogCreeps:
		return &dogCreep
	}
	return &dogStand
}

// light is how light it is at (x, y) on the hill.
func (q *sheepFold) light(x, y float64) float64 {
	dx, dy := x/(q.half*1.12), (y-float64(.38*q.near))/(.69*q.near)
	return math.Exp(-1.3 * (float64(dx*dx) + float64(dy*dy)))
}

// order is everyone from the back of the hill to the front: a sheep's index, or -1 for the dog.
func (q *sheepFold) order() []int {
	at := func(i int) float64 {
		if i < 0 {
			return q.dog.py
		}
		return q.flock[i].py
	}
	all := []int{-1}
	for i := range q.flock {
		all = append(all, i)
		for j := len(all) - 1; j > 0 && at(all[j]) < at(all[j-1]); j-- {
			all[j], all[j-1] = all[j-1], all[j]
		}
	}
	return all
}

func (q *sheepFold) readout(st ambientState) string {
	switch {
	case q.whistle > 0 && q.whistle < .9:
		return "a whistle"
	case q.whistle > 0 && q.held == 0:
		return "gathering them in"
	case q.whistle > 0:
		return "all together"
	case q.on && q.idle < .5:
		return "on its round"
	case st.sends == 1:
		return "gathered once"
	case st.sends > 1:
		return "gathered " + strconv.Itoa(st.sends) + " times"
	}
	return "grazing"
}

// --- the dots version -------------------------------------------------------------------

var (
	toneGrass = shades(4, 0x252C28, 0x61775A)
	sheepFace = shades(2, 0x62575A, 0xA89586)

	sheepDots = dotHide{}.with("oOu", 0, shades(4, 0x5D5C65, 0xE4DCC8)).with("fanl", 0, sheepFace)
	blackDots = dotHide{}.with("oOu", 0, shades(3, 0x443B3C, 0x887768)).with("fanl", 0, shades(2, 0x3A3233, 0x5F5350))
	dogDots   = dotHide{}.with("bdn", 0, shades(2, 0x45434F, 0x73707A)).with("wtl", .3, shades(3, 0x86838A, 0xF3EEE0))
)

// draw is the hillside in dots, for the web gallery and for terminals without the finer blocks.
func (q *sheepFold) draw(c *dotCanvas, an spaceAnchor, st ambientState) {
	drawBackdropStars(c, st.mix(1601), .0008)
	q.begin(st.seed)
	d := newDotField(c, an)
	cx, foot, half := yardPlace(float64(d.lo), float64(d.hi), float64(d.top), float64(d.bot), 4)
	q.fit(half, float64(d.hi)-cx, float64((float64(d.bot)-foot)*.75)-4)
	down := func(y float64) int { return int(foot + math.Floor(y*4/3)) }
	for x := d.lo; x < d.hi; x++ {
		dx := float64(x) - cx
		top := down(hillAt(dx))
		for y := top; y < d.bot; y++ {
			c.clear(x, y)
			l := q.light(dx, float64(y-top)*.75)
			switch on := hash01(y*4099+x, 9510); {
			case y == top && l > .3 && on < l*1.2: // the crest catches the light
				d.put(x, y, inkMid, toneGrass.at(l*1.1))
			case l > .12 && on < l*.24:
				d.put(x, y, inkFar, toneGrass.at(l*.8))
			}
		}
	}
	for _, i := range q.order() {
		if i < 0 {
			g := &q.dog
			d.animal(g.pose(), int(cx+g.px), down(g.py), g.face < 0, &dogDots, .15+q.light(g.px, g.py-hillAt(g.px)))
			continue
		}
		e, h := &q.flock[i], &sheepDots
		if e.black {
			h = &blackDots
		}
		d.animal(e.pose(), int(cx+e.px), down(e.py), e.face < 0, h, q.light(e.px, e.py-hillAt(e.px)))
	}
}
