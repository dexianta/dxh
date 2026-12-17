package remote

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

func TestWorkspaceIsolationAndPairing(t *testing.T) {
	auth := map[string]string{}
	newKey := func() string {
		key, line, err := NewWorkspaceKey()
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Fields(line)
		auth[parts[0]] = parts[1]
		return key
	}
	a, b := newKey(), newKey()
	srv := NewServer(ServerConfig{WorkspaceAuth: auth, HostToken: "legacy"})
	defer srv.Close()
	server := httptest.NewServer(srv.Handler())
	defer server.Close()
	if _, err := ProbeServer(context.Background(), server.URL, a, false); err != nil {
		t.Fatal(err)
	}
	_, phone, _ := splitWorkspaceKey(a, server.URL)
	for _, tok := range []string{"", phone, DeriveRelayAuthToken(phone), "dxw1_invalid"} {
		if _, err := ProbeServer(context.Background(), server.URL, tok, false); err == nil {
			t.Fatal("invalid host token accepted")
		}
	}
	if _, _, err := splitWorkspaceKey(a, "http://example.org"); err == nil {
		t.Fatal("accepted cleartext")
	}
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	mgr, err := manager.New(st, "")
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	if _, err = mgr.CreateTask("private title", core.HarnessAgy, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	start := func(key string) *Agent {
		ag, err := StartAgent(mgr, AgentConfig{ServerURL: server.URL, HostToken: key, PeerName: "mini"})
		if err != nil {
			t.Fatal(err)
		}
		return ag
	}
	one := start(a)
	defer one.Stop()
	two := start(a)
	defer two.Stop()
	other := start(b)
	defer other.Stop()
	legacy := start("legacy")
	defer legacy.Stop()
	read := func(token string) []workspacePacket {
		req, _ := http.NewRequest("GET", server.URL+"/api/workspace", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode == 401 {
			return nil
		}
		body, _ := io.ReadAll(resp.Body)
		if strings.Contains(string(body), "private title") || strings.Contains(string(body), phone) {
			t.Fatal("plaintext in directory")
		}
		var packets []workspacePacket
		if err = json.Unmarshal(body, &packets); err != nil {
			t.Fatal(err)
		}
		return packets
	}
	wait := func(ok func() bool) {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for !ok() {
			if time.Now().After(until) {
				t.Fatal("workspace state did not converge")
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	dir := DeriveRelayAuthToken(phone)
	_, otherPhone, _ := splitWorkspaceKey(b, server.URL)
	wait(func() bool {
		return len(read(dir)) == 2 && len(read(DeriveRelayAuthToken(otherPhone))) == 1 && legacy.Status().Connected && len(one.RelayPeers()) == 1
	})
	if one.Status().WorkspaceURL != server.URL+"/#workspace="+phone || one.Status().WorkspaceURL != two.Status().WorkspaceURL || legacy.Status().WorkspaceURL != "" {
		t.Fatal("incorrect pairing URL")
	}
	if one.RelayPeers()[0].TunnelID != two.Status().TunnelID || len(other.RelayPeers()) != 0 || len(legacy.RelayPeers()) != 0 {
		t.Fatal("peer scope leaked")
	}
	if len(read(DeriveRelayAuthToken(one.CurrentIdentity().ClientSecret))) != 0 {
		t.Fatal("single host can enumerate")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if c, err := one.DialPeerConn(ctx, other.Status().TunnelID); err == nil {
		c.Close()
		t.Fatal("cross-workspace bridge accepted")
	}
	check := func() bool {
		packets := read(dir)
		if len(packets) != 2 {
			return false
		}
		for _, p := range packets {
			if _, err := DecryptE2E(DeriveE2EKey(otherPhone), p.IV, p.CT); err == nil {
				t.Fatal("foreign key decrypted snapshot")
			}
			data, err := DecryptE2E(DeriveE2EKey(phone), p.IV, p.CT)
			if err != nil {
				t.Fatal(err)
			}
			var snap workspaceSnapshot
			if err = json.Unmarshal(data, &snap); err != nil {
				t.Fatal(err)
			}
			if !p.Online || p.OfflineSince != nil || p.TunnelID != snap.TunnelID ||
				len(snap.Sessions) == 0 || snap.SessionCount != len(snap.Sessions) || snap.Sessions[0].Name != "private title" {
				t.Fatal("missing host/session")
			}
			if snap.TunnelID == one.Status().TunnelID && snap.Secret != one.CurrentIdentity().ClientSecret {
				return false
			}
		}
		return true
	}
	wait(check)
	if _, err = one.Rotate(); err != nil {
		t.Fatal(err)
	}
	wait(check)
	two.StopKeepingLink()
	wait(func() bool {
		for _, p := range read(dir) {
			if p.TunnelID == two.CurrentIdentity().TunnelID {
				return !p.Online && p.OfflineSince != nil && !p.OfflineSince.IsZero()
			}
		}
		return false
	})
}

func TestWorkspacePresenceChangesInvalidateDirectory(t *testing.T) {
	token := strings.Repeat("x", 43)
	s := NewServer(ServerConfig{WorkspaceAuth: map[string]string{"host": token}})
	defer s.Close()
	// The host cannot set its presence or disconnection time in its packet.
	fake := time.Unix(1, 0)
	h := &tunnel{
		id: "machine", workspace: token, hostOnline: true,
		hostSendQ: newBoundedQueue(defaultQueueMaxFrames, defaultQueueMaxBytes),
		snapshot:  &workspacePacket{TunnelID: "machine", IV: "opaque", OfflineSince: &fake},
	}
	s.mu.Lock()
	s.tunnels[h.id] = h
	s.mu.Unlock()
	get := func(tag string, want int) (string, workspacePacket) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/workspace", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("If-None-Match", tag)
		w := httptest.NewRecorder()
		s.handleWorkspace(w, r)
		if w.Code != want || w.Header().Get("ETag") == "" {
			t.Fatalf("GET workspace status %d, want %d with ETag", w.Code, want)
		}
		if want == http.StatusNotModified {
			if w.Body.Len() != 0 || w.Header().Get("ETag") != tag {
				t.Fatal("invalid unchanged directory response")
			}
			return tag, workspacePacket{}
		}
		var packets []workspacePacket
		if err := json.Unmarshal(w.Body.Bytes(), &packets); err != nil || len(packets) != 1 {
			t.Fatalf("expected one host: %v", err)
		}
		return w.Header().Get("ETag"), packets[0]
	}
	tag, p := get("", http.StatusOK)
	if !p.Online || p.OfflineSince != nil {
		t.Fatal("online host reported a disconnect")
	}
	get(tag, http.StatusNotModified)
	now := time.Now().UTC()
	for _, since := range []time.Time{now.Add(-time.Minute), now} {
		s.mu.Lock()
		h.hostOnline = false
		h.hostOfflineAt = since
		s.mu.Unlock()
		tag, p = get(tag, http.StatusOK)
		if p.Online || p.OfflineSince == nil || !p.OfflineSince.Equal(since) {
			t.Fatal("disconnect time did not come from relay")
		}
		get(tag, http.StatusNotModified)
	}
}
