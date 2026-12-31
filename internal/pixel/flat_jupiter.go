package pixel

import "math"

// /pixel jupiter as a mixed scene: the planet is a lit ball of cloud in 2×3 blocks, alone among
// a few stars in dots.
//
// Its belts and zones lie at their real latitudes, and winds blow opposite ways along their edges
// as they do there: streaks of cloud are drawn out by them, and rows of whirls wind the edges up
// into curls. The Great Red Spot turns in the pale hollow it keeps in the South Equatorial Belt,
// the streams parting round it. Typing turns the planet faster. Enter drops a comet fragment, as
// Shoemaker-Levy 9's fell in 1994: a flash, a ring running out over the clouds, and a dark bruise
// that turns with the planet and fades.
//
// Io, Europa and Ganymede go round it, at their true speeds next to its own turning (Callisto's
// orbit is too wide to fit): they cross in front, their shadows crossing the clouds, and pass
// behind it, or go dark in its shadow.

const (
	jupDay     = 90.0  // seconds to a turn, at rest
	jupOblate  = .935  // it's flattened by its spin
	jupTilt    = -14.0 // degrees its axis leans, on the screen
	jupSpotLat = -22.0
	jupSpotRx  = 13.0 // half the Spot's size, in degrees
	jupSpotRy  = 7.6

	jupFall     = 8.0    // ticks a comet takes to come in
	jupBruise   = 2600.0 // ticks its bruise lasts: about five minutes
	jupMaxScars = 5
	// jupMaxR caps Jupiter's vertical radius in 2×3 fine pixels so its ~35-col × 17-row disk
	// stays slightly smaller than the 46-col Topics box even on ultrawide displays.
	jupMaxR = 26.0
)

// jupSun is where the light comes from: the left, so night falls on the side away from the prose.
var jupSun = [3]float64{-.795, -.204, .571}

// jupBands is how dark the clouds are by latitude, north to south.
var jupBands = [...]struct{ lat, d float64 }{
	{90, .62}, {50, .60}, {44, .42}, {40, .52}, {36, .50}, {34, .22}, {29, .20}, {27.5, .62}, {23.5, .64}, {22, .14},
	{17.5, .10}, {16, .84}, {8, .92}, {6.5, .16}, {2, .06}, {0, .17}, {-2, .05}, {-6.5, .12}, {-8, .86}, {-12, .74}, {-14, .58}, {-16, .72}, {-19.5, .84},
	{-21, .12}, {-27, .08}, {-28.5, .60}, {-33, .56}, {-34.5, .22}, {-39, .24}, {-41, .54}, {-45, .50}, {-50, .60}, {-90, .64},
}

func jupBand(lat float64) float64 {
	for i := 1; i < len(jupBands); i++ {
		if a, b := jupBands[i-1], jupBands[i]; lat >= b.lat {
			return lerpF(b.d, a.d, clampF((lat-b.lat)/(a.lat-b.lat), 0, 1))
		}
	}
	return .6
}

// jupWind is how fast the clouds at a latitude run ahead of the planet's turning, in degrees a
// second: a broad stream along the equator, and jets that alternate towards the poles.
func jupWind(lat float64) float64 {
	eq := math.Exp(-lat * lat / 70)
	return float64(1.5*eq) + float64(.75*math.Sin(lat*2*math.Pi/15.5+.6)*(1-eq)*math.Exp(-lat*lat/2600))
}

// jupEddyRows are the rows of whirls along the edges of the belts.
var jupEddyRows = [...]struct {
	lat, r, turn float64
	n            int
}{
	{46, 7, 2.6, 8}, {35, 5, 2.4, 9}, {25, 4.5, 2.2, 9}, {16.5, 5.6, 3.0, 9}, {6.8, 5.6, -2.8, 10},
	{-7.2, 5.2, 2.6, 10}, {-13.5, 5, -3.0, 9}, {-20, 4.8, 2.4, 8}, {-31, 5.2, -2.6, 9}, {-41, 5.6, 2.6, 9}, {-52, 7, 2.6, 7},
}

