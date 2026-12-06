package tui

import (
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

// Work stopped by a reload/crash is a your-turn item with its own ⏸ glyph, ranked by the one
// inbox classifier like every other attention kind.
func TestStoppedWorkIsAClassifiedYourTurnKind(t *testing.T) {
	e := catalogEntry{Stopped: true, Status: core.StateIdle}
	a := entryAttention(e)
	if a != attnStopped || !a.blocked() {
		t.Fatalf("stopped work: attention %v blocked=%v, want attnStopped and blocked", a, a.blocked())
	}
	if g, _ := attentionGlyph(a); g != "⏸" {
		t.Fatalf("stopped glyph = %q, want ⏸", g)
	}
	if got := entryAttention(catalogEntry{Stopped: true, Failed: true}); got != attnError {
		t.Fatalf("an unseen error outranks stopped work, got %v", got)
	}
	if got := entryAttention(catalogEntry{Stopped: true, Status: core.StateNeedsInput}); got != attnApproval {
		t.Fatalf("a pending approval outranks stopped work, got %v", got)
	}
	if got := entryAttention(catalogEntry{Stopped: true, NeedsReply: true}); got != attnStopped {
		t.Fatalf("stopped work outranks an open question, got %v", got)
	}
}
