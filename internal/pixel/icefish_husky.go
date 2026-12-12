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
	huskySpeed  = 9.0  // its trot, dots a second over the ground at layout scale 1
	huskySlow   = 0.5  // stepping out of the doorway (and back in) it walks at this share of that
	huskyStride = 7.0  // dots a stride at layout scale 1
	huskyAccel  = 0.8  // seconds it takes to slow to a stop (or get going from one)
	huskyAppear = 0.6  // seconds its shape takes to show against the glow (and to go)
	huskyDown   = 1.2  // seconds it takes to sit down (and to get up)
	huskyStand  = 2.1  // seconds it stands, up again, before it sets off back (turning back to go)
	huskyTurn   = 1.8  // seconds it takes to turn to face us (to sit), and back
	huskyTilt   = 0.3  // the view's tilt: screen dots down for each dot nearer us on the snow
	huskyLift   = 1.2  // how high a swinging foot lifts (dog units)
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

// The dog is a small rigid model: a skeleton of fixed-length bones (spine, neck, legs, tail)
// with round parts on it (the haunch, the body, the chest, the head and muzzle, the ears), in
// dog units: u forward, w up from its feet, z across (+z its near side, facing right). It's
// posed by its joints' angles (so standing, sitting and between, nothing stretches) and seen
// from a little above at any heading: from the side, three-quarters, head on as it comes out of
// the doorway and through the middle of its turn, or from behind going back in. Each dot shows
// whichever part is nearest us there, its coat and light by the way that part's surface faces.

type hv3 struct{ u, w, z float64 }

// huskyPose is the skeleton's free angles and the one point it's hung from.
type huskyPose struct {
	sx, sw   float64 // the withers (the top of the shoulders)
	pitch    float64 // the spine's pitch at the shoulders (rad, front up)
	lumbar   float64 // how much more its loins pitch, down to the hips (rad; sitting, they curl under)
	neck     float64 // the neck's angle up from forward (rad)
	head     float64 // how far the muzzle points down from forward (rad)
	headYaw  float64 // how far its head turns towards us, at most (rad)
	atHim    float64 // how much it looks up at him instead (0…1)
	ear      float64 // how far the ears lean back (rad)
	tail0    float64 // the tail's root angle from the spine (rad)
	tailK    float64 // how much it curls up and forward each segment (rad)
	tailLie  float64 // how flat it lies past its root (0 as curled … 1 along the snow)
	tailCurl float64 // how far it curls round to its near side each segment (rad; lying)
	tailYaw  float64 // a wag: how far it swings to one side (rad)
	tailSide float64 // how far round to its near side it lies (rad; lying)
	meta     float64 // how far the hind feet's long bones lean back from upright (rad)
	hindFwd  float64 // how far forward the hind feet are tucked (units; sitting)
	hindOut  float64 // how far out to either side they're set (units; sitting)
	splay    float64 // how far out its stifles turn (units; sitting, its haunches spread)
}

const (
	huskySpine = 6.8 // withers to hips: its back…
	huskyLoins = 3.0 // …the last of it its loins
	huskyNeckL = 2.6
	huskyArm   = 3.25 // a front leg's two bones
	huskyThigh = 2.6  // a hind leg's three
	huskyShin  = 2.9
	huskyMeta  = 2.0
	huskyTailL = 1.15 // a tail segment
)

var (
	// Standing alert (and on the trot): its tail up in a sickle, lying forward over its rump.
	huskyStandPose = huskyPose{sx: 3.6, sw: 6.8, pitch: 0.03, neck: 0.95, head: 0.25, ear: 0.2, tail0: 1.87, tailK: 0.5, meta: 0.3}
	// Standing at ease: its tail let down, a bushy sickle trailing behind it.
	huskyEasePose = huskyPose{sx: 3.6, sw: 6.8, pitch: 0.03, neck: 0.9, head: 0.3, headYaw: 0.35, ear: 0.25, tail0: 4.01, tailK: 0.3, meta: 0.3}
	// Sitting: its haunches round on the snow and its loins curled down to them, its back up at
	// about 35° to the shoulders (its rump straight up, about 80°), its front
	// legs straight and upright under its chest, its head up and level, the hind legs folded
	// (the thigh along the snow, the hock down behind), its tail curled round beside its feet.
	huskySitPose = huskyPose{sx: 2.59, sw: 6.88, pitch: 0.95, lumbar: 0.55, neck: 0.6, head: 0.1, headYaw: 0.7, ear: 0.3, tail0: 0.1, tailLie: 1, tailCurl: 0.3, tailSide: 0.9, meta: 1.35, hindFwd: 4.95, hindOut: 0.8, splay: 1.3}
)

// The feet at rest (dog units): the near and far front, the near and far hind; and when each
// lifts in the trot (diagonal pairs together, half a stride apart).
var (
	huskyRest  = [4]hv3{{3.6, 0, 1.45}, {3.6, 0, -1.45}, {-4.0, 0, 1.4}, {-4.0, 0, -1.4}}
	huskyPhase = [4]float64{0, 0.5, 0.5, 0}
)

func lerpPose(a, b huskyPose, t float64) huskyPose {
	return huskyPose{
		sx: lerpF(a.sx, b.sx, t), sw: lerpF(a.sw, b.sw, t), pitch: lerpF(a.pitch, b.pitch, t), lumbar: lerpF(a.lumbar, b.lumbar, t),
		neck: lerpF(a.neck, b.neck, t), head: lerpF(a.head, b.head, t), headYaw: lerpF(a.headYaw, b.headYaw, t), ear: lerpF(a.ear, b.ear, t),
		tail0: lerpF(a.tail0, b.tail0, t), tailK: lerpF(a.tailK, b.tailK, t), tailYaw: lerpF(a.tailYaw, b.tailYaw, t),
		tailLie: lerpF(a.tailLie, b.tailLie, t), tailCurl: lerpF(a.tailCurl, b.tailCurl, t), tailSide: lerpF(a.tailSide, b.tailSide, t),
		meta: lerpF(a.meta, b.meta, t), hindFwd: lerpF(a.hindFwd, b.hindFwd, t),
		atHim: lerpF(a.atHim, b.atHim, t), hindOut: lerpF(a.hindOut, b.hindOut, t), splay: lerpF(a.splay, b.splay, t),
	}
}

