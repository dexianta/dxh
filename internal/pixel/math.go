package pixel

import "math"

// Deterministic, FMA-safe math helpers shared across scenes so frames render identically
// on arm64, amd64, and WebAssembly.

const (
	mbLn2    = 0.6931471805599453
	mbLn2Inv = 1.4426950408889634
	mbTwoPi  = 2 * math.Pi
)

// lerpF is a + (b - a)·t.
func lerpF(a, b, t float64) float64 { return a + float64((b-a)*t) }

// chrSmooth is smoothstep, FMA-safe.
func chrSmooth(e0, e1, x float64) float64 {
	t := clampF((x-e0)/(e1-e0), 0, 1)
	return float64(t*t) * (3 - float64(2*t))
}

// chrBump rises over [a, b] and falls over [c, d].
func chrBump(a, b, c, d, x float64) float64 {
	return chrSmooth(a, b, x) * (1 - chrSmooth(c, d, x))
}

// chrNoise is smooth 1-D value noise in [0, 1), FMA-safe.
func chrNoise(x float64, salt uint32) float64 {
	i := math.Floor(x)
	t := chrSmooth(0, 1, x-i)
	a, b := hash01(int(i), salt), hash01(int(i)+1, salt)
	return a + float64((b-a)*t)
}

// chrNoise2 is smooth 2-D value noise in [0, 1), FMA-safe.
func chrNoise2(x, y float64, salt uint32) float64 {
	xi, yi := math.Floor(x), math.Floor(y)
	sx, sy := chrSmooth(0, 1, x-xi), chrSmooth(0, 1, y-yi)
	ix, iy := int(xi), int(yi)
	h := func(i, j int) float64 { return hash01(i*73856093^j*19349663, salt) }
	top := lerpF(h(ix, iy), h(ix+1, iy), sx)
	bot := lerpF(h(ix, iy+1), h(ix+1, iy+1), sx)
	return lerpF(top, bot, sy)
}

// chrGrain is a fixed per-dot threshold in [0, 1).
func chrGrain(x, y int, salt uint32) float64 { return hash01(x*7919+y*104729, salt) }

// mbExp is e^x, FMA-safe (|x| ≲ 700).
func mbExp(x float64) float64 {
	k := math.Floor(float64(x*mbLn2Inv) + 0.5)
	r := x - float64(k*mbLn2)
	t := 1.0
	for n := 13; n >= 1; n-- {
		t = 1 + float64(float64(r*t)/float64(n))
	}
	return math.Ldexp(t, int(k))
}

// mbLog is the natural logarithm, FMA-safe.
func mbLog(x float64) float64 {
	if x <= 0 {
		return -745
	}
	m, e := math.Frexp(x)
	if m < math.Sqrt2/2 {
		m *= 2
		e--
	}
	s := (m - 1) / (m + 1)
	s2 := float64(s * s)
	t := 0.0
	for n := 19; n >= 1; n -= 2 {
		t = 1/float64(n) + float64(s2*t)
	}
	return float64(float64(2*s)*t) + float64(float64(e)*mbLn2)
}

// mbSinCos is (sin θ, cos θ), FMA-safe, for any θ.
func mbSinCos(theta float64) (sin, cos float64) {
	a := wrapModF(theta, mbTwoPi)
	q := int(math.Floor(float64(a*(2/math.Pi)) + 0.5))
	r := a - float64(float64(q)*(math.Pi/2))
	r2 := float64(r * r)
	s, c := 0.0, 0.0
	for n := 17; n >= 3; n -= 2 {
		s = float64(1-float64(r2*s)) / float64((n-1)*n)
	}
	s = float64(r * float64(1-float64(r2*s)))
	for n := 16; n >= 2; n -= 2 {
		c = float64(1-float64(r2*c)) / float64((n-1)*n)
	}
	c = 1 - float64(r2*c)
	switch q & 3 {
	case 1:
		return c, -s
	case 2:
		return -s, -c
	case 3:
		return -c, s
	}
	return s, c
}
