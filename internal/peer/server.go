package peer

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/discover"
	"github.com/dexianta/dxh/internal/manager"
	"github.com/dexianta/dxh/internal/store"
)

const (
	settingPeerName       = "peer_name"
	settingPeerPort       = "peer_port"
	settingPeerListenAddr = "peer_listen_addr"
)

type pendingInvite struct {
	token     string
	expiresAt time.Time
}

// UpdateHook runs the host's own verified self-updater (GitHub Release + SHA-256 check)
// and schedules a clean in-place reload when updated.
type UpdateHook func(ctx context.Context, req UpdatePeerRequest) (UpdatePeerResponse, error)

// ServerConfig configures a dedicated peer-to-peer HTTP listener for a dxh instance.
type ServerConfig struct {
	Store            *store.Store
	Manager          *manager.Manager
	ListenAddr       string // optional explicit bind addr (e.g. ":8790" or "127.0.0.1:0")
	ReposBaseDir     string // defaults to ~/.dxh/repos
	WorktreesBaseDir string // defaults to ~/.dxh/worktrees
	PeerName         string // optional override (defaults to saved peer_name or hostname)
	OnUpdate         UpdateHook
	// OnWindow serves authenticated /api/peer/window full-backend window connections for a peer.
	OnWindow func(http.ResponseWriter, *http.Request, store.PeerRecord)
	// FetchModels answers a viewer's list_models (defaults to discover.FetchModels: this
	// host's own harness CLIs decide what its sessions can run).
	FetchModels func(context.Context, core.Harness) discover.ProviderModels
	// ListFiles answers a viewer's list_files with a session folder's files (defaults to
	// workspace.ListFiles), so its @ mentions name files on this host.
	ListFiles func(cwd string) []string
	// AllowAnyLocalAddr is only for in-process httptest unit tests.
	AllowAnyLocalAddr bool
}

type repoLock struct {
	mu   sync.Mutex
	refs int
}

// peerFetchMinInterval bounds how often a peer will run a network catch-up git fetch for
// the same canonical repository path.
var peerFetchMinInterval = 15 * time.Second

// Server serves /api/peer/* over its own lifecycle, strictly decoupled from /remote-control.
type Server struct {
	store             *store.Store
	mgr               *manager.Manager
	reposBaseDir      string
	worktreesBaseDir  string
	peerName          string
	onUpdate          UpdateHook
	onWindow          func(http.ResponseWriter, *http.Request, store.PeerRecord)
	fetchModels       func(context.Context, core.Harness) discover.ProviderModels
	listFiles         func(cwd string) []string
	allowAnyLocalAddr bool

	httpSrv *http.Server
	ln      net.Listener
	port    int

	relayCtx    context.Context
	relayCancel context.CancelFunc
	relayWG     sync.WaitGroup

	mu            sync.Mutex
	invites       []pendingInvite
	inflightForks map[string]bool
	repoLocks     map[string]*repoLock
	fetchLast     map[string]time.Time
	lastSeenTouch map[string]time.Time
	stopped       bool
}

func newServer(cfg ServerConfig) (*Server, error) {
	if cfg.Store == nil || cfg.Manager == nil {
		return nil, errors.New("store and manager are required")
	}
	reposDir := strings.TrimSpace(cfg.ReposBaseDir)
	if reposDir == "" {
		var err error
		reposDir, err = DefaultReposDir()
		if err != nil {
			return nil, fmt.Errorf("resolve repos dir: %w", err)
		}
	}
	peerName := strings.ToLower(strings.TrimSpace(cfg.PeerName))
	if !ValidPeerName(peerName) {
		if host, err := os.Hostname(); err == nil {
			if sanitized := SanitizePeerName(host); ValidPeerName(sanitized) {
				peerName = sanitized
			}
		}
		if !ValidPeerName(peerName) {
			if saved, err := cfg.Store.GetSetting(settingPeerName); err == nil && ValidPeerName(saved) {
				peerName = saved
			} else {
				peerName = SanitizePeerName("")
			}
		}
	}
	_ = cfg.Store.SetSetting(settingPeerName, peerName)

	worktreesDir := strings.TrimSpace(cfg.WorktreesBaseDir)
	if worktreesDir == "" {
		if wtDir, err := manager.DefaultWorktreesDir(); err == nil {
			worktreesDir = wtDir
		}
	}
	relayCtx, relayCancel := context.WithCancel(context.Background())
	return &Server{
		store:             cfg.Store,
		mgr:               cfg.Manager,
		reposBaseDir:      reposDir,
		worktreesBaseDir:  worktreesDir,
		peerName:          peerName,
		onUpdate:          cfg.OnUpdate,
		onWindow:          cfg.OnWindow,
		fetchModels:       cfg.FetchModels,
		listFiles:         cfg.ListFiles,
		allowAnyLocalAddr: cfg.AllowAnyLocalAddr,
		relayCtx:          relayCtx,
		relayCancel:       relayCancel,
		inflightForks:     make(map[string]bool),
		repoLocks:         make(map[string]*repoLock),
		fetchLast:         make(map[string]time.Time),
	}, nil
}

// StartServer starts a dedicated peer listener owned by this lock-holding dxh instance.
func StartServer(cfg ServerConfig) (*Server, error) {
	s, err := newServer(cfg)
	if err != nil {
		return nil, err
	}

	listenAddr := strings.TrimSpace(cfg.ListenAddr)
	if listenAddr != "" && !cfg.AllowAnyLocalAddr {
		_ = cfg.Store.SetSetting(settingPeerListenAddr, listenAddr)
	} else if listenAddr == "" {
		if savedAddr, err := cfg.Store.GetSetting(settingPeerListenAddr); err == nil && strings.TrimSpace(savedAddr) != "" {
			listenAddr = strings.TrimSpace(savedAddr)
		} else if savedPort, err := cfg.Store.GetSetting(settingPeerPort); err == nil && savedPort != "" {
			if p, pErr := strconv.Atoi(strings.TrimSpace(savedPort)); pErr == nil && p > 0 && p < 65536 {
				listenAddr = fmt.Sprintf(":%d", p)
			}
		}
	}
	if listenAddr == "" {
		listenAddr = ":0"
	}

	ln, err := net.Listen("tcp", listenAddr)
	if err != nil && cfg.ListenAddr == "" {
		// Saved port busy: fall back to an ephemeral port.
		ln, err = net.Listen("tcp", ":0")
	}
	if err != nil {
		return nil, fmt.Errorf("listen peer server (%s): %w", listenAddr, err)
	}
	s.ln = ln
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
		s.port = tcpAddr.Port
		if cfg.ListenAddr == "" {
			_ = cfg.Store.SetSetting(settingPeerPort, strconv.Itoa(s.port))
		}
	}

	s.httpSrv = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}

	go func() {
		_ = s.httpSrv.Serve(ln)
	}()

	return s, nil
}

