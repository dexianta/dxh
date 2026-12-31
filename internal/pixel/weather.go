package pixel

import "math"

// Weather: /pixel rain and /pixel snow, in dots alone. A low camera looks out over open ground,
// and every drop and flake is somewhere in the air between. How far off it is stays with it for
// good, and that one number, its nearness, sets the rest, as perspective would: how big it is,
// how fast it goes by, how long a streak it leaves, and where on the ground it lands. So the
// depth is in the motion and the crowding (most of the air is far away), not in the colours.

// weatherView is the room the weather has: the sky from top, and the ground from the horizon to
// the window's last row of dots.
type weatherView struct{ w, top, horizon, floor float64 }

func weatherOf(c *dotCanvas, an spaceAnchor) (v weatherView, ok bool) {
	v = weatherView{w: float64(c.w), top: math.Ceil(an.chatTop), floor: math.Floor(math.Min(an.chatBottom, float64(c.h))) - 1}
	v.horizon = v.floor - clampF((v.floor-v.top)*.14, 3, 46)
	return v, c.w > 0 && v.floor > v.top+8
}

// ground is the row where something that near meets the ground: 1 is the window's bottom edge.
func (v weatherView) ground(near float64) float64 {
	return v.horizon + float64((v.floor-v.horizon)*near)
}

// nearness deals out distances: u is 0 to 1, evenly. There's more air in view the farther you
// look, so most of them come out far (1/3) and only a few right up close.
func nearness(u, closest float64) float64 {
	const farthest = 3.2
	a := 1 / closest
	return 1 / math.Sqrt(float64(a*a)+float64(u*(farthest*farthest-float64(a*a))))
}

// deal spreads the i-th of a scene's drops or flakes evenly over two things at once, each 0 to 1,
// so a small window gets its fair share of both (Roberts's R2 sequence, from a start of its own).
func deal(i int, salt uint32) (a, b float64) {
	_, a = math.Modf(hash01(0, salt) + float64(float64(i)*.7548776662466927))
	_, b = math.Modf(hash01(1, salt) + float64(float64(i)*.5698402909980532))
	return a, b
}

// easedVel is the throttle without each keystroke's jolt.
func (s ambientState) easedVel() float64 {
	if s.eased {
		return s.velEase
	}
	return s.vel
}

// easedEnergy is energy likewise.
func (s ambientState) easedEnergy() float64 { return smoothstep(0, MaxVel*.85, s.easedVel()) }

// ---------------------------------------------------------------------------------------
// /pixel rain: a drizzle at rest, a downpour typing hard, lightning on Enter.

const (
	rainIdle   = 6.  // dots a 2 mm drop at the front falls in a tick, at rest
	rainPush   = 2.6 // and how many more for each unit of throttle
	splashLife = 46. // how long a splash lasts, on the rain's clock (rainFall)
)

// rainFall is the rain's clock: how far a 2 mm drop at the front has fallen, in dots.
func rainFall(st ambientState) float64 {
	return float64(st.drift*(rainIdle/warpIdleDrift)) + float64(st.pos*rainPush)
}

// rainPace is how much of that passes in a tick.
func rainPace(st ambientState) float64 { return rainIdle + float64(st.easedVel()*rainPush) }

// rainLean is the wind: how far a 2 mm drop is blown sideways for each dot it falls. It sways
// gently, and picks up the harder you type.
func rainLean(st ambientState) float64 {
	calm := .13
	if st.seed != 0 {
		calm += float64(.04 * (1 + st.vary(925, 0)))
	}
	sway := float64(.035 * math.Sin(math.Mod(st.drift*.24, 2*math.Pi)))
	return calm + float64((.40-calm)*st.easedEnergy()) + sway
}

// rainIntensity is how hard it rains now: a drizzle at rest, a downpour typing hard.
func rainIntensity(st ambientState) float64 { return .13 + float64(.87*st.easedEnergy()) }

// raindrop is one drop: its tip (x, y), or how far below its landing row (land) it would be by
// now if it hadn't splashed.
type raindrop struct {
	x, y, land float64
	near       float64 // how near (weatherView)
	size       float64 // 0 a drizzle drop, 0.7 mm across, to 1, 5 mm
	speed      float64 // dots fallen for each unit of the rain's clock
	lean       float64 // its slant: dots sideways for each dot down
	rank       float64 // it falls when it rains at least this hard
}

