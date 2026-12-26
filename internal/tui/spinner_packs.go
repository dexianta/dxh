package tui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Spinner packs are JSON files in ~/.dxh/spinners, read at startup and whenever /spinner opens:
//
//	{"name": "cyber", "description": "...", "mode": "frames", "frames": ["⣾⣽", {"left": "◜",
//	 "right": "◝", "left_color": "#00FFCC", "right_color": "#FF00AA"}]}
//	{"mode": "halfblock", "frames": [["#FF0000", "#00FF00", "#0000FF", "#101010"]]}
//
// A half-block frame is four pixels, clockwise from the top left. Only frames is required.
// "states" can replace the icons of rows that aren't at work; the others come with the mode:
//
//	"states": {"unread": "◆◆", "idle": "◇◇", "blocked": "!!", "error": "xx", "done": "ok", "paused": "=="}

const (
	spinnerPackMaxBytes = 64 << 10
	spinnerPackMaxFiles = 64
	spinnerPackNameMax  = 24
	spinnerPathHint     = "~/.dxh/spinners/*.json"
)

// spinnerDir is where packs are looked for; "" means nowhere. Tests replace it.
var spinnerDir = func() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".dxh", "spinners")
}

// readSpinnerPacks loads every usable pack in dir, in file-name order. problems says which files
// were skipped, and why.
func readSpinnerPacks(dir string) (packs []spinnerStyle, problems []string) {
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			problems = append(problems, "can't read "+spinnerPathHint)
		}
		return nil, problems
	}
	taken := map[string]bool{"reload": true, "default": true}
	for _, s := range builtinSpinners {
		taken[s.ID] = true
	}
	files := 0
	for _, e := range entries {
		if !strings.EqualFold(filepath.Ext(e.Name()), ".json") {
			continue
		}
		if files++; files > spinnerPackMaxFiles {
			problems = append(problems, fmt.Sprintf("only the first %d packs are loaded", spinnerPackMaxFiles))
			break
		}
		pack, err := readSpinnerPack(filepath.Join(dir, e.Name()))
		if err != nil {
			problems = append(problems, catalogInsightLine(e.Name(), 40)+": "+err.Error())
			continue
		}
		// A name already in use gets a number, so every pack can be chosen.
		base := pack.ID
		for n := 2; taken[pack.ID]; n++ {
			pack.ID = base + "-" + strconv.Itoa(n)
		}
		taken[pack.ID] = true
		packs = append(packs, pack)
	}
	return packs, problems
}

func readSpinnerPack(path string) (spinnerStyle, error) {
	// Checked before opening: opening a named pipe would wait for a writer.
	info, err := os.Stat(path)
	if err != nil {
		return spinnerStyle{}, errors.New("can't be read")
	}
	if !info.Mode().IsRegular() {
		return spinnerStyle{}, errors.New("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return spinnerStyle{}, errors.New("can't be read")
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, spinnerPackMaxBytes+1))
	if err != nil {
		return spinnerStyle{}, errors.New("can't be read")
	}
	if len(raw) > spinnerPackMaxBytes {
		return spinnerStyle{}, errors.New("larger than 64 KiB")
	}
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return parseSpinnerPack(raw, stem)
}

