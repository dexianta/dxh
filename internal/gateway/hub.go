package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/remote"
)

// All membership changes and routing decisions are serialized. No network I/O
// occurs under mu. A superseded host cannot address its replacement's clients.
type hub struct {
	mu          sync.Mutex
	online      map[string]*liveHost
	direct      map[string]*liveDirectClient
	closing     bool
	pendingAuth chan struct{}
	dataVersion int
}
type liveDirectClient struct {
	uid      string
	sid      string
	expires  int64
	cancel   context.CancelFunc
	revokeCh chan string
}

func (c *liveDirectClient) disconnect(reason string) {
	if reason == "" {
		c.cancel()
		return
	}
	select {
	case c.revokeCh <- reason:
	default:
	}
}

type liveHost struct {
	*socket
	id, uid, name string
	shared        bool
	clients       map[string]*liveClient
	lastActiveSig string
	knownActive   map[string]bool
}
type liveClient struct {
	*socket
	revokeCh     chan string
	uid          string
	sid          string
	expires      int64
	hostInFlight int // protected by hub.mu, including writer callbacks
	leftPending  bool
}
type outItem struct {
	data   []byte
	onSent func()
}
type socket struct {
	conn     *websocket.Conn
	ctx      context.Context
	cancel   context.CancelFunc
	ctrl     chan outItem
	out      chan outItem
	maxBytes int64
	queued   atomic.Int64
}

func (s *Server) accept(w http.ResponseWriter, r *http.Request, limit int64) *socket {
	return s.acceptWithQueue(w, r, limit, 64, 16<<20)
}

func (s *Server) acceptWithQueue(w http.ResponseWriter, r *http.Request, limit int64, queueFrames int, maxBytes int64) *socket {
	// Origin is matched against the configured public origin, never the proxy's Host.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return nil
	}
	conn.SetReadLimit(limit)
	ctx, cancel := context.WithCancel(s.ctx)
	return &socket{
		conn:     conn,
		ctx:      ctx,
		cancel:   cancel,
		ctrl:     make(chan outItem, 256),
		out:      make(chan outItem, queueFrames),
		maxBytes: maxBytes,
	}
}

func (p *socket) close() { p.cancel(); p.conn.CloseNow() }

func (p *socket) send(data []byte) {
	p.sendWithHook(data, nil)
}

func (p *socket) sendWithHook(data []byte, onSent func()) {
	if p.ctx.Err() != nil {
		if onSent != nil {
			onSent()
		}
		return
	}
	capBytes := p.maxBytes
	if capBytes <= 0 {
		capBytes = 16 << 20
	}
	if p.queued.Add(int64(len(data))) <= capBytes {
		select {
		case p.out <- outItem{data: data, onSent: onSent}:
			return
		default:
		}
	}
	p.queued.Add(-int64(len(data)))
	if onSent != nil {
		onSent()
	}
	// Drop the slow socket, never silently discard an ordered command.
	p.cancel()
}

func (p *socket) trySendWithHook(data []byte, onSent func()) bool {
	if p.ctx.Err() != nil {
		return false
	}
	capBytes := p.maxBytes
	if capBytes <= 0 {
		capBytes = 16 << 20
	}
	if p.queued.Add(int64(len(data))) <= capBytes {
		select {
		case p.out <- outItem{data: data, onSent: onSent}:
			return true
		default:
		}
	}
	p.queued.Add(-int64(len(data)))
	return false
}
func (p *socket) envelope(env any) {
	b, err := json.Marshal(env)
	if err == nil {
		p.send(b)
	}
}

// ctrlEnvelope queues high-priority control frames (registered, client_joined, client_left,
// active_users) on a dedicated channel so relay backpressure cannot drop control signals or
// disconnect a shared host during client detach.
func (p *socket) ctrlEnvelope(env any) {
	if p.ctx.Err() != nil {
		return
	}
	b, err := json.Marshal(env)
	if err != nil {
		return
	}
	select {
	case p.ctrl <- outItem{data: b}:
		return
	default:
	}
	p.cancel()
}

