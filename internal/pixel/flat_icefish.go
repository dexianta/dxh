package pixel

import "math"

// Ice fishing in fine blocks and dots, cut open at the ice. Above, the camp: a low snow house
// lit from inside, warm through its blocks and cold at its edges, the fisher on his box and the
// husky, each drawn by hand at this size. Below, the dark water: the line and its lure, char
// circling it, a school of small fry, the camp's light coming down through the ice; typing draws
// the fish in, and Enter's bite comes up through the hole. Every so often a narwhal goes by.
// It keeps the braille scene's clock (icefish.go).

var (
	campFisher = newSprite( // on his box, his back to the lantern
		".....ffff.......",
		"....opppff......",
		"...oppppfff.....",
		"...opppffsss....",
		"...opppffsks....",
		"...opppffssss...",
		"...oppppffss....",
		"....oddddff.....",
		"..ooppppppp.....",
		"..oopppppppp....",
		"..oopppdppppp...",
		"..ooppppddpppmm.",
		"..oopppppp.ddmm.",
		"..oodppppp......",
		"..ffffffffff....",
		"...uuuuuuuuuu...",
		".LBBBBBBuuuuu...",
		".LbbbbbbB.uuu...",
		".LbBBBBbB.uuu...",
		".LbbbbbbB.kkkk..",
	)
	campFisherPal = newPal("", 'f', 0xeadbbd, 'p', 0xb4603a, 'o', 0xf2a052, 'd', 0x71402f, 's', 0xe0a67c, 'k', 0x2a2226,
		'm', 0xd8c49c, 'u', 0x4a5676, 'B', 0x9a6a40, 'b', 0x6f4a30, 'L', 0xe0a45c)

	campDogSits = newSprite(
		".g.....g.",
		".gg...gg.",
		".gggGggG.",
		".wkgGgkw.",
		".wwwGwww.",
		"..wwkww..",
		"..gwwwG..",
		".ggwwwGG.",
		".ggwwwGG.",
		"gggwwwGGG",
		"ggwwwwwGG",
		".ww...ww.",
	)
	campDogStands = newSprite(
		"..........g.g..",
		".g........ggg..",
		"gw........gwkg.",
		"g.........gwwwk",
		"gg.......ggww..",
		".gggggggggww...",
		"..ggggggggww...",
		"..gggggggww....",
		"..ggwwwwwww....",
		"..gg.....gw....",
		"..gw.....gw....",
		"..ww.....ww....",
	)
	campDogWalks = newSprite(
		"..........g.g..",
		".g........ggg..",
		"gw........gwkg.",
		"g.........gwwwk",
		"gg.......ggww..",
		".gggggggggww...",
		"..ggggggggww...",
		"..gggggggww....",
		"..ggwwwwwww....",
		"..gg.....ggw...",
		".gw.w...gw..w..",
		".w...w..w...w..",
	)
	campDogPal = newPal("", 'g', 0x8b94a8, 'G', 0x667089, 'w', 0xf1ede4, 'k', 0x22242c)

	campSled = newSprite( // the sled, its load under a hide
		"......hhhhhh........",
		"....hhhhHHhhhh......",
		"...hhrhhhhhhrhh.....",
		"..hhhrhhhhhhrhhh...n",
		".nnnnnnnnnnnnnnnnnnn",
		"..n...n....n...n.n..",
		"nnnnnnnnnnnnnnnnn...",
	)
	campSledPal = newPal("", 'h', 0x6b5a52, 'H', 0x8d7866, 'r', 0xb08a5c, 'n', 0x8a6242)

	char = newSprite( // an Arctic char, heading right
		".........ggg........",
		"g.....gggggggggg....",
		"gg..gggwggwggwgggg..",
		".gggssssssssssssgkg.",
		"gg..ssosssossssssggg",
		"g....oooooooooooo...",
	)
	charPal = newPal("", 'g', 0x5f9a8c, 's', 0xcfdde4, 'w', 0xe8d9b8, 'o', 0xf07c54, 'k', 0x10181f)

	campLamp = newSprite(
		"..k..",
		".k.k.",
		".kkk.",
		"kyYyk",
		"kYYYk",
		"kyYyk",
		"kkkkk",
	)
	campLampPal = newPal("yY", 'k', 0x6a5a4c, 'y', 0xffbf58, 'Y', 0xfff2c0)
)

// stamp draws s as it is, in flat colours, the middle of its feet at (x, y).
func (f *flatArt) stamp(s *flatSprite, p *flatPal, x, y float64, flip bool) {
	x0, y0 := iround(x-float64(s.w)/2), iround(y)-s.h
	for j := 0; j < s.h; j++ {
		for i := 0; i < s.w; i++ {
			k := i
			if flip {
				k = s.w - 1 - i
			}
			if ch := s.at(k, j); ch != '.' {
				f.dot(x0+i, y0+j, p.c[ch])
			}
		}
	}
}

