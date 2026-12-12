package remote

import (
	"context"
	"crypto/subtle"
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
	"time"

	"github.com/coder/websocket"
)

const (
	defaultDirectTSPort  = 18789
	directTSCertMinValid = 14 * 24 * time.Hour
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
	id     string
	sendCh chan []byte
	cancel context.CancelFunc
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
		if ip4 := ip.To4(); ip4 != nil && isTailscaleIP(ip4) {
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

func loadValidCachedCert(crtPath, keyPath, domain string) (tls.Certificate, bool) {
	cert, err := tls.LoadX509KeyPair(crtPath, keyPath)
	if err != nil || len(cert.Certificate) == 0 {
		return tls.Certificate{}, false
	}
	leaf := cert.Leaf
	if leaf == nil {
		leaf, err = x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return tls.Certificate{}, false
		}
		cert.Leaf = leaf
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
	tmpCrt := crtPath + ".tmp"
	tmpKey := keyPath + ".tmp"
	_ = os.Remove(tmpCrt)
	_ = os.Remove(tmpKey)
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, "cert", "--cert-file", tmpCrt, "--key-file", tmpKey, domain)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmpCrt)
		_ = os.Remove(tmpKey)
		return tls.Certificate{}, fmt.Errorf("tailscale cert: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	_ = os.Chmod(tmpCrt, 0o600)
	_ = os.Chmod(tmpKey, 0o600)
	if err := os.Rename(tmpCrt, crtPath); err != nil {
		_ = os.Remove(tmpCrt)
		_ = os.Remove(tmpKey)
		return tls.Certificate{}, err
	}
	if err := os.Rename(tmpKey, keyPath); err != nil {
		_ = os.Remove(tmpKey)
		return tls.Certificate{}, err
	}
	return tls.LoadX509KeyPair(crtPath, keyPath)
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

// startDirectTailscaleListener runs in the background so Tailscale cert issuance never blocks
// startup or relay registration. Once ready, it publishes DirectURL to connected mobile clients.
func (a *Agent) startDirectTailscaleListener() {
	var (
		listenIP      string
		publicHost    string
		preferredPort int
		allowDefault  bool
		cert          tls.Certificate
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
	} else {
		domain, tsIP, ok := discoverTailscaleHTTPS(a.ctx)
		if !ok {
			return
		}
		c, err := ensureTailscaleCert(a.ctx, domain)
		if err != nil {
			return
		}
		listenIP = tsIP
		publicHost = domain
		preferredPort = a.cfg.Identity.DirectPort
		allowDefault = true
		cert = c
	}

	if a.ctx.Err() != nil {
		return
	}
	tcpLn, err := listenDirectTCP(listenIP, preferredPort, allowDefault)
	if err != nil {
		return
	}
	port := tcpLn.Addr().(*net.TCPAddr).Port
	tlsLn := tls.NewListener(tcpLn, &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, _ = w.Write([]byte(`{"status":"ok","direct":true}`))
	})
	mux.HandleFunc("/ws/client", a.handleDirectClientWS)

	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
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
	a.status.DirectURL = directURL
	a.mu.Unlock()

	a.emitStatus()
	a.persistIdentity()
	a.pushUpdates(true, nil)

	_ = httpSrv.Serve(tlsLn)
}

func (a *Agent) handleDirectClientWS(w http.ResponseWriter, r *http.Request) {
	// Cross-origin WebSocket upgrades are expected because the PWA is installed from the
	// relay origin (https://...) while connecting directly to wss://<host>.ts.net:<port>.
	// Access is guarded by Tailscale WireGuard (bound to 100.x.x.x) + constant-time secret auth.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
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
		_ = writeWSJSON(r.Context(), conn, ClientEnvelope{Type: "auth_err", Error: "Expected auth message"})
		_ = conn.Close(websocket.StatusPolicyViolation, "expected auth")
		return
	}

	reqTunnel := strings.TrimSpace(r.URL.Query().Get("tunnel"))
	a.mu.RLock()
	wantSecret := a.clientSecret
	wantTunnel := a.tunnelID
	hostName := a.hostName
	defTask := a.defaultTaskID
	a.mu.RUnlock()

	if reqTunnel != "" && wantTunnel != "" && reqTunnel != wantTunnel {
		_ = writeWSJSON(r.Context(), conn, ClientEnvelope{Type: "auth_err", Error: "Unknown remote tunnel"})
		_ = conn.Close(websocket.StatusPolicyViolation, "unknown tunnel")
		return
	}
	if len(authMsg.Token) == 0 || subtle.ConstantTimeCompare([]byte(authMsg.Token), []byte(wantSecret)) != 1 {
		_ = writeWSJSON(r.Context(), conn, ClientEnvelope{Type: "auth_err", Error: "Invalid remote token"})
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid token")
		return
	}

	if err := writeWSJSON(r.Context(), conn, ClientEnvelope{
		Type:     "auth_ok",
		HostName: hostName,
		Online:   true,
	}); err != nil {
		return
	}
	conn.SetReadLimit(MaxClientFrameBytes)

	cidTok, err := randomToken(8)
	if err != nil {
		return
	}
	clientID := "ts:" + cidTok
	cctx, ccancel := context.WithCancel(a.ctx)
	defer ccancel()

	dc := &directClient{
		id:     clientID,
		sendCh: make(chan []byte, 64),
		cancel: ccancel,
	}

	a.connMu.Lock()
	if a.stopping || len(a.directClients) >= maxClientsPerTunnel {
		a.connMu.Unlock()
		return
	}
	a.directClients[clientID] = dc
	if defTask != "" {
		a.clientTasks[clientID] = defTask
	} else {
		a.clientTasks[clientID] = ""
	}
	sel := a.clientTasks[clientID]
	directCount := len(a.directClients)
	a.connMu.Unlock()

	a.updateClientCount(directCount, false, 0)

	defer func() {
		a.connMu.Lock()
		delete(a.directClients, clientID)
		delete(a.clientTasks, clientID)
		remDirect := len(a.directClients)
		a.connMu.Unlock()
		a.updateClientCount(remDirect, false, 0)
	}()

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-cctx.Done():
				return
			case payload := <-dc.sendCh:
				wctx, wcancel := context.WithTimeout(cctx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, payload)
				wcancel()
				if err != nil {
					ccancel()
					return
				}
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
		a.handleClientPayload(clientID, json.RawMessage(msg))
	}

	ccancel()
	<-writerDone
}

func (a *Agent) closeAllDirectClients(reason string) {
	a.connMu.Lock()
	clients := make([]*directClient, 0, len(a.directClients))
	for id, dc := range a.directClients {
		clients = append(clients, dc)
		delete(a.directClients, id)
		delete(a.clientTasks, id)
	}
	a.connMu.Unlock()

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
			case dc.sendCh <- revPayload:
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
	a.status.ClientCount = a.relayClientCount + directCount
	a.mu.Unlock()
	a.emitStatus()
}
