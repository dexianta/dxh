package tui

import (
	"bytes"
	"compress/zlib"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

// KittyFormat selects how pixel frames are encoded for the Kitty graphics protocol.
type KittyFormat int

const (
	// KittyFormatZlibRGBA sends straight 32-bit RGBA compressed with zlib.BestSpeed (f=32,o=z).
	// Fast (~2ms) and compact for pixel art with large transparent regions.
	KittyFormatZlibRGBA KittyFormat = iota
	// KittyFormatPNG sends PNG-encoded frames (f=100), useful as a compatibility fallback.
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

// KittyFrameStager bridges Model.View() and the terminal writer (reloadOutput) so
// Kitty APC image uploads are flushed immediately before Bubble Tea's synchronized
// screen diff, and cleanup commands run cleanly on hide/exit.
type KittyFrameStager interface {
	StageKittyFrame(pre, post []byte)
}

// KittyImageRing manages a 3-slot ring of per-process random 24-bit Kitty image IDs.
//
// Why 3 slots + random 24-bit base:
//   - All tmux panes/windows inside one iTerm2 tab share a single Kitty image ID namespace;
//     a random 24-bit base ensures parallel dxh instances never collide or delete each other.
//   - Inside tmux, DCS passthrough is forwarded immediately while ?2026 synchronized screen
//     updates buffer the cell swap. Deleting the previous frame's ID on the same frame as the
//     swap would blank the old cells before the new cells appear (flicker). Rotating through
//     3 slots and retiring the ID from 2 frames ago guarantees the retired ID is already off-screen.
type KittyImageRing struct {
	base uint32
	slot int
	live [3]bool
}

// NewKittyImageRing creates a 3-slot image ID ring starting from a random 24-bit base ID.
func NewKittyImageRing() KittyImageRing {
	return KittyImageRing{base: randomKittyBaseID()}
}

// NewKittyImageRingWithBase creates a deterministic 3-slot ring (for unit tests).
func NewKittyImageRingWithBase(base uint32) KittyImageRing {
	if base == 0 || base > 0xFFFFF0 {
		base = 0x123400
	}
	return KittyImageRing{base: base}
}

func randomKittyBaseID() uint32 {
	var b [4]byte
	if _, err := rand.Read(b[:]); err == nil {
		// Stay in [0x020000, 0xFDFFF0]: always non-zero 24-bit RGB, avoids low 8-bit indices.
		v := binary.BigEndian.Uint32(b[:]) % 0xFBFFF0
		return 0x020000 + v
	}
	return 0x123450
}

func (r *KittyImageRing) ensureInit() {
	if r.base == 0 {
		r.base = randomKittyBaseID()
	}
}

// Next advances the ring and returns (nextID, retireID).
// retireID is the ID from 2 frames ago (guaranteed off-screen) if it was previously uploaded,
// or 0 if no retirement is needed yet.
func (r *KittyImageRing) Next() (nextID, retireID uint32) {
	r.ensureInit()
	idx := r.slot
	nextID = r.base + uint32(idx)
	// Slot (idx+1)%3 holds the image from 2 frames ago; the immediately previous frame is (idx+2)%3.
	retireIdx := (idx + 1) % 3
	if r.live[retireIdx] {
		retireID = r.base + uint32(retireIdx)
		r.live[retireIdx] = false
	}
	r.live[idx] = true
	r.slot = (idx + 1) % 3
	return nextID, retireID
}

// HasLive reports whether any slot in this ring has an uploaded image in the terminal.
func (r *KittyImageRing) HasLive() bool {
	return r.live[0] || r.live[1] || r.live[2]
}

// DeleteAll encodes targeted delete commands (a=d,d=I,i=<id>,q=2) for every live slot
// owned by this ring (never d=a/d=A) and resets live tracking.
func (r *KittyImageRing) DeleteAll(inTmux bool) []byte {
	if r.base == 0 || !r.HasLive() {
		return nil
	}
	var out bytes.Buffer
	for i := 0; i < 3; i++ {
		if r.live[i] {
			emitAPC(&out, fmt.Sprintf("a=d,d=I,i=%d,q=2", r.base+uint32(i)), inTmux)
			r.live[i] = false
		}
	}
	return out.Bytes()
}

// DetectKittyGraphics inspects environment variables to determine whether the outer
// terminal supports Kitty Graphics Protocol + Unicode Placeholders (including inside tmux).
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
		caps.Supported = true
		caps.Terminal = "WezTerm"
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
	case strings.Contains(low, "wezterm"):
		return "WezTerm", true
	case strings.Contains(low, "iterm2") || strings.Contains(low, "iterm.app"):
		// "iTerm2 3.7.11" -> verify >= 3.6 when version is present.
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

// encodeImagePayload compresses img as either zlib-deflated straight RGBA or PNG,
// returning the compressed payload and the Kitty format/dimension control options.
func encodeImagePayload(img *image.NRGBA, format KittyFormat) ([]byte, string, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	var buf bytes.Buffer
	switch format {
	case KittyFormatPNG:
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&buf, img); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), "f=100", nil
	default:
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
	// Create virtual placement (U=1) sized to cols×rows cells; displayed solely via U+10EEEE placeholders.
	emitAPC(&out, fmt.Sprintf("a=p,U=1,i=%d,c=%d,r=%d,q=2;", imageID, cols, rows), inTmux)
	return out.Bytes(), nil
}

// EncodeKittyDirectImage encodes img for direct cursor-positioned Kitty rendering (a=T,C=1,z=-1).
// Used by `dxh pixel-demo --mode direct` for side-by-side protocol testing.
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
// Used by `dxh pixel-demo --mode iterm2` for diagnostic comparison.
func EncodeITerm2Inline(img *image.NRGBA, row, col, cols, rows int, inTmux bool) ([]byte, error) {
	if img == nil || cols <= 0 || rows <= 0 {
		return nil, nil
	}
	raw, _, err := encodeImagePayload(img, KittyFormatPNG)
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
// Putting both row and column diacritics on every cell ensures Bubble Tea and tmux partial
// line repaints always map every cell to its exact image tile.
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
