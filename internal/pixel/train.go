package pixel

import (
	"fmt"
	"math"
)

// /pixel train — a two-tone green local running through the snow at night past far-off snow
// mountains (mountain.go), seen three-quarter on from beside the line, small and low in the
// picture. The camera keeps pace with it, so the train holds still, its windows lit and a
// passenger or two asleep against the glass, while the line goes by: the masts that hold the
// overhead wire, the snowbank along the track, the lamplight's texture on the snow. Snow lies on
// the roof; flakes fall in the real space around the train, the near ones in front of it, and
// stream back past it.
//
// Typing drives it faster. Enter: a burst of speed. The headlamps swell, powder billows from the
// wheels and the pantograph arcs blue-white against the icy wire.
//
// Like rain, it's a pure function of the clock: the distance run comes from the idle drift and
// the distance typed, and everything beside the line is placed from it.

const (
	trainSalt = 0x7A1200
	trainSecs = 3.0 // seconds per unit of drift (0.12 s a tick)

	trainCruise = 3.2 // metres a second at rest (the world is drawn slower than the HUD's km/h)
	trainStride = 0.2 // metres run per dot typed (flat out, about 5 m/s more)
	trainLen    = 17.0
	trainHalf   = 1.42 // half its width
	trainFloor  = 0.85 // the body's lower edge above the rails' foot
	trainEaves  = 3.45
	trainGround = 0.42 // the snow's surface
)

var (
	matTrainLow   = shade(0x2C6A60)
	matTrainTrim  = shade(0x7FBFA8)
	matTrainSill  = shade(0x4A7F78)
	matTrainEdge  = shade(0xBFE3D2)
	matTrainDoor  = shade(0x9FD8C4)
	matTrainFace  = shade(0x3F8F7E)
	matTrainCream = shade(0xE9DDB8)
	matTrainAmber = shade(0xFFC766)
	matTrainCab   = shade(0xE89A45)
	matTrainBlind = shade(0xFFF6DA)
	matTrainLamp  = shade(0xFFF3CC)
	matTrainArc   = shade(0xE8F6FF)
	matTrainArcLo = shade(0x8FC4FF)
	toneWindow    = shades(5, 0x8A5A34, 0xFFD08A) // the windows' light on the snow
	toneBeam      = shades(5, 0x7F86A0, 0xFFF6DE) // the headlamps' light on the snow
	toneRail      = shades(4, 0x4A5670, 0xFFE6B0)
)

// railPt is a place in metres: s along the train from its cab (towards its tail), w across
// (towards us), h up.
type railPt struct{ s, w, h float64 }

// trainView is the camera, standing beside the line ahead of the train.
type trainView struct {
	p            *pen
	k            float64 // the picture's scale (1: the train is about 130 dots long)
	f, cx, cy    float64 // focal length and the image's centre, in dots
	cosYaw       float64
	sinYaw       float64
	run          float64 // metres run
	speed, surge float64 // metres a second; Enter's burst, 0..1
	left, right  int     // the picture's span, in dots
	burst        uint32  // the salt of this Enter's billow
	jolt         float64 // how far the carriage being drawn has dropped on its springs, in dots
}

var trainEye = railPt{-9.2, 7.6, 1.75}

const trainCosPitch, trainSinPitch = 0.999928, 0.0119997

func layTrain(p *pen, an spaceAnchor, st ambientState) trainView {
	lo, hi := p.span(an)
	span, band := hi-lo, float64(p.bot-p.top)
	// Small, and low in the picture: the country behind it is the scene.
	k := clampF(math.Min(band/385, span/480), 0.55, 0.9)
	v := trainView{p: p, k: k, f: 226 * k}
	v.cx = hi - clampF(float64(span*0.2), 4*k, 110*k) - float64(61*k)
	v.cy = float64(p.top) + float64(band*0.9) - float64(28*k)
	ds, dw := 3.6-trainEye.s, 0.2-trainEye.w // it looks at the train's near end
	d := far(ds, dw)
	v.cosYaw, v.sinYaw = ds/d, dw/d
	v.run = float64(trainCruise*trainTime(st)) + float64(trainStride*st.pos)
	v.surge = trainSurge(st)
	v.speed = trainCruise + float64(6*st.typedEnergyEased()) + float64(5*v.surge)
	v.left, v.right = max(0, int(lo)-6), min(p.c.w-1, int(hi)+6)
	v.burst = st.mix(trainSalt) + uint32(st.pick(trainSalt+1, st.eventKey(), 97))
	return v
}

