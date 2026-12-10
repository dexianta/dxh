package pixel

import "math"

// The duel's bodies. Each fighter is a pose — a handful of numbers a move's keyframes set and
// interpolate — solved into a skeleton (two-bone IK for the arms and legs) in figure units: a
// figure stands 40 tall, in its own frame with x forward (towards the other) and y up from the
// ground, its origin at its home spot. Every product that feeds a sum is rounded explicitly
// (float64(a*b)) so arm64 can't fuse it and the wasm build draws the same dots.

// duelVec is a point or offset in figure units.
type duelVec struct{ x, y float64 }

func dv(x, y float64) duelVec                       { return duelVec{x, y} }
func (a duelVec) add(b duelVec) duelVec             { return duelVec{a.x + b.x, a.y + b.y} }
func (a duelVec) sub(b duelVec) duelVec             { return duelVec{a.x - b.x, a.y - b.y} }
func (a duelVec) mul(k float64) duelVec             { return duelVec{float64(a.x * k), float64(a.y * k)} }
func (a duelVec) len() float64                      { return math.Sqrt(float64(a.x*a.x) + float64(a.y*a.y)) }
func (a duelVec) lerp(b duelVec, t float64) duelVec { return a.add(b.sub(a).mul(t)) }

// duelDir is the unit vector at angle a (radians, anticlockwise from forward).
func duelDir(a float64) duelVec { return duelVec{math.Cos(a), math.Sin(a)} }

// Bone lengths (figure units).
const (
	duelThigh    = 10.5
	duelShin     = 10.5
	duelUpper    = 7.2
	duelFore     = 7.0
	duelSpine    = 12.6 // pelvis to the base of the neck
	duelShoulder = 11.2 // pelvis to the shoulder joint
	duelHeadUp   = 3.5  // neck to the head's centre
	duelBlade    = 16.0 // the katana's blade (about 70 cm on a 170 cm man)
	duelTsuka    = 5.0  // its hilt
	duelAnkle    = 1.0  // an ankle's height above the ground
	duelSaya     = 13.5 // the scabbard as drawn (shorter than the blade it holds, so it doesn't read as a spear)
)

// duelPose is one fighter's pose. Feet are placed on the ground from home; hands and the grip
// ride with the pelvis.
type duelPose struct {
	hip          duelVec // the pelvis, from home
	lean         float64 // the torso's lean forward (radians)
	footF, footB duelVec // front and back ankle, from home (y: lifted off the ground)
	handF, handB duelVec // the near and far hand, from the pelvis (the monk's fists; the samurai's free hand)
	grip         duelVec // samurai: where the near hand holds the drawn sword, from the pelvis
	blade        float64 // samurai: the drawn blade's angle (radians up from forward)
	reach        float64 // samurai: how much of the blade shows (1 side-on, less as it swings towards you)
	two          float64 // samurai: 1 both hands on the hilt, 0 the far hand on the scabbard
	hold         float64 // samurai: 1 the near hand on the hilt, 0 free (only while sheathed)
	sheath       float64 // samurai: 1 in the scabbard, 0 clear of it
	saya         float64 // samurai: the scabbard's angle (back and down, about π+0.3)
}

func (a duelPose) lerp(b duelPose, t float64) duelPose {
	return duelPose{
		hip: a.hip.lerp(b.hip, t), lean: lerpF(a.lean, b.lean, t),
		footF: a.footF.lerp(b.footF, t), footB: a.footB.lerp(b.footB, t),
		handF: a.handF.lerp(b.handF, t), handB: a.handB.lerp(b.handB, t),
		grip: a.grip.lerp(b.grip, t), blade: lerpF(a.blade, b.blade, t), reach: lerpF(a.reach, b.reach, t),
		two: lerpF(a.two, b.two, t), hold: lerpF(a.hold, b.hold, t), sheath: lerpF(a.sheath, b.sheath, t),
		saya: lerpF(a.saya, b.saya, t),
	}
}

// shift moves the whole pose dx along the ground (a step), feet included.
func (a duelPose) shift(dx float64) duelPose {
	a.hip.x += dx
	a.footF.x += dx
	a.footB.x += dx
	return a
}

// The stances.

// samGuard is chūdan no kamae: the middle guard, the point at the other's throat.
func samGuard() duelPose {
	return duelPose{hip: dv(0, 19), lean: 0.06, footF: dv(4.5, 0), footB: dv(-5.5, 0),
		handF: dv(6.5, 4), handB: dv(3, 2.5), grip: dv(6.5, 4), blade: 0.62, reach: 1, two: 1, hold: 1, sheath: 0, saya: math.Pi + 0.4}
}

// samRest stands easy, the sword sheathed at the left hip, the far hand on the scabbard.
func samRest() duelPose {
	return duelPose{hip: dv(0, 20.2), lean: 0.02, footF: dv(2.5, 0), footB: dv(-3.5, 0),
		handF: dv(1.2, -2.2), handB: dv(2.6, 0.9), grip: dv(4, 1.5), blade: math.Pi + 0.45, reach: 1, two: 0, hold: 0, sheath: 1, saya: math.Pi + 0.45}
}

// samReady is the moment before iai: knees bent, the near hand on the hilt.
func samReady() duelPose {
	p := samRest()
	p.hip, p.lean = dv(0, 18.6), 0.14
	p.footF, p.footB = dv(4.5, 0), dv(-5, 0)
	p.hold = 1
	return p
}