var (
	jupZone = []frgb{hexc(0xf3dfbc), hexc(0xe4c79c), hexc(0xd0a676), hexc(0xb58157), hexc(0x975e42), hexc(0x774538)}
	jupPole = []frgb{hexc(0xd6bfa0), hexc(0xc0a68c), hexc(0xa58d7d), hexc(0x8c7772), hexc(0x766468), hexc(0x62545f)}
	jupSpot = []frgb{hexc(0xeab088), hexc(0xd68a5f), hexc(0xc06546), hexc(0xa14a39)}
	// jupLight is the sunlight on them, from dusk to noon: it reddens as it grazes, then goes violet.
	jupLight = [...]frgb{{.15, .11, .22}, {.27, .18, .31}, {.43, .28, .39}, {.61, .44, .48}, {.79, .65, .62}, {.92, .85, .80}, {1, 1, 1}}
	jupNight = hexc(0x0c0a13)
)

// jupPx is one pixel of the disk, and what about it doesn't change.
type jupPx struct {
	x, y         int32
	lat, a       float64 // degrees; a is from the middle of the face we see
	nz, cosl, fp float64 // fp: degrees to a pixel
	l            float64 // how squarely the sun strikes it
	sx, sy       float64 // where it is on the disk: -1..1 from the middle
}

// jupiterScene is the planet's memory: when this showing began, where comets struck, and the
// clouds as last worked out.
type jupiterScene struct {
	on    bool
	t0    float64
	scars []jupScar

	cx, cy, r float64
	wide      float64 // how many pixels across make one down: a cell is twice as tall as it is wide
	x0, y0, w int
	px        []jupPx
	idx       []int32 // which of px is at a place in the window, -1 none
	seed      uint32
	drawnAt   float64
	drawn     bool
	cloud     []jupCloud
}

// jupCloud is what the clouds look like at a pixel.
type jupCloud struct {
	d, lat, streak float64
	spot, th       float64 // where in the Red Spot it is: 1 at its edge, and which way from its middle
}

type jupScar struct {
	lat, lon float64
	tick     int
	salt     uint32
}

// jupTime is the planet's clock, in seconds: real ones at rest, faster when you type.
func jupTime(st ambientState) float64 { return st.drift*3 + float64(st.typedPos*.14) }

// jupTurned is how far the planet has turned, in degrees, t seconds into the showing.
func jupTurned(t float64) float64 { return t * (360 / jupDay) }

func (s *jupiterScene) advance(st ambientState) {
	if !s.on {
		s.on, s.t0 = true, jupTime(st)
	}
}

func (s *jupiterScene) since(st ambientState) float64 {
	if !s.on {
		return 0
	}
	return jupTime(st) - s.t0
}

// send drops a comet fragment on the sunlit south, where all of Shoemaker-Levy 9's struck.
func (s *jupiterScene) send(st ambientState, tick int) {
	h := func(k uint32) float64 { return hash01(tick, st.mix(9310)+k) }
	sc := jupScar{lat: -44 + float64(7*h(0)), lon: -52 + float64(24*h(1)) - jupTurned(s.since(st)), tick: tick, salt: uint32(1 << 20 * h(2))}
	s.scars = append(s.scars, sc)
	if len(s.scars) > jupMaxScars {
		s.scars = append(s.scars[:0], s.scars[1:]...)
	}
}

func deg180(d float64) float64 { return d - 360*math.Floor(d/360+.5) }

