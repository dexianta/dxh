package tui

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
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
	m := NewModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task.ID
	m.now = now
	return m, task
}

func pixelShown(m *Model) bool {
	return m.pixelStripEndY >= m.pixelStripTopY && m.pixelStripEndX >= m.pixelStripX
}

func TestPixelScenesRenderExactSizeEverywhere(t *testing.T) {
	scenes := append([]pixelSceneKind(nil), pixelSceneOrder...)
	for _, sc := range scenes {
		for _, cols := range []int{24, 30, 36} {
			for _, pos := range []float64{0, 37, 333, 641, 1290, 1925, 2050, 2560, 2900, 3250} {
				for _, hour := range []float64{3, 6.5, 12, 18.5, 22} {
					for _, ev := range []int{0, 5, pixelEventTicks} {
						w := newPixelWorld(cols*2, pixelCanvasRows*4, sc, pos, 1.7, ev, pos-4, ev > 0, hour)
						palette := colorPalette(colorAccent, w.period())
						if ev == 5 {
							palette = monoPalette(colorAccent)
						}
						lines := w.draw().render(palette)
						if len(lines) != pixelCanvasRows {
							t.Fatalf("scene=%s cols=%d pos=%.0f: %d rows, want %d", sc, cols, pos, len(lines), pixelCanvasRows)
						}
						for i, ln := range lines {
							if got := lipgloss.Width(ln); got != cols {
								t.Fatalf("scene=%s cols=%d pos=%.0f hour=%.1f row=%d: width %d, want %d: %q", sc, cols, pos, hour, i, got, cols, stripANSI(ln))
							}
							if strings.ContainsRune(ln, 0x2800) {
								t.Fatalf("scene=%s row=%d: blank braille cell should render as a plain space", sc, i)
							}
						}
					}
				}
			}
		}
	}
}

func TestPixelSceneFreezesAtRestAndMovesWhenTyping(t *testing.T) {
	m, task := newPixelTestModel(t)
	snap, _ := m.mgr.Snapshot(task.ID)
	now := m.currentNow()
	for _, sc := range pixelSceneOrder {
		m.pixelScene = sc
		m.pixelPos, m.pixelVel, m.pixelEventTicks = 420, 0, 0
		m.pixelCache = pixelRenderCache{}
		first := strings.Join(m.renderPixelCanvas(snap, 36, pixelCanvasRows, now), "\n")
		for i := 0; i < 12; i++ {
			m.stepPixelMotion()
		}
		m.pixelCache = pixelRenderCache{}
		again := strings.Join(m.renderPixelCanvas(snap, 36, pixelCanvasRows, now), "\n")
		if first != again {
			t.Fatalf("scene=%s: frame changed while at rest", sc)
		}
		m.pixelVel = 2
		m.stepPixelMotion()
		m.stepPixelMotion()
		moved := strings.Join(m.renderPixelCanvas(snap, 36, pixelCanvasRows, now), "\n")
		if moved == first {
			t.Fatalf("scene=%s: frame did not change while moving", sc)
		}
	}
}

func TestPixelThrottlePhysicsCoastsToStop(t *testing.T) {
	m, _ := newPixelTestModel(t)
	if m.pixelVel != 0 || m.pixelPos != 0 {
		t.Fatalf("expected rest initially, got pos=%.2f vel=%.2f", m.pixelPos, m.pixelVel)
	}
	for _, r := range "typing powers the scene" {
		m.insertInputRune(r)
	}
	if m.pixelVel < 2 {
		t.Fatalf("expected typing to build speed, got vel=%.2f", m.pixelVel)
	}
	if m.pixelVel > pixelMaxVel {
		t.Fatalf("expected speed capped at %.1f, got %.2f", pixelMaxVel, m.pixelVel)
	}
	m.stepPixelMotion()
	mid := m.pixelPos
	if mid <= 0 {
		t.Fatalf("expected forward travel, got pos=%.2f", mid)
	}
	ticks := 0
	for m.pixelVel > 0 && ticks < 200 {
		m.stepPixelMotion()
		ticks++
	}
	if m.pixelVel != 0 {
		t.Fatalf("expected a complete stop, vel=%.3f", m.pixelVel)
	}
	if ticks < 12 {
		t.Fatalf("expected a gentle multi-second coast, stopped after %d ticks", ticks)
	}
	if m.pixelPos <= mid {
		t.Fatalf("expected the coast to carry it further (mid=%.2f final=%.2f)", mid, m.pixelPos)
	}
	stopped := m.pixelPos
	for i := 0; i < 10; i++ {
		m.stepPixelMotion()
	}
	if m.pixelPos != stopped {
		t.Fatalf("expected frozen position at rest, moved %.2f → %.2f", stopped, m.pixelPos)
	}

	// Enter: a surge plus a short-lived micro-event.
	m.triggerPixelSendEvent()
	if m.pixelEventTicks != pixelEventTicks || m.pixelVel < pixelSendBoost {
		t.Fatalf("expected send event + boost, got ticks=%d vel=%.2f", m.pixelEventTicks, m.pixelVel)
	}
	for i := 0; i < pixelEventTicks; i++ {
		m.stepPixelMotion()
	}
	if m.pixelEventTicks != 0 {
		t.Fatalf("expected micro-event to finish, %d ticks left", m.pixelEventTicks)
	}
}

