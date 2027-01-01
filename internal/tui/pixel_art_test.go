package tui

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/pixel"
	"github.com/dexianta/dxh/internal/store"
)

func newPixelTestModel(t *testing.T) (*Model, core.Task) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Date(2026, 12, 7, 18, 10, 0, 0, time.Local)
	task := core.Task{
		ID:            "t-pixel-1",
		Name:          "primary",
		Cwd:           t.TempDir(),
		ActiveHarness: core.HarnessCodex,
		State:         core.StateIdle,
		CreatedAt:     now.Add(-5 * time.Minute),
		UpdatedAt:     now,
	}
	if err := st.CreateTask(task); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	var body strings.Builder
	for i := 1; i <= 14; i++ {
		fmt.Fprintf(&body, "Line %d of a detailed answer explaining the setup in some depth.\n", i)
	}
	for _, ev := range []core.Event{
		{TaskID: task.ID, Harness: core.HarnessCodex, Type: core.EventUserMessage, Text: "Build a reactive pixel scene", Timestamp: now.Add(-20 * time.Second)},
		{TaskID: task.ID, Harness: core.HarnessCodex, Type: core.EventTextDelta, Text: body.String(), Timestamp: now.Add(-5 * time.Second)},
	} {
		if _, err := st.AppendEvent(ev); err != nil {
			t.Fatalf("AppendEvent: %v", err)
		}
	}
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })
	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.now = now
	useSpinner(t, "pulse") // so that the only braille on screen is the scene's
	return m, task
}

func pixelShown(m *Model) bool {
	return m.pixelStripEndY >= m.pixelStripTopY && m.pixelStripEndX >= m.pixelStripX
}

func skipPixelInShort(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping pixel scene test in -short mode")
	}
}

func TestPixelThrottlePhysicsCoastsToStop(t *testing.T) {
	skipPixelInShort(t)
	m, _ := newPixelTestModel(t)
	if m.pix.Vel != 0 || m.pix.Pos != 0 {
		t.Fatalf("expected rest initially, got pos=%.2f vel=%.2f", m.pix.Pos, m.pix.Vel)
	}
	for _, r := range "typing powers the scene" {
		m.insertInputRune(r)
	}
	if m.pix.Vel < 2 {
		t.Fatalf("expected typing to build speed, got vel=%.2f", m.pix.Vel)
	}
	if m.pix.Vel > pixel.MaxVel {
		t.Fatalf("expected speed capped at %.1f, got %.2f", pixel.MaxVel, m.pix.Vel)
	}
	m.stepPixelMotion()
	mid := m.pix.Pos
	if mid <= 0 {
		t.Fatalf("expected forward travel, got pos=%.2f", mid)
	}
	ticks := 0
	for m.pix.Vel > 0 && ticks < 200 {
		m.stepPixelMotion()
		ticks++
	}
	if m.pix.Vel != 0 {
		t.Fatalf("expected a complete stop, vel=%.3f", m.pix.Vel)
	}
	if ticks < 12 {
		t.Fatalf("expected a gentle multi-second coast, stopped after %d ticks", ticks)
	}
	if m.pix.Pos <= mid {
		t.Fatalf("expected the coast to carry it further (mid=%.2f final=%.2f)", mid, m.pix.Pos)
	}
	stopped := m.pix.Pos
	for i := 0; i < 10; i++ {
		m.stepPixelMotion()
	}
	if m.pix.Pos != stopped {
		t.Fatalf("expected frozen position at rest, moved %.2f → %.2f", stopped, m.pix.Pos)
	}

	// Enter: a surge plus a short-lived micro-event.
	m.triggerPixelSendEvent()
	if m.pix.Event != pixel.EventTicks || m.pix.Vel < 2.4 {
		t.Fatalf("expected send event + boost, got ticks=%d vel=%.2f", m.pix.Event, m.pix.Vel)
	}
	for i := 0; i < pixel.EventTicks; i++ {
		m.stepPixelMotion()
	}
	if m.pix.Event != 0 {
		t.Fatalf("expected micro-event to finish, %d ticks left", m.pix.Event)
	}
}

