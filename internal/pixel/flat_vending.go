package pixel

import "math"

// /pixel vending as a mixed scene: a small, cozy red Japanese drinks machine alight on a quiet
// night street, drawn as flat 2×3 pixel art with 3D light from its own display case, plus a
// petite companion recycling bin where there's room. Weather (rain, snow, or cherry blossom,
// cycling once a day), stars, and the warm street light spill / wet reflection are delicate
// braille dots so nothing ever draws a dark rectangle over the terminal background.
//
// Typing thickens the weather. Enter runs a chase light along the COLD/HOT price rails, flashes
// the chosen drink, and drops a tiny bottle or can into the lit pickup tray.

type flatDrink struct {
	cap, hi, label, body frgb
}

var (
	flatDrinks = [...]flatDrink{
		{hexc(0xff6b6b), hexc(0xf08c84), hexc(0xe63946), hexc(0x8a3d34)}, // cola
		{hexc(0xf4f7fb), hexc(0xa9e08d), hexc(0x3cab5e), hexc(0x287846)}, // matcha tea
		{hexc(0xdcf5ff), hexc(0x9ee0ff), hexc(0x3c97eb), hexc(0x2b6cb8)}, // pocari / water
		{hexc(0xffe48a), hexc(0xffc966), hexc(0xff862e), hexc(0xc95a1e)}, // mikan orange
		{hexc(0xfff4f7), hexc(0xffcee0), hexc(0xf78bb2), hexc(0xc45882)}, // sakura peach
		{hexc(0xf4f2ff), hexc(0xcbb6fa), hexc(0x8c6ae0), hexc(0x5b41a6)}, // kyoho grape
		{hexc(0xffd97d), hexc(0xe3a85c), hexc(0xb87434), hexc(0x633824)}, // boss coffee
		{hexc(0xfff4d4), hexc(0xfce092), hexc(0xebb549), hexc(0xb07c2e)}, // corn soup / milk tea
	}

	flatVendShelfLayout = [...][6]int{
		{0, 3, 4, 1, 2, 5},
		{1, 2, 6, 7, 4, 0},
	}
	flatVendCanLayout = [6]int{0, 2, 1, 6, 7, 3}

	// Machine cabinet palette (warm coral-cherry front with stepped 3D shading).
	fvRoofHi   = hexc(0xff857a)
	fvRedLit   = hexc(0xec4d4c)
	fvRedMid   = hexc(0xd1363d)
	fvRedLow   = hexc(0xad2935)
	fvRedDark  = hexc(0x681c28)
	fvSideRim  = hexc(0xb8444e)
	fvSideTop  = hexc(0x872938)
	fvSideMid  = hexc(0x651f2f)
	fvSideLow  = hexc(0x471625)
	fvFoot     = hexc(0x282636)
	fvFootHi   = hexc(0x4c4a62)
	fvCanopyHi = hexc(0xfffaf0)
	fvCanopy   = hexc(0xffefd2)
	fvCanopyLo = hexc(0xf0d5b0)

	// Lit display interior.
	fvTube     = hexc(0xfffdf6)
	fvCaseTop  = hexc(0xfaecd4)
	fvCaseMid  = hexc(0xeddbc0)
	fvCaseLow  = hexc(0xdcc6a8)
	fvGlassHi  = hexc(0xffffff)
	fvRail     = hexc(0x32394e)
	fvColdLED  = hexc(0x5ecaff)
	fvHotLED   = hexc(0xff7246)
	fvChaseLED = hexc(0xfff7c8)

	// Control strip, poster, tray, and companion recycling bin.
	fvPanelDark = hexc(0x222838)
	fvCardPad   = hexc(0x6cf2ca)
	fvCardLED   = hexc(0xa8ffe6)
	fvMetalHi   = hexc(0xdbe5f2)
	fvMetalMid  = hexc(0x7c8aa6)
	fvMetalLow  = hexc(0x4c5670)
	fvPoster    = hexc(0xffecd6)
	fvPosterRim = hexc(0xd9b89c)
	fvHeartLit  = hexc(0xff8ca0)
	fvHeart     = hexc(0xed4f66)
	fvTrayDark  = hexc(0x161924)
	fvTrayGlow  = hexc(0x4a3836)
	fvTrayLip   = hexc(0x8c707c)
	fvDigit     = hexc(0xffbe55)

	fvBinRimLit = hexc(0xebb09e)
	fvBinLeft   = hexc(0xc78984)
	fvBinLeftLo = hexc(0x966770)
	fvBinMid    = hexc(0x5e6b87)
	fvBinRight  = hexc(0x434d68)
	fvBinSide   = hexc(0x2b3248)
	fvBinLidHi  = hexc(0x9eabc7)
	fvBinHole   = hexc(0x181d2b)

	// Snow & cherry blossom palettes for 2×3 solid details.
	fvSnowHi   = hexc(0xf0f6ff)
	fvSnowMid  = hexc(0xc4d5f2)
	fvSnowLow  = hexc(0x7b91bf)
	fvSnowWarm = hexc(0xffe7dc)
	fvBark     = hexc(0x4d3a46)
	fvBarkHi   = hexc(0x735663)
	fvPetalHi  = hexc(0xffe0ec)
	fvPetalMid = hexc(0xf498ba)
	fvPetalLow = hexc(0xa85578)
)

