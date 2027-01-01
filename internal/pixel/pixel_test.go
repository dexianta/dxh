package pixel

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"
)

// proseAnchor is where the TUI centres a scene on a width-column terminal with no Sessions
// box or tip card: the open column right of the (width-capped) prose, or the chat's centre
// on narrow screens. It mirrors tui's spaceAnchorFor.
func proseAnchor(width, top, bottom int) spaceAnchor {
	gutter := 0
	switch {
	case width >= 184:
		gutter = 16
	case width >= 164:
		gutter = 14
	case width >= 150:
		gutter = 12
	}
	proseRight := gutter + 2 + min(94, width-gutter-6) + 3
	openL, openR := proseRight, width-2
	if openR-openL >= 34 && bottom-top >= 10 {
		cx := float64(openL+openR) / 2
		cy := float64(top+bottom) / 2
		return NewAnchor(cx*2+1, cy*4+2, float64(openR-openL)*0.95,
			float64(top)*4, float64(bottom+1)*4, float64(top)*4, float64(bottom+1)*4)
	}
	cx := float64(width) / 2
	cy := float64(top+bottom) / 2
	return NewAnchor(cx*2, cy*4+2, math.Min(float64(width)*0.8, 140),
		float64(top)*4, float64(bottom+1)*4, float64(top)*4, float64(bottom+1)*4)
}

// drawSpaceSceneForTest renders one scene onto c from a bare state (no sky memory).
func drawSpaceSceneForTest(c *dotCanvas, sc Scene, an spaceAnchor, pos, vel float64, ev int) {
	st := ambientState{pos: pos, drift: 30, vel: vel, event: ev, eventPos: pos}
	switch sc {
	case SceneHole:
		drawBlackHoleField(c, an, st)
	case SceneShore:
		drawShoreField(c, an, st)
	case ScenePond:
		drawPondField(c, an, st)
	case SceneEmbers:
		drawEmbersField(c, an, st)
	case SceneIcefish:
		drawIcefishField(c, an, st)
	case SceneAurora:
		drawAuroraField(c, an, st)
	case SceneRain:
		drawRainField(c, an, st)
	case SceneFireflies:
		drawFirefliesField(c, an, st)
	case SceneSnow:
		drawSnowField(c, an, st)
	case SceneVending:
		drawVendingField(c, an, st)
	case SceneTrain:
		drawTrainField(c, an, st)
	case SceneSteam:
		drawSteamField(c, an, st)
	case SceneAbyss:
		var bio bioScenes
		bio.of(sc).draw(c, an, st, 0)
	case SceneJupiter:
		new(jupiterScene).draw(c, an, st, 0)
	case SceneChickens:
		new(henYard).draw(c, an, st)
	case SceneSheep:
		new(sheepFold).draw(c, an, st)
	case SceneSparrows:
		new(sparrowWire).draw(c, an, st)
	case SceneDucks:
		new(duckPond).draw(c, an, st)
	case SceneClaw:
		new(clawGame).draw(c, an, st)
	case SceneDiner:
		new(dinerNight).draw(c, an, st)
	default:
		drawBlackHoleField(c, an, st)
	}
}

func litDots(c *dotCanvas) (n int) {
	for _, k := range c.ink {
		if k != inkNone {
			n++
		}
	}
	return n
}

// TestPreviewPNG renders every scene as PNG previews of the coloured braille:
//
//	DXH_PIXEL_PNG=/tmp/px go test ./internal/pixel -run TestPreviewPNG
func TestPreviewPNG(t *testing.T) {
	dir := os.Getenv("DXH_PIXEL_PNG")
	if dir == "" {
		t.Skip("set DXH_PIXEL_PNG=<dir> to write PNG previews")
	}
	const gap = 6
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	Warm()
	for _, sc := range Scenes() {
		var shots []*image.RGBA
		for _, st := range []struct {
			pos, vel float64
			ev       int
		}{{300, 0, 0}, {300, 2.2, 0}, {300, 2.4, pixelEventTicks - 7}} {
			c := newDotCanvas(240, 144)
			an := spaceAnchor{cx: 150, cy: 76, r: 84, top: 8, bottom: 144, chatTop: 8, chatBottom: 144}
			drawSpaceSceneForTest(c, sc, an, st.pos, st.vel, st.ev)
			shots = append(shots, canvasPNG(c))
		}
		writePNG(t, dir+"/pixel_"+string(sc)+".png", stack(shots, gap, true))
	}
}

var pngBackground = color.RGBA{0x0D, 0x11, 0x17, 0xFF}

