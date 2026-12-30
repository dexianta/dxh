package tui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi/kitty"

	"github.com/dexianta/dxh/internal/pixel"
)

func TestDetectKittyGraphicsAndTmuxClients(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	// iTerm2 3.7.11 inside tmux -> supported + inTmux.
	c := DetectKittyGraphics(env(map[string]string{
		"TMUX":                "/tmp/tmux-501/default,123,0",
		"TERM_PROGRAM":        "tmux",
		"LC_TERMINAL":         "iTerm2",
		"LC_TERMINAL_VERSION": "3.7.11",
	}))
	if !c.Supported || !c.InTmux || c.Terminal != "iTerm2" {
		t.Fatalf("expected iTerm2 3.7.11 inside tmux supported, got %+v", c)
	}

	// Older iTerm2 3.5.9 -> Braille fallback.
	cOld := DetectKittyGraphics(env(map[string]string{
		"LC_TERMINAL":         "iTerm2",
		"LC_TERMINAL_VERSION": "3.5.9",
	}))
	if cOld.Supported {
		t.Fatalf("expected iTerm2 3.5.9 unsupported, got %+v", cOld)
	}

	// Ghostty & Kitty supported; Apple Terminal and WezTerm fall back to Braille in auto.
	if !DetectKittyGraphics(env(map[string]string{"GHOSTTY_RESOURCES_DIR": "/Applications/Ghostty.app"})).Supported {
		t.Fatalf("expected Ghostty supported")
	}
	if !DetectKittyGraphics(env(map[string]string{"KITTY_WINDOW_ID": "1"})).Supported {
		t.Fatalf("expected Kitty supported")
	}
	if DetectKittyGraphics(env(map[string]string{"TERM_PROGRAM": "Apple_Terminal"})).Supported {
		t.Fatalf("expected Apple Terminal unsupported")
	}
	if DetectKittyGraphics(env(map[string]string{"WEZTERM_PANE": "1", "TERM_PROGRAM": "WezTerm"})).Supported {
		t.Fatalf("expected WezTerm on Braille fallback in auto")
	}

	// Multi-client tmux: all supported -> HD; mixed with non-Kitty or WezTerm client -> Braille fallback.
	base := KittyCaps{InTmux: true}
	if got := ApplyTmuxClientTermTypes(base, "iTerm2 3.7.11\nxterm-ghostty\n"); !got.Supported {
		t.Fatalf("expected all-Kitty tmux clients supported, got %+v", got)
	}
	if got := ApplyTmuxClientTermTypes(base, "iTerm2 3.7.11\nxterm-256color\n"); got.Supported {
		t.Fatalf("expected mixed tmux clients to fall back to Braille, got %+v", got)
	}
	if got := ApplyTmuxClientTermTypes(base, "WezTerm\n"); got.Supported {
		t.Fatalf("expected WezTerm tmux client to fall back to Braille, got %+v", got)
	}
}

func TestKittyImageRingUniqueIDs(t *testing.T) {
	ring := NewKittyImageRingWithBase(0x234500)
	seen := map[uint32]bool{}
	for i := 0; i < 64; i++ {
		id := ring.NextID()
		if id == 0 || seen[id] {
			t.Fatalf("duplicate or zero id %#x at step %d", id, i)
		}
		seen[id] = true
	}
}

