package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel dna: a stretch of chromosome being copied. A B-form double helix turns slowly about
// its axis; in its middle an origin fires and two replication forks run apart, opening a
// replication bubble. Behind each fork the two old strands each pair with a new one, so two
// daughter helices swing apart. On each side one new strand (the leading strand) grows
// continuously behind its fork, and the other (the lagging strand) is built backwards in
// short Okazaki fragments whose gaps close as ligase seals the nicks. Glowing beads are the
// helicases at the forks and the polymerases at work. When the forks have run out of view
// the daughters drift apart and a fresh stretch slides in.
//
// Typing is the clock: it drives the forks and spins the helix; idle drift keeps both going
// slowly. Enter sends a UV photon: it welds two neighbouring thymines on one strand into a
// dimer that kinks the helix, and nucleotide excision repair cuts out the damaged stretch and
// fills it back in from the intact strand, leaving a patch of new DNA. The forks wait while
// it works.
//
// What it gets right:
//   - B-DNA is right-handed, ~10.5 base pairs a turn, its pitch (~34–36 Å) about 1.8 times
//     its diameter (~20 Å): the rise per pair is drawn to the radius as 3.4 Å to 10 Å.
//   - The two backbones are not opposite each other round the axis, so the grooves between
//     them are unequal: a minor groove ~12 Å and a major groove ~22 Å along the axis.
//   - The strands are antiparallel and paired A–T and G–C, exactly, everywhere.
//   - Replication is semi-conservative: each daughter has one old strand (slate) and one new
//     one (ivory), and both copy the parent's sequence.
//   - It starts at an origin, which is AT-rich (A–T pairs hold by two hydrogen bonds, G–C by
//     three, so they melt more easily), and runs both ways: a bubble with two forks.
//   - New DNA is only ever made 5'→3'. So at each fork one new strand is continuous, made
//     towards the fork, and the other is made away from it in fragments, each started at a
//     primer near the fork — the newest fragment is nearest the fork, gaps close oldest first.
//     Which strand leads swaps across the origin.
//   - UV light welds adjacent pyrimidines on one strand (thymine dimers most often), kinking
//     the helix; nucleotide excision repair opens the helix, cuts the damaged strand on both
//     sides (further out on the 5' side), removes the stretch, refills it using the other
//     strand as template, and ligase seals it.
//
// What it compresses: Okazaki fragments are a few pairs long (really ~100–200 nt in
// eukaryotes, 1–2 kb in bacteria), the excised stretch is 6 nt (really 24–32 nt in humans,
// 12–13 in E. coli), RNA primers, clamps and single-strand binding proteins aren't shown,
// the enzymes are small soft beads (really much bigger than the helix is wide), the daughter
// helices are drawn untangled (topoisomerases do that) and part at once (sister chromatids
// separate much later, in mitosis), forks run ~1000 bp/s in bacteria, and the forks simply
// wait out a repair (damage does slow replication through checkpoints, but not like this).

const (
	dnaToast    = "✦ dna · typing drives the replication forks · Enter fires a UV photon"
	dnaAnimated = false
)

// dnaBio remembers the UV lesions under repair, and the clock withheld from the forks while
// they stall for it.
type dnaBio struct {
	init    bool
	last    float64 // the clock as of the last tick
	held    float64 // clock the forks have waited out
	lesions [2]dnaLesion
	zbuf    []int16 // scratch depth buffer, reused frame to frame
}

// dnaClock is the scene's clock: distance typed, plus idle drift.
func dnaClock(st ambientState) float64 { return st.pos + float64(st.drift*dnaIdleRate) }

// cycleTime is the replication clock: the scene clock, less the stalls, from a start that
// finds the forks under way.
func (s *dnaBio) cycleTime(st ambientState) float64 {
	return dnaClock(st) - s.held + dnaStart*dnaCycle
}

// active lists the lesions to show: those remembered (repairs under way and finished
// patches), or — if Enter came without a send (a preview) — one made up from the event.
func (s *dnaBio) active(st ambientState) []dnaLesion {
	var out []dnaLesion
	recent := false
	for _, l := range s.lesions {
		if l.on {
			out = append(out, l)
			recent = recent || l.age < pixelEventTicks
		}
	}
	if st.event > 0 && !recent {
		if l, ok := s.strike(st); ok {
			l.age = st.eventAge()
			out = append(out, l)
		}
	}
	return out
}

