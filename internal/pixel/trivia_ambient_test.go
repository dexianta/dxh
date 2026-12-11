package pixel

import "testing"

// ambientTrivia is each ambient scene's notes function.
var ambientTrivia = map[Scene]func(*Motion, ambientState) (string, []string){
	SceneNeon:      triviaNeon,
	SceneAurora:    triviaAurora,
	SceneRain:      triviaRain,
	SceneShore:     triviaShore,
	ScenePond:      triviaPond,
	SceneEmbers:    triviaEmbers,
	SceneIcefish:   triviaIcefish,
	SceneSnow:      triviaSnow,
	SceneCurrents:  triviaCurrents,
	SceneFireflies: triviaFireflies,
}

// Every ambient scene has at least three standing notes, and every note it can give, event
// or standing, at any throttle and any point of the micro-event, stays short.
func TestAmbientTriviaNotesAreShortAndPlenty(t *testing.T) {
	var mo Motion
	for sc, fn := range ambientTrivia {
		seen := map[string]bool{}
		for ev := 0; ev <= pixelEventTicks; ev++ {
			for v := 0.0; v <= MaxVel; v += 0.05 {
				event, standing := fn(&mo, ambientState{vel: v, event: ev})
				if len(standing) < 3 {
					t.Errorf("%s: want at least 3 standing notes, got %d", sc, len(standing))
				}
				seen[event] = true
				for _, n := range standing {
					seen[n] = true
				}
			}
		}
		for n := range seen {
			if len([]rune(n)) > 170 {
				t.Errorf("%s: note too long (%d runes): %q", sc, len([]rune(n)), n)
			}
		}
	}
}

// Enter's flourish is explained while it's on screen and the note goes when it does.
func TestAmbientTriviaExplainsEnter(t *testing.T) {
	cases := []struct {
		scene Scene
		note  string
	}{
		{SceneNeon, neonFlareNote},
		{SceneAurora, auroraSubstormNote},
		{SceneRain, rainLightningNote},
		{SceneShore, shoreGlowNote},
		{ScenePond, pondCarpNote},
		{SceneEmbers, embersLogNote},
		{SceneIcefish, icefishCatchNote},
		{SceneSnow, snowGustNote},
		{SceneCurrents, currentsVortexNote},
		{SceneFireflies, firefliesSyncNote},
	}
	for _, seed := range varietySeeds {
		for _, c := range cases {
			mo := Motion{Seed: seed}
			for range 30 {
				mo.Step(c.scene, true)
			}
			mo.Send(c.scene, true)
			if c.scene == SceneRain {
				if got := mo.Trivia(c.scene); got != c.note {
					t.Errorf("%s seed %#x: the bolt strikes at once, so should its note, got %q", c.scene, seed, got)
				}
			}
			for range 2 {
				mo.Step(c.scene, true)
			}
			if got := mo.Trivia(c.scene); got != c.note {
				t.Errorf("%s seed %#x: during Enter's flourish want its note, got %q", c.scene, seed, got)
			}
			for range pixelEventTicks {
				mo.Step(c.scene, true)
			}
			if got := mo.Trivia(c.scene); got == c.note {
				t.Errorf("%s seed %#x: once the flourish is over its note should go", c.scene, seed)
			}
		}
	}
}

// Typing hard brings on the downpour, the blizzard, a geomagnetic storm and the speed lines,
// each explained while it lasts and gone once the throttle eases off.
func TestAmbientTriviaExplainsTyping(t *testing.T) {
	cases := []struct {
		scene Scene
		note  string
	}{
		{SceneNeon, neonSpeedNote},
		{SceneAurora, auroraStormNote},
		{SceneRain, rainDownpourNote},
		{SceneEmbers, embersRoaringNote},
		{SceneIcefish, icefishSquallNote},
		{SceneSnow, snowBlizzardNote},
	}
	for _, seed := range varietySeeds {
		for _, c := range cases {
			mo := Motion{Seed: seed}
			for range 30 {
				mo.Step(c.scene, true)
			}
			if got := mo.Trivia(c.scene); got == c.note {
				t.Errorf("%s seed %#x: at rest the typing note shouldn't show", c.scene, seed)
			}
			for range 8 {
				mo.Key(false)
			}
			if got := mo.Trivia(c.scene); got != c.note {
				t.Errorf("%s seed %#x: flat out want its note, got %q", c.scene, seed, got)
			}
			if again := mo.Trivia(c.scene); again != c.note {
				t.Errorf("%s seed %#x: Trivia should be pure, got %q the second time", c.scene, seed, again)
			}
			for range 40 {
				mo.Step(c.scene, true)
			}
			if got := mo.Trivia(c.scene); got == c.note {
				t.Errorf("%s seed %#x: once the throttle eases off its note should go", c.scene, seed)
			}
			// Enter lifts the throttle too, but it's the flourish, not typing: the typing note
			// stays away for the whole micro-event, even before the flourish shows.
			mo.Send(c.scene, true)
			for i := range pixelEventTicks {
				if got := mo.Trivia(c.scene); got == c.note {
					t.Errorf("%s seed %#x: %d ticks into Enter the typing note shouldn't show", c.scene, seed, i)
				}
				mo.Step(c.scene, true)
			}
		}
	}
}
