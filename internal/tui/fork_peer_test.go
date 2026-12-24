package tui

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/store"
)

func TestRemoteForkCatalogTabRouting(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home dir")
	}
	remoteWT := filepath.Join(home, ".dxh", "repos", "dxh-deadbeef", "worktrees", "fork-commute")
	localRepo := filepath.Join(home, "code", "dxh")
	localWT := filepath.Join(localRepo, ".dxh", "worktrees", "fork-local-try")

	// Path-based routing must send isolated remote forks (both managed & native-only!) to catalogTabRemoteForks.
	if got := projectRootForTab(remoteWT); got != catalogTabRemoteForks {
		t.Fatalf("projectRootForTab(%q) = %q, want %q", remoteWT, got, catalogTabRemoteForks)
	}
	// Local worktrees must still roll up to their local project root.
	if got := projectRootForTab(localWT); got != localRepo {
		t.Fatalf("projectRootForTab(%q) = %q, want %q", localWT, got, localRepo)
	}

	now := time.Now()
	entries := []catalogEntry{
		{
			SessionKey: "task:t_local",
			Harness:    core.HarnessAgy,
			Title:      "local work",
			Cwd:        localRepo,
			Status:     core.StateIdle,
			UpdatedAt:  now,
			TaskID:     "t_local",
		},
		{
			SessionKey: "claude:native_remote_1", // native-only discovered session with NO ForkedFrom!
			Harness:    core.HarnessClaude,
			Title:      "commute fork",
			Cwd:        remoteWT,
			Status:     core.StateRunning,
			Working:    true,
			UpdatedAt:  now,
		},
	}

	tabs := buildFolderTabs(entries, nil, nil)
	var sawAll, sawLocal, sawRemote bool
	for _, tab := range tabs {
		switch tab.Cwd {
		case "":
			sawAll = true
			if tab.Count != 2 || tab.Working != 1 {
				t.Fatalf("All tab counts wrong: %+v", tab)
			}
		case localRepo:
			sawLocal = true
			if tab.Count != 1 {
				t.Fatalf("local tab should not include remote fork: %+v", tab)
			}
		case catalogTabRemoteForks:
			sawRemote = true
			if tab.Label != "⑂ Remote" || tab.Count != 1 || tab.Working != 1 {
				t.Fatalf("Remote tab wrong: %+v", tab)
			}
		default:
			t.Fatalf("unexpected stray tab created for remote worktree: %+v", tab)
		}
	}
	if !sawAll || !sawLocal || !sawRemote {
		t.Fatalf("missing expected tabs (all=%v local=%v remote=%v): %+v", sawAll, sawLocal, sawRemote, tabs)
	}
}

func TestParseForkArgs(t *testing.T) {
	p1 := parseForkArgs("@mini --harness codex --auto --no-context finish the refactor")
	if p1.Err != "" || p1.Peer != "mini" || p1.Harness != core.HarnessCodex || p1.PermMode != core.PermAuto || !p1.NoContext || p1.Prompt != "finish the refactor" {
		t.Fatalf("unexpected parse result: %+v", p1)
	}

	p2 := parseForkArgs("pull @mini t_abc123")
	if p2.Err != "" || !p2.IsPull || p2.Peer != "mini" || p2.PullTaskID != "t_abc123" {
		t.Fatalf("unexpected pull parse: %+v", p2)
	}

	p3 := parseForkArgs("gc --force")
	if p3.Err != "" || !p3.IsGC || !p3.ForceGC {
		t.Fatalf("unexpected gc parse: %+v", p3)
	}

	p4 := parseForkArgs("@mini --existing ~/code/dxh continue tests")
	if p4.Err != "" || p4.DestMode != "existing" || p4.DestPath != "~/code/dxh" || p4.Prompt != "continue tests" {
		t.Fatalf("unexpected existing dest parse: %+v", p4)
	}

	if p := parseForkArgs("@mini try it"); p.DestMode != "" {
		t.Fatalf("/fork @peer should leave the destination to the default, got %+v", p)
	}
	if p := parseForkArgs("@mini --isolated try it"); p.Err != "" || p.DestMode != "isolated" || p.Prompt != "try it" {
		t.Fatalf("unexpected isolated dest parse: %+v", p)
	}

	// A harness name as the first word picks the harness, wherever the flags are.
	for in, prompt := range map[string]string{
		"codex": "", "codex fix the tests": "fix the tests", "codex --shared fix it": "fix it",
		"--shared codex fix it": "fix it", "@mini codex fix it": "fix it", "codex claude's bug": "claude's bug",
		"codex claude broke this": "claude broke this", "codex -- --shared is broken": "--shared is broken",
	} {
		if p := parseForkArgs(in); p.Err != "" || p.Harness != core.HarnessCodex || p.Prompt != prompt || p.SharedDir != (strings.Contains(in, "--shared") && !strings.Contains(in, "-- ")) {
			t.Fatalf("/fork %s: %+v", in, p)
		}
	}
	for _, in := range []string{"fix codex", "-- codex is broken"} {
		if p := parseForkArgs(in); p.Harness != "" || !strings.Contains(p.Prompt, "codex") {
			t.Fatalf("/fork %s: %+v", in, p)
		}
	}
	if p := parseForkArgs("-w codex fix tests"); p.Err != "" || p.WorktreeMode != "worktree" || p.Harness != core.HarnessCodex || p.Prompt != "fix tests" {
		t.Fatalf("/fork -w codex: %+v", p)
	}
	if p := parseForkArgs("--worktree --shared codex"); p.Err == "" {
		t.Fatalf("expected error combining --worktree and --shared, got %+v", p)
	}
	if p := parseForkArgs("codex fix it"); p.WorktreeMode != "" {
		t.Fatalf("expected smart default WorktreeMode==\"\", got %+v", p)
	}
}

