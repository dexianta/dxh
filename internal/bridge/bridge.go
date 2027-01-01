package bridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/manager"
)

// DefaultSocketPath returns $DXH_BRIDGE_SOCK if set, otherwise ~/.dxh/bridge.sock.
func DefaultSocketPath() string {
	if v := strings.TrimSpace(os.Getenv("DXH_BRIDGE_SOCK")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".dxh", "bridge.sock")
}

// Server exposes Manager's cross-session operations over a local Unix socket
// so `dxh mcp` (invoked by agy, codex, or claude) can bridge agents together.
type Server struct {
	sockPath string
	sockInfo os.FileInfo // identity of the socket file we created; Close only unlinks this exact file
	mgr      *manager.Manager
	ln       net.Listener
	srv      *http.Server
	inFlight atomic.Int64 // requests being served
}

// ErrBridgeInUse is returned by Start when another live dxh already serves the socket path.
var ErrBridgeInUse = errors.New("another dxh bridge is already listening")

// Start listens on sockPath (DefaultSocketPath() when empty) and serves the bridge.
//
// A socket path answered by a live bridge (e.g. a dxh server for another database, or an
// older dxh) is never taken over: Start returns ErrBridgeInUse and the caller
// decides whether to fall back to a private path. Only a stale socket file (nobody
// accepting) is replaced.
func Start(mgr *manager.Manager, sockPath string) (*Server, error) {
	if sockPath == "" {
		sockPath = DefaultSocketPath()
	}
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
		return nil, err
	}
	if fi, err := os.Lstat(sockPath); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("bridge socket path %s exists and is not a socket", sockPath)
		}
		if c, derr := net.DialTimeout("unix", sockPath, time.Second); derr == nil {
			_ = c.Close()
			return nil, fmt.Errorf("%w at %s", ErrBridgeInUse, sockPath)
		}
		_ = os.Remove(sockPath) // stale socket left by a crashed dxh
	}

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, fmt.Errorf("listen bridge socket: %w", err)
	}
	// net.UnixListener unlinks its path on Close by default, even when another dxh has
	// since replaced the file; Close below does a guarded unlink instead.
	if ul, ok := ln.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = os.Chmod(sockPath, 0o600)
	info, err := os.Lstat(sockPath)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("stat bridge socket: %w", err)
	}

	s := &Server{sockPath: sockPath, sockInfo: info, mgr: mgr, ln: ln}
	handler := NewHandler(mgr)
	s.srv = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.inFlight.Add(1)
		defer s.inFlight.Add(-1)
		handler.ServeHTTP(w, r)
	}), ConnContext: withPeerPID}
	go func() { _ = s.srv.Serve(ln) }()
	return s, nil
}

// InFlight is how many requests the bridge is serving: a `dxh send --wait` waiting on its
// reply, say. A server leaving when idle waits for them (docs/server.md §8.2).
func (s *Server) InFlight() int {
	if s == nil {
		return 0
	}
	return int(s.inFlight.Load())
}

// SocketPath returns the path this server listens on.
func (s *Server) SocketPath() string {
	if s == nil {
		return ""
	}
	return s.sockPath
}

// PrivateSocketPath returns a per-process socket path next to sockPath, used when the
// shared path is owned by another live dxh.
func PrivateSocketPath(sockPath string, pid int) string {
	if sockPath == "" {
		sockPath = DefaultSocketPath()
	}
	return filepath.Join(filepath.Dir(sockPath), fmt.Sprintf("bridge-%d.sock", pid))
}