// rot2 turns (u, w) by angle a (front up).
func rot2(u, w, a float64) (float64, float64) {
	sn, cs := mbSinCos(a)
	return float64(u*cs) - float64(w*sn), float64(u*sn) + float64(w*cs)
}

// huskyIK places a two-bone limb's middle joint (bones a and b) from root r to foot f, bent
// forward (fwd) or back; if the foot is out of reach the limb reaches straight towards it.
func huskyIK(r, f hv3, a, b float64, fwd bool) (joint, foot hv3) {
	du, dw := f.u-r.u, f.w-r.w
	d := math.Sqrt(float64(du*du) + float64(dw*dw))
	z := lerpF(r.z, f.z, a/(a+b))
	if d >= a+b-1e-6 || d < 1e-6 {
		if d < 1e-6 {
			du, dw, d = 0, -1, 1
		}
		eu, ew := du/d, dw/d
		return hv3{r.u + float64(a*eu), r.w + float64(a*ew), z}, hv3{r.u + float64((a+b)*eu), r.w + float64((a+b)*ew), f.z}
	}
	d = math.Max(d, math.Abs(a-b)+1e-3)
	ca := clampF((float64(a*a)+float64(d*d)-float64(b*b))/float64(2*a*d), -1, 1)
	sa := math.Sqrt(math.Max(0, 1-float64(ca*ca)))
	eu, ew := du/d, dw/d
	// The two ways it can bend: the elbow back, or the stifle forward and up (folded under
	// it sitting, never down into the snow).
	u1, w1 := float64(eu*ca)-float64(ew*sa), float64(eu*sa)+float64(ew*ca)
	u2, w2 := float64(eu*ca)+float64(ew*sa), float64(ew*ca)-float64(eu*sa)
	if fwd {
		if u1+w1 < u2+w2 {
			u1, w1 = u2, w2
		}
	} else if u1 > u2 {
		u1, w1 = u2, w2
	}
	return hv3{r.u + float64(a*u1), r.w + float64(a*w1), z}, f
}

const huskyTuck = 0.3

// huskyIK3 is huskyIK in 3D: the middle joint bent towards pole (as near as the limb's line
// allows), then swung twist radians round that line (to its near side for twist > 0).
func huskyIK3(r, f, pole hv3, a, b, twist float64) (joint, foot hv3) {
	dot := func(p, q hv3) float64 { return float64(p.u*q.u) + float64(p.w*q.w) + float64(p.z*q.z) }
	sc := func(p hv3, k float64) hv3 { return hv3{float64(p.u * k), float64(p.w * k), float64(p.z * k)} }
	add := func(p, q hv3) hv3 { return hv3{p.u + q.u, p.w + q.w, p.z + q.z} }
	d := hv3{f.u - r.u, f.w - r.w, f.z - r.z}
	l := math.Sqrt(dot(d, d))
	if l < 1e-6 {
		d, l = hv3{0, -1, 0}, 1
	}
	e := sc(d, 1/l)
	if l >= a+b-1e-6 {
		return add(r, sc(e, a)), add(r, sc(e, a+b))
	}
	l = math.Max(l, math.Abs(a-b)+1e-3)
	ca := clampF((float64(a*a)+float64(l*l)-float64(b*b))/float64(2*a*l), -1, 1)
	sa := math.Sqrt(math.Max(0, 1-float64(ca*ca)))
	n := add(pole, sc(e, -dot(pole, e)))
	if dot(n, n) < 1e-9 {
		n = hv3{0, 0, 1} // (its line along the pole: any way round it will do)
	}
	n = sc(n, 1/math.Sqrt(dot(n, n)))
	// Swung round e: n turns towards e × n.
	x := hv3{float64(e.w*n.z) - float64(e.z*n.w), float64(e.z*n.u) - float64(e.u*n.z), float64(e.u*n.w) - float64(e.w*n.u)}
	ts, tc := mbSinCos(twist)
	n = add(sc(n, tc), sc(x, ts))
	return add(r, add(sc(e, float64(a*ca)), sc(n, float64(a*sa)))), f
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
	huskyEye // (a dot left dark in its mask: its colour is its cell's, so an eye is a gap)
)

// huskyBall is one round part: a sphere (a = b) or a tapered rod from a to b.
type huskyBall struct {
	part   uint8
	front  bool    // one of its front parts (the lamplight's warmth is kept to these)
	side   float64 // a leg's side (+1 near, -1 far, facing right; 0 not a leg)
	a, b   hv3
	ra, rb float64
}

