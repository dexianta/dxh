package main

import (
	"bytes"
	"flag"
	"fmt"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/dexianta/dxh/internal/pixel"
	"github.com/dexianta/dxh/internal/tui"
)

func runPixelDemo(args []string, stdin *os.File, stdout *os.File) error {
	fs := flag.NewFlagSet("pixel-demo", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	modeFlag := fs.String("mode", "halfblock", "render mode: halfblock (truecolor blocks, for the scenes drawn in them) or braille")
	fps := fs.Int("fps", 12, "target animation FPS (1..30, default 12)")
	mono := fs.Bool("mono", false, "monochrome atmospheric greys with accent")
	light := fs.Bool("light", false, "light terminal theme palette")
	forceCat := fs.Bool("cat", false, "show the firelit cat immediately in embers")
	beside := fs.Bool("beside", false, "place the scene as the chat does: beside the prose, under the floating cards")
	dumpPath := fs.String("dump", "", "render one headless PNG preview to this path and exit")
	dumpCols := fs.Int("cols", 140, "terminal columns for --dump")
	dumpRows := fs.Int("rows", 44, "terminal rows for --dump")
	dumpTicks := fs.Int("ticks", 24, "ticks to advance before --dump")
	dumpEvent := fs.Bool("event", false, "trigger Enter micro-event before --dump")
	dumpBG := fs.String("bg", "", "background hex composited under alpha for --dump (default #0d1117, or #f6f8fa with --light)")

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
		return dumpPixelDemoPNG(scene, *dumpPath, *dumpCols, *dumpRows, *dumpTicks, *dumpEvent, *dumpBG, pixel.HDOptions{
			HalfBlock:  true,
			Mono:       *mono,
			LightTheme: *light,
			HeroHex:    "#58A6FF",
			ForceCat:   *forceCat,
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

	// Enter alt-screen, hide cursor, disable auto-wrap.
	_, _ = io.WriteString(stdout, seqEnterAltScreen+"\x1b[?25l"+seqWrapOff+seqEraseScreen+seqCursorHome)
	defer func() {
		_, _ = io.WriteString(stdout, seqWrapOn+seqShowCursor+seqExitAltScreen)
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

	targetFPS := min(max(*fps, 1), 30)
	ticker := time.NewTicker(time.Second / time.Duration(targetFPS))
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

	curMono := *mono
	curLight := *light
	curCat := *forceCat
	paused := false
	lastAdvance := time.Now()
	lastRenderAt := time.Time{}
	lastOutKB := 0.0
	lastRenderMs := 0.0
	lastCells := 0
	var prevTextRows []string
	var prevCols, prevRows int

	renderFrame := func() {
		t0 := time.Now()
		cols, rows, err := term.GetSize(stdout.Fd())
		if err != nil || cols < 40 || rows < 12 {
			cols, rows = 100, 32
		}
		cropTop := 1
		cropBottom := rows - 3
		if cropBottom <= cropTop+4 {
			cropBottom = rows - 1
		}
		an := demoAnchor(cols, rows, cropTop, cropBottom)
		if *beside && cols >= 184 {
			an = demoBeside(cols, cropTop, cropBottom)
		}

		var out bytes.Buffer
		out.WriteString("\x1b[?2026h") // synchronized update

		if cols != prevCols || rows != prevRows {
			out.WriteString(seqEraseScreen)
			prevTextRows = nil
			prevCols, prevRows = cols, rows
		}

		// Header line (row 1).
		status := "▶"
		if paused {
			status = "❚❚"
		}
		header := truncateRunes(fmt.Sprintf(" ✦ dxh pixel-demo · %s · mode=%s (%dfps) · %.1fms %.1fKB (%d cells) %s",
			pixel.Title(scene), mode, targetFPS, lastRenderMs, lastOutKB, lastCells, status), cols)
		out.WriteString(fmt.Sprintf("\x1b[1;1H\x1b[0;38;5;252m%s\x1b[0m\x1b[K", header))

		var grid [][]string
		fine := tui.FineBlocks(rows)
		if mode == "halfblock" && pixel.BestLookOn(scene, fine) != pixel.LookBraille { // as in the chat
			f := mo.FrameHD(scene, cols, rows, an, pixel.HDOptions{
				HalfBlock:  true,
				Fine:       fine,
				CropTop:    cropTop,
				CropBottom: cropBottom,
				Mono:       curMono,
				LightTheme: curLight,
				HeroHex:    "#58A6FF",
				ForceCat:   curCat,
			})
			grid = tui.BlockCells(f, curLight)
		} else {
			grid = demoBrailleCells(&mo, scene, cols, rows, an, curMono)
		}

		if *beside && cols >= 184 {
			demoCards(grid, cols)
		}
		curTextRows := make([]string, rows)
		lit := 0
		for r := cropTop; r <= cropBottom && r < len(grid); r++ {
			row := grid[r]
			var rb strings.Builder
			spaces := 0
			for c := 0; c < cols && c < len(row); c++ {
				if row[c] == "" {
					spaces++
					continue
				}
				if spaces > 0 {
					rb.WriteString(strings.Repeat(" ", spaces))
					spaces = 0
				}
				rb.WriteString(row[c])
				lit++
			}
			curTextRows[r] = rb.String()
		}
		for r := cropTop; r <= cropBottom; r++ {
			if len(prevTextRows) == rows && prevTextRows[r] == curTextRows[r] {
				continue
			}
			out.WriteString(fmt.Sprintf("\x1b[%d;1H\x1b[0m", r+1))
			out.WriteString(curTextRows[r])
			out.WriteString("\x1b[0m\x1b[K")
		}
		prevTextRows = curTextRows
		lastCells = lit

		// Footer help line.
		footer := truncateRunes(" [m] halfblock/braille · [s] next scene · [Space] feed · [Enter] flourish · [p] pause · [c] cat · [o] mono · [q] quit", cols)
		out.WriteString(fmt.Sprintf("\x1b[%d;1H\x1b[0;38;5;244m%s\x1b[0m\x1b[K", rows, footer))
		out.WriteString("\x1b[?2026l")

		payload := out.Bytes()
		lastOutKB = float64(len(payload)) / 1024.0
		lastRenderMs = float64(time.Since(t0).Microseconds()) / 1000.0
		lastRenderAt = time.Now()
		_, _ = stdout.Write(payload)
	}

	renderFrame()

	for {
		select {
		case <-sigCh:
			return nil
		case now := <-ticker.C:
			if !paused {
				gap := min(max(now.Sub(lastAdvance), 0), 250*time.Millisecond)
				lastAdvance = now
				mo.Advance(scene, true, float64(gap)/float64(120*time.Millisecond))
				renderFrame()
			} else {
				lastAdvance = now
			}
		case k, ok := <-keyCh:
			if !ok {
				return nil
			}
			switch k {
			case 'q', 'Q', 0x03, 0x1b:
				return nil
			case ' ':
				mo.Key(false)
			case '\r', '\n':
				mo.Send(scene, true)
			case 'p', 'P':
				paused = !paused
				lastAdvance = time.Now()
			case 'n', 'N':
				mo.Step(scene, true)
			case 's', 'S', '\t':
				scene = pixel.Next(scene)
				mo.Reset()
				mo.Seed = pixel.NextSeed(mo.Seed)
				prevTextRows = nil
			case 'm', 'M':
				if mode == "halfblock" {
					mode = "braille"
				} else {
					mode = "halfblock"
				}
				prevTextRows = nil
			case 'o', 'O':
				curMono = !curMono
				prevTextRows = nil
			case 'c', 'C':
				curCat = !curCat
				prevTextRows = nil
			}
			if time.Since(lastRenderAt) >= 40*time.Millisecond {
				renderFrame()
			}
		}
	}
}

func normalizeDemoMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "braille", "dots", "classic":
		return "braille"
	default:
		return "halfblock"
	}
}

func demoAnchor(cols, rows, cropTop, cropBottom int) pixel.Anchor {
	cx := float64(cols) / 2.0
	cy := float64(cropTop+cropBottom) / 2.0
	r := float64(cols) * 0.85
	if r > 140 {
		r = 140
	}
	return pixel.NewAnchor(
		cx*2, cy*4+2, r,
		float64(cropTop)*4, float64(cropBottom+1)*4,
		float64(cropTop)*4, float64(cropBottom+1)*4,
	)
}

// demoBeside is the anchor of a scene beside the prose in the chat of a wide window.
func demoBeside(cols, cropTop, cropBottom int) pixel.Anchor {
	left, right := 115.0, float64(cols-2)
	top, bottom := float64(cropTop)*4, float64(cropBottom+1)*4
	return pixel.NewAnchor(left+right+1, (top+bottom)/2, (right-left)*.95, top, bottom, top, bottom).WithCards(demoCardCols * 2)
}

const demoCardCols = 46

// demoCards outlines the cards that float over the scene there, and stands in for the prose.
func demoCards(grid [][]string, cols int) {
	put := func(x, y int, s string) {
		if y < len(grid) && x < len(grid[y]) {
			grid[y][x] = "\x1b[38;2;84;82;77m" + s + "\x1b[0m"
		}
	}
	x0 := cols - demoCardCols - 1
	for _, c := range [...]struct{ y0, y1 int }{{2, 12}, {14, 17}} {
		for y := c.y0; y <= c.y1; y++ {
			for x := x0; x < x0+demoCardCols; x++ {
				switch {
				case y == c.y0 || y == c.y1:
					put(x, y, "─")
				case x == x0 || x == x0+demoCardCols-1:
					put(x, y, "│")
				default:
					put(x, y, " ")
				}
			}
		}
	}
	for y := 3; y < len(grid)-6; y++ {
		if y%5 == 4 {
			continue
		}
		for x := range 44 + (y*37)%50 {
			put(18+x, y, "·")
		}
	}
}

func demoBrailleCells(mo *pixel.Motion, scene pixel.Scene, cols, rows int, an pixel.Anchor, mono bool) [][]string {
	frame, _ := mo.Frame(scene, cols, rows, an, nil)
	cells := make([][]string, rows)
	for r := 0; r < rows; r++ {
		cells[r] = make([]string, cols)
		for c := 0; c < cols; c++ {
			cell := frame[r*cols+c]
			if cell.Bits == 0 {
				continue
			}
			hex := "#58A6FF"
			if !mono && cell.Mat != 0 {
				if mh, ok := pixel.MatHex(cell.Mat); ok {
					hex = mh
				}
			} else if ih, ok := pixel.InkHex(cell.Ink); ok {
				hex = ih
			}
			col := parseHexRGBA(hex, color.RGBA{R: 0x58, G: 0xA6, B: 0xFF, A: 255})
			cells[r][c] = fmt.Sprintf("\x1b[38;2;%d;%d;%dm%c\x1b[0m", col.R, col.G, col.B, rune(0x2800+int(cell.Bits)))
		}
	}
	return cells
}

func dumpPixelDemoPNG(scene pixel.Scene, outPath string, cols, rows, ticks int, fireEvent bool, bgHex string, opt pixel.HDOptions) error {
	var mo pixel.Motion
	mo.Seed = 1
	mo.Day = 1
	for range max(1, ticks) {
		mo.Step(scene, true)
	}
	if fireEvent {
		mo.Send(scene, true)
		for range 4 {
			mo.Step(scene, true)
		}
	}
	an := demoAnchor(cols, rows, 0, rows-1)
	opt.HalfBlock = true
	f := mo.FrameHD(scene, cols, rows, an, opt)
	if f.Empty() {
		return fmt.Errorf("scene %q produced an empty frame", scene)
	}
	bg := parseHexRGBA(bgHex, defaultDumpBG(opt.LightTheme))
	out := tui.HalfBlockRenderImageThemed(f, bg, 12, 24, opt.LightTheme)
	fp, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer fp.Close()
	if err := png.Encode(fp, out); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "wrote %s (%dx%d px, halfblock box=%dx%d cells)\n",
		outPath, out.Rect.Dx(), out.Rect.Dy(), f.BoxCols, f.BoxRows)
	return nil
}

func defaultDumpBG(lightTheme bool) color.RGBA {
	if lightTheme {
		return color.RGBA{R: 0xf6, G: 0xf8, B: 0xfa, A: 0xff}
	}
	return color.RGBA{R: 0x0d, G: 0x11, B: 0x17, A: 0xff}
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

func parseHexRGBA(hex string, fallback color.RGBA) color.RGBA {
	hex = strings.TrimSpace(hex)
	if len(hex) != 7 || hex[0] != '#' {
		return fallback
	}
	v, err := strconv.ParseUint(hex[1:], 16, 32)
	if err != nil {
		return fallback
	}
	return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}
}