func TestPixelPersistenceHoverAndRetiredFallback(t *testing.T) {
	skipPixelInShort(t)
	m, task := newPixelTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	if m.pixelScene != pixel.DefaultScene {
		t.Fatalf("expected default scene %q, got %q", pixel.DefaultScene, m.pixelScene)
	}
	_ = m.View()
	if !pixelShown(m) {
		t.Fatalf("expected clickable pixel HUD at 160x40")
	}

	// Competing UI hides it: a focused sidebar.
	m.hqSideFocused = true
	_ = m.View()
	if pixelShown(m) {
		t.Fatalf("expected the scene hidden while the sidebar is focused")
	}
	m.hqSideFocused = false
	_ = m.View()
	if !pixelShown(m) {
		t.Fatalf("expected the scene back once the sidebar is unfocused")
	}

	// Hover shows a pointer and a hint in the HUD.
	cx, cy := m.pixelStripX+2, m.pixelStripTopY
	m.updateMouseHover(cx, cy)
	if !m.pixelHovered {
		t.Fatalf("expected hover state over the pixel HUD")
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "click ↻ "+string(pixel.Next(pixel.DefaultScene))) {
		t.Fatalf("expected hover hint in the HUD:\n%s", view)
	}
	m.updateMouseHover(10, cy)
	if m.pixelHovered {
		t.Fatalf("expected no hover away from the pixel HUD")
	}

	// Clicking the HUD cycles default → next.
	_ = m.View()
	click(m, cx, cy)
	if m.pixelScene != pixel.Next(pixel.DefaultScene) {
		t.Fatalf("expected click to cycle %s → %s, got %q", pixel.DefaultScene, pixel.Next(pixel.DefaultScene), m.pixelScene)
	}

	// /pixel off hides and persists; scene choice persists too.
	snap, _ := m.mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "pixel", "off")
	_ = m.View()
	if !m.pixelArtOff || pixelShown(m) {
		t.Fatalf("expected /pixel off to hide the scene")
	}
	if again := NewModel(m.mgr); !again.pixelArtOff || again.pixelScene != pixel.Next(pixel.DefaultScene) {
		t.Fatalf("expected off + scene to persist, got off=%v scene=%q", again.pixelArtOff, again.pixelScene)
	}
	m.executeSlashCommand(snap, "pixel", "pond")
	if m.pixelArtOff || m.pixelScene != pixel.ScenePond {
		t.Fatalf("expected /pixel pond to enable pond, got off=%v scene=%q", m.pixelArtOff, m.pixelScene)
	}
	if again := NewModel(m.mgr); again.pixelArtOff || again.pixelScene != pixel.ScenePond {
		t.Fatalf("expected on + pond to persist, got off=%v scene=%q", again.pixelArtOff, again.pixelScene)
	}
	// Retired scenes fall back cleanly to DefaultScene when loaded from disk, and are rejected as /pixel args.
	for _, retired := range []string{"journey", "runner", "boat", "plane", "factory", "life", "warp", "galaxy", "neon"} {
		if got := pixel.Parse(retired); got != pixel.DefaultScene {
			t.Fatalf("retired scene %q should fall back to %q, got %q", retired, pixel.DefaultScene, got)
		}
		m.executeSlashCommand(snap, "pixel", retired)
		if m.pixelScene != pixel.ScenePond || m.pixelArtOff {
			t.Fatalf("retired /pixel %q must not change active state", retired)
		}
	}
}

func TestPixelSceneCycleCoversEveryScene(t *testing.T) {
	skipPixelInShort(t)
	seen := map[pixel.Scene]bool{}
	s := pixel.DefaultScene
	for i := 0; i < len(pixel.Scenes()); i++ {
		seen[s] = true
		if got := pixel.Parse(string(s)); got != s {
			t.Fatalf("pixel.Parse(%q) = %q", s, got)
		}
		if pixel.Title(s) == "" {
			t.Fatalf("scene %q has no title", s)
		}
		s = pixel.Next(s)
	}
	if s != pixel.DefaultScene || len(seen) != len(pixel.Scenes()) {
		t.Fatalf("cycle should visit all %d scenes and return to %s, visited %d ending at %q", len(pixel.Scenes()), pixel.DefaultScene, len(seen), s)
	}
}

