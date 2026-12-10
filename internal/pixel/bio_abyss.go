package pixel

import (
	"fmt"
	"math"
)

// ---------------------------------------------------------------------------------------
// /pixel abyss: the midnight zone, some 1,200 m down. Marine snow sifts through black water
// in three depths of parallax. Three jellies hang in it: a pale medusa trailing tentacles and
// frilly oral arms, a small hydromedusa further off, and a deep-red Atolla with its crown of
// short tentacles and one long one trailing. Every stroke of a bell sheds a vortex ring, and
// the plankton it sweeps through flash blue and fade. Now and then a siphonophore drifts past
// far behind, like a string of beads. Typing stirs the jellies: quicker strokes, shorter
// pauses, more sparks. Enter trips the Atolla's burglar alarm: light races round its bell and
// catches the snow around it. The readout is the depth and the water's temperature.
//
// The jellies swim by their own strokes (advance); their tentacles are drawn from the poses
// they remember, so each bend is where the bell's motion put it a moment ago. The world is
// fixed (the open area's half-height is 1) and mapped onto the screen at draw time, and the
// snow is dealt out over the screen itself, so a resize never moves anything.
//
// What it gets right:
//   - Jet propulsion: a bell swims by squeezing its ring of subumbrellar muscle, driving water
//     out of the bell. The jelly surges, then glides while the elastic mesoglea springs the
//     bell open again and it refills (the slow half of the stroke). Medusae are slightly denser
//     than seawater, so they sink slowly between strokes.
//   - Two ways to swim: the tall (prolate) hydromedusa is a jetter, a quick hard stroke and a
//     glide; the wide (oblate) medusa is a rower, a gentler stroke that gets a second push from
//     the stopping vortex as the bell refills (passive energy recapture).
//   - Vortex rings: each stroke sheds a ring vortex from the bell's margin, which travels back
//     behind the jelly and spreads. The sparks trace it.
//   - Tentacles stream behind and bunch together while a jelly surges, and drift out again as
//     it glides; a bend travels down them from the bell, so the tips lag.
//   - Stimulated bioluminescence: the plankton glow only when disturbed. Deep down the flashes
//     come more from zooplankton such as copepods than from the dinoflagellates that light up a
//     surface wake, and some copepods squirt a glowing cloud that lingers.
//   - The colour: deep-sea bioluminescence is mostly blue (~470–490 nm), the light seawater
//     absorbs least, and most deep-sea eyes are tuned to it.
//   - Red is for hiding: red light doesn't reach this depth and most animals here can't see
//     it, so the red Atolla is all but invisible. A red stomach also hides the glow of
//     luminous prey it has eaten.
//   - Atolla wyvillei: a coronate jelly with a deep coronal groove round its bell, a scalloped
//     margin of lappets, about twenty marginal tentacles and one far longer (hypertrophied)
//     trailing tentacle. Attacked, it sets off a "burglar alarm": pinwheels of blue light race
//     round its bell, which may startle the attacker or call in bigger predators to attack it.
//     Edith Widder's "e-jelly", a ring of LEDs mimicking the display, drew in the giant squid
//     of the first video of one in its deep-sea home (Ogasawara Islands, Japan, 2012).
//   - Marine snow: flakes of dead plankton, faecal pellets and mucus sinking tens of metres a
//     day, the deep sea's main food. It thins with depth as it's eaten on the way down, and
//     some of it glows with luminous bacteria.
//   - About 4 °C: typical of the open ocean at 1,000–1,500 m, cooling with depth.
//   - Siphonophores: colonies of specialised zooids along a stem, with a gas float and a
//     cluster of swimming bells at the front; many grow tens of metres long, and many glow.
//
// Liberties taken: the pale medusa is a composite. Frilly oral arms and a fringe of marginal
// tentacles belong to semaeostomes that mostly live shallower, and deep-sea bells are as often
// red or purple; it is drawn ghost-white so it reads in the dark. The bells' margins (and the
// tips of the Atolla's lappets) glow faintly all the time, where real photocytes mostly flash
// when touched. The Atolla's short tentacles are drawn curled up over its bell as a silhouette
// choice, and during its alarm it thrashes, stroke after stroke; the alarm runs about eight
// seconds. Nothing is lit down here: we see the jellies as if by an ROV's dim red lamp, and the
// alarm's light on the snow is brighter than it would be. One spark stands for many animals,
// each flashing for a fraction of a second. The frame is only a couple of metres tall, so the
// snow thinning towards its bottom exaggerates a change that takes hundreds of metres; the
// siphonophore's travelling wave of light is invented; the jellies keep their depth more tidily
// than real ones, and the camera's slow wander in depth (the readout) is ours.

