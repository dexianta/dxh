package pixel

// /pixel claw as a mixed scene: the machine and the cat in 2×3 blocks; petals, stars and the light on
// the ground in dots.
//
// Everything stands on the terminal's own cells: what moves along the case does so a cell at a time,
// and no cell needs more than two colours. Otherwise they'd crawl.

const clawWide, clawTall = 44, 54

func clawFit(_, _ float64) (w, tall int) { return clawWide, clawTall }

func drawFlatClaw(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, _ HDOptions) {
	if f.h() < nightLeast || f.w() < 24 {
		return
	}
	mo.claw.begin(st.seed, st.day)
	k, r := flatNight(mo, f, an, st, false, clawFit)
	mo.claw.paint(k, r, st)
	v := flatVendLayout{groundY: r.y, lx: float64(r.x + 16), ly: float64(r.y - 30)}
	v.drawFlatFall(f, weatherBlossom, st, vendTime(st))
}

var (
	clawToyPal = nightPal{
		'b': hexc(0xc98f5e), 'B': hexc(0x9c6a48), 'l': hexc(0xf3d9ae), 'w': hexc(0xfffaf4), 'W': hexc(0xdcc8d6), 'p': hexc(0xf291a8), 'e': hexc(0x2a2030),
		'g': hexc(0x86c477), 'G': hexc(0x559561), 'y': hexc(0xf9d970), 'Y': hexc(0xd9a94e), 'o': hexc(0xee8a42), 'r': hexc(0xb7a0e2), 'R': hexc(0x8a74bd),
		'n': hexc(0x4a5a86), 'N': hexc(0x364468),
	}
	clawCasePal = hexes(0xfff8f4, 0xfdebea, 0xf7dbe1, 0xecc6d4, 0xdbb0c6, 0xc79ab6)
	clawCaseDim = hexes(0x54404c, 0x4c3a46, 0x483642, 0x443440, 0x403040, 0x3c2e3c) // in dots
	clawDimPal  = nightPal{'m': hexc(0xaab5d0), 'h': hexc(0xe6ecf8), 'd': hexc(0x9aa6b4)}
	clawSidePal = hexes(0xb58fa8, 0x957694, 0x735f80)
	clawSideToy = hexes(0x6d6596, 0x94805a, 0x5c7a66)
	clawSignPal = nightPal{'s': hexc(0xf0809c), 'd': hexc(0xd05f84)}
	clawSignLit = nightPal{'s': hexc(0xffb43c), 'd': hexc(0xec7f6c)}
	clawPal     = nightPal{'m': hexc(0x6f7a98), 'h': hexc(0x8593ba), 'd': hexc(0x474f6a)}
	clawPartPal = nightPal{'r': hexc(0xf0636a), 'R': hexc(0xb93f54), 'y': hexc(0xffd24f), 'o': hexc(0xe79a3e), 'h': hexc(0xffe0d8), 'i': hexc(0xf0a09f)}
	clawCatPal  = nightPal{'h': hexc(0xffcf8e), 'c': hexc(0xdd9448), 'd': hexc(0xab642e), 'w': hexc(0xfff1de)}

	clawOpenArt = []string{"...hhdd...", ".hhhhdddd.", ".hh....dd.", "hh......dd", "h........d", ".h......d."}
	clawShutArt = []string{"...hhdd...", ".hhhhdddd.", ".hh....dd.", ".hh....dd.", "..hh..dd..", "...h..d..."}

	clawStar = []string{"....ss....", "....ss....", "ssssssssss", ".ssssssss.", "..ssssss..", ".dss..ssd."}

	// The cat from behind: its ears, its head, its back, and its tail three ways.
	clawCatEars = [...][]string{
		{".h......h.", ".hh....hh."},
		{"........h.", "hh.....hh."},
		{".h........", ".hh.....hh"},
		{"..........", "hh......hh"},
	}
	clawCatHead = []string{".hhhhhhhh.", ".cccddccc.", ".cccddccc.", ".cccccccc.", "..cccccc.."}
	clawCatBack = []string{".ccddddcc.", ".cccccccc.", "cccddddccc", "cccccccccc", "cccddddccc", "cccccccccc", "cccccccccc", "wwccccccww"}
	clawCatTail = [...][]string{
		{"......", "......", "...cc.", "....cc", "....cc", "ccccc.", "cccc.."},
		{"......", ".cc...", "..cc..", "...cc.", "...cc.", "cccc..", "ccc..."},
		{"......", "......", "......", "....cc", "...ccc", "ccccc.", "cccc.."},
	}
)

