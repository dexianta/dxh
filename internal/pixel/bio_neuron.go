package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel neuron: a cortical pyramidal neuron fires. Inputs land on spines all over its
// dendrites and spread, shrinking, towards the soma; when enough of them add up the membrane
// at the axon initial segment crosses threshold and an action potential leaps down the
// myelinated axon from node to node, invades the terminals and releases neurotransmitter
// across the clefts onto the spines of the next neuron. An oscilloscope low on the left
// records the membrane potential at the soma. Typing is the input: the faster you type, the
// more synapses fire and the faster the neuron fires (rate coding). Enter is a strong,
// synchronous input: a high-frequency burst, whose summed EPSPs make the next neuron fire.
//
// What it gets right:
//   - Direction: spikes start in the axon initial segment, just past the hillock (the lowest
//     threshold, densest Na⁺ channels) and run one way, to the terminals. The membrane they
//     have just crossed is refractory (shown trailing violet), so they cannot turn back.
//   - Saltatory conduction: myelin insulates the internodes, so the action potential is
//     regenerated only at the nodes of Ranvier (bright flares) while passive current runs
//     quickly and faintly through the internode ahead. The initial segment, the node gaps and
//     the terminal branches are unmyelinated.
//   - CNS myelin: a cortical pyramidal cell's axon is myelinated by oligodendrocytes
//     (Schwann cells myelinate peripheral nerves). One oligodendrocyte
//     myelinates internodes on many different axons: one process wraps this axon, the others
//     reach faint axons passing by.
//   - The waveform on the scope: rest at −70 mV, a kink at threshold (about −55 mV), a fast
//     upstroke overshooting to about +35 mV, a slower repolarisation, an after-
//     hyperpolarisation undershoot to about −78 mV, then back to rest. Just after a spike the
//     threshold is raised (relative refractory period), so spikes cannot come arbitrarily
//     close together. Inputs too weak or too spread out give sub-threshold EPSP bumps that
//     decay with the membrane time constant (~12 ms).
//   - Integration: EPSPs shrink as they spread passively along the dendrites, and the neuron
//     only fires when several sum in space and time. The spike also invades the soma from
//     the initial segment (back-propagation).
//   - Rate coding: a stronger stimulus raises the firing rate (up to ~45 Hz typing flat
//     out); it doesn't set the spike's size or speed: every spike is all-or-none and runs at
//     the same speed. Sustained firing adapts a little as a slow K⁺ current builds.
//   - Bursts: strong synchronous input drives spikes at 100–125 Hz; spikes late in a burst
//     come out slightly smaller, because Na⁺ channels haven't fully recovered from
//     inactivation, and a deeper AHP follows.
//
// Liberties taken: spontaneous firing (~12 Hz on the neuron's clock) is faster than a
// typical cortical pyramidal cell's few Hz, so the idle scene has something to show; one
// spike's EPSP in the next neuron (~9 mV) is larger than a real single connection's.
//   - The synapse: the spike opens Ca²⁺ channels in the boutons, vesicles fuse and release
//     transmitter, which crosses the cleft to receptors on dendritic spines and is then
//     cleared; the vesicle pool is refilled. One spike's EPSP in the next neuron stays below
//     threshold, but closely spaced ones summate (with short-term facilitation), so a burst
//     fires it while a single spike doesn't.
//   - Time is slowed: one tick (120 ms) stands for 2 ms of the neuron's life (60× slow
//     motion), so the scope, the EPSPs and the firing rates in the readout share one clock.
//     Conduction and the synapse are slowed much further: a real spike crosses an internode
//     in ~20 µs and the synaptic delay is under a millisecond; here a spike takes a tick per
//     node (about a second from hillock to terminals) and vesicles refill far faster than
//     real recycling, so you can follow every step.

const (
	neuronToast    = "✦ neuron · typing is its input — type faster, it fires faster · Enter fires a burst"
	neuronAnimated = true // the scope's sweep moves every tick

	nRest      = -7000 // membrane potentials in hundredths of a mV
	nThresh    = -5500
	nPeak      = 3500
	nTraceLen  = 256 // scope samples, two per tick
	nSpikeRing = 24
	nInputRing = 64
	nPrewarm   = 64 // ticks a never-stepped scene is shown already running
	nMsPerTick = 2  // the neuron's clock: 2 ms per 120 ms tick

	// A spike's journey in ticks from its start in the initial segment.
	nInternodes = 7
	nSites      = nInternodes + 1 // the initial segment, six nodes and the last heminode
	nATerm      = nSites          // the terminal branches are invaded
	nABouton    = nATerm + 1      // Ca²⁺ floods the boutons
	nAFuse      = nATerm + 2      // vesicles fuse
	nABind      = nATerm + 4      // transmitter reaches the receptors: the EPSP
	nAEnd       = nABind + 12     // nothing of it left to draw
	nRefill     = 16              // ticks to recycle a released vesicle
)

