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
	k, r := flatNight(mo, f, an, st, true, dinerFit)
	mo.diner.paint(k, r, st)
}

var (
	dinerPal = nightPal{'h': hexc(0x66758c), 'b': hexc(0x2f384e), 's': hexc(0x25324f), 'S': hexc(0x1a2338), 'l': hexc(0x4c6796), 'f': hexc(0xf2c49a), 'F': hexc(0xc88c6a),
		'r': hexc(0xe0503f), 'R': hexc(0xa8333a), 'o': hexc(0xe07b3c), 'O': hexc(0xb4562c), 'w': hexc(0xffffff), 'W': hexc(0x9fb2aa), 'c': hexc(0xfdfdf4), 'm': hexc(0xaabab4), 'd': hexc(0x6c8385), 'D': hexc(0x6c8385),
		't': hexc(0xcf9f72), 'H': hexc(0xf4f8f0), 'k': hexc(0x8a5a3a)}
	// dinerDotPal has lighter suits: in dots, what's dark is left out.
	dinerDotPal = nightPal{}
)

// dinerCast is the people, and what's in their reach, in one of two sizes. All of them are drawn up
// from the counter, so where they go follows from how high they are.
type dinerCast struct {
	man          []string
	woman, alone [2][]string // (drinking, in the second)
	head         []string    // of the man on his own, from behind
	headAt       int
	bent, stands []string // the man in white
	urn, pot     []string
	reach        int // how far to the right of a cup he stands to fill it
	pots         int // and from his place to where the pot is
	stool        int // how wide one is
	// arms are his, and what he holds: his left shoulder is at x, the far edge of the counter at y.
	arms func(k nightArt, pal nightPal, x, y, doing, wipe int)
}

var dinerBig = dinerCast{
	man: []string{"..hhhh..", "..bbbb..", ".hhhhhh.", "..Ffff..", "..Ffff..", "..Ffff..", "..ssss..", ".ssssll.", "sssssssl", "ssssssll", "ssssssll", "ssssssff"},
	woman: [2][]string{
		{"..oooo..", ".oooooo.", ".oooooo.", ".ooffoo.", ".ooffoo.", ".ooffoo.", "..rrrr..", ".rrrrrr.", "rrrrrrrr", "rrrrrrrR", "rrrrrrRR", "ffrrrrff"},
		{"..oooo..", ".oooooo.", ".oooooo.", ".ooffoo.", ".oofccf.", ".oofccf.", "..rrrrff", ".rrrrrrr", "rrrrrrrr", "rrrrrrrR", "rrrrrrRR", "ffrrrrRR"},
	},
	alone: [2][]string{
		{"..ssssll..", ".sssssssl.", "sssssssssl", "sssssssssl", "sssssssssl", "sssssssssl", "sSsssssssl", "sSsssssSsl", "sSsssssSsl", ".Ssssssss.", "..ssssss..", "..ssssss..", "..ssssss..", ".tttttttt."},
		{"..ssssllss", ".sssssssss", "ssssssssssll", "ssssssssssll", "ssssssssssll", "ssssssssssll", "sSssssssss", "sSssssssss", "sSssssssss", ".Ssssssss.", "..ssssss..", "..ssssss..", "..ssssss..", ".tttttttt."},
	},
	head: []string{"..hhhh..", "..bbbb..", ".hhhhhh.", "..FFFf..", "..FFFf..", "..FFFf.."}, headAt: 1,
	bent:   []string{"..wwww....", "..wwww....", "..WWWW....", "..ffff....", "..ffff....", "..ffff....", "..wwwwWW..", ".wwwwwWW..", "wwwwwwWWW.", "wwwwwwWWW.", "fwwwwwWWW.", "ffwwwwWWW.", "..wwwwWWW.", "..wwwwWWW.", "..wwwwWWW."},
	stands: []string{"..wwww..", "..wwww..", "..WWWW..", "..ffff..", "..ffff..", "..ffff..", "..wwWW..", "wwwwwwWW", "wwwwwwWW", "wWwwwwWW", "wWwwwwWW", "wWwwwwWW", "wWwwwwWW", "wWwwwwWW", "ffwwwwWW", "..wwwwWW", "..wwwwWW", "..wwwwWW"},
	urn:    []string{"..dd..", ".mmmm.", "mmmmmm", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "HHmmdd", "mmmmdd", ".m..d.", ".m..d."},
	pot:    []string{".dd.", "HHmd", "HHmd", "HHmd"},
	reach:  6, pots: 8, stool: 4,
	arms: func(k nightArt, pal nightPal, x, y, doing, wipe int) {
		white, shade, skin := pal['w'], pal['W'], pal['f']
		switch doing {
		case dinerFills:
			k.box(x+6, y-6, x+9, y-5, shade)
			k.art(x+8, y-4, pal, ".dd.", "HHmd", "HHmd", "HHmd")
			k.box(x+8, y-4, x+9, y-4, skin)
		case dinerCarries:
			k.art(x-4, y-6, pal, ".dd.", "HHmd", "HHmd", "HHmd")
			k.box(x-2, y-6, x+1, y-5, white)
			k.box(x-2, y-4, x-1, y-4, skin)
		case dinerPours:
			k.box(x-2, y-9, x+1, y-7, white)
			k.art(x-6, y-9, pal, "..dd", "HHmm", ".HHm", "..HH")
			k.box(x-2, y-9, x-1, y-9, skin)
		case dinerWipes: // with a cloth
			k.box(x-2, y, x+1, y+1, white)
			k.box(x-4+2*wipe, y+2, x-1+2*wipe, y+3, shade)
		}
	},
}