// rainDrop is drop i now. Bigger drops fall faster (Atlas's fit to the drops Gunn and Kinzer
// timed), so the wind slants them less; and heavier rain has more big ones in it (as in
// Marshall and Palmer's counts): those that only fall when it's heavy tend to be bigger.
func rainDrop(i int, st ambientState, v weatherView) raindrop {
	rank, far := deal(i, st.mix(921))
	d := raindrop{rank: rank, near: nearness(far, 1.5)}
	mm := math.Min(5, .7-float64((.25+float64(.9*d.rank))*math.Log(1-float64(.98*hash01(i, st.mix(928))))))
	d.size = (mm - .7) / 4.3
	falls := (9.65 - float64(10.3*math.Exp(-.6*mm))) / 6.55 // a 2 mm drop's 6.5 m/s is 1
	d.speed = d.near * falls
	d.land = v.ground(d.near)
	from := v.top - 12
	span := d.land - from + float64(splashLife*d.speed)
	way := float64(hash01(i, st.mix(923))*span) + float64(rainFall(st)*d.speed)
	turn := math.Floor(way / span)
	d.y = from + way - float64(turn*span)
	// The wind moves it as far as it has blown since: a gust turns the drops where they are.
	d.x = wrapModF(float64(hash01(i+int(turn)*7919, st.mix(924))*v.w)+float64(st.wind*d.near), v.w)
	d.lean = rainLean(st) / falls
	return d
}

// rainShows reports whether the drop is falling: it's raining hard enough for it, here. Heavy
// rain comes in curtains, which fall and blow along with the drops in them.
func rainShows(d raindrop, st ambientState, w float64) bool {
	const mean = .4 // a middling drop's nearness
	x := wrapModF(d.x-float64(st.wind*mean), 4096*w) * .011
	y := (d.y - wrapModF(rainFall(st)*mean, 1<<20)) * .005
	curtain := noise2(x, y, st.mix(926)) - .5
	return d.rank <= rainIntensity(st)*(1+float64(curtain*(.5+float64(.7*st.easedEnergy()))))
}

func drawRainField(c *dotCanvas, an spaceAnchor, st ambientState) {
	v, ok := weatherOf(c, an)
	if !ok {
		return
	}
	drawWetGround(c, v, st)
	b := boltFor(v, an, st)
	b.draw(c, v)
	pace := rainPace(st)
	n := int(math.Min(1500, v.w*(v.floor-v.top)/125))
	for pass := range 2 { // the splashes, then the rain in front of them
		for i := range n {
			d := rainDrop(i, st, v)
			lit := b.lights(d.x)
			if !rainShows(d, st, v.w) {
				// The flash catches the rain too fine to see: a dot for each, standing still.
				if pass == 1 && lit > .05 && d.y < math.Min(d.land, v.floor) && hash01(i, st.mix(941)) < float64(.7*lit) {
					c.use(matRain)
					c.dotIn(v, d.x, d.y, inkMid)
				}
				continue
			}
			switch {
			case pass == 0 && d.y >= d.land && d.near <= 1:
				d.splash(c, v, lit)
			case pass == 1 && d.y < d.land:
				d.streak(c, v, float64(pace*d.speed), lit)
			}
		}
	}
}

// dotIn lights the dot at (x, y) if it's in the weather's room.
func (c *dotCanvas) dotIn(v weatherView, x, y float64, ink uint8) {
	if y >= v.top-.5 && y <= v.floor+.4 {
		c.set(roundInt(x), roundInt(y), ink)
	}
}

// streak is the drop falling, as the eye takes it in: about as long as it falls in a tick and a
// half, and brighter towards its tip.
func (d raindrop) streak(c *dotCanvas, v weatherView, moved, lit float64) {
	long := .6 + float64(1.4*moved)
	bright := float64(d.near*(.75+float64(.6*d.size))) + float64(.5*lit)
	body, tip := rainShade(bright), rainShade(bright*1.35)
	n := max(1, iround(long))
	for k := n; k >= 0; k-- {
		up := float64(k)
		s := body
		switch f := up / float64(n); {
		case f < .3:
			s = tip
		case f > .7 && bright > .5:
			s = rainShade(bright * .6)
		}
		c.use(s.mat)
		c.dotIn(v, d.x-float64(up*d.lean), d.y-up, s.ink)
	}
}

