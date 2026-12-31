package pixel

import "math"

// /pixel train as a mixed scene, in the manner of late 16-bit pixel art: indigo night, one row of
// warm windows, each surface a few clean steps of one colour. It's the braille scene's own camera,
// line and mountains; here every block looks along its ray and takes the colour of what it meets.

// ray is the direction from the train camera's eye through block (X, Y).
func (v trainView) ray(X, Y float64) (ds, dw, dh float64) {
	x, y := (X-v.cx)/v.f, (v.cy-Y*iceDotH)/v.f
	z := trainCosPitch - y*trainSinPitch
	return z*v.cosYaw + x*v.sinYaw, z*v.sinYaw - x*v.cosYaw, trainSinPitch + y*trainCosPitch
}

// A stretch of colour, from its shade to its light.
var (
	nightSnow  = []frgb{hexc(0x3c4678), hexc(0x5b68a4), hexc(0x8895d0), hexc(0xb9c5ee), hexc(0xe4eaff)}
	nightRock  = []frgb{hexc(0x1e2444), hexc(0x2b335c), hexc(0x3f4a7c), hexc(0x596699), hexc(0x7b89be)}
	trainGreen = []frgb{hexc(0x122a30), hexc(0x1a3f42), hexc(0x255955), hexc(0x33776b), hexc(0x4f9a86), hexc(0x9fd6bd)}
	trainGold  = []frgb{hexc(0x8a4a2c), hexc(0xc9763a), hexc(0xf0a24a), hexc(0xffc569), hexc(0xffe09a), hexc(0xfff4cf)}
	trainCream = hexc(0xe2d6ae)
	trainIron  = []frgb{hexc(0x10131f), hexc(0x1c2134), hexc(0x343c58), hexc(0x5b6688)}
)

// haze takes a colour towards the night with distance along the train.
func haze(c frgb, s float64) frgb { return c.mix(hexc(0x1a1f3a), clampF((s-6)/70, 0, .5)) }

// carriage says how one carriage's side is laid out.
type carriage struct {
	s0, long float64
	doors    [][2]float64
	windows  [][2]float64
	asleep   [2]int // the windows someone sleeps against, or -1
	paint    []frgb
	bright   bool // its windows show through the haze
}

// carriages are the train's: the cab's, and the one behind.
func carriages(st ambientState) (cab, second carriage) {
	seats := [3][2]int{{1, 3}, {2, 4}, {0, 3}}
	cab = carriage{long: trainLen, doors: trainDoors[:], windows: trainWindows[:], asleep: seats[st.pick(trainSalt+40, 0, len(seats))], paint: trainGreen}
	second = carriage{s0: trainLen + .7, long: trainLen, asleep: [2]int{-1, -1}, paint: trainGreen}
	for s := .9; s+2.2 < trainLen; s += 3.2 { // (so far off, a pair of windows is one)
		second.windows = append(second.windows, [2]float64{s, s + 2.2})
	}
	return cab, second
}

// What a column of a carriage's side cuts through.
const (
	colPlain = iota
	colDoor
	colPane // a door's
	colWindow
	colSleeper  // a window's, with someone's head against it
	colShoulder // and their shoulders
)

// columns lays the side's doors and windows out on whole columns from x0, from the near end back,
// each clear of the last; far down a small train the ones there's no room for are left out. It
// returns how many windows there are.
func (q *carriage) columns(v trainView, x0, n int) (cols []uint8, windows int) {
	cols = make([]uint8, n)
	doors, last := q.doors, n
	lay := func(r [2]float64, wide int) (from, to int, ok bool) { // the far end is on the left
		from, to = iround(v.at(q.s0+r[1], trainHalf, 2.4).x)-x0, iround(v.at(q.s0+r[0], trainHalf, 2.4).x)-x0
		to = min(to, last-1)
		from = min(from, to-wide)
		if from < 1 {
			return 0, 0, false
		}
		last = from
		return from, to, true
	}
	door := func() {
		from, to, ok := lay(doors[0], 3)
		doors = doors[1:]
		if !ok {
			return
		}
		for x := from; x < to; x++ {
			cols[x] = colDoor
			if x > from && x < to-1 && (to-from < 7 || x-from != (to-from)/2) {
				cols[x] = colPane
			}
		}
	}
	for i, r := range q.windows {
		for len(doors) > 0 && doors[0][0] < r[0] {
			door()
		}
		from, to, ok := lay(r, 2)
		if !ok {
			continue
		}
		windows++
		for x := from; x < to; x++ {
			cols[x] = colWindow
		}
		if (i == q.asleep[0] || i == q.asleep[1]) && to-from > 3 {
			for x := from; x < from+4; x++ {
				cols[x] = colShoulder
			}
			cols[from+1], cols[from+2] = colSleeper, colSleeper
		}
	}
	return cols, windows
}

