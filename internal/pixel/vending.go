package pixel

import (
	"fmt"
	"math"
)

// /pixel vending — a red drinks machine alight on a quiet Japanese street at night: rows of
// bottles and hot cans behind the glass, a card reader, a poster with a heart, the tray. A
// utility pole and a bin keep it company where there's room.
//
// The weather is the day's (street.go): rain and a wet reflection, snow lying on every ledge,
// or cherry petals from a bough overhead. It never changes within a day. Typing thickens it.
// Enter: the lights run along the price rails and a bottle rolls into the tray, then is gone.
//
// Like rain, it's a pure function of the clock. Dots can't be scaled and stay crisp, and a cell
// holds one colour, so everything sits on the cell grid at one size: a small terminal gets
// fewer drinks, no poster, no pole and no bin rather than a shrunken machine.

const (
	vendSalt = 0x7E4D00
	vendSecs = 3.0 // seconds per unit of drift (0.12 s a tick)

	vendPoleRoom = 52 // dots the pole takes on the machine's left
	vendBinRoom  = 32 // dots the bin takes on its right
	vendSide     = 11 // the machine's side panel, receding
)

var (
	matVendRed     = shade(0xF0403C)
	matVendDoor    = shade(0xC22F30)
	matVendSide    = shade(0x7A2430)
	matVendSideLit = shade(0xB5434A)
	matVendRail    = shade(0x4C8DF5)
	matVendRing    = shade(0xFFB0A8)
	matVendPoster  = shade(0xFFD9B0)
	matVendNotice  = shade(0xF08A80)
	matVendCard    = shade(0x6FF0C8)

	matColaDark = shade(0x9A5038)
	matTeaCap   = shade(0xF3F6FA)
	matTea      = shade(0x3FAE62)
	matTeaPale  = shade(0x9CCB6B)
	matWater    = shade(0x3E8FE0)
	matWaterLit = shade(0xCFEFFF)
	matOrange   = shade(0xFF8A3C)
	matOrangeLt = shade(0xFFC45C)
	matSport    = shade(0x8FC4F5)
	matCoffee   = shade(0xC98A3C)
	matCoffeeDk = shade(0x8A5A3A)
	matMilk     = shade(0xF2E3C2)
	matPeach    = shade(0xF7A8C0)
	matPeachLt  = shade(0xFFD3DC)
	matGrape    = shade(0x9A7BE0)
	matGrapeLt  = shade(0xC9B6F5)

	// The wet street's reflection, fading into the dark: the red cabinet, the lit case, the rail.
	toneWetRed  = shades(4, 0xE0504A, 0x3A3448)
	toneWetPale = shades(4, 0xF3E9E6, 0x3E4A62)
	toneWetBlue = shades(4, 0x9CC0F5, 0x344766)
	toneSnowLit = shades(4, 0x5F6F96, 0xFFE9E6) // snow in the machine's light
)

// drink is a bottle: its cap, its label and what's in it.
type drink struct{ cap, label, body pixelMat }

var (
	drinkCola   = drink{matVendRed, matVendRed, matColaDark}
	drinkTea    = drink{matTeaCap, matTea, matTeaPale}
	drinkWater  = drink{matWaterLit, matWater, matWaterLit}
	drinkOrange = drink{matOrangeLt, matOrange, matOrangeLt}
	drinkSport  = drink{matWater, matTeaCap, matSport}
	drinkCoffee = drink{matOrangeLt, matCoffee, matCoffeeDk}
	drinkPeach  = drink{matTeaCap, matPeach, matPeachLt}
	drinkGrape  = drink{matTeaCap, matGrape, matGrapeLt}

	vendRows = [...][12]drink{
		{drinkCola, drinkCola, drinkOrange, drinkPeach, drinkCoffee, drinkCoffee, drinkTea, drinkGrape, drinkWater, drinkWater, drinkSport, drinkTea},
		{drinkTea, drinkTea, drinkCoffee, drinkSport, drinkSport, drinkWater, drinkPeach, drinkPeach, drinkGrape, drinkOrange, drinkCola, drinkCola},
		{drinkWater, drinkWater, drinkSport, drinkCola, drinkOrange, drinkOrange, drinkGrape, drinkTea, drinkTea, drinkCoffee, drinkPeach, drinkGrape},
	}
	vendCans = [12]pixelMat{matVendRed, matVendRed, matOrangeLt, matCoffeeDk, matCoffee, matMilk, matWater, matSport, matOrangeLt, matTea, matMilk, matCoffee}
)

