package pixel

import "math"

// The mandelbrot scene's field: for every dot of the canvas, what the iteration says about
// the point of the plane under it — inside, or outside with a smooth escape count ν and a
// distance to the set. A full escape-time image is tens of thousands of orbits, hundreds of
// steps each, so it is sampled adaptively, in three passes:
//   - a lattice every 4 dots;
//   - every 2 dots, in the 4×4 blocks the set might cross (the distance estimate at a
//     corner is less than the block is wide);
//   - every dot, in the 2×2 blocks whose corners disagree on inside against outside.
// Everywhere else ν and the distance are interpolated from the block's corners. Outside the
// detail box (the open area, in the TUI) only the first lattice is computed: there the
// scene is just a faint texture.

// mbView maps dots to the plane: c = b + a·w, where w is the dot's offset from the frame's
// middle (gx, gy), with x divided by the dots' stretch and y flipped so the imaginary axis
// points up. a carries the scale (plane units per dot) and the rotation.
type mbView struct {
	gx, gy float64
	ax, ay float64
	bx, by float64
	maxIt  int
}

// mbStretch: a terminal dot is a little narrower than it is tall (as snStretch).
const mbStretch = 1.15

// at is the point of the plane under dot coordinates (x, y) (dot centres at +0.5).
func (v mbView) at(x, y float64) (cx, cy float64) {
	wx := (x - v.gx) / mbStretch
	wy := v.gy - y
	cx = v.bx + float64(float64(v.ax*wx)-float64(v.ay*wy))
	cy = v.by + float64(float64(v.ax*wy)+float64(v.ay*wx))
	return cx, cy
}

// dot is where point (cx, cy) of the plane lies, in dot coordinates: w = (c − b)/a.
func (v mbView) dot(cx, cy float64) (x, y float64) {
	dx, dy := cx-v.bx, cy-v.by
	n := float64(v.ax*v.ax) + float64(v.ay*v.ay)
	wx := float64(float64(dx*v.ax)+float64(dy*v.ay)) / n
	wy := float64(float64(dy*v.ax)-float64(dx*v.ay)) / n
	return v.gx + float64(wx*mbStretch), v.gy - wy
}

// unit is the plane's length of one (vertical) dot.
func (v mbView) unit() float64 { return math.Sqrt(float64(v.ax*v.ax) + float64(v.ay*v.ay)) }

// Kinds of dot.
const (
	mbOut    uint8 = iota // escapes: nu and dist are set
	mbIn                  // in the set: the orbit settled on a cycle
	mbEdge                // undecided at the step cap: on, or a hair from, the boundary
	mbUnseen              // not computed yet
	mbQueued              // waiting in the batch
)

// mbDust is the distance (dots) inside which the set's filaments are drawn as dust; a Julia
// set near the edge of the Mandelbrot set is a dust of points itself, so there only the
// nearest fifth of a dot is, to keep its clusters apart.
const (
	mbDust      = 1.2
	mbJuliaDust = 0.5
)

// mbBox is a rectangle of dots, [x0, x1) × [y0, y1).
type mbBox struct{ x0, y0, x1, y1 int }

func (b mbBox) has(x, y int) bool { return x >= b.x0 && x < b.x1 && y >= b.y0 && y < b.y1 }

// mbField holds one frame's samples, one per dot (plus a lattice row and column past the
// canvas edge, so blocks along the edge have corners).
type mbField struct {
	w, h   int // dots
	stride int
	kind   []uint8
	nu     []float64
	dist   []float64 // in dots
	dust   float64   // the distance the set's dust is drawn within
	jobs   []mbJob
	iters  int // steps iterated (for tuning)
	orbits int
}

func (f *mbField) reset(w, h int) {
	f.w, f.h, f.stride = w, h, w+5
	n := f.stride * (h + 5)
	if cap(f.kind) < n {
		f.kind = make([]uint8, n)
		f.nu = make([]float64, n)
		f.dist = make([]float64, n)
	}
	f.kind, f.nu, f.dist = f.kind[:n], f.nu[:n], f.dist[:n]
	for i := range f.kind {
		f.kind[i] = mbUnseen
	}
	f.jobs = f.jobs[:0]
	f.iters, f.orbits = 0, 0
}

// mbSolver decides points: the view, the iteration, and what it knows without iterating.
type mbSolver struct {
	v      mbView
	unit   float64
	k      mbKernel
	target *mbTarget // when set, points well inside its minibrot's cardioid need no iteration
}

