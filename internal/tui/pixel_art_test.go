package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestPixelCanvasAndSpritesDimensions(t *testing.T) {
	harnesses := []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude, ""}
	moods := []buddyMood{moodIdle, moodTyping, moodWorking, moodNeedsInput, moodError}
	for _, h := range harnesses {
		for _, mood := range moods {
			for lvl := 0; lvl <= 5; lvl++ {
				lines := renderGutterBuddySprite(h, mood, lvl, lvl*4+1, lvl)
				if len(lines) != 4 {
					t.Fatalf("harness=%q mood=%d lvl=%d: expected 4 lines, got %d", h, mood, lvl, len(lines))
				}
				for i, ln := range lines {
					if w := lipgloss.Width(ln); w != 10 {
						t.Fatalf("harness=%q mood=%d lvl=%d row=%d: expected width 10, got %d (%q)", h, mood, lvl, i, w, stripANSI(ln))
					}
				}
			}
		}
	}

	for _, prop := range []pixelPropKind{pixelPropBloom, pixelPropFlame, pixelPropEQ} {
		for lvl := 0; lvl <= 5; lvl++ {
			c := newPixelCanvas(7, 6)
			drawReactiveTypingProp(c, 0, prop, lvl, float64(lvl)/5.0, lvl*3, lvl)
			lines := c.render(colorAccent)
			if len(lines) != 3 {
				t.Fatalf("prop=%q lvl=%d: expected 3 lines, got %d", prop, lvl, len(lines))
			}
			for i, ln := range lines {
				if w := lipgloss.Width(ln); w != 7 {
					t.Fatalf("prop=%q lvl=%d row=%d: expected width 7, got %d", prop, lvl, i, w)
				}
			}
		}
	}
}

func TestTypingHeatGrowsAndDecays(t *testing.T) {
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
	m := NewModel(mgr)
	m.mode = modeChat

	if lvl := m.typingIntensityLevel(); lvl != 0 {
		t.Fatalf("expected initial typing level 0, got %d", lvl)
	}

	// Simulate rapid typing in the composer.
	for _, r := range "hello world typing fast!" {
		m.insertInputRune(r)
	}
	if lvl := m.typingIntensityLevel(); lvl < 4 {
		t.Fatalf("expected typing intensity >= 4 after rapid typing, got level=%d heat=%.2f", lvl, m.typingHeat)
	}
	if m.typingKeystrokes == 0 {
		t.Fatalf("expected typingKeystrokes > 0")
	}

	// While draft remains in composer, heat decays gently to a non-zero resting floor.
	for i := 0; i < 40; i++ {
		m.decayTypingActivity()
	}
	if m.typingHeat <= 0 || m.typingIntensityLevel() < 1 {
		t.Fatalf("expected gentle resting floor while draft exists, got heat=%.3f lvl=%d", m.typingHeat, m.typingIntensityLevel())
	}

	// Once composer is cleared, heat cools all the way down to 0.
	m.inputRunes = nil
	m.inputPos = 0
	for i := 0; i < 60; i++ {
		m.decayTypingActivity()
	}
	if m.typingHeat != 0 || m.typingIntensityLevel() != 0 {
		t.Fatalf("expected full cooldown to 0 on empty input, got heat=%.3f lvl=%d", m.typingHeat, m.typingIntensityLevel())
	}
}