func (p *socket) writeLoop(revokeCh <-chan string, heartbeat func()) {
	defer p.cancel()
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	// A terminal frame takes priority over queued control frames and relay traffic.
	finish := func(reason string) {
		b, _ := json.Marshal(remote.ClientEnvelope{Type: "revoked", Reason: reason})
		ctx, cancel := context.WithTimeout(p.ctx, 2*time.Second)
		defer cancel()
		if p.conn.Write(ctx, websocket.MessageText, b) == nil {
			_ = p.conn.Close(websocket.StatusNormalClosure, "revoked")
		}
	}
	writeItem := func(item outItem, tracked bool) bool {
		if tracked {
			p.queued.Add(-int64(len(item.data)))
		}
		ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
		err := p.conn.Write(ctx, websocket.MessageText, item.data)
		cancel()
		if item.onSent != nil {
			item.onSent()
		}
		return err == nil
	}
	for {
		select {
		case reason := <-revokeCh:
			finish(reason)
			return
		default:
		}
		select {
		case reason := <-revokeCh:
			finish(reason)
			return
		case item := <-p.ctrl:
			if !writeItem(item, false) {
				return
			}
			continue
		default:
		}
		select {
		case reason := <-revokeCh:
			finish(reason)
			return
		case <-p.ctx.Done():
			return
		case item := <-p.ctrl:
			if !writeItem(item, false) {
				return
			}
		case item := <-p.out:
			if !writeItem(item, true) {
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
	if s.cfg.DirectHost != nil {
		reject(w, 404)
		return
	}
	if !s.limit.allow("host-ws:"+s.ip(r), 60) {
		reject(w, 429)
		return
	}
	if len(r.Header.Values("Origin")) > 0 && !s.sameOrigin(r) {
		reject(w, 403)
		return
	}
	host, err := s.hostAuth(r)
	if err != nil {
		reject(w, 401)
		return
	}
	var p *socket
	if host.Shared {
		p = s.acceptWithQueue(w, r, remote.MaxHostFrameBytes, 512, 64<<20)
	} else {
		p = s.accept(w, r, remote.MaxHostFrameBytes)
	}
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
	// Shared multi-user credentials MUST only be used by an isolated multi-user Work host,
	// and personal credentials must never claim shared multi-user capability.
	if host.Shared {
		if !reg.MultiUserWork || !slices.Contains(reg.Harnesses, core.HarnessWork) {
			return
		}
	} else if reg.MultiUserWork {
		return
	}
	h := &liveHost{socket: p, id: host.ID, uid: host.UserID, name: host.Name, shared: host.Shared, clients: make(map[string]*liveClient)}
	harnesses := []byte("[]")
	if len(reg.Harnesses) > 0 {
		harnesses, _ = json.Marshal(reg.Harnesses)
	}
	s.mu.Lock()
	var activeUIDs []string
	if h.shared {
		activeUIDs, err = s.activeUserIDsLocked()
		if err != nil {
			s.mu.Unlock()
			return
		}
	}
	var (
		res interface{ RowsAffected() (int64, error) }
	)
	if h.shared {
		res, err = s.store.db.Exec(`UPDATE gateway_shared_hosts SET dxh_version=?,harnesses_json=?,last_seen_at=?
 WHERE id=? AND revoked_at IS NULL`, reg.DXHVersion, string(harnesses), now(), h.id)
	} else {
		res, err = s.store.db.Exec(`UPDATE gateway_hosts SET dxh_version=?,harnesses_json=?,last_seen_at=?
 WHERE id=? AND revoked_at IS NULL AND user_id IN (SELECT id FROM gateway_users WHERE status='active')`, reg.DXHVersion, string(harnesses), now(), h.id)
	}
	if err != nil {
		s.mu.Unlock()
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		s.mu.Unlock()
		return
	}
	if old := s.online[h.id]; old != nil {
		s.dropHost(old, "")
	}
	s.online[h.id] = h
	registered := remote.HostEnvelope{Type: "registered", Protocol: remote.ProtocolVersion, TunnelID: h.id}
	if h.shared {
		registered.ActiveUsers = activeUIDs
		h.setActiveUsers(activeUIDs)
	}
	if s.previews != nil && !h.shared {
		registered.PreviewDomain, registered.ShareURL = s.cfg.PreviewDomain, s.cfg.PublicURL
	}
	h.ctrlEnvelope(registered)
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.dropHost(h, ""); s.mu.Unlock() }()
	go p.writeLoop(nil, func() {
		if h.shared {
			_, _ = s.store.db.Exec("UPDATE gateway_shared_hosts SET last_seen_at=? WHERE id=? AND revoked_at IS NULL", now(), h.id)
		} else {
			_, _ = s.store.db.Exec("UPDATE gateway_hosts SET last_seen_at=? WHERE id=? AND revoked_at IS NULL", now(), h.id)
		}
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
			if h.shared {
				// Shared multi-user hosts must address one exact client_id (never broadcast across users).
				if env.ClientID == "" || len(env.Payload) == 0 {
					break
				}
				if c := h.clients[env.ClientID]; c != nil {
					if c.expires <= now() {
						h.detach(env.ClientID, "Session expired")
					} else {
						c.send(env.Payload)
					}
				}
				break
			}
			for id, c := range h.clients {
				if c.expires <= now() {
					h.detach(id, "Session expired")
					continue
				}
				if (env.ClientID == "" || env.ClientID == id) && len(env.Payload) > 0 {
					c.send(env.Payload)
				}
			}
		case "revoke_client":
			h.detach(env.ClientID, "Access revoked by host")
		case "preview_register":
			if s.previews != nil && !h.shared {
				id := env.PreviewID
				_ = s.previews.Register(h.id, id, func(streamID, secret string) error {
					if h.ctx.Err() != nil {
						return errors.New("preview host is unavailable")
					}
					h.envelope(remote.HostEnvelope{Type: "preview_connect", PreviewID: id, StreamID: streamID, StreamSecret: secret})
					return nil
				})
			}
		case "preview_unregister":
			s.previews.Unregister(h.id, env.PreviewID)
		case "ping":
			h.envelope(remote.HostEnvelope{Type: "pong"})
		}
		s.mu.Unlock()
	}
}

func (s *Server) owned(id, uid string) bool {
	if dh := s.cfg.DirectHost; dh != nil {
		if id != dh.HostID {
			return false
		}
		var n int
		return s.store.db.QueryRow("SELECT 1 FROM gateway_users WHERE id=? AND status='active'", uid).Scan(&n) == nil
	}
	var n int
	if s.store.db.QueryRow("SELECT 1 FROM gateway_hosts WHERE id=? AND user_id=? AND revoked_at IS NULL", id, uid).Scan(&n) == nil {
		return true
	}
	return s.store.db.QueryRow(`SELECT 1 FROM gateway_shared_hosts h JOIN gateway_users u ON u.id=?
 WHERE h.id=? AND h.revoked_at IS NULL AND u.status='active'`, uid, id).Scan(&n) == nil
}

func (s *Server) clientWS(w http.ResponseWriter, r *http.Request) {
	if s.allowedCrossOrigin(r) {
		p, a := s.authenticateClient(w, r)
		if p == nil {
			return
		}
		defer p.close()
		if s.cfg.DirectHost != nil {
			s.serveDirectClient(p, a)
			return
		}
		s.relayClient(p, a, r.URL.Query().Get("host"), nil)
		return
	}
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
	if s.cfg.DirectHost != nil {
		p := s.accept(w, r, remote.MaxClientFrameBytes)
		if p == nil {
			return
		}
		defer p.close()
		s.serveDirectClient(p, a)
		return
	}
	s.mu.Lock()
	h := s.online[id]
	available := false
	if h != nil {
		if h.shared {
			userConns := 0
			for _, cl := range h.clients {
				if cl.uid == a.User.ID {
					userConns++
				}
			}
			available = len(h.clients) < 512 && userConns < 32
		} else {
			available = h.uid == a.User.ID && len(h.clients) < 32
		}
	}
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
	s.relayClient(p, a, id, h)
}

func (s *Server) serveDirectClient(p *socket, a session) {
	dh := s.cfg.DirectHost
	cid := token()
	c := &liveDirectClient{uid: a.User.ID, sid: a.ID, expires: a.expires, cancel: p.cancel, revokeCh: make(chan string, 1)}
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return
	}
	userConns := 0
	for _, dc := range s.direct {
		if dc.uid == a.User.ID {
			userConns++
		}
	}
	if userConns >= 32 {
		s.mu.Unlock()
		p.rejectClient(remote.ClientEnvelope{Type: "error", Error: "too many connections"}, websocket.StatusTryAgainLater)
		return
	}
	if !s.validDirectClient(a.User.ID, a.ID) {
		s.mu.Unlock()
		p.rejectClient(remote.ClientEnvelope{Type: "revoked", Reason: "Access revoked"}, websocket.StatusPolicyViolation)
		return
	}
	s.direct[cid] = c
	s.wg.Add(1)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.direct, cid)
		s.mu.Unlock()
		s.wg.Done()
	}()
	authFrame, err := json.Marshal(remote.ClientEnvelope{
		Type:       "authed",
		TunnelID:   dh.HostID,
		HostOnline: true,
		Online:     true,
		HostName:   dh.Name,
	})
	if err != nil {
		return
	}
	wctx, wcancel := context.WithTimeout(p.ctx, 5*time.Second)
	err = p.conn.Write(wctx, websocket.MessageText, authFrame)
	wcancel()
	if err != nil {
		return
	}
	dh.HandleClient(DirectClient{
		Ctx:       p.ctx,
		User:      a.User,
		SessionID: a.ID,
		Conn:      p.conn,
		RevokeCh:  c.revokeCh,
	})
}

