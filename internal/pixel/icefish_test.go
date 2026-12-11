package pixel

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/png"
	"math"
	"os"
	"strings"
	"testing"
)

// iceFrameAt is the 20 fps frame step (the TUI draws every 50 ms; a tick is 120 ms).
const iceFrameAt = 50.0 / 120

// iceLeftAnchor is a synthetic layout with the open space on the left of the prose (dxh only
// ever opens it on the right, but the scene mirrors its group for it).
func iceLeftAnchor(cols, rows int) spaceAnchor {
	an := proseAnchor(cols, 2, rows-4)
	an.cx = float64(cols*2) - an.cx
	return an
}

// iceAuroraDrift is a drift at which the aurora is fully up: the middle of the first slot
// that has one.
func iceAuroraDrift(seed uint32) float64 {
	st := ambientState{seed: seed}
	for n := 2; ; n++ {
		T := (float64(n) + 0.5) * iceAuroraSlot
		if iceAuroraEnv(st, T) > 0.99 {
			return T / iceSecs
		}
	}
}

// iceGrid lays images out n to a row.
func iceGrid(imgs []*image.RGBA, n int) *image.RGBA {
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

// iceZoom crops r out of src and scales it up k times.
func iceZoom(src *image.RGBA, r image.Rectangle, k int) *image.RGBA {
	r = r.Intersect(src.Bounds())
	out := image.NewRGBA(image.Rect(0, 0, r.Dx()*k, r.Dy()*k))
	for y := 0; y < r.Dy()*k; y++ {
		for x := 0; x < r.Dx()*k; x++ {
			out.Set(x, y, src.At(r.Min.X+x/k, r.Min.Y+y/k))
		}
	}
	return out
}

// iceProse paints a frame as the TUI would show it beside prose: fake paragraphs down the
// left, and the scene only in the blank runs before and after each row's text.
func iceProse(cells []Cell, cols, rows, top, bottom int) *image.RGBA {
	const cellW, cellH = 8, 16
	img := cellsPNG(cells, cols, rows)
	left := 18
	glyph := color.RGBA{0x9A, 0xA3, 0xAE, 0xFF}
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

// icePaletted converts a frame for a GIF.
func icePaletted(src *image.RGBA) *image.Paletted {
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
	out := image.NewPaletted(image.Rect(0, 0, b.Dx(), b.Dy()), pal)
	draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
	return out
}

func writeIceGIF(t *testing.T, path string, frames []*image.Paletted) {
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

func readIcePNG(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	out := image.NewRGBA(image.Rect(0, 0, src.Bounds().Dx(), src.Bounds().Dy()))
	draw.Draw(out, out.Bounds(), src, src.Bounds().Min, draw.Src)
	return out, nil
}

// TestIcefishPreviews writes the previews: the 184×44 frame beside prose (tui.png), the group
// at 3× (zoom.png), the approved sketch's zoom next to the real one at the same scale
// (sketch_vs_real.png, if /tmp/icefish-sketch/A_zoom.png is there), an aurora night
// (aurora.png), other sizes and the mirrored layout (sizes.png), idle, typing and Enter GIFs
// at 20 fps, and the pace report:
//
//	DXH_ICEFISH_STRIP=/tmp/icefish go test ./internal/pixel -run TestIcefishPreviews
func TestIcefishPreviews(t *testing.T) {
	dir := os.Getenv("DXH_ICEFISH_STRIP")
	if dir == "" {
		t.Skip("set DXH_ICEFISH_STRIP=<dir> to write previews")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const cols, rows = 184, 44
	an := proseAnchor(cols, 2, 40)
	tui := func(mo *Motion) *image.RGBA {
		cells, _ := mo.Frame(SceneIcefish, cols, rows, an, nil)
		return iceProse(cells, cols, rows, 2, 40)
	}
	warm := func(mo *Motion) {
		for range 200 {
			mo.Step(SceneIcefish, true)
		}
	}
	// The open space, for the GIFs; the group, for the zoom (4 px a dot).
	open := image.Rect(112*8, 0, cols*8, rows*16)
	v := iceLayout(newDotCanvas(cols*2, rows*4), an, ambientState{})
	land, _, _ := v.landing(iceCatch{far: 17, size: 9})
	group := image.Rect(int(v.gx-v.gr-8)*4, int(v.hz-6)*4, int(land+12)*4, int(v.bottom)*4)
	var notes strings.Builder

	// tui.png, zoom.png and the sketch beside the real thing.
	{
		var s Motion
		warm(&s)
		img := tui(&s)
		writePNG(t, dir+"/tui.png", img)
		writePNG(t, dir+"/zoom.png", iceZoom(img, group, 3))
		real := iceZoom(img, image.Rect(118*8, 24*16, 184*8, 44*16), 2)
		if sk, err := readIcePNG("/tmp/icefish-sketch/A_zoom.png"); err == nil && sk.Bounds().Size() == real.Bounds().Size() {
			writePNG(t, dir+"/sketch_vs_real.png", stack([]*image.RGBA{sk, real}, 8, true))
		} else {
			t.Logf("no sketch to compare against (%v)", err)
		}
	}
	// aurora.png: the same night with the aurora up.
	{
		s := Motion{Drift: iceAuroraDrift(0)}
		s.Step(SceneIcefish, true)
		writePNG(t, dir+"/aurora.png", tui(&s))
	}
	// sizes.png: 150×44 beside prose, the mirrored layout, 120×40 and 72×30 centred.
	{
		var fr []*image.RGBA
		for _, sz := range []struct {
			cols, rows int
			an         spaceAnchor
		}{
			{150, 44, proseAnchor(150, 2, 40)},
			{184, 44, iceLeftAnchor(184, 44)},
			{120, 40, CenteredAnchor(120, 40)},
			{72, 30, CenteredAnchor(72, 30)},
		} {
			var s Motion
			warm(&s)
			cells, _ := s.Frame(SceneIcefish, sz.cols, sz.rows, sz.an, nil)
			img := image.NewRGBA(image.Rect(0, 0, 184*8, 44*16))
			draw.Draw(img, img.Bounds(), &image.Uniform{pngBackground}, image.Point{}, draw.Src)
			draw.Draw(img, image.Rect(0, 0, sz.cols*8, sz.rows*16), cellsPNG(cells, sz.cols, sz.rows), image.Point{}, draw.Src)
			fr = append(fr, img)
		}
		writePNG(t, dir+"/sizes.png", stack(fr, 8, false))
	}
	// idle.gif: 10 s at rest (jigs, breaths, a gust), the open space.
	{
		var s Motion
		warm(&s)
		var gs []*image.Paletted
		for range 200 {
			gs = append(gs, icePaletted(tui(&s).SubImage(open).(*image.RGBA)))
			s.Advance(SceneIcefish, true, iceFrameAt)
		}
		writeIceGIF(t, dir+"/idle.gif", gs)
	}
	// typing.gif: calm, then typing building to a squall over about 8 s, then easing off.
	{
		var s Motion
		warm(&s)
		var gs []*image.Paletted
		fmt.Fprintf(&notes, "typing readouts:")
		for f := range 280 {
			if f >= 20 && f < 200 && f%max(1, 6-f/40) == 0 {
				s.Key(false)
			}
			if f%20 == 0 {
				fmt.Fprintf(&notes, " %q", s.Readout(SceneIcefish, nil))
			}
			gs = append(gs, icePaletted(tui(&s).SubImage(open).(*image.RGBA)))
			s.Advance(SceneIcefish, true, iceFrameAt)
		}
		notes.WriteString("\n")
		writeIceGIF(t, dir+"/typing.gif", gs)
	}
	// enter.gif: a catch at 20 fps from the press until it has faded, the group at 2×.
	{
		var s Motion
		warm(&s)
		for range 10 {
			s.Advance(SceneIcefish, true, iceFrameAt)
		}
		s.Send(SceneIcefish, true)
		var gs []*image.Paletted
		var sel []*image.RGBA
		for f := range 52 {
			im := iceZoom(tui(&s), group, 2)
			gs = append(gs, icePaletted(im))
			if f == 3 || f == 7 || f == 10 || f == 13 || f == 17 || f == 24 {
				sel = append(sel, im)
			}
			s.Advance(SceneIcefish, true, iceFrameAt)
		}
		writeIceGIF(t, dir+"/enter.gif", gs)
		writePNG(t, dir+"/enter_sel.png", iceGrid(sel, 3))
	}
	notes.WriteString(icePaceReport())
	if err := os.WriteFile(dir+"/notes.txt", []byte(notes.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + notes.String())
}

// icePaceReport measures, at 20 fps, the lit cells and the share of them that change from one
// frame to the next: idle, typing and through Enter, for the scene and rain alike.
func icePaceReport() string {
	var b strings.Builder
	for _, size := range [][2]int{{120, 40}, {184, 44}} {
		cols, rows := size[0], size[1]
		an := CenteredAnchor(cols, rows)
		if cols == 184 {
			an = proseAnchor(cols, 2, 40)
		}
		for _, sc := range []Scene{SceneIcefish, SceneRain} {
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
					mo.Advance(sc, true, iceFrameAt)
				}
				fmt.Fprintf(&b, "pace %dx%d %-7s %-6s: %5.1f%% of lit cells change a frame (%.0f of %.0f)\n",
					cols, rows, sc, mode, 100*float64(changed)/float64(max(lit, 1)), float64(changed)/float64(frames), float64(lit)/float64(frames))
			}
		}
	}
	return b.String()
}

// iceRestLit is the lit cells at rest, measured as the pace report does: after warming up,
// nothing typed, the cells lit in either of two frames in a row, averaged over 2 s at 20 fps.
func iceRestLit(sc Scene, cols, rows int, an spaceAnchor, seed uint32) float64 {
	mo := Motion{Seed: seed}
	for range 200 {
		mo.Step(sc, true)
	}
	var prev []Cell
	lit := 0
	for f := range 41 {
		cells, _ := mo.Frame(sc, cols, rows, an, nil)
		if f > 0 {
			for i, c := range cells {
				if c.Bits != 0 || prev[i].Bits != 0 {
					lit++
				}
			}
		}
		prev = cells
		mo.Advance(sc, true, iceFrameAt)
	}
	return float64(lit) / 40
}

// At rest the scene stays uncluttered: fewer than twice the lit cells rain has, at the pace
// report's sizes (184×44 beside the prose, 120×40 centred), at every seed.
func TestIcefishClutterBudget(t *testing.T) {
	for _, sz := range []struct {
		cols, rows int
		an         spaceAnchor
	}{{184, 44, proseAnchor(184, 2, 40)}, {120, 40, CenteredAnchor(120, 40)}} {
		rain := iceRestLit(SceneRain, sz.cols, sz.rows, sz.an, 0)
		for _, seed := range varietySeeds {
			got := iceRestLit(SceneIcefish, sz.cols, sz.rows, sz.an, seed)
			if got >= 2*rain {
				t.Errorf("%dx%d seed %#x: %.0f lit cells at rest, rain has %.0f", sz.cols, sz.rows, seed, got, rain)
			}
			if seed == 0 {
				t.Logf("%dx%d: %.0f lit cells at rest, rain %.0f", sz.cols, sz.rows, got, rain)
			}
		}
	}
}

// Enter's catch lights something at once, only adds light (no cell loses a dot), and once it
// has faded the picture is exactly as it would have been without it, at every seed.
func TestIcefishEnterLightsAndLeavesNoTrace(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {184, 44}, {72, 30}} {
		cols, rows := size[0], size[1]
		an := proseAnchor(cols, 2, rows-4)
		for _, seed := range varietySeeds {
			for k := range 6 {
				var mo, calm Motion
				mo.Seed, calm.Seed = seed, seed
				for i := range 200 + 9*k {
					if k%2 == 1 && i%3 == 0 { // some catches while typing
						mo.Key(false)
						calm.Key(false)
					}
					mo.Step(SceneIcefish, true)
					calm.Step(SceneIcefish, true)
				}
				mo.Send(SceneIcefish, true)
				calm.Vel = mo.Vel
				most := 0
				for f := range 46 {
					cells, _ := mo.Frame(SceneIcefish, cols, rows, an, nil)
					still, _ := calm.Frame(SceneIcefish, cols, rows, an, nil)
					n := 0
					for i, c := range cells {
						if c != still[i] {
							n++
						}
						if still[i].Bits&^c.Bits != 0 {
							t.Fatalf("%dx%d seed %#x Enter %d frame %d: the catch blanked dots", cols, rows, seed, k, f)
						}
					}
					if f < 12 {
						most = max(most, n)
					}
					if f >= 40 && n != 0 {
						t.Fatalf("%dx%d seed %#x Enter %d frame %d: %d cells still differ after the catch", cols, rows, seed, k, f, n)
					}
					mo.Advance(SceneIcefish, true, iceFrameAt)
					calm.Advance(SceneIcefish, true, iceFrameAt)
				}
				if most < 8 {
					t.Errorf("%dx%d seed %#x Enter %d: the catch changed at most %d cells", cols, rows, seed, k, most)
				}
			}
		}
	}
}

// iceAnchors are the layouts the group must read in: centred, beside the prose and mirrored.
func iceAnchors(cols, rows int) []spaceAnchor {
	return []spaceAnchor{CenteredAnchor(cols, rows), proseAnchor(cols, 3, rows-4), iceLeftAnchor(cols, rows)}
}

// The group (igloo, lantern, fisher, hole, and wherever a fish lands) is whole on the canvas
// and inside the open space at every size, layout and seed, and reads outward from the prose:
// igloo, then him, then the hole.
func TestIcefishGroupStaysBesideTheProse(t *testing.T) {
	sizes := append([][2]int{{150, 44}, {164, 44}, {150, 30}}, ambientSizes...)
	for _, size := range sizes {
		cols, rows := size[0], size[1]
		for _, an := range iceAnchors(cols, rows) {
			for _, seed := range varietySeeds {
				c := newDotCanvas(cols*2, rows*4)
				v := iceLayout(c, an, ambientState{seed: seed})
				if v.bottom-v.top < 40 {
					continue
				}
				check := func(what string, x, y float64) {
					if x < 0 || x >= v.w || y < v.top || y >= v.bottom || x < v.lo || x > v.hi || v.out(x) < 0 {
						t.Errorf("%dx%d anchor %.0f seed %#x (span %.0f…%.0f): %s at (%.0f, %.0f) is off the picture", cols, rows, an.cx, seed, v.lo, v.hi, what, x, y)
					}
				}
				check("the igloo's back", v.gx-v.dir*(v.gr+1), v.gy)
				check("the igloo's top", v.gx, v.gy-0.92*v.gr)
				check("the tunnel", v.gx+v.dir*(1.16*v.gr+2), v.gy+2)
				for _, p := range [][2]float64{{iceFigU0, iceFigV0}, {iceFigU1, iceFigV0}, {iceFigU0, iceFigV1}, {iceFigU1, iceFigV1}} {
					x, y := v.at(p[0], p[1])
					check("the figure's corner", x, y)
				}
				check("the hole", v.hx+v.dir*5.5*v.s, v.hy)
				check("the lantern", v.lx, v.ly)
				check("the moon", v.mx, v.my)
				for _, k := range []iceCatch{{far: 11, size: 7}, {far: 17, size: 9}} {
					x, y, size := v.landing(k)
					check("a landing fish's tail", x-size*0.55, y)
					check("a landing fish's head", x+size*0.55, y)
					if v.dir*(x-v.hx) < 0 {
						t.Errorf("%dx%d anchor %.0f seed %#x: a fish lands back towards him", cols, rows, an.cx, seed)
					}
				}
				if !(v.out(v.gx) < v.out(v.lx) && v.out(v.lx) < v.out(v.fx) && v.out(v.fx) < v.out(v.hx)) {
					t.Errorf("%dx%d anchor %.0f seed %#x: the group doesn't read igloo, lantern, him, hole outward from the prose", cols, rows, an.cx, seed)
				}
			}
		}
	}
}

// iceSkyMats are the only materials allowed over the prose: stars and falling snow.
var iceSkyMats = map[pixelMat]bool{matIceStar: true, matIceStarBright: true, matIceSnow: true, matIceSnowFar: true, matIceSnowWarm: true}

// Nothing of the land, the group, the aurora or the catch is drawn over the prose: only
// stars and falling snow, at rest, typing, during a catch and under the aurora, either way
// round.
func TestIcefishKeepsOffTheProse(t *testing.T) {
	for _, size := range [][2]int{{184, 44}, {150, 44}, {164, 44}} {
		cols, rows := size[0], size[1]
		for _, an := range []spaceAnchor{proseAnchor(cols, 2, rows-4), iceLeftAnchor(cols, rows)} {
			for _, seed := range varietySeeds {
				for _, st := range []ambientState{
					{drift: 30, seed: seed},
					{drift: 31, pos: 900, typedPos: 900, vel: 1.5, typed: 1.5, typedEase: 1.5, seed: seed},
					{drift: 30, pos: 300, vel: 1, event: 8, eventPos: 300, seed: seed},
					{drift: 30, pos: 300, vel: 1, event: 13, eventPos: 300, seed: seed},
					{drift: iceAuroraDrift(seed), seed: seed},
				} {
					c := newDotCanvas(cols*2, rows*4)
					drawIcefishField(c, an, st)
					v := iceLayout(c, an, st)
					for y := 0; y < c.h; y++ {
						for x := 0; x < c.w; x++ {
							if c.at(x, y) == inkNone || v.out(float64(x)) >= 0 {
								continue
							}
							if m := c.matAt(x, y); !iceSkyMats[m] {
								t.Fatalf("%dx%d anchor %.0f seed %#x %+v: material %d over the prose at (%d, %d)", cols, rows, an.cx, seed, st, m, x, y)
							}
						}
					}
				}
			}
		}
	}
}

// iceCount tallies the lit dots of each material in a box.
func iceCount(c *dotCanvas, x0, y0, x1, y1 float64) map[pixelMat]int {
	n := map[pixelMat]int{}
	for y := int(y0); y <= int(y1); y++ {
		for x := int(x0); x <= int(x1); x++ {
			if c.at(x, y) != inkNone {
				n[c.matAt(x, y)]++
			}
		}
	}
	return n
}

func iceSum(n map[pixelMat]int, ms ...pixelMat) (t int) {
	for _, m := range ms {
		t += n[m]
	}
	return t
}

// The picture reads at rest: the hood and its ruff, the parka's back and hem, the boot soles,
// the igloo's dome and its glowing doorway, the stick and the line, all there; and a dark dot
// of knockout keeps everything else off his edge.
func TestIcefishFigureReads(t *testing.T) {
	figMat := map[pixelMat]bool{}
	for _, m := range []pixelMat{matIceParkaShade, matIceParka, matIceParkaLit, matIceParkaHi, matIceRim, matIceMoonRim,
		matIceRuffShade, matIceRuff, matIceRuffLit, matIceRuffMoon, matIceTrimShade, matIceTrim, matIceTrimLit,
		matIceBoot, matIceBootLit, matIceMitten, matIceStick, matIceLine, matIceBreath} {
		figMat[m] = true
	}
	for _, size := range [][2]int{{184, 44}, {120, 40}, {180, 56}} {
		cols, rows := size[0], size[1]
		for _, an := range iceAnchors(cols, rows) {
			for _, seed := range varietySeeds {
				st := ambientState{drift: 30, seed: seed}
				c := newDotCanvas(cols*2, rows*4)
				drawIcefishField(c, an, st)
				v := iceLayout(c, an, st)
				s := v.s
				fig := iceCount(c, v.fx-14*s, v.by-iceFigV1*s, v.fx+14*s, v.by-iceFigV0*s)
				parka := iceSum(fig, matIceParkaShade, matIceParka, matIceParkaLit, matIceParkaHi, matIceRim, matIceMoonRim)
				ruff := iceSum(fig, matIceRuffShade, matIceRuff, matIceRuffLit, matIceRuffMoon)
				trim := iceSum(fig, matIceTrimShade, matIceTrim, matIceTrimLit)
				boots := iceSum(fig, matIceBoot, matIceBootLit)
				area := s * s
				if float64(parka) < 150*area || float64(ruff) < 12*area || float64(trim) < 15*area || boots < 3 || fig[matIceRim] < 4 {
					t.Errorf("%dx%d anchor %.0f seed %#x: the figure's parts are thin: parka %d ruff %d trim %d boots %d rim %d", cols, rows, an.cx, seed, parka, ruff, trim, boots, fig[matIceRim])
				}
				// The hood: its middle is well filled.
				hx, hy := v.at(0, iceHoodV)
				hood := iceCount(c, hx-3*s, hy-3*s, hx+3*s, hy+3*s)
				if float64(iceSum(hood, matIceParkaShade, matIceParka, matIceParkaLit, matIceParkaHi)) < 14*area {
					t.Errorf("%dx%d anchor %.0f seed %#x: the hood is thin: %v", cols, rows, an.cx, seed, hood)
				}
				igloo := iceCount(c, math.Min(v.gx-v.gr, v.gx+v.dir*1.3*v.gr)-2, v.gy-v.gr, math.Max(v.gx+v.gr, v.gx+v.dir*1.3*v.gr)+2, v.gy+3)
				dome := iceSum(igloo, matIceIglooShade, matIceIglooDim, matIceIgloo, matIceIglooLit, matIceIglooHi, matIceIglooRim, matIceIglooWarm, matIceIglooWarmDim)
				door := iceSum(igloo, matIceDoor, matIceDoorEdge)
				if float64(dome) < 0.6*v.gr*v.gr || float64(door) < 0.04*v.gr*v.gr || igloo[matIceIglooHi]+igloo[matIceIglooLit] == 0 || igloo[matIceIglooRim] == 0 {
					t.Errorf("%dx%d anchor %.0f seed %#x: the igloo is thin: dome %d door %d (%v)", cols, rows, an.cx, seed, dome, door, igloo)
				}
				all := iceCount(c, 0, 0, v.w, v.bottom)
				if all[matIceStick] < 2 || all[matIceLine] < 3 {
					t.Errorf("%dx%d anchor %.0f seed %#x: stick %d line %d", cols, rows, an.cx, seed, all[matIceStick], all[matIceLine])
				}
				// The knockout: no dot of the land, snow, igloo, pool or spill touches him.
				for y := int(v.by - iceFigV1*s); y <= int(v.by-iceFigV0*s); y++ {
					for x := int(v.fx - 14*s); x <= int(v.fx+14*s); x++ {
						u, w := v.dir*(float64(x)-v.fx)/s, (v.by-float64(y))/s
						if icePartAt(u, w, 0, 0) == icePartNone {
							continue
						}
						for dy := -1; dy <= 1; dy++ {
							for dx := -1; dx <= 1; dx++ {
								if c.at(x+dx, y+dy) != inkNone && !figMat[c.matAt(x+dx, y+dy)] {
									t.Fatalf("%dx%d anchor %.0f seed %#x: material %d touches his edge at (%d, %d)", cols, rows, an.cx, seed, c.matAt(x+dx, y+dy), x+dx, y+dy)
								}
							}
						}
					}
				}
			}
		}
	}
}

// Enter's fish is seen: it rises from the hole and arcs out on the open side, away from the
// igloo and clear of him, glints, and lands on the ice beyond the hole, inside the open space.
func TestIcefishCatchOnTheOpenSide(t *testing.T) {
	for _, size := range [][2]int{{184, 44}, {150, 44}, {120, 40}} {
		cols, rows := size[0], size[1]
		for _, an := range iceAnchors(cols, rows) {
			for _, seed := range varietySeeds {
				for e := range 4 {
					pos := 300 + 97*float64(e)
					fish, glint := 0, 0
					for ac := 0.0; ac < pixelEventTicks; ac += 0.5 {
						st := ambientState{drift: 30, pos: pos, vel: 1, event: pixelEventTicks - int(ac), part: ac - math.Floor(ac), eventPos: pos, seed: seed}
						c := newDotCanvas(cols*2, rows*4)
						drawIcefishField(c, an, st)
						v := iceLayout(c, an, st)
						for y := 0; y < c.h; y++ {
							for x := 0; x < c.w; x++ {
								m := c.matAt(x, y)
								if c.at(x, y) == inkNone || (m != matIceFish && m != matIceGlint && m != matIceSplash && m != matIceTaut) {
									continue
								}
								if m == matIceSplash || m == matIceTaut { // the splash and the taut stick keep off him
									u, w := v.dir*(float64(x)-v.fx)/v.s, (v.by-float64(y))/v.s
									if p := icePartAt(u, w, 0, 0); p != icePartNone && p != icePartMitten {
										t.Fatalf("%dx%d anchor %.0f seed %#x Enter %d tick %.1f: material %d at (%d, %d) is over him", cols, rows, an.cx, seed, e, ac, m, x, y)
									}
									continue
								}
								if m == matIceGlint {
									glint++
								} else {
									fish++
								}
								fx := float64(x)
								_, _, size := v.landing(iceCatchOf(st))
								u, w := v.dir*(fx-v.fx)/v.s, (v.by-float64(y))/v.s
								if icePartAt(u, w, 0, 0.3) != icePartNone {
									t.Fatalf("%dx%d anchor %.0f seed %#x Enter %d tick %.1f: the fish at (%d, %d) is over him", cols, rows, an.cx, seed, e, ac, x, y)
								}
								if v.out(fx) < v.out(v.hx)-0.7*size || fx < v.lo-1 || fx > v.hi+1 {
									t.Fatalf("%dx%d anchor %.0f seed %#x Enter %d tick %.1f: the fish at (%d, %d) is off the open side (hole %.0f)", cols, rows, an.cx, seed, e, ac, x, y, v.hx)
								}
							}
						}
					}
					if fish < 40 || glint == 0 {
						t.Errorf("%dx%d anchor %.0f seed %#x Enter %d: fish %d glint %d dots over the catch", cols, rows, an.cx, seed, e, fish, glint)
					}
				}
			}
		}
	}
}

// The aurora is rare and slow: never in a showing's first minutes, up for a modest share of
// the time and never all of it, fading in and out over tens of seconds; at every seed one comes
// within the first couple of hours; and it's dim.
func TestIcefishAuroraIsRare(t *testing.T) {
	for _, seed := range varietySeeds {
		st := ambientState{seed: seed}
		on, total, first := 0, 0, -1.0
		prev := 0.0
		for T := 0.0; T < 400*iceAuroraSlot; T += 2 {
			env := iceAuroraEnv(st, T)
			if T < 2*iceAuroraSlot && env != 0 {
				t.Fatalf("seed %#x: the aurora shows %.0f s into a showing", seed, T)
			}
			if d := math.Abs(env - prev); d > 2*1.6/iceAuroraFade {
				t.Fatalf("seed %#x: the aurora jumps %.2f in 2 s at %.0f s", seed, d, T)
			}
			prev = env
			total++
			if env > 0 {
				on++
				if first < 0 {
					first = T
				}
			}
		}
		share := float64(on) / float64(total)
		if share < 0.08 || share > 0.4 {
			t.Errorf("seed %#x: the aurora is up %.0f%% of the time", seed, 100*share)
		}
		if first < 0 || first > 2*3600 {
			t.Errorf("seed %#x: the first aurora comes at %.0f s", seed, first)
		}
	}
	if mo := (Motion{Drift: iceAuroraDrift(0)}); mo.Trivia(SceneIcefish) != icefishAuroraNote {
		t.Errorf("the aurora's note should show while it's up, got %q", mo.Trivia(SceneIcefish))
	}
	if mo := (Motion{Drift: 60}); mo.Trivia(SceneIcefish) == icefishAuroraNote {
		t.Errorf("the aurora's note shows on a quiet night")
	}
	an := proseAnchor(184, 2, 40)
	quiet, lit := newDotCanvas(368, 176), newDotCanvas(368, 176)
	drawIcefishField(quiet, an, ambientState{drift: 30})
	drawIcefishField(lit, an, ambientState{drift: iceAuroraDrift(0)})
	n := iceCount(lit, 0, 0, 368, 176)
	if got := iceSum(n, matIceAurora, matIceAuroraMid, matIceAuroraDim); got < 150 {
		t.Errorf("the aurora at its height lit only %d dots", got)
	}
	if q := iceCount(quiet, 0, 0, 368, 176); iceSum(q, matIceAurora, matIceAuroraMid, matIceAuroraDim) != 0 {
		t.Errorf("an aurora on a quiet night")
	}
	for i, m := range lit.mat {
		if (m == matIceAurora || m == matIceAuroraMid || m == matIceAuroraDim) && lit.ink[i] > inkMid {
			t.Fatalf("the aurora is drawn too bright (ink %d)", lit.ink[i])
		}
	}
}

// Still at rest: a frame drawn twice is the same frame, and between two quiet moments (no jig,
// gust or catch) the igloo, the figure, the lantern and the hole don't change a dot.
func TestIcefishStillAtRest(t *testing.T) {
	still := map[pixelMat]bool{}
	for m := matIceIglooShade; m <= matIcePoolNear; m++ {
		still[m] = true
	}
	// (the stick and line jig; snow blows over the light on the snow and the slush)
	for _, m := range []pixelMat{matIceStick, matIceLine, matIceSpill, matIceSpillNear, matIceSpillHot, matIceSlush, matIcePool, matIcePoolNear} {
		delete(still, m)
	}
	an := proseAnchor(184, 2, 40)
	lit := func(c *dotCanvas, i int) bool { return c.ink[i] != inkNone && still[c.mat[i]] }
	for _, seed := range varietySeeds {
		quiet := func(d float64) bool {
			st := ambientState{drift: d, seed: seed}
			T := iceTime(st)
			v := iceLayout(newDotCanvas(368, 176), an, st)
			g, _, _ := v.gust(st, T, 0)
			return g == 0 && iceJig(T, st) == 0
		}
		var ds []float64
		for d := 20.0; len(ds) < 2 && d < 200; d += 1.37 {
			if quiet(d) {
				ds = append(ds, d)
			}
		}
		if len(ds) < 2 {
			t.Fatalf("seed %#x: no quiet moments", seed)
		}
		a, b, again := newDotCanvas(368, 176), newDotCanvas(368, 176), newDotCanvas(368, 176)
		drawIcefishField(a, an, ambientState{drift: ds[0], seed: seed})
		drawIcefishField(again, an, ambientState{drift: ds[0], seed: seed})
		drawIcefishField(b, an, ambientState{drift: ds[1], seed: seed})
		for i := range a.ink {
			if a.ink[i] != again.ink[i] || a.mat[i] != again.mat[i] {
				t.Fatalf("seed %#x: a frame drawn twice differs at dot %d", seed, i)
			}
			if lit(a, i) != lit(b, i) || (lit(a, i) && (a.mat[i] != b.mat[i] || a.ink[i] != b.ink[i])) {
				t.Fatalf("seed %#x: dot (%d, %d) of the still picture changed between drift %.2f and %.2f", seed, i%368, i/368, ds[0], ds[1])
			}
		}
	}
}

// The readout names the wind and counts the catches (a fish only once it's on the ice), stays
// short, and the squall's note shows with the squall.
func TestIcefishReadoutCountsCatches(t *testing.T) {
	var mo Motion
	for range 30 {
		mo.Step(SceneIcefish, true)
	}
	if r := mo.Readout(SceneIcefish, nil); r != "flurries · waiting" {
		t.Fatalf("at rest, no catch yet: %q", r)
	}
	for n := 1; n <= 3; n++ {
		mo.Send(SceneIcefish, true)
		if r := mo.Readout(SceneIcefish, nil); n == 1 && !strings.HasSuffix(r, "waiting") {
			t.Errorf("the first fish isn't caught until it lands: %q", r)
		}
		for range pixelEventTicks {
			mo.Step(SceneIcefish, true)
		}
	}
	if r := mo.Readout(SceneIcefish, nil); !strings.HasSuffix(r, " · 3 caught") {
		t.Errorf("after three catches: %q", r)
	}
	mo.Send(SceneHole, false) // an Enter while no scene shows (inactive) catches nothing
	if mo.Sends != 3 {
		t.Errorf("an inactive Enter counted: %d", mo.Sends)
	}
	mo.Reset()
	if mo.Sends != 0 {
		t.Errorf("a new showing should start the count again, got %d", mo.Sends)
	}
	for _, seed := range varietySeeds {
		for v := 0.0; v <= MaxVel; v += 0.02 {
			mo := Motion{Seed: seed, Pos: 400, Drift: 60, Vel: v, Typed: v, TypedEase: v, Sends: 1234}
			r := mo.Readout(SceneIcefish, nil)
			if len([]rune(r)) > 30 {
				t.Fatalf("readout too long: %q", r)
			}
			if got, want := mo.Trivia(SceneIcefish) == icefishSquallNote, strings.HasPrefix(r, "squall"); got != want {
				t.Errorf("seed %#x vel %.2f: squall note %v but readout %q", seed, v, got, r)
			}
		}
	}
	for _, note := range append([]string{icefishCatchNote, icefishSquallNote, icefishAuroraNote}, icefishNotes...) {
		if len([]rune(note)) > 170 || strings.Contains(note, "!") {
			t.Errorf("note too long or loud: %q", note)
		}
	}
}

// BenchmarkIcefishFrame times one 20 fps frame at 184×44 beside prose, typing, mid-catch.
func BenchmarkIcefishFrame(b *testing.B) {
	const cols, rows = 184, 44
	an := proseAnchor(cols, 2, 40)
	var mo Motion
	for i := range 200 {
		if i > 150 {
			mo.Key(false)
		}
		mo.Step(SceneIcefish, true)
	}
	mo.Send(SceneIcefish, true)
	for range 4 {
		mo.Step(SceneIcefish, true)
	}
	b.ResetTimer()
	for range b.N {
		mo.Frame(SceneIcefish, cols, rows, an, nil)
	}
}