func TestPixelSceneNeverCoversProse(t *testing.T) {
	m, _ := newPixelTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	on := m.View()
	if !pixelShown(m) {
		t.Fatalf("expected the scene in the open right column at 160x40")
	}
	floatX := m.pixelStripX
	proseEnd := m.chatProseEndY
	rect := [4]int{m.pixelStripX, m.pixelStripEndX, m.pixelStripTopY, m.pixelStripEndY}
	if rect[1]-rect[0]+1 != m.floatingBoxWidth() {
		t.Fatalf("expected canvas width %d, got %d", m.floatingBoxWidth(), rect[1]-rect[0]+1)
	}
	if rect[2] <= m.sidebarEndY || (m.tipEndY >= m.tipTopY && rect[2] <= m.tipEndY) {
		t.Fatalf("expected the scene below the Sessions box / tip card, got top=%d sidebarEnd=%d tipEnd=%d", rect[2], m.sidebarEndY, m.tipEndY)
	}
	if rect[3] >= m.chatComposerTopY-1 || rect[3] > proseEnd {
		t.Fatalf("expected the scene above the composer within prose rows, got end=%d composer=%d proseEnd=%d", rect[3], m.chatComposerTopY, proseEnd)
	}

	m.pixelArtOff = true
	off := m.View()
	if pixelShown(m) {
		t.Fatalf("expected no scene with pixel art off")
	}
	if m.chatProseEndY != proseEnd {
		t.Fatalf("pixel scene changed the prose layout: proseEnd %d vs %d", proseEnd, m.chatProseEndY)
	}
	onLines, offLines := strings.Split(on, "\n"), strings.Split(off, "\n")
	if len(onLines) != len(offLines) {
		t.Fatalf("pixel scene changed the line count: %d vs %d", len(onLines), len(offLines))
	}
	for y := range onLines {
		a := strings.TrimRight(clipANSIWidth(stripANSI(onLines[y]), floatX-1), " ")
		b := strings.TrimRight(clipANSIWidth(stripANSI(offLines[y]), floatX-1), " ")
		if a != b {
			t.Fatalf("row %d left of the scene differs with pixel on:\n on: %q\noff: %q", y, a, b)
		}
		if y >= rect[2] && y <= rect[3] {
			if w := lipgloss.Width(strings.TrimRight(stripANSI(offLines[y]), " ")); w > floatX-2 {
				t.Fatalf("row %d had prose reaching col %d under the scene (floatX=%d)", y, w, floatX)
			}
		}
	}
	assertLayoutFits(t, "pixel 160x40", on, 160, 40)
}

func TestPixelOverlayRefusesNonBlankRows(t *testing.T) {
	m, task := newPixelTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	snap, _ := m.mgr.Snapshot(task.ID)
	lines := make([]string, 30)
	for i := range lines {
		lines[i] = strings.Repeat(" ", 160)
	}
	floatW := m.floatingBoxWidth()
	floatX := 160 - floatW - 1

	m.clearPixelCanvasRect()
	m.overlayPixelScene(append([]string(nil), lines...), snap, floatX, floatW, 5, 25, nil)
	if !pixelShown(m) || m.pixelStripTopY != 25-pixelCanvasRows || m.pixelStripEndY != 25 {
		t.Fatalf("expected bottom-anchored scene rows %d..25 with caption, got %d..%d", 25-pixelCanvasRows, m.pixelStripTopY, m.pixelStripEndY)
	}

	// One long prose row inside the target area → nothing is drawn at all.
	blocked := append([]string(nil), lines...)
	blocked[22] = strings.Repeat("x", floatX) + strings.Repeat(" ", 160-floatX)
	snapshot := append([]string(nil), blocked...)
	m.clearPixelCanvasRect()
	m.overlayPixelScene(blocked, snap, floatX, floatW, 5, 25, nil)
	if pixelShown(m) {
		t.Fatalf("expected no scene when prose reaches into the right column")
	}
	for i := range blocked {
		if blocked[i] != snapshot[i] {
			t.Fatalf("row %d was modified despite the scene being refused", i)
		}
	}

	// Tight space: drop the caption first, then hide entirely.
	m.clearPixelCanvasRect()
	m.overlayPixelScene(append([]string(nil), lines...), snap, floatX, floatW, 20, 25, nil)
	if !pixelShown(m) || m.pixelStripEndY-m.pixelStripTopY+1 != pixelCanvasRows {
		t.Fatalf("expected caption-less scene in exactly %d rows, got %d..%d", pixelCanvasRows, m.pixelStripTopY, m.pixelStripEndY)
	}
	m.clearPixelCanvasRect()
	m.overlayPixelScene(append([]string(nil), lines...), snap, floatX, floatW, 21, 25, nil)
	if pixelShown(m) {
		t.Fatalf("expected no scene when fewer than %d rows are free", pixelCanvasRows)
	}
}

