package pixel

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"math"
	"os"
	"strings"
	"testing"
)

// emberFrameAt is the 20 fps frame step (the TUI draws every 50 ms; a tick is 120 ms).
const emberFrameAt = 50.0 / 120

// TestEmbersStrips writes motion strips of the embers beside rain's, for eyeballing:
//
//	DXH_EMBERS_STRIP=/tmp/embers go test ./internal/pixel -run TestEmbersStrips
func TestEmbersStrips(t *testing.T) {
	dir := os.Getenv("DXH_EMBERS_STRIP")
	if dir == "" {
		t.Skip("set DXH_EMBERS_STRIP=<dir> to write strips")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const cols, rows = 100, 30
	an := CenteredAnchor(cols, rows)
	shot := func(mo *Motion, sc Scene) *image.RGBA {
		cells, _ := mo.Frame(sc, cols, rows, an, nil)
		return cellsPNG(cells, cols, rows)
	}
	pair := func(a, b *Motion) *image.RGBA {
		return stack([]*image.RGBA{shot(a, SceneEmbers), shot(b, SceneRain)}, 4, true)
	}
	warm := func(mo *Motion) {
		for range 200 {
			mo.Step(SceneEmbers, true)
		}
	}
	var notes strings.Builder

	// 1. Idle: 12 frames about 0.5 s apart, embers | rain.
	{
		var s, r Motion
		warm(&s)
		warm(&r)
		var pairs []*image.RGBA
		for k := range 12 {
			if k > 0 {
				for range 10 {
					s.Advance(SceneEmbers, true, emberFrameAt)
					r.Advance(SceneRain, true, emberFrameAt)
				}
			}
			pairs = append(pairs, pair(&s, &r))
		}
		writePNG(t, dir+"/embers_idle.png", emberGrid(pairs, 2))
	}
	// 2. Typing: low to roaring over about 8 s, every 0.6 s; then easing off.
	{
		var s, r Motion
		warm(&s)
		warm(&r)
		var pairs []*image.RGBA
		fmt.Fprintf(&notes, "typing readouts:")
		for k := range 16 {
			for i := range 5 {
				keys := 0
				if k < 12 {
					keys = (k*5 + i) / 18
				}
				for range keys {
					s.Key(false)
					r.Key(false)
				}
				s.Step(SceneEmbers, true)
				r.Step(SceneRain, true)
			}
			fmt.Fprintf(&notes, " %q/%q", s.Readout(SceneEmbers, nil), r.Readout(SceneRain, nil))
			pairs = append(pairs, pair(&s, &r))
		}
		notes.WriteString("\n")
		writePNG(t, dir+"/embers_typing.png", emberGrid(pairs, 2))
	}
	// 3. Enter at 20 fps from the moment it fires until it has faded (2.8 s), embers | rain.
	{
		var s, r Motion
		warm(&s)
		warm(&r)
		s.Send(SceneEmbers, true)
		r.Send(SceneRain, true)
		var ss, rs []*image.RGBA
		var gs []*image.Paletted
		for range 56 {
			ss = append(ss, shot(&s, SceneEmbers))
			rs = append(rs, shot(&r, SceneRain))
			s.Advance(SceneEmbers, true, emberFrameAt)
			r.Advance(SceneRain, true, emberFrameAt)
		}
		for _, im := range ss {
			gs = append(gs, emberPaletted(im))
		}
		writePNG(t, dir+"/embers_enter.png", emberGrid(ss, 7))
		writePNG(t, dir+"/rain_enter.png", emberGrid(rs, 7))
		writeEmberGIF(t, dir+"/embers_enter.gif", gs)
	}
	// GIFs: 12 idle seconds, then typing that ends in an Enter.
	{
		var s Motion
		warm(&s)
		var gs []*image.Paletted
		for range 240 {
			gs = append(gs, emberPaletted(shot(&s, SceneEmbers)))
			s.Advance(SceneEmbers, true, emberFrameAt)
		}
		writeEmberGIF(t, dir+"/embers_idle.gif", gs)
		gs = nil
		for f := range 200 {
			if f < 140 && f%2 == 0 {
				s.Key(false)
			}
			if f == 150 {
				s.Send(SceneEmbers, true)
			}
			gs = append(gs, emberPaletted(shot(&s, SceneEmbers)))
			s.Advance(SceneEmbers, true, emberFrameAt)
		}
		writeEmberGIF(t, dir+"/embers_typing.gif", gs)
	}
	// 4. A TUI-like frame: prose down the left, the scene only in the blank cells; embers
	// over rain, then embers mid-Enter.
	{
		const tc, tr = 184, 44
		ta := proseAnchor(tc, 2, 40)
		var s, r Motion
		warm(&s)
		warm(&r)
		var frames []*image.RGBA
		for _, sc := range []Scene{SceneEmbers, SceneRain} {
			mo := &s
			if sc == SceneRain {
				mo = &r
			}
			cells, _ := mo.Frame(sc, tc, tr, ta, nil)
			frames = append(frames, emberProse(cells, tc, tr, 2, 40))
		}
		s.Send(SceneEmbers, true)
		for range 8 {
			s.Advance(SceneEmbers, true, emberFrameAt)
		}
		cells, _ := s.Frame(SceneEmbers, tc, tr, ta, nil)
		frames = append(frames, emberProse(cells, tc, tr, 2, 40))
		writePNG(t, dir+"/embers_tui.png", stack(frames, 6, false))
	}
	// 5. 3× zooms: the bottom of the picture at rest, and the burst at a few moments.
	{
		var s Motion
		warm(&s)
		crop := image.Rect(int(an.cx-56)*4, (rows*4-84)*4, int(an.cx+56)*4, rows*4*4)
		var zs []*image.RGBA
		for range 4 {
			zs = append(zs, emberZoom(shot(&s, SceneEmbers), crop, 3))
			for range 12 {
				s.Advance(SceneEmbers, true, emberFrameAt)
			}
		}
		writePNG(t, dir+"/embers_zoom_rest.png", stack(zs, 6, false))
		zs = nil
		s.Send(SceneEmbers, true)
		for f := range 40 {
			if f == 1 || f == 4 || f == 9 || f == 16 || f == 26 {
				zs = append(zs, emberZoom(shot(&s, SceneEmbers), crop, 3))
			}
			s.Advance(SceneEmbers, true, emberFrameAt)
		}
		writePNG(t, dir+"/embers_zoom_enter.png", stack(zs, 6, false))
	}
	// 6. Low over roaring, one frame each, at a readable size.
	{
		const cc, cr = 120, 40
		ca := CenteredAnchor(cc, cr)
		var calm, heavy Motion
		warm(&calm)
		warm(&heavy)
		for range 40 {
			heavy.Key(false)
			heavy.Key(false)
			heavy.Step(SceneEmbers, true)
			calm.Step(SceneEmbers, true)
		}
		var fr []*image.RGBA
		for _, mo := range []*Motion{&calm, &heavy} {
			cells, _ := mo.Frame(SceneEmbers, cc, cr, ca, nil)
			fr = append(fr, cellsPNG(cells, cc, cr))
		}
		writePNG(t, dir+"/embers_low_vs_roaring.png", stack(fr, 6, false))
	}
	notes.WriteString(emberPaceReport())
	if err := os.WriteFile(dir+"/notes.txt", []byte(notes.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + notes.String())
}

// emberPaceReport measures, at 20 fps, the lit cells and the share of them that change from
// one frame to the next: idle, typing and through Enter, for embers and rain alike.
func emberPaceReport() string {
	var b strings.Builder
	for _, size := range [][2]int{{120, 40}, {184, 44}} {
		cols, rows := size[0], size[1]
		an := CenteredAnchor(cols, rows)
		if cols == 184 {
			an = proseAnchor(cols, 2, 40)
		}
		for _, sc := range []Scene{SceneEmbers, SceneRain, SceneRocket} {
			for _, mode := range []string{"idle", "typing", "enter"} {
				var mo Motion
				for range 200 {
					mo.Step(sc, true)
				}
				if mode == "enter" {
					mo.Send(sc, true)
				}
				var prev []Cell
				changed, lit, frames := 0, 0, 0
				for f := range 120 {
					if mode == "typing" && f%3 == 0 {
						mo.Key(false)
					}
					if mode == "enter" && f >= 44 {
						break
					}
					cells, _ := mo.Frame(sc, cols, rows, an, nil)
					if prev != nil {
						frames++
						for i, c := range cells {
							if c.Bits != 0 || prev[i].Bits != 0 {
								lit++
							}
							if c != prev[i] {
								changed++
							}
						}
					}
					prev = cells
					mo.Advance(sc, true, emberFrameAt)
				}
				fmt.Fprintf(&b, "pace %dx%d %-6s %-6s: %5.1f%% of lit cells change a frame (%.0f of %.0f)\n",
					cols, rows, sc, mode, 100*float64(changed)/float64(max(lit, 1)), float64(changed)/float64(frames), float64(lit)/float64(frames))
			}
		}
	}
	return b.String()
}

// emberGrid lays images out n to a row.
func emberGrid(imgs []*image.RGBA, n int) *image.RGBA {
	var rows []*image.RGBA
	for i := 0; i < len(imgs); i += n {
		row := imgs[i:min(i+n, len(imgs))]
		for len(row) < n {
			blank := image.NewRGBA(imgs[0].Bounds())
			draw.Draw(blank, blank.Bounds(), &image.Uniform{pngBackground}, image.Point{}, draw.Src)
			row = append(row, blank)
		}
		rows = append(rows, stack(row, 4, true))
	}
	return stack(rows, 0, false)
}

// emberZoom crops r out of src and scales it up k times.
func emberZoom(src *image.RGBA, r image.Rectangle, k int) *image.RGBA {
	r = r.Intersect(src.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx()*k, r.Dy()*k))
	for y := 0; y < r.Dy()*k; y++ {
		for x := 0; x < r.Dx()*k; x++ {
			out.Set(x, y, src.At(r.Min.X+x/k, r.Min.Y+y/k))
		}
	}
	return out
}

// emberProse paints a frame as the TUI would show it beside prose: fake paragraphs down the
// left, and the scene only in the blank runs before and after each row's text.
func emberProse(cells []Cell, cols, rows, top, bottom int) *image.RGBA {
	const cellW, cellH = 8, 16
	img := cellsPNG(cells, cols, rows)
	left := 18
	glyph := color.RGBA{0xC9, 0xD1, 0xD9, 0xFF}
	line := 0
	for row := top; row <= bottom; row++ {
		par := line % 6
		line++
		if par == 5 {
			continue
		}
		n := 60 + int(hash01(row, 77)*34)
		if par == 4 {
			n = 20 + int(hash01(row, 78)*40)
		}
		first, last := left, left+n-1
		for col := 0; col < cols; col++ {
			if col < first-1 || col > last+2 {
				continue
			}
			draw.Draw(img, image.Rect(col*cellW, row*cellH, (col+1)*cellW, (row+1)*cellH), &image.Uniform{pngBackground}, image.Point{}, draw.Src)
			if col >= first && col <= last && hash01(col*31+row, 79) > 0.17 {
				draw.Draw(img, image.Rect(col*cellW+1, row*cellH+4, col*cellW+7, row*cellH+13), &image.Uniform{glyph}, image.Point{}, draw.Src)
			}
		}
	}
	return img
}

// emberPaletted converts a frame for a GIF.
func emberPaletted(src *image.RGBA) *image.Paletted {
	seen := map[color.RGBA]bool{}
	pal := color.Palette{pngBackground}
	seen[pngBackground] = true
	b := src.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := src.RGBAAt(x, y)
			if !seen[c] && len(pal) < 256 {
				seen[c] = true
				pal = append(pal, c)
			}
		}
	}
	out := image.NewPaletted(b, pal)
	draw.Draw(out, b, src, b.Min, draw.Src)
	return out
}

