package remote

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/dexianta/dxh/internal/core"
)

const (
	defaultDirectTSPort       = 18789
	directTSCertMinValid      = 14 * 24 * time.Hour
	directTSCertRenewInterval = 12 * time.Hour
	maxPendingDirectClients   = 32
)

// DirectTLSConfig optionally overrides automatic Tailscale discovery/cert issuance
// (primarily used by tests to exercise the direct TLS path on loopback).
type DirectTLSConfig struct {
	ListenIP    string          // IP to bind (e.g. "127.0.0.1")
	PublicHost  string          // Hostname advertised in DirectURL (e.g. "127.0.0.1" or "box.ts.net")
	Port        int             // Preferred port (0 = ephemeral)
	Certificate tls.Certificate // TLS certificate to serve
}

type directClient struct {
	id       string
	sendQ    *boundedQueue
	revokeCh chan []byte
	cancel   context.CancelFunc
}

type tailscaleStatusJSON struct {
	Self struct {
		DNSName      string   `json:"DNSName"`
		TailscaleIPs []string `json:"TailscaleIPs"`
	} `json:"Self"`
	CertDomains []string `json:"CertDomains"`
}

func findTailscaleBin() string {
	if p, err := exec.LookPath("tailscale"); err == nil && p != "" {
		return p
	}
	for _, cand := range []string{
		"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
		"/opt/homebrew/bin/tailscale",
		"/usr/local/bin/tailscale",
	} {
		if fi, err := os.Stat(cand); err == nil && !fi.IsDir() {
			return cand
		}
	}
	return ""
}

// discoverTailscaleHTTPS checks whether this machine has an active Tailscale IPv4 address
// and an HTTPS CertDomain enabled in Tailscale Admin -> DNS.
func discoverTailscaleHTTPS(ctx context.Context) (domain, tsIP string, ok bool) {
	bin := findTailscaleBin()
	if bin == "" {
		return "", "", false
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, bin, "status", "--json").Output()
	if err != nil {
		return "", "", false
	}
	var st tailscaleStatusJSON
	if err := json.Unmarshal(out, &st); err != nil {
		return "", "", false
	}
	if len(st.CertDomains) == 0 {
		return "", "", false
	}
	domain = strings.TrimSuffix(strings.TrimSpace(st.CertDomains[0]), ".")
	if domain == "" {
		return "", "", false
	}
	for _, rawIP := range st.Self.TailscaleIPs {
		ip := net.ParseIP(strings.TrimSpace(rawIP))
		if ip4 := ip.To4(); ip4 != nil && core.IsTailscaleIP(ip4) {
			tsIP = ip4.String()
			break
		}
	}
	if tsIP == "" {
		return "", "", false
	}
	return domain, tsIP, true
}

func tailscaleCertDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("cannot determine home directory")
	}
	dir := filepath.Join(home, ".dxh", "tailscale-certs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func populateLeaf(cert *tls.Certificate) (*x509.Certificate, error) {
	if cert.Leaf != nil {
		return cert.Leaf, nil
	}
	if len(cert.Certificate) == 0 {
		return nil, errors.New("empty certificate chain")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, err
	}
	cert.Leaf = leaf
	return leaf, nil
}

func loadValidCachedCert(crtPath, keyPath, domain string) (tls.Certificate, bool) {
	cert, err := tls.LoadX509KeyPair(crtPath, keyPath)
	if err != nil {
		return tls.Certificate{}, false
	}
	leaf, err := populateLeaf(&cert)
	if err != nil {
		return tls.Certificate{}, false
	}
	now := time.Now()
	if now.Before(leaf.NotBefore) || now.Add(directTSCertMinValid).After(leaf.NotAfter) {
		return tls.Certificate{}, false
	}
	if domain != "" && leaf.VerifyHostname(domain) != nil {
		return tls.Certificate{}, false
	}
	return cert, true
}

