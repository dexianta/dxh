package pixel

import "math"

// /pixel steam as a mixed scene, in the same night as the train (flat_train.go). The engine is
// round things: a boiler, domes, wheels. Each pixel looks along its ray, meets the first of them,
// and takes one of a few clean steps of colour from the way that spot faces the moon.

var (
	steamIron  = []frgb{hexc(0x12162a), hexc(0x1e2542), hexc(0x2f3a5e), hexc(0x4b5a84), hexc(0x7d90bd), hexc(0xc3d0ef)}
	steamBrass = []frgb{hexc(0x6a4326), hexc(0xb27a35), hexc(0xe6b052), hexc(0xffe6a6)}
	steamWood  = []frgb{hexc(0x2a1626), hexc(0x43202c), hexc(0x642d33), hexc(0x86403a), hexc(0xa9583f), hexc(0xd98a6a)}
	steamRed   = []frgb{hexc(0x5a1f2a), hexc(0xa8362f), hexc(0xdc5a42)}
	steamCoal  = []frgb{hexc(0x1a1722), hexc(0x2f2a36), hexc(0x5a5364)}
	smokeTone  = []frgb{hexc(0x2b2842), hexc(0x474266), hexc(0x6d678f), hexc(0x9d97ba), hexc(0xc9c3dc), hexc(0xebe6f3)}
)

// steamFront is the engine's end, drawn to whole cells like the train's: chimney, headlamp, the
// round smokebox door, the red beam with its two lamps, and the cowcatcher sweeping to a point.
var steamFront = newSprite(
	"..hhmmmmii....................",
	"..hhmmmmii....................",
	"..hhmmmmii....................",

	"...hhmmii.....................",
	"...hhmmii.....................",
	"...hhmmii.....................",

	"...hhmmii..wwww...............",
	"...hhmmii.wwwwww..............",
	"...hhmmii.wwWWww..............",

	"...hhmmii.wwWWww..............",
	"...hhmmii.wwwwww..............",
	"...hhmmii.wwwwww..............",

	"...hhmmihhhhhh................",
	"...hhmhhiiiiiimm..............",
	"...hhhiiiiiiiiiim.............",

	"...hhiiiiiiiiiiiim............",
	"...hiiiimmmmmmiiiim...........",
	"...hiiimmmmmmmmiiim...........",

	"..hiiimmmmmmmmmmiiim..........",
	"..hiihhhhhhhhmmmmiim..........",
	"..hiimmmmmmmmmmmmiim..........",

	"..hiimmmmmmbbmmmmiim..........",
	"..hiimmmmmbbbbmmmiim..........",
	"..hiimmmmmmbbmmmmiim..........",

	"..hiimmmmmmmmmmmmiim..........",
	"..hiihhhhhhhhmmmmiim..........",
	"..hiiimmmmmmmmmmiiim..........",

	"...hwwimmmmmmmmiiim.......ww..",
	"...iwwiimmmmmmiiiii.......ww..",
	"....wwiiiiiiiiiiii........ww..",

	"RRRRRRRRRRRRRRRRRRRRRRRRRRRRRR",
	"rrrrrrrrrrrrrrrrrrrrrrrrrrrrrr",
	"rrrrrrrrrrrrrrrrrrrrrrrrrrrrrr",

	"xDxDxDxDxDxDxDxDxDmDmDmDmDmDmD",
	"xDxDxDxDxDxDxDxDxDmDmDmDmDmDmD",
	"xDxDxDxDxDxDxDxDxDmDmDmDmDmDmD",

	"..xDxDxDxDxDxDxDxDxDxDmDmDmDmD",
	"..xDxDxDxDxDxDxDxDxDxDmDmDmDmD",
	"..xDxDxDxDxDxDxDxDxDxDmDmDmDmD",

	"....xDxDxDxDxDxDxDxDxDxDxDmDmD",
	"....xxxxxxxxxxxxxxxxxxxxxxmmmm",
	"....xxxxxxxxxxxxxxxxxxxxxxmmmm",
)

const steamFrontFoot = 33 // its rows above the beam's lower edge

var steamPaint = map[byte]frgb{
	'h': steamIron[4], 'm': steamIron[3], 'i': steamIron[2], 'D': steamIron[0], 'x': hexc(0xa3b2d8),
	'b': steamBrass[2], 'w': trainGold[5], 'W': hexc(0xffffff), 'R': steamRed[2], 'r': steamRed[1],
}

