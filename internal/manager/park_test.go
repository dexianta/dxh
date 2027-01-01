package manager

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestParkTaskAndDelegateToDifferentHarness(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	parkedDir := t.TempDir()
	mgr.SetParkedDir(parkedDir)

	var mu sync.Mutex
	var agyPrompts []string
	var codexPrompts []string

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		switch h {
		case core.HarnessAgy:
			return newFakeAdapter(h, func(f *fakeAdapter, prompt string) {
				mu.Lock()
				agyPrompts = append(agyPrompts, prompt)
				mu.Unlock()
				f.events <- core.Event{
					Type:      core.EventTextDelta,
					Text:      "```markdown\n# Parquet Compaction Strategy\n\n## Goal & Context\nMove `app_records.*` to Parquet while keeping StateDB as source of truth.\n\n## Next Steps\n- Implement slice 1 in `backend/query/parquet_store.go`\n```",
					Timestamp: time.Now(),
				}
				f.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()}
			}, nil), nil
		default:
			return newFakeAdapter(h, func(f *fakeAdapter, prompt string) {
				mu.Lock()
				codexPrompts = append(codexPrompts, prompt)
				mu.Unlock()
				f.events <- core.Event{
					Type:      core.EventTextDelta,
					Text:      "Got it — starting on slice 1.",
					Timestamp: time.Now(),
				}
				f.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()}
			}, nil), nil
		}
	})

	projDir := t.TempDir()
	t1, err := mgr.CreateTask("storage-design", core.HarnessAgy, projDir)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	if err := mgr.ParkTask(t1.ID, "parquet compaction"); err != nil {
		t.Fatalf("ParkTask: %v", err)
	}

	// Wait for the fake agy turn to complete and finalize the parked brief.
	deadline := time.Now().Add(3 * time.Second)
	var parked []core.ParkedItem
	for time.Now().Before(deadline) {
		parked = mgr.ListParked()
		if len(parked) == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(parked) != 1 {
		t.Fatalf("expected 1 parked item after /park turn completion, got %d", len(parked))
	}
	mu.Lock()
	gotAgy := append([]string(nil), agyPrompts...)
	mu.Unlock()
	if len(gotAgy) != 1 || !strings.Contains(gotAgy[0], "parquet compaction") {
		t.Fatalf("expected self-packaged /park prompt sent to agy, got %+v", gotAgy)
	}

	item := parked[0]
	if item.Title != "Parquet Compaction Strategy" {
		t.Fatalf("expected extracted heading title, got %q", item.Title)
	}
	if strings.HasPrefix(item.Content, "```") {
		t.Fatalf("expected outer markdown fence unwrapped, got:\n%s", item.Content)
	}
	if item.FilePath == "" {
		t.Fatalf("expected .md file path saved")
	}
	diskBytes, err := os.ReadFile(item.FilePath)
	if err != nil {
		t.Fatalf("read saved .md file %q: %v", item.FilePath, err)
	}
	if !strings.Contains(string(diskBytes), "Parquet Compaction Strategy") {
		t.Fatalf("expected saved .md file to contain brief content, got:\n%s", string(diskBytes))
	}

	// Delegate the parked discussion to a DIFFERENT harness (codex)!
	t2, err := mgr.CreateTaskFromParked(item.ID, "", core.HarnessCodex, "", "", "")
	if err != nil {
		t.Fatalf("CreateTaskFromParked: %v", err)
	}
	if t2.ActiveHarness != core.HarnessCodex || t2.Name != "Parquet Compaction Strategy" {
		t.Fatalf("unexpected delegated task: %+v", t2)
	}

	if err := mgr.SendPrompt(t2.ID, "implement slice 1 now"); err != nil {
		t.Fatalf("SendPrompt on delegated task: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	var gotCodex []string
	for time.Now().Before(deadline) {
		mu.Lock()
		gotCodex = append([]string(nil), codexPrompts...)
		mu.Unlock()
		if len(gotCodex) > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(gotCodex) != 1 {
		t.Fatalf("expected codex to receive delegated prompt, got %d", len(gotCodex))
	}
	if !strings.Contains(gotCodex[0], "Parquet Compaction Strategy") || !strings.Contains(gotCodex[0], "implement slice 1 now") {
		t.Fatalf("expected delegated prompt to carry self-contained brief + user instruction, got:\n%s", gotCodex[0])
	}

	// Verify DeleteParked removes both SQLite row and .md file on disk.
	if err := mgr.DeleteParked(item.ID); err != nil {
		t.Fatalf("DeleteParked: %v", err)
	}
	if len(mgr.ListParked()) != 0 {
		t.Fatalf("expected 0 parked items after delete")
	}
	if _, err := os.Stat(item.FilePath); !os.IsNotExist(err) {
		t.Fatalf("expected .md file removed on DeleteParked")
	}
}

func TestQuickParkAndLoadParkedIntoTask(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	mgr.SetParkedDir(t.TempDir())

	var mu sync.Mutex
	var prompts []string
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, prompt string) {
			mu.Lock()
			prompts = append(prompts, prompt)
			mu.Unlock()
			f.events <- core.Event{Type: core.EventTextDelta, Text: "Let's discuss caching!", Timestamp: time.Now()}
			f.events <- core.Event{Type: core.EventTurnDone, Timestamp: time.Now()}
		}, nil), nil
	})

	task, err := mgr.CreateTask("forecast-chat", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	item, err := mgr.QuickPark(task.ID, "Cache forecast query results in DuckDB")
	if err != nil {
		t.Fatalf("QuickPark: %v", err)
	}
	if item.Title != "Cache forecast query results in DuckDB" || item.FilePath == "" {
		t.Fatalf("unexpected QuickPark item: %+v", item)
	}
	if got := mgr.ListParked(); len(got) != 1 {
		t.Fatalf("expected 1 parked item after QuickPark, got %d", len(got))
	}

	// Pick up the parked item directly into the existing active chat.
	if _, err := mgr.LoadParkedIntoTask(task.ID, item.ID); err != nil {
		t.Fatalf("LoadParkedIntoTask: %v", err)
	}
	snap, ok := mgr.Snapshot(task.ID)
	if !ok || !snap.PendingHandoff {
		t.Fatalf("expected PendingHandoff=true after LoadParkedIntoTask, got ok=%v snap=%+v", ok, snap)
	}

	// Next user message carries the parked brief + user prompt cleanly.
	if err := mgr.SendPrompt(task.ID, "What TTL makes sense here?"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(prompts)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	gotPrompts := append([]string(nil), prompts...)
	mu.Unlock()
	if len(gotPrompts) != 1 || !strings.Contains(gotPrompts[0], "Cache forecast query results in DuckDB") || !strings.Contains(gotPrompts[0], "What TTL makes sense here?") {
		t.Fatalf("expected prompt with parked brief + follow-up question, got %+v", gotPrompts)
	}
}

func TestParkedHandoffsSurviveRestart(t *testing.T) {
	w := newCronWorld(t)
	w.mgr.SetParkedDir(t.TempDir())
	item, err := w.mgr.QuickPark("", "first context")
	if err != nil {
		t.Fatal(err)
	}
	task, err := w.mgr.CreateTaskFromParked(item.ID, "", core.HarnessClaude, w.dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	existing, err := w.mgr.CreateTask("existing", core.HarnessClaude, w.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.mgr.LoadParkedIntoTask(existing.ID, item.ID); err != nil {
		t.Fatal(err)
	}
	w.mgr.Close()
	w.open()
	for _, id := range []string{task.ID, existing.ID} {
		w.mgr.mu.RLock()
		h := w.mgr.tasks[id].pendingHandoff
		w.mgr.mu.RUnlock()
		if h != buildParkedHandoff(item) {
			t.Fatalf("restored %s handoff = %q", id, h)
		}
	}
}

func TestParkFailedWritesKeepPublishedItems(t *testing.T) {
	w := newCronWorld(t)
	dir := t.TempDir()
	w.mgr.SetParkedDir(dir)
	item, err := w.mgr.QuickPark("", "keep")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.mgr.QuickPark("", "rollback"); err == nil {
		t.Fatal("save succeeded on closed store")
	}
	if err := w.mgr.DeleteParked(item.ID); err == nil {
		t.Fatal("delete succeeded on closed store")
	}
	if got := w.mgr.ListParked(); len(got) != 1 || got[0].ID != item.ID {
		t.Fatalf("published: %v", got)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*", "*.md"))
	if err != nil || len(files) != 1 || files[0] != item.FilePath {
		t.Fatalf("files %v, %v", files, err)
	}
}