type flatVendLayout struct {
	x0, x1, y0, y1 int // cabinet front in fine pixels (2×3 per terminal cell)
	side           int // receding right side depth
	cols, rows     int // drinks across & shelves (last shelf is stubby cans)
	compact        bool
	binX, binW     int // companion recycling bin (binW == 0 if omitted)
	binY0, binSide int
	groundY        int     // street line right beneath the feet
	lx, ly         float64 // center of the lit display case (our 3D lamp)
}

func layFlatVending(f *flatArt, an spaceAnchor) flatVendLayout {
	// Keep clear of any floating right-hand cards when tall enough, otherwise tuck naturally
	// at the bottom of the open space (below the cards).
	band := f.bot - f.top
	lo, hi := f.lo, f.hi
	if f.side {
		lo += flatFade * .65
	}
	span := hi - lo

	v := flatVendLayout{cols: 5, rows: 3, side: 4}
	w, h := 30, 36
	if band < 48 || span < 40 {
		v.compact = true
		v.cols, v.rows, v.side = 4, 2, 3
		w, h = 24, 24
	}

	// Add the cute companion recycling bin when there's comfortable room beside the machine.
	hasBin := !v.compact && span >= float64(w+v.side+20)
	totalW := w + v.side
	if hasBin {
		v.binW, v.binSide = 8, 2
		totalW += 4 + v.binW + v.binSide
	}

	// Center horizontally in the open space beside prose; if floating cards sit on the right
	// and the terminal is tall enough that the machine sits near them, nudge left of the cards.
	right := hi
	if an.cards > 0 {
		cardRight := hi - an.cards*.5
		// On short/medium screens, the tiny machine sits at the very bottom well below the cards,
		// so only reserve card width when there's plenty of horizontal sky to its left.
		if cardRight-lo >= float64(totalW)+16 {
			right = cardRight
		}
	}
	cx := (lo + right) / 2
	if an.behind {
		cx = hi - float64(totalW)/2 - 4
	}
	x0 := iround(cx - float64(totalW)/2)
	x0 = max(iround(lo)+1, min(iround(hi)-totalW-2, x0))

	// Plant low in the chat band, leaving 12..18 fine pixels (~4..6 rows) for the glowing street reflection.
	groundRoom := min(18, max(5, iround(band)-h-6))
	if band < 32 {
		groundRoom = max(2, iround(band)-h-2)
	}
	y1 := min(iround(f.bot)-groundRoom-2, iround(f.bot)-3)
	y0 := max(iround(f.top)+2, y1-h+1)
	y1 = y0 + h - 1

	v.x0, v.x1 = x0, x0+w-1
	v.y0, v.y1 = y0, y1
	v.groundY = y1 + 3
	if hasBin {
		v.binX = v.x1 + v.side + 4
		v.binY0 = v.groundY - 14
	}
	v.lx = float64(v.x0+12) + .5
	v.ly = float64(v.y0+13) + .5
	return v
}

func drawFlatVending(mo *Motion, f *flatArt, an spaceAnchor, st ambientState, _ HDOptions) {
	if f.h() < 22 || f.w() < 24 {
		return
	}
	// Quiet night sky stars in braille dots (above the street line only).
	dw, dh := f.c.dotCols*2, f.c.h/fineH*4
	mo.hdBuf.dotInk, mo.hdBuf.dotMat = reuseBytes(mo.hdBuf.dotInk, dw*dh), reuseMats(mo.hdBuf.dotMat, dw*dh)
	dc := &dotCanvas{w: dw, h: dh, ink: mo.hdBuf.dotInk, mat: mo.hdBuf.dotMat}
	drawBackdropStars(dc, st.mix(vendSalt+7), .00065)

	v := layFlatVending(f, an)
	wx, t := st.weather(), vendTime(st)

	// Clear stars on and below the street line.
	groundDotY := max(0, min(dh, int(float64(v.groundY)*4/fineH)))
	for i := groundDotY * dw; i < len(dc.ink); i++ {
		dc.ink[i], dc.mat[i] = inkNone, matNone
	}
	f.dots(dc)

	// 1. Subtle petite sakura branch on cherry blossom days (behind the falling petals).
	if wx == weatherBlossom && !v.compact && f.h() >= 52 {
		v.drawFlatBough(f, st, t)
	}

	// 2. Solid 2×3 pixel art: cute miniature vending machine + optional tiny recycling bin.
	v.drawFlatCabinet(f)
	v.drawFlatCase(f, st)
	v.drawFlatDoor(f, st, t)
	if v.binW > 0 {
		v.drawFlatBin(f)
	}

	// 3. Weather resting on the roof & bin lid (puffy snow pillow or fallen pink petals).
	v.drawFlatLedge(f, wx, st)

	// 4. Warm street glow / wet reflections in delicate braille dots (fades into transparent night).
	v.drawFlatGround(f, wx, st, t)

	// 5. Falling rain, snow, or cherry petals in delicate braille dots across the night sky.
	v.drawFlatFall(f, wx, st, t)
}

