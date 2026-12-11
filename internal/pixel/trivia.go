package pixel

// Trivia: a short note on what a scene is showing. While something notable is happening (the
// black hole's hot spot, a falcon among the starlings) the note explains it; otherwise, now and
// then, one of the scene's always-visible features takes a turn, and in between the sky is
// left quiet.
//
// To add a scene's notes: give its case in Trivia the note for whatever event is on screen
// now ("" when none) and its standing notes. Keep each note about 150 characters or fewer, in
// plain words, accurate, and about what the viewer can see.

const (
	triviaEvery = 375 // ticks (45s) from one standing note to the next…
	triviaShown = 125 // …of which a note shows for the first 15s
)

// triviaRead is the least time an event note stays up, so one that flashes by with Enter
// (about 2s) can still be read: ticks, 8.4s.
const triviaRead = 70

// triviaHeld is the event note on show and when it went up.
type triviaHeld struct {
	scene       Scene
	note        string
	since, seen int // the tick it went up, the tick it was last on screen
}

// Trivia is the note for what the scene shows right now, or "" for none.
func (mo *Motion) Trivia(scene Scene) string {
	event, standing := mo.triviaNow(scene)
	if event != "" {
		return event
	}
	return standing
}

// TriviaNote is the note to show: what the scene shows right now, except that an event note,
// once up, stays up for triviaRead ticks, even if its event is over sooner or another event
// note comes along; that one waits its turn.
func (mo *Motion) TriviaNote(scene Scene) string {
	if mo.reading(scene) {
		return mo.held.note
	}
	event, standing := mo.triviaNow(scene)
	if event != "" {
		return event
	}
	return standing
}

// reading reports whether the scene's held event note still has reading time left.
func (mo *Motion) reading(scene Scene) bool {
	h := mo.held
	return h.scene == scene && h.note != "" && mo.Tick-h.since < triviaRead
}

// holdTrivia keeps track, once a tick, of the event note on show, for TriviaNote: the live one
// goes up unless another still has reading time; one that comes back after a gap counts anew.
func (mo *Motion) holdTrivia(scene Scene) {
	event, _ := mo.triviaNow(scene)
	if event == "" {
		return
	}
	h := &mo.held
	switch {
	case h.scene == scene && h.note == event && h.seen >= mo.Tick-1: // still on
	case h.scene == scene && h.note == event, !mo.reading(scene): // back after a gap, or a new turn
		*h = triviaHeld{scene: scene, note: event, since: mo.Tick}
	default: // another note is still being read
		return
	}
	h.seen = mo.Tick
}