// snowHouse is the igloo on the line y, lit from inside: warm is how bright its lamp burns.
func (f *flatArt) snowHouse(x, y, r, dir, doorX, warm float64) {
	h := r * .78 // (a pixel is taller than it's wide: this is a low half circle)
	const courses = 5
	// Its blocks keep the night's blue; the lamp shows through the joins between them.
	cold := [5]frgb{hexc(0x36436a), hexc(0x44548a), hexc(0x5b629a), hexc(0x9a7296), hexc(0xe09a68)}
	seam := [5]frgb{hexc(0x27304c), hexc(0x5c5270), hexc(0xb0703f), hexc(0xf0a04a), hexc(0xffd07c)}
	glow := func(X, Y float64) float64 {
		return warm * (1.06 - math.Hypot((X-doorX+dir*r*.12)/(r*.98), (y-Y)/(h*1.05)))
	}
	step := func(v float64) int { return int(clampF(v*5, 0, 4)) }
	for Y := int(y - h); Y < int(y); Y++ {
		for X := int(x - r); X <= int(x+r); X++ {
			nx, ny := (float64(X)+.5-x)/r, math.Max(0, y-float64(Y)-.5)/h
			d := nx*nx + ny*ny
			if d >= 1 {
				continue
			}
			lat := (ny + .07*nx*nx) * courses * 1.04
			row := math.Floor(lat)
			wide := math.Sqrt(math.Max(.05, 1-ny*ny))
			lon := math.Asin(clampF(nx/wide, -1, 1))/math.Pi + .5 // 0..1 across the course
			n := [5]float64{10, 9, 8, 6, 3}[int(clampF(row, 0, 4))]
			at := lon*n + .5*math.Mod(row, 2)
			// Each block is one flat tone, by the light at its middle.
			mid := (math.Floor(at) + .5 - .5*math.Mod(row, 2)) / n
			bx := x + r*wide*math.Sin((clampF(mid, 0, 1)-.5)*math.Pi)
			v := glow(bx, y-(row+.5)/courses*h) + .07*(fireHash(int(row), int(at), 0x1CE)-.5)
			c := cold[step(v)]
			px := n / math.Pi / (r * wide * math.Max(.3, math.Cos((lon-.5)*math.Pi)))
			if row > 0 && lat-row < courses/h*1.04 || at-math.Floor(at) < px {
				c = seam[step(glow(float64(X)+.5, float64(Y)+.5)+.06)]
			}
			// The moon along the crown.
			if e := 1 - d; e < 2.6/r && dir*nx > -.35 && ny > .25 {
				c = hexc(0xb4c4e8)
			}
			f.dot(X, Y, c)
		}
	}
	// The doorway: an arch of blocks standing out in front, and the lamp behind it.
	const aw, ah, iw, ih = 11.5, 12.0, 7.0, 8.6
	for Y := int(y - ah); Y < int(y); Y++ {
		for X := int(doorX - aw); X <= int(doorX+aw); X++ {
			dx, dy := float64(X)+.5-doorX, math.Max(0, y-float64(Y)-.5)
			o, i := math.Hypot(dx/aw, dy/ah), math.Hypot(dx/iw, dy/ih)
			switch {
			case o >= 1:
			case i < 1:
				c := hexc(0xf0963e)
				if g := math.Hypot(dx/iw, (dy-1)/ih); g < .5*warm {
					c = hexc(0xfff0bc)
				} else if g < .8*warm {
					c = hexc(0xffc766)
				}
				f.dot(X, Y, c)
			default:
				c := hexc(0x6d7ca6)
				if o > .86 { // its lit outer edge
					c = hexc(0xa3b3da)
				} else if i < 1.18 {
					c = hexc(0xd9945a)
				}
				f.dot(X, Y, c)
			}
		}
	}
	// Snow drifted against its foot.
	for X := int(x - r - 6); X <= int(x+r+6); X++ {
		if math.Abs(float64(X)+.5-doorX) < iw {
			continue
		}
		u := (float64(X) + .5 - x) / (r + 6)
		top := iround(y - .6 - 4.5*math.Pow(math.Max(0, 1-u*u), .6)*clampF(1.7*flatNoise(float64(X)*.11, 0x1D3)-.3, 0, 1))
		near := math.Abs(float64(X)+.5-doorX) < iw+7
		for Y := top; Y < int(y); Y++ {
			c := hexc(0x5a6a94)
			if near {
				c = hexc(0xd9a878)
			}
			if Y == top {
				c = hexc(0x9fb0d6)
				if near {
					c = hexc(0xffd9a0)
				}
			}
			f.dot(X, Y, c)
		}
	}
}

