package pixel

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

var mathsTriviaScenes = []Scene{SceneJulia, SceneApollonian, ScenePenrose, ScenePrimes, SceneSunflower,
	SceneFourier, SceneZeta, SceneHopf, SceneTesseract}

// mathsTriviaAll is every note the maths scenes can show, each formatted variant included.
func mathsTriviaAll() map[string][]string {
	all := map[string][]string{
		"julia":      append(append([]string{juliaOrbitNote, juliaEscapeNote, juliaDustNote}, juliaHoldNotes[:]...), juliaNotes...),
		"apollonian": append([]string{apollonianEnterNote}, apollonianNotes...),
		"penrose":    append([]string{penroseEnterNote, penroseSplitNote}, penroseNotes...),
		"primes":     append(append([]string{primesEulerNote, primesRichNote}, primesNotes...), primesNotes41[0]),
		"sunflower":  append([]string{sunflowerDetuneNote}, sunflowerNotes...),
		"fourier":    append([]string(nil), fourierNotes...),
		"zeta":       append([]string{zetaDoneNote}, zetaNotes...),
		"hopf":       append([]string{hopfLinkNote}, hopfNotes...),
		"tesseract":  append(append([]string(nil), tessNotes[:]...), tesseractNotes...),
	}
	for _, sh := range fourierShapes() {
		all["fourier"] = append(all["fourier"], fourierNewNote(sh.name), fourierSkeletonNote(sh.cum[fourierSkeleton]))
	}
	for k, t := range zetaData().zeros {
		all["zeta"] = append(all["zeta"], zetaZeroNote(k, t), zetaNextNote(t))
	}
	return all
}

// Every maths note, in every variant, is short, plain and calm; every scene has standing notes.
func TestTriviaMathsNotesAreShort(t *testing.T) {
	for name, notes := range mathsTriviaAll() {
		for _, n := range notes {
			if n == "" || len([]rune(n)) > 170 {
				t.Errorf("%s: note empty or too long (%d runes): %q", name, len([]rune(n)), n)
			}
			if strings.Contains(n, "!") {
				t.Errorf("%s: no exclamation marks: %q", name, n)
			}
		}
	}
	var mo Motion
	for _, sc := range mathsTriviaScenes {
		st := mo.state(sc)
		var standing []string
		switch sc {
		case SceneJulia:
			_, standing = triviaJulia(&mo, st)
		case SceneApollonian:
			_, standing = triviaApollonian(&mo, st)
		case ScenePenrose:
			_, standing = triviaPenrose(&mo, st)
		case ScenePrimes:
			_, standing = triviaPrimes(&mo, st)
		case SceneSunflower:
			_, standing = triviaSunflower(&mo, st)
		case SceneFourier:
			_, standing = triviaFourier(&mo, st)
		case SceneZeta:
			_, standing = triviaZeta(&mo, st)
		case SceneHopf:
			_, standing = triviaHopf(&mo, st)
		case SceneTesseract:
			_, standing = triviaTesseract(&mo, st)
		}
		if len(standing) < 3 {
			t.Errorf("%s: want at least 3 standing notes, have %d", sc, len(standing))
		}
	}
	for i := range tessStanding {
		if tessStanding[i][0] != tessNotes[i] {
			t.Errorf("polytope %d: its own note should lead its standing notes", i)
		}
	}
}

// Trivia only reads: asking for a note, fresh or mid-scene, leaves the Motion as it was.
func TestTriviaMathsIsPure(t *testing.T) {
	for _, sc := range mathsTriviaScenes {
		var mo Motion
		before := mo
		_ = mo.Trivia(sc)
		if !reflect.DeepEqual(before, mo) {
			t.Errorf("%s: Trivia changed a fresh Motion", sc)
		}
		for range 5 {
			mo.Step(sc, true)
		}
		mo.Send(sc, true)
		mo.Step(sc, true)
		before = mo
		_ = mo.Trivia(sc)
		if !reflect.DeepEqual(before, mo) {
			t.Errorf("%s: Trivia changed a Motion mid-event", sc)
		}
	}
}

// triviaMathsSteps steps a scene n ticks.
func triviaMathsSteps(mo *Motion, sc Scene, n int) {
	for range n {
		mo.Step(sc, true)
	}
}