func TestPixelLayoutGatingClickHoverAndPersistence(t *testing.T) {
	m, task := newPixelTestModel(t)
	for _, sz := range []struct {
		w, h      int
		wantShown bool
	}{
		{120, 40, false}, // Sessions box collapses to a badge below 140 cols: no open column
		{160, 16, false}, // too short for the scene below the Sessions box
		{160, 40, true},
		{184, 44, true},
	} {
		m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("pixel %dx%d", sz.w, sz.h), view, sz.w, sz.h)
		if pixelShown(m) != sz.wantShown {
			t.Fatalf("%dx%d: scene shown=%v, want %v (rect x=%d..%d y=%d..%d)", sz.w, sz.h, pixelShown(m), sz.wantShown, m.pixelStripX, m.pixelStripEndX, m.pixelStripTopY, m.pixelStripEndY)
		}
	}

	// Competing UI hides it: a focused sidebar.
	m.sidebarFocused = true
	_ = m.View()
	if pixelShown(m) {
		t.Fatalf("expected the scene hidden while the sidebar is focused")
	}
	m.sidebarFocused = false
	_ = m.View()
	if !pixelShown(m) {
		t.Fatalf("expected the scene back once the sidebar is unfocused")
	}

	// Hover shows a pointer and a hint in the caption.
	cx, cy := m.pixelStripX+4, m.pixelStripTopY+2
	m.updateMouseHover(cx, cy)
	if !m.pixelHovered {
		t.Fatalf("expected hover state over the canvas")
	}
	if view := stripANSI(m.View()); !strings.Contains(view, "click ↻ runner") {
		t.Fatalf("expected hover hint in the caption:\n%s", view)
	}
	m.updateMouseHover(m.pixelStripX-3, cy)
	if m.pixelHovered {
		t.Fatalf("expected no hover left of the canvas")
	}

	// A click on the same rows but left of the canvas is not a canvas click.
	if m.pixelScene != pixelSceneJourney {
		t.Fatalf("expected default scene journey, got %q", m.pixelScene)
	}
	m.Update(tea.MouseMsg{X: 10, Y: cy, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.pixelScene != pixelSceneJourney {
		t.Fatalf("click outside the canvas switched scene to %q", m.pixelScene)
	}
	_ = m.View()
	m.Update(tea.MouseMsg{X: cx, Y: m.pixelStripTopY + 1, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.pixelScene != pixelSceneRunner {
		t.Fatalf("expected click to cycle journey → runner, got %q", m.pixelScene)
	}

	// /pixel off hides and persists; the scene choice persists too.
	snap, _ := m.mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "pixel", "off")
	_ = m.View()
	if !m.pixelArtOff || pixelShown(m) {
		t.Fatalf("expected /pixel off to hide the scene")
	}
	if again := NewModel(m.mgr); !again.pixelArtOff || again.pixelScene != pixelSceneRunner {
		t.Fatalf("expected off + runner to persist, got off=%v scene=%q", again.pixelArtOff, again.pixelScene)
	}
	m.executeSlashCommand(snap, "pixel", "train")
	if m.pixelArtOff || m.pixelScene != pixelSceneTrain {
		t.Fatalf("expected /pixel train to enable the train, got off=%v scene=%q", m.pixelArtOff, m.pixelScene)
	}
	if again := NewModel(m.mgr); again.pixelArtOff || again.pixelScene != pixelSceneTrain {
		t.Fatalf("expected on + train to persist, got off=%v scene=%q", again.pixelArtOff, again.pixelScene)
	}
	m.executeSlashCommand(snap, "pixel", "nonsense")
	if m.pixelScene != pixelSceneTrain || m.pixelArtOff {
		t.Fatalf("bad /pixel arg must not change state")
	}
}

func TestPixelSceneCycleCoversEveryScene(t *testing.T) {
	seen := map[pixelSceneKind]bool{}
	s := pixelSceneJourney
	for i := 0; i < len(pixelSceneOrder); i++ {
		seen[s] = true
		if got := parsePixelScene(string(s)); got != s {
			t.Fatalf("parsePixelScene(%q) = %q", s, got)
		}
		if pixelSceneTitle(s) == "" {
			t.Fatalf("scene %q has no title", s)
		}
		s = nextPixelScene(s)
	}
	if s != pixelSceneJourney || len(seen) != len(pixelSceneOrder) {
		t.Fatalf("cycle should visit all %d scenes and return to journey, visited %d ending at %q", len(pixelSceneOrder), len(seen), s)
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

	m := NewModel(mgr)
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
		"[on|off|color|mono|<scene>]",
		"journey",
		"runner",
		"Your typing powers the scene",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in Tab-expanded /pixel dropdown:\n%s", want, view)
		}
	}

	// Filter subcommands by typing "fa" -> narrows to "factory", then Enter executes "/pixel factory"!
	for _, r := range "fa" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.pixelScene != pixelSceneFactory {
		t.Fatalf("expected Enter on filtered '/pixel fa' to switch scene to factory, got %q", m.pixelScene)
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

// TestPixelDump prints scenes as raw dot grids + braille for eyeballing compositions:
//
//	DXH_PIXEL_DUMP=1 SCENE=boat go test ./internal/tui -run TestPixelDump -v
func TestPixelDump(t *testing.T) {
	if os.Getenv("DXH_PIXEL_DUMP") == "" {
		t.Skip("set DXH_PIXEL_DUMP=1 to print scene frames")
	}
	scene := parsePixelScene(os.Getenv("SCENE"))
	for _, s := range []struct {
		name     string
		pos, vel float64
		ev       int
		hour     float64
	}{{"rest", 0, 0, 0, 14}, {"cruise", 140, 1.8, 0, 18.2}, {"fast", 260, 3.2, 0, 22}, {"event", 300, 2.4, 9, 10}} {
		c := newPixelWorld(72, pixelCanvasRows*4, scene, s.pos, s.vel, s.ev, s.pos, false, s.hour).draw()
		fmt.Printf("=== %s %s ===\n%s", scene, s.name, c.asciiDots())
		for _, ln := range c.render(monoPalette(colorAccent)) {
			fmt.Println(stripANSISimple(ln) + "|")
		}
	}
}

// TestPixelPreviewPNG renders every scene at day / dusk / night (and mono) as PNG previews of
// the coloured braille, for eyeballing palettes:
//
//	DXH_PIXEL_PNG=/tmp/px go test ./internal/tui -run TestPixelPreviewPNG
func TestPixelPreviewPNG(t *testing.T) {
	dir := os.Getenv("DXH_PIXEL_PNG")
	if dir == "" {
		t.Skip("set DXH_PIXEL_PNG=<dir> to write PNG previews")
	}
	hero := colorCodex
	type shot struct {
		name     string
		pos, vel float64
		hour     float64
		mono     bool
	}
	shots := []shot{{"day", 150, 1.6, 13, false}, {"dusk", 150, 1.6, 18.4, false}, {"night", 150, 1.6, 22, false}, {"mono", 150, 1.6, 18.4, true}}
	var rows []*image.RGBA
	scenes := 0
	for _, sc := range pixelSceneOrder {
		if isSpaceScene(sc) {
			continue
		}
		scenes++
		for _, sh := range shots {
			pos := sh.pos
			if sc == pixelSceneJourney {
				pos = 1500 // out at sea
			}
			w := newPixelWorld(72, pixelCanvasRows*4, sc, pos, sh.vel, 0, pos, true, sh.hour)
			c := w.draw()
			pal := colorPalette(hero, w.period())
			if sh.mono {
				pal = monoPalette(hero)
			}
			rows = append(rows, canvasPNG(c, pal))
		}
	}
	// Grid: one row per scene, one column per shot.
	const gap = 6
	cw, ch := rows[0].Bounds().Dx(), rows[0].Bounds().Dy()
	cols := len(shots)
	out := image.NewRGBA(image.Rect(0, 0, cols*(cw+gap)+gap, scenes*(ch+gap)+gap))
	draw.Draw(out, out.Bounds(), &image.Uniform{color.RGBA{0x0D, 0x11, 0x17, 0xFF}}, image.Point{}, draw.Src)
	for i, img := range rows {
		x := gap + (i%cols)*(cw+gap)
		y := gap + (i/cols)*(ch+gap)
		draw.Draw(out, image.Rect(x, y, x+cw, y+ch), img, image.Point{}, draw.Src)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Warp: rest, cruise and flat out, as full-width strips.
	var warps []*image.RGBA
	for _, v := range []float64{0, 1.8, 2.5, 3.2} {
		wc := newDotCanvas(200, 80)
		drawWarpField(wc, 900, v, 0)
		warps = append(warps, canvasPNG(wc, colorPalette(hero, periodNight)))
	}
	ww, wh := warps[0].Bounds().Dx(), warps[0].Bounds().Dy()
	wimg := image.NewRGBA(image.Rect(0, 0, ww+2*gap, len(warps)*(wh+gap)+gap))
	draw.Draw(wimg, wimg.Bounds(), &image.Uniform{color.RGBA{0x0D, 0x11, 0x17, 0xFF}}, image.Point{}, draw.Src)
	for i, img := range warps {
		y := gap + i*(wh+gap)
		draw.Draw(wimg, image.Rect(gap, y, gap+ww, y+wh), img, image.Point{}, draw.Src)
	}
	// Orbit and black hole: rest, cruise, and the Enter flourish, on a wide sky.
	for _, sc := range spaceScenesForTest() {
		if sc == pixelSceneWarp {
			continue
		}
		var shots []*image.RGBA
		for _, st := range []struct {
			pos, vel float64
			ev       int
		}{{300, 0, 0}, {300, 2.2, 0}, {300, 2.4, pixelEventTicks - 7}} {
			sc2 := newDotCanvas(240, 144)
			an := spaceAnchor{cx: 150, cy: 76, r: 84, top: 8, bottom: 144, chatTop: 8, chatBottom: 144}
			drawSpaceSceneForTest(sc2, sc, an, st.pos, st.vel, st.ev)
			shots = append(shots, canvasPNG(sc2, colorPalette(hero, periodNight)))
		}
		sw, sh := shots[0].Bounds().Dx(), shots[0].Bounds().Dy()
		simg := image.NewRGBA(image.Rect(0, 0, len(shots)*(sw+gap)+gap, sh+2*gap))
		draw.Draw(simg, simg.Bounds(), &image.Uniform{color.RGBA{0x0D, 0x11, 0x17, 0xFF}}, image.Point{}, draw.Src)
		for i, img := range shots {
			x := gap + i*(sw+gap)
			draw.Draw(simg, image.Rect(x, gap, x+sw, gap+sh), img, image.Point{}, draw.Src)
		}
		sf, err := os.Create(dir + "/pixel_" + string(sc) + ".png")
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(sf, simg); err != nil {
			t.Fatal(err)
		}
		sf.Close()
	}
	wf, err := os.Create(dir + "/pixel_warp.png")
	if err != nil {
		t.Fatal(err)
	}
	defer wf.Close()
	if err := png.Encode(wf, wimg); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(dir + "/pixel_scenes.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, out); err != nil {
		t.Fatal(err)
	}
}

// canvasPNG paints each lit braille dot as a round pip in its cell's dark-theme colour.
func canvasPNG(c *dotCanvas, pal func(uint8, pixelMat) lipgloss.TerminalColor) *image.RGBA {
	const cellW, cellH = 8, 16
	cols, rows := (c.w+1)/2, (c.h+3)/4
	img := image.NewRGBA(image.Rect(0, 0, cols*cellW, rows*cellH))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{0x0D, 0x11, 0x17, 0xFF}}, image.Point{}, draw.Src)
	for row := 0; row < rows; row++ {
		for col := 0; col < cols; col++ {
			bits, ink, mat := c.cell(col, row)
			if bits == 0 {
				continue
			}
			ac, _ := pal(ink, mat).(lipgloss.AdaptiveColor)
			v, _ := strconv.ParseUint(strings.TrimPrefix(ac.Dark, "#"), 16, 32)
			rgb := color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 0xFF}
			for dy := 0; dy < 4; dy++ {
				for dx := 0; dx < 2; dx++ {
					if bits&brailleBits[dy][dx] == 0 {
						continue
					}
					cx, cy := col*cellW+dx*4+2, row*cellH+dy*4+2
					for py := -1; py <= 1; py++ {
						for px := -1; px <= 1; px++ {
							if px*px+py*py <= 1 {
								img.Set(cx+px, cy+py, rgb)
							}
						}
					}
				}
			}
		}
	}
	return img
}

func TestPixelColorAndMonoPersistAndDiffer(t *testing.T) {
	m, task := newPixelTestModel(t)
	if m.pixelMono {
		t.Fatalf("expected full colour by default")
	}
	// Resolve each cell's colour directly (tests have no colour TTY, so ANSI is stripped).
	distinct := func(pal func(uint8, pixelMat) lipgloss.TerminalColor, c *dotCanvas) map[string]bool {
		seen := map[string]bool{}
		for row := 0; row < pixelCanvasRows; row++ {
			for col := 0; col < 36; col++ {
				if bits, ink, mat := c.cell(col, row); bits != 0 {
					ac, _ := pal(ink, mat).(lipgloss.AdaptiveColor)
					seen[ac.Dark] = true
				}
			}
		}
		return seen
	}
	for _, sc := range pixelSceneOrder {
		w := newPixelWorld(72, pixelCanvasRows*4, sc, 150, 1.6, 0, 150, true, 18.4)
		c := w.draw()
		col := distinct(colorPalette(colorCodex, w.period()), c)
		mono := distinct(monoPalette(colorCodex), c)
		if len(col) < 6 || len(col) <= len(mono) {
			t.Fatalf("scene=%s: expected a rich colour palette (%d colours) beyond mono (%d)", sc, len(col), len(mono))
		}
		for hex := range mono {
			switch hex {
			case colorCodex.Dark, colorSubtle.Dark, colorDim.Dark, colorMuted.Dark, colorBright.Dark:
			default:
				t.Fatalf("scene=%s: mono leaked colour %s", sc, hex)
			}
		}
	}
	if got := shadeHex("#FFFFFF", 0.5); got != "#808080" {
		t.Fatalf("shadeHex: got %s", got)
	}

	snap, _ := m.mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "pixel", "mono")
	if !m.pixelMono || m.pixelArtOff {
		t.Fatalf("expected /pixel mono to switch to mono (mono=%v off=%v)", m.pixelMono, m.pixelArtOff)
	}
	if again := NewModel(m.mgr); !again.pixelMono {
		t.Fatalf("expected mono to persist across restart")
	}
	_ = m.renderPixelCanvas(snap, 36, pixelCanvasRows, m.currentNow())
	if !m.pixelCache.key.mono {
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

// unwarp blanks every braille star so a warp frame can be compared with the plain frame.
func unwarp(s string) string {
	return strings.Map(func(r rune) rune {
		if isBrailleRune(r) {
			return ' '
		}
		return r
	}, s)
}

func TestPixelWarpFillsBlankSpaceOnly(t *testing.T) {
	for _, scene := range spaceScenesForTest() {
		for _, sz := range []struct{ w, h int }{{184, 44}, {160, 40}, {100, 30}} {
			checkSpaceSceneFrame(t, scene, sz.w, sz.h)
		}
	}
}

func checkSpaceSceneFrame(t *testing.T, scene pixelSceneKind, w, h int) {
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
		m.pixelPos, m.pixelVel = 240, 2.4
		frame := m.View()
		assertLayoutFits(t, fmt.Sprintf("warp %dx%d", sz.w, sz.h), frame, sz.w, sz.h)
		warp := strings.Split(stripANSI(frame), "\n")
		if scene == pixelSceneRadar { // radar writes session names beside blips, in blank space
			for y := range warp {
				if y >= len(plain) {
					break
				}
				wr, pr := []rune(warp[y]), []rune(plain[y])
				for _, b := range m.radarBlips() {
					name := []rune(radarName(b.name))
					for x := 0; x+len(name) <= len(wr); x++ {
						if string(wr[x:x+len(name)]) != string(name) {
							continue
						}
						blank := true
						for k := x; k < x+len(name) && k < len(pr); k++ {
							if pr[k] != ' ' {
								blank = false
							}
						}
						if blank {
							for k := x; k < x+len(name); k++ {
								wr[k] = ' '
							}
						}
					}
				}
				warp[y] = string(wr)
			}
		}
		if len(warp) != len(plain) {
			t.Fatalf("%dx%d: warp changed the line count %d → %d", sz.w, sz.h, len(plain), len(warp))
		}
		stars := 0
		for y := range warp {
			if strings.TrimRight(unwarp(warp[y]), " ") != strings.TrimRight(plain[y], " ") &&
				!(y == m.pixelStripTopY && m.pixelStripEndY == y) {
				t.Fatalf("%dx%d row %d: text changed under the starfield:\nplain: %q\n warp: %q", sz.w, sz.h, y, plain[y], warp[y])
			}
			runes := []rune(warp[y])
			for x, r := range runes {
				if !isBrailleRune(r) {
					continue
				}
				stars++
				if y < 2 || y > m.chatProseEndY {
					t.Fatalf("%dx%d: star outside the chat area at row %d", sz.w, sz.h, y)
				}
				if m.sidebarEndY >= m.sidebarTopY && y >= m.sidebarTopY && y <= m.sidebarEndY && x >= m.sidebarX-1 && x <= m.sidebarEndX+1 {
					t.Fatalf("%dx%d: star inside the Sessions box at %d,%d", sz.w, sz.h, x, y)
				}
				if m.tipEndY >= m.tipTopY && y >= m.tipTopY && y <= m.tipEndY && x >= m.tipX-1 && x <= m.tipEndX+1 {
					t.Fatalf("%dx%d: star inside the tip card at %d,%d", sz.w, sz.h, x, y)
				}
				for _, nx := range []int{x - 1, x + 1} {
					if nx >= 0 && nx < len(runes) && runes[nx] != ' ' && !isBrailleRune(runes[nx]) {
						t.Fatalf("%dx%d row %d: star touching text at col %d: %q", sz.w, sz.h, y, x, warp[y])
					}
				}
			}
		}
		if stars < 20 {
			t.Fatalf("%s %dx%d: expected a starfield, found %d stars", scene, sz.w, sz.h, stars)
		}
		hudText := warp[m.pixelStripTopY]
		hudOK := strings.Contains(hudText, "✦ "+pixelSceneTitle(scene)) || (scene == pixelSceneWarp && strings.Contains(hudText, "✦ hyperspace"))
		if !pixelShown(m) || !hudOK {
			t.Fatalf("%s %dx%d: expected the HUD in the bottom-right corner", scene, sz.w, sz.h)
		}
		// The band between the prose and the Sessions box is open sky too (not "between words").
		if scene == pixelSceneWarp && sz.w >= 160 && m.sidebarEndY >= m.sidebarTopY {
			upper := 0
			for y := m.sidebarTopY; y <= m.tipEndY && y < len(warp); y++ {
				for x, r := range []rune(warp[y]) {
					if isBrailleRune(r) && x < m.sidebarX-1 && x > 100 {
						upper++
					}
				}
			}
			if upper == 0 {
				t.Fatalf("%dx%d: expected stars beside the Sessions box / tip card", sz.w, sz.h)
			}
		}
	}
}

func TestPixelWarpSpeedFollowsTypingAndFreezesAtRest(t *testing.T) {
	m, task := newPixelTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	snap, _ := m.mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "pixel", "warp")
	m.toast = ""

	// Holding: no new frame between ticks, distance doesn't grow, but the stars keep a very
	// slow drift — no streaks, and far slower than flying.
	m.pixelPos, m.pixelVel = 500, 0
	rest := m.View()
	if m.View() != rest {
		t.Fatalf("expected a stable frame between ticks")
	}
	for i := 0; i < 150; i++ {
		m.stepPixelMotion()
	}
	if m.pixelPos != 500 {
		t.Fatalf("idle drift must not add distance, pos=%.2f", m.pixelPos)
	}
	if m.View() == rest {
		t.Fatalf("expected a slow drift while holding")
	}
	if cruisePace := 2.0; warpIdleDrift > cruisePace*0.1 {
		t.Fatalf("idle drift (%.2f dots/tick) should be under a tenth of a cruising pace", warpIdleDrift)
	}
	idle := newDotCanvas(300, 120)
	drawWarpField(idle, 500, 0, 0)
	cruise := newDotCanvas(300, 120)
	drawWarpField(cruise, 500, 2, 0)
	count := func(c *dotCanvas) (n int) {
		for _, k := range c.ink {
			if k != inkNone {
				n++
			}
		}
		return n
	}
	if count(idle)*2 > count(cruise) {
		t.Fatalf("expected point stars while holding (idle=%d cruise=%d dots)", count(idle), count(cruise))
	}

	// Typing faster flies forward faster: more travel per tick, and longer streaks.
	streakDots := func(vel float64) int {
		c := newDotCanvas(200, 120)
		drawWarpField(c, 500, vel, 0)
		n := 0
		for _, k := range c.ink {
			if k != inkNone {
				n++
			}
		}
		return n
	}
	if slow, fast := streakDots(0.6), streakDots(3); fast <= slow {
		t.Fatalf("expected longer streaks at higher speed (slow=%d fast=%d)", slow, fast)
	}
	m.pixelVel = 0
	for _, r := range "go" {
		m.insertInputRune(r)
	}
	slowVel := m.pixelVel
	for _, r := range "faster faster faster" {
		m.insertInputRune(r)
	}
	if m.pixelVel <= slowVel {
		t.Fatalf("expected more typing to raise speed (%.2f → %.2f)", slowVel, m.pixelVel)
	}
	before := m.View()
	m.stepPixelMotion()
	if m.View() == before {
		t.Fatalf("expected the starfield to move while typing")
	}

	// Enter: a warp jump.
	m.triggerPixelSendEvent()
	if m.pixelEventTicks != pixelEventTicks {
		t.Fatalf("expected a warp jump on send")
	}
	// Gating: a focused sidebar hides the field.
	m.sidebarFocused = true
	if strings.ContainsFunc(stripANSI(m.View()), isBrailleRune) {
		t.Fatalf("expected no starfield while the sidebar is focused")
	}
}

