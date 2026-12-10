package pixel

import "math"

// The chromatin scene's model: one world, in nanometres, that holds every level at once. A
// metaphase chromosome (two sister chromatids joined at the centromere) is a bottle-brush of
// loops of 30 nm fibre round a protein scaffold; one of those loops — the anchor loop, on
// chromatid A just below the centromere — carries, near its tip, a stretch of fibre resolved
// into nucleosomes; and the linker DNA leaving one of them, N0, is the double helix the scene
// opens on. The camera flies through that world: a single level coordinate L (0 helix,
// 1 nucleosome, 2 beads on a string, 3 30 nm fibre, 4 loops, 5 chromosome) sets the zoom, the
// point looked at and the angle of view, and how compact the fibre near N0 is (it folds from
// beads on a string into the 30 nm fibre between L 2 and 3).
//
// World axes: x right, y up, z towards the viewer (before the camera turns). Chromatid A's
// scaffold runs up the y axis through the origin near the anchor; chromatid B stands to its
// right; the centromere is above. The level of detail drawn is chosen by size on screen.

// --- dimensions (nm, bp) ---------------------------------------------------------------------

const (
	chrAspect   = 1.15 // terminal dots are a little narrower than tall
	chrRise     = 0.34 // nm per base pair along B-DNA
	chrPerTurn  = 10.5 // base pairs per helical turn
	chrDNAR     = 1.0  // the double helix's radius (2 nm wide)
	chrMinor    = 127.0 / 180
	chrShR      = 4.18 // the nucleosomal superhelix's radius (to the DNA axis)
	chrShPitch  = 2.39 // and its pitch
	chrWrapBP   = 147  // base pairs wrapped round the octamer…
	chrWrapTurn = 1.65 // …in this many left-handed superhelical turns
	chrHalfWrap = 73   // either side of the dyad
	chrRepeat   = 230  // nucleosome repeat length: 147 wrapped + 83 linker
	chrLinkBP   = chrRepeat - 2*chrHalfWrap
	chrCoreR    = 3.3 // the histone octamer, drawn as a squat drum: radius…
	chrCoreH    = 2.55
	chrH1R      = 1.2 // the linker histone's globular domain

	chrFibreR    = 9.6  // nucleosome centres in the 30 nm fibre sit this far off its axis…
	chrFibreRise = 1.83 // …one every 1.83 nm along it (six per 11 nm)…
	chrTwist     = 0.23 // …each a half turn and this much round from the last (two-start)
	chrOpenRise  = 15.0 // beads on a string: rise per nucleosome
	chrOpenTilt  = 0.62 // their dyads lean this far up the chain (radians)
	chrOpenTwist = 0.6  // and the zigzag winds round the chain this much a bead
	chrChainN    = 96   // nucleosomes either side of N0 in the resolved stretch

	chrLoopR     = 330.0 // loops reach this far from the scaffold…
	chrLoopH     = 170.0 // …and open this wide (the anchor loop; others vary)
	chrLoopStep  = 26.0  // one loop every this far up the scaffold
	chrSisterSep = 600.0 // the two scaffolds, apart at the centromere
	chrCentroY   = 420.0 // the centromere, above the anchor
	chrArmP      = 1650.0
	chrArmQ      = 2650.0
)

// --- bases and strands (as /pixel dna numbers them) ------------------------------------

// Bases: complementary pairs differ in the low bit (A–T, G–C); pyrimidines have it set.
const (
	chrA = iota
	chrT
	chrG
	chrC
)

func chrPyrimidine(b int) bool { return b&1 == 1 }

// Strands: A and B, antiparallel.
const (
	chrTrA = iota
	chrTrB
)

// --- deterministic exp and log -----------------------------------------------------------

// chrExp is e^x, computed the same way everywhere (math.Exp uses assembly on some targets).
func chrExp(x float64) float64 {
	n := math.Floor(x/math.Ln2 + 0.5)
	r := x - float64(n*math.Ln2)
	// Taylor series of e^r for |r| ≤ ln2/2, then scaled by 2^n (exactly).
	sum, term := 1.0, 1.0
	for i := 1; i <= 14; i++ {
		term = float64(term*r) / float64(i)
		sum += term
	}
	for ; n > 0; n-- {
		sum *= 2
	}
	for ; n < 0; n++ {
		sum *= 0.5
	}
	return sum
}

