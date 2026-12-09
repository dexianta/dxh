package pixel

import (
	"math"
	"sort"
	"strings"
)

// Painting /pixel primes: the frame's geometry (which numbers are placed, how many dots a
// number, where the centre sits) and the marks for each stage.

// prPitches are the stages, in dots a number: Ulam's doodle in digits, then beads on the
// path, then blocks, then one dot a number.
var prPitches = [...]float64{12, 4, 2, 1}

type prFrame struct {
	sp     *prSpiral
	n      int     // numbers placed: steps 1 … n
	g      float64 // growth in rings
	pitch  float64 // dots a number
	ox, oy int     // the dot of the centre number
	fresh  int     // steps (n − fresh, n] landed in the last few ticks
	hold   bool    // resting whole (or winding back): nothing landing
}

// prFit is the side of the square the spiral may fill, in dots.
func prFit(an spaceAnchor) float64 {
	return math.Max(24, math.Min(2*an.r, an.bottom-an.top)*0.96)
}

// prFullRing is the full spiral's half-side for a fit: one dot a number.
func prFullRing(fit float64) int {
	return min(220, max(8, int((fit-1)/2)))
}

// prMaxRing is the last ring that fits at a pitch (and, for the digits, the last whose
// numbers have at most two digits).
func prMaxRing(fit, pitch float64, start int) int {
	k := int((fit/pitch - 1) / 2)
	if pitch >= 8 {
		for k > 0 && (2*k+1)*(2*k+1)+start-1 > 99 {
			k--
		}
	}
	return k
}

// prPitchAt is the pitch at a growth of g rings: each stage holds until its last ring is
// one ring off, then eases to the next over that ring.
func prPitchAt(g, fit float64, start int) float64 {
	for i := 0; i < len(prPitches)-1; i++ {
		m := float64(prMaxRing(fit, prPitches[i], start))
		if g <= m-1 {
			return prPitches[i]
		}
		if g < m {
			t := smoothstep(0, 1, g-(m-1))
			return prPitches[i] + float64(t*(prPitches[i+1]-prPitches[i]))
		}
	}
	return 1
}

func (s *primesBio) frame(an spaceAnchor, st ambientState) prFrame {
	fit := prFit(an)
	rf := prFullRing(fit)
	s.rf = rf
	phase, loop := primesLoop(st)
	start := primesStart(loop)
	f := prFrame{sp: s.spiral(rf, start)}
	f.g = prGrowth(phase, rf)
	f.n = prPlaced(f.g)
	f.pitch = prPitchAt(f.g, fit, start)
	// Snap the centre so whole-pitch marks sit square in the braille cells: x odd, y ≡ 1 (mod 4).
	f.ox = 2*int(math.Floor(an.cx/2)) + 1
	f.oy = 4*int(math.Floor((an.top+an.bottom)/8)) + 1
	if phase < prGrowEnd {
		back := phase - float64(7*prRate(st))
		if back > 0 {
			f.fresh = f.n - prPlaced(prGrowth(back, rf))
		}
		f.fresh = max(f.fresh, 1)
	} else {
		f.hold = true
	}
	return f
}

// dot is where a grid point's mark is centred.
func (f *prFrame) dot(x, y int) (int, int) {
	return f.ox + roundInt(float64(float64(x)*f.pitch)), f.oy - roundInt(float64(float64(y)*f.pitch))
}

// prDigits is a 3×5 font, one row a string.
var prDigits = [10][5]string{
	{"###", "#.#", "#.#", "#.#", "###"},
	{".#.", "##.", ".#.", ".#.", "###"},
	{"###", "..#", "###", "#..", "###"},
	{"###", "..#", "###", "..#", "###"},
	{"#.#", "#.#", "###", "..#", "..#"},
	{"###", "#..", "###", "..#", "###"},
	{"###", "#..", "###", "#.#", "###"},
	{"###", "..#", "..#", "..#", "..#"},
	{"###", "#.#", "###", "#.#", "###"},
	{"###", "#.#", "###", "..#", "###"},
}

// prDrawDigits writes v (< 100) centred on (cx, cy).
func prDrawDigits(c *dotCanvas, cx, cy, v int, ink uint8) {
	var ds []int
	if v >= 10 {
		ds = []int{v / 10, v % 10}
	} else {
		ds = []int{v}
	}
	x0 := cx - (4*len(ds)-1)/2
	for i, d := range ds {
		for row, line := range prDigits[d] {
			for col, ch := range line {
				if ch == '#' {
					c.set(x0+4*i+col, cy-2+row, ink)
				}
			}
		}
	}
}

