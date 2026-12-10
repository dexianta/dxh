package pixel

import "math"

// Drawing the sunflower. The head is laid out in "physical" units — vertical dots, with x
// divided by the dots' aspect so the head stays round — centred on the open area, y up; a
// dot's screen position is (cx + X·aspect, cy − Y).

const (
	sfAspect    = 1.1   // terminal dots are a little narrower than tall
	sfReach     = 1.64  // the petals' tips at full stretch, in disc radii
	sfRays      = 34    // ray florets (petals)
	sfBracts    = 21    // involucral bracts showing between them
	sfPetalBase = 0.86  // where a petal leaves the disc, in disc radii (under the rim florets)
	sfPetalLen  = 0.68  // a petal's length, in disc radii
	sfPetalHalf = 0.135 // a petal's greatest half-width, in disc radii
)

// sfGeom places the head.
type sfGeom struct {
	cx, cy      float64 // the head's centre (dots)
	R           float64 // the disc's radius (vertical dots)
	m           float64 // florets
	mmax        float64 // florets when full grown
	full        float64 // the disc's radius when full grown
	c           float64 // Vogel's scale: floret n at radius c·√n
	d           float64 // the spacing between neighbouring florets
	top, bottom float64 // the open area
	left, right float64
	stem        bool // room below the head for the stem and a leaf
}

// sfFrame fits the full-grown head, petals and all, to the open area (or the whole chat when
// the open area is narrow), high in it if there's room below for the stem; a younger head is
// smaller about the same centre.
func sfFrame(c *dotCanvas, an spaceAnchor, st ambientState) sfGeom {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, bw := w/2, w
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, bw, top, bottom = an.cx, 2*an.r, an.top, math.Min(an.bottom, float64(c.h))
	}
	h := bottom - top
	reach := math.Max(10, math.Min((bw/2-2)/sfAspect, h/2-2))
	g := sfGeom{cx: cx, cy: (top + bottom) / 2, top: top, bottom: bottom, left: cx - bw/2, right: cx + bw/2}
	if h > 2.3*reach {
		g.cy = top + 2 + reach + (h-2*reach-2)*0.08
		g.stem = true
	}
	g.full = reach / sfReach
	g.mmax = sfMaxFor(g.full)
	g.m = sfFlorets(st, g.mmax)
	g.R = g.full * math.Sqrt(math.Sqrt(g.m/g.mmax))
	g.c = g.R / math.Sqrt(g.m)
	g.d = 1.905 * g.c // hexagonal packing at Vogel's density: area πc² a floret
	return g
}

// dot maps a physical point to the canvas.
func (g *sfGeom) dot(x, y float64) (float64, float64) {
	return g.cx + float64(x*sfAspect), g.cy - y
}

// sfView is one frame being drawn.
type sfView struct {
	c     *dotCanvas
	g     sfGeom
	st    ambientState
	turn  float64 // the turn per floret now
	e     float64 // how far Enter has detuned it (0 … 1)
	owner []int16
	flut  float64 // the petals' clock
	amp   float64 // how far they stir
	vy    sfVariety
}

// sfVariety is a showing's small details (variety.go): the head turned to a different angle
// as it opens, the shading's thresholds nudged so its gold and browns sit a shade lighter or
// darker within the palette, and the petals' lengths, widths and curls dealt afresh.
type sfVariety struct {
	rot        float64 // the whole head's turn (turns)
	lit, mid   float64 // a petal is lit above lit, golden above mid, else in shade
	deep, warm float64 // seeds are deep brown below deep, warm brown above warm
	salt       uint32  // mixed into the petals' and bracts' hashes
}

func sfVarietyFor(st ambientState) sfVariety {
	if st.seed == 0 {
		return sfVariety{lit: 0.8, mid: 0.42, deep: 0.3, warm: 0.68}
	}
	return sfVariety{
		rot:  float64(0.5 * (st.vary(0x5D01, 0) + 1)),
		lit:  0.8 + float64(0.06*st.vary(0x5D02, 0)),
		mid:  0.42 + float64(0.06*st.vary(0x5D02, 1)),
		deep: 0.3 + float64(0.06*st.vary(0x5D03, 0)),
		warm: 0.68 + float64(0.06*st.vary(0x5D03, 1)),
		salt: st.mix(0),
	}
}

// turned is angle u (turns) with the head's turn added.
func (v *sfView) turned(u float64) float64 {
	if v.vy.rot == 0 {
		return u
	}
	return wrapModF(u+v.vy.rot, 1)
}