// Bound the number and lifetime of upgrades that have yet to prove a session.
// Credentials are read exclusively from the first message, never from the URL.
func (s *Server) authenticateClient(w http.ResponseWriter, r *http.Request) (*socket, session) {
	if !s.limit.allow("ws-auth:"+s.ip(r), 60) {
		reject(w, 429)
		return nil, session{}
	}
	select {
	case s.pendingAuth <- struct{}{}:
		defer func() { <-s.pendingAuth }()
	default:
		reject(w, 503)
		return nil, session{}
	}
	p := s.accept(w, r, 8192)
	if p == nil {
		return nil, session{}
	}
	ctx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
	typ, data, err := p.conn.Read(ctx)
	cancel()
	var msg struct{ Type, Token string }
	if err == nil && typ == websocket.MessageText && json.Unmarshal(data, &msg) == nil && msg.Type == "auth" {
		if a, err := s.lookupSession(msg.Token); err == nil && s.owned(r.URL.Query().Get("host"), a.User.ID) {
			p.conn.SetReadLimit(remote.MaxClientFrameBytes)
			return p, a
		}
	}
	p.rejectClient(remote.ClientEnvelope{Type: "revoked", Reason: "Invalid session or host access"}, websocket.StatusPolicyViolation)
	p.close()
	return nil, session{}
}

