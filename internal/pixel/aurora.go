package pixel

import "math"

// ---------------------------------------------------------------------------------------
// /pixel aurora: a curtain of light folding slowly across the top of the sky, in dots.
//
// An aurora is a thin sheet hanging from about 100 km up, and what you see is how much of it
// lies along your line of sight: it's faint where you look through it square on, and bright
// where it folds and you look along it. So the curtain here is a ribbon wandering over the
// ground, folds and all, and its light is added up where it lands on the screen. Each part of
// it is brightest at its lower edge, where most of the electrons stop, and fades upwards; the
// rays in it follow the Earth's field, so they lean together towards a point high overhead.

// auroraSky is the light on the sky, a value for each dot: how much, and how high up its
// curtain it comes from.
type auroraSky struct {
	w, h        int
	top         float64
	light, high []float64
	calm        float64 // how much light there is in all, but for the lower curtain's from typing, and Enter's
}

// auroraSheet is one curtain.
type auroraSheet struct {
	salt         uint32
	foot, tall   float64 // where its lower edge hangs, and how tall it is, in dots
	bright, tint float64 // how bright; and how much higher up its colours are taken from
	speed        float64
}

// auroraCalm is how much light a calm sky has, a dot of it.
const auroraCalm = .24

func drawAuroraField(c *dotCanvas, an spaceAnchor, st ambientState) {
	top, bottom := math.Ceil(an.chatTop), math.Min(an.chatBottom, float64(c.h))
	if c.w <= 0 || bottom-top < 12 {
		return
	}
	drawAuroraStars(c, st, top, bottom)
	band := (bottom - top) * .56
	s := &auroraSky{w: c.w, h: int(band) + 6, top: top}
	s.light, s.high = make([]float64, s.w*s.h), make([]float64, s.w*s.h)
	burst := auroraBurstFor(an, st)
	s.hang(auroraSheet{salt: st.mix(55), foot: band * .44, tall: band * .22, bright: .3 + float64(.1*st.vary(960, 0)) + float64(.25*st.easedEnergy()), tint: .45, speed: .7}, an, st, burst)
	s.hang(auroraSheet{salt: st.mix(53), foot: band * .74, tall: band * .26, bright: 1, speed: 1}, an, st, burst)
	s.draw(c, st, burst)
}

func drawAuroraStars(c *dotCanvas, st ambientState, top, bottom float64) {
	n := float64(c.w) * (bottom - top) / 1300
	if st.seed != 0 {
		n *= 1 + float64(.25*st.vary(950, 0))
	}
	c.use(matWarpFar)
	for i := range int(n) {
		c.set(int(hash01(i, st.mix(951))*float64(c.w)), int(top+float64(hash01(i, st.mix(952))*(bottom-top))), inkFar)
	}
}

// auroraBurst is Enter's substorm: the curtain flares at one spot, and the flare spreads along it.
type auroraBurst struct {
	x, wide, power float64
	all            bool // the classic showing's lights the whole sky
	hem            bool // its lower edge glows pink
}

func auroraBurstFor(an spaceAnchor, st ambientState) (b auroraBurst) {
	if st.event <= 0 {
		return b
	}
	b.power = ambientSwell(st)
	b.hem = b.power > .3
	b.all = st.seed == 0
	k := st.eventKey()
	b.x = an.cx + float64(.4*an.r*st.vary(961, k))
	b.wide = an.r * (.3 + float64(.08*st.vary(962, k)) + float64(.3*st.eventClock()/pixelEventTicks))
	return b
}

func (b *auroraBurst) at(x float64) float64 {
	if b.power <= 0 {
		return 0
	}
	if b.all {
		return b.power
	}
	d := (x - b.x) / b.wide
	return b.power * math.Exp(-float64(d*d))
}

