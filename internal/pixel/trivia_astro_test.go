package pixel

import (
	"math"
	"strings"
	"testing"
)

var astroTriviaFns = map[Scene]func(*Motion, ambientState) (string, []string){
	SceneWarp: triviaWarp, SceneEuropa: triviaEuropa, SceneQuasar: triviaQuasar,
	SceneSupernova: triviaSupernova, ScenePulsar: triviaPulsar, SceneBinary: triviaBinary,
	SceneComet: triviaComet, SceneJupiter: triviaJupiter, SceneSaturn: triviaSaturn,
	SceneEarth: triviaEarth, SceneNebula: triviaNebula, SceneCollision: triviaCollision,
	SceneTransit: triviaTransit, SceneGalaxy: triviaGalaxy,
}

// astroNotes is every note the space scenes can show.
func astroNotes() []string {
	notes := []string{
		warpJumpNote, warpHyperNote, europaFlybyNote, europaFlashNote, quasarFlareNote,
		snDimNote, snCollapseNote, snBreakoutNote, snEchoNote, snCoreNote, pulsarGlitchNote,
		binaryNovaNote, binaryMergerNote, binaryShellNote, binaryNewPairNote,
		cometOutburstNote, cometPerihelionNote, cometDisconnectNote,
		jupiterImpactNote, jupiterScarNote, jupiterGRSNote, jupiterHotSpotNote, jupiterShadowNote,
		jupiterEclipseNote, jupiterIoNote, saturnSpokesNote, saturnGapNote, saturnShadowNote,
		saturnRingShadow, earthLightningNote, earthSunsetNote, earthSunriseNote, earthGlintNote,
		earthCloudNote, nebulaBirthNote, nebulaSupernovaNote, nebulaRemnantNote, nebulaGasNote,
		nebulaNewShellNote, quasarLobeNote, collisionStarburstNote, transitFlareNote, transitDipNote, galaxySupernovaNote,
	}
	for _, list := range [][]string{
		warpNotes, europaNotes, quasarNotes, quasarDiskNotes, quasarConeNotes, quasarHostNotes,
		quasarShellNotes, quasarWideNotes, snGiantNotes, snDebrisNotes, snRemnantNotes, pulsarNotes, binaryNotes,
		cometNotes, jupiterNotes, saturnNotes, earthDayNotes, earthNightNotes, nebulaNotes,
		collisionNotes, collisionApproachNotes, collisionTailNotes, collisionMergedNotes,
		transitNotes, galaxyNotes,
	} {
		notes = append(notes, list...)
	}
	return notes
}

// Every space note is short, plain and calm: at most 170 runes, no exclamation marks.
func TestAstroTriviaNotesStayShort(t *testing.T) {
	for _, n := range astroNotes() {
		if r := len([]rune(n)); r == 0 || r > 170 {
			t.Errorf("note is %d runes: %q", r, n)
		}
		if strings.Contains(n, "!") {
			t.Errorf("no exclamation marks: %q", n)
		}
	}
}

// Every space scene always has at least three standing notes, wherever its story has got to,
// and every note it returns is one of the known (length-checked) ones.
func TestAstroTriviaAlwaysHasStandingNotes(t *testing.T) {
	Warm()
	known := map[string]bool{}
	for _, n := range astroNotes() {
		known[n] = true
	}
	for sc, fn := range astroTriviaFns {
		var mo Motion
		for i := 0; i < 400; i++ {
			mo.Pos = float64(i) * 37.3
			mo.Drift = float64(i%7) * 11
			mo.Tick = i * 41
			event, standing := fn(&mo, mo.state(sc))
			if len(standing) < 3 {
				t.Fatalf("%s at pos %.0f: only %d standing notes", sc, mo.Pos, len(standing))
			}
			for _, n := range append([]string{event}, standing...) {
				if n != "" && !known[n] {
					t.Fatalf("%s: unlisted note %q", sc, n)
				}
			}
		}
		if got := mo.Trivia(sc); len([]rune(got)) > 170 {
			t.Fatalf("%s: note too long: %q", sc, got)
		}
	}
}

