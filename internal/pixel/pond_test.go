package pixel

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"os"
	"strings"
	"testing"
)

// pondFrameAt is the 20 fps frame step (the TUI draws every 50 ms; a tick is 120 ms).
const pondFrameAt = 50.0 / 120

// TestPondStrips writes motion strips of the pond beside rain's, for eyeballing:
//
//	DXH_POND_STRIP=/tmp/pond go test ./internal/pixel -run TestPondStrips
func TestPondStrips(t *testing.T) {
	dir := os.Getenv("DXH_POND_STRIP")
	if dir == "" {
		t.Skip("set DXH_POND_STRIP=<dir> to write strips")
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
		return stack([]*image.RGBA{shot(a, ScenePond), shot(b, SceneSnow)}, 4, true)
	}
	warm := func(mo *Motion) {
		for range 200 {
			mo.Step(ScenePond, true)
		}
	}
	var notes strings.Builder

	// 1. Idle: 12 frames about 0.5 s apart (4 frames at 20 fps), pond | rain.
	{
		var s, r Motion
		warm(&s)
		warm(&r)
		var pairs []*image.RGBA
		for k := range 12 {
			if k > 0 {
				for range 4 {
					s.Advance(ScenePond, true, pondFrameAt)
					r.Advance(SceneSnow, true, pondFrameAt)
				}
			}
			pairs = append(pairs, pair(&s, &r))
		}
		writePNG(t, dir+"/pond_idle.png", pondGrid(pairs, 2))
	}
	// 2. Typing: still to shower over about 8 s, every 0.6 s; then easing off.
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
				s.Step(ScenePond, true)
				r.Step(SceneSnow, true)
			}
			fmt.Fprintf(&notes, " %q/%q", s.Readout(ScenePond, nil), r.Readout(SceneSnow, nil))
			pairs = append(pairs, pair(&s, &r))
		}
		notes.WriteString("\n")
		writePNG(t, dir+"/pond_typing.png", pondGrid(pairs, 2))
	}
	// 3. Enter at 20 fps from the moment it fires until it has faded (2.4 s), pond | rain.
	{
		var s, r Motion
		warm(&s)
		warm(&r)
		s.Send(ScenePond, true)
		r.Send(SceneSnow, true)
		var ss, rs []*image.RGBA
		var gs []*image.Paletted
		for range 49 {
			ss = append(ss, shot(&s, ScenePond))
			rs = append(rs, shot(&r, SceneSnow))
			s.Advance(ScenePond, true, pondFrameAt)
			r.Advance(SceneSnow, true, pondFrameAt)
		}
		for _, im := range ss {
			gs = append(gs, pondPaletted(im))
		}
		writePNG(t, dir+"/pond_enter.png", pondGrid(ss, 7))
		writePNG(t, dir+"/rain_enter.png", pondGrid(rs, 7))
		writePondGIF(t, dir+"/pond_enter.gif", gs)
	}
	// GIFs at 20 fps: 12 s idle; typing up to a shower, easing off, then an Enter.
	{
		var s Motion
		warm(&s)
		var gs []*image.Paletted
		for range 240 {
			gs = append(gs, pondPaletted(shot(&s, ScenePond)))
			s.Advance(ScenePond, true, pondFrameAt)
		}
		writePondGIF(t, dir+"/pond_idle.gif", gs)
		gs = nil
		for f := range 260 {
			if f < 140 && f%2 == 0 {
				s.Key(false)
			}
			if f == 210 {
				s.Send(ScenePond, true)
			}
			gs = append(gs, pondPaletted(shot(&s, ScenePond)))
			s.Advance(ScenePond, true, pondFrameAt)
		}
		writePondGIF(t, dir+"/pond_typing.gif", gs)
	}
	// 4. A TUI-like frame: prose down the left, the scene only in the blank cells; pond over
	// rain, then the pond a moment into an Enter.
	{
		const tc, tr = 184, 44
		ta := proseAnchor(tc, 2, 40)
		var s, r Motion
		warm(&s)
		warm(&r)
		var frames []*image.RGBA
		for _, sc := range []Scene{ScenePond, SceneSnow} {
			mo := &s
			if sc == SceneSnow {
				mo = &r
			}
			cells, _ := mo.Frame(sc, tc, tr, ta, nil)
			frames = append(frames, pondProse(cells, tc, tr, 2, 40))
		}
		s.Send(ScenePond, true)
		for range 5 {
			s.Advance(ScenePond, true, pondFrameAt)
		}
		cells, _ := s.Frame(ScenePond, tc, tr, ta, nil)
		frames = append(frames, pondProse(cells, tc, tr, 2, 40))
		writePNG(t, dir+"/pond_tui.png", stack(frames, 6, false))
	}
	// 5. 3× zooms: rings at rest, and the carp's glint and ring at a few moments.
	{
		var s Motion
		warm(&s)
		c := newDotCanvas(cols*2, rows*4)
		v := pondLayout(c, an, s.state(ScenePond))
		crop := image.Rect(int(an.cx-70)*4, int(v.bank-4)*4, int(an.cx+70)*4, int(v.bottom)*4)
		var zs []*image.RGBA
		for range 3 {
			zs = append(zs, pondZoom(shot(&s, ScenePond), crop, 3))
			for range 6 {
				s.Advance(ScenePond, true, pondFrameAt)
			}
		}
		writePNG(t, dir+"/pond_zoom_rings.png", stack(zs, 6, false))
		zs = nil
		s.Send(ScenePond, true)
		cp := pondCarpFor(s.state(ScenePond), an, v)
		cc := image.Rect(int(cp.x-45)*4, int(cp.y-14)*4, int(cp.x+45)*4, int(cp.y+18)*4)
		for f := range 40 {
			if f == 1 || f == 3 || f == 5 || f == 8 || f == 14 || f == 24 {
				zs = append(zs, pondZoom(shot(&s, ScenePond), cc, 3))
			}
			s.Advance(ScenePond, true, pondFrameAt)
		}
		writePNG(t, dir+"/pond_zoom_carp.png", pondGrid(zs, 2))
	}
	// 6. Still over shower, one frame each, at a readable size.
	{
		const cc, cr = 120, 40
		ca := CenteredAnchor(cc, cr)
		var calm, heavy Motion
		warm(&calm)
		warm(&heavy)
		for range 40 {
			heavy.Key(false)
			heavy.Key(false)
			heavy.Step(ScenePond, true)
			calm.Step(ScenePond, true)
		}
		var fr []*image.RGBA
		for _, mo := range []*Motion{&calm, &heavy} {
			cells, _ := mo.Frame(ScenePond, cc, cr, ca, nil)
			fr = append(fr, cellsPNG(cells, cc, cr))
		}
		writePNG(t, dir+"/pond_still_vs_shower.png", stack(fr, 6, false))
	}
	notes.WriteString(pondPaceReport())
	if err := os.WriteFile(dir+"/notes.txt", []byte(notes.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + notes.String())
}