// vendLayout is where things stand, in dots.
type vendLayout struct {
	x0, x1, y0, y1 int  // the cabinet's front
	n, rows        int  // drinks across, and shelves (the last is cans)
	door           int  // the top of the door, under the case
	poster         bool // whether the door is tall enough for the poster and the coin slot
	pole, bin      int  // the pole's and the bin's left edges (0: no room)
	lx, ly         float64
}

// vendHeight is a cabinet's height with this many shelves.
func vendHeight(rows int, poster bool) int {
	if poster {
		return 60 + 16*(rows-1) + 16
	}
	return 36 + 16*(rows-1) + 16
}

func layVending(p *pen, an spaceAnchor) vendLayout {
	lo, hi := p.span(an)
	span, band := hi-lo, p.bot-p.top
	v := vendLayout{n: 10, rows: 3, poster: true}
	switch {
	case band >= 184:
		v.rows = 4
	case band >= 126:
	case band >= 110:
		v.rows = 2
	default:
		v.rows, v.poster = 2, false
	}
	if span >= 236 && v.rows == 4 {
		v.n = 12
	}
	for v.n > 5 && float64(6*v.n+20+vendSide+4) > span {
		v.n--
	}
	w := 6*v.n + 20
	need := w + vendSide
	bin := float64(need+vendBinRoom) <= span
	if bin {
		need += vendBinRoom
	}
	pole := float64(need+vendPoleRoom) <= span
	if pole {
		need += vendPoleRoom
	}
	left := lo + (span-float64(need))/2
	if pole {
		left += vendPoleRoom
	}
	v.x0 = roundInt(left) / 2 * 2
	v.x1 = v.x0 + w - 1
	h := vendHeight(v.rows, v.poster)
	ground := min(24, max(10, band-h-8))
	v.y0 = max(p.top+4, p.bot-ground-h) / 4 * 4
	v.y1 = v.y0 + h - 1
	v.door = v.y0 + 24 + 16*(v.rows-1)
	if bin {
		v.bin = v.x1 + 22
	}
	if pole {
		v.pole = v.x0 - 34
	}
	v.lx, v.ly = float64(v.x0+v.x1)/2, float64(v.y0+48)
	return v
}

func vendTime(st ambientState) float64 { return st.drift * vendSecs }

func drawVendingField(c *dotCanvas, an spaceAnchor, st ambientState) {
	p := newPen(c, an)
	if p.bot-p.top < 40 {
		return
	}
	v := layVending(p, an)
	wx, t := st.weather(), vendTime(st)
	if v.pole > 0 {
		v.drawPole(p, an)
	}
	if wx == weatherBlossom {
		v.drawBough(p, an, st, t)
	}
	v.drawCabinet(p)
	v.drawCase(p, st)
	v.drawDoor(p, st)
	if v.bin > 0 {
		v.drawBin(p)
	}
	v.drawGround(p, an, wx, t)
	ledge(p, wx, v.x0, v.x1+vendSide-1, v.y0-1, 5, st.mix(vendSalt+1))
	if v.bin > 0 {
		ledge(p, wx, v.bin, v.bin+19, v.y1-30, 4, st.mix(vendSalt+2))
	}
	if v.pole > 0 {
		ledge(p, wx, v.pole-17, v.pole+21, v.y0-1, 2, st.mix(vendSalt+3))
		ledge(p, wx, v.pole-13, v.pole+17, v.y0+8, 2, st.mix(vendSalt+4))
	}
	v.drawFall(p, st, wx, t)
}