// chrLn is the natural log of x > 0, computed the same way everywhere.
func chrLn(x float64) float64 {
	m, e := x, 0 // x = m·2^e, m in [0.5, 1) (halving and doubling are exact)
	for m >= 1 {
		m *= 0.5
		e++
	}
	for m < 0.5 {
		m *= 2
		e--
	}
	s := (m - 1) / (m + 1)
	s2 := float64(s * s)
	sum, term := 0.0, s
	for i := 1; i <= 41; i += 2 {
		sum += term / float64(i)
		term = float64(term * s2)
	}
	return float64(2*sum) + float64(float64(e)*math.Ln2)
}

// --- the clock ------------------------------------------------------------------------------

const (
	chrCycle    = 6200.0 // clock units for the whole flight out to the chromosome and back
	chrIdleRate = 10.0   // clock units per unit of idle drift (~31 min a round trip at rest)
	chrHold     = 0.03   // share of the cycle lingering at either end
	chrDwell    = 0.82   // how strongly the zoom lingers on each level (0 none, 1 stops)
	chrSpinT    = 260.0  // clock units per turn of the structure in view
	chrRockT    = 900.0  // clock units per rock of the loops and chromosome
)

// chrClock is the scene's clock: distance typed plus idle drift.
func chrClock(st ambientState) float64 {
	return st.pos + float64(st.drift*chrIdleRate) + chrStart(st.seed)
}

// chrLegs are the transitions' shares of the flight (helix→nucleosome, →beads, →30 nm fibre,
// →loops, →chromosome): longer where the zoom or the pan has further to go.
var chrLegs = [5]float64{2.2, 1.55, 1.85, 1.95, 1.1}

// chrLevelAt is the level in view at clock t: out from the helix (0) to the chromosome (5),
// then back in, lingering on each level on the way.
func chrLevelAt(t float64) float64 {
	u := wrapModF(t/chrCycle, 1)
	span := 0.5 - 2*chrHold
	var x float64 // 0…1 along the flight out
	switch {
	case u < chrHold:
		x = 0
	case u < 0.5-chrHold:
		x = (u - chrHold) / span
	case u < 0.5+chrHold:
		x = 1
	case u < 1-chrHold:
		x = 1 - (u-0.5-chrHold)/span
	}
	total := 0.0
	for _, w := range chrLegs {
		total += w
	}
	at := float64(x * total)
	for i, w := range chrLegs {
		if at <= w || i == len(chrLegs)-1 {
			f := clampF(at/w, 0, 1)
			return float64(i) + f - float64(chrDwell*math.Sin(2*math.Pi*f))/(2*math.Pi)
		}
		at -= w
	}
	return 5
}

// chrSpinRate is how fast everything turns at level L (1 is a turn every chrSpinT): it comes
// to rest at the nucleosome, which instead rocks gently at its best angle, and slows through
// the hand-over to the loops so they don't sweep across. extra speeds the turn at the
// chromosome a touch, so each cycle turns a whole number of times.
func chrSpinRate(L, extra float64) float64 {
	r := (1 - chrBump(0.55, 0.82, 1.32, 1.62, L)) * (1 - float64(0.85*chrBump(2.9, 3.15, 3.85, 4.1, L)))
	return r + float64(extra*chrSmooth(4.75, 4.97, L))
}

// chrSpinTab is the turn so far at each point of a cycle (radians), tabulated once, and the
// whole turns a cycle makes. It is built so the turn is a whole number of turns (0 mod 2π)
// wherever the nucleosome is held still — on the way out and on the way back.
const chrSpinN = 8192

type chrSpinTable struct {
	theta [chrSpinN + 1]float64
	turns float64
}

var chrSpinTab = chrBuildSpin()

