package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel mitosis: a fruit-fly cell dividing in two, as a fluorescence micrograph — DNA in DAPI
// blue, microtubules in green, kinetochores in magenta, the nuclear lamina in lavender and the
// actin of the contractile ring in red, on a dark field with neighbouring cells out of focus.
// Typing is time; idle, the cycle still turns, slowly. Enter photoactivates the microtubules:
// a laser marks the spindle and the mark flows to the poles (poleward flux).
//
// What it gets right:
//   - The cell is Drosophila melanogaster, female, diploid: 2n = 8 — two big metacentric pairs
//     (chromosomes 2 and 3, centromere mid-way, so they make an X and in anaphase a V), an
//     acrocentric X pair (centromere near one end: a rod, a J in anaphase) and the tiny dot
//     chromosome 4. After S phase each chromosome is two sister chromatids — 16 chromatids and
//     16 kinetochores — but still 8 chromosomes: 2n = 8 throughout.
//   - Interphase (G1, S, G2): a round nucleus of diffuse chromatin. The nucleolus is a dark
//     hole in DAPI (it is mostly RNA and protein); centromeric heterochromatin gathers into a
//     bright chromocentre on the side the centromeres arrived from at the last anaphase (the
//     Rabl orientation). One centrosome in G1, duplicated in S, two side by side in G2.
//     Microtubules radiate from the centrosome, growing and shrinking (dynamic instability),
//     and can't enter the nucleus.
//   - Prophase: chromatin condenses into threads, then compact chromosomes, each two sister
//     chromatids; cohesion along the arms is released first, so the sisters stay joined only
//     at the centromere and their arms part (the X). The nucleolus disperses. The two
//     centrosomes travel round the nucleus to opposite sides and grow asters.
//   - Prometaphase: the nuclear envelope breaks into fragments, as it does in fly cells grown
//     in culture (the early embryo keeps its envelope, and neuroblasts only partly dismantle
//     theirs). Microtubules search for and capture kinetochores; a chromosome caught by one
//     pole first moves towards it, then bi-orients and congresses to the equator.
//   - Metaphase: all 16 kinetochores attached, sisters facing opposite poles, the chromosomes
//     on the plate — small ones towards the middle, homologues side by side (flies pair their
//     homologous chromosomes even in body cells) — gently oscillating; the spindle complete.
//   - Anaphase: cohesin is cut all at once, so every pair of sisters separates together.
//     Anaphase A: kinetochore fibres shorten and pull each chromatid poleward centromere first,
//     the arms trailing (Vs, rods). Anaphase B: the poles move apart, spindle and cell
//     lengthen, and a central spindle of overlapping microtubules forms between the sets.
//   - Telophase: the chromatids gather at the poles, nuclear envelopes re-form around each set
//     from fragments, the chromosomes decondense and nucleoli return. Each daughter keeps one
//     centrosome.
//   - Cytokinesis: a contractile ring of actin (and myosin) at the equator, where the central
//     spindle sits, pinches a cleavage furrow. The central spindle is squeezed into the
//     midbody, whose centre (the Flemming body) is dark under tubulin staining; abscission cuts
//     the bridge on one side and leaves a midbody remnant. Each daughter is half the size and
//     grows before it divides again.
//   - Enter: photoactivated tubulin marks the spindle and the marks move to the poles while
//     the spindle keeps its length (poleward flux; Mitchison 1989): tubulin joins at the plus
//     ends and leaves at the poles. Away from a spindle, a marked patch simply fades.

const (
	mitCycleDots = 1000.0 // dots of travel per cell cycle
	mitIdleRate  = 15.0   // clock per dot of idle drift: ~3½ min a cycle at rest
	mitStart     = 0.15   // a fresh scene opens in G2, a few seconds before prophase
	mitStretch   = 1.15   // terminal dots are a little narrower than tall

	// The cycle, as fractions of a life.
	mitSPhase      = 0.07
	mitG2          = 0.15
	mitProphase    = 0.215
	mitPrometa     = 0.335 // nuclear envelope breakdown
	mitMetaphase   = 0.465
	mitAnaphase    = 0.57
	mitTelophase   = 0.665
	mitCytokinesis = 0.755
	mitAbscission  = 0.845
	mitSettle      = mitAbscission // the view follows one daughter back to the centre

	mitBirthAge  = 1 - mitAbscission // a daughter's age when the next life begins
	mitPoleMeta  = 0.72              // pole distance from the centre at metaphase (cell radii)
	mitPoleEnd   = 1.18              // …at the end of anaphase B
	mitLobe      = 0.80              // a daughter's radius at birth
	mitLobeApart = 0.86              // the daughters' centres at abscission
	mitKeptEnd   = 0.88              // the followed daughter's centre at the end of a life
	mitCenGap    = 0.08              // a centrosome's distance outside the nuclear envelope
	mitNucBack   = 0.36              // a daughter nucleus sits this far inside its pole
)

// mitosisBio holds nothing: every frame is a function of the clock.
type mitosisBio struct{}

const (
	mitosisToast    = "✦ mitosis · typing is time — a fruit-fly cell divides in two · Enter photoactivates the spindle"
	mitosisAnimated = false
)

func (s *mitosisBio) advance(st ambientState, tick int) {}

func (s *mitosisBio) send(st ambientState, tick int) {}

func (s *mitosisBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawMitosisField(c, an, st)
}