// Close gracefully shuts down the peer HTTP listener and all active relay-bridged connections.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	srv := s.httpSrv
	cancelRelay := s.relayCancel
	s.mu.Unlock()

	if cancelRelay != nil {
		cancelRelay()
	}
	var err error
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err = srv.Shutdown(ctx)
	}
	s.relayWG.Wait()
	return err
}

func (s *Server) PeerName() string { return s.peerName }
func (s *Server) Port() int        { return s.port }
func (s *Server) Addr() string {
	if s.ln == nil {
		return ""
	}
	return s.ln.Addr().String()
}

// AdvertisedBaseURL returns a URL the listener actually serves:
// if bound strictly to a specific IP (e.g. 127.0.0.1), advertises that IP;
// if bound wildcard (:port), prefers Tailscale IPv4 (100.64.0.0/10) else 127.0.0.1.
func (s *Server) AdvertisedBaseURL() string {
	if s.ln != nil {
		if tcpAddr, ok := s.ln.Addr().(*net.TCPAddr); ok && tcpAddr.IP != nil && !tcpAddr.IP.IsUnspecified() {
			return fmt.Sprintf("http://%s", net.JoinHostPort(tcpAddr.IP.String(), strconv.Itoa(s.port)))
		}
	}
	host := detectTailscaleIPv4()
	if host == "" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s:%d", host, s.port)
}

// MintInvite creates a short-lived, single-use invite URI for /peer share.
func (s *Server) MintInvite(ttl time.Duration) (uri string, expiresAt time.Time, err error) {
	if ttl <= 0 {
		ttl = DefaultInviteTTL
	}
	tok, err := core.RandomToken(24)
	if err != nil {
		return "", time.Time{}, err
	}
	exp := time.Now().Add(ttl)

	s.mu.Lock()
	s.pruneExpiredInvitesLocked(time.Now())
	if len(s.invites) >= 16 {
		s.invites = s.invites[len(s.invites)-15:]
	}
	s.invites = append(s.invites, pendingInvite{token: tok, expiresAt: exp})
	s.mu.Unlock()

	uri, err = FormatInviteURI(s.peerName, s.AdvertisedBaseURL(), tok)
	if err != nil {
		return "", time.Time{}, err
	}
	return uri, exp, nil
}

func (s *Server) consumeInvite(tok string) bool {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return false
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneExpiredInvitesLocked(now)
	for i, inv := range s.invites {
		if subtle.ConstantTimeCompare([]byte(inv.token), []byte(tok)) == 1 {
			s.invites = append(s.invites[:i], s.invites[i+1:]...)
			return true
		}
	}
	return false
}

func (s *Server) pruneExpiredInvitesLocked(now time.Time) {
	kept := s.invites[:0]
	for _, inv := range s.invites {
		if now.Before(inv.expiresAt) {
			kept = append(kept, inv)
		}
	}
	s.invites = kept
}

// lockRepo serializes operations on a canonical repo key and deletes the map entry once
// no goroutine holds or waits on it, so repoLocks never grows without bound.
func (s *Server) lockRepo(key string) func() {
	s.mu.Lock()
	entry, ok := s.repoLocks[key]
	if !ok {
		entry = &repoLock{}
		s.repoLocks[key] = entry
	}
	entry.refs++
	s.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		s.mu.Lock()
		entry.refs--
		if entry.refs == 0 && s.repoLocks[key] == entry {
			delete(s.repoLocks, key)
		}
		s.mu.Unlock()
	}
}

func (s *Server) allowRepoFetch(canonPath string) bool {
	minGap := peerFetchMinInterval
	if minGap <= 0 {
		return true
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fetchLast == nil {
		s.fetchLast = make(map[string]time.Time)
	}
	if prev, ok := s.fetchLast[canonPath]; ok && now.Sub(prev) < minGap {
		return false
	}
	if len(s.fetchLast) > 256 {
		for k, ts := range s.fetchLast {
			if now.Sub(ts) >= minGap {
				delete(s.fetchLast, k)
			}
		}
	}
	s.fetchLast[canonPath] = now
	return true
}

// Handler returns the HTTP handler for /api/peer/* routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/peer/pair", s.withTransportGuard(s.handlePair))
	mux.HandleFunc("/api/peer/info", s.withTransportGuard(s.withPeerAuth(s.handleInfo)))
	mux.HandleFunc("/api/peer/resolve-repo", s.withTransportGuard(s.withPeerAuth(s.handleResolveRepo)))
	mux.HandleFunc("/api/peer/fork", s.withTransportGuard(s.withPeerAuth(s.handleFork)))
	mux.HandleFunc("/api/peer/tasks", s.withTransportGuard(s.withPeerAuth(s.handleTasks)))
	mux.HandleFunc("/api/peer/export-delta", s.withTransportGuard(s.withPeerAuth(s.handleExportDelta)))
	mux.HandleFunc("/api/peer/update", s.withTransportGuard(s.withPeerAuth(s.handleUpdate)))
	mux.HandleFunc("/api/peer/ws", s.withTransportGuard(s.withPeerAuth(s.handleWS)))
	mux.HandleFunc("/api/peer/window", s.withTransportGuard(s.withPeerAuth(s.handleWindow)))
	return mux
}

func (s *Server) handleWindow(w http.ResponseWriter, r *http.Request, p store.PeerRecord) {
	if s.onWindow == nil {
		http.Error(w, "remote host window protocol is not enabled on this host", http.StatusNotImplemented)
		return
	}
	s.onWindow(w, r, p)
}

func (s *Server) withTransportGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := relayPeerFromContext(r.Context()); ok {
			next(w, r)
			return
		}
		if !s.allowAnyLocalAddr && r.TLS == nil {
			localAddr, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
			if !isAllowedLocalAddr(localAddr) || !isAllowedRemoteAddr(r.RemoteAddr) {
				writeJSONError(w, http.StatusForbidden, "peer API requires loopback, Tailscale (100.64.0.0/10), or TLS")
				return
			}
		}
		next(w, r)
	}
}

func isAllowedRemoteAddr(raw string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(raw))
	if err != nil {
		host = strings.TrimSpace(raw)
	}
	return IsAllowedPeerIP(net.ParseIP(host))
}

