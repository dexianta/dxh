package pixel

import "math"

// The Gray–Scott solver behind /pixel turing: two chemicals on a small periodic grid (a
// torus, so the pattern has no edges and tiles seamlessly across any canvas), stepped with
// explicit Euler and a 3×3 isotropic Laplacian. Fields are float32; every product feeding a
// sum is wrapped in an explicit conversion so arm64 can't fuse it into a multiply-add, which
// keeps the WebAssembly build's frames byte-identical to native.

const (
	turN   = 128           // grid cells per side
	turP   = turN + 2      // padded row stride (a one-cell halo copied from the far side)
	turDU  = float32(0.64) // diffusion weights for the 3×3 kernel (u spreads twice as fast as v)
	turDV  = float32(0.32)
	turKAx = float32(0.2)  // kernel: edge neighbours…
	turKDi = float32(0.05) // …and diagonals (centre −1)
)

// turField is the chemistry: u (the substrate, fed in) and v (the autocatalyst, the pattern),
// with per-cell feed and kill rates so two regimes can meet across the grid.
type turField struct {
	u, v   []float32 // padded turP×turP
	nu, nv []float32
	f, k   []float32 // turN×turN
}

func newTurField() *turField {
	t := &turField{
		u: make([]float32, turP*turP), v: make([]float32, turP*turP),
		nu: make([]float32, turP*turP), nv: make([]float32, turP*turP),
		f: make([]float32, turN*turN), k: make([]float32, turN*turN),
	}
	for i := range t.u {
		t.u[i] = 1
	}
	return t
}

func (t *turField) clone() *turField {
	c := &turField{
		u: append([]float32(nil), t.u...), v: append([]float32(nil), t.v...),
		nu: make([]float32, turP*turP), nv: make([]float32, turP*turP),
		f: append([]float32(nil), t.f...), k: append([]float32(nil), t.k...),
	}
	return c
}

// at is the padded index of grid cell (x, y), 0 ≤ x, y < turN.
func turAt(x, y int) int { return (y+1)*turP + x + 1 }

// halo copies the opposite edges into the padding so the stencil wraps around the torus.
func turHalo(a []float32) {
	for y := 1; y <= turN; y++ {
		r := y * turP
		a[r] = a[r+turN]
		a[r+turN+1] = a[r+1]
	}
	copy(a[0:turP], a[turN*turP:turN*turP+turP])
	copy(a[(turN+1)*turP:(turN+2)*turP], a[turP:2*turP])
}

// step runs one Gray–Scott step of length dt:
//
//	u += dt·(Du∇²u − uv² + F(1−u))
//	v += dt·(Dv∇²v + uv² − (F+k)v)
func (t *turField) step(dt float32) {
	turHalo(t.u)
	turHalo(t.v)
	u, v, nu, nv := t.u, t.v, t.nu, t.nv
	du, dv := float32(dt*turDU), float32(dt*turDV)
	for y := 0; y < turN; y++ {
		row := (y+1)*turP + 1
		fr := t.f[y*turN : y*turN+turN]
		kr := t.k[y*turN : y*turN+turN]
		for x := 0; x < turN; x++ {
			i := row + x
			uc, vc := u[i], v[i]
			ua := u[i-1] + u[i+1] + u[i-turP] + u[i+turP]
			ud := u[i-turP-1] + u[i-turP+1] + u[i+turP-1] + u[i+turP+1]
			va := v[i-1] + v[i+1] + v[i-turP] + v[i+turP]
			vd := v[i-turP-1] + v[i-turP+1] + v[i+turP-1] + v[i+turP+1]
			lu := float32(ua*turKAx) + float32(ud*turKDi) - uc
			lv := float32(va*turKAx) + float32(vd*turKDi) - vc
			uvv := float32(float32(uc*vc) * vc)
			f, k := fr[x], kr[x]
			ru := float32(du*lu) + float32(dt*(float32(f*(1-uc))-uvv))
			rv := float32(dv*lv) + float32(dt*(uvv-float32((f+k)*vc)))
			nu[i] = uc + ru
			nv[i] = vc + rv
		}
	}
	t.u, t.nu = nu, u
	t.v, t.nv = nv, v
}

// setFK sets uniform feed and kill rates.
func (t *turField) setFK(f, k float32) {
	for i := range t.f {
		t.f[i], t.k[i] = f, k
	}
}

// vAt reads v at grid cell (x, y), wrapping around the torus.
func (t *turField) vAt(x, y int) float32 { return t.v[turAt(wrapMod(x, turN), wrapMod(y, turN))] }

// --- float32 helpers that round the same everywhere ----------------------------------