func TestSlashTabShowsDetailedInfoAndSubcommands(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()
	task, err := mgr.CreateTask("cmd-test", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	// Type "/pixel" and press Tab -> fills "/pixel " and opens detailed subcommand dropdown!
	for _, r := range "/pixel" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := string(m.inputRunes); got != "/pixel " {
		t.Fatalf("expected Tab after /pixel to insert '/pixel ', got %q", got)
	}
	view := stripANSI(m.View())
	assertLayoutFits(t, "slash arg dropdown", m.View(), 120, 30)
	for _, want := range []string{
		"[<scene>|color|mono|trivia|on|off]",
		"blackhole",
		"embers",
		"Your typing powers the scene",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in Tab-expanded /pixel dropdown:\n%s", want, view)
		}
	}

	// Filter subcommands by typing "po" -> narrows to "pond", then Enter executes "/pixel pond"!
	for _, r := range "po" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.pixelScene != pixel.ScenePond {
		t.Fatalf("expected Enter on filtered '/pixel po' to switch scene to pond, got %q", m.pixelScene)
	}
	if len(m.inputRunes) != 0 {
		t.Fatalf("expected composer cleared after Enter, got %q", string(m.inputRunes))
	}

	// Free-text command "/rename" + Tab shows detailed usage without hijacking Enter!
	for _, r := range "/rename" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if got := string(m.inputRunes); got != "/rename " {
		t.Fatalf("expected '/rename ', got %q", got)
	}
	renameView := stripANSI(m.View())
	if !strings.Contains(renameView, "Updates the display name") {
		t.Fatalf("expected detailed usage info for /rename:\n%s", renameView)
	}
	for _, r := range "my-cool-session" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if snap, ok := mgr.Snapshot(task.ID); !ok || snap.Task.Name != "my-cool-session" {
		t.Fatalf("expected /rename to execute cleanly, got name=%q", snap.Task.Name)
	}
}

func TestPixelColorAndMonoPersistAndDiffer(t *testing.T) {
	skipPixelInShort(t)
	m, task := newPixelTestModel(t)
	if m.pixelMono {
		t.Fatalf("expected full colour by default")
	}
	// Resolve each cell's colour directly (tests have no colour TTY, so ANSI is stripped).
	distinct := func(pal func(uint8, pixel.Mat) lipgloss.TerminalColor, cells []pixel.Cell) map[string]bool {
		seen := map[string]bool{}
		for _, c := range cells {
			if c.Bits != 0 {
				ac, _ := pal(c.Ink, c.Mat).(lipgloss.AdaptiveColor)
				seen[ac.Dark] = true
			}
		}
		return seen
	}
	an := pixel.NewAnchor(150, 76, 84, 8, 144, 8, 144)
	for _, sc := range []pixel.Scene{pixel.SceneHole, pixel.SceneEmbers, pixel.SceneIcefish, pixel.SceneAurora, pixel.SceneAbyss, pixel.SceneVending, pixel.SceneTrain, pixel.SceneSteam, pixel.SceneJupiter, pixel.SceneChickens, pixel.SceneSheep, pixel.SceneSparrows, pixel.SceneDucks, pixel.SceneClaw, pixel.SceneDiner} {
		mo := pixel.Motion{Pos: 300, Vel: 2, Drift: 30}
		cells, _ := mo.Frame(sc, 120, 36, an, nil)
		col := distinct(colorPalette(colorCodex), cells)
		mono := distinct(monoPalette(colorCodex), cells)
		if len(col) < 3 {
			t.Fatalf("scene=%s: expected colour palette (%d colours)", sc, len(col))
		}
		for hex := range mono {
			switch hex {
			case colorCodex.Dark, colorSubtle.Dark, colorDim.Dark, colorMuted.Dark, colorBright.Dark:
			default:
				t.Fatalf("scene=%s: mono leaked colour %s", sc, hex)
			}
		}
	}
	if got := pixel.ShadeHex("#FFFFFF", 0.5); got != "#808080" {
		t.Fatalf("shadeHex: got %s", got)
	}

	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	snap, _ := m.mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "pixel", "mono")
	if !m.pixelMono || m.pixelArtOff {
		t.Fatalf("expected /pixel mono to switch to mono (mono=%v off=%v)", m.pixelMono, m.pixelArtOff)
	}
	if again := NewModel(m.mgr); !again.pixelMono {
		t.Fatalf("expected mono to persist across restart")
	}
	_ = m.View()
	if !m.warpCache.key.mono {
		t.Fatalf("expected the render cache to key on mono")
	}
	m.executeSlashCommand(snap, "pixel", "color")
	if m.pixelMono {
		t.Fatalf("expected /pixel color to restore full colour")
	}
	if again := NewModel(m.mgr); again.pixelMono {
		t.Fatalf("expected colour to persist across restart")
	}
}