func isAllowedLocalAddr(addr net.Addr) bool {
	if addr == nil {
		return false
	}
	switch a := addr.(type) {
	case *net.TCPAddr:
		return IsAllowedPeerIP(a.IP)
	default:
		host, _, err := net.SplitHostPort(addr.String())
		if err != nil {
			return false
		}
		return IsAllowedPeerIP(net.ParseIP(host))
	}
}

func (s *Server) withPeerAuth(next func(http.ResponseWriter, *http.Request, store.PeerRecord)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if rp, ok := relayPeerFromContext(r.Context()); ok {
			next(w, r, s.resolveRelayPeerRecord(rp))
			return
		}
		tok := bearerToken(r.Header.Get("Authorization"))
		if tok == "" {
			writeJSONError(w, http.StatusUnauthorized, "missing peer bearer token")
			return
		}
		h := TokenHash(tok)
		p, err := s.store.GetPeerByInboundTokenHash(h)
		if err != nil || p == nil || subtle.ConstantTimeCompare([]byte(p.InboundTokenHash), []byte(h)) != 1 {
			writeJSONError(w, http.StatusUnauthorized, "invalid or revoked peer token")
			return
		}
		s.maybeTouchPeerLastSeen(p.ID, time.Now())
		next(w, r, *p)
	}
}

const peerLastSeenThrottle = time.Minute

func (s *Server) maybeTouchPeerLastSeen(peerID string, now time.Time) {
	s.mu.Lock()
	if s.lastSeenTouch == nil {
		s.lastSeenTouch = make(map[string]time.Time)
	}
	if prev, ok := s.lastSeenTouch[peerID]; ok && now.Sub(prev) < peerLastSeenThrottle {
		s.mu.Unlock()
		return
	}
	s.lastSeenTouch[peerID] = now
	s.mu.Unlock()
	if err := s.store.TouchPeerLastSeen(peerID, now); err != nil {
		core.LogWarn("touch peer last_seen failed", "peer_id", peerID, "err", err)
	}
}

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if _, ok := relayPeerFromContext(r.Context()); ok {
		writeJSONError(w, http.StatusForbidden, "pairing is not used over relay connections")
		return
	}
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var req PairRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if req.Protocol != ProtocolVersion {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("unsupported protocol version %d (expected %d)", req.Protocol, ProtocolVersion))
		return
	}
	callerName := strings.ToLower(strings.TrimSpace(req.CallerName))
	if !ValidPeerName(callerName) {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid peer name %q", req.CallerName))
		return
	}
	// Check duplicate name BEFORE consuming invite so the invite isn't burned on a typo.
	if existing, err := s.store.GetPeerByName(callerName); err == nil && existing != nil {
		writeJSONError(w, http.StatusConflict, fmt.Sprintf("peer %q already exists — remove it first or pick another name", callerName))
		return
	}
	if !s.consumeInvite(req.InviteToken) {
		writeJSONError(w, http.StatusUnauthorized, "invalid or expired invite token")
		return
	}

	peerID, err := NewPeerID()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to allocate peer ID")
		return
	}
	issuedToken, err := core.RandomToken(32)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to mint peer token")
		return
	}

	var callerURL, callerTok string
	mutual := false
	if strings.TrimSpace(req.CallerURL) != "" && strings.TrimSpace(req.CallerToken) != "" {
		if validURL, err := ValidatePeerURL(req.CallerURL); err == nil {
			callerURL = validURL
			callerTok = strings.TrimSpace(req.CallerToken)
			mutual = true
		}
	}

	rec := store.PeerRecord{
		ID:               peerID,
		Name:             callerName,
		URL:              callerURL,
		OutboundToken:    callerTok,
		InboundTokenHash: TokenHash(issuedToken),
		LastSeenAt:       time.Now(),
		CreatedAt:        time.Now(),
	}
	if err := s.store.CreatePeer(rec); err != nil {
		if errors.Is(err, store.ErrPeerExists) {
			writeJSONError(w, http.StatusConflict, "peer name conflict")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "save peer: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, PairResponse{
		Protocol:     ProtocolVersion,
		PeerID:       peerID,
		PeerName:     s.peerName,
		IssuedToken:  issuedToken,
		DXHVersion:   core.Version,
		Harnesses:    installedHarnesses(),
		MutualPaired: mutual,
	})
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request, _ store.PeerRecord) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "GET required")
		return
	}
	writeJSON(w, http.StatusOK, InfoResponse{
		Protocol:   ProtocolVersion,
		PeerName:   s.peerName,
		DXHVersion: core.Version,
		Harnesses:  installedHarnesses(),
	})
}

func (s *Server) handleResolveRepo(w http.ResponseWriter, r *http.Request, p store.PeerRecord) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var req ResolveRepoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	for _, sha := range req.Want {
		if !IsValidHexSHA(sha) {
			writeJSONError(w, http.StatusBadRequest, "invalid want SHA")
			return
		}
	}
	if req.RemoteBase != "" && !IsValidHexSHA(req.RemoteBase) {
		writeJSONError(w, http.StatusBadRequest, "invalid remote_base SHA")
		return
	}
	if len(req.Want) > 4 {
		req.Want = req.Want[:4]
	}
	knownCwds, _ := s.store.ListKnownRepoCwds()
	resp := resolveKnownRepos(r.Context(), knownCwds, s.reposBaseDir, s.worktreesBaseDir, req)
	if strings.TrimSpace(req.FetchInto) != "" {
		path, ok := approvedMatch(resp.Matches, req.FetchInto)
		if !ok {
			writeJSONError(w, http.StatusForbidden, fmt.Sprintf("fetch_into %q is not an approved known repository on this peer", req.FetchInto))
			return
		}
		// Key lock & rate limit on canonical --git-common-dir so all checkouts of one repo
		// (e.g. bare+worktrees) share one lock and fetch throttle.
		canonCommon := canonicalRepoCommonDir(r.Context(), path)
		unlock := s.lockRepo("existing:" + canonCommon)
		rep, fetchErr := ensureForkCommits(r.Context(), path, req.OriginURL, req.Want, func() error {
			if p.MaxPermission == core.PermAsk {
				return errFetchPermissionDenied
			}
			if !s.allowRepoFetch(canonCommon) {
				return errFetchRateLimited
			}
			return nil
		})
		unlock()
		if errors.Is(fetchErr, errFetchPermissionDenied) {
			writeJSONError(w, http.StatusForbidden, fetchErr.Error())
			return
		}
		if errors.Is(fetchErr, errFetchRateLimited) {
			writeJSONError(w, http.StatusTooManyRequests, fetchErr.Error())
			return
		}
		resp.Fetch = &rep
	}
	writeJSON(w, http.StatusOK, resp)
}