type neuronSpike struct {
	born int
	amp  int32 // peak potential
	used bool
}

type neuronInput struct {
	born, travel int
	tip          int
	from         float64 // where along the dendrite (from its tip, 0..1) the synapse is
	amp          int32
	strong       bool
	used         bool
}

// neuronBio is a small integrate-and-fire neuron with a spike template, adaptation and a
// raised threshold after each spike, fed by inputs that travel the dendrites, plus the next
// neuron's membrane. Potentials are integers so native and WebAssembly agree exactly.
type neuronBio struct {
	started bool
	seed    int
	now     int // ticks advanced

	v       int32 // membrane potential at the soma
	w       int32 // adaptation: a slow hyperpolarising current
	bonus   int32 // threshold raised after a spike (relative refractory period)
	sp      int   // half-step within a spike's template, -1 when none
	amp     int32 // this spike's peak
	plateau int   // half-steps of strong drive left (Enter)
	burst   int   // the most strong drive Enter's volley can build (half-steps; 0: 18)
	acc     int   // input accumulator (thousandths)
	volley  int   // tick of the next spontaneous volley

	hs    int // half-steps recorded
	trace [nTraceLen]int16

	spikes [nSpikeRing]neuronSpike
	nextSp int
	last   [3]int // ticks of the last three spikes (newest first)

	inputs [nInputRing]neuronInput
	nextIn int

	postV     int32
	postFired int

	geom *neuronGeom
}

func (s *neuronBio) start(st ambientState, withEvent bool) {
	*s = neuronBio{geom: s.geom}
	s.started = true
	s.seed = int(wrapModF(st.pos, 1<<20))
	s.v, s.postV = nRest, nRest
	s.sp = -1
	s.volley = 3
	s.postFired = -100
	s.last = [3]int{-1000, -1000, -1000}
	for i := range s.trace {
		s.trace[i] = nRest / 10
	}
	age := st.eventAge()
	for i := 0; i < nPrewarm; i++ {
		if withEvent && st.event > 0 && age > 0 && i == nPrewarm-age {
			s.send(st, 0)
		}
		s.advance(st, 0)
	}
	if withEvent && st.event > 0 && age == 0 {
		s.send(st, 0)
	}
}

// view is the state to draw: the live one, or (before the first tick) a scene already
// running for a few seconds with the same stimulus.
func (s *neuronBio) view(st ambientState) *neuronBio {
	if s.started {
		return s
	}
	tmp := &neuronBio{}
	tmp.start(st, true)
	return tmp
}

func (s *neuronBio) h(n int, salt uint32) float64 { return hash01(n*7919+s.seed, salt) }

func (s *neuronBio) addInput(tip int, from float64, travel int, amp int32, strong bool) {
	s.inputs[s.nextIn] = neuronInput{born: s.now, travel: travel, tip: tip, from: from, amp: amp, strong: strong, used: true}
	s.nextIn = (s.nextIn + 1) % nInputRing
}

func (s *neuronBio) advance(st ambientState, tick int) {
	if !s.started {
		s.start(st, false)
	}
	s.now++
	n := s.now
	drive := st.energy()

	// Inputs: a trickle at rest, a stream while typing.
	s.acc += 45 + int(1100*drive)
	for k := 0; s.acc >= 1000; k++ {
		s.acc -= 1000
		j := n*8 + k
		s.addInput(int(s.h(j, 5101)*997), 0.5*s.h(j, 5102), 5+int(s.h(j, 5103)*4), 300+int32(s.h(j, 5104)*150), false)
	}
	// Now and then a few inputs arrive together: a spontaneous volley, sometimes enough to fire.
	if n >= s.volley {
		size := 3 + int(s.h(n, 5111)*4)
		for k := 0; k < size; k++ {
			j := n*8 + 4 + k
			s.addInput(int(s.h(j, 5112)*997), 0.4*s.h(j, 5113), 6+int(s.h(j, 5114)*3), 470+int32(s.h(j, 5115)*120), false)
		}
		s.volley = n + 22 + int(s.h(n, 5116)*22)
	}
	// Inputs reaching the soma depolarise it.
	for i := range s.inputs {
		in := &s.inputs[i]
		if in.used && in.born+in.travel == n {
			s.v += in.amp
			if in.strong {
				most := 18
				if s.burst > 0 {
					most = s.burst
				}
				s.plateau = min(most, s.plateau+6)
			}
		}
	}
	for k := 0; k < 2; k++ {
		s.halfStep()
	}
	// The next neuron: each spike's transmitter arrives nABind ticks after it started;
	// closely spaced arrivals facilitate and summate.
	s.postV += (nRest - s.postV) / 5
	for i := range s.spikes {
		sp := s.spikes[i]
		if !sp.used || n-sp.born != nABind {
			continue
		}
		epsp := int32(900)
		for j := range s.spikes {
			if o := s.spikes[j]; o.used && o.born < sp.born && sp.born-o.born <= 8 {
				epsp += 220
			}
		}
		s.postV += epsp
	}
	if s.postV >= nThresh {
		s.postFired = n
		s.postV = -7600
	}
}

