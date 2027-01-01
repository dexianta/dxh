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
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/dexianta/dxh/internal/core"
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
	w            io.Writer
	ws           *websocket.Conn
	wsCtx        context.Context
	wsCancel     context.CancelFunc
	writer       pipeWriter
	rawLog       io.Writer
	rawMu        sync.Mutex
	maxLineBytes int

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
	return newRPCPeerWithLimit(r, w, rawLog, maxAdapterLineBytes, onNotify, onRequest, onExit)
}

func newRPCPeerWithLimit(r io.Reader, w io.Writer, rawLog io.Writer, maxLineBytes int,
	onNotify func(method string, params json.RawMessage),
	onRequest func(id json.RawMessage, method string, params json.RawMessage),
	onExit func(err error),
) *rpcPeer {
	if maxLineBytes <= 0 {
		maxLineBytes = maxAdapterLineBytes
	}
	p := &rpcPeer{
		w:            w,
		rawLog:       rawLog,
		maxLineBytes: maxLineBytes,
		pending:      make(map[string]chan rpcMessage),
		onNotify:     onNotify,
		onRequest:    onRequest,
		onExit:       onExit,
		done:         make(chan struct{}),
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

	limit := p.maxLineBytes
	if limit <= 0 {
		limit = maxAdapterLineBytes
	}
	br := bufio.NewReaderSize(r, 1024*1024)
	var readErr error
	for {
		line, suffix, truncated, err := readLineLimitedWithEdges(br, limit, truncatedLineEdgeBytes)
		if truncated {
			p.handleTruncatedLine(line, suffix, limit)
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

func formatLineLimit(limit int) string {
	if limit >= 1<<20 && limit%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", limit>>20)
	}
	return fmt.Sprintf("%d bytes", limit)
}

func (p *rpcPeer) handleTruncatedLine(prefix, suffix []byte, limit int) {
	idKey, ok := extractTruncatedRPCResponseID(prefix, suffix)
	p.logRaw("<<", []byte(fmt.Sprintf("[truncated jsonrpc line > %s id=%s]", formatLineLimit(limit), idKey)))
	core.LogWarn("jsonrpc line exceeded size cap; dropped", "max_bytes", limit, "rpc_id", idKey)
	if !ok || idKey == "" {
		return
	}
	p.pendingMu.Lock()
	ch, exists := p.pending[idKey]
	if exists {
		delete(p.pending, idKey)
	}
	p.pendingMu.Unlock()
	if exists {
		ch <- rpcMessage{
			ID: json.RawMessage(idKey),
			Error: &rpcError{
				Code:    -32000,
				Message: fmt.Sprintf("jsonrpc response exceeded %s line limit", formatLineLimit(limit)),
			},
		}
		close(ch)
	}
}

var (
	trailingRPCIDRe     = regexp.MustCompile(`,\s*"id"\s*:\s*([0-9]+|"(?:[^"\\]|\\.)*")\s*(?:,\s*"jsonrpc"\s*:\s*"2\.0"\s*)?\}$`)
	trailingRPCMethodRe = regexp.MustCompile(`,\s*"method"\s*:\s*"(?:[^"\\]|\\.)*"\s*(?:,\s*"id"\s*:\s*(?:[0-9]+|"(?:[^"\\]|\\.)*")\s*)?(?:,\s*"jsonrpc"\s*:\s*"2\.0"\s*)?\}$`)
)

// extractTruncatedRPCResponseID extracts the raw JSON "id" token of a truncated JSON-RPC
// response from its leading prefix and trailing suffix. Returns ("", false) for notifications,
// server-initiated requests (which have a top-level "method"), or non-JSON lines.
func extractTruncatedRPCResponseID(prefix, suffix []byte) (string, bool) {
	i := skipJSONWS(prefix, 0)
	if i >= len(prefix) || prefix[i] != '{' {
		return "", false
	}
	i++

	var foundID string
	for {
		i = skipJSONWS(prefix, i)
		if i >= len(prefix) || prefix[i] == '}' {
			break
		}
		if prefix[i] == ',' {
			i++
			continue
		}
		if prefix[i] != '"' {
			break
		}
		key, next, ok := scanJSONString(prefix, i)
		if !ok {
			break
		}
		i = skipJSONWS(prefix, next)
		if i >= len(prefix) || prefix[i] != ':' {
			break
		}
		i = skipJSONWS(prefix, i+1)
		if i >= len(prefix) {
			break
		}
		switch key {
		case "method":
			return "", false
		case "id":
			raw, after, ok := scanJSONScalar(prefix, i)
			if !ok {
				return "", false
			}
			if raw != "null" {
				foundID = raw
			}
			i = after
		case "result", "error":
			if foundID != "" {
				return foundID, true
			}
			after, ok := skipJSONValue(prefix, i)
			if !ok {
				i = len(prefix)
				break
			}
			i = after
		default:
			after, ok := skipJSONValue(prefix, i)
			if !ok {
				i = len(prefix)
				break
			}
			i = after
		}
	}
	trimmed := bytesTrimSpace(suffix)
	if len(trimmed) > 0 && trailingRPCMethodRe.Match(trimmed) {
		return "", false
	}
	if foundID != "" {
		return foundID, true
	}
	if len(trimmed) == 0 || trimmed[len(trimmed)-1] != '}' {
		return "", false
	}
	m := trailingRPCIDRe.FindSubmatch(trimmed)
	if len(m) < 2 {
		return "", false
	}
	return strings.TrimSpace(string(m[1])), true
}

func skipJSONWS(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r' || b[i] == '\n') {
		i++
	}
	return i
}

func scanJSONString(b []byte, i int) (string, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return "", i, false
	}
	start := i
	i++
	for i < len(b) {
		if b[i] == '\\' {
			i += 2
			continue
		}
		if b[i] == '"' {
			var s string
			if err := json.Unmarshal(b[start:i+1], &s); err != nil {
				return "", i, false
			}
			return s, i + 1, true
		}
		i++
	}
	return "", i, false
}

func scanJSONScalar(b []byte, i int) (string, int, bool) {
	if i >= len(b) {
		return "", i, false
	}
	if b[i] == '"' {
		start := i
		i++
		for i < len(b) {
			if b[i] == '\\' {
				i += 2
				continue
			}
			if b[i] == '"' {
				return string(b[start : i+1]), i + 1, true
			}
			i++
		}
		return "", i, false
	}
	start := i
	for i < len(b) && b[i] != ',' && b[i] != '}' && b[i] != ']' && b[i] != ' ' && b[i] != '\t' && b[i] != '\r' && b[i] != '\n' {
		i++
	}
	if i == start || i >= len(b) {
		// If we hit end of prefix without a delimiter, the token may be cut mid-number.
		return "", i, false
	}
	return string(b[start:i]), i, true
}

func skipJSONValue(b []byte, i int) (int, bool) {
	if i >= len(b) {
		return i, false
	}
	switch b[i] {
	case '"':
		i++
		for i < len(b) {
			if b[i] == '\\' {
				i += 2
				continue
			}
			if b[i] == '"' {
				return i + 1, true
			}
			i++
		}
		return i, false
	case '{', '[':
		depth := 0
		inStr := false
		for i < len(b) {
			c := b[i]
			if inStr {
				if c == '\\' {
					i += 2
					continue
				}
				if c == '"' {
					inStr = false
				}
				i++
				continue
			}
			switch c {
			case '"':
				inStr = true
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return i + 1, true
				}
			}
			i++
		}
		return i, false
	default:
		_, after, ok := scanJSONScalar(b, i)
		return after, ok
	}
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

func (p *rpcPeer) sendRaw(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	p.logRaw(">>", b)
	if p.ws != nil {
		writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		stop := context.AfterFunc(p.wsCtx, cancel)
		defer stop()
		return p.ws.Write(writeCtx, websocket.MessageText, b)
	}
	return p.writer.write(ctx, p.w, append(b, '\n'))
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
func (p *rpcPeer) StartCall(ctx context.Context, method string, params any) (<-chan rpcMessage, func(), error) {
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
	if err := p.sendRaw(ctx, req); err != nil {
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
	ch, cleanup, err := p.StartCall(ctx, method, params)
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
func (p *rpcPeer) Notify(ctx context.Context, method string, params any) error {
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
	return p.sendRaw(ctx, msg)
}

// ReplyResult responds to a server-initiated JSON-RPC request.
func (p *rpcPeer) ReplyResult(ctx context.Context, id json.RawMessage, result any) error {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	}
	return p.sendRaw(ctx, resp)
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
	return p.sendRaw(context.Background(), resp)
}
