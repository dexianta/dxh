package tui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestBuildSessionBriefPromptPreservesNewestTurns(t *testing.T) {
	emptySnap := manager.TaskSnapshot{
		Task: core.Task{ID: "t0", Name: "empty", ActiveHarness: core.HarnessClaude},
	}
	if _, ok := buildSessionBriefPrompt(emptySnap, ""); ok {
		t.Fatalf("empty session should return ok=false")
	}

	var timeline []manager.TimelineItem
	for i := 1; i <= 15; i++ {
		timeline = append(timeline,
			manager.TimelineItem{Kind: "user", Text: fmt.Sprintf("OLD_TURN_%d %s", i, strings.Repeat("a", 900))},
			manager.TimelineItem{Kind: "assistant", Text: fmt.Sprintf("OLD_REPLY_%d %s", i, strings.Repeat("b", 900))},
		)
	}
	timeline = append(timeline,
		manager.TimelineItem{Kind: "user", Text: "LATEST_ASK_MARKER: deploy to staging"},
		manager.TimelineItem{Kind: "assistant", Text: "LATEST_REPLY_MARKER: waiting for approval"},
	)

	snap := manager.TaskSnapshot{
		Task:         core.Task{ID: "t1", Name: "release", ActiveHarness: core.HarnessAgy, State: core.StateNeedsInput},
		Timeline:     timeline,
		PendingInput: &core.InputRequest{Title: "Approve staging deploy?"},
	}
	prompt, ok := buildSessionBriefPrompt(snap, "deployment status")
	if !ok {
		t.Fatalf("expected ok=true")
	}
	if !strings.Contains(prompt, "LATEST_ASK_MARKER") || !strings.Contains(prompt, "LATEST_REPLY_MARKER") {
		t.Fatalf("newest turns must never be truncated away from /brief prompt")
	}
	if !strings.Contains(prompt, "Waiting on user: Approve staging deploy?") {
		t.Fatalf("expected pending input question in /brief prompt")
	}
	if !strings.Contains(prompt, "Focus specifically on: deployment status") {
		t.Fatalf("expected focus instruction in /brief prompt")
	}
}

func TestSessionBriefSlashCommandAndCardRendering(t *testing.T) {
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

	task, err := mgr.CreateTask("brief-demo", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	defer m.Close()
	m.activeTaskID = task.ID
	m.mode = modeChat

	var capturedPrompt string
	m.btwRunner = func(_ context.Context, _ adapter.BtwOptions, prompt string) (string, error) {
		capturedPrompt = prompt
		return "**Latest**\nTests are green and ready to merge.", nil
	}

	snap := manager.TaskSnapshot{
		Task: task,
		Timeline: []manager.TimelineItem{
			{Kind: "user", Text: "Fix the cache bug"},
			{Kind: "assistant", Text: "Fixed in cache.go and verified tests pass."},
		},
	}

	_, cmd := m.executeSlashCommand(snap, "brief", "")
	if cmd == nil {
		t.Fatalf("expected /brief to return async command")
	}
	if active := m.activeBtw(); active == nil || active.Kind != "brief" || !active.Loading || !active.Visible {
		t.Fatalf("expected visible loading brief card, got %+v", active)
	}
	msg := cmd()
	m.Update(msg)

	if !strings.Contains(capturedPrompt, "Fix the cache bug") {
		t.Fatalf("expected session timeline in /brief prompt, got:\n%s", capturedPrompt)
	}
	card := strings.Join(renderBtwBox(m.activeBtw(), 80, 12, "⠋"), "\n")
	if !strings.Contains(card, "/brief") || !strings.Contains(card, "Tests are green") {
		t.Fatalf("expected /brief header and summary in card, got:\n%s", card)
	}
	if strings.Contains(card, "Q: ") {
		t.Fatalf("bare /brief card should not render an empty Q: line, got:\n%s", card)
	}

	// /brief close hides the card.
	m.executeSlashCommand(snap, "brief", "close")
	if m.activeBtw().Visible {
		t.Fatalf("/brief close should hide the card")
	}
}

func TestCatalogConnectionSurfacesHTTPErrorMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInsufficientStorage)
		_, _ = w.Write([]byte(`{"error":{"message":"Cannot load model: projected memory 430GB exceeds ceiling 235GB"}}`))
	}))
	defer srv.Close()

	conn := catalogConnection{
		Name:    "LocalTest",
		BaseURL: srv.URL,
		Model:   "test-model",
	}
	_, err := conn.synthesize(context.Background(), "hello")
	if err == nil {
		t.Fatalf("expected error on HTTP 507")
	}
	if !strings.Contains(err.Error(), "HTTP 507") || !strings.Contains(err.Error(), "projected memory 430GB") {
		t.Fatalf("expected HTTP status and server error message, got: %v", err)
	}
}
