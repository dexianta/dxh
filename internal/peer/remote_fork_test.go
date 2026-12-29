package peer

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/adapter"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

// rfAdapter is a fake harness: every prompt completes a turn with a one-line reply and
// no subprocess is ever launched.
type rfAdapter struct {
	h       core.Harness
	events  chan core.Event
	mu      sync.Mutex
	prompts []string
}

func (f *rfAdapter) Harness() core.Harness     { return f.h }
func (f *rfAdapter) Events() <-chan core.Event { return f.events }
func (f *rfAdapter) Start(context.Context, adapter.StartOptions) (string, error) {
	return "native-" + string(f.h), nil
}
func (f *rfAdapter) Resume(context.Context, string, adapter.StartOptions) error { return nil }
func (f *rfAdapter) Prompt(_ context.Context, text string) error {
	f.mu.Lock()
	f.prompts = append(f.prompts, text)
	f.mu.Unlock()
	go func() {
		f.events <- core.Event{Type: core.EventStateChanged, State: core.StateRunning}
		f.events <- core.Event{Type: core.EventTextDelta, Text: "fake reply"}
		f.events <- core.Event{Type: core.EventTurnDone}
		f.events <- core.Event{Type: core.EventStateChanged, State: core.StateIdle}
	}()
	return nil
}
func (f *rfAdapter) Cancel(context.Context) error                      { return nil }
func (f *rfAdapter) Respond(context.Context, core.InputDecision) error { return nil }
func (f *rfAdapter) Close() error                                      { return nil }

// installFakeAdapters returns a func listing every prompt the fakes have received.
func installFakeAdapters(mgr *manager.Manager) func() []string {
	var mu sync.Mutex
	var made []*rfAdapter
	mgr.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		a := &rfAdapter{h: h, events: make(chan core.Event, 16)}
		mu.Lock()
		made = append(made, a)
		mu.Unlock()
		return a, nil
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		var out []string
		for _, a := range made {
			a.mu.Lock()
			out = append(out, a.prompts...)
			a.mu.Unlock()
		}
		return out
	}
}

// onlyInstalled pins which harnesses count as installed so assertions don't depend on
// the machine running the tests (a dev Mac vs Linux CI).
func onlyInstalled(t *testing.T, hs ...core.Harness) {
	t.Helper()
	prev := discover.HarnessInstalledFn()
	discover.SetHarnessInstalledFn(func(h core.Harness) bool {
		for _, x := range hs {
			if x == h {
				return true
			}
		}
		return false
	})
	t.Cleanup(func() { discover.SetHarnessInstalledFn(prev) })
}

type rfRig struct {
	laptop    *manager.Manager
	mini      *manager.Manager
	miniStore *store.Store
	miniSrv   *Server
	miniPeer  store.PeerRecord // laptop's record for mini (outbound)
	miniSeen  func() []string  // prompts mini's fake harnesses received
	reposDir  string
	home      string
}