// approvedMatch returns the canonical path of the match equal to raw (after ~ expansion
// and symlink resolution): only repos this peer itself reports may be written to.
func approvedMatch(matches []RepoMatch, raw string) (string, bool) {
	raw = core.ExpandHome(strings.TrimSpace(raw))
	if raw == "" {
		return "", false
	}
	want := filepath.Clean(raw)
	if real, err := filepath.EvalSymlinks(want); err == nil {
		want = real
	}
	for _, m := range matches {
		cand := filepath.Clean(m.Path)
		if real, err := filepath.EvalSymlinks(cand); err == nil {
			cand = real
		}
		if cand == want {
			return cand, true
		}
	}
	return "", false
}

func (s *Server) handleForkStatus(w http.ResponseWriter, r *http.Request, p store.PeerRecord) {
	forkID := strings.TrimSpace(r.URL.Query().Get("fork_id"))
	if forkID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing fork_id query parameter")
		return
	}
	flightKey := p.ID + ":" + forkID
	s.mu.Lock()
	inFlight := s.inflightForks[flightKey]
	s.mu.Unlock()
	if inFlight {
		writeJSON(w, http.StatusOK, ForkStatusResponse{Status: "in_flight"})
		return
	}
	rec, err := s.store.GetForkRequest(p.ID, forkID)
	if err != nil || rec == nil {
		writeJSONError(w, http.StatusNotFound, "fork_id not found")
		return
	}
	resp := ForkStatusResponse{Status: rec.Status}
	if (rec.Status == "dispatched" || rec.Status == "created") && rec.TaskID != "" {
		state := core.StateIdle
		cwd := rec.WorktreePath
		isolated := false
		if snap, ok := s.mgr.Snapshot(rec.TaskID); ok {
			state = snap.Task.State
			cwd = snap.Task.Cwd
			if snap.Task.ForkedFrom != nil {
				isolated = snap.Task.ForkedFrom.Isolated
			}
		}
		resp.Fork = &ForkResponse{
			TaskID:       rec.TaskID,
			Branch:       rec.Branch,
			Cwd:          cwd,
			WorktreePath: rec.WorktreePath,
			State:        state,
			Isolated:     isolated,
			Duplicate:    true,
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleFork(w http.ResponseWriter, r *http.Request, p store.PeerRecord) {
	if r.Method == http.MethodGet {
		s.handleForkStatus(w, r, p)
		return
	}
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "POST or GET required")
		return
	}

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(2 * time.Minute))
	_ = rc.SetWriteDeadline(time.Now().Add(2 * time.Minute))

	r.Body = http.MaxBytesReader(w, r.Body, MaxForkBundleBytes+MaxForkMetadataBytes+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "multipart/form-data required: "+err.Error())
		return
	}

	var bundle core.ForkBundle
	var hasMeta bool
	var tmpBundlePath string
	defer func() {
		if tmpBundlePath != "" {
			_ = os.Remove(tmpBundlePath)
		}
	}()

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "read multipart: "+err.Error())
			return
		}
		switch part.FormName() {
		case "metadata":
			lim := io.LimitReader(part, MaxForkMetadataBytes+1)
			raw, readErr := io.ReadAll(lim)
			_ = part.Close()
			if readErr != nil || len(raw) > MaxForkMetadataBytes {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "metadata too large")
				return
			}
			if err := json.Unmarshal(raw, &bundle); err != nil {
				writeJSONError(w, http.StatusBadRequest, "invalid ForkBundle JSON: "+err.Error())
				return
			}
			hasMeta = true
		case "bundle":
			if tmpBundlePath != "" {
				_ = part.Close()
				writeJSONError(w, http.StatusBadRequest, "duplicate bundle part")
				return
			}
			tmp, tmpErr := os.CreateTemp("", "dxh-in-bundle-*.bundle")
			if tmpErr != nil {
				_ = part.Close()
				writeJSONError(w, http.StatusInternalServerError, "create temp bundle file")
				return
			}
			tmpBundlePath = tmp.Name()
			_ = os.Chmod(tmpBundlePath, 0o600)
			n, copyErr := io.Copy(tmp, io.LimitReader(part, MaxForkBundleBytes+1))
			_ = tmp.Close()
			_ = part.Close()
			if copyErr != nil {
				writeJSONError(w, http.StatusBadRequest, "read git bundle: "+copyErr.Error())
				return
			}
			if n > MaxForkBundleBytes {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "git bundle exceeds 100 MiB limit")
				return
			}
		default:
			_ = part.Close()
		}
	}

	if !hasMeta {
		writeJSONError(w, http.StatusBadRequest, "missing metadata part")
		return
	}
	if bundle.Version != core.ForkBundleVersion {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("unsupported ForkBundle version %d (expected %d)", bundle.Version, core.ForkBundleVersion))
		return
	}
	if strings.TrimSpace(bundle.ForkID) == "" {
		writeJSONError(w, http.StatusBadRequest, "missing fork_id")
		return
	}
	if bundle.PermissionMode != "" && bundle.PermissionMode != core.PermAuto && bundle.PermissionMode != core.PermAsk {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid permission_mode %q", bundle.PermissionMode))
		return
	}
	if bundle.BaseCommit != "" && !IsValidHexSHA(bundle.BaseCommit) {
		writeJSONError(w, http.StatusBadRequest, "invalid base_commit SHA")
		return
	}
	if bundle.WIPCommit != "" && !IsValidHexSHA(bundle.WIPCommit) {
		writeJSONError(w, http.StatusBadRequest, "invalid wip_commit SHA")
		return
	}
	if bundle.RootCommit != "" && !IsValidHexSHA(bundle.RootCommit) {
		writeJSONError(w, http.StatusBadRequest, "invalid root_commit SHA")
		return
	}

	// Guard against concurrent duplicate retries while the first build is still in flight.
	flightKey := p.ID + ":" + bundle.ForkID
	s.mu.Lock()
	if s.inflightForks[flightKey] {
		s.mu.Unlock()
		writeJSONError(w, http.StatusConflict, "fork_id already in progress; retry shortly")
		return
	}
	s.inflightForks[flightKey] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.inflightForks, flightKey)
		s.mu.Unlock()
	}()

	// Check durable idempotency for already-created/dispatched forks BEFORE destination validation.
	existingReq, _ := s.store.GetForkRequest(p.ID, bundle.ForkID)
	if existingReq != nil {
		switch existingReq.Status {
		case "dispatched":
			state := core.StateIdle
			cwd := existingReq.WorktreePath
			isolated := bundle.DestMode == "" || bundle.DestMode == "isolated"
			if snap, ok := s.mgr.Snapshot(existingReq.TaskID); ok {
				state = snap.Task.State
				cwd = snap.Task.Cwd
				if snap.Task.ForkedFrom != nil {
					isolated = snap.Task.ForkedFrom.Isolated
				}
			}
			writeJSON(w, http.StatusOK, ForkResponse{
				TaskID:       existingReq.TaskID,
				Branch:       existingReq.Branch,
				Cwd:          cwd,
				WorktreePath: existingReq.WorktreePath,
				State:        state,
				Isolated:     isolated,
				Duplicate:    true,
			})
			return
		case "created":
			// Task was committed atomically before a prior crash; dispatch initial prompt only
			// if it wasn't already accepted by the manager (which clears PendingHandoff / starts run).
			alreadyDispatched := false
			if snap, ok := s.mgr.Snapshot(existingReq.TaskID); ok {
				if snap.NativeID != "" || snap.Task.State == core.StateRunning || (strings.TrimSpace(bundle.HandoffContext) != "" && !snap.PendingHandoff) {
					alreadyDispatched = true
				}
			}
			if !alreadyDispatched && strings.TrimSpace(bundle.Prompt) != "" {
				if err := s.dispatchForkPrompt(existingReq.TaskID, bundle.Prompt, bundle.Attachments); err != nil {
					writeJSONError(w, http.StatusInternalServerError, "retry initial prompt dispatch: "+err.Error())
					return
				}
			}
			existingReq.Status = "dispatched"
			if err := s.store.UpsertForkRequest(*existingReq); err != nil {
				writeJSONError(w, http.StatusInternalServerError, "persist dispatched state: "+err.Error())
				return
			}
			state := core.StateIdle
			cwd := existingReq.WorktreePath
			isolated := bundle.DestMode == "" || bundle.DestMode == "isolated"
			if snap, ok := s.mgr.Snapshot(existingReq.TaskID); ok {
				state = snap.Task.State
				cwd = snap.Task.Cwd
				if snap.Task.ForkedFrom != nil {
					isolated = snap.Task.ForkedFrom.Isolated
				}
			}
			writeJSON(w, http.StatusOK, ForkResponse{
				TaskID:       existingReq.TaskID,
				Branch:       existingReq.Branch,
				Cwd:          cwd,
				WorktreePath: existingReq.WorktreePath,
				State:        state,
				Isolated:     isolated,
				Duplicate:    true,
			})
			return
		}
	}

	destMode := strings.ToLower(strings.TrimSpace(bundle.DestMode))
	if destMode == "" {
		destMode = "isolated"
	}

	// Validate & canonicalise destination BEFORE pending cleanup or acquiring a per-repo lock
	// so invalid/unapproved paths can never pollute repoLocks and equivalent checkouts serialize.
	var (
		validPath     string
		repoKey       string
		parentRepoDir string
	)
	switch destMode {
	case "isolated":
		mirrorRoot := IsolatedMirrorDir(s.reposBaseDir, bundle.RepoName, bundle.RootCommit)
		repoKey = "isolated:" + mirrorRoot
		parentRepoDir = filepath.Join(mirrorRoot, "bare.git")
	case "existing":
		var vErr error
		validPath, vErr = s.validateExistingRepoDest(r.Context(), bundle)
		if vErr != nil {
			writeJSONError(w, http.StatusForbidden, vErr.Error())
			return
		}
		canonCommon := canonicalRepoCommonDir(r.Context(), validPath)
		repoKey = "existing:" + canonCommon
		parentRepoDir = canonCommon
	case "new_dir":
		var vErr error
		validPath, vErr = validateNewDirDest(bundle.DestPath)
		if vErr != nil {
			// If a prior pending crash initialized this exact new_dir, clean it before re-validating.
			if existingReq != nil && existingReq.Status == "pending" && existingReq.TaskID == "" && existingReq.WorktreePath != "" {
				exp := filepath.Clean(core.ExpandHome(strings.TrimSpace(bundle.DestPath)))
				if real, err := filepath.EvalSymlinks(exp); err == nil {
					exp = real
				}
				if filepath.Clean(existingReq.WorktreePath) == exp {
					_ = os.RemoveAll(existingReq.WorktreePath)
					validPath, vErr = validateNewDirDest(bundle.DestPath)
				}
			}
			if vErr != nil {
				writeJSONError(w, http.StatusForbidden, vErr.Error())
				return
			}
		}
		repoKey = "new_dir:" + validPath
	default:
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("unknown dest_mode %q", destMode))
		return
	}

	// Acquire per-repo mutex on the canonical repo key BEFORE pending cleanup & materialization.
	unlock := s.lockRepo(repoKey)

	// Prior crash mid-materialization (no task committed yet): clean partial worktree under
	// the repo lock, checking that the worktree's branch still matches before deleting.
	if existingReq != nil && existingReq.Status == "pending" && existingReq.TaskID == "" && existingReq.WorktreePath != "" {
		discardMaterializedForkIfBranchMatches(destMode, parentRepoDir, MaterializeResult{
			WorktreePath: existingReq.WorktreePath,
			Branch:       existingReq.Branch,
		})
	}

	// Record durable pending state BEFORE creating any worktree on disk.
	reqRec := store.ForkRequestRecord{
		PeerID: p.ID,
		ForkID: bundle.ForkID,
		Status: "pending",
	}
	if destMode == "new_dir" {
		reqRec.WorktreePath = validPath
	}
	if err := s.store.UpsertForkRequest(reqRec); err != nil {
		unlock()
		writeJSONError(w, http.StatusInternalServerError, "persist fork request: "+err.Error())
		return
	}

	// Protect the allocated worktree from concurrent /fork gc until CreateForkedTask commits or fails.
	var untrackPending func()
	releasePending := func() {
		if untrackPending != nil {
			untrackPending()
			untrackPending = nil
		}
	}
	defer releasePending()

	if destMode == "new_dir" {
		untrackPending = s.mgr.TrackPendingForkWorktree(validPath)
	}
	onAlloc := func(wtPath, branch string) error {
		reqRec.WorktreePath = wtPath
		reqRec.Branch = branch
		if err := s.store.UpsertForkRequest(reqRec); err != nil {
			return err
		}
		releasePending()
		untrackPending = s.mgr.TrackPendingForkWorktree(wtPath)
		return nil
	}

	var mat MaterializeResult
	switch destMode {
	case "isolated":
		mat, err = materializeIsolatedFork(r.Context(), s.reposBaseDir, s.worktreesBaseDir, bundle, tmpBundlePath, onAlloc)
	case "existing":
		mat, err = materializeExistingFork(r.Context(), validPath, s.worktreesBaseDir, bundle, tmpBundlePath, onAlloc)
	case "new_dir":
		mat, err = MaterializeNewDirFork(r.Context(), validPath, bundle, tmpBundlePath)
	}
	if err != nil {
		// Belt-and-suspenders cleanup under the repo lock with a fresh context so a failed
		// or cancelled materialize leaves no worktree, lockfile or dxh/fork-* branch behind.
		if reqRec.WorktreePath != "" {
			discardMaterializedForkIfBranchMatches(destMode, parentRepoDir, MaterializeResult{
				WorktreePath: reqRec.WorktreePath,
				Branch:       reqRec.Branch,
			})
			reqRec.WorktreePath = ""
			reqRec.Branch = ""
			_ = s.store.UpsertForkRequest(reqRec)
		}
		unlock()
		writeJSONError(w, http.StatusUnprocessableEntity, "materialize fork: "+err.Error())
		return
	}
	unlock()

	reqRec.WorktreePath = mat.WorktreePath
	reqRec.Branch = mat.Branch
	if err := s.store.UpsertForkRequest(reqRec); err != nil {
		discardMaterializedForkIfBranchMatches(destMode, parentRepoDir, mat)
		reqRec.WorktreePath = ""
		reqRec.Branch = ""
		_ = s.store.UpsertForkRequest(reqRec)
		writeJSONError(w, http.StatusInternalServerError, "update fork request: "+err.Error())
		return
	}

	// Resolve harness & apply receiver permission ceiling.
	harness, harnessNote := resolveInstalledHarness(bundle.Harness)
	perm := applyReceiverPermissionCeiling(bundle.PermissionMode, p.MaxPermission, s.mgr.ProviderPermissions(harness).DefaultMode)
	model, effort := bundle.Model, bundle.Effort
	if harness != bundle.Harness {
		model, effort = "", ""
	}
	model, effort = discover.ProfileFor(harness).NormalizeModelEffort(model, effort)

	// Derive authoritative lineage strictly from authenticated peer & receiver materialization.
	origin := bundle.Origin
	origin.SourcePeerID = p.ID
	origin.SourcePeer = p.Name
	origin.Isolated = mat.Isolated
	origin.ForkID = bundle.ForkID
	if origin.ForkedAt.IsZero() {
		origin.ForkedAt = time.Now()
	}
	if origin.SourceRepo == "" {
		origin.SourceRepo = bundle.RepoName
	}
	if origin.BaseCommit == "" {
		origin.BaseCommit = bundle.BaseCommit
	}
	if origin.WIPCommit == "" {
		origin.WIPCommit = bundle.WIPCommit
	}

	handoff := strings.TrimSpace(bundle.HandoffContext)
	if origin.SourceCwd != "" && mat.WorkCwd != "" {
		boundary := fmt.Sprintf("WORKSPACE BOUNDARY: This session is a remote fork from %s:%s%s. Your working directory is %s. Work strictly inside %s.",
			p.Name, origin.SourceCwd, branchSuffix(origin.SourceBranch, " (branch %s)"), mat.WorkCwd, mat.WorkCwd)
		boundary += "\n" + forkDependencyNote
		if handoff != "" {
			handoff = boundary + "\n\n" + handoff
		} else {
			handoff = boundary
		}
	}

	title := strings.TrimSpace(bundle.Title)
	if title == "" {
		title = fmt.Sprintf("fork: %s", bundle.RepoName)
	}
	var notes []string
	if harnessNote != "" {
		notes = append(notes, harnessNote)
	}
	if bundle.PermissionMode != "" && perm != bundle.PermissionMode {
		// Otherwise an unattended fork just sits waiting for approvals nobody expects.
		notes = append(notes, fmt.Sprintf("Permission mode lowered from %s to %s by this peer's limits.", bundle.PermissionMode, perm))
	}
	sysNote := fmt.Sprintf("⑂ Remote fork from %s:%s%s → branch %s", p.Name, origin.SourceCwd, branchSuffix(origin.SourceBranch, " (%s)"), mat.Branch)
	if len(notes) > 0 {
		sysNote += "\n" + strings.Join(notes, "\n")
	}

	task := core.Task{
		Name:           title,
		CustomName:     true,
		Cwd:            mat.WorkCwd,
		ActiveHarness:  harness,
		Model:          model,
		Effort:         effort,
		PermissionMode: perm,
		ForkedFrom:     &origin,
		PendingHandoff: handoff,
	}
	// Commit task, initial run, and fork_requests(status="created") atomically in one SQLite transaction.
	createdTask, err := s.mgr.CreateForkedTask(task, bundle.History, sysNote, &reqRec)
	if err != nil {
		// No task points at the worktree: remove it and clear the pending record so a later
		// retry can never delete another fork that reuses the freed name.
		discardMaterializedFork(destMode, parentRepoDir, mat)
		reqRec.WorktreePath = ""
		reqRec.Branch = ""
		_ = s.store.UpsertForkRequest(reqRec)
		writeJSONError(w, http.StatusInternalServerError, "create forked task: "+err.Error())
		return
	}
	releasePending()
	reqRec.TaskID = createdTask.ID
	reqRec.Status = "created"

	dispatchedPrompt := false
	if strings.TrimSpace(bundle.Prompt) != "" {
		if err := s.dispatchForkPrompt(createdTask.ID, bundle.Prompt, bundle.Attachments); err != nil {
			notes = append(notes, "initial prompt dispatch failed: "+err.Error())
		} else {
			dispatchedPrompt = true
		}
	}
	// Persist "dispatched" BEFORE awaitForkLaunch so a client timeout or process restart
	// during the 10s launch wait never leaves status="created" or double-dispatches the prompt.
	reqRec.Status = "dispatched"
	if err := s.store.UpsertForkRequest(reqRec); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "persist dispatched fork state: "+err.Error())
		return
	}
	if dispatchedPrompt {
		if failure := s.awaitForkLaunch(r.Context(), createdTask.ID, forkLaunchWait); failure != "" {
			notes = append(notes, "initial prompt failed on this peer: "+failure)
		}
	}

	state := createdTask.State
	if snap, ok := s.mgr.Snapshot(createdTask.ID); ok {
		state = snap.Task.State
	}
	writeJSON(w, http.StatusOK, ForkResponse{
		TaskID:       createdTask.ID,
		Branch:       mat.Branch,
		Cwd:          mat.WorkCwd,
		WorktreePath: mat.WorktreePath,
		State:        state,
		Isolated:     mat.Isolated,
		Notes:        notes,
	})
}

