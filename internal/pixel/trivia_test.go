package pixel

import "testing"

// The black hole explains its hot spot while it's alight; otherwise its standing notes take
// turns, each shown for a while and then a quiet stretch.
func TestTriviaExplainsTheHotSpotAndTakesTurnsOtherwise(t *testing.T) {
	var mo Motion
	if got := mo.Trivia(SceneHole); got != holeNotes[0] {
		t.Fatalf("a fresh scene should open with its first note, got %q", got)
	}
	for mo.Tick < triviaShown {
		mo.Step(SceneHole, true)
	}
	if got := mo.Trivia(SceneHole); got != "" {
		t.Fatalf("between notes the sky should be quiet, got %q", got)
	}
	for mo.Tick < triviaEvery {
		mo.Step(SceneHole, true)
	}
	if got := mo.Trivia(SceneHole); got != holeNotes[1] {
		t.Fatalf("the next note should take its turn, got %q", got)
	}
	for mo.Tick < triviaEvery+triviaShown {
		mo.Step(SceneHole, true)
	}
	mo.Send(SceneHole, true)
	mo.Step(SceneHole, true)
	if got := mo.Trivia(SceneHole); got != holeSpotNote {
		t.Fatalf("with the hot spot alight the note should explain it, got %q", got)
	}
	for range bhFlareLife + pixelEventTicks {
		mo.Step(SceneHole, true)
	}
	if got := mo.Trivia(SceneHole); got == holeSpotNote {
		t.Fatal("once the hot spot has gone its note should go too")
	}
	for _, note := range append(append([]string{holeSpotNote}, holeNotes...), starlingsNotes...) {
		if len([]rune(note)) > 170 {
			t.Errorf("notes should stay short: %q", note)
		}
	}
}

// The starlings explain a falcon's dive while it lasts.
func TestTriviaExplainsTheFalcon(t *testing.T) {
	var mo Motion
	for range 30 {
		mo.Step(SceneStarlings, true)
	}
	mo.Send(SceneStarlings, true)
	if got := mo.Trivia(SceneStarlings); got == "" || got[:13] != "A peregrine i" {
		t.Fatalf("during the dive the note should explain it, got %q", got)
	}
}

// Every scene's standing notes stay short (the TUI wraps them in a 46-column corner).
func TestTriviaNotesStayShortEverywhere(t *testing.T) {
	for _, sc := range Scenes() {
		var mo Motion
		for i := range triviaEvery * 8 {
			if i%triviaEvery >= triviaShown {
				continue
			}
			mo.Tick = i
			if n := mo.Trivia(sc); len([]rune(n)) > 170 {
				t.Errorf("%s: note too long (%d runes): %q", sc, len([]rune(n)), n)
			}
		}
	}
}

// An event note stays up long enough to read, even when its event is over sooner, then gives
// way; Trivia itself still reports only what's on screen now.
func TestEventNotesStayUpLongEnoughToRead(t *testing.T) {
	var mo Motion
	for mo.Tick < triviaShown {
		mo.Step(SceneHole, true) // past the opening standing note
	}
	mo.Send(SceneHole, true)
	mo.Step(SceneHole, true)
	since := mo.Tick
	if got := mo.TriviaNote(SceneHole); got != holeSpotNote {
		t.Fatalf("the hot spot's note should show, got %q", got)
	}
	ended := -1
	for mo.Tick < since+triviaRead+20 {
		mo.Step(SceneHole, true)
		live := mo.Trivia(SceneHole) == holeSpotNote
		if !live && ended < 0 {
			ended = mo.Tick
		}
		shown := mo.TriviaNote(SceneHole) == holeSpotNote
		if want := live || mo.Tick-since < triviaRead; shown != want {
			t.Fatalf("tick %d (%d after it appeared, live %v): note shown %v, want %v", mo.Tick, mo.Tick-since, live, shown, want)
		}
	}
	if ended < 0 || ended-since >= triviaRead {
		t.Fatalf("the hot spot should be over before the hold ends for this test to bite (ended %d ticks in)", ended-since)
	}
	if got := mo.TriviaNote(SceneStarlings); got == holeSpotNote {
		t.Fatal("a held note belongs to its own scene")
	}
}

// Enter's lightning is over in about 2s, and fast typing has the rain in a downpour with a
// note of its own; the lightning note still stays up long enough to read.
func TestEnterNotesOutlastTheirFlash(t *testing.T) {
	var mo Motion
	for mo.Tick < triviaShown {
		mo.Step(SceneRain, true) // past the opening standing note
	}
	for range 60 {
		mo.Key(false) // typing flat out
	}
	mo.Send(SceneRain, true)
	mo.Step(SceneRain, true)
	since, other := mo.Tick, false
	for mo.Tick < since+triviaRead {
		if got := mo.TriviaNote(SceneRain); got != rainLightningNote {
			t.Fatalf("%d ticks after the flash the lightning note should still show, got %q", mo.Tick-since, got)
		}
		if live := mo.Trivia(SceneRain); live != "" && live != rainLightningNote {
			other = true
		}
		mo.Key(false) // already typing the next message
		mo.Key(false)
		mo.Step(SceneRain, true)
	}
	if !other {
		t.Fatal("another note should have come along during the hold for this test to bite")
	}
	if got := mo.TriviaNote(SceneRain); got == rainLightningNote {
		t.Fatal("after its reading time the lightning note should give way")
	}
}

// Every scene has something to say: a fresh scene shows a note in its first stretch.
func TestEverySceneHasNotes(t *testing.T) {
	for _, sc := range Scenes() {
		var mo Motion
		found := false
		for range triviaShown {
			if mo.TriviaNote(sc) != "" {
				found = true
				break
			}
			mo.Step(sc, true)
		}
		if !found {
			t.Errorf("%s: no trivia note in its first %d ticks", sc, triviaShown)
		}
	}
}