func trainTime(st ambientState) float64 { return st.drift * trainSecs }

// trainSurge is Enter's burst of speed: it swells quickly and dies away with the event.
func trainSurge(st ambientState) float64 {
	return chrBump(0, 0.22, 0.55, 1, st.eventClock()/pixelEventTicks)
}

// see projects a place onto the canvas; z is how far ahead of the camera it is.
func (v trainView) see(q railPt) (at dotAt, z float64) {
	ds, dw, dh := q.s-trainEye.s, q.w-trainEye.w, q.h-trainEye.h
	z = float64(ds*v.cosYaw) + float64(dw*v.sinYaw)
	x := float64(ds*v.sinYaw) - float64(dw*v.cosYaw)
	z, y := float64(z*trainCosPitch)+float64(dh*trainSinPitch), float64(dh*trainCosPitch)-float64(z*trainSinPitch)
	z = math.Max(z, 0.1)
	return dotAt{v.cx + v.f*x/z, v.cy - v.f*y/z}, z
}

func (v trainView) at(s, w, h float64) dotAt { q, _ := v.see(railPt{s, w, h}); return q }

func (v trainView) line(a, b railPt, ink uint8, mat pixelMat) {
	p, _ := v.see(a)
	q, _ := v.see(b)
	v.p.line(p.x, p.y, q.x, q.y, ink, mat)
}

func (v trainView) quad(a, b, c, d railPt, ink uint8, mat pixelMat, dens float64) {
	ps := make([]dotAt, 4)
	for i, q := range [4]railPt{a, b, c, d} {
		ps[i], _ = v.see(q)
	}
	v.p.poly(ps, ink, mat, dens)
}

// pass is where a thing that stands s0 metres along the line is now, beside the running train:
// it comes in ahead at from, falls back, and comes round again every span metres.
func (v trainView) pass(s0, from, span float64) float64 { return from + wrapModF(s0+v.run, span) }

// trainJoint is how far apart the rail joints are; trainJolt how far, in dots, a carriage drops
// on its springs as a wheel comes over one.
const trainJoint, trainJolt = 12.5, 1.0

// jolted is the view of the carriage from s0, long metres, as it rides its springs: it drops a
// dot as each of its wheels comes over a rail joint, and now and then on the rougher track
// between. It's all of it at once, whole dots, so the body jumps without its edges shimmering.
// The joints reach each carriage in turn, and come quicker as the train speeds up.
func (v trainView) jolted(s0, long float64, salt uint32) trainView {
	drop := hash01(int(math.Floor(v.run/0.5)), trainSalt+salt) < 0.1 // a rough patch, half a metre
	for _, o := range [4]float64{0.135, 0.24, 0.73, 0.835} {         // the axles, along it
		if wrapModF(v.run-s0-float64(o*long), trainJoint) < 0.42 {
			drop = true
		}
	}
	if drop {
		return v.dropped(trainJolt)
	}
	return v
}

// chuffed is the view of the locomotive, which nods on its springs with each beat of its
// cylinders, as each puff of smoke goes up the chimney.
func (v trainView) chuffed() trainView {
	if wrapModF(v.run, steamEvery) < 0.5 || wrapModF(v.run-steamCab, trainJoint) < 0.42 {
		return v.dropped(trainJolt)
	}
	return v
}

func (v trainView) dropped(by float64) trainView {
	v.cy += by
	v.jolt += by
	return v
}

// still is the view of the wheels under the carriage: they stay on the rails.
func (v trainView) still() trainView { return v.dropped(-v.jolt) }

func drawTrainField(c *dotCanvas, an spaceAnchor, st ambientState) {
	p := newPen(c, an)
	if p.bot-p.top < 40 {
		return
	}
	v := layTrain(p, an, st)
	t := trainTime(st)
	layCountry(v, an, st).draw()
	v.drawMasts()
	v.drawWire()
	v.drawSnowfield()
	v.drawFlakes(st, t, false)
	v.jolted(trainLen+0.7, trainLen, 61).drawCar(trainLen+0.7, trainLen, localCar)
	cab := v.jolted(0, trainLen, 60)
	cab.drawBody(st)
	cab.drawQuilt()
	v.drawBank(1)
	v.drawPowder(st, t)
	cab.drawArc(st)
	for _, side := range [2]float64{1, -1} {
		q := v.at(0, side*0.88, 1.42)
		p.glow(q.x, q.y, 5*v.k, (16+float64(10*v.surge))*v.k, 0.42+float64(0.3*v.surge), toneWarm.at(0.6))
	}
	v.drawFlakes(st, t, true)
}