// newRemoteForkRig starts two in-process dxh nodes: "laptop" (manager only, the sender) and
// "mini" (manager + peer server, the receiver), paired with a one-time invite.
func newRemoteForkRig(t *testing.T) *rfRig {
	t.Helper()
	home := t.TempDir()
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	t.Setenv("HOME", home)
	onlyInstalled(t, core.HarnessAgy, core.HarnessCodex, core.HarnessClaude)

	lst, err := store.Open(filepath.Join(t.TempDir(), "laptop.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lst.Close() })
	laptop, err := manager.New(lst, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(laptop.Close)
	installFakeAdapters(laptop)

	srv, mst, mini, reposDir := startTestPeerNode(t, "mini")
	miniSeen := installFakeAdapters(mini)

	raw, _, err := srv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := ParseInviteURI(raw)
	if err != nil {
		t.Fatal(err)
	}
	inv.URL = "http://" + srv.Addr()
	pr, err := NewClient().Pair(context.Background(), inv, PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}
	return &rfRig{
		laptop:    laptop,
		mini:      mini,
		miniStore: mst,
		miniSrv:   srv,
		miniPeer:  store.PeerRecord{Name: "mini", URL: inv.URL, OutboundToken: pr.IssuedToken},
		miniSeen:  miniSeen,
		reposDir:  reposDir,
		home:      home,
	}
}

func (r *rfRig) miniTask(t *testing.T, id string) manager.TaskSnapshot {
	t.Helper()
	snap, ok := r.mini.Snapshot(id)
	if !ok {
		t.Fatalf("mini has no task %s", id)
	}
	return snap
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=tester", "GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=tester", "GIT_COMMITTER_EMAIL=tester@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// sourceTask registers an idle managed session on the laptop with carried conversation turns.
func sourceTask(t *testing.T, mgr *manager.Manager, name, cwd string, h core.Harness, model, effort string, perm core.PermissionMode, turns int) core.Task {
	t.Helper()
	var hist []core.ForkHistoryItem
	for i := 0; i < turns; i++ {
		kind := "user"
		if i%2 == 1 {
			kind = "assistant"
		}
		hist = append(hist, core.ForkHistoryItem{Kind: kind, Harness: h, Text: kind + " turn " + string(rune('A'+i)) + " about " + cwd + "/main.go"})
	}
	task, err := mgr.CreateForkedTask(core.Task{
		Name:           name,
		Cwd:            cwd,
		ActiveHarness:  h,
		Model:          model,
		Effort:         effort,
		PermissionMode: perm,
	}, hist, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

// writeClaudeTranscript writes a native Claude transcript under $HOME/.claude/projects with
// `pairs` user/assistant exchanges; the last assistant turn also runs a Bash tool.
func writeClaudeTranscript(t *testing.T, home, sessionID string, pairs int) string {
	t.Helper()
	dir := filepath.Join(home, ".claude", "projects", "-tmp-proj")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	line := func(v any) {
		raw, _ := json.Marshal(v)
		b.Write(raw)
		b.WriteByte('\n')
	}
	for i := 0; i < pairs; i++ {
		ts := time.Date(2026, 1, 1, 0, i, 0, 0, time.UTC).Format(time.RFC3339)
		line(map[string]any{"type": "user", "timestamp": ts, "message": map[string]any{"role": "user", "content": "native question " + string(rune('A'+i))}})
		content := []map[string]any{{"type": "text", "text": "native answer " + string(rune('A'+i))}}
		if i == pairs-1 {
			content = append(content, map[string]any{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": "go test ./native-tool-marker"}})
		}
		line(map[string]any{"type": "assistant", "timestamp": ts, "message": map[string]any{"role": "assistant", "content": content}})
	}
	path := filepath.Join(dir, sessionID+".jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A remote fork of a managed session must carry the same settings a local fork would and a
// handoff that describes only the source repo, with exactly one (receiver-side) boundary.
func TestForkToPeer_ManagedTaskSettingsAndHandoff(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "https://github.com/dexianta/sample.git")

	// dxh's own process cwd is an unrelated dirty repo: nothing from it may leak into the fork.
	other := initPeerTestRepo(t, "")
	if err := os.WriteFile(filepath.Join(other, "LEAKED_FROM_PROCESS_CWD.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(other)

	longName := "investigate the flaky websocket reconnect path in the relay"
	src := sourceTask(t, r.laptop, longName, repo, core.HarnessCodex, "gpt-5.5", "high", core.PermAsk, 4)

	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{
		SourceTaskID: src.ID,
		CarryContext: true,
	}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	got := r.miniTask(t, resp.TaskID)

	if got.Task.ActiveHarness != core.HarnessCodex || got.Task.Model != "gpt-5.5" || got.Task.Effort != "high" {
		t.Errorf("harness/model/effort = %s/%s/%s, want codex/gpt-5.5/high", got.Task.ActiveHarness, got.Task.Model, got.Task.Effort)
	}
	if got.Task.PermissionMode != core.PermAsk {
		t.Errorf("permission = %q, want ask", got.Task.PermissionMode)
	}
	if n := len([]rune(got.Task.Name)); n > 44 {
		t.Errorf("task name not trimmed like a local fork (%d runes): %q", n, got.Task.Name)
	}
	if !strings.HasPrefix(got.Task.Name, "fork: investigate") {
		t.Errorf("task name = %q", got.Task.Name)
	}

	h := got.Task.PendingHandoff
	if strings.Contains(h, "LEAKED_FROM_PROCESS_CWD") {
		t.Errorf("handoff leaked git status of dxh's process cwd:\n%s", h)
	}
	if strings.Count(h, "WORKSPACE BOUNDARY") != 1 {
		t.Errorf("want exactly one workspace boundary, got:\n%s", h)
	}
	if strings.Contains(h, "working directory is .") {
		t.Errorf("handoff tells the agent its cwd is \".\":\n%s", h)
	}
	if !strings.Contains(h, "assistant turn D") || !strings.Contains(h, got.Task.Cwd) {
		t.Errorf("handoff missing conversation or concrete cwd:\n%s", h)
	}
	if strings.Contains(h, "about "+repo) {
		t.Errorf("conversation still points the agent at the source checkout %s:\n%s", repo, h)
	}
}

// A source task that no longer exists must fail the fork rather than silently forking a
// blank session from whatever cwd the caller passed.
func TestForkToPeer_MissingSourceTaskFails(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "")
	_, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{
		SourceTaskID: "t_gone",
		Cwd:          repo,
		CarryContext: true,
	}, "", "")
	if err == nil {
		t.Fatal("expected an error for a missing source task")
	}
	if n := len(r.mini.SortedSnapshots()); n != 0 {
		t.Fatalf("mini created %d task(s) for a failed fork", n)
	}
}

// Without an explicit or inherited mode, the sender's provider default applies (as in a
// local fork) instead of a hard-coded "auto".
func TestForkToPeer_PermissionDefaultsToSenderProvider(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "")
	if _, err := r.laptop.SetProviderPermissions(core.ProviderPermissions{Harness: core.HarnessClaude, DefaultMode: core.PermAsk}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.mini.SetProviderPermissions(core.ProviderPermissions{Harness: core.HarnessClaude, DefaultMode: core.PermAuto}); err != nil {
		t.Fatal(err)
	}
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{
		SourceSession: &discover.Session{Harness: core.HarnessClaude, SessionID: "s1", Cwd: repo, Title: "native row"},
	}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	if got := r.miniTask(t, resp.TaskID).Task.PermissionMode; got != core.PermAsk {
		t.Fatalf("permission = %q, want ask (sender's claude default)", got)
	}
}

// Files left behind (likely secrets, oversized files) and receiver-side fallbacks must be
// reported back to the user instead of being dropped silently.
func TestForkToPeer_ReportsSkippedFilesAndHarnessFallback(t *testing.T) {
	r := newRemoteForkRig(t)
	onlyInstalled(t, core.HarnessCodex) // mini has no agy
	repo := initPeerTestRepo(t, "")
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("TOKEN=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("carried\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := sourceTask(t, r.laptop, "secrets", repo, core.HarnessAgy, "", "", core.PermAuto, 2)
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, CarryContext: true}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	if _, err := os.Stat(filepath.Join(resp.Cwd, ".env")); !os.IsNotExist(err) {
		t.Fatalf(".env must not be transferred (stat err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(resp.Cwd, "notes.txt")); err != nil {
		t.Fatalf("untracked notes.txt not carried: %v", err)
	}
	notes := strings.Join(resp.Notes, "\n")
	if !strings.Contains(notes, ".env") {
		t.Errorf("notes don't mention the skipped .env: %q", notes)
	}
	if !strings.Contains(notes, "fell back to codex") {
		t.Errorf("notes don't mention the harness fallback: %q", notes)
	}
	got := r.miniTask(t, resp.TaskID)
	if got.Task.ActiveHarness != core.HarnessCodex {
		t.Errorf("mini harness = %s, want codex fallback", got.Task.ActiveHarness)
	}
	if !strings.Contains(got.Task.PendingHandoff, "not copied to this machine\n- .env") {
		t.Errorf("handoff doesn't tell the agent .env was left behind:\n%s", got.Task.PendingHandoff)
	}
}

func TestCheckBundleSize(t *testing.T) {
	if err := checkBundleSize(MaxForkBundleBytes); err != nil {
		t.Fatalf("bundle at the limit rejected: %v", err)
	}
	if err := checkBundleSize(MaxForkBundleBytes + 1); err == nil || !strings.Contains(err.Error(), "100 MiB") {
		t.Fatalf("oversized bundle not rejected clearly: %v", err)
	}
}

// A native-only Catalog row carries its hydrated history including the last turn's tool
// actions, exactly as a local fork does.
func TestForkToPeer_NativeSessionHistoryIncludesTools(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "")
	tr := writeClaudeTranscript(t, r.home, "sess-native", 3)
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{
		SourceSession: &discover.Session{Harness: core.HarnessClaude, SessionID: "sess-native", Cwd: repo, Title: "native", Transcript: tr},
		CarryContext:  true,
	}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	h := r.miniTask(t, resp.TaskID).Task.PendingHandoff
	if !strings.Contains(h, "native answer C") || !strings.Contains(h, "native-tool-marker") {
		t.Fatalf("handoff missing hydrated turns or recent tool actions:\n%s", h)
	}
}

// Local and remote forks of the same sparse managed session (2 turns in memory, more in
// the native transcript) must resolve identical settings and carry the same history.
func TestForkParity_LocalAndRemoteResolveSourceIdentically(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "")
	task, err := r.laptop.CreateTaskWithOptions("parity source", core.HarnessClaude, repo, "claude-opus-5-5", "high")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.laptop.SendPrompt(task.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		s, _ := r.laptop.Snapshot(task.ID)
		if s.Task.State != core.StateRunning && s.NativeID != "" && len(s.Timeline) >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fake turn never finished: %+v", s.Task)
		}
		time.Sleep(10 * time.Millisecond)
	}
	snap, _ := r.laptop.Snapshot(task.ID)
	writeClaudeTranscript(t, r.home, snap.NativeID, 4) // 8 turns natively vs 2 in memory

	local, err := r.laptop.ForkTask(context.Background(), manager.ForkRequest{SourceTaskID: task.ID, Worktree: true, CarryContext: true})
	if err != nil {
		t.Fatalf("local ForkTask: %v", err)
	}
	remote, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: task.ID, CarryContext: true}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	ls, _ := r.laptop.Snapshot(local.Task.ID)
	rs := r.miniTask(t, remote.TaskID)
	if ls.Task.Name != rs.Task.Name || ls.Task.ActiveHarness != rs.Task.ActiveHarness ||
		ls.Task.Model != rs.Task.Model || ls.Task.Effort != rs.Task.Effort {
		t.Errorf("local %q %s/%s/%s vs remote %q %s/%s/%s", ls.Task.Name, ls.Task.ActiveHarness, ls.Task.Model, ls.Task.Effort,
			rs.Task.Name, rs.Task.ActiveHarness, rs.Task.Model, rs.Task.Effort)
	}
	count := func(s manager.TaskSnapshot) int {
		n := 0
		for _, it := range s.Timeline {
			if it.Kind == "user" || it.Kind == "assistant" {
				n++
			}
		}
		return n
	}
	if count(ls) != 8 || count(rs) != 8 {
		t.Errorf("seeded history: local %d, remote %d, want 8 each (hydrated from the native transcript)", count(ls), count(rs))
	}
	for _, s := range []manager.TaskSnapshot{ls, rs} {
		if !strings.Contains(s.Task.PendingHandoff, "native-tool-marker") {
			t.Errorf("%s handoff lacks hydrated tool actions:\n%s", s.Task.ID, s.Task.PendingHandoff)
		}
	}
}

// A detached HEAD forks fine and never renders an empty "(branch )" in the remote notes.
func TestForkToPeer_DetachedHead(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "")
	gitT(t, repo, "checkout", "--detach")
	if err := os.WriteFile(filepath.Join(repo, "main.go"), []byte("package main\n// detached wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := sourceTask(t, r.laptop, "detached", repo, core.HarnessCodex, "", "", core.PermAuto, 2)
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, CarryContext: true}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(resp.Cwd, "main.go"))
	if err != nil || !strings.Contains(string(b), "detached wip") {
		t.Fatalf("dirty detached-HEAD change not carried: %q err=%v", b, err)
	}
	got := r.miniTask(t, resp.TaskID)
	var texts []string
	texts = append(texts, got.Task.PendingHandoff)
	for _, it := range got.Timeline {
		texts = append(texts, it.Text)
	}
	all := strings.Join(texts, "\n")
	if strings.Contains(all, "(branch )") || strings.Contains(all, "()") {
		t.Fatalf("empty branch rendered for a detached HEAD:\n%s", all)
	}
}

// A non-ASCII task name still yields a readable, unique fork branch rather than "dxh/fork-".
func TestForkToPeer_NonASCIINameBranch(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "")
	src := sourceTask(t, r.laptop, "修复登录", repo, core.HarnessCodex, "", "", core.PermAuto, 2)
	var branches []string
	for i := 0; i < 2; i++ {
		resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID}, "", "")
		if err != nil {
			t.Fatalf("ForkToPeer #%d: %v", i, err)
		}
		branches = append(branches, resp.Branch)
	}
	for _, b := range branches {
		if strings.HasSuffix(b, "-") || strings.Contains(b, "--") {
			t.Errorf("unreadable fork branch %q", b)
		}
	}
	if branches[0] == branches[1] {
		t.Errorf("branches collide: %v", branches)
	}
}

// A new_dir fork that fails after `git init` must not leave a half-built folder behind,
// otherwise every retry to the same path fails with "not empty".
func TestPeerFork_NewDirFailureLeavesNoJunk(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "")
	snap, err := manager.SnapshotRepoState(context.Background(), repo, manager.SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(r.home, "code", "newdir-fork")
	bogus := filepath.Join(t.TempDir(), "bogus.bundle")
	if err := os.WriteFile(bogus, []byte("not a bundle"), 0o600); err != nil {
		t.Fatal(err)
	}
	fb := core.ForkBundle{
		Version: core.ForkBundleVersion, ForkID: "fk_newdir_bad", RepoName: "sample",
		RootCommit: snap.RootCommit, BaseCommit: snap.BaseCommit, BundleMode: "full",
		DestMode: "new_dir", DestPath: dest, Title: "nd", Harness: core.HarnessCodex,
	}
	if _, err := NewClient().SendFork(context.Background(), r.miniPeer, fb, bogus); err == nil {
		t.Fatal("expected failure for a corrupt bundle")
	}
	if entries, err := os.ReadDir(dest); err == nil && len(entries) > 0 {
		t.Fatalf("failed new_dir fork left %d entr(ies) in %s", len(entries), dest)
	}

	good, err := CreateForkBundle(context.Background(), snap, "fk_newdir_ok", false)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(good.Path)
	fb.ForkID, fb.BundleMode = "fk_newdir_ok", good.Mode
	if _, err := NewClient().SendFork(context.Background(), r.miniPeer, fb, good.Path); err != nil {
		t.Fatalf("retry to the same path failed: %v", err)
	}
}

// If the receiver materializes the worktree but cannot register the task, the worktree and
// its branch are removed instead of piling up in ~/.dxh/repos.
func TestDiscardMaterializedFork_RemovesWorktreeAndBranch(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "")
	snap, err := manager.SnapshotRepoState(context.Background(), repo, manager.SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bres, err := CreateForkBundle(context.Background(), snap, "fk_discard", false)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(bres.Path)
	fb := core.ForkBundle{ForkID: "fk_discard", RepoName: "sample", RootCommit: snap.RootCommit, BaseCommit: snap.BaseCommit, BundleMode: bres.Mode, Title: "discard me"}
	mat, err := MaterializeIsolatedFork(context.Background(), r.reposDir, fb, bres.Path)
	if err != nil {
		t.Fatal(err)
	}
	bare := filepath.Join(IsolatedMirrorDir(r.reposDir, "sample", snap.RootCommit), "bare.git")
	if _, err := manager.GitReadOnly(context.Background(), bare, "show-ref", "--verify", "refs/heads/"+mat.Branch); err != nil {
		t.Fatalf("precondition: branch missing: %v", err)
	}
	discardMaterializedFork("isolated", bare, mat)
	if _, err := os.Stat(mat.WorktreePath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("worktree still on disk: %v", err)
	}
	if _, err := manager.GitReadOnly(context.Background(), bare, "show-ref", "--verify", "refs/heads/"+mat.Branch); err == nil {
		t.Errorf("branch %s still exists", mat.Branch)
	}
	if out, _ := manager.GitReadOnly(context.Background(), bare, "worktree", "list", "--porcelain"); strings.Contains(out, mat.WorktreePath) {
		t.Errorf("worktree still registered:\n%s", out)
	}
}

// A native row without a recorded cwd forks the folder the user picked in the modal, not
// whatever directory dxh itself was started in.
func TestForkToPeer_NativeSessionWithoutCwdUsesRequestCwd(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "")
	gitT(t, repo, "commit", "--allow-empty", "-m", "picked repo marker")
	t.Chdir(initPeerTestRepo(t, ""))
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{
		SourceSession: &discover.Session{Harness: core.HarnessCodex, SessionID: "no-cwd", Title: "agy row"},
		Cwd:           repo,
	}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	if got := r.miniTask(t, resp.TaskID).Task.ForkedFrom.SourceCwd; got != repo {
		t.Fatalf("forked %q, want the requested %q", got, repo)
	}
}

// Folders a remote fork can't carry fail clearly and create nothing on the peer; other
// snapshot failures keep their own message instead of claiming "not a repository".
func TestForkToPeer_UnforkableSources(t *testing.T) {
	r := newRemoteForkRig(t)
	unborn := t.TempDir()
	gitT(t, unborn, "init", "-b", "main")
	shallow := filepath.Join(t.TempDir(), "shallow")
	src := initPeerTestRepo(t, "")
	gitT(t, src, "commit", "--allow-empty", "-m", "second")
	gitT(t, filepath.Dir(shallow), "clone", "-q", "--depth", "1", "file://"+src, shallow)

	for _, tc := range []struct{ dir, want, notWant string }{
		{t.TempDir(), "needs a git repository with at least one commit", ""},
		{unborn, "needs a git repository with at least one commit", ""},
		{shallow, "shallow", "needs a git repository"},
	} {
		_, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{Cwd: tc.dir}, "", "")
		if err == nil || !strings.Contains(err.Error(), tc.want) || (tc.notWant != "" && strings.Contains(err.Error(), tc.notWant)) {
			t.Errorf("%s: err = %v, want %q", tc.dir, err, tc.want)
		}
	}
	if n := len(r.mini.SortedSnapshots()); n != 0 {
		t.Fatalf("mini created %d task(s) for failed forks", n)
	}
}

