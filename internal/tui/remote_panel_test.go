package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

func TestRemoteSlashCommandAndPanelLifecycle(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	defer mgr.Close()

	task, err := mgr.CreateTask("remote-ui", core.HarnessAgy, t.TempDir())
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	m := NewModel(mgr)
	defer m.Close()
	m.width = 120
	m.height = 42
	m.mode = modeChat
	m.activeTaskID = task.ID

	var copied string
	origClip := clipboardWriter
	clipboardWriter = func(s string) error {
		copied = s
		return nil
	}
	defer func() { clipboardWriter = origClip }()

	// Start local remote server via `/remote local 127.0.0.1:0`.
	cmd := m.executeRemoteCommand("local 127.0.0.1:0")
	if cmd == nil {
		t.Fatalf("expected waitForRemoteStatusCmd from /remote local")
	}
	if m.mode != modeRemote {
		t.Fatalf("expected modeRemote, got %v", m.mode)
	}

	// Wait for the local agent to register and emit its ShareURL.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if m.remoteAgent != nil {
			s := m.remoteAgent.Status()
			if s.Connected && s.ShareURL != "" {
				m.remoteStatus = s
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !m.remoteStatus.Connected || m.remoteStatus.ShareURL == "" {
		t.Fatalf("expected connected remote status with ShareURL, got %+v", m.remoteStatus)
	}

	// Inline panel renders URL, QR, and status; View() includes header badge.
	view := stripANSI(m.View())
	if !strings.Contains(view, "Remote Control") || !strings.Contains(view, "◉ remote") {
		t.Fatalf("expected Remote Control panel and header badge in View(), got:\n%s", view)
	}
	if !strings.Contains(view, "/r/") {
		t.Fatalf("expected share URL in Remote Control panel, got:\n%s", view)
	}

	// Copy key copies exact ShareURL.
	m.updateRemote(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	if copied != m.remoteStatus.ShareURL {
		t.Fatalf("expected clipboard %q, got %q", m.remoteStatus.ShareURL, copied)
	}

	// Rotate mints a fresh URL.
	oldURL := m.remoteStatus.ShareURL
	m.updateRemote(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if m.remoteStatus.ShareURL == oldURL || m.remoteStatus.ShareURL == "" {
		t.Fatalf("expected rotated ShareURL different from %q, got %q", oldURL, m.remoteStatus.ShareURL)
	}

	// Esc hides panel while keeping remote active in the background.
	m.updateRemote(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat {
		t.Fatalf("expected Esc to return to modeChat, got %v", m.mode)
	}
	if m.remoteAgent == nil || !m.remoteStatus.Active {
		t.Fatalf("expected remote agent to stay active when panel is hidden")
	}

	// `/remote off` stops and revokes cleanly.
	m.executeRemoteCommand("off")
	if m.remoteAgent != nil || m.remoteStatus.Active {
		t.Fatalf("expected remote stopped after /remote off")
	}

	// `/server` supports url + code (space, ':', '::', '#'), preserves ports, and `/remote` produces URL with that host.
	cases := []struct {
		in      string
		wantURL string
		wantTok string
	}{
		{"https://dxh.example.com mycode", "https://dxh.example.com", "mycode"},
		{"https://dxh.example.com:mycode", "https://dxh.example.com", "mycode"},
		{"https://dxh.example.com:8787:mycode", "https://dxh.example.com:8787", "mycode"},
		{"https://dxh.example.com:8787", "https://dxh.example.com:8787", ""},
		{"https://dxh.example.com#mycode", "https://dxh.example.com", "mycode"},
		{"dxh.example.com::mycode", "https://dxh.example.com", "mycode"},
		{"100.64.0.5:8787", "http://100.64.0.5:8787", ""},
	}
	for _, tc := range cases {
		gotURL, gotTok := parseServerSpec(tc.in)
		if gotURL != tc.wantURL || gotTok != tc.wantTok {
			t.Fatalf("parseServerSpec(%q) = (%q, %q), want (%q, %q)", tc.in, gotURL, gotTok, tc.wantURL, tc.wantTok)
		}
	}

	origProber := remoteServerProber
	defer func() { remoteServerProber = origProber }()

	// Failed probe must show clear feedback and NOT save bad config.
	remoteServerProber = func(ctx context.Context, serverURL, hostToken string, _ bool) (remote.ProbeResult, error) {
		return remote.ProbeResult{}, errors.New("host code rejected (401 unauthorized)")
	}
	probeCmd := m.executeServerCommand("https://dxh.example.com:bad-tok")
	if probeCmd == nil {
		t.Fatalf("expected async probe cmd from /remote-server")
	}
	msg := probeCmd()
	m.Update(msg)
	if !strings.Contains(m.toast, "Rejected") || !strings.Contains(m.toast, "401") {
		t.Fatalf("expected clear rejection toast, got %q", m.toast)
	}
	if gotURL, _ := m.mgr.RemoteConfig(); gotURL != "" {
		t.Fatalf("expected failed probe not to save config, got %q", gotURL)
	}

	// Extra garbage arguments are rejected immediately without saving.
	if extraCmd := m.executeServerCommand("https://dxh.example.com code extra"); extraCmd != nil {
		t.Fatalf("expected nil cmd on rejected syntax")
	}
	if !strings.Contains(m.toast, "Rejected") {
		t.Fatalf("expected syntax rejection toast, got %q", m.toast)
	}

	// Successful probe persists config and shows latency + version + auth ok toast.
	remoteServerProber = func(ctx context.Context, serverURL, hostToken string, _ bool) (remote.ProbeResult, error) {
		return remote.ProbeResult{
			ServerURL:    serverURL,
			Version:      "0.1.16",
			Latency:      28 * time.Millisecond,
			AuthRequired: hostToken != "",
		}, nil
	}
	probeCmd = m.executeServerCommand("https://dxh.example.com:secret-tok")
	m.Update(probeCmd())
	if !strings.Contains(m.toast, "✓ Remote server saved") || !strings.Contains(m.toast, "auth ok") {
		t.Fatalf("expected clear success toast, got %q", m.toast)
	}
	gotURL, gotTok := m.mgr.RemoteConfig()
	if gotURL != "https://dxh.example.com" || gotTok != "secret-tok" {
		t.Fatalf("expected persisted /remote-server config, got (%q, %q)", gotURL, gotTok)
	}

	// Bare `/remote-server` shows the saved link immediately and live-checks the relay.
	checkCmd := m.executeServerCommand("")
	if checkCmd == nil {
		t.Fatalf("expected live check cmd when server is saved")
	}
	const savedLink = "https://dxh.example.com#secret-tok"
	if view := stripANSI(m.View()); !strings.Contains(view, savedLink) {
		t.Fatal("expected saved relay link before the probe finishes")
	}
	m.Update(checkCmd())
	if !strings.Contains(m.toast, "✓ Remote server https://dxh.example.com") {
		t.Fatalf("expected live health toast, got %q", m.toast)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.mode != modeChat || strings.Contains(stripANSI(m.View()), savedLink) {
		t.Fatal("expected Escape to return to chat and hide the relay link")
	}

	remoteServerProber = func(context.Context, string, string, bool) (remote.ProbeResult, error) {
		return remote.ProbeResult{}, errors.New("offline")
	}
	m.Update(m.executeServerCommand("")())
	if view := stripANSI(m.View()); !strings.Contains(view, savedLink) || !strings.Contains(view, "offline") {
		t.Fatal("expected saved relay link and connection error while offline")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	if copied != savedLink {
		t.Fatalf("expected clipboard to contain the saved relay link, got %q", copied)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	m.executeServerCommand("clear")
	gotURL, gotTok = m.mgr.RemoteConfig()
	if gotURL != "" || gotTok != "" {
		t.Fatalf("expected cleared /remote-server config, got (%q, %q)", gotURL, gotTok)
	}
}

func TestWorkspaceLinkScope(t *testing.T) {
	key, _, err := remote.NewWorkspaceKey()
	if err != nil {
		t.Fatal(err)
	}
	srv, tok := parseServerSpec("https://relay.example#" + key)
	if srv != "https://relay.example" || tok != key {
		t.Fatal("workspace setup link parsed incorrectly")
	}
	m := Model{}
	m.remoteStatus = remote.AgentStatus{Active: true, Connected: true, ShareURL: "https://relay.example/r/onlyone#secret", WorkspaceURL: "https://relay.example/#workspace=phone"}
	original := clipboardWriter
	defer func() { clipboardWriter = original }()
	var copied string
	clipboardWriter = func(s string) error { copied = s; return nil }
	m.executeRemoteCommand("copy")
	if copied != m.remoteStatus.WorkspaceURL {
		t.Fatal("normal copy must pair the workspace")
	}
	m.executeRemoteCommand("single")
	if copied != m.remoteStatus.ShareURL {
		t.Fatal("limited copy granted workspace access")
	}
}

func TestRemoteServerBrowserLoginFlow(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	defer mgr.Close()

	m := NewModel(mgr)
	m.width = 100
	m.height = 30
	m.mode = modeChat
	defer func() {
		if m.remoteAgent != nil {
			m.remoteAgent.Stop()
		}
	}()

	origProber := remoteServerProber
	origStarter := remoteBrowserLoginStarter
	origPoller := remoteBrowserLoginPoller
	origOpener := remoteBrowserOpener
	defer func() {
		remoteServerProber = origProber
		remoteBrowserLoginStarter = origStarter
		remoteBrowserLoginPoller = origPoller
		remoteBrowserOpener = origOpener
	}()

	wsKey, _, err := remote.NewWorkspaceKey()
	if err != nil {
		t.Fatal(err)
	}
	var openedURL string
	remoteBrowserOpener = func(u string) error { openedURL = u; return nil }
	remoteServerProber = func(ctx context.Context, serverURL, hostToken string, _ bool) (remote.ProbeResult, error) {
		return remote.ProbeResult{
			ServerURL:    serverURL,
			Version:      "0.2.122",
			AuthRequired: true,
			BrowserLogin: true,
		}, nil
	}
	remoteBrowserLoginStarter = func(ctx context.Context, serverURL string, _ bool) (remote.BrowserLoginSession, error) {
		return remote.BrowserLoginSession{
			ServerURL:  serverURL,
			DeviceCode: "dev-secret-1",
			UserCode:   "K7M2-9P4Q",
			VerifyURL:  serverURL + "/auth/login?code=K7M2-9P4Q",
			ExpiresIn:  300,
			Interval:   1,
		}, nil
	}
	remoteBrowserLoginPoller = func(ctx context.Context, serverURL, deviceCode string, _ bool) (remote.BrowserLoginPollResult, error) {
		return remote.BrowserLoginPollResult{Status: "pending"}, nil
	}

	// 1. `/remote-server dxh.fdry.dev` probes -> detects browser login -> starts device login.
	probeCmd := m.executeServerCommand("dxh.fdry.dev")
	if probeCmd == nil {
		t.Fatal("expected probe cmd for /remote-server dxh.fdry.dev")
	}
	_, startCmd := m.Update(probeCmd())
	if startCmd == nil {
		t.Fatal("expected StartBrowserLogin cmd after BrowserLogin probe result")
	}
	_, batchCmd := m.Update(startCmd())
	if batchCmd == nil || m.mode != modeRemoteServer || m.remoteLogin == nil {
		t.Fatalf("expected modeRemoteServer with pending login, got mode=%v login=%+v", m.mode, m.remoteLogin)
	}
	// Run the open-browser sub-command from the batch if present, or verify panel UI.
	view := stripANSI(m.View())
	if !strings.Contains(view, "K7M2-9P4Q") || !strings.Contains(view, "https://dxh.fdry.dev/auth/login?code=K7M2-9P4Q") {
		t.Fatalf("expected code and verify URL in inline login panel:\n%s", view)
	}
	// Pressing 'o' opens browser URL cleanly.
	_, oCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	if oCmd != nil {
		oCmd()
	}
	if openedURL != "https://dxh.fdry.dev/auth/login?code=K7M2-9P4Q" {
		t.Fatalf("expected browser opened to verify URL, got %q", openedURL)
	}

	// 2. Delivering an approved poll saves the workspace key, closes panel, and starts connecting.
	seq := m.remoteLogin.seq
	m.Update(remoteBrowserLoginPollMsg{
		seq: seq,
		res: remote.BrowserLoginPollResult{
			Status:       "approved",
			Email:        "dexian@causalfoundry.ai",
			WorkspaceKey: wsKey,
		},
	})
	if m.remoteLogin != nil || m.mode == modeRemoteServer {
		t.Fatalf("expected login cleared and panel closed after approval, got mode=%v login=%+v", m.mode, m.remoteLogin)
	}
	gotURL, gotTok := m.mgr.RemoteConfig()
	if gotURL != "https://dxh.fdry.dev" || gotTok != wsKey {
		t.Fatalf("expected saved workspace config, got (%q, %q)", gotURL, gotTok)
	}
	if !strings.Contains(m.toast, "dexian@causalfoundry.ai") {
		t.Fatalf("expected signed-in toast with email, got %q", m.toast)
	}
}