// livery is how a carriage behind the leading one is painted.
type livery struct {
	low, trim, lit pixelMat
	pane, gap      float64 // its windows' width, and the wall between two
}

var localCar = livery{matTrainLow, matTrainTrim, matTrainAmber, 1.2, 0.55}

// drawCar: a carriage in the train, from s0 back, its windows lit and snow along its roof.
func (v trainView) drawCar(s0, long float64, l livery) {
	const hw = trainHalf
	side := func(a, b, lo, hi float64, ink uint8, mat pixelMat, dens float64) {
		v.quad(railPt{a, hw, lo}, railPt{b, hw, lo}, railPt{b, hw, hi}, railPt{a, hw, hi}, ink, mat, dens)
	}
	end := s0 + long
	side(s0, end, 0.55, trainEaves, inkMid, l.low, 0)
	side(s0, end, trainFloor, 1.8, inkMid, l.low, 0.62)
	v.line(railPt{s0, hw, 1.82}, railPt{end, hw, 1.82}, inkNear, l.trim)
	for s := s0 + 0.7; s+l.pane < end-0.4; s += l.pane + l.gap {
		side(s, s+l.pane, 1.98, 2.88, inkLight, l.lit, 1)
	}
	v.line(railPt{s0, hw, trainFloor}, railPt{s0, hw, trainEaves}, inkNear, l.trim)
	v.drawRoof(s0, end)
}

// drawRoof: the snow lying along a roof from s0 to s1.
func (v trainView) drawRoof(s0, s1 float64) {
	p := v.p
	for s := s0; s <= s1; s += 0.03 / v.k {
		a, b := v.at(s, 0.95, 3.8), v.at(s, 1.45, 3.47)
		top := a.y - (0.24+float64(0.1*chrNoise(s*1.1, trainSalt+50)))*v.f/far(s-trainEye.s, 6.6)
		low := b.y + float64(1.6*v.k*chrNoise(s*2.3, trainSalt+51))
		x := roundInt((a.x + b.x) / 2)
		for y := roundInt(top); y <= roundInt(low); y++ {
			u := (float64(y) - top) / (low - top + 0.01)
			if u < 0.6 {
				p.set(x, y, inkLight, toneSnow.at(1))
			} else if iceDither(x, y, 1.25-float64(0.75*u), trainSalt+52) {
				p.set(x, y, inkLight, toneSnow.at(0.6))
			} else {
				p.erase(x, y)
			}
		}
	}
}

// drawMasts: the masts beyond the track, one every 26 m, and the wire they hold up.
func (v trainView) drawMasts() {
	for i := 0; i < 5; i++ {
		s := v.pass(float64(26*i), -7, 130)
		foot, z := v.see(railPt{s, -2.9, trainGround})
		if foot.x > float64(v.right)+30 {
			continue
		}
		dim := 1 - clampF((z-55)/65, 0, 1) // gone before it comes round again
		if dim < 0.08 {
			continue
		}
		mat := toneSteel.at(clampF(1.3-z/30, 0.1, 0.8) * dim)
		top := v.at(s, -2.9, 6.4)
		v.p.line(foot.x, foot.y, top.x, top.y, inkMid, mat)
		if z < 16 {
			v.p.line(foot.x+1, foot.y, top.x+1, top.y, inkMid, mat)
		}
		v.line(railPt{s, -2.9, 5.9}, railPt{s, 0.3, 5.75}, inkMid, mat)
		v.line(railPt{s, -2.9, 5.1}, railPt{s, 0.3, 5.75}, inkMid, mat)
	}
}

// drawWire draws the overhead wire the masts hold.
func (v trainView) drawWire() {
	a := v.at(-4.6, 0, 5.34)
	for s := -4.2; s < 60; s += 0.4 + float64(0.02*(s+4.2)) {
		b := v.at(s, 0, 5.34)
		v.p.line(a.x, a.y, b.x, b.y, inkMid, toneSteel.at(0.2))
		a = b
	}
}