// monkGuard: fists up, the iron-guarded forearms in front.
func monkGuard() duelPose {
	return duelPose{hip: dv(0, 18), lean: 0.08, footF: dv(5.5, 0), footB: dv(-6, 0),
		handF: dv(7, 14.2), handB: dv(4.2, 11.6)}
}

// monkGassho: standing easy, palms together.
func monkGassho() duelPose {
	return duelPose{hip: dv(0, 20.2), lean: 0.03, footF: dv(3, 0), footB: dv(-3, 0),
		handF: dv(4.4, 10.6), handB: dv(4.1, 10.3)}
}

// --- the skeleton -------------------------------------------------------------------------

// duelBody is a solved pose: joints in figure units, from home.
type duelBody struct {
	hip, neck, shoulder, head    duelVec
	kneeF, kneeB, ankleF, ankleB duelVec
	elbowF, elbowB, handF, handB duelVec
	// the samurai's sword (unused for the monk)
	mouth, sayaEnd     duelVec // the scabbard's mouth and its end
	tsuba, pommel, tip duelVec // the guard, the hilt's end and the blade's point
	shown              float64 // how much of the blade is out of the scabbard (0 … 1)
	sword              bool
}

// duelIK places the middle joint of a two-bone limb from root to target; bend picks the side it
// bends to (+1 anticlockwise of the root→target line). Out-of-reach targets are reached
// towards.
func duelIK(root, target duelVec, l1, l2, bend float64) (mid, end duelVec) {
	d := target.sub(root)
	n := d.len()
	lo, hi := math.Abs(l1-l2)+0.01, l1+l2-0.01
	if n < 1e-6 {
		d, n = dv(0, -1), 1
	}
	u := d.mul(1 / n)
	if n > hi {
		n = hi
	}
	if n < lo {
		n = lo
	}
	end = root.add(u.mul(n))
	ca := clampF((float64(l1*l1)+float64(n*n)-float64(l2*l2))/float64(2*l1*n), -1, 1)
	sa := math.Sqrt(1 - float64(ca*ca))
	// rotate u by ±acos(ca)
	r := duelVec{float64(u.x*ca) - float64(bend*float64(u.y*sa)), float64(u.y*ca) + float64(bend*float64(u.x*sa))}
	return root.add(r.mul(l1)), end
}

// solve turns a pose into joints. samurai adds the sword and scabbard.
func (p duelPose) solve(samurai bool) duelBody {
	var b duelBody
	b.hip = p.hip
	up := dv(math.Sin(p.lean), math.Cos(p.lean))
	b.neck = p.hip.add(up.mul(duelSpine))
	b.shoulder = p.hip.add(up.mul(duelShoulder))
	b.head = b.neck.add(dv(math.Sin(p.lean*1.3), math.Cos(p.lean*1.3)).mul(duelHeadUp))
	// Legs: knees bend forward (clockwise of hip→ankle when that points down).
	aF := p.footF.add(dv(0, duelAnkle))
	aB := p.footB.add(dv(0, duelAnkle))
	b.kneeF, b.ankleF = duelIK(p.hip, aF, duelThigh, duelShin, 1)
	b.kneeB, b.ankleB = duelIK(p.hip, aB, duelThigh, duelShin, 1)
	handF, handB := p.hip.add(p.handF), p.hip.add(p.handB)
	if samurai {
		b.sword = true
		ax := duelDir(p.saya + math.Pi) // out of the scabbard: forward and up
		base := p.hip.add(dv(2.4, 0.9))
		out := 1 - clampF(p.sheath, 0, 1)
		// Drawing, the hand goes forward and the far hand pulls the scabbard back (saya-biki).
		b.mouth = base.sub(ax.mul(float64(0.42 * float64(out*duelBlade))))
		b.sayaEnd = b.mouth.add(duelDir(p.saya).mul(duelSaya))
		sTsuba := b.mouth.add(ax.mul(float64(out * duelBlade)))
		sGrip := sTsuba.add(ax.mul(1.3))
		// Free of the scabbard the pose's grip and angle take over, blended in over the last
		// quarter of the draw so nothing jumps.
		w := smoothstep(0, 0.25, p.sheath)
		grip := p.hip.add(p.grip).lerp(sGrip, w)
		ang := lerpF(p.blade, duelNear(p.saya, p.blade), w)
		reach := lerpF(p.reach, 1, w)
		bd := duelDir(ang)
		b.tsuba = grip.sub(bd.mul(1.3))
		b.pommel = b.tsuba.sub(bd.mul(duelTsuka))
		b.shown = lerpF(1, out, w)
		b.tip = b.tsuba.add(bd.mul(float64(duelBlade * reach)))
		if w > 0 { // still partly in the scabbard: only the part out of it shows
			b.tip = b.tsuba.add(bd.mul(float64(duelBlade * b.shown)))
		}
		// The near hand holds the hilt (or hangs free while sheathed); the far hand joins it
		// at the pommel, or keeps to the scabbard's mouth.
		hilt := grip
		if p.sheath > 0 {
			hilt = sGrip.lerp(grip, 1-w)
			handF = handF.lerp(hilt, clampF(p.hold, 0, 1))
		} else {
			handF = hilt
		}
		handB = b.mouth.add(dv(0.4, 0.3)).lerp(b.pommel.add(bd.mul(1.2)), clampF(p.two, 0, 1))
	}
	// Arms: elbows bend down and out (clockwise when reaching forward).
	b.elbowF, b.handF = duelIK(b.shoulder, handF, duelUpper, duelFore, -1)
	b.elbowB, b.handB = duelIK(b.shoulder, handB, duelUpper, duelFore, -1)
	return b
}
