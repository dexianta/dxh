package manager

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
)

func TestSpawnSessionCapsNativePermissionsAndPersists(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cap.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	// Codex runs in a read-only sandbox; claude is configured with bypassPermissions.
	if _, err := mgr.SetProviderPermissions(core.ProviderPermissions{Harness: core.HarnessCodex, DefaultMode: core.PermAuto, NativeMode: "on-request", Sandbox: "read-only", SideEffectGuard: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetProviderPermissions(core.ProviderPermissions{Harness: core.HarnessClaude, DefaultMode: core.PermAuto, NativeMode: "bypassPermissions", SideEffectGuard: false}); err != nil {
		t.Fatal(err)
	}
	caller, _ := mgr.CreateTask("reader", core.HarnessCodex, t.TempDir())

	child, err := mgr.SpawnSession(SpawnRequest{CallerTaskID: caller.ID, Harness: core.HarnessClaude, Name: "kid"})
	if err != nil {
		t.Fatalf("SpawnSession: %v", err)
	}
	if child.PermissionMode != core.PermAuto {
		t.Fatalf("auto caller: child mode %q", child.PermissionMode)
	}
	perms, _ := mgr.TaskPermissions(child.ID)
	if perms.NativeMode == "bypassPermissions" || !perms.SideEffectGuard {
		t.Fatalf("child must be clamped to the restricted caller, got %+v", perms)
	}

	// Grandchild spawned by the clamped child stays clamped too.
	grand, err := mgr.SpawnSession(SpawnRequest{CallerTaskID: child.ID, Harness: core.HarnessClaude})
	if err != nil {
		t.Fatal(err)
	}
	if gp, _ := mgr.TaskPermissions(grand.ID); gp.NativeMode == "bypassPermissions" {
		t.Fatalf("grandchild escaped the cap: %+v", gp)
	}

	// A session spawned by the user is not capped.
	free, _ := mgr.SpawnSession(SpawnRequest{Harness: core.HarnessClaude, Cwd: t.TempDir()})
	if fp, _ := mgr.TaskPermissions(free.ID); fp.NativeMode != "bypassPermissions" {
		t.Fatalf("user spawn should use provider settings, got %+v", fp)
	}

	// The cap survives a dxh restart.
	mgr.Close()
	_ = st.Close()
	st2, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	mgr2, err := New(st2, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr2.Close()
	if p2, ok := mgr2.TaskPermissions(child.ID); !ok || p2.NativeMode == "bypassPermissions" {
		t.Fatalf("cap lost after restart: ok=%v %+v", ok, p2)
	}
}

func TestCheckSendAllowedComparesNativeTiers(t *testing.T) {
	mgr := newTestMgr(t)
	if _, err := mgr.SetProviderPermissions(core.ProviderPermissions{Harness: core.HarnessCodex, DefaultMode: core.PermAuto, NativeMode: "on-request", Sandbox: "danger-full-access", SideEffectGuard: true}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	claude, _ := mgr.CreateTask("claude-std", core.HarnessClaude, dir)
	codex, _ := mgr.CreateTask("codex-full", core.HarnessCodex, dir)

	if err := mgr.CheckSendAllowed(claude.ID, codex.ID); err == nil || !strings.Contains(err.Error(), "looser") {
		t.Fatalf("standard -> unrestricted send must be rejected, got %v", err)
	}
	if err := mgr.CheckSendAllowed(codex.ID, claude.ID); err != nil {
		t.Fatalf("unrestricted -> standard send should be allowed: %v", err)
	}
	if err := mgr.CheckSendAllowed("", codex.ID); err != nil {
		t.Fatalf("the user is never restricted: %v", err)
	}
	// A child the caller spawned is never looser, so the caller can always talk to it.
	kid, err := mgr.SpawnSession(SpawnRequest{CallerTaskID: claude.ID, Harness: core.HarnessCodex})
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.CheckSendAllowed(claude.ID, kid.ID); err != nil {
		t.Fatalf("caller -> own child: %v", err)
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

// An ask-mode claude session gates every tool call; a codex child in the default
// workspace-write sandbox would edit files and run commands without any prompt, so it
// must be confined to the read-only sandbox. A claude child stays dxh-managed (ask).
func TestAskCallerConfinesCodexChildToReadOnly(t *testing.T) {
	mgr := newTestMgr(t)
	caller, _ := mgr.CreateTask("careful", core.HarnessClaude, t.TempDir())
	if err := mgr.SetPermissionMode(caller.ID, core.PermAsk); err != nil {
		t.Fatal(err)
	}
	codexKid, err := mgr.SpawnSession(SpawnRequest{CallerTaskID: caller.ID, Harness: core.HarnessCodex})
	if err != nil {
		t.Fatal(err)
	}
	cp, _ := mgr.TaskPermissions(codexKid.ID)
	if codexKid.PermissionMode != core.PermAsk || cp.Sandbox != "read-only" {
		t.Fatalf("codex child of ask claude: mode=%q sandbox=%q, want ask/read-only", codexKid.PermissionMode, cp.Sandbox)
	}
	claudeKid, err := mgr.SpawnSession(SpawnRequest{CallerTaskID: caller.ID, Harness: core.HarnessClaude})
	if err != nil {
		t.Fatal(err)
	}
	if kp, _ := mgr.TaskPermissions(claudeKid.ID); kp.NativeMode != "" || claudeKid.PermissionMode != core.PermAsk {
		t.Fatalf("claude child of ask claude: mode=%q native=%q, want ask/dxh-managed", claudeKid.PermissionMode, kp.NativeMode)
	}
	// The caller can talk to both children, but not to a default codex session, which
	// edits the workspace unprompted even in ask mode.
	for _, id := range []string{codexKid.ID, claudeKid.ID} {
		if err := mgr.CheckSendAllowed(caller.ID, id); err != nil {
			t.Fatalf("caller -> own child %s: %v", id, err)
		}
	}
	plainCodex, _ := mgr.CreateTask("codex-ask", core.HarnessCodex, t.TempDir())
	_ = mgr.SetPermissionMode(plainCodex.ID, core.PermAsk)
	if err := mgr.CheckSendAllowed(caller.ID, plainCodex.ID); err == nil {
		t.Fatalf("ask claude -> workspace-write codex must be rejected")
	}
}