func TestPixelBuddyAndLoungeWideChatLayoutAndToggle(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	dir := t.TempDir()
	now := time.Date(2026, 12, 7, 14, 30, 0, 0, time.Local)
	task1 := core.Task{
		ID:            "t-pixel-1",
		Name:          "primary",
		Cwd:           dir,
		ActiveHarness: core.HarnessCodex,
		State:         core.StateIdle,
		CreatedAt:     now.Add(-5 * time.Minute),
		UpdatedAt:     now,
	}
	task2 := core.Task{
		ID:            "t-pixel-2",
		Name:          "helper",
		Cwd:           dir,
		ActiveHarness: core.HarnessClaude,
		State:         core.StateRunning,
		CreatedAt:     now.Add(-3 * time.Minute),
		UpdatedAt:     now,
	}
	if err := st.CreateTask(task1); err != nil {
		t.Fatalf("CreateTask 1: %v", err)
	}
	if err := st.CreateTask(task2); err != nil {
		t.Fatalf("CreateTask 2: %v", err)
	}
	// Populate a tall turn so the left gutter has both marginalia and empty breathing space.
	var body strings.Builder
	for i := 1; i <= 18; i++ {
		fmt.Fprintf(&body, "Line %d of detailed answer explaining the setup.\n", i)
	}
	if _, err := st.AppendEvent(core.Event{
		TaskID:    task1.ID,
		Harness:   core.HarnessCodex,
		Type:      core.EventUserMessage,
		Text:      "Explain the pixel art architecture",
		Timestamp: now.Add(-20 * time.Second),
	}); err != nil {
		t.Fatalf("AppendEvent user: %v", err)
	}
	if _, err := st.AppendEvent(core.Event{
		TaskID:    task1.ID,
		Harness:   core.HarnessCodex,
		Type:      core.EventTextDelta,
		Text:      body.String(),
		Timestamp: now.Add(-5 * time.Second),
	}); err != nil {
		t.Fatalf("AppendEvent assistant: %v", err)
	}
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	m := NewModel(mgr)
	m.mode = modeChat
	m.activeTaskID = task1.ID
	m.now = now

	// Fit checks across narrow, medium, and wide terminal geometries.
	for _, sz := range []struct{ w, h int }{
		{80, 24},
		{120, 30},
		{160, 38},
		{184, 44},
	} {
		m.Update(tea.WindowSizeMsg{Width: sz.w, Height: sz.h})
		view := m.View()
		assertLayoutFits(t, fmt.Sprintf("pixel chat %dx%d", sz.w, sz.h), view, sz.w, sz.h)
	}

	// On 184x44 wide screen, both left-gutter pixel buddy and right-side Pixel Lounge appear.
	m.Update(tea.WindowSizeMsg{Width: 184, Height: 44})
	wideView := stripANSI(m.View())
	if !strings.Contains(wideView, "#1 ·") {
		t.Fatalf("left gutter marginalia #1 must remain intact:\n%s", wideView)
	}
	if !strings.Contains(wideView, "✦ Lounge") {
		t.Fatalf("expected right-side Pixel Lounge on 184x44 terminal:\n%s", wideView)
	}
	if m.pixelLoungeEndY < m.pixelLoungeTopY {
		t.Fatalf("expected pixelLounge bounds to be recorded")
	}

	// Typing into the composer ramps intensity and shifts the Lounge header to Flow/Overdrive!
	for _, r := range "typing fast into the composer to grow the pixel bloom!" {
		m.insertInputRune(r)
	}
	typingView := stripANSI(m.View())
	assertLayoutFits(t, "pixel typing 184x44", m.View(), 184, 44)
	if !strings.Contains(typingView, "Overdrive") && !strings.Contains(typingView, "Flow") {
		t.Fatalf("expected Lounge title to react to rapid typing (Flow/Overdrive):\n%s", typingView)
	}

	// Clicking inside the Pixel Lounge cycles bloom -> flame -> eq.
	if m.pixelProp != pixelPropBloom {
		t.Fatalf("expected default pixelProp bloom, got %q", m.pixelProp)
	}
	m.Update(tea.MouseMsg{
		X:      m.pixelLoungeX + 2,
		Y:      m.pixelLoungeTopY + 1,
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
	})
	if m.pixelProp != pixelPropFlame {
		t.Fatalf("expected click to cycle bloom -> flame, got %q", m.pixelProp)
	}

	// /pixel off hides the lounge & persists across restart.
	snap, _ := m.mgr.Snapshot(task1.ID)
	m.executeSlashCommand(snap, "pixel", "off")
	if !m.pixelArtOff {
		t.Fatalf("expected /pixel off to disable pixel art")
	}
	hiddenView := stripANSI(m.View())
	if strings.Contains(hiddenView, "✦ Lounge") || strings.Contains(hiddenView, "✦ Overdrive") {
		t.Fatalf("expected Pixel Lounge hidden after /pixel off:\n%s", hiddenView)
	}
	if again := NewModel(m.mgr); !again.pixelArtOff || again.pixelProp != pixelPropFlame {
		t.Fatalf("expected /pixel off and prop=flame to persist across restart, got off=%v prop=%q", again.pixelArtOff, again.pixelProp)
	}

	// /pixel eq re-enables and switches directly to equalizer mode.
	m.executeSlashCommand(snap, "pixel", "eq")
	if m.pixelArtOff || m.pixelProp != pixelPropEQ {
		t.Fatalf("expected /pixel eq to enable eq mode, got off=%v prop=%q", m.pixelArtOff, m.pixelProp)
	}
}