// drawPole: a utility pole with crossarms, insulators, a transformer and its wires.
func (v vendLayout) drawPole(p *pen, an spaceAnchor) {
	px, top, foot := v.pole, v.y0-6, v.y1+2
	for y := top; y <= foot; y++ {
		p.set(px, y, inkMid, toneSteel.at(0.15))
		if iceDither(px+1, y, 0.35, vendSalt) {
			p.set(px+1, y, inkMid, toneSteel.at(0.15))
		}
		near := clampF(1-math.Abs(float64(y)-v.ly-18)/50, 0, 1) // the machine's light on its edge
		p.set(px+4, y, inkNear, toneSteel.at(0.3+float64(0.6*near)))
		if y > top+28 && y < foot-3 {
			p.set(px+3, y, inkNear, toneSteel.at(0.3+float64(0.6*near)))
		}
	}
	for y := foot - 25; y < foot-3; y += 4 { // the warning plate
		p.line(float64(px), float64(y+2), float64(px+4), float64(y), inkHero, matYellow)
	}
	for i, y := range [2]int{v.y0, v.y0 + 9} {
		w := 19 - 4*i
		p.rect(px+2-w, y, px+2+w, y+1, inkNear, toneSteel.at(0.5))
		for _, q := range [4]int{-w + 1, -w / 2, w / 2, w - 1} {
			p.rect(px+2+q, y-4, px+3+q, y-2, inkNear, toneSteel.at(0.9))
		}
	}
	x0, x1, y0, y1 := px+7, px+20, v.y0+18, v.y0+39 // the transformer
	p.blank(x0, y0, x1, y1)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			u := float64(x-x0) / 13
			d := 0.15 + float64(0.75*u*u)
			if y == y0 || y == y1 || x == x0 || x == x1 || y == y0+4 {
				d = 1
			}
			if iceDither(x, y, d, vendSalt+5) {
				p.set(x, y, inkNear, toneSteel.at(0.3+float64(0.5*u)))
			}
		}
	}
	p.rect(px+10, y0-6, px+10, y0-1, inkNear, toneSteel.at(0.5))
	p.rect(px+17, y0-6, px+17, y0-1, inkNear, toneSteel.at(0.5))
	lo, hi := p.span(an)
	for i, w := range [4][4]float64{{-17, -4, lo, 2}, {17, -4, hi, -14}, {-13, 5, lo, 14}, {13, 5, hi, -2}} {
		ax, ay := float64(px+2)+w[0], float64(v.y0)+w[1]
		bx, by := w[2], float64(v.y0)+w[3]
		run := math.Abs(bx - ax)
		for d := 0.0; d <= run; d++ {
			k := d / run
			x, y := roundInt(lerpF(ax, bx, k)), roundInt(lerpF(ay, by, k)+float64(34*k*(1-k)*math.Min(1, run/110)))
			if iceHash(x, i, vendSalt+6) > k*0.95 { // fading into the dark
				p.set(x, y, inkMid, toneSteel.at(0.2))
			}
		}
	}
}

// drawCabinet: painted steel, its edges solid and its sheen easing off down the door.
func (v vendLayout) drawCabinet(p *pen) {
	x1, y0, y1 := v.x1, v.y0, v.y1
	for x := x1 + 1; x <= x1+vendSide; x++ {
		u := float64(x - x1)
		for y := y0 + roundInt(u*0.45); y <= y1-roundInt(u*0.3); y++ {
			p.wash(x, y, inkMid, matVendSide, 0.6-float64(0.035*u))
		}
	}
	fx, fy := float64(x1), float64(y0)
	p.line(fx+1, fy, fx+vendSide, fy+5, inkNear, matVendSideLit)
	p.line(fx+vendSide, fy+5, fx+vendSide, float64(y1-3), inkNear, matVendSide)
	p.line(fx+1, float64(y1), fx+vendSide, float64(y1-3), inkNear, matVendSide)
	for y := y0; y <= y1; y++ {
		for x := v.x0; x <= x1; x++ {
			if x < v.x0+2 || x > x1-2 || y < y0+3 || y > y1-2 {
				p.set(x, y, inkHero, matVendRed)
				continue
			}
			p.wash(x, y, inkNear, matVendDoor, 0.62-float64(0.22*clampF(float64(y-y0-58)/50, 0, 1)))
		}
	}
	for _, x := range [2]int{v.x0 + 4, x1 - 8} { // feet
		p.rect(x, y1+1, x+4, y1+2, inkNear, toneSteel.at(0.4))
	}
}

// inset blanks a panel in the cabinet and gives it a crisp rim.
func (v vendLayout) inset(p *pen, x0, y0, x1, y1 int, mat pixelMat) {
	p.blank(x0-1, y0-1, x1+1, y1+1)
	p.box(x0, y0, x1, y1, inkHero, mat)
}

// vendRun is how far Enter's sale has got, 0..1 (0 when there isn't one).
func vendRun(st ambientState) float64 { return st.eventClock() / pixelEventTicks }

