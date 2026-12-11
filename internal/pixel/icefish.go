package pixel

import (
	"math"
	"strconv"
)

// /pixel icefish — jigging through the sea ice on an Arctic night, seen from afar. An Inuit
// fisher kneels with his back to us beside his igloo: a round hood with a pale fur ruff
// peeking round its edge, a bell-shaped caribou parka with a pale hem, two boot soles under
// it. The igloo's snow-block dome is moonlit from the moon's side and keeps a cool rim on its
// shadow side; its entrance tunnel faces him, the doorway glowing warm, a little amber seeping
// through the seams on that side and spilling across the snow towards him. A small lantern sits
// between them in its own faint pool. On his other side, a little up the ice, is the hole: a
// short jig stick angles out from his mitten and the line drops into it. Above, sparse stars,
// a crescent moon and, far off, the horizon and a few low ice ridges. Now and then, slowly, a
// faint green aurora hangs over the open sky for a while and fades again.
//
// The group always reads outward from the prose: igloo, then him, then the hole, mirrored if
// the open space is on the prose's other side; everything of the land keeps to the open space.
//
// He hardly moves: every few seconds the stick lifts and drops (the jig) and the line follows,
// a breath rises past his hood now and then, and the ruff stirs in the gusts. Typing strengthens
// the wind, from light flurries to a blowing squall. Enter: a catch. The line goes taut and the
// stick dips, slush splashes at the hole, and a fish arcs out towards the open side, glints at
// the top of its arc, flops on the ice beside the hole and fades. It only ever adds light over
// the picture and leaves nothing behind.
//
// Like rain, it's a pure function of the clock: snow, gusts, jigs, breaths and the aurora are
// placed from their own clocks and hashes, and the fill is an ordered (Bayer) dither with a
// little hash in it, fixed to the canvas, so nothing shimmers at rest.

const (
	iceSalt = 0x1CEF00 // base salt for the scene's hashes

	iceSecs      = 3.0  // seconds per unit of drift (0.12 s a tick)
	iceWindIdle  = 20.0 // dots of wind travel per unit of drift (about 7 dots a second at rest)
	iceWindType  = 1.6  // dots of wind travel per dot typed (flat out about 4× the rest pace)
	iceFallIdle  = 6.0  // dots a flake falls per unit of drift (2 dots a second)
	iceFallType  = 0.25 // dots a flake falls per dot typed
	iceSnowRest  = 0.02 // the share of snow slots falling at rest (typing raises it to all)
	iceJigEvery  = 3.6  // seconds between jigs
	iceJigLen    = 0.9  // how long a jig takes (seconds)
	iceBreathGap = 6.4  // seconds between breaths that show
	iceBreathLen = 2.4  // how long a breath takes to rise and vanish (seconds)
	iceGustEvery = 11.0 // seconds between gusts at rest
	iceGustLen   = 4.0  // how long a gust blows (seconds)

	// The aurora: time is cut into slots; some slots (never the first two) host a display that
	// fades in, holds and fades out within the slot.
	iceAuroraSlot = 150.0 // seconds a slot
	iceAuroraOdds = 0.3   // the share of slots with an aurora
	iceAuroraFade = 30.0  // seconds it takes to fade in (and out)
	iceAuroraLead = 10.0  // seconds into its slot it starts to show
	iceAuroraGap  = 3.0   // dots between the aurora's rays

	// Enter's catch, in ticks of the micro-event.
	iceBendIn   = 0.6 // the stick dips over this long
	iceLaunch   = 2.0 // the fish breaks the surface
	iceFlight   = 5.0 // and is in the air this long
	iceLie      = 3.5 // it lies on the ice this long
	iceFadeOut  = 2.5 // then fades over this long
	iceSplashIn = 3.5 // the splash ring spreads and fades over this long
)

// The figure, in figure units (dots at scale 1): u across, towards the hole (+) and away from
// the igloo (-); v up from the hem line.
const (
	iceHoodV, iceHoodRX, iceHoodRY = 19.6, 4.9, 5.1 // the hood, an ellipse
	iceFigU0, iceFigU1             = -12.0, 14.0    // the figure's extent across (the ruff and mitten included)
	iceFigV0, iceFigV1             = -2.4, 25.6     // and up (the boot soles to the ruff's top)
	iceFigScale                    = 0.85           // dots a figure unit at layout scale 1
)

var (
	iceHand   = [2]float64{12.0, 9.8}  // where the stick leaves his mitten
	iceTip    = [2]float64{15.0, 12.0} // the stick's tip at rest
	iceHoleAt = [2]float64{16.4, -2.8} // the hole's middle
	iceMouth  = [2]float64{6.6, 20.4}  // just past the hood on the hole side, where his breath shows
)

// icePart is one figure dot's part.
type icePart uint8

const (
	icePartNone icePart = iota
	icePartBody
	icePartHood
	icePartRuff
	icePartMitten
	icePartBoot
	icePartTrim
)

// iceHalfWidth is the parka's half-width v up from the hem, seen from behind: a bell, wide at
// the hem and rounding over the shoulders (-1 off it).
func iceHalfWidth(v float64) float64 {
	if v < 0 || v > 16.8 {
		return -1
	}
	if v <= 12 {
		return 10.4 - float64(2.8*(v/12))
	}
	t := (v - 12) / 4.8
	return float64(7.6 * math.Sqrt(math.Max(0, 1-float64(t*t))))
}

// iceSegDist is the distance from (px, py) to the segment a–b.
func iceSegDist(px, py, ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	t := clampF((float64((px-ax)*dx)+float64((py-ay)*dy))/(float64(dx*dx)+float64(dy*dy)), 0, 1)
	return math.Hypot(px-(ax+float64(t*dx)), py-(ay+float64(t*dy)))
}

// icePartAt is the figure's part at figure point (u, v). stir turns the ruff's tufts and puff
// fluffs them out a little (a gust).
func icePartAt(u, v, stir, puff float64) icePart {
	p := icePartNone
	for _, bu := range [2]float64{-4.8, 4.8} { // the boot soles, kneeling, under the hem
		a, b := (u-bu)/2.7, (v+0.6)/1.4
		if float64(a*a)+float64(b*b) <= 1 {
			p = icePartBoot
		}
	}
	if w := iceHalfWidth(v); w > 0 && math.Abs(u) <= w {
		p = icePartBody
		if v < 2.2 {
			p = icePartTrim
		}
	}
	if iceSegDist(u, v, 6.0, 12.6, 10.2, 9.4) <= 2.0 { // his arm, held out towards the hole
		p = icePartBody
	}
	if math.Hypot(u-11.3, v-9.2) <= 1.5 {
		p = icePartMitten
	}
	hu, hv := u/iceHoodRX, (v-iceHoodV)/iceHoodRY
	r := math.Sqrt(float64(hu*hu) + float64(hv*hv))
	if r <= 1 {
		return icePartHood
	}
	// The fur ruff peeks out round the hood's edge: a soft, tufted rim.
	if p == icePartNone && v > 15.5 {
		ang := math.Atan2(v-iceHoodV, u)
		tuft := 0.5 + float64(0.5*math.Cos(float64(ang*11)+0.7+stir))
		if r < 1.16+float64(0.1*tuft)+puff {
			p = icePartRuff
		}
	}
	return p
}