// huskyBuild lays out the posed dog's parts, its feet where the trot (or rest) puts them.
func huskyBuild(p huskyPose, feet [4]hv3) []huskyBall {
	var bs []huskyBall
	side := 0.0
	add := func(part uint8, front bool, a, b hv3, ra, rb float64) {
		bs = append(bs, huskyBall{part: part, front: front, side: side, a: a, b: b, ra: ra, rb: rb})
	}
	at := func(o hv3, u, w, a float64) hv3 { // o plus (u, w) turned by a
		du, dw := rot2(u, w, a)
		return hv3{o.u + du, o.w + dw, o.z}
	}
	wi := hv3{p.sx, p.sw, 0} // the withers
	cu, cw := rot2(huskySpine-huskyLoins, 0, p.pitch)
	mid := hv3{wi.u - cu, wi.w - cw, 0} // where its back meets its loins
	rp := p.pitch + p.lumbar            // its loins' (and hips') pitch
	lu, lw := rot2(huskyLoins, 0, rp)
	hip := hv3{mid.u - lu, mid.w - lw, 0}
	add(huskyBody, false, at(hip, 0.4, 0.15, rp), mid, 2.15, 2.18)
	add(huskyBody, false, mid, at(wi, 0, -0.15, p.pitch), 2.18, 2.2)
	add(huskyHaunch, false, at(hip, -0.3, 0.75, rp), at(hip, -0.3, 0.75, rp), 2.5, 2.5)
	chest := at(wi, 0.4, -0.5, p.pitch)
	add(huskyChest, true, chest, chest, 2.4, 2.4)
	// Its shoulders, either side: a husky is deep and broad in the chest (seen head on).
	for _, s := range [2]float64{1, -1} {
		sh := at(wi, 0.5, -1.3, p.pitch)
		sh.z = float64(1.5 * s)
		add(huskyChest, true, sh, sh, 2.0, 2.0)
	}
	// The neck and head.
	nb := at(wi, 0.5, 1.2, p.pitch)
	nu, nw := rot2(huskyNeckL, 0, p.neck)
	hd := hv3{nb.u + nu, nb.w + nw, 0}
	add(huskyNeck, true, nb, hd, 1.55, 1.3)
	add(huskyHead, true, hd, hd, 1.95, 1.95)
	ys, yc := mbSinCos(p.headYaw)
	turn := func(q hv3) hv3 { // turned with its head, towards us
		du, dz := q.u-hd.u, q.z-hd.z
		return hv3{hd.u + float64(du*yc) - float64(dz*ys), q.w, hd.z + float64(du*ys) + float64(dz*yc)}
	}
	add(huskyMuzzle, true, turn(at(hd, 0.75, -0.65, -p.head)), turn(at(hd, 2.15, -0.9, -p.head)), 1.1, 0.85) // short, blunt, below its brow
	for _, s := range [2]float64{1, -1} {                                                                    // its eyes, dark in its white mask
		e := at(hd, 1.5, 0.35, -p.head)
		e.z = float64(0.8 * s)
		add(huskyEye, true, turn(e), turn(e), 0.55, 0.55)
	}
	for _, s := range [2]float64{1, -1} {
		base := at(hd, -0.35, 1.25, 0)
		base.z = float64(1.4 * s)
		eu, ew := rot2(0, 2.4, p.ear)
		add(huskyEar, true, turn(base), turn(hv3{base.u + eu, base.w + ew, float64(1.8 * s)}), 0.95, 0.45)
	}
	// The legs: two bones in front (the elbow bending back), three behind (the stifle forward,
	// the long foot bone leaning back from the foot to the hock).
	for i, f := range feet {
		front := i < 2
		part := uint8(huskyLeg)
		side = 1
		if huskyRest[i].z < 0 {
			side = -1
		}
		if front {
			r := at(wi, 0.2, -1.1, p.pitch)
			r.z = huskyRest[i].z
			j, ft := huskyIK(r, f, huskyArm, huskyArm, false)
			add(part, true, r, j, 0.72, 0.62)
			add(part, true, j, ft, 0.62, 0.55)
			continue
		}
		r := at(hip, 0, -0.7, rp)
		r.z = huskyRest[i].z
		mu, mw := rot2(0, huskyMeta, p.meta)
		hock := hv3{f.u + mu, f.w + mw, f.z}
		j, hk := huskyIK(r, hock, huskyThigh, huskyShin, true)
		if p.splay != 0 || p.hindOut != 0 {
			// Sitting, its feet set out and its stifles turned out (its haunches spread): the
			// same two bones in 3D, the stifle swung out round the hip-to-hock line.
			sp := p.splay
			if float64(side*p.tailCurl) > 0 {
				sp = float64(sp * huskyTuck) // (its tail's side tucked in, its tail curled round it)
			}
			j, hk = huskyIK3(r, hock, hv3{1, 1, 0}, huskyThigh, huskyShin, float64(-side*sp))
		}
		add(part, false, r, j, 0.8, 0.65)
		// The thigh's muscle, its coat dark outside like its haunch (sitting, the round of it
		// on the snow, the stifle forward).
		add(huskyHaunch, false, r, hv3{lerpF(r.u, j.u, 0.7), lerpF(r.w, j.w, 0.7), lerpF(r.z, j.z, 0.7)}, 1.35, 1.0)
		add(part, false, j, hk, 0.62, 0.55)
		add(part, false, hk, hv3{hk.u - mu, hk.w - mw, f.z}, 0.55, 0.5)
	}
	side = 0
	// The tail: fixed segments from the rump, each turned a little from the last: up and
	// forward (curling over the rump), or past its root lying along the snow and curling round
	// to the near side; the wag swings the whole of it to and fro about its root.
	tp := at(hip, -1.6, 1.4, rp)
	a := rp + p.tail0
	for i := 0; i < 5; i++ {
		ai := a
		if i > 0 {
			ai = lerpF(a, math.Pi-0.2, p.tailLie) // (lying, its tip turned up a little)
		}
		sa, ca := mbSinCos(ai)
		sb, cb := mbSinCos(float64(float64(i)*p.tailCurl) + p.tailYaw + p.tailSide)
		h := float64(huskyTailL * ca)
		nx := hv3{tp.u + float64(h*cb), tp.w + float64(huskyTailL*sa), tp.z - float64(h*sb)}
		ra, rb := float64(1.3-float64(0.07*float64(i))), float64(1.3-float64(0.07*float64(i+1))) // bushy
		add(huskyTail, false, tp, nx, ra, rb)
		tp = nx
		a -= p.tailK
	}
	return bs
}

// --- Its way across the snow -------------------------------------------------------------

// The snow's ground: x as on the canvas, z towards us in dots (a dot nearer us is huskyTilt
// dots lower on the canvas). Its ways are smooth curves through a few points: straight runs
// joined by rounded corners, so it heads where it's going.
type hp2 struct{ x, z float64 }

type huskyPiece struct {
	a, c, b hp2
	quad    bool
}

type huskySmp struct {
	s     float64
	piece int
	t     float64
}

type huskyPath struct {
	pieces []huskyPiece
	smp    []huskySmp
	L      float64
	lDoor  float64 // the first run's length: out of the doorway, towards us
}

func (pc huskyPiece) at(t float64) (hp2, hp2) {
	if !pc.quad {
		return hp2{pc.a.x + float64((pc.b.x-pc.a.x)*t), pc.a.z + float64((pc.b.z-pc.a.z)*t)}, hp2{pc.b.x - pc.a.x, pc.b.z - pc.a.z}
	}
	u := 1 - t
	p := hp2{
		float64(float64(u*u)*pc.a.x) + float64(float64(2*u*t)*pc.c.x) + float64(float64(t*t)*pc.b.x),
		float64(float64(u*u)*pc.a.z) + float64(float64(2*u*t)*pc.c.z) + float64(float64(t*t)*pc.b.z),
	}
	d := hp2{
		float64(float64(2*u)*(pc.c.x-pc.a.x)) + float64(float64(2*t)*(pc.b.x-pc.c.x)),
		float64(float64(2*u)*(pc.c.z-pc.a.z)) + float64(float64(2*t)*(pc.b.z-pc.c.z)),
	}
	return p, d
}