// stack lays images out in a row (or a column) with a gap around each.
func stack(imgs []*image.RGBA, gap int, row bool) *image.RGBA {
	w, h := imgs[0].Bounds().Dx(), imgs[0].Bounds().Dy()
	bounds := image.Rect(0, 0, w+2*gap, len(imgs)*(h+gap)+gap)
	if row {
		bounds = image.Rect(0, 0, len(imgs)*(w+gap)+gap, h+2*gap)
	}
	out := image.NewRGBA(bounds)
	draw.Draw(out, out.Bounds(), &image.Uniform{pngBackground}, image.Point{}, draw.Src)
	for i, img := range imgs {
		x, y := gap, gap+i*(h+gap)
		if row {
			x, y = gap+i*(w+gap), gap
		}
		draw.Draw(out, image.Rect(x, y, x+w, y+h), img, image.Point{}, draw.Src)
	}
	return out
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// canvasPNG paints each lit braille dot as a round pip in its cell's web colour.
func canvasPNG(c *dotCanvas) *image.RGBA {
	const cellW, cellH = 8, 16
	cols, rows := (c.w+1)/2, (c.h+3)/4
	img := image.NewRGBA(image.Rect(0, 0, cols*cellW, rows*cellH))
	draw.Draw(img, img.Bounds(), &image.Uniform{pngBackground}, image.Point{}, draw.Src)
	for row := 0; row < rows; row++ {
		for col := 0; col < cols; col++ {
			bits, ink, mat := c.cell(col, row)
			if bits == 0 {
				continue
			}
			v, _ := strconv.ParseUint(strings.TrimPrefix(WebHex(ink, mat, "#7AA2F7"), "#"), 16, 32)
			rgb := color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xFF}
			for dy := 0; dy < 4; dy++ {
				for dx := 0; dx < 2; dx++ {
					if bits&brailleBits[dy][dx] == 0 {
						continue
					}
					cx, cy := col*cellW+dx*4+2, row*cellH+dy*4+2
					for py := -1; py <= 1; py++ {
						for px := -1; px <= 1; px++ {
							if px*px+py*py <= 1 {
								img.Set(cx+px, cy+py, rgb)
							}
						}
					}
				}
			}
		}
	}
	return img
}

// dnaCropCells cuts a canvasPNG image down to terminal columns [c0, c1) and rows [r0, r1).
func dnaCropCells(img *image.RGBA, c0, c1, r0, r1 int) *image.RGBA {
	r := image.Rect(c0*8, r0*16, c1*8, r1*16).Intersect(img.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), img, r.Min, draw.Src)
	return out
}

// dnaUpscale enlarges an image by n, for judging detail.
func dnaUpscale(img *image.RGBA, n int) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx()*n, b.Dy()*n))
	for y := 0; y < b.Dy()*n; y++ {
		for x := 0; x < b.Dx()*n; x++ {
			out.Set(x, y, img.At(b.Min.X+x/n, b.Min.Y+y/n))
		}
	}
	return out
}

// dnaGrid lays frames out per rows of n.
func dnaGrid(imgs []*image.RGBA, n int) *image.RGBA {
	var rows []*image.RGBA
	for i := 0; i < len(imgs); i += n {
		row := append([]*image.RGBA(nil), imgs[i:min(i+n, len(imgs))]...)
		for len(row) < n {
			row = append(row, image.NewRGBA(imgs[0].Bounds()))
		}
		rows = append(rows, stack(row, 6, true))
	}
	return stack(rows, 0, false)
}

// The throttle: keys build speed up to the cap, it coasts to a full stop, position freezes
// at rest, Enter is a boost plus an event that counts down, and only a shown drifting scene
// drifts.
func TestMotionThrottleCoastsAndDrifts(t *testing.T) {
	var mo Motion
	for i := 0; i < 30; i++ {
		mo.Key(false)
	}
	if mo.Vel != MaxVel {
		t.Fatalf("expected the throttle capped at %.1f, got %.2f", MaxVel, mo.Vel)
	}
	var key, edit Motion
	key.Key(false)
	edit.Key(true)
	if edit.Vel >= key.Vel {
		t.Fatalf("a deletion should nudge less than a keystroke")
	}
	ticks := 0
	for mo.Vel > 0 && ticks < 200 {
		mo.Step(SceneHole, false)
		ticks++
	}
	if mo.Vel != 0 || ticks < 10 {
		t.Fatalf("expected a glide to a full stop, vel=%.3f after %d ticks", mo.Vel, ticks)
	}
	pos := mo.Pos
	for i := 0; i < 20; i++ {
		mo.Step(SceneHole, false)
	}
	if mo.Pos != pos || mo.Drift != 0 {
		t.Fatalf("a hidden scene must hold still: pos %.2f → %.2f, drift %.2f", pos, mo.Pos, mo.Drift)
	}
	mo.Step(SceneHole, true)
	if mo.Drift != IdleDrift || mo.Pos != pos {
		t.Fatalf("a shown scene drifts without adding distance: drift %.2f pos %.2f", mo.Drift, mo.Pos)
	}
	if mo.DriftFor(SceneHole) != mo.Drift {
		t.Fatalf("the hole drifts")
	}
	mo.Send(SceneHole, true)
	if mo.Event != EventTicks || mo.Vel < pixelSendBoost || mo.EventPos != mo.Pos {
		t.Fatalf("expected Enter to fire the event with a boost: %+v", mo)
	}
	for i := 0; i < EventTicks; i++ {
		mo.Step(SceneHole, true)
	}
	if mo.Event != 0 {
		t.Fatalf("expected the event to finish, %d ticks left", mo.Event)
	}
}