// iceView is the scene's layout on the canvas, in dots.
type iceView struct {
	w, top, bottom float64
	dir            float64 // +1: the group reads left to right (igloo, him, hole); -1 mirrored
	wind           float64 // which way the wind blows (+1 to the right)
	k              float64 // the group's scale (1 at 184×44 beside the prose)
	rich           float64 // how much room there is for the fuller look (0 a tight terminal … 1)
	s              float64 // dots a figure unit
	lo, hi         float64 // the open space's span (an.cx ± an.r, on the canvas)
	edge           float64 // the open space's edge on the prose side, where the land starts
	fx, by         float64 // the figure's middle and his hem line
	hz             float64 // the horizon
	gx, gy, gr, gh float64 // the igloo: middle, base, radius and height
	courses        int     // the igloo's courses of blocks
	ox, ob         float64 // its doorway: middle and foot
	lx, ly         float64 // the lantern's foot
	hx, hy         float64 // the hole's middle
	mx, my, mr     float64 // the moon
	solid          []bool  // cells the snow keeps out of (the figure, igloo, lantern, moon)
	cw             int     // solid's row length, in cells
}

func iceLayout(c *dotCanvas, an spaceAnchor, st ambientState) iceView {
	v := iceView{w: float64(c.w), top: an.chatTop, bottom: math.Min(an.chatBottom, float64(c.h)), dir: 1}
	if an.cx < v.w/2-2 { // the open space is on the left: mirror the group
		v.dir = -1
	}
	v.wind = v.dir
	if st.pick(iceSalt+2, 0, 3) == 2 { // now and then the wind blows back towards the igloo
		v.wind = -v.dir
	}
	band := v.bottom - v.top
	v.lo, v.hi = math.Max(1, an.cx-an.r), math.Min(v.w-2, an.cx+an.r)
	span := v.hi - v.lo
	v.k = clampF(math.Min(band/156, span/128), 0.5, 1.3)
	v.s = float64(iceFigScale * v.k)
	// The room for detail. The clutter budget is twice rain's lit cells at rest, which grow
	// with the columns (and a little with the rows); the thinned scene's own cells grow with
	// the group's size (k²) and the columns, and the fuller look costs more on top. Estimated
	// (a little on the safe side, from measuring both at sizes from 100×36 to 260×60), the
	// share of the fuller look that fits: tight terminals (120×40 and smaller) get the thinned
	// look, wide ones the full one, the igloo's blocks drawn as densely as the sketch and the
	// sky and the snow richer.
	cols, dr := float64(c.w)/2, clampF(float64(c.h)/4-36, 0, 24)
	k2 := float64(v.k * v.k)
	budget := float64((2.2-float64(0.018*dr))*cols) + 23 + float64(5.1*dr)
	thin := float64(180*k2) + float64(0.25*cols) + 93 + float64(1.5*math.Max(0, dr-8))
	full := 20 + float64(k2*(55+float64(0.3*cols)))
	v.rich = clampF((budget-12-thin)/float64(0.88*full), 0, 1)
	v.edge = v.lo
	if v.dir < 0 {
		v.edge = v.hi
	}
	// The group runs from the igloo's far side (-87k) to the furthest landing (+36k), centred
	// in the open space.
	mid := (v.lo + v.hi) / 2
	v.fx = math.Round(mid + float64(v.dir*float64(25.5*v.k)))
	v.by = math.Round(v.bottom - float64(20*v.k))
	v.hz = math.Round(v.by - float64(31*v.k)) // low enough to pass behind the dome
	// The igloo: about 1.6 times his height, set a little back (its foot a few dots up the
	// ice from his), with room between them for the lantern and the dog.
	v.gr = math.Round(float64(30 * v.k))
	v.gh = math.Round(float64(1.12 * v.gr))
	v.gx = math.Round(v.fx - float64(v.dir*float64(56*v.k)))
	v.gy = math.Round(v.by - float64(8*v.k))
	v.courses = int(clampF(math.Round(v.gh/lerpF(6.8, 5.6, v.rich)), 3, 6))
	v.ox, v.ob = math.Round(v.gx+float64(v.dir*float64(0.5*v.gr))), v.gy+math.Round(float64(2.5*v.k))
	v.lx, v.ly = math.Round(v.fx-float64(v.dir*(float64(31*v.k)+float64(20*huskyGrow(v.k))))), v.by+2
	v.hx, v.hy = v.at(iceHoleAt[0], iceHoleAt[1])
	// The moon, high over the open side: its light rims the igloo and his far side.
	v.mr = math.Max(3, math.Round(float64(6*v.k)))
	v.mx = an.cx + float64(v.dir*float64(an.r*(0.66+float64(0.08*st.vary(iceSalt+3, 0)))))
	v.mx = clampF(v.mx, v.mr+3, v.w-v.mr-3)
	v.my = v.top + float64((v.hz-v.top)*(0.25+float64(0.06*st.vary(iceSalt+4, 0))))
	v.my = math.Max(v.my, v.top+v.mr+2)
	v.cw = c.w/2 + 1
	v.solid = make([]bool, v.cw*(c.h/4+1))
	return v
}

// at maps a figure point (u, v) to the canvas.
func (v iceView) at(u, w float64) (float64, float64) {
	return v.fx + float64(v.dir*float64(u*v.s)), v.by - float64(w*v.s)
}

// out is how far canvas x lies into the open space from its prose-side edge (negative over
// the prose).
func (v iceView) out(x float64) float64 { return float64(v.dir * (x - v.edge)) }

// fromEdge is the canvas x d dots into the open space.
func (v iceView) fromEdge(d float64) float64 { return v.edge + float64(v.dir*d) }

// reach is how far the land runs into the open space: to the canvas's far side.
func (v iceView) reach() float64 {
	if v.dir > 0 {
		return v.w - 1 - v.edge
	}
	return v.edge
}

// block marks the cell holding dot (x, y) as one the snow keeps out of.
func (v iceView) block(x, y int) {
	if x < 0 || y < 0 || x >= int(v.w) || y >= int(v.bottom) {
		return
	}
	if i := (y/4)*v.cw + x/2; i < len(v.solid) {
		v.solid[i] = true
	}
}

func (v iceView) blocked(x, y int) bool {
	if x < 0 || y < 0 {
		return false
	}
	i := (y/4)*v.cw + x/2
	return i < len(v.solid) && v.solid[i]
}

// icePut lights a dot, only ever raising its ink (so nothing drawn later dims or blanks what's
// already there).
func icePut(c *dotCanvas, x, y int, ink uint8, mat pixelMat) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h || ink < c.at(x, y) {
		return
	}
	c.use(mat)
	c.set(x, y, ink)
}

// iceSet lights a dot whatever is there (for the solid shapes, drawn back to front).
func iceSet(c *dotCanvas, x, y int, ink uint8, mat pixelMat) {
	c.use(mat)
	c.set(x, y, ink)
}

// iceHash is a still per-dot hash in [0, 1).
func iceHash(x, y int, salt uint32) float64 { return hash01(x*73856093^y*19349663, salt) }

// iceDither: mostly ordered (a clean, even texture), with a little hash so it isn't a grid. It
// is fixed to the canvas, so a fill never shimmers.
func iceDither(x, y int, dens float64, salt uint32) bool {
	if dens <= 0 {
		return false
	}
	th := float64(0.8*(bayer4[wrapMod(y, 4)][wrapMod(x, 4)]+0.5)/16) + float64(0.2*iceHash(x, y, salt))
	return th < dens
}

// iceTime is the scene's clock in seconds: real time, idle only (typing never hurries a jig or
// a breath).
func iceTime(st ambientState) float64 { return float64(st.drift * iceSecs) }