func ensureTailscaleCert(ctx context.Context, domain string) (tls.Certificate, error) {
	dir, err := tailscaleCertDir()
	if err != nil {
		return tls.Certificate{}, err
	}
	crtPath := filepath.Join(dir, domain+".crt")
	keyPath := filepath.Join(dir, domain+".key")
	if cert, ok := loadValidCachedCert(crtPath, keyPath, domain); ok {
		return cert, nil
	}
	bin := findTailscaleBin()
	if bin == "" {
		return tls.Certificate{}, errors.New("tailscale binary not found")
	}
	tmpCrtFile, err := os.CreateTemp(dir, ".ts-crt-*")
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpCrt := tmpCrtFile.Name()
	_ = tmpCrtFile.Close()
	tmpKeyFile, err := os.CreateTemp(dir, ".ts-key-*")
	if err != nil {
		_ = os.Remove(tmpCrt)
		return tls.Certificate{}, err
	}
	tmpKey := tmpKeyFile.Name()
	_ = tmpKeyFile.Close()
	defer func() {
		_ = os.Remove(tmpCrt)
		_ = os.Remove(tmpKey)
	}()

	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, "cert", "--cert-file", tmpCrt, "--key-file", tmpKey, domain)
	if out, err := cmd.CombinedOutput(); err != nil {
		return tls.Certificate{}, fmt.Errorf("tailscale cert: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	_ = os.Chmod(tmpCrt, 0o600)
	_ = os.Chmod(tmpKey, 0o600)
	// Validate the generated pair before atomically promoting into place.
	cert, err := tls.LoadX509KeyPair(tmpCrt, tmpKey)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("invalid tailscale cert pair: %w", err)
	}
	if _, err := populateLeaf(&cert); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.Rename(tmpCrt, crtPath); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.Rename(tmpKey, keyPath); err != nil {
		return tls.Certificate{}, err
	}
	return cert, nil
}

func isLoopbackServerURL(raw string) bool {
	u, err := url.Parse(normalizeServerURL(raw))
	if err != nil {
		return false
	}
	return isLoopbackHost(u.Hostname())
}

func listenDirectTCP(ip string, preferredPort int, allowDefault bool) (net.Listener, error) {
	if preferredPort > 0 {
		if ln, err := net.Listen("tcp4", net.JoinHostPort(ip, strconv.Itoa(preferredPort))); err == nil {
			return ln, nil
		}
	}
	if allowDefault && preferredPort != defaultDirectTSPort {
		if ln, err := net.Listen("tcp4", net.JoinHostPort(ip, strconv.Itoa(defaultDirectTSPort))); err == nil {
			return ln, nil
		}
	}
	return net.Listen("tcp4", net.JoinHostPort(ip, "0"))
}

func directOriginAllowed(origin string, patterns []string) bool {
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return false
	}
	for _, p := range patterns {
		if strings.EqualFold(u.Host, p) || strings.EqualFold(origin, p) {
			return true
		}
	}
	return false
}

func (a *Agent) directAllowedOriginPatterns(publicHost string, port int) []string {
	var patterns []string
	seen := make(map[string]struct{})
	add := func(host string) {
		host = strings.TrimSpace(host)
		if host == "" {
			return
		}
		if _, dup := seen[host]; dup {
			return
		}
		seen[host] = struct{}{}
		patterns = append(patterns, host)
	}
	add(pagesOrigin)
	if publicHost != "" {
		add(net.JoinHostPort(publicHost, strconv.Itoa(port)))
		add(publicHost)
	}
	if a.cfg.ServerURL != "" {
		if u, err := url.Parse(normalizeServerURL(a.cfg.ServerURL)); err == nil && u.Host != "" {
			add(u.Host)
		}
	}
	return patterns
}