func (p *socket) rejectClient(env remote.ClientEnvelope, status websocket.StatusCode) {
	ctx, cancel := context.WithTimeout(p.ctx, 2*time.Second)
	defer cancel()
	b, _ := json.Marshal(env)
	if p.conn.Write(ctx, websocket.MessageText, b) == nil {
		_ = p.conn.Close(status, env.Type)
	}
}

// Same-origin upgrades must still refer to the host checked before upgrade.
// Cross-origin clients first establish ownership on the upgraded socket.
func (s *Server) relayClient(p *socket, a session, id string, expected *liveHost) {
	cid := token()
	c := &liveClient{socket: p, uid: a.User.ID, sid: a.ID, expires: a.expires, revokeCh: make(chan string, 1)}
	s.mu.Lock()
	h := s.online[id]
	if expected != nil && h != expected {
		s.mu.Unlock()
		return
	}
	atCapacity := h == nil
	if h != nil {
		if h.shared {
			userConns := 0
			for _, cl := range h.clients {
				if cl.uid == a.User.ID {
					userConns++
				}
			}
			atCapacity = len(h.clients) >= 512 || userConns >= 32
		} else {
			atCapacity = len(h.clients) >= 32
		}
	}
	if atCapacity {
		s.mu.Unlock()
		if expected == nil {
			p.rejectClient(remote.ClientEnvelope{Type: "error", Error: "host offline"}, websocket.StatusTryAgainLater)
		}
		return
	}
	if (!h.shared && h.uid != a.User.ID) || !s.validHost(h) || !s.validClient(h, c) {
		s.mu.Unlock()
		if expected == nil {
			p.rejectClient(remote.ClientEnvelope{Type: "revoked", Reason: "Access revoked"}, websocket.StatusPolicyViolation)
		}
		return
	}
	h.clients[cid] = c
	// Queue authorization before client_joined can trigger a state_sync.
	c.envelope(remote.ClientEnvelope{Type: "authed", TunnelID: h.id, HostOnline: true, Online: true, HostName: h.name})
	joined := remote.HostEnvelope{Type: "client_joined", ClientID: cid, ClientCount: len(h.clients), E2E: false}
	if h.shared {
		// Ensure newly registered active users are pushed to the shared host BEFORE client_joined
		// so the Work host authorizes GetOrStart immediately on first login.
		if !h.knownActive[a.User.ID] {
			s.broadcastActiveUsersLocked(false)
		}
		joined.UserID = a.User.ID
		joined.UserEmail = a.User.Email
	}
	h.ctrlEnvelope(joined)
	s.mu.Unlock()
	defer func() { s.mu.Lock(); h.detach(cid, ""); s.mu.Unlock() }()
	go p.writeLoop(c.revokeCh, nil)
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
		if h.clients[cid] == c {
			if c.expires <= now() {
				h.detach(cid, "Session expired")
			} else {
				s.forwardClientLocked(h, cid, c, frame)
			}
		}
		s.mu.Unlock()
	}
}

