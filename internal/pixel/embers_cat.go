package pixel

import (
	"math"
	"sync"
)

// /pixel embers' cat. Now and then a slender cat comes in out of the dark to the fire. It's
// first seen far back on one side, small and barely there, a faint rim of firelight on it, and
// walks down and in towards the flames, growing and warming as it comes: from far out and back
// on either side, angling in to the fire's flank, or from just behind it, nearly straight
// towards us. It faces the way it walks, so coming in from far back we see it head on or three
// quarters: its round head and two ears first, its chest and front legs stepping in turn under
// them, its tail carried low behind it (its hooked tip just showing past its head); side on and
// going away, its tail straight up with the tip hooked over. By the fire it stops, turns where
// it stands (to face us, or turned a little to the flames), sits down, its two ears apart, its
// haunches spread and its tail round its feet, and gazes into the fire, then curls up and naps
// for two or three minutes, breathing slowly, now and then twitching an ear or flicking the tip
// of its tail.
// Then it gets up, turns away, and walks off back into the dark, its back and tail to us,
// shrinking and dimming as it goes, often another way than it came.
//
// The ground is seen from a little above: further back is further up the screen and smaller,
// its size halving about half way up the band; seen from low down, about a cat's eye height,
// so the higher a part of it is, the less it rises with depth (coming towards us its head is
// its top, not its back and tail behind it). The cat is a small rigid model (like the
// husky's in /pixel icefish): a skeleton of fixed-length bones with round parts on it, posed
// by its joints' angles (standing, sitting, curled and between, nothing stretches), turned to
// its heading on the ground, and seen from a little above; each dot shows whichever part is
// nearest us there. Walking, each foot stays planted on the ground where it came down until
// it lifts and swings to its next place, so nothing slides. Where there's room to nap but not
// to walk (a narrow window), it gathers out of the dark where it stops, and goes the same way.
//
// It's lit by the fire alone: the side facing the flames warm, its far side dark, a bright rim
// along its edge facing them; its outline faint all round, so out in the dark it's a dim small
// cat, not a smudge. Its cells are
// its own: nothing else in the scene draws into them.
//
// When it comes is a function of the real-time clock alone (st.drift) and the seed: typing
// never hurries it, Enter never moves it. Each slot of real time holds at most one whole
// visit, and the slot's hash says whether the cat comes, when, for how long, which way, and in
// which coat. embersCatVisit is the one place that's decided, for the picture, the notes and
// the tests alike; catSpot lays the visit out in the room the scene leaves it.

const (
	catSalt        = 0xCA7F1E
	catSecPerDrift = 3.0   // real seconds per unit of drift (0.04 a 120 ms tick)
	catSlotSecs    = 480.0 // each slot of real time holds at most one visit…
	catChance      = 0.9   // …and this share of slots get one
	catSlotEdge    = 6.0   // seconds kept clear at each end of a slot
	catMaskLog     = 255   // fireMask.log's mark for a dot the cat covers (no log's index)
)

// Where a visit is.
const (
	catGone = iota
	catArriving
	catNapping
	catLeaving
)

// catVisit is where the current visit is.
type catVisit struct {
	stage              int     // catGone, catArriving, catNapping, catLeaving
	t                  float64 // seconds into the stage
	arrive, nap, leave float64 // the stages' lengths, in seconds
	slot               int
	salt               uint32
	right              bool // the side of the fire it would rather nap on
	ginger             bool // a ginger coat (else a dark one)
}

// The stages' lengths: the walks in from far back and out again take most of the arrival and
// the departure.
const (
	catArriveLeast, catArriveMore = 26.0, 6.0
	catNapLeast, catNapMore       = 120.0, 60.0
	catLeaveLeast, catLeaveMore   = 22.0, 5.0
)

// catPlan is slot's visit, if it has one: the visit (its stage unset) and when it starts,
// seconds into the slot.
func catPlan(slot int, salt uint32) (catVisit, float64, bool) {
	if hash01(slot, salt) >= catChance {
		return catVisit{}, 0, false
	}
	v := catVisit{
		slot: slot, salt: salt,
		arrive: catArriveLeast + float64(catArriveMore*hash01(slot, salt+1)),
		nap:    catNapLeast + float64(catNapMore*hash01(slot, salt+2)),
		leave:  catLeaveLeast + float64(catLeaveMore*hash01(slot, salt+3)),
		right:  hash01(slot, salt+5) < 0.5,
		ginger: hash01(slot, salt+6) < 0.65,
	}
	free := catSlotSecs - 2*catSlotEdge - v.arrive - v.nap - v.leave
	return v, catSlotEdge + float64(free*hash01(slot, salt+4)), true
}

// embersCatVisit is the visit under way at the moment st (stage catGone when there's none).
func embersCatVisit(st ambientState) catVisit {
	sec := float64(st.drift * catSecPerDrift)
	slot := int(math.Floor(sec / catSlotSecs))
	v, start, ok := catPlan(slot, st.mix(catSalt))
	if !ok {
		return catVisit{}
	}
	t := wrapModF(sec, catSlotSecs) - start
	switch {
	case t < 0:
		return catVisit{}
	case t < v.arrive:
		v.stage, v.t = catArriving, t
	case t < v.arrive+v.nap:
		v.stage, v.t = catNapping, t-v.arrive
	case t < v.arrive+v.nap+v.leave:
		v.stage, v.t = catLeaving, t-v.arrive-v.nap
	default:
		return catVisit{}
	}
	return v
}

// h is the visit's own hash k: everything about its way in and out comes from these.
func (cv catVisit) h(k uint32) float64 { return hash01(cv.slot, cv.salt+k) }

// ---------------------------------------------------------------------------------------
// The cat: a small rigid model.
//
// In cat units (a dot a unit at its full size by the fire, scaled to the layout): u forward,
// w up from its feet, z across (+z its near side, facing right). Fine-boned, its head carried
// up on a short neck, a deep chest tucking up to a slim waist, a rounded haunch, legs with an
// elbow in front and a hock behind, small paws, upright triangle ears, and a long tail.

// catPose is the skeleton's free angles and the point it's hung from.
type catPose struct {
	sx, sw   float64 // the withers (the top of the shoulders)
	pitch    float64 // the spine's pitch at the shoulders (rad, front up)
	lumbar   float64 // how much more its loins pitch down to the hips (sitting, they curl under)
	bend     float64 // how far its spine curls round to its near side, each half (rad; curled up)
	neck     float64 // the neck's angle up from forward (rad)
	head     float64 // how far the muzzle points down from forward (rad)
	headYaw  float64 // how far its head turns to its near side (rad)
	ear      float64 // how far the ears lean back (rad)
	tail0    float64 // the tail's root angle from forward, past the loins' pitch (π/2 straight up, π straight back)
	tailK    float64 // how much it curves forward each segment (rad)
	hook     float64 // how much more each of its last three segments hooks over (rad)
	tailLie  float64 // how flat it lies past its root (0 carried … 1 along the ground)
	tailCurl float64 // how far it curls round to its near side each segment, lying (rad)
	tailSide float64 // how far round to its near side it starts, lying (rad)
	tailYaw  float64 // a flick: how far it swings to one side (rad)
	tailLean float64 // how far it leans over to its far side, carried up, its tip curling back in (rad)
	meta     float64 // how far the hind feet's long bones lean back from upright (rad)
	frontIn  float64 // how far back under it the front feet are set (units; sitting, curled)
	hindFwd  float64 // how far forward the hind feet are tucked (units)
	hindOut  float64 // how far out to either side they're set (units)
	frontOut float64 // how far in (−) or out the front feet are set (units)
	hips     float64 // how much wider (or narrower, −) its haunches spread across (a share of their breadth; sat on them)
	chestIn  float64 // how much narrower its chest is held across (a share of its breadth)
	seat     float64 // how far its haunches are lifted to sit on the ground (units)
}

// The skeleton's bones (units).
const (
	catSpine  = 10.0 // withers to hips: its back…
	catLoins  = 3.5  // …the last of it its loins
	catNeckL  = 3.0
	catArm    = 4.6 // a front leg's two bones
	catThigh  = 3.9 // a hind leg's three
	catShin   = 4.1
	catMeta   = 2.7
	catPaw    = 0.75 // a paw's middle, above the ground
	catTailL  = 1.4  // a tail segment
	catTailN  = 8
	catTailIn = 0.55 // how much its lean turns back in, each of its last four segments
)