func TestPeerCommandRequiresConfirmedLock(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	listening := func(m *Model) bool { return m.mgr.PeerListener().Running }

	// Without confirmed exclusive lock, /peer share must refuse to open a listener.
	noLock := newTestModelWith(mgr, host.WrapOptions{})
	_, _ = noLock.handlePeerCommand("share")
	if listening(noLock) {
		t.Fatalf("expected peer listener refused without confirmed exclusive lock")
	}

	// With confirmed exclusive lock, /peer share starts dedicated listener & persists auto-start.
	m := newTestModel(mgr)
	_, _ = m.handlePeerCommand("share")
	if !listening(m) {
		t.Fatalf("expected peer listener started when exclusive lock is confirmed")
	}
	testLocal(m).StopNetwork()

	// The next owner with confirmed lock auto-resumes the listener; an unconfirmed one does NOT.
	m2NoLock := newTestModelWith(mgr, host.WrapOptions{})
	testLocal(m2NoLock).Autostart()
	if listening(m2NoLock) {
		t.Fatalf("expected unconfirmed lock NOT to auto-start peer listener")
	}
	m2 := newTestModel(mgr)
	testLocal(m2).Autostart()
	if !listening(m2) {
		t.Fatalf("expected confirmed lock to auto-resume sticky peer listener")
	}
	_, _ = m2.handlePeerCommand("listen off")
	if listening(m2) {
		t.Fatalf("expected /peer listen off to stop listener")
	}
	testLocal(m2).StopNetwork()

	// After listen off, the next owner must NOT auto-start.
	m3 := newTestModel(mgr)
	defer testLocal(m3).StopNetwork()
	testLocal(m3).Autostart()
	if listening(m3) {
		t.Fatalf("expected peer listener NOT to auto-start after /peer listen off")
	}
}

func TestSlashArgDropdown_PeerAutocomplete(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreatePeer(store.PeerRecord{
		ID:            "p_1",
		Name:          "dexians-mac-mini",
		URL:           "http://100.84.26.86:58805",
		OutboundToken: "tok",
	}); err != nil {
		t.Fatal(err)
	}
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	defer m.Close()

	// 1. "/fork " puts registered @peer right at the top of suggestions.
	active, _, _, opts := m.slashArgDropdown("/fork ")
	if !active || len(opts) == 0 || opts[0].Value != "@dexians-mac-mini" {
		t.Fatalf("expected @dexians-mac-mini first in /fork autocomplete, got active=%v opts=%+v", active, opts)
	}

	// 2. "/fork @mini" filters directly to @dexians-mac-mini.
	active, _, _, opts = m.slashArgDropdown("/fork @mini")
	if !active || len(opts) != 1 || opts[0].Value != "@dexians-mac-mini" {
		t.Fatalf("expected filtered @dexians-mac-mini, got active=%v opts=%+v", active, opts)
	}

	// 2b. Plain non-@ word ("/fork mini") must NOT hijack into @dexians-mac-mini!
	_, _, _, opts = m.slashArgDropdown("/fork mini")
	for _, o := range opts {
		if strings.HasPrefix(o.Value, "@") {
			t.Fatalf("plain prompt word must not suggest @peer, got %+v", opts)
		}
	}

	// 2c. Legacy /parallel stays recognized as a built-in command.
	if !isBuiltinSlashCommand("parallel") || !isBuiltinSlashCommand("fork") || !isBuiltinSlashCommand("peer") {
		t.Fatalf("expected parallel, fork, and peer recognized as built-in commands")
	}

	// 3. "/fork pull " autocompletes "pull @dexians-mac-mini".
	active, _, _, opts = m.slashArgDropdown("/fork pull ")
	if !active || len(opts) != 1 || opts[0].Value != "pull @dexians-mac-mini" {
		t.Fatalf("expected pull @dexians-mac-mini, got active=%v opts=%+v", active, opts)
	}

	// 4. "/peer ping " autocompletes "ping dexians-mac-mini".
	active, _, _, opts = m.slashArgDropdown("/peer ping ")
	if !active || len(opts) != 1 || opts[0].Value != "ping dexians-mac-mini" {
		t.Fatalf("expected ping dexians-mac-mini, got active=%v opts=%+v", active, opts)
	}
}