// trainWindows are the side's doors' panes and windows: from and to, along the train.
var trainWindows = [...][2]float64{{2.5, 3.5}, {3.8, 4.8}, {5.1, 6.1}, {8.3, 9.5}, {9.9, 11.1}, {13.5, 14.9}, {15.4, 16.6}}
var trainDoors = [...][2]float64{{0.9, 2.1}, {6.6, 7.8}, {11.7, 12.9}}

// drawSnowfield: the snow shows only where light falls on it. Each dot is cast onto the ground,
// so the light lies in perspective and the snow's lumps slide back past the train.
func (v trainView) drawSnowfield() {
	p := v.p
	for y := roundInt(v.cy) + 3; y < p.bot; y++ {
		z := v.f * (trainEye.h - trainGround) / (float64(y) - v.cy)
		ey := (float64(y) - v.cy - float64(30*v.k)) / (46 * v.k)
		if ey > 1.15 {
			break
		}
		for x := v.left; x <= v.right; x++ {
			across := (float64(x) - v.cx) * z / v.f
			s := trainEye.s + float64(z*v.cosYaw) + float64(across*v.sinYaw)
			w := trainEye.w + float64(z*v.sinYaw) - float64(across*v.cosYaw)
			lie := s - v.run // where this snow lies along the line
			ex := (float64(x) - v.cx - float64(4*v.k)) / (118 * v.k)
			edge := clampF(1.15-far(ex, ey), 0, 1)
			d := edge * 0.27 * clampF((chrNoise2(lie*0.5, float64(w*1.1)+50, trainSalt+30)-0.38)*2.6, 0, 1)
			mat := toneSnow.at(0.2)
			lump := 0.55 + float64(0.75*chrNoise2(lie*1.4, float64(w*2.6)+50, trainSalt+31))
			if w > 1.7 {
				g := clampF(1.1-(w-1.7)/4.6, 0, 1)
				if q := g * g * lump; q > d && v.lampReaches(s, w) {
					d, mat = q, toneWindow.at(g)
				}
			}
			if s < 0 {
				g := mbExp(-((s+2.3)*(s+2.3)/4.2 + w*w/4.5)) * (0.95 + float64(0.4*v.surge))
				if g*lump > d {
					d, mat = g*lump, toneBeam.at(g*1.1)
				}
			}
			if s < 0.3 && math.Abs(math.Abs(w)-0.75) < 0.13 { // the rails' swept grooves
				d *= 0.05
			}
			if d > 0 && p.c.at(x, y) == inkNone && iceDither(x, y, d, trainSalt+32) {
				p.set(x, y, inkFar, mat)
			}
		}
	}
	for _, w := range [2]float64{0.75, -0.75} {
		for s := -4.4; s < 0.2; s += 0.02 {
			q := v.at(s, w, trainGround+0.03)
			x, y := roundInt(q.x), roundInt(q.y)
			if iceHash(x, y, trainSalt+33) < (s+5)/2 {
				p.set(x, y, inkNear, toneRail.at((s+4.4)/4))
			}
		}
	}
}

// lampReaches reports whether a window's light falls at (s, w), spreading a little as it goes.
func (v trainView) lampReaches(s, w float64) bool {
	give := (w - 1.7) * 0.22
	for _, q := range trainWindows {
		if s > q[0]-give && s < q[1]+give {
			return true
		}
	}
	for _, q := range trainDoors {
		if s > q[0]+0.1-give && s < q[1]-0.1+give {
			return true
		}
	}
	return false
}