var (
	// Standing and walking: level, its head up, its tail carried straight up with the tip
	// hooked over (a question mark).
	catStand = catPose{sx: 5.0, sw: 10.5, pitch: 0.02, neck: 0.8, head: 0.12, ear: 0.08, tail0: 1.72, tailK: 0.03, hook: 0.75, tailLean: -0.5, meta: 0.3, hips: -0.4, chestIn: 0.3}
	// Sitting up: its haunches round on the ground and its loins curled down to them, its front
	// legs straight under its chest, its head up, its hind legs folded (the long foot bone
	// flat on the ground), its tail lying round in front of its feet.
	catSit = catPose{sx: 2.0, sw: 9.9, pitch: 1.1, lumbar: 0.3, neck: 1.05, head: 0.2, ear: 0.08, tail0: 2.5, tailLie: 1, tailCurl: 0.45, tailSide: 1.2, meta: 1.4, frontIn: 1.0, hindFwd: 4.2, hindOut: 0.5, frontOut: -0.15, hips: 0.6, chestIn: 0.6, seat: 2.4}
	// Curled up: lying on its side's curve, its spine bent round, its head down and turned
	// round along its flank, its legs folded under it, its tail wrapped round the front.
	catCurl = catPose{sx: 4.2, sw: 4.4, pitch: -0.05, bend: 0.8, neck: -0.45, head: 0.6, headYaw: 1.3, ear: 0.5, tail0: 3.3, tailLie: 1, tailCurl: 0.5, tailSide: 1.5, meta: 1.5, frontIn: -1.5, hindFwd: 4.0}
)

// Sitting, it faces us turned this far towards the fire (rad; else square on, or nearly), and
// its head turns this much further to the flames: little enough that its two ears still stand
// apart, seen from where we are.
const (
	catFireSit  = 0.3
	catHeadTurn = 0.3
)

// carry sets how it carries its tail for the way it faces: coming towards us, lower, back over
// its rump, so that seen head on it stays behind it (its tip just showing past its head, three
// quarters on), not up between its ears; side on and going away, straight up with the tip
// hooked over.
func (m *catMoment) carry() {
	sy, _ := mbSinCos(m.yaw)
	up := 1 - m.pose.tailLie
	f := float64(chrSmooth(0.1, 0.95, sy) * float64(float64(up*up)*up))
	m.pose.tail0 += float64(f * catTailLow[0])
	m.pose.tailK += float64(f * catTailLow[1])
	m.pose.hook += float64(f * catTailLow[2])
}

// catTailLow is how much its tail's root angle, curve and hook change, carried low (facing us).
var catTailLow = [3]float64{0.9, -0.18, -0.15}

// The feet at rest (units): the near and far front, the near and far hind; and when each lifts
// in the walk (a cat's walk: near hind, near fore, far hind, far fore, a quarter apart).
var (
	catRest  = [4]hv3{{5.2, 0, 1.45}, {5.2, 0, -1.45}, {-5.0, 0, 1.5}, {-5.0, 0, -1.5}}
	catPhase = [4]float64{0.25, 0.75, 0, 0.5}
)

func lerpCatPose(a, b catPose, t float64) catPose {
	return catPose{
		sx: lerpF(a.sx, b.sx, t), sw: lerpF(a.sw, b.sw, t), pitch: lerpF(a.pitch, b.pitch, t), lumbar: lerpF(a.lumbar, b.lumbar, t),
		bend: lerpF(a.bend, b.bend, t), neck: lerpF(a.neck, b.neck, t), head: lerpF(a.head, b.head, t), headYaw: lerpF(a.headYaw, b.headYaw, t),
		ear: lerpF(a.ear, b.ear, t), tail0: lerpF(a.tail0, b.tail0, t), tailK: lerpF(a.tailK, b.tailK, t), hook: lerpF(a.hook, b.hook, t),
		tailLie: lerpF(a.tailLie, b.tailLie, t), tailCurl: lerpF(a.tailCurl, b.tailCurl, t), tailSide: lerpF(a.tailSide, b.tailSide, t),
		tailYaw: lerpF(a.tailYaw, b.tailYaw, t), tailLean: lerpF(a.tailLean, b.tailLean, t), meta: lerpF(a.meta, b.meta, t), frontIn: lerpF(a.frontIn, b.frontIn, t),
		hindFwd: lerpF(a.hindFwd, b.hindFwd, t), hindOut: lerpF(a.hindOut, b.hindOut, t), frontOut: lerpF(a.frontOut, b.frontOut, t),
		hips: lerpF(a.hips, b.hips, t), chestIn: lerpF(a.chestIn, b.chestIn, t), seat: lerpF(a.seat, b.seat, t),
	}
}

// feet is where the pose sets its feet, standing still (units).
func (p catPose) feet() [4]hv3 {
	f := catRest
	for i := range f {
		s := math.Copysign(1, f[i].z)
		if i < 2 {
			f[i].u -= p.frontIn
			f[i].z += float64(s * p.frontOut)
		} else {
			f[i].u += p.hindFwd
			f[i].z += float64(s * p.hindOut)
		}
	}
	return f
}

// The cat's parts.
const (
	catOff = iota
	catLegFar
	catBody
	catHaunch
	catTail
	catNeck
	catChest
	catLeg
	catEar
	catHead
	catMuzzle
)

// catBuild lays out the posed cat's parts (huskyBalls: the same round parts), its feet at
// feet. Its spine's bend is left out (catBent puts it in).
func catBuild(p catPose, feet [4]hv3) []huskyBall {
	bs := make([]huskyBall, 0, 48)
	side := 0.0
	add := func(part uint8, front bool, a, b hv3, ra, rb float64) {
		bs = append(bs, huskyBall{part: part, front: front, side: side, a: a, b: b, ra: ra, rb: rb})
	}
	at := func(o hv3, u, w, a float64) hv3 { // o plus (u, w) turned by a
		du, dw := rot2(u, w, a)
		return hv3{o.u + du, o.w + dw, o.z}
	}
	wi := hv3{p.sx, p.sw, 0}
	cu, cw := rot2(catSpine-catLoins, 0, p.pitch)
	mid := hv3{wi.u - cu, wi.w - cw, 0}
	rp := p.pitch + p.lumbar
	lu, lw := rot2(catLoins, 0, rp)
	hip := hv3{mid.u - lu, mid.w - lw, 0}
	// The body: a deep chest, a slim waist tucking up behind it, a rounded haunch; the line
	// of its back dipping a little behind the shoulders.
	// (Each a little wider across than a real cat's, in pairs either side, so that seen head
	// on or from behind it's still a cat's breadth of dots, not a stick.)
	wide := func(q hv3, z float64) hv3 { q.z = z; return q }
	chest := at(wi, 0.5, -2.2, p.pitch)
	keel := at(wi, 1.0, -3.2, p.pitch)
	for _, z := range [3]float64{0, 1.3, -1.3} {
		zc := float64(z * (1 - p.chestIn))
		add(catChest, true, wide(chest, zc), wide(chest, zc), 2.85, 2.85)
		add(catChest, true, wide(keel, float64(0.7*z)), wide(keel, float64(0.7*z)), 2.0, 2.0)
		add(catBody, false, wide(at(mid, 0.8, -0.9, p.pitch), float64(0.7*z)), wide(at(hip, 0.9, -0.2, rp), float64(0.8*z)), 2.0, 1.95)
		add(catBody, false, wide(at(wi, -0.6, -0.9, p.pitch), float64(0.8*z)), wide(at(mid, 0, -0.75, p.pitch), float64(0.7*z)), 2.15, 1.95)
		haunch := at(hip, -0.6, -0.4, rp)
		haunch.w += p.seat
		zh := float64(z * (1.15 + p.hips))
		add(catHaunch, false, wide(haunch, zh), wide(haunch, zh), 2.8, 2.8)
	}
	// The neck and head: a small round head, a short muzzle, two upright triangle ears.
	nb := at(wi, 0.6, 0.3, p.pitch)
	nu, nw := rot2(catNeckL, 0, p.neck)
	hd := hv3{nb.u + nu, nb.w + nw, 0}
	add(catNeck, true, nb, hd, 1.55, 1.3)
	add(catHead, true, hd, hd, 2.8, 2.8)
	ys, yc := mbSinCos(p.headYaw)
	turn := func(q hv3) hv3 { // turned with its head, to its near side
		du, dz := q.u-hd.u, q.z-hd.z
		return hv3{hd.u + float64(du*yc) - float64(dz*ys), q.w, hd.z + float64(du*ys) + float64(dz*yc)}
	}
	for _, s := range [2]float64{1, -1} { // its cheeks: a cat's face is wider than it's tall
		c := at(hd, 0.45, -0.75, -p.head)
		c.z = float64(2.2 * s)
		add(catHead, true, turn(c), turn(c), 1.9, 1.9)
	}
	mz := at(hd, 2.3, -0.85, -p.head)
	add(catMuzzle, true, turn(mz), turn(mz), 0.95, 0.95)
	for _, s := range [2]float64{1, -1} {
		base := at(hd, -0.3, 1.9, -p.head)
		base.z = float64(2.0 * s)
		eu, ew := rot2(0, 4.9, p.ear)
		add(catEar, true, turn(base), turn(hv3{base.u + eu, base.w + ew, float64(3.2 * s)}), 1.6, 0.3)
	}
	// The legs: two bones in front (the elbow bending back), three behind (the stifle forward,
	// the long foot bone leaning back from the paw to the hock).
	for i, l := range catLegs(p, feet) {
		side = 1
		if catRest[i].z < 0 {
			side = -1
		}
		if i < 2 {
			add(catLeg, true, l.root, l.knee, 1.0, 0.78)
			add(catLeg, true, l.knee, l.foot, 0.78, 0.68)
		} else {
			add(catLeg, false, l.root, l.knee, 0.95, 0.72)
			add(catHaunch, false, l.root, hv3{lerpF(l.root.u, l.knee.u, 0.6), lerpF(l.root.w, l.knee.w, 0.6), lerpF(l.root.z, l.knee.z, 0.6)}, 1.7, 1.25)
			add(catLeg, false, l.knee, l.hock, 0.7, 0.6)
			add(catLeg, false, l.hock, l.foot, 0.6, 0.62)
		}
		add(catLeg, i < 2, hv3{l.foot.u + 0.35, l.foot.w, l.foot.z}, hv3{l.foot.u + 0.35, l.foot.w, l.foot.z}, 0.82, 0.82)
	}
	side = 0
	// The tail: fixed segments from the rump, each turned a little from the last: carried up,
	// curving and hooking over at the tip; or lying, past its root, along the ground and
	// curling round to its near side; the flick swings the whole of it about its root.
	tp := at(hip, -2.0, 1.0, rp)
	tp.w = math.Max(tp.w, float64(1.1*p.tailLie)) // (lying, on the ground, not in it)
	a := rp + p.tail0
	for i := 0; i < catTailN; i++ {
		ai := a
		if i > 0 {
			ai = lerpF(a, math.Pi-0.15, p.tailLie) // (lying, its tip turned up a little)
		}
		sa, ca := mbSinCos(ai)
		sb, cb := mbSinCos(float64(float64(i)*p.tailCurl) + p.tailYaw + float64(p.tailSide*p.tailLie))
		h := float64(catTailL * ca)
		du, dw, dz := float64(h*cb), float64(catTailL*sa), -float64(h*sb)
		// (carried up, leaning a little to one side, its tip curling back in over the top, so
		// that seen from in front it rises beside its head, not between its ears)
		f := 1 - float64(catTailIn*math.Max(0, float64(i-(catTailN-5))))
		ls, lc := mbSinCos(float64(p.tailLean * f))
		du, dw, dz = float64(du*lc), float64(dw*lc), dz+float64(catTailL*ls)
		nx := hv3{tp.u + du, tp.w + dw, tp.z + dz}
		ra := float64(1.15 - float64(0.04*float64(i)))
		add(catTail, false, tp, nx, ra, ra-0.04)
		tp = nx
		a -= p.tailK
		if i >= catTailN-4 {
			a -= p.hook
		}
	}
	return bs
}

