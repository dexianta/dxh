package pixel

import "math"

// /pixel mitosis: framing, the field of cells around, and an interphase cell — its outline,
// cytoplasm, nucleus, centrosomes and microtubule array. The division itself is in
// bio_mitosis_division.go.

// mitView maps the world (measured in cell radii) to canvas dots.
type mitView struct {
	cx, cy     float64 // the canvas dot the camera looks at
	r          float64 // dots per cell radius (vertically)
	base       float64 // the spindle's usual direction: 0 across, π/2 up and down
	camX, camY float64 // the world point under (cx, cy)
	ex, ey     float64 // the composition's half-extent in dots, kept clear of the neighbours
	r0         float64 // dots per cell radius before zooming
	zoomMax    float64 // how far the view may close in on a round cell
}

const (
	mitReach   = 1.78 // the dividing cell's half-length in cell radii, with a margin
	mitBreadth = 1.08 // …and its half-width
)

// mitFrame frames the scene: in the open column beside the chat when there is one, else on
// the chat's centre, with the spindle lying along the longer side of the room.
func mitFrame(c *dotCanvas, an spaceAnchor) mitView {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	openH := an.bottom - an.top
	var v mitView
	var hw, hh float64
	if an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		v.cx, v.cy = an.cx, an.top+openH*0.5
		hw, hh = math.Min(an.r, w-an.cx), openH*0.5
	} else {
		v.cx, v.cy = w/2, (top+bottom)/2
		hw, hh = math.Min(an.r, w/2), (bottom-top)*0.5
	}
	hw, hh = hw-2, hh-3
	across := math.Min(hw/(mitReach*mitStretch), hh/mitBreadth)
	upright := math.Min(hh/mitReach, hw/(mitBreadth*mitStretch))
	v.r = across
	if upright > across*1.05 {
		v.r, v.base = upright, math.Pi/2
	}
	v.r = clampF(v.r, 14, 62)
	v.r0 = v.r
	// A round cell (interphase to metaphase) needs less room than a dividing one: the view
	// closes in on it, as far as the room across the axis allows.
	across = hh / v.r
	if v.base != 0 {
		across = hw / (v.r * mitStretch)
	}
	v.zoomMax = clampF(across/1.12, 1, 1.3)
	long, wide := (mitReach+0.45)*v.r, (mitBreadth+0.35)*v.r
	if v.base == 0 {
		v.ex, v.ey = long*mitStretch, wide
	} else {
		v.ex, v.ey = wide*mitStretch, long
	}
	return v
}

func (v *mitView) screen(wx, wy float64) (float64, float64) {
	dx, dy := float64((wx-v.camX)*v.r), float64((wy-v.camY)*v.r)
	return v.cx + float64(dx*mitStretch), v.cy + dy
}

func (v *mitView) world(x, y float64) (float64, float64) {
	return v.camX + (x-v.cx)/(v.r*mitStretch), v.camY + (y-v.cy)/v.r
}

// mitAxes is a cell's own frame: p along its spindle axis, q across it.
type mitAxes struct{ ox, oy, ca, sa float64 }

func mitAxesAt(ox, oy, theta float64) mitAxes {
	return mitAxes{ox: ox, oy: oy, ca: math.Cos(theta), sa: math.Sin(theta)}
}

func (f mitAxes) world(p, q float64) (float64, float64) {
	return f.ox + float64(p*f.ca) - float64(q*f.sa), f.oy + float64(p*f.sa) + float64(q*f.ca)
}

func (f mitAxes) local(wx, wy float64) (float64, float64) {
	dx, dy := wx-f.ox, wy-f.oy
	return float64(dx*f.ca) + float64(dy*f.sa), float64(dy*f.ca) - float64(dx*f.sa)
}

// mitDot lights a dot unless something brighter is already there.
func mitDot(c *dotCanvas, x, y int, ink uint8, m pixelMat) {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return
	}
	i := y*c.w + x
	if c.ink[i] > ink {
		return
	}
	c.ink[i], c.mat[i] = ink, m
}