func newHuskyPath(pts []hp2) huskyPath {
	var hp huskyPath
	mid := func(i int) hp2 { return hp2{(pts[i].x + pts[i+1].x) / 2, (pts[i].z + pts[i+1].z) / 2} }
	n := len(pts)
	hp.pieces = append(hp.pieces, huskyPiece{a: pts[0], b: mid(0)})
	for i := 1; i < n-1; i++ {
		hp.pieces = append(hp.pieces, huskyPiece{a: mid(i - 1), c: pts[i], b: mid(i), quad: true})
	}
	hp.pieces = append(hp.pieces, huskyPiece{a: mid(n - 2), b: pts[n-1]})
	s := 0.0
	for k, pc := range hp.pieces {
		steps := 1
		if pc.quad {
			steps = 16
		}
		prev, _ := pc.at(0)
		hp.smp = append(hp.smp, huskySmp{s, k, 0})
		for i := 1; i <= steps; i++ {
			t := float64(i) / float64(steps)
			q, _ := pc.at(t)
			s += math.Hypot(q.x-prev.x, q.z-prev.z)
			hp.smp = append(hp.smp, huskySmp{s, k, t})
			prev = q
		}
		if k == 0 {
			hp.lDoor = s
		}
	}
	hp.L = s
	return hp
}

// at is the point s along the way, and the way's heading there (a unit vector); beyond either
// end it carries straight on.
func (hp huskyPath) at(s float64) (hp2, hp2) {
	unit := func(d hp2) hp2 {
		l := math.Max(1e-9, math.Hypot(d.x, d.z))
		return hp2{d.x / l, d.z / l}
	}
	if s <= 0 || s >= hp.L {
		pc, t, e := hp.pieces[0], 0.0, s
		if s > 0 {
			pc, t, e = hp.pieces[len(hp.pieces)-1], 1, s-hp.L
		}
		p, d := pc.at(t)
		d = unit(d)
		return hp2{p.x + float64(e*d.x), p.z + float64(e*d.z)}, d
	}
	for i := 0; i+1 < len(hp.smp); i++ {
		a, b := hp.smp[i], hp.smp[i+1]
		if a.piece != b.piece || s > b.s {
			continue
		}
		f := (s - a.s) / math.Max(1e-9, b.s-a.s)
		p, d := hp.pieces[a.piece].at(lerpF(a.t, b.t, f))
		return p, unit(d)
	}
	p, d := hp.pieces[len(hp.pieces)-1].at(1)
	return p, unit(d)
}

// ground and screen convert between the canvas and the snow's ground.
func (v iceView) ground(x, y float64) hp2 { return hp2{x, (y - v.huskySpotY()) / huskyTilt} }
func (v iceView) screen(g hp2) (float64, float64) {
	return g.x, v.huskySpotY() + float64(g.z*huskyTilt)
}

// huskySpotX is where it stands beside him: between the lantern and his igloo-side edge (a
// little further from him where it keeps its minimum size).
func (v iceView) huskySpotX() float64 {
	return math.Round(v.fx - float64(v.dir*(float64(20.5*v.k)+float64(10*huskyGrow(v.k)))))
}

// huskySpotY: its feet a dot or so up the ice from his hem.
func (v iceView) huskySpotY() float64 { return v.by - math.Round(v.k) }

// huskyFull is the dog's size out on the snow, in dots a dog unit, and huskyGrow how much
// that's over its size at the layout's scale (0 but in narrow layouts).
func huskyFull(k float64) float64 { return math.Max(float64(huskyScale*k), huskyMinSc) }
func huskyGrow(k float64) float64 { return huskyFull(k) - float64(huskyScale*k) }

// huskyOut is its way out: from inside the doorway straight out towards us, then round and
// across the snow to its spot beside him, coming in level.
func (v iceView) huskyOut() huskyPath {
	k, sx, sy := v.k, v.huskySpotX(), v.huskySpotY()
	return newHuskyPath([]hp2{
		v.ground(v.ox, v.ob),
		v.ground(v.ox+float64(v.dir*float64(2*k)), v.ob+float64(3*k)),
		v.ground(sx-float64(v.dir*float64(8*k)), sy),
		v.ground(sx, sy),
	})
}

// huskyBack is its way back, from the doorway's end (it's walked from its spot back to the
// door): from its spot it trots on a step, curves round towards us and back the other way,
// and so home, last of all straight away from us into the doorway.
func (v iceView) huskyBack() huskyPath {
	k, sx, sy := v.k, v.huskySpotX(), v.huskySpotY()
	p2 := v.ground(sx, sy)
	fwd, deep := float64(4*k), float64(6*k)
	return newHuskyPath([]hp2{
		v.ground(v.ox, v.ob),
		v.ground(v.ox+float64(v.dir*float64(2*k)), v.ob+float64(3*k)),
		{p2.x - float64(v.dir*float64(4*k)), p2.z + deep},
		{p2.x + float64(v.dir*fwd), p2.z + deep},
		{p2.x + float64(v.dir*fwd), p2.z},
		p2,
	})
}

// --- How fast it goes -----------------------------------------------------------------------

// huskyWalk is a walk along a way from the doorway: unhurried out of the doorway (the first
// run), then picking up to a trot and slowing to a stop at the end.
type huskyWalk struct {
	L, ld, vs, vt      float64
	ta, t2, tb, t4, tc float64
	T                  float64
	stride             float64 // a stride, fitted so the walk ends with its feet square
}

func (v iceView) huskyWalkOf(hp huskyPath, ld float64) huskyWalk {
	w := huskyWalk{L: hp.L, ld: ld, vt: float64(huskySpeed * v.k)}
	w.vs = float64(huskySlow * w.vt)
	w.ta, w.tb, w.tc = 0.5, 0.6, huskyAccel
	s1 := float64(w.vs*w.ta) / 2
	w.t2 = math.Max(0, (w.ld-s1)/w.vs)
	sb := float64((w.vs+w.vt)*w.tb) / 2
	sc := float64(w.vt*w.tc) / 2
	w.t4 = math.Max(0, (w.L-s1-float64(w.vs*w.t2)-sb-sc)/w.vt)
	w.T = w.ta + w.t2 + w.tb + w.t4 + w.tc
	s0 := float64(huskyStride * huskyFull(v.k) / huskyScale)
	w.stride = 2 * w.L / math.Max(1, math.Round(2*w.L/s0))
	return w
}