// look works out the disk's pixels, kept while its place stays the same.
func (s *jupiterScene) look(cx, cy, r, wide float64) {
	if s.px != nil && s.cx == cx && s.cy == cy && s.r == r && s.wide == wide {
		return
	}
	s.cx, s.cy, s.r, s.wide, s.drawn = cx, cy, r, wide, false
	rx := r * wide
	s.x0, s.y0 = int(math.Floor(cx-rx)), int(math.Floor(cy-r))
	s.w = int(math.Ceil(cx+rx)) - s.x0 + 1
	h := int(math.Ceil(cy+r)) - s.y0 + 1
	s.px, s.idx = s.px[:0], make([]int32, s.w*h)
	sn, cs := math.Sincos(jupTilt * math.Pi / 180)
	for i := range s.idx {
		s.idx[i] = -1
		x, y := s.x0+i%s.w, s.y0+i/s.w
		sx, sy := (float64(x)+.5-cx)/rx, (float64(y)+.5-cy)/r
		nx, ny := float64(sx*cs)+float64(sy*sn), (float64(sy*cs)-float64(sx*sn))/jupOblate
		q := float64(nx*nx) + float64(ny*ny)
		if q >= .996 {
			continue
		}
		nz := math.Sqrt(1 - q)
		s.idx[i] = int32(len(s.px))
		s.px = append(s.px, jupPx{x: int32(x), y: int32(y), lat: -math.Asin(ny) * 180 / math.Pi, a: math.Atan2(nx, nz) * 180 / math.Pi,
			nz: nz, cosl: math.Max(math.Sqrt(1-float64(ny*ny)), .2), fp: 57.3 / r / math.Max(nz, .12),
			sx: sx, sy: sy,
			l: float64(sx*jupSun[0]) + float64(sy*jupSun[1]) + float64(nz*jupSun[2])})
	}
	s.cloud = make([]jupCloud, len(s.px))
}

type jupEddy struct{ lon, lat, r, turn float64 }

// blow works out the clouds at time t.
func (s *jupiterScene) blow(st ambientState, t float64) {
	if s.drawn && s.drawnAt == t && s.seed == st.seed {
		return
	}
	s.drawn, s.drawnAt, s.seed = true, t, st.seed
	turn := jupTurned(t)
	spot := jupSpotLon(st)
	small := clampF(s.r/55, .55, 1)
	var rows [len(jupEddyRows) + 1][]jupEddy
	for row, e := range jupEddyRows {
		for i := range e.n {
			if s.r < 42 && (i%2 == 1 || math.Abs(e.lat) > 30) { // (small, it keeps only the big ones)
				continue
			}
			h := func(k uint32) float64 { return hash01(row*64+i, st.mix(9100)+k) }
			lon := (float64(i)+float64(.7*(h(0)-.5)))*360/float64(e.n) + float64(jupWind(e.lat)*t*.5)
			ed := jupEddy{lon: lon, lat: e.lat + float64(2.4*(h(1)-.5)), r: e.r * (.7 + float64(.6*h(2))), turn: e.turn * (.6 + float64(.6*h(3))) * small}
			if e.lat < -10 && e.lat > -34 { // none on the Spot itself
				ed.turn *= smoothstep(16, 26, math.Abs(deg180(ed.lon-spot)))
			}
			rows[row] = append(rows[row], ed)
		}
	}
	for i, at := range [...][2]float64{{-21, -14}, {-31, -12.5}, {-42, -15}} { // the Spot's wake
		wake := &rows[len(rows)-1]
		*wake = append(*wake, jupEddy{lon: spot + at[0], lat: at[1], r: 5.4 - float64(i)*.4, turn: 2.6})
	}
	const life = 26.0 // seconds a streak lasts
	type gen struct {
		age, w float64
		salt   uint32
	}
	var gens [3]gen
	w2 := 0.0
	for i := range gens {
		x := t/life + float64(i)/3
		n := math.Floor(x)
		sn := math.Sin(math.Pi * (x - n))
		gens[i] = gen{age: x - n, w: float64(sn * sn), salt: st.mix(9200) + uint32(int64(wrapModF(n, 1<<20)))*7 + uint32(i)*101}
		w2 += float64(gens[i].w * gens[i].w)
	}
	for i := range s.px {
		p, c := &s.px[i], &s.cloud[i]
		*c = jupCloud{spot: 9}
		u, v := p.a-turn, p.lat
		// Streams part round the Spot.
		dl, dp := deg180(u-spot)*p.cosl, v-jupSpotLat
		if e := math.Hypot(dl/jupSpotRx, dp/jupSpotRy); e < 1 {
			c.spot, c.th = e, math.Atan2(dp/jupSpotRy, dl/jupSpotRx)
		} else if e < 3.4 {
			v = jupSpotLat + float64(dp*(1-1/float64(e*e)))
		}
		// The whirls wind the belts' edges up (but not where they'd be seen edge-on).
		if calm := smoothstep(.22, .66, p.nz); calm > 0 {
			for row := range rows {
				if row < len(jupEddyRows) && math.Abs(v-jupEddyRows[row].lat) > 1.2+jupEddyRows[row].r*2.8 {
					continue
				}
				for k := range rows[row] {
					ed := &rows[row][k]
					dv := v - ed.lat
					if math.Abs(dv) > ed.r*2.1 {
						continue
					}
					du := deg180(u-ed.lon) * p.cosl
					q := (float64(du*du*.62) + float64(dv*dv)) / (ed.r * ed.r)
					if q > 4.4 {
						continue
					}
					sn, cs := math.Sincos(calm * ed.turn * math.Exp(-1.5*q) * (1 - smoothstep(3, 4.4, q)))
					u += (float64(du*cs) - float64(dv*sn) - du) / p.cosl
					v += float64(du*sn) + float64(dv*cs) - dv
				}
			}
		}
		// Streaks of cloud, drawn out by the winds. Three generations overlap, so they never wind
		// up tight and never visibly start again.
		wind, sum := jupWind(v), 0.0
		for _, g := range gens {
			if g.w < .004 {
				continue
			}
			th := (u - float64(wind*(g.age-.5)*life)) / 360
			th -= math.Floor(th)
			c1 := bhNoiseP(float64(v*.16)+g.age, th*20, 20, g.salt+1) - .5
			n := 0.0
			for o, oc := range [...]struct{ la, lo, w float64 }{{.30, 22, .5}, {.62, 44, .34}, {1.1, 90, .22}} {
				see := 1 - smoothstep(.3, .75, p.fp*math.Max(oc.la, oc.lo/360)) // (finer than the pixels, it would twinkle)
				if see <= 0 {
					continue
				}
				n += float64(see * oc.w * (bhNoiseP(float64(v*oc.la)+float64(1.4*c1), float64(th*oc.lo)+c1, int(oc.lo), g.salt+3+uint32(o)) - .5))
			}
			sum += float64(g.w * n)
		}
		c.streak = sum / math.Sqrt(w2)
		c.lat = v
		d := jupBand(v + float64(5*c.streak))
		c.d = clampF(d+float64(c.streak*(.35+float64(.5*d))), 0, 1)
	}
}

