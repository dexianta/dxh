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
