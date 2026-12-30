package tui

import (
	"bytes"
	"compress/zlib"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

// KittyFormat selects how pixel frames are encoded for the Kitty graphics protocol.
type KittyFormat int

const (
	// KittyFormatPalettedPNG sends indexed 8-bit PNG (f=100, color type 3 + tRNS alpha).
	// ~2.5-3x smaller than zlib RGBA (~80-95 KB on 327x95 screens) and encodes in ~1.5 ms,
	// preserving all opaque palette ramps losslessly while gently quantizing translucent glow.
	KittyFormatPalettedPNG KittyFormat = iota
	// KittyFormatZlibRGBA sends straight 32-bit RGBA compressed with zlib.BestSpeed (f=32,o=z).
	KittyFormatZlibRGBA
	// KittyFormatPNG sends full 32-bit PNG frames (f=100).
	KittyFormatPNG
)

// KittyCaps describes whether the active terminal supports Kitty graphics + Unicode placeholders.
type KittyCaps struct {
	Supported  bool
	InTmux     bool
	Terminal   string
	CellPxW    int     // physical cell width in px from TIOCGWINSZ (e.g. 18), 0 if unknown
	CellPxH    int     // physical cell height in px from TIOCGWINSZ (e.g. 34), 0 if unknown
	CellAspect float64 // cell height / width pixel aspect ratio (default ~2.05)
}

// KittyFrameStager bridges Model.View() and the terminal output wrapper (reloadOutput).
// View() stages each rendered HD image keyed by its unique imageID; reloadOutput inspects
// each flushed Bubble Tea frame to find which imageID actually reached the screen, uploads
// only that image, drops skipped View() frames, and retires replaced IDs one flush later
// (eliminating tmux ?2026 passthrough-ordering flicker and skipped-frame races).
type KittyFrameStager interface {
	StageKittyImage(imageID uint32, upload []byte, inTmux bool)
	ClearKittyImages(inTmux bool)
}

// KittyImageRing allocates unique 24-bit Kitty image IDs per process starting from a random
// 24-bit base so parallel dxh panes/windows in the same iTerm2 tab never collide or delete
// each other's images.
type KittyImageRing struct {
	base uint32
	seq  uint32
}

const kittyIDWindow = 65536

// NewKittyImageRing creates an ID allocator starting from a random 24-bit base ID.
func NewKittyImageRing() KittyImageRing {
	return KittyImageRing{base: randomKittyBaseID()}
}

// NewKittyImageRingWithBase creates a deterministic ID allocator (for unit tests).
func NewKittyImageRingWithBase(base uint32) KittyImageRing {
	if base == 0 || base > 0xFE0000 {
		base = 0x120000
	}
	return KittyImageRing{base: base}
}

func randomKittyBaseID() uint32 {
	var b [4]byte
	if _, err := rand.Read(b[:]); err == nil {
		// Stay in [0x020000, 0xFC0000] so base + [0..65535] never overflows 24-bit RGB or hits 0.
		v := binary.BigEndian.Uint32(b[:]) % 0xFA0000
		return 0x020000 + v
	}
	return 0x123400
}

func (r *KittyImageRing) ensureInit() {
	if r.base == 0 {
		r.base = randomKittyBaseID()
	}
}

// NextID returns the next unique 24-bit image ID owned by this process.
func (r *KittyImageRing) NextID() uint32 {
	r.ensureInit()
	id := r.base + (r.seq % kittyIDWindow)
	r.seq++
	return id
}

// DetectKittyGraphics inspects environment variables to determine whether the outer
// terminal supports Kitty Graphics Protocol + Unicode Placeholders (including inside tmux).
// Note: WezTerm is intentionally left on Braille in auto mode because Unicode placeholder
// support is incomplete across WezTerm releases (users can still opt in via /pixel hd).
func DetectKittyGraphics(getenv func(string) string) KittyCaps {
	if getenv == nil {
		return KittyCaps{CellAspect: 2.05}
	}
	inTmux := getenv("TMUX") != ""
	caps := KittyCaps{InTmux: inTmux, CellAspect: 2.05}

	switch strings.TrimSpace(getenv("DXH_PIXEL_HD")) {
	case "0", "false", "off":
		return caps
	case "1", "true", "on":
		caps.Supported = true
		caps.Terminal = "forced"
		return caps
	}

	termProg := strings.ToLower(strings.TrimSpace(getenv("TERM_PROGRAM")))
	lcTerm := strings.ToLower(strings.TrimSpace(getenv("LC_TERMINAL")))
	termEnv := strings.ToLower(strings.TrimSpace(getenv("TERM")))

	switch {
	case getenv("KITTY_WINDOW_ID") != "" || strings.Contains(termEnv, "kitty"):
		caps.Supported = true
		caps.Terminal = "Kitty"
	case getenv("GHOSTTY_RESOURCES_DIR") != "" || termProg == "ghostty" || strings.Contains(termEnv, "ghostty"):
		caps.Supported = true
		caps.Terminal = "Ghostty"
	case lcTerm == "iterm2" || termProg == "iterm.app" || getenv("ITERM_SESSION_ID") != "":
		caps.Terminal = "iTerm2"
		ver := strings.TrimSpace(getenv("LC_TERMINAL_VERSION"))
		if ver == "" && termProg == "iterm.app" {
			ver = strings.TrimSpace(getenv("TERM_PROGRAM_VERSION"))
		}
		// iTerm2 3.6+ ships native Kitty graphics protocol + Unicode placeholder support.
		caps.Supported = ver == "" || semverAtLeast(ver, 3, 6)
	case getenv("WEZTERM_PANE") != "" || termProg == "wezterm":
		caps.Terminal = "WezTerm"
		caps.Supported = false
	}
	return caps
}

// ApplyTmuxClientTermTypes parses newline-separated tmux #{client_termtype} lines
// (e.g. "iTerm2 3.7.11", "xterm-ghostty", "xterm-kitty") and requires all attached clients
// to support Kitty graphics + Unicode placeholders.
func ApplyTmuxClientTermTypes(caps KittyCaps, raw string) KittyCaps {
	var lines []string
	for _, ln := range strings.Split(raw, "\n") {
		if s := strings.TrimSpace(ln); s != "" {
			lines = append(lines, s)
		}
	}
	if len(lines) == 0 {
		return caps
	}
	firstTerm := ""
	for _, client := range lines {
		name, ok := kittyTermTypeSupported(client)
		if !ok {
			caps.Supported = false
			caps.Terminal = client
			return caps
		}
		if firstTerm == "" {
			firstTerm = name
		}
	}
	caps.Supported = true
	if firstTerm != "" {
		caps.Terminal = firstTerm
	}
	return caps
}

func kittyTermTypeSupported(termType string) (string, bool) {
	low := strings.ToLower(strings.TrimSpace(termType))
	switch {
	case strings.Contains(low, "kitty"):
		return "Kitty", true
	case strings.Contains(low, "ghostty"):
		return "Ghostty", true
	case strings.Contains(low, "iterm2") || strings.Contains(low, "iterm.app"):
		fields := strings.Fields(termType)
		if len(fields) >= 2 && semverAtLeast(fields[len(fields)-1], 0, 1) {
			return "iTerm2", semverAtLeast(fields[len(fields)-1], 3, 6)
		}
		return "iTerm2", true
	}
	return termType, false
}

func semverAtLeast(v string, wantMaj, wantMin int) bool {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return false
	}
	maj, err1 := strconv.Atoi(digitsPrefix(parts[0]))
	minV, err2 := strconv.Atoi(digitsPrefix(parts[1]))
	if err1 != nil || err2 != nil {
		return false
	}
	return maj > wantMaj || (maj == wantMaj && minV >= wantMin)
}