// startDirectTailscaleListener runs in the background so Tailscale cert issuance never blocks
// startup or relay registration. Once ready, it publishes DirectURL to connected mobile clients
// and periodically renews the Tailscale TLS certificate in-place via GetCertificate.
func (a *Agent) startDirectTailscaleListener() {
	defer core.RecoverPanic("remote.directTS")
	var (
		listenIP      string
		publicHost    string
		preferredPort int
		allowDefault  bool
		cert          tls.Certificate
		autoRenewDom  string
	)
	if a.cfg.DirectTLS != nil {
		listenIP = strings.TrimSpace(a.cfg.DirectTLS.ListenIP)
		if listenIP == "" {
			listenIP = "127.0.0.1"
		}
		publicHost = strings.TrimSpace(a.cfg.DirectTLS.PublicHost)
		if publicHost == "" {
			publicHost = listenIP
		}
		preferredPort = a.cfg.DirectTLS.Port
		cert = a.cfg.DirectTLS.Certificate
		_, _ = populateLeaf(&cert)
	} else {
		domain, tsIP, ok := discoverTailscaleHTTPS(a.ctx)
		if !ok {
			return
		}
		c, err := ensureTailscaleCert(a.ctx, domain)
		if err != nil {
			core.LogWarn("direct tailscale cert unavailable", "domain", domain, "err", err)
			return
		}
		listenIP = tsIP
		publicHost = domain
		preferredPort = a.cfg.Identity.DirectPort
		allowDefault = true
		cert = c
		autoRenewDom = domain
	}

	if a.ctx.Err() != nil {
		return
	}
	tcpLn, err := listenDirectTCP(listenIP, preferredPort, allowDefault)
	if err != nil {
		core.LogWarn("direct tailscale listener bind failed", "ip", listenIP, "port", preferredPort, "err", err)
		return
	}
	port := tcpLn.Addr().(*net.TCPAddr).Port

	activeCert := new(atomic.Pointer[tls.Certificate])
	activeCert.Store(&cert)

	if autoRenewDom != "" {
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			defer core.RecoverPanic("remote.directTS.renew")
			ticker := time.NewTicker(directTSCertRenewInterval)
			defer ticker.Stop()
			for {
				select {
				case <-a.ctx.Done():
					return
				case <-ticker.C:
					cur := activeCert.Load()
					if cur != nil && cur.Leaf != nil && time.Now().Add(directTSCertMinValid).Before(cur.Leaf.NotAfter) {
						continue
					}
					if fresh, err := ensureTailscaleCert(a.ctx, autoRenewDom); err == nil {
						activeCert.Store(&fresh)
					} else {
						core.LogWarn("direct tailscale cert renewal failed", "domain", autoRenewDom, "err", err)
					}
				}
			}
		}()
	}

	tlsLn := tls.NewListener(tcpLn, &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			if c := activeCert.Load(); c != nil {
				return c, nil
			}
			return nil, errors.New("no TLS certificate loaded")
		},
	})

	originPatterns := a.directAllowedOriginPatterns(publicHost, port)
	pendingSem := make(chan struct{}, maxPendingDirectClients)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && directOriginAllowed(origin, originPatterns) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(`{"status":"ok","direct":true}`))
	})
	mux.HandleFunc("/ws/client", func(w http.ResponseWriter, r *http.Request) {
		a.handleDirectClientWS(w, r, originPatterns, pendingSem)
	})

	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
		BaseContext:       func(net.Listener) context.Context { return a.ctx },
	}

	directURL := "https://" + net.JoinHostPort(publicHost, strconv.Itoa(port))

	a.connMu.Lock()
	if a.stopping {
		a.connMu.Unlock()
		_ = tlsLn.Close()
		return
	}
	a.directHTTP = httpSrv
	a.connMu.Unlock()

	a.mu.Lock()
	a.directURL = directURL
	a.directPort = port
	a.activeCert = activeCert
	a.directListenIP = listenIP
	a.directPublicHost = publicHost
	a.status.DirectURL = directURL
	a.mu.Unlock()
	a.refreshDirectPreviews()

	a.emitStatus()
	a.persistIdentity()
	a.pushUpdates(true, nil)

	_ = httpSrv.Serve(tlsLn)
}

func writePreAuthJSON(parent context.Context, conn *websocket.Conn, v any) error {
	wctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	return writeWSJSON(wctx, conn, v)
}