// mitGrain is a fixed random threshold per dot: dithering against it gives the grainy,
// organic texture of a fluorescence image rather than an ordered pattern. Pass coordinates in
// the drawn object's own frame so the grain travels with it.
func mitGrain(x, y int, salt uint32) float64 { return hash01(x*7919+y*104729, salt) }

// --- the field: other cells, out of focus ---------------------------------------------------

// drawMitBackground scatters the rest of the culture across the canvas, faint and soft:
// neighbouring cells' nuclei (one or two of them dividing too), wisps of their microtubules and
// specks of debris. Fixed to the canvas, so it holds still while the cell on show moves.
func drawMitBackground(c *dotCanvas, v *mitView) {
	n := c.w * c.h / 700
	for i := 0; i < n; i++ {
		x, y := int(hash01(i, 8301)*float64(c.w)), int(hash01(i, 8302)*float64(c.h))
		mitDot(c, x, y, inkFar, matNone)
	}
	sp := v.r * 2.6
	spx := sp * mitStretch
	cols, rows := int(float64(c.w)/spx)+2, int(float64(c.h)/sp)+2
	for j := -1; j < rows; j++ {
		for i := -1; i < cols; i++ {
			k := (j+3)*131 + i + 3
			x := (float64(i) + 0.5*float64(wrapMod(j, 2)) + 0.25 + 0.55*(hash01(k, 8311)-0.5)) * spx
			y := (float64(j) + 0.5 + 0.55*(hash01(k, 8312)-0.5)) * sp
			dx, dy := (x-v.cx)/v.ex, (y-v.cy)/v.ey
			if dx*dx+dy*dy < 1 {
				continue
			}
			drawMitNeighbour(c, v, x, y, k)
		}
	}
}

// drawMitNeighbour draws a cell beyond the focal plane: a soft disc of chromatin and a few
// wisps of tubulin — or, now and then, one caught in metaphase, a blurred bar of chromosomes.
func drawMitNeighbour(c *dotCanvas, v *mitView, x, y float64, k int) {
	rn := v.r * (0.36 + 0.16*hash01(k, 8313))
	salt := 8320 + uint32(k&0xFFF)*3
	bright := 0.18 + 0.12*hash01(k, 8314)
	dividing := hash01(k, 8315) < 0.17
	ang := hash01(k, 8316) * math.Pi
	ca, sa := math.Cos(ang), math.Sin(ang)
	ix, iy := roundInt(x), roundInt(y)
	if ix+int(rn*mitStretch)+2 < 0 || ix-int(rn*mitStretch)-2 >= c.w || iy+int(rn)+2 < 0 || iy-int(rn)-2 >= c.h {
		return
	}
	for ly := -int(rn) - 1; ly <= int(rn)+1; ly++ {
		if iy+ly < 0 || iy+ly >= c.h {
			continue
		}
		ey := float64(ly) / rn
		span := int(rn*mitStretch*math.Sqrt(math.Max(0, 1-ey*ey))) + 1
		for lx := max(-span, -ix); lx <= min(span, c.w-1-ix); lx++ {
			g := mitGrain(lx, ly, salt)
			if g > bright*1.6 {
				continue
			}
			ex := float64(lx) / (rn * mitStretch)
			var dens float64
			if dividing {
				a, b := float64(ex*ca)+float64(ey*sa), float64(ey*ca)-float64(ex*sa)
				dens = bright * 1.5 * (1 - smoothstep(0.1, 0.3, math.Abs(a))) * (1 - smoothstep(0.55, 0.8, math.Abs(b)))
			} else {
				rr := math.Hypot(ex, ey)
				dens = bright * (1 - smoothstep(0.55, 1, rr)) * (0.6 + 0.8*noise2(ex*2.6, ey*2.6, salt))
			}
			if g < dens {
				mitDot(c, ix+lx, iy+ly, inkFar, matMitDNADim)
			}
		}
	}
	// Tubulin: a few short faint strands around the nucleus (two cones, if it is dividing).
	c.use(matMitTubuleDim)
	for s := 0; s < 7; s++ {
		a := 2*math.Pi*hash01(k*7+s, 8317) + 0.3
		if dividing {
			a = ang + float64(s%2)*math.Pi + 0.5*(hash01(k*7+s, 8317)-0.5)
		}
		r0 := rn * (1.15 + 0.3*hash01(k*7+s, 8318))
		r1 := r0 + rn*(0.3+0.5*hash01(k*7+s, 8319))
		for r := r0; r < r1; r += 1.6 {
			px, py := x+float64(math.Cos(a)*r*mitStretch), y+float64(math.Sin(a)*r)
			if dither(roundInt(px), roundInt(py), 0.7) {
				mitDot(c, roundInt(px), roundInt(py), inkFar, matMitTubuleDim)
			}
			a += 0.6 / rn
		}
	}
}

