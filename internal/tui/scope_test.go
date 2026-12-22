package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"

	tea "github.com/charmbracelet/bubbletea"
)

func TestScopeDir_FiltersCatalogAndDefaultsNewSession(t *testing.T) {
	base := t.TempDir()
	scopeDir := filepath.Join(base, "dxh")
	subDir := filepath.Join(scopeDir, "internal")
	otherDir := filepath.Join(base, "dxh-other")
	for _, d := range []string{scopeDir, subDir, otherDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	st, err := store.Open(filepath.Join(base, "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()

	// Create tasks inside and outside scopeDir.
	inTask, err := mgr.CreateTask("In-scope task", core.HarnessCodex, scopeDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.CreateTask("Out-of-scope task", core.HarnessCodex, otherDir); err != nil {
		t.Fatal(err)
	}
	// Enable remote autostart setting in DB; scoped mode must still suppress auto-start.
	_ = mgr.SaveSetting("remote_autostart", "local")

	m := newTestModel(mgr)
	defer testLocal(m).StopNetwork()
	m.SetScopeDir(scopeDir)

	// 1. Scan options carry ScopeDir and CwdMatch.
	opts := m.catalogScanOptions()
	if opts.ScopeDir != filepath.Clean(scopeDir) || opts.CwdMatch == nil {
		t.Fatalf("expected scoped catalogScanOptions, got %+v", opts)
	}
	if !opts.CwdMatch(scopeDir) || !opts.CwdMatch(subDir) || !opts.CwdMatch(filepath.Join(scopeDir, ".claude", "worktrees", "dev")) {
		t.Fatalf("expected CwdMatch to accept scopeDir, subdir, and worktree")
	}
	if opts.CwdMatch(otherDir) {
		t.Fatalf("expected CwdMatch to reject sibling dir %q", otherDir)
	}

	// 2. Catalog entries only include in-scope tasks & discovered sessions.
	now := time.Now()
	m.discoverRes.Sessions = []discover.Session{
		{Harness: core.HarnessClaude, SessionID: "d-in", Title: "Discovered in", Cwd: subDir, UpdatedAt: now},
		{Harness: core.HarnessClaude, SessionID: "d-out", Title: "Discovered out", Cwd: otherDir, UpdatedAt: now},
	}
	entries := m.catalogEntries()
	if len(entries) != 2 {
		t.Fatalf("got %d entries, want 2 (1 task + 1 discovered in scope)", len(entries))
	}
	for _, e := range entries {
		if e.TaskID != inTask.ID && e.NativeID != "d-in" {
			t.Fatalf("unexpected out-of-scope catalog entry: %+v", e)
		}
	}

	// 3. Brand title displays scoped directory.
	if title := m.brandTitle(); !strings.Contains(title, filepath.Base(scopeDir)) {
		t.Fatalf("expected brandTitle %q to contain scoped folder name %q", title, filepath.Base(scopeDir))
	}

	// 4. New task modal defaults to scopeDir when fallbackCwd is empty.
	m.openNewTaskModal(false, "", "")
	if got := string(m.newCwd); got != filepath.Clean(scopeDir) {
		t.Fatalf("newCwd = %q, want %q", got, filepath.Clean(scopeDir))
	}

	// 5. Scoped mode never auto-starts global remote control.
	if testLocal(m).Autostart(true) || m.mgr.RemoteState().Running {
		t.Fatalf("expected a scoped host not to resume remote control")
	}

	// 6. Scoped mode hides "+" (new folder) and prevents cursor from climbing into the folder bar.
	m.mode = modeCatalog
	m.width, m.height = 120, 30
	tabs, _, _ := m.buildCatalog()
	bar := stripANSI(m.renderFolderBar(tabs, m.width, "✦"))
	if strings.Contains(bar, "+") {
		t.Fatalf("expected scoped folder bar to omit '+', got %q", bar)
	}
	for _, hit := range m.folderTabHits {
		if hit.cwd == catalogTabNewFolder {
			t.Fatalf("expected no catalogTabNewFolder hit in scoped mode, got %+v", m.folderTabHits)
		}
	}
	m.catalogCursor = 0
	for _, k := range []tea.KeyMsg{
		{Type: tea.KeyUp},
		{Type: tea.KeyLeft},
		{Type: tea.KeyRunes, Runes: []rune{'h'}},
		{Type: tea.KeyRunes, Runes: []rune{'t'}},
	} {
		updated, _ := m.Update(k)
		m = updated.(*Model)
		if m.catalogFolderFocus {
			t.Fatalf("key %v should not focus folder bar in scoped mode", k)
		}
	}
}

func TestMatchesDirScope_OutsideWorktree(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	proj := filepath.Join(home, "code", "dxh")
	wt := filepath.Join(home, ".dxh", "worktrees", "dxh-12345678", "feat")
	gitDir := filepath.Join(home, "code", "dxh", ".git", "worktrees", "feat")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manager.WriteWorktreeProjectRoot(wt, proj)

	if !manager.MatchesDirScope(proj, wt) {
		t.Fatalf("expected outside worktree %q to match project scope %q", wt, proj)
	}
	if manager.MatchesDirScope(filepath.Join(home, "code", "other"), wt) {
		t.Fatalf("expected outside worktree %q NOT to match unrelated project", wt)
	}
}