// queue asks for dot (x, y), answering at once when no iteration is needed.
func (f *mbField) queue(s *mbSolver, x, y int) {
	i := y*f.stride + x
	if f.kind[i] != mbUnseen {
		return
	}
	cx, cy := s.v.at(float64(x)+0.5, float64(y)+0.5)
	f.orbits++
	if !s.k.julia && (mbInMain(cx, cy) || (s.target != nil && s.target.surelyInside(cx, cy))) {
		f.kind[i] = mbIn
		return
	}
	f.kind[i] = mbQueued
	f.jobs = append(f.jobs, mbJob{px: cx, py: cy, slot: int32(i)})
}

// run iterates the queued points.
func (f *mbField) run(s *mbSolver) {
	mbBatch(f.jobs, &s.k, func(slot int32, p mbPoint) {
		f.iters += p.steps
		switch {
		case p.inside && (p.period > 0 || s.k.julia):
			// (A Julia set is computed once, at one cap: an orbit still bounded there is in
			// its filled set or a hair from it.)
			f.kind[slot] = mbIn
		case p.inside:
			f.kind[slot] = mbEdge
		default:
			f.kind[slot], f.nu[slot], f.dist[slot] = mbOut, p.nu, p.de/s.unit
		}
	})
	f.jobs = f.jobs[:0]
}

func (f *mbField) corners(x0, y0, x1, y1 int) [4]int {
	s := f.stride
	return [4]int{y0*s + x0, y0*s + x1, y1*s + x0, y1*s + x1}
}

// clear reports a block the set doesn't reach into: all four corners escape and the
// boundary is (by the distance estimate) further off than the block is wide.
func (f *mbField) clear(x0, y0, x1, y1 int) bool {
	span := float64(x1 - x0)
	for _, i := range f.corners(x0, y0, x1, y1) {
		if f.kind[i] != mbOut || f.dist[i] < float64(span*1.25) {
			return false
		}
	}
	return true
}

// uniform reports a 2×2 block whose corners agree on their kind: all outside (ν and the
// distance interpolate well enough between them — a block's dust and open plane then meet
// along the interpolated distance's contour, a smooth edge), all inside or all undecided.
func (f *mbField) uniform(x0, y0, x1, y1 int) bool {
	c := f.corners(x0, y0, x1, y1)
	k := f.kind[c[0]]
	for _, i := range c[1:] {
		if f.kind[i] != k {
			return false
		}
	}
	return true
}

// fill gives the block's uncomputed dots its corners' kind, interpolating ν and the distance.
func (f *mbField) fill(x0, y0, x1, y1 int) {
	s := f.stride
	c := f.corners(x0, y0, x1, y1)
	inv := 1 / float64(x1-x0)
	for y := y0; y <= y1; y++ {
		ty := float64(float64(y-y0) * inv)
		for x := x0; x <= x1; x++ {
			i := y*s + x
			if f.kind[i] != mbUnseen {
				continue
			}
			tx := float64(float64(x-x0) * inv)
			k := f.kind[c[mbNearest(tx, ty)]]
			f.kind[i] = k
			if k == mbOut {
				f.nu[i] = mbBilerp(f.nu[c[0]], f.nu[c[1]], f.nu[c[2]], f.nu[c[3]], tx, ty)
				f.dist[i] = mbBilerp(f.dist[c[0]], f.dist[c[1]], f.dist[c[2]], f.dist[c[3]], tx, ty)
			}
		}
	}
}

// fillCoarse fills a block outside the detail box: interpolated where all its corners
// escape, else each dot takes its nearest corner.
func (f *mbField) fillCoarse(x0, y0, x1, y1 int) {
	c := f.corners(x0, y0, x1, y1)
	allOut := true
	for _, i := range c {
		allOut = allOut && f.kind[i] == mbOut
	}
	if allOut {
		f.fill(x0, y0, x1, y1)
		return
	}
	s := f.stride
	inv := 1 / float64(x1-x0)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			i := y*s + x
			if f.kind[i] != mbUnseen {
				continue
			}
			j := c[mbNearest(float64(float64(x-x0)*inv), float64(float64(y-y0)*inv))]
			f.kind[i], f.nu[i], f.dist[i] = f.kind[j], f.nu[j], f.dist[j]
		}
	}
}

// mbNearest is the corner (0 top left, 1 top right, 2 bottom left, 3 bottom right) nearest
// a point at (tx, ty) in the unit block.
func mbNearest(tx, ty float64) int {
	k := 0
	if tx > 0.5 {
		k++
	}
	if ty > 0.5 {
		k += 2
	}
	return k
}