// time is the planet's clock as drawn: the clouds move on when there's something to see.
func (s *jupiterScene) time(st ambientState) float64 {
	const beat = .1
	return math.Floor(s.since(st)/beat) * beat
}

// jupSpotLon is the Red Spot's longitude: every showing opens with it on the face we see.
func jupSpotLon(st ambientState) float64 { return -30 + st.vary(9300, 0)*10 }

// at is how dark the cloud at (x, y) is, def off the disk.
func (s *jupiterScene) at(x, y int, def float64) float64 {
	x, y = x-s.x0, y-s.y0
	if i := y*s.w + x; x >= 0 && y >= 0 && x < s.w && i < len(s.idx) && s.idx[i] >= 0 {
		return s.cloud[s.idx[i]].d
	}
	return def
}

// screen is where the cloud at (lat, lon) is, in pixels, and how much it faces us.
func (s *jupiterScene) screen(lat, lon, turn float64) (x, y, nz float64) {
	sl, cl := math.Sincos(lat * math.Pi / 180)
	sa, ca := math.Sincos((lon + turn) * math.Pi / 180)
	sn, cs := math.Sincos(jupTilt * math.Pi / 180)
	nx, ny := cl*sa, -sl*jupOblate
	return s.cx + float64((float64(nx*cs)-float64(ny*sn))*s.r*s.wide), s.cy + float64((float64(nx*sn)+float64(ny*cs))*s.r), cl * ca
}

func jupPick(p []frgb, t float64) frgb {
	return p[min(int(clampF(t, 0, 1)*float64(len(p))), len(p)-1)]
}