func writeEmberGIF(t *testing.T, path string, frames []*image.Paletted) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	g := &gif.GIF{}
	for _, fr := range frames {
		g.Image = append(g.Image, fr)
		g.Delay = append(g.Delay, 5)
	}
	if err := gif.EncodeAll(f, g); err != nil {
		t.Fatal(err)
	}
}

// Enter lights something at once, only adds light, and once it has faded the picture is
// exactly as it would have been without it.
func TestEmbersEnterLightsAndLeavesNoTrace(t *testing.T) {
	const cols, rows = 120, 40
	an := proseAnchor(cols, 2, 36)
	for _, seed := range varietySeeds {
		for k := range 6 {
			var mo, calm Motion
			mo.Seed, calm.Seed = seed, seed
			for range 200 + 9*k {
				mo.Step(SceneEmbers, true)
				calm.Step(SceneEmbers, true)
			}
			mo.Send(SceneEmbers, true)
			calm.Vel = mo.Vel
			first := 0
			for f := range 46 {
				cells, _ := mo.Frame(SceneEmbers, cols, rows, an, nil)
				still, _ := calm.Frame(SceneEmbers, cols, rows, an, nil)
				n := 0
				for i, c := range cells {
					if c != still[i] {
						n++
					}
					if still[i].Bits&^c.Bits != 0 {
						t.Fatalf("seed %#x Enter %d frame %d: Enter blanked dots", seed, k, f)
					}
				}
				if f == 1 {
					first = n
				}
				if f == 45 && n != 0 {
					t.Fatalf("seed %#x Enter %d: %d cells still differ after it faded", seed, k, n)
				}
				mo.Advance(SceneEmbers, true, emberFrameAt)
				calm.Advance(SceneEmbers, true, emberFrameAt)
			}
			if first < 5 {
				t.Errorf("seed %#x Enter %d: Enter changed only %d cells in its first frames", seed, k, first)
			}
		}
	}
}