// iceWindE is how hard typing is blowing the wind (0..1): the eased typing throttle, so a
// keystroke freshens it rather than jolting it, and Enter's surge never does.
func iceWindE(st ambientState) float64 { return st.typedEnergyEased() }

func drawIcefishField(c *dotCanvas, an spaceAnchor, st ambientState) {
	v := iceLayout(c, an, st)
	if v.bottom-v.top < 40 {
		return
	}
	T := iceTime(st)
	e := iceWindE(st)

	v.drawSky(c, st)
	v.drawAurora(c, st, T)
	v.drawLand(c, st)
	v.drawIgloo(c)
	v.drawPool(c)
	v.drawHole(c)
	v.drawHusky(c, st)
	v.drawFisher(c, st, T, e)
	v.drawLantern(c)
	v.drawBreath(c, st, T, e)
	v.drawSnow(c, st, T, e)
	v.drawSpindrift(c, st, T, e)
	if st.event > 0 {
		v.drawCatch(c, st, T)
	}
}

// drawSky: sparse stars, most over the open space, and the crescent moon.
func (v iceView) drawSky(c *dotCanvas, st ambientState) {
	sky := v.by - float64(41*v.k) - v.top - 10 // clear of the dome's crown and the haze over the horizon
	if sky <= 0 {
		return
	}
	span := v.hi - v.lo
	open := int(float64(span*sky) / lerpF(1800, 850, v.rich) * (1 + float64(0.1*st.vary(iceSalt+12, 0))))
	rest := int(float64((v.w-span)*sky) / 2000)
	for i := 0; i < open+rest; i++ {
		var x float64
		if i < open {
			x = v.lo + float64(hash01(i, st.mix(iceSalt+10))*span)
		} else { // a few more across the rest of the sky (between the prose's lines)
			x = float64(hash01(i, st.mix(iceSalt+10)) * (v.w - span))
			if x >= v.lo {
				x += span
			}
		}
		y := v.top + float64(hash01(i, st.mix(iceSalt+11))*sky)
		if math.Hypot(x-v.mx, y-v.my) < v.mr+4 {
			continue
		}
		mat := matIceStar
		if b := hash01(i, st.mix(iceSalt+13)); b > 0.82 {
			mat = matIceStarBright
		}
		icePut(c, int(x), int(y), inkFar, mat)
	}
	// The crescent: lit on the side away from the group.
	r := v.mr
	ox, oy := v.mx-float64(v.dir*float64(0.55*r)), v.my-float64(0.25*r)
	for y := int(v.my - r - 1); y <= int(v.my+r+1); y++ {
		for x := int(v.mx - r - 1); x <= int(v.mx+r+1); x++ {
			fx, fy := float64(x), float64(y)
			d := math.Hypot(fx-v.mx, fy-v.my)
			d2 := math.Hypot(fx-ox, fy-oy)
			if d > r || d2 <= float64(0.92*r) {
				continue
			}
			ink, mat := inkNear, matIceMoon
			if d2-float64(0.6*r) < float64(0.5*r) {
				ink, mat = inkMid, matIceMoonDim
			}
			icePut(c, x, y, ink, mat)
		}
	}
	for y := int(v.my - r - 1); y <= int(v.my+r+1); y++ {
		for x := int(v.mx - r - 2); x <= int(v.mx+r+2); x++ {
			v.block(x, y)
		}
	}
}

// iceAuroraEnv is how strongly the aurora shows at time T (0..1): most slots have none, and
// in those that do it fades in over tens of seconds, holds a while and fades out.
func iceAuroraEnv(st ambientState, T float64) float64 {
	n := math.Floor(T / iceAuroraSlot)
	if n < 2 || hash01(int(n), st.mix(iceSalt+100)) >= iceAuroraOdds {
		return 0
	}
	p := T - float64(n*iceAuroraSlot)
	in := chrSmooth(iceAuroraLead, iceAuroraLead+iceAuroraFade, p)
	out := 1 - chrSmooth(iceAuroraSlot-iceAuroraLead-iceAuroraFade, iceAuroraSlot-iceAuroraLead, p)
	return float64(in * out)
}

// drawAurora: a curtain of light over the open sky. Its lower edge is a bright hem that folds
// gently, like a ribbon; from it thin rays rise and fade, long where a bundle of them is bright,
// short between, and the bundles drift slowly along the curtain. Only while iceAuroraEnv is up.
func (v iceView) drawAurora(c *dotCanvas, st ambientState, T float64) {
	env := iceAuroraEnv(st, T)
	if env <= 0 {
		return
	}
	reach := v.out(v.hi)
	if v.dir < 0 {
		reach = v.out(v.lo)
	}
	reach = math.Min(reach, float64(136*v.k)) // a curtain, not the whole sky
	if reach < 40 {
		return
	}
	salt := st.mix(iceSalt + 101)
	flow := wrapModF(float64(T*0.5), 4096)   // the rays drift along the curtain, half a dot a second
	sway := wrapModF(float64(T*0.045), 4096) // and its folds slowly travel
	base0 := v.top + float64((v.hz-v.top)*0.6)
	tilt := float64(9 * v.k) // the curtain rises a little toward the far sky
	for d := float64(18 * v.k); d < reach-4; d++ {
		fade := chrSmooth(float64(18*v.k), float64(56*v.k), d) * (1 - chrSmooth(reach-36, reach-4, d))
		if fade <= 0 {
			continue
		}
		x := roundInt(v.fromEdge(d))
		u := d / reach
		base := base0 - float64(tilt*u) +
			float64(float64(3.2*v.k)*math.Sin(float64(d/19)+sway)) +
			float64(float64(1.3*v.k)*math.Sin(float64(d/6.7)-float64(sway*1.7)))
		// The rays are thin strands, about one in three columns, sliding slowly along the curtain;
		// bundles of them run long and bright, the rest short.
		pos := d + float64(0.35*flow)
		pi := int(math.Floor(pos))
		j := int(math.Floor(pos / iceAuroraGap))
		onRay := pi-int(math.Floor(float64(float64(j)*iceAuroraGap))) == int(float64(hash01(j, salt+3)*(iceAuroraGap-1)))
		bundle := shoreNoise(pos/11, salt)
		strength := float64(0.45 + float64(0.55*hash01(j, salt+4)))
		length := float64(v.k * (6 + float64(26*float64(bundle*strength))))
		a := float64(env * fade)
		top := 2.0
		if onRay {
			top = length + 2
		}
		for kk := 0.0; kk < top; kk++ {
			y := roundInt(base - kk)
			if float64(y) < v.top || math.Hypot(float64(x)-v.mx, float64(y)-v.my) < v.mr+6 {
				continue
			}
			var dens float64
			ink, mat := inkFar, matIceAuroraDim
			if kk < 2 { // the hem: a continuous bright edge, brighter where a ray rises
				dens = float64(a * (0.45 + float64(0.3*bundle)))
				if onRay {
					dens += 0.25
				}
				ink, mat = inkMid, matIceAurora
			} else {
				t := (kk - 2) / length
				dens = float64(a*0.9) * math.Pow(1-t, 0.7)
				switch {
				case t < 0.3:
					ink, mat = inkMid, matIceAurora
				case t < 0.65:
					mat = matIceAuroraMid
				}
			}
			if dens > 0 && iceDither(x, y, dens, salt+2) {
				icePut(c, x, y, ink, mat)
			}
		}
	}
}

