package pixel

import (
	"math"
	"strconv"
)

// /pixel diner: a corner diner late at night, after Edward Hopper's Nighthawks. A man sits alone, a
// couple across from him, and behind the counter a man in white pours the coffee. Enter asks him for
// one: he fills the pot at the urn, brings it over, and it steams for a while. Typing brings a car
// round the corner now and then, its headlights sliding across the glass.
//
// A round of coffee is settled when it starts; where he is then only depends on how long ago that was.

const (
	dinerSalt  = 0xD14E00
	dinerWalks = 16.0 // pixels a second, or more if it's far
	dinerSteam = 13.0 // seconds a cup steams
	dinerBeam  = 4.4  // seconds a car's lights take to cross
)

// dinerPlan is where everything is, in pixels from the corner of the glass. The room is as high and
// as empty as it is in the painting, where there's more window over the man's hat than there is man:
// in a smaller window the people are smaller too, and in the narrowest the couple isn't in tonight.
type dinerPlan struct {
	at      int // how far the corner is from the left end: the pavement goes round it
	w, tall int
	front   *dinerFront
	back    int // where the yellow back wall begins
	post    int // how wide the pillar before it is
	tip     int // the near end of the counter
	alone   int // the man on his own, his back to us
	man     int // the couple, -1 if they aren't in
	woman   int
	his     int    // that man's cup, which nobody fills: -1 for none
	cups    [2]int // the lone man's, and hers
	stand   int    // where he stands when there's nothing to do: an arm's length from the urn
	urns    []int
	door    int // to the kitchen, -1 for none
	bars    []int
	stools  []int
	napkins int // a box of them, and a spare cup: -1 for none
	spare   int
}

var (
	dinerLarge = dinerPlan{at: 24, w: 176, tall: 80, front: &dinerHigh, back: 130, post: 8, tip: 44, alone: 55, man: 94, woman: 104, his: 102, cups: [2]int{66, 112}, stand: 126,
		urns: []int{140, 148}, door: 160, bars: []int{14, 150}, stools: []int{76, 92, 108, 124, 140, 160}, napkins: 144, spare: 158}
	dinerMiddle = dinerPlan{at: 14, w: 126, tall: 77, front: &dinerHigh, back: 90, post: 8, tip: 28, alone: 37, man: 60, woman: 70, his: 68, cups: [2]int{48, 78}, stand: 84,
		urns: []int{96, 104}, door: 112, bars: []int{14, 102}, stools: []int{54, 68, 82, 94, 110}, napkins: 98, spare: 110}
	dinerWide = dinerPlan{at: 10, w: 106, tall: 54, front: &dinerLow, back: 78, post: 6, tip: 26, alone: 34, man: 54, woman: 62, his: -1, cups: [2]int{42, 70}, stand: 76,
		urns: []int{84, 90}, door: 98, bars: []int{10, 94}, stools: []int{46, 56, 66, 76, 86, 98}, napkins: -1, spare: -1}
	dinerNarrow = dinerPlan{at: 4, w: 78, tall: 52, front: &dinerLow, back: 58, post: 6, tip: 14, alone: 20, man: 36, woman: 44, his: -1, cups: [2]int{28, 52}, stand: 56,
		urns: []int{64}, door: 70, bars: []int{10}, stools: []int{34, 44, 54, 64}, napkins: -1, spare: -1}
	dinerSmall = dinerPlan{at: 2, w: 60, tall: 51, front: &dinerLow, back: 38, post: 6, tip: 14, alone: 20, man: -1, woman: -1, his: -1, cups: [2]int{28, 28}, stand: 38,
		urns: []int{46}, door: 52, bars: []int{10}, stools: []int{34, 44}, napkins: -1, spare: -1}
)

// planDiner is the one there's room for. (Of the low ones it goes by the width alone: a taller input
// box mustn't send the couple home.)
func planDiner(room, band float64) *dinerPlan {
	high := band >= 90
	switch {
	case high && room >= 204:
		return &dinerLarge
	case high && room >= 142:
		return &dinerMiddle
	case room >= 118:
		return &dinerWide
	case room >= 83:
		return &dinerNarrow
	}
	return &dinerSmall
}

func dinerFit(room, band float64) (w, tall int) {
	p := planDiner(room, band)
	return p.at + p.w, p.tall
}

// dinerOf is the one that's w wide.
func dinerOf(w int) *dinerPlan {
	for _, p := range [...]*dinerPlan{&dinerLarge, &dinerMiddle, &dinerWide, &dinerNarrow} {
		if p.at+p.w == w {
			return p
		}
	}
	return &dinerSmall
}

// What the man in white is doing.
const (
	dinerBends = iota // to something under the counter
	dinerStands
	dinerWipes
	dinerFills
	dinerPours
	dinerCarries
)

// dinerNight is who's had coffee, and the traffic.
type dinerNight struct {
	on, again bool
	cup       int
	t         float64 // seconds into the round, or since the last one
	poured    int
	hot       [2]float64 // seconds each cup will go on steaming
	n         int
	salt      uint32
	car       float64 // seconds since a car came round the corner, 0 for none
	next      float64 // seconds until one does
	left      bool    // it turns the other way
}

func (q *dinerNight) rnd() float64 { q.n++; return hash01(q.n, q.salt) }

func (q *dinerNight) begin(seed uint32) {
	if q.salt == 0 {
		*q = dinerNight{salt: varyMix(seed, dinerSalt) | 1, t: 60, next: 20}
	}
}