// Julia names the set it holds at, shows 0's orbit on Enter, and says when the set is dust.
func TestTriviaJulia(t *testing.T) {
	var mo Motion
	if got := mo.Trivia(SceneJulia); got != juliaHoldNotes[juRabbit] {
		t.Fatalf("a fresh julia opens on the rabbit, got %q", got)
	}
	mo.Send(SceneJulia, true)
	mo.Step(SceneJulia, true)
	if got := mo.Trivia(SceneJulia); got != juliaOrbitNote {
		t.Fatalf("Enter should explain 0's orbit, got %q", got)
	}
	triviaMathsSteps(&mo, SceneJulia, pixelEventTicks)
	if got := mo.Trivia(SceneJulia); got == juliaOrbitNote {
		t.Fatal("the orbit note should go with the orbit")
	}
	// Each hold names its set; on the leg to the dendrite the set turns to dust; on the leg
	// to the Siegel disk (inside the set) there's no event note.
	at := func(q float64) Motion {
		return Motion{Pos: wrapModF(q-juOpenQ, 1) * juTypeLoop}
	}
	for k := range juliaHoldNotes {
		m := at(juHoldQ(k, 0.5))
		if got := m.Trivia(SceneJulia); got != juliaHoldNotes[k] {
			t.Errorf("hold %d: got %q", k, got)
		}
	}
	dust := false
	for i := range juLoop {
		if juLoop[i].hold() || juLoop[i].stop != juDendrite {
			continue
		}
		m := at(juQ(i, 0.5))
		dust = m.Trivia(SceneJulia) == juliaDustNote
		m.Send(SceneJulia, true)
		if got := m.Trivia(SceneJulia); dust && got != juliaEscapeNote {
			t.Errorf("Enter in the dust should say 0's orbit escapes, got %q", got)
		}
	}
	if !dust {
		t.Error("halfway to the dendrite the set should be dust")
	}
	for i := range juLoop {
		if !juLoop[i].hold() && juLoop[i].stop == juSiegel {
			m := at(juQ(i, 0.5))
			m.Tick = triviaShown // between standing notes
			if got := m.Trivia(SceneJulia); got != "" {
				t.Errorf("on the way to the Siegel disk there's no event, got %q", got)
			}
		}
	}
}

// The apollonian explains the Descartes quadruple Enter lights, while it's lit.
func TestTriviaApollonian(t *testing.T) {
	mo := Motion{Tick: triviaShown}
	if got := mo.Trivia(SceneApollonian); got != "" {
		t.Fatalf("quiet before Enter, got %q", got)
	}
	mo.Send(SceneApollonian, true)
	mo.Step(SceneApollonian, true)
	if got := mo.Trivia(SceneApollonian); got != apollonianEnterNote {
		t.Fatalf("Enter should explain the quadruple, got %q", got)
	}
	triviaMathsSteps(&mo, SceneApollonian, pixelEventTicks)
	if got := mo.Trivia(SceneApollonian); got == apollonianEnterNote {
		t.Fatal("the quadruple's note should go with it")
	}
}

// Penrose explains the arcs Enter lights, and the generation hand-over for a stretch of it.
func TestTriviaPenrose(t *testing.T) {
	at := func(f float64) Motion {
		return Motion{Pos: (f - penOpen + 2) * penTypeLevel, Tick: triviaShown}
	}
	for _, c := range []struct {
		f    float64
		want string
	}{{0.1, ""}, {0.4, ""}, {0.6, penroseSplitNote}, {0.8, penroseSplitNote}, {0.9, ""}} {
		m := at(c.f)
		if got := m.Trivia(ScenePenrose); got != c.want {
			t.Errorf("at %.2f of a generation: got %q, want %q", c.f, got, c.want)
		}
	}
	mo := at(0.1)
	mo.Send(ScenePenrose, true)
	mo.Step(ScenePenrose, true)
	if got := mo.Trivia(ScenePenrose); got != penroseEnterNote {
		t.Fatalf("Enter should explain the arcs, got %q", got)
	}
	triviaMathsSteps(&mo, ScenePenrose, pixelEventTicks)
	if got := mo.Trivia(ScenePenrose); got == penroseEnterNote {
		t.Fatal("the arcs' note should go with the light")
	}
}

// Primes names Euler's polynomial when Enter traces it (from 41), the richest diagonal
// otherwise, and keeps an Euler note among the standing ones only on the spiral from 41.
func TestTriviaPrimes(t *testing.T) {
	for loop := range 2 {
		const ph = 0.3
		mo := Motion{Pos: (ph - primesOpen + float64(loop) + 2) * primesTypeLoop, Tick: triviaShown}
		_, standing := triviaPrimes(&mo, mo.state(ScenePrimes))
		if hasEuler := standing[0] == primesNotes41[0]; hasEuler != (loop == 1) {
			t.Errorf("loop %d: the Euler standing note should show only from 41", loop)
		}
		mo.Send(ScenePrimes, true)
		mo.Step(ScenePrimes, true)
		want := primesRichNote
		if loop == 1 {
			want = primesEulerNote
		}
		if got := mo.Trivia(ScenePrimes); got != want {
			t.Errorf("loop %d: Enter's note is %q, want %q", loop, got, want)
		}
		if loop == 1 && !strings.HasPrefix(mo.Readout(ScenePrimes, nil), "n² + n + 41") {
			t.Errorf("from 41 the glint should be on Euler's diagonal, readout %q", mo.Readout(ScenePrimes, nil))
		}
		triviaMathsSteps(&mo, ScenePrimes, pixelEventTicks)
		mo.Tick = triviaShown
		if got := mo.Trivia(ScenePrimes); got != "" {
			t.Errorf("loop %d: the glint's note should go with it, got %q", loop, got)
		}
	}
}

