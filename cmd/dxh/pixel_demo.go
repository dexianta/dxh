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
	artScale := fs.Int("scale", 2, "logical art pixels per Braille dot (1=2x4, 2=4x8, 3=6x12 per cell)")
	pixelScale := fs.Int("pixel-scale", 2, "integer nearest-neighbor upscale multiplier (1..4)")
	exactRetina := fs.Bool("retina", true, "exact 1/2-cell Retina pixels (e.g. 9x17 on 18x34 cells)")
	fullRetina := fs.Bool("full-retina", false, "1:1 native physical cell pixels (e.g. 18x34 on 18x34 cells, zero linear blur)")
	fps := fs.Int("fps", 15, "target animation FPS (1..30)")
	formatFlag := fs.String("format", "paletted", "Kitty payload format: paletted (default, compact), zlib, or png")
	modeFlag := fs.String("mode", "unicode", "graphics transport: unicode (tmux-safe), direct, iterm2, or braille")
	mono := fs.Bool("mono", false, "monochrome atmospheric greys with accent")
	light := fs.Bool("light", false, "light terminal theme palette")
	forceCat := fs.Bool("cat", false, "show the 3D firelit cat immediately in embers")
	dumpPath := fs.String("dump", "", "render one headless PNG snapshot to this path and exit")
	dumpCols := fs.Int("cols", 120, "terminal columns for --dump")
	dumpRows := fs.Int("rows", 36, "terminal rows for --dump")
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

	if *dumpPath != "" {
		return dumpPixelDemoPNG(scene, *dumpPath, *dumpCols, *dumpRows, *dumpTicks, *dumpEvent, *dumpBG, pixel.HDOptions{
			ArtScale:    *artScale,
			PixelScale:  *pixelScale,
			ExactRetina: *exactRetina,
			FullRetina:  *fullRetina,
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
	mode := strings.ToLower(strings.TrimSpace(*modeFlag))
	if mode != "unicode" && mode != "direct" && mode != "iterm2" && mode != "braille" {
		mode = "unicode"
	}

	ring := tui.NewKittyImageRing()
	var onScreenID, retireID uint32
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

	targetFPS := *fps
	if targetFPS < 1 {
		targetFPS = 1
	}
	if targetFPS > 30 {
		targetFPS = 30
	}
	frameDur := time.Second / time.Duration(targetFPS)
	ticker := time.NewTicker(frameDur)
	defer ticker.Stop()

	var mo pixel.Motion
	mo.Seed = uint32(time.Now().UnixNano())
	if mo.Seed == 0 {
		mo.Seed = 1
	}
	mo.Day = pixel.DayNumber(time.Now())
	for range 8 {
		mo.Step(scene, true)
	}

	curArtScale := *artScale
	curPixelScale := *pixelScale
	curRetina := *exactRetina
	curFullRetina := *fullRetina
	curMono := *mono
	curCat := *forceCat
	lastFrame := time.Now()
	lastKB := 0.0
	lastRenderMs := 0.0
	lastCellArtW, lastCellArtH, lastOutScale := 2*curArtScale, 4*curArtScale, curPixelScale

	render := func() {
		cols, rows, err := term.GetSize(stdout.Fd())
		if err != nil || cols < 20 || rows < 6 {
			cols, rows = 100, 30
		}
		caps.CellPxW, caps.CellPxH = tui.QueryTerminalCellSize(stdout)
		caps.CellAspect = tui.QueryTerminalCellAspect(stdout)
		sceneRows := rows - 1 // reserve bottom row for controls HUD
		an := pixel.CenteredAnchor(cols, sceneRows)

		t0 := time.Now()
		var out bytes.Buffer

		if mode == "braille" {
			if del := deleteOwned(); len(del) > 0 {
				out.Write(del)
			}
			cells, _ := mo.Frame(scene, cols, sceneRows, an, nil)
			out.WriteString(seqSyncStart + seqCursorHome)
			for r := 0; r < sceneRows; r++ {
				out.WriteString("\x1b[2K")
				for c := 0; c < cols; c++ {
					cell := cells[r*cols+c]
					if cell.Bits == 0 {
						out.WriteByte(' ')
						continue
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
						fmt.Fprintf(&out, "\x1b[38;2;%d;%d;%dm%c\x1b[0m", cr, cg, cb, rune(0x2800+int(cell.Bits)))
					} else {
						out.WriteRune(rune(0x2800 + int(cell.Bits)))
					}
				}
				out.WriteString("\r\n")
			}
			lastKB = float64(out.Len()) / 1024.0
		} else {
			maxRaw := 6 << 20
			if curFullRetina {
				maxRaw = 24 << 20 // allow 1:1 18x34 test comparison in demo
			}
			hd := mo.FrameHD(scene, cols, sceneRows, an, pixel.HDOptions{
				ArtScale:    curArtScale,
				PixelScale:  curPixelScale,
				ExactRetina: curRetina,
				FullRetina:  curFullRetina,
				CellPxW:     caps.CellPxW,
				CellPxH:     caps.CellPxH,
				CellAspect:  caps.CellAspect,
				MaxRawBytes: maxRaw,
				CropTop:     0,
				CropBottom:  sceneRows - 1,
				Mono:        curMono,
				LightTheme:  *light,
				HeroHex:     "#58A6FF",
				ForceCat:    curCat,
			})
			if !hd.Empty() {
				lastCellArtW, lastCellArtH, lastOutScale = hd.CellArtW, hd.CellArtH, hd.PixelScale
			}

			switch mode {
			case "unicode":
				nextID := ring.NextID()
				var pre []byte
				if retireID != 0 {
					pre = append(pre, tui.EncodeKittyDelete(retireID, caps.InTmux)...)
					retireID = 0
				}
				if !hd.Empty() {
					up, _ := tui.EncodeKittyVirtualImage(hd.Image, nextID, hd.BoxCols, hd.BoxRows, format, caps.InTmux)
					pre = append(pre, up...)
				}
				lastKB = float64(len(pre)) / 1024.0
				out.Write(pre)
				out.WriteString(seqSyncStart + seqCursorHome)
				fgSGR := tui.KittyPlaceholderSGR(nextID)
				for r := 0; r < sceneRows; r++ {
					out.WriteString("\x1b[2K")
					if !hd.Empty() && r >= hd.MinRow && r < hd.MinRow+hd.BoxRows {
						br := r - hd.MinRow
						if hd.MinCol > 0 {
							out.WriteString(strings.Repeat(" ", hd.MinCol))
						}
						inRun := false
						for bc := 0; bc < hd.BoxCols; bc++ {
							if hd.CellLit[br*hd.BoxCols+bc] {
								if !inRun {
									out.WriteString(fgSGR)
									inRun = true
								}
								out.WriteString(tui.KittyPlaceholderGlyph(br, bc))
							} else {
								if inRun {
									out.WriteString("\x1b[0m")
									inRun = false
								}
								out.WriteByte(' ')
							}
						}
						if inRun {
							out.WriteString("\x1b[0m")
						}
					}
					out.WriteString("\r\n")
				}
				retireID = onScreenID
				onScreenID = nextID

			case "direct":
				nextID := ring.NextID()
				var gfx []byte
				if retireID != 0 {
					gfx = append(gfx, tui.EncodeKittyDelete(retireID, caps.InTmux)...)
					retireID = 0
				}
				if !hd.Empty() {
					up, _ := tui.EncodeKittyDirectImage(hd.Image, nextID, hd.MinRow, hd.MinCol, hd.BoxCols, hd.BoxRows, format, caps.InTmux)
					gfx = append(gfx, up...)
				}
				lastKB = float64(len(gfx)) / 1024.0
				out.WriteString(seqSyncStart + seqEraseScreen)
				out.Write(gfx)
				retireID = onScreenID
				onScreenID = nextID

			case "iterm2":
				if del := deleteOwned(); len(del) > 0 {
					out.Write(del)
				}
				var gfx []byte
				if !hd.Empty() {
					gfx, _ = tui.EncodeITerm2Inline(hd.Image, hd.MinRow, hd.MinCol, hd.BoxCols, hd.BoxRows, caps.InTmux)
				}
				lastKB = float64(len(gfx)) / 1024.0
				out.WriteString(seqSyncStart + seqEraseScreen)
				out.Write(gfx)
			}
		}

		lastRenderMs = float64(time.Since(t0).Microseconds()) / 1000.0

		fmtName := "paletted"
		switch format {
		case tui.KittyFormatZlibRGBA:
			fmtName = "zlib"
		case tui.KittyFormatPNG:
			fmtName = "png"
		}
		tmuxTag := "direct"
		if caps.InTmux {
			tmuxTag = "tmux"
		}
		if caps.Terminal != "" {
			tmuxTag = caps.Terminal + "/" + tmuxTag
		}
		caption, fig := mo.Status(scene, nil)
		if fig != "" {
			fig = " · " + fig
		}
		resTag := fmt.Sprintf("%dx%d×%d", lastCellArtW, lastCellArtH, lastOutScale)
		if curFullRetina && caps.CellPxW > 0 {
			resTag = fmt.Sprintf("1:1 %dx%dpx", lastCellArtW*lastOutScale, lastCellArtH*lastOutScale)
		} else if curRetina && caps.CellPxW > 0 {
			resTag = fmt.Sprintf("half %dx%d on %dx%dpx", lastCellArtW, lastCellArtH, caps.CellPxW, caps.CellPxH)
		}
		catTag := ""
		if scene == pixel.SceneEmbers && curCat {
			catTag = " · cat"
		}
		hud := fmt.Sprintf(" ✦ %s%s │ %s (%s, %s, %s) %.1fms %.0fKB%s │ [Enter] flare [Space] feed [Tab] scene [b] hd/braille [r] res [c] cat [f] fmt [m] proto [q] quit",
			caption, fig, mode, fmtName, tmuxTag, resTag, lastRenderMs, lastKB, catTag)
		if len(hud) > cols {
			hud = hud[:cols]
		}
		fmt.Fprintf(&out, "\x1b[%d;1H\x1b[2K\x1b[38;2;150;160;178m%s\x1b[0m", rows, hud)
		out.WriteString(seqSyncEnd)
		_, _ = stdout.Write(out.Bytes())
	}

	render()

	for {
		select {
		case <-sigCh:
			return nil
		case b, ok := <-keyCh:
			if !ok {
				return nil
			}
			switch b {
			case 'q', 'Q', 0x03, 0x1b: // q, Ctrl+C, Esc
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
			case 'b', 'B':
				if mode == "braille" {
					mode = "unicode"
				} else {
					mode = "braille"
				}
			case 'r', 'R':
				// Cycle: half-cell Retina (9x17) -> 1:1 full Retina (18x34) -> retro chunky (4x8x2).
				switch {
				case curRetina && !curFullRetina:
					curRetina, curFullRetina = false, true
				case curFullRetina:
					curRetina, curFullRetina = false, false
				default:
					curRetina, curFullRetina = true, false
				}
			case 'm', 'M':
				if del := deleteOwned(); len(del) > 0 {
					_, _ = stdout.Write(del)
				}
				switch mode {
				case "unicode":
					mode = "direct"
				case "direct":
					mode = "iterm2"
				case "iterm2":
					mode = "braille"
				default:
					mode = "unicode"
				}
			case 'f', 'F':
				switch format {
				case tui.KittyFormatPalettedPNG:
					format = tui.KittyFormatZlibRGBA
				case tui.KittyFormatZlibRGBA:
					format = tui.KittyFormatPNG
				default:
					format = tui.KittyFormatPalettedPNG
				}
			case 'c', 'C':
				curCat = !curCat
			case '1':
				curRetina, curFullRetina, curArtScale = false, false, 1
			case '2':
				curRetina, curFullRetina, curArtScale = false, false, 2
			case '3':
				curRetina, curFullRetina, curArtScale = false, false, 3
			case 'p', 'P':
				curPixelScale = (curPixelScale % 3) + 1
			case ' ':
				mo.Key(false)
				mo.Key(false)
			default:
				mo.Key(false)
			}
			render()
		case now := <-ticker.C:
			dt := now.Sub(lastFrame)
			if dt > 250*time.Millisecond {
				dt = 250 * time.Millisecond
			}
			lastFrame = now
			mo.Advance(scene, true, float64(dt)/float64(120*time.Millisecond))
			render()
		}
	}
}

func dumpPixelDemoPNG(scene pixel.Scene, outPath string, cols, rows, ticks int, fireEvent bool, bgHex string, opt pixel.HDOptions) error {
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
	hd := mo.FrameHD(scene, cols, rows, an, opt)
	if hd.Empty() {
		return fmt.Errorf("scene %q produced an empty HD frame", scene)
	}
	var outImg image.Image = hd.Image
	if r, g, b, ok := parseHexRGB(bgHex); ok {
		bounds := hd.Image.Bounds()
		flat := image.NewRGBA(bounds)
		bg := color.RGBA{R: r, G: g, B: b, A: 255}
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
	fmt.Printf("wrote %s (%dx%d px, %dx%d cells, cellArt=%dx%d, nn=%dx, scene=%s)\n",
		outPath, hd.Image.Rect.Dx(), hd.Image.Rect.Dy(), hd.BoxCols, hd.BoxRows, hd.CellArtW, hd.CellArtH, hd.PixelScale, scene)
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
