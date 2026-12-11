package pixel

import "math"

// /pixel icefish's husky. Now and then a sled dog comes out of the igloo: first a dark shape
// against the doorway's glow, it steps out towards us, taking on its coat as it leaves the
// doorway (a grey-dark back and cap, a white mask, chest, belly and legs, pricked ears and a
// bushy tail curled up over its back), and trots across to stand beside him, on the igloo's
// side, so it never hides the catch. It stands a while, then sits; now and then it wags, twitches
// an ear, or looks from the hole up at him. Then it gets up, turns, trots back and goes in, a
// shape again, and is gone into the glow.
//
// When it comes is a function of the real-time clock alone (st.drift) and the seed: typing never
// hurries it and Enter never moves it. Time is cut into slots; the slot's hash says whether the
// dog comes (huskyOdds of them), when, and for how long. The first slot never has one, so it
// never comes out in a showing's first three minutes. iceHuskyVisit is the one place that's
// decided, for the picture, the notes and the tests alike.

const (
	huskySalt   = iceSalt + 0x400
	huskySlot   = 180.0 // seconds a slot (each holds at most one visit)…
	huskyOdds   = 0.6   // …and this share of them have one: about one every 5 minutes
	huskyEdge   = 15.0  // seconds kept clear at each end of a slot
	huskyStayLo = 65.0  // a visit, out of the door and back in, lasts from this…
	huskyStayHi = 115.0 // …to this many seconds

	huskyScale  = 0.88 // dots a dog unit at layout scale 1 (it stands about half his height)
	huskyMinSc  = 0.66 // …but out on the snow never fewer than this, so it still reads as a dog
	huskySpeed  = 9.0  // its trot, dots a second at layout scale 1
	huskyStride = 7.0  // dots it moves a stride at layout scale 1
	huskyAccel  = 0.8  // seconds it takes to get going (and to slow to a stop)
	huskyAppear = 0.6  // seconds its shape takes to show against the glow (and to go)
	huskyStep   = 1.6  // seconds it takes to step out of the doorway (or back in)
	huskyDown   = 1.0  // seconds it takes to sit down (and to get up)
	huskyTurn   = 1.0  // seconds it takes to turn round
	huskyLegR   = 0.62 // a leg's thickness (dog units)
	huskySwing  = 1.75 // how far a foot swings fore and aft of its hip at a full trot (units)
	huskyLift   = 1.3  // how high a swinging foot lifts (units)
)

// huskyVisit is the visit under way (on false when there's none): t seconds into it.
type huskyVisit struct {
	on   bool
	slot int
	t    float64
	stay float64
	salt uint32
}

// iceHuskyVisit is the visit under way at the moment st.
func iceHuskyVisit(st ambientState) huskyVisit {
	T := iceTime(st)
	n := math.Floor(T / huskySlot)
	if n < 1 {
		return huskyVisit{}
	}
	slot := int(n)
	salt := st.mix(huskySalt)
	if hash01(slot, salt) >= huskyOdds {
		return huskyVisit{}
	}
	stay := huskyStayLo + float64((huskyStayHi-huskyStayLo)*hash01(slot, salt+1))
	free := huskySlot - 2*huskyEdge - stay
	start := float64(n*huskySlot) + huskyEdge + float64(free*hash01(slot, salt+2))
	t := T - start
	if t < 0 || t >= stay {
		return huskyVisit{}
	}
	return huskyVisit{on: true, slot: slot, t: t, stay: stay, salt: salt}
}

func (hv huskyVisit) h(k uint32) float64 { return hash01(hv.slot, hv.salt+k) }

// The dog's shape, in dog units (dots at huskyScale 1): u forward (the way it faces), w up from
// its feet. A pose is a flat list of numbers, so two of them blend field by field.
const (
	hpBX = iota // the body: its middle, radii and tilt (front up > 0)
	hpBY
	hpBRX
	hpBRY
	hpBTilt
	hpCX // the chest
	hpCY
	hpCRX
	hpCRY
	hpQX // the haunch
	hpQY
	hpQRX
	hpQRY
	hpN0X // the neck, from the withers to the head
	hpN0Y
	hpN1X
	hpN1Y
	hpNR
	hpHX // the head
	hpHY
	hpHRX
	hpHRY
	hpMX // the muzzle's tip
	hpMY
	hpMR
	hpEarH // the ears' height above the head, and how far they lean back
	hpEarLean
	hpT0X // the tail, a cubic curve from its root
	hpT0Y
	hpT1X
	hpT1Y
	hpT2X
	hpT2Y
	hpT3X
	hpT3Y
	hpTR
	hpFSX // a front leg: the shoulder, and the foot's x at rest
	hpFSY
	hpFFX
	hpHSX // a hind leg: the hip, the hock, and the foot at rest
	hpHSY
	hpHKX
	hpHKY
	hpHFX
	hpHFY
	hpN
)