// steamCorner is where the beam's lower left corner is, in pixels, and how wide the beam is.
func steamCorner(v trainView) (x, y, wide int) {
	a, b := v.at(-.3, 1.35, 1.2), v.at(-.3, -1.35, 1.2)
	return iround(a.x), iround(a.y / iceDotH), iround(b.x - a.x)
}

// steamOnCells is the view moved the least that puts the engine's end on whole cells.
func steamOnCells(v trainView) trainView {
	x, y, _ := steamCorner(v)
	v.cx += float64(iround(float64(x)/fineW)*fineW - x)
	v.cy += float64(iround(float64(y)/fineH)*fineH-y) * iceDotH
	return v
}

// drawSteamFront draws the engine's end. Its lamps stay where they rest while it nods, or each nod
// would spread them over the next row of cells.
func (f *flatArt) drawSteamFront(v, rest trainView) {
	x0, y0, wide := steamCorner(v)
	_, still, _ := steamCorner(rest)
	size := float64(wide) / float64(steamFront.w)
	rows := iround(steamFrontFoot * size)
	for _, lamps := range [2]bool{false, true} {
		foot := y0
		if lamps {
			foot = still
		}
		for j := range iround(float64(steamFront.h) * size) {
			for i := range wide {
				ch := steamFront.at(int((float64(i)+.5)/size), int((float64(j)+.5)/size))
				if c, ok := steamPaint[ch]; ok && lamps == (ch == 'w' || ch == 'W') {
					f.dot(x0+i, foot-rows+j, c)
				}
			}
		}
	}
}

// look is the nearest thing a ray from the camera has met so far.
type look struct {
	ds, dw, dh float64
	far        float64
	c          frgb
}

// meet takes the colour of what stands at distance k along the ray, if it's the nearest there is
// and part says it's there.
func (l *look) meet(k float64, part func(s, w, h float64) (frgb, bool)) {
	if k <= 0 || k >= l.far || math.IsNaN(k) {
		return
	}
	if c, ok := part(trainEye.s+k*l.ds, trainEye.w+k*l.dw, trainEye.h+k*l.dh); ok {
		l.far, l.c = k, c
	}
}

// across is how far along the ray the plane w = at is; along, the plane s = at.
func (l *look) across(at float64) float64 { return (at - trainEye.w) / l.dw }
func (l *look) along(at float64) float64  { return (at - trainEye.s) / l.ds }

// drum is how far off an upright drum of radius r at s is.
func (l *look) drum(s, r float64) float64 {
	es, ew := trainEye.s-s, trainEye.w
	a, b, c := l.ds*l.ds+l.dw*l.dw, es*l.ds+ew*l.dw, es*es+ew*ew-r*r
	return (-b - math.Sqrt(b*b-a*c)) / a
}

// barrel is how far off the boiler is: a drum lying along the line.
func (l *look) barrel() float64 {
	ew, eh := trainEye.w, trainEye.h-steamHub
	a, b, c := l.dw*l.dw+l.dh*l.dh, ew*l.dw+eh*l.dh, ew*ew+eh*eh-steamRound*steamRound
	return (-b - math.Sqrt(b*b-a*c)) / a
}