// paint is the machine and the cat.
func (g *clawGame) paint(k nightArt, r nightRoom, st ambientState) {
	t := vendTime(st)
	const w, top, side = 34, -clawTall, 7
	lit, mid, low, dark := hexc(0x74cbbd), hexc(0x459c98), hexc(0x2f747c), hexc(0x1b4250)
	sHi, sMid, sLow := hexc(0x3a8088), hexc(0x225763), hexc(0x153945)
	sign, wall, claw, rail, steel := hexc(0xfff3d6), clawCasePal, clawPal, hexc(0x9aa2b8), hexc(0x474f6a)
	if k.dots {
		sign, wall, claw, steel = hexc(0x4c4638), clawCaseDim, clawDimPal, hexc(0x9aa6b4)
	}
	n := g.now()
	prize, shown := g.prizeIn()
	fuss := g.on && prize > 0 && shown < clawShow

	// The side, going back, with the toys showing dimly through its glass.
	for s := range side {
		y0, y1 := top+1+(s+1)/2, -4-(s+1)/3
		for y := y0; y <= y1; y++ {
			c := sMid
			switch {
			case y <= y0:
				c = sHi
			case y >= -40 && y <= -20 && s >= 1 && s < side-1:
				c = clawSidePal[(y+40)/7]
				if y > -30+s {
					c = clawSideToy[(y+40)/7%3]
				}
			case y > -16 || s == side-1:
				c = sLow
			}
			k.p(w+s, y, c)
		}
	}
	// The cabinet.
	for y := top; y <= -4; y++ {
		in := 0
		if y < top+2 {
			in = 3 - 2*(y-top)
		}
		for x := in; x < w-in; x++ {
			c := lit
			switch {
			case y == top:
				c = hexc(0xb9efe2)
			case y > -7:
				c = low
			case y > -16 && x >= 2: // (the edge catches the light)
				c = mid
			}
			k.p(x, y, c)
		}
	}
	// Its sign, with bulbs taking turns round it: faster while it's being played.
	k.box(2, -51, w-3, -46, sign)
	star, pace := clawSignPal, .8
	if g.on {
		pace = 2.5
	}
	if fuss && int(shown*4)%2 == 0 {
		star = clawSignLit
	}
	k.art(w/2-5, -51, star, clawStar...)
	for i, x := range []int{4, 8, 24, 28} {
		c := hexc(0xf3b64c)
		if (i+int(float64(t*pace)))%2 == 0 {
			c = hexc(0xec7f6c)
		}
		k.box(x, -49-i%2, x+1, -48-i%2, c)
	}
	// The case, lit from its ceiling: each shade is a row of cells, its own walls one darker.
	for y := -42; y <= -19; y++ {
		for x := 2; x < w-2; x++ {
			l := (y + 42) * 2 / 9
			if x < 4 || x >= w-4 {
				l++
			}
			k.p(x, y, wall[min(l, len(wall)-1)])
		}
	}
	k.box(2, -45, w-3, -43, hexc(0xffffff)) // the tube
	k.box(2, -43, w-3, -43, hexc(0xffe9dc))

	// A gleam on the glass (under all that moves, or it speckles it).
	for i := 0; i < 6 && !k.dots; i++ {
		k.p(28-i, -39+i, hexc(0xffffff))
		if i < 4 {
			k.p(29-i, -36+i, hexc(0xffffff))
		}
	}

	// The heap: the back row, what falls down the chute, and the front row.
	toy := func(kind, x, y int) {
		if kind > 0 {
			k.artIn(x, y, 2, w-3, clawToyPal, clawToys[kind-1].rows...)
		}
	}
	for i, x := range clawSlots {
		down := 0
		if g.on && i == g.play.slot {
			down = n.tumble
		}
		toy(g.back[i], x, -33+down)
	}
	if n.chute > 0 {
		if y := clawUp + 3 + int(float64(clawFallG*n.chute*n.chute/2)); y < -19 {
			rows := clawToys[g.front[g.play.slot]-1].rows
			k.artIn(clawHome, y, 2, w-3, clawToyPal, rows[:min(len(rows), -19-y)]...)
		}
	}
	for i, x := range clawSlots {
		if !(g.on && i == g.play.slot && n.holds) {
			toy(g.front[i], x, -27)
		}
	}
	// The claw, on its rail, and the toy it has (or hasn't any more).
	k.box(2, -41, w-3, -41, rail)
	for x := max(2, n.x); x < min(n.x+8, w-2); x++ {
		for y := -42; y <= -40; y++ {
			k.p(x, y, steel)
		}
	}
	k.box(n.x+3, -39, n.x+4, n.y, claw['m'])
	if g.on && n.holds && n.chute == 0 {
		toy(g.front[g.play.slot], n.toyX, -27-n.toyUp)
	}
	shape := clawOpenArt
	if n.shut && !(n.holds && n.toyUp > 1 && g.play.end != clawMisses && -27-n.toyUp == n.y+3) {
		shape = clawShutArt // (round a toy it can't close)
	}
	k.artIn(n.x-1, n.y, 2, w-3, claw, shape...)
	// The chute, behind a clear wall.
	k.box(2, -24, 7, -19, hexc(0x7d5f80))
	k.box(2, -24, 7, -24, hexc(0xfff0f4))
	// The deck, bright with the light from the case: a stick, a button, a slot for the coin.
	k.box(-1, -18, w, -16, hexc(0xbdf0e4))
	k.box(-1, -15, w, -13, hexc(0x3b8a8a))
	k.art(4+2*n.stick, -21, clawPartPal, ".rr.", "rrrr", ".RR.")
	k.box(5, -18, 6, -16, hexc(0x39455a))
	if n.stage == clawDrops || n.stage == clawStarts { // pressed
		k.art(16, -18, clawPartPal, "......", "......", "yyyyyy")
	} else {
		k.art(16, -18, clawPartPal, ".yyyy.", "yyyyyy", "oooooo")
	}
	k.box(26, -18, 29, -16, hexc(0x39455a))
	coin := hexc(0xa5fff0)
	if n.stage == clawStarts {
		coin = hexc(0xffd24f)
	}
	k.box(27, -17, 28, -17, coin)
	// Below: the door the prize comes out of, and a painted heart.
	k.box(3, -12, 16, -5, dark)
	if prize > 0 {
		k.box(4, -11, 15, -6, hexc(0x4a5a72))
		if fuss {
			k.box(4, -11, 15, -6, hexc(0xffe2a8))
		}
		k.art(6, -11, clawToyPal, clawToys[prize-1].rows[:min(6, 2+int(float64(shown*20)))]...) // (looking up at us)
	} else {
		k.box(4, -11, 15, -6, hexc(0x121b28))
		k.box(4, -11, 15, -10, hexc(0x3e6c86))
	}
	k.art(19, -12, clawPartPal, "hh..hh", "hhhhhh", "hhhhhi", ".hhhi.", "..hi..")
	k.box(2, -3, 5, -1, hexc(0x2a3444))
	k.box(w-6, -3, w-3, -1, hexc(0x2a3444))

	k.light(-48, 82, 0, min(15, r.deep), hexc(0xffe6e4), hexc(0x66709c), func(x, y, d float64) float64 {
		off := (x - 17) / (27 * (1 + float64(.35*d)))
		return float64(float64(mbExp(float64(-off*off*1.3))*(1-float64(.86*d))) * (.72 + float64(.5*chrNoise2(float64(x*.16), float64(y*.5), 77))))
	})

	// The cat, from behind: it has been watching for a while.
	c := g.cat(t)
	y := -12 - c.hop
	k.art(38, y+7, clawCatPal, clawCatTail[c.tail]...)
	k.art(28, y+7, clawCatPal, clawCatBack...)
	k.art(28-c.look, y, clawCatPal, clawCatEars[c.ears]...)
	k.art(28-c.look, y+2, clawCatPal, clawCatHead...)
}