// catLimb is a posed leg's joints: where it hangs from, its elbow (stifle), its hock (hind
// legs), and its foot's end (the paw's middle, where it can reach it).
type catLimb struct{ root, knee, hock, foot, paw hv3 }

// catLegs poses the legs to reach feet (the feet's places on the ground, the paws a little
// above them).
func catLegs(p catPose, feet [4]hv3) [4]catLimb {
	wi, hip, rp := catSpineOf(p)
	var ls [4]catLimb
	for i, f := range feet {
		l := &ls[i]
		l.paw = hv3{f.u, f.w + catPaw, f.z}
		if i < 2 {
			du, dw := rot2(0.3, -1.6, p.pitch)
			l.root = hv3{wi.u + du, wi.w + dw, float64(0.8 * catRest[i].z)}
			l.knee, l.foot = huskyIK(l.root, l.paw, catArm, catArm, false)
			l.hock = l.foot
			continue
		}
		du, dw := rot2(0, -0.8, rp)
		l.root = hv3{hip.u + du, hip.w + dw, float64(0.8 * catRest[i].z)}
		mu, mw := rot2(0, catMeta, p.meta)
		l.knee, l.hock = huskyIK(l.root, hv3{l.paw.u + mu, l.paw.w + mw, l.paw.z}, catThigh, catShin, true)
		l.foot = hv3{l.hock.u - mu, l.hock.w - mw, l.paw.z}
	}
	return ls
}

// catSpineOf is the posed spine: the withers, the hips, and the loins' pitch.
func catSpineOf(p catPose) (wi, hip hv3, rp float64) {
	wi = hv3{p.sx, p.sw, 0}
	cu, cw := rot2(catSpine-catLoins, 0, p.pitch)
	rp = p.pitch + p.lumbar
	lu, lw := rot2(catLoins, 0, rp)
	return wi, hv3{wi.u - cu - lu, wi.w - cw - lw, 0}, rp
}

// catBent curls the cat's spine round to its near side: its front half (chest, neck, head,
// front legs) turned one way about the middle of its back, its back half (haunch, hind legs,
// tail) the other. Each part turns whole, so nothing stretches.
func catBent(bs []huskyBall, p catPose) []huskyBall {
	if p.bend == 0 {
		return bs
	}
	cu, cw := rot2(catSpine-catLoins, 0, p.pitch)
	mu := p.sx - cu
	_ = cw
	fs, fc := mbSinCos(p.bend)
	bs2 := make([]huskyBall, len(bs))
	for i, b := range bs {
		s, c := fs, fc
		front := b.front || b.part == catChest
		if !front {
			s = -s
		}
		rot := func(q hv3) hv3 {
			du := q.u - mu
			return hv3{mu + float64(du*c) - float64(q.z*s), q.w, float64(du*s) + float64(q.z*c)}
		}
		b.a, b.b = rot(b.a), rot(b.b)
		bs2[i] = b
	}
	return bs2
}

// ---------------------------------------------------------------------------------------
// The ground.
//
// A point on the ground is (x, z): x as on the canvas where the cat naps, z towards us in
// dots of ground there (z < 0 further back). Seen from a little above: further back, things
// are smaller, by k = 1/(1 − z/zs), and higher up the screen, by catTilt·k dots for each dot
// of ground, the same tilt the cat itself is seen at, so a foot planted on the ground stays put
// on the screen as the cat walks over it.

const (
	catTilt    = 0.35 // the view's tilt: screen dots up for each dot further back on the ground
	catHalfUp  = 0.5  // its size halves this share of the way up from its nap's ground to the band's top
	catFarK    = 0.5  // the furthest back a walk starts: where it's this much of its size by the fire
	catSpeed   = 21.0 // its walk, dots of ground a second at full size (each visit a little faster or slower)
	catStride  = 14.0 // dots of ground a stride at full size (all four feet once)
	catDuty    = 0.62 // the share of a stride each foot is planted
	catLift    = 1.3  // how high a swinging paw lifts (units)
	catAccel   = 1.1  // seconds it slows to a stop (and gets going)
	catAppear  = 1.6  // seconds its shape takes to gather out of the dark (and to go into it)
	catTurnFor = 2.4  // seconds it takes to turn where it stands
	catSitFor  = 1.3  // …to sit down
	catLieFor  = 2.6  // …to curl up from sitting
	catRiseFor = 1.8  // …to get up from curled
	catLookFor = 1.5  // the least it sits gazing into the fire before it curls up
	catPathN   = 24   // points a path is checked at
	catEye     = 16.0 // the eye's height (units): about its own eyes', a cat's eye view
)

// catSpot is how the cat's visit lies in the scene: the side of the fire, its size, where it
// stops and which way it sits, its ways in and out, and the ground's lie.
type catSpot struct {
	ok        bool
	side      float64 // +1 right of the fire, −1 left
	s         float64 // dots a unit at full size (by the fire)
	yg, zs    float64 // the ground line where k = 1, and the depth its size halves over (…in units of zs·ln 2)
	fx, fz    float64 // the fire's foot on the ground
	lh        float64 // the fire's heart's height above the ground (dots), for the light's direction
	lit, dark float64 // the firelight on the ground: full within lit (dots from the fire), none beyond dark
	stop      hp2     // where it stops by the fire
	face      float64 // its heading sitting and curled (0 right, π/2 towards us)
	still     bool    // no room to walk: it gathers out of the dark where it stops, and goes the same way
	in, out   huskyPath
	inBehind  bool    // its way in is from just behind the fire (else from out wide)
	outBehind bool    // …and its way out
	inYaw     float64 // its heading as it stops (and standing still there, the fallback)
	outYaw    float64 // its heading setting off
	inTurn    float64 // how far it turns where it stops, from inYaw to face (rad, + anticlockwise; either way round, whichever has room)
	outTurn   float64 // …and from face to outYaw, getting up to go
	speed     float64 // dots of ground a second at full size
}

