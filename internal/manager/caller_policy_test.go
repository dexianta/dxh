package manager

import (
	"testing"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

// A session in ask mode spawns ask-mode children; an auto session's children get the
// provider default. Nothing about the child is locked: the user can switch it like any
// other session, and its native settings are the provider's.
func TestSpawnSessionInheritsAskModeOnly(t *testing.T) {
	mgr := newTestMgr(t)
	if _, err := mgr.SetProviderPermissions(core.ProviderPermissions{Harness: core.HarnessCodex, DefaultMode: core.PermAuto, NativeMode: "never", Sandbox: "workspace-write"}); err != nil {
		t.Fatal(err)
	}
	careful, _ := mgr.CreateTask("careful", core.HarnessClaude, t.TempDir())
	if err := mgr.SetPermissionMode(careful.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	child, err := mgr.SpawnSession(SpawnRequest{CallerTaskID: careful.ID, Harness: core.HarnessCodex, Name: "kid", Cwd: t.TempDir()})
	if err != nil {
		t.Fatalf("SpawnSession: %v", err)
	}
	if child.PermissionMode != core.PermAsk {
		t.Fatalf("child of an ask-mode session must start in ask mode, got %q", child.PermissionMode)
	}
	if err := mgr.SetPermissionMode(child.ID, core.PermAuto); err != nil {
		t.Fatalf("the user must be able to switch a spawned child: %v", err)
	}
	if got := mgr.ProviderPermissions(core.HarnessCodex); got.Sandbox != "workspace-write" || got.NativeMode != "never" {
		t.Fatalf("spawning must not change provider settings: %+v", got)
	}

	brisk, _ := mgr.CreateTask("brisk", core.HarnessClaude, t.TempDir())
	if err := mgr.SetPermissionMode(brisk.ID, core.PermAuto); err != nil {
		t.Fatal(err)
	}
	child2, err := mgr.SpawnSession(SpawnRequest{CallerTaskID: brisk.ID, Harness: core.HarnessCodex, Name: "kid2", Cwd: t.TempDir()})
	if err != nil {
		t.Fatalf("SpawnSession: %v", err)
	}
	if child2.PermissionMode != core.PermAuto {
		t.Fatalf("child of an auto session gets the provider default (auto), got %q", child2.PermissionMode)
	}
}

func TestSpawnSessionUnknownParentOrCaller(t *testing.T) {
	mgr := newTestMgr(t)
	if _, err := mgr.SpawnSession(SpawnRequest{ParentTaskID: "t_missing", Harness: core.HarnessCodex}); err == nil {
		t.Fatalf("expected unknown parent error")
	}
	if _, err := mgr.SpawnSession(SpawnRequest{CallerTaskID: "t_missing", Harness: core.HarnessCodex, Cwd: t.TempDir()}); err == nil {
		t.Fatalf("expected unknown caller error")
	}
}

func newTestMgr(t *testing.T) *Manager {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

// A name the spawner chose sticks: the harness's own title for a spawned session is its
// first prompt ("[Message from …]: …") and must not replace it.
func TestSpawnSessionKeepsExplicitName(t *testing.T) {
	mgr := newTestMgr(t)
	child, err := mgr.SpawnSession(SpawnRequest{Harness: core.HarnessClaude, Name: "rssb-audit", Cwd: t.TempDir()})
	if err != nil {
		t.Fatalf("SpawnSession: %v", err)
	}
	if !child.CustomName {
		t.Fatalf("an explicit spawn name must be kept (CustomName)")
	}
	unnamed, err := mgr.SpawnSession(SpawnRequest{Harness: core.HarnessClaude, Cwd: t.TempDir()})
	if err != nil {
		t.Fatalf("SpawnSession: %v", err)
	}
	if unnamed.CustomName {
		t.Fatalf("a generated name should still follow the harness title")
	}
}
