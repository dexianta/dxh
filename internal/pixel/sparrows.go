package pixel

import (
	"math"
	"strconv"
)

// /pixel sparrows: a row of sparrows on a long wire at night. They shuffle along, preen, doze and
// squeeze up to each other. Typing stirs the wire, and now and then one flits over to another
// place; Enter is a clap: they all burst off, loop round the sky, and land again one by one.
//
// It's a small simulation, in the pixels of the mixed drawing (flat_sparrows.go): x from the wire's
// middle, y down from where its ends hang. The dots version (below) shows the same one.

const (
	wireNodes  = 73
	wireSag    = 13.0 // how far a long wire hangs down in the middle; a short one is tighter
	wireStep   = .05  // the simulation's longest step, in seconds
	wireLoop   = 5.2  // seconds round the sky
	wireSnug   = 16.0 // two sparrows side by side: as wide as one is, tail and all
	wireAloft  = 84.0 // how high they fly, if there's room
	wirePerSec = 38.0 // how fast a wave runs along the wire, in nodes a second
	wirePerch  = .72  // how much of it they sit on
)

// What a sparrow is up to.
const (
	sparSits = iota
	sparFaces
	sparDozes
	sparPreens
	sparFlies
	sparLands
)

type sparrow struct {
	x, y, vx, vy float64 // its feet
	px, py       float64 // where they're drawn: sitting, it moves a whole terminal cell at a time
	face         float64 // +1 to the right
	doing        int
	left, age    float64 // seconds of that to go, and gone
	off          float64 // when it leaves after the clap, 0 if it isn't going
	home         float64 // when it comes in to land
	to           float64 // where
	dx, dy, lag  float64 // its place in the flock
	beat         float64 // of its wings
	calm         float64 // seconds since it last flew
	hops         int     // sideways hops to go, to the left if negative
	hop          float64 // seconds to the next
	alone        bool    // it's only flitting to another place
}

type sparrowWire struct {
	on     bool
	half   float64 // how far the wire goes, either way
	sag    float64 // how far down it hangs in the middle
	right  float64 // how far to the right they may fly: the note window may be over the rest
	aloft  float64 // how high there's room to
	birds  []sparrow
	u, v   [wireNodes]float64 // how far down the wire is pushed along its length, and how fast it's going
	n      int
	salt   uint32
	clap   float64 // seconds since Enter's clap, 0 when they're all back
	breeze float64
	t      float64
	flit   float64
}

func (q *sparrowWire) rnd() float64 { q.n++; return hash01(q.n, q.salt) }

// begin seats the sparrows and lets them settle, so it opens on them already at it.
func (q *sparrowWire) begin(seed uint32) {
	if !q.on {
		q.settle(170, varyMix(seed, 9600))
	}
}

func (q *sparrowWire) settle(half float64, salt uint32) {
	*q = sparrowWire{on: true, half: half, sag: min(wireSag, float64(.085*half)), right: half, aloft: wireAloft, salt: salt}
	for _, x := range q.seats(max(2, min(int(2*half*wirePerch/(wireSnug+1)), 9))) {
		b := sparrow{x: x, face: 1, left: float64(3 * q.rnd()), beat: q.rnd(), calm: float64(20 * q.rnd())}
		if q.rnd() < .5 {
			b.face = -1
		}
		b.y = q.at(b.x)
		q.birds = append(q.birds, b)
	}
	for range 100 {
		q.step(wireStep, 0)
	}
}

// fit gives them room to fly, right of the middle and aloft high, and strings the wire afresh if the
// space is another width.
func (q *sparrowWire) fit(half, right, aloft float64) {
	if half = max(half, 30); half != q.half {
		q.settle(half, q.salt)
	}
	q.right = clampF(right, min(50-half, half), half) // (with hardly any room, they go behind it)
	q.aloft = clampF(aloft, 18, wireAloft)
}