func (s *Server) dispatchForkPrompt(taskID, prompt string, atts []core.ForkAttachment) error {
	if len(atts) == 0 {
		return s.mgr.SendPrompt(taskID, prompt)
	}
	var coreAtts []core.Attachment
	attDir := filepath.Join(os.TempDir(), "dxh-fork-atts", taskID)
	_ = os.MkdirAll(attDir, 0o700)
	for i, a := range atts {
		raw, err := base64.StdEncoding.DecodeString(a.Data)
		if err != nil || len(raw) == 0 {
			continue
		}
		name := filepath.Base(strings.TrimSpace(a.Name))
		if name == "" || name == "." || name == "/" {
			name = fmt.Sprintf("attachment-%d.png", i+1)
		}
		dst := filepath.Join(attDir, name)
		if err := os.WriteFile(dst, raw, 0o600); err != nil {
			continue
		}
		coreAtts = append(coreAtts, core.Attachment{
			Path:     dst,
			Name:     name,
			MimeType: a.MimeType,
		})
	}
	if len(coreAtts) == 0 {
		return s.mgr.SendPrompt(taskID, prompt)
	}
	return s.mgr.SendPromptWithAttachments(taskID, prompt, coreAtts)
}

func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request, p store.PeerRecord) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "GET required")
		return
	}
	snaps := s.mgr.TasksForSourcePeer(p.ID)
	out := make([]PeerTaskSummary, 0, len(snaps))
	for _, sn := range snaps {
		branch, _ := manager.GitReadOnly(r.Context(), sn.Task.Cwd, "rev-parse", "--abbrev-ref", "HEAD")
		summary := PeerTaskSummary{
			TaskID:        sn.Task.ID,
			Name:          sn.Task.Name,
			State:         sn.Task.State,
			NeedsInput:    sn.Task.State == core.StateNeedsInput || sn.PendingInput != nil,
			AttentionNote: sn.Task.AttentionNote,
			Branch:        branch,
			Cwd:           sn.Task.Cwd,
			Project:       taskProject(sn.Task.Cwd),
			UpdatedAt:     sn.Task.UpdatedAt,
		}
		if sn.Task.ForkedFrom != nil {
			summary.SourceRepo = sn.Task.ForkedFrom.SourceRepo
			summary.BaseCommit = sn.Task.ForkedFrom.BaseCommit
		}
		out = append(out, summary)
	}
	writeJSON(w, http.StatusOK, TasksResponse{
		PeerName: s.peerName,
		Tasks:    out,
	})
}