// --- the cell's outline and cytoplasm ----------------------------------------------------

// mitShape is a cell's outline in its own frame: two lobes of radius rL with centres d either
// side of the middle, joined by a waist the cleavage furrow pinches (f: 0 none, 1 cut through).
// With d = 0 it is a round cell.
type mitShape struct{ d, rL, f float64 }

// half is the cell's half-width at p along its axis (0 outside it).
func (s mitShape) half(p float64) float64 {
	ap := math.Abs(p)
	h := 0.0
	if dd := ap - s.d; math.Abs(dd) < s.rL {
		h = math.Sqrt(s.rL*s.rL - float64(dd*dd))
	}
	if ap < s.d {
		neck := s.rL * (1 - s.f) * (1 + s.f*ap/s.d)
		h = math.Max(h, math.Min(s.rL, neck))
	}
	return h
}

// furrowDepth is how far the furrow has cut in, as the share of the cell's width it has taken.
func (s mitShape) furrowDepth() float64 {
	if s.rL <= 0 {
		return 0
	}
	return clampF(1-s.half(0)/s.rL, 0, 1)
}

// mitBodyStyle is how a cell's outline and cytoplasm are drawn.
type mitBodyStyle struct {
	granules float64 // cytoplasm specks (0..1)
	fade     float64 // the whole cell's brightness (a cell leaving the focal plane fades)
	ring     float64 // the contractile ring (0..1)
	salt     uint32
	// the nucleus, whose interior the cytoplasm specks avoid (world)
	nx, ny, nr float64
}