// fishAt draws a char at (x, y), heading a (radians, 0 along the picture) and turned wide
// (1 side on, negative facing left, small as it comes about), in light l: 0 a dim shape in the
// deep, 1 in full colour.
func (f *flatArt) fishAt(x, y, a, wide, beat, gone, l float64) {
	if math.Abs(wide) < .5 {
		wide = math.Copysign(.5, wide)
	}
	sa, ca := math.Sin(a), math.Cos(a)
	for Y := int(y - 10); Y <= int(y+10); Y++ {
		for X := int(x - 13); X <= int(x+13); X++ {
			dx, dy := float64(X)+.5-x, (float64(Y)+.5-y)*4/3
			u, w := (dx*ca+dy*sa)/wide+float64(char.w)/2, (dy*ca-dx*sa)*.75+float64(char.h)/2
			if u < 5 { // its tail sweeps
				w += beat * (5 - u) * .22
			}
			ch := char.at(int(math.Floor(u)), int(math.Floor(w)))
			if ch == '.' || gone > 0 && bayer(X, Y) < gone {
				continue
			}
			f.dot(X, Y, hexc(0x24405a).mix(charPal.c[ch], .22+.78*clampF(l, 0, 1)))
		}
	}
}

// narwhal draws one passing in the deep, in dots alone, its middle at (x, y).
func (f *flatArt) narwhal(x, y, dir, T, env float64) {
	const long = 98.0
	spine := func(s float64) float64 { return 2.4 * math.Sin(T*1.5+s*4.2) * (1 - s) * (1 - s) } // s: 0 tail … 1 nose
	for i := 0; i < int(long); i++ {
		s := (float64(i) + .5) / long
		th := 7.4 * math.Pow(math.Min(1, s*1.6), 1.15)
		if s > .72 {
			t := (s - .72) / .28
			th *= math.Sqrt(math.Max(0, 1-t*t*.98))
		}
		for j := -14; j <= 14; j++ {
			w := float64(j) * .75
			if math.Abs(w) > th {
				continue
			}
			t := w / th // -1 back … 1 belly
			keep, c := .34, hexc(0x4f6a86)
			switch {
			case t < -.8 || th-math.Abs(w) < .8: // its outline
				keep, c = .92, hexc(0x6f8dab)
			case t > .3:
				keep, c = .5, hexc(0x86a0b8)
			case hash01(i/4*31+j/3, 0x4A1) < .3: // mottled
				keep = .08
			}
			if hash01(i*64+j, 0x4A2) < keep*env {
				f.mote(x+dir*(s-.5)*long, y+w+spine(s), c)
			}
		}
	}
	for i := 0.0; i < 11; i++ { // the flukes, and a flipper
		for _, k := range []float64{-1, 1} {
			f.mote(x-dir*(long*.5+i*.55-2), y+spine(0)+k*i*.5, hexc(0x6f8dab).mul(env))
		}
		f.mote(x+dir*(long*.24-i*.7), y+6.6+i*.45+spine(.7), hexc(0x5c7894).mul(env))
	}
	for i := 0.0; i < 34; i++ { // the tusk, a twist of light along it
		c := hexc(0x9fb2c2)
		if math.Mod(i, 5) < 2 {
			c = hexc(0xe6eef2)
		}
		f.mote(x+dir*(long*.5-1+i), y-1-i*.16+spine(1), c.mul(env))
	}
	f.dot(iround(x+dir*long*.4), iround(y-1), hexc(0xdce8ee).mul(env))
}

// veil is the aurora in dots: rays standing on a folded hem, green low down and violet above.
func (f *flatArt) veil(env, T, sky float64, salt uint32) {
	const row = fineH / 4.0
	for x := math.Floor(f.lo); x < f.hi; x++ {
		u := (x - f.lo) / f.w()
		p := x + T*.7
		fold := flatNoise(p*.011+T*.008, salt+30)
		ray := .35*flatNoise(p*.42, salt+31) + .4*flatNoise(p*.12-T*.05, salt+32) + .55*fold
		b := env * clampF(ray*1.7-.62, 0, 1) * math.Min(1, 7*u*(1-u))
		if b < .04 {
			continue
		}
		foot := f.top + sky*(.7-.16*u) + 7*math.Sin(p*.021+T*.02) + 3*math.Sin(p*.063-T*.05)
		high := sky * (.16 + .4*ray)
		col := hash01(int(math.Floor(p)), salt+33) // each column of dots is a ray of its own strength
		for y := foot; y > math.Max(f.top, foot-high); y -= row {
			t := (foot - y) / high
			v := .62 * b * math.Pow(1-t, 1.2)
			if t < .05 { // the hem
				v = b
			}
			if k := int(math.Floor(y / row)); v < .55*col+.4*bayer(k, int(math.Floor(p))) {
				continue
			}
			c := hexc(0x58c08a)
			if t > .3 {
				c = hexc(0x3b8f82)
			}
			if t > .55 {
				c = hexc(0x43688f)
			}
			if t > .75 {
				c = hexc(0x5a4c88)
			}
			f.mote(x, y, c.mul(.45+.55*clampF(v*1.6, 0, 1)))
		}
	}
}

