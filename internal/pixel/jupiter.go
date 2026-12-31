package pixel

import (
	"math"
	"strconv"
)

// Jupiter's live caption, and its dots version for the web gallery and for terminals without the
// finer blocks. The planet itself is in flat_jupiter.go.

// lastComet is how many ticks ago the last comet was sent.
func (s *jupiterScene) lastComet(st ambientState, tick int) (age float64, ok bool) {
	if len(s.scars) == 0 {
		return 0, false
	}
	return float64(tick) + st.part - float64(s.scars[len(s.scars)-1].tick), true
}

// ioCrossing reports whether Io is in front of the planet with its shadow on the clouds.
func (s *jupiterScene) ioCrossing(st ambientState) bool {
	io := s.moonsAt(st, s.time(st), 9)[0]
	// The shadow falls straight away from the sun: how near that line comes to the middle.
	along := float64(io.x*jupSun[0]) + float64(io.y*jupSun[1]) + float64(io.z*jupSun[2])
	off := float64(io.x*io.x) + float64(io.y*io.y) + float64(io.z*io.z) - float64(along*along)
	return io.z > 0 && math.Hypot(io.x, io.y) < 1 && along > 0 && off < .8
}

func (s *jupiterScene) readout(st ambientState, tick int) string {
	if age, ok := s.lastComet(st, tick); ok {
		switch {
		case age < jupFall:
			return "comet incoming"
		case age < jupFall+20:
			return "impact!"
		}
	}
	if s.ioCrossing(st) {
		return "Io crossing"
	}
	// The hour of its own day, which is 9 h 56 min long.
	turn := jupTurned(s.time(st)) / 360
	day := math.Floor(turn)
	return "day " + strconv.Itoa(1+int(day)) + " · " + strconv.FormatFloat(math.Floor((turn-day)*99.3)/10, 'f', 1, 64) + " h"
}

// jupDots are the clouds from palest to darkest.
var jupDots = [...]pixelMat{matJupiterZoneHi, matJupiterZone, matJupiterZoneWarm, matJupiterBeltLight, matJupiterBelt, matJupiterDarkBelt, matJupiterBarge}

// draw is Jupiter in dots.
func (s *jupiterScene) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawBackdropStars(c, st.mix(1601), .0007)
	p := newPen(c, an)
	top, bot := float64(p.top), float64(p.bot)
	lo, hi := math.Max(0, an.cx-an.r), math.Min(float64(c.w), an.cx+an.r)
	const jupDotMaxR = 34.0 // ~34 cols × 17 rows, matching flat_jupiter's cap below the Topics box
	right := hi - an.cards
	fitBeside := (right - lo - penFade - 8) / 2
	r := math.Min(jupDotMaxR, math.Min(.30*(bot-top), fitBeside))
	cx, cy := math.Min((lo+hi)/2, right-r-6), (top+bot)/2
	if fitBeside < math.Min(jupDotMaxR, .2*(bot-top)) && an.cards > 0 {
		r = math.Min(jupDotMaxR, math.Min(.24*(bot-top), (hi-lo-penFade-8)/2))
		cx, cy = (lo+hi)/2+penFade/4, bot-r-float64(.05*(bot-top))
	}
	if an.behind {
		cx = hi - r - 2
	}
	s.look(math.Round(cx), math.Round(cy), math.Round(math.Max(r, 9)), 1)
	t := s.time(st)
	s.blow(st, t)
	turn, now := jupTurned(t), float64(tick)+st.part
	put := func(x, y int, ink uint8, m pixelMat) {
		if y >= p.top && y < p.bot && x >= int(lo) && x < int(hi) {
			c.use(m)
			c.set(x, y, ink)
		}
	}
	moons := s.moonsAt(st, t, (s.cx-lo-penFade-4)/s.r)
	for i := range moons {
		if moons[i].z < 0 {
			s.moonDots(&moons[i], i, put)
		}
	}
	for i := range s.px {
		q, cl := &s.px[i], &s.cloud[i]
		x, y := int(q.x), int(q.y)
		c.clear(x, y)
		b := float64(math.Pow(smoothstep(-.16, .74, q.l), .9)*(.80+float64(.20*q.nz))) + float64(.22*cl.streak*smoothstep(-.05, .3, q.l))
		m := jupDots[min(int(cl.d*float64(len(jupDots))), len(jupDots)-1)]
		if far := math.Abs(cl.lat); far > 48 {
			m = matJupiterPolar
			if cl.d > .55 {
				m = matJupiterPolarDark
			}
		}
		if cl.spot < 1 {
			m = matJupiterGRS
			if cl.spot > .8 {
				m = matJupiterGRSPale
			}
		}
		for k := range s.scars {
			dark, ring := s.scars[k].bruise(q, turn, now)
			if dark > .6 {
				m, b = matJupiterScarHalo, b*.55
			} else if dark > 0 {
				m = matJupiterBarge
			}
			if ring > .3 {
				m, b = matJupiterZoneHi, b+.3
			}
		}
		for k := range moons {
			if moons[k].shades(q) {
				b = 0
			}
		}
		if b < .42 && m != matJupiterScarHalo {
			m = matJupiterLimb
			if cl.d > .5 {
				m = matJupiterLimbBelt
			}
		}
		// The dark belts are thinner, so the bands show without colour too.
		if b*(1.35-float64(.5*cl.d)) > bayer(x, y)+.04 {
			put(x, y, inkNear, m)
		}
	}
	for i := range moons {
		if moons[i].z >= 0 {
			s.moonDots(&moons[i], i, put)
		}
	}
	for k := range s.scars {
		s.cometDots(&s.scars[k], turn, now, put)
	}
}

func (s *jupiterScene) moonDots(m *jupMoon, i int, put func(x, y int, ink uint8, m pixelMat)) {
	if m.dark {
		return
	}
	mat := [...]pixelMat{matIo, matIcyMoon, matGanymede}[i]
	x, y, r := s.cx+float64(m.x*s.r), s.cy+float64(m.y*s.r), math.Max(m.r*s.r, 1.5)
	for Y := int(y - r - 1); Y <= int(y+r+1); Y++ {
		for X := int(x - r - 1); X <= int(x+r+1); X++ {
			if math.Hypot(float64(X)+.5-x, float64(Y)+.5-y) <= r {
				put(X, Y, inkLight, mat)
			}
		}
	}
}

func (s *jupiterScene) cometDots(sc *jupScar, turn, now float64, put func(x, y int, ink uint8, m pixelMat)) {
	age := now - float64(sc.tick)
	if age < 0 || age > jupFall+9 {
		return
	}
	x, y, nz := s.screen(sc.lat, sc.lon, turn)
	if nz < 0 {
		return
	}
	if age < jupFall {
		k := age / jupFall
		far := (1 - float64(k*k)) * s.r * 1.25
		for i := range 14 {
			d := far + float64(float64(i)*(.8+float64(1.1*k)))
			ink, m := inkMid, matJupiterLimb
			if i < 4 {
				ink, m = inkLight, matJupiterZoneHi
			}
			put(int(x-float64(d*.98)), int(y+float64(d*.5)), ink, m)
		}
		return
	}
	r := 4.8 * math.Sin(math.Pi*math.Pow((age-jupFall)/9, .55))
	for Y := int(y - r - 1); Y <= int(y+r+1); Y++ {
		for X := int(x - r - 1); X <= int(x+r+1); X++ {
			if math.Hypot(float64(X)+.5-x, float64(Y)+.5-y) < r {
				put(X, Y, inkLight, matJupiterPlume)
			}
		}
	}
}
