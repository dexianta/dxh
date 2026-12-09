package pixel

import "math"

// The dna scene's model: the sequence, the replication cycle (where the two forks are, which
// new nucleotides exist yet), and the UV lesions and their repair. Everything is in base-pair
// coordinates along the molecule; bio_dna_draw.go turns it into dots.

const (
	dnaBP       = 32          // base pairs in view
	dnaOrigin   = dnaBP / 2   // the origin of replication: between pairs 15 and 16
	dnaPerTurn  = 10.5        // base pairs per helical turn (B-DNA)
	dnaRadius   = 2.94        // the helix radius in base-pair rises: 10 Å over 3.4 Å
	dnaMinor    = 127.0 / 180 // the backbones' offset round the axis across the minor groove, in π
	dnaSep      = 1.6         // the daughter duplexes' axes sit this many radii either side
	dnaPartSep  = 1.3         // …and drift this much further apart once the copy is done
	dnaOpen     = 5.0         // base pairs behind a fork over which the daughters swing apart
	dnaLead     = 2.0         // base pairs the leading-strand polymerase trails its fork by
	dnaFrag     = 5           // an Okazaki fragment, in base pairs (stylised: really 100–200 nt)
	dnaPrime    = 2.0         // template a fork exposes before primase lays the next primer
	dnaLagSpeed = 1.6         // the lagging polymerase outpaces the fork, then waits for a primer
	dnaSealGap  = 1.2         // fork travel between a fragment's last nucleotide and its nick sealing
	dnaReach    = dnaOrigin + 11.0

	dnaIdleRate = 10.0   // clock per unit of idle drift
	dnaCycle    = 540.0  // clock per replication cycle
	dnaStart    = 0.30   // a fresh clock opens with the forks under way
	dnaSpin     = 0.0045 // turns of the helix per unit of clock
	dnaFire     = 0.05   // cycle phase: the forks set off from the origin…
	dnaForkEnd  = 0.74   // …and have run out of the view
	dnaPartFrom = 0.78   // the two daughters drift apart…
	dnaPartTo   = 0.97   // …and are gone
	dnaInFrom   = 0.78   // a fresh parent slides in
	dnaSlide    = 4.0    // …from this many base pairs up the axis
)

// Bases: complementary pairs differ in the low bit (A–T, G–C), pyrimidines have it set.
const (
	dnaA = iota
	dnaT
	dnaG
	dnaC
)

func dnaComp(b int) int         { return b ^ 1 }
func dnaPyrimidine(b int) bool  { return b&1 == 1 }
func dnaLetter(b int) byte      { return "ATGC"[b] }
func dnaBaseMat(b int) pixelMat { return [4]pixelMat{matDNAA, matDNAT, matDNAG, matDNAC}[b] }

// dnaBase is strand A's base at pair i of molecule k (any i: the chromosome runs on past the
// view). The few pairs round the origin are AT-rich, as real origins are: A–T pairs, held by two
// hydrogen bonds rather than three, melt more easily.
func dnaBase(k, i int) int {
	n := i*7919 + k*104729
	at := 0.5
	if math.Abs(float64(i)+0.5-dnaOrigin) < 4 {
		at = 0.85
	}
	if hash01(n, 4401) < at {
		return dnaA + int(hash01(n, 4402)*2)
	}
	return dnaG + int(hash01(n, 4403)*2)
}

// Strands (tracks): the parent's two strands A and B, and the new strands A2 (made on A,
// so A2 is in daughter "arm A") and B2 (made on B). A and B2 run 5'→3' with increasing i.
const (
	dnaTrA = iota
	dnaTrB
	dnaTrA2
	dnaTrB2
)

// dnaTrackBase is the base a strand carries at pair i.
func dnaTrackBase(k, tr, i int) int {
	b := dnaBase(k, i)
	if tr == dnaTrB || tr == dnaTrA2 {
		return dnaComp(b)
	}
	return b
}

// dnaPartner is the strand a strand pairs with at a replicated pair.
func dnaPartner(tr int) int { return [4]int{dnaTrA2, dnaTrB2, dnaTrA, dnaTrB}[tr] }

// dnaPlus reports a strand running 5'→3' towards increasing i.
func dnaPlus(tr int) bool { return tr == dnaTrA || tr == dnaTrB2 }