// pondPaceReport measures, at 20 fps, the lit cells and the share of them that change from
// one frame to the next: idle, typing and through Enter, for pond and rain alike.
func pondPaceReport() string {
	var b strings.Builder
	for _, size := range [][2]int{{100, 30}, {120, 40}, {184, 44}} {
		cols, rows := size[0], size[1]
		an := CenteredAnchor(cols, rows)
		if cols == 184 {
			an = proseAnchor(cols, 2, 40)
		}
		for _, sc := range []Scene{ScenePond, SceneSnow} {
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
					mo.Advance(sc, true, pondFrameAt)
				}
				fmt.Fprintf(&b, "pace %dx%d %-4s %-6s: %5.1f%% of lit cells change a frame (%.0f of %.0f)\n",
					cols, rows, sc, mode, 100*float64(changed)/float64(max(lit, 1)), float64(changed)/float64(frames), float64(lit)/float64(frames))
			}
		}
	}
	return b.String()
}

// pondGrid lays images out n to a row.
func pondGrid(imgs []*image.RGBA, n int) *image.RGBA {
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

// pondZoom crops r out of src and scales it up k times.
func pondZoom(src *image.RGBA, r image.Rectangle, k int) *image.RGBA {
	r = r.Intersect(src.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx()*k, r.Dy()*k))
	for y := 0; y < r.Dy()*k; y++ {
		for x := 0; x < r.Dx()*k; x++ {
			out.Set(x, y, src.At(r.Min.X+x/k, r.Min.Y+y/k))
		}
	}
	return out
}

