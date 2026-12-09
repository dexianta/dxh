package pixel

import "fmt"

// ---------------------------------------------------------------------------------------
// /pixel slits: the double-slit experiment, one photon at a time. A green 532 nm laser,
// turned down until its photons arrive one by one, lights a barrier with two narrow slits.
// Beyond them the light's wave spreads from both slits at once: two families of circular
// wavefronts that cross and interfere, crests reinforcing along some directions and
// cancelling along others, so the ripples break into fans of bright rays and dark nodal
// lines. At the far end is the detector, seen face-on: each photon lands as one bright dot
// that dims to a lasting mark, at a place no one can predict — and slowly, out of what looks
// like noise, the stripes appear, exactly where the waves reinforce. A histogram builds along
// the detector's edge beside the curve it is heading for.
//
// At rest the laser trickles (about 20 photons a second); typing turns it up, so the
// pattern builds up to ten times faster. When a run is complete the shutter closes, the marks
// dissolve and a new run starts with red (633 nm) light, then violet (405 nm), then green
// again with the slits further apart — the fringe spacing follows λL/d each time. Enter
// slides crossed polarisers into the slits, horizontal over one and vertical over the other,
// so every photon carries a record of the slit it came through: the waves no longer
// interfere, the photons pile up with no fringes, and the stripes already on the detector
// sink to a ghost. After half a minute the polarisers slide out and the fringes go on
// building where they left off.
//
// What it gets right:
//   - Thomas Young showed light interfering in 1801–1803; the two-slit version is the one
//     in his 1807 Lectures. Bright fringes are where the paths from the two slits differ by
//     a whole number of wavelengths, dark ones by an odd number of half wavelengths.
//   - The pattern is built of single detections: G. I. Taylor (1909) photographed fringes in
//     light so feeble that his longest exposures ran to hundreds of hours, and they were as
//     sharp as in bright light. Each photon lands whole, at one spot, at random; only the
//     statistics follow the wave. A laser attenuated this far still emits at random
//     (Poisson) times, so this is "on average far less than one photon in flight"; true
//     one-photon-at-a-time interference was shown by Grangier, Roger and Aspect (1986), with
//     heralded photons from an atomic cascade in a Mach–Zehnder interferometer.
//   - Electrons do the same: Jönsson's double slits (1961), single-electron build-ups by
//     Merli, Missiroli and Pozzi (1974) and Tonomura et al. (1989, with an electron biprism
//     rather than slits), and by Bach et al. (2013) with real double slits and a movable mask.
//   - Where photons land: each slit is a row of coherent Huygens sources, and the screen's
//     brightness is |ψ₁+ψ₂|² at this geometry, computed by the same function that draws the
//     waves (so the moiré's bright rays point at the bright fringes). Far from the slits it
//     becomes the textbook I(θ) ∝ cos²(πd sinθ/λ) · sinc²(πa sinθ/λ): fringes λL/d apart
//     near the axis, under a single-slit envelope set by the slit width a alone (it dims
//     the outer fringes here).
//   - λ: 532 nm is a frequency-doubled Nd laser's green, 633 nm (632.8) the helium–neon's
//     red, 405 nm a gallium-nitride diode's violet; the fringes widen in proportion to λ,
//     and narrow when the slits move apart (the fourth run, d ×1.5).
//   - Which-path information destroys interference: with orthogonal polarisers over the
//     slits the two paths can be told apart, and orthogonally polarised light does not
//     interfere (Fresnel and Arago, 1819); the hits follow |ψ₁|²+|ψ₂|², the sum of the
//     single-slit patterns, with no fringes.
//
// What it stylises: nothing is to scale. Real slits are hundreds of wavelengths wide and
// apart with the screen millions of wavelengths away; here the slits are about a wavelength
// wide and six apart, the screen thirteen wavelengths off, so the fringes are computed in
// the near field of that geometry. The light's wave crawls (a third of a dot a tick) while
// photons keep landing; a run is a few thousand photons; and the detector, edge-on to the
// beam in reality, is turned face-on. With the polarisers in, the waves are drawn as a
// mixture — each wavefront leaves through one slit or the other — an illustration of the
// statistics (which are exact), not of the light's actual field.