// strike picks where Enter's photon lands: on the molecule being copied, or once the
// daughters are leaving, on the fresh parent sliding in.
func (s *dnaBio) strike(st ambientState) (dnaLesion, bool) {
	u, k := dnaPhase(s.cycleTime(st))
	m := dnaMols(u, k)[0]
	if u >= 0.9 {
		m = dnaMol{k: k + 1, sep: dnaSep, vis: 1}
	}
	var others []dnaLesion
	for _, l := range s.lesions {
		if l.on {
			others = append(others, l)
		}
	}
	l, ok := dnaPickSite(m, st.eventPos, others)
	l.from = hash01(int(wrapModF(st.eventPos*13.7, 1<<20)), 4431)
	return l, ok
}

// holding reports a repair under way on the molecule being copied, before its daughters
// part: the forks wait for it.
func (s *dnaBio) holding(st ambientState) bool {
	u, k := dnaPhase(s.cycleTime(st))
	for _, l := range s.lesions {
		if l.on && l.age < dnaRpEnd && l.k == k && u < dnaPartFrom {
			return true
		}
	}
	return false
}

func (s *dnaBio) advance(st ambientState, tick int) {
	// Step moves the clock on by the throttle right after this; hold that too, so a stalled
	// fork stays put between ticks.
	next := dnaClock(st) + math.Max(0, st.vel)
	if s.init {
		if dt := next - s.last; dt > 0 && dt < 8 && s.holding(st) {
			s.held += dt
		}
	}
	s.init, s.last = true, next
	for i := range s.lesions {
		if l := &s.lesions[i]; l.on && l.age < dnaRpEnd {
			l.age++
		}
	}
}

func (s *dnaBio) send(st ambientState, tick int) {
	l, ok := s.strike(st)
	if !ok {
		return
	}
	// A free slot, else a finished patch, else the oldest repair.
	slot, best := 0, -1
	for i, o := range s.lesions {
		score := o.age
		if !o.on {
			score = 1 << 20
		} else if o.age >= dnaRpEnd {
			score = 1 << 19
		}
		if score > best {
			slot, best = i, score
		}
	}
	s.lesions[slot] = l
}

func (s *dnaBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawDNA(c, an, st, s)
}

func (s *dnaBio) readout(st ambientState, tick int) string {
	u, k := dnaPhase(s.cycleTime(st))
	var latest *dnaLesion
	for _, l := range s.active(st) {
		shown := l.k == k && u < dnaPartTo || l.k == k+1 && u > dnaInFrom
		if shown && l.age < dnaRpEnd && (latest == nil || l.age < latest.age) {
			latest = &l
		}
	}
	if latest != nil {
		return dnaRepairReadout(*latest)
	}
	m := dnaMols(u, k)[0]
	count := dnaCount(float64(float64(k)*2*dnaReach) + float64(2*m.e))
	switch {
	case u < dnaFire:
		return "origin firing · " + count
	case u >= dnaForkEnd:
		return "two daughters · " + count
	}
	// The last few letters of the leading strand on the right, 5'→3' (it carries strand A's
	// sequence, being made on B).
	end := dnaOrigin + int(math.Floor(m.e-dnaLead-0.5))
	seq := make([]byte, 0, 7)
	for i := end - 6; i <= end; i++ {
		seq = append(seq, dnaLetter(dnaBase(k, i)))
	}
	return "…" + string(seq) + "… · " + count
}

func dnaRepairReadout(l dnaLesion) string {
	switch {
	case l.age < dnaRpDimer && l.tt:
		return "UV · thymine dimer"
	case l.age < dnaRpDimer:
		return "UV · pyrimidine dimer"
	case l.age < dnaRpCut:
		return "excision repair"
	case l.age < dnaRpGone:
		lo, hi := l.window()
		return fmt.Sprintf("excising %d nt", hi-lo+1)
	case l.age < dnaRpFilled:
		return "repair synthesis"
	}
	return "ligase · repaired"
}

// dnaCount formats a count of base pairs copied: "840 bp", "12.4 kb", "3.07 Mb".
func dnaCount(bp float64) string {
	switch {
	case bp < 10000:
		n := int(bp)
		if n >= 1000 {
			return fmt.Sprintf("%d,%03d bp", n/1000, n%1000)
		}
		return fmt.Sprintf("%d bp", n)
	case bp < 1e6:
		return fmt.Sprintf("%.1f kb", bp/1000)
	}
	return fmt.Sprintf("%.2f Mb", bp/1e6)
}
