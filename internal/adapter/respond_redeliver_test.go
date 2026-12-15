package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dexianta/dxh/internal/core"
)

// flakyWriter fails every write while fail is set, and records the rest.
type flakyWriter struct {
	fail atomic.Bool
	mu   sync.Mutex
	buf  bytes.Buffer
}

func (w *flakyWriter) Write(b []byte) (int, error) {
	if w.fail.Load() {
		return 0, errors.New("write: broken pipe")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(b)
}
func (w *flakyWriter) Close() error { return nil }
func (w *flakyWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// TestRespondKeepsARequestWhoseReplyFailed: a reply that couldn't be written leaves the
// request answerable, so the caller can show it again and the next answer gets through; a
// request that isn't pending says so with ErrNoPendingRequest.
func TestRespondKeepsARequestWhoseReplyFailed(t *testing.T) {
	ctx := context.Background()
	idle := func() (*io.PipeReader, func()) {
		pr, pw := io.Pipe()
		return pr, func() { pw.Close() }
	}
	cases := map[string]func(w *flakyWriter) Adapter{
		"claude": func(w *flakyWriter) Adapter {
			cl := NewClaudeAdapter()
			cl.mu.Lock()
			cl.stdin = w
			cl.mu.Unlock()
			cl.ctrlMu.Lock()
			cl.pending["R"] = claudePendingControl{requestID: "R", toolName: "Bash"}
			cl.ctrlMu.Unlock()
			return cl
		},
		"codex": func(w *flakyWriter) Adapter {
			c := NewCodexAdapter()
			pr, stop := idle()
			t.Cleanup(stop)
			c.peer = newRPCPeer(pr, w, nil, nil, nil, nil)
			c.reqMu.Lock()
			c.pending["R"] = codexPendingReq{rpcID: json.RawMessage(`7`), method: "item/commandExecution/requestApproval"}
			c.reqMu.Unlock()
			return c
		},
		"agy": func(w *flakyWriter) Adapter {
			a := NewAgyAdapter()
			pr, stop := idle()
			t.Cleanup(stop)
			a.peer = newRPCPeer(pr, w, nil, nil, nil, nil)
			a.permMu.Lock()
			a.pending["R"] = agyPendingPerm{rpcID: json.RawMessage(`7`), options: []acpPermOption{{OptionID: "allow", Kind: "allow_once"}}}
			a.permMu.Unlock()
			return a
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			w := &flakyWriter{}
			ad := build(w)
			go func() {
				for range ad.Events() {
				}
			}()
			w.fail.Store(true)
			err := ad.Respond(ctx, core.InputDecision{RequestID: "R", Action: "allow_once"})
			if err == nil || errors.Is(err, ErrNoPendingRequest) {
				t.Fatalf("a failed write should fail as a write error, got %v", err)
			}
			w.fail.Store(false)
			if err := ad.Respond(ctx, core.InputDecision{RequestID: "R", Action: "allow_once"}); err != nil {
				t.Fatalf("the request should still be answerable after a failed reply: %v", err)
			}
			if !strings.Contains(w.String(), "7") && !strings.Contains(w.String(), `"R"`) {
				t.Fatalf("the second reply should have been written, got %q", w.String())
			}
			if err := ad.Respond(ctx, core.InputDecision{RequestID: "R", Action: "allow_once"}); !errors.Is(err, ErrNoPendingRequest) {
				t.Fatalf("an answered request should report ErrNoPendingRequest, got %v", err)
			}
		})
	}
}