type dotShade struct {
	mat pixelMat
	ink uint8
}

// rainShade is how the rain is drawn that bright.
func rainShade(bright float64) dotShade {
	switch {
	case bright < .42:
		return dotShade{matRainFar, inkFar}
	case bright < .72:
		return dotShade{matRainMid, inkMid}
	case bright < 1.25:
		return dotShade{matRain, inkNear}
	}
	return dotShade{matSplash, inkNear}
}

// splash is where the drop landed: a crown thrown up, a jet back out of the middle, and a ring
// spreading over the water, all in proportion to the drop, and as flat as the ground is there.
func (d raindrop) splash(c *dotCanvas, v weatherView, lit float64) {
	past := d.y - d.land
	q := past / float64(splashLife*d.speed) // 0 it lands … 1 it's over
	x := d.x - float64(past*d.lean)         // a splash doesn't blow away
	size := d.near * (.55 + d.size)

	reach := 15 * size
	for ring := range 2 {
		r := float64(reach * (q - float64(.28*float64(ring))))
		if r < 1 || ring == 1 && size < .5 {
			continue
		}
		s := rainShade(float64(d.near*1.25*(1.1-q)) + float64(.4*lit))
		c.use(s.mat)
		flat := .34 * d.near
		if r*flat < .75 { // edge on: only its ends show
			for _, side := range [2]float64{-1, 1} {
				c.dotIn(v, x+float64(side*r), d.land, s.ink)
				if r > 2 {
					c.dotIn(v, x+float64(side*(r-1)), d.land, s.ink)
				}
			}
			continue
		}
		step := 1 / r
		if q > .62 { // thinning out
			step *= 2
		}
		for a := 0.; a < 2*math.Pi; a += step {
			c.dotIn(v, x+float64(r*math.Cos(a)), d.land+float64(r*flat*math.Sin(a)), s.ink)
		}
	}

	// The crown and the jet are water thrown up: they rise and drop back.
	up := 9 * size
	s := rainShade(float64(d.near*1.5) + lit)
	c.use(s.mat)
	if t := q / .26; t < 1 {
		arc := 4 * t * (1 - t)
		drops := 2
		if size > .6 {
			drops = 4
		}
		for k := range drops {
			side := float64(2*k-drops+1) / float64(drops-1) // -1 … 1
			c.dotIn(v, x+float64(side*size*(1.5+float64(5.5*t))), d.land-float64(up*arc*(1-float64(.35*math.Abs(side)))), s.ink)
		}
		if t < .5 {
			c.dotIn(v, x, d.land, s.ink)
		}
	} else if t := (q - .22) / .3; t < 1 && size > .45 {
		c.dotIn(v, x, d.land-float64(up*1.1*4*t*(1-t)), s.ink)
	}
}

// drawWetGround is the sky's light on the wet ground: short level glints, closer together and
// shorter the farther off, that come and go slowly as the water stirs.
func drawWetGround(c *dotCanvas, v weatherView, st ambientState) {
	salt := st.mix(927)
	c.use(matRainFar)
	for i := range int(v.w * .16) {
		near := nearness(hash01(i, salt), 1)
		x, y := hash01(i, salt+1)*v.w, v.ground(near)
		stir := math.Sin(math.Mod(float64(st.drift*(.5+hash01(i, salt+2)))+float64(7*hash01(i, salt+3)), 2*math.Pi))
		long := near * (2 + float64(9*hash01(i, salt+4)))
		for k := range int(long * (.55 + float64(.45*stir))) {
			c.dotIn(v, x+float64(k), y, inkFar)
		}
	}
}

// ---------------------------------------------------------------------------------------
// Lightning.

type boltPoint struct{ x, y float64 }

// bolt is Enter's lightning: far off, from the clouds to the ground at the horizon.
type bolt struct {
	main     []boltPoint
	branches [][]boltPoint
	t        float64 // ticks since Enter
	power    float64 // how brightly it lights the rain: 0 none
	reach    float64 // how far its light carries
	salt     uint32
}