func TestKittyPalettedPNGAndPlaceholderExtraction(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			if (x+y)%4 == 0 {
				continue // transparent
			}
			a := uint8(255)
			if y > 20 {
				a = uint8(40 + (x*7)%180) // >256 translucent variants to exercise gentle alpha quantization
			}
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 8), G: uint8(y * 8), B: uint8((x + y) * 4), A: a})
		}
	}

	// Paletted PNG produces valid PNG (color type 3) decodable cleanly by stdlib png.Decode.
	pngBytes, err := encodePalettedPNG(img)
	if err != nil {
		t.Fatalf("encodePalettedPNG: %v", err)
	}
	dec, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("png.Decode paletted: %v", err)
	}
	if palImg, ok := dec.(*image.Paletted); !ok {
		t.Fatalf("expected *image.Paletted PNG, got %T", dec)
	} else if len(palImg.Palette) > 256 {
		t.Fatalf("palette exceeded 256 entries: %d", len(palImg.Palette))
	}

	// Virtual paletted PNG uses f=100 + q=2 + U=1.
	raw, err := EncodeKittyVirtualImage(img, 0x123456, 4, 2, KittyFormatPalettedPNG, false)
	if err != nil {
		t.Fatalf("EncodeKittyVirtualImage paletted: %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, "\x1b_Ga=t,t=d,f=100,i=1193046,q=2,m=") {
		t.Fatalf("missing expected paletted transmit header in %q", s[:min(120, len(s))])
	}
	if !strings.Contains(s, "\x1b_Ga=p,U=1,i=1193046,c=4,r=2,q=2;\x1b\\") {
		t.Fatalf("missing expected U=1 virtual placement command")
	}

	// Tmux passthrough wraps every APC chunk individually.
	tmRaw, err := EncodeKittyVirtualImage(img, 0x123456, 4, 2, KittyFormatZlibRGBA, true)
	if err != nil {
		t.Fatalf("EncodeKittyVirtualImage zlib+tmux: %v", err)
	}
	ts := string(tmRaw)
	if !strings.Contains(ts, "\x1bPtmux;") || !strings.Contains(ts, "f=32,o=z") || !strings.Contains(ts, "a=p,U=1") {
		t.Fatalf("unexpected tmux zlib payload: %q", ts[:min(160, len(ts))])
	}

	// Placeholder cells must use raw 24-bit 38;2 SGR, measure 1 cell wide, survive mergeSGRRuns,
	// and round-trip cleanly through ExtractKittyPlaceholderID.
	cellA := KittyPlaceholderCell(0x123456, 3, 7)
	cellB := KittyPlaceholderCell(0x123456, 3, 8)
	if !strings.HasPrefix(cellA, "\x1b[38;2;18;52;86m") {
		t.Fatalf("expected raw 24-bit SGR prefix, got %q", cellA)
	}
	if !strings.ContainsRune(cellA, kitty.Placeholder) {
		t.Fatalf("missing U+10EEEE placeholder rune in %q", cellA)
	}
	if w := lipgloss.Width(cellA); w != 1 {
		t.Fatalf("expected placeholder cell width 1, got %d", w)
	}
	merged := mergeSGRRuns(cellA + cellB)
	if strings.Count(merged, "\x1b[38;2;18;52;86m") != 1 {
		t.Fatalf("expected mergeSGRRuns to merge adjacent placeholder SGR runs, got %q", merged)
	}
	if w := lipgloss.Width(merged); w != 2 {
		t.Fatalf("expected merged 2-cell width 2, got %d", w)
	}
	if got := ExtractKittyPlaceholderID([]byte("prefix " + merged + " suffix")); got != 0x123456 {
		t.Fatalf("ExtractKittyPlaceholderID = %#x, want 0x123456", got)
	}
	if got := ExtractKittyPlaceholderID([]byte("plain text without placeholders")); got != 0 {
		t.Fatalf("expected 0 for plain text, got %#x", got)
	}
}

type stubKittyStager struct {
	stagedCount int
	clearCount  int
	lastID      uint32
	lastUpload  []byte
}

func (s *stubKittyStager) StageKittyImage(id uint32, upload []byte, _ bool) {
	s.stagedCount++
	s.lastID = id
	s.lastUpload = append([]byte(nil), upload...)
}

func (s *stubKittyStager) ClearKittyImages(_ bool) {
	s.clearCount++
}

