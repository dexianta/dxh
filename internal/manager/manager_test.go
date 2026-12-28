package manager

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/store"
)

type fakeAdapter struct {
	harness core.Harness
	events  chan core.Event
	prompts []string
	mu      sync.Mutex
	onPrompt  func(f *fakeAdapter, text string)
	onResp    func(f *fakeAdapter, dec core.InputDecision)
	onCancel  func(f *fakeAdapter)
	startErr  error
	resumeErr error
	promptErr  error
	cancelErr  error
	respondErr error
	resumedID  string
	closed    bool
	cbWg      sync.WaitGroup
}

func newFakeAdapter(h core.Harness, onPrompt func(*fakeAdapter, string), onResp func(*fakeAdapter, core.InputDecision)) *fakeAdapter {
	return &fakeAdapter{
		harness:  h,
		events:   make(chan core.Event, 32),
		onPrompt: onPrompt,
		onResp:   onResp,
	}
}

func (f *fakeAdapter) Harness() core.Harness    { return f.harness }
func (f *fakeAdapter) Events() <-chan core.Event { return f.events }
func (f *fakeAdapter) Start(ctx context.Context, opts adapter.StartOptions) (string, error) {
	if f.startErr != nil {
		return "", f.startErr
	}
	return "native-" + string(f.harness), nil
}
func (f *fakeAdapter) Resume(ctx context.Context, sid string, opts adapter.StartOptions) error {
	f.mu.Lock()
	f.resumedID = sid
	err := f.resumeErr
	f.mu.Unlock()
	return err
}
func (f *fakeAdapter) Prompt(ctx context.Context, text string) error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return errors.New("fake adapter closed")
	}
	err := f.promptErr
	if err == nil {
		f.prompts = append(f.prompts, text)
	}
	onPrompt := f.onPrompt
	if err == nil && onPrompt != nil {
		f.cbWg.Add(1)
	}
	f.mu.Unlock()
	if err != nil {
		return err
	}
	if onPrompt != nil {
		go func() {
			defer f.cbWg.Done()
			onPrompt(f, text)
		}()
	}
	return nil
}
func (f *fakeAdapter) Cancel(ctx context.Context) error {
	f.mu.Lock()
	closed := f.closed
	onCancel := f.onCancel
	cancelErr := f.cancelErr
	if !closed && onCancel != nil {
		f.cbWg.Add(1)
	}
	f.mu.Unlock()
	if !closed && onCancel != nil {
		go func() {
			defer f.cbWg.Done()
			onCancel(f)
		}()
	}
	return cancelErr
}
func (f *fakeAdapter) Respond(ctx context.Context, d core.InputDecision) error {
	f.mu.Lock()
	closed := f.closed
	onResp := f.onResp
	respErr := f.respondErr
	if !closed && respErr == nil && onResp != nil {
		f.cbWg.Add(1)
	}
	f.mu.Unlock()
	if respErr != nil {
		return respErr
	}
	if !closed && onResp != nil {
		go func() {
			defer f.cbWg.Done()
			onResp(f, d)
		}()
	}
	return nil
}

// emit sends evs as one of the adapter's own callbacks would: Close waits for it, and a closed
// adapter drops them. For a test ending a turn after which the manager may replace the adapter.
func (f *fakeAdapter) emit(evs ...core.Event) {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return
	}
	f.cbWg.Add(1)
	f.mu.Unlock()
	defer f.cbWg.Done()
	for _, ev := range evs {
		f.events <- ev
	}
}
func (f *fakeAdapter) Close() error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil
	}
	f.closed = true
	f.mu.Unlock()
	f.cbWg.Wait()
	close(f.events)
	return nil
}

func setTestDuration(t *testing.T, v *atomic.Int64, d time.Duration) {
	t.Helper()
	orig := v.Swap(int64(d))
	t.Cleanup(func() { v.Store(orig) })
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition not met within %v", timeout)
}

func TestManagerParallelAttentionSwitchAndKill(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	statusPath := filepath.Join(t.TempDir(), "status.txt")
	mgr, err := New(st, statusPath)
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var codexPrompts []string
	var mu sync.Mutex

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		switch h {
		case core.HarnessAgy:
			return newFakeAdapter(h,
				func(f *fakeAdapter, text string) {
					f.events <- core.Event{
						Type: core.EventInputRequest,
						InputReq: &core.InputRequest{
							ID:      "req-1",
							Kind:    core.InputKindPermission,
							Title:   "Approve shell",
							Details: "go test ./...",
						},
					}
				},
				func(f *fakeAdapter, d core.InputDecision) {
					f.events <- core.Event{Type: core.EventTextDelta, Text: "tests passed!"}
					f.events <- core.Event{Type: core.EventTurnDone}
				},
			), nil
		default:
			return newFakeAdapter(h,
				func(f *fakeAdapter, text string) {
					mu.Lock()
					codexPrompts = append(codexPrompts, text)
					mu.Unlock()
					f.events <- core.Event{Type: core.EventTextDelta, Text: "handoff received"}
					f.events <- core.Event{Type: core.EventTurnDone}
				},
				nil,
			), nil
		}
	})

	dir := t.TempDir()
	t1, err := mgr.CreateTask("auth-fix", core.HarnessAgy, dir)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if t1.PermissionMode != core.PermAuto {
		t.Fatalf("expected default PermAuto, got %q", t1.PermissionMode)
	}
	if err := mgr.SetPermissionMode(t1.ID, core.PermAsk); err != nil {
		t.Fatalf("SetPermissionMode: %v", err)
	}
	t2, err := mgr.SpawnParallelInDir(t1.ID, "api-review", core.HarnessCodex, "", "", "")
	if err != nil {
		t.Fatalf("SpawnParallel: %v", err)
	}
	if t2.Cwd != t1.Cwd {
		t.Fatalf("expected sibling cwd %q, got %q", t1.Cwd, t2.Cwd)
	}

	// Send prompt to t1 -> should enter needs_input and float to top of SortedSnapshots.
	if err := mgr.SendPrompt(t1.ID, "run tests"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(t1.ID)
		return ok && s.Task.State == core.StateNeedsInput && s.PendingInput != nil
	})

	sorted := mgr.SortedSnapshots()
	if sorted[0].Task.ID != t1.ID {
		t.Fatalf("expected needs_input task %s first, got %s", t1.ID, sorted[0].Task.ID)
	}
	// The status file is written off the manager's lock (enqueuePersist), so it lands a
	// moment after the state changes: wait for it rather than reading it once.
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		b, _ := os.ReadFile(statusPath)
		if strings.Contains(string(b), "▲1") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected status file to contain ▲1, got %q", string(b))
		}
	}

	// Approve permission -> should stream text and finish turn.
	if err := mgr.RespondInput(t1.ID, core.InputDecision{Action: "allow_once"}); err != nil {
		t.Fatalf("RespondInput: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(t1.ID)
		return ok && s.Task.State == core.StateIdle && len(s.Timeline) >= 2
	})

	// Rename t1
	if err := mgr.RenameTask(t1.ID, "auth-race-fix"); err != nil {
		t.Fatalf("RenameTask: %v", err)
	}

	// Continue t1 (agy) on codex: a new session whose first prompt carries the conversation.
	cont, err := mgr.ForkTask(context.Background(), ContinueOnRequest(t1.ID, core.HarnessCodex))
	if err != nil {
		t.Fatalf("ForkTask: %v", err)
	}
	if s, _ := mgr.Snapshot(t1.ID); s.Task.ActiveHarness != core.HarnessAgy || len(s.Timeline) < 2 {
		t.Fatalf("the original session changed: harness=%s, %d items", s.Task.ActiveHarness, len(s.Timeline))
	}
	if err := mgr.SendPrompt(cont.Task.ID, "now double check edge cases"); err != nil {
		t.Fatalf("SendPrompt after continuing: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(codexPrompts) == 1
	})
	mu.Lock()
	gotPrompt := codexPrompts[0]
	mu.Unlock()
	if !strings.Contains(gotPrompt, "Forked conversation context from agy session") || !strings.Contains(gotPrompt, "tests passed!") {
		t.Fatalf("expected handoff context in prompt, got: %q", gotPrompt)
	}

	// Kill t2
	if err := mgr.KillTask(t2.ID); err != nil {
		t.Fatalf("KillTask: %v", err)
	}
	if _, _, total := mgr.Counts(); total != 2 {
		t.Fatalf("expected 2 active tasks after kill, got %d", total)
	}
}

func TestManagerAutoApprovePermissionsButPauseQuestions(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var autoApproved bool
	var mu sync.Mutex
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h,
			func(f *fakeAdapter, text string) {
				if core.StripTopicsPromptPrefix(text) == "run tool" {
					f.events <- core.Event{
						Type: core.EventInputRequest,
						InputReq: &core.InputRequest{
							ID:      "perm-auto-1",
							Kind:    core.InputKindPermission,
							Title:   "Approve shell",
							Details: "go test ./...",
						},
					}
				} else {
					f.events <- core.Event{
						Type: core.EventInputRequest,
						InputReq: &core.InputRequest{
							ID:      "q-1",
							Kind:    core.InputKindQuestion,
							Title:   "Which database?",
							Details: "Pick SQLite or Postgres",
						},
					}
				}
			},
			func(f *fakeAdapter, d core.InputDecision) {
				if d.RequestID == "perm-auto-1" && d.Action == "allow_once" {
					mu.Lock()
					autoApproved = true
					mu.Unlock()
				}
				f.events <- core.Event{Type: core.EventTextDelta, Text: "done:" + d.Action}
				f.events <- core.Event{Type: core.EventTurnDone}
			},
		), nil
	})

	task, err := mgr.CreateTask("auto-worker", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// 1. Permission request in default auto mode -> auto-approved, completes without pausing.
	if err := mgr.SendPrompt(task.ID, "run tool"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateIdle && len(s.Timeline) >= 2
	})
	mu.Lock()
	okAuto := autoApproved
	mu.Unlock()
	if !okAuto {
		t.Fatalf("expected permission to be auto-approved in PermAuto mode")
	}

	// 2. Clarifying question in auto mode -> MUST still pause and raise StateNeedsInput.
	if err := mgr.SendPrompt(task.ID, "ask me"); err != nil {
		t.Fatalf("SendPrompt question: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateNeedsInput && s.PendingInput != nil && s.PendingInput.Kind == core.InputKindQuestion
	})
	if err := mgr.RespondInput(task.ID, core.InputDecision{RequestID: "q-1", Action: "answer", Text: "SQLite"}); err != nil {
		t.Fatalf("RespondInput question: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateIdle && s.PendingInput == nil
	})
	snapAfter, _ := mgr.Snapshot(task.ID)
	foundAnswer := false
	for _, it := range snapAfter.Timeline {
		if it.Kind == "user" && strings.Contains(it.Text, "Pick SQLite or Postgres") && strings.Contains(it.Text, "SQLite") {
			foundAnswer = true
			break
		}
	}
	if !foundAnswer {
		t.Fatalf("expected answered question recorded in timeline, got %+v", snapAfter.Timeline)
	}

	// 3. Side-effect guard must trigger on external/destructive tools (e.g. send_email) even in auto mode.
	if !isSideEffectRequest(&core.InputRequest{Kind: core.InputKindPermission, Title: "Allow gmail_send_email", Details: "to: boss@company.com"}) {
		t.Fatalf("expected gmail_send_email to trigger side-effect guard")
	}
	if isSideEffectRequest(&core.InputRequest{Kind: core.InputKindPermission, Title: "Allow run_command", Details: "go test ./..."}) {
		t.Fatalf("expected normal go test NOT to trigger side-effect guard")
	}
}

