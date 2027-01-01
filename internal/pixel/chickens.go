package pixel

import (
	"math"
	"strconv"
)

// /pixel chickens: four hens (fewer in a small window) and a rooster in a fenced yard at night. They
// stroll, peck, scratch at the dirt and look about, each minding its own business. Typing drops them the odd grain; Enter
// throws them a handful of corn, from beside the text where you sit, and they all come running.
//
// The yard is a small simulation, in the pixels of the mixed drawing (flat_chickens.go): x from its
// middle, y down from the foot of the fence. The dots version (below) shows the same one.

const (
	yardTick    = .12 // seconds to a tick
	yardStep    = .06 // the simulation's longest step
	yardHalf    = 96.0
	yardFar     = 9.0 // the birds keep this far from the fence
	yardNear    = 36.0
	yardHandful = 26
	yardMost    = 70 // grains lying about at once

	henReach     = 5.0 // from a bird's feet to its beak, when it pecks
	roosterReach = 7.0
	cornBounce   = .25 // seconds
)

// What a bird is up to.
const (
	birdStands = iota
	birdWalks
	birdPecks
	birdScratches
	birdLooks
	birdCrows
)

type yardBird struct {
	rooster      bool
	coat         int
	x, y         float64 // its feet
	px, py       float64 // where they're drawn: a bird goes a whole terminal cell at a time
	tx, ty       float64 // where it's going
	face         float64 // +1 to the right
	doing        int
	left, age    float64 // seconds of that to go, and gone
	speed, going float64
	turned       float64 // since it last turned round
	stuck        float64
	wary         float64 // it hasn't noticed the corn yet
	grain        int     // the one it's after (its number, +1)
}

// corn is a grain: thrown from (x0, y0), it lands at (x, y) after fly seconds, and bounces once.
type corn struct {
	x0, y0, x, y, high float64
	fly, age           float64
	id                 int
}

func (g *corn) down() bool { return g.age >= g.fly+cornBounce }

// at is where a grain that isn't down yet is.
func (g *corn) at() (x, y float64) {
	u := g.age / g.fly
	if u > 1 {
		w := (g.age - g.fly) / cornBounce
		return g.x - 3 + float64(3*w), g.y - float64(12*w*(1-w))
	}
	return g.x0 + float64((g.x-3-g.x0)*u), g.y0 + float64((g.y-g.y0)*u) - float64(4*g.high*u*(1-u))
}

type henYard struct {
	on         bool
	birds      []yardBird
	grain      []corn
	half, near float64 // how wide the yard is, either way, and how deep
	feed       float64
	n, ids     int
	salt       uint32
	fed        float64 // seconds since Enter's handful, 0 if none
}

func (q *henYard) rnd() float64 { q.n++; return hash01(q.n, q.salt) }

// yardCoats are the birds' coats, 3 the rooster's. The last of them stay away from a small yard.
var yardCoats = [...]int{0, 3, 1, 2, 1}

// yardFlock is how many birds have room to keep out of each other's way in a yard half wide either
// way. Its depth doesn't count: that changes as the message box grows, and they'd come and go.
func yardFlock(half float64) int {
	switch {
	case half < 50:
		return 3
	case half < 70:
		return 4
	}
	return len(yardCoats)
}

// begin puts the birds in the yard.
func (q *henYard) begin(seed uint32) {
	if q.on {
		return
	}
	*q = henYard{on: true, salt: varyMix(seed, 9400)}
	q.settle(yardHalf, yardNear)
}

// settle has as many birds as there's room for, spread over the yard, and lets them be for a while,
// so it opens on them already about.
func (q *henYard) settle(half, near float64) {
	q.half, q.near = half, near
	q.birds, q.grain = nil, nil
	n := yardFlock(half)
	for i, coat := range yardCoats[:n] {
		b := yardBird{coat: coat, rooster: coat == 3, face: 1, x: float64(half * (float64(1.68*float64(i))/float64(n-1) - .84)), y: yardFar + float64((near-yardFar)*math.Mod(.2+float64(.62*float64(i)), 1))}
		b.tx, b.ty, b.left = b.x, b.y, q.rnd()
		q.birds = append(q.birds, b)
	}
	for range 250 {
		q.step(yardStep, 0)
	}
}