// drawMitBody draws a cell's outline — a faint grey edge, red with actin round the equator as
// the contractile ring gathers — and the specks of its cytoplasm.
func drawMitBody(c *dotCanvas, v *mitView, f mitAxes, s mitShape, st mitBodyStyle, T float64) {
	if st.fade <= 0.01 {
		return
	}
	// Cytoplasm: specks placed in the cell's own coordinates, so they ride along as it
	// changes shape, each jiggling a little (Brownian motion).
	if st.granules > 0.01 {
		n := int(v.r0 * v.r0 * 0.06)
		reach := s.d + s.rL
		for i := 0; i < n; i++ {
			if hash01(i, st.salt+11) > st.granules*st.fade {
				continue
			}
			rad, a := math.Sqrt(hash01(i, st.salt+12)), 2*math.Pi*hash01(i, st.salt+13)
			p := rad * math.Cos(a) * reach * 0.96
			q := rad * math.Sin(a) * s.half(p) * 0.92
			p += 0.014 * (2*noise1(T/17+float64(i)*1.37, st.salt+14) - 1)
			q += 0.014 * (2*noise1(T/19+float64(i)*2.11, st.salt+15) - 1)
			wx, wy := f.world(p, q)
			if st.nr > 0 && math.Hypot(wx-st.nx, wy-st.ny) < st.nr*1.04 {
				continue
			}
			x, y := v.screen(wx, wy)
			ink := inkFar
			if hash01(i, st.salt+16) < 0.12 {
				ink = inkMid
			}
			mitDot(c, roundInt(x), roundInt(y), ink, matNone)
		}
	}
	// The outline: scan the cell's box, mark what's inside, and light the edge.
	reachP := s.d + s.rL + 0.05
	var x0, y0, x1, y1 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, cp := range [4][2]float64{{-reachP, -s.rL - 0.05}, {reachP, -s.rL - 0.05}, {-reachP, s.rL + 0.05}, {reachP, s.rL + 0.05}} {
		wx, wy := f.world(cp[0], cp[1])
		sx, sy := v.screen(wx, wy)
		x0, y0, x1, y1 = math.Min(x0, sx), math.Min(y0, sy), math.Max(x1, sx), math.Max(y1, sy)
	}
	ux0, uy0, ux1, uy1 := int(math.Floor(x0))-1, int(math.Floor(y0))-1, int(math.Ceil(x1))+1, int(math.Ceil(y1))+1
	bx0, by0 := max(0, ux0), max(0, uy0)
	bx1, by1 := min(c.w-1, ux1), min(c.h-1, uy1)
	// Where the canvas cuts the box off, the cell carries on beyond it: no edge there.
	openL, openT, openR, openB := bx0 > ux0, by0 > uy0, bx1 < ux1, by1 < uy1
	bw, bh := bx1-bx0+1, by1-by0+1
	if bw <= 0 || bh <= 0 {
		return
	}
	in := make([]bool, bw*bh)
	pAt := make([]float32, bw*bh)
	for y := 0; y < bh; y++ {
		for x := 0; x < bw; x++ {
			wx, wy := v.world(float64(bx0+x), float64(by0+y))
			p, q := f.local(wx, wy)
			in[y*bw+x] = math.Abs(q) < s.half(p)
			pAt[y*bw+x] = float32(p)
		}
	}
	edgeDens := 0.85 * st.fade
	for y := 0; y < bh; y++ {
		for x := 0; x < bw; x++ {
			if !in[y*bw+x] {
				continue
			}
			edge := (x == 0 && !openL) || (y == 0 && !openT) || (x == bw-1 && !openR) || (y == bh-1 && !openB) ||
				(x > 0 && !in[y*bw+x-1]) || (x < bw-1 && !in[y*bw+x+1]) ||
				(y > 0 && !in[(y-1)*bw+x]) || (y < bh-1 && !in[(y+1)*bw+x])
			X, Y := bx0+x, by0+y
			p := float64(pAt[y*bw+x])
			if st.ring > 0.01 {
				// Actin crowds into the equator: a red band on the cortex, brightest in the
				// furrow.
				band := 0.26 - 0.2*s.f
				a := st.ring * (1 - smoothstep(0.02, band, math.Abs(p)))
				if edge && a > 0.05 {
					switch {
					case a > 0.55:
						mitDot(c, X, Y, inkNear, matMitActin)
					case dither(X, Y, a*1.6):
						mitDot(c, X, Y, inkMid, matMitActin)
					default:
						mitDot(c, X, Y, inkFar, matNone)
					}
					continue
				}
			}
			if edge && dither(X, Y, edgeDens) {
				mitDot(c, X, Y, inkFar, matNone)
			}
		}
	}
}

// --- the nucleus ---------------------------------------------------------------------------

// mitNucleus is an interphase (or re-forming) nucleus, in world coordinates.
type mitNucleus struct {
	x, y, rn  float64
	fill      float64 // diffuse chromatin (0 while the chromosomes are condensed)
	nucleolus float64
	env, brk  float64 // nuclear envelope: how much of it there is; how far it has broken up
	rabl      float64 // world direction of the chromocentre
	salt      uint32
	fade      float64
}