// look is a placed number's material and ink.
func (f *prFrame) look(fl uint8, x, y int) (pixelMat, uint8) {
	switch {
	case fl&prfPrime == 0:
		return matPrComposite, inkFar
	case fl&prfHot != 0:
		return matPrHot, inkHero
	case fl&prfWarm != 0:
		return matPrWarm, inkNear
	case fl&prfTwin != 0:
		return matPrTwin, inkNear
	}
	// Plain primes cool and dim towards the rim, a soft glow round the dense middle.
	ext := math.Max(4, f.g)
	d := float64(x*x+y*y) / float64(ext*ext)
	if d > 0.3+float64(0.45*hash01(x*7919+y*104729, 4231)) {
		return matPrimeFar, inkNear
	}
	return matPrime, inkNear
}

func drawPrimes(c *dotCanvas, f prFrame, st ambientState) {
	sp := f.sp
	p := f.pitch
	digits := p >= 8
	block := 1
	switch {
	case p >= 3.5:
		block = 3
	case p >= 1.75:
		block = 2
	}
	path := p >= 2.5
	shimmer := float64(st.drift*5) + float64(st.pos*0.08)

	// The path: a faint line from each number to the next.
	if path && !digits {
		c.use(matPrPath)
		px, py := f.dot(0, 0)
		for k := 2; k <= f.n; k++ {
			x, y := prCoord(k)
			qx, qy := f.dot(x, y)
			c.line(px, py, qx, qy, inkFar)
			px, py = qx, qy
		}
	}
	// The numbers.
	for k := 1; k <= f.n; k++ {
		x, y := prCoord(k)
		fl := sp.flags[sp.at(x, y)]
		px, py := f.dot(x, y)
		mat, ink := f.look(fl, x, y)
		if fl&prfPrime != 0 && fl&prfHot != 0 && f.sparkle(x, y, shimmer) {
			mat, ink = matPrGlint, inkLight
		}
		if age := f.n - k; age < f.fresh && !f.hold {
			mat, ink = matPrNew, inkHero
			if age*3 < f.fresh || age == 0 {
				ink = inkLight
			}
			if fl&prfPrime == 0 && age > 0 {
				mat, ink = f.look(fl, x, y)
			}
		}
		c.use(mat)
		switch {
		case digits:
			// Ulam's doodle: the number written out, a prime boxed.
			if fl&prfPrime == 0 {
				ink = max(ink, inkMid)
			} else {
				c.rect(px-6, py-4, px+4, py+6, inkMid)
				ink = max(ink, inkNear)
			}
			prDrawDigits(c, px-1, py+1, k+sp.start-1, ink)
		case fl&prfPrime == 0:
			switch {
			case path:
				c.set(px, py, max(ink, inkMid))
			case fl&prfSquare != 0 || ink > inkFar:
				c.set(px, py, ink)
			case fl&prfHot != 0:
				c.use(matPrGlow)
				c.set(px, py, inkFar)
			}
		default:
			for dy := 0; dy < block; dy++ {
				for dx := 0; dx < block; dx++ {
					c.set(px-1+dx, py-1+dy, ink)
				}
			}
		}
	}
	// The pen: a small halo round the number landing, where it's dark.
	if !f.hold && !digits {
		x, y := prCoord(f.n)
		px, py := f.dot(x, y)
		c.use(matPrNew)
		r := max(2, block+1)
		for _, d := range [][2]int{{-r, 0}, {r, 0}, {0, -r}, {0, r}} {
			if c.at(px+d[0], py+d[1]) == inkNone {
				c.set(px+d[0], py+d[1], inkMid)
			}
		}
	}
	if st.event > 0 {
		drawPrimesEnter(c, f, st)
	}
}

