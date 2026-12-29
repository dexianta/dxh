package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// useSpinnerDir points the packs at a fresh directory holding files, and puts everything about
// the spinner back after the test.
func useSpinnerDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	oldDir, oldCustom, oldActive, oldLap := spinnerDir, customSpinners, activeSpinner, spinnerLap
	spinnerDir = func() string { return dir }
	t.Cleanup(func() { spinnerDir, customSpinners, activeSpinner, spinnerLap = oldDir, oldCustom, oldActive, oldLap })
	for name, body := range files {
		writePack(t, dir, name, body)
	}
	return dir
}

func writePack(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func useSpinner(t *testing.T, id string) {
	t.Helper()
	old := activeSpinner
	t.Cleanup(func() { activeSpinner = old })
	s, ok := spinnerByID(id)
	if !ok {
		t.Fatalf("no spinner %q", id)
	}
	activeSpinner = s
}

func TestBuiltinSpinners(t *testing.T) {
	want := []string{"braille", "pixel", "pulse", "equalizer", "orbit", "dna", "spark", "classic"}
	if len(builtinSpinners) != len(want) {
		t.Fatalf("%d built-in styles", len(builtinSpinners))
	}
	// Without colours only shapes can differ; the frames asked for pulse repeat three of theirs.
	plainShapes := map[string]int{"pulse": 5}
	for i, s := range builtinSpinners {
		if s.ID != want[i] {
			t.Fatalf("style %d is %q, want %q", i, s.ID, want[i])
		}
		for _, colour := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/colour=%v", s.ID, colour), func(t *testing.T) {
				distinct := 8
				if colour {
					useTrueColor(t)
				} else if n := plainShapes[s.ID]; n != 0 {
					distinct = n
				}
				seen := make(map[string]bool)
				for tick := range 8 {
					got := s.render(tick, "", nil)
					if w := lipgloss.Width(got); w != pixelSpinWidth {
						t.Fatalf("%q is %d columns wide", got, w)
					}
					if colour != strings.Contains(got, "\x1b[") {
						t.Fatalf("escape codes in %q, colour %v", got, colour)
					}
					seen[got] = true
				}
				if len(seen) != distinct {
					t.Fatalf("%d distinct frames, want %d: %v", len(seen), distinct, seen)
				}
				now := make(map[string]bool)
				for i := range 32 {
					now[s.render(0, fmt.Sprintf("cr_%012x", i), nil)] = true
				}
				if len(now) < 4 {
					t.Fatalf("32 items show only %d frames at once", len(now))
				}
			})
		}
	}
}

func TestSpinnerFillsASelectedRow(t *testing.T) {
	useTrueColor(t)
	bg := lipgloss.NewStyle().Background(colorSelectBg).Render("x")
	bg = bg[strings.Index(bg, "48;2;"):strings.Index(bg, "m")]
	for _, s := range builtinSpinners {
		got := s.render(3, "k", colorSelectBg)
		if n := strings.Count(got, bg); s.ID != "pixel" && n != 2 {
			t.Errorf("%s: %d of 2 cells have the row's background: %q", s.ID, n, got)
		}
	}
}