func (s *mitosisBio) readout(st ambientState, tick int) string { return mitosisReadout(st) }

// mitClockT is the scene's clock in dots: typing plus idle drift.
func mitClockT(pos, drift float64) float64 { return pos + float64(drift*mitIdleRate) }

// mitClock is how far through its life (u) the cell on show is, and which life it is.
func mitClock(pos, drift float64) (u float64, life int) {
	t := mitClockT(pos, drift)/mitCycleDots + mitStart
	f := math.Floor(t)
	return t - f, int(f)
}

// mitLife is one generation: the direction its spindle forms in and which daughter the view
// follows afterwards.
type mitLife struct {
	n      int
	theta  float64 // the spindle axis, a world angle
	ca, sa float64
	sigma  float64 // +1: the view follows the daughter along the axis; -1 the other one
	salt   uint32
	seed   uint32 // the showing's seed
}

// mitLifeAt is life n. The spindle's direction and which daughter the view follows keep to the
// classic framing; the seed reseeds the rest (where each chromosome lies and turns, when it's
// caught, the cell's granules and microtubules), so every cycle of a showing plays out its
// own way. Seed 0 is the classic run of lives.
func mitLifeAt(n int, base float64, seed uint32) mitLife {
	th := base + (hash01(n, 8101)-0.5)*0.55
	sg := 1.0
	if hash01(n, 8102) < 0.5 {
		sg = -1
	}
	return mitLife{n: n, theta: th, ca: math.Cos(th), sa: math.Sin(th), sigma: sg,
		salt: varyMix(seed, 8200+uint32(n&0xFFFF)*13), seed: seed}
}

// poleAngle is the world direction of the pole on the given side of the axis.
func (l mitLife) poleAngle(side float64) float64 {
	if side > 0 {
		return l.theta
	}
	return l.theta + math.Pi
}

// kept is where the followed daughter ends up, in this life's world: the next life's origin.
func (l mitLife) kept() (float64, float64) {
	return float64(l.sigma * mitKeptEnd * l.ca), float64(l.sigma * mitKeptEnd * l.sa)
}

// mitAngleTo is the signed shortest turn from angle a to angle b.
func mitAngleTo(a, b float64) float64 {
	return wrapModF(b-a+math.Pi, 2*math.Pi) - math.Pi
}

// mitPrepAngle is where a G2 cell's centrosome pair waits: beside the nucleus, square to the
// axis its spindle will form on (whichever side is nearer where it was born).
func mitPrepAngle(birthPole float64, l mitLife) float64 {
	a := l.theta + math.Pi/2
	if math.Abs(mitAngleTo(birthPole, a)) > math.Pi/2 {
		a -= math.Pi
	}
	return a
}

// --- the cycle's curves (u is the fraction of a life) ---------------------------------------

// mitCond is chromatin condensation: threads in prophase, compact by prometaphase, unwinding
// again in telophase.
func mitCond(u float64) float64 {
	return smoothstep(mitProphase, 0.38, u) * (1 - smoothstep(0.70, 0.815, u))
}

// mitPoleDist is the poles' distance from the centre once the spindle has formed.
func mitPoleDist(u float64) float64 {
	return mitPoleMeta + (mitPoleEnd-mitPoleMeta)*smoothstep(0.58, 0.71, u)
}

// mitElong is the cell's lengthening through anaphase B and cytokinesis.
func mitElong(u float64) float64 { return smoothstep(0.585, 0.80, u) }

// mitFurrow is the cleavage furrow's depth: 1 when the bridge is cut.
func mitFurrow(u float64) float64 {
	return 0.93*smoothstep(0.625, 0.785, u) + 0.07*smoothstep(0.80, mitAbscission, u)
}

// mitSpindleOn reports whether a spindle stands at u (for Enter's poleward flux).
func mitSpindleOn(u float64) bool { return u >= 0.40 && u < 0.70 }

func mitosisReadout(st ambientState) string {
	u, life := mitClock(st.pos, st.drift)
	if st.event > 0 {
		if eu, _ := mitClock(st.eventPos, st.drift); mitSpindleOn(eu) {
			return "photoactivation · flux"
		}
		return "photoactivated tubulin"
	}
	switch {
	case u < mitSPhase:
		return "interphase · G1 · 2n = 8"
	case u < mitG2:
		return "S phase · copying DNA"
	case u < mitProphase:
		return "G2 · two centrosomes"
	case u < mitPrometa:
		return "prophase · condensing"
	case u < mitMetaphase:
		return fmt.Sprintf("prometaphase · %d/16 attached", mitAttached(mitLifeAt(life, 0, st.seed), u))
	case u < mitAnaphase:
		return "metaphase · 2n = 8 aligned"
	case u < mitTelophase:
		return "anaphase · chromatids apart"
	case u < mitCytokinesis:
		return "telophase · nuclei re-form"
	case u < mitAbscission-0.012:
		m := mitMotherAt(mitLifeAt(life-1, 0, st.seed), mitLifeAt(life, 0, st.seed), u)
		if f := m.sh.furrowDepth(); f < 0.9 {
			return fmt.Sprintf("cytokinesis · furrow %d%%", int(f*100+0.5))
		}
		return "cytokinesis · midbody"
	case u < mitAbscission+0.01:
		return "abscission"
	}
	return "G1 · two daughter cells"
}