// With a prompt the fork starts on the peer: the first turn carries the handoff (with the
// receiver's boundary) followed by the prompt, in the same subdirectory as the source.
func TestForkToPeer_PromptStartsInSameSubdir(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "")
	if err := os.MkdirAll(filepath.Join(repo, "pkg", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "api", "api.go"), []byte("package api\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, repo, "add", ".")
	gitT(t, repo, "commit", "-m", "api")
	src := sourceTask(t, r.laptop, "subdir", filepath.Join(repo, "pkg", "api"), core.HarnessCodex, "", "", core.PermAuto, 2)
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{
		SourceTaskID: src.ID, CarryContext: true, Prompt: "please continue with the api",
	}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	if !strings.HasSuffix(resp.Cwd, filepath.Join("pkg", "api")) {
		t.Errorf("fork cwd %q is not the source's pkg/api subdirectory", resp.Cwd)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(r.miniSeen()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	seen := r.miniSeen()
	if len(seen) != 1 {
		t.Fatalf("mini harness got %d prompts, want 1", len(seen))
	}
	if !strings.Contains(seen[0], "WORKSPACE BOUNDARY") || !strings.Contains(seen[0], "user turn A") || !strings.HasSuffix(strings.TrimSpace(seen[0]), "please continue with the api") {
		t.Fatalf("first prompt lacks handoff or prompt:\n%s", seen[0])
	}
}

// A receiver permission ceiling that lowers auto to ask is reported, not silent.
func TestForkToPeer_ReportsPermissionClamp(t *testing.T) {
	r := newRemoteForkRig(t)
	rec, err := r.miniStore.GetPeerByName("laptop")
	if err != nil {
		t.Fatal(err)
	}
	rec.MaxPermission = core.PermAsk
	if err := r.miniStore.UpdatePeer(*rec); err != nil {
		t.Fatal(err)
	}
	repo := initPeerTestRepo(t, "")
	src := sourceTask(t, r.laptop, "clamp", repo, core.HarnessCodex, "", "", core.PermAuto, 2)
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	if got := r.miniTask(t, resp.TaskID).Task.PermissionMode; got != core.PermAsk {
		t.Fatalf("permission = %s, want ask", got)
	}
	if notes := strings.Join(resp.Notes, "\n"); !strings.Contains(notes, "lowered from auto to ask") {
		t.Fatalf("clamp not reported: %q", notes)
	}
}

// A retried fork whose earlier attempt crashed mid-build (pending row with a worktree)
// removes that worktree and its branch before building again.
func TestPeerFork_PendingRetryDiscardsPartialWorktree(t *testing.T) {
	r := newRemoteForkRig(t)
	repo := initPeerTestRepo(t, "")
	snap, err := manager.SnapshotRepoState(context.Background(), repo, manager.SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bres, err := CreateForkBundle(context.Background(), snap, "fk_pending", false)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(bres.Path)
	fb := core.ForkBundle{
		Version: core.ForkBundleVersion, ForkID: "fk_pending", RepoName: "sample", RootCommit: snap.RootCommit,
		BaseCommit: snap.BaseCommit, BundleMode: bres.Mode, Title: "crashed attempt", Harness: core.HarnessCodex,
	}
	partial, err := MaterializeIsolatedFork(context.Background(), r.reposDir, fb, bres.Path)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := r.miniStore.GetPeerByName("laptop")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.miniStore.UpsertForkRequest(store.ForkRequestRecord{PeerID: rec.ID, ForkID: "fk_pending", Status: "pending", WorktreePath: partial.WorktreePath, Branch: partial.Branch}); err != nil {
		t.Fatal(err)
	}
	fb.Title = "retried attempt"
	resp, err := NewClient().SendFork(context.Background(), r.miniPeer, fb, bres.Path)
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if _, err := os.Stat(partial.WorktreePath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("partial worktree %s survived the retry (err=%v)", partial.WorktreePath, err)
	}
	bare := filepath.Join(IsolatedMirrorDir(r.reposDir, "sample", snap.RootCommit), "bare.git")
	if _, err := manager.GitReadOnly(context.Background(), bare, "show-ref", "--verify", "refs/heads/"+partial.Branch); err == nil {
		t.Errorf("partial branch %s survived the retry", partial.Branch)
	}
	if resp.Branch == partial.Branch || resp.TaskID == "" {
		t.Errorf("unexpected retry response %+v", resp)
	}
}

// A harness that can't start on the peer is reported back with the fork, rather than the
// fork answering "running" and the task erroring there a moment later.
func TestForkToPeer_ReportsHarnessLaunchFailure(t *testing.T) {
	r := newRemoteForkRig(t)
	r.mini.SetAdapterFactory(func(h core.Harness) (adapter.Adapter, error) {
		return nil, errors.New("codex: executable file not found in $PATH")
	})
	repo := initPeerTestRepo(t, "")
	src := sourceTask(t, r.laptop, "launch", repo, core.HarnessCodex, "", "", core.PermAuto, 2)
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, Prompt: "go"}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	if notes := strings.Join(resp.Notes, "\n"); !strings.Contains(notes, "executable file not found") {
		t.Fatalf("launch failure not reported: notes=%q state=%s", notes, resp.State)
	}
}

// --- Forking into the peer's own clone ---

// sharedOrigin is a bare "origin" that both machines cloned: laptop has pushed `behind`
// commits mini hasn't fetched (one carries a large incompressible blob), plus one unpushed
// commit and uncommitted work (a modified tracked file and a new untracked file).
type sharedOrigin struct {
	origin   string
	laptop   string
	mini     string
	pushed   string // origin's main tip = laptop's merge-base with origin/main
	head     string // laptop HEAD (unpushed commit)
	behind   int
	blobSize int
}

func realTempDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if real, err := filepath.EvalSymlinks(d); err == nil {
		d = real
	}
	return d
}

func writeFileT(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newSharedOrigin(t *testing.T) sharedOrigin {
	t.Helper()
	base := realTempDir(t)
	so := sharedOrigin{origin: filepath.Join(base, "origin.git"), behind: 3, blobSize: 256 << 10}
	gitT(t, base, "init", "--bare", "-b", "main", so.origin)

	gitT(t, base, "clone", "--quiet", so.origin, "laptop")
	so.laptop = filepath.Join(base, "laptop")
	gitT(t, so.laptop, "checkout", "-B", "main")
	writeFileT(t, filepath.Join(so.laptop, "main.go"), "package main\n")
	gitT(t, so.laptop, "add", ".")
	// Not initPeerTestRepo's commit: identical content and second would share its SHA.
	gitT(t, so.laptop, "commit", "-m", "shared origin root")
	gitT(t, so.laptop, "push", "--quiet", "-u", "origin", "main")

	gitT(t, base, "clone", "--quiet", so.origin, "mini")
	so.mini = filepath.Join(base, "mini")

	// History mini lacks: pushed from the laptop after mini cloned.
	blob := make([]byte, so.blobSize)
	if _, err := rand.Read(blob); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(so.laptop, "assets.bin"), blob, 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, so.laptop, "add", "assets.bin")
	gitT(t, so.laptop, "commit", "-m", "pushed 1: large asset")
	for i := 2; i <= so.behind; i++ {
		writeFileT(t, filepath.Join(so.laptop, fmt.Sprintf("pushed%d.txt", i)), fmt.Sprintf("pushed %d\n", i))
		gitT(t, so.laptop, "add", ".")
		gitT(t, so.laptop, "commit", "-m", fmt.Sprintf("pushed %d", i))
	}
	gitT(t, so.laptop, "push", "--quiet", "origin", "main")
	so.pushed = gitT(t, so.laptop, "rev-parse", "HEAD")

	// Unpushed commit + work in progress.
	writeFileT(t, filepath.Join(so.laptop, "unpushed.txt"), "local only\n")
	gitT(t, so.laptop, "add", "unpushed.txt")
	gitT(t, so.laptop, "commit", "-m", "unpushed")
	so.head = gitT(t, so.laptop, "rev-parse", "HEAD")
	writeFileT(t, filepath.Join(so.laptop, "main.go"), "package main\n// laptop wip\n")
	writeFileT(t, filepath.Join(so.laptop, "notes.txt"), "untracked wip\n")
	return so
}

// registerMiniRepo records dir as a folder mini has used, updatedAt deciding recency.
func (r *rfRig) registerMiniRepo(t *testing.T, id, dir string, updatedAt time.Time) {
	t.Helper()
	if err := r.miniStore.CreateTask(core.Task{
		ID: id, Name: id, Cwd: dir, ActiveHarness: core.HarnessAgy,
		CreatedAt: updatedAt, UpdatedAt: updatedAt,
	}); err != nil {
		t.Fatal(err)
	}
}

// checkoutState is everything a fork must leave alone in the peer's main checkout.
type checkoutState struct {
	head, symref, index, status string
	refs                        string
	files                       map[string]string
}

func captureCheckout(t *testing.T, dir string) checkoutState {
	t.Helper()
	// Hash the index before any git command could refresh it.
	idx, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(idx)
	st := checkoutState{
		index:  hex.EncodeToString(sum[:]),
		head:   gitT(t, dir, "rev-parse", "HEAD"),
		symref: gitT(t, dir, "symbolic-ref", "-q", "HEAD"),
		status: gitT(t, dir, "--no-optional-locks", "status", "--porcelain=v1", "--untracked-files=all"),
		files:  map[string]string{},
	}
	var refs []string
	for _, ln := range strings.Split(gitT(t, dir, "for-each-ref", "--format=%(refname) %(objectname)", "refs/heads", "refs/tags"), "\n") {
		if ln != "" && !strings.HasPrefix(ln, "refs/heads/dxh/fork-") {
			refs = append(refs, ln)
		}
	}
	st.refs = strings.Join(refs, "\n")
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() && (rel == ".git" || rel == ".dxh") {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			b, _ := os.ReadFile(p)
			st.files[rel] = string(b)
		}
		return nil
	})
	return st
}

