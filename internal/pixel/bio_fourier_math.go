package pixel

import (
	"math"
	"sort"
	"sync"
)

// The fourier scene's mathematics: each drawing is a closed path z(t) = x(t) + i·y(t), sampled
// at fourierM points evenly spaced along its length, and transformed once by the discrete
// Fourier transform into coefficients c_k (k = −M/2 … M/2−1):
//
//	c_k = (1/M) Σ_n z_n e^{−2πi·k·n/M},   z_n = Σ_k c_k e^{+2πi·k·n/M}.
//
// Each c_k is a vector of length |c_k| turning k times per loop, starting at angle arg c_k: an
// epicycle. Sorted by length, largest first, and chained tip to tail, the end of the chain is
// the partial sum of the series, and with every term it passes through every sample exactly.
// Products feeding sums are written float64(a*b) so no platform fuses them (arm64's FMA would
// make native frames differ from WebAssembly's by an ulp).

const (
	fourierM        = 1024 // samples per drawing, evenly spaced along its length
	fourierMaxTerms = 512  // the most terms the scene ever uses
)

// fourierTerm is one epicycle: frequency k (turns per loop) and coefficient c_k.
type fourierTerm struct {
	k      int
	re, im float64
	amp    float64 // |c_k|
}

// fourierShape is a drawing ready to be traced.
type fourierShape struct {
	name   string
	idle   float64 // the terms it settles on at rest
	terms  []fourierTerm
	cum    []float64 // cum[n]: the share of the energy (Σ|c_k|², k ≠ 0) in the n largest terms
	energy float64
	halfW  float64 // the samples' half-extent (shape units; the centre is the origin)
	halfH  float64
	dcRe   float64 // c_0, the centroid (the chain's fixed origin)
	dcIm   float64
	stroke bool // a line drawn out and back, rather than an outline
}

// fourierTwiddle holds cos and sin of 2π·j/M.
var fourierTwiddle = sync.OnceValue(func() [2][]float64 {
	c, s := make([]float64, fourierM), make([]float64, fourierM)
	for j := range c {
		a := 2 * math.Pi * float64(j) / fourierM
		c[j], s[j] = math.Cos(a), math.Sin(a)
	}
	return [2][]float64{c, s}
})

// fourierFFT transforms re, im (length a power of two dividing fourierM) in place: sign −1 is
// the forward transform (unscaled), +1 the inverse.
func fourierFFT(re, im []float64, sign float64) {
	n := len(re)
	tw := fourierTwiddle()
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half, step := size/2, fourierM/size
		for start := 0; start < n; start += size {
			for k := 0; k < half; k++ {
				wr, wi := tw[0][k*step], float64(sign*tw[1][k*step])
				a, b := start+k, start+k+half
				xr := float64(re[b]*wr) - float64(im[b]*wi)
				xi := float64(re[b]*wi) + float64(im[b]*wr)
				re[b], im[b] = re[a]-xr, im[a]-xi
				re[a], im[a] = re[a]+xr, im[a]+xi
			}
		}
	}
}

// fourierPt is a point of a drawing as designed: on a grid of ~100 units, y down; corner
// points are sharp, the rest are passed through smoothly.
type fourierPt struct {
	x, y   float64
	corner bool
}

// fourierDesign is a drawing as authored.
type fourierDesign struct {
	name   string
	idle   float64
	stroke bool // an open line, traced out and back
	pts    []fourierPt
}

