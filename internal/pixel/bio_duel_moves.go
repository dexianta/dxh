package pixel

import "math"

// The duel's moves. Each is a beat of the exchange — one fighter attacks, the other answers —
// written as keyframes for both bodies at phases of the beat (0 … 1). A beat starts from
// wherever the two stand (the first key is replaced by the pose they are in) and ends in the
// guards, so beats chain into combinations. Phases ease smoothly, strikes snap. Positions are
// for homes 28 units apart (duelGap); the blocks are placed where the blows land.

type duelKind uint8

const (
	duelIai      duelKind = iota // samurai: draws and cuts in one motion, rising; the monk sways back
	duelKesa                     // samurai: a diagonal cut from overhead; the monk's crossed forearms take it
	duelTsuki                    // samurai: a thrust; the monk's forearm sweeps it aside
	duelKiriage                  // samurai: a rising cut; the monk's low forearm stops it
	duelPunch                    // monk: a lead straight; the samurai turns it aside with the blade (uke-nagashi)
	duelPunch2                   // monk: the rear hand follows; the samurai turns it aside again
	duelKick                     // monk: a front kick; the samurai steps back out of reach
	duelHighKick                 // monk: a high kick; the samurai ducks under it
	duelClash                    // Enter: blade meets iron, a beat of stillness, and they part
	duelKinds
)

// duelGap is the distance between the fighters' homes in an exchange (figure units); resting
// they each step back duelBack.
const (
	duelGap  = 28.0
	duelBack = 5.0
)

type duelKey struct {
	at   float64 // phase
	snap bool    // a strike: arrives fast and settles, rather than easing in and out
	s, m duelPose
}

type duelMoveDef struct {
	keys     []duelKey
	contact  float64 // phase blade meets iron (sparks), 0 for none
	strength float64 // how many sparks (0 … 1)
	samurai  bool    // the samurai attacks
	dur      float64 // ticks at an easy pace
}

var duelMoves = duelBuildMoves()

