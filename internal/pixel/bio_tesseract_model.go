package pixel

import (
	"math"
	"sync"
)

// The tesseract scene's model: the six regular convex 4-polytopes, built exactly — vertices
// from their classical coordinates, scaled to a circumradius of 1, and edges joining every
// pair of vertices at the shortest distance — then a double rotation in 4D and the two
// perspective projections, 4D → 3D → 2D.

// tessPoly is one regular 4-polytope.
type tessPoly struct {
	name      string // "tesseract", "24-cell", …
	schlafli  string // "{4,3,3}"
	v, e      int    // vertex and edge counts (built; checked in the tests)
	f, c      int    // face and cell counts (as known; the tests count them from the geometry)
	fact      string // a line for the readout (≤ 28 runes)
	verts     [][4]float64
	edges     [][2]int32
	tube      float64 // the edges' tube radius as a share of the view's radius
	bead      float64 // the vertex beads' radius, likewise
	crowd     float64 // 0 for a sparse figure, towards 1 for the dense ones (thins the far side)
	preRotate [6]float64
}

// The tour, in order: Enter (or a few minutes' rest) steps on, and after the 5-cell it comes
// back round to the tesseract.
const (
	tessT8 = iota // tesseract, the 8-cell
	tessT16
	tessT24
	tessT600
	tessT120
	tessT5
	tessTour
)

var (
	tessOnce  sync.Once
	tessPolys [tessTour]*tessPoly
)

// tessPolytopes builds the six polytopes once (a few milliseconds, the 120-cell's 600
// vertices the bulk of it).
func tessPolytopes() *[tessTour]*tessPoly {
	tessOnce.Do(func() {
		tessPolys = [tessTour]*tessPoly{
			tessT8: tessBuild(&tessPoly{name: "tesseract", schlafli: "{4,3,3}", f: 24, c: 8,
				fact: "8 cubes · dual: 16-cell", tube: 0.026, bead: 0.042},
				tessTesseractVerts()),
			tessT16: tessBuild(&tessPoly{name: "16-cell", schlafli: "{3,3,4}", f: 32, c: 16,
				fact: "16 tetrahedra · dual: 8-cell", tube: 0.024, bead: 0.042,
				preRotate: [6]float64{0.35, 0.2, 0.55, 0.3, 0.15, 0.4}},
				tessCrossVerts()),
			tessT24: tessBuild(&tessPoly{name: "24-cell", schlafli: "{3,4,3}", f: 96, c: 24,
				fact: "24 octahedra · no 3D twin", tube: 0.014, bead: 0.03, crowd: 0.4,
				preRotate: [6]float64{0.3, 0.45, 0.2, 0.62, 0.25, 0.1}},
				tess24Verts()),
			tessT600: tessBuild(&tessPoly{name: "600-cell", schlafli: "{3,3,5}", f: 1200, c: 600,
				fact: "dual of the 120-cell", tube: 0.006, bead: 0.014, crowd: 0.85,
				preRotate: [6]float64{0.2, 0.33, 0.47, 0.11, 0.29, 0.53}},
				tess600Verts()),
			tessT120: tessBuild(&tessPoly{name: "120-cell", schlafli: "{5,3,3}", f: 720, c: 120,
				fact: "dual of the 600-cell", tube: 0.006, bead: 0.0, crowd: 0.9,
				preRotate: [6]float64{0.41, 0.17, 0.29, 0.38, 0.12, 0.22}},
				tess120Verts()),
			tessT5: tessBuild(&tessPoly{name: "5-cell", schlafli: "{3,3,3}", f: 10, c: 5,
				fact: "4-simplex · self-dual", tube: 0.03, bead: 0.05,
				preRotate: [6]float64{0.3, 0.6, 0.25, 0.5, 0.2, 0.35}},
				tess5Verts()),
		}
	})
	return &tessPolys
}

// --- vertices ------------------------------------------------------------------------------

var tessPhi = (1 + math.Sqrt(5)) / 2 // the golden ratio