func assertCheckoutUntouched(t *testing.T, dir string, before checkoutState) {
	t.Helper()
	after := captureCheckout(t, dir)
	if after.index != before.index {
		t.Errorf("peer's index changed")
	}
	if after.head != before.head || after.symref != before.symref {
		t.Errorf("peer's HEAD moved: %s %s -> %s %s", before.symref, before.head, after.symref, after.head)
	}
	if after.status != before.status {
		t.Errorf("peer's status changed:\n%s\n->\n%s", before.status, after.status)
	}
	if after.refs != before.refs {
		t.Errorf("peer's branches/tags changed:\n%s\n->\n%s", before.refs, after.refs)
	}
	if len(after.files) != len(before.files) {
		t.Errorf("peer's working tree file set changed: %d -> %d files", len(before.files), len(after.files))
	}
	for f, c := range before.files {
		if after.files[f] != c {
			t.Errorf("peer's working tree file %s changed", f)
		}
	}
}

// bundlePrereqs reads the prerequisite commits ("-<sha>" lines) from a bundle's header.
func bundlePrereqs(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		ln := sc.Text()
		if ln == "" {
			break
		}
		if strings.HasPrefix(ln, "-") {
			out = append(out, strings.Fields(ln[1:])[0])
		}
	}
	return out
}