func duelBuildMoves() [duelKinds]duelMoveDef {
	var d [duelKinds]duelMoveDef
	sg, mg := samGuard(), monkGuard()

	// Iai: from the ready crouch the hand draws forward as the far hand pulls the scabbard
	// back; the blade clears and sweeps up through the front in one cut, one-handed. The monk
	// sways back out of its arc.
	{
		s1 := samReady()
		s1.sheath, s1.saya, s1.lean = 0.45, math.Pi+0.18, 0.16
		s1.hip.x += 1.5
		s1.footF.x += 3
		s2 := s1
		s2.sheath, s2.saya = 0, math.Pi+0.1
		s2.grip, s2.blade = dv(12.9, 2.0), math.Pi+0.1
		s2.hip.x += 1.5
		s2.footF.x += 2.5
		s3 := s2
		s3.grip, s3.blade, s3.reach = dv(11.5, 5), 2*math.Pi-1.1, 0.75
		s4 := s3
		s4.grip, s4.blade, s4.reach, s4.lean = dv(9.5, 14), 2*math.Pi+0.75, 1, 0.1
		s5 := sg
		s5.grip, s5.blade, s5.two = dv(6, 9), 2*math.Pi+1.1, 1
		s5.saya = math.Pi + 0.4
		s6 := sg
		s6.blade += 2 * math.Pi
		m2 := mg
		m3 := mg.shift(-2.5)
		m3.lean, m3.handF, m3.handB = -0.3, dv(4.5, 15), dv(2.5, 12.5)
		m3.footF.x -= 1.5
		m4 := m3
		m4.lean = -0.18
		d[duelIai] = duelMoveDef{samurai: true, dur: 9, keys: []duelKey{
			{0, false, samReady(), mg},
			{0.24, false, s1, m2},
			{0.36, true, s2, m2},
			{0.46, true, s3, m3},
			{0.56, true, s4, m3},
			{0.78, false, s5, m4},
			{1, false, s6, mg},
		}}
	}
	// Kesa-giri: up to jōdan, then down on a diagonal into the monk's crossed forearms.
	{
		s1 := sg
		s1.grip, s1.blade, s1.lean = dv(2.5, 17.5), 2.3, -0.04
		s1.hip.x -= 1
		s2 := sg.shift(4)
		s2.footF.x += 4.5
		s2.footB.x -= 2.5
		s2.grip, s2.blade, s2.lean = dv(8.5, 16.5), -0.12, 0.18
		s3 := s2
		s3.grip, s3.blade = dv(8.5, 15.5), -0.2
		m1 := mg
		m1.handF, m1.handB = dv(6.5, 20.5), dv(5.5, 19.5)
		m2 := mg.shift(-0.5)
		m2.footF.x += 1
		m2.handF, m2.handB, m2.lean = dv(6.2, 19.3), dv(5.6, 18.4), -0.04
		m3 := m2
		m3.lean = 0.02
		d[duelKesa] = duelMoveDef{samurai: true, dur: 8, contact: 0.5, strength: 1, keys: []duelKey{
			{0, false, sg, mg},
			{0.32, false, s1, m1},
			{0.5, true, s2, m2},
			{0.64, false, s3, m3},
			{1, false, sg, mg},
		}}
	}
	// Tsuki: a lunge, the point straight in; the monk sways and sweeps it aside.
	{
		s1 := sg
		s1.grip, s1.blade = dv(4.5, 5.5), 0.14
		s1.hip.x -= 1
		s2 := sg.shift(6)
		s2.footF.x += 5.5
		s2.footB.x -= 3
		s2.grip, s2.blade, s2.lean = dv(11, 9.5), 0.06, 0.24
		s3 := s2
		s3.blade, s3.grip = 0.4, dv(10, 10.5)
		m1 := mg
		m2 := mg.shift(-1)
		m2.footF.x += 0.5
		m2.handF, m2.lean = dv(7.8, 10.5), -0.15
		m3 := m2
		m3.handF = dv(8.5, 15.5)
		d[duelTsuki] = duelMoveDef{samurai: true, dur: 7.5, contact: 0.48, strength: 0.6, keys: []duelKey{
			{0, false, sg, mg},
			{0.3, false, s1, m1},
			{0.48, true, s2, m2},
			{0.62, false, s3, m3},
			{1, false, sg, mg},
		}}
	}
	// Kiri-age: the point drops low and the cut rises from below, met by a low forearm.
	{
		s1 := sg
		s1.grip, s1.blade = dv(5, 1), -0.95
		s1.hip.x -= 0.5
		s2 := sg.shift(5)
		s2.footF.x += 4.5
		s2.footB.x -= 3
		s2.grip, s2.blade, s2.lean = dv(8, 5.5), 0.18, 0.16
		s3 := s2
		s3.grip, s3.blade = dv(8, 9), 0.9
		m2 := mg.shift(-0.5)
		m2.handF, m2.handB, m2.lean = dv(8.5, 5.5), dv(5, 12), 0.06
		m3 := m2
		m3.handF = dv(7.5, 9)
		d[duelKiriage] = duelMoveDef{samurai: true, dur: 7.5, contact: 0.48, strength: 0.7, keys: []duelKey{
			{0, false, sg, mg},
			{0.28, false, s1, mg},
			{0.48, true, s2, m2},
			{0.62, false, s3, m3},
			{1, false, sg, mg},
		}}
	}
	// A lead straight: the samurai raises the blade on a slant and the fist glances off it.
	{
		m1 := mg
		m1.handF, m1.lean = dv(4.5, 13), 0.02
		m1.hip.x -= 1
		m2 := mg.shift(5.5)
		m2.footF.x += 4.5
		m2.footB.x -= 3
		m2.handF, m2.handB, m2.lean = dv(13.5, 15.2), dv(3.5, 12), 0.24
		m3 := mg.shift(3)
		m3.footF.x += 3
		m3.footB.x -= 3
		m3.handF, m3.lean = dv(10, 14), 0.15
		s1 := sg
		s1.grip, s1.blade = dv(5.5, 9), 1.5
		s2 := sg.shift(-0.5)
		s2.footB.x -= 2.5
		s2.footF.x += 1.5
		s2.grip, s2.blade, s2.lean = dv(5.5, 8.5), 1.12, -0.04
		s3 := s2
		s3.grip, s3.blade = dv(4.5, 9.5), 1.7
		d[duelPunch] = duelMoveDef{samurai: false, dur: 7, contact: 0.46, strength: 0.4, keys: []duelKey{
			{0, false, sg, mg},
			{0.28, false, s1, m1},
			{0.46, true, s2, m2},
			{0.6, false, s3, m3},
			{1, false, sg, mg},
		}}
		// The rear hand follows.
		m4 := mg.shift(5)
		m4.footF.x += 4
		m4.footB.x -= 2
		m4.handB, m4.handF, m4.lean = dv(13.2, 14.6), dv(4.5, 13), 0.3
		s4 := s2
		s4.grip, s4.blade = dv(5.8, 9.2), 1.0
		s5 := s4
		s5.grip, s5.blade = dv(4.5, 10), 1.6
		d[duelPunch2] = duelMoveDef{samurai: false, dur: 6.5, contact: 0.44, strength: 0.4, keys: []duelKey{
			{0, false, sg, mg},
			{0.26, false, s1, m1},
			{0.44, true, s4, m4},
			{0.6, false, s5, m3},
			{1, false, sg, mg},
		}}
	}
	// A front kick, chambered and driven out; the samurai steps back out of reach.
	{
		m1 := mg
		m1.hip, m1.lean = dv(0.5, 19), -0.06
		m1.footF = dv(6.5, 9)
		m2 := mg
		m2.hip, m2.lean = dv(2, 19.2), -0.26
		m2.footF = dv(17.5, 12.5)
		m2.handF, m2.handB = dv(5, 15), dv(2.5, 12)
		m3 := m1
		m3.footF = dv(7.5, 8)
		s1 := sg
		s1.footB.x -= 3.5
		s1.hip.x -= 1.2
		s2 := sg.shift(-4.5)
		s2.blade, s2.lean = 0.95, -0.1
		s3 := sg.shift(-2.5)
		d[duelKick] = duelMoveDef{samurai: false, dur: 8, keys: []duelKey{
			{0, false, sg, mg},
			{0.3, false, s1, m1},
			{0.48, true, s2, m2},
			{0.66, false, s3, m3},
			{1, false, sg, mg},
		}}
	}
	// A high kick, the body leaning away; the samurai ducks under it.
	{
		m1 := mg
		m1.hip, m1.lean = dv(0.5, 19), -0.22
		m1.footF = dv(5, 12.5)
		m2 := mg
		m2.hip, m2.lean = dv(1.5, 19.5), -0.55
		m2.footF = dv(17.5, 23)
		m2.handF, m2.handB = dv(3, 13), dv(0.5, 10.5)
		m3 := m1
		m3.footF = dv(6.5, 10)
		s1 := sg
		s1.hip.x -= 1
		s2 := sg.shift(-3.5)
		s2.footB.x -= 1.5
		s2.hip.y, s2.lean = 15.5, 0.34
		s2.grip, s2.blade = dv(5, 4), 0.3
		d[duelHighKick] = duelMoveDef{samurai: false, dur: 8.5, keys: []duelKey{
			{0, false, sg, mg},
			{0.3, false, s1, m1},
			{0.5, true, s2, m2},
			{0.68, false, s2, m3},
			{1, false, sg, mg},
		}}
	}
	// The clash: a lunging horizontal cut — drawn from the scabbard if need be — into the
	// monk's raised forearm; they hold, then spring back to their guards.
	{
		s1 := sg.shift(3.5)
		s1.footF.x += 5.5
		s1.footB.x -= 3
		s1.grip, s1.blade, s1.two, s1.lean = dv(10.5, 13), 0, 0, 0.2
		s1.saya = math.Pi + 0.15
		s2 := s1
		s2.grip = dv(10.4, 12.8)
		s3 := sg.shift(-1)
		m1 := mg
		m1.footB.x -= 2
		m1.handF, m1.handB, m1.lean = dv(6.8, 16.5), dv(3.5, 12.5), 0.0
		m2 := m1
		m2.lean = -0.02
		m3 := mg.shift(-1)
		d[duelClash] = duelMoveDef{samurai: true, dur: 15, contact: 0.07, strength: 1, keys: []duelKey{
			{0, false, sg, mg},
			{0.07, true, s1, m1},
			{0.52, false, s2, m2},
			{0.66, true, s3, m3},
			{1, false, sg, mg},
		}}
	}
	return d
}