type huskyPose [hpN]float64

var (
	huskyStand = huskyPose{
		hpBX: -0.6, hpBY: 6.8, hpBRX: 5.4, hpBRY: 2.4, hpBTilt: 0.04,
		hpCX: 3.6, hpCY: 6.4, hpCRX: 2.1, hpCRY: 2.6,
		hpQX: -4.0, hpQY: 6.8, hpQRX: 2.3, hpQRY: 2.4,
		hpN0X: 3.8, hpN0Y: 8.0, hpN1X: 6.0, hpN1Y: 10.0, hpNR: 1.6,
		hpHX: 6.8, hpHY: 10.6, hpHRX: 1.9, hpHRY: 1.7,
		hpMX: 9.6, hpMY: 9.6, hpMR: 0.75,
		hpEarH: 2.6, hpEarLean: 0.3,
		hpT0X: -5.8, hpT0Y: 8.6, hpT1X: -9.6, hpT1Y: 12.6, hpT2X: -5.8, hpT2Y: 16.2, hpT3X: -2.8, hpT3Y: 11.8, hpTR: 1.1,
		hpFSX: 3.4, hpFSY: 6.0, hpFFX: 3.6,
		hpHSX: -4.2, hpHSY: 6.4, hpHKX: -5.0, hpHKY: 2.6, hpHFX: -4.4, hpHFY: 0,
	}
	// huskySit: haunches down, chest up, front legs straight, the tail curled up behind.
	huskySit = huskyPose{
		hpBX: -1.4, hpBY: 5.6, hpBRX: 4.4, hpBRY: 2.5, hpBTilt: 0.85,
		hpCX: 1.6, hpCY: 7.0, hpCRX: 2.0, hpCRY: 2.8,
		hpQX: -3.2, hpQY: 3.0, hpQRX: 3.0, hpQRY: 2.8,
		hpN0X: 1.6, hpN0Y: 7.6, hpN1X: 3.2, hpN1Y: 8.0, hpNR: 1.6,
		hpHX: 4.0, hpHY: 8.0, hpHRX: 1.9, hpHRY: 1.7,
		hpMX: 6.8, hpMY: 7.2, hpMR: 0.75,
		hpEarH: 2.6, hpEarLean: 0.3,
		hpT0X: -5.6, hpT0Y: 3.0, hpT1X: -7.8, hpT1Y: 5.4, hpT2X: -6.2, hpT2Y: 8.0, hpT3X: -4.6, hpT3Y: 6.6, hpTR: 1.35,
		hpFSX: 2.0, hpFSY: 6.0, hpFFX: 2.4,
		hpHSX: -2.8, hpHSY: 3.2, hpHKX: -4.6, hpHKY: 0.8, hpHFX: -1.2, hpHFY: 0,
	}
)

func lerpHusky(a, b huskyPose, t float64) huskyPose {
	var p huskyPose
	for i := range p {
		p[i] = lerpF(a[i], b[i], t)
	}
	return p
}

// lift raises everything but the feet by dy units (the legs stretch to keep the feet down).
func (p huskyPose) lift(dy float64) huskyPose {
	for _, i := range []int{hpBY, hpCY, hpQY, hpN0Y, hpN1Y, hpHY, hpMY, hpT0Y, hpT1Y, hpT2Y, hpT3Y, hpFSY, hpHSY, hpHKY} {
		p[i] += dy
	}
	return p
}

// The dog's parts.
const (
	huskyOff = iota
	huskyLegFar
	huskyBody
	huskyHaunch
	huskyTail
	huskyNeck
	huskyChest
	huskyLeg
	huskyEar
	huskyHead
	huskyMuzzle
)

type huskyPt struct{ u, w float64 }

// huskyShape is a pose laid out for testing points: its legs (where the feet are, walking),
// ears and the tail's curve.
type huskyShape struct {
	p      huskyPose
	legs   [4][3]huskyPt // shoulder or hip, knee or hock, foot: near front, far front, near hind, far hind
	ears   [2][3]huskyPt
	tail   [11]huskyPt
	lo, hi huskyPt
}

