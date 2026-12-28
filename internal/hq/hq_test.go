package hq

import (
	"context"
	"fmt"
	"os"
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
	mu     sync.Mutex
	closed bool
	events chan core.Event
	audit  chan<- *ledgerAdapter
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
func (a *ledgerAdapter) emit(evs ...core.Event) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	for _, ev := range evs {
		a.events <- ev
	}
}
func (a *ledgerAdapter) Close() error {
	a.mu.Lock()
	if !a.closed {
		a.closed = true
		close(a.events)
	}
	a.mu.Unlock()
	return nil
}
func (a *ledgerAdapter) Prompt(_ context.Context, text string) error {
	if _, body, ok := core.ParseAgentMessage(text); ok && body == "audit after rollover" {
		a.audit <- a
		return nil
	}
	switch core.StripTopicsPromptPrefix(text) {
	case "keep running":
	case "needs input":
		a.emit(core.Event{Type: core.EventInputRequest, InputReq: &core.InputRequest{ID: "q", Kind: core.InputKindQuestion, Title: "Which region?"}})
	default:
		a.emit(
			core.Event{Type: core.EventTextDelta, Text: "Completed: " + text},
			core.Event{Type: core.EventTurnDone},
		)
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
	audit := make(chan *ledgerAdapter, 1)
	m.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) {
		return &ledgerAdapter{id: fmt.Sprintf("ledger-%d", adapters.Add(1)), events: make(chan core.Event, 12), audit: audit}, nil
	})
	dir := t.TempDir()
	worktree := filepath.Join(dir, ".claude", "worktrees", "release")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := m.SpawnSession(manager.SpawnRequest{
		Harness: core.HarnessCodex, Cwd: worktree, Name: "Release planning", Model: "gpt-5.4", Effort: "high", PermissionMode: core.PermAsk,
	})
	if err != nil {
		t.Fatal(err)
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
	live, err := m.SpawnSession(manager.SpawnRequest{ParentTaskID: root.ID, Name: "Live worker", Harness: core.HarnessCodex, TopicSlug: "Auth OAuth"})
	if err != nil {
		t.Fatal(err)
	}
	running := live.ID
	blocked := spawn("Blocked worker", "needs input", done, func(s manager.TaskSnapshot) bool {
		return s.PendingInput != nil && s.Task.State == core.StateNeedsInput
	})
	if _, _, err := m.SendAgentMessageWithSender(context.Background(), root.ID, "", running, "audit after rollover", false); err != nil {
		t.Fatal(err)
	}
	var liveWorker *ledgerAdapter
	select {
	case liveWorker = <-audit:
	case <-time.After(4 * time.Second):
		t.Fatal("worker never received the async request")
	}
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
		t.Fatalf("fresh thread started an adapter: %d", adapters.Load())
	}
	if IsRoot(m, root.ID) || IsRoot(m, fresh) || m.Setting(core.HQNeedsPromptPrefix+fresh) != "" {
		t.Fatal("rollover created an HQ marker")
	}
	s, _ := m.Snapshot(fresh)
	if s.Task.Cwd != worktree || s.Task.Name != root.Name || !s.Task.CustomName || s.Task.ActiveHarness != root.ActiveHarness ||
		s.Task.Model != root.Model || s.Task.Effort != root.Effort || s.Task.PermissionMode != root.PermissionMode || s.Live || len(s.Timeline) != 0 {
		t.Fatalf("fresh session settings: %+v", s)
	}
	if m.Setting(historyPreviousPrefix+fresh) != root.ID || !HasHistory(m, fresh) {
		t.Fatal("fresh thread lost its history lineage")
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
	if entries := m.ListHQEntries(dir, "", 10); len(entries) != 0 {
		t.Fatal(entries)
	}
	if records, err := History(m, fresh); err != nil || len(records) != 3 {
		t.Fatal(records, err)
	}
	if err := m.SendPrompt(fresh, "summarize changes"); err != nil {
		t.Fatal(err)
	}
	next := waitHQSnapshot(t, m, fresh, func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateIdle && s.LastAssistant != ""
	})
	if !strings.Contains(next.LastAssistant, "<PROJECT_TOPICS>\nProject Topics") || !strings.Contains(next.LastAssistant, "auth-oauth") {
		t.Fatal(next.LastAssistant)
	}
	liveWorker.events <- core.Event{Type: core.EventTextDelta, Text: "Audit complete after rollover"}
	liveWorker.events <- core.Event{Type: core.EventTurnDone}
	waitHQSnapshot(t, m, fresh, func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateIdle && s.LastUser == "[Reply from Live worker]: Audit complete after rollover"
	})
	if old, ok := m.ArchivedTaskSnapshot(root.ID); !ok || !strings.Contains(fmt.Sprint(old.Timeline), "release planning") ||
		strings.Contains(fmt.Sprint(old.Timeline), "Audit complete after rollover") {
		t.Fatalf("unexpected archived transcript: %+v", old.Timeline)
	}
	again, err := ClearFresh(m, fresh, nil, nil)
	if err != nil || again == fresh || !HasHistory(m, again) || m.Setting(historyPreviousPrefix+again) != fresh {
		t.Fatal(again, err)
	}
	if hits := m.SearchHQ(dir, "v0.6.12", 10); len(hits) != 1 || len(hits[0].Entries) != 1 || hits[0].Entries[0].TaskID != done {
		t.Fatal(hits)
	}
}