type seenBundle struct {
	res     BundleResult
	prereqs []string
}

func captureBundles(t *testing.T) *[]seenBundle {
	t.Helper()
	var seen []seenBundle
	bundleCreatedHook = func(b BundleResult) {
		sb := seenBundle{res: b}
		if b.Path != "" {
			sb.prereqs = bundlePrereqs(t, b.Path)
		}
		seen = append(seen, sb)
	}
	t.Cleanup(func() { bundleCreatedHook = nil })
	return &seen
}

func hasNote(notes []string, sub string) bool {
	for _, n := range notes {
		if strings.Contains(n, sub) {
			return true
		}
	}
	return false
}

// assertForkWorktree checks the fork landed at laptop's HEAD with its uncommitted work.
func assertForkWorktree(t *testing.T, resp ForkResponse, so sharedOrigin) {
	t.Helper()
	wt := resp.WorktreePath
	if got := gitT(t, wt, "rev-parse", "HEAD"); got != so.head {
		t.Errorf("fork HEAD = %s, want laptop HEAD %s", got, so.head)
	}
	if got := gitT(t, wt, "rev-parse", "--abbrev-ref", "HEAD"); got != resp.Branch || !strings.HasPrefix(got, "dxh/fork-") {
		t.Errorf("fork branch = %q (response %q)", got, resp.Branch)
	}
	if b, _ := os.ReadFile(filepath.Join(wt, "main.go")); string(b) != "package main\n// laptop wip\n" {
		t.Errorf("dirty main.go not carried: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(wt, "unpushed.txt")); string(b) != "local only\n" {
		t.Errorf("unpushed commit's file missing: %q", b)
	}
	st := gitT(t, wt, "--no-optional-locks", "status", "--porcelain=v1")
	if !regexp.MustCompile(`(?m)^ ?M main\.go$`).MatchString(st) || !strings.Contains(st, "?? notes.txt") || strings.Contains(st, "unpushed.txt") {
		t.Errorf("fork should hold the work in progress uncommitted, status:\n%s", st)
	}
}

// The peer's clone is behind origin: it fetches, and only the unpushed commit and the
// work in progress travel in the bundle.
func TestForkToPeer_BehindOriginFetchesAndSendsOnlyUnpushed(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	r.registerMiniRepo(t, "t_mini_clone", so.mini, time.Now())
	src := sourceTask(t, r.laptop, "speed up the relay", so.laptop, core.HarnessCodex, "", "", core.PermAsk, 2)
	bundles := captureBundles(t)

	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, CarryContext: true}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	wtContainer := manager.WorktreeContainerDir(filepath.Join(r.home, ".dxh", "worktrees"), "laptop", manager.FirstRootCommit(context.Background(), so.laptop))
	if !strings.HasPrefix(resp.WorktreePath, wtContainer+string(filepath.Separator)) || resp.Isolated {
		t.Fatalf("fork landed at %q (isolated=%v), want under %s", resp.WorktreePath, resp.Isolated, wtContainer)
	}
	if got := manager.ReadWorktreeCommonDir(resp.WorktreePath); got != filepath.Join(so.mini, ".git") {
		t.Fatalf("worktree common dir = %q, want attached to %s/.git", got, so.mini)
	}
	// The host tells the viewing computer which project the worktree is of, so the catalog there
	// can list the fork with it.
	rows, err := NewClient().CatalogSessions(context.Background(), r.miniPeer)
	if err != nil {
		t.Fatalf("CatalogSessions: %v", err)
	}
	listed := false
	for _, row := range rows {
		if row.TaskID == resp.TaskID {
			listed = true
			if row.Cwd != resp.WorktreePath || row.Project != so.mini {
				t.Errorf("fork listed in %q of project %q, want %q of %q", row.Cwd, row.Project, resp.WorktreePath, so.mini)
			}
		} else if row.Cwd == so.mini && row.Project != "" {
			t.Errorf("a session in the checkout itself needs no project, got %q", row.Project)
		}
	}
	if !listed {
		t.Fatalf("the fork is missing from the host's sessions: %+v", rows)
	}
	if _, err := os.Stat(filepath.Join(so.mini, ".dxh")); !os.IsNotExist(err) {
		t.Fatalf("expected nothing created inside peer checkout %s/.dxh", so.mini)
	}
	if want := fmt.Sprintf("mini fetched %d commits from origin", so.behind); !hasNote(resp.Notes, want) {
		t.Errorf("notes %q lack %q", resp.Notes, want)
	}
	if got := gitT(t, so.mini, "rev-parse", "refs/remotes/origin/main"); got != so.pushed {
		t.Errorf("mini's origin/main = %s, want fetched %s", got, so.pushed)
	}

	if len(*bundles) != 1 {
		t.Fatalf("want one bundle, got %d", len(*bundles))
	}
	b := (*bundles)[0]
	if b.res.Mode != "incremental" || len(b.prereqs) != 1 || b.prereqs[0] != so.pushed {
		t.Errorf("bundle mode=%s prerequisites=%v, want incremental on the pushed tip %s", b.res.Mode, b.prereqs, so.pushed)
	}
	if b.res.SizeBytes >= int64(so.blobSize/4) {
		t.Errorf("bundle is %d bytes: it carried pushed history (the %d-byte asset)", b.res.SizeBytes, so.blobSize)
	}
	assertForkWorktree(t, resp, so)
	if h := r.miniTask(t, resp.TaskID).Task.PendingHandoff; !strings.Contains(h, "install them before building or testing") && !strings.Contains(h, "Install them before building or testing") {
		t.Errorf("handoff lacks the dependency line:\n%s", h)
	}
}

