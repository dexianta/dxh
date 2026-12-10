package pixel

import "math"

// ---------------------------------------------------------------------------------------
// /pixel duel: a samurai and a wandering monk spar at the foot of the open space, small figures
// standing on the ground along its bottom edge, to the right of the conversation, on the row
// just above the HUD's (bio_duel_draw.go). The scene's note goes above them rather than in the
// corner beside the HUD (Motion.NoteCeiling). A sparse, quiet backdrop: a dim moon, a few
// stars and cherry petals drifting down.
//
// The cast is original. The samurai wears a pale kimono and an indigo hakama (the wide, pleated
// trousers), his hair in a topknot, the katana sheathed at his left hip, edge up. The monk is
// shaven-headed in an ochre robe and pale leggings, bare-fisted, iron guards (tekkō) on his
// forearms: they are what the blade meets, and why it throws sparks.
//
// Typing drives the fight, a move a keystroke: each time the distance typed passes another
// duelStepDots (about one keystroke's worth) a beat of the exchange is queued — one attacks,
// the other answers. An exchange opens with iai (the samurai draws and cuts in one motion);
// then the beats are kesa-giri (a diagonal cut from overhead, taken on the monk's crossed
// forearms), tsuki (a thrust he sweeps aside), kiri-age (a rising cut he stops low), his
// straight punches (the blade turns them aside, uke-nagashi), his front kick (the samurai steps
// back out of reach) and his high kick (the samurai ducks under it). The faster you type, the
// quicker the beats and the more often one fighter presses on with a combination. A beat plays
// out on the scene's own clock (the idle drift, which glides between ticks), so it never
// freezes mid-swing when typing stops.
//
// At rest they part: each steps back (zanshin, staying alert), the samurai flicks the blade
// (chiburi) and slides it home (nōtō), the monk bows over his palms, and they circle, shifting
// their footing together now and then, the samurai's hand to the hilt and back. The next
// exchange opens with iai again.
//
// Enter is the clash: the samurai lunges into a horizontal cut (drawing as he goes if the
// sword was sheathed) and the blade meets the monk's raised iron guard — a bright slash of
// light across the arena, a flash that leaves the two as silhouettes, a burst of sparks, then a
// beat of stillness while cherry petals scatter (those the slash crossed fall in halves), and
// they spring apart to their guards and rest. Nobody wins: the duel never ends.
//
// Details: the blade's tip leaves a curved streak when it moves fast, a kick leaves a faint
// one, feet raise dust where they land, and the hakama's legs flare with the stride.
//
// Variety (variety.go; none at seed 0, whose sequence of moves is fixed): each showing puts the
// moon somewhere else, lays out its own stars and petals, picks which side each fighter stands
// and which way the wind carries the petals; each exchange picks its own moves; each Enter
// throws its own sparks and petals.
//
// Liberties: a bare-fisted monk sparring with a samurai is this scene's invention, not a
// historical match; the blade turning fists and kicks aside is choreography (a real katana
// would cut); sparks from steel on iron are real, but a katana's hardened edge would chip
// rather than ring off iron again and again.

const (
	duelToast    = "✦ fighter · Kaito the samurai and Tetsu the monk spar, a move a keystroke · Enter is the clash"
	duelAnimated = false

	duelStepDots = 2.4  // distance typed per move (one keystroke from rest carries it about 2)
	duelFirst    = 0.2  // from rest, the first move comes this far into the next keystroke
	duelLag      = 3.0  // a move may queue if the one under way ends within this many ticks
	duelFast     = 0.6  // flat out, a move takes this share of its easy time
	duelQuiet    = 4.0  // ticks after a clash before typing starts another move
	duelKeep     = 6    // moves remembered (the one under way, the one queued, those before)
	duelCombo    = 0.12 // the chance one fighter presses on at rest pace…
	duelComboHot = 0.5  // …and how much more flat out

	// Variety salts (see variety.go).
	duelSaltMove   = 7101 // the sequence of moves
	duelSaltCircle = 7102 // circling
	duelSaltSide   = 7103 // which side each fighter stands
	duelSaltMoon   = 7104 // where the moon is
	duelSaltSky    = 7105 // the stars and the petals
	duelSaltWind   = 7106 // which way the wind carries the petals
	duelSaltSpark  = 7107 // sparks
	duelSaltBurst  = 7108 // the clash's petals
	duelSaltMid    = 7109 // where the pair stands in the arena
)