// engine is what a ray meets of the locomotive above its wheels.
func (l *look) engine(v trainView) {
	pane := func(h, lo, hi float64) frgb {
		if h > (lo+hi)/2 {
			return trainGold[4]
		}
		return trainGold[3]
	}
	// Side by side with the camera's own right: how far round to that side a drum's spot faces.
	round := func(s0, s, w, r float64) float64 { return ((s-s0)*v.sinYaw - w*v.cosYaw) / r }

	l.meet(l.across(1.4), func(s, _, h float64) (frgb, bool) { // the cab's side
		if s < steamCab || s > steamCabEnd || h < 1.2 || h > 3.7 {
			return frgb{}, false
		}
		switch {
		case s > steamCab+.45 && s < steamCabEnd-.45 && h > 2.35 && h < 3.25:
			return pane(h, 2.35, 3.25), true
		case s < steamCab+.14:
			return steamIron[4], true
		case h < 2.05:
			return steamIron[1], true
		}
		return steamIron[2], true
	})
	l.meet(l.along(steamCab), func(_, w, h float64) (frgb, bool) { // its front, and the glass in it
		if math.Abs(w) > 1.4 || h < 1.7 || h > 3.95-.16*w*w {
			return frgb{}, false
		}
		if math.Abs(w) > .9 && math.Abs(w) < 1.28 && h > 2.55 && h < 3.3 {
			return pane(h, 2.55, 3.3), true
		}
		return steamIron[1], true
	})
	l.meet(l.along(steamCab-.3), func(_, w, h float64) (frgb, bool) { // the snow on its roof
		roof := 3.95 - .16*w*w
		return nightSnow[4], math.Abs(w) < 1.6 && h > roof-.06 && h < roof+.24
	})
	l.meet(l.across(1.6), func(s, _, h float64) (frgb, bool) {
		return nightSnow[4], s > steamCab-.3 && s < steamCabEnd+.3 && h > 3.48 && h < 3.78
	})

	l.meet(l.across(.9), func(s, _, h float64) (frgb, bool) { // the frames, dark but by the fire
		if s < .2 || s > steamCabEnd || h < .75 || h > 1.75 {
			return frgb{}, false
		}
		switch d := math.Hypot((s-7.2)/1.5, (h-1.1)/.6); {
		case d < .5:
			return hexc(0xffa552), true
		case d < .85:
			return hexc(0xb8502c), true
		case d < 1.2:
			return hexc(0x552330), true
		}
		return steamIron[0], true
	})

	l.meet(l.barrel(), func(s, w, h float64) (frgb, bool) {
		if s < .2 || s > steamCab {
			return frgb{}, false
		}
		up := math.Atan2(h-steamHub, w) // round the barrel: 0 towards us, a quarter turn up
		tone := 0
		switch {
		case up > 1.22:
			tone = 3
		case up > .84:
			tone = 5
		case up > .56:
			tone = 4
		case up > .14:
			tone = 3
		case up > -.42:
			tone = 2
		case up > -.8:
			tone = 1
		}
		for _, b := range [2]float64{2.35, 4.7} { // brass bands
			if math.Abs(s-b) < .2 {
				return steamBrass[min(max(tone-1, 0), 3)], true
			}
		}
		return steamIron[tone], true
	})
	domed := func(s0, r, foot, top float64, ramp []frgb) {
		l.meet(l.drum(s0, r), func(s, w, h float64) (frgb, bool) {
			x := round(s0, s, w, r)
			if u := (h - (top - r*.75)) / (r * .75); u > 0 { // its rounded head
				if u >= .94 || math.Abs(x) > math.Sqrt(1-u*u) {
					return frgb{}, false
				}
			}
			if h < foot {
				return frgb{}, false
			}
			n := len(ramp)
			switch {
			case x < -.62:
				return ramp[n-2], true
			case x < -.2:
				return ramp[n-1], true
			case x < .4:
				return ramp[n-2], true
			}
			return ramp[n-3], true
		})
	}
	domed(3.4, .42, 3.2, 4.1, steamBrass)
	domed(5.35, .34, 3.2, 3.85, steamIron[:5])
}

// drawEngineBody draws all of the engine that rides on its springs, but for its end.
func (f *flatArt) drawEngineBody(v trainView) {
	x0, x1 := v.at(steamCabEnd+.4, 1.6, 2).x, v.at(.2, -steamRound, steamHub).x
	y0, y1 := v.at(steamCab, 0, 4.5).y/iceDotH, v.at(.2, .9, .7).y/iceDotH
	for Y := int(y0) - 6; Y <= int(y1)+1; Y++ {
		for X := int(x0) - 1; X <= int(x1)+1; X++ {
			ds, dw, dh := v.ray(float64(X)+.5, float64(Y)+.5)
			l := look{ds: ds, dw: dw, dh: dh, far: math.Inf(1)}
			l.engine(v)
			if !math.IsInf(l.far, 1) {
				f.dot(X, Y, l.c)
			}
		}
	}
}

// bar draws a straight bar between two places, thick pixels thick.
func (f *flatArt) bar(a, b dotAt, thick int, c frgb) {
	lineTo(a.x, a.y/iceDotH, b.x, b.y/iceDotH, func(x, y, _ int) {
		for i := range thick {
			f.dot(x, y+i, c)
		}
	})
}