// drawLand: the horizon and a few far, low ice ridges, then sparse drift lines on the snow;
// all of it starting at the open space's edge, never under the prose.
func (v iceView) drawLand(c *dotCanvas, st ambientState) {
	salt := st.mix(iceSalt + 20)
	for d := 0.0; d <= v.reach(); d++ {
		x := roundInt(v.fromEdge(d))
		fade := chrSmooth(0, float64(28*v.k), d)
		if int(d)%2 == 0 && iceHash(int(d), int(v.hz), salt) < float64(lerpF(0.13, 0.3, v.rich)*fade) {
			icePut(c, x, int(v.hz), inkFar, matIceHorizon)
		}
		ridge := float64(math.Max(0, shoreNoise(d/26, salt+1)-0.5) * float64(14*v.k) * (0.7 + float64(0.3*shoreNoise(d/7, salt+2))))
		if ridge > 0.8 && (int(d)%2 == 0 || v.rich > 0.5) && iceHash(int(d), 7, salt) < float64(lerpF(0.2, 0.3, v.rich)*fade) {
			icePut(c, x, roundInt(v.hz-ridge), inkFar, matIceRidge)
		}
	}
	// Drift lines: short, dotted, thickest in their middles.
	ys := [2]float64{v.by - float64(19*v.k), v.by + float64(12*v.k)}
	for i, y0 := range ys {
		y := int(math.Round(y0))
		if float64(y) >= v.bottom-1 || float64(y) <= v.hz+1 {
			continue
		}
		start := float64(12*v.k) + float64(hash01(i, st.mix(iceSalt+21))*math.Max(1, v.reach()-float64(80*v.k)))
		length := float64(v.k * (lerpF(16, 18, v.rich) + float64(lerpF(26, 34, v.rich)*hash01(i, st.mix(iceSalt+22)))))
		for d := start; d < start+length && d < v.reach(); d++ {
			t := (d - start) / length
			if int(d)%2 != 0 || iceHash(int(d), y, salt+3) >= float64(0.7*math.Sin(float64(t*math.Pi))) {
				continue
			}
			icePut(c, roundInt(v.fromEdge(d)), y, inkFar, matIceDrift)
		}
	}
}

// drawIgloo: a tall snow-block dome, opaque (nothing behind it shows through), moonlit from
// the moon's side. Its blocks are drawn by their joints: the courses and the staggered joints
// between blocks are lit lines over a sparse, soft fill, and a firm rim keeps its outline;
// amber leaks through a few joints low on the doorway's side. The doorway faces us: an arch of
// snow blocks round a warm glow, brightest low and deeper amber up under the arch, a dark dot
// of depth between the glow and the arch, and a dark edge so the arch stands in front of the
// dome. Its light spills across the snow towards him and the lantern.
func (v iceView) drawIgloo(c *dotCanvas) {
	R, Hh := v.gr, v.gh
	courses := float64(v.courses)
	// The light, in the igloo's frame (+x towards the door and the moon, +y up, +z to us).
	const lX, lY, lZ = 0.55, 0.75, 0.45
	ln := math.Sqrt(float64(lX*lX) + float64(lY*lY) + float64(lZ*lZ))
	// First each dot's place on the dome: a block's face, a joint between blocks (a course line
	// or a joint across), or the rim; then, cell by cell (a terminal cell shows any lit dot),
	// which joints show. On the moonlit side they run nearly unbroken; towards the shadow they
	// break up, the block faces there stay dark, and only the rim holds the outline.
	x0, x1 := int(v.gx-R-1), int(v.gx+R+1)
	y0, y1 := int(v.gy-Hh-1), int(v.gy)
	gw := x1 - x0 + 1
	const (
		domeOff = iota
		domeFace
		domeJoint  // a joint across, between two blocks of a course
		domeCourse // a course line
		domeRim
	)
	cls := make([]uint8, gw*(y1-y0+1))
	lit := make([]float64, len(cls))
	warmth := make([]float64, len(cls))
	inside := func(x, y int) bool {
		nx, ny := (float64(x)-v.gx)/R, (v.gy-float64(y))/Hh
		return ny >= 0 && float64(nx*nx)+float64(ny*ny) <= 1
	}
	// The course lines, each one dot high (so it takes a single row of cells), at the courses'
	// tops: equal blocks up the curve, closer together towards the crown. The last is left to
	// the rim.
	courseOf := func(y int) (int, bool) {
		ny := (v.gy - float64(y)) / Hh
		k := int(math.Floor(float64(math.Asin(clampF(ny, 0, 1)) / (math.Pi / 2) * courses)))
		for j := 0; j < v.courses; j++ {
			if y == int(math.Round(v.gy-float64(Hh*math.Sin(float64(j)/courses*math.Pi/2)))) {
				return j, j < v.courses-1 || j == 0
			}
		}
		return k, false
	}
	for y := y0; y <= y1; y++ {
		k, course := courseOf(y)
		ny := (v.gy - float64(y)) / Hh
		cphi := math.Sqrt(math.Max(0, 1-float64(ny*ny)))
		// The joints across this row: staggered course to course, each one dot wide.
		var joints [16]int
		nj := 0
		if !course && cphi > 0.3 {
			for j := -6; j <= 6 && nj < len(joints); j++ {
				th := float64((float64(j) - float64(0.5*float64(k%2))) * (math.Pi / 6))
				if math.Abs(th) >= math.Pi/2 {
					continue
				}
				joints[nj] = roundInt(v.gx + float64(v.dir*float64(float64(R*cphi)*math.Sin(th))))
				nj++
			}
		}
		for x := x0; x <= x1; x++ {
			if !inside(x, y) {
				continue
			}
			c.clear(x, y) // the dome is solid: the sky, the horizon and the snow stop at it
			v.block(x, y)
			i := (y-y0)*gw + x - x0
			nx := float64(v.dir*(float64(x)-v.gx)) / R
			nz := math.Sqrt(math.Max(0, 1-float64(nx*nx)-float64(ny*ny)))
			lit[i] = clampF((float64(nx*lX)+float64(ny*lY)+float64(nz*lZ))/ln, 0, 1)
			warmth[i] = float64(chrSmooth(0.1, 0.9, nx)*(1-chrSmooth(0.05, 0.6, ny))) * 0.4
			cls[i] = domeFace
			switch {
			case !inside(x-1, y) || !inside(x+1, y) || !inside(x, y-1):
				cls[i] = domeRim
			case course:
				cls[i] = domeCourse
			default:
				for _, jx := range joints[:nj] {
					if x == jx {
						cls[i] = domeJoint
					}
				}
			}
		}
	}
	for cy := y0 - wrapMod(y0, 4); cy <= y1; cy += 4 {
		for cx := x0 - wrapMod(x0, 2); cx <= x1; cx += 2 {
			// The cell's most telling dot (rim over joint over face), and its light.
			top, n, light, warm := uint8(domeOff), 0, 0.0, 0.0
			for d := 0; d < 8; d++ {
				x, y := cx+d%2, cy+d/2
				if x < x0 || x > x1 || y < y0 || y > y1 {
					continue
				}
				i := (y-y0)*gw + x - x0
				if cls[i] == domeOff {
					continue
				}
				top = max(top, cls[i])
				n++
				light += lit[i]
				warm += warmth[i]
			}
			if n == 0 {
				continue
			}
			light, warm = light/float64(n), warm/float64(n)
			h := iceHash(cx/2, cy/4, iceSalt+7)
			// With room to spare the joints run unbroken into the shadow too, as in the sketch.
			lt := light + float64(0.9*v.rich)
			show := false
			switch top {
			case domeRim:
				show = true
			case domeCourse: // unbroken in the moonlight, then dashed, then every other cell
				run := wrapMod(cx/2, 4)
				switch {
				case cy+4 > y1: // the foot, where the dome meets the snow: every other cell
					show = run%2 == 0 || h < v.rich
				case lt > 0.7+float64(0.08*h):
					show = true
				case lt > 0.5:
					show = run != 3
				case lt > 0.3:
					show = run%2 == 0
				default:
					show = run == 0
				}
			case domeJoint:
				show = lt > 0.42+float64(0.12*h) || h < float64(0.15*v.rich)
			case domeFace: // the blocks' sparse fill, given cells of its own only with room to spare
				show = h < float64(0.7*v.rich)
			}
			if !show {
				continue
			}
			// The cell's dots: any it holds of the rim (thickened to two dots, inside the cell),
			// the joints, and of the blocks' sparse fill, which costs no cell of its own here.
			for d := 0; d < 8; d++ {
				x, y := cx+d%2, cy+d/2
				if x < x0 || x > x1 || y < y0 || y > y1 {
					continue
				}
				i := (y-y0)*gw + x - x0
				if cls[i] == domeOff {
					continue
				}
				nx, ny := float64(v.dir*(float64(x)-v.gx))/R, (v.gy-float64(y))/Hh
				ink, mat := iceIglooMat(lit[i], warmth[i])
				rim := cls[i] == domeRim || (top == domeRim && float64(nx*nx)+float64(ny*ny) > 0.86)
				switch {
				case rim: // the rim, firm all round
					if lit[i] < 0.5 {
						ink, mat = inkMid, matIceIglooRim
					}
					iceSet(c, x, y, ink, mat)
				case cls[i] == domeJoint && nx > 0.15 && ny < 0.55 && h < 0.3:
					iceSet(c, x, y, inkNear, matIceSeep) // the lamp's light leaking through
				case cls[i] != domeFace:
					if iceDither(x, y, 0.7+float64(0.6*lit[i]), iceSalt+4) {
						iceSet(c, x, y, ink, mat)
					}
				default: // the blocks' faces: a sparse, soft fill
					if iceDither(x, y, lerpF(0.08, 0.12, v.rich)+float64(lerpF(0.2, 0.24, v.rich)*lit[i]), iceSalt+3) {
						fm := matIceIglooShade
						if lit[i] > 0.55 {
							fm = matIceIglooDim
						}
						fi := uint8(inkFar)
						if top == domeFace {
							fi = inkMid
						}
						iceSet(c, x, y, fi, fm)
					}
				}
			}
		}
	}
	// The doorway, head on: a short tunnel whose snow arch frames the glow.
	ox, ob := v.ox, v.ob
	arx, ary := float64(0.3*R), float64(0.42*R)
	irx, iry := float64(0.16*R), float64(0.29*R)
	for y := int(ob - ary - 2); y <= int(ob); y++ {
		for x := int(ox - arx - 2); x <= int(ox+arx+2); x++ {
			dx, dy := float64(x)-ox, ob-float64(y)
			if dy < 0 {
				continue
			}
			do := math.Hypot(dx/arx, dy/ary)
			di := math.Hypot(dx/irx, dy/iry)
			switch {
			case di <= 1: // the glow: brightest low in the doorway, deeper amber up under the arch
				mat := matIceDoor
				switch t := dy / iry; {
				case t > 0.72:
					mat = matIceDoorDeep
				case t > 0.42:
					mat = matIceDoorEdge
				}
				iceSet(c, x, y, inkNear, mat)
			case di <= 1.25: // the tunnel's depth: a dark rim inside the arch
				c.clear(x, y)
			case do <= 1: // the arch's blocks, cool, catching a little warmth by the opening
				if iceDither(x, y, 0.85, iceSalt+5) {
					mat := matIceIgloo
					switch t := (di - 1.25) / 1.3; {
					case t < 0.3:
						mat = matIceIglooWarm
					case t < 0.65:
						mat = matIceIglooLit
					}
					iceSet(c, x, y, inkNear, mat)
				} else {
					c.clear(x, y)
				}
			case do <= 1.22: // a dark edge, so the arch stands in front of the dome
				c.clear(x, y)
			default:
				continue
			}
			v.block(x, y)
		}
	}
	// Its light spilling across the snow, towards him and the lantern.
	sx, sy := ox+float64(v.dir*float64(0.25*R)), ob+3
	srx, sry := float64(0.95*R), math.Max(2, float64(0.18*R))
	for y := int(sy - sry - 1); y <= int(sy+sry+1); y++ {
		if float64(y) <= ob || float64(y) >= v.bottom {
			continue
		}
		for x := int(sx - srx - 1); x <= int(sx+srx+1); x++ {
			d := math.Hypot((float64(x)-sx)/srx, (float64(y)-sy)/sry)
			if d >= 1 || iceHash(x, y, iceSalt+10) >= float64(lerpF(0.2, 0.42, v.rich)*math.Pow(1-d, 1.5)) {
				continue
			}
			ink, mat := inkFar, matIceSpill
			switch {
			case d < 0.35:
				ink, mat = inkMid, matIceSpillHot
			case d < 0.7:
				mat = matIceSpillNear
			}
			icePut(c, x, y, ink, mat)
		}
	}
}

