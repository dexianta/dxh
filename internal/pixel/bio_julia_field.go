package pixel

import "math"

// The julia scene's field: for every dot, what iterating the point under it tells — escaping
// (with its equipotential ν and distance to K_c), inside (with its basin's phase and internal
// level), or on J_c. Sampled adaptively as the mandelbrot field is: a lattice every 4 dots,
// every 2 dots in the blocks K_c might reach into, every dot in the 2×2 blocks whose corners
// disagree; the rest interpolated. K_c is symmetric under z ↦ −z (both z and −z map to z² + c),
// so a dot whose mirror through the view's centre is already known copies it.

type juField struct {
	w, h   int
	stride int
	kind   []uint8
	label  []uint8
	nu     []float64
	dist   []float64 // dots
	level  []float64
	rim    []uint8 // K_c's dots: how many dots in from the open plane (juRimFar and beyond: deep)
	jobs   []int32
	mirror []int32 // dots waiting on their mirror image's answer
	iters  int
}

func (f *juField) reset(w, h int) {
	f.w, f.h, f.stride = w, h, w+5
	n := f.stride * (h + 5)
	if cap(f.kind) < n {
		f.kind = make([]uint8, n)
		f.label = make([]uint8, n)
		f.nu = make([]float64, n)
		f.dist = make([]float64, n)
		f.level = make([]float64, n)
	}
	f.kind, f.label, f.nu, f.dist, f.level = f.kind[:n], f.label[:n], f.nu[:n], f.dist[:n], f.level[:n]
	for i := range f.kind {
		f.kind[i] = juUnseen
	}
	f.jobs, f.mirror = f.jobs[:0], f.mirror[:0]
	f.iters = 0
}

// juSolver: the view, the kernel, and the mirrors. Dots (x, y) and (mx − x, my − y) lie over
// z and −z (mx < 0 when the view isn't centred on a dot boundary); for real c, K_c is also
// symmetric under z ↦ z̄ and z ↦ −z̄, which flip the view top to bottom and left to right
// (conj). A mirror image's orbit is the orbit's own image, step for step and bit for bit,
// so its answer is copied.
type juSolver struct {
	v      mbView
	unit   float64
	k      juKernel
	mx, my int
	conj   bool
}

func (f *juField) queue(s *juSolver, x, y int) {
	i := y*f.stride + x
	if f.kind[i] != juUnseen {
		return
	}
	if s.mx >= 0 {
		if f.wait(i, x, y, s.mx-x, s.my-y) {
			return
		}
		if s.conj && (f.wait(i, x, y, x, s.my-y) || f.wait(i, x, y, s.mx-x, y)) {
			return
		}
	}
	f.kind[i] = juQueued
	f.jobs = append(f.jobs, int32(i))
}

// wait answers dot i (at x, y) from its mirror image (ox, oy) if that is known, or has it
// wait on it if it is queued; it reports whether it did either.
func (f *juField) wait(i, x, y, ox, oy int) bool {
	if ox < 0 || oy < 0 || ox >= f.stride || oy >= f.h+5 || (ox == x && oy == y) {
		return false
	}
	j := oy*f.stride + ox
	switch f.kind[j] {
	case juUnseen:
		return false
	case juQueued:
		f.kind[i] = juQueued
		f.mirror = append(f.mirror, int32(i), int32(j))
	default:
		f.copy(i, j)
	}
	return true
}

func (f *juField) copy(i, j int) {
	f.kind[i], f.label[i], f.nu[i], f.dist[i], f.level[i] = f.kind[j], f.label[j], f.nu[j], f.dist[j], f.level[j]
}

func (f *juField) run(s *juSolver) {
	for _, i := range f.jobs {
		x, y := int(i)%f.stride, int(i)/f.stride
		zx, zy := s.v.at(float64(x)+0.5, float64(y)+0.5)
		p := s.k.orbit(zx, zy)
		f.iters += p.steps
		f.kind[i], f.label[i], f.level[i] = p.kind, p.label, p.level
		if p.kind == juOut {
			f.nu[i], f.dist[i] = p.nu, p.de/s.unit
		}
	}
	for k := 0; k < len(f.mirror); k += 2 {
		f.copy(int(f.mirror[k]), int(f.mirror[k+1]))
	}
	f.jobs, f.mirror = f.jobs[:0], f.mirror[:0]
}

func (f *juField) corners(x0, y0, x1, y1 int) [4]int {
	s := f.stride
	return [4]int{y0*s + x0, y0*s + x1, y1*s + x0, y1*s + x1}
}

// clear: a block K_c doesn't reach into (all corners escape, the set further off than the
// block is wide).
func (f *juField) clear(x0, y0, x1, y1 int) bool {
	span := float64(x1 - x0)
	for _, i := range f.corners(x0, y0, x1, y1) {
		if f.kind[i] != juOut || f.dist[i] < float64(span*1.25) {
			return false
		}
	}
	return true
}