func (v flatVendLayout) drawFlatCabinet(f *flatArt) {
	x0, x1, y0, y1 := v.x0, v.x1, v.y0, v.y1

	// Receding right side panel (stepped 3D shading away from the glowing front).
	for s := 1; s <= v.side; s++ {
		topOff := (s + 1) / 2
		botOff := s / 2
		for y := y0 + topOff; y <= y1-botOff; y++ {
			c := fvSideMid
			switch {
			case y == y0+topOff:
				c = fvSideRim
			case s == 1 && y < y0+18:
				c = fvSideTop
			case s >= v.side || y > y1-9:
				c = fvSideLow
			}
			f.dot(x1+s, y, c)
		}
	}

	// Main cherry-coral front cabinet with softly rounded top corners.
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if y == y0 && (x == x0 || x == x1) {
				continue // cute rounded top corners
			}
			c := fvRedMid
			switch {
			case y == y0:
				c = fvRoofHi
			case x == x0 || x == x1 || y == y1:
				if y < y0+20 {
					c = fvRedLit
				} else {
					c = fvRedDark
				}
			case y < y0+22:
				c = fvRedLit
			case y > y1-8:
				c = fvRedLow
			}
			f.dot(x, y, c)
		}
	}

	// Glowing warm cream canopy signboard along the top of the front.
	if !v.compact {
		for y := y0 + 1; y <= y0+3; y++ {
			c := fvCanopy
			if y == y0+1 {
				c = fvCanopyHi
			} else if y == y0+3 {
				c = fvCanopyLo
			}
			for x := x0 + 2; x <= x1-2; x++ {
				f.dot(x, y, c)
			}
		}
		// Tiny cute 3-colour retro drink logo mark centered in the canopy.
		mid := (x0 + x1) / 2
		f.dot(mid-4, y0+2, hexc(0xf0565c))
		f.dot(mid-3, y0+2, hexc(0xf0565c))
		f.dot(mid-1, y0+2, hexc(0x4ac8b8))
		f.dot(mid, y0+2, hexc(0x4ac8b8))
		f.dot(mid+2, y0+2, hexc(0xf5b841))
		f.dot(mid+3, y0+2, hexc(0xf5b841))
	} else {
		for x := x0 + 2; x <= x1-2; x++ {
			f.dot(x, y0+1, fvCanopy)
		}
	}

	// Cute stubby dark rubber feet planted cleanly on the street.
	for _, fx := range [2]int{x0 + 3, x1 - 6} {
		for dx := 0; dx < 4; dx++ {
			f.dot(fx+dx, y1+1, fvFootHi)
			f.dot(fx+dx, y1+2, fvFoot)
		}
	}
}

func flatVendStock(st ambientState, r, i int) flatDrink {
	off := st.pick(vendSalt+11, 0, len(flatDrinks))
	if r < len(flatVendShelfLayout) {
		base := flatVendShelfLayout[(st.pick(vendSalt+10, 0, len(flatVendShelfLayout))+r)%len(flatVendShelfLayout)][i%6]
		return flatDrinks[(base+off)%len(flatDrinks)]
	}
	return flatDrinks[(flatVendCanLayout[i%6]+off)%len(flatDrinks)]
}

func (v flatVendLayout) flatVendSold(st ambientState) (r, i int, d flatDrink) {
	r = st.pick(vendSalt+13, st.eventKey(), max(1, v.rows))
	i = st.pick(vendSalt+17, st.eventKey(), v.cols)
	return r, i, flatVendStock(st, r, i)
}