// triviaNow is the scene's event note ("" when none) and the standing note due now ("" when
// it's the sky's turn to be quiet).
func (mo *Motion) triviaNow(scene Scene) (string, string) {
	st := mo.state(scene)
	var event string
	var standing []string
	switch scene {
	case SceneHole:
		event, standing = mo.hole.trivia(st, mo.Tick), holeNotes
	case SceneStarlings:
		event, standing = starlingsTrivia(&mo.starlings), starlingsNotes
	case SceneWarp:
		event, standing = triviaWarp(mo, st)
	case SceneEuropa:
		event, standing = triviaEuropa(mo, st)
	case SceneQuasar:
		event, standing = triviaQuasar(mo, st)
	case SceneSupernova:
		event, standing = triviaSupernova(mo, st)
	case ScenePulsar:
		event, standing = triviaPulsar(mo, st)
	case SceneBinary:
		event, standing = triviaBinary(mo, st)
	case SceneComet:
		event, standing = triviaComet(mo, st)
	case SceneJupiter:
		event, standing = triviaJupiter(mo, st)
	case SceneSaturn:
		event, standing = triviaSaturn(mo, st)
	case SceneEarth:
		event, standing = triviaEarth(mo, st)
	case SceneNebula:
		event, standing = triviaNebula(mo, st)
	case SceneCollision:
		event, standing = triviaCollision(mo, st)
	case SceneTransit:
		event, standing = triviaTransit(mo, st)
	case SceneGalaxy:
		event, standing = triviaGalaxy(mo, st)
	case SceneNeon:
		event, standing = triviaNeon(mo, st)
	case SceneAurora:
		event, standing = triviaAurora(mo, st)
	case SceneRain:
		event, standing = triviaRain(mo, st)
	case SceneShore:
		event, standing = triviaShore(mo, st)
	case ScenePond:
		event, standing = triviaPond(mo, st)
	case SceneEmbers:
		event, standing = triviaEmbers(mo, st)
	case SceneIcefish:
		event, standing = triviaIcefish(mo, st)
	case SceneRocket:
		event, standing = triviaRocket(mo, st)
	case SceneSnow:
		event, standing = triviaSnow(mo, st)
	case SceneCurrents:
		event, standing = triviaCurrents(mo, st)
	case SceneFireflies:
		event, standing = triviaFireflies(mo, st)
	case SceneDNA:
		event, standing = triviaDna(mo, st)
	case SceneNeuron:
		event, standing = triviaNeuron(mo, st)
	case SceneMitosis:
		event, standing = triviaMitosis(mo, st)
	case ScenePhysarum:
		event, standing = triviaPhysarum(mo, st)
	case SceneTuring:
		event, standing = triviaTuring(mo, st)
	case SceneAnts:
		event, standing = triviaAnts(mo, st)
	case SceneAbyss:
		event, standing = triviaAbyss(mo, st)
	case SceneATP:
		event, standing = triviaAtp(mo, st)
	case ScenePhage:
		event, standing = triviaPhage(mo, st)
	case SceneChromatin:
		event, standing = triviaChromatin(mo, st)
	case SceneOrbital:
		event, standing = triviaOrbital(mo, st)
	case SceneAntenna:
		event, standing = triviaAntenna(mo, st)
	case SceneLorenz:
		event, standing = triviaLorenz(mo, st)
	case SceneMandelbrot:
		event, standing = triviaMandelbrot(mo, st)
	case SceneJulia:
		event, standing = triviaJulia(mo, st)
	case SceneApollonian:
		event, standing = triviaApollonian(mo, st)
	case ScenePenrose:
		event, standing = triviaPenrose(mo, st)
	case ScenePrimes:
		event, standing = triviaPrimes(mo, st)
	case SceneSunflower:
		event, standing = triviaSunflower(mo, st)
	case SceneFourier:
		event, standing = triviaFourier(mo, st)
	case SceneZeta:
		event, standing = triviaZeta(mo, st)
	case SceneHopf:
		event, standing = triviaHopf(mo, st)
	case SceneTesseract:
		event, standing = triviaTesseract(mo, st)
	case SceneChirp:
		event, standing = triviaChirp(mo, st)
	}
	if len(standing) == 0 || mo.Tick%triviaEvery >= triviaShown {
		return event, ""
	}
	return event, standing[(mo.Tick/triviaEvery)%len(standing)]
}

const holeSpotNote = "Hot spot: gas your message lit, circling at 43% of light speed. It flares white as it swings towards you (Doppler beaming), and gravity shows it up to three times."

var holeNotes = []string{
	"The black disc is the shadow: any light aimed inside it falls in. It's 2.6 times wider than the event horizon itself.",
	"The thin ring hugging the shadow is light that circled the hole once or twice before escaping towards you: the photon ring.",
	"The big arc over the top is the far side of the disk. Gravity bends its light up over the hole; in flat space it would be hidden.",
	"The right side is brighter: that gas comes towards you at up to half the speed of light, which boosts its light (Doppler beaming).",
	"The disk stops at three times the horizon's radius, the innermost stable orbit. Any closer, gas can't orbit and plunges straight in.",
	"Light climbing out of the hole's gravity loses energy, so the inner disk looks redder and cooler than it really is.",
}

// trivia is the black hole's event note: the hot spot while it's alight.
func (s *holeScene) trivia(st ambientState, tick int) string {
	if len(s.spots(st, tick)) > 0 {
		return holeSpotNote
	}
	return ""
}

var starlingsNotes = []string{
	"Each starling keeps pace with its seven or so nearest neighbours, however far away they are. That's how thousands move as one.",
	"A murmuration is less a ball than a thin, folding sheet. Where the sheet turns edge-on or folds over itself, you see the dark bands.",
	"Murmurations can hold hundreds of thousands of birds. Why they do it isn't settled: safety from falcons, warmth, or showing others the roost.",
}

// starlingsTrivia is the starlings' event note: a falcon's dive, the evening's arrival, the
// flock going down to roost.
func starlingsTrivia(f *flock) string {
	f.ensure()
	u := f.phase()
	switch {
	case f.falcon > 0:
		return "A peregrine is diving. Birds near it veer away, and the wave of alarm crosses the flock faster than the birds themselves fly."
	case u < murGather:
		return "At dusk, starlings fly in from miles around in small groups and merge into one flock over the roost."
	case u >= murRoost && u < murNight && f.alive > 0:
		return "As the light fades, the whole flock pours down into the reeds within minutes, to roost packed together for warmth and safety."
	}
	return ""
}