// dnaMol is one molecule on screen at one moment of its cycle.
type dnaMol struct {
	k     int     // which molecule (one per cycle)
	e     float64 // each fork's distance from the origin, base pairs
	sep   float64 // the daughters' axis offset when fully apart, radii
	vis   float64 // 0..1 (dissolving in or out)
	shift float64 // slide along the axis, base pairs
	enz   float64 // the replication enzymes' visibility
}

// dnaPhase splits the cycle clock into the molecule number and how far through its cycle.
func dnaPhase(t float64) (u float64, k int) {
	c := t / dnaCycle
	f := math.Floor(c)
	return c - f, int(f)
}

// dnaMols lists what is on screen at phase u of cycle k: the molecule being copied, and, at
// the end, the next parent sliding in while the two daughters drift apart.
func dnaMols(u float64, k int) []dnaMol {
	m := dnaMol{k: k, sep: dnaSep, vis: 1}
	m.e = float64(dnaReach * clampF((u-dnaFire)/(dnaForkEnd-dnaFire), 0, 1))
	m.enz = dnaSmooth(0, dnaFire, u) * (1 - dnaSmooth(dnaForkEnd-0.04, dnaForkEnd, u))
	if u > dnaPartFrom {
		m.sep += float64(dnaPartSep * dnaSmooth(dnaPartFrom, dnaPartTo, u))
		m.vis = 1 - dnaSmooth(dnaPartFrom+0.02, dnaPartTo, u)
	}
	out := []dnaMol{m}
	if u > dnaInFrom {
		t := (u - dnaInFrom) / (1 - dnaInFrom)
		out = append(out, dnaMol{k: k + 1, sep: dnaSep, vis: dnaSmooth(0, 0.75, t),
			shift: float64(-dnaSlide * (1 - dnaSmooth(0, 1, t)))})
	}
	return out
}

// side gives pair i's distance index from the origin (0 for the pairs either side of it)
// and whether it lies on the right of the origin (increasing i).
func dnaSide(i int) (q int, right bool) {
	if i >= dnaOrigin {
		return i - dnaOrigin, true
	}
	return dnaOrigin - 1 - i, false
}

// replicated reports whether the forks have passed pair i.
func (m dnaMol) replicated(i int) bool {
	q, _ := dnaSide(i)
	return float64(q)+0.5 < m.e
}

// open is how far apart (0..1 of sep) the daughters have swung at axis position x: nothing
// at a fork, opening steeply behind it, then parallel.
func (m dnaMol) open(x float64) float64 {
	a := m.e - math.Abs(x-dnaOrigin)
	if a <= 0 {
		return 0
	}
	f := math.Min(1, a/dnaOpen)
	return 1 - float64((1-f)*(1-f))
}

// leading reports whether new strand tr is made continuously at pair i (towards the fork on
// that side) rather than in Okazaki fragments (away from it). A new strand grows 5'→3', so
// B2 leads on the right (its fork moves towards increasing i), A2 on the left.
func dnaLeading(tr, i int) bool {
	_, right := dnaSide(i)
	return (tr == dnaTrB2) == right
}

// newAt reports whether new strand tr (A2 or B2) has its nucleotide at pair i yet.
func (m dnaMol) newAt(tr, i int) bool {
	if !m.replicated(i) {
		return false
	}
	q, _ := dnaSide(i)
	if dnaLeading(tr, i) {
		return float64(q)+0.5 < m.e-dnaLead
	}
	return dnaLagHas(q, m.e)
}

// dnaFragStart is the fork's distance from the origin when fragment j (pairs jF..jF+F-1 out
// from the origin) is primed: its template has to be exposed first.
func dnaFragStart(j int) float64 { return float64((j+1)*dnaFrag) + dnaPrime }

// dnaSealAt is the fork distance at which fragment j's last nucleotide goes in and the nick
// onto the fragment before it is sealed.
func dnaSealAt(j int) float64 { return dnaFragStart(j) + dnaFrag/dnaLagSpeed + dnaSealGap }