func mbBilerp(a, b, c, d, tx, ty float64) float64 {
	top := a + float64((b-a)*tx)
	bot := c + float64((d-c)*tx)
	return top + float64((bot-top)*ty)
}

// compute fills the field for view v on a w×h canvas, in full detail inside box: the
// Mandelbrot set (target, if set, is the minibrot the view may hold), or with julia the
// Julia set of (jx, jy).
func (f *mbField) compute(v mbView, w, h int, box mbBox, target *mbTarget, julia bool, jx, jy float64) {
	f.reset(w, h)
	f.dust = mbDust
	if julia {
		f.dust = mbJuliaDust
	}
	s := &mbSolver{v: v, unit: v.unit(), target: target,
		k: mbKernel{julia: julia, jx: jx, jy: jy, maxIt: v.maxIt}}
	// Brent's check: an orbit back within a thousandth of a dot of a saved point (but never
	// looser than 1e-10) has settled on a cycle. A Julia set's plane is the orbit's own, so
	// there a twentieth of a dot is close enough (its cycles near the edge of the set
	// attract slowly).
	e := math.Min(float64(s.unit*1e-3), 1e-10)
	if julia {
		e = float64(s.unit * 0.05)
	}
	s.k.eps2 = float64(e * e)

	// Pass 1: the lattice every 4 dots.
	for y := 0; y <= h+3; y += 4 {
		for x := 0; x <= w+3; x += 4 {
			f.queue(s, x, y)
		}
	}
	f.run(s)
	// Pass 2: every 2 dots, in the blocks the set might cross.
	open := func(bx, by int) bool {
		return box.has(bx, by) || box.has(bx+3, by) || box.has(bx, by+3) || box.has(bx+3, by+3)
	}
	for by := 0; by < h; by += 4 {
		for bx := 0; bx < w; bx += 4 {
			if !open(bx, by) || f.clear(bx, by, bx+4, by+4) {
				continue
			}
			for y := by; y <= by+4; y += 2 {
				for x := bx; x <= bx+4; x += 2 {
					f.queue(s, x, y)
				}
			}
		}
	}
	f.run(s)
	// Pass 3: every dot, in the 2×2 blocks whose corners disagree.
	for by := 0; by < h; by += 4 {
		for bx := 0; bx < w; bx += 4 {
			if !open(bx, by) || f.kind[(by+2)*f.stride+bx+2] == mbUnseen {
				continue
			}
			for sy := by; sy < by+4; sy += 2 {
				for sx := bx; sx < bx+4; sx += 2 {
					if f.uniform(sx, sy, sx+2, sy+2) {
						continue
					}
					for y := sy; y <= sy+2; y++ {
						for x := sx; x <= sx+2; x++ {
							f.queue(s, x, y)
						}
					}
				}
			}
		}
	}
	f.run(s)
	// Fill in everything not computed.
	for by := 0; by < h; by += 4 {
		for bx := 0; bx < w; bx += 4 {
			switch {
			case !open(bx, by):
				f.fillCoarse(bx, by, bx+4, by+4)
			case f.kind[(by+2)*f.stride+bx+2] == mbUnseen:
				f.fill(bx, by, bx+4, by+4)
			default:
				for sy := by; sy < by+4; sy += 2 {
					for sx := bx; sx < bx+4; sx += 2 {
						f.fill(sx, sy, sx+2, sy+2)
					}
				}
			}
		}
	}
}

// at reads dot (x, y).
func (f *mbField) at(x, y int) (kind uint8, nu, dist float64) {
	i := y*f.stride + x
	return f.kind[i], f.nu[i], f.dist[i]
}

// touchesInside reports an outside dot with a neighbour (left, right, up, down) inside.
func (f *mbField) touchesInside(x, y int) bool {
	i := y*f.stride + x
	if x > 0 && f.kind[i-1] == mbIn || f.kind[i+1] == mbIn || f.kind[i+f.stride] == mbIn {
		return true
	}
	return y > 0 && f.kind[i-f.stride] == mbIn
}

// dustEdge reports a dot of the set's dust (within dust dots of it) with a neighbour (left,
// right, up, down) out in the open plane.
func (f *mbField) dustEdge(x, y int, dust float64) bool {
	i := y*f.stride + x
	open := func(j int) bool { return f.kind[j] == mbOut && f.dist[j] >= dust }
	return (x > 0 && open(i-1)) || open(i+1) || open(i+f.stride) || (y > 0 && open(i-f.stride))
}