func TestPeerViewSwapAndCtrlCReturn(t *testing.T) {
	// Start a real in-process remote peer ("mini") with one session.
	remoteDir := t.TempDir()
	remoteSt, err := store.Open(filepath.Join(remoteDir, "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer remoteSt.Close()
	remoteMgr, err := manager.New(remoteSt, "")
	if err != nil {
		t.Fatal(err)
	}
	const remoteTitle = "mini-work with a longer session title"
	remoteTask, err := remoteMgr.CreateTask(remoteTitle, core.HarnessClaude, remoteDir)
	if err != nil {
		t.Fatal(err)
	}
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewGray(image.Rect(0, 0, 20, 10))); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 64)
	attachment := core.Artifact{Name: "mockup.png", MIME: "image/png", Data: imageData.Bytes()}
	if err := remoteSt.SaveArtifact(remoteTask.ID, id, attachment); err != nil {
		t.Fatal(err)
	}
	remoteMgr.AddSystemNote(remoteTask.ID, "[Mockup]("+core.ArtifactLink(id, attachment.Name)+")")
	remoteHost := host.Wrap(remoteMgr, host.WrapOptions{})
	defer remoteHost.Close()
	remoteSrv, err := peer.StartServer(peer.ServerConfig{
		Store:        remoteSt,
		Manager:      remoteMgr,
		ListenAddr:   "127.0.0.1:0",
		ReposBaseDir: filepath.Join(remoteDir, "repos"),
		PeerName:     "mini",
		OnWindow:     remoteHost.ServePeerWindow,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer remoteSrv.Close()

	// Pair local laptop store with mini.
	rawURI, _, err := remoteSrv.MintInvite(5 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := peer.ParseInviteURI(rawURI)
	inv.URL = "http://" + remoteSrv.Addr()
	pairResp, err := peer.NewClient().Pair(context.Background(), inv, peer.PairRequest{CallerName: "laptop"})
	if err != nil {
		t.Fatal(err)
	}

	localSt, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer localSt.Close()
	if err := localSt.CreatePeer(store.PeerRecord{
		ID:            "p_mini",
		Name:          "mini",
		URL:           inv.URL,
		OutboundToken: pairResp.IssuedToken,
	}); err != nil {
		t.Fatal(err)
	}
	localMgr, err := manager.New(localSt, "")
	if err != nil {
		t.Fatal(err)
	}
	localTask, err := localMgr.CreateTask("laptop-work", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	m := newTestModel(localMgr)
	defer m.Close()
	m.width = 120
	m.height = 30
	m.mode = modeChat
	m.activeTaskID = localTask.ID
	m.inputRunes = []rune("half typed draft")
	m.inputPos = len(m.inputRunes)

	// Enter /peer view mini.
	_, connCmd := m.handlePeerCommand("view mini")
	if connCmd == nil || m.hostConnecting != "mini" {
		t.Fatalf("expected connecting to mini, got hostConnecting=%q cmd=%v", m.hostConnecting, connCmd != nil)
	}
	m.Update(connCmd())

	if !m.onRemoteHost() || m.mode != modeChat || m.activeTaskID != remoteTask.ID {
		t.Fatalf("expected attached to mini chat (%s), got onRemote=%v mode=%v active=%q toast=%q", remoteTask.ID, m.onRemoteHost(), m.mode, m.activeTaskID, m.toast)
	}
	view := stripANSI(m.View())
	header, _, _ := strings.Cut(view, "\n")
	if !strings.Contains(header, strings.TrimSpace(stripANSI(renderBrandTitle()))) || !strings.Contains(header, "@mini") ||
		strings.Contains(header, "LIVE") || strings.Contains(header, "sessions)") {
		t.Fatalf("expected the standard chat header with the host name:\n%s", view)
	}

	m.Update(tea.KeyMsg{Type: tea.KeyF6})
	if !strings.Contains(m.View(), "mockup.png") {
		t.Fatal("remote session image missing from chooser")
	}
	_, fetchImage := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if fetchImage == nil {
		t.Fatal("no attachment request")
	}
	m.Update(fetchImage())
	if m.artifacts.art == nil || !strings.Contains(m.View(), "20 × 10") {
		t.Fatal("missing remote image preview")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("+")})
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_ = m.View()
	if m.artifacts.zoom != 1 || m.artifacts.panY == 0 {
		t.Fatal("image zoom and pan did not update viewport")
	}
	t.Setenv("HOME", t.TempDir())
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	saved, err := os.ReadFile(strings.TrimPrefix(m.artifacts.status, "Saved "))
	if err != nil || !bytes.Equal(saved, imageData.Bytes()) {
		t.Fatal("remote image not saved intact", err)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	// Ctrl+C returns immediately to the original local chat, task, and saved composer draft!
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if m.onRemoteHost() || m.mode != modeChat || m.activeTaskID != localTask.ID {
		t.Fatalf("expected Ctrl+C to return to local modeChat (%s), got remote=%v mode=%v active=%s", localTask.ID, m.onRemoteHost(), m.mode, m.activeTaskID)
	}
	if string(m.inputRunes) != "half typed draft" {
		t.Fatalf("expected local composer draft restored, got %q", string(m.inputRunes))
	}

	// The catalog loads the same accessible sessions and attaches seamlessly to mini's live backend.
	m.mode = modeCatalog
	m.catalogFolder, m.catalogFolderChosen = "", true
	loadHosts := m.refreshCatalogHosts(true)
	if loadHosts == nil {
		t.Fatal("expected catalog to load the paired host")
	}
	m.Update(loadHosts())
	if view := stripANSI(m.View()); !m.catalogHostPicker || !strings.Contains(view, "this host") || !strings.Contains(view, "mini") || strings.Contains(view, "mini-work") {
		t.Fatalf("expected host picker before sessions:\n%s", view)
	}
	// Select mini on the Hosts page -> attaches live Backend and shows mini's live Catalog!
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyDown})
	_, attachCmd := m.updateCatalog(tea.KeyMsg{Type: tea.KeyEnter})
	runHostConnectCmd(t, m, attachCmd)
	_, groups, rows := m.buildCatalog()
	if m.catalogHostPicker || !m.onRemoteHost() || len(rows) != 1 || rows[0].TaskID != remoteTask.ID || len(groups) != 1 || groups[0].Label != remoteDir {
		t.Fatalf("expected live mini Catalog with only mini's folder and session, got onRemote=%v groups=%+v", m.onRemoteHost(), groups)
	}
	// Enter opens mini's session directly in unified modeChat with zero re-dial.
	_, openCmd := m.updateCatalog(tea.KeyMsg{Type: tea.KeyEnter})
	_ = openCmd
	if m.mode != modeChat || m.activeTaskID != remoteTask.ID {
		t.Fatalf("catalog opened wrong session: mode=%v active=%q", m.mode, m.activeTaskID)
	}
	// Remote chat shows the session's own folder (not ForkedFrom origin from another host).
	if snap, ok := m.mgr.Snapshot(remoteTask.ID); ok {
		snap.Task.Cwd = "/work/on-mini"
		snap.Task.ForkedFrom = &core.ForkedFrom{SourcePeer: "old-host", SourceCwd: "/work/from-old-host"}
		footer := stripANSI(m.renderChatFooter(snap, 120, "✧"))
		if !strings.Contains(footer, "/work/on-mini") || strings.Contains(footer, "from-old-host") {
			t.Fatalf("expected the session's current folder in chat footer:\n%s", footer)
		}
	}
	m.inputRunes = []rune("remote draft")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeCatalog || !m.onRemoteHost() {
		t.Fatalf("Esc from mini chat should return to mini's live Catalog, got mode=%v remote=%v", m.mode, m.onRemoteHost())
	}
	// Esc from mini's Catalog opens the Hosts picker with mini highlighted; picking This host detaches back to local.
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyEsc})
	if !m.catalogHostPicker || m.catalogHostChoices()[m.catalogHostCursor] != m.catalogHostFilter {
		t.Fatal("Back should highlight mini in Hosts")
	}
	// Going straight back into mini keeps the folder you were in and doesn't reconnect.
	m.catalogFolder = remoteDir
	if _, cmd := m.updateCatalog(tea.KeyMsg{Type: tea.KeyRight}); cmd != nil || m.catalogHostPicker || !m.onRemoteHost() || m.catalogFolder != remoteDir {
		t.Fatalf("re-entering mini: picker=%v remote=%v folder=%q", m.catalogHostPicker, m.onRemoteHost(), m.catalogFolder)
	}
	m.catalogFolder = ""
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyEsc})
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyUp})
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyEnter})
	_, _, rows = m.buildCatalog()
	if m.onRemoteHost() || m.catalogHostFilter != localCatalogHost || len(rows) != 1 || rows[0].TaskID != localTask.ID {
		t.Fatalf("expected This host to detach and show only local sessions, got remote=%v filter=%q rows=%+v", m.onRemoteHost(), m.catalogHostFilter, rows)
	}
	// All hosts shows both local and remote sessions; opening mini from All hosts preserves drafts & selection on return!
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("M")})
	m.updateHostPickerMouse(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress, Y: 4})
	_, _, rows = m.buildCatalog()
	if m.catalogHostPicker || m.catalogHostFilter != "" || len(rows) != 2 {
		t.Fatal("All hosts should list both sessions")
	}
	// Locate the remote row in All hosts and test Esc / Left / <- / pasted <- return gestures.
	remoteIdx := -1
	for i, r := range rows {
		if r.RemoteTaskID == remoteTask.ID {
			remoteIdx = i
			break
		}
	}
	if remoteIdx < 0 {
		t.Fatalf("remote row missing in All hosts: %+v", rows)
	}
	m.catalogCursor = remoteIdx
	selectedKey := rows[remoteIdx].SessionKey
	_, connect := m.updateCatalog(tea.KeyMsg{Type: tea.KeyEnter})
	runHostConnectCmd(t, m, connect)
	if !m.onRemoteHost() || m.mode != modeChat || m.activeTaskID != remoteTask.ID {
		t.Fatalf("All hosts Enter should attach to mini chat: remote=%v mode=%v active=%q", m.onRemoteHost(), m.mode, m.activeTaskID)
	}
	m.inputRunes = []rune("all-hosts draft")
	m.inputPos = len(m.inputRunes)
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.onRemoteHost() || m.mode != modeCatalog || m.selectedCatalogKey() != selectedKey || string(m.hostDrafts[selectedKey]) != "all-hosts draft" {
		t.Fatalf("Esc from All-hosts remote chat should detach and preserve selection+draft: remote=%v mode=%v sel=%q draft=%q", m.onRemoteHost(), m.mode, m.selectedCatalogKey(), string(m.hostDrafts[selectedKey]))
	}
	for _, gesture := range []string{"left", "typed", "pasted"} {
		_, connect = m.updateCatalog(tea.KeyMsg{Type: tea.KeyEnter})
		runHostConnectCmd(t, m, connect)
		if gesture == "left" {
			m.inputPos = len(m.inputRunes)
			m.Update(tea.KeyMsg{Type: tea.KeyLeft})
			if m.mode != modeChat || m.inputPos != len(m.inputRunes)-1 {
				t.Fatal("Left should move the cursor while editing a draft")
			}
		}
		m.inputRunes, m.inputPos = nil, 0
		switch gesture {
		case "left":
			m.scrollFromBottom = 5
			m.Update(tea.KeyMsg{Type: tea.KeyLeft})
			if m.mode != modeChat || m.scrollFromBottom != 0 {
				t.Fatal("first Left while scrolled up should return to the live end")
			}
			m.Update(tea.KeyMsg{Type: tea.KeyLeft})
		case "typed":
			typeUnifiedKeys(m, "<-")
		case "pasted":
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("<-"), Paste: true})
			if m.mode != modeChat {
				t.Fatal("pasted <- must wait for Enter")
			}
			m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		}
		if m.onRemoteHost() || m.mode != modeCatalog || m.selectedCatalogKey() != selectedKey || len(m.hostDrafts[selectedKey]) != 0 {
			t.Fatalf("%s should detach and return to the same All-hosts selection", gesture)
		}
	}
	m.width = 52
	catalogView := stripANSI(m.View())
	lines := strings.Split(catalogView, "\n")
	for i := 1; i < len(lines); i++ {
		if strings.Contains(lines[i], remoteTitle) {
			if !strings.Contains(lines[i-1], "mini") || strings.Contains(lines[i-1], remoteTitle) {
				t.Fatalf("expected the host above its session title:\n%s", catalogView)
			}
			return
		}
	}
	t.Fatalf("expected the full remote session title in All hosts:\n%s", catalogView)
}