// drawRoof draws the snow on a carriage's roof: up to the ridge as it's seen from beside, down to
// where it hangs over the edge.
func (f *flatArt) drawRoof(v trainView, q *carriage) {
	ridge, edge := v.at(q.s0+q.long, 0, 3.9), v.at(q.s0+q.long, trainHalf, 3.4)
	end := v.at(q.s0, 0, 3.9)
	for X := iround(edge.x); X < iround(end.x); X++ {
		ds, dw, _ := v.ray(float64(X)+.5, v.cy/iceDotH)
		s := math.Min(trainEye.s-trainEye.w/dw*ds, q.s0+q.long)
		top := v.at(s, 0, 3.98+.14*chrNoise(s*.9, trainSalt+50)).y
		if float64(X) < ridge.x { // the end of the roof slopes away
			top += (ridge.x - float64(X)) * .5
		}
		s = math.Max(trainEye.s+(trainHalf-trainEye.w)/dw*ds, q.s0)
		low := v.at(s, trainHalf, 3.45-.12*chrNoise(s*1.9, trainSalt+51)).y
		y0, y1 := iround(top/iceDotH), iround(low/iceDotH)
		for Y := y0; Y < y1; Y++ {
			c := nightSnow[2]
			if y1-y0 < 5 || Y < y0+2 {
				c = nightSnow[4]
			}
			f.dot(X, Y, haze(c, s))
		}
	}
}

// drawSide draws a carriage's side a column at a time, each line of it a whole number of pixels.
func (f *flatArt) drawSide(v trainView, q *carriage) {
	x0 := iround(v.at(q.s0+q.long, trainHalf, 2).x)
	cols, _ := q.columns(v, x0, iround(v.at(q.s0, trainHalf, 2).x)-x0)
	for i, col := range cols {
		X := x0 + i
		ds, dw, _ := v.ray(float64(X)+.5, v.cy/iceDotH)
		s := trainEye.s + (trainHalf-trainEye.w)/dw*ds
		row := func(h float64) int { return iround(v.at(s, trainHalf, h).y / iceDotH) }
		through := s // how much haze there is before it
		fill := func(from, to int, c frgb) {
			for Y := from; Y < to; Y++ {
				f.dot(X, Y, haze(c, through))
			}
		}
		near := row(1)-row(2) >= 6                          // room for its trim
		y1 := row(3.45 - .12*chrNoise(s*1.9, trainSalt+51)) // the snow's edge
		pane, sill, floor := row(2.84), row(1.98), row(trainFloor)
		fill(y1, sill, q.paint[3])
		fill(sill, floor, q.paint[2])
		fill(floor, row(.56), trainIron[1])
		if near {
			fill(y1, y1+1, q.paint[4])
			fill(row(1.06), floor, q.paint[1])
		}
		if col == colPlain || col >= colWindow {
			fill(sill+1, sill+2, trainCream)
		}
		if q.bright {
			through *= .3
		}
		half := pane + (sill-pane+1)/2
		switch col {
		case colDoor:
			fill(y1+1, floor, q.paint[0])
		case colPane:
			fill(y1+1, floor, q.paint[1])
			fill(pane, half, trainGold[4])
			fill(half, sill, trainGold[3])
		case colWindow, colSleeper, colShoulder:
			fill(pane, half, trainGold[4])
			fill(half, sill, trainGold[3])
			if near {
				fill(sill-1, sill, trainGold[2])
			}
			if near && col == colSleeper {
				fill(half-1, sill, hexc(0x6b382c))
			} else if near && col == colShoulder {
				fill(sill-2, sill, hexc(0x6b382c))
			}
		}
	}
}

