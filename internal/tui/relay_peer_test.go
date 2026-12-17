package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/peer"
	"github.com/dexianta/dxh/internal/remote"
	"github.com/dexianta/dxh/internal/store"
)

func TestRelayPeersFlowIntoTUIAutocompleteModalAndPeerList(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := store.Open(filepath.Join(t.TempDir(), "dxh.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatalf("manager.New: %v", err)
	}
	m := NewModel(mgr)
	defer m.Close()

	// Deliver live relay peers update (zero SQLite peer rows!).
	_, _ = m.Update(relayPeersUpdatedMsg{
		peers: []remote.RelayPeerInfo{
			{
				TunnelID:   "tunMini1234",
				PeerID:     "p_mini",
				Name:       "mac-mini",
				DXHVersion: "0.2.88",
				Harnesses:  []core.Harness{core.HarnessClaude, core.HarnessCodex},
			},
		},
	})

	// 1. Resolved peer record uses dxh-relay://<tunnelID>.
	rec, ok := m.resolvePeerRecord("mac-mini")
	if !ok {
		t.Fatal("expected relay peer mac-mini to resolve")
	}
	if rec.URL != peer.FormatRelayPeerURL("tunMini1234") || rec.ID != "p_mini" {
		t.Fatalf("unexpected resolved relay peer record: %+v", rec)
	}

	// 2. /fork @ autocomplete includes @mac-mini with human-readable "via relay" description.
	active, _, _, opts := m.slashArgDropdown("/fork @")
	if !active || len(opts) == 0 {
		t.Fatalf("expected /fork @ autocomplete options, got active=%v opts=%+v", active, opts)
	}
	if opts[0].Value != "@mac-mini" || !strings.Contains(opts[0].Desc, "via relay") {
		t.Fatalf("unexpected /fork @ option: %+v", opts[0])
	}

	// 3. /fork modal target pills include mac-mini alongside local.
	_ = m.openForkModal("", nil, t.TempDir())
	foundModalPeer := false
	for _, name := range m.newPeerNames {
		if name == "mac-mini" {
			foundModalPeer = true
			break
		}
	}
	if !foundModalPeer {
		t.Fatalf("expected mac-mini in fork modal targets, got %v", m.newPeerNames)
	}

	// 4. /peer list renders live relay peer cleanly.
	_, _ = m.handlePeerCommand("list")
	if m.peerCard == nil || !m.peerCard.Visible {
		t.Fatal("expected /peer list card to be visible")
	}
	joined := strings.Join(m.peerCard.Lines, "\n")
	if !strings.Contains(joined, "@mac-mini") || !strings.Contains(joined, "via relay") {
		t.Fatalf("expected /peer list to mention @mac-mini via relay, got:\n%s", joined)
	}

	// 5. /peer remove on a live relay peer explains it's not stored locally.
	_, _ = m.handlePeerCommand("remove mac-mini")
	if m.peerCard == nil || !strings.Contains(m.peerCard.Err, "live relay peer") {
		t.Fatalf("expected helpful error on /peer remove relay peer, got %+v", m.peerCard)
	}

	// 6. Adding a saved direct SQLite peer with the same name keeps BOTH selectable
	// (@mac-mini via relay, @mac-mini-direct via direct) and prevents accidental silent deletion.
	if err := st.CreatePeer(store.PeerRecord{
		ID:            "p_direct_mini",
		Name:          "mac-mini",
		URL:           "http://100.64.1.2:8790",
		OutboundToken: "tok-direct",
	}); err != nil {
		t.Fatalf("CreatePeer: %v", err)
	}
	directRec, ok := m.resolvePeerRecord("mac-mini-direct")
	if !ok || directRec.ID != "p_direct_mini" || directRec.URL != "http://100.64.1.2:8790" {
		t.Fatalf("expected shadowed direct peer to remain selectable as mac-mini-direct, got ok=%v rec=%+v", ok, directRec)
	}
	_, _ = m.handlePeerCommand("remove mac-mini")
	if m.peerCard == nil || !strings.Contains(m.peerCard.Err, "mac-mini-direct") {
		t.Fatalf("expected /peer remove mac-mini to guard shadowed direct peer, got %+v", m.peerCard)
	}
	// Verify fork modal pins the peer record at open time so a later roster swap cannot divert submit.
	_ = m.openForkModal("", nil, t.TempDir())
	if len(m.newPeerRecords) < 2 || m.newPeerRecords[1].URL != peer.FormatRelayPeerURL("tunMini1234") {
		t.Fatalf("expected pinned relay peer record in modal, got %+v", m.newPeerRecords)
	}
	m.relayPeers = []remote.RelayPeerInfo{{TunnelID: "tunOther9999", PeerID: "relay:tunOther9999", Name: "mac-mini"}}
	if m.newPeerRecords[1].URL != peer.FormatRelayPeerURL("tunMini1234") {
		t.Fatalf("pinned modal peer record should not mutate when relay roster changes: %+v", m.newPeerRecords[1])
	}
}