// pondProse paints a frame as the TUI would show it beside prose: fake paragraphs down the
// left (light grey glyphs), and the scene only in the blank runs before and after each row's
// text (a column clear on the left, two on the right), or across empty rows.
func pondProse(cells []Cell, cols, rows, top, bottom int) *image.RGBA {
	const cellW, cellH = 8, 16
	img := cellsPNG(cells, cols, rows)
	left := 18
	glyph := color.RGBA{0xC9, 0xD1, 0xD9, 0xFF}
	line := 0
	for row := top; row <= bottom; row++ {
		par := line % 6
		line++
		if par == 5 { // a blank row between paragraphs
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

// pondPaletted converts a frame for a GIF (the scenes use far fewer than 256 colours).
func pondPaletted(src *image.RGBA) *image.Paletted {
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

func writePondGIF(t *testing.T, path string, frames []*image.Paletted) {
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

// Enter shows something at once wherever the rain is in its cycle, only adds light, stays on
// the water, and once it has faded the picture is exactly as it would have been without it.
func TestPondEnterLightsAndLeavesNoTrace(t *testing.T) {
	const cols, rows = 120, 40
	an := proseAnchor(cols, 2, 36)
	for _, seed := range varietySeeds {
		for k := range 8 {
			var mo, calm Motion
			mo.Seed, calm.Seed = seed, seed
			for range 200 + 9*k {
				mo.Step(ScenePond, true)
				calm.Step(ScenePond, true)
			}
			mo.Send(ScenePond, true)
			calm.Vel = mo.Vel
			bright := 0
			for f := range 46 {
				cells, _ := mo.Frame(ScenePond, cols, rows, an, nil)
				still, _ := calm.Frame(ScenePond, cols, rows, an, nil)
				n := 0
				for i, c := range cells {
					if c.Mat == matPondCarp && still[i].Mat != matPondCarp {
						n++
					}
					if still[i].Bits&^c.Bits != 0 {
						t.Fatalf("seed %#x phase %d frame %d: Enter blanked dots", seed, k, f)
					}
				}
				if f == 1 {
					bright = n
				}
				if f == 45 {
					for i, c := range cells {
						if c != still[i] {
							t.Fatalf("seed %#x phase %d: the carp left a trace after it faded", seed, k)
						}
					}
				}
				mo.Advance(ScenePond, true, pondFrameAt)
				calm.Advance(ScenePond, true, pondFrameAt)
			}
			if bright < 3 {
				t.Errorf("seed %#x phase %d: Enter's glint lit only %d cells in its first frames", seed, k, bright)
			}
		}
	}
}

// The pond opens with plenty to see at every seed, keeps drawing after days, and a frame
// drawn twice is the same frame.
func TestPondOpensAndSurvives(t *testing.T) {
	for _, seed := range varietySeeds {
		mo := Motion{Seed: seed}
		cells, _ := mo.Frame(ScenePond, 180, 56, CenteredAnchor(180, 56), nil)
		if lit := litCells(cells); lit < 200 {
			t.Errorf("seed %#x: only %d lit cells on a fresh clock", seed, lit)
		}
		mo = Motion{Seed: seed, Pos: 2e6, Drift: 5e5, Vel: 1}
		cells, _ = mo.Frame(ScenePond, 180, 56, CenteredAnchor(180, 56), nil)
		again, _ := mo.Frame(ScenePond, 180, 56, CenteredAnchor(180, 56), nil)
		if lit := litCells(cells); lit < 40 {
			t.Errorf("seed %#x: only %d lit cells on a long-running clock", seed, lit)
		}
		for i := range cells {
			if cells[i] != again[i] {
				t.Fatalf("seed %#x: a frame drawn twice differs", seed)
			}
		}
	}
}

// The readout follows the rain: still at rest, a shower flat out.
func TestPondReadout(t *testing.T) {
	if got := pondReadout(ambientState{}); got != "pond · still" {
		t.Errorf("at rest: %q", got)
	}
	if got := pondReadout(ambientState{vel: MaxVel, typed: MaxVel}); got != "pond · shower" {
		t.Errorf("flat out: %q", got)
	}
}

// TestPondLongReplay writes a long replay of the pond (typing bursts and an Enter every 211
// ticks, through thousands of drops, at varied seeds and three sizes) to compare the
// WebAssembly build with native byte for byte; a node script plays the same through pixel.wasm:
//
//	DXH_POND_REPLAY=/tmp/pond-native.bin go test ./internal/pixel -run TestPondLongReplay
func TestPondLongReplay(t *testing.T) {
	path := os.Getenv("DXH_POND_REPLAY")
	if path == "" {
		t.Skip("set DXH_POND_REPLAY=<file> to write the replay")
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
				mo.Send(ScenePond, true)
			}
			mo.Step(ScenePond, true)
			if s%5 != 0 {
				continue
			}
			cells, _ := mo.Frame(ScenePond, run.cols, run.rows, CenteredAnchor(run.cols, run.rows), nil)
			for _, c := range cells {
				out = append(out, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, figure := mo.Status(ScenePond, nil)
			out = append(out, caption+"\t"+figure+"\n"...)
		}
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}