// NewHandler returns the HTTP handler backing the dxh cross-harness bridge.
func NewHandler(mgr *manager.Manager) http.Handler {
	s := &Server{mgr: mgr}
	mux := http.NewServeMux()
	mux.HandleFunc("/sessions", s.handleListSessions)
	mux.HandleFunc("/read", s.handleReadSession)
	mux.HandleFunc("/send", s.handleSendMessage)
	mux.HandleFunc("/spawn", s.handleSpawnSession)
	mux.HandleFunc("GET /hq/index", s.handleHQIndex)
	mux.HandleFunc("GET /hq/topics", s.handleHQTopics)
	mux.HandleFunc("POST /hq/topics", s.handleHQTopicSet)
	mux.HandleFunc("GET /hq/topic", s.handleHQTopic)
	mux.HandleFunc("GET /hq/search", s.handleHQSearch)
	mux.HandleFunc("POST /hq/log", s.handleHQLog)
	mux.HandleFunc("POST /hq/topics/auto", s.handleHQTopicsAuto)
	mux.HandleFunc("GET /cron/jobs", s.handleCronList)
	mux.HandleFunc("POST /cron/jobs", s.handleCronCreate)
	mux.HandleFunc("GET /cron/runs", s.handleCronRuns)
	mux.HandleFunc("POST /cron/update", s.handleCronUpdate)
	mux.HandleFunc("POST /cron/toggle", s.handleCronToggle)
	mux.HandleFunc("POST /cron/run", s.handleCronRun)
	mux.HandleFunc("POST /cron/delete", s.handleCronDelete)
	return mux
}

func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.srv.Shutdown(ctx)
	// Only unlink the path if it is still the socket we created: a later dxh may have
	// replaced a path we no longer own, and deleting it would cut that dxh off.
	if s.sockInfo != nil {
		if cur, err := os.Lstat(s.sockPath); err == nil && os.SameFile(cur, s.sockInfo) {
			_ = os.Remove(s.sockPath)
		}
	}
	return nil
}

// TokenHeader carries the calling session's DXH_TASK_TOKEN on bridge requests.
const TokenHeader = "X-Dxh-Task-Token"

// TokenEnv is the environment variable dxh sets on each harness subprocess.
const TokenEnv = "DXH_TASK_TOKEN"

// errUnknownToken is returned when a request carries a token no live session owns.
var errUnknownToken = errors.New("unknown " + TokenEnv + ": the calling session was killed or dxh was restarted, so this request can't be attributed to a live session; ask the user to run it")