// redWheel stands on the rail at s, w, turned by a: a red rim round the dark, a hub, and spokes
// that show it going round.
func (f *flatArt) redWheel(v trainView, s, w, r, a float64, spokes int) {
	h := trainGround + r
	q := v.at(s, w, h)
	x0, x1 := v.at(s+r, w, h).x, v.at(s-r, w, h).x
	ry := (v.at(s, w, h-r).y - q.y) / iceDotH
	rx, cx, cy := math.Max((x1-x0)/2, 1.5), math.Round((x0+x1)/2), math.Round(q.y/iceDotH)
	for Y := int(cy - ry - 1); Y <= int(cy+ry+1); Y++ {
		for X := int(cx - rx - 1); X <= int(cx+rx+1); X++ {
			dx, dy := float64(X)+.5-cx, float64(Y)+.5-cy
			if far(dx/rx, dy/ry) > 1.03 {
				continue
			}
			c := steamIron[0]
			if far(dx/(rx-1.4), dy/(ry-1.7)) > 1 || math.Abs(dx) < 1 && math.Abs(dy) < 1.6 {
				c = steamRed[1]
				if dy < -.35*ry {
					c = steamRed[2]
				}
			}
			for i := range spokes { // how far off the spoke's line, as seen
				sin, cos := mbSinCos(a + math.Pi*float64(i)/float64(spokes))
				if c == steamIron[0] && math.Abs(dx/rx*sin-dy/ry*cos)*math.Min(rx, ry) < .5 {
					c = steamRed[0]
				}
			}
			f.dot(X, Y, c)
		}
	}
}

// drawRunning draws the wheels and rods, which stay on the rails, and what's in front of them.
func (f *flatArt) drawRunning(v, rest trainView) {
	const back, front, big = 5.35, 3.25, .84
	turn := v.run / big
	f.redWheel(rest, 8.4, 1, .42, turn*2, 1)
	f.redWheel(rest, back, 1, big, turn, 2)
	f.redWheel(rest, front, 1, big, turn, 2)
	f.redWheel(rest, 1.75, 1, .4, turn*2, 1)
	f.redWheel(rest, .55, 1, .4, turn*2, 1)
	sin, cos := mbSinCos(-turn)
	rs, rh := .4*cos, trainGround+big+.4*sin
	rod := hexc(0xc9d5f0)
	f.bar(rest.at(front+rs, 1.12, rh), rest.at(back+rs, 1.12, rh), 1, rod)
	f.bar(rest.at(front+rs, 1.12, rh), v.at(1.9, 1.2, 1.3), 1, rod)
	// The cylinder, and the running board along the boiler.
	a, b := v.at(2.3, 1.25, 1.62), v.at(.9, 1.25, .98)
	for Y := iround(a.y / iceDotH); Y < iround(b.y/iceDotH); Y++ {
		c := steamIron[2]
		if Y < iround(a.y/iceDotH)+2 {
			c = steamIron[3]
		}
		f.run(a.x, b.x, Y, c)
	}
	f.bar(v.at(steamCab, 1.25, 1.66), v.at(.3, 1.25, 1.66), 1, steamIron[3])
}

// drawFlatTender draws the tender and its heap of coal, a little snow on it.
func (f *flatArt) drawFlatTender(v, rest trainView) {
	const s0, s1, w = steamTender, steamTender + 4.9, 1.35
	for _, s := range [3]float64{s0 + 1, s0 + 2.4, s0 + 3.8} {
		f.redWheel(rest, s, 1, .42, v.run/.42, 0)
	}
	for X := iround(v.at(s1, w, 2).x); X < iround(v.at(s0, w, 2).x); X++ {
		ds, dw, _ := v.ray(float64(X)+.5, v.cy/iceDotH)
		s := trainEye.s + (w-trainEye.w)/dw*ds
		row := func(w, h float64) int { return iround(v.at(s, w, h).y / iceDotH) }
		heap := 2.75 + 1.0*chrBump(s0-.3, s0+.6, s1-.9, s1, s) + .3*chrNoise(s*2.6, trainSalt+110)
		top, rim, foot := row(.5, heap), row(w, 2.72), row(w, .95)
		for Y := top; Y < rim; Y++ {
			c := steamCoal[1]
			if Y == top {
				c = steamCoal[2]
			} else if chrNoise2(s*3.4, float64(Y)*.7, trainSalt+111) > .55 {
				c = steamCoal[0]
			}
			f.dot(X, Y, c)
		}
		for Y := rim; Y < foot; Y++ {
			c := steamIron[2]
			if Y == rim {
				c = steamIron[4]
			} else if Y >= row(w, 1.6) {
				c = steamIron[1]
			}
			f.dot(X, Y, haze(c, s))
		}
	}
}

