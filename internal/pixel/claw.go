package pixel

import (
	"math"
	"slices"
	"strconv"
)

// /pixel claw: a claw machine alight on a dark street, full of soft toys, and a cat that sits
// watching it. Petals drift by, more of them as you type. Enter plays: the claw runs out over a toy,
// drops, closes and comes back, mostly with nothing, sometimes with the toy, which falls down the
// chute into the prize door. The toys are new each day.
//
// A play is settled when it starts (clawPlay); where everything is then only depends on how long ago
// that was.

const (
	clawSalt  = 0xC1A700
	clawHome  = 4   // where the claw waits: over the chute
	clawUp    = -39 // its top when it's wound in
	clawGrab  = -30 // and when it's round a toy
	clawOut   = 13.0
	clawBack  = 11.0  // pixels a second, with and against
	clawFallG = 110.0 // how fast a dropped toy picks up speed
	clawShow  = 2.4   // how long the machine makes a fuss of a win
	clawFill  = 45.0  // seconds after the last play until someone has filled it up again
)

// How a play ends.
const (
	clawMisses = iota // it closes on nothing much
	clawSlips         // it lifts the toy, and drops it
	clawWins
)

// clawPlay is one go: which of the three toys at the front, and how it ends.
type clawPlay struct {
	slot, end int
	slipAt    float64 // how far up it drops it, 0..1
}

// clawNow is a moment of a play.
type clawNow struct {
	x, y   int  // the claw, over a toy whose left edge is at x
	shut   bool // its prongs
	stage  int
	toyUp  int     // how far the toy in hand (or falling back) is above its place in the heap
	toyX   int     // and where
	holds  bool    // the toy isn't in the heap now
	chute  float64 // seconds since it was let go over the chute, 0 if it wasn't
	tumble int     // how far the toy behind has come down into the gap
	stick  int     // which way the stick leans
}

// The stages of a play, in order.
const (
	clawWaits = iota
	clawStarts
	clawGoes
	clawSettles
	clawDrops
	clawGrips
	clawLifts
	clawReturns
	clawLets
	clawOver
)

// clawSlots are the three places at the front of the heap.
var clawSlots = [3]int{8, 16, 24}

// times are when each stage of the play ends.
func (p clawPlay) times() (at [clawOver]float64) {
	far := float64(clawSlots[p.slot] - clawHome)
	at[clawStarts] = .45
	at[clawGoes] = at[clawStarts] + far/clawOut
	at[clawSettles] = at[clawGoes] + .5
	at[clawDrops] = at[clawSettles] + .7
	at[clawGrips] = at[clawDrops] + .45
	at[clawLifts] = at[clawGrips] + 1.1
	at[clawReturns] = at[clawLifts] + .3 + far/clawBack
	at[clawLets] = at[clawReturns] + .5
	if p.end == clawWins {
		at[clawLets] += .6 + clawShow
	}
	return at
}

// length is how long the play takes, in seconds.
func (p clawPlay) length() float64 { return p.times()[clawLets] }

// now is the play t seconds in.
func (p clawPlay) now(t float64) clawNow {
	at := p.times()
	s := clawStarts
	for s < clawOver && t >= at[s] {
		s++
	}
	slot := clawSlots[p.slot]
	n := clawNow{x: slot, y: clawUp, stage: s, toyX: slot, stick: 0}
	if s >= clawOver {
		n.stage, n.x = clawWaits, clawHome
		return n
	}
	in := t - at[s-1] // how long this stage has been going
	cell := func(x float64) int { return int(math.Floor(x/2)) * 2 }
	reach := float64(clawGrab - clawUp)
	switch s {
	case clawStarts:
		n.x = clawHome
	case clawGoes:
		n.x, n.stick = min(clawHome+cell(float64(in*clawOut)), slot), 1
	case clawDrops:
		n.y = clawUp + int(math.Floor(float64(reach*in/.7)/3))*3
	case clawGrips:
		n.y, n.shut = clawGrab, in > .15
	case clawLifts:
		up := int(math.Floor(float64(reach*in/1.1)/3)) * 3
		n.y, n.shut = clawGrab-up, true
		switch {
		case p.end == clawWins:
			n.holds, n.toyUp = true, up
		case p.end == clawSlips:
			n.lose(up, in, 1.1*p.slipAt, reach)
		case in < .22: // it stirs, and that's all
			n.holds, n.toyUp = true, 1
		}
	case clawReturns:
		n.x = max(slot-cell(float64(max(0, in-.3)*clawBack)), clawHome)
		n.shut, n.stick = true, -1
		if in < .3 {
			n.stick = 0
		}
		if p.end == clawWins {
			n.holds, n.toyUp, n.toyX = true, clawGrab-clawUp, n.x
		}
	case clawLets:
		n.x = clawHome
		if p.end == clawWins {
			n.holds, n.chute = true, max(in, 1e-3)
		}
	}
	if p.end == clawWins && s >= clawReturns { // what was behind it tumbles forward
		n.tumble = min(6, int(float64(clawFallG*(t-at[clawLifts])*(t-at[clawLifts])/2)))
	}
	return n
}