// drawMitNucleus draws a nucleus as DAPI shows it: mottled chromatin, brighter at the rim and
// in the chromocentre, a dark nucleolus, and the lamina round it in lavender.
func drawMitNucleus(c *dotCanvas, v *mitView, nu mitNucleus, T float64) {
	if nu.fade <= 0.01 || nu.rn <= 0 {
		return
	}
	sx, sy := v.screen(nu.x, nu.y)
	ix, iy := roundInt(sx), roundInt(sy)
	rpy := nu.rn * v.r
	rpx := rpy * mitStretch
	if amount := nu.fill * nu.fade; amount > 0.01 {
		boil := T / 520
		cr, sr := math.Cos(nu.rabl), math.Sin(nu.rabl)
		// The nucleolus sits away from the chromocentre.
		na := nu.rabl + math.Pi + 1.4*(hash01(int(nu.salt), 8401)-0.5)
		nox, noy := 0.32*math.Cos(na), 0.32*math.Sin(na)
		nor := 0.30 * nu.nucleolus
		for ly := -int(rpy) - 1; ly <= int(rpy)+1; ly++ {
			for lx := -int(rpx) - 1; lx <= int(rpx)+1; lx++ {
				ex, ey := float64(lx)/rpx, float64(ly)/rpy
				rr := math.Hypot(ex, ey)
				if rr > 1.01 {
					continue
				}
				d := 0.08 + 0.55*noise2(ex*3.1+boil, ey*3.1-boil*0.7, nu.salt) + 0.35*noise2(ex*7.3-boil, ey*7.3, nu.salt+1)
				d += 0.25 * smoothstep(0.74, 0.96, rr)
				ccx, ccy := ex-0.6*cr, ey-0.6*sr
				cc := math.Max(0, 1-(ccx*ccx+ccy*ccy)/0.05)
				d += 0.75 * cc
				if nor > 0.01 {
					dn := math.Hypot(ex-nox, ey-noy) / nor
					d *= smoothstep(0.8, 1.1, dn)
					d += 0.25 * nu.nucleolus * math.Max(0, 1-math.Abs(dn-1.2)*4)
				}
				d *= 1 - smoothstep(0.9, 1.01, rr)
				d *= amount
				g := mitGrain(lx, ly, nu.salt)
				if g > d*0.78 {
					continue
				}
				switch {
				case d > 0.95 && cc > 0.3:
					mitDot(c, ix+lx, iy+ly, inkNear, matMitChromosome)
				case d > 0.6:
					mitDot(c, ix+lx, iy+ly, inkMid, matMitDNA)
				default:
					mitDot(c, ix+lx, iy+ly, inkFar, matMitDNADim)
				}
			}
		}
	}
	if nu.env > 0.01 {
		const segs = 26
		spin := hash01(int(nu.salt), 8402) * 2 * math.Pi
		step := 0.8 / (nu.rn * v.r)
		for k := 0; k < segs; k++ {
			if nu.env <= hash01(k, nu.salt+21)*0.95 {
				continue
			}
			span := 2 * math.Pi / segs
			a0 := spin + float64(k)*span
			gap := span * (0.04 + 0.35*nu.brk)
			lift := 1 + nu.brk*(0.08+0.25*hash01(k, nu.salt+22))
			turn := nu.brk * 0.25 * (hash01(k, nu.salt+23) - 0.5)
			dens := nu.fade * (0.95 - 0.5*nu.brk)
			for a := a0 + gap/2; a < a0+span-gap/2; a += step {
				aa := a + turn
				x, y := sx+float64(math.Cos(aa)*rpx*lift), sy+float64(math.Sin(aa)*rpy*lift)
				if dither(roundInt(x), roundInt(y), dens) {
					mitDot(c, roundInt(x), roundInt(y), inkMid, matMitLamin)
				}
			}
		}
	}
}

// drawMitCentrosome draws a centrosome: a bright point in its halo of tubulin, larger once it
// has matured for mitosis.
func drawMitCentrosome(c *dotCanvas, v *mitView, wx, wy, size, fade float64) {
	if fade <= 0.05 {
		return
	}
	sx, sy := v.screen(wx, wy)
	x, y := roundInt(sx), roundInt(sy)
	if size > 0.35 && fade > 0.3 {
		for _, d := range [8][2]int{{-2, 0}, {2, 0}, {0, -2}, {0, 2}, {-1, -1}, {1, -1}, {-1, 1}, {1, 1}} {
			if dither(x+d[0], y+d[1], size*fade) {
				mitDot(c, x+d[0], y+d[1], inkMid, matMitTubule)
			}
		}
	}
	for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
		mitDot(c, x+d[0], y+d[1], inkNear, matMitTubule)
	}
	if fade > 0.5 {
		mitDot(c, x, y, inkLight, matFlash)
	} else {
		mitDot(c, x, y, inkNear, matMitTubule)
	}
}