func digitsPrefix(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i]
}

// packNRGBA packs an NRGBA colour into a uint32 key (0 == transparent).
func packNRGBA(r, g, b, a uint8) uint32 {
	if a == 0 {
		return 0
	}
	return uint32(r)<<24 | uint32(g)<<16 | uint32(b)<<8 | uint32(a)
}

func unpackNRGBA(k uint32) color.NRGBA {
	if k == 0 {
		return color.NRGBA{}
	}
	return color.NRGBA{
		R: uint8(k >> 24),
		G: uint8(k >> 16),
		B: uint8(k >> 8),
		A: uint8(k),
	}
}

func quantByte(v uint8, shift uint) uint8 {
	if shift == 0 {
		return v
	}
	q := v >> shift << shift
	return q | (q >> (8 - shift))
}

// encodePalettedPNG converts img to an indexed 8-bit PNG (color type 3 + tRNS transparency).
// Fast single-pass path keeps all opaque pixel-art colours 100% lossless while gently
// quantizing semi-transparent glow/dust pixels (4-bit RGB + 3-bit alpha); falls back to
// adaptive quantization only if >255 unique colours remain.
func encodePalettedPNG(img *image.NRGBA) ([]byte, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	pix := img.Pix
	stride := img.Stride

	// Fast single-pass build: opaque pixels exact, semi-transparent pixels gently quantized.
	pal := make(color.Palette, 1, 256)
	pal[0] = color.NRGBA{}
	idxOf := make(map[uint32]uint8, 256)
	idxOf[0] = 0
	pi := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	pPix := pi.Pix
	pStride := pi.Stride
	overflow := false

fastLoop:
	for y := 0; y < h; y++ {
		off := y * stride
		pOff := y * pStride
		for x := 0; x < w; x++ {
			i := off + x*4
			a := pix[i+3]
			if a == 0 {
				continue
			}
			r, g, b := pix[i], pix[i+1], pix[i+2]
			if a < 255 {
				r, g, b = quantByte(r, 4), quantByte(g, 4), quantByte(b, 4)
				a = quantByte(a, 5)
				if a == 0 {
					a = 32
				}
			}
			k := packNRGBA(r, g, b, a)
			idx, ok := idxOf[k]
			if !ok {
				if len(pal) >= 256 {
					overflow = true
					break fastLoop
				}
				idx = uint8(len(pal))
				pal = append(pal, color.NRGBA{R: r, G: g, B: b, A: a})
				idxOf[k] = idx
			}
			pPix[pOff+x] = idx
		}
	}

	if !overflow {
		pi.Palette = pal
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&buf, pi); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}

	// Fallback when opaque colours alone overflow 255 entries: adaptive quantization + popularity cap.
	type qMode struct{ opRGB, trRGB, trA uint }
	modes := [...]qMode{
		{3, 4, 5},
		{4, 5, 5},
		{5, 5, 5},
	}
	var counts map[uint32]int
	chosen := modes[0]
	for _, m := range modes {
		counts = make(map[uint32]int, 256)
		counts[0] = 1
		for y := 0; y < h; y++ {
			off := y * stride
			for x := 0; x < w; x++ {
				i := off + x*4
				a := pix[i+3]
				if a == 0 {
					continue
				}
				r, g, b := pix[i], pix[i+1], pix[i+2]
				if a == 255 {
					r, g, b = quantByte(r, m.opRGB), quantByte(g, m.opRGB), quantByte(b, m.opRGB)
				} else {
					r, g, b = quantByte(r, m.trRGB), quantByte(g, m.trRGB), quantByte(b, m.trRGB)
					a = quantByte(a, m.trA)
					if a == 0 {
						a = 1 << m.trA
					}
				}
				counts[packNRGBA(r, g, b, a)]++
			}
		}
		chosen = m
		if len(counts) <= 256 {
			break
		}
	}

	type kv struct {
		k uint32
		n int
	}
	entries := make([]kv, 0, len(counts))
	for k, n := range counts {
		if k == 0 {
			continue
		}
		entries = append(entries, kv{k: k, n: n})
	}
	if len(entries) > 255 {
		sort.Slice(entries, func(i, j int) bool { return entries[i].n > entries[j].n })
		entries = entries[:255]
	}

	pal = make(color.Palette, 1, len(entries)+1)
	pal[0] = color.NRGBA{}
	idxOf = make(map[uint32]uint8, len(entries)+1)
	idxOf[0] = 0
	for _, e := range entries {
		idxOf[e.k] = uint8(len(pal))
		pal = append(pal, unpackNRGBA(e.k))
	}

	nearestIdx := func(k uint32) uint8 {
		c := unpackNRGBA(k)
		best := uint8(1)
		bestD := 1 << 30
		for piIdx := 1; piIdx < len(pal); piIdx++ {
			pc := pal[piIdx].(color.NRGBA)
			dr := int(c.R) - int(pc.R)
			dg := int(c.G) - int(pc.G)
			db := int(c.B) - int(pc.B)
			da := int(c.A) - int(pc.A)
			d := dr*dr + dg*dg + db*db + da*da*2
			if d < bestD {
				bestD = d
				best = uint8(piIdx)
			}
		}
		idxOf[k] = best
		return best
	}

	clear(pPix)
	pi.Palette = pal
	for y := 0; y < h; y++ {
		off := y * stride
		pOff := y * pStride
		for x := 0; x < w; x++ {
			i := off + x*4
			a := pix[i+3]
			if a == 0 {
				continue
			}
			r, g, b := pix[i], pix[i+1], pix[i+2]
			if a == 255 {
				r, g, b = quantByte(r, chosen.opRGB), quantByte(g, chosen.opRGB), quantByte(b, chosen.opRGB)
			} else {
				r, g, b = quantByte(r, chosen.trRGB), quantByte(g, chosen.trRGB), quantByte(b, chosen.trRGB)
				a = quantByte(a, chosen.trA)
				if a == 0 {
					a = 1 << chosen.trA
				}
			}
			k := packNRGBA(r, g, b, a)
			idx, ok := idxOf[k]
			if !ok {
				idx = nearestIdx(k)
			}
			pPix[pOff+x] = idx
		}
	}

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, pi); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// encodeImagePayload compresses img as paletted PNG (default), zlib RGBA, or 32-bit PNG,
// returning the compressed payload and the Kitty format/dimension control options.
func encodeImagePayload(img *image.NRGBA, format KittyFormat) ([]byte, string, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	switch format {
	case KittyFormatPalettedPNG:
		raw, err := encodePalettedPNG(img)
		if err != nil {
			return nil, "", err
		}
		return raw, "f=100", nil
	case KittyFormatPNG:
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&buf, img); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), "f=100", nil
	default:
		var buf bytes.Buffer
		zw, err := zlib.NewWriterLevel(&buf, zlib.BestSpeed)
		if err != nil {
			return nil, "", err
		}
		rowBytes := w * 4
		if img.Stride == rowBytes {
			if _, err := zw.Write(img.Pix[:h*rowBytes]); err != nil {
				_ = zw.Close()
				return nil, "", err
			}
		} else {
			for y := 0; y < h; y++ {
				off := y * img.Stride
				if _, err := zw.Write(img.Pix[off : off+rowBytes]); err != nil {
					_ = zw.Close()
					return nil, "", err
				}
			}
		}
		if err := zw.Close(); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), fmt.Sprintf("f=32,o=z,s=%d,v=%d", w, h), nil
	}
}