func TestManagerPollsExternalAgySessionLive(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	// Create a simulated external agy transcript mid-turn (calling run_command).
	tPath := filepath.Join(t.TempDir(), "transcript.jsonl")
	step1 := `{"type":"USER_INPUT","source":"USER_EXPLICIT","content":"Run tests","created_at":"2026-11-29T13:00:00Z"}` + "\n" +
		`{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","tool_calls":[{"name":"run_command","args":{"CommandLine":"go test"}}],"created_at":"2026-11-29T13:00:01Z"}` + "\n"
	if err := os.WriteFile(tPath, []byte(step1), 0o644); err != nil {
		t.Fatalf("write step1: %v", err)
	}

	task, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness:    core.HarnessAgy,
		SessionID:  "ext-agy-1",
		Title:      "external-agy",
		Cwd:        t.TempDir(),
		Transcript: tPath,
	}, "external-agy")
	if err != nil {
		t.Fatalf("ImportSession: %v", err)
	}

	snap, ok := mgr.Snapshot(task.ID)
	if !ok || snap.Task.State != core.StateRunning {
		t.Fatalf("expected externally active agy session to show StateRunning, got %+v", snap.Task.State)
	}

	// External agy finishes its turn by appending final PLANNER_RESPONSE.
	step2 := step1 + `{"type":"PLANNER_RESPONSE","source":"MODEL","status":"DONE","content":"All tests passed!","created_at":"2026-11-29T13:00:04Z"}` + "\n"
	if err := os.WriteFile(tPath, []byte(step2), 0o644); err != nil {
		t.Fatalf("write step2: %v", err)
	}

	mgr.pollExternalOnce()

	snap, _ = mgr.Snapshot(task.ID)
	if snap.Task.State != core.StateIdle {
		t.Fatalf("expected session to transition back to StateIdle after final response, got %v", snap.Task.State)
	}
	last := snap.Timeline[len(snap.Timeline)-1]
	if last.Kind != "assistant" || last.Text != "All tests passed!" {
		t.Fatalf("expected live-synced final assistant message, got %+v", last)
	}
}

func TestManagerAgyFollowupQueue(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	releaseFirst := make(chan struct{})
	var prompts []string
	var mu sync.Mutex

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			prompts = append(prompts, text)
			n := len(prompts)
			mu.Unlock()
			if n == 1 {
				<-releaseFirst
			}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "reply:" + text}
			f.events <- core.Event{Type: core.EventTurnDone}
		}, nil), nil
	})

	task, _ := mgr.CreateTask("agy-queue-test", core.HarnessAgy, t.TempDir())
	if err := mgr.SendPrompt(task.ID, "first turn"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	// Wait until first prompt reaches the live adapter.
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(prompts) == 1
	})

	// Second prompt while agy is busy must be queued cleanly, not sent concurrently!
	if err := mgr.SendPrompt(task.ID, "queued follow-up"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	snap, _ := mgr.Snapshot(task.ID)
	if len(snap.QueuedPrompts) != 1 || snap.QueuedPrompts[0] != "queued follow-up" {
		t.Fatalf("expected queued follow-up on snapshot, got %+v", snap.QueuedPrompts)
	}
	mu.Lock()
	if len(prompts) != 1 {
		mu.Unlock()
		t.Fatalf("expected second prompt NOT sent concurrently, prompts=%+v", prompts)
	}
	mu.Unlock()

	// Finish first turn -> queued follow-up should auto-dispatch and finish!
	close(releaseFirst)
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateIdle && len(s.QueuedPrompts) == 0 && len(prompts) == 2
	})
}

func TestImportPreservesLastMessageTime(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer mgr.Close()

	olderTime := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
	newerTime := time.Now().Add(-10 * time.Minute).UTC().Truncate(time.Second)

	// Import newer first, then open/import older afterwards.
	_, err = mgr.ImportSession(context.Background(), discover.Session{
		Harness:   core.HarnessCodex,
		SessionID: "codex-new",
		Title:     "recent-chat",
		Cwd:       t.TempDir(),
		UpdatedAt: newerTime,
	}, "")
	if err != nil {
		t.Fatalf("ImportSession newer: %v", err)
	}

	oldTask, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness:   core.HarnessCodex,
		SessionID: "codex-old",
		Title:     "two-days-ago",
		Cwd:       t.TempDir(),
		UpdatedAt: olderTime,
	}, "")
	if err != nil {
		t.Fatalf("ImportSession older: %v", err)
	}

	if !oldTask.UpdatedAt.Equal(olderTime) {
		t.Fatalf("expected imported task UpdatedAt=%v, got %v", olderTime, oldTask.UpdatedAt)
	}
	snaps := mgr.SortedSnapshots()
	if len(snaps) != 2 || snaps[0].Task.Name != "recent-chat" || snaps[1].Task.Name != "two-days-ago" {
		t.Fatalf("expected recent-chat ranked before two-days-ago, got %+v", []string{snaps[0].Task.Name, snaps[1].Task.Name})
	}
}

func TestManagerSendQueuedNowInterruptsAndDispatches(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer mgr.Close()

	cancelCh := make(chan struct{})
	var cancelOnce sync.Once
	var mu sync.Mutex
	var prompts []string

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			prompts = append(prompts, text)
			n := len(prompts)
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			if n == 1 {
				<-cancelCh
				// Simulate agy returning a cancelled error + trailing idle/error state.
				f.events <- core.Event{Type: core.EventError, Error: "cancelled"}
				f.events <- core.Event{Type: core.EventTurnDone, Error: "cancelled", Text: "Turn cancelled."}
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateError}
				return
			}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "urgent-reply:" + text}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		fa.onCancel = func(*fakeAdapter) {
			cancelOnce.Do(func() { close(cancelCh) })
		}
		return fa, nil
	})

	task, err := mgr.CreateTask("agy-urgent", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	if err := mgr.SendPrompt(task.ID, "slow turn"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		mgr.mu.RLock()
		defer mgr.mu.RUnlock()
		mt := mgr.tasks[task.ID]
		return mt.liveAdapter != nil && mt.task.State == core.StateRunning && !mt.dispatchingQueued
	})

	// Queue a follow-up, then trigger SendQueuedNow immediately.
	if err := mgr.SendPrompt(task.ID, "urgent redirect"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	if err := mgr.SendQueuedNow(task.ID); err != nil {
		t.Fatalf("SendQueuedNow: %v", err)
	}

	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		if !ok || s.Task.State != core.StateIdle || len(s.QueuedPrompts) != 0 {
			return false
		}
		for _, it := range s.Timeline {
			if it.Kind == "assistant" && strings.Contains(it.Text, "urgent-reply:urgent redirect") {
				return true
			}
		}
		return false
	})

	snap, _ := mgr.Snapshot(task.ID)
	sawCancellation := false
	for _, it := range snap.Timeline {
		if it.Kind == "error" {
			t.Fatalf("expected no error timeline item on intentional queue interrupt, got: %+v", it)
		}
		sawCancellation = sawCancellation || (it.Kind == "system" && it.Text == "Turn cancelled.")
	}
	if !sawCancellation {
		t.Fatal("expected the interrupt to stay visible after sending the queued prompt")
	}
}

func TestManagerRecordsSystemNoteAndUnexpectedExitMidTurn(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	var attempt int
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		attempt++
		cur := attempt
		return newFakeAdapter(h, func(f *fakeAdapter, _ string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			if cur == 1 {
				f.events <- core.Event{Type: core.EventSystemNote, Text: "Agent finished with no response (end_turn)."}
				f.events <- core.Event{Type: core.EventTurnDone}
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
				return
			}
			// Simulate unexpected subprocess exit mid-turn (channel closes without TurnDone).
			go func() { _ = f.Close() }()
		}, nil), nil
	})

	task, err := mgr.CreateTask("empty-turn", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	if err := mgr.SendPrompt(task.ID, "first"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateIdle
	})
	snap, _ := mgr.Snapshot(task.ID)
	foundEmpty := false
	for _, it := range snap.Timeline {
		if it.Kind == "system" && strings.Contains(it.Text, "no response (end_turn)") {
			foundEmpty = true
		}
	}
	if !foundEmpty {
		t.Fatalf("expected system note for empty response in timeline, got %+v", snap.Timeline)
	}

	// Detach so next prompt spawns attempt 2 (which exits unexpectedly mid-turn).
	mgr.DetachForNative(task.ID)
	if err := mgr.SendPrompt(task.ID, "second"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && !s.Live && s.Task.State == core.StateIdle
	})
	snap, _ = mgr.Snapshot(task.ID)
	foundExit := false
	for _, it := range snap.Timeline {
		if it.Kind == "system" && strings.Contains(it.Text, "exited before finishing") {
			foundExit = true
		}
	}
	if !foundExit {
		t.Fatalf("expected system note for unexpected mid-turn exit, got %+v", snap.Timeline)
	}
}

func TestManagerFolderPinPersistenceAndOrder(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}

	if !mgr.ToggleFolderPin("/repo/webapp") {
		t.Fatalf("expected /repo/webapp pinned")
	}
	time.Sleep(5 * time.Millisecond)
	if !mgr.ToggleFolderPin("/repo/dxh") {
		t.Fatalf("expected /repo/dxh pinned")
	}
	mgr.Close()

	// Reload from the same store to verify persistence and preserved pin timestamps.
	mgr2, err := New(st, "")
	if err != nil {
		t.Fatalf("manager.New 2: %v", err)
	}
	defer mgr2.Close()

	pinned := mgr2.PinnedFolders()
	if len(pinned) != 2 {
		t.Fatalf("expected 2 pinned folders after reload, got %+v", pinned)
	}
	if !pinned["/repo/webapp"].Before(pinned["/repo/dxh"]) {
		t.Fatalf("expected /repo/webapp pinned before /repo/dxh, got %v vs %v", pinned["/repo/webapp"], pinned["/repo/dxh"])
	}

	// Unpin removes it from PinnedFolders.
	if mgr2.ToggleFolderPin("/repo/webapp") {
		t.Fatalf("expected /repo/webapp unpinned on second toggle")
	}
	pinned = mgr2.PinnedFolders()
	if _, ok := pinned["/repo/webapp"]; ok || len(pinned) != 1 {
		t.Fatalf("expected only /repo/dxh pinned after unpin, got %+v", pinned)
	}
}