func TestSpinnerPacksLoad(t *testing.T) {
	dir := useSpinnerDir(t, map[string]string{
		"My Pack.json": `{"frames": ["⣾⣽", "a", "", "🌍", "漢x", "abcdef", "\u001b[31mz\n\u0301y", "🇺🇸"]}`,
		"cyber.json": `{"name": "Cyber Punk!", "description": "Neon\nrain", "mode": "frames",
			"frames": [{"left": "<", "right": ">", "left_color": "#010203", "right_color": "#0a0B0c"}, {"right": "r"}, {"left": "🌍", "right": "x"}]}`,
		"rgb.json":     `{"mode": "halfblock", "frames": [["#010101", "#020202", "#030303", "#040404"], ["#FFFFFF", "#000000", "#000000", "#000000"]]}`,
		"pixel.json":   `{"frames": ["pp"]}`,
		"火.json":       `{"frames": ["ab"]}`,
		"ignored.txt":  `not json`,
		"zz-same.json": `{"name": "rgb", "frames": ["zz"]}`,
	})
	packs, problems := readSpinnerPacks(dir)
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	byID := make(map[string]spinnerStyle)
	for _, p := range packs {
		if !p.Custom || p.Desc == "" || strings.Contains(p.Desc, "\n") {
			t.Errorf("bad pack %+v", p)
		}
		byID[p.ID] = p
	}
	for _, id := range []string{"my-pack", "cyber-punk", "rgb", "rgb-2", "pixel-2", "custom"} {
		if _, ok := byID[id]; !ok {
			t.Fatalf("no pack %q in %v", id, byID)
		}
	}
	for i, want := range []string{"⣾⣽", "a ", "  ", "🌍", "漢", "ab", "zy", "  "} {
		if got := byID["my-pack"].render(i, "", nil); got != want {
			t.Errorf("frame %d is %q, want %q", i, got, want)
		}
	}
	for i, want := range []string{"<>", " r", "🌍"} {
		if got := byID["cyber-punk"].render(i, "", nil); got != want {
			t.Errorf("pair %d is %q, want %q", i, got, want)
		}
	}
	if got := byID["rgb"].render(1, "", nil); got != "▀ " {
		t.Errorf("a bright top-left pixel without colours is %q", got)
	}

	useTrueColor(t)
	for id, p := range byID {
		for tick := range 24 {
			if got := p.render(tick, "key", nil); lipgloss.Width(got) != pixelSpinWidth {
				t.Errorf("%s: %q isn't two columns", id, got)
			}
		}
	}
	if got := byID["cyber-punk"].render(0, "", nil); !strings.Contains(got, "38;2;1;2;3m") || !strings.Contains(got, "38;2;10;11;12m") {
		t.Errorf("the pack's own colours are missing: %q", got)
	}
	if got := byID["my-pack"].render(0, "", nil); strings.Count(got, "38;2;") != 2 {
		t.Errorf("no theme colours: %q", got)
	}
	// Clockwise from the top left: the left cell is pixels 1 over 4, the right one 2 over 3.
	left := lipgloss.NewStyle().Foreground(lipgloss.Color("#010101")).Background(lipgloss.Color("#040404")).Render("▀")
	right := lipgloss.NewStyle().Foreground(lipgloss.Color("#020202")).Background(lipgloss.Color("#030303")).Render("▀")
	if got := byID["rgb"].render(0, "", nil); got != left+right {
		t.Errorf("half blocks %q, want %q", got, left+right)
	}
}

