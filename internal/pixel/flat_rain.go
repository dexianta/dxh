package pixel

import "math"

// /pixel rain as a mixed scene, in the same night as the train (flat_train.go). The rain, the
// puddles along the bottom and Enter's bolt are the braille scene's own; in them stands one lit
// thing, a street lamp. Beside the prose the drops land all over the wet street, and Enter lights
// the edges of the lamp that face the bolt, not the whole sky: that many dots behind the prose are
// noise.

var (
	rainIron = newPal("", 'k', 0x232b49, 'i', 0x3f4c76, 'h', 0x6d7eac,
		'o', 0xf0a24a, 'y', 0xffc569, 'Y', 0xffe09a, 'W', 0xfff4cf)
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

func drawFlatRain(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	dc, an := mo.dotLayer(f, an)
	drawRainPuddles(dc, an, st)
	f.dots(dc)

	s := clampF(math.Min(f.h()/168, f.w()/150), .5, 1)
	lit := f.h() > 72 && f.w() > 72 // room for the lamp
	lx := 2 * iround((f.lo+f.w()*(.6+.07*st.vary(flatWeatherSalt+1, 0)))/2)
	foot := 3 * iround((f.bot-21*s)/3)
	head := foot - 3*iround(100*s/3)
	mid := float64(lx + 1)
	flash := 0.0
	if age := st.eventAge(); st.event > 0 && age < 7 {
		flash = [7]float64{1, 1, .25, .8, .8, 0, 0}[age]
	}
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

		if flash > 0 {
			f.flashOn(lx-6, head, lx+8, foot+3, an.cx+(hash01(int(st.eventPos), st.mix(931))-.5)*an.r*1.4 > mid, flash)
		}
	}

	// The rain lands on the street and on the lantern.
	clear(dc.ink)
	drawRaindrops(dc, an, st, func(i int, x float64) float64 {
		if f.side && x < f.lo || !lit {
			return math.Inf(1)
		}
		if d := math.Abs(x - mid); d < 7 {
			return (float64(head) + 1 + d*.6) * iceDotH
		}
		return (float64(foot) - 3 + (f.bot-float64(foot))*hash01(i, st.mix(flatWeatherSalt+9))) * iceDotH
	})
	f.dots(dc)
	if lit {
		f.lampOn(mid, float64(head)+8, float64(foot), 56*s)
		f.wetStreet(st, mid, float64(foot), s)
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
func (f *flatArt) wetStreet(st ambientState, x, y, s float64) {
	f.spill(x-64*s, y-12*s, x+64*s, f.bot, func(px, py float64) float64 {
		u, v := (px-x)/(58*s), (py-y-1)/(17*s)
		if v < 0 {
			v *= 1.7 // the far side is shorter
		}
		return .58 * (1 - math.Sqrt(u*u+v*v))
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