// tessTesseractVerts: the 16 points (±½, ±½, ±½, ±½).
func tessTesseractVerts() [][4]float64 {
	var out [][4]float64
	for i := 0; i < 16; i++ {
		var v [4]float64
		for k := 0; k < 4; k++ {
			v[k] = 0.5
			if i>>k&1 == 1 {
				v[k] = -0.5
			}
		}
		out = append(out, v)
	}
	return out
}

// tessCrossVerts: the 16-cell's 8 points ±1 on each axis.
func tessCrossVerts() [][4]float64 {
	var out [][4]float64
	for k := 0; k < 4; k++ {
		for _, s := range [2]float64{1, -1} {
			var v [4]float64
			v[k] = s
			out = append(out, v)
		}
	}
	return out
}

// tess24Verts: the 24-cell as the tesseract's 16 vertices and the 16-cell's 8 together (all
// on the unit 3-sphere) — the same 24 points that open the 600-cell's list.
func tess24Verts() [][4]float64 {
	return append(tessCrossVerts(), tessTesseractVerts()...)
}

// tess600Verts: the 600-cell's 120 vertices — the 24-cell's 24 and the 96 even permutations
// of ½(±φ, ±1, ±1/φ, 0). As unit quaternions they are the binary icosahedral group.
func tess600Verts() [][4]float64 {
	out := tess24Verts()
	return append(out, tessEvenPerms([4]float64{tessPhi / 2, 0.5, 1 / tessPhi / 2, 0})...)
}

// tess120Verts: the 120-cell's 600 vertices (circumradius √8 before scaling) — all
// permutations of (0, 0, ±2, ±2), (±1, ±1, ±1, ±√5), (±φ⁻², ±φ, ±φ, ±φ) and
// (±φ⁻¹, ±φ⁻¹, ±φ⁻¹, ±φ²), and the odd permutations of (0, ±φ⁻², ±1, ±φ²),
// (0, ±φ⁻¹, ±φ, ±√5) and (±φ⁻¹, ±1, ±φ, ±2). (The classical list takes the even ones; this is
// its mirror image, which puts every vertex at the centre of one of tess600Verts' 600
// tetrahedra — the two figures dual and aligned.)
func tess120Verts() [][4]float64 {
	p := tessPhi
	p2 := float64(p * p)
	ip, ip2 := 1/p, 1/p2
	s5 := math.Sqrt(5)
	var out [][4]float64
	for _, b := range [][4]float64{{0, 0, 2, 2}, {1, 1, 1, s5}, {ip2, p, p, p}, {ip, ip, ip, p2}} {
		out = tessAppendNew(out, tessAllPerms(b))
	}
	for _, b := range [][4]float64{{0, ip2, 1, p2}, {0, ip, p, s5}, {ip, 1, p, 2}} {
		out = tessAppendNew(out, tessPermuted(b, tessPerms4[12:]))
	}
	return out
}

// tess5Verts: the 4-simplex — a regular tetrahedron and an apex on the w axis, centred.
func tess5Verts() [][4]float64 {
	a := 1 / math.Sqrt(5)
	return [][4]float64{{1, 1, 1, -a}, {1, -1, -1, -a}, {-1, 1, -1, -a}, {-1, -1, 1, -a}, {0, 0, 0, 4 * a}}
}

// tessPerms4 lists the 24 permutations of four places, the even ones first.
var tessPerms4 = func() [][4]int {
	var even, odd [][4]int
	for a := 0; a < 4; a++ {
		for b := 0; b < 4; b++ {
			for c := 0; c < 4; c++ {
				d := 6 - a - b - c
				if a == b || a == c || b == c || d == a || d == b || d == c {
					continue
				}
				p := [4]int{a, b, c, d}
				inv := 0
				for i := 0; i < 4; i++ {
					for j := i + 1; j < 4; j++ {
						if p[i] > p[j] {
							inv++
						}
					}
				}
				if inv%2 == 0 {
					even = append(even, p)
				} else {
					odd = append(odd, p)
				}
			}
		}
	}
	return append(even, odd...)
}()

// tessSigned is every sign choice of b's non-zero entries.
func tessSigned(b [4]float64) [][4]float64 {
	out := [][4]float64{b}
	for k := 0; k < 4; k++ {
		if b[k] == 0 {
			continue
		}
		n := len(out)
		for i := 0; i < n; i++ {
			v := out[i]
			v[k] = -v[k]
			out = append(out, v)
		}
	}
	return out
}