// The trot: diagonal pairs move together (near fore with far hind, far fore with near hind),
// half a stride apart; each foot is down half the stride, pushing back, then lifts and swings
// forward.
var huskyLegs = [4]struct {
	front, near bool
	off, ph     float64
}{{true, true, 0.3, 0}, {true, false, -0.5, 0.5}, {false, true, 0.3, 0.5}, {false, false, -0.5, 0}}

func (p huskyPose) shape(gait, swing float64) *huskyShape {
	s := &huskyShape{p: p}
	for i, l := range huskyLegs {
		u := wrapModF(gait+l.ph, 1)
		dx, dy := 0.0, 0.0
		if swing > 0 {
			if u < 0.5 {
				dx = float64(swing * (1 - float64(4*u)))
			} else {
				w := (u - 0.5) / 0.5
				dx = float64(swing * (float64(2*chrSmooth(0, 1, w)) - 1))
				sn, _ := mbSinCos(float64(w * math.Pi))
				dy = float64(float64(huskyLift*sn) * swing / huskySwing)
			}
		}
		if l.front {
			top := huskyPt{p[hpFSX] + l.off, p[hpFSY]}
			foot := huskyPt{p[hpFFX] + l.off + dx, dy}
			s.legs[i] = [3]huskyPt{top, {lerpF(top.u, foot.u, 0.5), lerpF(top.w, foot.w, 0.5)}, foot}
		} else {
			top := huskyPt{p[hpHSX] + l.off, p[hpHSY]}
			foot := huskyPt{p[hpHFX] + l.off + dx, p[hpHFY] + dy}
			hock := huskyPt{p[hpHKX] + l.off + float64(0.5*dx), p[hpHKY] + float64(0.6*dy)}
			s.legs[i] = [3]huskyPt{top, hock, foot}
		}
	}
	// The ears: pricked triangles on the head's crown, the far one a little behind the near.
	for i, e := range [2]struct{ at, back float64 }{{-0.05, 0}, {-0.55, 0.35}} {
		bu, bw := p[hpHX]+float64(e.at*p[hpHRX]), p[hpHY]+float64(0.65*p[hpHRY])
		w := float64(0.5 * p[hpHRX])
		s.ears[i] = [3]huskyPt{{bu - w, bw}, {bu + w, bw}, {bu - p[hpEarLean] - e.back, bw + p[hpEarH] + float64(0.35*p[hpHRY]) - float64(0.3*e.back)}}
	}
	for i := range s.tail {
		u := float64(i) / float64(len(s.tail)-1)
		a, b, c, d := float64((1-u)*(1-u)*(1-u)), float64(3*(1-u)*(1-u)*u), float64(3*(1-u)*u*u), float64(u*u*u)
		s.tail[i] = huskyPt{
			float64(a*p[hpT0X]) + float64(b*p[hpT1X]) + float64(c*p[hpT2X]) + float64(d*p[hpT3X]),
			float64(a*p[hpT0Y]) + float64(b*p[hpT1Y]) + float64(c*p[hpT2Y]) + float64(d*p[hpT3Y]),
		}
	}
	s.lo, s.hi = huskyPt{1e9, 0}, huskyPt{-1e9, -1e9}
	grow := func(u, w, r float64) {
		s.lo.u, s.hi.u = math.Min(s.lo.u, u-r), math.Max(s.hi.u, u+r)
		s.lo.w, s.hi.w = math.Min(s.lo.w, w-r), math.Max(s.hi.w, w+r)
	}
	r := math.Max(p[hpBRX], p[hpBRY])
	grow(p[hpBX], p[hpBY], r)
	grow(p[hpQX], p[hpQY], math.Max(p[hpQRX], p[hpQRY]))
	grow(p[hpCX], p[hpCY], math.Max(p[hpCRX], p[hpCRY]))
	grow(p[hpHX], p[hpHY], math.Max(p[hpHRX], p[hpHRY]))
	grow(p[hpMX], p[hpMY], 1.2)
	for _, e := range s.ears {
		for _, q := range e {
			grow(q.u, q.w, 0)
		}
	}
	for _, l := range s.legs {
		for _, q := range l {
			grow(q.u, q.w, huskyLegR)
		}
	}
	for _, q := range s.tail {
		grow(q.u, q.w, p[hpTR])
	}
	return s
}