func (a *Agent) handleDirectClientWS(w http.ResponseWriter, r *http.Request, originPatterns []string, pendingSem chan struct{}) {
	a.connMu.Lock()
	if a.stopping {
		a.connMu.Unlock()
		http.Error(w, "shutting down", http.StatusServiceUnavailable)
		return
	}
	a.wg.Add(1)
	a.connMu.Unlock()
	defer a.wg.Done()

	select {
	case pendingSem <- struct{}{}:
	default:
		http.Error(w, "too many pending connections", http.StatusServiceUnavailable)
		return
	}
	semHeld := true
	releaseSem := func() {
		if semHeld {
			semHeld = false
			<-pendingSem
		}
	}
	defer releaseSem()

	var acceptOpts *websocket.AcceptOptions
	if len(originPatterns) > 0 {
		acceptOpts = &websocket.AcceptOptions{OriginPatterns: originPatterns}
	}
	conn, err := websocket.Accept(w, r, acceptOpts)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(MaxClientAuthFrameBytes)

	authCtx, authCancel := context.WithTimeout(r.Context(), 8*time.Second)
	_, data, err := conn.Read(authCtx)
	authCancel()
	if err != nil {
		return
	}
	var authMsg ClientEnvelope
	if err := json.Unmarshal(data, &authMsg); err != nil || authMsg.Type != "auth" {
		_ = writePreAuthJSON(r.Context(), conn, ClientEnvelope{Type: "auth_err", Error: "Expected auth message"})
		_ = conn.Close(websocket.StatusPolicyViolation, "expected auth")
		return
	}

	reqTunnel := strings.TrimSpace(r.URL.Query().Get("tunnel"))
	reqTaskID := strings.TrimSpace(authMsg.TaskID)

	cidTok, err := core.RandomToken(8)
	if err != nil {
		return
	}
	clientID := "ts:" + cidTok
	cctx, ccancel := context.WithCancel(a.ctx)
	defer ccancel()

	dc := &directClient{
		id:       clientID,
		sendQ:    newBoundedQueue(defaultQueueMaxFrames, defaultQueueMaxBytes),
		revokeCh: make(chan []byte, 1),
		cancel:   ccancel,
	}

	// Atomically verify secret + secretGen + capacity and register BEFORE sending auth_ok
	// so Rotate() cannot race past an in-flight handshake.
	a.mu.RLock()
	wantSecret := a.clientSecret
	wantTunnel := a.tunnelID
	hostName := a.hostName
	defTask := a.defaultTaskID

	if reqTunnel != "" && wantTunnel != "" && reqTunnel != wantTunnel {
		a.mu.RUnlock()
		_ = writePreAuthJSON(r.Context(), conn, ClientEnvelope{Type: "auth_err", Error: "Unknown remote tunnel"})
		_ = conn.Close(websocket.StatusPolicyViolation, "unknown tunnel")
		return
	}
	// The host holds the raw secret; a phone sends the raw secret or (from v0.2.80) its derived form.
	if !relaySecretMatches(wantSecret, authMsg.Token) {
		a.mu.RUnlock()
		_ = writePreAuthJSON(r.Context(), conn, ClientEnvelope{Type: "auth_err", Error: remoteErrLinkRevoked})
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid token")
		return
	}

	sel := defTask
	if reqTaskID != "" {
		if _, ok := a.mgr.Snapshot(reqTaskID); ok {
			sel = reqTaskID
		}
	}

	a.connMu.Lock()
	if a.stopping || len(a.directClients) >= maxClientsPerTunnel {
		a.connMu.Unlock()
		a.mu.RUnlock()
		_ = writePreAuthJSON(r.Context(), conn, ClientEnvelope{Type: "auth_err", Error: "Host busy or shutting down"})
		_ = conn.Close(websocket.StatusTryAgainLater, "busy")
		return
	}
	now := time.Now()
	a.directClients[clientID] = dc
	a.clientTasks[clientID] = sel
	a.devices[clientID] = ConnectedDevice{
		ClientID:    clientID,
		Route:       "direct",
		ConnectedAt: now,
		LastSeenAt:  now,
	}
	directCount := a.directClientCount.Add(1)
	a.connMu.Unlock()
	a.mu.RUnlock()

	releaseSem()
	a.updateClientCount(int(directCount), false, 0)

	defer func() {
		a.connMu.Lock()
		_, existed := a.directClients[clientID]
		if existed {
			delete(a.directClients, clientID)
			a.forgetClientLocked(clientID)
		}
		a.connMu.Unlock()
		if existed {
			rem := a.directClientCount.Add(-1)
			a.updateClientCount(int(rem), false, 0)
		}
	}()

	if err := writePreAuthJSON(cctx, conn, ClientEnvelope{
		Type:     "auth_ok",
		HostName: hostName,
		Online:   true,
	}); err != nil {
		return
	}
	conn.SetReadLimit(MaxClientFrameBytes)

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer dc.sendQ.Close()
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case revPayload := <-dc.revokeCh:
				if len(revPayload) > 0 {
					wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
					_ = conn.Write(wctx, websocket.MessageText, revPayload)
					_ = conn.Close(websocket.StatusNormalClosure, "revoked")
					wcancel()
				}
				ccancel()
				return
			default:
			}
			if payload, ok := dc.sendQ.Pop(); ok {
				wctx, wcancel := context.WithTimeout(cctx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, payload)
				wcancel()
				if err != nil {
					ccancel()
					return
				}
				continue
			}
			select {
			case revPayload := <-dc.revokeCh:
				if len(revPayload) > 0 {
					wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
					_ = conn.Write(wctx, websocket.MessageText, revPayload)
					_ = conn.Close(websocket.StatusNormalClosure, "revoked")
					wcancel()
				}
				ccancel()
				return
			case <-cctx.Done():
				return
			case <-dc.sendQ.Notify():
			case <-ticker.C:
				pctx, pcancel := context.WithTimeout(cctx, 8*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					ccancel()
					return
				}
			}
		}
	}()

	a.sendFullState(clientID, sel)

	for {
		_, msg, err := conn.Read(cctx)
		if err != nil {
			break
		}
		a.handleClientFrame(clientID, json.RawMessage(msg), true)
	}

	ccancel()
	<-writerDone
}