// sparkle says whether a prime on a rich diagonal is under one of the slow sparkles that
// drift outward along it, a few to a diagonal, while the scene runs.
func (f *prFrame) sparkle(x, y int, t float64) bool {
	sp := f.sp
	p := sp.at(x, y)
	for fam := 0; fam < 2; fam++ {
		id := sp.rayAt[fam][p]
		r := &sp.rays[id]
		if r.tier != prTierHot {
			continue
		}
		j := (x - r.x0) * r.dx
		const period = 23.0
		if wrapModF(float64(j)-t-float64(hash01(int(id), 991)*period), period) < 1.2 {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------------------
// Enter: a glint runs out along the densest diagonal in view.

type prGroup struct {
	rays          []int
	linear        bool
	cc            int
	placedN       int // the numbers placed when it was chosen
	score         float64
	primes, total int
}

// enterGroup picks the diagonal Enter traces with n numbers placed: the rays sharing one
// polynomial, ranked by their primes against expectation; seed varies the pick among the
// best three.
func (sp *prSpiral) enterGroup(n int, seed float64) *prGroup {
	last := n + sp.start - 1
	type key struct {
		lin bool
		cc  int
	}
	groups := map[key]*prGroup{}
	var keys []key
	ews := map[key]int{}
	for i := range sp.rays {
		r := &sp.rays[i]
		pl, pr, ew := 0, 0, 0
		for j := 0; j < r.n; j++ {
			v := r.value(j)
			if v > last {
				break
			}
			pl++
			if sp.sieve.prime(v) {
				pr++
			}
			if v&1 == 1 {
				lo := max(0, v-prDensityW)
				ew += sp.sieve.count(lo+2*prDensityW) - sp.sieve.count(lo)
			}
		}
		if pl < 3 || pr < 2 {
			continue
		}
		lin, cc := r.poly()
		k := key{lin, cc}
		g := groups[k]
		if g == nil {
			g = &prGroup{linear: lin, cc: cc, placedN: n}
			groups[k] = g
			keys = append(keys, k)
		}
		g.rays = append(g.rays, i)
		g.primes += pr
		g.total += pl
		ews[k] += ew
	}
	if len(keys) == 0 {
		return nil
	}
	var list []*prGroup
	for _, k := range keys {
		g := groups[k]
		g.score = float64(g.primes+2) * prDensityW / float64(ews[k]+2*prDensityW)
		list = append(list, g)
	}
	sort.SliceStable(list, func(a, b int) bool {
		if list[a].score != list[b].score {
			return list[a].score > list[b].score
		}
		if list[a].cc != list[b].cc {
			return list[a].cc < list[b].cc
		}
		return !list[a].linear && list[b].linear
	})
	// From 41 the hero is Euler's diagonal, every time; from 1, vary among the best three.
	pick := 0
	h := hash01(int(wrapModF(seed*7.31, 1<<20)), 7717)
	if sp.start != 1 {
		h = 0
	}
	switch {
	case h > 0.8 && len(list) > 2:
		pick = 2
	case h > 0.5 && len(list) > 1:
		pick = 1
	}
	return list[pick]
}

// readout names the diagonal Enter traces and its primes among the n numbers placed: "n² +
// n + 41 · 40 in a row" when its values from the polynomial's start are an unbroken run of
// primes, else "n² + n + 41 · 58 of 74 prime".
func (g *prGroup) readout(sp *prSpiral, n int) string {
	last := n + sp.start - 1
	var ms []int
	primes, total := 0, 0
	for _, i := range g.rays {
		r := &sp.rays[i]
		for j := 0; j < r.n && r.value(j) <= last; j++ {
			v := r.value(j)
			total++
			if sp.sieve.prime(v) {
				primes++
			}
			ms = append(ms, g.arg(v))
		}
	}
	sort.Ints(ms)
	run := 0
	for run < len(ms) && ms[run] == ms[0]+run && sp.sieve.prime(g.at(ms[run])) {
		run++
	}
	poly := sp.rays[g.rays[0]].polyText()
	tail := " · " + prComma(primes) + " of " + prComma(total) + " prime"
	if len(ms) > 0 && ms[0] <= 1 && (run >= 10 || run == total && run >= 3) {
		tail = " · " + prComma(run) + " in a row"
	}
	if len([]rune(poly+tail)) > 28 {
		poly = strings.ReplaceAll(poly, " ", "")
	}
	return poly + tail
}

// at is the group's polynomial at m; arg is the m ≥ 0 with at(m) = v.
func (g *prGroup) at(m int) int {
	if g.linear {
		return m*m + m + g.cc
	}
	return m*m + g.cc
}

func (g *prGroup) arg(v int) int {
	if g.linear {
		return (prIsqrt(4*(v-g.cc)+1) - 1) / 2
	}
	return prIsqrt(v - g.cc)
}

func drawPrimesEnter(c *dotCanvas, f prFrame, st ambientState) {
	sp := f.sp
	rf := sp.rf
	g := sp.enterGroup(prPlaced(prGrowth(prEventPhase(st), rf)), st.eventPos)
	if g == nil {
		return
	}
	last := f.n + sp.start - 1
	age := float64(st.eventAge())
	lmax := 0
	for _, i := range g.rays {
		lmax = max(lmax, sp.rays[i].n)
	}
	reach := float64(age/11) * float64(lmax+2)
	fade := age >= 14
	for _, i := range g.rays {
		r := &sp.rays[i]
		for j := 0; j < r.n; j++ {
			v := r.value(j)
			if v > last {
				break
			}
			jf := float64(j)
			if jf > reach {
				break
			}
			x, y := r.x0+j*r.dx, r.y0+j*r.dy
			px, py := f.dot(x, y)
			if sp.sieve.prime(v) {
				ink, mat := inkHero, matPrEnter
				if reach-jf < 2.5 && !fade {
					ink, mat = inkLight, matPrGlint
				}
				if fade {
					ink = inkNear
				}
				c.use(mat)
				c.set(px, py, ink)
				if f.pitch >= 1.75 {
					c.set(px-1, py, ink)
					c.set(px, py-1, ink)
					c.set(px-1, py-1, ink)
				}
			} else {
				c.use(matPrEnterLine)
				ink := inkMid
				if fade {
					ink = inkFar
				}
				c.set(px, py, ink)
			}
		}
	}
}