// Every showing opens with something to see, as the shared ambient checks ask, and still
// draws after days of typing; the readout and its notes agree.
func TestEmbersOpensSurvivesAndReads(t *testing.T) {
	for _, seed := range varietySeeds {
		mo := Motion{Seed: seed}
		cells, _ := mo.Frame(SceneEmbers, 180, 56, CenteredAnchor(180, 56), nil)
		if lit := litCells(cells); lit < 200 {
			t.Errorf("seed %#x: only %d lit cells on a fresh clock", seed, lit)
		}
		mo = Motion{Seed: seed, Pos: 2e6, Drift: 5e5, Vel: 1}
		cells, _ = mo.Frame(SceneEmbers, 180, 56, CenteredAnchor(180, 56), nil)
		if lit := litCells(cells); lit < 40 {
			t.Errorf("seed %#x: only %d lit cells on a long-running clock", seed, lit)
		}
		for v := 0.0; v <= MaxVel; v += 0.02 {
			mo := Motion{Seed: seed, Pos: 400, Drift: 60, Vel: v, Typed: v}
			r := mo.Readout(SceneEmbers, nil)
			if len([]rune(r)) > 30 || !strings.HasPrefix(r, "bonfire · ") {
				t.Fatalf("readout %q", r)
			}
			if got, want := mo.Trivia(SceneEmbers) == embersRoaringNote, r == "bonfire · roaring"; got != want {
				t.Errorf("seed %#x vel %.2f: roaring note %v but readout %q", seed, v, got, r)
			}
		}
	}
	for _, note := range append([]string{embersLogNote, embersRoaringNote}, embersNotes...) {
		if len([]rune(note)) > 170 || strings.Contains(note, "!") {
			t.Errorf("note too long or loud: %q", note)
		}
	}
}