// eventNote is the scene's event note now.
func eventNote(mo *Motion, sc Scene) string {
	e, _ := astroTriviaFns[sc](mo, mo.state(sc))
	return e
}

func standingHas(mo *Motion, sc Scene, note string) bool {
	_, s := astroTriviaFns[sc](mo, mo.state(sc))
	for _, n := range s {
		if n == note {
			return true
		}
	}
	return false
}

// stepFor steps the scene n ticks.
func stepFor(mo *Motion, sc Scene, n int) {
	for range n {
		mo.Step(sc, true)
	}
}

// Enter's micro-event: each scene's note shows while it plays and is gone after.
func TestAstroTriviaExplainsEnterWhileItShows(t *testing.T) {
	Warm()
	cases := []struct {
		sc   Scene
		pos  float64 // somewhere quiet in the scene's story
		note string
	}{
		{SceneWarp, 0, warpJumpNote},
		{SceneEuropa, 150, europaFlashNote},
		{SceneQuasar, 0, quasarFlareNote},
		{ScenePulsar, 0, pulsarGlitchNote},
		{SceneBinary, 0, binaryNovaNote},
		{SceneComet, 600, cometOutburstNote},
		{SceneSaturn, 0, saturnSpokesNote},
		{SceneEarth, 300, earthLightningNote},
		{SceneCollision, 0, collisionStarburstNote},
		{SceneTransit, 0, transitFlareNote},
		{SceneGalaxy, 0, galaxySupernovaNote},
	}
	for _, c := range cases {
		var mo Motion
		mo.Pos = c.pos
		mo.Send(c.sc, true)
		mo.Vel = 0 // hold still, so only the event changes
		mo.Step(c.sc, true)
		if got := eventNote(&mo, c.sc); got != c.note {
			t.Errorf("%s: during Enter's event the note should explain it, got %q", c.sc, got)
		}
		if got := mo.Trivia(c.sc); got != c.note {
			t.Errorf("%s: Trivia should show the event note, got %q", c.sc, got)
		}
		stepFor(&mo, c.sc, EventTicks)
		if got := eventNote(&mo, c.sc); got == c.note {
			t.Errorf("%s: once the event is over its note should go", c.sc)
		}
	}
}

// Warp: typing flat out opens hyperspace, and the note says it's fiction.
func TestAstroTriviaWarpHyperspace(t *testing.T) {
	var mo Motion
	if got := eventNote(&mo, SceneWarp); got != "" {
		t.Fatalf("holding still there's no event, got %q", got)
	}
	mo.Vel = MaxVel
	if got := eventNote(&mo, SceneWarp); got != warpHyperNote {
		t.Fatalf("in hyperspace the note should explain it, got %q", got)
	}
}

// Europa: the scene opens at a flyby; mid-loop there's none.
func TestAstroTriviaEuropaFlyby(t *testing.T) {
	var mo Motion
	if got := eventNote(&mo, SceneEuropa); got != europaFlybyNote {
		t.Fatalf("the tour opens at a flyby, got %q", got)
	}
	mo.Pos = europaOrbitT / 2
	if got := eventNote(&mo, SceneEuropa); got != "" {
		t.Fatalf("mid-loop there's no flyby, got %q", got)
	}
}