// A shared host must survive an individual client exhausting its budget.
// Track accepted writes on personal hosts too so departure can follow the last one.
func (s *Server) forwardClientLocked(h *liveHost, id string, c *liveClient, frame []byte) {
	if h.shared && c.hostInFlight >= 64 {
		h.detach(id, "")
		return
	}
	if h.trySendWithHook(frame, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		c.hostInFlight--
		if c.hostInFlight == 0 && c.leftPending {
			h.notifyLeft(id)
		}
	}) {
		c.hostInFlight++
	} else if h.shared {
		h.detach(id, "")
	} else {
		h.cancel()
	}
}

// Removing membership stops routing immediately. Only authorization failures
// terminate with "revoked", so a transient host disconnect remains retryable.
func (c *liveClient) disconnect(reason string) {
	if reason == "" {
		c.cancel()
		return
	}
	select {
	case c.revokeCh <- reason:
	default:
	}
}

func (h *liveHost) detach(id, reason string) {
	if c := h.clients[id]; c != nil {
		delete(h.clients, id)
		c.disconnect(reason)
		// Work removes the virtual client on client_left. Only revocation may
		// overtake its commands. Don't require space in a full data queue.
		if reason == "" && c.hostInFlight > 0 {
			c.leftPending = true
			return
		}
		h.notifyLeft(id)
	}
}

func (h *liveHost) notifyLeft(id string) {
	h.ctrlEnvelope(remote.HostEnvelope{Type: "client_left", ClientID: id, ClientCount: len(h.clients)})
}

func (s *Server) dropHost(h *liveHost, reason string) {
	if s.online[h.id] != h {
		return
	}
	delete(s.online, h.id)
	s.previews.UnregisterOwner(h.id)
	h.cancel()
	for id, c := range h.clients {
		delete(h.clients, id)
		c.disconnect(reason)
	}
}