// iceIglooMat is the snow's material where the moonlight is light (0..1) and the doorway's
// warmth warm.
func iceIglooMat(light, warm float64) (uint8, pixelMat) {
	switch {
	case warm > 0.2 && light > 0.45:
		return inkNear, matIceIglooWarm
	case warm > 0.2:
		return inkMid, matIceIglooWarmDim
	case light < 0.25:
		return inkFar, matIceIglooShade
	case light < 0.45:
		return inkMid, matIceIglooDim
	case light < 0.65:
		return inkMid, matIceIgloo
	case light < 0.82:
		return inkNear, matIceIglooLit
	}
	return inkNear, matIceIglooHi
}

// drawPool is the lantern's faint pool on the snow: sparse warm dots on a still grain.
func (v iceView) drawPool(c *dotCanvas) {
	rx, ry := float64(15*v.k), math.Max(2.5, float64(4*v.k))
	cy := v.ly + float64(1.5*v.k)
	for y := int(v.ly - 1); y <= int(v.ly+ry+2); y++ {
		if float64(y) >= v.bottom {
			continue
		}
		for x := int(v.lx - rx); x <= int(v.lx+rx); x++ {
			d := math.Hypot((float64(x)-v.lx)/rx, (float64(y)-cy)/ry)
			if d >= 1 || iceHash(x, y, iceSalt+21) >= float64(0.24*math.Pow(1-d, 1.4)) {
				continue
			}
			mat := matIcePool
			if d < 0.45 {
				mat = matIcePoolNear
			}
			icePut(c, x, y, inkFar, mat)
		}
	}
}

// drawLantern: a small lantern on the snow, its glass glowing, with a dark edge round it.
func (v iceView) drawLantern(c *dotCanvas) {
	x, y := int(v.lx), int(v.ly)
	for yy := y - 4; yy <= y+1; yy++ {
		for xx := x - 2; xx <= x+2; xx++ {
			c.clear(xx, yy)
			v.block(xx, yy)
		}
	}
	for dy := 0; dy <= 2; dy++ {
		iceSet(c, x-1, y-dy, inkNear, matIceFlameEdge)
		iceSet(c, x, y-dy, inkNear, matIceFlame)
		iceSet(c, x+1, y-dy, inkNear, matIceFlameEdge)
	}
	iceSet(c, x, y-3, inkMid, matIceLantern) // the bail
	iceSet(c, x-1, y-4, inkMid, matIceLantern)
	iceSet(c, x+1, y-4, inkMid, matIceLantern)
}