func (sp *catSpot) k(z float64) float64 { return 1 / (1 - z/sp.zs) }

// screen is where ground point g is on the canvas.
func (sp *catSpot) screen(g hp2) (float64, float64) {
	k := sp.k(g.z)
	return sp.fx + float64((g.x-sp.fx)*k), sp.yg - float64(float64(catTilt*sp.zs)*mbLog(1-g.z/sp.zs))
}

// ground is the ground point under canvas point (x, y).
func (sp *catSpot) ground(x, y float64) hp2 {
	z := float64(sp.zs * (1 - mbExp((sp.yg-y)/float64(catTilt*sp.zs))))
	return hp2{sp.fx + (x-sp.fx)/sp.k(z), z}
}

// lightAt is how much of the firelight reaches ground point g (0..1).
func (sp *catSpot) lightAt(g hp2) float64 {
	dx, dz := g.x-sp.fx, g.z-sp.fz
	d := math.Sqrt(float64(dx*dx) + float64(dz*dz))
	w := clampF((sp.dark-d)/(sp.dark-sp.lit), 0, 1)
	return float64(w * math.Sqrt(w))
}

// catUnit is the cat's full size at a layout, dots a unit.
func catUnit(v emberView) float64 {
	if v.cat > 0 {
		return v.cat
	}
	return clampF(v.Wb/33, 1.0, 1.35)
}

// catRoom is the open ground beside the fire on one side: what the cat and its paths must
// stay inside.
type catRoom struct {
	side, outer float64   // the side, and the open column's edge on it
	reach       []float64 // each dot row's reach of the bed and the logs from the fire's middle (dots; 0 none)
	top, floor  float64   // the highest any of it goes, the lowest its feet
	fx, by, W   float64   // the flames' foot, for how far they lean out above the pile
}

func (v emberView) catRoom(c *dotCanvas, m *fireMask, side, outer, top, floor float64) *catRoom {
	r := &catRoom{side: side, outer: outer, top: top, floor: floor, fx: v.fx, by: v.by, W: v.W, reach: make([]float64, c.h)}
	// The coal bed is a low mound, highest in the middle (at most about 0.63 of the pile's
	// height), so a row above the ground line meets it less far out.
	bh, bedBot := float64(v.P*0.66)+1, v.gy+float64(v.P*0.3)+1
	for y := 0; y < c.h; y++ {
		if py := float64(y) + 0.5; py <= bedBot {
			if h := (v.gy - py) / bh; h < 1 {
				hp := math.Max(0, h)
				r.reach[y] = float64(v.Wb*math.Sqrt(1-float64(hp*hp))) + math.Min(1, float64(4*hp))
			}
		}
		for x := 0; x < c.w; x++ {
			if m.log[y*c.w+x] == 0 {
				continue
			}
			if d := float64(side * (float64(x) + 0.5 - v.fx)); d > r.reach[y] {
				r.reach[y] = d
			}
		}
	}
	return r
}

// inner is how near the fire the cat's dots can come, spanning rows ya..yb: past the bed and
// every log in those rows' cells, starting at the next cell so no cell holds both, and clear
// of the flames (which lean out over it in a gust, the further the higher up).
func (r *catRoom) inner(ya, yb float64) float64 {
	a := max(0, int(math.Floor(ya))/4*4)
	b := min(len(r.reach)-1, int(math.Floor(yb))/4*4+3)
	reach := 0.0
	for y := a; y <= b; y++ {
		reach = math.Max(reach, r.reach[y])
	}
	edge := r.fx + float64(r.side*reach)
	in := float64(2 * math.Ceil((edge+0.5)/2))
	if r.side < 0 {
		in = float64(2 * math.Floor((edge-0.5)/2))
	}
	if fl := r.fx + float64(r.side*(float64(r.W*1.4)+float64(0.3*math.Max(0, r.by-ya)))); r.side*(fl-in) > 0 {
		in = fl
	}
	return in
}

// catBox is the cat's reach on the canvas about its feet's middle (dots: left, right, up and
// down; up < 0), posed p with its feet at feet, heading yaw, sc dots a unit.
func catBox(p catPose, feet [4]hv3, yaw, sc float64) (x0, x1, y0, y1 float64) {
	sy, cy := mbSinCos(yaw)
	x0, x1, y0, y1 = 1e9, -1e9, 1e9, -1e9
	for _, b := range catBent(catBuild(p, feet), p) {
		for _, q := range [2]hv3{b.a, b.b} {
			X := float64(float64(float64(q.u*cy)-float64(q.z*sy)) * sc)
			Z := float64(float64(float64(q.u*sy)+float64(q.z*cy)) * sc)
			up := float64(q.w*sc) - float64(float64(Z*catTilt)*catEyeRise(q.w))
			r := float64(math.Max(b.ra, b.rb) * sc)
			x0, x1 = math.Min(x0, X-r), math.Max(x1, X+r)
			y0, y1 = math.Min(y0, -up-r), math.Max(y1, -up+r)
		}
	}
	return x0, x1, math.Max(y0, -1e3), math.Min(y1, float64(0.5*sc)+1)
}

// fits reports whether the cat, posed p heading yaw, its feet at ground point g, lies in the
// open: clear of the fire and the flames, inside the column and the band, with a dot to spare.
func (sp *catSpot) fits(r *catRoom, p catPose, yaw float64, g hp2) bool {
	x, y := sp.screen(g)
	sc := float64(sp.s * sp.k(g.z))
	m := catMoment{yaw: yaw, pose: p}
	m.carry()
	x0, x1, y0, y1 := catBox(m.pose, p.feet(), yaw, sc)
	if y+y0 < r.top || y > r.floor || g.z >= float64(0.6*sp.zs) {
		return false
	}
	in := r.inner(y+y0, y+y1)
	// (with room to spare for its legs as they step, and its head as it turns)
	e := 1 + float64(1.5*sc)
	near, far := x+x0-e, x+x1+e
	if r.side < 0 {
		near, far = x+x1+e, x+x0-e
	}
	return r.side*(near-in) >= 0 && r.side*(r.outer-far) >= 0
}

// catYaw is a heading's angle (0 right, π/2 towards us).
func catYaw(h hp2) float64 { return fireAtan2(h.z, h.x) }

// catSpot finds room for the cat beside the fire: a spot on the ground by the fire's flank,
// clear of the coal bed, every log and the flames, inside the open column beside the prose and
// the canvas, where it can stop, turn, sit and curl up; and ways in from far back and out again
// that stay there too. It tries the visit's side, then the other; on each its full size, then
// a little smaller. With room to nap but nowhere to walk, it comes out of the dark where it
// stops; with no room on either side it doesn't come (a whole cat or none).
func (v emberView) catSpot(c *dotCanvas, m *fireMask, an spaceAnchor, cv catVisit) catSpot {
	// (Laid out once a visit and size, not every frame: it's the same every frame.)
	key := catSpotKey{c.w, c.h, an, cv.slot, cv.salt, v.cat}
	catSpots.Lock()
	defer catSpots.Unlock()
	for _, e := range catSpots.memo {
		if e.ok && e.key == key {
			return e.sp
		}
	}
	sp := v.catSpotFind(c, m, an, cv)
	catSpots.memo[catSpots.next] = catSpotMemo{true, key, sp}
	catSpots.next = (catSpots.next + 1) % len(catSpots.memo)
	return sp
}

type catSpotKey struct {
	w, h int
	an   spaceAnchor
	slot int
	salt uint32
	size float64
}

type catSpotMemo struct {
	ok  bool
	key catSpotKey
	sp  catSpot
}

var catSpots struct {
	sync.Mutex
	memo [8]catSpotMemo
	next int
}

