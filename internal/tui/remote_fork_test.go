package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/store"
)

// `/fork @mini` end to end through the TUI: the success toast must carry what the fork
// left behind and the receiver's fallbacks, not just "Forked".
func TestRemoteForkSlashCommandSurfacesNotes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	prev := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(h core.Harness) bool { return h == core.HarnessCodex })
	t.Cleanup(func() { discover.SetHarnessInstalledFn(prev) })

	miniDir := t.TempDir()
	miniSt, err := store.Open(filepath.Join(miniDir, "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer miniSt.Close()
	miniMgr, err := manager.New(miniSt, "")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := peer.StartServer(peer.ServerConfig{Store: miniSt, Manager: miniMgr, ListenAddr: "127.0.0.1:0", ReposBaseDir: filepath.Join(miniDir, "repos"), PeerName: "mini"})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	raw, _, err := srv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := peer.ParseInviteURI(raw)
	inv.URL = "http://" + srv.Addr()
	pr, err := peer.NewClient().Pair(context.Background(), inv, peer.PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}

	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-b", "main"}, {"commit", "--allow-empty", "-m", "init"}} {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, ".env.local"), []byte("K=V\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	localSt, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer localSt.Close()
	if err := localSt.CreatePeer(store.PeerRecord{ID: "p_mini", Name: "mini", URL: inv.URL, OutboundToken: pr.IssuedToken}); err != nil {
		t.Fatal(err)
	}
	localMgr, err := manager.New(localSt, "")
	if err != nil {
		t.Fatal(err)
	}
	task, err := localMgr.CreateTask("laptop-work", core.HarnessAgy, repo)
	if err != nil {
		t.Fatal(err)
	}

	m := newTestModel(localMgr)
	defer m.Close()
	m.width, m.height = 120, 30
	m.mode = modeChat
	m.activeTaskID = task.ID
	snap, _ := localMgr.Snapshot(task.ID)
	_, cmd := m.executeSlashCommand(snap, "fork", "@mini")
	if cmd == nil {
		t.Fatal("expected a remote fork command")
	}
	m.Update(cmd())
	if strings.Contains(m.toast, "error") {
		t.Fatalf("fork failed: %s", m.toast)
	}
	for _, want := range []string{".env.local", "fell back to codex"} {
		if !strings.Contains(m.toast, want) {
			t.Errorf("toast %q lacks %q", m.toast, want)
		}
	}
	// Where it landed comes first, as "<peer>: <full path> (branch …)", and the path is real.
	loc := regexp.MustCompile(`^⑂ Forked to mini: (/\S+/\.dxh/worktrees/[^/]+/laptop-work) \(branch dxh/fork-laptop-work\)`).FindStringSubmatch(m.toast)
	if loc == nil {
		t.Fatalf("toast %q doesn't start with the fork's location", m.toast)
	}
	if st, err := os.Stat(loc[1]); err != nil || !st.IsDir() {
		t.Errorf("toast path %s is not the fork's worktree: %v", loc[1], err)
	}
}

// The fork modal shows where a remote fork will land before you confirm: the peer's clone
// by default once resolve-repo answers, the isolated mirror or a new folder when picked.
func TestRemoteForkModalShowsDestination(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreatePeer(store.PeerRecord{ID: "p_mini", Name: "mini", URL: "http://127.0.0.1:1", OutboundToken: "x"}); err != nil {
		t.Fatal(err)
	}
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	task, err := mgr.CreateTask("laptop-work", core.HarnessAgy, repo)
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	defer m.Close()
	m.width, m.height = 100, 40
	m.mode = modeChat
	m.activeTaskID = task.ID
	_ = m.openForkModal(task.ID, nil, repo)
	m.newPeerIdx = 1 // @mini
	// The preview wraps rather than cutting the path: compare with whitespace collapsed.
	render := func() string {
		return strings.Join(strings.Fields(strings.Join(m.renderInlineNewTaskPanel(m.width), "\n")), " ")
	}

	if out := render(); !strings.Contains(out, "auto (its own clone if origin matches, else isolated)") {
		t.Errorf("before resolve-repo answers, the default should read auto:\n%s", out)
	}
	m.Update(peerResolveDoneMsg{seq: m.newForkPreflightSeq, peerName: "mini", resp: peer.ResolveRepoResponse{
		IsolatedDir:  "/Users/mini/.dxh/repos/app-1234abcd",
		WorktreesDir: "/Users/mini/.dxh/worktrees/app-1234abcd",
		Matches: []peer.RepoMatch{
			{Path: "/Users/mini/code/app", MatchBy: "origin"},
			{Path: "/Users/mini/code/upstream-app", MatchBy: "root_commit"},
		},
	}})
	out := render()
	if !strings.Contains(out, "its clone /Users/mini/code/app") || !strings.Contains(out, "mini: /Users/mini/.dxh/worktrees/app-1234abcd/laptop-work") || !strings.Contains(out, "(branch dxh/fork-laptop-work; suffix added if taken)") {
		t.Errorf("default destination should be the peer's origin-matching clone, with the outside worktree path:\n%s", out)
	}
	m.newPeerDestIdx = 1 // isolated
	if out := render(); !strings.Contains(out, "mini: /Users/mini/.dxh/worktrees/app-1234abcd/laptop-work") {
		t.Errorf("isolated destination path missing:\n%s", out)
	}
	m.newPeerDestIdx = 2 // root_commit-only match offered explicitly after isolated
	if out := render(); !strings.Contains(out, "same history /Users/mini/code/upstream-app (different origin)") {
		t.Errorf("root-commit-only clone should still be offered after isolated:\n%s", out)
	}
	m.newPeerDestIdx = 3 // new folder
	m.newPeerDestPath = []rune("~/code/app-try")
	if out := render(); !strings.Contains(out, "mini: ~/code/app-try (branch dxh/fork-laptop-work)") {
		t.Errorf("new-folder destination missing:\n%s", out)
	}

	// When the peer only has a root_commit match (no origin match), the default must be isolated.
	m.Update(peerResolveDoneMsg{seq: m.newForkPreflightSeq, peerName: "mini", resp: peer.ResolveRepoResponse{
		IsolatedDir:  "/Users/mini/.dxh/repos/app-1234abcd",
		WorktreesDir: "/Users/mini/.dxh/worktrees/app-1234abcd",
		Matches:      []peer.RepoMatch{{Path: "/Users/mini/code/upstream-app", MatchBy: "root_commit"}},
	}})
	m.newPeerDestIdx = 0
	if out := render(); !strings.Contains(out, "isolated mirror (⑂ Remote tab)") {
		t.Errorf("root-commit-only match must NOT be the default destination:\n%s", out)
	}
}
