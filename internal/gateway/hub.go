package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/dexianta/dxh/internal/remote"
)

// All membership changes and routing decisions are serialized. No network I/O
// occurs under mu. A superseded host cannot address its replacement's clients.
type hub struct {
	mu          sync.Mutex
	online      map[string]*liveHost
	dataVersion int
}
type liveHost struct {
	*socket
	id, uid string
	clients map[string]*liveClient
}
type liveClient struct {
	*socket
	sid     string
	expires int64
}
type socket struct {
	conn   *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	out    chan []byte
	queued atomic.Int64
}

func (s *Server) accept(w http.ResponseWriter, r *http.Request, limit int64) *socket {
	// Origin is matched against the configured public origin, never the proxy's Host.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return nil
	}
	conn.SetReadLimit(limit)
	ctx, cancel := context.WithCancel(s.ctx)
	return &socket{conn: conn, ctx: ctx, cancel: cancel, out: make(chan []byte, 64)}
}

func (p *socket) close() { p.cancel(); p.conn.CloseNow() }

func (p *socket) send(data []byte) {
	if p.ctx.Err() != nil {
		return
	}
	if p.queued.Add(int64(len(data))) <= 16<<20 {
		select {
		case p.out <- data:
			return
		default:
		}
	}
	// Drop the slow socket, never silently discard an ordered command.
	p.cancel()
}
func (p *socket) envelope(env remote.HostEnvelope) {
	b, err := json.Marshal(env)
	if err == nil {
		p.send(b)
	}
}

func (p *socket) writeLoop(heartbeat func()) {
	defer p.cancel()
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case b := <-p.out:
			p.queued.Add(-int64(len(b)))
			ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
			err := p.conn.Write(ctx, websocket.MessageText, b)
			cancel()
			if err != nil {
				return
			}
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
			err := p.conn.Ping(ctx)
			cancel()
			if err != nil {
				return
			}
			if heartbeat != nil {
				heartbeat()
			}
		}
	}
}

func (s *Server) hostWS(w http.ResponseWriter, r *http.Request) {
	if len(r.Header.Values("Origin")) > 0 && !s.sameOrigin(r) {
		reject(w, 403)
		return
	}
	host, err := s.hostAuth(r)
	if err != nil {
		reject(w, 401)
		return
	}
	p := s.accept(w, r, remote.MaxHostFrameBytes)
	if p == nil {
		return
	}
	defer p.close()
	ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
	_, data, err := p.conn.Read(ctx)
	cancel()
	var reg remote.HostEnvelope
	if err != nil || json.Unmarshal(data, &reg) != nil || reg.Type != "register" || reg.Protocol != remote.ProtocolVersion {
		return
	}
	h := &liveHost{socket: p, id: host.ID, uid: host.UserID, clients: make(map[string]*liveClient)}
	harnesses := []byte("[]")
	if len(reg.Harnesses) > 0 {
		harnesses, _ = json.Marshal(reg.Harnesses)
	}
	s.mu.Lock()
	res, err := s.store.db.Exec(`UPDATE gateway_hosts SET dxh_version=?,harnesses_json=?,last_seen_at=?
 WHERE id=? AND revoked_at IS NULL AND user_id IN (SELECT id FROM gateway_users WHERE status='active')`, reg.DXHVersion, string(harnesses), now(), h.id)
	if err != nil {
		s.mu.Unlock()
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		s.mu.Unlock()
		return
	}
	if old := s.online[h.id]; old != nil {
		s.dropHost(old)
	}
	s.online[h.id] = h
	h.envelope(remote.HostEnvelope{Type: "registered", Protocol: remote.ProtocolVersion, TunnelID: h.id})
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.dropHost(h); s.mu.Unlock() }()
	go p.writeLoop(func() {
		_, _ = s.store.db.Exec("UPDATE gateway_hosts SET last_seen_at=? WHERE id=? AND revoked_at IS NULL", now(), h.id)
	})
	for {
		_, b, err := p.conn.Read(p.ctx)
		if err != nil {
			return
		}
		var env remote.HostEnvelope
		if json.Unmarshal(b, &env) != nil {
			continue
		}
		// A server stop leaves the administrative enrollment intact.
		if env.Type == "revoke" {
			return
		}
		s.mu.Lock()
		if s.online[h.id] != h {
			s.mu.Unlock()
			return
		}
		switch env.Type {
		case "relay":
			for id, c := range h.clients {
				if c.expires <= now() {
					h.detach(id)
					continue
				}
				if (env.ClientID == "" || env.ClientID == id) && len(env.Payload) > 0 {
					c.send(env.Payload)
				}
			}
		case "revoke_client":
			h.detach(env.ClientID)
		case "ping":
			h.envelope(remote.HostEnvelope{Type: "pong"})
		}
		s.mu.Unlock()
	}
}