// --- microtubules growing through the cytoplasm ------------------------------------------------

// mitBounds is what a growing microtubule runs into: the cell's edge (it curls along it) and,
// while it is whole, the nuclear envelope (it bends round it).
type mitBounds struct {
	f              mitAxes
	s              mitShape
	nx, ny, nr     float64
	density, fade  float64
	brightTo       float64 // the first stretch from the centrosome is drawn bright
	salt           uint32
	nucleusBlocked bool
}

// mitMarch grows one microtubule from (x, y) in direction ang, curving gently, for length
// cell radii.
func mitMarch(c *dotCanvas, v *mitView, b *mitBounds, x, y, ang, curve, length float64) {
	ds := 0.85 / v.r
	dx, dy := math.Cos(ang), math.Sin(ang)
	cc, sc := math.Cos(curve*ds), math.Sin(curve*ds)
	curled := 0.0
	for s := 0.0; s < length; s += ds {
		nx, ny := x+float64(dx*ds), y+float64(dy*ds)
		if b.nucleusBlocked && b.nr > 0 {
			rx, ry := nx-b.nx, ny-b.ny
			if rr := math.Hypot(rx, ry); rr < b.nr*1.06 {
				// Slide round the envelope, keeping on the side it was heading.
				tx, ty := -ry/rr, rx/rr
				if float64(tx*dx)+float64(ty*dy) < 0 {
					tx, ty = -tx, -ty
				}
				dx, dy = tx, ty
				nx, ny = b.nx+float64(rx/rr*b.nr*1.07), b.ny+float64(ry/rr*b.nr*1.07)
			}
		}
		p, q := b.f.local(nx, ny)
		if math.Abs(q) > b.s.half(p)-0.035 {
			// At the cortex it curls along the edge, then gives up.
			if curled > 0.07 {
				return
			}
			curled += ds
			// The outward normal, from the nearer lobe's centre; steer along the edge.
			lc := math.Copysign(math.Min(math.Abs(p), b.s.d), p)
			np, nq := p-lc, q
			if l := math.Hypot(np, nq); l > 0 {
				np, nq = np/l, nq/l
			}
			nwx, nwy := float64(np*b.f.ca)-float64(nq*b.f.sa), float64(np*b.f.sa)+float64(nq*b.f.ca)
			tx, ty := -nwy, nwx
			if float64(tx*dx)+float64(ty*dy) < 0 {
				tx, ty = -tx, -ty
			}
			dx, dy = float64(0.9*tx)-float64(0.12*nwx), float64(0.9*ty)-float64(0.12*nwy)
			if l := math.Hypot(dx, dy); l > 0 {
				dx, dy = dx/l, dy/l
			}
			continue
		}
		x, y = nx, ny
		dx, dy = float64(dx*cc)-float64(dy*sc), float64(dx*sc)+float64(dy*cc)
		sx, sy := v.screen(x, y)
		X, Y := roundInt(sx), roundInt(sy)
		if s < b.brightTo {
			if dither(X, Y, 0.9*b.fade) {
				mitDot(c, X, Y, inkMid, matMitTubule)
			}
		} else if dither(X, Y, b.density*b.fade*(1-0.5*smoothstep(length*0.6, length, s))) {
			mitDot(c, X, Y, inkFar, matMitTubuleDim)
		}
	}
}