func parseSpinnerPack(raw []byte, stem string) (spinnerStyle, error) {
	var pack struct {
		Name        string            `json:"name"`
		Description string            `json:"description"`
		Mode        string            `json:"mode"`
		Frames      []json.RawMessage `json:"frames"`
		States      struct {
			Unread, Idle, Blocked, Error, Done, Paused string
		} `json:"states"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &pack); err != nil {
		return spinnerStyle{}, errors.New("not valid JSON for a spinner")
	}
	if len(pack.Frames) == 0 {
		return spinnerStyle{}, errors.New("has no frames")
	}
	var parse func(json.RawMessage) (packFrame, error)
	states := brailleStates
	switch strings.ToLower(strings.TrimSpace(pack.Mode)) {
	case "", "frames":
		parse = parseGlyphFrame
	case "halfblock":
		parse, states = parseHalfBlockFrame, pixelStates
	default:
		return spinnerStyle{}, errors.New(`mode must be "frames" or "halfblock"`)
	}
	frames := make([]packFrame, len(pack.Frames))
	visible := false
	for i, rf := range pack.Frames {
		f, err := parse(rf)
		if err != nil {
			return spinnerStyle{}, fmt.Errorf("frame %d %w", i+1, err)
		}
		frames[i] = f
		visible = visible || f.visible()
	}
	if !visible {
		return spinnerStyle{}, errors.New("every frame is blank")
	}

	for st, icon := range (stateIcons{
		spinUnread: pack.States.Unread, spinIdle: pack.States.Idle, spinBlocked: pack.States.Blocked,
		spinError: pack.States.Error, spinDone: pack.States.Done, spinPaused: pack.States.Paused,
	}) {
		if f := fitSpinGlyphs(spinGlyphs(icon)); f.visible() {
			states[st] = f.left + f.right
		}
	}

	id := spinnerSlug(pack.Name)
	if id == "" {
		id = spinnerSlug(stem)
	}
	if id == "" {
		id = "custom"
	}
	desc := catalogInsightLine(ansi.Strip(pack.Description), 120)
	if desc == "" {
		desc = "Your own spinner"
	}
	return spinnerStyle{ID: id, Desc: desc, Custom: true, states: states, frame: func(tick int, phase pixelSpinPhase) spinFrame {
		return frames[(tick+phase.position)%len(frames)].at(tick, phase)
	}}, nil
}

// spinnerSlug turns a pack's name into one that can be typed after /spinner.
func spinnerSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	slug := b.String()
	return strings.Trim(slug[:min(len(slug), spinnerPackNameMax)], "-")
}

// packFrame is a checked frame of a pack. left and right are two columns together; right is
// empty when left fills both. A nil colour takes the theme's.
type packFrame struct {
	left, right           string
	leftColor, rightColor lipgloss.TerminalColor
	pixels                *[4]lipgloss.TerminalColor
	plain                 string
}

func (f packFrame) visible() bool {
	return f.pixels != nil || strings.Trim(f.left+f.right, " \u2800") != ""
}

func (f packFrame) at(tick int, phase pixelSpinPhase) spinFrame {
	if f.pixels != nil {
		return halfBlockFrame(*f.pixels, f.plain)
	}
	out := wheelFrame(f.left, f.right, tick, phase)
	if f.leftColor != nil {
		out.cells[0].fg = f.leftColor
	}
	if f.rightColor != nil {
		out.cells[1].fg = f.rightColor
	}
	if f.right == "" {
		out.cells = out.cells[:1]
	}
	return out
}

func parseGlyphFrame(raw json.RawMessage) (packFrame, error) {
	bad := errors.New(`must be text or {"left", "right"}`)
	switch raw[0] {
	case '"':
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return packFrame{}, bad
		}
		return fitSpinGlyphs(spinGlyphs(s)), nil
	case '{':
		var obj struct {
			Left       string `json:"left"`
			Right      string `json:"right"`
			LeftColor  string `json:"left_color"`
			RightColor string `json:"right_color"`
		}
		if json.Unmarshal(raw, &obj) != nil {
			return packFrame{}, bad
		}
		// Each side gives its first glyph; a missing one is a space, so the other keeps its place.
		var pair []string
		for _, side := range []string{obj.Left, obj.Right} {
			pair = append(pair, append(spinGlyphs(side), " ")[0])
		}
		f := fitSpinGlyphs(pair)
		for _, c := range []struct {
			hex string
			dst *lipgloss.TerminalColor
		}{{obj.LeftColor, &f.leftColor}, {obj.RightColor, &f.rightColor}} {
			if c.hex == "" {
				continue
			}
			if !hexColorRe.MatchString(c.hex) {
				return packFrame{}, errors.New("has a colour that isn't #RRGGBB")
			}
			*c.dst = lipgloss.Color(c.hex)
		}
		return f, nil
	}
	return packFrame{}, bad
}

// spinGlyphs splits s into the glyphs that are safe in a cell. What could move the cursor,
// join with a neighbour or be measured differently by terminals is dropped: escape sequences,
// control characters, combining marks, joiners and flags.
func spinGlyphs(s string) []string {
	var out []string
	for _, r := range ansi.Strip(s) {
		flag := r >= 0x1F1E6 && r <= 0x1F1FF
		if flag || !(unicode.IsPrint(r) || unicode.Is(unicode.Co, r)) { // Co: Nerd Font icons
			continue
		}
		if w := lipgloss.Width(string(r)); w == 1 || w == pixelSpinWidth {
			out = append(out, string(r))
		}
	}
	return out
}

// fitSpinGlyphs makes exactly two columns of glyphs: one wide glyph, or two narrow ones.
func fitSpinGlyphs(glyphs []string) packFrame {
	f := packFrame{left: " ", right: " "}
	if len(glyphs) > 0 {
		f.left = glyphs[0]
	}
	if lipgloss.Width(f.left) == pixelSpinWidth {
		f.right = ""
		return f
	}
	if len(glyphs) > 1 && lipgloss.Width(f.left+glyphs[1]) == pixelSpinWidth {
		f.right = glyphs[1]
	}
	return f
}

var hexColorRe = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

func parseHalfBlockFrame(raw json.RawMessage) (packFrame, error) {
	var hex []string
	if json.Unmarshal(raw, &hex) != nil || len(hex) != 4 {
		return packFrame{}, errors.New("must be four #RRGGBB colours")
	}
	var px [4]lipgloss.TerminalColor
	var light [4]float64
	for i, h := range hex {
		if !hexColorRe.MatchString(h) {
			return packFrame{}, errors.New("must be four #RRGGBB colours")
		}
		px[i] = lipgloss.Color(h)
		v, _ := strconv.ParseUint(h[1:], 16, 32)
		light[i] = 0.30*float64(v>>16) + 0.59*float64(v>>8&0xFF) + 0.11*float64(v&0xFF)
	}
	// Without colours, the brighter pixels make the shape.
	mid := (min(light[0], light[1], light[2], light[3]) + max(light[0], light[1], light[2], light[3])) / 2
	cell := func(top, bottom int) string {
		switch t, b := light[top] >= mid, light[bottom] >= mid; {
		case t && b:
			return "█"
		case t:
			return "▀"
		case b:
			return "▄"
		}
		return " "
	}
	return packFrame{pixels: &px, plain: cell(0, 3) + cell(1, 2)}, nil
}
