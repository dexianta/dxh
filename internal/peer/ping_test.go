package peer

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/store"
)

// TestPingPeers: every registered peer is pinged (an inbound-only one is reported, not
// dialled), a peer that answers gives its version and has its last-seen time recorded, and a
// named peer that doesn't exist is an error.
func TestPingPeers(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(InfoResponse{DXHVersion: "v0.2.81"})
	}))
	defer up.Close()
	for _, p := range []store.PeerRecord{
		{ID: "a", Name: "mini", URL: up.URL, OutboundToken: "t", CreatedAt: time.Now()},
		{ID: "b", Name: "phone", CreatedAt: time.Now()},
		{ID: "c", Name: "gone", URL: "http://127.0.0.1:1", OutboundToken: "t", CreatedAt: time.Now()},
	} {
		if err := st.CreatePeer(p); err != nil {
			t.Fatal(err)
		}
	}
	results, err := PingPeers(st, "")
	if err != nil || len(results) != 3 {
		t.Fatalf("want 3 results, got %d (%v)", len(results), err)
	}
	byName := map[string]PingResult{}
	for _, r := range results {
		byName[r.Peer.Name] = r
	}
	if r := byName["mini"]; r.Err != nil || r.Version != "0.2.81" {
		t.Fatalf("mini: %+v", r)
	}
	if r := byName["phone"]; !r.InboundOnly() || r.Err != nil {
		t.Fatalf("phone should be inbound-only, got %+v", r)
	}
	if r := byName["gone"]; r.Err == nil {
		t.Fatal("an unreachable peer should report its error")
	}
	if p, _ := st.GetPeerByName("mini"); p == nil || p.LastSeenAt.IsZero() {
		t.Fatal("a peer that answered should have its last-seen time recorded")
	}
	if _, err := PingPeers(st, "nobody"); err == nil {
		t.Fatal("pinging a peer that isn't registered should fail")
	}
}
