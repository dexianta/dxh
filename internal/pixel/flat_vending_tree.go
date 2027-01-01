package pixel

import "math"

// The cherry tree of /pixel vending, on blossom days: an old street tree beside the machine, its
// crown arching over it. Everything is in pixels from the foot of the trunk, x to the right and
// y down, at the tree's full size.

// treePuff is a cushion of blossom: rx and ry across, back of the others if it's far.
type treePuff struct {
	x, y, rx, ry float64
	far          bool
}

var (
	// (The far ones come first: the near ones are drawn over them.)
	vendTreePuffs = [...]treePuff{
		{-27, -72, 13, 9, true}, {-9, -78, 14, 9, true}, {11, -74, 13, 9, true}, {25, -64, 10, 7, true},
		{-41, -66, 11, 7.5, false}, {-20, -68, 12, 8, false}, {1, -70, 13, 8.5, false}, {18, -65, 11, 7.5, false},
		{-50, -59, 7.5, 5, false}, {-32, -60, 9, 6, false}, {-10, -61, 9.5, 6, false}, {9, -60, 9, 6, false}, {29, -57, 7.5, 5, false},
	}
	// Each bough is a run of points, as thick at each as it says.
	vendTreeBoughs = [...][][3]float64{
		{{0, 0, 6}, {-1.5, -10.9, 5}, {.5, -24, 4.4}, {-1, -36, 4}, {-5, -48, 3}, {-7, -65.4, 2}},
		{{-1, -33.8, 3}, {-12, -45.8, 2.6}, {-24, -52.3, 2}, {-42, -58.9, 1.2}},
		{{0, -31.6, 3}, {9, -43.6, 2.6}, {18, -52.3, 2}, {28, -56.7, 1.2}},
		{{6, -40.3, 2}, {8, -51.2, 1.6}, {5, -63.2, 1}},
	}

	vendBark     = hexes(0x2b2230, 0x3c2e3b, 0x554049, 0x7b5b5c, 0xa87b70)
	vendBlossom  = hexes(0x4e3049, 0x7a4a67, 0xac6b8a, 0xd78fa9, 0xf2b5c7, 0xffdbe4)
	vendLitPetal = hexc(0xffe3d2) // by the machine's own light
)

const (
	vendTreeRight = 37.0 // how far the crown reaches to the right
	vendTreeTall  = 88.0
	vendTreeGap   = 14 // from the machine to the middle of the trunk
)

// vendTree is where the tree stands: the foot of its trunk, its size (0: there's no tree), and how
// far its right side is drawn in.
type vendTree struct{ x, y, size, in float64 }

// plantFlatTree is a tree at (x, y), smaller where there isn't the height for it and its right side
// drawn in where there isn't the width. Where there's hardly any there's none.
func plantFlatTree(f *flatArt, x, y int) vendTree {
	r := vendTree{x: float64(x), y: float64(y)}
	size := clampF((r.y-f.top-2)/vendTreeTall, .6, 1)
	if r.in = math.Min(1, (f.hi-1-r.x)/(vendTreeRight*size)); r.in >= .25 {
		r.size = size
	}
	return r
}

func (v flatVendLayout) drawFlatTree(f *flatArt, st ambientState, t float64) {
	fx, fy, size, in := v.tree.x, v.tree.y, v.tree.size, v.tree.in
	at := func(x, y float64) (float64, float64) { // where a point of the tree is
		if x > 0 {
			x *= in
		}
		return fx + size*x, fy + size*y
	}
	salt := st.mix(vendSalt + 70)
	// The machine lights what faces it, less the further off it is.
	lamp := func(x, y, nx, ny float64) float64 {
		dx, dy := v.lx-x, (v.ly-6-y)*1.3
		d := math.Hypot(dx, dy) + 1e-6
		return math.Max(0, (nx*dx+ny*dy)/d*.8+.2) / (1 + d*d/(30*30))
	}

	for _, b := range vendTreeBoughs {
		for k := 1; k < len(b); k++ {
			p, q := b[k-1], b[k]
			x0, y0 := at(p[0], p[1])
			x1, y1 := at(q[0], q[1])
			n := int(math.Ceil(math.Abs(y1-y0)+math.Abs(x1-x0))) + 1
			steep := math.Abs(y1-y0) > math.Abs(x1-x0)*.6
			for i := range n {
				u := float64(i) / float64(n)
				x, y, w := lerpF(x0, x1, u), lerpF(y0, y1, u), math.Max(1, size*lerpF(p[2], q[2], u))
				for j := range iround(w) {
					e := (float64(j)+.5)/w*2 - 1 // across it, -1 on the left
					px, py, nx, ny := iround(x-w/2)+j, iround(y), e, 0.0
					if !steep {
						px, py, nx, ny = iround(x), iround(y-w/2)+j, 0, e
					}
					l := .30 - .16*e + 1.5*lamp(float64(px), float64(py), nx, ny)
					if steep && iceHash(px/2, py, salt+3) > .86 {
						l += .2 // the bark's short light bands
					}
					f.dot(px, py, stepIn(vendBark, l))
				}
			}
		}
	}
	for _, r := range [...][3]int{{-5, 0, 1}, {-4, 0, 2}, {3, 0, 1}, {4, 0, 0}, {-4, -1, 2}, {3, -1, 1}} { // its roots
		f.dot(iround(fx)+r[0], iround(fy)+r[1], vendBark[r[2]])
	}

	for i, p := range vendTreePuffs {
		x, y := at(p.x, p.y)
		cx, cy, rx, ry := iround(x), iround(y), size*p.rx, size*p.ry
		if over := x + rx + 2 - f.hi; over > 0 { // it keeps clear of the edge
			cx -= iround(over)
		}
		if p.rx < 9 { // the tips stir
			cx += iround(.8 * sinOf(t*.45+1.7*float64(i)))
		}
		s := salt + uint32(100+i)
		for dy := -iround(ry) - 2; dy <= iround(ry)+2; dy++ {
			for dx := -iround(rx) - 2; dx <= iround(rx)+2; dx++ {
				nx, ny := float64(dx)/rx, float64(dy)/ry
				d := math.Hypot(nx, ny)
				clump := chrNoise2(float64(dx)*.42+40, float64(dy)*.55+40, s)
				if d > .80+.42*clump {
					continue
				}
				nz := math.Sqrt(math.Max(0, 1-d*d))
				x, y := float64(cx+dx), float64(cy+dy)
				l := .36 + .46*(-.25*nx-.80*ny+.30*nz) + .34*(clump-.5) + .05*(iceHash(dx/2, dy, s+1)-.5)
				if p.far {
					l = l*.66 - .03
				}
				warm := lamp(x, y, nx, ny)
				c := stepIn(vendBlossom, l+.55*warm)
				f.dot(cx+dx, cy+dy, c.mix(vendLitPetal, clampF(.5*warm-.08, 0, .4)))
			}
		}
	}

	for i := range 26 { // petals lying under it
		h := func(k int) float64 { return hash01(i*5+k, salt+9) }
		x, y := fx+(h(0)+h(1)-1)*44*size, fy+2+9*h(2)
		f.mote(x, y, vendBlossom[2+int(2.4*h(3))].mul(1-.045*(y-fy)))
	}
}