func drawSunflower(c *dotCanvas, an spaceAnchor, st ambientState, s *sunflowerBio) {
	if cap(s.owner) < c.w*c.h {
		s.owner = make([]int16, c.w*c.h)
	}
	v := &sfView{c: c, g: sfFrame(c, an, st), st: st, owner: s.owner[:c.w*c.h], vy: sfVarietyFor(st)}
	for i := range v.owner {
		v.owner[i] = 0
	}
	s.mmax = v.g.mmax
	v.turn, v.e = s.alpha(st)
	v.flut = float64(st.drift*0.8) + float64(st.pos*0.012)
	v.amp = 0.03 + float64(0.018*st.energy())

	v.pollen()
	if v.g.stem {
		v.stem()
	}
	for i := sfRays + sfBracts - 1; i >= sfRays; i-- {
		v.bract(i)
	}
	for i := sfRays - 1; i >= 0; i-- {
		v.petal(i)
	}
	v.clearDisc()
	v.disc(s)
}

// --- the disc --------------------------------------------------------------------------------

// sfBloom is where the ring of open florets lies, as floret indices from the centre: buds
// inside a1, florets in bloom from a1 to a2 (about a row and a half: rows of florets are
// ~1.65 apart in √n), ripening seeds outside. As the head grows it moves inwards.
func sfBloom(m, grow float64) (a1, a2 float64) {
	a1 = math.Max(8, float64(m*(0.28-float64(0.17*grow))))
	return a1, sq(math.Sqrt(a1) + 2.6)
}

// sfTinted reports whether arm a of the parastichy family f (the florets j ≡ a mod f) is one
// of the tinted ones: five arms in each family, spread evenly round.
func sfTinted(f, a int) bool {
	for k := range sfTintFamilies {
		if sfTintFamilies[k] == f {
			return sfTintTable[k][a%f]
		}
	}
	return false
}

var (
	sfTintFamilies = [...]int{5, 8, 13, 21, 34, 55, 89, 144}
	sfTintTable    = sfTintArmsTable()
)

// sfTintArmsTable picks the tinted arms of each family. Arm a lies near the angle −a·α, so
// the arms are ranked by a·α (mod 1) — the order they sit round the head — and five ranks
// spaced f/5 apart are tinted.
func sfTintArmsTable() (t [len(sfTintFamilies)][]bool) {
	for k, f := range sfTintFamilies {
		t[k] = make([]bool, f)
		for a := 0; a < f; a++ {
			ua, rank := wrapModF(float64(float64(a)*sfGolden), 1), 0
			for b := 0; b < f; b++ {
				if wrapModF(float64(float64(b)*sfGolden), 1) < ua {
					rank++
				}
			}
			// rank·5/f crosses a whole number five times round the circle.
			t[k][a] = (rank*5)%f < 5
		}
	}
	return t
}

func (v *sfView) clearDisc() {
	g := &v.g
	r := g.R * 0.985
	for y := int(math.Floor(g.cy - r)); y <= int(math.Ceil(g.cy+r)); y++ {
		for x := int(math.Floor(g.cx - r*sfAspect)); x <= int(math.Ceil(g.cx+r*sfAspect)); x++ {
			dx, dy := (float64(x)-g.cx)/sfAspect, float64(y)-g.cy
			if float64(dx*dx)+float64(dy*dy) <= r*r {
				v.c.clear(x, y)
			}
		}
	}
}

// sfSeed is a floret placed for this frame: where it is (physical), how far its face reaches
// (a share of the spacing), and its colour.
type sfSeed struct {
	x, y, reach float64
	ink         uint8
	mat         pixelMat
}