// send asks for a coffee, or for another after this one.
func (q *dinerNight) send(seed uint32) {
	q.begin(seed)
	if q.on {
		q.again = true
		return
	}
	q.start()
}

func (q *dinerNight) start() {
	q.on, q.again, q.t = true, false, 0
	q.cup = q.poured % 2
}

// dinerWalk is how long it takes him to get to each cup.
var dinerWalk = [2]float64{1.8, .25}

// dinerRound are the times, in seconds, at which each part of a round ends.
type dinerRound struct{ up, filled, there, poured, leaves, back float64 }

// round is the one that's on. (It takes as long in the smaller places, or a change of window would
// upset it.)
func (q *dinerNight) round() (r dinerRound) {
	walk := dinerWalk[q.cup]
	r.up = .35
	r.filled = r.up + 1.3
	r.there = r.filled + walk
	r.poured = r.there + 1.9
	r.leaves = r.poured + .5
	r.back = r.leaves + walk + .4
	return r
}

// advance moves the night on by secs. Typing (0..1) brings more cars.
func (q *dinerNight) advance(secs, typing float64, seed uint32) {
	q.begin(seed)
	q.t += secs
	for i := range q.hot {
		q.hot[i] = max(0, q.hot[i]-secs)
	}
	if q.on {
		r := q.round()
		if was := q.t - secs; was < r.poured-1 && q.t >= r.poured-1 {
			q.hot[q.cup] = dinerSteam
			q.poured++
		}
		if q.t >= r.back {
			q.on, q.t = false, q.t-r.back
			if q.again {
				q.start()
			}
		}
	}
	if q.car > 0 {
		if q.car += secs; q.car > dinerBeam {
			q.car = 0
			q.next = 24 + float64(30*q.rnd())
			q.left = q.rnd() < .4
		}
	} else if q.next -= float64(secs * (1 + float64(4*typing))); q.next <= 0 {
		q.car = 1e-3
	}
}

// server is the man in white at this moment: where his left shoulder is, what he's doing, and which
// of two ways his arm is as he wipes. t is the time of night, in seconds.
func (q *dinerNight) server(p *dinerPlan, t float64) (x, doing, arm int) {
	if !q.on {
		switch beat := int(math.Floor(t / 9)); {
		case q.t < 2.5:
			return p.stand, dinerStands, 0
		case hash01(beat, dinerSalt+1) < .5 || q.t < 9:
			return p.stand, dinerBends, 0
		case hash01(beat, dinerSalt+2) < .6:
			return p.stand, dinerWipes, int(math.Floor(t/.34)) & 1
		}
		return p.stand, dinerStands, 0
	}
	r, to := q.round(), p.cups[q.cup]+p.front.cast.reach
	pace := math.Max(dinerWalks, float64(max(p.stand-to, to-p.stand))/dinerWalk[q.cup])
	step := func(from, to int, secs float64) int {
		d := int(float64(secs*pace)) / 2 * 2
		if to < from {
			return max(to, from-d)
		}
		return min(to, from+d)
	}
	switch {
	case q.t < r.up:
		return p.stand, dinerStands, 0
	case q.t < r.filled:
		return p.stand, dinerFills, 0
	case q.t < r.there:
		return step(p.stand, to, q.t-r.filled), dinerCarries, 0
	case q.t < r.poured:
		return to, dinerPours, 0
	case q.t < r.leaves:
		return to, dinerCarries, 0
	}
	if x = step(to, p.stand, q.t-r.leaves); x == p.stand {
		return x, dinerStands, 0
	}
	return x, dinerCarries, 0
}

// sips is whether whoever has cup i is drinking from it: not while it's too hot, or being filled.
func (q *dinerNight) sips(i int, t float64) bool {
	beat := math.Floor((t + float64(float64(i)*5)) / 11)
	in := t + float64(float64(i)*5) - float64(beat*11)
	return !q.on && q.t > 3 && q.hot[i] < dinerSteam-7 && in > 4 && in < 5.8 && hash01(int(beat)*2+i, dinerSalt+3) < .45
}

// beam is how brightly a passing car's headlights light the front at x, whose middle is mid: they
// turn at a steady rate, so they cross it slowly in the middle and fast at the ends.
func (q *dinerNight) beam(x, mid float64) float64 {
	if q.car <= 0 {
		return 0
	}
	sn, cs := mbSinCos(float64(2.34 * (q.car/dinerBeam - .5)))
	if q.left {
		sn = -sn
	}
	off := (x - mid - float64(44*sn/cs)) / (9 / cs)
	return float64(mbExp(float64(-off*off)) * min(1, float64(2.6*cs)-.9))
}

func (q *dinerNight) readout() string {
	switch {
	case q.on && q.hot[q.cup] < dinerSteam-3:
		return "one coffee"
	case q.on:
		return "there you go"
	case q.car > 0:
		return "a car goes by"
	case q.poured == 0:
		return "open late"
	case q.poured == 1:
		return "1 coffee"
	}
	return strconv.Itoa(q.poured) + " coffees"
}

// --- the dots version -------------------------------------------------------------------

func (q *dinerNight) draw(c *dotCanvas, an spaceAnchor, st ambientState) {
	if d := newDotField(c, an); d.bot-d.top < nightLeast*4/3 {
		return
	}
	q.begin(st.seed)
	k, r, n := dotNight(c, an, st, true, dinerFit)
	q.paint(k, r, st)
	n.flush()
}
