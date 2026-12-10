package pixel

import "math"

// Variety: small details that differ from one showing of a scene to the next, and from one
// Enter or one loop to the next: where a hot spot lights, the shape of a dust lane, which way
// a loop turns. A scene watched for an hour, or opened again tomorrow, shouldn't replay itself.
//
// Motion.Seed picks them. dxh rolls a seed at launch and a new one at each /pixel switch; the
// web gallery can set one per start. Seed 0 is the classic scene, exactly as it always was:
// every helper below returns its neutral value there, so tests and the replay check run on the
// classic frames.
//
// Variety is a pure function of the seed, a salt naming the detail, and an integer index (an
// event, a loop, an item), never of the continuous clock, so a frame drawn twice (20 fps draws
// several times a tick) is the same frame. Never vary what a note, readout or header states as
// fact (the hot spot's 43% of light speed, the pulsar's 1.337 s); vary phase, layout, order,
// counts and timing.

// varyBase folds the seed into a salt-sized hash (0 for seed 0).
func varyBase(seed uint32) uint32 {
	if seed == 0 {
		return 0
	}
	h := seed*0x9E3779B1 ^ 0x5BD1E995
	h ^= h >> 16
	h *= 0x85EBCA6B
	h ^= h >> 13
	if h == 0 {
		h = 1
	}
	return h
}

// vary is a jitter in [-1, 1) for the detail named salt at index idx: 0 at seed 0.
func (s ambientState) vary(salt uint32, idx int) float64 { return varyJitter(s.seed, salt, idx) }

// pick is one of n choices for the detail: 0 (the classic choice) at seed 0.
func (s ambientState) pick(salt uint32, idx, n int) int { return varyPick(s.seed, salt, idx, n) }

// chance reports whether the detail happens this time, with probability p: never at seed 0.
func (s ambientState) chance(salt uint32, idx int, p float64) bool {
	return varyChance(s.seed, salt, idx, p)
}

// mix reseeds a scene's own hash salt, so a layout drawn with hash01(i, salt) can come out
// differently: the salt unchanged at seed 0.
func (s ambientState) mix(salt uint32) uint32 { return varyMix(s.seed, salt) }

// eventKey is an integer naming the current Enter event, for per-event variety (it is fixed
// for the event's life: the distance typed when it fired).
func (s ambientState) eventKey() int { return int(math.Float64bits(s.eventPos) >> 20) }

// The same helpers for scene memory that holds the seed itself (the stateful skies).

func varyJitter(seed, salt uint32, idx int) float64 {
	if seed == 0 {
		return 0
	}
	return float64(2*hash01(idx, salt^varyBase(seed))) - 1
}

func varyPick(seed, salt uint32, idx, n int) int {
	if seed == 0 || n <= 1 {
		return 0
	}
	return min(n-1, int(float64(hash01(idx, salt^varyBase(seed)))*float64(n)))
}

func varyChance(seed, salt uint32, idx int, p float64) bool {
	if seed == 0 {
		return false
	}
	return hash01(idx, salt^varyBase(seed)) < p
}

func varyMix(seed, salt uint32) uint32 { return salt ^ varyBase(seed) }

// NextSeed is the seed for the next showing: a fresh one from the last, and 0 (classic) stays 0.
func NextSeed(seed uint32) uint32 {
	if seed == 0 {
		return 0
	}
	n := varyBase(seed ^ 0xA5A5A5A5)
	if n == 0 {
		n = 1
	}
	return n
}

// seedSkies hands the seed to the scenes whose memory steps outside a frame's state.
func (mo *Motion) seedSkies() {
	mo.nebula.seed = mo.Seed
	mo.jupiter.seed = mo.Seed
	mo.supernova.seed = mo.Seed
	mo.starlings.seed = mo.Seed
}