// The sunflower explains the spokes for as long as the angle is detuned.
func TestTriviaSunflower(t *testing.T) {
	mo := Motion{Tick: triviaShown}
	if got := mo.Trivia(SceneSunflower); got != "" {
		t.Fatalf("quiet before Enter, got %q", got)
	}
	mo.Send(SceneSunflower, true)
	for range sfDetuneEnd - 1 {
		mo.Step(SceneSunflower, true)
		if got := mo.Trivia(SceneSunflower); got != sunflowerDetuneNote {
			t.Fatalf("tick %d of the detune: got %q", mo.Tick, got)
		}
	}
	triviaMathsSteps(&mo, SceneSunflower, 2)
	if got := mo.Trivia(SceneSunflower); got == sunflowerDetuneNote {
		t.Fatal("back on the golden angle, the spokes' note should go")
	}
}

// Fourier explains Enter's skeleton while it shows, and names each new drawing as it starts.
func TestTriviaFourier(t *testing.T) {
	var mo Motion
	mo.Tick = triviaShown
	if got := mo.Trivia(SceneFourier); got != "" {
		t.Fatalf("a fresh scene opens mid-drawing, quiet, got %q", got)
	}
	mo.Step(SceneFourier, true)
	mo.Send(SceneFourier, true)
	s := &mo.bio.fourier
	skel := fourierSkeletonNote(fourierShapes()[s.d].cum[fourierSkeleton])
	for range fourierEnterLen - 1 {
		mo.Step(SceneFourier, true)
		if got := mo.Trivia(SceneFourier); got != skel {
			t.Fatalf("while the skeleton shows: got %q", got)
		}
	}
	mo.Step(SceneFourier, true)
	if got := mo.Trivia(SceneFourier); got == skel {
		t.Fatal("the skeleton's note should go with it")
	}
	d := s.d
	for i := 0; s.d == d; i++ {
		if i > 2000 {
			t.Fatal("the next drawing never came")
		}
		mo.Step(SceneFourier, true)
	}
	if got, want := mo.Trivia(SceneFourier), fourierNewNote(fourierShapes()[s.d].name); got != want {
		t.Fatalf("a new drawing should be named: got %q, want %q", got, want)
	}
	for s.phase < fourierNewFor {
		mo.Step(SceneFourier, true)
	}
	mo.Tick = triviaShown
	if got := mo.Trivia(SceneFourier); got != "" {
		t.Fatalf("once it's drawing, the arrival note should go, got %q", got)
	}
}

// Zeta names each zero as the curve passes through it (as the readout does), the next zero
// on Enter, and the end of the pass in the dissolve.
func TestTriviaZeta(t *testing.T) {
	c := zetaData()
	open := c.pts[c.atT(zetaOpenT)].s
	end := c.pts[c.zeroAt[len(c.zeroAt)-1]].s
	at := func(s float64) Motion { // the head at pace s, a pass on
		return Motion{Pos: (s + end + zetaFadeS - open) / zetaTypeRate, Tick: triviaShown}
	}
	for k := range c.zeros {
		s := c.pts[c.zeroAt[k]].s
		m := at(s + 0.5)
		if got := m.Trivia(SceneZeta); got != zetaZeroNote(k, c.zeros[k]) {
			t.Fatalf("just past zero %d: got %q", k+1, got)
		}
		if r := m.Readout(SceneZeta, nil); !strings.HasPrefix(r, "zero #"+strconv.Itoa(k+1)+" ") {
			t.Fatalf("the readout should agree on zero %d: %q", k+1, r)
		}
	}
	// Midway between two zeros, it's quiet; Enter lights the way to the next.
	s5, s6 := c.pts[c.zeroAt[4]].s, c.pts[c.zeroAt[5]].s
	if s6-s5 < 2*zetaFlashS*1.6 {
		t.Fatal("zeros 5 and 6 should be far enough apart for a quiet stretch")
	}
	mo := at(s6 - 0.2*(s6-s5))
	if got := mo.Trivia(SceneZeta); got != "" {
		t.Fatalf("between zeros it's quiet, got %q", got)
	}
	mo.Send(SceneZeta, true)
	mo.Step(SceneZeta, true)
	if got := mo.Trivia(SceneZeta); got != zetaNextNote(c.zeros[5]) {
		t.Fatalf("Enter should light the way to zero 6, got %q", got)
	}
	triviaMathsSteps(&mo, SceneZeta, pixelEventTicks)
	if got := mo.Trivia(SceneZeta); got == zetaNextNote(c.zeros[5]) {
		t.Fatal("the look-ahead's note should go with it")
	}
	m := at(end + zetaFadeS*0.8) // past the last zero's own note
	if got := m.Trivia(SceneZeta); got != zetaDoneNote {
		t.Fatalf("in the dissolve: got %q", got)
	}
}