func emitAPC(dst *bytes.Buffer, body string, inTmux bool) {
	seq := "\x1b_G" + body + "\x1b\\"
	if inTmux {
		dst.WriteString(ansi.TmuxPassthrough(seq))
		return
	}
	dst.WriteString(seq)
}

// EncodeKittyVirtualImage encodes img as a chunked Kitty graphics transmission (a=t)
// followed by a virtual placement (a=p,U=1,c=cols,r=rows) for Unicode placeholder cells.
// Each chunk is <= 4096 base64 bytes and individually wrapped in tmux DCS passthrough
// when inTmux is true. All commands set q=2 so the terminal never emits replies onto stdin.
func EncodeKittyVirtualImage(img *image.NRGBA, imageID uint32, cols, rows int, format KittyFormat, inTmux bool) ([]byte, error) {
	if img == nil || cols <= 0 || rows <= 0 || imageID == 0 {
		return nil, nil
	}
	raw, fmtOpts, err := encodeImagePayload(img, format)
	if err != nil {
		return nil, err
	}
	b64Len := base64.StdEncoding.EncodedLen(len(raw))
	b64 := make([]byte, b64Len)
	base64.StdEncoding.Encode(b64, raw)

	var out bytes.Buffer
	out.Grow(b64Len + (b64Len/kitty.MaxChunkSize+3)*64)

	const chunkSz = kitty.MaxChunkSize
	first := true
	for off := 0; off < len(b64); off += chunkSz {
		end := min(off+chunkSz, len(b64))
		more := 0
		if end < len(b64) {
			more = 1
		}
		var header string
		if first {
			header = fmt.Sprintf("a=t,t=d,%s,i=%d,q=2,m=%d;", fmtOpts, imageID, more)
			first = false
		} else {
			header = fmt.Sprintf("q=2,m=%d;", more)
		}
		emitAPC(&out, header+string(b64[off:end]), inTmux)
	}
	emitAPC(&out, fmt.Sprintf("a=p,U=1,i=%d,c=%d,r=%d,q=2;", imageID, cols, rows), inTmux)
	return out.Bytes(), nil
}