func (v emberView) catSpotFind(c *dotCanvas, m *fireMask, an spaceAnchor, cv catVisit) catSpot {
	// The open column: the anchor's radius is 95% of its half-width (the TUI's spaceAnchorFor).
	lo := math.Max(1, an.cx-an.r/0.95+1)
	hi := math.Min(float64(c.w-2), an.cx+an.r/0.95-1)
	yg := math.Min(v.gy+2.5, v.bottom-1)
	floor := math.Min(v.bottom, float64(c.h)) - 1.5
	sides := [2]float64{1, -1}
	if !cv.right {
		sides = [2]float64{-1, 1}
	}
	var fallback catSpot
	for _, side := range sides {
		outer := hi
		if side < 0 {
			outer = lo
		}
		r := v.catRoom(c, m, side, outer, v.top+1, floor)
		for _, f := range [...]float64{1, 0.88, 0.76, 0.66} {
			sp := catSpot{side: side, s: float64(catUnit(v) * f), yg: yg, fx: v.fx}
			sp.zs = float64(catHalfUp*(yg-v.top)) / float64(catTilt*math.Ln2)
			sp.fz = sp.ground(v.fx, v.gy).z
			sp.lh = (v.gy - (v.by - float64(v.H*0.15)))
			sp.speed = float64(float64(catSpeed*sp.s) * (0.9 + float64(0.2*cv.h(9))))
			turns := sp.place(r, cv, true)
			if !turns && (fallback.ok || !sp.place(r, cv, false)) {
				continue
			}
			// The firelight: full where it stops, gone a good way back.
			dx, dz := sp.stop.x-sp.fx, sp.stop.z-sp.fz
			sp.lit = math.Sqrt(float64(dx*dx)+float64(dz*dz)) + 2
			sp.dark = sp.lit + float64(0.8*sp.zs)
			sp.ok = true
			if turns && sp.ways(r, cv) {
				// (no further than its walks' far ends: it starts and ends them in the dark)
				for _, q := range [2]hp2{sp.in.pieces[0].a, sp.out.pieces[len(sp.out.pieces)-1].b} {
					dx, dz := q.x-sp.fx, q.z-sp.fz
					sp.dark = math.Min(sp.dark, math.Sqrt(float64(dx*dx)+float64(dz*dz)))
				}
				sp.dark = math.Max(sp.dark, sp.lit+20)
				return sp
			}
			if !fallback.ok {
				sp.still, sp.inYaw, sp.outYaw, sp.inTurn, sp.outTurn = true, sp.face, sp.face, 0, 0
				fallback = sp
			}
		}
	}
	return fallback
}

// place finds where it stops: as near the fire's flank as it fits standing (with room to turn
// round, if turns), sitting and curled up; a little in front of the fire's line
// or a little behind it, as the visit says and the ground allows.
func (sp *catSpot) place(r *catRoom, cv catVisit, turns bool) bool {
	side := sp.side
	// Sitting, it faces us (turned a little towards the fire) or the fire (turned a little to us).
	sp.face = float64(math.Pi/2) + float64(0.1*side)
	if cv.h(12) < 0.45 {
		sp.face = float64(math.Pi/2) + float64(catFireSit*side) // turned towards the fire
	}
	// It comes in towards us and in to the fire, and stops heading that way.
	sp.inYaw = catYaw(hp2{-float64(side * 0.45), 1})
	for _, dz := range [...]float64{float64(-10 + float64(14*cv.h(13))), -4, 2, -10} {
		z := dz
		if _, y := sp.screen(hp2{sp.fx, z}); y > r.floor {
			continue
		}
		// From the fire outwards, the first x it fits at, in every pose it takes there.
		_, y := sp.screen(hp2{sp.fx, z})
		start := r.inner(y-40, y+1)
		for i := 0; i < 80; i++ {
			x := start + float64(side*float64(i))
			g := sp.ground(x, y)
			if sp.fitsAll(r, g, turns) {
				sp.stop = g
				return true
			}
			if side*(x-r.outer) > 0 {
				break
			}
		}
	}
	return false
}

// fitsAll reports whether every pose it takes at g fits: standing the way it came and the way
// it sits, turning round any way, sitting, curled up and getting up.
func (sp *catSpot) fitsAll(r *catRoom, g hp2, turns bool) bool {
	if !sp.fits(r, catStand, sp.inYaw, g) || !sp.fits(r, catStand, sp.face, g) {
		return false
	}
	// (and, to walk in and out, room to turn round where it stands, whichever way it comes
	// and goes)
	for i := 0; i < 8 && turns; i++ {
		if !sp.fits(r, catStand, float64(float64(i)*math.Pi)/4, g) {
			return false
		}
	}
	return sp.fits(r, catSit, sp.face, g) && sp.fits(r, catCurl, sp.face, g) &&
		sp.fits(r, lerpCatPose(catSit, catCurl, 0.5), sp.face, g)
}

// ways lays out its way in and its way out, as the visit says, the first of each that fits
// and can be walked in the time its stage gives it.
func (sp *catSpot) ways(r *catRoom, cv catVisit) bool {
	var ok bool
	if sp.in, sp.inBehind, ok = sp.way(r, cv, true); !ok {
		return false
	}
	_, h := sp.in.at(sp.in.L)
	sp.inYaw = catYaw(h)
	if sp.out, sp.outBehind, ok = sp.way(r, cv, false); !ok {
		return false
	}
	_, h = sp.out.at(0)
	sp.outYaw = catYaw(h)
	// Turning from the way it came to the way it sits, and from that to the way it goes: the
	// short way round, or where there isn't room for that, the long way.
	if sp.inTurn, ok = sp.turnRoom(r, sp.inYaw, sp.face); !ok {
		return false
	}
	sp.outTurn, ok = sp.turnRoom(r, sp.face, sp.outYaw)
	return ok
}

// turnRoom is how it turns where it stops from heading a to b: the short way round if it has
// room to all the way, else the long way if that has.
func (sp *catSpot) turnRoom(r *catRoom, a, b float64) (float64, bool) {
	d := math.Remainder(b-a, 2*math.Pi)
	for _, t := range [2]float64{d, d - math.Copysign(2*math.Pi, d)} {
		ok := true
		for i := 0; i <= 12 && ok; i++ {
			ok = sp.fits(r, catStand, a+float64(t*float64(i)/12), sp.stop)
		}
		if ok {
			return t, true
		}
	}
	return 0, false
}

// way is its way in (in: from far back to where it stops) or out (from there back into the
// dark). Its far end is far back on its side: out wide, angling in to the fire's flank, or
// from just behind the fire, coming nearly straight towards us; as far back as the visit says,
// or nearer where that's too long to walk or doesn't fit. Going out it often goes another way.
func (sp *catSpot) way(r *catRoom, cv catVisit, in bool) (huskyPath, bool, bool) {
	k := uint32(20)
	if !in {
		k = 40
	}
	behind := cv.h(k) < 0.35
	if !in && cv.h(k+9) < 0.5 {
		behind = cv.h(20) >= 0.35 // the other way than it came
	}
	most := cv.arrive - catTurnFor - catSitFor - catLookFor - catLieFor
	if !in {
		most = cv.leave - catRiseFor - catTurnFor - 1
	}
	k0 := catFarK + float64(0.12*cv.h(k+1))
	for _, kk := range [...]float64{k0, k0 + 0.08, k0 + 0.16, k0 + 0.25} {
		for _, b := range [...]bool{behind, !behind} {
			for _, f := range [...]float64{0, 0.5, 1} {
				p, ok := sp.wayOf(r, cv, in, kk, b, f, k)
				if ok && p.L/sp.speed+catAccel/2 <= most {
					return p, b, true
				}
			}
		}
	}
	return huskyPath{}, false, false
}

// wayOf is one way, its far end where it's kk of its full size, from behind the fire or out
// wide; f picks how far across (0 as the visit says … 1 at the edge of the room).
func (sp *catSpot) wayOf(r *catRoom, cv catVisit, in bool, kk float64, behind bool, f float64, k uint32) (huskyPath, bool) {
	side := sp.side
	S := sp.stop
	zF := float64(-sp.zs * (1/kk - 1))
	_, yF := sp.screen(hp2{sp.fx, zF})
	// How far across its far end can be on the canvas: from just clear of the flames to the
	// column's edge (its middle, a little in from either).
	sc := float64(sp.s * kk)
	half := float64(12 * sc)
	near := r.inner(yF-float64(28*sc), yF+1) + float64(side*half)
	far := r.outer - float64(side*half)
	if side*(far-near) < 0 {
		return huskyPath{}, false
	}
	frac := 0.65 + float64(0.35*cv.h(k+2))
	if behind {
		frac = float64(0.25 * cv.h(k+2))
	}
	frac = lerpF(frac, 1, f)
	if behind {
		frac = lerpF(frac, 0, f)
	}
	xF := lerpF(near, far, frac)
	F := sp.ground(xF, yF)
	// Coming in it ends on a short straight run towards us and in to the fire; going out it
	// starts on one away from us and out from it.
	a := float64(12 + float64(6*cv.h(k+3)))
	A := hp2{S.x + float64(side*float64(a*(0.2+float64(0.6*cv.h(k+5))))), S.z - a}
	// Between, a gentle bow one way or the other.
	bow := float64(0.12 * (cv.h(k+4) - 0.5))
	dx, dz := A.x-F.x, A.z-F.z
	M := hp2{lerpF(F.x, A.x, 0.5) - float64(dz*bow), lerpF(F.z, A.z, 0.5) + float64(dx*bow)}
	pts := []hp2{F, M, A, S}
	if !in {
		pts = []hp2{S, A, M, F}
	}
	p := newHuskyPath(pts)
	for i := 0; i <= catPathN; i++ {
		g, h := p.at(float64(p.L * float64(i) / catPathN))
		if !sp.fits(r, catStand, catYaw(h), g) {
			return huskyPath{}, false
		}
	}
	return p, true
}

