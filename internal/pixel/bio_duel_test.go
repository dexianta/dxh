package pixel

import (
	"image"
	"image/color"
	"image/draw"
	"os"
	"strconv"
	"strings"
	"testing"
)

// duelTUI is a TUI-like layout for the strips: a wide terminal (the user's), the default test
// size, and a narrow one, each with its prose column, note corner and HUD.
type duelLayout struct {
	name       string
	cols, rows int
	top, bot   int // chat rows
	an         spaceAnchor
}

func duelLayouts() []duelLayout {
	return []duelLayout{
		{"wide", 240, 50, 2, 45, proseAnchor(240, 2, 45)},
		{"tui", 184, 44, 2, 39, proseAnchor(184, 2, 39)},
		{"narrow", 160, 40, 2, 35, proseAnchor(160, 2, 35)},
	}
}

// duelShotOf draws the scene's current frame on a cols×rows canvas.
func duelShotOf(mo *Motion, cols, rows int, an spaceAnchor) *dotCanvas {
	c := newDotCanvas(cols*2, rows*4)
	mo.bio.duel.draw(c, an, mo.state(SceneDuel), mo.Tick)
	return c
}

// duelCrop is the arena's cells, with a little room above for the heads and sparks.
func duelCrop(c *dotCanvas, an spaceAnchor, st ambientState, pad int) *image.RGBA {
	g := duelStageOf(c.w, c.h, an, st)
	img := canvasPNG(c)
	c0, c1 := int(g.x0)/2-pad, int(g.x1)/2+pad
	r1 := int(g.ground)/4 + 2
	r0 := r1 - 16
	return dnaCropCells(img, max(0, c0), c1, max(0, r0), r1)
}

// duelTUIFrame paints a TUI-like frame: grey bars for the prose, the note and the HUD (the
// note corner drawn so it is plain it stays clear), and the scene in the blank cells.
func duelTUIFrame(c *dotCanvas, lay duelLayout, note bool) *image.RGBA {
	img := canvasPNG(c)
	text := color.RGBA{0x6E, 0x76, 0x81, 0xFF}
	dim := color.RGBA{0x4A, 0x52, 0x5C, 0xFF}
	bar := func(col0, col1, row int, cl color.RGBA) {
		r := image.Rect(col0*8, row*16+5, col1*8, row*16+11)
		draw.Draw(img, r, &image.Uniform{color.RGBA{0x0D, 0x11, 0x17, 0xFF}}, image.Point{}, draw.Src)
		draw.Draw(img, r, &image.Uniform{cl}, image.Point{}, draw.Src)
	}
	gutter := 0
	switch {
	case lay.cols >= 184:
		gutter = 16
	case lay.cols >= 164:
		gutter = 14
	case lay.cols >= 150:
		gutter = 12
	}
	proseL, proseR := gutter+2, gutter+2+min(94, lay.cols-gutter-6)
	for row := lay.top; row <= lay.bot; row++ {
		if row%5 == 4 {
			continue
		}
		w := 60 + (row*37)%34
		bar(proseL, min(proseR, proseL+w), row, text)
	}
	hudW := 22
	right := lay.cols - 1
	bar(right-hudW, right, lay.bot, dim)
	if note {
		// as the TUI places it: its last row a row of air above where the fighters reach,
		// right-aligned at the HUD's right edge, the scene kept out of its box
		var mo Motion
		ceil, _ := mo.NoteCeiling(SceneDuel, lay.cols, lay.rows, lay.an)
		end := int(ceil)/4 - 2
		bg := color.RGBA{0x0D, 0x11, 0x17, 0xFF}
		draw.Draw(img, image.Rect((right-47)*8, (end-3)*16, right*8, (end+1)*16), &image.Uniform{bg}, image.Point{}, draw.Src)
		for i := 0; i < 4; i++ {
			bar(right-46, right-[]int{0, 3, 1, 9}[i], end-3+i, dim)
		}
	}
	// the composer rule
	draw.Draw(img, image.Rect(0, (lay.bot+2)*16+7, lay.cols*8, (lay.bot+2)*16+8), &image.Uniform{dim}, image.Point{}, draw.Src)
	return img
}