func TestPixelHDAutoSceneGatingToggleAndFocusRecovery(t *testing.T) {
	m, _ := newPixelTestModel(t)
	stager := &stubKittyStager{}
	m.SetKittyStager(stager, KittyCaps{Supported: true, InTmux: true, Terminal: "iTerm2", CellPxW: 18, CellPxH: 34, CellAspect: 34.0 / 18.0})
	m.kittyRing = NewKittyImageRingWithBase(0x405060)
	m.width, m.height = 120, 36
	m.pixelArtOff = false
	m.pixelScene = pixel.SceneHole

	// Auto mode on supported Kitty terminal enables HD for blackhole and embers...
	viewHD := m.View()
	if !strings.ContainsRune(viewHD, kitty.Placeholder) {
		t.Fatalf("expected U+10EEEE placeholders in HD blackhole View()")
	}
	if stager.stagedCount != 1 || stager.lastID != 0x405060 || !strings.Contains(string(stager.lastUpload), "a=p,U=1") {
		t.Fatalf("expected staged Kitty virtual upload for 0x405060, got count=%d id=%#x", stager.stagedCount, stager.lastID)
	}
	if gotID := ExtractKittyPlaceholderID([]byte(viewHD)); gotID != stager.lastID {
		t.Fatalf("View placeholder ID %#x != staged ID %#x", gotID, stager.lastID)
	}

	// ...while non-flagship scenes (e.g. pond) stay on Braille in auto mode until /pixel hd is explicitly requested.
	m.pixelScene = pixel.ScenePond
	if m.pixelHDActive() {
		t.Fatalf("expected pond to stay Braille in auto mode")
	}
	viewPondAuto := m.View()
	if strings.ContainsRune(viewPondAuto, kitty.Placeholder) {
		t.Fatalf("expected Braille (no placeholders) for pond in auto mode")
	}
	if stager.clearCount == 0 {
		t.Fatalf("expected ClearKittyImages when switching from HD blackhole to Braille pond")
	}

	// Back to embers (flagship HD in auto): cache hit skips upload until FocusMsg triggers re-upload.
	m.pixelScene = pixel.SceneEmbers
	prevStaged := stager.stagedCount
	_ = m.View()
	if stager.stagedCount != prevStaged+1 {
		t.Fatalf("expected embers HD upload, got stagedCount=%d", stager.stagedCount)
	}
	_ = m.View()
	if stager.stagedCount != prevStaged+1 {
		t.Fatalf("expected cached HD frame not to re-upload, got stagedCount=%d", stager.stagedCount)
	}
	m.Update(tea.FocusMsg{})
	_ = m.View()
	if stager.stagedCount != prevStaged+2 {
		t.Fatalf("expected FocusMsg to re-upload Kitty image for tmux visibility recovery, got stagedCount=%d", stager.stagedCount)
	}

	// /pixel braille disables HD and persists.
	m.setPixelCommand("braille")
	if m.pixelHDActive() {
		t.Fatalf("expected /pixel braille to disable HD mode")
	}
	if again := NewModel(m.mgr); again.pixelRenderMode != "braille" {
		t.Fatalf("expected braille mode persisted, got %q", again.pixelRenderMode)
	}

	// /pixel halfblock enables solid truecolor half-block rendering with zero Kitty uploads.
	m.setPixelCommand("halfblock")
	if !m.pixelHalfBlockActive() || m.pixelHDActive() {
		t.Fatalf("expected /pixel halfblock active and HD inactive")
	}
	if again := NewModel(m.mgr); again.pixelRenderMode != "halfblock" {
		t.Fatalf("expected halfblock mode persisted, got %q", again.pixelRenderMode)
	}
	viewHB := m.View()
	if strings.ContainsRune(viewHB, kitty.Placeholder) {
		t.Fatalf("expected no Kitty placeholders in halfblock View()")
	}
	if !strings.ContainsAny(viewHB, "▀▄█") {
		t.Fatalf("expected half-block glyphs (▀/▄/█) in halfblock View()")
	}

	// /pixel hd enables HD even for non-flagship scenes and persists.
	m.pixelScene = pixel.ScenePond
	m.setPixelCommand("hd")
	if !m.pixelHDActive() {
		t.Fatalf("expected /pixel hd to enable HD for any scene")
	}
	if again := NewModel(m.mgr); again.pixelRenderMode != "hd" {
		t.Fatalf("expected hd mode persisted, got %q", again.pixelRenderMode)
	}
}

func TestCompareMockups327x95CPUAndBytes(t *testing.T) {
	cols, rows := 327, 95
	m := &Model{width: cols}
	an := m.spaceAnchorFor(2, rows-8)

	for _, sc := range []pixel.Scene{pixel.SceneHole, pixel.SceneEmbers} {
		// 1. HalfBlock mockup (zero Kitty / GPU uploads).
		moHB := pixel.Motion{Seed: 7}
		for range 20 {
			moHB.Step(sc, true)
		}
		optHB := pixel.HDOptions{HalfBlock: true, MaxBoxCols: 160, MaxBoxRows: 70, CellPxW: 18, CellPxH: 34, CropTop: 2, CropBottom: rows - 8, HeroHex: "#D97757"}
		_ = moHB.FrameHD(sc, cols, rows, an, optHB)
		t0 := time.Now()
		var hbBytes, hbCells int
		const iters = 10
		for range iters {
			moHB.Advance(sc, true, 0.5)
			f := moHB.FrameHD(sc, cols, rows, an, optHB)
			grid := HalfBlockCells(f)
			for _, row := range grid {
				for _, cell := range row {
					if cell != "" {
						hbBytes += len(cell)
						hbCells++
					}
				}
			}
		}
		hbMs := float64(time.Since(t0).Microseconds()) / 1000 / float64(iters)

		// 2. Ultra-light Kitty mockup (<= 64x30 cells, <= 384 KB raw, paletted PNG @ 6 fps).
		moKL := pixel.Motion{Seed: 7}
		for range 20 {
			moKL.Step(sc, true)
		}
		optKL := pixel.HDOptions{ArtScale: 2, PixelScale: 1, MaxBoxCols: 64, MaxBoxRows: 30, MaxRawBytes: 384 << 10, CellPxW: 18, CellPxH: 34, CropTop: 2, CropBottom: rows - 8, HeroHex: "#D97757"}
		_ = moKL.FrameHD(sc, cols, rows, an, optKL)
		t1 := time.Now()
		var klUpload, klRaw, klCells int
		for range iters {
			moKL.Advance(sc, true, 0.5)
			f := moKL.FrameHD(sc, cols, rows, an, optKL)
			up, err := EncodeKittyVirtualImage(f.Image, 0x123456, f.BoxCols, f.BoxRows, KittyFormatPalettedPNG, true)
			if err != nil {
				t.Fatalf("kitty-lite encode: %v", err)
			}
			klUpload += len(up)
			klRaw = len(f.Image.Pix)
			for _, lit := range f.CellLit {
				if lit {
					klCells++
				}
			}
		}
		klMs := float64(time.Since(t1).Microseconds()) / 1000 / float64(iters)
		if klRaw > 384<<10 {
			t.Fatalf("kitty-lite %s exceeded 384KB raw cap: %d", sc, klRaw)
		}
		t.Logf("327x95 %-10s HALFBLOCK: %.2fms/f  %dKB text  %d cells  0KB GPU  |  KITTY-LITE: %.2fms/f  %dKB PNG  %dKB raw  %d cells",
			sc, hbMs, hbBytes/iters/1024, hbCells/iters, klMs, klUpload/iters/1024, klRaw/1024, klCells/iters)
	}
}