// fit makes the yard as big as there's room for, everything in it moving over in proportion, or has
// more or fewer birds in it.
func (q *henYard) fit(half, near float64) {
	half, near = max(20, half), max(yardFar+6, near)
	if half == q.half && near == q.near {
		return
	}
	if yardFlock(half) != len(q.birds) {
		q.settle(half, near)
		return
	}
	kx, ky := half/q.half, (near-yardFar)/(q.near-yardFar)
	fx := func(x *float64) { *x *= kx }
	fy := func(y *float64) { *y = yardFar + float64((*y-yardFar)*ky) }
	for i := range q.birds {
		b := &q.birds[i]
		fx(&b.x)
		fx(&b.tx)
		fy(&b.y)
		fy(&b.ty)
		b.px, b.py = snapBird(b.x, b.y)
	}
	for i := range q.grain {
		fx(&q.grain[i].x)
		fy(&q.grain[i].y)
	}
	q.half, q.near = half, near
}

func snapBird(x, y float64) (px, py float64) {
	return float64(2 * math.Round(x/2)), float64(3 * math.Round(y/3))
}

// advance moves the yard on by secs, corn falling as fast as you type (typing: 0..1).
func (q *henYard) advance(secs, typing float64, seed uint32) {
	q.begin(seed)
	n := max(1, int(math.Ceil(secs/yardStep-1e-9)))
	for range n {
		q.step(secs/float64(n), typing)
	}
	if q.fed > 0 {
		q.fed += secs
	}
}

// send is the handful of corn. They look up, and the first to understand runs first.
func (q *henYard) send(seed uint32) {
	q.begin(seed)
	q.toss(yardHandful, -6, q.half*.52, .48)
	q.fed = 1e-3
	for i := range q.birds {
		b := &q.birds[i]
		b.wary = .15 + float64(.5*q.rnd())
		if b.doing != birdPecks || b.grain == 0 {
			b.do(birdLooks, 1.6)
		}
		b.speed = 0
	}
}

// toss throws n grains to land about x, up to w either side and over deep of the yard each way from
// its middle: never where a bird can't go, or it would stand there wanting it for good.
func (q *henYard) toss(n int, x, w, deep float64) {
	y, h := (yardFar+q.near)/2, float64(deep*(q.near-yardFar))
	for range min(n, yardMost-len(q.grain)) {
		sn, cs := math.Sincos(q.rnd() * 2 * math.Pi)
		r := math.Sqrt(q.rnd())
		g := corn{x0: -q.half - 40 - float64(8*q.rnd()), y0: q.near - 20 - float64(6*q.rnd()), fly: .75 + float64(.35*q.rnd()), high: 30 + float64(16*q.rnd()), id: q.ids}
		g.x = clampF(x+float64(w*r*cs), -q.half, q.half)
		g.y = clampF(y+float64(h*r*sn), yardFar, q.near)
		q.ids++
		q.grain = append(q.grain, g)
	}
}

func (b *yardBird) do(what int, secs float64) { b.doing, b.left, b.age = what, secs, 0 }

func (b *yardBird) reach() float64 {
	if b.rooster {
		return roosterReach
	}
	return henReach
}

// apart is how far a place is from another, the yard being seen at a slant.
func apart(dx, dy float64) float64 { return math.Hypot(dx, 2.2*dy) }

// spot is somewhere for bird i to wander to, away from the others.
func (q *henYard) spot(i int) (x, y float64) {
	best := math.Inf(-1)
	for range 6 {
		a := float64(q.half * (float64(2*q.rnd()) - 1) * (.55 + float64(.45*q.rnd())))
		b := yardFar + float64((q.near-yardFar)*q.rnd())
		room := 60.0
		for j := range q.birds {
			if o := &q.birds[j]; j != i {
				room = min(room, apart(a-o.tx, b-o.ty), apart(a-o.x, b-o.y))
			}
		}
		if room -= float64(.25 * math.Hypot(a-q.birds[i].x, b-q.birds[i].y)); room > best {
			best, x, y = room, a, b
		}
	}
	return x, y
}

// want is the grain on the ground bird i would go for, -1 if there's none: near it, and not under
// another's beak.
func (q *henYard) want(i int, taken map[int]bool) int {
	b := &q.birds[i]
	best, to := math.Inf(1), -1
	for k := range q.grain {
		g := &q.grain[k]
		if !g.down() || taken[g.id] {
			continue
		}
		d := math.Hypot(g.x-b.x, 1.6*(g.y-b.y))
		if b.grain == g.id+1 {
			d -= 12 // it sticks to the one it's after
		}
		for j := range q.birds {
			if o := &q.birds[j]; j != i {
				d += float64(70 * math.Max(0, 1-apart(g.x-o.x, g.y-o.y)/40))
				if o.grain > 0 {
					d += float64(50 * math.Max(0, 1-apart(g.x-o.tx, g.y-o.ty)/40))
				}
			}
		}
		if d < best {
			best, to = d, k
		}
	}
	return to
}