const (
	slitsToast    = "✦ slits · typing turns the laser up — photons land faster · Enter marks which slit each takes"
	slitsAnimated = true // the waves glide and photons land every tick

	slitsFull     = 3200 // photons in a complete run
	slitsHold     = 36   // ticks the shutter stays shut between runs
	slitsDissolve = 40   // ticks a finished run's marks take to dissolve
	slitsFadeIn   = 12   // ticks the waves take to fill in (or clear) as the shutter opens (or shuts)
	slitsSlide    = 6    // ticks the polarisers take to slide in or out
	slitsWPTicks  = 260  // ticks the polarisers stay in after Enter (~31 s)
	slitsWPMax    = 2400 // photons a which-path exposure can hold
	slitsPrewarm  = 420  // ticks a never-stepped scene is shown already running
	slitsIdleRate = 2400 // photons per tick at rest, in thousandths
	slitsTypeRate = 24000
)

// slitsHit is one detected photon: where (across the screen, 0…65535 for −1…1; and across
// the detector band's depth, 0…255) and when.
type slitsHit struct {
	x    uint16
	z    uint8
	born int32
}

// slitsRun is one exposure: an apparatus, plain or with the polarisers in, and its hits.
type slitsRun struct {
	cfg   int
	wp    bool
	start int // tick the shutter opened
	end   int // tick it began to dissolve (0 while live)
	hits  []slitsHit
}

// slitsBio is the experiment: the main run building fringes, the which-path run while the
// polarisers are in, and finished runs dissolving.
type slitsBio struct {
	started bool
	seed    int
	now     int // ticks advanced
	acc     int // photons owed, in thousandths
	serial  int // photons fired so far (seeds where each lands)

	main   slitsRun
	side   slitsRun // the which-path exposure
	sideOn int      // tick the polarisers went in (0 = never)
	sideTo int      // tick they come out
	hold   int      // tick the main run completed and the shutter shut (0 = open)
	light  int      // how far the shutter is open, 0…slitsFadeIn (eased in and out a tick at a time)
	dShown float64  // the slits' spacing as drawn (slides to the next run's between runs)
	gone   [2]slitsRun

	tables slitsTables
	cache  *slitsCache
}

func (s *slitsBio) start(st ambientState, withEvent bool) {
	tables, cache := s.tables, s.cache
	*s = slitsBio{tables: tables, cache: cache, started: true}
	s.seed = int(wrapModF(st.pos, 1<<20))
	s.main = slitsRun{hits: make([]slitsHit, 0, slitsFull)}
	s.light, s.dShown = slitsFadeIn, slitsCfgs[0].d
	rest := st
	rest.vel, rest.event = 0, 0
	age := st.eventAge()
	for i := 0; i < slitsPrewarm; i++ {
		if withEvent && st.event > 0 && age > 0 && i == slitsPrewarm-age {
			s.send(rest, 0)
		}
		s.advance(rest, 0)
	}
	if withEvent && st.event > 0 && age == 0 {
		s.send(rest, 0)
	}
}

// ensure starts a never-stepped scene: already running, with a which-path exposure under way
// if Enter has just been pressed (a preview).
func (s *slitsBio) ensure(st ambientState) {
	if !s.started {
		s.start(st, true)
	}
}

// whichPath reports the polarisers in.
func (s *slitsBio) whichPath() bool { return s.sideOn > 0 && s.now < s.sideTo }

