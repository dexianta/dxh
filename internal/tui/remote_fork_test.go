package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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
	prev := discover.HarnessInstalledFn
	discover.HarnessInstalledFn = func(h core.Harness) bool { return h == core.HarnessCodex }
	t.Cleanup(func() { discover.HarnessInstalledFn = prev })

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

	m := NewModel(localMgr)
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
	for _, want := range []string{"Forked to @mini", ".env.local", "fell back to codex"} {
		if !strings.Contains(m.toast, want) {
			t.Errorf("toast %q lacks %q", m.toast, want)
		}
	}
}
