package pixel

import "math"

// /pixel rain as a mixed scene, in the same night as the train (flat_train.go). The rain, the
// puddles along the bottom and Enter's bolt are the braille scene's own; in them stands one lit
// thing: a street lamp, and by it a cat keeping dry under an umbrella somebody left. Beside the
// prose the drops land all over the wet street, and Enter lights the edges of things that face the
// bolt, not the whole sky: that many dots behind the prose are noise.

var (
	rainIron = newPal("", 'k', 0x232b49, 'i', 0x3f4c76, 'h', 0x6d7eac,
		'o', 0xf0a24a, 'y', 0xffc569, 'Y', 0xffe09a, 'W', 0xfff4cf)
	rainCat = newPal("", 'd', 0x5c3030, 'o', 0xa85f3a, 'O', 0xe89a55, 'w', 0xf3dfc0, 'e', 0xe6f2a2, 'n', 0x8a4a48)
	// the umbrella's red, from its shade to its light
	rainRed = []frgb{hexc(0x4a1a34), hexc(0x7c2740), hexc(0xb23a46), hexc(0xdc5650), hexc(0xf78f74)}
	// lamplight on the post, from the lantern down: its lit side and its other one
	rainPost = [3][2]frgb{{hexc(0xd9a063), hexc(0x7a5450)}, {hexc(0x8d7a78), hexc(0x463e58)}, {hexc(0x5b6a94), hexc(0x2b3454)}}
	rainCold = hexc(0xdfe6ff) // the lightning's
)

// The sprites are drawn to whole cells of the terminal, two pixels by three, at most two colours in
// each, or one where the night shows through.
var (
	rainLantern = newSprite(
		"......hh......",
		"......ii......",
		".....iiii.....",

		"....hiiiik....",
		"..hhiiiiiikk..",
		"hhhhiiiiiikkkk",

		".iooyyYYyyooi.",
		".iooyYWWYyooi.",
		".ioyYYWWYYyoi.",

		"..oyYYWWYYyo..",
		"..oyYYWWYYyo..",
		"..ooyyYYyyoo..",

		"...iiiiiiii...",
		"....iiiiii....",
		".....iiii.....",
	)
	rainFoot = newSprite(
		"...hhkk...",
		"...hhkk...",
		"...hhkk...",

		"..hhiikk..",
		"..hhiikk..",
		"..hhiikk..",

		"..hhiikk..",
		"..hhiikk..",
		".hhhiikkk.",

		"hhhhiikkkk",
		"hhhhiikkkk",
		"hhhhiikkkk",
	)
	rainCatSits = newSprite(
		"...d........O.....",
		"..ddd......OOO....",
		"..ddddooooOOOO....",

		"..ddooooooooOO....",
		"..ddeeooooeeOO....",
		"..ddeeooooeeOO....",

		"..ddoownnwooOO....",
		"...doowwwwooO.....",
		"....oowwwwoo......",

		"...doowwwwooO.....",
		"..ddoowwwwooOO....",
		"..ddooowwoooOO....",

		"..ddooooooooOO....",
		".dddooooooooOOO...",
		".dddooooooooOOO...",

		"ddddooooooooOOOOOO",
		"ddddwwoddowwOOOOOO",
		"ddddwwoddowwOOOOO.",
	)
)

// place draws s as it is, its upper left corner at (x, y).
func (f *flatArt) place(s *flatSprite, p *flatPal, x, y int) {
	for j := range s.h {
		for i := range s.w {
			if ch := s.at(i, j); ch != '.' {
				f.dot(x+i, y+j, p.c[ch])
			}
		}
	}
}

// brolly is an open umbrella: the middle of its rim, how far the rim reaches and how high the top is
// over it, in pixels as wide as they are high.
type brolly struct{ x, y, r, high float64 }

