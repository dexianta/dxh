package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dexianta/dxh/internal/backend"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/host"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/store"
)

func newHostActionsModel(t *testing.T, updateFn host.UpdateFunc) (*Model, *manager.Manager, *host.Local) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	t.Cleanup(func() { mgr.Close() })
	l := host.Wrap(mgr, host.WrapOptions{OwnsLock: true, Update: updateFn})
	t.Cleanup(l.StopNetwork)
	m := NewModel(l.Connect())
	testHosts.Store(m, l)
	m.width, m.height = 110, 30
	m.mode = modeCatalog
	return m, mgr, l
}

func TestHostPickerOpensWithZeroPeersAndCanShareAndAdd(t *testing.T) {
	m, _, _ := newHostActionsModel(t, nil)

	var copied string
	origClip := clipboardWriter
	clipboardWriter = func(s string) error { copied = s; return nil }
	t.Cleanup(func() { clipboardWriter = origClip })

	// 1. Pressing M opens Catalog · Hosts even when 0 remote peers exist.
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("M")})
	if !m.catalogHostPicker || !m.hostPicker.explicit {
		t.Fatalf("expected M to open Hosts page even with 0 peers")
	}
	view := stripANSI(m.View())
	if !strings.Contains(view, "No other computers linked yet") || !strings.Contains(view, "a Add") || !strings.Contains(view, "s Share") {
		t.Fatalf("expected empty-hosts hint and add/share keys:\n%s", view)
	}

	// 2. Pressing 's' mints an invite, copies it, and displays it inline; Esc closes only the panel.
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	if m.hostPicker.kind != hostActionShare || !strings.HasPrefix(m.hostPicker.shareURI, "dxh-peer://") {
		t.Fatalf("expected minted invite URI on 's', got kind=%v uri=%q err=%q", m.hostPicker.kind, m.hostPicker.shareURI, m.hostPicker.errMsg)
	}
	if copied != m.hostPicker.shareURI {
		t.Fatalf("expected invite copied to clipboard, got %q", copied)
	}
	shareView := stripANSI(m.View())
	if !strings.Contains(shareView, "10m one-time invite") || !strings.Contains(shareView, "dxh-peer://") {
		t.Fatalf("expected invite panel rendered:\n%s", shareView)
	}
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyEsc})
	if !m.catalogHostPicker || m.hostPicker.kind != hostActionNone {
		t.Fatalf("Esc on share panel should dismiss only the panel, staying on Hosts page")
	}

	// 3. Pressing 'a' opens the inline invite input and validates invalid URIs cleanly.
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if m.hostPicker.kind != hostActionAdd {
		t.Fatalf("expected hostActionAdd on 'a'")
	}
	for _, r := range "not-a-uri" {
		m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.hostPicker.errMsg, "Invalid invite URI") {
		t.Fatalf("expected invalid URI error, got %q", m.hostPicker.errMsg)
	}
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyEsc})
	if m.hostPicker.kind != hostActionNone {
		t.Fatalf("Esc should cancel Add input")
	}

	// 4. Hosts is the top level: Esc and ← do nothing, even with a chat to go back to.
	task, err := m.mgr.CreateTask("open chat", core.HarnessClaude, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.setActiveTask(task.ID)
	for _, k := range []tea.KeyType{tea.KeyEsc, tea.KeyLeft} {
		m.updateCatalog(tea.KeyMsg{Type: k})
		if !m.catalogHostPicker || m.mode != modeCatalog {
			t.Fatalf("%v left the Hosts page (mode %v)", k, m.mode)
		}
	}
	if strings.Contains(stripANSI(m.View()), "Esc") {
		t.Fatalf("Hosts page still offers Esc:\n%s", stripANSI(m.View()))
	}

	// 5. → and Enter both go into the selected host's Catalog.
	for _, k := range []tea.KeyType{tea.KeyRight, tea.KeyEnter} {
		m.openCatalogHostPickerExplicit()
		m.updateCatalog(tea.KeyMsg{Type: k})
		if m.catalogHostPicker || m.mode != modeCatalog {
			t.Fatalf("%v should open the selected host's Catalog (picker=%v mode=%v)", k, m.catalogHostPicker, m.mode)
		}
	}
}