func (v trainView) drawBody(st ambientState) {
	p, k := v.p, v.k
	const hw, h0, h1, L = trainHalf, trainFloor, trainEaves, trainLen
	side := func(s0, s1, b, t float64, ink uint8, mat pixelMat, dens float64) {
		v.quad(railPt{s0, hw, b}, railPt{s1, hw, b}, railPt{s1, hw, t}, railPt{s0, hw, t}, ink, mat, dens)
	}
	along := func(w, h float64, ink uint8, mat pixelMat) { v.line(railPt{0, w, h}, railPt{L, w, h}, ink, mat) }
	side(0, L, h0, h1, inkMid, matTrainLow, 0)
	side(0, L, h0, 1.7, inkMid, matTrainLow, 0.5)
	along(hw, 1.72, inkNear, matTrainTrim)
	along(hw, h0, inkNear, matTrainSill)
	for _, d := range trainDoors {
		side(d[0], d[1], h0, 3.05, inkMid, matTrainLow, 0)
		for _, s := range d {
			v.line(railPt{s, hw, h0}, railPt{s, hw, 3.05}, inkNear, matTrainTrim)
		}
		mid := (d[0] + d[1]) / 2
		side(d[0]+0.14, mid-0.08, 1.85, 2.8, inkLight, matTrainAmber, 1)
		side(mid+0.08, d[1]-0.14, 1.85, 2.8, inkLight, matTrainAmber, 1)
	}
	for _, q := range trainWindows {
		side(q[0], q[1], 1.95, 2.85, inkLight, matTrainAmber, 1)
	}
	// Passengers asleep against the glass, in seats of their own each showing.
	seats := [3][2]int{{1, 3}, {2, 4}, {0, 3}}
	for _, i := range seats[st.pick(trainSalt+40, 0, len(seats))] {
		q := trainWindows[i]
		s := (q[0]+q[1])/2 + 0.05
		head := v.at(s, hw, 2.2)
		z := k / (1 + float64(s*0.05))
		p.disc(head.x, head.y, 3.1*z, inkNone, matNone)
		p.disc(head.x+float64(0.5*k), head.y+float64(5*z), 4*z, inkNone, matNone)
	}
	along(hw, h1-0.1, inkNear, matTrainCream)

	// The cab's end.
	face := [7]railPt{{0, hw, h0}, {0, hw, h1}, {0, 0.95, 3.78}, {0, 0, 3.92}, {0, -0.95, 3.78}, {0, -hw, h1}, {0, -hw, h0}}
	var ps [7]dotAt
	for i, q := range face {
		ps[i], _ = v.see(q)
	}
	p.poly(ps[:], inkNone, matNone, 0)
	front := func(w0, w1, b, t float64, ink uint8, mat pixelMat, dens float64) {
		v.quad(railPt{0, w0, b}, railPt{0, w1, b}, railPt{0, w1, t}, railPt{0, w0, t}, ink, mat, dens)
	}
	front(hw, -hw, h0, 1.95, inkNear, matTrainFace, 0.62)
	v.line(railPt{0, hw, 1.97}, railPt{0, -hw, 1.97}, inkHero, matTrainCream)
	v.line(railPt{0, hw, 2.03}, railPt{0, -hw, 2.03}, inkHero, matTrainCream)
	for i := range face {
		v.line(face[i], face[(i+1)%len(face)], inkHero, matTrainEdge)
	}
	front(1.25, 0.5, 2.15, 3.05, inkHero, matTrainCab, 1)
	front(-0.5, -1.25, 2.15, 3.05, inkHero, matTrainCab, 1)
	front(0.36, -0.36, 0.95, 3.15, inkNone, matNone, 0) // the door between the cars
	v.line(railPt{0, 0.36, 0.95}, railPt{0, 0.36, 3.15}, inkHero, matTrainDoor)
	v.line(railPt{0, -0.36, 0.95}, railPt{0, -0.36, 3.15}, inkHero, matTrainDoor)
	front(0.22, -0.22, 2.15, 3.0, inkHero, matTrainCab, 1)
	front(0.62, -0.62, 3.28, 3.62, inkLight, matTrainBlind, 1) // the destination blind
	rest := v.still()
	for _, w := range [2]float64{0.88, -0.88} {
		q := rest.at(0, w, 1.42) // where it rests: one dot up or down would jump a whole cell
		// Centred on a cell, so the lamp is round and its light keeps its own colour.
		x, y := float64(math.Floor(q.x/2)*2)+0.5, float64(math.Floor(q.y/4)*4)+1.5
		r := 5.5 * k
		p.blank(roundInt(x-r), roundInt(y-r), roundInt(x+r), roundInt(y+r+1))
		p.disc(x, y, 4.3*k, inkLight, matTrainLamp)
	}

	// Underneath: the skirt, half-buried wheels, the bogies' frames, a box of batteries.
	for _, w := range [2]float64{1, -1} {
		v.line(railPt{0, 1.2 * w, h0}, railPt{0, w, 0.5}, inkNear, toneSteel.at(0.4))
	}
	v.line(railPt{0, 1, 0.5}, railPt{0, -1, 0.5}, inkNear, toneSteel.at(0.65))
	v.line(railPt{0, 1, 0.55}, railPt{0, -1, 0.55}, inkNear, toneSteel.at(0.65))
	for _, s := range [4]float64{2.3, 4.1, 12.4, 14.2} {
		q := rest.at(s, 1.15, trainGround)
		r := v.f * 0.36 / far(s-trainEye.s, 1.15-trainEye.w)
		for y := roundInt(q.y - r); y <= roundInt(q.y); y++ {
			for x := roundInt(q.x - r); x <= roundInt(q.x+r); x++ {
				if far(float64(x)-q.x, float64(y)-q.y) <= r && p.c.at(x, y) == inkNone {
					p.set(x, y, inkMid, toneSteel.at(0.35))
				}
			}
		}
	}
	for _, b := range [2][2]float64{{1.7, 4.7}, {11.8, 14.8}} {
		rest.line(railPt{b[0], 1.2, 0.66}, railPt{b[1], 1.2, 0.66}, inkNear, toneSteel.at(0.55))
	}
	v.line(railPt{5.4, 1.2, 0.62}, railPt{8.6, 1.2, 0.62}, inkNear, toneSteel.at(0.25))
	v.drawPantograph()
}

