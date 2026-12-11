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

// shoreFrameAt is the 20 fps frame step (the TUI draws every 50 ms; a tick is 120 ms).
const shoreFrameAt = 50.0 / 120

// TestShoreStrips writes motion strips of the shore beside rain's, for eyeballing:
//
//	DXH_SHORE_STRIP=/tmp/shore go test ./internal/pixel -run TestShoreStrips
func TestShoreStrips(t *testing.T) {
	dir := os.Getenv("DXH_SHORE_STRIP")
	if dir == "" {
		t.Skip("set DXH_SHORE_STRIP=<dir> to write strips")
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
		return stack([]*image.RGBA{shot(a, SceneShore), shot(b, SceneRain)}, 4, true)
	}
	warm := func(mo *Motion) {
		for range 200 {
			mo.Step(SceneShore, true)
		}
	}
	var notes strings.Builder

	// 1. Idle: 12 frames about 0.5 s apart (4 frames at 20 fps), shore | rain.
	{
		var s, r Motion
		warm(&s)
		warm(&r)
		var pairs []*image.RGBA
		for k := range 12 {
			if k > 0 {
				for range 10 {
					s.Advance(SceneShore, true, shoreFrameAt)
					r.Advance(SceneRain, true, shoreFrameAt)
				}
			}
			pairs = append(pairs, pair(&s, &r))
		}
		writePNG(t, dir+"/shore_idle.png", shoreGrid(pairs, 2))
	}
	// 2. Typing: calm to heavy surf over about 8 s, every 0.6 s; then easing off.
	{
		var s, r Motion
		warm(&s)
		warm(&r)
		var pairs []*image.RGBA
		fmt.Fprintf(&notes, "typing readouts:")
		for k := range 16 {
			// keystrokes per tick ramp from none up to a fast typist's 3, then stop at k=12
			for i := range 5 {
				keys := 0
				if k < 12 {
					keys = (k*5 + i) / 18
				}
				for range keys {
					s.Key(false)
					r.Key(false)
				}
				s.Step(SceneShore, true)
				r.Step(SceneRain, true)
			}
			fmt.Fprintf(&notes, " %q/%q", s.Readout(SceneShore, nil), r.Readout(SceneRain, nil))
			pairs = append(pairs, pair(&s, &r))
		}
		notes.WriteString("\n")
		writePNG(t, dir+"/shore_typing.png", shoreGrid(pairs, 2))
	}
	// 3. Enter at 20 fps from the moment it fires until it has faded (2.8 s), shore | rain.
	{
		var s, r Motion
		warm(&s)
		warm(&r)
		s.Send(SceneShore, true)
		r.Send(SceneRain, true)
		var ss, rs []*image.RGBA
		var gs []*image.Paletted
		for range 56 {
			ss = append(ss, shot(&s, SceneShore))
			rs = append(rs, shot(&r, SceneRain))
			s.Advance(SceneShore, true, shoreFrameAt)
			r.Advance(SceneRain, true, shoreFrameAt)
		}
		for _, im := range ss {
			gs = append(gs, shorePaletted(im))
		}
		writePNG(t, dir+"/shore_enter.png", shoreGrid(ss, 7))
		writePNG(t, dir+"/rain_enter.png", shoreGrid(rs, 7))
		writeShoreGIF(t, dir+"/shore_enter.gif", gs)
	}
	// An idle minute as a GIF at 20 fps (the first 12 s), and typing.
	{
		var s Motion
		warm(&s)
		var gs []*image.Paletted
		for range 240 {
			gs = append(gs, shorePaletted(shot(&s, SceneShore)))
			s.Advance(SceneShore, true, shoreFrameAt)
		}
		writeShoreGIF(t, dir+"/shore_idle.gif", gs)
		gs = nil
		for f := range 200 {
			if f < 140 && f%2 == 0 {
				s.Key(false)
			}
			if f == 150 {
				s.Send(SceneShore, true)
			}
			gs = append(gs, shorePaletted(shot(&s, SceneShore)))
			s.Advance(SceneShore, true, shoreFrameAt)
		}
		writeShoreGIF(t, dir+"/shore_typing.gif", gs)
	}
	// 4. A TUI-like frame: prose down the left, the scene only in the blank cells; shore over rain.
	{
		const tc, tr = 184, 44
		ta := proseAnchor(tc, 2, 40)
		var s, r Motion
		warm(&s)
		warm(&r)
		var frames []*image.RGBA
		for _, sc := range []Scene{SceneShore, SceneRain} {
			mo := &s
			if sc == SceneRain {
				mo = &r
			}
			cells, _ := mo.Frame(sc, tc, tr, ta, nil)
			frames = append(frames, shoreProse(cells, tc, tr, 2, 40))
		}
		s.Send(SceneShore, true)
		for range 8 {
			s.Advance(SceneShore, true, shoreFrameAt)
		}
		cells, _ := s.Frame(SceneShore, tc, tr, ta, nil)
		frames = append(frames, shoreProse(cells, tc, tr, 2, 40))
		writePNG(t, dir+"/shore_tui.png", stack(frames, 6, false))
	}
	// 5. 3× zooms: the breaking wave at rest, and the glow at a few moments.
	{
		var s Motion
		warm(&s)
		for range 30 {
			s.Step(SceneShore, true)
		}
		c := newDotCanvas(cols*2, rows*4)
		v := shoreLayout(c, an, s.state(SceneShore))
		crop := image.Rect(int(an.cx-70)*4, int(v.hz-6)*4, int(an.cx+70)*4, int(v.bottom)*4)
		var zs []*image.RGBA
		for range 4 {
			zs = append(zs, shoreZoom(shot(&s, SceneShore), crop, 3))
			for range 12 {
				s.Advance(SceneShore, true, shoreFrameAt)
			}
		}
		writePNG(t, dir+"/shore_zoom_break.png", stack(zs, 6, false))
		zs = nil
		s.Send(SceneShore, true)
		for f := range 40 {
			if f == 2 || f == 8 || f == 16 || f == 26 {
				zs = append(zs, shoreZoom(shot(&s, SceneShore), crop, 3))
			}
			s.Advance(SceneShore, true, shoreFrameAt)
		}
		writePNG(t, dir+"/shore_zoom_glow.png", stack(zs, 6, false))
		// The glow on a wave just as it breaks: wait for the next wave to reach the break line.
		for shoreClock(s.state(SceneShore))-math.Floor(shoreClock(s.state(SceneShore))) > 0.03 || s.Vel > 0 {
			s.Advance(SceneShore, true, shoreFrameAt)
		}
		zs = nil
		s.Send(SceneShore, true)
		var gs []*image.Paletted
		for f := range 56 {
			if f == 1 || f == 6 || f == 12 || f == 20 || f == 30 {
				zs = append(zs, shoreZoom(shot(&s, SceneShore), crop, 3))
			}
			gs = append(gs, shorePaletted(shoreZoom(shot(&s, SceneShore), crop, 2)))
			s.Advance(SceneShore, true, shoreFrameAt)
		}
		writePNG(t, dir+"/shore_zoom_glow_break.png", stack(zs, 6, false))
		writeShoreGIF(t, dir+"/shore_zoom_glow_break.gif", gs)
	}
	// 6. Calm over heavy surf at the same moment of a wave (mid-peel), at a readable size.
	{
		const cc, cr = 120, 40
		ca := CenteredAnchor(cc, cr)
		frac := func(mo *Motion) float64 {
			k := shoreClock(mo.state(SceneShore))
			return k - math.Floor(k)
		}
		var calm, heavy Motion
		warm(&calm)
		warm(&heavy)
		for frac(&calm) < 0.1 || frac(&calm) > 0.11 {
			calm.Advance(SceneShore, true, 0.05)
		}
		for i := 0; i < 400 && (i < 60 || frac(&heavy) < 0.1 || frac(&heavy) > 0.13); i++ {
			if i%2 == 0 {
				heavy.Key(false) // a fast typist
			}
			heavy.Advance(SceneShore, true, 0.5)
		}
		var fr []*image.RGBA
		for _, mo := range []*Motion{&calm, &heavy} {
			cells, _ := mo.Frame(SceneShore, cc, cr, ca, nil)
			fr = append(fr, cellsPNG(cells, cc, cr))
		}
		fmt.Fprintf(&notes, "calm vs heavy: %q / %q\n", calm.Readout(SceneShore, nil), heavy.Readout(SceneShore, nil))
		writePNG(t, dir+"/shore_calm_vs_heavy.png", stack(fr, 6, false))
	}
	// Typing at a steady rhythm, a key every 1 to 4 ticks: the worst single frame's change (20 fps).
	notes.WriteString("typing, worst frame's changed cells by key interval (ticks):")
	for every := 1; every <= 4; every++ {
		var mo Motion
		warm(&mo)
		var prev []Cell
		worst := 0
		for f := range 600 {
			if f%(every*12/5+1) == 0 { // a 120 ms tick is 2.4 frames
				mo.Key(false)
			}
			cells, _ := mo.Frame(SceneShore, 120, 40, CenteredAnchor(120, 40), nil)
			if prev != nil {
				n := 0
				for i, c := range cells {
					if c != prev[i] {
						n++
					}
				}
				worst = max(worst, n)
			}
			prev = cells
			mo.Advance(SceneShore, true, shoreFrameAt)
		}
		fmt.Fprintf(&notes, " %d:%d", every, worst)
	}
	notes.WriteString("\n")
	// How much of the breaking wave Enter's light reaches, beside prose (184×44): the span of
	// glowing columns over the span of the surf's lit columns, worst over 8 phases × seeds.
	{
		ta := proseAnchor(184, 2, 40)
		worst := 1.0
		for _, seed := range varietySeeds {
			for k := range 8 {
				var mo, calm Motion
				mo.Seed, calm.Seed = seed, seed
				for range 200 + 9*k {
					mo.Step(SceneShore, true)
					calm.Step(SceneShore, true)
				}
				c := newDotCanvas(368, 176)
				v := shoreLayout(c, ta, mo.state(SceneShore))
				band := int(v.yb/4) - 3
				mo.Send(SceneShore, true)
				calm.Vel = mo.Vel
				glo, ghi, wlo, whi := 999, -1, 999, -1
				for range 44 {
					cells, _ := mo.Frame(SceneShore, 184, 44, ta, nil)
					still, _ := calm.Frame(SceneShore, 184, 44, ta, nil)
					for i, c := range cells {
						col, row := i%184, i/184
						if row < band {
							continue
						}
						if c.Mat == matShoreGlow || c.Mat == matShoreGlowHot || c.Mat == matShoreGlowDim {
							glo, ghi = min(glo, col), max(ghi, col)
						}
						if still[i].Bits != 0 && still[i].Mat != matShoreSand {
							wlo, whi = min(wlo, col), max(whi, col)
						}
					}
					mo.Advance(SceneShore, true, shoreFrameAt)
					calm.Advance(SceneShore, true, shoreFrameAt)
				}
				if whi > wlo {
					worst = math.Min(worst, float64(max(0, ghi-glo))/float64(whi-wlo))
				}
			}
		}
		fmt.Fprintf(&notes, "glow reach beside prose, worst share of the surf's span: %.2f\n", worst)
	}
	// Glow cells (glow and hot) at their peak over frames 2–12, for Enters at 8 phases.
	notes.WriteString("glow peak cells by phase:")
	for k := range 8 {
		var mo Motion
		for range 200 + 9*k {
			mo.Step(SceneShore, true)
		}
		mo.Send(SceneShore, true)
		peak := 0
		for f := range 13 {
			cells, _ := mo.Frame(SceneShore, cols, rows, an, nil)
			n := 0
			for _, c := range cells {
				if c.Mat == matShoreGlow || c.Mat == matShoreGlowHot {
					n++
				}
			}
			if f >= 2 {
				peak = max(peak, n)
			}
			mo.Advance(SceneShore, true, shoreFrameAt)
		}
		fmt.Fprintf(&notes, " %d", peak)
	}
	notes.WriteString("\n")
	notes.WriteString(shorePaceReport())
	if err := os.WriteFile(dir+"/notes.txt", []byte(notes.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + notes.String())
}

// shorePaceReport measures, at 20 fps, the share of lit cells that change from one frame to
// the next: idle, typing and through Enter, for shore and rain alike.
func shorePaceReport() string {
	var b strings.Builder
	for _, size := range [][2]int{{120, 40}, {184, 44}} {
		cols, rows := size[0], size[1]
		an := CenteredAnchor(cols, rows)
		if cols == 184 {
			an = proseAnchor(cols, 2, 40)
		}
		for _, sc := range []Scene{SceneShore, SceneRain} {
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
					mo.Advance(sc, true, shoreFrameAt)
				}
				fmt.Fprintf(&b, "pace %dx%d %-5s %-6s: %5.1f%% of lit cells change a frame (%.0f of %.0f)\n",
					cols, rows, sc, mode, 100*float64(changed)/float64(max(lit, 1)), float64(changed)/float64(frames), float64(lit)/float64(frames))
			}
		}
	}
	return b.String()
}

