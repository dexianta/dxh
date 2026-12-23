package adapter

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// resolveBinary finds a harness binary in PATH or standard local install dirs.
func resolveBinary(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates := []string{
			filepath.Join(home, ".local", "bin", name),
			filepath.Join("/opt/homebrew/bin", name),
			filepath.Join("/usr/local/bin", name),
		}
		for _, c := range candidates {
			if _, err := os.Stat(c); err == nil {
				return c
			}
		}
	}
	return name
}

// rpcMessage is a generic JSON-RPC 2.0 envelope (handles requests, responses, and notifications).
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message)
}

// rpcPeer manages bidirectional JSON-RPC 2.0 over either newline-delimited stdin/stdout pipes
// or WebSocket text frames (used to talk to Codex's shared app-server daemon socket).
type rpcPeer struct {
	w        io.Writer
	ws       *websocket.Conn
	wsCtx    context.Context
	wsCancel context.CancelFunc
	writeMu  sync.Mutex
	rawLog   io.Writer
	rawMu    sync.Mutex

	nextID atomic.Int64

	pendingMu sync.Mutex
	pending   map[string]chan rpcMessage
	closed    bool

	onNotify  func(method string, params json.RawMessage)
	onRequest func(id json.RawMessage, method string, params json.RawMessage)
	onExit    func(err error)

	done chan struct{}
}

func newRPCPeer(r io.Reader, w io.Writer, rawLog io.Writer,
	onNotify func(method string, params json.RawMessage),
	onRequest func(id json.RawMessage, method string, params json.RawMessage),
	onExit func(err error),
) *rpcPeer {
	p := &rpcPeer{
		w:         w,
		rawLog:    rawLog,
		pending:   make(map[string]chan rpcMessage),
		onNotify:  onNotify,
		onRequest: onRequest,
		onExit:    onExit,
		done:      make(chan struct{}),
	}
	go p.readLoop(r)
	return p
}

func newWSRPCPeer(ws *websocket.Conn, rawLog io.Writer,
	onNotify func(method string, params json.RawMessage),
	onRequest func(id json.RawMessage, method string, params json.RawMessage),
	onExit func(err error),
) *rpcPeer {
	wsCtx, wsCancel := context.WithCancel(context.Background())
	p := &rpcPeer{
		ws:        ws,
		wsCtx:     wsCtx,
		wsCancel:  wsCancel,
		rawLog:    rawLog,
		pending:   make(map[string]chan rpcMessage),
		onNotify:  onNotify,
		onRequest: onRequest,
		onExit:    onExit,
		done:      make(chan struct{}),
	}
	go p.readLoopWS()
	return p
}

// Close closes a WebSocket-backed rpcPeer immediately without blocking on a close handshake.
// For pipe-backed peers, the caller closes the underlying pipes/process.
func (p *rpcPeer) Close() error {
	if p == nil {
		return nil
	}
	if p.wsCancel != nil {
		p.wsCancel()
	}
	if p.ws != nil {
		return p.ws.CloseNow()
	}
	return nil
}

func (p *rpcPeer) logRaw(dir string, line []byte) {
	if p.rawLog == nil {
		return
	}
	p.rawMu.Lock()
	defer p.rawMu.Unlock()
	fmt.Fprintf(p.rawLog, "%s %s\n", dir, string(bytesTrimSpace(line)))
}

func bytesTrimSpace(b []byte) []byte {
	start := 0
	for start < len(b) && (b[start] == ' ' || b[start] == '\t' || b[start] == '\r' || b[start] == '\n') {
		start++
	}
	end := len(b)
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t' || b[end-1] == '\r' || b[end-1] == '\n') {
		end--
	}
	return b[start:end]
}

func (p *rpcPeer) readLoop(r io.Reader) {
	defer close(p.done)

	br := bufio.NewReaderSize(r, 1024*1024)
	var readErr error
	for {
		line, truncated, err := readLineLimited(br, maxAdapterLineBytes)
		if truncated {
			// Skip oversized line instead of OOMing.
		} else if len(line) > 0 {
			p.logRaw("<<", line)
			var msg rpcMessage
			if uErr := json.Unmarshal(line, &msg); uErr == nil {
				p.dispatch(msg)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				readErr = err
			}
			break
		}
	}

	p.finishReadLoop(readErr)
}

func (p *rpcPeer) readLoopWS() {
	defer close(p.done)

	var readErr error
	for {
		_, data, err := p.ws.Read(p.wsCtx)
		if err != nil {
			status := websocket.CloseStatus(err)
			if !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) &&
				status != websocket.StatusNormalClosure && status != websocket.StatusGoingAway {
				readErr = err
			}
			break
		}
		if len(data) > 0 {
			p.logRaw("<<", data)
			var msg rpcMessage
			if uErr := json.Unmarshal(data, &msg); uErr == nil {
				p.dispatch(msg)
			}
		}
	}

	p.finishReadLoop(readErr)
}