// ---------------------------------------------------------------------------------------
// How fast it goes.

// catWalk is a walk of L dots at a steady pace v, slowing to a stop at its end (arriving) or
// getting going at its start (leaving), its stride fitted so it ends with its feet square.
type catWalk struct {
	L, v, T, stride float64
	arriving        bool
}

func (sp *catSpot) walkOf(p huskyPath, arriving bool) catWalk {
	w := catWalk{L: p.L, v: sp.speed, arriving: arriving}
	w.T = w.L/w.v + catAccel/2
	s0 := float64(catStride * sp.s)
	w.stride = w.L / math.Max(1, math.Round(w.L/s0))
	return w
}

// at is how far along it is t seconds in, and its pace (0..1).
func (w catWalk) at(t float64) (float64, float64) {
	a := catAccel
	if !w.arriving {
		// Getting going: the same, backwards.
		s, pace := catWalk{L: w.L, v: w.v, T: w.T, arriving: true}.at(w.T - t)
		return w.L - s, pace
	}
	switch {
	case t <= 0:
		return 0, 1
	case t < w.T-a:
		return float64(w.v * t), 1
	case t < w.T:
		r := w.T - t
		return w.L - float64(float64(w.v*r)*r)/float64(2*a), r / a
	}
	return w.L, 0
}

// ---------------------------------------------------------------------------------------
// The visit, moment by moment.

// catMoment is the cat at a moment of its visit.
type catMoment struct {
	on       bool
	g        hp2     // where it is on the ground (its feet's middle)
	x, y, sc float64 // …on the canvas, and dots a unit there
	yaw      float64 // its heading (0 right, π/2 towards us)
	pose     catPose
	feet     [4]hv3  // its feet (units)
	light    float64 // the firelight reaching it (0 out in the dark … 1 by the fire)
	presence float64 // how much of it shows (it gathers out of the dark, and goes into it)
	walking  bool
	maskPose *catPose // the nap's fullest breath: the cells it holds all through the nap
}

func catEase(t float64) float64 { return chrSmooth(0, 1, t) }

// catBreath is how far the napping cat's breath has swelled it (0..1): a slow rise and fall,
// about 3.6 s a breath.
func catBreath(t float64) float64 {
	_, cs := mbSinCos(float64(t * (2 * math.Pi / 3.6)))
	return float64(0.5 - float64(0.5*cs))
}

// napAt is the curled pose t seconds into the nap: breathing, now and then an ear twitch or a
// flick of the tail's tip (each rare, each its own hash).
func (cv catVisit) napAt(t, swell float64) catPose {
	p := catCurl
	p.sw += float64(0.45 * swell)
	if j := int(math.Floor(t / 7)); hash01(cv.slot*977+j, cv.salt+20) < 0.33 {
		dt := t - float64(float64(j)*7) - float64(1+float64(4*hash01(cv.slot*977+j, cv.salt+21)))
		if a := chrBump(0, 0.25, 0.4, 0.75, dt); a > 0 {
			p.ear += float64(0.8 * a)
		}
	}
	if j := int(math.Floor(t / 11)); hash01(cv.slot*631+j, cv.salt+23) < 0.33 {
		dt := t - float64(float64(j)*11) - float64(1+float64(7*hash01(cv.slot*631+j, cv.salt+24)))
		if a := chrBump(0, 0.25, 0.5, 1.0, dt); a > 0 {
			p.tailYaw += float64(0.3 * a)
		}
	}
	return p
}

// catBeats is when the visit's beats fall, seconds into its arrival and its departure.
type catBeats struct {
	inFrom, inTo, sitFrom, sitAt, lieFrom float64 // arriving: walk, turn (from inTo), sit, gaze, curl up (to its end)
	riseFrom, turnFrom, outFrom, goneFrom float64 // leaving: nap on, get up, turn, walk, gone
	walkIn, walkOut                       catWalk
}

func (cv catVisit) beats(sp catSpot) catBeats {
	var b catBeats
	b.walkIn, b.walkOut = sp.walkOf(sp.in, true), sp.walkOf(sp.out, false)
	if sp.still {
		b.walkIn.T, b.walkOut.T = catAppear, catAppear
	}
	b.lieFrom = cv.arrive - catLieFor
	// It sets off as the visit starts (the note's up as it comes); whatever time its walk
	// leaves over, it sits gazing into the fire.
	b.inFrom, b.inTo = 0, b.walkIn.T
	b.sitFrom = b.inTo + catTurnFor
	b.sitAt = b.sitFrom + catSitFor
	b.goneFrom = cv.leave
	b.outFrom = b.goneFrom - b.walkOut.T
	b.turnFrom = b.outFrom - catTurnFor
	b.riseFrom = b.turnFrom - catRiseFor
	return b
}

// moment is the cat at its visit's current moment, at spot sp.
func (cv catVisit) moment(sp catSpot) catMoment {
	if cv.stage == catGone || !sp.ok {
		return catMoment{}
	}
	b := cv.beats(sp)
	m := catMoment{on: true, g: sp.stop, presence: 1, pose: catStand, yaw: sp.face}
	m.feet = catStand.feet()
	var walk *catWalk
	var path *huskyPath
	var wt float64
	t := cv.t
	switch cv.stage {
	case catArriving:
		switch {
		case t < b.inFrom:
			return catMoment{} // still out in the dark
		case t < b.inTo:
			walk, path, wt = &b.walkIn, &sp.in, t-b.inFrom
			m.presence = chrSmooth(0, catAppear, wt)
		case t < b.sitFrom:
			u := (t - b.inTo) / catTurnFor
			m.yaw = sp.inYaw + float64(sp.inTurn*catEase(u))
			m.feet = catTurning(sp.inYaw, sp.inTurn, u, sp.walkEnd(&b.walkIn, true), catStand.feet())
		case t < b.lieFrom:
			u := (t - b.sitFrom) / catSitFor
			m.pose = lerpCatPose(catStand, catSit, catEase(u))
			m.feet = catShift(catStand.feet(), catSit.feet(), u)
		default:
			u := (t - b.lieFrom) / catLieFor
			m.pose = lerpCatPose(catSit, cv.napAt(0, 0), catEase(u))
			m.feet = catShift(catSit.feet(), catCurl.feet(), u)
		}
	case catNapping:
		m.pose = cv.napAt(t, catBreath(t))
		m.feet = m.pose.feet()
		full := catCurl
		full.sw += 0.45
		m.maskPose = &full
	case catLeaving:
		n := cv.nap + t
		switch {
		case t < b.riseFrom:
			m.pose = cv.napAt(n, catBreath(n))
			m.feet = m.pose.feet()
			full := catCurl
			full.sw += 0.45
			m.maskPose = &full
		case t < b.turnFrom:
			u := (t - b.riseFrom) / catRiseFor
			n0 := cv.nap + b.riseFrom
			m.pose = lerpCatPose(cv.napAt(n0, catBreath(n0)), catStand, catEase(u))
			m.feet = catShift(catCurl.feet(), catStand.feet(), u)
		case t < b.outFrom:
			u := (t - b.turnFrom) / catTurnFor
			m.yaw = sp.face + float64(sp.outTurn*catEase(u))
			m.feet = catTurning(sp.face, sp.outTurn, u, catStand.feet(), sp.walkEnd(&b.walkOut, false))
		default:
			walk, path, wt = &b.walkOut, &sp.out, t-b.outFrom
			m.presence = 1 - chrSmooth(walk.T-catAppear, walk.T, wt)
		}
	}
	if walk != nil {
		if sp.still {
			// No room to walk: it stands where it stops, gathering out of the dark (going into it).
			m.yaw = sp.inYaw
			if cv.stage == catLeaving {
				m.yaw = sp.face
			}
		} else {
			sp.walking(&m, path, walk, wt)
		}
	}
	m.x, m.y = sp.screen(m.g)
	m.sc = float64(sp.s * sp.k(m.g.z))
	m.light = sp.lightAt(m.g)
	m.carry()
	// Sat by the fire, its head turns to the flames (as far as a cat's will).
	{
		toFire := catYaw(hp2{sp.fx - m.g.x, sp.fz - m.g.z})
		turn := clampF(math.Remainder(toFire-m.yaw, 2*math.Pi), -catHeadTurn, catHeadTurn)
		sit := clampF((catStand.pitch-m.pose.pitch)/(catStand.pitch-catSit.pitch), 0, 1)
		m.pose.headYaw += float64(float64(turn*sit) * (1 - clampF(m.pose.bend/catCurl.bend, 0, 1)))
	}
	return m
}