func (q *henYard) eat(id int) {
	for k := range q.grain {
		if q.grain[k].id == id {
			q.grain = append(q.grain[:k], q.grain[k+1:]...)
			return
		}
	}
}

func (q *henYard) step(dt, typing float64) {
	for q.feed += float64(dt * 1.3 * typing); q.feed >= 1; q.feed-- {
		if len(q.grain) < 10 {
			q.toss(1, -q.half*.1, q.half*.48, .44)
		}
	}
	down := false
	for k := range q.grain {
		q.grain[k].age += dt
		down = down || q.grain[k].down()
	}
	taken := map[int]bool{}
	for i := range q.birds {
		q.move(i, dt, down, taken)
		b := &q.birds[i]
		if x, y := snapBird(b.x, b.y); math.Abs(b.x-b.px) > 1.6 || math.Abs(b.y-b.py) > 2.4 {
			if math.Abs(b.x-b.px) > 1.6 {
				b.px = x
			}
			if math.Abs(b.y-b.py) > 2.4 {
				b.py = y
			}
		}
	}
}

// move is one bird's step.
func (q *henYard) move(i int, dt float64, down bool, taken map[int]bool) {
	b := &q.birds[i]
	b.age += dt
	b.turned += dt
	b.wary -= dt
	if b.doing != birdWalks && b.grain == 0 && b.doing != birdCrows && b.left > .25 {
		for j := range q.birds[:i] { // one that has stopped in another's way soon moves off
			if o := &q.birds[j]; o.doing != birdWalks && apart(b.x-o.x, b.y-o.y) < 18 {
				b.left = .25
			}
		}
	}
	if b.doing != birdWalks {
		idle := b.doing == birdStands || b.doing == birdScratches || b.doing == birdLooks
		if b.left -= dt; b.left > 0 && !(down && b.wary <= 0 && idle) {
			return
		}
		if b.doing == birdPecks && b.grain > 0 {
			q.eat(b.grain - 1)
			b.grain = 0
		}
	}
	fast := 12.0
	to := q.want(i, taken)
	if to >= 0 {
		g := &q.grain[to]
		taken[g.id] = true
		side := math.Copysign(1, g.x-b.x)
		if math.Abs(g.x-b.x) < b.reach() {
			side = b.face
		}
		if math.Abs(g.x-float64(side*b.reach())) > q.half { // it can't stand there
			side = -side
		}
		b.tx, b.ty, fast = g.x-float64(side*b.reach()), g.y, 40
		if b.doing != birdWalks {
			b.do(birdWalks, 0)
		}
		b.grain = g.id + 1
	} else if b.grain = 0; b.doing != birdWalks && !q.idle(i) {
		return
	}
	b.speed += float64((fast - b.speed) * min(1, 6*dt))
	dx, dy := b.tx-b.x, b.ty-b.y
	d := math.Hypot(dx, 1.6*dy)
	if d < 1.6 { // it's there
		b.speed, b.stuck = 0, 0
		if b.grain == 0 {
			b.do(birdStands, .5+float64(1.8*q.rnd()))
			return
		}
		b.do(birdPecks, .34+float64(.12*q.rnd()))
		if (q.grain[to].x-b.x)*b.face < 0 {
			b.face, b.turned = -b.face, 0
		}
		return
	}
	if math.Abs(dx) > 3 && b.turned > .4 && dx*b.face < 0 {
		b.face, b.turned = -b.face, 0
	}
	s := min(b.speed*dt, d) / d
	mx, my := float64(dx*s), float64(dy*s)
	// One that finds another in front goes round it, and gives up if it can't.
	for j := range q.birds {
		o := &q.birds[j]
		ex, ey := b.x-o.x, float64(2.4*(b.y-o.y))
		if j != i && math.Hypot(ex, ey) < 32 && ex*dx < 0 && (b.grain == 0 || d > 9) {
			way := 1.0
			if ey < 0 || ey == 0 && i < j {
				way = -1
			}
			mx, my = float64(mx*.35), my+float64(way*b.speed*dt*.5)
			b.stuck += dt
			break
		}
	}
	b.x, b.y = clampF(b.x+mx, -q.half, q.half), clampF(b.y+my, yardFar, q.near)
	b.going += math.Hypot(mx, 1.4*my)
	if b.stuck > .9 && b.grain == 0 {
		b.stuck, b.speed = 0, 0
		b.do(birdStands, .5+q.rnd())
		b.tx, b.ty = b.x, b.y
	}
}