// shoreGrid lays images out n to a row.
func shoreGrid(imgs []*image.RGBA, n int) *image.RGBA {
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

// shoreZoom crops r out of src and scales it up k times.
func shoreZoom(src *image.RGBA, r image.Rectangle, k int) *image.RGBA {
	r = r.Intersect(src.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx()*k, r.Dy()*k))
	for y := 0; y < r.Dy()*k; y++ {
		for x := 0; x < r.Dx()*k; x++ {
			out.Set(x, y, src.At(r.Min.X+x/k, r.Min.Y+y/k))
		}
	}
	return out
}

// shoreProse paints a frame as the TUI would show it beside prose: fake paragraphs down the
// left (light grey glyphs), and the scene only in the blank runs before and after each row's
// text (a column clear on the left, two on the right), or across empty rows.
func shoreProse(cells []Cell, cols, rows, top, bottom int) *image.RGBA {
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

// shorePaletted converts a frame for a GIF (the scenes use far fewer than 256 colours).
func shorePaletted(src *image.RGBA) *image.Paletted {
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

func writeShoreGIF(t *testing.T, path string, frames []*image.Paletted) {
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

// Enter lights something at once wherever the waves are in their cycle, the glow only adds
// light, and once it has faded the picture is exactly as it would have been without it.
func TestShoreEnterLightsAndLeavesNoTrace(t *testing.T) {
	const cols, rows = 120, 40
	an := proseAnchor(cols, 2, 36)
	for _, seed := range varietySeeds {
		for k := range 8 {
			var mo, calm Motion
			mo.Seed, calm.Seed = seed, seed
			for range 200 + 9*k {
				mo.Step(SceneShore, true)
				calm.Step(SceneShore, true)
			}
			mo.Send(SceneShore, true)
			calm.Vel = mo.Vel
			glowing := 0
			for f := range 46 {
				cells, _ := mo.Frame(SceneShore, cols, rows, an, nil)
				still, _ := calm.Frame(SceneShore, cols, rows, an, nil)
				n := 0
				for i, c := range cells {
					if c.Mat == matShoreGlow || c.Mat == matShoreGlowHot {
						n++
					}
					if still[i].Bits&^c.Bits != 0 {
						t.Fatalf("seed %#x phase %d frame %d: Enter blanked dots", seed, k, f)
					}
				}
				if f >= 1 && f <= 4 { // within its first 0.2 s
					glowing = max(glowing, n)
				}
				if f == 45 {
					for i, c := range cells {
						if c != still[i] {
							t.Fatalf("seed %#x phase %d: the glow left a trace after it faded", seed, k)
						}
					}
				}
				mo.Advance(SceneShore, true, shoreFrameAt)
				calm.Advance(SceneShore, true, shoreFrameAt)
			}
			if glowing < 3 {
				t.Errorf("seed %#x phase %d: Enter lit only %d cells in its first frames", seed, k, glowing)
			}
		}
	}
}

// TestShoreLongReplay writes a long replay of the shore (typing bursts and an Enter every 211
// ticks, over hundreds of waves, at varied seeds and two sizes) to compare the WebAssembly
// build with native byte for byte; a node script plays the same through pixel.wasm:
//
//	DXH_SHORE_REPLAY=/tmp/shore-native.bin go test ./internal/pixel -run TestShoreLongReplay
func TestShoreLongReplay(t *testing.T) {
	path := os.Getenv("DXH_SHORE_REPLAY")
	if path == "" {
		t.Skip("set DXH_SHORE_REPLAY=<file> to write the replay")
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
				mo.Send(SceneShore, true)
			}
			mo.Step(SceneShore, true)
			if s%5 != 0 {
				continue
			}
			cells, _ := mo.Frame(SceneShore, run.cols, run.rows, CenteredAnchor(run.cols, run.rows), nil)
			for _, c := range cells {
				out = append(out, c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8))
			}
			caption, figure := mo.Status(SceneShore, nil)
			out = append(out, caption+"\t"+figure+"\n"...)
		}
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}