func TestClearRecordsOnlyTopicLinkedWorkInLedger(t *testing.T) {
	m, _ := newHQManager(t)
	m.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) {
		return &ledgerAdapter{id: "ordinary", events: make(chan core.Event, 12)}, nil
	})
	dir := t.TempDir()
	task, err := m.SpawnSession(manager.SpawnRequest{Harness: core.HarnessCodex, Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := m.SpawnSession(manager.SpawnRequest{Harness: core.HarnessCodex, ParentTaskID: task.ID})
	if err != nil {
		t.Fatal(err)
	}
	turn := func(id, text string) manager.TaskSnapshot {
		t.Helper()
		if err := m.SendPrompt(id, text); err != nil {
			t.Fatal(err)
		}
		return waitHQSnapshot(t, m, id, func(s manager.TaskSnapshot) bool {
			return s.Task.State == core.StateIdle && s.LastUser == text && strings.Contains(s.LastAssistant, text)
		})
	}
	private := turn(task.ID, "routine question")
	workerSnap := turn(worker.ID, "unlinked assignment")
	previous, err := Clear(m, private, []manager.TaskSnapshot{workerSnap}, nil)
	if err != nil || len(previous) != 2 || len(m.ListHQEntries(dir, "", 10)) != 0 {
		t.Fatal(previous, err)
	}
	if saved, err := History(m, task.ID); err != nil || len(saved) != 2 {
		t.Fatal(saved, err)
	}
	if _, err := m.UpsertHQTopic(core.HQTopicPatch{ProjectRoot: dir, Slug: "release", LinkTaskIDs: []string{task.ID}}); err != nil {
		t.Fatal(err)
	}
	linked := turn(task.ID, "release milestone")
	if _, err := Clear(m, linked, []manager.TaskSnapshot{workerSnap}, previous); err != nil {
		t.Fatal(err)
	}
	if entries := m.ListHQEntries(dir, "release", 10); len(entries) != 1 || entries[0].Kind != "clear" ||
		entries[0].TaskID != task.ID || entries[0].Details != "release milestone" {
		t.Fatal(entries)
	}
	if entries := m.ListHQEntries(dir, "", 10); len(entries) != 0 {
		t.Fatal(entries)
	}
}

func TestClearFreshRejectsBusyThreadsAndChildWorkers(t *testing.T) {
	m, _ := newHQManager(t)
	a := &ledgerAdapter{id: "native-worker", events: make(chan core.Event, 12)}
	m.SetAdapterFactory(func(core.Harness) (adapter.Adapter, error) { return a, nil })
	root, err := m.CreateTask("", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	worker, err := m.SpawnSession(manager.SpawnRequest{Harness: core.HarnessCodex, ParentTaskID: root.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ClearFresh(m, worker.ID, nil, nil); err == nil || !strings.Contains(err.Error(), "top-level") {
		t.Fatal(err)
	}
	if err := m.SendPrompt(root.ID, "keep running"); err != nil {
		t.Fatal(err)
	}
	waitHQSnapshot(t, m, root.ID, func(s manager.TaskSnapshot) bool { return s.Live && s.Task.State == core.StateRunning })
	if _, err := ClearFresh(m, root.ID, nil, nil); err == nil || !strings.Contains(err.Error(), "current turn") {
		t.Fatal(err)
	}
	a.events <- core.Event{Type: core.EventBackground, Subagents: []core.SubagentInfo{{ID: "native", Status: "running"}}}
	a.events <- core.Event{Type: core.EventTurnDone}
	waitHQSnapshot(t, m, root.ID, func(s manager.TaskSnapshot) bool {
		return s.Task.State == core.StateIdle && s.HasRunningNativeSubagents()
	})
	if _, err := ClearFresh(m, root.ID, nil, nil); err == nil || !strings.Contains(err.Error(), "native sub-agents") {
		t.Fatal(err)
	}
	a.events <- core.Event{Type: core.EventBackground}
	waitHQSnapshot(t, m, root.ID, func(s manager.TaskSnapshot) bool { return !s.HasRunningNativeSubagents() })
	id, err := ClearFresh(m, root.ID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snap, ok := m.Snapshot(id); !ok || snap.Task.CustomName {
		t.Fatal(snap.Task)
	}
}

func TestThreadRootAndChildWorkers(t *testing.T) {
	snaps := []manager.TaskSnapshot{
		{Task: core.Task{ID: "root"}},
		{Task: core.Task{ID: "child", ParentTaskID: "root"}},
		{Task: core.Task{ID: "nested", ParentTaskID: "child"}},
		{Task: core.Task{ID: "archived", ParentTaskID: "child", Archived: true}},
		{Task: core.Task{ID: "sibling", ParentTaskID: "root"}},
		{Task: core.Task{ID: "unrelated"}},
	}
	parents := manager.SubagentParents(snaps)
	if root := ThreadRoot("nested", snaps, parents); root != "root" {
		t.Fatal(root)
	}
	if root := ThreadRoot("unrelated", snaps, nil); root != "unrelated" {
		t.Fatal(root)
	}
	if workers := ChildWorkers("root", snaps, nil); len(workers) != 3 {
		t.Fatal(workers)
	}
	if workers := ChildWorkers("child", snaps, parents); len(workers) != 1 || workers[0].Task.ID != "nested" {
		t.Fatal(workers)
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
	if len(lines) != 6 || !strings.Contains(lines[1], "[blocked] auth-oauth — Fix authentication | Current state | next: Confirm token expiry") ||
		!strings.Contains(lines[2], "[active] active-item") || !strings.Contains(lines[3], "[parked] parked-item") ||
		lines[4] != "Done: 12" || lines[5] != "Run dxh topics search <query> to find older work." {
		t.Fatal(index)
	}
	prefix := BuildPromptPrefix(m, root)
	if !strings.HasPrefix(prefix, "<ADDITIONAL_METADATA>\nDXH monitors and summarizes project Topics automatically") ||
		!strings.Contains(prefix, "<PROJECT_TOPICS>\n") || !strings.HasSuffix(prefix, "</PROJECT_TOPICS>\n</ADDITIONAL_METADATA>\n\n") {
		t.Fatal(prefix)
	}
	if empty := BuildPromptPrefix(m, t.TempDir()); empty != Instructions {
		t.Fatal(empty)
	}
}