// ServeDirectConn attaches an already-authenticated WebSocket connection (for example from an
// embedded gateway server in `dxh work`) directly to this Agent without opening a relay hop.
// If revokeCh delivers a non-empty reason, the client receives a `revoked` frame before close.
func (a *Agent) ServeDirectConn(parentCtx context.Context, conn *websocket.Conn, revokeCh <-chan string) {
	a.connMu.Lock()
	if a.stopping {
		a.connMu.Unlock()
		return
	}
	a.wg.Add(1)
	a.connMu.Unlock()
	defer a.wg.Done()

	cidTok, err := core.RandomToken(8)
	if err != nil {
		return
	}
	clientID := "ts:" + cidTok
	cctx, ccancel := context.WithCancel(a.ctx)
	defer ccancel()
	stopParent := context.AfterFunc(parentCtx, ccancel)
	defer stopParent()

	dc := &directClient{
		id:       clientID,
		sendQ:    newBoundedQueue(defaultQueueMaxFrames, defaultQueueMaxBytes),
		revokeCh: make(chan []byte, 1),
		cancel:   ccancel,
	}

	a.mu.RLock()
	sel := a.defaultTaskID
	a.mu.RUnlock()

	a.connMu.Lock()
	if a.stopping || len(a.directClients) >= maxClientsPerTunnel {
		a.connMu.Unlock()
		_ = writePreAuthJSON(cctx, conn, ClientEnvelope{Type: "error", Error: "Host busy or shutting down"})
		_ = conn.Close(websocket.StatusTryAgainLater, "busy")
		return
	}
	now := time.Now()
	a.directClients[clientID] = dc
	a.clientTasks[clientID] = sel
	a.devices[clientID] = ConnectedDevice{
		ClientID:    clientID,
		Route:       "direct",
		ConnectedAt: now,
		LastSeenAt:  now,
	}
	directCount := a.directClientCount.Add(1)
	a.connMu.Unlock()

	a.updateClientCount(int(directCount), false, 0)
	defer func() {
		a.connMu.Lock()
		_, existed := a.directClients[clientID]
		if existed {
			delete(a.directClients, clientID)
			a.forgetClientLocked(clientID)
		}
		a.connMu.Unlock()
		if existed {
			rem := a.directClientCount.Add(-1)
			a.updateClientCount(int(rem), false, 0)
		}
	}()

	conn.SetReadLimit(MaxClientFrameBytes)

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer dc.sendQ.Close()
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		extRevoke := revokeCh
		sendRevoke := func(payload []byte) {
			if len(payload) > 0 {
				wctx, wcancel := context.WithTimeout(context.Background(), 2*time.Second)
				_ = conn.Write(wctx, websocket.MessageText, payload)
				_ = conn.Close(websocket.StatusNormalClosure, "revoked")
				wcancel()
			}
			ccancel()
		}
		sendExtRevoke := func(reason string) {
			b, _ := json.Marshal(ClientEnvelope{Type: "revoked", Reason: reason})
			sendRevoke(b)
		}
		for {
			select {
			case revPayload := <-dc.revokeCh:
				sendRevoke(revPayload)
				return
			case reason, ok := <-extRevoke:
				if !ok {
					extRevoke = nil
				} else {
					sendExtRevoke(reason)
					return
				}
			default:
			}
			if payload, ok := dc.sendQ.Pop(); ok {
				wctx, wcancel := context.WithTimeout(cctx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, payload)
				wcancel()
				if err != nil {
					ccancel()
					return
				}
				continue
			}
			select {
			case revPayload := <-dc.revokeCh:
				sendRevoke(revPayload)
				return
			case reason, ok := <-extRevoke:
				if !ok {
					extRevoke = nil
				} else {
					sendExtRevoke(reason)
					return
				}
			case <-cctx.Done():
				return
			case <-dc.sendQ.Notify():
			case <-ticker.C:
				pctx, pcancel := context.WithTimeout(cctx, 8*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					ccancel()
					return
				}
			}
		}
	}()

	a.sendFullState(clientID, sel)

	for {
		_, msg, err := conn.Read(cctx)
		if err != nil {
			break
		}
		a.handleClientFrame(clientID, json.RawMessage(msg), true)
	}

	ccancel()
	<-writerDone
}