// The quasar's standing notes follow its zoom.
func TestAstroTriviaQuasarFollowsTheZoom(t *testing.T) {
	var mo Motion
	if !standingHas(&mo, SceneQuasar, quasarDiskNotes[0]) {
		t.Fatal("close in, the notes should be about the disk")
	}
	mo.Pos = 0.7 * qCycleDots // zoomed far out (z ≈ 5.1)
	if !standingHas(&mo, SceneQuasar, quasarShellNotes[0]) || standingHas(&mo, SceneQuasar, quasarDiskNotes[0]) {
		t.Fatal("zoomed out, the notes should be about the shells and lobes")
	}
	mo.Pos = qHold * qCycleDots * 0.99 // the widest view
	if !standingHas(&mo, SceneQuasar, quasarWideNotes[1]) || standingHas(&mo, SceneQuasar, quasarShellNotes[0]) {
		t.Fatal("at the widest view, the shells have gone into the glare")
	}
}

// The supernova narrates its star's death: collapse, breakout, then the debris and the
// remnant; Enter after the blast is a light echo; and the Great Dimming has its note.
func TestAstroTriviaSupernovaStory(t *testing.T) {
	var mo Motion
	if got := eventNote(&mo, SceneSupernova); got != "" || !standingHas(&mo, SceneSupernova, snGiantNotes[0]) {
		t.Fatalf("the scene opens on the quiet supergiant, got %q", got)
	}
	mo.Send(SceneSupernova, true)
	mo.Step(SceneSupernova, true)
	if got := eventNote(&mo, SceneSupernova); got != snCollapseNote {
		t.Fatalf("Enter sets off the collapse, got %q", got)
	}
	seen := map[string]bool{}
	for range 4000 {
		mo.Step(SceneSupernova, true)
		e := eventNote(&mo, SceneSupernova)
		seen[e] = true
		if e == "" && standingHas(&mo, SceneSupernova, snDebrisNotes[0]) {
			break
		}
	}
	if !seen[snBreakoutNote] {
		t.Fatal("the breakout should have its note")
	}
	if got := eventNote(&mo, SceneSupernova); got != "" {
		t.Fatalf("among the debris there's no event, got %q", got)
	}
	mo.Send(SceneSupernova, true)
	mo.Vel = 0
	if got := eventNote(&mo, SceneSupernova); got != snEchoNote {
		t.Fatalf("Enter after the blast is a light echo, got %q", got)
	}
	stepFor(&mo, SceneSupernova, EventTicks)
	if got := eventNote(&mo, SceneSupernova); got != "" {
		t.Fatalf("the echo's note goes with it, got %q", got)
	}
	var later Motion
	later.Pos = (1 + (snRemnant+snRebirth)/2 - snStart) * snCycleDots
	if !standingHas(&later, SceneSupernova, snRemnantNotes[0]) {
		t.Fatal("late on, the notes should be about the remnant")
	}
	later.Pos = (1 + (snDimFrom+snDimTo)/2 - snStart) * snCycleDots
	if got := eventNote(&later, SceneSupernova); got != snDimNote {
		t.Fatalf("the Great Dimming should have its note, got %q", got)
	}
}

// The binary's merger, its shell and the new pair each have a note; Enter during the merger
// isn't a nova.
func TestAstroTriviaBinaryMerger(t *testing.T) {
	at := func(u float64) *Motion {
		return &Motion{Pos: (u - binaryStart) * binaryCycle}
	}
	for u, want := range map[float64]string{
		0.5: "", 0.81: binaryMergerNote, 0.87: binaryShellNote, 0.95: binaryNewPairNote,
	} {
		if got := eventNote(at(u), SceneBinary); got != want {
			t.Errorf("at %.2f of the cycle: got %q, want %q", u, got, want)
		}
	}
	mo := at(0.81)
	mo.Send(SceneBinary, true)
	if got := eventNote(mo, SceneBinary); got != binaryMergerNote {
		t.Fatalf("during the merger Enter isn't a nova, got %q", got)
	}
}

