package pixel

import (
	"fmt"
	"math"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------------------
// /pixel orbital: the hydrogen atom's electron, drawn as the cloud its wavefunction is. Each
// orbital is a fixed set of points sampled from |ψ|², so the density of dots is the
// probability of finding the electron there; the cloud turns as one solid object, tumbling
// slowly so its lobes swing towards you and away. A light sheet through the nucleus, facing
// you, lights the plane where the electron is likely, so the inside of the cloud shows. Lobes
// are coloured by the sign of ψ — amber where it is positive, azure where negative — and
// shaded by depth; a tiny proton sits at the centre. Empty shells inside the cloud are its
// radial nodes; empty planes and cones are its angular nodes.
//
// At rest it tours the orbitals, holding each for a while: 3d z², 4f z³, 3d xz, 4f xyz,
// 3d xy, 2p x, 3s, 4p z, 1s, 2p z, 2s, 3p z, and round again (a showing may open anywhere
// in the round). Between two, the atom is in a
// superposition a·ψ₁e^(−iE₁t/ħ) + b·ψ₂e^(−iE₂t/ħ) while the weights shift from one to the
// other, and its density beats — sloshes from side to side along the transition's dipole —
// at (E₂ − E₁)/h, slowed some 10¹⁵ times. Typing tumbles it faster and moves the tour on.
// Enter sends a photon at it, coloured by its real wavelength: the electron absorbs it and
// jumps to a higher orbital, holds there, then falls back and emits a photon of the same
// line. Enter again while it is excited sends a second photon of that line, which
// stimulates the emission: two identical photons leave together, the way a laser works. (An
// Enter while the atom is busy waits its turn: it stimulates the emission once the electron
// is excited, or fires a new photon when the last has gone.)
//
// What it gets right:
//   - ψ_nlm = R_nl(r)·Y_lm: R_nl = N (2r/n)^l e^(−r/n) L_(n−l−1)^(2l+1)(2r/n), normalised,
//     with the associated Laguerre polynomials; Y the real (cubic) harmonics — p x, d xy,
//     d x²−y², f xyz… — which are what chemists draw (they mix m = ±|m|, so the readout says
//     |m|). Distances are in Bohr radii, a₀ = 0.529 Å.
//   - Each cloud is |ψ|² itself: radius from the radial distribution r²R², direction from
//     |Y|², so its mean radius is ⟨r⟩ = (3n² − l(l+1))/2 a₀ (tested).
//   - n − l − 1 radial nodes (spheres) and l angular nodes (|m| planes through the axis and
//     l − |m| cones or planes across it): n − 1 nodes in all (tested numerically).
//   - E_n = −13.6 eV / n². Lines from the Rydberg formula 1/λ = R_H (1/n₁² − 1/n₂²), vacuum
//     wavelengths: Lyman (to n = 1) ultraviolet, 122 nm for Lyman α; Balmer (to n = 2)
//     visible — Hα 656 nm red, Hβ 486 nm blue-green, Hγ 434 nm violet; Paschen (to n = 3)
//     and Brackett (n = 4) infrared, 1876 nm and 4052 nm.
//   - Every step of the tour, and every photon, is an electric-dipole transition: Δl = ±1
//     with a non-zero angular matrix element ⟨ψ₁|r̂|ψ₂⟩ (tested). Steps within one shell
//     (2p → 2s, 3p → 3d) join states of equal energy (in the Schrödinger atom: fine structure
//     and the Lamb shift split them by ~10⁻⁵ eV), so those superpositions don't beat: they
//     lean into a hybrid and stay still.
//   - A superposition's density is |aψ₁ + bψ₂e^(−iφ)|² = a²ψ₁² + b²ψ₂² + 2abψ₁ψ₂ cos φ, drawn
//     exactly: the cross term is odd for Δl = ±1, so the charge oscillates as a dipole — which
//     is why the atom radiates — and the emitted photon leaves across that dipole, never
//     along it. The beat's real period is h/ΔE: 0.41 fs for 1s–2p, 2.2 fs for 2–3, 6.3 fs
//     for 3–4.
//   - Absorption takes the electron up (to a shell above, likelier the nearer it is);
//     emission returns it by the same line; stimulated emission sends out a twin of the
//     photon that triggered it, in the same direction.
//
// What it stylises: the beats are slowed ~10¹⁵× and their rates compressed (Lyman α really
// beats 15× faster than Paschen α, drawn ~2×); excited states live seconds, not nanoseconds.
// Each orbital is zoomed to fill the view (a 4p cloud is really ~10× wider than 1s), the zoom
// easing over each change; Enter's jumps zoom out at most 3×, so a far-excited atom swells
// past the frame, and a cloud magnified past the view is clipped softly to its disc. The
// light sheet — the bright section through the nucleus, facing you, that shows the nodes
// inside — is a way of looking, not a thing: its dots go as √|Ψ|² (lifting the faint parts),
// and in a change it exposes each state for its own density, easing a state in and out by
// its weight. In a change each part of the cloud is coloured by the sign of the state that
// dominates there (colouring by the turning phase would flash whole lobes at every beat).
// Photons favour the nearer shells a little less steeply than the real line strengths do.
// A photon is a short wave whose drawn wavelength grows with the real one (logarithmically)
// and whose colour is the line's; infrared and ultraviolet are given colours they don't have;
// the proton is drawn ~10⁵ times too big.

const (
	orbitalToast    = "✦ orbital · typing tumbles the atom through its orbitals · Enter fires a photon at it"
	orbitalAnimated = false
)

// The tour: each step is a dipole transition (Δl = ±1) to the next, and the last back to
// the first. It opens on 3d z² (the classic showing; others open at any station, see begin).
var orbTour = [...]orbState{
	{3, orbDz2}, {4, orbFz3}, {3, orbDxz}, {4, orbFxyz}, {3, orbDxy}, {2, orbPx},
	{3, orbS}, {4, orbPz}, {1, orbS}, {2, orbPz}, {2, orbS}, {3, orbPz},
}

// Pace, in ticks at rest (a tick is 120 ms): each orbital is held ~14 s, then the change to
// the next takes ~8 s. Typing runs the holds up to 4× faster and the changes only 1.25×
// (so the beats never strobe).
const (
	orbHold    = 118.0
	orbMove    = 66.0
	orbStation = orbHold + orbMove
	orbTourLen = orbStation * float64(len(orbTour))

	orbZoomLead = 50.0 // the zoom starts this long before a change
	orbZoomTail = 30   // Enter's jumps ease the zoom this much longer than the change

	orbHoldBoost = 3.0
	orbMoveBoost = 0.25
)

// Enter's photon, tick by tick.
const (
	orbJFlight = 14 // the photon flies in
	orbJAbsorb = 32 // the electron is lifted (and beats)
	orbJHold   = 84 // it stays excited…
	orbJEmit   = 32 // …then falls back (and beats), emitting a photon half way
	orbJOut    = 26 // the emitted photon flies out
)

// orbJump is Enter's story: a photon absorbed, the excited state, and its emission.
type orbJump struct {
	on       bool
	age      int      // ticks since Enter
	from, to orbState // the state it was lifted from, and to
	axis     int      // the transition dipole's axis (orbital frame: 0 x, 1 y, 2 z)
	tour0    float64  // where the tour was when Enter came…
	tourD    float64  // …and how far it settles (finishing or undoing a change) in the flight
	inAng    float64  // the direction the photon comes from (screen radians, y down)
	outAng   float64  // the direction the emitted photon leaves in
	emitAt   int      // the age the emission starts
	stim     bool     // a second photon has come to stimulate the emission…
	stimAt   int      // …at this age
	stimAng  float64  // …from this direction
	lineSeed int
}

// end is the age the jump is over: the emitted photon has left.
func (j orbJump) end() int { return j.emitAt + orbJEmit/2 + orbJOut }

// orbitalBio remembers where the tour is, Enter's jump, and the clouds it has sampled.
type orbitalBio struct {
	tour    float64 // ticks along the tour (wraps at orbTourLen)
	jump    orbJump
	pending bool    // an Enter waiting for the jump under way (to stimulate it, or start anew)
	pendPos float64 // …and its event's seed
	sent    bool    // the last Enter seen by send…
	sentPos float64 // …and its event position (never previewed)
	shots   int     // Enters seen (variety: each photon's line and direction)
	begun   bool    // the tour has been set at its opening station (variety, per showing)
	clouds  orbClouds
	dips    [orbKinds][orbKinds]orbDip
	zbuf    []int16
}

type orbDip struct {
	done, ok bool
	axis     int
}

// allowed caches orbAllowed by shape (the angular part decides).
func (s *orbitalBio) allowed(a, b orbState) (int, bool) {
	if dl := a.l() - b.l(); dl != 1 && dl != -1 {
		return 0, false
	}
	d := &s.dips[a.kind][b.kind]
	if !d.done {
		d.axis, d.ok = orbAllowed(a, b)
		d.done = true
	}
	return d.axis, d.ok
}

// --- the tour ------------------------------------------------------------------------------

// orbMix is what the atom is in: a, or a superposition moving from a to b (weight w = b² of
// b, relative phase phi, 0 when w = ½).
type orbMix struct {
	a, b orbState
	w    float64
	phi  float64
	axis int // the dipole's axis, for a change
	// The zoom eases from fitting za to fitting zb (weight zw) over a longer stretch than
	// the change itself, so a cloud that grows or shrinks tenfold does it gently; Enter's
	// jump scales that by (ja's fit → jb's fit, weight jw).
	za, zb orbState
	zw     float64
	ja, jb orbState
	jw     float64
}

func (m orbMix) single() bool { return m.w <= 0 }

// dominant is the state with the larger weight.
func (m orbMix) dominant() orbState {
	if m.w >= 0.5 {
		return m.b
	}
	return m.a
}

// tourAt is the tour at position t (ticks; wrapped here).
func (s *orbitalBio) tourAt(t float64) orbMix {
	t = wrapModF(t, orbTourLen)
	i := min(int(t/orbStation), len(orbTour)-1)
	f := t - float64(float64(i)*orbStation)
	a := orbTour[i]
	b := orbTour[(i+1)%len(orbTour)]
	if f < orbZoomLead { // the zoom from the last change is still settling
		prev := orbTour[(i+len(orbTour)-1)%len(orbTour)]
		zw := dnaSmooth(orbHold-orbZoomLead-orbStation, orbZoomLead, f)
		return orbMix{a: a, b: a, za: prev, zb: a, zw: zw}
	}
	zw := dnaSmooth(orbHold-orbZoomLead, orbStation+orbZoomLead, f)
	if f < orbHold {
		return orbMix{a: a, b: a, za: a, zb: b, zw: zw}
	}
	axis, _ := s.allowed(a, b)
	m := orbChange(a, b, (f-orbHold)/orbMove, orbBeats(a.n, b.n), axis)
	m.zw = zw
	return m
}

// orbChange is the superposition part p (0..1) of the way from a to b, beating k times.
func orbChange(a, b orbState, p, k float64, axis int) orbMix {
	p = clampF(p, 0, 1)
	w := dnaSmooth(0, 1, p)
	return orbMix{a: a, b: b, w: w, phi: float64(2*math.Pi*k) * (p - 0.5), axis: axis, za: a, zb: b, zw: w}
}

// orbHoldPhase is how far through the current hold the tour is (0..1), or −1 in a change.
func orbHoldPhase(t float64) float64 {
	t = wrapModF(t, orbTourLen)
	f := t - float64(math.Floor(t/orbStation)*orbStation)
	if f >= orbHold {
		return -1
	}
	return f / orbHold
}

// --- Enter --------------------------------------------------------------------------------

// newJump is the jump Enter starts from state st: the tour settles on the nearer orbital
// while the photon flies in, then the electron is lifted to a higher one by a dipole line.
// Variety salts (variety.go).
const (
	orbSaltStart = 0x0B801 // the station the tour opens at, per showing
	orbSaltShot  = 0x0B802 // each photon's line and direction, per Enter…
	orbSaltStim  = 0x0B803 // …and a stimulating photon's
	orbSaltTurn  = 0x0B804 // the atom's tumble: where it starts, per showing
	orbSaltSky   = 0x0B805 // the backdrop's specks, per showing
)

// begin sets the tour at the station a showing opens at. It runs once, before the first tick
// or frame.
func (s *orbitalBio) begin(st ambientState) {
	if !s.begun {
		s.tour, s.begun = s.at(st), true
	}
}

// at is the tour's place now, as begin would set it if nothing has yet (so the readout and the
// notes, which mustn't touch the scene, agree with the first frame): the first station (3d z²)
// at seed 0, else any of them, early in its hold.
func (s *orbitalBio) at(st ambientState) float64 {
	if s.begun || st.seed == 0 {
		return s.tour
	}
	return float64(float64(st.pick(orbSaltStart, 0, len(orbTour)))*orbStation) +
		float64(0.15*float64(st.vary(orbSaltStart, 1)+1)*orbHold)
}

// shotSeed varies an Enter's seed (from where it fired) by how many Enters came before, so
// photons fired without typing between still differ: unchanged at seed 0.
func (s *orbitalBio) shotSeed(st ambientState, seed int, salt uint32) int {
	return seed ^ st.pick(salt, s.shots, 1<<20)
}

func (s *orbitalBio) newJump(st ambientState) orbJump {
	seed := s.shotSeed(st, int(wrapModF(st.eventPos*7.31, 1<<20)), orbSaltShot)
	tour := s.at(st)
	j := orbJump{on: true, tour0: tour, emitAt: orbJFlight + orbJAbsorb + orbJHold, lineSeed: seed}
	m := s.tourAt(tour)
	j.from = m.dominant()
	if !m.single() {
		t := wrapModF(tour, orbTourLen)
		i := math.Floor(t / orbStation)
		target := float64(i*orbStation) + float64(0.75*orbHold) // back into the hold
		if m.w >= 0.5 {
			target = float64((i+1)*orbStation) + float64(0.25*orbHold) // on into the next
		}
		j.tourD = target - t
	}
	j.to, j.axis = s.pickTarget(j.from, seed)
	j.inAng = orbPhotonAngle(st, j.axis, hash01(seed, 6301), true)
	return j
}

// pickTarget chooses the orbital the photon lifts the electron to: a shell above (up to
// n = 5), one shell up likeliest, any shape a dipole line reaches.
func (s *orbitalBio) pickTarget(from orbState, seed int) (orbState, int) {
	// Roughly as the lines' strengths fall off (1s→2p : 3p : 4p : 5p is about
	// 1 : 0.19 : 0.07 : 0.03), a little flattened so the bluer Balmer lines show too.
	weight := [...]float64{0, 1, 0.35, 0.14, 0.06}
	const most = orbMaxN * int(orbKinds)
	var cands [most]orbState
	var ws [most]float64
	var axes [most]int
	n, total := 0, 0.0
	for up := from.n + 1; up <= orbMaxN; up++ {
		first := n
		for k := orbKind(0); k < orbKinds; k++ {
			to := orbState{up, k}
			if to.l() >= up {
				continue
			}
			if axis, ok := s.allowed(from, to); ok {
				cands[n], axes[n] = to, axis
				n++
			}
		}
		for i := first; i < n; i++ {
			ws[i] = weight[up-from.n] / float64(n-first)
			total += ws[i]
		}
	}
	if n == 0 {
		return from, 2
	}
	u := hash01(seed, 6302) * total
	for i := 0; i < n; i++ {
		if u < ws[i] {
			return cands[i], axes[i]
		}
		u -= ws[i]
	}
	return cands[n-1], axes[n-1]
}

// orbPhotonAngle is a photon's direction on screen (radians, y down): across the transition
// dipole as it's seen now (light travels across its electric field, and a dipole never
// radiates along its axis). Incoming photons come from the right-hand side, where the open
// space is in the TUI.
func orbPhotonAngle(st ambientState, axis int, u float64, incoming bool) float64 {
	rot := orbRotation(st)
	var ax [3]float64
	ax[axis] = 1
	X, Y, _ := rot.apply(ax[0], ax[1], ax[2])
	var ang float64
	if math.Hypot(X, Y) < 0.3 { // the dipole points at us: any direction is across it
		ang = float64((u - 0.5) * 2.2)
	} else {
		spread := 0.5
		if st.seed != 0 { // variety: up to ~30° off square to the dipole, not ~15°
			spread = 1.0
		}
		ang = math.Atan2(-Y, X) + math.Pi/2 + float64((u-0.5)*spread) // screen y runs down
	}
	if incoming {
		if math.Cos(ang) < 0 { // come from the right
			ang += math.Pi
		}
	} else if u < 0.5 {
		ang += math.Pi
	}
	return wrapModF(ang, 2*math.Pi)
}

// active is the jump to show: the one under way, or — if Enter came without a send (a
// preview) — one made up from the event.
func (s *orbitalBio) active(st ambientState) (orbJump, bool) {
	if s.jump.on {
		return s.jump, true
	}
	if st.event > 0 && !(s.sent && st.eventPos == s.sentPos) {
		j := s.newJump(st)
		j.age = st.eventAge()
		return j, true
	}
	return orbJump{}, false
}

// tourShown is the tour position on screen: during the photon's flight it settles from
// where Enter caught it.
func (j orbJump) tourShown() float64 {
	return j.tour0 + float64(j.tourD*dnaSmooth(0, orbJFlight, float64(j.age)))
}

// mixAt is the atom's state now: the tour's, or the jump's.
func (s *orbitalBio) mixAt(st ambientState) orbMix {
	j, ok := s.active(st)
	if !ok {
		return s.tourAt(s.at(st))
	}
	k := orbBeats(j.from.n, j.to.n) * orbJAbsorb / orbMove // the tour's beat rate
	base := s.tourAt(j.tourShown())
	// The jump's zoom rides on the tour's (which may itself be easing), from the photon's
	// approach to a while after the change, and back from before the emission to the end —
	// so it joins the tour's seamlessly at both ends.
	up := dnaSmooth(0, orbJFlight+orbJAbsorb+orbZoomTail, float64(j.age))
	back := float64(j.emitAt - orbZoomTail)
	if j.stim {
		back = float64(j.stimAt)
	}
	down := dnaSmooth(back, float64(j.end()), float64(j.age))
	var m orbMix
	switch a := j.age; {
	case a < orbJFlight:
		m = base
	case a < orbJFlight+orbJAbsorb:
		m = orbChange(j.from, j.to, float64(a-orbJFlight)/orbJAbsorb, k, j.axis)
	case a < j.emitAt:
		m = orbMix{a: j.to, b: j.to}
	case a < j.emitAt+orbJEmit:
		m = orbChange(j.to, j.from, float64(a-j.emitAt)/orbJEmit, k, j.axis)
	default:
		m = orbMix{a: j.from, b: j.from}
	}
	m.za, m.zb, m.zw = base.za, base.zb, base.zw
	m.ja, m.jb, m.jw = j.from, j.to, float64(up*(1-down))
	return m
}

// --- the scene interface -----------------------------------------------------------------

func (s *orbitalBio) advance(st ambientState, tick int) {
	s.begin(st)
	if j := &s.jump; j.on {
		j.age++
		if j.age == j.emitAt+orbJEmit/2 && !j.stim {
			j.outAng = orbPhotonAngle(st, j.axis, hash01(j.lineSeed, 6303), false)
		}
		if s.pending && j.stimulable() {
			s.pending = false
			j.stimulate(st, s.shotSeed(st, int(wrapModF(s.pendPos*5.17, 1<<20)), orbSaltStim))
		}
		if j.age >= j.end() {
			s.jump = orbJump{}
			if s.pending { // an Enter that came during the emission: a new photon
				s.pending = false
				st.eventPos = s.pendPos
				s.start(st)
			}
		}
		return
	}
	e := st.energy()
	speed := 1 + float64(orbHoldBoost*e)
	if orbHoldPhase(s.tour) < 0 {
		speed = 1 + float64(orbMoveBoost*e)
	}
	s.tour = wrapModF(s.tour+speed, orbTourLen)
}

func (s *orbitalBio) send(st ambientState, tick int) {
	s.begin(st)
	s.sent, s.sentPos = true, st.eventPos
	j := &s.jump
	switch {
	case !j.on:
		s.start(st)
	case j.stimulable():
		j.stimulate(st, s.shotSeed(st, int(wrapModF(st.eventPos*5.17, 1<<20)), orbSaltStim))
	default: // mid-flight, mid-change or emitting: it waits its turn (one at most)
		s.pending, s.pendPos = true, st.eventPos
	}
	s.shots++
}

// start begins a jump.
func (s *orbitalBio) start(st ambientState) {
	s.jump = s.newJump(st)
	s.tour = wrapModF(s.jump.tour0+s.jump.tourD, orbTourLen)
}

// stimulable reports the electron excited and waiting, with time for a second photon.
func (j *orbJump) stimulable() bool {
	return !j.stim && j.age >= orbJFlight+orbJAbsorb && j.age < j.emitAt-4
}

// stimulate sends a second photon of the same line, which stimulates the emission: two
// identical photons leave together, on its way.
func (j *orbJump) stimulate(st ambientState, seed int) {
	j.stim, j.stimAt = true, j.age
	j.stimAng = orbPhotonAngle(st, j.axis, hash01(seed, 6304), true)
	j.outAng = wrapModF(j.stimAng+math.Pi, 2*math.Pi)
	j.emitAt = j.age + orbJFlight
}

func (s *orbitalBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	s.begin(st)
	drawOrbital(c, an, st, s)
}

// orbReadoutMax is the longest readout (runes).
const orbReadoutMax = 28

func (s *orbitalBio) readout(st ambientState, tick int) string {
	if j, ok := s.active(st); ok {
		if r := j.readout(); r != "" {
			return r
		}
	}
	tour := s.at(st)
	m := s.tourAt(tour)
	if m.single() {
		if orbHoldPhase(tour) < 0.5 {
			return m.a.name() + " · " + m.a.quantum()
		}
		return m.a.name() + " · " + orbEV(orbEnergy(m.a.n))
	}
	head := m.a.name() + " → " + m.b.name()
	if m.a.n == m.b.n {
		return orbFit(head+" · same energy", head)
	}
	return orbFit(head+" · beat "+orbFS(orbBeatFS(m.a.n, m.b.n)), head)
}

// readout is the jump's line, or "" once it's over.
func (j orbJump) readout() string {
	line := orbLineName(j.from.n, j.to.n)
	up := j.from.name() + " → " + j.to.name()
	down := j.to.name() + " → " + j.from.name()
	switch a := j.age; {
	case a < orbJFlight:
		return "photon · " + line
	case a < orbJFlight+orbJAbsorb:
		return orbFit(up+" · "+line, up)
	case j.stim && a >= j.stimAt && a < j.emitAt:
		return "stimulated emission"
	case a < j.emitAt:
		return fmt.Sprintf("%s · excited · n=%d", j.to.name(), j.to.n)
	case a < j.end():
		if j.stim {
			return orbFit(down+" · 2 × "+line, down+" · "+line, down)
		}
		return orbFit(down+" · "+line, down)
	}
	return ""
}

// orbFit is the first of the readouts that fits.
func orbFit(options ...string) string {
	for _, o := range options {
		if utf8.RuneCountInString(o) <= orbReadoutMax {
			return o
		}
	}
	return options[len(options)-1]
}

func orbEV(e float64) string { return fmt.Sprintf("E = −%.2f eV", math.Abs(e)) }

// orbFS formats a beat's period: "0.41 fs", "2.2 fs".
func orbFS(fs float64) string {
	if fs < 1 {
		return fmt.Sprintf("%.2f fs", fs)
	}
	return fmt.Sprintf("%.1f fs", fs)
}