func isBrailleRune(r rune) bool { return r >= 0x2800 && r <= 0x28FF }

func isHalfBlockRune(r rune) bool { return r == '▀' || r == '▄' || r == '█' }

func isPixelRune(r rune) bool { return isBrailleRune(r) || isHalfBlockRune(r) }

// cutCols splits a plain line at column x (every rune here is one column wide).
func cutCols(line string, x int) (string, string) {
	r := []rune(line)
	if x > len(r) {
		return line, ""
	}
	return string(r[:x]), string(r[x:])
}

func cutLeft(line string, x int) string { left, _ := cutCols(line, x); return left }

// unwarp blanks every ambient pixel glyph (braille or half-block) so a warp frame can be compared with the plain frame.
func unwarp(s string) string {
	return strings.Map(func(r rune) rune {
		if isPixelRune(r) {
			return ' '
		}
		return r
	}, s)
}

func TestPixelWarpFillsBlankSpaceOnly(t *testing.T) {
	skipPixelInShort(t)
	pixel.Warm() // in the app the first frame is just stars while this computes
	for _, scene := range pixel.Scenes() {
		for _, sz := range []struct{ w, h int }{{184, 44}, {160, 40}, {100, 30}} {
			checkSpaceSceneFrame(t, scene, sz.w, sz.h)
		}
	}
}