// The comet's perihelion and the ion tail snapping off show while they're happening.
func TestAstroTriviaCometEvents(t *testing.T) {
	mo := &Motion{Pos: (1 - cometStart) * cometOrbitDots}
	if got := eventNote(mo, SceneComet); got != cometPerihelionNote {
		t.Fatalf("at perihelion, got %q", got)
	}
	saw, quiet := false, false
	for p := 0.0; p < 6*cometOrbitDots; p += 7 {
		mo.Pos = p
		got := eventNote(mo, SceneComet)
		dc := p/600 + 0.45
		dc -= math.Floor(dc)
		if got == cometDisconnectNote {
			saw = true
			if dc >= 0.4 {
				t.Fatalf("pos %.0f: no disconnection is drawn, but the note shows", p)
			}
		}
		if got == "" {
			quiet = true
		}
	}
	if !saw || !quiet {
		t.Fatalf("the disconnection should come and go (saw %v, quiet %v)", saw, quiet)
	}
}

// Jupiter: the impact's plume, then its scar as the planet turns it into view, gone once
// it fades.
func TestAstroTriviaJupiterImpactAndScar(t *testing.T) {
	var mo Motion
	stepFor(&mo, SceneJupiter, 5)
	mo.Send(SceneJupiter, true)
	if got := eventNote(&mo, SceneJupiter); got != jupiterImpactNote {
		t.Fatalf("the impact should have its note, got %q", got)
	}
	stepFor(&mo, SceneJupiter, jupiterPlume)
	if got := eventNote(&mo, SceneJupiter); got == jupiterImpactNote {
		t.Fatal("once the plume has fallen back its note should go")
	}
	scar := false
	for range 2000 {
		mo.Step(SceneJupiter, true)
		if eventNote(&mo, SceneJupiter) == jupiterScarNote {
			scar = true
			break
		}
	}
	if !scar {
		t.Fatal("the scar should turn into view and get its note")
	}
	stepFor(&mo, SceneJupiter, jupiterScarTicks)
	if got := eventNote(&mo, SceneJupiter); got != "" {
		t.Fatalf("the faded scar has no note, got %q", got)
	}
}

// Jupiter's moon slot names a shadow only while one is on the clouds.
func TestAstroTriviaJupiterShadowSlot(t *testing.T) {
	var mo Motion
	with, without := false, false
	for i := 0; i < 4000; i++ {
		mo.Pos = float64(i) * 3
		days := jupiterDays(mo.Pos, 0)
		shadow := false
		for _, v := range jupiterMoonsAt(days, 0) {
			shadow = shadow || v.shadow
		}
		has := standingHas(&mo, SceneJupiter, jupiterShadowNote)
		if has != shadow {
			t.Fatalf("day %.2f: shadow on the clouds %v, shadow note %v", days, shadow, has)
		}
		with, without = with || has, without || !has
	}
	if !with || !without {
		t.Fatal("shadows should come and go")
	}
}

// Saturn: the probe threading the Cassini Division.
func TestAstroTriviaSaturnGap(t *testing.T) {
	mo := &Motion{Pos: 0.2 * saturnProbeDots} // s = 0.5
	if got := eventNote(mo, SceneSaturn); got != saturnGapNote {
		t.Fatalf("threading the gap, got %q", got)
	}
	mo.Pos = 0
	if got := eventNote(mo, SceneSaturn); got != "" {
		t.Fatalf("on the way in, got %q", got)
	}
}

// Earth: sunset, sunrise, and notes for the day side and the night side.
func TestAstroTriviaEarthDayAndNight(t *testing.T) {
	at := func(s float64) *Motion { return &Motion{Pos: (s + 1 - earthStart) * earthOrbitDots} }
	if got := eventNote(at(0.5), SceneEarth); got != earthSunsetNote {
		t.Fatalf("at the terminator, got %q", got)
	}
	if got := eventNote(at(0.995), SceneEarth); got != earthSunriseNote {
		t.Fatalf("at sunrise, got %q", got)
	}
	if got := eventNote(at(0.3), SceneEarth); got != "" {
		t.Fatalf("by day, got %q", got)
	}
	if !standingHas(at(0.3), SceneEarth, earthGlintNote) {
		t.Fatal("with the sun high, the glint has a note")
	}
	if !standingHas(at(0.1), SceneEarth, earthCloudNote) || standingHas(at(0.1), SceneEarth, earthGlintNote) {
		t.Fatal("early in the day, the glint may be off screen: the clouds take its turn")
	}
	if !standingHas(at(0.75), SceneEarth, earthNightNotes[0]) {
		t.Fatal("by night, the notes are about the night side")
	}
}