func chrBuildSpin() chrSpinTable {
	// The integrals of the rate (in clock units) without and with the chromosome's extra.
	integrate := func(extra float64, upto float64) float64 {
		sum := 0.0
		du := 1.0 / chrSpinN
		prev := chrSpinRate(chrLevelAt(0), extra)
		for i := 1; i <= chrSpinN; i++ {
			u := float64(i) * du
			if u > upto+1e-12 {
				break
			}
			cur := chrSpinRate(chrLevelAt(float64(u*chrCycle)), extra)
			sum += float64(float64(0.5*(prev+cur)) * float64(du*chrCycle))
			prev = cur
		}
		return sum
	}
	// Where the nucleosome is held: the clock at level 1 on the way out.
	uHold := 0.0
	for i := 0; i <= chrSpinN; i++ {
		if chrLevelAt(float64(float64(i)/chrSpinN*chrCycle)) >= 1 {
			uHold = float64(i) / chrSpinN
			break
		}
	}
	k0 := 2 * math.Pi / chrSpinT
	iHold := integrate(0, uHold)
	m := math.Max(1, math.Round(float64(k0*iHold)/(2*math.Pi)))
	k := 2 * math.Pi * m / iHold // radians per unit of the integral: whole turns to the hold
	i0 := integrate(0, 1)
	i5 := integrate(1, 1) - i0
	turns := math.Ceil(float64(k*i0) / (2 * math.Pi))
	extra := (float64(2*math.Pi*turns)/k - i0) / i5
	var t chrSpinTable
	t.turns = turns
	du := 1.0 / chrSpinN
	prev := chrSpinRate(chrLevelAt(0), extra)
	for i := 1; i <= chrSpinN; i++ {
		cur := chrSpinRate(chrLevelAt(float64(float64(i)*du*chrCycle)), extra)
		t.theta[i] = t.theta[i-1] + float64(k*float64(float64(0.5*(prev+cur))*float64(du*chrCycle)))
		prev = cur
	}
	return t
}

// chrSpin is the turn of everything in view about its upright axis at clock t (radians,
// wrapped): a pure function of the clock, the same every cycle.
func chrSpin(t float64) float64 {
	n := math.Floor(t / chrCycle)
	u := wrapModF(t/chrCycle, 1)
	x := float64(u * chrSpinN)
	i := min(int(x), chrSpinN-1)
	th := lerpF(chrSpinTab.theta[i], chrSpinTab.theta[i+1], x-float64(i))
	return 2 * math.Pi * wrapModF(float64(n*chrSpinTab.turns)+th/(2*math.Pi), 1)
}

// --- the frame on screen --------------------------------------------------------------------

// chrBox is where the scene stands: the open area beside the chat (or the whole chat area on a
// narrow screen, or the whole canvas in the gallery).
type chrBox struct {
	cx, cy, bw, bh, top, bottom float64
	k                           [6]float64 // dots per nm framing each level
}

func chrBoxOf(c *dotCanvas, an spaceAnchor) chrBox {
	w := float64(c.w)
	top, bottom := an.chatTop, math.Min(an.chatBottom, float64(c.h))
	cx, bw := w/2, w
	if openH := an.bottom - an.top; an.r >= 30 && openH >= 40 && an.cx > w*0.55 {
		cx, bw, top, bottom = an.cx, 2*an.r, an.top, math.Min(an.bottom, float64(c.h))
	}
	bh := math.Max(bottom-top, 24)
	b := chrBox{cx: cx, cy: (top + bottom) / 2, bw: bw, bh: bh, top: top, bottom: bottom}
	// The helix as /pixel dna frames it: about two turns standing in the height, at most
	// ~40% of the width wide.
	d := math.Min(0.42*bw/chrAspect, bh/math.Cos(0.21)/(2*chrPerTurn*chrRise/(2*chrDNAR)))
	b.k[0] = math.Max(d, 12) / (2 * chrDNAR)
	// The rest: each level's hero extent (width, height in nm) fits the box.
	ext := [6][2]float64{{}, {15, 16}, {46, 105}, {58, 150}, {1000, 1250}, {2500, 5150}}
	for i := 1; i < 6; i++ {
		k := math.Min(bw/chrAspect/ext[i][0], bh/ext[i][1])
		b.k[i] = math.Min(k, b.k[i-1]*0.8)
	}
	return b
}

