package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/dexianta/dxh/internal/core"
)

// startMockCodexDaemonWS spins up a local WebSocket JSON-RPC server listening on a Unix
// domain socket at <codexHome>/app-server-control/app-server-control.sock.
// Uses a short temp directory so macOS's 104-byte Unix socket path limit is never exceeded.
func startMockCodexDaemonWS(t *testing.T, handler func(ctx context.Context, conn *websocket.Conn)) (codexHome string, closeSrv func()) {
	t.Helper()
	// Use /tmp rather than os.TempDir() so the socket path stays well under macOS's
	// 104-byte sockaddr_un.sun_path limit (/var/folders/.../app-server-control/... exceeds it).
	codexHome, err := os.MkdirTemp("/tmp", "dxh-cx-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(codexHome) })

	sockDir := filepath.Join(codexHome, "app-server-control")
	if err := os.MkdirAll(sockDir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	sockPath := filepath.Join(sockDir, "app-server-control.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("net.Listen unix %s: %v", sockPath, err)
	}

	srvCtx, srvCancel := context.WithCancel(context.Background())
	var (
		connsMu sync.Mutex
		conns   = make(map[*websocket.Conn]struct{})
	)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			connsMu.Lock()
			conns[conn] = struct{}{}
			connsMu.Unlock()
			defer func() {
				connsMu.Lock()
				delete(conns, conn)
				connsMu.Unlock()
				_ = conn.CloseNow()
			}()
			handler(srvCtx, conn)
		}),
	}
	go func() { _ = srv.Serve(ln) }()

	stop := func() {
		srvCancel()
		connsMu.Lock()
		for c := range conns {
			_ = c.CloseNow()
		}
		connsMu.Unlock()
		_ = srv.Close()
		_ = ln.Close()
	}
	t.Cleanup(stop)
	return codexHome, stop
}