// huskyWalkOut is its walk out: unhurried out of the doorway, then a trot to its spot.
func (v iceView) huskyWalkOut() huskyWalk {
	hp := v.huskyOut()
	return v.huskyWalkOf(hp, hp.lDoor)
}

// huskyWalkBack is its walk home (along huskyBack from its far end): unhurried round its turn,
// then a trot, slowing into the doorway.
func (v iceView) huskyWalkBack() huskyWalk {
	hp := v.huskyBack()
	u := hp.L
	for _, sm := range hp.smp {
		if sm.piece == len(hp.pieces)-3 { // the turn's second corner, back the other way
			u = sm.s
			break
		}
	}
	return v.huskyWalkOf(hp, hp.L-u)
}

// at is how far along it is t seconds in, and its pace (0..1 of a trot).
func (w huskyWalk) at(t float64) (float64, float64) {
	var s, vel float64
	switch {
	case t <= 0:
		return 0, 0
	case t < w.ta:
		vel = float64(w.vs*t) / w.ta
		s = float64(vel*t) / 2
	case t < w.ta+w.t2:
		vel = w.vs
		s = float64(w.vs*w.ta)/2 + float64(w.vs*(t-w.ta))
	case t < w.ta+w.t2+w.tb:
		u := t - w.ta - w.t2
		vel = w.vs + float64((w.vt-w.vs)*u)/w.tb
		s = float64(w.vs*w.ta)/2 + float64(w.vs*w.t2) + float64((w.vs+vel)*u)/2
	case t < w.T-w.tc:
		u := t - w.ta - w.t2 - w.tb
		vel = w.vt
		s = float64(w.vs*w.ta)/2 + float64(w.vs*w.t2) + float64((w.vs+w.vt)*w.tb)/2 + float64(w.vt*u)
	case t < w.T:
		r := w.T - t
		vel = float64(w.vt*r) / w.tc
		s = w.L - float64(vel*r)/2
	default:
		return w.L, 0
	}
	return s, vel / w.vt
}

// --- The visit's beats --------------------------------------------------------------------

// huskyBeats is when the visit's beats fall, in seconds from its start.
type huskyBeats struct {
	walk                                                 float64 // the walk out's length (s)
	outEnd, sitFrom, sitAt, upFrom, upAt, turnFrom, back float64
	goneFrom                                             float64
	frontFrom, sideFrom                                  float64 // it turns to face us (and back) from these
}

func (v iceView) huskyBeats(hv huskyVisit) huskyBeats {
	var b huskyBeats
	b.walk = v.huskyWalkOut().T
	b.outEnd = huskyAppear + b.walk
	b.sitFrom = b.outEnd + 5 + float64(4*hv.h(3))
	b.sitAt = b.sitFrom + huskyDown
	b.goneFrom = hv.stay - huskyAppear
	b.back = b.goneFrom - v.huskyWalkBack().T // it sets off back, turning as it goes
	b.turnFrom = b.back
	b.upAt = b.back - huskyStand
	b.upFrom = b.upAt - huskyDown
	b.frontFrom = b.sitFrom - huskyTurn - 0.15
	b.sideFrom = b.upAt + 0.1
	return b
}

// huskyMoment is the dog at a moment of its visit.
type huskyMoment struct {
	x, y     float64 // its middle, at its feet (dots)
	sc       float64 // dots a dog unit
	yaw      float64 // its heading on the snow (0 to the right, π/2 towards us)
	pose     huskyPose
	feet     [4]hv3  // its feet (dog units)
	fur      float64 // how much of its coat shows (0 a dark shape against the glow … 1)
	presence float64 // how much of that dark shape shows (it gathers out of the glow, and goes)
	out      bool    // out of the doorway (else partly inside it, seen through the opening)
	reveal   float64 // how far round the opening it shows, stepping out (1.25 the opening)
}

func huskyEase(t float64) float64 { return chrSmooth(0, 1, t) }