// cabFace is the cab's end, drawn to whole cells of the terminal, two pixels by three, with no more
// than two colours in nearly every one: a cell can't show more.
var cabFace = newSprite(
	".........ssssssssss.........",
	".....ssssssssssssssssss.....",
	"...ssssssGGGGGGGGGGssssss...",

	"..ssssGGGGGGGGGGGGGGGGssss..",
	".sssGGGGGGGGGGGGGGGGGGGGsss.",
	"sssGGGGGGGGGGGGGGGGGGGGGGsss",

	"ssGGGGGGbbbbbbbbbbbbGGGGGGss",
	"eGGGGGGGbbbbbbbbbbbbGGGGGGGe",
	"eGGGGGGGGGGGGGGGGGGGGGGGGGGe",

	"eGGGGGGGGGddddddddGGGGGGGGGe",
	"eGGGGGGGGGddddddddGGGGGGGGGe",
	"eGGGGGGGGGddddddddGGGGGGGGGe",

	"eGyyyyyyGGddyyyyddGGyyyyyyGe",
	"eGyyyyyyGGddyyyyddGGyyyyyyGe",
	"eGyyyyyyGGddyyyyddGGyyyyyyGe",

	"eGyyyyyyGGddyyyyddGGyyyyyyGe",
	"eGyyyyyyGGddyyyyddGGyyyyyyGe",
	"eGyyyyyyGGddyyyyddGGyyyyyyGe",

	"eGooooooGGddooooddGGooooooGe",
	"eGooooooGGddooooddGGooooooGe",
	"eGooooooGGddooooddGGooooooGe",

	"ecccccccccddddddddccccccccce",
	"ecccccccccddddddddccccccccce",
	"eLLLLLLLLLddddddddLLLLLLLLLe",

	"eLLwwwwLLLddddddddLLLwwwwLLe",
	"eLwwwwwwLLddddddddLLwwwwwwLe",
	"eLwwWWwwLLddddddddLLwwWWwwLe",

	"eLwwWWwwLLddddddddLLwwWWwwLe",
	"eLwwwwwwLLddddddddLLwwwwwwLe",
	"eLLwwwwLLLddddddddLLLwwwwLLe",

	"egggggggggddddddddggggggggge",
	"egggggggggddddddddggggggggge",
	"egggggggggddddddddggggggggge",

	".iiiiiiiiiiiiiiiiiiiiiiiiii.",
	".iiiiiiiiiiiiiiiiiiiiiiiiii.",
	"..iiiiiiiiiiiiiiiiiiiiiiii..",
)

const cabFaceFloor = 33 // its rows above the body's lower edge

var cabPaint = map[byte]frgb{
	's': nightSnow[4], 'e': trainGreen[5], 'L': trainGreen[4], 'G': trainGreen[3], 'g': trainGreen[2], 'd': trainGreen[1],
	'c': trainCream, 'b': trainGold[5], 'y': trainGold[3], 'o': trainGold[2], 'w': trainGold[5], 'W': hexc(0xffffff), 'i': trainIron[1],
}

// cabCorner is where the face's lower left corner is, the foot of the body, in pixels; and how wide
// the face is.
func cabCorner(v trainView) (x, y, wide int) {
	a, b := v.at(0, trainHalf, trainFloor), v.at(0, -trainHalf, trainFloor)
	return iround(a.x), iround(a.y / iceDotH), iround(b.x - a.x)
}

// onCells is the view moved the least that puts the cab's end on whole cells.
func onCells(v trainView) trainView {
	x, y, _ := cabCorner(v)
	v.cx += float64(iround(float64(x)/fineW)*fineW - x)
	v.cy += float64(iround(float64(y)/fineH)*fineH-y) * iceDotH
	return v
}