// duelMove is a beat of the exchange on the scene's clock (ticks shown).
type duelMove struct {
	kind    duelKind
	at, dur float64
	idx     int // its number, for per-move variety
}

func (m duelMove) end() float64 { return m.at + m.dur }

// duelBio remembers the moves typing has queued (and Enter's clash), and how far typing had
// got at the last tick. draw adds any move typed since (starting at that tick), exactly as the
// next advance will, so frames between ticks agree with what follows.
type duelBio struct {
	init    bool
	next    float64 // the distance typed at which the next move is due
	lastAt  float64 // the clock at the last tick
	lastVel float64 // the throttle then (sets a new move's pace and the chance of a combination)
	moves   [duelKeep]duelMove
	n       int
	count   int     // moves ever queued (the next one's number)
	quietTo float64 // no new move before this (the clash and its reset)
}

// duelClock is the scene's clock in ticks shown: the idle drift, which moves continuously.
func duelClock(st ambientState) float64 { return st.drift / IdleDrift }

func (s *duelBio) list() []duelMove { return s.moves[:s.n] }

func (s *duelBio) push(m duelMove) {
	if s.n == duelKeep {
		copy(s.moves[:], s.moves[1:])
		s.n--
	}
	s.moves[s.n] = m
	s.n++
}

// caught is s with the moves typed since the last tick queued: one each time the distance
// typed passes the next mark. At rest the mark sits just ahead of where typing stopped, so the
// next keystroke starts a move at once, and one keystroke (about 2.0 of distance) makes one.
func (s duelBio) caught(st ambientState) duelBio {
	if !s.init {
		s.init, s.next, s.lastAt, s.lastVel = true, st.pos+duelFirst, duelClock(st), st.vel
		return s
	}
	if st.pos-s.next > 4*duelStepDots { // typed elsewhere, or a long jump: only the last few count
		s.next = st.pos - 4*duelStepDots
	}
	for st.pos >= s.next {
		s.next += duelStepDots
		s.queue(st)
	}
	return s
}

// queue adds the next beat, starting at the last tick or when the one under way ends; it is
// dropped if a beat is already waiting, or during a clash.
func (s *duelBio) queue(st ambientState) {
	at := s.lastAt
	if at < s.quietTo {
		return
	}
	sheathed, hasPrev := true, s.n > 0
	var prev duelMove
	if hasPrev {
		prev = s.moves[s.n-1]
		if end := prev.end(); end > at {
			if end-at > duelLag {
				return
			}
			at = end
		}
		sheathed = at-prev.end() >= duelRestSafe
	}
	energy := smoothstep(0, MaxVel*0.85, s.lastVel)
	kind := duelChoose(s.count, prev.kind, hasPrev, sheathed, energy, st.mix(duelSaltMove))
	dur := float64(duelMoves[kind].dur * (1 - float64((1-duelFast)*energy)))
	s.push(duelMove{kind: kind, at: at, dur: dur, idx: s.count})
	s.count++
}

// duelChoose picks beat idx: iai to open an exchange; otherwise the other fighter answers the
// last beat, or — more often the faster you type — the same one presses on.
func duelChoose(idx int, prev duelKind, hasPrev, sheathed bool, energy float64, salt uint32) duelKind {
	if sheathed || !hasPrev {
		return duelIai
	}
	r := hash01(idx, salt)
	on := hash01(idx, salt+1) < duelCombo+float64(duelComboHot*energy)
	samurai := duelMoves[prev].samurai == on
	if samurai {
		cuts := [...]duelKind{duelKesa, duelTsuki, duelKiriage}
		i := min(2, int(r*3))
		if cuts[i] == prev {
			i = (i + 1) % 3
		}
		return cuts[i]
	}
	if on && prev == duelPunch {
		if r < 0.65 {
			return duelPunch2
		}
		return duelKick
	}
	blows := [...]duelKind{duelPunch, duelPunch, duelKick, duelHighKick}
	k := blows[min(3, int(r*4))]
	if k == prev && k != duelPunch {
		k = duelPunch
	}
	return k
}

func (s *duelBio) advance(st ambientState, tick int) {
	*s = s.caught(st)
	s.lastAt, s.lastVel = duelClock(st), st.vel
	if st.vel == 0 {
		s.next = st.pos + duelFirst
	}
}