func (v iceView) huskyMoment(hv huskyVisit) huskyMoment {
	b := v.huskyBeats(hv)
	t := hv.t
	m := huskyMoment{presence: 1, fur: 1, feet: huskyRest}
	full := huskyFull(v.k)
	// Where on which way, how far from the doorway, and walking (how far it's come and how fast).
	hp := v.huskyOut()
	back := false
	var s, pace, walked float64
	var w huskyWalk
	switch {
	case t < huskyAppear: // its shape gathers in the glow
		m.presence = chrSmooth(0, huskyAppear, t)
	case t < b.outEnd:
		w = v.huskyWalkOut()
		s, pace = w.at(t - huskyAppear)
		walked = s
	case t < b.back:
		s = hp.L
	default:
		hp, back = v.huskyBack(), true
		w = v.huskyWalkBack()
		d, p := w.at(t - b.back) // how far it's come from its spot
		s, pace, walked = w.L-d, p, d
		if t >= b.goneFrom {
			s, pace, walked = 0, 0, w.L
			m.presence = 1 - chrSmooth(0, huskyAppear, t-b.goneFrom)
		}
	}
	pos, head := hp.at(s)
	if back {
		head = hp2{-head.x, -head.z}
	}
	m.yaw = math.Atan2(head.z, head.x)
	m.x, m.y = v.screen(pos)
	// Near the door it's smaller (further off) and a dark shape: it takes on its coat as it
	// steps out of the doorway. (In the doorway it's to the layout's scale; out on the snow it
	// keeps its minimum size.)
	l0 := hp.lDoor
	m.sc = lerpF(float64(0.45*float64(huskyScale*v.k)), full, chrSmooth(0, l0+float64(4*v.k), s))
	m.fur = chrSmooth(float64(0.3*l0), l0+float64(4*v.k), s)
	// Inside, it's seen only through the opening; stepping out, more of it shows round the
	// arch's edge, a little at a time, until it's clear of the doorway.
	z := m.y - v.ob
	m.reveal = 1.25 + float64(2.5*chrSmooth(float64(0.4*v.k), float64(2.6*v.k), z))
	m.out = z >= float64(2.6*v.k)
	// The pose: standing, sitting and between, eased; then its small life while it waits.
	sit := 0.0
	switch {
	case t >= b.sitFrom && t < b.upFrom:
		sit = huskyEase((t - b.sitFrom) / huskyDown)
	case t >= b.upFrom && t < b.upAt:
		sit = 1 - huskyEase((t-b.upFrom)/huskyDown)
	}
	// Stopped, it stands at ease (its tail let down) until it's about to set off again.
	ease := float64(chrSmooth(b.outEnd+0.3, b.outEnd+1.8, t) * (1 - chrSmooth(b.upAt, b.back, t)))
	p := lerpPose(lerpPose(huskyStandPose, huskyEasePose, ease), huskySitPose, sit)
	// (Its tail curls round to its side early, sitting down, so it never sweeps out behind.)
	curl := chrSmooth(0, 0.5, sit)
	// (Facing us, round to his side of it, away from the lantern.)
	p.tailCurl, p.tailSide = float64(float64(huskySitPose.tailCurl*curl)*-v.dir), float64(float64(huskySitPose.tailSide*curl)*-v.dir)
	if t >= b.outEnd && t < b.upFrom {
		// (Eased in once it's stopped, and settled again before it gets up.)
		in := float64(chrSmooth(b.outEnd, b.outEnd+0.6, t) * (1 - chrSmooth(b.upFrom-0.8, b.upFrom, t)))
		p = lerpPose(p, hv.life(p, t, b), in)
	}
	// Sitting, its hind feet step forward under it and out a little (a small lift, not a slide).
	for i := 2; i < 4; i++ {
		m.feet[i].u += p.hindFwd
		m.feet[i].z += math.Copysign(p.hindOut, huskyRest[i].z)
		lift := float64(0.6 * math.Sin(float64(math.Pi*clampF(p.hindFwd/huskySitPose.hindFwd, 0, 1))))
		m.feet[i].w += lift
	}
	if t >= b.frontFrom && t < b.back {
		// It turns where it stands to face us (to sit), and back again (to go): its feet step
		// round in diagonal pairs, each planted on the snow until it lifts.
		side, front := m.yaw, float64(math.Pi/2)+float64(0.18*v.dir)
		from, to, at := side, front, t-b.frontFrom
		if t >= b.sideFrom {
			from, to, at = front, side, t-b.sideFrom
		}
		q := math.Min(at/huskyTurn, 1)
		m.yaw = lerpF(from, to, huskyEase(q))
		if q < 1 {
			fs, fc := mbSinCos(from)
			ts, tc := mbSinCos(to)
			ys, yc := mbSinCos(m.yaw)
			for i, r := range huskyRest {
				s0 := 0.0
				if huskyPhase[i] > 0 {
					s0 = 0.5
				}
				sw := clampF((q-s0)/0.5, 0, 1)
				e := huskyEase(sw)
				X := lerpF(float64(r.u*fc)-float64(r.z*fs), float64(r.u*tc)-float64(r.z*ts), e)
				Z := lerpF(float64(r.u*fs)+float64(r.z*fc), float64(r.u*ts)+float64(r.z*tc), e)
				m.feet[i] = hv3{float64(X*yc) + float64(Z*ys), float64(0.5 * math.Sin(float64(math.Pi*sw))), float64(Z*yc) - float64(X*ys)}
			}
		}
	}
	if w.L > 0 && (t < b.outEnd || t >= b.back) && t < b.goneFrom {
		// The trot: each foot planted where it came down until it lifts and swings to its next
		// place, so no foot slides while it's on the snow; the body rides a little higher
		// between footfalls.
		g := walked/w.stride + 0.25
		lift := chrSmooth(0, 0.3, pace)
		fwdOf := func(d float64) (hp2, hp2) { // where it is, and facing, having walked d
			q, h := hp.at(d)
			if back {
				q, h = hp.at(w.L - d)
				h = hp2{-h.x, -h.z}
			}
			return q, h
		}
		place := func(i int, n float64) hp2 { // where foot i comes down the n-th time (n whole):
			// under its shoulder or hip as they'll be halfway through its time on the snow
			d := float64((n - huskyPhase[i]) * w.stride)
			q, h := fwdOf(d)
			r := huskyRest[i]
			ru, rz := float64(r.u*full), float64(r.z*full)
			return hp2{q.x + float64(ru*h.x) - float64(rz*h.z), q.z + float64(ru*h.z) + float64(rz*h.x)}
		}
		for i := range m.feet {
			q := g + huskyPhase[i]
			n := math.Floor(q)
			c := q - n
			f, hgt := place(i, n), 0.0
			if c >= 0.5 {
				// Swinging: carried along the way (round a corner, round it) to the next place.
				u := (c - 0.5) / 0.5
				f = place(i, n+huskyEase(u))
				hgt = float64(float64(huskyLift*lift) * math.Sin(float64(u*math.Pi)))
			}
			// Into the dog's own frame.
			dx, dz := f.x-pos.x, f.z-pos.z
			m.feet[i] = hv3{(float64(dx*head.x) + float64(dz*head.z)) / full, hgt, (float64(dz*head.x) - float64(dx*head.z)) / full}
		}
		ca := wrapModF(g, 1)
		p.sw += float64(float64(0.35*pace) * (0.5 + float64(0.5*math.Cos(float64(4*math.Pi*ca)))))
	}
	// Its head turns to us as much as it's posed to, or up to him; never more than a dog can.
	him := 0.0
	if v.dir < 0 {
		him = math.Pi
	}
	us, at := clampF(math.Remainder(math.Pi/2-m.yaw, 2*math.Pi), -p.headYaw, p.headYaw), math.Remainder(him-m.yaw, 2*math.Pi)
	p.headYaw = clampF(lerpF(us, at, p.atHim), -1.1, 1.1)
	m.pose = p
	return m
}

// glance is how much, sat facing us, it's looking round at us (0…1): two or three glances of
// 3 to 6 s through its sit, never more than a fifth of it, each turning over most of a second.
func (hv huskyVisit) glance(t float64, b huskyBeats) float64 {
	from, to := b.sitAt+2, b.upFrom-2 // (settled first, and before it gets up)
	d := to - from
	if d <= 0 {
		return 0
	}
	n := 2 + int(2*hv.h(40)) // two or three
	if float64(float64(n)*7) > d {
		n = max(1, int(d/7))
	}
	g, seg := 0.0, d/float64(n)
	for i := 0; i < n; i++ {
		l := math.Min(3+float64(3*hv.h(41+uint32(2*i))), float64(0.2*d)/float64(n))
		a := from + float64(float64(i)*seg) + float64((seg-l)*hv.h(42+uint32(2*i)))
		g = math.Max(g, chrSmooth(a, a+0.8, t)*(1-chrSmooth(a+l-0.8, a+l, t)))
	}
	return g
}