// fourierDense turns the design's points into a dense polyline: straight between two corners,
// else a Catmull–Rom curve (a corner's tangent runs along its segment).
func fourierDense(d fourierDesign) (xs, ys []float64) {
	p := d.pts
	n := len(p)
	segs := n
	if d.stroke {
		segs = n - 1
	}
	at := func(i int) fourierPt {
		if d.stroke {
			return p[max(0, min(n-1, i))]
		}
		return p[wrapMod(i, n)]
	}
	const sub = 24
	for i := 0; i < segs; i++ {
		p1, p2 := at(i), at(i+1)
		p0, p3 := at(i-1), at(i+2)
		if p1.corner || (d.stroke && i == 0) {
			p0 = p1
		}
		if p2.corner || (d.stroke && i == segs-1) {
			p3 = p2
		}
		m1x, m1y := (p2.x-p0.x)/2, (p2.y-p0.y)/2
		m2x, m2y := (p3.x-p1.x)/2, (p3.y-p1.y)/2
		if p1.corner && p2.corner {
			m1x, m1y, m2x, m2y = p2.x-p1.x, p2.y-p1.y, p2.x-p1.x, p2.y-p1.y
		}
		for s := 0; s < sub; s++ {
			t := float64(s) / sub
			t2 := float64(t * t)
			t3 := float64(t2 * t)
			h00 := float64(2*t3) - float64(3*t2) + 1
			h10 := t3 - float64(2*t2) + t
			h01 := float64(3*t2) - float64(2*t3)
			h11 := t3 - t2
			xs = append(xs, float64(h00*p1.x)+float64(h10*m1x)+float64(h01*p2.x)+float64(h11*m2x))
			ys = append(ys, float64(h00*p1.y)+float64(h10*m1y)+float64(h01*p2.y)+float64(h11*m2y))
		}
	}
	if d.stroke {
		last := p[n-1]
		xs, ys = append(xs, last.x), append(ys, last.y)
		// Back along the same line to close the loop.
		for i := len(xs) - 2; i > 0; i-- {
			xs, ys = append(xs, xs[i]), append(ys, ys[i])
		}
	}
	return xs, ys
}

// fourierResample places fourierM points evenly along the closed polyline.
func fourierResample(xs, ys []float64) (rx, ry []float64) {
	n := len(xs)
	cum := make([]float64, n+1)
	for i := 0; i < n; i++ {
		j := (i + 1) % n
		cum[i+1] = cum[i] + math.Hypot(xs[j]-xs[i], ys[j]-ys[i])
	}
	total := cum[n]
	rx, ry = make([]float64, fourierM), make([]float64, fourierM)
	seg := 0
	for m := 0; m < fourierM; m++ {
		s := float64(total*float64(m)) / fourierM
		for seg < n-1 && cum[seg+1] <= s {
			seg++
		}
		j := (seg + 1) % n
		f := 0.0
		if l := cum[seg+1] - cum[seg]; l > 0 {
			f = (s - cum[seg]) / l
		}
		rx[m] = xs[seg] + float64(f*(xs[j]-xs[seg]))
		ry[m] = ys[seg] + float64(f*(ys[j]-ys[seg]))
	}
	return rx, ry
}

// fourierAnalyse samples a design and takes its transform: the coefficients sorted by length
// (ties by lower frequency, then positive first, so the order is the same everywhere).
func fourierAnalyse(d fourierDesign) fourierShape {
	rx, ry := fourierResample(fourierDense(d))
	minX, maxX, minY, maxY := rx[0], rx[0], ry[0], ry[0]
	for i := range rx {
		minX, maxX = math.Min(minX, rx[i]), math.Max(maxX, rx[i])
		minY, maxY = math.Min(minY, ry[i]), math.Max(maxY, ry[i])
	}
	// Centre the drawing on its bounding box and scale its larger half-extent to 1.
	cx, cy := (minX+maxX)/2, (minY+maxY)/2
	sc := 2 / math.Max(maxX-minX, maxY-minY)
	for i := range rx {
		rx[i] = float64((rx[i] - cx) * sc)
		ry[i] = float64((ry[i] - cy) * sc)
	}
	sh := fourierShape{name: d.name, idle: d.idle, stroke: d.stroke,
		halfW: float64((maxX - minX) * sc / 2), halfH: float64((maxY - minY) * sc / 2)}
	sh.dcRe, sh.dcIm, sh.terms = fourierCoefficients(rx, ry)
	sh.cum = make([]float64, len(sh.terms)+1)
	for i, t := range sh.terms {
		sh.cum[i+1] = sh.cum[i] + float64(t.amp*t.amp)
	}
	sh.energy = sh.cum[len(sh.terms)]
	for i := range sh.cum {
		sh.cum[i] /= sh.energy
	}
	return sh
}