// boltFor is the lightning now. A channel feels its way down with its branches, the return
// stroke lights them all, and then a second stroke takes the channel alone, as real ones do.
func boltFor(v weatherView, an spaceAnchor, st ambientState) *bolt {
	b := &bolt{t: st.eventClock()}
	if st.event <= 0 || b.t >= 10 {
		return nil
	}
	b.reach = v.w * .3
	switch {
	case b.t < 1:
	case b.t < 2.2:
		b.power = 1
	case b.t < 3.2:
		b.power = .3
	case b.t < 4.4:
		b.power = .8
	case b.t < 7:
		b.power = .3 * (7 - b.t) / 2.6
	}
	b.salt = st.mix(932) ^ uint32(int(st.eventPos))*2654435761
	lo, hi := math.Max(v.w*.04, an.cx-an.r), math.Min(v.w*.96, an.cx+an.r)
	x0 := lo + float64((hi-lo)*(.15+float64(.7*hash01(1, b.salt))))
	x1 := clampF(x0+float64((hash01(2, b.salt)-.5)*(hi-lo)*.35), lo, hi)
	b.main = boltPath(boltPoint{x0, v.top}, boltPoint{x1, v.ground(.2)}, .26, b.salt+3)
	lean := 1.
	if x1 < x0 {
		lean = -1
	}
	for k := 4; k < len(b.main)-6; k++ {
		if hash01(k, b.salt+4) > .2 {
			continue
		}
		p := b.main[k]
		side := lean
		if hash01(k, b.salt+5) < .35 {
			side = -side
		}
		long := (v.horizon - p.y) * (.14 + float64(.36*hash01(k, b.salt+6)))
		tip := boltPoint{p.x + float64(side*long*(.45+float64(.5*hash01(k, b.salt+7)))), p.y + float64(long*.85)}
		br := boltPath(p, tip, .3, b.salt+8+uint32(k))
		b.branches = append(b.branches, br)
		if m := len(br) / 2; long > 30 && m > 0 {
			q := br[m]
			b.branches = append(b.branches, boltPath(q, boltPoint{q.x + float64(side*long*.05), q.y + float64(long*.4)}, .3, b.salt+90+uint32(k)))
		}
	}
	return b
}

// boltPath is a jagged way from p to q: each half bent aside in turn, down to a few dots.
func boltPath(p, q boltPoint, rough float64, salt uint32) []boltPoint {
	pts := []boltPoint{p, q}
	for level := 0; math.Hypot(pts[1].x-pts[0].x, pts[1].y-pts[0].y) > 9 && level < 8; level++ {
		next := make([]boltPoint, 0, 2*len(pts))
		for i := 0; i+1 < len(pts); i++ {
			a, z := pts[i], pts[i+1]
			dx, dy := z.x-a.x, z.y-a.y
			off := rough * (hash01(level*977+i, salt) - .5) * 1.7
			next = append(next, a, boltPoint{(a.x+z.x)/2 - float64(dy*off), (a.y+z.y)/2 + float64(dx*off*.5)})
		}
		pts = append(next, pts[len(pts)-1])
	}
	return pts
}

// lights is how brightly the lightning lights what's at x: 0 not at all.
func (b *bolt) lights(x float64) float64 {
	if b == nil || b.power <= 0 {
		return 0
	}
	return b.power * math.Exp(-math.Abs(x-b.main[len(b.main)/2].x)/b.reach)
}