func (p *rpcPeer) finishReadLoop(readErr error) {
	// Mark closed and unblock any in-flight RPC callers atomically under pendingMu
	// so StartCall can never register into p.pending after the EOF sweep.
	p.pendingMu.Lock()
	p.closed = true
	for id, ch := range p.pending {
		close(ch)
		delete(p.pending, id)
	}
	p.pendingMu.Unlock()

	if p.onExit != nil {
		p.onExit(readErr)
	}
}

func (p *rpcPeer) dispatch(msg rpcMessage) {
	// Server-initiated request (has both method and id)
	if msg.Method != "" && len(msg.ID) > 0 && string(msg.ID) != "null" {
		if p.onRequest != nil {
			go p.onRequest(msg.ID, msg.Method, msg.Params)
		}
		return
	}
	// Server notification (has method, no id)
	if msg.Method != "" {
		if p.onNotify != nil {
			p.onNotify(msg.Method, msg.Params)
		}
		return
	}
	// Response to one of our requests
	if len(msg.ID) > 0 {
		key := string(msg.ID)
		p.pendingMu.Lock()
		ch, ok := p.pending[key]
		if ok {
			delete(p.pending, key)
		}
		p.pendingMu.Unlock()
		if ok {
			ch <- msg
			close(ch)
		}
	}
}

func (p *rpcPeer) sendRaw(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.logRaw(">>", b)
	if p.ws != nil {
		p.writeMu.Lock()
		defer p.writeMu.Unlock()
		writeCtx, cancel := context.WithTimeout(p.wsCtx, 10*time.Second)
		defer cancel()
		return p.ws.Write(writeCtx, websocket.MessageText, b)
	}
	b = append(b, '\n')
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_, err = p.w.Write(b)
	return err
}

// IsClosed reports whether the underlying read loop has exited (EOF / broken pipe).
func (p *rpcPeer) IsClosed() bool {
	if p == nil {
		return true
	}
	p.pendingMu.Lock()
	closed := p.closed
	p.pendingMu.Unlock()
	if closed {
		return true
	}
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// StartCall synchronously writes a JSON-RPC request and returns a channel that receives
// the matching response (or closes on EOF) along with a cleanup func to deregister on cancel.
func (p *rpcPeer) StartCall(method string, params any) (<-chan rpcMessage, func(), error) {
	if p == nil {
		return nil, func() {}, errors.New("rpc connection closed")
	}
	id := p.nextID.Add(1)
	idRaw := json.RawMessage(fmt.Sprintf("%d", id))
	key := string(idRaw)

	ch := make(chan rpcMessage, 1)
	p.pendingMu.Lock()
	if p.closed {
		p.pendingMu.Unlock()
		return nil, func() {}, errors.New("rpc connection closed")
	}
	p.pending[key] = ch
	p.pendingMu.Unlock()

	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
	}
	if params != nil {
		req["params"] = params
	}
	if err := p.sendRaw(req); err != nil {
		p.pendingMu.Lock()
		delete(p.pending, key)
		p.pendingMu.Unlock()
		return nil, func() {}, err
	}
	cleanup := func() {
		p.pendingMu.Lock()
		delete(p.pending, key)
		p.pendingMu.Unlock()
	}
	return ch, cleanup, nil
}

// Call sends a JSON-RPC request and blocks until the response arrives or ctx expires.
func (p *rpcPeer) Call(ctx context.Context, method string, params any, out any) error {
	ch, cleanup, err := p.StartCall(method, params)
	if err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		cleanup()
		return ctx.Err()
	case resp, ok := <-ch:
		if !ok {
			return errors.New("rpc connection closed while awaiting response")
		}
		if resp.Error != nil {
			return resp.Error
		}
		if out != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("decode %s result: %w", method, err)
			}
		}
		return nil
	}
}

// Notify sends a JSON-RPC notification (no id, no response expected).
func (p *rpcPeer) Notify(method string, params any) error {
	if p.IsClosed() {
		return errors.New("rpc connection closed")
	}
	msg := map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
	}
	if params != nil {
		msg["params"] = params
	}
	return p.sendRaw(msg)
}

// ReplyResult responds to a server-initiated JSON-RPC request.
func (p *rpcPeer) ReplyResult(id json.RawMessage, result any) error {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	}
	return p.sendRaw(resp)
}

// ReplyError responds with a JSON-RPC error to a server-initiated request.
func (p *rpcPeer) ReplyError(id json.RawMessage, code int, message string) error {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	}
	return p.sendRaw(resp)
}
