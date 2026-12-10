package pixel

import (
	stdslices "slices"
	"strings"
	"testing"
)

var bioTriviaScenes = []Scene{SceneDNA, SceneNeuron, SceneMitosis, ScenePhysarum, SceneTuring, SceneAnts, SceneAbyss}

// bioStanding is a scene's standing notes now.
func bioStanding(mo *Motion, sc Scene) []string {
	st := mo.state(sc)
	var standing []string
	switch sc {
	case SceneDNA:
		_, standing = triviaDna(mo, st)
	case SceneNeuron:
		_, standing = triviaNeuron(mo, st)
	case SceneMitosis:
		_, standing = triviaMitosis(mo, st)
	case ScenePhysarum:
		_, standing = triviaPhysarum(mo, st)
	case SceneTuring:
		_, standing = triviaTuring(mo, st)
	case SceneAnts:
		_, standing = triviaAnts(mo, st)
	case SceneAbyss:
		_, standing = triviaAbyss(mo, st)
	}
	return standing
}

// Every biology note, event and standing, stays short and plain.
func TestTriviaBioNotesStayShort(t *testing.T) {
	notes := []string{
		dnaNoteDimerTT, dnaNoteDimer, dnaNoteRepair, dnaNotePatch, neuronNoteBurst,
		mitNoteFlux, mitNoteFade, mitNoteProph, mitNoteProm, mitNoteMeta, mitNoteAna, mitNoteTelo, mitNoteCyto,
		phNoteReaching, phNoteReached, turNoteWound, antsNoteCrumb, antsNoteTrail,
		abyssNoteAlarm, abyssNoteSiph,
	}
	for _, l := range [][]string{dnaNotes, neuronNotes, mitosisNotes, physarumNotes, turingNotes,
		turingRegimeNotes[:], turingShiftNotes[:], antsNotes, abyssNotes} {
		notes = append(notes, l...)
	}
	for _, n := range notes {
		if r := len([]rune(n)); r > 170 || r < 40 {
			t.Errorf("note should be a sentence or two, at most 170 runes (%d): %q", r, n)
		}
		if strings.Contains(n, "!") {
			t.Errorf("no exclamation marks: %q", n)
		}
	}
}

// Each scene has at least three standing notes, and asking for them neither sets a scene up
// nor changes it (Trivia is called every frame).
func TestTriviaBioStandingNotesAndPurity(t *testing.T) {
	var mo Motion
	for _, sc := range bioTriviaScenes {
		if n := len(bioStanding(&mo, sc)); n < 3 {
			t.Errorf("%s: %d standing notes, want at least 3", sc, n)
		}
		mo.Trivia(sc)
	}
	b := &mo.bio
	if b.neuron.started || b.physarum.sim != nil || b.turing.fld != nil || b.ants.started || b.abyss.started {
		t.Fatal("Trivia should never set a scene up")
	}
	for _, sc := range bioTriviaScenes {
		var mo Motion
		for range 40 {
			mo.Step(sc, true)
		}
		if n := len(bioStanding(&mo, sc)); n < 3 {
			t.Errorf("%s running: %d standing notes, want at least 3", sc, n)
		}
	}
}

// bioStepUntil steps the scene until cond holds, failing after limit ticks.
func bioStepUntil(t *testing.T, mo *Motion, sc Scene, limit int, what string, cond func() bool) {
	t.Helper()
	for range limit {
		if cond() {
			return
		}
		mo.Step(sc, true)
	}
	if !cond() {
		t.Fatalf("%s: %s never happened in %d ticks", sc, what, limit)
	}
}