// drawCase: the lit glass case, its shelves of bottles over one of cans, and the price rails.
func (v vendLayout) drawCase(p *pen, st ambientState) {
	x0, n := v.x0, v.n
	v.inset(p, x0+4, v.y0+4, x0+5+6*n, v.door-1, matWhite)
	p.rect(x0+6, v.y0+6, x0+3+6*n, v.y0+6, inkLight, matWhite)
	sale := vendRun(st)
	row, slot, _ := v.sold(st)
	cans := st.pick(vendSalt+11, 0, 12)
	for r := 0; r < v.rows; r++ {
		by, tall := v.y0+8+16*r, 12
		if r == v.rows-1 {
			tall = 8
		}
		for i := 0; i < n; i++ {
			x := x0 + 6 + 6*i
			if tall == 12 {
				v.drawBottle(p, x, by, stocked(st, r, i))
				if r == row && i == slot && sale > 0.1 && sale < 0.9 { // the one that's been picked lights up
					p.rect(x-2, by+1, x-1, by+10, inkLight, matWhite)
					p.rect(x+4, by+1, x+5, by+10, inkLight, matWhite)
				}
			} else {
				for y := 0; y < 8; y++ {
					for q := 0; q < 4; q++ {
						if y == 0 && (q == 0 || q == 3) || y == 4 && q < 3 {
							continue
						}
						p.set(x+q, by+y, inkLight, vendCans[(i+cans)%12])
					}
				}
			}
			rail := matVendRail
			if sale > 0.04 && sale < 0.5 { // the lights run along the rails
				step := int(sale*28) + 3*r + st.pick(vendSalt+12, st.eventKey(), n)
				if step%n == i {
					rail = matWhite
				}
			}
			p.rect(x, by+tall+1, x+3, by+tall+2, inkLight, rail)
		}
	}
}

// stocked is the bottle in a shelf's slot: each showing stocks its shelves its own way.
func stocked(st ambientState, r, i int) drink {
	return vendRows[(st.pick(vendSalt+10, 0, len(vendRows))+r)%len(vendRows)][(i+st.pick(vendSalt+11, 0, 12))%12]
}

// sold is the bottle this Enter buys: its shelf, its slot, and what it is.
func (v vendLayout) sold(st ambientState) (r, i int, d drink) {
	r = st.pick(vendSalt+13, st.eventKey(), max(1, v.rows-1))
	i = st.pick(vendSalt+17, st.eventKey(), v.n)
	return r, i, stocked(st, r, i)
}

func (v vendLayout) drawBottle(p *pen, x, y0 int, d drink) {
	for y := 0; y < 12; y++ {
		mat := d.body
		if y < 4 {
			mat = d.cap
		} else if y < 8 {
			mat = d.label
		}
		for q := 0; q < 4; q++ {
			if y < 3 && (q == 0 || q == 3) || y == 7 {
				continue
			}
			p.set(x+q, y0+y, inkLight, mat)
		}
	}
}

