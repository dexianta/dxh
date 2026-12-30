package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/dexianta/dxh/internal/pixel"
	"github.com/dexianta/dxh/internal/tui"
)

// detectKittyCapsWithTmux enhances tui.DetectKittyGraphics by inspecting attached tmux clients
// (`tmux list-clients -F '#{client_termtype}'`) so multi-client tmux sessions only enable HD
// when every attached client supports Kitty graphics + Unicode placeholders.
func detectKittyCapsWithTmux(getenv func(string) string) tui.KittyCaps {
	caps := tui.DetectKittyGraphics(getenv)
	if !caps.InTmux || strings.TrimSpace(getenv("DXH_PIXEL_HD")) != "" {
		return caps
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", "list-clients", "-F", "#{client_termtype}").Output()
	if err != nil {
		return caps
	}
	return tui.ApplyTmuxClientTermTypes(caps, string(out))
}

func runPixelDemo(args []string, stdin *os.File, stdout *os.File) error {
	fs := flag.NewFlagSet("pixel-demo", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	modeFlag := fs.String("mode", "halfblock", "mockup mode: halfblock (zero-GPU ▀/▄), kitty-lite (compact ~10KB PNG @ 6fps), kitty-inplace (zero cell rewrites), or braille")
	fps := fs.Int("fps", 0, "target animation FPS (default: 8 for halfblock/braille, 6 for kitty-lite/kitty-inplace; max 15)")
	maxCols := fs.Int("max-cols", 64, "max diorama width in cells for kitty-lite/kitty-inplace (keeps CPU tiny)")
	maxRows := fs.Int("max-rows", 30, "max diorama height in cells for kitty-lite/kitty-inplace (keeps CPU tiny)")
	artScale := fs.Int("scale", 2, "logical art pixels per Braille dot for kitty modes (1=2x4, 2=4x8)")
	pixelScale := fs.Int("pixel-scale", 1, "integer nearest-neighbor upscale multiplier for kitty modes (1..2)")
	formatFlag := fs.String("format", "paletted", "Kitty payload format: paletted (default, compact), zlib, or png")
	mono := fs.Bool("mono", false, "monochrome atmospheric greys with accent")
	light := fs.Bool("light", false, "light terminal theme palette")
	forceCat := fs.Bool("cat", false, "show the 3D firelit cat immediately in embers")
	dumpPath := fs.String("dump", "", "render one headless PNG snapshot to this path and exit")
	dumpCols := fs.Int("cols", 140, "terminal columns for --dump")
	dumpRows := fs.Int("rows", 44, "terminal rows for --dump")
	dumpTicks := fs.Int("ticks", 24, "ticks to advance before --dump")
	dumpEvent := fs.Bool("event", false, "trigger Enter micro-event before --dump")
	dumpBG := fs.String("bg", "#0d1117", "background hex composited under alpha for --dump (empty = transparent)")

	// Allow positional scene name either before or after flags (e.g. `dxh pixel-demo embers --cat`).
	var sceneArg string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flagArgs = append(flagArgs, a)
			if !strings.Contains(a, "=") && i+1 < len(args) {
				name := strings.TrimLeft(a, "-")
				if fl := fs.Lookup(name); fl != nil {
					if bf, ok := fl.Value.(interface{ IsBoolFlag() bool }); !ok || !bf.IsBoolFlag() {
						i++
						flagArgs = append(flagArgs, args[i])
					}
				}
			}
		} else if sceneArg == "" {
			sceneArg = a
		} else {
			flagArgs = append(flagArgs, a)
		}
	}
	if err := fs.Parse(flagArgs); err != nil {
		return err
	}

	scene := pixel.SceneHole
	if sceneArg != "" {
		scene = pixel.Parse(sceneArg)
	} else if fs.NArg() > 0 {
		scene = pixel.Parse(fs.Arg(0))
	}

	mode := normalizeDemoMode(*modeFlag)

	if *dumpPath != "" {
		return dumpPixelDemoPNG(scene, mode, *dumpPath, *dumpCols, *dumpRows, *dumpTicks, *dumpEvent, *dumpBG, pixel.HDOptions{
			ArtScale:    *artScale,
			PixelScale:  *pixelScale,
			HalfBlock:   mode == "halfblock",
			MaxBoxCols:  *maxCols,
			MaxBoxRows:  *maxRows,
			MaxRawBytes: 512 << 10,
			CellPxW:     18,
			CellPxH:     34,
			Mono:        *mono,
			LightTheme:  *light,
			HeroHex:     "#58A6FF",
			ForceCat:    *forceCat,
		})
	}

	if !term.IsTerminal(stdout.Fd()) || !term.IsTerminal(stdin.Fd()) {
		return fmt.Errorf("pixel-demo requires an interactive TTY (or pass --dump out.png)")
	}

	oldState, err := term.MakeRaw(stdin.Fd())
	if err != nil {
		return fmt.Errorf("enable raw mode: %w", err)
	}
	defer func() { _ = term.Restore(stdin.Fd(), oldState) }()

	caps := detectKittyCapsWithTmux(os.Getenv)
	caps.CellPxW, caps.CellPxH = tui.QueryTerminalCellSize(stdout)
	caps.CellAspect = tui.QueryTerminalCellAspect(stdout)

	format := tui.KittyFormatPalettedPNG
	switch strings.ToLower(strings.TrimSpace(*formatFlag)) {
	case "zlib":
		format = tui.KittyFormatZlibRGBA
	case "png":
		format = tui.KittyFormatPNG
	}

	ring := tui.NewKittyImageRing()
	var onScreenID, retireID uint32
	var inplaceID uint32
	var inplacePainted bool
	var inplaceMinCol, inplaceMinRow, inplaceBoxCols, inplaceBoxRows int
	var prevTextRows []string
	var prevCols, prevRows int

	deleteOwned := func() []byte {
		var b bytes.Buffer
		if retireID != 0 {
			b.Write(tui.EncodeKittyDelete(retireID, caps.InTmux))
			retireID = 0
		}
		if onScreenID != 0 {
			b.Write(tui.EncodeKittyDelete(onScreenID, caps.InTmux))
			onScreenID = 0
		}
		if inplaceID != 0 {
			b.Write(tui.EncodeKittyDelete(inplaceID, caps.InTmux))
			inplaceID = 0
		}
		inplacePainted = false
		return b.Bytes()
	}

	// Enter alt-screen, hide cursor, disable auto-wrap.
	_, _ = io.WriteString(stdout, seqEnterAltScreen+"\x1b[?25l"+seqWrapOff+seqEraseScreen+seqCursorHome)
	defer func() {
		var clean bytes.Buffer
		clean.Write(deleteOwned())
		clean.WriteString(seqWrapOn + seqShowCursor + seqExitAltScreen)
		_, _ = stdout.Write(clean.Bytes())
	}()

	keyCh := make(chan byte, 32)
	go func() {
		var b [1]byte
		for {
			n, rerr := stdin.Read(b[:])
			if rerr != nil || n == 0 {
				close(keyCh)
				return
			}
			keyCh <- b[0]
		}
	}()

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	fpsForMode := func(m string) int {
		if *fps > 0 {
			return min(max(*fps, 1), 15)
		}
		if m == "kitty-lite" || m == "kitty-inplace" {
			return 6
		}
		return 8
	}

	ticker := time.NewTicker(time.Second / time.Duration(fpsForMode(mode)))
	defer ticker.Stop()
	resetTicker := func() {
		ticker.Reset(time.Second / time.Duration(fpsForMode(mode)))
	}

	var mo pixel.Motion
	mo.Seed = uint32(time.Now().UnixNano())
	if mo.Seed == 0 {
		mo.Seed = 1
	}
	mo.Day = pixel.DayNumber(time.Now())
	for range 8 {
		mo.Step(scene, true)
	}

	curArtScale := min(max(*artScale, 1), 2)
	curPixelScale := min(max(*pixelScale, 1), 2)
	curMono := *mono
	curCat := *forceCat
	lastAdvance := time.Now()
	lastRenderAt := time.Time{}
	lastOutKB := 0.0
	lastRawKB := 0.0
	lastRenderMs := 0.0
	lastCells := 0

	render := func(forceFull bool) {
		cols, rows, err := term.GetSize(stdout.Fd())
		if err != nil || cols < 20 || rows < 6 {
			cols, rows = 100, 30
		}
		if cols != prevCols || rows != prevRows {
			forceFull = true
			prevCols, prevRows = cols, rows
			prevTextRows = nil
			inplacePainted = false
		}
		caps.CellPxW, caps.CellPxH = tui.QueryTerminalCellSize(stdout)
		caps.CellAspect = tui.QueryTerminalCellAspect(stdout)
		sceneRows := rows - 1
		an := pixel.CenteredAnchor(cols, sceneRows)

		t0 := time.Now()
		var out bytes.Buffer
		lastRawKB = 0
		lastCells = 0

		switch mode {
		case "halfblock":
			if del := deleteOwned(); len(del) > 0 {
				out.Write(del)
			}
			// Native 1×2 square pixels per cell — zero Kitty graphics, zero GPU uploads!
			// Cap to a pleasing generous frame (max 160x70 cells) so even on 327x95 it stays ultra-light.
			hb := mo.FrameHD(scene, cols, sceneRows, an, pixel.HDOptions{
				HalfBlock:  true,
				MaxBoxCols: min(cols, 160),
				MaxBoxRows: min(sceneRows, 70),
				CellPxW:    caps.CellPxW,
				CellPxH:    caps.CellPxH,
				CellAspect: caps.CellAspect,
				CropTop:    0,
				CropBottom: sceneRows - 1,
				Mono:       curMono,
				LightTheme: *light,
				HeroHex:    "#58A6FF",
				ForceCat:   curCat,
			})
			cells := tui.HalfBlockCells(hb)
			out.WriteString(seqSyncStart)
			if forceFull || len(prevTextRows) != sceneRows {
				out.WriteString(seqEraseScreen)
				prevTextRows = make([]string, sceneRows)
			}
			for r := 0; r < sceneRows; r++ {
				var line strings.Builder
				pending := 0
				for c := 0; c < cols; c++ {
					g := cells[r][c]
					if g == "" {
						pending++
						continue
					}
					if pending > 0 {
						line.WriteString(strings.Repeat(" ", pending))
						pending = 0
					}
					line.WriteString(g)
					lastCells++
				}
				rowStr := line.String()
				if forceFull || prevTextRows[r] != rowStr {
					fmt.Fprintf(&out, "\x1b[%d;1H\x1b[2K%s", r+1, rowStr)
					prevTextRows[r] = rowStr
				}
			}
			lastOutKB = float64(out.Len()) / 1024.0

		case "braille":
			if del := deleteOwned(); len(del) > 0 {
				out.Write(del)
			}
			cells, _ := mo.Frame(scene, cols, sceneRows, an, nil)
			out.WriteString(seqSyncStart)
			if forceFull || len(prevTextRows) != sceneRows {
				out.WriteString(seqEraseScreen)
				prevTextRows = make([]string, sceneRows)
			}
			for r := 0; r < sceneRows; r++ {
				var line strings.Builder
				pending := 0
				for c := 0; c < cols; c++ {
					cell := cells[r*cols+c]
					if cell.Bits == 0 {
						pending++
						continue
					}
					if pending > 0 {
						line.WriteString(strings.Repeat(" ", pending))
						pending = 0
					}
					hex := pixel.WebHex(cell.Ink, cell.Mat, "#58A6FF")
					if curMono {
						if h, ok := pixel.InkHex(cell.Ink); ok {
							hex = h
						} else {
							hex = "#58A6FF"
						}
					}
					if cr, cg, cb, ok := parseHexRGB(hex); ok {
						fmt.Fprintf(&line, "\x1b[38;2;%d;%d;%dm%c\x1b[0m", cr, cg, cb, rune(0x2800+int(cell.Bits)))
					} else {
						line.WriteRune(rune(0x2800 + int(cell.Bits)))
					}
					lastCells++
				}
				rowStr := line.String()
				if forceFull || prevTextRows[r] != rowStr {
					fmt.Fprintf(&out, "\x1b[%d;1H\x1b[2K%s", r+1, rowStr)
					prevTextRows[r] = rowStr
				}
			}
			lastOutKB = float64(out.Len()) / 1024.0

		case "kitty-inplace":
			// Fixed compact box; paint U+10EEEE grid ONCE, then overwrite same imageID in place!
			// Zero combining-diacritic cell rewrites per frame -> tests iTerm2 in-place repainting.
			if retireID != 0 || onScreenID != 0 {
				out.Write(deleteOwned())
			}
			boxW := min(cols, max(24, *maxCols))
			boxH := min(sceneRows, max(12, *maxRows))
			hd := mo.FrameHD(scene, cols, sceneRows, an, pixel.HDOptions{
				ArtScale:    curArtScale,
				PixelScale:  curPixelScale,
				MaxBoxCols:  boxW,
				MaxBoxRows:  boxH,
				MaxRawBytes: 384 << 10,
				CellPxW:     caps.CellPxW,
				CellPxH:     caps.CellPxH,
				CellAspect:  caps.CellAspect,
				CropTop:     0,
				CropBottom:  sceneRows - 1,
				Mono:        curMono,
				LightTheme:  *light,
				HeroHex:     "#58A6FF",
				ForceCat:    curCat,
			})
			if !hd.Empty() {
				lastRawKB = float64(len(hd.Image.Pix)) / 1024.0
				if inplaceID == 0 {
					inplaceID = ring.NextID()
				}
				boxChanged := !inplacePainted || forceFull ||
					hd.MinCol != inplaceMinCol || hd.MinRow != inplaceMinRow ||
					hd.BoxCols != inplaceBoxCols || hd.BoxRows != inplaceBoxRows
				up, _ := tui.EncodeKittyVirtualImage(hd.Image, inplaceID, hd.BoxCols, hd.BoxRows, format, caps.InTmux)
				out.Write(up)
				out.WriteString(seqSyncStart)
				if boxChanged {
					// Repaint placeholder grid ONLY when geometry changed (once at startup/resize).
					out.WriteString(seqEraseScreen)
					fgSGR := tui.KittyPlaceholderSGR(inplaceID)
					for br := 0; br < hd.BoxRows; br++ {
						fmt.Fprintf(&out, "\x1b[%d;%dH%s", hd.MinRow+br+1, hd.MinCol+1, fgSGR)
						for bc := 0; bc < hd.BoxCols; bc++ {
							out.WriteString(tui.KittyPlaceholderGlyph(br, bc))
						}
						out.WriteString("\x1b[0m")
					}
					inplaceMinCol, inplaceMinRow = hd.MinCol, hd.MinRow
					inplaceBoxCols, inplaceBoxRows = hd.BoxCols, hd.BoxRows
					inplacePainted = true
					lastCells = hd.BoxCols * hd.BoxRows
				}
				lastOutKB = float64(out.Len()) / 1024.0
			} else {
				out.WriteString(seqSyncStart)
			}

		default: // "kitty-lite"
			// Ultra-light rotating-ID Kitty HD: compact <= 64x30 box, ~200 KB raw, ~10 KB PNG, 6 fps,
			// retiring replaced ID one frame late (zero flicker) and diffing only changed rows!
			if inplaceID != 0 {
				out.Write(tui.EncodeKittyDelete(inplaceID, caps.InTmux))
				inplaceID = 0
				inplacePainted = false
			}
			boxW := min(cols, max(24, *maxCols))
			boxH := min(sceneRows, max(12, *maxRows))
			hd := mo.FrameHD(scene, cols, sceneRows, an, pixel.HDOptions{
				ArtScale:    curArtScale,
				PixelScale:  curPixelScale,
				MaxBoxCols:  boxW,
				MaxBoxRows:  boxH,
				MaxRawBytes: 384 << 10,
				CellPxW:     caps.CellPxW,
				CellPxH:     caps.CellPxH,
				CellAspect:  caps.CellAspect,
				CropTop:     0,
				CropBottom:  sceneRows - 1,
				Mono:        curMono,
				LightTheme:  *light,
				HeroHex:     "#58A6FF",
				ForceCat:    curCat,
			})
			nextID := ring.NextID()
			if retireID != 0 {
				out.Write(tui.EncodeKittyDelete(retireID, caps.InTmux))
				retireID = 0
			}
			if !hd.Empty() {
				lastRawKB = float64(len(hd.Image.Pix)) / 1024.0
				up, _ := tui.EncodeKittyVirtualImage(hd.Image, nextID, hd.BoxCols, hd.BoxRows, format, caps.InTmux)
				out.Write(up)
			}
			out.WriteString(seqSyncStart)
			if forceFull || len(prevTextRows) != sceneRows {
				out.WriteString(seqEraseScreen)
				prevTextRows = make([]string, sceneRows)
			}
			fgSGR := tui.KittyPlaceholderSGR(nextID)
			for r := 0; r < sceneRows; r++ {
				var line strings.Builder
				if !hd.Empty() && r >= hd.MinRow && r < hd.MinRow+hd.BoxRows {
					br := r - hd.MinRow
					pending := hd.MinCol
					inRun := false
					for bc := 0; bc < hd.BoxCols; bc++ {
						if hd.CellLit[br*hd.BoxCols+bc] {
							if pending > 0 {
								if inRun {
									line.WriteString("\x1b[0m")
									inRun = false
								}
								line.WriteString(strings.Repeat(" ", pending))
								pending = 0
							}
							if !inRun {
								line.WriteString(fgSGR)
								inRun = true
							}
							line.WriteString(tui.KittyPlaceholderGlyph(br, bc))
							lastCells++
						} else {
							pending++
						}
					}
					if inRun {
						line.WriteString("\x1b[0m")
					}
				}
				rowStr := line.String()
				if forceFull || prevTextRows[r] != rowStr {
					fmt.Fprintf(&out, "\x1b[%d;1H\x1b[2K%s", r+1, rowStr)
					prevTextRows[r] = rowStr
				}
			}
			retireID = onScreenID
			onScreenID = nextID
			lastOutKB = float64(out.Len()) / 1024.0
		}

		lastRenderMs = float64(time.Since(t0).Microseconds()) / 1000.0
		lastRenderAt = time.Now()

		caption, fig := mo.Status(scene, nil)
		if fig != "" {
			fig = " · " + fig
		}
		stats := fmt.Sprintf("%.1fms  %.0fKB out  %d cells  %dfps", lastRenderMs, lastOutKB, lastCells, fpsForMode(mode))
		if lastRawKB > 0 {
			stats = fmt.Sprintf("%.1fms  %.0fKB out  %.0fKB raw  %d cells  %dfps", lastRenderMs, lastOutKB, lastRawKB, lastCells, fpsForMode(mode))
		}
		catTag := ""
		if scene == pixel.SceneEmbers && curCat {
			catTag = " · cat"
		}
		hud := fmt.Sprintf(" ✦ %s%s │ mode=%s │ %s%s │ [m] switch mockup (halfblock/kitty-lite/kitty-inplace/braille) [Tab] scene [Enter] flare [Space] feed [c] cat [q] quit",
			caption, fig, mode, stats, catTag)
		if len(hud) > cols {
			hud = hud[:cols]
		}
		fmt.Fprintf(&out, "\x1b[%d;1H\x1b[2K\x1b[38;2;150;160;178m%s\x1b[0m", rows, hud)
		out.WriteString(seqSyncEnd)
		_, _ = stdout.Write(out.Bytes())
	}

	render(true)

	for {
		select {
		case <-sigCh:
			return nil
		case b, ok := <-keyCh:
			if !ok {
				return nil
			}
			forceFull := false
			switch b {
			case 'q', 'Q', 0x03, 0x1b:
				return nil
			case '\r', '\n':
				mo.Send(scene, true)
			case '\t', 'n', 'N':
				scene = pixel.Next(scene)
				mo.Reset()
				mo.Seed = pixel.NextSeed(mo.Seed)
				if del := deleteOwned(); len(del) > 0 {
					_, _ = stdout.Write(del)
				}
				forceFull = true
			case 'm', 'M', 'b', 'B':
				if del := deleteOwned(); len(del) > 0 {
					_, _ = stdout.Write(del)
				}
				switch mode {
				case "halfblock":
					mode = "kitty-lite"
				case "kitty-lite":
					mode = "kitty-inplace"
				case "kitty-inplace":
					mode = "braille"
				default:
					mode = "halfblock"
				}
				resetTicker()
				forceFull = true
			case 'c', 'C':
				curCat = !curCat
			case '1':
				curArtScale = 1
				forceFull = true
			case '2':
				curArtScale = 2
				forceFull = true
			case ' ':
				mo.Key(false)
			default:
				mo.Key(false)
			}
			// Rate-limit key-triggered renders so holding down a key can never spam iTerm2/tmux.
			if forceFull || time.Since(lastRenderAt) >= 80*time.Millisecond {
				render(forceFull)
			}
		case now := <-ticker.C:
			dt := now.Sub(lastAdvance)
			if dt > 250*time.Millisecond {
				dt = 250 * time.Millisecond
			}
			lastAdvance = now
			mo.Advance(scene, true, float64(dt)/float64(120*time.Millisecond))
			render(false)
		}
	}
}

func normalizeDemoMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "halfblock", "half", "blocks", "block":
		return "halfblock"
	case "kitty-lite", "kitty", "unicode", "hd":
		return "kitty-lite"
	case "kitty-inplace", "inplace":
		return "kitty-inplace"
	case "braille":
		return "braille"
	default:
		return "halfblock"
	}
}

func dumpPixelDemoPNG(scene pixel.Scene, mode, outPath string, cols, rows, ticks int, fireEvent bool, bgHex string, opt pixel.HDOptions) error {
	var mo pixel.Motion
	mo.Seed = 1
	mo.Day = pixel.DayNumber(time.Now())
	for i := 0; i < ticks; i++ {
		if fireEvent && i == max(0, ticks-8) {
			mo.Send(scene, true)
		}
		mo.Step(scene, true)
	}
	an := pixel.CenteredAnchor(cols, rows)
	if mode == "halfblock" {
		opt.HalfBlock = true
		opt.MaxBoxCols = min(cols, 160)
		opt.MaxBoxRows = min(rows, 70)
	}
	hd := mo.FrameHD(scene, cols, rows, an, opt)
	if hd.Empty() {
		return fmt.Errorf("scene %q produced an empty frame", scene)
	}
	bg := color.RGBA{R: 0x0D, G: 0x11, B: 0x17, A: 255}
	hasBG := false
	if r, g, b, ok := parseHexRGB(bgHex); ok {
		bg = color.RGBA{R: r, G: g, B: b, A: 255}
		hasBG = true
	}

	var outImg image.Image = hd.Image
	if mode == "halfblock" {
		// Render exact 18×34 terminal-cell mockup (each half-block pixel = 18×17 px -> scaled 9×17 for preview).
		outImg = tui.HalfBlockRenderImage(hd, bg, 9, 17)
	} else if hasBG {
		bounds := hd.Image.Bounds()
		flat := image.NewRGBA(bounds)
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				src := hd.Image.NRGBAAt(x, y)
				if src.A == 0 {
					flat.SetRGBA(x, y, bg)
					continue
				}
				if src.A == 255 {
					flat.SetRGBA(x, y, color.RGBA{R: src.R, G: src.G, B: src.B, A: 255})
					continue
				}
				sa := float64(src.A) / 255.0
				flat.SetRGBA(x, y, color.RGBA{
					R: uint8(float64(src.R)*sa + float64(bg.R)*(1-sa) + 0.5),
					G: uint8(float64(src.G)*sa + float64(bg.G)*(1-sa) + 0.5),
					B: uint8(float64(src.B)*sa + float64(bg.B)*(1-sa) + 0.5),
					A: 255,
				})
			}
		}
		outImg = flat
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := png.Encode(f, outImg); err != nil {
		return err
	}
	b := outImg.Bounds()
	fmt.Printf("wrote %s (mode=%s, %dx%d px, %dx%d cells, raw=%.0fKB, scene=%s)\n",
		outPath, mode, b.Dx(), b.Dy(), hd.BoxCols, hd.BoxRows, float64(len(hd.Image.Pix))/1024.0, scene)
	return nil
}

func parseHexRGB(hex string) (r, g, b uint8, ok bool) {
	hex = strings.TrimSpace(hex)
	if len(hex) != 7 || hex[0] != '#' {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return uint8(v >> 16), uint8(v >> 8), uint8(v), true
}
