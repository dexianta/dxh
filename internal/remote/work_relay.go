package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/dexianta/dxh/internal/core"
)

// WorkRelayConfig configures an outbound multiplexed connection from a shared multi-user
// `dxh work` node to a central `dxh server`.
type WorkRelayConfig struct {
	ServerURL     string
	HostToken     string // dxgs_... shared host secret issued by `dxh server`
	HostName      string
	AllowInsecure bool
	// AgentForUser resolves (lazily creating if needed) the isolated per-user Agent for userID.
	// userEmail is the verified account email forwarded by `dxh server` when available.
	AgentForUser func(userID, userEmail string) (*Agent, error)
	// OnActiveUsers is invoked whenever `dxh server` sends the authoritative list of active user IDs
	// (on registration and whenever accounts are enabled/disabled/removed), or with nil when this
	// host is revoked (HTTP 401) or its authorization lease expires during a disconnect.
	OnActiveUsers func(activeUserIDs []string)
	// AuthLeaseGrace bounds how long background per-user runtimes/crons may stay alive while
	// disconnected from `dxh server` before suspending (defaults to 60s; host revocation suspends immediately).
	AuthLeaseGrace time.Duration
	// ReconnectBase sets the initial reconnect backoff (defaults to 1s).
	ReconnectBase time.Duration
	LogWriter     io.Writer
}

// WorkRelayStatus summarizes the live connection between `dxh work` and `dxh server`.
type WorkRelayStatus struct {
	Connected bool
	TunnelID  string
	ServerURL string
	LastError string
}

// WorkRelayClient maintains a single outbound WebSocket from `dxh work` to `dxh server`,
// multiplexing authenticated users into their own isolated per-user Agents.
type WorkRelayClient struct {
	cfg      WorkRelayConfig
	ctx      context.Context
	cancel   context.CancelFunc
	stopOnce sync.Once
	wg       sync.WaitGroup

	mu     sync.RWMutex
	status WorkRelayStatus
}

// StartWorkRelay dials `dxh server` in the background and routes authenticated users by UserID.
func StartWorkRelay(cfg WorkRelayConfig) (*WorkRelayClient, error) {
	if err := CheckGatewayURL(cfg.ServerURL, cfg.AllowInsecure); err != nil {
		return nil, err
	}
	cfg.ServerURL = normalizeServerURL(cfg.ServerURL)
	cfg.HostToken = strings.TrimSpace(cfg.HostToken)
	if !strings.HasPrefix(cfg.HostToken, "dxgs_") {
		return nil, errors.New("shared work host token (dxgs_...) is required")
	}
	if cfg.AgentForUser == nil {
		return nil, errors.New("AgentForUser callback is required")
	}
	cfg.HostName = strings.TrimSpace(cfg.HostName)
	if cfg.HostName == "" {
		cfg.HostName = "DXH Work"
	}
	if cfg.AuthLeaseGrace <= 0 {
		cfg.AuthLeaseGrace = 60 * time.Second
	}
	if cfg.ReconnectBase <= 0 {
		cfg.ReconnectBase = time.Second
	}

	ctx, cancel := context.WithCancel(context.Background())
	c := &WorkRelayClient{
		cfg:    cfg,
		ctx:    ctx,
		cancel: cancel,
		status: WorkRelayStatus{ServerURL: cfg.ServerURL},
	}
	c.wg.Add(1)
	go c.connectLoop()
	return c, nil
}

func (c *WorkRelayClient) Status() WorkRelayStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status
}

func (c *WorkRelayClient) Close() {
	c.stopOnce.Do(func() {
		c.cancel()
		c.wg.Wait()
	})
}

func (c *WorkRelayClient) setStatus(connected bool, tunnelID, lastErr string) {
	c.mu.Lock()
	c.status.Connected = connected
	if tunnelID != "" {
		c.status.TunnelID = tunnelID
	}
	c.status.LastError = lastErr
	c.mu.Unlock()
}