// life is the small life of a dog waiting: now and then it looks up at him (else at the hole),
// twitches an ear, or wags its tail; each eased in and out, small.
func (hv huskyVisit) life(p huskyPose, t float64, b huskyBeats) huskyPose {
	// Where it looks: a new glance every 6 s, turning over most of a second.
	const lookEvery = 6.0
	n := math.Floor(t / lookEvery)
	up := func(n float64) float64 {
		if n*lookEvery < b.outEnd+2 || hash01(int(n), hv.salt+20) >= 0.45 {
			return 0
		}
		return 1
	}
	lk := lerpF(up(n-1), up(n), chrSmooth(0, 0.8, t-float64(n*lookEvery)))
	// Sat facing us, it looks up at him, but for a glance or two round at us.
	lk = lerpF(lk, 1-hv.glance(t, b), chrSmooth(b.sitFrom, b.sitAt, t))
	p.head -= float64(0.55 * lk)
	p.atHim = lk
	p.neck += float64(0.12 * lk)
	p.ear += float64(0.15 * lk)
	// An ear twitch: a slot every 4 s, about a third of them.
	const earEvery = 4.0
	if e := math.Floor(t / earEvery); hash01(int(e), hv.salt+21) < 0.35 {
		at := t - float64(e*earEvery) - float64(1+float64(2*hash01(int(e), hv.salt+22)))
		if at > 0 && at < 0.5 {
			sn, _ := mbSinCos(float64(at / 0.5 * math.Pi))
			p.ear += float64(0.55 * float64(sn*sn))
		}
	}
	// A wag: a slot every 10 s, half of them, a few seconds of it.
	const wagEvery = 10.0
	if g := math.Floor(t / wagEvery); hash01(int(g), hv.salt+23) < 0.5 {
		at := t - float64(g*wagEvery) - float64(2*hash01(int(g), hv.salt+24))
		if at > 0 && at < 3 {
			env := float64(chrSmooth(0, 0.6, at) * (1 - chrSmooth(2.3, 3, at)))
			p.tailYaw += float64(float64(0.5*env) * math.Sin(float64(at*2.2*2*math.Pi)))
		}
	}
	return p
}

// --- Seeing it --------------------------------------------------------------------------------

// huskyGrid is the dog's dots over its box: which part each is on, its coat, and how its
// surface there faces the lamplight and the moon.
type huskyGrid struct {
	x0, y0, w, h int
	ox, oy       int
	part         []uint8
	dark         []bool
	front        []bool
	warm, moon   []float32 // the surface's facing the lamplight, and the moon (-1..1)
	up, across   []float32 // …and up, and across the canvas (+1 right)
}

func (g *huskyGrid) at(x, y int) uint8 {
	x -= g.x0
	y -= g.y0
	if x < 0 || y < 0 || x >= g.w || y >= g.h {
		return huskyOff
	}
	return g.part[y*g.w+x]
}

// huskyLights are the lamplight's and the moon's directions (x right, up, towards us) where
// the group reads left to right; mirrored they swap sides.
func huskyLights(dir float64) ([3]float64, [3]float64) {
	n := func(a, b, c float64) [3]float64 {
		l := math.Sqrt(float64(a*a) + float64(b*b) + float64(c*c))
		return [3]float64{a / l, b / l, c / l}
	}
	return n(-dir, 0.35, 0.6), n(float64(0.5*dir), 0.75, 0.45)
}

// grid samples the dog at every dot of its box, its middle snapped to a whole dot.
func (m huskyMoment) grid(dir float64) *huskyGrid {
	bs := huskyBuild(m.pose, m.feet)
	sy, cy := mbSinCos(m.yaw)
	ox, oy := roundInt(m.x), roundInt(m.y)
	type proj struct{ x, up, d float64 }
	pr := func(q hv3) proj {
		X := float64(float64(q.u*cy)-float64(q.z*sy)) * m.sc
		Z := float64(float64(q.u*sy)+float64(q.z*cy)) * m.sc
		W := float64(q.w * m.sc)
		return proj{X, W - float64(Z*huskyTilt), Z + float64(W*huskyTilt)}
	}
	type seen struct {
		a, b   proj
		ra, rb float64
	}
	ps := make([]seen, len(bs))
	lo, hi := [2]float64{1e9, 1e9}, [2]float64{-1e9, -1e9}
	for i, bl := range bs {
		a, b := pr(bl.a), pr(bl.b)
		ps[i] = seen{a, b, float64(bl.ra * m.sc), float64(bl.rb * m.sc)}
		r := math.Max(ps[i].ra, ps[i].rb)
		lo[0], hi[0] = math.Min(lo[0], math.Min(a.x, b.x)-r), math.Max(hi[0], math.Max(a.x, b.x)+r)
		lo[1], hi[1] = math.Min(lo[1], math.Min(a.up, b.up)-r), math.Max(hi[1], math.Max(a.up, b.up)+r)
	}
	g := &huskyGrid{x0: ox + int(math.Floor(lo[0])) - 1, y0: oy - int(math.Ceil(hi[1])) - 1, ox: ox, oy: oy}
	g.w = ox + int(math.Ceil(hi[0])) + 2 - g.x0
	g.h = oy - int(math.Floor(lo[1])) + 2 - g.y0
	n := g.w * g.h
	g.part, g.dark, g.front = make([]uint8, n), make([]bool, n), make([]bool, n)
	g.warm, g.moon, g.up, g.across = make([]float32, n), make([]float32, n), make([]float32, n), make([]float32, n)
	lw, lm := huskyLights(dir)
	for j := 0; j < g.h; j++ {
		py := float64(oy - (g.y0 + j))
		for i := 0; i < g.w; i++ {
			px := float64(g.x0 + i - ox)
			best, bd := -1, -1e9
			var bn [3]float64
			for k, q := range ps {
				du, dv := q.b.x-q.a.x, q.b.up-q.a.up
				l2 := float64(du*du) + float64(dv*dv)
				t := 0.0
				if l2 > 1e-9 {
					t = clampF((float64((px-q.a.x)*du)+float64((py-q.a.up)*dv))/l2, 0, 1)
				}
				cx, cv := q.a.x+float64(t*du), q.a.up+float64(t*dv)
				r := lerpF(q.ra, q.rb, t)
				ex, ev := px-cx, py-cv
				d2 := float64(ex*ex) + float64(ev*ev)
				if d2 > float64(r*r) {
					continue
				}
				h := math.Sqrt(float64(r*r) - d2)
				dep := lerpF(q.a.d, q.b.d, t) + h
				// Nothing of it below the snow: sitting, its rump rests flat on it.
				if bs[k].part != huskyLeg && float64(py+float64(dep*huskyTilt)) < 0 {
					continue
				}
				if dep > bd {
					best, bd = k, dep
					bn = [3]float64{ex / r, ev / r, h / r}
				}
			}
			if best < 0 {
				continue
			}
			idx := j*g.w + i
			bl := bs[best]
			g.part[idx], g.front[idx] = bl.part, bl.front
			if bl.part == huskyLeg && float64(bl.side*cy) < -0.3 {
				g.part[idx] = huskyLegFar // a leg on its far side
			}
			// The surface's facing in the dog's own frame: forward, up, across.
			nu := float64(bn[0]*cy) + float64(bn[2]*sy)
			nw := bn[1]
			g.dark[idx] = huskyCoatDark(bl.part, nu, nw)
			g.warm[idx] = float32(float64(bn[0]*lw[0]) + float64(bn[1]*lw[1]) + float64(bn[2]*lw[2]))
			g.moon[idx] = float32(float64(bn[0]*lm[0]) + float64(bn[1]*lm[1]) + float64(bn[2]*lm[2]))
			g.up[idx], g.across[idx] = float32(nw), float32(bn[0])
		}
	}
	return g
}