// drawPantograph draws the arm on the roof, up against the wire.
func (v trainView) drawPantograph() {
	v.line(railPt{7, 0, 3.85}, railPt{8.2, 0, 4.7}, inkNear, toneSteel.at(0.8))
	v.line(railPt{8.2, 0, 4.7}, railPt{7.2, 0, 5.3}, inkNear, toneSteel.at(0.8))
	v.line(railPt{7.2, 0.8, 5.3}, railPt{7.2, -0.8, 5.3}, inkNear, toneSteel.at(1))
}

// drawQuilt: the snow riding on the roof, over the cab's brow and on the coupler.
func (v trainView) drawQuilt() {
	p, step := v.p, 0.03/v.k
	v.drawRoof(0, trainLen)
	for w := -trainHalf; w <= trainHalf; w += step {
		h := 3.92 - float64(0.156*w*w)
		if math.Abs(w) > 0.95 {
			h = 3.78 - float64((math.Abs(w)-0.95)*0.7)
		}
		q := v.at(0, w, h)
		for y := -roundInt(4 * v.k); y <= roundInt(0.4+float64(1.2*chrNoise(float64(w*4)+20, trainSalt+53))); y++ {
			p.set(roundInt(q.x), roundInt(q.y)+y, inkLight, toneSnow.at(1))
		}
	}
	for w := -1.15; w <= 1.15; w += step {
		q := v.at(0, w, 0.62)
		for y := 0; y <= roundInt(1.6*v.k*chrNoise(float64(w*3)+29, trainSalt+54)); y++ {
			p.set(roundInt(q.x), roundInt(q.y)-y, inkLight, toneSnow.at(1))
		}
	}
}

// drawBank: the bank ploughed up beside the track. It belongs to the world, so its crest runs
// back past the wheels.
func (v trainView) drawBank(high float64) {
	for s := 0.3; s <= 2*trainLen; s += 0.024 / v.k {
		foot := v.at(s, 1.75, trainGround-0.04)
		h := (0.12 + float64(0.34*chrNoise((s-v.run)*0.9, trainSalt+55))) * high * v.f / far(s-trainEye.s, 5.8)
		for q := 0; q <= roundInt(h); q++ {
			x, y, u := roundInt(foot.x), roundInt(foot.y)-q, float64(q)/h
			switch {
			case u > 0.75:
				v.p.set(x, y, inkHero, toneSnow.at(0.88))
			case iceDither(x, y, 0.35+float64(0.4*u), trainSalt+56):
				v.p.set(x, y, inkHero, toneSnow.at(0.5))
			default:
				v.p.erase(x, y)
			}
		}
	}
}