// drawFace draws the cab's end.
func (f *flatArt) drawFace(v trainView) {
	x0, y0, wide := cabCorner(v)
	size := float64(wide) / float64(cabFace.w)
	rows := iround(cabFaceFloor * size)
	for j := 0; j < iround(float64(cabFace.h)*size); j++ {
		for i := range wide {
			sx := int((float64(i) + .5) / size)
			if i == wide-1 {
				sx = cabFace.w - 1 // its bright edge, however small it is
			}
			if c, ok := cabPaint[cabFace.at(sx, int((float64(j)+.5)/size))]; ok {
				f.dot(x0+i, y0-rows+j, c)
			}
		}
	}
}

// wheels shows the wheels under a carriage, on the rails whatever the springs do.
func (f *flatArt) wheels(v trainView, at []float64) {
	for _, s := range at {
		q := v.at(s, 1.15, .78)
		r := v.f * .37 / far(s-trainEye.s, 1.15-trainEye.w)
		for Y := int((q.y - r) / iceDotH); Y <= int((q.y+r)/iceDotH); Y++ {
			for X := int(q.x - r); X <= int(q.x+r); X++ {
				if d := far(float64(X)+.5-q.x, (float64(Y)+.5)*iceDotH-q.y) / r; d < 1 {
					c := trainIron[2]
					if d > .72 {
						c = trainIron[3]
					}
					if d < .3 {
						c = trainIron[1]
					}
					f.dot(X, Y, c)
				}
			}
		}
	}
}

// bank is the snow ploughed up beside the track, high times its usual height, and warm where
// there's light on it, from s0 to s1.
func (f *flatArt) bank(v trainView, high, s0, s1 float64) {
	x0, x1 := v.at(2*trainLen, 1.75, trainGround).x, v.at(.2, 1.75, trainGround).x
	for X := int(x0); X <= int(x1); X++ {
		ds, dw, _ := v.ray(float64(X)+.5, v.cy/iceDotH)
		s := trainEye.s + (1.75-trainEye.w)/dw*ds
		h := (.2 + .3*chrNoise((s-v.run)*.6, trainSalt+55)) * clampF(s/1.6, .3, 1) * high
		y0, y1 := iround(v.at(s, 1.75, trainGround+h).y/iceDotH), iround(v.at(s, 1.75, trainGround-.06).y/iceDotH)
		crest, side := nightSnow[3], nightSnow[1]
		if s > s0 && s < s1 {
			crest, side = hexc(0xf0cfa8), hexc(0x9a7f86)
		}
		for Y := y0; Y < max(y1, y0+1); Y++ {
			c := side
			if Y == y0 {
				c = crest
			}
			f.dot(X, Y, haze(c, s))
		}
	}
}

// moon is the braille scene's, in its place: a disc with its seas, a little shaded below.
func (f *flatArt) trainMoon(v country) {
	r := math.Round(15 * math.Max(v.s, .6))
	cx, cy := math.Round(float64(v.lo)+v.w*.24), math.Round((float64(v.top)+v.h*.16)/iceDotH)*iceDotH
	for Y := int((cy - r) / iceDotH); Y <= int((cy+r)/iceDotH)+1; Y++ {
		for X := int(cx - r); X <= int(cx+r)+1; X++ {
			fx, fy := (float64(X)+.5-cx)/r, ((float64(Y)+.5)*iceDotH-cy)/r
			d := far(fx, fy)
			if d > .985 {
				continue
			}
			c := hexc(0xf6ecd0)
			if far(fx+.38, fy+.42) > 1.16 {
				c = hexc(0xa99b9c)
			} else if chrNoise2(fx*2.6+3, fy*2.6+7, 0x7A1B09) > .6 && d < .86 { // its seas
				c = hexc(0xcbbfb8)
			}
			f.dot(X, Y, c)
		}
	}
}