// catTurning is where its feet are u of the way through a turn where it stands, from heading a
// by d, from feet from (in its frame at a) to feet to (in its frame at a+d), in its frame as it
// turns: they step round in diagonal pairs, each planted until it lifts, a sixth of a turn or
// less a step (so a foot on the ground is never left far round from under it).
func catTurning(a, d, u float64, from, to [4]hv3) [4]hv3 {
	u = clampF(u, 0, 1)
	n := max(1, int(math.Ceil(math.Abs(d)/(math.Pi/3))))
	k := min(n-1, int(math.Floor(float64(u*float64(n)))))
	v := float64(u*float64(n)) - float64(k)
	head := func(j int) float64 { return a + float64(d*catEase(float64(j)/float64(n))) }
	ys, yc := mbSinCos(a + float64(d*catEase(u)))
	world := func(f hv3, yaw float64) (float64, float64) {
		sn, cs := mbSinCos(yaw)
		return float64(f.u*cs) - float64(f.z*sn), float64(f.u*sn) + float64(f.z*cs)
	}
	rest := catStand.feet()
	var f [4]hv3
	for i := range f {
		s0 := 0.0
		if i == 1 || i == 2 {
			s0 = 0.5
		}
		sw := clampF((v-s0)/0.5, 0, 1)
		e := catEase(sw)
		p, q, py, qy := rest[i], rest[i], head(k), head(k+1)
		if k == 0 {
			p, py = from[i], a
		}
		if k == n-1 {
			q, qy = to[i], a+d
		}
		x0, z0 := world(p, py)
		x1, z1 := world(q, qy)
		X, Z := lerpF(x0, x1, e), lerpF(z0, z1, e)
		sn, _ := mbSinCos(float64(math.Pi * sw))
		f[i] = hv3{float64(X*yc) + float64(Z*ys), lerpF(p.w, q.w, e) + float64(0.6*sn), float64(Z*yc) - float64(X*ys)}
	}
	return f
}

// catShift is its feet u of the way from from to to, stepping (each lifted as it moves, in
// turn), as it lies down or gets up.
func catShift(from, to [4]hv3, u float64) [4]hv3 {
	var f [4]hv3
	for i := range f {
		s0 := float64(0.15 * float64(i))
		sw := clampF((u-s0)/0.55, 0, 1)
		e := catEase(sw)
		sn, _ := mbSinCos(float64(math.Pi * sw))
		f[i] = hv3{lerpF(from[i].u, to[i].u, e), lerpF(from[i].w, to[i].w, e) + float64(0.4*sn), lerpF(from[i].z, to[i].z, e)}
	}
	return f
}

// walkEnd is where its feet are at the end of its walk in (arriving) or the start of its walk
// out, in its frame then (where the turn takes them from, or to).
func (sp *catSpot) walkEnd(w *catWalk, arriving bool) [4]hv3 {
	if sp.still {
		return catStand.feet()
	}
	var m catMoment
	if arriving {
		sp.walking(&m, &sp.in, w, w.T)
	} else {
		sp.walking(&m, &sp.out, w, 0)
	}
	return m.feet
}

// walking sets the cat t seconds into walk w along p: where it is, its heading (the way's), and
// its feet, each planted on the ground where it came down until it lifts and swings to its next
// place, so no foot slides on the ground; its back rides a little higher between footfalls.
func (sp *catSpot) walking(m *catMoment, p *huskyPath, w *catWalk, t float64) {
	walked, pace := w.at(t)
	pos, head := p.at(walked)
	m.g, m.yaw, m.walking = pos, catYaw(head), true
	full := sp.s
	g := walked/w.stride + float64(catDuty/2)
	lift := chrSmooth(0, 0.3, pace)
	place := func(i int, n float64) hp2 { // where foot i comes down the n-th time
		q, h := p.at(float64((n - catPhase[i]) * w.stride))
		r := catRest[i]
		ru, rz := float64(r.u*full), float64(r.z*full)
		return hp2{q.x + float64(ru*h.x) - float64(rz*h.z), q.z + float64(ru*h.z) + float64(rz*h.x)}
	}
	for i := range m.feet {
		q := g + catPhase[i]
		n := math.Floor(q)
		c := q - n
		f, hgt := place(i, n), 0.0
		if c >= catDuty {
			u := (c - catDuty) / (1 - catDuty)
			f = place(i, n+catEase(u))
			sn, _ := mbSinCos(float64(u * math.Pi))
			hgt = float64(float64(catLift*lift) * sn)
		}
		dx, dz := f.x-pos.x, f.z-pos.z
		m.feet[i] = hv3{(float64(dx*head.x) + float64(dz*head.z)) / full, hgt, (float64(dz*head.x) - float64(dx*head.z)) / full}
	}
	_, cs := mbSinCos(float64(4 * math.Pi * wrapModF(g, 1)))
	m.pose.sw += float64(float64(0.3*pace) * (0.5 + float64(0.5*cs)))
}

// ---------------------------------------------------------------------------------------
// Seeing it.

// catGrid is the cat's dots over its box: which part each is on, and how its surface there
// faces the firelight.
type catGrid struct {
	x0, y0, w, h int
	ox, oy       int
	part         []uint8
	lit          []float32 // the surface's facing the fire (-1..1)
	edgeLit      []float32 // …across the canvas only, for the rim
	crease       []bool    // just behind a nearer part's edge: left dark, so the nearer part reads
}

func (g *catGrid) at(x, y int) uint8 {
	x -= g.x0
	y -= g.y0
	if x < 0 || y < 0 || x >= g.w || y >= g.h {
		return catOff
	}
	return g.part[y*g.w+x]
}

func (g *catGrid) in(i int) bool { return g.part[i] != catOff }

// grid samples the cat at moment m (posed p) at every dot of its box, its middle snapped to a
// whole dot; sp gives the fire's place, for its light.
func (sp *catSpot) grid(m catMoment, p catPose) *catGrid {
	bs := catBent(catBuild(p, m.feet), p)
	_, cy := mbSinCos(m.yaw)
	ox, oy := roundInt(m.x), roundInt(m.y)
	// Each point is seen where it is: on the ground under it, raised by its height, both as
	// small as they are that far back (so a foot on the ground stays on the same dots while
	// the cat walks over it); its depth, for which part's nearest, the cat's own.
	type proj struct{ x, up, d, s float64 }
	pr := func(q hv3) proj {
		x, y, ks, Z := sp.project(m, q)
		return proj{x - float64(ox), float64(oy) - y, float64(Z*m.sc) + float64(float64(q.w*m.sc)*catTilt), ks}
	}
	type seen struct {
		a, b   proj
		ra, rb float64
	}
	ps := make([]seen, len(bs))
	lo, hi := [2]float64{1e9, 1e9}, [2]float64{-1e9, -1e9}
	for i, bl := range bs {
		a, b := pr(bl.a), pr(bl.b)
		ps[i] = seen{a, b, float64(bl.ra * a.s), float64(bl.rb * b.s)}
		r := math.Max(ps[i].ra, ps[i].rb)
		lo[0], hi[0] = math.Min(lo[0], math.Min(a.x, b.x)-r), math.Max(hi[0], math.Max(a.x, b.x)+r)
		lo[1], hi[1] = math.Min(lo[1], math.Min(a.up, b.up)-r), math.Max(hi[1], math.Max(a.up, b.up)+r)
	}
	g := &catGrid{x0: ox + int(math.Floor(lo[0])) - 1, y0: oy - int(math.Ceil(hi[1])) - 1, ox: ox, oy: oy}
	g.w = ox + int(math.Ceil(hi[0])) + 2 - g.x0
	g.h = oy - int(math.Floor(lo[1])) + 2 - g.y0
	n := g.w * g.h
	g.part, g.lit, g.edgeLit, g.crease = make([]uint8, n), make([]float32, n), make([]float32, n), make([]bool, n)
	depth := make([]float64, n)
	// The firelight's direction from the cat (x right, up, towards us): the fire's heart, a
	// little above its logs.
	lx, lu, lz := sp.fx-m.g.x, sp.lh-float64(6*sp.s), sp.fz-m.g.z
	ll := math.Sqrt(float64(lx*lx) + float64(lu*lu) + float64(lz*lz))
	lx, lu, lz = lx/ll, lu/ll, lz/ll
	lxy := math.Sqrt(float64(lx*lx) + float64(lu*lu))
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
				// Nothing of it below the ground (lying or sat, it rests flat on it).
				if bs[k].part != catLeg && float64(py+float64(dep*catTilt)) < -0.5 {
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
			g.part[idx], depth[idx] = bl.part, bd
			if bl.part == catLeg && float64(bl.side*cy) < -0.3 {
				g.part[idx] = catLegFar // a leg on its far side
			}
			g.lit[idx] = float32(float64(bn[0]*lx) + float64(bn[1]*lu) + float64(bn[2]*lz))
			if lxy > 1e-6 {
				g.edgeLit[idx] = float32((float64(bn[0]*lx) + float64(bn[1]*lu)) / lxy)
			}
		}
	}
	// Where a near leg or its tail lies over a further part (a leg over its body, its tail
	// over its flank), the dot just behind it is left dark.
	gap := math.Max(1.2, float64(1.6*m.sc))
	for j := 0; j < g.h; j++ {
		for i := 0; i < g.w; i++ {
			idx := j*g.w + i
			if !g.in(idx) {
				continue
			}
			for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				a, b := i+d[0], j+d[1]
				if a < 0 || b < 0 || a >= g.w || b >= g.h {
					continue
				}
				if k := b*g.w + a; g.in(k) && depth[k]-depth[idx] > gap && g.part[k] != g.part[idx] && (g.part[k] == catLeg || g.part[k] == catTail) {
					g.crease[idx] = true
				}
			}
		}
	}
	return g
}