func (v flatVendLayout) drawFlatCase(f *flatArt, st ambientState) {
	x0, y0 := v.x0, v.y0
	cx0, cy0 := x0+2, y0+5
	cw := v.cols*4 + 1
	ch := v.rows*5 + 2
	if v.compact {
		cy0 = y0 + 3
		ch = v.rows*5 + 1
	}
	cx1, cy1 := cx0+cw-1, cy0+ch-1

	// Dark cherry bezel rim around the lit display glass.
	for x := cx0 - 1; x <= cx1+1; x++ {
		f.dot(x, cy0-1, fvRedDark)
		f.dot(x, cy1+1, fvRedDark)
	}
	for y := cy0; y <= cy1; y++ {
		f.dot(cx0-1, y, fvRedDark)
		f.dot(cx1+1, y, fvRedDark)
	}

	// Warm backlit cream glass interior.
	for y := cy0; y <= cy1; y++ {
		c := fvCaseMid
		switch {
		case y == cy0:
			c = fvTube
		case y < cy0+6:
			c = fvCaseTop
		case y > cy1-5:
			c = fvCaseLow
		}
		for x := cx0; x <= cx1; x++ {
			f.dot(x, y, c)
		}
	}

	sale := vendRun(st)
	pickR, pickI, _ := v.flatVendSold(st)

	for r := 0; r < v.rows; r++ {
		sy := cy0 + 1 + r*5
		if v.compact {
			sy = cy0 + r*5
		}
		isCan := r == v.rows-1
		railY := sy + 4
		for x := cx0; x <= cx1; x++ {
			f.dot(x, railY, fvRail)
		}
		for i := 0; i < v.cols; i++ {
			dx := cx0 + 1 + i*4
			d := flatVendStock(st, r, i)
			picked := sale > 0.1 && sale < 0.9 && r == pickR && i == pickI
			if !isCan {
				// Cute tapered 3×4 PET bottle (1-px bright cap, 3-px lit shoulder/label/base).
				capCol := d.cap
				if picked {
					capCol = fvGlassHi
				}
				f.dot(dx+1, sy, capCol)
				f.dot(dx, sy+1, d.hi)
				f.dot(dx+1, sy+1, d.body)
				f.dot(dx+2, sy+1, d.body.mul(.82))
				f.dot(dx, sy+2, d.hi)
				f.dot(dx+1, sy+2, d.label)
				f.dot(dx+2, sy+2, d.label.mul(.82))
				f.dot(dx, sy+3, d.body)
				f.dot(dx+1, sy+3, d.body)
				f.dot(dx+2, sy+3, d.body.mul(.78))
			} else {
				// Cute stubby 3×3 aluminum can (shiny silver rim + bright label).
				f.dot(dx, sy+1, fvMetalHi)
				f.dot(dx+1, sy+1, fvGlassHi)
				f.dot(dx+2, sy+1, fvMetalMid)
				f.dot(dx, sy+2, d.hi)
				f.dot(dx+1, sy+2, d.label)
				f.dot(dx+2, sy+2, d.label.mul(.8))
				f.dot(dx, sy+3, d.body)
				f.dot(dx+1, sy+3, d.body)
				f.dot(dx+2, sy+3, d.body.mul(.76))
			}
			if picked {
				// Soft glowing highlight next to the chosen drink.
				f.dot(dx+1, sy+1, fvGlassHi)
			}

			// Iconic Japanese COLD (ice-blue) and HOT (warm coral-orange) button LED dots!
			led := fvColdLED
			if isCan && i >= v.cols/2 {
				led = fvHotLED
			}
			if sale > 0.04 && sale < 0.54 {
				step := int(sale*26) + 2*r + st.pick(vendSalt+12, st.eventKey(), v.cols)
				if step%v.cols == i {
					led = fvChaseLED
				}
			}
			f.dot(dx+1, railY, led)
		}
	}

	// Crisp 3-pixel diagonal glass glint in upper-right corner.
	f.dot(cx1-1, cy0+1, fvGlassHi)
	f.dot(cx1-2, cy0+2, fvGlassHi)
	f.dot(cx1-3, cy0+3, fvTube)
}