func checkSpaceSceneFrame(t *testing.T, scene pixel.Scene, w, h int) {
	t.Helper()
	sz := struct{ w, h int }{w, h}
	{
		m, task := newPixelTestModel(t)
		m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		snap, _ := m.mgr.Snapshot(task.ID)
		m.executeSlashCommand(snap, "pixel", string(scene))
		if m.pixelScene != scene || !strings.Contains(m.toast, "Enter") {
			t.Fatalf("%s: expected the scene + its toast, got scene=%q toast=%q", scene, m.pixelScene, m.toast)
		}
		m.toast = ""
		m.pixelArtOff = true
		plain := strings.Split(stripANSI(m.View()), "\n")
		m.pixelArtOff = false
		m.pix.Pos, m.pix.Vel = 240, 2.4
		frame := m.View()
		assertLayoutFits(t, fmt.Sprintf("warp %dx%d", sz.w, sz.h), frame, sz.w, sz.h)
		warp := strings.Split(stripANSI(frame), "\n")
		if len(warp) != len(plain) {
			t.Fatalf("%dx%d: warp changed the line count %d → %d", sz.w, sz.h, len(plain), len(warp))
		}
		stars := 0
		for y := range warp {
			if y >= m.pixelNoteTopY && y <= m.pixelNoteEndY && m.pixelNoteX > 0 {
				// The scene's note: the chat text left of it is untouched, and where it sits
				// the plain frame was blank.
				left, under := cutCols(plain[y], m.pixelNoteX)
				if strings.TrimRight(left, " ") != strings.TrimRight(cutLeft(unwarp(warp[y]), m.pixelNoteX), " ") || strings.TrimSpace(under) != "" {
					t.Fatalf("%dx%d row %d: the scene's note covers text:\nplain: %q\n warp: %q", sz.w, sz.h, y, plain[y], warp[y])
				}
				continue
			}
			if strings.TrimRight(unwarp(warp[y]), " ") != strings.TrimRight(plain[y], " ") &&
				!(y == m.pixelStripTopY && m.pixelStripEndY == y) {
				t.Fatalf("%dx%d row %d: text changed under the starfield:\nplain: %q\n warp: %q", sz.w, sz.h, y, plain[y], warp[y])
			}
			runes := []rune(warp[y])
			for x, r := range runes {
				if !isPixelRune(r) {
					continue
				}
				stars++
				if y < 2 || y > m.chatProseEndY {
					t.Fatalf("%dx%d: star outside the chat area at row %d", sz.w, sz.h, y)
				}
				if m.hqSideEndY >= m.hqSideTopY && y >= m.hqSideTopY && y <= m.hqSideEndY && x >= m.hqSideX-1 && x <= m.hqSideEndX+1 {
					t.Fatalf("%dx%d: star inside the Sessions box at %d,%d", sz.w, sz.h, x, y)
				}
				if m.tipEndY >= m.tipTopY && y >= m.tipTopY && y <= m.tipEndY && x >= m.tipX-1 && x <= m.tipEndX+1 {
					t.Fatalf("%dx%d: star inside the tip card at %d,%d", sz.w, sz.h, x, y)
				}
				for _, nx := range []int{x - 1, x + 1} {
					if nx >= 0 && nx < len(runes) && runes[nx] != ' ' && !isPixelRune(runes[nx]) {
						t.Fatalf("%dx%d row %d: star touching text at col %d: %q", sz.w, sz.h, y, x, warp[y])
					}
				}
			}
		}
		if stars < 20 {
			t.Fatalf("%s %dx%d: expected a starfield, found %d stars", scene, sz.w, sz.h, stars)
		}
		hudText := warp[m.pixelStripTopY]
		hudOK := strings.Contains(hudText, "✦ "+pixel.Title(scene))
		if !pixelShown(m) || !hudOK {
			t.Fatalf("%s %dx%d: expected the HUD in the bottom-right corner", scene, sz.w, sz.h)
		}
	}
}

func TestPixelWarpSpeedFollowsTypingAndFreezesAtRest(t *testing.T) {
	skipPixelInShort(t)
	m, task := newPixelTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	snap, _ := m.mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "pixel", "blackhole")
	m.toast = ""

	// Holding: no new frame between ticks, distance doesn't grow, but the stars keep a very
	// slow drift — no streaks, and far slower than flying.
	m.pix.Pos, m.pix.Vel = 500, 0
	rest := m.View()
	if m.View() != rest {
		t.Fatalf("expected a stable frame between ticks")
	}
	for i := 0; i < 150; i++ {
		m.stepPixelMotion()
	}
	if m.pix.Pos != 500 {
		t.Fatalf("idle drift must not add distance, pos=%.2f", m.pix.Pos)
	}
	if m.View() == rest {
		t.Fatalf("expected a slow drift while holding")
	}
	m.pix.Vel = 0
	for _, r := range "go" {
		m.insertInputRune(r)
	}
	slowVel := m.pix.Vel
	for _, r := range "faster faster faster" {
		m.insertInputRune(r)
	}
	if m.pix.Vel <= slowVel {
		t.Fatalf("expected more typing to raise speed (%.2f → %.2f)", slowVel, m.pix.Vel)
	}
	before := m.View()
	m.stepPixelMotion()
	if m.View() == before {
		t.Fatalf("expected the starfield to move while typing")
	}

	// Enter: a warp jump.
	m.triggerPixelSendEvent()
	if m.pix.Event != pixel.EventTicks {
		t.Fatalf("expected a warp jump on send")
	}
	// Gating: a focused sidebar hides the field.
	m.hqSideFocused = true
	if strings.ContainsFunc(stripANSI(m.View()), isPixelRune) {
		t.Fatalf("expected no starfield while the sidebar is focused")
	}
}