const flatIceSalt = 0xF1A7D0

func drawFlatIcefish(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, opt HDOptions) {
	if f.h() < 44 || f.w() < 40 {
		return
	}
	v := iceLayout(&dotCanvas{w: f.c.w * 2, h: f.c.h * 2}, an, st)
	T, e, dir := iceTime(st), iceWindE(st), v.dir
	salt := st.mix(flatIceSalt)
	k := clampF(f.w()/150, .5, 1) // the camp closes up in a narrow space
	by := math.Round(f.bot - clampF(f.h()*.42, 20, 104))
	shove := clampF(57*k+24-f.w()/2, 0, 10) // room past the hole for a fish to land
	at := func(d float64) float64 { return math.Round(f.cx() + dir*(d*k-shove)) }
	r := 31 * k
	gx, doorX, lx, spot, fx, hx := at(-36), at(-20), at(9), at(21), at(38), at(57)
	warm := .92 + .16*flatNoise(T*3.1, salt+8)
	deep := f.bot - by // of water
	lureX, lureY := hx, by+10+math.Min(46, deep*.45)-3*iceJig(T, st)
	bite := st.bite // Enter's catch, in ticks (0: none)
	if bite > biteEnd {
		bite = 0
	}
	st.eventPos = st.bitePos // (it picks which fish, and how it flies)

	// The sky: stars, now and then one falling, the crescent, and on some nights the aurora.
	sky := by - f.top - 26
	for i := 0; i < int(f.w()*sky/900); i++ {
		c := hexc(0x59627c)
		if hash01(i, salt+1) > .8 {
			c = hexc(0xc8d2e8).mul(.75 + .25*math.Sin(T*1.7+float64(i)))
		}
		f.mote(f.lo+hash01(i, salt+2)*f.w(), f.top+hash01(i, salt+3)*sky, c)
	}
	if env := iceAuroraEnv(st, T); env > .02 {
		f.veil(env, T, sky, salt)
	}
	if n := math.Floor(T / 41); true {
		if a := (T - n*41 - 30*hash01(int(n), salt+4)) / .7; a > 0 && a < 1 {
			x, y := f.lo+f.w()*(.2+.6*hash01(int(n), salt+5))-dir*46*a, f.top+sky*(.1+.3*hash01(int(n), salt+6))+20*a
			f.streak(x+dir*18*(1-a), y-8*(1-a), x, y, hexc(0x8d9cc0))
			f.mote(x, y, hexc(0xffffff))
		}
	}
	mx, my, mr := f.cx()+dir*f.w()*.33, f.top+sky*.2, 6.0
	for y := int(my - mr); y <= int(my+mr); y++ {
		for x := int(mx - mr); x <= int(mx+mr); x++ {
			p, q := (float64(x)+.5-mx)/mr, (float64(y)+.5-my)/mr
			if a := math.Hypot(p+dir*.5, q+.1); p*p+q*q < 1 && a > .94 {
				c := hexc(0xf3edd6)
				if a < 1.08 {
					c = hexc(0xb9b9b4)
				}
				f.dot(x, y, c)
			}
		}
	}

	// The water. Its light: a pale shaft under the hole, and the camp's own, through the ice.
	shaft := func(x, y float64) float64 {
		d := (y - by - 4) / math.Min(74, deep)
		if d < 0 || d > 1 {
			return 0
		}
		return math.Pow(1-d, 1.2) * clampF(1.6*(1-math.Abs(x-hx)/(5+26*d)), 0, 1)
	}
	hearth := func(x, y float64) float64 { // in rays, fanning out from the door
		d := (y - by) / 40
		u := (x - doorX) / (17 + 20*d)
		ray := .55 + .9*flatNoise(u*4.2+T*.04, salt+68)*clampF(d*3, 0, 1) + .35*(1-clampF(d*3, 0, 1))
		lu, lv := (x-lx)/13, (y-by)/12
		return warm * math.Max(.78*math.Pow(math.Max(0, 1-d), 1.5)*math.Max(0, 1-u*u)*ray, .5*(1-math.Sqrt(lu*lu+lv*lv)))
	}
	if !opt.LightTheme {
		for y := by + 1.5; y < math.Min(f.bot, by+42); y += fineH / 4.0 {
			for x := math.Max(f.lo, math.Floor(doorX-40)); x < math.Min(f.hi, math.Max(doorX+40, lx+14)); x++ {
				l := hearth(x+.5, y)
				if l < .03 || .4*bayer(int(x), int(y/fineH*4))+.6*hash01(int(x)*512+int(y*4), salt+70) > l {
					continue
				}
				c := hexc(0x94663c)
				if l > .28 {
					c = hexc(0xd2934e)
				}
				if l > .5 {
					c = hexc(0xffc873)
				}
				f.mote(x, y, c)
			}
		}
	}
	for i := 0; i < int(math.Min(74, deep)*13); i++ {
		d := hash01(i, salt+50)
		x, y := hx+(hash01(i, salt+51)*2-1)*(5+26*d), by+4+d*math.Min(74, deep)
		if l := shaft(x, y); hash01(i, salt+52) < l*.62 && flatNoise(T*.5+float64(i)*3.7, salt+53) > .3 {
			f.mote(x, y, hexc(0x2f4a66).mix(hexc(0x9cc4e2), l))
		}
	}
	for i := 0; i < int(f.w()*deep/420); i++ { // specks drifting down
		y := by + 9 + wrapModF(hash01(i, salt+54)*(deep-10)+T*(.5+hash01(i, salt+55)), math.Max(1, deep-10))
		x := f.lo + wrapModF(hash01(i, salt+56)*f.w()+3*math.Sin(T*.3+float64(i)), f.w())
		f.mote(x, y, hexc(0x33475f))
	}

	// Something big, going by underneath.
	if n := math.Floor(T / 140); deep > 60 {
		if a := (T - n*140 - 18 - 40*hash01(int(n), salt+57)) / 46; a > 0 && a < 1 {
			way := 1.0
			if hash01(int(n), salt+58) < .5 {
				way = -1
			}
			f.narwhal(f.cx()+way*(a-.5)*(f.w()+170), by+deep*.74+2*math.Sin(T*.4), way, T, math.Min(1, 6*math.Min(a, 1-a)))
		}
	}

	// A school of small fry, dots that turn together and scatter at a bite.
	sx, sy := f.cx()-dir*f.w()*.12+f.w()*.24*math.Sin(T*.11+1), by+deep*(.42+.16*math.Sin(T*.17))
	burst := 0.0
	if u := (bite - biteDart*.7) / 16; u > 0 && u < 1 {
		burst = math.Sin(u*math.Pi) * 14
	}
	face := math.Copysign(1, math.Cos(T*.11+1))
	for i := 0; i < 22; i++ {
		a, d := hash01(i, salt+60)*2*math.Pi, math.Sqrt(hash01(i, salt+61))
		x := sx + (d*22+burst)*math.Cos(a) + 2*math.Sin(T*.9+float64(i))
		y := sy + (d*7+burst*.5)*math.Sin(a) + math.Sin(T*1.3+float64(i)*2)
		if y < by+10 || y > f.bot-2 {
			continue
		}
		c := hexc(0x4a6a86)
		if math.Sin(T*2.1+float64(i)*1.9) > .72 || math.Max(shaft(x, y), hearth(x, y)) > .3 { // a flank catches the light
			c = hexc(0xb9d2e2)
		}
		f.mote(x, y, c)
		f.mote(x-face, y, c)
		f.mote(x-2*face, y+.7*math.Sin(T*7+float64(i)), c.mul(.7))
	}

	// The lure, on its line.
	c := f.biteAt(st, bite, hx, by, lureX, lureY, dir)
	if c.endY > by+2 {
		f.streak(hx, by+4, c.endX, c.endY-3, hexc(0x66809c))
	}
	f.dot(iround(c.endX), iround(c.endY)-2, hexc(0xe4eef4))
	f.dot(iround(c.endX), iround(c.endY)-1, hexc(0xe4eef4))
	f.dot(iround(c.endX), iround(c.endY), hexc(0xe8553f))
	f.dot(iround(c.endX), iround(c.endY)+1, hexc(0xe8553f))
	if g := math.Mod(T, 2.3); g < .16 && bite == 0 {
		for _, d := range [4][2]float64{{-2, 0}, {2, 0}, {0, -4}, {0, 3}} {
			f.mote(lureX+d[0], lureY+d[1]-.5, hexc(0xffffff))
		}
	}

	// Char circling it: wide and slow in the dark at rest, in close while you type.
	const fishes = 4
	orbit := func(i int, T, e float64) (x, y, wide, a float64) {
		h := float64(i) / fishes
		a = T*(.23+.17*hash01(i, salt+62)) + 2*math.Pi*hash01(i, salt+69)
		if i%2 == 1 {
			a = -a
		}
		reach := math.Min((34+40*math.Mod(h*2+.3*hash01(i, salt+63), 1))*(1-.6*e), f.w()/2-12)
		mid := clampF(lureX, f.lo+reach+11, f.hi-reach-11) // all of the ring in sight
		x = mid + reach*math.Cos(a)
		y = clampF(lureY+(h-.35)*30*(1-.55*e)+3*math.Sin(T*.7+float64(i)*2), by+15, f.bot-6)
		wide = clampF(-12*math.Sin(a), -1, 1) // side on, but for the turn at each end
		if i%2 == 1 {
			wide = -wide
		}
		return
	}
	for pass := -1.0; pass <= 1; pass += 2 { // those behind the line, then those in front
		for i := 0; i < fishes; i++ {
			x, y, wide, a := orbit(i, T, e)
			if math.Copysign(1, math.Sin(a)) != pass {
				continue
			}
			beat := math.Sin(T*(4+4*e) + float64(i))
			l := math.Max(1-math.Abs(x-lureX)/46, hearth(x, y)*1.3) * (1 - .3*clampF((y-lureY)/40, 0, 1))
			if bite > 0 && i == int(st.bitePos)%fishes { // this one takes it
				switch back := (bite - biteLand) / biteBack; {
				case bite < biteDart: // off to the lure
					x0, _, _, _ := orbit(i, T-bite*.12, .5)
					c.side = math.Copysign(1, lureX-x0)
					u := bite / biteDart
					x, y = x+(lureX-c.side*9-x)*u*u, y+(lureY-y)*u*u
					wide += (c.side - wide) * math.Min(1, u*3)
					beat, l = math.Sin(bite*3), l+(.95-l)*u
				case back < 0:
					x0, _, _, _ := orbit(i, T-bite*.12, .5)
					c.side = math.Copysign(1, lureX-x0)
					continue // (on the line, below)
				default: // another swims in from the dark
					from := f.hi + 14
					if dir < 0 {
						from = f.lo - 14
					}
					u := math.Min(1, back)
					s := 1 - (1-u)*(1-u)
					wide += (math.Copysign(1, x-from) - wide) * clampF((1-u)*4, 0, 1)
					x = from + (x-from)*s
				}
			}
			f.fishAt(x, y, 0, wide, beat, 0, l)
		}
	}

	// The ice, cut through: its snow on top, a few dots of its thickness, a ragged underside.
	for x := math.Floor(f.lo); x < f.hi; x++ {
		if d := math.Abs(x + .5 - hx); d < 5 {
			continue
		}
		f.dot(int(x), int(by), hexc(0x8293bd))
		under := by + 6 + 2.4*flatNoise(x*.09, salt+64)
		if flatNoise(x*.21, salt+65) > .28 {
			f.mote(x, under, hexc(0x5b76a4))
		}
		for y := by + 1.5; y < under-.5; y += .75 {
			if hash01(int(x)*16+int(y*4), salt+66) < .13 {
				f.mote(x, y, hexc(0x4a608a))
			}
		}
	}
	for y := by; y < by+7; y++ { // the hole's cut sides, and the water standing in it
		f.dot(iround(hx-5), int(y), hexc(0x9db1dc))
		f.dot(iround(hx+4), int(y), hexc(0x9db1dc))
	}
	for x := -4.0; x < 4; x++ {
		c := hexc(0x2f5f80)
		if flatNoise(x*.5+T*1.1, salt+67) > .6 {
			c = hexc(0x6fa6c4)
		}
		f.dot(iround(hx+x), int(by)+2, c)
	}

	// The camp.
	if f.w() > 190 {
		f.stamp(&campSled, campSledPal, at(-84), by, dir < 0)
	}
	f.snowHouse(gx, by, r, dir, doorX, warm)
	for i := 0; i < 26; i++ { // a thread of warm air from the vent in its crown
		a := math.Mod(T*.16+hash01(i, salt+46), 1)
		if hash01(i, salt+47) > 1.1-a {
			continue
		}
		x := gx + 1.5*math.Sin(T*.5+a*5) + (hash01(i, salt+48)*2-1)*(1+3*a) + v.wind*a*(5+22*e)
		f.mote(x, by-r*.78-1-a*24, hexc(0xb9a48c).mix(hexc(0x3c4358), a))
	}
	if hv := iceHuskyVisit(st); hv.on { // the husky, out of the door, to sit by him, and home
		m, b := v.huskyMoment(hv), v.huskyBeats(hv)
		u := (m.x - v.ox) / (v.huskySpotX() - v.ox)
		s, flip := &campDogStands, dir < 0
		switch {
		case hv.t >= b.sitFrom+huskyDown*.5 && hv.t < b.upFrom+huskyDown*.5:
			if s = &campDogSits; bite > biteDart+biteLift && bite < biteLand+biteLie { // a fish! up on its feet
				s = &campDogStands
			}
		case hv.t < b.outEnd || hv.t >= b.back:
			if int(T*5)&1 == 0 {
				s = &campDogWalks
			}
			flip = (dir < 0) != (hv.t >= b.back)
		}
		if m.presence > .5 {
			f.stamp(s, campDogPal, doorX+(spot-doorX)*u, by, flip)
		}
	}
	f.stamp(&campLamp, campLampPal, lx, by, false)

	// Him: nodding off when it's quiet, leaning back when one's on the line.
	hood, seat := campFisher, campFisher
	const neck = 8
	hood.rows, hood.h = campFisher.rows[:neck], neck
	seat.rows, seat.h = campFisher.rows[neck:], campFisher.h-neck
	nx, ny := 0.0, 0.0
	switch {
	case bite > biteDart && bite < biteLand:
		nx = -dir
	case e < .08 && math.Mod(T, 17) > 13.5:
		nx, ny = dir, 1
	}
	f.stamp(&seat, campFisherPal, fx, by, dir < 0)
	f.stamp(&hood, campFisherPal, fx+nx, by-float64(seat.h)+ny, dir < 0)
	f.catch(st, bite, c, T, fx+dir*7, by-9, hx, by, lureX, dir)

	// His breath.
	n := math.Floor(T / iceBreathGap)
	if a := T - n*iceBreathGap - 1.5*hash01(int(n), st.mix(iceSalt+80)); a >= 0 && a <= iceBreathLen {
		u := a / iceBreathLen
		cx, cy := fx+dir*(8+3*a)+v.wind*a*(1+4*e), by-15-3.4*a
		for i := 0; i < 7-int(5*u); i++ {
			ox, oy := (2*hash01(i+int(n)*7, salt+12)-1)*(1.5+3*u), (2*hash01(i+int(n)*7, salt+13)-1)*(1+1.6*u)
			f.mote(cx+ox, cy+oy, hexc(0x9fb0c8).mix(hexc(0x55617a), u))
		}
	}

	// The snow in the air, driven flat as typing raises the wind; none of it under the ice.
	w, band := float64(f.c.w), f.h()+4
	wind, fall := (st.drift*iceWindIdle+st.typedPos*iceWindType)*.5*f.speed(), (st.drift*iceFallIdle+st.typedPos*iceFallType)*.5*f.speed()
	for i := 0; i < int(math.Min(700, w*band/75)); i++ {
		if hash01(i, salt+14) > .06+.5*e {
			continue
		}
		z := hash01(i, salt+15)
		sp := .6 + .8*z
		y := f.top - 2 + wrapModF(hash01(i, salt+16)*band+fall*sp, band)
		x := wrapModF(hash01(i, salt+17)*w+v.wind*wind*sp+.8*math.Sin(T*1.1*sp+6.28*z), w)
		if y >= by && x > f.lo-12 {
			continue
		}
		c := hexc(0x66718a)
		if z > .55 {
			c = hexc(0xb4c0d6)
		}
		if z > .86 {
			c = hexc(0xeef3ff)
		}
		if math.Hypot(x-lx, y-by) < 18 {
			c = hexc(0xffd890)
		}
		if l := e*4*sp - .6; l >= 1 {
			f.streak(x-v.wind*l, y-l*(.22-.12*e), x, y, c.mul(.72))
		}
		f.mote(x, y, c)
		if z > .93 {
			f.mote(x+1, y, c)
		}
	}
}