// zoom is the dots per nm at level L: steady in log scale between the levels' framings.
func (b chrBox) zoom(L float64) float64 {
	i := int(math.Floor(L))
	if i >= 5 {
		return b.k[5]
	}
	if i < 0 {
		return b.k[0]
	}
	f := L - float64(i)
	return float64(b.k[i] * chrExp(float64(f*chrLn(b.k[i+1]/b.k[i]))))
}

// --- the camera -----------------------------------------------------------------------------

// chrCam maps world points (nm) to dots: rot turns the world into the view (x right, y up,
// z towards the viewer), centred on the target, k dots per nm.
type chrCam struct {
	rot    cmat3
	t      cv3
	k      float64
	cx, cy float64
}

// cam projects a camera-space point (nm, relative to the target, already turned) to dots and
// depth (dots, nearer is larger).
func (c *chrCam) screen(d cv3) (x, y, z float64) {
	return c.cx + float64(d.x*c.k*chrAspect), c.cy - float64(d.y*c.k), float64(d.z * c.k)
}

// view turns a world point into camera space (nm).
func (c *chrCam) view(p cv3) cv3 { return c.rot.apply(p.sub(c.t)) }

func (c *chrCam) proj(p cv3) (x, y, z float64) { return c.screen(c.view(p)) }

// chrViews are the levels' camera angles: yaw, pitch (top towards the viewer), roll (negative
// leans the top right). Level 0's is built round the linker instead.
var chrViews = [6][3]float64{
	{},
	{0, 0.34, -0.10},
	{0, 0.28, -0.12},
	{0, 0.22, -0.14},
	{0, 0.16, -0.08},
	{0, 0.08, -0.03},
}

// --- nucleosomes ----------------------------------------------------------------------------

// chrNuc is one nucleosome: its centre, dyad axis d (from the centre to the middle of the
// wrapped DNA), superhelical axis a (the disc's normal) and e = a × d.
type chrNuc struct {
	c, d, e, a cv3
	m          float64 // how compacted (0 beads on a string, 1 30 nm fibre)
	rim        float64 // extra radius for the DNA when drawn small (see chrSmall)
}

// chrPsi is the angle round the superhelix at base pair s from the dyad: the 147 pairs, end
// to end, make 1.65 turns.
func chrPsi(s float64) float64 { return float64(2*math.Pi*chrWrapTurn*s) / (chrWrapBP - 1) }

// wrap is the wrapped DNA's axis at base pair s from the dyad (−73…73): a left-handed
// superhelix (it climbs against a as it turns from d towards e). Returns the point, the unit
// tangent (towards increasing s) and the unit outward normal.
func (n *chrNuc) wrap(s float64) (p, t, nrm cv3) {
	ps := chrPsi(s)
	sn, cs := math.Sin(ps), math.Cos(ps)
	nrm = n.d.mul(cs).madd(n.e, sn)
	p = n.c.madd(nrm, chrShR+n.rim).madd(n.a, -float64(chrShPitch*ps)/(2*math.Pi))
	t = n.d.mul(-float64((chrShR+n.rim)*sn)).madd(n.e, float64((chrShR+n.rim)*cs)).madd(n.a, -chrShPitch/(2*math.Pi)).norm()
	return p, t, nrm
}

// --- linkers --------------------------------------------------------------------------------

const chrLinkN = 32

// chrLinker is the linker DNA from one nucleosome's exit to the next one's entry, resampled
// evenly along its length: points, tangents and a normal carried smoothly along (twisted to
// meet the next nucleosome's).
type chrLinker struct {
	p, t, n [chrLinkN + 1]cv3
	length  float64
}

func chrHermite(p0, m0, p1, m1 cv3, u float64) (p, d cv3) {
	u2 := float64(u * u)
	u3 := float64(u2 * u)
	u23 := float64(3 * u2)
	h00 := 2*u3 - u23 + 1
	h10 := u3 - 2*u2 + u
	h01 := u23 - 2*u3
	h11 := u3 - u2
	p = p0.mul(h00).madd(m0, h10).madd(p1, h01).madd(m1, h11)
	u6 := float64(6 * u)
	d00 := float64(2*u23) - u6
	d10 := u23 - 4*u + 1
	d01 := u6 - float64(2*u23)
	d11 := u23 - 2*u
	d = p0.mul(d00).madd(m0, d10).madd(p1, d01).madd(m1, d11)
	return p, d
}