func (c *WorkRelayClient) connectLoop() {
	defer c.wg.Done()
	backoff := c.cfg.ReconnectBase
	const maxBackoff = 30 * time.Second
	var disconnectedSince time.Time
	leaseSuspended := false
	for {
		if c.ctx.Err() != nil {
			return
		}
		connected, revoked, err := c.runOnce()
		if c.ctx.Err() != nil {
			return
		}
		if connected {
			backoff = c.cfg.ReconnectBase
			disconnectedSince = time.Now()
			leaseSuspended = false
		} else if disconnectedSince.IsZero() {
			disconnectedSince = time.Now()
		}
		if revoked {
			// Host credential was explicitly rejected (401/403): suspend all background runtimes immediately.
			if c.cfg.OnActiveUsers != nil && !leaseSuspended {
				c.cfg.OnActiveUsers(nil)
				leaseSuspended = true
			}
		} else if !leaseSuspended && time.Since(disconnectedSince) >= c.cfg.AuthLeaseGrace {
			if c.cfg.OnActiveUsers != nil {
				c.cfg.OnActiveUsers(nil)
				leaseSuspended = true
			}
		}
		errMsg := ""
		if err != nil {
			errMsg = err.Error()
			if c.cfg.LogWriter != nil {
				fmt.Fprintf(c.cfg.LogWriter, "dxh work server connection lost (%s); retrying in %s\n", errMsg, backoff)
			}
		}
		c.setStatus(false, "", errMsg)
		wait := backoff
		if !leaseSuspended && c.cfg.OnActiveUsers != nil {
			rem := c.cfg.AuthLeaseGrace - time.Since(disconnectedSince)
			if rem > 0 && rem < wait {
				wait = rem
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-c.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if !leaseSuspended && time.Since(disconnectedSince) >= c.cfg.AuthLeaseGrace && c.cfg.OnActiveUsers != nil {
			c.cfg.OnActiveUsers(nil)
			leaseSuspended = true
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func (c *WorkRelayClient) runOnce() (connected bool, revoked bool, err error) {
	wsURL := strings.Replace(c.cfg.ServerURL, "https://", "wss://", 1)
	wsURL = strings.Replace(wsURL, "http://", "ws://", 1) + "/ws/host"
	dialCtx, dialCancel := context.WithTimeout(c.ctx, 15*time.Second)
	conn, resp, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.cfg.HostToken}},
	})
	dialCancel()
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
			return false, true, fmt.Errorf("host authorization rejected (HTTP %d)", resp.StatusCode)
		}
		return false, false, err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(MaxHostFrameBytes)

	reg := HostEnvelope{
		Type:          "register",
		Protocol:      ProtocolVersion,
		HostName:      c.cfg.HostName,
		DXHVersion:    core.Version,
		Harnesses:     []core.Harness{core.HarnessWork},
		MultiUserWork: true,
	}
	var initialActive []string
	regCtx, regCancel := context.WithTimeout(c.ctx, 10*time.Second)
	err = writeWSJSON(regCtx, conn, reg)
	if err == nil {
		var data []byte
		_, data, err = conn.Read(regCtx)
		if err == nil {
			var reply HostEnvelope
			if json.Unmarshal(data, &reply) != nil || reply.Type != "registered" {
				err = errors.New("unexpected register reply from dxh server")
			} else {
				c.setStatus(true, reply.TunnelID, "")
				initialActive = reply.ActiveUsers
			}
		}
	}
	regCancel()
	if err != nil {
		return false, false, err
	}
	if c.cfg.OnActiveUsers != nil {
		c.cfg.OnActiveUsers(initialActive)
	}

	connCtx, connCancel := context.WithCancel(c.ctx)
	defer connCancel()

	sendQ := newBoundedQueue(defaultQueueMaxFrames*4, defaultQueueMaxBytes*2)
	sendQ.cancelOnOverflow = connCancel
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer sendQ.Close()
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			if payload, ok := sendQ.Pop(); ok {
				wctx, wcancel := context.WithTimeout(connCtx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, payload)
				wcancel()
				if err != nil {
					connCancel()
					return
				}
				continue
			}
			select {
			case <-connCtx.Done():
				return
			case <-sendQ.Notify():
			case <-ticker.C:
				_ = sendQ.PushJSON(HostEnvelope{Type: "ping"}, "ping")
			}
		}
	}()

	var clientsMu sync.Mutex
	clients := make(map[string]*Agent)
	defer func() {
		clientsMu.Lock()
		active := make(map[string]*Agent, len(clients))
		for cid, ag := range clients {
			active[cid] = ag
			delete(clients, cid)
		}
		clientsMu.Unlock()
		for cid, ag := range active {
			ag.DetachVirtualClient(cid)
		}
		connCancel()
		<-writerDone
	}()

	for {
		_, data, err := conn.Read(connCtx)
		if err != nil {
			return true, false, err
		}
		var env HostEnvelope
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		switch env.Type {
		case "client_joined":
			cid := strings.TrimSpace(env.ClientID)
			uid := strings.TrimSpace(env.UserID)
			if cid == "" || uid == "" {
				if cid != "" {
					_ = sendQ.PushJSON(HostEnvelope{Type: "revoke_client", ClientID: cid}, "")
				}
				continue
			}
			ag, err := c.cfg.AgentForUser(uid, strings.TrimSpace(env.UserEmail))
			if err != nil {
				if c.cfg.LogWriter != nil {
					fmt.Fprintf(c.cfg.LogWriter, "dxh work user workspace error (%s): %v\n", env.UserEmail, err)
				}
				_ = sendQ.PushJSON(HostEnvelope{Type: "revoke_client", ClientID: cid}, "")
				continue
			}
			clientsMu.Lock()
			if prev := clients[cid]; prev != nil {
				prev.DetachVirtualClient(cid)
			}
			clients[cid] = ag
			clientsMu.Unlock()
			attached := ag.AttachVirtualClient(cid, func(raw []byte) bool {
				return sendQ.PushJSON(HostEnvelope{
					Type:     "relay",
					ClientID: cid,
					Payload:  raw,
				}, "")
			}, func() {
				clientsMu.Lock()
				if clients[cid] == ag {
					delete(clients, cid)
				}
				clientsMu.Unlock()
				_ = sendQ.PushJSON(HostEnvelope{Type: "revoke_client", ClientID: cid}, "")
			})
			if !attached {
				clientsMu.Lock()
				delete(clients, cid)
				clientsMu.Unlock()
				_ = sendQ.PushJSON(HostEnvelope{Type: "revoke_client", ClientID: cid}, "")
			}

		case "active_users":
			if c.cfg.OnActiveUsers != nil {
				c.cfg.OnActiveUsers(env.ActiveUsers)
			}

		case "relay":
			clientsMu.Lock()
			ag := clients[env.ClientID]
			clientsMu.Unlock()
			if ag != nil {
				ag.HandleVirtualFrame(env.ClientID, env.Payload)
			}

		case "client_left":
			clientsMu.Lock()
			ag := clients[env.ClientID]
			delete(clients, env.ClientID)
			clientsMu.Unlock()
			if ag != nil {
				ag.DetachVirtualClient(env.ClientID)
			}

		case "pong":
		}
	}
}