// EncodeKittyDirectImage encodes img for direct cursor-positioned Kitty rendering (a=T,C=1,z=-1).
func EncodeKittyDirectImage(img *image.NRGBA, imageID uint32, row, col, cols, rows int, format KittyFormat, inTmux bool) ([]byte, error) {
	if img == nil || cols <= 0 || rows <= 0 || imageID == 0 {
		return nil, nil
	}
	raw, fmtOpts, err := encodeImagePayload(img, format)
	if err != nil {
		return nil, err
	}
	b64 := make([]byte, base64.StdEncoding.EncodedLen(len(raw)))
	base64.StdEncoding.Encode(b64, raw)

	var out bytes.Buffer
	out.Grow(len(b64) + 256)
	fmt.Fprintf(&out, "\x1b[%d;%dH", row+1, col+1)
	const chunkSz = kitty.MaxChunkSize
	first := true
	for off := 0; off < len(b64); off += chunkSz {
		end := min(off+chunkSz, len(b64))
		more := 0
		if end < len(b64) {
			more = 1
		}
		var header string
		if first {
			header = fmt.Sprintf("a=T,t=d,%s,i=%d,c=%d,r=%d,C=1,z=-1,q=2,m=%d;", fmtOpts, imageID, cols, rows, more)
			first = false
		} else {
			header = fmt.Sprintf("q=2,m=%d;", more)
		}
		emitAPC(&out, header+string(b64[off:end]), inTmux)
	}
	return out.Bytes(), nil
}