// With a matching clone the fork defaults into it; among several, the one whose origin
// URL matches wins over a more recent root-commit-only match, the most recently used
// origin match wins, and a repo with another root commit never matches.
func TestForkToPeer_DefaultsToPeerClone(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	gitT(t, so.mini, "fetch", "--quiet", "origin") // up to date: no fetch needed
	base := filepath.Dir(so.mini)
	gitT(t, base, "clone", "--quiet", so.origin, "mini-old")
	gitT(t, base, "clone", "--quiet", so.origin, "mini-fork-of-other-origin")
	rootOnly := filepath.Join(base, "mini-fork-of-other-origin")
	gitT(t, rootOnly, "remote", "set-url", "origin", "https://example.invalid/someone-else/fork.git")
	impostor := initPeerTestRepo(t, so.origin) // same origin URL, different root commit

	now := time.Now()
	r.registerMiniRepo(t, "t_old", filepath.Join(base, "mini-old"), now.Add(-3*time.Hour))
	r.registerMiniRepo(t, "t_main", so.mini, now.Add(-2*time.Hour))
	r.registerMiniRepo(t, "t_rootonly", rootOnly, now.Add(-1*time.Hour))
	r.registerMiniRepo(t, "t_impostor", impostor, now)

	res, err := NewClient().ResolveRepo(context.Background(), r.miniPeer, ResolveRepoRequest{
		RepoName: "laptop", OriginURL: manager.NormalizeOriginURL(so.origin),
		RootCommit: manager.FirstRootCommit(context.Background(), so.laptop), BaseCommit: so.head,
	})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, m := range res.Matches {
		order = append(order, filepath.Base(m.Path)+"/"+m.MatchBy)
	}
	if got, want := strings.Join(order, ","), "mini/origin,mini-old/origin,mini-fork-of-other-origin/root_commit"; got != want {
		t.Fatalf("matches = %s, want %s", got, want)
	}

	before := captureCheckout(t, so.mini)
	src := sourceTask(t, r.laptop, "try the cache", so.laptop, core.HarnessAgy, "", "", core.PermAsk, 2)
	bundles := captureBundles(t)
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, CarryContext: true}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	wtContainer := manager.WorktreeContainerDir(filepath.Join(r.home, ".dxh", "worktrees"), "laptop", manager.FirstRootCommit(context.Background(), so.laptop))
	if want := filepath.Join(wtContainer, "try-the-cache"); resp.WorktreePath != want || resp.Branch != "dxh/fork-try-the-cache" || resp.Isolated {
		t.Fatalf("fork at %q branch %q isolated=%v, want %s", resp.WorktreePath, resp.Branch, resp.Isolated, want)
	}
	if got := manager.ReadWorktreeCommonDir(resp.WorktreePath); got != filepath.Join(so.mini, ".git") {
		t.Fatalf("worktree common dir = %q, want attached to %s/.git", got, so.mini)
	}
	if hasNote(resp.Notes, "fetched") {
		t.Errorf("an up-to-date clone shouldn't fetch: %q", resp.Notes)
	}
	if b := (*bundles)[0]; b.res.Mode != "incremental" || len(b.prereqs) != 1 || b.prereqs[0] != so.pushed {
		t.Errorf("bundle mode=%s prereqs=%v, want incremental on %s", b.res.Mode, b.prereqs, so.pushed)
	}
	assertForkWorktree(t, resp, so)
	assertCheckoutUntouched(t, so.mini, before)
	if entries, _ := os.ReadDir(r.reposDir); len(entries) != 0 {
		t.Errorf("isolated mirror created although mini has the repo: %v", entries)
	}
}