func (s *slitsBio) advance(st ambientState, tick int) {
	if !s.started {
		s.start(st, false)
	}
	s.now++
	n := s.now
	// The polarisers come out on time; the which-path run dissolves.
	if s.sideOn > 0 && n == s.sideTo {
		s.retire(&s.side)
		if s.hold > 0 {
			s.hold = n // a complete run waiting: shut the shutter properly now
		}
	}
	// A complete run: the shutter shuts, then reopens on the next apparatus.
	if s.hold > 0 && n-s.hold >= slitsHold && !s.whichPath() {
		next := (s.main.cfg + 1) % len(slitsCfgs)
		s.retire(&s.main)
		s.main = slitsRun{cfg: next, start: n, hits: make([]slitsHit, 0, slitsFull)}
		s.hold = 0
	}
	// The shutter eases open or shut; between runs, once it's dark, the slits slide.
	shut := s.hold > 0 && !s.whichPath()
	if shut {
		s.light = max(0, s.light-1)
	} else {
		s.light = min(slitsFadeIn, s.light+1)
	}
	d := slitsCfgs[s.main.cfg].d
	if shut && s.light == 0 {
		d = slitsCfgs[(s.main.cfg+1)%len(slitsCfgs)].d
	}
	s.dShown += clampF(d-s.dShown, -0.025, 0.025)
	for i := range s.gone {
		if g := &s.gone[i]; g.hits != nil && n-g.end > slitsDissolve {
			*g = slitsRun{}
		}
	}
	// Photons: a trickle at rest, a stream while typing.
	s.acc += slitsIdleRate + int(float64(slitsTypeRate*st.energy()))
	for s.acc >= 1000 {
		s.acc -= 1000
		run := &s.main
		if s.whichPath() {
			run = &s.side
		}
		if run == &s.main && s.hold > 0 || run == &s.side && len(run.hits) >= slitsWPMax {
			continue // the shutter is shut
		}
		s.fire(run)
		if run == &s.main && len(run.hits) >= slitsFull {
			s.hold = n
		}
	}
}

// fire lands one photon on run's detector, drawn from the screen's intensity.
func (s *slitsBio) fire(run *slitsRun) {
	k := s.serial*7919 + s.seed
	s.serial++
	x := s.tables.of(run.cfg, run.wp).sample(hash01(k, 6101))
	q := int(float64((x + 1) / 2 * 65535))
	run.hits = append(run.hits, slitsHit{
		x: uint16(max(0, min(65535, q))), z: uint8(hash01(k, 6102) * 256), born: int32(s.now),
	})
}

// retire sets a run dissolving.
func (s *slitsBio) retire(r *slitsRun) {
	if r.hits == nil {
		return
	}
	r.end = s.now
	slot := 0
	if s.gone[0].hits != nil && (s.gone[1].hits == nil || s.gone[1].end < s.gone[0].end) {
		slot = 1
	}
	s.gone[slot] = *r
	*r = slitsRun{}
}

// send is Enter: the polarisers slide in for a fresh which-path exposure (or stay in longer).
func (s *slitsBio) send(st ambientState, tick int) {
	if !s.started {
		s.start(st, false)
	}
	if s.whichPath() {
		s.sideTo = s.now + slitsWPTicks
		return
	}
	s.retire(&s.side)
	s.side = slitsRun{cfg: s.main.cfg, wp: true, start: s.now, hits: make([]slitsHit, 0, 512)}
	s.sideOn, s.sideTo = s.now, s.now+slitsWPTicks
}

func (s *slitsBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	s.ensure(st)
	drawSlits(c, an, st, s)
}

func (s *slitsBio) readout(st ambientState, tick int) string {
	s.ensure(st)
	if s.whichPath() {
		return "which-path on · no fringes"
	}
	cfg := slitsCfgs[s.main.cfg]
	switch {
	case s.hold > 0 && s.now-s.hold >= slitsFadeIn:
		next := slitsCfgs[(s.main.cfg+1)%len(slitsCfgs)]
		if next.far {
			return "next · slits 1.5× apart"
		}
		return fmt.Sprintf("next · λ %d nm", next.nm)
	case s.hold > 0:
		return slitsCount(len(s.main.hits)) + " · done"
	case s.main.start > 0 && s.now-s.main.start < 60:
		if cfg.far {
			return "new run · slits 1.5× apart"
		}
		return fmt.Sprintf("new run · λ %d nm", cfg.nm)
	}
	return fmt.Sprintf("%s · λ %d nm", slitsCount(len(s.main.hits)), cfg.nm)
}

// slitsCount formats a photon count: "1 photon", "1,204 photons".
func slitsCount(n int) string {
	switch {
	case n == 1:
		return "1 photon"
	case n >= 1000:
		return fmt.Sprintf("%d,%03d photons", n/1000, n%1000)
	}
	return fmt.Sprintf("%d photons", n)
}
