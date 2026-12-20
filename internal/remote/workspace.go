package remote

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// The enrollment key stays on the computers. The relay sees only two independent
// verifiers. A phone can read the directory but cannot register a computer.
func workspaceDerived(key, purpose string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte("dxh-workspace-v1/" + purpose))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// NewWorkspaceKey returns a personal setup key and the corresponding private
// relay file entry. Neither bearer in that entry can decrypt a snapshot.
func NewWorkspaceKey() (key, verifier string, err error) {
	raw, err := core.RandomToken(32)
	if err != nil {
		return "", "", err
	}
	key = "dxw1_" + raw
	host := workspaceDerived(key, "host")
	directory := DeriveRelayAuthToken(workspaceDerived(key, "phone"))
	return key, host + " " + directory, nil
}

func IsWorkspaceKey(key string) bool { return strings.HasPrefix(key, "dxw1_") }

// WorkspaceVerifiers validates a dxw1_... personal workspace key and returns the
// (hostBearer, phoneDirectoryBearer) verifier pair used by the relay.
func WorkspaceVerifiers(key string) (hostVerifier, directoryVerifier string, err error) {
	key = strings.TrimSpace(key)
	if !IsWorkspaceKey(key) {
		return "", "", errors.New("invalid workspace key")
	}
	raw, e := base64.RawURLEncoding.Strict().DecodeString(key[5:])
	if e != nil || len(raw) != 32 {
		return "", "", errors.New("invalid workspace key")
	}
	return workspaceDerived(key, "host"), DeriveRelayAuthToken(workspaceDerived(key, "phone")), nil
}

func splitWorkspaceKey(key, server string) (host, phone string, err error) {
	key = strings.TrimSpace(key)
	if !IsWorkspaceKey(key) {
		return key, "", nil
	}
	raw, e := base64.RawURLEncoding.Strict().DecodeString(key[5:])
	if e != nil || len(raw) != 32 {
		return "", "", errors.New("invalid workspace key")
	}
	u, e := url.Parse(relayHTTPBase(server))
	if e != nil || u.Host == "" || (u.Scheme != "https" && !isLoopbackHost(u.Hostname())) {
		return "", "", errors.New("workspace pairing requires an HTTPS relay or localhost")
	}
	return workspaceDerived(key, "host"), workspaceDerived(key, "phone"), nil
}

type workspacePacket struct {
	TunnelID     string     `json:"tunnel_id"`
	IV           string     `json:"iv"`
	CT           string     `json:"ct"`
	Online       bool       `json:"online"`
	OfflineSince *time.Time `json:"offline_since,omitempty"`
}

type workspaceSnapshot struct {
	TunnelID     string           `json:"tunnel_id"`
	Secret       string           `json:"secret"`
	Name         string           `json:"name"`
	Sessions     []SessionSummary `json:"sessions"`
	SessionCount int              `json:"session_count"`
}

// Only the encrypted snapshot is held by the relay. Full conversations and
// actions continue over the selected machine's existing encrypted channel.
func (a *Agent) publishWorkspace(q *boundedQueue, previous *[32]byte) {
	if a.workspacePhone == "" || q == nil {
		return
	}
	sessions, _ := a.buildSessionList()
	a.mu.RLock()
	snap := workspaceSnapshot{
		TunnelID: a.tunnelID, Secret: a.clientSecret, Name: a.hostName,
		Sessions: sessions, SessionCount: len(sessions),
	}
	a.mu.RUnlock()
	for {
		data, err := json.Marshal(snap)
		if err != nil {
			return
		}
		if len(data) > 384<<10 && len(snap.Sessions) > 0 {
			snap.Sessions = snap.Sessions[:len(snap.Sessions)*3/4]
			continue
		}
		// A fresh nonce would invalidate every phone's conditional GET even
		// when the session list is unchanged. The digest stays on the computer.
		digest := sha256.Sum256(data)
		if previous != nil && *previous == digest {
			return
		}
		iv, ct, err := EncryptE2E(DeriveE2EKey(a.workspacePhone), data)
		if err != nil {
			return
		}
		packet := &workspacePacket{TunnelID: snap.TunnelID, IV: iv, CT: ct}
		if q.PushJSON(HostEnvelope{Type: "workspace_snapshot", Workspace: packet}, "") && previous != nil {
			*previous = digest
		}
		return
	}
}

func (s *Server) storeWorkspace(t *tunnel, q *boundedQueue, p *workspacePacket) {
	if p == nil || p.TunnelID != t.id || len(p.CT) > 540<<10 || len(p.IV) != 16 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tunnels[t.id] == t && t.hostSendQ == q && t.workspace != "" {
		t.snapshot = p
	}
}

func (s *Server) handleWorkspace(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token := bearerToken(r)
	if len(token) != 43 || !s.hasWorkspaceDirectory(token) {
		http.Error(w, "invalid pairing", 401)
		return
	}
	release, ok := acquirePending(s.statusSem)
	if !ok {
		http.Error(w, "busy", 429)
		return
	}
	defer release()
	packets := []workspacePacket{}
	s.mu.Lock()
	for _, t := range s.tunnels {
		if t.workspace == "" || !hmac.Equal([]byte(token), []byte(t.workspace)) {
			continue
		}
		if t.hostOnline && time.Since(t.lastSnapshotRequest) > 5*time.Second {
			t.hostSendQ.PushJSON(HostEnvelope{Type: "workspace_refresh"}, "workspace_refresh")
			t.lastSnapshotRequest = time.Now()
		}
		if t.snapshot != nil {
			p := *t.snapshot
			p.Online = t.hostOnline
			p.OfflineSince = nil
			if !p.Online && !t.hostOfflineAt.IsZero() {
				since := t.hostOfflineAt.UTC()
				p.OfflineSince = &since
			}
			packets = append(packets, p)
		}
	}
	s.mu.Unlock()
	// Include presence in the revision even if the encrypted data has not changed.
	sort.Slice(packets, func(i, j int) bool { return packets[i].TunnelID < packets[j].TunnelID })
	revision := sha256.New()
	for _, p := range packets {
		revision.Write([]byte(p.TunnelID + "." + p.IV))
		if p.Online {
			revision.Write([]byte{1})
		} else {
			revision.Write([]byte{0})
			if p.OfflineSince != nil {
				revision.Write([]byte(p.OfflineSince.Format(time.RFC3339Nano)))
			}
		}
	}
	tag := `"` + base64.RawURLEncoding.EncodeToString(revision.Sum(nil)) + `"`
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(packets)
}
