//go:build wasip1

// Command pixelweb is dxh's /pixel scenes as a WebAssembly module for web pages (web/pixel).
//
// Build it as a WASI reactor:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o pixel.wasm ./cmd/pixelweb
//
// The host calls _initialize once, then drives the scene clock (key / send / step, one step per
// 120 ms tick) and reads frames straight out of linear memory. Pointers stay valid until the
// next call; strings are NUL-terminated UTF-8. The only WASI calls it makes at runtime are the
// clock and random numbers, so a page needs just a few lines of shim (see pixel-core.js).
package main

import (
	"strconv"
	"strings"
	"unsafe"

	"github.com/dexianta/dxh/internal/pixel"
)

// abiVersion changes whenever an export's meaning changes.
const abiVersion = 2 // 2: frame cells grew to 4 bytes (two-byte materials)

var (
	scenes     = pixel.Scenes()
	scene      = pixel.DefaultScene
	mo         pixel.Motion
	cols, rows int
	cells      []byte
	skyLabels  []pixel.SkyLabel
	str        []byte
	palette    []byte
)

func main() {}

// cstr keeps s alive in Go memory until the next string export and returns its address.
func cstr(s string) unsafe.Pointer {
	str = append(append(str[:0], s...), 0)
	return unsafe.Pointer(&str[0])
}

//go:wasmexport abi_version
func abiVersionExport() int32 { return abiVersion }

// scene_list is every scene, one per line: "name\ttitle\thint" (hint: what typing and Enter do).
//
//go:wasmexport scene_list
func sceneList() unsafe.Pointer {
	var b strings.Builder
	for i, s := range scenes {
		if i > 0 {
			b.WriteByte('\n')
		}
		hint := strings.TrimPrefix(pixel.Toast(s), "✦ ")
		if _, rest, ok := strings.Cut(hint, " · "); ok {
			hint = rest
		}
		b.WriteString(string(s) + "\t" + pixel.Title(s) + "\t" + hint)
	}
	return cstr(b.String())
}

// start begins scene i on a cols×rows cell grid with a fresh clock.
//
//go:wasmexport start
func start(i, c, r int32) {
	mo = pixel.Motion{}
	setScene(i)
	resize(c, r)
}

// set_scene switches to scene i, keeping the clock but forgetting the old scene's sky memory.
// The collision scene runs its N-body simulation on first use (~0.25 s); call warm() earlier
// to keep that off the switch.
//
//go:wasmexport set_scene
func setScene(i int32) {
	if i < 0 || int(i) >= len(scenes) {
		i = 0
	}
	scene = scenes[i]
	mo.Reset()
}

//go:wasmexport resize
func resize(c, r int32) {
	cols, rows = max(int(c), 1), max(int(r), 1)
	cells = make([]byte, cols*rows*cellBytes)
}

//go:wasmexport warm
func warm() { pixel.Warm() }

// seed picks the small details that vary from one showing to the next (a hot spot's place, a
// dust lane's shape); call it after start. 0, the default, is the classic scene.
//
//go:wasmexport seed
func seed(s uint32) { mo.Seed = s }

// day sets the visitor's calendar day (days since 1 January 1970, local), for scenes whose
// weather changes daily; call it after start. 0, the default, is the classic day.
//
//go:wasmexport day
func day(n int32) { mo.Day = int(n) }

// key feeds the throttle for one keystroke (edit != 0: a deletion).
//
//go:wasmexport key
func key(edit int32) { mo.Key(edit != 0) }

// send is Enter: the scene's micro-event.
//
//go:wasmexport send
func send() { mo.Send(scene, true) }

// step advances one 120 ms tick.
//
//go:wasmexport step
func step() { mo.Step(scene, true) }

// moving reports whether the throttle or the Enter event is still running (an idle scene
// only drifts).
//
//go:wasmexport moving
func moving() int32 {
	if mo.Vel > 0 || mo.Event > 0 {
		return 1
	}
	return 0
}

// cellBytes is a frame cell's size: braille dot bits (glyph U+2800+bits), ink (0 none … 5
// light; 4 = accent), then the material (palette index) as two bytes, low first.
const cellBytes = 4

//go:wasmexport cell_bytes
func cellBytesExport() int32 { return cellBytes }

// frame draws the current frame: cols×rows cells, row by row, cellBytes each.
//
//go:wasmexport frame
func frame() unsafe.Pointer {
	out, ls := mo.Frame(scene, cols, rows, pixel.CenteredAnchor(cols, rows), nil)
	skyLabels = ls
	for i, c := range out {
		o := i * cellBytes
		cells[o], cells[o+1], cells[o+2], cells[o+3] = c.Bits, c.Ink, uint8(c.Mat), uint8(c.Mat>>8)
	}
	return unsafe.Pointer(&cells[0])
}

// labels is the text the last frame wrote into the sky (none today), one per line:
// "col\trow\tink\tmat\ttext".
//
//go:wasmexport labels
func labels() unsafe.Pointer {
	var b strings.Builder
	for i, l := range skyLabels {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(strings.Join([]string{strconv.Itoa(l.Col), strconv.Itoa(l.Row), strconv.Itoa(int(l.Ink)), strconv.Itoa(int(l.Mat)), l.Text}, "\t"))
	}
	return cstr(b.String())
}

// status is the corner HUD: "caption\tfigure" (the figure may be empty).
//
//go:wasmexport status
func status() unsafe.Pointer {
	caption, figure := mo.Status(scene, nil)
	return cstr(caption + "\t" + figure)
}

// palette is the colour table: inks 0–5, then every material, 4 bytes each — [set, r, g, b].
// A cell takes its material's colour if set, else its ink's grey, else (the hero) the page's
// accent.
//
//go:wasmexport palette
func paletteExport() unsafe.Pointer {
	if palette == nil {
		for ink := 0; ink <= 5; ink++ {
			h, ok := pixel.InkHex(uint8(ink))
			palette = appendHex(palette, h, ok)
		}
		for m := 0; m < pixel.MatCount; m++ {
			h, ok := pixel.MatHex(pixel.Mat(m))
			palette = appendHex(palette, h, ok)
		}
	}
	return unsafe.Pointer(&palette[0])
}

//go:wasmexport mat_count
func matCount() int32 { return int32(pixel.MatCount) }

func appendHex(b []byte, hex string, ok bool) []byte {
	v, err := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	if !ok || err != nil || len(hex) != 7 {
		return append(b, 0, 0, 0, 0)
	}
	return append(b, 1, byte(v>>16), byte(v>>8), byte(v))
}