// bruise is what a comet left at a pixel: how dark, 0..1, and the light of the ring running out
// from where it fell.
func (sc *jupScar) bruise(p *jupPx, turn, now float64) (dark, ring float64) {
	age := now - float64(sc.tick) - jupFall
	dy := p.lat - sc.lat
	if age < 0 || age > jupBruise || math.Abs(dy) > 34 {
		return 0, 0
	}
	dx := deg180(p.a-turn-sc.lon) * p.cosl
	if age < 18 {
		k := age / 18
		if off := math.Abs(math.Hypot(dx, dy) - 30*math.Sqrt(k)); off < 2.2 {
			ring = (1 - k) * (1 - off/2.2)
		}
	}
	// The winds draw it out as it fades, from its edges in.
	f := age / jupBruise
	dx = (dx - float64(1.4*f*dy)) / (1 + float64(1.5*f))
	n := bhNoiseP(dx*.22+40, dy*.3+40, 1<<16, sc.salt) - .5
	core := math.Hypot(dx, dy)/3.4 + n*.4
	// What was thrown up fell back on the side it came in from, as a crescent.
	back := math.Hypot(dx+2.2, dy+2)/7.8 + n*.5
	grow := smoothstep(0, 9, age)
	if core < grow*(1-.75*f) {
		dark = 1
	} else if back < grow*(1-f) && math.Hypot(dx-1.4, dy-1.2)/5.4 > .84 {
		dark = .45
	}
	return dark, ring
}

func drawFlatJupiter(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	w, rows := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, w*rows), reuseMats(mo.hdBuf.dotMat, w*rows)
	dc := &dotCanvas{w: w, h: rows, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
	drawBackdropStars(dc, st.mix(1601), .0007)

	// The whole planet shows, in the open sky between the prose and the cards that float at the
	// right, capped so it stays a bit smaller than the Topics box even on huge screens.
	right := f.hi - an.cards*.5
	fitBeside := (right - f.lo - flatFade - 8) / 2 * 3 / 4
	r := math.Min(jupMaxR, math.Min(.26*f.h(), fitBeside))
	cx, cy := math.Min(f.cx(), right-r*4/3-6), (f.top+f.bot)/2
	if fitBeside < math.Min(jupMaxR, .2*f.h()) && an.cards > 0 { // no room for it there: it goes below them
		r = math.Min(jupMaxR, math.Min(.22*f.h(), (f.w()-flatFade-8)/2*3/4))
		cx, cy = f.cx()+flatFade/4, f.bot-r-.05*f.h()
	}
	if an.behind { // the text is over the middle: it looks out from the right of it
		cx = f.hi - r*4/3 - 2
	}
	r = math.Max(r, 9)
	s := &mo.jupiter
	s.look(math.Round(cx), math.Round(cy), math.Round(r), 4.0/3)
	t := s.time(st)
	s.blow(st, t)
	turn := jupTurned(t)
	now := float64(mo.Tick) + st.part
	moons := s.moonsAt(st, t, (s.cx-f.lo-flatFade-4)/(s.r*4/3))
	for i := range moons {
		if moons[i].z < 0 {
			f.jupMoon(s, &moons[i])
		}
	}

	for i := range s.px {
		p, c := &s.px[i], &s.cloud[i]
		x, y := int(p.x), int(p.y)
		for j := int(float64(y) * iceDotH); j <= int((float64(y)+.99)*iceDotH); j++ { // the sky behind it
			if k := j*dc.w + x; x >= 0 && x < dc.w && j >= 0 && j < dc.h {
				dc.ink[k], dc.mat[k] = inkNone, matNone
			}
		}
		// Towards the poles the colour drains away, a step at a time.
		col := jupPick(jupZone, c.d*.98).mix(jupPick(jupPole, c.d*.98), math.Floor(4*smoothstep(33, 58, math.Abs(c.lat)))/4)
		// Cloud tops stand a little: the side towards the sun is brighter.
		relief := clampF((s.at(x+1, y+1, c.d)-s.at(x-1, y-1, c.d))*.55, -.22, .22)
		if c.spot < 1 {
			swirl := math.Sin(2*c.th + c.spot*7.5 + t*.55)
			col = jupPick(jupSpot, .74-float64(.62*c.spot*c.spot)+float64(.17*swirl*smoothstep(.12, .4, c.spot)))
			relief = 0
			if c.spot > .86 {
				col = jupSpot[0]
			}
		}
		b := float64(math.Pow(smoothstep(-.16, .74, p.l), .9)*(.80+float64(.20*p.nz))) +
			float64((float64(relief*.55)+float64(.22*c.streak))*smoothstep(-.05, .3, p.l))
		for k := range s.scars {
			dark, ring := s.scars[k].bruise(p, turn, now)
			if dark > 0 {
				col = col.mix(hexc(0x38222a), .86*dark)
			}
			b += float64(.34 * ring * smoothstep(0, .3, p.l))
		}
		for k := range moons {
			if moons[k].shades(p) {
				b = math.Min(b, .13)
			}
		}
		if b < .045 {
			f.dot(x, y, jupNight)
			continue
		}
		li := jupLight[min(int(b*float64(len(jupLight))), len(jupLight)-1)]
		f.dot(x, y, frgb{col[0] * li[0], col[1] * li[1], col[2] * li[2]})
	}
	f.dots(dc)
	for i := range moons {
		if moons[i].z >= 0 {
			f.jupMoon(s, &moons[i])
		}
	}
	for k := range s.scars {
		f.jupComet(s, &s.scars[k], turn, now)
	}
}

