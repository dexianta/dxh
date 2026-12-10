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
	n      int      // numbers placed: steps 1 … n
	g      float64  // growth in rings
	pitch  float64  // dots a number
	ox, oy int      // the dot of the centre number
	fresh  int      // steps (n − fresh, n] landed in the last few ticks
	hold   bool     // resting whole (or winding back): nothing landing
	enter  *prGroup // the diagonal Enter is tracing, if it is
	half   int      // half the side of the square the spiral fills now, in dots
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

// prPitchAt is the pitch at a growth of g rings: each stage holds until its last ring is a
// few rings off, then eases to the next over those rings (a sixth of the stage's rings, two
// for the doodle) — a slow camera pull-back even at a typing pace. The spiral grows more slowly
// than the pitch falls, so it never outgrows the view on the way.
func prPitchAt(g, fit float64, start int) float64 {
	for i := 0; i < len(prPitches)-1; i++ {
		m := float64(prMaxRing(fit, prPitches[i], start))
		e := math.Max(1, math.Max(math.Min(2, m-1), math.Floor(m/6)))
		if g <= m-e {
			return prPitches[i]
		}
		if g < m {
			t := smoothstep(0, 1, (g-(m-e))/e)
			// Ease the zoom (numbers per dot), not the pitch, so the pull-back feels even.
			a, b := 1/prPitches[i], 1/prPitches[i+1]
			return 1 / (a + float64(t*(b-a)))
		}
	}
	return 1
}

// prFramePitch is the pitch at a loop phase: growing, it pulls back stage by stage; winding
// back in, it stays at one dot a number — the view holds still while the spiral unwinds to
// the centre, and the doodle's scale returns with the next loop's first number.
func prFramePitch(phase, fit float64, rf, start int) float64 {
	if phase >= prHoldEnd {
		return 1
	}
	return prPitchAt(prGrowth(phase, rf), fit, start)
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
	f.pitch = prFramePitch(phase, fit, rf, start)
	f.half = int(float64(float64(prRing(f.n))*f.pitch)) + 2 + int(f.pitch*0.5)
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
	if st.event > 0 {
		f.enter = s.enterGroup(f.sp, st)
	}
	return f
}

// block is the side of a prime's mark, in dots: 3 on the beaded path, 2 at two dots a
// number, 1 at one.
func (f *prFrame) block() int {
	switch {
	case f.pitch >= 3.5:
		return 3
	case f.pitch >= 1.75:
		return 2
	}
	return 1
}

// boxed says whether the doodle's primes have room for their boxes (11 dots wide).
func (f *prFrame) boxed() bool { return f.pitch >= 11.5 }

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

// drawPrimesDust scatters faint, still specks round the spiral's square: the numbers that
// go on past the view, out of focus, cleared as the spiral grows over them (and a quiet
// texture for the blank cells of a narrow screen, where the spiral sits behind the prose).
func drawPrimesDust(c *dotCanvas, f prFrame) {
	w, h := float64(c.w), float64(c.h)
	for i := 0; i < int(float64(w*h)*0.004); i++ {
		x, y := int(float64(hash01(i, 8101)*w)), int(float64(hash01(i, 8102)*h))
		if absInt(x-f.ox) <= f.half && absInt(y-f.oy) <= f.half {
			continue
		}
		c.use(matPrPath)
		if hash01(i, 8103) < 0.22 {
			c.use(matPrimeFar)
		}
		c.set(x, y, inkFar)
	}
}