func TestClaudeMidTurnFollowUpQueuesCleanly(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	fa := newFakeAdapter(core.HarnessClaude, nil, nil)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return fa, nil
	})

	task, err := mgr.CreateTask("claude-queue-test", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Turn 1 starts running — wait briefly for the async adapter goroutine to dispatch Turn 1.
	if err := mgr.SendPrompt(task.ID, "first turn"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	startDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(startDeadline) {
		fa.mu.Lock()
		n := len(fa.prompts)
		fa.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Follow-up sent mid-turn MUST queue instead of dispatching concurrently.
	if err := mgr.SendPrompt(task.ID, "second turn queued"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	snap, ok := mgr.Snapshot(task.ID)
	if !ok || len(snap.QueuedPrompts) != 1 || snap.QueuedPrompts[0] != "second turn queued" {
		t.Fatalf("expected follow-up queued while Claude is running, got %+v", snap.QueuedPrompts)
	}
	fa.mu.Lock()
	n1 := len(fa.prompts)
	fa.mu.Unlock()
	if n1 != 1 {
		t.Fatalf("expected only 1 prompt dispatched before Turn 1 finishes, got %d", n1)
	}

	// Completing Turn 1 automatically drains & dispatches the queued Turn 2 while staying StateRunning!
	fa.events <- core.Event{Type: core.EventTurnDone}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		fa.mu.Lock()
		n := len(fa.prompts)
		fa.mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	fa.mu.Lock()
	gotPrompts := append([]string(nil), fa.prompts...)
	fa.mu.Unlock()
	if len(gotPrompts) != 2 || gotPrompts[1] != "second turn queued" {
		t.Fatalf("expected queued Claude follow-up dispatched on TurnDone, got %+v", gotPrompts)
	}
	snap, _ = mgr.Snapshot(task.ID)
	if snap.Task.State != core.StateRunning || len(snap.QueuedPrompts) != 0 {
		t.Fatalf("expected StateRunning with empty queue during Turn 2, got state=%v queue=%+v", snap.Task.State, snap.QueuedPrompts)
	}
}

func TestManagerPerProviderPermissions(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "perms.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}

	// 1. Update Codex to default ask + read-only sandbox, and Claude to guard off + acceptEdits.
	if _, err := mgr.SetProviderPermissions(core.ProviderPermissions{
		Harness:         core.HarnessCodex,
		DefaultMode:     core.PermAsk,
		NativeMode:      "never",
		Sandbox:         "read-only",
		SideEffectGuard: true,
	}); err != nil {
		t.Fatalf("SetProviderPermissions codex: %v", err)
	}
	if _, err := mgr.SetProviderPermissions(core.ProviderPermissions{
		Harness:         core.HarnessClaude,
		DefaultMode:     core.PermAuto,
		NativeMode:      "acceptEdits",
		SideEffectGuard: false,
	}); err != nil {
		t.Fatalf("SetProviderPermissions claude: %v", err)
	}

	// 2. Newly created tasks inherit their provider's DefaultMode.
	tCdx, err := mgr.CreateTask("cdx-task", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask codex: %v", err)
	}
	if tCdx.PermissionMode != core.PermAsk {
		t.Fatalf("expected codex task to inherit PermAsk default, got %q", tCdx.PermissionMode)
	}
	tCld, err := mgr.CreateTask("cld-task", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask claude: %v", err)
	}
	if tCld.PermissionMode != core.PermAuto {
		t.Fatalf("expected claude task to inherit PermAuto default, got %q", tCld.PermissionMode)
	}

	// 3. With SideEffectGuard=false on Claude, even a side-effect permission request auto-approves in auto mode.
	var mu sync.Mutex
	autoApproved := false
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h,
			func(f *fakeAdapter, _ string) {
				f.events <- core.Event{
					Type: core.EventInputRequest,
					InputReq: &core.InputRequest{
						ID:      "perm-se-1",
						Kind:    core.InputKindPermission,
						Title:   "Allow gmail_send",
						Details: "send_email to team",
					},
				}
			},
			func(f *fakeAdapter, d core.InputDecision) {
				if d.RequestID == "perm-se-1" && d.Action == "allow_once" {
					mu.Lock()
					autoApproved = true
					mu.Unlock()
				}
				f.events <- core.Event{Type: core.EventTurnDone}
			},
		), nil
	})
	if err := mgr.SendPrompt(tCld.ID, "send mail"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(tCld.ID)
		return ok && s.Task.State == core.StateIdle && s.PendingInput == nil
	})
	mu.Lock()
	gotApproved := autoApproved
	mu.Unlock()
	if !gotApproved {
		t.Fatalf("expected side-effect permission auto-approved when provider SideEffectGuard=false")
	}

	// 4. Changing native mode on an idle provider closes its idle live adapter so next turn relaunches with new flags.
	restarted, err := mgr.SetProviderPermissions(core.ProviderPermissions{
		Harness:         core.HarnessClaude,
		DefaultMode:     core.PermAuto,
		NativeMode:      "plan",
		SideEffectGuard: false,
	})
	if err != nil {
		t.Fatalf("SetProviderPermissions claude plan: %v", err)
	}
	if restarted != 1 {
		t.Fatalf("expected 1 idle claude adapter detached for next-turn relaunch, got %d", restarted)
	}

	mgr.Close()
	st.Close()

	// 5. Persisted permissions reload cleanly across manager restarts.
	st2, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer st2.Close()
	mgr2, err := New(st2, "")
	if err != nil {
		t.Fatalf("New manager 2: %v", err)
	}
	defer mgr2.Close()

	gotCdx := mgr2.ProviderPermissions(core.HarnessCodex)
	if gotCdx.DefaultMode != core.PermAsk || gotCdx.NativeMode != "never" || gotCdx.Sandbox != "read-only" || !gotCdx.SideEffectGuard {
		t.Fatalf("unexpected reloaded codex permissions: %+v", gotCdx)
	}
	gotCld := mgr2.ProviderPermissions(core.HarnessClaude)
	if gotCld.NativeMode != "plan" || gotCld.SideEffectGuard {
		t.Fatalf("unexpected reloaded claude permissions: %+v", gotCld)
	}
}

func TestManagerCompactTaskAndWorktree(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	// 1. CompactTask starts a fresh Run on the same harness, arms PendingHandoff, and resets context meter.
	task, err := mgr.CreateTaskWithOptions("long-chat", core.HarnessClaude, t.TempDir(), "sonnet", "high")
	if err != nil {
		t.Fatalf("CreateTaskWithOptions: %v", err)
	}
	origRunID := task.ActiveRunID
	mgr.mu.Lock()
	mgr.tasks[task.ID].timeline = append(mgr.tasks[task.ID].timeline,
		TimelineItem{Kind: "user", Harness: core.HarnessClaude, Text: "refactor auth middleware"},
		TimelineItem{Kind: "assistant", Harness: core.HarnessClaude, Text: "Moved JWT parsing to auth.go."},
	)
	mgr.tasks[task.ID].contextTokens = 175000
	mgr.tasks[task.ID].contextWindow = 200000
	mgr.mu.Unlock()

	if err := mgr.CompactTask(task.ID, "keep focus on token refresh"); err != nil {
		t.Fatalf("CompactTask: %v", err)
	}
	snap, ok := mgr.Snapshot(task.ID)
	if !ok {
		t.Fatalf("Snapshot missing after compact")
	}
	if snap.Task.ActiveHarness != core.HarnessClaude || snap.Task.ActiveRunID == origRunID {
		t.Fatalf("expected new RunID on same harness, got harness=%s run=%s (orig=%s)", snap.Task.ActiveHarness, snap.Task.ActiveRunID, origRunID)
	}
	if !snap.PendingHandoff || snap.ContextTokens != 0 {
		t.Fatalf("expected PendingHandoff=true and ContextTokens=0, got handoff=%v ctx=%d", snap.PendingHandoff, snap.ContextTokens)
	}
	mgr.mu.RLock()
	handoff := mgr.tasks[task.ID].pendingHandoff
	mgr.mu.RUnlock()
	if !strings.Contains(handoff, "refactor auth middleware") || !strings.Contains(handoff, "keep focus on token refresh") {
		t.Fatalf("expected compact handoff to include prior turn and focus:\n%s", handoff)
	}

	// 2. CreateWorktree creates an isolated git worktree under .dxh/worktrees/ without dirtying git status.
	repo := t.TempDir()
	runGit := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init")
	runGit("config", "user.email", "test@dxh.local")
	runGit("config", "user.name", "DXH Test")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "init")

	if !IsGitRepo(repo) {
		t.Fatalf("expected IsGitRepo(repo)=true")
	}
	wtPath, branch, err := CreateWorktree(repo, "Fix Auth!")
	if err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	if !strings.Contains(wtPath, filepath.Join(".dxh", "worktrees", "fix-auth")) || branch != "dxh/fix-auth" {
		t.Fatalf("unexpected worktree path=%q branch=%q", wtPath, branch)
	}
	if _, err := os.Stat(filepath.Join(wtPath, "README.md")); err != nil {
		t.Fatalf("expected README.md checked out in worktree: %v", err)
	}
	if status := runGit("status", "--porcelain"); status != "" {
		t.Fatalf("expected parent repo git status clean after CreateWorktree, got:\n%s", status)
	}
}

func TestSendPromptDoesNotQueueWhenExternalActiveWithoutLiveAdapter(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var mu sync.Mutex
	var prompts []string
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			prompts = append(prompts, text)
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "handled: " + text}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})

	task, err := mgr.CreateTask("ghost-running", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Simulate an externally-probed / post-restart ghost StateRunning with no liveAdapter.
	mgr.mu.Lock()
	mt := mgr.tasks[task.ID]
	mt.task.State = core.StateRunning
	mt.externalActive = true
	mt.lastActivity = "External · thinking…"
	mgr.mu.Unlock()

	if err := mgr.SendPrompt(task.ID, "issue here"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}

	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		n := len(prompts)
		mu.Unlock()
		s, ok := mgr.Snapshot(task.ID)
		return ok && n == 1 && len(s.QueuedPrompts) == 0 && s.Task.State == core.StateIdle
	})
}

func TestSendQueuedNowDispatchesWhenNoLiveAdapter(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var mu sync.Mutex
	var prompts []string
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			prompts = append(prompts, text)
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "ok:" + text}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})

	task, err := mgr.CreateTask("stuck-queue", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// Simulate stranded queue items on a task with StateRunning + externalActive + liveAdapter == nil.
	mgr.mu.Lock()
	mt := mgr.tasks[task.ID]
	mt.task.State = core.StateRunning
	mt.externalActive = true
	mt.queuedPrompts = []queuedPrompt{{text: "first queued"}, {text: "second queued"}}
	mgr.mu.Unlock()

	if err := mgr.SendQueuedNow(task.ID); err != nil {
		t.Fatalf("SendQueuedNow: %v", err)
	}

	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		got := append([]string(nil), prompts...)
		mu.Unlock()
		s, ok := mgr.Snapshot(task.ID)
		return ok && len(got) == 2 && got[0] == "first queued" && got[1] == "second queued" && len(s.QueuedPrompts) == 0 && s.Task.State == core.StateIdle
	})
}