// drawMitArray draws an interphase cell's microtubules: long, gently curving filaments
// radiating from the centrosome to the cortex, each growing and shrinking on its own.
func drawMitArray(c *dotCanvas, v *mitView, b *mitBounds, cx, cy, strength, T float64) {
	if strength <= 0.01 {
		return
	}
	const n = 24
	for k := 0; k < n; k++ {
		a := 2 * math.Pi * (float64(k) + 0.6*hash01(k, b.salt+31)) / n
		curve := 1.8 * (hash01(k, b.salt+32) - 0.5)
		life := 0.4 + 0.6*noise1(T/48+float64(k)*5.3, b.salt+33)
		length := (1.1 + 1.5*hash01(k, b.salt+34)) * life * strength
		mitMarch(c, v, b, cx, cy, a, curve, length)
	}
}

// --- an interphase cell ----------------------------------------------------------------------

// mitCell is a cell between divisions: born at a pole of its mother, it rounds up, grows, and
// readies its centrosomes for the next division. Coordinates are its mother's world.
type mitCell struct {
	x, y, axis, rc float64
	nuc            mitNucleus
	orbit          float64    // the centrosomes' distance from the nucleus centre
	psi            [2]float64 // the centrosomes' world directions from the nucleus
	ia             float64    // the interphase microtubule array
	granules, fade float64
	salt           uint32
}

func (cl *mitCell) shift(dx, dy float64) {
	cl.x, cl.y = cl.x+dx, cl.y+dy
	cl.nuc.x, cl.nuc.y = cl.nuc.x+dx, cl.nuc.y+dy
}

// mitNucleusAt is a daughter nucleus at age g (cell-cycle fractions since abscission; negative
// while it re-forms in telophase): radius, diffuse chromatin, nucleolus, envelope.
func mitNucleusAt(g float64) (rn, fill, nucleolus, env float64) {
	if g < 0 {
		rn = 0.20 + 0.08*smoothstep(-mitBirthAge, 0, g)
	} else {
		rn = 0.28 + 0.24*smoothstep(0, 0.30, g)
	}
	return rn, smoothstep(-0.125, 0, g), smoothstep(-0.02, 0.10, g), smoothstep(-0.16, -0.095, g)
}

// mitCellAt is a daughter of life prev at age g: kept (the one the view follows, which becomes
// life cur's mother) or its sister, who crawls off out of focus.
func mitCellAt(prev, cur mitLife, g float64, kept bool) mitCell {
	side := prev.sigma
	if !kept {
		side = -side
	}
	pole := prev.poleAngle(side)
	pc, ps := math.Cos(pole), math.Sin(pole)
	d := mitLobeApart + (mitKeptEnd-mitLobeApart)*smoothstep(0, mitBirthAge, g)
	cl := mitCell{
		rc:       mitLobe + (1-mitLobe)*smoothstep(0, mitBirthAge+mitProphase, g),
		axis:     cur.theta,
		granules: smoothstep(0, 0.05, g),
		fade:     1,
		salt:     cur.salt,
		ia:       smoothstep(0.02, 0.12, g) * (1 - smoothstep(mitBirthAge+mitProphase, mitBirthAge+mitProphase+0.07, g)),
	}
	psi := pole
	if kept {
		psi += mitAngleTo(pole, mitPrepAngle(pole, cur)) * smoothstep(0.06, 0.33, g)
	} else {
		d += 0.34 * smoothstep(0.08, 0.36, g)
		cl.axis, cl.salt = prev.theta, cur.salt+4099
		cl.fade = 1 - smoothstep(0.12, 0.30, g)
		psi += 0.5 * (hash01(prev.n, 8107) - 0.5) * smoothstep(0.06, 0.33, g)
	}
	cl.x, cl.y = float64(d*pc), float64(d*ps)
	rn, fill, nucleolus, env := mitNucleusAt(g)
	off := (mitPoleEnd - mitNucBack - mitLobeApart) * (1 - smoothstep(0, 0.15, g))
	cl.nuc = mitNucleus{x: cl.x + float64(off*pc), y: cl.y + float64(off*ps), rn: rn, fill: fill,
		nucleolus: nucleolus, env: env, rabl: pole, salt: cl.salt, fade: cl.fade}
	cl.orbit = rn + mitCenGap
	// S phase duplicates the centrosome; in G2 the pair sits side by side.
	split := 0.07 * smoothstep(0.21, 0.30, g)
	cl.psi = [2]float64{psi + split, psi - split}
	return cl
}

