package pixel

import "math"

// The black hole's camera. Held steady at the iconic near-edge-on inclination (84.5°, rolled 6°
// clockwise) so the shadow, photon ring, lensed top arch and under-band stay monumental and
// calm rather than tilting into a flat ring. The lensing map is traced once per view size and
// cached in the memo.

const (
	bhHomeDeg  = 84.5 // the opening view
	bhCamStep  = 1.0  // degrees between traced maps (they sit on the half degree: 84.5°, 85.5°, …)
	bhCycle    = 90.0 // camera-clock units per lap (the clock runs IdleDrift a tick at rest: ≈ 4.5 min)
	bhCamBoost = 1.2  // typing runs the camera's clock up to 1 + bhCamBoost times as fast
	bhMemoMaps = 8
)

// bhLeg is one leg of the camera's lap: over a share of the lap it eases to an inclination
// (a hold when it is already there).
type bhLeg struct {
	share, deg float64
}

var bhJourney = [...]bhLeg{
	bhLegS(270, bhHomeDeg), // steady iconic near-edge-on view
}

// bhLegS is a leg lasting secs seconds at idle (a lap is 270 s).
func bhLegS(secs, deg float64) bhLeg { return bhLeg{share: secs / 270, deg: deg} }

// bhCamRate is how far the camera's clock runs in a tick: IdleDrift at rest, up to
// 1 + bhCamBoost times that typing flat out.
func bhCamRate(st ambientState) float64 {
	return IdleDrift * (1 + float64(bhCamBoost*st.energy()))
}

// bhCamPhase is how far round its lap a camera clock is, 0…1.
func bhCamPhase(cam float64) float64 { return wrapModF(cam/bhCycle, 1) }

// bhCamDeg is the camera's inclination (degrees) at a point of its lap.
func bhCamDeg(p float64) float64 {
	from := bhHomeDeg
	for _, l := range bhJourney {
		if p < l.share {
			t := p / l.share
			e := float64(t*t) * (3 - float64(2*t)) // smoothstep
			return from + float64((l.deg-from)*e)
		}
		p -= l.share
		from = l.deg
	}
	return from
}

// bhGridDeg is the inclination of map k (degrees): the grid sits on the half degree.
func bhGridDeg(k int) float64 { return float64(k)*bhCamStep + 0.5 }

// bhGridK is the map nearest an inclination (degrees).
func bhGridK(deg float64) int { return int(math.Round((deg - 0.5) / bhCamStep)) }

// bhGridRad is the inclination of map k (radians).
func bhGridRad(k int) float64 { return bhGridDeg(k) * math.Pi / 180 }

// bhGridRoll is the roll for map k: 6° clockwise at the opening view, drifting a few degrees
// further as the camera climbs (and back as it dips below the plane).
func bhGridRoll(k int) float64 {
	deg := -6 - float64(0.1*(bhHomeDeg-bhGridDeg(k)))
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

// bhCamStart is where a showing's camera lap starts (camera-clock units): always at the opening
// view, but somewhere in one of its two holds — early in the first, so the camera soon climbs
// towards face-on, or in the one before the dip, so its first move is below the disk's plane.
// The start stays clear of the holds' ends, where the inclination is exactly 84.5° and no map
// blends in. 0 (the classic lap) at seed 0.
func bhCamStart(seed uint32) float64 {
	if seed == 0 {
		return 0
	}
	hold := 0.0
	if varyPick(seed, 9090, 0, 2) == 1 {
		hold = 188.0 / 270 // the hold before the dip: the first five legs take 188 s of the 270
	}
	secs := 6.5 + float64(6*varyJitter(seed, 9091, 0)) // 0.5–12.5 s into the hold
	return float64(hold+secs/270) * bhCycle
}

// camNow is the camera's clock for this showing: the scene's clock from where its lap starts.
func (s *holeScene) camNow(st ambientState) float64 {
	if st.seed == 0 {
		return s.cam
	}
	return wrapModF(s.cam+bhCamStart(st.seed), bhCycle)
}

// bhCamera is where the camera is in this frame: between maps k and k+1, a share f of the way.
func bhCamera(cam float64) (deg float64, k int, f float64) {
	deg = bhCamDeg(bhCamPhase(cam))
	kf := (deg - 0.5) / bhCamStep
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

// advance traces ahead the maps the camera will need over the next few ticks, for the view last
// drawn: as many rows a tick as the camera's speed calls for (up to a map and a half), so draw
// never has to.
func (s *holeScene) advance(st ambientState, tick int) {
	s.cam = wrapModF(s.cam+bhCamRate(st), bhCycle)
	if !s.seen {
		return
	}
	cam := s.camNow(st)
	_, k, _ := bhCamera(cam)
	p := bhCamPhase(cam)
	dp := bhCamRate(st) / bhCycle // a tick of the camera's clock, now
	now := bhCamDeg(p)
	soon := bhCamDeg(wrapModF(p+float64(12*dp), 1))
	rate := math.Abs(bhCamDeg(wrapModF(p+dp, 1))-now) / bhCamStep // maps a tick
	want := []int{k, k + 1}
	lo, hi := k, k+1
	for _, kk := range [...]int{bhGridK(soon) - 1, bhGridK(soon), bhGridK(soon) + 1} {
		for kk < lo && len(want) < 6 {
			lo--
			want = append(want, lo)
		}
		for kk > hi && len(want) < 6 {
			hi++
			want = append(want, hi)
		}
	}
	h := s.view.h
	budget := h/6 + int(math.Ceil(float64(rate*float64(1.3*float64(h)))))
	budget = min(budget, 3*h/2)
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