const (
	abyssToast    = "✦ abyss · typing sets the jellies pulsing · Enter trips the Atolla's burglar alarm"
	abyssAnimated = true // the bells pulse and the sparks fade every tick

	abyssHist     = 128 // ticks of pose history each jelly keeps, for its tentacles to follow
	abyssRings    = 24  // vortex rings remembered
	abyssPrewarm  = 96  // ticks a never-stepped scene is shown already running
	abyssAlarmLen = 70  // ticks the burglar alarm runs (8.4 s)
	abyssCurrentX = 0.00012

	abyssMedusa  = 0 // the pale medusa (near)
	abyssHydro   = 1 // the small hydromedusa (far)
	abyssAtolla  = 2 // the red Atolla (mid-distance)
	abyssJellies = 3
)

// abyssKind is a jelly species: its build, its stroke and its place in the water. Lengths are
// world units (the open area's half-height is 1).
type abyssKind struct {
	scale        float64 // depth: 1 near; smaller is further away (dimmer)
	homeX, homeY float64
	r, h         float64 // bell radius at the margin and height, relaxed
	squeeze      float64 // how much narrower the bell is fully contracted
	stretch      float64 // how much taller
	tc, tr       float64 // contraction and refill, ticks
	rest         float64 // idle pause between strokes, ticks
	thrust       float64 // speed gained over a full contraction
	recapture    float64 // share of extra thrust as the bell refills (rowers)
	sink         float64 // speed gained per tick sinking
	drag         float64 // speed kept per tick
	phase        float64 // where in its stroke cycle it starts
}

var abyssKinds = [abyssJellies]abyssKind{
	abyssMedusa: {scale: 1, homeX: 0.3, homeY: -0.42, r: 0.2, h: 0.14, squeeze: 0.18, stretch: 0.2,
		tc: 6, tr: 17, rest: 20, thrust: 0.0048, recapture: 0.25, sink: 0.00013, drag: 0.92, phase: 30},
	abyssHydro: {scale: 0.55, homeX: -0.5, homeY: -0.56, r: 0.07, h: 0.12, squeeze: 0.25, stretch: 0.18,
		tc: 3, tr: 10, rest: 26, thrust: 0.0048, recapture: 0, sink: 0.00011, drag: 0.9, phase: 4},
	abyssAtolla: {scale: 0.8, homeX: -0.46, homeY: 0.44, r: 0.17, h: 0.09, squeeze: 0.16, stretch: 0.25,
		tc: 5, tr: 13, rest: 26, thrust: 0.0036, recapture: 0.15, sink: 0.00011, drag: 0.92, phase: 12},
}

// abyssPose is one jelly at one tick.
type abyssPose struct {
	x, y, vx, vy float64 // margin centre and velocity (world units, y down)
	tilt         float64 // the bell's axis from straight up, radians (positive leans right)
	c            float64 // contraction: 0 relaxed … 1 fully contracted
}

type abyssJelly struct {
	abyssPose
	q      float64 // ticks into the current stroke cycle
	tc, tr float64 // this stroke's contraction and refill (ticks), set as it begins
	amp    float64 // and how deep it is
	rest   float64 // this cycle's pause
	stroke int     // strokes so far
	hist   [abyssHist]abyssPose
}