// idle picks what a bird with nothing to eat does next, and reports whether that's to walk.
func (q *henYard) idle(i int) bool {
	b := &q.birds[i]
	crowd := false
	for j := range q.birds {
		if o := &q.birds[j]; j != i && apart(b.x-o.x, b.y-o.y) < 30 {
			crowd = true
		}
	}
	switch r := q.rnd(); {
	case crowd:
		b.do(birdWalks, 0)
	case b.doing == birdScratches: // to see what turned up
		b.do(birdPecks, .55+float64(.5*q.rnd()))
	case b.rooster && r < .16:
		b.do(birdCrows, 2.6)
	case r < .34:
		b.do(birdPecks, .55*(1+math.Floor(2.5*q.rnd())))
	case r < .50:
		b.do(birdScratches, 1.1)
	case r < .62:
		b.do(birdLooks, .9+q.rnd())
	case r < .74:
		b.do(birdStands, .8+float64(1.6*q.rnd()))
	default:
		b.do(birdWalks, 0)
	}
	if b.doing != birdWalks {
		return false
	}
	b.tx, b.ty = q.spot(i)
	return true
}

// pose is how it's drawn just now.
func (b *yardBird) pose() *flatSprite {
	p := &henPoses
	if b.rooster {
		p = &roosterPoses
	}
	switch b.doing {
	case birdWalks:
		if b.speed > 22 {
			if math.Mod(b.going, 16) < 8 {
				return p.run
			}
			return p.pass
		}
		if math.Mod(b.going, 10) < 5 {
			return p.stride
		}
	case birdPecks:
		if math.Mod(b.age, .55) < .33 {
			return p.peck
		}
		return p.low
	case birdScratches:
		if b.kicks() {
			return p.kick
		}
		return p.low
	case birdLooks:
		return p.look
	case birdCrows:
		switch {
		case b.age < .8 && math.Mod(b.age, .3) < .15:
			return p.flap // he beats his wings first
		case b.crowing():
			return p.crow
		}
	}
	return p.up
}

func (b *yardBird) kicks() bool   { return b.doing == birdScratches && math.Mod(b.age, .44) < .22 }
func (b *yardBird) crowing() bool { return b.doing == birdCrows && b.age > .95 && b.age < 2.4 }

// order is the birds from the furthest to the nearest.
func (q *henYard) order() []int {
	at := make([]int, len(q.birds))
	for i := range at {
		at[i] = i
		for j := i; j > 0 && q.birds[at[j]].py < q.birds[at[j-1]].py; j-- {
			at[j], at[j-1] = at[j-1], at[j]
		}
	}
	return at
}

// corn is how many grains lie on the ground, and how many are in the air.
func (q *henYard) corn() (lying, flying int) {
	for k := range q.grain {
		if q.grain[k].down() {
			lying++
		} else {
			flying++
		}
	}
	return lying, flying
}

func (q *henYard) crowing() bool {
	for i := range q.birds {
		if q.birds[i].crowing() {
			return true
		}
	}
	return false
}

func (q *henYard) readout(st ambientState) string {
	lying, flying := q.corn()
	switch {
	case q.fed > 0 && flying > 1:
		return "corn!"
	case q.fed > 0 && lying > 1:
		return strconv.Itoa(lying) + " grains left"
	case q.crowing():
		return "cock-a-doodle-doo"
	case st.sends == 1:
		return "fed once"
	case st.sends > 1:
		return "fed " + strconv.Itoa(st.sends) + " times"
	}
	return "pecking about"
}

// yardPlace is where the yard goes in the open space (lo..hi) and the chat's rows (top..bot): its
// middle, the foot of the fence (on a cell's edge: a cell is down high), and how wide it is either
// way.
func yardPlace(lo, hi, top, bot, down float64) (cx, foot, half float64) {
	cx = float64(2 * math.Round((lo+float64(.53*(hi-lo)))/2))
	foot = top + float64(down*math.Round((bot-top)*.76/down))
	return cx, foot, math.Min(yardHalf, .40*(hi-lo))
}