// florets places every floret of the disc. Floret j is the j-th laid down, the oldest at the
// rim: Vogel's index from the centre is n = m − j + 1 and its angle −j·α. Enter's detune
// pivots about the rim, so the rim florets stay beside their petals.
func (v *sfView) florets(seeds []sfSeed) []sfSeed {
	g := &v.g
	del := v.turn - sfGolden
	a1, a2 := sfBloom(g.m, sfGrowth(v.st))
	rho2 := math.Sqrt(math.Min(1, a2/g.m))
	k := int(math.Ceil(g.m))
	seeds = seeds[:0]
	for j := 1; j <= k; j++ {
		n := g.m - float64(j) + 1
		if n <= 0 {
			continue
		}
		rho := math.Sqrt(n / g.m)
		r := g.R * rho
		u := v.turned(wrapModF(-float64(float64(j)*sfGolden)-float64(float64(j-1)*del), 1))
		sn, cs := math.Sincos(2 * math.Pi * u)
		px, py := float64(r*cs), float64(r*sn)
		nb := n + float64((hash01(j, 6201)-0.5)*7)
		ink, mat, reach := inkNear, matSunSeed, 0.45 // small faces, dark between: the lattice reads
		switch {
		case nb < a1:
			mat, reach = matSunBud, 0.5
			if n < float64(a1*0.5) {
				mat = matSunEye
			}
		case nb < a2:
			ink, mat, reach = inkLight, matSunPollen, 0.66
			if nb >= (a1+a2)/2 {
				mat = matSunStigma
			}
		default:
			light := (-float64(px*0.6) + float64(py*0.8)) / g.R
			q := (rho-rho2)/math.Max(0.05, 1-rho2) + float64(0.16*light) + float64(0.05*(hash01(j, 6202)-0.5))
			switch {
			case q < v.vy.deep:
				mat = matSunSeedDeep
			case q < v.vy.warm:
				mat = matSunSeed
			default:
				mat = matSunSeedWarm
			}
		}
		if nb >= a2 && v.tinted(j, n) {
			mat, reach = matSunSpiral, 0.6 // fuller and paler, so the arm reads as a line
		}
		// Detuned, the faces draw in a little, so the empty wedges between the spokes show.
		reach *= 1 - float64(0.3*v.e)
		seeds = append(seeds, sfSeed{x: px, y: py, reach: float64(reach*g.d) * math.Min(1, n), ink: ink, mat: mat})
	}
	return seeds
}

// tinted reports whether floret j (index n from the centre) lies on a tinted arm of one of
// the two parastichy families in contact where it is.
func (v *sfView) tinted(j int, n float64) bool {
	lo, hi := sfContactPair(n)
	return sfTinted(lo, j%lo) || sfTinted(hi, j%hi)
}

// disc paints the florets' faces: every dot of the disc takes the colour of the floret
// nearest it, out to the floret's reach, and a thin dark seam runs along the line halfway
// between neighbours (so the faces stay apart however the lattice falls on the dots). Close
// neighbours — a detuned spoke's — merge instead.
func (v *sfView) disc(s *sunflowerBio) {
	g := &v.g
	s.seeds = v.florets(s.seeds)
	seeds := s.seeds
	// Bin the florets on a grid a spacing wide.
	cell := math.Max(g.d, 0.5)
	span := g.R + 2*cell
	nb := int(math.Ceil(2*span/cell)) + 1
	if cap(s.bins) < nb*nb {
		s.bins = make([]int32, nb*nb)
	}
	bins := s.bins[:nb*nb]
	for i := range bins {
		bins[i] = -1
	}
	if cap(s.next) < len(seeds) {
		s.next = make([]int32, len(seeds))
	}
	next := s.next[:len(seeds)]
	binOf := func(x, y float64) (int, int) {
		return int((x + span) / cell), int((y + span) / cell)
	}
	for i := range seeds {
		bx, by := binOf(seeds[i].x, seeds[i].y)
		if bx < 0 || by < 0 || bx >= nb || by >= nb {
			next[i] = -1
			continue
		}
		next[i] = bins[by*nb+bx]
		bins[by*nb+bx] = int32(i)
	}
	seam := clampF(float64(0.11*g.d), 0.28, 0.6)
	merge := float64(0.55*g.d) * float64(0.55*g.d)
	r := g.R + cell
	for iy := int(math.Floor(g.cy - r)); iy <= int(math.Ceil(g.cy+r)); iy++ {
		if iy < 0 || iy >= v.c.h {
			continue
		}
		y := g.cy - float64(iy)
		for ix := int(math.Floor(g.cx - r*sfAspect)); ix <= int(math.Ceil(g.cx+r*sfAspect)); ix++ {
			if ix < 0 || ix >= v.c.w {
				continue
			}
			x := (float64(ix) - g.cx) / sfAspect
			bx, by := binOf(x, y)
			b1, b2 := -1, -1
			d1, d2 := math.Inf(1), math.Inf(1)
			for yy := max(0, by-1); yy <= min(nb-1, by+1); yy++ {
				for xx := max(0, bx-1); xx <= min(nb-1, bx+1); xx++ {
					for i := bins[yy*nb+xx]; i >= 0; i = next[i] {
						dx, dy := x-seeds[i].x, y-seeds[i].y
						dd := float64(dx*dx) + float64(dy*dy)
						switch {
						case dd < d1:
							b2, d2 = b1, d1
							b1, d1 = int(i), dd
						case dd < d2:
							b2, d2 = int(i), dd
						}
					}
				}
			}
			if b1 < 0 {
				continue
			}
			f := &seeds[b1]
			if d1 > f.reach*f.reach {
				continue
			}
			if b2 >= 0 {
				// Distance to the bisector of the two nearest: (d2² − d1²) / (2·|s1 s2|).
				sx, sy := seeds[b2].x-f.x, seeds[b2].y-f.y
				ss := float64(sx*sx) + float64(sy*sy)
				if ss > merge && (d2-d1)/(2*math.Sqrt(ss)) < seam {
					continue
				}
			}
			v.c.use(f.mat)
			v.c.set(ix, iy, f.ink)
		}
	}
}

