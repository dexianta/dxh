package pixel

import (
	"strings"
	"testing"
)

// chirpAllNotes is every note the chirp can show.
func chirpAllNotes() []string {
	return append([]string{chirpNoteChirp, chirpNoteMerger, chirpNoteRing, chirpNoteEnter}, chirpNotes...)
}

// Every chirp note is short, plain and calm.
func TestChirpTriviaNotesStayShort(t *testing.T) {
	for _, n := range chirpAllNotes() {
		if r := len([]rune(n)); r < 40 || r > 170 {
			t.Errorf("note should be a sentence or two, at most 170 runes (%d): %q", r, n)
		}
		if strings.Contains(n, "!") {
			t.Errorf("no exclamation marks: %q", n)
		}
	}
}

// All the way round the loop there are at least three standing notes, every note is a known
// one, and asking changes nothing.
func TestChirpTriviaStandingNotesAndPurity(t *testing.T) {
	known := map[string]bool{}
	for _, n := range chirpAllNotes() {
		known[n] = true
	}
	m := chirpGet()
	for u := 0.0; u < m.uLoop; u += 0.5 {
		mo := Motion{Drift: wrapModF(u-m.uOpen, m.uLoop) / chirpIdleRate}
		before := mo
		event, standing := triviaChirp(&mo, mo.state(SceneChirp))
		if len(standing) < 3 {
			t.Fatalf("u=%.1f: %d standing notes", u, len(standing))
		}
		for _, n := range append(standing, event) {
			if n != "" && !known[n] {
				t.Fatalf("u=%.1f: unknown note %q", u, n)
			}
		}
		mo.Trivia(SceneChirp)
		mo.TriviaNote(SceneChirp)
		if mo.bio.chirp != before.bio.chirp || mo.held != before.held || mo.Tick != before.Tick {
			t.Fatalf("u=%.1f: Trivia changed the scene", u)
		}
	}
}

// Each phase's note is up while the phase is on screen and gone after it.
func TestChirpTriviaFollowsThePhases(t *testing.T) {
	for _, seed := range varietySeeds {
		for lap := 0; lap < 2; lap++ {
			chirpCheckTriviaPhases(t, seed, float64(lap)*chirpGet().uLoop/chirpIdleRate)
		}
	}
}

// chirpCheckTriviaPhases checks the phase notes at one seed, a whole number of laps on.
func chirpCheckTriviaPhases(t *testing.T, seed uint32, laps float64) {
	t.Helper()
	m := chirpGet()
	at := func(tt float64) string {
		mo := Motion{Drift: chirpStateAt(tt).drift + laps, Seed: seed}
		return mo.Trivia(SceneChirp)
	}
	for _, c := range []struct {
		note         string
		from, to     float64
		before, past float64
	}{
		{chirpNoteChirp, chirpLateT, chirpMergeT, chirpLateT - 5, chirpMergeT + 2},
		{chirpNoteMerger, chirpMergeT, chirpRingT, chirpMergeT - 2, chirpRingT + 1},
		{chirpNoteRing, chirpRingT, chirpRingEnd, chirpRingT - 1, chirpRingEnd + 2},
	} {
		for _, f := range []float64{0.02, 0.5, 0.98} {
			if got := at(c.from + f*(c.to-c.from)); got != c.note {
				t.Errorf("%.0f%% into its phase, the note is %q, want %q", 100*f, got, c.note)
			}
		}
		for _, tt := range []float64{c.before, c.past} {
			if got := at(tt); got == c.note {
				t.Errorf("t=%v: %q is up outside its phase", tt, c.note)
			}
		}
	}
	// The inspiral before the chirp and the settled remnant have no event, only standing notes.
	for _, tt := range []float64{m.t0 + 100, -400, chirpEndM + 20} {
		mo := Motion{Drift: chirpStateAt(tt).drift + laps, Seed: seed}
		if e, _ := triviaChirp(&mo, mo.state(SceneChirp)); e != "" {
			t.Errorf("t=%v: event %q", tt, e)
		}
	}
	// Enter: the detectors' note while the traces show, gone after.
	mo := Motion{Drift: chirpStateAt(-400).drift + laps, Seed: seed}
	mo.Step(SceneChirp, true)
	mo.Send(SceneChirp, true)
	for k := 0; k < int(chirpEnterLife)+5; k++ {
		got := mo.Trivia(SceneChirp)
		if live := mo.bio.chirp.enterAge(mo.state(SceneChirp)) >= 0; live != (got == chirpNoteEnter) {
			t.Fatalf("Enter %d ticks ago (traces showing: %v): note %q", k, live, got)
		}
		mo.Step(SceneChirp, true)
	}
	if got := mo.Trivia(SceneChirp); got == chirpNoteEnter {
		t.Error("the detectors' note outlives the traces")
	}
}

// At rest each of the loop's events gets its turn on screen, despite the reading time of the
// one before it.
func TestChirpTriviaEventsTakeTurns(t *testing.T) {
	for _, typing := range []bool{false, true} {
		mo := Motion{Drift: chirpStateAt(-300).drift, Seed: replaySeed}
		seen := map[string]bool{}
		for k := 0; k < 700; k++ {
			if typing && k%2 == 0 {
				mo.Key(false)
			}
			mo.Step(SceneChirp, true)
			seen[mo.TriviaNote(SceneChirp)] = true
		}
		want := []string{chirpNoteChirp, chirpNoteMerger, chirpNoteRing}
		if typing {
			want = []string{chirpNoteChirp, chirpNoteRing} // the merger flies by
		}
		for _, n := range want {
			if !seen[n] {
				t.Errorf("typing %v: %q never shows", typing, n[:20])
			}
		}
	}
}