// light is how light it is at (x, y) in the yard.
func (q *henYard) light(x, y float64) float64 {
	dx, dy := x/(q.half*.98), (y-15)/24
	return math.Exp(-1.45 * (float64(dx*dx) + float64(dy*dy)))
}

// --- the dots version -------------------------------------------------------------------

var (
	toneComb  = shades(2, 0x842A2A, 0xDE5140)
	toneBeak  = shades(2, 0x855A30, 0xE2AE58)
	toneSoil  = shades(4, 0x2C2523, 0x5F4B32)
	toneRails = shades(4, 0x2B262C, 0x7A5B3A)
	toneCorn  = shades(2, 0xC9973F, 0xF7D777)

	coatDots = [...]dotHide{
		hen.with("hH", 0, shades(3, 0x988878, 0xFFF4D8)).with("bwv", 0, shades(3, 0x7D7069, 0xEBD7B0)).with("tTgG", 0, shades(2, 0x6F635F, 0xC9B38E)),
		hen.with("hH", 0, shades(3, 0x81462A, 0xF0B469)).with("bwv", 0, shades(3, 0x5C3124, 0xC87C40)).with("tTgG", 0, shades(2, 0x432A25, 0x744933)),
		hen.with("hH", 0, shades(3, 0x5A5558, 0xC6BAA9)).with("bwv", 0, shades(3, 0x45404A, 0x8A807A)).with("tTgG", 0, shades(2, 0x302D35, 0x595256)),
		hen.with("hH", 0, shades(3, 0x8A5528, 0xF2C469)).with("bwv", 0, shades(3, 0x542D22, 0xB05A38)).with("tTgG", 0, shades(2, 0x213B39, 0x4D7F6E)),
	}
	hen = dotHide{}.with("cr", .2, toneComb).with("kl", .1, toneBeak)
)

// draw is the yard in dots, for the web gallery and for terminals without the finer blocks. A dot
// is as wide as a pixel of the mixed drawing, and three quarters as tall.
func (q *henYard) draw(c *dotCanvas, an spaceAnchor, st ambientState) {
	drawBackdropStars(c, st.mix(1601), .0008)
	q.begin(st.seed)
	d := newDotField(c, an)
	lo, hi := math.Max(0, an.cx-an.r), math.Min(float64(c.w), an.cx+an.r)
	top, bot := float64(d.top), float64(d.bot)
	cx, foot, half := yardPlace(lo, hi, top, bot, 4)
	q.fit(half, clampF(float64((bot-foot)*.75)-3, yardFar+6, yardNear))
	down := func(y float64) int { return int(foot + math.Floor(y*4/3)) }

	for y := int(foot); y < int(bot); y++ {
		for x := int(lo); x < int(hi); x++ {
			c.clear(x, y)
			l := q.light(float64(x)-cx, (float64(y)-foot)*.75)
			if l > .12 && hash01(y*4099+x, 9410) < l*.28 {
				d.put(x, y, inkFar, toneSoil.at(l))
			}
		}
	}
	for i := -8; i <= 8; i++ {
		x := int(cx) + 22*i
		l := q.light(float64(22*i), 8)
		if float64(x) < lo+6 || float64(x) >= hi-6 {
			continue
		}
		for y := int(foot) - 17; y <= int(foot); y++ {
			d.put(x, y, inkMid, toneRails.at(l))
			d.put(x+1, y, inkMid, toneRails.at(l))
		}
		if float64(x+22) >= hi-6 {
			continue
		}
		for k := 2; k < 22; k++ {
			d.put(x+k, int(foot)-12, inkFar, toneRails.at(l*.7))
			d.put(x+k, int(foot)-5, inkFar, toneRails.at(l*.7))
		}
	}
	for k := range q.grain {
		if g := &q.grain[k]; g.down() {
			d.put(int(cx+g.x), down(g.y), inkNear, toneCorn.at(1))
		}
	}
	for _, i := range q.order() {
		b := &q.birds[i]
		d.animal(b.pose(), int(cx+b.px), down(b.py), b.face < 0, &coatDots[b.coat], q.light(b.px, b.py))
	}
	for k := range q.grain {
		if g := &q.grain[k]; !g.down() {
			x, y := g.at()
			d.put(int(cx+x), down(y), inkLight, toneCorn.at(1))
		}
	}
}