// --- petals and bracts -----------------------------------------------------------------------

// sfLeaf is a petal, bract or leaf blade: from its base along (ux, uy) for length l, with a
// greatest half-width w, its tip swept sideways by bend (physical units).
type sfLeaf struct {
	bx, by, ux, uy, l, w, bend float64
	id                         int16
	profile                    func(t float64) float64
	shade                      func(t, a float64) (uint8, pixelMat, bool) // ink, material, lit at all
}

// sfRayProfile is a ray petal's half-width along it: narrow where it leaves the disc,
// widest a third of the way out, tapering to a point.
func sfRayProfile(t float64) float64 {
	if t < 0.34 {
		return 0.42 + float64(0.58*math.Sin(t/0.34*math.Pi/2))
	}
	f := (t - 0.34) / 0.66
	q := math.Max(0, 1-float64(f*f))
	return math.Sqrt(q) * math.Sqrt(math.Sqrt(q)) // q^¾
}

// sfBractProfile is a bract's: broad at the base, drawn out to a long point.
func sfBractProfile(t float64) float64 {
	q := math.Max(0, 1-t)
	return q * math.Sqrt(math.Sqrt(q)) * (0.6 + float64(0.4*math.Sin(math.Min(1, t/0.3)*math.Pi/2)))
}

// paint rasterises a leaf shape into the canvas, over what was drawn before, opening a
// hair's gap beside its edge over leaves behind it.
func (v *sfView) paint(p sfLeaf) {
	g := &v.g
	vx, vy := -p.uy, p.ux
	tx, ty := p.bx+float64(p.ux*p.l)+float64(vx*p.bend), p.by+float64(p.uy*p.l)+float64(vy*p.bend)
	pad := p.w + 2
	x0, y0 := g.dot(math.Min(p.bx, tx)-pad, math.Max(p.by, ty)+pad)
	x1, y1 := g.dot(math.Max(p.bx, tx)+pad, math.Min(p.by, ty)-pad)
	const gap = 0.85
	for iy := int(math.Floor(y0)); iy <= int(math.Ceil(y1)); iy++ {
		if iy < 0 || iy >= v.c.h {
			continue
		}
		for ix := int(math.Floor(x0)); ix <= int(math.Ceil(x1)); ix++ {
			if ix < 0 || ix >= v.c.w {
				continue
			}
			rx := (float64(ix)-g.cx)/sfAspect - p.bx
			ry := (g.cy - float64(iy)) - p.by
			t := (float64(rx*p.ux) + float64(ry*p.uy)) / p.l
			if t < 0 || t > 1 {
				continue
			}
			s := float64(rx*vx) + float64(ry*vy) - float64(p.bend*float64(t*t))
			as := math.Abs(s)
			if as > p.w+gap { // profiles never pass 1
				continue
			}
			hw := p.w * p.profile(t)
			k := iy*v.c.w + ix
			if as > hw+gap {
				continue
			}
			if as > hw {
				if o := v.owner[k]; o != 0 && o != p.id {
					v.c.clear(ix, iy)
					v.owner[k] = 0
				}
				continue
			}
			ink, mat, ok := p.shade(t, s/math.Max(hw, 0.01))
			if !ok {
				if o := v.owner[k]; o != 0 && o != p.id {
					v.c.clear(ix, iy)
				}
				v.owner[k] = p.id
				continue
			}
			v.c.use(mat)
			v.c.set(ix, iy, ink)
			v.owner[k] = p.id
		}
	}
}