// No matching repo on the peer: the isolated mirror, as before.
func TestForkToPeer_NoMatchUsesIsolatedMirror(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	r.registerMiniRepo(t, "t_other", initPeerTestRepo(t, "https://example.invalid/other.git"), time.Now())
	src := sourceTask(t, r.laptop, "isolated please", so.laptop, core.HarnessAgy, "", "", core.PermAsk, 2)
	bundles := captureBundles(t)

	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, CarryContext: true}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	root := manager.FirstRootCommit(context.Background(), so.laptop)
	mirror := IsolatedMirrorDir(r.reposDir, "laptop", root)
	wtContainer := manager.WorktreeContainerDir(filepath.Join(r.home, ".dxh", "worktrees"), "laptop", root)
	bare := filepath.Join(mirror, "bare.git")
	if realBare, err := filepath.EvalSymlinks(bare); err == nil {
		bare = realBare
	}
	if !resp.Isolated || !strings.HasPrefix(resp.WorktreePath, wtContainer+string(filepath.Separator)) {
		t.Fatalf("fork at %q isolated=%v, want under %s", resp.WorktreePath, resp.Isolated, wtContainer)
	}
	if got := manager.ReadWorktreeCommonDir(resp.WorktreePath); got != bare {
		if realGot, err := filepath.EvalSymlinks(got); err != nil || realGot != bare {
			t.Fatalf("isolated worktree common dir = %q, want bare mirror %q", got, bare)
		}
	}
	if b := (*bundles)[0]; b.res.Mode != "full" || len(b.prereqs) != 0 {
		t.Errorf("bundle mode=%s prereqs=%v, want full", b.res.Mode, b.prereqs)
	}
	assertForkWorktree(t, resp, so)

	// An explicit isolated destination stays isolated even when the peer has a clone.
	r.registerMiniRepo(t, "t_clone", so.mini, time.Now())
	resp2, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, CarryContext: true}, "isolated", "")
	if err != nil {
		t.Fatalf("ForkToPeer(isolated): %v", err)
	}
	if !resp2.Isolated || !strings.HasPrefix(resp2.WorktreePath, wtContainer+string(filepath.Separator)) {
		t.Errorf("explicit isolated fork landed at %q (isolated=%v), want under %s", resp2.WorktreePath, resp2.Isolated, wtContainer)
	}
	if got := manager.ReadWorktreeCommonDir(resp2.WorktreePath); got != bare {
		if realGot, err := filepath.EvalSymlinks(got); err != nil || realGot != bare {
			t.Errorf("explicit isolated worktree common dir = %q, want bare mirror %q", got, bare)
		}
	}
}