// drawHole: dark open water in a ring of ice and a little slush.
func (v iceView) drawHole(c *dotCanvas) {
	rx, ry := float64(3.4*v.s), math.Max(1, float64(1.15*v.s))
	for y := int(math.Floor(v.hy - float64(ry*1.6))); y <= int(math.Ceil(v.hy+float64(ry*1.6))); y++ {
		for x := int(math.Floor(v.hx - float64(rx*1.6))); x <= int(math.Ceil(v.hx+float64(rx*1.6))); x++ {
			d := math.Hypot((float64(x)-v.hx)/rx, (float64(y)-v.hy)/ry)
			switch {
			case d <= 0.85:
				c.clear(x, y)
			case d <= 1.3:
				if iceDither(x, y, 0.8, iceSalt+31) {
					ink, mat := inkNear, matIceHole
					if d > 1.07 {
						ink, mat = inkMid, matIceHoleDim
					}
					iceSet(c, x, y, ink, mat)
				}
			case d <= 1.6:
				if iceHash(x, y, iceSalt+32) < 0.25 {
					icePut(c, x, y, inkFar, matIceSlush)
				}
			}
			if d <= 1.3 {
				v.block(x, y)
			}
		}
	}
}

// iceGust is how hard a gust is blowing at time T (0..1): every so often a gust rises and dies
// over a few seconds; typing brings them oftener.
func (v iceView) gust(st ambientState, T, e float64) (env float64, n int, age float64) {
	every := iceGustEvery * (1 + float64(0.25*st.vary(iceSalt+70, 0))) / (1 + float64(1.2*e))
	g := math.Floor(T / every)
	for k := g - 1; k <= g; k++ {
		start := float64(k*every) + float64(every*0.5*hash01(int(k), st.mix(iceSalt+71)))
		a := T - start
		if a >= 0 && a <= iceGustLen {
			return math.Sin(a / iceGustLen * math.Pi), int(k), a
		}
	}
	return 0, 0, -1
}

// iceJig is how far the stick's tip is lifted at time T (dots, 0 at rest): every few seconds a
// lift and a drop.
func iceJig(T float64, st ambientState) float64 {
	n := math.Floor(T / iceJigEvery)
	at := T - float64(n*iceJigEvery) - float64(0.8*hash01(int(n), st.mix(iceSalt+50)))
	if at < 0 || at > iceJigLen {
		return 0
	}
	s := at / iceJigLen
	return math.Sin(float64(s * math.Pi))
}

// tip is the stick's tip at time T, jigging.
func (v iceView) tip(st ambientState, T float64) (float64, float64) {
	x, y := v.at(iceTip[0], iceTip[1])
	return x, y - float64(math.Max(1.5, float64(2*v.k))*iceJig(T, st))
}

// drawFisher: him from behind, kneeling: a dark knockout round his silhouette, the parka and
// hood fill-lit warm on the igloo's side with a warm rim there and a cool one on the moon's
// side, the pale ruff and hem; then the jig stick and the line into the hole.
func (v iceView) drawFisher(c *dotCanvas, st ambientState, T, e float64) {
	s := v.s
	g, _, _ := v.gust(st, T, e)
	stir := float64(float64(1.2*g) * math.Sin(float64(wrapModF(T, 1000)*5.0)))
	puff := float64(0.06*g) + float64(0.04*e)
	x0, x1 := int(math.Floor(v.fx-float64(14*s)))-1, int(math.Ceil(v.fx+float64(14*s)))+1
	y0, y1 := int(math.Floor(v.by-float64(iceFigV1*s)))-1, int(math.Ceil(v.by-float64(iceFigV0*s)))+1
	gw, gh := x1-x0+1, y1-y0+1
	grid := make([]icePart, gw*gh)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			u := float64(v.dir*(float64(x)-v.fx)) / s
			w := (v.by - float64(y)) / s
			grid[(y-y0)*gw+x-x0] = icePartAt(u, w, stir, puff)
		}
	}
	part := func(x, y int) icePart {
		if x < x0 || x > x1 || y < y0 || y > y1 {
			return icePartNone
		}
		return grid[(y-y0)*gw+x-x0]
	}
	// The knockout: nothing behind him shows within a dot of his edge.
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if part(x, y) == icePartNone {
				continue
			}
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					c.clear(x+dx, y+dy)
					v.block(x+dx, y+dy)
				}
			}
		}
	}
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			p := part(x, y)
			if p == icePartNone {
				continue
			}
			u := float64(v.dir*(float64(x)-v.fx)) / s
			w := (v.by - float64(y)) / s
			edge := part(x-1, y) == icePartNone || part(x+1, y) == icePartNone || part(x, y-1) == icePartNone || part(x, y+1) == icePartNone
			var n float64
			switch p {
			case icePartHood, icePartRuff:
				n = u / 6
			default:
				hw := iceHalfWidth(w)
				if hw < 1 {
					hw = 8
				}
				n = u / (hw + 2)
			}
			a := clampF(-n, -1, 1) // +1 faces the warm light (the doorway and the lantern)
			t := clampF(0.5+float64(0.45*a)+float64(0.08*(1-w/22)), 0, 1)
			var ink uint8
			var mat pixelMat
			dens := 0.0
			switch p {
			case icePartBody, icePartHood:
				if p == icePartHood {
					t = math.Min(1, t+0.08)
					dens = 0.55 + float64(0.3*t)
				} else {
					dens = 0.5 + float64(0.35*t)
				}
				ink, mat = inkMid, matIceParkaShade
				switch {
				case t > 0.78:
					ink, mat = inkNear, matIceParkaHi
				case t > 0.58:
					mat = matIceParkaLit
				case t > 0.36:
					mat = matIceParka
				}
			case icePartTrim:
				dens = 0.75
				ink, mat = inkNear, matIceTrim
				switch {
				case t > 0.7:
					mat = matIceTrimLit
				case t < 0.35:
					ink, mat = inkMid, matIceTrimShade
				}
			case icePartRuff:
				dens = 0.9
				ink, mat = inkNear, matIceRuff
				switch {
				case a < -0.2 && w > iceHoodV:
					mat = matIceRuffMoon // the moon catches the fur's far side
				case t > 0.7:
					mat = matIceRuffLit
				case t < 0.35:
					ink, mat = inkMid, matIceRuffShade
				}
			case icePartMitten:
				ink, mat, dens = inkMid, matIceMitten, 0.9
			case icePartBoot:
				ink, mat, dens = inkMid, matIceBoot, 0.85
				if t > 0.55 {
					mat = matIceBootLit
				}
			}
			if edge && (p == icePartBody || p == icePartHood) {
				switch {
				case a > 0.35:
					ink, mat, dens = inkNear, matIceRim, 1 // the warm rim, from the doorway and lantern
				case a < -0.5 && w > 9:
					ink, mat, dens = inkNear, matIceMoonRim, 0.85 // the moon, on his far side
				}
			}
			if iceDither(x, y, dens, iceSalt+17) {
				iceSet(c, x, y, ink, mat)
			}
		}
	}
	// The jig stick, angled out from his mitten; the line drops from its tip into the hole.
	hx, hy := v.at(iceHand[0], iceHand[1])
	tx, ty := v.tip(st, T)
	c.use(matIceLine)
	c.lineF(tx, ty+1, v.hx, v.hy-math.Max(1, s), inkMid)
	c.use(matIceStick)
	c.lineF(hx, hy, tx, ty, inkNear)
	for _, p := range [][2]float64{{hx, hy}, {tx, ty}} {
		v.block(roundInt(p[0]), roundInt(p[1]))
	}
}