func turClamp(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// turSmooth is smoothstep on 0..1.
func turSmooth(t float32) float32 {
	t = turClamp(t, 0, 1)
	return float32(float32(t*t) * (3 - float32(2*t)))
}

// turDelta is the shortest signed offset from a to b around the torus.
func turDelta(a, b float64) float64 {
	d := b - a
	for d > turN/2 {
		d -= turN
	}
	for d < -turN/2 {
		d += turN
	}
	return d
}

// --- the bloom: how a new regime spreads ----------------------------------------------

// turBloom is a transition's front: the new regime takes hold first near an origin close to
// the middle of the view and spreads outwards as a slightly ragged circle, so for a while
// the old pattern and the new meet along a soft, moving border.
type turBloom struct {
	phi    []float32 // when (0..1 of the transition) each cell's front arrives
	ox, oy float64
}

const turBloomEdge = float32(0.22) // the border's width (in transition time)

func newTurBloom(seg int, seed uint32) *turBloom {
	b := &turBloom{phi: make([]float32, turN*turN)}
	b.ox = turN/2 + (hash01(seg, varyMix(seed, 6121))-0.5)*36
	b.oy = turN/2 + (hash01(seg, varyMix(seed, 6122))-0.5)*36
	reach := float64(turN) * 0.62 // the front has crossed everything by here
	for y := 0; y < turN; y++ {
		dy := turDelta(b.oy, float64(y))
		for x := 0; x < turN; x++ {
			dx := turDelta(b.ox, float64(x))
			d := math.Sqrt(float64(dx*dx) + float64(dy*dy))
			// A ragged front: lumps a few wavelengths across, fixed per transition.
			rag := turLumps(x, y, varyMix(seed, uint32(seg*7+6123)))
			b.phi[y*turN+x] = float32(clampF(d/reach+float64(0.16*rag), 0, 1))
		}
	}
	return b
}

// mix is how far cell i has gone over to the new regime at transition phase p.
func (b *turBloom) mix(i int, p float32) float32 {
	return turSmooth(float32(float32(p*(1+turBloomEdge))-b.phi[i]) / turBloomEdge)
}

// turLumps is smooth periodic value noise in −0.5..0.5 on a coarse lattice (8×8 over the
// torus), interpolated without anything a compiler could fuse.
func turLumps(x, y int, salt uint32) float64 {
	const cells = 8
	const span = turN / cells
	gx, gy := x/span, y/span
	fx := float64(x-gx*span) / span
	fy := float64(y-gy*span) / span
	h := func(i, j int) float64 { return hash01(wrapMod(i, cells)*131+wrapMod(j, cells)*7, salt) }
	sx := float64(float64(fx*fx) * (3 - float64(2*fx)))
	sy := float64(float64(fy*fy) * (3 - float64(2*fy)))
	top := h(gx, gy) + float64((h(gx+1, gy)-h(gx, gy))*sx)
	bot := h(gx, gy+1) + float64((h(gx+1, gy+1)-h(gx, gy+1))*sx)
	return top + float64((bot-top)*sy) - 0.5
}

// --- seeding, drops and wounds --------------------------------------------------------

// turDrop sets a small disc of the autocatalyst at (x, y): a seed that grows into a spot.
func turDrop(t *turField, x, y, r float64) {
	ri := int(r) + 1
	for dy := -ri; dy <= ri; dy++ {
		for dx := -ri; dx <= ri; dx++ {
			if float64(dx*dx+dy*dy) > float64(r*r) {
				continue
			}
			j := turAt(wrapMod(int(x)+dx, turN), wrapMod(int(y)+dy, turN))
			t.u[j], t.v[j] = 0.5, 0.25
		}
	}
}

// turSeedSpots scatters spots at roughly the pattern's own spacing (dart throwing), so a few
// hundred steps relax them into a developed leopard pattern instead of the thousands a
// handful of seeds would take to fill the skin.
func turSeedSpots(t *turField, salt uint32) {
	var xs, ys []float64
	min2 := float64(turSpace * turSpace)
	for i := 0; i < 600; i++ {
		x, y := hash01(i, salt+6131)*turN, hash01(i, salt+6132)*turN
		ok := true
		for j := range xs {
			dx, dy := turDelta(xs[j], x), turDelta(ys[j], y)
			if float64(dx*dx)+float64(dy*dy) < min2 {
				ok = false
				break
			}
		}
		if ok {
			xs, ys = append(xs, x), append(ys, y)
			turDrop(t, x, y, 3)
		}
	}
}

// turWipe clears a disc of radius r around (x, y) back to bare substrate, softly at its rim.
func turWipe(t *turField, x, y, r float64) {
	ri := int(r) + 2
	for dy := -ri; dy <= ri; dy++ {
		for dx := -ri; dx <= ri; dx++ {
			d := math.Sqrt(float64(dx*dx + dy*dy))
			w := turSmooth(float32((r - d) / 2.5))
			if w <= 0 {
				continue
			}
			j := turAt(wrapMod(int(x)+dx, turN), wrapMod(int(y)+dy, turN))
			t.u[j] += float32((1 - t.u[j]) * w)
			t.v[j] -= float32(t.v[j] * w)
		}
	}
}
