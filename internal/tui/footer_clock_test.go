package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// The chat footer ends with a small 24-hour clock on wide terminals, including while a
// permission prompt is up; narrower, the session name keeps the room.
func TestChatFooterShowsA24HourClock(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	m := newTestModel(mgr)
	m.now = time.Date(2026, 12, 9, 21, 7, 0, 0, time.Local)
	snap := manager.TaskSnapshot{Task: core.Task{
		ID: "t1", Name: "build-job", Cwd: "/Users/dexian/code/dxh",
		ActiveHarness: core.HarnessCodex, State: core.StateIdle,
	}}
	for _, width := range []int{140, 120, 100} {
		footer := strings.TrimRight(stripANSI(m.renderChatFooter(snap, width, "✦")), " ")
		if !strings.HasSuffix(footer, "· 21:07") {
			t.Fatalf("width %d: expected the footer to end with the 24h clock, got %q", width, footer)
		}
		if !strings.Contains(footer, "build-job") {
			t.Fatalf("width %d: the session name should still show, got %q", width, footer)
		}
	}
	if footer := stripANSI(m.renderChatFooter(snap, 80, "✦")); strings.Contains(footer, "21:07") {
		t.Fatalf("narrow footers leave the clock out, got %q", footer)
	}
	m.now = time.Date(2026, 12, 9, 9, 5, 0, 0, time.Local)
	ask := snap
	ask.PendingInput = &core.InputRequest{Kind: core.InputKindPermission}
	if footer := strings.TrimRight(stripANSI(m.renderChatFooter(ask, 140, "✦")), " "); !strings.HasSuffix(footer, "· 09:05") {
		t.Fatalf("expected the clock (zero-padded) beside a permission prompt, got %q", footer)
	}
}
