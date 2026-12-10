package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel atp: ATP synthase — the rotary motor that makes most of a cell's ATP — standing
// upright in the inner mitochondrial membrane, seen from a little above. Its F1 head, the
// α3β3 hexamer, is a big lit knob of six subunits alternating like the segments of an orange
// (pale α, amber β), each drawn as its three domains; OSCP caps it, and the peripheral stalk
// (lavender, with subunit a) arcs down its right side into the membrane. The rotor (teal) —
// the c-ring of eight hairpins, and γ, δ and ε on top of it — turns inside. The membrane is
// cut away just behind the rotor's axis, so the ring and a stand proud of the cut: two
// leaflets of head groups with their tails between, the matrix-side leaflet receding behind.
//
// Protons (pink) climb from the intermembrane space below into subunit a's entry
// half-channel, land on a c-subunit, ride the ring nearly a full turn through the lipid, and
// leave by a's exit half-channel into the matrix above. Each proton turns the ring one
// subunit, 45°. The head holds still while γ turns inside it, and the three β sites cycle
// through open, loose and tight: ADP and phosphate drift into the open site, are held in the
// loose one, become ATP in the tight one, and each β flushes and swings open to let its ATP
// float away — three a turn.
//
// At rest a proton comes every ~5 s and the ring all but stops between them (a turn in ~45 s).
// Typing raises the proton-motive force: more protons crowd the intermembrane space, the
// dwells melt away and the ring turns steadily (flat out, a turn in ~8 s). The real enzyme
// spins at up to ~100+ turns a second; this is slowed some thousand-fold. Enter sends a proton
// surge: the intermembrane space floods pink, protons pour up a's channel, the rotor spins up
// through an extra turn and the head flushes round, β by β, releasing three more ATP. The
// readout counts the ATP made and the protons each costs.
//
// What it gets right:
//   - F1 sits in the matrix and Fo in the inner membrane; protons flow from the intermembrane
//     space (P side) to the matrix (N side), down the proton-motive force.
//   - Bovine and human ATP synthase has a c8 ring (Watt et al. 2010): 8 protons a turn, 3 ATP
//     a turn, so 8/3 ≈ 2.7 H⁺ per ATP — the readout's figure.
//   - Each c-subunit carries its proton on a glutamate (cGlu58 in the bovine enzyme) in the
//     middle of the membrane, from a's entry half-channel round nearly a full turn through the
//     lipid to its exit half-channel, which sits just before the entry one in the turning
//     direction.
//   - Rotor: c-ring, γ, δ, ε (mitochondrial names; mitochondrial δ is bacterial ε). Stator:
//     a, and the peripheral stalk b, d, F6, with OSCP on the crown of the head, holding α3β3
//     still against the torque.
//   - α and β alternate round the hexamer; the catalytic sites lie at α/β interfaces, mostly
//     on β. Boyer's binding change: the three sites are always in three different states —
//     open, loose, tight — passing through them in turn as γ rotates (the asymmetric γ and
//     βE, βDP, βTP of Walker's 1994 bovine F1 structure); the open β's lower domains swing
//     out. Boyer and Walker shared the 1997 Nobel Prize in Chemistry for it.
//   - Direction: Noji et al. (1997) saw γ turn anticlockwise, viewed from the membrane side,
//     as F1 hydrolysed ATP; making ATP it turns the other way — anticlockwise seen from the
//     matrix, as here from above: the ring's near face moves right.
//   - There are several times more protons in the intermembrane space than in the matrix
//     (a pH difference of ~0.5–0.8).
//
// What it stylises: the proportions are approximate (head ~95 Å across, c-ring ~55 Å, membrane
// ~40 Å); the rotor is rigid (the real central stalk and peripheral stalk flex, buffering the
// mismatch between 8 proton steps and 3 catalytic steps a turn; and isolated F1 from
// Bacillus PS3, hydrolysing ATP, steps 120° in ~80° + ~40° substeps — first resolved by
// Yasuda et al. 2001 as 90° + 30° — which isn't drawn); the ring dwells between protons, like
// the 36° steps seen in E. coli's c10 Fo; the
// minor subunits (e, f, g, A6L and others) are left out, and a single monomer is shown where
// cristae hold them as dimers in rows; nucleotides are glyphs (a ring and its phosphates)
// drawn on the head's outer face, where the real catalytic sites are buried in the α/β
// interfaces; the opening β's warm flush is a cue, not chemistry; which way γ's bulge points
// relative to the open β is not modelled; α's non-catalytic nucleotide sites are not shown;
// and the speed is slowed to be watched.

const (
	atpToast    = "✦ atp · typing builds the proton gradient and spins the rotor · Enter sends a proton surge"
	atpAnimated = false
)

// atpBio remembers Enter's proton surges: the protons finished surges have added, and the one
// under way.
type atpBio struct {
	banked float64 // protons driven through by finished surges
	on     bool    // a surge is under way…
	age    int     // …this many ticks old…
	dur    int     // …lasting this many (variety; 0: atpSurgeTicks)
	zbuf   []float32
	idbuf  []uint8
}

func (s *atpBio) advance(st ambientState, tick int) {
	if !s.on {
		return
	}
	s.age++
	if s.age >= s.surgeDur()+atpSurgeShow-atpSurgeTicks {
		s.banked += atpSurgeExtraFor(s.age, s.surgeDur())
		s.on, s.age = false, 0
	}
}

func (s *atpBio) send(st ambientState, tick int) {
	if s.on {
		s.banked += atpSurgeExtraFor(s.age, s.surgeDur())
	}
	s.on, s.age, s.dur = true, 0, atpSurgeDur(st)
}

// surgeDur is how long the surge under way takes to drive its protons through.
func (s *atpBio) surgeDur() int {
	if s.dur > 0 {
		return s.dur
	}
	return atpSurgeTicks
}

// surgeLevel is how strongly a surge shows now (0..1): the one remembered, or — if Enter came
// without a send (a preview) — one read off the event.
func (s *atpBio) surgeLevel(st ambientState) float64 {
	if s.on {
		return atpSurgeGlowFor(s.age, s.surgeDur())
	}
	if st.event > 0 {
		return atpSurgeGlow(st.eventAge() + 6)
	}
	return 0
}

func (s *atpBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawATP(c, an, st, s)
}

func (s *atpBio) readout(st ambientState, tick int) string {
	n := atpCount(atpShown(st, s))
	if s.on && s.age < s.surgeDur() || !s.on && st.event > 0 {
		return "H⁺ surge · " + atpThousands(n) + " ATP"
	}
	return atpThousands(n) + " ATP · 2.7 H⁺/ATP"
}

// atpThousands formats n with thousands separators: "1,204", "12.4M" past ten million.
func atpThousands(n int) string {
	if n >= 1e7 {
		return fmt.Sprintf("%.1fM", math.Floor(float64(n)/1e5)/10)
	}
	s := fmt.Sprintf("%d", n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