// part says which of the umbrella's panels the pixel (X, Y) is on, counted from the left, and how
// high up it; ok is false beside it.
func (b brolly) part(X, Y int) (panel int, up float64, ok bool) {
	u, v := (float64(X)+.5-b.x)/b.r, (b.y-(float64(Y)+.5)*iceDotH)/b.high
	if v >= 1 || v < -.5 {
		return 0, 0, false
	}
	across := math.Sqrt(math.Max(0, 1-v*math.Max(v, 0)))
	if math.Abs(u) >= across {
		return 0, 0, false
	}
	// Three panels face us and one turns away at each end; between two ribs the rim curves up.
	a := math.Asin(u/across)/math.Pi*4 + 2.5
	panel = int(clampF(a, 0, 4))
	in := 2*(a-float64(panel)) - 1
	if v < -.1*math.Sqrt(1-u*u)+.2*(1-in*in) {
		return 0, 0, false
	}
	return panel, v, true
}

// drawBrolly draws it, lit from up on its right. It returns the row of its top at each column from x0.
func (f *flatArt) drawBrolly(b brolly) (x0 int, tops []int) {
	x0 = int(b.x-b.r) - 3
	tops = make([]int, int(2*b.r)+7)
	for i := range tops {
		tops[i] = math.MaxInt
		for Y := int((b.y-b.high)/iceDotH) - 5; Y < int(b.y/iceDotH)+8; Y++ {
			panel, up, ok := b.part(x0+i, Y)
			if !ok {
				continue
			}
			tops[i] = min(tops[i], Y)
			step := [5]int{0, 1, 2, 3, 3}[panel]
			if up > .55 && panel == 3 || up > .72 && panel == 2 {
				step++
			}
			f.dot(x0+i, Y, rainRed[step])
		}
	}
	tip := iround((b.y - b.high) / iceDotH)
	f.dot(int(b.x), tip-1, rainIron.c['h'])
	f.dot(int(b.x), tip-2, rainIron.c['h'])
	return x0, tops
}

func drawFlatRain(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	dc, an := mo.dotLayer(f, an)
	drawRainPuddles(dc, an, st)
	f.dots(dc)

	s := clampF(math.Min(f.h()/168, f.w()/150), .5, 1)
	lit := f.h() > 72 && f.w() > 90 // room for the lamp and the cat
	x := f.lo + f.w()*(.6+.07*st.vary(flatWeatherSalt+1, 0))
	lx := 2 * iround(math.Max(x, f.lo+flatFade+60)/2) // (the cat keeps clear of the prose)
	foot := 3 * iround((f.bot-21*s)/3)
	head := foot - 3*iround(100*s/3)
	mid := float64(lx + 1)
	flash := 0.0
	if age := st.eventAge(); st.event > 0 && age < 7 {
		flash = [7]float64{1, 1, .25, .8, .8, 0, 0}[age]
	}
	var brollyX int
	var tops []int
	if lit {
		f.place(&rainLantern, rainIron, lx-6, head)
		for Y := head + rainLantern.h; Y < foot-rainFoot.h; Y++ {
			c := rainPost[2]
			if d := Y - head - rainLantern.h; d < 9 {
				c = rainPost[0]
			} else if d < 27 {
				c = rainPost[1]
			}
			f.dot(lx, Y, c[0])
			f.dot(lx+1, Y, c[1])
			if Y == head+rainLantern.h+4 {
				f.run(float64(lx-4), float64(lx), Y, c[0])
				f.run(float64(lx+2), float64(lx+6), Y, c[1])
			}
		}
		f.place(&rainFoot, rainIron, lx-4, foot-rainFoot.h)

		// The umbrella stands on its handle, and the cat sits by that.
		ux, floor := lx-40, foot+3
		for Y := floor - 24; Y < floor; Y++ {
			c := rainIron.c['h']
			if Y >= floor-7 {
				c = rainCat.c['o']
			}
			f.dot(ux, Y, c)
		}
		f.run(float64(ux), float64(ux+4), floor-1, rainCat.c['o'])
		f.dot(ux+3, floor-2, rainCat.c['o'])
		f.place(&rainCatSits, rainCat, ux-18, floor-rainCatSits.h)
		brollyX, tops = f.drawBrolly(brolly{x: float64(ux) + .5, y: float64(floor-22) * iceDotH, r: 19, high: 16})
		if flash > 0 {
			f.flashOn(ux-20, head, lx+8, foot+3, an.cx+(hash01(int(st.eventPos), st.mix(931))-.5)*an.r*1.4 > mid, flash)
		}
	}

	// The rain lands on the street, on the umbrella and on the lantern.
	clear(dc.ink)
	drawRaindrops(dc, an, st, func(i int, x float64) float64 {
		if f.side && x < f.lo || !lit {
			return math.Inf(1)
		}
		X := int(x)
		if d := X - brollyX; d >= 0 && d < len(tops) && tops[d] != math.MaxInt {
			return float64(tops[d]) * iceDotH
		}
		if d := math.Abs(x - mid); d < 7 {
			return (float64(head) + 1 + d*.6) * iceDotH
		}
		return (float64(foot) - 3 + (f.bot-float64(foot))*hash01(i, st.mix(flatWeatherSalt+9))) * iceDotH
	})
	f.dots(dc)
	if lit {
		f.lampOn(mid, float64(head)+8, float64(foot), 56*s)
		f.wetStreet(st, mid, float64(foot), s, func(x, y float64) float64 {
			u, v := (x-mid+50)/20, (y-float64(foot)-3)/5
			return clampF(u*u+v*v-.6, .15, 1) // the umbrella's shadow
		})
	}
	clear(dc.ink)
	drawRainBolt(dc, an, st)
	f.dots(dc)
}