// massifStep is how far the train runs between one step of the mountains and the next, in metres.
const massifStep = .6

// massif draws a mountain's summit in clean faces: snow in the moonlight, blue rock in the gullies
// and on the side away from it, sinking into the dark at its foot.
func (f *flatArt) massif(v country, q peak, x, h, base, clear float64, salt uint32, paper bool) {
	tall := q.h * h
	py := base - tall
	far := math.Round(clampF((1-clear)*.75, 0, .6)*8) / 8 // the haze, in steps too
	for X := max(v.lo, int(x-q.left*h)); X <= min(v.p.c.w-1, int(x+q.right*h)); X++ {
		dx, wide := float64(X)+.5-x, q.right*h
		if dx < 0 {
			wide = q.left * h
		}
		u := math.Abs(dx) / wide
		drop := 1.25*u - .25*u*u
		if q.crater > 0 {
			rim := q.crater * h
			u = math.Max(0, math.Abs(dx)-rim) / (wide - rim)
			drop = 1.9*u - .9*u*u + .03*clampF(1-math.Abs(dx)/rim, 0, 1)
		}
		crag := (chrNoise(dx/h*16.5+400, salt) - .5) * .06 * h * clampF(u*5, 0, 1)
		y0 := py + tall*drop + crag
		for Y := iround(y0 / iceDotH); Y < int(base/iceDotH); Y++ {
			y := (float64(Y) + .5) * iceDotH
			down := y - py
			depth := math.Max(0, down/tall)
			edge := (chrNoise(down/h*13.5+40, salt+3) - .4) * .4 * h * depth
			a := dx / (math.Max(0, down) + .067*h) * 1.32 * tall / wide
			n := chrNoise(a*7+chrNoise2(dx/h*7.5+90, down/h*7.5+9, salt+5)*2.4+60, salt+7)
			// How far into the dark: the ridges stay clear of it longest, and its edge drifts.
			sunk := depth*1.08 + 1.1*(1-clear) + .16*(chrNoise2(dx/h*3.2+20, down/h*6, salt+9)-.5) - .14*(n-.5)
			// Its foot is lost in the snow in the air, in long thin drifts.
			if depth+(1-clear)+.2*(chrNoise2(dx/h*2.6+60, down/h*26, salt+11)-.5) > .7 {
				f.dark(X, Y)
				continue
			}
			var ramp []frgb
			var ends []float64
			switch {
			case dx < edge && n > .42: // moonlit snow
				ramp, ends = massifSnow, massifSnowEnds
			case dx < edge: // its gullies
				ramp, ends = massifGully, massifGullyEnds
			case n < .5:
				ramp, ends = massifShade, massifShadeEnds
			default:
				ramp, ends = massifRidge, massifRidgeEnds
			}
			i := 0
			for i < len(ends) && sunk > ends[i] {
				i++
			}
			rim := y-y0 < 1.7 && sunk < .6 // the skyline catches the light
			if i == len(ends) && paper {   // the terminal is light: there's no night to sink into
				i--
			} else if i == len(ends) && !rim {
				f.dark(X, Y)
				continue
			}
			c := nightRock[4]
			switch {
			case rim && dx < edge:
				c = nightSnow[4]
			case rim && sunk > .4:
				c = nightRock[3]
			case !rim:
				c = ramp[i]
			}
			f.dot(X, Y, c.mix(hexc(0x20263f), far))
		}
	}
}

// Each part of a mountain sinks into the night in clean steps: its colours, and how deep each goes.
// Below the last it is the night: most of the side away from the moon, and all of the foot.
var (
	massifSnow      = []frgb{nightSnow[3], nightSnow[2], nightSnow[1], nightSnow[0], nightRock[1], nightRock[0]}
	massifSnowEnds  = []float64{.15, .31, .46, .6, .7, .8}
	massifGully     = []frgb{nightRock[3], nightRock[2], nightRock[1], nightRock[0]}
	massifGullyEnds = []float64{.24, .42, .55, .68}
	massifRidge     = []frgb{nightRock[2], nightRock[1], nightRock[0]}
	massifRidgeEnds = []float64{.24, .44, .62}
	massifShade     = []frgb{nightRock[0]}
	massifShadeEnds = []float64{.4}
)