// wirePlace is where the wire goes in the open space (lo..hi) and the chat's rows (top..bot, down to
// a terminal row): its middle, and how far to the right and up the flock has. Where the cards at the
// upper right cover most of the sky, the wire hangs lower and they fly below the cards.
func wirePlace(lo, hi, top, bot, cards, down float64) (cx, base, right, aloft float64) {
	cx = float64(2 * math.Round((lo+hi)/4))
	right, aloft = hi-cards-cx, wireAloft
	level := .55
	if right < .35*(hi-cx) {
		right, aloft, level = hi-cx, 20, .68
	}
	base = top + float64(down*math.Round((bot-top)*level/down))
	return cx, base, right, min(aloft, float64((base-top)*fineH/down)-26)
}

// advance moves them on by secs, the wire stirring while you type (typing: 0..1).
func (q *sparrowWire) advance(secs, typing float64, seed uint32) {
	q.begin(seed)
	n := max(1, int(math.Ceil(secs/wireStep-1e-9)))
	for range n {
		q.step(secs/float64(n), typing)
	}
}

// node is where along the wire x is, in its nodes.
func (q *sparrowWire) node(x float64) float64 {
	return float64(clampF((x/q.half+1)/2, 0, 1) * (wireNodes - 1))
}

// at is how far down the wire is at x.
func (q *sparrowWire) at(x float64) float64 {
	u := clampF(x/q.half, -1, 1)
	p := q.node(x)
	i := min(int(p), wireNodes-2)
	return float64(q.sag*(1-float64(u*u))) - float64(.23*q.sag*u) + lerpF(q.u[i], q.u[i+1], p-float64(i))
}

// knock pushes the wire at x.
func (q *sparrowWire) knock(x, by float64) {
	p := q.node(x)
	for i := 1; i < wireNodes-1; i++ {
		d := (float64(i) - p) / 3
		k := 1 + float64(d*d)
		q.v[i] += by / (k * k)
	}
}

// send is the clap: they all go within a moment, and each has somewhere in mind to come back to.
func (q *sparrowWire) send(seed uint32) {
	q.begin(seed)
	q.clap = 1e-3
	order := make([]int, len(q.birds))
	for i := range order {
		order[i] = i
	}
	for i := len(order) - 1; i > 0; i-- {
		j := int(q.rnd() * float64(i+1))
		order[i], order[j] = order[j], order[i]
	}
	seats := q.seats(len(order))
	for k, i := range order {
		b := &q.birds[i]
		b.off = .04 + float64(.34*q.rnd())
		b.home = wireLoop*.86 + float64(float64(k)*(.30+float64(.22*q.rnd())))
		b.to = seats[k]
		b.alone, b.hops = false, 0
		b.lag = float64(.3 * q.rnd())
		b.dx, b.dy = q.formation(order[:k])
	}
}

// seats is n places along the wire, some of them right beside each other, in a row from the left.
func (q *sparrowWire) seats(n int) []float64 {
	gaps, all := make([]float64, n+1), 0.0
	for i := range gaps {
		r := q.rnd()
		gaps[i] = float64(r * r * r) // (a few wide ones, and the rest close)
		all += gaps[i]
	}
	wide := float64(q.half * wirePerch)
	spare := max(0, float64(2*wide)-float64(wireSnug*float64(n-1)))
	at := make([]float64, n)
	x := -wide
	for i := range at {
		x += float64(spare * gaps[i] / all)
		at[i] = x + float64(wireSnug*float64(i))
	}
	return at
}

// place finds somewhere else for a sparrow at x, not far off and clear of those taken: as often as
// not right beside someone.
func (q *sparrowWire) place(taken []float64, x float64) float64 {
	gap := func(at float64) float64 {
		g := math.Inf(1)
		for _, o := range taken {
			g = min(g, math.Abs(o-at))
		}
		return g
	}
	wide := float64(q.half * wirePerch)
	for range 60 {
		at := float64(wide * (float64(2*q.rnd()) - 1))
		snug := len(taken) > 0 && q.rnd() < .6
		if snug {
			at = taken[int(q.rnd()*float64(len(taken)))] + math.Copysign(wireSnug, q.rnd()-.5)
		}
		if g := gap(at); math.Abs(at) <= wide && math.Abs(at-x) < 90 && g >= wireSnug-.5 && (snug || g >= wireSnug+8) {
			return at
		}
	}
	return x // it's full: back where it was
}