// AttachVirtualClient attaches a multiplexed remote client (for example from WorkRelayClient
// routing one user's browser session over a shared `dxh work` -> `dxh server` WebSocket) directly
// into this Agent's send/receive pipeline, returning false if the agent is stopping or at capacity.
// If onDrop is non-nil, it is invoked once when the virtual client's writer exits abnormally.
func (a *Agent) AttachVirtualClient(clientID string, sendFn func(raw []byte) bool, onDrop func()) bool {
	if strings.TrimSpace(clientID) == "" || sendFn == nil {
		return false
	}
	virtID := "ts:" + clientID
	cctx, ccancel := context.WithCancel(a.ctx)

	dc := &directClient{
		id:       virtID,
		sendQ:    newBoundedQueue(defaultQueueMaxFrames, defaultQueueMaxBytes),
		revokeCh: make(chan []byte, 1),
		cancel:   ccancel,
	}

	a.mu.RLock()
	sel := a.defaultTaskID
	a.mu.RUnlock()

	a.connMu.Lock()
	if a.stopping || len(a.directClients) >= maxClientsPerTunnel {
		a.connMu.Unlock()
		ccancel()
		dc.sendQ.Close()
		return false
	}
	if prev := a.directClients[virtID]; prev != nil {
		delete(a.directClients, virtID)
		a.forgetClientLocked(virtID)
		a.directClientCount.Add(-1)
		prev.cancel()
		prev.sendQ.Close()
	}
	now := time.Now()
	a.directClients[virtID] = dc
	a.clientTasks[virtID] = sel
	a.devices[virtID] = ConnectedDevice{
		ClientID:    virtID,
		Route:       "relay",
		ConnectedAt: now,
		LastSeenAt:  now,
	}
	directCount := a.directClientCount.Add(1)
	a.wg.Add(1)
	a.connMu.Unlock()

	a.updateClientCount(int(directCount), false, 0)

	go func() {
		defer a.wg.Done()
		defer dc.sendQ.Close()
		dropped := false
		defer func() {
			a.connMu.Lock()
			if a.directClients[virtID] == dc {
				delete(a.directClients, virtID)
				a.forgetClientLocked(virtID)
				rem := a.directClientCount.Add(-1)
				a.connMu.Unlock()
				a.updateClientCount(int(rem), false, 0)
			} else {
				a.connMu.Unlock()
			}
			if dropped && onDrop != nil {
				onDrop()
			}
		}()
		for {
			select {
			case revPayload := <-dc.revokeCh:
				if len(revPayload) > 0 {
					_ = sendFn(revPayload)
				}
				dropped = true
				return
			default:
			}
			if payload, ok := dc.sendQ.Pop(); ok {
				if !sendFn(payload) {
					dropped = true
					return
				}
				continue
			}
			select {
			case revPayload := <-dc.revokeCh:
				if len(revPayload) > 0 {
					_ = sendFn(revPayload)
				}
				dropped = true
				return
			case <-cctx.Done():
				return
			case <-dc.sendQ.Notify():
			}
		}
	}()

	a.sendFullState(virtID, sel)
	return true
}

