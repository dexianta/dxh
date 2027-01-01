package pixel

// Trivia: a short note on what a scene is showing. While something notable is happening (the
// black hole's hot spot, a bioluminescent breaker) the note explains it; otherwise, now and
// then, one of the scene's always-visible features takes a turn, and in between the sky is
// left quiet.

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
// once up, stays up for triviaRead ticks.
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

func (mo *Motion) reading(scene Scene) bool {
	h := mo.held
	return h.scene == scene && h.note != "" && mo.Tick-h.since < triviaRead
}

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

func (mo *Motion) triviaNow(scene Scene) (string, string) {
	st := mo.state(scene)
	var event string
	var standing []string
	switch scene {
	case SceneHole:
		event, standing = mo.hole.trivia(st, mo.Tick), holeNotes
	case SceneEmbers:
		event, standing = triviaEmbers(mo, st)
	case SceneIcefish:
		event, standing = triviaIcefish(mo, st)
	case ScenePond:
		event, standing = triviaPond(mo, st)
	case SceneShore:
		event, standing = triviaShore(mo, st)
	case SceneAurora:
		event, standing = triviaAurora(mo, st)
	case SceneRain:
		event, standing = triviaRain(mo, st)
	case SceneFireflies:
		event, standing = triviaFireflies(mo, st)
	case SceneSnow:
		event, standing = triviaSnow(mo, st)
	case SceneVending:
		event, standing = triviaVending(mo, st)
	case SceneTrain:
		event, standing = triviaTrain(mo, st)
	case SceneSteam:
		event, standing = triviaSteam(mo, st)
	case SceneAbyss:
		event, standing = triviaAbyss(mo, st)
	case SceneJupiter:
		event, standing = triviaJupiter(mo, st)
	case SceneChickens:
		event, standing = triviaChickens(mo, st)
	case SceneSheep:
		event, standing = triviaSheep(mo)
	case SceneSparrows:
		event, standing = triviaSparrows(mo)
	case SceneDucks:
		event, standing = triviaDucks(mo)
	case SceneClaw:
		event, standing = triviaClaw(mo)
	case SceneDiner:
		event, standing = triviaDiner(mo)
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