// seat is where a sparrow is sitting, or is going to.
func (b *sparrow) seat() float64 {
	if b.doing >= sparFlies {
		return b.to
	}
	return b.x
}

// formation is a place in the flock, clear of those of the birds before.
func (q *sparrowWire) formation(before []int) (dx, dy float64) {
	left, right := q.sky()
	room, wide, tall := -1.0, min(66, float64(.36*(right-left))), min(38, float64(1.3*q.aloft))
	for range 12 {
		x, y := float64(wide*(q.rnd()-.5)), float64(tall*(q.rnd()-.5))
		gap := math.Inf(1)
		for _, i := range before {
			gap = min(gap, math.Hypot(x-q.birds[i].dx, 1.4*(y-q.birds[i].dy)))
		}
		if gap > room {
			room, dx, dy = gap, x, y
		}
	}
	return dx, dy
}

// sky is how far to the left and right they fly, clear of the text on the left.
func (q *sparrowWire) sky() (left, right float64) { return 28 - q.half, q.right - 16 }

// flock is where the middle of the flock is, t seconds after the clap.
func (q *sparrowWire) flock(t float64) (x, y float64) {
	sn, cs := math.Sincos(2 * math.Pi * clampF(t/wireLoop, 0, 1.1))
	left, right := q.sky()
	flank := min(33, float64(.18*(right-left)))
	wide := min(88, q.half*.5, max(4, (right-left)/2-float64(1.2*flank)))
	lean := min(14, float64(.17*wide))
	x = clampF(float64(-.24*q.half), left+flank+wide-lean, max(left+flank+wide-lean, right-flank-wide-lean))
	return x + float64(wide*sn) + float64(lean*(1-cs)), 4 - float64(q.aloft*(1-cs))/2
}

func (q *sparrowWire) step(dt, typing float64) {
	q.t += dt
	q.breeze += float64((typing - q.breeze) * min(1, 2*dt))
	for range 2 { // the wire
		h := dt / 2
		var a [wireNodes]float64
		for i := 1; i < wireNodes-1; i++ {
			a[i] = float64(wirePerSec*wirePerSec*.25*(q.u[i-1]-float64(2*q.u[i])+q.u[i+1])) - float64(46*q.u[i]) - float64(1.5*q.v[i])
			x := float64(i) / (wireNodes - 1)
			a[i] += float64(60 * q.breeze * math.Sin(float64(q.t*5.1)+float64(x*7)) * math.Sin(math.Pi*x))
		}
		for i := 1; i < wireNodes-1; i++ {
			q.v[i] += float64(a[i] * h)
			q.u[i] += float64(q.v[i] * h)
		}
	}
	if q.clap > 0 {
		q.clap += dt
	}
	q.flit += float64(dt * typing * 1.1)
	if q.flit > 1 && q.clap == 0 {
		q.flit = 0
		if b := &q.birds[int(q.rnd()*float64(len(q.birds)))]; b.doing < sparFlies {
			taken := []float64{}
			for i := range q.birds {
				if o := &q.birds[i]; o != b {
					taken = append(taken, o.seat())
				}
			}
			b.to = q.place(taken, b.x)
			b.alone = true
			q.leave(b, math.Copysign(1, b.to-b.x))
		}
	}
	up := false
	for i := range q.birds {
		q.move(i, dt)
		up = up || q.birds[i].doing >= sparFlies || q.birds[i].off > 0
	}
	if !up {
		q.clap = 0
	}
}

// leave is b taking off, to the right or left.
func (q *sparrowWire) leave(b *sparrow, dir float64) {
	b.doing, b.age, b.off = sparFlies, 0, 0
	b.vx, b.vy = float64(dir*(18+float64(22*q.rnd()))), -62-float64(24*q.rnd())
	b.face = dir
	b.hops = 0
	q.knock(b.x, 30) // it pushes off
}

