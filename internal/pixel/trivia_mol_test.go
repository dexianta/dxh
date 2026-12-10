package pixel

import (
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// molTriviaScenes are the scenes whose notes live in trivia_mol.go.
var molTriviaScenes = []Scene{SceneATP, ScenePhage, SceneChromatin, SceneOrbital, SceneAntenna, SceneLorenz, SceneMandelbrot}

// molTriviaNotes is every note trivia_mol.go can show.
func molTriviaNotes() []string {
	var all []string
	all = append(all, atpSurgeNote)
	all = append(all, atpNotes...)
	for a := 0; a <= t4End; a++ {
		all = append(all, phageStage(a))
	}
	all = append(all, phageNotes...)
	all = append(all, chrLabelNote)
	all = append(all, chrLevelNotes[:]...)
	all = append(all, chromatinNotes...)
	all = append(all, orbitalNotes...)
	for n := 1; n <= orbMaxN; n++ {
		for k := orbKind(0); k < orbKinds; k++ {
			if o := (orbState{n, k}); o.l() < n {
				all = append(all, orbHoldNote(o))
			}
		}
	}
	for _, t := range orbTourTrivia {
		all = append(all, t.beat)
		all = append(all, t.standing...)
	}
	for lo := 1; lo < orbMaxN; lo++ {
		for hi := lo + 1; hi <= orbMaxN; hi++ {
			j := orbJumpTrivia[lo][hi]
			all = append(all, j.absorb, j.excited, j.emit)
		}
	}
	all = append(all, orbStimNote, orbStimOutNote, orbPhotonNote)
	all = append(all, antSparkNote, antPulseNote)
	all = append(all, antennaNotes...)
	all = append(all, lorenzTwinNote, lorenzPeelNote, lorenzApartNote)
	all = append(all, lorenzNotes...)
	all = append(all, mbPulseNote)
	all = append(all, mbPlaceNotes[:]...)
	all = append(all, mandelbrotNotes...)
	return all
}

// Every note is short (the TUI wraps them in a 46-column corner), and plain.
func TestTriviaMolNotesAreShortAndPlain(t *testing.T) {
	for _, n := range molTriviaNotes() {
		if n == "" {
			t.Error("a note is empty")
		}
		if c := utf8.RuneCountInString(n); c > 170 {
			t.Errorf("note too long (%d runes): %q", c, n)
		}
		if strings.Contains(n, "!") {
			t.Errorf("no exclamation marks: %q", n)
		}
	}
}

// Each scene has at least three standing notes of its own (besides any note on the view).
func TestTriviaMolStandingNotes(t *testing.T) {
	for _, sc := range molTriviaScenes {
		var mo Motion
		_, standing := molTrivia(&mo, sc)
		seen := map[string]bool{}
		for _, n := range standing {
			seen[n] = true
		}
		if len(seen) < 3 {
			t.Errorf("%s: %d standing notes, want at least 3", sc, len(seen))
		}
	}
}

// molTrivia calls the scene's own trivia function.
func molTrivia(mo *Motion, sc Scene) (string, []string) {
	st := mo.state(sc)
	switch sc {
	case SceneATP:
		return triviaAtp(mo, st)
	case ScenePhage:
		return triviaPhage(mo, st)
	case SceneChromatin:
		return triviaChromatin(mo, st)
	case SceneOrbital:
		return triviaOrbital(mo, st)
	case SceneAntenna:
		return triviaAntenna(mo, st)
	case SceneLorenz:
		return triviaLorenz(mo, st)
	case SceneMandelbrot:
		return triviaMandelbrot(mo, st)
	}
	return "", nil
}

// molEvent is the scene's event note now ("" for none).
func molEvent(mo *Motion, sc Scene) string {
	e, _ := molTrivia(mo, sc)
	return e
}

func TestTriviaATPExplainsTheSurge(t *testing.T) {
	var mo Motion
	for range 10 {
		mo.Step(SceneATP, true)
	}
	if got := molEvent(&mo, SceneATP); got != "" {
		t.Fatalf("no surge yet, got %q", got)
	}
	mo.Send(SceneATP, true)
	mo.Step(SceneATP, true)
	if got := mo.Trivia(SceneATP); got != atpSurgeNote {
		t.Fatalf("during the surge the note should explain it, got %q", got)
	}
	for range atpSurgeShow {
		mo.Step(SceneATP, true)
	}
	if got := molEvent(&mo, SceneATP); got != "" {
		t.Fatalf("once the surge has gone its note should go too, got %q", got)
	}
}

// The infection's notes follow its stages, as the readout names them.
func TestTriviaPhageFollowsTheInfection(t *testing.T) {
	var mo Motion
	for range 10 {
		mo.Step(ScenePhage, true)
	}
	if got := molEvent(&mo, ScenePhage); got != "" {
		t.Fatalf("no infection yet, got %q", got)
	}
	mo.Send(ScenePhage, true)
	stages := []struct {
		age     int
		readout string
		note    string
	}{
		{5, "long fibres bound", phageLandNote},
		{20, "baseplate", phageLandNote},
		{35, "short fibres", phageLandNote},
		{45, "sheath contracting", phageDrillNote},
		{58, "gp5 lysozyme", phageDrillNote},
		{65, "tube meets inner membrane", phageDrillNote},
		{100, "injecting", phageInjectNote},
		{135, "169 kb delivered", phageGhostNote},
		{200, "a new T4", phageArrivalNote},
	}
	for _, s := range stages {
		for mo.bio.phage.age < s.age {
			mo.Step(ScenePhage, true)
		}
		st := mo.state(ScenePhage)
		if r := mo.bio.phage.readout(st, mo.Tick); !strings.HasPrefix(r, s.readout) {
			t.Fatalf("age %d: readout %q, want %q…", s.age, r, s.readout)
		}
		if got := mo.Trivia(ScenePhage); got != s.note {
			t.Fatalf("age %d (%s): got %q", s.age, s.readout, got)
		}
	}
	for mo.bio.phage.story {
		mo.Step(ScenePhage, true)
	}
	if got := molEvent(&mo, ScenePhage); got != "" {
		t.Fatalf("after the infection the note should go, got %q", got)
	}
}

// Enter's label is explained as it lands; the level in view takes every other standing turn.
func TestTriviaChromatinLabelAndLevels(t *testing.T) {
	var mo Motion
	mo.Step(SceneChromatin, true)
	if got := molEvent(&mo, SceneChromatin); got != "" {
		t.Fatalf("no label yet, got %q", got)
	}
	mo.Send(SceneChromatin, true)
	mo.Step(SceneChromatin, true)
	if got := mo.Trivia(SceneChromatin); got != chrLabelNote {
		t.Fatalf("as the label lands the note should explain it, got %q", got)
	}
	for range chrTriviaLabel {
		mo.Step(SceneChromatin, true)
	}
	if got := molEvent(&mo, SceneChromatin); got != "" {
		t.Fatalf("the label's note should go after a while, got %q", got)
	}

	for level := range chrLevelNotes {
		var mo Motion
		found := false
		for p := 0.0; p < chrCycle && !found; p += 2 {
			L := chrLevelAt(p)
			if L > float64(level)-0.2 && L < float64(level)+0.2 {
				mo.Pos, found = p, true
			}
		}
		if !found {
			t.Fatalf("the flight never reaches level %d", level)
		}
		st := mo.state(SceneChromatin)
		if r, want := mo.bio.chromatin.readout(st, 0), chrLevelName(float64(level)); r != want {
			t.Fatalf("level %d: readout %q, want %q", level, r, want)
		}
		if got := mo.Trivia(SceneChromatin); got != chrLevelNotes[level] {
			t.Errorf("level %d: the first turn should describe it, got %q", level, got)
		}
		mo.Tick = triviaEvery
		if got := mo.Trivia(SceneChromatin); got != chromatinNotes[0] {
			t.Errorf("level %d: the next turn should be a standing note, got %q", level, got)
		}
	}
}

// The orbital names the orbital held, explains each change's beat, and follows Enter's photon
// through absorption, the excited state and emission — stimulated or not.
func TestTriviaOrbitalHoldsBeatsAndPhotons(t *testing.T) {
	var mo Motion
	if got := mo.Trivia(SceneOrbital); got != orbHoldNote(orbTour[0]) || !strings.HasPrefix(got, "3d z²:") {
		t.Fatalf("the opening turn should describe 3d z², got %q", got)
	}
	for orbHoldPhase(mo.bio.orbital.tour) >= 0 {
		mo.Step(SceneOrbital, true)
	}
	if got := molEvent(&mo, SceneOrbital); got != orbTourTrivia[0].beat || !strings.HasPrefix(got, "3d z² → 4f z³:") {
		t.Fatalf("during the change the note should explain its beat, got %q", got)
	}
	for orbHoldPhase(mo.bio.orbital.tour) < 0 {
		mo.Step(SceneOrbital, true)
	}
	if got := molEvent(&mo, SceneOrbital); got != "" {
		t.Fatalf("holding the next orbital there should be no event, got %q", got)
	}

	// A photon, its absorption, the excited state and a stimulated emission.
	mo.Send(SceneOrbital, true)
	j := &mo.bio.orbital.jump
	n := orbJumpTrivia[j.from.n][j.to.n]
	if got := mo.Trivia(SceneOrbital); got != n.absorb {
		t.Fatalf("the photon's flight: got %q", got)
	}
	for j.age < orbJFlight+1 {
		mo.Step(SceneOrbital, true)
	}
	if got := mo.Trivia(SceneOrbital); got != n.absorb {
		t.Fatalf("absorption: got %q", got)
	}
	for j.age < orbJFlight+orbJAbsorb+2 {
		mo.Step(SceneOrbital, true)
	}
	if got := mo.Trivia(SceneOrbital); got != n.excited {
		t.Fatalf("excited: got %q", got)
	}
	mo.Send(SceneOrbital, true)
	if !j.stim {
		t.Fatal("a second Enter while excited should stimulate the emission")
	}
	if got := mo.Trivia(SceneOrbital); got != orbStimNote {
		t.Fatalf("stimulating photon: got %q", got)
	}
	for j.age < j.emitAt {
		mo.Step(SceneOrbital, true)
	}
	if got := mo.Trivia(SceneOrbital); got != orbStimOutNote {
		t.Fatalf("stimulated emission: got %q", got)
	}
	for j.on {
		mo.Step(SceneOrbital, true)
	}
	if got := molEvent(&mo, SceneOrbital); got != "" && got != orbTourTrivia[min(int(wrapModF(mo.bio.orbital.tour, orbTourLen)/orbStation), len(orbTour)-1)].beat {
		t.Fatalf("after the photons the note should go, got %q", got)
	}

	// A plain emission.
	for orbHoldPhase(mo.bio.orbital.tour) < 0 || mo.Event > 0 {
		mo.Step(SceneOrbital, true)
	}
	mo.Send(SceneOrbital, true)
	n = orbJumpTrivia[j.from.n][j.to.n]
	for j.age < j.emitAt {
		mo.Step(SceneOrbital, true)
	}
	if got := mo.Trivia(SceneOrbital); got != n.emit {
		t.Fatalf("emission: got %q", got)
	}
}

func TestTriviaAntennaSparkAndPulse(t *testing.T) {
	var mo Motion
	for range 10 {
		mo.Step(SceneAntenna, true)
	}
	if got := molEvent(&mo, SceneAntenna); got != "" {
		t.Fatalf("no spark yet, got %q", got)
	}
	mo.Send(SceneAntenna, true)
	if got := mo.Trivia(SceneAntenna); got != antSparkNote {
		t.Fatalf("the spark: got %q", got)
	}
	st := mo.state(SceneAntenna)
	if r := mo.bio.antenna.readout(st, mo.Tick); !strings.HasPrefix(r, "spark") {
		t.Fatalf("readout %q, want spark…", r)
	}
	pulse := false
	for i := 0; i < 5000; i++ {
		mo.Step(SceneAntenna, true)
		got := molEvent(&mo, SceneAntenna)
		r := mo.bio.antenna.readout(mo.state(SceneAntenna), mo.Tick)
		switch {
		case got == antPulseNote:
			pulse = true
			if !strings.HasPrefix(r, "pulse") {
				t.Fatalf("pulse note with readout %q", r)
			}
		case got == "":
			if !pulse {
				t.Fatal("the spark's note should give way to the pulse's")
			}
			if strings.HasPrefix(r, "spark") {
				t.Fatalf("no note while the readout says %q", r)
			}
			if y := antYoungestSpark(&mo.bio.antenna, mo.state(SceneAntenna), mo.Tick); y < antTriviaPulse {
				t.Fatalf("the note went with the packet only %.2f periods old", y)
			}
			return
		}
	}
	t.Fatal("the pulse's note never went")
}

// The twin's notes follow it: one dot, peeling apart, on different wings, then gone.
func TestTriviaLorenzFollowsTheTwin(t *testing.T) {
	for _, seed := range varietySeeds {
		triviaLorenzTwin(t, seed)
	}
}

// triviaLorenzTwin follows one twin's notes at a variety seed (each released its own way).
func triviaLorenzTwin(t *testing.T, seed uint32) {
	mo := Motion{Seed: seed}
	if got := mo.Trivia(SceneLorenz); got != lorenzNotes[0] {
		t.Fatalf("a fresh scene should open with its first note, got %q", got)
	}
	if mo.bio.lorenz.sim != nil {
		t.Fatal("trivia must not set up the flow")
	}
	preview := mo
	preview.Send(SceneLorenz, false) // Enter elsewhere: shown now, the scene previews a twin
	if got := molEvent(&preview, SceneLorenz); got != lorenzPeelNote || preview.bio.lorenz.sim != nil {
		t.Fatalf("a preview's twin should be explained (without setting up the flow), got %q", got)
	}
	mo.Step(SceneLorenz, true)
	if got := molEvent(&mo, SceneLorenz); got != "" {
		t.Fatalf("no twin yet, got %q", got)
	}
	mo.Send(SceneLorenz, true)
	order := []string{lorenzTwinNote, lorenzPeelNote, lorenzApartNote, ""}
	at := 0
	if got := molEvent(&mo, SceneLorenz); got != order[0] {
		t.Fatalf("the twin's release: got %q", got)
	}
	for i := 0; i < lorenzTwinMax+lorenzFade+10 && at < len(order)-1; i++ {
		mo.Step(SceneLorenz, true)
		got := molEvent(&mo, SceneLorenz)
		if got == order[at] {
			continue
		}
		if got != order[at+1] {
			t.Fatalf("seed %#x: after %q came %q", seed, order[at], got)
		}
		at++
	}
	if at != len(order)-1 {
		t.Fatalf("seed %#x: the twin's notes stopped at %q", seed, order[at])
	}
	if mo.bio.lorenz.sim.twin.on {
		t.Fatal("the note went while the twin still shows")
	}
}

// The pulse is explained while it runs; the place in the dive takes every other standing turn.
func TestTriviaMandelbrotPulseAndPlaces(t *testing.T) {
	var mo Motion
	mo.Step(SceneMandelbrot, true)
	mo.Send(SceneMandelbrot, true)
	if got := mo.Trivia(SceneMandelbrot); got != mbPulseNote {
		t.Fatalf("the pulse: got %q", got)
	}
	for mo.Event > 0 {
		mo.Step(SceneMandelbrot, true)
	}
	if got := molEvent(&mo, SceneMandelbrot); got != "" {
		t.Fatalf("after the pulse its note should go, got %q", got)
	}

	for place := range mbPlaceNotes {
		var mo Motion
		found := false
		for p := 0.0; p < mbTypeLoop && !found; p++ {
			mo.Pos = p
			found = mbTriviaPlace(mo.state(SceneMandelbrot)) == place
		}
		if !found {
			t.Fatalf("the dive never reaches place %d", place)
		}
		r := mo.bio.mandelbrot.readout(mo.state(SceneMandelbrot), 0)
		want := "whole set again"
		if place < len(mbSeahorse.readouts) {
			want = mbSeahorse.readouts[place].name
		}
		if !strings.HasSuffix(r, want) {
			t.Fatalf("place %d: readout %q, want …%s", place, r, want)
		}
		if got := mo.Trivia(SceneMandelbrot); got != mbPlaceNotes[place] {
			t.Errorf("place %d (%s): the first turn should describe it, got %q", place, want, got)
		}
		mo.Tick = triviaEvery
		if got := mo.Trivia(SceneMandelbrot); got != mandelbrotNotes[0] {
			t.Errorf("place %d: the next turn should be a standing note, got %q", place, got)
		}
	}
}

// At varied seeds the notes still follow what is on screen: the orbital the tour opens on (asked
// before the scene is first drawn, and after), the chromatin level and the label (on a gene
// moved along the linker), and the place in a dive that opens elsewhere.
func TestTriviaMolAtVariedSeeds(t *testing.T) {
	an := CenteredAnchor(120, 40)
	for _, seed := range varietySeeds[1:] {
		// The orbital the tour opens on.
		mo := Motion{Seed: seed}
		before := mo.Trivia(SceneOrbital)
		r := mo.Readout(SceneOrbital, nil)
		mo.Frame(SceneOrbital, 120, 40, an, nil)
		m := mo.bio.orbital.tourAt(mo.bio.orbital.tour)
		if after := mo.Trivia(SceneOrbital); before != orbHoldNote(m.a) || after != before {
			t.Fatalf("seed %#x: the tour opens on %s; notes %q, then %q", seed, m.a.name(), before, after)
		}
		if !strings.HasPrefix(r, m.a.name()+" ·") || mo.Readout(SceneOrbital, nil) != r {
			t.Fatalf("seed %#x: the tour opens on %s; readout %q", seed, m.a.name(), r)
		}
		// Chromatin: the level in view, wherever the showing began, and Enter's label.
		for level := range chrLevelNotes {
			mo := Motion{Seed: seed}
			found := false
			for p := 0.0; p < chrCycle && !found; p += 2 {
				if L := chrLevelAt(p); L > float64(level)-0.2 && L < float64(level)+0.2 {
					mo.Pos, found = p+chrCycle-chrStart(seed), true
				}
			}
			if r, want := mo.Readout(SceneChromatin, nil), chrLevelName(float64(level)); !found || r != want {
				t.Fatalf("seed %#x level %d: readout %q, want %q", seed, level, r, want)
			}
			if got := mo.Trivia(SceneChromatin); got != chrLevelNotes[level] {
				t.Errorf("seed %#x level %d: got %q", seed, level, got)
			}
		}
		mo = Motion{Seed: seed}
		mo.Step(SceneChromatin, true)
		if got := molEvent(&mo, SceneChromatin); got != "" {
			t.Fatalf("seed %#x: no label yet, got %q", seed, got)
		}
		mo.Send(SceneChromatin, true)
		mo.Step(SceneChromatin, true)
		if got := mo.Trivia(SceneChromatin); got != chrLabelNote {
			t.Fatalf("seed %#x: as the label lands the note should explain it, got %q", seed, got)
		}
		// The Mandelbrot dive's places, in a showing that opens elsewhere.
		for place := range mbPlaceNotes {
			mo := Motion{Seed: seed}
			found := false
			for p := 0.0; p < mbTypeLoop && !found; p++ {
				mo.Pos = p
				found = mbTriviaPlace(mo.state(SceneMandelbrot)) == place
			}
			want := "whole set again"
			if place < len(mbSeahorse.readouts) {
				want = mbSeahorse.readouts[place].name
			}
			if r := mo.Readout(SceneMandelbrot, nil); !found || !strings.HasSuffix(r, want) {
				t.Fatalf("seed %#x place %d: readout %q, want …%s", seed, place, r, want)
			}
			if got := mo.Trivia(SceneMandelbrot); got != mbPlaceNotes[place] {
				t.Errorf("seed %#x place %d: got %q", seed, place, got)
			}
		}
	}
}

// Asking for the note changes nothing: two Motions driven alike, one asked every tick, draw
// the same frames and remember the same things.
func TestTriviaMolIsPure(t *testing.T) {
	for _, sc := range molTriviaScenes {
		var a, b Motion
		an := CenteredAnchor(60, 22)
		for i := 0; i < 260; i++ {
			for _, mo := range []*Motion{&a, &b} {
				if i%40 == 7 {
					mo.Key(false)
				}
				if i == 20 || i == 60 || i == 64 {
					mo.Send(sc, true)
				}
			}
			a.Trivia(sc)
			a.Step(sc, true)
			b.Step(sc, true)
			a.Trivia(sc)
			if ra, rb := a.Readout(sc, nil), b.Readout(sc, nil); ra != rb {
				t.Fatalf("%s tick %d: readouts differ: %q vs %q", sc, i, ra, rb)
			}
		}
		fa, _ := a.Frame(sc, 60, 22, an, nil)
		fb, _ := b.Frame(sc, 60, 22, an, nil)
		if !reflect.DeepEqual(fa, fb) {
			t.Errorf("%s: asking for notes changed the frame", sc)
		}
		if !reflect.DeepEqual(a.bio, b.bio) {
			t.Errorf("%s: asking for notes changed the scene's memory", sc)
		}
	}
}