func TestHostPickerAddPairUpdateAndRemoveFlow(t *testing.T) {
	// Spin up a real peer server as the remote host ("mini").
	remoteSt, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open remote store: %v", err)
	}
	defer remoteSt.Close()
	remoteMgr, err := manager.New(remoteSt, "")
	if err != nil {
		t.Fatalf("remote manager: %v", err)
	}
	defer remoteMgr.Close()
	remoteSrv, err := peer.StartServer(peer.ServerConfig{
		Store:      remoteSt,
		Manager:    remoteMgr,
		PeerName:   "mini",
		ListenAddr: "127.0.0.1:0",
		OnUpdate: func(_ context.Context, _ peer.UpdatePeerRequest) (peer.UpdatePeerResponse, error) {
			return peer.UpdatePeerResponse{
				PreviousVersion: "0.4.17",
				LatestVersion:   "0.4.18",
				Updated:         true,
				Reloading:       true,
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	defer remoteSrv.Close()
	inviteURI, _, err := remoteSrv.MintInvite(peer.DefaultInviteTTL)
	if err != nil {
		t.Fatalf("MintInvite: %v", err)
	}

	m, _, _ := newHostActionsModel(t, nil)
	m.SetUpdateRunner(func(_ context.Context, _ UpdateOptions) (UpdateResult, error) {
		return UpdateResult{CurrentVersion: "0.4.18", LatestVersion: "0.4.18", UpToDate: true}, nil
	})

	// 1. Open Hosts via M and pair with mini using inline 'a' Add input.
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("M")})
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(inviteURI), Paste: true})
	_, pairCmd := m.updateCatalog(tea.KeyMsg{Type: tea.KeyEnter})
	if pairCmd == nil {
		t.Fatalf("expected pair command for valid invite URI, err=%q", m.hostPicker.errMsg)
	}
	_, refreshCmd := m.Update(pairCmd())
	if !strings.Contains(m.hostPicker.notice, "Paired with @mini") {
		t.Fatalf("expected paired notice on Hosts page, got notice=%q err=%q", m.hostPicker.notice, m.hostPicker.errMsg)
	}
	if refreshCmd != nil {
		m.Update(refreshCmd())
	}
	if len(m.catalogHosts) != 1 {
		t.Fatalf("expected mini in catalogHosts after pairing, got %+v", m.catalogHosts)
	}

	// 2. Press 'u' on "this host" (cursor 0) -> checks local update inline.
	m.catalogHostCursor = 0
	_, localUpdCmd := m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'u'}})
	if localUpdCmd == nil {
		t.Fatalf("expected 'u' on this host to trigger local update")
	}
	m.Update(localUpdCmd())
	if !strings.Contains(m.hostPicker.notice, "already up to date") {
		t.Fatalf("expected local up-to-date notice on Hosts page, got notice=%q err=%q", m.hostPicker.notice, m.hostPicker.errMsg)
	}

	// 3. Move cursor to @mini (cursor 1) and press 'u' -> updates remote host inline!
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyDown})
	_, peerUpdCmd := m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'u'}})
	if peerUpdCmd == nil {
		t.Fatalf("expected 'u' on online peer to trigger remote update, err=%q", m.hostPicker.errMsg)
	}
	m.Update(peerUpdCmd())
	if !strings.Contains(m.hostPicker.notice, "@mini updated v0.4.17 → v0.4.18") {
		t.Fatalf("expected remote update notice on Hosts page, got notice=%q err=%q", m.hostPicker.notice, m.hostPicker.errMsg)
	}

	// 4. Press 'x' on @mini -> inline confirm; 'n' cancels; 'x' then 'y' removes direct peer.
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if m.hostPicker.kind != hostActionRemove || m.hostPicker.targetName != "mini" {
		t.Fatalf("expected remove confirmation for mini, got %+v", m.hostPicker)
	}
	confirmView := stripANSI(m.View())
	if !strings.Contains(confirmView, "Remove direct peer @mini?") {
		t.Fatalf("expected inline remove confirmation:\n%s", confirmView)
	}
	m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if m.hostPicker.kind != hostActionNone || len(m.catalogHosts) != 1 {
		t.Fatalf("expected 'n' to cancel removal")
	}

	m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	_, afterDelCmd := m.updateCatalog(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if afterDelCmd != nil {
		m.Update(afterDelCmd())
	}
	if !strings.Contains(m.hostPicker.notice, "Removed direct peer @mini") {
		t.Fatalf("expected removal notice, got notice=%q err=%q", m.hostPicker.notice, m.hostPicker.errMsg)
	}
	if len(m.catalogHosts) != 0 {
		t.Fatalf("expected mini removed from catalogHosts, got %+v", m.catalogHosts)
	}
	if !m.catalogHostPicker {
		t.Fatalf("explicitly opened Hosts page should stay open showing removal feedback")
	}
}

func TestHostPickerRemoveGuardsRelayPeers(t *testing.T) {
	m := hostPickerModel(t, 110)
	m.catalogHostPicker = true
	m.catalogHosts = map[string]catalogHost{
		"relay:1": {
			ref:           backend.PeerRef{ID: "relay:1", Name: "mac-mini-1"},
			online:        true,
			viaRelay:      true,
			shadowsDirect: true,
		},
	}
	m.catalogHostCursor = 1
	m.updateCatalogHostPicker(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if m.hostPicker.kind != hostActionNone {
		t.Fatalf("must not open remove confirm for relay peer")
	}
	if !strings.Contains(m.hostPicker.errMsg, "mac-mini-1-direct") {
		t.Fatalf("expected shadowed relay peer guard message, got %q", m.hostPicker.errMsg)
	}
}
