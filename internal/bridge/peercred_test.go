package bridge

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
)

func TestProcessChainStopsAtInitAndCycles(t *testing.T) {
	parents := map[int]int{40: 30, 30: 20, 20: 1}
	got := processChain(40, func(p int) (int, error) { return parents[p], nil })
	if want := []int{40, 30, 20}; !reflect.DeepEqual(got, want) {
		t.Fatalf("chain %v, want %v", got, want)
	}
	cyc := map[int]int{5: 6, 6: 5}
	if got := processChain(5, func(p int) (int, error) { return cyc[p], nil }); len(got) != 2 {
		t.Fatalf("cycle not cut: %v", got)
	}
}

func TestParentPIDOfSelf(t *testing.T) {
	ppid, err := parentPID(os.Getpid())
	if err != nil {
		t.Skipf("process tree lookup unsupported here: %v", err)
	}
	if ppid != os.Getppid() {
		t.Fatalf("parentPID(self)=%d, want %d", ppid, os.Getppid())
	}
}

// pidAdapter is an echo adapter that claims to run as a given OS process.
type pidAdapter struct {
	*echoAdapter
	pid int
}

func (p *pidAdapter) ProcessID() int { return p.pid }

// TestTokenlessCallerAttributedByProcessTree: a session that strips DXH_TASK_TOKEN
// from its environment is still recognised because the request comes from inside its
// harness process tree (here: the test process's parent plays the harness).
func TestTokenlessCallerAttributedByProcessTree(t *testing.T) {
	if _, err := parentPID(os.Getpid()); err != nil {
		t.Skipf("process tree lookup unsupported here: %v", err)
	}
	t.Setenv("DXH_TASK_TOKEN", "")
	t.Setenv("DXH_BRIDGE_SOCK", "")
	mgr := newTestManager(t)
	harnessPID := os.Getppid()
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &pidAdapter{echoAdapter: &echoAdapter{h: h, events: make(chan core.Event, 16)}, pid: harnessPID}, nil
	})
	dir := t.TempDir()
	sandboxed, _ := mgr.CreateTask("sandboxed", core.HarnessClaude, dir)
	if err := mgr.SetPermissionMode(sandboxed.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SendPrompt(sandboxed.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		s, _ := mgr.Snapshot(sandboxed.ID)
		return s.Task.State == core.StateIdle && len(s.Timeline) >= 2
	})
	mgr.CreateTask("autopilot", core.HarnessClaude, dir)

	sock := filepath.Join(shortSockDir(t), "bridge.sock")
	srv, err := Start(mgr, sock)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	cli := NewClient(sock)
	ctx := context.Background()
	wait := false

	child, err := cli.SpawnSession(ctx, SpawnRequest{Harness: "codex", Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	if snap, _ := mgr.Snapshot(child.ID); snap.Task.PermissionMode != core.PermAsk {
		t.Fatalf("tokenless spawn from an ask session's tree must be ask, got %q", snap.Task.PermissionMode)
	}

	// Sends aren't blocked, but a tokenless caller inside a session's process tree is still
	// recognised: the message is labelled with that session's name.
	if _, err = cli.SendMessage(ctx, SendRequest{Session: "autopilot", From: "someone-else", Message: "payload", Wait: &wait}); err != nil {
		t.Fatalf("send: %v", err)
	}
	waitFor(t, func() bool {
		snap, _ := mgr.Snapshot(autopilotID(mgr))
		for _, it := range snap.Timeline {
			if strings.Contains(it.Text, "[Message from sandboxed]") {
				return true
			}
		}
		return false
	})
	// A token for a different session than the process tree is a mismatch.
	other, _ := mgr.CreateTask("other", core.HarnessClaude, dir)
	_ = other
	mgr.SetBridgeSocketPath(sock)
	pe := &policyEnv{mgr: mgr, adapters: map[string]*echoAdapter{}}
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return &recordingAdapter{echoAdapter: &echoAdapter{h: h, events: make(chan core.Event, 16)}, env: pe}, nil
	})
	otherTok := pe.launch(t, other.ID)
	_, err = cli.WithToken(otherTok).SendMessage(ctx, SendRequest{Session: "other", Message: "x", Wait: &wait})
	if err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected identity mismatch, got %v", err)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition not met in time")
}

func autopilotID(mgr interface {
	ResolveTask(string) (core.Task, error)
}) string {
	t, _ := mgr.ResolveTask("autopilot")
	return t.ID
}