// abyssRing is the vortex ring a stroke sheds, in the water's frame (the current carries it).
type abyssRing struct {
	born     int
	ox, oy   float64 // where it was shed, minus the water's drift at birth
	ax, ay   float64 // the swimming direction (unit); the ring travels the other way
	r        float64 // radius when shed
	travel   float64 // how far it goes
	scale    float64 // the jelly's depth
	strength float64
	used     bool
	src      int // which jelly shed it
}

// abyssBio is the deep-sea scene: three jellies swimming by their own strokes, the vortex
// rings they shed, and the Atolla's alarm.
type abyssBio struct {
	started bool
	now     int // ticks advanced

	j     [abyssJellies]abyssJelly
	rings [abyssRings]abyssRing
	next  int

	alarm   bool
	alarmAt int
	alarmLk abyssAlarmLook // how this alarm's light races round

	seed   uint32    // the showing it was set up for
	wander [2]uint32 // the salts of the jellies' slow wandering (a showing's paths)
}

// abyssAlarmLook is how one alarm plays: how many heads of light chase round the bell, which
// way, how fast (ticks a lap) and from where. The classic alarm is two heads racing one way
// round every 14 ticks.
type abyssAlarmLook struct {
	heads    int
	dir, lap float64
	from     float64 // radians
}

var abyssClassicAlarm = abyssAlarmLook{heads: 2, dir: 1, lap: abyssAlarmLap}

// abyssAlarmFor is Enter's alarm: each one races round its own way (seed 0: the classic one).
func abyssAlarmFor(st ambientState, n int) abyssAlarmLook {
	if st.seed == 0 {
		return abyssClassicAlarm
	}
	ev := st.eventKey()*7 + n
	lk := abyssAlarmLook{heads: 1 + st.pick(7111, ev, 3), dir: 1, lap: abyssAlarmLap * (1 + float64(0.2*st.vary(7112, ev))),
		from: float64(math.Pi * st.vary(7113, ev))}
	if st.chance(7114, ev, 0.4) {
		lk.dir = -1
	}
	return lk
}

func (s *abyssBio) start(st ambientState) {
	*s = abyssBio{started: true, seed: st.seed, wander: [2]uint32{st.mix(7101), st.mix(7102)}}
	for i := range s.j {
		k := abyssKinds[i]
		jl := &s.j[i]
		jl.x, jl.y = k.homeX, k.homeY
		jl.q = k.phase
		// A showing finds the far jellies at their own points in their strokes (the pale
		// medusa always opens just after one).
		if off := st.pick(7104, i, int(k.tc+k.tr+k.rest)); off != 0 && i != abyssMedusa {
			jl.q = wrapModF(k.phase+float64(off), k.tc+k.tr+k.rest)
		}
		jl.tc, jl.tr, jl.amp = k.tc, k.tr, 1
		jl.rest = k.rest
		for h := range jl.hist {
			jl.hist[h] = jl.abyssPose
		}
	}
	for i := 0; i < abyssPrewarm; i++ {
		s.step(st.energy())
	}
	// Open just after the pale medusa's stroke, its wake still sparkling.
	md := abyssKinds[abyssMedusa]
	for i := 0; i < 160 && s.j[abyssMedusa].q != md.tc+3; i++ {
		s.step(st.energy())
	}
}

// fresh reports a scene not yet set up for this showing.
func (s *abyssBio) fresh(st ambientState) bool { return !s.started || s.seed != st.seed }

// view is the state to draw: the live one, or (before the first tick) a scene already
// running for a few seconds with the same stimulus, alarm included.
func (s *abyssBio) view(st ambientState) *abyssBio {
	if !s.fresh(st) {
		return s
	}
	tmp := &abyssBio{}
	tmp.start(st)
	if st.event > 0 {
		tmp.alarm, tmp.alarmAt, tmp.alarmLk = true, tmp.now-st.eventAge(), abyssAlarmFor(st, 0)
	}
	return tmp
}