func TestTriviaBioDNARepair(t *testing.T) {
	var mo Motion
	for range 5 {
		mo.Step(SceneDNA, true)
	}
	if got := mo.Trivia(SceneDNA); got == dnaNoteDimer || got == dnaNoteDimerTT || got == dnaNoteRepair {
		t.Fatalf("no repair note before any UV, got %q", got)
	}
	mo.Send(SceneDNA, true)
	mo.Step(SceneDNA, true)
	l := mo.bio.dna.lesions[0]
	if !l.on {
		t.Fatal("Enter should have made a lesion")
	}
	want := dnaNoteDimer
	if l.tt {
		want = dnaNoteDimerTT
	}
	if got := mo.Trivia(SceneDNA); got != want {
		t.Fatalf("with the dimer on show the note should explain it, got %q", got)
	}
	bioStepUntil(t, &mo, SceneDNA, 100, "excision", func() bool { return mo.bio.dna.lesions[0].age >= dnaRpCut })
	if got := mo.Trivia(SceneDNA); got != dnaNoteRepair {
		t.Fatalf("while the stretch is cut out and refilled the note should say so, got %q", got)
	}
	bioStepUntil(t, &mo, SceneDNA, 100, "the repair's end", func() bool { return mo.bio.dna.lesions[0].age >= dnaRpEnd })
	if got := mo.Trivia(SceneDNA); got == dnaNoteRepair || got == want {
		t.Fatalf("once repaired the event note should go, got %q", got)
	}
	if s := bioStanding(&mo, SceneDNA); !stdslices.Contains(s, dnaNotePatch) || stdslices.Contains(s, dnaNoteCharge) {
		t.Fatal("with the warm patch in view, its note should take a standing turn")
	}
	// Typing screws the patch out of view; its note goes with it.
	for range 400 {
		mo.Key(false)
		mo.Step(SceneDNA, true)
	}
	if s := bioStanding(&mo, SceneDNA); stdslices.Contains(s, dnaNotePatch) {
		t.Fatal("with the patch out of view its note should go")
	}
}

func TestTriviaBioNeuronBurst(t *testing.T) {
	var mo Motion
	for range 100 {
		mo.Step(SceneNeuron, true)
	}
	if got := mo.Trivia(SceneNeuron); got == neuronNoteBurst {
		t.Fatal("no burst note before Enter")
	}
	mo.Send(SceneNeuron, true)
	fired := mo.bio.neuron.postFired
	for i := range neuronBurstTicks - 1 {
		mo.Step(SceneNeuron, true)
		if got := mo.Trivia(SceneNeuron); got != neuronNoteBurst {
			t.Fatalf("tick %d of the burst: the note should explain it, got %q", i+1, got)
		}
	}
	if mo.bio.neuron.postFired == fired {
		t.Fatal("the burst should have made the next neuron fire while its note showed")
	}
	mo.Step(SceneNeuron, true)
	if got := mo.Trivia(SceneNeuron); got == neuronNoteBurst {
		t.Fatal("after the burst its note should go")
	}
}

// The mitosis phases each get their note, matching the readout; interphase has none.
func TestTriviaBioMitosisPhases(t *testing.T) {
	phases := []struct {
		u      float64
		prefix string
		note   string
	}{
		{0.10, "S phase", ""},
		{0.27, "prophase", mitNoteProph},
		{0.40, "prometaphase", mitNoteProm},
		{0.52, "metaphase", mitNoteMeta},
		{0.62, "anaphase", mitNoteAna},
		{0.71, "telophase", mitNoteTelo},
		{0.80, "cytokinesis", mitNoteCyto},
		{0.95, "G1", ""},
	}
	for _, ph := range phases {
		var mo Motion
		mo.Pos = (ph.u - mitStart) * mitCycleDots
		if ph.u < mitStart {
			mo.Pos += mitCycleDots
		}
		st := mo.state(SceneMitosis)
		if r := mitosisReadout(st); !strings.HasPrefix(r, ph.prefix) {
			t.Fatalf("u %.2f: readout %q, want %s", ph.u, r, ph.prefix)
		}
		got, _ := triviaMitosis(&mo, st)
		if got != ph.note {
			t.Errorf("%s: note %q, want %q", ph.prefix, got, ph.note)
		}
	}
	// Enter: flux on a spindle, a fading patch without one, gone when the mark is.
	for _, c := range []struct {
		u    float64
		note string
	}{{0.52, mitNoteFlux}, {0.10, mitNoteFade}} {
		var mo Motion
		mo.Pos = (c.u - mitStart) * mitCycleDots
		if c.u < mitStart {
			mo.Pos += mitCycleDots
		}
		mo.Send(SceneMitosis, true)
		mo.Step(SceneMitosis, true)
		if got := mo.Trivia(SceneMitosis); got != c.note {
			t.Errorf("u %.2f, photoactivated: note %q, want %q", c.u, got, c.note)
		}
		for range pixelEventTicks {
			mo.Step(SceneMitosis, true)
		}
		if got := mo.Trivia(SceneMitosis); got == c.note {
			t.Errorf("u %.2f: the photoactivation note should go with the mark", c.u)
		}
	}
}

