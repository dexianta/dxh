package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

func newRemoteSecTestModel(t *testing.T) *Model {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })
	m := newTestModel(mgr)
	t.Cleanup(m.Close)
	m.width = 120
	m.height = 42
	return m
}

func TestRemotePanelShowsPlainLANWarning(t *testing.T) {
	m := newRemoteSecTestModel(t)
	m.remoteStatus = remote.AgentStatus{
		Active: true, Connected: true, LocalMode: true,
		ServerURL: "http://192.168.1.5:4000",
		ShareURL:  "http://192.168.1.5:4000/r/abcdefgh#secret",
		Warning:   "Local mode is serving plain HTTP on LAN address 192.168.1.5 — prefer Tailscale",
	}
	view := stripANSI(strings.Join(m.renderInlineRemotePanel(120), "\n"))
	if !strings.Contains(view, "⚠ Local mode is serving plain HTTP") || !strings.Contains(view, "Tailscale") {
		t.Fatalf("expected the plain-LAN warning in the remote panel, got:\n%s", view)
	}
}

func TestRemoteServerRequiresInsecureForPlainHTTP(t *testing.T) {
	t.Setenv(remote.InsecureRelayEnv, "")
	m := newRemoteSecTestModel(t)

	origProber := remoteServerProber
	defer func() { remoteServerProber = origProber }()
	probed := 0
	var gotInsecure bool
	remoteServerProber = func(ctx context.Context, serverURL, hostToken string, allowInsecure bool) (remote.ProbeResult, error) {
		probed++
		gotInsecure = allowInsecure
		return remote.ProbeResult{ServerURL: serverURL, Version: "0.0.0"}, nil
	}

	if cmd := m.executeServerCommand("http://203.0.113.5:8787:code"); cmd != nil {
		t.Fatalf("plain-http relay must be rejected without `insecure`")
	}
	if probed != 0 || !strings.Contains(m.toast, "insecure") {
		t.Fatalf("expected immediate rejection mentioning `insecure` (probed=%d), toast %q", probed, m.toast)
	}
	if srv, _ := m.mgr.RemoteConfig(); srv != "" {
		t.Fatalf("rejected relay must not be saved, got %q", srv)
	}

	cmd := m.executeServerCommand("http://203.0.113.5:8787:code insecure")
	if cmd == nil {
		t.Fatalf("expected probe cmd with explicit insecure opt-in")
	}
	m.Update(cmd())
	if !gotInsecure {
		t.Fatalf("insecure opt-in not passed to the prober")
	}
	srv, tok := m.mgr.RemoteConfig()
	if srv != "http://203.0.113.5:8787" || tok != "code" {
		t.Fatalf("expected relay saved with opt-in, got (%q, %q)", srv, tok)
	}
	if !m.remoteRelayInsecureOK(srv) || m.remoteRelayInsecureOK("http://203.0.113.6:8787") {
		t.Fatalf("opt-in should be remembered for exactly the saved relay")
	}
	if !strings.Contains(m.toast, "insecure") {
		t.Fatalf("success toast should flag the insecure relay, got %q", m.toast)
	}

	// Re-saving over https drops the opt-in; clearing drops it too.
	m.Update(m.executeServerCommand("https://dxh.example.com:code")())
	if m.remoteRelayInsecureOK("http://203.0.113.5:8787") {
		t.Fatalf("opt-in should not survive switching relays")
	}
	m.executeServerCommand("clear")
	if m.mgr.Setting(remoteInsecureKey) != "" {
		t.Fatalf("clear should drop the insecure opt-in")
	}
}

// A relay saved as plain http:// before the upgrade keeps working (once recorded as opted
// in); one saved later still needs the explicit `insecure` keyword.
func TestSavedPlainHTTPRelayIsGrandfathered(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)
	if err := mgr.SetRemoteConfig("http://192.168.1.20:8787", "code"); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(mgr)
	if !m.remoteRelayInsecureOK("http://192.168.1.20:8787") {
		t.Fatalf("a relay saved before the upgrade must keep working")
	}
	// The check runs once: a plain-HTTP relay saved afterwards isn't auto-allowed.
	_ = mgr.SaveSetting(remoteInsecureKey, "")
	if err := mgr.SetRemoteConfig("http://192.168.1.30:8787", "code"); err != nil {
		t.Fatal(err)
	}
	if m2 := newTestModel(mgr); m2.remoteRelayInsecureOK("http://192.168.1.30:8787") {
		t.Fatalf("relays saved after the upgrade must still need the insecure keyword")
	}
}