// fourierCoefficients is the DFT of the samples: c_0 and every other term, largest first.
func fourierCoefficients(xs, ys []float64) (dcRe, dcIm float64, terms []fourierTerm) {
	re := append([]float64(nil), xs...)
	im := append([]float64(nil), ys...)
	fourierFFT(re, im, -1)
	n := len(re)
	for j := range re {
		re[j] /= float64(n)
		im[j] /= float64(n)
	}
	for j := 1; j < n; j++ {
		k := j
		if j >= n/2 {
			k = j - n
		}
		terms = append(terms, fourierTerm{k: k, re: re[j], im: im[j],
			amp: math.Sqrt(float64(re[j]*re[j]) + float64(im[j]*im[j]))})
	}
	sort.SliceStable(terms, func(a, b int) bool {
		ta, tb := terms[a], terms[b]
		// Compare lengths to 1e-12 so an ulp of difference between platforms can't reorder.
		qa, qb := math.Round(ta.amp*1e12), math.Round(tb.amp*1e12)
		if qa != qb {
			return qa > qb
		}
		if absInt(ta.k) != absInt(tb.k) {
			return absInt(ta.k) < absInt(tb.k)
		}
		return ta.k > tb.k
	})
	return re[0], im[0], terms
}

// fourierWeight is how much of the term at rank r (0 = largest) is in use when n terms are:
// the n-th fades in as n passes through it, so adding terms never pops.
func fourierWeight(n float64, r int) float64 {
	w := clampF(n-float64(r), 0, 1)
	return float64(w*w) * (3 - 2*w)
}

// fourierCurve is the partial sum with n terms (weighted as fourierWeight), sampled at
// len(re) evenly spaced moments of the loop (a power of two ≤ fourierM), into re, im; only
// the first `upto` ranks count (−1: all). The origin is c_0.
func (sh *fourierShape) fourierCurve(n float64, upto int, re, im []float64) {
	for i := range re {
		re[i], im[i] = 0, 0
	}
	size := len(re)
	for r, t := range sh.terms {
		if upto >= 0 && r >= upto {
			break
		}
		w := fourierWeight(n, r)
		if w <= 0 {
			break
		}
		if t.k >= size/2 || t.k < -size/2 {
			continue
		}
		j := wrapMod(t.k, size)
		re[j] += float64(w * t.re)
		im[j] += float64(w * t.im)
	}
	fourierFFT(re, im, 1)
}

// fourierShapes are the drawings, analysed once.
var fourierShapes = sync.OnceValue(func() []fourierShape {
	designs := fourierDesigns()
	out := make([]fourierShape, len(designs))
	for i, d := range designs {
		out[i] = fourierAnalyse(d)
	}
	return out
})

// fourierEnergy is the share of the drawing's energy (Σ|c_k|² over k ≠ 0) carried by the
// terms in use; by Parseval the mean squared distance between the partial sum and the
// samples is the rest of it.
func (sh *fourierShape) fourierEnergy(n float64) float64 {
	e := 0.0
	for r, t := range sh.terms {
		w := fourierWeight(n, r)
		if w <= 0 {
			break
		}
		// The partial sum keeps w·c_k, so it misses (1−w)·c_k of this term.
		miss := 1 - w
		e += float64(float64(t.amp*t.amp) * (1 - float64(miss*miss)))
	}
	return e / sh.energy
}

// fourierError is the root-mean-square distance between the partial sum and the samples, as a
// share of the drawing's RMS radius about its centroid.
func (sh *fourierShape) fourierError(n float64) float64 {
	return math.Sqrt(math.Max(0, 1-sh.fourierEnergy(n)))
}
