package pixel

import "math"

// /pixel steam — the same winter country and the same place beside the line as /pixel train, but
// what comes by is an old coal-fired steam locomotive: round smokebox door and headlamp towards
// us, red wheels and a rod going round, the fire's glow under the cab, a tender heaped with coal
// and wooden carriages behind, all under a long bank of smoke that hangs where it was left.
//
// Typing drives it faster. Enter: the whistle blows, the smoke thickens and sparks fly.

const (
	steamHub    = 2.5 // the boiler's centre line
	steamRound  = 0.86
	steamCab    = 6.6 // where the cab begins
	steamCabEnd = 8.9
	steamTender = 9.5
	steamCars   = 15.0
	steamEvery  = 1.55 // metres run between two puffs of smoke
)

var (
	matIron   = shade(0x56607A)
	matIronHi = shade(0xAEBBD6)
	matIronLo = shade(0x3A435A)
	matWheel  = shade(0xC2413A)
	matRod    = shade(0xDCE4F4)
	matFire   = shade(0xFF8A3C)
	matCoal   = shade(0x85766A)
	matBrass  = shade(0xE0B25A)
	matWood   = shade(0x8F3B37)
	matWoodHi = shade(0xD98A6A)
	matGlow   = shade(0xFFCF80) // lamplight in the windows
	toneSmoke = shades(6, 0x3E3F48, 0x8F8D92, 0xFBF5EE)
)

var steamCar = livery{matWood, matWoodHi, matGlow, 1.0, 0.6}

func drawSteamField(c *dotCanvas, an spaceAnchor, st ambientState) {
	p := newPen(c, an)
	if p.bot-p.top < 40 {
		return
	}
	v := layTrain(p, an, st)
	t := trainTime(st)
	layCountry(v, an, st).draw()
	v.drawSnowfield()
	v.drawFlakes(st, t, false)
	for n := 2; n >= 0; n-- {
		s0 := steamCars + float64(15.6*float64(n))
		v.jolted(s0, 15, 62+uint32(n)).drawCar(s0, 15, steamCar)
	}
	v.jolted(steamTender, 4.9, 65).drawTender()
	engine := v.chuffed()
	engine.drawEngine()
	v.drawBank(0.2)
	v.drawSmoke(st)
	v.drawPowder(st, t)
	engine.drawWhistle(st)
	q := v.at(-0.1, 0, steamHub+steamRound+0.2)
	p.glow(q.x, q.y, 4*v.k, (18+float64(10*v.surge))*v.k, 0.45+float64(0.3*v.surge), toneWarm.at(0.6))
	v.drawFlakes(st, t, true)
}

// hoop is the point at angle a (0 towards us, a quarter turn up) round a barrel of radius r.
func hoop(s, r, a float64) railPt {
	sin, cos := mbSinCos(a)
	return railPt{s, r * cos, steamHub + float64(r*sin)}
}

// face fills the disc that a circle across the line makes: its face towards the camera.
func (v trainView) face(s, w, h, r float64, ink uint8, mat pixelMat, dens float64) {
	ps := make([]dotAt, 28)
	for i := range ps {
		sin, cos := mbSinCos(mbTwoPi * float64(i) / 28)
		ps[i] = v.at(s, w+float64(r*cos), h+float64(r*sin))
	}
	v.p.poly(ps, ink, mat, dens)
}

func (v trainView) faceRing(s, w, h, r float64, ink uint8, mat pixelMat) {
	a := v.at(s, w+r, h)
	for i := 1; i <= 40; i++ {
		sin, cos := mbSinCos(mbTwoPi * float64(i) / 40)
		b := v.at(s, w+float64(r*cos), h+float64(r*sin))
		v.p.line(a.x, a.y, b.x, b.y, ink, mat)
		a = b
	}
}

// wheel stands along the line, turned by a: a solid red rim round a dark middle, where one
// spoke shows it going round.
func (v trainView) wheel(s, w, r, a float64) {
	h := trainGround + r
	oval := func(r float64) []dotAt {
		ps := make([]dotAt, 24)
		for i := range ps {
			sin, cos := mbSinCos(mbTwoPi * float64(i) / 24)
			ps[i] = v.at(s+float64(r*cos), w, h+float64(r*sin))
		}
		return ps
	}
	v.p.poly(oval(r), inkHero, matWheel, 1)
	v.p.poly(oval(r*0.6), inkHero, matWheel, 0)
	sin, cos := mbSinCos(a)
	v.line(railPt{s - float64(0.6*r*cos), w, h - float64(0.6*r*sin)}, railPt{s + float64(0.6*r*cos), w, h + float64(0.6*r*sin)}, inkHero, matWheel)
}

