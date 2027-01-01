package pixel

import "math"

// /pixel diner as a mixed scene: the diner and the people in it in 2×3 blocks; the stars and the
// light on the pavement in dots.
//
// It's seen from across the street: what's over our eyes climbs towards us, to the right, and what's
// under them sinks. At the left the glass bends round the corner. Every step is on the edge of a
// terminal cell, and every band at least a cell thick, so no cell needs a third colour.

func drawFlatDiner(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, _ HDOptions) {
	if f.h() < nightLeast || f.w() < 24 {
		return
	}
	mo.diner.begin(st.seed)
	k, r := flatNight(mo, f, an, st, dinerFit)
	mo.diner.paint(k, r, st)
}

var (
	dinerPal = nightPal{'h': hexc(0x66758c), 'b': hexc(0x2f384e), 's': hexc(0x25324f), 'S': hexc(0x1a2338), 'l': hexc(0x4c6796), 'f': hexc(0xf2c49a), 'F': hexc(0xc88c6a),
		'r': hexc(0xe0503f), 'R': hexc(0xa8333a), 'o': hexc(0xe07b3c), 'O': hexc(0xb4562c), 'w': hexc(0xffffff), 'W': hexc(0x9fb2aa), 'c': hexc(0xfdfdf4), 'm': hexc(0xaabab4), 'd': hexc(0x6c8385),
		't': hexc(0xcf9f72), 'H': hexc(0xf4f8f0), 'k': hexc(0x8a5a3a)}
	// dinerDotPal has lighter suits: in dots, what's dark is left out.
	dinerDotPal = nightPal{}

	// dinerFont is as much of an alphabet as the sign needs.
	dinerFont = map[rune][]string{
		'H': {"x.x", "x.x", "xxx", "x.x", "x.x"}, 'O': {"xxx", "x.x", "x.x", "x.x", "xxx"}, 'P': {"xxx", "x.x", "xxx", "x..", "x.."},
		'E': {"xxx", "x..", "xx.", "x..", "xxx"}, 'R': {"xxx", "x.x", "xx.", "x.x", "x.x"}, 'S': {"xxx", "x..", "xxx", "..x", "xxx"}, '\'': {"x", "x", ".", ".", "."},
	}
	dinerMan = []string{"..hhhh..", "..bbbb..", ".hhhhhh.", "..Ffff..", "..Ffff..", "..Ffff..", "..ssss..", ".ssssll.", "sssssssl", "ssssssll", "ssssssll", "ssssssff"}
	// (She has her cup up in the second.)
	dinerWoman = [...][]string{
		{"..oooo..", ".oooooo.", ".oooooo.", ".ooffoo.", ".ooffoo.", ".ooffoo.", "..rrrr..", ".rrrrrr.", "rrrrrrrr", "rrrrrrrR", "rrrrrrRR", "ffrrrrff"},
		{"..oooo..", ".oooooo.", ".oooooo.", ".ooffoo.", ".oofccf.", ".oofccf.", "..rrrrff", ".rrrrrrr", "rrrrrrrr", "rrrrrrrR", "rrrrrrRR", "ffrrrrRR"},
	}
	// The man on his own, from behind; drinking, his elbow is out.
	dinerAlone = [...][]string{
		{"..ssssll..", ".sssssssl.", "sssssssssl", "sssssssssl", "sssssssssl", "sssssssssl", "sSsssssssl", "sSsssssSsl", "sSsssssSsl", ".Ssssssss.", "..ssssss..", "..ssssss..", "..ssssss..", ".tttttttt."},
		{"..ssssllss", ".sssssssss", "ssssssssssll", "ssssssssssll", "ssssssssssll", "ssssssssssll", "sSssssssss", "sSssssssss", "sSssssssss", ".Ssssssss.", "..ssssss..", "..ssssss..", "..ssssss..", ".tttttttt."},
	}
	dinerAloneHead = []string{"..hhhh..", "..bbbb..", ".hhhhhh.", "..FFFf..", "..FFFf..", "..FFFf.."}
	dinerBent      = []string{"..wwww....", "..wwww....", "..WWWW....", "..ffff....", "..ffff....", "..ffff....", "..wwwwWW..", ".wwwwwWW..", "wwwwwwWWW.", "wwwwwwWWW.", "fwwwwwWWW.", "ffwwwwWWW.", "..wwwwWWW.", "..wwwwWWW.", "..wwwwWWW."}
	dinerUpright   = []string{"..wwww..", "..wwww..", "..WWWW..", "..ffff..", "..ffff..", "..ffff..", "..wwWW..", "wwwwwwWW", "wwwwwwWW", "wWwwwwWW", "wWwwwwWW", "wWwwwwWW", "wWwwwwWW", "wWwwwwWW", "ffwwwwWW", "..wwwwWW", "..wwwwWW", "..wwwwWW"}
	dinerUrn       = []string{"..dd..", ".mmmm.", "mmmmmm", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "mmmmdd", ".m..d.", ".m..d."}
	dinerPot       = []string{".dd.", "HHmd", "HHmd", "HHmd"}
	dinerPotTilted = []string{"..dd", "HHmm", ".HHm", "..HH"}
)

