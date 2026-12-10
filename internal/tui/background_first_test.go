package tui

import (
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/manager"
)

// /background turns background-first on and off (remembered), saying it applies from the next
// claude start or resume.
func TestBackgroundCommandSwitchesBackgroundFirst(t *testing.T) {
	m := newSearchTestModel(t)
	t.Cleanup(m.Close)
	snap := manager.TaskSnapshot{}
	if !m.mgr.BackgroundFirst() {
		t.Fatal("on by default")
	}
	m.executeSlashCommand(snap, "background", "off")
	if m.mgr.BackgroundFirst() || !strings.Contains(m.toast, "OFF") {
		t.Fatalf("/background off should turn it off and say so: %q", m.toast)
	}
	m.executeSlashCommand(snap, "background", "")
	if !m.mgr.BackgroundFirst() || !strings.Contains(m.toast, "ON") || !strings.Contains(m.toast, "/reload") {
		t.Fatalf("/background should toggle it back on and say when it applies: %q", m.toast)
	}
}