// duelNear is angle a turned by whole turns to within half a turn of b.
func duelNear(a, b float64) float64 {
	return a - float64(2*math.Pi*math.Round((a-b)/(2*math.Pi)))
}

// duelEase is a key's arrival curve: a strike snaps in fast and settles; anything else eases in
// and out.
func duelEase(t float64, snap bool) float64 {
	if snap {
		u := 1 - t
		return 1 - float64(float64(u*u)*u)
	}
	return smoothstep(0, 1, t)
}

// duelLift raises a foot that travels between keys in a small arc, so steps read as steps.
func duelLift(a, b duelVec, e float64) float64 {
	dx := math.Abs(b.x - a.x)
	if dx < 0.8 {
		return 0
	}
	return float64(math.Min(2.6, float64(0.38*dx)) * math.Sin(float64(math.Pi*e)))
}

func duelStep(a, b duelPose, e float64) duelPose {
	p := a.lerp(b, e)
	p.footF.y += duelLift(a.footF, b.footF, e)
	p.footB.y += duelLift(a.footB, b.footB, e)
	return p
}

// duelKeysAt interpolates a key list at phase p, from poses fromS, fromM in place of the first
// key.
func duelKeysAt(keys []duelKey, p float64, fromS, fromM duelPose) (s, m duelPose) {
	if p <= 0 {
		return fromS, fromM
	}
	for i := 1; i < len(keys); i++ {
		if p < keys[i].at || i == len(keys)-1 {
			a, b := keys[i-1], keys[i]
			as, am := a.s, a.m
			if i == 1 {
				as, am = fromS, fromM
				as.blade = duelNear(as.blade, b.s.blade) // the short way round
			}
			t := clampF((p-a.at)/(b.at-a.at), 0, 1)
			e := duelEase(t, b.snap)
			return duelStep(as, b.s, e), duelStep(am, b.m, e)
		}
	}
	last := keys[len(keys)-1]
	return last.s, last.m
}