func TestKitty327x95PerformanceAndPalettedBudget(t *testing.T) {
	cols, rows := 327, 95
	m := &Model{width: cols}
	an := m.spaceAnchorFor(2, rows-8)
	opt := pixel.HDOptions{
		ArtScale:    2,
		PixelScale:  2,
		ExactRetina: true,
		CellPxW:     18,
		CellPxH:     34,
		CropTop:     2,
		CropBottom:  rows - 8,
		MaxRawBytes: 6 << 20,
		HeroHex:     "#D97757",
	}

	for _, sc := range []pixel.Scene{pixel.SceneHole, pixel.SceneEmbers, pixel.SceneRain, pixel.SceneSnow} {
		mo := pixel.Motion{Seed: 7}
		for range 30 {
			mo.Step(sc, true)
		}
		// Warm up reusable buffers & lens map.
		_ = mo.FrameHD(sc, cols, rows, an, opt)

		var drawDur, encDur time.Duration
		var totalUp, lastRaw int
		var f *pixel.HDFrame
		const iters = 6
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		for i := 0; i < iters; i++ {
			mo.Advance(sc, true, 0.42)
			t0 := time.Now()
			f = mo.FrameHD(sc, cols, rows, an, opt)
			drawDur += time.Since(t0)

			t0 = time.Now()
			up, err := EncodeKittyVirtualImage(f.Image, 0x123456, f.BoxCols, f.BoxRows, KittyFormatPalettedPNG, true)
			encDur += time.Since(t0)
			if err != nil {
				t.Fatalf("%s encode: %v", sc, err)
			}
			totalUp += len(up)
			lastRaw = len(f.Image.Pix)
		}
		runtime.ReadMemStats(&b)
		avgUp := totalUp / iters
		allocMB := float64(b.TotalAlloc-a.TotalAlloc) / float64(iters) / (1 << 20)
		// Estimated text row bytes (~20 KB for placeholders on 327x95) + half-weighted upload bytes.
		interval := pixelFrameInterval(20000 + avgUp/2)
		t.Logf("327x95 %-10s draw %5.1fms encode %5.1fms upload %3dKB raw %4.1fMB box %dx%d alloc %.1fMB/f -> %v",
			sc,
			float64(drawDur.Microseconds())/1000/float64(iters),
			float64(encDur.Microseconds())/1000/float64(iters),
			avgUp/1024,
			float64(lastRaw)/1e6,
			f.BoxCols, f.BoxRows,
			allocMB,
			interval.Round(time.Millisecond),
		)
		if lastRaw > opt.MaxRawBytes {
			t.Fatalf("%s raw %d exceeded MaxRawBytes %d", sc, lastRaw, opt.MaxRawBytes)
		}
		if sc == pixel.SceneHole && os.Getenv("DXH_DUMP_PALETTED") != "" {
			if rawPNG, err := encodePalettedPNG(f.Image); err == nil {
				_ = os.WriteFile(os.Getenv("DXH_DUMP_PALETTED"), rawPNG, 0o644)
			}
		}
	}
}