// TestDuelStrip renders the duel for eyeballing:
//
//	DXH_DUEL_STRIP=/tmp/duel go test ./internal/pixel -run TestDuelStrip
func TestDuelStrip(t *testing.T) {
	dir := os.Getenv("DXH_DUEL_STRIP")
	if dir == "" {
		t.Skip("set DXH_DUEL_STRIP=<dir> to write PNG strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// TUI-like frames: placement, with the note above the fighters and without it.
	for _, lay := range duelLayouts() {
		mo := Motion{Drift: 4}
		for i := 0; i < 30; i++ {
			if i%3 == 0 {
				mo.Key(false)
			}
			mo.Step(SceneDuel, true)
		}
		c := duelShotOf(&mo, lay.cols, lay.rows, lay.an)
		writePNG(t, dir+"/duel_tui_"+lay.name+".png", duelTUIFrame(c, lay, true))
		writePNG(t, dir+"/duel_tui_"+lay.name+"_nonote.png", duelTUIFrame(c, lay, false))
	}
	// The clash on the narrow layout, as the TUI would show it, frame by frame (the open column).
	{
		lay := duelLayouts()[2]
		mo := Motion{Drift: 4}
		for i := 0; i < 70; i++ {
			mo.Step(SceneDuel, true)
		}
		mo.Key(false)
		mo.Step(SceneDuel, true)
		mo.Send(SceneDuel, true)
		var fr []*image.RGBA
		for f := 0; f < 20; f++ {
			c := duelShotOf(&mo, lay.cols, lay.rows, lay.an)
			img := duelTUIFrame(c, lay, true)
			fr = append(fr, dnaCropCells(img, 106, lay.cols, 8, lay.bot+3))
			step := 50.0 / 120
			if f >= 8 {
				step = 1.5
			}
			mo.Advance(SceneDuel, true, step)
		}
		writePNG(t, dir+"/duel_tui_narrow_enter.png", dnaGrid(fr, 5))
	}
	lay := duelLayouts()[0]
	crop := func(mo *Motion) *image.RGBA {
		c := duelShotOf(mo, lay.cols, lay.rows, lay.an)
		return dnaUpscale(duelCrop(c, lay.an, mo.state(SceneDuel), 2), 2)
	}
	// Idle: after an exchange — stepping back, chiburi, nōtō — then circling.
	{
		mo := Motion{Drift: 4}
		mo.Step(SceneDuel, true)
		mo.Key(false)
		for i := 0; i < 12; i++ {
			mo.Step(SceneDuel, true)
		}
		var fr []*image.RGBA
		for i := 0; i < 24; i++ {
			fr = append(fr, crop(&mo))
			for k := 0; k < 5; k++ {
				mo.Step(SceneDuel, true)
			}
		}
		writePNG(t, dir+"/duel_idle.png", dnaGrid(fr, 6))
	}
	// Typing: single keystrokes a second apart, frame every 1.5 ticks; then typing flat out.
	{
		mo := Motion{Drift: 4}
		for i := 0; i < 70; i++ {
			mo.Step(SceneDuel, true)
		}
		var fr []*image.RGBA
		for i := 0; i < 48; i++ {
			if i%8 == 0 {
				mo.Key(false)
			}
			mo.Advance(SceneDuel, true, 1.5)
			fr = append(fr, crop(&mo))
		}
		writePNG(t, dir+"/duel_typing_single.png", dnaGrid(fr, 6))
		fr = nil
		for i := 0; i < 48; i++ {
			mo.Key(false)
			mo.Key(false)
			mo.Advance(SceneDuel, true, 1)
			fr = append(fr, crop(&mo))
		}
		writePNG(t, dir+"/duel_typing_fast.png", dnaGrid(fr, 6))
	}
	// Enter, frame by frame (20 fps for the first ticks), from rest and from mid-exchange.
	for _, from := range []string{"rest", "fight"} {
		mo := Motion{Drift: 4}
		for i := 0; i < 70; i++ {
			mo.Step(SceneDuel, true)
		}
		if from == "fight" {
			for i := 0; i < 14; i++ {
				mo.Key(false)
				mo.Step(SceneDuel, true)
			}
		}
		mo.Send(SceneDuel, true)
		var fr []*image.RGBA
		for f := 0; f < 40; f++ {
			fr = append(fr, crop(&mo))
			step := 50.0 / 120
			if f >= 12 {
				step = 1
			}
			mo.Advance(SceneDuel, true, step)
		}
		writePNG(t, dir+"/duel_enter_"+from+".png", dnaGrid(fr, 5))
	}
	// Zoomed poses at 3×.
	{
		var fr []*image.RGBA
		for _, kind := range []duelKind{duelIai, duelKesa, duelTsuki, duelKiriage, duelPunch, duelPunch2, duelKick, duelHighKick, duelClash} {
			for _, p := range []float64{0.3, 0.5, 0.62} {
				ms := []duelMove{{kind: kind, at: 100, dur: 10, idx: 1}}
				if kind != duelIai {
					ms = append([]duelMove{{kind: duelIai, at: 80, dur: 9}}, ms...)
				}
				st := ambientState{drift: float64((100 + 10*p) * IdleDrift)}
				c := newDotCanvas(lay.cols*2, lay.rows*4)
				drawDuel(c, lay.an, st, ms)
				g := duelStageOf(c.w, c.h, lay.an, st)
				img := canvasPNG(c)
				mc := int(g.mid) / 2
				r1 := int(g.ground)/4 + 2
				fr = append(fr, dnaUpscale(dnaCropCells(img, mc-26, mc+26, r1-14, r1), 3))
			}
		}
		writePNG(t, dir+"/duel_zoom.png", dnaGrid(fr, 3))
		// rest poses
		fr = nil
		for _, tau := range []float64{0, 8, 15, 21, 23, 26, 29.5, 33, 40, 47, 60, 80} {
			ms := []duelMove{{kind: duelKesa, at: 100, dur: 8}}
			st := ambientState{drift: float64((108 + tau) * IdleDrift)}
			c := newDotCanvas(lay.cols*2, lay.rows*4)
			drawDuel(c, lay.an, st, ms)
			g := duelStageOf(c.w, c.h, lay.an, st)
			img := canvasPNG(c)
			mc := int(g.mid) / 2
			r1 := int(g.ground)/4 + 2
			fr = append(fr, dnaUpscale(dnaCropCells(img, mc-26, mc+26, r1-14, r1), 3))
		}
		writePNG(t, dir+"/duel_zoom_rest.png", dnaGrid(fr, 4))
	}
	// The web gallery's view.
	for _, sz := range [][2]int{{120, 40}, {180, 56}} {
		mo := Motion{Drift: 4}
		for i := 0; i < 20; i++ {
			mo.Step(SceneDuel, true)
		}
		mo.Key(false)
		for i := 0; i < 4; i++ {
			mo.Step(SceneDuel, true)
		}
		c := duelShotOf(&mo, sz[0], sz[1], CenteredAnchor(sz[0], sz[1]))
		writePNG(t, dir+"/duel_web_"+strconv.Itoa(sz[0])+".png", canvasPNG(c))
	}
}

// duelRun is a Motion on the duel, shown for a while at rest.
func duelRun(seed uint32, rest int) *Motion {
	mo := &Motion{Seed: seed, Drift: 4}
	for i := 0; i < rest; i++ {
		mo.Step(SceneDuel, true)
	}
	return mo
}

func duelLive(mo *Motion) (duelMove, float64, bool, float64) {
	st := mo.state(SceneDuel)
	return duelNow(mo.bio.duel.view(st), duelClock(st))
}

// A keystroke starts a beat at once (iai to open), it plays out on its own and they rest;
// without typing nothing new starts. Typing flat out chains beats back to back, quicker, with
// combinations.
func TestDuelMovesFollowTyping(t *testing.T) {
	mo := duelRun(0, 80)
	if _, _, ok, _ := duelLive(mo); ok {
		t.Fatal("a beat under way before any typing")
	}
	mo.Key(false)
	mo.Advance(SceneDuel, true, 0.5)
	mv, _, ok, _ := duelLive(mo)
	if !ok || mv.kind != duelIai {
		t.Fatalf("a keystroke should open with iai at once, got %v %v", ok, mv.kind)
	}
	for i := 0; i < 20; i++ {
		mo.Step(SceneDuel, true)
	}
	if _, _, ok, rest := duelLive(mo); ok || rest <= 0 {
		t.Fatal("a single keystroke's beat should end and leave them at rest")
	}
	n := mo.bio.duel.count
	for i := 0; i < 200; i++ {
		mo.Step(SceneDuel, true)
	}
	if mo.bio.duel.count != n {
		t.Fatal("no typing, yet a new beat started")
	}
	// one keystroke, one beat: keys a second apart
	n = mo.bio.duel.count
	for i := 0; i < 6; i++ {
		mo.Key(false)
		for k := 0; k < 9; k++ {
			mo.Step(SceneDuel, true)
		}
	}
	if got := mo.bio.duel.count - n; got < 5 || got > 7 {
		t.Fatalf("6 keystrokes a second apart made %d beats", got)
	}
	// flat out: back to back, quicker, and the same fighter pressing on sometimes
	n = mo.bio.duel.count
	var kinds []duelKind
	var durs []float64
	busy := 0
	for i := 0; i < 240; i++ {
		mo.Key(false)
		mo.Key(false)
		mo.Step(SceneDuel, true)
		if _, _, ok, _ := duelLive(mo); ok {
			busy++
		}
	}
	for _, m := range mo.bio.duel.list() {
		durs = append(durs, m.dur)
	}
	if busy < 225 {
		t.Fatalf("typing flat out should keep them fighting: busy %d of 240 ticks", busy)
	}
	for _, d := range durs {
		if d > 6.5 {
			t.Fatalf("flat out a beat should be quick, got %.1f ticks", d)
		}
	}
	// the sequence of beats, replayed from the same typing, is the same (and has combinations)
	seq := func(seed uint32) []duelKind {
		mo := duelRun(seed, 80)
		var out []duelKind
		last := -1
		for i := 0; i < 400; i++ {
			mo.Key(false)
			mo.Key(false)
			mo.Step(SceneDuel, true)
			if c := mo.bio.duel.count; c != last && mo.bio.duel.n > 0 {
				last = c
				out = append(out, mo.bio.duel.moves[mo.bio.duel.n-1].kind)
			}
		}
		return out
	}
	a, b := seq(0), seq(0)
	combos := 0
	for i := range a {
		if a[i] != b[i] {
			t.Fatal("the same typing should replay the same beats")
		}
		if i > 0 && duelMoves[a[i]].samurai == duelMoves[a[i-1]].samurai {
			combos++
		}
	}
	kinds = a
	seen := map[duelKind]bool{}
	for _, k := range kinds {
		seen[k] = true
	}
	if len(seen) < 7 || combos == 0 {
		t.Fatalf("expected the full repertoire and some combinations, saw %d kinds, %d combos", len(seen), combos)
	}
	if v := seq(replaySeed); len(v) == len(a) {
		same := true
		for i := range v {
			same = same && v[i] == a[i]
		}
		if same {
			t.Fatal("a varied showing should pick its own beats")
		}
	}
}

// Poses never jump: hips, feet, hands and the blade's point move continuously through beats,
// the rest, circling, an interrupted beat and the clash.
func TestDuelPosesAreContinuous(t *testing.T) {
	ms := []duelMove{
		{kind: duelIai, at: 10, dur: 9},
		{kind: duelKesa, at: 19, dur: 8},
		{kind: duelPunch, at: 27, dur: 7},
		{kind: duelPunch2, at: 34, dur: 6.5},
		{kind: duelClash, at: 38, dur: 15},
		{kind: duelIai, at: 160, dur: 6},
	}
	ms2 := []duelMove{{kind: duelHighKick, at: 10, dur: 8.5}, {kind: duelTsuki, at: 18.5, dur: 7.5},
		{kind: duelKiriage, at: 26, dur: 7.5}, {kind: duelKick, at: 33.5, dur: 8}}
	for _, list := range [][]duelMove{ms, ms2} {
		var prevS, prevM duelBody
		for i := 0; i <= 30000; i++ {
			tt := float64(i) * 0.01
			s, m := duelPosesAt(list, tt, 7102)
			bs, bm := s.solve(true), m.solve(false)
			if i > 0 {
				for _, d := range []float64{bs.hip.sub(prevS.hip).len(), bs.ankleF.sub(prevS.ankleF).len(), bs.ankleB.sub(prevS.ankleB).len(),
					bs.handF.sub(prevS.handF).len(), bm.hip.sub(prevM.hip).len(), bm.handF.sub(prevM.handF).len(), bm.ankleF.sub(prevM.ankleF).len()} {
					if d > 1.0 {
						t.Fatalf("a joint jumps %.2f units at t=%.2f", d, tt)
					}
				}
				if bs.shown > 0.95 && prevS.shown > 0.95 {
					if d := bs.tip.sub(prevS.tip).len(); d > 1.6 {
						t.Fatalf("the blade's point jumps %.2f units at t=%.2f", d, tt)
					}
				}
			}
			prevS, prevM = bs, bm
		}
	}
}

// Enter: the clash comes at once — a long bright slash, the flash with the two in silhouette,
// sparks — then stillness, and within a couple of seconds it has all settled.
func TestDuelEnterClashAppearsAndResets(t *testing.T) {
	lay := duelLayouts()[0]
	for _, seed := range varietySeeds {
		mo := duelRun(seed, 80)
		mo.Key(false)
		mo.Step(SceneDuel, true)
		mo.Step(SceneDuel, true)
		mo.Send(SceneDuel, true)
		if mv, _, ok, _ := duelLive(mo); !ok || mv.kind != duelClash {
			t.Fatalf("seed %#x: Enter should start the clash", seed)
		}
		var slash, flash, shadow, sparks, petals bool
		settled := -1
		for f := 0; f < 400; f++ {
			c := duelShotOf(mo, lay.cols, lay.rows, lay.an)
			run, best, bright, fl, sh, sp, pe := 0, 0, 0, 0, 0, 0, 0
			for y := 0; y < c.h; y++ {
				run = 0
				for x := 0; x < c.w; x++ {
					i := y*c.w + x
					if c.ink[i] == inkLight && c.mat[i] == matFlash {
						run++
						best = max(best, run)
					} else {
						run = 0
					}
					switch c.mat[i] {
					case matDuelFlash:
						fl++
					case matDuelShadow:
						sh++
					case matDuelSpark, matDuelSparkDim:
						sp++
					case matDuelPetal, matDuelPetalDim:
						pe++
					}
					if c.ink[i] == inkLight {
						bright++
					}
				}
			}
			age := float64(f) * 50 / 120
			slash = slash || best >= 40
			flash = flash || fl > 150
			shadow = shadow || sh > 150
			sparks = sparks || sp > 10
			petals = petals || (age > 3 && pe > 20)
			if age > 3 && fl+sh+sp == 0 && settled < 0 {
				settled = f
			}
			mo.Advance(SceneDuel, true, 50.0/120)
		}
		if !slash || !flash || !shadow || !sparks || !petals {
			t.Fatalf("seed %#x: the clash should show a slash %v, flash %v, silhouettes %v, sparks %v, petals %v", seed, slash, flash, shadow, sparks, petals)
		}
		if age := float64(settled) * 50 / 120; settled < 0 || age > 12 {
			t.Fatalf("seed %#x: the flash and sparks should be over within 12 ticks, took %.1f", seed, age)
		}
		if _, _, ok, _ := duelLive(mo); ok {
			t.Fatalf("seed %#x: long after the clash they should be at rest", seed)
		}
		if r := mo.Readout(SceneDuel, nil); r == "clash" || r == "stillness" {
			t.Fatalf("seed %#x: readout still %q", seed, r)
		}
	}
	// Enter drops a beat already waiting.
	mo := duelRun(0, 80)
	for i := 0; i < 6; i++ {
		mo.Key(false)
		mo.Key(false)
		mo.Step(SceneDuel, true)
	}
	mo.Send(SceneDuel, true)
	last := mo.bio.duel.moves[mo.bio.duel.n-1]
	if last.kind != duelClash {
		t.Fatal("the clash should be the last beat")
	}
	n := mo.bio.duel.count
	for i := 0; i < 12; i++ {
		mo.Key(false)
		mo.Step(SceneDuel, true)
	}
	if mo.bio.duel.count != n {
		t.Fatal("typing during the clash should not start a beat")
	}
	// Enter's surge coasts on after the clash: no beat starts from it without a keystroke.
	for i := 0; i < 48; i++ {
		mo := duelRun(0, 60)
		mo.Pos = float64(i) * 0.1
		for k := 0; k < i%12; k++ {
			mo.Key(false)
			mo.Step(SceneDuel, true)
		}
		mo.Send(SceneDuel, true)
		n := mo.bio.duel.count
		for k := 0; k < 60; k++ {
			mo.Step(SceneDuel, true)
		}
		if mo.bio.duel.count != n {
			t.Fatalf("case %d: a beat started after the clash with no key pressed", i)
		}
	}
}

// duelFigureMat reports the materials of the fighters and their effects (not the backdrop).
func duelFigureMat(m pixelMat) bool {
	switch m {
	case matDuelMoon, matDuelMare, matDuelMoonDim, matDuelPetal, matDuelPetalDim, matDuelGround, matNone:
		return false
	}
	return true
}

// The fighters stay in the arena, clear of its edges (so nothing is clipped), and nothing at
// all is drawn in the HUD and note corner or outside the open area — through typing, combos
// and clashes, at the wide terminal, the default test size (they stand above the corner), a
// narrower one and the web gallery.
func TestDuelStaysInTheArenaAndOutOfTheCorner(t *testing.T) {
	// The open area below a Sessions box and tip card: 184 columns, the open rows 18…39 (as
	// spaceAnchorFor builds it).
	low := NewAnchor(float64(115+182)+1, float64(18+39)*2+2, float64(182-115)*0.95, 18*4, 40*4, 2*4, 40*4)
	sizes := append(duelLayouts(), duelLayout{"low", 184, 44, 18, 39, low},
		duelLayout{"web", 120, 40, 0, 39, CenteredAnchor(120, 40)}, duelLayout{"web-big", 180, 56, 0, 55, CenteredAnchor(180, 56)})
	for _, lay := range sizes {
		for _, seed := range varietySeeds {
			mo := duelRun(seed, 30)
			g := duelStageOf(lay.cols*2, lay.rows*4, lay.an, mo.state(SceneDuel))
			// they stand on the bottom edge: in the TUI on the row above the HUD's, in the
			// gallery on the bottom row
			if want := lay.bot - 1; lay.top > 0 && int(g.ground)/4 != want || lay.top == 0 && int(g.ground)/4 != lay.rows-1 {
				t.Fatalf("%s: they should stand on the bottom edge (ground row %d)", lay.name, int(g.ground)/4)
			}
			ground := 0
			for s := 0; s < 900; s++ {
				if s%300 < 120 && s%2 == 0 {
					mo.Key(false)
					if s%300 > 60 {
						mo.Key(false)
					}
				}
				if s%113 == 50 {
					mo.Send(SceneDuel, true)
				}
				mo.Step(SceneDuel, true)
				if s%3 != 0 {
					continue
				}
				c := duelShotOf(mo, lay.cols, lay.rows, lay.an)
				for y := 0; y < c.h; y++ {
					for x := 0; x < c.w; x++ {
						i := y*c.w + x
						if c.ink[i] == inkNone {
							continue
						}
						fx := float64(x)
						if !g.inSky(x, y) {
							t.Fatalf("%s seed %#x tick %d: a dot outside the open area at %d,%d", lay.name, seed, s, x, y)
						}
						// the HUD's row stays clear
						if lay.top > 0 && y/4 >= lay.bot {
							t.Fatalf("%s seed %#x tick %d: a dot in the HUD's row at %d,%d", lay.name, seed, s, x, y)
						}
						if (c.mat[i] == matDuelSkin || c.mat[i] == matDuelHakama) && y/4 == int(g.ground)/4 {
							ground++
						}
						if duelFigureMat(c.mat[i]) && c.mat[i] != matDuelFlash && float64(y) <= g.top+1 {
							t.Fatalf("%s seed %#x tick %d: a fighter reaches the open area's top at %d,%d", lay.name, seed, s, x, y)
						}
						// bodies keep well under the note's ceiling (only stray sparks meet it)
						switch c.mat[i] {
						case matDuelSkin, matDuelGi, matDuelHakama, matDuelRobe, matDuelHair:
							if float64(y) < g.ceil+3 {
								t.Fatalf("%s seed %#x tick %d: a body reaches the note's ceiling at %d,%d", lay.name, seed, s, x, y)
							}
						}
						if duelFigureMat(c.mat[i]) && (fx < g.x0 || fx > g.x1) {
							t.Fatalf("%s seed %#x: a fighter's dot outside the arena at %d,%d", lay.name, seed, x, y)
						}
						switch c.mat[i] {
						case matDuelSkin, matDuelGi, matDuelHakama, matDuelRobe, matDuelHilt, matDuelBlade, matDuelHair, matDuelWrap, matDuelIron:
							if fx < g.x0+2 || fx > g.x1-2 {
								t.Fatalf("%s seed %#x tick %d: a fighter reaches the arena's edge at %d,%d (arena %.0f…%.0f)", lay.name, seed, s, x, y, g.x0, g.x1)
							}
						}
					}
				}
			}
			if ground == 0 {
				t.Fatalf("%s seed %#x: no feet on the ground row", lay.name, seed)
			}
		}
	}
}

// At rest the picture is calm: circling, only a small share of the lit cells change from one
// tick to the next, and at 20 frames a second from one frame to the next.
func TestDuelIdleIsCalm(t *testing.T) {
	for _, lay := range []duelLayout{duelLayouts()[0], {"web", 180, 56, 0, 55, CenteredAnchor(180, 56)}} {
		for _, seed := range varietySeeds {
			for _, tc := range []struct {
				name     string
				dt       float64
				n        int
				maxShare float64
			}{{"tick", 1, 150, 0.3}, {"20fps", 50.0 / 120, 300, 0.2}} {
				mo := duelRun(seed, 20)
				prev, _ := mo.Frame(SceneDuel, lay.cols, lay.rows, lay.an, nil)
				var lit, changed float64
				worst := 0.0
				for k := 0; k < tc.n; k++ {
					mo.Advance(SceneDuel, true, tc.dt)
					cells, _ := mo.Frame(SceneDuel, lay.cols, lay.rows, lay.an, nil)
					var l, ch float64
					for j := range cells {
						if cells[j].Bits != 0 || prev[j].Bits != 0 {
							l++
							if cells[j] != prev[j] {
								ch++
							}
						}
					}
					lit += l
					changed += ch
					worst = max(worst, ch/l)
					prev = cells
				}
				share := changed / lit
				t.Logf("%s seed %#x idle per %s: %.1f%% of lit cells change on average, %.1f%% at worst", lay.name, seed, tc.name, share*100, worst*100)
				if share > 0.1 || worst > tc.maxShare {
					t.Errorf("%s seed %#x idle per %s: %.0f%% of lit cells change (worst %.0f%%)", lay.name, seed, tc.name, share*100, worst*100)
				}
			}
		}
	}
}

// Drawing is pure: the same state draws the same frame, and drawing doesn't change the scene.
func TestDuelDrawIsPure(t *testing.T) {
	mo := duelRun(replaySeed, 40)
	for i := 0; i < 5; i++ {
		mo.Key(false)
	}
	mo.Advance(SceneDuel, true, 1.4)
	before := mo.bio.duel
	a, _ := mo.Frame(SceneDuel, 120, 40, CenteredAnchor(120, 40), nil)
	b, _ := mo.Frame(SceneDuel, 120, 40, CenteredAnchor(120, 40), nil)
	for i := range a {
		if a[i] != b[i] {
			t.Fatal("the same state drew two different frames")
		}
	}
	if mo.bio.duel != before {
		t.Fatal("drawing changed the scene's memory")
	}
	// A preview's Enter (no send) still shows the clash.
	var s duelBio
	st := ambientState{drift: 40, event: pixelEventTicks - 2, eventPos: 10}
	if mv, _, ok, _ := duelNow(s.view(st), duelClock(st)); !ok || mv.kind != duelClash {
		t.Fatal("an Enter without a send should show the clash")
	}
}

// Notes come with the moves: iai as an exchange opens, the clash on Enter, chiburi and nōtō at
// rest, nothing while they circle (the standing notes' turn); all short and plain.
func TestDuelNotesFollowTheMoves(t *testing.T) {
	mo := duelRun(0, 130)
	if got := mo.Trivia(SceneDuel); got != "" && got != duelNotes[0] && got != duelNotes[1] {
		t.Fatalf("circling, expected a standing note or none, got %q", got)
	}
	mo.Key(false)
	mo.Advance(SceneDuel, true, 0.5)
	if got := mo.Trivia(SceneDuel); got != duelNoteIai {
		t.Fatalf("expected the iai note, got %q", got)
	}
	seen := map[string]bool{}
	for i := 0; i < 60; i++ {
		mo.Step(SceneDuel, true)
		st := mo.state(SceneDuel)
		seen[duelEventNote(mo.bio.duel.view(st), duelClock(st))] = true
	}
	for _, want := range []string{duelNoteZanshin, duelNoteChiburi, duelNoteNoto} {
		if !seen[want] {
			t.Fatalf("at rest expected %q", want)
		}
	}
	mo.Send(SceneDuel, true)
	st := mo.state(SceneDuel)
	if got := duelEventNote(mo.bio.duel.view(st), duelClock(st)); got != duelNoteClash {
		t.Fatalf("on Enter expected the clash note, got %q", got)
	}
	all := append([]string{duelNoteIai, duelNoteKesa, duelNoteTsuki, duelNoteKiriage, duelNoteParry, duelNoteTekko,
		duelNoteKick, duelNoteHigh, duelNoteClash, duelNoteZanshin, duelNoteChiburi, duelNoteNoto}, duelNotes...)
	for _, n := range all {
		if r := len([]rune(n)); r > 160 {
			t.Errorf("note too long (%d runes): %q", r, n)
		}
		for _, bad := range []string{"!", "blood", "kill", "dead", "death"} {
			if strings.Contains(strings.ToLower(n), bad) {
				t.Errorf("note has %q: %q", bad, n)
			}
		}
	}
	for k := duelIai; k < duelClash; k++ {
		ms := []duelMove{{kind: k, at: 0, dur: 8}}
		if duelEventNote(ms, 4) == "" {
			t.Errorf("beat %d has no note", k)
		}
	}
	if len(duelNotes) < 4 || len(duelNotes) > 6 {
		t.Errorf("expected 4–6 standing notes, have %d", len(duelNotes))
	}
}

// Seed 0 is the classic: the same moon, side and petals; varied showings move the moon, pick a
// side, and each Enter throws its own sparks.
func TestDuelVaries(t *testing.T) {
	c := newDotCanvas(480, 200)
	an := proseAnchor(240, 2, 45)
	g0 := duelStageOf(c.w, c.h, an, ambientState{})
	moved, sides := 0, map[float64]bool{}
	for _, seed := range varietySeeds[1:] {
		g := duelStageOf(c.w, c.h, an, ambientState{seed: seed})
		if g.moonX != g0.moonX || g.moonY != g0.moonY {
			moved++
		}
		sides[g.side] = true
	}
	if moved == 0 || (len(varietySeeds) > 3 && len(sides) < 2) {
		t.Fatalf("varied showings should move the moon (%d) and pick sides (%d)", moved, len(sides))
	}
	if g0.side != 1 {
		t.Fatal("the classic samurai stands left")
	}
	spark := func(seed uint32, pos float64) []uint8 {
		mo := duelRun(seed, 60)
		mo.Pos = pos
		mo.Step(SceneDuel, true)
		mo.Send(SceneDuel, true)
		for i := 0; i < 4; i++ {
			mo.Step(SceneDuel, true)
		}
		return duelShotOf(mo, 240, 50, an).ink
	}
	if string(spark(0, 10)) != string(spark(0, 10)) {
		t.Fatal("the same Enter should throw the same sparks")
	}
	if string(spark(replaySeed, 10)) == string(spark(replaySeed, 500)) {
		t.Fatal("each Enter at a varied seed should throw its own sparks")
	}
}

// The readout names what is happening and fits the HUD.
func TestDuelReadoutAndToast(t *testing.T) {
	if !strings.Contains(duelToast, "Enter") {
		t.Fatal("the toast should name Enter")
	}
	mo := duelRun(0, 100)
	seen := map[string]bool{}
	for i := 0; i < 1200; i++ {
		if i%120 < 10 {
			mo.Key(false)
		}
		if i%300 == 250 {
			mo.Send(SceneDuel, true)
		}
		mo.Step(SceneDuel, true)
		r := mo.Readout(SceneDuel, nil)
		if r == "" || len([]rune(r)) > 30 {
			t.Fatalf("readout %q", r)
		}
		seen[r] = true
	}
	for _, want := range []string{"Kaito · iai, draw and cut", "clash", "stillness", "Kaito · chiburi", "Kaito · nōtō"} {
		if !seen[want] {
			t.Errorf("expected the readout %q at some point (saw %v)", want, seen)
		}
	}
}

// TestDuelLongReplay writes a long duel replay — typing in bursts, combos, Enter now and then,
// classic and varied — to compare the wasm build with native byte for byte (the shared replay
// is only 70 ticks):
//
//	DXH_DUEL_REPLAY=/tmp/duel-native.bin go test ./internal/pixel -run TestDuelLongReplay
//
// A node script plays the same script through pixel.wasm with web/pixel/pixel-core.js's engine:
// engine.start('duel', cols, rows) (and engine.seed for the varied pass), the same 1,200
// ticks, keys and sends, and frame() plus status() every 5th step.
func TestDuelLongReplay(t *testing.T) {
	path := os.Getenv("DXH_DUEL_REPLAY")
	if path == "" {
		t.Skip("set DXH_DUEL_REPLAY=<file>")
	}
	var b []byte
	for _, run := range []struct {
		cols, rows int
		seed       uint32
	}{{184, 44, 0}, {72, 30, 0}, {120, 40, replaySeed}} {
		mo := Motion{Seed: run.seed}
		for s := 0; s < 1200; s++ {
			if s%240 < 90 && s%3 != 0 {
				mo.Key(false)
				if s%240 > 45 {
					mo.Key(s%7 == 0)
				}
			}
			if s%131 == 70 {
				mo.Send(SceneDuel, true)
			}
			mo.Step(SceneDuel, true)
			if s%5 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneDuel, run.cols, run.rows, CenteredAnchor(run.cols, run.rows), nil)
			for _, c := range cells {
				b = append(b, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, fig := mo.Status(SceneDuel, nil)
			b = append(b, []byte(caption+"\t"+fig+"\n")...)
		}
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