// dinerTiny is for smaller windows, where the painting's proportions leave a head hardly more than a
// terminal cell.
var dinerTiny = dinerCast{
	man: []string{"..hh..", "..bb..", ".hhhhh", "..Fff.", "..Fff.", "..Fff.", ".sssl.", "ssssll", "ssssll"},
	woman: [2][]string{
		{"..oo..", ".oooo.", ".oooo.", ".offo.", ".offo.", ".offo.", ".rrrR.", "rrrrRR", "rrrrRR"},
		{"..oo..", ".oooo.", ".oooo.", ".offo.", ".offcc", ".offcc", ".rrrrr", "rrrrrr", "rrrrrr"},
	},
	alone: [2][]string{
		{".ssssl", "sssssl", "sssssl", "sSsssl", "sSsssl", "sSsssl", "sSssss", "sSssss", "sSssss", "tttttt", "tttttt"},
		{".sssssll", "ssssssll", "ssssssll", "sSssss", "sSssss", "sSssss", "sSssss", "sSssss", "sSssss", "tttttt", "tttttt"},
	},
	head:   []string{"..hh..", "..bb..", ".hhhhh", "..FFf.", "..FFf.", "..FFf."},
	bent:   []string{"www...", "www...", "www...", "fff...", "fff...", "fff...", "wwwwWW", "wwwwWW", "wwwwWW", "wwwwWW", "wwwwWW", "wwwwWW"},
	stands: []string{"..www.", "..www.", "..www.", "..fff.", "..fff.", "..fff.", ".wwwW.", "wwwwWW", "wwwwWW", "wWwwWW", "wWwwWW", "wWwwWW", "wWwwWW", "wWwwWW", "wWwwWW"},
	urn:    []string{".dd.", "mmmm", "mmmm", "mmmm", "HmmD", "HmmD", "HmmD", "HmmD", "HmmD", "HmmD", "mmDD", "mmDD", "mmDD"},
	pot:    []string{"Hd", "Hd", "Hd"},
	reach:  4, pots: 6, stool: 2,
	arms: func(k nightArt, pal nightPal, x, y, doing, wipe int) {
		white, shade := pal['w'], pal['W']
		switch doing {
		case dinerFills:
			k.box(x+6, y-5, x+7, y-4, shade)
			k.art(x+6, y-3, pal, "Hd", "Hd", "Hd")
		case dinerCarries:
			k.box(x-2, y-5, x-1, y-4, white)
			k.art(x-2, y-3, pal, "md", "md", "md")
		case dinerPours:
			k.box(x-2, y-7, x-1, y-5, white)
			k.art(x-4, y-9, pal, ".m", "mm", "m.")
		case dinerWipes:
			k.box(x-2, y+1, x-1, y+2, white)
			k.box(x-4+2*wipe, y+3, x-3+2*wipe, y+4, shade)
		}
	},
}