// move is a step of bird i's.
func (q *sparrowWire) move(i int, dt float64) {
	b := &q.birds[i]
	b.age += dt
	b.beat += dt
	switch b.doing {
	case sparFlies, sparLands:
		var tx, ty, wx, wy float64
		k, c := 11.0, 5.2
		at := q.clap - b.lag
		switch {
		case b.alone:
			tx, ty = b.to, q.at(b.to)-10
			if b.age < .3 {
				ty -= 14
			}
			if math.Abs(b.x-tx) < 5 && b.age > .3 {
				b.doing = sparLands
			}
			k, c = 16, 6.4
		case q.clap >= b.home:
			b.doing = sparLands
		default:
			tx, ty = q.flock(at)
			x2, y2 := q.flock(at + .1)
			wx, wy = float64((x2-tx)*10), float64((y2-ty)*10)
			left, right := q.sky()
			tx, ty = clampF(tx+b.dx, left, right), ty+b.dy
		}
		if b.doing == sparLands {
			tx, ty = b.to, q.at(b.to)
			if math.Abs(b.x-tx) > 7 {
				ty -= 13
			}
			k, c = 24, 8.4
			if math.Abs(b.x-tx) < 2.2 && b.y > ty-2.5 {
				q.knock(tx, 26+float64(.5*b.vy))
				b.x, b.y, b.vx, b.vy = tx, q.at(tx), 0, 0
				b.doing, b.age, b.left, b.calm = sparSits, 0, .5+q.rnd(), 0
				return
			}
		}
		b.vx += float64((float64(k*(tx-b.x)) - float64(c*(b.vx-wx))) * dt)
		b.vy += float64((float64(k*(ty-b.y)) - float64(c*(b.vy-wy))) * dt)
		if v := math.Hypot(b.vx, b.vy); v > 125 {
			b.vx, b.vy = b.vx*125/v, b.vy*125/v
		}
		b.x += float64(b.vx * dt)
		b.y += float64(b.vy * dt)
		if math.Abs(b.vx) > 9 {
			b.face = math.Copysign(1, b.vx)
		}
		b.px, b.py = math.Round(b.x), math.Round(b.y)
		return
	}
	if b.off > 0 && q.clap >= b.off {
		dir := math.Copysign(1, q.rnd()-.4)
		if math.Abs(b.x) > .5*q.half { // not out of the picture
			dir = -math.Copysign(1, b.x)
		}
		q.leave(b, dir)
		return
	}
	if b.off > 0 && b.doing != sparSits {
		b.doing = sparSits // it's all ears
	}
	b.calm += dt
	if b.hop -= dt; b.hops != 0 && b.hop <= 0 { // it shuffles along, a hop at a time
		d := math.Copysign(2, float64(b.hops))
		ok := math.Abs(b.x+d) < q.half*.78
		for j := range q.birds {
			if o := &q.birds[j]; j != i && math.Abs(o.seat()-b.x-d) < wireSnug-.5 && (o.seat()-b.x)*d > 0 {
				ok = false
			}
		}
		if !ok {
			b.hops = 0
		} else {
			b.x += d
			b.hops -= int(math.Copysign(1, d))
			b.hop = .16
			q.knock(b.x, 5)
		}
	}
	if b.left -= dt; b.left <= 0 && b.off == 0 && b.hops == 0 {
		near, nd := 0.0, math.Inf(1)
		for j := range q.birds {
			if o := &q.birds[j]; j != i && o.doing < sparFlies && math.Abs(o.x-b.x) < nd {
				near, nd = o.x-b.x, math.Abs(o.x-b.x)
			}
		}
		b.age = 0
		switch r := q.rnd(); {
		case r < .20:
			b.doing, b.left = sparSits, .8+float64(2*q.rnd())
			b.face = -b.face
		case r < .42:
			b.doing, b.left = sparFaces, 1.5+float64(3*q.rnd())
		case r < .56:
			b.doing, b.left = sparPreens, 1+float64(1.6*q.rnd())
		case r < .74 && b.calm > 6:
			b.doing, b.left = sparDozes, 4+float64(7*q.rnd())
		case r < .90 && nd > wireSnug+1.5 && nd < 60: // it squeezes up
			b.doing, b.left = sparSits, .6
			b.face = math.Copysign(1, near)
			b.hops = int((near - math.Copysign(wireSnug, near)) / 2)
			b.hops = max(-7, min(7, b.hops))
		default:
			b.doing, b.left = sparSits, 1+float64(2.5*q.rnd())
		}
	}
	b.y = q.at(b.x)
	if math.Abs(b.x-b.px) > 1.3 {
		b.px = float64(2 * math.Round(b.x/2))
	}
	if math.Abs(b.y+2-b.py) > 2.4 { // (a cell at a time, as they're drawn)
		b.py = float64(3 * math.Round((b.y+2)/3))
	}
}