// jupComet is the fragment coming in from the south, and its flash.
func (f *flatArt) jupComet(s *jupiterScene, sc *jupScar, turn, now float64) {
	age := now - float64(sc.tick)
	if age < 0 || age > jupFall+9 {
		return
	}
	x, y, nz := s.screen(sc.lat, sc.lon, turn)
	if nz < 0 {
		return
	}
	put := func(px, py float64, c frgb) {
		ix, iy := int(math.Floor(px)), int(math.Floor(py))
		if f.c.solidCell(ix/fineW, iy/fineH) {
			f.dot(ix, iy, c)
		} else {
			f.mote(px, py, c)
		}
	}
	if age < jupFall {
		// It falls ever faster, a short tail behind it.
		k := age / jupFall
		far := (1 - float64(k*k)) * s.r * 1.25
		for i := 13; i >= 0; i-- {
			d := far + float64(i)*(.8+float64(1.1*k))
			c := hexc(0x5a5f78)
			switch {
			case i < 3:
				c = hexc(0xfff6e0)
			case i < 7:
				c = hexc(0xc9b7a0)
			}
			put(x-float64(d*.98), y+float64(d*.5), c)
		}
		return
	}
	k := (age - jupFall) / 9
	big := 4.8 * math.Sin(math.Pi*math.Pow(k, .55))
	if big < 1 {
		return
	}
	cols := [...]frgb{hexc(0xfffaf0), hexc(0xffdf9e), hexc(0xf29a52)}
	for Y := int(y - big - 1); Y <= int(y+big+1); Y++ {
		for X := int(x - big*4/3 - 1); X <= int(x+big*4/3+1); X++ {
			q := math.Hypot((float64(X)+.5-x)*3/4, float64(Y)+.5-y) / big
			if q < 1 {
				f.dot(X, Y, cols[min(int(q*1.6+k*1.6), 2)])
			}
		}
	}
}

// jupMoons are the moons we show: how long a turn round Jupiter takes in Jupiter's own days, how
// far out it is (drawn in closer than it is, but in the right order), its size (drawn half as big
// again), and its colours in the light and at its edge.
var jupMoons = [...]struct {
	days, far, size float64
	lit, dim        frgb
}{
	{4.277, 1.55, .037, hexc(0xf6cf6a), hexc(0xa8763a)},  // Io, yellow with sulphur
	{8.585, 2.0, .032, hexc(0xefe8da), hexc(0x9a8f8a)},   // Europa, of ice
	{17.297, 2.55, .053, hexc(0xcbbba4), hexc(0x7d6d66)}, // Ganymede, the biggest moon there is
}