func newChrLinker(a, b *chrNuc) *chrLinker {
	p0, t0, n0 := a.wrap(chrHalfWrap)
	p1, t1, n1 := b.wrap(-chrHalfWrap)
	span := p1.sub(p0).length()
	m := math.Max(span*1.05, 4)
	m0, m1 := t0.mul(m), t1.mul(m)
	// A fine table along the curve, then resampled evenly by length.
	const fine = 48
	var fp [fine + 1]cv3
	var fl [fine + 1]float64
	for i := 0; i <= fine; i++ {
		fp[i], _ = chrHermite(p0, m0, p1, m1, float64(i)/fine)
		if i > 0 {
			fl[i] = fl[i-1] + fp[i].sub(fp[i-1]).length()
		}
	}
	l := &chrLinker{length: fl[fine]}
	j := 0
	for i := 0; i <= chrLinkN; i++ {
		want := float64(l.length*float64(i)) / chrLinkN
		for j < fine-1 && fl[j+1] < want {
			j++
		}
		f := 0.0
		if seg := fl[j+1] - fl[j]; seg > 0 {
			f = (want - fl[j]) / seg
		}
		u := (float64(j) + f) / fine
		var d cv3
		l.p[i], d = chrHermite(p0, m0, p1, m1, u)
		l.t[i] = d.norm()
	}
	l.t[0], l.t[chrLinkN] = t0, t1
	// Carry the exit's normal along, then spread the twist needed to meet the entry's.
	l.n[0] = n0
	for i := 1; i <= chrLinkN; i++ {
		v := l.n[i-1]
		l.n[i] = v.madd(l.t[i], -v.dot(l.t[i])).norm()
	}
	end := l.n[chrLinkN]
	want := n1.madd(t1, -n1.dot(t1)).norm()
	twist := math.Atan2(end.cross(want).dot(t1), end.dot(want))
	for i := 1; i <= chrLinkN; i++ {
		ang := float64(twist*float64(i)) / chrLinkN
		v, t := l.n[i], l.t[i]
		l.n[i] = v.mul(math.Cos(ang)).madd(t.cross(v), math.Sin(ang)).norm()
	}
	return l
}

// at is the linker's axis a share f (0…1) of the way along.
func (l *chrLinker) at(f float64) (p, t, n cv3) {
	x := clampF(f, 0, 1) * chrLinkN
	i := int(math.Floor(x))
	if i >= chrLinkN {
		i = chrLinkN - 1
	}
	g := x - float64(i)
	p = lerp3(l.p[i], l.p[i+1], g)
	t = lerp3(l.t[i], l.t[i+1], g).norm()
	n = lerp3(l.n[i], l.n[i+1], g)
	n = n.madd(t, -n.dot(t)).norm()
	return p, t, n
}

// --- the chain of nucleosomes near N0 ---------------------------------------------------------

// chrChain is the resolved stretch: nucleosomes j = −chrChainN…chrChainN (N0 in the middle),
// placed between beads on a string and the 30 nm fibre by the level, and the linkers between
// them (built when first needed).
type chrChain struct {
	nuc  [2*chrChainN + 1]chrNuc
	link [2 * chrChainN]*chrLinker
	pool [2 * chrChainN]chrLinker
}

func (ch *chrChain) n(j int) *chrNuc { return &ch.nuc[j+chrChainN] }

// linker is the linker from nucleosome j to j+1.
func (ch *chrChain) linker(j int) *chrLinker {
	i := j + chrChainN
	if ch.link[i] == nil {
		ch.pool[i] = *newChrLinker(ch.n(j), ch.n(j+1))
		ch.link[i] = &ch.pool[i]
	}
	return ch.link[i]
}

// axis is the DNA's axis at global base pair b (N0's dyad is b = 0; nucleosome j's at 200·j):
// point, unit tangent (towards increasing b) and unit normal.
func (ch *chrChain) axis(b float64) (p, t, n cv3) {
	j := int(math.Floor(b/chrRepeat + 0.5))
	s := b - float64(j*chrRepeat)
	switch {
	case s > chrHalfWrap && j < chrChainN:
		return ch.linker(j).at((s - chrHalfWrap) / chrLinkBP)
	case s < -chrHalfWrap && j > -chrChainN:
		return ch.linker(j - 1).at((s + chrRepeat - chrHalfWrap) / chrLinkBP)
	}
	return ch.n(j).wrap(clampF(s, -chrHalfWrap, chrHalfWrap))
}