func (v trainView) drawEngine() {
	p := v.p
	const side = 1.25
	wall := func(s0, s1, w, b, t float64, ink uint8, mat pixelMat, dens float64) {
		v.quad(railPt{s0, w, b}, railPt{s1, w, b}, railPt{s1, w, t}, railPt{s0, w, t}, ink, mat, dens)
	}
	across := func(s, w0, w1, b, t float64, ink uint8, mat pixelMat, dens float64) {
		v.quad(railPt{s, w0, b}, railPt{s, w1, b}, railPt{s, w1, t}, railPt{s, w0, t}, ink, mat, dens)
	}

	// The cab: its far and near walls, the front with its spectacle glass, snow on the roof.
	wall(steamCab, steamCabEnd, 1.4, 1.2, 3.65, inkNear, matIron, 0.55)
	wall(steamCab+0.5, steamCabEnd-0.5, 1.4, 2.35, 3.2, inkLight, matGlow, 1)
	across(steamCab, 1.4, -1.4, 1.7, 3.65, inkNear, matIronLo, 0.4)
	across(steamCab, 1.3, 0.95, 2.6, 3.25, inkLight, matGlow, 1)
	v.line(railPt{steamCab, 1.4, 1.2}, railPt{steamCab, 1.4, 3.65}, inkNear, matIronHi)
	v.line(railPt{steamCab, 1.4, 1.2}, railPt{steamCabEnd, 1.4, 1.2}, inkNear, matIronHi)
	for s := steamCab - 0.3; s <= steamCabEnd+0.3; s += 0.03 / v.k {
		for w := -1.4; w <= 1.5; w += 0.05 / v.k {
			q := v.at(s, w, 3.95-float64(0.16*w*w))
			p.set(roundInt(q.x), roundInt(q.y), inkLight, toneSnow.at(1))
			p.set(roundInt(q.x), roundInt(q.y)-1, inkLight, toneSnow.at(1))
		}
	}

	// Under the boiler: frames, wheels, rod, the fire. The wheels and the rod stay on the rails
	// while the rest of it rides its springs.
	wall(0.2, steamCabEnd, 0.9, 0.7, 1.75, inkNone, matNone, 0)
	turn := v.run / 0.84
	const back, front, big = 5.35, 3.25, 0.84
	rest := v.still()
	rest.wheel(8.4, 1.0, 0.42, -turn*1.9)
	rest.wheel(back, 1.0, big, -turn)
	rest.wheel(front, 1.0, big, -turn)
	rest.wheel(1.75, 1.0, 0.4, -turn*2)
	rest.wheel(0.55, 1.0, 0.4, -turn*2)
	sin, cos := mbSinCos(-turn)
	rs, rh := 0.36*cos, trainGround+big+float64(0.36*sin)
	rest.line(railPt{front + rs, 1.12, rh}, railPt{back + rs, 1.12, rh}, inkHero, matRod)
	pin, head := rest.at(front+rs, 1.12, rh), v.at(1.9, 1.2, 1.3) // from the wheel to the crosshead
	p.line(pin.x, pin.y, head.x, head.y, inkHero, matRod)
	wall(6.7, 7.5, 1.15, 0.95, 1.4, inkLight, matFire, 1)

	// The boiler, in strips round it: moonlight along its shoulder, dark flanks.
	const strips, from, to = 11, -1.15, 1.37 // the part of it that faces us
	for i := 0; i < strips; i++ {
		a0, a1 := from+(to-from)*float64(i)/strips, from+(to-from)*float64(i+1)/strips
		mid := (a0+a1)/2 - 0.98
		lit := mbExp(-mid * mid / 0.09)
		mat, dens := matIronLo, 0.9
		switch {
		case lit > 0.45:
			mat, dens = matIronHi, 1
		case lit > 0.08:
			mat = matIron
		}
		v.quad(hoop(0.2, steamRound, a0), hoop(steamCab, steamRound, a0), hoop(steamCab, steamRound, a1), hoop(0.2, steamRound, a1), inkNear, mat, dens)
	}
	for _, s := range [2]float64{2.3, 4.7} { // brass bands
		for a := from; a < to; a += 0.04 {
			h := hoop(s, steamRound, a)
			q := v.at(h.s, h.w, h.h)
			p.set(roundInt(q.x), roundInt(q.y), inkHero, matBrass)
		}
	}
	// Running board.
	v.line(railPt{0.3, side, 1.62}, railPt{steamCab, side, 1.62}, inkHero, matIronHi)
	// Cylinder.
	wall(1.0, 2.2, side, 1.05, 1.5, inkNear, matIronHi, 1)

	// Domes and chimney, upright drums.
	drum := func(s, r, b, t float64, mat pixelMat) {
		for h := b; h <= t; h += 0.03 / v.k {
			rr := r
			if t-h < 0.18 && mat == matBrass {
				rr = r * (0.55 + float64(2.5*(t-h)))
			}
			q, z := v.see(railPt{s, 0, h})
			n := rr * v.f / z
			for x := -n; x <= n; x++ {
				m := mat
				if x > n*0.35 {
					m = matIron
				}
				p.set(roundInt(q.x+x), roundInt(q.y), inkNear, m)
			}
		}
	}
	drum(5.3, 0.3, 3.3, 3.75, matIronHi)
	drum(3.4, 0.36, 3.3, 3.95, matBrass)
	drum(0.95, 0.24, 3.25, 4.35, matIronHi)
	drum(0.95, 0.34, 4.35, 4.55, matIronHi)

	// The smokebox: its round door towards us.
	v.face(0.2, 0, steamHub, steamRound, inkNear, matIronLo, 1)
	v.faceRing(0.2, 0, steamHub, steamRound, inkHero, matIronHi)
	v.faceRing(0.12, 0, steamHub, 0.52, inkNear, matIron)
	hub := v.at(0.1, 0, steamHub)
	p.disc(hub.x, hub.y, 1.6*v.k, inkHero, matBrass)

	// Buffer beam, and the slatted cowcatcher below it, sweeping forward to a point.
	for w := -1.3; w <= 1.31; w += 0.2 {
		a, b := v.at(-0.3, w, 1.2), v.at(-1.55+float64(0.85*math.Abs(w)), w*0.92, trainGround+0.08)
		mat := matIronHi
		if w < -0.1 {
			mat = matIron
		}
		p.line(a.x, a.y, b.x, b.y, inkHero, mat)
	}
	for _, w := range [2]float64{1.3, -1.3} {
		a, b := v.at(-1.55+0.85*1.3, w*0.92, trainGround+0.08), v.at(-1.55, 0, trainGround+0.08)
		p.line(a.x, a.y, b.x, b.y, inkHero, matRod)
	}
	across(-0.3, side+0.1, -side-0.1, 1.2, 1.55, inkHero, matWheel, 1)

	// Headlamp over the door, and two small ones on the beam. The big one stays where it rests:
	// one dot up or down would jump it a whole cell.
	q := rest.at(-0.05, 0, steamHub+steamRound+0.18)
	x, y := float64(math.Floor(q.x/2)*2)+0.5, float64(math.Floor(q.y/4)*4)+1.5
	p.disc(x, y, 3.4*v.k, inkLight, matTrainLamp)
	for _, w := range [2]float64{0.95, -0.95} {
		q := v.at(-0.35, w, 1.84)
		p.disc(q.x, q.y, 1.7*v.k, inkLight, matTrainLamp)
	}
}