// lose is a toy that slipped after lag seconds of the lift, in seconds into it.
func (n *clawNow) lose(up int, in, lag, reach float64) {
	if in < lag {
		n.holds, n.toyUp = true, up
		return
	}
	from := float64(math.Floor(float64(reach*lag/1.1)/3) * 3)
	if left := from - float64(clawFallG*(in-lag)*(in-lag)/2); left > 0 {
		n.holds, n.toyUp = true, int(math.Ceil(left))
	}
}

// clawGame is the machine: what's in it, and the play that's on.
type clawGame struct {
	laid       bool
	day, stock int
	salt       uint32
	front      [3]int // the toys, from 1, 0 where there's none
	back       [3]int // behind them
	prize      int    // in the door
	on         bool
	again      bool // another coin is in already
	play       clawPlay
	t          float64 // seconds into the play, or since the last one
	plays, won int
	dry        int // plays since the last win
}

// begin fills the machine, if it's empty or it's a new day.
func (g *clawGame) begin(seed uint32, day int) {
	if g.laid && (g.day == day || g.on) {
		return
	}
	if !g.laid {
		*g = clawGame{laid: true, salt: varyMix(seed, clawSalt)}
	}
	g.day, g.stock = day, 0
	g.front, g.back = [3]int{}, [3]int{}
	g.fill()
}

// fill puts a toy wherever there isn't one: the day's, in another order each time.
func (g *clawGame) fill() {
	var kinds [len(clawToys)]int
	for i := range kinds {
		kinds[i] = i + 1
	}
	if n := g.day*64 + g.stock; n != 0 {
		for i := len(kinds) - 1; i > 0; i-- {
			j := int(hash01(n*8+i, clawSalt+5) * float64(i+1))
			kinds[i], kinds[j] = kinds[j], kinds[i]
		}
	}
	g.stock++
	k := 0
	for _, place := range [...]*int{&g.front[0], &g.front[1], &g.front[2], &g.back[1], &g.back[2]} {
		if *place > 0 {
			continue
		}
		for slices.Contains(g.front[:], kinds[k]) || slices.Contains(g.back[:], kinds[k]) {
			k++
		}
		*place = kinds[k]
	}
}

// send is a coin: the play starts, or comes next if one is on.
func (g *clawGame) send(seed uint32, day int) {
	g.begin(seed, day)
	if g.on {
		g.again = true
		return
	}
	g.start()
}

// clawOdds is how often a play wins, by how many have lost since the last that did.
var clawOdds = [...]float64{.12, .22, .34, .5, .7, 1}

func (g *clawGame) start() {
	if g.front == [3]int{} {
		g.fill()
	}
	g.plays++
	rnd := func(i int) float64 { return hash01(g.plays*8+i, g.salt) }
	g.play = clawPlay{slot: int(rnd(0) * 3), slipAt: .4 + float64(.5*rnd(2))}
	for g.front[g.play.slot] == 0 {
		g.play.slot = (g.play.slot + 1) % 3
	}
	switch {
	case rnd(1) < clawOdds[min(g.dry, len(clawOdds)-1)]:
		g.play.end = clawWins
	case rnd(3) < .55:
		g.play.end = clawSlips
	}
	g.on, g.again, g.t, g.prize = true, false, 0, 0
}

// finish settles the play.
func (g *clawGame) finish() {
	g.on, g.t = false, g.t-g.play.length()
	g.dry++
	if s := g.play.slot; g.play.end == clawWins {
		g.won++
		g.dry = 0
		g.prize = g.front[s]
		g.front[s], g.back[s] = g.back[s], 0
	}
}

func (g *clawGame) advance(secs float64, seed uint32, day int) {
	g.begin(seed, day)
	g.t += secs
	if g.on && g.t >= g.play.length() {
		g.finish()
		if g.again {
			g.start()
		}
	}
	if !g.on && g.t > clawFill && g.front[0]*g.back[1]*g.back[2] == 0 {
		g.fill()
	}
}

// now is the claw at this moment.
func (g *clawGame) now() clawNow {
	if !g.on {
		return clawNow{x: clawHome, y: clawUp}
	}
	return g.play.now(g.t)
}

// prizeIn is the toy in the prize door, if there's one, and how long it has been there.
func (g *clawGame) prizeIn() (toy int, secs float64) {
	if g.on && g.play.end == clawWins {
		if secs = g.now().chute - .9; secs > 0 {
			return g.front[g.play.slot], secs
		}
		return 0, 0
	}
	return g.prize, g.t + clawShow
}

// clawToy is a soft toy: its name and its picture.
type clawToy struct {
	name string
	rows []string
}