// project is where point q of the cat (in its frame, units) is on the canvas at moment m, how
// many dots a unit it is seen at there, and how far towards us it is from the cat's middle
// (units).
func (sp *catSpot) project(m catMoment, q hv3) (x, y, ks, toUs float64) {
	sy, cy := mbSinCos(m.yaw)
	X := float64(q.u*cy) - float64(q.z*sy)
	Z := float64(q.u*sy) + float64(q.z*cy)
	gz := m.g.z + float64(Z*sp.s)
	ks = float64(sp.s * sp.k(gz))
	x, y = sp.screen(hp2{m.g.x + float64(X*sp.s), gz})
	// (seen from low down, a point higher up rises less the further back it is: its depth's
	// rise from the ground under it scaled down towards the eye's height)
	return x, m.y + float64((y-m.y)*catEyeRise(q.w)) - float64(q.w*ks), ks, Z
}

// catEyeRise is how much of the ground's rise with depth a point w units up keeps: all of it
// on the ground (and at its paws), less higher up, none at the eye's height.
func catEyeRise(w float64) float64 { return clampF(1-(w-catPaw)/catEye, 0, 1) }

// How a dot of the cat is lit, dimmest to brightest: one class a cell, its brightest dot's.
const (
	catDotOff = iota
	catDotDeep
	catDotShade
	catDotDim
	catDotFur
	catDotLit
	catDotRim
)

// drawCat draws the cat, if one is visiting, and marks its cells on the fire mask, so nothing
// else in the scene draws into them (call it first, straight after the mask is made).
func (v emberView) drawCat(c *dotCanvas, m *fireMask, an spaceAnchor, st ambientState) {
	cv := embersCatVisit(st)
	if cv.stage == catGone {
		return
	}
	sp := v.catSpot(c, m, an, cv)
	if !sp.ok {
		return
	}
	mo := cv.moment(sp)
	if !mo.on || mo.presence <= 0 {
		return
	}
	sp.paint(c, m, mo, cv)
}

func (sp *catSpot) paint(c *dotCanvas, m *fireMask, mo catMoment, cv catVisit) {
	g := sp.grid(mo, mo.pose)
	lam := mo.light
	salt := cv.salt + 40
	cls := make([]uint8, g.w*g.h)
	for j := 0; j < g.h; j++ {
		for i := 0; i < g.w; i++ {
			idx := j*g.w + i
			part := g.part[idx]
			if part == catOff || g.crease[idx] {
				continue
			}
			x, y := g.x0+i, g.y0+j
			// Its own still grain, so its coat and its edges don't shimmer as it moves.
			grain := chrGrain(x-g.ox, y-g.oy, salt)
			if mo.presence < 1 && grain >= mo.presence {
				continue
			}
			edge := g.at(x-1, y) == catOff || g.at(x+1, y) == catOff || g.at(x, y-1) == catOff || g.at(x, y+1) == catOff
			f := float64(g.lit[idx])
			b := float64(lam * (0.22 + float64(0.78*math.Max(0, f))))
			if part == catLegFar {
				b -= 0.15
			}
			k := uint8(catDotDeep)
			switch {
			case b > 0.62:
				k = catDotLit
			case b > 0.4:
				k = catDotFur
			case b > 0.22:
				k = catDotDim
			case b > 0.1:
				k = catDotShade
			}
			if edge && float64(g.edgeLit[idx]) > 0.2 && part != catLegFar {
				// The rim: the firelight catching its edge, even out in the dark.
				switch {
				case lam > 0.6:
					k = catDotRim
				case lam > 0.3:
					k = max(k, catDotLit)
				default:
					k = max(k, catDotDim)
				}
			}
			// Its outline all round, faint: so its shape reads whole, the side away from the
			// fire too, and out in the dark a small cat, not a smudge.
			if edge {
				if part == catLegFar {
					k = max(k, catDotShade)
				} else {
					k = max(k, catDotDim)
				}
			}
			cls[idx] = k
		}
	}
	// One class a cell: its brightest dot's. Its cells are its own: every cell it draws in is
	// marked on the fire mask, and in the light every cell its shape touches (through the nap,
	// every cell its fullest breath touches, so breathing never uncovers the glow behind it).
	mats := [7]pixelMat{matNone, matCatDarkDeep, matCatDarkShade, matCatDarkDim, matCatDarkFur, matCatDarkLit, matCatDarkRim}
	if cv.ginger {
		mats = [7]pixelMat{matNone, matCatGingerDeep, matCatGingerShade, matCatGingerDim, matCatGingerFur, matCatGingerLit, matCatGingerRim}
	}
	inks := [7]uint8{inkNone, inkFar, inkFar, inkFar, inkMid, inkNear, inkNear}
	cx0, cy0 := g.x0-wrapMod(g.x0, 2), g.y0-wrapMod(g.y0, 4)
	for cy := cy0; cy < g.y0+g.h; cy += 4 {
		for cx := cx0; cx < g.x0+g.w; cx += 2 {
			top := uint8(catDotOff)
			for d := 0; d < 8; d++ {
				x, y := cx+d%2, cy+d/2
				if i, j := x-g.x0, y-g.y0; i >= 0 && j >= 0 && i < g.w && j < g.h && cls[j*g.w+i] > top {
					top = cls[j*g.w+i]
				}
			}
			if top == catDotOff {
				continue
			}
			catMaskCell(m, cx, cy)
			c.use(mats[top])
			for d := 0; d < 8; d++ {
				x, y := cx+d%2, cy+d/2
				if i, j := x-g.x0, y-g.y0; i >= 0 && j >= 0 && i < g.w && j < g.h && cls[j*g.w+i] != catDotOff {
					c.set(x, y, inks[top])
				}
			}
		}
	}
	if lam >= 0.5 && mo.presence >= 1 {
		mg := g
		if mo.maskPose != nil {
			mg = sp.grid(mo, *mo.maskPose)
		}
		for j := 0; j < mg.h; j++ {
			for i := 0; i < mg.w; i++ {
				if mg.in(j*mg.w + i) {
					catMaskCell(m, mg.x0+i, mg.y0+j)
				}
			}
		}
		// A soft shadow on the ground beyond it, away from the fire.
		away := 1.0
		if sp.fx > mo.x {
			away = -1
		}
		long := float64(float64(8*mo.sc) * lam)
		for y := g.oy - 2; y <= g.oy+2; y++ {
			for k := 0.0; k < long; k += 2 {
				catMaskCell(m, roundInt(mo.x+float64(away*(float64(6*mo.sc)+k))), y)
			}
		}
	}
}

// catMaskCell marks the cell holding dot (x, y) as the cat's on the fire mask: every one of its
// dots covered, as a log in front covers them, so nothing else draws there.
func catMaskCell(m *fireMask, x, y int) {
	if !m.in(x, y) {
		return
	}
	cx, cy := x-x%2, y-y%4
	for d := 0; d < 8; d++ {
		px, py := cx+d%2, cy+d/2
		if !m.in(px, py) {
			continue
		}
		i := py*m.w + px
		m.log[i] = catMaskLog
		m.cov[i] = coverFront
	}
	m.logs[m.cell(x, y)] = 8
}

// embersCatNote is the cat's note, up while it visits.
const embersCatNote = "Cats seek out warm spots like a fire's side: they're comfortable warmer than we are. Curled up, a cat keeps its heat in, and it sleeps for much of the day."