func (b *sparrow) pose() *flatSprite {
	switch b.doing {
	case sparFaces:
		return &sparFront
	case sparDozes:
		return &sparSleep
	case sparPreens:
		if math.Mod(b.age, .5) < .36 {
			return &sparPreen
		}
	case sparFlies, sparLands:
		if b.doing == sparFlies && math.Mod(b.beat, .74) > .56 { // sparrows shut their wings between bursts
			return &sparGlide
		}
		if math.Mod(b.beat, .15) < .075 {
			return &sparUp
		}
		return &sparDown
	}
	return &sparSide
}

// air is how many are off the wire.
func (q *sparrowWire) air() (n int) {
	for i := range q.birds {
		if q.birds[i].doing >= sparFlies {
			n++
		}
	}
	return n
}

func (q *sparrowWire) readout() string {
	all, air := len(q.birds), q.air()
	switch {
	case all == 0:
		return "on the wire"
	case q.clap > 0 && q.clap < .7:
		return "clap!"
	case q.clap > 0 && air == all:
		return strconv.Itoa(air) + " in the air"
	case q.clap > 0:
		return strconv.Itoa(all-air) + " of " + strconv.Itoa(all) + " back"
	}
	return strconv.Itoa(all-air) + " on the wire"
}

// --- the dots version -------------------------------------------------------------------

var (
	toneWire    = shades(3, 0x3D3A3E, 0x8A8480)
	sparrowDots = dotHide{}.with("c", 0, shades(3, 0x7F4630, 0xC0754A)).with("ws", .1, shades(3, 0x958A7E, 0xF4EAD4)).with("mMtd", 0, shades(3, 0x5A4032, 0xAF855D)).with("kl", 0, shades(2, 0x3D3737, 0x504847))
)

// draw is the wire in dots, for the web gallery and for terminals without the finer blocks.
func (q *sparrowWire) draw(c *dotCanvas, an spaceAnchor, st ambientState) {
	drawBackdropStars(c, st.mix(1601), .0008)
	q.begin(st.seed)
	d := newDotField(c, an)
	lo, hi, top, bot := float64(d.lo), float64(d.hi), float64(d.top), float64(d.bot)
	cx, base, right, aloft := wirePlace(lo, hi, top, bot, an.cards, 4)
	q.fit((hi-lo)/2, right, aloft)
	down := func(y float64) int { return int(base + math.Floor(y*4/3)) }
	lit := func(x float64) float64 { return math.Exp(-x * x / (q.half * q.half * .5)) }
	for x := d.lo; x < d.hi; x++ {
		dx := float64(x) - cx
		d.put(x, down(q.at(dx)), inkMid, toneWire.at(.1+float64(.9*lit(dx))))
	}
	for _, flying := range [...]bool{false, true} {
		for i := range q.birds {
			if b := &q.birds[i]; b.doing >= sparFlies == flying {
				d.animal(b.pose(), int(cx+b.px), down(b.py), b.face < 0, &sparrowDots, .45+float64(.4*lit(b.px)))
			}
		}
	}
}