func (v flatVendLayout) drawFlatDoor(f *flatArt, st ambientState, t float64) {
	x0, x1, y0, y1 := v.x0, v.x1, v.y0, v.y1
	sale := vendRun(st)

	// Right-hand control column beside the display window (normal size).
	if !v.compact {
		col := x0 + 24
		// Cute rounded cream badge with tiny red center mark.
		for y := y0 + 6; y <= y0+8; y++ {
			for x := col; x <= col+3; x++ {
				if (y == y0+6 || y == y0+8) && (x == col || x == col+3) {
					continue
				}
				f.dot(x, y, fvCanopy)
			}
		}
		f.dot(col+1, y0+7, fvHeart)
		f.dot(col+2, y0+7, fvHeartLit)

		// Mint-glowing IC card touch reader pad with gentle breathing LED.
		for y := y0 + 11; y <= y0+15; y++ {
			for x := col; x <= col+3; x++ {
				f.dot(x, y, fvPanelDark)
			}
		}
		padCol := fvCardPad
		if sale > 0.02 && sale < 0.35 || sinOf(t*1.8) > 0.72 {
			padCol = fvCardLED
		}
		f.dot(col+1, y0+12, padCol)
		f.dot(col+2, y0+12, fvCardPad)
		f.dot(col+1, y0+13, fvCardPad)
		f.dot(col+2, y0+13, fvCardPad.mul(.85))

		// Silver coin slot & warm peach return button.
		for y := y0 + 17; y <= y0+20; y++ {
			f.dot(col+1, y, fvMetalHi)
			f.dot(col+2, y, fvMetalMid)
		}
		f.dot(col+1, y0+18, fvPanelDark)
		f.dot(col+1, y0+19, fvPanelDark)
		f.dot(col+3, y0+18, fvHeartLit)

		// Lower door: cute mini kawaii heart poster on the left (9×6 px).
		px, py := x0+3, y0+23
		for y := py; y <= py+5; y++ {
			for x := px; x <= px+8; x++ {
				c := fvPoster
				if y == py || y == py+5 || x == px || x == px+8 {
					c = fvPosterRim
				}
				f.dot(x, y, c)
			}
		}
		// 5×4 crisp coral pixel heart inside the mini poster.
		heartRows := [4]string{
			".r.r.",
			"rhrrr",
			".rrr.",
			"..r..",
		}
		for hy, row := range heartRows {
			for hx := 0; hx < len(row); hx++ {
				switch row[hx] {
				case 'h':
					f.dot(px+2+hx, py+1+hy, fvHeartLit)
				case 'r':
					f.dot(px+2+hx, py+1+hy, fvHeart)
				}
			}
		}

		// Tiny glowing ¥ digital display & bill slot right of the poster.
		for y := y0 + 23; y <= y0+25; y++ {
			for x := x0 + 14; x <= x1-3; x++ {
				f.dot(x, y, fvPanelDark)
			}
		}
		dig := fvDigit
		if sale > 0 && sale < 0.7 {
			dig = fvChaseLED
		}
		f.dot(x0+16, y0+24, dig)
		f.dot(x0+18, y0+24, dig)
		f.dot(x0+20, y0+24, dig)
		f.dot(x0+22, y0+24, fvCardPad)
		for x := x0 + 15; x <= x1-4; x++ {
			f.dot(x, y0+27, fvMetalMid)
		}

		// Tiny coin return cup next to the pickup tray.
		for y := y1 - 5; y <= y1-2; y++ {
			for x := x1 - 6; x <= x1-3; x++ {
				c := fvTrayDark
				if y == y1-5 {
					c = fvMetalMid
				}
				f.dot(x, y, c)
			}
		}
	}

	// Recessed pickup dispense tray at the bottom.
	tx0, tx1 := x0+4, x0+20
	ty0, ty1 := y1-5, y1-1
	if v.compact {
		tx0, tx1 = x0+3, x1-3
		ty0, ty1 = y1-4, y1-1
	}
	trayBg := fvTrayDark
	if sale >= 0.40 && sale <= 0.94 {
		trayBg = fvTrayGlow
	}
	for y := ty0; y <= ty1; y++ {
		for x := tx0; x <= tx1; x++ {
			c := trayBg
			switch {
			case y == ty0:
				c = fvTrayLip
			case y == ty1 || x == tx0 || x == tx1:
				c = fvMetalLow
			}
			f.dot(x, y, c)
		}
	}

	// On Enter: tiny colorful bottle rolls horizontally into the lit tray!
	if sale < 0.42 {
		return
	}
	_, _, sold := v.flatVendSold(st)
	rollMax := max(1, tx1-tx0-9)
	bx := tx0 + 2 + iround(clampF((sale-0.42)*16, 0, float64(min(5, rollMax))))
	by := ty0 + 1
	if ty1-ty0 >= 4 {
		by = ty0 + 2
	}
	fade := clampF((1-sale)/0.14, 0, 1)
	if fade <= 0.05 {
		return
	}
	for dy := 0; dy < 2; dy++ {
		for dx := 0; dx < 7; dx++ {
			if dx == 6 && dy == 0 {
				continue // tapered bottle cap silhouette
			}
			c := sold.body
			switch {
			case dx >= 5:
				c = sold.cap
			case dx >= 2 && dx <= 4:
				c = sold.label
				if dy == 0 {
					c = sold.hi
				}
			case dy == 0:
				c = sold.hi
			}
			f.dot(bx+dx, by+dy, trayBg.mix(c, fade))
		}
	}
}