// railNight draws all there is behind a train at night: the sky, the mountains and the snow, and
// the wire if the line has one. It returns the view, moved so the train's front stands on whole
// cells, and the canvas for what's still to be drawn in dots.
func (f *flatArt) railNight(mo *Motion, an spaceAnchor, st ambientState, opt HDOptions, onCells func(trainView) trainView, wire bool) (v trainView, dc *dotCanvas, ok bool) {
	w, rows := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, w*rows), reuseMats(mo.hdBuf.dotMat, w*rows)
	dc = &dotCanvas{w: w, h: rows, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
	const up = iceDotH / 2 // (the anchor comes in half pixels)
	an = spaceAnchor{cx: an.cx / 2, r: an.r / 2, cy: an.cy * up, top: an.top * up, bottom: an.bottom * up,
		chatTop: an.chatTop * up, chatBottom: an.chatBottom * up}
	p := newPen(dc, an)
	if p.bot-p.top < 40 {
		return v, dc, false
	}
	v = onCells(layTrain(p, an, st))
	t := trainTime(st)
	land := layCountry(v, an, st)

	land.stars()
	land.snow()
	f.dots(dc)
	f.trainMoon(land)
	// The mountains go by in small steps and hold still between them: moved a sliver at a time,
	// their edges would crawl.
	far := land
	far.run = math.Floor(land.run/massifStep) * massifStep
	for _, m := range far.sightings() {
		m.x = math.Round(m.x)
		for n, q := range land.shape(m.i) {
			f.massif(land, q, m.x+q.x*m.h, m.h, m.base, m.clear, land.salt+30+uint32(wrapMod(m.i, 4096)*8+n), opt.LightTheme)
		}
	}
	clear(dc.ink)
	v.drawSnowfield()
	if wire {
		v.drawWire()
	}
	f.dots(dc)
	if wire {
		clear(dc.ink)
		v.drawMasts()
		f.dotsOver(dc, func(_, _ frgb) frgb { return nightRock[0] }) // dark against the mountains
	}
	clear(dc.ink)
	v.drawFlakes(st, t, false)
	f.dotsOver(dc, func(c, under frgb) frgb {
		if c[2] < 170 {
			return under // too faint to show there
		}
		return under.mix(c, .5)
	})
	return v, dc, true
}

// wholeDrop is the view of a carriage that has dropped on its springs, one pixel lower than rest.
func (v trainView) wholeDrop(rest trainView) trainView {
	if v.jolt > 0 {
		v.cy = rest.cy + iceDotH
	}
	return v
}

func drawFlatTrain(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	v, dc, ok := f.railNight(mo, an, st, opt, onCells, true)
	if !ok {
		return
	}
	t := trainTime(st)
	cab, second := carriages(st)
	f.wheels(v, []float64{20, 21.8, 30, 31.8})
	for i, q := range [2]*carriage{&second, &cab} {
		on := v.jolted(q.s0, trainLen, uint32(61-i)).wholeDrop(v)
		if i == 1 {
			f.wheels(v, []float64{2.3, 4.1, 12.4, 14.2})
			clear(dc.ink)
			on.drawPantograph()
			f.dotsBefore(dc)
		}
		f.drawRoof(on, q)
		f.drawSide(on, q)
		if i == 1 {
			f.drawFace(on)
		}
	}
	f.bank(v, 1, 0, trainLen)

	clear(dc.ink)
	v.drawPowder(st, t)
	f.dotsOver(dc, func(c, under frgb) frgb { return under.mix(c, .8*clampF(3*v.surge, 0, 1)) }) // Enter's billow
	clear(dc.ink)
	v.drawArc(st)
	f.dotsBefore(dc)
	clear(dc.ink)
	v.drawFlakes(st, t, true)
	f.dotsOver(dc, func(c, under frgb) frgb { return under.mix(c, .6) })
}