// RevokeUser forces a fresh login and drops the user's active transports.
// As with CLI user revoke, enrolled hosts can reconnect unless disabled.
func (s *Server) activeUserIDsLocked() ([]string, error) {
	rows, err := s.store.db.Query("SELECT id FROM gateway_users WHERE status='active' ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (h *liveHost) setActiveUsers(uids []string) string {
	sig := strings.Join(uids, ",")
	h.lastActiveSig = sig
	m := make(map[string]bool, len(uids))
	for _, id := range uids {
		m[id] = true
	}
	h.knownActive = m
	return sig
}

func (s *Server) broadcastActiveUsersLocked(force bool) {
	hasShared := false
	for _, h := range s.online {
		if h.shared {
			hasShared = true
			break
		}
	}
	if !hasShared {
		return
	}
	uids, err := s.activeUserIDsLocked()
	if err != nil {
		return
	}
	sig := strings.Join(uids, ",")
	msg := remote.HostEnvelope{Type: "active_users", ActiveUsers: uids}
	for _, h := range s.online {
		if !h.shared {
			continue
		}
		if !force && h.lastActiveSig == sig {
			continue
		}
		h.setActiveUsers(uids)
		h.ctrlEnvelope(msg)
	}
}

func (s *Server) RevokeUser(uid string) error {
	err := s.store.changeUser("id", uid, "revoke")
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.online {
		if h.shared {
			for id, c := range h.clients {
				if c.uid == uid {
					h.detach(id, "User access revoked")
				}
			}
		} else if h.uid == uid {
			s.dropHost(h, "User access revoked")
		}
	}
	for id, dc := range s.direct {
		if dc.uid == uid {
			delete(s.direct, id)
			dc.disconnect("User access revoked")
		}
	}
	s.broadcastActiveUsersLocked(true)
	return err
}

func (s *Server) RevokeHost(id string) error {
	err := s.store.RevokeHost(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.online[id]; h != nil {
		s.dropHost(h, "Host access revoked")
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
				h.detach(id, "Session revoked")
			}
		}
	}
	for id, dc := range s.direct {
		if dc.sid == sid {
			delete(s.direct, id)
			dc.disconnect("Session revoked")
		}
	}
	return err
}

func (s *Server) validHost(h *liveHost) bool {
	var n int
	if h.shared {
		return s.store.db.QueryRow(`SELECT 1 FROM gateway_shared_hosts WHERE id=? AND revoked_at IS NULL`, h.id).Scan(&n) == nil
	}
	return s.store.db.QueryRow(`SELECT 1 FROM gateway_hosts h JOIN gateway_users u ON h.user_id=u.id
 WHERE h.id=? AND h.user_id=? AND h.revoked_at IS NULL AND u.status='active'`, h.id, h.uid).Scan(&n) == nil
}

func (s *Server) validClient(h *liveHost, c *liveClient) bool {
	uid := c.uid
	if uid == "" {
		uid = h.uid
	}
	var n int
	return s.store.db.QueryRow(`SELECT 1 FROM gateway_sessions s JOIN gateway_users u ON u.id=s.user_id
 WHERE s.id=? AND s.user_id=? AND s.revoked_at IS NULL AND s.expires_at>? AND u.status='active'`, c.sid, uid, now()).Scan(&n) == nil
}

func (s *Server) validDirectClient(uid, sid string) bool {
	var n int
	return s.store.db.QueryRow(`SELECT 1 FROM gateway_sessions s JOIN gateway_users u ON u.id=s.user_id
 WHERE s.id=? AND s.user_id=? AND s.revoked_at IS NULL AND s.expires_at>? AND u.status='active'`, sid, uid, now()).Scan(&n) == nil
}

// Sync forces a full check on SIGHUP and periodically, including session expiry.
func (s *Server) Sync() { s.syncChanges(true) }

func (s *Server) syncChanges(force bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.online) == 0 && len(s.direct) == 0 {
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
			s.dropHost(h, "Host access revoked")
			continue
		}
		for id, c := range h.clients {
			if !s.validClient(h, c) {
				h.detach(id, "Session expired or revoked")
			}
		}
	}
	for id, dc := range s.direct {
		if dc.expires <= now() || !s.validDirectClient(dc.uid, dc.sid) {
			delete(s.direct, id)
			dc.disconnect("Session expired or revoked")
		}
	}
	s.broadcastActiveUsersLocked(false)
}