func huskySegD2(q, a, b huskyPt) float64 {
	du, dw := b.u-a.u, b.w-a.w
	l2 := float64(du*du) + float64(dw*dw)
	t := 0.0
	if l2 > 0 {
		t = clampF((float64((q.u-a.u)*du)+float64((q.w-a.w)*dw))/l2, 0, 1)
	}
	eu, ew := q.u-(a.u+float64(t*du)), q.w-(a.w+float64(t*dw))
	return float64(eu*eu) + float64(ew*ew)
}

func huskyEllipse(q huskyPt, cu, cw, ru, rw, tilt float64) (float64, float64, bool) {
	du, dw := q.u-cu, q.w-cw
	sn, cs := mbSinCos(tilt)
	lu := (float64(du*cs) + float64(dw*sn)) / ru
	lw := (float64(dw*cs) - float64(du*sn)) / rw
	return lu, lw, float64(lu*lu)+float64(lw*lw) <= 1
}

func huskyTri(q huskyPt, t [3]huskyPt) bool {
	side := func(a, b huskyPt) float64 {
		return float64((b.u-a.u)*(q.w-a.w)) - float64((b.w-a.w)*(q.u-a.u))
	}
	d0, d1, d2 := side(t[0], t[1]), side(t[1], t[2]), side(t[2], t[0])
	return (d0 >= 0 && d1 >= 0 && d2 >= 0) || (d0 <= 0 && d1 <= 0 && d2 <= 0)
}

// at is the dog's part at q, and whether its coat there is the dark grey (else white).
func (s *huskyShape) at(q huskyPt) (part uint8, dark bool) {
	if q.u < s.lo.u || q.u > s.hi.u || q.w < s.lo.w || q.w > s.hi.w {
		return huskyOff, false
	}
	p := s.p
	// The head: the muzzle (white), the mask and the dark cap, the ears.
	hu, hw := p[hpHX], p[hpHY]
	if r := lerpF(1.15, p[hpMR], clampF((q.u-hu)/math.Max(0.1, p[hpMX]-hu), 0, 1)); huskySegD2(q, huskyPt{hu + float64(0.4*p[hpHRX]), hw - float64(0.25*p[hpHRY])}, huskyPt{p[hpMX], p[hpMY]}) <= float64(r*r) {
		return huskyMuzzle, false
	}
	if _, _, in := huskyEllipse(q, hu, hw, p[hpHRX], p[hpHRY], 0); in {
		return huskyHead, q.w > hw+float64(0.05*p[hpHRY]) && q.u < hu+float64(0.55*p[hpHRX])
	}
	for _, e := range s.ears {
		if huskyTri(q, e) {
			return huskyEar, true
		}
	}
	legR2 := float64(huskyLegR * huskyLegR)
	for _, i := range [2]int{0, 2} {
		l := s.legs[i]
		if huskySegD2(q, l[0], l[1]) <= legR2 || huskySegD2(q, l[1], l[2]) <= legR2 {
			return huskyLeg, false
		}
	}
	if _, _, in := huskyEllipse(q, p[hpCX], p[hpCY], p[hpCRX], p[hpCRY], 0); in {
		return huskyChest, false
	}
	n0, n1 := huskyPt{p[hpN0X], p[hpN0Y]}, huskyPt{p[hpN1X], p[hpN1Y]}
	if huskySegD2(q, n0, n1) <= float64(p[hpNR]*p[hpNR]) {
		// the back of the neck dark, the throat white
		return huskyNeck, float64((n1.u-n0.u)*(q.w-n0.w))-float64((n1.w-n0.w)*(q.u-n0.u)) > 0
	}
	for i := 0; i+1 < len(s.tail); i++ {
		u := float64(i) / float64(len(s.tail)-1)
		r := float64(p[hpTR] * (1 - float64(0.35*u)))
		if huskySegD2(q, s.tail[i], s.tail[i+1]) <= float64(r*r) {
			return huskyTail, false // lighter than its back, so the curl shows over it
		}
	}
	if _, lw, in := huskyEllipse(q, p[hpQX], p[hpQY], p[hpQRX], p[hpQRY], 0); in {
		return huskyHaunch, lw > -0.2
	}
	if _, lw, in := huskyEllipse(q, p[hpBX], p[hpBY], p[hpBRX], p[hpBRY], p[hpBTilt]); in {
		return huskyBody, lw > -0.45
	}
	for _, i := range [2]int{1, 3} {
		l := s.legs[i]
		if huskySegD2(q, l[0], l[1]) <= legR2 || huskySegD2(q, l[1], l[2]) <= legR2 {
			return huskyLegFar, false
		}
	}
	return huskyOff, false
}