// drawBreath: now and then a small puff of breath rises past his hood on the hole side,
// drifting on the wind, spreading and thinning as it goes.
func (v iceView) drawBreath(c *dotCanvas, st ambientState, T, e float64) {
	n := math.Floor(T / iceBreathGap)
	at := T - float64(n*iceBreathGap) - float64(1.5*hash01(int(n), st.mix(iceSalt+80)))
	if at < 0 || at > iceBreathLen {
		return
	}
	s := at / iceBreathLen
	mx, my := v.at(iceMouth[0], iceMouth[1])
	drift := float64(v.dir*float64(at*1.6)) + float64(v.wind*float64(at*float64(2+float64(8*e))))
	cx, cy := mx+drift, my-float64(at*float64(3*v.k))
	spread := 0.6 + float64(1.8*s)
	dots := 5 - int(4*s)
	for i := 0; i < dots; i++ {
		ox := float64(spread * (float64(2*hash01(i+int(n)*7, st.mix(iceSalt+81))) - 1))
		oy := float64(0.6 * spread * (float64(2*hash01(i+int(n)*7, st.mix(iceSalt+82))) - 1))
		x, y := roundInt(cx+ox), roundInt(cy+oy)
		if c.at(x, y) != inkNone || v.blocked(x, y) {
			continue
		}
		icePut(c, x, y, inkFar, matIceBreath)
	}
}

// drawSnow: flakes streaming sideways on the wind, near ones brighter and faster; in a squall
// they streak. Sparse at rest, thick when typing blows. Flakes keep out of the figure's,
// igloo's and lantern's cells, and take the lantern's colour as they pass through its light.
func (v iceView) drawSnow(c *dotCanvas, st ambientState, T, e float64) {
	band := v.bottom - v.top
	n := int(math.Min(800, float64(v.w*band)/55))
	rest := lerpF(iceSnowRest, 0.025, v.rich)
	intensity := rest + float64((1-rest)*e)
	wind := float64(st.drift*iceWindIdle) + float64(st.typedPos*iceWindType)
	fall := float64(st.drift*iceFallIdle) + float64(st.typedPos*iceFallType)
	span := band + 8
	slope := 0.22 - float64(0.12*e) // a squall drives the snow flatter
	thin, speed, start, across, sway := st.mix(iceSalt+60), st.mix(iceSalt+61), st.mix(iceSalt+62), st.mix(iceSalt+63), st.mix(iceSalt+64)
	for i := 0; i < n; i++ {
		if hash01(i, thin) > intensity {
			continue
		}
		sp := 0.6 + float64(0.8*hash01(i, speed))
		y := v.top - 4 + wrapModF(float64(hash01(i, start)*span)+float64(fall*sp), span)
		ph := float64(6.28 * hash01(i, sway))
		x := float64(hash01(i, across)*v.w) + float64(v.wind*float64(wind*sp)) + float64(1.5*math.Sin(float64(wrapModF(T, 1e4)*1.1*sp)+ph))
		x = wrapModF(x, v.w)
		if y < v.top || y >= v.bottom-1 {
			continue
		}
		gx, gy := roundInt(x), roundInt(y)
		if v.blocked(gx, gy) {
			continue
		}
		near := sp > 1.05
		ink, mat := inkFar, matIceSnowFar
		if near {
			ink, mat = inkMid, matIceSnow
		}
		if math.Hypot(x-v.lx, float64(2*(y-v.ly+2))) < float64(16*v.k) {
			mat = matIceSnowWarm
		}
		c.use(mat)
		length := float64(e*5*sp) - 1
		if length >= 1 {
			x0, y0 := x-float64(v.wind*length), y-float64(length*slope)
			if !v.blocked(roundInt(x0), roundInt(y0)) {
				c.lineF(x0, y0, x, y, ink)
				continue
			}
		}
		c.set(gx, gy, ink)
	}
}

// drawSpindrift: in a gust, loose snow lifts off the ice and streams along in a few low
// ribbons over the open space; a stronger wind lifts more of them.
func (v iceView) drawSpindrift(c *dotCanvas, st ambientState, T, e float64) {
	env, k, age := v.gust(st, T, e)
	if env <= 0 {
		return
	}
	reach := v.reach()
	wl := float64(v.wind * v.dir) // the wind's way, into the open space (+) or back (-)
	ribbons := 1 + int(2*hash01(k, st.mix(iceSalt+72))) + int(3*e)
	for r := 0; r < ribbons; r++ {
		rs := k*7 + r
		u := hash01(rs, st.mix(iceSalt+73))
		y0 := v.hz + 3 + float64((v.bottom-v.hz-5)*u)
		length := float64(env * float64(v.k*(12+float64(20*hash01(rs, st.mix(iceSalt+74))))))
		sp := 22 + float64(14*hash01(rs, st.mix(iceSalt+75)))
		d0 := float64(reach*hash01(rs, st.mix(iceSalt+76))) + float64(wl*float64(age*sp))
		for dd := 0.0; dd < length; dd++ {
			d := wrapModF(d0-float64(wl*dd), reach)
			x := v.fromEdge(d)
			if int(math.Floor(d))%2 != 0 && dd > float64(length*0.5) { // its tail thins out
				continue
			}
			lift := float64(1.5 * math.Sin(float64(x*0.09)+float64(age*2)))
			y := y0 - float64(lift*(dd/math.Max(length, 1)))
			gx, gy := roundInt(x), roundInt(y)
			if v.blocked(gx, gy) || float64(gy) >= v.bottom || float64(gy) <= v.hz {
				continue
			}
			icePut(c, gx, gy, inkFar, matIceSpindrift)
		}
	}
}

// iceCatch is an Enter's catch: how far out the fish lands, how high its arc and how big it is.
type iceCatch struct {
	far   float64 // how far beyond the hole it lands (figure-scale dots)
	h     float64 // how high its arc rises above the hole (figure-scale dots)
	size  float64 // its length (figure-scale dots)
	glint float64 // where along its flight it glints (0..1)
}

func iceCatchOf(st ambientState) iceCatch {
	ek := st.eventKey()
	k := iceCatch{far: 14 + float64(3*st.vary(iceSalt+94, ek)), h: 17 + float64(4*st.vary(iceSalt+90, ek)), size: 7, glint: 0.45 + float64(0.1*st.vary(iceSalt+91, ek))}
	if st.chance(iceSalt+93, ek, 0.2) { // now and then a big one
		k.size = 9
		k.h -= 3
	}
	return k
}

// landing is where an Enter's fish comes down: on the ice beyond the hole, on the open side,
// always inside the open space.
func (v iceView) landing(k iceCatch) (x, y, size float64) {
	size = math.Max(5, float64(k.size*v.k))
	half := float64(size * 0.6)
	far := math.Max(float64(6*v.k), float64(k.far*v.k))
	x = v.hx + float64(v.dir*far)
	return clampF(x, v.lo+half, v.hi-half), v.hy + 1, size
}

// onHim reports a dot on or next to his silhouette (the mitten aside, where the stick
// starts), which the catch's splash and taut stick leave alone so he stays clean.
func (v iceView) onHim(x, y int) bool {
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			u := float64(v.dir*(float64(x+dx)-v.fx)) / v.s
			w := (v.by - float64(y+dy)) / v.s
			if p := icePartAt(u, w, 0, 0); p != icePartNone && p != icePartMitten {
				return true
			}
		}
	}
	return false
}

