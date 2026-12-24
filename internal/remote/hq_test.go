package remote

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/hq"
	"github.com/dexianta/dxh/internal/manager"
)

type hqAdapter struct {
	*mockAdapter
	id string
}

func (a *hqAdapter) Start(_ context.Context, _ adapter.StartOptions) (string, error) {
	a.events <- core.Event{Type: core.EventSessionReady, SessionID: a.id, Timestamp: time.Now()}
	return a.id, nil
}

func hqFixture(t *testing.T) (*manager.Manager, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	old := discover.HarnessInstalledFn
	discover.HarnessInstalledFn = func(h core.Harness) bool { return h == core.HarnessCodex }
	t.Cleanup(func() { discover.HarnessInstalledFn = old })
	m := newTestManagerForRelay(t)
	t.Cleanup(func() { m.Close() })
	var n atomic.Int32
	m.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &hqAdapter{newMockAdapter(h), fmt.Sprintf("sim-%d", n.Add(1))}, nil
	})
	dir := filepath.Join(t.TempDir(), "atlas")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	return m, dir
}

func hqWorker(t *testing.T, m *manager.Manager, parent, name, prompt string, approval bool) string {
	t.Helper()
	task, err := m.SpawnSession(manager.SpawnRequest{ParentTaskID: parent, Name: name, Harness: core.HarnessCodex})
	if err != nil {
		t.Fatal(err)
	}
	if approval {
		if err := m.SetPermissionMode(task.ID, core.PermAsk); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.SendPrompt(task.ID, prompt); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, 4*time.Second, name, func() bool {
		s, _ := m.Snapshot(task.ID)
		if approval {
			return s.PendingInput != nil
		}
		return s.Task.State == core.StateIdle && s.LastAssistant != ""
	})
	return task.ID
}

func TestHQRemoteActions(t *testing.T) {
	m, dir := hqFixture(t)
	a := &Agent{mgr: m}
	regular, err := m.CreateTask("HQ · atlas", core.HarnessCodex, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []ClientEnvelope{{Action: "open", Cwd: "relative"}, {Action: "open", Cwd: dir + "/missing"}, {Action: "history", TaskID: regular.ID}, {Action: "clear", TaskID: regular.ID}} {
		if _, err := a.hqAction(req); err == nil {
			t.Fatalf("invalid request accepted: %v", req.Action)
		}
	}
	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := a.hqAction(ClientEnvelope{Action: "open", Cwd: dir})
			if err != nil {
				t.Error(err)
			}
			ids[i] = r.TaskID
		}()
	}
	wg.Wait()
	root := ids[0]
	for _, id := range ids {
		if id == "" || id != root || id == regular.ID {
			t.Fatalf("expected one new HQ: %v", ids)
		}
	}
	if s, _ := m.Snapshot(root); !s.IsEmpty() || s.Task.Name != "HQ · atlas" {
		t.Fatal("opening HQ started a turn or lost its name")
	}
	child := hqWorker(t, m, root, "review", "inspect docs", false)
	nested := hqWorker(t, m, child, "check", "need-approval", true)
	sessions, _ := a.buildSessionList()
	for _, s := range sessions {
		if s.TaskID == regular.ID && s.HQRoot != "" {
			t.Fatal("grouped a lookalike")
		}
		if s.TaskID != regular.ID && s.HQRoot != root {
			t.Fatal("missing nested worker")
		}
		if s.TaskID == nested && (!s.NeedsInput || s.HQClearable) {
			t.Fatal("lost approval")
		}
	}
	if _, err := a.hqAction(ClientEnvelope{Action: "clear", TaskID: child}); err == nil {
		t.Fatal("worker cleared coordinator")
	}
	result, err := a.hqAction(ClientEnvelope{Action: "clear", TaskID: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := result.HQCleared[nested]; ok {
		t.Fatal("hid pending approval")
	}
	if _, ok := result.HQCleared[child]; !ok {
		t.Fatal("idle worker missing")
	}
	again, err := a.hqAction(ClientEnvelope{Action: "clear", TaskID: root, HQCleared: result.HQCleared})
	if err != nil || len(again.HQCleared) != 0 {
		t.Fatal("repeated clear should be empty")
	}
	if err := m.KillTask(child); err != nil {
		t.Fatal(err)
	}
	found, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root, Text: "DOCS"})
	if err != nil || len(found.HQHistory) != 1 || found.HQHistory[0].ID != child {
		t.Fatal("lost archived work", err)
	}
}

func TestHQBrowser(t *testing.T) {
	if os.Getenv("DXH_DEVICE_BROWSER") != "1" {
		t.Skip("requires Playwright")
	}
	m, dir := hqFixture(t)
	regular, err := m.CreateTask("Project chat", core.HarnessCodex, dir)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{HostToken: "tok", ServePWA: true})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	a, err := StartAgent(m, AgentConfig{ServerURL: ts.URL, HostToken: "tok", DefaultTaskID: regular.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	waitForCondition(t, 5*time.Second, "registration", func() bool { return a.Status().Connected })
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/hq.cjs")
	cmd.Env = append(os.Environ(), "DXH_TEST_LINK="+a.Status().ShareURL)
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
		t.Log(out.String())
	}()
	// Simulate the coordinator spawning workers only after receiving its first assignment.
	var root string
	waitForCondition(t, 14*time.Second, "first HQ turn", func() bool {
		keys := m.SettingKeysWithPrefix(hq.RootPrefix)
		if len(keys) != 1 {
			return false
		}
		root = strings.TrimPrefix(keys[0], hq.RootPrefix)
		s, _ := m.Snapshot(root)
		return s.Task.State == core.StateIdle && strings.Contains(s.LastAssistant, "release checklist")
	})
	s, _ := m.Snapshot(root)
	if !strings.Contains(s.LastAssistant, hq.Instructions) {
		t.Error("coordinator missed its instructions")
	}
	hqWorker(t, m, root, "Docs <strong>QA</strong>", "check release notes", false)
	hqWorker(t, m, root, "Build", "need-approval", true)
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
}

func TestHQHistorySearchBeyondFirstPage(t *testing.T) {
	m, dir := hqFixture(t)
	a := &Agent{mgr: m}
	result, err := a.hqAction(ClientEnvelope{Action: "open", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	root := result.TaskID
	s, _ := m.Snapshot(root)
	at := time.Now().UTC().Add(-time.Hour)
	for i := range 501 {
		s.Timeline = append(s.Timeline, manager.TimelineItem{Kind: "user", Text: fmt.Sprintf("request %03d", i), Timestamp: at.Add(time.Duration(i) * time.Second)})
	}
	if _, err := hq.Clear(m, s, nil, nil); err != nil {
		t.Fatal(err)
	}
	recent, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root})
	if err != nil || len(recent.HQHistory) != 100 || recent.HQHistory[0].Request != "request 500" || recent.Message == "" {
		t.Fatal("expected 100 newest records and a limit notice", err)
	}
	old, err := a.hqAction(ClientEnvelope{Action: "history", TaskID: root, Text: "Request 000"})
	if err != nil || len(old.HQHistory) != 1 || old.HQHistory[0].Request != "request 000" {
		t.Fatal("oldest entry not searchable", err)
	}
}