// drawFlatBin draws the petite companion Japanese bottle recycling bin beside the machine,
// its near edge catching warm coral-cream light from the display window.
func (v flatVendLayout) drawFlatBin(f *flatArt) {
	x0, x1 := v.binX, v.binX+v.binW-1
	y0, y1 := v.binY0, v.groundY-1

	// Receding dark right side.
	for s := 1; s <= v.binSide; s++ {
		for y := y0 + s; y <= y1-s/2; y++ {
			f.dot(x1+s, y, fvBinSide)
		}
	}
	// Front body with warm lamp rim on its left edge and cool indigo shade on its right.
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if y == y0 && (x == x0 || x == x1) {
				continue // rounded lid corners
			}
			c := fvBinMid
			switch {
			case y == y0:
				if x <= x0+2 {
					c = fvBinRimLit
				} else {
					c = fvBinLidHi
				}
			case y == y0+1:
				if x <= x0+1 {
					c = fvBinRimLit
				} else {
					c = fvMetalMid
				}
			case x == x0:
				if y < y0+9 {
					c = fvBinRimLit
				} else {
					c = fvBinLeft
				}
			case x == x0+1:
				if y < y0+8 {
					c = fvBinLeft
				} else {
					c = fvBinLeftLo
				}
			case x == x1 || y == y1:
				c = fvBinRight
			}
			f.dot(x, y, c)
		}
	}
	// Cute clean 3×2 dark bottle-drop opening on the upper front of the bin.
	for dy := 0; dy < 2; dy++ {
		for dx := 0; dx < 3; dx++ {
			f.dot(x0+2+dx, y0+3+dy, fvBinHole)
		}
	}
}

// drawFlatLedge adds a cute puffy snow pillow or settled pink sakura petals along the roofs.
func (v flatVendLayout) drawFlatLedge(f *flatArt, wx streetWeather, st ambientState) {
	salt := st.mix(vendSalt + 60)
	switch wx {
	case weatherSnow:
		// Cozy puffy snow cushion across the machine roof (softly domed in the middle).
		x0, x1 := v.x0+1, v.x1+v.side-1
		span := float64(max(1, x1-x0))
		for x := x0; x <= x1; x++ {
			u := float64(x-x0) / span
			dome := math.Sin(math.Pi * u) // softly thicker across the middle, tapered at ends
			h := max(1, iround(1.1+1.9*dome+0.35*(chrNoise(float64(x)*0.18, salt)-0.5)))
			baseY := v.y0
			if x > v.x1 {
				baseY += (x - v.x1 + 1) / 2
			}
			for k := 0; k < h; k++ {
				c := fvSnowHi
				if k == 0 && x <= v.x1 {
					c = fvSnowWarm // soft canopy light warming the snow lip
				} else if k == 0 {
					c = fvSnowLow
				} else if k < h-1 {
					c = fvSnowMid
				}
				f.dot(x, baseY-k, c)
			}
		}
		// Mini snow dollop on top of the recycling bin lid.
		if v.binW > 0 {
			for x := v.binX + 1; x <= v.binX+v.binW-2; x++ {
				c := fvSnowHi
				if x <= v.binX+2 {
					c = fvSnowWarm
				}
				f.dot(x, v.binY0-1, c)
				if x >= v.binX+2 && x <= v.binX+v.binW-3 {
					f.dot(x, v.binY0-2, fvSnowHi)
				}
			}
		}
	case weatherBlossom:
		// A few fallen sakura petals perched gently on the roof and bin lid.
		for x := v.x0 + 2; x <= v.x1-2; x += 2 {
			if iceHash(x, v.y0, salt) > 0.64 {
				f.dot(x, v.y0-1, fvPetalHi)
				if iceHash(x+1, v.y0, salt+1) > 0.55 {
					f.dot(x+1, v.y0-1, fvPetalMid)
				}
			}
		}
		if v.binW > 0 {
			f.dot(v.binX+3, v.binY0-1, fvPetalHi)
			f.dot(v.binX+4, v.binY0-1, fvPetalMid)
		}
	}
}