func (s *Server) handleExportDelta(w http.ResponseWriter, r *http.Request, p store.PeerRecord) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req ExportDeltaRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	snap, ok := s.mgr.Snapshot(strings.TrimSpace(req.TaskID))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "task not found")
		return
	}
	// Enforce ownership strictly by authenticated peer_id.
	if snap.Task.ForkedFrom == nil || snap.Task.ForkedFrom.SourcePeerID != p.ID {
		writeJSONError(w, http.StatusForbidden, "task is not owned by this peer")
		return
	}
	since := strings.TrimSpace(req.SinceCommit)
	if since == "" {
		since = snap.Task.ForkedFrom.BaseCommit
	}
	exportID, _ := core.RandomToken(24)
	bundlePath, _, tipCommit, hasChanges, err := ExportDeltaBundle(r.Context(), snap.Task.Cwd, since, exportID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "export delta: "+err.Error())
		return
	}
	if !hasChanges {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	defer os.Remove(bundlePath)

	f, err := os.Open(bundlePath)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "open export bundle")
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-DXH-Tip-Commit", tipCommit)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request, p store.PeerRecord) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	if p.MaxPermission == core.PermAsk {
		writeJSONError(w, http.StatusForbidden, "peer max_permission=ask cannot trigger host updates")
		return
	}
	if s.onUpdate == nil {
		writeJSONError(w, http.StatusNotImplemented, "remote self-update is not enabled on this peer")
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(2 * time.Minute))
	_ = rc.SetWriteDeadline(time.Now().Add(2 * time.Minute))

	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var req UpdatePeerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSONError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if req.Force {
		writeJSONError(w, http.StatusForbidden, "remote peer updates do not permit force reinstall")
		return
	}
	if target := strings.TrimSpace(req.TargetVersion); target != "" {
		cmp, ok := core.CompareVersions(target, core.Version)
		if !ok {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("invalid target_version %q", target))
			return
		}
		if cmp < 0 {
			writeJSONError(w, http.StatusForbidden, fmt.Sprintf("remote peer downgrade to %s is not permitted (running v%s)", target, strings.TrimPrefix(core.Version, "v")))
			return
		}
	}
	resp, err := s.onUpdate(r.Context(), req)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if resp.PeerName == "" {
		resp.PeerName = s.peerName
	}
	if resp.PreviousVersion == "" {
		resp.PreviousVersion = core.Version
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) validateExistingRepoDest(ctx context.Context, b core.ForkBundle) (string, error) {
	if strings.TrimSpace(core.ExpandHome(b.DestPath)) == "" {
		return "", errors.New("dest_path required for dest_mode=existing")
	}
	// Only permit paths that this receiver's own resolve-repo returns!
	knownCwds, _ := s.store.ListKnownRepoCwds()
	resolved := resolveKnownRepos(ctx, knownCwds, s.reposBaseDir, s.worktreesBaseDir, ResolveRepoRequest{
		RepoName:   b.RepoName,
		OriginURL:  b.OriginURL,
		RootCommit: b.RootCommit,
		BaseCommit: b.BaseCommit,
	})
	if path, ok := approvedMatch(resolved.Matches, b.DestPath); ok {
		return path, nil
	}
	return "", fmt.Errorf("dest_path %q is not an approved known repository on this peer", b.DestPath)
}