func TestSpinnerPacksSkipBadFiles(t *testing.T) {
	bad := map[string]string{
		"empty.json":     ``,
		"garbage.json":   `{"frames": [`,
		"list.json":      `["ab"]`,
		"noframes.json":  `{"frames": []}`,
		"null.json":      `{"frames": [null]}`,
		"number.json":    `{"frames": [7]}`,
		"blank.json":     `{"frames": ["", "  "]}`,
		"mode.json":      `{"mode": "video", "frames": ["ab"]}`,
		"colour.json":    `{"frames": [{"left": "a", "left_color": "red"}]}`,
		"three.json":     `{"mode": "halfblock", "frames": [["#000000", "#000000", "#000000"]]}`,
		"notahex.json":   `{"mode": "halfblock", "frames": [["#000000", "#000000", "#000000", "#00000G"]]}`,
		"oversized.json": `{"frames": ["ab"], "description": "` + strings.Repeat("x", spinnerPackMaxBytes) + `"}`,
	}
	dir := useSpinnerDir(t, bad)
	writePack(t, dir, "good.json", `{"frames": ["ok"]}`)
	if err := os.Mkdir(filepath.Join(dir, "folder.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	packs, problems := readSpinnerPacks(dir)
	if len(packs) != 1 || packs[0].ID != "good" {
		t.Fatalf("packs %v", packs)
	}
	if len(problems) != len(bad)+1 {
		t.Fatalf("%d problems for %d bad files: %q", len(problems), len(bad)+1, problems)
	}
	if packs, problems := readSpinnerPacks(filepath.Join(dir, "missing")); packs != nil || problems != nil {
		t.Fatalf("a missing directory is fine: %v %v", packs, problems)
	}
}

// A pack longer than the eight ticks of spinnerFrames plays to its end.
func TestLongSpinnerPackPlaysEveryFrame(t *testing.T) {
	useSpinnerDir(t, map[string]string{"long.json": `{"frames": ["aa","bb","cc","dd","ee","ff","gg","hh","ii","jj","kk"]}`})
	m := &Model{}
	m.loadSpinners()
	useSpinner(t, "long")
	var got string
	for range 22 {
		got += renderSpinner(m.spinTick(), "")[:1]
		m.stepSpinner()
	}
	if !strings.Contains(got+got, "abcdefghijkabcdefghijk") {
		t.Fatalf("played %q", got)
	}
}

func typeCommand(m *Model, cmd string) {
	m.inputRunes = []rune(cmd)
	m.inputPos = len(m.inputRunes)
	m.slashHidden = true
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
}

func TestSpinnerPicker(t *testing.T) {
	dir := useSpinnerDir(t, map[string]string{"cyber.json": `{"description": "Neon rain", "frames": ["ЖЯ", "ЯЖ"]}`})
	f := newHQTestFixture(t)
	m := f.m
	m.setActiveTask(f.runningID)
	m.mode = modeChat
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	if activeSpinner.ID != defaultSpinnerID {
		t.Fatalf("starts with %q", activeSpinner.ID)
	}

	typeCommand(m, "/spinner")
	if m.mode != modeSpinner {
		t.Fatalf("mode %v", m.mode)
	}
	view := stripANSI(m.View())
	for _, s := range spinnerGallery() {
		if !strings.Contains(view, s.ID) || !strings.Contains(view, s.Desc) {
			t.Errorf("no %q in the picker:\n%s", s.ID, view)
		}
	}
	for _, want := range []string{"built-in", "custom", "~/.dxh/spinners/", "Neon rain", "ЖЯ"} {
		if !strings.Contains(view, want) {
			t.Errorf("no %q in the picker:\n%s", want, view)
		}
	}

	// Every row moves on a tick.
	before := m.renderInlineSpinnerPanel(120)
	m.Update(tickMsg(time.Now()))
	after := m.renderInlineSpinnerPanel(120)
	for i := range spinnerGallery() {
		if before[i+1] == after[i+1] {
			t.Errorf("row stands still: %q", stripANSI(before[i+1]))
		}
	}

	// Moving previews on the chat behind; Esc puts the old style back and saves nothing.
	m.Update(tea.KeyMsg{Type: tea.KeyUp}) // wraps to the last row, the pack
	if activeSpinner.ID != "cyber" {
		t.Fatalf("previewing %q", activeSpinner.ID)
	}
	chat, _, _ := strings.Cut(stripANSI(m.View()), "Spinner  (")
	if !strings.Contains(chat, "ЖЯ") && !strings.Contains(chat, "ЯЖ") {
		t.Fatalf("no preview behind the picker:\n%s", chat)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat || activeSpinner.ID != defaultSpinnerID || m.mgr.Setting(spinnerSettingKey) != "" {
		t.Fatalf("after Esc: mode %v, %q, saved %q", m.mode, activeSpinner.ID, m.mgr.Setting(spinnerSettingKey))
	}
	if v := stripANSI(m.View()); strings.Contains(v, "ЖЯ") || strings.Contains(v, "ЯЖ") {
		t.Fatalf("the preview is still drawn after Esc:\n%s", v)
	}

	// Leaving the picker any other way ends the preview too.
	typeCommand(m, "/icon")
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.mode = modeCatalog
	m.Update(tickMsg(time.Now()))
	if activeSpinner.ID != defaultSpinnerID {
		t.Fatalf("the preview outlived the picker: %q", activeSpinner.ID)
	}
	m.mode = modeChat

	typeCommand(m, "/spinner")
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.mode != modeChat || activeSpinner.ID != "pixel" || m.mgr.Setting(spinnerSettingKey) != "pixel" {
		t.Fatalf("after Enter: mode %v, %q, saved %q", m.mode, activeSpinner.ID, m.mgr.Setting(spinnerSettingKey))
	}

	// By name, for a pack dropped in while dxh runs.
	writePack(t, dir, "late.json", `{"frames": ["LL"]}`)
	typeCommand(m, "/spinner late")
	if m.mode != modeChat || activeSpinner.ID != "late" || m.mgr.Setting(spinnerSettingKey) != "late" || !strings.Contains(m.toast, "late") {
		t.Fatalf("/spinner late: %q, saved %q, toast %q", activeSpinner.ID, m.mgr.Setting(spinnerSettingKey), m.toast)
	}
	typeCommand(m, "/spinner nonsense")
	if activeSpinner.ID != "late" || !strings.Contains(m.toast, "Unknown spinner") {
		t.Fatalf("/spinner nonsense: %q, toast %q", activeSpinner.ID, m.toast)
	}

	// reload picks up edits, and reports what it skipped.
	writePack(t, dir, "late.json", `{"frames": ["MM"]}`)
	writePack(t, dir, "broken.json", `{`)
	typeCommand(m, "/spinner reload")
	if got := stripANSI(renderSpinner(spinnerFrames[0], "")); got != "MM" {
		t.Fatalf("after the edit it draws %q", got)
	}
	if !strings.Contains(m.toast, "2 custom") || !strings.Contains(m.toast, "broken.json") {
		t.Fatalf("toast %q", m.toast)
	}

	// The choice outlives the window; without its file dxh falls back, until the file returns.
	activeSpinner = builtinSpinners[0]
	m2 := NewModel(m.mgr)
	if activeSpinner.ID != "late" {
		t.Fatalf("a new window draws %q", activeSpinner.ID)
	}
	if err := os.Remove(filepath.Join(dir, "late.json")); err != nil {
		t.Fatal(err)
	}
	m2.setSpinnerCommand("reload")
	if activeSpinner.ID != defaultSpinnerID {
		t.Fatalf("without its file: %q", activeSpinner.ID)
	}
	writePack(t, dir, "late.json", `{"frames": ["LL"]}`)
	m2.setSpinnerCommand("reload")
	if activeSpinner.ID != "late" {
		t.Fatalf("with its file back: %q", activeSpinner.ID)
	}
}

// With more packs than fit, the picker scrolls and stays inside the window.
func TestSpinnerPickerFits(t *testing.T) {
	files := map[string]string{"bad.json": "{"}
	for i := range 30 {
		files[fmt.Sprintf("pack-with-a-long-name-%02d.json", i)] = `{"description": "` + strings.Repeat("long ", 40) + `", "frames": ["🌍", "ab"]}`
	}
	useSpinnerDir(t, files)
	f := newHQTestFixture(t)
	m := f.m
	m.setActiveTask(f.runningID)
	for _, mode := range []viewMode{modeChat, modeCatalog} {
		for _, sz := range append([][2]int{{50, 16}}, cronSizes...) {
			m.mode = mode
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			m.openSpinnerPanel()
			for range spinnerGallery() {
				m.Update(tea.KeyMsg{Type: tea.KeyDown})
				view := m.View()
				assertLayoutFits(t, fmt.Sprintf("spinner-%v-%dx%d", mode, sz[0], sz[1]), view, sz[0], sz[1])
				if plain := stripANSI(view); !strings.Contains(plain, "▸") || !strings.Contains(plain, activeSpinner.ID) {
					t.Fatalf("%dx%d: the cursor's row %q isn't in view:\n%s", sz[0], sz[1], activeSpinner.ID, plain)
				}
			}
			m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		}
	}
}

func TestSpinnerAutocomplete(t *testing.T) {
	useSpinnerDir(t, map[string]string{"cyber.json": `{"frames": ["ab", "cd"]}`})
	(&Model{}).loadSpinners()
	for _, name := range []string{"spinner", "icon"} {
		if _, _, matches := slashDropdownState("/" + name[:3]); len(matches) == 0 || matches[0].Name != name {
			t.Errorf("/%s doesn't complete: %v", name[:3], matches)
		}
		_, cmd, q, opts := slashArgDropdownState("/" + name + " ")
		if len(opts) != len(builtinSpinners)+3 || opts[0].Value != "" { // the picker, the pack and reload
			t.Errorf("/%s offers %v", name, opts)
		}
		// Dropdown renders live animated spinner previews right on every style row.
		lines0 := renderSlashArgDropdown(cmd, q, opts, 1, 88, 0)
		joined0 := stripANSI(strings.Join(lines0, "\n"))
		if !strings.Contains(joined0, "✓") {
			t.Errorf("/%s dropdown missing active spinner checkmark:\n%s", name, joined0)
		}
		_, cmdCy, qCy, optsCy := slashArgDropdownState("/" + name + " cy")
		if len(optsCy) != 1 || optsCy[0].Value != "cyber" {
			t.Errorf("/%s cy offers %v", name, optsCy)
		}
		t0 := stripANSI(strings.Join(renderSlashArgDropdown(cmdCy, qCy, optsCy, 0, 88, 0), "\n"))
		t1 := stripANSI(strings.Join(renderSlashArgDropdown(cmdCy, qCy, optsCy, 0, 88, 1), "\n"))
		if !strings.Contains(t0, "ab") || !strings.Contains(t1, "cd") {
			t.Errorf("/%s dropdown did not animate custom spinner frames across ticks:\nt0=%s\nt1=%s", name, t0, t1)
		}
	}
	if !keymapHas(chatKeymap(), "/spinner") {
		t.Error("the help doesn't list /spinner")
	}
}

// The chosen spinner is the only one drawn: in Catalog, tool rows, the working bar, the
// sub-agents and Cron, at every size and in every style.
func TestChosenSpinnerIsDrawnEverywhere(t *testing.T) {
	useTrueColor(t)
	useSpinnerDir(t, map[string]string{"mark.json": `{"frames": ["ЖЯ"], "states": {"unread": "un", "idle": "id", "blocked": "bl", "error": "er", "done": "do", "paused": "pa"}}`, "rgb.json": `{"mode": "halfblock", "frames": [["#112233", "#445566", "#778899", "#AABBCC"]]}`})
	f := newHQTestFixture(t)
	m := f.m
	m.pixelArtOff = true // scenes are braille too
	w := watchUpdates(m)
	job := addCronJob(t, f, w, "poller", "RUN_ME")
	if _, err := m.mgr.CronRunNow(job.ID); err != nil {
		t.Fatal(err)
	}
	awaitCronList(t, f, w, "running", func(jobs []core.CronJob) bool { return cronRunning(jobs[0]) })

	views := map[string]func(){
		"catalog": func() { m.mode = modeCatalog },
		"chat":    func() { m.mode = modeChat; m.setActiveTask(f.runningID) },
		"agents":  func() { m.mode = modeChat; m.setActiveTask(f.rootID); m.selectHQTab(hqTabTopics) },
		"cron":    func() { m.mode = modeChat; m.setActiveTask(f.rootID); m.selectHQTab(hqTabCron) },
	}
	for _, style := range spinnerGallery() {
		useSpinner(t, style.ID)
		for name, open := range views {
			for _, sz := range cronSizes {
				m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
				open()
				for m.spinnerIdx = range spinnerFrames {
					view := m.View()
					where := fmt.Sprintf("%s-%s-%dx%d", style.ID, name, sz[0], sz[1])
					assertLayoutFits(t, where, view, sz[0], sz[1])
					plain := stripANSI(view)
					if style.ID == "mark" {
						if !strings.Contains(plain, "ЖЯ") {
							t.Fatalf("%s: no spinner in:\n%s", where, plain)
						}
						wantNoText(t, plain, spinnerFrames...)
						wantNoText(t, plain, brailleWaveCells[:]...)
					}
				}
				m.spinnerIdx = 0
			}
		}
	}
}

// A row's text starts in the same column whether it's at work or not.
func TestSpinnerKeepsRowsInLine(t *testing.T) {
	useTrueColor(t)
	column := func(line, text string) int {
		before, _, ok := strings.Cut(stripANSI(line), text)
		if !ok {
			t.Fatalf("no %q in %q", text, line)
		}
		return lipgloss.Width(before)
	}
	m := &Model{}
	for _, style := range builtinSpinners {
		useSpinner(t, style.ID)
		for _, width := range []int{50, 76, 100, 180} {
			for _, selected := range []bool{false, true} {
				e := catalogEntry{Title: "title", Harness: core.HarnessClaude, SessionKey: "k", UpdatedAt: time.Now()}
				idle := m.renderCatalogRowLines(e, selected, spinnerFrames[0], "recent", width)[0]
				e.Working = true
				busy := m.renderCatalogRowLines(e, selected, spinnerFrames[0], "recent", width)[0]
				for _, text := range []string{"title", "laude"} { // the title, and the harness column
					if a, b := column(idle, text), column(busy, text); a != b {
						t.Errorf("%s at %d: %q moves from column %d to %d", style.ID, width, text, a, b)
					}
				}
				if lipgloss.Width(idle) != lipgloss.Width(busy) {
					t.Errorf("%s at %d: rows are %d and %d wide", style.ID, width, lipgloss.Width(idle), lipgloss.Width(busy))
				}
			}
		}
		for _, name := range []string{"shell", "read_file"} {
			tool := func(st core.ToolStatus) []*manager.ToolEntry {
				return []*manager.ToolEntry{{ID: "t", Name: name, Info: "main.go", Status: st}}
			}
			done := renderGroupedTools(tool(core.ToolCompleted), 80, spinnerFrames[0])[0]
			busy := renderGroupedTools(tool(core.ToolRunning), 80, spinnerFrames[0])[0]
			if a, b := column(done, "main.go"), column(busy, "main.go"); a > b || b-a > 1 || column(busy, stripANSI(renderSpinner(spinnerFrames[0], "t"))) != 1 {
				t.Errorf("%s: tool row %q, then %q", style.ID, stripANSI(done), stripANSI(busy))
			}
		}
	}
	if lipgloss.ColorProfile() != termenv.TrueColor {
		t.Fatal("this test needs colours")
	}
}

func TestStateIconsPerPack(t *testing.T) {
	useSpinnerDir(t, map[string]string{
		"own.json":   `{"frames": ["ab"], "states": {"unread": "◆", "idle": "◇◇◇", "blocked": "🌍", "error": "", "done": "\u001b[1mok"}}`,
		"block.json": `{"mode": "halfblock", "frames": [["#112233", "#445566", "#778899", "#AABBCC"]], "states": {"paused": "zz"}}`,
	})
	(&Model{}).loadSpinners()
	braille := []string{"⣿⣿", "⣏⣹", "⣠⣄", "⡱⢎", "⢄⠔", "⡇⢸"}
	square := []string{"▀▀", "▀▀", "▀▀", "▀▀", "▀▀", "▀▀"}
	want := map[string][]string{ // unread, idle, blocked, error, done, paused
		"braille": braille, "orbit": braille, "dna": braille, "pixel": square,
		"pulse":     {"▛▜", "▘▝", "▟▙", "▚▞", "▗▞", "▖▗"},
		"equalizer": {"▆█", "▁▁", "▇▇", "▅▂", "▄█", "▂▂"},
		"spark":     {"✦✧", "··", "✦✦", "×·", "✓·", "✧·"},
		"classic":   {"● ", "○ ", "▲ ", "✗ ", "✓ ", "◐ "},
		"own":       {"◆ ", "◇◇", "🌍", "⡱⢎", "ok", "⡇⢸"},
		"block":     {"▀▀", "▀▀", "▀▀", "▀▀", "▀▀", "zz"},
	}
	if len(want) != len(spinnerGallery()) {
		t.Fatalf("%d styles, %d expected", len(spinnerGallery()), len(want))
	}
	for _, colour := range []bool{false, true} {
		t.Run(fmt.Sprintf("colour=%v", colour), func(t *testing.T) {
			if colour {
				useTrueColor(t)
			}
			for id, icons := range want {
				useSpinner(t, id)
				seen := make(map[string]bool)
				for st := range spinStateCount {
					for _, bg := range []lipgloss.TerminalColor{nil, colorSelectBg} {
						got := stateIcon(st, bg)
						if w := lipgloss.Width(got); w != pixelSpinWidth {
							t.Errorf("%s: state %d is %d columns wide: %q", id, st, w, got)
						}
						if plain := stripANSI(got); colour && plain != icons[st] {
							t.Errorf("%s: state %d is %q, want %q", id, st, plain, icons[st])
						}
					}
					seen[stateIcon(st, nil)] = true
				}
				// The pixel squares go by colour alone, and "unread" and "done" are both green.
				least := int(spinStateCount)
				if colour && icons[0] == "▀▀" && icons[4] == "▀▀" {
					least--
				}
				if len(seen) != least {
					t.Errorf("%s: %d distinct icons, want %d: %v", id, len(seen), least, seen)
				}
			}
		})
	}
}

func TestNumberedRowsKeepTheirSpacing(t *testing.T) {
	useTrueColor(t)
	now := time.Now()
	row := func(it hqSessionItem, number int, parent *hqTopicItem) string {
		it.title, it.provider = "title", core.HarnessClaude
		node := hqSideNode{kind: hqNodeAgent, number: number, topic: parent, session: &it}
		return stripANSI(renderHQSideRow(node, 44, spinnerFrames[0], "open", now, false, false, false, 0)[0])
	}
	states := map[string]hqSessionItem{
		"working": {working: true}, "idle": {}, "unread": {unread: true, attn: attnUnread},
		"blocked": {attn: attnApproval, snap: manager.TaskSnapshot{Task: core.Task{State: core.StateNeedsInput}}},
		"error":   {attn: attnError, snap: manager.TaskSnapshot{Task: core.Task{State: core.StateError}}},
	}
	icon := map[string]spinState{"idle": spinIdle, "unread": spinUnread, "blocked": spinBlocked, "error": spinError}
	for _, style := range builtinSpinners {
		useSpinner(t, style.ID)
		for name, it := range states {
			glyph := stripANSI(renderSpinner(spinnerFrames[0], ""))
			if st, ok := icon[name]; ok {
				glyph = stripANSI(stateIcon(st, nil))
			}
			if got, want := row(it, 1, nil), "  [1] "+glyph+" title"; !strings.HasPrefix(got, want) {
				t.Errorf("%s, %s: %q, want %q", style.ID, name, got, want)
			}
			if got, want := row(it, 2, &hqTopicItem{}), "  ├ [2] "+glyph+" title"; !strings.HasPrefix(got, want) {
				t.Errorf("%s, %s in a topic: %q, want %q", style.ID, name, got, want)
			}
		}
	}
}

// In the dot-matrix and pixel styles no status circle or triangle is left, in Catalog, the
// header, the floating box or Cron.
func TestNoCirclesBesideTheSpinner(t *testing.T) {
	useTrueColor(t)
	f := newHQTestFixture(t)
	m := f.m
	w := watchUpdates(m)
	job := addCronJob(t, f, w, "poller", "RUN_ME")
	addCronJob(t, f, w, "nightly", "RUN_ME")
	if _, err := m.mgr.CronRunNow(job.ID); err != nil {
		t.Fatal(err)
	}
	awaitCronList(t, f, w, "running", func(jobs []core.CronJob) bool { return slices.ContainsFunc(jobs, cronRunning) })
	m.catalogLoading = false // the scan's progress bar is a moving dot
	for _, id := range []string{"braille", "orbit", "dna", "pixel"} {
		useSpinner(t, id)
		for _, sz := range cronSizes {
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			for _, open := range []func(){
				func() { m.mode = modeCatalog },
				func() { m.mode = modeChat; m.setActiveTask(f.rootID); m.selectHQTab(hqTabTopics) },
				func() { m.selectHQTab(hqTabCron) },
			} {
				open()
				var shown []string
				for _, line := range strings.Split(stripANSI(m.View()), "\n") {
					// Completed tools and replies in the transcript keep their own marks.
					if m.mode == modeChat && !strings.Contains(line, "│") && !strings.Contains(line, "DXH") {
						continue
					}
					shown = append(shown, line)
				}
				wantNoText(t, strings.Join(shown, "\n"), "●", "○", "◐", "▲")
			}
		}
	}
}

// On the focused folder tab the spinner is in the tab's own text colour: one of its own could be
// the same as the tab's.
func TestSpinnerShowsOnTheFocusedTab(t *testing.T) {
	useTrueColor(t)
	m := &Model{catalogFolder: "/p", catalogFolderFocus: true}
	tabs := []folderTab{{Label: "All"}, {Cwd: "/p", Label: "p", Count: 1, Working: 1}}
	for _, style := range builtinSpinners {
		useSpinner(t, style.ID)
		for _, spin := range spinnerFrames {
			bar := m.renderFolderBar(tabs, 80, spin)
			shape := spinnerShape(spin, "/p")
			i := strings.Index(bar, shape)
			if i < 0 {
				t.Fatalf("%s: no %q in %q", style.ID, shape, bar)
			}
			if codes := bar[strings.LastIndex(bar[:i], "\x1b["):i]; !strings.Contains(codes, "38;2;13;17;23;48;2;") {
				t.Errorf("%s: drawn with %q", style.ID, codes)
			}
		}
	}
}