// bounds is what this cell's microtubules run into.
func (cl *mitCell) bounds(s mitShape, nucleus bool) mitBounds {
	return mitBounds{f: mitAxesAt(cl.x, cl.y, cl.axis), s: s, nx: cl.nuc.x, ny: cl.nuc.y, nr: cl.nuc.rn,
		density: 0.5, fade: cl.fade, brightTo: 0.06, salt: cl.salt, nucleusBlocked: nucleus}
}

func (cl *mitCell) style(ring float64) mitBodyStyle {
	return mitBodyStyle{granules: cl.granules, fade: cl.fade, ring: ring, salt: cl.salt,
		nx: cl.nuc.x, ny: cl.nuc.y, nr: cl.nuc.rn}
}

// centrosome is where centrosome i sits (world).
func (cl *mitCell) centrosome(i int) (float64, float64) {
	return cl.nuc.x + float64(cl.orbit*math.Cos(cl.psi[i])), cl.nuc.y + float64(cl.orbit*math.Sin(cl.psi[i]))
}

// drawMitCell draws an interphase cell: outline and cytoplasm, its microtubules, nucleus and
// centrosome(s).
func drawMitCell(c *dotCanvas, v *mitView, cl mitCell, T float64) {
	if cl.fade <= 0.01 {
		return
	}
	s := mitShape{rL: cl.rc}
	drawMitBody(c, v, mitAxesAt(cl.x, cl.y, cl.axis), s, cl.style(0), T)
	b := cl.bounds(s, true)
	x0, y0 := cl.centrosome(0)
	drawMitArray(c, v, &b, x0, y0, cl.ia, T)
	drawMitNucleus(c, v, cl.nuc, T)
	x1, y1 := cl.centrosome(1)
	drawMitCentrosome(c, v, x1, y1, 0, cl.fade)
	drawMitCentrosome(c, v, x0, y0, 0, cl.fade)
}

// --- the whole scene -------------------------------------------------------------------------

func drawMitosisField(c *dotCanvas, an spaceAnchor, st ambientState) {
	v := mitFrame(c, an)
	T := mitClockT(st.pos, st.drift)
	u, n := mitClock(st.pos, st.drift)
	prev, cur, next := mitLifeAt(n-1, v.base, st.seed), mitLifeAt(n, v.base, st.seed), mitLifeAt(n+1, v.base, st.seed)
	drawMitBackground(c, &v)
	v.r *= mitZoom(u, v.zoomMax)
	if u >= mitSettle {
		kx, ky := cur.kept()
		s := smoothstep(mitSettle, 1, u)
		v.camX, v.camY = float64(kx*s), float64(ky*s)
	}
	// The last division's other daughter, crawling away out of the focal plane.
	if g := u + mitBirthAge; g < 0.31 {
		sis := mitCellAt(prev, cur, g, false)
		kx, ky := prev.kept()
		sis.shift(-kx, -ky)
		drawMitCell(c, &v, sis, T)
	}
	if u < mitAbscission {
		drawMitMother(c, &v, prev, cur, next, u, T)
	} else {
		g := u - mitAbscission
		drawMitCell(c, &v, mitCellAt(cur, next, g, false), T)
		drawMitCell(c, &v, mitCellAt(cur, next, g, true), T)
		drawMitRemnant(c, &v, cur, next, g)
	}
	if st.event > 0 {
		drawMitPhotoactivation(c, &v, prev, cur, next, u, st)
	}
}

// mitZoom is the view's magnification at u: close on the round cell until anaphase, easing
// out as it lengthens and divides, and back in on the daughter it follows.
func mitZoom(u, most float64) float64 {
	k := 1 - smoothstep(mitAnaphase-0.005, 0.69, u)
	if u >= mitSettle {
		k = smoothstep(mitSettle, 1, u)
	}
	return 1 + (most-1)*k
}