func TestTriviaBioPhysarumOat(t *testing.T) {
	var mo Motion
	for range 20 {
		mo.Step(ScenePhysarum, true)
	}
	if got := mo.Trivia(ScenePhysarum); got == phNoteReaching || got == phNoteReached {
		t.Fatal("no oat note before one is dropped")
	}
	mo.Send(ScenePhysarum, true)
	if got := mo.Trivia(ScenePhysarum); got != phNoteReaching {
		t.Fatalf("with a fresh oat dropped the note should explain the reach, got %q", got)
	}
	if r := mo.bio.physarum.readout(mo.state(ScenePhysarum), mo.Tick); r != "reaching for the new oat" {
		t.Fatalf("readout %q", r)
	}
	sim := mo.bio.physarum.sim
	var oat *phOat
	for k := range sim.oats {
		if sim.oats[k].dropped {
			oat = &sim.oats[k]
		}
	}
	bioStepUntil(t, &mo, ScenePhysarum, 3000, "reaching the oat", func() bool { return oat.reached != 0 })
	if got := mo.Trivia(ScenePhysarum); got != phNoteReached {
		t.Fatalf("just reached, the note should say so, got %q", got)
	}
	bioStepUntil(t, &mo, ScenePhysarum, 3000, "the reach going stale", func() bool { return sim.step-oat.reached >= phReachedSteps })
	if got := mo.Trivia(ScenePhysarum); got == phNoteReached || got == phNoteReaching {
		t.Fatalf("a while after the reach its note should go, got %q", got)
	}
}

func TestTriviaBioTuring(t *testing.T) {
	var mo Motion
	for range 10 {
		mo.Step(SceneTuring, true)
	}
	if got := mo.Trivia(SceneTuring); got != "" && got != turingNotes[0] {
		t.Fatalf("a fresh skin holding leopard spots has no event, got %q", got)
	}
	if s := bioStanding(&mo, SceneTuring); !stdslices.Contains(s, turingRegimeNotes[0]) {
		t.Fatal("the standing notes should include the regime on show (leopard)")
	}
	mo.Send(SceneTuring, true)
	mo.Step(SceneTuring, true)
	if got := mo.Trivia(SceneTuring); got != turNoteWound {
		t.Fatalf("with a patch wiped the note should explain it, got %q", got)
	}
	s := &mo.bio.turing
	bioStepUntil(t, &mo, SceneTuring, 2000, "regrowth", func() bool { return s.steps-s.woundAt >= turWoundSteps })
	if got := mo.Trivia(SceneTuring); got == turNoteWound {
		t.Fatal("once regrown the wound note should go")
	}
	// A new regime blooming: its note shows through the first part of the transition.
	s.steps = turSegment + 100
	if r := s.readout(mo.state(SceneTuring), mo.Tick); r != "leopard → labyrinth" {
		t.Fatalf("readout %q", r)
	}
	if got := mo.Trivia(SceneTuring); got != turingShiftNotes[1] {
		t.Fatalf("as the labyrinth blooms the note should say so, got %q", got)
	}
	s.steps = turSegment + turTrans*3/4
	if got := mo.Trivia(SceneTuring); got == turingShiftNotes[1] {
		t.Fatal("late in the transition its note should give way")
	}
	if st := bioStanding(&mo, SceneTuring); !stdslices.Contains(st, turingRegimeNotes[1]) || stdslices.Contains(st, turingRegimeNotes[0]) {
		t.Fatal("the regime note should follow the regime")
	}
}