func TestWarpRowKeepsStyledAndInteriorCells(t *testing.T) {
	skipPixelInShort(t)
	stars := make([]string, 40)
	for i := range stars {
		stars[i] = "⠂"
	}
	none := func(int) bool { return false }
	// Interior gaps between words stay blank; leading/trailing runs get stars with margins.
	got := stripANSI(warpRow("     hello     world", stars, 40, none))
	if want := "⠂⠂⠂⠂ hello     world  " + strings.Repeat("⠂", 18); got != want {
		t.Fatalf("warpRow plain:\n got %q\nwant %q", got, want)
	}
	// Background-styled spaces (e.g. a highlighted bar) are never replaced.
	bgLine := "\x1b[48;5;236m    \x1b[0m  text"
	got = stripANSI(warpRow(bgLine, stars, 12, none))
	if !strings.HasPrefix(got, "    ") {
		t.Fatalf("expected background-styled cells untouched, got %q", got)
	}
	// An empty row is all sky, except where blocked.
	got = warpRow("", stars, 6, func(x int) bool { return x == 2 })
	if stripANSI(got) != "⠂⠂ ⠂⠂⠂" {
		t.Fatalf("expected an open row with a blocked cell, got %q", stripANSI(got))
	}
}

// TestPixelWarpDump prints warp frames (rest / cruise / jump) for eyeballing:
//
//	DXH_PIXEL_DUMP=1 go test ./internal/tui -run TestPixelWarpDump -v
func TestPixelWarpDump(t *testing.T) {
	if os.Getenv("DXH_PIXEL_DUMP") == "" {
		t.Skip("set DXH_PIXEL_DUMP=1 to print warp frames")
	}
	m, _ := newPixelTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	m.pixelScene = pixel.Parse(os.Getenv("SCENE"))
	for _, st := range []struct {
		name string
		vel  float64
		ev   int
	}{{"rest", 0, 0}, {"cruise", 1.8, 0}, {"flat out", 3.2, 0}, {"warp jump", 2.4, pixel.EventTicks - 3}} {
		m.pix.Pos, m.pix.Vel, m.pix.Event = 900, st.vel, st.ev
		fmt.Printf("=== %s %s ===\n%s\n", m.pixelScene, st.name, stripANSI(m.View()))
	}
}

func TestWarpRowNeverWidensTrickyRows(t *testing.T) {
	skipPixelInShort(t)
	const width = 30
	stars := make([]string, width)
	for i := range stars {
		stars[i] = "⠂"
	}
	none := func(int) bool { return false }
	for _, line := range []string{
		"⚠️ done",
		"✔️ ok │ x",
		"👩‍💻 pairing",
		"  日本語のテキスト",
		"\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\   tail",
		"\x1b[1;38;5;81mbold\x1b[0m   ",
	} {
		out := warpRow(line, stars, width, none)
		if w := lipgloss.Width(out); w > width {
			t.Fatalf("warpRow widened %q to %d (> %d): %q", line, w, width, out)
		}
		if strings.TrimRight(unwarp(stripANSI(out)), " ") != strings.TrimRight(stripANSI(line), " ") {
			t.Fatalf("warpRow changed the text of %q: %q", line, stripANSI(out))
		}
	}
}

func TestPixelWarpHUDClickCyclesAndDockKeepsSky(t *testing.T) {
	skipPixelInShort(t)
	m, task := newPixelTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	snap, _ := m.mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "pixel", "blackhole")
	m.pix.Pos, m.pix.Vel = 300, 1.5
	_ = m.View()
	if !pixelShown(m) {
		t.Fatalf("expected a clickable pixel HUD")
	}
	// The dock (below the composer) must not blank the sky.
	m.dockTopY, m.dockEndY = 36, 37
	if !strings.ContainsFunc(stripANSI(m.composeWarp(m.viewChat())), isPixelRune) {
		t.Fatalf("expected the scene to stay while the dock is visible")
	}
	m.dockTopY, m.dockEndY = 0, -1
	_ = m.View()
	click(m, m.pixelStripX+1, m.pixelStripTopY)
	if want := pixel.Next(pixel.SceneHole); m.pixelScene != want {
		t.Fatalf("expected a HUD click to cycle blackhole → %s, got %q", want, m.pixelScene)
	}
}