// halfStep advances the membrane 1 ms.
func (s *neuronBio) halfStep() {
	switch s.sp {
	case 0: // the upstroke overshoots…
		s.v = s.amp
		s.sp = 1
	case 1: // …falls back through zero…
		s.v = -4600
		s.sp = 2
	case 2: // …and undershoots: the after-hyperpolarisation
		s.v = -7700 - s.w/2
		s.sp = -1
		s.bonus = 2200
	default:
		target := nRest - s.w
		s.v += (target - s.v) / 12
		if s.plateau > 0 {
			s.v += 300 + 30*int32(s.plateau)
			s.plateau--
		}
		if s.v >= nThresh+s.bonus {
			amp := int32(nPeak)
			s.w += 260
			if s.now-s.last[0] <= 6 { // late in a burst the spikes come out a little smaller,
				amp = max(2700, s.amp-250) // and a deeper after-hyperpolarisation builds up
				s.w += 450
			}
			s.amp = amp
			s.v = max(s.v, nThresh+s.bonus+200) // the kink at threshold, then the upstroke
			s.sp = 0
			s.last = [3]int{s.now, s.last[0], s.last[1]}
			s.spikes[s.nextSp] = neuronSpike{born: s.now, amp: amp, used: true}
			s.nextSp = (s.nextSp + 1) % nSpikeRing
		}
	}
	s.bonus -= s.bonus / 7
	s.w -= s.w / 48
	s.trace[s.hs%nTraceLen] = int16(s.v / 10)
	s.hs++
}

// send is Enter: a strong, synchronous volley onto the proximal dendrites. Each Enter's
// volley lands on its own synapses and in its own pattern (seed 0 keeps the classic one):
// eleven inputs together, a bigger and more spread volley, a tight one, or a volley with a
// second wave behind it, so the bursts come out longer, shorter or in two.
func (s *neuronBio) send(st ambientState, tick int) {
	if !s.started {
		s.start(st, false)
	}
	ev := st.eventKey()*31 + s.now
	count, spread, late := 11, 2, 0
	s.burst = 0
	switch st.pick(5126, ev, 4) {
	case 1: // a bigger volley: a longer burst
		count, spread, s.burst = 13, 3, 26
	case 2: // a tight one: a short burst
		count, spread, s.burst = 10, 1, 16
	case 3: // a volley and a second wave: two bursts
		count, late, s.burst = 9, 6, 16
	}
	for k := 0; k < count+late; k++ {
		j := s.now*16 + 900 + k
		travel := 3 + int(s.h(j, st.mix(5123))*float64(spread))
		if k >= count { // the second wave, some 30 ms behind the first
			travel = 18 + int(s.h(j, st.mix(5123))*2)
		}
		s.addInput(int(s.h(j, st.mix(5121))*997), 0.3+float64(0.35*s.h(j, st.mix(5122))), travel, 260, true)
	}
}

func (s *neuronBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	if !s.geom.matches(c, an, st.seed) {
		s.geom = buildNeuronGeom(c, an, st.seed)
	}
	drawNeuron(c, s.geom, s.view(st))
}

// neuronMV formats a potential as "−70 mV" / "+35 mV".
func neuronMV(v int32) string {
	mv := int(math.Round(float64(v) / 100))
	switch {
	case mv < 0:
		return fmt.Sprintf("−%d mV", -mv)
	case mv > 0:
		return fmt.Sprintf("+%d mV", mv)
	}
	return "0 mV"
}

// rate is the firing rate from the last interspike interval, in the neuron's own time.
func (s *neuronBio) rate() int {
	isi := s.last[0] - s.last[1]
	if isi <= 0 || s.now-s.last[0] > isi {
		return 0
	}
	return int(math.Round(1000 / float64(isi*nMsPerTick)))
}

func (s *neuronBio) readout(st ambientState, tick int) string {
	v := s.view(st)
	since := v.now - v.last[0]
	hz := v.rate()
	switch {
	case v.sp >= 0 && v.sp <= 1 || since == 0:
		return neuronMV(v.amp) + " · spike"
	case hz >= 80:
		return fmt.Sprintf("burst · %d Hz", hz)
	case hz >= 20:
		return fmt.Sprintf("%d Hz · %s", hz, neuronMV(v.v))
	case since <= 3 && v.v < nRest:
		return neuronMV(v.v) + " · refractory"
	case v.v < nRest-300:
		return neuronMV(v.v) + " · undershoot"
	case v.v > nRest+250:
		return neuronMV(v.v) + " · rising"
	}
	return neuronMV(v.v) + " · resting"
}