// The anchor: the loop carrying the resolved stretch runs straight up through its tip, which
// sits chrLoopR out from chromatid A's scaffold, to the left (away from the sister). The
// stretch's own frame there: ex across (the loop plane's normal), up the fibre, ez = ex × up.
var (
	chrTip   = cv3{-chrLoopR, 0, 0}
	chrTipEx = cv3{0, 0, -1}
	chrTipUp = cv3{0, 1, 0}
	chrTipEz = chrTipEx.cross(chrTipUp)
)

// chrMol maps the stretch's own coordinates (x across, y up the chain, z) into the world.
func chrMol(x, y, z float64) cv3 {
	return chrTip.madd(chrTipEx, x).madd(chrTipUp, y).madd(chrTipEz, z)
}

// chrCompaction is how far nucleosome j has folded into the fibre at level L: from N0
// outwards between L 2 and 3.
func chrCompaction(L float64, j int) float64 {
	return chrSmooth(0, 1, float64((L-2)*1.45)-float64(0.0075*float64(absInt(j))))
}

// build places the chain for level L, with the DNA rim widened by rim (nm) for small drawing.
func (ch *chrChain) build(L, rim float64) {
	for i := range ch.link {
		ch.link[i] = nil
	}
	for j := -chrChainN; j <= chrChainN; j++ {
		m := chrCompaction(L, j)
		// The zigzag's twist tightens as it folds, both shapes sharing it at every moment, so
		// each nucleosome moves straight in towards the fibre's axis, never through it.
		tw := lerpF(chrOpenTwist, chrTwist, m)
		open := chrOpenNucTw(j, tw)
		if m <= 0 {
			*ch.n(j) = open
			continue
		}
		fib := chrFibreNucTw(j, tw)
		if m >= 1 {
			*ch.n(j) = fib
			continue
		}
		d := lerp3(open.d, fib.d, m).norm()
		a := lerp3(open.a, fib.a, m)
		a = a.madd(d, -a.dot(d)).norm()
		*ch.n(j) = chrNuc{c: lerp3(open.c, fib.c, m), d: d, a: a, e: a.cross(d), m: m}
	}
	for i := range ch.nuc {
		ch.nuc[i].rim = rim
	}
}

// chrOpenNuc is nucleosome j on the open chain: a zigzag, consecutive nucleosomes on
// opposite sides with their dyads pointing in and up the chain, the zigzag slowly twisting.
func chrOpenNuc(j int) chrNuc { return chrOpenNucTw(j, chrOpenTwist) }

func chrOpenNucTw(j int, twist float64) chrNuc {
	ang := float64(float64(j) * (math.Pi + twist))
	rot := cRotY(ang)
	// N0's tilt about its dyad varies a little from bead to bead, so they show different faces.
	beta := float64(0.55 * (hash01(j, 4611) - 0.5))
	d0 := cv3{math.Cos(chrOpenTilt), math.Sin(chrOpenTilt), 0}
	a0 := cv3{0, 0, 1}
	e0 := a0.cross(d0)
	a0 = a0.mul(math.Cos(beta)).madd(e0, math.Sin(beta))
	c := rot.apply(cv3{-chrFibreR, 0, 0})
	c.y = float64(float64(j) * chrOpenRise)
	d, a := rot.apply(d0), rot.apply(a0)
	return chrMolNuc(c, d, a, 0)
}

// chrMolNuc turns a nucleosome placed in the stretch's own coordinates into the world.
func chrMolNuc(c, d, a cv3, m float64) chrNuc {
	wc := chrMol(c.x, c.y, c.z)
	wd := chrTipEx.mul(d.x).madd(chrTipUp, d.y).madd(chrTipEz, d.z)
	wa := chrTipEx.mul(a.x).madd(chrTipUp, a.y).madd(chrTipEz, a.z)
	return chrNuc{c: wc, d: wd, a: wa, e: wa.cross(wd), m: m}
}