func TestPixelCampfireAliasLandsOnEmbers(t *testing.T) {
	if got := pixel.Parse("campfire"); got != pixel.SceneEmbers {
		t.Fatalf("a saved \"campfire\" scene should land on embers, got %q", got)
	}
}

func TestPixelAmbientScenesDriftWhenIdleAndRespondToTyping(t *testing.T) {
	skipPixelInShort(t)
	for _, scene := range pixel.Scenes() {
		if !pixel.Drifts(scene) {
			continue
		}
		m, task := newPixelTestModel(t)
		m.Update(tea.WindowSizeMsg{Width: 184, Height: 44})
		snap, _ := m.mgr.Snapshot(task.ID)
		m.executeSlashCommand(snap, "pixel", string(scene))
		if m.pixelScene != scene || !strings.Contains(m.toast, "Enter") {
			t.Fatalf("%s: expected the scene and its toast, got %q / %q", scene, m.pixelScene, m.toast)
		}
		m.toast = ""
		m.pix.Pos, m.pix.Vel = 600, 0
		rest := m.View()
		if m.View() != rest {
			t.Fatalf("%s: frame changed without a tick", scene)
		}
		for i := 0; i < 250; i++ {
			m.stepPixelMotion()
		}
		if m.pix.Pos != 600 {
			t.Fatalf("%s: idle drift must not add distance", scene)
		}
		drifted := m.View()
		if drifted == rest {
			t.Fatalf("%s: expected a slow idle drift", scene)
		}
		for _, r := range "typing along" {
			m.insertInputRune(r)
		}
		m.toast = ""
		m.stepPixelMotion()
		if m.View() == drifted {
			t.Fatalf("%s: expected typing to move the scene", scene)
		}
		m.triggerPixelSendEvent()
		for i := 0; i < pixel.EventTicks; i++ {
			assertLayoutFits(t, string(scene)+" event", m.View(), 184, 44)
			m.stepPixelMotion()
		}
		if hud := stripANSI(m.warpHUD()); !strings.Contains(hud, "✦ "+pixel.Title(scene)) && !strings.Contains(hud, "✦ hyperspace") {
			t.Fatalf("%s: unexpected HUD %q", scene, hud)
		}
		for _, vel := range []float64{0, 2} {
			m.pix.Vel = vel
			if hud := strings.TrimSpace(stripANSI(m.warpHUD())); strings.HasSuffix(hud, "·") {
				t.Fatalf("%s: HUD readout is empty at vel=%.0f: %q", scene, vel, hud)
			}
		}
	}
}

