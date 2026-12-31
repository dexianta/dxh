package pixel

import "math"

// The ice fishing camp in fine blocks and dots: a low snow house lit from inside, warm through
// its blocks and cold at its edges, the one bright thing in a big night. Everybody stands on
// one line of snow, and is drawn by hand at this size.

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

	campLamp = newSprite(
		"..k..",
		".k.k.",
		".kkk.",
		"kyYyk",
		"kYYYk",
		"kyYyk",
		"kkkkk",
	)
	campHole = newSprite(
		".....wwwwwwwwww.....",
		"..wwwwwwwwwwwwwwww..",
		"llwwwwwwwwwwwwwwwwll",
		"..llwwwwwwwwwwwwll..",
		".....llllllllll.....",
	)
	campHolePal = newPal("", 'w', 0x0c1826, 'l', 0xb4c6ea)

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
	const courses = 4
	cold := [5]frgb{hexc(0x3a4768), hexc(0x50608a), hexc(0x8b7f8e), hexc(0xcf9b68), hexc(0xf4c27a)}
	seam := [5]frgb{hexc(0x2a3450), hexc(0x394668), hexc(0x665f74), hexc(0xa07150), hexc(0xcc8f50)}
	glow := func(X, Y float64) float64 {
		return warm * (1.06 - math.Hypot((X-doorX+dir*r*.22)/(r*1.02), (y-Y)/(h*1.0)))
	}
	step := func(v float64) int { return int(clampF(v*5, 0, 4)) }
	for Y := int(y - h); Y < int(y)+2; Y++ {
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
			n := [4]float64{7, 6, 5, 3}[int(clampF(row, 0, 3))]
			at := lon*n + .5*math.Mod(row, 2)
			// Each block is one flat tone, by the light at its middle.
			mid := (math.Floor(at) + .5 - .5*math.Mod(row, 2)) / n
			bx := x + r*wide*math.Sin((clampF(mid, 0, 1)-.5)*math.Pi)
			v := glow(bx, y-(row+.5)/courses*h) + .07*(fireHash(int(row), int(at), 0x1CE)-.5)
			c := cold[step(v)]
			px := n / math.Pi / (r * wide * math.Max(.3, math.Cos((lon-.5)*math.Pi)))
			if row > 0 && lat-row < courses/h*1.04 || at-math.Floor(at) < px {
				c = seam[step(v)]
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
	for Y := int(y - ah); Y < int(y)+2; Y++ {
		for X := int(doorX - aw); X <= int(doorX+aw); X++ {
			dx, dy := float64(X)+.5-doorX, math.Max(0, y+1-float64(Y))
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
		top := iround(y + 1.4 - 5.5*math.Pow(math.Max(0, 1-u*u), .6)*clampF(1.7*flatNoise(float64(X)*.11, 0x1D3)-.3, 0, 1))
		near := math.Abs(float64(X)+.5-doorX) < iw+7
		for Y := top; Y < int(y)+2; Y++ {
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

// iceCamp draws the camp standing on the snow line by, k times its full width.
func (f *flatArt) iceCamp(v iceView, st ambientState, T, e, by, k, warm float64, light bool, salt uint32) {
	dir := v.dir
	at := func(d float64) float64 { return math.Round(f.cx() + dir*d*k) }
	r := 31 * k
	gx, doorX, lx, spot, fx, hx := at(-36), at(-20), at(8), at(20), at(37), at(60)
	hy := by + 5

	// The snow: its line, broken here and there, and a few grains of it nearer us.
	for x := f.lo; x < f.hi; x++ {
		if flatNoise(x*.06, salt+40) > .34 {
			f.mote(x, by+1.2*flatNoise(x*.03, salt+41), hexc(0x5f6d8e))
		}
	}
	for i := 0; i < int(f.w()*.5); i++ {
		u, y := hash01(i, salt+42), hash01(i, salt+43)
		c := hexc(0x3f4a64)
		if hash01(i, salt+44) > .8 {
			c = hexc(0x7e8cae)
		}
		f.mote(f.lo+u*f.w(), by+3+y*y*(f.bot-by-4), c)
	}
	if !light {
		f.spill(doorX-46, by+1, lx+24, f.bot, func(x, y float64) float64 {
			d := (y - by - 1) / 13 // out from the doorstep
			u := math.Abs(x-doorX-dir*4*d) / (7 + 13*d)
			lu, lv := (x-lx)/13, (y-by-1)/5.5
			return math.Max((1-d)*clampF(2.2*(1-u), 0, 1)*warm, .7*warm*(1-math.Sqrt(lu*lu+lv*lv)))
		})
	}

	// The hole, flat in the ice: dark water, its near lip catching the light.
	f.stamp(&campHole, campHolePal, hx, hy+3, false)
	for x := -6.0; x <= 6; x++ {
		if flatNoise(x*.4+T*.9, salt+45) > .62 {
			f.dot(iround(hx+x), iround(hy), hexc(0x2b5570))
		}
	}

	f.snowHouse(gx, by, r, dir, doorX, warm)
	// A thread of warm air from the vent in its crown.
	for i := 0; i < 26; i++ {
		a := math.Mod(T*.16+hash01(i, salt+46), 1)
		if hash01(i, salt+47) > 1.1-a {
			continue
		}
		x := gx + (1.5*math.Sin(T*.5+a*5) + (hash01(i, salt+48)*2-1)*(1+3*a)) + v.wind*a*(5+22*e)
		f.mote(x, by-r*.78-1-a*24, hexc(0xb9a48c).mix(hexc(0x3c4358), a))
	}

	// The husky: out of the door, to sit beside him, and home again.
	if hv := iceHuskyVisit(st); hv.on {
		m, b := v.huskyMoment(hv), v.huskyBeats(hv)
		u := (m.x - v.ox) / (v.huskySpotX() - v.ox)
		s, bob, flip := &campDogStands, 0.0, dir < 0
		switch {
		case hv.t >= b.sitFrom+huskyDown*.5 && hv.t < b.upFrom+huskyDown*.5:
			s = &campDogSits
		case hv.t < b.outEnd || hv.t >= b.back:
			if int(T*5)&1 == 0 {
				s = &campDogWalks
			}
			flip = (dir < 0) != (hv.t >= b.back)
		}
		if m.presence > .5 {
			f.stamp(s, campDogPal, doorX+(spot-doorX)*u, by+2+bob, flip)
		}
	}
	f.stamp(&campLamp, campLampPal, lx, by+2, false)
	f.stamp(&campFisher, campFisherPal, fx, by+2, dir < 0)
	f.iceLine(st, T, e, fx+dir*7, by-7, by, hx, hy-1, .8, dir)
}