func cosOf(a float64) float64 { _, c := mbSinCos(a); return c }

// drawTender: the tender, heaped with coal.
func (v trainView) drawTender() {
	const a, b, w = steamTender, steamTender + 4.9, 1.35
	v.quad(railPt{a, w, 0.95}, railPt{b, w, 0.95}, railPt{b, w, 2.7}, railPt{a, w, 2.7}, inkNear, matIron, 0.6)
	v.quad(railPt{a, w, 0.95}, railPt{a, -w, 0.95}, railPt{a, -w, 2.7}, railPt{a, w, 2.7}, inkNear, matIronLo, 0.3)
	v.line(railPt{a, w, 2.72}, railPt{b, w, 2.72}, inkNear, matIronHi)
	v.line(railPt{a, w, 0.95}, railPt{a, w, 2.7}, inkNear, matIronHi)
	for s := b - 0.2; s > a+0.1; s -= 0.05 / v.k {
		top := 2.75 + float64(1.15*chrBump(a-0.3, a+0.6, b-0.9, b, s)) + float64(0.22*chrNoise(s*2.6, trainSalt+110))
		x0 := v.at(s, 0.5, top)
		y1 := v.at(s, w, 2.76)
		for y := roundInt(x0.y); y < roundInt(y1.y); y++ {
			if y == roundInt(x0.y) || iceHash(roundInt(s*9), y, trainSalt+111) > 0.42 {
				v.p.set(roundInt(x0.x), y, inkNear, matCoal)
			} else {
				v.p.erase(roundInt(x0.x), y)
			}
		}
	}
	for _, s := range [3]float64{a + 1, a + 2.4, a + 3.8} {
		v.still().wheel(s, 1, 0.42, -v.run/0.42)
	}
}

