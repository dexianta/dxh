package tui

import (
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
)

func TestCatalogQuestionRemainsUntilDismissedOrAnswered(t *testing.T) {
	m := newSearchTestModel(t)
	askedAt := time.Now().Add(-time.Minute)
	m.discoverRes.Sessions = []discover.Session{{
		Harness: core.HarnessCodex, SessionID: "push-question", Title: "Changes ready", Cwd: "/work/project",
		NeedsReply: true, Status: "idle", UpdatedAt: askedAt,
	}}
	_, _, entries := m.buildCatalog()
	if len(entries) == 0 || !entries[0].YourTurn {
		t.Fatal("expected a question waiting for a reply")
	}
	m.openCatalogSession(entries[0]) // Reading marks the item seen before any asynchronous attach.
	m.catalogImporting = false
	_, _, entries = m.buildCatalog()
	if !entries[0].NeedsReply || entries[0].Unread {
		t.Fatalf("reading should clear unread and keep questions open: %+v", entries[0])
	}
	m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	_, _, entries = m.buildCatalog()
	if entries[0].YourTurn {
		t.Fatal("Space should dismiss the question")
	}
	m.discoverRes.Sessions[0].UpdatedAt = askedAt.Add(time.Millisecond)
	_, _, entries = m.buildCatalog()
	if !entries[0].YourTurn {
		t.Fatal("a newer question should still surface after dismissing the previous one")
	}
	m.discoverRes.Sessions[0].NeedsReply = false
	m.discoverRes.Sessions[0].UpdatedAt = askedAt.Add(time.Second)
	m.peekCache["codex:push-question"] = discover.PeekData{NeedsReply: true, UpdatedAt: askedAt}
	_, _, entries = m.buildCatalog()
	if entries[0].NeedsReply {
		t.Fatal("a stale preview should not restore an answered question")
	}
}