// drawFlatSmoke draws the smoke as banks of cloud: each puff a cauliflower of a few clean tones,
// moonlit from the upper left and violet beneath, which frays and sinks into the night with age.
func (f *flatArt) drawFlatSmoke(v trainView, st ambientState) {
	const long = 46.0
	salt := st.mix(trainSalt + 120)
	last := int(math.Floor(v.run / steamEvery))
	for n := int(math.Ceil(long / steamEvery)); n >= 0; n-- {
		i := last - n
		age := v.run - float64(i)*steamEvery
		old := age / long
		if old >= 1 {
			continue
		}
		h1, h2 := hash01(i, salt), hash01(i, salt+1)
		s := .95 + age*.97
		h := 4.75 + (1-mbExp(-age/3))*1.5 + age*.07 + (h1-.5)*2.2*math.Sqrt(math.Min(1, age/9))
		r := .3 + (.5+.75*h2)*math.Sqrt(math.Min(1, age/7)) + .016*age
		r *= 1 + .6*v.surge*chrBump(-1, 0, 3, 14, age)
		q, z := v.see(railPt{s, -.03 * age, h})
		ry := r * v.f / z / iceDotH
		rx := ry * iceDotH * (1.05 + .7*old)
		cx, cy := math.Floor(q.x)+.5, math.Floor(q.y/iceDotH)+.5
		seed := float64(i%997) * 7.3
		for Y := int(cy - ry*1.2); Y <= int(cy+ry*1.2); Y++ {
			for X := int(cx - rx*1.2); X <= int(cx+rx*1.2); X++ {
				fx, fy := (float64(X)+.5-cx)/rx, (float64(Y)+.5-cy)/ry
				lump := chrNoise2(fx*2.4+seed, fy*2.4+40, salt+2) - .5
				d := far(fx, fy) - .5*lump
				if d > 1-.55*old+.5*old*lump {
					continue
				}
				lit := .56 - .34*fx - .52*fy + .8*lump - .25*d*d - .75*old
				f.dot(X, Y, smokeTone[min(max(int(lit*4.4+.3), 0), 5)])
			}
		}
	}
}

func drawFlatSteam(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	v, dc, ok := f.railNight(mo, an, st, opt, steamOnCells, false)
	if !ok {
		return
	}
	t := trainTime(st)
	for n := 2; n >= 0; n-- {
		q := carriage{s0: steamCars + 15.6*float64(n), long: 15, asleep: [2]int{-1, -1}, paint: steamWood, bright: true}
		for s := .8; s+1.5 < q.long; s += 2.3 {
			q.windows = append(q.windows, [2]float64{s, s + 1.5})
		}
		f.wheels(v, []float64{q.s0 + 2, q.s0 + 3.6, q.s0 + 11.4, q.s0 + 13})
		on := v.jolted(q.s0, q.long, 62+uint32(n)).wholeDrop(v)
		f.drawRoof(on, &q)
		f.drawSide(on, &q)
	}
	f.drawFlatTender(v.jolted(steamTender, 4.9, 65).wholeDrop(v), v)
	engine := v.chuffed().wholeDrop(v)
	f.drawEngineBody(engine)
	f.drawRunning(engine, v)
	f.drawSteamFront(engine, v)
	f.bank(v, .45, 5.5, 60)
	f.drawFlatSmoke(v, st)

	clear(dc.ink)
	v.drawPowder(st, t)
	f.dotsOver(dc, func(c, under frgb) frgb { return under.mix(c, .8*clampF(3*v.surge, 0, 1)) })
	clear(dc.ink)
	engine.drawWhistle(st)
	f.dotsBefore(dc)
	clear(dc.ink)
	v.drawFlakes(st, t, true)
	f.dotsOver(dc, func(c, under frgb) frgb { return under.mix(c, .6) })
}