// TestEmbersLongReplay writes a long replay of the embers (typing bursts and an Enter every
// 211 ticks, over thousands of ember lives, at varied seeds and three sizes) to compare the
// WebAssembly build with native byte for byte; a node script plays the same through
// pixel.wasm (see the report for /tmp/embers-replay/replay.mjs):
//
//	DXH_EMBERS_REPLAY=/tmp/embers-native.bin go test ./internal/pixel -run TestEmbersLongReplay
func TestEmbersLongReplay(t *testing.T) {
	path := os.Getenv("DXH_EMBERS_REPLAY")
	if path == "" {
		t.Skip("set DXH_EMBERS_REPLAY=<file> to write the replay")
	}
	var out []byte
	for _, run := range []struct {
		cols, rows int
		seed       uint32
	}{{120, 40, replaySeed}, {184, 44, 0xC0FFEE}, {72, 30, 0xBADC0DE}} {
		mo := Motion{Seed: run.seed}
		for s := 0; s < 6000; s++ {
			if s%400 < 150 && s%3 != 0 {
				mo.Key(false)
				mo.Key(s%7 == 0)
			}
			if s%211 == 50 {
				mo.Send(SceneEmbers, true)
			}
			mo.Step(SceneEmbers, true)
			if s%5 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneEmbers, run.cols, run.rows, CenteredAnchor(run.cols, run.rows), nil)
			for _, c := range cells {
				out = append(out, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, figure := mo.Status(SceneEmbers, nil)
			out = append(out, caption+"\t"+figure+"\n"...)
		}
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestEmbersZoomFrames writes 3× zooms of the fire, 20 consecutive 20 fps frames each, at
// rest, fed flat out, and through a gust, with a GIF of each, for eyeballing the flicker:
//
//	DXH_EMBERS_ZOOM=/tmp/bonfire go test ./internal/pixel -run TestEmbersZoomFrames
func TestEmbersZoomFrames(t *testing.T) {
	dir := os.Getenv("DXH_EMBERS_ZOOM")
	if dir == "" {
		t.Skip("set DXH_EMBERS_ZOOM=<dir> to write zooms")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const cols, rows = 120, 40
	an := CenteredAnchor(cols, rows)
	v := emberLayout(newDotCanvas(cols*2, rows*4), an, ambientState{})
	// The crop, in pixels (4 a dot): the fire and a little above.
	x0, x1 := int(v.fx-v.Wb*1.25)*4, int(v.fx+v.Wb*1.25)*4
	y0, y1 := int(v.by-v.H*1.5)*4, rows*4*4
	crop := image.Rect(x0, y0, x1, y1)
	for _, mode := range []string{"rest", "fed", "gust"} {
		var mo Motion
		for i := range 200 {
			if mode == "fed" && i > 120 {
				mo.Key(false)
				mo.Key(false)
			}
			mo.Step(SceneEmbers, true)
		}
		if mode == "gust" {
			mo.Send(SceneEmbers, true)
		}
		var zs []*image.RGBA
		var gs []*image.Paletted
		for f := range 60 {
			if mode == "fed" && f%2 == 0 {
				mo.Key(false)
			}
			cells, _ := mo.Frame(SceneEmbers, cols, rows, an, nil)
			z := emberZoom(cellsPNG(cells, cols, rows), crop, 3)
			if f < 20 {
				zs = append(zs, z)
			}
			gs = append(gs, emberPaletted(z))
			mo.Advance(SceneEmbers, true, emberFrameAt)
		}
		writePNG(t, dir+"/zoom_"+mode+".png", emberGrid(zs, 5))
		writePNG(t, dir+"/zoom_"+mode+"_first4.png", emberGrid(zs[:4], 2))
		writeEmberGIF(t, dir+"/zoom_"+mode+".gif", gs)
	}
}

// BenchmarkEmbersFrame times one 20 fps frame at 184×44 beside prose, fed and mid-gust.
func BenchmarkEmbersFrame(b *testing.B) {
	const cols, rows = 184, 44
	an := proseAnchor(cols, 2, 40)
	var mo Motion
	for i := range 200 {
		if i > 150 {
			mo.Key(false)
		}
		mo.Step(SceneEmbers, true)
	}
	mo.Send(SceneEmbers, true)
	mo.Step(SceneEmbers, true)
	b.ResetTimer()
	for range b.N {
		mo.Frame(SceneEmbers, cols, rows, an, nil)
	}
}

// TestEmbersLook writes single frames for eyeballing a change quickly: the fire at 120×40,
// beside prose at 184×44, and a 3× zoom of the fire at 120×40:
//
//	DXH_EMBERS_LOOK=/tmp/bonfire go test ./internal/pixel -run TestEmbersLook
func TestEmbersLook(t *testing.T) {
	dir := os.Getenv("DXH_EMBERS_LOOK")
	if dir == "" {
		t.Skip("set DXH_EMBERS_LOOK=<dir> to write frames")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var mo Motion
	for range 200 {
		mo.Step(SceneEmbers, true)
	}
	const cols, rows = 120, 40
	an := CenteredAnchor(cols, rows)
	cells, _ := mo.Frame(SceneEmbers, cols, rows, an, nil)
	full := cellsPNG(cells, cols, rows)
	writePNG(t, dir+"/look_120.png", full)
	v := emberLayout(newDotCanvas(cols*2, rows*4), an, ambientState{})
	crop := image.Rect(int(v.fx-v.Wb*1.25)*4, int(v.by-v.H*1.45)*4, int(v.fx+v.Wb*1.25)*4, rows*4*4)
	writePNG(t, dir+"/look_zoom.png", emberZoom(full, crop, 3))
	// The logs alone, front ones brighter, over the frame.
	m := newFireMask(newDotCanvas(cols*2, rows*4), v.pile())
	withLogs := image.NewRGBA(full.Bounds())
	draw.Draw(withLogs, full.Bounds(), full, image.Point{}, draw.Src)
	for y := 0; y < rows*4; y++ {
		for x := 0; x < cols*2; x++ {
			if cv := m.cover(x, y); cv > 0 {
				col := color.RGBA{0x40, 0x60, 0x90, 0xFF}
				if cv == 2 {
					col = color.RGBA{0x60, 0xA0, 0xE0, 0xFF}
				}
				draw.Draw(withLogs, image.Rect(x*4+1, y*4+1, x*4+3, y*4+3), &image.Uniform{col}, image.Point{}, draw.Src)
			}
		}
	}
	writePNG(t, dir+"/look_logs.png", emberZoom(withLogs, crop, 3))
	const tc, tr = 184, 44
	ta := proseAnchor(tc, 2, 40)
	pc, _ := mo.Frame(SceneEmbers, tc, tr, ta, nil)
	writePNG(t, dir+"/look_tui.png", emberProse(pc, tc, tr, 2, 40))
}

// The flames are the hero: over a few seconds their tips reach, on average, at least twice the
// pile's height above the ground, and the logs in front never carry a flame's dot.
func TestEmbersFlamesTowerOverThePile(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {184, 44}} {
		cols, rows := size[0], size[1]
		an := CenteredAnchor(cols, rows)
		if cols == 184 {
			an = proseAnchor(cols, 2, 40)
		}
		var mo Motion
		for range 200 {
			mo.Step(SceneEmbers, true)
		}
		c := newDotCanvas(cols*2, rows*4)
		v := emberLayout(c, an, mo.state(SceneEmbers))
		m := newFireMask(c, v.pile())
		sum := 0.0
		const frames = 100
		for range frames {
			c := newDotCanvas(cols*2, rows*4)
			drawEmbersField(c, an, mo.state(SceneEmbers))
			top := v.gy
			for y := 0; y < c.h; y++ {
				for x := 0; x < c.w; x++ {
					switch c.matAt(x, y) {
					case matFireCore, matFireYellow, matFireOrange, matFireRed:
						if c.at(x, y) == inkNone {
							continue
						}
						if m.cover(x, y) == coverFront {
							t.Fatalf("%dx%d: a flame dot at (%d, %d) on a front log", cols, rows, x, y)
						}
						top = math.Min(top, float64(y))
					}
				}
			}
			sum += v.gy - top
			mo.Advance(SceneEmbers, true, emberFrameAt)
		}
		if mean := sum / frames; mean < 2*v.P {
			t.Errorf("%dx%d: the flames reach %.0f dots above the ground on average, under twice the pile's %.0f", cols, rows, mean, v.P)
		} else {
			t.Logf("%dx%d: flames reach %.0f dots on average, the pile %.0f (%.1f×)", cols, rows, mean, v.P, mean/v.P)
		}
	}
}

// BenchmarkEmbersFrameIdle times one 20 fps frame at 184×44 beside prose, at rest.
func BenchmarkEmbersFrameIdle(b *testing.B) {
	const cols, rows = 184, 44
	an := proseAnchor(cols, 2, 40)
	var mo Motion
	for range 200 {
		mo.Step(SceneEmbers, true)
	}
	b.ResetTimer()
	for range b.N {
		mo.Frame(SceneEmbers, cols, rows, an, nil)
	}
}

// Typing never flashes thin lines: no run of cells lights for a single frame at 20 fps while
// someone types in bursts (a fed tongue once grew in as a flat sliver at the flames' foot,
// and each keystroke's jolt made it blink).
func TestEmbersTypingNeverFlashesLines(t *testing.T) {
	for _, size := range [][2]int{{184, 44}, {120, 40}} {
		cols, rows := size[0], size[1]
		an := CenteredAnchor(cols, rows)
		for _, seed := range []uint32{0, 777} {
			mo := Motion{Seed: seed}
			for range 100 {
				mo.Step(SceneEmbers, true)
			}
			var frames [][]Cell
			for f := 0; f < 720; f++ {
				if f%180 < 120 && f%3 == 0 {
					mo.Key(false)
				}
				mo.Advance(SceneEmbers, true, 0.05/0.12)
				cells, _ := mo.Frame(SceneEmbers, cols, rows, an, nil)
				frames = append(frames, cells)
			}
			for f := 1; f+1 < len(frames); f++ {
				a, b, c := frames[f-1], frames[f], frames[f+1]
				for y := 0; y < rows; y++ {
					run := 0
					for x := 0; x <= cols; x++ {
						if x < cols {
							i := y*cols + x
							if b[i].Bits != 0 && a[i].Bits == 0 && c[i].Bits == 0 {
								run++
								continue
							}
						}
						if run >= 4 {
							t.Fatalf("%dx%d seed %d: frame %d row %d flashes %d cells for one frame", cols, rows, seed, f, y, run)
						}
						run = 0
					}
				}
			}
		}
	}
}