func TestPixelDropdownLivePreview(t *testing.T) {
	skipPixelInShort(t)
	m, _ := newPixelTestModel(t)
	m.pixelScene = pixel.DefaultScene
	m.pixelArtOff = true // even when pixel art is off, browsing /pixel options previews live!
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 42})

	// 1. Filtering to "embers" previews the full-chat scene above without mutating saved state.
	m.inputRunes = []rune("/pixel emb")
	m.inputPos = len(m.inputRunes)
	m.slashCursor = 0
	m.slashHidden = false
	vEmbers := m.View()
	assertLayoutFits(t, "pixel-preview-embers-160x42", vEmbers, 160, 42)
	plainEmbers := stripANSI(vEmbers)
	if !strings.ContainsFunc(plainEmbers, isPixelRune) {
		t.Fatalf("expected live pixel preview of embers above composer")
	}
	if !strings.Contains(plainEmbers, "preview · Enter to keep") {
		t.Fatalf("expected preview HUD indicator while picking /pixel embers")
	}
	if m.pixelScene != pixel.DefaultScene || !m.pixelArtOff || m.pixelPreviewing {
		t.Fatalf("preview must not mutate saved pixel state (scene=%q off=%v previewing=%v)", m.pixelScene, m.pixelArtOff, m.pixelPreviewing)
	}

	// 2. Preview also works cleanly on narrower terminals (100x34).
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 34})
	m.inputRunes = []rune("/pixel po")
	m.inputPos = len(m.inputRunes)
	m.slashCursor = 0
	vPondNarrow := m.View()
	assertLayoutFits(t, "pixel-preview-pond-100x34", vPondNarrow, 100, 34)
	plainPondNarrow := stripANSI(vPondNarrow)
	if !strings.ContainsFunc(plainPondNarrow, isBrailleRune) || !strings.Contains(plainPondNarrow, "preview · Enter to keep") {
		t.Fatalf("expected live preview above composer on narrow terminal:\n%s", plainPondNarrow)
	}

	// 3. Pressing Esc closes the dropdown and immediately reverts to saved pixelArtOff=true.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	vAfterEsc := stripANSI(m.View())
	if strings.Contains(vAfterEsc, "preview · Enter to keep") {
		t.Fatalf("expected preview to stop after Esc")
	}
	if m.pixelScene != pixel.DefaultScene || !m.pixelArtOff {
		t.Fatalf("expected original settings preserved after Esc, got scene=%q off=%v", m.pixelScene, m.pixelArtOff)
	}

	// 4. Arrow navigation in /pixel dropdown nudges velocity so scenes animate while browsing.
	m.pix.Vel = 0
	m.inputRunes = []rune("/pixel ")
	m.inputPos = len(m.inputRunes)
	m.slashHidden = false
	m.slashCursor = 0
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.pix.Vel <= 0 {
		t.Fatalf("expected down arrow in /pixel dropdown to nudge preview motion, got vel=%v", m.pix.Vel)
	}
}

// The vending machine's weather follows the calendar day, even with the scene otherwise at rest.
func TestPixelVendingWeatherFollowsTheDay(t *testing.T) {
	skipPixelInShort(t)
	m, task := newPixelTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 184, Height: 46})
	snap, _ := m.mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "pixel", "vending")
	m.toast = ""
	seen := map[string]bool{}
	for d := range 3 {
		m.now = time.Date(2026, 12, 21+d, 12, 0, 0, 0, time.Local)
		view := m.View()
		assertLayoutFits(t, "pixel-vending-184x46", view, 184, 46)
		plain := stripANSI(view)
		if !strings.Contains(plain, "✦ vending") {
			t.Fatalf("expected the vending HUD:\n%s", plain)
		}
		want := []string{"rain", "snow", "blossom"}[d]
		if !strings.Contains(plain, want) {
			t.Fatalf("21+%d December should be %s:\n%s", d, want, plain)
		}
		seen[plain] = true
	}
	if len(seen) != 3 {
		t.Fatalf("three days drew %d pictures", len(seen))
	}
}

// Both trains can be picked by name and draw beside the chat, on a laptop's window and a big one.
func TestPixelTrainsShowInTheApp(t *testing.T) {
	skipPixelInShort(t)
	m, task := newPixelTestModel(t)
	for _, size := range [][2]int{{184, 46}, {333, 90}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		seen := map[string]bool{}
		for _, name := range []string{"train", "steam"} {
			snap, _ := m.mgr.Snapshot(task.ID)
			m.executeSlashCommand(snap, "pixel", name)
			m.toast = ""
			view := m.View()
			assertLayoutFits(t, "pixel-"+name, view, size[0], size[1])
			plain := stripANSI(view)
			if !strings.Contains(plain, "✦ "+name) || !strings.Contains(plain, "km/h") {
				t.Fatalf("%dx%d: expected the %s HUD:\n%s", size[0], size[1], name, plain)
			}
			seen[plain] = true
		}
		if len(seen) != 2 {
			t.Fatalf("%dx%d: the two trains drew the same picture", size[0], size[1])
		}
	}
}