func TestSendQueuedNowForceRestartsHungAdapter(t *testing.T) {
	setTestDuration(t, &forceEscalateAfterNs, 20*time.Millisecond)

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var mu sync.Mutex
	var spawned int
	var firstAd *fakeAdapter
	var gotPrompts []string

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		mu.Lock()
		spawned++
		idx := spawned
		mu.Unlock()

		var fa *fakeAdapter
		fa = newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			gotPrompts = append(gotPrompts, text)
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			if idx == 1 {
				// Hung adapter: never emits TurnDone even when Cancel is called.
				return
			}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "fresh reply"}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		if idx == 1 {
			mu.Lock()
			firstAd = fa
			mu.Unlock()
		}
		return fa, nil
	})

	task, err := mgr.CreateTask("hung-turn", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "hung prompt"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Live && s.Task.State == core.StateRunning
	})

	if err := mgr.SendPrompt(task.ID, "rescue prompt"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	// First SendQueuedNow triggers polite cancel; hung adapter ignores it.
	if err := mgr.SendQueuedNow(task.ID); err != nil {
		t.Fatalf("SendQueuedNow 1: %v", err)
	}
	snap, ok := mgr.Snapshot(task.ID)
	if !ok || !snap.InterruptingQueue {
		t.Fatalf("expected InterruptingQueue=true after first SendQueuedNow, got %+v", snap)
	}

	time.Sleep(35 * time.Millisecond)

	// Second SendQueuedNow escalates by closing hung adapter and dispatching on a fresh resumed adapter.
	if err := mgr.SendQueuedNow(task.ID); err != nil {
		t.Fatalf("SendQueuedNow 2: %v", err)
	}

	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		nSpawned := spawned
		ps := append([]string(nil), gotPrompts...)
		ad1 := firstAd
		mu.Unlock()
		ad1Closed := false
		if ad1 != nil {
			ad1.mu.Lock()
			ad1Closed = ad1.closed
			ad1.mu.Unlock()
		}
		s, ok := mgr.Snapshot(task.ID)
		return ok && nSpawned == 2 && ad1Closed && len(ps) == 2 && ps[1] == "rescue prompt" && s.Task.State == core.StateIdle && len(s.QueuedPrompts) == 0
	})
}

func TestSendQueuedNowRecoversWhenCancelReturnsError(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var mu sync.Mutex
	spawned := 0
	var gotPrompts []string

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		mu.Lock()
		spawned++
		idx := spawned
		mu.Unlock()

		fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			gotPrompts = append(gotPrompts, text)
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			if idx == 1 {
				return
			}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "recovered"}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		if idx == 1 {
			fa.cancelErr = errors.New("broken pipe")
		}
		return fa, nil
	})

	task, err := mgr.CreateTask("broken-cancel", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "turn 1"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Live && s.Task.State == core.StateRunning
	})
	if err := mgr.SendPrompt(task.ID, "turn 2"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	if err := mgr.SendQueuedNow(task.ID); err != nil {
		t.Fatalf("SendQueuedNow should recover from broken pipe, got error: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		nSpawned := spawned
		ps := append([]string(nil), gotPrompts...)
		mu.Unlock()
		s, ok := mgr.Snapshot(task.ID)
		return ok && nSpawned == 2 && len(ps) == 2 && ps[1] == "turn 2" && s.Task.State == core.StateIdle && len(s.QueuedPrompts) == 0
	})
}

func TestCancelTurnClearsStaleExternalActiveAndEscalatesHungAdapter(t *testing.T) {
	setTestDuration(t, &forceEscalateAfterNs, 20*time.Millisecond)

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	// 1. Stale externalActive clears immediately on CancelTurn.
	task1, err := mgr.CreateTask("ext-cancel", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 1: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task1.ID].task.State = core.StateRunning
	mgr.tasks[task1.ID].externalActive = true
	mgr.mu.Unlock()

	if err := mgr.CancelTurn(task1.ID); err != nil {
		t.Fatalf("CancelTurn ext: %v", err)
	}
	if s, ok := mgr.Snapshot(task1.ID); !ok || s.Task.State != core.StateIdle {
		t.Fatalf("expected stale externalActive task to return to Idle, got %+v", s.Task.State)
	}

	// 2. Hung live adapter force-closes on second CancelTurn after forceEscalateAfter.
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, _ string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		}, nil), nil
	})
	task2, err := mgr.CreateTask("hung-cancel", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 2: %v", err)
	}
	if err := mgr.SendPrompt(task2.ID, "stuck"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task2.ID)
		return ok && s.Live && s.Task.State == core.StateRunning
	})
	if err := mgr.CancelTurn(task2.ID); err != nil {
		t.Fatalf("CancelTurn 1: %v", err)
	}
	time.Sleep(35 * time.Millisecond)
	if err := mgr.CancelTurn(task2.ID); err != nil {
		t.Fatalf("CancelTurn 2: %v", err)
	}
	if s, ok := mgr.Snapshot(task2.ID); !ok || s.Task.State != core.StateIdle || s.Live {
		t.Fatalf("expected second CancelTurn to force-close hung adapter and return to Idle, got state=%v live=%v", s.Task.State, s.Live)
	}
}

func TestDeadAdapterTransparentReconnectAllHarnesses(t *testing.T) {
	setTestDuration(t, &retryBackoffNs, 5*time.Millisecond)

	for _, harness := range []core.Harness{core.HarnessAgy, core.HarnessClaude, core.HarnessCodex} {
		t.Run(string(harness), func(t *testing.T) {
			st, err := store.Open(":memory:")
			if err != nil {
				t.Fatalf("open store: %v", err)
			}
			defer st.Close()
			mgr, err := New(st, "")
			if err != nil {
				t.Fatalf("New manager: %v", err)
			}
			defer mgr.Close()

			var mu sync.Mutex
			spawned := 0
			var ad1, ad2 *fakeAdapter
			var delivered []string

			mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
				mu.Lock()
				spawned++
				idx := spawned
				mu.Unlock()

				fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
					mu.Lock()
					delivered = append(delivered, text)
					mu.Unlock()
					f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
					f.events <- core.Event{Type: core.EventTextDelta, Text: "reply:" + text}
					f.events <- core.Event{Type: core.EventTurnDone}
					f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
				}, nil)
				mu.Lock()
				if idx == 1 {
					ad1 = fa
				} else if idx == 2 {
					ad2 = fa
				}
				mu.Unlock()
				return fa, nil
			})

			task, err := mgr.CreateTask("reconnect-"+string(harness), harness, t.TempDir())
			if err != nil {
				t.Fatalf("CreateTask: %v", err)
			}

			// Turn 1 establishes a warm liveAdapter with nativeID.
			if err := mgr.SendPrompt(task.ID, "turn 1"); err != nil {
				t.Fatalf("SendPrompt 1: %v", err)
			}
			waitUntil(t, 2*time.Second, func() bool {
				s, ok := mgr.Snapshot(task.ID)
				return ok && s.Live && s.Task.State == core.StateIdle && len(s.Timeline) >= 2
			})

			// Simulate subprocess pipe dying while idle between turns.
			mu.Lock()
			ad1.mu.Lock()
			ad1.promptErr = errors.New("broken pipe")
			ad1.mu.Unlock()
			mu.Unlock()

			// Turn 2 should transparently close dead ad1, resume on fresh ad2, and succeed with no error item.
			if err := mgr.SendPrompt(task.ID, "turn 2"); err != nil {
				t.Fatalf("SendPrompt 2: %v", err)
			}
			waitUntil(t, 2*time.Second, func() bool {
				mu.Lock()
				got := append([]string(nil), delivered...)
				n := spawned
				mu.Unlock()
				s, ok := mgr.Snapshot(task.ID)
				return ok && n == 2 && len(got) == 2 && got[1] == "turn 2" && s.Task.State == core.StateIdle
			})

			mu.Lock()
			resumed := ad2.resumedID
			mu.Unlock()
			if resumed != "native-"+string(harness) {
				t.Fatalf("expected reconnect to resume native session %q, got %q", "native-"+string(harness), resumed)
			}
			snap, _ := mgr.Snapshot(task.ID)
			for _, it := range snap.Timeline {
				if it.Kind == "error" {
					t.Fatalf("expected transparent reconnect without error timeline item, got %+v", it)
				}
			}
		})
	}
}

func TestTransientResumeAndStartRetryPreservesSession(t *testing.T) {
	setTestDuration(t, &retryBackoffNs, 5*time.Millisecond)

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	// 1. Transient Resume failure on attempt 1 should retry Resume on attempt 2 (preserving nativeID, NOT falling back to Start).
	var mu sync.Mutex
	resumeAttempts := 0
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		mu.Lock()
		resumeAttempts++
		attempt := resumeAttempts
		mu.Unlock()
		fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "resumed ok"}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		if attempt == 1 {
			fa.resumeErr = errors.New("temporary daemon busy")
		}
		return fa, nil
	})

	task1, err := mgr.CreateTask("retry-resume", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 1: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task1.ID].nativeID = "existing-session-42"
	mgr.mu.Unlock()

	if err := mgr.SendPrompt(task1.ID, "continue"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task1.ID)
		return ok && s.Task.State == core.StateIdle && s.LastAssistant == "resumed ok"
	})
	snap1, _ := mgr.Snapshot(task1.ID)
	if snap1.NativeID != "existing-session-42" {
		t.Fatalf("expected retry to preserve existing native session ID, got %q", snap1.NativeID)
	}

	// 2. Transient Start failure on attempt 1 should retry Start on attempt 2 and succeed.
	startAttempts := 0
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		mu.Lock()
		startAttempts++
		attempt := startAttempts
		mu.Unlock()
		fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "started ok"}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		if attempt == 1 {
			fa.startErr = errors.New("cold start hiccup")
		}
		return fa, nil
	})
	task2, err := mgr.CreateTask("retry-start", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 2: %v", err)
	}
	if err := mgr.SendPrompt(task2.ID, "hello"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task2.ID)
		return ok && s.Task.State == core.StateIdle && s.LastAssistant == "started ok"
	})
}

func TestQueuedPromptTransparentReconnectAfterTurnDone(t *testing.T) {
	setTestDuration(t, &retryBackoffNs, 5*time.Millisecond)

	for _, harness := range []core.Harness{core.HarnessAgy, core.HarnessClaude} {
		t.Run(string(harness), func(t *testing.T) {
			st, err := store.Open(":memory:")
			if err != nil {
				t.Fatalf("open store: %v", err)
			}
			defer st.Close()
			mgr, err := New(st, "")
			if err != nil {
				t.Fatalf("New manager: %v", err)
			}
			defer mgr.Close()

			var mu sync.Mutex
			spawned := 0
			turn1Started := make(chan *fakeAdapter, 1)
			var delivered []string

			mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
				mu.Lock()
				spawned++
				idx := spawned
				mu.Unlock()
				return newFakeAdapter(h, func(f *fakeAdapter, text string) {
					mu.Lock()
					delivered = append(delivered, text)
					mu.Unlock()
					f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
					if idx == 1 {
						turn1Started <- f
						return
					}
					f.events <- core.Event{Type: core.EventTextDelta, Text: "done:" + text}
					f.events <- core.Event{Type: core.EventTurnDone}
					f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
				}, nil), nil
			})

			task, err := mgr.CreateTask("queued-reconnect-"+string(harness), harness, t.TempDir())
			if err != nil {
				t.Fatalf("CreateTask: %v", err)
			}
			if err := mgr.SendPrompt(task.ID, "turn 1"); err != nil {
				t.Fatalf("SendPrompt 1: %v", err)
			}
			var ad1 *fakeAdapter
			select {
			case ad1 = <-turn1Started:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for turn 1 start")
			}
			waitUntil(t, 2*time.Second, func() bool {
				s, ok := mgr.Snapshot(task.ID)
				return ok && s.Live && s.Task.State == core.StateRunning
			})

			// Queue Turn 2 while Turn 1 is active.
			if err := mgr.SendPrompt(task.ID, "queued turn 2"); err != nil {
				t.Fatalf("SendPrompt 2: %v", err)
			}
			// Simulate ad1's pipe dying right as Turn 1 finishes.
			ad1.mu.Lock()
			ad1.promptErr = errors.New("epipe after turn 1")
			ad1.mu.Unlock()
			ad1.emit(
				core.Event{Type: core.EventTurnDone},
				core.Event{Type: core.EventStateChanged, State: core.StateIdle},
			)

			// Manager should automatically respawn ad2, resume nativeID, and deliver queued Turn 2.
			waitUntil(t, 2*time.Second, func() bool {
				mu.Lock()
				n := spawned
				got := append([]string(nil), delivered...)
				mu.Unlock()
				s, ok := mgr.Snapshot(task.ID)
				return ok && n == 2 && len(got) == 2 && got[1] == "queued turn 2" && s.Task.State == core.StateIdle && len(s.QueuedPrompts) == 0
			})
		})
	}
}