func drawPrimes(c *dotCanvas, f prFrame, st ambientState) {
	drawPrimesDust(c, f)
	sp := f.sp
	p := f.pitch
	digits := p >= 8
	block := f.block()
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
			// Ulam's doodle: the number written out, a prime boxed (the boxes go as the
			// view starts pulling back, before they'd touch; the digits follow).
			if fl&prfPrime == 0 {
				ink = max(ink, inkMid)
			} else {
				if f.boxed() {
					c.rect(px-6, py-4, px+4, py+6, inkMid)
				}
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
	// The pen: a small halo round the number landing, where it's dark (on the beaded path
	// the landing bead's own glow is enough).
	if !f.hold && !path {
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
	if f.enter != nil {
		drawPrimesEnter(c, f, f.enter, st)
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
// best three (and salt, the showing's mix of 7717, varies which way each Enter falls).
func (sp *prSpiral) enterGroup(n int, seed float64, salt uint32) *prGroup {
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
		if pl == 0 {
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
	var list []*prGroup
	for _, k := range keys {
		g := groups[k]
		if g.total < 3 || g.primes < 2 {
			continue // too short to call a diagonal
		}
		g.score = float64(g.primes+2) * prDensityW / float64(ews[k]+2*prDensityW)
		list = append(list, g)
	}
	if len(list) == 0 {
		return nil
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
	h := hash01(int(wrapModF(seed*7.31, 1<<20)), salt)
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

// emptyLine draws from (x0, y0) to (x1, y1) only through dots that are still dark, so it
// threads between the marks already there and never covers one.
func emptyLine(c *dotCanvas, x0, y0, x1, y1 int, ink uint8) {
	n := max(absInt(x1-x0), absInt(y1-y0))
	for i := 1; i < n; i++ {
		x := x0 + roundInt(float64(float64(i*(x1-x0))/float64(n)))
		y := y0 + roundInt(float64(float64(i*(y1-y0))/float64(n)))
		if c.at(x, y) == inkNone {
			c.set(x, y, ink)
		}
	}
}

// drawPrimesEnter is Enter: a rose glint runs out along the chosen diagonal from its inner
// end, lighting its primes as it passes (and a fine line along it where the numbers are
// spaced out), holds, and softens before the event ends — the same spiral, at the same
// size, one diagonal traced.
func drawPrimesEnter(c *dotCanvas, f prFrame, g *prGroup, st ambientState) {
	sp := f.sp
	last := f.n + sp.start - 1
	age := float64(st.eventAge())
	// The glint takes the same eleven ticks to run out whatever the length on show: it is
	// scaled by the ray's points placed when Enter fired.
	lmax, evLast := 0, g.placedN+sp.start-1
	for _, i := range g.rays {
		r := &sp.rays[i]
		j := 0
		for j < r.n && r.value(j) <= evLast {
			j++
		}
		lmax = max(lmax, j)
	}
	reach := float64(age/11) * float64(lmax+1)
	fade := age >= 14
	digits := f.pitch >= 8
	block := f.block()
	lineInk := uint8(inkMid)
	if fade {
		lineInk = inkFar
	}
	for _, i := range g.rays {
		r := &sp.rays[i]
		px, py := 0, 0
		for j := 0; j < r.n; j++ {
			v := r.value(j)
			jf := float64(j)
			if v > last || jf > reach {
				break
			}
			x, y := r.x0+j*r.dx, r.y0+j*r.dy
			qx, qy := f.dot(x, y)
			if j > 0 && f.pitch >= 2.5 {
				c.use(matPrEnterLine)
				emptyLine(c, px, py, qx, qy, lineInk)
			}
			px, py = qx, qy
			if !sp.sieve.prime(v) {
				if f.pitch < 2.5 {
					// Packed tight, the composites carry the line: a step brighter than
					// the thread drawn between spaced-out beads.
					c.use(matPrEnterLine)
					if k := lineInk + 1; c.at(qx, qy) <= k {
						c.set(qx, qy, k)
					}
				}
				continue
			}
			ink, mat := uint8(inkHero), matPrEnter
			if reach-jf < 2.5 && !fade {
				ink, mat = inkLight, matPrGlint
			}
			if fade {
				ink = inkNear
			}
			c.use(mat)
			if digits {
				if f.boxed() {
					c.rect(qx-6, qy-4, qx+4, qy+6, ink) // the box Ulam drew, re-inked
				} else {
					prDrawDigits(c, qx-1, qy+1, v, ink)
				}
				continue
			}
			for dy := 0; dy < block; dy++ {
				for dx := 0; dx < block; dx++ {
					c.set(qx-1+dx, qy-1+dy, ink)
				}
			}
		}
	}
}