// huskyCoatDark is whether its coat is the dark grey where part's surface faces (nu forward,
// nw up): its back and the top of its haunches, its cap, ears and the back of its neck; the
// rest (its mask, chest, throat, belly and legs) is white, and its tail a paler grey.
func huskyCoatDark(part uint8, nu, nw float64) bool {
	switch part {
	case huskyBody:
		return nw > -0.15
	case huskyHaunch:
		return nw > -0.05
	case huskyChest:
		return nw > 0.35 && nu < 0.5
	case huskyNeck:
		return nw > 0.1 || nu < -0.35
	case huskyHead: // its cap; its face (its mask) white
		return nw > 0.45 || (nw > 0.2 && nu < 0.3)
	case huskyEar:
		return true
	}
	return false
}

// huskyInDoor reports whether dot (x, y) is in the doorway's opening (the glow and the dark
// rim inside the arch: reveal 1.25), or that much wider, where the dog shows stepping out.
func (v iceView) huskyInDoor(x, y int, reveal float64) bool {
	dx, dy := float64(x)-v.ox, v.ob-float64(y)
	return dy >= -float64(1+float64(3*(reveal-1.25))) && math.Hypot(dx/float64(0.16*v.gr), math.Max(0, dy)/float64(0.29*v.gr)) <= reveal
}

// drawHusky draws the dog, if it's out: a dark dot of knockout round it once it's out of the
// doorway, then its coat, lit like him: a warm fill from the igloo and the lantern on its head
// and shoulders, the moon's cool light on its far side.
func (v iceView) drawHusky(c *dotCanvas, st ambientState) {
	hv := iceHuskyVisit(st)
	if !hv.on {
		return
	}
	if m := v.huskyMoment(hv); m.presence > 0 {
		v.drawHuskyAt(c, m)
	}
}

// drawHuskyAt draws the dog at moment m.
func (v iceView) drawHuskyAt(c *dotCanvas, m huskyMoment) {
	g := m.grid(v.dir)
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
	// Out on the snow it wins any cell it touches, so it never thins against the arch, the
	// spill or the lantern's pool; in the doorway it shares cells with the glow, and stepping
	// out it takes them a few dots at a time (so its shape never jumps out of the glow at once).
	take := clampF((m.reveal-1.25)/2.5*2-1, 0, 1)
	for j := 0; j < g.h; j++ {
		for i := 0; i < g.w; i++ {
			k := j*g.w + i
			part := g.part[k]
			x, y := g.x0+i, g.y0+j
			if part == huskyOff || !show(x, y) {
				continue
			}
			// Its own still grain, so its coat and its shape's edges don't shimmer as it moves.
			grain := iceHash(x-g.ox, y-g.oy, huskySalt+30)
			if m.presence < 1 && grain >= m.presence {
				continue
			}
			v.block(x, y)
			if grain >= m.fur || part == huskyEye {
				c.clear(x, y) // still a dark shape against the glow (or its eye)
				continue
			}
			edge := g.at(x-1, y) == huskyOff || g.at(x+1, y) == huskyOff || g.at(x, y-1) == huskyOff
			warm, moon := float64(g.warm[k]), float64(g.moon[k])
			lit := warm > 0.55 && g.front[k] && part != huskyMuzzle // (its mask stays white)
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
				case moon < -0.2:
					mat = matIceHuskyDarkShade
				}
			case part == huskyLegFar:
				mat = matIceHuskyWhiteShade
			default:
				mat = matIceHuskyWhite
				switch {
				case lit:
					mat = matIceHuskyWhiteLit
				case moon < -0.3:
					mat = matIceHuskyWhiteShade
				}
			}
			if edge {
				switch {
				case warm > 0.3 && g.front[k] && part != huskyLegFar && part != huskyEar && part != huskyMuzzle:
					mat = matIceHuskyRim // the lamplight catching its edge
				case moon > 0.45 && g.up[k] > 0.2 && float64(float64(g.across[k])*v.dir) > 0.35 && part != huskyEar:
					mat = matIceHuskyMoonRim // the moon, on its far side
				}
			}
			ink := uint8(inkNear)
			if m.out || iceHash(x-g.ox, y-g.oy, huskySalt+33) < take {
				ink = inkHero
			}
			iceSet(c, x, y, ink, mat)
		}
	}
}