// Enter's catch, in ticks: the char darts to the lure, comes up the line, flies out through the
// hole and lies on the snow till it fades; by then another has swum in to take its place.
const (
	biteDart = 5.0
	biteLift = 4.5
	biteAir  = 7.5
	biteLie  = 10.0
	biteFade = 4.0
	biteBack = 18.0

	biteLand = biteDart + biteLift + biteAir
	biteEnd  = biteLand + biteBack
)

// iceBite is where the catch has got to.
type iceBite struct {
	endX, endY       float64 // the lure, at the end of the line
	x, y, a, wide    float64 // the fish on it (as fishAt)
	side, land, lift float64 // the way it faced at the bite; where it comes down; how far up the line
}

// biteAt is the catch at tick bite.
func (f *flatArt) biteAt(st ambientState, bite, hx, by, lureX, lureY, dir float64) iceBite {
	c := iceBite{endX: lureX, endY: lureY, side: 1, wide: dir}
	k := iceCatchOf(st)
	c.land = clampF(hx+dir*(12+k.far), f.lo+11, f.hi-11)
	head := func(up float64) (x, y float64) { return dir * 9 * math.Cos(up), -7 * math.Sin(up) }
	switch lie := bite - biteLand; {
	case bite <= biteDart:
	case bite < biteDart+biteLift:
		c.lift = (bite - biteDart) / biteLift
		c.endY += (by + 4 - lureY) * c.lift * c.lift
	case lie < 0:
		s := 1 + lie/biteAir
		h := 24 + k.h*.4
		c.x, c.y = hx+(c.land-hx)*s, by+11-14*s-4*h*s*(1-s)
		up := math.Atan2((14+4*h*(1-2*s))*4/3, math.Abs(c.land-hx))
		c.a = -dir * up
		if s > .5 { // it lands on the snow, not in it
			c.y = math.Min(c.y, by-3-6*math.Abs(math.Sin(up)))
		}
		mx, my := head(up)
		c.endX, c.endY = c.x+mx, c.y+my
	default:
		c.x, c.y = c.land, by-3
		if lie < 5 { // it flops
			c.y -= 4 * math.Abs(math.Sin(lie*1.5)) * (1 - lie/5)
			c.a = .4 * math.Sin(lie*3) * (1 - lie/5)
		}
		if lie < 1 {
			c.a += dir * 1.1 * (1 - lie)
		}
		c.y = math.Min(c.y, by-3-6*math.Abs(math.Sin(c.a)))
		mx, my := head(-dir * c.a)
		mx, my = c.x+mx, c.y+my
		switch { // the line comes free, swings back and sinks
		case lie < 1.5:
			c.endX, c.endY = mx, my
		case lie < 4.5:
			u := (lie - 1.5) / 3
			c.endX, c.endY = mx+(hx-mx)*u, my+(by-my)*u-7*math.Sin(u*math.Pi)
		default:
			c.endY = by + (lureY-by)*clampF((lie-4.5)/8, 0, 1)
		}
	}
	return c
}