func (b *bolt) draw(c *dotCanvas, v weatherView) {
	if b == nil {
		return
	}
	c.use(matLightning)
	foot := b.main[len(b.main)-1]
	trace := func(pts []boltPoint, ink uint8, wide int, every int, until float64) {
		k := 0
		for i := 0; i+1 < len(pts); i++ {
			p, q := pts[i], pts[i+1]
			n := max(1, iround(math.Max(math.Abs(q.x-p.x), math.Abs(q.y-p.y))))
			for j := range n {
				f := float64(j) / float64(n)
				x, y := p.x+float64((q.x-p.x)*f), p.y+float64((q.y-p.y)*f)
				k++
				if y > until || every > 1 && k%every >= every/2 {
					continue
				}
				for d := range wide {
					c.dotIn(v, x+float64(d), y, ink)
				}
			}
		}
	}
	main, branch, wide, every := inkNear, inkNone, 1, 1
	until := foot.y
	switch {
	case b.t < 1: // feeling its way down
		until = v.top + float64((foot.y-v.top)*b.t)
		main, branch = inkMid, inkMid
	case b.t < 2.2:
		main, branch, wide = inkLight, inkNear, 2
	case b.t < 3.2:
		branch = inkFar
	case b.t < 4.4:
		main, wide = inkLight, 2
	case b.t < 6:
	case b.t < 8:
		main = inkMid
	default: // it breaks into beads as it cools
		main, every = inkFar, 8
	}
	if branch != inkNone {
		for _, br := range b.branches {
			dots := 1
			if branch != inkNear {
				dots = 4
			}
			trace(br, branch, 1, dots, until)
		}
	}
	trace(b.main, main, wide, every, until)
	if b.power <= 0 {
		return
	}
	// The wet ground gives it back upside down, broken up by the rain.
	for y := foot.y + 1; y <= v.floor; y++ {
		row := int(y - foot.y)
		if hash01(row, b.salt+30) > .35+float64(.5*b.power) {
			continue
		}
		at := foot.x
		for _, p := range b.main {
			if p.y >= foot.y-(y-foot.y) {
				at = p.x
				break
			}
		}
		near := (y - v.horizon) / (v.floor - v.horizon)
		x := at + float64((hash01(row, b.salt+31)-.5)*10*near)
		for k := range 1 + int(float64(6*near*hash01(row, b.salt+32))) {
			c.dotIn(v, x+float64(k), y, main)
		}
	}
}

// ---------------------------------------------------------------------------------------
// /pixel snow: flakes sinking through slow air at rest, a blizzard typing hard, and Enter sends
// a gust across. The drifts on the ground grow the longer it snows.

const (
	snowIdle  = 2.  // dots a flake at the front sinks in a tick, at rest
	snowPush  = .5  // and how many more for each unit of throttle: not many
	snowBlow  = 5.  // how far the wind carries it in a tick, for each: a blizzard is wind
	snowGusts = 18. // ticks the gust takes to cross
	snowSwirl = 1. / 95
)

// snowWind is the way the wind blows: 1 right, -1 left.
func snowWind(st ambientState) float64 {
	if st.seed != 0 && st.chance(969, 0, .5) {
		return -1
	}
	return 1
}

// snowBlown is how far the wind has carried a flake at the front, and how far it does in a tick.
// At rest it's a breeze that comes and goes and turns about.
func snowBlown(st ambientState) (at, pace float64) {
	turn := float64(st.vary(968, 0) * math.Pi)
	a, b := math.Mod(float64(st.drift*.5)+turn, 2*math.Pi), math.Mod(float64(st.drift*.21)+1.1+float64(turn*1.7), 2*math.Pi)
	dir := snowWind(st)
	at = dir * (float64(26*math.Sin(a)) + float64(46*math.Sin(b)) + float64(st.pos*snowBlow))
	pace = dir * (float64((float64(26*.5*math.Cos(a))+float64(46*.21*math.Cos(b)))*warpIdleDrift) + float64(st.easedVel()*snowBlow))
	return at, pace
}

// snowGust is Enter's gust: a roll of wind that lifts and throws the flakes as it passes.
type snowGust struct{ x, y, long, tall, throw, lift, dir, power float64 }

func snowGustFor(v weatherView, an spaceAnchor, st ambientState) (g snowGust) {
	if st.event <= 0 {
		return g
	}
	k, h := st.eventKey(), v.horizon-v.top
	phase := st.eventClock() / snowGusts
	r := math.Min(an.r*(1+float64(.15*st.vary(978, k))), math.Max(v.w*.3, h*1.2))
	g = snowGust{dir: snowWind(st), power: math.Sin(phase * math.Pi)}
	g.x = an.cx + float64(.2*an.r*st.vary(976, k)) + float64(g.dir*r*(float64(2.2*phase)-1.1))
	g.y = v.top + float64(h*(.55+float64(.25*st.vary(977, k))))
	g.long, g.tall = math.Max(24, r*.42), math.Max(16, h*(.3+float64(.08*st.vary(979, k))))
	g.throw, g.lift = g.long*.3, g.tall*(.22+float64(.06*st.vary(980, k)))
	return g
}