// callerTask identifies which dxh session made the request, from two signals:
//
//  1. the X-Dxh-Task-Token header (DXH_TASK_TOKEN, set on every harness subprocess);
//     a token no live session owns is rejected;
//  2. the connecting process's PID (unix-socket peer credentials) and its ancestors:
//     a request made from inside a live session's harness process tree belongs to that
//     session even if the token was stripped from the environment.
//
// If both are present they must agree. ok=false means neither tied the request to a
// session; it is treated as the human user (the socket is 0600, so same-user only).
func (s *Server) callerTask(r *http.Request) (core.Task, bool, error) {
	var (
		byToken core.Task
		tokenOK bool
	)
	if tok := strings.TrimSpace(r.Header.Get(TokenHeader)); tok != "" {
		t, ok := s.mgr.TaskForBridgeToken(tok)
		if !ok {
			return core.Task{}, false, errUnknownToken
		}
		byToken, tokenOK = t, true
	}
	if pid := peerPIDFromContext(r.Context()); pid > 0 {
		if byTree, ok := s.mgr.TaskForProcessChain(processChain(pid, parentPID)); ok {
			if tokenOK && byTree.ID != byToken.ID {
				return core.Task{}, false, fmt.Errorf("caller identity mismatch: %s belongs to session %q but the request comes from session %q's process tree", TokenEnv, byToken.Name, byTree.Name)
			}
			return byTree, true, nil
		}
	}
	return byToken, tokenOK, nil
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	snaps := s.mgr.SortedSnapshots()
	type row struct {
		ID           string           `json:"id"`
		ParentTaskID string           `json:"parent_task_id,omitempty"`
		ForkedFrom   *core.ForkedFrom `json:"forked_from,omitempty"`
		Name         string           `json:"name"`
		Harness      core.Harness     `json:"harness"`
		State        core.TaskState   `json:"state"`
		Cwd          string           `json:"cwd"`
		LastActivity string           `json:"last_activity,omitempty"`
	}
	out := make([]row, 0, len(snaps))
	for _, sn := range snaps {
		out = append(out, row{
			ID:           sn.Task.ID,
			ParentTaskID: sn.Task.ParentTaskID,
			ForkedFrom:   sn.Task.ForkedFrom,
			Name:         sn.Task.Name,
			Harness:      sn.Task.ActiveHarness,
			State:        sn.Task.State,
			Cwd:          sn.Task.Cwd,
			LastActivity: sn.LastActivity,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

func (s *Server) handleReadSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Session string `json:"session"`
		Limit   int    `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	t, err := s.mgr.ResolveTask(req.Session)
	var snap manager.TaskSnapshot
	var ok bool
	if err == nil {
		snap, ok = s.mgr.Snapshot(t.ID)
		if !ok {
			snap, ok = s.mgr.ArchivedTaskSnapshot(t.ID)
		}
	} else {
		snap, ok = s.mgr.ArchivedTaskSnapshot(strings.TrimSpace(req.Session))
	}
	if !ok {
		if err == nil {
			err = fmt.Errorf("session %q not found", req.Session)
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	t = snap.Task
	limit := req.Limit
	if limit <= 0 {
		limit = 12
	}
	items := snap.Timeline
	if len(items) > limit {
		items = items[len(items)-limit:]
	}
	type msg struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	var out []msg
	for _, it := range items {
		txt := it.Text
		if it.Kind == "tool" && it.Tool != nil {
			txt = fmt.Sprintf("[%s] %s %s", it.Tool.Status, it.Tool.Name, it.Tool.Info)
		}
		out = append(out, msg{Kind: it.Kind, Text: txt})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session": t.Name,
		"harness": t.ActiveHarness,
		"state":   t.State,
		"items":   out,
	})
}

func (s *Server) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Session string `json:"session"`
		From    string `json:"from"`
		Message string `json:"message"`
		Wait    *bool  `json:"wait"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	wait := true
	if req.Wait != nil {
		wait = *req.Wait
	}
	caller, isSession, err := s.callerTask(r)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
		return
	}
	fromID := ""
	from := req.From
	if isSession {
		// The sender label is no longer self-reported for sessions.
		fromID = caller.ID
		from = caller.Name
		target, rerr := s.mgr.ResolveTask(req.Session)
		if rerr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": rerr.Error()})
			return
		}
		req.Session = target.ID
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()

	target, reply, err := s.mgr.SendAgentMessageWithSender(ctx, fromID, from, req.Session, req.Message, wait)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session": target.Name,
		"harness": target.ActiveHarness,
		"waited":  wait,
		"reply":   reply,
	})
}

func (s *Server) handleSpawnSession(w http.ResponseWriter, r *http.Request) {
	var req SpawnRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	h, ok := core.ParseHarness(req.Harness)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid harness (expected agy, codex, or claude)"})
		return
	}

	caller, isSession, err := s.callerTask(r)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error()})
		return
	}
	spawn := manager.SpawnRequest{Name: req.Name, Harness: h, Cwd: req.Cwd, Model: req.Model, Effort: req.Effort, TopicSlug: req.TopicSlug}
	fromID := ""
	from := req.ParentSession
	if isSession {
		// The child is capped at the caller's privileges whether or not a parent is given.
		spawn.CallerTaskID = caller.ID
		fromID = caller.ID
		from = caller.Name
	}
	if strings.TrimSpace(req.ParentSession) != "" {
		// An unknown or ambiguous parent is an error: silently creating an unlinked root
		// session would also drop the parent's permission clamp.
		parent, perr := s.mgr.ResolveTask(req.ParentSession)
		if perr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "parent session: " + perr.Error()})
			return
		}
		spawn.ParentTaskID = parent.ID
	}
	task, err := s.mgr.SpawnSession(spawn)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	reply := ""
	if strings.TrimSpace(req.Prompt) != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
		defer cancel()
		_, reply, err = s.mgr.SendAgentMessageWithSender(ctx, fromID, from, task.ID, req.Prompt, req.Wait)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":      task.ID,
		"name":    task.Name,
		"harness": task.ActiveHarness,
		"cwd":     task.Cwd,
		"reply":   reply,
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// --- MCP Stdio Server (`dxh mcp`) ---

