package pixel

import "math"

// The black hole's camera. A Schwarzschild hole with a thin disk looks the same from every
// direction round the disk's axis, so the only way to see it from another angle is to change
// the inclination: the camera rises slowly from the near-edge-on view (84.5°, where it opens and
// lingers), through 60°, to 20° — nearly face-on, where the arcs over and under the shadow merge
// into one glowing ring round it, brighter on the side coming towards us (sin 20° still gives a
// crescent), the look of the Event Horizon Telescope's M87* — and back down, then dips a little below the disk's plane (96°, the mirror
// view: the band crosses above the middle and the big arc hangs underneath) and returns. The roll
// drifts gently with it. Each leg eases in and out (smootherstep).
//
// The journey runs on its own clock, idle drift with a nudge from typing: a whole lap takes about
// fifteen minutes at rest. Only the per-dot lensing map depends on the camera; it is traced on a
// grid of inclinations every bhCamStep, ahead of time and a few rows per tick (advance), and the
// frame blends the two nearest maps dot by dot — each dot swaps from one to the next at its own
// fixed moment as the camera passes between them, so the picture glides rather than steps.

const (
	bhHomeDeg  = 84.5  // the opening view
	bhCamStep  = 0.5   // degrees between traced maps
	bhCycle    = 300.0 // drift units per camera lap (≈ 15 min idle)
	bhCamType  = 0.008
	bhMemoMaps = 6
)

// bhLeg is one leg of the camera's lap: over a share of the lap it eases to an inclination
// (a hold when it is already there).
type bhLeg struct {
	share, deg float64
}

var bhJourney = [...]bhLeg{
	{0.18, 84.5}, // hold: the iconic view
	{0.11, 60},
	{0.05, 60}, // hold
	{0.12, 20},
	{0.11, 20}, // hold: face-on, the ring
	{0.16, 84.5},
	{0.07, 84.5}, // hold
	{0.05, 90},   // easing through exactly edge-on, where the band vanishes and flips
	{0.05, 96},   // just below the disk's plane: the mirror view
	{0.03, 96},   // hold
	{0.04, 90},
	{0.03, 84.5}, // home
}

// bhCamPhase is how far round its lap the camera is, 0…1.
func bhCamPhase(st ambientState) float64 {
	return wrapModF((st.drift+float64(st.pos*bhCamType))/bhCycle, 1)
}

// bhCamDeg is the camera's inclination (degrees) at a point of its lap.
func bhCamDeg(p float64) float64 {
	from := bhHomeDeg
	for _, l := range bhJourney {
		if p < l.share {
			t := p / l.share
			e := float64(t*t) * float64(t*(10+float64(t*(float64(6*t)-15)))) // smootherstep
			return from + float64((l.deg-from)*e)
		}
		p -= l.share
		from = l.deg
	}
	return from
}

// bhGridRad is the inclination of map k (radians).
func bhGridRad(k int) float64 { return float64(k) * (math.Pi / 360) }

// bhGridRoll is the roll for map k: 6° clockwise at the opening view, drifting a few degrees
// further as the camera climbs (and back as it dips below the plane).
func bhGridRoll(k int) float64 {
	deg := -6 - float64(0.1*(bhHomeDeg-float64(k)*bhCamStep))
	return deg * (math.Pi / 180)
}

// bhGridLook is the scale, exposure and photon-ring width for map k. Climbing towards face-on,
// the disk's bright inner ring opens out to ~15 M all round, so the camera backs off (to 0.62×
// at 20°), and the exposure steepens (γ from 0.55 to 0.9) so the faint outer disk, now seen
// whole, recedes and the ring stands out. Seen from above, the image of the disk made by light
// that went once round the hole is a little wider than edge-on (to ~0.7 M outside b_c rather
// than 0.3), and it is all drawn as the photon ring's thread. At the opening view all three are
// exactly as before.
func bhGridLook(v bhView, k int) (s, gamma, ringW float64) {
	c := math.Abs(math.Cos(bhGridRad(k)))
	open := math.Max(0, c-math.Cos(bhIncl)) / (1 - math.Cos(bhIncl)) // 0 edge-on … 1 face-on
	return v.s / (1 + float64(0.6*open)), bhToneGamma + float64(0.35*open), 0.3 + float64(0.4*open)
}

// bhCamera is where the camera is in this frame: between maps k and k+1, a share f of the way.
func bhCamera(st ambientState) (deg float64, k int, f float64) {
	deg = bhCamDeg(bhCamPhase(st))
	kf := deg / bhCamStep
	k = int(math.Floor(kf))
	f = kf - float64(k)
	if f < 1e-9 {
		f = 0
	}
	return deg, k, f
}

// bhPick is whether dot d shows map k+1 rather than map a (map k) when the camera is f of the
// way between them: each dot has its own fixed moment to swap, so the picture dissolves from
// one to the next.
func bhPick(a *bhMap, d int, f float64) bool {
	return hash01(d, 7451) < f
}

// lensAt returns map k for view v, finishing (or tracing) it if need be.
func (s *holeScene) lensAt(v bhView, k int) *bhMap {
	s.uses++
	for _, m := range s.memo {
		if m != nil && m.v == v && m.k == k {
			s.traced += m.finish()
			m.used = s.uses
			return m
		}
	}
	m := bhReuseMap(s.victim(), v, k)
	s.traced += m.finish()
	m.used = s.uses
	s.keep(m)
	return m
}

// slot is where the next map goes: an empty place, else the map used longest ago.
func (s *holeScene) slot() int {
	slot := 0
	for i, o := range s.memo {
		if o == nil {
			return i
		}
		if o.used < s.memo[slot].used {
			slot = i
		}
	}
	return slot
}

// victim is the map the next one will replace (nil if there's room), for its storage. The maps
// a frame is drawing from were just used, so they are never the victim.
func (s *holeScene) victim() *bhMap {
	if s.memo[0] == nil {
		return nil
	}
	return s.memo[s.slot()]
}

// keep stores a map in the memo, in place of the one used longest ago.
func (s *holeScene) keep(m *bhMap) {
	i := s.slot()
	if s.memo[i] != nil && s.memo[i].at == nil {
		s.memo[i] = m // the victim, its storage now m's
		return
	}
	s.memo[i] = m
}

// advance traces, a few rows a tick, the maps the camera will need next for the view last drawn.
func (s *holeScene) advance(st ambientState, tick int) {
	if !s.seen {
		return
	}
	_, k, _ := bhCamera(st)
	ahead := bhCamDeg(wrapModF(bhCamPhase(st)+0.004, 1))
	want := []int{k, k + 1}
	if ahead >= float64(k+1)*bhCamStep {
		want = append(want, k+2)
	} else if ahead < float64(k)*bhCamStep {
		want = append(want, k-1)
	}
	budget := s.view.h / 3 // rows of tracing per tick
	for _, kk := range want {
		var m *bhMap
		for _, o := range s.memo {
			if o != nil && o.v == s.view && o.k == kk {
				m = o
			}
		}
		s.uses++
		if m == nil {
			m = bhReuseMap(s.victim(), s.view, kk)
			s.keep(m)
		}
		m.used = s.uses // wanted: keep it
		budget -= m.buildRows(budget)
		if budget <= 0 {
			return
		}
	}
}