// The nebula: a newborn star, then a supernova (Enter) and the remnant it leaves.
func TestAstroTriviaNebulaBirthAndSupernova(t *testing.T) {
	mo := Motion{Tick: 1000} // switching to the scene some while after dxh started
	stepFor(&mo, SceneNebula, 5)
	if got := eventNote(&mo, SceneNebula); got != "" {
		t.Fatalf("opening the scene, what's already there isn't news, got %q", got)
	}
	if !standingHas(&mo, SceneNebula, nebulaGasNote) {
		t.Fatal("before any supernova, the last note is about the gas")
	}
	mo.Pos += nebulaIgniteDots // the next star switches on
	mo.Step(SceneNebula, true)
	if got := eventNote(&mo, SceneNebula); got != nebulaBirthNote {
		t.Fatalf("a newborn star should have its note, got %q", got)
	}
	stepFor(&mo, SceneNebula, nebulaBirthTicks)
	if got := eventNote(&mo, SceneNebula); got != "" {
		t.Fatalf("the newborn's note goes after a while, got %q", got)
	}
	mo.Send(SceneNebula, true)
	if got := eventNote(&mo, SceneNebula); got != nebulaSupernovaNote {
		t.Fatalf("Enter's supernova should have its note, got %q", got)
	}
	stepFor(&mo, SceneNebula, nebulaBlastTicks)
	if got := eventNote(&mo, SceneNebula); got != nebulaNewShellNote {
		t.Fatalf("after the shock, the new shell has its note, got %q", got)
	}
	stepFor(&mo, SceneNebula, nebulaShellTicks)
	if got := eventNote(&mo, SceneNebula); got != "" {
		t.Fatalf("the supernova's note goes after a while, got %q", got)
	}
	if !standingHas(&mo, SceneNebula, nebulaRemnantNote) {
		t.Fatal("the remnant it left should get a note")
	}
}

// The collision's notes follow its stages.
func TestAstroTriviaCollisionStages(t *testing.T) {
	run := collisionRun()
	var mo Motion
	if !standingHas(&mo, SceneCollision, collisionApproachNotes[0]) {
		t.Fatal("at the start the galaxies are approaching")
	}
	play := 1 - collideHold
	frameAt := func(i int) float64 { // pos for snapshot i
		u := (float64(i) + 0.5) / float64(run.playable()-1) * play
		return (u - collideStart) * collideCycleDots
	}
	mo.Pos = frameAt(run.firstPass + 5)
	if !standingHas(&mo, SceneCollision, collisionTailNotes[0]) {
		t.Fatal("after the first pass, the notes are about the tails")
	}
	mo.Pos = frameAt(run.merged + 2)
	if !standingHas(&mo, SceneCollision, collisionMergedNotes[0]) {
		t.Fatal("once the cores have merged, the notes say so")
	}
}

// The transit's note shows while a planet is crossing the star.
func TestAstroTriviaTransitDip(t *testing.T) {
	var mo Motion
	saw, quiet := false, false
	for p := 0.0; p < 3000; p += 3 {
		mo.Pos = p
		_, crossing := transitClassic.flux(p)
		got := eventNote(&mo, SceneTransit)
		if (got == transitDipNote) != (crossing > 0) {
			t.Fatalf("pos %.0f: crossing %d, note %q", p, crossing, got)
		}
		saw, quiet = saw || crossing > 0, quiet || crossing == 0
	}
	if !saw || !quiet {
		t.Fatal("planets should cross and clear the star")
	}
}