func (s *abyssBio) advance(st ambientState, tick int) {
	if s.fresh(st) {
		s.start(st)
	}
	s.step(st.energy())
}

func (s *abyssBio) send(st ambientState, tick int) {
	if s.fresh(st) {
		s.start(st)
	}
	s.alarm, s.alarmAt, s.alarmLk = true, s.now, abyssAlarmFor(st, s.now)
}

// alarmAge is the burglar alarm's age in ticks, or -1 when it isn't running.
func (s *abyssBio) alarmAge() int {
	if !s.alarm {
		return -1
	}
	if a := s.now - s.alarmAt; a >= 0 && a < abyssAlarmLen {
		return a
	}
	return -1
}

// abyssStroke is a stroke cycle's contraction q ticks in: a quick squeeze, a slower refill.
func abyssStroke(q, tc, tr float64) float64 {
	switch {
	case q < tc:
		u := math.Sin(q / tc * math.Pi / 2)
		return u * u
	case q < tc+tr:
		return 1 - float64(smoothstep(0, 1, (q-tc)/tr))
	}
	return 0
}

// step moves the scene one tick on.
func (s *abyssBio) step(energy float64) {
	s.now++
	n := float64(s.now)
	alarm := s.alarmAge()
	for i := range s.j {
		k := abyssKinds[i]
		jl := &s.j[i]
		thrash := i == abyssAtolla && alarm >= 0 // the alarm: it thrashes, stroke after stroke
		rate := 1 + float64(2.4*energy)          // typing shortens the pauses at once…
		if thrash {
			rate = 6
		}
		// Where it wants to be: its home, wandering slowly, a little higher when stirred up,
		// and clear of the others.
		tx := k.homeX + float64(0.2*(2*abyssNoise(float64(n*0.0021)+float64(float64(i)*17.3), s.wander[0])-1))
		ty := k.homeY + float64(0.12*(2*abyssNoise(float64(n*0.0017)+float64(float64(i)*5.1), s.wander[1])-1)) - float64(0.1*energy)
		ty = math.Max(ty, -0.8+float64(1.3*k.h)) // keep the bell clear of the top
		for o := range s.j {
			if o == i {
				continue
			}
			dx, dy := jl.x-s.j[o].x, jl.y-s.j[o].y
			if math.Abs(dx) < 0.36 && math.Abs(dy) < 0.5 {
				push := float64(0.5 * (0.36 - math.Abs(dx)))
				if dx < 0 {
					push = -push
				}
				tx += push
			}
		}
		// Steering: the bell leans towards where it wants to go (a stroke pushes along it).
		lean := clampF(float64(3*(tx-jl.x)), -0.42, 0.42)
		jl.tilt += float64((lean - jl.tilt) * 0.016)

		// The stroke cycle. Each stroke's shape is set as it begins (stirred up, it makes
		// quicker, shallower strokes), and its pause by how far above its depth it is.
		prev := jl.c
		switch {
		case jl.q < jl.tc+jl.tr:
			jl.q++
		case jl.y-k.h > -0.8 || thrash: // (no stroke while its bell is up against the top)
			jl.q += rate
		}
		if thrash && jl.rest > 3 {
			jl.rest = 3
		}
		if jl.q >= jl.tc+jl.tr+jl.rest {
			jl.q = 0
			jl.stroke++
			quick := 1 - float64(0.3*energy)
			jl.tc, jl.tr = math.Round(float64(k.tc*quick)), math.Round(float64(k.tr*quick))
			jl.amp = 1 - float64(0.4*energy)
			if thrash {
				jl.tc, jl.tr, jl.amp = 3, 7, 0.8
			}
			f := clampF(1+float64(7*(ty-jl.y)), 0.3, 3.2)
			jl.rest = float64(k.rest * f)
		}
		jl.c = float64(jl.amp * abyssStroke(jl.q, jl.tc, jl.tr))
		if jl.q >= jl.tc && jl.q-1 < jl.tc {
			s.shed(i, alarm >= 0, energy)
		}
		ux, uy := math.Sin(jl.tilt), -math.Cos(jl.tilt) // the swimming direction
		push := 0.0
		if d := jl.c - prev; d > 0 {
			push = float64(k.thrust * d)
		} else {
			push = float64(k.thrust * float64(-d*k.recapture))
		}
		jl.vx = float64(jl.vx*k.drag) + float64(push*ux) + float64(abyssCurrentX*(1-k.drag))
		jl.vy = float64(jl.vy*k.drag) + float64(push*uy) + k.sink
		jl.x += jl.vx
		jl.y += jl.vy
		jl.hist[s.now%abyssHist] = jl.abyssPose
	}
}