// clawToys, each 8×9; its second row of cells holds its face.
var clawToys = [...]clawToy{
	{"a bear", []string{"bb....bb", "bbbbbbbb", "bbbbbbbb", "bebbbbeb", "bbbllbbb", "bbbllbbb", "bbllllbb", "BbllllbB", "BBbbbbBB"}},
	{"a rabbit", []string{".ww..ww.", ".ww..ww.", ".ww..ww.", "wwwwwwww", "wewwwwew", "wwwppwww", "wwwwwwww", "WwwwwwwW", "WWwwwwWW"}},
	{"a frog", []string{"gggGGggg", "gggGGggg", "gggggggg", "geggggeg", "gggggggg", "gGGGGGGg", "gggggggg", "GggggggG", "GGggggGG"}},
	{"an octopus", []string{"..rrrr..", ".rrrrrr.", "rrrrrrrr", "rerrrrer", "rrrrrrrr", "rrrRRrrr", "rrrrrrrr", "RrRrRrRr", "R.R..R.R"}},
	{"a penguin", []string{"..nnnn..", ".nnnnnn.", "nnnnnnnn", "nwwwwwwn", "nwewwewn", "nwwwwwwn", "nwwoowwn", "nwwwwwwn", "Nwwwwwwn"}},
	{"a chick", []string{"...yy...", ".yyyyyy.", "yyyyyyyy", "yeyyyyey", "yyyooyyy", "yyyyyyyy", "yyyyyyyy", "YyyyyyyY", "YYyyyyYY"}},
}

func (g *clawGame) readout() string {
	toy, secs := g.prizeIn()
	n := g.now()
	switch {
	case n.stage != clawWaits && toy > 0 || n.stage == clawWaits && toy > 0 && g.t < 4 && secs > 0:
		return clawToys[toy-1].name + "!"
	case n.stage >= clawStarts && n.stage <= clawSettles:
		return "here it goes"
	case n.stage == clawDrops || n.stage == clawGrips:
		return "down…"
	case n.stage == clawLifts && n.holds:
		return "got it?"
	case n.stage >= clawLifts && g.play.end == clawWins:
		return "don't let go…"
	case n.stage >= clawLifts && g.play.end == clawSlips:
		return "so close"
	case n.stage >= clawLifts:
		return "missed"
	case g.plays == 0:
		return "one coin a go"
	case g.plays == 1:
		return "1 play · " + strconv.Itoa(g.won) + " won"
	}
	return strconv.Itoa(g.plays) + " plays · " + strconv.Itoa(g.won) + " won"
}

// --- the cat ----------------------------------------------------------------------------

// clawCat is how the cat sits just now.
type clawCat struct {
	look int // how far its head is turned to the left, in pixels
	ears int // 0 up, 1 and 2 one or the other flicks, 3 both down
	tail int // one of three ways
	hop  int // off the ground
}

// cat is what the cat is doing, t seconds into the night: it follows the claw, is sorry when a toy
// slips, and hops when one comes down. Otherwise an ear or its tail flicks now and then.
func (g *clawGame) cat(t float64) (c clawCat) {
	now := g.now()
	beat := math.Floor(t / 5)
	in, rnd := t-float64(beat*5), func(k int) float64 { return hash01(int(beat)*8+k, clawSalt+9) }
	if rnd(0) < .5 && math.Abs(in-1-float64(2*rnd(1))) < .12 {
		c.ears = 1 + int(2*rnd(2))
	}
	if at := in - .4 - float64(2*rnd(4)); rnd(3) < .65 && at > 0 && at < 1.5 {
		c.tail = [...]int{1, 2, 2, 1, 0, 1, 2, 1}[int(at/.19)%8]
	}
	if rnd(5) < .3 && in > 1.5 {
		c.look = 2
	}
	if now.stage == clawWaits {
		return c
	}
	c.look = 0
	if now.x < 14 {
		c.look = 2
	}
	if now.stage >= clawDrops && now.stage <= clawLifts { // it can hardly bear it
		c.ears, c.tail = 0, [...]int{0, 1, 2, 1}[int(g.t/.16)%4]
	}
	if g.play.end == clawSlips && now.stage >= clawLifts && !now.holds {
		c.ears, c.tail = 3, 0
	}
	if _, secs := g.prizeIn(); g.play.end == clawWins && secs > 0 && secs < 1.3 {
		c.ears, c.hop = 0, max(0, iround(float64(5*sinOf(float64(math.Mod(secs, .44)*math.Pi/.44)))))
	}
	return c
}

// --- the dots version -------------------------------------------------------------------

func (g *clawGame) draw(c *dotCanvas, an spaceAnchor, st ambientState) {
	if d := newDotField(c, an); d.bot-d.top < nightLeast*4/3 {
		return
	}
	g.begin(st.seed, st.day)
	k, r, n := dotNight(c, an, st, false, clawFit)
	g.paint(k, r, st)
	n.flush()
	p := newPen(c, an)
	v := vendLayout{x0: r.x, x1: r.x + clawWide - vendSide, y0: (r.y - clawTall) * 4 / 3, y1: r.y*4/3 - 3, lx: float64(r.x + 16), ly: float64((r.y - 30) * 4 / 3)}
	v.drawFall(p, st, weatherBlossom, vendTime(st))
}