// chrFibreNuc is nucleosome j in the 30 nm fibre: a two-start zigzag along the anchor loop's
// axis — consecutive nucleosomes across the axis from each other, every other one stacked
// face to face in two columns that wind round it, dyads pointing in.
func chrFibreNuc(j int) chrNuc { return chrFibreNucTw(j, chrTwist) }

func chrFibreNucTw(j int, twist float64) chrNuc {
	q, t, nf, bf := chrAnchorAxis(float64(float64(j) * chrFibreRise))
	// N0 sits across the loop plane (−bf), as on the open chain.
	ph := -math.Pi/2 + float64(float64(j)*(math.Pi+twist))
	rad := nf.mul(math.Cos(ph)).madd(bf, math.Sin(ph))
	tan := nf.mul(-math.Sin(ph)).madd(bf, math.Cos(ph))
	c := q.madd(rad, chrFibreR)
	d := rad.mul(-1)
	a := t.mul(chrFibreRise).madd(tan, float64(chrFibreR*chrTwist)).norm()
	a = a.madd(d, -a.dot(d)).norm()
	return chrNuc{c: c, d: d, a: a, e: a.cross(d), m: 1}
}

// --- loops ------------------------------------------------------------------------------------

// chrLoop is one loop of fibre leaving the scaffold at base, reaching out along er to radius r
// and coming back, its two arms opened along op (all before the chromatid's spin).
type chrLoop struct {
	base   cv3
	alpha  float64 // its direction round the scaffold
	r, h   float64
	open   float64 // the angle its arms open at (0: up and down the scaffold)
	y      float64 // height up the chromatid (for its band)
	tier   float64 // loops with a low tier show first, while the scaffold is still open
	anchor bool
}

// chrLoopPoint is a point τ (0…1) along a loop whose direction round the scaffold is alpha:
// out along er, back, the arms parted along op.
func chrLoopPoint(base cv3, alpha, r, h, open, tau float64) cv3 {
	return chrLoopFrame(alpha, open).at(base, r, h, tau)
}

// chrLoopDirs are a loop's two directions: out (er) and the way its arms part (op).
type chrLoopDirs struct{ er, op cv3 }

func chrLoopFrame(alpha, open float64) chrLoopDirs {
	sa, ca := math.Sin(alpha), math.Cos(alpha)
	er := cv3{ca, 0, sa}
	et := cv3{-sa, 0, ca}
	return chrLoopDirs{er: er, op: cv3{0, -1, 0}.mul(math.Cos(open)).madd(et, math.Sin(open))}
}

func (f chrLoopDirs) at(base cv3, r, h, tau float64) cv3 {
	s, c := math.Sin(math.Pi*tau), math.Cos(math.Pi*tau)
	reach := float64(s * s) // a round loop, tangent to the scaffold where it leaves
	return base.madd(f.er, float64(r*reach)).madd(f.op, float64(h*float64(2*s*c)))
}

// The anchor loop's axis by length from its tip, tabulated once.
const chrAnchorN = 256

var chrAnchorTab = chrBuildAnchorTab()

type chrAnchorTable struct {
	p     [chrAnchorN + 1]cv3
	l     [chrAnchorN + 1]float64 // length from the tip (signed: up the fibre is positive)
	total float64
}

func chrBuildAnchorTab() chrAnchorTable {
	var t chrAnchorTable
	// τ from 0 to 1 runs out and back; the tip is τ = 0.5. The fibre runs up through the tip
	// (−op·cos at τ = 0.5 points up), so length grows with τ.
	for i := 0; i <= chrAnchorN; i++ {
		tau := float64(i) / chrAnchorN
		t.p[i] = chrLoopPoint(cv3{}, math.Pi, chrLoopR, chrLoopH, 0, tau)
		if i > 0 {
			t.l[i] = t.l[i-1] + t.p[i].sub(t.p[i-1]).length()
		}
	}
	mid := t.l[chrAnchorN/2]
	t.total = t.l[chrAnchorN]
	for i := range t.l {
		t.l[i] -= mid
	}
	return t
}