// --- the rest between exchanges ----------------------------------------------------------

// After an exchange they part: each steps back (the back foot first), holds (zanshin), and
// the samurai flicks the blade (chiburi) and returns it to the scabbard (nōtō) while the monk
// keeps his guard, then bows over his palms. Then they circle: now and then both shift along
// the ground together, a step at a time, and settle again.
const (
	duelRestBack   = 10.0 // ticks: stepped back
	duelRestFlick  = 21.0 // chiburi from…
	duelRestNoto   = 31.0 // …nōtō from…
	duelRestSafe   = 38.0 // …past halfway in (a new exchange starts with iai)…
	duelRestDone   = 44.0 // …in
	duelRestCircle = 52.0 // circling from here
	duelCycle      = 50.0 // ticks a circling cycle
	duelCircleA    = 4.5  // how far they shift either way (figure units)
)

var duelRestKeys = duelBuildRest()

// duelRestKey is a key of the rest on the tick clock since the exchange ended.
type duelRestKey struct {
	at   float64
	snap bool
	s, m duelPose
}

func duelBuildRest() []duelRestKey {
	sg, mg := samGuard(), monkGuard()
	sb, mb := sg.shift(-duelBack), mg.shift(-duelBack)
	sHalf := sg.shift(-duelBack / 2)
	sHalf.footF = sg.footF
	sHalf.footB = sb.footB
	mHalf := mg.shift(-duelBack / 2)
	mHalf.footF = mg.footF
	mHalf.footB = mb.footB
	// chiburi: raise, then flick down to the side, one-handed
	up := sb
	up.grip, up.blade, up.two = dv(4.5, 13.5), 1.95, 0
	flick := sb
	flick.grip, flick.blade, flick.two = dv(8.5, 3), -0.75, 0
	// nōtō: the blade comes round to the scabbard's mouth, point first, then slides home
	turn := flick
	turn.blade, turn.reach, turn.grip = -1.7, 0.15, dv(10, 3.5)
	mouth := flick
	mouth.blade, mouth.reach, mouth.grip = math.Pi+0.4-2*math.Pi, 1, dv(12.15, 5.0)
	mouth.saya = math.Pi + 0.4
	home := mouth
	home.sheath, home.hold = 1, 1
	rest := samRest().shift(-duelBack)
	rest.footF, rest.footB = sb.footF, sb.footB
	rest.footF.x -= 1.5
	rest.footB.x += 1.5
	easy := mb
	easy.handF, easy.handB = dv(6, 10), dv(3, 8)
	bow := monkGassho().shift(-duelBack)
	bow.lean = 0.34
	bow.hip.y = 19.6
	gassho := monkGassho().shift(-duelBack)
	return []duelRestKey{
		{0, false, sg, mg},
		{5, false, sHalf, mHalf},
		{duelRestBack, false, sb, mb},
		{18, false, sb, mb},
		{duelRestFlick, false, up, mb},
		{23, true, flick, mb},
		{27, false, flick, mb},
		{29.5, false, turn, mb},
		{duelRestNoto, false, mouth, mb},
		{duelRestDone, false, home, easy},
		{47, false, rest, bow},
		{duelRestCircle, false, rest, gassho},
	}
}