func init() {
	for b, c := range dinerPal {
		dinerDotPal[b] = c
	}
	for b, c := range map[byte]uint32{'s': 0x4c6796, 'S': 0x35456a, 'l': 0x8fb0da, 'b': 0x4c6796, 'h': 0x9aa6b4} {
		dinerDotPal[b] = hexc(c)
	}
}

// paint is the diner. q is what's going on in it.
func (q *dinerNight) paint(k nightArt, r nightRoom, st ambientState) {
	street := k
	k.y -= 3
	t, p := vendTime(st), &dinerWide
	if r.w < p.w {
		p = &dinerSmall
	}
	w, back, mid := p.w, p.back, float64(float64(p.w)*.46)
	bend := func(x int) int { return [...]int{7, 5, 3, 2, 1, 1, 0}[min(x/2, 6)] }
	roof := func(x int) int { return -45 - x/10 + bend(x) }
	sign := func(x int) int { return -36 - x/12 + bend(x)/2 }
	glass := func(x int) int { return -32 - x/18 + bend(x)/2 }
	sill := func(x int) int { return -7 + x/54 - bend(x)/2 }
	foot := func(x int) int { return x/36 - bend(x) }

	board, cornice, base := hexc(0x472a28), hexc(0x1d4145), hexc(0x14302f)
	ledge, ledgeLo := hexc(0x5fa086), hexc(0x43806f)
	lemon, wall, wallLo, post := hexc(0xfffad2), hexc(0xf9e99e), hexc(0xeed886), hexc(0xc9b268)
	pane, paneHi, bar := hexc(0x123340), hexc(0x1b4650), hexc(0x2c5d60)
	floor, floorLo := hexc(0x6f7d58), hexc(0x8d9562)
	figures := dinerPal
	if k.dots { // what's behind them is dimmer, or it would hide them
		wall, wallLo, post, floor, floorLo = hexc(0x4e4628), hexc(0x463e24), hexc(0x7a6a3a), hexc(0x20281c), hexc(0x20281c)
		figures = dinerDotPal
	}
	// What a passing car's headlights do to a dark surface: they bring out its colour, a column of cells
	// at a time, leaning a little.
	lit := func(x, y int, c frgb) frgb {
		if q.car <= 0 {
			return c
		}
		g := q.beam(float64(x/2*2+1-int(math.Floor(float64(y)/3))), mid)
		up := 0.0
		switch {
		case g > .8:
			up = .8
		case g > .5:
			up = .52
		case g > .22:
			up = .25
		}
		for i, warm := range [3]float64{26, 20, 8} {
			c[i] = min(255, c[i]+float64(up*(float64(c[i]*.8)+warm)))
		}
		return c
	}

	for x := range w {
		ceil := -27 - x/18
		for y := roof(x); y <= foot(x); y++ {
			var c frgb
			dark := true // it has no light of its own
			switch {
			case y < sign(x):
				c = board
			case y < glass(x):
				c = cornice
			case y > sill(x)+2:
				c = base
			case y >= sill(x):
				c = ledge
				if x < 12 {
					c = ledgeLo
				}
			case x >= w-3:
				c = cornice
			case y < ceil && x > 10-(ceil-y):
				c, dark = lemon, false
			case x >= back:
				c, dark = wall, false
				if y >= -18 {
					c = wallLo
				}
			case x >= back-4:
				c, dark = post, false
			case y >= -18 && y < -15 && x > 7: // the far sill
				c = bar
			case y >= -15 && x > 7: // the floor, under that light
				c, dark = floor, false
				if y >= -12 {
					c = floorLo
				}
			default: // the far windows, and the dark street beyond
				c = pane
				if p.man >= 0 && (x == 24 || x == 25 || x == 44 || x == 45) {
					c = bar
				}
				if y >= -24 && y < -19 && (x >= 14 && x < 20 || p.man >= 0 && x >= 52 && x < 56) {
					c = paneHi
				}
			}
			if dark {
				c = lit(x, y, c)
			}
			k.p(x, y, c)
		}
	}
	// The glass where it bends, catching the light.
	for _, e := range [][2]int{{2, 0x4d918b}, {6, 0x2c646a}} {
		for y := glass(e[0]); y < sill(e[0]); y++ {
			k.box(e[0], y, e[0]+1, y, lit(e[0], y, hexc(uint32(e[1]))))
		}
	}
	// Its name, in dull gold.
	x := p.name
	for _, c := range "HOPPER'S" {
		g := dinerFont[c]
		y := (roof(x+1)+sign(x+1))/2 - 2
		k.art(x, y, nightPal{'x': lit(x+1, y+2, hexc(0xb98f52))}, g...)
		x += len(g[0]) + 1
	}

	// Along the back wall: the urns, and the kitchen door.
	if p.door >= 0 {
		k.box(p.door, -33, p.door+7, -13, hexc(0xd08044))
		k.box(p.door, -33, p.door+1, -13, hexc(0xa65f35))
		k.box(p.door+4, -27, p.door+5, -25, hexc(0x5b382e))
	}
	for _, x := range p.urns {
		k.art(x, -30, figures, dinerUrn...)
	}
	// The counter goes round him in a wedge: the far side, the gap he works in, the near side.
	top, lip, in, front := hexc(0xd98d60), hexc(0x9a4f38), hexc(0x3e1f24), hexc(0x5d2c2b)
	tip, right := p.alone-7, w-4
	k.box(tip+4, -15, right, -15, top)
	k.box(tip+6, -14, right, -13, in)

	// The couple, across from us, and the cups on that side.
	if p.man >= 0 {
		k.art(p.man, -27, figures, dinerMan...)
		k.box(54, -17, 55, -16, figures['c'])
		if her := q.sips(1, t); her {
			k.art(p.woman, -27, figures, dinerWoman[1]...)
		} else {
			k.art(p.woman, -27, figures, dinerWoman[0]...)
			k.box(p.cups[1], -17, p.cups[1]+1, -16, figures['c'])
		}
		if q.hot[1] > 0 {
			steam(k, p.cups[1], -18, t, q.hot[1], hexc(0xf1e8c4), hexc(0xddcd96))
		}
	}
	// The man in white.
	sx, doing, arm := q.server(p, t)
	if doing != dinerFills && doing != dinerPours && doing != dinerCarries {
		k.art(p.post+8, -19, figures, dinerPot...)
	}
	if doing == dinerBends {
		k.art(sx, -27, figures, dinerBent...)
	} else {
		k.art(sx, -30, figures, dinerUpright...)
	}
	white, skin := figures['w'], figures['f']
	switch doing {
	case dinerFills:
		k.box(sx+6, -21, sx+9, -20, figures['W'])
		k.art(sx+8, -19, figures, dinerPot...)
		k.box(sx+8, -19, sx+9, -19, skin)
	case dinerCarries:
		k.art(sx-4, -21, figures, dinerPot...)
		k.box(sx-2, -21, sx+1, -20, white)
		k.box(sx-2, -19, sx-1, -19, skin)
	case dinerPours:
		k.box(sx-2, -24, sx+1, -22, white)
		k.art(sx-6, -24, figures, dinerPotTilted...)
		k.box(sx-2, -24, sx-1, -24, skin)
	}
	// The near side.
	k.box(tip+2, -12, right, -11, top)
	k.box(tip, -14, tip+3, -12, top)
	k.box(tip, -11, tip+1, -11, lip)
	k.box(tip+2, -10, right, -10, lip)
	k.box(tip+2, -9, right, -8, front)
	for x := min(54, back); x <= right; x++ {
		k.p(x, -7, front)
	}
	if doing == dinerWipes { // with a cloth
		k.box(sx-2, -15, sx+1, -14, white)
		k.box(sx-4+2*arm, -13, sx-1+2*arm, -12, figures['W'])
	}
	// His cup, hers, a box of napkins, and the stools nobody's on.
	sip := q.sips(0, t)
	if !sip {
		k.box(p.cups[0], -14, p.cups[0]+1, -13, figures['c'])
	}
	if p.things {
		k.box(80, -15, 83, -13, hexc(0x9fb2ae))
		k.box(86, -14, 87, -13, figures['c'])
	}
	for _, x := range p.stools {
		k.box(x, -9, x+3, -8, figures['t'])
	}
	hot := q.hot[0]
	if p.man < 0 { // (every cup is his)
		hot = max(hot, q.hot[1])
	}
	if hot > 0 && !sip {
		steam(k, p.cups[0], -15, t, hot, hexc(0xbcd2d0), hexc(0x6c9297))
	}
	if doing == dinerPours { // the coffee itself
		r := q.round()
		if in := q.t - r.there; in > .25 && in < 1.7 {
			foot := -18
			if q.cup == 0 || p.man < 0 {
				foot = -15
			}
			for y := -22; y <= min(foot, -22+int(float64((in-.25)*40))); y++ {
				k.p(sx-6, y, figures['k'])
			}
		}
	}
	// And the man alone, his back to us.
	pose := 0
	if sip {
		pose = 1
	}
	k.art(p.alone, -21, figures, dinerAlone[pose]...)
	k.art(p.alone+1, -27, figures, dinerAloneHead...)
	// The bars of the near window.
	for _, x := range p.bars {
		for y := glass(x); y < sill(x); y++ {
			k.box(x, y, x+1, y, lit(x, y, base))
		}
	}

	// Its light on the pavement. The wall under the glass keeps the nearest strip dark; further out it's
	// all light, crossed by the shadows of the bars, which lean away from the middle.
	half := float64(float64(w) * .463)
	street.light(-.41*float64(w), 1.39*float64(w), min(18, r.deep), hexc(0xeaf7bd), hexc(0x3a7770), func(x, y, d float64) float64 {
		off := (x - mid) / (half * (1 + float64(.3*d)))
		off *= off
		lv := float64(float64(mbExp(float64(-off*off*1.1))*(1-float64(.9*d))) * clampF(.25+y/3.2, 0, 1) * (.78 + float64(.4*chrNoise2(float64(x*.13), float64(y*.45), 77))))
		for _, b := range p.bars {
			if m := float64(b + 1); math.Abs(x-m-float64((m-mid)*y/30)) < .9+float64(y*.05) {
				lv = float64(lv * .35)
			}
		}
		return lv + float64(float64(.5*q.beam(x-float64(.4*y), mid))*(1-d))
	})
}

// steam is a cup's, from its rim at (x, y) up, for left more seconds.
func steam(k nightArt, x, y int, t, left float64, near, far frgb) {
	for i := range 3 {
		u := wrapModF(float64(t*.42)+float64(float64(i)/3), 1)
		if u > min(1, left/4) {
			continue
		}
		c := near
		if u > .5 {
			c = far
		}
		rise := int(float64(u * 11))
		dx := iround(float64(1.1 * sinOf(float64(u*5)+float64(float64(i)*2.1)+float64(t*.5))))
		k.p(x+dx, y-rise, c)
		k.p(x+dx, y-rise-1, c)
	}
}