// drawFlatBough draws a slender Japanese street-side cherry sapling rooted quietly on the
// street beside the recycling bin, arching delicate pink blossoms softly over the machine.
func (v flatVendLayout) drawFlatBough(f *flatArt, st ambientState, t float64) {
	baseX := float64(v.x1 + v.side + 9)
	if v.binW > 0 {
		baseX = float64(v.binX + v.binW + v.binSide + 4)
	}
	if baseX > f.hi-6 {
		return
	}
	footY := float64(v.groundY - 1)
	topY := math.Max(f.top+6, float64(v.y0)-11)
	sway := sinOf(t*0.55) * 0.65

	// Slender curving dark bark trunk rooted cleanly on the street (warm-lit on its left edge).
	trunkH := max(8, iround(footY-topY))
	for i := 0; i <= trunkH; i++ {
		u := float64(i) / float64(trunkH)
		px := iround(baseX - 2.2*u + 1.8*math.Sin(u*2.6) + sway*u*u*0.6)
		py := iround(footY - float64(i))
		f.dot(px, py, fvBarkHi)
		if u < 0.72 {
			f.dot(px+1, py, fvBark)
		}
	}
	// Tiny dark root flare at street level.
	f.dot(iround(baseX)-1, iround(footY), fvBark)
	f.dot(iround(baseX)+2, iround(footY), fvBark)

	crownX := baseX - 2.2 + 1.8*math.Sin(2.6) + sway*0.6
	limbs := [4][4]float64{
		{0, 6, -18, -1},
		{0, 2, -12, -6},
		{0, 4, 8, -3},
		{-9, 2, -22, 4},
	}
	for _, l := range limbs {
		x0, y0 := crownX+l[0], topY+l[1]
		x1, y1 := crownX+l[2]+sway, topY+l[3]
		n := int(math.Ceil(math.Max(math.Abs(x1-x0), math.Abs(y1-y0)))) + 1
		for i := 0; i <= n; i++ {
			u := float64(i) / float64(n)
			px, py := iround(lerpF(x0, x1, u)), iround(lerpF(y0, y1, u))
			f.dot(px, py, fvBark)
		}
	}
	salt := st.mix(vendSalt + 70)
	for i := 0; i < 15; i++ {
		l := limbs[i%len(limbs)]
		h := func(k int) float64 { return hash01(i*7+k, salt) }
		u := 0.25 + 0.75*h(1)
		bx := crownX + lerpF(l[0], l[2], u) + sway*u + (h(2)-0.5)*3.5
		by := topY + lerpF(l[1], l[3], u) + (h(3)-0.5)*3.5
		rad := 1.4 + 1.3*h(4)
		cx, cy := iround(bx), iround(by)
		for dy := -3; dy <= 3; dy++ {
			for dx := -3; dx <= 3; dx++ {
				d := math.Hypot(float64(dx), float64(dy)) / rad
				if d > 1 || iceHash(cx+dx, cy+dy, salt+uint32(i)) > 1.12-0.55*d {
					continue
				}
				c := fvPetalMid
				if dy < 0 {
					c = fvPetalHi
				} else if dy > 1 {
					c = fvPetalLow
				}
				f.dot(cx+dx, cy+dy, c)
			}
		}
	}
}

// drawFlatGround paints the warm street light spill or shimmering wet reflection in delicate
// braille dots so it dissolves cleanly into the terminal's own dark background.
func (v flatVendLayout) drawFlatGround(f *flatArt, wx streetWeather, st ambientState, t float64) {
	x0, x1 := float64(v.x0), float64(v.x1+v.side)
	mid, half := (x0+x1)/2, (x1-x0)/2
	top := float64(v.groundY)
	deep := math.Min(16, math.Max(4, f.bot-top))
	if deep < 2 {
		return
	}
	dy := fineH / 4.0
	salt := st.mix(vendSalt + 80)

	// Delicate warm reflection / light pool in braille dots.
	for y := top; y < math.Min(f.bot, top+deep); y += dy {
		k := (y - top) / deep
		row := int(math.Floor(y / dy))
		ripple := sinOf(y*1.3-t*1.6) * (0.45 + 1.2*k)
		rowNoise := 0.55 + 0.65*chrNoise(y*0.9-t*0.6, salt+1)
		for x := math.Floor(math.Max(f.lo, x0-28)); x < math.Min(f.hi, x1+34); x++ {
			off := (x + .5 - mid) / (half * 1.65)
			lamp := mbExp(-off * off * 1.35)
			switch wx {
			case weatherRain:
				if y < top+dy {
					continue
				}
				sx := x + .5 + ripple
				u := (sx - x0) / (x1 - x0)
				edge := clampF(math.Min(u+0.18, 1.18-u)*3.5, 0, 1)
				d := edge * (0.35 + 0.85*chrNoise(math.Floor(sx)*0.6, salt+2)) * rowNoise * (1 - 0.86*k)
				if bayer(int(x), row) >= d {
					continue
				}
				// Shimmering vertical reflection of the glowing case, cherry sides, and cold LED rail.
				c := hexc(0xf5e6d8).mix(hexc(0x4a4a68), k*.75)
				switch {
				case u < 0.14 || u > 0.82:
					c = hexc(0xe85854).mix(hexc(0x3f2d42), k*.8)
				case u > 0.36 && u < 0.56:
					c = hexc(0x88c8ff).mix(hexc(0x364668), k*.75)
				}
				f.mote(x, (float64(row)+.5)*dy, c)
			case weatherSnow:
				g := lamp * (1 - 0.88*k)
				if g < 0.04 {
					continue
				}
				if bayer(int(x), row) < g*0.88*(0.75+0.4*chrNoise2(x*0.18, y*0.45, salt+3)) {
					c := hexc(0x6e7da8).mix(hexc(0xffe6d4), clampF(g*1.35, 0, 1))
					f.mote(x, (float64(row)+.5)*dy, c)
				}
			case weatherBlossom:
				g := lamp * (1 - 0.82*k)
				if g < 0.04 {
					continue
				}
				if bayer(int(x), row) < g*0.62*(0.65+0.55*chrNoise2(x*0.16, y*0.4, salt+4)) {
					c := hexc(0x855c78).mix(hexc(0xffd4dc), clampF(g*1.3, 0, 1))
					f.mote(x, (float64(row)+.5)*dy, c)
				}
			}
		}
	}

	// Quiet broken kerb strokes on either side of the machine on dry/rain/blossom nights.
	if wx != weatherSnow {
		for x := math.Floor(math.Max(f.lo+2, x0-30)); x < math.Min(f.hi-2, x1+36); x++ {
			if (x < x0-3 || x > x1+float64(v.binW)+8) && chrNoise(x*0.09, salt+9) > 0.44 && iceHash(int(x), 3, salt+10) > 0.35 {
				f.mote(x, top, hexc(0x4c5470))
			}
		}
	}
}