func TestTriviaBioAntsCrumb(t *testing.T) {
	var mo Motion
	for range 100 {
		mo.Step(SceneAnts, true)
	}
	if got := mo.Trivia(SceneAnts); got == antsNoteCrumb || got == antsNoteTrail {
		t.Fatal("no crumb note before a crumb falls")
	}
	mo.Send(SceneAnts, true)
	if got := mo.Trivia(SceneAnts); got != antsNoteCrumb {
		t.Fatalf("with a crumb just dropped the note should explain it, got %q", got)
	}
	var crumb *antFood
	for i := range mo.bio.ants.foods {
		if f := &mo.bio.ants.foods[i]; f.active && f.slot < 0 {
			crumb = f
		}
	}
	bioStepUntil(t, &mo, SceneAnts, 1000, "the first piece home", func() bool { return crumb.home >= 1 })
	if got := mo.Trivia(SceneAnts); got != antsNoteTrail {
		t.Fatalf("with pieces coming home the note should explain the trail, got %q", got)
	}
	bioStepUntil(t, &mo, SceneAnts, 2000, "the trail settling", func() bool { return crumb.home > antNewFind || !crumb.active })
	if got := mo.Trivia(SceneAnts); got == antsNoteTrail || got == antsNoteCrumb {
		t.Fatalf("once the trail is established its note should go, got %q", got)
	}
}

func TestTriviaBioAbyss(t *testing.T) {
	// Before the first tick the scene is drawn already running, alarm included.
	var fresh Motion
	fresh.Send(SceneAbyss, false)
	if got := fresh.Trivia(SceneAbyss); got != abyssNoteAlarm {
		t.Fatalf("an alarm drawn on a fresh scene should be explained, got %q", got)
	}
	if fresh.bio.abyss.started {
		t.Fatal("Trivia should not start the scene")
	}

	var mo Motion
	for range 10 {
		mo.Step(SceneAbyss, true)
	}
	if got := mo.Trivia(SceneAbyss); got == abyssNoteAlarm {
		t.Fatal("no alarm note before Enter")
	}
	mo.Send(SceneAbyss, true)
	for range abyssAlarmLen - 1 {
		mo.Step(SceneAbyss, true)
		if got := mo.Trivia(SceneAbyss); got != abyssNoteAlarm {
			t.Fatalf("during the alarm the note should explain it, got %q", got)
		}
	}
	if r := mo.bio.abyss.readout(mo.state(SceneAbyss), mo.Tick); r != "Atolla's burglar alarm" {
		t.Fatalf("readout %q", r)
	}
	mo.Step(SceneAbyss, true)
	if got := mo.Trivia(SceneAbyss); got == abyssNoteAlarm {
		t.Fatal("after the alarm its note should go")
	}

	// The siphonophore's note takes a standing turn only while it crosses the middle.
	var near, far Motion
	near.Drift = (0.5 - 0.36) * abyssSiphPass * warpIdleDrift // the float right in the middle
	if s := bioStanding(&near, SceneAbyss); !stdslices.Contains(s, abyssNoteSiph) {
		t.Fatal("with the siphonophore crossing the middle its note should take a turn")
	}
	if s := bioStanding(&far, SceneAbyss); stdslices.Contains(s, abyssNoteSiph) || !stdslices.Contains(s, abyssNoteCold) {
		t.Fatal("with the siphonophore off to the side its note should wait")
	}
}