// sfLight is the light, from the upper left and in front.
var sfLight = [3]float64{-0.5 / 1.012, 0.6 / 1.012, 0.62 / 1.012}

// petal draws ray floret i, the i-th outside the rim in the phyllotactic sequence (its
// angle i·α), outer whorl behind; it stirs on the petals' clock.
func (v *sfView) petal(i int) {
	g := &v.g
	grow := sfGrowth(v.st)
	unfurl := 0.82 + float64(0.18*smoothstep(0, 0.55, grow))
	h1, h2, h3 := hash01(i, 6301^v.vy.salt), hash01(i, 6302^v.vy.salt), hash01(i, 6303^v.vy.salt)
	stir := v.amp * (2*noise1(v.flut+float64(7.3*float64(i)), 6304) - 1)
	breathe := 1 + float64(0.03*(2*noise1(float64(v.flut*0.7)+float64(3.1*float64(i)), 6305)-1))
	rest := 2 * math.Pi * v.turned(wrapModF(float64(float64(i)*sfGolden), 1))
	ang := rest + float64(0.5*stir)
	ux, uy := math.Cos(ang), math.Sin(ang)
	lx, ly := math.Cos(rest), math.Sin(rest) // lit as it lies at rest, so a stir moves it without flickering its shading
	base := g.R * (sfPetalBase + float64(0.0025*float64(i)))
	l := g.R * sfPetalLen * (0.86 + float64(0.24*h1)) * unfurl * breathe
	w := g.R * sfPetalHalf * (0.85 + float64(0.3*h2)) * (0.9 + float64(0.1*unfurl))
	bend := l * (float64(0.16*(h3-0.5)) + stir)
	nb := hash01(i, 6306^v.vy.salt)
	back := 0.0 // the outer whorl, behind, a little in the shade of the inner
	if i >= 21 {
		back = 0.1
	}
	v.paint(sfLeaf{
		bx: float64(base * ux), by: float64(base * uy), ux: ux, uy: uy, l: l, w: w, bend: bend,
		id: int16(i + 1), profile: sfRayProfile,
		shade: func(t, a float64) (uint8, pixelMat, bool) {
			// A trough along the petal, arched from base to tip: the normal leans across
			// with a and along with t.
			ka, la := 0.75*a, 0.55*(t-0.38)
			sa, ca := math.Sincos(ka)
			sl, cl := math.Sincos(la)
			nx := -float64(sa*-ly) + float64(sl*lx)
			ny := -float64(sa*lx) + float64(sl*ly)
			nz := float64(ca * cl)
			lum := float64(nx*sfLight[0]) + float64(ny*sfLight[1]) + float64(nz*sfLight[2])
			lum += float64(0.06*(nb-0.5)) - back
			// The crease down the middle of the trough, where the petal is wide enough.
			if hw := w * sfRayProfile(t); hw >= 3 && t > 0.12 && t < 0.62+float64(0.12*nb) && math.Abs(float64(a*hw)) < 0.5 {
				return 0, 0, false
			}
			switch {
			case t < 0.07+float64(0.04*nb):
				return inkHero, matSunPetalDim, true
			case lum > v.vy.lit:
				return inkHero, matSunPetalLit, true
			case lum > v.vy.mid:
				return inkHero, matSunPetal, true
			}
			return inkHero, matSunPetalDim, true
		},
	})
}

// bract draws involucral bract i (counting on past the rays), green, behind the petals.
func (v *sfView) bract(i int) {
	g := &v.g
	h1 := hash01(i, 6311^v.vy.salt)
	ang := 2 * math.Pi * v.turned(wrapModF(float64(float64(i)*sfGolden), 1))
	ux, uy := math.Cos(ang), math.Sin(ang)
	base := g.R * 0.9
	l := g.R * (0.3 + float64(0.12*h1))
	v.paint(sfLeaf{
		bx: float64(base * ux), by: float64(base * uy), ux: ux, uy: uy, l: l, w: g.R * 0.075,
		bend: float64(l * 0.15 * (hash01(i, 6312^v.vy.salt) - 0.5)), id: int16(i + 1), profile: sfBractProfile,
		shade: func(t, a float64) (uint8, pixelMat, bool) { return inkNear, matSunGreen, true },
	})
}

// --- the stem, a leaf, pollen ----------------------------------------------------------------