// Hopf explains the linked pair for as long as it's lit.
func TestTriviaHopf(t *testing.T) {
	mo := Motion{Tick: triviaShown}
	if got := mo.Trivia(SceneHopf); got != "" {
		t.Fatalf("quiet before Enter, got %q", got)
	}
	mo.Send(SceneHopf, true)
	for range hopfEvEnd - 1 {
		mo.Step(SceneHopf, true)
		if got := mo.Trivia(SceneHopf); got != hopfLinkNote {
			t.Fatalf("while the pair is lit: got %q", got)
		}
	}
	triviaMathsSteps(&mo, SceneHopf, 2)
	if got := mo.Trivia(SceneHopf); got == hopfLinkNote {
		t.Fatal("the pair's note should go with it")
	}
}

// The tesseract introduces each polytope as it morphs in and for a moment after, then lets
// the standing notes (its own first) take turns.
func TestTriviaTesseract(t *testing.T) {
	var mo Motion
	if got := mo.Trivia(SceneTesseract); got != tessNotes[tessT8] {
		t.Fatalf("a fresh scene leads with the tesseract's own note, got %q", got)
	}
	mo.Tick = triviaShown
	if got := mo.Trivia(SceneTesseract); got != "" {
		t.Fatalf("quiet between notes, got %q", got)
	}
	mo.Send(SceneTesseract, true)
	mo.Step(SceneTesseract, true)
	if got := mo.Trivia(SceneTesseract); got != tessNotes[tessT16] {
		t.Fatalf("morphing in, the 16-cell is introduced, got %q", got)
	}
	triviaMathsSteps(&mo, SceneTesseract, tessMorphTicks+tessCoolTicks/2)
	if got := mo.Trivia(SceneTesseract); got != tessNotes[tessT16] {
		t.Fatalf("just arrived, the 16-cell's note stays a moment, got %q", got)
	}
	triviaMathsSteps(&mo, SceneTesseract, tessCoolTicks)
	mo.Tick = triviaEvery * 6
	if got := mo.Trivia(SceneTesseract); got != tessNotes[tessT16] {
		t.Fatalf("its standing notes now lead with the 16-cell, got %q", got)
	}
	mo.Tick = triviaEvery*6 + triviaShown
	if got := mo.Trivia(SceneTesseract); got != "" {
		t.Fatalf("settled, the morph's note should have gone, got %q", got)
	}
}

// At the end of the wind-back, with too few numbers for a diagonal, Enter traces nothing and
// the note says nothing; the spiral from 41 doesn't claim the squares' corner line.
func TestTriviaPrimesNoGlintNoNote(t *testing.T) {
	for _, n := range primesNotes41 {
		if strings.Contains(n, "perfect squares") {
			t.Errorf("the squares only line up on the spiral from 1: %q", n)
		}
	}
	sz := prShotSizes()[1]
	none, some := false, false
	for _, ph := range []float64{0.9, 0.95, 0.98, 0.99, 0.995, 0.998, 0.9995} {
		for loop := range 2 {
			mo := Motion{Pos: (ph - primesOpen + float64(loop) + 2) * primesTypeLoop, Tick: triviaShown}
			mo.Frame(ScenePrimes, sz.cols, sz.rows, sz.an, nil)
			mo.Send(ScenePrimes, true)
			mo.Frame(ScenePrimes, sz.cols, sz.rows, sz.an, nil)
			got := mo.Trivia(ScenePrimes)
			if mo.bio.primes.pick.g == nil {
				none = true
				if got != "" {
					t.Errorf("ph %.4f loop %d: no glint, but the note says %q", ph, loop, got)
				}
			} else {
				some = true
				if got == "" {
					t.Errorf("ph %.4f loop %d: a glint, but no note", ph, loop)
				}
			}
		}
	}
	if !none || !some {
		t.Fatalf("want phases both with and without a glint (none %v, some %v)", none, some)
	}
}