// drawDoor: the card reader's column, the poster and coin slot, and the tray.
func (v vendLayout) drawDoor(p *pen, st ambientState) {
	x0, y0, n, d := v.x0, v.y0, v.n, v.door
	col := x0 + 6*n + 9 // the right-hand column
	round := func(cx, cy, r float64, mat pixelMat) {
		p.disc(cx, cy, r+2.6, inkNone, matNone)
		p.ring(cx, cy, r, inkHero, mat)
	}
	round(float64(col)+3.5, float64(y0)+11.5, 4.5, matWhite)
	p.rect(col+3, y0+9, col+4, y0+14, inkHero, matWhite)
	v.inset(p, col, y0+24, col+7, y0+41, toneSteel.at(0.75))
	p.rect(col+1, y0+26, col+6, y0+30, inkLight, matVendRail)
	p.rect(col+3, y0+35, col+4, y0+36, inkLight, matVendCard)
	tray := d + 9
	if v.poster {
		tray = d + 29
		v.inset(p, x0+8, d+4, x0+17, d+15, matWhite)
		p.rect(x0+10, d+6, x0+15, d+9, inkHero, matVendNotice)
		p.rect(x0+10, d+12, x0+15, d+12, inkHero, toneSteel.at(0.7))
		if n >= 10 {
			px := x0 + 24 + 3*(n-10)
			v.inset(p, px, d+3, px+23, d+22, matVendPoster)
			for y := d + 4; y < d+22; y++ {
				for x := px + 1; x < px+23; x++ {
					a, b := (float64(x-px)-11.5)/7.6, (float64(d+13-y)+0.2)/7.2
					a2, b2 := float64(a*a), float64(b*b)
					q := a2 + b2 - 1
					if float64(float64(q*q)*q)-float64(float64(a2*b2)*b) <= 0 { // a heart
						p.set(x, y, inkLight, matWhite)
					}
				}
			}
		}
		slot := float64(x0+6*n) - 2.5
		if n >= 7 {
			round(slot, float64(d)+12.5, 5.5, matVendRing)
			p.rect(roundInt(slot-2.5), d+12, roundInt(slot+2.5), d+13, inkLight, matWhite)
		}
		round(float64(col)+1.5, float64(d)+5.5, 3.6, matVendRing)
		p.line(float64(col), float64(d+7), float64(col+3), float64(d+4), inkLight, matWhite)
		v.inset(p, col-1, d+30, col+6, d+36, toneSteel.at(0.85))
		for x := x0 + 3*n - 4; x < x0+3*n+24; x++ { // the vent
			p.erase(x, d+45)
			p.erase(x, d+46)
			if x%2 == 0 {
				p.erase(x, d+47)
			}
		}
	}
	v.inset(p, x0+10, tray, x0+6*n-1, tray+11, toneSteel.at(0.85))
	p.rect(x0+12, tray+2, x0+6*n-3, tray+2, inkNear, toneSteel.at(0.4))
	sale := vendRun(st)
	if sale < 0.42 {
		return
	}
	// The bottle rolls in on its side and settles; it fades with the event.
	_, _, sold := v.sold(st)
	bx := x0 + 14 + roundInt(clampF((sale-0.42)*50, 0, 8))/2*2 + 2*st.pick(vendSalt+14, st.eventKey(), max(1, 3*n-20))
	fade := clampF((1-sale)/0.1, 0, 1)
	for y := 0; y < 4; y++ {
		for x := 0; x < 16; x++ {
			if x > 13 && (y == 0 || y == 3) || x == 5 || x == 11 || !iceDither(x, y, fade, vendSalt+15) {
				continue
			}
			mat := sold.body
			if x > 5 && x < 11 {
				mat = sold.label
			} else if x > 11 {
				mat = sold.cap
			}
			p.set(bx+x, tray+5+y, inkLight, mat)
		}
	}
}

func (v vendLayout) drawBin(p *pen) {
	x, y0, y1 := v.bin, v.y1-29, v.y1+2
	p.blank(x, y0, x+19, y1)
	p.box(x, y0, x+19, y1, inkNear, toneSteel.at(0.4))
	for y := y0 + 2; y < y1; y++ { // the machine's light on its near side
		if iceDither(x+1, y, 0.8, vendSalt+16) {
			p.set(x+1, y, inkNear, matVendSideLit)
		}
	}
	p.box(x+5, y0+5, x+14, y0+8, inkNear, toneSteel.at(0.75))
}