// shed releases a vortex ring from jelly i's margin as its stroke ends.
func (s *abyssBio) shed(i int, alarm bool, energy float64) {
	k := abyssKinds[i]
	jl := &s.j[i]
	ux, uy := math.Sin(jl.tilt), -math.Cos(jl.tilt)
	strength := 1 + float64(0.35*energy) // a hard stroke stirs more of them
	if alarm && i == abyssAtolla {
		strength = 1.25
	}
	if i == abyssHydro {
		strength *= 0.8
	}
	s.rings[s.next] = abyssRing{
		born: s.now,
		ox:   jl.x - float64(abyssCurrentX*float64(s.now)), oy: jl.y,
		ax: ux, ay: uy,
		r:      float64(k.r * (1 - k.squeeze)),
		travel: float64(k.r * 2.6),
		scale:  k.scale, strength: strength,
		used: true, src: i,
	}
	s.next = (s.next + 1) % abyssRings
}

// abyssNoise is noise1 written so that no multiply can fuse into an add (arm64 fuses them,
// WebAssembly can't): the jellies' wandering feeds their state, which must match exactly.
func abyssNoise(x float64, salt uint32) float64 {
	i := math.Floor(x)
	f := x - i
	a, b := hash01(int(i), salt), hash01(int(i)+1, salt)
	t := (1 - math.Cos(float64(f*math.Pi))) / 2
	return float64(a*(1-t)) + float64(b*t)
}

// pose is jelly i as it was back ticks ago (fractional: interpolated).
func (s *abyssBio) pose(i int, back float64) abyssPose {
	back = clampF(back, 0, abyssHist-2)
	b0 := math.Floor(back)
	f := back - b0
	a := s.j[i].hist[wrapMod(s.now-int(b0), abyssHist)]
	b := s.j[i].hist[wrapMod(s.now-int(b0)-1, abyssHist)]
	mix := func(p, q float64) float64 { return p + float64((q-p)*f) }
	return abyssPose{x: mix(a.x, b.x), y: mix(a.y, b.y), vx: mix(a.vx, b.vx), vy: mix(a.vy, b.vy), tilt: mix(a.tilt, b.tilt), c: mix(a.c, b.c)}
}

// depth is the Atolla's depth in metres: the camera holds near 1,200 m, wandering a little
// over the minutes, and the Atolla rises and sinks in front of it.
func (s *abyssBio) depth() float64 {
	cam := 1180 + float64(70*abyssNoise(float64(float64(s.now)*0.0004), 7103))
	return cam + float64(s.j[abyssAtolla].y*0.6)
}

func (s *abyssBio) readout(st ambientState, tick int) string {
	v := s.view(st)
	if v.alarmAge() >= 0 {
		return "Atolla's burglar alarm"
	}
	d := v.depth()
	t := 4.6 - float64((d-1000)*0.0028) // the open ocean's cooling with depth
	m := int(math.Round(d))
	return fmt.Sprintf("%d,%03d m · %.1f °C", m/1000, m%1000, t)
}