// hang adds one curtain's light to the sky.
func (s *auroraSky) hang(sh auroraSheet, an spaceAnchor, st ambientState, burst auroraBurst) {
	energy := st.easedEnergy()
	t := (float64(st.drift*1.5) + float64(st.pos*.22)) * sh.speed
	w := float64(s.w)
	zenith := an.cx // the rays lean towards a point above the open sky
	// The ribbon, in steps along its own length: a slow meander with folds in it, deep enough
	// in places to double back on itself.
	const (
		past   = 200 // how far past the sky's sides it runs, so that no fold pulls its end into view
		perDot = 1.8
	)
	span := w + 2*past
	folds := span / 330
	n := int(span * perDot)
	for i := range n + 1 {
		u := float64(i) / float64(n) // along the ribbon
		p := float64(u * folds)
		wave := func(rate, move float64, k uint32) float64 {
			return noise1(float64(p*rate)+float64(t*move)+float64(50*float64(k)), sh.salt+k) - .5
		}
		deep := 1 + float64(.3*energy)
		x := float64(u*span) - past + float64(deep*(float64(170*wave(1, .008, 1))+float64(120*wave(2.6, -.012, 2))))
		if x < -4 || x > w+4 {
			continue
		}
		// How far off it is here: the far parts hang lower and look smaller.
		// (The swing levels off, so that its foot stays in the sky.)
		far := float64(2.1*wave(.9, .005, 3)) + float64(1.9*wave(2.4, -.012, 4))
		away := .5 + float64(.55*far/math.Sqrt(1+float64(far*far)))
		foot := sh.foot + float64(sh.foot*.62*(away-.5))
		size := 1.35 - float64(.7*away)
		// The rays: brighter lines of electrons, streaming along the ribbon.
		ray := noise1(float64(u*span*.11)+float64(t*1.3), sh.salt+7)
		fine := noise1(float64(u*span*.38)-float64(t*.8), sh.salt+8)
		ray = .12 + float64(1.3*ray*ray*ray) + float64(.4*fine*fine)
		patch := smoothstep(.12, .85, noise1(float64(p*1.1)-float64(t*.05), sh.salt+9))
		flare := burst.at(x)
		power := sh.bright * ray * (.12 + float64(1.1*patch) + float64(.5*flare)) * (.75 + float64(.55*energy) + float64(1.1*flare)) * (1.45 - float64(.6*away)) / perDot * 1.9
		tall := sh.tall * size * (.5 + float64(.9*ray)) * (1 + float64(.3*energy) + float64(.35*flare))
		s.calm += float64(sh.bright * ray * (.12 + float64(1.1*patch)) * (1.45 - float64(.6*away)) * sh.tall * size * (.5 + float64(.9*ray)))
		lean := (zenith - x) / (w * 2.6)
		glow := 0. // the hem's own light, which shows even where the curtain is thin
		if burst.hem && sh.tint == 0 {
			glow = float64(.55 * smoothstep(.45, .9, flare/burst.power))
		}
		for y := min(s.h-1, int(foot)+2); y >= 0; y-- {
			up := (foot - float64(y)) / tall
			in := power * math.Exp(-1.5*up)
			if up < 0 { // the lower edge is sharp, but not a cut
				in = power * .45 * (1 + float64(up*tall/3))
			}
			if d := float64(up * tall / 2.5); glow > 0 && d < 2 {
				in += float64(glow * math.Exp(-float64(d*d)))
			}
			if in <= .004 {
				if up > 0 {
					break
				}
				continue
			}
			at := x + float64(lean*float64(up*tall))
			gx := int(math.Floor(at))
			part := at - math.Floor(at)
			for k, share := range [2]float64{1 - part, part} {
				if q := gx + k; q >= 0 && q < s.w {
					s.light[y*s.w+q] += float64(in * share)
					s.high[y*s.w+q] += float64(in * share * (math.Max(0, up) + sh.tint))
				}
			}
		}
	}
}

// draw turns the light into dots: more of them the more light, green low down on a curtain, then
// teal, then violet.
func (s *auroraSky) draw(c *dotCanvas, st ambientState, burst auroraBurst) {
	// Every showing, and every moment of it, has about as much light in its sky.
	gain := clampF(math.Pow(auroraCalm*float64(s.w*s.h)/math.Max(s.calm, 1), .9), .5, 3.2)
	greenTo := .62 + float64(.12*st.vary(958, 0))
	tealTo := 1.15 + float64(.15*st.vary(959, 0))
	for y := range s.h {
		gy := int(s.top) + y
		for x := range s.w {
			in := float64(s.light[y*s.w+x] * gain)
			if in < .07 { // too faint to see
				continue
			}
			if share := 1 - math.Exp(-1.2*(in-.07)); evenNoise(x, gy) > share {
				continue
			}
			up := float64(s.high[y*s.w+x] * gain / in)
			mat, ink := matAuroraGreen, inkMid
			switch {
			case up < .06+float64(.14*hash01(x/2, 78)) && burst.hem && burst.at(float64(x)) > burst.power*(.3+float64(.45*hash01(x/3, 77))):
				mat, ink = matAuroraPink, inkNear
			case up < greenTo:
				if in > .9 {
					ink = inkNear
				}
			case up < tealTo:
				mat, ink = matAuroraTeal, inkFar
			default:
				mat, ink = matAuroraViolet, inkFar
			}
			c.use(mat)
			c.set(x, gy, ink)
		}
	}
}