// drawGround: the wet street, the snow or the fallen petals, in the light of the machine.
func (v vendLayout) drawGround(p *pen, an spaceAnchor, wx streetWeather, t float64) {
	lo, hi := p.span(an)
	x0, x1, top := float64(v.x0), float64(v.x1+vendSide), v.y1+3
	mid, half := (x0+x1)/2, (x1-x0)/2
	deep := math.Max(12, float64(min(p.bot-top, 26)))
	wet := [7]tones{toneWetRed, toneWetPale, toneWetPale, toneWetBlue, toneWetPale, toneWetPale, toneWetRed}
	for y := top; y < min(p.bot, top+26); y++ {
		fy := float64(y)
		k := float64(y-top) / deep
		ripple := sinOf(float64(fy*1.1)-float64(t*1.5)) * (0.6 + float64(1.6*k))
		row := 0.45 + float64(0.8*chrNoise(float64(fy*0.8)-float64(t*0.6), vendSalt+20))
		for x := int(lo); x <= int(hi); x++ {
			fx := float64(x)
			e := clampF(math.Min((fx-lo)/40, (hi-fx)/30), 0, 1)
			off := (fx - mid) / (half * 1.33)
			off2 := float64(off * off)
			lamp := mbExp(-float64(off2 * off2))
			switch wx {
			case weatherRain:
				if y < top+2 {
					continue
				}
				sx := fx + ripple
				u := (sx - x0) / (x1 - x0)
				edge := clampF(math.Min(u+0.14, 1.14-u)*4, 0, 1)
				d := edge * (0.3 + float64(0.95*chrNoise(math.Floor(sx/2)*0.5, vendSalt+21))) * row * (1 - float64(0.85*k))
				if iceDither(x, y, d, vendSalt+22) {
					p.set(x, y, inkMid, wet[int(clampF(u, 0, 0.999)*7)].at(k*0.9))
				}
			case weatherSnow:
				crest := float64(top) - 1 + float64(2.2*chrNoise(fx*0.06, vendSalt+23))
				g := lamp * (1 - float64(0.9*k))
				if fy < crest {
					continue
				}
				if fy < crest+1 {
					if iceHash(x, 1, vendSalt+24) < e {
						p.set(x, y, inkNear, toneSnow.at(0.35+float64(0.65*g)))
					}
				} else if iceDither(x, y, float64(g*0.85*(0.7+float64(0.5*chrNoise2(fx*0.13, fy*0.5, vendSalt+25))))+float64(0.06*e*(1-k)), vendSalt+26) {
					p.set(x, y, inkMid, toneSnowLit.at(g*1.2))
				}
			case weatherBlossom:
				g := lamp * (1 - float64(0.75*k))
				if iceHash(x/2, y, vendSalt+27) < (0.05+float64(0.3*g))*e*(0.4+float64(1.2*chrNoise2(fx*0.09, fy*0.4, vendSalt+28))) {
					p.set(x, y, inkMid, tonePetal.at(0.3+float64(0.7*g)))
				}
			}
		}
	}
	if wx == weatherSnow {
		return
	}
	for x := int(lo); x <= int(hi); x++ { // the kerb, a few broken strokes either side
		fx := float64(x)
		if (fx < x0-6 || fx > x1+4) && chrNoise(fx*0.05, vendSalt+29) > 0.38 && iceHash(x, 2, vendSalt+30) > 0.2 && p.c.at(x, top) == inkNone {
			p.set(x, top, inkMid, toneSteel.at(0.2))
		}
	}
}

// ledge lays the day's leavings along a top edge: a quilt of snow, or a few petals.
func ledge(p *pen, wx streetWeather, x0, x1, y, thick int, salt uint32) {
	for x := x0; x <= x1; x++ {
		switch wx {
		case weatherSnow:
			e := math.Min(1, float64(min(x-x0, x1-x))/3+0.35)
			h := roundInt(float64(thick) * e * (0.6 + float64(0.6*chrNoise(float64(x)*0.17, salt))))
			for k := 0; k <= h; k++ {
				p.set(x, y-k, inkLight, toneSnow.at(1))
			}
		case weatherBlossom:
			if iceHash(x/2, y, salt) > 0.72 {
				p.set(x, y, inkLight, tonePetal.at(0.6))
			}
		}
	}
}

// drawBough: a cherry bough in full flower, reaching in from the top right.
func (v vendLayout) drawBough(p *pen, an spaceAnchor, st ambientState, t float64) {
	_, hi := p.span(an)
	ox, oy := hi-240, float64(p.top)
	sway := sinOf(t*0.5) * 0.8
	limbs := [6][4]float64{{246, 0, 216, 9}, {216, 9, 186, 13}, {212, 10, 198, 25}, {230, 5, 224, 30}, {192, 12, 176, 22}, {224, 28, 214, 38}}
	for _, l := range limbs {
		for q := 0.0; q < 2; q++ {
			p.line(ox+l[0], oy+l[1]+q, ox+l[2]+sway, oy+l[3]+q, inkNear, matBark)
		}
	}
	salt := st.mix(vendSalt + 40)
	for i := 0; i < 44; i++ {
		l := limbs[i%len(limbs)]
		h := func(k int) float64 { return hash01(i*8+k, salt) }
		u := 0.08 + float64(0.97*h(1))
		bx := ox + lerpF(l[0], l[2], u) + float64(sway*u) + float64((h(2)-0.5)*8)
		by := oy + lerpF(l[1], l[3], u) + float64((h(3)-0.5)*10)
		r := 1.5 + float64(3*h(4)*h(5))
		cx, cy := roundInt(bx), roundInt(by)
		for y := -5; y <= 5; y++ {
			for x := -5; x <= 5; x++ {
				d := far(float64(x), float64(y)) / r
				if d > 1 || iceHash(x, y, salt+uint32(i)) > 1.15-float64(0.55*d) {
					continue
				}
				mat := tonePetal.at(0.6)
				if float64(y) < -r*0.2 {
					mat = tonePetal.at(1)
				} else if float64(y) > r*0.45 {
					mat = tonePetal.at(0.4)
				}
				p.set(cx+x, cy+y, inkHero, mat)
			}
		}
	}
}