// huskyMoment is the dog at a moment of its visit.
type huskyMoment struct {
	x, y     float64 // its middle, at its feet (dots)
	sc       float64 // dots a dog unit
	kx       float64 // how much of its length shows (turning, it narrows)
	face     float64 // which way it faces on the canvas (+1 right)
	pose     huskyPose
	gait     float64 // strides trotted (the stride's phase)
	swing    float64 // how far its feet swing (units; 0 standing)
	fur      float64 // how much of its coat shows (0 a dark shape against the glow … 1)
	presence float64 // how much of that dark shape shows (it gathers out of the glow, and goes)
	out      bool    // out of the doorway (else partly inside it, seen through the opening)
	reveal   float64 // how far round the opening it shows, stepping out (1.25 the opening)
}

// huskyPath is its way out: from inside the doorway, out towards us, then across the snow to
// its spot beside him (and back the same way).
type huskyPath struct {
	p [3][2]float64
	l [2]float64 // the legs' lengths
}

func (v iceView) huskyPath() huskyPath {
	k := v.k
	var hp huskyPath
	hp.p[0] = [2]float64{v.ox, v.ob}
	hp.p[1] = [2]float64{v.ox + float64(v.dir*float64(2*k)), v.ob + float64(3*k)}
	hp.p[2] = [2]float64{v.huskySpotX(), v.huskySpotY()}
	for i := 0; i < 2; i++ {
		hp.l[i] = math.Hypot(hp.p[i+1][0]-hp.p[i][0], hp.p[i+1][1]-hp.p[i][1])
	}
	return hp
}

// huskySpotX is where it stands beside him: between the lantern and his igloo-side edge (a
// little further from him where it keeps its minimum size).
func (v iceView) huskySpotX() float64 {
	return math.Round(v.fx - float64(v.dir*(float64(19.5*v.k)+float64(10*huskyGrow(v.k)))))
}

// huskyFull is the dog's size out on the snow, in dots a dog unit, and huskyGrow how much
// that's over its size at the layout's scale (0 but in narrow layouts).
func huskyFull(k float64) float64 { return math.Max(float64(huskyScale*k), huskyMinSc) }
func huskyGrow(k float64) float64 { return huskyFull(k) - float64(huskyScale*k) }

// huskySpotY: its feet a dot or so up the ice from his hem.
func (v iceView) huskySpotY() float64 { return v.by - math.Round(v.k) }

func (hp huskyPath) length() float64 { return hp.l[0] + hp.l[1] }

func (hp huskyPath) at(s float64) (float64, float64) {
	i := 0
	if s > hp.l[0] {
		s -= hp.l[0]
		i = 1
	}
	t := clampF(s/math.Max(1e-9, hp.l[i]), 0, 1)
	return lerpF(hp.p[i][0], hp.p[i+1][0], t), lerpF(hp.p[i][1], hp.p[i+1][1], t)
}

// huskyWalkFor is how long the trot between the doorstep and its spot takes: getting going at
// the start and slowing to a stop at the end. (Stepping out of the doorway, or in, takes
// huskyStep.)
func (v iceView) huskyWalkFor(hp huskyPath) float64 {
	return hp.l[1]/float64(huskySpeed*v.k) + huskyAccel
}

// huskyAlong is how far along a walk of length L taking T seconds it is at t, and its pace (0..1).
func huskyAlong(L, T, t float64) (float64, float64) {
	vmax := L / (T - huskyAccel)
	a := huskyAccel
	switch {
	case t <= 0:
		return 0, 0
	case t >= T:
		return L, 0
	case t < a:
		return float64(vmax*t*t) / (2 * a), t / a
	case t > T-a:
		r := T - t
		return L - float64(vmax*r*r)/(2*a), r / a
	}
	return float64(vmax * (t - a/2)), 1
}

// huskyBeats is when the visit's beats fall, in seconds from its start.
type huskyBeats struct {
	walk                                                 float64 // each trot's length (s)
	outEnd, sitFrom, sitAt, upFrom, upAt, turnFrom, back float64
	goneFrom                                             float64
}