// send is Enter: whatever is under way is cut short by the clash; queued beats are dropped.
func (s *duelBio) send(st ambientState, tick int) {
	*s = s.caught(st)
	now := duelClock(st)
	for s.n > 0 && s.moves[s.n-1].at >= now {
		s.n--
	}
	d := duelMoves[duelClash].dur
	s.push(duelMove{kind: duelClash, at: now, dur: d, idx: s.count + 131*int(hash01(st.eventKey(), 7130)*4096)})
	s.count++
	s.quietTo = now + d + duelQuiet
	// Enter's surge of speed coasts on for a couple of seconds: only a real keystroke after it
	// starts the next beat.
	s.next = math.Max(s.next, st.pos+duelCoast(st.vel)+duelFirst)
}

// duelCoast is how far the throttle carries the distance typed from speed v with no more keys.
func duelCoast(v float64) float64 {
	d := 0.0
	for v >= pixelStopVel {
		d += v
		v = float64(v*pixelFriction) - pixelDrag
	}
	return d
}

// view is the moves to draw now: those remembered, any typed since the last tick, and — for an
// Enter that came without a send (a preview) — its clash.
func (s *duelBio) view(st ambientState) []duelMove {
	v := s.caught(st)
	if st.event > 0 {
		at := duelClock(st) - float64(st.eventAge())
		has := false
		for _, m := range v.list() {
			has = has || (m.kind == duelClash && m.at >= at-1)
		}
		if !has {
			for v.n > 0 && v.moves[v.n-1].at >= at {
				v.n--
			}
			v.push(duelMove{kind: duelClash, at: at, dur: duelMoves[duelClash].dur, idx: 131 * int(hash01(st.eventKey(), 7130)*4096)})
		}
	}
	out := make([]duelMove, v.n)
	copy(out, v.moves[:v.n])
	return out
}

// duelPosesAt is the two poses at clock t: in a beat (from wherever they stood when it began),
// or resting after the last one (or, before any, circling).
func duelPosesAt(ms []duelMove, t float64, salt uint32) (s, m duelPose) {
	i := len(ms) - 1
	for i >= 0 && ms[i].at > t {
		i--
	}
	if i < 0 {
		return duelRestAt(t+duelRestCircle, salt)
	}
	mv := ms[i]
	if t >= mv.end() {
		return duelRestAt(t-mv.end(), salt)
	}
	fs, fm := duelPosesAt(ms[:i], mv.at, salt)
	return duelKeysAt(duelMoves[mv.kind].keys, (t-mv.at)/mv.dur, fs, fm)
}

// duelNow is what is happening at t: the beat under way (ok) and its phase, or the time since
// the last beat ended (rest; huge before any).
func duelNow(ms []duelMove, t float64) (mv duelMove, phase float64, ok bool, rest float64) {
	i := len(ms) - 1
	for i >= 0 && ms[i].at > t {
		i--
	}
	if i < 0 {
		return duelMove{}, 0, false, math.Inf(1)
	}
	if t < ms[i].end() {
		return ms[i], (t - ms[i].at) / ms[i].dur, true, 0
	}
	return ms[i], 0, false, t - ms[i].end()
}

func (s *duelBio) draw(c *dotCanvas, an spaceAnchor, st ambientState, tick int) {
	drawDuel(c, an, st, s.view(st))
}

// readout names the beat under way, or what the two are doing at rest.
func (s *duelBio) readout(st ambientState, tick int) string {
	mv, p, ok, rest := duelNow(s.view(st), duelClock(st))
	if ok {
		return duelMoveName(mv.kind, p)
	}
	return duelRestName(rest)
}

func duelMoveName(k duelKind, p float64) string {
	switch k {
	case duelIai:
		return "Kaito · iai, draw and cut"
	case duelKesa:
		return "Kaito · kesa-giri, on the iron"
	case duelTsuki:
		return "Kaito · tsuki, swept aside"
	case duelKiriage:
		return "Kaito · kiri-age, stopped low"
	case duelPunch:
		return "Tetsu · straight, turned aside"
	case duelPunch2:
		return "Tetsu · rear hand, parried"
	case duelKick:
		return "Tetsu · front kick, evaded"
	case duelHighKick:
		return "Tetsu · high kick, ducked"
	case duelClash:
		switch {
		case p < 0.12:
			return "clash"
		case p < 0.55:
			return "stillness"
		}
		return "they part"
	}
	return ""
}

func duelRestName(rest float64) string {
	switch {
	case rest < duelRestBack:
		return "stepping back"
	case rest < duelRestFlick:
		return "zanshin"
	case rest < 29.5:
		return "Kaito · chiburi"
	case rest < duelRestDone+3:
		return "Kaito · nōtō"
	}
	return "circling"
}