// HandleVirtualFrame dispatches one client JSON frame belonging to an attached virtual client.
func (a *Agent) HandleVirtualFrame(clientID string, raw json.RawMessage) {
	if strings.TrimSpace(clientID) == "" || len(raw) == 0 {
		return
	}
	a.handleClientFrame("ts:"+clientID, raw, true)
}

// DetachVirtualClient tears down an attached virtual client cleanly.
func (a *Agent) DetachVirtualClient(clientID string) {
	if strings.TrimSpace(clientID) == "" {
		return
	}
	virtID := "ts:" + clientID
	a.connMu.Lock()
	dc, existed := a.directClients[virtID]
	if existed {
		delete(a.directClients, virtID)
		a.forgetClientLocked(virtID)
	}
	a.connMu.Unlock()
	if existed {
		dc.cancel()
		dc.sendQ.Close()
		rem := a.directClientCount.Add(-1)
		a.updateClientCount(int(rem), false, 0)
	}
}

// closeAllDirectClientsLocked drains all active direct clients under connMu (caller holds connMu),
// returning them so the caller can deliver revoke frames outside the lock.
func (a *Agent) drainDirectClientsLocked() []*directClient {
	if len(a.directClients) == 0 {
		return nil
	}
	clients := make([]*directClient, 0, len(a.directClients))
	for id, dc := range a.directClients {
		clients = append(clients, dc)
		delete(a.directClients, id)
		a.forgetClientLocked(id)
		a.directClientCount.Add(-1)
	}
	return clients
}

func revokeDirectClients(clients []*directClient, reason string) {
	if len(clients) == 0 {
		return
	}
	var revPayload []byte
	if reason != "" {
		revPayload, _ = json.Marshal(ClientEnvelope{Type: "revoked", Reason: reason})
	}
	for _, dc := range clients {
		if len(revPayload) > 0 {
			select {
			case dc.revokeCh <- revPayload:
				continue
			default:
			}
		}
		dc.cancel()
	}
}

func (a *Agent) updateClientCount(directCount int, setRelay bool, relayCount int) {
	a.mu.Lock()
	if setRelay {
		a.relayClientCount = relayCount
	}
	if !a.status.Active {
		a.mu.Unlock()
		return
	}
	if directCount < 0 {
		directCount = 0
	}
	a.status.ClientCount = a.relayClientCount + directCount
	a.mu.Unlock()
	a.emitStatus()
}