// icePutClear is icePut kept off him.
func (v iceView) icePutClear(c *dotCanvas, x, y int, ink uint8, mat pixelMat) {
	if !v.onHim(x, y) {
		icePut(c, x, y, ink, mat)
	}
}

// iceLanded is the tick of the micro-event the fish lands at.
const iceLanded = iceLaunch + iceFlight

// drawCatch is Enter: the line goes taut and the stick dips, slush splashes up at the hole,
// and a fish arcs out towards the open side, glinting at its top, lands on the ice beside the
// hole, flops and fades. Everything it draws only adds light.
func (v iceView) drawCatch(c *dotCanvas, st ambientState, T float64) {
	ac := st.eventClock()
	k := iceCatchOf(st)
	hx, hy := v.at(iceHand[0], iceHand[1])
	rtx, rty := v.at(iceTip[0], iceTip[1])

	// The stick dips and the line goes taut, then it springs back as the fish comes free.
	bend := clampF(ac/iceBendIn, 0, 1)
	if ac > iceLaunch {
		r := ac - iceLaunch
		bend = float64(math.Exp(-r/0.9) * math.Cos(float64(r*2.2)))
	}
	if math.Abs(bend) > 0.08 {
		dip := float64(bend * math.Max(2.5, float64(3.5*v.k)))
		tx, ty := rtx+float64(v.dir*float64(0.5*bend)), rty+dip
		v.lineClear(c, hx, hy, tx, ty, inkNear, matIceTaut)
		if bend > 0.3 && ac < iceLaunch+0.4 { // the line, taut
			v.lineClear(c, tx, ty+1, v.hx, v.hy-1, inkNear, matIceTaut)
		}
	}

	// The splash: a ring of slush spreading from the hole and a few drops thrown up.
	if r := ac - iceLaunch; r >= 0 && r < iceSplashIn {
		s := r / iceSplashIn
		rx, ry := float64(3.4*v.s)+float64(5*s), float64(1.15*v.s)+float64(1.6*s)
		for i := 0; i < 32; i++ {
			if i%2 == 1 && s > 0.3 {
				continue
			}
			a := float64(i) / 32 * 2 * math.Pi
			v.icePutClear(c, roundInt(v.hx+float64(rx*math.Cos(a))), roundInt(v.hy+float64(ry*math.Sin(a))), inkNear, matIceSplash)
		}
		for i := 0; i < 4; i++ {
			dx := float64((float64(i) - 1.5) * 2.2)
			up := float64(7*s) - float64(9*s*s)
			if up > 0 {
				v.icePutClear(c, roundInt(v.hx+float64(dx*(1+s))), roundInt(v.hy-2-float64(up*(1+float64(0.3*float64(i%2))))), inkNear, matIceSplash)
			}
		}
	}

	// The fish.
	land, landY, size := v.landing(k)
	h := float64(k.h * v.k)
	f := ac - iceLaunch
	switch {
	case f < 0:
	case f < iceFlight:
		s := f / iceFlight
		x := v.hx + float64(v.dir*float64(2*v.s)) + float64((land-v.hx-float64(v.dir*float64(2*v.s)))*s)
		y := v.hy - 1 + float64((landY-v.hy+1)*s) - float64(4*h*float64(s*(1-s)))
		// heading: along the arc's tangent, the fish turning over as it flies
		dxs := land - v.hx
		dys := (landY - v.hy + 1) - float64(4*h*(1-float64(2*s)))
		a := math.Atan2(dys, dxs)
		v.drawFish(c, x, y, a, size, inkNear, matIceFish)
		if g := 1 - math.Abs(s-k.glint)/0.14; g > 0 { // the glint, at the top of its arc
			arm := 1 + roundInt(float64(2*g))
			gx := roundInt(x + float64(math.Cos(a)*size*0.3))
			gy := roundInt(y+float64(math.Sin(a)*size*0.3)) - 1
			for d := 1; d <= arm; d++ {
				icePut(c, gx+d, gy, inkNear, matIceGlint)
				icePut(c, gx-d, gy, inkNear, matIceGlint)
				icePut(c, gx, gy+d, inkNear, matIceGlint)
				icePut(c, gx, gy-d, inkNear, matIceGlint)
			}
			icePut(c, gx, gy, inkNear, matIceGlint)
		}
	case f < iceFlight+iceLie+iceFadeOut:
		l := f - iceFlight
		a := 0.0
		if v.dir < 0 {
			a = math.Pi
		}
		if l > 1.2 && l < 2.0 { // one flop
			a += float64(0.5 * math.Sin((l-1.2)/0.8*math.Pi))
		}
		ink := uint8(inkNear)
		if l > iceLie {
			ink = inkMid
			if l > iceLie+iceFadeOut*0.5 {
				ink = inkFar
			}
		}
		v.drawFish(c, land, landY-1, a, size, ink, matIceFish)
		if l < 1.2 { // a puff of snow where it landed
			for i := 0; i < 5; i++ {
				ox := float64((float64(i) - 2) * (2 + float64(2*l)))
				icePut(c, roundInt(land+ox), roundInt(landY-float64(float64(1.5*math.Sin(float64(i)/4*math.Pi))*(1-l/1.2))), inkMid, matIceSplash)
			}
		}
	}
}

// lineClear draws a 1-dot line that only adds light and keeps off him.
func (v iceView) lineClear(c *dotCanvas, x0, y0, x1, y1 float64, ink uint8, mat pixelMat) {
	n := int(math.Max(math.Abs(x1-x0), math.Abs(y1-y0))) + 1
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		v.icePutClear(c, roundInt(x0+float64((x1-x0)*t)), roundInt(y0+float64((y1-y0)*t)), ink, mat)
	}
}

// drawFish draws a small fish at (x, y) heading a (radians): a spindle body and a forked tail.
func (v iceView) drawFish(c *dotCanvas, x, y, a, size float64, ink uint8, mat pixelMat) {
	ca, sa := math.Cos(a), math.Sin(a)
	half := size / 2
	for t := -half; t <= half; t += 0.5 {
		// the body's half-thickness along it (head at +half)
		u := (t + half) / size // 0 tail … 1 head
		th := float64(float64(size*0.16) * math.Sin(math.Min(1, float64(u*1.25))*math.Pi))
		if u < 0.18 { // the tail's fork
			th = float64(size * 0.18 * (0.18 - u) / 0.18 * 2.2)
			for _, j := range []float64{-th, th} {
				icePut(c, roundInt(x+float64(t*ca)-float64(j*sa)), roundInt(y+float64(t*sa)+float64(j*ca)), ink, mat)
			}
			continue
		}
		for j := -th; j <= th; j += 0.5 {
			icePut(c, roundInt(x+float64(t*ca)-float64(j*sa)), roundInt(y+float64(t*sa)+float64(j*ca)), ink, mat)
		}
	}
}

// icefishReadout is the HUD figure: the wind, from light flurries to a squall, and the catch.
func icefishReadout(st ambientState) string {
	w := "flurries"
	switch e := st.typedEnergy(); {
	case e >= 0.8:
		w = "squall"
	case e >= 0.45:
		w = "blowing snow"
	case e >= 0.15:
		w = "light snow"
	}
	n := st.sends
	if st.event > 0 && float64(st.eventAge()) < iceLanded { // not caught until it's on the ice
		n--
	}
	switch {
	case n <= 0:
		return w + " · waiting"
	case n == 1:
		return w + " · 1 caught"
	}
	return w + " · " + strconv.Itoa(n) + " caught"
}