// drawSmoke: puffs left hanging in the air, one every metre or so, as the train runs out from
// under them; they swell, stretch and come apart.
func (v trainView) drawSmoke(st ambientState) {
	const every, long = steamEvery, 46.0
	salt := st.mix(trainSalt + 120)
	last := int(math.Floor(v.run / every))
	for n := int(math.Ceil(long / every)); n >= 0; n-- {
		i := last - n
		age := v.run - float64(float64(i)*every)
		f := age / long
		if f >= 1 {
			continue
		}
		h1, h2 := hash01(i, salt), hash01(i, salt+1)
		s := 0.95 + float64(age*0.97)
		h := 4.75 + float64((1-mbExp(-age/3))*1.5) + float64(age*0.07) + float64((h1-0.5)*2.2*math.Sqrt(math.Min(1, age/9)))
		r := 0.26 + float64((0.45+float64(0.7*h2))*math.Sqrt(math.Min(1, age/7))) + float64(0.016*age)
		r *= 1 + float64(0.6*v.surge*chrBump(-1, 0, 3, 14, age))
		q, z := v.see(railPt{s, -0.03 * age, h})
		ry := r * v.f / z
		v.puff(math.Floor(q.x), math.Floor(q.y), ry*(1.05+float64(0.7*f)), ry, f, i, salt)
	}
}

func (v trainView) puff(cx, cy, rx, ry, f float64, id int, salt uint32) {
	solid := clampF(1.05-float64(f*0.95), 0, 1)
	for y := int(cy - ry); y <= int(cy+ry); y++ {
		for x := int(cx - rx); x <= int(cx+rx); x++ {
			fx, fy := (float64(x)-cx)/rx, (float64(y)-cy)/ry
			d := far(fx, fy)
			if d > 1 || !v.p.shows(x, y) {
				continue
			}
			gx, gy := x-int(cx), y-int(cy)
			body := chrNoise2(float64(float64(gx)*0.22)+float64(float64(id)*7), float64(gy)*0.4, salt+2) - float64(f*0.75) - float64(d*0.35*f)
			if f > 0.12 && body < 0.02 { // it frays from the edges as it ages
				continue
			}
			// Moonlit from the upper left, dark beneath, so each puff keeps its shape.
			lit := clampF(0.52-float64(0.35*fx)-float64(0.7*fy)-float64(0.25*d*d), 0, 1)
			if iceDither(gx+400, gy+400, solid*(0.06+float64(1.05*lit)), trainSalt+121) {
				v.p.set(x, y, inkMid, toneSmoke.at(0.05+float64(0.95*lit*lit*(1-float64(0.5*f)))))
			} else if solid > 0.45 {
				v.p.erase(x, y)
			}
		}
	}
}

// drawWhistle: Enter's jet of white steam off the dome, and sparks from the chimney.
func (v trainView) drawWhistle(st ambientState) {
	if st.event <= 0 {
		return
	}
	e, salt := st.eventClock()/pixelEventTicks, v.burst+400
	blasts := 1 + int(hash01(1, salt)*2.6)
	for i := 0; i < 260; i++ {
		b := (float64(i%blasts) + float64(0.75*hash01(i, salt+2))) * 0.62 / float64(blasts)
		a := (e - b) / 0.3
		if a <= 0 || a >= 1 || hash01(i, salt+5) > 1.1-a {
			continue
		}
		spread := (hash01(i, salt+3) - 0.5) * a
		q := v.at(3.4+float64(a*a*4)+float64(spread*1.4), spread*1.2, 4+float64(math.Sqrt(a)*3*(0.8+float64(0.3*hash01(i, salt+4)))))
		v.p.set(roundInt(q.x), roundInt(q.y), inkNear, toneSmoke.at(1-float64(0.3*a)))
	}
	for i := 0; i < 34; i++ {
		a := (e - float64(0.7*hash01(i, salt+10))) / 0.34
		if a <= 0 || a >= 1 {
			continue
		}
		q := v.at(0.95+float64(a*(4+float64(5*hash01(i, salt+11)))), (hash01(i, salt+14)-0.3)*2*a, 4.6+float64(a*(2+float64(3*hash01(i, salt+12))))-float64(a*a*(2+float64(2*hash01(i, salt+13)))))
		mat := matFire
		if a < 0.4 {
			mat = matGlow
		}
		v.p.set(roundInt(q.x), roundInt(q.y), inkHero, mat)
	}
}

const steamToast = "✦ steam · an old coal engine in the snow · typing drives it faster · Enter: the whistle"