func validateNewDirDest(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("dest_path required for dest_mode=new_dir")
	}
	if strings.Contains(raw, "..") {
		return "", errors.New("dest_path must not contain '..'")
	}
	expanded := core.ExpandHome(raw)
	if !filepath.IsAbs(expanded) {
		return "", errors.New("dest_path must be absolute or start with ~/")
	}
	clean := filepath.Clean(expanded)
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("cannot resolve home directory")
	}
	homeClean := filepath.Clean(home)
	if realHome, err := filepath.EvalSymlinks(homeClean); err == nil {
		homeClean = realHome
	}
	// Resolve existing ancestor to guard against symlink escapes outside home.
	checkPath := clean
	for {
		if real, err := filepath.EvalSymlinks(checkPath); err == nil {
			rel, _ := filepath.Rel(checkPath, clean)
			clean = filepath.Join(real, rel)
			break
		}
		parent := filepath.Dir(checkPath)
		if parent == checkPath {
			break
		}
		checkPath = parent
	}
	if !strings.HasPrefix(clean, homeClean+string(filepath.Separator)) {
		return "", fmt.Errorf("dest_path %q must be inside user home directory", raw)
	}
	dxhDir := filepath.Join(homeClean, ".dxh")
	if clean == dxhDir || strings.HasPrefix(clean, dxhDir+string(filepath.Separator)) {
		return "", errors.New("dest_path cannot target ~/.dxh internals")
	}
	if st, err := os.Stat(clean); err == nil {
		if !st.IsDir() {
			return "", errors.New("dest_path exists and is not a directory")
		}
		entries, err := os.ReadDir(clean)
		if err != nil || len(entries) > 0 {
			return "", errors.New("dest_path already exists and is not empty")
		}
	}
	return clean, nil
}