func tessPermuted(b [4]float64, perms [][4]int) [][4]float64 {
	var out [][4]float64
	for _, s := range tessSigned(b) {
		for _, p := range perms {
			out = tessAppendNew(out, [][4]float64{{s[p[0]], s[p[1]], s[p[2]], s[p[3]]}})
		}
	}
	return out
}

func tessAllPerms(b [4]float64) [][4]float64  { return tessPermuted(b, tessPerms4) }
func tessEvenPerms(b [4]float64) [][4]float64 { return tessPermuted(b, tessPerms4[:12]) }

// tessAppendNew appends the points of add not already in out (in order, so the build is the
// same everywhere).
func tessAppendNew(out, add [][4]float64) [][4]float64 {
	for _, v := range add {
		dup := false
		for _, o := range out {
			if o == v {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, v)
		}
	}
	return out
}

func tessDot(a, b [4]float64) float64 {
	return float64(a[0]*b[0]) + float64(a[1]*b[1]) + float64(a[2]*b[2]) + float64(a[3]*b[3])
}

func tessDist2(a, b [4]float64) float64 {
	d := [4]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2], a[3] - b[3]}
	return tessDot(d, d)
}

// tessBuild scales the vertices onto the unit 3-sphere, turns them to the polytope's resting
// pose, and joins every pair at the shortest distance.
func tessBuild(p *tessPoly, verts [][4]float64) *tessPoly {
	r := math.Sqrt(tessDot(verts[0], verts[0]))
	m := tessPoseMatrix(p.preRotate)
	p.verts = make([][4]float64, len(verts))
	for i, v := range verts {
		for k := range v {
			v[k] /= r
		}
		p.verts[i] = tessApply(m, v)
	}
	shortest := math.Inf(1)
	for i := range p.verts {
		for j := i + 1; j < len(p.verts); j++ {
			shortest = math.Min(shortest, tessDist2(p.verts[i], p.verts[j]))
		}
	}
	for i := range p.verts {
		for j := i + 1; j < len(p.verts); j++ {
			if tessDist2(p.verts[i], p.verts[j]) < float64(shortest*1.0001) {
				p.edges = append(p.edges, [2]int32{int32(i), int32(j)})
			}
		}
	}
	p.v, p.e = len(p.verts), len(p.edges)
	return p
}

// --- rotation -------------------------------------------------------------------------------

type tessMat [4][4]float64

func tessIdentity() tessMat {
	return tessMat{{1, 0, 0, 0}, {0, 1, 0, 0}, {0, 0, 1, 0}, {0, 0, 0, 1}}
}

// tessPlane is a rotation by angle a in the plane of axes i and j.
func tessPlane(i, j int, a float64) tessMat {
	m := tessIdentity()
	c, s := math.Cos(a), math.Sin(a)
	m[i][i], m[j][j] = c, c
	m[i][j], m[j][i] = -s, s
	return m
}

func tessMul(a, b tessMat) tessMat {
	var m tessMat
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			m[i][j] = float64(a[i][0]*b[0][j]) + float64(a[i][1]*b[1][j]) + float64(a[i][2]*b[2][j]) + float64(a[i][3]*b[3][j])
		}
	}
	return m
}

func tessApply(m tessMat, v [4]float64) [4]float64 {
	return [4]float64{tessDot(m[0], v), tessDot(m[1], v), tessDot(m[2], v), tessDot(m[3], v)}
}

// tessPoseMatrix turns a polytope out of its axis-aligned pose (angles in the xy, xz, xw, yz,
// yw and zw planes) so that at rest no two vertices stack up in the view.
func tessPoseMatrix(a [6]float64) tessMat {
	m := tessIdentity()
	for k, pl := range [6][2]int{{0, 1}, {0, 2}, {0, 3}, {1, 2}, {1, 3}, {2, 3}} {
		if a[k] != 0 {
			m = tessMul(tessPlane(pl[0], pl[1], a[k]), m)
		}
	}
	return m
}