// push is how far the gust has moved what's at (x, y), near the front.
func (g *snowGust) push(v weatherView, x, y float64) (dx, dy float64) {
	if g.power <= 0 {
		return 0, 0
	}
	off := x - g.x
	off -= float64(v.w * math.Round(off/v.w)) // the window's sides join up
	a, b := off/g.long, (y-g.y)/g.tall
	if float64(a*a)+float64(b*b) > 6 {
		return 0, 0
	}
	in := g.power * math.Exp(-(float64(a*a) + float64(b*b)))
	return g.dir * g.throw * in, -g.lift * in
}

// drift is one of the two snowdrifts, the far one first.
type drift struct {
	near, rise, wave, deep float64
	salt                   uint32
}

func driftsFor(v weatherView, st ambientState) (ds [2]drift) {
	deep := math.Min(7, float64(st.drift*.01)+float64(st.pos*.004)) // the readout's depth: a dot is 2 cm
	band := (v.floor - v.horizon) / 46
	for i := range ds {
		near := [2]float64{.42, 1}[i]
		ds[i] = drift{near: near, rise: (8 + float64(24*near)) * band, wave: .0075 / near * (1 + float64(.3*st.vary(75, i))), deep: deep * near, salt: st.mix(71) + uint32(i*31)}
	}
	return ds
}

// top is the drift's surface at x.
func (d *drift) top(v weatherView, x float64) float64 {
	u := float64((x - float64(v.w*.5)) * d.wave)
	return v.ground(d.near) - 1 - d.deep - float64(d.rise*(float64(.75*noise1(u, d.salt))+float64(.25*noise1(float64(u*2.7)+9, d.salt+1))))
}

// snowClumps are the flakes near enough to have a shape, by size: real ones close up are clumps
// of crystals, no two alike.
var snowClumps = [4][][][2]int{
	{{{0, 0}, {1, 0}}, {{0, 0}, {0, 1}}, {{0, 0}, {1, 1}}, {{1, 0}, {0, 1}}},
	{{{0, 0}, {1, 0}, {0, 1}}, {{0, 0}, {1, 0}, {1, 1}}, {{1, 0}, {0, 1}, {1, 1}}, {{0, 0}, {1, 0}, {0, 1}, {1, 1}}},
	{
		{{1, 0}, {0, 1}, {1, 1}, {2, 1}, {1, 2}, {2, 2}},
		{{0, 0}, {1, 0}, {0, 1}, {1, 1}, {2, 1}, {1, 2}},
		{{1, 0}, {2, 0}, {0, 1}, {1, 1}, {2, 1}, {0, 2}, {1, 2}},
		{{0, 0}, {1, 0}, {1, 1}, {2, 1}, {0, 2}, {1, 2}},
	},
	{
		{{1, 0}, {2, 0}, {0, 1}, {1, 1}, {2, 1}, {3, 1}, {0, 2}, {1, 2}, {2, 2}, {1, 3}, {2, 3}, {3, 3}},
		{{0, 0}, {1, 0}, {3, 0}, {0, 1}, {1, 1}, {2, 1}, {1, 2}, {2, 2}, {3, 2}, {1, 3}, {2, 3}},
		{{2, 0}, {0, 1}, {1, 1}, {2, 1}, {3, 1}, {1, 2}, {2, 2}, {3, 2}, {0, 3}, {1, 3}, {2, 3}},
	},
}

// snowAir is everything about the air the flakes are in, for one frame.
type snowAir struct {
	st            ambientState
	v             weatherView
	gust          snowGust
	fell, sinks   float64 // how far a flake at the front has sunk, and how far it does in a tick
	blown, blows  float64 // the same for the wind
	energy, stir  float64
	swirls, deals uint32
}

func snowAirFor(v weatherView, an spaceAnchor, st ambientState) *snowAir {
	a := &snowAir{st: st, v: v, gust: snowGustFor(v, an, st), energy: st.easedEnergy(), swirls: st.mix(985), deals: st.mix(971)}
	a.fell = float64(st.drift*(snowIdle/warpIdleDrift)) + float64(st.pos*snowPush)
	a.sinks = snowIdle + float64(st.easedVel()*snowPush)
	a.blown, a.blows = snowBlown(st)
	a.stir = wrapModF(st.drift*.12, 4096)
	return a
}