// duelRestAt is the pair's poses tau ticks after an exchange ended (or, fresh, tau ticks into
// the circling); salt picks the classic circling, mixed by the seed.
func duelRestAt(tau float64, salt uint32) (s, m duelPose) {
	keys := duelRestKeys
	if tau < duelRestCircle {
		if tau <= 0 {
			return keys[0].s, keys[0].m
		}
		for i := 1; i < len(keys); i++ {
			if tau < keys[i].at {
				a, b := keys[i-1], keys[i]
				e := duelEase(clampF((tau-a.at)/(b.at-a.at), 0, 1), b.snap)
				return duelStep(a.s, b.s, e), duelStep(a.m, b.m, e)
			}
		}
	}
	return duelCircleAt(tau-duelRestCircle, salt)
}

// duelCircleShift is where the pair stands along the ground in circling cycle n (world units,
// + towards the monk's side when the samurai stands left).
func duelCircleShift(n int, salt uint32) float64 {
	if n < 0 {
		return 0
	}
	return float64(duelCircleA * float64(2*hash01(n, salt)-1))
}

// duelCircleAt: both shift together to a new spot each cycle (the leading foot, the hips, the
// trailing foot), then stand; each cycle the samurai's hand rests on the hilt or hangs, and the
// monk keeps his palms together or lowers them.
func duelCircleAt(u float64, salt uint32) (s, m duelPose) {
	n := int(math.Floor(u / duelCycle))
	f := u - float64(float64(n)*duelCycle)
	o0, o1 := duelCircleShift(n-1, salt), duelCircleShift(n, salt)
	sRest := samRest().shift(-duelBack)
	sRest.footF.x -= 0.5
	sRest.footB.x -= 0.5
	mRest := monkGassho().shift(-duelBack)
	// One fighter steps at a time, slowly: the samurai first, then the monk.
	place := func(p duelPose, d0, d1, from float64) duelPose {
		// d: this fighter's shift in its own frame (forward +)
		e := smoothstep(from, from+14, f)
		lead, trail := smoothstep(from, from+8, f), smoothstep(from+6, from+14, f)
		q := p
		q.hip.x += lerpF(d0, d1, e)
		fF, fB := lead, trail
		if d1 < d0 { // moving backwards, the back foot leads
			fF, fB = trail, lead
		}
		q.footF.x += lerpF(d0, d1, fF)
		q.footB.x += lerpF(d0, d1, fB)
		q.footF.y += duelLift(dv(d0, 0), dv(d1, 0), fF)
		q.footB.y += duelLift(dv(d0, 0), dv(d1, 0), fB)
		return q
	}
	s = place(sRest, o0, o1, 0)
	m = place(mRest, -o0, -o1, 16)
	// stance resets between steps: hand to hilt and back, palms lowered and raised
	hold := func(k int) float64 { return float64(hash01(k, salt+7)) }
	h0, h1 := hold(n-1) < 0.5, hold(n) < 0.5
	w := smoothstep(33, 39, f)
	b2f := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	s.hold = lerpF(b2f(h0), b2f(h1), w)
	low := func(k int) float64 { return float64(hash01(k, salt+9)) }
	l0, l1 := low(n-1) < 0.35, low(n) < 0.35
	lw := lerpF(b2f(l0), b2f(l1), w)
	m.handF = m.handF.lerp(dv(5.5, 6.5), lw)
	m.handB = m.handB.lerp(dv(2.5, 6), lw)
	return s, m
}