func TestWatchdogAutoEscalatesHungInterruptCancelAndStrandedIdleQueue(t *testing.T) {
	setTestDuration(t, &autoEscalateAfterNs, 20*time.Millisecond)
	setTestDuration(t, &retryBackoffNs, 5*time.Millisecond)

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var mu sync.Mutex
	spawned := 0
	var delivered []string
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		mu.Lock()
		spawned++
		idx := spawned
		mu.Unlock()
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			delivered = append(delivered, text)
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			body := core.StripTopicsPromptPrefix(text)
			if idx == 1 || body == "hung-cancel-turn" {
				// Hung turn that ignores Cancel.
				return
			}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "ok:" + body}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})

	// 1. Hung queue interrupt auto-escalates via reconcileQueuesOnce without a second manual Enter.
	task1, err := mgr.CreateTask("watchdog-interrupt", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 1: %v", err)
	}
	if err := mgr.SendPrompt(task1.ID, "hung turn"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task1.ID)
		return ok && s.Live && s.Task.State == core.StateRunning
	})
	if err := mgr.SendPrompt(task1.ID, "auto-rescued queued"); err != nil {
		t.Fatalf("SendPrompt queued: %v", err)
	}
	if err := mgr.SendQueuedNow(task1.ID); err != nil {
		t.Fatalf("SendQueuedNow: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	mgr.reconcileQueuesOnce()

	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task1.ID)
		return ok && s.Task.State == core.StateIdle && len(s.QueuedPrompts) == 0 && s.LastAssistant == "ok:auto-rescued queued"
	})

	// 2. Stranded queue item on an Idle task is auto-drained by reconcileQueuesOnce.
	task2, err := mgr.CreateTask("watchdog-idle-drain", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 2: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task2.ID].queuedPrompts = []queuedPrompt{{text: "stranded on idle"}}
	mgr.mu.Unlock()
	mgr.reconcileQueuesOnce()

	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task2.ID)
		return ok && s.Task.State == core.StateIdle && len(s.QueuedPrompts) == 0 && s.LastAssistant == "ok:stranded on idle"
	})

	// 3. Hung explicit CancelTurn auto-escalates via reconcileQueuesOnce.
	task3, err := mgr.CreateTask("watchdog-cancel", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 3: %v", err)
	}
	if err := mgr.SendPrompt(task3.ID, "hung-cancel-turn"); err != nil {
		t.Fatalf("SendPrompt 3: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task3.ID)
		return ok && s.Live && s.Task.State == core.StateRunning
	})
	if err := mgr.CancelTurn(task3.ID); err != nil {
		t.Fatalf("CancelTurn: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	mgr.reconcileQueuesOnce()

	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task3.ID)
		return ok && s.Task.State == core.StateIdle && !s.Live
	})
}

func TestManagerRecoversTimerAcrossRestartAndLiveIdleWakeup(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "timer.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}

	dir := t.TempDir()
	trPath := filepath.Join(dir, "transcript.jsonl")
	initialTS := time.Now().Add(-2 * time.Minute)
	initialDoc := strings.Join([]string{
		`{"type":"USER_INPUT","content":"<USER_REQUEST>watch deploy</USER_REQUEST>","created_at":"` + initialTS.UTC().Format(time.RFC3339) + `"}`,
		`{"type":"GENERIC","status":"RUNNING","content":"Tool is running as a background task with task id: conv-timer/task-10\nTask Description: Timer: 30m, Prompt: Check deploy status"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Scheduled a 30m timer to check deploy.","created_at":"` + initialTS.UTC().Format(time.RFC3339) + `"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trPath, []byte(initialDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(trPath, initialTS, initialTS)

	task, err := mgr.ImportSession(context.Background(), discover.Session{
		Harness:    core.HarnessAgy,
		SessionID:  "conv-timer",
		Title:      "deploy-watch",
		Cwd:        dir,
		Transcript: trPath,
		UpdatedAt:  initialTS,
	}, "")
	if err != nil {
		t.Fatalf("ImportSession: %v", err)
	}
	mgr.Close()
	st.Close()

	// 1. Timer fires & completes WHILE dxh is restarted (transcript ModTime > stored UpdatedAt, session now DONE).
	firedTS := time.Now()
	firedDoc := initialDoc + strings.Join([]string{
		`{"type":"SYSTEM_MESSAGE","status":"DONE","content":"[Message] sender=conv-timer/task-10 content=Check deploy status","created_at":"` + firedTS.UTC().Format(time.RFC3339) + `"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Deploy finished cleanly and all health checks are green.","created_at":"` + firedTS.UTC().Format(time.RFC3339) + `"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trPath, []byte(firedDoc), 0o644); err != nil {
		t.Fatal(err)
	}

	st2, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer st2.Close()
	mgr2, err := New(st2, "")
	if err != nil {
		t.Fatalf("New manager 2: %v", err)
	}
	defer mgr2.Close()
	mgr2.mu.Lock()
	mgr2.tasks[task.ID].transcriptPath = trPath
	mgr2.mu.Unlock()

	// Initial poll after restart MUST re-hydrate the missed timer reply even though active=false!
	mgr2.pollExternalOnce()
	snap, ok := mgr2.Snapshot(task.ID)
	if !ok {
		t.Fatalf("snapshot missing after restart")
	}
	if !strings.Contains(snap.LastAssistant, "Deploy finished cleanly") {
		t.Fatalf("expected restart poll to hydrate missed timer completion, got LastAssistant=%q", snap.LastAssistant)
	}

	// 2. Live idle agy session picks up an autonomous timer wakeup written to disk without a local prompt!
	fa := newFakeAdapter(core.HarnessAgy, nil, nil)
	mgr2.mu.Lock()
	mgr2.tasks[task.ID].liveAdapter = fa
	mgr2.tasks[task.ID].task.State = core.StateIdle
	mgr2.tasks[task.ID].lastLocalTurnAt = time.Now().Add(-10 * time.Second)
	mgr2.mu.Unlock()

	wakeTS := time.Now().Add(2 * time.Second)
	wakeDoc := firedDoc + strings.Join([]string{
		`{"type":"SYSTEM_MESSAGE","status":"DONE","content":"[Message] sender=conv-timer/task-11 content=Second check","created_at":"` + wakeTS.UTC().Format(time.RFC3339) + `"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","content":"Second timer check: metrics look steady.","created_at":"` + wakeTS.UTC().Format(time.RFC3339) + `"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trPath, []byte(wakeDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(trPath, wakeTS, wakeTS)

	mgr2.pollExternalOnce()
	snap2, _ := mgr2.Snapshot(task.ID)
	if !strings.Contains(snap2.LastAssistant, "Second timer check") {
		t.Fatalf("expected live idle agy session to hydrate autonomous timer wakeup, got LastAssistant=%q", snap2.LastAssistant)
	}

	// 3. Autonomous wakeup mid-tool-call on live idle agy flips StateRunning and returns to Idle on finish.
	midTS := time.Now().Add(4 * time.Second)
	midDoc := wakeDoc + strings.Join([]string{
		`{"type":"SYSTEM_MESSAGE","status":"DONE","content":"[Message] sender=conv-timer/task-12 content=Third check","created_at":"` + midTS.UTC().Format(time.RFC3339) + `"}`,
		`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"run_command"}],"created_at":"` + midTS.UTC().Format(time.RFC3339) + `"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(trPath, []byte(midDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(trPath, midTS, midTS)

	mgr2.pollExternalOnce()
	snapMid, _ := mgr2.Snapshot(task.ID)
	if snapMid.Task.State != core.StateRunning || !strings.Contains(snapMid.LastActivity, "run_command") {
		t.Fatalf("expected live idle agy mid-wakeup tool call to show StateRunning (run_command), got state=%v act=%q", snapMid.Task.State, snapMid.LastActivity)
	}

	doneTS := time.Now().Add(6 * time.Second)
	doneDoc := midDoc + `{"type":"PLANNER_RESPONSE","status":"DONE","content":"Third check complete.","created_at":"` + doneTS.UTC().Format(time.RFC3339) + `"}` + "\n"
	if err := os.WriteFile(trPath, []byte(doneDoc), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(trPath, doneTS, doneTS)

	mgr2.pollExternalOnce()
	snapDone, _ := mgr2.Snapshot(task.ID)
	if snapDone.Task.State != core.StateIdle || !strings.Contains(snapDone.LastAssistant, "Third check complete.") {
		t.Fatalf("expected live idle agy to return to Idle with hydrated reply, got state=%v last=%q", snapDone.Task.State, snapDone.LastAssistant)
	}

	// 4. External edit to a live idle Claude session hydrates new reply AND detaches stale idle adapter.
	clPath := filepath.Join(dir, "claude-ext.jsonl")
	clTS1 := time.Now().Add(-30 * time.Second)
	clDoc1 := `{"type":"user","timestamp":"` + clTS1.UTC().Format(time.RFC3339) + `","message":{"role":"user","content":"hello"}}` + "\n" +
		`{"type":"assistant","timestamp":"` + clTS1.UTC().Format(time.RFC3339) + `","message":{"role":"assistant","content":[{"type":"text","text":"initial reply"}]}}` + "\n"
	if err := os.WriteFile(clPath, []byte(clDoc1), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(clPath, clTS1, clTS1)
	clTask, err := mgr2.ImportSession(context.Background(), discover.Session{
		Harness:    core.HarnessClaude,
		SessionID:  "claude-ext",
		Title:      "claude-watch",
		Cwd:        dir,
		Transcript: clPath,
		UpdatedAt:  clTS1,
	}, "")
	if err != nil {
		t.Fatalf("ImportSession claude: %v", err)
	}
	clFake := newFakeAdapter(core.HarnessClaude, nil, nil)
	mgr2.mu.Lock()
	mgr2.tasks[clTask.ID].liveAdapter = clFake
	mgr2.tasks[clTask.ID].task.State = core.StateIdle
	mgr2.tasks[clTask.ID].lastLocalTurnAt = time.Now().Add(-15 * time.Second)
	mgr2.mu.Unlock()

	clTS2 := time.Now()
	clDoc2 := clDoc1 + `{"type":"assistant","timestamp":"` + clTS2.UTC().Format(time.RFC3339) + `","message":{"role":"assistant","content":[{"type":"text","text":"external terminal reply"}]}}` + "\n"
	if err := os.WriteFile(clPath, []byte(clDoc2), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(clPath, clTS2, clTS2)

	mgr2.pollExternalOnce()
	clSnap, _ := mgr2.Snapshot(clTask.ID)
	if !strings.Contains(clSnap.LastAssistant, "external terminal reply") || clSnap.Live {
		t.Fatalf("expected external Claude edit to hydrate reply and detach stale idle adapter, got live=%v last=%q", clSnap.Live, clSnap.LastAssistant)
	}
}

func TestTransientResumeErrorPreservesNativeIDAndOnlyMissingFallsBack(t *testing.T) {
	setTestDuration(t, &retryBackoffNs, 5*time.Millisecond)

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	// Case 1: Persistent transient resume failure must NOT wipe nativeID or silently call Start().
	var mu sync.Mutex
	startCalled := 0
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		fa := newFakeAdapter(h, nil, nil)
		fa.resumeErr = errors.New("daemon timeout: connection reset")
		return &startCountingAdapter{
			fakeAdapter: fa,
			onStart: func() {
				mu.Lock()
				startCalled++
				mu.Unlock()
			},
		}, nil
	})

	task1, err := mgr.CreateTask("preserve-id", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 1: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task1.ID].nativeID = "keep-me-123"
	mgr.mu.Unlock()

	if err := mgr.SendPrompt(task1.ID, "hello"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task1.ID)
		return ok && s.Task.State == core.StateError
	})
	snap1, _ := mgr.Snapshot(task1.ID)
	if snap1.NativeID != "keep-me-123" {
		t.Fatalf("transient resume error overwrote nativeID: got %q", snap1.NativeID)
	}
	mu.Lock()
	sc := startCalled
	mu.Unlock()
	if sc != 0 {
		t.Fatalf("transient resume error must not fall back to Start(), got %d Start calls", sc)
	}

	// Case 2: Missing session error SHOULD fall back to Start(), emit system note, and attach handoff.
	var receivedPrompt string
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			receivedPrompt = text
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "fresh ok"}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		fa.resumeErr = adapter.ErrSessionNotFound
		return fa, nil
	})

	task2, err := mgr.CreateTask("missing-fallback", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 2: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task2.ID].nativeID = "deleted-old-session"
	mgr.tasks[task2.ID].timeline = append(mgr.tasks[task2.ID].timeline, TimelineItem{
		Kind:    "assistant",
		Harness: core.HarnessCodex,
		Text:    "Earlier work summary",
	})
	mgr.mu.Unlock()

	if err := mgr.SendPrompt(task2.ID, "keep going"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task2.ID)
		return ok && s.Task.State == core.StateIdle && s.LastAssistant == "fresh ok"
	})
	snap2, _ := mgr.Snapshot(task2.ID)
	if snap2.NativeID != "native-codex" {
		t.Fatalf("expected fresh nativeID, got %q", snap2.NativeID)
	}
	sawNote := false
	for _, it := range snap2.Timeline {
		if it.Kind == "system" && strings.Contains(it.Text, "not found") {
			sawNote = true
		}
	}
	if !sawNote {
		t.Fatalf("expected explicit system note on missing-session fallback, timeline=%+v", snap2.Timeline)
	}
	mu.Lock()
	rp := receivedPrompt
	mu.Unlock()
	if !strings.Contains(rp, "Earlier work summary") || !strings.Contains(rp, "keep going") {
		t.Fatalf("expected handoff context attached on missing-session fallback, got %q", rp)
	}
}