// drawPowder: snow thrown up at the wheels lifts, spreads and falls behind; more of it with
// speed, and a billow of its own for each Enter.
func (v trainView) drawPowder(st ambientState, t float64) {
	puff := func(i int, salt uint32, age, life float64) {
		h := func(k int) float64 { return hash01(i*8+k, salt) }
		s := float64(16*h(4)*(0.4+float64(0.6*h(4)))) + float64(age*life*v.speed*0.55)
		if s > trainLen+1 {
			return
		}
		w := 1.7 + float64(age*(0.5+float64(1.3*h(5))))
		up := trainGround + float64((0.15+float64(0.85*h(6)))*4*age*(1-age)*(0.35+float64(v.speed*0.07)))
		q := v.at(s, w, up)
		x, y := roundInt(q.x), roundInt(q.y)
		if age > 0.3 || v.p.c.at(x, y) < inkHero {
			v.p.set(x, y, inkHero, toneSnow.at(0.95-float64(0.6*age)))
		}
	}
	salt := st.mix(trainSalt + 60)
	share := 0.28 + float64(0.6*clampF((v.speed-trainCruise)/9, 0, 1))
	for i := 0; i < int(170*v.k); i++ {
		if hash01(i*8, salt) > share {
			continue
		}
		life := 0.9 + float64(0.7*hash01(i*8+1, salt))
		puff(i, salt, wrapModF(t+float64(hash01(i*8+2, salt)*life), life)/life, life)
	}
	if st.event > 0 {
		for i := 0; i < int(90*v.k); i++ {
			age := (st.eventClock() - float64(9*hash01(i*8, v.burst))) / 8 // ticks
			if age > 0 && age < 1 {
				puff(i, v.burst, age, 1)
			}
		}
	}
}

// drawArc: the pantograph arcing against the icy wire, once or twice in Enter's burst.
func (v trainView) drawArc(st ambientState) {
	if st.event <= 0 {
		return
	}
	at := st.eventClock()
	first := 3 + float64(1.5*st.vary(trainSalt+70, st.eventKey()))
	again := first + 4 + float64(st.pick(trainSalt+71, st.eventKey(), 3))
	for _, from := range [2]float64{first, again} {
		if at < from || at > from+1.6 {
			continue
		}
		q := v.at(7.2, 0, 5.34)
		v.p.disc(q.x, q.y, 1.8*v.k, inkLight, matTrainArc)
		v.p.glow(q.x, q.y, 2*v.k, 13*v.k, 0.7*(1-(at-from)/1.8), matTrainArcLo)
	}
}

// drawFlakes: flakes fall in the real space around the train and are swept back past it, each
// smeared along its path by the speed. The ones between us and the train are drawn over it.
func (v trainView) drawFlakes(st ambientState, t float64, near bool) {
	salt := st.mix(trainSalt + 80)
	for i := 0; i < 420; i++ {
		h := func(k int) float64 { return hash01(i*8+k, salt) }
		w := -16 + float64(22*h(1))
		if (w > 1.8) != near {
			continue
		}
		s := v.pass(h(2)*44, -8, 44)
		up := trainGround + 9 - wrapModF(float64(h(3)*9)+float64(t*(0.7+float64(0.5*h(4)))), 9)
		w += float64(0.25 * sinOf(float64(t*0.9)+float64(i)))
		if far(s-trainEye.s, w-trainEye.w) < 3.2 {
			continue
		}
		a, z := v.see(railPt{s, w, up})
		if z < 1 {
			continue
		}
		b := v.at(s-float64(v.speed*0.035), w, up+0.03)
		mat := toneSnow.at(0.08 + float64(0.85*clampF(1.35-z/17, 0, 1)))
		if s < 1 { // crossing the headlamps
			lit := clampF(1-far(s+2, w)/4.5, 0, 1) * clampF(1.4-math.Abs(up-1.4)/1.5, 0, 1)
			if lit > 0.15 {
				mat = toneWarm.at(0.3 + lit)
			}
		}
		ink, over := inkMid, inkMid
		if near {
			ink, over = inkLight, inkLight+1
		}
		n := math.Min(5, math.Round(math.Max(math.Abs(a.x-b.x), math.Abs(a.y-b.y))))
		for j := 0.0; j <= n; j++ {
			u := j / math.Max(1, n)
			x, y := roundInt(lerpF(a.x, b.x, u)), roundInt(lerpF(a.y, b.y, u))
			v.p.air(x, y, ink, over, mat)
			if z < 6.5 {
				v.p.air(x, y+1, ink, over, mat)
				if n == 0 {
					v.p.air(x+1, y, ink, over, mat)
					v.p.air(x+1, y+1, ink, over, mat)
				}
			}
		}
	}
}

const trainToast = "✦ train · a local in the snow · typing drives it faster · Enter: a burst of speed"

// trainReadout is the HUD figure: its speed.
func trainReadout(st ambientState) string {
	return fmt.Sprintf("%d km/h", roundInt(38+float64(34*st.typedEnergyEased())+float64(14*trainSurge(st))))
}