func (v iceView) huskyBeats(hv huskyVisit) huskyBeats {
	var b huskyBeats
	b.walk = v.huskyWalkFor(v.huskyPath())
	b.outEnd = huskyAppear + huskyStep + b.walk
	b.sitFrom = b.outEnd + 5 + float64(4*hv.h(3))
	b.sitAt = b.sitFrom + huskyDown
	b.goneFrom = hv.stay - huskyAppear
	b.back = b.goneFrom - huskyStep - b.walk
	b.turnFrom = b.back - huskyTurn
	b.upAt = b.turnFrom - 2.5
	b.upFrom = b.upAt - huskyDown
	return b
}

// moment is the dog at its visit's moment.
func (v iceView) huskyMoment(hv huskyVisit) huskyMoment {
	hp := v.huskyPath()
	b := v.huskyBeats(hv)
	t := hv.t
	L := hp.length()
	m := huskyMoment{sc: float64(huskyScale * v.k), kx: 1, face: v.dir, pose: huskyStand, fur: 1, presence: 1, out: true}
	along := L
	pace := 0.0
	switch {
	case t < huskyAppear: // its shape gathers in the glow
		along = 0
		m.presence = chrSmooth(0, huskyAppear, t)
	case t < huskyAppear+huskyStep: // stepping out of the doorway, unhurried
		u := (t - huskyAppear) / huskyStep
		along = float64(hp.l[0] * chrSmooth(0, 1, u))
		pace = clampF(float64(float64(hp.l[0]*6*u)*(1-u))/huskyStep/float64(huskySpeed*v.k), 0, 1)
	case t < b.outEnd:
		var s float64
		s, pace = huskyAlong(hp.l[1], b.walk, t-huskyAppear-huskyStep)
		along = hp.l[0] + s
	case t >= b.goneFrom: // gone into the glow
		along = 0
		m.face = -v.dir
		m.presence = 1 - chrSmooth(0, huskyAppear, t-b.goneFrom)
	case t >= b.back+b.walk: // stepping back into the doorway
		u := (t - b.back - b.walk) / huskyStep
		along = float64(hp.l[0] * (1 - chrSmooth(0, 1, u)))
		pace = clampF(float64(float64(hp.l[0]*6*u)*(1-u))/huskyStep/float64(huskySpeed*v.k), 0, 1)
		m.face = -v.dir
	case t >= b.back:
		var s float64
		s, pace = huskyAlong(hp.l[1], b.walk, t-b.back)
		along = L - s
		m.face = -v.dir
	case t >= b.turnFrom: // it turns round where it stands: narrowing, then filling out the other way
		u := (t - b.turnFrom) / huskyTurn
		m.kx = math.Max(0.4, math.Abs(math.Cos(float64(u*math.Pi))))
		if u >= 0.5 {
			m.face = -v.dir
		}
	}
	m.x, m.y = hp.at(along)
	// Near the door it's smaller (further off), and a dark shape: it takes on its coat as it
	// steps out of the doorway.
	l0 := hp.l[0]
	// (In the doorway it's to the layout's scale; out on the snow it keeps its minimum size.)
	m.sc = lerpF(float64(0.45*m.sc), huskyFull(v.k), chrSmooth(0, l0+float64(4*v.k), along))
	m.fur = chrSmooth(float64(0.3*l0), l0+float64(3*v.k), along)
	// Inside, it's seen only through the opening; stepping out, more of it shows round the
	// arch's edge, a little at a time, until it's clear of the doorway.
	z := m.y - v.ob
	m.reveal = 1.25 + float64(2.5*chrSmooth(float64(0.4*v.k), float64(2.6*v.k), z))
	m.out = z >= float64(2.6*v.k)
	// Its gait: strides trotted along the way, and the feet swinging with its pace.
	m.gait = along / float64(huskyStride*huskyFull(v.k)/huskyScale)
	m.swing = float64(huskySwing * pace)
	// The pose: standing, sitting, and between.
	sit := 0.0
	switch {
	case t >= b.sitFrom && t < b.upFrom:
		sit = chrSmooth(b.sitFrom, b.sitAt, t)
	case t >= b.upFrom && t < b.upAt:
		sit = 1 - chrSmooth(b.upFrom, b.upAt, t)
	}
	p := lerpHusky(huskyStand, huskySit, sit)
	if pace > 0 {
		// A slight bob: it rises a dot at the middle of each step, held for half the step.
		if wrapModF(float64(2*m.gait), 1) >= 0.25 && wrapModF(float64(2*m.gait), 1) < 0.75 && pace > 0.5 {
			p = p.lift(1 / m.sc)
		}
		sw := float64(0.35 * math.Sin(float64(wrapModF(m.gait, 1)*2*math.Pi)))
		p[hpT2X] += sw
		p[hpT3X] += sw
	}
	if t >= b.outEnd && t < b.turnFrom {
		p = hv.life(p, t, b)
	}
	m.pose = p
	return m
}