// Frame returns one cell per grid position, with dots for every scene; Readout has a figure
// for every drifting scene.
func TestMotionFrameAndReadout(t *testing.T) {
	Warm()
	const cols, rows = 120, 40
	an := CenteredAnchor(cols, rows)
	blips := []Blip{{ID: "a", Name: "dxh", State: 1}, {ID: "b", Name: "api", State: 2}}
	for _, sc := range Scenes() {
		mo := Motion{Pos: 300, Vel: 2, Drift: 30}
		cells, _ := mo.Frame(sc, cols, rows, an, blips)
		if len(cells) != cols*rows {
			t.Fatalf("%s: %d cells, want %d", sc, len(cells), cols*rows)
		}
		lit := 0
		for _, c := range cells {
			if c.Bits != 0 {
				lit++
				if c.Ink == InkNone {
					t.Fatalf("%s: a lit cell without ink", sc)
				}
				if hex := WebHex(c.Ink, c.Mat, "#7AA2F7"); len(hex) != 7 || hex[0] != '#' {
					t.Fatalf("%s: cell colour %q (ink %d mat %d)", sc, hex, c.Ink, c.Mat)
				}
			}
		}
		if lit < 40 {
			t.Fatalf("%s: only %d lit cells", sc, lit)
		}
		if Drifts(sc) && mo.Readout(sc, blips) == "" {
			t.Fatalf("%s: empty readout", sc)
		}
	}
}

// TestReplay writes a fixed replay of every scene — frames, HUD and sky labels — so the
// WebAssembly build can be compared with native byte for byte (make pixel-web-check):
//
//	DXH_PIXEL_REPLAY=/tmp/native.bin go test ./internal/pixel -run TestReplay
//
// web/pixel/check.mjs plays the same script through pixel.wasm.
// replaySeed is the varied pass's seed in the replay (web/pixel/check.mjs uses the same).
const replaySeed = 0x2545F491

func TestReplay(t *testing.T) {
	path := os.Getenv("DXH_PIXEL_REPLAY")
	if path == "" {
		t.Skip("set DXH_PIXEL_REPLAY=<file> to write the replay")
	}
	Warm()
	var b strings.Builder
	// The classic scenes (seed 0) at two sizes, then the varied ones at a fixed seed.
	for _, run := range []struct {
		cols, rows int
		seed       uint32
	}{{184, 44, 0}, {72, 30, 0}, {120, 40, replaySeed}} {
		cols, rows := run.cols, run.rows
		for _, sc := range Scenes() {
			mo := Motion{Seed: run.seed}
			for s := 0; s < 70; s++ {
				if s < 30 && s%2 == 0 {
					mo.Key(false)
					mo.Key(s%6 == 0)
				}
				if s == 34 {
					mo.Send(sc, true)
				}
				mo.Step(sc, true)
				if s%3 != 0 {
					continue
				}
				cells, labels := mo.Frame(sc, cols, rows, CenteredAnchor(cols, rows), nil)
				for _, c := range cells {
					b.Write([]byte{c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat >> 8)}) // as cmd/pixelweb packs it
				}
				caption, figure := mo.Status(sc, nil)
				b.WriteString(caption + "\t" + figure + "\n")
				for _, l := range labels {
					b.WriteString(strconv.Itoa(l.Col) + "\t" + strconv.Itoa(l.Row) + "\t" + strconv.Itoa(int(l.Ink)) + "\t" + strconv.Itoa(int(l.Mat)) + "\t" + l.Text + "\n")
				}
				b.WriteString("--\n")
			}
		}
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A first-time viewer (fresh clock, nothing typed) sees each scene, not an empty sky: the
// collision used to spend its first ~40 s fading in from nothing.
func TestEverySceneOpensWithSomethingToSee(t *testing.T) {
	Warm()
	for _, sc := range Scenes() {
		var mo Motion
		cells, _ := mo.Frame(sc, 180, 56, CenteredAnchor(180, 56), nil)
		lit := 0
		for _, c := range cells {
			if c.Bits != 0 {
				lit++
			}
		}
		if lit < 200 {
			t.Fatalf("%s: only %d lit cells on a fresh clock", sc, lit)
		}
	}
}

// Every scene still draws itself, and reads out, after days of typing and drifting: clocks
// grow without bound, and angles or phases derived from them must keep wrapping cleanly.
func TestScenesSurviveALongRunningClock(t *testing.T) {
	Warm()
	an := CenteredAnchor(180, 56)
	for _, sc := range Scenes() {
		mo := Motion{Pos: 2e6, Drift: 5e5, Vel: 1}
		cells, _ := mo.Frame(sc, 180, 56, an, nil)
		lit := 0
		for _, c := range cells {
			if c.Bits != 0 {
				lit++
			}
		}
		if lit < 40 {
			t.Fatalf("%s: only %d lit cells on a long-running clock", sc, lit)
		}
		if Drifts(sc) {
			if got := mo.Readout(sc, nil); got == "" || strings.Contains(got, "NaN") || strings.Contains(got, "Inf") {
				t.Fatalf("%s: readout %q on a long-running clock", sc, got)
			}
		}
	}
}
