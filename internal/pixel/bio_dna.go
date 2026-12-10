package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel dna: one big B-form double helix standing in the open space, top leaning a little
// to the right, seen from slightly above. Each sugar-phosphate backbone is a lit tube with a
// highlight on its upper-left edge and a bead at every phosphate; between them the bases
// reach in from either side — purines (A, G) with two fused rings, reaching further,
// pyrimidines (C, T) with one — and meet across a gap bridged by their hydrogen bonds, two
// dots for A–T and three for G–C. The far side of the helix is dimmer, and where a near
// backbone crosses something behind it, a hair's gap opens. Free nucleotides and the specks
// of the nucleus drift by.
//
// At rest the helix turns slowly about its own axis. Typing turns it faster and screws it
// along, so new sequence keeps climbing into view from below; the readout is the stretch
// passing you and how far along the molecule you are. Enter sends a UV photon: it welds two
// neighbouring thymines on one strand into a dimer that kinks the helix, and nucleotide
// excision repair opens the helix, cuts the damaged stretch out, and fills it back in from the
// intact strand — the fresh patch glows warm.
//
// What it gets right:
//   - B-DNA is right-handed, ~10.5 base pairs a turn, its pitch (~34–36 Å) about 1.8 times
//     its diameter (~20 Å): the rise per pair is drawn to the radius as 3.4 Å to 10 Å.
//   - The two backbones are not opposite each other round the axis, so the grooves between
//     them are unequal: a minor groove ~12 Å and a major groove ~22 Å along the axis.
//   - The strands are antiparallel and paired A–T and G–C, exactly, everywhere; purines (two
//     rings) always pair with pyrimidines (one ring), so every pair spans the same width.
//   - A–T pairs hold by two hydrogen bonds, G–C pairs by three.
//   - Base pairs stack flat across the axis, one every 3.4 Å; the phosphates, one per
//     nucleotide, sit on the outside.
//   - UV light welds adjacent pyrimidines on one strand (thymine dimers most often), kinking
//     the helix; nucleotide excision repair opens the helix, cuts the damaged strand on both
//     sides (further out on the 5' side), removes the stretch, refills it using the other
//     strand as template, and ligase seals it.
//
// What it stylises: the bases are drawn as ring glyphs (seen truly edge-on they'd be lines),
// the hydrogen bonds are stacked across the gap rather than side by side in the pair's plane,
// the backbone is a smooth tube, the excised stretch is 6 nt (really 24–32 nt in humans,
// 12–13 in E. coli), and the repair enzyme is a small soft bead.

const (
	dnaToast    = "✦ dna · typing spins the helix and reads along it · Enter fires a UV photon"
	dnaAnimated = false
)

// dnaBio remembers the UV lesions under repair (and the patches they leave).
type dnaBio struct {
	lesions [2]dnaLesion
	fired   int     // photons sent so far (each Enter aims differently)
	zbuf    []int16 // scratch depth buffer, reused frame to frame
}

// dnaClock is the scene's clock: distance typed, plus idle drift (for the drifting specks).
func dnaClock(st ambientState) float64 { return st.pos + float64(st.drift*10) }

// dnaCentre is the pair in the middle of the view.
func dnaCentre(st ambientState) int { return int(math.Round(dnaMotionAt(st).z)) }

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

// strike picks where Enter's photon lands: two adjacent pyrimidines near the middle.
func (s *dnaBio) strike(st ambientState) (dnaLesion, bool) {
	var others []dnaLesion
	for _, l := range s.lesions {
		if l.on {
			others = append(others, l)
		}
	}
	// Each Enter (and each showing) aims somewhere else near the middle, and now and then
	// welds a C/T pair rather than seeking out two thymines; seed 0 is the classic aim.
	ev := st.eventKey() + s.fired*7919
	tt := 6.0
	if st.chance(4422, ev, 0.15) {
		tt = -6
	}
	l, ok := dnaPickSite(st.seed, dnaCentre(st), st.eventPos, 4421+uint32(st.pick(4424, ev, 1<<16)), tt, others)
	l.from = hash01(int(wrapModF(st.eventPos*13.7, 1<<20)), st.mix(4431))
	return l, ok
}

func (s *dnaBio) advance(st ambientState, tick int) {
	for i := range s.lesions {
		if l := &s.lesions[i]; l.on && l.age < dnaRpEnd {
			l.age++
		}
	}
}

func (s *dnaBio) send(st ambientState, tick int) {
	l, ok := s.strike(st)
	s.fired++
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
			score = 1<<19 + o.age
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
	var latest *dnaLesion
	for _, l := range s.active(st) {
		if l.age < dnaRpEnd && (latest == nil || l.age < latest.age) {
			latest = &l
		}
	}
	if latest != nil {
		return dnaRepairReadout(*latest)
	}
	// The stretch passing the middle of the view, strand A read 5'→3', and where it is.
	c := dnaCentre(st)
	seq := make([]byte, 0, 7)
	for k := c - 3; k <= c+3; k++ {
		seq = append(seq, dnaLetter(dnaBase(st.seed, k)))
	}
	return "…" + string(seq) + "… · " + dnaCount(float64(c))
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

// dnaCount formats a position along the molecule: "840 bp", "1,240 bp", "12.4 kb", "3.07 Mb".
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