// ServeMCPStdio runs a standard Model Context Protocol (MCP) JSON-RPC 2.0 server over r/w,
// proxying tool calls to the running dxh instance via sockPath.
func ServeMCPStdio(r io.Reader, w io.Writer, sockPath string) error {
	if sockPath == "" {
		sockPath = DefaultSocketPath()
	}
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", sockPath)
			},
		},
		// Match bridge server's 10m send/spawn wait timeout (+ margin) so long waits
		// never fail prematurely on the MCP client and trigger duplicate retries.
		Timeout: 11 * time.Minute,
	}
	return serveMCPWithClient(r, w, client, strings.TrimSpace(os.Getenv(TokenEnv)))
}

func serveMCPWithClient(r io.Reader, w io.Writer, client *http.Client, token string) error {

	br := bufio.NewReaderSize(r, 1024*1024)
	enc := json.NewEncoder(w)

	const maxMCPLineBytes = 8 << 20
	for {
		var buf bytes.Buffer
		truncated := false
		var err error
		for {
			frag, rErr := br.ReadSlice('\n')
			if !truncated {
				if buf.Len()+len(frag) > maxMCPLineBytes {
					truncated = true
					buf.Reset()
				} else if len(frag) > 0 {
					buf.Write(frag)
				}
			}
			if errors.Is(rErr, bufio.ErrBufferFull) {
				continue
			}
			err = rErr
			break
		}
		line := buf.Bytes()
		if !truncated && len(line) > 0 {
			var req struct {
				JSONRPC string          `json:"jsonrpc"`
				ID      json.RawMessage `json:"id"`
				Method  string          `json:"method"`
				Params  json.RawMessage `json:"params"`
			}
			if json.Unmarshal(line, &req) == nil && req.Method != "" {
				// Notifications have no id -> do not reply.
				if len(req.ID) == 0 || string(req.ID) == "null" {
					continue
				}
				res, rpcErr := handleMCPRequest(client, token, req.Method, req.Params)
				resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
				if rpcErr != nil {
					resp["error"] = map[string]any{"code": -32000, "message": rpcErr.Error()}
				} else {
					resp["result"] = res
				}
				if wErr := enc.Encode(resp); wErr != nil {
					return wErr
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func handleMCPRequest(client *http.Client, token, method string, params json.RawMessage) (any, error) {
	switch method {
	case "initialize":
		return map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "dxh-bridge", "version": core.Version},
		}, nil

	case "tools/list":
		return map[string]any{"tools": mcpTools()}, nil

	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		text, isErr := callBridgeTool(client, token, p.Name, p.Arguments)
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
			"isError": isErr,
		}, nil

	default:
		return nil, fmt.Errorf("unsupported MCP method: %s", method)
	}
}

func callBridgeTool(client *http.Client, token, name string, args json.RawMessage) (string, bool) {
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	var endpoint string
	method := http.MethodPost
	var queryKeys []string
	switch name {
	case "dxh_list_sessions":
		endpoint = "http://dxh/sessions"
	case "dxh_read_session":
		endpoint = "http://dxh/read"
	case "dxh_send_message":
		endpoint = "http://dxh/send"
	case "dxh_spawn_session":
		endpoint = "http://dxh/spawn"
	case "dxh_hq_index":
		method, endpoint = http.MethodGet, "http://dxh/hq/index"
		queryKeys = []string{"project"}
	case "dxh_hq_show":
		method, endpoint = http.MethodGet, "http://dxh/hq/topic"
		queryKeys = []string{"project", "slug"}
	case "dxh_hq_search":
		method, endpoint = http.MethodGet, "http://dxh/hq/search"
		queryKeys = []string{"project", "q", "limit"}
	case "dxh_hq_topic_set":
		endpoint = "http://dxh/hq/topics"
		queryKeys = []string{"project"}
	case "dxh_hq_log":
		endpoint = "http://dxh/hq/log"
		queryKeys = []string{"project"}
	case "dxh_cron_list":
		method, endpoint = http.MethodGet, "http://dxh/cron/jobs"
		queryKeys = []string{"project", "all"}
	case "dxh_cron_history":
		method, endpoint = http.MethodGet, "http://dxh/cron/runs"
		queryKeys = []string{"job", "limit"}
	case "dxh_cron_add":
		endpoint = "http://dxh/cron/jobs"
	case "dxh_cron_update":
		endpoint = "http://dxh/cron/update"
	case "dxh_cron_toggle":
		endpoint = "http://dxh/cron/toggle"
	case "dxh_cron_run":
		endpoint = "http://dxh/cron/run"
	case "dxh_cron_delete":
		endpoint = "http://dxh/cron/delete"
	default:
		return "unknown tool: " + name, true
	}

	if len(queryKeys) > 0 {
		var params map[string]any
		if err := json.Unmarshal(args, &params); err != nil {
			return err.Error(), true
		}
		query := make(url.Values)
		for _, key := range queryKeys {
			if value, ok := params[key]; ok && value != nil {
				query.Set(key, fmt.Sprint(value))
			}
		}
		endpoint += "?" + query.Encode()
	}
	var bodyReader io.Reader
	if method == http.MethodPost {
		bodyReader = bytes.NewReader(args)
	}
	req, err := http.NewRequest(method, endpoint, bodyReader)
	if err != nil {
		return err.Error(), true
	}
	setBridgeCwd(req)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		// Identity travels in a header, never in model-controlled tool arguments.
		req.Header.Set(TokenHeader, token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Sprintf("dxh bridge unavailable (is the dxh server running?): %v", err), true
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return strings.TrimSpace(string(body)), true
	}
	return strings.TrimSpace(string(body)), false
}

func mcpTools() []map[string]any {
	tools := []map[string]any{
		{
			"name":        "dxh_list_sessions",
			"description": "List all active sessions managed by dxh across agy, codex, and claude with their live states.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "dxh_read_session",
			"description": "Read the latest normalized conversation turns from another named dxh session.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session": map[string]any{"type": "string", "description": "Target session name or ID"},
					"limit":   map[string]any{"type": "integer", "description": "Max recent items (default 12)"},
				},
				"required": []string{"session"},
			},
		},
		{
			"name":        "dxh_send_message",
			"description": "Send a message to another named dxh session (can be on a different harness: agy, codex, or claude). Sender identity is verified from DXH_TASK_TOKEN and the caller process tree. With wait=true (default), returns the target's reply; with wait=false, the target receives your session ID to reply back and dxh auto-forwards its final reply once if it doesn't send back explicitly.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"session": map[string]any{"type": "string", "description": "Target session name or ID"},
					"message": map[string]any{"type": "string", "description": "Message to send to the target agent"},
					"from":    map[string]any{"type": "string", "description": "Sender label (ignored when called from a dxh session: the bridge uses the caller's real name)"},
					"wait":    map[string]any{"type": "boolean", "description": "Wait for the target agent's reply (default true)"},
				},
				"required": []string{"session", "message"},
			},
		},
		{
			"name":        "dxh_spawn_session",
			"description": "Spawn a new child session on any harness (agy, codex, or claude) and optionally send an initial prompt. The child never gets looser permissions than the calling session.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":           map[string]any{"type": "string", "description": "Short descriptive name for the new session"},
					"harness":        map[string]any{"type": "string", "enum": []string{"agy", "codex", "claude"}},
					"parent_session": map[string]any{"type": "string", "description": "Optional parent session name/ID (inherits cwd and links in tree)"},
					"cwd":            map[string]any{"type": "string", "description": "Working directory if no parent_session"},
					"topic":          map[string]any{"type": "string", "description": "HQ topic slug to create or link the session to"},
					"prompt":         map[string]any{"type": "string", "description": "Optional initial prompt to run immediately"},
					"wait":           map[string]any{"type": "boolean", "description": "Wait for the initial turn reply (default false)"},
				},
				"required": []string{"harness"},
			},
		},
	}
	tools = append(tools, hqMCPTools()...)
	return append(tools, cronMCPTools()...)
}