func TestWSRPCPeerBidirectional(t *testing.T) {
	notifyCh := make(chan string, 1)
	serverReqReplyCh := make(chan string, 1)
	clientNotifyCh := make(chan string, 1)
	exitCh := make(chan error, 1)

	codexHome, _ := startMockCodexDaemonWS(t, func(ctx context.Context, conn *websocket.Conn) {
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var msg rpcMessage
			if err := json.Unmarshal(data, &msg); err != nil {
				return
			}
			switch msg.Method {
			case "ping":
				resp, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result":  map[string]any{"pong": true},
				})
				_ = conn.Write(ctx, websocket.MessageText, resp)
			case "fail":
				resp, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"error":   map[string]any{"code": -32600, "message": "boom"},
				})
				_ = conn.Write(ctx, websocket.MessageText, resp)
			case "client/note":
				clientNotifyCh <- string(msg.Params)
				// Send a server notification and a server-initiated request back.
				n, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"method":  "server/hello",
					"params":  map[string]any{"ok": true},
				})
				_ = conn.Write(ctx, websocket.MessageText, n)
				req, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0",
					"id":      99,
					"method":  "server/ask",
					"params":  map[string]any{"q": "ready?"},
				})
				_ = conn.Write(ctx, websocket.MessageText, req)
			case "":
				// Response to our server-initiated request (id 99).
				if string(msg.ID) == "99" {
					serverReqReplyCh <- string(msg.Result)
				}
			}
		}
	})

	sockPath := filepath.Join(codexHome, "app-server-control", "app-server-control.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	httpClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(dCtx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(dCtx, "unix", sockPath)
			},
		},
	}
	ws, _, err := websocket.Dial(ctx, "ws://localhost/", &websocket.DialOptions{HTTPClient: httpClient})
	if err != nil {
		t.Fatalf("websocket.Dial: %v", err)
	}

	var peer *rpcPeer
	peer = newWSRPCPeer(ws, nil,
		func(method string, params json.RawMessage) {
			notifyCh <- method
		},
		func(id json.RawMessage, method string, params json.RawMessage) {
			_ = peer.ReplyResult(context.Background(), id, map[string]any{"answer": "yes"})
		},
		func(err error) {
			exitCh <- err
		},
	)
	defer peer.Close()

	var out struct {
		Pong bool `json:"pong"`
	}
	if err := peer.Call(ctx, "ping", nil, &out); err != nil || !out.Pong {
		t.Fatalf("ping failed: out=%+v err=%v", out, err)
	}
	if err := peer.Call(ctx, "fail", nil, nil); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected rpc error boom, got %v", err)
	}
	if err := peer.Notify(context.Background(), "client/note", map[string]any{"k": "v"}); err != nil {
		t.Fatalf("Notify: %v", err)
	}

	select {
	case got := <-clientNotifyCh:
		if !strings.Contains(got, `"k":"v"`) {
			t.Fatalf("unexpected client notify payload: %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for client notify")
	}
	select {
	case got := <-notifyCh:
		if got != "server/hello" {
			t.Fatalf("unexpected server notify: %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server notify")
	}
	select {
	case got := <-serverReqReplyCh:
		if !strings.Contains(got, `"answer":"yes"`) {
			t.Fatalf("unexpected server request reply: %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for server request reply")
	}

	if err := peer.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case <-exitCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for onExit after Close")
	}
	if !peer.IsClosed() {
		t.Fatal("expected peer.IsClosed() after Close")
	}
}

func setFastCodexRetryBackoffs(t *testing.T) {
	t.Helper()
	orig := codexActiveWriterBackoffs
	codexActiveWriterBackoffs = []time.Duration{10 * time.Millisecond, 20 * time.Millisecond}
	t.Cleanup(func() { codexActiveWriterBackoffs = orig })
}

func TestCodexResumeActiveWriterTransientRetrySucceeds(t *testing.T) {
	setFastCodexRetryBackoffs(t)

	counterFile := filepath.Join(t.TempDir(), "attempts")
	mock := writeMockScript(t, "mock-codex-transient-lock", `
import sys, json, os
p = os.environ["ATTEMPTS_FILE"]
n = int(open(p).read().strip()) if os.path.exists(p) else 0
n += 1
open(p, "w").write(str(n))

def send(o):
    sys.stdout.write(json.dumps(o) + "\n")
    sys.stdout.flush()

for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method"); mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif m == "thread/resume":
        tid = msg["params"]["threadId"]
        if n == 1:
            sys.stderr.write("ERROR codex_core::session: thread-store conflict: thread " + tid + " already has an active writer\n")
            sys.stderr.flush()
            send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32600, "message": "thread " + tid + " already has an active writer"}})
        else:
            send({"jsonrpc": "2.0", "id": mid, "result": {"thread": {"id": tid, "status": {"type": "idle"}, "turns": []}}})
    elif m == "thread/backgroundTerminals/list":
        send({"jsonrpc": "2.0", "id": mid, "result": {"data": []}})
    elif m == "turn/start":
        send({"jsonrpc": "2.0", "id": mid, "result": {"turn": {"id": "turn-1"}}})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := NewCodexAdapter()
	defer c.Close()

	err := c.Resume(ctx, "01a27f90-d8ca-73e1-9307-8ad781c32ed2", StartOptions{
		Cwd:        t.TempDir(),
		BinaryPath: mock,
		Env:        []string{"ATTEMPTS_FILE=" + counterFile},
	})
	if err != nil {
		t.Fatalf("expected transient active-writer conflict to recover on retry, got: %v", err)
	}
	if err := c.Prompt(ctx, "continue"); err != nil {
		t.Fatalf("Prompt after recovered Resume failed: %v", err)
	}
}

func TestCodexResumeActiveWriterFallsBackToDaemonWS(t *testing.T) {
	setFastCodexRetryBackoffs(t)

	var (
		mu         sync.Mutex
		wsPrompted bool
	)
	codexHome, stopDaemon := startMockCodexDaemonWS(t, func(ctx context.Context, conn *websocket.Conn) {
		writeJSON := func(v any) {
			b, _ := json.Marshal(v)
			_ = conn.Write(ctx, websocket.MessageText, b)
		}
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var msg rpcMessage
			if err := json.Unmarshal(data, &msg); err != nil {
				return
			}
			switch msg.Method {
			case "initialize":
				writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"userAgent": "dxh-mock-daemon"}})
			case "thread/resume":
				var p struct {
					ThreadID string `json:"threadId"`
				}
				_ = json.Unmarshal(msg.Params, &p)
				writeJSON(map[string]any{
					"jsonrpc": "2.0",
					"id":      msg.ID,
					"result": map[string]any{
						"thread": map[string]any{
							"id":     p.ThreadID,
							"status": map[string]any{"type": "idle"},
							"turns":  []any{},
						},
						"model": "gpt-5.4",
					},
				})
			case "thread/backgroundTerminals/list":
				writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"data": []any{}}})
			case "turn/start":
				mu.Lock()
				wsPrompted = true
				mu.Unlock()
				writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"turn": map[string]any{"id": "turn-ws-1"}}})
				writeJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "item/agentMessage/delta",
					"params":  map[string]any{"threadId": "01a27f90-d8ca-73e1-9307-8ad781c32ed2", "turnId": "turn-ws-1", "itemId": "item-1", "delta": "from daemon ws"},
				})
				writeJSON(map[string]any{
					"jsonrpc": "2.0",
					"method":  "turn/completed",
					"params":  map[string]any{"threadId": "01a27f90-d8ca-73e1-9307-8ad781c32ed2", "turn": map[string]any{"id": "turn-ws-1", "status": "completed"}},
				})
			}
		}
	})

	// Standalone binary always hits active-writer conflict.
	mock := writeMockScript(t, "mock-codex-always-locked", `
import sys, json
def send(o):
    sys.stdout.write(json.dumps(o) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method"); mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif m == "thread/resume":
        tid = msg["params"]["threadId"]
        send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32600, "message": "thread " + tid + " already has an active writer"}})
`)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := NewCodexAdapter()
	defer c.Close()

	if err := c.Resume(ctx, "01a27f90-d8ca-73e1-9307-8ad781c32ed2", StartOptions{
		Cwd:        t.TempDir(),
		BinaryPath: mock,
		Env:        []string{"CODEX_HOME=" + codexHome},
	}); err != nil {
		t.Fatalf("expected daemon WS fallback to succeed, got: %v", err)
	}

	if err := c.Prompt(ctx, "hello over ws"); err != nil {
		t.Fatalf("Prompt over WS failed: %v", err)
	}

	var gotDelta, gotDone bool
	deadline := time.After(3 * time.Second)
	for !gotDone {
		select {
		case ev, ok := <-c.Events():
			if !ok {
				t.Fatal("events closed unexpectedly before turn/completed")
			}
			if ev.Type == core.EventTextDelta && ev.Text == "from daemon ws" {
				gotDelta = true
			}
			if ev.Type == core.EventTurnDone {
				gotDone = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for WS turn completion (gotDelta=%v)", gotDelta)
		}
	}
	if !gotDelta {
		t.Fatal("missing delta from WS daemon")
	}
	mu.Lock()
	prompted := wsPrompted
	mu.Unlock()
	if !prompted {
		t.Fatal("expected turn/start to run on the WS daemon")
	}

	// Unexpected daemon drop must close the adapter's event stream (onExitGen must not ignore wsConn).
	stopDaemon()
	closeDeadline := time.After(3 * time.Second)
	for {
		select {
		case _, ok := <-c.Events():
			if !ok {
				return
			}
		case <-closeDeadline:
			t.Fatal("expected Events() to close after daemon WS disconnect")
		}
	}
}

func TestCodexResumeActiveWriterLockedErrorClean(t *testing.T) {
	setFastCodexRetryBackoffs(t)

	mockLocked := writeMockScript(t, "mock-codex-locked-clean", `
import sys, json
def send(o):
    sys.stdout.write(json.dumps(o) + "\n")
    sys.stdout.flush()
for line in sys.stdin:
    msg = json.loads(line)
    m = msg.get("method"); mid = msg.get("id")
    if m == "initialize":
        send({"jsonrpc": "2.0", "id": mid, "result": {}})
    elif m == "thread/resume":
        tid = msg["params"]["threadId"]
        sys.stderr.write("2026-12-22T16:45:21Z ERROR codex_core::session::session: failed to initialize thread persistence: thread-store conflict: thread " + tid + " already has an active writer\n")
        sys.stderr.flush()
        send({"jsonrpc": "2.0", "id": mid, "error": {"code": -32600, "message": "thread " + tid + " already has an active writer"}})
`)

	t.Run("no_daemon_socket", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c := NewCodexAdapter()
		defer c.Close()

		err := c.Resume(ctx, "01a27f90-d8ca-73e1-9307-8ad781c32ed2", StartOptions{
			Cwd:        t.TempDir(),
			BinaryPath: mockLocked,
			Env:        []string{"CODEX_HOME=" + t.TempDir()},
		})
		if err == nil {
			t.Fatal("expected error when thread is locked and no daemon exists")
		}
		if !errors.Is(err, ErrSessionLocked) {
			t.Fatalf("expected ErrSessionLocked, got: %v", err)
		}
		if errors.Is(err, ErrSessionNotFound) {
			t.Fatalf("locked thread must never be classified as ErrSessionNotFound: %v", err)
		}
		if strings.Contains(err.Error(), "codex_core::session") {
			t.Fatalf("error should omit raw Rust stderr noise, got: %v", err)
		}
		if !strings.Contains(err.Error(), "/fork") {
			t.Fatalf("error should suggest /fork workaround, got: %v", err)
		}
	})

	t.Run("daemon_also_locked", func(t *testing.T) {
		codexHome, _ := startMockCodexDaemonWS(t, func(ctx context.Context, conn *websocket.Conn) {
			writeJSON := func(v any) {
				b, _ := json.Marshal(v)
				_ = conn.Write(ctx, websocket.MessageText, b)
			}
			for {
				_, data, err := conn.Read(ctx)
				if err != nil {
					return
				}
				var msg rpcMessage
				if err := json.Unmarshal(data, &msg); err != nil {
					return
				}
				if msg.Method == "initialize" {
					writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
				} else if msg.Method == "thread/resume" {
					writeJSON(map[string]any{
						"jsonrpc": "2.0",
						"id":      msg.ID,
						"error":   map[string]any{"code": -32600, "message": "thread 01a27f90-d8ca-73e1-9307-8ad781c32ed2 already has an active writer"},
					})
				}
			}
		})

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c := NewCodexAdapter()
		defer c.Close()

		err := c.Resume(ctx, "01a27f90-d8ca-73e1-9307-8ad781c32ed2", StartOptions{
			Cwd:        t.TempDir(),
			BinaryPath: mockLocked,
			Env:        []string{"CODEX_HOME=" + codexHome},
		})
		if !errors.Is(err, ErrSessionLocked) || errors.Is(err, ErrSessionNotFound) {
			t.Fatalf("expected ErrSessionLocked (not ErrSessionNotFound), got: %v", err)
		}
	})

	t.Run("daemon_missing_does_not_overwrite_locked", func(t *testing.T) {
		codexHome, _ := startMockCodexDaemonWS(t, func(ctx context.Context, conn *websocket.Conn) {
			writeJSON := func(v any) {
				b, _ := json.Marshal(v)
				_ = conn.Write(ctx, websocket.MessageText, b)
			}
			for {
				_, data, err := conn.Read(ctx)
				if err != nil {
					return
				}
				var msg rpcMessage
				if err := json.Unmarshal(data, &msg); err != nil {
					return
				}
				if msg.Method == "initialize" {
					writeJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
				} else if msg.Method == "thread/resume" {
					writeJSON(map[string]any{
						"jsonrpc": "2.0",
						"id":      msg.ID,
						"error":   map[string]any{"code": -32600, "message": "no rollout found for thread id 01a27f90-d8ca-73e1-9307-8ad781c32ed2"},
					})
				}
			}
		})

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c := NewCodexAdapter()
		defer c.Close()

		err := c.Resume(ctx, "01a27f90-d8ca-73e1-9307-8ad781c32ed2", StartOptions{
			Cwd:        t.TempDir(),
			BinaryPath: mockLocked,
			Env:        []string{"CODEX_HOME=" + codexHome},
		})
		if !errors.Is(err, ErrSessionLocked) || errors.Is(err, ErrSessionNotFound) {
			t.Fatalf("daemon mismatch must preserve ErrSessionLocked and never become ErrSessionNotFound, got: %v", err)
		}
	})
}
