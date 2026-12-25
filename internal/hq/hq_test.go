package hq

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func newHQManager(t *testing.T) (*manager.Manager, *store.Store) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	m, err := manager.New(db, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m, db
}

type ledgerAdapter struct {
	id     string
	events chan core.Event
	once   sync.Once
}

func (a *ledgerAdapter) Harness() core.Harness                             { return core.HarnessCodex }
func (a *ledgerAdapter) Events() <-chan core.Event                         { return a.events }
func (a *ledgerAdapter) Cancel(context.Context) error                      { return nil }
func (a *ledgerAdapter) Respond(context.Context, core.InputDecision) error { return nil }
func (a *ledgerAdapter) Resume(context.Context, string, adapter.StartOptions) error {
	return nil
}
func (a *ledgerAdapter) Start(context.Context, adapter.StartOptions) (string, error) {
	return a.id, nil
}
func (a *ledgerAdapter) Close() error {
	a.once.Do(func() { close(a.events) })
	return nil
}
func (a *ledgerAdapter) Prompt(_ context.Context, text string) error {
	switch text {
	case "keep running":
	case "needs input":
		a.events <- core.Event{Type: core.EventInputRequest, InputReq: &core.InputRequest{ID: "q", Kind: core.InputKindQuestion, Title: "Which region?"}}
	default:
		a.events <- core.Event{Type: core.EventTextDelta, Text: "Completed: " + text}
		a.events <- core.Event{Type: core.EventTurnDone}
	}
	return nil
}

func waitHQSnapshot(t *testing.T, m *manager.Manager, id string, ready func(manager.TaskSnapshot) bool) manager.TaskSnapshot {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if s, ok := m.Snapshot(id); ok && ready(s) {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	s, _ := m.Snapshot(id)
	t.Fatalf("task %s did not reach expected state: %s %s", id, s.Task.State, s.LastActivity)
	return s
}

func TestClearFreshKeepsWorkersAndTopicHistory(t *testing.T) {
	m, db := newHQManager(t)
	var adapters atomic.Int32
	m.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) {
		return &ledgerAdapter{id: fmt.Sprintf("ledger-%d", adapters.Add(1)), events: make(chan core.Event, 12)}, nil
	})
	dir := t.TempDir()
	root, err := m.SpawnSession(manager.SpawnRequest{
		Harness: core.HarnessCodex, Cwd: dir, Name: "Previous HQ", Model: "gpt-5.4", Effort: "high", PermissionMode: core.PermAsk,
	})
	if err != nil {
		t.Fatal(err)
	}
	// A persisted legacy marker should survive as data after the active HQ is retired.
	if err := db.SetSetting(RootPrefix+root.ID, "1"); err != nil {
		t.Fatal(err)
	}
	if opened, err := Open(m, dir, func() []core.Harness { return nil }); err != nil || opened != root.ID {
		t.Fatal(opened, err)
	}
	if err := db.SetSetting("desk.history."+root.ID+".1", `[{"Name":"HQ","Request":"prior saved turn"}]`); err != nil {
		t.Fatal(err)
	}
	if err := m.SendPrompt(root.ID, "release planning"); err != nil {
		t.Fatal(err)
	}
	rootSnap := waitHQSnapshot(t, m, root.ID, func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateIdle && strings.Contains(s.LastAssistant, "release planning")
	})
	spawn := func(name, prompt, parent string, ready func(manager.TaskSnapshot) bool) string {
		t.Helper()
		w, err := m.SpawnSession(manager.SpawnRequest{ParentTaskID: parent, Name: name, Harness: core.HarnessCodex, TopicSlug: "Auth OAuth"})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.SendPrompt(w.ID, prompt); err != nil {
			t.Fatal(err)
		}
		waitHQSnapshot(t, m, w.ID, ready)
		return w.ID
	}
	done := spawn("Release worker", "shipped v0.6.12", root.ID, func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateIdle && strings.Contains(s.LastAssistant, "v0.6.12")
	})
	running := spawn("Live worker", "keep running", root.ID, func(s manager.TaskSnapshot) bool {
		return s.Live && s.Task.State == core.StateRunning
	})
	blocked := spawn("Blocked worker", "needs input", done, func(s manager.TaskSnapshot) bool {
		return s.PendingInput != nil && s.Task.State == core.StateNeedsInput
	})
	completed, _ := m.Snapshot(done)
	cutoffs, err := Clear(m, rootSnap, []manager.TaskSnapshot{completed}, nil)
	if err != nil || len(cutoffs) != 2 {
		t.Fatal(cutoffs, err)
	}
	fresh, err := ClearFresh(m, root.ID, nil, cutoffs)
	if err != nil || fresh == "" || fresh == root.ID {
		t.Fatal(fresh, err)
	}
	if adapters.Load() != 4 {
		t.Fatalf("fresh HQ started an adapter: %d", adapters.Load())
	}
	if IsRoot(m, root.ID) || !IsRoot(m, fresh) || m.Setting(HQRootPrefix+fresh) != "1" || m.Setting(RootPrefix+root.ID) != "1" {
		t.Fatalf("root markers = %v", RootKeys(m))
	}
	s, _ := m.Snapshot(fresh)
	if s.Task.Cwd != dir || s.Task.Name != "HQ · "+filepath.Base(dir) || s.Task.ActiveHarness != root.ActiveHarness ||
		s.Task.Model != root.Model || s.Task.Effort != root.Effort || s.Task.PermissionMode != root.PermissionMode || s.Live || len(s.Timeline) != 0 {
		t.Fatalf("fresh session settings: %+v", s)
	}
	for _, id := range []string{root.ID, done} {
		row, err := db.GetTask(id)
		if err != nil || !row.Archived {
			t.Fatal(row, err)
		}
		if _, ok := m.Snapshot(id); ok {
			t.Fatalf("archived task %s still active", id)
		}
	}
	for _, id := range []string{running, blocked} {
		worker, ok := m.Snapshot(id)
		row, err := db.GetTask(id)
		if !ok || err != nil || row.ParentTaskID != fresh || worker.Task.ParentTaskID != fresh {
			t.Fatal(worker, row, err)
		}
		if id == running && worker.Task.State != core.StateRunning || id == blocked && worker.PendingInput == nil {
			t.Fatal(worker.Task.State, worker.PendingInput)
		}
	}
	topic, entries, ok := m.GetHQTopic(dir, "auth-oauth")
	if !ok || len(topic.TaskIDs) != 3 || len(entries) != 1 || entries[0].TaskID != done || entries[0].Kind != "worker" {
		t.Fatal(topic, entries)
	}
	if entries := m.ListHQEntries(dir, "", 10); len(entries) != 1 || entries[0].Kind != "clear" {
		t.Fatal(entries)
	}
	if records, err := History(m, root.ID); err != nil || len(records) != 3 {
		t.Fatal(records, err)
	}
	if err := m.SendPrompt(fresh, "summarize changes"); err != nil {
		t.Fatal(err)
	}
	next := waitHQSnapshot(t, m, fresh, func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateIdle && s.LastAssistant != ""
	})
	if !strings.Contains(next.LastAssistant, "<HQ_TOPIC_INDEX>\nHQ Topic Index") ||
		!strings.Contains(next.LastAssistant, "Live worker (running)") || !strings.Contains(next.LastAssistant, "Blocked worker (needs_input)") {
		t.Fatal(next.LastAssistant)
	}
	again, err := ClearFresh(m, fresh, nil, nil)
	if err != nil || !IsRoot(m, again) {
		t.Fatal(again, err)
	}
	if hits := m.SearchHQ(dir, "v0.6.12", 10); len(hits) != 1 || len(hits[0].Entries) != 1 || hits[0].Entries[0].TaskID != done {
		t.Fatal(hits)
	}
}