// chrAnchorAxis is the anchor loop's axis at length sig from its tip (before spin): the point,
// the unit tangent (up through the tip), and a frame round it — nf in the loop's plane, bf its
// normal (the stretch's ex).
func chrAnchorAxis(sig float64) (q, t, nf, bf cv3) {
	tab := &chrAnchorTab
	lo, hi := 0, chrAnchorN
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if tab.l[mid] <= sig {
			lo = mid
		} else {
			hi = mid
		}
	}
	f := clampF((sig-tab.l[lo])/math.Max(tab.l[hi]-tab.l[lo], 1e-9), 0, 1)
	q = lerp3(tab.p[lo], tab.p[hi], f)
	t = tab.p[hi].sub(tab.p[lo]).norm()
	bf = chrTipEx
	nf = bf.cross(t)
	return q, t, nf, bf
}

// --- the chromosome ------------------------------------------------------------------------

// chrArmX is how far a chromatid's scaffold has splayed out sideways at height y (the arms
// part a little away from the centromere; near it they run straight).
func chrArmX(y float64) float64 {
	d := y - chrCentroY
	if d > 0 {
		d = math.Max(0, d-450)
		return float64(0.00024 * float64(d*d))
	}
	d = math.Max(0, -d-450)
	return float64(0.0001 * float64(d*d))
}

// chrRadius is a chromatid's half-width at height y: pinched at the centromere (the primary
// constriction), rounded off at the telomeres; 0 beyond its ends.
func chrRadius(y float64) float64 {
	top, bot := chrCentroY+chrArmP, chrCentroY-chrArmQ
	if y >= top || y <= bot {
		return 0
	}
	dc := (y - chrCentroY) / 230
	pinch := 1 - float64(0.5*chrExp(-float64(dc*dc)))
	e := math.Min(top-y, y-bot) / 300
	cap := 1.0
	if e < 1 {
		cap = math.Sqrt(float64(e * (2 - e)))
	}
	return float64(chrLoopR * pinch * cap)
}

// chrScaffoldAt is chromatid side's scaffold at height y (side −1 is A, +1 is B).
func chrScaffoldAt(side int, y float64) cv3 {
	if side < 0 {
		return cv3{-chrArmX(y), y, 0}
	}
	return cv3{chrSisterSep + chrArmX(y), y, 0}
}

// chrLoops lists chromatid A's loops (B's are its mirror image), bottom to top, one every
// chrLoopStep, each turned a golden angle from the last.
var chrLoopsA = chrBuildLoops()

func chrBuildLoops() []chrLoop {
	bot, top := chrCentroY-chrArmQ+40, chrCentroY+chrArmP-40
	i0, i1 := int(math.Ceil(bot/chrLoopStep)), int(math.Floor(top/chrLoopStep))
	out := make([]chrLoop, 0, i1-i0+1)
	for i := i0; i <= i1; i++ {
		y := float64(float64(i) * chrLoopStep) // the anchor loop (i = 0) leaves at y = 0
		r := chrRadius(y)
		if r <= 20 {
			continue
		}
		l := chrLoop{
			base:  chrScaffoldAt(-1, y),
			alpha: wrapModF(float64(float64(i)*2.39996)+float64(0.4*hash01(i, 4621)), 2*math.Pi),
			r:     float64(r * (0.86 + float64(0.22*hash01(i, 4622)))),
			h:     90 + float64(80*hash01(i, 4623)),
			open:  float64(2.4 * (hash01(i, 4624) - 0.5)),
			y:     y,
			tier:  hash01(i, 4625),
		}
		if i == 0 {
			l = chrLoop{base: chrScaffoldAt(-1, 0), alpha: math.Pi, r: chrLoopR, h: chrLoopH, y: 0, anchor: true}
		}
		out = append(out, l)
	}
	return out
}

// chrBand is the Giemsa band at height y up a chromatid: 1 dark (AT-rich, gene-poor), 0 pale,
// with soft edges — the same pattern on both sisters.
func chrBand(y float64) float64 {
	u := (y - (chrCentroY - chrArmQ)) / (chrArmP + chrArmQ)
	v := chrNoise(float64(u*23), 4631)
	w := chrNoise(float64(u*61), 4632)
	return chrSmooth(0.5, 0.62, float64(0.75*v)+float64(0.25*w))
}