// life is the small life of a dog waiting: now and then it looks up at him (else at the hole),
// twitches an ear, or wags its tail.
func (hv huskyVisit) life(p huskyPose, t float64, b huskyBeats) huskyPose {
	// Where it looks: a new glance every 6 s, turning over half a second.
	const lookEvery = 6.0
	n := math.Floor(t / lookEvery)
	up := func(n float64) float64 {
		if n*lookEvery < b.outEnd+2 || hash01(int(n), hv.salt+20) >= 0.45 {
			return 0
		}
		return 1
	}
	lk := lerpF(up(n-1), up(n), chrSmooth(0, 0.6, t-float64(n*lookEvery)))
	p[hpHY] += float64(0.5 * lk)
	p[hpMY] += float64(2.0 * lk)
	p[hpMX] -= float64(0.6 * lk)
	p[hpEarLean] += float64(0.4 * lk)
	// An ear twitch: a slot every 4 s, about a third of them.
	const earEvery = 4.0
	if e := math.Floor(t / earEvery); hash01(int(e), hv.salt+21) < 0.35 {
		at := t - float64(e*earEvery) - float64(1+float64(2*hash01(int(e), hv.salt+22)))
		if at > 0 && at < 0.4 {
			sn, _ := mbSinCos(float64(at / 0.4 * math.Pi))
			p[hpEarLean] += float64(1.1 * sn)
			p[hpEarH] -= float64(0.5 * sn)
		}
	}
	// A wag: a slot every 10 s, half of them, a few seconds of it.
	const wagEvery = 10.0
	if g := math.Floor(t / wagEvery); hash01(int(g), hv.salt+23) < 0.5 {
		at := t - float64(g*wagEvery) - float64(2*hash01(int(g), hv.salt+24))
		if at > 0 && at < 3 {
			env := float64(chrSmooth(0, 0.4, at) * (1 - chrSmooth(2.6, 3, at)))
			w := float64(float64(0.9*env) * math.Sin(float64(at*2.5*2*math.Pi)))
			p[hpT2X] += w
			p[hpT3X] += float64(1.2 * w)
		}
	}
	return p
}

// huskyGrid is the dog's dots over its box: which part each is on, and its coat.
type huskyGrid struct {
	x0, y0, w, h int
	ox, oy       int
	part         []uint8
	dark         []bool
}

func (g *huskyGrid) at(x, y int) uint8 {
	x -= g.x0
	y -= g.y0
	if x < 0 || y < 0 || x >= g.w || y >= g.h {
		return huskyOff
	}
	return g.part[y*g.w+x]
}

// grid samples the dog's shape at every dot of its box, its middle snapped to a whole dot so it
// moves a dot at a time rather than shimmering.
func (m huskyMoment) grid() *huskyGrid {
	s := m.pose.shape(m.gait, m.swing)
	sx := float64(m.sc * m.kx)
	ox, oy := roundInt(m.x), roundInt(m.y)
	mx, my := float64(ox), float64(oy)
	var xa, xb float64
	if m.face > 0 {
		xa, xb = mx+float64(s.lo.u*sx), mx+float64(s.hi.u*sx)
	} else {
		xa, xb = mx-float64(s.hi.u*sx), mx-float64(s.lo.u*sx)
	}
	g := &huskyGrid{x0: int(math.Floor(xa)) - 1, y0: int(math.Floor(my-float64(s.hi.w*m.sc))) - 1, ox: ox, oy: oy}
	g.w = int(math.Ceil(xb)) + 2 - g.x0
	g.h = oy + 1 - g.y0
	g.part = make([]uint8, g.w*g.h)
	g.dark = make([]bool, g.w*g.h)
	for j := 0; j < g.h; j++ {
		w := (my - float64(g.y0+j)) / m.sc
		for i := 0; i < g.w; i++ {
			u := float64(m.face*(float64(g.x0+i)-mx)) / sx
			g.part[j*g.w+i], g.dark[j*g.w+i] = s.at(huskyPt{u, w})
		}
	}
	return g
}