func TestBuildHQIndexAndPatchFormatting(t *testing.T) {
	m, _ := newHQManager(t)
	root := t.TempDir()
	title, summary, next := "Fix authentication", "Current\nstate", "Confirm token expiry"
	blocked := core.HQTopicBlocked
	if _, err := m.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: root, Slug: " AUTH / OAuth ", Status: &blocked,
		Title: &title, Summary: &summary, NextStep: &next, AddDecisions: []string{"Use PKCE"}, AddQuestions: []string{"Which provider?"},
		AddRefs: []string{"auth.md"}, AddKeywords: []string{"login"}}); err != nil {
		t.Fatal(err)
	}
	topic, err := m.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: root, Slug: "auth-oauth",
		AddDecisions: []string{"Use PKCE", "Require TLS"}, ReplaceQuestions: true, SetQuestions: []string{},
		ReplaceRefs: true, SetRefs: []string{"new.md"}})
	if err != nil || topic.Summary != summary || topic.Title != title || topic.NextStep != next || topic.Status != blocked ||
		len(topic.Decisions) != 2 || len(topic.OpenQuestions) != 0 || len(topic.Refs) != 1 || topic.Refs[0] != "new.md" || len(topic.Keywords) != 1 {
		t.Fatal(topic, err)
	}
	done, parked := core.HQTopicDone, core.HQTopicParked
	for i := range 12 {
		if _, err := m.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: root, Slug: fmt.Sprintf("done-%02d", i), Status: &done}); err != nil {
			t.Fatal(err)
		}
	}
	for slug, status := range map[string]*core.HQTopicStatus{"active-item": nil, "parked-item": &parked} {
		if _, err := m.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: root, Slug: slug, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	index := m.BuildHQIndex(root)
	lines := strings.Split(index, "\n")
	if len(lines) != 16 || !strings.Contains(lines[1], "[blocked] auth-oauth — Fix authentication | Current state | next: Confirm token expiry") ||
		!strings.Contains(lines[2], "[active] active-item") || !strings.Contains(lines[3], "[parked] parked-item") ||
		!strings.Contains(lines[4], "done-11") || strings.Contains(index, "done-01") ||
		!strings.Contains(index, "Done (archived topics): 12") || !strings.Contains(index, "dxh hq search <query>") {
		t.Fatal(index)
	}
	prefix := BuildPromptPrefix(m, root)
	if !strings.HasPrefix(prefix, "<ADDITIONAL_METADATA>\nYou run this project's DXH HQ.") ||
		!strings.Contains(prefix, "<HQ_TOPIC_INDEX>\n") || !strings.HasSuffix(prefix, "</HQ_TOPIC_INDEX>\n</ADDITIONAL_METADATA>\n\n") {
		t.Fatal(prefix)
	}
	if empty := BuildPromptPrefix(m, t.TempDir()); empty != Instructions {
		t.Fatal(empty)
	}
	for i := range 60 {
		if _, err := m.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: root, Slug: fmt.Sprintf("open-%02d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if lines := strings.Split(m.BuildHQIndex(root), "\n"); len(lines) > 60 || !strings.Contains(strings.Join(lines, "\n"), "more open topics") {
		t.Fatal(lines)
	}
}