// drawFall: the day's rain, snow or petals, over the whole chat's blank space, brighter near
// the machine. The clock carries it, typing hurries it and brings more of it.
func (v vendLayout) drawFall(p *pen, st ambientState, wx streetWeather, t float64) {
	w, band := float64(p.c.w), float64(p.bot-p.top)
	e := st.typedEnergyEased()
	slots := [3]float64{100, 170, 130}[wx] * clampF(w*band/34560, 0.4, 3)
	share := 0.52 + float64(0.48*e)
	salt := st.mix(vendSalt + 50)
	period, wide := band+10, w+30
	for i := 0; i < int(slots); i++ {
		h := func(k int) float64 { return hash01(i*8+k, salt) }
		if h(0) > share {
			continue
		}
		z := h(1)
		var x, y float64
		switch wx {
		case weatherRain:
			y = wrapModF(float64(h(2)*period)+float64(t*(34+float64(16*z)))+float64(st.typedPos*2.2), period) - 5
			x = float64(h(3)*wide) - float64(0.22*y)
		case weatherSnow:
			y = wrapModF(float64(h(2)*period)+float64(t*(4+float64(9*z)))+float64(st.typedPos*0.5), period) - 5
			x = wrapModF(float64(h(3)*wide)-float64(st.typedPos*(0.4+float64(0.6*z))), wide) - 10 + float64(sinOf(float64(t*0.6)+float64(i))*(1+float64(3*z))) - float64(0.12*y)
		case weatherBlossom:
			y = wrapModF(float64(h(2)*period)+float64(t*(5+float64(7*z)))+float64(st.typedPos*0.4), period) - 5
			x = wrapModF(float64(h(3)*wide)-float64(t*(2+float64(3*z)))-float64(st.typedPos*(0.6+float64(0.6*z))), wide) - 10 + float64(sinOf(float64(t*0.9)+float64(2*i))*(3+float64(4*z)))
		}
		near := clampF(1-far(x-v.lx, float64(p.top)+y-v.ly)/85, 0, 1)
		X, Y := roundInt(x), p.top+roundInt(y)
		if v.covers(X, Y) {
			continue
		}
		drop := func(mat pixelMat) func(x, y int) {
			return func(x, y int) {
				if !v.covers(x, y) {
					p.air(x, y, inkMid, inkNear, mat)
				}
			}
		}
		switch wx {
		case weatherRain:
			put := drop(toneRain.at(0.15 + float64(0.85*near)))
			for k := 0; k < 4; k++ {
				put(roundInt(x-float64(0.22*float64(k))), Y+k)
			}
		case weatherSnow:
			put := drop(toneSnow.at(0.1 + float64(0.5*z) + float64(0.4*near)))
			put(X, Y)
			if z > 0.75 {
				put(X+1, Y)
				put(X, Y+1)
				put(X+1, Y+1)
			}
		case weatherBlossom:
			petal(drop(tonePetal.at(0.2+float64(0.4*z)+float64(0.4*near))), X, Y, float64(t*2.2)+float64(i), z > 0.35)
		}
	}
}

// covers reports whether the weather can't be seen at (x, y): behind the machine or the bin,
// or down on the ground.
func (v vendLayout) covers(x, y int) bool {
	if y >= v.y1+3 {
		return true
	}
	return x >= v.x0 && x <= v.x1+vendSide && y >= v.y0 || v.bin > 0 && x >= v.bin && x <= v.bin+19 && y >= v.y1-29
}

const vendingToast = "✦ vending · a night street, its weather new each day · typing thickens it · Enter: a bottle drops"

// vendingReadout is the HUD figure: the day's weather, and what's been sold.
func vendingReadout(st ambientState) string {
	if st.sends > 0 {
		return fmt.Sprintf("%s · %d sold", st.weather(), st.sends)
	}
	return st.weather().String()
}