func init() {
	for b, c := range dinerPal {
		dinerDotPal[b] = c
	}
	for b, c := range map[byte]uint32{'s': 0x4c6796, 'S': 0x35456a, 'l': 0x8fb0da, 'b': 0x4c6796, 'h': 0x9aa6b4} {
		dinerDotPal[b] = hexc(c)
	}
}

// dinerFront is the front of the building: how high each of its edges is at x, from the left end, in
// pixels over the street (so less than 0). Each step is on the edge of a terminal cell.
type dinerFront struct {
	roof, sign, glass, sill, foot func(x int) int
	ceiling, lit                  int // how low the ceiling comes, and where you can see it from
	frame                         int // how wide the right-hand end is
	inside                        int // where you can see the floor from
	bend, mullion                 int // more light on the glass where it bends, 0 for none, and a bar
	counter                       int // its far edge
	doorTop, doorW                int
	cast                          *dinerCast
}

// stepAt is the i'th of steps, the last one for good.
func stepAt(i int, steps ...int) int { return steps[min(i, len(steps)-1)] }

// dinerHigh has the proportions of the painting. Its walls are some four times as high as the people
// at the counter, and its near edge comes towards us: the pavement lies lower the further right.
var dinerHigh = dinerFront{
	roof: func(x int) int {
		if x < 6 {
			return dinerHighSign(x)
		}
		return -64 - x/14
	},
	sign:    dinerHighSign,
	glass:   func(x int) int { return -49 - x/26 + stepAt(x/2, 5, 3, 2, 1, 1, 0)/2 },
	sill:    func(x int) int { return -8 + x/22 - stepAt(x/2, 4, 3, 3, 2, 2, 2, 1, 1, 1, 1, 0) },
	foot:    func(x int) int { return 4 + x/22 - stepAt(x/2, 9, 7, 6, 5, 4, 3, 3, 2, 2, 1, 1, 0) },
	ceiling: -45, lit: 15, frame: 4, inside: 15, bend: 6, mullion: 18, counter: -15, doorTop: -39, doorW: 10, cast: &dinerBig,
}

func dinerHighSign(x int) int { return -57 - max(0, x-2)/16 + stepAt(x/2, 5, 3, 2, 1, 1, 0)/2 }

// dinerLow is the same place, smaller, for when there isn't the height.
var dinerLow = dinerFront{
	roof: func(x int) int {
		if x < 4 {
			return dinerLowSign(x)
		}
		return -44 - x/14
	},
	sign:    dinerLowSign,
	glass:   func(x int) int { return -35 - x/26 + stepAt(x/2, 2, 1, 0) },
	sill:    func(x int) int { return -5 + x/40 - stepAt(x/2, 3, 2, 2, 1, 1, 0) },
	foot:    func(x int) int { return 1 + x/40 - stepAt(x/2, 4, 3, 3, 2, 1, 1, 0) },
	ceiling: -30, lit: 11, frame: 2, inside: 11, mullion: 12, counter: -12, doorTop: -27, doorW: 6, cast: &dinerTiny,
}

func dinerLowSign(x int) int { return -40 - max(0, x-2)/18 + stepAt(x/2, 2, 1, 0) }