func resolveInstalledHarness(want core.Harness) (core.Harness, string) {
	if want != "" && discover.HarnessInstalled(want) {
		return want, ""
	}
	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude} {
		if discover.HarnessInstalled(h) {
			if want != "" {
				return h, fmt.Sprintf("Requested harness %s is not installed on this peer — fell back to %s.", want, h)
			}
			return h, ""
		}
	}
	if want != "" {
		return want, ""
	}
	return core.HarnessAgy, ""
}

func installedHarnesses() []core.Harness {
	var out []core.Harness
	for _, h := range []core.Harness{core.HarnessAgy, core.HarnessCodex, core.HarnessClaude} {
		if discover.HarnessInstalled(h) {
			out = append(out, h)
		}
	}
	return out
}

// applyReceiverPermissionCeiling strictly enforces the most restrictive mode across
// requested, peerMax, and receiverDefault (PermAsk always wins over PermAuto).
// ApplyReceiverPermissionCeiling caps a peer's requested permission mode by the peer record's
// MaxPermission and the receiver's harness default.
func ApplyReceiverPermissionCeiling(requested, peerMax, receiverDefault core.PermissionMode) core.PermissionMode {
	return applyReceiverPermissionCeiling(requested, peerMax, receiverDefault)
}

func applyReceiverPermissionCeiling(requested, peerMax, receiverDefault core.PermissionMode) core.PermissionMode {
	if requested == core.PermAsk || peerMax == core.PermAsk || receiverDefault == core.PermAsk {
		return core.PermAsk
	}
	if requested == core.PermAuto {
		return core.PermAuto
	}
	if receiverDefault == core.PermAuto {
		return core.PermAuto
	}
	return core.PermAsk
}

func bearerToken(hdr string) string {
	hdr = strings.TrimSpace(hdr)
	if len(hdr) < 7 || !strings.EqualFold(hdr[:7], "Bearer ") {
		return ""
	}
	return strings.TrimSpace(hdr[7:])
}

func detectTailscaleIPv4() string {
	for _, ip4 := range core.LocalIPv4s() {
		if core.IsTailscaleIP(ip4) {
			return ip4.String()
		}
	}
	return ""
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

var _ = sql.ErrNoRows

// forkLaunchWait bounds how long a prompted fork waits for its harness to start, so a
// harness that can't launch on this peer is reported instead of answered with "running".
var forkLaunchWait = 10 * time.Second

// forkDependencyNote follows the workspace boundary in every remote fork's handoff: git
// carries only tracked and untracked source files, never installed dependencies.
const forkDependencyNote = "DEPENDENCIES: This is a fresh worktree, so installed dependencies (node_modules, a Python venv, vendor/ or build caches) are not here. Install them before building or testing if they're missing."

// awaitForkLaunch waits until the task's harness has a native session (launched) or the
// task errors, returning the error text; "" when launched or still starting at the deadline.
func (s *Server) awaitForkLaunch(ctx context.Context, taskID string, wait time.Duration) string {
	deadline := time.Now().Add(wait)
	for {
		snap, ok := s.mgr.Snapshot(taskID)
		if !ok || snap.NativeID != "" {
			return ""
		}
		if snap.Task.State == core.StateError {
			note := strings.TrimSpace(snap.Task.AttentionNote)
			// AttentionNote is shortened with "…"; prefer the full timeline line it came from.
			prefix := strings.TrimSuffix(note, "…")
			for i := len(snap.Timeline) - 1; i >= 0 && prefix != ""; i-- {
				if txt := strings.TrimSpace(snap.Timeline[i].Text); strings.HasPrefix(txt, prefix) {
					return txt
				}
			}
			if note != "" {
				return note
			}
			return "harness failed to start"
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return ""
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// branchSuffix formats branch with layout, or returns "" for a detached HEAD.
func branchSuffix(branch, layout string) string {
	if strings.TrimSpace(branch) == "" {
		return ""
	}
	return fmt.Sprintf(layout, branch)
}

// discardMaterializedFork removes a worktree (and its fork branch) that was materialized
// for a fork that failed or whose task could not be created. Always uses a fresh context
// and -f -f so locked worktrees and branches are removed cleanly.
func discardMaterializedFork(destMode, parentRepoDir string, mat MaterializeResult) {
	if mat.WorktreePath == "" {
		return
	}
	if destMode == "new_dir" {
		_ = os.RemoveAll(mat.WorktreePath)
		return
	}
	manager.RemoveWorktreeAndBranch(parentRepoDir, mat.WorktreePath, mat.Branch)
}

func discardMaterializedForkIfBranchMatches(destMode, parentRepoDir string, mat MaterializeResult) {
	if mat.WorktreePath == "" {
		return
	}
	if destMode == "new_dir" {
		_ = os.RemoveAll(mat.WorktreePath)
		return
	}
	manager.RemoveWorktreeIfBranchMatches(parentRepoDir, mat.WorktreePath, mat.Branch)
}
