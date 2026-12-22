package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestOlderHistoryBannerAndScrollPreservation(t *testing.T) {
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

	// Build an 80-turn Claude transcript so ImportSession loads 50 turns with HasOlderHistory=true.
	var sb strings.Builder
	for i := 0; i < 80; i++ {
		ts := fmt.Sprintf("2026-12-01T%02d:%02d:00Z", 10+(i/60), i%60)
		fmt.Fprintf(&sb, `{"type":"user","timestamp":%q,"message":{"role":"user","content":"question %d"}}`+"\n", ts, i)
		fmt.Fprintf(&sb, `{"type":"assistant","timestamp":%q,"message":{"role":"assistant","content":[{"type":"text","text":"answer %d"}]}}`+"\n", ts, i)
	}
	tr := filepath.Join(t.TempDir(), "long.jsonl")
	if err := os.WriteFile(tr, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	task, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness: core.HarnessClaude, SessionID: "tui-older", Cwd: t.TempDir(), Transcript: tr,
	}, "")
	if err != nil {
		t.Fatalf("ImportSession: %v", err)
	}

	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	// Render once at bottom so scrollAnchorTotal & chatViewRows are populated.
	_ = m.View()
	initialTotal := m.scrollAnchorTotal
	if initialTotal <= m.chatViewRows {
		t.Fatalf("expected scrollable timeline, got total=%d rows=%d", initialTotal, m.chatViewRows)
	}

	// Scroll to the very top of the loaded timeline and verify the banner is rendered.
	maxScroll := initialTotal - m.chatViewRows
	m.scrollFromBottom = maxScroll
	topView := stripANSI(m.View())
	if !strings.Contains(topView, "Older history available") {
		t.Fatalf("expected older history banner at top of scrollback, got:\n%s", topView)
	}
	if m.olderHistoryBannerY < 0 {
		t.Fatalf("expected clickable olderHistoryBannerY >= 0 at top, got %d", m.olderHistoryBannerY)
	}

	// Pressing PgUp at the top should trigger the loadOlderHistoryCmd.
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyPgUp})
	if cmd == nil {
		t.Fatalf("expected PgUp at top of scrollback to return loadOlderHistoryCmd")
	}

	// Execute the command and deliver its result message to the model.
	loadedMsg := cmd()
	m.scrollFromBottom = maxScroll // keep anchored right at the pre-load top line
	m.Update(loadedMsg)

	// Re-render: total lines grew because older turns were prepended above,
	// yet scrollFromBottom must stay anchored (no jump & no false unread badge).
	_ = m.View()
	if m.scrollAnchorTotal <= initialTotal {
		t.Fatalf("expected rendered lines to grow after loading older history: %d -> %d", initialTotal, m.scrollAnchorTotal)
	}
	if m.scrollFromBottom != maxScroll {
		t.Fatalf("scrollFromBottom jumped from %d to %d when older history was prepended", maxScroll, m.scrollFromBottom)
	}
	if m.scrollUnreadLines != 0 || m.scrollHasNewContent {
		t.Fatalf("prepending older history must not mark unread content: unread=%d hasNew=%v", m.scrollUnreadLines, m.scrollHasNewContent)
	}
}