// paint is the diner. q is what's going on in it.
func (q *dinerNight) paint(k nightArt, r nightRoom, st ambientState) {
	p := dinerOf(r.w)
	k.x += p.at
	street := k
	k.y -= 3
	t, g := vendTime(st), p.front
	cast, far := g.cast, g.counter
	w, back, mid := p.w, p.back, float64(float64(p.w)*.46)
	wide := math.Max(1, float64(w)/108)
	// What a passing car's headlights throw at x.
	beam := func(x float64) float64 { return q.beam(mid+float64((x-mid)/wide), mid) }

	board, cornice, base := hexc(0x472a28), hexc(0x1d4145), hexc(0x14302f)
	ledge, ledgeLo := hexc(0x5fa086), hexc(0x43806f)
	lemon, wall, wallLo, post := hexc(0xfbf4c4), hexc(0xf9e99e), hexc(0xeed886), hexc(0xc9b268)
	pane, bar := hexc(0x123340), hexc(0x2c5d60)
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
		v := beam(float64(x/2*2 + 1 - int(math.Floor(float64(y)/3))))
		up := 0.0
		switch {
		case v > .8:
			up = .8
		case v > .5:
			up = .52
		case v > .22:
			up = .25
		}
		gain := .8 - float64(.5*clampF((c[1]-60)/120, 0, 1)) // what's light already gains less
		for i, warm := range [3]float64{26, 20, 8} {
			c[i] = min(255, c[i]+float64(up*(float64(c[i]*gain)+warm)))
		}
		return c
	}

	for x := range w {
		for y := g.roof(x); y <= g.foot(x); y++ {
			var c frgb
			dark := true // it has no light of its own
			switch {
			case y < g.sign(x):
				c = board
			case y < g.glass(x):
				c = cornice
			case y > g.sill(x)+2:
				c = base
			case y >= g.sill(x):
				c = ledge
				if x < 12 {
					c = ledgeLo
				}
			case x >= w-g.frame:
				c = cornice
			case y < g.ceiling && x >= g.lit:
				c, dark = lemon, false
			case x >= back:
				c, dark = wall, false
				if y >= far-3 {
					c = wallLo
				}
			case x >= back-p.post:
				c, dark = post, false
			case y >= far-3 && y < far && x > g.inside: // the far sill
				c = bar
			case y >= far && x > g.inside: // the floor, under that light
				c, dark = floor, false
				if y >= far+3 {
					c = floorLo
				}
			default: // the far windows, and the dark street beyond
				c = pane
			}
			if dark {
				c = lit(x, y, c)
			}
			k.p(x, y, c)
		}
	}
	// The glass where it bends, catching the light.
	for _, e := range [][2]int{{2, 0x4d918b}, {g.bend, 0x2c646a}, {g.mullion, 0x3c7f78}} {
		for y := g.glass(e[0]); e[0] > 0 && y < g.sill(e[0]); y++ {
			k.box(e[0], y, e[0]+1, y, lit(e[0], y, hexc(uint32(e[1]))))
		}
	}
	// Along the back wall: the urns, and the kitchen door.
	if p.door >= 0 {
		in := g.doorW * 2 / 5
		k.box(p.door, g.doorTop, p.door+g.doorW-1, far+2, hexc(0xd08044))
		k.box(p.door, g.doorTop, p.door+1, far+2, hexc(0xa65f35))
		k.box(p.door+in, g.doorTop+in*3/2, p.door+g.doorW-3, g.doorTop+in*3/2+2, hexc(0x5b382e))
	}
	for _, x := range p.urns {
		k.art(x, far-len(cast.urn), figures, cast.urn...)
	}
	// The counter goes round him in a wedge: the far side, the gap he works in, the near side.
	top, lip, in, front := hexc(0xd98d60), hexc(0x9a4f38), hexc(0x3e1f24), hexc(0x5d2c2b)
	tip, right := p.tip, w-g.frame-1
	k.box(tip+4, far, right, far, top)
	k.box(tip+6, far+1, right, far+2, in)

	// The couple, across from us, and the cups on that side.
	cup := figures['c']
	if p.man >= 0 {
		k.art(p.man, far-len(cast.man), figures, cast.man...)
		if p.his >= 0 {
			k.box(p.his, far-2, p.his+1, far-1, cup)
		}
		her := 0
		if q.sips(1, t) {
			her = 1
		} else {
			k.box(p.cups[1], far-2, p.cups[1]+1, far-1, cup)
		}
		k.art(p.woman, far-len(cast.woman[her]), figures, cast.woman[her]...)
		if q.hot[1] > 0 {
			steam(k, p.cups[1], far-3, t, q.hot[1], hexc(0xf1e8c4), hexc(0xddcd96))
		}
	}
	// The man in white.
	sx, doing, arm := q.server(p, t)
	if doing != dinerFills && doing != dinerPours && doing != dinerCarries {
		k.art(p.stand+cast.pots, far-len(cast.pot), figures, cast.pot...)
	}
	him := cast.stands
	if doing == dinerBends {
		him = cast.bent
	}
	k.art(sx, far+3-len(him), figures, him...)
	if doing != dinerWipes {
		cast.arms(k, figures, sx, far, doing, arm)
	}
	// The near side.
	k.box(tip+2, far+3, right, far+4, top)
	k.box(tip, far+1, tip+3, far+3, top)
	k.box(tip, far+4, tip+1, far+4, lip)
	k.box(tip+2, far+5, right, far+5, lip)
	for x := tip + 2; x <= right; x++ {
		for y := far + 6; y < g.sill(x); y++ {
			k.p(x, y, front)
		}
	}
	if doing == dinerWipes {
		cast.arms(k, figures, sx, far, doing, arm)
	}
	// His cup, a box of napkins and a spare cup, and the stools nobody's on.
	sip := q.sips(0, t)
	if !sip {
		k.box(p.cups[0], far+1, p.cups[0]+1, far+2, cup)
	}
	if p.napkins >= 0 {
		k.box(p.napkins, far, p.napkins+3, far+2, hexc(0x9fb2ae))
		k.box(p.spare, far+1, p.spare+1, far+2, cup)
	}
	for _, x := range p.stools {
		k.box(x, far+6, x+cast.stool-1, far+7, figures['t'])
	}
	hot := q.hot[0]
	if p.man < 0 { // (every cup is his)
		hot = max(hot, q.hot[1])
	}
	if hot > 0 && !sip {
		steam(k, p.cups[0], far, t, hot, hexc(0xbcd2d0), hexc(0x6c9297))
	}
	if doing == dinerPours { // the coffee itself
		r := q.round()
		if in := q.t - r.there; in > .25 && in < 1.7 {
			foot := far - 3
			if q.cup == 0 || p.man < 0 {
				foot = far
			}
			for y := far - 7; y <= min(foot, far-7+int(float64((in-.25)*40))); y++ {
				k.p(sx-cast.reach, y, figures['k'])
			}
		}
	}
	// And the man alone, his back to us.
	pose := 0
	if sip {
		pose = 1
	}
	seat := far + 8 - len(cast.alone[pose])
	k.art(p.alone, seat, figures, cast.alone[pose]...)
	k.art(p.alone+cast.headAt, seat-len(cast.head), figures, cast.head...)
	// The bars of the near window.
	for _, x := range p.bars {
		for y := g.glass(x); y < g.sill(x); y++ {
			k.box(x, y, x+1, y, lit(x, y, base))
		}
	}

	// Its light on the pavement. The wall under the glass keeps the nearest strip dark; further out it's
	// all light. It goes round the corner too, as far as the kerb, and is lost to the left.
	near, dim := hexc(0xeaf7bd), hexc(0x3a7770)
	end := float64(float64(p.at) * .6)
	street.light(-end, float64(w)+16, -9, r.deep, near, dim, func(x, y, d float64) float64 {
		under := 0.0 // how far out of the wall's shadow
		if x < 0 {
			u := x / 44
			under = y + 9 - float64(9*u*u)
		} else {
			under = (y - 1 - float64(g.foot(int(x))-3)) / 4
		}
		if under <= 0 {
			return 0
		}
		off := (x - float64(float64(w)*.36)) / (float64(w) * .625)
		off *= off
		lv := float64(mbExp(float64(-off*off*.9)) * (1 - float64(.8*clampF(d, 0, 1))))
		lv *= float64(min(1, under) * (.78 + float64(.4*chrNoise2(float64(x*.13), float64(y*.45), 77))))
		lv += float64(float64(.5*beam(x-float64(.4*y))) * float64((1-clampF(d, 0, 1))*min(1, under)))
		return float64(lv * clampF((x+end)/(end+26), 0, 1))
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
