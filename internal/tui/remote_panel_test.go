package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/backend"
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

	m := newTestModel(mgr)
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
	defer testLocal(m).StopNetwork()
	m.executeRemoteCommand("local 127.0.0.1:0")
	if m.mode != modeRemote {
		t.Fatalf("expected modeRemote, got %v", m.mode)
	}

	// Wait for the local agent to register and emit its ShareURL.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if rs := m.mgr.RemoteState(); rs.Running && rs.Status.Connected && rs.Status.ShareURL != "" {
			m.refreshRemote()
			break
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
	if !m.mgr.RemoteState().Running || !m.remoteStatus.Active {
		t.Fatalf("expected remote agent to stay active when panel is hidden")
	}

	// `/remote off` stops and revokes cleanly.
	m.executeRemoteCommand("off")
	if m.mgr.RemoteState().Running || m.remoteStatus.Active {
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
	if running := m.mgr.RemoteState().Running; m.mode != modeRemote || !running {
		t.Fatalf("expected /remote-server to immediately connect and open QR panel (mode=%v agent=%v)", m.mode, running)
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

	// Unified `/remote dxh.fdry.dev` accepts bare hostnames, connects, and opens QR panel; `/remote clear` resets it.
	remoteServerProber = func(ctx context.Context, serverURL, hostToken string, _ bool) (remote.ProbeResult, error) {
		return remote.ProbeResult{ServerURL: serverURL, Version: "0.2.128", Latency: 12 * time.Millisecond}, nil
	}
	bareCmd := m.executeRemoteCommand("dxh.fdry.dev")
	if bareCmd == nil {
		t.Fatalf("expected async probe cmd from /remote dxh.fdry.dev")
	}
	m.Update(bareCmd())
	if gotURL, gotTok = m.mgr.RemoteConfig(); gotURL != "https://dxh.fdry.dev" || gotTok != "" {
		t.Fatalf("expected /remote dxh.fdry.dev to save https://dxh.fdry.dev, got (%q, %q)", gotURL, gotTok)
	}
	if running := m.mgr.RemoteState().Running; m.mode != modeRemote || !running {
		t.Fatalf("expected /remote dxh.fdry.dev to open QR panel & start agent (mode=%v agent=%v)", m.mode, running)
	}
	m.executeRemoteCommand("clear")
	if gotURL, _ = m.mgr.RemoteConfig(); gotURL != "" {
		t.Fatalf("expected /remote clear to clear saved relay, got %q", gotURL)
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

func TestRemotePhoneConnectDisconnectToast(t *testing.T) {
	m := Model{
		width:  100,
		height: 30,
		remoteStatus: remote.AgentStatus{
			Active:      true,
			Connected:   true,
			ClientCount: 0,
			ShareURL:    "https://dxh.fdry.dev/r/abc#secret",
		},
	}

	m.applyRemoteState(backend.RemoteState{Running: true, Status: remote.AgentStatus{
		Active:      true,
		Connected:   true,
		ClientCount: 1,
		ShareURL:    "https://dxh.fdry.dev/r/abc#secret",
	}})
	if !strings.Contains(m.toast, "Remote phone connected (1)") {
		t.Fatalf("expected phone connected toast, got %q", m.toast)
	}
	panel := stripANSI(strings.Join(m.renderInlineRemotePanel(100), "\n"))
	if !strings.Contains(panel, "r rotate & kick") {
		t.Fatalf("expected 'r rotate & kick' hint while phone is connected:\n%s", panel)
	}

	m.applyRemoteState(backend.RemoteState{Running: true, Status: remote.AgentStatus{
		Active:      true,
		Connected:   true,
		ClientCount: 0,
		ShareURL:    "https://dxh.fdry.dev/r/abc#secret",
	}})
	if !strings.Contains(m.toast, "Remote phone disconnected") {
		t.Fatalf("expected phone disconnected toast, got %q", m.toast)
	}
}