// The peer's remote is unreachable: the fork falls back to a self-contained bundle,
// still succeeds and says why.
func TestForkToPeer_FetchFailureFallsBackToFullBundle(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	if err := os.Rename(so.origin, so.origin+".gone"); err != nil {
		t.Fatal(err)
	}
	r.registerMiniRepo(t, "t_mini_clone", so.mini, time.Now())
	before := captureCheckout(t, so.mini)
	src := sourceTask(t, r.laptop, "offline origin", so.laptop, core.HarnessAgy, "", "", core.PermAsk, 2)
	bundles := captureBundles(t)

	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, CarryContext: true}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	// git's specific reason, not its generic trailing access hint.
	if !hasNote(resp.Notes, "mini couldn't fetch from origin (") || !hasNote(resp.Notes, "does not appear to be a git repository); sent the full history.") {
		t.Errorf("notes %q don't explain the failed fetch", resp.Notes)
	}
	if b := (*bundles)[0]; b.res.Mode != "full" || len(b.prereqs) != 0 {
		t.Errorf("bundle mode=%s prereqs=%v, want full", b.res.Mode, b.prereqs)
	}
	wtContainer := manager.WorktreeContainerDir(filepath.Join(r.home, ".dxh", "worktrees"), "laptop", manager.FirstRootCommit(context.Background(), so.laptop))
	if !strings.HasPrefix(resp.WorktreePath, wtContainer+string(filepath.Separator)) || resp.Isolated {
		t.Errorf("fork at %q (isolated=%v), want under %s", resp.WorktreePath, resp.Isolated, wtContainer)
	}
	if got := manager.ReadWorktreeCommonDir(resp.WorktreePath); got != filepath.Join(so.mini, ".git") {
		t.Errorf("worktree common dir = %q, want attached to %s/.git", got, so.mini)
	}
	assertForkWorktree(t, resp, so)
	assertCheckoutUntouched(t, so.mini, before)
}

// The peer's main checkout is mid-work on its own branch with staged, unstaged and
// untracked changes; a fork that fetches into it and adds a worktree leaves all of it alone.
func TestForkToPeer_PeerMainCheckoutUntouched(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	gitT(t, so.mini, "checkout", "--quiet", "-b", "mini-work")
	writeFileT(t, filepath.Join(so.mini, "mini.txt"), "committed on mini\n")
	gitT(t, so.mini, "add", "mini.txt")
	gitT(t, so.mini, "commit", "--quiet", "-m", "mini's own work")
	writeFileT(t, filepath.Join(so.mini, "staged.txt"), "staged\n")
	gitT(t, so.mini, "add", "staged.txt")
	writeFileT(t, filepath.Join(so.mini, "main.go"), "package main\n// mini unstaged edit\n")
	writeFileT(t, filepath.Join(so.mini, "scratch", "untracked.txt"), "untracked\n")
	gitT(t, so.mini, "tag", "mini-tag")
	// A user's prune settings must not let the catch-up fetch delete local-only tags.
	gitT(t, so.mini, "config", "fetch.prune", "true")
	gitT(t, so.mini, "config", "fetch.pruneTags", "true")
	r.registerMiniRepo(t, "t_mini_clone", so.mini, time.Now())
	originMainBefore := gitT(t, so.mini, "rev-parse", "refs/remotes/origin/main")

	before := captureCheckout(t, so.mini)
	src := sourceTask(t, r.laptop, "hands off", so.laptop, core.HarnessAgy, "", "", core.PermAsk, 2)
	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, CarryContext: true}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	if !hasNote(resp.Notes, "mini fetched") {
		t.Fatalf("expected a fetch (notes %q)", resp.Notes)
	}
	assertCheckoutUntouched(t, so.mini, before)
	if got := gitT(t, so.mini, "rev-parse", "refs/remotes/origin/main"); got == originMainBefore || got != so.pushed {
		t.Errorf("origin/main %s -> %s, want the fetched %s", originMainBefore, got, so.pushed)
	}
	assertForkWorktree(t, resp, so)
}

// A remote-tracking-only refspec is required: a mirror-style one would move local branches.
func TestEnsureForkCommits_RefusesRefspecOutsideRemotes(t *testing.T) {
	t.Setenv("HOME", realTempDir(t))
	so := newSharedOrigin(t)
	gitT(t, so.mini, "config", "--replace-all", "remote.origin.fetch", "+refs/heads/*:refs/heads/*")
	rep, _ := ensureForkCommits(context.Background(), so.mini, so.origin, []string{so.head, so.pushed}, nil)
	if rep.Attempted || !strings.Contains(rep.Error, "outside refs/remotes/") || len(rep.Have) != 0 {
		t.Errorf("report = %+v, want a refused fetch", rep)
	}
	if got := gitT(t, so.mini, "rev-parse", "refs/heads/main"); got == so.pushed {
		t.Error("local main was moved by the fetch")
	}
}

// A clean, fully pushed source and a peer clone behind origin: the peer fetches and nothing
// needs to travel at all.
func TestForkToPeer_CleanPushedSourceSendsNoBundle(t *testing.T) {
	r := newRemoteForkRig(t)
	so := newSharedOrigin(t)
	gitT(t, so.laptop, "stash", "--include-untracked", "--quiet")
	gitT(t, so.laptop, "push", "--quiet", "origin", "main")
	r.registerMiniRepo(t, "t_mini_clone", so.mini, time.Now())
	src := sourceTask(t, r.laptop, "clean and pushed", so.laptop, core.HarnessAgy, "", "", core.PermAsk, 2)
	bundles := captureBundles(t)

	resp, err := ForkToPeer(context.Background(), r.laptop, r.miniPeer, manager.ForkRequest{SourceTaskID: src.ID, CarryContext: true}, "", "")
	if err != nil {
		t.Fatalf("ForkToPeer: %v", err)
	}
	if want := fmt.Sprintf("mini fetched %d commits from origin", so.behind+1); !hasNote(resp.Notes, want) {
		t.Errorf("notes %q lack %q", resp.Notes, want)
	}
	if b := (*bundles)[0]; b.res.Mode != "none" || b.res.Path != "" {
		t.Errorf("bundle mode=%s path=%q, want none", b.res.Mode, b.res.Path)
	}
	if got := gitT(t, resp.WorktreePath, "rev-parse", "HEAD"); got != so.head {
		t.Errorf("fork HEAD = %s, want %s", got, so.head)
	}
	if st := gitT(t, resp.WorktreePath, "--no-optional-locks", "status", "--porcelain"); st != "" {
		t.Errorf("clean fork has changes:\n%s", st)
	}
}

func TestScrubGitError(t *testing.T) {
	for _, c := range []struct{ stderr, want string }{
		{"remote: nope\nfatal: unable to access 'https://user:ghp_secret@github.com/a/b.git/': 403\n", "unable to access 'https://github.com/a/b.git/': 403"},
		{"ssh: Could not resolve hostname gh.example: nodename nor servname provided\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.\n", "ssh: Could not resolve hostname gh.example: nodename nor servname provided"},
		{"git@github.com: Permission denied (publickey).\nfatal: Could not read from remote repository.\n\nPlease make sure you have the correct access rights\nand the repository exists.\n", "Could not read from remote repository."},
	} {
		if got := scrubGitError(c.stderr, nil); got != c.want {
			t.Errorf("scrubGitError(%q) = %q, want %q", c.stderr, got, c.want)
		}
	}
}