// flashOn lights the edges of what's drawn in x0..x1, y0..y1 that face the lightning.
func (f *flatArt) flashOn(x0, y0, x1, y1 int, right bool, power float64) {
	side := -1
	if right {
		side = 1
	}
	for Y := y1 - 1; Y >= y0; Y-- { // (from below and from far, so no edge is lit by another's light)
		for i := range x1 - x0 {
			X := x0 + i
			if right {
				X = x1 - 1 - i
			}
			c, on := f.c.pixel(X, Y)
			if !on {
				continue
			}
			_, beside := f.c.pixel(X+side, Y)
			_, above := f.c.pixel(X, Y-1)
			if !beside || !above {
				f.dot(X, Y, c.mix(rainCold, .75*power))
			}
		}
	}
}

// lampOn warms the drops the lantern at (x, y) shines on, down to the ground it lights, r each side.
func (f *flatArt) lampOn(x, y, ground, r float64) {
	c := f.c
	for i := range c.dots {
		d := &c.dots[i]
		if d.Bits == 0 {
			continue
		}
		dx, dy := float64(i%c.dotCols)*fineW+1-x, float64(i/c.dotCols)*fineH+1.5-y
		if dy > ground-y-3 {
			continue
		}
		in := math.Hypot(dx, dy*iceDotH) < 22 || dy > 0 && math.Abs(dx) < 8+(r-8)*dy/(ground-y)
		if !in {
			continue
		}
		warm := hexc(0xa8804e)
		if int(d.R)+int(d.G)+int(d.B) > 400 {
			warm = hexc(0xffdf9c)
		}
		q := warm.rgb()
		d.R, d.G, d.B = q.r, q.g, q.b
	}
}

// wetStreet is the lamplight on the street round (x, y): its pool in dots, and the lamp's
// reflection, broken into strips that tremble as the rain falls.
func (f *flatArt) wetStreet(st ambientState, x, y, s float64, shade func(x, y float64) float64) {
	f.spill(x-64*s, y-12*s, x+64*s, f.bot, func(px, py float64) float64 {
		u, v := (px-x)/(58*s), (py-y-1)/(17*s)
		if v < 0 {
			v *= 1.7 // the far side is shorter
		}
		return .58 * (1 - math.Sqrt(u*u+v*v)) * shade(px, py)
	})
	salt := st.mix(flatWeatherSalt + 3)
	for row := 0; ; row++ {
		Y := int(y) + 4 + 3*row
		if float64(Y) >= f.bot {
			break
		}
		// Uneven strips, thinner towards us; now and then one stirs by a pixel.
		strip := [...][2]float64{{-4, 8}, {-1, 4}, {-5, 9}, {-2, 3}, {-1, 6}, {-2, 2}}[row%6]
		x0, x1 := x+strip[0], x+strip[0]+strip[1]
		if stir := fireHash(row, int(f.secs*1.2+9*fireHash(row, 1, salt)), salt+2); stir < .25 {
			x0++
		} else if stir > .8 {
			x1++
		}
		f.run(x0, x1, Y, trainGold[max(1, 3-row/2)])
	}
}