// dnaLagHas reports whether the lagging strand has its nucleotide q pairs out from the
// origin, with the fork e out. Fragment j is built from its primer by the fork back towards
// the origin; its last nucleotide, closing the gap onto the fragment before, goes in when
// ligase seals the nick.
func dnaLagHas(q int, e float64) bool {
	j, r := q/dnaFrag, q%dnaFrag
	if r == 0 {
		return e >= dnaSealAt(j)
	}
	g := float64((e - dnaFragStart(j)) * dnaLagSpeed)
	return float64(dnaFrag-1-r) < g
}

// dnaLagPol is where the lagging-strand polymerase is (distance from the origin) and how
// strongly it glows: at the growing end of the newest fragment, then — released — sliding
// back up to the fork for the next primer.
func dnaLagPol(e float64) (q, glow float64) {
	j := int(math.Floor((e-dnaPrime)/dnaFrag)) - 1
	if j < 0 {
		return math.Max(0, e-dnaPrime), 1
	}
	start := dnaFragStart(j)
	g := float64((e - start) * dnaLagSpeed)
	if g < dnaFrag {
		return float64((j+1)*dnaFrag) - g, 1
	}
	done := start + dnaFrag/dnaLagSpeed
	t := dnaSmooth(done, dnaFragStart(j+1), e)
	return float64(j*dnaFrag) + float64(t*2*dnaFrag), 1 - float64(0.55*math.Sin(math.Pi*t))
}

// --- UV damage and its repair ------------------------------------------------------------

// The repair, tick by tick (one tick is 120 ms).
const (
	dnaRpHit    = 4  // the photon strikes
	dnaRpDimer  = 14 // the two thymines have welded and kinked the helix
	dnaRpArrive = 24 // the repair enzyme has found the lesion…
	dnaRpOpen   = 32 // …and opened the helix round it
	dnaRpCut    = 36 // both incisions made
	dnaRpGone   = 46 // the excised stretch has floated away
	dnaRpFilled = 60 // the polymerase has refilled the gap
	dnaRpSealed = 64 // ligase seals it
	dnaRpEnd    = 72 // the enzyme has left
	dnaRp5      = 3  // nucleotides cut out on the lesion's 5' side…
	dnaRp3      = 1  // …and on its 3' side (stylised: really 24–32 nt in all, 12–13 in E. coli)
)

// dnaDuplex says which double helix a lesion sits in.
const (
	dnaParent = iota
	dnaArmA   // A with its new partner A2
	dnaArmB   // B with B2
)

// dnaLesion is a UV photon's hit: the pyrimidine dimer at pairs i and i+1 on one strand.
type dnaLesion struct {
	on     bool
	age    int // ticks since the strike
	k      int // the molecule
	duplex int
	track  int // the damaged strand
	i      int
	tt     bool // a thymine dimer (else another pyrimidine pair)
	from   float64
}

// partner is the intact strand opposite the lesion.
func (l dnaLesion) partner() int {
	if l.duplex == dnaParent {
		return l.track ^ 1
	}
	return dnaPartner(l.track)
}

// window is the stretch of the damaged strand cut out: more on the 5' side than the 3'.
func (l dnaLesion) window() (lo, hi int) {
	if dnaPlus(l.track) {
		return l.i - dnaRp5, l.i + 1 + dnaRp3
	}
	return l.i - dnaRp3, l.i + 1 + dnaRp5
}

// filled is how many nucleotides of the gap have been put back (from its 5' end).
func (l dnaLesion) filled() int {
	lo, hi := l.window()
	n := hi - lo + 1
	switch {
	case l.age < dnaRpGone:
		return 0
	case l.age >= dnaRpFilled:
		return n
	}
	return int(float64(n) * float64(l.age-dnaRpGone) / float64(dnaRpFilled-dnaRpGone))
}

// inGap reports whether nucleotide i of the damaged strand is missing right now (cut out and
// not yet put back).
func (l dnaLesion) inGap(i int) bool {
	lo, hi := l.window()
	if i < lo || i > hi || l.age < dnaRpCut {
		return false
	}
	f := l.filled()
	if dnaPlus(l.track) {
		return i >= lo+f
	}
	return i <= hi-f
}

// patched reports whether nucleotide i of the damaged strand is a repair patch (new DNA).
func (l dnaLesion) patched(i int) bool {
	lo, hi := l.window()
	return l.age >= dnaRpCut && i >= lo && i <= hi && !l.inGap(i)
}