type startCountingAdapter struct {
	*fakeAdapter
	onStart func()
}

func (s *startCountingAdapter) Start(ctx context.Context, opts adapter.StartOptions) (string, error) {
	if s.onStart != nil {
		s.onStart()
	}
	return s.fakeAdapter.Start(ctx, opts)
}

func TestQueuedPromptPausesOnTurnErrorAndCrashInsteadOfSwallowing(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var mu sync.Mutex
	var delivered []string
	turn1Ready := make(chan *fakeAdapter, 2)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			delivered = append(delivered, text)
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			body := core.StripTopicsPromptPrefix(text)
			if body == "turn1-fail" || body == "turn1-crash" {
				turn1Ready <- f
				return
			}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "ran:" + text}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil), nil
	})

	// Case 1: Turn 1 fails with EventTurnDone{Error} while Turn 2 is queued.
	task1, err := mgr.CreateTask("queue-pause-err", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 1: %v", err)
	}
	if err := mgr.SendPrompt(task1.ID, "turn1-fail"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	ad1 := <-turn1Ready
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task1.ID)
		return ok && s.Task.State == core.StateRunning
	})
	if err := mgr.SendPrompt(task1.ID, "turn2-should-pause"); err != nil {
		t.Fatalf("SendPrompt queued: %v", err)
	}
	ad1.events <- core.Event{Type: core.EventTurnDone, Error: "compile failed"}
	ad1.events <- core.Event{Type: core.EventStateChanged, State: core.StateError}

	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task1.ID)
		return ok && s.Task.State == core.StateError && s.QueuePaused
	})
	snap1, _ := mgr.Snapshot(task1.ID)
	if len(snap1.QueuedPrompts) != 1 || snap1.QueuedPrompts[0] != "turn2-should-pause" {
		t.Fatalf("expected queued prompt preserved & paused after error, got %+v", snap1.QueuedPrompts)
	}
	sawErr := false
	for _, it := range snap1.Timeline {
		if it.Kind == "error" && strings.Contains(it.Text, "compile failed") {
			sawErr = true
		}
	}
	if !sawErr {
		t.Fatalf("expected turn 1 error recorded on timeline instead of swallowed, got %+v", snap1.Timeline)
	}

	// Explicit SendQueuedNow unpauses and sends the queued prompt.
	if err := mgr.SendQueuedNow(task1.ID); err != nil {
		t.Fatalf("SendQueuedNow 1: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task1.ID)
		return ok && s.Task.State == core.StateIdle && !s.QueuePaused && len(s.QueuedPrompts) == 0 && s.LastAssistant == "ran:turn2-should-pause"
	})

	// Case 2: Subprocess crashes mid-turn while a prompt is queued -> watchdog must NOT blindly fire it.
	task2, err := mgr.CreateTask("queue-pause-crash", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 2: %v", err)
	}
	if err := mgr.SendPrompt(task2.ID, "turn1-crash"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	ad2 := <-turn1Ready
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task2.ID)
		return ok && s.Task.State == core.StateRunning
	})
	if err := mgr.SendPrompt(task2.ID, "turn2-after-crash"); err != nil {
		t.Fatalf("SendPrompt queued 2: %v", err)
	}
	_ = ad2.Close()

	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task2.ID)
		return ok && s.Task.State == core.StateIdle && !s.Live && s.QueuePaused
	})
	// Watchdog tick must leave paused queue untouched.
	mgr.reconcileQueuesOnce()
	time.Sleep(30 * time.Millisecond)
	snap2, _ := mgr.Snapshot(task2.ID)
	if len(snap2.QueuedPrompts) != 1 || !snap2.QueuePaused {
		t.Fatalf("watchdog must not auto-drain queue paused after crash, got paused=%v queued=%+v", snap2.QueuePaused, snap2.QueuedPrompts)
	}
}

func TestStaleAdapterDispatchIgnoredAfterCompact(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	oldPrompts := 0
	var mu sync.Mutex
	oldAd := newFakeAdapter(core.HarnessAgy, func(f *fakeAdapter, text string) {
		mu.Lock()
		oldPrompts++
		mu.Unlock()
	}, nil)

	task, err := mgr.CreateTask("switch-guard", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task.ID].liveAdapter = oldAd
	oldRunID := mgr.tasks[task.ID].task.ActiveRunID
	mgr.mu.Unlock()

	if err := mgr.CompactTask(task.ID, ""); err != nil {
		t.Fatalf("CompactTask: %v", err)
	}

	// Simulate a queued goroutine that captured oldRunID + oldAd racing with CompactTask.
	mgr.dispatchPrompt(task.ID, oldRunID, core.HarnessAgy, task.Cwd, "", "", "", oldAd, "stale prompt", nil)

	mu.Lock()
	got := oldPrompts
	mu.Unlock()
	if got != 0 {
		t.Fatalf("expected stale dispatchPrompt after CompactTask to be ignored, got %d prompts", got)
	}
}

type steerableFakeAdapter struct {
	*fakeAdapter
	onSteer func(f *fakeAdapter, text string)
}

func (s *steerableFakeAdapter) SteerPrompt(ctx context.Context, text string, attachments []core.Attachment) error {
	if s.onSteer != nil {
		// Close must wait for steering callbacks just as it waits for Prompt.
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return errors.New("fake adapter closed")
		}
		s.cbWg.Add(1)
		s.mu.Unlock()
		defer s.cbWg.Done()
		s.onSteer(s.fakeAdapter, text)
	}
	return nil
}

func TestManagerAgySteersWithoutCancel(t *testing.T) {
	for _, mode := range []string{"send queued now", "known subagent", "newly discovered subagent"} {
		t.Run(mode, func(t *testing.T) {
			testManagerAgySteering(t, mode)
		})
	}
}