// snowflake is one flake: where it is, how near, how fast it sinks, and which side it shows.
type snowflake struct {
	x, y, near, speed, face float64
	rank                    float64 // it falls when the snow is at least this thick
	turn                    int     // which of its falls this is
}

func (a *snowAir) flake(i int) (f snowflake) {
	st, v := a.st, a.v
	rank, far := deal(i, a.deals)
	f.rank, f.near = rank, nearness(far, 2.2)
	f.speed = f.near * (.85 + float64(.3*hash01(i, st.mix(975)))) // they all sink at about 1 m/s
	from := v.top - 24
	span := v.ground(math.Max(f.near, .42)) + 24 - from
	way := float64(hash01(i, st.mix(972))*span) + float64(a.fell*f.speed)
	turn := math.Floor(way / span)
	f.turn = int(turn)
	y := from + way - float64(turn*span)
	x := wrapModF(float64(hash01(i+f.turn*7919, st.mix(973))*v.w)+float64(a.blown*f.near), v.w)

	// The air rolls about slowly, and flakes in the same roll go with it together. (It follows
	// the edges of the hills in the noise, so it never bunches them up.)
	roll, dx, dy := 9+float64(5*a.energy), 0., 0.
	for k, big := range [2]float64{1, 2.4} {
		rolls := max(2, roundInt(v.w*snowSwirl/big)) // across the window, whose sides join up
		p, q := float64(x*float64(rolls)/v.w)+a.stir, float64(y*snowSwirl/big)-float64(a.stir*.6)
		at := func(p, q float64) float64 { return roundNoise(p, q, rolls, a.swirls+uint32(k)) }
		const e = .05
		dx += float64((at(p, q+e) - at(p, q-e)) / (2 * e) * roll * big)
		dy -= float64((at(p+e, q) - at(p-e, q)) / (2 * e) * roll * big * .6)
	}
	// Each rocks from side to side as it sinks, too.
	rock := math.Mod(a.fell*f.speed*(.12+float64(.1*hash01(i, st.mix(982)))), 2*math.Pi) + float64(2*math.Pi*hash01(i, st.mix(974)))
	x += float64(dx*f.near) + float64((.6+float64(1.3*f.near))*math.Sin(rock))
	y += float64(dy * f.near)
	px, py := a.gust.push(v, x, y)
	f.x, f.y = wrapModF(x+float64(px*f.near), v.w), y+float64(py*f.near)
	// It tumbles: a new side to us every so often.
	f.face = hash01(i+int(math.Floor(way/34))*131, st.mix(984))
	return f
}

func drawSnowField(c *dotCanvas, an spaceAnchor, st ambientState) {
	v, ok := weatherOf(c, an)
	if !ok {
		return
	}
	a := snowAirFor(v, an, st)
	ds := driftsFor(v, st)
	ds[0].draw(c, v, &ds[1])
	ds[1].draw(c, v, nil)
	drawSpindrift(c, a, &ds)
	n := int(math.Min(1150, v.w*(v.floor-v.top)/95))
	for i := range n {
		f := a.flake(i)
		if f.rank > .5+float64(.5*a.energy) {
			continue
		}
		lands := v.floor
		if f.near < 1.1 { // (nearer ones fall in front of the drifts)
			lands = ds[min(1, int(f.near/.6))].top(v, f.x)
		}
		if f.y <= lands && f.y >= v.top-.5 {
			f.draw(c, a)
		}
	}
}

func (f snowflake) draw(c *dotCanvas, a *snowAir) {
	mat, ink := matSnowFar, inkFar
	switch {
	case f.near > .7:
		mat, ink = matSnow, inkNear
	case f.near > .42:
		mat, ink = matSnowMid, inkMid
	}
	// In a wind it's a streak, as far as it goes in most of a tick.
	mx, my := float64(a.blows*f.near*.8), float64(a.sinks*f.speed*.8)
	if math.Abs(mx) > my*.8 {
		c.use(matSnowFar)
		if f.near > .7 {
			c.use(matSnowMid)
		}
		long := math.Hypot(mx, my)
		for k := 1.; k <= long; k++ {
			c.dotIn(a.v, f.x-float64(mx*k/long), f.y-float64(my*k/long), inkFar)
		}
	}
	c.use(mat)
	size := -1
	for _, near := range [4]float64{.5, .7, 1, 1.5} {
		if f.near > near {
			size++
		}
	}
	if size < 0 {
		c.dotIn(a.v, f.x, f.y, ink)
		return
	}
	shapes := snowClumps[size]
	for _, p := range shapes[int(f.face*float64(len(shapes)))] {
		c.dotIn(a.v, math.Round(f.x)+float64(p[0]), math.Round(f.y)+float64(p[1]), ink)
	}
}