// EncodeITerm2Inline encodes img using iTerm2's native OSC 1337 inline image protocol.
func EncodeITerm2Inline(img *image.NRGBA, row, col, cols, rows int, inTmux bool) ([]byte, error) {
	if img == nil || cols <= 0 || rows <= 0 {
		return nil, nil
	}
	raw, _, err := encodeImagePayload(img, KittyFormatPalettedPNG)
	if err != nil {
		return nil, err
	}
	b64 := base64.StdEncoding.EncodeToString(raw)
	osc := fmt.Sprintf("\x1b]1337;File=inline=1;size=%d;width=%d;height=%d;preserveAspectRatio=0:%s\x07", len(raw), cols, rows, b64)
	if inTmux {
		osc = ansi.TmuxPassthrough(osc)
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "\x1b[%d;%dH%s", row+1, col+1, osc)
	return out.Bytes(), nil
}

// EncodeKittyDelete frees both placements and stored image data for imageID (a=d,d=I,i=id,q=2).
func EncodeKittyDelete(imageID uint32, inTmux bool) []byte {
	if imageID == 0 {
		return nil
	}
	var out bytes.Buffer
	emitAPC(&out, fmt.Sprintf("a=d,d=I,i=%d,q=2", imageID), inTmux)
	return out.Bytes()
}

