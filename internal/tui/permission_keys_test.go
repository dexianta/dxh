package tui

import (
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// permHarness returns a model whose session has a pending request emitted by req(), plus a
// function returning the decisions the adapter received.
func permHarness(t *testing.T, req *core.InputRequest) (*Model, func() []core.InputDecision) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	t.Cleanup(mgr.Close)
	var mu sync.Mutex
	var got []core.InputDecision
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &stubAdapter{h: h, events: make(chan core.Event, 8),
			onSend: func(s *stubAdapter, text string) {
				s.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
				s.events <- core.Event{Type: core.EventInputRequest, InputReq: req}
			},
			onResp: func(s *stubAdapter, d core.InputDecision) {
				mu.Lock()
				got = append(got, d)
				mu.Unlock()
			}}, nil
	})
	task, err := mgr.CreateTaskWithOptions("perm", core.HarnessClaude, t.TempDir(), "claude-opus-5-5", "high")
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if err := mgr.SetPermissionMode(task.ID, core.PermAsk); err != nil {
		t.Fatalf("SetPermissionMode: %v", err)
	}
	if err := mgr.SendPrompt(task.ID, "do it"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if s, _ := mgr.Snapshot(task.ID); s.PendingInput != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("permission request never became pending")
		}
	}
	m := newTestModel(mgr)
	m.mode = modeChat
	m.setActiveTask(task.ID)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	decisions := func() []core.InputDecision {
		mu.Lock()
		defer mu.Unlock()
		return append([]core.InputDecision(nil), got...)
	}
	return m, decisions
}

func settledDecisions(decisions func() []core.InputDecision) []core.InputDecision {
	time.Sleep(50 * time.Millisecond) // Respond runs in a goroutine
	return decisions()
}

func waitDecisions(t *testing.T, decisions func() []core.InputDecision, want int) []core.InputDecision {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		snap := decisions()
		if len(snap) >= want || time.Now().After(deadline) {
			return snap
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func key(r rune) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}} }

func TestPermissionAlwaysNeedsSecondPressAndUppercaseTypes(t *testing.T) {
	m, decisions := permHarness(t, &core.InputRequest{ID: "r1", Kind: core.InputKindPermission, Title: "Allow Bash", Details: "git push --force origin main"})

	// "Actually…" starts with an uppercase A: it must type, not approve.
	m.Update(key('A'))
	if got := settledDecisions(decisions); len(got) != 0 || string(m.inputRunes) != "A" {
		t.Fatalf("uppercase A must go to the composer, decisions=%v input=%q", got, string(m.inputRunes))
	}
	m.inputRunes, m.inputPos = nil, 0

	// One "a" only arms "always".
	m.Update(key('a'))
	if got := settledDecisions(decisions); len(got) != 0 {
		t.Fatalf("a single 'a' must not answer, got %v", got)
	}
	if !strings.Contains(stripANSI(m.renderPendingInputBox(&core.InputRequest{ID: "r1", Kind: core.InputKindPermission, Title: "Allow Bash"}, 100)), "press a again") {
		t.Fatalf("expected the armed hint in the permission box")
	}
	// A different key disarms; then "a a" grants always.
	m.Update(key('x'))
	m.inputRunes, m.inputPos = nil, 0
	m.Update(key('a'))
	m.Update(key('a'))
	got := waitDecisions(t, decisions, 1)
	if len(got) != 1 || got[0].Action != "allow_always" || got[0].RequestID != "r1" {
		t.Fatalf("expected one allow_always after 'a a', got %v", got)
	}
}

func TestPermissionBoxShowsFullCommand(t *testing.T) {
	m, _ := permHarness(t, &core.InputRequest{ID: "r2", Kind: core.InputKindPermission, Title: "Allow Bash", Details: "x"})
	long := "rm -rf ./build && go build ./... && go test ./internal/manager/... -run TestSomething -count=1 && ./scripts/deploy.sh --env staging --really-delete-old-artifacts"
	box := stripANSI(m.renderPendingInputBox(&core.InputRequest{ID: "r2", Kind: core.InputKindPermission, Title: "Allow Bash", Details: long}, 80))
	flat := strings.Join(strings.Fields(box), " ")
	for _, want := range []string{"rm -rf ./build", "--env staging", "--really-delete-old-artifacts"} {
		if !strings.Contains(flat, want) {
			t.Fatalf("permission box should show the whole command, missing %q:\n%s", want, box)
		}
	}
}

func TestQuestionDigitSelectsAndEnterSends(t *testing.T) {
	q := &core.InputRequest{ID: "q1", Kind: core.InputKindQuestion, Title: "Pick", AllowTxt: true,
		Questions: []core.InputQuestion{{ID: "Which env?", Question: "Which env?", Options: []core.InputOption{
			{ID: "dev", Label: "dev"}, {ID: "staging", Label: "staging"}, {ID: "prod", Label: "prod"}}}}}
	m, decisions := permHarness(t, q)
	m.Update(key('2'))
	if got := settledDecisions(decisions); len(got) != 0 {
		t.Fatalf("a digit must only select, got %v", got)
	}
	if m.qOptionIdx != 1 {
		t.Fatalf("expected option 2 selected, idx=%d", m.qOptionIdx)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	got := waitDecisions(t, decisions, 1)
	if len(got) != 1 || got[0].OptionID != "staging" {
		t.Fatalf("expected Enter to send 'staging', got %v", got)
	}
}