func TestPeerAndBtwCardsRenderBelowInputAndPushUp(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.CreatePeer(store.PeerRecord{
		ID:            "p1",
		Name:          "mini",
		URL:           "http://100.84.20.1:8790",
		OutboundToken: "tok",
		CreatedAt:     time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	task, err := mgr.CreateTask("demo", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	m := newTestModel(mgr)
	defer m.Close()
	m.width = 100
	m.height = 28
	m.mode = modeChat
	m.activeTaskID = task.ID

	// Baseline composer Y with no below-composer card.
	_ = m.View()
	baseComposerY := m.chatComposerTopY

	// 1. /peer list opens persistently BELOW the input box and pushes the input box UP.
	_, _ = m.handlePeerCommand("list")
	peerView := m.View()
	assertLayoutFits(t, "chat-peer-card-100x28", peerView, 100, 28)
	if !strings.Contains(stripANSI(peerView), "@mini") || !strings.Contains(stripANSI(peerView), "Esc dismiss") {
		t.Fatalf("expected /peer list card rendered:\n%s", stripANSI(peerView))
	}
	if m.peerCardTopY <= m.chatComposerTopY {
		t.Fatalf("expected /peer card below composer: peerCardTopY=%d chatComposerTopY=%d", m.peerCardTopY, m.chatComposerTopY)
	}
	if m.chatComposerTopY >= baseComposerY {
		t.Fatalf("expected /peer card to push input box up: before=%d after=%d", baseComposerY, m.chatComposerTopY)
	}

	// Esc dismisses /peer card while staying in modeChat and restores composer position.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat || (m.peerCard != nil && m.peerCard.Visible) {
		t.Fatalf("expected Esc to dismiss /peer card and stay in modeChat, got mode=%v card=%+v", m.mode, m.peerCard)
	}
	_ = m.View()
	if m.chatComposerTopY != baseComposerY {
		t.Fatalf("expected composer to return to baseline Y=%d, got %d", baseComposerY, m.chatComposerTopY)
	}

	// 2. /btw ALSO renders BELOW the input box and pushes the input box UP.
	m.btwByTask = map[string]*btwState{
		task.ID: {
			TaskID:   task.ID,
			Harness:  core.HarnessClaude,
			Question: "where does /btw sit?",
			Answer:   "Right below the input box, pushing the composer upward.",
			Visible:  true,
		},
	}
	btwView := m.View()
	assertLayoutFits(t, "chat-btw-below-100x28", btwView, 100, 28)
	if m.btwBoxTopY <= m.chatComposerTopY {
		t.Fatalf("expected /btw card below composer: btwBoxTopY=%d chatComposerTopY=%d", m.btwBoxTopY, m.chatComposerTopY)
	}
	if m.chatComposerTopY >= baseComposerY {
		t.Fatalf("expected /btw card to push input box up: before=%d after=%d", baseComposerY, m.chatComposerTopY)
	}
}

func TestOutsideForkWorktrees_CatalogGroupingAndSubagents(t *testing.T) {
	home := t.TempDir()
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	t.Setenv("HOME", home)

	// 1. Standard repo + outside worktree under ~/.dxh/worktrees/<repo>-<root8>/<name>.
	projDir := filepath.Join(home, "code", "dxh")
	wtGitDir := filepath.Join(projDir, ".git", "worktrees", "fix-auth")
	wtDir := filepath.Join(home, ".dxh", "worktrees", "dxh-1a2b3c4d", "fix-auth")
	wtSubDir := filepath.Join(wtDir, "internal", "tui")
	for _, d := range []string{wtGitDir, wtSubDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+wtGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if got := projectRootForTab(wtDir); got != projDir {
		t.Fatalf("projectRootForTab(outside worktree) = %q, want %q", got, projDir)
	}
	if got := projectRootForTab(wtSubDir); got != projDir {
		t.Fatalf("projectRootForTab(outside worktree subdir) = %q, want %q", got, projDir)
	}

	// 2. Bare+worktrees layout using dxh-project-root marker inside git admin dir.
	bareCheckout := filepath.Join(home, "code", "bareproj", "main")
	bareGitDir := filepath.Join(home, "code", "bareproj", ".bare", "worktrees", "feature-x")
	bareWT := filepath.Join(home, ".dxh", "worktrees", "bareproj-deadbeef", "feature-x")
	for _, d := range []string{bareCheckout, bareGitDir, bareWT} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bareWT, ".git"), []byte("gitdir: "+bareGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manager.WriteWorktreeProjectRoot(bareWT, bareCheckout)
	if got := projectRootForTab(bareWT); got != bareCheckout {
		t.Fatalf("projectRootForTab(bare+worktree outside fork) = %q, want %q", got, bareCheckout)
	}

	// 3. Isolated bare mirror worktree under ~/.dxh/worktrees/ -> rolls up to catalogTabRemoteForks.
	isoGitDir := filepath.Join(home, ".dxh", "repos", "other-cafe0123", "bare.git", "worktrees", "try-remote")
	isoWT := filepath.Join(home, ".dxh", "worktrees", "other-cafe0123", "try-remote")
	for _, d := range []string{isoGitDir, isoWT} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(isoWT, ".git"), []byte("gitdir: "+isoGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := projectRootForTab(isoWT); got != catalogTabRemoteForks {
		t.Fatalf("projectRootForTab(isolated outside worktree) = %q, want %q", got, catalogTabRemoteForks)
	}

	// 4. Sub-agent spawned from an outside fork worktree still rolls up to the project tab,
	//    and native-only discovered sessions in outside worktrees group properly too.
	now := time.Now()
	entries := []catalogEntry{
		{SessionKey: "task:t_main", Harness: core.HarnessAgy, Title: "main", Cwd: projDir, Status: core.StateIdle, UpdatedAt: now, TaskID: "t_main"},
		{SessionKey: "claude:native_fork", Harness: core.HarnessClaude, Title: "fork", Cwd: wtDir, Status: core.StateIdle, UpdatedAt: now},
		{SessionKey: "task:t_sub", Harness: core.HarnessCodex, Title: "sub", Cwd: wtDir, ParentRootCwd: wtDir, ParentName: "fork", Status: core.StateIdle, UpdatedAt: now, TaskID: "t_sub"},
		{SessionKey: "claude:native_iso", Harness: core.HarnessClaude, Title: "iso", Cwd: isoWT, Status: core.StateIdle, UpdatedAt: now},
	}
	tabs := buildFolderTabs(entries, nil, nil)
	var projTab, remoteTab folderTab
	for _, tab := range tabs {
		switch tab.Cwd {
		case projDir:
			projTab = tab
		case catalogTabRemoteForks:
			remoteTab = tab
		case "":
		default:
			t.Fatalf("unexpected stray folder tab: %+v", tab)
		}
	}
	if projTab.Count != 3 {
		t.Fatalf("expected main + outside fork + sub-agent grouped under project tab (%s), got count=%d", projDir, projTab.Count)
	}
	if remoteTab.Count != 1 {
		t.Fatalf("expected isolated outside fork under Remote tab, got count=%d", remoteTab.Count)
	}

	// 5. expiredCatalogScratch treats deleted ~/.dxh/worktrees/* as expired and existing ones as live.
	if expiredCatalogScratch(wtDir) {
		t.Fatalf("existing outside worktree should not be expired")
	}
	deletedWT := filepath.Join(home, ".dxh", "worktrees", "dxh-1a2b3c4d", "already-pruned")
	if !expiredCatalogScratch(deletedWT) {
		t.Fatalf("deleted outside worktree should be treated as expired scratch")
	}
	// A deleted/unresolvable outside worktree must NEVER fall through to legacy /.dxh/worktrees and return $HOME.
	if got := projectRootForTab(filepath.Join(deletedWT, "sub")); got == home {
		t.Fatalf("deleted outside worktree rolled up to $HOME (%q), want worktree root %q", got, deletedWT)
	} else if got != deletedWT {
		t.Fatalf("projectRootForTab(deleted outside worktree subdir) = %q, want %q", got, deletedWT)
	}

	// 6. Reusing the exact same outside worktree path after GC (e.g. existing -> isolated)
	//    must immediately update routing rather than serving a stale cached project root.
	if err := os.WriteFile(filepath.Join(wtDir, ".git"), []byte("gitdir: "+isoGitDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Bump mtime explicitly in case filesystem mtime resolution is coarse.
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(filepath.Join(wtDir, ".git"), future, future)
	if got := projectRootForTab(wtDir); got != catalogTabRemoteForks {
		t.Fatalf("reused outside worktree path kept stale tab %q, want %q", got, catalogTabRemoteForks)
	}
}

func TestSmartForkConfirmationAndEmptySwitch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	onlyInstalled(t, core.HarnessAgy, core.HarnessCodex, core.HarnessClaude)

	// Init a clean git repo.
	repo := t.TempDir()
	if real, err := filepath.EvalSymlinks(repo); err == nil {
		repo = real
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=tester", "GIT_AUTHOR_EMAIL=tester@example.com",
			"GIT_COMMITTER_NAME=tester", "GIT_COMMITTER_EMAIL=tester@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("clean\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "init")

	m, mgr := guardrailModel(t)
	m.width = 120
	m.height = 30

	// 1. Empty 0-turn session: /fork codex switches in-place without prompting or creating a worktree.
	emptyTask, err := mgr.CreateTask("blank", core.HarnessClaude, repo)
	if err != nil {
		t.Fatal(err)
	}
	m.mode = modeChat
	m.setActiveTask(emptyTask.ID)
	snap, _ := mgr.Snapshot(emptyTask.ID)
	_, cmd := m.executeSlashCommand(snap, "fork", "codex")
	if cmd == nil {
		t.Fatalf("expected in-place switch cmd for empty session, toast=%q", m.toast)
	}
	m.Update(cmd())
	if m.activeTaskID != emptyTask.ID {
		t.Fatalf("expected empty session switched in-place (same ID %s), got %s", emptyTask.ID, m.activeTaskID)
	}
	if s, _ := mgr.Snapshot(emptyTask.ID); s.Task.ActiveHarness != core.HarnessCodex || s.Task.Cwd != repo {
		t.Fatalf("expected codex in %s, got %+v", repo, s.Task)
	}
	if !strings.Contains(m.toast, "no fork needed") {
		t.Fatalf("expected clear empty-session toast, got %q", m.toast)
	}

	// /switch agy on the still-empty session also switches in-place cleanly.
	snap, _ = mgr.Snapshot(emptyTask.ID)
	_, cmd = m.executeSlashCommand(snap, "switch", "agy")
	if cmd == nil {
		t.Fatalf("expected /switch agy on empty session to run in-place switch, toast=%q", m.toast)
	}
	m.Update(cmd())
	if s, _ := mgr.Snapshot(emptyTask.ID); s.Task.ActiveHarness != core.HarnessAgy {
		t.Fatalf("expected agy after /switch on empty session, got %s", s.Task.ActiveHarness)
	}

	// 2. Make the session non-empty; clean repo + /fork codex opens confirmation saying NO worktree.
	if err := mgr.SendPrompt(emptyTask.ID, "first turn"); err != nil {
		t.Fatal(err)
	}
	// Stub adapter doesn't finish automatically; reset state cleanly with one recorded user turn.
	mgr.CancelTurn(emptyTask.ID)
	snap, _ = mgr.Snapshot(emptyTask.ID)
	if snap.IsEmpty() {
		t.Fatalf("expected non-empty snapshot after prompt")
	}

	// Clean repo -> /fork modal defaults Worktree OFF (smart default).
	pfCmd := m.openForkModal(emptyTask.ID, nil, repo)
	m.Update(pfCmd())
	if !m.newCanWorktree || m.newWorktree {
		t.Fatalf("expected clean repo modal default newCanWorktree=true newWorktree=false, got can=%v wt=%v", m.newCanWorktree, m.newWorktree)
	}
	modalPlain := stripANSI(strings.Join(m.renderInlineNewTaskPanel(120), "\n"))
	if !strings.Contains(modalPlain, "no local changes") {
		t.Fatalf("expected clean modal to explain no local changes:\n%s", modalPlain)
	}
	m.mode = modeChat

	// Quick /fork codex on clean repo -> opens confirmation panel saying Will NOT create a worktree.
	_, confirmCmd := m.executeSlashCommand(snap, "fork", "codex")
	if confirmCmd == nil {
		t.Fatalf("expected preflight cmd for quick /fork codex")
	}
	m.Update(confirmCmd())
	if m.mode != modeConfirmFork || m.confirmFork == nil || m.confirmFork.Worktree {
		t.Fatalf("expected modeConfirmFork with Worktree=false on clean repo, got mode=%v plan=%+v", m.mode, m.confirmFork)
	}
	confirmView := stripANSI(m.View())
	if !strings.Contains(confirmView, "Will NOT create a worktree") || !strings.Contains(confirmView, "no local changes") {
		t.Fatalf("expected clear no-worktree confirmation:\n%s", confirmView)
	}
	// Pressing w toggles live to Will create a git worktree, then back to shared.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	if !m.confirmFork.Worktree {
		t.Fatalf("expected w to toggle worktree ON")
	}
	if v := stripANSI(m.View()); !strings.Contains(v, "Will create a git worktree") {
		t.Fatalf("expected toggled view to say Will create a git worktree:\n%s", v)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}})
	if m.confirmFork.Worktree {
		t.Fatalf("expected second w to toggle worktree OFF")
	}
	// Pressing Enter confirms and forks into the shared folder.
	_, runFork := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if runFork == nil {
		t.Fatalf("expected Enter in modeConfirmFork to execute fork")
	}
	m.Update(runFork())
	if m.activeTaskID == emptyTask.ID {
		t.Fatalf("expected new forked task ID")
	}
	sharedSnap, _ := mgr.Snapshot(m.activeTaskID)
	if sharedSnap.Task.Cwd != repo || sharedSnap.Task.ActiveHarness != core.HarnessCodex {
		t.Fatalf("expected shared folder codex fork in %s, got cwd=%q harness=%s", repo, sharedSnap.Task.Cwd, sharedSnap.Task.ActiveHarness)
	}

	// 3. Explicit -w on a clean repo skips confirmation and creates a worktree directly.
	m.setActiveTask(emptyTask.ID)
	snap, _ = mgr.Snapshot(emptyTask.ID)
	_, explicitCmd := m.executeSlashCommand(snap, "fork", "-w codex")
	if explicitCmd == nil {
		t.Fatalf("expected explicit -w fork to run directly")
	}
	if m.mode == modeConfirmFork {
		t.Fatalf("explicit -w should skip confirmation panel")
	}
	m.Update(explicitCmd())
	wtSnap, _ := mgr.Snapshot(m.activeTaskID)
	wantWTPrefix := filepath.Join(home, ".dxh", "worktrees") + string(filepath.Separator)
	if !strings.HasPrefix(wtSnap.Task.Cwd, wantWTPrefix) {
		t.Fatalf("expected explicit -w to create worktree under %s, got %q", wantWTPrefix, wtSnap.Task.Cwd)
	}

	// 4. Dirty repo + /fork codex -> opens confirmation defaulting Worktree ON (local changes detected).
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("dirty change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.setActiveTask(emptyTask.ID)
	snap, _ = mgr.Snapshot(emptyTask.ID)
	_, dirtyConfirmCmd := m.executeSlashCommand(snap, "fork", "codex")
	m.Update(dirtyConfirmCmd())
	if m.mode != modeConfirmFork || m.confirmFork == nil || !m.confirmFork.Worktree {
		t.Fatalf("expected modeConfirmFork with Worktree=true on dirty repo, got mode=%v plan=%+v", m.mode, m.confirmFork)
	}
	if v := stripANSI(m.View()); !strings.Contains(v, "Will create a git worktree") || !strings.Contains(v, "local changes") {
		t.Fatalf("expected dirty confirmation view:\n%s", v)
	}
	// Esc cancels cleanly.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat || m.confirmFork != nil {
		t.Fatalf("expected Esc to cancel fork confirmation cleanly, got mode=%v plan=%+v", m.mode, m.confirmFork)
	}
}