func testManagerAgySteering(t *testing.T, mode string) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var mu sync.Mutex
	cancelCount := 0
	var steered []string
	var promptStarted atomic.Bool
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			// Hold turn 1 open (simulating agy waiting on running subagents).
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			// The manager reports Running before Prompt runs. Queue this event
			// before steering so it cannot arrive after the final Idle event.
			promptStarted.Store(true)
		}, nil)
		fa.onCancel = func(f *fakeAdapter) {
			mu.Lock()
			cancelCount++
			mu.Unlock()
		}
		return &steerableFakeAdapter{
			fakeAdapter: fa,
			onSteer: func(f *fakeAdapter, text string) {
				mu.Lock()
				steered = append(steered, text)
				mu.Unlock()
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
				f.events <- core.Event{Type: core.EventTextDelta, Text: "subagents still alive: " + text}
				f.events <- core.Event{Type: core.EventTurnDone}
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
			},
		}, nil
	})

	task, err := mgr.CreateTask("steer-subagents", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "start subagents"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return promptStarted.Load() && ok && s.Live && s.Task.State == core.StateRunning
	})

	discoverSubagent := func() {
		child := filepath.Join(task.Cwd, "child.jsonl")
		if err := os.WriteFile(child, []byte(`{"type":"USER_INPUT","content":"review"}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		parent := filepath.Join(task.Cwd, "parent.jsonl")
		entry := `{"type":"GENERIC","status":"DONE","content":"Created the following subagent:\n{\"conversationId\":\"child\",\"logAbsoluteUri\":\"` + child + `\"}"}`
		if err := os.WriteFile(parent, []byte(entry+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		mgr.mu.Lock()
		mgr.tasks[task.ID].transcriptPath = parent
		mgr.mu.Unlock()
		mgr.pollExternalOnce()
		if _, n := mgr.BackgroundWork(task.ID); n != 1 {
			t.Fatalf("expected one running subagent, got %d", n)
		}
	}
	if mode == "known subagent" {
		discoverSubagent()
	}
	if err := mgr.SendPrompt(task.ID, "what is the subagent working on?"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	snap, _ := mgr.Snapshot(task.ID)
	if mode == "known subagent" {
		if len(snap.QueuedPrompts) != 0 {
			t.Fatalf("queued during subagent work: %v", snap.QueuedPrompts)
		}
	} else if len(snap.QueuedPrompts) != 1 {
		t.Fatalf("expected one queued prompt before steering, got %v", snap.QueuedPrompts)
	}
	switch mode {
	case "send queued now":
		if err := mgr.SendQueuedNow(task.ID); err != nil {
			t.Fatalf("SendQueuedNow: %v", err)
		}
	case "newly discovered subagent":
		discoverSubagent()
	}

	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateIdle && len(s.QueuedPrompts) == 0 && strings.Contains(s.LastAssistant, "subagents still alive: what is the subagent working on?")
	})

	mu.Lock()
	cc := cancelCount
	stList := append([]string(nil), steered...)
	mu.Unlock()
	if cc != 0 {
		t.Fatalf("expected steering to leave the adapter running, got %d cancels", cc)
	}
	if len(stList) != 1 || stList[0] != "what is the subagent working on?" {
		t.Fatalf("expected SteerPrompt to receive the follow-up, got %+v", stList)
	}
}

func TestManagerSteersDuringBackgroundTaskAndExternalActive(t *testing.T) {
	for _, tc := range []string{"known bg task", "fresh bg task on disk", "external active timer"} {
		t.Run(tc, func(t *testing.T) {
			st, err := store.Open(":memory:")
			if err != nil {
				t.Fatalf("open store: %v", err)
			}
			defer st.Close()
			mgr, err := New(st, "")
			if err != nil {
				t.Fatalf("New manager: %v", err)
			}
			defer mgr.Close()

			var mu sync.Mutex
			var cancelCount int
			var steered []string
			var promptStarted atomic.Bool
			mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
				fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
					f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
					promptStarted.Store(true)
				}, nil)
				fa.onCancel = func(f *fakeAdapter) {
					mu.Lock()
					cancelCount++
					mu.Unlock()
				}
				return &steerableFakeAdapter{
					fakeAdapter: fa,
					onSteer: func(f *fakeAdapter, text string) {
						mu.Lock()
						steered = append(steered, text)
						mu.Unlock()
						f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
						f.events <- core.Event{Type: core.EventTextDelta, Text: "answered: " + text}
						f.events <- core.Event{Type: core.EventTurnDone}
						f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
					},
				}, nil
			})

			task, err := mgr.CreateTask("steer-bg", core.HarnessAgy, t.TempDir())
			if err != nil {
				t.Fatalf("CreateTask: %v", err)
			}
			if err := mgr.SendPrompt(task.ID, "start background build"); err != nil {
				t.Fatalf("SendPrompt 1: %v", err)
			}
			waitUntil(t, 2*time.Second, func() bool {
				s, ok := mgr.Snapshot(task.ID)
				return promptStarted.Load() && ok && s.Live && s.Task.State == core.StateRunning
			})

			writeBgTranscript := func() string {
				parent := filepath.Join(task.Cwd, "bg-parent.jsonl")
				lines := strings.Join([]string{
					`{"type":"PLANNER_RESPONSE","status":"DONE","tool_calls":[{"name":"run_command","args":{"CommandLine":"go test ./..."}}]}`,
					`{"type":"GENERIC","status":"DONE","content":"Tool is running as a background task with task id: conv/task-42"}`,
				}, "\n") + "\n"
				if err := os.WriteFile(parent, []byte(lines), 0o644); err != nil {
					t.Fatal(err)
				}
				return parent
			}

			switch tc {
			case "known bg task":
				tr := writeBgTranscript()
				mgr.mu.Lock()
				mgr.tasks[task.ID].transcriptPath = tr
				mgr.mu.Unlock()
				mgr.pollExternalOnce()
				if bg, _ := mgr.BackgroundWork(task.ID); bg != 1 {
					t.Fatalf("expected 1 background task, got %d", bg)
				}
			case "fresh bg task on disk":
				// Transcript exists on disk, but pollExternalOnce has NOT run yet!
				tr := writeBgTranscript()
				mgr.mu.Lock()
				mgr.tasks[task.ID].transcriptPath = tr
				mgr.mu.Unlock()
			case "external active timer":
				mgr.mu.Lock()
				mgr.tasks[task.ID].externalActive = true
				mgr.tasks[task.ID].task.State = core.StateRunning
				mgr.mu.Unlock()
			}

			if err := mgr.SendPrompt(task.ID, "how is the build going?"); err != nil {
				t.Fatalf("SendPrompt 2: %v", err)
			}
			waitUntil(t, 2*time.Second, func() bool {
				s, ok := mgr.Snapshot(task.ID)
				return ok && s.Task.State == core.StateIdle && len(s.QueuedPrompts) == 0 && strings.Contains(s.LastAssistant, "answered: how is the build going?")
			})

			mu.Lock()
			cc := cancelCount
			stList := append([]string(nil), steered...)
			mu.Unlock()
			if cc != 0 {
				t.Fatalf("expected 0 cancels while steering during %s, got %d", tc, cc)
			}
			if len(stList) != 1 || stList[0] != "how is the build going?" {
				t.Fatalf("expected SteerPrompt during %s, got %+v", tc, stList)
			}
		})
	}
}

func TestManagerTracksRunningSinceLifecycle(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	turnCh := make(chan *fakeAdapter, 1)
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			turnCh <- f
		}, nil), nil
	})

	task, err := mgr.CreateTask("elapsed-task", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if s, _ := mgr.Snapshot(task.ID); !s.RunningSince.IsZero() {
		t.Fatalf("expected zero RunningSince on fresh idle task, got %v", s.RunningSince)
	}

	if err := mgr.SendPrompt(task.ID, "do work"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	ad := <-turnCh
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateRunning && !s.RunningSince.IsZero()
	})

	// Finish turn -> RunningSince clears.
	ad.events <- core.Event{Type: core.EventTurnDone}
	ad.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateIdle && s.RunningSince.IsZero()
	})
}

func TestSetTaskModelEffortIsSessionSpecificAndPreservesXHigh(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	t1, err := mgr.CreateTask("sess-a", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask A: %v", err)
	}
	t2, err := mgr.CreateTask("sess-b", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask B: %v", err)
	}

	// Seed stale Effort="high" on t1 to ensure switching to xhigh clears it cleanly.
	mgr.mu.Lock()
	mgr.tasks[t1.ID].task.Model = "gemini-4-neon-high"
	mgr.tasks[t1.ID].task.Effort = "high"
	mgr.tasks[t2.ID].task.Model = "gemini-4-neon-low"
	mgr.mu.Unlock()

	if err := mgr.SetTaskModelEffort(t1.ID, "gemini-4-neon", "xhigh"); err != nil {
		t.Fatalf("SetTaskModelEffort t1: %v", err)
	}

	s1, _ := mgr.Snapshot(t1.ID)
	s2, _ := mgr.Snapshot(t2.ID)
	prof := discover.ProfileFor(core.HarnessAgy)
	if bm, ef := prof.DisplayModelEffort(s1.Task.Model, s1.Task.Effort); bm != "gemini-4-neon" || ef != "xhigh" {
		t.Fatalf("expected sess-a on gemini-4-neon·xhigh, got (%q, %q) raw=(%q, %q)", bm, ef, s1.Task.Model, s1.Task.Effort)
	}
	if bm, ef := prof.DisplayModelEffort(s2.Task.Model, s2.Task.Effort); bm != "gemini-4-neon" || ef != "low" {
		t.Fatalf("expected sess-b unchanged at gemini-4-neon·low, got (%q, %q)", bm, ef)
	}
}

func TestPromptWhilePermissionPendingQueuesWithoutOrphaning(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var mu sync.Mutex
	var delivered []string
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			delivered = append(delivered, text)
			n := len(delivered)
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			if n == 1 {
				f.events <- core.Event{
					Type: core.EventInputRequest,
					InputReq: &core.InputRequest{
						ID:      "perm-1",
						Kind:    core.InputKindPermission,
						Title:   "Allow Bash",
						Details: "rm -rf /tmp/demo",
					},
				}
				return
			}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "done:" + text}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, func(f *fakeAdapter, dec core.InputDecision) {
			f.events <- core.Event{Type: core.EventTextDelta, Text: "approved"}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}), nil
	})

	task, err := mgr.CreateTask("perm-queue", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SetPermissionMode(task.ID, core.PermAsk); err != nil {
		t.Fatalf("SetPermissionMode: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "first turn"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateNeedsInput && s.PendingInput != nil
	})

	// Typing a new message while permission is pending must queue it AND preserve PendingInput.
	if err := mgr.SendPrompt(task.ID, "queued while waiting perm"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	// SendQueuedNow while permission is still pending must be a safe no-op.
	if err := mgr.SendQueuedNow(task.ID); err != nil {
		t.Fatalf("SendQueuedNow: %v", err)
	}
	snap, _ := mgr.Snapshot(task.ID)
	if snap.PendingInput == nil || snap.Task.State != core.StateNeedsInput {
		t.Fatalf("expected PendingInput preserved while queueing prompt, got state=%s pending=%v", snap.Task.State, snap.PendingInput)
	}
	if len(snap.QueuedPrompts) != 1 || snap.QueuedPrompts[0] != "queued while waiting perm" {
		t.Fatalf("expected prompt queued while waiting permission, got %+v", snap.QueuedPrompts)
	}

	// Approving the permission completes Turn 1 and drains the queued Turn 2 cleanly.
	if err := mgr.RespondInput(task.ID, core.InputDecision{RequestID: "perm-1", Action: "allow_once"}); err != nil {
		t.Fatalf("RespondInput: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateIdle && len(s.QueuedPrompts) == 0 && s.LastAssistant == "done:queued while waiting perm"
	})
}

func TestClaudeExitPlanModeNeverAutoApproved(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	// Even with PermAuto AND SideEffectGuard=false, ExitPlanMode must pause for explicit approval.
	if _, err := mgr.SetProviderPermissions(core.ProviderPermissions{
		Harness:         core.HarnessClaude,
		DefaultMode:     core.PermAuto,
		SideEffectGuard: false,
	}); err != nil {
		t.Fatalf("SetProviderPermissions: %v", err)
	}

	responded := false
	var mu sync.Mutex
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return newFakeAdapter(h, func(f *fakeAdapter, _ string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			f.events <- core.Event{
				Type: core.EventInputRequest,
				InputReq: &core.InputRequest{
					ID:    "plan-exit-1",
					Kind:  core.InputKindPermission,
					Title: "Approve plan (ExitPlanMode)",
				},
			}
		}, func(f *fakeAdapter, _ core.InputDecision) {
			mu.Lock()
			responded = true
			mu.Unlock()
		}), nil
	})

	task, err := mgr.CreateTask("plan-guard", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "make a plan"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task.ID)
		return ok && s.Task.State == core.StateNeedsInput && s.PendingInput != nil
	})
	time.Sleep(40 * time.Millisecond)
	mu.Lock()
	autoApproved := responded
	mu.Unlock()
	if autoApproved {
		t.Fatal("ExitPlanMode must never be auto-approved in PermAuto mode")
	}
}

type closeTrackingAdapter struct {
	*fakeAdapter
	closeCount int
	closeMu    sync.Mutex
}

func (c *closeTrackingAdapter) Close() error {
	c.closeMu.Lock()
	c.closeCount++
	c.closeMu.Unlock()
	return c.fakeAdapter.Close()
}

func TestNaturalAdapterExitClosesAdapterToReapProcess(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var tracked *closeTrackingAdapter
	var mu sync.Mutex
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		fa := newFakeAdapter(h, func(f *fakeAdapter, _ string) {
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			// Simulate natural process EOF closing Events() without caller calling Close().
			go func() {
				f.mu.Lock()
				if !f.closed {
					f.closed = true
					f.mu.Unlock()
					f.cbWg.Wait()
					close(f.events)
					return
				}
				f.mu.Unlock()
			}()
		}, nil)
		ct := &closeTrackingAdapter{fakeAdapter: fa}
		mu.Lock()
		tracked = ct
		mu.Unlock()
		return ct, nil
	})

	task, err := mgr.CreateTask("reap-exit", core.HarnessCodex, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "exit naturally"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		ct := tracked
		mu.Unlock()
		if ct == nil {
			return false
		}
		ct.closeMu.Lock()
		n := ct.closeCount
		ct.closeMu.Unlock()
		return n >= 1
	})
}

func TestSpawnedChildInheritsAskPermissionFromParent(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	parent, err := mgr.CreateTask("restricted-parent", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SetPermissionMode(parent.ID, core.PermAsk); err != nil {
		t.Fatalf("SetPermissionMode: %v", err)
	}

	child, err := mgr.SpawnParallelInDir(parent.ID, "child-worker", core.HarnessCodex, "", "", "")
	if err != nil {
		t.Fatalf("SpawnParallelInDir: %v", err)
	}
	if child.PermissionMode != core.PermAsk {
		t.Fatalf("expected child of PermAsk parent to inherit PermAsk, got %q", child.PermissionMode)
	}
}

type forkInspectAdapter struct {
	*fakeAdapter
	onResume func(opts adapter.StartOptions)
}

func (f *forkInspectAdapter) Resume(ctx context.Context, sid string, opts adapter.StartOptions) error {
	if f.onResume != nil {
		f.onResume(opts)
	}
	return f.fakeAdapter.Resume(ctx, sid, opts)
}

func TestClaudeBackgroundConflictStopForkCancelAndErrorDedup(t *testing.T) {
	const bgErr = "claude exited: Error: That session is running in the background (700abe16). Run `claude attach 700abe16` to open it, or `claude stop 700abe16` first to resume it here. Add --fork-session to branch off a copy instead."

	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := New(st, "")
	if err != nil {
		t.Fatalf("New manager: %v", err)
	}
	defer mgr.Close()

	var mu sync.Mutex
	var stoppedIDs []string
	var sawFork bool
	failNext := true
	mgr.stopClaudeBgFn = func(ctx context.Context, bgID string, _ []string) error {
		mu.Lock()
		stoppedIDs = append(stoppedIDs, bgID)
		failNext = false
		mu.Unlock()
		return nil
	}

	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		var forkUsed bool
		fa := newFakeAdapter(h, func(f *fakeAdapter, text string) {
			mu.Lock()
			shouldFail := failNext && !forkUsed
			mu.Unlock()
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
			if shouldFail {
				f.events <- core.Event{Type: core.EventError, Error: bgErr}
				f.events <- core.Event{Type: core.EventTurnDone, Error: bgErr}
				f.events <- core.Event{Type: core.EventStateChanged, State: core.StateError}
				go func() { _ = f.Close() }()
				return
			}
			f.events <- core.Event{Type: core.EventTextDelta, Text: "ok:" + text}
			f.events <- core.Event{Type: core.EventTurnDone}
			f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
		}, nil)
		return &forkInspectAdapter{
			fakeAdapter: fa,
			onResume: func(opts adapter.StartOptions) {
				if opts.ForkSession {
					forkUsed = true
					mu.Lock()
					sawFork = true
					mu.Unlock()
				}
			},
		}, nil
	})

	// 1. Trigger conflict -> verify error is deduplicated (appears once) and 3-option prompt opens.
	task1, err := mgr.CreateTask("bg-stop", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 1: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task1.ID].nativeID = "700abe16-full-uuid"
	mgr.mu.Unlock()

	if err := mgr.SendPrompt(task1.ID, "check semantic model"); err != nil {
		t.Fatalf("SendPrompt 1: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task1.ID)
		return ok && s.Task.State == core.StateNeedsInput && s.PendingInput != nil && len(s.PendingInput.Options) == 3
	})

	snap1, _ := mgr.Snapshot(task1.ID)
	errRows := 0
	for _, it := range snap1.Timeline {
		if it.Kind == "error" && strings.Contains(it.Text, "700abe16") {
			errRows++
		}
	}
	if errRows != 1 {
		t.Fatalf("expected duplicate error lines deduplicated to 1, got %d", errRows)
	}

	// Pick Option 1 (stop_and_retry): stops 700abe16 and retries prompt cleanly.
	if err := mgr.RespondInput(task1.ID, core.InputDecision{
		RequestID: snap1.PendingInput.ID,
		Action:    "answer",
		OptionID:  "stop_and_retry",
	}); err != nil {
		t.Fatalf("RespondInput stop_and_retry: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task1.ID)
		return ok && s.Task.State == core.StateIdle && s.LastAssistant == "ok:check semantic model"
	})
	mu.Lock()
	gotStopped := append([]string(nil), stoppedIDs...)
	mu.Unlock()
	if len(gotStopped) != 1 || gotStopped[0] != "700abe16" {
		t.Fatalf("expected stopClaudeBgFn called with 700abe16, got %+v", gotStopped)
	}

	// 2. Pick Option 2 (fork_and_retry): passes ForkSession=true without calling stop.
	mu.Lock()
	failNext = true
	mu.Unlock()
	task2, err := mgr.CreateTask("bg-fork", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 2: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task2.ID].nativeID = "700abe16-full-uuid"
	mgr.mu.Unlock()
	if err := mgr.SendPrompt(task2.ID, "fork question"); err != nil {
		t.Fatalf("SendPrompt 2: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task2.ID)
		return ok && s.Task.State == core.StateNeedsInput && s.PendingInput != nil
	})
	snap2, _ := mgr.Snapshot(task2.ID)
	if err := mgr.RespondInput(task2.ID, core.InputDecision{
		RequestID: snap2.PendingInput.ID,
		Action:    "answer",
		OptionID:  "fork_and_retry",
	}); err != nil {
		t.Fatalf("RespondInput fork_and_retry: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task2.ID)
		return ok && s.Task.State == core.StateIdle && s.LastAssistant == "ok:fork question"
	})
	mu.Lock()
	didFork := sawFork
	stopCount := len(stoppedIDs)
	mu.Unlock()
	if !didFork || stopCount != 1 {
		t.Fatalf("expected fork_and_retry to set ForkSession=true without stopping bg session, didFork=%v stopCount=%d", didFork, stopCount)
	}

	// 3. Pick Option 3 (cancel): clears PendingInput and returns cleanly to Idle.
	task3, err := mgr.CreateTask("bg-cancel", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatalf("CreateTask 3: %v", err)
	}
	mgr.mu.Lock()
	mgr.tasks[task3.ID].nativeID = "700abe16-full-uuid"
	mgr.mu.Unlock()
	if err := mgr.SendPrompt(task3.ID, "cancel me"); err != nil {
		t.Fatalf("SendPrompt 3: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		s, ok := mgr.Snapshot(task3.ID)
		return ok && s.Task.State == core.StateNeedsInput && s.PendingInput != nil
	})
	snap3, _ := mgr.Snapshot(task3.ID)
	if err := mgr.RespondInput(task3.ID, core.InputDecision{
		RequestID: snap3.PendingInput.ID,
		Action:    "answer",
		OptionID:  "cancel",
	}); err != nil {
		t.Fatalf("RespondInput cancel: %v", err)
	}
	s3, _ := mgr.Snapshot(task3.ID)
	if s3.Task.State != core.StateIdle || s3.PendingInput != nil {
		t.Fatalf("expected cancel to clear PendingInput and return Idle, got state=%s pending=%v", s3.Task.State, s3.PendingInput)
	}
}

// Equal compares every field of a timeline item: a field it missed would let a window keep
// showing an item that changed (backend.DiffTimeline relies on it).
func TestTimelineItemEqualSeesEveryField(t *testing.T) {
	base := func() TimelineItem {
		return TimelineItem{
			Kind: "tool", Harness: core.HarnessClaude, Text: "t", Timestamp: time.Unix(100, 0),
			Attachments: []core.Attachment{{Path: "/tmp/a.png", MimeType: "image/png", Name: "a.png", Size: 42, Ref: "dxh-artifact://" + strings.Repeat("a", 64) + "/a.png"}},
			Tool:        &ToolEntry{ID: "1", Name: "n", Info: "i", Status: core.ToolRunning},
			Side:        &core.SideSubagentUpdate{ChildTaskID: "c", Name: "n", Harness: core.HarnessCodex, Prompt: "p", Status: "running", Result: "r"},
		}
	}
	if a, b := base(), base(); !a.Equal(b) {
		t.Fatal("equal items compare unequal")
	}
	mutate := func(name string, f func(*TimelineItem)) {
		a, b := base(), base()
		f(&b)
		if a.Equal(b) {
			t.Errorf("Equal missed a change to %s", name)
		}
	}
	it := reflect.TypeOf(TimelineItem{})
	for i := 0; i < it.NumField(); i++ {
		f := it.Field(i)
		switch f.Type.Kind() {
		case reflect.Pointer:
			et := f.Type.Elem()
			for j := 0; j < et.NumField(); j++ {
				name := f.Name + "." + et.Field(j).Name
				idx := j
				mutate(name, func(x *TimelineItem) {
					setDifferent(reflect.ValueOf(x).Elem().Field(i).Elem().Field(idx))
				})
			}
			mutate(f.Name+" (nil)", func(x *TimelineItem) {
				reflect.ValueOf(x).Elem().Field(i).Set(reflect.Zero(f.Type))
			})
		case reflect.Slice:
			et := f.Type.Elem()
			if et.Kind() == reflect.Struct {
				for j := 0; j < et.NumField(); j++ {
					name := f.Name + "[0]." + et.Field(j).Name
					idx := j
					mutate(name, func(x *TimelineItem) {
						setDifferent(reflect.ValueOf(x).Elem().Field(i).Index(0).Field(idx))
					})
				}
			}
			mutate(f.Name+" (nil)", func(x *TimelineItem) {
				reflect.ValueOf(x).Elem().Field(i).Set(reflect.Zero(f.Type))
			})
		default:
			mutate(f.Name, func(x *TimelineItem) { setDifferent(reflect.ValueOf(x).Elem().Field(i)) })
		}
	}
}

func setDifferent(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(v.String() + "x")
	case reflect.Int, reflect.Int64, reflect.Int32:
		v.SetInt(v.Int() + 1)
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.Struct:
		if t, ok := v.Interface().(time.Time); ok {
			v.Set(reflect.ValueOf(t.Add(time.Second)))
			return
		}
		panic("setDifferent: struct " + v.Type().String())
	default:
		panic("setDifferent: " + v.Kind().String())
	}
}