// KittyPlaceholderSGR returns the exact raw 24-bit foreground SGR sequence encoding a
// 24-bit Kitty imageID (never passed through lipgloss so it can never be rounded to 256 colours).
func KittyPlaceholderSGR(imageID uint32) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", (imageID>>16)&0xFF, (imageID>>8)&0xFF, imageID&0xFF)
}

// KittyPlaceholderGlyph returns U+10EEEE + explicit row and column diacritics (no SGR wrapper).
func KittyPlaceholderGlyph(boxRow, boxCol int) string {
	var b strings.Builder
	b.Grow(12)
	b.WriteRune(kitty.Placeholder)
	b.WriteRune(kitty.Diacritic(boxRow))
	b.WriteRune(kitty.Diacritic(boxCol))
	return b.String()
}

// KittyPlaceholderCell formats a single 1-cell Kitty Unicode placeholder glyph for
// tile (boxRow, boxCol) of virtual placement imageID using raw 24-bit SGR.
func KittyPlaceholderCell(imageID uint32, boxRow, boxCol int) string {
	fg := KittyPlaceholderSGR(imageID)
	var b strings.Builder
	b.Grow(len(fg) + 16)
	b.WriteString(fg)
	b.WriteRune(kitty.Placeholder)
	b.WriteRune(kitty.Diacritic(boxRow))
	b.WriteRune(kitty.Diacritic(boxCol))
	b.WriteString("\x1b[0m")
	return b.String()
}

var kittyPlaceholderUTF8 = []byte(string(kitty.Placeholder))

// ExtractKittyPlaceholderID scans an outgoing terminal frame for a raw 24-bit foreground
// SGR sequence (`\x1b[38;2;R;G;Bm`) active at a `U+10EEEE` Kitty placeholder rune and returns
// the decoded 24-bit image ID (or 0 when the frame contains no Kitty placeholders).
func ExtractKittyPlaceholderID(frame []byte) uint32 {
	idx := bytes.Index(frame, kittyPlaceholderUTF8)
	if idx < 0 {
		return 0
	}
	// Walk backwards from the first U+10EEEE to find the active \x1b[38;2;R;G;Bm prefix.
	prefix := []byte("\x1b[38;2;")
	pos := bytes.LastIndex(frame[:idx], prefix)
	if pos < 0 {
		return 0
	}
	rest := frame[pos+len(prefix) : idx]
	mIdx := bytes.IndexByte(rest, 'm')
	if mIdx <= 0 || mIdx > 15 {
		return 0
	}
	parts := bytes.Split(rest[:mIdx], []byte{';'})
	if len(parts) != 3 {
		return 0
	}
	r, err1 := strconv.Atoi(string(parts[0]))
	g, err2 := strconv.Atoi(string(parts[1]))
	b, err3 := strconv.Atoi(string(parts[2]))
	if err1 != nil || err2 != nil || err3 != nil || r < 0 || r > 255 || g < 0 || g > 255 || b < 0 || b > 255 {
		return 0
	}
	return uint32(r)<<16 | uint32(g)<<8 | uint32(b)
}
