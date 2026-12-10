package pixel

import "math"

// Doodles: at a varied seed every other drawing is made up on the spot, from the seed and its
// number in the showing: a scribble through scattered points, a spiky star, a random walk that
// finds its way home, or a tangle of loops. Any closed path is a sum of circles, a chaotic one
// as much as a picture, and a doodle's corners and crossings show the series at work (ripples
// at every corner, loops that need many circles) as well as a drawing does. The classic scene
// (seed 0) draws only the five pictures.

const (
	fourierScribble = iota
	fourierStar
	fourierWalk
	fourierTangle
	fourierDoodleKinds
)

// fourierDoodleNames are the doodles' names in the readout.
var fourierDoodleNames = [fourierDoodleKinds]string{"random scribble", "spiky star", "random walk", "random tangle"}

// fourierDoodle is doodle number k of a showing with this seed, analysed and ready to trace.
func fourierDoodle(seed uint32, k int) *fourierShape {
	base := varyBase(seed)
	u := func(salt uint32, i int) float64 { return hash01(i+k*977, salt^base) } // [0, 1)
	kind := varyPick(seed, 0x6E10, k, fourierDoodleKinds)
	d := fourierDesign{name: fourierDoodleNames[kind]}
	switch kind {
	case fourierScribble: // a polyline through scattered points, some corners sharp, some swept
		n := 7 + int(float64(u(0x6E11, 0)*7))
		d.idle = 48
		for i := range n {
			p := fourierPt{x: float64(100 * u(0x6E12, i)), y: float64(100 * u(0x6E13, i)), corner: u(0x6E14, i) < 0.55}
			d.pts = append(d.pts, p)
		}
	case fourierStar: // spikes of uneven length round an uneven waist
		n := 5 + int(float64(u(0x6E21, 0)*8))
		d.idle = 44
		turn := float64(2 * math.Pi * u(0x6E22, 0))
		for j := range 2 * n {
			th := turn + float64(math.Pi*float64(j)/float64(n)) + float64(0.25*(u(0x6E23, j)-0.5))
			rho := 12 + float64(18*u(0x6E24, j)) // the waist
			if j%2 == 0 {
				rho = 34 + float64(16*u(0x6E25, j)) // a tip
			}
			d.pts = append(d.pts, fourierPt{x: 50 + float64(rho*math.Cos(th)), y: 50 + float64(rho*math.Sin(th)), corner: j%2 == 0 || u(0x6E26, j) < 0.3})
		}
	case fourierWalk: // a wandering path, bent back at the end to close where it began
		n := 40 + int(float64(u(0x6E31, 0)*30))
		d.idle = 64
		x, y, a := 0.0, 0.0, float64(2*math.Pi*u(0x6E32, 0))
		xs, ys := make([]float64, n), make([]float64, n)
		for i := range n {
			xs[i], ys[i] = x, y
			a += float64(1.7 * (u(0x6E33, i) - 0.5))
			step := 3 + float64(6*u(0x6E34, i))
			x += float64(step * math.Cos(a))
			y += float64(step * math.Sin(a))
		}
		for i := range n { // spread the gap home over the whole walk
			f := float64(i) / float64(n)
			d.pts = append(d.pts, fourierPt{x: xs[i] - float64(x*f), y: ys[i] - float64(y*f), corner: u(0x6E35, i) < 0.15})
		}
	default: // a few circles of their own, turning at odd rates, whose sum loops and crosses
		m := 3 + int(float64(u(0x6E41, 0)*3))
		d.idle = 28
		type circle struct{ k, amp, phase float64 }
		cs := make([]circle, m)
		for j := range cs {
			k := 1 + int(float64(u(0x6E42, j)*8))
			if u(0x6E43, j) < 0.5 {
				k = -k
			}
			cs[j] = circle{k: float64(k), amp: float64((0.5 + u(0x6E44, j)) / math.Pow(math.Abs(float64(k)), 0.7)), phase: float64(2 * math.Pi * u(0x6E45, j))}
		}
		const samples = 96
		for i := range samples {
			t := float64(2*math.Pi*float64(i)) / samples
			x, y := 0.0, 0.0
			for _, c := range cs {
				ang := float64(c.k*t) + c.phase
				x += float64(c.amp * math.Cos(ang))
				y += float64(c.amp * math.Sin(ang))
			}
			d.pts = append(d.pts, fourierPt{x: x, y: y})
		}
	}
	sh := fourierAnalyse(d)
	return &sh
}
