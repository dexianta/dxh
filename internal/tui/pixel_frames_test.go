package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/pixel"
	"github.com/dexianta/dxh/internal/store"
)

func pixelChatModel(t *testing.T) *Model {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	task, err := mgr.CreateTask("sky", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	m.mode, m.activeTaskID, m.width, m.height = modeChat, task.ID, 160, 45
	m.pixelScene, m.pixelArtOff, m.focused = pixel.SceneHole, false, true
	m.View()
	return m
}

// While the scene is on screen and the terminal has focus it's drawn about 20 times a second,
// each frame moving it by the time that has passed; out of focus it's back to once a tick.
func TestPixelSceneDrawsSmoothlyWhileFocused(t *testing.T) {
	m := pixelChatModel(t)
	t0 := time.Now()
	if _, cmd := m.Update(tickMsg(t0)); cmd == nil || !m.pixelFrameOn {
		t.Fatal("a tick with the scene showing should start the frame loop")
	}
	tick0, drift0 := m.pix.Tick, m.pix.Drift
	_, cmd := m.Update(pixelFrameMsg(t0.Add(50 * time.Millisecond)))
	if cmd == nil || m.pix.Drift <= drift0 || m.pix.Tick != tick0 {
		t.Fatalf("a frame 50ms on should move the scene a little, not a whole tick (tick %d→%d, drift %v→%v)", tick0, m.pix.Tick, drift0, m.pix.Drift)
	}
	m.Update(tickMsg(t0.Add(60 * time.Millisecond)))
	if m.pix.Tick != tick0 {
		t.Fatal("while the frame loop runs, the tick shouldn't also move the scene")
	}
	m.Update(pixelFrameMsg(t0.Add(100 * time.Millisecond)))
	m.Update(pixelFrameMsg(t0.Add(150 * time.Millisecond)))
	if m.pix.Tick != tick0+1 {
		t.Fatalf("150ms of frames is one whole 120ms tick, got %d ticks", m.pix.Tick-tick0)
	}
	before := m.pix.Tick
	m.Update(pixelFrameMsg(t0.Add(10 * time.Second)))
	if m.pix.Tick > before+3 {
		t.Fatalf("after a long stall the scene shouldn't leap ahead (%d ticks)", m.pix.Tick-before)
	}

	m.Update(tea.BlurMsg{})
	if _, cmd := m.Update(pixelFrameMsg(t0.Add(11 * time.Second))); cmd != nil || m.pixelFrameOn {
		t.Fatal("out of focus the frame loop should stop")
	}
	tick1 := m.pix.Tick
	m.Update(tickMsg(t0.Add(12 * time.Second)))
	if m.pix.Tick != tick1+1 {
		t.Fatal("with the frame loop stopped, each tick should move the scene again")
	}
}