// stemAt is the stem's centre line (physical x) and half-width at physical height y.
func (v *sfView) stemAt(y float64) (x, hw float64) {
	g := &v.g
	full := g.full
	t := clampF(-y/math.Max(1, g.bottom-g.cy), 0, 1)
	return float64(full*0.12) * math.Sin(float64(t*2.4)), full * (0.075 + float64(0.025*t))
}

func (v *sfView) stem() {
	g := &v.g
	c := v.c
	y0 := g.cy + g.R*0.2
	for iy := int(y0); iy < int(g.bottom); iy++ {
		y := g.cy - float64(iy)
		sx, hw := v.stemAt(y)
		for ix := int(math.Floor(g.cx + (sx-hw-1)*sfAspect)); ix <= int(math.Ceil(g.cx+(sx+hw+1)*sfAspect)); ix++ {
			a := ((float64(ix)-g.cx)/sfAspect - sx) / hw
			switch {
			case math.Abs(a) <= 1:
				mat := matSunGreen
				if a < -0.35 {
					mat = matSunBud
				}
				c.use(mat)
				c.set(ix, iy, inkNear)
			case math.Abs(a) <= 1.6 && hash01(ix*7919+iy*104729, 6321) < 0.12: // hairs
				c.use(matSunGreen)
				c.set(ix, iy, inkMid)
			}
		}
	}
	// One leaf off the stem, hanging out to the right, its blade heart-shaped.
	full := g.full
	ly := -(g.bottom - g.cy) * 0.56
	if ly > -g.R*1.15 {
		return
	}
	sx, hw := v.stemAt(ly)
	ang := -0.5 + float64(0.04*(2*noise1(float64(v.flut*0.5), 6322)-1))
	ux, uy := math.Cos(ang), math.Sin(ang)
	px, py := sx+hw*0.6, ly
	// The petiole.
	pl := full * 0.22
	c.use(matSunGreen)
	for k := 0.0; k <= pl; k += 0.5 {
		x, y := g.dot(px+float64(ux*k), py+float64(uy*k)+float64(0.02*k*k))
		c.set(roundInt(x), roundInt(y), inkNear)
	}
	bx, by := px+float64(ux*pl), py+float64(uy*pl)+float64(0.02*pl*pl)
	ang2 := ang - 0.4
	v.paint(sfLeaf{
		bx: bx, by: by, ux: math.Cos(ang2), uy: math.Sin(ang2), l: full * 1.2, w: full * 0.42,
		bend: -full * 0.18, id: int16(sfRays + sfBracts + 1),
		profile: func(t float64) float64 {
			// A heart: lobes at the base, widest a third of the way, a pointed tip, the edge
			// serrated.
			p := math.Sin(math.Pi * math.Pow(t, 0.62))
			if t < 0.12 {
				p = math.Max(p, 0.55+t*2)
			}
			return p * (1 - float64(0.07*math.Abs(math.Sin(t*38))))
		},
		shade: func(t, a float64) (uint8, pixelMat, bool) {
			// The midrib and paired veins are dark grooves.
			if math.Abs(a) < 0.07 && t > 0.08 && t < 0.92 {
				return 0, 0, false
			}
			vein := wrapModF(t*5.5-math.Abs(a)*1.3, 1)
			if vein < 0.09 && t > 0.1 && t < 0.86 && math.Abs(a) < 0.85 {
				return 0, 0, false
			}
			if a > 0.2 {
				return inkNear, matSunBud, true
			}
			return inkNear, matSunGreen, true
		},
	})
}

// pollen scatters a few grains drifting slowly up through the open area, and the faint dust of
// the air.
func (v *sfView) pollen() {
	g := &v.g
	c := v.c
	w, h := g.right-g.left, g.bottom-g.top
	n := int(w * h / 1400)
	clock := float64(v.st.drift*2.2) + float64(v.st.pos*0.04)
	for i := 0; i < n; i++ {
		sp := 0.5 + hash01(i, 6331)
		x := g.left + wrapModF(hash01(i, 6332)*w+float64(3*math.Sin(float64(clock*0.07*sp)+float64(i))), w)
		y := g.top + wrapModF(hash01(i, 6333)*h-float64(clock*sp), h)
		switch {
		case hash01(i, 6334) < 0.3:
			c.use(matSunPollen)
		case hash01(i, 6334) < 0.55:
			c.use(matSunStigma)
		default:
			c.use(matSunSeedDeep)
		}
		c.set(roundInt(x), roundInt(y), inkFar)
	}
}