// unpaired reports whether pair i is open round the lesion (unwound, or a gap opposite).
func (l dnaLesion) unpaired(i int) bool {
	lo, hi := l.window()
	if i < lo || i > hi {
		return false
	}
	if l.age >= dnaRpArrive+3 && l.age < dnaRpFilled {
		return !l.patched(i)
	}
	return false
}

// dnaDuplexAt names the double helix a strand belongs to at pair i of molecule m.
func dnaDuplexAt(m dnaMol, tr, i int) int {
	if !m.replicated(i) {
		return dnaParent
	}
	if tr == dnaTrA || tr == dnaTrA2 {
		return dnaArmA
	}
	return dnaArmB
}

// dnaPickSite chooses where a photon strikes molecule m: a pair of adjacent pyrimidines on
// one strand — thymines if it can — within a stretch that is fully double-stranded and clear
// of the forks, nearest a spot chosen by seed. ok is false if there is nowhere (a fork
// mid-swing everywhere).
func dnaPickSite(m dnaMol, seed float64, others []dnaLesion) (dnaLesion, bool) {
	// Strictly first; then, if the forks leave no room, nearer the ends of the view; then
	// asking only that the dimer itself sit in a double helix.
	for strict := 2; strict >= 0; strict-- {
		if l, ok := dnaPickSiteAt(m, seed, others, strict); ok {
			return l, true
		}
	}
	return dnaLesion{}, false
}

func dnaPickSiteAt(m dnaMol, seed float64, others []dnaLesion, strict int) (dnaLesion, bool) {
	target := 6 + float64(hash01(int(wrapModF(seed*7.3, 1<<20)), 4421)*(dnaBP-12))
	best, bestScore := dnaLesion{}, math.Inf(-1)
	for _, tr := range [4]int{dnaTrA, dnaTrB, dnaTrA2, dnaTrB2} {
		for i := 2; i < dnaBP-3; i++ {
			l := dnaLesion{on: true, k: m.k, track: tr, i: i}
			l.duplex = dnaDuplexAt(m, tr, i)
			if (tr == dnaTrA2 || tr == dnaTrB2) && l.duplex == dnaParent {
				continue
			}
			b0, b1 := dnaTrackBase(m.k, tr, i), dnaTrackBase(m.k, tr, i+1)
			if !dnaPyrimidine(b0) || !dnaPyrimidine(b1) || !dnaSiteClear(m, l, others, strict) {
				continue
			}
			l.tt = b0 == dnaT && b1 == dnaT
			score := -math.Abs(float64(i) + 1 - target)
			if l.tt {
				score += 8
			}
			if score > bestScore {
				best, bestScore = l, score
			}
		}
	}
	return best, bestScore > math.Inf(-1)
}

// dnaSiteClear reports a lesion's repair stretch lying in one double helix, clear of the
// forks and of other lesions, and (on a daughter) with its new strand made. strict 2 keeps
// the stretch two pairs in from the view's ends, 1 one pair; 0 asks it only of the dimer.
func dnaSiteClear(m dnaMol, l dnaLesion, others []dnaLesion, strict int) bool {
	lo, hi := l.window()
	if edge := strict; lo < edge || hi > dnaBP-1-edge {
		return false
	}
	if strict == 0 {
		lo, hi = l.i, l.i+1
	}
	for _, o := range others {
		if !o.on || o.k != l.k {
			continue
		}
		olo, ohi := o.window()
		if lo <= ohi+2 && olo <= hi+2 {
			return false
		}
	}
	// The forks wait while it's repaired, so it may sit close to one.
	for i := lo; i <= hi; i++ {
		d := math.Abs(float64(i) + 0.5 - dnaOrigin)
		if l.duplex == dnaParent {
			if d < m.e+0.5 {
				return false
			}
			continue
		}
		nt := dnaTrA2
		if l.duplex == dnaArmB {
			nt = dnaTrB2
		}
		if d > m.e-0.5 || !m.newAt(nt, i) {
			return false
		}
	}
	return true
}

// dnaSmooth is smoothstep with its product rounded on its own, so native and wasm builds
// (with and without fused multiply-add) agree to the bit.
func dnaSmooth(e0, e1, x float64) float64 {
	t := clampF((x-e0)/(e1-e0), 0, 1)
	return float64(t*t) * (3 - float64(2*t))
}
