package pixel

import "math"

// The dna scene's model: an endless sequence, the helix's turn and its screw along its axis,
// and the UV lesions and their repair. Base pairs are counted along the molecule; pair k sits
// at axial position z - k (in pairs, upwards from the middle of the view), so as z grows the
// molecule screws upwards and new pairs come into view from below.

const (
	dnaPerTurn = 10.5        // base pairs per helical turn (B-DNA)
	dnaRadius  = 2.94        // the helix radius in base-pair rises: 10 Å over 3.4 Å
	dnaMinor   = 127.0 / 180 // the backbones' offset round the axis across the minor groove, in π
	dnaTilt    = 0.21        // the axis leans this far (radians, ~12°) off upright, top to the right
	dnaTipView = 0.12        // and we look down on it this much (radians, ~7°)
	dnaTurns   = 2.0         // turns of the helix over the open area's height, at most

	dnaIdleSpin  = 0.32 // radians of turn per unit of idle drift (a turn a minute at rest)
	dnaTypeSpin  = 0.02 // radians of turn per unit typed
	dnaScrewRate = 0.7  // typing screws the helix this far along per turn (in pitches)
)

// Bases: complementary pairs differ in the low bit (A–T, G–C), pyrimidines have it set and
// purines (A, G) don't.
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

// dnaBase is strand A's base at pair k, for any k: a long, gently patchy sequence (stretches
// a little AT-rich or GC-rich, as real genomes are). Each showing reads a different stretch
// of it (the seed reseeds it; seed 0 is the classic sequence).
func dnaBase(seed uint32, k int) int {
	n := k * 7919
	at := 0.38 + float64(0.24*dnaSmooth(0.3, 0.7, dnaNoise(float64(k)/23, varyMix(seed, 4405))))
	if hash01(n, varyMix(seed, 4401)) < at {
		return dnaA + int(hash01(n, varyMix(seed, 4402))*2)
	}
	return dnaG + int(hash01(n, varyMix(seed, 4403))*2)
}

// Strands: A runs 5'→3' with increasing k (down the screen); B, antiparallel, pairs with it.
const (
	dnaTrA = iota
	dnaTrB
)

// dnaTrackBase is the base strand tr carries at pair k.
func dnaTrackBase(seed uint32, tr, k int) int {
	if tr == dnaTrB {
		return dnaComp(dnaBase(seed, k))
	}
	return dnaBase(seed, k)
}

// dnaPlus reports a strand running 5'→3' towards increasing k.
func dnaPlus(tr int) bool { return tr == dnaTrA }

// dnaMotion is where the helix is: its turn (radians, wrapped) and how far it has screwed
// along its axis (base pairs; grows without bound, so pair numbers keep counting).
type dnaMotion struct {
	psi float64
	z   float64
}

// dnaMotionAt: idle drift turns the helix slowly on the spot; typing turns it faster and
// screws it along, a little less than a pitch a turn, so the backbones turn and the pairs
// climb.
func dnaMotionAt(st ambientState) dnaMotion {
	typed := float64(st.pos * dnaTypeSpin)
	turn := float64(st.drift*dnaIdleSpin) + typed
	return dnaMotion{
		psi: 2 * math.Pi * wrapModF(turn/(2*math.Pi), 1),
		z:   float64(typed * dnaScrewRate * dnaPerTurn / (2 * math.Pi)),
	}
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

// dnaLesion is a UV photon's hit: the pyrimidine dimer at pairs k and k+1 on one strand.
type dnaLesion struct {
	on    bool
	age   int // ticks since the strike
	track int // the damaged strand
	k     int
	tt    bool    // a thymine dimer (else another pyrimidine pair)
	from  float64 // which side the photon comes from (0..1)
}

// window is the stretch of the damaged strand cut out: more on the 5' side than the 3'.
func (l dnaLesion) window() (lo, hi int) {
	if dnaPlus(l.track) {
		return l.k - dnaRp5, l.k + 1 + dnaRp3
	}
	return l.k - dnaRp3, l.k + 1 + dnaRp5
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

// inGap reports nucleotide k of the damaged strand missing right now (cut out, not yet
// put back).
func (l dnaLesion) inGap(k int) bool {
	lo, hi := l.window()
	if k < lo || k > hi || l.age < dnaRpCut {
		return false
	}
	f := l.filled()
	if dnaPlus(l.track) {
		return k >= lo+f
	}
	return k <= hi-f
}

// patched reports nucleotide k of the damaged strand being new DNA from the repair.
func (l dnaLesion) patched(k int) bool {
	lo, hi := l.window()
	return l.age >= dnaRpCut && k >= lo && k <= hi && !l.inGap(k)
}

// unpaired reports pair k held open round the lesion: unwound, a gap opposite, or the dimer.
func (l dnaLesion) unpaired(k int) bool {
	lo, hi := l.window()
	if k < lo || k > hi {
		return false
	}
	if l.age >= dnaRpArrive+3 && l.age < dnaRpFilled && !l.patched(k) {
		return true
	}
	return (k == l.k || k == l.k+1) && l.age >= dnaRpHit+2 && l.age < dnaRpCut
}

// dnaPickSite chooses where a photon strikes: a pair of adjacent pyrimidines on one strand —
// thymines if it can — near the middle of the view (pair centre), clear of other lesions.
// aim salts where it aims (up to 4 pairs either way) and ttPull is how strongly it favours
// a thymine pair (6 classically; below 0 it favours a C/T pair, still a pyrimidine dimer).
func dnaPickSite(seq uint32, centre int, seed float64, aim uint32, ttPull float64, others []dnaLesion) (dnaLesion, bool) {
	off := (hash01(int(wrapModF(seed*7.3, 1<<20)), aim) - 0.5) * 8
	target := centre + int(math.Round(off))
	best, bestScore := dnaLesion{}, math.Inf(-1)
	for _, tr := range [2]int{dnaTrA, dnaTrB} {
		for k := centre - 9; k <= centre+9; k++ {
			b0, b1 := dnaTrackBase(seq, tr, k), dnaTrackBase(seq, tr, k+1)
			if !dnaPyrimidine(b0) || !dnaPyrimidine(b1) {
				continue
			}
			l := dnaLesion{on: true, track: tr, k: k, tt: b0 == dnaT && b1 == dnaT}
			lo, hi := l.window()
			clear := true
			for _, o := range others {
				olo, ohi := o.window()
				if o.on && lo <= ohi+2 && olo <= hi+2 {
					clear = false
				}
			}
			if !clear {
				continue
			}
			score := -math.Abs(float64(k - target))
			if l.tt {
				score += ttPull
			}
			if score > bestScore {
				best, bestScore = l, score
			}
		}
	}
	return best, bestScore > math.Inf(-1)
}

// dnaSmooth is smoothstep with its product rounded on its own, so native and wasm builds
// (with and without fused multiply-add) agree to the bit.
func dnaSmooth(e0, e1, x float64) float64 {
	t := clampF((x-e0)/(e1-e0), 0, 1)
	return float64(t*t) * (3 - float64(2*t))
}

// dnaNoise is smooth 1-D value noise in [0, 1), FMA-safe.
func dnaNoise(x float64, salt uint32) float64 {
	i := math.Floor(x)
	t := dnaSmooth(0, 1, x-i)
	a, b := hash01(int(i), salt), hash01(int(i)+1, salt)
	return a + float64((b-a)*t)
}