// huskyInDoor reports whether dot (x, y) is in the doorway's opening (the glow and the dark
// rim inside the arch: reveal 1.25), or that much wider, where the dog shows stepping out.
func (v iceView) huskyInDoor(x, y int, reveal float64) bool {
	dx, dy := float64(x)-v.ox, v.ob-float64(y)
	return dy >= -float64(1+float64(3*(reveal-1.25))) && math.Hypot(dx/float64(0.16*v.gr), math.Max(0, dy)/float64(0.29*v.gr)) <= reveal
}

// drawHusky draws the dog, if it's out: a dark dot of knockout round it once it's out of the
// doorway, then its coat, fill-lit like him: warm on the side towards the igloo and the
// lantern, a cool rim of moonlight on its far side.
func (v iceView) drawHusky(c *dotCanvas, st ambientState) {
	hv := iceHuskyVisit(st)
	if !hv.on {
		return
	}
	m := v.huskyMoment(hv)
	if m.presence <= 0 {
		return
	}
	g := m.grid()
	in := func(i int) bool { return g.part[i] != huskyOff }
	show := func(x, y int) bool { return m.out || v.huskyInDoor(x, y, m.reveal) }
	if m.out {
		for j := 0; j < g.h; j++ {
			for i := 0; i < g.w; i++ {
				if !in(j*g.w + i) {
					continue
				}
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						c.clear(g.x0+i+dx, g.y0+j+dy)
						v.block(g.x0+i+dx, g.y0+j+dy)
					}
				}
			}
		}
	}
	x0, x1 := g.x0+g.w, g.x0
	for i := range g.part {
		if in(i) {
			x0, x1 = min(x0, g.x0+i%g.w), max(x1, g.x0+i%g.w)
		}
	}
	// Out on the snow it wins any cell it touches, so it never thins against the arch, the
	// spill or the lantern's pool; in the doorway it shares cells with the glow.
	ink := uint8(inkNear)
	if m.out {
		ink = inkHero
	}
	mid, half := float64(x0+x1)/2, math.Max(1, float64(x1-x0)/2)
	for j := 0; j < g.h; j++ {
		for i := 0; i < g.w; i++ {
			k := j*g.w + i
			part := g.part[k]
			x, y := g.x0+i, g.y0+j
			if part == huskyOff || !show(x, y) {
				continue
			}
			// Its own still grain, so its coat and its shape's edges don't shimmer as it moves.
			lx := x - g.ox
			if m.face < 0 {
				lx = -lx
			}
			grain := iceHash(lx, y-g.oy, huskySalt+30)
			if m.presence < 1 && grain >= m.presence {
				continue
			}
			v.block(x, y)
			if grain >= m.fur {
				c.clear(x, y) // still a dark shape against the glow
				continue
			}
			edge := g.at(x-1, y) == huskyOff || g.at(x+1, y) == huskyOff || g.at(x, y-1) == huskyOff
			a := clampF(float64(-v.dir*(float64(x)-mid))/half, -1, 1) // +1 towards the igloo and the lantern
			w := float64(g.oy-y) / m.sc
			// The warm light only on its front half (its head and shoulders), so a lit rump never
			// reads as a head.
			front := float64(lx) > float64(-0.5*m.sc)
			lit := a > 0.55 && front
			var mat pixelMat
			switch {
			case part == huskyTail:
				mat = matIceHuskyTail
			case g.dark[k] && (part == huskyHead || part == huskyEar):
				mat = matIceHuskyDarkShade // its cap and ears, the darkest of it, over a white face
			case g.dark[k]:
				mat = matIceHuskyDark
				switch {
				case lit:
					mat = matIceHuskyDarkLit
				case a < -0.45:
					mat = matIceHuskyDarkShade
				}
			case part == huskyLegFar:
				mat = matIceHuskyWhiteShade
			default:
				mat = matIceHuskyWhite
				switch {
				case a > 0.5 && front:
					mat = matIceHuskyWhiteLit
				case a < -0.55:
					mat = matIceHuskyWhiteShade
				}
			}
			if edge {
				switch {
				case a > 0.6 && front && part != huskyLegFar && part != huskyEar:
					mat = matIceHuskyRim // the lamplight catching its edge
				case a < -0.35 && w > 5 && g.at(x, y-1) == huskyOff && part != huskyEar:
					mat = matIceHuskyMoonRim // the moon, on its far side
				}
			}
			iceSet(c, x, y, ink, mat)
		}
	}
}