// draw is the drift: a bright crest, and the light going out of the snow down its near side,
// further down where it turns towards the light, which comes from the left. The drift in front,
// if there's one, hides what's behind it.
func (d *drift) draw(c *dotCanvas, v weatherView, front *drift) {
	mat, ink := matSnowPile, inkMid
	if d.near < .9 {
		mat, ink = matSnowFar, inkFar
	}
	c.use(mat)
	for x := range int(v.w) {
		top := roundInt(d.top(v, float64(x)))
		up := (d.top(v, float64(x-9)) - d.top(v, float64(x+9))) / 18      // the slope: rising to the right faces the light
		step := (1 + float64(1.8*d.near)) * (1 + clampF(up*7, -.65, 1.2)) // rows for the light to halve in, or so
		end := int(v.floor)
		if front != nil {
			end = min(end, roundInt(front.top(v, float64(x)))-2)
		}
		if top <= end {
			c.set(x, top, ink)
		}
		for y := top + 1; y <= end; y++ {
			light := .62 * math.Exp(-.6*float64(y-top-1)/step)
			if light < .04 {
				break
			}
			if evenNoise(x, y) < light {
				c.set(x, y, ink)
			}
		}
	}
}

// evenNoise is a number from 0 to 1 for each dot, spread so that any share of them lies about as
// evenly as it can, with no lattice showing (Jimenez's interleaved gradient noise).
func evenNoise(x, y int) float64 {
	_, a := math.Modf(float64(float64(x)*.06711056) + float64(float64(y)*.00583715))
	_, b := math.Modf(52.9829189 * a)
	return b
}

// roundNoise is noise2 that comes round again every n in x.
func roundNoise(x, y float64, n int, salt uint32) float64 {
	xi, yi := math.Floor(x), math.Floor(y)
	h := func(i, j int) float64 { return hash01(wrapMod(int(xi)+i, n)*73856093^(int(yi)+j)*19349663, salt) }
	ease := func(t float64) float64 { return t * t * (3 - float64(2*t)) }
	sx, sy := ease(x-xi), ease(y-yi)
	a := h(0, 0) + float64((h(1, 0)-h(0, 0))*sx)
	b := h(0, 1) + float64((h(1, 1)-h(0, 1))*sx)
	return a + float64((b-a)*sy)
}

// drawSpindrift is the loose snow the wind drags along the drifts, hopping as it goes.
func drawSpindrift(c *dotCanvas, a *snowAir, ds *[2]drift) {
	v, st, g := a.v, a.st, &a.gust
	dir := snowWind(st)
	salt := st.mix(983)
	for i := range int(math.Min(260, v.w*.45)) {
		d := &ds[i%2]
		x := wrapModF(float64(hash01(i, salt)*v.w)+float64(dir*st.pos*snowBlow*d.near*(.8+float64(.5*hash01(i, salt+1)))), v.w)
		push := a.energy
		if q := (x - g.x) / g.long; g.power > 0 && q*q < 4 {
			push = math.Max(push, g.power*math.Exp(-q*q))
		}
		if hash01(i, salt+2) > push*.9 {
			continue
		}
		hop := math.Abs(math.Sin(float64(st.pos*(.25+float64(.2*hash01(i, salt+3)))) + float64(9*hash01(i, salt+4))))
		up := 1 + float64(d.near*push*(2+float64(12*hash01(i, salt+5)*hash01(i, salt+6)))*hop)
		c.use(matSnowMid)
		for k := range 2 + int(float64(4*push*d.near)) {
			tx := x - float64(dir*float64(k))
			c.dotIn(v, tx, d.top(v, tx)-up, inkFar)
		}
	}
}