func TestWarpRowKeepsStyledAndInteriorCells(t *testing.T) {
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
	m.pixelScene = parsePixelScene(os.Getenv("SCENE"))
	if !isSpaceScene(m.pixelScene) {
		m.pixelScene = pixelSceneWarp
	}
	for _, st := range []struct {
		name string
		vel  float64
		ev   int
	}{{"rest", 0, 0}, {"cruise", 1.8, 0}, {"flat out", 3.2, 0}, {"warp jump", 2.4, pixelEventTicks - 3}} {
		m.pixelPos, m.pixelVel, m.pixelEventTicks = 900, st.vel, st.ev
		fmt.Printf("=== %s %s ===\n%s\n", m.pixelScene, st.name, stripANSI(m.View()))
	}
}

func TestWarpRowNeverWidensTrickyRows(t *testing.T) {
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
	m, task := newPixelTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	snap, _ := m.mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "pixel", "warp")
	m.pixelPos, m.pixelVel = 300, 1.5
	_ = m.View()
	if !pixelShown(m) {
		t.Fatalf("expected a clickable warp HUD")
	}
	// The dock (below the composer) must not blank the sky.
	m.dockTopY, m.dockEndY = 36, 37
	if !strings.ContainsFunc(stripANSI(m.composeWarp(m.viewChat())), isBrailleRune) {
		t.Fatalf("expected the starfield to stay while the dock is visible")
	}
	m.dockTopY, m.dockEndY = 0, -1
	_ = m.View()
	m.Update(tea.MouseMsg{X: m.pixelStripX + 1, Y: m.pixelStripTopY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if want := nextPixelScene(pixelSceneWarp); m.pixelScene != want {
		t.Fatalf("expected a HUD click to cycle warp → %s, got %q", want, m.pixelScene)
	}
}

func TestPixelOrbitAndBlackHoleTurnWithTypingAndFreezeAtRest(t *testing.T) {
	for _, scene := range []pixelSceneKind{pixelSceneDisco} {
		m, task := newPixelTestModel(t)
		m.Update(tea.WindowSizeMsg{Width: 184, Height: 44})
		snap, _ := m.mgr.Snapshot(task.ID)
		m.executeSlashCommand(snap, "pixel", string(scene))
		m.toast = ""
		m.pixelPos, m.pixelVel = 700, 0
		rest := m.View()
		for i := 0; i < 8; i++ {
			m.stepPixelMotion()
		}
		if m.View() != rest {
			t.Fatalf("%s: expected a frozen sky at rest", scene)
		}
		for _, r := range "spin it up" {
			m.insertInputRune(r)
		}
		m.toast = ""
		m.stepPixelMotion()
		if m.View() == rest {
			t.Fatalf("%s: expected motion while typing", scene)
		}
		m.triggerPixelSendEvent() // comet / jets must render without trouble
		assertLayoutFits(t, string(scene)+" event", m.View(), 184, 44)
	}
	if got := parsePixelScene("orbit"); got != pixelSceneEuropa {
		t.Fatalf("a saved \"orbit\" scene should land on europa, got %q", got)
	}
}

func TestPixelWarpHyperspaceKicksInOnlyAtHighSpeed(t *testing.T) {
	if b := warpBoost(1.5, 0); b != 0 {
		t.Fatalf("expected no hyperspace at a normal pace, boost=%.2f", b)
	}
	if b := warpBoost(pixelMaxVel, 0); b < 0.99 {
		t.Fatalf("expected full hyperspace flat out, boost=%.2f", b)
	}
	if b := warpBoost(0, pixelEventTicks/2); b < 0.5 {
		t.Fatalf("expected a warp jump to punch into hyperspace, boost=%.2f", b)
	}
	// The tunnel strips add structure on top of the stars only at speed.
	dots := func(vel float64) int {
		c := newDotCanvas(300, 120)
		drawHyperspaceStrips(c, 150, 60, 300*0.17, 2.3, warpBoost(vel, 0))
		n := 0
		for _, k := range c.ink {
			if k != inkNone {
				n++
			}
		}
		return n
	}
	if slow, fast := dots(1.5), dots(pixelMaxVel); slow != 0 || fast < 100 {
		t.Fatalf("expected strips only at high speed (slow=%d fast=%d)", slow, fast)
	}
	m, _ := newPixelTestModel(t)
	m.pixelScene, m.pixelVel = pixelSceneWarp, pixelMaxVel
	if hud := stripANSI(m.warpHUD()); !strings.Contains(hud, "hyperspace") {
		t.Fatalf("expected the HUD to say hyperspace flat out, got %q", hud)
	}
	m.pixelVel = 1.2
	if hud := stripANSI(m.warpHUD()); !strings.Contains(hud, "✦ warp") {
		t.Fatalf("expected the HUD to say warp at cruise, got %q", hud)
	}
}

// spaceScenesForTest lists every scene drawn behind the whole chat.
func spaceScenesForTest() []pixelSceneKind {
	var out []pixelSceneKind
	for _, s := range pixelSceneOrder {
		if isSpaceScene(s) {
			out = append(out, s)
		}
	}
	return out
}

// drawSpaceSceneForTest renders one space scene onto c without a Model (life gets a fresh soup).
func drawSpaceSceneForTest(c *dotCanvas, sc pixelSceneKind, an spaceAnchor, pos, vel float64, ev int) {
	st := ambientState{pos: pos, drift: 30, vel: vel, event: ev, eventPos: pos}
	switch sc {
	case pixelSceneEuropa:
		drawEuropaField(c, an, st)
	case pixelSceneHole:
		drawBlackHoleField(c, an, st)
	case pixelSceneDisco:
		drawDiscoField(c, an, pos, vel, ev)
	case pixelSceneNeon:
		drawNeonField(c, an, st)
	case pixelSceneRain:
		drawRainField(c, an, st)
	case pixelSceneCurrents:
		drawCurrentsField(c, an, st)
	case pixelSceneAurora:
		drawAuroraField(c, an, st)
	case pixelSceneFireflies:
		drawFirefliesField(c, an, st)
	case pixelSceneSnow:
		drawSnowField(c, an, st)
	case pixelSceneRadar:
		drawRadarField(c, an, st, []radarBlip{{id: "a", name: "dxh", state: 1}, {id: "b", name: "api", state: 2}, {id: "c", name: "docs"}})
	case pixelSceneLife:
		l := &lifeState{w: c.w / lifeCell, h: c.h / lifeCell}
		l.cells = make([]uint8, l.w*l.h)
		l.soup(0, 0, l.w, l.h, 0.16, 7)
		for i := 0; i < int(pos/lifeGenDots)%40+5; i++ {
			l.step()
		}
		drawLifeField(c, l)
	case pixelSceneGalaxy:
		drawGalaxyField(c, an, st)
	default:
		drawWarpField(c, pos, vel, ev)
	}
}

func TestPixelAmbientScenesDriftWhenIdleAndRespondToTyping(t *testing.T) {
	for _, scene := range spaceScenesForTest() {
		if !sceneDrifts(scene) {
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
		m.pixelPos, m.pixelVel = 600, 0
		rest := m.View()
		if m.View() != rest {
			t.Fatalf("%s: frame changed without a tick", scene)
		}
		for i := 0; i < 250; i++ {
			m.stepPixelMotion()
		}
		if m.pixelPos != 600 {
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
		for i := 0; i < pixelEventTicks; i++ {
			assertLayoutFits(t, string(scene)+" event", m.View(), 184, 44)
			m.stepPixelMotion()
		}
		if hud := stripANSI(m.warpHUD()); !strings.Contains(hud, "✦ "+pixelSceneTitle(scene)) && !strings.Contains(hud, "✦ hyperspace") {
			t.Fatalf("%s: unexpected HUD %q", scene, hud)
		}
		for _, vel := range []float64{0, 2} {
			m.pixelVel = vel
			if hud := strings.TrimSpace(stripANSI(m.warpHUD())); strings.HasSuffix(hud, "·") {
				t.Fatalf("%s: HUD readout is empty at vel=%.0f: %q", scene, vel, hud)
			}
		}
	}
}

func TestPixelLifeSeedsFromKeystrokesAndEvolves(t *testing.T) {
	m, task := newPixelTestModel(t)
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	snap, _ := m.mgr.Snapshot(task.ID)
	m.executeSlashCommand(snap, "pixel", "life")
	_ = m.View()
	if m.life == nil || m.life.alive() == 0 {
		t.Fatalf("expected an initial soup")
	}
	gen0, seeded0 := m.life.gen, m.life.seeded
	for _, r := range "seed some cells please" {
		m.insertInputRune(r)
	}
	for i := 0; i < 5; i++ {
		m.stepPixelMotion()
	}
	_ = m.View()
	if m.life.seeded <= seeded0 {
		t.Fatalf("expected keystrokes to seed cells (%d → %d)", seeded0, m.life.seeded)
	}
	if m.life.gen <= gen0 {
		t.Fatalf("expected typing to advance generations (%d → %d)", gen0, m.life.gen)
	}
}