// jupMoon is a moon's place, in the planet's radii: x right, y down, z towards us.
type jupMoon struct {
	x, y, z, r float64
	lit, dim   frgb
	dark       bool // in the planet's shadow
}

// moonsAt is where the moons are, none drawn further out than fit. Every showing opens with Io
// about to cross in front. Of the other two, one place follows from the rest: the three keep the
// step Laplace found, so they never line up on one side.
func (s *jupiterScene) moonsAt(st ambientState, t, fit float64) (out [len(jupMoons)]jupMoon) {
	io := -64 + float64(st.vary(9320, 0)*10)
	europa := 74 + float64(st.vary(9320, 1)*12)
	open := [...]float64{io, europa, (180 - io + float64(3*europa)) / 2}
	sn, cs := math.Sincos(jupTilt * math.Pi / 180)
	near := clampF(fit/jupMoons[len(jupMoons)-1].far, .55, 1)
	for i, m := range jupMoons {
		a, c := math.Sincos((open[i] + float64(jupTurned(t)/m.days)) * math.Pi / 180)
		far := math.Max(m.far*near, 1.2+float64(.12*float64(i)))
		x, z := far*a, far*c
		y := z * .07 // (we look from a little north of their orbits)
		q := jupMoon{x: float64(x*cs) - float64(y*sn), y: float64(x*sn) + float64(y*cs), z: z, r: (math.Max(1, math.Round(m.size*s.r-.5)) + .5) / s.r, lit: m.lit, dim: m.dim}
		along := float64(q.x*jupSun[0]) + float64(q.y*jupSun[1]) + float64(q.z*jupSun[2])
		q.dark = along < 0 && float64(q.x*q.x)+float64(q.y*q.y)+float64(q.z*q.z)-float64(along*along) < 1
		out[i] = q
	}
	return out
}

// shades reports whether the moon stands between the sun and the cloud at p.
func (m *jupMoon) shades(p *jupPx) bool {
	if p.nz < .3 { // (seen edge-on it's a stray dot or two)
		return false
	}
	dx, dy, dz := m.x-p.sx, m.y-p.sy, m.z-p.nz
	along := float64(dx*jupSun[0]) + float64(dy*jupSun[1]) + float64(dz*jupSun[2])
	return along > 0 && float64(dx*dx)+float64(dy*dy)+float64(dz*dz)-float64(along*along) < m.r*m.r
}

func (f *flatArt) jupMoon(s *jupiterScene, m *jupMoon) {
	if m.dark {
		return
	}
	r := m.r * s.r
	rx := r * 4 / 3
	// An odd number of rows and an even one of columns, whichever moon it is: that's a round one.
	x, y := math.Round(s.cx+float64(m.x*s.r*4/3)), math.Floor(s.cy+float64(m.y*s.r))+.5
	for Y := int(y - r - 2); Y <= int(y+r+2); Y++ {
		for X := int(x - rx - 2); X <= int(x+rx+2); X++ {
			nx, ny := (float64(X)+.5-x)/rx, (float64(Y)+.5-y)/r
			q := float64(nx*nx) + float64(ny*ny)
			if q > 1 {
				// In front of the clouds it stands out by a dark edge on its shaded side.
				if qx, qy := nx*rx/(rx+1), ny*r/(r+1); m.z > 0 && float64(qx*qx)+float64(qy*qy) <= 1 && float64(nx*jupSun[0])+float64(ny*jupSun[1]) < 0 {
					if under, ok := f.c.pixel(X, Y); ok {
						f.dot(X, Y, under.mul(.7).mix(hexc(0x4a2622), .75))
					}
				}
				continue
			}
			c := m.lit
			if float64(nx*jupSun[0])+float64(ny*jupSun[1])+float64(math.Sqrt(1-q)*jupSun[2]) < .28 {
				c = m.dim
			}
			f.dot(X, Y, c)
		}
	}
}
