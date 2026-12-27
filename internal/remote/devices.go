package remote

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dexianta/dxh/internal/core"
)

// DeviceDirectory is the relay's durable membership list. It belongs to one
// Server and is guarded by Server.mu. It holds no QR, owner or device secrets.
// Static workspace-file entries and phone-created groups use separate scopes.
type DeviceDirectory struct {
	path      string
	Revisions map[string]uint64       `json:"revisions"`
	Devices   map[string]deviceRecord `json:"devices"`
}

type deviceRecord struct {
	Owner string `json:"owner_digest"`
	Key   string `json:"device_digest"`
	Name  string `json:"name"`
}

// DeviceSummary is visible only to the owner and approved workspace members.
type DeviceSummary struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Online bool   `json:"online"`
}

type deviceOffer struct {
	owner, key string
	expires    time.Time
}

const devicePrefix = "phone:"

func deviceDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func validDeviceToken(v string) bool {
	if len(v) != 43 {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(v)
	return err == nil && len(raw) == 32
}

// OpenDeviceDirectory opens a private file for a single relay process.
func OpenDeviceDirectory(path string) (*DeviceDirectory, error) {
	d := &DeviceDirectory{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		d.Revisions = make(map[string]uint64)
		d.Devices = make(map[string]deviceRecord)
		return d, d.save()
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, d); err != nil || d.Devices == nil || d.Revisions == nil {
		return nil, errors.New("invalid device directory")
	}
	for id, r := range d.Devices {
		if !ValidTunnelID(id) || !validDeviceToken(r.Owner) || !validDeviceToken(r.Key) || d.Revisions[r.Owner] == 0 {
			return nil, errors.New("invalid device entry")
		}
	}
	return d, nil
}

func (d *DeviceDirectory) save() error {
	f, err := os.CreateTemp(filepath.Dir(d.path), ".dxh-devices-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = json.NewEncoder(f).Encode(d); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), d.path)
}

func (d *DeviceDirectory) set(id string, entry deviceRecord) error {
	old, exists := d.Devices[id]
	if entry.Owner == "" {
		delete(d.Devices, id)
	} else {
		d.Devices[id] = entry
	}
	owner := entry.Owner
	if owner == "" {
		owner = old.Owner
	}
	previous := d.Revisions[owner]
	d.Revisions[owner] = previous + 1
	// Drop the revision when the last computer leaves. A future enrollment
	// creates a new workspace without retaining an empty account indefinitely.
	if entry.Owner == "" {
		delete(d.Revisions, owner)
		for _, r := range d.Devices {
			if r.Owner == owner {
				d.Revisions[owner] = previous + 1
				break
			}
		}
	}
	if err := d.save(); err != nil {
		if previous == 0 {
			delete(d.Revisions, owner)
		} else {
			d.Revisions[owner] = previous
		}
		if exists {
			d.Devices[id] = old
		} else {
			delete(d.Devices, id)
		}
		return err
	}
	return nil
}

// updateDeviceLocked serializes disk writes with deviceWriteMu while leaving
// relay traffic free to read the last committed directory under s.mu.
// The caller holds both locks. This method returns with both locks held.
func (s *Server) updateDeviceLocked(id string, entry deviceRecord) error {
	d := s.cfg.Devices
	next := DeviceDirectory{path: d.path, Revisions: maps.Clone(d.Revisions), Devices: maps.Clone(d.Devices)}
	s.deviceWriteID = id
	s.mu.Unlock()
	err := next.set(id, entry)
	s.mu.Lock()
	s.deviceWriteID = ""
	if err == nil {
		d.Devices, d.Revisions = next.Devices, next.Revisions
	}
	return err
}

func (s *Server) devicesEnabled() bool {
	return s.cfg.Devices != nil && !s.cfg.IsolateHosts && s.isOpenRelay()
}

func (s *Server) membersLocked(scope string) []DeviceSummary {
	out := []DeviceSummary{}
	if !s.devicesEnabled() || !strings.HasPrefix(scope, devicePrefix) {
		return nil
	}
	for id, r := range s.cfg.Devices.Devices {
		if devicePrefix+r.Owner != scope {
			continue
		}
		t := s.tunnels[id]
		online := t != nil && t.hostOnline && t.workspace == scope
		name := r.Name
		if online && t.resolvedPeerName != "" {
			name = t.resolvedPeerName
		}
		out = append(out, DeviceSummary{ID: id, Name: name, Online: online})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Only the live host can offer itself, following a phone's encrypted approval.
// Its offer is bound to the digest of that phone's per-relay owner credential.
func (s *Server) offerDevice(t *tunnel, q *boundedQueue, msg HostEnvelope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.devicesEnabled() || t.hostSendQ != q || !t.hostOnline || t.workspace != "" || !t.deviceCapable || !validDeviceToken(msg.DeviceOwner) || !validDeviceToken(msg.DeviceKey) {
		return
	}
	t.offer = deviceOffer{msg.DeviceOwner, deviceDigest(msg.DeviceKey), time.Now().Add(time.Minute)}
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ownerKey := bearerToken(r)
	if !s.devicesEnabled() || !validDeviceToken(ownerKey) {
		http.Error(w, "phone workspaces unavailable", 403)
		return
	}
	release, ok := acquirePending(s.deviceSem)
	if !ok {
		http.Error(w, "busy", 429)
		return
	}
	defer release()
	var req struct {
		Action string `json:"action"`
		ID     string `json:"id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil || (req.Action != "list" && !ValidTunnelID(req.ID)) {
		http.Error(w, "invalid request", 400)
		return
	}
	owner := deviceDigest(ownerKey)
	scope := devicePrefix + owner
	mutating := req.Action == "add" || req.Action == "remove"
	if mutating {
		if !s.deviceLimiter.allow(s.clientIP(r), time.Now()) {
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		s.deviceWriteMu.Lock()
		if r.Context().Err() != nil {
			s.deviceWriteMu.Unlock()
			return
		}
	}
	s.mu.Lock()
	status, message := s.changeDeviceLocked(req.Action, req.ID, owner)
	revision := s.cfg.Devices.Revisions[owner]
	var members []DeviceSummary
	if status == 200 {
		members = s.membersLocked(scope)
	}
	s.mu.Unlock()
	if mutating {
		s.deviceWriteMu.Unlock()
	}
	if status != 200 {
		http.Error(w, message, status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(struct {
		Revision uint64          `json:"revision"`
		Members  []DeviceSummary `json:"members"`
	}{revision, members})
}

func (s *Server) changeDeviceLocked(action, id, owner string) (int, string) {
	scope := devicePrefix + owner
	d := s.cfg.Devices
	t := s.tunnels[id]
	entry, exists := d.Devices[id]
	switch action {
	case "list":
	case "add":
		if exists && entry.Owner == owner {
			break
		}
		if exists || t == nil || !t.hostOnline || t.offer.owner != owner || time.Now().After(t.offer.expires) {
			return 409, "waiting for this computer's approval"
		}
		if len(d.Devices) >= 4096 || len(s.membersLocked(scope)) >= 32 {
			return 429, "device limit reached"
		}
		rec := deviceRecord{Owner: owner, Key: t.offer.key, Name: sanitizeRelayPeerName(t.peerName, t.hostName)}
		if err := s.updateDeviceLocked(id, rec); err != nil {
			return 500, "cannot save membership"
		}
		t.offer = deviceOffer{}
		t.enrolledKey = rec.Key
		// A fresh registration proves possession of this device's credential.
		s.previews.UnregisterOwner(id)
		if t.hostCancel != nil {
			t.hostCancel()
		}
		s.broadcastPeersLocked(scope)
	case "remove":
		if !exists || entry.Owner != owner {
			return 404, "unknown device"
		}
		if err := s.updateDeviceLocked(id, deviceRecord{}); err != nil {
			return 500, "cannot save membership"
		}
		if t != nil && t.workspace == scope {
			t.workspace = ""
			t.offer = deviceOffer{}
			t.enrolledKey = ""
			t.bridgeSecret = ""
			t.hostOnline = false
			s.previews.UnregisterOwner(id)
			if t.hostCancel != nil {
				t.hostCancel()
			}
		}
		s.broadcastPeersLocked(scope)
	default:
		return 400, "unknown action"
	}
	return 200, ""
}

// prepareDevice is reached only from an authenticated, encrypted phone action.
// The per-registration challenge prevents an old approval being replayed.
func (a *Agent) prepareDevice(clientID string, msg ClientEnvelope) {
	if a.cfg.OnIdentity == nil || !validDeviceToken(msg.DeviceOwner) {
		return
	}
	key, err := core.RandomToken(32)
	if err != nil {
		return
	}
	a.identityMu.Lock()
	defer a.identityMu.Unlock()
	a.mu.RLock()
	a.connMu.Lock()
	q := a.wsSendQ
	_, paired := a.clientTasks[clientID]
	valid := paired && !a.stopping && q != nil && a.deviceChallenge != "" &&
		msg.DeviceChallenge == a.deviceChallenge && a.status.Connected && !a.relayPeerHub
	id := a.currentIdentityLocked()
	a.connMu.Unlock()
	a.mu.RUnlock()
	if !valid {
		return
	}
	// A retry uses the same key if the previous offer may have reached the relay.
	if id.DeviceKey == "" {
		id.DeviceKey = key
		id.DeviceRelay = a.cfg.ServerURL
	}
	if err := a.cfg.OnIdentity(id); err != nil {
		// Keep the challenge valid so the phone can retry after storage recovers.
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.connMu.Lock()
	defer a.connMu.Unlock()
	_, paired = a.clientTasks[clientID]
	if !paired || a.stopping || a.wsSendQ != q || a.deviceChallenge != msg.DeviceChallenge {
		return
	}
	a.deviceKey = id.DeviceKey
	if q.PushJSON(HostEnvelope{Type: "device_offer", DeviceOwner: msg.DeviceOwner, DeviceKey: id.DeviceKey}, "") {
		a.deviceChallenge, _ = core.RandomToken(32)
	}
}