// The double rotation: the xw plane turns (the tesseract turning itself inside out) while the
// yz plane turns more slowly, so the figure also tumbles in 3D. Two simultaneous rotations in
// completely orthogonal planes are possible only from four dimensions up.
const (
	tessIdleTurn = 0.12   // radians in the xw plane per unit of idle drift (a half turn in ~80 s)
	tessTypeTurn = 0.0044 // and per unit typed (flat out, ~4× the idle pace)
	tessYZRatio  = 0.382  // the yz plane turns this much slower (1/φ², never quite repeating)
)

// tessAngles are the xw and yz angles for a scene state, wrapped to a turn. Variety: a
// showing opens at its own place in each turn (the same two planes, the same paces).
func tessAngles(st ambientState) (xw, yz float64) {
	turn := float64(st.drift*tessIdleTurn) + float64(st.pos*tessTypeTurn)
	if st.seed != 0 {
		a, b := float64(0.5*(st.vary(0x9B02, 0)+1)), float64(0.5*(st.vary(0x9B02, 1)+1))
		xw = 2 * math.Pi * wrapModF(turn/(2*math.Pi)+a, 1)
		yz = 2 * math.Pi * wrapModF(float64(turn*tessYZRatio)/(2*math.Pi)+b, 1)
		return xw, yz
	}
	xw = 2 * math.Pi * wrapModF(turn/(2*math.Pi), 1)
	yz = 2 * math.Pi * wrapModF(float64(turn*tessYZRatio)/(2*math.Pi), 1)
	return xw, yz
}

// tessRotate turns v by xw in the xw plane and yz in the yz plane (cosines and sines given).
func tessRotate(v [4]float64, cxw, sxw, cyz, syz float64) [4]float64 {
	return [4]float64{
		float64(cxw*v[0]) - float64(sxw*v[3]),
		float64(cyz*v[1]) - float64(syz*v[2]),
		float64(syz*v[1]) + float64(cyz*v[2]),
		float64(sxw*v[0]) + float64(cxw*v[3]),
	}
}

// --- projection -----------------------------------------------------------------------------

// The 4D eye sits on the w axis at distance tessEye4 (circumradii) and projects onto the w = 0
// hyperplane: a point at w is scaled by E/(E − w), so the side nearer the eye (w > 0) swells
// and the far side shrinks — the tesseract's outer and inner cube. The circumscribed 3-sphere
// projects to a ball of radius E/√(E² − 1); everything is scaled by that to the unit ball. Then
// a 3D eye at tessEye3 (ball radii) looks at it from a little above and to the side.
const (
	tessEye4  = 2.0
	tessEye3  = 5.0
	tessYaw   = 0.52 // the 3D view turned about the vertical (radians)
	tessPitch = 0.38 // and looking down this much
)

var tessBall4 = tessEye4 / math.Sqrt(tessEye4*tessEye4-1)

// tessSilhouette is the unit ball's outline radius in the final view.
var tessSilhouette = tessEye3 / math.Sqrt(tessEye3*tessEye3-1)

// tessProj is a vertex in the view: screen position as a share of the view's radius (x right,
// y up), depth (towards the viewer, −1..1), its w, and its scale (both perspectives).
type tessProj struct {
	x, y, z, w, k float64
}

var tessViewCY, tessViewSY = math.Cos(tessYaw), math.Sin(tessYaw)
var tessViewCP, tessViewSP = math.Cos(tessPitch), math.Sin(tessPitch)

func tessProject(v [4]float64) tessProj {
	s4 := tessEye4 / (tessEye4 - v[3]) / tessBall4
	x, y, z := float64(v[0]*s4), float64(v[1]*s4), float64(v[2]*s4)
	// Turn about the vertical, then tip towards the viewer (looking down).
	x, z = float64(tessViewCY*x)+float64(tessViewSY*z), float64(tessViewCY*z)-float64(tessViewSY*x)
	y, z = float64(tessViewCP*y)-float64(tessViewSP*z), float64(tessViewSP*y)+float64(tessViewCP*z)
	k3 := tessEye3 / (tessEye3 - z)
	return tessProj{x: float64(x * k3), y: float64(y * k3), z: z, w: v[3], k: float64(s4 * k3)}
}