// uniform: a 2×2 block whose corners agree (and, inside, lie in basins of the same phase
// between the same two level curves, so the curves are traced dot by dot, not as chords).
func (f *juField) uniform(x0, y0, x1, y1 int, lvScale float64) bool {
	c := f.corners(x0, y0, x1, y1)
	k, l := f.kind[c[0]], f.label[c[0]]
	lv := math.Floor(float64(f.level[c[0]] * lvScale))
	for _, i := range c[1:] {
		if f.kind[i] != k {
			return false
		}
		if k == juIn && (f.label[i] != l || math.Floor(float64(f.level[i]*lvScale)) != lv) {
			return false
		}
	}
	return true
}

func (f *juField) fill(x0, y0, x1, y1 int) {
	s := f.stride
	c := f.corners(x0, y0, x1, y1)
	inv := 1 / float64(x1-x0)
	for y := y0; y <= y1; y++ {
		ty := float64(float64(y-y0) * inv)
		for x := x0; x <= x1; x++ {
			i := y*s + x
			if f.kind[i] != juUnseen {
				continue
			}
			tx := float64(float64(x-x0) * inv)
			j := c[mbNearest(tx, ty)]
			f.kind[i], f.label[i] = f.kind[j], f.label[j]
			switch f.kind[i] {
			case juOut:
				if f.kind[c[0]] == juOut && f.kind[c[1]] == juOut && f.kind[c[2]] == juOut && f.kind[c[3]] == juOut {
					f.nu[i] = mbBilerp(f.nu[c[0]], f.nu[c[1]], f.nu[c[2]], f.nu[c[3]], tx, ty)
					f.dist[i] = mbBilerp(f.dist[c[0]], f.dist[c[1]], f.dist[c[2]], f.dist[c[3]], tx, ty)
				} else {
					f.nu[i], f.dist[i] = f.nu[j], f.dist[j]
				}
			case juIn:
				if f.kind[c[0]] == juIn && f.kind[c[1]] == juIn && f.kind[c[2]] == juIn && f.kind[c[3]] == juIn {
					f.level[i] = mbBilerp(f.level[c[0]], f.level[c[1]], f.level[c[2]], f.level[c[3]], tx, ty)
				} else {
					f.level[i] = f.level[j]
				}
			}
		}
	}
}

// compute fills the field for view v (centred on 0) on a w×h canvas, in detail inside box.
func (f *juField) compute(v mbView, k juKernel, w, h int, box mbBox) {
	f.reset(w, h)
	s := &juSolver{v: v, unit: v.unit(), k: k, mx: -1}
	// The mirror: dot centre x + 0.5 ↔ 2gx − x − 0.5, a dot when 2gx is whole.
	if gx2, gy2 := float64(2*v.gx), float64(2*v.gy); gx2 == float64(int(gx2)) && gy2 == float64(int(gy2)) {
		s.mx, s.my = int(gx2)-1, int(gy2)-1
		s.conj = k.d.cy == 0
	}
	for y := 0; y <= h+3; y += 4 {
		for x := 0; x <= w+3; x += 4 {
			f.queue(s, x, y)
		}
	}
	f.run(s)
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
	for by := 0; by < h; by += 4 {
		for bx := 0; bx < w; bx += 4 {
			if !open(bx, by) || f.kind[(by+2)*f.stride+bx+2] == juUnseen {
				continue
			}
			for sy := by; sy < by+4; sy += 2 {
				for sx := bx; sx < bx+4; sx += 2 {
					if f.uniform(sx, sy, sx+2, sy+2, s.k.lvScale) {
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
	for by := 0; by < h; by += 4 {
		for bx := 0; bx < w; bx += 4 {
			if f.kind[(by+2)*f.stride+bx+2] == juUnseen {
				f.fill(bx, by, bx+4, by+4)
				continue
			}
			for sy := by; sy < by+4; sy += 2 {
				for sx := bx; sx < bx+4; sx += 2 {
					f.fill(sx, sy, sx+2, sy+2)
				}
			}
		}
	}
}

func (f *juField) at(x, y int) int { return y*f.stride + x }

// juRimFar is how deep the rim's shading reaches into K_c (dots).
const juRimFar = 4

// measureRim finds, for every dot of K_c, how far in from the open plane it is (in steps
// left, right, up and down; capped at juRimFar): a two-pass chamfer from the open dots.
func (f *juField) measureRim() {
	n := len(f.kind)
	if cap(f.rim) < n {
		f.rim = make([]uint8, n)
	}
	f.rim = f.rim[:n]
	for i := range f.rim {
		f.rim[i] = juRimFar
		if f.kind[i] == juOut && f.dist[i] >= juDust {
			f.rim[i] = 0
		}
	}
	s := f.stride
	rows := n / s
	for y := 0; y < rows; y++ {
		for x := 0; x < s; x++ {
			i := y*s + x
			if x > 0 && f.rim[i-1]+1 < f.rim[i] {
				f.rim[i] = f.rim[i-1] + 1
			}
			if y > 0 && f.rim[i-s]+1 < f.rim[i] {
				f.rim[i] = f.rim[i-s] + 1
			}
		}
	}
	for y := rows - 1; y >= 0; y-- {
		for x := s - 1; x >= 0; x-- {
			i := y*s + x
			if x < s-1 && f.rim[i+1]+1 < f.rim[i] {
				f.rim[i] = f.rim[i+1] + 1
			}
			if y < rows-1 && f.rim[i+s]+1 < f.rim[i] {
				f.rim[i] = f.rim[i+s] + 1
			}
		}
	}
}