// catch is his stick and line, jigging, and the fish while it's on the line or the snow.
func (f *flatArt) catch(st ambientState, bite float64, c iceBite, T, handX, handY, hx, by, lureX, dir float64) {
	tipX, tipY := hx, by-20-3*iceJig(T, st)
	line := hexc(0x8fa2bd)
	if r := bite - biteDart; r > 0 {
		bend := math.Min(1, r)
		if r -= biteLift; r > 0 {
			bend = math.Exp(-r/1.4) * math.Cos(r*1.6)
		}
		tipY += 6 * bend
		if bend > .5 {
			line = hexc(0xffffff)
		}
	}
	toX, toY := hx, by+1
	if c.endY < by { // out of the water
		toX, toY = c.endX, c.endY
	}
	lineTo(tipX, tipY, toX, toY, func(X, Y, _ int) { f.dot(X, Y, line) })
	midX, midY := (handX+tipX)/2, (handY+tipY)/2-1.5 // it has a bow to it
	lineTo(handX, handY, midX, midY, func(X, Y, _ int) { f.dot(X, Y, hexc(0xc08a52)) })
	lineTo(midX, midY, tipX, tipY, func(X, Y, _ int) { f.dot(X, Y, hexc(0xe0b070)) })

	switch air, lie := bite-biteDart-biteLift, bite-biteLand; {
	case bite <= biteDart || lie > biteLie+biteFade:
	case air < 0: // up the line, turning over to the side it will fly
		up := math.Pi / 2 * smoothstep(0, .35, c.lift)
		wide := c.side + (dir-c.side)*clampF((c.lift-.5)/.4, 0, 1)
		x, y := c.endX-c.side*9*math.Cos(up), c.endY+7*math.Sin(up)
		f.fishAt(x, y, -math.Copysign(up, wide), wide, math.Sin(bite*4), 0, .95)
		for i := 0; i < 16; i++ { // bubbles
			b := hash01(i, 0x1CE8)
			f.mote(lureX+(hash01(i, 0x1CE9)*2-1)*5, y+8+b*14*(1+c.lift), hexc(0xa9cce0))
		}
	default:
		f.fishAt(c.x, c.y, c.a, dir, math.Sin(bite*3.5), clampF((lie-biteLie)/biteFade, 0, 1), 1)
		if s := air / 5; s < 1 { // the splash
			for i := 0; i < 30; i++ {
				dx := (hash01(i, 0x1CE4)*2 - 1) * 9
				up := (40*s - 46*s*s) * (.4 + .6*hash01(i, 0x1CE5)) * (1 - math.Abs(dx)/16)
				if up > 0 {
					f.mote(hx+dx*(.5+1.1*s), by-up, hexc(0xd4ecff))
				}
			}
		}
		if g := 1 - math.Abs(lie/biteAir+.5)/.12; g > 0 { // it glints at the top
			for d := 1.0; d <= 1+4*g; d++ {
				for _, w := range [4][2]float64{{d, 0}, {-d, 0}, {0, d}, {0, -d}} {
					f.mote(c.x+w[0]*1.5, c.y-2+w[1], hexc(0xffffff))
				}
			}
		}
		if lie > 0 && lie < 2.5 { // snow thrown up as it lands
			for i := 0.0; i < 9; i++ {
				f.mote(c.land+(i-4)*(1.4+1.2*lie), by-1-5*math.Sin(i/8*math.Pi)*(1-lie/2.5), hexc(0xf4f9ff))
			}
		}
	}
}