// drawFlatFall draws the day's falling rain, snow, or cherry petals across the chat's sky in
// delicate braille dots, glowing warmly as they drift past the vending machine.
func (v flatVendLayout) drawFlatFall(f *flatArt, wx streetWeather, st ambientState, t float64) {
	w, band := float64(f.c.w), f.bot-f.top
	e := st.typedEnergyEased()
	slots := [3]float64{85, 130, 105}[wx] * clampF(w*band/28000, 0.45, 2.6)
	share := 0.52 + 0.48*e
	salt := st.mix(vendSalt + 90)
	period, wide := band+8, w+24
	for i := 0; i < int(slots); i++ {
		h := func(k int) float64 { return hash01(i*8+k, salt) }
		if h(0) > share {
			continue
		}
		z := h(1)
		var x, y float64
		switch wx {
		case weatherRain:
			y = wrapModF(h(2)*period+t*(24+12*z)+st.typedPos*1.6, period) - 4
			x = h(3)*wide - 0.20*y
		case weatherSnow:
			y = wrapModF(h(2)*period+t*(3.2+6.5*z)+st.typedPos*0.4, period) - 4
			x = wrapModF(h(3)*wide-st.typedPos*(0.3+0.5*z), wide) - 8 + sinOf(t*0.6+float64(i))*(0.8+2.2*z) - 0.10*y
		case weatherBlossom:
			y = wrapModF(h(2)*period+t*(3.8+5.2*z)+st.typedPos*0.35, period) - 4
			x = wrapModF(h(3)*wide-t*(1.6+2.2*z)-st.typedPos*(0.45+0.5*z), wide) - 8 + sinOf(t*0.85+float64(2*i))*(2.2+3.0*z)
		}
		fy := f.top + y
		if fy >= float64(v.groundY) {
			continue
		}
		near := clampF(1-math.Hypot(x-v.lx, fy-v.ly)/54, 0, 1)
		switch wx {
		case weatherRain:
			c := hexc(0x52648c).mix(hexc(0xffe9dc), 0.25+0.75*near)
			f.streak(x, fy, x-0.65, fy+2.4, c)
		case weatherSnow:
			c := hexc(0x7c8eb8).mix(hexc(0xfff2e6), 0.3+0.7*near)
			f.mote(x, fy, c)
			if z > 0.78 {
				f.mote(x+1, fy, c)
			}
		case weatherBlossom:
			c := hexc(0xba6b8c).mix(hexc(0xffe0ec), 0.25+0.75*near)
			f.mote(x, fy, c)
			if z > 0.45 {
				turn := wrapMod(int(math.Floor(t*2.0+float64(i))), 4)
				switch turn {
				case 0:
					f.mote(x+1, fy, c)
				case 1:
					f.mote(x+1, fy+0.75, c)
				case 2:
					f.mote(x, fy+0.75, c)
				}
			}
		}
	}
}