func (s *Server) owned(id, uid string) bool {
	var n int
	return s.store.db.QueryRow("SELECT 1 FROM gateway_hosts WHERE id=? AND user_id=? AND revoked_at IS NULL", id, uid).Scan(&n) == nil
}

func (s *Server) clientWS(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) {
		reject(w, 403)
		return
	}
	a, err := s.session(r)
	if err != nil {
		reject(w, 401)
		return
	}
	id := r.URL.Query().Get("host")
	if !s.owned(id, a.User.ID) {
		reject(w, 403)
		return
	}
	s.mu.Lock()
	h := s.online[id]
	available := h != nil && h.uid == a.User.ID && len(h.clients) < 32
	s.mu.Unlock()
	if !available {
		reject(w, 503)
		return
	}
	p := s.accept(w, r, remote.MaxClientFrameBytes)
	if p == nil {
		return
	}
	defer p.close()
	cid := token()
	c := &liveClient{socket: p, sid: a.ID, expires: a.expires}
	s.mu.Lock()
	if s.online[id] != h || len(h.clients) >= 32 || !s.validHost(h) || !s.validClient(h, c) {
		s.mu.Unlock()
		return
	}
	h.clients[cid] = c
	h.envelope(remote.HostEnvelope{Type: "client_joined", ClientID: cid, ClientCount: len(h.clients), E2E: false})
	s.mu.Unlock()
	defer func() { s.mu.Lock(); h.detach(cid); s.mu.Unlock() }()
	go p.writeLoop(nil)
	for {
		_, b, err := p.conn.Read(p.ctx)
		if err != nil {
			return
		}
		if !json.Valid(b) {
			continue
		}
		frame, err := json.Marshal(remote.HostEnvelope{Type: "relay", ClientID: cid, Payload: b})
		if err != nil {
			continue
		}
		s.mu.Lock()
		if h.clients[cid] != c || c.expires <= now() {
			s.mu.Unlock()
			return
		}
		h.send(frame)
		s.mu.Unlock()
	}
}

func (h *liveHost) detach(id string) {
	if c := h.clients[id]; c != nil {
		delete(h.clients, id)
		c.cancel()
		h.envelope(remote.HostEnvelope{Type: "client_left", ClientID: id, ClientCount: len(h.clients)})
	}
}

func (s *Server) dropHost(h *liveHost) {
	if s.online[h.id] != h {
		return
	}
	delete(s.online, h.id)
	h.cancel()
	for id, c := range h.clients {
		delete(h.clients, id)
		c.cancel()
	}
}

// RevokeUser forces a fresh login and drops the user's active transports.
// As with CLI user revoke, enrolled hosts can reconnect unless disabled.
func (s *Server) RevokeUser(uid string) error {
	err := s.store.changeUser("id", uid, "revoke")
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.online {
		if h.uid == uid {
			s.dropHost(h)
		}
	}
	return err
}

func (s *Server) RevokeHost(id string) error {
	err := s.store.RevokeHost(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.online[id]; h != nil {
		s.dropHost(h)
	}
	return err
}

func (s *Server) RevokeSession(sid string) error {
	_, err := s.store.db.Exec("UPDATE gateway_sessions SET revoked_at=? WHERE id=? AND revoked_at IS NULL", now(), sid)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.online {
		for id, c := range h.clients {
			if c.sid == sid {
				h.detach(id)
			}
		}
	}
	return err
}

func (s *Server) validHost(h *liveHost) bool {
	var n int
	return s.store.db.QueryRow(`SELECT 1 FROM gateway_hosts h JOIN gateway_users u ON h.user_id=u.id
 WHERE h.id=? AND h.user_id=? AND h.revoked_at IS NULL AND u.status='active'`, h.id, h.uid).Scan(&n) == nil
}

func (s *Server) validClient(h *liveHost, c *liveClient) bool {
	var n int
	return s.store.db.QueryRow("SELECT 1 FROM gateway_sessions WHERE id=? AND user_id=? AND revoked_at IS NULL AND expires_at>?", c.sid, h.uid, now()).Scan(&n) == nil
}

// Sync forces a full check on SIGHUP and periodically, including session expiry.
func (s *Server) Sync() { s.syncChanges(true) }

func (s *Server) syncChanges(force bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.online) == 0 {
		return
	}
	// The store uses a single connection, so data_version tracks out-of-process
	// commits without scanning all connected sessions on every HTTP request.
	var version int
	if err := s.store.db.QueryRow("PRAGMA data_version").Scan(&version); err == nil {
		if !force && version == s.dataVersion {
			return
		}
		s.dataVersion = version
	}
	for _, h := range s.online {
		if !s.validHost(h) {
			s.dropHost(h)
			continue
		}
		for id, c := range h.clients {
			if !s.validClient(h, c) {
				h.detach(id)
			}
		}
	}
}
